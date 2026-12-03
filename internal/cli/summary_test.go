package cli

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/model"
)

// Equal counts used to print in map order, so `atrack summary` could list the
// same categories, models and tags differently on every run.
func TestSummaryOrderIsStable(t *testing.T) {
	isolateHome(t)
	loadConfig()
	now := time.Now()
	ts := now.Format("2006-01-02 15:04:05")
	var logs []model.LogEntry
	for _, c := range []string{"Perf", "AutoLog", "Ops", "Bugfix", "Docs", "Dev"} {
		logs = append(logs, model.LogEntry{
			Timestamp: ts, Category: c, Message: c,
			Model: "m-" + strings.ToLower(c), Tags: []string{"t-" + c},
		})
	}
	saveLogsToFile(getLogPath(now), logs)

	ansi := regexp.MustCompile(`\x1b\[[0-9;]*m`)
	first := ansi.ReplaceAllString(captureOutput(t, func() { showSummary("today") }), "")
	for _, want := range []string{
		"  AutoLog              1\n  Bugfix               1\n  Dev                  1\n  Docs                 1\n  Ops                  1\n  Perf                 1\n",
		"  t-AutoLog(1)  t-Bugfix(1)  t-Dev(1)  t-Docs(1)  t-Ops(1)  t-Perf(1)\n",
		"m-autolog", // models are sorted too; first by name
	} {
		if !strings.Contains(first, want) {
			t.Fatalf("summary is missing %q:\n%s", want, first)
		}
	}
	if i, j := strings.Index(first, "m-autolog"), strings.Index(first, "m-perf"); i > j {
		t.Fatalf("models not sorted by name:\n%s", first)
	}
	for range 20 {
		if again := ansi.ReplaceAllString(captureOutput(t, func() { showSummary("today") }), ""); again != first {
			t.Fatalf("summary changed between runs:\n%s\n---\n%s", first, again)
		}
	}
}

// `atrack tags` sorted only by count, so tied tags came out in map order.
func TestTagListOrderIsStable(t *testing.T) {
	isolateHome(t)
	loadConfig()
	now := time.Now()
	ts := now.Format("2006-01-02 15:04:05")
	saveLogsToFile(getLogPath(now), []model.LogEntry{
		{Timestamp: ts, Category: "Dev", Message: "1", Tags: []string{"perf", "Ops", "top"}},
		{Timestamp: ts, Category: "Dev", Message: "2", Tags: []string{"ops", "Auto", "top"}},
		{Timestamp: ts, Category: "Dev", Message: "3", Tags: []string{"bug", "auto", "Docs"}},
	})

	ansi := regexp.MustCompile(`\x1b\[[0-9;]*m`)
	first := ansi.ReplaceAllString(captureOutput(t, showTagList), "")
	var got []string
	for _, line := range strings.Split(first, "\n") {
		if name, _, ok := strings.Cut(line, " | "); ok {
			got = append(got, strings.TrimSpace(name))
		}
	}
	want := []string{"Tag", "top", "Auto", "auto", "bug", "Docs", "Ops", "ops", "perf"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("tag order = %v, want %v\n%s", got, want, first)
	}
	for range 20 {
		if again := ansi.ReplaceAllString(captureOutput(t, showTagList), ""); again != first {
			t.Fatalf("tags changed between runs:\n%s\n---\n%s", first, again)
		}
	}
}
