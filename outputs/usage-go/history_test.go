package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRecordUsageHistorySamplesChangesAndStartsNewReset(t *testing.T) {
	originalHistory := usageHistory
	originalPosition := positionFile
	t.Cleanup(func() {
		usageHistory = originalHistory
		positionFile = originalPosition
	})

	usageHistory = map[string]usageSeries{}
	positionFile = filepath.Join(t.TempDir(), "position.txt")
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	reset := now.Add(48 * time.Hour)
	current := quotas{
		"Codex/Weekly": {Left: 80, Reset: reset, Length: week},
	}

	recordUsageHistory(refreshSelection{true, false, false}, current, now)
	current["Codex/Weekly"] = quota{Left: 79.9, Reset: reset, Length: week}
	recordUsageHistory(refreshSelection{true, false, false}, current, now.Add(time.Minute))
	if got := len(usageHistory["Codex/Weekly"].Samples); got != 1 {
		t.Fatalf("expected the tiny one-minute change to be skipped, got %d samples", got)
	}

	current["Codex/Weekly"] = quota{Left: 78, Reset: reset, Length: week}
	recordUsageHistory(refreshSelection{true, false, false}, current, now.Add(6*time.Minute))
	if got := len(usageHistory["Codex/Weekly"].Samples); got != 2 {
		t.Fatalf("expected a second sample, got %d", got)
	}

	newReset := reset.Add(week)
	current["Codex/Weekly"] = quota{Left: 100, Reset: newReset, Length: week}
	recordUsageHistory(refreshSelection{true, false, false}, current, now.Add(7*time.Minute))
	series := usageHistory["Codex/Weekly"]
	if !series.Reset.Equal(newReset) || len(series.Samples) != 1 || series.Samples[0].Left != 100 {
		t.Fatalf("expected history to restart with the new quota window, got %+v", series)
	}

	usageHistory = map[string]usageSeries{}
	loadUsageHistory()
	if loaded := usageHistory["Codex/Weekly"]; !loaded.Reset.Equal(newReset) || len(loaded.Samples) != 1 {
		t.Fatalf("expected history to survive a reload, got %+v", loaded)
	}
}

func TestForecastUsageProjectsDepletionBeforeReset(t *testing.T) {
	originalHistory := usageHistory
	t.Cleanup(func() { usageHistory = originalHistory })

	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	reset := now.Add(24 * time.Hour)
	usageHistory = map[string]usageSeries{
		"Codex/Weekly": {
			Reset:  reset,
			Length: week,
			Samples: []usagePoint{
				{At: now.Add(-2 * time.Hour), Left: 80},
				{At: now.Add(-10 * time.Minute), Left: 60},
			},
		},
	}
	quota := quota{Left: 50, Reset: reset, Length: week}

	forecast, ok := forecastUsage("Codex/Weekly", quota, now)
	if !ok {
		t.Fatal("expected a depletion forecast")
	}
	if !forecast.BeforeReset {
		t.Fatalf("expected depletion before reset, got %+v", forecast)
	}
	if got, want := forecast.RatePerHour, 15.0; got != want {
		t.Fatalf("rate: got %.2f%%, want %.2f%%", got, want)
	}
	if got, want := forecast.HoursLeft, 50.0/15.0; got != want {
		t.Fatalf("hours left: got %.2f, want %.2f", got, want)
	}
}

func TestForecastUsageRecognizesQuotaLastingThroughReset(t *testing.T) {
	originalHistory := usageHistory
	t.Cleanup(func() { usageHistory = originalHistory })

	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	reset := now.Add(2 * time.Hour)
	usageHistory = map[string]usageSeries{
		"OpenCode Go/Weekly": {
			Reset:  reset,
			Length: week,
			Samples: []usagePoint{
				{At: now.Add(-time.Hour), Left: 99},
				{At: now.Add(-5 * time.Minute), Left: 98.5},
			},
		},
	}
	quota := quota{Left: 98.5, Reset: reset, Length: week}

	forecast, ok := forecastUsage("OpenCode Go/Weekly", quota, now)
	if !ok {
		t.Fatal("expected a depletion forecast")
	}
	if forecast.BeforeReset {
		t.Fatalf("expected quota to last through reset, got %+v", forecast)
	}
	if got := formatProjection(forecast, quota); got != "0.5%/h · lasts through reset" {
		t.Fatalf("unexpected projection %q", got)
	}
}
