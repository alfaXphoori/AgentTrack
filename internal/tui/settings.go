package tui

import (
	"bytes"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/model"
)

// setting is a row on the Settings screen: a switch (on), a value that is
// typed (set) or an action (do).
type setting struct {
	group, name, hint string
	value             string
	unit              string
	on                *bool
	set               func(string) string // returns what is wrong, if anything
	do                func()
	danger            bool
}

func (d *dashboard) settings() []setting {
	c := d.cfg
	name := func(p *string) func(string) string {
		return func(s string) string {
			if s == "" {
				return "Type a name"
			}
			*p = s
			return ""
		}
	}
	whole := func(p *int) func(string) string {
		return func(s string) string {
			n, err := strconv.Atoi(s)
			if err != nil || n < 1 {
				return "Type a whole number above 0"
			}
			*p = n
			return ""
		}
	}
	export := func(format, label string) setting {
		return setting{name: "Export " + label, hint: "All logs, into the folder atrack was started from", do: func() {
			out := captured(func() { d.env.Export(format) })
			if out == "" {
				out = "Exported to " + label
			}
			d.say(out)
		}}
	}
	exports := []setting{export("md", "Markdown"), export("csv", "CSV"), export("json", "JSON")}
	exports[0].group = "Data"

	return append([]setting{
		{group: "General", name: "Project name", value: c.ProjectName, set: name(&c.ProjectName)},
		{name: "Default model", hint: "For logs without a model", value: c.DefaultModel, set: name(&c.DefaultModel)},
		{name: "Time zone", hint: "Such as Asia/Bangkok", value: c.Timezone, set: func(s string) string {
			if _, err := time.LoadLocation(s); err != nil || s == "" {
				return "Unknown time zone. Type one like Asia/Bangkok"
			}
			c.Timezone = s
			return ""
		}},
		{name: "Run watchers", hint: "Off stops them all within half a minute", on: &c.AutoRun},

		{group: "Display", name: "Show workspace path", hint: "In an opened log", on: &c.Display.ShowWorkspace},
		{name: "Newest logs first", hint: "In atrack list", on: &c.Display.ReverseOrder},
		{name: "Logs to show at most", hint: "In atrack list", value: strconv.Itoa(c.Display.MaxLogsView), set: whole(&c.Display.MaxLogsView)},

		{group: "Budget", name: "Budget alerts", on: &c.Budget.Enabled},
		{name: "Monthly budget", value: plain(c.Budget.MaxMonthlyCost), unit: " " + c.Pricing.Currency, set: func(s string) string {
			v, err := strconv.ParseFloat(s, 64)
			if err != nil || !(v > 0) || math.IsInf(v, 0) {
				return "Type an amount above 0"
			}
			c.Budget.MaxMonthlyCost = v
			return ""
		}},
		{name: "Alert at", value: plain(math.Round(c.Budget.AlertThreshold*1000) / 10), unit: "% of the budget", set: func(s string) string {
			v, err := strconv.ParseFloat(s, 64)
			if err != nil || !(v > 0 && v <= 100) {
				return "Type a percentage from 1 to 100"
			}
			c.Budget.AlertThreshold = v / 100
			return ""
		}},
		{name: "Warn about a request above", value: strconv.Itoa(c.Budget.WasteThresholdTokens), unit: " tokens", set: whole(&c.Budget.WasteThresholdTokens)},
	}, append(exports,
		setting{name: "Reset settings", hint: "Back to the defaults", danger: true, do: func() {
			d.ask = &question{"Reset every setting, prices too, and stop the watchers? Press y to reset", func() {
				*c = model.DefaultConfig()
				d.save("Settings are back to the defaults")
			}}
		}},
		setting{name: "Clear all logs", hint: "Cannot be undone", danger: true, do: func() {
			d.ask = &question{"Delete all " + count(float64(len(d.entries))) + " logs? This cannot be undone. Press y to delete", func() {
				captured(d.env.Clear)
				d.reload()
				if n := len(d.entries); n > 0 {
					d.warn(count(float64(n)) + " logs could not be deleted")
				} else {
					d.say("All logs are deleted")
				}
			}}
		}},
	)...)
}

func plain(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func (d *dashboard) change(s setting) {
	switch {
	case s.do != nil:
		s.do()
	case s.on != nil:
		*s.on = !*s.on
		state := " is off"
		if *s.on {
			state = " is on"
		}
		d.save(s.name + state)
	default:
		d.typing, d.buf = typingSetting, s.value
	}
}

// save writes the settings, then works the logs out again: the time zone,
// default model and prices change what they add up to.
func (d *dashboard) save(done string) {
	if err := d.env.Save(); err != nil {
		d.warn("Not saved: " + err.Error())
		return
	}
	d.reload()
	d.say(done)
}

// captured runs fn and returns the last line it printed. Printing straight to
// the terminal would write over the dashboard.
func captured(fn func()) string {
	r, w, err := os.Pipe()
	if err != nil {
		fn()
		return ""
	}
	old := os.Stdout
	os.Stdout = w
	done := make(chan []byte)
	go func() {
		out, _ := io.ReadAll(r)
		done <- out
	}()
	func() {
		defer func() { os.Stdout = old; w.Close() }()
		fn()
	}()
	out := <-done
	r.Close()
	lines := strings.Split(string(bytes.TrimSpace(out)), "\n")
	return oneLine(lines[len(lines)-1])
}
