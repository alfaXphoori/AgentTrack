package tui

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/storage"
	"github.com/gdamore/tcell/v2"
)

// The layouts are made for at least 80 columns and 24 rows; on a smaller
// terminal the edges are cut off and the last row says so.
const (
	minW = 80
	minH = 24
)

// render draws the whole dashboard for a terminal of w by h cells.
func (d *dashboard) render(w, h int) *canvas {
	c := newCanvas(max(w, minW), max(h, minH))
	d.c = c
	d.menu()
	if d.view == "Overview" && d.open == nil {
		if d.wideOverview() {
			d.overviewWide()
		} else {
			d.overviewCompact()
		}
	} else {
		d.boxed()
	}
	d.footer()
	if d.help {
		d.helpBox()
	}
	if d.picking {
		d.pickBox()
	}
	if w < minW || h < minH {
		c.fill(0, h-1, c.w, 1, cBg)
		c.put(0, h-1, fmt.Sprintf("Window is %dx%d, the dashboard needs %dx%d", w, h, minW, minH), cBad, style{w: max(1, w), bold: true})
	}
	return c
}

func (d *dashboard) wideOverview() bool { return d.c != nil && d.c.w >= 110 && d.c.h >= 32 }

func (d *dashboard) menu() {
	c, full := d.c, d.c.w >= 110
	c.fill(0, 0, c.w, 1, cSide)
	x := 1
	if full {
		x = c.put(1, 0, "AgentTrack", cFg, style{bold: true}) + 2
	}
	for i, view := range screens {
		on, label, pad := view == d.view, view, ""
		if !full && shortNames[view] != "" {
			label = shortNames[view]
		}
		if on || full {
			pad = " "
		}
		keyCol, nameCol, st := cDim, cFg, style{}
		if on {
			keyCol, nameCol, st = cBg, cBg, style{bold: true, bg: cBlue}
		}
		start := x
		x = c.put(x, 0, fmt.Sprintf("%s%d ", pad, (i+1)%10), keyCol, st)
		x = c.put(x, 0, label+pad, nameCol, st)
		c.click(start, 0, x-start, 1, func() { d.goTo(view) })
		if !full {
			x++
		}
	}
}

// box draws a panel. A panel with an id can be chosen and opened.
func (d *dashboard) box(x, y, w, h int, title string, col tcell.Color, id string) {
	c := d.c
	on := id != "" && d.focus == id
	line, st := cLine, style{bold: true}
	if on {
		line, col, st = cBlue, cBg, style{bold: true, bg: cBlue}
	}
	c.frame(x, y, w, h, line)
	c.put(x+2, y, " "+cut(title, w-6)+" ", col, st)
	if on {
		hint := " Enter opens " + opens[id] + " "
		if id == "watchers" {
			hint = " Enter: how to start "
		}
		c.put(x+w-2-textWidth(hint), y+h-1, hint, cBlue, style{bold: true})
	}
	if id != "" {
		c.click(x, y, w, h, func() { d.openPanel(id, -1) })
	}
}

// periods draws the period buttons, ending at column right.
func (d *dashboard) periods(right, y int) {
	custom := "Custom"
	if d.custom {
		custom = plural(d.days, "day")
	}
	type choice struct {
		key, label string
		on         bool
	}
	cs := []choice{
		{"t", "Today", d.days == 1 && !d.custom}, {"w", "Week", d.days == 7 && !d.custom},
		{"m", "Month", d.days == 30 && !d.custom}, {"c", custom, d.custom},
	}
	x := right
	for _, k := range cs {
		x -= textWidth(k.label) + 4
	}
	for _, k := range cs {
		keyCol, col, bg := cBlue, cFg, cBg
		if k.on {
			keyCol, col, bg = cBg, cBg, cBlue
		}
		do := func() { d.key(k.key) }
		x = d.c.put(x, y, " "+k.key, keyCol, style{bold: true, bg: bg, do: do})
		x = d.c.put(x, y, " "+k.label+" ", col, style{bold: true, bg: bg, do: do})
	}
}

// dates writes the dates of the period, or the number of days being typed.
func (d *dashboard) dates(x, y int) int {
	if d.typing == typingDays {
		x = d.c.put(x, y, "Last ", cDim)
		x = d.c.put(x, y, d.buf, cFg, style{bold: true})
		x = d.c.put(x, y, "█", cBlue)
		return d.c.put(x, y, " days, Enter", cDim)
	}
	if d.days == 1 {
		return d.c.put(x, y, d.now.Format("2 Jan 2006"), cDim)
	}
	return d.c.put(x, y, d.dayAt(d.days-1).Format("2 Jan")+" – "+d.now.Format("2 Jan"), cDim)
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return count(float64(n)) + " " + word + "s"
}

func (d *dashboard) periodName() string {
	if d.days == 1 {
		return "today"
	}
	return "last " + plural(d.days, "day")
}

// boxed draws every screen but the Overview, and an opened log, in one frame.
func (d *dashboard) boxed() {
	c := d.c
	title := d.view
	if d.open != nil {
		title = "Log"
	}
	d.box(0, 1, c.w, c.h-2, title, cBlue, "")
	x := textWidth(title) + 4
	if d.open == nil {
		if hasPeriod[d.view] {
			x = c.put(x, 1, " ", cDim)
			x = d.dates(x, 1)
			x = c.put(x, 1, " ", cDim)
			d.periods(c.w-2, 1)
		}
		if d.project != "" && d.typing != typingDays && c.w >= 110 {
			c.put(x, 1, " in "+cut(d.project, 30)+" ", cBlue, style{bold: true})
		}
	}
	margin := 2
	if c.w >= 110 {
		margin = 3
	}
	y, w, h := 3, c.w-2*margin, c.h-5
	c.bottom = c.h - 2
	draw := map[string]func(x, y, w, h int){
		"Logs": d.logsScreen, "Search": d.searchScreen, "Stats": d.statsScreen, "Trends": d.trendsScreen,
		"Heatmap": d.heatmapScreen, "Cost": d.costScreen, "Projects": d.projectsScreen, "Tags": d.tagsScreen,
		"Settings": d.settingsScreen,
	}[d.view]
	if d.open != nil {
		draw = d.openScreen
	}
	draw(margin, y, w, h)
	c.bottom = c.h
}

// roomy says whether a screen area has space for the wide layout.
func roomy(w, h int) bool { return w > 90 && h >= 27 }

