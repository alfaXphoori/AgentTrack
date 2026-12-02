package paths

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func requireUnix(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("permission bits are not meaningful on Windows")
	}
}

// isolateHome points HOME and ATRACK_HOME at a temporary directory.
func isolateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("ATRACK_HOME", filepath.Join(home, ".atrack"))
	return home
}

func mode(t *testing.T, p string) fs.FileMode {
	t.Helper()
	info, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestTightenAppDirPerms(t *testing.T) {
	requireUnix(t)
	root := t.TempDir()
	dir := filepath.Join(root, ".atrack")
	sub := filepath.Join(dir, "claude_cli_state")
	if err := os.MkdirAll(sub, 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(dir, 0755)
	logFile := filepath.Join(dir, "atrack_logs_2026_05.jsonl")
	stateFile := filepath.Join(sub, "abc.logged")
	readOnly := filepath.Join(dir, "readonly")
	outside := filepath.Join(root, "outside.txt")
	for _, f := range []string{logFile, stateFile, outside} {
		if err := os.WriteFile(f, []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(readOnly, []byte("x"), 0400); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}

	tightenOnce = sync.Once{}
	tightenAppDirPerms(dir)

	for p, want := range map[string]fs.FileMode{
		dir: 0700, sub: 0700, logFile: 0600, stateFile: 0600,
		readOnly: 0400, // never widened
		outside:  0644, // symlink target outside the dir is not touched
	} {
		if got := mode(t, p); got != want {
			t.Errorf("%s: mode %o, want %o", filepath.Base(p), got, want)
		}
	}
}

func TestTightenFollowsSymlinkedDataDir(t *testing.T) {
	requireUnix(t)
	root := t.TempDir()
	real := filepath.Join(root, "synced")
	if err := os.MkdirAll(real, 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(real, 0755)
	logFile := filepath.Join(real, "atrack_logs.jsonl")
	if err := os.WriteFile(logFile, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, ".atrack")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}

	tightenOnce = sync.Once{}
	tightenAppDirPerms(link)

	if got := mode(t, real); got != 0700 {
		t.Errorf("symlinked data dir mode %o, want 700", got)
	}
	if got := mode(t, logFile); got != 0600 {
		t.Errorf("log file mode %o, want 600", got)
	}
}

// A configured ATRACK_HOME that does not exist yet is created privately.
func TestAtrackHomeIsCreated(t *testing.T) {
	requireUnix(t)
	dir := filepath.Join(t.TempDir(), "nested", "atrack-home")
	t.Setenv("ATRACK_HOME", dir)
	tightenOnce = sync.Once{}
	if got := AppDir(); got != dir {
		t.Fatalf("AppDir = %q", got)
	}
	if got := mode(t, dir); got != 0700 {
		t.Fatalf("created ATRACK_HOME mode %o, want 700", got)
	}
}

// Watcher state follows ATRACK_HOME, and state an older version kept in
// ~/.atrack is copied over once without being modified.
func TestWatcherStateDirFollowsAtrackHome(t *testing.T) {
	home := isolateHome(t)
	custom := filepath.Join(home, "custom-atrack")
	t.Setenv("ATRACK_HOME", custom)

	legacy := filepath.Join(home, ".atrack", "claude_cli_state")
	if err := os.MkdirAll(legacy, 0755); err != nil {
		t.Fatal(err)
	}
	legacyFile := filepath.Join(legacy, "sess.logged")
	if err := os.WriteFile(legacyFile, []byte("7"), 0644); err != nil {
		t.Fatal(err)
	}
	read := func(dir string) string {
		data, _ := os.ReadFile(filepath.Join(dir, "sess.logged"))
		return string(data)
	}

	dir := WatcherStateDir("claude_cli_state")
	if dir != filepath.Join(custom, "claude_cli_state") {
		t.Fatalf("state dir = %s, want under ATRACK_HOME", dir)
	}
	if got := read(dir); got != "7" {
		t.Fatalf("legacy state not carried over: %q", got)
	}
	if read(legacy) != "7" {
		t.Fatal("legacy state was modified")
	}

	// Later calls never overwrite the new state with the legacy copy.
	os.WriteFile(filepath.Join(dir, "sess.logged"), []byte("9"), 0600)
	WatcherStateDir("claude_cli_state")
	if got := read(dir); got != "9" {
		t.Fatalf("state reverted to legacy value: %q", got)
	}
}
