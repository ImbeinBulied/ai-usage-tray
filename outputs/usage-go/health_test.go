package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRecordProviderResultTracksConsecutiveFailures(t *testing.T) {
	old := providerStatus
	defer func() { providerStatus = old }()
	providerStatus = [len(providers)]providerHealth{}

	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	failure := refreshResult{}
	failure.Errors[0] = "Codex limits unavailable: failed to fetch codex rate limits"

	recordProviderResult(allProviders, failure, now)
	if got := providerStatus[0].ConsecutiveFailures; got != 1 {
		t.Fatalf("expected 1 consecutive failure, got %d", got)
	}

	recordProviderResult(allProviders, failure, now.Add(time.Minute))
	if got := providerStatus[0].ConsecutiveFailures; got != 2 {
		t.Fatalf("expected 2 consecutive failures, got %d", got)
	}

	success := refreshResult{}
	success.Success[0] = true
	recordProviderResult(allProviders, success, now.Add(2*time.Minute))
	if got := providerStatus[0].ConsecutiveFailures; got != 0 {
		t.Fatalf("expected failure counter to reset on success, got %d", got)
	}
	if providerStatus[0].LastError != "" {
		t.Fatalf("expected last error to clear on success, got %q", providerStatus[0].LastError)
	}
}

func TestRecordProviderResultKeepsDegradedStateOnT3Fallback(t *testing.T) {
	old := providerStatus
	origPos := positionFile
	defer func() {
		providerStatus = old
		positionFile = origPos
	}()
	providerStatus = [len(providers)]providerHealth{}
	dir := t.TempDir()
	positionFile = filepath.Join(dir, "position.txt")

	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	priorSuccess := now.Add(-10 * time.Minute)
	providerStatus[1].LastSuccess = priorSuccess

	fallback := refreshResult{
		Data: quotas{
			"OpenCode Go/Monthly": {Left: 50, Reset: now.Add(24 * time.Hour), CheckedAt: now.Add(-5 * time.Minute)},
		},
	}
	fallback.Errors[1] = "HTTP 503"

	selected := refreshSelection{false, true, false}
	recordProviderResult(selected, fallback, now)

	h := providerStatus[1]
	if h.ConsecutiveFailures != 1 {
		t.Fatalf("expected ConsecutiveFailures=1 on T3 fallback, got %d", h.ConsecutiveFailures)
	}
	if h.LastError != "HTTP 503" {
		t.Fatalf("expected LastError to preserve live failure, got %q", h.LastError)
	}
	if !h.LastSuccess.Equal(priorSuccess) {
		t.Fatalf("expected LastSuccess to stay at prior live success %v, got %v", priorSuccess, h.LastSuccess)
	}
	if h.Source != "T3 snapshot" {
		t.Fatalf("expected Source='T3 snapshot', got %q", h.Source)
	}
	// recordProviderResult must not write provider-health.json itself; callers
	// save once after setProviderNextAttempt.
	if _, err := os.Stat(providerHealthFile()); !os.IsNotExist(err) {
		t.Fatalf("expected recordProviderResult not to write health file before saveProviderHealth, stat err=%v", err)
	}
	saveProviderHealth()
	if _, err := os.Stat(providerHealthFile()); err != nil {
		t.Fatalf("expected saveProviderHealth to write health file: %v", err)
	}
}
