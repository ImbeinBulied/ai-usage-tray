package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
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
	for _, want := range []string{"19.51%", "Antigravity (sam) · Weekly", "56.45%"} {
		if !text[want] {
			t.Errorf("dashboard did not render %q in %#v", want, text)
		}
	}
}

func rectsOverlap(a, b drawCommand) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

func TestDashboardHeaderAndFooterNoCollisionAcrossViews(t *testing.T) {
	origData, origPlans, origHealthStatus := data, plans, providerStatus
	origTokens, origTPS := monthlyTokens, liveTPS
	origHealth, origTokensView, origTPSView := dashboardHealth, dashboardTokens, dashboardTPS
	origPeriod, origRemaining, origAlert := period, remainingPeriod, alertPeriod
	origStatus, origRefreshing := status, refreshing
	origOffset := tokenMonthOffset.Load()
	t.Cleanup(func() {
		data, plans, providerStatus = origData, origPlans, origHealthStatus
		monthlyTokens, liveTPS = origTokens, origTPS
		dashboardHealth, dashboardTokens, dashboardTPS = origHealth, origTokensView, origTPSView
		period, remainingPeriod, alertPeriod = origPeriod, origRemaining, origAlert
		status, refreshing = origStatus, origRefreshing
		tokenMonthOffset.Store(origOffset)
	})

	now := time.Date(2026, 12, 18, 21, 0, 0, 0, time.UTC)
	period, remainingPeriod, alertPeriod = "Off-peak", "63h 0m", ""
	status = "All providers healthy · 21:00"
	refreshing = false
	tokenMonthOffset.Store(0)
	plans = map[string]pacePlan{}
	data = quotas{
		"Codex/Weekly":              {Left: 57.57, Reset: now.Add(3 * allocationDay), Length: week, CheckedAt: now},
		"OpenCode Go/Monthly":       {Left: 99.99, Reset: now.Add(10 * allocationDay), Length: 30 * allocationDay, CheckedAt: now},
		"Antigravity/Gemini/Weekly": {Left: 14.29, Reset: now.Add(2 * allocationDay), Length: week, CheckedAt: now},
	}
	providerStatus[0] = providerHealth{LastAttempt: now, LastSuccess: now, Source: "Live"}
	monthlyTokens = monthlyTokenUsage{
		Available: true,
		Month:     time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		ReadAt:    now,
		Providers: []tokenProviderUsage{
			{Provider: "codex", Tokens: 1000, Models: []tokenModelUsage{{Model: "gpt-6.2-sol", Tokens: 1000}}},
		},
	}
	liveTPS = liveSpeedSummary{
		Available: true,
		UpdatedAt: now,
		Models:    []modelSpeed{{Provider: "codex", Model: "gpt-6.2-sol", LastTPS: 88.5, MedianTPS: 85.0, Samples: 5, LastAt: now, Kind: "step"}},
		Providers: []providerSpeed{{Provider: "codex", MedianTPS: 85.0, Models: 1}},
	}

	views := []struct {
		name           string
		health, tokens bool
		tps            bool
		headerMaxY     int
	}{
		{"Usage", false, false, false, 40},
		{"Health", true, false, false, 50},
		{"Tokens", false, true, false, 50},
		{"TPS", false, false, true, 50},
	}

	for _, view := range views {
		t.Run(view.name, func(t *testing.T) {
			dashboardHealth, dashboardTokens, dashboardTPS = view.health, view.tokens, view.tps
			var commands []drawCommand
			paintDashboard(painter{&commands}, now, true)

			var headerTexts, footerTexts []drawCommand
			for _, cmd := range commands {
				if cmd.Kind != "text" {
					continue
				}
				if cmd.Y < view.headerMaxY {
					headerTexts = append(headerTexts, cmd)
				}
				if cmd.Y >= actionY-6 {
					footerTexts = append(footerTexts, cmd)
				}
			}
			if len(headerTexts) < 2 {
				t.Fatalf("%s: expected >= 2 header text commands, got %d", view.name, len(headerTexts))
			}
			for i := 0; i < len(headerTexts); i++ {
				for j := i + 1; j < len(headerTexts); j++ {
					if rectsOverlap(headerTexts[i], headerTexts[j]) {
						t.Errorf("%s header collision: %+v overlaps %+v", view.name, headerTexts[i], headerTexts[j])
					}
				}
				if headerTexts[i].X+headerTexts[i].W > width-14 {
					t.Errorf("%s header text overflows right margin: %+v", view.name, headerTexts[i])
				}
			}
			if view.name == "Usage" {
				foundDeep := false
				for _, cmd := range headerTexts {
					if cmd.Text == "DeepSeek Go off-peak · 63h 0m" {
						foundDeep = true
					}
				}
				if !foundDeep {
					t.Errorf("Usage header did not render expected long statusDeep(): %+v", headerTexts)
				}
			}

			if len(footerTexts) < 5 {
				t.Fatalf("%s: expected footer status + 4 buttons (>= 5 text commands), got %d", view.name, len(footerTexts))
			}
			for i := 0; i < len(footerTexts); i++ {
				for j := i + 1; j < len(footerTexts); j++ {
					if rectsOverlap(footerTexts[i], footerTexts[j]) {
						t.Errorf("%s footer collision: %+v overlaps %+v", view.name, footerTexts[i], footerTexts[j])
					}
				}
				// Left-side status text must end before the Tokens button at x=100.
				if footerTexts[i].X == 14 && footerTexts[i].X+footerTexts[i].W > 96 {
					t.Errorf("%s footer text extends past x=96 into buttons: %+v", view.name, footerTexts[i])
				}
			}
		})
	}
}

