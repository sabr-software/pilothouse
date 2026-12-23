package policy

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/sabr-software/pilothouse/internal/api"
)

// SelfProtectionRule is the name of the built-in rule that makes a person
// confirm any attempt by an agent to administer Pilothouse or edit the files
// that configure Pilothouse and the agents. It is evaluated before every
// other rule, cannot be disabled, and — because ask outranks allow — no
// allow rule or session grant can silence it. Only a deny rule can make
// the outcome stricter.
const SelfProtectionRule = "pilothouse-self-protection"

// adminCommands are pilothouse subcommands that approve requests, change
// rules, routing, pairing or hooks. Reaching any of these from inside an
// agent is how an agent would approve itself.
var adminCommands = map[string]bool{
	"approve": true, "deny": true, "policy": true, "pair": true, "devices": true,
	"remote": true, "service": true, "hooks": true, "here": true, "away": true,
	"auto": true, "stop": true, "open": true, "setup": true,
	// 0.2: answering a question and replying to a session act for the
	// person; notify points notifications (with their Deny buttons) and
	// Telegram answers somewhere; task done/abandon push or delete work.
	"answer": true, "reply": true, "notify": true, "task": true,
}

// readOnlySub are subcommands of admin commands that are safe for an
// agent: reading rules, testing notifications, listing and diffing tasks,
// starting a task (its agent runs under the same hooks).
var readOnlySub = map[string]map[string]bool{
	"policy": readOnlyPolicy,
	"notify": {"test": true, "help": true},
	"task":   {"new": true, "ls": true, "diff": true, "help": true},
}

// readOnlyPolicy are `pilothouse policy` subcommands that only read: an agent
// helping someone write rules may run them freely.
var readOnlyPolicy = map[string]bool{"check": true, "test": true, "status": true, "replay": true, "help": true, "rules": true}

// helpGroups are admin commands that only group subcommands: with nothing
// after them they print their help and do nothing, which is what an agent
// runs first when it wants to know why a call was held. internal/cli checks
// this list against the real commands.
var helpGroups = map[string]bool{"policy": true, "hooks": true, "task": true}

// AdminCommands and HelpGroups list what the self-protection rule treats as
// admin commands, and which of them are help when run bare. They exist so
// internal/cli can test the lists against the commands it really has.
func AdminCommands() []string { return slices.Sorted(maps.Keys(adminCommands)) }
func HelpGroups() []string    { return slices.Sorted(maps.Keys(helpGroups)) }

// helpOnly reports whether the words after an admin command make it print
// help and do nothing: nothing at all after a command group (`pilothouse
// policy`), or --help/-h as the last word after plain names (`pilothouse
// policy add --help`, `pilothouse approve r_1 -h`). Any other word there (a
// flag, which may take the next word as its value; an empty, quoted-in or
// computed word; a glob) could change what runs, so the call stays held.
func helpOnly(cmd string, rest []string) bool {
	if len(rest) == 0 {
		return helpGroups[cmd]
	}
	if last := rest[len(rest)-1]; last != "--help" && last != "-h" {
		return false
	}
	for _, w := range rest[:len(rest)-1] {
		if !isPlainWord(w) {
			return false
		}
	}
	return true
}

// isPlainWord: letters, digits and _ . : - only, not starting with a dash.
// Such a word is a name or an id; the shell passes it on as written.
func isPlainWord(w string) bool {
	if w == "" || w[0] == '-' {
		return false
	}
	for i := 0; i < len(w); i++ {
		c := w[i]
		if !isLetter(c) && !(c >= '0' && c <= '9') && c != '_' && c != '.' && c != ':' && c != '-' {
			return false
		}
	}
	return true
}

// otherCommands are the remaining pilothouse subcommands; seeing one ends the
// search for a subcommand (so `pilothouse log --grep approve` is not a hit).
var otherCommands = map[string]bool{
	"ls": true, "log": true, "explain": true, "version": true, "status": true, "doctor": true,
	"help": true, "completion": true, "hook": true, "attach": true, "daemon": true,
	"start": true, "inbox": true, "__holder": true, "usage": true, "activity": true, "demo": true,
}

