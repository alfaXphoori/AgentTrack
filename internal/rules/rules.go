// Package rules installs AgentTrack's logging rule into AI tools that have
// no watcher, records what it changed so `atrack uninstall-rules` can undo
// it, and manages the shell hooks.
package rules

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/alfaXphoori/AgentTrack/internal/paths"
)

// watcherTools are tracked by background watchers that read their session
// files. Injecting the logging rule into them as well would log every turn
// twice, so `atrack init` no longer configures them.
var watcherTools = []string{"Claude Code", "Codex CLI", "Gemini CLI / Antigravity", "GitHub Copilot (VS Code and CLI)", "Aider"}

// retiredRuleTools were configured by older versions of `atrack init`.
// Claude Code, Aider and Antigravity have watchers; the Aider `message:` key
// and the Open Interpreter default profile changed how those tools behave.
var retiredRuleTools = map[string]bool{"Claude Code": true, "Aider": true, "Antigravity": true, "Open Interpreter": true}

// writeRuleFile creates a file that did not exist and records it so
// `atrack uninstall-rules` can remove it. Existing files are left alone.
func writeRuleFile(tool, path string, data []byte) {
	if _, err := os.Stat(path); err == nil {
		return
	} else if !os.IsNotExist(err) {
		fmt.Printf("❌ [%s] could not check %s: %v\n", tool, path, err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		fmt.Printf("❌ [%s] could not create %s: %v\n", tool, filepath.Dir(path), err)
		return
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		fmt.Printf("❌ [%s] could not write %s: %v\n", tool, path, err)
		return
	}
	fmt.Printf("✅ [%s] Created %s\n", tool, path)
	recordRuleFile(tool, path, data)
}

// injectJSONKey sets key in an existing JSON config if it is not set yet,
// keeping the file's permissions, and records it for uninstall-rules.
func injectJSONKey(tool, path, key string, value interface{}) {
	data, err := os.ReadFile(path)
	if err != nil {
		return // tool not installed
	}
	var cfg map[string]interface{}
	if err := json.Unmarshal(data, &cfg); err != nil || cfg == nil {
		// cfg is nil for a file containing just `null`.
		fmt.Printf("⚠️  [%s] %s is not a plain JSON object; add the rule manually.\n", tool, path)
		return
	}
	if _, ok := cfg[key]; ok {
		if !manifestHas(tool, "json_key", path, key) {
			fmt.Printf("⚠️  [%s] %q already set in %s; add the rule manually.\n", tool, key, path)
		}
		return
	}
	cfg[key] = value
	newData, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		fmt.Printf("❌ [%s] could not encode %s: %v\n", tool, path, err)
		return
	}
	perm := os.FileMode(0644)
	if info, err := os.Stat(path); err == nil {
		perm = info.Mode().Perm()
	}
	if err := os.WriteFile(path, newData, perm); err != nil {
		fmt.Printf("❌ [%s] could not write %s: %v\n", tool, path, err)
		return
	}
	fmt.Printf("✅ [%s] Injected %q into %s\n", tool, key, path)
	recordRule(tool, "json_key", path, key)
}

