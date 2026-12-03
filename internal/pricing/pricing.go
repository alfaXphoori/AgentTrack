// Package pricing prices log entries: it finds a model's rates in the config,
// in remote price lists cached on disk, or in a built-in table.
package pricing

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/model"
	"github.com/alfaXphoori/AgentTrack/internal/paths"
	"github.com/alfaXphoori/AgentTrack/internal/storage"
)

// ---------------------------------------------------------------------------
// Model prices
//
// Find looks a model up in order:
//  1. the config (pricing.<model>.*);
//  2. remote price lists, each fetched only when the ones before it lack the
//     model: OpenRouter, LiteLLM's modelNameprices_and_context_window.json, and
//     models.dev;
//  3. builtinPrices, a snapshot for when nothing could be fetched.
//
// Each remote list is kept on disk for a day (<data dir>/cache/, 0600), so a
// short `atrack` run does not go to the network each time and a long-running
// watcher picks up new prices without a restart. A failed fetch is retried
// after a backoff (10 minutes, doubling up to 6 hours) while the last prices
// fetched stay in use. Setting a source's URL variable to "off" disables it.
// ---------------------------------------------------------------------------

const (
	priceCacheTTL  = 24 * time.Hour
	priceRetryMin  = 10 * time.Minute
	priceRetryMax  = 6 * time.Hour
	priceFetchWait = 20 * time.Second
	priceMaxBytes  = 64 << 20

	// Cache rates used when no source gives one, as shares of the input
	// rate. They follow Anthropic's (reads 0.1x, 5-minute writes 1.25x),
	// whose models report the most cache tokens; OpenAI and Google bill
	// cache reads at 0.1x to 0.5x and report no writes.
	defaultCacheReadShare  = 0.1
	defaultCacheWriteShare = 1.25
)

// pricingNow is replaced in tests.
var pricingNow = time.Now

// priceSource is one remote price list.
type priceSource struct {
	Name       string // for messages
	EnvVar     string // overrides the URL; "off" disables the source
	DefaultURL string
	CacheFile  string
	// Parse turns the downloaded document into prices keyed by lower-case
	// model name (and aliases).
	Parse func(r io.Reader) (map[string]model.ModelPrice, error)
}

var priceSources = []priceSource{
	{
		Name:       "OpenRouter",
		EnvVar:     "ATRACK_OPENROUTER_MODELS_URL",
		DefaultURL: "https://openrouter.ai/api/v1/models",
		CacheFile:  "openrouter_models.json",
		Parse:      parseOpenRouterPrices,
	},
	{
		Name:       "LiteLLM",
		EnvVar:     "ATRACK_LITELLM_PRICES_URL",
		DefaultURL: "https://raw.githubusercontent.com/BerriAI/litellm/main/modelNameprices_and_context_window.json",
		CacheFile:  "litellm_prices.json",
		Parse:      parseLiteLLMPrices,
	},
	{
		Name:       "models.dev",
		EnvVar:     "ATRACK_MODELSDEV_URL",
		DefaultURL: "https://models.dev/api.json",
		CacheFile:  "modelsdev_prices.json",
		Parse:      parseModelsDevPrices,
	},
}

type priceCache struct {
	URL       string                      `json:"url"`
	FetchedAt time.Time                   `json:"fetched_at,omitzero"`
	Prices    map[string]model.ModelPrice `json:"prices,omitempty"`
	Failures  int                         `json:"failures,omitempty"`
	RetryAt   time.Time                   `json:"retry_at,omitzero"`
}

var priceMem struct {
	sync.Mutex
	c map[string]*priceCache // by CacheFile
}

func (s priceSource) url() string {
	if u := os.Getenv(s.EnvVar); u != "" {
		return u
	}
	return s.DefaultURL
}

func (s priceSource) cachePath() string {
	return filepath.Join(paths.AppDir(), "cache", s.CacheFile)
}

func (s priceSource) readCache() *priceCache {
	data, err := os.ReadFile(s.cachePath())
	if err != nil {
		return nil
	}
	var c priceCache
	if json.Unmarshal(data, &c) != nil {
		return nil
	}
	return &c
}

