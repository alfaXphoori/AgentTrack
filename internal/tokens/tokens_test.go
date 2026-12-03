package tokens

import (
	"os"
	"testing"

	"github.com/alfaXphoori/AgentTrack/internal/model"
)

// Token counting uses the embedded table: it must work without the network
// and never write tiktoken's download cache.
func TestEstimateTokensIsOffline(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("TIKTOKEN_CACHE_DIR", cache)
	t.Setenv("DATA_GYM_CACHE_DIR", cache)
	cfg := model.DefaultConfig().TokenEstimation
	cfg.Enabled = true

	if got := Estimate("hello world", cfg); got != 2 {
		t.Fatalf("Estimate(hello world) = %d, want 2 (cl100k_base)", got)
	}
	if got := Estimate("สวัสดีครับ AgentTrack", cfg); got <= 0 {
		t.Fatalf("Estimate(thai) = %d", got)
	}
	cfg.Enabled = false
	if got := Estimate("hello world", cfg); got != 0 {
		t.Fatalf("Estimate with estimation off = %d, want 0", got)
	}
	if entries, _ := os.ReadDir(cache); len(entries) != 0 {
		t.Fatalf("tiktoken downloaded into its cache: %v", entries)
	}
}

func TestEmbeddedLoaderRefusesOtherEncodings(t *testing.T) {
	if _, err := (embeddedBpeLoader{}).LoadTiktokenBpe("https://example.invalid/o200k_base.tiktoken"); err == nil {
		t.Fatal("expected an error for a non-embedded encoding")
	}
	ranks, err := (embeddedBpeLoader{}).LoadTiktokenBpe("https://openaipublic.blob.core.windows.net/encodings/cl100k_base.tiktoken")
	if err != nil || len(ranks) < 100_000 {
		t.Fatalf("cl100k ranks = %d (err %v)", len(ranks), err)
	}
}
