// Package tui is the interactive dashboard: one screen drawn on a canvas of
// character cells (canvas.go), from totals worked out in data.go, with a
// function per screen in screens.go. This file holds the state and the keys.
package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/model"
	"github.com/alfaXphoori/AgentTrack/internal/storage"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Watcher is a background log watcher and whether it is running.
type Watcher struct {
	Name    string
	Running bool
}

// Env is what the dashboard needs from the rest of atrack.
type Env struct {
	// Config is shown and edited in place by Settings; Save writes it.
	Config *model.Config
	Save   func() error
	// Logs returns every logged entry; LogFiles the log files.
	Logs     func() []model.LogEntry
	LogFiles func() []string
	// Watchers returns the state of the background watchers.
	Watchers func() []Watcher
	// Export writes all logs in format ("md", "csv" or "json"); Clear deletes
	// them. Both may print; the last line is shown to the user.
	Export func(format string)
	Clear  func()
}

// screens in menu order: screen i is on key (i+1)%10, so the tenth is on 0.
var screens = []string{"Overview", "Logs", "Search", "Stats", "Trends", "Heatmap", "Cost", "Projects", "Tags", "Settings"}

// shortNames fit the menu on an 80-column terminal.
var shortNames = map[string]string{"Overview": "Over", "Search": "Find", "Trends": "Trend", "Heatmap": "Heat", "Projects": "Proj", "Settings": "Set"}

// metrics are the figures ← and → choose from on a screen.
var metrics = map[string][]metric{
	"Stats":   {mLogs, mIn, mOut, mTokens, mCost},
	"Trends":  {mLogs, mTokens, mCost},
	"Heatmap": {mLogs, mTokens, mCost},
}

// hasPeriod marks the screens that follow the chosen period.
var hasPeriod = map[string]bool{"Overview": true, "Stats": true, "Cost": true, "Projects": true, "Tags": true}

// What the keyboard is typing into.
const (
	typingNothing = iota
	typingSearch
	typingDays
	typingSetting
)

type question struct {
	text string
	yes  func()
}

type dashboard struct {
	env   Env
	cfg   *model.Config
	clock func() time.Time

	entries  []*entry // newest first
	now      time.Time
	files    string // logState of the entries
	loads    int
	watchers []Watcher
	ticks    int

	c       *canvas
	view    string
	days    int
	custom  bool   // days was typed, not picked
	project string // only this project; "" is all
	model   string // only this model on Logs; "" is all
	query   string

	focus  string // panel chosen on Overview
	sel    map[string]int
	metric map[string]int
	drill  string // project opened on Projects
	open   *entry // log opened in full
	scroll int

	typing  int
	buf     string
	help    bool
	picking bool // choosing the project
	ask     *question
	msg     string
	msgBad  bool
	msgAge  int

	found    []*entry
	foundFor string

	quit func()
}

func newDashboard(env Env) *dashboard {
	d := &dashboard{
		env: env, cfg: env.Config, clock: time.Now,
		view: "Overview", days: 7,
		sel: map[string]int{}, metric: map[string]int{},
		quit: func() {},
	}
	d.reload()
	d.checkWatchers()
	return d
}

// Run shows the dashboard until the user quits.
func Run(env Env) {
	d := newDashboard(env)
	app := tview.NewApplication()
	d.quit = app.Stop

	go func() {
		for range time.Tick(2 * time.Second) {
			app.QueueUpdateDraw(d.tick)
		}
	}()

	if err := app.SetRoot(&root{Box: tview.NewBox(), d: d}, true).EnableMouse(true).Run(); err != nil {
		panic(err)
	}
}

// root connects the dashboard to tview, which runs the terminal.
type root struct {
	*tview.Box
	d *dashboard
}

func (r *root) Draw(screen tcell.Screen) {
	x, y, w, h := r.GetRect()
	r.d.render(w, h).blit(screen, x, y, w, h)
}

func (r *root) InputHandler() func(*tcell.EventKey, func(tview.Primitive)) {
	return func(ev *tcell.EventKey, _ func(tview.Primitive)) { r.d.key(keyName(ev)) }
}

func (r *root) MouseHandler() func(tview.MouseAction, *tcell.EventMouse, func(tview.Primitive)) (bool, tview.Primitive) {
	return func(action tview.MouseAction, ev *tcell.EventMouse, _ func(tview.Primitive)) (bool, tview.Primitive) {
		x, y := ev.Position()
		switch action {
		case tview.MouseLeftClick:
			return r.d.clickAt(x, y), nil
		case tview.MouseScrollUp:
			r.d.key("Up")
			return true, nil
		case tview.MouseScrollDown:
			r.d.key("Down")
			return true, nil
		}
		return false, nil
	}
}

