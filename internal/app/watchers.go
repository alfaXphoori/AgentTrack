package app

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

var watcherStartTime = time.Now()

// ---------------------------------------------------------------------------
// VS Code Copilot Watcher
// ---------------------------------------------------------------------------

func getCopilotLoggedCount(stateDir, sessionID string) int {
	stateFile := filepath.Join(stateDir, sessionID+".logged")
	data, err := os.ReadFile(stateFile)
	if err == nil {
		var count int
		fmt.Sscanf(string(data), "%d", &count)
		return count
	}
	return 0
}

func saveCopilotLoggedCount(stateDir, sessionID string, count int) {
	stateFile := filepath.Join(stateDir, sessionID+".logged")
	os.WriteFile(stateFile, []byte(fmt.Sprintf("%d", count)), privateFilePerm)
}

func extractCopilotResponse(responseList []interface{}) string {
	var texts []string
	for _, item := range responseList {
		if dict, ok := item.(map[string]interface{}); ok {
			if val, ok := dict["value"].(string); ok {
				texts = append(texts, val)
			} else if val, ok := dict["content"].(string); ok {
				texts = append(texts, val)
			} else if msg, ok := dict["message"].(map[string]interface{}); ok {
				if text, ok := msg["text"].(string); ok && text != "" {
					texts = append(texts, text)
				}
			}
		}
	}
	return strings.Join(texts, "\n")
}

func processCopilotFile(filePath, stateDir string) {
	file, err := os.Open(filePath)
	if err != nil {
		return
	}
	defer file.Close()

	var sessionID string
	var requests []map[string]interface{}
	lr := newLineReader(file, 0, 0)

	// First pass
	for line := range lr.Lines(file.Name()) {
		var data map[string]interface{}
		if err := json.Unmarshal(line, &data); err != nil {
			continue
		}

		kind, ok := data["kind"].(float64)
		if !ok {
			continue
		}

		if kind == 0 {
			if v, ok := data["v"].(map[string]interface{}); ok {
				if sessionID == "" {
					if sid, ok := v["sessionId"].(string); ok {
						sessionID = sid
					}
				}
				if reqs, ok := v["requests"].([]interface{}); ok {
					for _, r := range reqs {
						if reqMap, ok := r.(map[string]interface{}); ok {
							reqID := reqMap["requestId"]
							found := false
							for _, existing := range requests {
								if existing["requestId"] == reqID {
									found = true
									break
								}
							}
							if !found {
								requests = append(requests, reqMap)
							}
						}
					}
				}
			}
		} else if kind == 2 {
			if v, ok := data["v"].([]interface{}); ok {
				if k, ok := data["k"].([]interface{}); ok && len(k) == 1 && k[0] == "requests" {
					for _, r := range v {
						if reqMap, ok := r.(map[string]interface{}); ok {
							reqID := reqMap["requestId"]
							found := false
							for _, existing := range requests {
								if existing["requestId"] == reqID {
									found = true
									break
								}
							}
							if !found {
								requests = append(requests, reqMap)
							}
						}
					}
				}
			}
		}
	}

	if sessionID == "" || len(requests) == 0 {
		return
	}

	loggedCount := getCopilotLoggedCount(stateDir, sessionID)
	stateFile := filepath.Join(stateDir, sessionID+".logged")
	if _, err := os.Stat(stateFile); os.IsNotExist(err) {
		// First time seeing this session file!
		// If the file was not modified since the watcher started, ignore its history.
		if info, err := os.Stat(filePath); err == nil {
			if info.ModTime().Before(watcherStartTime) {
				saveCopilotLoggedCount(stateDir, sessionID, len(requests))
				return
			}
		}
	}

	if len(requests) <= loggedCount {
		return
	}

	// Second pass
	file.Seek(0, 0)
	lr = newLineReader(file, 0, 0)
	for line := range lr.Lines(file.Name()) {
		var data map[string]interface{}
		if err := json.Unmarshal(line, &data); err != nil {
			continue
		}
		if kind, ok := data["kind"].(float64); ok && kind == 2 {
			if v, ok := data["v"].([]interface{}); ok {
				if k, ok := data["k"].([]interface{}); ok && len(k) >= 3 && k[0] == "requests" && k[2] == "response" {
					if idxFloat, ok := k[1].(float64); ok {
						idx := int(idxFloat)
						if idx >= 0 && idx < len(requests) {
							requests[idx]["response"] = v
						}
					}
				}
			}
		}
	}

	atrackBin, _ := os.Executable()

	// Log new requests
	for i := loggedCount; i < len(requests); i++ {
		req := requests[i]
		prompt := ""
		if msg, ok := req["message"].(map[string]interface{}); ok {
			if txt, ok := msg["text"].(string); ok {
				prompt = txt
			}
		}
		if prompt == "" {
			continue
		}

		model := "vscode-copilot"
		if m, ok := req["modelId"].(string); ok && m != "" {
			model = m
		}

		responseText := ""
		if resp, ok := req["response"].([]interface{}); ok {
			responseText = extractCopilotResponse(resp)
		}
		if responseText == "" {
			responseText = "AI Response (Content hidden or pending)"
		}

		summary := responseText
		if len(summary) > 100 {
			summary = summary[:100]
		}

		cmd := exec.Command(atrackBin, "auto", prompt, summary, model, "0", "0", "0", sessionID, "success", "", "vscode-copilot,auto")
		cmd.Run()
		fmt.Printf("✅ Logged VS Code Copilot: %.50s...\n", prompt)
	}

	saveCopilotLoggedCount(stateDir, sessionID, len(requests))
}

