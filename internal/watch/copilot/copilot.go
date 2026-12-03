package copilot

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/linereader"
	"github.com/alfaXphoori/AgentTrack/internal/model"
	"github.com/alfaXphoori/AgentTrack/internal/paths"
	"github.com/alfaXphoori/AgentTrack/internal/watch"
	"github.com/gofrs/flock"
)

// ---------------------------------------------------------------------------
// VS Code Copilot Watcher
//
// VS Code keeps each chat session in workspaceStorage/<ws>/chatSessions/
// <id>.jsonl as a mutation log of one JSON object: the first line holds the
// whole session (kind 0) and later lines change it at a path k (kind 1 set,
// kind 2 push onto an array, kind 3 delete). A line about requests[3] means
// nothing without the lines before it, so the log is always replayed from the
// start, and the positions this watcher hands the engine are request indices
// instead of byte offsets.
// ---------------------------------------------------------------------------

const (
	copilotLegacyStateName = "vscode_copilot_state"
	copilotIdleAfter       = 2 * time.Minute
)

func copilotStoragePath(home string) string {
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "Code", "User", "workspaceStorage")
	case "windows":
		appData := os.Getenv("APPDATA")
		if appData == "" {
			appData = filepath.Join(home, "AppData", "Roaming")
		}
		return filepath.Join(appData, "Code", "User", "workspaceStorage")
	default:
		return filepath.Join(home, ".config", "Code", "User", "workspaceStorage")
	}
}

func copilotSessionFiles(home string) []string {
	matches, _ := filepath.Glob(filepath.Join(copilotStoragePath(home), "*", "chatSessions", "*.jsonl"))
	return matches
}

// replayMutationLog applies one mutation-log line to state and returns the
// new state. Paths that do not exist are ignored.
func replayMutationLog(state interface{}, rec map[string]interface{}) interface{} {
	kind, ok := rec["kind"].(float64)
	if !ok {
		return state
	}
	if kind == 0 {
		return rec["v"]
	}
	k, _ := rec["k"].([]interface{})
	if len(k) == 0 {
		return state
	}
	// Walk to the container that holds the last path element.
	parent := state
	for _, key := range k[:len(k)-1] {
		parent = mutationChild(parent, key)
		if parent == nil {
			return state
		}
	}
	last := k[len(k)-1]
	switch kind {
	case 1: // set
		mutationSet(parent, last, rec["v"])
	case 2: // push, after truncating the array to i when i is given
		items, _ := rec["v"].([]interface{})
		arr, _ := mutationChild(parent, last).([]interface{})
		if i, ok := rec["i"].(float64); ok && int(i) >= 0 && int(i) <= len(arr) {
			arr = arr[:int(i)]
		}
		mutationSet(parent, last, append(arr, items...))
	case 3: // delete
		if m, ok := parent.(map[string]interface{}); ok {
			if s, ok := last.(string); ok {
				delete(m, s)
			}
		}
	}
	return state
}

func mutationChild(node, key interface{}) interface{} {
	switch n := node.(type) {
	case map[string]interface{}:
		if s, ok := key.(string); ok {
			return n[s]
		}
	case []interface{}:
		if f, ok := key.(float64); ok && int(f) >= 0 && int(f) < len(n) {
			return n[int(f)]
		}
	}
	return nil
}

func mutationSet(node, key, v interface{}) {
	switch n := node.(type) {
	case map[string]interface{}:
		if s, ok := key.(string); ok {
			n[s] = v
		}
	case []interface{}:
		if f, ok := key.(float64); ok && int(f) >= 0 && int(f) < len(n) {
			n[int(f)] = v
		}
	}
}

