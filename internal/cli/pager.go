package cli

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"

	"github.com/sabr-software/pilothouse/internal/termsafe"
)

// A long task diff scrolls off a terminal, so it is paged the way `git
// diff` pages itself. Paging only ever applies to a terminal: a pipe, a
// redirect or a test buffer keeps the plain stream so the output can be
// captured and compared.

// defaultPager is what git falls back to when nothing names a pager.
const defaultPager = "less"

// lessFlags is LESS for a pager started without one, as git sets it. -F
// quits at the first screenful so a short diff leaves the terminal
// untouched, -R passes colours through, and -X skips the
// initialise/deinitialise sequence that would clear the screen on exit.
const lessFlags = "FRX"

// paged runs write for output that is data when piped and text when read.
// Piped, a patch must stay byte for byte the patch. On a terminal it goes
// through a pager, with the control characters in it shown: an agent wrote
// those lines, and `less -r` or `cat` would hand them to the terminal. That
// is also why the diff isn't coloured: git's colours are escape sequences
// that can't be told from ones in the file.
func paged(w io.Writer, write func(io.Writer) error) error {
	if !outIsTerminal(w) {
		return write(w)
	}
	dst, finish := startPager(w)
	sw := termsafe.NewWriter(dst)
	err := errors.Join(write(sw), sw.Flush())
	if finish() {
		return nil // the reader had seen enough
	}
	return err
}

// startPager starts the person's pager on the terminal w. It returns where
// to write, and a finish func that waits for the pager and reports whether
// it was left before the end. Every failure to page falls back to w itself:
// someone who asked to see a diff would rather read it unpaged than be told
// their pager is broken.
func startPager(w io.Writer) (io.Writer, func() (quit bool)) {
	plain := func() bool { return false }
	cmd := pagerCommand(pagerEnv())
	if cmd == nil {
		return w, plain
	}
	cmd.Stdout, cmd.Stderr = w, os.Stderr
	if _, set := os.LookupEnv("LESS"); !set {
		cmd.Env = append(os.Environ(), "LESS="+lessFlags)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return w, plain
	}
	if err := cmd.Start(); err != nil {
		return w, plain
	}
	// Ctrl-C goes to the pager too, where it stops a search. Dying from it
	// here would leave less on the terminal without its parent.
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	pipe := &pagerPipe{w: stdin}
	return pipe, func() bool {
		// Closing stdin is what tells the pager the diff is over. Its exit
		// status is dropped on purpose: the command's status has to describe
		// the diff, not how the reader left the pager.
		_ = stdin.Close()
		_ = cmd.Wait()
		signal.Stop(interrupt)
		return pipe.closed || len(interrupt) > 0
	}
}

// pagerPipe writes to the pager and remembers whether the pager went away
// while there was more to read, which stops git with an error.
type pagerPipe struct {
	w      io.Writer
	closed bool
}

func (p *pagerPipe) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	if errors.Is(err, syscall.EPIPE) {
		p.closed = true
	}
	return n, err
}

// pagerEnv resolves the pager the way git does: GIT_PAGER wins over PAGER,
// and an explicitly empty value means "never page".
func pagerEnv() string {
	for _, key := range []string{"GIT_PAGER", "PAGER"} {
		if v, set := os.LookupEnv(key); set {
			return v
		}
	}
	return defaultPager
}

// pagerCommand is the command for prog, or nil for no paging. Like git, it
// asks a shell only when prog needs one, so that a missing pager is noticed
// before anything is written to it.
func pagerCommand(prog string) *exec.Cmd {
	if strings.ContainsAny(prog, "|&;<>()$`\\\"'*?[#~=%\n") {
		return exec.Command("sh", "-c", prog)
	}
	argv := strings.Fields(prog)
	if len(argv) == 0 || prog == "cat" {
		return nil
	}
	if _, err := exec.LookPath(argv[0]); err != nil {
		return nil
	}
	return exec.Command(argv[0], argv[1:]...)
}
