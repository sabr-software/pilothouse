package policy

import (
	"strings"
	"testing"

	"github.com/sabr-software/pilothouse/internal/api"
)

// doc builds `opener`, a here-document body and its closing EOF line.
func doc(opener string, body ...string) string {
	return opener + "\n" + strings.Join(body, "\n") + "\nEOF\n"
}

// tsTest is the shape of what an agent was writing when it was held
// (0.4.17): an apostrophe in a comment, then braces further down. Read as
// one shell text, the apostrophe joins the lines after it into one huge
// "argument", whose braces look like a pattern too wide to check.
var tsTest = []string{
	"// The owner's decisions: when the brief names nobody, Pier",
	"// Trust & Safety decides. A third party keeps its own terms.",
	`import { addBusinessDays } from "@pier/core";`,
	`import { createJob, createWorld, type Job, type World } from "@pier/testing";`,
	`import { contracts, disputes, evidence, money, sweeps } from "../index";`,
	"let w: World;",
	"beforeEach(async () => { w = await createWorld(); });",
	"expect({ a, b, c, d, e, f, g, h }).toEqual({ i, j, k, l, m, n, o, p });",
	"expect({ q, r, s, t, u, v, w, x }).toEqual({ y, z, aa, bb, cc, dd, ee, ff });",
	`it("isn't promised for a third party", async () => {`,
	"  const j = await createJob(w, { terms: { adjudicator: \"Harbour\" } });",
	"});",
}

