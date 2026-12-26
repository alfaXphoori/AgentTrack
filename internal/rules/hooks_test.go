package rules

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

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
		script := HookBlock(fake) + "\n" + tc.call + "\n"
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

	RefreshHooks("/new/atrack")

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

	RefreshHooks("/new/atrack")
	again, _ := os.ReadFile(bashrc)
	if string(again) != got {
		t.Fatalf("RefreshHooks is not idempotent:\n--- first\n%s\n--- second\n%s", got, again)
	}

	z, _ := os.ReadFile(zshrc)
	if string(z) != "export ZSH_ONLY=1\n" {
		t.Fatalf("profile without a hook block was modified:\n%s", z)
	}
	if _, err := os.Stat(filepath.Join(home, ".profile")); err == nil {
		t.Fatal("RefreshHooks created a profile that did not exist")
	}
}

func requireUnix(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell test")
	}
}

// isolateHome points HOME and ATRACK_HOME at a fresh temp dir.
func isolateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming")) // VS Code data on Windows
	appHome := filepath.Join(home, ".atrack")
	if err := os.MkdirAll(appHome, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ATRACK_HOME", appHome)
	return home
}

func captureOutput(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string)
	go func() {
		var b strings.Builder
		buf := make([]byte, 4096)
		for {
			n, err := r.Read(buf)
			b.Write(buf[:n])
			if err != nil {
				break
			}
		}
		done <- b.String()
	}()
	fn()
	w.Close()
	os.Stdout = old
	return <-done
}

// InstallHooks adds one block to each existing profile (replacing an old
// one), never creates a profile, and RemoveHooks takes the block out again.
func TestInstallAndRemoveHooks(t *testing.T) {
	requireUnix(t)
	home := isolateHome(t)
	bashrc := filepath.Join(home, ".bashrc")
	if err := os.WriteFile(bashrc, []byte("export BEFORE=1\n"), 0644); err != nil {
		t.Fatal(err)
	}

	captureOutput(t, func() { InstallHooks("/opt/my atrack") })
	captureOutput(t, func() { InstallHooks("/opt/my atrack") })
	data, _ := os.ReadFile(bashrc)
	got := string(data)
	if strings.Count(got, "# >>> AgentTrack Shell Hooks >>>") != 1 || !strings.Contains(got, `'/opt/my atrack' run --model copilot-cli`) {
		t.Fatalf("after install:\n%s", got)
	}
	if !strings.HasPrefix(got, "export BEFORE=1\n") {
		t.Fatalf("existing lines damaged:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(home, ".zshrc")); err == nil {
		t.Fatal("InstallHooks created a profile")
	}

	captureOutput(t, RemoveHooks)
	data, _ = os.ReadFile(bashrc)
	if strings.Contains(string(data), "AgentTrack") || !strings.Contains(string(data), "export BEFORE=1") {
		t.Fatalf("after remove:\n%s", data)
	}
}

// Older versions wrote the block without a final newline, so a line appended
// later (by install.sh or another tool) is glued to the end marker. Updating
// or removing the block must never delete the user's own lines.
func TestHookUpdatesKeepUserLines(t *testing.T) {
	requireUnix(t)
	const start, end = "# >>> AgentTrack Shell Hooks >>>", "# <<< AgentTrack Shell Hooks <<<"
	const oldBlock = start + "\ncopilot() {\n  \"/old/atrack\" run \"copilot $*\" \"copilot-cli\"\n}\n" + end

	install := func() { InstallHooks("/new/atrack") }
	refresh := func() { RefreshHooks("/new/atrack") }

	for _, tc := range []struct {
		name    string
		profile string
		keep    []string // must survive, each on a line of its own
	}{
		{"line glued to end marker",
			"export A=1\n\n" + oldBlock + "export B=2\n\nexport C=3\n",
			[]string{"export A=1", "export B=2", "export C=3"}},
		// What v0.17.3's InstallHooks leaves behind before RefreshHooks runs.
		{"glued line, then a second block",
			"export A=1\n\n" + oldBlock + "export B=2\n\nexport C=3\n\n" + HookBlock("/new/atrack") + "\n",
			[]string{"export A=1", "export B=2", "export C=3"}},
		{"start marker without an end",
			start + "\nexport A=1\n" + oldBlock + "\nexport B=2\n",
			[]string{"export A=1", "export B=2"}},
		{"block ends the file",
			"export A=1\n" + oldBlock,
			[]string{"export A=1"}},
		{"Windows line ending",
			"export A=1\n" + oldBlock + "\r\nexport B=2\n",
			[]string{"export A=1", "export B=2"}},
	} {
		for _, op := range []struct {
			name       string
			run        func()
			wantBlocks int
		}{
			{"install", install, 1},
			{"refresh", refresh, 1},
			{"install then refresh", func() { install(); refresh() }, 1},
			{"remove", RemoveHooks, 0},
		} {
			t.Run(tc.name+"/"+op.name, func(t *testing.T) {
				zshrc := filepath.Join(isolateHome(t), ".zshrc")
				if err := os.WriteFile(zshrc, []byte(tc.profile), 0644); err != nil {
					t.Fatal(err)
				}
				captureOutput(t, op.run)
				data, _ := os.ReadFile(zshrc)
				got := string(data)

				for _, line := range tc.keep {
					if !strings.Contains("\n"+got, "\n"+line+"\n") {
						t.Errorf("lost %q", line)
					}
				}
				if n := strings.Count(got, end); n != op.wantBlocks {
					t.Errorf("%d hook blocks, want %d", n, op.wantBlocks)
				}
				if strings.Contains(got, "/old/atrack") {
					t.Error("old hook still present")
				}

				captureOutput(t, op.run)
				if again, _ := os.ReadFile(zshrc); string(again) != got {
					t.Errorf("not idempotent, second run gave:\n%s", again)
				}
				if t.Failed() {
					t.Logf("profile after %s:\n%s", op.name, got)
				}
			})
		}
	}
}
