package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"time"
)

const allocationDay = 24 * time.Hour

type dailyAllowance struct {
	beforeToday float64 // balance at the start of today
	perDay      float64 // today's allowance
	carry       float64 // signed carry-in: surplus (+) or deficit (−) vs even pace
	floor       float64 // cumulative even-pace remainder at the end of today
}

// variance judges the verdict against the day's allowance. Carried surplus is
// spent first and a carried deficit is repaid out of today's allowance, so
// only spending past perDay+carry reads as over pace.
func (a dailyAllowance) variance(left float64) (under, over float64) {
	spent := max(0, a.beforeToday-left)
	return max(0, a.carry-spent), max(0, spent-a.carry-a.perDay)
}

// leftToday is how much of today's allowance is still available. Surplus is
// spent first, so it does not drop until the carry is used up; a deficit
// reduces it from the start of the day.
func (a dailyAllowance) leftToday(left float64) float64 {
	spent := max(0, a.beforeToday-left)
	return max(0, a.perDay-max(0, spent-a.carry))
}

// paceFloor is the lowest end-of-day balance that still ends today on pace:
// the cumulative even-pace remainder at the end of today — (day+1) daily
// allowances consumed from the window start, counting every previous day,
// whatever was actually spent. The meter marker sits here, so the fill
// crossing it lines up with the pace verdict and the over-pace alerts
// instead of merely continuing from today's opening balance.
func (a dailyAllowance) paceFloor() float64 { return a.floor }

// cycleIdeal is the remainder an even pace would leave at that moment,
// measured from the start of the allocation window to its reset. It is used
// to size the signed carry into each day.
func cycleIdeal(q quota, now time.Time) float64 {
	if q.Length <= 0 || !q.Reset.After(now) {
		return 100
	}
	remaining := q.Reset.Sub(now)
	if remaining >= q.Length {
		return 100
	}
	if remaining <= 0 {
		return 0
	}
	return 100 * float64(remaining) / float64(q.Length)
}

// A plan is tied to one provider window and one reset. LastLeft is the most
// recent live sample, used to locate the next day's opening balance.
// WindowStart is the previous reset for the same provider window when one
// was observed. It lets pace use the span between successive API reset
// times instead of a fixed or calendar derived fallback length.
type pacePlan struct {
	Reset                         time.Time
	WindowStart                   time.Time
	Length                        time.Duration
	Day                           int
	OpeningLeft, PerDay, LastLeft float64
	LastSeen                      time.Time
}

func allocationDays(length time.Duration) int {
	days := int(math.Round(length.Hours() / 24))
	if days < 1 {
		return 1
	}
	return days
}

func (q quota) allocationBlock(now time.Time) (day, days int, ok bool) {
	if q.Length <= 5*time.Hour || !q.Reset.After(now) {
		return 0, 0, false
	}
	elapsed := now.Sub(q.Reset.Add(-q.Length))
	if elapsed < 0 {
		return 0, 0, false
	}
	days = allocationDays(q.Length)
	day = int(elapsed / allocationDay)
	if day >= days {
		day = days - 1
	}
	return day, days, true
}

// windowStartAndLength resolves the current window from reset times. A
// plan already resolved for this reset keeps its length because day
// boundaries must not shift mid-cycle. A previous cycle plan supplies the
// start directly from its older reset. The candidate span is accepted only
// when it is close to the provider fallback length. That guard rejects a
// skipped cycle where two resets were missed. Without an observed
// previous reset the provider fallback remains the first-cycle estimate.
func (q quota) windowStartAndLength(previous pacePlan, now time.Time) (time.Time, time.Duration) {
	if previous.Reset.Equal(q.Reset) && previous.Length > 0 {
		start := previous.WindowStart
		if start.IsZero() {
			start = q.Reset.Add(-previous.Length)
		}
		return start, previous.Length
	}
	if !previous.Reset.IsZero() && previous.Reset.Before(q.Reset) && !previous.Reset.After(now) {
		candidate := q.Reset.Sub(previous.Reset)
		if q.Length <= 0 {
			if candidate > 5*time.Hour {
				return previous.Reset, candidate
			}
		} else if candidate*2 >= q.Length && candidate*2 <= q.Length*3 {
			return previous.Reset, candidate
		}
	}
	if q.Length > 0 {
		return q.Reset.Add(-q.Length), q.Length
	}
	return time.Time{}, 0
}

