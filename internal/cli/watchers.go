package cli

import (
	"fmt"
	"os"

	"github.com/alfaXphoori/AgentTrack/internal/model"
	"github.com/alfaXphoori/AgentTrack/internal/pricing"
	"github.com/alfaXphoori/AgentTrack/internal/watch"
	"github.com/alfaXphoori/AgentTrack/internal/watch/claude"
	"github.com/alfaXphoori/AgentTrack/internal/watch/codex"
	"github.com/alfaXphoori/AgentTrack/internal/watch/copilot"
	"github.com/alfaXphoori/AgentTrack/internal/watch/copilotcli"
	"github.com/alfaXphoori/AgentTrack/internal/watch/gemini"
)

// watchEnv gives the watchers the log, pricing and token counting.
func watchEnv() watch.Env {
	return watch.Env{
		Write:          addWatcherLog,
		EstimateTokens: estimateTokens,
		Logs:           getLogsFromAllFiles,
	}
}

// addWatcherLog prices and writes one entry a watcher read from a transcript.
func addWatcherLog(entry model.LogEntry) {
	entry.FromWatcher = true
	// A long-running watcher prices each entry with the prices saved now.
	if cost, ok := pricing.LogCost(readConfig(), entry); ok {
		entry.Cost = cost
	}
	addLog(entry)
}

// ---------------------------------------------------------------------------
// Priming
// ---------------------------------------------------------------------------

// PrimeWatchers marks the existing history of every tool as already handled,
// so the watchers log only what happens from now on. With all false, only
// session files the watchers have never seen are primed; files they track
// keep their state, so an install, update or restart neither drops a turn that
// was in progress nor logs history again. With all true (`atrack prime`),
// everything is marked handled.
func PrimeWatchers(all bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}

	env := watchEnv()
	gemini.Prime(env, home, all) // Gemini CLI and Antigravity
	copilot.Prime(env, home, all)
	copilotcli.Prime(env, home, all)
	claude.Prime(env, home, all)
	codex.Prime(env, home, all)

	if all {
		fmt.Println("✅ All watcher states primed (ignoring existing history).")
	} else {
		fmt.Println("✅ Watcher states primed for new history.")
	}
}
