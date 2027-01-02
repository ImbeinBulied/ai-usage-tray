package main

import (
	"testing"
	"time"
)

func TestGoPricingSchedule(t *testing.T) {
	for _, tc := range []struct{ at, current, upcoming, countdown string }{
		{"2027-01-01T12:53:00+05:45", "Peak", "Off-peak", "2h 52m"},
		{"2027-01-01T10:00:00Z", "Off-peak", "Peak", "63h 0m"},
		{"2027-01-02T07:00:00Z", "Off-peak", "Peak", "42h 0m"},
		{"2027-01-04T01:00:00Z", "Peak", "Off-peak", "3h 0m"},
		{"2029-01-01T04:00:00Z", "Off-peak", "Peak", "2h 0m"},
		{"2029-01-01T06:00:00Z", "Peak", "Off-peak", "4h 0m"},
	} {
		now, err := time.Parse(time.RFC3339, tc.at)
		if err != nil {
			t.Fatal(err)
		}
		current, upcoming, next := deep(now)
		countdown := deepCountdown(now, next)
		if current != tc.current || upcoming != tc.upcoming || countdown != tc.countdown {
			t.Errorf("%s: got %s -> %s in %s", tc.at, current, upcoming, countdown)
		}
	}
}
