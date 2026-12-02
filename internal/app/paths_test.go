package app

import (
	"os"
	"path/filepath"
	"testing"
)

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

	dir := watcherStateDir("claude_cli_state")
	if dir != filepath.Join(custom, "claude_cli_state") {
		t.Fatalf("state dir = %s, want under ATRACK_HOME", dir)
	}
	if got := getClaudeLoggedCount(dir, "sess"); got != 7 {
		t.Fatalf("legacy logged count not carried over: %d", got)
	}
	if data, _ := os.ReadFile(legacyFile); string(data) != "7" {
		t.Fatal("legacy state was modified")
	}

	// Later calls never overwrite the new state with the legacy copy.
	saveClaudeLoggedCount(dir, "sess", 9)
	watcherStateDir("claude_cli_state")
	if got := getClaudeLoggedCount(dir, "sess"); got != 9 {
		t.Fatalf("state reverted to legacy value: %d", got)
	}
}

// Priming (what `atrack clear` runs) writes only under the data directory.
func TestPrimeWatchersStaysInDataDir(t *testing.T) {
	home := isolateHome(t)
	custom := filepath.Join(home, "custom-atrack")
	t.Setenv("ATRACK_HOME", custom)
	sessions := filepath.Join(home, ".claude", "projects", "p")
	if err := os.MkdirAll(sessions, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessions, "s1.jsonl"), []byte(`{"type":"user","message":{"role":"user","content":"hi"}}`+"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	captureOutput(t, func() { PrimeWatchers(false) })

	// isolateHome creates ~/.atrack itself; it must stay empty.
	if entries, _ := os.ReadDir(filepath.Join(home, ".atrack")); len(entries) != 0 {
		t.Fatalf("PrimeWatchers wrote into ~/.atrack although ATRACK_HOME points elsewhere: %v", entries)
	}
	if _, err := os.Stat(filepath.Join(custom, "claude_cli_state")); err != nil {
		t.Fatalf("no Claude state under ATRACK_HOME: %v", err)
	}
}
