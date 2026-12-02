package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// hookLine is one statusLine capture record as agy feeds the hook.
func hookLine(session string, in, out, cacheCreate, cacheRead int) string {
	return fmt.Sprintf(`{"session_id":%q,"context_window":{"current_usage":{"input_tokens":%d,"output_tokens":%d,"cache_creation_input_tokens":%d,"cache_read_input_tokens":%d}}}`,
		session, in, out, cacheCreate, cacheRead)
}

// writeHookLog writes lines to the capture log and bumps its mtime so the
// lookup cache cannot serve a stale parse.
func writeHookLog(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	next := time.Now().Add(time.Duration(len(lines)) * time.Second)
	_ = os.Chtimes(path, next, next)
}

func TestParseAntigravityHookLogSumsDistinctCalls(t *testing.T) {
	log := filepath.Join(t.TempDir(), "capture.jsonl")
	writeHookLog(t, log,
		hookLine("s1", 100, 10, 5, 50),
		hookLine("s1", 100, 10, 5, 50), // same call repeated by a status refresh
		hookLine("s1", 200, 20, 0, 80),
		"not json",
		`{"session_id":"s1"}`, // no usage
		hookLine("s2", 7, 3, 0, 0),
	)
	t.Setenv("ATRACK_AGY_HOOK_LOG", log)

	got, ok := LookupAntigravityHookUsage("s1")
	want := AntigravityHookUsage{InputTokens: 300, OutputTokens: 30, CacheReadTokens: 130, CacheWriteTokens: 5}
	if !ok || got != want {
		t.Fatalf("s1 = %+v (ok=%v), want %+v", got, ok, want)
	}
	if _, ok := LookupAntigravityHookUsage(""); ok {
		t.Fatal("empty session id should not match")
	}
	if _, ok := LookupAntigravityHookUsage("missing"); ok {
		t.Fatal("unknown session should not match")
	}
}

func TestTakeAgyHookDeltaAttributesOnlyGrowth(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "capture.jsonl")
	state := filepath.Join(dir, "state")
	if err := os.MkdirAll(state, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ATRACK_AGY_HOOK_LOG", log)

	// New session, nothing logged yet: the whole total is new.
	writeHookLog(t, log, hookLine("s", 100, 10, 0, 0))
	d, ok := takeAgyHookDelta(state, "k", "s", 0)
	if !ok || d != (AntigravityHookUsage{InputTokens: 100, OutputTokens: 10}) {
		t.Fatalf("first delta = %+v (ok=%v)", d, ok)
	}

	// No growth: nothing to attribute.
	if d, ok := takeAgyHookDelta(state, "k", "s", 1); ok {
		t.Fatalf("expected no delta, got %+v", d)
	}

	// Another call: only the growth is returned.
	writeHookLog(t, log, hookLine("s", 100, 10, 0, 0), hookLine("s", 40, 4, 0, 9))
	d, ok = takeAgyHookDelta(state, "k", "s", 1)
	if !ok || d != (AntigravityHookUsage{InputTokens: 40, OutputTokens: 4, CacheReadTokens: 9}) {
		t.Fatalf("second delta = %+v (ok=%v)", d, ok)
	}

	// Capture log rotated (total shrank): count from zero again.
	writeHookLog(t, log, hookLine("s", 5, 1, 0, 0))
	d, ok = takeAgyHookDelta(state, "k", "s", 2)
	if !ok || d != (AntigravityHookUsage{InputTokens: 5, OutputTokens: 1}) {
		t.Fatalf("after rotation delta = %+v (ok=%v)", d, ok)
	}
}

// Sessions logged by older versions have no baseline. Their past usage was
// already written, so it must not be attributed to the next turn.
func TestTakeAgyHookDeltaMigratesLegacySession(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "capture.jsonl")
	t.Setenv("ATRACK_AGY_HOOK_LOG", log)

	writeHookLog(t, log, hookLine("s", 1000, 100, 0, 0))
	if d, ok := takeAgyHookDelta(dir, "k", "s", 3); ok {
		t.Fatalf("legacy session returned %+v; want baseline only", d)
	}
	writeHookLog(t, log, hookLine("s", 1000, 100, 0, 0), hookLine("s", 20, 2, 0, 0))
	d, ok := takeAgyHookDelta(dir, "k", "s", 3)
	if !ok || d != (AntigravityHookUsage{InputTokens: 20, OutputTokens: 2}) {
		t.Fatalf("delta after migration = %+v (ok=%v)", d, ok)
	}
}

