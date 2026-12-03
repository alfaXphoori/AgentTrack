package cli

import (
	"os"
	"path/filepath"
	"testing"
)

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