func keyName(ev *tcell.EventKey) string {
	switch ev.Key() {
	case tcell.KeyRune:
		if ev.Modifiers()&tcell.ModAlt != 0 {
			return ""
		}
		return string(ev.Rune())
	case tcell.KeyEnter:
		return "Enter"
	case tcell.KeyEscape:
		return "Esc"
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		return "Backspace"
	case tcell.KeyTab:
		return "Tab"
	case tcell.KeyBacktab:
		return "BackTab"
	case tcell.KeyUp, tcell.KeyDown, tcell.KeyLeft, tcell.KeyRight,
		tcell.KeyPgUp, tcell.KeyPgDn, tcell.KeyHome, tcell.KeyEnd:
		return tcell.KeyNames[ev.Key()]
	}
	return ""
}

// ---- data ----

// tick runs every two seconds: it reads the logs again when they changed.
func (d *dashboard) tick() {
	if d.msg != "" {
		if d.msgAge++; d.msgAge > 2 {
			d.msg = ""
		}
	}
	if d.ticks++; d.ticks%5 == 0 {
		d.checkWatchers()
	}
	now := d.clock().In(d.cfg.Location())
	if dayNumber(now) != dayNumber(d.now) || d.logState() != d.files {
		d.reload()
	}
	d.now = now
}

// reload reads the logs and keeps the selected ones selected.
func (d *dashboard) reload() {
	held := map[string]*entry{}
	for name, list := range d.logLists() {
		if es := list(); d.sel[name] > 0 && d.sel[name] < len(es) {
			held[name] = es[d.sel[name]]
		}
	}
	d.files = d.logState()
	d.load()
	d.loads++
	lists := d.logLists()
	for name, old := range held {
		if i := slices.IndexFunc(lists[name](), func(e *entry) bool {
			return e.log.ID == old.log.ID && e.log.Timestamp == old.log.Timestamp
		}); i >= 0 {
			d.sel[name] = i
		}
	}
}

func (d *dashboard) checkWatchers() {
	if d.env.Watchers != nil {
		d.watchers = d.env.Watchers()
	}
}

func (d *dashboard) entryModel(e model.LogEntry) string {
	return storage.EntryModel(e, d.cfg.DefaultModel)
}

func (d *dashboard) filter() storage.Filter {
	return storage.Filter{DefaultModel: d.cfg.DefaultModel, Loc: d.cfg.Location()}
}

func (d *dashboard) parseTimestamp(value string) (time.Time, error) {
	return time.ParseInLocation("2006-01-02 15:04:05", value, d.cfg.Location())
}

// logLists are the lists of logs with a selection, by selection name.
func (d *dashboard) logLists() map[string]func() []*entry {
	return map[string]func() []*entry{"Logs": d.logList, "Search": d.results, "latest": d.current}
}

// logList is what Logs shows.
func (d *dashboard) logList() []*entry {
	if d.model == "" {
		return d.scope()
	}
	return where(d.scope(), func(e *entry) bool { return e.model == d.model })
}

// results is what Search shows. Matching reads every answer, so it is done
// once per query and load.
func (d *dashboard) results() []*entry {
	q := d.query
	if d.typing == typingSearch {
		q = d.buf
	}
	if q = strings.TrimSpace(q); q == "" {
		return nil
	}
	if key := fmt.Sprintf("%d\x00%s\x00%s", d.loads, d.project, q); key != d.foundFor {
		d.foundFor = key
		d.found = where(d.scope(), func(e *entry) bool { return d.matches(e, q) })
	}
	return d.found
}

// drilled is the opened project's logs in the period.
func (d *dashboard) drilled() []*entry {
	return where(d.current(), func(e *entry) bool { return e.project == d.drill })
}

// ---- actions ----

func (d *dashboard) say(msg string)  { d.msg, d.msgBad, d.msgAge = msg, false, 0 }
func (d *dashboard) warn(msg string) { d.msg, d.msgBad, d.msgAge = msg, true, 0 }

func (d *dashboard) goTo(view string) {
	d.view, d.focus, d.drill, d.open = view, "", "", nil
	d.typing, d.help, d.picking, d.ask = typingNothing, false, false, nil
}

func (d *dashboard) startSearch() {
	d.goTo("Search")
	d.typing, d.buf = typingSearch, d.query
}

func (d *dashboard) setPeriod(days int, custom bool) { d.days, d.custom = days, custom }

func (d *dashboard) openEntry(e *entry) {
	if e != nil {
		d.open, d.scroll = e, 0
	}
}

// panels of the Overview in ← → order.
func (d *dashboard) panels() []string {
	if d.wideOverview() {
		return []string{"cost", "budget", "tokens", "models", "logs", "watchers", "projects", "tags"}
	}
	return []string{"cost", "budget", "tokens", "models", "logs"}
}

