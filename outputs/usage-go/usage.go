package main

import (
	"fmt"
	"os"
	"strings"
	"time"
)

var positionFile string

var providers = [...]struct {
	name  string
	fetch func() (quotas, error)
}{
	{"Codex", codex},
	{"OpenCode Go", openCode},
	{"Antigravity", antigravity},
}

type refreshResult struct {
	Data    quotas
	Success [len(providers)]bool
}

type refreshSelection [len(providers)]bool

var allProviders = refreshSelection{true, true, true}

func fetchUsage(selected refreshSelection) refreshResult {
	out := refreshResult{Data: quotas{}}
	for i, provider := range providers {
		if !selected[i] {
			continue
		}
		if q, err := provider.fetch(); err == nil {
			out.Success[i] = true
			for key, value := range q {
				out.Data[key] = value
			}
		}
	}
	return out
}

func applyUsage(data quotas, result refreshResult, now time.Time) {
	for i, provider := range providers {
		if result.Success[i] {
			for key := range data {
				if strings.HasPrefix(key, provider.name+"/") {
					delete(data, key)
				}
			}
		}
	}
	rememberPacePlans(result.Data, now)
	for key, value := range result.Data {
		data[key] = value
	}
}

func checkProviders() {
	var lines []string
	for _, provider := range providers {
		q, err := provider.fetch()
		line := fmt.Sprintf("%s: %d windows", provider.name, len(q))
		if err != nil {
			line += " (unavailable)"
		} else {
			for _, window := range q {
				if !window.CheckedAt.IsZero() {
					line += " (T3 snapshot)"
					break
				}
			}
		}
		lines = append(lines, line)
	}
	if len(os.Args) > 2 {
		_ = os.WriteFile(os.Args[2], []byte(strings.Join(lines, "\n")), 0600)
	} else {
		fmt.Println(strings.Join(lines, "\n"))
	}
}
