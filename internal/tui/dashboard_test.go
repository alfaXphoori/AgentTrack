package tui

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/model"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const layout = "2006-01-02 15:04:05"

// noon is the time in the tests: Friday 25 December 2026 in Bangkok.
var noon = time.Date(2026, 12, 25, 12, 0, 0, 0, time.FixedZone("+07", 7*3600))

// testDashboard shows logs, given oldest first, at noon.
func testDashboard(logs []model.LogEntry) *dashboard {
	cfg := model.DefaultConfig()
	cfg.DefaultModel = "def"
	cfg.Pricing.Models = map[string]model.ModelPrice{"priced": {InputPer1K: 1}, "mini": {InputPer1K: 0.1}}
	d := newDashboard(Env{
		Config: &cfg,
		Save:   func() error { return nil },
		Logs:   func() []model.LogEntry { return logs },
	})
	d.clock = func() time.Time { return noon }
	d.reload()
	return d
}

// sample is 40 days of logs in three projects.
func sample() []model.LogEntry {
	var logs []model.LogEntry
	for i := range 120 {
		p := []string{"alpha", "beta", "gamma"}[i%3]
		logs = append(logs, model.LogEntry{
			ID: i + 1, Category: "AutoLog",
			Timestamp: noon.Add(-time.Duration(120-i) * 8 * time.Hour).Format(layout),
			Question:  fmt.Sprintf("question %d แก้ให้น้ำหนักเท่ากัน", i+1), Answer: strings.Repeat("a long answer ", 200),
			Workspace: "/w/" + p, Model: []string{"priced", "mini", "free"}[i%3],
			TokensIn: 1000, TokensOut: 50, Duration: 3, Tags: []string{"tag-" + p}, Files: []string{p + ".go", "shared.go"},
		})
	}
	return logs
}

func keys(d *dashboard, ks ...string) {
	for _, k := range ks {
		d.key(k)
	}
}

func typeText(d *dashboard, s string) {
	for _, r := range s {
		d.key(string(r))
	}
}

// shown is the text of the frame, a line per row.
func shown(d *dashboard, w, h int) string {
	c := d.render(w, h)
	var b strings.Builder
	for i, z := range c.cells {
		if i > 0 && i%c.w == 0 {
			b.WriteByte('\n')
		}
		if !z.cont {
			b.WriteRune(z.r)
			b.WriteString(string(z.comb))
		}
	}
	return b.String()
}

func mustShow(t *testing.T, d *dashboard, wants ...string) {
	t.Helper()
	got := shown(d, 120, 36)
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Fatalf("screen lacks %q:\n%s", want, got)
		}
	}
}

// The dashboard reads the default model and time zone from the config it was
// given, including changes made after it started.
func TestUsesGivenConfig(t *testing.T) {
	d := testDashboard(nil)
	d.cfg.DefaultModel, d.cfg.Timezone = "mine", "Asia/Bangkok"
	if got := d.entryModel(model.LogEntry{}); got != "mine" {
		t.Fatalf("entryModel = %q", got)
	}
	ts, err := d.parseTimestamp("2026-12-01 07:00:00")
	if err != nil || ts.UTC().Hour() != 0 {
		t.Fatalf("parseTimestamp = %v (%v), want 00:00 UTC", ts, err)
	}
}