func TestPriorityMatrixFiveCharPercentFitsInColumn(t *testing.T) {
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
		"Codex/Weekly":              {Left: 57.57, Reset: now.Add(3 * allocationDay), Length: week},
		"OpenCode Go/Monthly":       {Left: 99.99, Reset: now.Add(10 * allocationDay), Length: 30 * allocationDay},
		"Antigravity/Gemini/Weekly": {Left: 14.29, Reset: now.Add(2 * allocationDay), Length: week},
	}

	var commands []drawCommand
	paintDashboard(painter{&commands}, now, false)

	found := map[string]drawCommand{}
	for _, cmd := range commands {
		if cmd.Kind == "percent" && len(cmd.Text) >= 5 {
			t.Errorf("5-char percentage %q should not use oversized percentSign command", cmd.Text)
		}
		if cmd.Kind == "text" && cmd.Y == 83 {
			found[cmd.Text] = cmd
		}
	}
	for _, want := range []string{"57.57%", "99.99%", "14.29%"} {
		cmd, ok := found[want]
		if !ok {
			t.Errorf("missing priority matrix text %q in %+v", want, found)
			continue
		}
		if cmd.W != 84 || cmd.X+cmd.W > width-14 {
			t.Errorf("%q exceeds column bounds: %+v", want, cmd)
		}
	}
}

func TestPaintOthersCapsRowsAboveUsagePulse(t *testing.T) {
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
		"Codex/5h":                        {Left: 80, Reset: now.Add(2 * time.Hour), Length: 5 * time.Hour},
		"OpenCode Go/5h":                  {Left: 70, Reset: now.Add(3 * time.Hour), Length: 5 * time.Hour},
		"OpenCode Go/Weekly":              {Left: 60, Reset: now.Add(48 * time.Hour), Length: week},
		"Antigravity/Gemini/5h":           {Left: 90, Reset: now.Add(4 * time.Hour), Length: 5 * time.Hour},
		"Antigravity/Claude & GPT/5h":     {Left: 50, Reset: now.Add(5 * time.Hour), Length: 5 * time.Hour},
		"Antigravity/Claude & GPT/Weekly": {Left: 40, Reset: now.Add(72 * time.Hour), Length: week},
	}
	for i := 0; i < 10; i++ {
		acct := fmt.Sprintf("acct%02d", i)
		reset := now.Add(time.Duration(6+i) * time.Hour)
		if i >= 5 {
			reset = now.Add(time.Duration(48+i*12) * time.Hour)
		}
		data["Antigravity/"+acct+"/Gemini/Weekly"] = quota{Left: float64(50 + i), Reset: reset, Length: week}
	}

	var commands []drawCommand
	paintOthers(painter{&commands}, now)

	foundMore := false
	for _, cmd := range commands {
		if cmd.Y+cmd.H > 486 {
			t.Errorf("paintOthers command overflows into paintUsagePulse (topY=486): %+v", cmd)
		}
		if cmd.Kind == "text" && strings.HasPrefix(cmd.Text, "+") && strings.HasSuffix(cmd.Text, " more") {
			foundMore = true
		}
	}
	if !foundMore {
		t.Error("expected paintOthers to render a '+N more' truncation indicator when rows overflow")
	}
}

