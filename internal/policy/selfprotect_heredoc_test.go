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

// A file an agent writes with cat or tee is text: it isn't run by that
// command. Each of its lines is still checked on its own, so a plainly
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

		// --- not only saved: read as commands, as before -------------------
		{"tee to a process", doc("tee >(sh) > /dev/null <<'EOF'", wild), true},
		{"fed to bash", doc("bash <<'EOF'", wild), true},
		{"fed to sh, with an output file", doc("sh > out.log <<'EOF'", wild), true},
		{"cat piped to sh", doc("cat <<'EOF' | sh", wild), true},
		{"cat to a file and piped on", doc("cat > a.sh <<'EOF' | sh", wild), true},
		{"cat to a process", doc("cat > >(sh) <<'EOF'", wild), true},
		{"cat to the terminal", doc("cat <<'EOF'", wild), true},
		{"cat to stderr", doc("cat >&2 <<'EOF'", wild), true},
		{"only stderr redirected", doc("cat 2>/dev/null <<'EOF'", wild), true},
		{"file, then stdout moved", doc("cat > a.sh >&2 <<'EOF'", wild), true},
		{"to /dev/stdout", doc("cat > /dev/stdout <<'EOF'", wild), true},
		{"tee in a piped subshell", "(" + doc("tee a.sh <<'EOF'", wild) + ") | sh", true},
		{"tee without a file", doc("tee > /dev/null <<'EOF'", wild), true},
		{"another program", doc("./cat > a.sh <<'EOF'", wild), true},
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
