package cli

import (
	"os"
	"path/filepath"

	"github.com/alfaXphoori/AgentTrack/internal/paths"
	"github.com/alfaXphoori/AgentTrack/internal/tui"
	"github.com/gofrs/flock"
)

// runDashboard opens the TUI on the loaded config; the Settings screen edits
// the config global in place.
func runDashboard() {
	loadConfig()
	tui.Run(tui.Env{
		Config:   &config,
		Save:     saveConfig,
		Logs:     getLogsFromAllFiles,
		LogFiles: getAllLogFiles,
		Watchers: watcherStates,
		Export:   exportLogs,
		Clear:    clearLogs,
	})
}

// watcherStates tells which watchers run: each holds the lock on its file
// while it does.
func watcherStates() []tui.Watcher {
	ws := []tui.Watcher{{Name: "Claude Code"}, {Name: "Codex"}, {Name: "Copilot"}, {Name: "Copilot CLI"}, {Name: "Gemini"}, {Name: "Aider"}}
	for i, file := range []string{"claude_cli", "codex_cli", "copilot", "copilot_cli", "gemini", "aider"} {
		ws[i].Running = lockHeld(filepath.Join(paths.AppDir(), file+"_watcher.lock"))
	}
	return ws
}

// lockHeld reports whether another process has path locked. A shared lock,
// given back at once, keeps out of the way of a watcher that is starting.
func lockHeld(path string) bool {
	if _, err := os.Stat(path); err != nil {
		return false
	}
	l := flock.New(path)
	free, err := l.TryRLock()
	if free {
		l.Unlock()
	}
	return err == nil && !free
}
