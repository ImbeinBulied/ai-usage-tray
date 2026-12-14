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