// ---- overview ----

func (d *dashboard) overviewWide() {
	c, W, H := d.c, d.c.w, d.c.h
	now, before := d.current(), d.previous()
	costNow, costBefore := cost(now), cost(before)

	h1 := 15 + max(0, H-36)/2
	cw := W * 74 / 120
	d.box(0, 1, cw, h1, "Cost "+d.periodName(), cBlue, "cost")
	d.periods(cw-1, 1)
	figure := money(costNow)
	bw := bigWidth(figure)
	if bw == 0 || bw > cw/2 {
		bw = c.put(3, 5, figure+" "+d.cfg.Pricing.Currency, cFg, style{bold: true}) - 3
	} else {
		c.big(3, 3, figure)
	}
	x := c.put(3, 9, change(costNow, costBefore)+" ", cFg, style{bold: true})
	c.put(x, 9, "from "+money(costBefore), cDim)
	c.put(3, 11, "All time", cDim)
	c.put(3, 12, money(cost(d.scope()))+" "+d.cfg.Pricing.Currency, cFg, style{bold: true})
	d.dates(3, 14)
	cx := max(41, bw+6)
	c.chart(cx, 2, cw-cx-2, h1-2, d.costBuckets(cw-cx-2), money)

	rx, rw := cw, W-cw
	d.box(rx, 1, rw, 6, "Budget, "+d.now.Month().String(), cOk, "budget")
	label := d.cfg.Pricing.Currency
	if d.project != "" {
		label += ", all projects"
	}
	d.budget(rx+2, 3, rw-4, label)
	th := h1 - 6
	d.box(rx, 7, rw, th, "Tokens and logs", cGold, "tokens")
	d.figures(rx+2, 8, rw-4, now, before)
	perDay := d.daily(rw-4, one)
	most := slices.Max(perDay)
	for i, v := range perDay {
		c.column(rx+2+rw-5-i, 12, th-7, 1, v/max(1, most), cGold)
	}
	c.put(rx+2, 7+th-2, fmt.Sprintf("Logs a day, last %d days", rw-4), cDim, style{w: rw - 4})

	y := h1 + 1
	h := H - 2 - y
	lw, mh := W/3, h/2
	d.box(0, y, lw, mh, "Models", cBlue, "models")
	d.bars(2, y+1, lw-4, mh-2, byModel(now), modelLabel, cBlue, -1, nil)
	ph := h - mh
	d.box(0, y+mh, lw, ph, "Projects", cOk, "projects")
	projects := byProject(now)
	rows := ph - 2
	if rows >= 7 && len(projects) > 0 {
		rows -= 3
		c.put(2, y+h-3, "Most used", cDim)
		most := slices.MaxFunc(projects, func(a, b group) int { return len(a.es) - len(b.es) })
		c.put(12, y+h-3, most.name, cFg, style{w: lw - 14})
		c.put(2, y+h-2, "Last log", cDim)
		c.put(12, y+h-2, hhmm(now[0].at)+" in "+now[0].project, cFg, style{w: lw - 14})
	}
	sel := -1
	if d.focus == "projects" {
		sel = d.selected("top", len(projects))
	}
	d.bars(2, y+mh+1, lw-4, rows, projects, nil, cOk, sel, func(i int) { d.openPanel("projects", i) })

	side := min(34, W*26/120)
	d.latest(lw, y, W-lw-side, h, now)

	wh := max(8, mh)
	d.box(W-side, y, side, wh, "Watchers", cOk, "watchers")
	if len(d.watchers) == 0 {
		c.put(W-side+2, y+1, "Not known", cDim)
	}
	for i, w := range d.watchers {
		mark, col, yy := "●", cOk, y+1+i
		if !w.Running {
			mark, col = "○", cBad
			c.put(W-9, yy, "stopped", cBad, style{bold: true})
		}
		c.put(W-side+2, yy, mark, col)
		c.put(W-side+4, yy, w.Name, cFg)
	}
	d.box(W-side, y+wh, side, h-wh, "Tags", cGold, "tags")
	tags := byTag(now)
	if len(tags) == 0 {
		c.put(W-side+2, y+wh+1, "No tags", cDim)
	}
	for i, g := range tags[:min(len(tags), h-wh-2)] {
		yy := y + wh + 1 + i
		c.put(W-side+2, yy, g.name, cFg, style{w: side - 17})
		c.thinBar(W-14, yy, 7, rankLogs(g)/rankLogs(tags[0]), cGold)
		c.put(W-7, yy, short(rankLogs(g)), cFg, style{w: 5, right: true})
	}
	d.toCheck(1, H-2)
}

func (d *dashboard) overviewCompact() {
	c, W, H := d.c, d.c.w, d.c.h
	now, before := d.current(), d.previous()
	costNow, costBefore := cost(now), cost(before)

	cw := W * 48 / 80
	d.box(0, 1, cw, 11, "Cost", cBlue, "cost")
	d.periods(cw-1, 1)
	if figure := money(costNow); bigWidth(figure) == 0 || bigWidth(figure) > cw-6 {
		c.put(3, 4, figure+" "+d.cfg.Pricing.Currency, cFg, style{bold: true})
	} else {
		c.big(3, 2, figure)
	}
	if d.typing == typingDays {
		d.dates(3, 8)
	} else {
		x := c.put(3, 8, change(costNow, costBefore)+" ", cFg, style{bold: true})
		c.put(x, 8, "from "+money(costBefore), cDim)
	}
	bs := d.costBuckets(cw - 5)
	top := 0.0
	for _, b := range bs {
		top = max(top, b.v)
	}
	slot := max(1, (cw-5)/len(bs))
	for i, b := range bs {
		if top > 0 {
			c.column(3+i*slot, 9, 2, max(1, slot-1), b.v/top, cBlue)
		}
	}

	rw := W - cw
	d.box(cw, 1, rw, 5, "Budget, "+d.now.Month().String(), cOk, "budget")
	label := d.cfg.Pricing.Currency
	if d.project != "" {
		label = "All"
	}
	d.budget(cw+2, 2, rw-4, label)
	d.box(cw, 6, rw, 6, "Tokens and logs", cGold, "tokens")
	d.figures(cw+2, 7, rw-4, now, before)

	y, h, lw := 12, H-1-12, W*32/80
	d.box(0, y, lw, h, "Models", cBlue, "models")
	pr := (h - 3) * 3 / 8
	mr := h - 3 - pr
	d.bars(2, y+1, lw-4, mr, byModel(now), modelLabel, cBlue, -1, nil)
	c.put(2, y+1+mr, "Projects", cOk, style{bold: true})
	d.bars(2, y+2+mr, lw-4, pr, byProject(now), nil, cOk, -1, func(i int) { d.openPanel("projects", i) })
	d.latest(lw, y, W-lw, h, now)
	if d.focus != "logs" {
		if t := d.stoppedText(); t != "" {
			c.put(lw+2, y+h-1, " "+t+" ", cBad, style{bold: true, do: d.explainWatchers})
		}
	}
}