func TestHealthPanelWrapsLongErrorIntoTwoLines(t *testing.T) {
	origHealthStatus := providerStatus
	origHealth, origTokens, origTPS := dashboardHealth, dashboardTokens, dashboardTPS
	t.Cleanup(func() {
		providerStatus = origHealthStatus
		dashboardHealth, dashboardTokens, dashboardTPS = origHealth, origTokens, origTPS
	})

	now := time.Date(2026, 12, 18, 21, 0, 0, 0, time.UTC)
	dashboardHealth, dashboardTokens, dashboardTPS = true, false, false
	longErr := "OpenCode Go limits unavailable: HTTP 503 Service Unavailable after 3 retries from upstream gateway"
	providerStatus[0] = providerHealth{LastAttempt: now, LastError: longErr}
	providerStatus[1] = providerHealth{LastAttempt: now, LastSuccess: now, Source: "Live"}
	providerStatus[2] = providerHealth{}

	var commands []drawCommand
	paintDashboard(painter{&commands}, now, false)

	// Provider 0 starts at y=126; error box is y+82..y+110 (208..236).
	var errLines []drawCommand
	for _, cmd := range commands {
		if cmd.Kind == "text" && cmd.X == 14 && cmd.Y >= 208 && cmd.Y+cmd.H <= 236 {
			errLines = append(errLines, cmd)
		}
	}
	if len(errLines) != 2 {
		t.Fatalf("expected 2 wrapped error lines in y=208..236, got %d: %+v", len(errLines), errLines)
	}
	if rectsOverlap(errLines[0], errLines[1]) {
		t.Errorf("wrapped error lines overlap: %+v vs %+v", errLines[0], errLines[1])
	}
	if got := errLines[0].Text + " " + errLines[1].Text; got != longErr {
		t.Errorf("rejoined wrapped error = %q, want %q", got, longErr)
	}
}

func TestDisabledButtonsUseMutedColors(t *testing.T) {
	origHealth, origTokensView, origTPSView := dashboardHealth, dashboardTokens, dashboardTPS
	origRefreshing := refreshing
	origOffset := tokenMonthOffset.Load()
	t.Cleanup(func() {
		dashboardHealth, dashboardTokens, dashboardTPS = origHealth, origTokensView, origTPSView
		refreshing = origRefreshing
		tokenMonthOffset.Store(origOffset)
	})

	now := time.Date(2026, 12, 18, 21, 0, 0, 0, time.UTC)
	findText := func(cmds []drawCommand, label string) (drawCommand, bool) {
		for _, c := range cmds {
			if c.Kind == "text" && c.Text == label {
				return c, true
			}
		}
		return drawCommand{}, false
	}

	// Tokens view: '>' is muted at monthOffset == 0 and active at monthOffset == -1.
	dashboardHealth, dashboardTokens, dashboardTPS = false, true, false
	tokenMonthOffset.Store(0)
	refreshing = false
	var cmdsAtCurrent []drawCommand
	paintDashboard(painter{&cmdsAtCurrent}, now, true)
	nextDisabled, ok := findText(cmdsAtCurrent, ">")
	if !ok || nextDisabled.Color != dimColor() {
		t.Errorf("expected disabled '>' to use dimColor()=%v, got %+v (ok=%v)", dimColor(), nextDisabled, ok)
	}

	tokenMonthOffset.Store(-1)
	var cmdsAtPast []drawCommand
	paintDashboard(painter{&cmdsAtPast}, now, true)
	nextEnabled, ok := findText(cmdsAtPast, ">")
	if !ok || nextEnabled.Color != ink {
		t.Errorf("expected enabled '>' to use ink=%v, got %+v (ok=%v)", ink, nextEnabled, ok)
	}

	// Refresh button is muted when refreshing == true and primary when false.
	refreshing = false
	var cmdsIdle []drawCommand
	paintDashboard(painter{&cmdsIdle}, now, true)
	refreshEnabled, ok := findText(cmdsIdle, "Refresh")
	if !ok || refreshEnabled.Color != paper {
		t.Errorf("expected enabled Refresh to use paper=%v, got %+v (ok=%v)", paper, refreshEnabled, ok)
	}

	refreshing = true
	var cmdsBusy []drawCommand
	paintDashboard(painter{&cmdsBusy}, now, true)
	refreshDisabled, ok := findText(cmdsBusy, "Refreshing…")
	if !ok || refreshDisabled.Color != dimColor() {
		t.Errorf("expected disabled Refreshing… to use dimColor()=%v, got %+v (ok=%v)", dimColor(), refreshDisabled, ok)
	}
}

