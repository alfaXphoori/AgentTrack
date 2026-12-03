package codex

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alfaXphoori/AgentTrack/internal/model"
	"github.com/alfaXphoori/AgentTrack/internal/watch"
	"github.com/alfaXphoori/AgentTrack/internal/watch/watchtest"
)

func codexTokenCount(in, cached, out int) string {
	return fmt.Sprintf(`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":%d,"cached_input_tokens":%d,"output_tokens":%d,"reasoning_output_tokens":0,"total_tokens":%d},"last_token_usage":{"input_tokens":0,"cached_input_tokens":0,"output_tokens":0,"reasoning_output_tokens":0,"total_tokens":0}}}}`,
		in, cached, out, in+out)
}

// codexTurnsIn parses a whole rollout and returns the turns the old watcher
// would have counted (finished, with content).
func codexTurnsIn(t *testing.T, path string) []watch.Turn {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	res, err := parseCodexTurns(f, 0, nil, "sess", watchtest.EstimateTokens)
	if err != nil {
		t.Fatal(err)
	}
	var out []watch.Turn
	for _, tr := range res.Turns {
		if tr.Legacy {
			out = append(out, tr)
		}
	}
	return out
}

type codexTok struct {
	in, cache, out int
	estimated      bool
}

func codexTokOf(e model.LogEntry) codexTok {
	return codexTok{e.TokensIn, e.CacheTokens, e.TokensOut, e.IsEstimated}
}

func codexEvent(typ, msg string) string {
	return fmt.Sprintf(`{"type":"event_msg","payload":{"type":%q,"message":%q}}`, typ, msg)
}

// total_token_usage is cumulative for the session; each turn must get only its
// own share, even with several requests per turn and repeated token_count
// events (Codex re-emits them, e.g. for rate-limit updates).
func TestParseCodexTurnsUsesPerTurnUsage(t *testing.T) {
	lines := []string{
		`{"type":"turn_context","payload":{"model":"gpt-5-codex"}}`,
		codexEvent("user_message", "q1"),
		codexEvent("agent_message", "a1"),
		codexTokenCount(1000, 200, 50),
		codexTokenCount(1000, 200, 50), // duplicate
		codexEvent("task_complete", ""),

		codexEvent("user_message", "q2"),
		codexTokenCount(2500, 900, 80), // two requests in this turn
		codexTokenCount(4000, 1500, 120),
		codexEvent("agent_message", "a2"),
		codexEvent("task_complete", ""),

		codexEvent("user_message", "q3"),
		codexEvent("agent_message", "a3"), // no token_count at all
		codexEvent("task_complete", ""),
		`{"type":"event_msg","payload":{"type":"token_count","info":null}}`,
	}
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	turns := codexTurnsIn(t, path)
	if len(turns) != 3 {
		t.Fatalf("got %d turns, want 3", len(turns))
	}
	want := []codexTok{
		{800, 200, 50, false},
		{1700, 1300, 70, false},
		{0, 0, 0, true}, // no token_count: estimated from the question
	}
	for i, w := range want {
		got := codexTokOf(turns[i].Entry)
		if w.estimated {
			got.in = 0
		}
		if got != w {
			t.Errorf("turn %d (%s): %+v, want %+v", i+1, turns[i].Entry.Question, got, w)
		}
	}
	if turns[0].Entry.Model != "gpt-5-codex" {
		t.Errorf("model = %q", turns[0].Entry.Model)
	}
}

func TestProcessCodexFileLogsBilledUsage(t *testing.T) {
	home := watchtest.IsolateHome(t)
	path := filepath.Join(home, "rollout.jsonl")
	lines := []string{
		codexEvent("user_message", "q1"),
		codexEvent("agent_message", "a1"),
		codexTokenCount(1000, 200, 50),
		codexEvent("task_complete", ""),
		codexEvent("user_message", "q2"),
		codexEvent("agent_message", "a2"),
		codexTokenCount(1600, 500, 90),
		codexEvent("task_complete", ""),
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	Source(watchtest.Env(t)).Process(path)

	logs := watchtest.Logs()
	if len(logs) != 2 {
		t.Fatalf("got %d entries, want 2", len(logs))
	}
	type tok struct{ in, cache, out int }
	got := []tok{{logs[0].TokensIn, logs[0].CacheTokens, logs[0].TokensOut}, {logs[1].TokensIn, logs[1].CacheTokens, logs[1].TokensOut}}
	want := []tok{{800, 200, 50}, {300, 300, 40}}
	for i := range want {
		if got[i] != want[i] || logs[i].IsEstimated {
			t.Errorf("entry %d = %+v estimated=%v, want %+v billed", i, got[i], logs[i].IsEstimated, want[i])
		}
	}
}

// The ".logged" state counts turns, so which turns count must match older
// versions: an answerless turn counted iff a token_count arrived in it.
func TestParseCodexTurnsCountMatchesLegacyRule(t *testing.T) {
	write := func(lines ...string) string {
		p := filepath.Join(t.TempDir(), "rollout.jsonl")
		if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// q2 has no answer but a (repeated) token_count: counted, as before.
	p := write(
		codexEvent("user_message", "q1"), codexEvent("agent_message", "a1"), codexTokenCount(1000, 0, 50), codexEvent("task_complete", ""),
		codexEvent("user_message", "q2"), codexTokenCount(1000, 0, 50), codexEvent("task_complete", ""),
		codexEvent("user_message", "q3"), codexEvent("agent_message", "a3"), codexTokenCount(1500, 0, 80), codexEvent("task_complete", ""),
	)
	turns := codexTurnsIn(t, p)
	if len(turns) != 3 {
		t.Fatalf("got %d turns, want 3 (answerless turn with token_count must count)", len(turns))
	}
	if q2, q3 := codexTokOf(turns[1].Entry), codexTokOf(turns[2].Entry); !q2.estimated || q3 != (codexTok{500, 0, 30, false}) {
		t.Fatalf("usage: q2=%+v q3=%+v", q2, q3)
	}

	// q2 has neither answer nor token_count: not counted, as before.
	p = write(
		codexEvent("user_message", "q1"), codexEvent("agent_message", "a1"), codexTokenCount(1000, 0, 50), codexEvent("task_complete", ""),
		codexEvent("user_message", "q2"), codexEvent("task_complete", ""),
		codexEvent("user_message", "q3"), codexEvent("agent_message", "a3"), codexEvent("task_complete", ""),
	)
	if turns = codexTurnsIn(t, p); len(turns) != 2 {
		t.Fatalf("got %d turns, want 2", len(turns))
	}
}

// A turn without token_count events is estimated from its question.
func TestCodexTurnWithoutUsageIsEstimated(t *testing.T) {
	r := newCodexRun(t)
	r.appendLines(codexEvent("user_message", "how do I sort a map"), codexEvent("agent_message", "a1"), codexEvent("task_complete", ""))
	r.src.Process(r.path)
	if len(r.logged) != 1 {
		t.Fatalf("logged %d entries", len(r.logged))
	}
	if e := r.logged[0]; !e.IsEstimated || e.TokensIn == 0 || e.TokensIn != watchtest.EstimateTokens("how do I sort a map") {
		t.Fatalf("entry = %+v, want TokensIn estimated from the question", e)
	}
}
