package main

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestFetchUsageRunsProvidersInParallel(t *testing.T) {
	orig := providers
	t.Cleanup(func() { providers = orig })

	for i := range providers {
		name := providers[i].name
		providers[i].fetch = func() (quotas, error) {
			time.Sleep(120 * time.Millisecond)
			return quotas{name + "/Weekly": {Left: 50}}, nil
		}
	}

	start := time.Now()
	result := fetchUsage(allProviders)
	elapsed := time.Since(start)

	if elapsed >= 300*time.Millisecond {
		t.Fatalf("expected parallel fetch under 300ms, took %v", elapsed)
	}
	for i, ok := range result.Success {
		if !ok {
			t.Fatalf("provider %d did not succeed", i)
		}
	}
	if len(result.Data) != len(providers) {
		t.Fatalf("expected %d quotas, got %d", len(providers), len(result.Data))
	}
}

func TestUsageCacheRoundTripFiltersExpiredAndAttachesPlan(t *testing.T) {
	origPos := positionFile
	origPlans := plans
	t.Cleanup(func() {
		positionFile = origPos
		plans = origPlans
	})

	dir := t.TempDir()
	positionFile = filepath.Join(dir, "position.txt")

	now := time.Date(2026, 12, 8, 15, 0, 0, 0, time.UTC)
	activeReset := now.Add(48 * time.Hour)
	expiredReset := now.Add(-1 * time.Hour)

	plans = map[string]pacePlan{
		"Codex/Weekly": {
			Reset:       activeReset,
			Length:      week,
			Day:         5,
			OpeningLeft: 40,
			PerDay:      20,
			LastLeft:    35,
			LastSeen:    now.Add(-5 * time.Minute),
		},
	}

	saveUsageCache(quotas{
		"Codex/Weekly":   {Left: 35, Reset: activeReset, Length: week},
		"Codex/5h":       {Left: 10, Reset: expiredReset, Length: 5 * time.Hour},
		"OpenCode Go/5h": {Left: 80},
	})

	loaded := quotas{}
	loadUsageCache(loaded, now)

	if _, ok := loaded["Codex/5h"]; ok {
		t.Fatal("expected expired quota to be filtered out")
	}
	q, ok := loaded["Codex/Weekly"]
	if !ok {
		t.Fatal("expected unexpired quota to be loaded")
	}
	if q.Plan == nil || q.Plan.OpeningLeft != 40 {
		t.Fatalf("expected matching pace plan to be attached, got %+v", q.Plan)
	}
	if got, ok := loaded["OpenCode Go/5h"]; !ok || got.Left != 80 {
		t.Fatalf("expected zero-reset quota to be loaded, got %+v (ok=%v)", got, ok)
	}
}

func TestApplyUsageKeepsNewerLiveDataOverOlderT3Snapshot(t *testing.T) {
	origPos := positionFile
	origPlans := plans
	t.Cleanup(func() {
		positionFile = origPos
		plans = origPlans
	})

	positionFile = filepath.Join(t.TempDir(), "position.txt")
	plans = map[string]pacePlan{}

	now := time.Date(2026, 12, 8, 21, 25, 0, 0, time.UTC)
	reset := now.Add(48 * time.Hour)
	data := quotas{
		"OpenCode Go/Monthly": {Left: 6, Reset: reset, Length: 30 * allocationDay},
	}

	// Older T3 snapshot must not overwrite unexpired live data in memory.
	applyUsage(data, refreshResult{
		Data: quotas{
			"OpenCode Go/Monthly": {Left: 7, Reset: reset, Length: 30 * allocationDay, CheckedAt: now.Add(-4 * time.Hour)},
		},
		Success: [len(providers)]bool{false, true, false},
	}, now)
	if got := data["OpenCode Go/Monthly"]; got.Left != 6 || !got.CheckedAt.IsZero() {
		t.Fatalf("stale T3 snapshot overwrote live data: %+v", got)
	}

	// On an empty cache, the T3 snapshot should still be accepted.
	empty := quotas{}
	snapTime := now.Add(-4 * time.Hour)
	applyUsage(empty, refreshResult{
		Data: quotas{
			"OpenCode Go/Monthly": {Left: 7, Reset: reset, Length: 30 * allocationDay, CheckedAt: snapTime},
		},
		Success: [len(providers)]bool{false, true, false},
	}, now)
	if got := empty["OpenCode Go/Monthly"]; got.Left != 7 || !got.CheckedAt.Equal(snapTime) {
		t.Fatalf("expected T3 snapshot on empty state, got %+v", got)
	}
}

