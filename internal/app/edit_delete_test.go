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
			err := rewriteLogFile(path, func(l []LogEntry) ([]LogEntry, error) {
				var out []LogEntry
				for _, e := range l {
					if e.Message != "drop" {
						out = append(out, e)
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
	err := rewriteLogFile(path, func([]LogEntry) ([]LogEntry, error) { return nil, errLogEntryMoved })
	if err == nil {
		t.Fatal("expected error")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("file changed although modify failed")
	}
}
