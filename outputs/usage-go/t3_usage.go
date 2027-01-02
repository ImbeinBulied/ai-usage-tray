package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// t3Now is the clock used to reject expired T3 fallback windows; tests can
// override it to evaluate historical snapshots deterministically.
var t3Now = time.Now

func markT3FallbackError(q quotas, liveErr error) quotas {
	if liveErr == nil || len(q) == 0 {
		return q
	}
	msg := liveErr.Error()
	out := make(quotas, len(q))
	for key, item := range q {
		item.fallbackErr = msg
		out[key] = item
	}
	return out
}

func t3FallbackError(q quotas) string {
	for _, item := range q {
		if item.fallbackErr != "" {
			return item.fallbackErr
		}
	}
	return ""
}

func filterExpiredT3Quotas(q quotas, now time.Time) quotas {
	out := make(quotas, len(q))
	for key, item := range q {
		if !item.CheckedAt.IsZero() && !item.Reset.IsZero() && !item.Reset.After(now) {
			continue
		}
		out[key] = item
	}
	return out
}

// Keep the live error if no authenticated T3 snapshot can be read.
func t3Fallback(result quotas, liveErr error, readCache func(string) (quotas, error)) (quotas, error) {
	if liveErr == nil {
		return result, nil
	}
	if home, err := os.UserHomeDir(); err == nil {
		if cached, err := readCache(home); err == nil && len(cached) > 0 {
			return markT3FallbackError(cached, liveErr), nil
		}
	}
	return nil, liveErr
}

type t3UsageWindow struct {
	ID                 string
	Label              string
	UsedPercent        *float64
	ResetsAt           time.Time
	WindowDurationMins int
}

type t3UsageSnapshot struct {
	CheckedAt time.Time
	Windows   []t3UsageWindow
}

func readT3Usage(home, provider string) (t3UsageSnapshot, error) {
	var cache struct {
		Auth        struct{ Status string }
		UsageLimits t3UsageSnapshot
	}
	if err := readJSON(filepath.Join(home, ".t3", "caches", provider+".json"), &cache); err != nil {
		return t3UsageSnapshot{}, err
	}
	if cache.Auth.Status != "authenticated" {
		return t3UsageSnapshot{}, errors.New("T3 provider is signed out")
	}
	if cache.UsageLimits.CheckedAt.IsZero() {
		return t3UsageSnapshot{}, errors.New("T3 usage timestamp unavailable")
	}
	return cache.UsageLimits, nil
}

func antigravityT3Cache(home string) (quotas, error) {
	return antigravityT3CacheFor(home, "antigravity")
}

func antigravityT3CacheFor(home, provider string) (quotas, error) {
	if provider == "" {
		return nil, errors.New("Antigravity limits unavailable")
	}
	snapshot, err := readT3Usage(home, provider)
	if err != nil {
		return nil, err
	}
	now := t3Now()
	out := quotas{}
	for _, window := range snapshot.Windows {
		if window.UsedPercent == nil {
			continue
		}
		if !window.ResetsAt.IsZero() && !window.ResetsAt.After(now) {
			continue
		}
		name, period, _ := strings.Cut(window.Label, " · ")
		switch name {
		case "Claude and GPT models":
			name = "Claude & GPT"
		case "Gemini Models":
			name = "Gemini"
		case "":
			continue
		}
		switch window.WindowDurationMins {
		case 300:
			period = "5h"
		case 10080:
			period = "Weekly"
		}
		if period == "" {
			period = "Quota"
		}
		out["Antigravity/"+name+"/"+period] = quota{
			Left:      limit(100 - *window.UsedPercent),
			Reset:     window.ResetsAt,
			Length:    time.Duration(window.WindowDurationMins) * time.Minute,
			CheckedAt: snapshot.CheckedAt,
		}
	}
	if len(out) == 0 {
		return nil, errors.New("Antigravity limits unavailable")
	}
	return out, nil
}

func openCodeT3Cache(home string) (quotas, error) {
	snapshot, err := readT3Usage(home, "opencode")
	if err != nil {
		return nil, err
	}
	out := quotas{}
	for _, window := range snapshot.Windows {
		if window.UsedPercent == nil {
			continue
		}
		kind, ok := strings.CutPrefix(window.ID, "go_")
		if !ok {
			continue
		}
		key, duration := openCodeWindow(kind, window.ResetsAt)
		if key == "" {
			continue
		}
		out[key] = quota{
			Left:      limit(100 - *window.UsedPercent),
			Reset:     window.ResetsAt,
			Length:    duration,
			CheckedAt: snapshot.CheckedAt,
		}
	}
	if len(out) == 0 {
		return nil, errors.New("OpenCode Go limits unavailable")
	}
	return out, nil
}

func openCodeT3CacheAt(home string, now time.Time) (quotas, error) {
	q, err := openCodeT3Cache(home)
	if err != nil {
		return nil, err
	}
	q = filterExpiredT3Quotas(q, now)
	if len(q) == 0 {
		return nil, errors.New("OpenCode Go limits unavailable")
	}
	return q, nil
}
