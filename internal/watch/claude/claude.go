package claude

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/linereader"
	"github.com/alfaXphoori/AgentTrack/internal/model"
	"github.com/alfaXphoori/AgentTrack/internal/paths"
	"github.com/alfaXphoori/AgentTrack/internal/watch"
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
	n, _ := watch.ReadLoggedCount(filepath.Join(stateDir, sessionID+".logged"))
	return n
}

func saveClaudeLoggedCount(stateDir, sessionID string, count int) {
	os.WriteFile(filepath.Join(stateDir, sessionID+".logged"), []byte(fmt.Sprintf("%d", count)), paths.PrivateFilePerm)
}

// Source returns the watch.Source for claude session files.
func Source(env watch.Env) watch.Source {
	legacyDir := paths.WatcherStateDir(claudeLegacyStateName)
	return watch.Source{
		Tool:      "claude",
		IdleAfter: 2 * time.Minute,
		Parse: func(f *os.File, from int64, _ json.RawMessage) (watch.Parsed, error) {
			turns, end, err := parseClaudeTurns(f, from, claudeSessionID(f.Name()), env.EstimateTokens)
			return watch.Parsed{Turns: turns, End: end}, err
		},
		LegacyCount: func(path string) (int, bool) {
			return watch.ReadLoggedCount(filepath.Join(legacyDir, claudeSessionID(path)+".logged"))
		},
		SaveLegacyCount: func(path string, n int) {
			saveClaudeLoggedCount(legacyDir, claudeSessionID(path), n)
		},
		Log: env.LogTurn("Claude CLI"),
	}
}

// claudeUsage sums the usage of a turn's API calls. input excludes cached
// input, which the API reports separately as cache reads and writes.
type claudeUsage struct {
	input, output, cacheRead, cacheWrite int
}

func (u claudeUsage) add(m map[string]interface{}) claudeUsage {
	num := func(k string) int { v, _ := m[k].(float64); return int(v) }
	u.input += num("input_tokens")
	u.output += num("output_tokens")
	u.cacheRead += num("cache_read_input_tokens")
	u.cacheWrite += num("cache_creation_input_tokens")
	return u
}

// parseClaudeTurns reads a Claude transcript from offset from. It returns the
// turns that start at or after from, and the offset after the last complete
// line read.
func parseClaudeTurns(f *os.File, from int64, sessionID string, est func(string) int) ([]watch.Turn, int64, error) {
	if _, err := f.Seek(from, 0); err != nil {
		return nil, from, err
	}
	lr := linereader.New(f, from, 0)

	var turns []watch.Turn
	var (
		hasQuestion bool
		question    string
		answer      []string
		modelName   string
		usage       claudeUsage
		calls       map[string]bool // API calls already summed (by message id)
		finished    bool
		durationMs  float64
		start       int64
		id          string
		ts, cwd     string
		branch      string
	)
	// closeTurn records the current turn. superseded means a new prompt
	// started, so the turn can never receive more output.
	closeTurn := func(superseded bool) {
		if !hasQuestion {
			return
		}
		hasContent := len(answer) > 0 || usage.output > 0
		full := strings.Join(answer, "\n")
		summary := watch.ClipUTF8(full, 100)
		if modelName == "" {
			modelName = "claude-cli"
		}
		entry := model.LogEntry{
			Timestamp: ts,
			Category:  "AutoLog",
			Question:  question,
			Answer:    summary,
			Workspace: cwd,
			Model:     modelName,
			Duration:  durationMs / 1000,
			SessionID: sessionID,
			GitBranch: branch,
			SourceID:  "claude:" + sessionID + ":" + id,
			Status:    "success",
			Tags:      []string{"claude-cli"},
		}
		if len(calls) > 0 {
			entry.TokensIn = usage.input
			entry.TokensOut = usage.output
			entry.CacheTokens = usage.cacheRead
			entry.CacheWriteTokens = usage.cacheWrite
		} else {
			entry.TokensIn = est(question)
			entry.TokensOut = est(full)
			entry.IsEstimated = true
		}
		turns = append(turns, watch.Turn{
			ID:     id,
			Start:  start,
			Done:   finished || superseded,
			Ready:  len(answer) > 0,
			Skip:   question == "" || !hasContent,
			Legacy: finished && hasContent,
			Entry:  entry,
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
			modelName = ""
			usage, calls = claudeUsage{}, map[string]bool{}
			finished, durationMs = false, 0
			ts, _ = event["timestamp"].(string)
			cwd, _ = event["cwd"].(string)
			branch, _ = event["gitBranch"].(string)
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
				modelName = m
			}
			// Claude Code writes one record per content block of an API
			// call, each repeating that call's usage: count a call once.
			if u, ok := msg["usage"].(map[string]interface{}); ok && hasQuestion {
				callID, _ := msg["id"].(string)
				if callID == "" || !calls[callID] {
					if callID != "" {
						calls[callID] = true
					} else {
						calls[fmt.Sprintf("@%d", lineStart)] = true
					}
					usage = usage.add(u)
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
				durationMs, _ = event["durationMs"].(float64)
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

// Prime marks existing Claude history as handled. Sessions touched in
// the last two minutes are left to the watcher, which logs them normally.
func Prime(env watch.Env, home string, all bool) {
	src := Source(env)
	for _, f := range claudeSessionFiles(home) {
		if info, err := os.Stat(f); err == nil && time.Since(info.ModTime()) < src.IdleAfter {
			continue
		}
		src.PrimeHistory(f, all)
	}
}

// Watch follows claude session files until the process ends; it returns at
// once when another watcher holds the lock.
func Watch(env watch.Env) {
	lockPath := filepath.Join(paths.AppDir(), "claude_cli_watcher.lock")
	fileLock := flock.New(lockPath)
	locked, err := fileLock.TryLock()
	if err != nil || !locked {
		return
	}
	defer fileLock.Unlock()

	fmt.Println("🔍 Starting Claude CLI Watcher...")
	homeDir, _ := os.UserHomeDir()
	src := Source(env)
	for {
		for _, f := range claudeSessionFiles(homeDir) {
			src.Process(f)
		}
		time.Sleep(5 * time.Second)
	}
}
