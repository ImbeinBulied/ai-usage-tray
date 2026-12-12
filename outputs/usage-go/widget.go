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
	dashboardHealth bool
	dashboardTokens bool
)

// Provider accents for the priority matrix. They stay subdued in light themes.
func providerColor(i int) color {
	if darkTheme {
		switch i {
		case 0:
			return rgb(143, 184, 221)
		case 1:
			return rgb(143, 208, 168)
		default:
			return rgb(201, 169, 232)
		}
	}
	switch i {
	case 0:
		return rgb(39, 84, 137)
	case 1:
		return rgb(39, 101, 59)
	default:
		return rgb(94, 54, 130)
	}
}

func heroBandColor() color {
	if darkTheme {
		return rgb(39, 42, 43)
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
			return text, rgb(224, 145, 130), rgb(62, 46, 44)
		}
		return text, fg, rgb(242, 224, 214)
	case carryover > 1e-9:
		if darkTheme {
			return text, fg, rgb(43, 55, 46)
		}
		return text, fg, rgb(225, 237, 224)
	default:
		if darkTheme {
			return text, fg, rgb(44, 53, 62)
		}
		return text, fg, rgb(224, 233, 240)
	}
}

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

// compactPacePresentation returns a concise pace label that fits inside a
// narrow matrix column without truncation (the row header already says "Pace").
func compactPacePresentation(left float64, budget dailyAllowance) (string, color) {
	carryover, excess := budget.variance(left)
	switch {
	case excess > 1e-9:
		if excess < 0.1 {
			return "<0.1% over", over
		}
		return fmt.Sprintf("%.1f%% over", excess), over
	case carryover > 1e-9:
		if carryover < 0.1 {
			return "<0.1% under", under
		}
		return fmt.Sprintf("%.1f%% under", carryover), under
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
			leftText = fmt.Sprintf("%.1f%%", max(0, q.Left-budget.afterToday))
			hasPace = true
		}
		number := "—"
		if ok {
			number = fmt.Sprintf("%.0f", q.Left)
		}
		d.text(number, x, 83, colW, 38, 30, 400, "Cambria", accent, 0)
		if ok {
			d.percentSign(number, x, 83, accent)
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

func paintDashboard(d painter, now time.Time, drawButtons bool) {
	if dashboardHealth {
		paintHealthPanel(d, now, drawButtons)
		return
	}
	if dashboardTokens {
		paintTokensPanel(d, now, drawButtons)
		return
	}
	d.fill(0, 0, width, height, rule)
	d.fill(1, 1, width-2, height-2, paper)
	d.text("Usage limits", 14, 9, 135, 25, 20, 700, "Cambria", ink, 0)

	d.label(statusDeep(), 152, 10, width-166, 24, 11, 600, deepSeekInk(), 2)
	d.line(14, 40, width-28, 2, ink)
	paintPriorityMatrix(d, now)
	d.line(14, 240, width-28, 1, rule)
	paintOthers(d, now)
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
		d.label(summary, 14, actionY-1, 137, 21, 11, 400, muted, 0)
	default:
		d.label(summary, 14, actionY-5, 137, 13, 10, 400, muted, 0)
		d.label("T3 "+strings.TrimPrefix(snapshot, "T3 as of "), 14, actionY+8, 137, 13, 10, 400, muted, 0)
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
	d.label(footer, 14, actionY-1, 137, 21, 10, 400, muted, 0)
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

func paintTokensPanel(d painter, now time.Time, drawButtons bool) {
	d.fill(0, 0, width, height, rule)
	d.fill(1, 1, width-2, height-2, paper)
	dim := dimColor()
	d.text("Monthly tokens", 14, 9, 200, 25, 20, 700, "Cambria", ink, 0)
	subtitle := "Token usage by provider and model"
	if monthlyTokens.Available {
		subtitle = monthlyTokens.Month.Format("Jan 2006") + " · local T3 usage cache"
		if !monthlyTokens.ReadAt.IsZero() {
			subtitle += " · scan " + monthlyTokens.ReadAt.Local().Format("15:04")
		}
	}
	d.label(subtitle, 14, 33, width-28, 14, 9, 400, dim, 0)
	d.line(14, 50, width-28, 2, ink)

	if !monthlyTokens.Available {
		d.fill(1, 52, width-2, 75, heroBandColor())
		d.label("TOTAL THIS MONTH", 14, 60, width-28, 14, 9, 700, dim, 0)
		d.label("No monthly token summary found.", 14, 78, width-28, 20, 12, 650, ink, 0)
		d.label("Open T3 usage once to build its local token cache.", 14, 100, width-28, 18, 10, 400, muted, 0)
		d.line(14, 127, width-28, 1, rule)
	} else {
		var totalTokens, maxModelTokens int64
		for _, p := range monthlyTokens.Providers {
			totalTokens += p.Tokens
			for _, m := range p.Models {
				if m.Tokens > maxModelTokens {
					maxModelTokens = m.Tokens
				}
			}
		}

		// Elevated hero band: grand total + provider share legend + segmented bar.
		bandBg := heroBandColor()
		d.fill(1, 52, width-2, 81, bandBg)
		d.label("TOTAL THIS MONTH", 14, 58, 140, 14, 9, 700, dim, 0)
		d.text(compactTokenCount(totalTokens), 14, 72, 155, 36, 30, 400, "Cambria", ink, 0)

		// Compact right-hand provider share breakdown inside the hero band.
		ly := 59
		for _, p := range monthlyTokens.Providers {
			accent := tokenProviderColor(p.Provider)
			share := "0%"
			if totalTokens > 0 && p.Tokens > 0 {
				pct := float64(p.Tokens) * 100 / float64(totalTokens)
				if pct < 1 {
					share = "<1%"
				} else {
					share = fmt.Sprintf("%.0f%%", math.Round(pct))
				}
			}
			labelC := muted
			valC := ink
			if p.Tokens == 0 {
				labelC = dim
				valC = dim
			}
			d.fill(204, ly+5, 5, 5, accent)
			d.label(tokenProviderName(p.Provider), 214, ly, 92, 15, 10, 600, labelC, 0)
			d.label(share, 310, ly, 46, 15, 10, 650, valC, 2)
			ly += 16
		}

		// Segmented proportional bar across all providers.
		const barX, barY, barW, barH = 14, 117, width - 28, 7
		d.fill(barX, barY, barW, barH, track)
		if totalTokens > 0 {
			cx := barX
			drawn := 0
			for _, p := range monthlyTokens.Providers {
				if p.Tokens <= 0 {
					continue
				}
				segW := int(math.Round(float64(barW) * float64(p.Tokens) / float64(totalTokens)))
				if segW < 3 {
					segW = 3
				}
				if drawn > 0 && cx+2 < barX+barW {
					d.fill(cx, barY, 2, barH, bandBg)
					cx += 2
				}
				if cx+segW > barX+barW {
					segW = barX + barW - cx
				}
				if segW > 0 {
					d.fill(cx, barY, segW, barH, tokenProviderColor(p.Provider))
					cx += segW
					drawn++
				}
			}
		}
		d.line(14, 133, width-28, 1, rule)

		// Provider and model breakdown rows.
		rows := tokenPanelRows()
		availH := actionY - 12 - 144
		headerCount, modelCount := 0, 0
		for _, r := range rows {
			if r.Header {
				headerCount++
			} else {
				modelCount++
			}
		}
		headerH, modelH, gapH := 26, 24, 10
		needed := headerCount*headerH + modelCount*modelH + max(0, headerCount-1)*gapH
		if needed > availH && len(rows) > 0 {
			scale := float64(availH) / float64(needed)
			headerH = max(18, int(float64(headerH)*scale))
			modelH = max(16, int(float64(modelH)*scale))
			gapH = max(4, int(float64(gapH)*scale))
		}

		y := 142
		for i, row := range rows {
			accent := tokenProviderColor(row.Provider)
			if row.Header {
				if i > 0 {
					y += gapH
					d.line(14, y-gapH/2, width-28, 1, track)
				}
				midY := y + headerH/2
				nameC, valC := ink, ink
				if row.Tokens == 0 {
					nameC, valC = dim, dim
				}
				d.fill(14, midY-6, 3, 12, accent)
				d.label(row.Name, 22, midY-9, 240, 18, 12, 700, nameC, 0)
				d.label(compactTokenCount(row.Tokens), 270, midY-9, 86, 18, 12, 700, valC, 2)
				y += headerH
			} else {
				midY := y + modelH/2
				d.label(row.Name, 24, midY-8, 186, 16, 10, 400, muted, 0)
				// Mini proportional bar relative to largest model.
				const mbX, mbW, mbH = 216, 68, 4
				d.fill(mbX, midY-2, mbW, mbH, track)
				if maxModelTokens > 0 && row.Tokens > 0 {
					fillW := max(2, int(math.Round(float64(mbW)*float64(row.Tokens)/float64(maxModelTokens))))
					d.fill(mbX, midY-2, fillW, mbH, accent)
				}
				d.label(compactTokenCount(row.Tokens), 288, midY-8, 68, 16, 10, 600, ink, 2)
				y += modelH
			}
		}
	}

	d.line(14, actionY-7, width-28, 2, ink)
	footer := fmt.Sprintf("%d models", tokenModelCount())
	d.label(footer, 14, actionY-1, 82, 21, 10, 400, muted, 0)
	paintDashboardButtons(d, drawButtons)
}

type tokenPanelRow struct {
	Provider string
	Name     string
	Tokens   int64
	Header   bool
}

func tokenPanelRows() []tokenPanelRow {
	rows := make([]tokenPanelRow, 0)
	for _, provider := range monthlyTokens.Providers {
		rows = append(rows, tokenPanelRow{
			Provider: provider.Provider,
			Name:     tokenProviderName(provider.Provider),
			Tokens:   provider.Tokens,
			Header:   true,
		})
		for _, model := range provider.Models {
			rows = append(rows, tokenPanelRow{
				Provider: provider.Provider,
				Name:     model.Model,
				Tokens:   model.Tokens,
			})
		}
	}
	return rows
}

func tokenModelCount() int {
	total := 0
	for _, provider := range monthlyTokens.Providers {
		total += len(provider.Models)
	}
	return total
}

func paintDashboardButtons(d painter, drawButtons bool) {
	if !drawButtons {
		return
	}
	tokens := "Tokens"
	if dashboardTokens {
		tokens = "Usage"
	}
	health := "Health"
	if dashboardHealth {
		health = "Usage"
	}
	d.button(tokens, 100, actionY, 54, 20, false)
	d.button(health, 157, actionY, 64, 20, false)
	refresh := "Refresh"
	if refreshing {
		refresh = "Refreshing…"
	}
	d.button(refresh, width-143, actionY, 130, 20, true)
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
	type otherRow struct {
		name  string
		key   string
		reset time.Time
	}
	var rows []otherRow
	for _, grp := range otherGroups {
		for _, period := range grp.Periods {
			key := grp.Prefix + period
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

	resetsToday := func(t time.Time) bool {
		if t.IsZero() {
			return false
		}
		r, n := t.Local(), now.Local()
		return r.Year() == n.Year() && r.YearDay() == n.YearDay()
	}
	var soon, later []otherRow
	for _, row := range rows {
		if resetsToday(row.reset) {
			soon = append(soon, row)
		} else {
			later = append(later, row)
		}
	}

	dim := dimColor()
	y := 250
	todayRowH, laterRowH := 34, 30
	if len(rows) > 6 {
		todayRowH, laterRowH = 30, 27
	}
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
		y += 18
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
				clockColor, clockWeight := dim, 400
				if !row.reset.IsZero() {
					clockColor, clockWeight = ink, 600
				}
				d.label(clock, 14, midY-10, 56, 20, 11, clockWeight, clockColor, 0)
				d.label(row.name, 76, midY-10, 144, 20, 11, 400, ink, 0)
				d.meter(q, ok, 224, midY-3, 86, 6, muted, track, ink, now)
				d.label(percent(q, ok), width-56, midY-10, 42, 20, 12, 650, ink, 2)
			} else {
				d.label(clock, 14, midY-9, 56, 18, 10, 400, dim, 0)
				d.label(row.name, 76, midY-9, 144, 18, 10, 400, muted, 0)
				d.meter(q, ok, 224, midY-2, 86, 4, dim, track, muted, now)
				d.label(percent(q, ok), width-56, midY-9, 42, 18, 10, 400, muted, 2)
			}
			y += rowH
		}
	}
	drawRows("NEXT RESETS TODAY", soon, true)
	if len(later) > 0 {
		if len(soon) > 0 {
			y += 18
		}
		drawRows("LATER", later, false)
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
