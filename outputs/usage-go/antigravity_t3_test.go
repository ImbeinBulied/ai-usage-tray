package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAntigravityT3Cache(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".t3", "caches")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	snapshot := `{
		"auth":{"status":"authenticated"},
		"usageLimits":{"checkedAt":"2026-12-04T23:59:00Z","windows":[
			{"label":"Gemini Models · Weekly","usedPercent":20,"resetsAt":"2026-12-11T00:00:00Z","windowDurationMins":10080},
			{"label":"Claude and GPT models · 5-hour","usedPercent":0,"windowDurationMins":300},
			{"label":"Hidden model","windowDurationMins":300}
		]}
	}`
	if err := os.WriteFile(filepath.Join(dir, "antigravity.json"), []byte(snapshot), 0600); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(home, ".t3", "userdata", "providers", "antigravity", "test", "antigravity-acp")
	if err := os.MkdirAll(profile, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "acp_token.json"), []byte(`{"client_id":"test","client_secret":"test","refresh_token":"test"}`), 0600); err != nil {
		t.Fatal(err)
	}
	rejectLiveCredentials(t, home)
	result, err := antigravity()
	if err != nil {
		t.Fatal(err)
	}
	weekly := result["Antigravity/Gemini/Weekly"]
	short := result["Antigravity/Claude & GPT/5h"]
	if len(result) != 2 || weekly.Left != 80 || weekly.Length != week ||
		short.Left != 100 || short.Length != 5*time.Hour || weekly.CheckedAt.IsZero() {
		t.Fatalf("unexpected quota snapshot: %+v", result)
	}

	savedPosition, savedPlans := positionFile, plans
	positionFile = filepath.Join(home, "position.txt")
	plans = map[string]pacePlan{}
	t.Cleanup(func() { positionFile, plans = savedPosition, savedPlans })
	rememberPacePlans(result, weekly.CheckedAt.Add(2*time.Minute))
	plan := result["Antigravity/Gemini/Weekly"].Plan
	if plan == nil || plan.Day != 0 || !plan.LastSeen.Equal(weekly.CheckedAt) {
		t.Fatalf("old snapshot should stay on its sample day: %+v", plan)
	}
	const key = "Antigravity/Gemini/Weekly"
	now := weekly.CheckedAt.Add(2 * time.Hour)
	rememberPacePlans(quotas{key: {Left: 50, Reset: weekly.Reset, Length: weekly.Length}}, now)
	newer := plans[key]
	rememberPacePlans(result, now)
	if _, ok := result[key].allowance(now); ok || plans[key] != newer || newer.Day != 1 {
		t.Fatalf("regressed snapshot should hide pace and preserve the newer plan: %+v", plans[key])
	}
}
