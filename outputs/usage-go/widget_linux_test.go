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

func TestCarriedPaceAndAllowanceRenderInDashboardAndHover(t *testing.T) {
	origData, origColumns, origPlans := data, columns, plans
	t.Cleanup(func() {
		data, columns, plans = origData, origColumns, origPlans
	})

	reset := time.Date(2026, 12, 20, 4, 21, 29, 0, time.UTC)
	boundary := time.Date(2026, 12, 14, 4, 21, 29, 0, time.UTC)
	now := boundary.Add(40 * time.Minute)
	plan := pacePlan{Reset: reset, Length: 7 * allocationDay, Day: 1, OpeningLeft: 93, PerDay: 100.0 / 7, LastLeft: 93, LastSeen: boundary}
	data = quotas{"Antigravity/Gemini/Weekly": {Left: 93, Reset: reset, Length: 7 * allocationDay, Plan: &plan}}
	plans = map[string]pacePlan{}
	columns = []column{{"Gemini", "Weekly", "Antigravity/Gemini/Weekly"}}

	for _, paint := range []func(painter, time.Time){
		func(d painter, at time.Time) { paintDashboard(d, at, false) },
		paintHover,
	} {
		var commands []drawCommand
		paint(painter{&commands}, now)
		text := map[string]bool{}
		for _, command := range commands {
			if command.Kind == "text" {
				text[command.Text] = true
			}
		}
		if !text["7.3% under"] {
			t.Errorf("carried surplus was not rendered as under pace (text: %v)", text)
		}
		if !text["14.3%"] && !text["14.3% today"] {
			t.Errorf("full daily allowance was not rendered (text: %v)", text)
		}
	}
}

func TestTokensPanelRendersProviderAndModelTotals(t *testing.T) {
	originalTokens := monthlyTokens
	originalView := dashboardTokens
	t.Cleanup(func() {
		monthlyTokens = originalTokens
		dashboardTokens = originalView
	})

	now := time.Date(2026, 12, 10, 14, 30, 0, 0, time.UTC)
	dashboardTokens = true
	monthlyTokens = monthlyTokenUsage{
		Available: true,
		Month:     time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		ReadAt:    time.Time{},
		Providers: []tokenProviderUsage{
			{Provider: "codex", Tokens: 1_650_000_000, Models: []tokenModelUsage{{Model: "gpt-6.2-sol", Tokens: 1_650_000_000}}},
			{Provider: "opencode"},
			{Provider: "antigravity", Tokens: 376_000_000, Models: []tokenModelUsage{{Model: "gemini-4-neon", Tokens: 376_000_000}}},
		},
	}

	var commands []drawCommand
	paintDashboard(painter{&commands}, now, true)
	text := map[string]bool{}
	for _, command := range commands {
		if command.Kind == "text" {
			text[command.Text] = true
		}
	}
	for _, want := range []string{
		"Monthly tokens",
		"Dec 2026 · local T3 usage cache",
		"Codex",
		"gpt-6.2-sol",
		"1.65B",
		"OpenCode",
		"Antigravity",
		"gemini-4-neon",
		"376.00M",
		"2 models",
		"Usage",
		"Health",
		"Refresh",
	} {
		if !text[want] {
			t.Errorf("tokens panel did not render %q in %#v", want, text)
		}
	}
	if text["Hide"] {
		t.Fatal("tokens panel still renders a Hide button")
	}
}
