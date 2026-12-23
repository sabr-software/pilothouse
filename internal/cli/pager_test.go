package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// onTerminal makes every writer count as a terminal, read with the given
// pager settings; nil leaves a variable unset.
func onTerminal(t *testing.T, gitPager, pager *string) {
	t.Helper()
	saved := outIsTerminal
	t.Cleanup(func() { outIsTerminal = saved })
	outIsTerminal = func(io.Writer) bool { return true }
	for key, v := range map[string]*string{"GIT_PAGER": gitPager, "PAGER": pager} {
		t.Setenv(key, "") // restores the variable after the test
		if v == nil {
			os.Unsetenv(key)
		} else {
			os.Setenv(key, *v)
		}
	}
}

func str(s string) *string { return &s }

func writeText(s string) func(io.Writer) error {
	return func(w io.Writer) error {
		_, err := io.WriteString(w, s)
		return err
	}
}

// marking is a pager that prefixes every line, so a test can tell a paged
// diff from a plain one. Its quotes need a shell.
const marking = "sed 's/^/paged: /'"

func TestPagedOutput(t *testing.T) {
	const text = "one\ntwo\n"
	const marked = "paged: one\npaged: two\n"
	for _, tc := range []struct {
		name            string
		gitPager, pager *string
		want            string
	}{
		{"PAGER", nil, str(marking), marked},
		{"GIT_PAGER beats PAGER", str(marking), str("false"), marked},
		{"empty PAGER disables", nil, str(""), text},
		{"empty GIT_PAGER disables", str(""), str(marking), text},
		{"blank", nil, str("  "), text},
		{"cat", nil, str("cat"), text},
		{"without a shell", nil, str("sed -n 2p"), "two\n"},
		{"missing pager", nil, str("pilothouse-no-such-pager -x"), text},
	} {
		t.Run(tc.name, func(t *testing.T) {
			onTerminal(t, tc.gitPager, tc.pager)
			var b strings.Builder
			if err := paged(&b, writeText(text)); err != nil {
				t.Fatal(err)
			}
			if b.String() != tc.want {
				t.Errorf("got %q, want %q", b.String(), tc.want)
			}
		})
	}
}

func TestPagerDefaultsToLess(t *testing.T) {
	onTerminal(t, nil, nil)
	if got := pagerEnv(); got != "less" {
		t.Errorf("pager = %q", got)
	}
}

// PAGER=less is common, and needs the flags git gives it; a person's own
// LESS stays.
func TestPagerLessFlags(t *testing.T) {
	onTerminal(t, nil, str(`cat >/dev/null; echo "$LESS"`))
	for _, own := range []string{"", "-S"} {
		t.Setenv("LESS", own)
		want := own
		if own == "" {
			os.Unsetenv("LESS")
			want = lessFlags
		}
		var b strings.Builder
		if err := paged(&b, writeText("x\n")); err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(b.String()); got != want {
			t.Errorf("LESS = %q, want %q", got, want)
		}
	}
}

// Output that isn't read on a terminal is never paged.
func TestPipedOutputIsNotPaged(t *testing.T) {
	onTerminal(t, nil, str(marking))
	outIsTerminal = func(io.Writer) bool { return false }
	var b strings.Builder
	if err := paged(&b, writeText("one\n")); err != nil || b.String() != "one\n" {
		t.Errorf("got %q, %v", b.String(), err)
	}
}

// A patch stays the patch in a pipe; on a terminal its control characters
// are shown, with a pager or without.
func TestPagedControlCharacters(t *testing.T) {
	patch := "+echo \x1b]52;c;ZXZpbA==\x07\r\n+caf\u00e9\tend\r"
	const shown = "+echo ␛]52;c;ZXZpbA==␇\n+caf\u00e9\tend␍"
	for _, tc := range []struct {
		name, pager string
		tty         bool
		want        string
	}{
		{"piped", marking, false, patch},
		{"terminal", "", true, shown},
		{"pager", "cat -u", true, shown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			onTerminal(t, nil, str(tc.pager))
			outIsTerminal = func(io.Writer) bool { return tc.tty }
			var b strings.Builder
			err := paged(&b, func(w io.Writer) error {
				for i := 0; i < len(patch); i += 3 {
					if _, err := io.WriteString(w, patch[i:min(i+3, len(patch))]); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := b.String(); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// Leaving the pager before the end stops the program that writes, as with
// `git diff`: that is not an error. Its own failures still are.
func TestPagerLeftEarly(t *testing.T) {
	onTerminal(t, nil, str("sed 1q"))
	var b strings.Builder
	err := paged(&b, func(w io.Writer) error {
		cmd := exec.Command("sh", "-c", "while echo line; do :; done")
		cmd.Stdout = w
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("git diff: %w", err)
		}
		return nil
	})
	if err != nil {
		t.Errorf("leaving the pager: %v", err)
	}
	if b.String() != "line\n" {
		t.Errorf("got %q", b.String())
	}

	failed := errors.New("bad revision")
	if err := paged(&b, func(io.Writer) error { return failed }); !errors.Is(err, failed) {
		t.Errorf("err = %v, want %v", err, failed)
	}
}
