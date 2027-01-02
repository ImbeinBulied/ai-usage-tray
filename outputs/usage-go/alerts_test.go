package main

import (
	"testing"
	"time"
)

func TestQuotaAlertsHonorThresholdAndDeduplicateByReset(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	reset := now.Add(24 * time.Hour)
	settings := alertPreferences{Enabled: true, LowQuotaPercent: 20}
	sent := map[string]time.Time{}
	current := quotas{
		"Codex/Weekly": {Left: 19, Reset: reset, Length: week},
	}

	alerts := quotaAlerts(settings, current, now, sent)
	if len(alerts) != 1 {
		t.Fatalf("expected one low quota alert, got %+v", alerts)
	}
	if alerts[0].Title != "Codex Weekly" {
		t.Fatalf("unexpected alert title %q", alerts[0].Title)
	}
	if again := quotaAlerts(settings, current, now.Add(time.Minute), sent); len(again) != 0 {
		t.Fatalf("expected duplicate low quota alert to be suppressed, got %+v", again)
	}

	current["Codex/Weekly"] = quota{Left: 15, Reset: reset.Add(week), Length: week}
	if next := quotaAlerts(settings, current, now, sent); len(next) != 1 {
		t.Fatalf("expected a new alert after reset, got %+v", next)
	}
}

func TestQuotaAlertsCanWarnAboutPaceWithoutLowQuota(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	settings := alertPreferences{Enabled: true, LowQuotaPercent: 20, Pace: true}
	current := quotas{
		"OpenCode Go/Weekly": {
			Left:   50,
			Reset:  now.Add(9 * allocationDay),
			Length: 14 * allocationDay,
		},
	}

	alerts := quotaAlerts(settings, current, now, map[string]time.Time{})
	if len(alerts) != 1 {
		t.Fatalf("expected an over-pace alert, got %+v", alerts)
	}
}

func TestPaceAlertRespectsCarriedSurplus(t *testing.T) {
	now := time.Date(2026, 12, 13, 6, 30, 0, 0, time.UTC)
	reset := now.Add(24 * time.Hour)
	settings := alertPreferences{Enabled: true, LowQuotaPercent: 20, Pace: true}

	// Nearly a week of unused quota is carried in; spending a little today is
	// still well within the carried surplus, so no over-pace alert is due.
	plan := pacePlan{Reset: reset, Length: 7 * allocationDay, Day: 6, OpeningLeft: 94, PerDay: 100.0 / 7, LastLeft: 93, LastSeen: now}
	current := quotas{"OpenCode Go/Weekly": {Left: 93, Reset: reset, Length: 7 * allocationDay, Plan: &plan}}
	if got := quotaAlerts(settings, current, now, map[string]time.Time{}); len(got) != 0 {
		t.Fatalf("carried surplus must not raise an over-pace alert, got %+v", got)
	}

	// On an early day with a small carry, spending past both parts does alert.
	earlyReset := now.Add(5 * allocationDay)
	early := pacePlan{Reset: earlyReset, Length: 7 * allocationDay, Day: 2, OpeningLeft: 93, PerDay: 100.0 / 7, LastLeft: 93, LastSeen: now}
	current = quotas{"OpenCode Go/Weekly": {Left: 50, Reset: earlyReset, Length: 7 * allocationDay, Plan: &early}}
	if got := quotaAlerts(settings, current, now, map[string]time.Time{}); len(got) != 1 {
		t.Fatalf("expected an over-pace alert past the carried surplus, got %+v", got)
	}
}

func TestDisabledAlertsProduceNothing(t *testing.T) {
	now := time.Now()
	settings := alertPreferences{Enabled: false, LowQuotaPercent: 30, Pace: true, ProviderErrors: true}
	current := quotas{"Codex/5h": {Left: 1, Reset: now.Add(time.Hour), Length: 5 * time.Hour}}
	if got := quotaAlerts(settings, current, now, map[string]time.Time{}); len(got) != 0 {
		t.Fatalf("expected disabled alerts, got %+v", got)
	}
}