// copilotSession replays a whole chat session file.
func copilotSession(f *os.File) (sessionID string, requests []map[string]interface{}, err error) {
	if _, err := f.Seek(0, 0); err != nil {
		return "", nil, err
	}
	lr := linereader.New(f, 0, 0)
	var state interface{}
	for {
		line, _, complete, err := lr.Next()
		if err != nil || !complete {
			break // a half-written last line is read again next pass
		}
		var rec map[string]interface{}
		if json.Unmarshal(line, &rec) != nil {
			continue
		}
		state = replayMutationLog(state, rec)
	}
	session, _ := state.(map[string]interface{})
	sessionID, _ = session["sessionId"].(string)
	if sessionID == "" {
		sessionID = strings.TrimSuffix(filepath.Base(f.Name()), ".jsonl")
	}
	reqs, _ := session["requests"].([]interface{})
	for _, r := range reqs {
		if m, ok := r.(map[string]interface{}); ok {
			requests = append(requests, m)
		} else {
			requests = append(requests, map[string]interface{}{})
		}
	}
	return sessionID, requests, lr.Err()
}

func extractCopilotResponse(responseList []interface{}) string {
	var texts []string
	for _, item := range responseList {
		dict, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if val, ok := dict["value"].(string); ok {
			texts = append(texts, val)
		} else if val, ok := dict["content"].(string); ok {
			texts = append(texts, val)
		} else if c, ok := dict["content"].(map[string]interface{}); ok {
			if val, ok := c["value"].(string); ok {
				texts = append(texts, val)
			}
		} else if msg, ok := dict["message"].(map[string]interface{}); ok {
			if text, ok := msg["text"].(string); ok && text != "" {
				texts = append(texts, text)
			}
		}
	}
	return strings.Join(texts, "\n")
}

// copilotRequestComplete reports whether VS Code marked the request's
// response as finished: a result (set when the response ends, also on error),
// a cancellation, or a model state other than pending (0).
func copilotRequestComplete(req map[string]interface{}) bool {
	if r, ok := req["result"]; ok && r != nil {
		return true
	}
	if c, _ := req["isCanceled"].(bool); c {
		return true
	}
	if ms, ok := req["modelState"].(map[string]interface{}); ok {
		if v, ok := ms["value"].(float64); ok && v != 0 {
			return true
		}
	}
	return false
}

// parseCopilotTurns replays the session and returns its requests from index
// from on. Every request counted in the pre-v2 watcher's number, so all are
// Legacy. A request is Done once VS Code marked it complete or a later request
// exists; it is Ready (loggable after idle) once it has response text.
func parseCopilotTurns(f *os.File, from int64, est func(string) int) (watch.Parsed, error) {
	sessionID, requests, err := copilotSession(f)
	if err != nil {
		return watch.Parsed{}, err
	}
	workspace := copilotWorkspace(f.Name())
	var turns []watch.Turn
	for i := int(max(from, 0)); i < len(requests); i++ {
		req := requests[i]
		prompt := ""
		if msg, ok := req["message"].(map[string]interface{}); ok {
			prompt, _ = msg["text"].(string)
		}
		modelName := "vscode-copilot"
		if m, ok := req["modelId"].(string); ok && m != "" {
			modelName = m
		}
		answer := ""
		if resp, ok := req["response"].([]interface{}); ok {
			answer = extractCopilotResponse(resp)
		}
		id, _ := req["requestId"].(string)
		if id == "" {
			id = fmt.Sprintf("#%d", i)
		}
		summary := watch.ClipUTF8(answer, 100)
		var ts string
		if ms, ok := req["timestamp"].(float64); ok && ms > 0 {
			ts = time.UnixMilli(int64(ms)).UTC().Format(time.RFC3339Nano)
		}
		turns = append(turns, watch.Turn{
			ID:     id,
			Start:  int64(i),
			Done:   copilotRequestComplete(req) || i < len(requests)-1,
			Ready:  answer != "",
			Skip:   prompt == "",
			Legacy: true,
			Entry: model.LogEntry{
				Timestamp:   ts,
				Category:    "AutoLog",
				Question:    prompt,
				Answer:      summary,
				Workspace:   workspace,
				Model:       modelName,
				TokensIn:    est(prompt),
				TokensOut:   est(summary),
				IsEstimated: true,
				SessionID:   sessionID,
				SourceID:    "vscode-copilot:" + sessionID + ":" + id,
				Status:      "success",
				Tags:        []string{"vscode-copilot", "auto"},
			},
		})
	}
	return watch.Parsed{Turns: turns, End: int64(len(requests))}, nil
}

