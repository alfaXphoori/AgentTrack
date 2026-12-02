package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/alfaXphoori/AgentTrack/internal/paths"
)

type copilotRun struct {
	t      *testing.T
	path   string
	src    appendSource
	logged []LogEntry
}

func newCopilotRun(t *testing.T, path string, src appendSource) *copilotRun {
	t.Helper()
	prev := watcherStartTime
	watcherStartTime = time.Now().Add(-time.Hour)
	t.Cleanup(func() { watcherStartTime = prev })
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	r := &copilotRun{t: t, path: path, src: src}
	r.src.Log = func(e LogEntry) { r.logged = append(r.logged, e) }
	return r
}

func (r *copilotRun) appendLines(lines ...string) {
	r.t.Helper()
	f, err := os.OpenFile(r.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		r.t.Fatal(err)
	}
	f.WriteString(strings.Join(lines, "\n") + "\n")
	f.Close()
}

// idle backdates the file so the next pass treats it as idle.
func (r *copilotRun) idle() {
	old := time.Now().Add(-time.Hour)
	os.Chtimes(r.path, old, old)
}

func (r *copilotRun) questions() string {
	var q []string
	for _, e := range r.logged {
		q = append(q, e.Question+"="+e.Answer)
	}
	return strings.Join(q, ",")
}

func (r *copilotRun) expect(want string) {
	r.t.Helper()
	if got := r.questions(); got != want {
		r.t.Fatalf("logged %q, want %q", got, want)
	}
}

// --- VS Code -----------------------------------------------------------------

func vsRequest(id, prompt string) string {
	b, _ := json.Marshal(map[string]interface{}{
		"requestId": id, "message": map[string]string{"text": prompt},
		"modelId": "copilot/gpt-4.1", "response": []interface{}{},
	})
	return string(b)
}

func newVSCodeRun(t *testing.T) *copilotRun {
	home := isolateHome(t)
	loadConfig()
	path := filepath.Join(copilotStoragePath(home), "ws1", "chatSessions", "sess.jsonl")
	return newCopilotRun(t, path, copilotSource())
}

func TestReplayMutationLog(t *testing.T) {
	var state interface{}
	for _, l := range []string{
		`{"kind":0,"v":{"sessionId":"s","requests":[{"response":[{"value":"a"},{"value":"b"}]}]}}`,
		`{"kind":2,"k":["requests",0,"response"],"v":[{"value":"c"}],"i":1}`, // truncate to 1, push
		`{"kind":2,"k":["requests",0,"response"],"v":[{"value":"d"}]}`,       // plain push
		`{"kind":1,"k":["requests",0,"result"],"v":{"timings":{}}}`,
		`{"kind":1,"k":["requests",5,"result"],"v":{}}`, // out of range: ignored
		`{"kind":3,"k":["sessionId"]}`,
	} {
		var rec map[string]interface{}
		json.Unmarshal([]byte(l), &rec)
		state = replayMutationLog(state, rec)
	}
	got, _ := json.Marshal(state)
	want := `{"requests":[{"response":[{"value":"a"},{"value":"c"},{"value":"d"}],"result":{"timings":{}}}]}`
	if string(got) != want {
		t.Fatalf("state = %s\nwant    %s", got, want)
	}
}

