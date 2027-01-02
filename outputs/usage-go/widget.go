package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

type color uintptr

func rgb(r, g, b uint32) color { return color(r | g<<8 | b<<16) }

const (
	width       = 370
	actionY     = 541
	height      = actionY + 23
	iconSize    = 30
	hoverWidth  = 384
	hoverHeight = 376
)

var (
	dashboardHealth bool
	dashboardTokens bool
	dashboardTPS    bool
)

// Provider accents for the priority matrix and tokens panel.
// Desaturated, calm editorial tones so data stays legible without visual glare.
func providerColor(i int) color {
	if darkTheme {
		switch i {
		case 0:
			return rgb(122, 148, 172)
		case 1:
			return rgb(124, 158, 136)
		default:
			return rgb(154, 136, 172)
		}
	}
	switch i {
	case 0:
		return rgb(52, 86, 120)
	case 1:
		return rgb(54, 96, 68)
	default:
		return rgb(94, 68, 118)
	}
}

func heroBandColor() color {
	if darkTheme {
		return rgb(28, 30, 32)
	}
	return rgb(237, 229, 211)
}

func dimColor() color {
	if darkTheme {
		return rgb(127, 133, 129)
	}
	return rgb(130, 122, 105)
}

func paceBadgeColors(left float64, budget dailyAllowance) (string, color, color) {
	text, fg := compactPacePresentation(left, budget)
	carryover, excess := budget.variance(left)
	switch {
	case excess > 1e-9:
		if darkTheme {
			return text, rgb(198, 144, 134), rgb(42, 31, 30)
		}
		return text, fg, rgb(242, 224, 214)
	case carryover > 1e-9:
		if darkTheme {
			return text, rgb(138, 174, 144), rgb(29, 39, 32)
		}
		return text, fg, rgb(225, 237, 224)
	default:
		if darkTheme {
			return text, rgb(138, 168, 196), rgb(29, 36, 44)
		}
		return text, fg, rgb(224, 233, 240)
	}
}

func (d painter) label(s string, x, y, ww, hh, size, weight int, c color, align uintptr) {
	d.text(s, x, y, ww, hh, size, weight, "Segoe UI Variable Text", c, align)
}
func (d painter) line(x, y, ww, hh int, c color) { d.fill(x, y, ww, hh, c) }
func (d painter) plainMeter(q quota, ok bool, x, y, ww, hh int, c, bg color) {
	d.fill(x, y, ww, hh, bg)
	if !ok {
		return
	}
	d.fill(x, y, int(math.Round(float64(ww)*limit(q.Left)/100)), hh, c)
}
func (d painter) meter(q quota, ok bool, x, y, ww, hh int, c, bg, mark color, now time.Time) {
	d.plainMeter(q, ok, x, y, ww, hh, c, bg)
	if !ok {
		return
	}
	if budget, yes := q.allowance(now); yes {
		at := x + int(math.Round(float64(ww-1)*budget.paceFloor()/100))
		d.fill(at-1, y-2, 4, hh+4, bg)
		d.fill(at, y-2, 2, hh+4, mark)
	}
}
func (d painter) button(name string, x, y, ww, hh int, primary, disabled bool) {
	border, bg, fg := rule, paper, ink
	switch {
	case disabled && primary:
		border, bg, fg = rule, track, dimColor()
	case disabled:
		border, bg, fg = track, paper, dimColor()
	case primary:
		bg, fg = ink, paper
	}
	d.fill(x, y, ww, hh, border)
	d.fill(x+1, y+1, ww-2, hh-2, bg)
	d.label(name, x+4, y, ww-8, hh, 11, 600, fg, 1)
}

// percentText renders a percentage at 2dp, trimming trailing zeros so whole
// numbers (100%) stay compact in narrow columns. 2dp is safely within the
// Antigravity API's float32 remaining_fraction precision (~6dp in percent).
func percentText(v float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
}
func percent(q quota, ok bool) string {
	if !ok {
		return "—"
	}
	return percentText(q.Left) + "%"
}
func statusDeep() string {
	if alertPeriod != "" {
		return "DeepSeek Go " + strings.ToLower(alertPeriod) + " in " + remainingPeriod
	}
	if remainingPeriod != "" {
		return "DeepSeek Go " + strings.ToLower(period) + " · " + remainingPeriod
	}
	return "DeepSeek Go " + strings.ToLower(period)
}

func deepSeekInk() color {
	kind := period
	if alertPeriod != "" {
		kind = alertPeriod
	}
	if darkTheme {
		switch kind {
		case "Peak":
			return rgb(243, 121, 121)
		case "Off-peak":
			return muted
		}
	}
	switch kind {
	case "Peak":
		return rgb(160, 39, 45)
	case "Off-peak":
		return muted
	default:
		return muted
	}
}

type column struct {
	Name, Period, Key string
}

var columns = []column{
	{"Codex", "Weekly", "Codex/Weekly"},
	{"OpenCode Go", "Monthly", "OpenCode Go/Monthly"},
	{"Gemini", "Weekly", "Antigravity/Gemini/Weekly"},
}

type quotaGroup struct {
	Name, Prefix string
	Periods      []string
}

var otherGroups = []quotaGroup{
	{"Codex", "Codex/", []string{"5h"}},
	{"OpenCode Go", "OpenCode Go/", []string{"5h", "Weekly"}},
	{"Antigravity", "Antigravity/", []string{"Gemini/5h", "Claude & GPT/5h", "Claude & GPT/Weekly"}},
}

// Pace verdict colors, uniform across providers:
// blue = on pace, green = under pace (banking quota), red = over pace.
func pacePresentation(left float64, budget dailyAllowance) (string, color) {
	carryover, excess := budget.variance(left)
	switch {
	case excess > 1e-9:
		if excess < 0.01 {
			return "<0.01% over pace", over
		}
		return fmt.Sprintf("%.2f%% over pace", excess), over
	case carryover > 1e-9:
		if carryover < 0.01 {
			return "<0.01% under pace", under
		}
		return fmt.Sprintf("%.2f%% under pace", carryover), under
	default:
		return "On pace", onPaceColor()
	}
}

// compactPacePresentation returns a concise pace label that fits inside a
// narrow matrix column without truncation (the row header already says "Pace").
func compactPacePresentation(left float64, budget dailyAllowance) (string, color) {
	carryover, excess := budget.variance(left)
	switch {
	case excess > 1e-9:
		if excess < 0.01 {
			return "<0.01% over", over
		}
		return fmt.Sprintf("%.2f%% over", excess), over
	case carryover > 1e-9:
		if carryover < 0.01 {
			return "<0.01% under", under
		}
		return fmt.Sprintf("%.2f%% under", carryover), under
	default:
		return "On pace", onPaceColor()
	}
}

