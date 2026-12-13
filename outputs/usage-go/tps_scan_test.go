package main

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A function_call_output line resets the step clock, so the token_count
// after it measures from the output, not from task_started. The scan's
// line prefilter must not skip these lines ("function_call_output" does
// not contain "tool_call_output").
func TestScanCodexTPSFileFunctionCallOutputStepStart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout.jsonl")
	lines := "" +
		`{"timestamp":"2026-12-12T10:00:00.000Z","type":"turn_context","payload":{"model":"gpt-test"}}` + "\n" +
		`{"timestamp":"2026-12-12T10:00:01.000Z","type":"event_msg","payload":{"type":"task_started"}}` + "\n" +
		`{"timestamp":"2026-12-12T10:00:03.000Z","type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":"ok"}}` + "\n" +
		`{"timestamp":"2026-12-12T10:00:04.000Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"output_tokens":100}}}}` + "\n"
	if err := os.WriteFile(path, []byte(lines), 0644); err != nil {
		t.Fatal(err)
	}

	got, _ := scanCodexTPSFile(path)
	if len(got) != 1 {
		t.Fatalf("expected 1 sample, got %d", len(got))
	}
	// 100 output tokens over the 1s since the tool output => 100 tok/s.
	// From task_started it would be 3s => ~33 tok/s.
	if math.Abs(got[0].TPS-100) > 0.01 {
		t.Fatalf("expected TPS 100 from function_call_output step start, got %v", got[0].TPS)
	}
}

// Repeat scans reuse cached samples for unchanged files but must rescan a
// file that grew (session logs are append-only).
func TestScanCodexTPSCacheRescansChangedFile(t *testing.T) {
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
