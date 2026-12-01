package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// setupInitHome prepares an isolated home with Continue and Cline configs and
// a fake `claude` binary that records being called.
func setupInitHome(t *testing.T) (home, claudeMarker string) {
	t.Helper()
	requireUnix(t)
	home = isolateHome(t)
	loadConfig()

	bin := filepath.Join(home, "bin")
	claudeMarker = filepath.Join(home, "claude-called")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\ntouch '"+claudeMarker+"'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	writeJSON(t, filepath.Join(home, ".continue", "config.json"), map[string]interface{}{"models": []string{"x"}})
	writeJSON(t, filepath.Join(home, ".config", "Code", "User", "globalStorage", "saoudrizwan.claude-dev", "settings.json"), map[string]interface{}{"theme": "dark"})
	return home, claudeMarker
}

func writeJSON(t *testing.T, path string, v interface{}) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(v)
	if err := os.WriteFile(path, data, 0640); err != nil {
		t.Fatal(err)
	}
}

func readJSON(t *testing.T, path string) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestInitSkipsWatcherToolsAndRetiredConfigs(t *testing.T) {
	home, claudeMarker := setupInitHome(t)

	out := captureOutput(t, initRules)

	for _, p := range []string{
		filepath.Join(home, ".aider.conf.yml"),
		filepath.Join(home, ".config", "open-interpreter", "profiles", "default.yaml"),
		filepath.Join(home, ".gemini", "config", "skills", "AgentTrack.md"),
	} {
		if exists(p) {
			t.Errorf("init wrote %s", p)
		}
	}
	if exists(claudeMarker) {
		t.Error("init still configures Claude Code")
	}
	if !strings.Contains(out, "background watchers") {
		t.Errorf("init output does not explain watcher-tracked tools:\n%s", out)
	}

	// Watcher-less tools are still configured.
	if !exists(filepath.Join(home, ".windsurfrules")) {
		t.Error("Windsurf rule not created")
	}
	if _, ok := readJSON(t, filepath.Join(home, ".continue", "config.json"))["systemMessage"]; !ok {
		t.Error("Continue systemMessage not injected")
	}
	clinePath := filepath.Join(home, ".config", "Code", "User", "globalStorage", "saoudrizwan.claude-dev", "settings.json")
	cline := readJSON(t, clinePath)
	if cline["customInstructions"] == nil || cline["theme"] != "dark" {
		t.Errorf("Cline settings = %v", cline)
	}
	if got := permOf(t, clinePath); got != 0640 {
		t.Errorf("Cline settings mode changed to %o", got)
	}
}

func TestInitRuleQuotesArguments(t *testing.T) {
	setupInitHome(t)
	captureOutput(t, initRules)
	data, err := os.ReadFile(filepath.Join(appDir, "rules.md"))
	if err != nil {
		t.Fatal(err)
	}
	rule := string(data)
	if !strings.Contains(rule, " auto '<user_q>' '<ai_a_summary>' '<model>' 0 0") {
		t.Fatalf("rule does not single-quote its arguments:\n%s", rule)
	}
	if strings.Contains(rule, `"<user_q>"`) {
		t.Fatalf("rule still double-quotes prompt text:\n%s", rule)
	}
}

// A second init must not forget what the first injected, so uninstall-rules
// can still reverse everything.
func TestReInitKeepsManifestAndUninstallReverses(t *testing.T) {
	home, _ := setupInitHome(t)
	captureOutput(t, initRules)
	first := loadInstalledRules()
	if len(first) == 0 {
		t.Fatal("nothing recorded")
	}
	captureOutput(t, initRules)
	if second := loadInstalledRules(); len(second) != len(first) {
		t.Fatalf("manifest after re-init has %d entries, want %d: %+v", len(second), len(first), second)
	}

	captureOutput(t, uninstallRules)
	if exists(filepath.Join(home, ".windsurfrules")) {
		t.Error("Windsurf rule not removed")
	}
	if _, ok := readJSON(t, filepath.Join(home, ".continue", "config.json"))["systemMessage"]; ok {
		t.Error("Continue systemMessage not removed")
	}
	if m := readJSON(t, filepath.Join(home, ".continue", "config.json")); m["models"] == nil {
		t.Error("uninstall removed the user's own Continue settings")
	}
}

func TestInitWarnsAboutRetiredInstalls(t *testing.T) {
	setupInitHome(t)
	recordRule("Claude Code", "claude_config", "", "customInstructions")
	out := captureOutput(t, initRules)
	if !strings.Contains(out, "atrack uninstall-rules && atrack init") || !strings.Contains(out, "Claude Code") {
		t.Fatalf("no clean-up hint for a legacy Claude Code install:\n%s", out)
	}
}

func TestInjectJSONKeyLeavesNonJSONAlone(t *testing.T) {
	requireUnix(t)
	isolateHome(t)
	p := filepath.Join(t.TempDir(), "config.json")
	for _, orig := range []string{"// comment\n{\"a\": 1,}\n", "null", "null\n", "[]", "\"x\"", ""} {
		if err := os.WriteFile(p, []byte(orig), 0644); err != nil {
			t.Fatal(err)
		}
		captureOutput(t, func() { injectJSONKey("X", p, "k", "v") }) // must not panic
		if data, _ := os.ReadFile(p); string(data) != orig {
			t.Fatalf("config %q was rewritten:\n%s", orig, data)
		}
		if len(loadInstalledRules()) != 0 {
			t.Fatalf("recorded an install that did not happen for %q", orig)
		}
	}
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

func permOf(t *testing.T, p string) os.FileMode {
	t.Helper()
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}