// bars lists groups with a bar and their cost.
func (d *dashboard) bars(x, y, w, rows int, gs []group, label func(string) string, col tcell.Color, sel int, onClick func(int)) {
	if len(gs) == 0 {
		d.c.put(x, y, "None", cDim)
		return
	}
	bw := max(4, min(16, w-24))
	nw := w - bw - 9
	top := max(0, min(sel-rows/2, len(gs)-rows))
	for i := range min(rows, len(gs)) {
		g, yy, on := gs[top+i], y+i, top+i == sel
		if on {
			d.c.fill(x-1, yy, w+2, 1, cSel)
		}
		name := g.name
		if label != nil {
			name = label(name)
		}
		d.c.put(x, yy, name, cFg, style{w: nw, bold: on})
		if gs[0].cost > 0 {
			d.c.thinBar(x+nw+1, yy, bw, g.cost/gs[0].cost, col)
		}
		d.c.put(x+w-7, yy, g.money(), cFg, style{w: 7, right: true})
		if onClick != nil {
			d.c.click(x-1, yy, w+2, 1, func() { onClick(top + i) })
		}
	}
}

func (d *dashboard) latest(x, y, w, h int, es []*entry) {
	c := d.c
	d.box(x, y, w, h, "Latest logs", cGold, "logs")
	if len(es) == 0 {
		c.put(x+2, y+1, "No logs in this period", cDim)
	}
	sel, top, rows := -1, 0, h-2
	if d.focus == "logs" {
		sel = d.selected("latest", len(es))
		top = max(0, sel-rows+1)
	}
	for i := range min(rows, len(es)-top) {
		e, yy := es[top+i], y+1+i
		if top+i == sel {
			c.fill(x+1, yy, w-2, 1, cSel)
		}
		when := hhmm(e.at)
		if e.ago > 0 {
			when = e.at.Format("2 Jan")
		}
		c.put(x+2, yy, when, cDim)
		c.put(x+9, yy, e.prompt, cFg, style{w: w - 18})
		c.put(x+w-8, yy, e.money(), cGold, style{w: 6, right: true})
		c.click(x+1, yy, w-2, 1, func() { d.openPanel("logs", top+i) })
	}
}

// figures compares tokens and logs with the period before.
func (d *dashboard) figures(x, y, w int, now, before []*entry) {
	c, both, right := d.c, w >= 34, style{w: 8, right: true}
	nx := x + w - 17
	if both {
		nx = x + w - 26
		c.put(x+w-17, y, "Before", cDim, right)
	}
	c.put(nx, y, "Now", cDim, right)
	c.put(x+w-8, y, "Change", cDim, right)
	for i, m := range []metric{mIn, mOut, mLogs} {
		a, b, yy := total(now, m.of), total(before, m.of), y+1+i
		c.put(x, yy, m.name, cFg)
		c.put(nx, yy, m.format(a), cFg, style{w: 8, right: true, bold: true})
		if both {
			c.put(x+w-17, yy, m.format(b), cDim, right)
		}
		c.put(x+w-8, yy, change(a, b), cFg, right)
	}
}

// budget draws this month's spending in three rows.
func (d *dashboard) budget(x, y, w int, label string) {
	c, b := d.c, d.budgetState()
	c.put(x, y, label, cFg)
	if b.limit <= 0 {
		c.put(x, y+1, money(b.spent)+" this month", cFg, style{bold: true, w: w})
		c.put(x, y+2, "No budget set", cDim)
		return
	}
	part := b.spent / b.limit
	right := fmt.Sprintf("%s of %s, %s%%", money(b.spent), money(b.limit), count(math.Round(part*100)))
	c.put(x+w-textWidth(right), y, right, cFg, style{bold: true})
	col := cBlue
	if part >= 1 {
		col = cBad
	}
	c.fill(x, y+1, w, 1, cLine)
	c.fullBar(x, y+1, w, part, col)
	if at := d.cfg.Budget.AlertThreshold; part < at && at > 0 && at < 1 {
		c.put(x+min(w-1, int(at*float64(w)+0.5)), y+1, "│", cBad, style{bold: true})
	}
	long := w >= 60
	switch {
	case !d.cfg.Budget.Enabled:
		c.put(x, y+2, "Alerts are off", cDim)
	case b.spent >= b.alert:
		c.put(x, y+2, "Passed the "+money(b.alert)+" alert", cBad, style{bold: true})
	case b.alertDay <= b.days:
		q := x
		if long {
			q = c.put(q, y+2, "On pace for "+money(b.pace)+", reaches ", cDim)
		} else {
			q = c.put(q, y+2, "Reaches ", cDim)
		}
		q = c.put(q, y+2, money(b.alert)+" alert", cBad)
		c.put(q, y+2, fmt.Sprintf(" %d %s", b.alertDay, b.month[:3]), cDim)
	case long:
		c.put(x, y+2, "On pace for "+money(b.pace)+", under the alert", cDim)
	default:
		c.put(x, y+2, "Under the "+money(b.alert)+" alert", cDim)
	}
}

func (d *dashboard) stoppedText() string {
	switch s := d.stoppedWatchers(); len(s) {
	case 0:
		return ""
	case 1:
		return s[0] + " watcher stopped"
	case len(d.watchers):
		return "No watcher is running"
	default:
		return fmt.Sprintf("%d watchers stopped", len(s))
	}
}

