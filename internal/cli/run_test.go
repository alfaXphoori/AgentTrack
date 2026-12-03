package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/alfaXphoori/AgentTrack/internal/rules"
)

func TestParseRunArgs(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		want    runSpec
		wantErr bool
	}{
		{"legacy", []string{"aider --yes"}, runSpec{script: "aider --yes", model: "def"}, false},
		{"legacy with model", []string{"aider", "gpt"}, runSpec{script: "aider", model: "gpt"}, false},
		{"legacy empty model keeps default", []string{"aider", ""}, runSpec{script: "aider", model: "def"}, false},
		{"argv", []string{"--", "gh", "copilot", "-p", "a b"}, runSpec{argv: []string{"gh", "copilot", "-p", "a b"}, model: "def"}, false},
		{"argv --model", []string{"--model", "copilot-cli", "--", "copilot"}, runSpec{argv: []string{"copilot"}, model: "copilot-cli"}, false},
		{"argv -m", []string{"-m", "x", "--", "copilot"}, runSpec{argv: []string{"copilot"}, model: "x"}, false},
		{"argv --model=", []string{"--model=y", "--", "copilot"}, runSpec{argv: []string{"copilot"}, model: "y"}, false},
		{"argv keeps later --", []string{"--", "git", "log", "--", "file"}, runSpec{argv: []string{"git", "log", "--", "file"}, model: "def"}, false},
		{"no args", nil, runSpec{}, true},
		{"empty script", []string{""}, runSpec{}, true},
		{"flag without --", []string{"--model", "x"}, runSpec{}, true},
		{"nothing after --", []string{"--model", "x", "--"}, runSpec{}, true},
		{"unknown flag", []string{"--bogus", "--", "ls"}, runSpec{}, true},
		{"model missing value", []string{"--model", "--", "ls"}, runSpec{}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := parseRunArgs(c.args, "def")
			if c.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

// A failing command must run exactly once. Previously any non-zero exit (and
// any non-TTY stdin, as under `go test`) triggered a second run via sh -c.
func TestExecuteRunRunsFailingCommandOnce(t *testing.T) {
	requireUnix(t)
	counter := filepath.Join(t.TempDir(), "count")
	script := `echo x >> "$1"; exit 3`

	specs := map[string]runSpec{
		"argv":  {argv: []string{"sh", "-c", script, "sh", counter}},
		"shell": {script: "sh -c " + rules.ShellQuote(script) + " sh " + rules.ShellQuote(counter)},
	}
	for name, spec := range specs {
		t.Run(name, func(t *testing.T) {
			_ = os.Remove(counter)
			err := executeRun(spec, &bytes.Buffer{})
			if got := exitCodeOf(err); got != 3 {
				t.Fatalf("exit code = %d (err %v), want 3", got, err)
			}
			data, _ := os.ReadFile(counter)
			if n := strings.Count(string(data), "x"); n != 1 {
				t.Fatalf("command ran %d times, want 1", n)
			}
		})
	}
}

// The argv form must deliver shell metacharacters verbatim and never evaluate them.
func TestExecuteRunArgvDoesNotUseShell(t *testing.T) {
	requireUnix(t)
	dir := t.TempDir()
	m1, m2, m3 := filepath.Join(dir, "m1"), filepath.Join(dir, "m2"), filepath.Join(dir, "m3")
	payload := "what does `touch " + m1 + "` do; touch " + m2 + " $(touch " + m3 + ")"

	var out bytes.Buffer
	if err := executeRun(runSpec{argv: []string{"printf", "%s", payload}}, &out); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	for _, m := range []string{m1, m2, m3} {
		if _, err := os.Stat(m); err == nil {
			t.Fatalf("payload was executed: %s exists", m)
		}
	}
	if !strings.Contains(out.String(), payload) {
		t.Fatalf("output %q does not contain the literal payload", out.String())
	}
}

func TestExecuteRunMissingExecutable(t *testing.T) {
	err := executeRun(runSpec{argv: []string{"atrack-definitely-not-a-command"}}, &bytes.Buffer{})
	if got := exitCodeOf(err); got != 127 {
		t.Fatalf("exit code = %d (err %v), want 127", got, err)
	}
}

func TestRunAgentCmdReturnsChildExitCodeAndLogs(t *testing.T) {
	requireUnix(t)
	isolateHome(t)
	loadConfig()

	if code := runAgentCmd([]string{"--model", "test-run", "--", "sh", "-c", "echo hello; exit 5"}); code != 5 {
		t.Fatalf("exit code = %d, want 5", code)
	}
	logs := getLogsFromAllFiles()
	if len(logs) != 1 {
		t.Fatalf("got %d log entries, want 1", len(logs))
	}
	e := logs[0]
	if e.Model != "test-run" || e.Status != "failed" || !strings.Contains(e.Answer, "hello") {
		t.Fatalf("unexpected entry: model=%q status=%q answer=%q", e.Model, e.Status, e.Answer)
	}
	if e.Question != `sh -c 'echo hello; exit 5'` {
		t.Fatalf("question = %q", e.Question)
	}

	if code := runAgentCmd([]string{"--bogus", "--", "true"}); code != 2 {
		t.Fatalf("usage error exit code = %d, want 2", code)
	}
}
