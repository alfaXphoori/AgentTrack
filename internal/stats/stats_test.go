package stats

import (
	"reflect"
	"testing"

	"github.com/alfaXphoori/AgentTrack/internal/model"
)

// Rows are per model (the default model for entries without one), most used
// first and by name on ties, priced with the given config.
func TestByModel(t *testing.T) {
	cfg := model.Config{DefaultModel: "def", Pricing: model.PricingConfig{Models: map[string]model.ModelPrice{
		"b": {InputPer1K: 1},
	}}}
	rows := ByModel(cfg, []model.LogEntry{
		{Model: "b", TokensIn: 1000}, {Model: "b", TokensOut: 5}, {TokensIn: 3}, {Model: "A"},
	})
	if len(rows) != 3 || rows[0].Model != "b" || rows[1].Model != "A" || rows[2].Model != "def" {
		t.Fatalf("rows = %+v", rows)
	}
	if b := rows[0]; b.Logs != 2 || b.TokensIn != 1000 || b.TokensOut != 5 || !b.HasCost || b.Cost != 1 {
		t.Fatalf("b = %+v", b)
	}
	if rows[2].TokensIn != 3 || rows[2].HasCost {
		t.Fatalf("default-model row = %+v", rows[2])
	}
}

func TestSortCountsBreaksTiesByName(t *testing.T) {
	got := SortCounts(map[string]int{"b": 2, "Perf": 1, "auto": 1, "Bugfix": 3, "ops": 1, "a": 2, "Ops": 1})
	want := []Count{{"Bugfix", 3}, {"a", 2}, {"b", 2}, {"auto", 1}, {"Ops", 1}, {"ops", 1}, {"Perf", 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SortCounts = %v, want %v", got, want)
	}
}

// Models that differ only in case are separate rows; with equal Logs they
// still come out in one fixed order (case-insensitive, then exact).
func TestByModelTiesDifferingOnlyInCase(t *testing.T) {
	logs := []model.LogEntry{
		{Model: "gpt"}, {Model: "GPT"}, {Model: "Gpt"}, {Model: "claude"}, {Model: "Claude"},
		{Model: "b"}, {Model: "B"}, {Model: "top"}, {Model: "top"},
	}
	want := []string{"top", "B", "b", "Claude", "claude", "GPT", "Gpt", "gpt"}
	for range 20 {
		rows := ByModel(model.Config{DefaultModel: "def"}, logs)
		var got []string
		for _, r := range rows {
			got = append(got, r.Model)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ByModel order = %v, want %v", got, want)
		}
	}
}
