package watch

import (
	"fmt"

	"github.com/alfaXphoori/AgentTrack/internal/model"
)

// Env is what the watchers need from the rest of atrack.
type Env struct {
	// Write prices and appends one entry to the log.
	Write func(model.LogEntry)
	// EstimateTokens counts the tokens of text, for tools that report none
	// (0 when estimation is off).
	EstimateTokens func(text string) int
	// Logs returns every logged entry.
	Logs func() []model.LogEntry
}

// LogTurn returns a Source.Log function that writes the entry and reports it.
func (e Env) LogTurn(label string) func(model.LogEntry) {
	return func(entry model.LogEntry) {
		e.Write(entry)
		fmt.Printf("✅ Logged %s: %.50s...\n", label, entry.Question)
	}
}
