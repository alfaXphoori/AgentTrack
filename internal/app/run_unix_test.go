//go:build !windows

package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

// withStdin swaps os.Stdin for the duration of a test.
func withStdin(t *testing.T, f *os.File) {
	t.Helper()
	old := os.Stdin
	os.Stdin = f
	t.Cleanup(func() { os.Stdin = old })
}

// runWithTimeout fails the test instead of hanging forever.
func runWithTimeout(t *testing.T, spec runSpec, out *bytes.Buffer) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- executeRun(spec, out) }()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("atrack run hung")
		return nil
	}
}

// Piped stdin must reach the child with a proper EOF (no PTY in between).
func TestExecuteRunPipedStdinDoesNotHang(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.WriteString("hi\n")
	w.Close()
	withStdin(t, r)

	var out bytes.Buffer
	if err := runWithTimeout(t, runSpec{argv: []string{"cat"}}, &out); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if got := strings.Count(out.String(), "hi"); got != 1 {
		t.Fatalf("output %q: got %d copies of the input, want 1", out.String(), got)
	}
}

// Under a real terminal the PTY path is used and must still run the
// command exactly once and return its exit code.
func TestExecuteRunUnderTTYRunsOnce(t *testing.T) {
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Skipf("no pty available: %v", err)
	}
	defer ptmx.Close()
	defer tty.Close()
	withStdin(t, tty)

	counter := filepath.Join(t.TempDir(), "count")
	var out bytes.Buffer
	err = runWithTimeout(t, runSpec{argv: []string{"sh", "-c", `echo x >> "$1"; echo ran; exit 3`, "sh", counter}}, &out)
	if got := exitCodeOf(err); got != 3 {
		t.Fatalf("exit code = %d (err %v), want 3", got, err)
	}
	data, _ := os.ReadFile(counter)
	if n := strings.Count(string(data), "x"); n != 1 {
		t.Fatalf("command ran %d times under a TTY, want 1", n)
	}
	if !strings.Contains(out.String(), "ran") {
		t.Fatalf("PTY output not captured: %q", out.String())
	}
}

func TestExitCodesFollowShellConventions(t *testing.T) {
	notExec := filepath.Join(t.TempDir(), "script")
	if err := os.WriteFile(notExec, []byte("#!/bin/sh\necho hi\n"), 0644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		spec runSpec
		want int
	}{
		{"not executable", runSpec{argv: []string{notExec}}, 126},
		{"killed by SIGKILL", runSpec{argv: []string{"sh", "-c", "kill -9 $$"}}, 137},
		{"not found", runSpec{argv: []string{"atrack-definitely-not-a-command"}}, 127},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := exitCodeOf(runWithTimeout(t, c.spec, &bytes.Buffer{})); got != c.want {
				t.Fatalf("exit code = %d, want %d", got, c.want)
			}
		})
	}
}
