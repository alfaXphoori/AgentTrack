package cli

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/alfaXphoori/AgentTrack/internal/model"
	"github.com/alfaXphoori/AgentTrack/internal/paths"
)

func mode(t *testing.T, p string) fs.FileMode {
	t.Helper()
	info, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestNewDataFilesArePrivate(t *testing.T) {
	requireUnix(t)
	isolateHome(t)
	loadConfig() // creates config.json in the fresh ATRACK_HOME
	if got := mode(t, filepath.Join(appDir, "config.json")); got != 0600 {
		t.Errorf("config.json mode %o, want 600", got)
	}

	path := filepath.Join(appDir, "atrack_logs_test.jsonl")
	if err := appendLogToFile(path, model.LogEntry{Message: "secret prompt"}); err != nil {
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

// A configured ATRACK_HOME that does not exist yet is created, and logs can
// be written into it right away.
func TestAtrackHomeIsCreated(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "atrack-home")
	t.Setenv("ATRACK_HOME", dir)
	if got := paths.AppDir(); got != dir {
		t.Fatalf("AppDir = %q", got)
	}
	if err := appendLogToFile(filepath.Join(dir, "atrack_logs.jsonl"), model.LogEntry{Message: "hi"}); err != nil {
		t.Fatalf("log write into new ATRACK_HOME failed: %v", err)
	}
}
