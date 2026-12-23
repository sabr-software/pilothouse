package policy

import (
	"maps"
	"path"
	"slices"
	"strings"
)

// The text of a here-document is often source code: a file that cat or tee
// saves, a script for python3, a commit message. Reading it as one shell
// text goes wrong: an apostrophe in a comment opens a quote that joins the
// lines after it into one huge "argument", and the braces in that look like
// a wildcard too wide to check. textDocs sets such bodies aside, and
// readText checks them. A body that a shell may run stays with the commands.

// docText is a here-document body and how the call uses it, for the message.
type docText struct{ use, body string }

// textDocs returns s without the bodies of the here-documents that are not
// run as shell commands, those bodies, and the command substitutions the
// shell runs while expanding them. With runs set, something on the line may
// run text as commands, and only bodies saved to a file are set aside.
// Anything it is not sure about stays in code.
func textDocs(s string, runs bool) (code string, texts []docText, subs []string) {
	if !strings.Contains(s, "<<") {
		return s, nil, nil
	}
	p := parseShellDocs(s)
	var b strings.Builder
	from := 0
	for i := range p.cmds {
		pipedOn := i+1 < len(p.cmds) && p.cmds[i+1].pipedIn
		use := "passes"
		if !pipedOn && savesToFile(&p.cmds[i]) {
			use = "saves"
		} else if runs {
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
			texts = append(texts, docText{use, r.body})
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

// runsText reports whether a command in s may run text it is given as shell
// commands: a shell that reads its input or a computed script, eval, a
// program only known at run time. It looks at the whole line, not at which
// command gets which text, so it says yes too often rather than too rarely.
func runsText(s string) bool {
	p := parseShellDocs(s)
	inVar := slices.ContainsFunc(p.cmds, func(c shCmd) bool { return putsTextInVar(&c) })
	return slices.ContainsFunc(p.cmds, func(c shCmd) bool { return mayRunText(&c, inVar) })
}

// putsTextInVar: `x=$(cat <<EOF …)` or `read x <<EOF`, after which `$x`
// runs the text.
func putsTextInVar(c *shCmd) bool {
	return slices.ContainsFunc(c.words, func(w string) bool {
		return w == "read" || w == "mapfile" || w == "readarray" || (isAssignment(w) && strings.Contains(w, "<<"))
	})
}

func mayRunText(c *shCmd, inVar bool) bool {
	fed := c.pipedIn
	for _, r := range c.redirs {
		if strings.Contains(r.target, ">(") {
			return true
		}
		fed = fed || strings.HasPrefix(r.op, "<")
	}
	first := true // no program yet, only NAME=value and wrappers
	for i, w := range c.words {
		if strings.Contains(w, ">(") {
			return true
		}
		base := cmdBase(w)
		switch _, wrapper := wrappers[base]; {
		case base == "eval" || base == "ssh" || base == "su" || base == "parallel":
			return true
		case base == "source" || (first && base == "."):
			if i+1 < len(c.words) && computedScript(c.words[i+1]) {
				return true
			}
		case shells[base]:
			if shellRunsText(c.words[i+1:], fed || slices.Contains(c.words[:i], "xargs")) {
				return true
			}
		case first && !isAssignment(w) && strings.ContainsAny(w, "$`"):
			// `"$CHROME" --headless` gets no text; `$SHELL <<EOF` does.
			if fed || inVar || slices.ContainsFunc(c.words[i:], computedScript) {
				return true
			}
		case first && (wrapper || base == "env" || isAssignment(w) || strings.HasPrefix(w, "-")):
			continue
		}
		first = false
	}
	return false
}

// shellRunsText: a shell called with args runs text from elsewhere: its
// input, or a script that is put together at run time. fed says that its
// input is text from the line.
func shellRunsText(args []string, fed bool) bool {
	hasC := false
	for j := 0; j < len(args); j++ {
		w := args[j]
		switch {
		case (w == "-o" || w == "+o") && j+1 < len(args):
			j++
		case strings.HasPrefix(w, "--"):
		case strings.HasPrefix(w, "-") || strings.HasPrefix(w, "+"):
			if strings.ContainsRune(w[1:], 's') {
				return true
			}
			hasC = hasC || strings.ContainsRune(w[1:], 'c')
		case hasC:
			return fed || strings.ContainsAny(w, "$`")
		default:
			return computedScript(w)
		}
	}
	return true
}

// computedScript: the script file w is not a plain file: a process or
// command substitution, or a device such as /dev/stdin.
func computedScript(w string) bool {
	return !isFileTarget(w) || w == "-" || strings.ContainsRune(w, '`') || strings.Contains(w, "$(")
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

// readText checks the text of a here-document that isn't run as shell
// commands. A saved file may be run later, and a program may run part of
// what it is given, so each line is still read as a command: on its own, so
// that a quote can't join it to the lines after it, and without expanding
// wildcards, which source code is full of. A command or protected path
// written out plainly is held; a disguised one is not.
func (a *spAnalyzer) readText(t docText, cwd string, depth int) {
	use, vars := a.text, maps.Clone(a.vars)
	a.text = t.use
	defer func() { a.text, a.vars = use, vars }()

	for line := range strings.SplitSeq(strings.ReplaceAll(t.body, "\\\n", ""), "\n") {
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
