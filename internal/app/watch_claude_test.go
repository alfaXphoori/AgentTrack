package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/paths"
)

// Synthetic Claude transcript records.
func claudeUser(uuid, q string) string {
	return fmt.Sprintf(`{"type":"user","uuid":%q,"message":{"role":"user","content":%q}}`, uuid, q)
}

func claudeAssistant(a string, out int) string {
	return fmt.Sprintf(`{"type":"assistant","message":{"model":"claude-test","content":[{"type":"text","text":%q}],"usage":{"output_tokens":%d}}}`, a, out)
}

const claudeDone = `{"type":"system","subtype":"turn_duration"}`

func claudeToolResult() string {
	return `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"ok"}]}}`
}

// claudeFixture is one session file plus a source that records what it logs.
type claudeFixture struct {
	t      *testing.T
	path   string
	src    appendSource
	logged []LogEntry
}

func newClaudeFixture(t *testing.T) *claudeFixture {
	t.Helper()
	home := isolateHome(t)
	loadConfig()
	// Files created by the test must count as "after the watcher started".
	prev := watcherStartTime
	watcherStartTime = time.Now().Add(-time.Hour)
	t.Cleanup(func() { watcherStartTime = prev })

	dir := filepath.Join(home, ".claude", "projects", "-proj")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	fx := &claudeFixture{t: t, path: filepath.Join(dir, "sess-1.jsonl")}
	fx.src = claudeSource()
	fx.src.Log = func(e LogEntry) { fx.logged = append(fx.logged, e) }
	return fx
}

func (fx *claudeFixture) appendRaw(s string) {
	fx.t.Helper()
	f, err := os.OpenFile(fx.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		fx.t.Fatal(err)
	}
	if _, err := f.WriteString(s); err != nil {
		fx.t.Fatal(err)
	}
	f.Close()
}

func (fx *claudeFixture) append(lines ...string) {
	fx.appendRaw(strings.Join(lines, "\n") + "\n")
}

// age sets the file's mtime d in the past (d=0: now).
func (fx *claudeFixture) age(d time.Duration) {
	ts := time.Now().Add(-d)
	if err := os.Chtimes(fx.path, ts, ts); err != nil {
		fx.t.Fatal(err)
	}
}

func (fx *claudeFixture) questions() string {
	var qs []string
	for _, e := range fx.logged {
		qs = append(qs, e.Question)
	}
	return strings.Join(qs, ",")
}

func (fx *claudeFixture) expect(want string) {
	fx.t.Helper()
	if got := fx.questions(); got != want {
		fx.t.Fatalf("logged %q, want %q", got, want)
	}
}

func (fx *claudeFixture) legacyCount() int {
	n, _ := readLoggedCount(filepath.Join(paths.WatcherStateDir(claudeLegacyStateName), "sess-1.logged"))
	return n
}

func TestClaudeWatcherLogsEachFinishedTurnOnce(t *testing.T) {
	fx := newClaudeFixture(t)
	fx.append(claudeUser("u1", "q1"), claudeAssistant("a1", 5), claudeToolResult(), claudeDone,
		claudeUser("u2", "q2"), claudeAssistant("a2", 7)) // q2 still running
	fx.src.process(fx.path)
	fx.expect("q1")
	if e := fx.logged[0]; e.TokensOut != 5 || e.Model != "claude-test" || e.SessionID != "sess-1" || e.SourceID != "claude:sess-1:u1" {
		t.Fatalf("entry = %+v", e)
	}

	fx.src.process(fx.path) // nothing new
	fx.expect("q1")

	// q2 finishes, q3 is half-written (no newline yet).
	fx.append(claudeDone)
	fx.appendRaw(claudeUser("u3", "q3"))
	fx.src.process(fx.path)
	fx.expect("q1,q2")

	fx.appendRaw("\n" + claudeAssistant("a3", 1) + "\n" + claudeDone + "\n")
	fx.src.process(fx.path)
	fx.expect("q1,q2,q3")
	if fx.legacyCount() != 3 {
		t.Fatalf("legacy count = %d, want 3 (kept for downgrade)", fx.legacyCount())
	}

	st, ok := loadWatchState("claude", fx.path)
	info, _ := os.Stat(fx.path)
	if !ok || st.Offset != info.Size() || len(st.Emitted) != 0 {
		t.Fatalf("state = %+v (ok=%v), want offset at EOF and no pending IDs", st, ok)
	}
}

// A turn left without turn_duration is logged once the file has been idle,
// and not again when it does finish.
func TestClaudeWatcherIdleTurnLoggedOnce(t *testing.T) {
	fx := newClaudeFixture(t)
	fx.append(claudeUser("u1", "q1"), claudeAssistant("a1", 5))
	fx.src.process(fx.path)
	fx.expect("") // still running

	fx.age(5 * time.Minute)
	fx.src.process(fx.path)
	fx.expect("q1")

	fx.append(claudeAssistant("more", 9), claudeDone, claudeUser("u2", "q2"), claudeAssistant("a2", 1), claudeDone)
	fx.src.process(fx.path)
	fx.expect("q1,q2")
}

