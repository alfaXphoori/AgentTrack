package cli

import (
	"testing"

	"github.com/alfaXphoori/AgentTrack/internal/model"
)

func TestAddLogSkipsKnownSourceID(t *testing.T) {
	isolateHome(t)
	loadConfig()
	e := model.LogEntry{Category: "AutoLog", Question: "q", Answer: "a", SessionID: "s", SourceID: `tool:s:"1"<x>`}
	addLog(e)
	addLog(model.LogEntry{Category: "AutoLog", Question: "other", SessionID: "s2"})
	addLog(e) // not the last line any more, still a duplicate
	if logs := getLogsFromAllFiles(); len(logs) != 2 {
		t.Fatalf("got %d entries, want 2", len(logs))
	}
}

// A long-running watcher prices with the prices saved now, not the ones it
// loaded at start.
func TestAddWatcherLogUsesSavedPrices(t *testing.T) {
	isolateHome(t)
	loadConfig()
	config.Pricing.Models = map[string]model.ModelPrice{"m": {InputPer1K: 1}}
	if err := saveConfig(); err != nil {
		t.Fatal(err)
	}
	config.Pricing.Models = nil // what the watcher loaded earlier
	captureStdout(t, func() { addWatcherLog(model.LogEntry{Model: "m", TokensIn: 1000, Question: "q", SessionID: "s"}) })
	logs := getLogsFromAllFiles()
	if len(logs) != 1 || logs[0].Cost != 1 {
		t.Fatalf("logs = %+v, want one entry costing 1", logs)
	}
}

// The watchers' Env writes priced entries to the log, reads them back and
// counts tokens as the rest of atrack does.
func TestWatchEnvUsesLogPricingAndTokens(t *testing.T) {
	isolateHome(t)
	loadConfig()
	config.Pricing.Models = map[string]model.ModelPrice{"m": {InputPer1K: 1}}
	config.TokenEstimation.Enabled = true
	if err := saveConfig(); err != nil {
		t.Fatal(err)
	}
	env := watchEnv()
	env.Write(model.LogEntry{Model: "m", TokensIn: 1000, Question: "q", SessionID: "s"})
	logs := env.Logs()
	if len(logs) != 1 || logs[0].Cost != 1 || logs[0].Workspace != "" {
		t.Fatalf("logs = %+v, want one priced entry without a guessed workspace", logs)
	}
	if got := env.EstimateTokens("hello world"); got != 2 {
		t.Fatalf("EstimateTokens = %d, want 2", got)
	}
}
