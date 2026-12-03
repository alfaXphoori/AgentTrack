package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/model"
)

func TestReportPeriodFilter(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 3, 15, 4, 5, 0, loc) // a Thursday
	logs := []model.LogEntry{
		{Timestamp: "2026-11-30 09:00:00", Message: "mon"},      // this week (Monday)
		{Timestamp: "2026-11-29 23:59:59", Message: "prev-sun"}, // last week, last month
		{Timestamp: "2026-12-01 08:00:00", Message: "dec1"},     // this month
		{Timestamp: "2026-12-03 00:00:01", Message: "today"},    // today
		{Timestamp: "2026-10-15 12:00:00", Message: "october"},  // older
	}
	cases := map[string]string{
		"today":      "today",
		"TODAY":      "today",
		"week":       "mon,dec1,today",
		"month":      "dec1,today",
		"all":        "mon,prev-sun,dec1,today,october",
		"2026-10-15": "october",
	}
	oldConfig := config
	config = model.DefaultConfig()
	config.Timezone = "UTC"
	defer func() { config = oldConfig }()

	for period, want := range cases {
		f, err := reportPeriodFilter(period, now)
		if err != nil {
			t.Fatalf("%s: %v", period, err)
		}
		if got := strings.Join(messages(filterLogs(logs, model.FilterOptions{DateFilter: f})), ","); got != want {
			t.Errorf("%s: got %q, want %q", period, got, want)
		}
	}
	if _, err := reportPeriodFilter("yesterday", now); err == nil {
		t.Error("unknown timeframe accepted")
	}
}

func TestConfigGetBudgetKeys(t *testing.T) {
	isolateHome(t)
	loadConfig()
	config.Budget.Enabled = true
	config.Budget.MaxMonthlyCost = 25.5
	config.Budget.AlertThreshold = 0.75
	config.Budget.WasteThresholdTokens = 1234
	for key, want := range map[string]string{
		"budget.enabled":                "true",
		"budget.max_monthly_cost":       "25.5",
		"budget.alert_threshold":        "0.75",
		"budget.waste_threshold_tokens": "1234",
	} {
		got, err := getConfigValue(key)
		if err != nil || got != want {
			t.Errorf("%s = %q (err %v), want %q", key, got, err, want)
		}
	}
}

func TestConfigSetCacheRate(t *testing.T) {
	isolateHome(t)
	loadConfig()
	modelName, field, ok := parsePricingKey("pricing.My Model.cache_write_per_1k")
	if !ok || modelName != "My Model" || field != "cache_write_per_1k" {
		t.Fatalf("parsePricingKey = %q %q %v", modelName, field, ok)
	}
	var p model.ModelPrice
	*priceField(&p, "cache_read_per_1k") = 0.5
	if p.CacheReadPer1K != 0.5 || p.InputPer1K != 0 {
		t.Fatalf("priceField set the wrong rate: %+v", p)
	}
}
