package main

import (
	"testing"
	"time"
)

func TestDeepSeekPillTransitions(t *testing.T) {
	for _, tc := range []struct {
		hour     int
		upcoming string
		duration string
	}{
		{1, "Peak", "3h 0m"},
		{4, "Off-peak", "2h 0m"},
		{6, "Peak", "4h 0m"},
		{10, "Off-peak", "15h 0m"},
	} {
		boundary := time.Date(2026, 12, 3, tc.hour, 0, 0, 0, time.UTC)
		start := boundary.Add(-10 * time.Minute)
		alert := upcomingDeepSeekTransition(start)
		if alert == nil || alert.Boundary != boundary.Unix() || alert.Upcoming != tc.upcoming || alert.Duration != tc.duration {
			t.Errorf("unexpected warning for %v: %+v", boundary, alert)
		}
		if upcomingDeepSeekTransition(start.Add(-time.Second)) != nil || upcomingDeepSeekTransition(boundary) != nil {
			t.Errorf("warning outside its ten-minute window for %v", boundary)
		}
	}
}

func TestHealthPanelReportsProviderState(t *testing.T) {
	originalHealth := providerStatus
	originalView := dashboardHealth
	t.Cleanup(func() {
		providerStatus = originalHealth
		dashboardHealth = originalView
	})

	now := time.Date(2026, 12, 10, 14, 30, 0, 0, time.UTC)
	dashboardHealth = true
	providerStatus[0] = providerHealth{LastAttempt: now, LastSuccess: now, Source: "Live"}
	providerStatus[1] = providerHealth{LastAttempt: now, LastError: "OpenCode Go limits unavailable", Source: "Cached"}
	providerStatus[2] = providerHealth{}

	var commands []drawCommand
	paintDashboard(painter{&commands}, now, false)
	text := map[string]bool{}
	for _, command := range commands {
		if command.Kind == "text" {
			text[command.Text] = true
		}
	}
	for _, want := range []string{
		"Provider health",
		"Codex",
		"OpenCode Go",
		"Antigravity",
		"Live",
		"Unavailable",
		"OpenCode Go limits unavailable",
	} {
		if !text[want] {
			t.Errorf("health panel did not render %q", want)
		}
	}
}
