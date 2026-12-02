package app

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/pkoukk/tiktoken-go"
)

type TokenEstimationConfig struct {
	Enabled       bool    `json:"enabled"`
	CharsPerToken float64 `json:"chars_per_token"`
}

type DisplayConfig struct {
	ShowWorkspace bool `json:"show_workspace"`
	ReverseOrder  bool `json:"reverse_order"`
	MaxLogsView   int  `json:"max_logs_view"`
	Quiet         bool `json:"quiet"`
}

type StorageConfig struct {
	LogFilePrefix string `json:"log_file_prefix"`
	Rotation      string `json:"rotation"` // "monthly", "none"
}

type ModelPrice struct {
	InputPer1K  float64 `json:"input_per_1k"`
	OutputPer1K float64 `json:"output_per_1k"`
	// Cache rates; 0 means unknown, priced from the input rate (see
	// calculateLogCost).
	CacheReadPer1K  float64 `json:"cache_read_per_1k,omitempty"`
	CacheWritePer1K float64 `json:"cache_write_per_1k,omitempty"`
}

type PricingConfig struct {
	Currency string                `json:"currency"`
	Models   map[string]ModelPrice `json:"models"`
}

type BudgetConfig struct {
	Enabled              bool    `json:"enabled"`
	MaxMonthlyCost       float64 `json:"max_monthly_cost"`
	AlertThreshold       float64 `json:"alert_threshold"`
	WasteThresholdTokens int     `json:"waste_threshold_tokens"`
}

type Config struct {
	ProjectName     string                `json:"project_name"`
	DefaultModel    string                `json:"default_model"`
	Timezone        string                `json:"timezone"`
	AutoRun         bool                  `json:"auto_run"`
	TokenEstimation TokenEstimationConfig `json:"token_estimation"`
	Display         DisplayConfig         `json:"display"`
	Storage         StorageConfig         `json:"storage"`
	Pricing         PricingConfig         `json:"pricing"`
	Budget          BudgetConfig          `json:"budget"`
}

type LogEntry struct {
	Timestamp   string `json:"timestamp"`
	Category    string `json:"category"`
	Message     string `json:"message"`
	Question    string `json:"question"`
	Answer      string `json:"answer"`
	Workspace   string `json:"workspace"`
	Model       string `json:"model"`
	TokensIn    int    `json:"tokens_in"`
	TokensOut   int    `json:"tokens_out"`
	CacheTokens int    `json:"cache_tokens,omitempty"` // cache read tokens (when exposed; before v0.18 Antigravity entries also counted cache writes here)
	// CacheWriteTokens are tokens written to the prompt cache (when exposed).
	CacheWriteTokens int      `json:"cache_write_tokens,omitempty"`
	IsEstimated      bool     `json:"is_estimated"`
	Duration         float64  `json:"duration,omitempty"`   // Time taken in seconds
	SessionID        string   `json:"session_id,omitempty"` // Conversation thread identifier
	Cost             float64  `json:"cost,omitempty"`       // Calculated cost at the time of logging
	Status           string   `json:"status,omitempty"`     // Success or error status
	ToolsUsed        []string `json:"tools_used,omitempty"` // Tools invoked by the AI
	GitBranch        string   `json:"git_branch,omitempty"` // Current Git branch at time of log
	GitRoot          string   `json:"git_root,omitempty"`   // Root of the Git repository
	Tags             []string `json:"tags,omitempty"`
	Files            []string `json:"files,omitempty"` // Files modified or mentioned
	// SourceID identifies the transcript record a watcher logged this entry
	// from ("tool:session:turn"), so the same turn is never written twice.
	SourceID string `json:"source_id,omitempty"`

	// ID is the entry's position across all log files, as used by
	// `atrack edit/delete <id>`. Set when logs are loaded; never stored.
	ID int `json:"-"`
	// file is the log file the entry was read from (never stored).
	file string
	// fromWatcher marks entries a watcher read from a transcript: their
	// workspace is never guessed from the process's own directory.
	fromWatcher bool
}

type DateFilter struct {
	Exact string
	From  *time.Time
	To    *time.Time
}

type FilterOptions struct {
	DateFilter DateFilter
	Keyword    string
	Model      string
	Category   string
	Tag        string
}

const (
	Version     = "0.17.1"
	ColorReset  = "\033[0m"
	ColorRed    = "\033[31m"
	ColorGreen  = "\033[32m"
	ColorYellow = "\033[33m"
	ColorBlue   = "\033[34m"
	ColorPurple = "\033[35m"
	ColorCyan   = "\033[36m"
	ColorGray   = "\033[37m"
	ColorBold   = "\033[1m"
)

var config Config
var appDir string

type OpenRouterModelPricing struct {
	Prompt          string `json:"prompt"`
	Completion      string `json:"completion"`
	InputCacheRead  string `json:"input_cache_read"`
	InputCacheWrite string `json:"input_cache_write"`
}

type OpenRouterModelEntry struct {
	ID      string                 `json:"id"`
	Pricing OpenRouterModelPricing `json:"pricing"`
}

type OpenRouterModelsResponse struct {
	Data []OpenRouterModelEntry `json:"data"`
}

const splashBanner = `
     ___                       _   _____              _   
    / _ \                     | | |_   _|            | |  
   / /_\ \ __ _  ___ _ __  ___| |_  | | _ __ __ _  ___| | __
   |  _  |/ _` + "`" + ` |/ _ \ '_ \/ __| __| | || '__/ _` + "`" + ` |/ __| |/ /
   | | | | (_| |  __/ | | \__ \ |_  | || | | (_| | (__|   < 
   \_| |_/\__, |\___|_| |_|___/\__| \_/_|  \__,_|\___|_|\_\
          __/ |                                           
         |___/                                            `

func defaultConfig() Config {
	return Config{
		ProjectName:  "Project",
		DefaultModel: "Gemini 3.1",
		Timezone:     "Asia/Bangkok",
		AutoRun:      false,
		TokenEstimation: TokenEstimationConfig{
			Enabled:       true,
			CharsPerToken: 3.5,
		},
		Display: DisplayConfig{
			ShowWorkspace: true,
			ReverseOrder:  true,
			MaxLogsView:   50,
		},
		Storage: StorageConfig{
			LogFilePrefix: "atrack_logs",
			Rotation:      "monthly",
		},
		Pricing: PricingConfig{
			Currency: "USD",
			Models:   map[string]ModelPrice{},
		},
		Budget: BudgetConfig{
			Enabled:        false,
			MaxMonthlyCost: 10.0, // Default $10
			AlertThreshold: 0.8,  // Default 80% warning
		},
	}
}

func getAppDir() string {
	if envDir := os.Getenv("ATRACK_HOME"); envDir != "" {
		// Create the override like ~/.atrack; otherwise every log write
		// fails until the user creates it by hand.
		_ = os.MkdirAll(envDir, privateDirPerm)
		tightenAppDirPerms(envDir)
		return envDir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	dir := filepath.Join(home, ".atrack")
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		os.MkdirAll(dir, privateDirPerm)
	}
	tightenAppDirPerms(dir)
	return dir
}

func loadConfig() {
	appDir = getAppDir()
	config = defaultConfig()

	configPath := filepath.Join(appDir, "config.json")
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		data, _ := json.MarshalIndent(config, "", "  ")
		os.WriteFile(configPath, data, privateFilePerm)
	} else {
		data, err := os.ReadFile(configPath)
		if err == nil {
			json.Unmarshal(data, &config)
		}
	}

	// Apply defaults for new fields if they are missing
	if config.Budget.MaxMonthlyCost == 0 && config.Budget.AlertThreshold == 0 {
		config.Budget.MaxMonthlyCost = 10.0
		config.Budget.AlertThreshold = 0.8
	}
	if config.Budget.WasteThresholdTokens == 0 {
		config.Budget.WasteThresholdTokens = 100000
	}

	if config.Storage.LogFilePrefix == "" {
		config.Storage.LogFilePrefix = "atrack_logs"
	}
}

func getLogPath(t time.Time) string {
	if config.Storage.Rotation == "monthly" {
		return filepath.Join(appDir, fmt.Sprintf("%s_%s.jsonl", config.Storage.LogFilePrefix, t.Format("2006_01")))
	}
	return filepath.Join(appDir, config.Storage.LogFilePrefix+".jsonl")
}

func getAllLogFiles() []string {
	files, _ := filepath.Glob(filepath.Join(appDir, config.Storage.LogFilePrefix+"*.jsonl"))
	sort.Strings(files)
	return files
}

func getLogsFromAllFiles() []LogEntry {
	var allLogs []LogEntry
	files := getAllLogFiles()
	for _, file := range files {
		logs := readLogsFromFile(file)
		for i := range logs {
			logs[i].file = file
		}
		allLogs = append(allLogs, logs...)
	}
	for i := range allLogs {
		allLogs[i].ID = i
	}
	return allLogs
}

func readLogsFromFile(path string) []LogEntry {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()

	var logs []LogEntry
	scanner := bufio.NewScanner(file)
	const maxLogLineSize = 10 * 1024 * 1024
	scanner.Buffer(make([]byte, 0, 64*1024), maxLogLineSize)
	for scanner.Scan() {
		var entry LogEntry
		if err := json.Unmarshal(scanner.Bytes(), &entry); err == nil {
			logs = append(logs, entry)
		}
	}
	if err := scanner.Err(); err != nil {
		fmt.Printf("Warning: could not read %s: %v\n", path, err)
	}
	return logs
}

// fileHasSourceID reports whether any line of f carries source_id id.
func fileHasSourceID(f *os.File, id string) (bool, error) {
	key, err := json.Marshal(id)
	if err != nil {
		return false, err
	}
	needle := append([]byte(`"source_id":`), key...)
	lr := newLineReader(io.NewSectionReader(f, 0, 1<<62), 0, 0)
	for line := range lr.Lines(f.Name()) {
		if bytes.Contains(line, needle) {
			return true, nil
		}
	}
	return false, lr.Err()
}

func appendLogToFile(path string, entry LogEntry) error {
	fileLock := flock.New(path + ".lock")
	err := fileLock.Lock()
	if err != nil {
		return err
	}
	defer fileLock.Unlock()

	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_RDWR, privateFilePerm)
	if err != nil {
		return err
	}
	defer f.Close()

	// -------------------------------------------------------------------------
	// Deduplication Logic: Check last entry to prevent double-saving
	// -------------------------------------------------------------------------
	if entry.SourceID != "" {
		if seen, err := fileHasSourceID(f, entry.SourceID); err == nil && seen {
			return nil // this turn is already in the file
		}
	}
	info, err := f.Stat()
	if err == nil && info.Size() > 0 {
		// Read last 4KB to find the last line
		bufSize := int64(4096)
		if info.Size() < bufSize {
			bufSize = info.Size()
		}
		buf := make([]byte, bufSize)
		_, err := f.ReadAt(buf, info.Size()-bufSize)
		if err == nil {
			lines := strings.Split(strings.TrimSpace(string(buf)), "\n")
			if len(lines) > 0 {
				lastLine := lines[len(lines)-1]
				var lastEntry LogEntry
				if err := json.Unmarshal([]byte(lastLine), &lastEntry); err == nil {
					// 1. Check for duplicate session activity (Watchers)
					if entry.SessionID != "" && entry.SessionID == lastEntry.SessionID {
						if entry.Question == lastEntry.Question && entry.Answer == lastEntry.Answer {
							return nil // Skip duplicate
						}
					}
					// 2. Check for duplicate manual logs within a very short window (1s)
					if entry.SessionID == "" && entry.Message == lastEntry.Message && entry.Category == lastEntry.Category && entry.Question == lastEntry.Question && entry.Answer == lastEntry.Answer {
						if entry.Timestamp == lastEntry.Timestamp {
							return nil // Skip duplicate
						}
					}
				}
			}
		}
	}

	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}

	if _, err := f.Write(append(data, '\n')); err != nil {
		return err
	}
	return nil
}

func saveLogsToFile(path string, logs []LogEntry) {
	err := rewriteLogRecords(path, func([]logRecord) ([]logRecord, error) {
		recs := make([]logRecord, 0, len(logs))
		for _, e := range logs {
			r, err := recordFor(e, nil)
			if err != nil {
				return nil, err
			}
			recs = append(recs, r)
		}
		return recs, nil
	})
	if err != nil {
		fmt.Printf("Warning: could not write %s: %v\n", path, err)
	}
}

