package app

import (
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

// pricingServer serves an OpenRouter-style model list and counts requests;
// failing makes it answer 500.
type pricingServer struct {
	hits    atomic.Int32
	failing atomic.Bool
	price   atomic.Value // prompt price string
}

func newPricingServer(t *testing.T) *pricingServer {
	t.Helper()
	isolateHome(t)
	loadConfig()
	resetOpenRouterPricing()
	t.Cleanup(resetOpenRouterPricing)

	ps := &pricingServer{}
	ps.price.Store("0.000003")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ps.hits.Add(1)
		if ps.failing.Load() {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		w.Write([]byte(`{"data":[{"id":"anthropic/claude-x","pricing":{"prompt":"` + ps.price.Load().(string) +
			`","completion":"0.000015","input_cache_read":"0.0000003","input_cache_write":"0.00000375"}}]}`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("ATRACK_OPENROUTER_MODELS_URL", srv.URL)
	return ps
}

func setPricingNow(t *testing.T, at *time.Time) {
	prev := pricingNow
	pricingNow = func() time.Time { return *at }
	t.Cleanup(func() { pricingNow = prev })
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestOpenRouterPricesAreCachedForADay(t *testing.T) {
	ps := newPricingServer(t)
	now := time.Now()
	setPricingNow(t, &now)

	if p := loadOpenRouterPricing()["claude-x"]; !near(p.InputPer1K, 0.003) || !near(p.CacheReadPer1K, 0.0003) || !near(p.CacheWritePer1K, 0.00375) {
		t.Fatalf("price = %+v", p)
	}
	// Another process (fresh memory) uses the file, not the network.
	resetMemOnly()
	loadOpenRouterPricing()
	now = now.Add(23 * time.Hour)
	loadOpenRouterPricing()
	if n := ps.hits.Load(); n != 1 {
		t.Fatalf("%d fetches within the TTL, want 1", n)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(openRouterCachePath()); err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("cache file mode %v (err %v)", info.Mode().Perm(), err)
		}
	}

	// After a day a long-running process sees new prices.
	ps.price.Store("0.000004")
	now = now.Add(2 * time.Hour)
	if p := loadOpenRouterPricing()["claude-x"]; !near(p.InputPer1K, 0.004) || ps.hits.Load() != 2 {
		t.Fatalf("after TTL: price %+v, fetches %d", p, ps.hits.Load())
	}
}

// A failed fetch keeps the last prices and is retried with a growing backoff,
// not on every call (the old cache was never retried in a running process).
func TestOpenRouterFailureBacksOff(t *testing.T) {
	ps := newPricingServer(t)
	now := time.Now()
	setPricingNow(t, &now)

	loadOpenRouterPricing() // ok
	ps.failing.Store(true)
	now = now.Add(25 * time.Hour)
	if p := loadOpenRouterPricing()["claude-x"]; !near(p.InputPer1K, 0.003) {
		t.Fatalf("stale prices dropped on failure: %+v", p)
	}
	loadOpenRouterPricing()
	now = now.Add(9 * time.Minute)
	loadOpenRouterPricing()
	if n := ps.hits.Load(); n != 2 {
		t.Fatalf("%d fetches, want 2 (no retry within 10 minutes)", n)
	}
	now = now.Add(2 * time.Minute) // 11 minutes after the failure
	loadOpenRouterPricing()
	if n := ps.hits.Load(); n != 3 {
		t.Fatalf("%d fetches, want a retry after 10 minutes", n)
	}
	now = now.Add(15 * time.Minute) // second failure: wait 20 minutes
	loadOpenRouterPricing()
	if n := ps.hits.Load(); n != 3 {
		t.Fatalf("%d fetches, want backoff doubled to 20 minutes", n)
	}
	ps.failing.Store(false)
	now = now.Add(6 * time.Minute)
	loadOpenRouterPricing()
	resetMemOnly()
	now = now.Add(time.Minute)
	loadOpenRouterPricing() // fresh again: no fetch
	if n := ps.hits.Load(); n != 4 {
		t.Fatalf("%d fetches, want 4", n)
	}
}

func TestOpenRouterOffNeverFetches(t *testing.T) {
	ps := newPricingServer(t)
	t.Setenv("ATRACK_OPENROUTER_MODELS_URL", "off")
	if p := loadOpenRouterPricing(); len(p) != 0 || ps.hits.Load() != 0 {
		t.Fatal("pricing sync off must not fetch")
	}
}

// Cache reads and writes are priced (N1): at the model's own rates when
// known, else at 0.1x / 1.25x the input rate.
func TestCalculateLogCostPricesCacheTokens(t *testing.T) {
	isolateHome(t)
	loadConfig()
	config.Pricing.Models = map[string]ModelPrice{
		"known":   {InputPer1K: 3, OutputPer1K: 15, CacheReadPer1K: 0.3, CacheWritePer1K: 3.75},
		"unknown": {InputPer1K: 2, OutputPer1K: 8},
	}
	e := LogEntry{TokensIn: 1000, TokensOut: 1000, CacheTokens: 10000, CacheWriteTokens: 2000}
	e.Model = "known"
	if c, _ := calculateLogCost(e); !near(c, 3+15+3+7.5) {
		t.Fatalf("known cost = %v", c)
	}
	e.Model = "unknown"
	if c, _ := calculateLogCost(e); !near(c, 2+8+2+5) {
		t.Fatalf("fallback cost = %v", c)
	}
}

func TestConfigSetCacheRate(t *testing.T) {
	isolateHome(t)
	loadConfig()
	model, field, ok := parsePricingKey("pricing.My Model.cache_write_per_1k")
	if !ok || model != "My Model" || field != "cache_write_per_1k" {
		t.Fatalf("parsePricingKey = %q %q %v", model, field, ok)
	}
	var p ModelPrice
	*priceField(&p, "cache_read_per_1k") = 0.5
	if p.CacheReadPer1K != 0.5 || p.InputPer1K != 0 {
		t.Fatalf("priceField set the wrong rate: %+v", p)
	}
}

func resetMemOnly() {
	openRouterMem.Lock()
	openRouterMem.c = nil
	openRouterMem.Unlock()
}

func TestOpenRouterNameCandidates(t *testing.T) {
	for in, want := range map[string]string{
		"claude-opus-5-5":            "claude-opus-5.5",
		"claude-sonnet-4-5-20250929": "claude-sonnet-4.5",
		"claude-opus-5-5[1m]":        "claude-opus-5.5",
		"gpt-5":                      "gpt-5",
	} {
		got := openRouterNameCandidates(in)
		if got[len(got)-1] != want {
			t.Errorf("%s -> %v, want last %s", in, got, want)
		}
	}
}

func TestFindModelPriceMatchesClaudeCodeIDs(t *testing.T) {
	newPricingServer(t)
	if _, ok := findModelPrice("claude-x"); !ok {
		t.Fatal("exact id not found")
	}
	config.Pricing.Models = nil
	if _, ok := findModelPrice("claude-x-20990101"); !ok {
		t.Fatal("dated id not found")
	}
}
