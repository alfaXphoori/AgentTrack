package codex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Regression for the old bufio.Scanner 1 MB limit: one huge line (a large
// tool output) used to end the scan, silently dropping every later turn.
func TestParseCodexTurnsSurvivesHugeLine(t *testing.T) {
	huge := `{"type":"response_item","payload":{"type":"function_call_output","output":"` + strings.Repeat("z", 2<<20) + `"}}`
	lines := []string{
		codexEvent("user_message", "q1"),
		huge,
		codexEvent("agent_message", "a1"),
		codexEvent("task_complete", ""),
		codexEvent("user_message", "q2"),
		codexEvent("agent_message", "a2"),
		codexEvent("task_complete", ""),
	}
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if turns := codexTurnsIn(t, path); len(turns) != 2 {
		t.Fatalf("got %d turns, want 2", len(turns))
	}
}
