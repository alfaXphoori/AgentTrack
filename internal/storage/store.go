// Package storage reads and writes AgentTrack's JSONL log files and filters
// their entries. It takes the settings it needs as arguments; it does not
// read the configuration itself.
package storage

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gofrs/flock"

	"github.com/alfaXphoori/AgentTrack/internal/linereader"
	"github.com/alfaXphoori/AgentTrack/internal/model"
	"github.com/alfaXphoori/AgentTrack/internal/paths"
)

// Store is the set of log files in one data directory.
type Store struct {
	Dir      string
	Prefix   string // file name prefix, e.g. "atrack_logs"
	Rotation string // "monthly": one file per month; anything else: one file
	// Warn, if set, is told about a file that could not be read in full.
	Warn func(path string, err error)
}

// PathFor returns the file an entry made at t belongs in.
func (s Store) PathFor(t time.Time) string {
	if s.Rotation == "monthly" {
		return filepath.Join(s.Dir, fmt.Sprintf("%s_%s.jsonl", s.Prefix, t.Format("2006_01")))
	}
	return filepath.Join(s.Dir, s.Prefix+".jsonl")
}

// Files lists the log files, oldest first.
func (s Store) Files() []string {
	files, _ := filepath.Glob(filepath.Join(s.Dir, s.Prefix+"*.jsonl"))
	sort.Strings(files)
	return files
}

// ReadAll returns the entries of every log file in order, each with its File
// and its ID (position across all files) set.
func (s Store) ReadAll() []model.LogEntry {
	var allLogs []model.LogEntry
	for _, file := range s.Files() {
		logs, err := ReadFile(file)
		if err != nil && s.Warn != nil {
			s.Warn(file, err)
		}
		for i := range logs {
			logs[i].File = file
		}
		allLogs = append(allLogs, logs...)
	}
	for i := range allLogs {
		allLogs[i].ID = i
	}
	return allLogs
}

// ReadFile returns the entries of one log file. Lines that do not parse are
// skipped. On a read error it returns the entries read so far and the error;
// a missing file yields no entries and no error.
func ReadFile(path string) ([]model.LogEntry, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil
	}
	defer file.Close()

	var logs []model.LogEntry
	scanner := bufio.NewScanner(file)
	const maxLogLineSize = 10 * 1024 * 1024
	scanner.Buffer(make([]byte, 0, 64*1024), maxLogLineSize)
	for scanner.Scan() {
		var entry model.LogEntry
		if err := json.Unmarshal(scanner.Bytes(), &entry); err == nil {
			logs = append(logs, entry)
		}
	}
	return logs, scanner.Err()
}

// hasSourceID reports whether any line of f carries source_id id.
func hasSourceID(f *os.File, id string) (bool, error) {
	key, err := json.Marshal(id)
	if err != nil {
		return false, err
	}
	needle := append([]byte(`"source_id":`), key...)
	lr := linereader.New(io.NewSectionReader(f, 0, 1<<62), 0, 0)
	for line := range lr.Lines(f.Name()) {
		if bytes.Contains(line, needle) {
			return true, nil
		}
	}
	return false, lr.Err()
}

// Append adds entry to the log file at path, under the file's lock, unless
// it is a duplicate: a watcher turn whose source_id is already in the file,
// or a repeat of the last entry.
func Append(path string, entry model.LogEntry) error {
	fileLock := flock.New(path + ".lock")
	err := fileLock.Lock()
	if err != nil {
		return err
	}
	defer fileLock.Unlock()

	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_RDWR, paths.PrivateFilePerm)
	if err != nil {
		return err
	}
	defer f.Close()

	// -------------------------------------------------------------------------
	// Deduplication Logic: Check last entry to prevent double-saving
	// -------------------------------------------------------------------------
	if entry.SourceID != "" {
		if seen, err := hasSourceID(f, entry.SourceID); err == nil && seen {
			return nil // this turn is already in the file
		}
	}
	info, err := f.Stat()
	if err == nil && info.Size() > 0 {
		// Read last 4KB to find the last line
		bufSize := int64(4096)
		if info.Size() < bufSize {
			bufSize = info.Size()
		}
		buf := make([]byte, bufSize)
		_, err := f.ReadAt(buf, info.Size()-bufSize)
		if err == nil {
			lines := strings.Split(strings.TrimSpace(string(buf)), "\n")
			if len(lines) > 0 {
				lastLine := lines[len(lines)-1]
				var lastEntry model.LogEntry
				if err := json.Unmarshal([]byte(lastLine), &lastEntry); err == nil {
					// 1. Check for duplicate session activity (Watchers)
					if entry.SessionID != "" && entry.SessionID == lastEntry.SessionID {
						if entry.Question == lastEntry.Question && entry.Answer == lastEntry.Answer {
							return nil // Skip duplicate
						}
					}
					// 2. Check for duplicate manual logs within a very short window (1s)
					if entry.SessionID == "" && entry.Message == lastEntry.Message && entry.Category == lastEntry.Category && entry.Question == lastEntry.Question && entry.Answer == lastEntry.Answer {
						if entry.Timestamp == lastEntry.Timestamp {
							return nil // Skip duplicate
						}
					}
				}
			}
		}
	}

	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}

	if _, err := f.Write(append(data, '\n')); err != nil {
		return err
	}
	return nil
}

// Save replaces the content of the log file at path with logs.
func Save(path string, logs []model.LogEntry) error {
	return Rewrite(path, func([]Record) ([]Record, error) {
		recs := make([]Record, 0, len(logs))
		for _, e := range logs {
			r, err := RecordFor(e, nil)
			if err != nil {
				return nil, err
			}
			recs = append(recs, r)
		}
		return recs, nil
	})
}
