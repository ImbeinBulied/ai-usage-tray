package main

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unsafe"
)

type color uintptr

func rgb(r, g, b uint32) color { return color(r | g<<8 | b<<16) }

var (
	paper    = rgb(245, 237, 221)
	ink      = rgb(38, 37, 31)
	muted    = rgb(87, 81, 66)
	rule     = rgb(185, 173, 149)
	track    = rgb(222, 210, 186)
	blue     = rgb(54, 92, 130)
	violet   = rgb(108, 75, 120)
	green    = rgb(50, 101, 77)
	over     = rgb(139, 56, 30)
	under    = rgb(51, 91, 68)
	dark     = rgb(15, 17, 16)
	darkRule = rgb(54, 59, 56)
	soft     = rgb(186, 194, 188)
	panel    = rgb(235, 226, 203)
)

type painter uintptr

func (d painter) fill(x, y, ww, hh int, c color) {
	if ww <= 0 || hh <= 0 {
		return
	}
	r := rect{int32(x), int32(y), int32(x + ww), int32(y + hh)}
	b := g("CreateSolidBrush", uintptr(c))
	u("FillRect", uintptr(d), uintptr(unsafe.Pointer(&r)), b)
	g("DeleteObject", b)
}
func font(face string, size, weight int) uintptr {
	id := fmt.Sprintf("%s:%d:%d", face, size, weight)
	if f := fonts[id]; f != 0 {
		return f
	}
	f := g("CreateFontW", uintptr(-size), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(wide(face))))
	fonts[id] = f
	return f
}
func (d painter) text(s string, x, y, ww, hh, size, weight int, face string, c color, align uintptr) {
	if s == "" {
		return
	}
	old := g("SelectObject", uintptr(d), font(face, size, weight))
	g("SetBkMode", uintptr(d), 1)
	g("SetTextColor", uintptr(d), uintptr(c))
	r := rect{int32(x), int32(y), int32(x + ww), int32(y + hh)}
	u("DrawTextW", uintptr(d), uintptr(unsafe.Pointer(wide(s))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), 0x8000|0x800|0x20|0x4|align)
	g("SelectObject", uintptr(d), old)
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
	Accent            color
}

var columns = []column{
	{"Codex", "Weekly", "Codex/Weekly", blue},
	{"OpenCode Go", "Monthly", "OpenCode Go/Monthly", green},
	{"Gemini", "Weekly", "Antigravity/Gemini/Weekly", violet},
}

type quotaGroup struct {
	Name, Prefix string
	Periods      []string
	Accent       color
}

