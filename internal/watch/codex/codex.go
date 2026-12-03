package codex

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
// Codex CLI Watcher
//
// Rollouts are append-only JSONL under ~/.codex/sessions/YYYY/MM/DD/
// rollout-*.jsonl. A turn starts at an event_msg user_message and ends at
// task_complete or the next user_message. Usage comes from token_count events,
// whose total_token_usage is cumulative for the whole session.
// ---------------------------------------------------------------------------

const codexLegacyStateName = "codex_cli_state"

// codexUsage mirrors Codex's TokenUsage. input includes cached input.
type codexUsage struct {
	input, cached, output int
}

func (u codexUsage) sub(o codexUsage) codexUsage {
	return codexUsage{u.input - o.input, u.cached - o.cached, u.output - o.output}
}

// codexTotalUsage reads info.total_token_usage from a token_count payload.
// Codex keeps that total cumulative for the whole session
// (total_token_usage += last_token_usage per request), so per-turn usage is
// the difference between the totals at the end and start of the turn.
func codexTotalUsage(payload map[string]interface{}) (codexUsage, bool) {
	info, ok := payload["info"].(map[string]interface{})
	if !ok {
		return codexUsage{}, false
	}
	t, ok := info["total_token_usage"].(map[string]interface{})
	if !ok {
		return codexUsage{}, false
	}
	num := func(k string) int { v, _ := t[k].(float64); return int(v) }
	return codexUsage{input: num("input_tokens"), cached: num("cached_input_tokens"), output: num("output_tokens")}, true
}

// codexCarry is the parser state earlier lines establish: the session's
// running usage total, the model and cwd from the last turn_context, and the
// git branch from session_meta.
type codexCarry struct {
	Input  int    `json:"input"`
	Cached int    `json:"cached"`
	Output int    `json:"output"`
	Model  string `json:"model,omitempty"`
	Cwd    string `json:"cwd,omitempty"`
	Branch string `json:"branch,omitempty"`
}

func codexSessionID(path string) string {
	return strings.TrimSuffix(filepath.Base(path), ".jsonl")
}

func getCodexLoggedCount(stateDir, sessionID string) int {
	n, _ := watch.ReadLoggedCount(filepath.Join(stateDir, sessionID+".logged"))
	return n
}

func saveCodexLoggedCount(stateDir, sessionID string, count int) {
	_ = os.WriteFile(filepath.Join(stateDir, sessionID+".logged"), []byte(fmt.Sprintf("%d", count)), paths.PrivateFilePerm)
}

// Source returns the watch.Source for codex session files.
func Source(env watch.Env) watch.Source {
	legacyDir := paths.WatcherStateDir(codexLegacyStateName)
	return watch.Source{
		Tool:      "codex",
		IdleAfter: 2 * time.Minute,
		Parse: func(f *os.File, from int64, carry json.RawMessage) (watch.Parsed, error) {
			return parseCodexTurns(f, from, carry, codexSessionID(f.Name()), env.EstimateTokens)
		},
		LegacyCount: func(path string) (int, bool) {
			return watch.ReadLoggedCount(filepath.Join(legacyDir, codexSessionID(path)+".logged"))
		},
		SaveLegacyCount: func(path string, n int) {
			saveCodexLoggedCount(legacyDir, codexSessionID(path), n)
		},
		Log: env.LogTurn("Codex CLI"),
	}
}

