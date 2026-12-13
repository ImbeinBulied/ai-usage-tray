package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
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

func (t tokenUsageTotals) inputTotal() int64 {
	return t.UncachedInputTokens + t.CachedInputTokens + t.CacheCreationTokens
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

type tokenDayUsage struct {
	Day         string
	Codex       int64
	OpenCode    int64
	Antigravity int64
	Other       int64
}

func (d tokenDayUsage) total() int64 {
	return d.Codex + d.OpenCode + d.Antigravity + d.Other
}

type monthlyTokenUsage struct {
	Available bool
	Month     time.Time
	ReadAt    time.Time
	Providers []tokenProviderUsage
	Totals    tokenUsageTotals
	Days      []tokenDayUsage
}

var monthlyTokens monthlyTokenUsage

func tokenUsageCacheFile() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".t3", "userdata", "usage-summary-cache-v1.json")
}

func codexSessionsDir() string {
	if codexHome := strings.TrimSpace(os.Getenv("CODEX_HOME")); codexHome != "" {
		return filepath.Join(codexHome, "sessions")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".codex", "sessions")
}

func loadMonthlyTokens(now time.Time) {
	var latest tokenUsageSummary
	hasCache := false
	if path := tokenUsageCacheFile(); path != "" {
		var cache tokenUsageCache
		if readJSON(path, &cache) == nil && len(cache.Entries) > 0 {
			latest = cache.Entries[0].Summary
			for _, entry := range cache.Entries[1:] {
				if entry.Summary.ReadAt.After(latest.ReadAt) {
					latest = entry.Summary
				}
			}
			hasCache = true
		}
	}
	location := now.Location()
	if latest.TimeZone != "" {
		if loaded, err := time.LoadLocation(latest.TimeZone); err == nil {
			location = loaded
		}
	}
	localNow := now.In(location)
	month := time.Date(localNow.Year(), localNow.Month(), 1, 0, 0, 0, 0, location)
	extraCodex, scanned := scanCodexSessionTokens(codexSessionsDir(), month, latest.ReadAt)
	if !hasCache && !scanned {
		return
	}
	if scanned {
		latest.ReadAt = now
	}
	monthlyTokens = aggregateMonthlyTokens(latest, extraCodex, now)
}

type codexSessionLine struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type codexTurnContext struct {
	Model string `json:"model"`
}

type codexTokenCountEvent struct {
	Type string `json:"type"`
	Info *struct {
		TotalTokenUsage            *codexTokenUsage `json:"total_token_usage"`
		LastTokenUsage             *codexTokenUsage `json:"last_token_usage"`
		LastUsageIncludesReasoning *bool            `json:"last_usage_includes_reasoning"`
	} `json:"info"`
}

type codexTokenUsage struct {
	InputTokens           int64 `json:"input_tokens"`
	CachedInputTokens     int64 `json:"cached_input_tokens"`
	CacheWriteInputTokens int64 `json:"cache_write_input_tokens"`
	OutputTokens          int64 `json:"output_tokens"`
	ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
	TotalTokens           int64 `json:"total_tokens"`
}

func scanCodexSessionTokens(dir string, month time.Time, after time.Time) (map[string]int64, bool) {
	if dir == "" {
		return nil, false
	}
	monthDir := filepath.Join(dir, month.Format("2006"), month.Format("01"))
	if _, err := os.Stat(monthDir); err != nil {
		return nil, false
	}
	monthKey := month.Format("2006-01")
	totals := map[string]int64{}
	_ = filepath.WalkDir(monthDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			return nil
		}
		if !after.IsZero() {
			info, statErr := entry.Info()
			if statErr != nil || !info.ModTime().After(after) {
				return nil
			}
		}
		scanCodexSessionFile(path, monthKey, month.Location(), after, totals)
		return nil
	})
	return totals, true
}

