package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type tokenUsageCache struct {
	Entries []tokenUsageEntry `json:"entries"`
}

type tokenUsageEntry struct {
	Summary tokenUsageSummary `json:"summary"`
}

type tokenUsageSummary struct {
	ReadAt   time.Time          `json:"readAt"`
	TimeZone string             `json:"timeZone"`
	Buckets  []tokenUsageBucket `json:"buckets"`
}

type tokenUsageBucket struct {
	Day      string           `json:"day"`
	Provider string           `json:"provider"`
	Model    string           `json:"model"`
	Totals   tokenUsageTotals `json:"totals"`
}

type tokenUsageTotals struct {
	UncachedInputTokens int64 `json:"uncachedInputTokens"`
	CachedInputTokens   int64 `json:"cachedInputTokens"`
	CacheCreationTokens int64 `json:"cacheCreationTokens"`
	OutputTokens        int64 `json:"outputTokens"`
	ReasoningTokens     int64 `json:"reasoningTokens"`
}

func (t tokenUsageTotals) total() int64 {
	return t.UncachedInputTokens + t.CachedInputTokens + t.CacheCreationTokens + t.OutputTokens + t.ReasoningTokens
}

type tokenModelUsage struct {
	Model  string
	Tokens int64
}

type tokenProviderUsage struct {
	Provider string
	Tokens   int64
	Models   []tokenModelUsage
}

type monthlyTokenUsage struct {
	Available bool
	Month     time.Time
	ReadAt    time.Time
	Providers []tokenProviderUsage
}

var monthlyTokens monthlyTokenUsage

func tokenUsageCacheFile() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".t3", "userdata", "usage-summary-cache-v1.json")
}

func loadMonthlyTokens(now time.Time) {
	path := tokenUsageCacheFile()
	if path == "" {
		return
	}
	var cache tokenUsageCache
	if readJSON(path, &cache) != nil || len(cache.Entries) == 0 {
		return
	}
	latest := cache.Entries[0].Summary
	for _, entry := range cache.Entries[1:] {
		if entry.Summary.ReadAt.After(latest.ReadAt) {
			latest = entry.Summary
		}
	}
	monthlyTokens = aggregateMonthlyTokens(latest, now)
}

func aggregateMonthlyTokens(summary tokenUsageSummary, now time.Time) monthlyTokenUsage {
	location := now.Location()
	if summary.TimeZone != "" {
		if loaded, err := time.LoadLocation(summary.TimeZone); err == nil {
			location = loaded
		}
	}
	localNow := now.In(location)
	monthKey := localNow.Format("2006-01")
	month := time.Date(localNow.Year(), localNow.Month(), 1, 0, 0, 0, 0, location)
	summaryByProvider := map[string]map[string]int64{}
	for _, bucket := range summary.Buckets {
		if !strings.HasPrefix(bucket.Day, monthKey) || bucket.Provider == "" || bucket.Model == "" {
			continue
		}
		if summaryByProvider[bucket.Provider] == nil {
			summaryByProvider[bucket.Provider] = map[string]int64{}
		}
		summaryByProvider[bucket.Provider][bucket.Model] += bucket.Totals.total()
	}

	providers := []tokenProviderUsage{
		{Provider: "codex"},
		{Provider: "opencode"},
		{Provider: "antigravity"},
	}
	seen := map[string]bool{"codex": true, "opencode": true, "antigravity": true}
	for provider := range summaryByProvider {
		if !seen[provider] {
			providers = append(providers, tokenProviderUsage{Provider: provider})
			seen[provider] = true
		}
	}
	for i := range providers {
		models := summaryByProvider[providers[i].Provider]
		for model, tokens := range models {
			if tokens > 0 {
				providers[i].Models = append(providers[i].Models, tokenModelUsage{Model: model, Tokens: tokens})
				providers[i].Tokens += tokens
			}
		}
		sort.Slice(providers[i].Models, func(a, b int) bool {
			if providers[i].Models[a].Tokens == providers[i].Models[b].Tokens {
				return providers[i].Models[a].Model < providers[i].Models[b].Model
			}
			return providers[i].Models[a].Tokens > providers[i].Models[b].Tokens
		})
	}
	sort.SliceStable(providers[3:], func(a, b int) bool {
		return providers[3+a].Provider < providers[3+b].Provider
	})

	return monthlyTokenUsage{
		Available: true,
		Month:     month,
		ReadAt:    summary.ReadAt,
		Providers: providers,
	}
}

func tokenProviderName(provider string) string {
	switch strings.ToLower(provider) {
	case "codex":
		return "Codex"
	case "opencode":
		return "OpenCode"
	case "antigravity":
		return "Antigravity"
	default:
		if provider == "" {
			return "Unknown"
		}
		return strings.ToUpper(provider[:1]) + provider[1:]
	}
}

func compactTokenCount(tokens int64) string {
	switch {
	case tokens >= 1_000_000_000:
		return fmt.Sprintf("%.2fB", float64(tokens)/1_000_000_000)
	case tokens >= 1_000_000:
		return fmt.Sprintf("%.2fM", float64(tokens)/1_000_000)
	case tokens >= 1_000:
		return fmt.Sprintf("%.1fK", float64(tokens)/1_000)
	default:
		return fmt.Sprintf("%d", tokens)
	}
}
