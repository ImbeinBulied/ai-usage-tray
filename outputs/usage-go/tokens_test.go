package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAggregateMonthlyTokensGroupsProvidersAndModels(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	summary := tokenUsageSummary{
		ReadAt:   now.Add(-5 * time.Minute),
		TimeZone: "UTC",
		Buckets: []tokenUsageBucket{
			{
				Day: "2026-12-02", Provider: "codex", Model: "gpt-6.2-sol",
				Totals: tokenUsageTotals{UncachedInputTokens: 100, CachedInputTokens: 900, OutputTokens: 25, ReasoningTokens: 5},
			},
			{
				Day: "2026-12-03", Provider: "codex", Model: "gpt-6.2-sol",
				Totals: tokenUsageTotals{UncachedInputTokens: 50, OutputTokens: 10},
			},
			{
				Day: "2026-12-03", Provider: "opencode", Model: "deepseek-v4.1-flash",
				Totals: tokenUsageTotals{UncachedInputTokens: 400, CachedInputTokens: 500, OutputTokens: 20},
			},
			{
				Day: "2026-11-30", Provider: "antigravity", Model: "gemini-4-neon",
				Totals: tokenUsageTotals{UncachedInputTokens: 9999},
			},
		},
	}

	got := aggregateMonthlyTokens(summary, nil, now)
	if !got.Available || got.Month.Month() != time.December {
		t.Fatalf("unexpected monthly summary: %+v", got)
	}
	if len(got.Providers) != 3 {
		t.Fatalf("expected three provider rows, got %+v", got.Providers)
	}
	if codex := got.Providers[0]; codex.Provider != "codex" || codex.Tokens != 1090 || len(codex.Models) != 1 {
		t.Fatalf("unexpected Codex total: %+v", codex)
	}
	if openCode := got.Providers[1]; openCode.Provider != "opencode" || openCode.Tokens != 920 {
		t.Fatalf("unexpected OpenCode total: %+v", openCode)
	}
	if antigravity := got.Providers[2]; antigravity.Provider != "antigravity" || antigravity.Tokens != 0 {
		t.Fatalf("previous-month tokens leaked into the current month: %+v", antigravity)
	}
}

func TestCompactTokenCount(t *testing.T) {
	for tokens, want := range map[int64]string{
		999:           "999",
		1_500:         "1.5K",
		2_250_000:     "2.25M",
		1_650_000_000: "1.65B",
	} {
		if got := compactTokenCount(tokens); got != want {
			t.Errorf("compactTokenCount(%d): got %q, want %q", tokens, got, want)
		}
	}
}

func TestLoadMonthlyTokensReadsT3Cache(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	original := monthlyTokens
	t.Cleanup(func() { monthlyTokens = original })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	directory := filepath.Join(home, ".t3", "userdata")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	cache := tokenUsageCache{Entries: []tokenUsageEntry{{Summary: tokenUsageSummary{
		ReadAt:   now.Add(-time.Minute),
		TimeZone: "UTC",
		Buckets: []tokenUsageBucket{{
			Day: "2026-12-10", Provider: "codex", Model: "gpt-6.2-sol",
			Totals: tokenUsageTotals{UncachedInputTokens: 1000, CachedInputTokens: 2000, OutputTokens: 500},
		}},
	}}}}
	data, err := json.Marshal(cache)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "usage-summary-cache-v1.json"), data, 0600); err != nil {
		t.Fatal(err)
	}

	loadMonthlyTokens(now)
	if !monthlyTokens.Available || len(monthlyTokens.Providers) != 3 {
		t.Fatalf("expected a loaded monthly token summary, got %+v", monthlyTokens)
	}
	if got := monthlyTokens.Providers[0]; got.Provider != "codex" || got.Tokens != 3500 {
		t.Fatalf("unexpected Codex usage after cache load: %+v", got)
	}
}