func TestProviderAlertsRequireSustainedFailuresAndDeduplicate(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	settings := alertPreferences{Enabled: true, ProviderErrors: true}
	result := refreshResult{}
	result.Errors[0] = "Codex limits unavailable: failed to fetch codex rate limits"
	var health [len(providers)]providerHealth
	health[0].LastSuccess = now.Add(-time.Hour)
	sent := map[string]time.Time{}

	// Isolated transient failures must not alert.
	for failures := 1; failures < providerAlertMinConsecutiveFailures; failures++ {
		health[0].ConsecutiveFailures = failures
		if alerts := providerAlerts(settings, result, health, now, sent); len(alerts) != 0 {
			t.Fatalf("expected no alert after %d consecutive failure(s), got %+v", failures, alerts)
		}
	}

	health[0].ConsecutiveFailures = providerAlertMinConsecutiveFailures
	first := providerAlerts(settings, result, health, now, sent)
	if len(first) != 1 {
		t.Fatalf("expected one provider alert at %d consecutive failures, got %+v", providerAlertMinConsecutiveFailures, first)
	}
	if first[0].Body == result.Errors[0] || first[0].Body == "" {
		t.Fatalf("expected alert body to add context to the error, got %q", first[0].Body)
	}
	if second := providerAlerts(settings, result, health, now.Add(time.Minute), sent); len(second) != 0 {
		t.Fatalf("expected retry alert to be suppressed, got %+v", second)
	}

	// A lone failure after a recovery must not re-arm an alert, even after
	// the cooldown: the failure counter resets on success.
	health[0].LastSuccess = now.Add(time.Minute)
	health[0].ConsecutiveFailures = 1
	if flapping := providerAlerts(settings, result, health, now.Add(16*time.Minute), sent); len(flapping) != 0 {
		t.Fatalf("expected isolated post-recovery failure to not alert, got %+v", flapping)
	}

	// A new sustained outage after recovery alerts again.
	health[0].ConsecutiveFailures = providerAlertMinConsecutiveFailures
	if next := providerAlerts(settings, result, health, now.Add(17*time.Minute), sent); len(next) != 1 {
		t.Fatalf("expected a new alert for a new sustained outage, got %+v", next)
	}
}

func TestProviderSourceDetectsT3Snapshot(t *testing.T) {
	checked := time.Date(2026, 12, 10, 11, 55, 0, 0, time.UTC)
	source := quotas{
		"OpenCode Go/Monthly": {Left: 40, CheckedAt: checked},
	}
	if got := providerSource(source, "OpenCode Go"); got != "T3 snapshot" {
		t.Fatalf("expected T3 snapshot source, got %q", got)
	}
	if got := providerSource(quotas{}, "Codex"); got != "Live" {
		t.Fatalf("expected live source, got %q", got)
	}
}

func TestProviderAlertsFireDuringRepeatedT3FallbackOutage(t *testing.T) {
	old := providerStatus
	t.Cleanup(func() { providerStatus = old })
	providerStatus = [len(providers)]providerHealth{}

	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	settings := alertPreferences{Enabled: true, ProviderErrors: true}
	sent := map[string]time.Time{}
	selected := refreshSelection{false, true, false}
	result := refreshResult{
		Data: quotas{
			"OpenCode Go/Monthly": {Left: 40, Reset: now.Add(48 * time.Hour), CheckedAt: now.Add(-5 * time.Minute)},
		},
	}
	result.Errors[1] = "HTTP 503"

	for attempt := 0; attempt < providerAlertMinConsecutiveFailures-1; attempt++ {
		recordProviderResult(selected, result, now.Add(time.Duration(attempt)*time.Minute))
		if alerts := providerAlerts(settings, result, providerStatus, now.Add(time.Duration(attempt)*time.Minute), sent); len(alerts) != 0 {
			t.Fatalf("attempt %d: expected no alert yet, got %+v", attempt+1, alerts)
		}
	}
	recordProviderResult(selected, result, now.Add(2*time.Minute))
	alerts := providerAlerts(settings, result, providerStatus, now.Add(2*time.Minute), sent)
	if len(alerts) != 1 || alerts[0].Title != "OpenCode Go unavailable" {
		t.Fatalf("expected provider outage alert despite T3 fallback, got %+v", alerts)
	}
}