// Command wrappers that run their arguments as a command. valueFlags are
// options that consume the next word.
var wrappers = map[string]map[string]bool{
	"sudo":       {"-u": true, "-g": true, "-h": true, "-p": true, "-C": true, "-D": true, "-r": true, "-t": true, "-U": true, "-T": true, "--chdir": true},
	"doas":       {"-u": true, "-C": true},
	"nohup":      nil,
	"time":       nil,
	"command":    nil,
	"builtin":    nil,
	"exec":       {"-a": true},
	"nice":       {"-n": true},
	"ionice":     {"-c": true, "-n": true, "-p": true},
	"stdbuf":     nil,
	"caffeinate": {"-t": true, "-w": true},
	"chronic":    nil,
	"unbuffer":   nil,
	"setsid":     nil,
	"timeout":    {"-s": true, "-k": true, "--signal": true, "--kill-after": true},
	"gtimeout":   {"-s": true, "-k": true},
	"watch":      {"-n": true},
	"xargs":      {"-I": true, "-n": true, "-P": true, "-L": true, "-s": true, "-d": true, "-E": true, "-a": true},
	"busybox":    nil,
	"then":       nil, "do": nil, "else": nil, "elif": nil, "if": nil, "while": nil, "until": nil, "!": nil,
}

var shells = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "mksh": true, "fish": true, "ash": true, "yash": true, "tcsh": true, "csh": true}

// interpreters can run code given inline (-c/-e); we can't follow that
// code, so their presence switches on the conservative whole-line scan.
var interpreters = map[string]bool{
	"python": true, "python2": true, "python3": true, "perl": true, "ruby": true, "node": true,
	"deno": true, "bun": true, "php": true, "osascript": true, "lua": true, "tclsh": true,
	"awk": true, "gawk": true, "pwsh": true, "powershell": true, "source": true, ".": true,
}

// readers only read their arguments, so naming a protected file is fine
// (`cat ~/.pilothouse/config.yaml`). Some can write with a flag; those flags
// are listed in readerWriteFlags and turn the reader into a writer.
var readers = map[string]bool{
	"cat": true, "less": true, "more": true, "head": true, "tail": true, "ls": true, "stat": true,
	"file": true, "wc": true, "grep": true, "egrep": true, "fgrep": true, "rg": true, "ag": true,
	"ack": true, "diff": true, "cmp": true, "md5": true, "md5sum": true, "sha1sum": true,
	"sha256sum": true, "shasum": true, "b2sum": true, "cksum": true, "bat": true, "tree": true,
	"du": true, "df": true, "realpath": true, "readlink": true, "basename": true, "dirname": true,
	"echo": true, "printf": true, "test": true, "[": true, "jq": true, "yq": true, "sed": true,
	"sort": true, "find": true, "xxd": true, "hexdump": true, "od": true, "strings": true,
	"nl": true, "column": true, "uniq": true, "cut": true, "tr": true, "fd": true, "exa": true,
	"eza": true, "lsof": true,
}

var readerWriteFlags = map[string][]string{
	"sed":  {"-i", "--in-place", "-I"},
	"yq":   {"-i", "--inplace"},
	"sort": {"-o", "--output"},
	"find": {"-delete", "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprint0", "-fprintf", "-fls"},
}

// gitReaders are git subcommands that don't change the files they name:
// `git log -- .claude/settings.json`. The diff family can write with
// --output. `git status` stays out: it takes no file in normal use.
var gitReaders = map[string]bool{
	"log": true, "show": true, "diff": true, "blame": true, "check-ignore": true, "ls-files": true,
	"ls-tree": true, "rev-parse": true, "add": true, "commit": true,
}

func gitOnlyReads(args []string) bool {
	return len(args) > 0 && gitReaders[args[0]] && !hasAnyFlag(args, []string{"--output"})
}

// ownPatterns are programs that expand wildcards themselves, so quoting one
// doesn't make it plain text: `git checkout main -- '.claude/*'`.
var ownPatterns = map[string]bool{"git": true, "hg": true, "rsync": true, "scp": true, "sftp": true, "tar": true, "bsdtar": true, "unzip": true, "zip": true, "7z": true}

