package tui

import (
	"regexp"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"
)

// The dashboard's colours: light text on a dark blue-green, sky blue for
// headings, bars and the current choice, gold and green to tell panels apart.
var (
	cBg   = tcell.NewHexColor(0x0D191E)
	cSide = tcell.NewHexColor(0x182429) // menu bar and dialogs
	cSel  = tcell.NewHexColor(0x29353A) // selected row
	cLine = tcell.NewHexColor(0x414C52) // borders
	cDim  = tcell.NewHexColor(0x9BA6AA)
	cFg   = tcell.NewHexColor(0xE4EFF2)
	cBlue = tcell.NewHexColor(0x5CCBEA)
	cGold = tcell.NewHexColor(0xF3C65F)
	cOk   = tcell.NewHexColor(0x93DB9C)
	cBad  = tcell.NewHexColor(0xFF9A85)

	// Heatmap levels, from no activity to the busiest days.
	cHeat = [5]tcell.Color{
		tcell.NewHexColor(0x1E2A2F), tcell.NewHexColor(0x254E5B),
		tcell.NewHexColor(0x357284), tcell.NewHexColor(0x479DB5), cBlue,
	}
)

// cell is one character position. A wide character fills its own cell and
// leaves cont cells after it.
type cell struct {
	r      rune
	comb   []rune
	fg, bg tcell.Color
	bold   bool
	cont   bool
}

// region is a clickable area; later regions lie on top of earlier ones.
type region struct {
	x, y, w, h int
	do         func()
}

// canvas is one frame, drawn in full on every update.
type canvas struct {
	w, h, bottom int // rows from bottom on are clipped
	cells        []cell
	regions      []region
}

func newCanvas(w, h int) *canvas {
	c := &canvas{w: w, h: h, bottom: h, cells: make([]cell, w*h)}
	for i := range c.cells {
		c.cells[i] = cell{r: ' ', fg: cFg, bg: cBg}
	}
	return c
}

// style is how put writes a text; w > 0 cuts or pads it to that width.
type style struct {
	w     int
	right bool
	bold  bool
	bg    tcell.Color
	do    func()
}

// Terminals disagree on the width of Thai and Lao SARA AM. Written as its two
// parts, a ring over the consonant (below any tone mark) and SARA AA in the
// next column, it looks the same and has one width everywhere.
var (
	thaiAm = regexp.MustCompile("([\u0e48-\u0e4b]?)\u0e33")
	laoAm  = regexp.MustCompile("([\u0ec8-\u0ecb]?)\u0eb3")
)

// glyphs splits text into what a terminal draws in one place.
func glyphs(s string) (parts []string, widths []int) {
	if strings.ContainsAny(s, "\u0e33\u0eb3") {
		s = thaiAm.ReplaceAllString(s, "\u0e4d${1}\u0e32")
		s = laoAm.ReplaceAllString(s, "\u0ecd${1}\u0eb2")
	}
	state := -1
	for s != "" {
		var g string
		var w int
		if g, s, w, state = uniseg.FirstGraphemeClusterInString(s, state); w > 0 {
			parts, widths = append(parts, g), append(widths, w)
		}
	}
	return parts, widths
}

func textWidth(s string) int {
	n := 0
	_, ws := glyphs(s)
	for _, w := range ws {
		n += w
	}
	return n
}

// cut shortens s to w columns, ending in an ellipsis when something is lost.
func cut(s string, w int) string {
	if textWidth(s) <= w {
		return s
	}
	parts, ws := glyphs(s)
	var b strings.Builder
	n := 0
	for i, p := range parts {
		if n+ws[i] > w-1 {
			break
		}
		b.WriteString(p)
		n += ws[i]
	}
	if w > 0 {
		b.WriteString("…")
	}
	return b.String()
}

// put writes s at x, y and returns the column after it.
func (c *canvas) put(x, y int, s string, fg tcell.Color, opts ...style) int {
	var o style
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.w > 0 {
		s = cut(s, o.w)
		pad := strings.Repeat(" ", o.w-textWidth(s))
		if o.right {
			s = pad + s
		} else {
			s += pad
		}
	}
	start := x
	parts, ws := glyphs(s)
	for i, p := range parts {
		if y >= 0 && y < c.bottom && x >= 0 && x+ws[i] <= c.w {
			rs := []rune(p)
			for k := range ws[i] {
				z := &c.cells[y*c.w+x+k]
				z.r, z.comb, z.fg, z.bold, z.cont = rs[0], rs[1:], fg, o.bold, k > 0
				if o.bg != tcell.ColorDefault {
					z.bg = o.bg
				}
			}
		}
		x += ws[i]
	}
	if o.do != nil {
		c.click(start, y, x-start, 1, o.do)
	}
	return x
}

