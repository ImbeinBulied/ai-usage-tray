//go:build perfbench

package main

import (
	"fmt"
	"testing"
	"time"
)

// Manual perf harness against the real local data stores. Run with:
//
//	go test -tags perfbench -run TestPerfLocalScans -v -count=1 .
//
// Not part of the normal test suite.
func TestPerfLocalScans(t *testing.T) {
	now := time.Now()
	loc := now.Location()
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	monthEnd := month.AddDate(0, 1, 0)

	report := func(name string, fn func()) {
		start := time.Now()
		fn()
		fmt.Printf("PERF %-28s %8.1fms\n", name, float64(time.Since(start).Microseconds())/1000)
	}

	for i := 0; i < 3; i++ {
		fmt.Printf("--- iteration %d ---\n", i+1)
		report("loadMonthlyTokens", func() { loadMonthlyTokens(now) })
		report("loadLiveTPS", func() { loadLiveTPS(now) })
		report("scanCodexSessionTokens", func() { scanCodexSessionTokens(codexSessionsDir(), month, time.Time{}) })
		report("scanCodexTPS", func() { scanCodexTPS(codexSessionsDir(), 40) })
		if p := openCodeDBFile(); p != "" {
			report("scanOpenCodeTPS", func() { scanOpenCodeTPS(p, openCodeLiveScanLimit) })
			report("scanOpenCodeTokenDelta", func() { scanOpenCodeTokenDelta(p, month, monthEnd, time.Time{}, loc) })
		}
		if p := t3StateDBFile(); p != "" {
			report("scanAntigravityTPS", func() { scanAntigravityTPS(p, 200) })
			report("scanAntigravityTokenDelta", func() { scanAntigravityTokenDelta(p, month, monthEnd, time.Time{}, loc) })
		}
		report("scanAntigravityCLITokenDelta", func() {
			scanAntigravityCLITokenDelta(antigravityCLIConversationsDir(), month, monthEnd, time.Time{}, loc)
		})
	}
}
