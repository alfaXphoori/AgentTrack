package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// OpenRouter price cache
//
// Prices from OpenRouter's model list are kept on disk for a day, so a short
// `atrack` run does not go to the network each time, and a long-running
// watcher picks up new prices without a restart. A failed fetch is retried
// after a backoff (10 minutes, doubling up to 6 hours) while the last prices
// that were fetched stay in use.
// ---------------------------------------------------------------------------

const (
	openRouterCacheTTL = 24 * time.Hour
	openRouterRetryMin = 10 * time.Minute
	openRouterRetryMax = 6 * time.Hour

	// Cache rates used when neither the config nor OpenRouter gives one, as
	// shares of the input rate. They follow Anthropic's (reads 0.1x, 5-minute
	// writes 1.25x), whose models report the most cache tokens; OpenAI and
	// Google bill cache reads at 0.1x to 0.5x and report no writes.
	defaultCacheReadShare  = 0.1
	defaultCacheWriteShare = 1.25
)

// pricingNow is replaced in tests.
var pricingNow = time.Now

type openRouterCache struct {
	URL       string                `json:"url"`
	FetchedAt time.Time             `json:"fetched_at,omitzero"`
	Prices    map[string]ModelPrice `json:"prices,omitempty"`
	Failures  int                   `json:"failures,omitempty"`
	RetryAt   time.Time             `json:"retry_at,omitzero"`
}

var openRouterMem struct {
	sync.Mutex
	c *openRouterCache
}

func openRouterModelsURL() string {
	if url := os.Getenv("ATRACK_OPENROUTER_MODELS_URL"); url != "" {
		return url
	}
	return "https://openrouter.ai/api/v1/models"
}

func openRouterCachePath() string {
	return filepath.Join(getAppDir(), "cache", "openrouter_models.json")
}

func readOpenRouterCache() *openRouterCache {
	data, err := os.ReadFile(openRouterCachePath())
	if err != nil {
		return nil
	}
	var c openRouterCache
	if json.Unmarshal(data, &c) != nil {
		return nil
	}
	return &c
}

// writeOpenRouterCache saves c atomically; other atrack processes may read it
// at the same time.
func writeOpenRouterCache(c *openRouterCache) {
	p := openRouterCachePath()
	if os.MkdirAll(filepath.Dir(p), privateDirPerm) != nil {
		return
	}
	data, err := json.Marshal(c)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".openrouter-*")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr == nil && cerr == nil {
		_ = os.Chmod(tmp.Name(), privateFilePerm)
		_ = os.Rename(tmp.Name(), p)
	}
}

// loadOpenRouterPricing returns OpenRouter prices by lower-case model id and
// alias, from the cache when it is fresh, fetching otherwise.
func loadOpenRouterPricing() map[string]ModelPrice {
	url := openRouterModelsURL()
	if strings.EqualFold(url, "off") {
		return nil
	}
	openRouterMem.Lock()
	defer openRouterMem.Unlock()

	now := pricingNow()
	c := openRouterMem.c
	if c == nil || c.URL != url || !c.fresh(now) {
		// Another process may have refreshed the file meanwhile.
		if disk := readOpenRouterCache(); disk != nil && disk.URL == url {
			c = disk
		} else if c == nil || c.URL != url {
			c = &openRouterCache{URL: url}
		}
	}
	if !c.fresh(now) && !now.Before(c.RetryAt) {
		if _, aliases, err := fetchOpenRouterPricingData(); err == nil {
			c = &openRouterCache{URL: url, FetchedAt: now, Prices: aliases}
		} else {
			c.Failures++
			backoff := openRouterRetryMax
			if c.Failures <= 16 {
				backoff = min(openRouterRetryMin<<(c.Failures-1), openRouterRetryMax)
			}
			c.RetryAt = now.Add(backoff)
		}
		writeOpenRouterCache(c)
	}
	openRouterMem.c = c
	return c.Prices
}

func (c *openRouterCache) fresh(now time.Time) bool {
	return !c.FetchedAt.IsZero() && now.Sub(c.FetchedAt) < openRouterCacheTTL && !now.Before(c.FetchedAt)
}

// resetOpenRouterPricing drops the cached prices, in memory and on disk.
func resetOpenRouterPricing() {
	openRouterMem.Lock()
	openRouterMem.c = nil
	openRouterMem.Unlock()
	_ = os.Remove(openRouterCachePath())
}

// cacheRates returns the per-1K rates for cache reads and writes, falling back
// to shares of the input rate when the rate is unknown (0).
func (p ModelPrice) cacheRates() (read, write float64) {
	read, write = p.CacheReadPer1K, p.CacheWritePer1K
	if read == 0 {
		read = p.InputPer1K * defaultCacheReadShare
	}
	if write == 0 {
		write = p.InputPer1K * defaultCacheWriteShare
	}
	return read, write
}

var (
	modelDateSuffixRe = regexp.MustCompile(`-\d{8}$`)
	modelVersionRe    = regexp.MustCompile(`-(\d+)-(\d+)$`)
)

// openRouterNameCandidates lists the names to look a model up by in
// OpenRouter's list: as logged, then without a date suffix and with a dashed
// version written as OpenRouter does ("claude-sonnet-4-5-20250929" ->
// "claude-sonnet-4.5").
func openRouterNameCandidates(model string) []string {
	name := strings.ToLower(strings.TrimSpace(model))
	name = strings.TrimSuffix(name, "[1m]")
	out := []string{name}
	base := modelDateSuffixRe.ReplaceAllString(name, "")
	if base != name {
		out = append(out, base)
	}
	if dotted := modelVersionRe.ReplaceAllString(base, "-$1.$2"); dotted != base {
		out = append(out, dotted)
	}
	return out
}