// paintPriorityMatrix renders the three long-window quotas as an aligned
// comparison grid with an elevated hero band and stepped typographic hierarchy.
func paintPriorityMatrix(d painter, now time.Time) {
	const (
		leftMargin = 14
		innerW     = width - leftMargin*2 // 342px (14..356)
		labelW     = 64
		colW       = 84
	)
	colX := []int{86, 179, 272} // 272+84 = 356, flush with right margin
	dim := dimColor()

	d.label("WINDOW", leftMargin, 58, labelW, 14, 9, 700, dim, 0)
	for i, c := range columns {
		x := colX[i]
		accent := providerColor(i)
		d.fill(x, 47, 24, 2, accent)
		d.label(c.Name, x, 52, colW, 15, 11, 700, ink, 0)
		d.label(strings.ToUpper(c.Period), x, 66, colW, 12, 8, 400, dim, 0)
	}
	d.line(leftMargin, 80, innerW, 1, rule)

	// Elevated hero band for the Remaining row.
	d.fill(1, 81, width-2, 57, heroBandColor())
	d.line(leftMargin, 138, innerW, 1, rule)

	for _, row := range []struct {
		name string
		y    int
		rule int
	}{
		{"REMAINING", 95, 0},
		{"LEFT TODAY", 147, 0},
		{"PACE", 177, 169},
		{"RESETS", 207, 200},
	} {
		if row.rule > 0 {
			d.line(leftMargin, row.rule, innerW, 1, track)
		}
		d.label(row.name, leftMargin, row.y, labelW, 16, 9, 700, dim, 0)
	}

	for i, c := range columns {
		x := colX[i]
		accent := providerColor(i)
		q, ok := data[c.Key]
		paceText, leftText := "—", "—"
		paceFg, paceBg := dim, color(0)
		hasPace := false
		if budget, yes := q.allowance(now); yes {
			paceText, paceFg, paceBg = paceBadgeColors(q.Left, budget)
			leftText = percentText(budget.leftToday(q.Left)) + "%"
			hasPace = true
		}
		number := "—"
		if ok {
			number = percentText(q.Left)
		}
		if ok && len(number) >= 5 {
			d.text(number+"%", x, 83, colW, 38, 24, 400, "Cambria", accent, 0)
		} else {
			d.text(number, x, 83, colW, 38, 30, 400, "Cambria", accent, 0)
			if ok {
				d.percentSign(number, x, 83, accent)
			}
		}
		d.meter(q, ok, x, 123, colW, 7, accent, track, ink, now)
		d.label(leftText, x, 145, colW, 20, 15, 700, ink, 0)
		if hasPace {
			d.fill(x, 175, colW-4, 19, paceBg)
			d.label(paceText, x+5, 175, colW-14, 19, 10, 700, paceFg, 0)
		} else {
			d.label(paceText, x, 176, colW, 18, 10, 400, dim, 0)
		}
		if !q.Reset.IsZero() {
			r := q.Reset.Local()
			d.label(r.Format("Jan 2"), x, 205, colW, 15, 10, 600, muted, 0)
			d.label(r.Format("3:04 PM"), x, 219, colW, 13, 9, 400, dim, 0)
		} else {
			d.label("—", x, 205, colW, 15, 10, 400, dim, 0)
		}
	}
}

func t3SnapshotLabel() string {
	var oldest time.Time
	for _, q := range data {
		if !q.CheckedAt.IsZero() && (oldest.IsZero() || q.CheckedAt.Before(oldest)) {
			oldest = q.CheckedAt
		}
	}
	if oldest.IsZero() {
		return ""
	}
	return "T3 as of " + oldest.Local().Format("Jan 2 15:04")
}

// paintOSBadge marks the dashboard with the operating system this tray
// instance is running on, so a glance at the header identifies the machine
// behind the readings. The label is a build-time constant per platform.
func paintOSBadge(d painter) {
	const x, y, w, h = 133, 14, 46, 15
	d.fill(x-1, y-1, w+2, h+2, rule)
	d.fill(x, y, w, h, track)
	d.label(osBadgeLabel, x, y, w, h, 8, 700, dimColor(), 1)
}

func paintDashboard(d painter, now time.Time, drawButtons bool) {
	unlock := lockTokenSnapshots()
	defer unlock()
	if dashboardHealth {
		paintHealthPanel(d, now, drawButtons)
		return
	}
	if dashboardTokens {
		paintTokensPanel(d, now, drawButtons)
		return
	}
	if dashboardTPS {
		paintTPSPanel(d, now, drawButtons)
		return
	}
	d.fill(0, 0, width, height, rule)
	d.fill(1, 1, width-2, height-2, paper)
	d.text("Usage limits", 14, 9, 116, 25, 20, 700, "Cambria", ink, 0)
	paintOSBadge(d)

	d.label(statusDeep(), 183, 10, width-197, 24, 10, 600, deepSeekInk(), 2)
	d.line(14, 40, width-28, 2, ink)
	paintPriorityMatrix(d, now)
	d.line(14, 240, width-28, 1, rule)
	paintOthers(d, now)
	paintUsagePulse(d)
	d.line(14, actionY-7, width-28, 2, ink)
	paintDashboardFooter(d, now, drawButtons)
}

func paintDashboardFooter(d painter, now time.Time, drawButtons bool) {
	snapshot := t3SnapshotLabel()
	summary := status
	if strings.HasPrefix(status, "All providers healthy") || strings.HasPrefix(status, "Unavailable or stale") {
		summary = compactProviderHealthSummary()
	}
	switch {
	case snapshot == "" || refreshing:
		d.label(summary, 14, actionY-1, 82, 21, 11, 400, muted, 0)
	default:
		d.label(summary, 14, actionY-5, 82, 13, 10, 400, muted, 0)
		d.label("T3 "+strings.TrimPrefix(snapshot, "T3 as of "), 14, actionY+8, 82, 13, 10, 400, muted, 0)
	}
	paintDashboardButtons(d, drawButtons)
}

func healthBadgeColors(h providerHealth) (string, color, color) {
	switch {
	case h.Checking:
		if darkTheme {
			return "Checking…", rgb(138, 168, 196), rgb(29, 36, 44)
		}
		return "Checking…", onPaceColor(), rgb(224, 233, 240)
	case h.LastError != "":
		if darkTheme {
			return "Unavailable", rgb(198, 144, 134), rgb(42, 31, 30)
		}
		return "Unavailable", over, rgb(242, 224, 214)
	case h.Source != "":
		if darkTheme {
			return h.Source, rgb(138, 174, 144), rgb(29, 39, 32)
		}
		return h.Source, under, rgb(225, 237, 224)
	default:
		if darkTheme {
			return "Not checked", dimColor(), rgb(32, 35, 34)
		}
		return "Not checked", dimColor(), rgb(232, 224, 206)
	}
}

func wrapTwoLines(s string, maxRunes int) (string, string) {
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) <= maxRunes || maxRunes <= 0 {
		return s, ""
	}
	split := -1
	for i := maxRunes; i > 0; i-- {
		if runes[i] == ' ' {
			split = i
			break
		}
	}
	if split > 0 {
		return strings.TrimSpace(string(runes[:split])), strings.TrimSpace(string(runes[split+1:]))
	}
	return string(runes[:maxRunes]), string(runes[maxRunes:])
}

