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
	"sync"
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

type widgetFrame struct {
	View        string              `json:"View,omitempty"`
	Full        []drawCommand       `json:"Full,omitempty"`
	Compact     []drawCommand       `json:"Compact,omitempty"`
	Remaining   float64             `json:"Remaining"`
	Period      string              `json:"Period"`
	Warning     string              `json:"Warning"`
	Refreshing  bool                `json:"Refreshing"`
	HealthView  bool                `json:"HealthView"`
	TokensView  bool                `json:"TokensView"`
	TPSView     bool                `json:"TPSView"`
	MonthOffset int                 `json:"MonthOffset"`
	DeepSeek    *deepSeekTransition `json:"DeepSeek,omitempty"`
}

type desktopWidget struct {
	input      io.WriteCloser
	actions    chan string
	done       chan struct{}
	writerDone chan struct{}

	mu         sync.Mutex
	pending    widgetFrame
	hasPending bool
	closed     bool
	notify     chan struct{}
}

func newDesktopWidget(in io.WriteCloser, actions chan string, done chan struct{}) *desktopWidget {
	w := &desktopWidget{
		input:      in,
		actions:    actions,
		done:       done,
		writerDone: make(chan struct{}),
		notify:     make(chan struct{}, 1),
	}
	go w.writeLoop()
	return w
}

func (w *desktopWidget) writeLoop() {
	defer close(w.writerDone)
	enc := json.NewEncoder(w.input)
	for {
		<-w.notify
		for {
			w.mu.Lock()
			if w.closed {
				w.mu.Unlock()
				return
			}
			if !w.hasPending {
				w.mu.Unlock()
				break
			}
			frame := w.pending
			w.pending = widgetFrame{}
			w.hasPending = false
			w.mu.Unlock()

			if err := enc.Encode(frame); err != nil {
				return
			}
		}
	}
}

func (w *desktopWidget) send(frame widgetFrame) {
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	if w.hasPending {
		// Coalesce while preserving any queued View/panel/DeepSeek payloads
		// that a subsequent launcher-only update does not carry.
		if frame.View == "" && w.pending.View != "" {
			frame.View = w.pending.View
		}
		if len(frame.Full) == 0 && len(w.pending.Full) > 0 {
			frame.Full = w.pending.Full
		}
		if len(frame.Compact) == 0 && len(w.pending.Compact) > 0 {
			frame.Compact = w.pending.Compact
		}
		if frame.DeepSeek == nil && w.pending.DeepSeek != nil {
			frame.DeepSeek = w.pending.DeepSeek
		}
	}
	w.pending = frame
	w.hasPending = true
	w.mu.Unlock()
	select {
	case w.notify <- struct{}{}:
	default:
	}
}

func (w *desktopWidget) close() {
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	w.mu.Unlock()
	select {
	case w.notify <- struct{}{}:
	default:
	}
	_ = w.input.Close()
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
	w := newDesktopWidget(in, make(chan string, 16), make(chan struct{}))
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
		w.close()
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

func buildWidgetFrame(view string, now time.Time, dashboardVisible, previewVisible bool) widgetFrame {
	frame := widgetFrame{
		View:        view,
		Remaining:   data["Codex/Weekly"].Left,
		Period:      period,
		Warning:     alertPeriod,
		Refreshing:  refreshing,
		HealthView:  dashboardHealth,
		TokensView:  dashboardTokens,
		TPSView:     dashboardTPS,
		MonthOffset: int(tokenMonthOffset.Load()),
		DeepSeek:    upcomingDeepSeekTransition(now),
	}
	if dashboardVisible || view == "full" {
		full := make([]drawCommand, 0, 128)
		paintDashboard(painter{&full}, now, false)
		frame.Full = full
	}
	if previewVisible || view == "compact" {
		compact := make([]drawCommand, 0, 64)
		paintHover(painter{&compact}, now)
		frame.Compact = compact
	}
	return frame
}

func (w *desktopWidget) update(view string, now time.Time, dashboardVisible, previewVisible bool) {
	if w == nil {
		return
	}
	w.send(buildWidgetFrame(view, now, dashboardVisible, previewVisible))
}
