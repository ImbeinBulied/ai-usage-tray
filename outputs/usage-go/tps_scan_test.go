package main

import (
	"database/sql"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Codex can log tool results before the token_count for the response that
// requested them. Measure generation to the last generated item, not to the
// later tool result or token_count event.
func TestScanCodexTPSFileMeasuresGenerationAcrossToolCalls(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout.jsonl")
	lines := "" +
		`{"timestamp":"2026-12-12T10:00:00.000Z","type":"turn_context","payload":{"model":"gpt-test"}}` + "\n" +
		`{"timestamp":"2026-12-12T10:00:01.000Z","type":"event_msg","payload":{"type":"task_started"}}` + "\n" +
		`{"timestamp":"2026-12-12T10:00:05.000Z","type":"response_item","payload":{"type":"reasoning"}}` + "\n" +
		`{"timestamp":"2026-12-12T10:00:07.000Z","type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c1"}}` + "\n" +
		`{"timestamp":"2026-12-12T10:00:09.000Z","type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":"ok"}}` + "\n" +
		`{"timestamp":"2026-12-12T10:00:09.000Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"output_tokens":120}}}}` + "\n" +
		`{"timestamp":"2026-12-12T10:00:12.000Z","type":"response_item","payload":{"type":"custom_tool_call","name":"apply_patch","call_id":"c2"}}` + "\n" +
		`{"timestamp":"2026-12-12T10:00:14.000Z","type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"c2","output":"done"}}` + "\n" +
		`{"timestamp":"2026-12-12T10:00:14.010Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"output_tokens":80}}}}` + "\n"
	if err := os.WriteFile(path, []byte(lines), 0644); err != nil {
		t.Fatal(err)
	}

	got, _ := scanCodexTPSFile(path)
	if len(got) != 2 {
		t.Fatalf("expected 2 samples, got %d", len(got))
	}
	// First response: 120 tokens from task_started to the generated call.
	// 6s elapsed, so 20 tok/s. The tool result and token_count arrive later.
	if math.Abs(got[0].TPS-20) > 0.01 {
		t.Fatalf("expected first TPS 20, got %v", got[0].TPS)
	}
	// Second response: 80 tokens across the 3s gap between the previous
	// token_count and the next generated call, so ~26.67 tok/s.
	if math.Abs(got[1].TPS-(80.0/3.0)) > 0.01 {
		t.Fatalf("expected second TPS %.2f, got %v", 80.0/3.0, got[1].TPS)
	}
}

// Repeat scans reuse cached samples for unchanged files but must rescan a
// file that grew (session logs are append-only).
func TestScanCodexTPSCacheRescansChangedFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout.jsonl")
	oneTurn := "" +
		`{"timestamp":"2026-12-12T10:00:00.000Z","type":"turn_context","payload":{"model":"gpt-test"}}` + "\n" +
		`{"timestamp":"2026-12-12T10:00:01.000Z","type":"event_msg","payload":{"type":"task_started"}}` + "\n" +
		`{"timestamp":"2026-12-12T10:00:02.000Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"output_tokens":100}}}}` + "\n"
	if err := os.WriteFile(path, []byte(oneTurn), 0644); err != nil {
		t.Fatal(err)
	}

	first, _ := scanCodexTPS(dir, 40)
	if len(first) != 1 {
		t.Fatalf("first scan: expected 1 sample, got %d", len(first))
	}
	again, _ := scanCodexTPS(dir, 40)
	if len(again) != 1 || again[0] != first[0] {
		t.Fatalf("unchanged rescan: got %v, want same sample as %v", again, first)
	}

	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatal(err)
	}
	secondTurn := "" +
		`{"timestamp":"2026-12-12T10:01:00.000Z","type":"event_msg","payload":{"type":"task_started"}}` + "\n" +
		`{"timestamp":"2026-12-12T10:01:02.000Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"output_tokens":50}}}}` + "\n"
	if _, err := f.WriteString(secondTurn); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	// Ensure modtime differs even on coarse filesystems.
	now := time.Now()
	if err := os.Chtimes(path, now, now); err != nil {
		t.Fatal(err)
	}

	grown, _ := scanCodexTPS(dir, 40)
	if len(grown) != 2 {
		t.Fatalf("after append: expected 2 samples (changed file rescanned), got %d", len(grown))
	}
}

func TestLiveCodexHomes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")
	write := func(path, data string) {
		path = filepath.Join(home, path)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(".t3/userdata/settings.json", `{"providerInstances":{"codex":{"driver":"codex","config":{"homePath":"~/isolated"}}}}`)
	a := `{"timestamp":"2027-01-01T00:00:00Z","type":"token_usage_record","payload":{"response_id":"a","model":"gpt","usage":{"input_tokens":100,"cached_input_tokens":90}}}
`
	write(".codex/sessions/a.jsonl", a)
	write("isolated/archived_sessions/b.jsonl", a+`{"timestamp":"2027-01-01T00:01:00Z","type":"token_usage_record","payload":{"response_id":"b","model":"gpt","usage":{"input_tokens":200,"cached_input_tokens":190}}}
`)
	_, samples := scanCodexTPS(codexSessionsDir(), 1)
	got := aggregateLiveCache(samples, time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC))
	if got.Samples != 2 || got.Totals.CachedInputTokens != 280 || got.Totals.inputTotal() != 300 {
		t.Fatalf("unexpected live cache: %+v", got)
	}
}

