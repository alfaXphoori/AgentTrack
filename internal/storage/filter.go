package storage

import (
	"strings"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/model"
)

// EntryModel returns the entry's model, or defaultModel when it has none.
func EntryModel(log model.LogEntry, defaultModel string) string {
	if log.Model == "" {
		return defaultModel
	}
	return log.Model
}

// EntryCategory returns the entry's category, or "General" when it has none.
func EntryCategory(log model.LogEntry) string {
	if log.Category == "" {
		return "General"
	}
	return log.Category
}

// Filter selects entries. DefaultModel stands in for an entry's empty model;
// timestamps are read in Loc.
type Filter struct {
	DefaultModel string
	Loc          *time.Location
}

// Apply returns the entries that match every criterion set in opts.
func (f Filter) Apply(logs []model.LogEntry, opts model.FilterOptions) []model.LogEntry {
	var filtered []model.LogEntry
	for _, log := range logs {
		if !f.MatchesDate(log, opts.DateFilter) {
			continue
		}
		if opts.Keyword != "" && !f.MatchesKeyword(log, opts.Keyword) {
			continue
		}
		if opts.Model != "" && !strings.Contains(strings.ToLower(EntryModel(log, f.DefaultModel)), strings.ToLower(opts.Model)) {
			continue
		}
		if opts.Category != "" && !strings.Contains(strings.ToLower(EntryCategory(log)), strings.ToLower(opts.Category)) {
			continue
		}
		if opts.Tag != "" && !HasTag(log, opts.Tag) {
			continue
		}
		filtered = append(filtered, log)
	}
	return filtered
}

// HasTag reports whether a tag of the entry contains tag, ignoring case.
func HasTag(log model.LogEntry, tag string) bool {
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

// MatchesKeyword reports whether the entry's text, category, model or a tag
// contains keyword, ignoring case.
func (f Filter) MatchesKeyword(log model.LogEntry, keyword string) bool {
	keyword = strings.ToLower(keyword)
	if keyword == "" {
		return true
	}

	fields := []string{
		log.Message,
		log.Question,
		log.Answer,
		EntryCategory(log),
		EntryModel(log, f.DefaultModel),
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

// MatchesDate reports whether the entry falls within filter: on the Exact
// date prefix, and between From and the end of To's day.
func (f Filter) MatchesDate(log model.LogEntry, filter model.DateFilter) bool {
	if filter.Exact != "" && !strings.HasPrefix(log.Timestamp, filter.Exact) {
		return false
	}

	if filter.From == nil && filter.To == nil {
		return true
	}

	logTime, err := time.ParseInLocation("2006-01-02 15:04:05", log.Timestamp, f.loc())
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

func (f Filter) loc() *time.Location {
	if f.Loc == nil {
		return time.Local
	}
	return f.Loc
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

// EntriesMatch reports whether a and b are the same stored entry.
// defaultModel stands in for an empty model.
func EntriesMatch(a model.LogEntry, b model.LogEntry, defaultModel string) bool {
	return a.Timestamp == b.Timestamp &&
		a.Category == b.Category &&
		a.Message == b.Message &&
		a.Question == b.Question &&
		a.Answer == b.Answer &&
		a.Workspace == b.Workspace &&
		strings.EqualFold(EntryModel(a, defaultModel), EntryModel(b, defaultModel)) &&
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
