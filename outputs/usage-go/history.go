package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	historySampleInterval = 5 * time.Minute
	historyRetention      = 14 * 24 * time.Hour
	historyWindow         = 6 * time.Hour
	maxHistorySamples     = 4032
)

type usagePoint struct {
	At   time.Time `json:"at"`
	Left float64   `json:"left"`
}

type usageSeries struct {
	Reset   time.Time     `json:"reset"`
	Length  time.Duration `json:"length"`
	Samples []usagePoint  `json:"samples"`
}

type usageHistoryStore struct {
	Quotas map[string]usageSeries `json:"quotas"`
}

type usageForecast struct {
	RatePerHour float64
	HoursLeft   float64
	DepletesAt  time.Time
	BeforeReset bool
	Window      time.Duration
}

var usageHistory = map[string]usageSeries{}

func usageHistoryFile() string {
	if positionFile == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(positionFile), "usage-history.json")
}

func loadUsageHistory() {
	path := usageHistoryFile()
	if path == "" {
		return
	}
	var stored usageHistoryStore
	if readJSON(path, &stored) == nil && stored.Quotas != nil {
		usageHistory = stored.Quotas
	}
	pruneUsageHistory(time.Now())
}

func saveUsageHistory() {
	path := usageHistoryFile()
	if path == "" {
		return
	}
	if os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return
	}
	body, err := json.Marshal(usageHistoryStore{Quotas: usageHistory})
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "history-*.tmp")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(body)
	closeErr := tmp.Close()
	if writeErr == nil && closeErr == nil {
		_ = os.Rename(tmp.Name(), path)
	}
}

func pruneUsageHistory(now time.Time) {
	cutoff := now.Add(-historyRetention)
	for key, series := range usageHistory {
		samples := series.Samples[:0]
		for _, sample := range series.Samples {
			if sample.At.After(cutoff) {
				samples = append(samples, sample)
			}
		}
		if len(samples) > maxHistorySamples {
			samples = samples[len(samples)-maxHistorySamples:]
		}
		series.Samples = samples
		if len(samples) == 0 {
			delete(usageHistory, key)
			continue
		}
		usageHistory[key] = series
	}
}

func recordUsageHistory(selected refreshSelection, current quotas, now time.Time) {
	changed := false
	for i, provider := range providers {
		if !selected[i] {
			continue
		}
		prefix := provider.name + "/"
		for key, quota := range current {
			if !strings.HasPrefix(key, prefix) {
				continue
			}
			if !quota.Reset.IsZero() && !quota.Reset.After(now) {
				continue
			}
			sampleAt := now
			if !quota.CheckedAt.IsZero() {
				sampleAt = quota.CheckedAt
			}
			series := usageHistory[key]
			if !series.Reset.Equal(quota.Reset) || series.Length != quota.Length {
				series = usageSeries{Reset: quota.Reset, Length: quota.Length}
			}
			if len(series.Samples) > 0 {
				last := series.Samples[len(series.Samples)-1]
				if sampleAt.Before(last.At) {
					continue
				}
				if sampleAt.Equal(last.At) && math.Abs(quota.Left-last.Left) < 0.01 {
					continue
				}
				if sampleAt.Sub(last.At) < historySampleInterval && math.Abs(quota.Left-last.Left) < 1 {
					continue
				}
			}
			series.Samples = append(series.Samples, usagePoint{At: sampleAt, Left: limit(quota.Left)})
			usageHistory[key] = series
			changed = true
		}
	}
	if !changed {
		return
	}
	pruneUsageHistory(now)
	saveUsageHistory()
}

func forecastUsage(key string, quota quota, now time.Time) (usageForecast, bool) {
	series, ok := usageHistory[key]
	if !ok || !series.Reset.Equal(quota.Reset) || len(series.Samples) < 2 {
		return usageForecast{}, false
	}
	asOf := now
	if !quota.CheckedAt.IsZero() {
		asOf = quota.CheckedAt
	}
	start := -1
	for i, sample := range series.Samples {
		if !sample.At.Before(asOf.Add(-historyWindow)) {
			start = i
			break
		}
	}
	if start < 0 || start >= len(series.Samples)-1 {
		return usageForecast{}, false
	}
	first := series.Samples[start]
	elapsed := asOf.Sub(first.At)
	consumed := first.Left - quota.Left
	if elapsed < historySampleInterval || consumed <= 0.01 {
		return usageForecast{}, false
	}
	rate := consumed / elapsed.Hours()
	if rate <= 0 {
		return usageForecast{}, false
	}
	hoursLeft := quota.Left / rate
	depletesAt := asOf.Add(time.Duration(hoursLeft * float64(time.Hour)))
	return usageForecast{
		RatePerHour: rate,
		HoursLeft:   hoursLeft,
		DepletesAt:  depletesAt,
		BeforeReset: !quota.Reset.IsZero() && depletesAt.Before(quota.Reset),
		Window:      elapsed,
	}, true
}

func formatProjection(forecast usageForecast, quota quota) string {
	rate := fmtRate(forecast.RatePerHour) + "/h"
	if forecast.BeforeReset {
		return rate + " · projected empty " + shortDuration(forecast.HoursLeft)
	}
	if quota.Reset.IsZero() {
		return rate + " · projected empty " + forecast.DepletesAt.Local().Format("Jan 2 15:04")
	}
	return rate + " · lasts through reset"
}

func compactProjection(forecast usageForecast, now time.Time) string {
	if !forecast.BeforeReset {
		return "Lasts to reset"
	}
	local := forecast.DepletesAt.Local()
	current := now.Local()
	if local.Year() == current.Year() && local.YearDay() == current.YearDay() {
		return "Empty " + local.Format("15:04")
	}
	return "Empty " + local.Format("Jan 2")
}

func fmtRate(rate float64) string {
	if rate < 0.1 {
		return "<0.1%"
	}
	if rate < 10 {
		return fmt.Sprintf("%.1f%%", rate)
	}
	return fmt.Sprintf("%.0f%%", rate)
}

func shortDuration(hours float64) string {
	minutes := max(1, int(math.Round(hours*60)))
	if minutes < 60 {
		return fmt.Sprintf("in %dm", minutes)
	}
	if minutes < 24*60 {
		return fmt.Sprintf("in %dh %dm", minutes/60, minutes%60)
	}
	return fmt.Sprintf("in %dd %dh", minutes/(24*60), minutes%(24*60)/60)
}