// writeCache saves c atomically; other atrack processes may read it at the
// same time.
func (s priceSource) writeCache(c *priceCache) {
	p := s.cachePath()
	if os.MkdirAll(filepath.Dir(p), paths.PrivateDirPerm) != nil {
		return
	}
	data, err := json.Marshal(c)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".prices-*")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr == nil && cerr == nil {
		_ = os.Chmod(tmp.Name(), paths.PrivateFilePerm)
		_ = os.Rename(tmp.Name(), p)
	}
}

func (s priceSource) fetch(url string) (map[string]model.ModelPrice, error) {
	client := &http.Client{Timeout: priceFetchWait}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: unexpected status %s", s.Name, resp.Status)
	}
	return s.Parse(io.LimitReader(resp.Body, priceMaxBytes))
}

// load returns the source's prices, from the cache when it is fresh and
// fetching otherwise.
func (s priceSource) load() map[string]model.ModelPrice {
	url := s.url()
	if strings.EqualFold(url, "off") {
		return nil
	}
	priceMem.Lock()
	defer priceMem.Unlock()
	if priceMem.c == nil {
		priceMem.c = map[string]*priceCache{}
	}

	now := pricingNow()
	c := priceMem.c[s.CacheFile]
	if c == nil || c.URL != url || !c.fresh(now) {
		// Another process may have refreshed the file meanwhile.
		if disk := s.readCache(); disk != nil && disk.URL == url {
			c = disk
		} else if c == nil || c.URL != url {
			c = &priceCache{URL: url}
		}
	}
	if !c.fresh(now) && !now.Before(c.RetryAt) {
		if prices, err := s.fetch(url); err == nil {
			c = &priceCache{URL: url, FetchedAt: now, Prices: prices}
		} else {
			c.Failures++
			backoff := priceRetryMax
			if c.Failures <= 16 {
				backoff = min(priceRetryMin<<(c.Failures-1), priceRetryMax)
			}
			c.RetryAt = now.Add(backoff)
		}
		s.writeCache(c)
	}
	priceMem.c[s.CacheFile] = c
	return c.Prices
}

func (c *priceCache) fresh(now time.Time) bool {
	return !c.FetchedAt.IsZero() && now.Sub(c.FetchedAt) < priceCacheTTL && !now.Before(c.FetchedAt)
}

// Reset drops every cached price list, in memory and on disk.
func Reset() {
	priceMem.Lock()
	priceMem.c = nil
	priceMem.Unlock()
	for _, s := range priceSources {
		_ = os.Remove(s.cachePath())
	}
}

// loadOpenRouterPricing returns OpenRouter's prices (see priceSource.load).
func loadOpenRouterPricing() map[string]model.ModelPrice { return priceSources[0].load() }

// remotePrice looks model up in the remote lists, in order.
func remotePrice(name string) (model.ModelPrice, string, bool) {
	names := modelNameCandidates(name)
	for _, s := range priceSources {
		prices := s.load()
		for _, name := range names {
			if p, ok := prices[name]; ok {
				return p, s.Name, true
			}
		}
	}
	return model.ModelPrice{}, "", false
}

func builtinPrice(name string) (model.ModelPrice, bool) {
	for _, n := range modelNameCandidates(name) {
		if p, ok := builtinPrices[n]; ok {
			return p, true
		}
	}
	return model.ModelPrice{}, false
}

// ---------------------------------------------------------------------------
// Parsers
// ---------------------------------------------------------------------------

func parseOpenRouterPrices(r io.Reader) (map[string]model.ModelPrice, error) {
	var payload openRouterModels
	if err := json.NewDecoder(r).Decode(&payload); err != nil {
		return nil, err
	}
	_, aliases := openRouterPriceMaps(payload)
	return aliases, nil
}

