package main

import (
	"testing"
	"time"
)

// A stale plain-host bucket must not beat the live daily-host bucket through
// the old min-across-hosts merge, even when its remaining fraction is lower.
func TestMergeAntigravityHostsPrefersDaily(t *testing.T) {
	resetStale := time.Date(2026, 12, 8, 10, 1, 18, 0, time.UTC)
	resetLive := time.Date(2026, 12, 13, 4, 21, 29, 0, time.UTC)
	primary := quotas{
		"Antigravity/Gemini/Weekly": {Left: 81.19, Reset: resetLive, Length: week},
		"Antigravity/Gemini/5h":     {Left: 93.2, Reset: resetStale.Add(22 * time.Minute), Length: 5 * time.Hour},
	}
	fallback := quotas{
		"Antigravity/Gemini/Weekly":       {Left: 41.91, Reset: resetStale, Length: week},
		"Antigravity/Gemini/5h":           {Left: 100, Reset: resetStale.Add(38 * time.Minute), Length: 5 * time.Hour},
		"Antigravity/Claude & GPT/Weekly": {Left: 50, Reset: resetLive, Length: week},
	}
	merged := mergeAntigravityHosts(primary, fallback)
	if got := merged["Antigravity/Gemini/Weekly"]; got.Left != 81.19 || !got.Reset.Equal(resetLive) {
		t.Errorf("stale host won the weekly window: %+v", got)
	}
	if got := merged["Antigravity/Gemini/5h"]; got.Left != 93.2 {
		t.Errorf("fallback overwrote a live 5h window: %+v", got)
	}
	if got, ok := merged["Antigravity/Claude & GPT/Weekly"]; !ok || got.Left != 50 {
		t.Errorf("fallback-only window missing: %+v %v", got, ok)
	}
	if len(merged) != 3 {
		t.Errorf("unexpected merged keys: %v", merged)
	}
}
