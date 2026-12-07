package main

import (
	"testing"
	"time"
)

func TestRefreshSchedule(t *testing.T) {
	start := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	var schedule refreshSchedule
	if got := schedule.start(start, false); got != allProviders {
		t.Fatalf("startup: %v", got)
	}
	for minute := 1; minute <= 5; minute++ {
		now := start.Add(time.Duration(minute) * time.Minute)
		if next := schedule.next(); !next.Equal(now) {
			t.Fatalf("next automatic check: got %v, want %v", next, now)
		}
		if got, want := schedule.start(now, false), (refreshSelection{true, true, minute == 5}); got != want {
			t.Fatalf("minute %d: got %v, want %v", minute, got, want)
		}
	}
	manual := start.Add(5*time.Minute + 20*time.Second)
	if got := schedule.start(manual, true); got != allProviders {
		t.Fatalf("manual refresh: %v", got)
	}
	if got := schedule.start(start.Add(10*time.Minute), false); got[2] {
		t.Fatalf("Antigravity ran early after manual refresh: %v", got)
	}
	if got := schedule.start(manual.Add(5*time.Minute), false); !got[2] {
		t.Fatalf("Antigravity was skipped five minutes after manual refresh: %v", got)
	}
}