// copilotWorkspace returns the folder a chat session belongs to, from the
// workspace.json VS Code keeps next to chatSessions ("folder" is a file URI;
// multi-root workspaces name a .code-workspace file instead).
func copilotWorkspace(sessionPath string) string {
	data, err := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(sessionPath)), "workspace.json"))
	if err != nil {
		return ""
	}
	var ws struct {
		Folder    string `json:"folder"`
		Workspace string `json:"workspace"`
	}
	if json.Unmarshal(data, &ws) != nil {
		return ""
	}
	uri := ws.Folder
	if uri == "" {
		uri = ws.Workspace
	}
	return fileURIPath(uri)
}

// fileURIPath converts a file:// URI to a local path ("" for other schemes).
func fileURIPath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return ""
	}
	p := u.Path
	// file:///c:/Users/x -> c:/Users/x on Windows.
	if len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return filepath.FromSlash(p)
}

// copilotSessionIDOf reads only the session ID, for the legacy state name.
func copilotSessionIDOf(path string) string {
	if f, err := os.Open(path); err == nil {
		defer f.Close()
		lr := linereader.New(f, 0, 0)
		if line, _, complete, err := lr.Next(); err == nil && complete {
			var rec struct {
				Kind float64 `json:"kind"`
				V    struct {
					SessionID string `json:"sessionId"`
				} `json:"v"`
			}
			if json.Unmarshal(line, &rec) == nil && rec.Kind == 0 && rec.V.SessionID != "" {
				return rec.V.SessionID
			}
		}
	}
	return strings.TrimSuffix(filepath.Base(path), ".jsonl")
}

// Source returns the watch.Source for copilot session files.
func Source(env watch.Env) watch.Source {
	legacyDir := paths.WatcherStateDir(copilotLegacyStateName)
	return watch.Source{
		Tool:      "vscode-copilot",
		IdleAfter: copilotIdleAfter,
		Parse: func(f *os.File, from int64, _ json.RawMessage) (watch.Parsed, error) {
			return parseCopilotTurns(f, from, env.EstimateTokens)
		},
		LegacyCount: func(path string) (int, bool) {
			return watch.ReadLoggedCount(filepath.Join(legacyDir, copilotSessionIDOf(path)+".logged"))
		},
		SaveLegacyCount: func(path string, n int) {
			watch.SaveLoggedCount(legacyDir, copilotSessionIDOf(path), n)
		},
		Log: env.LogTurn("VS Code Copilot"),
	}
}

// Prime marks existing VS Code chat history as handled.
func Prime(env watch.Env, home string, all bool) {
	src := Source(env)
	for _, f := range copilotSessionFiles(home) {
		src.PrimeHistory(f, all)
	}
}

// Watch follows copilot session files until the process ends; it returns at
// once when another watcher holds the lock.
func Watch(env watch.Env) {
	lockPath := filepath.Join(paths.AppDir(), "copilot_watcher.lock")
	fileLock := flock.New(lockPath)
	locked, err := fileLock.TryLock()
	if err != nil || !locked {
		return
	}
	defer fileLock.Unlock()

	fmt.Println("🔍 Starting VS Code Copilot Watcher (Go Native)...")
	homeDir, _ := os.UserHomeDir()
	src := Source(env)
	for {
		for _, f := range copilotSessionFiles(homeDir) {
			src.Process(f)
		}
		time.Sleep(5 * time.Second)
	}
}
