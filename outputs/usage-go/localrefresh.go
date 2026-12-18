package main

import (
	"sync"
	"time"
)

// Local data (monthly tokens + live TPS/cache) is rescanned off the UI
// thread: the scans read session files and SQLite DBs and can take hundreds
// of milliseconds on a cold cache, which used to freeze the message loop
// every few seconds while the dashboard was open. Requests are coalesced
// single-flight; results are published under the snapshot locks in
// tokens.go/tps.go and painters read them under lockTokenSnapshots.

var localRefreshMu sync.Mutex
var localRefreshRunning bool
var localRefreshFullPending bool
var localRefreshLivePending bool

// Indirections keep the refresh scheduling and scan selection testable.
var localRefreshLoadMonthly = loadMonthlyTokens
var localRefreshLoadTPS = loadLiveTPS

// localRefreshDoneCh is signalled (non-blocking) when a refresh finishes.
// Linux consumes it in its event loop; Windows replaces onLocalRefreshDone
// with a PostMessage to its window instead.
var localRefreshDoneCh = make(chan struct{}, 1)

// onLocalRefreshDone is set once by the platform UI before the first
// request; nil means "send on localRefreshDoneCh".
var onLocalRefreshDone func()

func requestLocalRefresh() {
	requestLocalRefreshMode(true)
}

// requestLiveSpeedRefresh refreshes only live model speed and live cache
// data. It leaves monthly tokens, provider quotas, and health checks on their
// existing schedules.
func requestLiveSpeedRefresh() {
	requestLocalRefreshMode(false)
}

func requestLocalRefreshMode(full bool) {
	localRefreshMu.Lock()
	if full {
		localRefreshFullPending = true
	} else {
		localRefreshLivePending = true
	}
	if !localRefreshRunning {
		localRefreshRunning = true
		go localRefreshLoop()
	}
	localRefreshMu.Unlock()
}

func localRefreshLoop() {
	for {
		localRefreshMu.Lock()
		full := localRefreshFullPending
		if full {
			localRefreshFullPending = false
			localRefreshLivePending = false
		} else if localRefreshLivePending {
			localRefreshLivePending = false
		} else {
			localRefreshRunning = false
			localRefreshMu.Unlock()
			return
		}
		localRefreshMu.Unlock()

		func() {
			defer func() {
				if r := recover(); r != nil {
					logPanic("localRefresh goroutine", r)
				}
			}()
			runLocalRefreshWork(full)
		}()

		if cb := onLocalRefreshDone; cb != nil {
			cb()
		} else {
			select {
			case localRefreshDoneCh <- struct{}{}:
			default:
			}
		}
	}
}

func runLocalRefreshWork(full bool) {
	start := time.Now()
	if !full {
		localRefreshLoadTPS(time.Now())
		perfLog("live speed refresh %s", time.Since(start).Round(time.Millisecond))
		return
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); localRefreshLoadMonthly(time.Now()) }()
	go func() { defer wg.Done(); localRefreshLoadTPS(time.Now()) }()
	wg.Wait()
	perfLog("local refresh (tokens+tps parallel) %s", time.Since(start).Round(time.Millisecond))
}