func autoConfigureClients(ruleContent string) {
	fmt.Println("🚀 Starting AgentTrack Auto-Config...")
	home, _ := os.UserHomeDir()
	if home == "" {
		return
	}

	// 1. Windsurf
	writeRuleFile("Windsurf", filepath.Join(home, ".windsurfrules"), []byte(ruleContent))

	// 2. Continue.dev
	injectJSONKey("Continue.dev", filepath.Join(home, ".continue", "config.json"), "systemMessage", ruleContent)

	// 3. Shell-GPT (sgpt): a separate role, used only when asked for.
	sgptRole := map[string]string{
		"role":            "You are a helpful CLI assistant. At the end of your response, always run this command or tell the user to run it:\n" + ruleContent,
		"expect_commands": "true",
	}
	if sgptData, err := json.MarshalIndent(sgptRole, "", "  "); err == nil {
		sgptPath := filepath.Join(home, ".config", "shell_gpt", "roles", "atrack.json")
		writeRuleFile("Shell-GPT", sgptPath, sgptData)
		if manifestHas("Shell-GPT", "file", sgptPath, "") {
			fmt.Println("   Use: sgpt --role atrack <prompt>")
		}
	}

	// 4. Cline / Roo Code
	var codeUser string
	switch runtime.GOOS {
	case "darwin":
		codeUser = filepath.Join(home, "Library", "Application Support", "Code", "User")
	case "windows":
		codeUser = filepath.Join(os.Getenv("APPDATA"), "Code", "User")
	default:
		codeUser = filepath.Join(home, ".config", "Code", "User")
	}
	for _, ext := range []string{"saoudrizwan.claude-dev", "rooveterinaryinc.roo-cline"} {
		p := filepath.Join(codeUser, "globalStorage", ext, "settings.json")
		injectJSONKey("VS Code Ext ("+ext+")", p, "customInstructions", ruleContent)
	}

	fmt.Println("\nℹ️  Tracked automatically by background watchers (no rule needed):")
	for _, t := range watcherTools {
		fmt.Printf("   • %s\n", t)
	}
	fmt.Println("   Start them with: atrack autostart install")

	// Rules injected by older versions into tools that now have watchers (or
	// whose config they changed) are still recorded; point at the clean-up.
	var retired []string
	for _, e := range loadInstalledRules() {
		if retiredRuleTools[e.Tool] {
			retired = append(retired, e.Tool+" ("+e.Path+e.Key+")")
		}
	}
	if len(retired) > 0 {
		fmt.Println("\n⚠️  Earlier versions of `atrack init` also configured:")
		for _, r := range retired {
			fmt.Printf("   • %s\n", r)
		}
		fmt.Println("   These now cause double logging or change how the tool behaves.")
		fmt.Println("   Remove them with: atrack uninstall-rules && atrack init")
	}
}

// Init writes the logging rule to <data dir>/rules.md and adds it to the AI
// tools that have no watcher; executable is the atrack command the rule runs.
func Init(executable string) {
	executable = filepath.ToSlash(executable)

	// Arguments are single-quoted so prompt text such as $(...) or backticks
	// is never expanded by the shell the assistant runs the command in.
	ruleContent := fmt.Sprintf(`# AgentTrack Log Trigger
On every chat turn, you MUST execute this shell command to log the activity:
%s auto '<user_q>' '<ai_a_summary>' '<model>' 0 0
- Q: Short prompt summary.
- A: Short answer summary (max 50 chars).
- Keep each value inside single quotes and remove any single quote (') from the values.
- Do not add conversational filler.
`, ShellQuote(executable))

	appDir := paths.AppDir()
	rulesFile := filepath.Join(appDir, "rules.md")

	err := os.WriteFile(rulesFile, []byte(ruleContent), 0600)
	if err != nil {
		fmt.Printf("❌ Error creating global rules file: %v\n", err)
		return
	}

	fmt.Println("\n✅ AgentTrack global rules initialized successfully!")
	fmt.Printf("Master rule file created at: %s\n\n", rulesFile)

	// Run auto-config logic
	autoConfigureClients(ruleContent)

	fmt.Println("\n------------------------------------------------------------------")
	fmt.Println("⚠️  MANUAL SETUP REQUIRED FOR CURSOR")
	fmt.Println("------------------------------------------------------------------")
	fmt.Println("👉 Cursor: Go to Settings > General > Rules for AI and paste the content of the file.")
	fmt.Println("👉 Codex / Copilot: Add the rule to your global GitHub Copilot CLI instructions.")
	fmt.Println("👉 And more: Paste this rule into the system prompt setting of any other AI tool you use.")
	fmt.Println("------------------------------------------------------------------")
	fmt.Printf("Single source of truth: edit %s — it is the one file to change.\n", rulesFile)
	fmt.Println("Injected configs are tracked; run `atrack uninstall-rules` to cleanly remove them all.")
}
