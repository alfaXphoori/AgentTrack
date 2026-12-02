package app

import (
	"fmt"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/storage"
)

// The log files and filters, with the settings from the loaded config.

func logStore() storage.Store {
	return storage.Store{
		Dir:      appDir,
		Prefix:   config.Storage.LogFilePrefix,
		Rotation: config.Storage.Rotation,
		Warn:     warnUnreadable,
	}
}

func warnUnreadable(path string, err error) {
	fmt.Printf("Warning: could not read %s: %v\n", path, err)
}

func logFilter() storage.Filter {
	return storage.Filter{DefaultModel: config.DefaultModel, Loc: getConfigLocation()}
}

func getLogPath(t time.Time) string { return logStore().PathFor(t) }

func getAllLogFiles() []string { return logStore().Files() }

func getLogsFromAllFiles() []LogEntry { return logStore().ReadAll() }

func readLogsFromFile(path string) []LogEntry {
	logs, err := storage.ReadFile(path)
	if err != nil {
		warnUnreadable(path, err)
	}
	return logs
}

func appendLogToFile(path string, entry LogEntry) error { return storage.Append(path, entry) }

func saveLogsToFile(path string, logs []LogEntry) {
	if err := storage.Save(path, logs); err != nil {
		fmt.Printf("Warning: could not write %s: %v\n", path, err)
	}
}

func logModel(log LogEntry) string { return storage.EntryModel(log, config.DefaultModel) }

func logCategory(log LogEntry) string { return storage.EntryCategory(log) }

func filterLogs(logs []LogEntry, filter FilterOptions) []LogEntry {
	return logFilter().Apply(logs, filter)
}
