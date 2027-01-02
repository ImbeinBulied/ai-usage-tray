package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var user = syscall.NewLazyDLL("user32.dll")
var gdi = syscall.NewLazyDLL("gdi32.dll")
var kernel = syscall.NewLazyDLL("kernel32.dll")
var up = map[string]*syscall.LazyProc{}
var gp = map[string]*syscall.LazyProc{}
var kp = map[string]*syscall.LazyProc{}

func call(d *syscall.LazyDLL, cache map[string]*syscall.LazyProc, name string, args ...uintptr) uintptr {
	p := cache[name]
	if p == nil {
		p = d.NewProc(name)
		cache[name] = p
	}
	r, _, _ := p.Call(args...)
	return r
}

//go:uintptrescapes
func u(n string, a ...uintptr) uintptr { return call(user, up, n, a...) }

//go:uintptrescapes
func g(n string, a ...uintptr) uintptr { return call(gdi, gp, n, a...) }

//go:uintptrescapes
func k(n string, a ...uintptr) uintptr { return call(kernel, kp, n, a...) }

// wide converts to a NUL-terminated UTF-16 buffer, cached: painters pass
// the same labels (fonts, buttons, provider names, percentages) hundreds
// of times per second of animation, and the conversion allocates.
var wideCache = map[string]*uint16{}

func wide(s string) *uint16 {
	if p := wideCache[s]; p != nil {
		return p
	}
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		return p
	}
	if len(wideCache) >= 4096 {
		wideCache = map[string]*uint16{}
	}
	wideCache[s] = p
	return p
}

type point struct{ X, Y int32 }
type rect struct{ L, T, R, B int32 }

func (r rect) contains(p point) bool { return p.X >= r.L && p.X < r.R && p.Y >= r.T && p.Y < r.B }

type message struct {
	Window  uintptr
	ID      uint32
	W, L    uintptr
	Time    uint32
	Point   point
	Private uint32
}
type paint struct {
	DC              uintptr
	Erase           int32
	Area            rect
	Restore, Update int32
	Reserved        [32]byte
}
type windowClass struct {
	Style                              uint32
	Proc                               uintptr
	ClassExtra, WindowExtra            int32
	Instance, Icon, Cursor, Background uintptr
	Menu, Name                         *uint16
}
type monitorInfo struct {
	Size         uint32
	Screen, Work rect
	Flags        uint32
}
type memoryStatus struct {
	Size, Load                                                                                                        uint32
	TotalPhysical, AvailablePhysical, TotalCommit, AvailableCommit, TotalVirtual, AvailableVirtual, AvailableExtended uint64
}

var (
	launch, dashboard, preview                  uintptr
	dashboardOpen, hoverOpen, dragging, pressed bool
	dragOrigin, buttonOrigin                    point
	data                                        = quotas{}
	inbox                                       = make(chan refreshResult, 1)
	refreshing                                  bool
	refreshSched                                refreshSchedule
	checking                                    refreshSelection
	manualPending                               bool
	lastChecked                                 time.Time
	status                                      = "Loading usage…"
	period, remainingPeriod, alertPeriod        string
	lastMinute                                  int64 = -1
	fonts                                             = map[fontKey]uintptr{}
)

type refreshSchedule struct {
	due     [len(providers)]time.Time
	backoff [len(providers)]time.Duration
}

func providerInterval(i int) time.Duration {
	if providers[i].name == "Antigravity" {
		return 5 * time.Minute
	}
	return time.Minute
}

func (s *refreshSchedule) start(now time.Time, manual bool) refreshSelection {
	var selected refreshSelection
	for i := range providers {
		if manual || !now.Before(s.due[i]) {
			selected[i] = true
			s.due[i] = now.Add(providerInterval(i))
		}
	}
	return selected
}

func (s *refreshSchedule) finish(now time.Time, checked, succeeded refreshSelection) {
	for i := range providers {
		if !checked[i] {
			continue
		}
		if succeeded[i] {
			s.backoff[i] = 0
			s.due[i] = now.Add(providerInterval(i))
		} else {
			delay := 5 * time.Second
			if s.backoff[i] > 0 {
				delay = min(s.backoff[i]*2, providerInterval(i))
			}
			s.backoff[i] = delay
			s.due[i] = now.Add(delay)
		}
	}
}

