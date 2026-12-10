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
	hoverWidth  = 306
	hoverHeight = 356
)

var (
	dashboardHealth  bool
	dashboardHistory bool
)

func (d painter) label(s string, x, y, ww, hh, size, weight int, c color, align uintptr) {
	d.text(s, x, y, ww, hh, size, weight, "Segoe UI Variable Text", c, align)
}
func (d painter) line(x, y, ww, hh int, c color) { d.fill(x, y, ww, hh, c) }
func (d painter) meter(q quota, ok bool, x, y, ww, hh int, c, bg, mark color, now time.Time) {
	d.fill(x, y, ww, hh, bg)
	if !ok {
		return
	}
	d.fill(x, y, int(math.Round(float64(ww)*limit(q.Left)/100)), hh, c)
	if budget, yes := q.allowance(now); yes {
		at := x + int(math.Round(float64(ww-1)*budget.afterToday/100))
		d.fill(at-1, y-2, 4, hh+4, bg)
		d.fill(at, y-2, 2, hh+4, mark)
	}
}
func (d painter) button(name string, x, y, ww, hh int, primary bool) {
	bg, fg := paper, ink
	if primary {
		bg, fg = ink, paper
	}
	d.fill(x, y, ww, hh, rule)
	d.fill(x+1, y+1, ww-2, hh-2, bg)
	d.label(name, x+4, y, ww-8, hh, 11, 600, fg, 1)
}
func percent(q quota, ok bool) string {
	if !ok {
		return "—"
	}
	return fmt.Sprintf("%.0f%%", q.Left)
}
func statusDeep() string {
	if alertPeriod != "" {
		return "DeepSeek " + strings.ToLower(alertPeriod) + " in " + remainingPeriod
	}
	if remainingPeriod != "" {
		return "DeepSeek " + strings.ToLower(period) + " · " + remainingPeriod
	}
	return "DeepSeek " + strings.ToLower(period)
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
var hoverGroups = []quotaGroup{
	{"Codex", "Codex/", []string{"5h", "Weekly"}},
	{"OpenCode Go", "OpenCode Go/", []string{"5h", "Weekly", "Monthly"}},
	{"Antigravity Gemini", "Antigravity/Gemini/", []string{"5h", "Weekly"}},
}

func activeFocus(k string) bool {
	for _, c := range columns {
		if c.Key == k {
			return true
		}
	}
	return false
}

// Pace verdict colors, uniform across providers:
// blue = on pace, green = under pace (banking quota), red = over pace.
func pacePresentation(left float64, budget dailyAllowance) (string, color) {
	carryover, excess := budget.variance(left)
	switch {
	case excess > 1e-9:
		if excess < 0.1 {
			return "<0.1% over pace", over
		}
		return fmt.Sprintf("%.1f%% over pace", excess), over
	case carryover > 1e-9:
		if carryover < 0.1 {
			return "<0.1% under pace", under
		}
		return fmt.Sprintf("%.1f%% under pace", carryover), under
	default:
		return "On pace", onPaceColor()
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

func paintDashboard(d painter, now time.Time, drawButtons bool) {
	if dashboardHealth {
		paintHealthPanel(d, now, drawButtons)
		return
	}
	if dashboardHistory {
		paintHistoryPanel(d, now, drawButtons)
		return
	}
	d.fill(0, 0, width, height, rule)
	d.fill(1, 1, width-2, height-2, paper)
	d.text("Usage limits", 13, 9, 135, 25, 20, 700, "Cambria", ink, 0)

	d.label(statusDeep(), 152, 10, width-165, 24, 11, 600, deepSeekInk(), 2)
	d.line(13, 39, width-26, 2, ink)
	for i, c := range columns {
		x := 14 + (width-25)/3*i
		if i > 0 {
			d.line(x-6, 48, 1, 166, rule)
		}
		d.label(c.Name, x, 48, 105, 17, 13, 700, muted, 0)
		d.label(c.Period, x, 65, 105, 15, 11, 400, muted, 0)
		q, ok := data[c.Key]
		paceText := ""
		pc := ink
		if budget, yes := q.allowance(now); yes {
			paceText, pc = pacePresentation(q.Left, budget)
			leftLabel := "left today"
			if !q.CheckedAt.IsZero() {
				leftLabel = "at check"
			}
			d.label(leftLabel, x+58, 153, 47, 19, 10, 400, muted, 0)
			d.label(fmt.Sprintf("%.1f%%", max(0, q.Left-budget.afterToday)), x, 150, 58, 22, 18, 700, ink, 0)
			d.label(fmt.Sprintf("Daily %.1f%%", budget.perDay), x, 200, 105, 15, 10, 400, muted, 0)
		}
		if forecast, yes := forecastUsage(c.Key, q, now); yes {
			projectionColor := under
			if forecast.BeforeReset {
				projectionColor = over
			}
			d.label(compactProjection(forecast, now), x, 209, 105, 11, 9, 650, projectionColor, 0)
		}
		number := "—"
		if ok {
			number = fmt.Sprintf("%.0f", q.Left)
		}
		d.text(number, x, 80, 79, 42, 30, 400, "Cambria", pc, 0)
		if ok {
			d.percentSign(number, x, 80, pc)
		}
		d.meter(q, ok, x, 123, 107, 10, pc, track, ink, now)
		d.label(paceText, x, 135, 105, 16, 12, 650, pc, 0)
		if !q.Reset.IsZero() {
			r := q.Reset.Local()
			d.label("Resets "+r.Format("Jan 2"), x, 171, 105, 14, 10, 400, muted, 0)
			d.label(r.Format("3:04 PM"), x, 185, 105, 14, 11, 500, muted, 0)
		}
	}
	d.line(13, 222, width-26, 1, rule)
	paintOthers(d, now)
	d.line(13, actionY-7, width-26, 2, ink)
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
		d.label(summary, 14, actionY-1, 83, 21, 11, 400, muted, 0)
	default:
		d.label(summary, 14, actionY-5, 83, 13, 10, 400, muted, 0)
		d.label("T3 "+strings.TrimPrefix(snapshot, "T3 as of "), 14, actionY+8, 83, 13, 10, 400, muted, 0)
	}
	paintDashboardButtons(d, drawButtons)
}

func paintHealthPanel(d painter, now time.Time, drawButtons bool) {
	d.fill(0, 0, width, height, rule)
	d.fill(1, 1, width-2, height-2, paper)
	d.text("Provider health", 13, 9, 200, 25, 20, 700, "Cambria", ink, 0)
	d.label("Live checks, snapshots, and retries", 13, 32, width-26, 15, 10, 400, muted, 0)
	d.line(13, 50, width-26, 2, ink)

	y := 60
	for i, provider := range providers {
		health := providerStatus[i]
		status, statusColor := "Not checked", muted
		switch {
		case health.Checking:
			status, statusColor = "Checking…", onPaceColor()
		case health.LastError != "":
			status, statusColor = "Unavailable", over
		case health.Source != "":
			status, statusColor = health.Source, under
		}
		d.label(provider.name, 14, y, 225, 20, 14, 700, ink, 0)
		d.label(status, 250, y, 105, 20, 11, 650, statusColor, 2)
		d.label("Last attempt", 14, y+25, 92, 13, 10, 400, muted, 0)
		d.label(healthTime(health.LastAttempt), 99, y+25, 105, 13, 10, 500, ink, 0)
		d.label("Last success", 213, y+25, 88, 13, 10, 400, muted, 0)
		d.label(healthTime(health.LastSuccess), 295, y+25, 60, 13, 10, 500, ink, 2)
		d.label("Next attempt", 14, y+45, 92, 13, 10, 400, muted, 0)
		d.label(healthNext(health.NextAttempt, now), 99, y+45, 120, 13, 10, 500, ink, 0)
		result := health.LastError
		resultColor := muted
		if result == "" {
			if health.LastSuccess.IsZero() {
				result = "No successful check recorded"
			} else {
				result = "No error recorded"
			}
		} else {
			resultColor = over
		}
		d.label("Latest result", 14, y+67, 84, 13, 10, 400, muted, 0)
		d.label(result, 99, y+67, 256, 32, 10, 500, resultColor, 0)
		if i < len(providers)-1 {
			d.line(14, y+112, width-29, 1, rule)
		}
		y += 123
	}

	d.line(13, actionY-7, width-26, 2, ink)
	footer := compactProviderHealthSummary()
	if refreshing {
		footer = "Checking…"
	}
	d.label(footer, 14, actionY-1, 83, 21, 10, 400, muted, 0)
	paintDashboardButtons(d, drawButtons)
}

func paintHistoryPanel(d painter, now time.Time, drawButtons bool) {
	d.fill(0, 0, width, height, rule)
	d.fill(1, 1, width-2, height-2, paper)
	d.text("Usage history", 13, 9, 200, 25, 20, 700, "Cambria", ink, 0)
	d.label("Consumption rate and projected depletion", 13, 32, width-26, 15, 10, 400, muted, 0)
	d.line(13, 50, width-26, 2, ink)

	keys := historyKeys()
	if len(keys) == 0 {
		d.label("History starts after the first successful usage check.", 14, 66, width-28, 20, 11, 400, muted, 0)
	} else {
		compactRows := len(keys) > 9
		rowHeight := min(54, max(42, (actionY-65)/len(keys)))
		y := 57
		for i, key := range keys {
			quota := data[key]
			forecast, hasForecast := forecastUsage(key, quota, now)
			nameWidth := 245
			sparkY, projectionY := y+17, y+31
			if compactRows {
				nameWidth = 185
				sparkY, projectionY = y+13, y+24
			}
			d.label(humanQuotaName(key), 14, y, nameWidth, 18, 12, 650, ink, 0)
			d.label(percent(quota, true), 300, y, 54, 18, 12, 650, ink, 2)
			paintSparkline(d, usageHistory[key].Samples, 205, sparkY, 149, 9, ink, track, forecast, hasForecast)
			projection := "Collecting burn data"
			projectionColor := muted
			if hasForecast {
				projection = formatProjection(forecast, quota)
				projectionColor = under
				if forecast.BeforeReset {
					projectionColor = over
				}
			} else if len(usageHistory[key].Samples) == 0 {
				projection = "Waiting for the next successful check"
			}
			d.label(projection, 14, projectionY, 340, 15, 10, 500, projectionColor, 0)
			if i < len(keys)-1 {
				d.line(14, y+rowHeight-4, width-29, 1, rule)
			}
			y += rowHeight
		}
	}

	d.line(13, actionY-7, width-26, 2, ink)
	footer := fmt.Sprintf("%d samples", historySampleCount())
	d.label(footer, 14, actionY-1, 83, 21, 10, 400, muted, 0)
	paintDashboardButtons(d, drawButtons)
}

func paintDashboardButtons(d painter, drawButtons bool) {
	if !drawButtons {
		return
	}
	history := "History"
	if dashboardHistory {
		history = "Usage"
	}
	health := "Health"
	if dashboardHealth {
		health = "Usage"
	}
	d.button(history, 100, actionY, 54, 20, false)
	d.button(health, 157, actionY, 64, 20, false)
	refresh := "Refresh"
	if refreshing {
		refresh = "Refreshing…"
	}
	d.button(refresh, width-143, actionY, 73, 20, true)
	d.button("Hide", width-63, actionY, 50, 20, false)
}

func historyKeys() []string {
	seen := map[string]bool{}
	keys := make([]string, 0, len(data))
	for _, column := range columns {
		if _, ok := data[column.Key]; ok && !seen[column.Key] {
			keys = append(keys, column.Key)
			seen[column.Key] = true
		}
	}
	remaining := make([]string, 0, len(data))
	for key := range data {
		if !seen[key] {
			remaining = append(remaining, key)
		}
	}
	sort.Strings(remaining)
	return append(keys, remaining...)
}

func historySampleCount() int {
	total := 0
	for _, series := range usageHistory {
		total += len(series.Samples)
	}
	return total
}

func paintSparkline(d painter, samples []usagePoint, x, y, ww, hh int, fg, bg color, forecast usageForecast, hasForecast bool) {
	d.fill(x, y, ww, hh, bg)
	if len(samples) < 2 {
		return
	}
	start := 0
	if len(samples) > 72 {
		start = len(samples) - 72
	}
	points := samples[start:]
	if hasForecast && forecast.BeforeReset {
		fg = over
	}
	barWidth := max(1, ww/len(points))
	for i, point := range points {
		barHeight := max(1, int(math.Round(float64(hh-2)*limit(point.Left)/100)))
		d.fill(x+i*ww/len(points), y+hh-1-barHeight, barWidth, barHeight, fg)
	}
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
func paintOthers(d painter, now time.Time) {
	y := 232
	for i, grp := range otherGroups {
		if i > 0 {
			d.line(14, y, width-29, 1, rule)
			y += 9
		}
		d.label(grp.Name, 14, y, 305, 17, 12, 700, muted, 0)
		y += 19
		for _, period := range grp.Periods {
			key := grp.Prefix + period
			q, ok := data[key]
			short := strings.HasSuffix(period, "5h")
			barC := ink
			if !short {
				if budget, yes := q.allowance(now); yes {
					_, barC = pacePresentation(q.Left, budget)
				}
			}
			name := strings.ReplaceAll(period, "/", " · ")
			barX := 153
			d.label(name, 14, y, barX-19, 20, 12, 400, ink, 0)
			barWidth := width - 76 - barX
			d.meter(q, ok, barX, y+6, barWidth, 8, barC, track, ink, now)
			d.label(percent(q, ok), width-69, y, 54, 20, 12, 650, ink, 2)
			sub := y + 19
			if short {
				if !q.Reset.IsZero() {
					d.label("Resets "+q.Reset.Local().Format("3:04 PM"), width-174, sub, 160, 14, 11, 500, muted, 2)
				}
				y += 35
				continue
			}
			if ok {
				if budget, yes := q.allowance(now); yes {
					text, pc := pacePresentation(q.Left, budget)
					d.label(text, 14, sub, 150, 14, 11, 700, pc, 0)
				}
				if !q.Reset.IsZero() {
					d.label(q.Reset.Local().Format("Jan 2 3:04 PM"), width-174, sub, 160, 14, 11, 500, muted, 2)
				}
			}
			y += 35
		}
	}
}
func paintHover(d painter, now time.Time) {
	d.fill(0, 0, hoverWidth, hoverHeight, rule)
	d.fill(1, 1, hoverWidth-2, hoverHeight-2, paper)
	y := 8
	for i, grp := range hoverGroups {
		if i > 0 {
			d.line(12, y, 282, 1, rule)
			y += 5
		}
		d.text(grp.Name, 12, y, 282, 21, 15, 700, "Cambria", ink, 0)
		y += 23
		for _, period := range grp.Periods {
			key := grp.Prefix + period
			q, ok := data[key]
			pc, barH := ink, 8
			if activeFocus(key) {
				barH = 10
				if budget, yes := q.allowance(now); yes {
					_, pc = pacePresentation(q.Left, budget)
				}
			}
			d.label(period, 12, y, 67, 19, 11, 400, ink, 0)
			value := percent(q, ok)
			if ok {
				value += " left"
			}
			d.label(value, 80, y, 67, 19, 11, 400, pc, 0)
			if !q.Reset.IsZero() {
				d.label("Resets "+q.Reset.Local().Format("Jan 2 3:04 PM"), 150, y, 144, 19, 10, 400, muted, 2)
			}
			d.meter(q, ok, 12, y+20, 282, barH, pc, track, ink, now)
			y += 31
		}
		y += 4
	}
	d.line(12, 326, 282, 2, ink)

	if snapshot := t3SnapshotLabel(); snapshot != "" {
		d.label(statusDeep(), 12, 332, 145, 18, 11, 600, deepSeekInk(), 0)
		d.label(snapshot, 157, 332, 137, 18, 10, 400, muted, 2)
	} else {
		d.label(statusDeep(), 12, 332, 282, 18, 11, 600, deepSeekInk(), 0)
	}
}