func TestScanCodexTPSFileDrainsLinesOver4MiBAndPopulatesTokenCache(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "huge.jsonl")
	hugeLine := `{"timestamp":"2026-12-12T10:00:00.500Z","type":"response_item","payload":{"type":"message","role":"user","content":"` + strings.Repeat("a", 5<<20) + `"}}` + "\n"
	lines := "" +
		`{"timestamp":"2026-12-12T10:00:00.000Z","type":"turn_context","payload":{"model":"gpt-huge"}}` + "\n" +
		hugeLine +
		`{"timestamp":"2026-12-12T10:00:01.000Z","type":"event_msg","payload":{"type":"task_started"}}` + "\n" +
		`{"timestamp":"2026-12-12T10:00:03.000Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":500,"cached_input_tokens":400,"output_tokens":100}}}}` + "\n"
	if err := os.WriteFile(path, []byte(lines), 0644); err != nil {
		t.Fatal(err)
	}

	tpsGot, cacheGot := scanCodexTPSFile(path)
	if len(tpsGot) != 1 {
		t.Fatalf("expected 1 TPS sample after >4 MiB line, got %d", len(tpsGot))
	}
	if math.Abs(tpsGot[0].TPS-50.0) > 0.01 {
		t.Fatalf("expected 50 TPS after >4 MiB line, got %v", tpsGot[0].TPS)
	}
	if len(cacheGot) != 1 || cacheGot[0].Totals.CachedInputTokens != 400 || cacheGot[0].Totals.UncachedInputTokens != 100 {
		t.Fatalf("unexpected cache samples after >4 MiB line: %+v", cacheGot)
	}

	// Single-pass TPS scan must also populate codexTokenCache for the file.
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	codexTokenCache.Lock()
	entry, cached := codexTokenCache.entries[path]
	codexTokenCache.Unlock()
	if !cached || entry.size != info.Size() || !entry.modTime.Equal(info.ModTime()) || len(entry.contribs) != 1 {
		t.Fatalf("expected single-pass scan to populate codexTokenCache, got cached=%v entry=%+v", cached, entry)
	}
}

func TestSQLiteTPSCacheSkipsErrorsAndReplacesOnWALUpdate(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "opencode.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		t.Fatal(err)
	}

	// Missing table -> query fails and must not be cached.
	if tps, cache := scanOpenCodeTPS(dbPath, 10); len(tps) != 0 || len(cache) != 0 {
		t.Fatalf("expected empty result on missing table, got %v %v", tps, cache)
	}
	ocTPSCache.Lock()
	_, cachedOnErr := ocTPSCache.entries[tpsCacheKey{path: dbPath, limit: 10}]
	ocTPSCache.Unlock()
	if cachedOnErr {
		t.Fatal("failed OpenCode TPS scan must not be cached")
	}

	if _, err := db.Exec(`CREATE TABLE session_message (id TEXT, type TEXT, data TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO session_message VALUES ('m1', 'assistant', ?)`,
		`{"model":{"id":"m1"},"time":{"created":1797061680000,"firstToken":1797061681000,"streamed":1797061683000},"tokens":{"input":100,"output":200,"reasoning":0}}`); err != nil {
		t.Fatal(err)
	}
	tps1, _ := scanOpenCodeTPS(dbPath, 10)
	if len(tps1) != 1 {
		t.Fatalf("expected 1 TPS sample, got %d", len(tps1))
	}

	// Append via WAL and rescan: must pick up new row and replace in-place.
	if _, err := db.Exec(`INSERT INTO session_message VALUES ('m2', 'assistant', ?)`,
		`{"model":{"id":"m1"},"time":{"created":1797061690000,"firstToken":1797061691000,"streamed":1797061693000},"tokens":{"input":100,"output":300,"reasoning":0}}`); err != nil {
		t.Fatal(err)
	}
	tps2, _ := scanOpenCodeTPS(dbPath, 10)
	if len(tps2) != 2 {
		t.Fatalf("expected 2 TPS samples after WAL update, got %d", len(tps2))
	}
	ocTPSCache.Lock()
	count := 0
	for k := range ocTPSCache.entries {
		if k.path == dbPath {
			count++
		}
	}
	ocTPSCache.Unlock()
	if count != 1 {
		t.Fatalf("expected 1 ocTPSCache entry for %s after WAL update, got %d", dbPath, count)
	}
}

func TestScanCodexTPSFileCheckedReturnsFalseOnMissingFile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist.jsonl")
	if _, _, ok := scanCodexTPSFileChecked(missing); ok {
		t.Fatal("expected ok=false for missing file")
	}
}