// A prompt sent before the previous one finished (interrupted turn) closes
// the earlier turn; it is logged if it produced output.
func TestClaudeWatcherSupersededTurn(t *testing.T) {
	fx := newClaudeFixture(t)
	fx.append(claudeUser("u1", "q1"), claudeAssistant("partial", 3),
		claudeUser("u2", "q2"), claudeAssistant("a2", 4), claudeDone)
	fx.src.process(fx.path)
	fx.expect("q1,q2")
	if fx.legacyCount() != 1 {
		t.Fatalf("legacy count = %d, want 1 (old watcher skipped the unfinished turn)", fx.legacyCount())
	}
}

// Sessions counted by the pre-v2 watcher must not be re-logged on upgrade.
// The old watcher counted finished turns with output: q1, q3, q4.
func TestClaudeWatcherMigratesLegacyCount(t *testing.T) {
	for _, tc := range []struct {
		name   string
		legacy int
		want   string
	}{
		{"partly logged", 2, "q4"},
		{"all logged", 3, ""},
		{"count beyond file", 9, ""},
		{"none logged", 0, "q1,q3,q4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newClaudeFixture(t)
			fx.append(
				claudeUser("u1", "q1"), claudeAssistant("a1", 1), claudeDone,
				claudeUser("u2", "q2"), claudeDone, // no output: never logged nor counted
				claudeUser("u3", "q3"), claudeAssistant("a3", 1), claudeDone,
				claudeUser("u4", "q4"), claudeAssistant("a4", 1), claudeDone,
			)
			saveClaudeLoggedCount(paths.WatcherStateDir(claudeLegacyStateName), "sess-1", tc.legacy)
			fx.src.process(fx.path)
			fx.expect(tc.want)
		})
	}
}

// History from before the watcher started is primed, not logged.
func TestClaudeWatcherPrimesPreexistingSession(t *testing.T) {
	fx := newClaudeFixture(t)
	fx.append(claudeUser("u1", "q1"), claudeAssistant("a1", 1), claudeDone,
		claudeUser("u2", "q2"), claudeAssistant("a2", 1)) // in progress at start
	fx.age(2 * time.Hour)
	fx.src.process(fx.path)
	fx.expect("")

	fx.append(claudeDone, claudeUser("u3", "q3"), claudeAssistant("a3", 1), claudeDone)
	fx.src.process(fx.path)
	fx.expect("q3")
}

func TestPrimeClaudeSkipsActiveSessions(t *testing.T) {
	fx := newClaudeFixture(t)
	fx.append(claudeUser("u1", "q1"), claudeAssistant("a1", 1), claudeDone)
	home, _ := os.UserHomeDir()

	primeClaude(home, true) // just written: left to the watcher
	if _, ok := loadWatchState("claude", fx.path); ok {
		t.Fatal("active session was primed")
	}
	fx.age(10 * time.Minute)
	primeClaude(home, true)
	fx.src.process(fx.path)
	fx.expect("")
}

// A file rewritten in place is re-primed instead of re-logged.
func TestClaudeWatcherRewrittenFile(t *testing.T) {
	fx := newClaudeFixture(t)
	fx.append(claudeUser("u1", "q1"), claudeAssistant("a1", 1), claudeDone)
	fx.src.process(fx.path)
	fx.expect("q1")

	if err := os.WriteFile(fx.path, []byte(claudeUser("x1", "other")+"\n"+claudeAssistant("b", 1)+"\n"+claudeDone+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	fx.src.process(fx.path)
	fx.expect("q1")

	fx.append(claudeUser("x2", "after"), claudeAssistant("c", 1), claudeDone)
	fx.src.process(fx.path)
	fx.expect("q1,after")
}

// End to end through addLog: the same turn is never written twice, even if
// its state is lost.
func TestClaudeWatcherStateLossDoesNotDuplicate(t *testing.T) {
	fx := newClaudeFixture(t)
	fx.src.Log = logClaudeTurn
	fx.append(claudeUser("u1", "q1"), claudeAssistant("a1", 1), claudeDone,
		claudeUser("u2", "q2"), claudeAssistant("a2", 1), claudeDone)
	fx.src.process(fx.path)

	os.RemoveAll(filepath.Join(paths.AppDir(), "state"))
	os.RemoveAll(paths.WatcherStateDir(claudeLegacyStateName))
	fx.src.process(fx.path)

	logs := getLogsFromAllFiles()
	if len(logs) != 2 {
		t.Fatalf("got %d entries, want 2", len(logs))
	}
	for i, e := range logs {
		if want := "claude:sess-1:u" + strconv.Itoa(i+1); e.SourceID != want {
			t.Fatalf("entry %d source_id = %q, want %q", i, e.SourceID, want)
		}
	}
}
