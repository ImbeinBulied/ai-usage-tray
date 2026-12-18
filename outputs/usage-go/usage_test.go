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

func TestApplyUsageKeepsNewerLiveDataOverOlderT3Snapshot(t *testing.T) {
	origPos := positionFile
	origPlans := plans
	t.Cleanup(func() {
		positionFile = origPos
		plans = origPlans
	})

	positionFile = filepath.Join(t.TempDir(), "position.txt")
	plans = map[string]pacePlan{}

	now := time.Date(2026, 12, 8, 21, 25, 0, 0, time.UTC)
	reset := now.Add(48 * time.Hour)
	data := quotas{
		"OpenCode Go/Monthly": {Left: 6, Reset: reset, Length: 30 * allocationDay},
	}

	// Older T3 snapshot must not overwrite unexpired live data in memory.
	applyUsage(data, refreshResult{
		Data: quotas{
			"OpenCode Go/Monthly": {Left: 7, Reset: reset, Length: 30 * allocationDay, CheckedAt: now.Add(-4 * time.Hour)},
		},
		Success: [len(providers)]bool{false, true, false},
	}, now)
	if got := data["OpenCode Go/Monthly"]; got.Left != 6 || !got.CheckedAt.IsZero() {
		t.Fatalf("stale T3 snapshot overwrote live data: %+v", got)
	}

	// On an empty cache, the T3 snapshot should still be accepted.
	empty := quotas{}
	snapTime := now.Add(-4 * time.Hour)
	applyUsage(empty, refreshResult{
		Data: quotas{
			"OpenCode Go/Monthly": {Left: 7, Reset: reset, Length: 30 * allocationDay, CheckedAt: snapTime},
		},
		Success: [len(providers)]bool{false, true, false},
	}, now)
	if got := empty["OpenCode Go/Monthly"]; got.Left != 7 || !got.CheckedAt.Equal(snapTime) {
		t.Fatalf("expected T3 snapshot on empty state, got %+v", got)
	}
}

func TestApplyUsageIsolatesSnapshotFreshnessPerAntigravityAccount(t *testing.T) {
	origPos := positionFile
	origPlans := plans
	t.Cleanup(func() {
		positionFile = origPos
		plans = origPlans
	})

	positionFile = filepath.Join(t.TempDir(), "position.txt")
	plans = map[string]pacePlan{}

	now := time.Date(2026, 12, 18, 21, 0, 0, 0, time.UTC)
	reset := now.Add(48 * time.Hour)
	data := quotas{
		"Antigravity/Gemini/Weekly":     {Left: 25, Reset: reset, Length: week},
		"Antigravity/sam/Gemini/Weekly": {Left: 56, Reset: reset.Add(week), Length: week},
	}

	applyUsage(data, refreshResult{
		Data: quotas{
			"Antigravity/Gemini/Weekly":     {Left: 19.5, Reset: reset, Length: week},
			"Antigravity/sam/Gemini/Weekly": {Left: 80, Reset: reset.Add(week), Length: week, CheckedAt: now.Add(-2 * time.Hour)},
		},
		Success: [len(providers)]bool{false, false, true},
	}, now)

	if got := data["Antigravity/Gemini/Weekly"]; got.Left != 19.5 {
		t.Fatalf("expected live primary account to update, got %+v", got)
	}
	if got := data["Antigravity/sam/Gemini/Weekly"]; got.Left != 56 || !got.CheckedAt.IsZero() {
		t.Fatalf("expected older secondary snapshot not to overwrite live secondary reading, got %+v", got)
	}
}
