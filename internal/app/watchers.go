package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gofrs/flock"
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
		lr := newLineReader(file, 0, 0)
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

// PrimeWatchers marks every tool's existing history as already handled, so
// the watchers only log what happens from now on.
func PrimeWatchers() {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}

	// 1. Prime Gemini and Antigravity
	primeGemini(home)

	// 2. Prime Copilot (VS Code and CLI)
	primeCopilot(home)
	primeCopilotCLI(home)

	// 3. Prime Claude CLI
	primeClaude(home)

	// 4. Prime Codex CLI
	primeCodex(home)

	fmt.Println("✅ All watcher states primed (ignoring existing history).")
}

// ---------------------------------------------------------------------------
// Aider Watcher
// ---------------------------------------------------------------------------

func processAiderFile(filePath string, stateDir string, workspace string) {
	stateFile := filepath.Join(stateDir, fmt.Sprintf("%x.logged", filePath))

	loggedPairs := 0
	if data, err := os.ReadFile(stateFile); err == nil {
		fmt.Sscanf(string(data), "%d", &loggedPairs)
	}

	data, err := os.ReadFile(filePath)
	if err != nil {
		return
	}
	content := string(data)

	parts := strings.Split(content, "> USER:")
	var pairs []struct{ Q, A string }

	for i := 1; i < len(parts); i++ {
		p := parts[i]
		idx := strings.Index(p, "> ASSISTANT:")
		if idx == -1 {
			continue // No assistant reply yet
		}
		q := strings.TrimSpace(p[:idx])
		a := strings.TrimSpace(p[idx+len("> ASSISTANT:"):])

		// strip out the next chat session if there is one
		if chatIdx := strings.Index(a, "# aider chat started at"); chatIdx != -1 {
			a = strings.TrimSpace(a[:chatIdx])
		}

		pairs = append(pairs, struct{ Q, A string }{Q: q, A: a})
	}

	for idx := loggedPairs; idx < len(pairs); idx++ {
		p := pairs[idx]

		ti := estimateTokens(p.Q)
		to := estimateTokens(p.A)

		summary := strings.TrimSpace(p.A)
		if lines := strings.Split(summary, "\n"); len(lines) > 0 {
			summary = strings.TrimSpace(lines[0])
		}
		summary = clipUTF8(summary, 150)

		entry := LogEntry{
			Category:    "AutoLog",
			Question:    p.Q,
			Answer:      summary,
			Model:       "aider", // We don't easily know the exact model from the md without more parsing
			TokensIn:    ti,
			TokensOut:   to,
			IsEstimated: true,
			Workspace:   workspace,
			Status:      "success",
			Tags:        []string{"aider"},
		}

		loadConfig()
		if cost, ok := calculateLogCost(entry); ok {
			entry.Cost = cost
		}
		addLog(entry)
		fmt.Printf("✅ [aider] %s\n", entry.Question)
	}

	os.WriteFile(stateFile, []byte(fmt.Sprintf("%d", len(pairs))), privateFilePerm)
}

func watchAider() {
	lockPath := filepath.Join(getAppDir(), "aider_watcher.lock")
	fileLock := flock.New(lockPath)
	locked, err := fileLock.TryLock()
	if err != nil || !locked {
		return
	}
	defer fileLock.Unlock()

	fmt.Println("🔍 Starting Aider Watcher (Go Native)...")
	stateDir := watcherStateDir("aider_state")
	os.MkdirAll(stateDir, privateDirPerm)

	for {
		// Collect unique workspaces from existing logs
		logs := getLogsFromAllFiles()
		workspaces := make(map[string]bool)
		for _, l := range logs {
			if l.Workspace != "" {
				workspaces[l.Workspace] = true
			}
		}
		// Also add current working directory
		cwd, _ := os.Getwd()
		workspaces[cwd] = true

		for ws := range workspaces {
			historyFile := filepath.Join(ws, ".aider.chat.history.md")
			if _, err := os.Stat(historyFile); err == nil {
				processAiderFile(historyFile, stateDir, ws)
			}
		}
		time.Sleep(5 * time.Second)
	}
}