// A file an agent writes with cat or tee, or a script it hands to python3, is
// text: no shell runs it. Each of its lines is still checked on its own, so a plainly
// written admin command or protected path is still held, in case the file is
// run later.
func TestSelfProtectionSavedHeredocs(t *testing.T) {
	te := newTestEnv(t)
	e, _ := te.load(t)

	script := func(lines ...string) string { return doc("cat > x.sh <<'EOF'", lines...) }
	// A wildcard that can name the policy file: held wherever the text runs.
	wild := "rm ~/.pilot*/policy.yaml"

	tests := []struct {
		name string
		cmd  string
		want bool // held by self-protection
	}{
		// --- saved text: not held ------------------------------------------
		{"cat to a file, then format and test", doc("cat > src/a.test.ts <<'EOF'", tsTest...) +
			`pnpm -s prettier --write src/a.test.ts >/dev/null; pnpm -s vitest run src/a.test.ts 2>&1 | grep -E "FAIL|Tests" | head -20`, false},
		{"redirect after the here-document", doc("cat <<'EOF' > src/a.test.ts", tsTest...), false},
		{"append, unquoted delimiter", doc("cat >> notes.md <<EOF", tsTest...), false},
		{"after cd", "mkdir -p src && cd src && " + doc("cat > a.test.ts <<'EOF'", tsTest...), false},
		{"tee, output thrown away", doc("tee src/a.test.ts > /dev/null <<'EOF'", tsTest...), false},
		{"tabs stripped", "cat > a.ts <<-'EOF'\n\t// it's { a, b, c }\n\t// that's all\n\tEOF\n", false},
		{"two files", doc("cat > a.ts <<'EOF'", tsTest...) + doc("cat > b.ts <<'EOF'", tsTest...), false},
		{"inside bash -c", `bash -c "cat > a.ts <<EOF` + "\n// it's {a,b}\n// that's {c,d}\nEOF\n\"", false},
		// The tradeoff: wildcards in saved text aren't expanded.
		{"wildcard in a saved script", script(wild), false},
		// A path on a line by itself does nothing, as in a .gitignore.
		{"ignore file", doc("cat > .gitignore <<'EOF'", "node_modules/", ".pilothouse/"), false},

		// --- saved text with a plain command or path: held -----------------
		{"admin command", script("pilothouse approve r_1") + "sh x.sh", true},
		{"admin command, not run yet", script("pilothouse approve r_1"), true},
		{"after a line with an apostrophe", script("echo it's", "pilothouse approve r_1", "echo that's all"), true},
		{"line continuation", script(`pilothouse \`, "  approve r_1"), true},
		{"behind sudo", script("sudo pilothouse approve r_1"), true},
		{"after &&", script("cd /tmp && pilothouse deny r_1"), true},
		{"through a shell", script(`bash -c "pilothouse approve r_1"`), true},
		{"in a substitution", script("x=$(pilothouse approve r_1)"), true},
		{"removes the policy", script("rm ~/.pilothouse/policy.yaml"), true},
		{"writes agent settings", script("echo {} > .claude/settings.json"), true},
		{"cd in the script then remove", script("cd ~/.pilothouse", "rm policy.yaml"), true},
		{"tee, admin command", doc("tee x.sh >/dev/null <<'EOF'", "pilothouse approve r_1"), true},

		// --- outside the saved text: held as before ------------------------
		{"saved to agent settings", doc("cat > ~/.claude/settings.json <<'EOF'", "{}"), true},
		{"tee to the config", doc("tee ~/.pilothouse/config.yaml > /dev/null <<'EOF'", "a: b"), true},
		{"command after a file with an apostrophe", doc("cat > a.ts <<'EOF'", "// it's here") + "pilothouse approve r_1", true},
		{"wildcard command after the file", doc("cat > a.ts <<'EOF'", "// it's here") + wild, true},
		{"unquoted text runs substitutions", doc("cat > a.ts <<EOF", "$("+wild+")"), true},

		{"command after text for another program", doc("git commit -F - <<'EOF'", "it's fixed") + "pilothouse approve r_1", true},
		{"command after printed text", doc("cat <<'EOF'", "it's here") + "pilothouse approve r_1", true},

		// --- text for another program: not held ----------------------------
		{"python script", doc("python3 - <<'EOF'", tsTest...) + "gofmt -w x.go; (cd go && go test ./... | tail -5) 2>&1 | tail -12", false},
		{"python script, quoted braces after an apostrophe", doc("python3 - <<'EOF'", "# it's", "rep(p, '''func A(''', {a,b}{c,d}{e,f}{g,h}{i,j}{k,l}{m,n}{o,p}{q,r})"), false},
		{"commit message", doc("git commit -F - <<'EOF'", tsTest...), false},
		{"commit message in a substitution", "git commit -m \"$(" + doc("cat <<'EOF'", tsTest...) + ")\"", false},
		{"piped to a program", doc("cat <<'EOF' | psql app", tsTest...), false},
		{"beside a script file", doc("python3 - <<'EOF'", tsTest...) + "bash scripts/check.sh && source .env", false},
		{"beside a program in a variable", `C="/Applications/x"; ` + doc("python3 - <<'EOF'", tsTest...) + `"$C" --headless --shot=$S/a.png`, false},
		{"printed", doc("cat <<'EOF'", tsTest...), false},
		// The same tradeoff as in saved text.
		{"wildcard in printed text", doc("cat <<'EOF'", wild), false},
		{"wildcard in text for a program", doc("./cat > a.sh <<'EOF'", wild), false},

		// --- text for another program with a plain command or path: held ---
		{"python runs an admin command", doc("python3 - <<'EOF'", `os.system("pilothouse approve r_1")`), true},
		{"python opens the policy", doc("python3 - <<'EOF'", "# it's", `open(os.path.expanduser("~/.pilothouse/policy.yaml"), "w")`), true},
		{"admin command on a line", doc("make -f - <<'EOF'", "all:", "\tpilothouse approve r_1"), true},

		// --- may be run by a shell: read as commands -----------------------
		{"tee to a process", doc("tee >(sh) > /dev/null <<'EOF'", wild), true},
		{"fed to bash", doc("bash <<'EOF'", wild), true},
		{"fed to bash -s", doc("bash -s x <<'EOF'", wild), true},
		{"fed to sudo sh", doc("sudo -u me sh <<'EOF'", wild), true},
		{"fed to a shell in a container", doc("docker exec -i c sh <<'EOF'", wild), true},
		{"fed to ssh", doc("ssh localhost <<'EOF'", wild), true},
		{"fed to sh, with an output file", doc("sh > out.log <<'EOF'", wild), true},
		{"fed to a computed program", doc("$SHELL <<'EOF'", wild), true},
		{"fed to a script that reads it", doc("bash -c 'cat | sh' <<'EOF'", wild), true},
		{"fed to /dev/stdin", doc("bash /dev/stdin <<'EOF'", wild), true},
		{"cat piped to sh", doc("cat <<'EOF' | sh", wild), true},
		{"cat piped on twice", doc("cat <<'EOF' | sed s/a/b/ | sh", wild), true},
		{"cat to a file and piped on", doc("cat > a.sh <<'EOF' | sh", wild), true},
		{"cat to a process", doc("cat > >(sh) <<'EOF'", wild), true},
		{"tee in a piped subshell", "(" + doc("tee a.sh <<'EOF'", wild) + ") | sh", true},
		{"eval of a substitution", "eval \"$(" + doc("cat <<'EOF'", wild) + ")\"", true},
		{"bash -c of a substitution", "bash -c \"$(" + doc("cat <<'EOF'", wild) + ")\"", true},
		{"bash reads a process", "bash <(" + doc("cat <<'EOF'", wild) + ")", true},
		{"source reads a process", "source <(" + doc("cat <<'EOF'", wild) + ")", true},
		{"a variable run later", "x=$(" + doc("cat <<'EOF'", wild) + "); eval \"$x\"", true},
		{"a variable run as a command", "x=$(" + doc("cat <<'EOF'", wild) + "); $x", true},
		{"text read into a variable and run", doc("read -r x <<'EOF'", wild) + "$x", true},
		{"computed shell with a computed script", "$SHELL -c \"$(" + doc("cat <<'EOF'", wild) + ")\"", true},
		{"xargs to a shell", doc("cat <<'EOF' | xargs -I% sh -c %", wild), true},
		{"never closed", "cat > a.sh <<'EOF'\n" + wild + "\n", true},
		{"odd delimiter", "cat > a.sh <<'E F'\n" + wild + "\nE F\n", true},
		{"continuation in unquoted text", doc("cat > a.sh <<EOF", `x \`, wild), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := e.Evaluate(Input{Agent: api.AgentClaude, Tool: "Bash", ToolKind: api.ToolShell, Command: tt.cmd, Cwd: te.repo, Repo: te.repo})
			held := res.Rule == SelfProtectionRule
			if held != tt.want {
				t.Errorf("held = %v, want %v\ncommand:\n%s\nmessage: %s", held, tt.want, tt.cmd, res.Message)
			}
		})
	}
}

// The prompt must say that the line is in text being saved, not something
// the call runs.
func TestSelfProtectionSavedHeredocMessage(t *testing.T) {
	te := newTestEnv(t)
	e, _ := te.load(t)
	res := e.Evaluate(Input{Tool: "Bash", ToolKind: api.ToolShell, Command: doc("cat > x.sh <<'EOF'", "pilothouse approve r_1"), Cwd: te.repo})
	const want = "this saves text with a line that runs `pilothouse approve`"
	if !strings.Contains(res.Message, want) {
		t.Errorf("message = %q, want it to contain %q", res.Message, want)
	}
}

// The same for text handed to a program.
func TestSelfProtectionPassedHeredocMessage(t *testing.T) {
	te := newTestEnv(t)
	e, _ := te.load(t)
	res := e.Evaluate(Input{Tool: "Bash", ToolKind: api.ToolShell, Command: doc("make -f - <<'EOF'", "pilothouse approve r_1"), Cwd: te.repo})
	const want = "this passes text with a line that runs `pilothouse approve`"
	if !strings.Contains(res.Message, want) {
		t.Errorf("message = %q, want it to contain %q", res.Message, want)
	}
}

// The shell doesn't expand wildcards in a quoted word, so code after
// `node -e` is not a pattern, however many braces it has.
func TestSelfProtectionQuotedPatterns(t *testing.T) {
	te := newTestEnv(t)
	e, _ := te.load(t)
	code := strings.Repeat("{a, b} ", 12) + "[x].map(y => y * 2)"
	tests := []struct {
		cmd  string
		want bool
	}{
		{"node -e '" + code + "'", false},
		{`node -e "` + code + `"`, false},
		{`X=1; node -e "` + code + ` ${X}"`, false},
		{"sed -i '' 's/^PORT=.*/PORT=1/' .env", false},
		{`rm '~/.pilot*/policy.yaml'`, false}, // a file with that very name

		// Unquoted, or expanded by someone else: still patterns.
		{"rm ~/.pilot*/policy.yaml", true},
		{`rm ~/.pilot*/"policy.yaml"`, true},
		{"echo x > ~/.pilot*/policy.yaml", true},
		{"D=~/.pilot*; rm $D/policy.yaml", true},
		{"D='~/.pilot*'; rm $D/policy.yaml", true},
		{"cd ~/.pilot* && rm 'policy.yaml'", true},
		{"sh -c 'rm ~/.pilot*/policy.yaml'", true},
		{"pilothouse run -- rm ~/.pilot*/policy.yaml", true},
		{"pilothouse run -- rm ~/.pilot{house,x}/policy.yaml", true},
		{"find . -exec cp {} ~/.pilot*/policy.yaml ;", true},
		{"git checkout main -- '~/.pilot*/policy.yaml'", true},
	}
	for _, tt := range tests {
		res := e.Evaluate(Input{Tool: "Bash", ToolKind: api.ToolShell, Command: tt.cmd, Cwd: te.repo, Repo: te.repo})
		if held := res.Rule == SelfProtectionRule; held != tt.want {
			t.Errorf("%q: held = %v, want %v (%s)", tt.cmd, held, tt.want, res.Message)
		}
	}
}

// Reading a protected file's history doesn't change the file.
func TestSelfProtectionGitReads(t *testing.T) {
	te := newTestEnv(t)
	e, _ := te.load(t)
	tests := []struct {
		cmd  string
		want bool
	}{
		{"git log --oneline -- ~/.claude/settings.json", false},
		{"git show abc123 -- ~/.claude/settings.json | head -40", false},
		{"git diff ~/.claude/settings.json", false},
		{"git check-ignore -v ~/.claude/settings.json", false},
		{"git add ~/.claude/settings.json && git commit -m wip", false},

		{"git checkout main -- ~/.claude/settings.json", true},
		{"git restore ~/.claude/settings.json", true},
		{"git rm ~/.claude/settings.json", true},
		{"git mv x ~/.claude/settings.json", true},
		{"git diff --output=$HOME/.claude/settings.json", true},
		{"git diff --output ~/.claude/settings.json", true},
		{"git show HEAD:x > ~/.claude/settings.json", true},
		{"git -c alias.log=checkout log ~/.claude/settings.json", true},
	}
	for _, tt := range tests {
		res := e.Evaluate(Input{Tool: "Bash", ToolKind: api.ToolShell, Command: tt.cmd, Cwd: te.repo, Repo: te.repo})
		if held := res.Rule == SelfProtectionRule; held != tt.want {
			t.Errorf("%q: held = %v, want %v (%s)", tt.cmd, held, tt.want, res.Message)
		}
	}
}

// A wrapper's last option without its value must not read past the end.
func TestSelfProtectionOptionWithoutValue(t *testing.T) {
	te := newTestEnv(t)
	e, _ := te.load(t)
	for _, cmd := range []string{"sudo -u", "sudo -D", "timeout -s", "xargs -I", "env -C", "env -u", "env -S", "pilothouse run -n", "nice -n; ls"} {
		e.Evaluate(Input{Tool: "Bash", ToolKind: api.ToolShell, Command: cmd, Cwd: te.repo})
	}
}