// toCheck is the line of things that need the user.
func (d *dashboard) toCheck(x, y int) {
	type item struct {
		text string
		do   func()
	}
	var items []item
	if t := d.stoppedText(); t != "" {
		items = append(items, item{t, d.explainWatchers})
	}
	if b := d.budgetState(); d.cfg.Budget.Enabled && b.limit > 0 {
		open := func() { d.openPanel("budget", -1) }
		if b.spent >= b.alert {
			items = append(items, item{"budget is past the " + money(b.alert) + " alert", open})
		} else if b.alertDay <= b.days {
			items = append(items, item{fmt.Sprintf("budget reaches the %s alert on %d %s", money(b.alert), b.alertDay, b.month[:3]), open})
		}
	}
	if len(items) == 0 {
		d.c.put(x, y, "Nothing to check", cDim)
		return
	}
	x = d.c.put(x, y, fmt.Sprintf("%d to check", len(items)), cBad, style{bold: true}) + 2
	for i, it := range items {
		if i > 0 {
			x = d.c.put(x, y, ", ", cDim)
		}
		x = d.c.put(x, y, it.text, cFg, style{do: it.do})
	}
}

// costBuckets splits the period's cost over at most limit bars: two-hour
// steps for today, otherwise days or, for long periods, groups of days.
func (d *dashboard) costBuckets(limit int) []bucket {
	if d.days == 1 {
		bs := make([]bucket, 12)
		for i := range bs {
			bs[i] = bucket{label: fmt.Sprintf("%02d:00", i*2), now: i == d.now.Hour()/2}
		}
		for _, e := range d.current() {
			bs[e.at.Hour()/2].v += e.cost
		}
		return bs
	}
	size := 1
	for (d.days+size-1)/size > max(1, limit) {
		if size == 1 {
			size = 7
		} else {
			size += 7
		}
	}
	n := (d.days + size - 1) / size
	perDay := d.daily(d.days, costOf)
	bs := make([]bucket, n)
	for i := range bs {
		k := n - 1 - i
		first := d.dayAt(k*size + size - 1)
		b := bucket{label: first.Format("2 Jan"), now: k == 0}
		if size == 1 && n <= 8 {
			b.label = first.Format("Mon 2")
			if k == 0 {
				b.label = "Today"
			}
		}
		for _, v := range perDay[k*size : min(len(perDay), (k+1)*size)] {
			b.v += v
		}
		bs[i] = b
	}
	return bs
}

// ---- lists of logs ----

func (d *dashboard) entryList(x, y, w, h int, es []*entry, sel int, name, mark string) {
	c, wide := d.c, w > 90
	cols := []col{{title: "Time", w: 12, fg: cDim}, {title: "Prompt"}, {title: d.cfg.Pricing.Currency, w: 6, right: true}}
	if wide {
		cols = []col{{title: "Time", w: 12, fg: cDim}, {title: "Model", w: 20, fg: cDim}, {title: "Prompt"},
			{title: "Tokens", w: 7, right: true, fg: cDim}, {title: d.cfg.Pricing.Currency, w: 7, right: true}}
	}
	mark = strings.ToLower(mark)
	var onClick func(int)
	if name != "" {
		onClick = func(i int) { d.clickRow(name, i) }
	}
	c.table(x, y, w, h, cols, len(es), func(i int) []val {
		e := es[i]
		prompt := val{draw: func(q, yy, pw int) {
			s := cut(e.prompt, pw)
			c.put(q, yy, s, cFg)
			// Matching lengths mean lower-casing kept every byte in place.
			if low := strings.ToLower(s); mark != "" && len(low) == len(s) {
				if at := strings.Index(low, mark); at >= 0 {
					c.put(q+textWidth(s[:at]), yy, s[at:at+len(mark)], cBlue, style{bold: true})
				}
			}
		}}
		if wide {
			return []val{text(d.when(e)), text(modelLabel(e.model)), prompt, text(short(tokensOf(e))), text(e.money())}
		}
		return []val{text(d.when(e)), prompt, text(e.money())}
	}, sel, onClick)
}

// summary shows the selected log below a list.
func (d *dashboard) summary(x, y, w int, e *entry) {
	c := d.c
	pair := func(x, y, w int, k, v string) {
		q := c.put(x, y, k+" ", cDim)
		c.put(q, y, v, cFg, style{w: max(1, w-(q-x))})
	}
	second, third := x+w*27/100, x+w*62/100
	c.put(x, y, e.prompt, cFg, style{w: w, bold: true})
	pair(x, y+1, second-x-1, "When", d.when(e))
	pair(second, y+1, third-second-1, "Took", took(e))
	pair(third, y+1, x+w-third, "Project", e.project)
	pair(x, y+2, second-x-1, "Model", modelLabel(e.model))
	pair(second, y+2, third-second-1, "Tokens", short(tokensIn(e))+" in, "+short(tokensOut(e))+" out")
	pair(third, y+2, x+w-third, "Cost", d.costText(e))
	pair(x, y+3, second-x-1, "Category", storage.EntryCategory(e.log))
	pair(second, y+3, third-second-1, "Tags", orNone(e.log.Tags))
	pair(third, y+3, x+w-third, "Files", orNone(e.log.Files))
}

func took(e *entry) string {
	if e.log.Duration <= 0 {
		return "not known"
	}
	return fmt.Sprintf("%.1f s", e.log.Duration)
}

func (d *dashboard) costText(e *entry) string {
	if !e.priced {
		return "no price for this model"
	}
	return e.money() + " " + d.cfg.Pricing.Currency
}

func orNone(list []string) string {
	if len(list) == 0 {
		return "none"
	}
	return oneLine(strings.Join(list, ", "))
}

func (d *dashboard) logsScreen(x, y, w, h int) {
	es := d.logList()
	name := "All models"
	if d.model != "" {
		name = modelLabel(d.model)
	}
	d.chooser(x, y, "Model", name)
	n := plural(len(es), "log")
	d.c.put(x+w-textWidth(n), y, n, cDim)
	d.listWithSummary(x, y+2, w, h-2, es, "Logs", "")
}

func (d *dashboard) listWithSummary(x, y, w, h int, es []*entry, name, mark string) {
	if len(es) == 0 {
		d.c.put(x, y, "No logs", cDim)
		return
	}
	sel := d.selected(name, len(es))
	d.entryList(x, y, w, h-5, es, sel, name, mark)
	d.c.rule(x, y+h-5, w)
	d.summary(x, y+h-4, w, es[sel])
}

