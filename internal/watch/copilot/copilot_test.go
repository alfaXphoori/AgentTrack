package copilot

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/model"
	"github.com/alfaXphoori/AgentTrack/internal/paths"
	"github.com/alfaXphoori/AgentTrack/internal/watch"
	"github.com/alfaXphoori/AgentTrack/internal/watch/watchtest"
)

type copilotRun struct {
	t      *testing.T
	path   string
	src    watch.Source
	logged []model.LogEntry
}

func newCopilotRun(t *testing.T, path string, src watch.Source) *copilotRun {
	t.Helper()
	watchtest.StartedAnHourAgo(t)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	r := &copilotRun{t: t, path: path, src: src}
	r.src.Log = func(e model.LogEntry) { r.logged = append(r.logged, e) }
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
	home := watchtest.IsolateHome(t)
	path := filepath.Join(copilotStoragePath(home), "ws1", "chatSessions", "sess.jsonl")
	return newCopilotRun(t, path, Source(watchtest.Env(t)))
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
	r.src.Process(r.path)
	r.appendLines(`{"kind":2,"k":["requests"],"v":[` + vsRequest("r1", "q1") + `]}`)
	r.src.Process(r.path)
	r.appendLines(`{"kind":2,"k":["requests",0,"response"],"v":[{"kind":"markdownContent","content":{"value":"part one"}}]}`)
	r.src.Process(r.path)
	r.expect("") // still streaming, file not idle

	r.appendLines(
		`{"kind":2,"k":["requests",0,"response"],"v":[{"value":"part two"}]}`,
		`{"kind":1,"k":["requests",0,"result"],"v":{"timings":{"totalElapsed":900}}}`,
	)
	r.src.Process(r.path)
	r.expect("q1=part one\npart two")

	e := r.logged[0]
	if e.SessionID != "S1" || e.SourceID != "vscode-copilot:S1:r1" || e.Model != "copilot/gpt-4.1" || !e.IsEstimated ||
		e.TokensIn == 0 || e.TokensIn != watchtest.EstimateTokens("q1") {
		t.Fatalf("entry = %+v", e)
	}

	// A second request: a later request also closes the one before it.
	r.appendLines(`{"kind":2,"k":["requests"],"v":[` + vsRequest("r2", "q2") + `]}`)
	r.appendLines(`{"kind":2,"k":["requests"],"v":[` + vsRequest("r3", "q3") + `]}`)
	r.src.Process(r.path)
	r.expect("q1=part one\npart two,q2=")

	// The last one has no answer: it is not logged even when idle.
	r.idle()
	r.src.Process(r.path)
	r.expect("q1=part one\npart two,q2=")
	st, _ := watch.LoadState("vscode-copilot", r.path)
	if st.Offset != 2 || st.LegacyTurns != 2 {
		t.Fatalf("state = %+v, want request index 2", st)
	}
	if n, _ := watch.ReadLoggedCount(filepath.Join(paths.WatcherStateDir(copilotLegacyStateName), "S1.logged")); n != 2 {
		t.Fatalf("legacy count = %d, want 2", n)
	}
}

// An answered request that never gets a completion mark is logged once the
// file has been idle, and not again when VS Code marks it complete later.
func TestVSCodeCopilotIdleRequestLoggedOnce(t *testing.T) {
	r := newVSCodeRun(t)
	r.appendLines(`{"kind":0,"v":{"sessionId":"S2","requests":[` + vsRequest("r1", "q1") + `]}}`)
	r.src.Process(r.path)
	r.appendLines(`{"kind":2,"k":["requests",0,"response"],"v":[{"value":"ans"}]}`)
	r.idle()
	r.src.Process(r.path)
	r.expect("q1=ans")
	r.appendLines(`{"kind":1,"k":["requests",0,"modelState"],"v":{"value":1}}`)
	r.src.Process(r.path)
	r.expect("q1=ans")
}

func TestVSCodeCopilotMigrationAndPriming(t *testing.T) {
	r := newVSCodeRun(t)
	reqs := vsRequest("r1", "q1") + "," + vsRequest("r2", "q2")
	r.appendLines(`{"kind":0,"v":{"sessionId":"S3","requests":[`+reqs+`]}}`,
		`{"kind":2,"k":["requests"],"v":[`+vsRequest("r3", "q3")+`]}`,
		`{"kind":2,"k":["requests",2,"response"],"v":[{"value":"a3"}]}`,
		`{"kind":1,"k":["requests",2,"result"],"v":{}}`)
	watch.SaveLoggedCount(paths.WatcherStateDir(copilotLegacyStateName), "S3", 2) // old watcher saw r1, r2
	r.src.Process(r.path)
	r.expect("q3=a3")

	// Priming marks the whole session; only what comes later is logged.
	home := os.Getenv("HOME")
	r2 := newCopilotRun(t, filepath.Join(copilotStoragePath(home), "ws2", "chatSessions", "p.jsonl"), Source(watchtest.Env(t)))
	r2.appendLines(`{"kind":0,"v":{"sessionId":"P","requests":[` + reqs + `]}}`)
	Prime(watchtest.Env(t), home, true)
	r2.src.Process(r2.path)
	r2.appendLines(`{"kind":2,"k":["requests"],"v":[`+vsRequest("r3", "q3")+`]}`,
		`{"kind":2,"k":["requests",2,"response"],"v":[{"value":"a3"}]}`,
		`{"kind":1,"k":["requests",2,"result"],"v":{}}`)
	r2.src.Process(r2.path)
	r2.expect("q3=a3")
}

func TestVSCodeCopilotTurnMetadata(t *testing.T) {
	r := newVSCodeRun(t)
	wsDir := filepath.Dir(filepath.Dir(r.path))
	os.WriteFile(filepath.Join(wsDir, "workspace.json"), []byte(`{"folder":"file:///home/u/my%20proj"}`), 0644)
	r.appendLines(`{"kind":0,"v":{"sessionId":"S","requests":[{"requestId":"r1","timestamp":1764583200000,"message":{"text":"q"},"response":[{"value":"a"}],"result":{}}]}}`)
	r.src.Process(r.path)
	if len(r.logged) != 1 {
		t.Fatalf("logged %d", len(r.logged))
	}
	e := r.logged[0]
	want := filepath.FromSlash("/home/u/my proj")
	if e.Timestamp != "2025-12-01T10:00:00Z" || e.Workspace != want {
		t.Fatalf("metadata = %q %q", e.Timestamp, e.Workspace)
	}
}

func TestFileURIPath(t *testing.T) {
	if got := watch.FileURIPath("file:///c%3A/Users/me/proj"); got != filepath.FromSlash("c:/Users/me/proj") {
		t.Fatalf("windows uri -> %q", got)
	}
	if watch.FileURIPath("vscode-remote://ssh-remote+h/home/x") != "" {
		t.Fatal("remote uri must not map to a local path")
	}
}