func (s *refreshSchedule) resetAll(at time.Time) {
	for i := range providers {
		s.backoff[i] = 0
		s.due[i] = at
	}
}

func (s refreshSchedule) next() time.Time {
	next := s.due[0]
	for _, due := range s.due[1:] {
		if due.Before(next) {
			next = due
		}
	}
	return next
}

func (s refreshSchedule) nextFor(i int) time.Time {
	return s.due[i]
}

const (
	refreshMessage   = 0x8001
	doneMessage      = 0x8002
	localDoneMessage = 0x8003
	launcherClass    = "CodexUsageTrayGoWindow"
	dashboardClass   = "CodexUsageTrayGoDashboard"
	previewClass     = "CodexUsageTrayGoHover"
)

func cursor() point { var p point; u("GetCursorPos", uintptr(unsafe.Pointer(&p))); return p }
func bounds(hwnd uintptr) rect {
	var r rect
	u("GetWindowRect", hwnd, uintptr(unsafe.Pointer(&r)))
	return r
}
func workArea(r rect) rect {
	h := u("MonitorFromRect", uintptr(unsafe.Pointer(&r)), 2)
	m := monitorInfo{Size: uint32(unsafe.Sizeof(monitorInfo{}))}
	if u("GetMonitorInfoW", h, uintptr(unsafe.Pointer(&m))) == 0 {
		u("SystemParametersInfoW", 0x30, 0, uintptr(unsafe.Pointer(&m.Work)), 0)
	}
	return m.Work
}
func move(hwnd uintptr, x, y, w, h int32) {
	u("SetWindowPos", hwnd, 0, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0x14)
}
func redrawn(hwnd uintptr) {
	if hwnd != 0 {
		u("InvalidateRect", hwnd, 0, 0)
	}
}
func repaint() {
	redrawn(launch)
	if dashboardOpen {
		redrawn(dashboard)
	}
	if hoverOpen {
		redrawn(preview)
	}
}
func hideHover() {
	if hoverOpen {
		hoverOpen = false
		u("ShowWindow", preview, 0)
		repositionPill()
	}
	u("KillTimer", launch, 2)
}
func hideDashboard() {
	if dashboardOpen {
		dashboardOpen = false
		u("KillTimer", launch, 3)
		u("ShowWindow", dashboard, 0)
		repositionPill()
	}
}
func anchor(hwnd uintptr, ww, hh int32) {
	root := bounds(launch)
	area := workArea(root)
	x := max(area.L, min(root.R-ww, area.R-ww))
	y := root.T - hh - 4
	if y < area.T {
		y = min(root.B+4, area.B-hh)
	}
	move(hwnd, x, max(area.T, y), ww, hh)
}
func showDashboard() {
	hideHover()
	if dashboardOpen {
		return
	}
	anchor(dashboard, width, height)
	dashboardOpen = true
	repositionPill()
	if !dashboardHealth {
		requestLocalRefresh()
	}
	u("ShowWindow", dashboard, 5)
	u("SetForegroundWindow", dashboard)
	redrawn(dashboard)
	// Also catch clicks in non-activating windows while the dashboard is
	// open. 200ms (was 25ms): click-away still feels instant, with 8x
	// fewer idle wakeups while the dashboard sits open.
	u("SetTimer", launch, 3, 200, 0)
}
func showHover() {
	if hoverOpen || dashboardOpen || pressed {
		return
	}
	anchor(preview, hoverWidth, hoverHeight)
	hoverOpen = true
	repositionPill()
	requestLocalRefresh()
	u("ShowWindow", preview, 4)
	redrawn(preview)
	u("SetTimer", launch, 2, 90, 0)
}
func placeButton() {
	area := workArea(rect{})
	x, y := area.R-iconSize-16, area.B-iconSize-16
	if b, e := os.ReadFile(positionFile); e == nil {
		parts := strings.Fields(string(b))
		if len(parts) == 2 {
			a, ea := strconv.ParseInt(parts[0], 10, 32)
			b, eb := strconv.ParseInt(parts[1], 10, 32)
			if ea == nil && eb == nil {
				r := rect{int32(a), int32(b), int32(a) + iconSize, int32(b) + iconSize}
				screen := workArea(r)
				x = max(screen.L, min(r.L, screen.R-iconSize))
				y = max(screen.T, min(r.T, screen.B-iconSize))
			}
		}
	}
	move(launch, x, y, iconSize, iconSize)
	repositionPill()
}