func TestApplyUsageIsolatesSnapshotFreshnessPerAntigravityAccount(t *testing.T) {
	origPos := positionFile
	origPlans := plans
	t.Cleanup(func() {
		positionFile = origPos
		plans = origPlans
	})

	positionFile = filepath.Join(t.TempDir(), "position.txt")
	plans = map[string]pacePlan{}

	now := time.Date(2026, 12, 18, 21, 0, 0, 0, time.UTC)
	reset := now.Add(48 * time.Hour)
	data := quotas{
		"Antigravity/Gemini/Weekly":     {Left: 25, Reset: reset, Length: week},
		"Antigravity/sam/Gemini/Weekly": {Left: 56, Reset: reset.Add(week), Length: week},
	}

	applyUsage(data, refreshResult{
		Data: quotas{
			"Antigravity/Gemini/Weekly":     {Left: 19.5, Reset: reset, Length: week},
			"Antigravity/sam/Gemini/Weekly": {Left: 80, Reset: reset.Add(week), Length: week, CheckedAt: now.Add(-2 * time.Hour)},
		},
		Success: [len(providers)]bool{false, false, true},
	}, now)

	if got := data["Antigravity/Gemini/Weekly"]; got.Left != 19.5 {
		t.Fatalf("expected live primary account to update, got %+v", got)
	}
	if got := data["Antigravity/sam/Gemini/Weekly"]; got.Left != 56 || !got.CheckedAt.IsZero() {
		t.Fatalf("expected older secondary snapshot not to overwrite live secondary reading, got %+v", got)
	}
}

func TestApplyUsagePreservesFailedAntigravityAccounts(t *testing.T) {
	origPos := positionFile
	origPlans := plans
	t.Cleanup(func() {
		positionFile = origPos
		plans = origPlans
	})
	positionFile = filepath.Join(t.TempDir(), "position.txt")
	plans = map[string]pacePlan{}

	now := time.Date(2026, 12, 18, 21, 0, 0, 0, time.UTC)
	reset := now.Add(48 * time.Hour)
	data := quotas{
		"Antigravity/Gemini/Weekly":     {Left: 25, Reset: reset, Length: week},
		"Antigravity/sam/Gemini/Weekly": {Left: 56, Reset: reset.Add(week), Length: week},
	}

	// Primary succeeds while secondary failed and is absent from result.Data:
	// secondary's cached quota must NOT be wiped.
	applyUsage(data, refreshResult{
		Data: quotas{
			"Antigravity/Gemini/Weekly": {Left: 20, Reset: reset, Length: week},
		},
		Success: [len(providers)]bool{false, false, true},
	}, now)

	if got := data["Antigravity/Gemini/Weekly"]; got.Left != 20 {
		t.Fatalf("expected primary to update, got %+v", got)
	}
	if got, ok := data["Antigravity/sam/Gemini/Weekly"]; !ok || got.Left != 56 {
		t.Fatalf("expected failed secondary cached quota to be preserved, got %+v (ok=%v)", got, ok)
	}

	// Primary fails while secondary succeeds under its own scoped key:
	// primary's cached quota must NOT be wiped.
	applyUsage(data, refreshResult{
		Data: quotas{
			"Antigravity/sam/Gemini/Weekly": {Left: 50, Reset: reset.Add(week), Length: week},
		},
		Success: [len(providers)]bool{false, false, true},
	}, now)

	if got, ok := data["Antigravity/Gemini/Weekly"]; !ok || got.Left != 20 {
		t.Fatalf("expected failed primary cached quota to be preserved, got %+v (ok=%v)", got, ok)
	}
	if got := data["Antigravity/sam/Gemini/Weekly"]; got.Left != 50 {
		t.Fatalf("expected secondary to update, got %+v", got)
	}
}

