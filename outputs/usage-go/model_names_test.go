package main

import "testing"

func TestModelDisplayName(t *testing.T) {
	for _, tc := range []struct {
		model string
		want  string
	}{
		{"opencode-go/deepseek-v4.1-flash", "DeepSeek V4.1 Flash"},
		{"opencode-go-responses/subq-savant-1.4-free", "SubQ Savant 1.4 Free"},
		{"opencode-go/hy4-flash", "HY4 Flash"},
		{"gpt-6.2-sol", "GPT-6.2 Sol"},
		{"gpt-6.3-astra", "GPT-6.3 Astra"},
		{"glm-5.3-flash", "GLM-5.3 Flash"},
		{"longcat-2.5", "LongCat-2.5"},
		{"gemini-4-neon-medium", "Gemini 4 Neon Medium"},
		{"claude-opus-5-5-high", "Claude Opus 5.5 High"},
		{"minimax-m3.1-flash", "MiniMax M3.1 Flash"},
		{"mimo-v2.6-flash", "MiMo V2.6 Flash"},
		{"qwen3.8-flash", "Qwen3.8 Flash"},
		{"kimi-k3.1-pro", "Kimi K3.1 Pro"},
		{"gemini-pro-orchestrator-neon", "Gemini Pro Orchestrator Neon"},
		{"muse-spark-1.3-contributor", "Muse Spark 1.3 Contributor"},
		{"opencode/big-pickle", "Big Pickle"},
		{"DeepSeek V4.1 Flash", "DeepSeek V4.1 Flash"},
		{"", "Unknown model"},
	} {
		if got := modelDisplayName(tc.model); got != tc.want {
			t.Errorf("modelDisplayName(%q) = %q, want %q", tc.model, got, tc.want)
		}
	}
}
