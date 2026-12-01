package app

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// seedLogs writes entries into this month's log file under an isolated home.
func seedLogs(t *testing.T, msgs ...string) string {
	t.Helper()
	isolateHome(t)
	loadConfig()
	ts, err := parseTimestamp("2026-05-01 10:00:00")
	if err != nil {
		t.Fatal(err)
	}
	path := getLogPath(ts)
	var logs []LogEntry
	for i, m := range msgs {
		logs = append(logs, LogEntry{
			Timestamp: fmt.Sprintf("2026-05-01 10:00:%02d", i),
			Category:  "QA",
			Message:   m,
			Model:     map[bool]string{true: "alpha", false: "beta"}[i%2 == 0],
		})
	}
	saveLogsToFile(path, logs)
	return path
}

func messages(logs []LogEntry) []string {
	var out []string
	for _, l := range logs {
		out = append(out, l.Message)
	}
	return out
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	fn()
	w.Close()
	os.Stdout = old
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r)
	return buf.String()
}

// IDs shown for a filtered or partial list must be the IDs delete/edit use.
func TestFilteredListShowsGlobalIDs(t *testing.T) {
	seedLogs(t, "m0", "m1", "m2", "m3", "m4")
	beta := filterLogs(getLogsFromAllFiles(), FilterOptions{Model: "beta"})
	if got := messages(beta); strings.Join(got, ",") != "m1,m3" {
		t.Fatalf("filter = %v", got)
	}
	if beta[0].ID != 1 || beta[1].ID != 3 {
		t.Fatalf("filtered IDs = %d,%d, want 1,3", beta[0].ID, beta[1].ID)
	}

	out := captureStdout(t, func() { renderLogs(beta) })
	if !regexpID(out, 3) || regexpID(out, 0) {
		t.Fatalf("rendered list does not show global ID 3:\n%s", out)
	}

	// `atrack list last 2` then `delete <shown id>` must delete the shown entry.
	out = captureStdout(t, func() { showLastLogs(2) })
	if !regexpID(out, 3) || !regexpID(out, 4) {
		t.Fatalf("last-2 list does not show IDs 3 and 4:\n%s", out)
	}
	captureStdout(t, func() { deleteLog(3) })
	if got := strings.Join(messages(getLogsFromAllFiles()), ","); got != "m0,m1,m2,m4" {
		t.Fatalf("after delete 3: %s", got)
	}

	captureStdout(t, func() { editLog(1, []string{"message", "edited"}) })
	if got := strings.Join(messages(getLogsFromAllFiles()), ","); got != "m0,edited,m2,m4" {
		t.Fatalf("after edit 1: %s", got)
	}
}

// regexpID reports whether a rendered table row starts with the given ID.
func regexpID(out string, id int) bool {
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(stripANSI(line))
		if len(f) > 0 && f[0] == fmt.Sprintf("#%d", id) {
			return true
		}
	}
	return false
}

// A watcher appending while a delete rewrites the file must not lose entries.
func TestRewriteLogFileDoesNotLoseConcurrentAppends(t *testing.T) {
	path := seedLogs(t, "keep0", "drop", "keep1")

	const appends = 40
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < appends; i++ {
			e := LogEntry{Timestamp: "2026-05-01 11:00:00", Category: "AutoLog", Message: fmt.Sprintf("append-%d", i)}
			if err := appendLogToFile(path, e); err != nil {
				t.Errorf("append: %v", err)
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < appends; i++ {
			err := rewriteLogRecords(path, func(l []logRecord) ([]logRecord, error) {
				var out []logRecord
				for _, r := range l {
					if r.entry.Message != "drop" {
						out = append(out, r)
					}
				}
				return out, nil
			})
			if err != nil {
				t.Errorf("rewrite: %v", err)
			}
		}
	}()
	wg.Wait()

	logs := readLogsFromFile(path)
	if len(logs) != 2+appends {
		t.Fatalf("got %d entries, want %d (appends lost during rewrite)", len(logs), 2+appends)
	}
	leftovers, _ := filepath.Glob(path + ".tmp-*")
	if len(leftovers) != 0 {
		t.Fatalf("temp files left behind: %v", leftovers)
	}
}

func TestRewriteLogFileKeepsFileOnError(t *testing.T) {
	path := seedLogs(t, "a", "b")
	before, _ := os.ReadFile(path)
	err := rewriteLogRecords(path, func([]logRecord) ([]logRecord, error) { return nil, errLogEntryMoved })
	if err == nil {
		t.Fatal("expected error")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("file changed although modify failed")
	}
}

// Lines a rewrite does not touch stay byte-for-byte, including fields this
// version does not know and lines it cannot parse; an edited line keeps its
// unknown fields.
func TestRewritePreservesUnknownFieldsAndBadLines(t *testing.T) {
	path := seedLogs(t, "m0", "m1")
	future := `{"timestamp":"2026-05-01 10:00:05","category":"QA","message":"m2","tags":["x"],"future_field":"keepme"}`
	bad := `{not json`
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(future + "\n" + bad + "\n")
	f.Close()

	// IDs: m0=0, m1=1, m2=2 (the bad line is not an entry).
	captureStdout(t, func() { deleteLog(0) })
	lines := strings.Split(strings.TrimRight(string(mustRead(t, path)), "\n"), "\n")
	if len(lines) != 3 || lines[1] != future || lines[2] != bad {
		t.Fatalf("after delete, untouched lines changed:\n%s", strings.Join(lines, "\n"))
	}

	captureStdout(t, func() { editLog(1, []string{"tags", ""}) }) // m2 is now ID 1
	lines = strings.Split(strings.TrimRight(string(mustRead(t, path)), "\n"), "\n")
	edited := lines[1]
	if !strings.Contains(edited, `"future_field":"keepme"`) || strings.Contains(edited, `"tags"`) || !strings.Contains(edited, `"message":"m2"`) {
		t.Fatalf("edited line lost unknown field or kept cleared tags: %s", edited)
	}
	if lines[2] != bad {
		t.Fatalf("unparsable line was dropped or changed: %q", lines[2])
	}
}

// edit/delete find the entry in the file it was read from, so changing the
// rotation setting afterwards doesn't break them.
func TestEditAfterRotationChange(t *testing.T) {
	seedLogs(t, "m0", "m1")
	config.Storage.Rotation = "none" // logs were written with monthly files
	if err := saveConfig(); err != nil {
		t.Fatal(err)
	}
	captureStdout(t, func() { editLog(1, []string{"message", "changed"}) })
	if got := strings.Join(messages(getLogsFromAllFiles()), ","); got != "m0,changed" {
		t.Fatalf("after edit with changed rotation: %s", got)
	}
}

func TestDeleteOnEmptyLogSaysSo(t *testing.T) {
	isolateHome(t)
	loadConfig()
	out := captureStdout(t, func() { deleteLog(0) })
	if !strings.Contains(out, "no log entries") || strings.Contains(out, "0--1") {
		t.Fatalf("unexpected message: %q", out)
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
