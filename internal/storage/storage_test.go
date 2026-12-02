package storage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/model"
)

func seed(t *testing.T, msgs ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "atrack_logs_2026_05.jsonl")
	var logs []model.LogEntry
	for i, m := range msgs {
		logs = append(logs, model.LogEntry{Timestamp: fmt.Sprintf("2026-05-01 10:00:%02d", i), Category: "QA", Message: m})
	}
	if err := Save(path, logs); err != nil {
		t.Fatal(err)
	}
	return path
}

func mustRead(t *testing.T, path string) []model.LogEntry {
	t.Helper()
	logs, err := ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return logs
}

func TestStorePathsAndReadAll(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	monthly := Store{Dir: dir, Prefix: "atrack_logs", Rotation: "monthly"}
	if got := filepath.Base(monthly.PathFor(at)); got != "atrack_logs_2026_05.jsonl" {
		t.Fatalf("monthly path %s", got)
	}
	if got := filepath.Base(Store{Dir: dir, Prefix: "atrack_logs", Rotation: "none"}.PathFor(at)); got != "atrack_logs.jsonl" {
		t.Fatalf("single-file path %s", got)
	}
	Append(monthly.PathFor(at.AddDate(0, 1, 0)), model.LogEntry{Message: "june"})
	Append(monthly.PathFor(at), model.LogEntry{Message: "may"})
	os.WriteFile(filepath.Join(dir, "other.jsonl"), []byte(`{"message":"not ours"}`+"\n"), 0600)

	logs := monthly.ReadAll()
	if len(logs) != 2 || logs[0].Message != "may" || logs[1].Message != "june" || logs[1].ID != 1 ||
		logs[0].File != monthly.PathFor(at) {
		t.Fatalf("ReadAll = %+v", logs)
	}
}

func TestReadFileHandlesLongLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "long.jsonl")
	entry := model.LogEntry{Category: "AutoLog", Question: strings.Repeat("q", 70*1024), Answer: "ok"}
	data, _ := json.Marshal(entry)
	os.WriteFile(path, append(data, '\n'), 0644)
	if logs := mustRead(t, path); len(logs) != 1 || logs[0].Question != entry.Question {
		t.Fatal("long line not read whole")
	}
	if logs, err := ReadFile(filepath.Join(t.TempDir(), "missing.jsonl")); logs != nil || err != nil {
		t.Fatalf("missing file: %v %v", logs, err)
	}
}

// A watcher turn is written once, even when it is no longer the last line.
func TestAppendSkipsKnownSourceIDAndRepeats(t *testing.T) {
	path := filepath.Join(t.TempDir(), "l.jsonl")
	e := model.LogEntry{Question: "q", SessionID: "s", SourceID: `tool:s:"1"<x>`}
	Append(path, e)
	Append(path, model.LogEntry{Question: "other", SessionID: "s2"})
	Append(path, e)
	manual := model.LogEntry{Timestamp: "t", Message: "m"}
	Append(path, manual)
	Append(path, manual) // same second, same text: a double submit
	if logs := mustRead(t, path); len(logs) != 3 {
		t.Fatalf("got %d entries, want 3", len(logs))
	}
}

// A watcher appending while another process rewrites the file loses nothing.
func TestRewriteDoesNotLoseConcurrentAppends(t *testing.T) {
	path := seed(t, "keep0", "drop", "keep1")
	const appends = 40
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < appends; i++ {
			if err := Append(path, model.LogEntry{Category: "AutoLog", Message: fmt.Sprintf("append-%d", i)}); err != nil {
				t.Errorf("append: %v", err)
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < appends; i++ {
			err := Rewrite(path, func(l []Record) ([]Record, error) {
				var out []Record
				for _, r := range l {
					if r.Entry.Message != "drop" {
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
	if logs := mustRead(t, path); len(logs) != 2+appends {
		t.Fatalf("got %d entries, want %d (appends lost during rewrite)", len(logs), 2+appends)
	}
	if leftovers, _ := filepath.Glob(path + ".tmp-*"); len(leftovers) != 0 {
		t.Fatalf("temp files left behind: %v", leftovers)
	}
}

func TestRewriteKeepsFileOnError(t *testing.T) {
	path := seed(t, "a", "b")
	before, _ := os.ReadFile(path)
	if err := Rewrite(path, func([]Record) ([]Record, error) { return nil, errors.New("no") }); err == nil {
		t.Fatal("expected error")
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Fatal("file changed although modify failed")
	}
}

// An edited line keeps fields this version does not know; a cleared
// omitempty field is removed.
func TestRecordForKeepsUnknownFields(t *testing.T) {
	base := []byte(`{"message":"m","tags":["x"],"future_field":"keepme"}`)
	r, err := RecordFor(model.LogEntry{Message: "m2"}, base)
	if err != nil {
		t.Fatal(err)
	}
	s := string(r.Raw)
	if !strings.Contains(s, `"future_field":"keepme"`) || strings.Contains(s, `"tags"`) || !strings.Contains(s, `"message":"m2"`) {
		t.Fatalf("record = %s", s)
	}
	recs := []Record{{OK: false}, r}
	if i := FindRecord(recs, model.LogEntry{Message: "m2", Model: "dflt"}, "dflt"); i != 1 {
		t.Fatalf("FindRecord = %d (empty model must match the default)", i)
	}
}

func TestFilterApply(t *testing.T) {
	loc := time.FixedZone("ICT", 7*3600)
	from := time.Date(2026, 5, 2, 0, 0, 0, 0, loc)
	logs := []model.LogEntry{
		{Timestamp: "2026-05-01 23:59:59", Message: "early", Tags: []string{"Alpha"}},
		{Timestamp: "2026-05-02 00:00:00", Message: "in", Model: "gpt-x", Category: "QA", Tags: []string{"alpha"}},
		{Timestamp: "2026-05-02 23:59:59", Message: "late in", Tags: []string{"beta"}},
		{Timestamp: "2026-05-03 00:00:00", Message: "after"},
	}
	f := Filter{DefaultModel: "claude-d", Loc: loc}
	msgs := func(opts model.FilterOptions) string {
		var out []string
		for _, l := range f.Apply(logs, opts) {
			out = append(out, l.Message)
		}
		return strings.Join(out, ",")
	}
	day := model.DateFilter{From: &from, To: &from}
	for _, c := range []struct {
		opts model.FilterOptions
		want string
	}{
		{model.FilterOptions{DateFilter: day}, "in,late in"},
		{model.FilterOptions{Tag: "ALPHA"}, "early,in"},
		{model.FilterOptions{Model: "claude"}, "early,late in,after"}, // empty model = default
		{model.FilterOptions{Keyword: "general"}, "early,late in,after"},
		{model.FilterOptions{DateFilter: model.DateFilter{Exact: "2026-05-03"}}, "after"},
		{model.FilterOptions{Category: "qa", Keyword: "IN"}, "in"},
	} {
		if got := msgs(c.opts); got != c.want {
			t.Errorf("%+v: got %q, want %q", c.opts, got, c.want)
		}
	}
}
