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

// localRefreshDoneCh is signalled (non-blocking) when a refresh finishes.
// Linux consumes it in its event loop; Windows replaces onLocalRefreshDone
// with a PostMessage to its window instead.
var localRefreshDoneCh = make(chan struct{}, 1)

// onLocalRefreshDone is set once by the platform UI before the first
// request; nil means "send on localRefreshDoneCh".
var onLocalRefreshDone func()

func requestLocalRefresh() {
	localRefreshMu.Lock()
	if localRefreshRunning {
		localRefreshMu.Unlock()
		return // a scan is already in flight and will publish fresh data
	}
	localRefreshRunning = true
	localRefreshMu.Unlock()

	go func() {
		defer func() {
			if r := recover(); r != nil {
				logPanic("localRefresh goroutine", r)
				localRefreshMu.Lock()
				localRefreshRunning = false
				localRefreshMu.Unlock()
			}
		}()
		start := time.Now()
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); loadMonthlyTokens(time.Now()) }()
		go func() { defer wg.Done(); loadLiveTPS(time.Now()) }()
		wg.Wait()
		perfLog("local refresh (tokens+tps parallel) %s", time.Since(start).Round(time.Millisecond))

		localRefreshMu.Lock()
		localRefreshRunning = false
		localRefreshMu.Unlock()

		if cb := onLocalRefreshDone; cb != nil {
			cb()
		} else {
			select {
			case localRefreshDoneCh <- struct{}{}:
			default:
			}
		}
	}()
}