// Equal groups keep a fixed order; it used to change on every refresh.
func TestTiesKeepTheirOrder(t *testing.T) {
	names := func(gs []group) (out []string) {
		for _, g := range gs {
			out = append(out, g.name)
		}
		return out
	}
	d := testDashboard([]model.LogEntry{
		{Workspace: "/w/gamma", Tags: []string{"perf", "Ops", "top"}}, {Workspace: "/w/Beta", Tags: []string{"ops", "Auto", "top"}},
		{Workspace: "/w/beta", Tags: []string{"bug", "auto"}}, {Workspace: "/w/alpha"}, {Workspace: "/w/Alpha"}, {Workspace: "/"}, {},
		{Workspace: "/w/top", Model: "priced", TokensIn: 300, Files: []string{"b.go", "A.go", "a.go"}},
		{Workspace: "/w/top", Model: "priced", TokensIn: 300, Files: []string{"z.go", "B.go", "c.go"}},
		{Workspace: "/w/top", Model: "priced", TokensIn: 250, Files: []string{"big.go"}},
	})
	for range 20 {
		d.reload()
		if got, want := names(byProject(d.entries)), []string{"top", "Unknown", "Alpha", "alpha", "Beta", "beta", "gamma"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("projects = %q, want %q", got, want)
		}
		if got, want := names(byTag(d.entries)), []string{"top", "Auto", "auto", "bug", "Ops", "ops", "perf"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("tags = %q, want %q", got, want)
		}
		if got, want := names(byFile(d.entries)), []string{"big.go", "A.go", "a.go", "B.go", "b.go", "c.go", "z.go"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("files = %q, want %q", got, want)
		}
	}
}

// "Today" starts at midnight in the configured time zone, whatever the
// machine's own zone is.
func TestTodayUsesConfiguredZone(t *testing.T) {
	old := time.Local
	defer func() { time.Local = old }()
	for _, tc := range []struct{ local, config string }{
		{"Asia/Bangkok", "Asia/Bangkok"}, {"America/New_York", "America/New_York"}, {"UTC", "Asia/Bangkok"},
	} {
		local, err := time.LoadLocation(tc.local)
		if err != nil {
			t.Skip(err)
		}
		time.Local = local
		zone, _ := time.LoadLocation(tc.config)
		d := testDashboard([]model.LogEntry{
			{Timestamp: "2026-12-24 23:59:59", Message: "yesterday"}, {Timestamp: "2026-12-25 00:00:00", Message: "today"},
		})
		d.cfg.Timezone = tc.config
		for _, hour := range []int{0, 6, 18, 23} {
			d.clock = func() time.Time { return time.Date(2026, 12, 25, hour, 30, 0, 0, zone).In(local) }
			d.reload()
			keys(d, "1", "t")
			if es := d.current(); len(es) != 1 || es[0].prompt != "today" {
				t.Errorf("local %s, config %s, %d:30: today has %d logs", tc.local, tc.config, hour, len(es))
			}
		}
	}
}

func TestNumberKeysSwitchScreens(t *testing.T) {
	for i, from := range screens {
		for j, to := range screens {
			d := testDashboard(sample())
			keys(d, fmt.Sprint((i+1)%10))
			shown(d, 80, 24)
			keys(d, fmt.Sprint((j+1)%10))
			if d.view != to {
				t.Errorf("from %s, key %d shows %s, want %s", from, (j+1)%10, d.view, to)
			}
		}
	}
}

// While text is typed, q, / ? p and digits are text and not shortcuts.
func TestShortcutKeysAreTextWhileTyping(t *testing.T) {
	d := testDashboard(sample())
	d.quit = func() { t.Fatal("typing q closed the dashboard") }
	keys(d, "/")
	typeText(d, "q/1?pน้ำ")
	keys(d, "Backspace", "Enter")
	if d.query != "q/1?pน้" || d.view != "Search" {
		t.Fatalf("query = %q on %s", d.query, d.view)
	}
	keys(d, "/", "x", "Esc")
	if d.query != "q/1?pน้" {
		t.Fatalf("Esc changed the query to %q", d.query)
	}
}

func TestSearch(t *testing.T) {
	d := testDashboard(sample())
	keys(d, "/")
	typeText(d, "QUESTION 117 ")
	if n := len(d.results()); n != 1 {
		t.Fatalf("%d results while typing, want 1", n)
	}
	mustShow(t, d, "1 log, ", "question 117")
	keys(d, "Enter", "Enter")
	if d.open == nil || d.open.log.ID != 117 {
		t.Fatal("Enter did not open the found log")
	}
	keys(d, "Esc", "Esc")
	if d.open != nil || d.query != "" || d.view != "Search" {
		t.Fatal("Esc should close the log, then clear the search")
	}
	keys(d, "/")
	typeText(d, "beta.go") // a file name
	if n := len(d.results()); n != 40 {
		t.Fatalf("%d logs touch beta.go, want 40", n)
	}
}