// parseLiteLLMPrices reads LiteLLM's price list: one object per model name,
// with USD per token. Names without a provider prefix ("claude-opus-5-5")
// are the providers' own; prefixed ones ("gemini/gemini-2.5-pro") also
// register their last part when no unprefixed entry has it.
func parseLiteLLMPrices(r io.Reader) (map[string]model.ModelPrice, error) {
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return nil, err
	}
	type entry struct {
		Input      *float64 `json:"input_cost_per_token"`
		Output     *float64 `json:"output_cost_per_token"`
		CacheRead  *float64 `json:"cache_read_input_token_cost"`
		CacheWrite *float64 `json:"cache_creation_input_token_cost"`
	}
	per1K := func(v *float64) float64 {
		if v == nil {
			return 0
		}
		return *v * 1000
	}
	out := map[string]model.ModelPrice{}
	var prefixed []string
	for name, msg := range raw {
		if name == "sample_spec" {
			continue
		}
		var e entry
		if json.Unmarshal(msg, &e) != nil || (e.Input == nil && e.Output == nil) {
			continue
		}
		key := strings.ToLower(name)
		out[key] = model.ModelPrice{
			InputPer1K: per1K(e.Input), OutputPer1K: per1K(e.Output),
			CacheReadPer1K: per1K(e.CacheRead), CacheWritePer1K: per1K(e.CacheWrite),
		}
		if strings.Contains(key, "/") {
			prefixed = append(prefixed, key)
		}
	}
	sort.Strings(prefixed) // deterministic choice among providers
	for _, key := range prefixed {
		short := key[strings.LastIndex(key, "/")+1:]
		if _, ok := out[short]; !ok && short != "" {
			out[short] = out[key]
		}
	}
	return out, nil
}

// modelsDevFirstParty are providers whose prices are the model maker's own;
// they win over resellers listing the same model name.
var modelsDevFirstParty = []string{"anthropic", "openai", "google", "xai", "deepseek", "mistral", "moonshotai", "alibaba", "zai"}

// parseModelsDevPrices reads models.dev's api.json: providers, each with
// models whose cost is USD per million tokens.
func parseModelsDevPrices(r io.Reader) (map[string]model.ModelPrice, error) {
	var raw map[string]struct {
		Models map[string]struct {
			Cost *struct {
				Input      float64 `json:"input"`
				Output     float64 `json:"output"`
				CacheRead  float64 `json:"cache_read"`
				CacheWrite float64 `json:"cache_write"`
			} `json:"cost"`
		} `json:"models"`
	}
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return nil, err
	}
	order := append([]string{}, modelsDevFirstParty...)
	var rest []string
	for p := range raw {
		rest = append(rest, p)
	}
	sort.Strings(rest)
	order = append(order, rest...)

	out := map[string]model.ModelPrice{}
	for _, provider := range order {
		ids := make([]string, 0, len(raw[provider].Models))
		for id := range raw[provider].Models {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			m := raw[provider].Models[id]
			if m.Cost == nil {
				continue
			}
			p := model.ModelPrice{
				InputPer1K: m.Cost.Input / 1000, OutputPer1K: m.Cost.Output / 1000,
				CacheReadPer1K: m.Cost.CacheRead / 1000, CacheWritePer1K: m.Cost.CacheWrite / 1000,
			}
			key := strings.ToLower(id)
			key = key[strings.LastIndex(key, "/")+1:]
			if i := strings.IndexByte(key, '@'); i > 0 { // Vertex: "model@date"
				key = key[:i]
			}
			if _, ok := out[key]; !ok {
				out[key] = p
			}
		}
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Names and rates
// ---------------------------------------------------------------------------

var (
	modelDateSuffixRe = regexp.MustCompile(`-\d{8}$`)
	modelVersionRe    = regexp.MustCompile(`-(\d+)-(\d+)$`)
)

// modelNameCandidates lists the names to look a model up by: as logged, then
// without a date suffix, then with a dashed version dotted as OpenRouter
// writes it ("claude-sonnet-4-5-20250929" -> "claude-sonnet-4-5" ->
// "claude-sonnet-4.5").
func modelNameCandidates(modelName string) []string {
	name := strings.ToLower(strings.TrimSpace(modelName))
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

// cacheRates returns the per-1K rates for cache reads and writes, falling back
// to shares of the input rate when the rate is unknown (0).
func cacheRates(p model.ModelPrice) (read, write float64) {
	read, write = p.CacheReadPer1K, p.CacheWritePer1K
	if read == 0 {
		read = p.InputPer1K * defaultCacheReadShare
	}
	if write == 0 {
		write = p.InputPer1K * defaultCacheWriteShare
	}
	return read, write
}

// ---------------------------------------------------------------------------
// OpenRouter
// ---------------------------------------------------------------------------

type openRouterPricing struct {
	Prompt          string `json:"prompt"`
	Completion      string `json:"completion"`
	InputCacheRead  string `json:"input_cache_read"`
	InputCacheWrite string `json:"input_cache_write"`
}

type openRouterEntry struct {
	ID      string            `json:"id"`
	Pricing openRouterPricing `json:"pricing"`
}

type openRouterModels struct {
	Data []openRouterEntry `json:"data"`
}

func parseOpenRouterRate(raw string) float64 {
	if raw == "" {
		return 0
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0
	}
	return value * 1000
}

func registerOpenRouterAlias(prices map[string]model.ModelPrice, id string, price model.ModelPrice) {
	key := strings.ToLower(strings.TrimSpace(id))
	if key == "" {
		return
	}
	prices[key] = price
	if trimmed := strings.TrimPrefix(key, "~"); trimmed != key {
		prices[trimmed] = price
		key = trimmed
	}
	if idx := strings.LastIndex(key, "/"); idx >= 0 && idx+1 < len(key) {
		prices[key[idx+1:]] = price
	}
}

func FetchOpenRouter() (map[string]model.ModelPrice, map[string]model.ModelPrice, error) {
	url := priceSources[0].url()
	if strings.EqualFold(url, "off") {
		return nil, nil, fmt.Errorf("OpenRouter pricing sync is disabled via ATRACK_OPENROUTER_MODELS_URL=off")
	}

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("unexpected OpenRouter status: %s", resp.Status)
	}

	var payload openRouterModels
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, nil, err
	}
	canonical, aliases := openRouterPriceMaps(payload)
	return canonical, aliases, nil
}