func TestLoadMonthlyTokensScansNewCodexSessionsAfterCache(t *testing.T) {
	original := monthlyTokens
	t.Cleanup(func() { monthlyTokens = original })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")

	cacheDir := filepath.Join(home, ".t3", "userdata")
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 10, 12, 5, 0, 0, time.UTC)
	cacheTime := now.Add(-5 * time.Minute)
	cache := tokenUsageCache{Entries: []tokenUsageEntry{{Summary: tokenUsageSummary{
		ReadAt:   cacheTime,
		TimeZone: "UTC",
		Buckets: []tokenUsageBucket{{
			Day: "2026-12-10", Provider: "codex", Model: "gpt-6.2-sol",
			Totals: tokenUsageTotals{UncachedInputTokens: 1000, OutputTokens: 500},
		}},
	}}}}
	data, err := json.Marshal(cache)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "usage-summary-cache-v1.json"), data, 0600); err != nil {
		t.Fatal(err)
	}

	sessionDir := filepath.Join(home, ".codex", "sessions", "2026", "12", "10")
	if err := os.MkdirAll(sessionDir, 0700); err != nil {
		t.Fatal(err)
	}
	sessionLines := "" +
		`{"timestamp":"2026-12-10T11:59:00Z","type":"turn_context","payload":{"model":"gpt-6.2-sol"}}` + "\n" +
		`{"timestamp":"2026-12-10T11:59:30Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":100,"output_tokens":50},"last_token_usage":{"input_tokens":100,"output_tokens":50}}}}` + "\n" +
		`{"timestamp":"2026-12-10T12:01:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":400,"output_tokens":150},"last_token_usage":{"input_tokens":300,"output_tokens":100},"last_usage_includes_reasoning":false}}}` + "\n" +
		`{"timestamp":"2026-12-10T12:01:05Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":400,"output_tokens":150},"last_token_usage":{"input_tokens":300,"output_tokens":100},"last_usage_includes_reasoning":false}}}` + "\n"
	sessionPath := filepath.Join(sessionDir, "rollout.jsonl")
	if err := os.WriteFile(sessionPath, []byte(sessionLines), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(sessionPath, now, now); err != nil {
		t.Fatal(err)
	}

	loadMonthlyTokens(now)
	if !monthlyTokens.Available {
		t.Fatal("expected monthly tokens to be available")
	}
	if !monthlyTokens.ReadAt.Equal(now) {
		t.Fatalf("expected ReadAt=%v after direct scan, got %v", now, monthlyTokens.ReadAt)
	}
	if got := monthlyTokens.Providers[0]; got.Provider != "codex" || got.Tokens != 1900 {
		t.Fatalf("expected baseline 1500 + delta 400 = 1900 Codex tokens, got %+v", got)
	}
}

func TestLoadMonthlyTokensBackfillsMonthPrefixMissingFromCache(t *testing.T) {
	original := monthlyTokens
	t.Cleanup(func() { monthlyTokens = original })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("LOCALAPPDATA", "")

	cacheDir := filepath.Join(home, ".t3", "userdata")
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 10, 12, 5, 0, 0, time.UTC)
	cacheTime := now.Add(-5 * time.Minute)
	// T3 cached only a rolling window from Dec 8 onward.
	cache := tokenUsageCache{Entries: []tokenUsageEntry{{Summary: tokenUsageSummary{
		ReadAt: cacheTime, TimeZone: "UTC", SinceDay: "2026-12-08",
		Buckets: []tokenUsageBucket{{
			Day: "2026-12-09", Provider: "codex", Model: "gpt-6.2-sol",
			Totals: tokenUsageTotals{UncachedInputTokens: 100},
		}},
	}}}}
	data, err := json.Marshal(cache)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "usage-summary-cache-v1.json"), data, 0600); err != nil {
		t.Fatal(err)
	}

	sessionDir := filepath.Join(home, ".codex", "sessions", "2026", "12")
	if err := os.MkdirAll(sessionDir, 0700); err != nil {
		t.Fatal(err)
	}
	writeSession := func(name, at string, input, output int64, mtime time.Time) {
		lines := fmt.Sprintf(`{"timestamp":%q,"type":"turn_context","payload":{"model":"muse-x"}}`+"\n"+
			`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":%d,"output_tokens":%d},"last_token_usage":{"input_tokens":%d,"output_tokens":%d}}}}`+"\n",
			at, at, input, output, input, output)
		path := filepath.Join(sessionDir, name)
		if err := os.WriteFile(path, []byte(lines), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	// Early-month turn: already in local records but outside the cache window.
	writeSession("early.jsonl", "2026-12-02T10:00:00Z", 100, 50, time.Date(2026, 12, 2, 10, 5, 0, 0, time.UTC))
	// Recent turn: covered by the trailing delta after the cache read.
	writeSession("recent.jsonl", "2026-12-10T12:01:00Z", 200, 100, now)

	loadMonthlyTokens(now)
	if !monthlyTokens.Available {
		t.Fatal("expected monthly tokens to be available")
	}
	// 100 cached + 150 prefix + 300 trailing, with no double-counting.
	if got := monthlyTokens.Providers[0]; got.Provider != "codex" || got.Tokens != 550 {
		t.Fatalf("expected full-month 550 Codex tokens, got %+v", got)
	}
}

func TestLoadMonthlyTokensPrefersEntryCoveringMonthStart(t *testing.T) {
	original := monthlyTokens
	t.Cleanup(func() { monthlyTokens = original })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")

	cacheDir := filepath.Join(home, ".t3", "userdata")
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	readAt := now.Add(-time.Minute)
	// Both entries share a readAt; the first only covers Dec 8 onward.
	cache := tokenUsageCache{Entries: []tokenUsageEntry{
		{Summary: tokenUsageSummary{
			ReadAt: readAt, TimeZone: "UTC", SinceDay: "2026-12-08",
			Buckets: []tokenUsageBucket{{
				Day: "2026-12-09", Provider: "codex", Model: "gpt-6.2-sol",
				Totals: tokenUsageTotals{UncachedInputTokens: 100},
			}},
		}},
		{Summary: tokenUsageSummary{
			ReadAt: readAt, TimeZone: "UTC", SinceDay: "2026-11-15",
			Buckets: []tokenUsageBucket{{
				Day: "2026-12-02", Provider: "codex", Model: "gpt-6.2-sol",
				Totals: tokenUsageTotals{UncachedInputTokens: 1000},
			}},
		}},
	}}
	data, err := json.Marshal(cache)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "usage-summary-cache-v1.json"), data, 0600); err != nil {
		t.Fatal(err)
	}

	loadMonthlyTokens(now)
	if got := monthlyTokens.Providers[0]; got.Provider != "codex" || got.Tokens != 1000 {
		t.Fatalf("expected the month-covering entry's 1000 Codex tokens, got %+v", got)
	}
}

