//go:build !windows && !go1.23

package main

// initCrashLog is Windows-only before Go 1.23; see perf_crash_windows.go.
func initCrashLog() {}