func paintHealthPanel(d painter, now time.Time, drawButtons bool) {
	d.fill(0, 0, width, height, rule)
	d.fill(1, 1, width-2, height-2, paper)
	dim := dimColor()
	d.text("Provider health", 14, 9, 200, 24, 20, 700, "Cambria", ink, 0)
	d.label("Live checks, snapshots, and retries", 14, 34, width-28, 14, 9, 400, dim, 0)
	d.line(14, 50, width-28, 2, ink)

	// Elevated summary hero band matching Main & Tokens.
	healthyCount, degradedCount := 0, 0
	var earliestNext time.Time
	for i := range providers {
		h := providerStatus[i]
		if h.LastError != "" {
			degradedCount++
		} else if h.Source != "" {
			healthyCount++
		}
		if !h.NextAttempt.IsZero() && (earliestNext.IsZero() || h.NextAttempt.Before(earliestNext)) {
			earliestNext = h.NextAttempt
		}
	}
	d.fill(1, 52, width-2, 62, heroBandColor())
	d.line(127, 60, 1, 46, track)
	d.line(241, 60, 1, 46, track)

	healthyColor := dim
	healthySub := "not checked"
	if degradedCount > 0 {
		if darkTheme {
			healthyColor = rgb(198, 144, 134)
		} else {
			healthyColor = over
		}
		healthySub = fmt.Sprintf("%d degraded", degradedCount)
	} else if healthyCount > 0 {
		healthyColor = providerColor(1)
		healthySub = "all healthy"
	}
	d.label("HEALTHY", 14, 58, 108, 12, 8, 700, dim, 0)
	d.text(fmt.Sprintf("%d / %d", healthyCount, len(providers)), 14, 70, 108, 26, 22, 400, "Cambria", healthyColor, 0)
	d.label(healthySub, 14, 97, 108, 13, 9, 400, dim, 0)

	d.label("NEXT CHECK", 134, 58, 102, 12, 8, 700, dim, 0)
	d.text(healthNext(earliestNext, now), 134, 73, 102, 22, 16, 400, "Cambria", ink, 0)
	d.label("scheduled", 134, 97, 102, 13, 9, 400, dim, 0)

	snapVal, snapSub := "Live", "direct poll"
	if s := t3SnapshotLabel(); s != "" {
		snapVal = strings.TrimPrefix(s, "T3 as of ")
		snapSub = "T3 snapshot"
	}
	d.label("DATA SOURCE", 248, 58, 108, 12, 8, 700, dim, 0)
	d.text(snapVal, 248, 73, 108, 22, 16, 400, "Cambria", ink, 0)
	d.label(snapSub, 248, 97, 108, 13, 9, 400, dim, 0)
	d.line(14, 114, width-28, 1, rule)

	y := 126
	for i, provider := range providers {
		health := providerStatus[i]
		accent := providerColor(i)
		badgeText, badgeFg, badgeBg := healthBadgeColors(health)

		d.fill(14, y+3, 3, 14, accent)
		d.label(provider.name, 22, y, 220, 20, 13, 700, ink, 0)
		d.fill(width-102, y+1, 88, 19, badgeBg)
		d.label(badgeText, width-102, y+1, 88, 19, 10, 700, badgeFg, 1)

		// 3-column timing grid.
		d.label("LAST ATTEMPT", 14, y+29, 108, 12, 8, 700, dim, 0)
		d.label(healthTime(health.LastAttempt), 14, y+43, 108, 15, 10, 600, ink, 0)

		d.label("LAST SUCCESS", 131, y+29, 108, 12, 8, 700, dim, 0)
		d.label(healthTime(health.LastSuccess), 131, y+43, 108, 15, 10, 600, ink, 0)

		d.label("NEXT ATTEMPT", 248, y+29, 108, 12, 8, 700, dim, 0)
		d.label(healthNext(health.NextAttempt, now), 248, y+43, 108, 15, 10, 600, ink, 0)

		result := health.LastError
		resultColor := dim
		if result == "" {
			if health.LastSuccess.IsZero() {
				result = "No successful check recorded"
			} else {
				result = "No error recorded"
			}
		} else if darkTheme {
			resultColor = rgb(198, 144, 134)
		} else {
			resultColor = over
		}
		d.label("LATEST RESULT", 14, y+68, 100, 12, 8, 700, dim, 0)
		line1, line2 := wrapTwoLines(result, 58)
		d.label(line1, 14, y+82, width-28, 14, 10, 400, resultColor, 0)
		if line2 != "" {
			d.label(line2, 14, y+96, width-28, 14, 10, 400, resultColor, 0)
		}

		if i < len(providers)-1 {
			d.line(14, y+122, width-28, 1, rule)
		}
		y += 134
	}

	d.line(14, actionY-7, width-28, 2, ink)
	footer := compactProviderHealthSummary()
	if refreshing {
		footer = "Checking…"
	}
	d.label(footer, 14, actionY-1, 82, 21, 10, 400, muted, 0)
	paintDashboardButtons(d, drawButtons)
}

func tokenProviderColor(provider string) color {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "codex":
		return providerColor(0)
	case "opencode":
		return providerColor(1)
	case "antigravity":
		return providerColor(2)
	default:
		return muted
	}
}

func tpsProviderName(provider string) string {
	if strings.EqualFold(strings.TrimSpace(provider), "opencode") {
		return "OpenCode Go"
	}
	return tokenProviderName(provider)
}

// providerIcon paints a compact source badge. The shapes distinguish the
// providers even in grayscale: Codex uses a terminal prompt, OpenCode Go uses
// code brackets, and Antigravity uses an upward arrow.
func (d painter) providerIcon(provider string, x, y int) {
	accent := tokenProviderColor(provider)
	// 10x10 badge with clipped corners.
	d.fill(x+2, y, 6, 10, accent)
	d.fill(x, y+2, 10, 6, accent)
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "codex":
		// Terminal prompt: >_
		d.fill(x+2, y+2, 2, 2, paper)
		d.fill(x+4, y+4, 2, 2, paper)
		d.fill(x+2, y+6, 2, 2, paper)
		d.fill(x+6, y+6, 3, 2, paper)
	case "opencode":
		// Code brackets: <>
		d.fill(x+3, y+2, 1, 2, paper)
		d.fill(x+2, y+4, 1, 2, paper)
		d.fill(x+3, y+6, 1, 2, paper)
		d.fill(x+6, y+2, 1, 2, paper)
		d.fill(x+7, y+4, 1, 2, paper)
		d.fill(x+6, y+6, 1, 2, paper)
	case "antigravity":
		// Upward arrow for Antigravity.
		d.fill(x+4, y+1, 2, 2, paper)
		d.fill(x+2, y+3, 2, 2, paper)
		d.fill(x+6, y+3, 2, 2, paper)
		d.fill(x+4, y+4, 2, 4, paper)
	default:
		d.fill(x+3, y+4, 4, 2, paper)
	}
}

type rankedModelRow struct {
	Provider string
	Model    string
	Tokens   int64
}

