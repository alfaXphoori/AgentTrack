package app

import (
	"os"
	"testing"
)

// Token counting uses the embedded table: it must work without the network
// and never write tiktoken's download cache.
func TestEstimateTokensIsOffline(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("TIKTOKEN_CACHE_DIR", cache)
	t.Setenv("DATA_GYM_CACHE_DIR", cache)
	loadConfig()
	config.TokenEstimation.Enabled = true

	if got := estimateTokens("hello world"); got != 2 {
		t.Fatalf("estimateTokens(hello world) = %d, want 2 (cl100k_base)", got)
	}
	if got := estimateTokens("สวัสดีครับ AgentTrack"); got <= 0 {
		t.Fatalf("estimateTokens(thai) = %d", got)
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
