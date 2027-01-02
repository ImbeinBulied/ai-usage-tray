package main

import (
	"fmt"
	"math"
	"time"
)

const (
	pillClass         = "CodexUsageTrayGoPill"
	pillHeight        = 30
	pillExpandedWidth = 219
	pillCompactWidth  = 74
	pillExpandDelta   = pillExpandedWidth - pillCompactWidth // 145
)

var pill uintptr
var nextDeepSwitch time.Time

type pillState struct {
	boundary time.Time
	upcoming string
	started  time.Time
	arrived  time.Time
	duration string
	visible  bool
	width    int
	opacity  int
	timerMS  int
}

var countdownPill pillState

func setPillTimer(delayMS int) {
	p := &countdownPill
	if delayMS <= 0 {
		if p.timerMS != 0 {
			u("KillTimer", launch, 4)
			p.timerMS = 0
		}
		return
	}
	if delayMS == 16 && p.timerMS == 16 {
		return
	}
	u("SetTimer", launch, 4, uintptr(delayMS), 0)
	p.timerMS = delayMS
}

func rectsOverlap(a, b rect) bool {
	return a.L < b.R && a.R > b.L && a.T < b.B && a.B > b.T
}

func positionPill(ww int32) {
	if pill == 0 || ww <= 0 {
		return
	}
	if !dashboardOpen && !hoverOpen {
		anchor(pill, ww, pillHeight)
		return
	}
	root := bounds(launch)
	area := workArea(root)
	const gap = 5
	// Place beside the launcher (left first, then right) so the pill stays
	// clear of an open dashboard or preview anchored above/below the launcher.
	x := root.L - ww - gap
	if x < area.L {
		x = min(root.R+gap, area.R-ww)
	}
	x = max(area.L, min(x, area.R-ww))
	y := max(area.T, min(root.T, area.B-pillHeight))

	var panelRect rect
	if dashboardOpen {
		panelRect = bounds(dashboard)
	} else if hoverOpen {
		panelRect = bounds(preview)
	}
	pillRect := rect{x, y, x + ww, y + pillHeight}
	if rectsOverlap(pillRect, panelRect) {
		if leftX := panelRect.L - ww - gap; leftX >= area.L {
			x = leftX
		} else if rightX := panelRect.R + gap; rightX+ww <= area.R {
			x = rightX
		}
	}
	move(pill, x, y, ww, pillHeight)
}

func repositionPill() {
	if countdownPill.visible && countdownPill.width > 0 {
		positionPill(int32(countdownPill.width))
	}
}

func updatePill(now time.Time) {
	p := &countdownPill
	if alertPeriod != "" && !nextDeepSwitch.Equal(p.boundary) {
		if p.timerMS != 0 {
			u("KillTimer", launch, 4)
		}
		*p = pillState{boundary: nextDeepSwitch, upcoming: alertPeriod, started: now, opacity: -1}
	}
	if p.boundary.IsZero() {
		return
	}
	if !now.Before(p.boundary) && p.arrived.IsZero() {
		if now.Sub(p.boundary) >= 7*time.Second {
			finishPill()
			return
		}
		_, _, next := deep(p.boundary)
		p.arrived = p.boundary
		p.duration = deepCountdown(p.boundary, next)
	}
	if !p.arrived.IsZero() && now.Sub(p.arrived) >= 7*time.Second {
		finishPill()
		return
	}
	animatePill(now)
}

func finishPill() {
	u("ShowWindow", pill, 0)
	countdownPill = pillState{}
	u("KillTimer", launch, 4)
}

func animatePill(now time.Time) {
	p := &countdownPill
	if p.boundary.IsZero() || pill == 0 {
		return
	}
	size := pillExpandedWidth
	opacity := 255
	nextTimerMS := 0
	if !p.arrived.IsZero() {
		elapsed := now.Sub(p.arrived)
		if elapsed >= 7*time.Second {
			finishPill()
			return
		}
		if elapsed < 360*time.Millisecond {
			progress := float64(elapsed) / float64(360*time.Millisecond)
			size = pillCompactWidth + int(math.Round(float64(pillExpandDelta)*(1-math.Pow(1-progress, 3))))
			nextTimerMS = 16
		} else if elapsed < 6800*time.Millisecond {
			// Hold expanded until fade-out starts at 6.8s without 16ms timer churn.
			nextTimerMS = max(1, int((6800*time.Millisecond-elapsed+time.Millisecond-1)/time.Millisecond))
		} else {
			opacity = max(0, int(255*float64(7*time.Second-elapsed)/float64(200*time.Millisecond)))
			nextTimerMS = 16
		}
	} else if elapsed := now.Sub(p.started); elapsed < 1600*time.Millisecond {
		nextTimerMS = max(1, int((1600*time.Millisecond-elapsed+time.Millisecond-1)/time.Millisecond))
	} else if elapsed < 1960*time.Millisecond {
		progress := float64(elapsed-1600*time.Millisecond) / float64(360*time.Millisecond)
		size = pillCompactWidth + int(math.Round(float64(pillExpandDelta)*math.Pow(1-progress, 3)))
		nextTimerMS = 16
	} else {
		size = pillCompactWidth
	}
	if p.width != size || !p.visible {
		p.width = size
		positionPill(int32(size))
		if r := g("CreateRoundRectRgn", 0, 0, uintptr(size+1), pillHeight+1, 30, 30); r != 0 && u("SetWindowRgn", pill, r, 1) == 0 {
			g("DeleteObject", r)
		}
	}
	if p.opacity != opacity {
		p.opacity = opacity
		u("SetLayeredWindowAttributes", pill, 0, uintptr(opacity), 2)
	}
	if !p.visible {
		p.visible = true
		u("ShowWindow", pill, 4)
	}
	redrawn(pill)
	setPillTimer(nextTimerMS)
}

func paintPill(d painter, now time.Time) {
	p := countdownPill
	color := rgb(212, 217, 214)
	if p.upcoming == "Peak" {
		color = rgb(243, 121, 121)
	}
	d.fill(0, 0, p.width, pillHeight, rgb(78, 81, 80))
	inner := g("CreateRoundRectRgn", 1, 1, uintptr(p.width), pillHeight, pillHeight-2, pillHeight-2)
	if inner != 0 {
		brush := g("CreateSolidBrush", uintptr(rgb(32, 34, 35)))
		g("FillRgn", uintptr(d), inner, brush)
		g("DeleteObject", brush)
		g("DeleteObject", inner)
	}
	dot := g("CreateEllipticRgn", 9, 12, 16, 19)
	if dot != 0 {
		brush := g("CreateSolidBrush", uintptr(color))
		g("FillRgn", uintptr(d), dot, brush)
		g("DeleteObject", brush)
		g("DeleteObject", dot)
	}
	if !p.arrived.IsZero() {
		title := "DeepSeek Go " + p.upcoming
		tail := p.duration
		if tail != "" {
			tail += " left"
		}
		d.label(title, 21, 0, max(0, p.width-82), pillHeight, 12, 600, rgb(235, 237, 234), 0)
		d.label(tail, max(20, p.width-69), 0, 60, pillHeight, 12, 600, color, 2)
		return
	}
	secs := max(0, int((p.boundary.Sub(now)+time.Second-1)/time.Second))
	if p.width > 83 {
		d.label("DeepSeek Go "+p.upcoming+" in", 21, 0, p.width-84, pillHeight, 12, 600, rgb(235, 237, 234), 0)
	}
	d.label(fmt.Sprintf("%02d:%02d", secs/60, secs%60), p.width-53, 0, 44, pillHeight, 13, 700, color, 2)
}