func rankedTokenModels() []rankedModelRow {
	rows := make([]rankedModelRow, 0)
	for _, p := range monthlyTokens.Providers {
		for _, m := range p.Models {
			if m.Tokens > 0 {
				rows = append(rows, rankedModelRow{
					Provider: p.Provider,
					Model:    m.Model,
					Tokens:   m.Tokens,
				})
			}
		}
	}
	sort.Slice(rows, func(a, b int) bool {
		if rows[a].Tokens == rows[b].Tokens {
			return rows[a].Model < rows[b].Model
		}
		return rows[a].Tokens > rows[b].Tokens
	})
	return rows
}

// cacheHitForDisplay prefers the trailing-24h live cache breakdown from
// local provider logs/DBs; it falls back to the month-to-date T3 totals
// when no recent turns were found. The third result reports usable input.
func cacheHitForDisplay() (tokenUsageTotals, bool, bool) {
	if liveCache.Available && liveCache.Totals.inputTotal() > 0 {
		return liveCache.Totals, true, true
	}
	t := monthlyTokens.Totals
	return t, false, t.inputTotal() > 0
}

func formatCachePct(t tokenUsageTotals, live bool) string {
	pct := float64(t.CachedInputTokens) * 100 / float64(t.inputTotal())
	if live {
		return fmt.Sprintf("%.1f%%", pct)
	}
	return fmt.Sprintf("%.0f%%", math.Round(pct))
}

func formatDayShort(day string) string {
	if t, err := time.Parse("2006-01-02", day); err == nil {
		return t.Format("Jan 2")
	}
	return day
}

func paintTokensPanel(d painter, now time.Time, drawButtons bool) {
	d.fill(0, 0, width, height, rule)
	d.fill(1, 1, width-2, height-2, paper)
	dim := dimColor()
	d.text("Monthly tokens", 14, 9, 200, 24, 20, 700, "Cambria", ink, 0)
	subtitle := "Token usage by provider and model"
	if monthlyTokens.Available {
		subtitle = monthlyTokens.Month.Format("Jan 2006") + " · local T3 usage cache"
		if !monthlyTokens.ReadAt.IsZero() {
			subtitle += " · scan " + monthlyTokens.ReadAt.Local().Format("15:04")
		}
	}
	d.label(subtitle, 14, 34, width-28, 14, 9, 400, dim, 0)
	d.line(14, 50, width-28, 2, ink)
	if drawButtons {
		d.button("<", width-84, 8, 24, 22, false, false)
		d.button(">", width-54, 8, 24, 22, false, tokenMonthOffset.Load() >= 0)
	}

	if !monthlyTokens.Available {
		d.fill(1, 52, width-2, 75, heroBandColor())
		d.label("TOTAL THIS MONTH", 14, 60, width-28, 14, 9, 700, dim, 0)
		d.label("No monthly token summary found.", 14, 78, width-28, 20, 12, 650, ink, 0)
		d.label("Open T3 usage once to build its local token cache.", 14, 100, width-28, 18, 10, 400, muted, 0)
		d.line(14, 127, width-28, 1, rule)
	} else {
		var totalTokens int64
		for _, p := range monthlyTokens.Providers {
			totalTokens += p.Tokens
		}

		// 1. T3-style 3-column KPI strip inside elevated hero band.
		bandBg := heroBandColor()
		d.fill(1, 52, width-2, 72, bandBg)
		kpiX := []int{14, 134, 248}
		kpiW := []int{112, 106, 108}
		d.line(127, 60, 1, 54, track)
		d.line(241, 60, 1, 54, track)

		d.label("TOTAL", kpiX[0], 58, kpiW[0], 13, 8, 700, dim, 0)
		d.text(compactTokenCount(totalTokens), kpiX[0], 71, kpiW[0], 30, 25, 400, "Cambria", ink, 0)
		daySub := fmt.Sprintf("%d models", tokenModelCount())
		if len(monthlyTokens.Days) > 0 {
			daySub = fmt.Sprintf("%d active days", len(monthlyTokens.Days))
		}
		d.label(daySub, kpiX[0], 104, kpiW[0], 13, 9, 400, dim, 0)

		t := monthlyTokens.Totals
		inputTotal := t.inputTotal()
		cacheTotals, cacheLive, cacheOK := cacheHitForDisplay()
		cachePct := "—"
		cacheSub := "no breakdown"
		cacheColor := dim
		cacheLabel := "CACHE HIT"
		if cacheLive {
			cacheLabel = "LIVE CACHE · 24H"
		}
		if cacheOK {
			cachePct = formatCachePct(cacheTotals, cacheLive)
			cacheSub = compactTokenCount(cacheTotals.CachedInputTokens) + " cached"
			cacheColor = providerColor(1)
		}
		d.label(cacheLabel, kpiX[1], 58, kpiW[1], 13, 8, 700, dim, 0)
		d.text(cachePct, kpiX[1], 73, kpiW[1], 28, 22, 400, "Cambria", cacheColor, 0)
		d.label(cacheSub, kpiX[1], 104, kpiW[1], 13, 9, 400, dim, 0)

		outTotal := t.OutputTokens + t.ReasoningTokens
		outVal, outSub := "—", "no breakdown"
		outColor := dim
		if outTotal > 0 || inputTotal > 0 {
			outVal = compactTokenCount(outTotal)
			outSub = compactTokenCount(t.UncachedInputTokens) + " uncached"
			outColor = ink
		}
		d.label("OUTPUT", kpiX[2], 58, kpiW[2], 13, 8, 700, dim, 0)
		d.text(outVal, kpiX[2], 73, kpiW[2], 28, 22, 400, "Cambria", outColor, 0)
		d.label(outSub, kpiX[2], 104, kpiW[2], 13, 9, 400, dim, 0)
		d.line(14, 124, width-28, 1, rule)

		// 2. Daily Activity stacked bar chart (when daily buckets exist).
		y := 132
		if len(monthlyTokens.Days) > 0 {
			d.label("DAILY ACTIVITY", 14, y, 130, 14, 9, 700, dim, 0)
			var peakDay int64
			for _, day := range monthlyTokens.Days {
				if tot := day.total(); tot > peakDay {
					peakDay = tot
				}
			}
			if peakDay > 0 {
				d.label("Peak "+compactTokenCount(peakDay), 160, y, 196, 14, 9, 400, dim, 2)
			}
			const chartX, chartW, chartH = 14, width - 28, 52
			chartTop := y + 18
			chartBottom := chartTop + chartH
			// Subtle gridlines at top, mid, baseline.
			d.line(chartX, chartTop, chartW, 1, track)
			d.line(chartX, chartTop+chartH/2, chartW, 1, track)
			d.line(chartX, chartBottom, chartW, 1, rule)

			n := len(monthlyTokens.Days)
			gap := 4
			if n > 18 {
				gap = 2
			}
			barW := max(4, (chartW-(n-1)*gap)/n)
			if barW > 22 {
				barW = 22
			}
			totalBarsW := n*barW + (n-1)*gap
			startX := chartX + (chartW-totalBarsW)/2

			for i, day := range monthlyTokens.Days {
				tot := day.total()
				if tot <= 0 || peakDay <= 0 {
					continue
				}
				bx := startX + i*(barW+gap)
				totalH := max(2, int(math.Round(float64(chartH)*float64(tot)/float64(peakDay))))
				cy := chartBottom
				segs := []struct {
					v int64
					c color
				}{
					{day.Codex, providerColor(0)},
					{day.OpenCode, providerColor(1)},
					{day.Antigravity, providerColor(2)},
					{day.Other, muted},
				}
				for _, seg := range segs {
					if seg.v <= 0 {
						continue
					}
					sh := int(math.Round(float64(totalH) * float64(seg.v) / float64(tot)))
					if sh < 1 {
						sh = 1
					}
					if cy-sh < chartTop {
						sh = cy - chartTop
					}
					if sh > 0 {
						cy -= sh
						d.fill(bx, cy, barW, sh, seg.c)
					}
				}
			}

			// Axis dates (first, middle if >= 5 days, last).
			axisY := chartBottom + 4
			d.label(formatDayShort(monthlyTokens.Days[0].Day), chartX, axisY, 70, 12, 8, 400, dim, 0)
			if n >= 5 {
				mid := monthlyTokens.Days[n/2].Day
				d.label(formatDayShort(mid), chartX+chartW/2-35, axisY, 70, 12, 8, 400, dim, 1)
			}
			if n > 1 {
				d.label(formatDayShort(monthlyTokens.Days[n-1].Day), chartX+chartW-70, axisY, 70, 12, 8, 400, dim, 2)
			}
			y = axisY + 18
			d.line(14, y, width-28, 1, rule)
			y += 8
		}

		// 3. By Provider 3-column summary strip.
		d.label("BY PROVIDER", 14, y, 140, 14, 9, 700, dim, 0)
		y += 17
		const pColW = 108
		pColX := []int{14, 131, 248}
		for i, p := range monthlyTokens.Providers {
			if i >= len(pColX) {
				break
			}
			px := pColX[i]
			accent := tokenProviderColor(p.Provider)
			share := "0%"
			var frac float64
			if totalTokens > 0 && p.Tokens > 0 {
				frac = float64(p.Tokens) / float64(totalTokens)
				pct := frac * 100
				if pct < 1 {
					share = "<1%"
				} else {
					share = fmt.Sprintf("%.0f%%", math.Round(pct))
				}
			}
			nameC, valC := muted, ink
			if p.Tokens == 0 {
				nameC, valC = dim, dim
			}
			d.providerIcon(p.Provider, px, y+1)
			d.label(tokenProviderName(p.Provider), px+14, y, 64, 14, 9, 650, nameC, 0)
			d.label(share, px+pColW-26, y, 26, 14, 9, 400, dim, 2)
			d.label(compactTokenCount(p.Tokens), px, y+16, pColW, 18, 13, 700, valC, 0)
			d.fill(px, y+36, pColW, 4, track)
			if frac > 0 {
				d.fill(px, y+36, max(2, int(math.Round(float64(pColW)*frac))), 4, accent)
			}
		}
		y += 47
		d.line(14, y, width-28, 1, rule)
		y += 8

		// 4. Ranked Top Models list.
		d.label("TOP MODELS", 14, y, 160, 14, 9, 700, dim, 0)
		d.label("TOKENS", width-82, y, 68, 14, 9, 700, dim, 2)
		y += 17

		ranked := rankedTokenModels()
		if len(ranked) == 0 {
			d.label("No model usage recorded this month.", 14, y+4, width-28, 18, 10, 400, dim, 0)
		} else {
			maxModel := ranked[0].Tokens
			availH := actionY - 12 - y
			rowH := 25
			maxVisible := max(1, availH/rowH)
			if len(ranked) > maxVisible {
				// Reserve 16px for the "+N more models" note.
				maxVisible = max(1, (availH-16)/rowH)
			}
			shown := min(len(ranked), maxVisible)
			for i := 0; i < shown; i++ {
				m := ranked[i]
				accent := tokenProviderColor(m.Provider)
				d.line(14, y, width-28, 1, track)
				midY := y + rowH/2
				d.providerIcon(m.Provider, 14, midY-5)
				d.label(modelDisplayName(m.Model), 29, midY-8, 181, 16, 10, 400, ink, 0)
				const mbX, mbW, mbH = 216, 68, 4
				d.fill(mbX, midY-2, mbW, mbH, track)
				if maxModel > 0 && m.Tokens > 0 {
					fillW := max(2, int(math.Round(float64(mbW)*float64(m.Tokens)/float64(maxModel))))
					d.fill(mbX, midY-2, fillW, mbH, accent)
				}
				d.label(compactTokenCount(m.Tokens), 288, midY-8, 68, 16, 10, 600, ink, 2)
				y += rowH
			}
			if extra := len(ranked) - shown; extra > 0 {
				d.label(fmt.Sprintf("+%d more models", extra), 14, y+3, width-28, 14, 9, 400, dim, 0)
			}
		}
	}

	d.line(14, actionY-7, width-28, 2, ink)
	footer := fmt.Sprintf("%d models", tokenModelCount())
	d.label(footer, 14, actionY-1, 82, 21, 10, 400, muted, 0)
	paintDashboardButtons(d, drawButtons)
}

