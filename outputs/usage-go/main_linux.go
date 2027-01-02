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
		defer closeCodexClient()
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
			log.Printf("another instance is already running; exiting")
			return
		}
		log.Fatal(err)
	}
	positionFile = filepath.Join(dir, "position.txt")
	loadAlertSettings()
	loadProviderHealth()
	loadPacePlans()
	loadUsageCache(data, time.Now())
	// Token/TPS scans run in the background; the tray loop repaints when
	// localRefreshDoneCh fires.
	requestLocalRefresh()
	systray.SetTitle(trayTitle)
	systray.Run(runTray, closeCodexClient)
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
	tokens := systray.AddMenuItem("Monthly tokens", "")
	tps := systray.AddMenuItem("Model speed (TPS)", "")
	compact := systray.AddMenuItem("Compact preview", "")
	health := systray.AddMenuItem("Provider health", "")
	refresh := systray.AddMenuItem("Refresh usage", "")
	alerts := systray.AddMenuItem("Alerts", "")
	alertsEnabled := alerts.AddSubMenuItemCheckbox("Enabled", "", alertConfig.Enabled)
	lowQuota := alerts.AddSubMenuItem("Low quota threshold", "")
	lowFive := lowQuota.AddSubMenuItemCheckbox("5% left", "", alertConfig.LowQuotaPercent == 5)
	lowTen := lowQuota.AddSubMenuItemCheckbox("10% left", "", alertConfig.LowQuotaPercent == 10)
	lowTwenty := lowQuota.AddSubMenuItemCheckbox("20% left", "", alertConfig.LowQuotaPercent == 20)
	lowThirty := lowQuota.AddSubMenuItemCheckbox("30% left", "", alertConfig.LowQuotaPercent == 30)
	paceAlerts := alerts.AddSubMenuItemCheckbox("Over-pace warnings", "", alertConfig.Pace)
	providerAlertsItem := alerts.AddSubMenuItemCheckbox("Provider failure warnings", "", alertConfig.ProviderErrors)
	quit := systray.AddMenuItem("Quit", "")
	systray.AddSeparator()
	deepSeek := systray.AddMenuItem("OpenCode Go · DeepSeek", "")
	deepSeek.Disable()
	statusItem := systray.AddMenuItem(status, "")
	statusItem.Disable()

	syncAlertMenu := func() {
		syncCheck := func(item *systray.MenuItem, checked bool) {
			if checked {
				item.Check()
			} else {
				item.Uncheck()
			}
		}
		syncCheck(alertsEnabled, alertConfig.Enabled)
		syncCheck(lowFive, alertConfig.LowQuotaPercent == 5)
		syncCheck(lowTen, alertConfig.LowQuotaPercent == 10)
		syncCheck(lowTwenty, alertConfig.LowQuotaPercent == 20)
		syncCheck(lowThirty, alertConfig.LowQuotaPercent == 30)
		syncCheck(paceAlerts, alertConfig.Pace)
		syncCheck(providerAlertsItem, alertConfig.ProviderErrors)
	}

	widget, err := startDesktopWidget()
	var widgetActions <-chan string
	var widgetDone <-chan struct{}
	if err != nil {
		log.Printf("desktop widget: %v", err)
		open.Disable()
		tokens.Disable()
		tps.Disable()
		compact.Disable()
		health.Disable()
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
		label := fmt.Sprintf("OpenCode Go · DeepSeek · %s → %s in %s", current, upcoming, countdown)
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
			title = "DeepSeek Go " + upcoming + " in " + countdown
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
		var checking refreshSelection
		manualPending := false
		dashboardOpen := false
		previewOpen := false
		pushWidget := func(view string, now time.Time) {
			widget.update(view, now, dashboardOpen, previewOpen)
		}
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
			markProviderChecks(selected, now)
			refreshing = true
			poll = nil
			refresh.Disable()
			status = "Refreshing usage…"
			statusItem.SetTitle(status)
			pushWidget("", now)
			go func() { results <- fetchUsage(selected) }()
		}
		if len(data) > 0 {
			drawUsage(time.Now())
		}
		startRefresh(true)

		var livePollTimer *time.Timer
		var livePoll <-chan time.Time
		stopLivePoll := func() {
			if livePollTimer != nil {
				if !livePollTimer.Stop() {
					select {
					case <-livePollTimer.C:
					default:
					}
				}
			}
			livePoll = nil
		}
		defer stopLivePoll()
		syncLivePoll := func() {
			interval := liveSpeedPollInterval(dashboardOpen, dashboardHealth, previewOpen)
			if interval <= 0 {
				stopLivePoll()
				return
			}
			if livePollTimer == nil {
				livePollTimer = time.NewTimer(interval)
			} else {
				if !livePollTimer.Stop() {
					select {
					case <-livePollTimer.C:
					default:
					}
				}
				livePollTimer.Reset(interval)
			}
			livePoll = livePollTimer.C
		}

		for {
			select {
			case <-quit.ClickedCh:
				log.Printf("quitting: Quit selected in tray menu")
				widget.close()
				systray.Quit()
				return
			case <-open.ClickedCh:
				dashboardHealth = false
				dashboardTokens = false
				dashboardTPS = false
				syncLivePoll()
				pushWidget("full", time.Now())
			case <-tokens.ClickedCh:
				dashboardHealth = false
				dashboardTokens = true
				dashboardTPS = false
				requestLocalRefresh()
				syncLivePoll()
				pushWidget("full", time.Now())
			case <-tps.ClickedCh:
				dashboardHealth = false
				dashboardTokens = false
				dashboardTPS = true
				requestLocalRefresh()
				syncLivePoll()
				pushWidget("full", time.Now())
			case <-compact.ClickedCh:
				pushWidget("compact", time.Now())
			case <-health.ClickedCh:
				dashboardHealth = true
				dashboardTokens = false
				dashboardTPS = false
				syncLivePoll()
				pushWidget("full", time.Now())
			case <-widgetDone:
				log.Printf("desktop widget exited; tray continues without widget")
				widget = nil
				widgetActions, widgetDone = nil, nil
				open.Disable()
				tokens.Disable()
				tps.Disable()
				compact.Disable()
				health.Disable()
			case action := <-widgetActions:
				switch action {
				case "refresh":
					requestLocalRefresh()
					startRefresh(true)
				case "preview-open":
					previewOpen = true
					requestLiveSpeedRefresh()
					syncLivePoll()
					pushWidget("", time.Now())
				case "preview-close":
					previewOpen = false
					syncLivePoll()
				case "dashboard-open":
					dashboardOpen = true
					if !dashboardHealth {
						requestLocalRefresh()
					}
					syncLivePoll()
					pushWidget("", time.Now())
				case "dashboard-close":
					dashboardOpen = false
					syncLivePoll()
				case "show-usage":
					dashboardHealth = false
					dashboardTokens = false
					dashboardTPS = false
					syncLivePoll()
					pushWidget("full", time.Now())
				case "health":
					dashboardHealth = !dashboardHealth
					if dashboardHealth {
						dashboardTokens = false
						dashboardTPS = false
					}
					syncLivePoll()
					pushWidget("", time.Now())
				case "show-health":
					dashboardHealth = true
					dashboardTokens = false
					dashboardTPS = false
					syncLivePoll()
					pushWidget("full", time.Now())
				case "tokens":
					dashboardTokens = !dashboardTokens
					if dashboardTokens {
						dashboardHealth = false
						dashboardTPS = false
						requestLocalRefresh()
					}
					syncLivePoll()
					pushWidget("", time.Now())
				case "show-tokens":
					dashboardTokens = true
					dashboardHealth = false
					dashboardTPS = false
					requestLocalRefresh()
					syncLivePoll()
					pushWidget("full", time.Now())
				case "month-prev":
					if shiftTokenMonth(-1) {
						requestLocalRefresh()
						pushWidget("", time.Now())
					}
				case "month-next":
					if shiftTokenMonth(1) {
						requestLocalRefresh()
						pushWidget("", time.Now())
					}
				case "tps":
					dashboardTPS = !dashboardTPS
					if dashboardTPS {
						dashboardHealth = false
						dashboardTokens = false
						requestLocalRefresh()
					}
					syncLivePoll()
					pushWidget("", time.Now())
				case "show-tps":
					dashboardTPS = true
					dashboardHealth = false
					dashboardTokens = false
					requestLocalRefresh()
					syncLivePoll()
					pushWidget("full", time.Now())
				case "quit":
					log.Printf("quitting: quit requested by desktop widget")
					widget.close()
					systray.Quit()
					return
				}
			case <-refresh.ClickedCh:
				startRefresh(true)
			case <-alertsEnabled.ClickedCh:
				alertConfig.Enabled = !alertConfig.Enabled
				saveAlertSettings()
				syncAlertMenu()
			case <-lowFive.ClickedCh:
				alertConfig.LowQuotaPercent = 5
				saveAlertSettings()
				syncAlertMenu()
			case <-lowTen.ClickedCh:
				alertConfig.LowQuotaPercent = 10
				saveAlertSettings()
				syncAlertMenu()
			case <-lowTwenty.ClickedCh:
				alertConfig.LowQuotaPercent = 20
				saveAlertSettings()
				syncAlertMenu()
			case <-lowThirty.ClickedCh:
				alertConfig.LowQuotaPercent = 30
				saveAlertSettings()
				syncAlertMenu()
			case <-paceAlerts.ClickedCh:
				alertConfig.Pace = !alertConfig.Pace
				saveAlertSettings()
				syncAlertMenu()
			case <-providerAlertsItem.ClickedCh:
				alertConfig.ProviderErrors = !alertConfig.ProviderErrors
				saveAlertSettings()
				syncAlertMenu()
			case <-poll:
				poll = nil
				startRefresh(false)
			case <-localRefreshDoneCh:
				pushWidget("", time.Now())
			case <-livePoll:
				if interval := liveSpeedPollInterval(dashboardOpen, dashboardHealth, previewOpen); interval > 0 {
					requestLiveSpeedRefresh()
					livePollTimer.Reset(interval)
					livePoll = livePollTimer.C
				} else {
					livePoll = nil
				}
			case <-clock.C:
				now := time.Now()
				clock.Reset(updateDeepSeek(now))
				pushWidget("", now)
			case result := <-results:
				refreshing = false
				now := time.Now()
				schedule.finish(now, checking, result.Success)
				poll = time.After(max(0, time.Until(schedule.next())))
				recordProviderResult(checking, result, now)
				var next [len(providers)]time.Time
				for i := range providers {
					if checking[i] {
						next[i] = schedule.nextFor(i)
					}
				}
				setProviderNextAttempt(checking, next)
				saveProviderHealth()
				applyUsage(data, result, now)
				if dashboardOpen || previewOpen {
					requestLocalRefresh()
				}
				drawUsage(now)
				refresh.Enable()
				status = providerHealthSummary(now)
				statusItem.SetTitle(status)
				publishAlerts(evaluateAlerts(result, now))
				pushWidget("", now)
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
