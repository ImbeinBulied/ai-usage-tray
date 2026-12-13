package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type alertPreferences struct {
	Enabled         bool    `json:"enabled"`
	LowQuotaPercent float64 `json:"lowQuotaPercent"`
	Pace            bool    `json:"pace"`
	ProviderErrors  bool    `json:"providerErrors"`
}

type alertStore struct {
	Preferences alertPreferences     `json:"preferences"`
	Sent        map[string]time.Time `json:"sent"`
}

type usageAlert struct {
	Key   string
	Title string
	Body  string
}

func defaultAlertPreferences() alertPreferences {
	return alertPreferences{
		Enabled:         true,
		LowQuotaPercent: 20,
		Pace:            true,
		ProviderErrors:  true,
	}
}

var (
	alertConfig = defaultAlertPreferences()
	sentAlerts  = map[string]time.Time{}
)

func alertsFile() string {
	if positionFile == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(positionFile), "alert-settings.json")
}

func loadAlertSettings() {
	path := alertsFile()
	if path == "" {
		return
	}
	var stored alertStore
	if readJSON(path, &stored) != nil {
		return
	}
	if stored.Preferences.LowQuotaPercent == 0 {
		stored.Preferences = defaultAlertPreferences()
	}
	stored.Preferences.LowQuotaPercent = min(50, max(1, stored.Preferences.LowQuotaPercent))
	alertConfig = stored.Preferences
	if stored.Sent != nil {
		sentAlerts = stored.Sent
	}
	pruneSentAlerts(time.Now())
}

func saveAlertSettings() {
	path := alertsFile()
	if path == "" {
		return
	}
	if os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return
	}
	body, err := json.Marshal(alertStore{Preferences: alertConfig, Sent: sentAlerts})
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "alerts-*.tmp")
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

func pruneSentAlerts(now time.Time) {
	cutoff := now.Add(-45 * 24 * time.Hour)
	for key, sentAt := range sentAlerts {
		if sentAt.Before(cutoff) {
			delete(sentAlerts, key)
		}
	}
}

func unseenAlert(alert usageAlert, sent map[string]time.Time, now time.Time) bool {
	if _, exists := sent[alert.Key]; exists {
		return false
	}
	sent[alert.Key] = now
	return true
}

func quotaAlerts(settings alertPreferences, current quotas, now time.Time, sent map[string]time.Time) []usageAlert {
	if !settings.Enabled {
		return nil
	}
	keys := make([]string, 0, len(current))
	for key := range current {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	var alerts []usageAlert
	for _, key := range keys {
		q := current[key]
		if !q.Reset.IsZero() && !q.Reset.After(now) {
			continue
		}
		low := q.Left <= settings.LowQuotaPercent
		overPace := 0.0
		if settings.Pace {
			if budget, ok := q.allowance(now); ok {
				// Spending past today's allowance only counts after any carried
				// surplus has been used up.
				overPace = max(0, budget.afterToday-budget.carry-q.Left)
			}
		}
		if !low && overPace < 0.5 {
			continue
		}

		eventKey := fmt.Sprintf("pace:%s:%s", key, now.Format("2006-01-02"))
		if low {
			eventKey = fmt.Sprintf("low:%s:%.0f:%d", key, settings.LowQuotaPercent, q.Reset.Unix())
		}
		alert := usageAlert{
			Key:   eventKey,
			Title: humanQuotaName(key),
			Body:  fmt.Sprintf("%.0f%% left", q.Left),
		}
		if overPace >= 0.5 {
			alert.Body += fmt.Sprintf(" · %.1f%% over pace", overPace)
		}
		if !q.Reset.IsZero() {
			alert.Body += " · resets " + q.Reset.Local().Format("Jan 2 15:04")
		}
		if !q.CheckedAt.IsZero() {
			alert.Body += " · T3 check " + q.CheckedAt.Local().Format("Jan 2 15:04")
		}
		if unseenAlert(alert, sent, now) {
			alerts = append(alerts, alert)
		}
	}
	return alerts
}

// providerAlertMinConsecutiveFailures: a single failed poll is usually a
// transient upstream hiccup (the poll itself already retries once), so only
// alert once a provider has failed this many checks in a row. The
// LastSuccess-based key below still dedupes repeat alerts within one outage.
const providerAlertMinConsecutiveFailures = 3

func providerAlerts(settings alertPreferences, result refreshResult, health [len(providers)]providerHealth, now time.Time, sent map[string]time.Time) []usageAlert {
	if !settings.Enabled || !settings.ProviderErrors {
		return nil
	}
	var alerts []usageAlert
	for i, provider := range providers {
		if result.Errors[i] == "" {
			continue
		}
		if health[i].ConsecutiveFailures < providerAlertMinConsecutiveFailures {
			continue
		}
		prefix := "provider:" + provider.name + ":"
		recent := false
		for key, at := range sent {
			if strings.HasPrefix(key, prefix) && now.Sub(at) < 15*time.Minute {
				recent = true
				break
			}
		}
		if recent {
			continue
		}
		failureKey := fmt.Sprintf("provider:%s:%d", provider.name, health[i].LastSuccess.UnixNano())
		alert := usageAlert{
			Key:   failureKey,
			Title: provider.name + " unavailable",
			Body:  fmt.Sprintf("%s · %d consecutive checks failed", result.Errors[i], health[i].ConsecutiveFailures),
		}
		if unseenAlert(alert, sent, now) {
			alerts = append(alerts, alert)
		}
	}
	return alerts
}

func evaluateAlerts(result refreshResult, now time.Time) []usageAlert {
	pruneSentAlerts(now)
	alerts := quotaAlerts(alertConfig, data, now, sentAlerts)
	alerts = append(alerts, providerAlerts(alertConfig, result, providerStatus, now, sentAlerts)...)
	if len(alerts) > 0 {
		saveAlertSettings()
	}
	return alerts
}

func publishAlerts(alerts []usageAlert) {
	if len(alerts) == 0 {
		return
	}
	lines := make([]string, 0, min(len(alerts), 3))
	for i, alert := range alerts {
		if i == 3 {
			break
		}
		lines = append(lines, alert.Title+": "+alert.Body)
	}
	if extra := len(alerts) - len(lines); extra > 0 {
		suffix := ""
		if extra != 1 {
			suffix = "s"
		}
		lines = append(lines, fmt.Sprintf("+%d more alert%s", extra, suffix))
	}
	showSystemAlert("AI Usage Tray", strings.Join(lines, "\n"))
}

func humanQuotaName(key string) string {
	name, period, ok := strings.Cut(key, "/")
	if !ok {
		return key
	}
	return name + " " + strings.ReplaceAll(period, "/", " · ")
}
