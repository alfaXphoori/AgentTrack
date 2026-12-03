package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"

	"github.com/alfaXphoori/AgentTrack/internal/paths"
	"github.com/alfaXphoori/AgentTrack/internal/pricing"
)

// ---------------------------------------------------------------------------
// Watcher state v2
//
// Older watchers stored one number per session: how many turns had been
// logged. Re-parsing the whole file and comparing counts breaks when the
// parser's idea of a "turn" changes between passes (for example, once a file
// has been idle for two minutes), which logged turns twice or never.
//
// v2 keeps, per watched file:
//   - a byte offset that only moves past turns that are finished, so the next
//     pass re-reads at most the turn still in progress;
//   - the IDs of turns at or after that offset that were already logged, so a
//     turn logged early (idle) is not logged again when it finishes;
//   - a fingerprint of the file's head, to notice a file rewritten in place.
//
// State lives at <appDir>/state/v2/<tool>/<sha256(path)[:32]>.json.
// ---------------------------------------------------------------------------

const (
	watchStateVersion = 2
	watchHeadLen      = 4096
	maxEmittedIDs     = 512
)

type watchState struct {
	Version int    `json:"version"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mtime_ns"`
	// Offset is where the next pass starts reading: the start of the first
	// unfinished turn, or the end of the last complete line.
	Offset  int64  `json:"offset"`
	HeadLen int    `json:"head_len"`
	HeadSHA string `json:"head_sha256"`
	// Idle records whether the file counted as idle at the last pass; with
	// size and mtime unchanged, a pass would produce nothing new.
	Idle bool `json:"idle"`
	// LegacyTurns counts turns the pre-v2 watcher would have counted, and is
	// mirrored into its <session>.logged file so a downgrade does not re-log.
	LegacyTurns int `json:"legacy_turns"`
	// Emitted holds IDs of already-handled turns at or after Offset.
	Emitted []string `json:"emitted,omitempty"`
	// Carry is parser state at Offset that earlier lines established (for
	// example a running usage total), handed back to Parse on the next pass.
	Carry json.RawMessage `json:"carry,omitempty"`
}

func watchStatePath(tool, path string) string {
	sum := sha256.Sum256([]byte(path))
	return filepath.Join(paths.AppDir(), "state", "v2", tool, hex.EncodeToString(sum[:])[:32]+".json")
}

func loadWatchState(tool, path string) (*watchState, bool) {
	data, err := os.ReadFile(watchStatePath(tool, path))
	if err != nil {
		return nil, false
	}
	var st watchState
	if json.Unmarshal(data, &st) != nil || st.Version != watchStateVersion || st.Path != path {
		return nil, false
	}
	return &st, true
}

