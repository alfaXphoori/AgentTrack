package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/model"
	"github.com/alfaXphoori/AgentTrack/internal/watch"
	"github.com/alfaXphoori/AgentTrack/internal/watch/claude"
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
	fx.src.Process(fx.path)
	fx.expect("q0")
	fx.age(10 * time.Minute) // not active: priming does not skip it

	captureOutput(t, func() { PrimeWatchers(all) })

	fx.append(claudeDone)
	fx.src.Process(fx.path)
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
	fx.src.Process(fx.path)
	fx.expect("new")
}

// claudeFixture is one Claude session file plus a source that records what
// it logs (the watcher package has the full fixture; this is the part the
// lifecycle tests need).
type claudeFixture struct {
	t      *testing.T
	path   string
	src    watch.Source
	logged []string
}

func newClaudeFixture(t *testing.T) *claudeFixture {
	t.Helper()
	home := isolateHome(t)
	loadConfig()
	prev := watch.StartTime
	watch.StartTime = time.Now().Add(-time.Hour)
	t.Cleanup(func() { watch.StartTime = prev })

	dir := filepath.Join(home, ".claude", "projects", "-proj")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	fx := &claudeFixture{t: t, path: filepath.Join(dir, "sess-1.jsonl")}
	fx.src = claude.Source(watchEnv())
	fx.src.Log = func(e model.LogEntry) { fx.logged = append(fx.logged, e.Question) }
	return fx
}

func (fx *claudeFixture) append(lines ...string) {
	fx.t.Helper()
	f, err := os.OpenFile(fx.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		fx.t.Fatal(err)
	}
	f.WriteString(strings.Join(lines, "\n") + "\n")
	f.Close()
}

func (fx *claudeFixture) age(d time.Duration) {
	ts := time.Now().Add(-d)
	if err := os.Chtimes(fx.path, ts, ts); err != nil {
		fx.t.Fatal(err)
	}
}

func (fx *claudeFixture) expect(want string) {
	fx.t.Helper()
	if got := strings.Join(fx.logged, ","); got != want {
		fx.t.Fatalf("logged %q, want %q", got, want)
	}
}

func claudeUser(uuid, q string) string {
	return fmt.Sprintf(`{"type":"user","uuid":%q,"message":{"role":"user","content":%q}}`, uuid, q)
}

func claudeAssistant(a string, out int) string {
	return fmt.Sprintf(`{"type":"assistant","message":{"model":"claude-test","content":[{"type":"text","text":%q}],"usage":{"output_tokens":%d}}}`, a, out)
}

const claudeDone = `{"type":"system","subtype":"turn_duration"}`
