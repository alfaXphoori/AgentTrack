package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Antigravity alone (no ~/.gemini/tmp) still starts the Gemini watcher, which
// reads its transcripts too.
func TestShouldStartWatcherForAntigravityOnly(t *testing.T) {
	home := isolateHome(t)
	if shouldStartWatcher("internal-watch-gemini") {
		t.Fatal("started with neither Gemini CLI nor Antigravity data")
	}
	os.MkdirAll(filepath.Join(home, ".gemini", "antigravity-cli", "brain"), 0755)
	if !shouldStartWatcher("internal-watch-gemini") {
		t.Fatal("not started for Antigravity")
	}
	if shouldStartWatcher("internal-watch-claude") || !shouldStartWatcher("internal-watch-aider") {
		t.Fatal("other watchers' start conditions changed")
	}
}

// claudeOpenTurnAcrossPrime leaves q1 open in a watched session (as when the
// service is stopped for an update mid-turn), primes with all, then finishes
// the turn and lets the watcher run again.
func claudeOpenTurnAcrossPrime(t *testing.T, all bool) *claudeFixture {
	fx := newClaudeFixture(t)
	fx.append(claudeUser("u0", "q0"), claudeAssistant("a0", 1), claudeDone, claudeUser("u1", "q1"), claudeAssistant("a1", 1))
	fx.src.process(fx.path)
	fx.expect("q0")
	fx.age(10 * time.Minute) // not active: priming does not skip it

	captureOutput(t, func() { PrimeWatchers(all) })

	fx.append(claudeDone)
	fx.src.process(fx.path)
	return fx
}

// Install, update and `atrack clear` prime only never-seen files: a tracked
// session keeps its state, so the turn in progress is logged, once.
func TestPrimeNewKeepsTrackedSessions(t *testing.T) {
	fx := claudeOpenTurnAcrossPrime(t, false)
	fx.expect("q0,q1")
}

// `atrack prime` still marks everything handled.
func TestPrimeAllMarksTrackedSessions(t *testing.T) {
	fx := claudeOpenTurnAcrossPrime(t, true)
	fx.expect("q0")
}

// A session the watchers have never seen is history: primed either way.
func TestPrimeNewPrimesUnseenSessions(t *testing.T) {
	fx := newClaudeFixture(t)
	fx.append(claudeUser("u0", "old"), claudeAssistant("a0", 1), claudeDone)
	fx.age(10 * time.Minute)
	captureOutput(t, func() { PrimeWatchers(false) })
	fx.append(claudeUser("u1", "new"), claudeAssistant("a1", 1), claudeDone)
	fx.src.process(fx.path)
	fx.expect("new")
}
