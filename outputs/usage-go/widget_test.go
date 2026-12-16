package main

import "testing"

func TestPercentTextShowsTwoDecimals(t *testing.T) {
	for _, tc := range []struct {
		left float64
		want string
	}{
		{57.570547, "57.57"},
		{14.285714, "14.29"},
		{42.857143, "42.86"},
		{57.5, "57.5"},
		{100, "100"},
		{0, "0"},
	} {
		if got := percentText(tc.left); got != tc.want {
			t.Errorf("percentText(%v) = %q, want %q", tc.left, got, tc.want)
		}
	}
	if got := percent(quota{Left: 57.570547}, true); got != "57.57%" {
		t.Errorf("percent = %q, want %q", got, "57.57%")
	}
	if got := percent(quota{Left: 57.570547}, false); got != "—" {
		t.Errorf("percent unavailable = %q, want %q", got, "—")
	}
}
