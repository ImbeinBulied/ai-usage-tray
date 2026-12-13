package main

import (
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
