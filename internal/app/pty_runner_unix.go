//go:build !windows

package app

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/creack/pty"
	"golang.org/x/term"
)

// shellCommand builds the command for the shell-evaluated form of `atrack run`.
func shellCommand(script string) *exec.Cmd {
	return exec.Command("sh", "-c", script)
}

// runCmdWithPTY runs cmd attached to a pseudo-terminal, copying its output to
// out. It returns an error wrapping errPTYUnavailable only when the PTY could
// not be started, i.e. before the child process exists; every other error is
// the child's own result and must not trigger a re-run.
func runCmdWithPTY(cmd *exec.Cmd, out io.Writer) error {
	ptmx, err := pty.Start(cmd)
	if err != nil {
		return fmt.Errorf("%w: %v", errPTYUnavailable, err)
	}
	defer func() { _ = ptmx.Close() }()

	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGWINCH)
	go func() {
		for range ch {
			_ = pty.InheritSize(os.Stdin, ptmx) // resize errors are harmless
		}
	}()
	ch <- syscall.SIGWINCH
	defer func() { signal.Stop(ch); close(ch) }()

	// Raw mode only makes sense when stdin is a terminal. The child is already
	// running at this point, so a failure here must not abort the run.
	if oldState, err := term.MakeRaw(int(os.Stdin.Fd())); err == nil {
		defer func() { _ = term.Restore(int(os.Stdin.Fd()), oldState) }()
	}

	go func() {
		_, _ = io.Copy(ptmx, os.Stdin)
	}()

	errCh := make(chan error, 1)
	go func() {
		errCh <- cmd.Wait()
		_ = ptmx.Close() // Force io.Copy to unblock when process exits
	}()

	_, _ = io.Copy(out, ptmx)

	return <-errCh
}