func (d *dashboard) searchScreen(x, y, w, h int) {
	c, on := d.c, d.typing == typingSearch
	q, bg := d.query, cSide
	if on {
		q, bg = d.buf, cSel
	}
	c.fill(x, y, w, 1, bg)
	c.put(x+1, y, "/", cBlue, style{bold: true})
	end := c.put(x+3, y, q, cFg, style{bold: true})
	if on {
		c.put(end, y, "█", cBlue)
	} else if q == "" {
		c.put(x+3, y, "Press / and type", cDim)
	}
	c.click(x, y, w, 1, d.startSearch)
	es := d.results()
	switch {
	case strings.TrimSpace(q) == "":
		c.put(x, y+2, "Searches prompts, answers, projects, models, tags and file names.", cDim)
	case len(es) == 0:
		c.put(x, y+2, cut("No logs match "+q, w), cDim)
	default:
		t := plural(len(es), "log") + ", " + money(cost(es)) + " " + d.cfg.Pricing.Currency
		if tx := x + w - textWidth(t) - 1; tx > end+1 {
			c.put(tx, y, t, cDim)
		}
		d.listWithSummary(x, y+2, w, h-2, es, "Search", strings.TrimSpace(q))
	}
}

// openScreen shows a log in full.
func (d *dashboard) openScreen(x, y, w, h int) {
	e, c := d.open, d.c
	type line struct {
		s    string
		fg   tcell.Color
		bold bool
	}
	var ls []line
	section := func(title, body string) {
		if body = strings.TrimSpace(clean(body)); body == "" {
			return
		}
		ls = append(ls, line{title, cBlue, true})
		for _, s := range wrap(body, min(w-1, 110)) {
			ls = append(ls, line{s, cFg, false})
		}
		ls = append(ls, line{})
	}
	d.summary(x, y, w, e)
	top := y + 4
	if d.cfg.Display.ShowWorkspace && e.log.Workspace != "" {
		q := c.put(x, top, "Folder ", cDim)
		c.put(q, top, oneLine(e.log.Workspace), cFg, style{w: w - 7})
		top++
	}
	c.rule(x, top, w)
	top += 2
	section("Message", e.log.Message)
	section("Prompt", e.log.Question)
	section("Answer", e.log.Answer)
	section("Files", strings.Join(e.log.Files, "\n"))
	if len(ls) == 0 {
		ls = append(ls, line{s: "This log has no text", fg: cDim})
	} else {
		ls = ls[:len(ls)-1]
	}
	rows := y + h - top
	d.scroll = max(0, min(d.scroll, len(ls)-rows))
	for i, l := range ls[d.scroll:min(len(ls), d.scroll+rows)] {
		c.put(x, top+i, l.s, l.fg, style{bold: l.bold})
	}
	if len(ls) > rows {
		c.bottom = c.h
		t := fmt.Sprintf(" Lines %d–%d of %d ", d.scroll+1, min(len(ls), d.scroll+rows), len(ls))
		c.put(c.w-2-textWidth(t), c.h-2, t, cDim)
	}
}

// ---- figures ----

// chooser draws a value that ← and → change.
func (d *dashboard) chooser(x, y int, label, value string) {
	st := func(key string) style { return style{bold: true, bg: cSel, do: func() { d.key(key) }} }
	x = d.c.put(x, y, label+" ", cDim)
	x = d.c.put(x, y, " ← ", cBlue, st("Left"))
	x = d.c.put(x, y, " "+value+" ", cFg, style{bold: true, bg: cSel})
	d.c.put(x, y, " → ", cBlue, st("Right"))
}

func (d *dashboard) chosenMetric() metric { return metrics[d.view][d.metric[d.view]] }

func percent(part, whole float64) string {
	if whole == 0 {
		return "0%"
	}
	return fmt.Sprintf("%.0f%%", part/whole*100)
}

// share draws a bar for v against the highest value.
func (d *dashboard) share(v, top float64) val {
	return val{draw: func(x, y, w int) {
		if top > 0 {
			d.c.thinBar(x, y, w, v/top, cBlue)
		}
	}}
}

func (d *dashboard) statsScreen(x, y, w, h int) {
	c, m, es, wide := d.c, d.chosenMetric(), d.current(), w > 90
	d.chooser(x, y, "Metric", m.name)
	rank := func(g group) float64 { return total(g.es, m.of) }
	gs := groupBy(es, func(e *entry) []string { return []string{e.model} }, rank)
	if len(gs) == 0 {
		c.put(x, y+2, "No logs in this period", cDim)
		return
	}
	all := total(es, m.of)
	nameW := 19
	cols := []col{{title: "Model", w: nameW}, {title: m.name}, {title: "Logs", w: 6, right: true}, {title: "Tokens", w: 8, right: true}, {title: "Share", w: 5, right: true, fg: cDim}}
	if wide {
		cols = []col{{title: "Model", w: 26}, {title: m.name}, {title: "Logs", w: 7, right: true}, {title: "In", w: 7, right: true},
			{title: "Out", w: 7, right: true}, {title: "Tokens", w: 8, right: true}, {title: d.cfg.Pricing.Currency, w: 8, right: true}, {title: "Share", w: 5, right: true, fg: cDim}}
	}
	n := c.table(x, y+2, w, max(7, h*2/5), cols, len(gs), func(i int) []val {
		g := gs[i]
		row := []val{text(modelLabel(g.name)), d.share(rank(g), rank(gs[0])), text(count(rankLogs(g)))}
		if wide {
			row = append(row, text(short(total(g.es, tokensIn))), text(short(total(g.es, tokensOut))))
		}
		row = append(row, text(short(total(g.es, tokensOf))))
		if wide {
			row = append(row, text(g.money()))
		}
		return append(row, text(percent(rank(g), all)))
	}, -1, nil)
	cy := y + 4 + n
	c.rule(x, cy, w)
	c.put(x, cy+1, m.name+" by hour of the day", cFg, style{bold: true})
	hours := make([]bucket, 24)
	for i := range hours {
		hours[i].label = fmt.Sprintf("%02d", i)
	}
	for _, e := range es {
		hours[e.at.Hour()].v += m.of(e)
	}
	c.chart(x, cy+2, w, y+h-cy-2, hours, m.format)
}