func tokenModelCount() int {
	total := 0
	for _, provider := range monthlyTokens.Providers {
		total += len(provider.Models)
	}
	return total
}

func formatTPSValue(v float64) string {
	if v <= 0 {
		return "—"
	}
	if v >= 100 {
		return fmt.Sprintf("%.0f", math.Round(v))
	}
	return fmt.Sprintf("%.1f", v)
}

func formatTPSRow(v float64) string {
	if v <= 0 {
		return "—"
	}
	return fmt.Sprintf("%.1f", v)
}

func paintTPSPanel(d painter, now time.Time, drawButtons bool) {
	d.fill(0, 0, width, height, rule)
	d.fill(1, 1, width-2, height-2, paper)
	dim := dimColor()
	d.text("Model speed", 14, 9, 200, 24, 20, 700, "Cambria", ink, 0)
	subtitle := "Live tok/s · rolling 20 turns · OpenCode / Codex / T3"
	if liveTPS.Available && !liveTPS.UpdatedAt.IsZero() {
		subtitle = fmt.Sprintf("Live tok/s · %s auto · scan %s", liveTPSRefreshInterval, liveTPS.UpdatedAt.Local().Format("15:04:05"))
	}
	d.label(subtitle, 14, 34, width-28, 14, 9, 400, dim, 0)
	d.line(14, 50, width-28, 2, ink)

	if !liveTPS.Available || len(liveTPS.Models) == 0 {
		d.fill(1, 52, width-2, 75, heroBandColor())
		d.label("LIVE SPEED", 14, 60, width-28, 14, 9, 700, dim, 0)
		d.label("No recent turn speed samples found.", 14, 78, width-28, 20, 12, 650, ink, 0)
		d.label("Run a prompt in OpenCode, Codex, or T3 and refresh.", 14, 100, width-28, 18, 10, 400, muted, 0)
		d.line(14, 127, width-28, 1, rule)
	} else {
		// 1. Elevated 3-column Hero KPI band (Last active / Median / Fastest).
		d.fill(1, 52, width-2, 72, heroBandColor())
		d.line(133, 60, 1, 54, track)
		d.line(245, 60, 1, 54, track)

		active := liveTPS.Models[0]
		activeColor := tokenProviderColor(active.Provider)
		d.label("LAST ACTIVE", 14, 58, 114, 12, 8, 700, dim, 0)
		d.text(formatTPSRow(active.LastTPS)+" t/s", 14, 72, 114, 28, 21, 400, "Cambria", activeColor, 0)
		d.providerIcon(active.Provider, 14, 105)
		d.label(modelDisplayName(active.Model), 27, 104, 101, 13, 8, 400, dim, 0)

		d.label("MEDIAN", 140, 58, 100, 12, 8, 700, dim, 0)
		d.text(formatTPSRow(active.MedianTPS)+" t/s", 140, 72, 100, 28, 21, 400, "Cambria", ink, 0)
		d.label(fmt.Sprintf("%d turns · %s", active.Samples, active.Kind), 140, 104, 100, 13, 9, 400, dim, 0)

		d.label("FASTEST", 252, 58, 104, 12, 8, 700, dim, 0)
		if liveTPS.Fastest != nil {
			fast := liveTPS.Fastest
			d.text(formatTPSValue(fast.LastTPS)+" t/s", 252, 72, 104, 28, 21, 400, "Cambria", tokenProviderColor(fast.Provider), 0)
			d.providerIcon(fast.Provider, 252, 105)
			d.label(modelDisplayName(fast.Model), 264, 104, 96, 13, 8, 400, dim, 0)
		} else {
			d.text("—", 252, 72, 104, 28, 21, 400, "Cambria", dim, 0)
		}
		d.line(14, 124, width-28, 1, rule)

		// 2. Provider medians 3-column strip.
		y := 132
		d.label("PROVIDER MEDIAN", 14, y, 160, 14, 9, 700, dim, 0)
		d.label("RECENT TURNS", width-134, y, 120, 14, 9, 700, dim, 2)
		y += 17

		var maxProvTPS float64
		for _, p := range liveTPS.Providers {
			if p.MedianTPS > maxProvTPS {
				maxProvTPS = p.MedianTPS
			}
		}
		const pColW = 108
		pColX := []int{14, 131, 248}
		for i, p := range liveTPS.Providers {
			if i >= len(pColX) {
				break
			}
			px := pColX[i]
			accent := tokenProviderColor(p.Provider)
			nameC, valC := muted, ink
			valStr := "—"
			if p.MedianTPS > 0 {
				valStr = formatTPSRow(p.MedianTPS) + " t/s"
			} else {
				nameC, valC = dim, dim
			}
			d.providerIcon(p.Provider, px, y+2)
			d.label(tpsProviderName(p.Provider), px+14, y, pColW-16, 14, 9, 650, nameC, 0)
			d.label(valStr, px, y+16, pColW, 18, 13, 700, valC, 0)
			d.fill(px, y+36, pColW, 4, track)
			if maxProvTPS > 0 && p.MedianTPS > 0 {
				d.fill(px, y+36, max(2, int(math.Round(float64(pColW)*p.MedianTPS/maxProvTPS))), 4, accent)
			}
		}
		y += 47
		d.line(14, y, width-28, 1, rule)
		y += 8

		// 3. Recent models list (sorted by recency).
		d.label("RECENT MODELS", 14, y, 160, 14, 9, 700, dim, 0)
		d.label("LAST", 272, y, 42, 14, 9, 700, dim, 2)
		d.label("MED", 316, y, 40, 14, 9, 700, dim, 2)
		y += 17

		var maxModelTPS float64
		for _, m := range liveTPS.Models {
			if m.LastTPS > maxModelTPS {
				maxModelTPS = m.LastTPS
			}
		}

		availH := actionY - 12 - y
		rowH := 36
		maxVisible := max(1, availH/rowH)
		if len(liveTPS.Models) > maxVisible {
			maxVisible = max(1, (availH-16)/rowH)
		}
		shown := min(len(liveTPS.Models), maxVisible)
		for i := 0; i < shown; i++ {
			m := liveTPS.Models[i]
			accent := tokenProviderColor(m.Provider)
			d.line(14, y, width-28, 1, track)
			d.providerIcon(m.Provider, 14, y+5)
			d.label(modelDisplayName(m.Model), 29, y+4, 177, 15, 10, 500, ink, 0)
			meta := fmt.Sprintf("%s · %s · %d samples", tpsProviderName(m.Provider), m.Kind, m.Samples)
			if m.MedianTTFT >= 0 {
				meta = fmt.Sprintf("%s · %.1fs TTFT", tpsProviderName(m.Provider), m.MedianTTFT)
			}
			d.label(meta, 29, y+19, 177, 13, 8, 400, dim, 0)

			const mbX, mbW, mbH = 212, 56, 4
			midY := y + rowH/2
			d.fill(mbX, midY-2, mbW, mbH, track)
			if maxModelTPS > 0 && m.LastTPS > 0 {
				fillW := max(2, int(math.Round(float64(mbW)*m.LastTPS/maxModelTPS)))
				d.fill(mbX, midY-2, fillW, mbH, accent)
			}
			d.label(formatTPSRow(m.LastTPS), 272, midY-8, 42, 16, 11, 700, ink, 2)
			d.label(formatTPSRow(m.MedianTPS), 316, midY-8, 40, 16, 10, 400, muted, 2)
			y += rowH
		}
		if extra := len(liveTPS.Models) - shown; extra > 0 {
			d.label(fmt.Sprintf("+%d more models", extra), 14, y+3, width-28, 14, 9, 400, dim, 0)
		}
	}

	d.line(14, actionY-7, width-28, 2, ink)
	footer := fmt.Sprintf("%d models", len(liveTPS.Models))
	d.label(footer, 14, actionY-1, 82, 21, 10, 400, muted, 0)
	paintDashboardButtons(d, drawButtons)
}