var shapedBadge bool
var shapedOnce bool

func syncLauncherShape() {
	if launch == 0 {
		return
	}
	want := alertPeriod != ""
	if shapedOnce && want == shapedBadge {
		return
	}
	r := g("CreateEllipticRgn", 4, 4, iconSize-4, iconSize-4)
	if r == 0 {
		return
	}
	if want {
		bcx, bcy := badgeCenter()
		br := badgeRadius() + 1
		b := g("CreateEllipticRgn", uintptr(int32(bcx-br)), uintptr(int32(bcy-br)), uintptr(int32(bcx+br)), uintptr(int32(bcy+br)))
		if b != 0 {
			g("CombineRgn", r, r, b, 2)
			g("DeleteObject", b)
		}
	}
	if u("SetWindowRgn", launch, r, 1) == 0 {
		g("DeleteObject", r)
		return
	}
	shapedBadge = want
	shapedOnce = true
}

var lastDeepSeekAlert int64

func updateDeepSeek(now time.Time) {
	current, upcoming, next := deep(now)
	nextDeepSwitch = next
	period = current
	remainingPeriod = deepCountdown(now, next)
	alertPeriod = ""
	if !deepWarning(now, next) {
		syncLauncherShape()
		return
	}
	alertPeriod = upcoming
	stamp := next.Unix()
	path := filepath.Join(filepath.Dir(positionFile), "deepseek-alert.txt")
	if lastDeepSeekAlert == 0 {
		if b, err := os.ReadFile(path); err == nil {
			lastDeepSeekAlert, _ = strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
		}
	}
	if stamp == lastDeepSeekAlert {
		syncLauncherShape()
		return
	}
	lastDeepSeekAlert = stamp
	if os.MkdirAll(filepath.Dir(path), 0700) == nil {
		_ = os.WriteFile(path, []byte(strconv.FormatInt(stamp, 10)), 0600)
	}
	u("MessageBeep", 0x40)
	syncLauncherShape()
}

