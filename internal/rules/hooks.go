package rules

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// ---------------------------------------------------------------------------
// Shell hooks
// ---------------------------------------------------------------------------

const (
	hookStart = "# >>> AgentTrack Shell Hooks >>>"
	hookEnd   = "# <<< AgentTrack Shell Hooks <<<"
)

// replaceHookBlocks replaces the first AgentTrack block in content with
// replacement and drops any further ones, reporting whether it found a block.
// Everything outside the blocks is the user's and is kept:
//   - Older versions wrote the block without a final newline, so a line
//     appended later can be glued to the end marker. It gets its own line.
//   - A block starts at the last start marker before its end marker, so a
//     damaged block without an end marker never swallows the lines after it.
//
// The blank lines before a block and the line break after it belong to the
// block; replacement must supply its own.
func replaceHookBlocks(content, replacement string) (string, bool) {
	var b strings.Builder
	found := false
	for {
		end := strings.Index(content, hookEnd)
		if end < 0 {
			break
		}
		rest := content[end+len(hookEnd):]
		start := strings.LastIndex(content[:end], hookStart)
		if start < 0 { // end marker without a block: not ours to remove
			b.WriteString(content[:len(content)-len(rest)])
			content = rest
			continue
		}
		b.WriteString(strings.TrimRight(content[:start], "\n"))
		if found {
			b.WriteString("\n")
		} else {
			b.WriteString(replacement)
		}
		found = true
		content = strings.TrimPrefix(strings.TrimPrefix(rest, "\r"), "\n")
	}
	b.WriteString(content)
	return b.String(), found
}

// HookBlock returns the rc-file block that routes Copilot CLI through
// `atrack run`. Arguments are forwarded as "$@" after "--", so the prompt text
// is never re-parsed by a shell.
func HookBlock(executable string) string {
	exe := ShellQuote(executable)
	return fmt.Sprintf(`
# >>> AgentTrack Shell Hooks >>>
# AgentTrack: Intercept Copilot CLI
gh() {
  if [ "$1" = "copilot" ]; then
    %s run --model gh-copilot -- gh "$@"
  else
    command gh "$@"
  fi
}
copilot() {
  %s run --model copilot-cli -- copilot "$@"
}
# <<< AgentTrack Shell Hooks <<<`, exe, exe)
}

func shellProfiles(home string) []string {
	return []string{
		filepath.Join(home, ".zshrc"),
		filepath.Join(home, ".bashrc"),
		filepath.Join(home, ".bash_profile"),
		filepath.Join(home, ".profile"),
	}
}

// RefreshHooks rewrites AgentTrack hook blocks that already exist in the
// user's shell profiles, without adding the block anywhere new. It runs when
// the background service starts so that an update replaces hooks written by
// an older (unsafe) version, even though `atrack update` itself runs the old
// binary.
func RefreshHooks(executable string) {
	home, _ := os.UserHomeDir()
	if home == "" {
		return
	}
	block := HookBlock(executable)

	for _, profile := range shellProfiles(home) {
		data, err := os.ReadFile(profile)
		if err != nil {
			continue
		}
		content := string(data)
		updated, found := replaceHookBlocks(content, "\n"+block+"\n")
		if found && updated != content {
			if err := os.WriteFile(profile, []byte(updated), 0644); err == nil {
				fmt.Printf("✅ Refreshed AgentTrack hooks in %s\n", profile)
			}
		}
	}
}

// InstallHooks adds the AgentTrack block to the shell profiles that exist,
// or replaces the block already there; executable is the atrack command.
func InstallHooks(executable string) {
	home, _ := os.UserHomeDir()
	if home == "" {
		return
	}

	// ---------------------------------------------------------------------------
	// 1. Zsh / Bash Hooks (macOS/Linux)
	// ---------------------------------------------------------------------------
	fullHookBlock := HookBlock(executable)

	for _, profile := range shellProfiles(home) {
		if _, err := os.Stat(profile); err != nil {
			continue
		}
		data, _ := os.ReadFile(profile)
		content := string(data)

		// Replace an existing AgentTrack block if any, else append one.
		updated, found := replaceHookBlocks(content, "\n"+fullHookBlock+"\n")
		if !found {
			updated = content + "\n" + fullHookBlock + "\n"
		}

		if updated != content {
			os.WriteFile(profile, []byte(updated), 0644)
			fmt.Printf("✅ Updated hooks in %s\n", profile)
		}
	}

	// PowerShell Auto-Init hook was removed to prevent project-level file creation.
}

// RemoveHooks removes the AgentTrack block from the shell profiles
// (and, on Windows, the PowerShell profile).
func RemoveHooks() {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Printf("Warning: could not resolve home directory: %v\n", err)
		return
	}

	profiles := []string{
		filepath.Join(home, ".zshrc"),
		filepath.Join(home, ".bashrc"),
		filepath.Join(home, ".bash_profile"),
		filepath.Join(home, ".profile"),
	}

	// PowerShell Profile cleanup
	if runtime.GOOS == "windows" {
		out, err := exec.Command("powershell", "-NoProfile", "-Command", "$PROFILE").Output()
		if err == nil {
			profilePath := strings.TrimSpace(string(out))
			if profilePath != "" {
				profiles = append(profiles, profilePath)
			}
		}
	}

	for _, profile := range profiles {
		data, err := os.ReadFile(profile)
		if err != nil {
			continue
		}

		content := string(data)
		updated, found := replaceHookBlocks(content, "\n")

		if found && updated != content {
			if err := os.WriteFile(profile, []byte(updated), 0644); err != nil {
				fmt.Printf("Warning: could not update %s: %v\n", profile, err)
				continue
			}
			fmt.Printf("Removed AgentTrack hooks from %s\n", profile)
		}
	}
}
