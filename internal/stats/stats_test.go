package stats

import (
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