func lowMemory() bool {
	m := memoryStatus{Size: uint32(unsafe.Sizeof(memoryStatus{}))}
	return k("GlobalMemoryStatusEx", uintptr(unsafe.Pointer(&m))) != 0 && m.AvailableCommit < 128<<20
}
func startRefresh(manual bool) {
	if refreshing {
		manualPending = manualPending || (manual && checking != allProviders)
		return
	}
	now := time.Now()
	if lowMemory() {
		retryAt := now.Add(5 * time.Second)
		for i := range providers {
			if manual || !now.Before(refreshSched.due[i]) {
				refreshSched.due[i] = retryAt
			}
		}
		status = "Waiting for memory"
		repaint()
		return
	}
	selected := refreshSched.start(now, manual)
	if selected == (refreshSelection{}) {
		return
	}
	checking = selected
	markProviderChecks(selected, now)
	refreshing = true
	status = "Refreshing…"
	repaint()
	hwnd := launch
	go func() {
		defer func() {
			if r := recover(); r != nil {
				logPanic("fetchUsage goroutine", r)
			}
		}()
		inbox <- fetchUsage(selected)
		// A private proc avoids touching the UI thread's proc cache.
		user.NewProc("PostMessageW").Call(hwnd, doneMessage, 0, 0)
	}()
}
func finishRefresh() {
	result := <-inbox
	refreshing = false
	lastChecked = time.Now()
	applyUsage(data, result, lastChecked)
	if dashboardOpen || hoverOpen {
		requestLocalRefresh()
	}
	refreshSched.finish(lastChecked, checking, result.Success)
	recordProviderResult(checking, result, lastChecked)
	var next [len(providers)]time.Time
	for i := range providers {
		if checking[i] {
			next[i] = refreshSched.nextFor(i)
		}
	}
	setProviderNextAttempt(checking, next)
	saveProviderHealth()
	status = providerHealthSummary(lastChecked)
	publishAlerts(evaluateAlerts(result, lastChecked))
	repaint()
	if manualPending {
		manualPending = false
		startRefresh(true)
	}
}
func contextMenu() {
	hideHover()
	menu := u("CreatePopupMenu")
	defer u("DestroyMenu", menu)
	u("AppendMenuW", menu, 0, 1, uintptr(unsafe.Pointer(wide("Open usage"))))
	u("AppendMenuW", menu, 0, 6, uintptr(unsafe.Pointer(wide("Monthly tokens"))))
	u("AppendMenuW", menu, 0, 7, uintptr(unsafe.Pointer(wide("Model speed (TPS)"))))
	u("AppendMenuW", menu, 0, 5, uintptr(unsafe.Pointer(wide("Provider health"))))
	u("AppendMenuW", menu, 0, 2, uintptr(unsafe.Pointer(wide("Refresh"))))
	checkFlag := func(checked bool) uintptr {
		if checked {
			return 0x8
		}
		return 0
	}
	alerts := u("CreatePopupMenu")
	if alerts != 0 {
		u("AppendMenuW", alerts, checkFlag(alertConfig.Enabled), 20, uintptr(unsafe.Pointer(wide("Enabled"))))
		low := u("CreatePopupMenu")
		if low != 0 {
			for i, threshold := range []float64{5, 10, 20, 30} {
				name := fmt.Sprintf("%g%% left", threshold)
				u("AppendMenuW", low, checkFlag(alertConfig.LowQuotaPercent == threshold), uintptr(21+i), uintptr(unsafe.Pointer(wide(name))))
			}
			u("AppendMenuW", alerts, 0x10, low, uintptr(unsafe.Pointer(wide("Low quota threshold"))))
		}
		u("AppendMenuW", alerts, 0x800, 0, 0)
		u("AppendMenuW", alerts, checkFlag(alertConfig.Pace), 25, uintptr(unsafe.Pointer(wide("Over-pace warnings"))))
		u("AppendMenuW", alerts, checkFlag(alertConfig.ProviderErrors), 26, uintptr(unsafe.Pointer(wide("Provider failure warnings"))))
		u("AppendMenuW", menu, 0x10, alerts, uintptr(unsafe.Pointer(wide("Alerts"))))
	}
	theme := u("CreatePopupMenu")
	if theme != 0 {
		for i, item := range []struct {
			Name string
			Mode themeMode
		}{
			{"Light", themeLight}, {"Dark", themeDark}, {"Follow Windows", themeWindows},
		} {
			var flags uintptr
			if themeChoice == item.Mode {
				flags = 0x8
			}
			u("AppendMenuW", theme, flags, uintptr(10+i), uintptr(unsafe.Pointer(wide(item.Name))))
		}
		u("AppendMenuW", menu, 0x10, theme, uintptr(unsafe.Pointer(wide("Theme"))))
	}
	u("AppendMenuW", menu, 0, 3, uintptr(unsafe.Pointer(wide("Reset button position"))))
	u("AppendMenuW", menu, 0, 4, uintptr(unsafe.Pointer(wide("Exit"))))
	p := cursor()
	u("SetForegroundWindow", launch)
	command := u("TrackPopupMenu", menu, 0x102, uintptr(p.X), uintptr(p.Y), 0, launch, 0)
	switch command {
	case 1:
		dashboardHealth = false
		dashboardTokens = false
		dashboardTPS = false
		if dashboardOpen {
			requestLocalRefresh()
		}
		showDashboard()
		repaint()
	case 2:
		if !refreshing && (dashboardOpen || hoverOpen) {
			requestLocalRefresh()
		}
		startRefresh(true)
	case 5:
		dashboardHealth = true
		dashboardTokens = false
		dashboardTPS = false
		showDashboard()
		repaint()
	case 6:
		dashboardTokens = true
		dashboardHealth = false
		dashboardTPS = false
		requestLocalRefresh()
		showDashboard()
		repaint()
	case 7:
		dashboardTPS = true
		dashboardHealth = false
		dashboardTokens = false
		requestLocalRefresh()
		showDashboard()
		repaint()
	case 3:
		_ = os.Remove(positionFile)
		placeButton()
	case 4:
		exitLog("tray menu Quit selected")
		u("DestroyWindow", launch)
	case 10:
		setTheme(themeLight)
	case 11:
		setTheme(themeDark)
	case 12:
		setTheme(themeWindows)
	case 20:
		alertConfig.Enabled = !alertConfig.Enabled
		saveAlertSettings()
	case 21, 22, 23, 24:
		alertConfig.LowQuotaPercent = []float64{5, 10, 20, 30}[int(command)-21]
		saveAlertSettings()
	case 25:
		alertConfig.Pace = !alertConfig.Pace
		saveAlertSettings()
	case 26:
		alertConfig.ProviderErrors = !alertConfig.ProviderErrors
		saveAlertSettings()
	}
}
func inRect(x, y int32, r rect) bool { return r.contains(point{x, y}) }
func wnd(hwnd uintptr, id uint32, wparam, lparam uintptr) uintptr {
	switch id {
	case 0x14:
		return 1 // fully buffered WM_ERASEBKGND
	case 0x21:
		if hwnd != dashboard {
			return 3
		} // MA_NOACTIVATE
	case 0x0f:
		paintWindow(hwnd)
		return 0
	case 0x84:
		return 1
	case 0x07:
		if hwnd == dashboard {
			redrawn(hwnd)
		}
	case 0x06:
		if hwnd == dashboard && wparam&0xffff == 0 && !bounds(launch).contains(cursor()) {
			hideDashboard()
		}
	case 0x0100:
		if hwnd == dashboard {
			switch wparam {
			case 0x1b:
				hideDashboard()
			case 0x74:
				if !refreshing {
					requestLocalRefresh()
					startRefresh(true)
				}

			}
		}
	case 0x0200:
		if hwnd == launch {
			p := cursor()
			if pressed {
				dx, dy := p.X-dragOrigin.X, p.Y-dragOrigin.Y
				if dx >= 4 || dy >= 4 || dx <= -4 || dy <= -4 {
					dragging = true
				}
				if dragging {
					a := workArea(rect{p.X, p.Y, p.X + 1, p.Y + 1})
					x := max(a.L, min(buttonOrigin.X+dx, a.R-iconSize))
					y := max(a.T, min(buttonOrigin.Y+dy, a.B-iconSize))
					move(launch, x, y, iconSize, iconSize)
					repositionPill()
				}
			} else {
				showHover()
			}
		}
	case 0x0201:
		if hwnd == launch {
			hideHover()
			pressed = true
			dragging = false
			dragOrigin = cursor()
			r := bounds(launch)
			buttonOrigin = point{r.L, r.T}
			u("SetCapture", launch)
		}
	case 0x0202:
		if hwnd == launch && pressed {
			pressed = false
			u("ReleaseCapture")
			if dragging {
				r := bounds(launch)
				_ = os.MkdirAll(filepath.Dir(positionFile), 0700)
				_ = os.WriteFile(positionFile, []byte(fmt.Sprintf("%d %d", r.L, r.T)), 0600)
			} else if bounds(launch).contains(cursor()) {
				if dashboardOpen {
					hideDashboard()
				} else {
					showDashboard()
				}
			}
		} else if hwnd == dashboard {
			x, y := int32(int16(lparam)), int32(int16(lparam>>16))
			switch {

			case inRect(x, y, rect{100, actionY, 152, actionY + 20}):
				dashboardTokens = !dashboardTokens
				if dashboardTokens {
					dashboardHealth = false
					dashboardTPS = false
					requestLocalRefresh()
				}
				redrawn(dashboard)
			case inRect(x, y, rect{156, actionY, 200, actionY + 20}):
				dashboardTPS = !dashboardTPS
				if dashboardTPS {
					dashboardHealth = false
					dashboardTokens = false
					requestLocalRefresh()
				}
				redrawn(dashboard)
			case inRect(x, y, rect{204, actionY, 258, actionY + 20}):
				dashboardHealth = !dashboardHealth
				if dashboardHealth {
					dashboardTokens = false
					dashboardTPS = false
				} else {
					requestLocalRefresh()
				}
				redrawn(dashboard)
			case inRect(x, y, rect{262, actionY, 356, actionY + 20}):
				if !refreshing {
					requestLocalRefresh()
					startRefresh(true)
				}
			case inRect(x, y, rect{width - 84, 8, width - 60, 30}):
				if dashboardTokens && shiftTokenMonth(-1) {
					requestLocalRefresh()
					redrawn(dashboard)
				}
			case inRect(x, y, rect{width - 54, 8, width - 30, 30}):
				if dashboardTokens && tokenMonthOffset.Load() < 0 && shiftTokenMonth(1) {
					requestLocalRefresh()
					redrawn(dashboard)
				}
			}
		}
	case 0x0215:
		if hwnd == launch && pressed {
			pressed = false
			dragging = false
		}
	case 0x0205:
		if hwnd == launch {
			contextMenu()
		}
	case 0x0113:
		if hwnd == launch {
			switch wparam {
			case 1:
				now := time.Now()
				minute := now.Unix() / 60
				if minute != lastMinute {
					lastMinute = minute
					if themeChoice == themeWindows {
						updateTheme()
					}
					updateDeepSeek(now)
					repaint()
				}
				updatePill(now)
				if interval := liveSpeedPollInterval(dashboardOpen, dashboardHealth, hoverOpen); interval > 0 && now.Sub(liveTPSUpdatedAt()) >= interval {
					requestLiveSpeedRefresh()
				}
				if !now.Before(refreshSched.next()) {
					startRefresh(false)
				}
			case 2:
				p := cursor()
				r := bounds(preview)
				l := bounds(launch)
				if !r.contains(p) && !l.contains(p) {
					// Include only the narrow gap between the two windows,
					// in the icon's column — not the full preview width.
					gap := rect{l.L, r.B, l.R, l.T}
					if r.B > l.T {
						gap = rect{l.L, l.B, l.R, r.T}
					}
					if !gap.contains(p) {
						hideHover()
					}
				}
			case 4:
				animatePill(time.Now())
			case alertTimerID:
				removeSystemAlert()
			case 3:
				if !dashboardOpen {
					u("KillTimer", launch, 3)
				} else if !bounds(dashboard).contains(cursor()) && !bounds(launch).contains(cursor()) {
					for _, key := range []uintptr{1, 2, 4} {
						if u("GetAsyncKeyState", key)&0x8000 != 0 {
							hideDashboard()
							break
						}
					}
				}
			}
		}
	case 0x0218:
		if hwnd == launch && (wparam == 7 || wparam == 18) {
			refreshSched.resetAll(time.Now().Add(4 * time.Second))
		}
		return 1
	case 0x001a:
		if hwnd == launch && themeChoice == themeWindows {
			updateTheme()
		}
	case 0x007e:
		if hwnd == launch {
			placeButton()
			hideDashboard()
			hideHover()
		}
	case refreshMessage:
		if hwnd == launch {
			startRefresh(true)
		}
		return 0
	case doneMessage:
		if hwnd == launch {
			finishRefresh()
		}
		return 0
	case localDoneMessage:
		if hwnd == launch {
			repaint()
		}
		return 0
	case 0x10:
		if hwnd == dashboard {
			hideDashboard()
			return 0
		}
	case 0x02:
		if hwnd == launch {
			removeSystemAlert()
			exitLog("WM_DESTROY on launcher -> PostQuitMessage")
			u("PostQuitMessage", 0)
		}
	}
	return u("DefWindowProcW", hwnd, uintptr(id), wparam, lparam)
}
func run() {
	runtime.LockOSThread()
	defer func() {
		if r := recover(); r != nil {
			logPanic("run (UI thread)", r)
		}
	}()
	mutex, _, err := kernel.NewProc("CreateMutexW").Call(0, 0, uintptr(unsafe.Pointer(wide("Local\\CodexUsageTrayGo"))))
	if mutex == 0 {
		exitLog("start: CreateMutexW failed")
		return
	}
	defer k("CloseHandle", mutex)
	if err == syscall.Errno(183) {
		exitLog("start: second instance (mutex exists), signalling existing tray and exiting")
		for i := 0; i < 15; i++ {
			if h := u("FindWindowW", uintptr(unsafe.Pointer(wide(launcherClass))), 0); h != 0 {
				u("PostMessageW", h, refreshMessage, 0, 0)
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		return
	}
	exitLog("start pid=%d", os.Getpid())
	initCrashLog()
	positionFile = filepath.Join(os.Getenv("LOCALAPPDATA"), "AI Usage Tray", "position.txt")
	loadTheme()
	loadAlertSettings()
	loadProviderHealth()
	loadPacePlans()
	loadUsageCache(data, time.Now())
	// Local token/TPS scans run in the background (requestLocalRefresh);
	// they used to block here, delaying the first window by ~0.3s.
	onLocalRefreshDone = func() {
		if launch != 0 {
			user.NewProc("PostMessageW").Call(launch, localDoneMessage, 0, 0)
		}
	}
	instance := k("GetModuleHandleW", 0)
	callback := syscall.NewCallback(wnd)
	for _, name := range []string{launcherClass, dashboardClass, previewClass, pillClass} {
		c := windowClass{Proc: callback, Instance: instance, Cursor: u("LoadCursorW", 0, 32512), Name: wide(name)}
		if u("RegisterClassW", uintptr(unsafe.Pointer(&c))) == 0 {
			exitLog("start: RegisterClassW failed for %s", name)
			return
		}
	}
	makeWindow := func(class, title string, ex uintptr, ww, hh int) uintptr {
		return u("CreateWindowExW", ex, uintptr(unsafe.Pointer(wide(class))), uintptr(unsafe.Pointer(wide(title))), 0x80000000, 0, 0, uintptr(ww), uintptr(hh), 0, 0, instance, 0)
	}
	const floating = 0x08000088
	launch = makeWindow(launcherClass, "AI Usage Button", floating, iconSize, iconSize)
	dashboard = makeWindow(dashboardClass, "AI Usage Dashboard", 0x88, width, height)
	preview = makeWindow(previewClass, "AI Usage Preview", floating, hoverWidth, hoverHeight)
	pill = makeWindow(pillClass, "DeepSeek Go Countdown", floating|0x80000|0x20, 219, pillHeight)
	if launch == 0 || dashboard == 0 || preview == 0 || pill == 0 {
		exitLog("start: CreateWindowExW failed launch=%d dashboard=%d preview=%d pill=%d", launch, dashboard, preview, pill)
		return
	}
	defer releasePaintResources()
	defer closeCodexClient()
	placeButton()
	updateDeepSeek(time.Now())
	u("ShowWindow", launch, 4)
	perfLog("window shown after %s", time.Since(perfStart).Round(time.Millisecond))
	updatePill(time.Now())
	requestLocalRefresh()
	startRefresh(true)
	u("SetTimer", launch, 1, 1000, 0)
	var msg message
	getMessage := user.NewProc("GetMessageW")
	for {
		ret, _, errno := getMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) > 0 {
			u("TranslateMessage", uintptr(unsafe.Pointer(&msg)))
			u("DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
			continue
		}
		if int32(ret) == 0 {
			exitLog("message loop: WM_QUIT received")
		} else {
			exitLog("message loop: GetMessageW failed errno=%v", errno)
		}
		break
	}
	exitLog("message loop ended, exiting")
}
func main() {
	if len(os.Args) > 1 && os.Args[1] == "--check-providers" {
		defer closeCodexClient()
		k("AttachConsole", 0xffffffff)
		checkProviders()
		return
	}
	run()
}
