package aider

import (
	"crypto/sha256"
	"encoding/hex"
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
// Aider Watcher
//
// Aider appends every session of a project to <project>/.aider.chat.history.md
// (aider/io.py):
//   - "# aider chat started at <time>" opens a session;
//   - user input is written as "#### <line>  " per input line ("<blank>" if
//     empty): every line ends in a Markdown hard break (two spaces);
//   - the model's reply is plain text, written when the reply is complete;
//   - tool output, warnings and confirmations are "> " blockquotes, including
//     the startup "> Main model: <name> ..." announcement.
//
// A turn runs from its "####" block to the next one or the next session
// header. Earlier versions looked for "> USER:" / "> ASSISTANT:" markers that
// Aider does not write, so they never logged a turn; their counts are not
// migrated, and a history file seen for the first time is primed.
// ---------------------------------------------------------------------------

const (
	aiderHistoryName = ".aider.chat.history.md"
	aiderIdleAfter   = time.Minute
	aiderHeader      = "# aider chat started at "
	aiderUserPrefix  = "#### "
)

var aiderModelRe = regexp.MustCompile(`^> (?:Main model|Model): (\S+)`)

// aiderCarry is the parser state earlier lines establish.
type aiderCarry struct {
	Model string `json:"model,omitempty"`
}

// aiderFileID names a history file in source IDs without exposing its path.
func aiderFileID(path string) string {
	sum := sha256.Sum256([]byte(path))
	return hex.EncodeToString(sum[:8])
}

// aiderUserLine reports whether line is user input. Aider ends every input
// line with a Markdown hard break (two spaces), which a "#### " heading in
// the model's reply does not have (the reply is written stripped, as is).
func aiderUserLine(line string) bool {
	return strings.HasPrefix(line, aiderUserPrefix) && strings.HasSuffix(line, "  ")
}

func parseAiderTurns(f *os.File, from int64, carry json.RawMessage, workspace string, est func(string) int) (watch.Parsed, error) {
	var c aiderCarry
	if len(carry) > 0 {
		_ = json.Unmarshal(carry, &c)
	}
	if _, err := f.Seek(from, 0); err != nil {
		return watch.Parsed{}, err
	}
	lr := linereader.New(f, from, 0)
	modelName := c.Model
	snapshot := func() json.RawMessage {
		b, _ := json.Marshal(aiderCarry{Model: modelName})
		return b
	}
	fileID := aiderFileID(f.Name())

	var turns []watch.Turn
	var (
		inTurn     bool
		inQuestion bool // still inside the "####" block
		question   []string
		answer     []string
		turnModel  string
		start      int64
		startCarry json.RawMessage
	)
	closeTurn := func(superseded bool) {
		if !inTurn {
			return
		}
		inTurn = false
		q := strings.TrimSpace(strings.Join(question, "\n"))
		if q == "<blank>" {
			q = ""
		}
		a := strings.TrimSpace(strings.Join(answer, "\n"))
		summary := a
		if i := strings.IndexByte(summary, '\n'); i >= 0 {
			summary = strings.TrimSpace(summary[:i])
		}
		summary = watch.ClipUTF8(summary, 150)
		m := turnModel
		if m == "" {
			m = "aider"
		}
		id := fmt.Sprintf("@%d", start)
		turns = append(turns, watch.Turn{
			ID:    id,
			Start: start,
			Done:  superseded,
			Ready: a != "",
			Skip:  q == "" || a == "",
			Carry: startCarry,
			Entry: model.LogEntry{
				Category:    "AutoLog",
				Question:    q,
				Answer:      summary,
				Model:       m,
				TokensIn:    est(q),
				TokensOut:   est(a),
				IsEstimated: true,
				Workspace:   workspace,
				SourceID:    "aider:" + fileID + ":" + id,
				Status:      "success",
				Tags:        []string{"aider"},
			},
		})
	}

	for {
		raw, lineStart, complete, err := lr.Next()
		if err != nil || !complete {
			break // a half-written last line is read again next pass
		}
		line := strings.TrimRight(string(raw), "\r\n")
		switch {
		case strings.HasPrefix(line, aiderHeader):
			closeTurn(true)
		case aiderUserLine(line):
			if !inTurn || !inQuestion {
				closeTurn(true)
				startCarry = snapshot()
				inTurn, inQuestion = true, true
				question, answer = nil, nil
				turnModel = modelName
				start = lineStart
			}
			question = append(question, strings.TrimSuffix(strings.TrimPrefix(line, aiderUserPrefix), "  "))
		case strings.HasPrefix(line, "> ") || line == ">":
			inQuestion = false
			if m := aiderModelRe.FindStringSubmatch(line); m != nil {
				modelName = m[1]
				if inTurn {
					turnModel = m[1]
				}
			}
		default:
			// Each input is written after a blank line and multi-line input
			// has none, so a blank line ends the "####" block.
			if inQuestion {
				inQuestion = false
				if line == "" {
					continue
				}
			}
			if inTurn {
				answer = append(answer, line)
			}
		}
	}
	closeTurn(false)
	return watch.Parsed{Turns: turns, End: lr.Offset(), Carry: snapshot()}, lr.Err()
}

// Source returns the watch.Source for aider session files.
func Source(env watch.Env) watch.Source {
	return watch.Source{
		Tool:      "aider",
		IdleAfter: aiderIdleAfter,
		Parse: func(f *os.File, from int64, carry json.RawMessage) (watch.Parsed, error) {
			return parseAiderTurns(f, from, carry, filepath.Dir(f.Name()), env.EstimateTokens)
		},
		Log:             env.LogTurn("Aider"),
		PrimeFirstSight: true,
	}
}

// aiderWorkspaces lists the projects whose history file to watch: every
// workspace seen in the log, plus the current directory.
func aiderWorkspaces(env watch.Env) []string {
	seen := map[string]bool{}
	var out []string
	add := func(ws string) {
		if ws != "" && !seen[ws] {
			seen[ws] = true
			out = append(out, ws)
		}
	}
	for _, l := range env.Logs() {
		add(l.Workspace)
	}
	cwd, _ := os.Getwd()
	add(cwd)
	return out
}

// Watch follows aider session files until the process ends; it returns at
// once when another watcher holds the lock.
func Watch(env watch.Env) {
	lockPath := filepath.Join(paths.AppDir(), "aider_watcher.lock")
	fileLock := flock.New(lockPath)
	locked, err := fileLock.TryLock()
	if err != nil || !locked {
		return
	}
	defer fileLock.Unlock()

	fmt.Println("🔍 Starting Aider Watcher (Go Native)...")
	src := Source(env)
	for {
		for _, ws := range aiderWorkspaces(env) {
			historyFile := filepath.Join(ws, aiderHistoryName)
			if _, err := os.Stat(historyFile); err == nil {
				src.Process(historyFile)
			}
		}
		time.Sleep(5 * time.Second)
	}
}
