package gemini

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/alfaXphoori/AgentTrack/internal/linereader"
)

// Antigravity's session transcript records no token usage. Its real per-request
// billed counts (input / output / cache) are emitted only on the live
// `statusLine` hook. If a statusLine command logs those emissions to a capture
// file (one JSON object per line, as agy feeds the hook), AgentTrack can recover
// the real billed usage for a session instead of relying on a content estimate.
//
// Capture-log path: $ATRACK_AGY_HOOK_LOG, else ~/agy_statusline_capture.jsonl.
// If the file is absent the feature is inert (no behaviour change).

// AntigravityHookUsage is the cumulative billed usage for one session, summed
// over distinct per-call current_usage records (the same summation AgentTrack
// applies to Claude/Codex billed tokens).
type AntigravityHookUsage struct {
	InputTokens      int
	OutputTokens     int
	CacheReadTokens  int
	CacheWriteTokens int
}

// AntigravityHookLogPath returns the statusLine capture-log path.
func AntigravityHookLogPath() string {
	if p := os.Getenv("ATRACK_AGY_HOOK_LOG"); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "agy_statusline_capture.jsonl")
}

var (
	hookMu       sync.Mutex
	hookCache    map[string]AntigravityHookUsage
	hookCacheKey string // path, size and mtime the cache was built from
)

// LookupAntigravityHookUsage returns recovered billed usage for a session id
// (the agy conversation UUID, which equals the brain-session directory name),
// re-parsing the capture log only when it has changed. ok is false when no hook
// data is available for the session.
func LookupAntigravityHookUsage(sessionID string) (AntigravityHookUsage, bool) {
	if sessionID == "" {
		return AntigravityHookUsage{}, false
	}
	path := AntigravityHookLogPath()
	fi, err := os.Stat(path)
	if err != nil {
		return AntigravityHookUsage{}, false
	}
	hookMu.Lock()
	defer hookMu.Unlock()
	key := fmt.Sprintf("%s|%d|%d", path, fi.Size(), fi.ModTime().UnixNano())
	if hookCache == nil || key != hookCacheKey {
		hookCache = parseAntigravityHookLog(path)
		hookCacheKey = key
	}
	u, ok := hookCache[sessionID]
	return u, ok && (u.InputTokens > 0 || u.OutputTokens > 0)
}

