package gemini

import (
	"fmt"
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

type geminiRun struct {
	t      *testing.T
	home   string
	path   string
	src    watch.Source
	logged []model.LogEntry
}

func newGeminiRun(t *testing.T, antigravity bool) *geminiRun {
	t.Helper()
	home := watchtest.IsolateHome(t)
	startWatcherAnHourAgo(t)
	t.Setenv("ATRACK_AGY_HOOK_LOG", filepath.Join(home, "capture.jsonl"))

	var dir, name string
	if antigravity {
		dir = filepath.Join(home, ".gemini", "antigravity-cli", "brain", "uuid-1", ".system_generated", "logs")
		name = "transcript.jsonl"
	} else {
		dir = filepath.Join(home, ".gemini", "tmp", "projhash", "chats")
		name = "session-2026-12-01T10-00-abc.jsonl"
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	r := &geminiRun{t: t, home: home, path: filepath.Join(dir, name)}
	r.src = Source(watchtest.Env(t))
	r.src.Log = func(e model.LogEntry) { r.logged = append(r.logged, e) }
	return r
}

func (r *geminiRun) add(lines ...string) {
	r.t.Helper()
	f, err := os.OpenFile(r.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		r.t.Fatal(err)
	}
	f.WriteString(strings.Join(lines, "\n") + "\n")
	f.Close()
}

func (r *geminiRun) idle() {
	old := time.Now().Add(-time.Minute)
	os.Chtimes(r.path, old, old)
}

func (r *geminiRun) summary() string {
	var out []string
	for _, e := range r.logged {
		out = append(out, fmt.Sprintf("%s|%s|%s|%s|%v|%.2f|%s", e.Question, e.Answer, e.Model, e.SessionID, e.ToolsUsed, e.Duration, e.SourceID))
	}
	return strings.Join(out, "\n")
}

func gUser(id, ts, text string) string {
	return fmt.Sprintf(`{"id":%q,"timestamp":%q,"type":"user","content":[{"text":%q}]}`, id, ts, text)
}

func gModel(id, ts, model, text string, tools ...string) string {
	calls := []string{}
	for _, tl := range tools {
		calls = append(calls, fmt.Sprintf(`{"name":%q}`, tl))
	}
	return fmt.Sprintf(`{"id":%q,"timestamp":%q,"type":"gemini","model":%q,"content":%q,"toolCalls":[%s]}`, id, ts, model, text, strings.Join(calls, ","))
}

func geminiFixture() []string {
	return []string{
		`{"sessionId":"sess-9","projectHash":"projhash"}`,
		gUser("m1", "2026-12-01T10:00:00Z", "list files"),
		gModel("m2", "2026-12-01T10:00:02.5Z", "gemini-2.5-pro", "", "ls"),
		gModel("m3", "2026-12-01T10:00:04Z", "gemini-2.5-pro", "Here are the files\nmore"),
		gModel("m4", "2026-12-01T10:00:05Z", "gemini-2.5-pro", "Created At: tool output"), // not an answer
		gUser("m5", "2026-12-01T10:01:00Z", "thanks"),
		gModel("m6", "2026-12-01T10:01:01Z", "gemini-2.5-flash", "You're welcome"),
	}
}

// One pass over the whole file and one pass per appended line must log the
// same turns; the last turn waits for the next prompt or for the file to idle.
func TestGeminiWatcherIncrementalMatchesWholeFile(t *testing.T) {
	whole := newGeminiRun(t, false)
	whole.add(geminiFixture()...)
	whole.src.Process(whole.path)
	whole.idle()
	whole.src.Process(whole.path)

	inc := newGeminiRun(t, false)
	for _, l := range geminiFixture() {
		inc.add(l)
		inc.src.Process(inc.path)
	}
	if len(inc.logged) != 1 {
		t.Fatalf("before idle logged %d turns, want 1 (last turn still open)", len(inc.logged))
	}
	inc.idle()
	inc.src.Process(inc.path)

	want := strings.Join([]string{
		"list files|Here are the files|gemini-2.5-pro|sess-9|[ls]|2.50|gemini:session-2026-12-01T10-00-abc.jsonl:m1",
		"thanks|You're welcome|gemini-2.5-flash|sess-9|[]|1.00|gemini:session-2026-12-01T10-00-abc.jsonl:m5",
	}, "\n")
	if got := whole.summary(); got != want {
		t.Fatalf("whole file:\n%s\nwant:\n%s", got, want)
	}
	if got := inc.summary(); got != want {
		t.Fatalf("line by line:\n%s\nwant:\n%s", got, want)
	}
	for _, e := range whole.logged {
		if !e.IsEstimated {
			t.Fatalf("%q not flagged estimated", e.Question)
		}
	}
}

// A later reply in the same turn is part of that turn's answer (the old
// watcher logged the turn at its first text and dropped the rest).
func TestGeminiWatcherWaitsForWholeAnswer(t *testing.T) {
	r := newGeminiRun(t, false)
	r.add(gUser("u1", "", "q"), gModel("a1", "", "m", "part one"))
	r.src.Process(r.path)
	r.add(gModel("a2", "", "m", "part two"))
	r.idle()
	r.src.Process(r.path)
	if len(r.logged) != 1 || r.logged[0].TokensOut != max(1, len("part one\npart two")/4) {
		t.Fatalf("logged %+v, want one turn covering both replies", r.logged)
	}
}

func TestGeminiWatcherMigratesLegacyCount(t *testing.T) {
	r := newGeminiRun(t, false)
	r.add(geminiFixture()...)
	r.add(gUser("m7", "", "third"), gModel("m8", "", "gemini-2.5-flash", "ok"))
	stateDir := paths.WatcherStateDir(geminiLegacyStateName)
	if err := os.WriteFile(filepath.Join(stateDir, filepath.Base(r.path)+".logged"), []byte("2"), 0600); err != nil {
		t.Fatal(err)
	}
	r.idle()
	r.src.Process(r.path)
	if len(r.logged) != 1 || r.logged[0].Question != "third" {
		t.Fatalf("logged %q, want only the third turn", r.summary())
	}
	if n, _ := watch.ReadLoggedCount(filepath.Join(stateDir, filepath.Base(r.path)+".logged")); n != 3 {
		t.Fatalf("legacy count = %d, want 3", n)
	}
}

// Antigravity: the model comes from the user's last "Model Selection" change,
// and the prompt is unwrapped from <USER_REQUEST>.
func TestAntigravityModelChangeAndPromptUnwrap(t *testing.T) {
	r := newGeminiRun(t, true)
	r.add(
		`{"source":"USER_EXPLICIT","content":"<USER_REQUEST>\nfirst\n</USER_REQUEST>"}`,
		`{"source":"MODEL","content":"one"}`,
		`{"source":"USER_EXPLICIT","content":"USER_SETTINGS_CHANGE The user changed setting `+"`Model Selection`"+` from A to Claude Opus 5.5. No need to comment"}`,
		`{"source":"MODEL","content":"noted"}`,
		`{"source":"USER_EXPLICIT","content":"second"}`,
		`{"source":"MODEL","content":"two"}`,
	)
	r.idle()
	r.src.Process(r.path)
	var got []string
	for _, e := range r.logged {
		got = append(got, e.Question+"@"+e.Model)
	}
	if g := strings.Join(got, ","); !strings.HasPrefix(g, "first@agy,") || !strings.HasSuffix(g, ",second@Claude Opus 5.5") {
		t.Fatalf("logged %s", g)
	}
}

// Priming records the session's hook total, so the next turn gets only usage
// added after priming.
func TestPrimeGeminiSetsHookBaseline(t *testing.T) {
	r := newGeminiRun(t, true)
	capture := filepath.Join(r.home, "capture.jsonl")
	r.add(`{"source":"USER_EXPLICIT","content":"old"}`, `{"source":"MODEL","content":"old answer"}`)
	writeHookLog(t, capture, hookLine("uuid-1", 1000, 100, 0, 0))
	Prime(watchtest.Env(t), r.home, true)

	r.add(`{"source":"USER_EXPLICIT","content":"new"}`, `{"source":"MODEL","content":"new answer"}`)
	writeHookLog(t, capture, hookLine("uuid-1", 1000, 100, 0, 0), hookLine("uuid-1", 30, 3, 0, 0))
	r.idle()
	r.src.Process(r.path)
	if len(r.logged) != 1 || r.logged[0].Question != "new" || r.logged[0].TokensIn != 30 || r.logged[0].TokensOut != 3 || r.logged[0].IsEstimated {
		t.Fatalf("logged %+v, want only 'new' with billed 30/3", r.logged)
	}
}