// A baseline saved before v0.18 summed cache reads and writes. The first delta
// after upgrading compares sums, so nothing already counted is counted again.
func TestTakeAgyHookDeltaUpgradesSummedBaseline(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "capture.jsonl")
	t.Setenv("ATRACK_AGY_HOOK_LOG", log)
	// Old baseline: 100 in, 10 out, 50 cache (30 written + 20 read).
	if err := os.WriteFile(agyBaselinePath(dir, "k"), []byte(`{"InputTokens":100,"OutputTokens":10,"CacheReadTokens":50}`), 0600); err != nil {
		t.Fatal(err)
	}
	writeHookLog(t, log, hookLine("s", 100, 10, 30, 20), hookLine("s", 40, 4, 7, 9))
	d, ok := takeAgyHookDelta(dir, "k", "s", 1)
	if !ok || d != (AntigravityHookUsage{InputTokens: 40, OutputTokens: 4, CacheReadTokens: 16}) {
		t.Fatalf("first delta after upgrade = %+v (ok=%v)", d, ok)
	}
	writeHookLog(t, log, hookLine("s", 100, 10, 30, 20), hookLine("s", 40, 4, 7, 9), hookLine("s", 1, 1, 2, 3))
	d, ok = takeAgyHookDelta(dir, "k", "s", 2)
	if !ok || d != (AntigravityHookUsage{InputTokens: 1, OutputTokens: 1, CacheReadTokens: 3, CacheWriteTokens: 2}) {
		t.Fatalf("next delta = %+v (ok=%v)", d, ok)
	}
}

// End to end: the session's logged tokens must sum to the hook total instead
// of every turn carrying the whole session total.
func TestProcessAntigravitySessionDoesNotRepeatSessionTotal(t *testing.T) {
	home := isolateHome(t)
	loadConfig()
	startWatcherAnHourAgo(t)
	log := filepath.Join(home, "capture.jsonl")
	t.Setenv("ATRACK_AGY_HOOK_LOG", log)

	const uuid = "0f9a2c3e-1111-2222-3333-444455556666"
	logsDir := filepath.Join(home, ".gemini", "antigravity-cli", "brain", uuid, ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0755); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(logsDir, "transcript.jsonl")
	src := geminiSource()
	idle := func() {
		old := time.Now().Add(-time.Minute)
		os.Chtimes(transcript, old, old)
	}

	turn := func(q, a string) string {
		return fmt.Sprintf(`{"source":"USER_EXPLICIT","content":%q}`+"\n"+`{"source":"MODEL","content":%q}`+"\n", q, a)
	}

	// Pass 1: two turns appear at once, hook total 300/30.
	if err := os.WriteFile(transcript, []byte(turn("q1", "a1")+turn("q2", "a2")), 0644); err != nil {
		t.Fatal(err)
	}
	writeHookLog(t, log, hookLine(uuid, 100, 10, 0, 0), hookLine(uuid, 200, 20, 0, 0))
	idle()
	src.process(transcript)

	// Pass 2: one more turn, hook grows by 50/5.
	f, _ := os.OpenFile(transcript, os.O_APPEND|os.O_WRONLY, 0644)
	_, _ = f.WriteString(turn("q3", "a3"))
	f.Close()
	writeHookLog(t, log, hookLine(uuid, 100, 10, 0, 0), hookLine(uuid, 200, 20, 0, 0), hookLine(uuid, 50, 5, 0, 0))
	idle()
	src.process(transcript)

	logs := getLogsFromAllFiles()
	if len(logs) != 3 {
		t.Fatalf("got %d entries, want 3", len(logs))
	}
	in, out := 0, 0
	for _, e := range logs {
		in += e.TokensIn
		out += e.TokensOut
	}
	if in != 350 || out != 35 {
		t.Fatalf("summed tokens in=%d out=%d, want 350/35 (hook total); entries: %+v", in, out, logs)
	}
	if logs[2].TokensIn != 50 || logs[2].TokensOut != 5 {
		t.Fatalf("third turn = %d/%d, want 50/5", logs[2].TokensIn, logs[2].TokensOut)
	}
}

// Without hook data, Gemini/Antigravity tokens are len/4 estimates and must
// be flagged as such.
func TestProcessGeminiSessionFlagsEstimatedTokens(t *testing.T) {
	home := isolateHome(t)
	loadConfig()
	startWatcherAnHourAgo(t)
	t.Setenv("ATRACK_AGY_HOOK_LOG", filepath.Join(home, "no-capture.jsonl"))

	dir := filepath.Join(home, ".gemini", "antigravity-cli", "brain", "u-1", ".system_generated", "logs")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(dir, "transcript.jsonl")
	data := `{"source":"USER_EXPLICIT","content":"what is two plus two"}` + "\n" + `{"source":"MODEL","content":"four"}` + "\n"
	if err := os.WriteFile(transcript, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Minute)
	os.Chtimes(transcript, old, old)
	geminiSource().process(transcript)

	logs := getLogsFromAllFiles()
	if len(logs) != 1 || !logs[0].IsEstimated {
		t.Fatalf("entries = %+v, want one entry flagged is_estimated", logs)
	}
}

// startWatcherAnHourAgo makes files written by a test count as created after
// the watcher started, even once their mtime is moved into the past.
func startWatcherAnHourAgo(t *testing.T) {
	t.Helper()
	prev := watcherStartTime
	watcherStartTime = time.Now().Add(-time.Hour)
	t.Cleanup(func() { watcherStartTime = prev })
}
