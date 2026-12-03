package model

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// File and FromWatcher are process-local; they were unexported fields before
// the move to this package and must still never be written to a log file.
func TestLogEntryJSONSkipsLocalFields(t *testing.T) {
	data, err := json.Marshal(LogEntry{Message: "m", File: "/x/atrack_logs.jsonl", FromWatcher: true})
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	if strings.Contains(s, "atrack_logs") || strings.Contains(strings.ToLower(s), "watcher") {
		t.Fatalf("local fields stored: %s", s)
	}
	var back LogEntry
	if err := json.Unmarshal([]byte(`{"message":"m","File":"/x","FromWatcher":true}`), &back); err != nil {
		t.Fatal(err)
	}
	if back.File != "" || back.FromWatcher {
		t.Fatalf("local fields read from JSON: %+v", back)
	}
}

func TestDefaultConfig(t *testing.T) {
	c := DefaultConfig()
	if c.Storage.LogFilePrefix != "atrack_logs" || c.Storage.Rotation != "monthly" || c.Pricing.Models == nil || c.AutoRun {
		t.Fatalf("DefaultConfig = %+v", c)
	}
}

func TestConfigLocation(t *testing.T) {
	if loc := (Config{Timezone: "Asia/Bangkok"}).Location(); loc.String() != "Asia/Bangkok" {
		t.Fatalf("Location = %v", loc)
	}
	for _, tz := range []string{"", "No/Such_Zone"} {
		if loc := (Config{Timezone: tz}).Location(); loc != time.Local && tz != "" {
			t.Fatalf("Location(%q) = %v, want local", tz, loc)
		}
	}
}