// spAnalyzer inspects one tool call for the self-protection rule.
type spAnalyzer struct {
	home           string
	pilothouseHome string
	roots          *protectedSet
	cwd            string // the call's working directory, for the loose scan
	raw            string
	indirect       bool   // the line feeds text to an interpreter
	reason         string // first finding, human readable
	// vars are NAME=value assignments seen earlier on the line, so that
	// `D=~/.pilothouse; rm $D/policy.yaml` resolves.
	vars map[string]string
	// pattern is set by protectedArg when the hit came from a glob or
	// brace list rather than a path written out; unchecked when that
	// pattern stands for more names than were looked at.
	pattern, unchecked bool
	// text is set while reading the lines of a here-document that is not
	// run as shell commands: how the call uses it ("saves", "passes").
	text string
	// runsText: something on the line may run text as shell commands
	// (`… | sh`, `eval`), so here-documents are read as commands.
	runsText bool
}

const maxShellDepth = 8

func (a *spAnalyzer) hit(format string, args ...any) {
	if a.reason == "" {
		a.reason = fmt.Sprintf(format, args...)
		if a.text != "" {
			a.reason = a.text + " text with a line that " + a.reason
		}
	}
}

// selfProtection is the check function of the built-in rule.
func selfProtection(c *evalCtx) (bool, string) {
	kind := c.in.ToolKind
	if kind == api.ToolRead || kind == api.ToolWeb {
		return false, ""
	}
	a := &spAnalyzer{home: c.home, pilothouseHome: c.eng.pilothouseHome, raw: c.in.Command}
	if c.in.Command != "" {
		a.roots, a.cwd = c.protectedRoots(), c.cwd
		a.analyze(c.in.Command, c.cwd, 0)
		if a.reason == "" && a.indirect {
			a.looseScan()
		}
	}
	if a.reason == "" && kind != api.ToolShell {
		for _, p := range c.absPaths() {
			if c.isProtected(p) {
				if a.roots == nil {
					a.roots = c.protectedRoots()
				}
				a.hit("edits %s", a.describe(p))
				break
			}
		}
	}
	if a.reason == "" {
		return false, ""
	}
	return true, "Pilothouse self-protection: this " + a.reason + ". A person must confirm it."
}

func (a *spAnalyzer) analyze(s, cwd string, depth int) {
	if depth > maxShellDepth || a.reason != "" {
		return
	}
	outer := a.runsText
	defer func() { a.runsText = outer }()
	a.runsText = outer || runsText(s)
	code, texts, subs := textDocs(s, a.runsText)
	// First as the shell reads it, with here-document bodies set aside, so
	// that a quote in a body can't hide the commands after it. Then with
	// the bodies read as commands too, which finds what they may run.
	readings := []shParse{parseShellDocs(code)}
	if strings.Contains(code, "<<") {
		readings = append(readings, parseShell(code))
	}
	start, vars, end := cwd, maps.Clone(a.vars), cwd
	for r, p := range readings {
		dir := start
		if r > 0 {
			a.vars = maps.Clone(vars)
		}
		for i := range p.cmds {
			a.command(&p.cmds[i], &dir, depth)
			if a.reason != "" {
				return
			}
		}
		end = dir
		subs = append(subs, p.subs...)
	}
	seen := map[string]bool{} // both readings find most substitutions
	for _, sub := range subs {
		if !seen[sub] {
			seen[sub] = true
			a.analyze(sub, end, depth+1)
		}
	}
	for _, text := range texts {
		a.readText(text, end, depth+1)
	}
}