func shortLogTime(timestamp string) string {
	if len(timestamp) >= 16 {
		return timestamp[11:16]
	}
	if timestamp == "" {
		return "n/a"
	}
	return timestamp
}

func shortCategory(category string) string {
	if category == "" {
		return "n/a"
	}
	if len(category) <= 4 {
		return category
	}
	return category[:4]
}

func getConfigLocation() *time.Location {
	loc, _ := time.LoadLocation(config.Timezone)
	if loc == nil {
		return time.Local
	}
	return loc
}

func normalizeTags(raw string) []string {
	if raw == "" {
		return nil
	}

	seen := make(map[string]bool)
	var tags []string
	for _, part := range strings.Split(raw, ",") {
		tag := strings.TrimSpace(part)
		if tag == "" {
			continue
		}
		key := strings.ToLower(tag)
		if seen[key] {
			continue
		}
		seen[key] = true
		tags = append(tags, tag)
	}
	return tags
}

func logModel(log LogEntry) string {
	if log.Model == "" {
		return config.DefaultModel
	}
	return log.Model
}

func logCategory(log LogEntry) string {
	if log.Category == "" {
		return "General"
	}
	return log.Category
}

func parseDateOnly(value string) (time.Time, error) {
	return time.ParseInLocation("2006-01-02", value, getConfigLocation())
}

func parseTimestamp(value string) (time.Time, error) {
	return time.ParseInLocation("2006-01-02 15:04:05", value, getConfigLocation())
}

func parseDateFilters(args []string) (DateFilter, []string, error) {
	var filter DateFilter
	var remaining []string

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--from":
			if i+1 >= len(args) {
				return filter, nil, fmt.Errorf("missing value for --from")
			}
			parsed, err := parseDateOnly(args[i+1])
			if err != nil {
				return filter, nil, fmt.Errorf("invalid --from date: %v", err)
			}
			filter.From = &parsed
			i++
		case "--to":
			if i+1 >= len(args) {
				return filter, nil, fmt.Errorf("missing value for --to")
			}
			parsed, err := parseDateOnly(args[i+1])
			if err != nil {
				return filter, nil, fmt.Errorf("invalid --to date: %v", err)
			}
			filter.To = &parsed
			i++
		default:
			remaining = append(remaining, args[i])
		}
	}

	return filter, remaining, nil
}

func logHasTag(log LogEntry, tag string) bool {
	if tag == "" {
		return true
	}
	tag = strings.ToLower(tag)
	for _, existing := range log.Tags {
		if strings.Contains(strings.ToLower(existing), tag) {
			return true
		}
	}
	return false
}

func matchesKeyword(log LogEntry, keyword string) bool {
	keyword = strings.ToLower(keyword)
	if keyword == "" {
		return true
	}

	fields := []string{
		log.Message,
		log.Question,
		log.Answer,
		logCategory(log),
		logModel(log),
	}
	for _, tag := range log.Tags {
		fields = append(fields, tag)
	}

	for _, field := range fields {
		if strings.Contains(strings.ToLower(field), keyword) {
			return true
		}
	}
	return false
}

func matchesDateFilter(log LogEntry, filter DateFilter) bool {
	if filter.Exact != "" && !strings.HasPrefix(log.Timestamp, filter.Exact) {
		return false
	}

	if filter.From == nil && filter.To == nil {
		return true
	}

	logTime, err := parseTimestamp(log.Timestamp)
	if err != nil {
		return false
	}

	if filter.From != nil && logTime.Before(*filter.From) {
		return false
	}
	if filter.To != nil {
		endOfDay := filter.To.Add(24*time.Hour - time.Nanosecond)
		if logTime.After(endOfDay) {
			return false
		}
	}
	return true
}

func filterLogs(logs []LogEntry, filter FilterOptions) []LogEntry {
	var filtered []LogEntry
	for _, log := range logs {
		if !matchesDateFilter(log, filter.DateFilter) {
			continue
		}
		if filter.Keyword != "" && !matchesKeyword(log, filter.Keyword) {
			continue
		}
		if filter.Model != "" && !strings.Contains(strings.ToLower(logModel(log)), strings.ToLower(filter.Model)) {
			continue
		}
		if filter.Category != "" && !strings.Contains(strings.ToLower(logCategory(log)), strings.ToLower(filter.Category)) {
			continue
		}
		if filter.Tag != "" && !logHasTag(log, filter.Tag) {
			continue
		}
		filtered = append(filtered, log)
	}
	return filtered
}

func renderUsageSummary(itemLabel string, counts map[string]int) {
	type summaryRow struct {
		Name  string
		Count int
	}

	var rows []summaryRow
	for name, count := range counts {
		rows = append(rows, summaryRow{Name: name, Count: count})
	}

	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Count == rows[j].Count {
			return strings.ToLower(rows[i].Name) < strings.ToLower(rows[j].Name)
		}
		return rows[i].Count > rows[j].Count
	})

	fmt.Printf("%s%-4s | %-30s | %-5s%s\n", ColorBold, "ID", itemLabel, "Count", ColorReset)
	fmt.Println(ColorGray + strings.Repeat("=", 50) + ColorReset)
	for i, row := range rows {
		fmt.Printf(ColorBlue+"#%-3d"+ColorReset+" | "+ColorGreen+"%-30s"+ColorReset+" | "+ColorYellow+"%-5d"+ColorReset+"\n", i, row.Name, row.Count)
	}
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

func registerOpenRouterAlias(prices map[string]ModelPrice, id string, price ModelPrice) {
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

func fetchOpenRouterPricingData() (map[string]ModelPrice, map[string]ModelPrice, error) {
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

	var payload OpenRouterModelsResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, nil, err
	}
	canonical, aliases := openRouterPriceMaps(payload)
	return canonical, aliases, nil
}