// save writes the state atomically (temp file + rename), private to the user.
func (st *watchState) save(tool string) error {
	p := watchStatePath(tool, st.Path)
	if err := os.MkdirAll(filepath.Dir(p), paths.PrivateDirPerm); err != nil {
		return err
	}
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".state-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(paths.PrivateFilePerm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

func (st *watchState) hasEmitted(id string) bool {
	for _, e := range st.Emitted {
		if e == id {
			return true
		}
	}
	return false
}

// fileHead hashes the first n bytes of f (fewer if the file is shorter).
func fileHead(f *os.File, n int) (int, string) {
	buf := make([]byte, n)
	got, _ := io.ReadFull(io.NewSectionReader(f, 0, int64(n)), buf)
	sum := sha256.Sum256(buf[:got])
	return got, hex.EncodeToString(sum[:])
}

// ---------------------------------------------------------------------------
// Append-only sources
// ---------------------------------------------------------------------------

// sourceTurn is one exchange found by a parser.
type sourceTurn struct {
	ID    string // stable within the file (record UUID, or "@<offset>")
	Start int64  // offset of the turn's first line
	// Done: the turn's end was seen, so the resume offset may move past it.
	Done bool
	// Ready: it has content and may be logged before it is Done once the file
	// has been idle (logged once, never amended).
	Ready bool
	// Skip: handled like any other turn but never written to the log.
	Skip bool
	// Legacy: the pre-v2 watcher counted this turn in its .logged number.
	Legacy bool
	// Carry is the parser state just before Start, needed to resume there.
	Carry json.RawMessage
	Entry LogEntry
}

// parsed is what a parser found from some offset on.
type parsed struct {
	Turns []sourceTurn
	End   int64           // offset after the last complete line read
	Carry json.RawMessage // parser state at End
}

func (t sourceTurn) emittable(idle bool) bool { return t.Done || (idle && t.Ready) }

// appendSource drives a watcher for append-only session files (JSONL
// transcripts). Parse must be pure: read f from offset `from`, starting from
// parser state carry (nil at offset 0), and return the turns that start there
// or later.
type appendSource struct {
	Tool      string // state namespace, e.g. "claude"
	IdleAfter time.Duration
	Parse     func(f *os.File, from int64, carry json.RawMessage) (parsed, error)

	// Legacy .logged count for path, for one-time migration and so a
	// downgrade keeps working. Either may be nil.
	LegacyCount     func(path string) (int, bool)
	SaveLegacyCount func(path string, n int)

	// Log writes one turn. Defaults to addLog.
	Log func(LogEntry)

	// Adjust, if set, may rewrite the entries of one pass before they are
	// logged (e.g. attach usage known only per pass). prior is true when the
	// session had been seen before this pass.
	Adjust func(path string, batch []LogEntry, prior bool)
	// OnPrime, if set, runs after path's history was marked as handled.
	OnPrime func(path string)
	// PrimeFirstSight marks a file seen for the first time (no v2 or legacy
	// state) as handled even when it changed after the watcher started. For
	// files that collect history across many sessions, such as one per
	// project, where logging all of it would flood the log.
	PrimeFirstSight bool
}

// process logs the new turns of one session file and updates its state.
func (src appendSource) process(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return
	}
	idle := time.Since(info.ModTime()) > src.IdleAfter

	st, ok := loadWatchState(src.Tool, path)
	switch {
	case ok && st.Size == info.Size() && st.ModTime == info.ModTime().UnixNano() && st.Idle == idle:
		return // nothing changed since the last pass
	case ok && src.rewritten(st, f, info):
		// Rewritten or truncated in place: what was logged cannot be matched
		// to what is there now. Prefer missing a turn to logging one twice.
		src.prime(path)
		return
	case ok:
		// Normal incremental pass below.
	default:
		if n, legacy := src.legacy(path); legacy {
			st = src.migrate(f, path, n)
			ok = n > 0
		} else if src.PrimeFirstSight || info.ModTime().Before(watcherStartTime) {
			src.prime(path) // history from before the watcher started
			return
		} else {
			st = &watchState{Version: watchStateVersion, Path: path}
		}
	}
	src.advance(f, info, st, idle, false, ok)
}

// prime marks everything currently in path as handled without logging it.
func (src appendSource) prime(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return
	}
	st := &watchState{Version: watchStateVersion, Path: path}
	src.advance(f, info, st, true, true, false)
	if src.OnPrime != nil {
		src.OnPrime(path)
	}
}

// primeHistory primes path unless all is false and the watcher already has
// state for it (v2 or pre-v2). Such a file needs no priming: its turns are
// tracked by ID, so the watcher logs only those it has not logged, and a turn
// that was still open finishes and is logged as usual instead of being lost.
func (src appendSource) primeHistory(path string, all bool) {
	if !all && src.known(path) {
		return
	}
	src.prime(path)
}

// known reports whether the watcher has state for path.
func (src appendSource) known(path string) bool {
	if _, ok := loadWatchState(src.Tool, path); ok {
		return true
	}
	_, ok := src.legacy(path)
	return ok
}

// migrate builds v2 state for a session the pre-v2 watcher had counted n
// turns of: every turn up to and including the n-th counted one is marked as
// handled. If the file has fewer than n such turns, all turns are marked.
func (src appendSource) migrate(f *os.File, path string, n int) *watchState {
	st := &watchState{Version: watchStateVersion, Path: path}
	if n <= 0 {
		return st
	}
	res, err := src.Parse(f, 0, nil)
	if err != nil {
		return st
	}
	seen := 0
	for _, t := range res.Turns {
		if seen >= n {
			break
		}
		st.Emitted = append(st.Emitted, t.ID)
		if t.Legacy {
			seen++
		}
	}
	return st
}