// opens is the screen each panel leads to.
var opens = map[string]string{"cost": "Cost", "budget": "Cost", "tokens": "Stats", "models": "Stats", "logs": "Logs", "projects": "Projects", "tags": "Tags"}

// openPanel opens a panel's screen; row is the chosen log or project.
func (d *dashboard) openPanel(id string, row int) {
	if id == "watchers" {
		d.explainWatchers()
		return
	}
	es := d.current()
	d.goTo(opens[id])
	switch id {
	case "logs":
		d.model = ""
		if row >= 0 && row < len(es) {
			d.sel["Logs"] = max(0, slices.Index(d.logList(), es[row]))
			d.openEntry(es[row])
		}
	case "projects":
		if ps := byProject(es); row >= 0 && row < len(ps) {
			d.sel["Projects"], d.drill, d.sel["files"] = row, ps[row].name, 0
		}
	}
}

func (d *dashboard) stoppedWatchers() []string {
	var names []string
	for _, w := range d.watchers {
		if !w.Running {
			names = append(names, w.Name)
		}
	}
	return names
}

func (d *dashboard) explainWatchers() {
	switch {
	case len(d.watchers) == 0:
		d.say("The state of the watchers is not known")
	case len(d.stoppedWatchers()) == 0:
		d.say("Every watcher is running")
	case !d.cfg.AutoRun:
		d.warn("Watchers are switched off. Turn on Run watchers in Settings")
	default:
		d.warn("To start the watchers again, run: atrack autostart install")
	}
}

// projectChoices is what p offers: all projects, then each one.
func (d *dashboard) projectChoices() []group {
	return append([]group{{name: "", es: d.entries, cost: cost(d.entries), priced: true}}, byProject(d.entries)...)
}

func (d *dashboard) pickProject(name string) {
	d.picking, d.project, d.model, d.drill, d.open, d.focus = false, name, "", "", nil, ""
	for k := range d.sel {
		if k != "Settings" {
			delete(d.sel, k)
		}
	}
	if name == "" {
		d.say("Showing all projects")
	} else {
		d.say("Showing " + name + " only")
	}
}

// list is the number of rows ↑ ↓ move through on the screen, and the name
// its selection is kept under.
func (d *dashboard) list() (name string, rows int) {
	switch d.view {
	case "Overview":
		if d.focus == "projects" {
			return "top", len(byProject(d.current()))
		}
		return "latest", len(d.current())
	case "Logs":
		return "Logs", len(d.logList())
	case "Search":
		return "Search", len(d.results())
	case "Projects":
		if d.drill != "" {
			return "files", len(byFile(d.drilled()))
		}
		return "Projects", len(byProject(d.current()))
	case "Tags":
		return "Tags", len(byTag(d.current()))
	case "Settings":
		return "Settings", len(d.settings())
	}
	return "", 0
}

// selected is the chosen row of a list with n rows, -1 when it is empty.
func (d *dashboard) selected(name string, n int) int { return min(d.sel[name], n-1) }

// moves is how far a key moves in a list; the ends are clamped later.
var moves = map[string]int{"Up": -1, "Down": 1, "PgUp": -10, "PgDn": 10, "Home": -1 << 30, "End": 1 << 30}

// enter opens the selected row.
func (d *dashboard) enter() {
	name, n := d.list()
	i := d.selected(name, n)
	if i < 0 {
		return
	}
	switch name {
	case "Logs":
		d.openEntry(d.logList()[i])
	case "Search":
		d.openEntry(d.results()[i])
	case "Projects":
		d.drill, d.sel["files"] = byProject(d.current())[i].name, 0
	case "Settings":
		d.change(d.settings()[i])
	}
}

// clickRow selects a row, and opens it when it was selected already.
func (d *dashboard) clickRow(name string, i int) {
	again := d.sel[name] == i
	d.sel[name] = i
	if again {
		d.enter()
	}
}

func (d *dashboard) back() {
	switch {
	case d.open != nil:
		d.open = nil
	case d.drill != "":
		d.drill = ""
	case d.focus != "":
		d.focus = ""
	case d.view == "Search" && d.query != "":
		d.query = ""
	case d.view != "Overview":
		d.goTo("Overview")
	case d.project != "":
		d.pickProject("")
	}
}

func (d *dashboard) clickAt(x, y int) bool {
	if d.c == nil {
		return false
	}
	if d.ask != nil { // only y clears; a stray click must not
		d.ask = nil
		return true
	}
	return d.c.clickAt(x, y)
}

// ---- keys ----

