package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type providerHealth struct {
	LastAttempt         time.Time `json:"lastAttempt"`
	LastSuccess         time.Time `json:"lastSuccess"`
	LastError           string    `json:"lastError"`
	ConsecutiveFailures int       `json:"consecutiveFailures"`
	Source              string    `json:"source"`
	NextAttempt         time.Time `json:"nextAttempt"`
	Checking            bool      `json:"-"`
}

type healthStore struct {
	Providers [len(providers)]providerHealth `json:"providers"`
}

var providerStatus [len(providers)]providerHealth

func providerHealthFile() string {
	if positionFile == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(positionFile), "provider-health.json")
}

func loadProviderHealth() {
	path := providerHealthFile()
	if path == "" {
		return
	}
	var stored healthStore
	if readJSON(path, &stored) == nil {
		providerStatus = stored.Providers
	}
}

func saveProviderHealth() {
	path := providerHealthFile()
	if path == "" {
		return
	}
	if os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return
	}
	body, err := json.Marshal(healthStore{Providers: providerStatus})
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "health-*.tmp")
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

func markProviderChecks(selected refreshSelection, now time.Time) {
	for i := range providers {
		if selected[i] {
			providerStatus[i].Checking = true
			providerStatus[i].LastAttempt = now
		}
	}
}

func providerSource(source quotas, name string) string {
	prefix := name + "/"
	hasLive, hasSnapshot := false, false
	for key, q := range source {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		if q.CheckedAt.IsZero() {
			hasLive = true
		} else {
			hasSnapshot = true
		}
	}
	switch {
	case hasLive && hasSnapshot:
		return "Live + T3"
	case hasSnapshot:
		return "T3 snapshot"
	default:
		return "Live"
	}
}

func hasProviderData(source quotas, name string) bool {
	prefix := name + "/"
	for key := range source {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

// recordProviderResult updates in-memory health state; callers persist once
// via saveProviderHealth after setProviderNextAttempt.
func recordProviderResult(selected refreshSelection, result refreshResult, now time.Time) {
	for i, provider := range providers {
		if !selected[i] {
			continue
		}
		health := &providerStatus[i]
		health.Checking = false
		health.LastAttempt = now
		if result.Success[i] && result.Errors[i] == "" {
			health.LastSuccess = now
			health.LastError = ""
			health.ConsecutiveFailures = 0
			health.Source = providerSource(result.Data, provider.name)
		} else {
			health.LastError = result.Errors[i]
			health.ConsecutiveFailures++
			if hasProviderData(result.Data, provider.name) {
				health.Source = providerSource(result.Data, provider.name)
			} else {
				health.Source = "Cached"
			}
		}
	}
}

// setProviderNextAttempt updates in-memory state only; the caller saves
// once (recordProviderResult then setProviderNextAttempt back-to-back used
// to write the health file twice per refresh).
func setProviderNextAttempt(selected refreshSelection, next [len(providers)]time.Time) {
	for i := range providers {
		if selected[i] {
			providerStatus[i].NextAttempt = next[i]
		}
	}
}

func providerHealthSummary(now time.Time) string {
	var unavailable []string
	for i, provider := range providers {
		health := providerStatus[i]
		if health.Checking {
			continue
		}
		if health.LastError != "" {
			unavailable = append(unavailable, provider.name)
			continue
		}
		if health.LastSuccess.IsZero() && health.LastAttempt.IsZero() {
			unavailable = append(unavailable, provider.name)
		}
	}
	if len(unavailable) == 0 {
		return "All providers healthy · checked " + now.Format("15:04")
	}
	return "Unavailable or stale: " + strings.Join(unavailable, ", ")
}

func compactProviderHealthSummary() string {
	issues := 0
	for _, health := range providerStatus {
		if health.LastError != "" || (health.LastSuccess.IsZero() && health.LastAttempt.IsZero()) {
			issues++
		}
	}
	switch issues {
	case 0:
		return "All healthy"
	case 1:
		return "1 issue"
	default:
		return fmt.Sprintf("%d issues", issues)
	}
}
