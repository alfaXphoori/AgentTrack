package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/paths"
)

// The single source of truth for the logging rule is ~/.atrack/rules.md. To keep
// `atrack init` from leaving rule fragments scattered across tool configs with no
// way back, every injection is recorded here so `atrack uninstall-rules` can
// reverse exactly what AgentTrack added — and nothing else.

type ruleInstall struct {
	Tool string `json:"tool"`
	Kind string `json:"kind"` // file | json_key | claude_config | yaml_message
	Path string `json:"path,omitempty"`
	Key  string `json:"key,omitempty"`
	// SHA256 of a created file's content, so uninstall can tell whether the
	// user has edited it since. Empty for entries from older versions.
	SHA256 string `json:"sha256,omitempty"`
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func manifestPath() string { return filepath.Join(paths.AppDir(), "installed_rules.json") }

func loadInstalledRules() []ruleInstall {
	var m []ruleInstall
	data, err := os.ReadFile(manifestPath())
	if err != nil {
		return nil
	}
	if err := json.Unmarshal(data, &m); err != nil {
		// Keep the damaged record for the user instead of letting the next
		// recordRule silently replace it and forget every earlier install.
		backup := uniqueBackupPath(manifestPath())
		if os.Rename(manifestPath(), backup) == nil {
			fmt.Printf("⚠️  %s was unreadable (%v); moved it to %s.\n", manifestPath(), err, backup)
			fmt.Println("   Injections it recorded must be removed by hand; see that file.")
		}
		return nil
	}
	return m
}

// manifestHas reports whether an install is already recorded.
func manifestHas(tool, kind, path, key string) bool {
	for _, e := range loadInstalledRules() {
		if e.Tool == tool && e.Kind == kind && e.Path == path && e.Key == key {
			return true
		}
	}
	return false
}

// recordRule adds one reversible install entry to the manifest. Entries are
// kept across `atrack init` runs (a re-run must not forget what an earlier
// run injected) and recorded once.
func recordRule(tool, kind, path, key string) {
	saveRuleInstall(ruleInstall{Tool: tool, Kind: kind, Path: path, Key: key})
}

// recordRuleFile records a created file together with its content hash.
func recordRuleFile(tool, path string, content []byte) {
	saveRuleInstall(ruleInstall{Tool: tool, Kind: "file", Path: path, SHA256: sha256Hex(content)})
}

func saveRuleInstall(r ruleInstall) {
	if manifestHas(r.Tool, r.Kind, r.Path, r.Key) {
		return
	}
	m := append(loadInstalledRules(), r)
	if data, err := json.MarshalIndent(m, "", "  "); err == nil {
		_ = os.WriteFile(manifestPath(), data, 0600)
	}
}

// uninstallRules reverses every recorded injection, leaving the canonical
// ~/.atrack/rules.md in place.
func uninstallRules() {
	m := loadInstalledRules()
	if len(m) == 0 {
		fmt.Println("No AgentTrack rule installs are recorded — nothing to remove.")
		return
	}
	removed, manual := 0, 0
	for _, e := range m {
		switch e.Kind {
		case "file":
			if e.SHA256 != "" {
				if data, err := os.ReadFile(e.Path); err == nil && sha256Hex(data) != e.SHA256 {
					fmt.Printf("✋ [%s] %s was edited after AgentTrack created it; left in place, delete it yourself if you no longer need it\n", e.Tool, e.Path)
					manual++
					continue
				}
			}
			if err := os.Remove(e.Path); err == nil {
				fmt.Printf("🧹 [%s] removed %s\n", e.Tool, e.Path)
				removed++
			}
		case "json_key":
			data, err := os.ReadFile(e.Path)
			if err != nil {
				continue
			}
			var cfg map[string]interface{}
			if json.Unmarshal(data, &cfg) != nil {
				continue
			}
			if _, ok := cfg[e.Key]; ok {
				delete(cfg, e.Key)
				if nd, mErr := json.MarshalIndent(cfg, "", "  "); mErr == nil {
					if os.WriteFile(e.Path, nd, 0644) == nil {
						fmt.Printf("🧹 [%s] removed %q from %s\n", e.Tool, e.Key, e.Path)
						removed++
					}
				}
			}
		case "claude_config":
			_ = exec.Command("claude", "config", "remove", "customInstructions").Run()
			fmt.Printf("🧹 [%s] cleared global customInstructions\n", e.Tool)
			removed++
		case "yaml_message":
			fmt.Printf("✋ [%s] open %s and delete the AgentTrack 'message:' block manually (other settings preserved)\n", e.Tool, e.Path)
			manual++
		}
	}
	_ = os.Remove(manifestPath())
	fmt.Printf("\nDone — %d injection(s) reversed", removed)
	if manual > 0 {
		fmt.Printf(", %d need a manual edit (shown above)", manual)
	}
	fmt.Printf(".\nThe single source of truth remains at %s\n", filepath.Join(paths.AppDir(), "rules.md"))
}

// uniqueBackupPath returns <path>.corrupt-<timestamp>[-n] that does not exist
// yet, so a second corrupt manifest never overwrites an earlier backup.
func uniqueBackupPath(path string) string {
	base := fmt.Sprintf("%s.corrupt-%s", path, time.Now().Format("20060102-150405"))
	candidate := base
	for i := 1; ; i++ {
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d", base, i)
	}
}
