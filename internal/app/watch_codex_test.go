package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/paths"
)

func codexFixtureLines() []string {
	return []string{
		`{"type":"session_meta","payload":{"id":"s"}}`,
		`{"type":"turn_context","payload":{"model":"gpt-5-codex"}}`,
		codexEvent("user_message", "q1"),
		codexEvent("agent_message", "a1"),
		codexTokenCount(1000, 200, 50),
		codexEvent("task_complete", ""),
		codexEvent("user_message", "q2"),
		codexTokenCount(2500, 900, 80),
		codexTokenCount(4000, 1500, 120),
		codexEvent("agent_message", "a2"),
		codexEvent("task_complete", ""),
		`{"type":"turn_context","payload":{"model":"gpt-5.1-codex"}}`,
		codexEvent("user_message", "q3"),
		codexEvent("agent_message", "a3"),
		codexTokenCount(4300, 1500, 130),
		codexEvent("task_complete", ""),
	}
}

type codexRun struct {
	t      *testing.T
	path   string
	src    appendSource
	logged []LogEntry
}

func newCodexRun(t *testing.T) *codexRun {
	t.Helper()
	home := isolateHome(t)
	loadConfig()
	prev := watcherStartTime
	watcherStartTime = time.Now().Add(-time.Hour)
	t.Cleanup(func() { watcherStartTime = prev })

	dir := filepath.Join(home, ".codex", "sessions", "2026", "12", "01")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	r := &codexRun{t: t, path: filepath.Join(dir, "rollout-2026-12-01T10-00-00-abc.jsonl")}
	r.src = codexSource()
	r.src.Log = func(e LogEntry) { r.logged = append(r.logged, e) }
	return r
}

func (r *codexRun) appendLines(lines ...string) {
	r.t.Helper()
	f, err := os.OpenFile(r.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		r.t.Fatal(err)
	}
	f.WriteString(strings.Join(lines, "\n") + "\n")
	f.Close()
}

func (r *codexRun) summary() []string {
	var out []string
	for _, e := range r.logged {
		out = append(out, e.Question+"/"+e.Model+"/"+e.SourceID+"/"+
			strings.Join([]string{strconv.Itoa(e.TokensIn), strconv.Itoa(e.CacheTokens), strconv.Itoa(e.TokensOut)}, ","))
	}
	return out
}

// Feeding the rollout one line per pass must log exactly what one pass over
// the whole file logs: the usage baseline carried in state replaces the lines
// before the resume offset.
func TestCodexWatcherIncrementalMatchesWholeFile(t *testing.T) {
	whole := newCodexRun(t)
	whole.appendLines(codexFixtureLines()...)
	whole.src.process(whole.path)

	inc := newCodexRun(t)
	for _, l := range codexFixtureLines() {
		inc.appendLines(l)
		inc.src.process(inc.path)
	}

	want := []string{
		"q1/gpt-5-codex/codex:rollout-2026-12-01T10-00-00-abc:@" + strconv.Itoa(offsetOfLine(codexFixtureLines(), 2)) + "/800,200,50",
		"q2/gpt-5-codex/codex:rollout-2026-12-01T10-00-00-abc:@" + strconv.Itoa(offsetOfLine(codexFixtureLines(), 6)) + "/1700,1300,70",
		"q3/gpt-5.1-codex/codex:rollout-2026-12-01T10-00-00-abc:@" + strconv.Itoa(offsetOfLine(codexFixtureLines(), 12)) + "/300,0,10",
	}
	if got := strings.Join(whole.summary(), "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("whole file:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
	if got := strings.Join(inc.summary(), "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("line by line:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}

	st, ok := loadWatchState("codex", inc.path)
	if !ok || string(st.Carry) != `{"input":4300,"cached":1500,"output":130,"model":"gpt-5.1-codex"}` {
		t.Fatalf("carry = %s (ok=%v)", st.Carry, ok)
	}
}

func offsetOfLine(lines []string, i int) int {
	n := 0
	for _, l := range lines[:i] {
		n += len(l) + 1
	}
	return n
}

func TestCodexWatcherMigratesLegacyCount(t *testing.T) {
	r := newCodexRun(t)
	r.appendLines(codexFixtureLines()...)
	saveCodexLoggedCount(paths.WatcherStateDir(codexLegacyStateName), codexSessionID(r.path), 2)
	r.src.process(r.path)
	if len(r.logged) != 1 || r.logged[0].Question != "q3" || r.logged[0].TokensOut != 10 {
		t.Fatalf("logged %v, want only q3 with its own usage", r.summary())
	}
	if n := getCodexLoggedCount(paths.WatcherStateDir(codexLegacyStateName), codexSessionID(r.path)); n != 3 {
		t.Fatalf("legacy count = %d, want 3", n)
	}
}

func TestCodexWatcherIdleTurnLoggedOnce(t *testing.T) {
	r := newCodexRun(t)
	r.appendLines(codexEvent("user_message", "q1"), codexEvent("agent_message", "a1"), codexTokenCount(100, 0, 10))
	r.src.process(r.path)
	if len(r.logged) != 0 {
		t.Fatal("logged a running turn")
	}
	old := time.Now().Add(-5 * time.Minute)
	os.Chtimes(r.path, old, old)
	r.src.process(r.path)
	r.appendLines(codexTokenCount(150, 0, 20), codexEvent("task_complete", ""),
		codexEvent("user_message", "q2"), codexEvent("agent_message", "a2"), codexTokenCount(200, 0, 25), codexEvent("task_complete", ""))
	r.src.process(r.path)
	got := r.summary()
	if len(got) != 2 || !strings.HasPrefix(got[0], "q1/") || !strings.HasSuffix(got[1], "/50,0,5") {
		t.Fatalf("logged %v, want q1 once then q2 with 50/5", got)
	}
}

func TestPrimeCodexMarksHistory(t *testing.T) {
	r := newCodexRun(t)
	r.appendLines(codexFixtureLines()...)
	old := time.Now().Add(-10 * time.Minute)
	os.Chtimes(r.path, old, old)
	home, _ := os.UserHomeDir()
	primeCodex(home, true)
	r.appendLines(codexEvent("user_message", "q4"), codexEvent("agent_message", "a4"), codexTokenCount(4400, 1500, 140), codexEvent("task_complete", ""))
	r.src.process(r.path)
	got := r.summary()
	if len(got) != 1 || !strings.HasPrefix(got[0], "q4/gpt-5.1-codex/") || !strings.HasSuffix(got[0], "/100,0,10") {
		t.Fatalf("logged %v, want only q4 with usage relative to the primed total", got)
	}
}