func TestFetchUsageFiltersExpiredT3FallbackAndPreservesLiveError(t *testing.T) {
	origProviders := providers
	origNow := t3Now
	t.Cleanup(func() {
		providers = origProviders
		t3Now = origNow
	})

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	t3Now = func() time.Time { return now }

	// Provider 0: live ok
	providers[0].fetch = func() (quotas, error) {
		return quotas{"Codex/Weekly": {Left: 80, Reset: now.Add(48 * time.Hour), Length: week}}, nil
	}
	// Provider 1: T3 fallback with one expired window and one active window
	providers[1].fetch = func() (quotas, error) {
		return markT3FallbackError(quotas{
			"OpenCode Go/5h":      {Left: 90, Reset: now.Add(-time.Hour), Length: 5 * time.Hour, CheckedAt: now.Add(-2 * time.Hour)},
			"OpenCode Go/Monthly": {Left: 60, Reset: now.Add(24 * time.Hour), Length: 30 * allocationDay, CheckedAt: now.Add(-2 * time.Hour)},
		}, errors.New("HTTP 503")), nil
	}
	// Provider 2: T3 fallback where ALL windows are expired
	providers[2].fetch = func() (quotas, error) {
		return markT3FallbackError(quotas{
			"Antigravity/Gemini/Weekly": {Left: 70, Reset: now.Add(-time.Minute), Length: week, CheckedAt: now.Add(-time.Hour)},
		}, errors.New("Antigravity upstream down")), nil
	}

	result := fetchUsage(allProviders)

	if !result.Success[0] || result.Errors[0] != "" {
		t.Fatalf("expected Codex live success, got success=%v err=%q", result.Success[0], result.Errors[0])
	}
	if result.Success[1] || result.Errors[1] != "HTTP 503" {
		t.Fatalf("expected OpenCode Go T3 fallback to preserve live error, got success=%v err=%q", result.Success[1], result.Errors[1])
	}
	if _, ok := result.Data["OpenCode Go/5h"]; ok {
		t.Fatal("expected expired OpenCode Go T3 window to be filtered out")
	}
	if got, ok := result.Data["OpenCode Go/Monthly"]; !ok || got.Left != 60 {
		t.Fatalf("expected active OpenCode Go T3 window to remain, got %+v (ok=%v)", got, ok)
	}
	if result.Success[2] || result.Errors[2] != "Antigravity upstream down" {
		t.Fatalf("expected all-expired Antigravity T3 snapshot to fail with live error, got success=%v err=%q", result.Success[2], result.Errors[2])
	}
	if _, ok := result.Data["Antigravity/Gemini/Weekly"]; ok {
		t.Fatal("expected expired Antigravity T3 window to be ignored")
	}

	// applyUsage should still apply the valid unexpired T3 fallback for OpenCode Go
	// on an empty cache even though Success[1] is false.
	origPos, origPlans := positionFile, plans
	t.Cleanup(func() {
		positionFile = origPos
		plans = origPlans
	})
	positionFile = filepath.Join(t.TempDir(), "position.txt")
	plans = map[string]pacePlan{}
	current := quotas{}
	applyUsage(current, result, now)
	if got, ok := current["OpenCode Go/Monthly"]; !ok || got.Left != 60 {
		t.Fatalf("expected active T3 fallback to populate empty cache, got %+v (ok=%v)", got, ok)
	}
}

func TestCodexSessionDrainsStaleLinesAndUnblocksReaderOnReset(t *testing.T) {
	zeroCodexRetryDelay(t)

	// 1. Stale notifications and old request IDs are drained while the upcoming
	// response is preserved.
	s, _ := fakeCodexSession(
		`{"method":"account/rateLimits/updated","params":{}}`,
		`{"id":1,"result":{"capabilities":{}}}`,
		`{"id":2,"result":{"rateLimits":{"primary":{"usedPercent":10,"windowDurationMins":300,"resetsAt":1797158211},"secondary":null}}}`,
	)
	got, err := s.readRateLimits(time.Second)
	if err != nil {
		t.Fatalf("unexpected error with stale lines buffered: %v", err)
	}
	if got["Codex/5h"].Left != 90 {
		t.Fatalf("expected 90%% left, got %+v", got)
	}

	// 2. A blocked stdout reader goroutine (full lines buffer) must exit cleanly
	// when resetLocked() closes stop, instead of leaking forever.
	pr, pw := io.Pipe()
	defer pw.Close()
	lines := make(chan []byte, 1)
	lines <- []byte("already-full")
	done := make(chan struct{})
	stop := make(chan struct{})
	go func() {
		defer close(done)
		scan := bufio.NewScanner(pr)
		for scan.Scan() {
			b := append([]byte(nil), scan.Bytes()...)
			select {
			case lines <- b:
			case <-stop:
				return
			}
		}
	}()
	written := make(chan struct{})
	go func() {
		_, _ = pw.Write([]byte("blocked-line\n"))
		close(written)
	}()
	<-written

	blocked := &codexSession{
		lines: lines,
		done:  done,
		stop:  stop,
	}
	blocked.resetLocked()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("stdout reader goroutine remained blocked after resetLocked()")
	}
	_ = pr.Close()
}

