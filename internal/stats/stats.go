// Package stats totals log entries for reports and the dashboard.
package stats

import (
	"sort"
	"strings"

	"github.com/alfaXphoori/AgentTrack/internal/model"
	"github.com/alfaXphoori/AgentTrack/internal/pricing"
	"github.com/alfaXphoori/AgentTrack/internal/storage"
)

// ModelRow is one model's totals.
type ModelRow struct {
	Model     string
	Logs      int
	TokensIn  int
	TokensOut int
	Cost      float64
	HasCost   bool
}

// ByModel totals logs per model (an entry without a model counts as cfg's
// default model), most-used first, priced with cfg.
func ByModel(cfg model.Config, logs []model.LogEntry) []ModelRow {
	statsByModel := make(map[string]*ModelRow)
	for _, log := range logs {
		name := storage.EntryModel(log, cfg.DefaultModel)
		if statsByModel[name] == nil {
			statsByModel[name] = &ModelRow{Model: name}
		}
		row := statsByModel[name]
		row.Logs++
		row.TokensIn += log.TokensIn
		row.TokensOut += log.TokensOut
		if cost, ok := pricing.LogCost(cfg, log); ok {
			row.Cost += cost
			row.HasCost = true
		}
	}

	var rows []ModelRow
	for _, row := range statsByModel {
		rows = append(rows, *row)
	}

	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Logs == rows[j].Logs {
			return NameLess(rows[i].Model, rows[j].Model)
		}
		return rows[i].Logs > rows[j].Logs
	})

	return rows
}

// Count is how many times one name occurs.
type Count struct {
	Name  string
	Count int
}

// NameLess orders names case-insensitively, then exactly, so names that
// differ only in case still have a fixed order.
func NameLess(a, b string) bool {
	if la, lb := strings.ToLower(a), strings.ToLower(b); la != lb {
		return la < lb
	}
	return a < b
}

// SortCounts lists counts highest first, equal counts by NameLess, so the
// order never depends on map iteration.
func SortCounts(counts map[string]int) []Count {
	rows := make([]Count, 0, len(counts))
	for name, n := range counts {
		rows = append(rows, Count{name, n})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Count != rows[j].Count {
			return rows[i].Count > rows[j].Count
		}
		return NameLess(rows[i].Name, rows[j].Name)
	})
	return rows
}
