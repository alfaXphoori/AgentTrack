package pricing

import "github.com/alfaXphoori/AgentTrack/internal/model"

// builtinPrices is the last fallback for pricing, used when the config and
// every remote price list (OpenRouter, LiteLLM, models.dev) lack a model, for
// example offline before any list was fetched. Rates are per 1K tokens.
//
// Generated on 2026-12-02 from LiteLLM's model_prices_and_context_window.json
// (Anthropic, OpenAI, Google) and models.dev (xAI, DeepSeek, Mistral). Prices
// change; the remote lists take precedence and are refreshed daily.
var builtinPrices = map[string]model.ModelPrice{
	"claude-haiku-4-5":       {InputPer1K: 0.001, OutputPer1K: 0.005, CacheReadPer1K: 0.0001, CacheWritePer1K: 0.00125},
	"claude-haiku-5-5":       {InputPer1K: 0.0001, OutputPer1K: 0.0005, CacheReadPer1K: 0.00001, CacheWritePer1K: 0.000125},
	"claude-opus-4-5":        {InputPer1K: 0.005, OutputPer1K: 0.025, CacheReadPer1K: 0.0005, CacheWritePer1K: 0.00625},
	"claude-opus-4-6":        {InputPer1K: 0.005, OutputPer1K: 0.025, CacheReadPer1K: 0.0005, CacheWritePer1K: 0.00625},
	"claude-opus-4-7":        {InputPer1K: 0.005, OutputPer1K: 0.025, CacheReadPer1K: 0.0005, CacheWritePer1K: 0.00625},
	"claude-opus-4-8":        {InputPer1K: 0.005, OutputPer1K: 0.025, CacheReadPer1K: 0.0005, CacheWritePer1K: 0.00625},
	"claude-opus-5":          {InputPer1K: 0.005, OutputPer1K: 0.025, CacheReadPer1K: 0.0005, CacheWritePer1K: 0.00625},
	"claude-opus-5-5":        {InputPer1K: 0.004, OutputPer1K: 0.02, CacheReadPer1K: 0.0002, CacheWritePer1K: 0.005},
	"claude-sonnet-4-5":      {InputPer1K: 0.003, OutputPer1K: 0.015, CacheReadPer1K: 0.0003, CacheWritePer1K: 0.00375},
	"claude-sonnet-4-6":      {InputPer1K: 0.003, OutputPer1K: 0.015, CacheReadPer1K: 0.0003, CacheWritePer1K: 0.00375},
	"claude-sonnet-5":        {InputPer1K: 0.002, OutputPer1K: 0.01, CacheReadPer1K: 0.0002, CacheWritePer1K: 0.0025},
	"claude-sonnet-5-5":      {InputPer1K: 0.002, OutputPer1K: 0.01, CacheReadPer1K: 0.0001, CacheWritePer1K: 0.0025},
	"codestral-latest":       {InputPer1K: 0.0003, OutputPer1K: 0.0009, CacheReadPer1K: 0.00003},
	"deepseek-v4-flash":      {InputPer1K: 0.00015, OutputPer1K: 0.0006, CacheReadPer1K: 0.000003},
	"deepseek-v4-pro":        {InputPer1K: 0.00066, OutputPer1K: 0.00198, CacheReadPer1K: 0.000022},
	"gemini-2.5-flash":       {InputPer1K: 0.0003, OutputPer1K: 0.0025, CacheReadPer1K: 0.00003},
	"gemini-2.5-pro":         {InputPer1K: 0.00125, OutputPer1K: 0.01, CacheReadPer1K: 0.000125},
	"gemini-3-flash-preview": {InputPer1K: 0.0005, OutputPer1K: 0.003, CacheReadPer1K: 0.00005},
	"gemini-3.1-pro-preview": {InputPer1K: 0.002, OutputPer1K: 0.012, CacheReadPer1K: 0.0002},
	"gemini-3.5-flash":       {InputPer1K: 0.0015, OutputPer1K: 0.009, CacheReadPer1K: 0.00015},
	"gemini-3.6-flash":       {InputPer1K: 0.00075, OutputPer1K: 0.00375, CacheReadPer1K: 0.000075},
	"gemini-3.7-flash":       {InputPer1K: 0.00075, OutputPer1K: 0.00375, CacheReadPer1K: 0.000075},
	"gemini-3.8-flash":       {InputPer1K: 0.00075, OutputPer1K: 0.00375, CacheReadPer1K: 0.000075},
	"gpt-4.1":                {InputPer1K: 0.002, OutputPer1K: 0.008, CacheReadPer1K: 0.0005},
	"gpt-4.1-mini":           {InputPer1K: 0.0004, OutputPer1K: 0.0016, CacheReadPer1K: 0.0001},
	"gpt-4o":                 {InputPer1K: 0.0025, OutputPer1K: 0.01, CacheReadPer1K: 0.00125},
	"gpt-4o-mini":            {InputPer1K: 0.00015, OutputPer1K: 0.0006, CacheReadPer1K: 0.000075},
	"gpt-5":                  {InputPer1K: 0.00125, OutputPer1K: 0.01, CacheReadPer1K: 0.000125},
	"gpt-5-mini":             {InputPer1K: 0.00025, OutputPer1K: 0.002, CacheReadPer1K: 0.000025},
	"gpt-5-nano":             {InputPer1K: 0.00005, OutputPer1K: 0.0004, CacheReadPer1K: 0.000005},
	"gpt-5.1":                {InputPer1K: 0.00125, OutputPer1K: 0.01, CacheReadPer1K: 0.000125},
	"gpt-5.2":                {InputPer1K: 0.00175, OutputPer1K: 0.014, CacheReadPer1K: 0.000175},
	"gpt-5.4":                {InputPer1K: 0.0025, OutputPer1K: 0.015, CacheReadPer1K: 0.00025},
	"gpt-5.4-mini":           {InputPer1K: 0.00075, OutputPer1K: 0.0045, CacheReadPer1K: 0.000075},
	"gpt-5.4-nano":           {InputPer1K: 0.0002, OutputPer1K: 0.00125, CacheReadPer1K: 0.00002},
	"gpt-5.5":                {InputPer1K: 0.005, OutputPer1K: 0.03, CacheReadPer1K: 0.0005},
	"gpt-5.6":                {InputPer1K: 0.005, OutputPer1K: 0.03, CacheReadPer1K: 0.0005, CacheWritePer1K: 0.00625},
	"grok-4.3":               {InputPer1K: 0.00125, OutputPer1K: 0.0025, CacheReadPer1K: 0.0002},
	"grok-4.5":               {InputPer1K: 0.002, OutputPer1K: 0.006, CacheReadPer1K: 0.0003},
	"grok-4.6":               {InputPer1K: 0.002, OutputPer1K: 0.006, CacheReadPer1K: 0.0005},
	"grok-4.7":               {InputPer1K: 0.002, OutputPer1K: 0.006, CacheReadPer1K: 0.0005},
	"mistral-large-latest":   {InputPer1K: 0.0007, OutputPer1K: 0.0021, CacheReadPer1K: 0.00007},
	"mistral-medium-latest":  {InputPer1K: 0.0015, OutputPer1K: 0.0075, CacheReadPer1K: 0.00015},
	"mistral-small-latest":   {InputPer1K: 0.00015, OutputPer1K: 0.0006, CacheReadPer1K: 0.000015},
	"o3":                     {InputPer1K: 0.002, OutputPer1K: 0.008, CacheReadPer1K: 0.0005},
	"o4-mini":                {InputPer1K: 0.0011, OutputPer1K: 0.0044, CacheReadPer1K: 0.000275},
}
