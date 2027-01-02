package main

import (
	"math"
	"path/filepath"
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
			if label, _ := pacePresentation(tc.left, budget); label != "4.29% under pace" {
				t.Errorf("%s: expected 4.29%% under pace, got %q", tc.name, label)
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
		under, over := budget.variance(left)
		if (over > 1e-9) != (left < budget.paceFloor()-1e-9) {
			t.Fatalf("left %.2f: over pace %v does not match floor %.2f", left, over, budget.paceFloor())
		}
		if over == 0 && math.Abs((under+budget.leftToday(left))-(left-budget.paceFloor())) > 1e-6 {
			t.Fatalf("left %.2f: under+leftToday %.2f does not reach the pace floor %.2f", left, under+budget.leftToday(left), budget.paceFloor())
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

	// A deficit against the even-pace ideal is carried too: opening 80 sits
	// 5.7 below the day-1 ideal (85.7), so today's allowance shrinks by that
	// much and the floor rises to the ideal end-of-day remainder (71.4)
	// instead of the bare endpoint (65.7).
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
	if got := deficitBudget.leftToday(80); math.Abs(got-(100.0/7-(100*6.0/7-80))) > 1e-9 {
		t.Fatalf("expected left today %.2f after repaying the deficit first, got %.2f", 100.0/7-(100*6.0/7-80), got)
	}
}

func TestDeficitReducesTodaysAllowance(t *testing.T) {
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
	// Only perDay−10 can be spent today before dipping below the even-pace
	// line; the badge still reads on pace at the start of the day.
	if got := budget.leftToday(q.Left); math.Abs(got-(perDay-10)) > 1e-9 {
		t.Fatalf("expected %.2f left today, got %.2f", perDay-10, got)
	}
	if under, over := budget.variance(q.Left); under != 0 || over != 0 {
		t.Fatalf("expected on pace at day start, got under=%.2f over=%.2f", under, over)
	}
	atFloor := q
	atFloor.Left = budget.paceFloor()
	floorBudget, _ := atFloor.allowance(now)
	if got := floorBudget.leftToday(atFloor.Left); got > 1e-9 {
		t.Fatalf("expected nothing left at the pace floor, got %.2f", got)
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

	// A deficit larger than today's allowance leaves nothing to spend and
	// reads over pace from the start of the day.
	bigPlan := pacePlan{Reset: reset, Length: 7 * allocationDay, Day: 1, OpeningLeft: 50, PerDay: perDay, LastLeft: 50, LastSeen: boundary}
	bigQ := quota{Left: 50, Reset: reset, Length: 7 * allocationDay, Plan: &bigPlan}
	bigBudget, ok := bigQ.allowance(now)
	if !ok {
		t.Fatal("expected an allowance for a deep-deficit window")
	}
	if got := bigBudget.leftToday(50); got != 0 {
		t.Fatalf("expected 0 left today with a deep deficit, got %.2f", got)
	}
	if _, over := bigBudget.variance(50); math.Abs(over-(100*5.0/7-50)) > 1e-9 {
		t.Fatalf("expected %.2f over pace, got %.2f", 100*5.0/7-50, over)
	}

	// On the final day a deficit cannot push left-today above the actual
	// balance: opening 4.3 against an ideal of 14.3 leaves exactly 4.3.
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

func TestMissedRolloverOpeningEstimateDoesNotSkewVerdict(t *testing.T) {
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

	// The estimate only splits beforeToday/carry; every displayed figure
	// must match the accurate opening.
	mUnder, mOver := missedBudget.variance(88)
	tUnder, tOver := truthBudget.variance(88)
	if math.Abs(mUnder-tUnder) > 1e-9 || math.Abs(mOver-tOver) > 1e-9 {
		t.Fatalf("verdict differs: missed under=%.2f over=%.2f, accurate under=%.2f over=%.2f", mUnder, mOver, tUnder, tOver)
	}
	if got, want := missedBudget.leftToday(88), truthBudget.leftToday(88); math.Abs(got-want) > 1e-9 {
		t.Fatalf("left today differs: missed %.4f, accurate %.4f", got, want)
	}
	if got, want := missedBudget.paceFloor(), truthBudget.paceFloor(); math.Abs(got-want) > 1e-9 {
		t.Fatalf("pace floor differs: missed %.4f, accurate %.4f", got, want)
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

func TestMonthlyPaceUsesSuccessiveAPIResets(t *testing.T) {
	origPos, origPlans := positionFile, plans
	t.Cleanup(func() {
		positionFile = origPos
		plans = origPlans
	})
	positionFile = filepath.Join(t.TempDir(), "position.txt")

	// The calendar fallback for a Feb 28 reset would start on Jan 28 and
	// span 31 days. The previous API reset was Jan 31, so the observed
	// reset to reset span for this cycle is 28 days and pace must use it.
	previousReset := time.Date(2027, 1, 31, 17, 0, 10, 0, time.UTC)
	reset := time.Date(2027, 2, 28, 17, 0, 10, 0, time.UTC)
	now := previousReset.Add(40 * time.Minute)
	const key = "OpenCode Go/Monthly"
	plans = map[string]pacePlan{
		key: {
			Reset:       previousReset,
			WindowStart: time.Date(2026, 12, 31, 17, 0, 10, 0, time.UTC),
			Length:      31 * allocationDay,
			Day:         30,
			OpeningLeft: 4,
			PerDay:      100.0 / 31,
			LastLeft:    0,
			LastSeen:    previousReset.Add(-time.Hour),
		},
	}
	updates := quotas{key: {Left: 90, Reset: reset, Length: 31 * allocationDay}}
	rememberPacePlans(updates, now)

	plan := plans[key]
	q := updates[key]
	if plan.Length != 28*allocationDay || !plan.WindowStart.Equal(previousReset) {
		t.Fatalf("expected a 28 day window starting at the previous reset, got %+v", plan)
	}
	if q.Length != plan.Length || q.Plan == nil {
		t.Fatalf("expected the quota to carry the resolved window, got %+v", q)
	}
	budget, ok := q.allowance(now)
	if !ok {
		t.Fatal("expected an allowance for the new monthly window")
	}
	if math.Abs(budget.perDay-100.0/28) > 1e-9 {
		t.Fatalf("expected a daily allowance of %.4f, got %.4f", 100.0/28, budget.perDay)
	}
	if got, want := budget.paceFloor(), 100-100.0/28; math.Abs(got-want) > 1e-9 {
		t.Fatalf("expected pace floor %.4f, got %.4f", want, got)
	}

	// A later reading in the same cycle keeps the resolved span even
	// though the provider fallback length on the quota is still 31 days.
	again, ok := q.planAt(plan, now.Add(time.Hour))
	if !ok || again.Length != 28*allocationDay || !again.WindowStart.Equal(previousReset) {
		t.Fatalf("expected the same cycle span to be preserved, got %+v ok=%v", again, ok)
	}
}

func TestMonthlyPaceFallsBackUntilPreviousResetIsObserved(t *testing.T) {
	reset := time.Date(2027, 1, 10, 17, 0, 10, 0, time.UTC)
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	q := quota{Left: 92, Reset: reset, Length: 31 * allocationDay}

	plan, ok := q.planAt(pacePlan{}, now)
	if !ok {
		t.Fatal("expected a fallback pace plan")
	}
	wantStart := time.Date(2026, 12, 10, 17, 0, 10, 0, time.UTC)
	if plan.Length != 31*allocationDay || !plan.WindowStart.Equal(wantStart) || plan.Day != 4 {
		t.Fatalf("expected the 31 day fallback window, got %+v", plan)
	}
}

func TestMonthlyPaceRejectsSkippedResetGap(t *testing.T) {
	// The previous observed reset is Jan 10 and the current reset is
	// Mar 10. The Feb 10 reset was missed so the 59 day candidate span
	// must not be treated as one monthly window.
	previous := pacePlan{
		Reset:    time.Date(2027, 1, 10, 17, 0, 10, 0, time.UTC),
		Length:   31 * allocationDay,
		Day:      30,
		LastSeen: time.Date(2027, 1, 10, 16, 0, 10, 0, time.UTC),
	}
	reset := time.Date(2027, 3, 10, 17, 0, 10, 0, time.UTC)
	now := time.Date(2027, 2, 15, 18, 0, 10, 0, time.UTC)
	q := quota{Left: 80, Reset: reset, Length: 28 * allocationDay}

	plan, ok := q.planAt(previous, now)
	if !ok {
		t.Fatal("expected a fallback pace plan after a skipped reset")
	}
	wantStart := time.Date(2027, 2, 10, 17, 0, 10, 0, time.UTC)
	if plan.Length != 28*allocationDay || !plan.WindowStart.Equal(wantStart) || plan.Day != 5 {
		t.Fatalf("expected the current 28 day window, got %+v", plan)
	}
}

func TestLegacyMonthlyPlanBackfillsWindowStart(t *testing.T) {
	// Plans saved before WindowStart existed keep the length resolved for
	// their cycle. The start is backfilled from that length without
	// shifting the day or the opening balance.
	reset := time.Date(2027, 1, 10, 17, 0, 10, 0, time.UTC)
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	legacy := pacePlan{
		Reset:       reset,
		Length:      31 * allocationDay,
		Day:         4,
		OpeningLeft: 95,
		PerDay:      100.0 / 31,
		LastLeft:    92,
		LastSeen:    now.Add(-time.Minute),
	}
	q := quota{Left: 92, Reset: reset, Length: 30 * allocationDay, Plan: &legacy}

	plan, ok := q.planAt(legacy, now)
	if !ok {
		t.Fatal("expected a pace plan for the legacy monthly plan")
	}
	wantStart := time.Date(2026, 12, 10, 17, 0, 10, 0, time.UTC)
	if plan.Length != 31*allocationDay || !plan.WindowStart.Equal(wantStart) || plan.Day != 4 || plan.OpeningLeft != 95 {
		t.Fatalf("expected the legacy 31 day window to be preserved, got %+v", plan)
	}
	budget, ok := q.allowance(now)
	if !ok || math.Abs(budget.perDay-100.0/31) > 1e-9 {
		t.Fatalf("expected the legacy daily rate to be preserved, got %+v ok=%v", budget, ok)
	}
	if under, over := budget.variance(q.Left); math.Abs(under-(92-100*27.0/31)) > 1e-9 || over != 0 {
		t.Fatalf("expected %.4f under pace with no over pace, got under=%.4f over=%.4f", 92-100*27.0/31, under, over)
	}
}

func TestSuccessiveResetsResolveWeeklyPaceForOtherProviders(t *testing.T) {
	origPos, origPlans := positionFile, plans
	t.Cleanup(func() {
		positionFile = origPos
		plans = origPlans
	})

	for _, tc := range []struct {
		name          string
		key           string
		previousReset time.Time
		reset         time.Time
		fallback      time.Duration
		left          float64
		wantDays      int
	}{
		{
			name:          "codex weekly",
			key:           "Codex/Weekly",
			previousReset: time.Date(2026, 12, 12, 10, 2, 17, 0, time.UTC),
			reset:         time.Date(2026, 12, 19, 10, 2, 17, 0, time.UTC),
			fallback:      week,
			left:          90,
			wantDays:      7,
		},
		{
			name:          "antigravity gemini weekly",
			key:           "Antigravity/Gemini/Weekly",
			previousReset: time.Date(2026, 12, 20, 4, 21, 29, 0, time.UTC),
			reset:         time.Date(2026, 12, 27, 4, 21, 29, 0, time.UTC),
			fallback:      week,
			left:          90,
			wantDays:      7,
		},
		{
			name:          "antigravity claude and gpt weekly",
			key:           "Antigravity/Claude & GPT/Weekly",
			previousReset: time.Date(2026, 12, 21, 11, 3, 56, 0, time.UTC),
			reset:         time.Date(2026, 12, 27, 11, 3, 56, 0, time.UTC),
			fallback:      week,
			left:          90,
			wantDays:      6,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			positionFile = filepath.Join(t.TempDir(), "position.txt")
			plans = map[string]pacePlan{
				tc.key: {
					Reset:       tc.previousReset,
					Length:      tc.fallback,
					Day:         6,
					OpeningLeft: 15,
					PerDay:      100.0 / 7,
					LastLeft:    0,
					LastSeen:    tc.previousReset.Add(-time.Hour),
				},
			}
			now := tc.previousReset.Add(40 * time.Minute)
			updates := quotas{tc.key: {Left: tc.left, Reset: tc.reset, Length: tc.fallback}}
			rememberPacePlans(updates, now)

			plan := plans[tc.key]
			q := updates[tc.key]
			wantLength := time.Duration(tc.wantDays) * allocationDay
			if plan.Length != wantLength || !plan.WindowStart.Equal(tc.previousReset) {
				t.Fatalf("expected a %d day window starting at the previous reset, got %+v", tc.wantDays, plan)
			}
			if q.Length != wantLength || q.Plan == nil {
				t.Fatalf("expected the quota to carry the resolved window, got %+v", q)
			}
			budget, ok := q.allowance(now)
			if !ok {
				t.Fatal("expected an allowance for the new weekly window")
			}
			if math.Abs(budget.perDay-100.0/float64(tc.wantDays)) > 1e-9 {
				t.Fatalf("expected a daily allowance of %.4f, got %.4f", 100.0/float64(tc.wantDays), budget.perDay)
			}
			if got, want := budget.paceFloor(), 100-100.0/float64(tc.wantDays); math.Abs(got-want) > 1e-9 {
				t.Fatalf("expected pace floor %.4f, got %.4f", want, got)
			}
		})
	}
}

func TestCodexResetCreditConsumptionReseedsPace(t *testing.T) {
	// Consuming a reset credit starts a fresh window at the consumption
	// moment. The new reset can fall after the previously planned reset,
	// so the previous reset must not be treated as the new window start
	// while it is still in the future.
	previousReset := time.Date(2026, 12, 19, 4, 32, 17, 0, time.UTC)
	previousStart := time.Date(2026, 12, 12, 4, 32, 17, 0, time.UTC)
	for _, tc := range []struct {
		name        string
		consumption time.Time
	}{
		{name: "with days remaining", consumption: time.Date(2026, 12, 15, 16, 32, 17, 0, time.UTC)},
		{name: "with hours remaining", consumption: time.Date(2026, 12, 18, 16, 32, 17, 0, time.UTC)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := tc.consumption.Add(time.Minute)
			previous := pacePlan{
				Reset:       previousReset,
				WindowStart: previousStart,
				Length:      week,
				Day:         3,
				OpeningLeft: 57.14285714285714,
				PerDay:      100.0 / 7,
				LastLeft:    43,
				LastSeen:    tc.consumption.Add(-time.Minute),
			}
			reset := tc.consumption.Add(week)
			q := quota{Left: 100, Reset: reset, Length: week}

			plan, ok := q.planAt(previous, now)
			if !ok {
				t.Fatal("expected a pace plan after reset credit consumption")
			}
			if plan.Length != week || !plan.WindowStart.Equal(tc.consumption) || plan.Day != 0 || plan.OpeningLeft != 100 {
				t.Fatalf("expected a fresh weekly window at consumption, got %+v", plan)
			}
			q.Plan = &plan
			budget, ok := q.allowance(now)
			if !ok {
				t.Fatal("expected a daily allowance after reset credit consumption")
			}
			if math.Abs(budget.perDay-100.0/7) > 1e-9 || math.Abs(budget.paceFloor()-(100-100.0/7)) > 1e-9 {
				t.Fatalf("expected the fresh weekly rate and floor, got %+v", budget)
			}
			if under, over := budget.variance(q.Left); under != 0 || over != 0 {
				t.Fatalf("expected on pace at the fresh window start, got under=%.4f over=%.4f", under, over)
			}
			if got := budget.leftToday(q.Left); math.Abs(got-100.0/7) > 1e-9 {
				t.Fatalf("expected the full weekly allowance, got %.4f", got)
			}
		})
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

func TestAllocationDaysToleratesResetJitter(t *testing.T) {
	reset := time.Date(2026, 12, 20, 4, 21, 30, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		length time.Duration
		want   int
	}{
		{"exact week", 7 * allocationDay, 7},
		{"week plus 1s jitter", 7*allocationDay + time.Second, 7},
		{"week minus 1s jitter", 7*allocationDay - time.Second, 7},
		{"week plus 30m jitter", 7*allocationDay + 30*time.Minute, 7},
		{"month plus 2s jitter", 30*allocationDay + 2*time.Second, 30},
		{"short multi-hour window floors to 1 day", 6 * time.Hour, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := reset.Add(-tc.length).Add(time.Hour)
			q := quota{Left: 95, Reset: reset, Length: tc.length}
			_, days, ok := q.allocationBlock(now)
			if !ok || days != tc.want {
				t.Fatalf("allocationBlock(%v): got days=%d ok=%v, want days=%d", tc.length, days, ok, tc.want)
			}
			budget, ok := q.allowance(now)
			if !ok || math.Abs(budget.perDay-100.0/float64(tc.want)) > 1e-9 {
				t.Fatalf("allowance(%v): got perDay=%.6f ok=%v, want %.6f", tc.length, budget.perDay, ok, 100.0/float64(tc.want))
			}
		})
	}

	// In the final sub-second of a 168h0m1s window, day must clamp to 6 (not 7).
	jittered := quota{Left: 10, Reset: reset, Length: 7*allocationDay + time.Second}
	day, days, ok := jittered.allocationBlock(reset.Add(-500 * time.Millisecond))
	if !ok || days != 7 || day != 6 {
		t.Fatalf("final second of jittered week: got day=%d days=%d ok=%v, want day=6 days=7", day, days, ok)
	}
}

func TestPaceFileGuardedWhenPositionFileEmpty(t *testing.T) {
	origPos, origPlans := positionFile, plans
	t.Cleanup(func() {
		positionFile = origPos
		plans = origPlans
	})
	positionFile = ""
	plans = map[string]pacePlan{}

	if got := paceFile(); got != "" {
		t.Fatalf("paceFile() with empty positionFile = %q, want empty", got)
	}
	// Must not panic or write pace-plans.json in the working directory.
	loadPacePlans()
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	updates := quotas{"Codex/Weekly": {Left: 90, Reset: now.Add(6 * allocationDay), Length: week}}
	rememberPacePlans(updates, now)
	if updates["Codex/Weekly"].Plan == nil {
		t.Fatal("expected in-memory pace plan to still be computed when positionFile is empty")
	}
}
