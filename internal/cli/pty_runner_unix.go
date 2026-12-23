//go:build !windows

package cli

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
	// A PTY only helps when the user is at a terminal. With piped or
	// redirected stdin the PTY would echo the input and never deliver EOF,
	// so a child that reads stdin to the end would hang forever. Decline
	// before anything is started; the caller then runs the command once
	// with plain pipes.
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return errPTYUnavailable
	}

	ptmx, err := pty.Start(cmd)
	if err != nil {
		return fmt.Errorf("%w: %v", errPTYUnavailable, err)
	}
	defer func() { _ = ptmx.Close() }()

	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGWINCH)
	resizeDone := make(chan struct{})
	go func() {
		defer close(resizeDone)
		for range ch {
			_ = pty.InheritSize(os.Stdin, ptmx) // resize errors are harmless
		}
	}()
	ch <- syscall.SIGWINCH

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
		err := cmd.Wait()
		// Finish any resize before closing the PTY: it uses the descriptors
		// of both the PTY and stdin.
		signal.Stop(ch)
		close(ch)
		<-resizeDone
		_ = ptmx.Close() // Force io.Copy to unblock when process exits
		errCh <- err
	}()

	_, _ = io.Copy(out, ptmx)

	return <-errCh
}

// signalOf returns the signal number that terminated the process, if any.
func signalOf(exitErr *exec.ExitError) (int, bool) {
	if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return int(ws.Signal()), true
	}
	return 0, false
}