func TestCodexSessionRecyclesAfterMaxAgeAndCloseCodexClient(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake codex is a shell script")
	}
	origMaxAge := codexMaxSessionAge
	t.Cleanup(func() { codexMaxSessionAge = origMaxAge })
	codexMaxSessionAge = time.Hour

	binDir := t.TempDir()
	script := filepath.Join(binDir, "codex")
	body := `#!/bin/sh
printf '{"method":"startup/notice","params":{}}\n'
while IFS= read -r line; do
	case "$line" in
	*'"method":"initialize"'*)
		printf '{"id":1,"result":{"capabilities":{}}}\n'
		;;
	*'"method":"account/rateLimits/read"'*)
		id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
		printf '{"id":%s,"result":{"rateLimits":{"primary":{"usedPercent":15,"windowDurationMins":300,"resetsAt":1797158211},"secondary":null}}}\n' "$id"
		;;
	esac
done
`
	if err := os.WriteFile(script, []byte(body), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Cleanup(closeCodexClient)

	q, err := codexClient.readRateLimits(5 * time.Second)
	if err != nil {
		t.Fatalf("first codex read failed: %v", err)
	}
	if q["Codex/5h"].Left != 85 {
		t.Fatalf("unexpected first codex quota: %+v", q)
	}

	codexClient.mu.Lock()
	firstPID := codexClient.cmd.Process.Pid
	codexClient.startedAt = time.Now().Add(-2 * time.Hour)
	codexClient.mu.Unlock()

	q, err = codexClient.readRateLimits(5 * time.Second)
	if err != nil {
		t.Fatalf("recycled codex read failed: %v", err)
	}
	if q["Codex/5h"].Left != 85 {
		t.Fatalf("unexpected recycled codex quota: %+v", q)
	}

	codexClient.mu.Lock()
	secondPID := codexClient.cmd.Process.Pid
	codexClient.mu.Unlock()
	if secondPID == firstPID {
		t.Fatalf("expected expired codex app-server to be recycled, PID stayed %d", firstPID)
	}

	closeCodexClient()

	codexClient.mu.Lock()
	cleared := codexClient.cmd == nil && codexClient.startedAt.IsZero() && codexClient.stop == nil
	codexClient.mu.Unlock()
	if !cleared {
		t.Fatal("expected closeCodexClient to reset codexClient state")
	}
}

func TestOpenCodeGoKeyDoesNotCacheTransientReadError(t *testing.T) {
	dir := t.TempDir()
	opencodeDir := filepath.Join(dir, "opencode")
	if err := os.MkdirAll(opencodeDir, 0700); err != nil {
		t.Fatal(err)
	}
	authPath := filepath.Join(opencodeDir, "auth.json")
	valid := []byte(`{"opencode-go":{"key":"secret-key"}}`)
	// Write malformed JSON with the exact same byte length as valid JSON.
	corrupt := []byte(`{"opencode-go":                     `)
	if len(corrupt) != len(valid) {
		t.Fatalf("test setup error: len(corrupt)=%d != len(valid)=%d", len(corrupt), len(valid))
	}
	if err := os.WriteFile(authPath, corrupt, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENCODE_API_KEY", "")
	t.Setenv("OPENCODE_GO_KEY_FILE", "")
	t.Setenv("XDG_DATA_HOME", dir)

	openCodeKeyCache.Lock()
	openCodeKeyCache.path = ""
	openCodeKeyCache.value = ""
	openCodeKeyCache.Unlock()

	if key, err := openCodeGoKey(); err == nil || key != "" {
		t.Fatalf("expected error on corrupt auth.json, got key=%q err=%v", key, err)
	}

	// Replace with valid JSON having the EXACT same byte length and modtime
	// as the corrupt file: if the transient error had been cached as empty,
	// this would still return "".
	info, err := os.Stat(authPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(authPath, valid, 0600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(authPath, info.ModTime(), info.ModTime())

	got, err := openCodeGoKey()
	if err != nil || got != "secret-key" {
		t.Fatalf("expected secret-key after transient error recovered, got key=%q err=%v", got, err)
	}
}