func TestOpenLogShowsWholeAnswer(t *testing.T) {
	d := testDashboard([]model.LogEntry{{Timestamp: "2026-12-25 09:00:00", Category: "AutoLog", Workspace: "/home/me/alpha",
		Question: "why?", Answer: strings.Repeat("line\n", 100) + "\x1b[31mthe end\x07"}})
	keys(d, "2", "Enter")
	mustShow(t, d, "Prompt", "why?", "Answer", "Folder /home/me/alpha", "Lines 1–")
	keys(d, "End")
	mustShow(t, d, "the end")
	last := d.scroll
	keys(d, "Down", "Down")
	shown(d, 120, 36)
	if d.scroll != last {
		t.Fatalf("scrolled past the end: %d, then %d", last, d.scroll)
	}
	keys(d, "Up")
	if d.scroll != last-1 {
		t.Fatal("Up did not scroll back")
	}
	d.cfg.Display.ShowWorkspace = false
	if strings.Contains(shown(d, 120, 36), "/home/me") {
		t.Fatal("workspace shown though it is switched off")
	}
}

// Every panel can be reached, says where it leads, and opens it.
func TestOverviewPanels(t *testing.T) {
	d := testDashboard(sample())
	shown(d, 120, 36)
	for _, id := range d.panels() {
		keys(d, "Right")
		if d.focus != id {
			t.Fatalf("focus = %s, want %s", d.focus, id)
		}
		if id != "watchers" {
			mustShow(t, d, "Enter opens "+opens[id])
			d2 := *d
			keys(&d2, "Enter")
			if d2.view != opens[id] {
				t.Errorf("%s opened %s", id, d2.view)
			}
		}
	}
	keys(d, "Right")
	if d.focus != "cost" {
		t.Fatalf("after the last panel comes %s", d.focus)
	}
	keys(d, "Esc")
	if d.focus != "" {
		t.Fatal("Esc kept the panel")
	}
	keys(d, "Down", "Down", "Enter")
	if d.view != "Logs" || d.open == nil || d.open.log.ID != 119 {
		t.Fatalf("second log not opened: %s %v", d.view, d.open)
	}
	keys(d, "Esc")
	if d.view != "Logs" || d.sel["Logs"] != 1 {
		t.Fatal("back from the log should be Logs with it selected")
	}
	keys(d, "Esc")
	if d.view != "Overview" {
		t.Fatal("Esc did not return to Overview")
	}
}

func TestProjectFilter(t *testing.T) {
	d := testDashboard(sample())
	all, budget := cost(d.scope()), d.budgetState().spent
	keys(d, "p", "Down", "Enter") // the costliest project: alpha
	if d.project != "alpha" || len(d.scope()) != 40 {
		t.Fatalf("project %q with %d logs", d.project, len(d.scope()))
	}
	if got := cost(d.scope()); got <= 0 || got >= all {
		t.Fatalf("cost of the project = %v of %v", got, all)
	}
	if d.budgetState().spent != budget {
		t.Fatal("the budget must cover every project")
	}
	for i := range screens {
		keys(d, fmt.Sprint((i+1)%10))
		if s := shown(d, 120, 36); strings.Contains(s, "beta") && d.view != "Settings" {
			t.Errorf("%s shows another project", d.view)
		}
	}
	keys(d, "1", "Esc")
	if d.project != "" {
		t.Fatal("Esc on Overview did not show all projects")
	}
}

