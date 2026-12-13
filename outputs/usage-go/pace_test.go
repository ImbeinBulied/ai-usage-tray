package main

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestCarriedSurplusIsSpentBeforeDailyAllowance(t *testing.T) {
	reset := time.Date(2026, 12, 20, 4, 21, 29, 0, time.UTC)
	boundary := time.Date(2026, 12, 14, 4, 21, 29, 0, time.UTC)
	now := boundary.Add(40 * time.Minute)
	allowance := 100.0 / 7
	carry := 93 - 100*6.0/7 // 7% spent on day 0 against a 14.3% allowance

	plan := pacePlan{Reset: reset, Length: 7 * allocationDay, Day: 1, OpeningLeft: 93, PerDay: allowance, LastLeft: 93, LastSeen: boundary}
	q := quota{Left: 93, Reset: reset, Length: 7 * allocationDay, Plan: &plan}
	budget, ok := q.allowance(now)
	if !ok {
		t.Fatal("expected an allowance for an active weekly window")
	}
	if math.Abs(budget.carry-carry) > 1e-9 || math.Abs(budget.perDay-allowance) > 1e-9 {
		t.Fatalf("expected carry %.2f and allowance %.2f, got %.2f and %.2f", carry, allowance, budget.carry, budget.perDay)
	}

	for _, tc := range []struct {
		name      string
		spent     float64
		under     float64
		over      float64
		leftToday float64
	}{
		{"start of day", 0, 7.285714, 0, allowance},
		{"surplus used up", carry, 0, 0, allowance},
		{"allowance half spent", carry + allowance/2, 0, 0, allowance / 2},
		{"allowance spent", carry + allowance, 0, 0, 0},
		{"past allowance", carry + allowance + 3, 0, 3, 0},
	} {
		current := q
		current.Left = 93 - tc.spent
		b, ok := current.allowance(now)
		if !ok {
			t.Fatalf("%s: expected an allowance", tc.name)
		}
		under, over := b.variance(current.Left)
		if math.Abs(under-tc.under) > 1e-6 || math.Abs(over-tc.over) > 1e-6 {
			t.Errorf("%s: expected under=%.2f over=%.2f, got under=%.2f over=%.2f", tc.name, tc.under, tc.over, under, over)
		}
		if got := b.leftToday(current.Left); math.Abs(got-tc.leftToday) > 1e-6 {
			t.Errorf("%s: expected left today %.2f, got %.2f", tc.name, tc.leftToday, got)
		}
	}

	label, _ := pacePresentation(q.Left, budget)
	if !strings.Contains(label, "under pace") {
		t.Fatalf("expected carried surplus to read as under pace, got %q", label)
	}
}

func TestSyntheticOpeningBelowLiveBalanceKeepsCarriedSurplus(t *testing.T) {
	// Day 1 (second day) of a weekly window, 90% left against an even-pace
	// ideal of 85.7% at the boundary: 4.3% banked from day 0.
	reset := time.Date(2026, 12, 19, 4, 17, 17, 0, time.UTC)
	now := time.Date(2026, 12, 13, 6, 40, 0, 0, time.UTC)
	ideal := 100 - 100.0/7
	stalePlan := pacePlan{Reset: reset, Length: 7 * allocationDay, Day: 1, OpeningLeft: ideal, PerDay: 100.0 / 7, LastLeft: 90, LastSeen: now.Add(-time.Minute)}

	for _, tc := range []struct {
		name      string
		plan      *pacePlan
		left      float64
		before    float64
		under     float64
		leftToday float64
	}{
		{"no saved plan", nil, 90, 90, 90 - ideal, 100.0 / 7},
		{"persisted synthetic plan", &stalePlan, 90, 90, 90 - ideal, 100.0 / 7},
		{"below ideal unchanged", nil, 80, ideal, 0, 100.0/7 - (ideal - 80)},
	} {
		q := quota{Left: tc.left, Reset: reset, Length: 7 * allocationDay, Plan: tc.plan}
		budget, ok := q.allowance(now)
		if !ok {
			t.Fatalf("%s: expected an allowance", tc.name)
		}
		if budget.beforeToday != tc.before {
			t.Errorf("%s: expected opening %.4f, got %.4f", tc.name, tc.before, budget.beforeToday)
		}
		if under, over := budget.variance(tc.left); math.Abs(under-tc.under) > 1e-6 || over != 0 {
			t.Errorf("%s: expected under=%.4f over=0, got under=%.4f over=%.4f", tc.name, tc.under, under, over)
		}
		if got := budget.leftToday(tc.left); math.Abs(got-tc.leftToday) > 1e-6 {
			t.Errorf("%s: expected left today %.4f, got %.4f", tc.name, tc.leftToday, got)
		}
		if tc.left == 90 {
			if label, _ := pacePresentation(tc.left, budget); label != "4.3% under pace" {
				t.Errorf("%s: expected 4.3%% under pace, got %q", tc.name, label)
			}
		}
	}
}

func TestMonthlyAllowanceIsTheEvenDailyRate(t *testing.T) {
	reset := time.Date(2027, 1, 10, 17, 0, 10, 0, time.UTC)
	now := time.Date(2026, 12, 13, 5, 45, 0, 0, time.UTC)
	plan := pacePlan{Reset: reset, Length: 31 * allocationDay, Day: 2, OpeningLeft: 97, PerDay: 97.0 / 29, LastLeft: 97, LastSeen: now}
	q := quota{Left: 97, Reset: reset, Length: 31 * allocationDay, Plan: &plan}

	budget, ok := q.allowance(now)
	if !ok {
		t.Fatal("expected an allowance for an active monthly window")
	}
	// A day-2 rollover keeps the flat 100/31 rate; last cycle's re-spread value
	// is not carried into the allowance itself.
	wantCarry := 97 - 100*float64(29)/31
	if math.Abs(budget.carry-wantCarry) > 1e-9 || math.Abs(budget.perDay-100.0/31) > 1e-9 {
		t.Fatalf("expected carry %.2f and rate %.2f, got %.2f and %.2f", wantCarry, 100.0/31, budget.carry, budget.perDay)
	}
	if under, over := budget.variance(q.Left); math.Abs(under-wantCarry) > 1e-9 || over != 0 {
		t.Fatalf("expected %.2f%% under pace, got under=%.2f over=%.2f", wantCarry, under, over)
	}
	if got := budget.leftToday(q.Left); math.Abs(got-100.0/31) > 1e-9 {
		t.Fatalf("expected the full daily allowance to remain, got %.2f", got)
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
