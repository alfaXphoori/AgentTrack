package app

import "github.com/alfaXphoori/AgentTrack/internal/tui"

// runDashboard opens the TUI on the loaded config; the Settings tab edits
// the config global in place.
func runDashboard() {
	loadConfig()
	tui.Run(tui.Env{
		Config:   &config,
		Save:     saveConfig,
		Logs:     getLogsFromAllFiles,
		LogFiles: getAllLogFiles,
		Export:   exportLogs,
		Clear:    clearLogs,
	})
}
