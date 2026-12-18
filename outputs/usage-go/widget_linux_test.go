package main

import (
	"fmt"
	"strings"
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

	// The meter marker sits at the on-pace floor (71.4: opening minus the
	// carried surplus and today's allowance), not at opening minus today's
	// allowance alone (78.7). The tick is the 2px-wide fill drawn taller
	// than the meter bar.
	for _, paint := range []struct {
		name       string
		paint      func(painter, time.Time)
		tickX      int
		tickHeight int
	}{
		{"dashboard", func(d painter, at time.Time) { paintDashboard(d, at, false) }, 86 + 59, 11},
		{"hover", paintHover, 12 + 79, 10},
	} {
		var commands []drawCommand
		paint.paint(painter{&commands}, now)
		text := map[string]bool{}
		tickFound := false
		for _, command := range commands {
			if command.Kind == "text" {
				text[command.Text] = true
			}
			if command.Kind == "fill" && command.W == 2 && command.H == paint.tickHeight && command.X == paint.tickX {
				tickFound = true
			}
		}
		if !text["7.29% under"] {
			t.Errorf("%s: carried surplus was not rendered as under pace (text: %v)", paint.name, text)
		}
		if !text["14.29%"] && !text["14.29% today"] {
			t.Errorf("%s: full daily allowance was not rendered (text: %v)", paint.name, text)
		}
		if !tickFound {
			t.Errorf("%s: pace marker tick at x=%d (height %d) was not rendered", paint.name, paint.tickX, paint.tickHeight)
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
			{Provider: "opencode", Tokens: 10_000_000, Models: []tokenModelUsage{{Model: "deepseek-v4.1-flash", Tokens: 10_000_000}}},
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
		"GPT-6.2 Sol",
		"1.65B",
		"OpenCode",
		"DeepSeek V4.1 Flash",
		"10.00M",
		"Antigravity",
		"Gemini 4 Neon",
		"376.00M",
		"3 models",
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

func TestTPSPanelRendersReadableModelsAndProviderSources(t *testing.T) {
	originalTPS, originalHealth, originalTokens, originalTokensView := liveTPS, dashboardHealth, dashboardTokens, dashboardTPS
	t.Cleanup(func() {
		liveTPS = originalTPS
		dashboardHealth, dashboardTokens, dashboardTPS = originalHealth, originalTokens, originalTokensView
	})

	now := time.Date(2026, 12, 17, 15, 5, 0, 0, time.UTC)
	dashboardHealth, dashboardTokens, dashboardTPS = false, false, true
	models := []modelSpeed{
		{Provider: "codex", Model: "opencode-go-responses/subq-savant-1.4-free", LastTPS: 91.9, MedianTPS: 88.0, Samples: 4, LastAt: now, Kind: "step"},
		{Provider: "opencode", Model: "opencode-go/deepseek-v4.1-flash", LastTPS: 103.5, MedianTPS: 103.5, MedianTTFT: 1.4, Samples: 20, LastAt: now.Add(-time.Second), Kind: "decode"},
		{Provider: "antigravity", Model: "gemini-4-neon-medium", LastTPS: 80.0, MedianTPS: 80.0, Samples: 3, LastAt: now.Add(-2 * time.Second), Kind: "turn"},
	}
	liveTPS = liveSpeedSummary{
		Available: true,
		UpdatedAt: now,
		Models:    models,
		Providers: []providerSpeed{
			{Provider: "codex", MedianTPS: 88, Models: 1},
			{Provider: "opencode", MedianTPS: 103.5, Models: 1},
			{Provider: "antigravity", MedianTPS: 80, Models: 1},
		},
		Fastest: &models[1],
	}

	var commands []drawCommand
	paintDashboard(painter{&commands}, now, false)
	text := map[string]bool{}
	for _, command := range commands {
		if command.Kind == "text" {
			text[command.Text] = true
		}
	}
	for _, want := range []string{
		"SubQ Savant 1.4 Free",
		"DeepSeek V4.1 Flash",
		"Gemini 4 Neon Medium",
		"Codex",
		"OpenCode Go",
		"Antigravity",
	} {
		if !text[want] {
			t.Errorf("model speed panel did not render %q in %#v", want, text)
		}
	}
	foundCadence := false
	for rendered := range text {
		if strings.HasPrefix(rendered, "Live tok/s · 1s auto") {
			foundCadence = true
			break
		}
	}
	if !foundCadence {
		t.Error("model speed panel did not show the 1s auto refresh cadence")
	}
	for _, raw := range []string{
		"opencode-go-responses/subq-savant-1.4-free",
		"opencode-go/deepseek-v4.1-flash",
		"gemini-4-neon-medium",
	} {
		if text[raw] {
			t.Errorf("model speed panel exposed raw model ID %q", raw)
		}
	}

	var hover []drawCommand
	paintHover(painter{&hover}, now)
	hoverText := map[string]bool{}
	for _, command := range hover {
		if command.Kind == "text" {
			hoverText[command.Text] = true
		}
	}
	if !hoverText["SubQ Savant 1.4 Free"] || !hoverText["Codex"] {
		t.Errorf("hover live-speed row did not show friendly model and provider: %#v", hoverText)
	}

	// The default Usage view has its own compact live-speed strip.
	dashboardTPS = false
	var usage []drawCommand
	paintDashboard(painter{&usage}, now, false)
	usageText := map[string]bool{}
	for _, command := range usage {
		if command.Kind == "text" {
			usageText[command.Text] = true
		}
	}
	if !usageText["SubQ Savant 1.4 Free"] || !usageText["Codex"] {
		t.Errorf("usage live-speed strip did not show friendly model and provider: %#v", usageText)
	}
	for _, raw := range []string{
		"opencode-go-responses/subq-savant-1.4-free",
		"opencode-go/deepseek-v4.1-flash",
	} {
		if usageText[raw] {
			t.Errorf("usage live-speed strip exposed raw model ID %q", raw)
		}
	}
}

func TestProviderIconsAreDistinctAndInBounds(t *testing.T) {
	signatures := map[string]string{}
	for _, provider := range []string{"codex", "opencode", "antigravity"} {
		var commands []drawCommand
		painter{&commands}.providerIcon(provider, 20, 30)
		if len(commands) < 6 {
			t.Fatalf("%s icon emitted only %d fills", provider, len(commands))
		}
		signature := ""
		for _, c := range commands {
			if c.Kind != "fill" || c.X < 20 || c.Y < 30 || c.X+c.W > 30 || c.Y+c.H > 40 {
				t.Fatalf("%s icon command out of bounds or wrong kind: %+v", provider, c)
			}
			signature += fmt.Sprintf("%d,%d,%d,%d,%d;", c.X-20, c.Y-30, c.W, c.H, c.Color)
		}
		signatures[provider] = signature
	}
	if signatures["codex"] == signatures["opencode"] ||
		signatures["codex"] == signatures["antigravity"] ||
		signatures["opencode"] == signatures["antigravity"] {
		t.Fatal("provider icons should have distinct shapes")
	}
}

func TestDashboardRendersOperatingSystemBadge(t *testing.T) {
	if osBadgeLabel != "LINUX" {
		t.Fatalf("Linux build OS badge = %q, want LINUX", osBadgeLabel)
	}
	originalHealth, originalTokens, originalTPS := dashboardHealth, dashboardTokens, dashboardTPS
	t.Cleanup(func() {
		dashboardHealth, dashboardTokens, dashboardTPS = originalHealth, originalTokens, originalTPS
	})
	dashboardHealth, dashboardTokens, dashboardTPS = false, false, false

	var commands []drawCommand
	paintDashboard(painter{&commands}, time.Now(), false)
	for _, command := range commands {
		if command.Kind == "text" && command.Text == osBadgeLabel {
			if command.X < 130 || command.X+command.W > 185 {
				t.Errorf("OS badge sits outside the header gap: %+v", command)
			}
			return
		}
	}
	t.Fatalf("dashboard did not render the %q OS badge", osBadgeLabel)
}

func TestDashboardRendersSecondaryAntigravityAccountInOthers(t *testing.T) {
	origData, origPlans := data, plans
	origHealth, origTokens, origTPS := dashboardHealth, dashboardTokens, dashboardTPS
	t.Cleanup(func() {
		data, plans = origData, origPlans
		dashboardHealth, dashboardTokens, dashboardTPS = origHealth, origTokens, origTPS
	})

	now := time.Date(2026, 12, 18, 21, 0, 0, 0, time.UTC)
	dashboardHealth, dashboardTokens, dashboardTPS = false, false, false
	plans = map[string]pacePlan{}
	data = quotas{
		"Antigravity/Gemini/Weekly":     {Left: 19.51, Reset: now.Add(30 * time.Hour), Length: week},
		"Antigravity/Gemini/5h":         {Left: 95.27, Reset: now.Add(3 * time.Hour), Length: 5 * time.Hour},
		"Antigravity/sam/Gemini/Weekly": {Left: 56.45, Reset: now.Add(6 * allocationDay), Length: week},
	}

	var commands []drawCommand
	paintDashboard(painter{&commands}, now, false)
	text := map[string]bool{}
	for _, command := range commands {
		if command.Kind == "text" {
			text[command.Text] = true
		}
	}
	for _, want := range []string{"19.51", "Antigravity (sam) · Weekly", "56.45%"} {
		if !text[want] {
			t.Errorf("dashboard did not render %q in %#v", want, text)
		}
	}
}
