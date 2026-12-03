package tui

import (
	"testing"

	"github.com/alfaXphoori/AgentTrack/internal/model"
)

// The dashboard reads the default model and time zone from the config it
// was given, including changes made after it started.
func TestDashboardUsesGivenConfig(t *testing.T) {
	cfg := model.DefaultConfig()
	cfg.DefaultModel = "mine"
	cfg.Timezone = "Asia/Bangkok"
	d := &dashboard{env: Env{Config: &cfg}, cfg: &cfg}

	if got := d.entryModel(model.LogEntry{}); got != "mine" {
		t.Fatalf("entryModel = %q", got)
	}
	ts, err := d.parseTimestamp("2026-12-01 07:00:00")
	if err != nil || ts.UTC().Hour() != 0 {
		t.Fatalf("parseTimestamp = %v (%v), want 00:00 UTC", ts, err)
	}
	logs := []model.LogEntry{{Model: "x"}, {}}
	if got := d.filter().Apply(logs, model.FilterOptions{Model: "mine"}); len(got) != 1 {
		t.Fatalf("filter by default model kept %d entries", len(got))
	}

	cfg.DefaultModel = "changed" // Settings tab edits the config in place
	if got := d.entryModel(model.LogEntry{}); got != "changed" {
		t.Fatalf("entryModel after edit = %q", got)
	}
}
