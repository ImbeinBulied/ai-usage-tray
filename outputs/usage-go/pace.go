package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

const allocationDay = 24 * time.Hour

type dailyAllowance struct {
	beforeToday float64
	afterToday  float64
	perDay      float64
	idealLeft   float64 // even-pace remainder at this point in the whole window
	extraToday  float64 // spendable above today's budget while ending the day on pace
}

// variance compares remaining quota with an even pace across the full billing
// cycle, not just today's budget band. Today's band still drives the "left
// today" figure and the meter marker, but a day is never enough time to call a
// quota on pace: early in a window a modest surplus must read as under pace.
func (a dailyAllowance) variance(left float64) (under, over float64) {
	return max(0, left-a.idealLeft), max(0, a.idealLeft-left)
}

// cycleIdeal is the remainder an even pace would leave at now, measured from
// the start of the allocation window to its reset.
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

// onPaceHeadroom is how much can be spent on top of today's budget and still
// end the day on the even-pace line. It is a display of the surplus only: the
// daily plan and its allowance are deliberately left unchanged.
func onPaceHeadroom(q quota, now time.Time, left, afterToday float64) float64 {
	day, _, ok := q.allocationBlock(now)
	if !ok {
		return 0
	}
	boundary := q.Reset.Add(-q.Length).Add(time.Duration(day+1) * allocationDay)
	if boundary.After(q.Reset) {
		boundary = q.Reset
	}
	if !boundary.After(now) {
		return 0
	}
	spendable := max(0, left-cycleIdeal(q, boundary))
	inBudget := max(0, left-afterToday)
	return max(0, spendable-inBudget)
}

// A plan is tied to one provider window and one reset. LastLeft is the most
// recent live sample, used to locate the next day's opening balance.
type pacePlan struct {
	Reset                         time.Time
	Length                        time.Duration
	Day                           int
	OpeningLeft, PerDay, LastLeft float64
	LastSeen                      time.Time
}

func (q quota) allocationBlock(now time.Time) (day, days int, ok bool) {
	if q.Length <= 5*time.Hour || !q.Reset.After(now) {
		return 0, 0, false
	}
	elapsed := now.Sub(q.Reset.Add(-q.Length))
	if elapsed < 0 {
		return 0, 0, false
	}
	return int(elapsed / allocationDay), int((q.Length + allocationDay - 1) / allocationDay), true
}

func (q quota) planAt(previous pacePlan, now time.Time) (pacePlan, bool) {
	day, days, ok := q.allocationBlock(now)
	if !ok {
		return pacePlan{}, false
	}
	if !previous.Reset.Equal(q.Reset) || previous.Length != q.Length || previous.Day > day || previous.LastSeen.IsZero() {
		perDay := 100 / float64(days)
		previous = pacePlan{Reset: q.Reset, Length: q.Length, Day: day, OpeningLeft: limit(100 - perDay*float64(day)), PerDay: perDay}
	} else if day > previous.Day {
		boundary := q.Reset.Add(-q.Length).Add(time.Duration(day) * allocationDay)
		// Prefer the sample immediately before rollover. When the app was away
		// from the boundary, the first available reading is the opening estimate.
		// The remainder is always spread evenly over the days left, so following
		// the daily target lands on zero at reset in every case.
		openingLeft := q.Left
		if age := boundary.Sub(previous.LastSeen); age >= 0 && age <= 2*time.Minute {
			openingLeft = previous.LastLeft
		}
		previous.OpeningLeft = openingLeft
		previous.Day = day
		previous.PerDay = openingLeft / float64(days-day)
	}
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
	before := limit(plan.OpeningLeft)
	after := limit(before - plan.PerDay)
	return dailyAllowance{
		beforeToday: before,
		afterToday:  after,
		perDay:      plan.PerDay,
		idealLeft:   cycleIdeal(q, now),
		extraToday:  onPaceHeadroom(q, now, q.Left, after),
	}, true
}

var plans = map[string]pacePlan{}

func paceFile() string { return filepath.Join(filepath.Dir(positionFile), "pace-plans.json") }

func loadPacePlans() {
	var saved map[string]pacePlan
	if readJSON(paceFile(), &saved) == nil && saved != nil {
		plans = saved
	}
}

func rememberPacePlans(updates quotas, now time.Time) {
	for key, plan := range plans {
		if !plan.Reset.After(now) {
			delete(plans, key)
		}
	}
	changed := false
	for key, q := range updates {
		sampleTime := now
		previous := plans[key]
		if !q.CheckedAt.IsZero() {
			if !q.Reset.After(now) {
				continue
			}
			if previous.Reset.Equal(q.Reset) && previous.Length == q.Length && previous.LastSeen.After(q.CheckedAt) {
				q.Plan = &previous
				updates[key] = q
				continue
			}
			sampleTime = q.CheckedAt
		}
		if plan, ok := q.planAt(previous, sampleTime); ok {
			plans[key] = plan
			q.Plan = &plan
			updates[key] = q
			changed = true
		}
	}
	if !changed {
		return
	}
	path := paceFile()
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
