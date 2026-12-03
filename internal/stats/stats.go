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
			return strings.ToLower(rows[i].Model) < strings.ToLower(rows[j].Model)
		}
		return rows[i].Logs > rows[j].Logs
	})

	return rows
}
