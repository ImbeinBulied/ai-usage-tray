package main

import (
	"fmt"
	"math"
	"time"
)

const pillClass = "CodexUsageTrayGoPill"
const pillHeight = 30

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
}

var countdownPill pillState

func updatePill(now time.Time) {
	p := &countdownPill
	if alertPeriod != "" && !nextDeepSwitch.Equal(p.boundary) {
		*p = pillState{boundary: nextDeepSwitch, upcoming: alertPeriod, started: now}
		u("SetTimer", launch, 4, 16, 0)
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
		u("SetTimer", launch, 4, 16, 0)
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
	size := 219
	opacity := 255
	animation := false
	if !p.arrived.IsZero() {
		elapsed := now.Sub(p.arrived)
		if elapsed < 360*time.Millisecond {
			progress := float64(elapsed) / float64(360*time.Millisecond)
			size = 74 + int(113*(1-math.Pow(1-progress, 3)))
			animation = true
		} else if elapsed >= 6*time.Second {
			if elapsed >= 6800*time.Millisecond {
				opacity = max(0, int(255*float64(7*time.Second-elapsed)/float64(200*time.Millisecond)))
			}
			animation = true
			u("SetTimer", launch, 4, 16, 0)
		}
	} else if elapsed := now.Sub(p.started); elapsed < 1960*time.Millisecond {
		animation = true
		if elapsed > 1600*time.Millisecond {
			progress := float64(elapsed-1600*time.Millisecond) / float64(360*time.Millisecond)
			size = 74 + int(113*math.Pow(1-progress, 3))
		}
	} else {
		size = 74
	}
	if p.width != size || !p.visible {
		p.width = size
		anchor(pill, int32(size), pillHeight)
		if r := g("CreateRoundRectRgn", 0, 0, uintptr(size+1), pillHeight+1, 30, 30); r != 0 && u("SetWindowRgn", pill, r, 1) == 0 {
			g("DeleteObject", r)
		}
	}
	u("SetLayeredWindowAttributes", pill, 0, uintptr(opacity), 2)
	if !p.visible {
		p.visible = true
		u("ShowWindow", pill, 4)
	}
	redrawn(pill)
	if !animation {
		u("KillTimer", launch, 4)
	}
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