func (d *dashboard) trendsScreen(x, y, w, h int) {
	c, m, wide := d.c, d.chosenMetric(), roomy(w, h)
	d.chooser(x, y, "Metric", m.name)
	values := d.daily(30, m.of)
	bs := make([]bucket, 30)
	sum, peak := 0.0, 0
	for i, v := range values {
		sum += v
		if v > values[peak] {
			peak = i
		}
		label := d.dayAt(i).Format("2 Jan")
		if i == 0 {
			label = "Today"
		}
		bs[29-i] = bucket{label, v, i == 0}
	}
	facts := [][2]string{{"Total", m.format(sum)}, {"Average a day", m.format(sum / 30)}, {"Highest", m.format(values[peak]) + " on " + d.dayAt(peak).Format("2 Jan")}}
	q, fy := x, y+1
	if wide {
		q, fy = x+w+3, y
		for _, f := range facts {
			q -= textWidth(f[0]+f[1]) + 4
		}
	}
	for _, f := range facts {
		q = c.put(q, fy, f[0]+" ", cDim)
		q = c.put(q, fy, f[1], cFg, style{bold: true}) + 3
	}
	ch := h - 10
	if !wide {
		ch = h - 9
	}
	c.chart(x, y+3, w, ch, bs, m.format)
	ty := y + 3 + ch + 1
	if wide {
		c.rule(x, ty, w)
		ty++
	}
	weeks := make([][]*entry, 5)
	top := 0.0
	for i := range weeks {
		weeks[i] = d.between(i*7, i*7+7)
		if i < 4 {
			top = max(top, cost(weeks[i]))
		}
	}
	c.table(x, ty, w, 5, []col{{title: "Week", w: 17}, {title: "Logs", w: 7, right: true}, {title: "Tokens", w: 9, right: true},
		{title: d.cfg.Pricing.Currency, w: 8, right: true}, {}, {title: "Cost change", w: 11, right: true, fg: cDim}}, 4, func(i int) []val {
		es := weeks[i]
		return []val{text(d.dayAt(i*7+6).Format("2 Jan") + " – " + d.dayAt(i*7).Format("2 Jan")), text(count(float64(len(es)))),
			text(short(total(es, tokensOf))), text(money(cost(es))), d.share(cost(es), top), text(change(cost(es), cost(weeks[i+1])))}
	}, -1, nil)
}

func (d *dashboard) heatmapScreen(x, y, w, h int) {
	const weeks = 20
	c, m, wide := d.c, d.chosenMetric(), roomy(w, h)
	d.chooser(x, y, "Metric", m.name)
	t := fmt.Sprintf("Last %d weeks", weeks)
	c.put(x+w-textWidth(t), y, t, cDim)
	today := int(d.now.Weekday())
	n := (weeks-1)*7 + today + 1 // the first column is a whole week
	v := d.daily(n, m.of)

	// Levels are quarters of the active days, so they fit light and heavy use.
	var active []float64
	for _, a := range v {
		if a > 0 {
			active = append(active, a)
		}
	}
	sort.Float64s(active)
	level := func(a float64) tcell.Color {
		if a == 0 {
			return cHeat[0]
		}
		for i := 1; i < 4; i++ {
			if a <= active[(len(active)*i-1)/4] {
				return cHeat[i]
			}
		}
		return cHeat[4]
	}
	slot := 3
	if wide {
		slot = 4
	}
	month, used := time.Month(0), -9
	for week := range weeks {
		q := x + 5 + week*slot
		first := (weeks-1-week)*7 + today // days since that Sunday
		if t := d.dayAt(first); t.Month() != month && q-used > 3 {
			c.put(q, y+2, t.Format("Jan"), cDim)
			month, used = t.Month(), q
		}
		for r := range 7 {
			if ago := first - r; ago >= 0 {
				c.put(q, y+3+r, strings.Repeat("▆", slot-1), level(v[ago]))
			}
		}
	}
	for r := range 7 {
		c.put(x, y+3+r, time.Weekday(r).String()[:3], cDim)
	}
	q := c.put(x+5, y+11, "Less ", cDim)
	for _, col := range cHeat {
		q = c.put(q, y+11, "▆▆", col) + 1
	}
	c.put(q, y+11, "More", cDim)

	streak, longest, run := 0, 0, 0
	for i, a := range v {
		if a == 0 {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
		if run == i+1 {
			streak = run
		}
	}
	ly := y + 13
	c.rule(x, ly, w)
	for i, f := range [][2]string{{"Active days", fmt.Sprintf("%d of %d", len(active), n)}, {"Current streak", plural(streak, "day")}, {"Longest streak", plural(longest, "day")}} {
		c.put(x, ly+1+i, f[0], cDim)
		c.put(x+18, ly+1+i, f[1], cFg, style{bold: true})
	}
	if len(active) == 0 {
		return
	}
	tx := x + 38
	if wide {
		tx = x + w*4/10
	}
	c.put(tx, ly+1, "Busiest days", cFg, style{bold: true})
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return v[order[i]] > v[order[j]] })
	for i, ago := range order[:min(len(active), max(0, y+h-ly-2), 12)] {
		yy := ly + 2 + i
		c.put(tx, yy, d.dayAt(ago).Format("Mon 2 Jan"), cDim)
		c.put(tx+11, yy, m.format(v[ago]), cFg, style{w: 8, right: true})
		c.thinBar(tx+21, yy, x+w-tx-21, v[ago]/v[order[0]], cBlue)
	}
	if wide {
		var days [7]float64
		for ago, a := range v {
			days[d.dayAt(ago).Weekday()] += a
		}
		c.put(x, ly+6, "By weekday", cFg, style{bold: true})
		for r, a := range days {
			c.put(x, ly+7+r, time.Weekday(r).String()[:3], cDim)
			c.put(x+4, ly+7+r, m.format(a), cFg, style{w: 8, right: true})
			c.thinBar(x+14, ly+7+r, tx-x-18, a/slices.Max(days[:]), cBlue)
		}
	}
}

