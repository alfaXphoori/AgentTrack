package rules

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/alfaXphoori/AgentTrack/internal/paths"
)

// setupInitHome prepares an isolated home with Continue and Cline configs and
// a fake `claude` binary that records being called.
func setupInitHome(t *testing.T) (home, claudeMarker string) {
	t.Helper()
	requireUnix(t)
	home = isolateHome(t)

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
	writeJSON(t, clineSettingsPath(home), map[string]interface{}{"theme": "dark"})
	return home, claudeMarker
}

// clineSettingsPath is where VS Code keeps Cline's settings on this OS.
func clineSettingsPath(home string) string {
	codeUser := filepath.Join(home, ".config", "Code", "User")
	if runtime.GOOS == "darwin" {
		codeUser = filepath.Join(home, "Library", "Application Support", "Code", "User")
	}
	return filepath.Join(codeUser, "globalStorage", "saoudrizwan.claude-dev", "settings.json")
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

	out := captureOutput(t, initAtrack)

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
	clinePath := clineSettingsPath(home)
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
	captureOutput(t, initAtrack)
	data, err := os.ReadFile(filepath.Join(paths.AppDir(), "rules.md"))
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
	captureOutput(t, initAtrack)
	first := loadInstalledRules()
	if len(first) == 0 {
		t.Fatal("nothing recorded")
	}
	captureOutput(t, initAtrack)
	if second := loadInstalledRules(); len(second) != len(first) {
		t.Fatalf("manifest after re-init has %d entries, want %d: %+v", len(second), len(first), second)
	}

	captureOutput(t, Uninstall)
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
	out := captureOutput(t, initAtrack)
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

func permOf(t *testing.T, p string) os.FileMode {
	t.Helper()
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

// uninstall-rules must not delete a created file the user has since edited;
// entries from older versions (no hash) keep the old behaviour.
func TestUninstallKeepsUserEditedFiles(t *testing.T) {
	home, _ := setupInitHome(t)
	captureOutput(t, initAtrack)
	windsurf := filepath.Join(home, ".windsurfrules")
	if err := os.WriteFile(windsurf, []byte("my own rules\n"), 0644); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(home, "legacy-rule.md")
	if err := os.WriteFile(legacy, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	recordRule("Old Tool", "file", legacy, "")

	out := captureOutput(t, Uninstall)
	if data, err := os.ReadFile(windsurf); err != nil || string(data) != "my own rules\n" {
		t.Fatalf("user-edited .windsurfrules was removed or changed (err=%v)", err)
	}
	if !strings.Contains(out, "was edited after AgentTrack created it") {
		t.Fatalf("no notice for the kept file:\n%s", out)
	}
	if exists(legacy) {
		t.Fatal("legacy entry without a hash was not removed")
	}
	if exists(filepath.Join(home, ".config", "shell_gpt", "roles", "atrack.json")) {
		t.Fatal("unedited created file was not removed")
	}
}

func TestCorruptManifestIsBackedUp(t *testing.T) {
	setupInitHome(t)
	if err := os.WriteFile(manifestPath(), []byte("{corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	out := captureOutput(t, initAtrack)
	if !strings.Contains(out, "was unreadable") {
		t.Fatalf("no warning about the corrupt manifest:\n%s", out)
	}
	backups, _ := filepath.Glob(manifestPath() + ".corrupt-*")
	if len(backups) != 1 {
		t.Fatalf("backups = %v, want 1", backups)
	}
	if data, _ := os.ReadFile(backups[0]); string(data) != "{corrupt" {
		t.Fatalf("backup content = %q", data)
	}
	if len(loadInstalledRules()) == 0 {
		t.Fatal("init did not record its installs after the backup")
	}
}

func TestInitWritesPrivateFiles(t *testing.T) {
	setupInitHome(t)
	captureOutput(t, initAtrack)
	for _, p := range []string{filepath.Join(paths.AppDir(), "rules.md"), manifestPath()} {
		if got := permOf(t, p); got != 0600 {
			t.Errorf("%s mode %o, want 600", filepath.Base(p), got)
		}
	}
}

// Two corrupt manifests handled in the same second keep separate backups.
func TestCorruptManifestBackupsDoNotOverwrite(t *testing.T) {
	setupInitHome(t)
	for _, content := range []string{"{AAA", "{BBB"} {
		if err := os.WriteFile(manifestPath(), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		captureOutput(t, func() { loadInstalledRules() })
	}
	backups, _ := filepath.Glob(manifestPath() + ".corrupt-*")
	var got []string
	for _, b := range backups {
		data, _ := os.ReadFile(b)
		got = append(got, string(data))
	}
	if len(got) != 2 || !strings.Contains(strings.Join(got, ","), "{AAA") || !strings.Contains(strings.Join(got, ","), "{BBB") {
		t.Fatalf("backups = %v (%q), want both corrupt manifests kept", backups, got)
	}
}

// initAtrack runs Init as `atrack init` does for an atrack on PATH.
func initAtrack() { Init("atrack") }

// The rule runs the atrack it was given, quoted for the shell.
func TestInitRuleUsesGivenExecutable(t *testing.T) {
	setupInitHome(t)
	captureOutput(t, func() { Init("/opt/my atrack") })
	data, err := os.ReadFile(filepath.Join(paths.AppDir(), "rules.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "'/opt/my atrack' auto '<user_q>'") {
		t.Fatalf("rule does not run the given executable:\n%s", data)
	}
}