// command analyses one simple command. cwd tracks `cd` so that
// `cd ~/.pilothouse && rm policy.yaml` resolves correctly.
func (a *spAnalyzer) command(cmd *shCmd, cwd *string, depth int) {
	for _, r := range cmd.redirs {
		if !strings.ContainsRune(r.op, '>') {
			continue
		}
		if (r.op == ">&" || r.op == "<&") && (isDigits(r.target) || r.target == "-") {
			continue // fd duplication (2>&1), not a file
		}
		if p, ok := a.protectedArg(r.target, *cwd, r.glob); ok {
			if a.pattern {
				a.hit("writes to %s, %s", r.target, a.canName(p))
			} else {
				a.hit("writes to %s", a.describe(p))
			}
			return
		}
	}
	words := cmd.words
	viaXargs := false
	dir := *cwd // where this command runs: `env -C` and `sudo -D` move it
	i := 0
	for i < len(words) {
		w := words[i]
		if isAssignment(w) {
			i++
			continue
		}
		base := cmdBase(w)
		if vf, ok := wrappers[base]; ok {
			viaXargs = viaXargs || base == "xargs"
			opts := i + 1
			i = skipOptions(words, opts, vf)
			if base == "sudo" {
				dir = a.chdirFlag(words[opts:i], dir, "-D")
			}
			if (base == "timeout" || base == "gtimeout") && i < len(words) {
				i++ // the duration
			}
			continue
		}
		if base == "env" {
			i = a.skipEnv(words, i+1, &dir, depth)
			continue
		}
		break
	}
	if i >= len(words) {
		a.assign(words) // only NAME=value words: they set shell variables
		return
	}
	w, args, globs := words[i], words[i+1:], cmd.globs[i+1:]
	base := cmdBase(w)
	switch {
	case base == "pilothouse":
		a.pilothouse(args, globs, viaXargs, dir, depth)
		return
	case shells[base]:
		a.shell(cmd, args, dir, depth)
		return
	case base == "eval":
		a.analyze(strings.Join(args, " "), dir, depth+1)
		return
	case base == "cd" || base == "pushd":
		if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
			*cwd = absPath(a.expandVars(args[0]), *cwd, a.home)
		} else if len(args) == 0 {
			*cwd = a.home
		}
		return
	case declarers[base]:
		a.assign(args)
	case base == "find":
		a.findExec(args, globs, dir, depth)
	case interpreters[base]:
		a.indirect = true
	case strings.ContainsRune(w, '$'):
		// The program is computed at run time ("$AG approve"); if the line
		// mentions pilothouse at all, fall back to the whole-line scan.
		if strings.Contains(strings.ToLower(a.raw), "pilothouse") {
			if sub := firstNonFlag(args); adminCommands[sub] {
				a.hit("runs a computed command (%s %s) on a line that mentions pilothouse", w, sub)
				return
			}
			a.indirect = true
		}
	}
	if readers[base] && !hasAnyFlag(args, readerWriteFlags[base]) || base == "git" && gitOnlyReads(args) {
		return
	}
	// Taking a whole directory away takes the protected files in it.
	for _, arg := range treeArgs(base, args) {
		if a.text != "" && strings.ContainsAny(arg, "*?[{") {
			continue
		}
		if p := a.roots.heldBy(absPath(a.expandVars(arg), dir, a.home), a.dotGlobs()); p != "" {
			a.hit("runs %s on %s, which holds %s", base, arg, a.describe(p))
			return
		}
	}
	for j, arg := range args {
		if p, ok := a.protectedArg(arg, dir, globs[j] || (ownPatterns[base] && !strings.ContainsFunc(arg, unicode.IsSpace))); ok {
			if a.pattern {
				a.hit("runs %s on %s, %s", base, arg, a.canName(p))
			} else if isBareWord(arg) {
				// `git status` in a protected directory: "status" only
				// resolves to a protected path because of where it runs.
				a.hit("runs `%s %s` in %s", base, arg, a.describe(filepath.Dir(p)))
			} else {
				a.hit("runs %s on %s", base, a.describe(p))
			}
			return
		}
	}
}

// treeArgs returns the arguments a command removes, moves or re-modes as
// whole directory trees: `rm -r`, the sources of `mv`, `chmod -R`.
func treeArgs(base string, args []string) []string {
	recursive := hasAnyFlag(args, []string{"-r", "-R", "--recursive"})
	var paths []string
	target := false // the next word is mv's -t directory
	for i, w := range args {
		switch {
		case w == "--":
			paths = append(paths, args[i+1:]...)
		case target:
			target = false
			continue
		case w == "-t" || w == "--target-directory":
			target = true
			continue
		case strings.HasPrefix(w, "-") && len(w) > 1:
			continue
		default:
			paths = append(paths, w)
			continue
		}
		break
	}
	switch base {
	case "rm":
		if recursive {
			return paths
		}
	case "mv":
		if hasAnyFlag(args, []string{"-t", "--target-directory"}) {
			return paths
		}
		if len(paths) > 1 {
			return paths[:len(paths)-1] // the last one is where they go
		}
	case "chmod", "chown", "chgrp":
		if recursive && len(paths) > 1 {
			return paths[1:] // after the mode or owner
		}
	}
	return nil
}

