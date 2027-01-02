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

func TestWrapTwoLines(t *testing.T) {
	for _, tc := range []struct {
		name     string
		in       string
		maxRunes int
		want1    string
		want2    string
	}{
		{
			name:     "short single line",
			in:       "OpenCode Go limits unavailable",
			maxRunes: 58,
			want1:    "OpenCode Go limits unavailable",
			want2:    "",
		},
		{
			name:     "word boundary wrap",
			in:       "OpenCode Go limits unavailable: HTTP 503 Service Unavailable after 3 retries",
			maxRunes: 58,
			want1:    "OpenCode Go limits unavailable: HTTP 503 Service",
			want2:    "Unavailable after 3 retries",
		},
		{
			name:     "hard wrap without spaces",
			in:       "abcdefghijklmnopqrstuvwxyz0123456789",
			maxRunes: 10,
			want1:    "abcdefghij",
			want2:    "klmnopqrstuvwxyz0123456789",
		},
		{
			name:     "normalizes newlines and extra whitespace",
			in:       "first line\n   second   line\tthird",
			maxRunes: 16,
			want1:    "first line",
			want2:    "second line third",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got1, got2 := wrapTwoLines(tc.in, tc.maxRunes)
			if got1 != tc.want1 || got2 != tc.want2 {
				t.Errorf("wrapTwoLines(%q, %d) = (%q, %q), want (%q, %q)", tc.in, tc.maxRunes, got1, got2, tc.want1, tc.want2)
			}
		})
	}
}
