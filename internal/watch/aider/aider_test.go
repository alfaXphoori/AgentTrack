package aider

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/model"
	"github.com/alfaXphoori/AgentTrack/internal/watch"
	"github.com/alfaXphoori/AgentTrack/internal/watch/watchtest"
)

// aiderHistory builds a history file the way aider/io.py writes one.
type aiderHistory struct{ b strings.Builder }

func (h *aiderHistory) session(model string) *aiderHistory {
	h.b.WriteString("\n# aider chat started at 2026-12-02 10:00:00\n\n")
	h.tool("Aider v0.86.1")
	h.tool("Main model: " + model + " with diff edit format")
	return h
}

func (h *aiderHistory) user(lines ...string) *aiderHistory {
	h.b.WriteString("\n#### " + strings.Join(lines, "  \n#### ") + "  \n")
	return h
}

func (h *aiderHistory) ai(content string) *aiderHistory {
	h.b.WriteString("\n" + strings.TrimSpace(content) + "\n\n")
	return h
}

func (h *aiderHistory) tool(msg string) *aiderHistory {
	h.b.WriteString("> " + msg + "  \n")
	return h
}

func (h *aiderHistory) String() string { return h.b.String() }

func aiderFixture() string {
	h := &aiderHistory{}
	h.session("anthropic/claude-sonnet-4-5").
		user("/add main.go").tool("Added main.go to the chat").
		user("explain main", "in two lines").ai("Main starts the server.\nIt reads config first.").
		tool("Tokens: 2.1k sent, 40 received.").
		user("rename foo").ai("#### not a user line\nRenamed.").tool("Applied edit to main.go").
		session("gpt-4.1").
		user("").ai("Hello.").
		user("add tests").ai("Added tests.")
	return h.String()
}

type aiderRun struct {
	t      *testing.T
	path   string
	src    watch.Source
	logged []model.LogEntry
}

func newAiderRun(t *testing.T) *aiderRun {
	t.Helper()
	home := watchtest.IsolateHome(t)
	ws := filepath.Join(home, "proj")
	os.MkdirAll(ws, 0755)
	r := &aiderRun{t: t, path: filepath.Join(ws, aiderHistoryName), src: Source(watchtest.Env(t))}
	r.src.Log = func(e model.LogEntry) { r.logged = append(r.logged, e) }
	return r
}

func (r *aiderRun) add(s string) {
	r.t.Helper()
	f, err := os.OpenFile(r.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		r.t.Fatal(err)
	}
	f.WriteString(s)
	f.Close()
}

func (r *aiderRun) got() string {
	var out []string
	for _, e := range r.logged {
		out = append(out, e.Question+"|"+e.Answer+"|"+e.Model)
	}
	return strings.Join(out, "\n")
}

const aiderWant = "explain main\nin two lines|Main starts the server.|anthropic/claude-sonnet-4-5\n" +
	"rename foo|#### not a user line|anthropic/claude-sonnet-4-5\n" +
	"add tests|Added tests.|gpt-4.1"

func TestAiderParsesRealHistoryFormat(t *testing.T) {
	r := newAiderRun(t)
	r.add("")
	r.src.Process(r.path) // first sight: primed (empty)
	r.add(aiderFixture())
	r.src.Process(r.path)
	// The last turn is open until the next input or idle.
	want := aiderWant[:strings.LastIndex(aiderWant, "\n")]
	if r.got() != want {
		t.Fatalf("logged:\n%s\nwant:\n%s", r.got(), want)
	}
	old := time.Now().Add(-time.Hour)
	os.Chtimes(r.path, old, old)
	r.src.Process(r.path)
	if r.got() != aiderWant {
		t.Fatalf("after idle:\n%s\nwant:\n%s", r.got(), aiderWant)
	}
	e := r.logged[0]
	if e.Workspace != filepath.Dir(r.path) || !e.IsEstimated || e.TokensIn == 0 || e.TokensIn != watchtest.EstimateTokens(e.Question) || !strings.HasPrefix(e.SourceID, "aider:") ||
		strings.Contains(e.SourceID, "proj") {
		t.Fatalf("entry = %+v", e)
	}
}

// Fed one write at a time, with a pass after each, the watcher logs what one
// pass over the finished file would; the model announced at the top of a
// session is carried past the resume offset.
func TestAiderIncrementalMatchesWholeFile(t *testing.T) {
	r := newAiderRun(t)
	r.add("")
	r.src.Process(r.path)
	for _, line := range strings.SplitAfter(aiderFixture(), "\n") {
		r.add(line)
		r.src.Process(r.path)
	}
	old := time.Now().Add(-time.Hour)
	os.Chtimes(r.path, old, old)
	r.src.Process(r.path)
	if r.got() != aiderWant {
		t.Fatalf("logged:\n%s\nwant:\n%s", r.got(), aiderWant)
	}
}

// A history file found with content already in it is primed even when it was
// written after the watcher started: it holds every past session of a project.
func TestAiderPrimesHistoryOnFirstSight(t *testing.T) {
	r := newAiderRun(t)
	r.add(aiderFixture())
	r.src.Process(r.path)
	if len(r.logged) != 0 {
		t.Fatalf("history logged on first sight: %s", r.got())
	}
	r.add((&aiderHistory{}).user("next").ai("ok").user("after").String())
	r.src.Process(r.path)
	// "add tests" was still open when primed: marked, not logged later.
	if r.got() != "next|ok|gpt-4.1" {
		t.Fatalf("logged:\n%s", r.got())
	}
}

// The watcher follows every workspace in the log, plus the current directory,
// each once.
func TestAiderWorkspacesComeFromTheLog(t *testing.T) {
	env := watch.Env{Logs: func() []model.LogEntry {
		return []model.LogEntry{{Workspace: "/a"}, {Workspace: ""}, {Workspace: "/b"}, {Workspace: "/a"}}
	}}
	cwd, _ := os.Getwd()
	if got, want := strings.Join(aiderWorkspaces(env), ","), "/a,/b,"+cwd; got != want {
		t.Fatalf("workspaces = %s, want %s", got, want)
	}
}