func watchCopilot() {
	lockPath := filepath.Join(getAppDir(), "copilot_watcher.lock")
	fileLock := flock.New(lockPath)
	locked, err := fileLock.TryLock()
	if err != nil || !locked {
		return
	}
	defer fileLock.Unlock()

	fmt.Println("🔍 Starting VS Code Copilot Watcher (Go Native)...")
	homeDir, _ := os.UserHomeDir()

	var storagePath string
	switch runtime.GOOS {
	case "darwin":
		storagePath = filepath.Join(homeDir, "Library", "Application Support", "Code", "User", "workspaceStorage")
	case "windows":
		appData := os.Getenv("APPDATA")
		if appData == "" {
			appData = filepath.Join(homeDir, "AppData", "Roaming")
		}
		storagePath = filepath.Join(appData, "Code", "User", "workspaceStorage")
	default: // linux and others
		storagePath = filepath.Join(homeDir, ".config", "Code", "User", "workspaceStorage")
	}

	stateDir := watcherStateDir("vscode_copilot_state")
	os.MkdirAll(stateDir, privateDirPerm)

	for {
		matches, _ := filepath.Glob(filepath.Join(storagePath, "*", "chatSessions", "*.jsonl"))
		for _, f := range matches {
			processCopilotFile(f, stateDir)
		}
		time.Sleep(5 * time.Second)
	}
}

// ---------------------------------------------------------------------------
// Copilot CLI (GitHub Copilot terminal) Watcher
// ---------------------------------------------------------------------------

type copilotCLITurn struct {
	question     string
	answer       string
	model        string
	outputTokens int
}

func getCopilotCLILoggedCount(stateDir, sessionID string) int {
	stateFile := filepath.Join(stateDir, sessionID+".logged")
	data, err := os.ReadFile(stateFile)
	if err == nil {
		var count int
		fmt.Sscanf(string(data), "%d", &count)
		return count
	}
	return 0
}

func saveCopilotCLILoggedCount(stateDir, sessionID string, count int) {
	stateFile := filepath.Join(stateDir, sessionID+".logged")
	os.WriteFile(stateFile, []byte(fmt.Sprintf("%d", count)), privateFilePerm)
}

var copilotCLICleanRe = regexp.MustCompile(`(?s)<current_datetime>.*?</current_datetime>\s*|<system_reminder>.*?</system_reminder>\s*`)

// spinnerDefiniteRe matches lines with unambiguous spinner characters
var spinnerDefiniteRe = regexp.MustCompile(`(?m)^[ \t]*[◎○◉].*\n?`)

// spinnerCancelRe matches 'esc cancel' lines
var spinnerCancelRe = regexp.MustCompile(`(?m)^[ \t]*●.*esc cancel.*\n?`)

// spinnerBulletRe removes '●' lines that are just progress words like "Working" or "Work" or backspaces
var spinnerBulletRe = regexp.MustCompile(`(?m)^[ \t]*●[ \t\x08]*(Working|Worki|Work|Wor|Wo|W|ng|g|ad|al|au|a)?[ \t\x08]*\n?`)

// copilotStartupRe matches the Copilot CLI ASCII art startup block through "Check for mistakes."
var copilotStartupRe = regexp.MustCompile(`(?s)[\\╭╮╰╯│█▘▝▔]{2,}.*?Check for mistakes\.\s*`)