func paintDashboardButtons(d painter, drawButtons bool) {
	if !drawButtons {
		return
	}
	tokens := "Tokens"
	if dashboardTokens {
		tokens = "Usage"
	}
	tps := "TPS"
	if dashboardTPS {
		tps = "Usage"
	}
	health := "Health"
	if dashboardHealth {
		health = "Usage"
	}
	d.button(tokens, 100, actionY, 52, 20, false, false)
	d.button(tps, 156, actionY, 44, 20, false, false)
	d.button(health, 204, actionY, 54, 20, false, false)
	refresh := "Refresh"
	if refreshing {
		refresh = "Refreshing…"
	}
	d.button(refresh, 262, actionY, 94, 20, true, refreshing)
}

func healthTime(value time.Time) string {
	if value.IsZero() {
		return "—"
	}
	return value.Local().Format("Jan 2 15:04")
}

func healthNext(value, now time.Time) string {
	if value.IsZero() {
		return "—"
	}
	remaining := value.Sub(now)
	if remaining <= 0 {
		return "Due now"
	}
	if remaining < time.Minute {
		return fmt.Sprintf("in %ds", max(1, int(remaining.Seconds())))
	}
	if remaining < time.Hour {
		return fmt.Sprintf("in %dm", int(remaining.Minutes())+1)
	}
	return value.Local().Format("Jan 2 15:04")
}
func paintUsagePulse(d painter) {
	const topY = 486
	const bandH = actionY - 7 - topY // 48px (486..534)
	dim := dimColor()

	d.line(14, topY, width-28, 1, rule)
	d.fill(1, topY+1, width-2, bandH-1, heroBandColor())
	d.line(248, topY+9, 1, bandH-18, track)

	// Left side: Live speed (active model + TPS) paired with Cache hit %.
	d.label("LIVE SPEED", 14, topY+7, 60, 12, 8, 700, dim, 0)
	if liveTPS.Available && len(liveTPS.Models) > 0 {
		active := liveTPS.Models[0]
		d.label(tpsProviderName(active.Provider), 76, topY+7, 72, 12, 8, 700, tokenProviderColor(active.Provider), 0)
	}
	if t, live, ok := cacheHitForDisplay(); ok {
		d.label(formatCachePct(t, live)+" cache", 154, topY+7, 86, 12, 9, 600, providerColor(1), 2)
	}
	if liveTPS.Available && len(liveTPS.Models) > 0 {
		active := liveTPS.Models[0]
		d.providerIcon(active.Provider, 14, topY+28)
		d.label(modelDisplayName(active.Model), 28, topY+23, 148, 16, 10, 400, muted, 0)
		d.label(formatTPSRow(active.LastTPS)+" t/s", 178, topY+22, 62, 18, 11, 700, ink, 2)
	} else {
		d.label("No recent turns", 14, topY+23, 226, 16, 10, 400, dim, 0)
	}

	// Right side: Month tokens standalone.
	d.label("MONTH TOKENS", 258, topY+7, 98, 12, 8, 700, dim, 0)
	if monthlyTokens.Available {
		var total int64
		for _, p := range monthlyTokens.Providers {
			total += p.Tokens
		}
		d.text(compactTokenCount(total), 258, topY+20, 98, 22, 18, 400, "Cambria", ink, 0)
	} else {
		d.text("—", 258, topY+20, 98, 22, 18, 400, "Cambria", dim, 0)
	}
}

