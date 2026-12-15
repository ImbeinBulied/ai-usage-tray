package main

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestCarriedSurplusShowsInBadgeNotLeftToday(t *testing.T) {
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
		// LEFT TODAY is the fresh allowance minus today's spend; the badge
		// alone carries the surplus. Spending the surplus first (for pace)
		// does not shelter LEFT TODAY.
		{"start of day", 0, 7.285714, 0, allowance},
		{"surplus used up", carry, 0, 0, allowance - carry},
		{"half the fresh allowance spent", allowance / 2, carry - allowance/2, 0, allowance / 2},
		{"surplus and half allowance spent", carry + allowance/2, 0, 0, 0},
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

func TestPaceFloorIsTheMeterMarkerAndVerdictBoundary(t *testing.T) {
	reset := time.Date(2026, 12, 20, 4, 21, 29, 0, time.UTC)
	boundary := time.Date(2026, 12, 14, 4, 21, 29, 0, time.UTC)
	now := boundary.Add(40 * time.Minute)

	plan := pacePlan{Reset: reset, Length: 7 * allocationDay, Day: 1, OpeningLeft: 93, PerDay: 100.0 / 7, LastLeft: 93, LastSeen: boundary}
	q := quota{Left: 93, Reset: reset, Length: 7 * allocationDay, Plan: &plan}
	budget, ok := q.allowance(now)
	if !ok {
		t.Fatal("expected an allowance for an active weekly window")
	}
	// Opening 93 against an even-pace ideal of 85.7: 7.3 carried in. The
	// marker must sit at the end-of-day on-pace floor (71.4, the even-pace
	// remainder after day 1), not at opening minus today's allowance alone
	// (78.7).
	if got := budget.paceFloor(); math.Abs(got-100*5.0/7) > 1e-9 {
		t.Fatalf("expected pace floor %.2f, got %.2f (carry %.2f)", 100*5.0/7, got, budget.carry)
	}
	for left := budget.beforeToday; left >= 0; left -= 0.37 {
		_, over := budget.variance(left)
		if (over > 1e-9) != (left < budget.paceFloor()-1e-9) {
			t.Fatalf("left %.2f: over pace %v does not match floor %.2f", left, over, budget.paceFloor())
		}
		// LEFT TODAY tracks only today's fresh spend, never the carryover:
		// it reaches zero exactly when perDay has been spent today, even
		// though the badge may still show carried surplus remaining.
		spentToday := max(0, budget.beforeToday-left)
		if got, want := budget.leftToday(left), max(0, min(left, budget.perDay-spentToday)); math.Abs(got-want) > 1e-9 {
			t.Fatalf("left %.2f: expected fresh left today %.2f, got %.2f", left, want, got)
		}
	}

	// On the final day any carried surplus can be spent to zero, so the
	// floor is the end of the bar.
	finalPlan := pacePlan{Reset: reset, Length: 7 * allocationDay, Day: 6, OpeningLeft: 94, PerDay: 100.0 / 7, LastLeft: 93, LastSeen: boundary}
	finalQ := quota{Left: 93, Reset: reset, Length: 7 * allocationDay, Plan: &finalPlan}
	finalBudget, ok := finalQ.allowance(now.Add(5 * allocationDay))
	if !ok {
		t.Fatal("expected an allowance on the final day")
	}
	if got := finalBudget.paceFloor(); got != 0 {
		t.Fatalf("expected pace floor 0 on the final day, got %.2f", got)
	}

	// A deficit against the even-pace ideal is carried into the badge and
	// the floor: opening 80 sits 5.7 below the day-1 ideal (85.7), so the
	// floor is the ideal end-of-day remainder (71.4) instead of the bare
	// endpoint (65.7). LEFT TODAY stays the full fresh allowance.
	deficitPlan := pacePlan{Reset: reset, Length: 7 * allocationDay, Day: 1, OpeningLeft: 80, PerDay: 100.0 / 7, LastLeft: 80, LastSeen: boundary}
	deficitQ := quota{Left: 80, Reset: reset, Length: 7 * allocationDay, Plan: &deficitPlan}
	deficitBudget, ok := deficitQ.allowance(now)
	if !ok {
		t.Fatal("expected an allowance for a deficit window")
	}
	if math.Abs(deficitBudget.carry-(80-100*6.0/7)) > 1e-9 {
		t.Fatalf("expected signed carry %.2f, got %.2f", 80-100*6.0/7, deficitBudget.carry)
	}
	if got := deficitBudget.paceFloor(); math.Abs(got-100*5.0/7) > 1e-9 {
		t.Fatalf("expected pace floor %.2f for a deficit window, got %.2f", 100*5.0/7, got)
	}
	if got := deficitBudget.leftToday(80); math.Abs(got-100.0/7) > 1e-9 {
		t.Fatalf("expected the full fresh allowance (%.2f) left today despite the deficit, got %.2f", 100.0/7, got)
	}
}

func TestDeficitShowsInBadgeNotLeftToday(t *testing.T) {
	reset := time.Date(2026, 12, 20, 4, 21, 29, 0, time.UTC)
	boundary := time.Date(2026, 12, 14, 4, 21, 29, 0, time.UTC) // day-1 boundary, ideal 85.7
	now := boundary.Add(40 * time.Minute)
	perDay := 100.0 / 7

	// Day 0 overspent by 10: opening 75.7 against an ideal of 85.7.
	plan := pacePlan{Reset: reset, Length: 7 * allocationDay, Day: 1, OpeningLeft: 100*6.0/7 - 10, PerDay: perDay, LastLeft: 100*6.0/7 - 10, LastSeen: boundary}
	q := quota{Left: 100*6.0/7 - 10, Reset: reset, Length: 7 * allocationDay, Plan: &plan}
	budget, ok := q.allowance(now)
	if !ok || math.Abs(budget.carry+10) > 1e-9 {
		t.Fatalf("expected signed carry -10, got %+v ok=%v", budget, ok)
	}
	// The deficit lives in the badge and the cumulative marker only:
	// LEFT TODAY is the full fresh allowance at the start of the day, and
	// the badge still reads on pace (spending stays within perDay−10 of
	// the cumulative line today).
	if got := budget.leftToday(q.Left); math.Abs(got-perDay) > 1e-9 {
		t.Fatalf("expected the full fresh allowance %.2f left today, got %.2f", perDay, got)
	}
	if under, over := budget.variance(q.Left); under != 0 || over != 0 {
		t.Fatalf("expected on pace at day start, got under=%.2f over=%.2f", under, over)
	}
	// Reaching the cumulative marker (spent perDay−10 today) leaves the
	// fresh allowance at 10: the marker and LEFT TODAY are separate
	// signals by design.
	atFloor := q
	atFloor.Left = budget.paceFloor()
	floorBudget, _ := atFloor.allowance(now)
	if got := floorBudget.leftToday(atFloor.Left); math.Abs(got-10) > 1e-9 {
		t.Fatalf("expected %.2f fresh left today at the cumulative marker, got %.2f", 10.0, got)
	}
	if _, over := floorBudget.variance(atFloor.Left); over > 1e-9 {
		t.Fatalf("expected on pace at the floor, got over=%.2f", over)
	}
	past := q
	past.Left = budget.paceFloor() - 1
	pastBudget, _ := past.allowance(now)
	if _, over := pastBudget.variance(past.Left); math.Abs(over-1) > 1e-9 {
		t.Fatalf("expected 1%% over pace past the floor, got %.2f", over)
	}
	if got := pastBudget.leftToday(past.Left); math.Abs(got-9) > 1e-9 {
		t.Fatalf("expected %.2f fresh left today past the marker, got %.2f", 9.0, got)
	}

	// A deficit larger than today's allowance reads over pace in the badge
	// from the start of the day, while LEFT TODAY still shows the full
	// fresh allowance — the two sections are deliberately independent.
	bigPlan := pacePlan{Reset: reset, Length: 7 * allocationDay, Day: 1, OpeningLeft: 50, PerDay: perDay, LastLeft: 50, LastSeen: boundary}
	bigQ := quota{Left: 50, Reset: reset, Length: 7 * allocationDay, Plan: &bigPlan}
	bigBudget, ok := bigQ.allowance(now)
	if !ok {
		t.Fatal("expected an allowance for a deep-deficit window")
	}
	if got := bigBudget.leftToday(50); math.Abs(got-perDay) > 1e-9 {
		t.Fatalf("expected the full fresh allowance %.2f left today despite a deep deficit, got %.2f", perDay, got)
	}
	if _, over := bigBudget.variance(50); math.Abs(over-(100*5.0/7-50)) > 1e-9 {
		t.Fatalf("expected %.2f over pace, got %.2f", 100*5.0/7-50, over)
	}

	// On the final day the fresh allowance is capped at the actual
	// balance: opening 4.3 against an ideal of 14.3 shows exactly 4.3,
	// never more than remains.
	finalPlan := pacePlan{Reset: reset, Length: 7 * allocationDay, Day: 6, OpeningLeft: perDay - 10, PerDay: perDay, LastLeft: perDay - 10, LastSeen: boundary}
	finalQ := quota{Left: perDay - 10, Reset: reset, Length: 7 * allocationDay, Plan: &finalPlan}
	finalBudget, ok := finalQ.allowance(now.Add(5 * allocationDay))
	if !ok {
		t.Fatal("expected an allowance on the final day")
	}
	if got := finalBudget.leftToday(finalQ.Left); math.Abs(got-(perDay-10)) > 1e-9 || got > finalQ.Left+1e-9 {
		t.Fatalf("expected left today to equal the balance %.2f, got %.2f", perDay-10, got)
	}
	if got := finalBudget.paceFloor(); got != 0 {
		t.Fatalf("expected pace floor 0 on the final day, got %.2f", got)
	}
}

func TestMissedRolloverOpeningEstimateDoesNotSkewVerdictOrMarker(t *testing.T) {
	reset := time.Date(2026, 12, 20, 4, 21, 29, 0, time.UTC)
	start := reset.Add(-7 * allocationDay)
	boundary := start.Add(allocationDay) // day-1 boundary
	now := boundary.Add(3 * time.Hour)
	perDay := 100.0 / 7

	// True day-1 opening was 93; 5 was spent before the tray next ran, so
	// the first reading of the day is 88 with a stale day-0 plan whose last
	// sample is 3h before the boundary (outside the 2-minute window).
	stale := pacePlan{Reset: reset, Length: 7 * allocationDay, Day: 0, OpeningLeft: 100, PerDay: perDay, LastLeft: 95, LastSeen: boundary.Add(-3 * time.Hour)}
	missed := quota{Left: 88, Reset: reset, Length: 7 * allocationDay, Plan: &stale}
	missedBudget, ok := missed.allowance(now)
	if !ok {
		t.Fatal("expected an allowance after a missed rollover")
	}
	if missedBudget.beforeToday != 88 {
		t.Fatalf("expected the opening estimate to be the first reading (88), got %.2f", missedBudget.beforeToday)
	}

	accurate := pacePlan{Reset: reset, Length: 7 * allocationDay, Day: 1, OpeningLeft: 93, PerDay: perDay, LastLeft: 88, LastSeen: now}
	truth := quota{Left: 88, Reset: reset, Length: 7 * allocationDay, Plan: &accurate}
	truthBudget, ok := truth.allowance(now)
	if !ok {
		t.Fatal("expected an allowance for the accurate plan")
	}

	// The estimate only splits beforeToday/carry; the verdict (PACE
	// carryover) and the cumulative marker must match the accurate opening.
	mUnder, mOver := missedBudget.variance(88)
	tUnder, tOver := truthBudget.variance(88)
	if math.Abs(mUnder-tUnder) > 1e-9 || math.Abs(mOver-tOver) > 1e-9 {
		t.Fatalf("verdict differs: missed under=%.2f over=%.2f, accurate under=%.2f over=%.2f", mUnder, mOver, tUnder, tOver)
	}
	if got, want := missedBudget.paceFloor(), truthBudget.paceFloor(); math.Abs(got-want) > 1e-9 {
		t.Fatalf("pace floor differs: missed %.4f, accurate %.4f", got, want)
	}
	// LEFT TODAY is the one figure that needs today's opening (spend today
	// = opening − left), so on a missed-rollover day it reflects the
	// estimate: the 5 spent before the first reading is not counted yet.
	if got, want := missedBudget.leftToday(88), perDay; math.Abs(got-want) > 1e-9 {
		t.Fatalf("missed-rollover left today: expected the estimate-based %.4f, got %.4f", want, got)
	}
	if got, want := truthBudget.leftToday(88), perDay-5; math.Abs(got-want) > 1e-9 {
		t.Fatalf("accurate left today: expected %.4f, got %.4f", want, got)
	}
}

func TestPaceMarkerIsTheCumulativeSchedule(t *testing.T) {
	reset := time.Date(2026, 12, 20, 4, 21, 29, 0, time.UTC)
	start := reset.Add(-7 * allocationDay)
	perDay := 100.0 / 7

	// The marker is the cumulative schedule: by the end of day d (0-based),
	// (d+1) daily allowances should have been consumed counting every
	// previous day — weekly day 2 ends at 28.6% used (71.4% remaining) —
	// whatever was actually spent. Unused, surplus and deficit openings
	// all sit on the same mark.
	for _, tc := range []struct {
		name     string
		day      int
		opening  float64
		left     float64
		wantUsed float64 // cumulative consumption by end of today
	}{
		{"day 1 opening", 0, 100, 100, perDay},
		{"day 2 after an unused day 1", 1, 100, 100, 2 * perDay},
		{"day 2 with surplus", 1, 93, 93, 2 * perDay},
		{"day 2 with deficit", 1, 50, 50, 2 * perDay},
		{"day 4 mid-cycle", 3, 58, 57, 4 * perDay},
		{"final day", 6, 94, 93, 100},
	} {
		now := start.Add(time.Duration(tc.day)*allocationDay + 40*time.Minute)
		plan := pacePlan{Reset: reset, Length: 7 * allocationDay, Day: tc.day, OpeningLeft: tc.opening, PerDay: perDay, LastLeft: tc.left, LastSeen: now}
		q := quota{Left: tc.left, Reset: reset, Length: 7 * allocationDay, Plan: &plan}
		budget, ok := q.allowance(now)
		if !ok {
			t.Fatalf("%s: expected an allowance", tc.name)
		}
		if got := 100 - budget.paceFloor(); math.Abs(got-tc.wantUsed) > 1e-9 {
			t.Errorf("%s: expected marker at %.2f%% used, got %.2f%% used (floor %.2f%% remaining)", tc.name, tc.wantUsed, got, budget.paceFloor())
		}
	}

	// Monthly windows accumulate the same way: day 5 (index 4) of 31 ends
	// at 5 daily allowances consumed.
	mReset := time.Date(2027, 1, 10, 17, 0, 10, 0, time.UTC)
	mStart := mReset.Add(-31 * allocationDay)
	mNow := mStart.Add(4*allocationDay + 40*time.Minute)
	mPlan := pacePlan{Reset: mReset, Length: 31 * allocationDay, Day: 4, OpeningLeft: 95, PerDay: 100.0 / 31, LastLeft: 92, LastSeen: mNow}
	mQ := quota{Left: 92, Reset: mReset, Length: 31 * allocationDay, Plan: &mPlan}
	mBudget, ok := mQ.allowance(mNow)
	if !ok {
		t.Fatal("expected a monthly allowance")
	}
	if got := 100 - mBudget.paceFloor(); math.Abs(got-5*100.0/31) > 1e-9 {
		t.Errorf("monthly: expected marker at %.2f%% used, got %.2f%% used", 5*100.0/31, got)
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
