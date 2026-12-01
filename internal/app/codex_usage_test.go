package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func codexTokenCount(in, cached, out int) string {
	return fmt.Sprintf(`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":%d,"cached_input_tokens":%d,"output_tokens":%d,"reasoning_output_tokens":0,"total_tokens":%d},"last_token_usage":{"input_tokens":0,"cached_input_tokens":0,"output_tokens":0,"reasoning_output_tokens":0,"total_tokens":0}}}}`,
		in, cached, out, in+out)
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

	turns, err := parseCodexTurns(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 3 {
		t.Fatalf("got %d turns, want 3", len(turns))
	}
	want := []struct {
		usage    codexUsage
		hasUsage bool
	}{
		{codexUsage{input: 1000, cached: 200, output: 50}, true},
		{codexUsage{input: 3000, cached: 1300, output: 70}, true},
		{codexUsage{}, false},
	}
	for i, w := range want {
		if turns[i].usage != w.usage || turns[i].hasUsage != w.hasUsage {
			t.Errorf("turn %d (%s): usage=%+v has=%v, want %+v has=%v",
				i+1, turns[i].question, turns[i].usage, turns[i].hasUsage, w.usage, w.hasUsage)
		}
	}
	if turns[0].model != "gpt-5-codex" {
		t.Errorf("model = %q", turns[0].model)
	}
}

func TestProcessCodexFileLogsBilledUsage(t *testing.T) {
	home := isolateHome(t)
	loadConfig()
	state := filepath.Join(home, "codex_state")
	if err := os.MkdirAll(state, 0755); err != nil {
		t.Fatal(err)
	}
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

	processCodexFile(path, "sess", state)

	logs := getLogsFromAllFiles()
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
	turns, err := parseCodexTurns(p, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 3 {
		t.Fatalf("got %d turns, want 3 (answerless turn with token_count must count)", len(turns))
	}
	if turns[1].hasUsage || turns[2].usage != (codexUsage{input: 500, output: 30}) {
		t.Fatalf("usage: q2=%+v/%v q3=%+v", turns[1].usage, turns[1].hasUsage, turns[2].usage)
	}

	// q2 has neither answer nor token_count: not counted, as before.
	p = write(
		codexEvent("user_message", "q1"), codexEvent("agent_message", "a1"), codexTokenCount(1000, 0, 50), codexEvent("task_complete", ""),
		codexEvent("user_message", "q2"), codexEvent("task_complete", ""),
		codexEvent("user_message", "q3"), codexEvent("agent_message", "a3"), codexEvent("task_complete", ""),
	)
	if turns, _ = parseCodexTurns(p, false); len(turns) != 2 {
		t.Fatalf("got %d turns, want 2", len(turns))
	}
}