// A request is logged once VS Code marks it complete, not while its response
// is still streaming (F13): earlier versions logged "pending" placeholders.
func TestVSCodeCopilotLogsCompletedRequestsOnly(t *testing.T) {
	r := newVSCodeRun(t)
	r.appendLines(`{"kind":0,"v":{"sessionId":"S1","requests":[]}}`)
	r.src.process(r.path)
	r.appendLines(`{"kind":2,"k":["requests"],"v":[` + vsRequest("r1", "q1") + `]}`)
	r.src.process(r.path)
	r.appendLines(`{"kind":2,"k":["requests",0,"response"],"v":[{"kind":"markdownContent","content":{"value":"part one"}}]}`)
	r.src.process(r.path)
	r.expect("") // still streaming, file not idle

	r.appendLines(
		`{"kind":2,"k":["requests",0,"response"],"v":[{"value":"part two"}]}`,
		`{"kind":1,"k":["requests",0,"result"],"v":{"timings":{"totalElapsed":900}}}`,
	)
	r.src.process(r.path)
	r.expect("q1=part one\npart two")

	e := r.logged[0]
	if e.SessionID != "S1" || e.SourceID != "vscode-copilot:S1:r1" || e.Model != "copilot/gpt-4.1" || !e.IsEstimated {
		t.Fatalf("entry = %+v", e)
	}

	// A second request: a later request also closes the one before it.
	r.appendLines(`{"kind":2,"k":["requests"],"v":[` + vsRequest("r2", "q2") + `]}`)
	r.appendLines(`{"kind":2,"k":["requests"],"v":[` + vsRequest("r3", "q3") + `]}`)
	r.src.process(r.path)
	r.expect("q1=part one\npart two,q2=")

	// The last one has no answer: it is not logged even when idle.
	r.idle()
	r.src.process(r.path)
	r.expect("q1=part one\npart two,q2=")
	st, _ := loadWatchState("vscode-copilot", r.path)
	if st.Offset != 2 || st.LegacyTurns != 2 {
		t.Fatalf("state = %+v, want request index 2", st)
	}
	if n, _ := readLoggedCount(filepath.Join(paths.WatcherStateDir(copilotLegacyStateName), "S1.logged")); n != 2 {
		t.Fatalf("legacy count = %d, want 2", n)
	}
}

// An answered request that never gets a completion mark is logged once the
// file has been idle, and not again when VS Code marks it complete later.
func TestVSCodeCopilotIdleRequestLoggedOnce(t *testing.T) {
	r := newVSCodeRun(t)
	r.appendLines(`{"kind":0,"v":{"sessionId":"S2","requests":[` + vsRequest("r1", "q1") + `]}}`)
	r.src.process(r.path)
	r.appendLines(`{"kind":2,"k":["requests",0,"response"],"v":[{"value":"ans"}]}`)
	r.idle()
	r.src.process(r.path)
	r.expect("q1=ans")
	r.appendLines(`{"kind":1,"k":["requests",0,"modelState"],"v":{"value":1}}`)
	r.src.process(r.path)
	r.expect("q1=ans")
}

func TestVSCodeCopilotMigrationAndPriming(t *testing.T) {
	r := newVSCodeRun(t)
	reqs := vsRequest("r1", "q1") + "," + vsRequest("r2", "q2")
	r.appendLines(`{"kind":0,"v":{"sessionId":"S3","requests":[`+reqs+`]}}`,
		`{"kind":2,"k":["requests"],"v":[`+vsRequest("r3", "q3")+`]}`,
		`{"kind":2,"k":["requests",2,"response"],"v":[{"value":"a3"}]}`,
		`{"kind":1,"k":["requests",2,"result"],"v":{}}`)
	saveLoggedCount(paths.WatcherStateDir(copilotLegacyStateName), "S3", 2) // old watcher saw r1, r2
	r.src.process(r.path)
	r.expect("q3=a3")

	// Priming marks the whole session; only what comes later is logged.
	home := os.Getenv("HOME")
	r2 := newCopilotRun(t, filepath.Join(copilotStoragePath(home), "ws2", "chatSessions", "p.jsonl"), copilotSource())
	r2.appendLines(`{"kind":0,"v":{"sessionId":"P","requests":[` + reqs + `]}}`)
	primeCopilot(home, true)
	r2.src.process(r2.path)
	r2.appendLines(`{"kind":2,"k":["requests"],"v":[`+vsRequest("r3", "q3")+`]}`,
		`{"kind":2,"k":["requests",2,"response"],"v":[{"value":"a3"}]}`,
		`{"kind":1,"k":["requests",2,"result"],"v":{}}`)
	r2.src.process(r2.path)
	r2.expect("q3=a3")
}