func TestPeriods(t *testing.T) {
	d := testDashboard(sample())
	for k, want := range map[string]int{"t": 1, "w": 7, "m": 30} {
		if keys(d, k); d.days != want {
			t.Errorf("%s = %d days", k, d.days)
		}
	}
	keys(d, "c")
	typeText(d, "1q4") // letters are ignored
	if keys(d, "Enter"); d.days != 14 || !d.custom {
		t.Fatalf("custom = %d days", d.days)
	}
	keys(d, "c", "0", "Enter")
	if d.days != 14 || !d.msgBad {
		t.Fatal("0 days accepted")
	}
	for _, days := range []int{1, 2, 14, 30, 45, 366} {
		d.days = days
		for _, limit := range []int{1, 9, 31, 114} {
			bs := d.costBuckets(limit)
			sum := 0.0
			for _, b := range bs {
				sum += b.v
			}
			if want := cost(d.current()); sum < want-1e-6 || sum > want+1e-6 {
				t.Errorf("%d days in %d bars total %v, want %v", days, len(bs), sum, want)
			}
			if days > 1 && len(bs) > limit {
				t.Errorf("%d days need %d bars, limit %d", days, len(bs), limit)
			}
		}
	}
}

func TestSettings(t *testing.T) {
	d := testDashboard(sample())
	saves := 0
	var fail error
	d.env.Save = func() error { saves++; return fail }
	choose := func(name string) {
		t.Helper()
		keys(d, "0")
		i := slices.IndexFunc(d.settings(), func(s setting) bool { return s.name == name })
		if i < 0 {
			t.Fatalf("no setting %q", name)
		}
		d.sel["Settings"] = i
	}
	set := func(name, value string) {
		t.Helper()
		choose(name)
		keys(d, "Enter")
		d.buf = ""
		typeText(d, value)
		keys(d, "Enter")
	}
	choose("Budget alerts")
	if keys(d, "Enter"); !d.cfg.Budget.Enabled || saves != 1 {
		t.Fatal("switch not turned on and saved")
	}
	set("Monthly budget", "55.5")
	set("Alert at", "75")
	set("Project name", "q1 / โปรเจกต์")
	set("Time zone", "Europe/Paris")
	if b := d.cfg.Budget; b.MaxMonthlyCost != 55.5 || b.AlertThreshold != 0.75 || d.cfg.ProjectName != "q1 / โปรเจกต์" || d.now.Location().String() != "Europe/Paris" {
		t.Fatalf("settings = %+v", d.cfg)
	}
	before, n := fmt.Sprintf("%+v", *d.cfg), saves
	for _, bad := range [][2]string{{"Monthly budget", "0"}, {"Monthly budget", "NaN"}, {"Monthly budget", "Inf"}, {"Alert at", "101"},
		{"Time zone", "Nowhere/City"}, {"Logs to show at most", "-1"}, {"Default model", ""}} {
		if set(bad[0], bad[1]); !d.msgBad {
			t.Errorf("%s = %q accepted", bad[0], bad[1])
		}
	}
	if after := fmt.Sprintf("%+v", *d.cfg); after != before || saves != n {
		t.Errorf("a refused value changed or saved the settings")
	}
	fail = errors.New("disk full")
	choose("Newest logs first")
	keys(d, "Enter")
	mustShow(t, d, "Not saved: disk full")
}

// Deleting asks first, and only y deletes.
func TestClearAsks(t *testing.T) {
	logs := sample()
	d := testDashboard(nil)
	d.env.Logs = func() []model.LogEntry { return logs }
	d.env.Clear = func() { fmt.Println("noise"); logs = nil }
	d.reload()
	keys(d, "0", "End")
	for _, no := range []string{"Enter", "Esc", "n", "Y"} {
		keys(d, "Enter")
		mustShow(t, d, "Delete all 120 logs?")
		keys(d, no)
		if logs == nil {
			t.Fatalf("%s deleted the logs", no)
		}
	}
	keys(d, "Enter")
	d.clickAt(5, 5)
	if d.ask != nil || logs == nil {
		t.Fatal("a click must cancel the question")
	}
	keys(d, "Enter", "y")
	if len(d.entries) != 0 {
		t.Fatal("y did not delete")
	}
	mustShow(t, d, "All logs are deleted")
}