func cleanCopilotCLIUserMessage(content string) string {
	return strings.TrimSpace(copilotCLICleanRe.ReplaceAllString(content, ""))
}

func cleanCopilotCLIAssistantMessage(content string) string {
	// Normalize line endings to help match interactive overwrites
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")

	// Remove Copilot CLI startup ASCII art block
	content = copilotStartupRe.ReplaceAllString(content, "")

	// Remove spinner/progress lines
	content = spinnerDefiniteRe.ReplaceAllString(content, "")
	content = spinnerCancelRe.ReplaceAllString(content, "")
	content = spinnerBulletRe.ReplaceAllString(content, "")

	// Collapse excessive blank lines
	multiBlank := regexp.MustCompile(`\n{3,}`)
	content = multiBlank.ReplaceAllString(content, "\n\n")

	return strings.TrimSpace(content)
}

func parseCopilotCLITurns(filePath string) ([]copilotCLITurn, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	var turns []copilotCLITurn
	var currentQuestion string
	var bestAnswer string
	var bestModel string
	var bestOutputTokens int
	inTurn := false

	lr := newLineReader(file, 0, 0)

	for line := range lr.Lines(file.Name()) {
		var event map[string]interface{}
		if err := json.Unmarshal(line, &event); err != nil {
			continue
		}
		eventType, _ := event["type"].(string)
		data, _ := event["data"].(map[string]interface{})
		if data == nil {
			continue
		}

		switch eventType {
		case "user.message":
			if inTurn && currentQuestion != "" && bestAnswer != "" {
				turns = append(turns, copilotCLITurn{
					question:     currentQuestion,
					answer:       bestAnswer,
					model:        bestModel,
					outputTokens: bestOutputTokens,
				})
			}
			rawContent, _ := data["content"].(string)
			currentQuestion = cleanCopilotCLIUserMessage(rawContent)
			bestAnswer = ""
			bestModel = ""
			bestOutputTokens = 0
			inTurn = true

		case "assistant.message":
			content, _ := data["content"].(string)
			if content == "" {
				continue
			}
			content = cleanCopilotCLIAssistantMessage(content)
			if content == "" {
				continue
			}
			model, _ := data["model"].(string)
			outputTokens := 0
			if ot, ok := data["outputTokens"].(float64); ok {
				outputTokens = int(ot)
			}
			bestAnswer = content
			if model != "" {
				bestModel = model
			}
			if outputTokens > 0 {
				bestOutputTokens = outputTokens
			}
		}
	}

	if inTurn && currentQuestion != "" && bestAnswer != "" {
		turns = append(turns, copilotCLITurn{
			question:     currentQuestion,
			answer:       bestAnswer,
			model:        bestModel,
			outputTokens: bestOutputTokens,
		})
	}

	return turns, lr.Err()
}

func processCopilotCLIFile(filePath, sessionID, stateDir string) {
	stateFile := filepath.Join(stateDir, sessionID+".logged")
	if _, err := os.Stat(stateFile); os.IsNotExist(err) {
		if info, err := os.Stat(filePath); err == nil {
			if info.ModTime().Before(watcherStartTime) {
				turns, err := parseCopilotCLITurns(filePath)
				if err == nil {
					saveCopilotCLILoggedCount(stateDir, sessionID, len(turns))
				}
				return
			}
		}
	}

	turns, err := parseCopilotCLITurns(filePath)
	if err != nil {
		return
	}

	loggedCount := getCopilotCLILoggedCount(stateDir, sessionID)
	if len(turns) <= loggedCount {
		return
	}

	atrackBin, _ := os.Executable()

	for i := loggedCount; i < len(turns); i++ {
		turn := turns[i]
		if turn.question == "" {
			continue
		}

		model := turn.model
		if model == "" {
			model = "copilot-cli"
		}

		summary := turn.answer
		if len(summary) > 100 {
			summary = summary[:100]
		}

		tokensOut := fmt.Sprintf("%d", turn.outputTokens)
		cmd := exec.Command(atrackBin, "auto", turn.question, summary, model, "0", tokensOut, "0", sessionID, "success", "", "copilot-cli,auto")
		cmd.Run()
		fmt.Printf("✅ Logged Copilot CLI: %.50s...\n", turn.question)
	}

	saveCopilotCLILoggedCount(stateDir, sessionID, len(turns))
}

