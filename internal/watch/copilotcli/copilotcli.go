package copilotcli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/linereader"
	"github.com/alfaXphoori/AgentTrack/internal/model"
	"github.com/alfaXphoori/AgentTrack/internal/paths"
	"github.com/alfaXphoori/AgentTrack/internal/watch"
	"github.com/gofrs/flock"
)

// ---------------------------------------------------------------------------
// Copilot CLI (GitHub Copilot terminal) Watcher
//
// Sessions are append-only JSONL at ~/.copilot/session-state/<id>/events.jsonl.
// A turn starts at a user.message and ends at session.task_complete,
// session.shutdown or the next user.message. assistant.turn_start/turn_end
// bracket single model calls inside a turn, not the user's turn.
// ---------------------------------------------------------------------------

const (
	copilotCLILegacyStateName = "copilot_cli_state"
	copilotCLIIdleAfter       = 2 * time.Minute
)

var copilotCLICleanRe = regexp.MustCompile(`(?s)<current_datetime>.*?</current_datetime>\s*|<system_reminder>.*?</system_reminder>\s*`)

// spinnerDefiniteRe matches lines with unambiguous spinner characters
var spinnerDefiniteRe = regexp.MustCompile(`(?m)^[ \t]*[◎○◉].*\n?`)

// spinnerCancelRe matches 'esc cancel' lines
var spinnerCancelRe = regexp.MustCompile(`(?m)^[ \t]*●.*esc cancel.*\n?`)

// spinnerBulletRe removes '●' lines that are just progress words like "Working" or "Work" or backspaces
var spinnerBulletRe = regexp.MustCompile(`(?m)^[ \t]*●[ \t\x08]*(Working|Worki|Work|Wor|Wo|W|ng|g|ad|al|au|a)?[ \t\x08]*\n?`)

// copilotStartupRe matches the Copilot CLI ASCII art startup block through "Check for mistakes."
var copilotStartupRe = regexp.MustCompile(`(?s)[\\╭╮╰╯│█▘▝▔]{2,}.*?Check for mistakes\.\s*`)

var multiBlankRe = regexp.MustCompile(`\n{3,}`)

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
	content = multiBlankRe.ReplaceAllString(content, "\n\n")

	return strings.TrimSpace(content)
}

func copilotCLISessionID(path string) string { return filepath.Base(filepath.Dir(path)) }

// copilotCLICarry is the parser state earlier lines establish: the
// working directory and git branch from session.start.
type copilotCLICarry struct {
	Cwd    string `json:"cwd,omitempty"`
	Branch string `json:"branch,omitempty"`
}

