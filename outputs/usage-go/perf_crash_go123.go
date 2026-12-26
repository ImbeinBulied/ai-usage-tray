//go:build go1.23

package main

import (
	"os"
	"path/filepath"
	"runtime/debug"
)

// initCrashLog points the Go runtime's crash output at tray-crash.log so that
// fatal runtime errors (concurrent map writes, OOM, unhandled exceptions) and
// unrecovered panics in any child goroutine are captured even under -H windowsgui
// where stderr is discarded.
func initCrashLog() {
	dir := appDataDir()
	if dir == "" {
		return
	}
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	path := filepath.Join(dir, "tray-crash.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_ = debug.SetCrashOutput(f, debug.CrashOptions{})
	_ = f.Close()
}
