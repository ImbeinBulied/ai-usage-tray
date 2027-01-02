package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	Errors  [len(providers)]string
}

type refreshSelection [len(providers)]bool

var allProviders = refreshSelection{true, true, true}

func hasLiveQuota(q quotas) bool {
	for _, item := range q {
		if item.CheckedAt.IsZero() {
			return true
		}
	}
	return false
}

func fetchUsage(selected refreshSelection) refreshResult {
	start := time.Now()
	defer func() { perfLog("provider refresh %s", time.Since(start).Round(time.Millisecond)) }()
	out := refreshResult{Data: quotas{}}
	var results [len(providers)]quotas
	var wg sync.WaitGroup
	for i, provider := range providers {
		if !selected[i] {
			continue
		}
		wg.Add(1)
		go func(i int, fetch func() (quotas, error)) {
			defer wg.Done()
			q, err := fetch()
			if err != nil {
				out.Errors[i] = err.Error()
				return
			}
			fallbackErr := t3FallbackError(q)
			q = filterExpiredT3Quotas(q, t3Now())
			if len(q) == 0 {
				if fallbackErr != "" {
					out.Errors[i] = fallbackErr
				} else {
					out.Errors[i] = providers[i].name + " limits unavailable"
				}
				return
			}
			results[i] = q
			if fallbackErr != "" && !hasLiveQuota(q) {
				out.Errors[i] = fallbackErr
				return
			}
			out.Success[i] = true
		}(i, provider.fetch)
	}
	wg.Wait()
	for i := range providers {
		for key, value := range results[i] {
			out.Data[key] = value
		}
	}
	return out
}

func usageCacheFile() string {
	if positionFile == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(positionFile), "usage-cache.json")
}

func loadUsageCache(target quotas, now time.Time) {
	path := usageCacheFile()
	if path == "" {
		return
	}
	var cached quotas
	if readJSON(path, &cached) != nil {
		return
	}
	for key, q := range cached {
		if !q.Reset.IsZero() && !q.Reset.After(now) {
			continue
		}
		if plan, ok := plans[key]; ok && plan.Reset.Equal(q.Reset) && plan.Length > 0 {
			p := plan
			q.Length = plan.Length
			q.Plan = &p
		}
		target[key] = q
	}
}

func saveUsageCache(current quotas) {
	path := usageCacheFile()
	if path == "" || len(current) == 0 {
		return
	}
	if os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return
	}
	b, err := json.Marshal(current)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "usage-*.tmp")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(b)
	closeErr := tmp.Close()
	if writeErr == nil && closeErr == nil {
		_ = os.Rename(tmp.Name(), path)
	}
}

func quotaScope(prefix, key string) string {
	if prefix == "Antigravity/" {
		rest := strings.TrimPrefix(key, prefix)
		if strings.Count(rest, "/") >= 2 {
			acct, _, _ := strings.Cut(rest, "/")
			return prefix + acct + "/"
		}
		return prefix + "PRIMARY"
	}
	return prefix
}

func scopeSnapshotTime(updates quotas, prefix, scope string) (time.Time, bool) {
	var snap time.Time
	for key, q := range updates {
		if !strings.HasPrefix(key, prefix) || quotaScope(prefix, key) != scope {
			continue
		}
		if q.CheckedAt.IsZero() {
			return time.Time{}, false
		}
		if snap.IsZero() || q.CheckedAt.Before(snap) {
			snap = q.CheckedAt
		}
	}
	return snap, !snap.IsZero()
}

func hasFresherScopeData(data quotas, prefix, scope string, snapshotTime, now time.Time) bool {
	for key, q := range data {
		if !strings.HasPrefix(key, prefix) || quotaScope(prefix, key) != scope {
			continue
		}
		if !q.Reset.IsZero() && !q.Reset.After(now) {
			continue
		}
		if q.CheckedAt.IsZero() || q.CheckedAt.After(snapshotTime) {
			return true
		}
	}
	return false
}

func applyUsage(data quotas, result refreshResult, now time.Time) {
	filtered := make(quotas, len(result.Data))
	for key, value := range result.Data {
		if !value.CheckedAt.IsZero() && !value.Reset.IsZero() && !value.Reset.After(now) {
			continue
		}
		filtered[key] = value
	}
	anySuccess := false
	for i, provider := range providers {
		prefix := provider.name + "/"
		scopes := map[string]bool{}
		for key := range filtered {
			if strings.HasPrefix(key, prefix) {
				scopes[quotaScope(prefix, key)] = true
			}
		}
		if !result.Success[i] && len(scopes) == 0 {
			continue
		}
		acceptedScopes := map[string]bool{}
		for scope := range scopes {
			if snapshotTime, snapshotOnly := scopeSnapshotTime(filtered, prefix, scope); snapshotOnly && hasFresherScopeData(data, prefix, scope, snapshotTime, now) {
				for key := range filtered {
					if strings.HasPrefix(key, prefix) && quotaScope(prefix, key) == scope {
						delete(filtered, key)
					}
				}
				continue
			}
			acceptedScopes[scope] = true
		}
		if len(acceptedScopes) == 0 {
			continue
		}
		anySuccess = true
		for key := range data {
			if strings.HasPrefix(key, prefix) && acceptedScopes[quotaScope(prefix, key)] {
				delete(data, key)
			}
		}
	}
	rememberPacePlans(filtered, now)
	for key, value := range filtered {
		data[key] = value
	}
	if anySuccess {
		saveUsageCache(data)
	}
}

func checkProviders() {
	var results [len(providers)]quotas
	var errs [len(providers)]error
	var wg sync.WaitGroup
	for i, provider := range providers {
		wg.Add(1)
		go func(i int, fetch func() (quotas, error)) {
			defer wg.Done()
			results[i], errs[i] = fetch()
		}(i, provider.fetch)
	}
	wg.Wait()
	now := t3Now()
	var lines []string
	for i, provider := range providers {
		q, err := results[i], errs[i]
		if err == nil {
			fallbackErr := t3FallbackError(q)
			q = filterExpiredT3Quotas(q, now)
			if len(q) == 0 && fallbackErr != "" {
				err = errors.New(fallbackErr)
			}
		}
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
