package app

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/gofrs/flock"
)

// logRecord is one line of a JSONL log file. raw keeps the line exactly as
// stored so a rewrite can leave untouched lines byte-for-byte intact,
// including fields this version does not know (written by a newer version)
// and lines it cannot parse.
type logRecord struct {
	raw   []byte
	entry LogEntry
	ok    bool // raw parsed as a LogEntry
}

// readLogRecords returns every non-empty line of a log file.
func readLogRecords(path string) ([]logRecord, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var recs []logRecord
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadBytes('\n')
		if trimmed := bytes.TrimRight(line, "\r\n"); len(bytes.TrimSpace(trimmed)) > 0 {
			rec := logRecord{raw: append([]byte(nil), trimmed...)}
			rec.ok = json.Unmarshal(rec.raw, &rec.entry) == nil
			recs = append(recs, rec)
		}
		if err != nil {
			break // io.EOF, or a read error after which nothing more can be read
		}
	}
	return recs, nil
}

// recordFor builds a record for an entry, keeping any fields of base that
// LogEntry does not know. A nil base yields a plain marshalled entry.
func recordFor(entry LogEntry, base []byte) (logRecord, error) {
	data, err := json.Marshal(entry)
	if err != nil {
		return logRecord{}, err
	}
	if base != nil {
		var merged map[string]json.RawMessage
		if json.Unmarshal(base, &merged) == nil && merged != nil {
			var known map[string]json.RawMessage
			if err := json.Unmarshal(data, &known); err != nil {
				return logRecord{}, err
			}
			for _, k := range logEntryJSONKeys() {
				if v, ok := known[k]; ok {
					merged[k] = v
				} else {
					delete(merged, k) // cleared omitempty field
				}
			}
			if data, err = json.Marshal(merged); err != nil {
				return logRecord{}, err
			}
		}
	}
	return logRecord{raw: data, entry: entry, ok: true}, nil
}

// logEntryJSONKeys lists the JSON keys LogEntry reads and writes.
func logEntryJSONKeys() []string {
	var keys []string
	t := reflect.TypeOf(LogEntry{})
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name := strings.Split(f.Tag.Get("json"), ",")[0]
		if name == "-" {
			continue
		}
		if name == "" {
			name = f.Name
		}
		keys = append(keys, name)
	}
	return keys
}

// findLogRecord returns the index of the first record matching target, or -1.
func findLogRecord(recs []logRecord, target LogEntry) int {
	for i, r := range recs {
		if r.ok && logEntriesMatch(r.entry, target) {
			return i
		}
	}
	return -1
}

// rewriteLogRecords reads, modifies and replaces a log file while holding the
// same lock appendLogToFile uses, so a concurrent watcher append is neither
// lost nor interleaved. The new content goes to a temp file that is synced
// and renamed over the original, so a crash never leaves a truncated log.
func rewriteLogRecords(path string, modify func([]logRecord) ([]logRecord, error)) error {
	fileLock := flock.New(path + ".lock")
	if err := fileLock.Lock(); err != nil {
		return err
	}
	defer fileLock.Unlock()

	recs, err := readLogRecords(path)
	if err != nil {
		return err
	}
	updated, err := modify(recs)
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename

	w := bufio.NewWriter(tmp)
	for _, r := range updated {
		w.Write(r.raw)
		w.WriteByte('\n')
	}
	if err := w.Flush(); err != nil {
		tmp.Close()
		return err
	}
	if info, err := os.Stat(path); err == nil {
		_ = tmp.Chmod(info.Mode().Perm())
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
