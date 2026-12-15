package main

import (
	"fmt"
	"os"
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
