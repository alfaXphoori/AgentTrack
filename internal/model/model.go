// Package model holds AgentTrack's data types: the log entry and the
// configuration, as stored in the log files and config.json.
package model

import "time"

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
	// Cache rates; 0 means unknown, priced from the input rate (see the
	// cost calculation).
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
	// File is the log file the entry was read from (never stored).
	File string `json:"-"`
	// FromWatcher marks entries a watcher read from a transcript: their
	// workspace is never guessed from the process's own directory. Never
	// stored.
	FromWatcher bool `json:"-"`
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

// DefaultConfig returns the settings used where config.json has none.
func DefaultConfig() Config {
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

// Location returns the configured time zone, or the local one when it is
// unset or unknown.
func (c Config) Location() *time.Location {
	loc, _ := time.LoadLocation(c.Timezone)
	if loc == nil {
		return time.Local
	}
	return loc
}