func (d *dashboard) key(k string) {
	if k == "" {
		return
	}
	if d.ask != nil {
		q := d.ask
		d.ask = nil
		if k == "y" {
			q.yes()
		} else {
			d.say("Nothing was changed")
		}
		return
	}
	if d.typing != typingNothing {
		d.typeKey(k)
		return
	}
	d.msg = ""
	if d.help {
		d.help = false
		return
	}
	if d.picking {
		d.pickKey(k)
		return
	}

	if len(k) == 1 && k[0] >= '0' && k[0] <= '9' {
		d.goTo(screens[(int(k[0]-'0')+9)%10])
		return
	}
	switch k {
	case "?":
		d.help = true
		return
	case "p":
		d.picking = true
		d.sel["pick"] = max(0, slices.IndexFunc(d.projectChoices(), func(g group) bool { return g.name == d.project }))
		return
	case "/":
		d.startSearch()
		return
	case "q":
		d.quit()
		return
	case "Esc", "Backspace":
		d.back()
		return
	}
	if d.open != nil {
		if by, ok := moves[k]; ok {
			d.scroll = max(0, d.scroll+by) // drawing stops it at the end
		} else if k == "Enter" {
			d.open = nil
		}
		return
	}
	if hasPeriod[d.view] {
		if days := map[string]int{"t": 1, "w": 7, "m": 30}[k]; days > 0 {
			d.setPeriod(days, false)
			return
		}
		if k == "c" {
			d.typing, d.buf = typingDays, ""
			return
		}
	}
	if d.view == "Overview" && d.overviewKey(k) {
		return
	}
	if by, ok := moves[k]; ok {
		if name, n := d.list(); n > 0 {
			d.sel[name] = max(0, min(n-1, d.selected(name, n)+by))
		}
		return
	}
	switch k {
	case "Left", "Right":
		step := 1
		if k == "Left" {
			step = -1
		}
		if ms := metrics[d.view]; ms != nil {
			d.metric[d.view] = (d.metric[d.view] + step + len(ms)) % len(ms)
		} else if d.view == "Logs" {
			d.nextModel(step)
		}
	case "Enter":
		d.enter()
	}
}

func (d *dashboard) overviewKey(k string) bool {
	ps := d.panels()
	i := slices.Index(ps, d.focus)
	switch k {
	case "Right", "Tab":
		d.focus = ps[(i+1)%len(ps)]
	case "Left", "BackTab":
		if i < 0 {
			i = 0
		}
		d.focus = ps[(i+len(ps)-1)%len(ps)]
	case "Up", "Down":
		if d.focus == "logs" || d.focus == "projects" {
			return false
		}
		d.focus, d.sel["latest"] = "logs", 0
	case "Enter":
		if d.focus != "" {
			row := -1
			if d.focus == "logs" || d.focus == "projects" {
				name, n := d.list()
				row = d.selected(name, n)
			}
			d.openPanel(d.focus, row)
		}
	default:
		return false
	}
	return true
}

func (d *dashboard) nextModel(step int) {
	names := []string{""}
	for _, g := range byModel(d.scope()) {
		names = append(names, g.name)
	}
	i := max(0, slices.Index(names, d.model))
	d.model, d.sel["Logs"] = names[(i+step+len(names))%len(names)], 0
}

func (d *dashboard) pickKey(k string) {
	choices := d.projectChoices()
	i := d.selected("pick", len(choices))
	switch k {
	case "Enter":
		d.pickProject(choices[i].name)
	case "Esc", "Backspace", "p", "q":
		d.picking = false
	default:
		d.sel["pick"] = max(0, min(len(choices)-1, i+moves[k]))
	}
}

// typeKey handles a key while text is being typed.
func (d *dashboard) typeKey(k string) {
	limit := map[int]int{typingDays: 3, typingSearch: 60, typingSetting: 40}[d.typing]
	switch k {
	case "Esc":
		d.typing = typingNothing
	case "Enter":
		d.commit()
	case "Backspace":
		if rs := []rune(d.buf); len(rs) > 0 {
			d.buf = string(rs[:len(rs)-1])
		}
	default:
		rs := []rune(k)
		if len(rs) != 1 || len([]rune(d.buf)) >= limit || d.typing == typingDays && (rs[0] < '0' || rs[0] > '9') {
			return
		}
		d.buf += k
	}
	if d.typing == typingSearch {
		d.sel["Search"] = 0
	}
}

func (d *dashboard) commit() {
	kind, s := d.typing, strings.TrimSpace(d.buf)
	d.typing = typingNothing
	switch kind {
	case typingSearch:
		d.query = s
	case typingDays:
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 366 {
			d.warn("Choose from 1 to 366 days")
			return
		}
		d.setPeriod(n, n != 1 && n != 7 && n != 30)
	case typingSetting:
		items := d.settings()
		it := items[d.selected("Settings", len(items))]
		if msg := it.set(s); msg != "" {
			d.warn(msg)
			return
		}
		d.save(it.name + " saved")
	}
}
