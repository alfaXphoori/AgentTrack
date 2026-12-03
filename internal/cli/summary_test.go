package cli

import (
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/model"
)

func TestSortCountsBreaksTiesByName(t *testing.T) {
	got := sortCounts(map[string]int{"b": 2, "Perf": 1, "auto": 1, "Bugfix": 3, "ops": 1, "a": 2, "Ops": 1})
	want := []countRow{{"Bugfix", 3}, {"a", 2}, {"b", 2}, {"auto", 1}, {"Ops", 1}, {"ops", 1}, {"Perf", 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sortCounts = %v, want %v", got, want)
	}
}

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