func TestLoadMonthlyTokensScansOpenCodeAndAntigravityAfterCache(t *testing.T) {
	original := monthlyTokens
	t.Cleanup(func() { monthlyTokens = original })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("LOCALAPPDATA", "")

	now := time.Date(2026, 12, 10, 12, 5, 0, 0, time.UTC)
	cacheTime := now.Add(-5 * time.Minute)

	cacheDir := filepath.Join(home, ".t3", "userdata")
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		t.Fatal(err)
	}
	cache := tokenUsageCache{Entries: []tokenUsageEntry{{Summary: tokenUsageSummary{
		ReadAt: cacheTime, TimeZone: "UTC", SinceDay: "2026-12-01",
		Buckets: []tokenUsageBucket{{
			Day: "2026-12-10", Provider: "opencode", Model: "muse-x",
			Totals: tokenUsageTotals{UncachedInputTokens: 1000},
		}},
	}}}}
	data, err := json.Marshal(cache)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "usage-summary-cache-v1.json"), data, 0600); err != nil {
		t.Fatal(err)
	}

	openCodeDir := filepath.Join(home, ".local", "share", "opencode")
	if err := os.MkdirAll(openCodeDir, 0700); err != nil {
		t.Fatal(err)
	}
	ocdb, err := sql.Open("sqlite", filepath.Join(openCodeDir, "opencode.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer ocdb.Close()
	if _, err := ocdb.Exec(`CREATE TABLE session_message (type TEXT, time_created INTEGER, data TEXT)`); err != nil {
		t.Fatal(err)
	}
	message := func(created time.Time, input, output, reasoning, read, write int64) string {
		return fmt.Sprintf(`{"model":{"id":"muse-x","providerID":"opencode"},"time":{"created":%d},"tokens":{"input":%d,"output":%d,"reasoning":%d,"cache":{"read":%d,"write":%d}}}`,
			created.UnixMilli(), input, output, reasoning, read, write)
	}
	// Before the cache: already in the baseline, must not double-count.
	before := cacheTime.Add(-time.Hour)
	if _, err := ocdb.Exec(`INSERT INTO session_message VALUES ('assistant', ?, ?)`,
		before.UnixMilli(), message(before, 9000, 9000, 0, 0, 0)); err != nil {
		t.Fatal(err)
	}
	// After the cache: 100+20+2*5+50+10 = 190 live tokens (reasoning counts
	// twice, mirroring T3's summary totals), plus a 15-token compaction.
	afterMsg := cacheTime.Add(2 * time.Minute)
	if _, err := ocdb.Exec(`INSERT INTO session_message VALUES ('assistant', ?, ?)`,
		afterMsg.UnixMilli(), message(afterMsg, 100, 20, 5, 50, 10)); err != nil {
		t.Fatal(err)
	}
	compaction := cacheTime.Add(3 * time.Minute)
	if _, err := ocdb.Exec(`INSERT INTO session_message VALUES ('compaction', ?, ?)`,
		compaction.UnixMilli(), message(compaction, 10, 5, 0, 0, 0)); err != nil {
		t.Fatal(err)
	}

	agdb, err := sql.Open("sqlite", filepath.Join(cacheDir, "statev2.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer agdb.Close()
	if _, err := agdb.Exec(`CREATE TABLE orchestration_v2_projection_provider_turns (provider_turn_id TEXT, status TEXT, started_at TEXT, completed_at TEXT, payload_json TEXT)`); err != nil {
		t.Fatal(err)
	}
	turn := func(model string, input, cached, creation, output, reasoning int64) string {
		return fmt.Sprintf(`{"model":%q,"turnTokenUsage":{"inputTokens":%d,"cachedInputTokens":%d,"cacheCreationTokens":%d,"outputTokens":%d,"reasoningTokens":%d,"models":[%q]}}`,
			model, input, cached, creation, output, reasoning, model)
	}
	if _, err := agdb.Exec(`INSERT INTO orchestration_v2_projection_provider_turns VALUES ('provider-turn:provider:antigravity:native-turn:x','completed','2026-12-10T11:00:00Z','2026-12-10T11:01:00Z',?)`,
		turn("gemini-x", 99999, 0, 0, 99999, 0)); err != nil {
		t.Fatal(err)
	}
	// Disjoint total: 1000 input (incl. cached/creation) + 50 output + 10 reasoning.
	if _, err := agdb.Exec(`INSERT INTO orchestration_v2_projection_provider_turns VALUES ('provider-turn:provider:antigravity:native-turn:y','completed','2026-12-10T12:02:00Z','2026-12-10T12:03:00Z',?)`,
		turn("gemini-x", 1000, 200, 100, 50, 10)); err != nil {
		t.Fatal(err)
	}

	loadMonthlyTokens(now)
	if !monthlyTokens.Available {
		t.Fatal("expected monthly tokens to be available")
	}
	if got := monthlyTokens.Providers[1]; got.Provider != "opencode" || got.Tokens != 1205 {
		t.Fatalf("expected baseline 1000 + delta 205 = 1205 OpenCode tokens, got %+v", got)
	}
	if got := monthlyTokens.Providers[2]; got.Provider != "antigravity" || got.Tokens != 1060 {
		t.Fatalf("expected 1060 live Antigravity tokens, got %+v", got)
	}
}

func encodeUvarint(v uint64) []byte {
	var out []byte
	for {
		if v < 0x80 {
			return append(out, byte(v))
		}
		out = append(out, byte(v)|0x80)
		v >>= 7
	}
}

func protoVarintField(num int, v uint64) []byte {
	return append(encodeUvarint(uint64(num<<3)), encodeUvarint(v)...)
}

func protoBytesField(num int, payload []byte) []byte {
	out := encodeUvarint(uint64(num<<3 | 2))
	out = append(out, encodeUvarint(uint64(len(payload)))...)
	return append(out, payload...)
}

func cliStepMetadata(sec int64, usage *cliUsageFixture) []byte {
	stamp := append(protoVarintField(1, uint64(sec)), protoVarintField(2, 123)...)
	blob := protoBytesField(1, stamp)
	if usage != nil {
		sub := protoVarintField(2, usage.input)
		sub = append(sub, protoVarintField(3, usage.output)...)
		sub = append(sub, protoVarintField(5, usage.cached)...)
		blob = append(blob, protoBytesField(9, sub)...)
	}
	return blob
}

type cliUsageFixture struct{ input, cached, output uint64 }

func TestScanAntigravityCLITokenDelta(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "conversation.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE steps (metadata BLOB)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE gen_metadata (data BLOB)`); err != nil {
		t.Fatal(err)
	}
	monthStart := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	monthEnd := monthStart.AddDate(0, 1, 0)
	after := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	steps := [][]byte{
		cliStepMetadata(time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC).Unix(), &cliUsageFixture{input: 9999, output: 9999}),            // before cache: excluded
		cliStepMetadata(time.Date(2026, 12, 10, 12, 3, 0, 0, time.UTC).Unix(), nil),                                                    // user step, no usage
		cliStepMetadata(time.Date(2026, 12, 10, 12, 3, 0, 0, time.UTC).Unix(), &cliUsageFixture{input: 1000, cached: 200, output: 50}), // 1250
		cliStepMetadata(time.Date(2026, 12, 11, 1, 0, 0, 0, time.UTC).Unix(), &cliUsageFixture{input: 10, output: 5}),                  // 15, next day
		cliStepMetadata(time.Date(2026, 11, 30, 23, 0, 0, 0, time.UTC).Unix(), &cliUsageFixture{input: 7777, output: 7777}),            // previous month
	}
	for _, blob := range steps {
		if _, err := db.Exec(`INSERT INTO steps VALUES (?)`, blob); err != nil {
			t.Fatal(err)
		}
	}
	gen := protoBytesField(1, protoBytesField(19, []byte("gemini-test")))
	if _, err := db.Exec(`INSERT INTO gen_metadata VALUES (?)`, gen); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, after.Add(time.Hour), after.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	got := scanAntigravityCLITokenDelta(dir, monthStart, monthEnd, after, time.UTC)
	if len(got) != 2 || got["2026-12-10"]["gemini-test"].total() != 1250 || got["2026-12-11"]["gemini-test"].total() != 15 {
		t.Fatalf("unexpected CLI token delta: %+v", got)
	}
	wantDay10 := tokenUsageTotals{UncachedInputTokens: 1000, CachedInputTokens: 200, OutputTokens: 50}
	if got["2026-12-10"]["gemini-test"] != wantDay10 {
		t.Fatalf("unexpected CLI token breakdown: got %+v, want %+v", got["2026-12-10"]["gemini-test"], wantDay10)
	}

	// With no cache baseline (after zero) the mtime gate falls back to the
	// month start, so the full month in the file is counted instead.
	full := scanAntigravityCLITokenDelta(dir, monthStart, monthEnd, time.Time{}, time.UTC)
	if len(full) != 2 || full["2026-12-10"]["gemini-test"].total() != 21248 || full["2026-12-11"]["gemini-test"].total() != 15 {
		t.Fatalf("unexpected no-baseline CLI token delta: %+v", full)
	}
}

func TestShiftTokenMonth(t *testing.T) {
	tokenMonthOffset.Store(0)
	t.Cleanup(func() { tokenMonthOffset.Store(0) })
	if shiftTokenMonth(1) {
		t.Fatal("future month must not be selectable")
	}
	if !shiftTokenMonth(-1) || tokenMonthOffset.Load() != -1 {
		t.Fatalf("expected offset -1, got %d", tokenMonthOffset.Load())
	}
	if !shiftTokenMonth(-1) || tokenMonthOffset.Load() != -2 {
		t.Fatalf("expected offset -2, got %d", tokenMonthOffset.Load())
	}
	if !shiftTokenMonth(1) || tokenMonthOffset.Load() != -1 {
		t.Fatalf("expected offset -1, got %d", tokenMonthOffset.Load())
	}
}

func TestLoadMonthlyTokensForPreviousMonth(t *testing.T) {
	original := monthlyTokens
	t.Cleanup(func() { monthlyTokens = original })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("LOCALAPPDATA", "")

	cacheDir := filepath.Join(home, ".t3", "userdata")
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	cache := tokenUsageCache{Entries: []tokenUsageEntry{{Summary: tokenUsageSummary{
		ReadAt: now.Add(-time.Minute), TimeZone: "UTC", SinceDay: "2026-12-01",
		Buckets: []tokenUsageBucket{{
			Day: "2026-12-09", Provider: "codex", Model: "gpt-6.2-sol",
			Totals: tokenUsageTotals{UncachedInputTokens: 9999},
		}},
	}}}}
	data, err := json.Marshal(cache)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "usage-summary-cache-v1.json"), data, 0600); err != nil {
		t.Fatal(err)
	}

	sessionDir := filepath.Join(home, ".codex", "sessions", "2026", "11", "20")
	if err := os.MkdirAll(sessionDir, 0700); err != nil {
		t.Fatal(err)
	}
	lines := "" +
		`{"timestamp":"2026-11-20T10:00:00Z","type":"turn_context","payload":{"model":"muse-x"}}` + "\n" +
		`{"timestamp":"2026-11-20T10:01:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":100,"output_tokens":50},"last_token_usage":{"input_tokens":100,"output_tokens":50}}}}` + "\n"
	sessionPath := filepath.Join(sessionDir, "rollout.jsonl")
	if err := os.WriteFile(sessionPath, []byte(lines), 0600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Date(2026, 11, 20, 10, 5, 0, 0, time.UTC)
	if err := os.Chtimes(sessionPath, stamp, stamp); err != nil {
		t.Fatal(err)
	}

	loadMonthlyTokensForMonth(now, -1)
	if !monthlyTokens.Available || monthlyTokens.Month.Month() != time.November {
		t.Fatalf("expected November view, got %+v", monthlyTokens)
	}
	if got := monthlyTokens.Providers[0]; got.Provider != "codex" || got.Tokens != 150 {
		t.Fatalf("expected only November's 150 Codex tokens, got %+v", got)
	}
}