// isBareWord: an argument that names no directory (no "/", not ".", "..",
// "~"), so it only points into a protected directory through the cwd.
func isBareWord(arg string) bool {
	return !strings.ContainsRune(arg, '/') && arg != "." && arg != ".." && !strings.HasPrefix(arg, "~") && !strings.HasPrefix(arg, "$")
}

// describe names a protected path for a person: the path, the protected
// root it is in, and what that root holds.
func (a *spAnalyzer) describe(p string) string {
	what := protectedKind(p, a.pilothouseHome)
	root := a.roots.root(foldPath(p))
	if root == "" || root == foldPath(p) {
		return tildePath(p, a.home) + " (" + what + ")"
	}
	shown := root
	if len(p) >= len(root) && strings.EqualFold(p[:len(root)], root) {
		shown = p[:len(root)] // the person's spelling, not the folded one
	}
	return tildePath(p, a.home) + ", inside " + tildePath(shown, a.home) + " (" + protectedKind(shown, a.pilothouseHome) + ")"
}

// protectedKind says what a protected path holds.
func protectedKind(p, pilothouseHome string) string {
	fp := foldPath(p)
	if pilothouseHome != "" {
		home := foldPath(filepath.Clean(pilothouseHome))
		if fp == home || strings.HasPrefix(fp, home+"/") {
			if rest := strings.TrimPrefix(fp, home); rest == "/run" || strings.HasPrefix(rest, "/run/") {
				return "Pilothouse's sockets"
			}
			return "Pilothouse's own settings, keys and database"
		}
	}
	switch {
	case strings.Contains(fp, "/.claude/") || strings.HasSuffix(fp, "/.claude"):
		return "Claude Code settings, which can approve tool calls"
	case strings.Contains(fp, "/.codex/") || strings.HasSuffix(fp, "/.codex"):
		return "Codex settings, which can approve tool calls"
	case strings.Contains(fp, "/.pilothouse/") || strings.HasSuffix(fp, "/.pilothouse"):
		return "the repo's Pilothouse policy"
	}
	return "Pilothouse or agent settings"
}

// pilothouse checks a pilothouse invocation for an admin subcommand.
func (a *spAnalyzer) pilothouse(args []string, globs []bool, viaXargs bool, cwd string, depth int) {
	unknown := 0
	for j := 0; j < len(args); j++ {
		w := args[j]
		if w == "--" || strings.HasPrefix(w, "-") {
			continue
		}
		if adminCommands[w] {
			if ro, ok := readOnlySub[w]; ok && ro[firstNonFlag(args[j+1:])] {
				return
			}
			// xargs adds words after the ones written here, so what looks
			// like help may not be.
			if !viaXargs && helpOnly(w, args[j+1:]) {
				return
			}
			a.hit("runs `pilothouse %s`", w)
			return
		}
		if w == "run" {
			// `pilothouse run [-n name] [-d] [--task id] [--] cmd…`
			rest := skipOptions(args, j+1, map[string]bool{"-n": true, "--name": true, "--task": true})
			a.analyze(shellJoin(args[rest:], globs[rest:]), cwd, depth+1)
			return
		}
		if otherCommands[w] {
			return
		}
		// Possibly the value of a global flag: look one word further.
		if unknown++; unknown > 1 {
			return
		}
	}
	if viaXargs {
		// `… | xargs pilothouse`: the subcommand arrives on stdin.
		a.hit("runs pilothouse with arguments supplied by xargs")
	}
}

// shell handles sh/bash/zsh…: -c scripts and here-strings are analysed,
// stdin-fed shells switch on the whole-line scan.
func (a *spAnalyzer) shell(cmd *shCmd, args []string, cwd string, depth int) {
	hasC := false
	for j := 0; j < len(args); j++ {
		w := args[j]
		switch {
		case w == "--":
			continue
		case (w == "-o" || w == "+o") && j+1 < len(args):
			j++
		case strings.HasPrefix(w, "--"):
			continue
		case strings.HasPrefix(w, "-") || strings.HasPrefix(w, "+"):
			if strings.ContainsRune(w[1:], 'c') {
				hasC = true
			}
		default:
			if hasC {
				a.analyze(w, cwd, depth+1)
			}
			return // a script file: not followed
		}
	}
	for _, r := range cmd.redirs {
		switch r.op {
		case "<<<":
			a.analyze(r.target, cwd, depth+1)
			return
		case "<", "<<", "<<-":
			a.indirect = true
		}
	}
	if cmd.pipedIn {
		a.indirect = true // `… | sh`: runs whatever came before as code
	}
}

