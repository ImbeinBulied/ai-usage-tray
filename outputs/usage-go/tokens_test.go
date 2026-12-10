package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAggregateMonthlyTokensGroupsProvidersAndModels(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	summary := tokenUsageSummary{
		ReadAt:   now.Add(-5 * time.Minute),
		TimeZone: "UTC",
		Buckets: []tokenUsageBucket{
			{
				Day: "2026-12-02", Provider: "codex", Model: "gpt-6.2-sol",
				Totals: tokenUsageTotals{UncachedInputTokens: 100, CachedInputTokens: 900, OutputTokens: 25, ReasoningTokens: 5},
			},
			{
				Day: "2026-12-03", Provider: "codex", Model: "gpt-6.2-sol",
				Totals: tokenUsageTotals{UncachedInputTokens: 50, OutputTokens: 10},
			},
			{
				Day: "2026-12-03", Provider: "opencode", Model: "deepseek-v4.1-flash",
				Totals: tokenUsageTotals{UncachedInputTokens: 400, CachedInputTokens: 500, OutputTokens: 20},
			},
			{
				Day: "2026-11-30", Provider: "antigravity", Model: "gemini-4-neon",
				Totals: tokenUsageTotals{UncachedInputTokens: 9999},
			},
		},
	}

	got := aggregateMonthlyTokens(summary, now)
	if !got.Available || got.Month.Month() != time.December {
		t.Fatalf("unexpected monthly summary: %+v", got)
	}
	if len(got.Providers) != 3 {
		t.Fatalf("expected three provider rows, got %+v", got.Providers)
	}
	if codex := got.Providers[0]; codex.Provider != "codex" || codex.Tokens != 1090 || len(codex.Models) != 1 {
		t.Fatalf("unexpected Codex total: %+v", codex)
	}
	if openCode := got.Providers[1]; openCode.Provider != "opencode" || openCode.Tokens != 920 {
		t.Fatalf("unexpected OpenCode total: %+v", openCode)
	}
	if antigravity := got.Providers[2]; antigravity.Provider != "antigravity" || antigravity.Tokens != 0 {
		t.Fatalf("previous-month tokens leaked into the current month: %+v", antigravity)
	}
}

func TestCompactTokenCount(t *testing.T) {
	for tokens, want := range map[int64]string{
		999:           "999",
		1_500:         "1.5K",
		2_250_000:     "2.25M",
		1_650_000_000: "1.65B",
	} {
		if got := compactTokenCount(tokens); got != want {
			t.Errorf("compactTokenCount(%d): got %q, want %q", tokens, got, want)
		}
	}
}

func TestLoadMonthlyTokensReadsT3Cache(t *testing.T) {
	original := monthlyTokens
	t.Cleanup(func() { monthlyTokens = original })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	directory := filepath.Join(home, ".t3", "userdata")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	cache := tokenUsageCache{Entries: []tokenUsageEntry{{Summary: tokenUsageSummary{
		ReadAt:   now.Add(-time.Minute),
		TimeZone: "UTC",
		Buckets: []tokenUsageBucket{{
			Day: "2026-12-10", Provider: "codex", Model: "gpt-6.2-sol",
			Totals: tokenUsageTotals{UncachedInputTokens: 1000, CachedInputTokens: 2000, OutputTokens: 500},
		}},
	}}}}
	data, err := json.Marshal(cache)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "usage-summary-cache-v1.json"), data, 0600); err != nil {
		t.Fatal(err)
	}

	loadMonthlyTokens(now)
	if !monthlyTokens.Available || len(monthlyTokens.Providers) != 3 {
		t.Fatalf("expected a loaded monthly token summary, got %+v", monthlyTokens)
	}
	if got := monthlyTokens.Providers[0]; got.Provider != "codex" || got.Tokens != 3500 {
		t.Fatalf("unexpected Codex usage after cache load: %+v", got)
	}
}