func (d *dashboard) costScreen(x, y, w, h int) {
	c, es, wide := d.c, d.current(), roomy(w, h)
	gap := min(24, w/4)
	for i, f := range []struct {
		name string
		es   []*entry
	}{{"Today", d.between(0, 1)}, {"Last 7 days", d.between(0, 7)}, {"Last 30 days", d.between(0, 30)}, {"All time", d.scope()}} {
		c.put(x+i*gap, y, f.name, cDim)
		c.put(x+i*gap, y+1, money(cost(f.es)), cFg, style{bold: true})
	}
	c.rule(x, y+3, w)
	label := d.now.Month().String() + " budget"
	if d.project != "" {
		label += ", all projects"
	}
	d.budget(x, y+4, w, label)
	c.rule(x, y+7, w)
	c.put(x, y+8, "Cost by model, "+d.periodName(), cFg, style{bold: true})
	gs := byModel(es)
	if len(gs) == 0 {
		c.put(x, y+9, "No logs in this period", cDim)
		return
	}
	th := h - 10
	if wide {
		th = max(8, (h-10)/2)
	}
	all, cur := cost(es), d.cfg.Pricing.Currency
	n := c.table(x, y+9, w, th, []col{{title: "Model", w: 24}, {}, {title: "Logs", w: 6, right: true}, {title: "Tokens", w: 8, right: true},
		{title: cur, w: 8, right: true}, {title: "Share", w: 5, right: true, fg: cDim}}, len(gs), func(i int) []val {
		g := gs[i]
		return []val{text(modelLabel(g.name)), d.share(g.cost, gs[0].cost), text(count(rankLogs(g))), text(short(total(g.es, tokensOf))), text(g.money()), text(percent(g.cost, all))}
	}, -1, nil)
	ty, bold := y+10+n, style{w: 8, right: true, bold: true}
	c.put(x, ty, "Total", cDim)
	c.put(x+w-35, ty, count(float64(len(es))), cFg, bold)
	c.put(x+w-27, ty, short(total(es, tokensOf)), cFg, style{w: 10, right: true, bold: true})
	c.put(x+w-15, ty, money(all), cFg, bold)
	if cy := ty + 2; wide && y+h-cy >= 6 {
		c.rule(x, cy, w)
		by := "Cost by day"
		if d.days == 1 {
			by = "Cost by hour"
		}
		c.put(x, cy+1, by, cFg, style{bold: true})
		c.chart(x, cy+2, w, y+h-cy-2, d.costBuckets(w), money)
	}
}

// groupTable lists projects, files or tags with a selection.
func (d *dashboard) groupTable(x, y, w, h int, title, name string, gs []group, value func(group) float64, extra string, more func(group) string) (sel, rows int) {
	sel = d.selected(name, len(gs))
	nameW := min(40, w*3/10)
	top := 0.0
	for _, g := range gs {
		top = max(top, value(g))
	}
	rows = d.c.table(x, y, w, h, []col{{title: title, w: nameW}, {}, {title: "Logs", w: 6, right: true}, {title: "Tokens", w: 8, right: true},
		{title: d.cfg.Pricing.Currency, w: 8, right: true}, {title: extra, w: 12, right: true, fg: cDim}}, len(gs), func(i int) []val {
		g := gs[i]
		return []val{text(g.name), d.share(value(g), top), text(count(rankLogs(g))), text(short(total(g.es, tokensOf))), text(g.money()), text(more(g))}
	}, sel, func(i int) { d.clickRow(name, i) })
	return sel, rows
}

func (d *dashboard) projectsScreen(x, y, w, h int) {
	c := d.c
	if d.drill != "" {
		es := d.drilled()
		q := c.put(x, y, "Esc ", cBlue, style{bold: true, do: d.back})
		q = c.put(q, y, "Projects / ", cDim, style{do: d.back})
		t := plural(len(es), "log") + ", " + money(cost(es)) + " " + d.cfg.Pricing.Currency
		c.put(x+w-textWidth(t), y, t, cDim)
		c.put(q, y, cut(d.drill, x+w-textWidth(t)-q-2), cFg, style{bold: true})
		fs := byFile(es)
		if len(fs) == 0 {
			c.put(x, y+2, "The logs of this project name no files", cDim)
			return
		}
		d.groupTable(x, y+2, w, h-4, "File", "files", fs, rankCost, "Last used", func(g group) string { return d.when(g.es[0]) })
		c.put(x, y+h-1, "A log that touches several files splits its cost evenly between them.", cDim)
		return
	}
	ps := byProject(d.current())
	if len(ps) == 0 {
		c.put(x, y, "No logs in this period", cDim)
		return
	}
	sel, n := d.groupTable(x, y, w, max(8, h/2), "Project", "Projects", ps, rankCost, "Last used", func(g group) string { return d.when(g.es[0]) })
	d.latestIn(x, y+n+2, w, y+h-(y+n+2), "Latest in "+ps[sel].name, ps[sel].es)
}

func (d *dashboard) tagsScreen(x, y, w, h int) {
	ts := byTag(d.current())
	if len(ts) == 0 {
		d.c.put(x, y, "No tags in this period", cDim)
		return
	}
	sel, n := d.groupTable(x, y, w, max(8, h/2), "Tag", "Tags", ts, rankLogs, "Cost per log", func(g group) string {
		if !g.priced {
			return "n/a"
		}
		return money(g.cost / rankLogs(g))
	})
	d.latestIn(x, y+n+2, w, y+h-(y+n+2), "Latest tagged "+ts[sel].name, ts[sel].es)
}

func (d *dashboard) latestIn(x, y, w, h int, title string, es []*entry) {
	d.c.rule(x, y, w)
	d.c.put(x, y+1, cut(title, w), cFg, style{bold: true})
	d.entryList(x, y+2, w, h-2, es, -1, "", "")
}

func (d *dashboard) settingsScreen(x, y, w, h int) {
	c, wide := d.c, roomy(w, h)
	items := d.settings()
	sel := d.selected("Settings", len(items))
	const vx = 30
	for i, it := range items {
		if it.group != "" && wide {
			if i > 0 {
				y++
			}
			c.put(x, y, it.group, cBlue, style{bold: true})
			y++
		}
		on, name := i == sel, cFg
		if on {
			c.fill(x-1, y, w+2, 1, cSel)
		}
		if it.danger {
			name = cBad
		}
		c.put(x, y, it.name, name, style{bold: on})
		end := x + vx
		switch {
		case on && d.typing == typingSetting:
			end = c.put(end, y, d.buf, cFg, style{bold: true})
			end = c.put(end, y, "█", cBlue)
		case it.on != nil && *it.on:
			end = c.put(end, y, "● On", cOk)
		case it.on != nil:
			end = c.put(end, y, "○ Off", cDim)
		case it.set != nil:
			end = c.put(end, y, cut(it.value, 30)+it.unit, cFg, style{bold: on})
		}
		hx := x + vx
		if it.do == nil {
			hx = max(end+2, x+vx+18)
		}
		if room := x + w - hx; it.hint != "" && room > 8 {
			c.put(hx, y, cut(it.hint, room), cDim)
		}
		c.click(x-1, y, w+2, 1, func() {
			d.typing = typingNothing
			d.sel["Settings"] = i
			d.change(it)
		})
		y++
	}
}

