package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Claude Code repeats a call's usage on every record of that call; the turn
// sums each call once and keeps cache reads and writes apart (F10: tokens
// were an estimate stored as exact, and only the last call's output counted).
func TestClaudeTurnUsageAndMetadata(t *testing.T) {
	fx := newClaudeFixture(t)
	call := func(id, text string, in, out, read, write int) string {
		return `{"type":"assistant","message":{"id":"` + id + `","model":"claude-test","content":[{"type":"text","text":"` + text + `"}],` +
			`"usage":{"input_tokens":` + strconv.Itoa(in) + `,"output_tokens":` + strconv.Itoa(out) +
			`,"cache_read_input_tokens":` + strconv.Itoa(read) + `,"cache_creation_input_tokens":` + strconv.Itoa(write) + `}}}`
	}
	fx.append(
		`{"type":"user","uuid":"u1","timestamp":"2026-11-25T03:26:28.252Z","cwd":"/work/proj","gitBranch":"feat/x","message":{"role":"user","content":"q1"}}`,
		call("m1", "thinking", 3, 100, 1000, 200),
		call("m1", "a1", 3, 100, 1000, 200), // same call, second block
		claudeToolResult(),
		call("m2", "done", 2, 50, 1300, 0),
		`{"type":"system","subtype":"turn_duration","durationMs":14444}`,
		`{"type":"user","uuid":"u2","message":{"role":"user","content":"q2"}}`,
		`{"type":"assistant","message":{"model":"claude-test","content":[{"type":"text","text":"no usage here"}]}}`,
		claudeDone,
	)
	fx.src.process(fx.path)
	if len(fx.logged) != 2 {
		t.Fatalf("logged %d entries", len(fx.logged))
	}
	e := fx.logged[0]
	if e.TokensIn != 5 || e.TokensOut != 150 || e.CacheTokens != 2300 || e.CacheWriteTokens != 200 || e.IsEstimated {
		t.Fatalf("usage = in %d out %d read %d write %d est %v", e.TokensIn, e.TokensOut, e.CacheTokens, e.CacheWriteTokens, e.IsEstimated)
	}
	if e.Timestamp != "2026-11-25T03:26:28.252Z" || e.Workspace != "/work/proj" || e.GitBranch != "feat/x" || e.Duration != 14.444 {
		t.Fatalf("metadata = %q %q %q %v", e.Timestamp, e.Workspace, e.GitBranch, e.Duration)
	}
	if !fx.logged[1].IsEstimated {
		t.Fatal("a turn without usage must be marked estimated")
	}
}

func TestCodexTurnMetadata(t *testing.T) {
	r := newCodexRun(t)
	r.appendLines(
		`{"timestamp":"2026-12-01T10:00:00Z","type":"session_meta","payload":{"id":"s","cwd":"/start","git":{"branch":"main"}}}`,
		`{"timestamp":"2026-12-01T10:00:01Z","type":"turn_context","payload":{"model":"gpt-5-codex","cwd":"/work"}}`,
		`{"timestamp":"2026-12-01T10:00:02Z","type":"event_msg","payload":{"type":"user_message","message":"q1"}}`,
		`{"timestamp":"2026-12-01T10:00:03Z","type":"event_msg","payload":{"type":"agent_message","message":"a1"}}`,
	)
	r.src.process(r.path) // q1 open: offset stays on it, carry holds cwd/branch
	r.appendLines(`{"timestamp":"2026-12-01T10:00:04Z","type":"event_msg","payload":{"type":"task_complete"}}`)
	r.src.process(r.path)
	if len(r.logged) != 1 {
		t.Fatalf("logged %d", len(r.logged))
	}
	e := r.logged[0]
	if e.Timestamp != "2026-12-01T10:00:02Z" || e.Workspace != "/work" || e.GitBranch != "main" {
		t.Fatalf("metadata = %q %q %q", e.Timestamp, e.Workspace, e.GitBranch)
	}
}

func TestCopilotCLITurnMetadata(t *testing.T) {
	r := newCLIRun(t)
	r.appendLines(
		`{"type":"session.start","timestamp":"2026-09-29T15:06:31Z","data":{"sessionId":"x","context":{"cwd":"/mnt/ce","branch":"main"}}}`,
		`{"type":"user.message","timestamp":"2026-09-29T15:07:00Z","data":{"content":"q1","messageId":"m1"}}`,
		`{"type":"assistant.message","data":{"content":"a1","model":"gpt-5.6"}}`,
	)
	r.src.process(r.path) // resume offset stays at q1; cwd comes from carry
	r.appendLines(`{"type":"session.task_complete","data":{}}`)
	r.src.process(r.path)
	if len(r.logged) != 1 {
		t.Fatalf("logged %d", len(r.logged))
	}
	e := r.logged[0]
	if e.Timestamp != "2026-09-29T15:07:00Z" || e.Workspace != "/mnt/ce" || e.GitBranch != "main" {
		t.Fatalf("metadata = %q %q %q", e.Timestamp, e.Workspace, e.GitBranch)
	}
}

func TestVSCodeCopilotTurnMetadata(t *testing.T) {
	r := newVSCodeRun(t)
	wsDir := filepath.Dir(filepath.Dir(r.path))
	os.WriteFile(filepath.Join(wsDir, "workspace.json"), []byte(`{"folder":"file:///home/u/my%20proj"}`), 0644)
	r.appendLines(`{"kind":0,"v":{"sessionId":"S","requests":[{"requestId":"r1","timestamp":1764583200000,"message":{"text":"q"},"response":[{"value":"a"}],"result":{}}]}}`)
	r.src.process(r.path)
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
	if got := fileURIPath("file:///c%3A/Users/me/proj"); got != filepath.FromSlash("c:/Users/me/proj") {
		t.Fatalf("windows uri -> %q", got)
	}
	if fileURIPath("vscode-remote://ssh-remote+h/home/x") != "" {
		t.Fatal("remote uri must not map to a local path")
	}
}

// addLog files a watcher entry under the time it happened, in the configured
// zone, and never guesses its workspace from the watcher's own directory.
func TestAddLogUsesRecordTimeAndNoWorkspaceGuess(t *testing.T) {
	isolateHome(t)
	loadConfig()
	config.Timezone = "Asia/Bangkok"
	addWatcherLog(LogEntry{Category: "AutoLog", Question: "q", Model: "m", Timestamp: "2026-10-31T20:30:00Z", SourceID: "t:s:1"})
	logs := getLogsFromAllFiles()
	if len(logs) != 1 {
		t.Fatalf("got %d logs", len(logs))
	}
	e := logs[0]
	if e.Timestamp != "2026-11-01 03:30:00" {
		t.Fatalf("timestamp = %q", e.Timestamp)
	}
	if !strings.HasSuffix(filepath.ToSlash(e.File), "2026_11.jsonl") {
		t.Fatalf("filed in %s, want the November log", e.File)
	}
	if e.Workspace != "" || e.GitBranch != "" {
		t.Fatalf("watcher entry got workspace %q branch %q from the process", e.Workspace, e.GitBranch)
	}

	addLog(LogEntry{Message: "manual"})
	if logs := getLogsFromAllFiles(); len(logs) != 2 || logs[1].Workspace == "" {
		t.Fatalf("a manual entry still takes the current directory")
	}
}