type blockingFrameWriter struct {
	firstStarted chan struct{}
	releaseFirst chan struct{}
	frameWritten chan []byte
	closed       chan struct{}
	startOnce    sync.Once
	closeOnce    sync.Once
}

func (b *blockingFrameWriter) Write(p []byte) (int, error) {
	first := false
	b.startOnce.Do(func() {
		first = true
		close(b.firstStarted)
	})
	if first {
		select {
		case <-b.releaseFirst:
		case <-b.closed:
			return 0, errors.New("closed")
		}
	}
	cp := append([]byte(nil), p...)
	select {
	case b.frameWritten <- cp:
		return len(p), nil
	case <-b.closed:
		return 0, errors.New("closed")
	}
}

func (b *blockingFrameWriter) Close() error {
	b.closeOnce.Do(func() { close(b.closed) })
	return nil
}

func TestDesktopWidgetAsyncWriterDoesNotBlockAndCoalesces(t *testing.T) {
	bw := &blockingFrameWriter{
		firstStarted: make(chan struct{}),
		releaseFirst: make(chan struct{}),
		frameWritten: make(chan []byte, 4),
		closed:       make(chan struct{}),
	}
	t.Cleanup(func() { _ = bw.Close() })
	w := newDesktopWidget(bw, make(chan string, 4), make(chan struct{}))

	// First frame enters Write and deterministically blocks on releaseFirst.
	w.send(widgetFrame{Remaining: 10})
	select {
	case <-bw.firstStarted:
	case <-time.After(time.Second):
		t.Fatal("writeLoop did not start writing first frame")
	}

	// Subsequent sends must never block while Write is stalled, and must
	// coalesce while preserving queued View + Full payloads.
	doneSending := make(chan struct{})
	go func() {
		w.send(widgetFrame{
			View:      "full",
			Full:      []drawCommand{{Kind: "fill", X: 0, Y: 0, W: 10, H: 10}},
			Remaining: 42,
		})
		for i := 0; i < 20; i++ {
			w.send(widgetFrame{Remaining: float64(50 + i), Period: "Off-peak"})
		}
		close(doneSending)
	}()

	select {
	case <-doneSending:
	case <-time.After(time.Second):
		t.Fatal("desktopWidget.send blocked on a stalled writer")
	}

	close(bw.releaseFirst)

	readFrame := func(label string) widgetFrame {
		t.Helper()
		select {
		case raw := <-bw.frameWritten:
			var f widgetFrame
			if err := json.Unmarshal(raw, &f); err != nil {
				t.Fatalf("unmarshal %s frame: %v", label, err)
			}
			return f
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for %s frame", label)
			return widgetFrame{}
		}
	}

	first := readFrame("first")
	if first.Remaining != 10 {
		t.Errorf("first Remaining = %v, want 10", first.Remaining)
	}
	coalesced := readFrame("coalesced")
	if coalesced.Remaining != 69 {
		t.Errorf("coalesced Remaining = %v, want 69", coalesced.Remaining)
	}
	if coalesced.View != "full" {
		t.Errorf("coalesced View = %q, want %q", coalesced.View, "full")
	}
	if len(coalesced.Full) != 1 {
		t.Errorf("coalesced Full len = %d, want 1", len(coalesced.Full))
	}

	w.close()
	select {
	case <-w.writerDone:
	case <-time.After(time.Second):
		t.Fatal("writeLoop did not exit after close")
	}
}

func TestBuildWidgetFrameSkipsPanelCommandsWhenHidden(t *testing.T) {
	now := time.Date(2026, 12, 18, 21, 0, 0, 0, time.UTC)

	hidden := buildWidgetFrame("", now, false, false)
	if len(hidden.Full) != 0 || len(hidden.Compact) != 0 {
		t.Errorf("hidden frame should omit panel commands, got full=%d compact=%d", len(hidden.Full), len(hidden.Compact))
	}

	openFull := buildWidgetFrame("full", now, false, false)
	if openFull.View != "full" || len(openFull.Full) == 0 || len(openFull.Compact) != 0 {
		t.Errorf("view=full frame should include Full and View=full, got view=%q full=%d compact=%d", openFull.View, len(openFull.Full), len(openFull.Compact))
	}

	visibleCompact := buildWidgetFrame("", now, false, true)
	if len(visibleCompact.Full) != 0 || len(visibleCompact.Compact) == 0 {
		t.Errorf("preview-visible frame should include Compact only, got full=%d compact=%d", len(visibleCompact.Full), len(visibleCompact.Compact))
	}
}
