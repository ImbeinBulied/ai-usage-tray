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

func TestRefreshScheduleRetryBackoff(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var schedule refreshSchedule
	checked := schedule.start(t0, true)

	// Antigravity fails on boot while Codex and OpenCode succeed.
	schedule.finish(t0, checked, refreshSelection{true, true, false})
	if next := schedule.next(); !next.Equal(t0.Add(5 * time.Second)) {
		t.Fatalf("first retry: got %v, want %v", next, t0.Add(5*time.Second))
	}
	if got := schedule.start(t0.Add(5*time.Second), false); got != (refreshSelection{false, false, true}) {
		t.Fatalf("expected only Antigravity to retry at 5s, got %v", got)
	}

	// Second failure backs off to 10s.
	t1 := t0.Add(5 * time.Second)
	schedule.finish(t1, refreshSelection{false, false, true}, refreshSelection{})
	if next := schedule.next(); !next.Equal(t1.Add(10 * time.Second)) {
		t.Fatalf("second retry: got %v, want %v", next, t1.Add(10*time.Second))
	}

	// Recovery resets Antigravity back to 5m; next due becomes Codex/OpenCode at t0+1m.
	t2 := t1.Add(10 * time.Second)
	schedule.finish(t2, refreshSelection{false, false, true}, refreshSelection{false, false, true})
	if next := schedule.next(); !next.Equal(t0.Add(time.Minute)) {
		t.Fatalf("after recovery: got %v, want %v", next, t0.Add(time.Minute))
	}
}
