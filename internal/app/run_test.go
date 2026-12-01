package app

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// isolateHome points every home-relative path used by these tests at a temp
// dir so nothing touches the real ~/.atrack or shell profiles.
func isolateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	appHome := filepath.Join(home, ".atrack")
	// getAppDir does not create an ATRACK_HOME override, only ~/.atrack.
	if err := os.MkdirAll(appHome, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ATRACK_HOME", appHome)
	return home
}

func requireUnix(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell test")
	}
}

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
		"shell": {script: "sh -c " + shellQuote(script) + " sh " + shellQuote(counter)},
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

// The installed hook must forward prompt text as arguments, never re-parse it.
func TestHookBlockForwardsArgsWithoutShellEvaluation(t *testing.T) {
	requireUnix(t)
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	fake := filepath.Join(dir, "fake atrack") // space in path exercises quoting
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\"; done > \""+argsFile+"\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "pwned")
	payload := "what does `touch " + marker + "` do; $(touch " + marker + ")"

	for _, tc := range []struct {
		call string
		want []string
	}{
		{`copilot -p "$PAYLOAD"`, []string{"run", "--model", "copilot-cli", "--", "copilot", "-p", payload}},
		{`gh copilot suggest "$PAYLOAD"`, []string{"run", "--model", "gh-copilot", "--", "gh", "copilot", "suggest", payload}},
	} {
		_ = os.Remove(argsFile)
		script := hookBlock(fake) + "\n" + tc.call + "\n"
		cmd := exec.Command("sh", "-c", script)
		cmd.Env = append(os.Environ(), "PAYLOAD="+payload)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", tc.call, err, out)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Fatalf("%s: payload was executed", tc.call)
		}
		data, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatalf("%s: fake atrack not called: %v", tc.call, err)
		}
		got := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%s: args = %q, want %q", tc.call, got, tc.want)
		}
	}
}

func TestRefreshHooksReplacesOnlyExistingBlocks(t *testing.T) {
	requireUnix(t)
	home := isolateHome(t)

	oldBlock := `# >>> AgentTrack Shell Hooks >>>
copilot() {
  "/old/atrack" run "copilot $*" "copilot-cli"
}
# <<< AgentTrack Shell Hooks <<<`
	bashrc := filepath.Join(home, ".bashrc")
	zshrc := filepath.Join(home, ".zshrc")
	if err := os.WriteFile(bashrc, []byte("export BEFORE=1\n\n"+oldBlock+"\nexport AFTER=1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zshrc, []byte("export ZSH_ONLY=1\n"), 0644); err != nil {
		t.Fatal(err)
	}

	refreshHooks()

	data, _ := os.ReadFile(bashrc)
	got := string(data)
	if strings.Contains(got, `$*`) || !strings.Contains(got, `-- copilot "$@"`) {
		t.Fatalf("hook block not refreshed:\n%s", got)
	}
	if !strings.Contains(got, "export BEFORE=1\n") || !strings.Contains(got, "\nexport AFTER=1\n") {
		t.Fatalf("surrounding lines damaged:\n%s", got)
	}
	if strings.Count(got, "# >>> AgentTrack Shell Hooks >>>") != 1 {
		t.Fatalf("expected exactly one hook block:\n%s", got)
	}

	refreshHooks()
	again, _ := os.ReadFile(bashrc)
	if string(again) != got {
		t.Fatalf("refreshHooks is not idempotent:\n--- first\n%s\n--- second\n%s", got, again)
	}

	z, _ := os.ReadFile(zshrc)
	if string(z) != "export ZSH_ONLY=1\n" {
		t.Fatalf("profile without a hook block was modified:\n%s", z)
	}
	if _, err := os.Stat(filepath.Join(home, ".profile")); err == nil {
		t.Fatal("refreshHooks created a profile that did not exist")
	}
}
