package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestFetchUsageRunsProvidersInParallel(t *testing.T) {
	orig := providers
	t.Cleanup(func() { providers = orig })

	for i := range providers {
		name := providers[i].name
		providers[i].fetch = func() (quotas, error) {
			time.Sleep(120 * time.Millisecond)
			return quotas{name + "/Weekly": {Left: 50}}, nil
		}
	}

	start := time.Now()
	result := fetchUsage(allProviders)
	elapsed := time.Since(start)

	if elapsed >= 300*time.Millisecond {
		t.Fatalf("expected parallel fetch under 300ms, took %v", elapsed)
	}
	for i, ok := range result.Success {
		if !ok {
			t.Fatalf("provider %d did not succeed", i)
		}
	}
	if len(result.Data) != len(providers) {
		t.Fatalf("expected %d quotas, got %d", len(providers), len(result.Data))
	}
}

func TestUsageCacheRoundTripFiltersExpiredAndAttachesPlan(t *testing.T) {
	origPos := positionFile
	origPlans := plans
	t.Cleanup(func() {
		positionFile = origPos
		plans = origPlans
	})

	dir := t.TempDir()
	positionFile = filepath.Join(dir, "position.txt")

	now := time.Date(2026, 12, 8, 15, 0, 0, 0, time.UTC)
	activeReset := now.Add(48 * time.Hour)
	expiredReset := now.Add(-1 * time.Hour)

	plans = map[string]pacePlan{
		"Codex/Weekly": {
			Reset:       activeReset,
			Length:      week,
			Day:         5,
			OpeningLeft: 40,
			PerDay:      20,
			LastLeft:    35,
			LastSeen:    now.Add(-5 * time.Minute),
		},
	}

	saveUsageCache(quotas{
		"Codex/Weekly":   {Left: 35, Reset: activeReset, Length: week},
		"Codex/5h":       {Left: 10, Reset: expiredReset, Length: 5 * time.Hour},
		"OpenCode Go/5h": {Left: 80},
	})

	loaded := quotas{}
	loadUsageCache(loaded, now)

	if _, ok := loaded["Codex/5h"]; ok {
		t.Fatal("expected expired quota to be filtered out")
	}
	q, ok := loaded["Codex/Weekly"]
	if !ok {
		t.Fatal("expected unexpired quota to be loaded")
	}
	if q.Plan == nil || q.Plan.OpeningLeft != 40 {
		t.Fatalf("expected matching pace plan to be attached, got %+v", q.Plan)
	}
	if got, ok := loaded["OpenCode Go/5h"]; !ok || got.Left != 80 {
		t.Fatalf("expected zero-reset quota to be loaded, got %+v (ok=%v)", got, ok)
	}
}
