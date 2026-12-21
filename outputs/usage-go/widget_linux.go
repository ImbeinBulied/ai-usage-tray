package main

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

//go:embed widget_linux.py
var widgetScript string

var (
	paper = rgb(20, 22, 23)
	ink   = rgb(223, 225, 222)
	muted = rgb(182, 185, 181)
	rule  = rgb(62, 66, 65)
	track = rgb(44, 47, 46)
	blue  = rgb(158, 199, 243)
	over  = rgb(198, 161, 147)
	under = rgb(155, 198, 159)

	darkTheme                            = true
	data                                 = quotas{}
	status                               = "Loading usage…"
	refreshing                           bool
	period, remainingPeriod, alertPeriod string
)

func onPaceColor() color { return blue }

type drawCommand struct {
	Kind         string
	Text         string
	X, Y, W, H   int
	Size, Weight int
	Face         string
	Color        color
	Align        uintptr
}

type painter struct{ commands *[]drawCommand }

func (d painter) fill(x, y, w, h int, c color) {
	if w > 0 && h > 0 {
		*d.commands = append(*d.commands, drawCommand{Kind: "fill", X: x, Y: y, W: w, H: h, Color: c})
	}
}

func (d painter) text(s string, x, y, w, h, size, weight int, face string, c color, align uintptr) {
	if s != "" {
		*d.commands = append(*d.commands, drawCommand{Kind: "text", Text: s, X: x, Y: y, W: w, H: h, Size: size, Weight: weight, Face: face, Color: c, Align: align})
	}
}

func (d painter) percentSign(number string, x, y int, c color) {
	*d.commands = append(*d.commands, drawCommand{Kind: "percent", Text: number, X: x, Y: y, Color: c})
}

type desktopWidget struct {
	input         io.WriteCloser
	enc           *json.Encoder
	actions       chan string
	done          chan struct{}
	full, compact []drawCommand
}

func startDesktopWidget() (*desktopWidget, error) {
	cmd := exec.Command("python3", "-u", "-c", widgetScript,
		filepath.Join(filepath.Dir(positionFile), "launcher.json"),
		strconv.Itoa(hoverWidth), strconv.Itoa(hoverHeight))
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return nil, err
	}
	w := &desktopWidget{input: in, enc: json.NewEncoder(in), actions: make(chan string, 16), done: make(chan struct{})}
	go func() {
		scanner := bufio.NewScanner(out)
		for scanner.Scan() {
			select {
			case w.actions <- scanner.Text():
			default:
			}
		}
		if err := cmd.Wait(); err != nil {
			log.Printf("desktop widget: %v", err)
		}
		close(w.done)
	}()
	return w, nil
}

type deepSeekTransition struct {
	Boundary int64
	Upcoming string
	Duration string
}

func upcomingDeepSeekTransition(now time.Time) *deepSeekTransition {
	_, upcoming, boundary := deep(now)
	if !deepWarning(now, boundary) {
		return nil
	}
	_, _, after := deep(boundary)
	return &deepSeekTransition{boundary.Unix(), upcoming, deepCountdown(boundary, after)}
}

func (w *desktopWidget) update(view string, now time.Time) {
	if w == nil {
		return
	}
	if view != "" {
		_ = w.enc.Encode(struct{ View string }{view})
		return
	}
	w.full = w.full[:0]
	w.compact = w.compact[:0]
	paintDashboard(painter{&w.full}, now, false)
	paintHover(painter{&w.compact}, now)
	_ = w.enc.Encode(struct {
		Full, Compact   []drawCommand
		Remaining       float64
		Period, Warning string
		Refreshing      bool
		HealthView      bool
		TokensView      bool
		TPSView         bool
		MonthOffset     int
		DeepSeek        *deepSeekTransition
	}{
		w.full, w.compact, data["Codex/Weekly"].Left, period, alertPeriod, refreshing, dashboardHealth, dashboardTokens, dashboardTPS, int(tokenMonthOffset.Load()), upcomingDeepSeekTransition(now),
	})
}