func TestCodexOverlappingHomes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")
	write := func(name, data string) {
		t.Helper()
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		stamp := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	write(".t3/userdata/settings.json", `{"providerInstances":{"codex":{"driver":"codex","config":{"homePath":"~/isolated"}}}}`)
	legacy := `{"type":"session_meta","payload":{"id":"shared"}}
{"type":"turn_context","payload":{"model":"gpt"}}
{"type":"event_msg","timestamp":"2026-12-10T12:00:00Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":15}}}}
`
	response := func(id string) string {
		return fmt.Sprintf(`{"type":"token_usage_record","timestamp":"2026-12-10T12:01:00Z","payload":{"response_id":%q,"model":"gpt","usage":{"input_tokens":20,"cached_input_tokens":10,"output_tokens":5,"reasoning_output_tokens":3}}}
{"type":"event_msg","timestamp":"2026-12-10T12:01:01Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":20,"output_tokens":5}}}}
`, id)
	}
	write(".codex/sessions/a.jsonl", legacy+response("shared")+response("desktop"))
	write("isolated/archived_sessions/b.jsonl", legacy+response("shared")+strings.Repeat("x", 5<<20)+"\n"+response("t3"))
	month := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		after time.Time
		want  int64
	}{{time.Time{}, 90}, {month.Add(9*24*time.Hour + 12*time.Hour), 75}} {
		got, ok := scanCodexSessionTokens(codexSessionsDir(), month, tc.after)
		if !ok || got["2026-12-10"]["gpt"].total() != tc.want {
			t.Fatalf("after %v: got %v, want %d", tc.after, got, tc.want)
		}
	}
}