var otherGroups = []quotaGroup{
	{"Codex", "Codex/", []string{"5h"}, blue},
	{"OpenCode Go", "OpenCode Go/", []string{"5h", "Weekly"}, green},
	{"Antigravity", "Antigravity/", []string{"Gemini/5h", "Claude & GPT/5h", "Claude & GPT/Weekly"}, violet},
}
var hoverGroups = []quotaGroup{
	{"Codex", "Codex/", []string{"5h", "Weekly"}, blue},
	{"OpenCode Go", "OpenCode Go/", []string{"5h", "Weekly", "Monthly"}, green},
	{"Antigravity Gemini", "Antigravity/Gemini/", []string{"5h", "Weekly"}, violet},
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

func paintDashboard(d painter, now time.Time) {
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
		barColor := ink
		if budget, yes := q.allowance(now); yes {
			paceText, pc = pacePresentation(q.Left, budget)
			barColor = pc
			d.label("left today", x+58, 153, 47, 19, 10, 400, muted, 0)
			d.label(fmt.Sprintf("%.1f%%", max(0, q.Left-budget.afterToday)), x, 150, 58, 22, 18, 700, ink, 0)
			d.label(fmt.Sprintf("Daily %.1f%%", budget.perDay), x, 200, 105, 15, 10, 400, muted, 0)
		}
		number := "—"
		if ok {
			number = fmt.Sprintf("%.0f", q.Left)
		}
		d.text(number, x, 80, 79, 42, 30, 400, "Cambria", pc, 0)
		if ok {
			var extent point
			dc := uintptr(d)
			prev := g("SelectObject", dc, font("Cambria", 30, 400))
			g("GetTextExtentPoint32W", dc, uintptr(unsafe.Pointer(wide(number))), uintptr(len(number)), uintptr(unsafe.Pointer(&extent)))
			g("SelectObject", dc, prev)
			pctX := x + int(extent.X) + 1
			d.text("%", pctX, 94, 20, 18, 13, 400, "Cambria", pc, 0)
		}
		d.meter(q, ok, x, 123, 107, 10, barColor, track, ink, now)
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
	d.label(status, 14, actionY-1, 185, 21, 11, 400, muted, 0)
	refresh := "Refresh"
	if refreshing {
		refresh = "Refreshing…"
	}
	d.button(refresh, width-143, actionY, 73, 20, true)
	d.button("Hide", width-63, actionY, 50, 20, false)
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
			size, weight, pc, barH := 11, 400, ink, 8
			barColor := ink
			if activeFocus(key) {
				size, weight, barH = 11, 400, 10
				if budget, yes := q.allowance(now); yes {
					_, pc = pacePresentation(q.Left, budget)
					barColor = pc
				}
			}
			d.label(period, 12, y, 67, 19, size, weight, ink, 0)
			value := percent(q, ok)
			if ok {
				value += " left"
			}
			d.label(value, 80, y, 67, 19, size, weight, pc, 0)
			if !q.Reset.IsZero() {
				d.label("Resets "+q.Reset.Local().Format("Jan 2 3:04 PM"), 150, y, 144, 19, 10, 400, muted, 2)
			}
			d.meter(q, ok, 12, y+20, 282, barH, barColor, track, ink, now)
			y += 31
		}
		y += 4
	}
	d.line(12, 326, 282, 2, ink)

	d.label(statusDeep(), 12, 332, 282, 18, 11, 600, deepSeekInk(), 0)
}
func iconRadius() float64 { return float64(iconSize)/2 - 4 }
func badgeRadius() float64 { return float64(iconSize) * 4 / 30 }
func badgeCenter() (float64, float64) {
	o := iconRadius() * 0.864
	half := float64(iconSize) / 2
	return half + o, half - o
}
func sweep(dx, dy, left float64) bool {
	if left <= 0 {
		return false
	}
	angle := math.Atan2(dx, -dy)
	if angle < 0 {
		angle += 2 * math.Pi
	}
	return angle <= left/100*2*math.Pi
}
func paintIcon(d painter) {
	q, ok := data["Codex/Weekly"]
	deep := deepSeekAccent()
	R := iconRadius()
	half := float64(iconSize) / 2
	edge := R * R
	rim := (R - 1.5) * (R - 1.5)
	bcx, bcy := badgeCenter()
	br := badgeRadius()
	halo := (br + 1) * (br + 1)
	br2 := br * br

	// Sample the rings at subpixel positions, then draw at native size.
	const samples = 8
	var pixels [iconSize * iconSize]uint32
	for y := 0; y < iconSize; y++ {
		for x := 0; x < iconSize; x++ {
			var red, green, blue uint32
			for sy := 0; sy < samples; sy++ {
				for sx := 0; sx < samples; sx++ {
					dx := float64(x) + (float64(sx)+0.5)/samples - half
					dy := float64(y) + (float64(sy)+0.5)/samples - half
					c := deep
					radiusSquared := dx*dx + dy*dy
					if radiusSquared <= edge {
						c = darkRule
						if radiusSquared >= rim {
							c = deep
						} else if ok && sweep(dx, dy, q.Left) {
							c = deep
						}
					}
					if alertPeriod != "" {
						bx, by := float64(x)+(float64(sx)+0.5)/samples-bcx, float64(y)+(float64(sy)+0.5)/samples-bcy
						badge := bx*bx + by*by
						if badge <= halo {
							c = dark
							if badge <= br2 {
								c = rgb(212, 217, 214)
								if alertPeriod == "Peak" {
									c = rgb(243, 121, 121)
								}
							}
						}
					}
					red += uint32(c & 255)
					green += uint32(c >> 8 & 255)
					blue += uint32(c >> 16 & 255)
				}
			}
			const count = samples * samples
			pixels[y*iconSize+x] = red/count<<16 | green/count<<8 | blue/count
		}
	}
	header := struct {
		Size                   uint32
		Width, Height          int32
		Planes, Bits           uint16
		Compression, ImageSize uint32
		XPels, YPels           int32
		Used, Important        uint32
	}{Size: 40, Width: iconSize, Height: -iconSize, Planes: 1, Bits: 32}
	g("SetDIBitsToDevice", uintptr(d), 0, 0, iconSize, iconSize, 0, 0, 0, iconSize,
		uintptr(unsafe.Pointer(&pixels[0])), uintptr(unsafe.Pointer(&header)), 0)
}
func paintWindow(hwnd uintptr) {
	var ps paint
	dc := u("BeginPaint", hwnd, uintptr(unsafe.Pointer(&ps)))
	defer u("EndPaint", hwnd, uintptr(unsafe.Pointer(&ps)))
	var area rect
	u("GetClientRect", hwnd, uintptr(unsafe.Pointer(&area)))
	ww, hh := uintptr(area.R), uintptr(area.B)
	if ww == 0 || hh == 0 {
		return
	}
	mem := g("CreateCompatibleDC", dc)
	if mem == 0 {
		return
	}
	defer g("DeleteDC", mem)
	bitmap := g("CreateCompatibleBitmap", dc, ww, hh)
	if bitmap == 0 {
		return
	}
	defer g("DeleteObject", bitmap)
	previous := g("SelectObject", mem, bitmap)
	defer g("SelectObject", mem, previous)
	d := painter(mem)
	now := time.Now()
	switch hwnd {
	case launch:
		paintIcon(d)
	case dashboard:
		paintDashboard(d, now)
	case preview:
		paintHover(d, now)
	case pill:
		paintPill(d, now)
	default:
		d.fill(0, 0, int(ww), int(hh), dark)
	}
	g("BitBlt", dc, 0, 0, ww, hh, mem, 0, 0, 0x00cc0020)
}
