//go:build windows

package app

import (
	"io"
	"os/exec"
)

// shellCommand builds the command for the shell-evaluated form of `atrack run`.
func shellCommand(script string) *exec.Cmd {
	return exec.Command("cmd", "/c", script)
}

// runCmdWithPTY has no PTY support on Windows. It never starts the child, so
// the caller runs it once with plain pipes.
func runCmdWithPTY(cmd *exec.Cmd, out io.Writer) error {
	return errPTYUnavailable
}

// signalOf reports no signal on Windows, where processes are not signalled.
func signalOf(exitErr *exec.ExitError) (int, bool) { return 0, false }
