package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/model"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// keyApp drives the dashboard the way tview does: the global key handler
// first, then the root layout.
type keyApp struct {
	t      *testing.T
	d      *dashboard
	app    *tview.Application
	layout tview.Primitive
}

func newKeyApp(t *testing.T) *keyApp {
	t.Helper()
	d := testDashboard([]model.LogEntry{{Timestamp: "2026-12-01 09:00:00", Message: "quick/1"}})
	d.env.LogFiles = func() []string { return nil }
	app, layout := d.newApp()
	return &keyApp{t, d, app, layout}
}

func (k *keyApp) key(key tcell.Key, r rune) {
	k.t.Helper()
	ev := k.app.GetInputCapture()(tcell.NewEventKey(key, r, tcell.ModNone))
	if ev != nil && k.layout.HasFocus() {
		k.layout.InputHandler()(ev, func(p tview.Primitive) { k.app.SetFocus(p) })
	}
}

func (k *keyApp) typeText(s string) {
	k.t.Helper()
	for _, r := range s {
		k.key(tcell.KeyRune, r)
	}
}

func (k *keyApp) page() string {
	name, _ := k.layout.(*tview.Flex).GetItem(2).(*tview.Pages).GetFrontPage()
	return name
}

var tabKeys = map[string]string{
	"1": "Overview", "2": "Logs", "3": "Stats", "4": "Trends", "5": "Cost",
	"6": "Search", "7": "Settings", "8": "Heatmap", "9": "Projects", "0": "Tags",
}

// Every number key must work from every tab, without opening a drop-down on
// the tab it lands on or typing into one of its fields.
func TestNumberKeysSwitchTabs(t *testing.T) {
	for from, fromPage := range tabKeys {
		for to, toPage := range tabKeys {
			k := newKeyApp(t)
			name := k.d.cfg.ProjectName
			k.typeText(from)
			if fromPage == "Search" { // starts in its text field
				k.key(tcell.KeyEscape, 0)
			}
			k.typeText(to)
			if got := k.page(); got != toPage {
				t.Errorf("%s then %s shows %s, want %s", from, to, got, toPage)
			}
			if dd, ok := k.app.GetFocus().(*tview.DropDown); ok && dd.IsOpen() {
				t.Errorf("%s then %s opened a drop-down", from, to)
			}
			if _, ok := k.app.GetFocus().(*tview.List); ok {
				t.Errorf("%s then %s opened a drop-down list", from, to)
			}
			if k.d.cfg.ProjectName != name {
				t.Errorf("%s then %s changed the project name to %q", from, to, k.d.cfg.ProjectName)
			}
		}
	}
}

func TestShortcutKeysAreTextInFields(t *testing.T) {
	k := newKeyApp(t)
	k.typeText("/")
	k.typeText("q/1")
	input, ok := k.app.GetFocus().(*tview.InputField)
	if !ok || input.GetText() != "q/1" || k.page() != "Search" {
		t.Fatalf("search field = %v on %s, want q/1 on Search", k.app.GetFocus(), k.page())
	}

	k.key(tcell.KeyEscape, 0)
	k.typeText("7")
	if k.page() != "Settings" {
		t.Fatalf("after Esc, 7 shows %s", k.page())
	}
	k.key(tcell.KeyTab, 0) // into the form, whose first field is the project name
	k.typeText("q2")
	if got := k.d.cfg.ProjectName; !strings.HasSuffix(got, "q2") {
		t.Fatalf("project name = %q, want it to end in q2", got)
	}

	k.key(tcell.KeyEscape, 0)
	k.typeText("/") // back to the search, text kept
	if k.app.GetFocus() != input || input.GetText() != "q/1" {
		t.Fatal("/ did not return to the search field")
	}
}

// "Today" starts at midnight in the configured time zone, on both sides of UTC.
func TestOverviewTodayUsesConfiguredZone(t *testing.T) {
	old := time.Local
	defer func() { time.Local = old }()
	for _, tc := range []struct{ local, config string }{
		{"Asia/Bangkok", "Asia/Bangkok"},
		{"America/New_York", "America/New_York"},
		{"UTC", "Asia/Bangkok"},
	} {
		local, err := time.LoadLocation(tc.local)
		if err != nil {
			t.Skip(err)
		}
		time.Local = local
		d := testDashboard(nil)
		d.cfg.Timezone = tc.config
		now := time.Now().In(d.cfg.Location())
		midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		stamp := func(t time.Time) string { return t.Format("2006-01-02 15:04:05") }
		d.env.Logs = func() []model.LogEntry {
			return []model.LogEntry{
				{Timestamp: stamp(midnight.Add(-time.Second)), Model: "yesterday"},
				{Timestamp: stamp(midnight), Model: "today"},
			}
		}
		tab, _ := d.createOverviewTab()
		top := tab.(*tview.Flex).GetItem(1).(*tview.Flex).GetItem(0).(*tview.Flex)
		got := top.GetItem(1).(*tview.TextView).GetText(true)
		if !strings.Contains(got, "today") || strings.Contains(got, "yesterday") {
			t.Errorf("local %s, config %s: models = %q, want only today", tc.local, tc.config, got)
		}
	}
}
