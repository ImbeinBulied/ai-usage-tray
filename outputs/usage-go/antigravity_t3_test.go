package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func setT3Now(t *testing.T, now time.Time) {
	t.Helper()
	orig := t3Now
	t3Now = func() time.Time { return now }
	t.Cleanup(func() { t3Now = orig })
}

func TestAntigravityT3Cache(t *testing.T) {
	setT3Now(t, time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC))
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

func TestAntigravityMultiAccountSeparatesProAndFreeAccounts(t *testing.T) {
	setT3Now(t, time.Date(2026, 12, 18, 16, 0, 0, 0, time.UTC))
	home := t.TempDir()
	rejectLiveCredentials(t, home)
	t.Setenv("ANTIGRAVITY_USAGE_BIN", filepath.Join(home, "missing-agy"))

	userdata := filepath.Join(home, ".t3", "userdata")
	caches := filepath.Join(home, ".t3", "caches")
	if err := os.MkdirAll(userdata, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(caches, 0700); err != nil {
		t.Fatal(err)
	}
	settings := `{
		"providerInstances": {
			"antigravity": {"driver": "antigravity", "enabled": true},
			"antigravity_2": {"driver": "antigravity", "displayName": "Antigravity_sam", "enabled": true},
			"antigravity_disabled": {"driver": "antigravity", "displayName": "Disabled", "enabled": false}
		}
	}`
	if err := os.WriteFile(filepath.Join(userdata, "settings.json"), []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}

	proCache := `{
		"auth":{"status":"authenticated","email":"pro@example.com"},
		"usageLimits":{"checkedAt":"2026-12-18T15:24:56Z","windows":[
			{"label":"Gemini Models · 5-hour","usedPercent":4,"resetsAt":"2026-12-18T19:22:39Z","windowDurationMins":300},
			{"label":"Gemini Models · Weekly","usedPercent":80.5,"resetsAt":"2026-12-20T04:21:29Z","windowDurationMins":10080},
			{"label":"Claude and GPT models · 5-hour","usedPercent":0,"windowDurationMins":300},
			{"label":"Claude and GPT models · Weekly","usedPercent":24,"resetsAt":"2026-12-21T11:03:56Z","windowDurationMins":10080}
		]}
	}`
	freeCache := `{
		"auth":{"status":"authenticated","email":"free@example.com"},
		"usageLimits":{"checkedAt":"2026-12-18T15:26:57Z","windows":[
			{"label":"Gemini Models · Weekly","usedPercent":20,"resetsAt":"2026-12-25T15:16:40Z","windowDurationMins":10080}
		]}
	}`
	disabledCache := `{
		"auth":{"status":"authenticated","email":"disabled@example.com"},
		"usageLimits":{"checkedAt":"2026-12-18T15:26:57Z","windows":[
			{"label":"Gemini Models · Weekly","usedPercent":10,"resetsAt":"2026-12-25T15:16:40Z","windowDurationMins":10080}
		]}
	}`
	if err := os.WriteFile(filepath.Join(caches, "antigravity.json"), []byte(proCache), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caches, "antigravity_2.json"), []byte(freeCache), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caches, "antigravity_disabled.json"), []byte(disabledCache), 0600); err != nil {
		t.Fatal(err)
	}

	// Make the free account's token file newer than the Pro account's; Pro must
	// still keep the primary Antigravity/* keys and the free account must get
	// its own separate key.
	proDir := filepath.Join(userdata, "providers", "antigravity", antigravityInstanceHash("antigravity"), "antigravity-acp")
	freeDir := filepath.Join(userdata, "providers", "antigravity", antigravityInstanceHash("antigravity_2"), "antigravity-acp")
	disabledDir := filepath.Join(userdata, "providers", "antigravity", antigravityInstanceHash("antigravity_disabled"), "antigravity-acp")
	for _, dir := range []string{proDir, freeDir, disabledDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	proTok := filepath.Join(proDir, "antigravity-oauth-token")
	freeTok := filepath.Join(freeDir, "antigravity-oauth-token")
	disabledTok := filepath.Join(disabledDir, "antigravity-oauth-token")
	if err := os.WriteFile(proTok, []byte(`{"id_token_email":"pro@example.com"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(freeTok, []byte(`{"id_token_email":"free@example.com"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(disabledTok, []byte(`{"id_token_email":"disabled@example.com"}`), 0600); err != nil {
		t.Fatal(err)
	}
	older := time.Now().Add(-time.Hour)
	_ = os.Chtimes(proTok, older, older)

	result, err := antigravity()
	if err != nil {
		t.Fatal(err)
	}
	if got := result["Antigravity/Gemini/Weekly"]; got.Left != 19.5 {
		t.Fatalf("primary Gemini Weekly = %+v, want Left=19.5 (Pro)", got)
	}
	if got := result["Antigravity/Gemini/5h"]; got.Left != 96 {
		t.Fatalf("primary Gemini 5h = %+v, want Left=96 (Pro)", got)
	}
	if got := result["Antigravity/Claude & GPT/Weekly"]; got.Left != 76 {
		t.Fatalf("primary Claude & GPT Weekly = %+v, want Left=76 (Pro)", got)
	}
	if got := result["Antigravity/sam/Gemini/Weekly"]; got.Left != 80 {
		t.Fatalf("secondary free account = %+v, want Left=80 under Antigravity/sam/Gemini/Weekly", got)
	}
	if len(result) != 5 {
		t.Fatalf("expected 5 windows (4 Pro + 1 Free, disabled excluded), got %d: %+v", len(result), result)
	}
}

func TestMergeAntigravityAccountsPrefersProAndDisambiguatesLabels(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	merged, err := mergeAntigravityAccounts([]antigravityAccountResult{
		{
			account: antigravityAccount{instanceID: "antigravity_2", email: "alex@first.com"},
			quotas:  quotas{"Antigravity/Gemini/Weekly": {Left: 80, Length: week}},
		},
		{
			account: antigravityAccount{instanceID: "antigravity_3", email: "alex@second.com"},
			quotas:  quotas{"Antigravity/Gemini/Weekly": {Left: 60, Length: week}},
		},
		{
			account: antigravityAccount{instanceID: "antigravity_pro", displayName: "Work", email: "work@example.com"},
			quotas: quotas{
				"Antigravity/Gemini/Weekly":       {Left: 20, Length: week, CheckedAt: now},
				"Antigravity/Gemini/5h":           {Left: 95, Length: 5 * time.Hour, CheckedAt: now},
				"Antigravity/Claude & GPT/Weekly": {Left: 75, Length: week, CheckedAt: now},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if merged["Antigravity/Gemini/Weekly"].Left != 20 {
		t.Fatalf("expected Pro account (even on snapshot) to win primary slot, got %+v", merged)
	}
	if merged["Antigravity/alex@first.com/Gemini/Weekly"].Left != 80 ||
		merged["Antigravity/alex@second.com/Gemini/Weekly"].Left != 60 {
		t.Fatalf("expected colliding email local parts to fall back to full email, got %+v", merged)
	}
}

func TestAntigravityT3CacheIgnoresExpiredWindowsAndSnapshots(t *testing.T) {
	home := t.TempDir()
	caches := filepath.Join(home, ".t3", "caches")
	if err := os.MkdirAll(caches, 0700); err != nil {
		t.Fatal(err)
	}
	snapshot := `{
		"auth":{"status":"authenticated"},
		"usageLimits":{"checkedAt":"2026-12-04T23:59:00Z","windows":[
			{"label":"Gemini Models · 5-hour","usedPercent":90,"resetsAt":"2026-12-05T03:00:00Z","windowDurationMins":300},
			{"label":"Gemini Models · Weekly","usedPercent":20,"resetsAt":"2026-12-11T00:00:00Z","windowDurationMins":10080}
		]}
	}`
	if err := os.WriteFile(filepath.Join(caches, "antigravity.json"), []byte(snapshot), 0600); err != nil {
		t.Fatal(err)
	}

	// Between 5h reset and weekly reset: 5h is filtered out, weekly remains.
	setT3Now(t, time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC))
	partial, err := antigravityT3Cache(home)
	if err != nil {
		t.Fatalf("expected active weekly window to survive, got err=%v", err)
	}
	if _, ok := partial["Antigravity/Gemini/5h"]; ok {
		t.Fatalf("expected expired 5h window to be filtered out, got %+v", partial)
	}
	if got, ok := partial["Antigravity/Gemini/Weekly"]; !ok || got.Left != 80 {
		t.Fatalf("expected active weekly window, got %+v", partial)
	}

	// After both windows expire: T3 snapshot must be rejected completely.
	setT3Now(t, time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC))
	if got, err := antigravityT3Cache(home); err == nil {
		t.Fatalf("expected all-expired T3 snapshot to be rejected, got %+v", got)
	}
}

func TestMergeAntigravityAccountsKeepsSecondaryScopedWhenPrimaryFails(t *testing.T) {
	antigravityPrimaryMu.Lock()
	origPrimary := antigravityLastPrimary
	antigravityLastPrimary = ""
	antigravityPrimaryMu.Unlock()
	t.Cleanup(func() {
		antigravityPrimaryMu.Lock()
		antigravityLastPrimary = origPrimary
		antigravityPrimaryMu.Unlock()
	})

	// Default "antigravity" primary fails while secondary succeeds:
	// secondary must NOT be promoted to unprefixed "Antigravity/...".
	merged, err := mergeAntigravityAccounts([]antigravityAccountResult{
		{
			account: antigravityAccount{instanceID: "antigravity", email: "pro@example.com"},
			err:     errors.New("primary auth expired"),
		},
		{
			account: antigravityAccount{instanceID: "antigravity_2", displayName: "Antigravity_sam", email: "free@example.com"},
			quotas: quotas{
				"Antigravity/Gemini/Weekly": {Left: 80, Length: week},
				"Antigravity/Gemini/5h":     {Left: 95, Length: 5 * time.Hour},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, promoted := merged["Antigravity/Gemini/Weekly"]; promoted {
		t.Fatalf("secondary account was wrongly promoted to primary slot: %+v", merged)
	}
	if got := merged["Antigravity/sam/Gemini/Weekly"]; got.Left != 80 {
		t.Fatalf("expected secondary to remain under Antigravity/sam/Gemini/Weekly, got %+v", merged)
	}

	// Custom Pro primary remembered from an all-success poll fails on the next
	// poll while a secondary succeeds: secondary stays scoped.
	_, err = mergeAntigravityAccounts([]antigravityAccountResult{
		{
			account: antigravityAccount{instanceID: "antigravity_pro", displayName: "Work", email: "work@example.com"},
			quotas: quotas{
				"Antigravity/Claude & GPT/Weekly": {Left: 70, Length: week},
				"Antigravity/Gemini/Weekly":       {Left: 40, Length: week},
			},
		},
		{
			account: antigravityAccount{instanceID: "antigravity_free", displayName: "Personal", email: "me@example.com"},
			quotas:  quotas{"Antigravity/Gemini/Weekly": {Left: 90, Length: week}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	afterOutage, err := mergeAntigravityAccounts([]antigravityAccountResult{
		{
			account: antigravityAccount{instanceID: "antigravity_pro", displayName: "Work", email: "work@example.com"},
			err:     errors.New("timeout"),
		},
		{
			account: antigravityAccount{instanceID: "antigravity_free", displayName: "Personal", email: "me@example.com"},
			quotas:  quotas{"Antigravity/Gemini/Weekly": {Left: 85, Length: week}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, promoted := afterOutage["Antigravity/Gemini/Weekly"]; promoted {
		t.Fatalf("secondary account was promoted when remembered Pro primary failed: %+v", afterOutage)
	}
	if got := afterOutage["Antigravity/Personal/Gemini/Weekly"]; got.Left != 85 {
		t.Fatalf("expected Personal secondary to stay scoped, got %+v", afterOutage)
	}
}