func TestExportShowsWhatItPrinted(t *testing.T) {
	d := testDashboard(sample())
	var format string
	d.env.Export = func(f string) { format = f; fmt.Println("Exported to x.csv") }
	keys(d, "0")
	d.sel["Settings"] = slices.IndexFunc(d.settings(), func(s setting) bool { return s.name == "Export CSV" })
	keys(d, "Enter")
	if format != "csv" {
		t.Fatalf("format = %q", format)
	}
	mustShow(t, d, "Exported to x.csv")
}

// New logs at the top must not move the selection to another log.
func TestSelectionStaysOnNewLogs(t *testing.T) {
	logs := sample()
	d := testDashboard(nil)
	d.env.Logs = func() []model.LogEntry { return logs }
	d.reload()
	keys(d, "2", "Down", "Down")
	want := d.logList()[2].log.ID
	logs = append(logs, model.LogEntry{ID: 121, Timestamp: noon.Format(layout), Message: "new"})
	d.reload()
	if got := d.logList()[d.sel["Logs"]].log.ID; got != want {
		t.Fatalf("selected log %d, want %d", got, want)
	}
}

func TestMouse(t *testing.T) {
	d := testDashboard(sample())
	find := func(s string) (x, y int) {
		t.Helper()
		for y, line := range strings.Split(shown(d, 120, 36), "\n") {
			if i := strings.Index(line, s); i >= 0 {
				return textWidth(line[:i]), y
			}
		}
		t.Fatalf("%q not on screen", s)
		return 0, 0
	}
	click := func(s string) { x, y := find(s); d.clickAt(x, y) }
	click("5 Trends")
	if d.view != "Trends" {
		t.Fatalf("clicked Trends, got %s", d.view)
	}
	click("1 Overview")
	click("m Month")
	if d.days != 30 {
		t.Fatal("clicked Month")
	}
	click("question 118")
	if d.open == nil || d.open.log.ID != 118 {
		t.Fatal("clicking a log on Overview did not open it")
	}
	d.back()
	click("question 117")
	if d.open != nil {
		t.Fatal("the first click only selects")
	}
	click("question 117")
	if d.open == nil || d.open.log.ID != 117 {
		t.Fatal("the second click opens")
	}
	click("? Help")
	click("Switch screen")
	if d.help {
		t.Fatal("a click did not close the help")
	}
}

func TestWatchersToCheck(t *testing.T) {
	d := testDashboard(sample())
	d.cfg.AutoRun = true
	state := []Watcher{{"Codex", true}, {"Aider", false}}
	d.env.Watchers = func() []Watcher { return state }
	d.checkWatchers()
	mustShow(t, d, "1 to check  Aider watcher stopped")
	if s := shown(d, 80, 24); !strings.Contains(s, "Aider watcher stopped") {
		t.Fatal("small screen hides the stopped watcher")
	}
	d.explainWatchers()
	mustShow(t, d, "atrack autostart install")
	state[1].Running = true
	d.checkWatchers()
	mustShow(t, d, "Nothing to check")
	d.cfg.Budget.Enabled, d.cfg.Budget.MaxMonthlyCost = true, 1
	mustShow(t, d, "budget is past the 0.80 alert")
}

