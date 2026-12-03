package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/alfaXphoori/AgentTrack/internal/model"
)

// addLog files a watcher entry under the time it happened, in the configured
// zone, and never guesses its workspace from the watcher's own directory.
func TestAddLogUsesRecordTimeAndNoWorkspaceGuess(t *testing.T) {
	isolateHome(t)
	loadConfig()
	config.Timezone = "Asia/Bangkok"
	addWatcherLog(model.LogEntry{Category: "AutoLog", Question: "q", Model: "m", Timestamp: "2026-10-31T20:30:00Z", SourceID: "t:s:1"})
	logs := getLogsFromAllFiles()
	if len(logs) != 1 {
		t.Fatalf("got %d logs", len(logs))
	}
	e := logs[0]
	if e.Timestamp != "2026-11-01 03:30:00" {
		t.Fatalf("timestamp = %q", e.Timestamp)
	}
	if !strings.HasSuffix(filepath.ToSlash(e.File), "2026_11.jsonl") {
		t.Fatalf("filed in %s, want the November log", e.File)
	}
	if e.Workspace != "" || e.GitBranch != "" {
		t.Fatalf("watcher entry got workspace %q branch %q from the process", e.Workspace, e.GitBranch)
	}

	addLog(model.LogEntry{Message: "manual"})
	if logs := getLogsFromAllFiles(); len(logs) != 2 || logs[1].Workspace == "" {
		t.Fatalf("a manual entry still takes the current directory")
	}
}