func TestLoadMonthlyTokensIncludesStandaloneCLIBeforeCacheReadAt(t *testing.T) {
	original := monthlyTokens
	t.Cleanup(func() { monthlyTokens = original })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("LOCALAPPDATA", "")

	now := time.Date(2026, 12, 10, 12, 10, 0, 0, time.UTC)
	cacheTime := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	cacheDir := filepath.Join(home, ".t3", "userdata")
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		t.Fatal(err)
	}
	cache := tokenUsageCache{Entries: []tokenUsageEntry{{Summary: tokenUsageSummary{
		ReadAt: cacheTime, TimeZone: "UTC", SinceDay: "2026-12-01",
		Buckets: []tokenUsageBucket{{
			Day: "2026-12-10", Provider: "codex", Model: "gpt-6.2-sol",
			Totals: tokenUsageTotals{UncachedInputTokens: 500, OutputTokens: 100},
		}},
	}}}}
	data, err := json.Marshal(cache)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "usage-summary-cache-v1.json"), data, 0600); err != nil {
		t.Fatal(err)
	}

	cliDir := filepath.Join(home, ".gemini", "antigravity-cli", "conversations")
	if err := os.MkdirAll(cliDir, 0700); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(cliDir, "conv1.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE steps (metadata BLOB)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE gen_metadata (data BLOB)`); err != nil {
		t.Fatal(err)
	}
	// One step BEFORE latest.ReadAt and one step AFTER latest.ReadAt.
	// T3's usage-summary-cache never contains standalone agy CLI DBs, so
	// both steps must be included.
	for _, blob := range [][]byte{
		cliStepMetadata(time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC).Unix(), &cliUsageFixture{input: 1000, cached: 400, output: 100}),
		cliStepMetadata(time.Date(2026, 12, 10, 12, 5, 0, 0, time.UTC).Unix(), &cliUsageFixture{input: 200, cached: 50, output: 25}),
	} {
		if _, err := db.Exec(`INSERT INTO steps VALUES (?)`, blob); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO gen_metadata VALUES (?)`, protoBytesField(1, protoBytesField(19, []byte("gemini-cli")))); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(dbPath, now, now); err != nil {
		t.Fatal(err)
	}

	loadMonthlyTokens(now)
	if !monthlyTokens.Available {
		t.Fatal("expected monthly tokens to be available")
	}
	// Antigravity: (1000+400+100) + (200+50+25) = 1775.
	if got := monthlyTokens.Providers[2]; got.Provider != "antigravity" || got.Tokens != 1775 {
		t.Fatalf("expected full-month 1775 Antigravity CLI tokens (including before ReadAt), got %+v", got)
	}
	// Totals must include both T3 cache buckets AND local extra deltas.
	wantTotals := tokenUsageTotals{
		UncachedInputTokens: 500 + 1000 + 200,
		CachedInputTokens:   400 + 50,
		OutputTokens:        100 + 100 + 25,
	}
	if monthlyTokens.Totals != wantTotals {
		t.Fatalf("monthlyTokens.Totals = %+v, want %+v", monthlyTokens.Totals, wantTotals)
	}
}

func TestLoadMonthlyTokensBrowsingEmptyMonthClearsPreviousMonth(t *testing.T) {
	original := monthlyTokens
	t.Cleanup(func() { monthlyTokens = original })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("LOCALAPPDATA", "")

	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	sessionDir := filepath.Join(home, ".codex", "sessions", "2026", "12", "10")
	if err := os.MkdirAll(sessionDir, 0700); err != nil {
		t.Fatal(err)
	}
	sessionPath := filepath.Join(sessionDir, "rollout.jsonl")
	lines := `{"timestamp":"2026-12-10T10:00:00Z","type":"token_usage_record","payload":{"response_id":"r1","model":"gpt-test","usage":{"input_tokens":300,"cached_input_tokens":200,"output_tokens":40}}}` + "\n"
	if err := os.WriteFile(sessionPath, []byte(lines), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(sessionPath, now, now); err != nil {
		t.Fatal(err)
	}

	// Load current month (December) with no T3 cache.
	loadMonthlyTokensForMonth(now, 0)
	if !monthlyTokens.Available || monthlyTokens.Month.Month() != time.December {
		t.Fatalf("expected December view, got %+v", monthlyTokens)
	}
	if monthlyTokens.Providers[0].Tokens != 340 {
		t.Fatalf("expected 340 Codex tokens, got %+v", monthlyTokens.Providers[0])
	}
	wantDecTotals := tokenUsageTotals{UncachedInputTokens: 100, CachedInputTokens: 200, OutputTokens: 40}
	if monthlyTokens.Totals != wantDecTotals {
		t.Fatalf("December Totals = %+v, want %+v", monthlyTokens.Totals, wantDecTotals)
	}

	// Browse to empty November with no T3 cache: must NOT leave December stuck.
	loadMonthlyTokensForMonth(now, -1)
	if !monthlyTokens.Available || monthlyTokens.Month.Month() != time.November {
		t.Fatalf("expected empty November view, got %+v", monthlyTokens)
	}
	for _, p := range monthlyTokens.Providers {
		if p.Tokens != 0 {
			t.Fatalf("expected 0 tokens in empty November for %s, got %+v", p.Provider, p)
		}
	}
	if monthlyTokens.Totals != (tokenUsageTotals{}) || len(monthlyTokens.Days) != 0 {
		t.Fatalf("expected zero totals and empty days in empty November, got %+v", monthlyTokens)
	}
}

func TestSQLiteTokenDeltaCacheSkipsErrorsAndReplacesOnWALUpdate(t *testing.T) {
	dir := t.TempDir()
	monthStart := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	monthEnd := monthStart.AddDate(0, 1, 0)
	after := time.Time{}

	// --- OpenCode token delta cache ---
	ocPath := filepath.Join(dir, "opencode.db")
	ocDB, err := sql.Open("sqlite", ocPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ocDB.Close()
	if _, err := ocDB.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		t.Fatal(err)
	}
	// Missing table -> query error must NOT be cached.
	if _, ok := scanOpenCodeTokenDelta(ocPath, monthStart, monthEnd, after, time.UTC); ok {
		t.Fatal("expected ok=false when table is missing")
	}
	key := tokenDeltaCacheKey(ocPath, monthStart, monthEnd, after, time.UTC)
	ocTokenDeltaCache.Lock()
	_, cachedOnErr := ocTokenDeltaCache.entries[key]
	ocTokenDeltaCache.Unlock()
	if cachedOnErr {
		t.Fatal("failed OpenCode SQLite scan must not be cached")
	}

	if _, err := ocDB.Exec(`CREATE TABLE session_message (type TEXT, time_created INTEGER, data TEXT)`); err != nil {
		t.Fatal(err)
	}
	ts1 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	msg1 := fmt.Sprintf(`{"model":{"id":"m1"},"time":{"created":%d},"tokens":{"input":100,"output":20,"reasoning":0}}`, ts1.UnixMilli())
	if _, err := ocDB.Exec(`INSERT INTO session_message VALUES ('assistant', ?, ?)`, ts1.UnixMilli(), msg1); err != nil {
		t.Fatal(err)
	}
	got1, ok := scanOpenCodeTokenDelta(ocPath, monthStart, monthEnd, after, time.UTC)
	if !ok || got1["2026-12-10"]["m1"].total() != 120 {
		t.Fatalf("first scan: ok=%v got=%+v", ok, got1)
	}
	// Update via WAL and rescan: result must update and replace in-place.
	ts2 := ts1.Add(time.Minute)
	msg2 := fmt.Sprintf(`{"model":{"id":"m1"},"time":{"created":%d},"tokens":{"input":50,"output":10,"reasoning":0}}`, ts2.UnixMilli())
	if _, err := ocDB.Exec(`INSERT INTO session_message VALUES ('assistant', ?, ?)`, ts2.UnixMilli(), msg2); err != nil {
		t.Fatal(err)
	}
	got2, ok := scanOpenCodeTokenDelta(ocPath, monthStart, monthEnd, after, time.UTC)
	if !ok || got2["2026-12-10"]["m1"].total() != 180 {
		t.Fatalf("after WAL update: ok=%v got=%+v", ok, got2)
	}
	ocTokenDeltaCache.Lock()
	ocCount := 0
	for k := range ocTokenDeltaCache.entries {
		if k.path == ocPath {
			ocCount++
		}
	}
	ocTokenDeltaCache.Unlock()
	if ocCount != 1 {
		t.Fatalf("expected 1 cache entry for %s after WAL update, got %d", ocPath, ocCount)
	}

	// --- Antigravity CLI cliDBSteps error handling ---
	cliPath := filepath.Join(dir, "cli.db")
	cliDB, err := sql.Open("sqlite", cliPath)
	if err != nil {
		t.Fatal(err)
	}
	defer cliDB.Close()
	if _, err := cliDB.Exec(`CREATE TABLE gen_metadata (data BLOB)`); err != nil {
		t.Fatal(err)
	}
	// steps table missing -> must return ok=false and NOT cache empty.
	if _, _, ok := cliDBSteps(cliPath); ok {
		t.Fatal("expected ok=false when steps table is missing")
	}
	cliCache.Lock()
	_, cliCachedOnErr := cliCache.entries[cliPath]
	cliCache.Unlock()
	if cliCachedOnErr {
		t.Fatal("failed cliDBSteps query must not be cached")
	}
}

func TestCodexTokenCacheSkipsErrorsAndPrunesDeletedFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")

	dir := filepath.Join(home, ".codex", "sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	keepPath := filepath.Join(dir, "keep.jsonl")
	delPath := filepath.Join(dir, "delete.jsonl")
	line := func(id string) string {
		return fmt.Sprintf(`{"timestamp":"2026-12-10T10:00:00Z","type":"token_usage_record","payload":{"response_id":%q,"model":"gpt","usage":{"input_tokens":50,"output_tokens":10}}}`, id) + "\n"
	}
	if err := os.WriteFile(keepPath, []byte(line("k1")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(delPath, []byte(line("d1")), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(keepPath)
	if err != nil {
		t.Fatal(err)
	}

	// Failed read must not be cached.
	missingPath := filepath.Join(dir, "missing.jsonl")
	if _, ok := codexTokenContributions(missingPath, info); ok {
		t.Fatal("expected ok=false for missing file")
	}
	codexTokenCache.Lock()
	_, cachedMissing := codexTokenCache.entries[missingPath]
	codexTokenCache.Unlock()
	if cachedMissing {
		t.Fatal("failed codexTokenContributions read must not be cached")
	}

	month := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	got, ok := scanCodexSessionTokens(dir, month, time.Time{})
	if !ok || got["2026-12-10"]["gpt"].total() != 120 {
		t.Fatalf("initial scan: ok=%v got=%+v", ok, got)
	}

	if err := os.Remove(delPath); err != nil {
		t.Fatal(err)
	}
	got2, ok := scanCodexSessionTokens(dir, month, time.Time{})
	if !ok || got2["2026-12-10"]["gpt"].total() != 60 {
		t.Fatalf("after delete: ok=%v got=%+v", ok, got2)
	}
	codexTokenCache.Lock()
	_, delStillCached := codexTokenCache.entries[delPath]
	_, keepStillCached := codexTokenCache.entries[keepPath]
	codexTokenCache.Unlock()
	if delStillCached {
		t.Fatal("deleted codex session file was not pruned from codexTokenCache")
	}
	if !keepStillCached {
		t.Fatal("existing codex session file was unexpectedly evicted from codexTokenCache")
	}
}

func TestCodexLogDirsCachesSettingsAndExpandsTilde(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	// Bare ~, ~/, and Windows ~\ expansion.
	if got := expandHomePath(home, "~"); got != home {
		t.Fatalf("expandHomePath(~) = %q, want %q", got, home)
	}
	if got := expandHomePath(home, "~/a/b"); got != filepath.Join(home, "a", "b") {
		t.Fatalf("expandHomePath(~/a/b) = %q, want %q", got, filepath.Join(home, "a", "b"))
	}
	if got := expandHomePath(home, `~\win\codex`); got != filepath.Join(home, "win", "codex") {
		t.Fatalf(`expandHomePath(~\win\codex) = %q, want %q`, got, filepath.Join(home, "win", "codex"))
	}

	settingsPath := filepath.Join(home, ".t3", "userdata", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0700); err != nil {
		t.Fatal(err)
	}
	// Corrupt JSON must not be cached.
	if err := os.WriteFile(settingsPath, []byte(`{invalid`), 0600); err != nil {
		t.Fatal(err)
	}
	if dirs := t3CodexHomeDirs(home); len(dirs) != 0 {
		t.Fatalf("expected no dirs on invalid JSON, got %v", dirs)
	}
	t3CodexHomesCache.Lock()
	cachedCorrupt := t3CodexHomesCache.valid && t3CodexHomesCache.path == settingsPath
	t3CodexHomesCache.Unlock()
	if cachedCorrupt {
		t.Fatal("invalid settings.json must not be cached")
	}

	validJSON := `{"providerInstances":{"a":{"driver":"codex","config":{"homePath":"~\\winhome"}},"b":{"driver":"codex","config":{"homePath":"~"}}}}`
	if err := os.WriteFile(settingsPath, []byte(validJSON), 0600); err != nil {
		t.Fatal(err)
	}
	dirs := codexLogDirs("")
	want1 := filepath.Join(home, "sessions")
	want2 := filepath.Join(home, "winhome", "sessions")
	found1, found2 := false, false
	for _, d := range dirs {
		if d == want1 {
			found1 = true
		}
		if d == want2 {
			found2 = true
		}
	}
	if !found1 || !found2 {
		t.Fatalf("codexLogDirs missing expanded dirs %q and %q: got %v", want1, want2, dirs)
	}
}

func TestScanAntigravityCLITokenDeltaManyDBs(t *testing.T) {
	dir := t.TempDir()
	monthStart := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	monthEnd := monthStart.AddDate(0, 1, 0)
	ts := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	const numDBs = 12
	for i := 0; i < numDBs; i++ {
		path := filepath.Join(dir, fmt.Sprintf("conv-%02d.db", i))
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`CREATE TABLE steps (metadata BLOB); CREATE TABLE gen_metadata (data BLOB);`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO steps VALUES (?)`, cliStepMetadata(ts.Unix(), &cliUsageFixture{input: 100, cached: 50, output: 25})); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO gen_metadata VALUES (?)`, protoBytesField(1, protoBytesField(19, []byte("gemini-batch")))); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, ts, ts); err != nil {
			t.Fatal(err)
		}
	}

	got := scanAntigravityCLITokenDelta(dir, monthStart, monthEnd, time.Time{}, time.UTC)
	want := tokenUsageTotals{
		UncachedInputTokens: numDBs * 100,
		CachedInputTokens:   numDBs * 50,
		OutputTokens:        numDBs * 25,
	}
	if got["2026-12-10"]["gemini-batch"] != want {
		t.Fatalf("got %+v, want %+v", got["2026-12-10"]["gemini-batch"], want)
	}
}