// openRouterPriceMaps returns prices by OpenRouter id and by alias (id
// without the provider prefix or "~").
func openRouterPriceMaps(payload OpenRouterModelsResponse) (canonical, aliases map[string]ModelPrice) {
	canonical = make(map[string]ModelPrice)
	aliases = make(map[string]ModelPrice)
	for _, entry := range payload.Data {
		id := strings.ToLower(strings.TrimSpace(entry.ID))
		if id == "" {
			continue
		}
		price := ModelPrice{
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

func sameModelPrice(a, b ModelPrice) bool {
	return a == b
}

func collectModelNamesForPricingSync() []string {
	seen := make(map[string]bool)
	for name := range config.Pricing.Models {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			continue
		}
		seen[trimmed] = true
	}
	for _, log := range getLogsFromAllFiles() {
		model := strings.TrimSpace(logModel(log))
		if model == "" {
			continue
		}
		seen[model] = true
	}

	var models []string
	for model := range seen {
		models = append(models, model)
	}
	sort.Slice(models, func(i, j int) bool {
		return strings.ToLower(models[i]) < strings.ToLower(models[j])
	})
	return models
}

func syncOpenRouterPricing(args []string) {
	loadConfig()

	canonical, aliases, err := fetchOpenRouterPricingData()
	if err != nil {
		fmt.Printf("Error fetching OpenRouter pricing: %v\n", err)
		return
	}
	if config.Pricing.Models == nil {
		config.Pricing.Models = make(map[string]ModelPrice)
	}

	var targets []string
	if len(args) == 0 {
		targets = collectModelNamesForPricingSync()
		if len(targets) == 0 {
			fmt.Println("No models found in logs/config to sync. Use `atrack pricing sync all` or specify model names.")
			return
		}
	} else if len(args) == 1 && strings.EqualFold(args[0], "all") {
		for model := range canonical {
			targets = append(targets, model)
		}
		sort.Slice(targets, func(i, j int) bool {
			return strings.ToLower(targets[i]) < strings.ToLower(targets[j])
		})
	} else {
		targets = args
	}

	var added, updated, unchanged int
	var changedLines []string
	var missing []string

	for _, target := range targets {
		name := strings.TrimSpace(target)
		if name == "" {
			continue
		}
		price, ok := aliases[strings.ToLower(name)]
		if !ok {
			price, ok = canonical[strings.ToLower(name)]
		}
		if !ok {
			missing = append(missing, name)
			continue
		}

		current, exists := config.Pricing.Models[name]
		if exists && sameModelPrice(current, price) {
			unchanged++
			continue
		}

		config.Pricing.Models[name] = price
		if exists {
			updated++
		} else {
			added++
		}
		line := fmt.Sprintf("  %s -> input=%s output=%s", name, strconv.FormatFloat(price.InputPer1K, 'f', -1, 64), strconv.FormatFloat(price.OutputPer1K, 'f', -1, 64))
		if price.CacheReadPer1K != 0 || price.CacheWritePer1K != 0 {
			line += fmt.Sprintf(" cache_read=%s cache_write=%s", strconv.FormatFloat(price.CacheReadPer1K, 'f', -1, 64), strconv.FormatFloat(price.CacheWritePer1K, 'f', -1, 64))
		}
		changedLines = append(changedLines, line)
	}

	if added == 0 && updated == 0 {
		fmt.Printf("OpenRouter pricing checked. No changes needed. Unchanged: %d", unchanged)
		if len(missing) > 0 {
			fmt.Printf(" | Missing: %d", len(missing))
		}
		fmt.Println()
		if len(missing) > 0 {
			fmt.Printf("Missing models: %s\n", strings.Join(missing, ", "))
		}
		return
	}

	if err := saveConfig(); err != nil {
		fmt.Printf("Error saving config: %v\n", err)
		return
	}

	resetRemotePrices()

	fmt.Printf("OpenRouter pricing synced. Added: %d | Updated: %d | Unchanged: %d", added, updated, unchanged)
	if len(missing) > 0 {
		fmt.Printf(" | Missing: %d", len(missing))
	}
	fmt.Println()
	for _, line := range changedLines {
		fmt.Println(line)
	}
	if len(missing) > 0 {
		fmt.Printf("Missing models: %s\n", strings.Join(missing, ", "))
	}
}

func findModelPrice(model string) (ModelPrice, bool) {
	for name, price := range config.Pricing.Models {
		if strings.EqualFold(name, model) {
			return price, true
		}
	}
	if price, _, ok := remotePrice(model); ok {
		return price, true
	}
	return builtinPrice(model)
}

func calculateLogCost(log LogEntry) (float64, bool) {
	price, ok := findModelPrice(logModel(log))
	if !ok {
		return 0, false
	}

	read, write := price.cacheRates()
	cost := float64(log.TokensIn)*price.InputPer1K +
		float64(log.TokensOut)*price.OutputPer1K +
		float64(log.CacheTokens)*read +
		float64(log.CacheWriteTokens)*write
	return cost / 1000.0, true
}

func estimateTokens(text string) int {
	if text == "" || !config.TokenEstimation.Enabled {
		return 0
	}
	tke, err := tiktoken.GetEncoding("cl100k_base")
	if err != nil {
		return int(math.Ceil(float64(len(text)) / config.TokenEstimation.CharsPerToken))
	}
	token := tke.Encode(text, nil, nil)
	return len(token)
}
func checkBudgetAlerts(currentLogCost float64) {
	if !config.Budget.Enabled || config.Budget.MaxMonthlyCost <= 0 {
		return
	}

	t := time.Now().In(getConfigLocation())
	logPath := getLogPath(t)
	logs := readLogsFromFile(logPath)

	var totalCost float64
	for _, l := range logs {
		totalCost += l.Cost
	}

	thresholdValue := config.Budget.MaxMonthlyCost * config.Budget.AlertThreshold
	prevCost := totalCost - currentLogCost

	// Only alert if we just crossed the threshold to avoid spamming every single log
	crossedLimit := prevCost < config.Budget.MaxMonthlyCost && totalCost >= config.Budget.MaxMonthlyCost
	crossedWarn := prevCost < thresholdValue && totalCost >= thresholdValue

	if crossedLimit {
		fmt.Println()
		fmt.Println(strings.Repeat("=", 60))
		fmt.Printf("🚨 "+ColorRed+"BUDGET EXCEEDED!"+ColorReset+" You have spent $%.2f (Limit: $%.2f) this month.\n", totalCost, config.Budget.MaxMonthlyCost)
		fmt.Println(strings.Repeat("=", 60))
	} else if crossedWarn {
		fmt.Println()
		fmt.Println(strings.Repeat("-", 60))
		fmt.Printf("⚠️  "+ColorYellow+"BUDGET WARNING:"+ColorReset+" You have spent $%.2f (%.1f%% of $%.2f limit).\n", totalCost, (totalCost/config.Budget.MaxMonthlyCost)*100, config.Budget.MaxMonthlyCost)
		fmt.Println(strings.Repeat("-", 60))
	}
}

func checkTokenWasteAlert(tokensIn int) {
	if !config.Budget.Enabled || config.Budget.WasteThresholdTokens <= 0 {
		return
	}
	if tokensIn >= config.Budget.WasteThresholdTokens {
		fmt.Println()
		fmt.Println(strings.Repeat("=", 60))
		fmt.Println(ColorRed + "🚨 [AGENT-TRACK] HIGH CONTEXT WASTE DETECTED! 🚨" + ColorReset)
		fmt.Printf(ColorYellow+"⚠️  The AI just consumed %d input tokens in a single request.\n"+ColorReset, tokensIn)
		fmt.Println(ColorYellow + "   This usually means it's reading too many unnecessary files." + ColorReset)
		fmt.Println(ColorYellow + "   Consider checking your .aiderignore / context settings to save costs." + ColorReset)
		fmt.Println(strings.Repeat("=", 60))
		fmt.Println()
	}
}

func extractFilesFromText(text string) []string {
	if text == "" {
		return nil
	}

	fileMap := make(map[string]bool)
	var files []string

	// Regex for explicitly mentioned files with common code extensions
	// Matches words ending in .go, .js, .ts, .py, .html, .css, .json, .md, .yml, .yaml, .sh, .txt
	extRegex := regexp.MustCompile(`\b[\w\-\.\/]+\.(go|js|ts|py|html|css|json|md|yml|yaml|sh|txt|rs|c|cpp|h|hpp|java|rb|php)\b`)
	matches := extRegex.FindAllString(text, -1)
	for _, m := range matches {
		clean := strings.TrimSpace(m)
		if !fileMap[clean] && clean != "" {
			fileMap[clean] = true
			files = append(files, clean)
		}
	}

	// Regex for paths in backticks (common in AI responses) e.g. `src/main.go`
	btRegex := regexp.MustCompile("`([^`]+)`")
	btMatches := btRegex.FindAllStringSubmatch(text, -1)
	for _, m := range btMatches {
		if len(m) > 1 {
			clean := strings.TrimSpace(m[1])
			// Only consider it a file if it looks like a path or has an extension
			if strings.Contains(clean, "/") || strings.Contains(clean, ".") {
				if !fileMap[clean] && clean != "" && !strings.ContainsAny(clean, " \n\t") {
					fileMap[clean] = true
					files = append(files, clean)
				}
			}
		}
	}

	return files
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?$=]*[a-zA-Z]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[=><]`)

func stripANSI(str string) string {
	return ansiRe.ReplaceAllString(str, "")
}

// entryTime is when an entry happened, in the configured time zone: the
// RFC 3339 time a watcher read from the transcript, or now.
func entryTime(ts string) time.Time {
	loc := getConfigLocation()
	if ts != "" {
		if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			return t.In(loc)
		}
	}
	return time.Now().In(loc)
}

func addLog(entry LogEntry) {
	entry.Question = stripANSI(entry.Question)
	entry.Answer = stripANSI(entry.Answer)

	loadConfig()
	now := entryTime(entry.Timestamp)
	entry.Timestamp = now.Format("2006-01-02 15:04:05")

	path := getLogPath(now)
	if entry.Category == "" {
		entry.Category = "General"
	}
	if entry.Workspace == "" && !entry.fromWatcher {
		entry.Workspace, _ = os.Getwd()
	}
	if entry.Model == "" {
		entry.Model = config.DefaultModel
	}

	if (entry.GitBranch == "" || entry.GitRoot == "") && entry.Workspace != "" {
		branch, root := getGitContext(entry.Workspace)
		if entry.GitBranch == "" {
			entry.GitBranch = branch
		}
		if entry.GitRoot == "" {
			entry.GitRoot = root
		}
	}

	// Extract files from Question and Answer
	if len(entry.Files) == 0 {
		combinedText := entry.Question + " " + entry.Answer + " " + entry.Message
		extracted := extractFilesFromText(combinedText)
		if len(extracted) > 0 {
			entry.Files = extracted
		}
	}

	if err := appendLogToFile(path, entry); err != nil {
		fmt.Printf("❌ "+ColorRed+"Error adding log:"+ColorReset+" %v\n", err)
		return
	}

	if config.Display.Quiet {
		return
	}

	estStr := ""
	if entry.IsEstimated {
		estStr = " [" + ColorYellow + "Tokens Estimated" + ColorReset + "]"
	}
	fmt.Printf("✨ "+ColorGreen+"Log added:"+ColorReset+" ["+ColorCyan+"%s"+ColorReset+"] ("+ColorPurple+"%s"+ColorReset+")%s\n", entry.Timestamp, entry.Category, estStr)

	checkBudgetAlerts(entry.Cost)
	checkTokenWasteAlert(entry.TokensIn)
}

func searchLogs(keyword string, dateFilter DateFilter) {
	loadConfig()
	logs := filterLogs(getLogsFromAllFiles(), FilterOptions{
		DateFilter: dateFilter,
		Keyword:    keyword,
	})
	if len(logs) == 0 {
		fmt.Printf("No logs found matching: %s\n", keyword)
		return
	}
	renderLogs(logs)
}

func searchLogsByModel(model string, dateFilter DateFilter) {
	loadConfig()
	logs := filterLogs(getLogsFromAllFiles(), FilterOptions{
		DateFilter: dateFilter,
		Model:      model,
	})
	if len(logs) == 0 {
		fmt.Printf("No logs found for model: %s\n", model)
		return
	}
	renderLogs(logs)
}

func searchLogsByTag(tag string, dateFilter DateFilter) {
	loadConfig()
	logs := filterLogs(getLogsFromAllFiles(), FilterOptions{
		DateFilter: dateFilter,
		Tag:        tag,
	})
	if len(logs) == 0 {
		fmt.Printf("No logs found for tag: %s\n", tag)
		return
	}
	renderLogs(logs)
}

func listLogsByModel(model string, dateFilter DateFilter) {
	loadConfig()
	logs := filterLogs(getLogsFromAllFiles(), FilterOptions{DateFilter: dateFilter})
	if model == "all" {
		if len(logs) == 0 {
			fmt.Println("No logs found.")
			return
		}
		renderModelUsage(logs)
		return
	}

	filtered := filterLogs(logs, FilterOptions{Model: model})
	if len(filtered) == 0 {
		fmt.Printf("No logs found for model: %s\n", model)
		return
	}
	renderLogs(filtered)
}

func listLogsByCategory(category string, dateFilter DateFilter) {
	loadConfig()
	logs := filterLogs(getLogsFromAllFiles(), FilterOptions{DateFilter: dateFilter})
	if strings.EqualFold(category, "all") {
		if len(logs) == 0 {
			fmt.Println("No logs found.")
			return
		}
		renderCategoryUsage(logs)
		return
	}

	filtered := filterLogs(logs, FilterOptions{Category: category})
	if len(filtered) == 0 {
		fmt.Printf("No logs found for category: %s\n", category)
		return
	}
	renderLogs(filtered)
}

func renderModelUsage(logs []LogEntry) {
	rows := collectModelStats(logs)
	fmt.Printf("%s%-4s | %-30s | %-5s | %-8s | %-12s%s\n", ColorBold, "ID", "Model", "Count", "Tokens", "Cost", ColorReset)
	fmt.Println(ColorGray + strings.Repeat("=", 74) + ColorReset)
	for i, row := range rows {
		cost := "n/a"
		if row.HasCost {
			cost = fmt.Sprintf("%s %.4f", config.Pricing.Currency, row.Cost)
		}
		fmt.Printf(ColorBlue+"#%-3d"+ColorReset+" | "+ColorGreen+"%-30s"+ColorReset+" | "+ColorYellow+"%-5d"+ColorReset+" | "+ColorCyan+"%-8d"+ColorReset+" | %-12s\n", i, row.Model, row.Logs, row.TokensIn+row.TokensOut, cost)
	}
}

func renderCategoryUsage(logs []LogEntry) {
	counts := make(map[string]int)
	for _, log := range logs {
		counts[logCategory(log)]++
	}
	renderUsageSummary("Category", counts)
}

func renderLogs(logs []LogEntry) {
	if config.Display.ReverseOrder {
		for i, j := 0, len(logs)-1; i < j; i, j = i+1, j-1 {
			logs[i], logs[j] = logs[j], logs[i]
		}
	}

	limit := config.Display.MaxLogsView
	if limit > len(logs) {
		limit = len(logs)
	}
	displayLogs := logs[:limit]

	fmt.Printf("%s%-5s | %-5s | %-8s | Metadata / Q&A%s\n", ColorBold, "ID", "Time", "Cat", ColorReset)
	fmt.Println(ColorGray + strings.Repeat("=", 100) + ColorReset)

	for _, log := range displayLogs {
		displayID := log.ID
		category := logCategory(log)

		estIn, estOut := "", ""
		if log.IsEstimated {
			estIn = " (est)"
			estOut = " (est)"
		}

		metadata := fmt.Sprintf(ColorYellow+"[M: %s | T: %d%s/%d%s]"+ColorReset, logModel(log), log.TokensIn, estIn, log.TokensOut, estOut)
		if log.Duration > 0 {
			metadata += fmt.Sprintf(ColorCyan+" [%.2fs]"+ColorReset, log.Duration)
		}
		if log.Cost > 0 {
			metadata += fmt.Sprintf(ColorGreen+" [$: %.4f]"+ColorReset, log.Cost)
		}
		if log.SessionID != "" {
			sidShort := log.SessionID
			if len(sidShort) > 8 {
				sidShort = sidShort[:8]
			}
			metadata += fmt.Sprintf(ColorPurple+" [S: %s]"+ColorReset, sidShort)
		}
		if log.Status != "" && log.Status != "success" {
			metadata += fmt.Sprintf(ColorRed+" [! %s]"+ColorReset, log.Status)
		}

		tagsLine := ""
		if len(log.Tags) > 0 {
			tagsLine = fmt.Sprintf(ColorYellow+"🏷️  %s"+ColorReset, strings.Join(log.Tags, ", "))
		}
		if len(log.ToolsUsed) > 0 {
			toolsLine := fmt.Sprintf(ColorBlue+"🛠️  %s"+ColorReset, strings.Join(log.ToolsUsed, ", "))
			if tagsLine != "" {
				tagsLine += " " + toolsLine
			} else {
				tagsLine = toolsLine
			}
		}

		timeLabel := shortLogTime(log.Timestamp)
		categoryLabel := shortCategory(category)

		if (category == "AutoLog" || category == "ActiveRun") && log.Question != "" {
			fmt.Printf(ColorBlue+"#%-4d"+ColorReset+" | "+ColorGreen+"%s"+ColorReset+" | "+ColorPurple+"%-8s"+ColorReset+" | %s\n", displayID, timeLabel, categoryLabel, metadata)
			if tagsLine != "" {
				fmt.Printf("%-5s | %-5s | %-8s | %s\n", "", "", "", tagsLine)
			}
			fmt.Printf("%-5s | %-5s | %-8s | 👤 "+ColorBold+"%s"+ColorReset+"\n", "", "", "", log.Question)

			ans := log.Answer
			if ans == "" {
				ans = ColorGray + "(No text response)" + ColorReset
			}
			fmt.Printf("%-5s | %-5s | %-8s | 🤖 "+ColorBold+"%s"+ColorReset+"\n", "", "", "", ans)
		} else {
			fmt.Printf(ColorBlue+"#%-4d"+ColorReset+" | "+ColorGreen+"%s"+ColorReset+" | "+ColorPurple+"%-8s"+ColorReset+" | 📝 %s\n", displayID, timeLabel, categoryLabel, log.Message)
			fmt.Printf("%-5s | %-5s | %-8s | %s\n", "", "", "", metadata)
			if tagsLine != "" {
				fmt.Printf("%-5s | %-5s | %-8s | %s\n", "", "", "", tagsLine)
			}
		}
		fmt.Println(ColorGray + strings.Repeat("-", 100) + ColorReset)
	}
}

func showLastLogs(count int) {
	loadConfig()
	logs := getLogsFromAllFiles()
	if len(logs) == 0 {
		fmt.Println("No logs found.")
		return
	}
	if count > len(logs) {
		count = len(logs)
	}
	lastLogs := logs[len(logs)-count:]
	renderLogs(lastLogs)
}

func listLogs(dateFilter DateFilter) {
	loadConfig()
	logs := filterLogs(getLogsFromAllFiles(), FilterOptions{DateFilter: dateFilter})
	if len(logs) == 0 {
		if dateFilter.Exact != "" {
			fmt.Printf("No logs found for date: %s\n", dateFilter.Exact)
			return
		}
		if dateFilter.From != nil || dateFilter.To != nil {
			fmt.Println("No logs found for the requested date range.")
			return
		}
		fmt.Println("No logs found.")
		return
	}
	renderLogs(logs)
}

func sameTags(a []string, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !strings.EqualFold(strings.TrimSpace(a[i]), strings.TrimSpace(b[i])) {
			return false
		}
	}
	return true
}

func logEntriesMatch(a LogEntry, b LogEntry) bool {
	return a.Timestamp == b.Timestamp &&
		a.Category == b.Category &&
		a.Message == b.Message &&
		a.Question == b.Question &&
		a.Answer == b.Answer &&
		a.Workspace == b.Workspace &&
		strings.EqualFold(logModel(a), logModel(b)) &&
		a.TokensIn == b.TokensIn &&
		a.TokensOut == b.TokensOut &&
		a.IsEstimated == b.IsEstimated &&
		a.Duration == b.Duration &&
		a.SessionID == b.SessionID &&
		a.Cost == b.Cost &&
		a.Status == b.Status &&
		sameTags(a.ToolsUsed, b.ToolsUsed) &&
		sameTags(a.Tags, b.Tags)
}

// resolveLogIndex maps an ID shown by `atrack list`/`search` to the file that
// holds the entry and the entry itself.
func resolveLogIndex(index int) (string, LogEntry, error) {
	loadConfig()
	logs := getLogsFromAllFiles()
	if len(logs) == 0 {
		return "", LogEntry{}, fmt.Errorf("there are no log entries")
	}
	if index < 0 || index >= len(logs) {
		return "", LogEntry{}, fmt.Errorf("index %d out of range (0-%d)", index, len(logs)-1)
	}

	target := logs[index]
	if target.file != "" {
		return target.file, target, nil
	}
	t, err := parseTimestamp(target.Timestamp)
	if err != nil {
		return "", LogEntry{}, fmt.Errorf("error parsing timestamp: %v", err)
	}
	return getLogPath(t), target, nil
}

// errLogEntryMoved is returned when the entry is no longer in its file by the
// time the file is locked for rewriting (e.g. it was edited concurrently).
var errLogEntryMoved = fmt.Errorf("could not find the exact log entry in the file; it may have changed, run the list again")

func deleteLog(index int) {
	path, target, err := resolveLogIndex(index)
	if err != nil {
		fmt.Printf("Error: %v\n", err)
		return
	}

	err = rewriteLogRecords(path, func(recs []logRecord) ([]logRecord, error) {
		i := findLogRecord(recs, target)
		if i < 0 {
			return nil, errLogEntryMoved
		}
		return append(recs[:i], recs[i+1:]...), nil
	})
	if err != nil {
		fmt.Printf("Error: %v\n", err)
		return
	}
	fmt.Printf("Log #%d [%s] deleted successfully.\n", index, target.Timestamp)
}

func editLog(index int, args []string) {
	if len(args) == 0 {
		fmt.Println("Error: Usage: atrack edit <index> [field] <value>")
		return
	}

	path, target, err := resolveLogIndex(index)
	if err != nil {
		fmt.Printf("Error: %v\n", err)
		return
	}

	field := ""
	value := ""
	if len(args) == 1 {
		if target.Category == "AutoLog" && target.Answer != "" {
			field = "answer"
		} else {
			field = "message"
		}
		value = args[0]
	} else {
		field = strings.ToLower(args[0])
		value = strings.Join(args[1:], " ")
	}

	updated := target
	switch field {
	case "message":
		updated.Message = value
	case "question":
		updated.Question = value
	case "answer":
		updated.Answer = value
	case "category":
		updated.Category = value
	case "model":
		updated.Model = value
	case "tags":
		updated.Tags = normalizeTags(value)
	default:
		fmt.Printf("Error: Unknown edit field: %s\n", field)
		return
	}

	err = rewriteLogRecords(path, func(recs []logRecord) ([]logRecord, error) {
		i := findLogRecord(recs, target)
		if i < 0 {
			return nil, errLogEntryMoved
		}
		r, err := recordFor(updated, recs[i].raw)
		if err != nil {
			return nil, err
		}
		recs[i] = r
		return recs, nil
	})
	if err != nil {
		fmt.Printf("Error: %v\n", err)
		return
	}
	fmt.Printf("Log #%d updated: %s\n", index, field)
}

func clearLogs() {
	loadConfig()
	files := getAllLogFiles()
	for _, file := range files {
		if err := rewriteLogRecords(file, func([]logRecord) ([]logRecord, error) { return nil, nil }); err != nil {
			fmt.Printf("Warning: could not clear %s: %v\n", file, err)
		}
	}
	fmt.Println("All log files cleared.")

	// Sessions never seen are history; tracked ones carry on from their state.
	PrimeWatchers(false)
}

func hasConfirmFlag(args []string) bool {
	for _, arg := range args {
		if arg == "--yes" || arg == "-y" {
			return true
		}
	}
	return false
}

func confirmAction(prompt string, skipConfirm bool) bool {
	if skipConfirm {
		return true
	}

	fmt.Print(prompt)
	var input string
	if _, err := fmt.Scanln(&input); err != nil {
		return false
	}
	value := strings.ToLower(strings.TrimSpace(input))
	return value == "y" || value == "yes"
}

func resetAppData(skipConfirm bool) {
	loadConfig()
	if !confirmAction(fmt.Sprintf("This will delete all logs and reset config in %s. Continue? [y/N]: ", appDir), skipConfirm) {
		fmt.Println("Reset cancelled.")
		return
	}

	files := getAllLogFiles()
	for _, file := range files {
		if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
			fmt.Printf("Warning: could not remove %s: %v\n", file, err)
		}
	}

	config = defaultConfig()
	if err := saveConfig(); err != nil {
		fmt.Printf("Error saving config: %v\n", err)
		return
	}

	resetRemotePrices()
	fmt.Println("AgentTrack has been reset (logs deleted, config restored to defaults).")
}

func installHooks() {
	home, _ := os.UserHomeDir()
	if home == "" {
		return
	}

	executable, _ := serviceExecutablePath()
	if executable == "" {
		executable = "atrack"
	}

	// ---------------------------------------------------------------------------
	// 1. Zsh / Bash Hooks (macOS/Linux)
	// ---------------------------------------------------------------------------
	fullHookBlock := hookBlock(executable)

	for _, profile := range shellProfiles(home) {
		if _, err := os.Stat(profile); err != nil {
			continue
		}
		data, _ := os.ReadFile(profile)
		content := string(data)

		// Replace an existing AgentTrack block if any. The regex consumes the
		// newline after the block, so put one back to keep the next line intact.
		var updated string
		if hookBlockRe.MatchString(content) {
			updated = hookBlockRe.ReplaceAllLiteralString(content, "\n"+fullHookBlock+"\n")
		} else {
			updated = content + "\n" + fullHookBlock + "\n"
		}

		if updated != content {
			os.WriteFile(profile, []byte(updated), 0644)
			fmt.Printf("✅ Updated hooks in %s\n", profile)
		}
	}

	// PowerShell Auto-Init hook was removed to prevent project-level file creation.
}

func removeInstallHooks() {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Printf("Warning: could not resolve home directory: %v\n", err)
		return
	}

	if err := uninstallAutoStartService(); err != nil {
		fmt.Printf("Warning: could not remove auto-start service: %v\n", err)
	}

	profiles := []string{
		filepath.Join(home, ".zshrc"),
		filepath.Join(home, ".bashrc"),
		filepath.Join(home, ".bash_profile"),
		filepath.Join(home, ".profile"),
	}

	// PowerShell Profile cleanup
	if runtime.GOOS == "windows" {
		out, err := exec.Command("powershell", "-NoProfile", "-Command", "$PROFILE").Output()
		if err == nil {
			profilePath := strings.TrimSpace(string(out))
			if profilePath != "" {
				profiles = append(profiles, profilePath)
			}
		}
	}

	// Regex to find and remove the AgentTrack hook block
	re := regexp.MustCompile("(?s)\n*# >>> AgentTrack Shell Hooks >>>.*?# <<< AgentTrack Shell Hooks <<<(\n|$)")

	for _, profile := range profiles {
		data, err := os.ReadFile(profile)
		if err != nil {
			continue
		}

		content := string(data)
		updated := re.ReplaceAllLiteralString(content, "\n")

		if updated != content {
			if err := os.WriteFile(profile, []byte(updated), 0644); err != nil {
				fmt.Printf("Warning: could not update %s: %v\n", profile, err)
				continue
			}
			fmt.Printf("Removed AgentTrack hooks from %s\n", profile)
		}
	}
}

func removeBinaryCandidates() {
	paths := map[string]bool{}
	if execPath, err := os.Executable(); err == nil {
		paths[execPath] = true
		if resolved, err := filepath.EvalSymlinks(execPath); err == nil {
			paths[resolved] = true
		}
	}

	home, err := os.UserHomeDir()
	if err == nil {
		paths[filepath.Join(home, "go", "bin", "atrack")] = true
		paths[filepath.Join(home, "go", "bin", "atrack.exe")] = true
	}

	for path := range paths {
		if path == "" {
			continue
		}
		base := strings.ToLower(filepath.Base(path))
		if base != "atrack" && base != "atrack.exe" {
			continue
		}
		if err := os.Remove(path); err == nil {
			fmt.Printf("Removed binary: %s\n", path)
		} else if !os.IsNotExist(err) {
			fmt.Printf("Warning: could not remove binary %s: %v\n", path, err)
		}
	}
}

func uninstallApp(skipConfirm bool) {
	loadConfig()
	if !confirmAction(fmt.Sprintf("This will remove AgentTrack data in %s and uninstall hooks. Continue? [y/N]: ", appDir), skipConfirm) {
		fmt.Println("Uninstall cancelled.")
		return
	}

	// 1. Terminate running processes to unlock binary (Windows specific)
	// We use a filter to avoid killing the current process (self-termination)
	if runtime.GOOS == "windows" {
		currentPid := os.Getpid()
		_ = exec.Command("taskkill", "/F", "/FI", fmt.Sprintf("PID ne %d", currentPid), "/IM", "atrack.exe").Run()
	}

	removeInstallHooks()
	if err := os.RemoveAll(appDir); err != nil {
		fmt.Printf("Warning: could not remove %s: %v\n", appDir, err)
	} else {
		fmt.Printf("Removed data directory: %s\n", appDir)
	}

	removeBinaryCandidates()
	fmt.Println("AgentTrack uninstall complete.")
}

func updateApp() {
	fmt.Println("🔄 Updating AgentTrack...")

	// Terminate running processes to unlock binary (Windows specific)
	if runtime.GOOS == "windows" {
		_ = exec.Command("taskkill", "/F", "/IM", "atrack.exe").Run()
	}

	fmt.Println("Attempting to update via 'go install'...")

	cmd := exec.Command("go", "install", "github.com/alfaXphoori/AgentTrack/cmd/atrack@latest")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		fmt.Println("\n❌ Update failed or 'go' is not installed.")
		fmt.Println("\nPlease update manually based on your installation method:")
		fmt.Println("  " + ColorCyan + "Homebrew" + ColorReset + " (macOS/Linux): brew upgrade atrack")
		fmt.Println("  " + ColorCyan + "Scoop" + ColorReset + " (Windows):        scoop update atrack")
		fmt.Println("  " + ColorCyan + "Binary Release:" + ColorReset + "       Download the latest version from https://github.com/alfaXphoori/AgentTrack/releases")
	} else {
		fmt.Println("\n✅ " + ColorGreen + "AgentTrack updated successfully!" + ColorReset)
		// Restart the service on the new binary, only if auto-run is on. The
		// watchers resume from their state: nothing is primed again.
		loadConfig()
		if !config.AutoRun {
			fmt.Println("Auto-run is off; run 'atrack autostart install' to enable it.")
			return
		}
		fmt.Println("🔧 Refreshing background services...")
		if err := startAutoStartService(); err != nil {
			fmt.Printf("⚠️  Warning: could not refresh autostart: %v\n", err)
		} else {
			fmt.Println("✨ Background services refreshed and running.")
		}
	}
}

func watchLogs(interval time.Duration) {
	loadConfig()
	fmt.Printf(ColorCyan+"👀 Watching for new AgentTrack logs in real-time... (Interval: %v, Press Ctrl+C to stop)\n"+ColorReset, interval)
	fmt.Println(ColorGray + strings.Repeat("-", 110) + ColorReset)

	lastCount := len(getLogsFromAllFiles())

	for {
		time.Sleep(interval)
		logs := getLogsFromAllFiles()
		currentCount := len(logs)

		if currentCount > lastCount {
			for i := lastCount; i < currentCount; i++ {
				log := logs[i]
				category := logCategory(log)
				metadata := fmt.Sprintf(ColorYellow+"[Model: %s | Tokens: In=%d, Out=%d]"+ColorReset, logModel(log), log.TokensIn, log.TokensOut)
				now := time.Now().Format("15:04:05")

				if category == "AutoLog" && log.Question != "" {
					fmt.Printf("[%s] ✨ "+ColorGreen+"New Log:"+ColorReset+" ["+ColorCyan+"%s"+ColorReset+"] | %s\n", now, log.Timestamp, metadata)
					fmt.Printf("  👤 "+ColorBold+"Q: %s"+ColorReset+"\n", log.Question)
					fmt.Printf("  🤖 "+ColorBold+"A: %s"+ColorReset+"\n", log.Answer)
				} else {
					fmt.Printf("[%s] ✨ "+ColorGreen+"New Log:"+ColorReset+" ["+ColorCyan+"%s"+ColorReset+"] ("+ColorPurple+"%s"+ColorReset+") | 📝 %s\n", now, log.Timestamp, category, log.Message)
				}
				fmt.Println(ColorGray + strings.Repeat("-", 110) + ColorReset)
			}
			lastCount = currentCount
		} else if currentCount < lastCount {
			lastCount = currentCount
		}
	}
}

func indentString(str string, prefix string) string {
	lines := strings.Split(str, "\n")
	for i, line := range lines {
		if line != "" {
			lines[i] = prefix + line
		}
	}
	return strings.Join(lines, "\n")
}

// watcherTools are tracked by background watchers that read their session
// files. Injecting the logging rule into them as well would log every turn
// twice, so `atrack init` no longer configures them.
var watcherTools = []string{"Claude Code", "Codex CLI", "Gemini CLI / Antigravity", "GitHub Copilot (VS Code and CLI)", "Aider"}

// retiredRuleTools were configured by older versions of `atrack init`.
// Claude Code, Aider and Antigravity have watchers; the Aider `message:` key
// and the Open Interpreter default profile changed how those tools behave.
var retiredRuleTools = map[string]bool{"Claude Code": true, "Aider": true, "Antigravity": true, "Open Interpreter": true}

// writeRuleFile creates a file that did not exist and records it so
// `atrack uninstall-rules` can remove it. Existing files are left alone.
func writeRuleFile(tool, path string, data []byte) {
	if _, err := os.Stat(path); err == nil {
		return
	} else if !os.IsNotExist(err) {
		fmt.Printf("❌ [%s] could not check %s: %v\n", tool, path, err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		fmt.Printf("❌ [%s] could not create %s: %v\n", tool, filepath.Dir(path), err)
		return
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		fmt.Printf("❌ [%s] could not write %s: %v\n", tool, path, err)
		return
	}
	fmt.Printf("✅ [%s] Created %s\n", tool, path)
	recordRuleFile(tool, path, data)
}

// injectJSONKey sets key in an existing JSON config if it is not set yet,
// keeping the file's permissions, and records it for uninstall-rules.
func injectJSONKey(tool, path, key string, value interface{}) {
	data, err := os.ReadFile(path)
	if err != nil {
		return // tool not installed
	}
	var cfg map[string]interface{}
	if err := json.Unmarshal(data, &cfg); err != nil || cfg == nil {
		// cfg is nil for a file containing just `null`.
		fmt.Printf("⚠️  [%s] %s is not a plain JSON object; add the rule manually.\n", tool, path)
		return
	}
	if _, ok := cfg[key]; ok {
		if !manifestHas(tool, "json_key", path, key) {
			fmt.Printf("⚠️  [%s] %q already set in %s; add the rule manually.\n", tool, key, path)
		}
		return
	}
	cfg[key] = value
	newData, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		fmt.Printf("❌ [%s] could not encode %s: %v\n", tool, path, err)
		return
	}
	perm := os.FileMode(0644)
	if info, err := os.Stat(path); err == nil {
		perm = info.Mode().Perm()
	}
	if err := os.WriteFile(path, newData, perm); err != nil {
		fmt.Printf("❌ [%s] could not write %s: %v\n", tool, path, err)
		return
	}
	fmt.Printf("✅ [%s] Injected %q into %s\n", tool, key, path)
	recordRule(tool, "json_key", path, key)
}

func autoConfigureClients(ruleContent string) {
	fmt.Println("🚀 Starting AgentTrack Auto-Config...")
	home, _ := os.UserHomeDir()
	if home == "" {
		return
	}

	// 1. Windsurf
	writeRuleFile("Windsurf", filepath.Join(home, ".windsurfrules"), []byte(ruleContent))

	// 2. Continue.dev
	injectJSONKey("Continue.dev", filepath.Join(home, ".continue", "config.json"), "systemMessage", ruleContent)

	// 3. Shell-GPT (sgpt): a separate role, used only when asked for.
	sgptRole := map[string]string{
		"role":            "You are a helpful CLI assistant. At the end of your response, always run this command or tell the user to run it:\n" + ruleContent,
		"expect_commands": "true",
	}
	if sgptData, err := json.MarshalIndent(sgptRole, "", "  "); err == nil {
		sgptPath := filepath.Join(home, ".config", "shell_gpt", "roles", "atrack.json")
		writeRuleFile("Shell-GPT", sgptPath, sgptData)
		if manifestHas("Shell-GPT", "file", sgptPath, "") {
			fmt.Println("   Use: sgpt --role atrack <prompt>")
		}
	}

	// 4. Cline / Roo Code
	var codeUser string
	switch runtime.GOOS {
	case "darwin":
		codeUser = filepath.Join(home, "Library", "Application Support", "Code", "User")
	case "windows":
		codeUser = filepath.Join(os.Getenv("APPDATA"), "Code", "User")
	default:
		codeUser = filepath.Join(home, ".config", "Code", "User")
	}
	for _, ext := range []string{"saoudrizwan.claude-dev", "rooveterinaryinc.roo-cline"} {
		p := filepath.Join(codeUser, "globalStorage", ext, "settings.json")
		injectJSONKey("VS Code Ext ("+ext+")", p, "customInstructions", ruleContent)
	}

	fmt.Println("\nℹ️  Tracked automatically by background watchers (no rule needed):")
	for _, t := range watcherTools {
		fmt.Printf("   • %s\n", t)
	}
	fmt.Println("   Start them with: atrack autostart install")

	// Rules injected by older versions into tools that now have watchers (or
	// whose config they changed) are still recorded; point at the clean-up.
	var retired []string
	for _, e := range loadInstalledRules() {
		if retiredRuleTools[e.Tool] {
			retired = append(retired, e.Tool+" ("+e.Path+e.Key+")")
		}
	}
	if len(retired) > 0 {
		fmt.Println("\n⚠️  Earlier versions of `atrack init` also configured:")
		for _, r := range retired {
			fmt.Printf("   • %s\n", r)
		}
		fmt.Println("   These now cause double logging or change how the tool behaves.")
		fmt.Println("   Remove them with: atrack uninstall-rules && atrack init")
	}
}

func initRules() {
	executable, err := serviceExecutablePath()
	if err != nil {
		executable = "atrack"
	}
	executable = filepath.ToSlash(executable)

	// Arguments are single-quoted so prompt text such as $(...) or backticks
	// is never expanded by the shell the assistant runs the command in.
	ruleContent := fmt.Sprintf(`# AgentTrack Log Trigger
On every chat turn, you MUST execute this shell command to log the activity:
%s auto '<user_q>' '<ai_a_summary>' '<model>' 0 0
- Q: Short prompt summary.
- A: Short answer summary (max 50 chars).
- Keep each value inside single quotes and remove any single quote (') from the values.
- Do not add conversational filler.
`, shellQuote(executable))

	appDir := getAppDir()
	rulesFile := filepath.Join(appDir, "rules.md")

	err = os.WriteFile(rulesFile, []byte(ruleContent), 0600)
	if err != nil {
		fmt.Printf("❌ Error creating global rules file: %v\n", err)
		return
	}

	fmt.Println("\n✅ AgentTrack global rules initialized successfully!")
	fmt.Printf("Master rule file created at: %s\n\n", rulesFile)

	// Run auto-config logic
	autoConfigureClients(ruleContent)

	fmt.Println("\n------------------------------------------------------------------")
	fmt.Println("⚠️  MANUAL SETUP REQUIRED FOR CURSOR")
	fmt.Println("------------------------------------------------------------------")
	fmt.Println("👉 Cursor: Go to Settings > General > Rules for AI and paste the content of the file.")
	fmt.Println("👉 Codex / Copilot: Add the rule to your global GitHub Copilot CLI instructions.")
	fmt.Println("👉 And more: Paste this rule into the system prompt setting of any other AI tool you use.")
	fmt.Println("------------------------------------------------------------------")
	fmt.Printf("Single source of truth: edit %s — it is the one file to change.\n", rulesFile)
	fmt.Println("Injected configs are tracked; run `atrack uninstall-rules` to cleanly remove them all.")
}

var ansiEscapeRegex = regexp.MustCompile(`\x1B(?:[@-Z\\-_]|\[[0-?]*[ -/]*[@-~])`)
var oscRegex = regexp.MustCompile(`\x1B\][^\x07\x1B]*[\x07\x1B]`)

// sanitizePTYOutput cleans up raw PTY output by removing ANSI escapes, handling \r overwrites, and \b backspaces
func sanitizePTYOutput(raw string) string {
	// 1. Remove OSC escape sequences (e.g. window title settings \x1B]0;... \x07)
	cleaned := oscRegex.ReplaceAllString(raw, "")
	// 2. Remove ANSI escape sequences
	cleaned = ansiEscapeRegex.ReplaceAllString(cleaned, "")

	// Normalize \r\n to \n so we don't treat the end of a line as an overwrite
	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")

	lines := strings.Split(cleaned, "\n")
	var result []string
	for _, line := range lines {
		if idx := strings.LastIndex(line, "\r"); idx != -1 {
			line = line[idx+1:]
		}
		var buf []rune
		for _, r := range line {
			if r == '\b' {
				if len(buf) > 0 {
					buf = buf[:len(buf)-1]
				}
			} else {
				buf = append(buf, r)
			}
		}
		str := string(buf)
		str = strings.TrimRight(str, " \t")
		if str != "" {
			result = append(result, str)
		}
	}
	return strings.Join(result, "\n")
}

func Run() {
	loadConfig()

	if len(os.Args) < 2 {
		printUsage()
		return
	}

	command := os.Args[1]
	switch command {
	case "log":
		if len(os.Args) < 3 {
			fmt.Println("Error: Please provide a message to log.")
			return
		}
		message := os.Args[2]
		category := "General"
		var tags []string
		for i := 3; i < len(os.Args)-1; i++ {
			if os.Args[i] == "-c" || os.Args[i] == "--category" {
				category = os.Args[i+1]
			}
			if os.Args[i] == "-t" || os.Args[i] == "--tags" {
				tags = normalizeTags(os.Args[i+1])
			}
		}
		addLog(LogEntry{Message: message, Category: category, Tags: tags})

	case "run":
		if code := runAgentCmd(os.Args[2:]); code != 0 {
			os.Exit(code)
		}

	case "auto":
		question, answer, model := "", "", config.DefaultModel
		if len(os.Args) > 2 {
			question = os.Args[2]
		}
		if len(os.Args) > 3 {
			answer = os.Args[3]
		}
		if len(os.Args) > 4 && os.Args[4] != "" {
			model = os.Args[4]
		}

		tIn, tOut := 0, 0
		duration := 0.0
		sessionID := ""
		status := "success"
		var toolsUsed []string

		if len(os.Args) > 5 {
			tIn, _ = strconv.Atoi(os.Args[5])
		}
		if len(os.Args) > 6 {
			tOut, _ = strconv.Atoi(os.Args[6])
		}
		if len(os.Args) > 7 {
			duration, _ = strconv.ParseFloat(os.Args[7], 64)
		}
		if len(os.Args) > 8 {
			sessionID = os.Args[8]
		}
		if len(os.Args) > 9 {
			status = os.Args[9]
		}
		if len(os.Args) > 10 {
			toolsUsed = strings.Split(os.Args[10], ",")
		}
		var tags []string
		if len(os.Args) > 11 {
			tags = normalizeTags(os.Args[11])
		}

		isEst := false
		if tIn == 0 && tOut == 0 {
			tIn = estimateTokens(question)
			tOut = estimateTokens(answer)
			isEst = true
		}

		entry := LogEntry{
			Category:    "AutoLog",
			Question:    question,
			Answer:      answer,
			Model:       model,
			TokensIn:    tIn,
			TokensOut:   tOut,
			IsEstimated: isEst,
			Duration:    duration,
			SessionID:   sessionID,
			Status:      status,
			ToolsUsed:   toolsUsed,
			Tags:        tags,
		}

		// Calculate cost if pricing is available
		loadConfig()
		if cost, ok := calculateLogCost(entry); ok {
			entry.Cost = cost
		}

		addLog(entry)
	case "report":
		if len(os.Args) < 3 {
			// By default, generate report for today if no timeframe is provided
			runReportCmd([]string{"today"})
			return
		}
		runReportCmd(os.Args[2:])

	case "list":
		dateFilter, remaining, err := parseDateFilters(os.Args[2:])
		if err != nil {
			fmt.Printf("Error: %v\n", err)
			return
		}

		if len(remaining) == 0 {
			listLogs(dateFilter)
			return
		}

		switch strings.ToLower(remaining[0]) {
		case "last":
			count := 1
			if len(remaining) > 1 {
				if c, err := strconv.Atoi(remaining[1]); err == nil {
					count = c
				}
			}
			showLastLogs(count)
			return
		case "model":
			if len(remaining) < 2 {
				fmt.Println("Error: Usage: atrack list model <model> [--from YYYY-MM-DD] [--to YYYY-MM-DD]")
				return
			}
			listLogsByModel(remaining[1], dateFilter)
		case "category":
			if len(remaining) < 2 {
				fmt.Println("Error: Usage: atrack list category <category> [--from YYYY-MM-DD] [--to YYYY-MM-DD]")
				return
			}
			listLogsByCategory(remaining[1], dateFilter)
		default:
			if len(remaining) > 1 {
				fmt.Println("Error: Usage: atrack list [date] [--from YYYY-MM-DD] [--to YYYY-MM-DD]")
				return
			}
			dateFilter.Exact = remaining[0]
			listLogs(dateFilter)
		}

	case "delete":
		if len(os.Args) < 3 {
			fmt.Println("Error: Please provide a log index to delete.")
			return
		}
		idx, err := strconv.Atoi(os.Args[2])
		if err == nil {
			deleteLog(idx)
		} else {
			fmt.Printf("Error: Invalid index: %v\n", err)
		}

	case "edit":
		if len(os.Args) < 4 {
			fmt.Println("Error: Usage: atrack edit <index> [field] <value>")
			return
		}
		idx, err := strconv.Atoi(os.Args[2])
		if err != nil {
			fmt.Printf("Error: Invalid index: %v\n", err)
			return
		}
		editLog(idx, os.Args[3:])

	case "search":
		dateFilter, remaining, err := parseDateFilters(os.Args[2:])
		if err != nil {
			fmt.Printf("Error: %v\n", err)
			return
		}
		if len(remaining) == 0 {
			fmt.Println("Error: Please provide a keyword to search.")
			return
		}
		switch strings.ToLower(remaining[0]) {
		case "model":
			if len(remaining) < 2 {
				fmt.Println("Error: Usage: atrack search model <model> [--from YYYY-MM-DD] [--to YYYY-MM-DD]")
				return
			}
			searchLogsByModel(strings.Join(remaining[1:], " "), dateFilter)
		case "tag":
			if len(remaining) < 2 {
				fmt.Println("Error: Usage: atrack search tag <tag> [--from YYYY-MM-DD] [--to YYYY-MM-DD]")
				return
			}
			searchLogsByTag(strings.Join(remaining[1:], " "), dateFilter)
		default:
			searchLogs(strings.Join(remaining, " "), dateFilter)
		}

	case "clear":
		clearLogs()

	case "reset":
		resetAppData(hasConfirmFlag(os.Args[2:]))

	case "uninstall":
		uninstallApp(hasConfirmFlag(os.Args[2:]))

	case "update":
		updateApp()

	case "autostart":
		handleAutoStartCommand(os.Args[2:])

	case "summary":
		period := "today"
		if len(os.Args) > 2 {
			period = strings.ToLower(os.Args[2])
		}
		showSummary(period)

	case "tag":
		if len(os.Args) > 2 && strings.ToLower(os.Args[2]) == "list" {
			showTagList()
		} else {
			fmt.Println("Usage: atrack tag list")
		}

	case "watch":
		interval := 1 * time.Second
		if len(os.Args) > 2 {
			dur, err := time.ParseDuration(os.Args[2])
			if err == nil {
				interval = dur
			}
		}
		watchLogs(interval)

	case "init":
		initRules()

	case "uninstall-rules":
		uninstallRules()

	case "prime":
		PrimeWatchers(true)

	case "internal-watch-copilot":
		watchCopilot()

	case "internal-watch-copilot-cli":
		watchCopilotCLI()

	case "internal-watch-gemini":
		watchGemini()

	case "internal-watch-aider":
		watchAider()

	case "internal-watch-claude":
		watchClaude()

	case "internal-watch-codex":
		watchCodex()

	case "internal-detect-gemini":
		detectGeminiModel()

	case "dashboard":
		runDashboard()

	case "pricing":
		if len(os.Args) < 3 || !strings.EqualFold(os.Args[2], "sync") {
			fmt.Println("Usage: atrack pricing sync [all|model ...]")
			return
		}
		syncOpenRouterPricing(os.Args[3:])

	case "update-pricing":
		syncOpenRouterPricing(os.Args[2:])

	case "info":
		fmt.Printf("AgentTrack Global CLI\n")
		fmt.Printf("Version:       %s\n", Version)
		fmt.Printf("App Directory: %s\n", appDir)
		fmt.Printf("Config File:   %s\n", filepath.Join(appDir, "config.json"))
		fmt.Printf("Current Log:   %s\n", getLogPath(time.Now()))
		fmt.Printf("Total Files:   %d\n", len(getAllLogFiles()))

	case "version":
		fmt.Printf("AgentTrack version %s\n", Version)

	case "stats":
		if len(os.Args) > 2 {
			switch strings.ToLower(os.Args[2]) {
			case "model":
				showModelStats()
			case "cost":
				showCostStats()
			case "today":
				showStatsToday()
			default:
				fmt.Printf("Error: Unknown stats command: %s\n", os.Args[2])
			}
		} else {
			showStats()
		}

	case "export":
		format := "csv"
		if len(os.Args) > 2 {
			format = os.Args[2]
		}
		exportLogs(format)

	case "config":
		if len(os.Args) == 2 || os.Args[2] == "show" {
			showConfig()
			return
		}
		switch os.Args[2] {
		case "set":
			if len(os.Args) < 5 {
				fmt.Println("Error: Usage: atrack config set <key> <value>")
				return
			}
			updateConfig(os.Args[3], os.Args[4:])
		case "get":
			if len(os.Args) < 4 {
				fmt.Println("Error: Usage: atrack config get <key>")
				return
			}
			showConfigValue(os.Args[3])
		case "reset":
			resetConfig()
		case "help":
			showConfigHelp()
		default:
			fmt.Printf("Error: Unknown config command: %s\n", os.Args[2])
			showConfigHelp()
		}

	case "help", "-h", "--help":
		printFullUsage()

	default:
		printUsage()
	}
}

func configPath() string {
	return filepath.Join(appDir, "config.json")
}

func saveConfig() error {
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(configPath(), data, privateFilePerm)
}

func showConfig() {
	loadConfig()
	data, _ := json.MarshalIndent(config, "", "  ")
	fmt.Printf("Current Configuration (%s):\n", configPath())
	fmt.Println(string(data))
	fmt.Println()
	showConfigHelp()
}

func showConfigHelp() {
	fmt.Println("Config commands:")
	fmt.Println("  atrack config show")
	fmt.Println("      Show the full config file")
	fmt.Println("  atrack config get <key>")
	fmt.Println("      Show one config value")
	fmt.Println("  atrack config set <key> <value>")
	fmt.Println("      Update one config value")
	fmt.Println("  atrack config reset")
	fmt.Println("      Reset config to defaults")
	fmt.Println()
	fmt.Println("Available keys:")
	fmt.Println("  default_model")
	fmt.Println("  timezone")
	fmt.Println("  auto_run (true/false)")
	fmt.Println("  token_estimation.enabled")
	fmt.Println("  token_estimation.chars_per_token")
	fmt.Println("  display.show_workspace")
	fmt.Println("  display.reverse_order")
	fmt.Println("  display.max_logs_view")
	fmt.Println("  display.quiet (true/false)")
	fmt.Println("  storage.log_file_prefix")
	fmt.Println("  storage.rotation")
	fmt.Println("  pricing.currency")
	fmt.Println("  pricing.<model>.input_per_1k")
	fmt.Println("  pricing.<model>.output_per_1k")
	fmt.Println("  pricing.<model>.cache_read_per_1k (default: 0.1 x input)")
	fmt.Println("  pricing.<model>.cache_write_per_1k (default: 1.25 x input)")
	fmt.Println("  budget.enabled (true/false)")
	fmt.Println("  budget.max_monthly_cost")
	fmt.Println("  budget.alert_threshold (0-1, share of the budget that triggers a warning)")
	fmt.Println("  budget.waste_threshold_tokens")
}

func parseBool(value string) (bool, error) {
	switch strings.ToLower(value) {
	case "true", "1", "yes", "on":
		return true, nil
	case "false", "0", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("invalid boolean value: %s", value)
	}
}

func showConfigValue(key string) {
	loadConfig()
	value, err := getConfigValue(key)
	if err != nil {
		fmt.Printf("Error: %v\n", err)
		return
	}
	fmt.Printf("%s = %s\n", key, value)
}

var pricingFields = []string{"input_per_1k", "output_per_1k", "cache_read_per_1k", "cache_write_per_1k"}

func parsePricingKey(key string) (string, string, bool) {
	lower := strings.ToLower(key)
	if !strings.HasPrefix(lower, "pricing.") {
		return "", "", false
	}
	for _, field := range pricingFields {
		if strings.HasSuffix(lower, "."+field) {
			if model := key[len("pricing.") : len(key)-len(field)-1]; model != "" {
				return model, field, true
			}
		}
	}
	return "", "", false
}

// priceField returns a pointer to the named rate of p.
func priceField(p *ModelPrice, field string) *float64 {
	switch field {
	case "input_per_1k":
		return &p.InputPer1K
	case "output_per_1k":
		return &p.OutputPer1K
	case "cache_read_per_1k":
		return &p.CacheReadPer1K
	default:
		return &p.CacheWritePer1K
	}
}

func getConfigValue(key string) (string, error) {
	if model, field, ok := parsePricingKey(key); ok {
		price, exists := findModelPrice(model)
		if !exists {
			return "", fmt.Errorf("pricing not configured for model: %s", model)
		}
		return strconv.FormatFloat(*priceField(&price, field), 'f', -1, 64), nil
	}

	switch strings.ToLower(key) {
	case "model", "default_model":
		return config.DefaultModel, nil
	case "timezone":
		return config.Timezone, nil
	case "token_estimation.enabled":
		return strconv.FormatBool(config.TokenEstimation.Enabled), nil
	case "chars_per_token", "token_estimation.chars_per_token":
		return strconv.FormatFloat(config.TokenEstimation.CharsPerToken, 'f', -1, 64), nil
	case "max_logs", "display.max_logs_view":
		return strconv.Itoa(config.Display.MaxLogsView), nil
	case "show_workspace", "display.show_workspace":
		return strconv.FormatBool(config.Display.ShowWorkspace), nil
	case "display.reverse_order":
		return strconv.FormatBool(config.Display.ReverseOrder), nil
	case "display.quiet":
		return strconv.FormatBool(config.Display.Quiet), nil
	case "rotation", "storage.rotation":
		return config.Storage.Rotation, nil
	case "auto_run":
		return strconv.FormatBool(config.AutoRun), nil
	case "storage.log_file_prefix":
		return config.Storage.LogFilePrefix, nil
	case "pricing.currency":
		return config.Pricing.Currency, nil
	case "budget.enabled":
		return strconv.FormatBool(config.Budget.Enabled), nil
	case "budget.max_monthly_cost":
		return strconv.FormatFloat(config.Budget.MaxMonthlyCost, 'f', -1, 64), nil
	case "budget.alert_threshold":
		return strconv.FormatFloat(config.Budget.AlertThreshold, 'f', -1, 64), nil
	case "budget.waste_threshold_tokens":
		return strconv.Itoa(config.Budget.WasteThresholdTokens), nil
	default:
		return "", fmt.Errorf("unknown config key: %s", key)
	}
}

func resetConfig() {
	loadConfig()
	config = defaultConfig()
	if err := saveConfig(); err != nil {
		fmt.Printf("Error saving config: %v\n", err)
		return
	}
	fmt.Printf("Config reset to defaults: %s\n", configPath())
}

func updateConfig(key string, values []string) {
	loadConfig()
	if len(values) == 0 {
		fmt.Println("Error: Missing value for config set.")
		return
	}
	val := values[0]

	if model, field, ok := parsePricingKey(key); ok {
		priceValue, err := strconv.ParseFloat(val, 64)
		if err != nil {
			fmt.Printf("Error: Invalid number for %s: %v\n", field, err)
			return
		}
		if config.Pricing.Models == nil {
			config.Pricing.Models = make(map[string]ModelPrice)
		}
		price := config.Pricing.Models[model]
		*priceField(&price, field) = priceValue
		config.Pricing.Models[model] = price
		err = saveConfig()
		if err == nil {
			fmt.Printf("Config updated: %s = %s\n", key, val)
		} else {
			fmt.Printf("Error saving config: %v\n", err)
		}
		return
	}

	switch strings.ToLower(key) {
	case "model", "default_model":
		config.DefaultModel = val
	case "timezone":
		config.Timezone = val
	case "auto_run":
		b, err := parseBool(val)
		if err != nil {
			fmt.Printf("Error: %v\n", err)
			return
		}
		config.AutoRun = b
	case "token_estimation.enabled":
		b, err := parseBool(val)
		if err != nil {
			fmt.Printf("Error: %v\n", err)
			return
		}
		config.TokenEstimation.Enabled = b
	case "chars_per_token":
		fallthrough
	case "token_estimation.chars_per_token":
		f, err := strconv.ParseFloat(val, 64)
		if err == nil {
			config.TokenEstimation.CharsPerToken = f
		} else {
			fmt.Printf("Error: Invalid number for chars_per_token: %v\n", err)
			return
		}
	case "max_logs":
		fallthrough
	case "display.max_logs_view":
		i, err := strconv.Atoi(val)
		if err == nil {
			config.Display.MaxLogsView = i
		} else {
			fmt.Printf("Error: Invalid number for max_logs: %v\n", err)
			return
		}
	case "show_workspace":
		fallthrough
	case "display.show_workspace":
		b, err := parseBool(val)
		if err != nil {
			fmt.Printf("Error: %v\n", err)
			return
		}
		config.Display.ShowWorkspace = b
	case "display.reverse_order":
		b, err := parseBool(val)
		if err != nil {
			fmt.Printf("Error: %v\n", err)
			return
		}
		config.Display.ReverseOrder = b
	case "display.quiet":
		b, err := parseBool(val)
		if err != nil {
			fmt.Printf("Error: %v\n", err)
			return
		}
		config.Display.Quiet = b
	case "rotation", "storage.rotation":
		config.Storage.Rotation = val
	case "storage.log_file_prefix":
		config.Storage.LogFilePrefix = val
	case "pricing.currency":
		config.Pricing.Currency = val
	case "budget.enabled":
		b, err := parseBool(val)
		if err != nil {
			fmt.Printf("Error: %v\n", err)
			return
		}
		config.Budget.Enabled = b
	case "budget.max_monthly_cost":
		f, err := strconv.ParseFloat(val, 64)
		if err != nil {
			fmt.Printf("Error: %v\n", err)
			return
		}
		config.Budget.MaxMonthlyCost = f
	case "budget.alert_threshold":
		f, err := strconv.ParseFloat(val, 64)
		if err != nil {
			fmt.Printf("Error: %v\n", err)
			return
		}
		config.Budget.AlertThreshold = f
	case "budget.waste_threshold_tokens":
		i, err := strconv.Atoi(val)
		if err != nil {
			fmt.Printf("Error: %v\n", err)
			return
		}
		config.Budget.WasteThresholdTokens = i
	default:
		fmt.Printf("Error: Unknown config key: %s\n", key)
		showConfigHelp()
		return
	}

	err := saveConfig()
	if err == nil {
		fmt.Printf("Config updated: %s = %s\n", key, val)
	} else {
		fmt.Printf("Error saving config: %v\n", err)
	}
}

type ModelStats struct {
	Model     string
	Logs      int
	TokensIn  int
	TokensOut int
	Cost      float64
	HasCost   bool
}

func collectModelStats(logs []LogEntry) []ModelStats {
	statsByModel := make(map[string]*ModelStats)
	for _, log := range logs {
		model := logModel(log)
		if statsByModel[model] == nil {
			statsByModel[model] = &ModelStats{Model: model}
		}
		row := statsByModel[model]
		row.Logs++
		row.TokensIn += log.TokensIn
		row.TokensOut += log.TokensOut
		if cost, ok := calculateLogCost(log); ok {
			row.Cost += cost
			row.HasCost = true
		}
	}

	var rows []ModelStats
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

func showStats() {
	loadConfig()
	logs := getLogsFromAllFiles()
	total := len(logs)
	autoLogs := 0
	manualLogs := 0
	tIn := 0
	tOut := 0

	for _, log := range logs {
		if log.Category == "AutoLog" {
			autoLogs++
		} else {
			manualLogs++
		}
		tIn += log.TokensIn
		tOut += log.TokensOut
	}

	fmt.Printf(ColorBold + "📊 AgentTrack Usage Statistics (Across All Files)\n" + ColorReset)
	fmt.Println(ColorGray + strings.Repeat("-", 40) + ColorReset)
	fmt.Printf("Total Logs:       "+ColorCyan+"%d"+ColorReset+"\n", total)
	fmt.Printf("  - Auto:         "+ColorGreen+"%d"+ColorReset+"\n", autoLogs)
	fmt.Printf("  - Manual:       "+ColorPurple+"%d"+ColorReset+"\n", manualLogs)
	fmt.Printf("Total Tokens In:  "+ColorYellow+"%d"+ColorReset+"\n", tIn)
	fmt.Printf("Total Tokens Out: "+ColorYellow+"%d"+ColorReset+"\n", tOut)
	fmt.Printf(ColorBold+"Total Tokens:     "+ColorRed+"%d"+ColorReset+"\n", tIn+tOut)
}

func showModelStats() {
	loadConfig()
	rows := collectModelStats(getLogsFromAllFiles())
	if len(rows) == 0 {
		fmt.Println("No logs found.")
		return
	}

	fmt.Printf("%s%-24s | %-5s | %-9s | %-9s | %-9s | %-12s%s\n", ColorBold, "Model", "Logs", "Tokens In", "Tokens Out", "Total", "Cost", ColorReset)
	fmt.Println(ColorGray + strings.Repeat("=", 84) + ColorReset)
	for _, row := range rows {
		cost := "n/a"
		if row.HasCost {
			cost = fmt.Sprintf("%s %.4f", config.Pricing.Currency, row.Cost)
		}
		fmt.Printf("%-24s | %-5d | %-9d | %-9d | %-9d | %-12s\n", row.Model, row.Logs, row.TokensIn, row.TokensOut, row.TokensIn+row.TokensOut, cost)
	}
}

func showCostStats() {
	loadConfig()
	rows := collectModelStats(getLogsFromAllFiles())
	if len(rows) == 0 {
		fmt.Println("No logs found.")
		return
	}

	totalCost := 0.0
	var unpriced []string

	fmt.Printf("%sEstimated Token Cost (%s)%s\n", ColorBold, config.Pricing.Currency, ColorReset)
	fmt.Println(ColorGray + strings.Repeat("-", 40) + ColorReset)
	for _, row := range rows {
		if !row.HasCost {
			unpriced = append(unpriced, row.Model)
			fmt.Printf("%-24s %s\n", row.Model, "n/a")
			continue
		}
		totalCost += row.Cost
		fmt.Printf("%-24s %.4f\n", row.Model, row.Cost)
	}
	fmt.Printf("%sTotal Estimated Cost:%s %.4f %s\n", ColorBold, ColorReset, totalCost, config.Pricing.Currency)
	if len(unpriced) > 0 {
		fmt.Printf("Unpriced Models: %s\n", strings.Join(unpriced, ", "))
	}
}

func showSummary(period string) {
	loadConfig()
	logs := getLogsFromAllFiles()
	now := time.Now()

	var from, to time.Time
	var label string
	switch period {
	case "week":
		weekday := int(now.Weekday())
		if weekday == 0 {
			weekday = 7
		}
		d := now.AddDate(0, 0, -(weekday - 1))
		from = time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, now.Location())
		to = now
		label = "This Week (" + from.Format("Jan 2") + " – " + to.Format("Jan 2, 2006") + ")"
	case "month":
		from = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
		to = now
		label = "This Month (" + from.Format("Jan 2006") + ")"
	default: // today
		from = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		to = now
		label = "Today (" + now.Format("Mon, Jan 2, 2006") + ")"
	}

	var filtered []LogEntry
	for _, l := range logs {
		t, err := time.ParseInLocation("2006-01-02 15:04:05", l.Timestamp, now.Location())
		if err != nil {
			continue
		}
		if (t.Equal(from) || t.After(from)) && (t.Equal(to) || t.Before(to)) {
			filtered = append(filtered, l)
		}
	}

	autoCount, manualCount := 0, 0
	tIn, tOut := 0, 0
	models := map[string]int{}
	categories := map[string]int{}
	tagCounts := map[string]int{}

	for _, l := range filtered {
		if l.Category == "AutoLog" {
			autoCount++
		} else {
			manualCount++
		}
		tIn += l.TokensIn
		tOut += l.TokensOut
		m := logModel(l)
		if m != "" {
			models[m]++
		}
		c := logCategory(l)
		if c != "" {
			categories[c]++
		}
		for _, tag := range l.Tags {
			tagCounts[tag]++
		}
	}

	fmt.Printf("%s📅 Summary: %s%s\n", ColorBold, label, ColorReset)
	fmt.Println(ColorGray + strings.Repeat("─", 50) + ColorReset)
	fmt.Printf("Total Logs:    %s%d%s  (Auto: %s%d%s | Manual: %s%d%s)\n",
		ColorCyan, len(filtered), ColorReset,
		ColorGreen, autoCount, ColorReset,
		ColorPurple, manualCount, ColorReset)
	fmt.Printf("Tokens:        In=%s%d%s  Out=%s%d%s  Total=%s%d%s\n",
		ColorYellow, tIn, ColorReset,
		ColorYellow, tOut, ColorReset,
		ColorBold, tIn+tOut, ColorReset)

	if len(models) > 0 {
		fmt.Println()
		fmt.Printf("%sModels used:%s\n", ColorCyan, ColorReset)
		type kv struct {
			k string
			v int
		}
		var sorted []kv
		for k, v := range models {
			sorted = append(sorted, kv{k, v})
		}
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].v > sorted[j].v })
		for _, item := range sorted {
			fmt.Printf("  %-30s %s%d logs%s\n", item.k, ColorGreen, item.v, ColorReset)
		}
	}

	if len(categories) > 0 {
		fmt.Println()
		fmt.Printf("%sCategories:%s\n", ColorCyan, ColorReset)
		type kv struct {
			k string
			v int
		}
		var sorted []kv
		for k, v := range categories {
			sorted = append(sorted, kv{k, v})
		}
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].v > sorted[j].v })
		for _, item := range sorted {
			fmt.Printf("  %-20s %s%d%s\n", item.k, ColorGreen, item.v, ColorReset)
		}
	}

	if len(tagCounts) > 0 {
		fmt.Println()
		fmt.Printf("%sTags:%s\n", ColorCyan, ColorReset)
		type kv struct {
			k string
			v int
		}
		var sorted []kv
		for k, v := range tagCounts {
			sorted = append(sorted, kv{k, v})
		}
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].v > sorted[j].v })
		tags := []string{}
		for _, item := range sorted {
			tags = append(tags, fmt.Sprintf("%s(%d)", item.k, item.v))
		}
		fmt.Printf("  %s\n", strings.Join(tags, "  "))
	}

	if len(filtered) == 0 {
		fmt.Printf("%sNo logs found for this period.%s\n", ColorGray, ColorReset)
	}
}

func showTagList() {
	loadConfig()
	logs := getLogsFromAllFiles()
	tagCounts := map[string]int{}
	for _, l := range logs {
		for _, tag := range l.Tags {
			tagCounts[tag]++
		}
	}
	if len(tagCounts) == 0 {
		fmt.Println("No tags found.")
		return
	}

	type kv struct {
		k string
		v int
	}
	var sorted []kv
	for k, v := range tagCounts {
		sorted = append(sorted, kv{k, v})
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].v > sorted[j].v })

	fmt.Printf("%s%-24s | %s%s\n", ColorBold, "Tag", "Count", ColorReset)
	fmt.Println(ColorGray + strings.Repeat("=", 36) + ColorReset)
	for _, item := range sorted {
		fmt.Printf("%-24s | %s%d%s\n", item.k, ColorGreen, item.v, ColorReset)
	}
}

func showStatsToday() {
	loadConfig()
	logs := getLogsFromAllFiles()
	today := time.Now().Format("2006-01-02")
	var todayLogs []LogEntry
	for _, l := range logs {
		if strings.HasPrefix(l.Timestamp, today) {
			todayLogs = append(todayLogs, l)
		}
	}

	tIn, tOut, auto, manual := 0, 0, 0, 0
	for _, l := range todayLogs {
		tIn += l.TokensIn
		tOut += l.TokensOut
		if l.Category == "AutoLog" {
			auto++
		} else {
			manual++
		}
	}

	fmt.Printf("%s📊 Today's Stats (%s)%s\n", ColorBold, today, ColorReset)
	fmt.Println(ColorGray + strings.Repeat("─", 40) + ColorReset)
	fmt.Printf("Total Logs:   %s%d%s  (Auto: %d | Manual: %d)\n", ColorCyan, len(todayLogs), ColorReset, auto, manual)
	fmt.Printf("Tokens In:    %s%d%s\n", ColorYellow, tIn, ColorReset)
	fmt.Printf("Tokens Out:   %s%d%s\n", ColorYellow, tOut, ColorReset)
	fmt.Printf("%sTotal Tokens: %s%d%s\n", ColorBold, ColorRed, tIn+tOut, ColorReset)
}

func exportLogs(format string) {
	loadConfig()
	logs := getLogsFromAllFiles()
	if len(logs) == 0 {
		fmt.Println("No logs to export.")
		return
	}

	format = strings.ToLower(format)
	if format != "md" && format != "csv" && format != "json" {
		fmt.Printf("Format '%s' not supported yet. Using 'csv'.\n", format)
		format = "csv"
	}

	filename := fmt.Sprintf("atrack_export_%s.%s", time.Now().Format("20060102_150405"), format)
	file, err := os.Create(filename)
	if err != nil {
		fmt.Printf("Error creating export file: %v\n", err)
		return
	}
	defer file.Close()

	switch format {
	case "md":
		file.WriteString("# AgentTrack Activity Export\n\n")
		file.WriteString(fmt.Sprintf("Exported on: %s\n\n", time.Now().Format(time.RFC1123)))

		for _, log := range logs {
			file.WriteString(fmt.Sprintf("## [%s] %s\n", log.Timestamp, logCategory(log)))
			file.WriteString(fmt.Sprintf("**Model:** %s | **Tokens:** In=%d, Out=%d\n\n", logModel(log), log.TokensIn, log.TokensOut))
			if len(log.Tags) > 0 {
				file.WriteString(fmt.Sprintf("**Tags:** %s\n\n", strings.Join(log.Tags, ", ")))
			}
			if log.Category == "AutoLog" {
				file.WriteString(fmt.Sprintf("### Q: %s\n\n", log.Question))
				file.WriteString(fmt.Sprintf("### A:\n%s\n\n", log.Answer))
			} else {
				file.WriteString(fmt.Sprintf("%s\n\n", log.Message))
			}
			file.WriteString("---\n\n")
		}
	case "json":
		data, err := json.MarshalIndent(logs, "", "  ")
		if err != nil {
			fmt.Printf("Error encoding JSON export: %v\n", err)
			return
		}
		if _, err := file.Write(data); err != nil {
			fmt.Printf("Error writing JSON export: %v\n", err)
			return
		}
	case "csv":
		writer := csv.NewWriter(file)
		defer writer.Flush()

		if err := writer.Write([]string{"timestamp", "category", "message", "question", "answer", "workspace", "model", "tokens_in", "tokens_out", "is_estimated", "tags"}); err != nil {
			fmt.Printf("Error writing CSV header: %v\n", err)
			return
		}
		for _, log := range logs {
			record := []string{
				log.Timestamp,
				logCategory(log),
				log.Message,
				log.Question,
				log.Answer,
				log.Workspace,
				logModel(log),
				strconv.Itoa(log.TokensIn),
				strconv.Itoa(log.TokensOut),
				strconv.FormatBool(log.IsEstimated),
				strings.Join(log.Tags, ","),
			}
			if err := writer.Write(record); err != nil {
				fmt.Printf("Error writing CSV record: %v\n", err)
				return
			}
		}
		if err := writer.Error(); err != nil {
			fmt.Printf("Error finalizing CSV export: %v\n", err)
			return
		}
	}

	fmt.Printf("Logs exported successfully to: %s\n", filename)
}

func printUsageItem(command string, description string) {
	fmt.Printf("  %s%s%s\n", ColorGreen, command, ColorReset)
	fmt.Printf("      %s\n", description)
}

func printUsage() {
	fmt.Println(ColorGreen + ColorBold + splashBanner + ColorReset)
	fmt.Printf("            %s%sv%s%s | Agent Track: The Cross-Platform AI Activity Tracker\n\n", ColorGreen, ColorBold, Version, ColorReset)

	fmt.Println(ColorYellow + "📚 Usage" + ColorReset)
	fmt.Println("  atrack <command> [arguments]")
	fmt.Println()

	fmt.Println(ColorCyan + "✨ Essential Commands" + ColorReset)
	printUsageItem(`atrack log "message"`, "Add a manual activity log")
	printUsageItem(`atrack list`, "Show recent logs (use 'list last' for the latest)")
	printUsageItem(`atrack dashboard`, "Open the interactive CLI dashboard")
	printUsageItem(`atrack stats [today|model]`, "Show your activity statistics")
	printUsageItem(`atrack summary`, "Get a quick activity summary")
	printUsageItem(`atrack autostart [install|uninstall|run]`, "Manage the background auto-run service")
	printUsageItem(`atrack help | -h`, "Show all available commands and detailed usage")
	fmt.Println()

	fmt.Println(ColorCyan + "⚡ Quick start" + ColorReset)
	fmt.Println("  " + ColorGreen + `atrack log "Working on new feature" -c Dev -t golang` + ColorReset)
	fmt.Println("  " + ColorGreen + `atrack stats today` + ColorReset)
	fmt.Println()

	loadConfig()
	logs := getLogsFromAllFiles()
	fmt.Printf("%s💡 Quick Stats:%s You have %s%d%s total logs recorded.\n", ColorGray, ColorReset, ColorCyan, len(logs), ColorReset)
}

func printFullUsage() {
	fmt.Println(ColorGreen + ColorBold + splashBanner + ColorReset)
	fmt.Printf("            %s%sv%s%s | Agent Track: Detailed Help\n\n", ColorGreen, ColorBold, Version, ColorReset)

	fmt.Println(ColorYellow + "📚 Full Command List" + ColorReset)
	fmt.Println()

	fmt.Println(ColorCyan + "📝 Logging & Viewing" + ColorReset)
	printUsageItem(`atrack log "message" [-c category] [-t tag1,tag2]`, "Add a manual log entry")
	printUsageItem(`atrack auto "q" "a" "model" in out`, "Save an AI Q&A log (internal use/scripts)")
	printUsageItem(`atrack list [date] [--from YYYY-MM-DD --to YYYY-MM-DD]`, "Filter logs by date")
	printUsageItem(`atrack list model "name"|all`, "List logs by AI model")
	printUsageItem(`atrack list category "name"|all`, "List logs by category")
	printUsageItem(`atrack watch`, "Monitor logs in real-time")
	printUsageItem(`atrack dashboard`, "Open the interactive dashboard")
	fmt.Println()

	fmt.Println(ColorCyan + "🔍 Search & Analysis" + ColorReset)
	printUsageItem(`atrack search "keyword"`, "Find logs by keyword")
	printUsageItem(`atrack search model|tag "value"`, "Find logs by model or tag")
	printUsageItem(`atrack summary [today|week|month]`, "Periodic activity summary")
	printUsageItem(`atrack stats | model | cost | today`, "Detailed statistics and costs")
	printUsageItem(`atrack tag list`, "List all used tags")
	fmt.Println()

	fmt.Println(ColorCyan + "🛠 Management" + ColorReset)
	printUsageItem(`atrack init`, "Initialize AgentTrack rules in the current project")
	printUsageItem(`atrack edit <index> [field] <value>`, "Edit a log entry")
	printUsageItem(`atrack delete <index>`, "Delete a log entry")
	printUsageItem(`atrack report [--ai] [timeframe]`, "Generate developer Stand-up Report")
	printUsageItem(`atrack export [md|csv|json]`, "Export data to files")
	printUsageItem(`atrack pricing sync [all|model]`, "Sync model prices from OpenRouter")
	printUsageItem(`atrack config [show|get|set|reset]`, "Manage application configuration")
	printUsageItem(`atrack autostart [install|uninstall|run]`, "Install or run the auto-start service")
	printUsageItem(`atrack reset [--yes]`, "Delete all logs and reset config to defaults")
	printUsageItem(`atrack uninstall [--yes]`, "Remove app data, shell hooks, and local atrack binary")
	printUsageItem(`atrack update`, "Attempt to self-update or show update instructions")
	printUsageItem(`atrack info`, "Show system paths and info")
	printUsageItem(`atrack version`, "Show app version")
	printUsageItem(`atrack clear`, "Wipe all log data")
	fmt.Println()
}

func getGitContext(workspace string) (branch, root string) {
	cmdBranch := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD")
	cmdBranch.Dir = workspace
	if out, err := cmdBranch.Output(); err == nil {
		branch = strings.TrimSpace(string(out))
	}

	cmdRoot := exec.Command("git", "rev-parse", "--show-toplevel")
	cmdRoot.Dir = workspace
	if out, err := cmdRoot.Output(); err == nil {
		root = strings.TrimSpace(string(out))
	}
	return
}