// ---- footer and dialogs ----

type hint struct{ key, label, press string }

func (d *dashboard) footer() {
	c := d.c
	x, y, w := 1, c.h-1, c.w-2
	switch {
	case d.ask != nil:
		c.put(x, y, d.ask.text, cBad, style{w: w, bold: true})
		return
	case d.msg != "":
		col := cOk
		if d.msgBad {
			col = cBad
		}
		c.put(x, y, d.msg, col, style{w: w, bold: true})
		return
	}
	hs := d.hints(c.w >= 110)
	width := func(gap int) int {
		n := -gap
		for _, k := range hs {
			n += textWidth(k.key+k.label) + 1 + gap
		}
		return n
	}
	gap := 4
	for gap > 1 && width(gap) > w {
		gap--
	}
	for _, k := range hs {
		col, start := cDim, x
		if k.key == "p" && d.project != "" {
			col = cBlue
		}
		x = c.put(x, y, k.key+" ", cBlue, style{bold: true})
		x = c.put(x, y, k.label, col)
		if k.press != "" {
			c.click(start, y, x-start, 1, func() { d.key(k.press) })
		}
		x += gap
	}
}

func (d *dashboard) hints(wide bool) []hint {
	switch d.typing {
	case typingSearch:
		return []hint{{"Enter", "Show results", "Enter"}, {"Esc", "Cancel", "Esc"}}
	case typingDays, typingSetting:
		return []hint{{"Enter", "Save", "Enter"}, {"Esc", "Cancel", "Esc"}}
	}
	if d.open != nil {
		return []hint{{"↑ ↓", "Scroll", ""}, {"Esc", "Back", "Esc"}, {"?", "Help", "?"}, {"q", "Quit", "q"}}
	}
	var hs []hint
	if hasPeriod[d.view] {
		hs = append(hs, hint{"t w m c", "Period", ""})
	}
	name, n := d.list()
	switch {
	case d.view == "Overview":
		hs = append(hs, hint{"← →", "Panel", ""})
		if d.focus != "" {
			hs = append(hs, hint{"Enter", "Open", "Enter"})
		}
	case metrics[d.view] != nil:
		hs = append(hs, hint{"← →", "Metric", ""})
	case d.view == "Logs":
		hs = append(hs, hint{"← →", "Model", ""})
	}
	if n > 0 && d.view != "Overview" {
		hs = append(hs, hint{"↑ ↓", "Select", ""})
		if name == "Settings" {
			hs = append(hs, hint{"Enter", "Change", "Enter"})
		} else if name != "Tags" && name != "files" {
			hs = append(hs, hint{"Enter", "Open", "Enter"})
		}
	}
	project := "Project"
	if d.project != "" {
		project = cut(d.project, 16)
	} else if wide {
		project = "All projects"
	}
	hs = append(hs, hint{"p", project, "p"}, hint{"/", "Search", "/"})
	if d.view != "Overview" {
		hs = append(hs, hint{"Esc", "Back", "Esc"})
	}
	return append(hs, hint{"?", "Help", "?"}, hint{"q", "Quit", "q"})
}

// dialog clears a centred box; any click outside its own regions closes it.
func (d *dashboard) dialog(w, h int, title, note string, closeIt func()) (x, y int) {
	c := d.c
	x, y = (c.w-w)/2, max(0, (c.h-h)/2)
	for r := range h {
		c.put(x, y+r, strings.Repeat(" ", w), cFg, style{bg: cSide})
	}
	c.regions = nil
	c.click(0, 0, c.w, c.h, closeIt)
	c.frame(x, y, w, h, cBlue)
	c.put(x+2, y, " "+title+" ", cBlue, style{bold: true})
	c.put(x+w-3-textWidth(note), y+h-1, " "+note+" ", cDim)
	return x, y
}

func (d *dashboard) helpBox() {
	var here [][2]string
	add := func(key, does string) { here = append(here, [2]string{key, does}) }
	if d.open != nil {
		add("↑ ↓", "Scroll, PgUp and PgDn for more")
	} else {
		switch {
		case d.view == "Overview":
			add("← → or Tab", "Move between panels")
			add("↑ ↓", "Pick a log or project")
			add("Enter", "Open the panel full screen")
		case metrics[d.view] != nil:
			add("← →", "Change the figure shown")
		case d.view == "Logs":
			add("← →", "Show one model only")
		}
		if name, _ := d.list(); d.view != "Overview" && name != "" {
			add("↑ ↓", "Move, PgUp and PgDn for more")
			switch name {
			case "Logs", "Search":
				add("Enter", "Read the prompt and the answer")
			case "Projects":
				add("Enter", "See the files in a project")
			case "Settings":
				add("Enter", "Change the setting")
			}
		}
		if hasPeriod[d.view] {
			add("t  w  m", "Today, 7 days, 30 days")
			add("c", "Type the number of days")
		}
	}
	all := [][2]string{{"1-9 0", "Switch screen"}, {"p", "Show one project only"}, {"/", "Search all logs"},
		{"Esc", "Go back, then to Overview"}, {"?", "Open or close this help"}, {"q", "Quit"}}
	x, y := d.dialog(54, len(here)+len(all)+6, "Help", "Any key closes", func() { d.help = false })
	title := d.view
	if d.open != nil {
		title = "a log"
	}
	list := func(name string, keys [][2]string) {
		y++
		d.c.put(x+3, y, name, cFg, style{bold: true})
		for _, k := range keys {
			y++
			d.c.put(x+3, y, k[0], cBlue, style{bold: true})
			d.c.put(x+17, y, k[1], cFg)
		}
	}
	list("On "+title, here)
	y++
	list("Anywhere", all)
}

func (d *dashboard) pickBox() {
	gs := d.projectChoices()
	h := min(len(gs)+4, d.c.h-4)
	x, y := d.dialog(60, h, "Show one project", "Enter shows it, Esc closes", func() { d.picking = false })
	d.c.table(x+3, y+1, 54, h-2, []col{{title: "Project"}, {title: "Logs", w: 7, right: true}, {title: d.cfg.Pricing.Currency, w: 9, right: true}},
		len(gs), func(i int) []val {
			name := gs[i].name
			if name == "" {
				name = "All projects"
			}
			return []val{text(name), text(count(rankLogs(gs[i]))), text(gs[i].money())}
		}, d.selected("pick", len(gs)), func(i int) { d.pickProject(gs[i].name) })
}