func scanCodexSessionFile(path, monthKey string, loc *time.Location, after time.Time, totals map[string]int64) {
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	model := ""
	var prevTotal *codexTokenUsage
	for scanner.Scan() {
		line := scanner.Bytes()
		// Only turn_context (model) and token_count events add totals.
		if len(line) == 0 || (!bytes.Contains(line, []byte("turn_context")) && !bytes.Contains(line, []byte("token_count"))) {
			continue
		}
		var record codexSessionLine
		if json.Unmarshal(line, &record) != nil {
			continue
		}
		switch record.Type {
		case "turn_context":
			var ctx codexTurnContext
			if json.Unmarshal(record.Payload, &ctx) == nil && ctx.Model != "" {
				model = ctx.Model
			}
		case "event_msg":
			var event codexTokenCountEvent
			if json.Unmarshal(record.Payload, &event) != nil || event.Type != "token_count" || event.Info == nil {
				continue
			}
			if event.Info.TotalTokenUsage != nil {
				if prevTotal != nil && *prevTotal == *event.Info.TotalTokenUsage {
					continue
				}
				copied := *event.Info.TotalTokenUsage
				prevTotal = &copied
			}
			if model == "" || event.Info.LastTokenUsage == nil {
				continue
			}
			ts, err := time.Parse(time.RFC3339Nano, record.Timestamp)
			if err != nil {
				continue
			}
			if !after.IsZero() && !ts.After(after) {
				continue
			}
			if ts.In(loc).Format("2006-01") != monthKey {
				continue
			}
			lu := event.Info.LastTokenUsage
			count := lu.InputTokens + lu.OutputTokens
			if event.Info.LastUsageIncludesReasoning != nil && !*event.Info.LastUsageIncludesReasoning {
				count += lu.ReasoningOutputTokens
			}
			if count > 0 {
				totals[model] += count
			}
		}
	}
}

func aggregateMonthlyTokens(summary tokenUsageSummary, extraCodex map[string]int64, now time.Time) monthlyTokenUsage {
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
	byDay := map[string]*tokenDayUsage{}
	var totals tokenUsageTotals
	for _, bucket := range summary.Buckets {
		if !strings.HasPrefix(bucket.Day, monthKey) || bucket.Provider == "" || bucket.Model == "" {
			continue
		}
		if summaryByProvider[bucket.Provider] == nil {
			summaryByProvider[bucket.Provider] = map[string]int64{}
		}
		n := bucket.Totals.total()
		summaryByProvider[bucket.Provider][bucket.Model] += n
		totals.UncachedInputTokens += bucket.Totals.UncachedInputTokens
		totals.CachedInputTokens += bucket.Totals.CachedInputTokens
		totals.CacheCreationTokens += bucket.Totals.CacheCreationTokens
		totals.OutputTokens += bucket.Totals.OutputTokens
		totals.ReasoningTokens += bucket.Totals.ReasoningTokens
		day := byDay[bucket.Day]
		if day == nil {
			day = &tokenDayUsage{Day: bucket.Day}
			byDay[bucket.Day] = day
		}
		switch strings.ToLower(bucket.Provider) {
		case "codex":
			day.Codex += n
		case "opencode":
			day.OpenCode += n
		case "antigravity":
			day.Antigravity += n
		default:
			day.Other += n
		}
	}
	todayKey := localNow.Format("2006-01-02")
	for model, tokens := range extraCodex {
		if model == "" || tokens <= 0 {
			continue
		}
		if summaryByProvider["codex"] == nil {
			summaryByProvider["codex"] = map[string]int64{}
		}
		summaryByProvider["codex"][model] += tokens
		day := byDay[todayKey]
		if day == nil {
			day = &tokenDayUsage{Day: todayKey}
			byDay[todayKey] = day
		}
		day.Codex += tokens
	}

	days := make([]tokenDayUsage, 0, len(byDay))
	for _, day := range byDay {
		if day.total() > 0 {
			days = append(days, *day)
		}
	}
	sort.Slice(days, func(a, b int) bool {
		return days[a].Day < days[b].Day
	})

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
		Totals:    totals,
		Days:      days,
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
