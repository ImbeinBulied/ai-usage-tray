package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"
)

// Optional diagnostics: set AI_USAGE_TRAY_PERF_LOG=/path/to/log.txt to append
// timestamped durations for startup, provider refreshes, local scans, and
// unusually slow paints. Disabled (a single nil check) by default.
var perfLogPath = strings.TrimSpace(os.Getenv("AI_USAGE_TRAY_PERF_LOG"))

var perfLogMu sync.Mutex
var perfStart = time.Now()

func appDataDir() string {
	dir := os.Getenv("LOCALAPPDATA")
	if dir == "" {
		cfg, err := os.UserConfigDir()
		if err != nil {
			return ""
		}
		dir = cfg
	}
	return filepath.Join(dir, "AI Usage Tray")
}

// exitLog appends process-lifecycle diagnostics (start, quit paths, panics)
// to tray-exit.log in the app data directory. Unlike perfLog it is always on:
// exits are rare, and the common case writes nothing. Mirrors the Linux
// exit-path logging so a silent disappearance names its cause on both OSes.
func exitLog(format string, args ...any) {
	dir := appDataDir()
	if dir == "" {
		return
	}
	path := filepath.Join(dir, "tray-exit.log")
	line := time.Now().Format("2006-01-02 15:04:05.000") + " " + fmt.Sprintf(format, args...) + "\n"
	perfLogMu.Lock()
	defer perfLogMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
		if f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			_, _ = f.WriteString(line)
			_ = f.Close()
		}
	}
}

// logPanic records a recovered panic with its stack. Call it from a deferred
// func as: defer func() { if r := recover(); r != nil { logPanic(name, r) } }()
func logPanic(name string, r any) {
	exitLog("PANIC in %s: %v\n%s", name, r, debug.Stack())
}

func perfLog(format string, args ...any) {
	if perfLogPath == "" {
		return
	}
	line := fmt.Sprintf("%s (+%s) %s\n",
		time.Now().Format("15:04:05.000"),
		time.Since(perfStart).Round(time.Millisecond), fmt.Sprintf(format, args...))
	perfLogMu.Lock()
	defer perfLogMu.Unlock()
	if f, err := os.OpenFile(perfLogPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		_, _ = f.WriteString(line)
		_ = f.Close()
	}
}
