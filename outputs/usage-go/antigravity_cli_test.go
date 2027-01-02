package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestParseAntigravityCLIUsage(t *testing.T) {
	result, err := parseAntigravityUsage([]byte(`{
		"status":"SUCCESS",
		"command":{"name":"usage","data":{"groups":[
			{"name":"Gemini Models","buckets":[
				{"id":"gemini-5h","window":"5h","remaining_fraction":1,"reset_time":"1970-01-01T00:00:00Z"},
				{"id":"gemini-weekly","window":"weekly","remaining_fraction":0.5,"reset_time":"2026-12-09T07:01:05Z"}
			]},
			{"name":"Claude and GPT models","buckets":[
				{"id":"3p-5h","window":"5h","remaining_fraction":0},
				{"id":"3p-weekly","window":"weekly","remaining_fraction":0.75}
			]}
		]}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	short := result["Antigravity/Gemini/5h"]
	weekly := result["Antigravity/Gemini/Weekly"]
	if len(result) != 4 || short.Left != 100 || short.Length != 5*time.Hour || !short.Reset.IsZero() ||
		weekly.Left != 50 || weekly.Length != week || weekly.Reset.IsZero() ||
		result["Antigravity/Claude & GPT/Weekly"].Left != 75 || result["Antigravity/Claude & GPT/5h"].Left != 0 {
		t.Fatalf("unexpected CLI quota windows: %+v", result)
	}
}

func TestAntigravityDirectCLIFallbackWithoutT3SignIn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake agy is a shell script")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	script := filepath.Join(home, "agy")
	body := "#!/bin/sh\ncat <<'EOF'\n" + `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"id":"gemini-weekly","window":"weekly","remaining_fraction":0.5,"reset_time":"2026-12-20T04:21:29Z"}]}]}}}` + "\nEOF\n"
	if err := os.WriteFile(script, []byte(body), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTIGRAVITY_USAGE_BIN", script)

	result, err := antigravity()
	if err != nil {
		t.Fatal(err)
	}
	if weekly := result["Antigravity/Gemini/Weekly"]; weekly.Left != 50 || weekly.Length != week {
		t.Fatalf("expected direct-agy quota, got %+v", result)
	}
}

func TestAntigravitySavedAccessToken(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	write := func(t *testing.T, content string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "antigravity-oauth-token")
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	valid := write(t, `{"token":{"access_token":"tok","expiry":"2026-12-13T13:00:00Z"}}`)
	if got := antigravitySavedAccessToken(valid, now); got != "tok" {
		t.Fatalf("valid token: got %q, want tok", got)
	}
	expired := write(t, `{"token":{"access_token":"tok","expiry":"2026-12-13T11:00:00Z"}}`)
	if got := antigravitySavedAccessToken(expired, now); got != "" {
		t.Fatalf("expired token: got %q, want empty (CLI fallback)", got)
	}
	soon := write(t, `{"token":{"access_token":"tok","expiry":"2026-12-13T12:00:30Z"}}`)
	if got := antigravitySavedAccessToken(soon, now); got != "" {
		t.Fatalf("token expiring within a minute: got %q, want empty", got)
	}
	if got := antigravitySavedAccessToken(filepath.Join(t.TempDir(), "missing"), now); got != "" {
		t.Fatalf("missing file: got %q, want empty", got)
	}
	garbage := write(t, `not json`)
	if got := antigravitySavedAccessToken(garbage, now); got != "" {
		t.Fatalf("malformed file: got %q, want empty", got)
	}
	noExpiry := write(t, `{"token":{"access_token":"tok"}}`)
	if got := antigravitySavedAccessToken(noExpiry, now); got != "" {
		t.Fatalf("token without expiry: got %q, want empty", got)
	}
}

func TestAntigravityCLIPersistsRefreshedOAuthToken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake agy is a shell script")
	}
	dir := t.TempDir()
	tokenPath := filepath.Join(dir, "antigravity-oauth-token")
	original := `{"token":{"access_token":"expired","expiry":"2026-12-01T00:00:00Z"}}`
	refreshed := `{"token":{"access_token":"fresh-tok","expiry":"2027-06-01T00:00:00Z"}}`
	if err := os.WriteFile(tokenPath, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}

	script := filepath.Join(dir, "agy")
	body := "#!/bin/sh\n" +
		`printf '%s' '` + refreshed + `' > "$HOME/.gemini/antigravity-cli/antigravity-oauth-token"` + "\n" +
		"cat <<'EOF'\n" +
		`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"id":"gemini-weekly","window":"weekly","remaining_fraction":0.5,"reset_time":"2027-06-05T00:00:00Z"}]}]}}}` +
		"\nEOF\n"
	if err := os.WriteFile(script, []byte(body), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTIGRAVITY_USAGE_BIN", script)

	q, err := antigravityCLI(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	if q["Antigravity/Gemini/Weekly"].Left != 50 {
		t.Fatalf("unexpected quotas: %+v", q)
	}
	saved, err := os.ReadFile(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(saved) != refreshed {
		t.Fatalf("refreshed token was not persisted: got %q, want %q", string(saved), refreshed)
	}
	info, err := os.Stat(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	if perms := info.Mode().Perm(); perms != 0600 {
		t.Fatalf("expected 0600 perms on persisted token, got %o", perms)
	}
}

func TestCleanupStaleAntigravityTempDirs(t *testing.T) {
	tmp := t.TempDir()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	stale := filepath.Join(tmp, "usage-tray-agy-old")
	fresh := filepath.Join(tmp, "usage-tray-agy-fresh")
	unrelated := filepath.Join(tmp, "other-old-dir")
	for _, d := range []string{stale, fresh, unrelated} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	twoHoursAgo := now.Add(-2 * time.Hour)
	tenMinsAgo := now.Add(-10 * time.Minute)
	_ = os.Chtimes(stale, twoHoursAgo, twoHoursAgo)
	_ = os.Chtimes(unrelated, twoHoursAgo, twoHoursAgo)
	_ = os.Chtimes(fresh, tenMinsAgo, tenMinsAgo)

	cleanupStaleAntigravityTempDirs(tmp, now)

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("expected stale temp dir to be removed, stat err=%v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("expected fresh temp dir to remain, stat err=%v", err)
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatalf("expected unrelated dir to remain, stat err=%v", err)
	}
}

func TestAddAntigravityQuotaTieBreakPreservesNonZeroReset(t *testing.T) {
	out := quotas{}
	earlier := "2027-01-10T00:00:00Z"
	later := "2027-01-12T00:00:00Z"

	addAntigravityQuota(out, "gemini-weekly", "Gemini Models", "Weekly", "weekly", later, 0.5)
	// Same remaining fraction with zero/epoch reset must NOT clobber the valid reset.
	addAntigravityQuota(out, "gemini-weekly", "Gemini Models", "Weekly", "weekly", "1970-01-01T00:00:00Z", 0.5)
	addAntigravityQuota(out, "gemini-weekly", "Gemini Models", "Weekly", "weekly", "", 0.5)
	if got := out["Antigravity/Gemini/Weekly"]; got.Reset.IsZero() || got.Reset.Format(time.RFC3339) != later {
		t.Fatalf("zero reset clobbered non-zero reset: %+v", got)
	}
	// Earlier non-zero reset should win the tie-break.
	addAntigravityQuota(out, "gemini-weekly", "Gemini Models", "Weekly", "weekly", earlier, 0.5)
	if got := out["Antigravity/Gemini/Weekly"]; got.Reset.Format(time.RFC3339) != earlier {
		t.Fatalf("expected earlier non-zero reset to win tie-break, got %+v", got)
	}
	// Starting from a zero reset, a non-zero reset with equal Left should replace it.
	out2 := quotas{}
	addAntigravityQuota(out2, "gemini-5h", "Gemini Models", "5h", "5h", "", 1.0)
	addAntigravityQuota(out2, "gemini-5h", "Gemini Models", "5h", "5h", earlier, 1.0)
	if got := out2["Antigravity/Gemini/5h"]; got.Reset.Format(time.RFC3339) != earlier {
		t.Fatalf("expected non-zero reset to replace zero reset on tie, got %+v", got)
	}
}

func TestDiscoverAntigravityAccountsDisabledDefaultDoesNotLeakCache(t *testing.T) {
	home := t.TempDir()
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
			"antigravity": {"driver": "antigravity", "enabled": false}
		}
	}`
	if err := os.WriteFile(filepath.Join(userdata, "settings.json"), []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caches, "antigravity.json"), []byte(`{"auth":{"status":"authenticated","email":"disabled@example.com"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	unclaimedDir := filepath.Join(userdata, "providers", "antigravity", "unclaimedhash", "antigravity-acp")
	if err := os.MkdirAll(unclaimedDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unclaimedDir, "antigravity-oauth-token"), []byte(`{"id_token_email":"other@example.com"}`), 0600); err != nil {
		t.Fatal(err)
	}

	accounts := discoverAntigravityAccounts(home)
	if len(accounts) != 1 {
		t.Fatalf("expected 1 unclaimed account, got %+v", accounts)
	}
	if accounts[0].cacheName != "" {
		t.Fatalf("unclaimed hash dir inherited disabled default account's cacheName %q", accounts[0].cacheName)
	}
}