func watchCopilotCLI() {
	lockPath := filepath.Join(getAppDir(), "copilot_cli_watcher.lock")
	fileLock := flock.New(lockPath)
	locked, err := fileLock.TryLock()
	if err != nil || !locked {
		return
	}
	defer fileLock.Unlock()

	fmt.Println("🔍 Starting Copilot CLI Watcher...")
	homeDir, _ := os.UserHomeDir()
	storagePath := filepath.Join(homeDir, ".copilot", "session-state")
	stateDir := watcherStateDir("copilot_cli_state")
	os.MkdirAll(stateDir, privateDirPerm)

	for {
		matches, _ := filepath.Glob(filepath.Join(storagePath, "*", "events.jsonl"))
		for _, f := range matches {
			sessionID := filepath.Base(filepath.Dir(f))
			processCopilotCLIFile(f, sessionID, stateDir)
		}
		time.Sleep(5 * time.Second)
	}
}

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

	// 2. Prime Copilot
	var storagePath string
	switch runtime.GOOS {
	case "darwin":
		storagePath = filepath.Join(home, "Library", "Application Support", "Code", "User", "workspaceStorage")
	case "windows":
		appData := os.Getenv("APPDATA")
		if appData == "" {
			appData = filepath.Join(home, "AppData", "Roaming")
		}
		storagePath = filepath.Join(appData, "Code", "User", "workspaceStorage")
	default:
		storagePath = filepath.Join(home, ".config", "Code", "User", "workspaceStorage")
	}

	copilotStateDir := watcherStateDir("vscode_copilot_state")
	os.MkdirAll(copilotStateDir, privateDirPerm)

	matches, _ := filepath.Glob(filepath.Join(storagePath, "*", "chatSessions", "*.jsonl"))
	for _, f := range matches {
		sessionID, requests := scanCopilotFile(f)
		if sessionID != "" {
			saveCopilotLoggedCount(copilotStateDir, sessionID, len(requests))
		}
	}

	// 3. Prime Copilot CLI
	copilotCLIStateDir := watcherStateDir("copilot_cli_state")
	os.MkdirAll(copilotCLIStateDir, privateDirPerm)

	copilotCLIStorage := filepath.Join(home, ".copilot", "session-state")
	copilotCLIMatches, _ := filepath.Glob(filepath.Join(copilotCLIStorage, "*", "events.jsonl"))
	for _, f := range copilotCLIMatches {
		sessionID := filepath.Base(filepath.Dir(f))
		if info, err := os.Stat(f); err == nil {
			if time.Since(info.ModTime()) < 2*time.Minute {
				continue
			}
		}
		turns, err := parseCopilotCLITurns(f)
		if err == nil {
			saveCopilotCLILoggedCount(copilotCLIStateDir, sessionID, len(turns))
		}
	}

	// 4. Prime Claude CLI
	primeClaude(home)

	// 5. Prime Codex CLI
	primeCodex(home)

	fmt.Println("✅ All watcher states primed (ignoring existing history).")
}

func scanCopilotFile(filePath string) (string, []map[string]interface{}) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", nil
	}
	defer file.Close()

	var sessionID string
	var requests []map[string]interface{}
	lr := newLineReader(file, 0, 0)

	for line := range lr.Lines(file.Name()) {
		var data map[string]interface{}
		if err := json.Unmarshal(line, &data); err != nil {
			continue
		}
		kind, _ := data["kind"].(float64)
		if kind == 0 {
			if v, ok := data["v"].(map[string]interface{}); ok {
				if sessionID == "" {
					sessionID, _ = v["sessionId"].(string)
				}
				if reqs, ok := v["requests"].([]interface{}); ok {
					for _, r := range reqs {
						if reqMap, ok := r.(map[string]interface{}); ok {
							reqID := reqMap["requestId"]
							found := false
							for _, existing := range requests {
								if existing["requestId"] == reqID {
									found = true
									break
								}
							}
							if !found {
								requests = append(requests, reqMap)
							}
						}
					}
				}
			}
		} else if kind == 2 {
			if v, ok := data["v"].([]interface{}); ok {
				if k, ok := data["k"].([]interface{}); ok && len(k) == 1 && k[0] == "requests" {
					for _, r := range v {
						if reqMap, ok := r.(map[string]interface{}); ok {
							reqID := reqMap["requestId"]
							found := false
							for _, existing := range requests {
								if existing["requestId"] == reqID {
									found = true
									break
								}
							}
							if !found {
								requests = append(requests, reqMap)
							}
						}
					}
				}
			}
		}
	}
	return sessionID, requests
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
		if len(summary) > 150 {
			summary = summary[:150]
		}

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