// advance parses from st.Offset, logs turns not yet handled (unless markOnly),
// moves the offset past finished turns and saves the state.
func (src appendSource) advance(f *os.File, info os.FileInfo, st *watchState, idle, markOnly, prior bool) {
	res, err := src.Parse(f, st.Offset, st.Carry)
	if err != nil {
		return
	}
	turns := res.Turns
	logf := src.Log
	if logf == nil {
		logf = addLog
	}

	var batch []LogEntry
	for _, t := range turns {
		if !(markOnly || t.emittable(idle)) || st.hasEmitted(t.ID) {
			continue
		}
		st.Emitted = append(st.Emitted, t.ID)
		if !markOnly && !t.Skip {
			batch = append(batch, t.Entry)
		}
	}
	if len(batch) > 0 && src.Adjust != nil {
		src.Adjust(st.Path, batch, prior)
	}
	for _, e := range batch {
		logf(e)
	}

	// The offset may pass every leading finished turn; the first unfinished
	// one is re-read next time.
	next, carry, k := res.End, res.Carry, len(turns)
	for i, t := range turns {
		if !t.Done {
			next, carry, k = t.Start, t.Carry, i
			break
		}
	}
	for _, t := range turns[:k] {
		if t.Legacy {
			st.LegacyTurns++
		}
	}
	// Only IDs of turns that will be read again need remembering.
	var keep []string
	pendingLegacy := 0 // handled turns the old watcher counted, not yet passed
	for _, t := range turns[k:] {
		if st.hasEmitted(t.ID) {
			keep = append(keep, t.ID)
			if t.Legacy {
				pendingLegacy++
			}
		}
	}
	if len(keep) > maxEmittedIDs {
		keep = keep[len(keep)-maxEmittedIDs:]
	}
	st.Emitted = keep

	st.Offset = next
	st.Carry = carry
	st.Size = info.Size()
	st.ModTime = info.ModTime().UnixNano()
	st.Idle = idle
	st.HeadLen, st.HeadSHA = fileHead(f, watchHeadLen)
	if err := st.save(src.Tool); err != nil {
		fmt.Fprintf(os.Stderr, "atrack: saving %s watcher state: %v\n", src.Tool, err)
		return
	}
	if src.SaveLegacyCount != nil {
		src.SaveLegacyCount(st.Path, st.LegacyTurns+pendingLegacy)
	}
}

// rewritten reports whether the file no longer extends what was last seen.
func (src appendSource) rewritten(st *watchState, f *os.File, info os.FileInfo) bool {
	if info.Size() < st.Offset || info.Size() < int64(st.HeadLen) {
		return true
	}
	if st.HeadLen == 0 {
		return false // nothing was seen yet
	}
	got, sum := fileHead(f, st.HeadLen)
	return got != st.HeadLen || sum != st.HeadSHA
}

func (src appendSource) legacy(path string) (int, bool) {
	if src.LegacyCount == nil {
		return 0, false
	}
	return src.LegacyCount(path)
}

// clipUTF8 shortens s to at most n bytes without splitting a UTF-8 character.
func clipUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// addWatcherLog prices and writes one entry a watcher read from a transcript.
func addWatcherLog(entry LogEntry) {
	entry.FromWatcher = true
	// A long-running watcher prices each entry with the prices saved now.
	if cost, ok := pricing.LogCost(readConfig(), entry); ok {
		entry.Cost = cost
	}
	addLog(entry)
}

// logAutoTurn returns a Log function that writes the entry and reports it.
func logAutoTurn(label string) func(LogEntry) {
	return func(entry LogEntry) {
		addWatcherLog(entry)
		fmt.Printf("✅ Logged %s: %.50s...\n", label, entry.Question)
	}
}