// openRouterPriceMaps returns prices by OpenRouter id and by alias (id
// without the provider prefix or "~").
func openRouterPriceMaps(payload openRouterModels) (canonical, aliases map[string]model.ModelPrice) {
	canonical = make(map[string]model.ModelPrice)
	aliases = make(map[string]model.ModelPrice)
	for _, entry := range payload.Data {
		id := strings.ToLower(strings.TrimSpace(entry.ID))
		if id == "" {
			continue
		}
		price := model.ModelPrice{
			InputPer1K:      parseOpenRouterRate(entry.Pricing.Prompt),
			OutputPer1K:     parseOpenRouterRate(entry.Pricing.Completion),
			CacheReadPer1K:  parseOpenRouterRate(entry.Pricing.InputCacheRead),
			CacheWritePer1K: parseOpenRouterRate(entry.Pricing.InputCacheWrite),
		}
		canonical[id] = price
		registerOpenRouterAlias(aliases, entry.ID, price)
	}
	return canonical, aliases
}

// ---------------------------------------------------------------------------
// Lookup and cost
// ---------------------------------------------------------------------------

// Find returns the price of the named model: from configured (the config's
// pricing.models, matched case-insensitively), else from the remote lists,
// else from the built-in table.
func Find(configured map[string]model.ModelPrice, name string) (model.ModelPrice, bool) {
	for n, price := range configured {
		if strings.EqualFold(n, name) {
			return price, true
		}
	}
	if price, _, ok := remotePrice(name); ok {
		return price, true
	}
	return builtinPrice(name)
}

// Cost returns what the entry's tokens cost at price, in the price's
// currency.
func Cost(price model.ModelPrice, e model.LogEntry) float64 {
	read, write := cacheRates(price)
	cost := float64(e.TokensIn)*price.InputPer1K +
		float64(e.TokensOut)*price.OutputPer1K +
		float64(e.CacheTokens)*read +
		float64(e.CacheWriteTokens)*write
	return cost / 1000.0
}

// LogCost prices an entry with cfg's prices; an entry without a model is
// priced as cfg's default model. ok is false when the model has no price.
func LogCost(cfg model.Config, e model.LogEntry) (cost float64, ok bool) {
	price, ok := Find(cfg.Pricing.Models, storage.EntryModel(e, cfg.DefaultModel))
	if !ok {
		return 0, false
	}
	return Cost(price, e), true
}
