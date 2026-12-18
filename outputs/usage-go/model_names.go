package main

import (
	"strings"
	"unicode"
)

// modelDisplayName converts provider model IDs into concise product names for
// the compact dashboard. Routing prefixes are intentionally dropped because
// the provider badge already identifies where the model was used.
func modelDisplayName(model string) string {
	model = strings.TrimSpace(model)
	if slash := strings.LastIndexByte(model, '/'); slash >= 0 {
		model = strings.TrimSpace(model[slash+1:])
	}
	if model == "" {
		return "Unknown model"
	}
	if strings.ContainsAny(model, " \t\r\n") {
		return model
	}

	raw := strings.Split(strings.ReplaceAll(model, "_", "-"), "-")
	parts := make([]string, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		part := strings.TrimSpace(raw[i])
		if part == "" {
			continue
		}
		if digitsOnly(part) {
			version := []string{part}
			for i+1 < len(raw) && digitsOnly(strings.TrimSpace(raw[i+1])) {
				i++
				version = append(version, strings.TrimSpace(raw[i]))
			}
			parts = append(parts, strings.Join(version, "."))
			continue
		}
		parts = append(parts, modelTokenName(part))
	}
	if len(parts) == 0 {
		return model
	}

	var out strings.Builder
	for i, part := range parts {
		if i > 0 {
			prev := parts[i-1]
			if (prev == "GPT" || prev == "GLM" || prev == "LongCat") && startsWithDigit(part) {
				out.WriteByte('-')
			} else {
				out.WriteByte(' ')
			}
		}
		out.WriteString(part)
	}
	return out.String()
}

func modelTokenName(token string) string {
	lower := strings.ToLower(token)
	for _, brand := range []struct {
		id    string
		label string
	}{
		{"deepseek", "DeepSeek"},
		{"minimax", "MiniMax"},
		{"longcat", "LongCat"},
		{"mimo", "MiMo"},
		{"qwen", "Qwen"},
		{"gemini", "Gemini"},
		{"claude", "Claude"},
		{"grok", "Grok"},
		{"kimi", "Kimi"},
		{"muse", "Muse"},
		{"subq", "SubQ"},
		{"glm", "GLM"},
		{"gpt", "GPT"},
		{"hy", "HY"},
		{"flint", "Flint"},
	} {
		if lower == brand.id {
			return brand.label
		}
		if strings.HasPrefix(lower, brand.id) && versionLike(token[len(brand.id):]) {
			return brand.label + token[len(brand.id):]
		}
	}

	runes := []rune(token)
	if len(runes) == 0 {
		return token
	}
	if unicode.IsUpper(runes[0]) {
		return token
	}
	runes[0] = unicode.ToUpper(runes[0])
	for i := 1; i < len(runes); i++ {
		runes[i] = unicode.ToLower(runes[i])
	}
	return string(runes)
}

func digitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func startsWithDigit(s string) bool {
	for _, r := range s {
		return unicode.IsDigit(r)
	}
	return false
}

func versionLike(s string) bool {
	s = strings.TrimPrefix(strings.ToLower(s), "v")
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) && r != '.' {
			return false
		}
	}
	return true
}
