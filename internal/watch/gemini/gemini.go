package gemini

import (
	"encoding/json"
	"fmt"
	"math"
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
// Gemini CLI and Antigravity Watcher
//
// Gemini CLI sessions: ~/.gemini/tmp/<project>/chats/session-*.jsonl, records
// typed "user" / "gemini". Antigravity: ~/.gemini/antigravity-cli/brain/
// <uuid>/.system_generated/logs/transcript.jsonl, records with source
// USER_EXPLICIT / MODEL. Neither marks the end of a turn, so a turn is
// finished when the next prompt arrives, or logged once the file has been
// idle for geminiIdleAfter.
// ---------------------------------------------------------------------------

const (
	geminiLegacyStateName = "watch_state"
	geminiIdleAfter       = 15 * time.Second
)

var (
	agyModelChangeRe = regexp.MustCompile("The user changed setting `Model Selection` from .*? to ([A-Za-z0-9 .()]+)\\. No need to comment")
	agyUserRequestRe = regexp.MustCompile(`(?s)<USER_REQUEST>\n*(.*?)\n*</USER_REQUEST>`)
)

// geminiStateKey is the per-session name older versions used for state files
// in watch_state: the file name, or transcript_<uuid>.jsonl for Antigravity.
func geminiStateKey(path string) string {
	if filepath.Base(path) == "transcript.jsonl" {
		return "transcript_" + agyBrainSessionID(path) + ".jsonl"
	}
	return filepath.Base(path)
}

// geminiCarry is the parser state earlier lines establish.
type geminiCarry struct {
	SessionID string `json:"session_id,omitempty"`
	AgyModel  string `json:"agy_model,omitempty"`
	LastModel string `json:"last_model,omitempty"`
}

func parseIso(ts string) time.Time {
	ts = strings.Replace(ts, "Z", "+00:00", 1)
	t, _ := time.Parse(time.RFC3339Nano, ts)
	return t
}

// geminiRecord is one user or model message that carries text or tool calls.
type geminiRecord struct {
	user  bool
	text  string
	model string
	ts    time.Time
	tools []string
	id    string
}

// readGeminiRecord classifies one transcript line. ok is false for lines that
// are not messages or carry nothing (and so neither start nor answer a turn).
func readGeminiRecord(d map[string]interface{}, c *geminiCarry) (geminiRecord, bool) {
	typ, _ := d["type"].(string)
	switch source, _ := d["source"].(string); source {
	case "USER_EXPLICIT":
		typ = "user"
	case "MODEL":
		typ = "gemini"
		if m, _ := d["model"].(string); m == "" {
			d["model"] = c.AgyModel
		}
	}
	if typ != "user" && typ != "gemini" {
		return geminiRecord{}, false
	}
	r := geminiRecord{user: typ == "user"}
	r.model, _ = d["model"].(string)
	r.id, _ = d["id"].(string)
	ts, _ := d["timestamp"].(string)
	if ts == "" {
		ts, _ = d["created_at"].(string)
	}
	r.ts = parseIso(ts)

	for _, key := range []string{"toolCalls", "tool_calls"} {
		calls, _ := d[key].([]interface{})
		for _, call := range calls {
			if cm, ok := call.(map[string]interface{}); ok {
				if name, ok := cm["name"].(string); ok {
					r.tools = append(r.tools, name)
				}
			}
		}
	}
	switch content := d["content"].(type) {
	case string:
		r.text = content
	case []interface{}:
		for _, part := range content {
			if pm, ok := part.(map[string]interface{}); ok {
				if t, ok := pm["text"].(string); ok {
					r.text += t
				}
			}
		}
	}
	// Tool execution output is not the model's answer.
	if !r.user && strings.HasPrefix(strings.TrimSpace(r.text), "Created At:") {
		r.text = ""
	}
	if strings.TrimSpace(r.text) == "" && len(r.tools) == 0 {
		return geminiRecord{}, false
	}
	if r.user {
		// Antigravity wraps the prompt in XML.
		if m := agyUserRequestRe.FindStringSubmatch(r.text); len(m) > 1 {
			r.text = m[1]
		}
	}
	r.text = strings.TrimSpace(r.text)
	return r, true
}

// parseGeminiTurns reads a Gemini or Antigravity transcript from offset from.
func parseGeminiTurns(f *os.File, from int64, carry json.RawMessage, key string) (watch.Parsed, error) {
	var c geminiCarry
	if len(carry) > 0 {
		_ = json.Unmarshal(carry, &c)
	}
	if c.LastModel == "" {
		c.LastModel = "gemini"
	}
	if c.AgyModel == "" {
		c.AgyModel = "agy"
	}
	if _, err := f.Seek(from, 0); err != nil {
		return watch.Parsed{}, err
	}
	lr := linereader.New(f, from, 0)
	snapshot := func() json.RawMessage {
		b, _ := json.Marshal(c)
		return b
	}

	var turns []watch.Turn
	var (
		hasQuestion bool
		q           geminiRecord
		start       int64
		startCarry  json.RawMessage
		answer      strings.Builder
		tools       []string
		aTs         time.Time
		aModel      string
		hasAnswer   bool
	)
	closeTurn := func(superseded bool) {
		if !hasQuestion {
			return
		}
		modelName := aModel
		if modelName == "" {
			modelName = c.LastModel
		}
		if aModel != "" {
			c.LastModel = aModel
		}
		var duration float64
		if !q.ts.IsZero() && !aTs.IsZero() {
			// Stored rounded to two decimals, as before.
			duration = math.Round(aTs.Sub(q.ts).Seconds()*100) / 100
		}
		ans := answer.String()
		summary := strings.TrimSpace(ans)
		for _, l := range strings.Split(summary, "\n") {
			if t := strings.TrimSpace(l); t != "" {
				summary = t
				break
			}
		}
		summary = watch.ClipUTF8(summary, 150)
		id := q.id
		if id == "" {
			id = fmt.Sprintf("@%d", start)
		}
		var ts string
		if !q.ts.IsZero() {
			ts = q.ts.Format(time.RFC3339Nano)
		}
		turns = append(turns, watch.Turn{
			ID:     id,
			Start:  start,
			Done:   superseded,
			Ready:  hasAnswer,
			Skip:   !hasAnswer,
			Legacy: hasAnswer, // the old watcher counted every prompt that got a reply
			Carry:  startCarry,
			Entry: model.LogEntry{
				Timestamp:   ts,
				Category:    "AutoLog",
				Question:    q.text,
				Answer:      summary,
				Model:       modelName,
				TokensIn:    max(1, len(q.text)/4),
				TokensOut:   max(1, len(ans)/4),
				IsEstimated: true, // len/4 estimate unless hook usage is attached
				Duration:    duration,
				SessionID:   c.SessionID,
				SourceID:    "gemini:" + key + ":" + id,
				Status:      "success",
				ToolsUsed:   tools,
				Tags:        []string{"gemini-cli"},
			},
		})
	}

	for {
		line, lineStart, complete, err := lr.Next()
		if err != nil || !complete {
			break // a half-written last line is read again next pass
		}
		var d map[string]interface{}
		if json.Unmarshal(line, &d) != nil {
			continue
		}
		if sid, ok := d["sessionId"].(string); ok {
			c.SessionID = sid
			continue
		}
		r, ok := readGeminiRecord(d, &c)
		if !ok {
			continue
		}
		if r.user {
			closeTurn(true)
			startCarry = snapshot()
			if m := agyModelChangeRe.FindStringSubmatch(r.text); len(m) > 1 {
				c.AgyModel = strings.TrimSpace(m[1])
			}
			hasQuestion, q, start = true, r, lineStart
			answer.Reset()
			tools, aTs, aModel, hasAnswer = nil, time.Time{}, "", false
			continue
		}
		if !hasQuestion {
			if r.model != "" {
				c.LastModel = r.model
			}
			continue
		}
		hasAnswer = true
		if r.text != "" {
			if answer.Len() > 0 {
				answer.WriteString("\n")
			}
			answer.WriteString(r.text)
		}
		tools = append(tools, r.tools...)
		if aTs.IsZero() {
			aTs = r.ts
		}
		if r.model != "" {
			aModel = r.model
		}
	}
	closeTurn(false)
	return watch.Parsed{Turns: turns, End: lr.Offset(), Carry: snapshot()}, lr.Err()
}

// Source returns the watch.Source for gemini session files.
func Source(env watch.Env) watch.Source {
	stateDir := paths.WatcherStateDir(geminiLegacyStateName)
	return watch.Source{
		Tool:      "gemini",
		IdleAfter: geminiIdleAfter,
		Parse: func(f *os.File, from int64, carry json.RawMessage) (watch.Parsed, error) {
			return parseGeminiTurns(f, from, carry, geminiStateKey(f.Name()))
		},
		LegacyCount: func(path string) (int, bool) {
			return watch.ReadLoggedCount(filepath.Join(stateDir, geminiStateKey(path)+".logged"))
		},
		SaveLegacyCount: func(path string, n int) {
			_ = os.WriteFile(filepath.Join(stateDir, geminiStateKey(path)+".logged"), []byte(fmt.Sprintf("%d", n)), paths.PrivateFilePerm)
		},
		Adjust: func(path string, batch []model.LogEntry, prior bool) {
			attachAgyHookUsage(stateDir, path, batch, prior)
			workspace := sessionWorkspace(path)
			for i := range batch {
				batch[i].Workspace = workspace
			}
		},
		OnPrime: func(path string) {
			markAgyHookBaseline(stateDir, geminiStateKey(path), agyBrainSessionID(path))
		},
		Log: logTurn(env),
	}
}

// attachAgyHookUsage replaces len/4 estimates with billed usage from the
// Antigravity statusLine hook capture (no-op when there is none). Only usage
// added since the last logged turn is attributed, all of it to the newest turn
// of the pass, so per-session sums match the hook total.
func attachAgyHookUsage(stateDir, path string, batch []model.LogEntry, prior bool) {
	already := 0
	if prior {
		already = 1
	}
	delta, ok := takeAgyHookDelta(stateDir, geminiStateKey(path), agyBrainSessionID(path), already)
	if !ok {
		return
	}
	for i := range batch {
		e := &batch[i]
		if i == len(batch)-1 {
			e.TokensIn = delta.InputTokens
			e.TokensOut = delta.OutputTokens
			e.CacheTokens = delta.CacheReadTokens
			e.CacheWriteTokens = delta.CacheWriteTokens
			e.Tags = append(e.Tags, "billed:statusline-hook")
		} else {
			// Included in the newest turn of the pass; the hook log cannot
			// split usage per turn.
			e.TokensIn, e.TokensOut, e.CacheTokens, e.CacheWriteTokens = 0, 0, 0, 0
			e.Tags = append(e.Tags, "billed:in-later-turn")
		}
		e.IsEstimated = false
	}
}

// logTurn returns a Log function that writes the entry and reports it with
// its model and duration.
func logTurn(env watch.Env) func(model.LogEntry) {
	return func(entry model.LogEntry) {
		env.Write(entry)
		q := entry.Question
		q = watch.ClipUTF8(q, 60)
		fmt.Printf("✅ [%s] [%.2fs] %s\n", entry.Model, entry.Duration, q)
	}
}

func geminiSessionFiles(home string) []string {
	var all []string
	tmp := filepath.Join(home, ".gemini", "tmp")
	if dirs, err := os.ReadDir(tmp); err == nil {
		for _, d := range dirs {
			if d.IsDir() {
				s, _ := filepath.Glob(filepath.Join(tmp, d.Name(), "chats", "session-*.jsonl"))
				all = append(all, s...)
			}
		}
	}
	brain := filepath.Join(home, ".gemini", "antigravity-cli", "brain")
	if dirs, err := os.ReadDir(brain); err == nil {
		for _, d := range dirs {
			if !d.IsDir() {
				continue
			}
			t := filepath.Join(brain, d.Name(), ".system_generated", "logs", "transcript.jsonl")
			if _, err := os.Stat(t); err == nil {
				all = append(all, t)
			}
		}
	}
	return all
}

// Prime marks all existing Gemini and Antigravity history as handled.
func Prime(env watch.Env, home string, all bool) {
	src := Source(env)
	for _, f := range geminiSessionFiles(home) {
		src.PrimeHistory(f, all)
	}
}

// Watch follows gemini session files until the process ends; it returns at
// once when another watcher holds the lock.
func Watch(env watch.Env) {
	lockPath := filepath.Join(paths.AppDir(), "gemini_watcher.lock")
	fileLock := flock.New(lockPath)
	locked, err := fileLock.TryLock()
	if err != nil || !locked {
		return
	}
	defer fileLock.Unlock()

	fmt.Println("🔍 AgentTrack Gemini Watcher started (Go Native)")
	homeDir, _ := os.UserHomeDir()
	geminiTmp := filepath.Join(homeDir, ".gemini", "tmp")
	geminiBrain := filepath.Join(homeDir, ".gemini", "antigravity-cli", "brain")
	if _, err := os.Stat(geminiTmp); os.IsNotExist(err) {
		if _, err2 := os.Stat(geminiBrain); os.IsNotExist(err2) {
			fmt.Println("❌ ~/.gemini/tmp and ~/.gemini/antigravity-cli not found. Open gemini in any project first.")
			os.Exit(1)
		}
	}

	src := Source(env)
	for {
		for _, s := range geminiSessionFiles(homeDir) {
			src.Process(s)
		}
		time.Sleep(2 * time.Second)
	}
}