// parseCodexTurns reads a rollout from offset from, with the parser state
// carry that the lines before from established (nil at offset 0).
func parseCodexTurns(f *os.File, from int64, carry json.RawMessage, sessionID string, est func(string) int) (watch.Parsed, error) {
	var c codexCarry
	if len(carry) > 0 {
		_ = json.Unmarshal(carry, &c)
	}
	if _, err := f.Seek(from, 0); err != nil {
		return watch.Parsed{}, err
	}
	lr := linereader.New(f, from, 0)

	sessionTotal := codexUsage{c.Input, c.Cached, c.Output}
	modelName, cwd, branch := c.Model, c.Cwd, c.Branch
	snapshot := func() json.RawMessage {
		b, _ := json.Marshal(codexCarry{sessionTotal.input, sessionTotal.cached, sessionTotal.output, modelName, cwd, branch})
		return b
	}

	var turns []watch.Turn
	var (
		hasQuestion bool
		question    string
		answer      []string
		turnModel   string
		turnStart   codexUsage
		finished    bool
		start       int64
		startCarry  json.RawMessage
		ts          string
		turnCwd     string
		// sawTokenCount mirrors the inclusion rule older versions used: a
		// turn with no answer still counted once a token_count arrived in it.
		sawTokenCount bool
	)
	closeTurn := func(superseded bool) {
		if !hasQuestion {
			return
		}
		usage := sessionTotal.sub(turnStart)
		if usage.input < 0 || usage.cached < 0 || usage.output < 0 {
			usage = codexUsage{}
		}
		hasUsage := usage != codexUsage{}
		hasContent := len(answer) > 0 || hasUsage || (sawTokenCount && sessionTotal.output > 0)

		summary := strings.Join(answer, "\n")
		summary = watch.ClipUTF8(summary, 100)
		m := turnModel
		if m == "" {
			m = "codex-cli"
		}
		id := fmt.Sprintf("@%d", start)
		entry := model.LogEntry{
			Timestamp: ts,
			Category:  "AutoLog",
			Question:  question,
			Answer:    summary,
			Workspace: turnCwd,
			Model:     m,
			GitBranch: branch,
			SessionID: sessionID,
			SourceID:  "codex:" + sessionID + ":" + id,
			Status:    "success",
			Tags:      []string{"codex-cli"},
		}
		if hasUsage {
			// Billed usage for this turn; cached input is reported separately
			// so TokensIn is the uncached part (as for Claude/Antigravity).
			entry.TokensIn = usage.input - usage.cached
			entry.CacheTokens = usage.cached
			entry.TokensOut = usage.output
		} else {
			entry.TokensIn = est(question)
			entry.IsEstimated = true
		}
		turns = append(turns, watch.Turn{
			ID:     id,
			Start:  start,
			Done:   finished || superseded,
			Ready:  len(answer) > 0,
			Skip:   question == "" || !hasContent,
			Legacy: finished && hasContent,
			Carry:  startCarry,
			Entry:  entry,
		})
	}

	for {
		line, lineStart, complete, err := lr.Next()
		if err != nil || !complete {
			break // a half-written last line is read again next pass
		}
		var event map[string]interface{}
		if json.Unmarshal(line, &event) != nil {
			continue
		}
		payload, _ := event["payload"].(map[string]interface{})
		switch event["type"] {
		case "session_meta":
			if s, _ := payload["cwd"].(string); s != "" {
				cwd = s
			}
			if git, ok := payload["git"].(map[string]interface{}); ok {
				branch, _ = git["branch"].(string)
			}
		case "turn_context":
			if s, _ := payload["cwd"].(string); s != "" {
				cwd = s
				if hasQuestion && !finished {
					turnCwd = s
				}
			}
			// Codex records a turn_context as each turn begins. One that
			// arrives after task_complete belongs to the next turn, not to
			// the turn that just finished.
			if m, ok := payload["model"].(string); ok && m != "" {
				modelName = m
				if hasQuestion && !finished {
					turnModel = m
				}
			}
		case "event_msg":
			switch payload["type"] {
			case "user_message":
				closeTurn(true)
				startCarry = snapshot()
				question, _ = payload["message"].(string)
				answer = nil
				turnModel = modelName
				turnCwd = cwd
				ts, _ = event["timestamp"].(string)
				turnStart = sessionTotal
				sawTokenCount = false
				hasQuestion = true
				finished = false
				start = lineStart
			case "agent_message":
				if msg, _ := payload["message"].(string); msg != "" {
					answer = append(answer, msg)
				}
			case "token_count":
				if total, ok := codexTotalUsage(payload); ok {
					sessionTotal = total
					sawTokenCount = true
				}
			case "task_complete":
				finished = true
			}
		}
	}
	closeTurn(false)
	return watch.Parsed{Turns: turns, End: lr.Offset(), Carry: snapshot()}, lr.Err()
}

func codexSessionFiles(home string) []string {
	matches, _ := filepath.Glob(filepath.Join(home, ".codex", "sessions", "*", "*", "*", "rollout-*.jsonl"))
	return matches
}

// Prime marks existing Codex history as handled. Sessions touched in the
// last two minutes are left to the watcher, which logs them normally.
func Prime(env watch.Env, home string, all bool) {
	src := Source(env)
	for _, f := range codexSessionFiles(home) {
		if info, err := os.Stat(f); err == nil && time.Since(info.ModTime()) < src.IdleAfter {
			continue
		}
		src.PrimeHistory(f, all)
	}
}

// Watch follows codex session files until the process ends; it returns at
// once when another watcher holds the lock.
func Watch(env watch.Env) {
	lockPath := filepath.Join(paths.AppDir(), "codex_cli_watcher.lock")
	fileLock := flock.New(lockPath)
	locked, err := fileLock.TryLock()
	if err != nil || !locked {
		return
	}
	defer fileLock.Unlock()

	fmt.Println("🔍 Starting Codex CLI Watcher...")
	homeDir, _ := os.UserHomeDir()
	src := Source(env)
	for {
		for _, f := range codexSessionFiles(homeDir) {
			src.Process(f)
		}
		time.Sleep(5 * time.Second)
	}
}