// parseCopilotCLITurns reads events.jsonl from offset from, with the state
// carry that the lines before it established. The answer is the last
// non-empty assistant message of the turn; the pre-v2 watcher counted a turn
// when it had a question and such an answer, finished or not.
func parseCopilotCLITurns(f *os.File, from int64, carry json.RawMessage, sessionID string, est func(string) int) (watch.Parsed, error) {
	var c copilotCLICarry
	if len(carry) > 0 {
		_ = json.Unmarshal(carry, &c)
	}
	snapshot := func() json.RawMessage {
		b, _ := json.Marshal(c)
		return b
	}
	if _, err := f.Seek(from, 0); err != nil {
		return watch.Parsed{}, err
	}
	lr := linereader.New(f, from, 0)

	var turns []watch.Turn
	var (
		inTurn       bool
		id           string
		question     string
		answer       string
		turnModel    string
		outputTokens int
		finished     bool
		start        int64
		startCarry   json.RawMessage
		ts           string
	)
	closeTurn := func(superseded bool) {
		if !inTurn {
			return
		}
		m := turnModel
		if m == "" {
			m = "copilot-cli"
		}
		summary := answer
		summary = watch.ClipUTF8(summary, 100)
		entry := model.LogEntry{
			Timestamp: ts,
			Category:  "AutoLog",
			Question:  question,
			Answer:    summary,
			Workspace: c.Cwd,
			GitBranch: c.Branch,
			Model:     m,
			SessionID: sessionID,
			SourceID:  "copilot-cli:" + sessionID + ":" + id,
			Status:    "success",
			Tags:      []string{"copilot-cli", "auto"},
		}
		if outputTokens > 0 {
			entry.TokensOut = outputTokens
		} else {
			entry.TokensIn = est(question)
			entry.TokensOut = est(summary)
			entry.IsEstimated = true
		}
		counted := question != "" && answer != ""
		turns = append(turns, watch.Turn{
			ID:     id,
			Start:  start,
			Done:   finished || superseded,
			Ready:  answer != "",
			Skip:   !counted,
			Legacy: counted,
			Carry:  startCarry,
			Entry:  entry,
		})
	}

	for {
		line, lineStart, complete, err := lr.Next()
		if err != nil || !complete {
			break // a half-written last line is read again next pass
		}
		var event struct {
			ID        string                 `json:"id"`
			Type      string                 `json:"type"`
			Timestamp string                 `json:"timestamp"`
			Data      map[string]interface{} `json:"data"`
		}
		if json.Unmarshal(line, &event) != nil || event.Data == nil {
			continue
		}
		data := event.Data
		switch event.Type {
		case "session.start":
			if ctx, ok := data["context"].(map[string]interface{}); ok {
				c.Cwd, _ = ctx["cwd"].(string)
				c.Branch, _ = ctx["branch"].(string)
			}
		case "user.message":
			closeTurn(true)
			startCarry = snapshot()
			ts = event.Timestamp
			raw, _ := data["content"].(string)
			question = cleanCopilotCLIUserMessage(raw)
			id, _ = data["messageId"].(string)
			if id == "" {
				id = event.ID
			}
			if id == "" {
				id = fmt.Sprintf("@%d", lineStart)
			}
			answer, turnModel, outputTokens = "", "", 0
			finished = false
			inTurn = true
			start = lineStart
		case "assistant.message":
			if !inTurn {
				continue
			}
			content, _ := data["content"].(string)
			if content = cleanCopilotCLIAssistantMessage(content); content == "" {
				continue
			}
			answer = content
			if m, _ := data["model"].(string); m != "" {
				turnModel = m
			}
			if ot, ok := data["outputTokens"].(float64); ok && ot > 0 {
				outputTokens = int(ot)
			}
		case "session.task_complete", "session.shutdown":
			finished = true
		}
	}
	closeTurn(false)
	return watch.Parsed{Turns: turns, End: lr.Offset(), Carry: snapshot()}, lr.Err()
}

// Source returns the watch.Source for copilotcli session files.
func Source(env watch.Env) watch.Source {
	legacyDir := paths.WatcherStateDir(copilotCLILegacyStateName)
	return watch.Source{
		Tool:      "copilot-cli",
		IdleAfter: copilotCLIIdleAfter,
		Parse: func(f *os.File, from int64, carry json.RawMessage) (watch.Parsed, error) {
			return parseCopilotCLITurns(f, from, carry, copilotCLISessionID(f.Name()), env.EstimateTokens)
		},
		LegacyCount: func(path string) (int, bool) {
			return watch.ReadLoggedCount(filepath.Join(legacyDir, copilotCLISessionID(path)+".logged"))
		},
		SaveLegacyCount: func(path string, n int) {
			watch.SaveLoggedCount(legacyDir, copilotCLISessionID(path), n)
		},
		Log: env.LogTurn("Copilot CLI"),
	}
}

func copilotCLISessionFiles(home string) []string {
	matches, _ := filepath.Glob(filepath.Join(home, ".copilot", "session-state", "*", "events.jsonl"))
	return matches
}

// Prime marks existing Copilot CLI history as handled. Sessions
// touched in the last two minutes are left to the watcher.
func Prime(env watch.Env, home string, all bool) {
	src := Source(env)
	for _, f := range copilotCLISessionFiles(home) {
		if info, err := os.Stat(f); err == nil && time.Since(info.ModTime()) < src.IdleAfter {
			continue
		}
		src.PrimeHistory(f, all)
	}
}

// Watch follows copilotcli session files until the process ends; it returns at
// once when another watcher holds the lock.
func Watch(env watch.Env) {
	lockPath := filepath.Join(paths.AppDir(), "copilot_cli_watcher.lock")
	fileLock := flock.New(lockPath)
	locked, err := fileLock.TryLock()
	if err != nil || !locked {
		return
	}
	defer fileLock.Unlock()

	fmt.Println("🔍 Starting Copilot CLI Watcher...")
	homeDir, _ := os.UserHomeDir()
	src := Source(env)
	for {
		for _, f := range copilotCLISessionFiles(homeDir) {
			src.Process(f)
		}
		time.Sleep(5 * time.Second)
	}
}
