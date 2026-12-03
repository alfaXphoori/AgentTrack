package tui

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/model"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// The dashboard's count- and cost-sorted lists used to show ties in map
// order, so they could reorder on every 5-second refresh. These tests run
// each tab's update func repeatedly and read the rendered tview contents.

func testDashboard(logs []model.LogEntry) *dashboard {
	cfg := model.DefaultConfig()
	cfg.DefaultModel = "def"
	return &dashboard{
		env: Env{Config: &cfg, Logs: func() []model.LogEntry { return logs }},
		cfg: &cfg,
	}
}

// repeat runs update and read 20 times and fails unless every read is want.
func repeat(t *testing.T, what string, update func(), read func() []string, want []string) {
	t.Helper()
	for range 20 {
		update()
		if got := read(); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s = %q, want %q", what, got, want)
		}
	}
}

func TestDashboardTopModelsTieOrder(t *testing.T) {
	// The overview starts in "Today" mode, which parses timestamps as UTC
	// and compares with local midnight; the current UTC time is always in.
	ts := time.Now().UTC().Format("2006-01-02 15:04:05")
	var logs []model.LogEntry
	for _, m := range []string{"d", "c", "C", "b", "B", "a", "A", "z", "z"} {
		logs = append(logs, model.LogEntry{Timestamp: ts, Model: m})
	}
	tab, update := testDashboard(logs).createOverviewTab()
	// mainFlex -> contentArea -> topRow -> modelsView
	content := tab.(*tview.Flex).GetItem(1).(*tview.Flex)
	read := func() []string {
		models := content.GetItem(0).(*tview.Flex).GetItem(1).(*tview.TextView)
		var names []string
		for _, line := range strings.Split(strings.TrimSpace(models.GetText(true)), "\n") {
			_, rest, _ := strings.Cut(line, ". ")
			name, _, _ := strings.Cut(rest, " : ")
			names = append(names, strings.TrimSpace(name))
		}
		return names
	}
	// Top five only: z (2 logs), then ties by name, case-insensitively first.
	repeat(t, "top models", update, read, []string{"z", "A", "a", "B", "b"})
}

func TestDashboardTagsChartTieOrder(t *testing.T) {
	logs := []model.LogEntry{
		{Tags: []string{"perf", "Ops", "top"}},
		{Tags: []string{"ops", "Auto", "top"}},
		{Tags: []string{"bug", "auto", "Docs"}},
	}
	tab, update := testDashboard(logs).createTagsTab()
	chart := tab.(*tview.TextView)
	read := func() []string {
		var names []string
		for _, line := range strings.Split(chart.GetText(true), "\n") {
			if name, _, ok := strings.Cut(line, " | "); ok {
				names = append(names, strings.TrimSpace(name))
			}
		}
		return names
	}
	repeat(t, "tags chart", update, read,
		[]string{"top", "Auto", "auto", "bug", "Docs", "Ops", "ops", "perf"})
}

func TestDashboardProjectsAndFilesTieOrder(t *testing.T) {
	logs := []model.LogEntry{
		{Workspace: "/w/gamma"}, {Workspace: "/w/Beta"}, {Workspace: "/w/beta"},
		{Workspace: "/w/alpha"}, {Workspace: "/w/Alpha"},
		// "top" has the most logs; its files tie on cost except big.go.
		{Workspace: "/w/top", Cost: 0.3, Files: []string{"b.go", "A.go", "a.go"}},
		{Workspace: "/w/top", Cost: 0.3, Files: []string{"z.go", "B.go", "c.go"}},
		{Workspace: "/w/top", Cost: 1, Files: []string{"big.go"}},
	}
	tab, update := testDashboard(logs).createProjectsTab()
	table := tab.(*tview.Frame).GetPrimitive().(*tview.Table)
	firstColumn := func() []string {
		var names []string
		for r := 1; r < table.GetRowCount(); r++ {
			names = append(names, table.GetCell(r, 0).Text)
		}
		return names
	}
	repeat(t, "projects", update, firstColumn,
		[]string{"top", "Alpha", "alpha", "Beta", "beta", "gamma"})

	// Drill down into "top" the way a user does: select its row, press Enter.
	table.Select(1, 0)
	table.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), func(tview.Primitive) {})
	if h := table.GetCell(0, 0).Text; !strings.Contains(h, "[top]") {
		t.Fatalf("drill-down header = %q, want the files of top", h)
	}
	repeat(t, "files", update, firstColumn,
		[]string{"big.go", "A.go", "a.go", "B.go", "b.go", "c.go", "z.go"})
}
