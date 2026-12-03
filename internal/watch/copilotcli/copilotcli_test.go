package copilotcli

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

// --- Copilot CLI -------------------------------------------------------------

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
	home := watchtest.IsolateHome(t)
	return newCopilotRun(t, filepath.Join(home, ".copilot", "session-state", "sid", "events.jsonl"), Source(watchtest.Env(t)))
}

func TestCopilotCLIIncrementalMatchesWholeFile(t *testing.T) {
	whole := newCLIRun(t)
	whole.appendLines(copilotCLIFixture()...)
	whole.src.Process(whole.path)
	whole.expect("q1=final 1,q3=final 3")

	inc := newCLIRun(t)
	for _, l := range copilotCLIFixture() {
		inc.appendLines(l)
		inc.src.Process(inc.path)
	}
	inc.expect("q1=final 1,q3=final 3")
	e := inc.logged[1]
	if e.SourceID != "copilot-cli:sid:m3" || e.Model != "gpt-5.6" || e.SessionID != "sid" ||
		e.TokensIn == 0 || e.TokensIn != watchtest.EstimateTokens("q3") {
		t.Fatalf("entry = %+v", e)
	}
	if n, _ := watch.ReadLoggedCount(filepath.Join(paths.WatcherStateDir(copilotCLILegacyStateName), "sid.logged")); n != 2 {
		t.Fatalf("legacy count = %d, want 2 (q2 had no answer)", n)
	}
}

// The turn still running is logged only after the file has gone idle, with
// the answer it has by then (the old watcher logged its first message).
func TestCopilotCLIRunningTurnWaitsForIdle(t *testing.T) {
	r := newCLIRun(t)
	lines := copilotCLIFixture()[:12] // q3 has its first message only
	r.appendLines(lines...)
	r.src.Process(r.path)
	r.expect("q1=final 1")
	r.idle()
	r.src.Process(r.path)
	r.expect("q1=final 1,q3=first")
	r.appendLines(copilotCLIFixture()[12:]...)
	r.src.Process(r.path)
	r.expect("q1=final 1,q3=first")
}

func TestCopilotCLIMigration(t *testing.T) {
	r := newCLIRun(t)
	r.appendLines(copilotCLIFixture()...)
	watch.SaveLoggedCount(paths.WatcherStateDir(copilotCLILegacyStateName), "sid", 1)
	r.src.Process(r.path)
	r.expect("q3=final 3")
}

func TestCopilotCLITurnMetadata(t *testing.T) {
	r := newCLIRun(t)
	r.appendLines(
		`{"type":"session.start","timestamp":"2026-09-29T15:06:31Z","data":{"sessionId":"x","context":{"cwd":"/mnt/ce","branch":"main"}}}`,
		`{"type":"user.message","timestamp":"2026-09-29T15:07:00Z","data":{"content":"q1","messageId":"m1"}}`,
		`{"type":"assistant.message","data":{"content":"a1","model":"gpt-5.6"}}`,
	)
	r.src.Process(r.path) // resume offset stays at q1; cwd comes from carry
	r.appendLines(`{"type":"session.task_complete","data":{}}`)
	r.src.Process(r.path)
	if len(r.logged) != 1 {
		t.Fatalf("logged %d", len(r.logged))
	}
	e := r.logged[0]
	if e.Timestamp != "2026-09-29T15:07:00Z" || e.Workspace != "/mnt/ce" || e.GitBranch != "main" {
		t.Fatalf("metadata = %q %q %q", e.Timestamp, e.Workspace, e.GitBranch)
	}
}
