package main

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestPaceVerdictUsesFullBillingCycle(t *testing.T) {
	reset := time.Date(2027, 1, 10, 17, 0, 10, 0, time.UTC)
	now := time.Date(2026, 12, 13, 5, 15, 0, 0, time.UTC) // 11 AM Nepal, halfway through day 3
	q := quota{Left: 97, Reset: reset, Length: 31 * allocationDay}

	budget, ok := q.allowance(now)
	if !ok {
		t.Fatal("expected an allowance for an active monthly window")
	}
	ideal := 100 * float64(reset.Sub(now)) / float64(q.Length)
	shortfall, excess := budget.variance(q.Left)
	if math.Abs(shortfall-(q.Left-ideal)) > 1e-9 || excess != 0 {
		t.Fatalf("expected %.2f%% under pace, got under=%.2f over=%.2f", q.Left-ideal, shortfall, excess)
	}
	label, _ := pacePresentation(q.Left, budget)
	if !strings.Contains(label, "under pace") {
		t.Fatalf("expected a full-cycle under-pace verdict, got %q", label)
	}

	onTrack := q
	onTrack.Left = ideal
	trackBudget, ok := onTrack.allowance(now)
	if !ok {
		t.Fatal("expected an allowance for an on-track quota")
	}
	if shortfall, excess := trackBudget.variance(onTrack.Left); shortfall != 0 || excess != 0 {
		t.Fatalf("expected on pace at the even-pace remainder, got under=%.2f over=%.2f", shortfall, excess)
	}

	behind := q
	behind.Left = ideal - 5
	behindBudget, ok := behind.allowance(now)
	if !ok {
		t.Fatal("expected an allowance for a behind-pace quota")
	}
	if _, excess := behindBudget.variance(behind.Left); math.Abs(excess-5) > 1e-9 {
		t.Fatalf("expected 5%% over pace, got %.2f", excess)
	}
}

func TestOpenCodeMonthlyWindowSpansCalendarDays(t *testing.T) {
	cases := []struct {
		reset time.Time
		want  time.Duration
	}{
		{time.Date(2027, 1, 10, 17, 0, 10, 0, time.UTC), 31 * allocationDay},  // Dec 10 -> Jan 10
		{time.Date(2026, 12, 10, 17, 0, 10, 0, time.UTC), 30 * allocationDay}, // Nov 10 -> Dec 10
		{time.Date(2026, 3, 10, 17, 0, 10, 0, time.UTC), 28 * allocationDay},  // Feb 10 -> Mar 10
	}
	for _, tc := range cases {
		key, got := openCodeWindow("monthly", tc.reset)
		if key != "OpenCode Go/Monthly" || got != tc.want {
			t.Errorf("reset %s: got %q, %v; want OpenCode Go/Monthly, %v", tc.reset, key, got, tc.want)
		}
	}
}
