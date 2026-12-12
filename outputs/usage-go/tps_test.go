package main

import (
	"database/sql"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScanOpenCodeTPS(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "opencode.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	_, err = db.Exec(`CREATE TABLE session_message (id TEXT, type TEXT, data TEXT)`)
	if err != nil {
		t.Fatalf("create table: %v", err)
	}
	// 1827 output+reasoning tokens over 8.948s decode => ~204.18 tok/s, TTFT = 10.945s
	_, err = db.Exec(`INSERT INTO session_message VALUES ('m1', 'assistant', ?)`,
		`{"model":{"id":"hy4-flash","providerID":"opencode-go"},"time":{"created":1797061683408,"firstToken":1797061694353,"streamed":1797061703301,"completed":1797061703350},"tokens":{"output":1052,"reasoning":775}}`)
	if err != nil {
		t.Fatalf("insert row: %v", err)
	}
	_ = db.Close()

	got := scanOpenCodeTPS(dbPath, 10)
	if len(got) != 1 {
		t.Fatalf("expected 1 sample, got %d", len(got))
	}
	if got[0].Provider != "opencode" || got[0].Model != "hy4-flash" || got[0].Kind != "decode" {
		t.Fatalf("unexpected sample metadata: %+v", got[0])
	}
	if math.Abs(got[0].TPS-204.18) > 0.5 {
		t.Errorf("expected ~204.18 TPS, got %.2f", got[0].TPS)
	}
	if math.Abs(got[0].TTFT-10.945) > 0.05 {
		t.Errorf("expected ~10.945s TTFT, got %.3f", got[0].TTFT)
	}
}

func TestScanCodexTPSFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout.jsonl")
	lines := "" +
		`{"timestamp":"2026-12-12T10:00:00.000Z","type":"turn_context","payload":{"model":"gpt-6.2-sol"}}` + "\n" +
		`{"timestamp":"2026-12-12T10:00:01.000Z","type":"event_msg","payload":{"type":"task_started"}}` + "\n" +
		`{"timestamp":"2026-12-12T10:00:03.000Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"output_tokens":100},"last_token_usage":{"output_tokens":100}}}}` + "\n"
	if err := os.WriteFile(path, []byte(lines), 0644); err != nil {
		t.Fatalf("write jsonl: %v", err)
	}

	got := scanCodexTPSFile(path)
	if len(got) != 1 {
		t.Fatalf("expected 1 sample, got %d", len(got))
	}
	if got[0].Provider != "codex" || got[0].Model != "gpt-6.2-sol" || got[0].Kind != "step" {
		t.Fatalf("unexpected codex sample: %+v", got[0])
	}
	if math.Abs(got[0].TPS-50.0) > 0.01 {
		t.Errorf("expected 50.0 TPS, got %.2f", got[0].TPS)
	}
}

func TestScanAntigravityTPS(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "statev2.sqlite")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	_, err = db.Exec(`CREATE TABLE orchestration_v2_projection_provider_turns (provider_turn_id TEXT, status TEXT, started_at TEXT, completed_at TEXT, payload_json TEXT)`)
	if err != nil {
		t.Fatalf("create table: %v", err)
	}
	_, err = db.Exec(`INSERT INTO orchestration_v2_projection_provider_turns VALUES (?, 'completed', ?, ?, ?)`,
		"provider-turn:provider:antigravity:native-turn:t1",
		"2026-12-12T08:00:00.000Z",
		"2026-12-12T08:00:10.000Z",
		`{"model":"gemini-4-neon-medium","turnTokenUsage":{"outputTokens":600,"reasoningTokens":200,"models":["gemini-4-neon-medium"]}}`,
	)
	if err != nil {
		t.Fatalf("insert turn: %v", err)
	}
	_ = db.Close()

	got := scanAntigravityTPS(dbPath, 10)
	if len(got) != 1 {
		t.Fatalf("expected 1 sample, got %d", len(got))
	}
	if got[0].Provider != "antigravity" || got[0].Model != "gemini-4-neon-medium" || got[0].Kind != "turn" {
		t.Fatalf("unexpected antigravity sample: %+v", got[0])
	}
	if math.Abs(got[0].TPS-80.0) > 0.01 {
		t.Errorf("expected 80.0 TPS, got %.2f", got[0].TPS)
	}
}

func TestAggregateLiveTPS(t *testing.T) {
	now := time.Date(2026, 12, 12, 19, 40, 0, 0, time.UTC)
	summary := aggregateLiveTPS([]tpsSample{
		{Provider: "codex", Model: "gpt-6.2-sol", TPS: 30, TTFT: -1, OutTokens: 100, At: now.Add(-2 * time.Minute), Kind: "step"},
		{Provider: "codex", Model: "gpt-6.2-sol", TPS: 50, TTFT: -1, OutTokens: 100, At: now.Add(-1 * time.Minute), Kind: "step"},
		{Provider: "opencode", Model: "muse-ember", TPS: 300, TTFT: 2.0, OutTokens: 400, At: now, Kind: "decode"},
	}, now)
	if !summary.Available || len(summary.Models) != 2 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if summary.Models[0].Model != "muse-ember" {
		t.Errorf("expected most recent model first, got %q", summary.Models[0].Model)
	}
	if summary.Fastest == nil || summary.Fastest.Model != "muse-ember" {
		t.Errorf("expected fastest muse-ember, got %+v", summary.Fastest)
	}
	if math.Abs(summary.Models[1].MedianTPS-40.0) > 0.01 {
		t.Errorf("expected codex median 40.0, got %.2f", summary.Models[1].MedianTPS)
	}
}