func secondaryAntigravityRowName(key string) string {
	rest := strings.TrimPrefix(key, "Antigravity/")
	acct, sub, ok := strings.Cut(rest, "/")
	if !ok {
		return "Antigravity · " + rest
	}
	switch {
	case sub == "Gemini/Weekly":
		return "Antigravity (" + acct + ") · Weekly"
	case strings.HasPrefix(sub, "Gemini/"):
		return "Antigravity (" + acct + ") · " + strings.TrimPrefix(sub, "Gemini/")
	default:
		return "Antigravity (" + acct + ") · " + strings.ReplaceAll(sub, "/", " ")
	}
}

func paintOthers(d painter, now time.Time) {
	type otherRow struct {
		name  string
		key   string
		reset time.Time
	}
	var rows []otherRow
	seenKeys := make(map[string]bool, len(columns)+8)
	for _, c := range columns {
		seenKeys[c.Key] = true
	}
	for _, grp := range otherGroups {
		for _, period := range grp.Periods {
			key := grp.Prefix + period
			seenKeys[key] = true
			name := strings.ReplaceAll(period, "/", " · ")
			switch {
			case strings.HasPrefix(period, "Gemini/"):
				name = "Antigravity · Gemini " + strings.TrimPrefix(period, "Gemini/")
			case grp.Name != "Antigravity":
				name = grp.Name + " · " + name
			}
			rows = append(rows, otherRow{name: name, key: key, reset: data[key].Reset})
		}
	}
	var extraKeys []string
	for key := range data {
		if strings.HasPrefix(key, "Antigravity/") && !seenKeys[key] {
			extraKeys = append(extraKeys, key)
		}
	}
	sort.Strings(extraKeys)
	for _, key := range extraKeys {
		rows = append(rows, otherRow{name: secondaryAntigravityRowName(key), key: key, reset: data[key].Reset})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		ri, rj := rows[i].reset, rows[j].reset
		if ri.IsZero() != rj.IsZero() {
			return !ri.IsZero()
		}
		if ri.IsZero() {
			return false
		}
		return ri.Before(rj)
	})

	resetsSoon := func(t time.Time) bool {
		if t.IsZero() {
			return false
		}
		delta := t.Sub(now)
		return delta >= -time.Minute && delta <= 24*time.Hour
	}
	var soon, later []otherRow
	for _, row := range rows {
		if resetsSoon(row.reset) {
			soon = append(soon, row)
		} else {
			later = append(later, row)
		}
	}

	const (
		othersTopY    = 248
		othersBottomY = 486
		moreLineH     = 16
	)
	dim := dimColor()
	y := othersTopY
	todayRowH, laterRowH := 31, 27
	if len(rows) > 6 {
		todayRowH, laterRowH = 27, 24
	}
	if len(rows) > 7 {
		headerH := 0
		if len(soon) > 0 {
			headerH += 17
		}
		if len(later) > 0 {
			if len(soon) > 0 {
				headerH += 12
			}
			headerH += 17
		}
		fitH := max(18, (484-y-headerH)/len(rows))
		todayRowH, laterRowH = min(27, fitH), min(24, fitH)
	}
	totalHeight := func(nSoon, nLater int) int {
		h := 0
		if nSoon > 0 {
			h += 17 + nSoon*todayRowH
		}
		if nLater > 0 {
			if nSoon > 0 {
				h += 12
			}
			h += 17 + nLater*laterRowH
		}
		return h
	}
	maxSoon, maxLater := len(soon), len(later)
	if y+totalHeight(maxSoon, maxLater) > othersBottomY {
		budget := othersBottomY - moreLineH - y
		maxSoon, maxLater = 0, 0
		if len(soon) > 0 && budget >= 17+todayRowH {
			maxSoon = min(len(soon), (budget-17)/todayRowH)
			budget -= 17 + maxSoon*todayRowH
		}
		if maxSoon == len(soon) && len(later) > 0 {
			gap := 0
			if maxSoon > 0 {
				gap = 12
			}
			if budget >= gap+17+laterRowH {
				maxLater = min(len(later), (budget-gap-17)/laterRowH)
			}
		}
	}
	hidden := (len(soon) - maxSoon) + (len(later) - maxLater)

	drawRows := func(label string, bucket []otherRow, clockTime bool) {
		if len(bucket) == 0 {
			return
		}
		rowH := todayRowH
		headColor := muted
		if !clockTime {
			rowH = laterRowH
			headColor = dim
		}
		d.label(label, 14, y, width-28, 15, 9, 700, headColor, 0)
		y += 17
		for _, row := range bucket {
			d.line(14, y, width-28, 1, track)
			q, ok := data[row.key]
			clock := "—"
			if !row.reset.IsZero() {
				if clockTime {
					clock = row.reset.Local().Format("3:04 PM")
				} else {
					clock = row.reset.Local().Format("Jan 2")
				}
			}
			midY := y + rowH/2
			if clockTime {
				textH := min(20, rowH)
				textY := midY - textH/2
				clockColor, clockWeight := dim, 400
				if !row.reset.IsZero() {
					clockColor, clockWeight = ink, 600
				}
				d.label(clock, 14, textY, 56, textH, 11, clockWeight, clockColor, 0)
				d.label(row.name, 76, textY, 144, textH, 11, 400, ink, 0)
				d.plainMeter(q, ok, 224, midY-3, 86, 6, muted, track)
				d.label(percent(q, ok), width-56, textY, 42, textH, 12, 650, ink, 2)
			} else {
				textH := min(18, rowH)
				textY := midY - textH/2
				d.label(clock, 14, textY, 56, textH, 10, 400, dim, 0)
				d.label(row.name, 76, textY, 144, textH, 10, 400, muted, 0)
				d.plainMeter(q, ok, 224, midY-2, 86, 4, dim, track)
				d.label(percent(q, ok), width-56, textY, 42, textH, 10, 400, muted, 2)
			}
			y += rowH
		}
	}
	drawRows("NEXT RESETS", soon[:maxSoon], true)
	if maxLater > 0 {
		if maxSoon > 0 {
			y += 12
		}
		drawRows("LATER", later[:maxLater], false)
	}
	if hidden > 0 {
		d.label(fmt.Sprintf("+%d more", hidden), 14, y+2, width-28, 14, 9, 400, dim, 0)
	}
}
func paintHover(d painter, now time.Time) {
	unlock := lockTokenSnapshots()
	defer unlock()
	d.fill(0, 0, hoverWidth, hoverHeight, rule)
	d.fill(1, 1, hoverWidth-2, hoverHeight-2, paper)
	dim := dimColor()

	// 1. Elevated 3-column priority hero band (y = 1..128).
	d.fill(1, 1, hoverWidth-2, 127, heroBandColor())
	const hColW = 112
	for i, c := range columns {
		x := 12 + i*(hColW+12)
		accent := providerColor(i)
		q, ok := data[c.Key]

		d.fill(x, 10, 20, 2, accent)
		d.label(c.Name, x, 14, hColW, 17, 13, 700, ink, 0)
		d.label(strings.ToUpper(c.Period), x, 31, hColW, 14, 11, 400, dim, 0)
		d.text(percent(q, ok), x, 46, hColW, 29, 26, 400, "Cambria", accent, 0)
		d.meter(q, ok, x, 78, hColW, 6, accent, track, ink, now)

		if budget, yes := q.allowance(now); yes {
			paceText, paceFg, paceBg := paceBadgeColors(q.Left, budget)
			d.fill(x, 90, hColW-2, 18, paceBg)
			d.label(paceText, x+4, 90, hColW-10, 18, 12, 700, paceFg, 0)
			leftToday := percentText(budget.leftToday(q.Left)) + "% today"
			d.label(leftToday, x, 110, hColW, 16, 11, 400, dim, 0)
		} else {
			d.label("—", x, 90, hColW, 18, 12, 400, dim, 0)
		}
	}
	d.line(12, 128, hoverWidth-24, 1, rule)

	// 2. Short 5h windows (y = 138..278).
	type hoverShort struct {
		label    string
		key      string
		provider int
	}
	shortRows := []hoverShort{
		{"Codex · 5h", "Codex/5h", 0},
		{"OpenCode · 5h", "OpenCode Go/5h", 1},
		{"Gemini · 5h", "Antigravity/Gemini/5h", 2},
	}
	y := 138
	d.label("5H WINDOWS", 12, y, 140, 16, 11, 700, dim, 0)
	d.label("RESETS", 144, y, 67, 16, 11, 700, dim, 2)
	y += 20
	const sRowH = 40
	for _, r := range shortRows {
		q, ok := data[r.key]
		d.line(12, y, hoverWidth-24, 1, track)
		midY := y + sRowH/2
		d.fill(12, midY-2, 4, 4, providerColor(r.provider))
		d.label(r.label, 20, midY-9, 122, 18, 13, 400, ink, 0)
		resetTxt := "—"
		if !q.Reset.IsZero() {
			if delta := q.Reset.Sub(now); delta >= -time.Minute && delta <= 24*time.Hour {
				resetTxt = q.Reset.Local().Format("3:04 PM")
			} else {
				resetTxt = q.Reset.Local().Format("Jan 2")
			}
		}
		d.label(resetTxt, 144, midY-9, 67, 18, 12, 400, dim, 2)
		d.plainMeter(q, ok, 219, midY-2, 103, 5, muted, track)
		d.label(percent(q, ok), 328, midY-9, 44, 18, 13, 650, ink, 2)
		y += sRowH
	}

	// 3. Compact live speed + cache & monthly tokens strip (y = 288..344).
	const pulseY = 288
	const pulseH = 344 - pulseY
	d.line(12, pulseY, hoverWidth-24, 1, rule)
	d.fill(1, pulseY+1, hoverWidth-2, pulseH-1, heroBandColor())
	d.line(258, pulseY+8, 1, pulseH-16, track)

	d.label("LIVE SPEED", 12, pulseY+7, 66, 16, 10, 700, dim, 0)
	if liveTPS.Available && len(liveTPS.Models) > 0 {
		active := liveTPS.Models[0]
		d.label(tpsProviderName(active.Provider), 80, pulseY+7, 70, 16, 9, 650, tokenProviderColor(active.Provider), 0)
	}
	if t, live, ok := cacheHitForDisplay(); ok {
		d.label(formatCachePct(t, live)+" cache", 158, pulseY+7, 92, 16, 9, 600, providerColor(1), 2)
	}
	if liveTPS.Available && len(liveTPS.Models) > 0 {
		active := liveTPS.Models[0]
		d.providerIcon(active.Provider, 12, pulseY+28)
		d.label(modelDisplayName(active.Model), 27, pulseY+26, 145, 20, 12, 400, muted, 0)
		d.label(formatTPSRow(active.LastTPS)+" t/s", 172, pulseY+26, 78, 20, 13, 700, ink, 2)
	} else {
		d.label("No recent turns", 12, pulseY+26, 238, 20, 12, 400, dim, 0)
	}

	d.label("MONTH", 266, pulseY+7, 100, 16, 11, 700, dim, 0)
	if monthlyTokens.Available {
		var total int64
		for _, p := range monthlyTokens.Providers {
			total += p.Tokens
		}
		d.text(compactTokenCount(total), 266, pulseY+24, 106, 24, 19, 400, "Cambria", ink, 0)
	} else {
		d.text("—", 266, pulseY+24, 106, 24, 19, 400, "Cambria", dim, 0)
	}

	// 4. Footer (y = 344..376).
	d.line(12, 344, hoverWidth-24, 2, ink)
	if snapshot := t3SnapshotLabel(); snapshot != "" {
		d.label(statusDeep(), 12, 350, 186, 20, 13, 600, deepSeekInk(), 0)
		d.label(snapshot, 202, 350, 170, 20, 12, 400, dim, 2)
	} else {
		d.label(statusDeep(), 12, 350, hoverWidth-24, 20, 13, 600, deepSeekInk(), 0)
	}
}
