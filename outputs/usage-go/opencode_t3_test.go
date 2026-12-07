package main

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOpenCodeT3Cache(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".t3", "caches")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	snapshot := `{
		"auth":{"status":"authenticated"},
		"usageLimits":{"checkedAt":"2026-12-04T08:45:52Z","windows":[
			{"id":"go_rolling","usedPercent":2,"windowDurationMins":300},
			{"id":"go_weekly","usedPercent":25,"windowDurationMins":10080},
			{"id":"go_monthly","usedPercent":76,"resetsAt":"2026-12-10T17:00:10Z"},
			{"id":"zen_monthly","usedPercent":10,"windowDurationMins":43200}
		]}
	}`
	if err := os.WriteFile(filepath.Join(dir, "opencode.json"), []byte(snapshot), 0600); err != nil {
		t.Fatal(err)
	}
	rejectLiveCredentials(t, home)
	keyFile := filepath.Join(home, "go-key")
	if err := os.WriteFile(keyFile, []byte("test-revoked-key\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENCODE_API_KEY", "")
	t.Setenv("OPENCODE_GO_KEY_FILE", keyFile)
	result, err := openCode()
	if err != nil {
		t.Fatal(err)
	}
	monthly := result["OpenCode Go/Monthly"]
	if len(result) != 3 || result["OpenCode Go/5h"].Left != 98 || result["OpenCode Go/Weekly"].Left != 75 ||
		monthly.Left != 24 || monthly.Length != 30*24*time.Hour || monthly.CheckedAt.IsZero() {
		t.Fatalf("unexpected OpenCode Go snapshot: %+v", result)
	}
}

type rejectProviderTransport struct{}

func (rejectProviderTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusUnauthorized, Body: http.NoBody, Request: request}, nil
}

func rejectLiveCredentials(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	saved := client
	client = &http.Client{Transport: rejectProviderTransport{}}
	t.Cleanup(func() { client = saved })
}