func (c *canvas) fill(x, y, w, h int, bg tcell.Color) {
	for r := max(0, y); r < min(y+h, c.bottom); r++ {
		for q := max(0, x); q < min(x+w, c.w); q++ {
			c.cells[r*c.w+q].bg = bg
		}
	}
}

func (c *canvas) click(x, y, w, h int, do func()) {
	if y < c.bottom {
		c.regions = append(c.regions, region{x, y, w, h, do})
	}
}

// clickAt runs the topmost region at x, y.
func (c *canvas) clickAt(x, y int) bool {
	for i := len(c.regions) - 1; i >= 0; i-- {
		r := c.regions[i]
		if x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h {
			r.do()
			return true
		}
	}
	return false
}

func (c *canvas) rule(x, y, w int) { c.put(x, y, strings.Repeat("─", max(0, w)), cLine) }

func (c *canvas) frame(x, y, w, h int, col tcell.Color) {
	edge := strings.Repeat("─", max(0, w-2))
	c.put(x, y, "┌"+edge+"┐", col)
	for r := 1; r < h-1; r++ {
		c.put(x, y+r, "│", col)
		c.put(x+w-1, y+r, "│", col)
	}
	c.put(x, y+h-1, "└"+edge+"┘", col)
}

// steps is a bar length in eighths or halves of a cell: anything above zero
// shows at least one step.
func steps(part float64, cells, per int) int {
	if part <= 0 || cells <= 0 {
		return 0
	}
	return max(1, int(min(part, 1)*float64(cells*per)+0.5))
}

// fullBar is a bar as high as the row, for the budget.
func (c *canvas) fullBar(x, y, w int, part float64, col tcell.Color) {
	n := steps(part, w, 8)
	s := strings.Repeat("█", n/8)
	if n%8 > 0 {
		s += string(rune(0x2590 - n%8))
	}
	c.put(x, y, s, col)
}

// thinBar is a half-height bar, so bars on neighbouring rows stay apart.
func (c *canvas) thinBar(x, y, w int, part float64, col tcell.Color) {
	n := steps(part, w, 2)
	s := strings.Repeat("▄", n/2)
	if n%2 > 0 {
		s += "▖"
	}
	c.put(x, y, s, col)
}

// column is an upright bar in h rows from y down; it returns the rows used.
func (c *canvas) column(x, y, h, w int, part float64, col tcell.Color) int {
	n := steps(part, h, 8)
	for r := 0; r*8 < n; r++ {
		c.put(x, y+h-1-r, strings.Repeat(string(rune(0x2580+min(8, n-r*8))), w), col)
	}
	return (n + 7) / 8
}

// digits are 3x5 dot patterns, one bit per dot, for the large cost figure.
var digits = map[rune][5]int{
	'0': {7, 5, 5, 5, 7}, '1': {6, 2, 2, 2, 7}, '2': {7, 1, 7, 4, 7}, '3': {7, 1, 7, 1, 7},
	'4': {5, 5, 7, 1, 1}, '5': {7, 4, 7, 1, 7}, '6': {7, 4, 7, 5, 7}, '7': {7, 1, 1, 1, 1},
	'8': {7, 5, 7, 5, 7}, '9': {7, 5, 7, 1, 7},
}

// bigWidth is the width of s in large digits, or 0 when it has other
// characters.
func bigWidth(s string) int {
	n := 0
	for _, r := range s {
		if r == '.' {
			n += 4
		} else if _, ok := digits[r]; ok {
			n += 8
		} else {
			return 0
		}
	}
	return n - 2
}

// big writes a number in large digits, five rows high.
func (c *canvas) big(x, y int, s string) {
	for _, r := range s {
		if r == '.' {
			c.put(x, y+4, "██", cBlue)
			x += 4
			continue
		}
		for row, bits := range digits[r] {
			for i := range 3 {
				if bits&(4>>i) != 0 {
					c.put(x+i*2, y+row, "██", cBlue)
				}
			}
		}
		x += 8
	}
}

// col is a table column; the one with w 0 takes the width left over.
type col struct {
	title string
	w     int
	right bool
	fg    tcell.Color
}

// val is a table value: a text, or something to draw in its place.
type val struct {
	s    string
	draw func(x, y, w int)
}

func text(s string) val { return val{s: s} }