func (q quota) planAt(previous pacePlan, now time.Time) (pacePlan, bool) {
	start, length := q.windowStartAndLength(previous, now)
	effective := q
	effective.Length = length
	day, days, ok := effective.allocationBlock(now)
	if !ok {
		return pacePlan{}, false
	}
	perDay := 100 / float64(days)
	if !previous.Reset.Equal(q.Reset) || previous.Length != length || previous.Day > day || previous.LastSeen.IsZero() {
		// Without a reading from the start of the day, the even-pace estimate is
		// the baseline for how much has already been spent. Never seed it below
		// the live balance: a balance above the estimate is carried surplus,
		// which variance()'s spent clamp would otherwise discard as "on pace".
		previous = pacePlan{Reset: q.Reset, WindowStart: start, Length: length, Day: day, OpeningLeft: limit(max(100-perDay*float64(day), q.Left)), PerDay: perDay}
	} else if day > previous.Day {
		boundary := start.Add(time.Duration(day) * allocationDay)
		// Prefer the sample immediately before rollover. When the app was away
		// from the boundary, the first available reading is the opening estimate;
		// with signed carry that estimate only splits beforeToday/carry and
		// cannot skew the verdict (see allowance()).
		openingLeft := q.Left
		if age := boundary.Sub(previous.LastSeen); age >= 0 && age <= 2*time.Minute {
			openingLeft = previous.LastLeft
		}
		previous.OpeningLeft = openingLeft
		previous.Day = day
		previous.PerDay = perDay
	} else if previous.OpeningLeft < q.Left {
		// Self-heal plans seeded with the bare estimate before this fix.
		previous.OpeningLeft = q.Left
	}
	previous.WindowStart = start
	previous.Length = length
	previous.LastLeft = q.Left
	previous.LastSeen = now
	return previous, true
}

func (q quota) allowance(now time.Time) (dailyAllowance, bool) {
	if !q.CheckedAt.IsZero() {
		// A cached percentage must never be compared with a plan based on
		// a newer reading, even if both belong to the same quota window.
		if !q.Reset.After(now) || (q.Plan != nil && q.Plan.LastSeen.After(q.CheckedAt)) {
			return dailyAllowance{}, false
		}
		now = q.CheckedAt
	}
	var previous pacePlan
	if q.Plan != nil {
		previous = *q.Plan
	}
	plan, ok := q.planAt(previous, now)
	if !ok {
		return dailyAllowance{}, false
	}
	effective := quota{Left: q.Left, Reset: q.Reset, Length: plan.Length, CheckedAt: q.CheckedAt}
	before := limit(plan.OpeningLeft)
	days := allocationDays(plan.Length)
	perDay := 100 / float64(days)
	// Carry is signed against the even-pace ideal at today's boundary:
	// surplus is spent before today's allowance, deficit is repaid out of
	// it. Since spent−carry simplifies to ideal−left, the verdict, the
	// left-today figure and the marker floor do not depend on how accurately
	// OpeningLeft located today's start (e.g. the tray being away at the
	// day rollover) — only on the live balance vs the even-pace line.
	start := plan.WindowStart
	if start.IsZero() {
		start = q.Reset.Add(-plan.Length)
	}
	boundary := start.Add(time.Duration(plan.Day) * allocationDay)
	carry := before - cycleIdeal(effective, boundary)
	// The pace floor is the even-pace remainder at the end of today: the
	// cumulative schedule ((day+1) allowances consumed), independent of
	// the opening balance and of surplus/deficit. For the whole-day
	// windows every provider uses this equals before-perDay-carry; taking
	// it from the schedule keeps the marker cumulative by construction.
	floor := 0.0
	if endOfToday := boundary.Add(allocationDay); endOfToday.Before(q.Reset) {
		floor = cycleIdeal(effective, endOfToday)
	}
	return dailyAllowance{
		beforeToday: before,
		perDay:      perDay,
		carry:       carry,
		floor:       floor,
	}, true
}

var plans = map[string]pacePlan{}

func paceFile() string {
	if positionFile == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(positionFile), "pace-plans.json")
}

func loadPacePlans() {
	path := paceFile()
	if path == "" {
		return
	}
	var saved map[string]pacePlan
	if readJSON(path, &saved) == nil && saved != nil {
		plans = saved
	}
}

func rememberPacePlans(updates quotas, now time.Time) {
	// Plans for a finished window stay in memory and on disk until a
	// successor quota replaces them. The older reset becomes the next
	// window start in windowStartAndLength. Stale plans are never attached
	// to a different reset by loadUsageCache or allowance.
	changed := false
	for key, q := range updates {
		sampleTime := now
		previous := plans[key]
		if !q.CheckedAt.IsZero() {
			if !q.Reset.After(now) {
				continue
			}
			if previous.Reset.Equal(q.Reset) && previous.LastSeen.After(q.CheckedAt) {
				q.Length = previous.Length
				q.Plan = &previous
				updates[key] = q
				continue
			}
			sampleTime = q.CheckedAt
		}
		if plan, ok := q.planAt(previous, sampleTime); ok {
			plans[key] = plan
			q.Length = plan.Length
			q.Plan = &plan
			updates[key] = q
			changed = true
		}
	}
	if !changed {
		return
	}
	path := paceFile()
	if path == "" {
		return
	}
	if os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return
	}
	b, err := json.Marshal(plans)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "pace-*.tmp")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(b)
	closeErr := tmp.Close()
	if writeErr == nil && closeErr == nil {
		_ = os.Rename(tmp.Name(), path)
	}
}
