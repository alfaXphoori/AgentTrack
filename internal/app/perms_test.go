package app

import (
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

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

func TestNewDataFilesArePrivate(t *testing.T) {
	requireUnix(t)
	isolateHome(t)
	loadConfig() // creates config.json in the fresh ATRACK_HOME
	if got := mode(t, filepath.Join(appDir, "config.json")); got != 0600 {
		t.Errorf("config.json mode %o, want 600", got)
	}

	path := filepath.Join(appDir, "atrack_logs_test.jsonl")
	if err := appendLogToFile(path, LogEntry{Message: "secret prompt"}); err != nil {
		t.Fatal(err)
	}
	if got := mode(t, path); got != 0600 {
		t.Errorf("log file mode %o, want 600", got)
	}
}

func TestXMLEscape(t *testing.T) {
	if got := xmlEscape(`/Users/a&b/<x>"atrack"`); got != `/Users/a&amp;b/&lt;x&gt;&#34;atrack&#34;` {
		t.Fatalf("xmlEscape = %q", got)
	}
}

// A data directory that is itself a symlink is tightened at its target.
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
	if got := getAppDir(); got != dir {
		t.Fatalf("getAppDir = %q", got)
	}
	if got := mode(t, dir); got != 0700 {
		t.Fatalf("created ATRACK_HOME mode %o, want 700", got)
	}
	if err := appendLogToFile(filepath.Join(dir, "atrack_logs.jsonl"), LogEntry{Message: "hi"}); err != nil {
		t.Fatalf("log write into new ATRACK_HOME failed: %v", err)
	}
}
