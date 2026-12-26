package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/model"
	"github.com/alfaXphoori/AgentTrack/internal/pricing"
	"github.com/alfaXphoori/AgentTrack/internal/stats"
)

// noDate is the age of an entry whose timestamp cannot be read: it counts in
// all-time totals but in no period.
const noDate = 1 << 30

// entry is a log entry with everything the screens show worked out once.
type entry struct {
	log     model.LogEntry
	at      time.Time
	ago     int // days before today
	model   string
	project string
	prompt  string // on one line
	cost    float64
	priced  bool
}

func (e *entry) tokens() int { return e.log.TokensIn + e.log.TokensOut }

// dayNumber counts calendar days, so that days with a clock change still
// differ by one.
func dayNumber(t time.Time) int {
	return int(time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

func projectOf(workspace string) string {
	switch p := filepath.Base(workspace); p {
	case ".", "/", `\`:
		return "Unknown"
	default:
		return p
	}
}

// oneLine makes text safe for one row: no line breaks or control characters.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(clean(s)), " ")
	if len(s) > 2000 {
		s = strings.ToValidUTF8(s[:2000], "")
	}
	return s
}

var escapes = regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]")

// clean drops terminal escapes and control characters other than line breaks
// and tabs.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' && r != '\t' || r == 0x7f {
			return -1
		}
		return r
	}, escapes.ReplaceAllString(s, ""))
}

// load reads the logs again, newest first.
func (d *dashboard) load() {
	d.now = d.clock().In(d.cfg.Location())
	logs := d.env.Logs()
	today := dayNumber(d.now)
	d.entries = make([]*entry, 0, len(logs))
	for i := len(logs) - 1; i >= 0; i-- {
		l := logs[i]
		e := &entry{log: l, ago: noDate, model: d.entryModel(l), project: projectOf(l.Workspace)}
		if t, err := d.parseTimestamp(l.Timestamp); err == nil {
			e.at, e.ago = t, max(0, today-dayNumber(t))
		}
		e.prompt = l.Message
		if l.Category == "AutoLog" && l.Question != "" || e.prompt == "" {
			e.prompt = l.Question
		}
		e.prompt = oneLine(e.prompt)
		e.cost, e.priced = pricing.LogCost(*d.cfg, l)
		d.entries = append(d.entries, e)
	}
	sort.SliceStable(d.entries, func(i, j int) bool { return d.entries[i].at.After(d.entries[j].at) })
}

// logState changes when a log file does, so unchanged logs are not read again.
func (d *dashboard) logState() string {
	if d.env.LogFiles == nil {
		return ""
	}
	var b strings.Builder
	for _, f := range d.env.LogFiles() {
		if info, err := os.Stat(f); err == nil {
			fmt.Fprintf(&b, "%s %d %d\n", f, info.Size(), info.ModTime().UnixNano())
		}
	}
	return b.String()
}

// scope is every entry of the chosen project, or all of them.
func (d *dashboard) scope() []*entry {
	if d.project == "" {
		return d.entries
	}
	return where(d.entries, func(e *entry) bool { return e.project == d.project })
}

func where(es []*entry, keep func(*entry) bool) []*entry {
	var out []*entry
	for _, e := range es {
		if keep(e) {
			out = append(out, e)
		}
	}
	return out
}

// between is the entries from a up to (not including) b days ago.
func (d *dashboard) between(a, b int) []*entry {
	return where(d.scope(), func(e *entry) bool { return e.ago >= a && e.ago < b })
}

func (d *dashboard) current() []*entry  { return d.between(0, d.days) }
func (d *dashboard) previous() []*entry { return d.between(d.days, 2*d.days) }

// daily totals f for each of the last n days; index 0 is today.
func (d *dashboard) daily(n int, f func(*entry) float64) []float64 {
	out := make([]float64, n)
	for _, e := range d.scope() {
		if e.ago < n {
			out[e.ago] += f(e)
		}
	}
	return out
}

func total(es []*entry, f func(*entry) float64) float64 {
	sum := 0.0
	for _, e := range es {
		sum += f(e)
	}
	return sum
}

func one(*entry) float64         { return 1 }
func costOf(e *entry) float64    { return e.cost }
func tokensOf(e *entry) float64  { return float64(e.tokens()) }
func tokensIn(e *entry) float64  { return float64(e.log.TokensIn) }
func tokensOut(e *entry) float64 { return float64(e.log.TokensOut) }

func cost(es []*entry) float64 { return total(es, costOf) }

// metric is a figure a screen can show.
type metric struct {
	name   string
	of     func(*entry) float64
	format func(float64) string
}

var (
	mLogs   = metric{"Logs", one, count}
	mIn     = metric{"Tokens in", tokensIn, short}
	mOut    = metric{"Tokens out", tokensOut, short}
	mTokens = metric{"Total tokens", tokensOf, short}
	mCost   = metric{"Cost", costOf, money}
)

// group is the entries sharing a model, project, tag or file.
type group struct {
	name   string
	es     []*entry
	cost   float64
	priced bool
}

func (g group) money() string {
	if !g.priced {
		return "n/a"
	}
	return money(g.cost)
}

// groupBy sorts groups by rank, highest first, then by number of logs and by
// name, so equal groups keep their places between updates.
func groupBy(es []*entry, names func(*entry) []string, rank func(group) float64) []group {
	index := map[string]int{}
	var gs []group
	for _, e := range es {
		ns := names(e)
		for _, name := range ns {
			i, ok := index[name]
			if !ok {
				i = len(gs)
				index[name] = i
				gs = append(gs, group{name: name})
			}
			g := &gs[i]
			g.es = append(g.es, e)
			g.cost += e.cost
			g.priced = g.priced || e.priced
		}
	}
	sort.Slice(gs, func(i, j int) bool {
		if a, b := rank(gs[i]), rank(gs[j]); a != b {
			return a > b
		}
		if a, b := len(gs[i].es), len(gs[j].es); a != b {
			return a > b
		}
		return stats.NameLess(gs[i].name, gs[j].name)
	})
	return gs
}

func rankCost(g group) float64 { return g.cost }
func rankLogs(g group) float64 { return float64(len(g.es)) }

func byModel(es []*entry) []group {
	return groupBy(es, func(e *entry) []string { return []string{e.model} }, rankCost)
}

func byProject(es []*entry) []group {
	return groupBy(es, func(e *entry) []string { return []string{e.project} }, rankCost)
}

func byTag(es []*entry) []group {
	return groupBy(es, func(e *entry) []string { return e.log.Tags }, rankLogs)
}

// byFile splits the cost of a log evenly between the files it touched.
func byFile(es []*entry) []group {
	gs := groupBy(es, func(e *entry) []string { return e.log.Files }, rankCost)
	for i := range gs {
		gs[i].cost = total(gs[i].es, func(e *entry) float64 { return e.cost / float64(len(e.log.Files)) })
	}
	sort.SliceStable(gs, func(i, j int) bool {
		if gs[i].cost != gs[j].cost {
			return gs[i].cost > gs[j].cost
		}
		return stats.NameLess(gs[i].name, gs[j].name)
	})
	return gs
}

// matches reports whether an entry contains the search text.
func (d *dashboard) matches(e *entry, q string) bool {
	if d.filter().MatchesKeyword(e.log, q) {
		return true
	}
	q = strings.ToLower(q)
	if strings.Contains(strings.ToLower(e.project), q) {
		return true
	}
	for _, f := range e.log.Files {
		if strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	return false
}

// budgetState is this month's spending; it covers every project.
type budgetState struct {
	spent, limit, alert, pace float64
	day, days, alertDay       int // alertDay: when spending at this pace reaches the alert
	month                     string
}

func (d *dashboard) budgetState() budgetState {
	b := budgetState{
		day:   d.now.Day(),
		days:  time.Date(d.now.Year(), d.now.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day(),
		month: d.now.Month().String(),
		limit: d.cfg.Budget.MaxMonthlyCost,
	}
	for _, e := range d.entries {
		if e.ago < b.day {
			b.spent += e.cost
		}
	}
	b.alert = b.limit * d.cfg.Budget.AlertThreshold
	b.pace = b.spent / float64(b.day) * float64(b.days)
	b.alertDay = b.days + 1
	if b.pace >= b.alert && b.spent > 0 {
		b.alertDay = max(b.day, int(b.alert*float64(b.day)/b.spent+0.999))
	}
	return b
}

func (d *dashboard) dayAt(ago int) time.Time { return d.now.AddDate(0, 0, -ago) }

// count writes 12345 as 12,345.
func count(v float64) string {
	s := strconv.FormatFloat(v, 'f', 0, 64)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// short writes large counts as 12K or 3.45M.
func short(v float64) string {
	switch {
	case v >= 1e9:
		return fmt.Sprintf("%.2fB", v/1e9)
	case v >= 999.5e3:
		return fmt.Sprintf("%.2fM", v/1e6)
	case v >= 9.95e3:
		return fmt.Sprintf("%.0fK", v/1e3)
	case v >= 1e3:
		return fmt.Sprintf("%.1fK", v/1e3)
	}
	return count(v)
}

func money(v float64) string {
	switch {
	case v > 0 && v < 0.005:
		return "<0.01"
	case v >= 10000:
		return count(v)
	}
	return fmt.Sprintf("%.2f", v)
}

func (e *entry) money() string {
	if !e.priced {
		return "n/a"
	}
	return money(e.cost)
}

// change compares a figure with the period before.
func change(now, before float64) string {
	if before == 0 {
		if now == 0 {
			return "0%"
		}
		return "new"
	}
	p := int((now-before)/before*100 + 0.5)
	if now < before {
		p = -int((before-now)/before*100 + 0.5)
	}
	switch {
	case p > 999:
		return "↑ >999%"
	case p > 0:
		return fmt.Sprintf("↑ %d%%", p)
	case p < 0:
		return fmt.Sprintf("↓ %d%%", -p)
	}
	return "0%"
}

var modelDate = regexp.MustCompile(`-20\d{6}$`)

// modelLabel is a model name without the parts every row repeats.
func modelLabel(name string) string {
	name = modelDate.ReplaceAllString(name, "")
	return strings.TrimPrefix(strings.TrimPrefix(name, "claude-"), "Claude ")
}

func hhmm(t time.Time) string {
	if t.IsZero() {
		return "--:--"
	}
	return t.Format("15:04")
}

func (d *dashboard) when(e *entry) string {
	switch {
	case e.ago == noDate:
		return "No date"
	case e.ago == 0:
		return "Today  " + hhmm(e.at)
	case e.at.Year() != d.now.Year():
		return e.at.Format("02 Jan 06")
	}
	return fmt.Sprintf("%-7s%s", e.at.Format("2 Jan"), hhmm(e.at))
}