// Every screen at every size draws without a panic, stays inside its frame
// and shows no broken number, with any logs.
func TestScreensFit(t *testing.T) {
	huge := sample()
	for i := range huge {
		huge[i].TokensIn, huge[i].Model = 2_000_000_000, "priced"
		huge[i].Workspace = "/w/" + strings.Repeat("very-long-project-name-", 6)
		huge[i].Tags = []string{strings.Repeat("long-tag-", 9)}
		huge[i].Files = []string{strings.Repeat("dir/", 40) + "file.go"}
	}
	for name, logs := range map[string][]model.LogEntry{
		"none": nil, "sample": sample(), "huge": huge,
		"broken": {{}, {Timestamp: "yesterday"}, {Timestamp: "2099-01-01 00:00:00", Message: "\x1b[2J\x00\n\nfuture"}, {Timestamp: "2026-12-25 11:00:00"}},
	} {
		for _, size := range [][2]int{{80, 24}, {100, 30}, {109, 60}, {110, 32}, {120, 24}, {120, 36}, {220, 70}, {40, 10}, {1, 1}} {
			d := testDashboard(logs)
			d.watchers = []Watcher{{"Codex", false}, {"Aider", true}}
			w, h := size[0], size[1]
			for i, view := range screens {
				for _, days := range []int{1, 7, 366} {
					d.goTo(view)
					d.days, d.custom = days, days == 366
					states := []func(){func() {}, func() { d.enter() }, func() { d.key("End") }, func() { d.help = true }, func() { d.help = false; d.key("p") }}
					for s, state := range states {
						state()
						got := shown(d, w, h)
						where := fmt.Sprintf("%s logs, %s %dx%d, %d days, state %d", name, view, w, h, days, s)
						if strings.Contains(got, "NaN") || strings.Contains(got, "Inf") || strings.Contains(got, "%!") {
							t.Fatalf("%s: broken number:\n%s", where, got)
						}
						rows := strings.Split(got, "\n")
						if i > 0 && w >= minW && h >= minH {
							for y, row := range rows[1 : h-1] {
								if last := []rune(row); !strings.ContainsRune("│┐┘", last[len(last)-1]) {
									t.Fatalf("%s: row %d leaves the frame:\n%s", where, y+1, got)
								}
							}
						}
					}
					d.picking = false
				}
			}
		}
	}
}

// SARA AM has one width everywhere, and nothing of the word is lost.
func TestThaiText(t *testing.T) {
	c := newCanvas(20, 1)
	if end := c.put(0, 0, "น้ำทำ", cFg); end != 4 {
		t.Fatalf("น้ำทำ takes %d columns, want 4", end)
	}
	if z := c.cells[0]; z.r != 'น' || string(z.comb) != "\u0e4d\u0e49" || c.cells[1].r != 'า' {
		t.Fatalf("cells = %q %q %q", z.r, string(z.comb), c.cells[1].r)
	}
	if got := cut("กำลังทดสอบ", 5); textWidth(got) > 5 || !strings.HasSuffix(got, "…") {
		t.Fatalf("cut = %q", got)
	}
	for _, line := range wrap(strings.Repeat("ทดสอบ", 30)+" ok\n\nend", 20) {
		if textWidth(line) > 20 {
			t.Fatalf("line %q is too wide", line)
		}
	}
	if got := wrap("one two three", 7); !reflect.DeepEqual(got, []string{"one two", "three"}) {
		t.Fatalf("wrap = %q", got)
	}
}

func TestNumbers(t *testing.T) {
	for got, want := range map[string]string{
		money(0): "0.00", money(0.001): "<0.01", money(12.345): "12.35", money(1234567): "1,234,567",
		short(999): "999", short(9949): "9.9K", short(9960): "10K", short(999600): "1.00M", short(2.5e9): "2.50B",
		change(150, 100): "↑ 50%", change(50, 100): "↓ 50%", change(1, 0): "new", change(0, 0): "0%", change(1e6, 1): "↑ >999%",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// The tview side: a frame reaches the terminal and keys reach the dashboard.
func TestRoot(t *testing.T) {
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()
	screen.SetSize(80, 24)
	r := &root{Box: tview.NewBox(), d: testDashboard(sample())}
	r.SetRect(0, 0, 80, 24)
	press := func(k tcell.Key, ch rune) { r.InputHandler()(tcell.NewEventKey(k, ch, tcell.ModNone), nil) }
	press(tcell.KeyRune, '2')
	press(tcell.KeyDown, 0)
	press(tcell.KeyPgDn, 0)
	if r.d.view != "Logs" || r.d.sel["Logs"] != 11 {
		t.Fatalf("view %s, row %d", r.d.view, r.d.sel["Logs"])
	}
	r.Draw(screen)
	screen.Show()
	cells, w, _ := screen.GetContents()
	var row string
	for _, c := range cells[w : 2*w] {
		row += string(c.Runes)
	}
	if !strings.HasPrefix(row, "┌─ Logs ─") {
		t.Fatalf("second row = %q", row)
	}
}