func parseAntigravityHookLog(path string) map[string]AntigravityHookUsage {
	out := map[string]AntigravityHookUsage{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()

	type usage struct {
		InputTokens              int `json:"input_tokens"`
		OutputTokens             int `json:"output_tokens"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
		CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	}
	type ctxWin struct {
		CurrentUsage *usage `json:"current_usage"`
	}
	type line struct {
		SessionID     string  `json:"session_id"`
		ContextWindow *ctxWin `json:"context_window"`
	}

	last := map[string][4]int{} // dedup the same call's usage repeated across refreshes
	lr := linereader.New(f, 0, 0)
	for raw := range lr.Lines(f.Name()) {
		var l line
		if json.Unmarshal(raw, &l) != nil {
			continue
		}
		if l.SessionID == "" || l.ContextWindow == nil || l.ContextWindow.CurrentUsage == nil {
			continue
		}
		u := l.ContextWindow.CurrentUsage
		tup := [4]int{u.InputTokens, u.OutputTokens, u.CacheCreationInputTokens, u.CacheReadInputTokens}
		if prev, ok := last[l.SessionID]; ok && prev == tup {
			continue
		}
		last[l.SessionID] = tup
		agg := out[l.SessionID]
		agg.InputTokens += u.InputTokens
		agg.OutputTokens += u.OutputTokens
		agg.CacheReadTokens += u.CacheReadInputTokens
		agg.CacheWriteTokens += u.CacheCreationInputTokens
		out[l.SessionID] = agg
	}
	return out
}

// ---------------------------------------------------------------------------
// Per-turn attribution
//
// The capture log has no timestamps, so usage cannot be matched to individual
// turns. Instead the watcher keeps a per-session baseline of the usage already
// written to the log and attributes only the growth since then to the turns it
// logs next. Summed over a session this equals the hook total exactly, rather
// than the total being stamped onto every turn.
// ---------------------------------------------------------------------------

func agyBaselinePath(stateDir, stateKey string) string {
	return filepath.Join(stateDir, stateKey+".hookbase")
}

// agyBaseline is the stored baseline. Version 0 (before v0.18) kept cache
// reads and writes summed in CacheReadTokens.
type agyBaseline struct {
	AntigravityHookUsage
	Version int `json:"v,omitempty"`
}

const agyBaselineVersion = 2

func loadAgyBaseline(stateDir, stateKey string) (agyBaseline, bool) {
	var b agyBaseline
	data, err := os.ReadFile(agyBaselinePath(stateDir, stateKey))
	if err != nil || json.Unmarshal(data, &b) != nil {
		return agyBaseline{}, false
	}
	return b, true
}

func saveAgyBaseline(stateDir, stateKey string, u AntigravityHookUsage) {
	b := agyBaseline{AntigravityHookUsage: u, Version: agyBaselineVersion}
	if data, err := json.Marshal(b); err == nil {
		_ = os.WriteFile(agyBaselinePath(stateDir, stateKey), data, 0600)
	}
}

// markAgyHookBaseline records a session's current hook total as already
// accounted for. Called when a session's history is primed (skipped), so its
// past usage is not attributed to the next new turn.
func markAgyHookBaseline(stateDir, stateKey, sessionUUID string) {
	if cur, ok := LookupAntigravityHookUsage(sessionUUID); ok {
		saveAgyBaseline(stateDir, stateKey, cur)
	}
}

// takeAgyHookDelta returns the hook usage not yet attributed to any logged
// turn and advances the baseline. ok is false when there is nothing new.
//
// alreadyLogged is the number of turns logged for the session before this
// call. A session that already has logged turns but no baseline predates
// per-turn attribution; its past usage was already written (inflated) by older
// versions, so the current total becomes the baseline and nothing is returned.
func takeAgyHookDelta(stateDir, stateKey, sessionUUID string, alreadyLogged int) (AntigravityHookUsage, bool) {
	cur, ok := LookupAntigravityHookUsage(sessionUUID)
	if !ok {
		return AntigravityHookUsage{}, false
	}
	base, hasBase := loadAgyBaseline(stateDir, stateKey)
	if !hasBase && alreadyLogged > 0 {
		saveAgyBaseline(stateDir, stateKey, cur)
		return AntigravityHookUsage{}, false
	}

	delta := AntigravityHookUsage{
		InputTokens:      cur.InputTokens - base.InputTokens,
		OutputTokens:     cur.OutputTokens - base.OutputTokens,
		CacheReadTokens:  cur.CacheReadTokens - base.CacheReadTokens,
		CacheWriteTokens: cur.CacheWriteTokens - base.CacheWriteTokens,
	}
	if hasBase && base.Version < agyBaselineVersion {
		// An older baseline summed cache reads and writes; compare the sums
		// once, and report them as reads as that version did.
		delta.CacheReadTokens = cur.CacheReadTokens + cur.CacheWriteTokens - base.CacheReadTokens
		delta.CacheWriteTokens = 0
	}
	if delta.InputTokens < 0 || delta.OutputTokens < 0 || delta.CacheReadTokens < 0 || delta.CacheWriteTokens < 0 {
		// The capture log shrank (rotated or truncated): count from zero again.
		delta = cur
	}
	if delta == (AntigravityHookUsage{}) {
		return AntigravityHookUsage{}, false
	}
	saveAgyBaseline(stateDir, stateKey, cur)
	return delta, true
}

// agyBrainSessionID returns the Antigravity conversation UUID for a transcript
// at <brain>/<uuid>/.system_generated/logs/transcript.jsonl. The hook's
// session_id equals that directory name. For other paths it returns a name
// that matches no hook session.
func agyBrainSessionID(transcriptPath string) string {
	return filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(transcriptPath))))
}
