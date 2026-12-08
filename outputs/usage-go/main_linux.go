package main

import (
	"bytes"
	"fmt"
	"image"
	imagecolor "image/color"
	"image/draw"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"fyne.io/systray"
)

const trayTitle = "AI Usage Tray"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--check-providers" {
		checkProviders()
		return
	}
	config, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	dir := filepath.Join(config, trayTitle)
	if err := os.MkdirAll(dir, 0700); err != nil {
		log.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(dir, "running.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		log.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if err == syscall.EWOULDBLOCK {
			return
		}
		log.Fatal(err)
	}
	positionFile = filepath.Join(dir, "position.txt")
	loadPacePlans()
	loadUsageCache(data, time.Now())
	systray.SetTitle(trayTitle)
	systray.Run(runTray, nil)
}

func trayIcon(ink imagecolor.Color) []byte {
	icon := image.NewNRGBA(image.Rect(0, 0, 22, 22))
	for i, height := range []int{6, 11, 16} {
		left := 3 + i*6
		draw.Draw(icon, image.Rect(left, 19-height, left+4, 19), image.NewUniform(ink), image.Point{}, draw.Src)
	}
	var output bytes.Buffer
	_ = png.Encode(&output, icon)
	return output.Bytes()
}

func runTray() {
	normalIcon := trayIcon(imagecolor.NRGBA{R: 63, G: 131, B: 248, A: 255})
	warningIcon := trayIcon(imagecolor.NRGBA{R: 219, G: 95, B: 21, A: 255})
	systray.SetIcon(normalIcon)
	open := systray.AddMenuItem("Open dashboard", "")
	compact := systray.AddMenuItem("Compact preview", "")
	refresh := systray.AddMenuItem("Refresh usage", "")
	quit := systray.AddMenuItem("Quit", "")
	systray.AddSeparator()
	deepSeek := systray.AddMenuItem("DeepSeek", "")
	deepSeek.Disable()
	statusItem := systray.AddMenuItem(status, "")
	statusItem.Disable()

	widget, err := startDesktopWidget()
	var widgetActions <-chan string
	var widgetDone <-chan struct{}
	if err != nil {
		log.Printf("desktop widget: %v", err)
		open.Disable()
		compact.Disable()
	} else {
		widgetActions = widget.actions
		widgetDone = widget.done
	}
	type usageRow struct {
		item  *systray.MenuItem
		label string
	}
	var rows []usageRow
	drawUsage := func(now time.Time) {
		keys := make([]string, 0, len(data))
		for key := range data {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for i, key := range keys {
			label := usageLabel(key, data[key], now)
			if i == len(rows) {
				row := systray.AddMenuItem(label, "")
				row.Disable()
				rows = append(rows, usageRow{row, label})
			} else if rows[i].label != label {
				rows[i].item.SetTitle(label)
				rows[i].label = label
			}
		}
		for _, row := range rows[len(keys):] {
			row.item.Remove()
		}
		clear(rows[len(keys):])
		rows = rows[:len(keys)]
	}

	var lastLabel string
	var warning bool
	updateDeepSeek := func(now time.Time) time.Duration {
		current, upcoming, next := deep(now)
		countdown := deepCountdown(now, next)
		period, remainingPeriod = current, countdown
		alertPeriod = ""
		if deepWarning(now, next) {
			alertPeriod = upcoming
		}
		label := fmt.Sprintf("DeepSeek · %s → %s in %s", current, upcoming, countdown)
		// Both countdown text and the warning change on minute boundaries
		// relative to the next transition.
		delay := next.Sub(now) % time.Minute
		if delay <= 0 {
			delay = time.Minute
		}
		if label == lastLabel {
			return delay
		}
		lastLabel = label
		deepSeek.SetTitle(label)
		systray.SetTooltip(trayTitle + "\n" + label)
		if nextWarning := deepWarning(now, next); nextWarning != warning {
			warning = nextWarning
			if warning {
				systray.SetIcon(warningIcon)
			} else {
				systray.SetIcon(normalIcon)
			}
		}
		title := trayTitle
		if warning {
			title = "DeepSeek " + upcoming + " in " + countdown
		}
		systray.SetTitle(title)
		return delay
	}

	results := make(chan refreshResult, 1)
	go func() {
		clock := time.NewTimer(updateDeepSeek(time.Now()))
		defer clock.Stop()
		var poll <-chan time.Time
		var schedule refreshSchedule
		var checking, lastSuccess refreshSelection
		manualPending := false
		startRefresh := func(manual bool) {
			if refreshing {
				manualPending = manualPending || (manual && checking != allProviders)
				return
			}
			now := time.Now()
			selected := schedule.start(now, manual)
			if selected == (refreshSelection{}) {
				poll = time.After(time.Until(schedule.next()))
				return
			}
			checking = selected
			refreshing = true
			poll = nil
			refresh.Disable()
			status = "Refreshing usage…"
			statusItem.SetTitle(status)
			widget.update("", now)
			go func() { results <- fetchUsage(selected) }()
		}
		if len(data) > 0 {
			drawUsage(time.Now())
		}
		startRefresh(true)

		for {
			select {
			case <-quit.ClickedCh:
				if widget != nil {
					widget.input.Close()
				}
				systray.Quit()
				return
			case <-open.ClickedCh:
				widget.update("full", time.Now())
			case <-compact.ClickedCh:
				widget.update("compact", time.Now())
			case <-widgetDone:
				widget = nil
				widgetActions, widgetDone = nil, nil
				open.Disable()
				compact.Disable()
			case action := <-widgetActions:
				switch action {
				case "refresh":
					startRefresh(true)
				case "quit":
					widget.input.Close()
					systray.Quit()
					return
				}
			case <-refresh.ClickedCh:
				startRefresh(true)
			case <-poll:
				poll = nil
				startRefresh(false)
			case <-clock.C:
				now := time.Now()
				clock.Reset(updateDeepSeek(now))
				widget.update("", now)
			case result := <-results:
				refreshing = false
				now := time.Now()
				schedule.finish(now, checking, result.Success)
				poll = time.After(max(0, time.Until(schedule.next())))
				applyUsage(data, result, now)
				drawUsage(now)
				refresh.Enable()
				var unavailable []string
				for i, provider := range providers {
					if checking[i] {
						lastSuccess[i] = result.Success[i]
					}
					if !lastSuccess[i] {
						unavailable = append(unavailable, provider.name)
					}
				}
				if len(unavailable) == 0 {
					status = "Checked " + now.Format("15:04")
				} else {
					status = "Unavailable or stale: " + strings.Join(unavailable, ", ")
				}
				statusItem.SetTitle(status)
				widget.update("", now)
				if manualPending {
					manualPending = false
					startRefresh(true)
				}
			}
		}
	}()
}

func usageLabel(key string, q quota, now time.Time) string {
	label := fmt.Sprintf("%s · %.1f%% left", strings.ReplaceAll(key, "/", " "), q.Left)
	if !q.Reset.IsZero() {
		label += " · Resets " + q.Reset.Local().Format("Jan 2 15:04")
	}
	if budget, ok := q.allowance(now); ok {
		label += fmt.Sprintf(" · %.1f%%/day", budget.perDay)
		pace, _ := pacePresentation(q.Left, budget)
		label += " · " + pace
	}
	if !q.CheckedAt.IsZero() {
		label += " · T3 as of " + q.CheckedAt.Local().Format("Jan 2 15:04")
	}
	return label
}