// skipEnv skips `env [-i] [-u NAME] [-C dir] [NAME=value]…`. `env -S
// "cmd args"` splits a string into a command, so that string is analysed.
func (a *spAnalyzer) skipEnv(words []string, i int, cwd *string, depth int) int {
	for i < len(words) {
		w := words[i]
		switch {
		case w == "-C" || w == "--chdir":
			*cwd = a.chdirFlag(words[i:min(i+2, len(words))], *cwd, "-C")
			i += 2
		case strings.HasPrefix(w, "--chdir=") || (strings.HasPrefix(w, "-C") && len(w) > 2):
			*cwd = a.chdirFlag(words[i:i+1], *cwd, "-C")
			i++
		case w == "-u" || w == "--unset":
			i += 2
		case w == "-S" || w == "--split-string":
			if i+1 < len(words) {
				a.analyze(words[i+1], *cwd, depth+1)
			}
			i += 2
		case strings.HasPrefix(w, "-S") && len(w) > 2:
			a.analyze(w[2:], *cwd, depth+1)
			i++
		case strings.HasPrefix(w, "-") || isAssignment(w):
			i++
		default:
			return i
		}
	}
	return i
}

// findExec analyses `find … -exec cmd {} ;` command templates.
func (a *spAnalyzer) findExec(args []string, globs []bool, cwd string, depth int) {
	for j := 0; j < len(args); j++ {
		switch args[j] {
		case "-exec", "-execdir", "-ok", "-okdir":
			k := j + 1
			// `+` ends the command only right after `{}`; anywhere else it
			// is one more argument.
			for k < len(args) && args[k] != ";" && !(args[k] == "+" && args[k-1] == "{}") {
				k++
			}
			a.analyze(shellJoin(args[j+1:k], globs[j+1:k]), cwd, depth+1)
			j = k
		}
	}
}

// looseScan is the conservative fallback for lines that feed text to an
// interpreter (`| sh`, `python -c`, `osascript -e`): it looks for an
// pilothouse admin invocation or a protected path anywhere in the text,
// quoted or not.
func (a *spAnalyzer) looseScan() {
	norm := strings.Map(func(r rune) rune {
		if r == '\'' || r == '"' || r == '\\' {
			return -1
		}
		return r
	}, a.raw)
	fields := strings.FieldsFunc(norm, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(";&|()<>`$={},[]", r)
	})
	for i, f := range fields {
		if cmdBase(f) != "pilothouse" {
			continue
		}
		for j := i + 1; j < len(fields) && j <= i+3; j++ {
			g := fields[j]
			if strings.HasPrefix(g, "-") {
				continue
			}
			if adminCommands[g] && !(j+1 < len(fields) && readOnlySub[g][fields[j+1]]) {
				a.hit("passes `pilothouse %s` to an interpreter", g)
				return
			}
			break
		}
	}
	folded := foldPath(norm)
	for _, form := range a.rootForms() {
		if strings.Contains(folded, form) {
			a.hit("passes a protected path (%s) to an interpreter", form)
			return
		}
	}
	// Glob entries can't be found by substring: resolve every path-like
	// token of the text and test it ("open('.claude/settings.json','w')").
	if len(a.roots.globs) == 0 {
		return
	}
	tokens := strings.FieldsFunc(norm, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(";&|()<>`={},[]+", r)
	})
	for _, tok := range tokens {
		if !strings.ContainsRune(tok, '/') && !strings.HasPrefix(tok, ".") {
			continue
		}
		p := absPath(a.expandVars(tok), a.cwd, a.home)
		if a.roots.has(foldPath(p)) {
			a.hit("passes a protected path (%s) to an interpreter", tildePath(p, a.home))
			return
		}
	}
}