// --- Copilot CLI --------------------------------------------------------------

func cliEvent(typ string, data map[string]interface{}) string {
	b, _ := json.Marshal(map[string]interface{}{"type": typ, "id": "e-" + typ, "data": data})
	return string(b)
}

func copilotCLIFixture() []string {
	user := func(id, q string) string {
		return cliEvent("user.message", map[string]interface{}{"content": q, "messageId": id})
	}
	asst := func(a string) string {
		return cliEvent("assistant.message", map[string]interface{}{"content": a, "model": "gpt-5.6"})
	}
	return []string{
		cliEvent("session.start", map[string]interface{}{"sessionId": "x"}),
		user("m1", "<current_datetime>now</current_datetime>q1"),
		cliEvent("assistant.turn_start", map[string]interface{}{}),
		asst("working on it"),
		cliEvent("assistant.turn_end", map[string]interface{}{}),
		asst("final 1"),
		cliEvent("session.task_complete", map[string]interface{}{"success": true}),
		user("m2", "q2"),
		asst(""), // tool-only call
		cliEvent("session.task_complete", map[string]interface{}{}),
		user("m3", "q3"),
		asst("first"),
		asst("final 3"),
		cliEvent("session.shutdown", map[string]interface{}{}),
	}
}

func newCLIRun(t *testing.T) *copilotRun {
	home := isolateHome(t)
	loadConfig()
	return newCopilotRun(t, filepath.Join(home, ".copilot", "session-state", "sid", "events.jsonl"), copilotCLISource())
}

func TestCopilotCLIIncrementalMatchesWholeFile(t *testing.T) {
	whole := newCLIRun(t)
	whole.appendLines(copilotCLIFixture()...)
	whole.src.process(whole.path)
	whole.expect("q1=final 1,q3=final 3")

	inc := newCLIRun(t)
	for _, l := range copilotCLIFixture() {
		inc.appendLines(l)
		inc.src.process(inc.path)
	}
	inc.expect("q1=final 1,q3=final 3")
	e := inc.logged[1]
	if e.SourceID != "copilot-cli:sid:m3" || e.Model != "gpt-5.6" || e.SessionID != "sid" {
		t.Fatalf("entry = %+v", e)
	}
	if n, _ := readLoggedCount(filepath.Join(paths.WatcherStateDir(copilotCLILegacyStateName), "sid.logged")); n != 2 {
		t.Fatalf("legacy count = %d, want 2 (q2 had no answer)", n)
	}
}

// The turn still running is logged only after the file has gone idle, with
// the answer it has by then (the old watcher logged its first message).
func TestCopilotCLIRunningTurnWaitsForIdle(t *testing.T) {
	r := newCLIRun(t)
	lines := copilotCLIFixture()[:12] // q3 has its first message only
	r.appendLines(lines...)
	r.src.process(r.path)
	r.expect("q1=final 1")
	r.idle()
	r.src.process(r.path)
	r.expect("q1=final 1,q3=first")
	r.appendLines(copilotCLIFixture()[12:]...)
	r.src.process(r.path)
	r.expect("q1=final 1,q3=first")
}

func TestCopilotCLIMigration(t *testing.T) {
	r := newCLIRun(t)
	r.appendLines(copilotCLIFixture()...)
	saveLoggedCount(paths.WatcherStateDir(copilotCLILegacyStateName), "sid", 1)
	r.src.process(r.path)
	r.expect("q3=final 3")
}

func TestClipUTF8(t *testing.T) {
	s := strings.Repeat("ก", 40) // 3 bytes each
	got := clipUTF8(s, 100)
	if !utf8.ValidString(got) || len(got) != 99 {
		t.Fatalf("clipUTF8 = %d bytes, valid=%v", len(got), utf8.ValidString(got))
	}
	if clipUTF8("abc", 100) != "abc" {
		t.Fatal("short string changed")
	}
}
