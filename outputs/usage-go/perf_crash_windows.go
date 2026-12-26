//go:build windows && !go1.23

package main

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// initCrashLog redirects stderr to tray-crash.log on Go versions before 1.23,
// where debug.SetCrashOutput is unavailable. The runtime writes fatal crash
// output to the Windows stderr handle, so this captures crashes even under
// -H windowsgui where the inherited stderr is discarded. The file stays open
// for the lifetime of the process.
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
	if err := windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(f.Fd())); err != nil {
		_ = f.Close()
		return
	}
	os.Stderr = f
}