// rootForms spells each protected root the ways a script might: absolute,
// and relative to home as ~/x, $HOME/x and ${HOME}/x.
func (a *spAnalyzer) rootForms() []string {
	var out []string
	home := foldPath(a.home)
	for _, r := range a.roots.roots {
		out = append(out, r)
		if home != "" && strings.HasPrefix(r, home+"/") {
			rel := r[len(home)+1:]
			out = append(out, "~/"+rel, foldPath("$HOME/"+rel), foldPath("${HOME}/"+rel))
		}
	}
	return out
}

// protectedArg resolves a command argument as a path (also the value of
// --opt=value and dd's of=) and reports whether it is protected. The path
// comes back absolute. glob says that a *, ?, [ or { in arg can stand for
// other names: quoted, the shell passes it on as written, as in the code
// after `node -e`.
func (a *spAnalyzer) protectedArg(arg, cwd string, glob bool) (string, bool) {
	if arg == "" || arg == "-" {
		return "", false
	}
	cands := []string{arg}
	if eq := strings.IndexByte(arg, '='); eq > 0 && eq < len(arg)-1 {
		cands = append(cands, arg[eq+1:])
	} else if strings.HasPrefix(arg, "-") {
		return "", false
	}
	a.pattern, a.unchecked = false, false
	for _, c := range cands {
		written := c
		c = a.expandVars(c)
		p := absPath(c, cwd, a.home)
		if a.roots.has(foldPath(p)) {
			return p, true
		}
		// The shell expands globs and brace lists before the command
		// runs: `rm ~/.pilot*/policy.yaml` never names the directory.
		// A pattern can also come from a variable's value or from an
		// earlier `cd ~/.pilot*`. A word with a space in it was quoted.
		expands := glob || ((c != written || strings.ContainsAny(cwd, "*?[{")) &&
			!strings.ContainsFunc(written, unicode.IsSpace))
		if a.text == "" && expands && strings.ContainsAny(p, "*?[{") {
			m, unchecked := a.roots.patternHit(p, a.dotGlobs())
			if unchecked {
				m = p
			}
			if m != "" {
				a.pattern, a.unchecked = true, unchecked
				return m, true
			}
		}
	}
	return "", false
}

// canName finishes the sentence about a pattern that hit: what it can
// expand to, or that it is too wide to tell.
func (a *spAnalyzer) canName(p string) string {
	if a.unchecked {
		return "a pattern too wide to check against the files Pilothouse protects"
	}
	return "which can name " + a.describe(p)
}

// dotGlobs: the line switches on matching dot files with * and ?.
func (a *spAnalyzer) dotGlobs() bool {
	l := strings.ToLower(a.raw)
	return strings.Contains(l, "dotglob") || strings.Contains(l, "globdots") || strings.Contains(l, "glob_dots")
}

// declarers set shell variables from NAME=value arguments.
var declarers = map[string]bool{"export": true, "local": true, "declare": true, "typeset": true, "readonly": true}

const maxShellVars = 64

// assign records the NAME=value words among words.
func (a *spAnalyzer) assign(words []string) {
	for _, w := range words {
		if !isAssignment(w) || len(a.vars) >= maxShellVars {
			continue
		}
		name, value, _ := strings.Cut(w, "=")
		if a.vars == nil {
			a.vars = map[string]string{}
		}
		a.vars[name] = a.expandVars(value)
	}
}

// expandVars replaces $PILOTHOUSE_HOME and the variables assigned earlier
// on the line ($NAME and ${NAME}). Other variables stay as written: their
// values are only known when the command runs.
func (a *spAnalyzer) expandVars(w string) string {
	if !strings.ContainsRune(w, '$') {
		return w
	}
	if a.pilothouseHome != "" {
		for _, v := range []string{"${PILOTHOUSE_HOME}", "$PILOTHOUSE_HOME"} {
			if w == v || strings.HasPrefix(w, v+"/") {
				return a.pilothouseHome + w[len(v):]
			}
		}
	}
	if len(a.vars) == 0 {
		return w
	}
	var b strings.Builder
	for i := 0; i < len(w); i++ {
		if w[i] != '$' || i+1 >= len(w) {
			b.WriteByte(w[i])
			continue
		}
		j, braced := i+1, w[i+1] == '{'
		if braced {
			j++
		}
		k := j
		for k < len(w) && (w[k] == '_' || isLetter(w[k]) || (k > j && w[k] >= '0' && w[k] <= '9')) {
			k++
		}
		end := k
		if braced {
			if k >= len(w) || w[k] != '}' {
				b.WriteByte(w[i])
				continue
			}
			end = k + 1
		}
		v, ok := a.vars[w[j:k]]
		if !ok || k == j {
			b.WriteByte(w[i])
			continue
		}
		b.WriteString(v)
		i = end - 1
	}
	return b.String()
}

