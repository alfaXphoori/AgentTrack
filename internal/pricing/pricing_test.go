package pricing

import (
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/model"
)

// TestMain keeps the package off the network and out of the real data dir:
// every remote price list is off unless a test serves one locally.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "atrack-pricing-test-")
	if err != nil {
		panic(err)
	}
	os.Setenv("ATRACK_HOME", home)
	os.Setenv("ATRACK_OPENROUTER_MODELS_URL", "off")
	os.Setenv("ATRACK_LITELLM_PRICES_URL", "off")
	os.Setenv("ATRACK_MODELSDEV_URL", "off")
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

// isolateHome gives the test its own data dir, so price caches do not leak
// between tests.
func isolateHome(t *testing.T) {
	t.Helper()
	t.Setenv("ATRACK_HOME", t.TempDir())
}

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
	Reset()
	t.Cleanup(Reset)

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
		if info, err := os.Stat(priceSources[0].cachePath()); err != nil || info.Mode().Perm() != 0600 {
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
func TestLogCostPricesCacheTokens(t *testing.T) {
	cfg := model.Config{Pricing: model.PricingConfig{Models: map[string]model.ModelPrice{
		"known":   {InputPer1K: 3, OutputPer1K: 15, CacheReadPer1K: 0.3, CacheWritePer1K: 3.75},
		"unknown": {InputPer1K: 2, OutputPer1K: 8},
	}}}
	e := model.LogEntry{TokensIn: 1000, TokensOut: 1000, CacheTokens: 10000, CacheWriteTokens: 2000}
	e.Model = "known"
	if c, _ := LogCost(cfg, e); !near(c, 3+15+3+7.5) {
		t.Fatalf("known cost = %v", c)
	}
	e.Model = "unknown"
	if c, _ := LogCost(cfg, e); !near(c, 2+8+2+5) {
		t.Fatalf("fallback cost = %v", c)
	}
}

// LogCost uses only the config it is given: an entry without a model is
// priced as that config's default model, matched case-insensitively.
func TestLogCostUsesGivenConfig(t *testing.T) {
	e := model.LogEntry{TokensIn: 1000}
	cfg := model.Config{DefaultModel: "Mine", Pricing: model.PricingConfig{Models: map[string]model.ModelPrice{
		"mine": {InputPer1K: 7},
	}}}
	if c, ok := LogCost(cfg, e); !ok || !near(c, 7) {
		t.Fatalf("cost = %v (ok=%v), want 7 at the default model's price", c, ok)
	}
	cfg.DefaultModel = "no-such-model"
	if c, ok := LogCost(cfg, e); ok || c != 0 {
		t.Fatalf("unknown model priced: %v", c)
	}
}

func resetMemOnly() {
	priceMem.Lock()
	priceMem.c = nil
	priceMem.Unlock()
}

func TestOpenRouterNameCandidates(t *testing.T) {
	for in, want := range map[string]string{
		"claude-opus-5-5":            "claude-opus-5.5",
		"claude-sonnet-4-5-20250929": "claude-sonnet-4.5",
		"claude-opus-5-5[1m]":        "claude-opus-5.5",
		"gpt-5":                      "gpt-5",
	} {
		got := modelNameCandidates(in)
		if got[len(got)-1] != want {
			t.Errorf("%s -> %v, want last %s", in, got, want)
		}
	}
}

func TestFindModelPriceMatchesClaudeCodeIDs(t *testing.T) {
	newPricingServer(t)
	if _, ok := Find(nil, "claude-x"); !ok {
		t.Fatal("exact id not found")
	}
	if _, ok := Find(nil, "claude-x-20990101"); !ok {
		t.Fatal("dated id not found")
	}
}

// jsonServer serves body and counts requests.
func jsonServer(t *testing.T, body string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

const liteLLMFixture = `{
 "sample_spec": {"input_cost_per_token": 0.0},
 "claude-opus-5-5": {"input_cost_per_token": 4e-06, "output_cost_per_token": 2e-05,
   "cache_read_input_token_cost": 2e-07, "cache_creation_input_token_cost": 5e-06, "mode": "chat"},
 "gemini/gemini-9-pro": {"input_cost_per_token": 1e-06, "output_cost_per_token": 8e-06},
 "vertex_ai/gemini-9-pro": {"input_cost_per_token": 2e-06, "output_cost_per_token": 9e-06},
 "text-embedding-x": {"input_cost_per_token": 1e-07, "output_cost_per_token": 0},
 "image-model": {"output_cost_per_image": 0.04}
}`

func TestParseLiteLLMPrices(t *testing.T) {
	p, err := parseLiteLLMPrices(strings.NewReader(liteLLMFixture))
	if err != nil {
		t.Fatal(err)
	}
	if got := p["claude-opus-5-5"]; !near(got.InputPer1K, 0.004) || !near(got.OutputPer1K, 0.02) || !near(got.CacheReadPer1K, 0.0002) || !near(got.CacheWritePer1K, 0.005) {
		t.Fatalf("claude-opus-5-5 = %+v", got)
	}
	// The short name comes from the first prefixed entry in sorted order.
	if got := p["gemini-9-pro"]; !near(got.InputPer1K, 0.001) {
		t.Fatalf("gemini-9-pro = %+v", got)
	}
	if _, ok := p["sample_spec"]; ok {
		t.Fatal("sample_spec parsed as a model")
	}
	if _, ok := p["image-model"]; ok {
		t.Fatal("a model without token prices was kept")
	}
}

const modelsDevFixture = `{
 "aaa-reseller": {"models": {"grok-9": {"cost": {"input": 9, "output": 9}}}},
 "xai": {"models": {"grok-9": {"cost": {"input": 2, "output": 6, "cache_read": 0.5}}}},
 "google-vertex": {"models": {"claude-x@20990101": {"cost": {"input": 3, "output": 15, "cache_read": 0.3, "cache_write": 3.75}}}},
 "free": {"models": {"no-cost": {}}}
}`

func TestParseModelsDevPrices(t *testing.T) {
	p, err := parseModelsDevPrices(strings.NewReader(modelsDevFixture))
	if err != nil {
		t.Fatal(err)
	}
	if got := p["grok-9"]; !near(got.InputPer1K, 0.002) || !near(got.OutputPer1K, 0.006) || !near(got.CacheReadPer1K, 0.0005) {
		t.Fatalf("grok-9 = %+v, want the first-party xai price", got)
	}
	if got := p["claude-x"]; !near(got.CacheWritePer1K, 0.00375) {
		t.Fatalf("claude-x (from model@date) = %+v", got)
	}
	if _, ok := p["no-cost"]; ok {
		t.Fatal("a model without cost was kept")
	}
}

// Sources are tried in order and a later one is only fetched when the
// earlier ones lack the model; with every source off, the built-in table
// still prices well-known models.
func TestFindModelPriceFallsThroughSources(t *testing.T) {
	ps := newPricingServer(t) // OpenRouter: only claude-x
	lite, liteHits := jsonServer(t, liteLLMFixture)
	dev, devHits := jsonServer(t, modelsDevFixture)
	t.Setenv("ATRACK_LITELLM_PRICES_URL", lite.URL)
	t.Setenv("ATRACK_MODELSDEV_URL", dev.URL)

	if _, src, ok := remotePrice("claude-x"); !ok || src != "OpenRouter" || liteHits.Load() != 0 {
		t.Fatalf("claude-x from %q (ok=%v), LiteLLM fetched %d times", src, ok, liteHits.Load())
	}
	if p, src, ok := remotePrice("claude-opus-5-5-20990101"); !ok || src != "LiteLLM" || !near(p.InputPer1K, 0.004) || devHits.Load() != 0 {
		t.Fatalf("claude-opus-5-5 from %q (ok=%v)", src, ok)
	}
	if _, src, ok := remotePrice("grok-9"); !ok || src != "models.dev" {
		t.Fatalf("grok-9 from %q (ok=%v)", src, ok)
	}
	_ = ps

	t.Setenv("ATRACK_OPENROUTER_MODELS_URL", "off")
	t.Setenv("ATRACK_LITELLM_PRICES_URL", "off")
	t.Setenv("ATRACK_MODELSDEV_URL", "off")
	p, ok := Find(nil, "claude-opus-5-5")
	if !ok || p != builtinPrices["claude-opus-5-5"] {
		t.Fatalf("built-in fallback = %+v (ok=%v)", p, ok)
	}
	if _, ok := Find(nil, "no-such-model"); ok {
		t.Fatal("unknown model priced")
	}
}

func TestBuiltinPricesAreSane(t *testing.T) {
	if len(builtinPrices) < 30 {
		t.Fatalf("only %d built-in prices", len(builtinPrices))
	}
	for name, p := range builtinPrices {
		if name != strings.ToLower(name) || p.InputPer1K <= 0 || p.OutputPer1K < p.InputPer1K ||
			p.CacheReadPer1K > p.InputPer1K || p.InputPer1K > 1 {
			t.Errorf("%s: implausible price %+v", name, p)
		}
	}
}
