// Package watchtest holds helpers for the watcher tests: a hermetic home, an
// Env that writes to a real log store, and a way to backdate the watcher's
// start.
package watchtest

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/model"
	"github.com/alfaXphoori/AgentTrack/internal/paths"
	"github.com/alfaXphoori/AgentTrack/internal/storage"
	"github.com/alfaXphoori/AgentTrack/internal/tokens"
	"github.com/alfaXphoori/AgentTrack/internal/watch"
)

// Main runs a package's tests with HOME, ATRACK_HOME and the Antigravity hook
// capture in a temp dir and the remote price lists off, so a test that
// forgets IsolateHome still cannot touch the real home or the network.
func Main(m *testing.M) {
	home, err := os.MkdirTemp("", "atrack-watch-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot create test home:", err)
		os.Exit(1)
	}
	os.Setenv("HOME", home)
	os.Setenv("USERPROFILE", home)
	os.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming")) // VS Code data on Windows
	os.Setenv("ATRACK_HOME", filepath.Join(home, ".atrack"))
	os.Setenv("ATRACK_OPENROUTER_MODELS_URL", "off")
	os.Setenv("ATRACK_LITELLM_PRICES_URL", "off")
	os.Setenv("ATRACK_MODELSDEV_URL", "off")
	os.Setenv("ATRACK_AGY_HOOK_LOG", filepath.Join(home, "agy_statusline_capture.jsonl"))
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

// IsolateHome points HOME and ATRACK_HOME at a fresh temp dir and returns it.
func IsolateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming")) // VS Code data on Windows
	appHome := filepath.Join(home, ".atrack")
	if err := os.MkdirAll(appHome, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ATRACK_HOME", appHome)
	return home
}

// StartedAnHourAgo backdates watch.StartTime, so files the test creates count
// as changed after the watcher started.
func StartedAnHourAgo(t *testing.T) {
	prev := watch.StartTime
	watch.StartTime = time.Now().Add(-time.Hour)
	t.Cleanup(func() { watch.StartTime = prev })
}

// EstimateTokens counts tokens as atrack does with the default config.
func EstimateTokens(text string) int {
	return tokens.Estimate(text, model.DefaultConfig().TokenEstimation)
}

func store() storage.Store {
	cfg := model.DefaultConfig().Storage
	return storage.Store{Dir: paths.AppDir(), Prefix: cfg.LogFilePrefix, Rotation: cfg.Rotation}
}

// Env writes entries to the log store under ATRACK_HOME (skipping known
// source IDs, as atrack does) and estimates tokens with the default config.
func Env(t *testing.T) watch.Env {
	return watch.Env{
		Write: func(e model.LogEntry) {
			if err := storage.Append(store().PathFor(time.Now()), e); err != nil {
				t.Errorf("writing log entry: %v", err)
			}
		},
		EstimateTokens: EstimateTokens,
		Logs:           Logs,
	}
}

// Logs returns the entries written through Env.
func Logs() []model.LogEntry { return store().ReadAll() }

// CaptureOutput runs fn with stdout redirected and returns what it printed.
func CaptureOutput(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	fn()
	w.Close()
	os.Stdout = old
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r)
	return buf.String()
}

// CheckLogsThroughEnv fails t unless the source mk builds writes what it logs
// through the Env it was given.
func CheckLogsThroughEnv(t *testing.T, mk func(watch.Env) watch.Source) {
	t.Helper()
	var got []string
	env := watch.Env{Write: func(e model.LogEntry) { got = append(got, e.Question) }}
	src := mk(env)
	if src.Log == nil {
		t.Fatal("source has no Log function")
	}
	CaptureOutput(t, func() { src.Log(model.LogEntry{Question: "q"}) })
	if len(got) != 1 || got[0] != "q" {
		t.Fatalf("Env.Write got %v, want the logged entry", got)
	}
}