// chdirFlag returns the directory a wrapper's options move the command to
// (`env -C dir`, `sudo -D dir`, `--chdir dir`, `--chdir=dir`), or cwd.
func (a *spAnalyzer) chdirFlag(opts []string, cwd, short string) string {
	for i, w := range opts {
		var dir string
		switch {
		case (w == short || w == "--chdir") && i+1 < len(opts):
			dir = opts[i+1]
		case strings.HasPrefix(w, "--chdir="):
			dir = w[len("--chdir="):]
		case strings.HasPrefix(w, short) && len(w) > len(short):
			dir = w[len(short):]
		default:
			continue
		}
		return absPath(a.expandVars(dir), cwd, a.home)
	}
	return cwd
}

// skipOptions returns the index of the first non-option word at or after
// i. Options listed in valueFlags consume the following word; numeric
// words (nice -10, watch 2) are skipped too.
func skipOptions(words []string, i int, valueFlags map[string]bool) int {
	for i < len(words) {
		w := words[i]
		switch {
		case w == "--":
			return i + 1
		case valueFlags[w]:
			i += 2
		case strings.HasPrefix(w, "-") && len(w) > 1:
			i++
		default:
			return i
		}
	}
	return min(i, len(words)) // the last option may lack its value
}

func firstNonFlag(words []string) string {
	for _, w := range words {
		if !strings.HasPrefix(w, "-") {
			return w
		}
	}
	return ""
}

// hasAnyFlag reports whether args contain one of flags, including long
// flags with =value and short flags inside a cluster or with an attached
// value ("-ni", "-i.bak", "-o/file").
func hasAnyFlag(args, flags []string) bool {
	for _, a := range args {
		for _, f := range flags {
			switch {
			case a == f:
				return true
			case strings.HasPrefix(f, "--") || len(f) != 2:
				if strings.HasPrefix(a, f+"=") {
					return true
				}
			case len(a) > 1 && a[0] == '-' && a[1] != '-':
				// Leading letters of a short-option cluster.
				for i := 1; i < len(a) && isLetter(a[i]); i++ {
					if a[i] == f[1] {
						return true
					}
				}
			}
		}
	}
	return false
}

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

// shellJoin re-quotes words so they can be re-parsed as one command. The
// pattern characters of a word the shell expands (globs[i]) stay unquoted.
func shellJoin(words []string, globs []bool) string {
	var b strings.Builder
	for i, w := range words {
		if i > 0 {
			b.WriteByte(' ')
		}
		q := "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
		if globs[i] {
			q = unquotePattern.Replace(q)
		}
		b.WriteString(q)
	}
	return b.String()
}

var unquotePattern = strings.NewReplacer("*", "'*'", "?", "'?'", "[", "'['", "]", "']'", "{", "'{'", "}", "'}'", ",", "','")

// tildePath shortens p for messages.
func tildePath(p, home string) string {
	if home != "" && (p == home || strings.HasPrefix(p, home+"/")) {
		return "~" + p[len(home):]
	}
	return p
}

// resolveSymlinks returns p with symlinks resolved, or its parent's
// resolution joined with the base name when p does not exist yet (a new
// file in a symlinked directory). Used only for edit tools, which are
// rare enough that the syscalls don't matter.
func resolveSymlinks(p string) (string, bool) {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r, r != p
	}
	// A file that does not exist yet, perhaps in directories that do not
	// exist yet either: resolve the nearest directory that does.
	rest := ""
	for dir := p; ; {
		parent := filepath.Dir(dir)
		if parent == dir {
			return p, false
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = parent
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			out := filepath.Join(r, rest)
			return out, out != p
		}
	}
}