// table draws a header and up to h-1 rows, scrolled so that row sel shows
// (-1: no selection). onClick is called with the row. It returns the rows
// drawn.
func (c *canvas) table(x, y, w, h int, cols []col, n int, row func(i int) []val, sel int, onClick func(i int)) int {
	used, flex := -2, -1
	for i, k := range cols {
		used += k.w + 2
		if k.w == 0 {
			flex = i
		}
	}
	ws := make([]int, len(cols))
	for i, k := range cols {
		ws[i] = k.w
	}
	if flex >= 0 {
		ws[flex] = max(1, w-used)
		used += ws[flex]
	}
	q := x
	for i, k := range cols {
		if k.title != "" {
			c.put(q, y, k.title, cDim, style{w: ws[i], right: k.right})
		}
		q += ws[i] + 2
	}
	rows, top := h-1, 0
	if sel >= 0 {
		top = max(0, min(sel-rows/2, n-rows))
	}
	shown := max(0, min(rows, n-top))
	for i := range shown {
		on, yy := top+i == sel, y+1+i
		if on {
			c.fill(x-1, yy, used+2, 1, cSel)
		}
		q := x
		for j, v := range row(top + i) {
			k := cols[j]
			fg := k.fg
			if on || fg == tcell.ColorDefault {
				fg = cFg
			}
			if v.draw != nil {
				v.draw(q, yy, ws[j])
			} else {
				c.put(q, yy, v.s, fg, style{w: ws[j], right: k.right, bold: on && j == 0})
			}
			q += ws[j] + 2
		}
		if onClick != nil {
			c.click(x-1, yy, used+2, 1, func() { onClick(top + i) })
		}
	}
	return shown
}

// bucket is one bar of a chart.
type bucket struct {
	label string
	v     float64
	now   bool // the current day or hour, shown brighter
}

// chart draws one upright bar per bucket with labels below; values stand
// above the bars when there is room, otherwise only the highest is written.
func (c *canvas) chart(x, y, w, h int, bs []bucket, format func(float64) string) {
	n := len(bs)
	if n == 0 || h < 3 {
		return
	}
	step := float64(w+1) / float64(n)
	if n > 12 {
		step = float64(max(1, (w+1)/n))
	}
	slot := max(1, int(step))
	at := func(i int) int { return x + int(float64(i)*step) }
	top, label, value := 0.0, 0, 0
	for _, b := range bs {
		top = max(top, b.v)
		label = max(label, textWidth(b.label))
		value = max(value, textWidth(format(b.v)))
	}
	if top == 0 {
		top = 1
	}
	bw := slot
	if slot > 5 {
		bw -= 2
	} else if slot > 1 {
		bw--
	}
	values := slot >= 6 && value < slot
	every := max(1, int((float64(label+1)+step-0.001)/step))
	last := bs[n-1].label
	end := min(at(n-1), x+w-textWidth(last))
	peak := false
	for i, b := range bs {
		rows := c.column(at(i), y+1, h-2, bw, b.v/top, cBlue)
		s := format(b.v)
		if values && b.v > 0 {
			c.put(at(i), y+h-2-rows, s, cFg, style{bold: b.now})
		} else if !values && b.v == top && !peak {
			peak = true
			c.put(min(at(i), x+w-textWidth(s)), y, s, cFg)
		}
		if i == n-1 || (n-1-i)%every == 0 && at(i)+textWidth(b.label) < end {
			fg := cDim
			if b.now {
				fg = cFg
			}
			c.put(min(at(i), x+w-textWidth(b.label)), y+h-1, b.label, fg, style{bold: b.now})
		}
	}
}

// blit copies the frame to the terminal.
func (c *canvas) blit(screen tcell.Screen, x0, y0, w, h int) {
	for y := range min(h, c.h) {
		for x := range min(w, c.w) {
			z := c.cells[y*c.w+x]
			if z.cont {
				continue
			}
			screen.SetContent(x0+x, y0+y, z.r, z.comb, tcell.StyleDefault.Foreground(z.fg).Background(z.bg).Bold(z.bold))
		}
	}
}

// wrap breaks text into lines of at most w columns, at spaces when it can;
// Thai and other text without spaces breaks between characters.
func wrap(s string, w int) []string {
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		parts, ws := glyphs(strings.ReplaceAll(strings.TrimRight(para, " \r"), "\t", "    "))
		start, n, space := 0, 0, -1
		for i := range parts {
			if parts[i] == " " {
				space = i
			}
			if n+ws[i] > w && i > start {
				next := i
				if space > start {
					next = space
				}
				lines = append(lines, strings.Join(parts[start:next], ""))
				if space > start {
					next++
				}
				start, n, space = next, 0, -1
				for k := start; k < i; k++ {
					n += ws[k]
				}
			}
			n += ws[i]
		}
		lines = append(lines, strings.Join(parts[min(start, len(parts)):], ""))
	}
	return lines
}
