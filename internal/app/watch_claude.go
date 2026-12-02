package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

// ---------------------------------------------------------------------------
// Claude CLI Watcher
//
// Session transcripts are append-only JSONL under ~/.claude/projects/<dir>/
// <session>.jsonl. A turn starts at a user record whose content is a plain
// string (tool results and slash-command plumbing are not prompts) and ends
// with a system "turn_duration" record or the next prompt.
// ---------------------------------------------------------------------------

const claudeLegacyStateName = "claude_cli_state"

func claudeSessionID(path string) string {
	return strings.TrimSuffix(filepath.Base(path), ".jsonl")
}

func getClaudeLoggedCount(stateDir, sessionID string) int {
	n, _ := readLoggedCount(filepath.Join(stateDir, sessionID+".logged"))
	return n
}

func saveClaudeLoggedCount(stateDir, sessionID string, count int) {
	os.WriteFile(filepath.Join(stateDir, sessionID+".logged"), []byte(fmt.Sprintf("%d", count)), privateFilePerm)
}

// readLoggedCount reads a pre-v2 "<session>.logged" turn count.
func readLoggedCount(path string) (int, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	var n int
	if _, err := fmt.Sscanf(string(data), "%d", &n); err != nil {
		return 0, false
	}
	return n, true
}

func claudeSource() appendSource {
	legacyDir := watcherStateDir(claudeLegacyStateName)
	return appendSource{
		Tool:      "claude",
		IdleAfter: 2 * time.Minute,
		Parse: func(f *os.File, from int64, _ json.RawMessage) (parsed, error) {
			turns, end, err := parseClaudeTurns(f, from, claudeSessionID(f.Name()))
			return parsed{Turns: turns, End: end}, err
		},
		LegacyCount: func(path string) (int, bool) {
			return readLoggedCount(filepath.Join(legacyDir, claudeSessionID(path)+".logged"))
		},
		SaveLegacyCount: func(path string, n int) {
			saveClaudeLoggedCount(legacyDir, claudeSessionID(path), n)
		},
		Log: logClaudeTurn,
	}
}

func logClaudeTurn(entry LogEntry) {
	loadConfig()
	if cost, ok := calculateLogCost(entry); ok {
		entry.Cost = cost
	}
	addLog(entry)
	fmt.Printf("✅ Logged Claude CLI: %.50s...\n", entry.Question)
}

// parseClaudeTurns reads a Claude transcript from offset from. It returns the
// turns that start at or after from, and the offset after the last complete
// line read.
func parseClaudeTurns(f *os.File, from int64, sessionID string) ([]sourceTurn, int64, error) {
	if _, err := f.Seek(from, 0); err != nil {
		return nil, from, err
	}
	lr := newLineReader(f, from, 0)

	var turns []sourceTurn
	var (
		hasQuestion bool
		question    string
		answer      []string
		model       string
		outTokens   int
		finished    bool
		start       int64
		id          string
	)
	// closeTurn records the current turn. superseded means a new prompt
	// started, so the turn can never receive more output.
	closeTurn := func(superseded bool) {
		if !hasQuestion {
			return
		}
		hasContent := len(answer) > 0 || outTokens > 0
		summary := strings.Join(answer, "\n")
		if len(summary) > 100 {
			summary = summary[:100]
		}
		if model == "" {
			model = "claude-cli"
		}
		turns = append(turns, sourceTurn{
			ID:     id,
			Start:  start,
			Done:   finished || superseded,
			Ready:  len(answer) > 0,
			Skip:   question == "" || !hasContent,
			Legacy: finished && hasContent,
			Entry: LogEntry{
				Category:  "AutoLog",
				Question:  question,
				Answer:    summary,
				Model:     model,
				TokensIn:  estimateTokens(question),
				TokensOut: outTokens,
				SessionID: sessionID,
				SourceID:  "claude:" + sessionID + ":" + id,
				Status:    "success",
				Tags:      []string{"claude-cli"},
			},
		})
	}

	for {
		line, lineStart, complete, err := lr.Next()
		if err != nil || !complete {
			// A line without its newline is still being written; it is read
			// again next pass from the returned offset.
			break
		}
		var event map[string]interface{}
		if json.Unmarshal(line, &event) != nil {
			continue
		}
		switch event["type"] {
		case "user":
			msg, _ := event["message"].(map[string]interface{})
			content, ok := msg["content"].(string)
			if !ok || isSystemClaudePrompt(content) {
				continue
			}
			closeTurn(true)
			hasQuestion = true
			question = content
			answer = nil
			model = ""
			outTokens = 0
			finished = false
			start = lineStart
			id, _ = event["uuid"].(string)
			if id == "" {
				id = fmt.Sprintf("@%d", lineStart)
			}
		case "assistant":
			msg, _ := event["message"].(map[string]interface{})
			if msg == nil {
				continue
			}
			if m, ok := msg["model"].(string); ok && m != "" {
				model = m
			}
			if usage, ok := msg["usage"].(map[string]interface{}); ok {
				if ot, ok := usage["output_tokens"].(float64); ok {
					outTokens = int(ot)
				}
			}
			blocks, _ := msg["content"].([]interface{})
			for _, b := range blocks {
				bm, _ := b.(map[string]interface{})
				if bm["type"] == "text" {
					if text, _ := bm["text"].(string); text != "" {
						answer = append(answer, text)
					}
				}
			}
		case "system":
			if event["subtype"] == "turn_duration" {
				finished = true
			}
		}
	}
	closeTurn(false)
	return turns, lr.Offset(), lr.Err()
}

func isSystemClaudePrompt(content string) bool {
	content = strings.TrimSpace(content)
	return strings.HasPrefix(content, "<local-command-") ||
		strings.HasPrefix(content, "<task-") ||
		strings.HasPrefix(content, "<bash-") ||
		strings.HasPrefix(content, "<command-")
}

func claudeSessionFiles(home string) []string {
	matches, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", "*.jsonl"))
	return matches
}

// primeClaude marks existing Claude history as handled. Sessions touched in
// the last two minutes are left to the watcher, which logs them normally.
func primeClaude(home string) {
	src := claudeSource()
	for _, f := range claudeSessionFiles(home) {
		if info, err := os.Stat(f); err == nil && time.Since(info.ModTime()) < src.IdleAfter {
			continue
		}
		src.prime(f)
	}
}

func watchClaude() {
	lockPath := filepath.Join(getAppDir(), "claude_cli_watcher.lock")
	fileLock := flock.New(lockPath)
	locked, err := fileLock.TryLock()
	if err != nil || !locked {
		return
	}
	defer fileLock.Unlock()

	fmt.Println("🔍 Starting Claude CLI Watcher...")
	homeDir, _ := os.UserHomeDir()
	src := claudeSource()
	for {
		for _, f := range claudeSessionFiles(homeDir) {
			src.process(f)
		}
		time.Sleep(5 * time.Second)
	}
}
