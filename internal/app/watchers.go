package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/linereader"
)

var watcherStartTime = time.Now()

// ---------------------------------------------------------------------------
// Gemini Detect Model
// ---------------------------------------------------------------------------

func findGeminiModel(v interface{}) string {
	if dict, ok := v.(map[string]interface{}); ok {
		for k, val := range dict {
			if k == "model" {
				if s, ok := val.(string); ok && strings.Contains(strings.ToLower(s), "gemini") {
					return s
				}
			}
			if m := findGeminiModel(val); m != "" {
				return m
			}
		}
	} else if list, ok := v.([]interface{}); ok {
		for _, item := range list {
			if m := findGeminiModel(item); m != "" {
				return m
			}
		}
	}
	return ""
}

func runDetectGeminiModel(cwd, homeDir string) string {
	tmpBase := filepath.Join(homeDir, ".gemini", "tmp")

	dirs, _ := os.ReadDir(tmpBase)
	targetDir := ""
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		pr := filepath.Join(tmpBase, d.Name(), ".project_root")
		if data, err := os.ReadFile(pr); err == nil {
			if strings.EqualFold(strings.TrimSpace(string(data)), cwd) {
				targetDir = filepath.Join(tmpBase, d.Name())
				break
			}
		}
	}

	if targetDir == "" {
		return ""
	}

	sessions, _ := filepath.Glob(filepath.Join(targetDir, "chats", "session-*.jsonl"))
	sort.Slice(sessions, func(i, j int) bool {
		fi, _ := os.Stat(sessions[i])
		fj, _ := os.Stat(sessions[j])
		if fi != nil && fj != nil {
			return fi.ModTime().Before(fj.ModTime())
		}
		return sessions[i] < sessions[j]
	})

	for i := len(sessions) - 1; i >= 0; i-- {
		file, err := os.Open(sessions[i])
		if err != nil {
			continue
		}
		lr := linereader.New(file, 0, 0)
		var model string
		for line := range lr.Lines(file.Name()) {
			var data interface{}
			if err := json.Unmarshal(line, &data); err == nil {
				if m := findGeminiModel(data); m != "" {
					model = m
				}
			}
		}
		file.Close()
		if model != "" {
			return model
		}
	}
	return ""
}

func detectGeminiModel() {
	cwd, _ := os.Getwd()
	homeDir, _ := os.UserHomeDir()

	model := runDetectGeminiModel(cwd, homeDir)
	if model != "" {
		fmt.Println(model)
		os.Exit(0)
	}
	os.Exit(1)
}

// ---------------------------------------------------------------------------
// Priming
// ---------------------------------------------------------------------------

// PrimeWatchers marks the existing history of every tool as already handled,
// so the watchers log only what happens from now on. With all false, only
// session files the watchers have never seen are primed; files they track
// keep their state, so an install, update or restart neither drops a turn that
// was in progress nor logs history again. With all true (`atrack prime`),
// everything is marked handled.
func PrimeWatchers(all bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}

	primeGemini(home, all) // Gemini CLI and Antigravity
	primeCopilot(home, all)
	primeCopilotCLI(home, all)
	primeClaude(home, all)
	primeCodex(home, all)

	if all {
		fmt.Println("✅ All watcher states primed (ignoring existing history).")
	} else {
		fmt.Println("✅ Watcher states primed for new history.")
	}
}
