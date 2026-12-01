package policy

import (
	"maps"
	"path"
	"slices"
	"strings"
)

// A here-document that cat or tee only saves to a file is text, often source
// code, and not something the call runs. Reading it as one shell text goes
// wrong: an apostrophe in a comment opens a quote that joins the lines after
// it into one huge "argument", and the braces in that look like a wildcard
// too wide to check. savedDocs sets such bodies aside, and savedText checks
// them.

// savedDocs returns s without the bodies of the here-documents that are only
// saved to a file, those bodies, and the command substitutions the shell
// runs while expanding them. Anything it is not sure about stays in code.
func savedDocs(s string) (code string, texts, subs []string) {
	if !strings.Contains(s, "<<") {
		return s, nil, nil
	}
	p := parseShellDocs(s)
	var b strings.Builder
	from := 0
	for i := range p.cmds {
		pipedOn := i+1 < len(p.cmds) && p.cmds[i+1].pipedIn
		if pipedOn || !savesToFile(&p.cmds[i]) {
			continue
		}
		for _, r := range p.cmds[i].redirs {
			if (r.op != "<<" && r.op != "<<-") || !r.closed || !isPlainWord(r.target) {
				continue
			}
			// In an expanded body a backslash joins lines, which can move
			// where the shell finds the delimiter.
			if r.expands && strings.Contains(r.body, "\\\n") {
				continue
			}
			b.WriteString(s[from:r.start])
			from = r.end
			texts = append(texts, r.body)
			if r.expands {
				var run shParse
				docSubs(r.body, &run)
				subs = append(subs, run.subs...)
			}
		}
	}
	b.WriteString(s[from:])
	return b.String(), texts, subs
}

// savesToFile: the command is cat or tee, and everything it prints goes to a
// file (or nowhere), so what it reads reaches no other program.
func savesToFile(c *shCmd) bool {
	if len(c.words) == 0 {
		return false
	}
	switch c.words[0] {
	case "cat", "/bin/cat":
	case "tee", "/usr/bin/tee":
		// tee also writes to the files it names, and one of those can be a
		// program: `tee >(sh)`.
		files := slices.DeleteFunc(slices.Clone(c.words[1:]), func(w string) bool { return strings.HasPrefix(w, "-") })
		if len(files) == 0 || slices.ContainsFunc(files, func(f string) bool { return !isFileTarget(f) }) {
			return false
		}
	default:
		return false
	}
	toFile := false
	for _, r := range c.redirs {
		stdout := r.fd == "" || r.fd == "1"
		switch r.op {
		case ">", ">>", ">|":
			if !stdout {
				continue
			}
		case "&>", "&>>":
		case ">&":
			if stdout {
				return false // moved to another descriptor
			}
			continue
		default:
			continue
		}
		if !isFileTarget(r.target) {
			return false
		}
		toFile = true
	}
	return toFile
}

// isFileTarget: writing to p stores the text or drops it. A process
// substitution or a device such as /dev/stdout passes it on.
func isFileTarget(p string) bool {
	if p == "" || strings.HasPrefix(p, ">(") || strings.HasPrefix(p, "<(") {
		return false
	}
	p = path.Clean(p)
	return p == "/dev/null" || (!strings.HasPrefix(p, "/dev/") && !strings.HasPrefix(p, "/proc/"))
}

// savedText checks the text of a file the call saves. The call doesn't run
// it, but something may later, so each line is still read as a command: on
// its own, so that a quote can't join it to the lines after it, and without
// expanding wildcards, which source code is full of. A command or protected
// path written out plainly is held; a disguised one is not.
func (a *spAnalyzer) savedText(text, cwd string, depth int) {
	saved, vars := a.saved, maps.Clone(a.vars)
	a.saved = true
	defer func() { a.saved, a.vars = saved, vars }()

	for line := range strings.SplitSeq(strings.ReplaceAll(text, "\\\n", ""), "\n") {
		p := parseShell(line)
		for i := range p.cmds {
			a.command(&p.cmds[i], &cwd, depth)
			if a.reason != "" {
				return
			}
		}
		for _, sub := range p.subs {
			a.analyze(sub, cwd, depth+1)
		}
	}
}
