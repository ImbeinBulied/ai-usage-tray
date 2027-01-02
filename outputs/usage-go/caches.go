package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Result caches for the local-data scans. The dashboard re-scans every few
// seconds while open, but the underlying stores (OpenCode DB, T3 state DB,
// Codex session logs, agy CLI conversation DBs) only change when the user
// actually generates something. Every cache here is keyed by file identity
// (path + size + modtime, WAL included for SQLite), so a hit means the
// bytes are provably unchanged since the cached parse and the result can be
// reused verbatim. A miss re-parses exactly as before.

type fileStamp struct {
	size    int64
	modNano int64
	walSize int64
	walMod  int64
}

func stampFor(path string) fileStamp {
	var s fileStamp
	if info, err := os.Stat(path); err == nil {
		s.size = info.Size()
		s.modNano = info.ModTime().UnixNano()
	}
	if info, err := os.Stat(path + "-wal"); err == nil {
		s.walSize = info.Size()
		s.walMod = info.ModTime().UnixNano()
	}
	return s
}

func copyTokenTotals(m map[string]map[string]int64) map[string]map[string]int64 {
	if m == nil {
		return nil
	}
	out := make(map[string]map[string]int64, len(m))
	for day, models := range m {
		inner := make(map[string]int64, len(models))
		for model, n := range models {
			inner[model] = n
		}
		out[day] = inner
	}
	return out
}

func timeKey(t time.Time) (int64, bool) {
	if t.IsZero() {
		return 0, true
	}
	return t.UnixNano(), false
}

// --- SQLite scan result caches ---

type ocTPSKey struct {
	path  string
	stamp fileStamp
	limit int
}

var ocTPSCache = struct {
	sync.Mutex
	entries map[ocTPSKey]struct {
		tps   []tpsSample
		cache []liveCacheSample
	}
}{entries: map[ocTPSKey]struct {
	tps   []tpsSample
	cache []liveCacheSample
}{}}

func scanOpenCodeTPS(dbPath string, limit int) ([]tpsSample, []liveCacheSample) {
	key := ocTPSKey{dbPath, stampFor(dbPath), limit}
	ocTPSCache.Lock()
	if hit, ok := ocTPSCache.entries[key]; ok {
		ocTPSCache.Unlock()
		return append([]tpsSample(nil), hit.tps...), append([]liveCacheSample(nil), hit.cache...)
	}
	if len(ocTPSCache.entries) >= 64 {
		ocTPSCache.entries = map[ocTPSKey]struct {
			tps   []tpsSample
			cache []liveCacheSample
		}{}
	}
	ocTPSCache.Unlock()

	tps, cache := scanOpenCodeTPSUncached(dbPath, limit)
	ocTPSCache.Lock()
	ocTPSCache.entries[key] = struct {
		tps   []tpsSample
		cache []liveCacheSample
	}{tps, cache}
	ocTPSCache.Unlock()
	return append([]tpsSample(nil), tps...), append([]liveCacheSample(nil), cache...)
}

type agTPSKey struct {
	path  string
	stamp fileStamp
	limit int
}

var agTPSCache = struct {
	sync.Mutex
	entries map[agTPSKey]struct {
		tps   []tpsSample
		cache []liveCacheSample
	}
}{entries: map[agTPSKey]struct {
	tps   []tpsSample
	cache []liveCacheSample
}{}}

func scanAntigravityTPS(dbPath string, limit int) ([]tpsSample, []liveCacheSample) {
	key := agTPSKey{dbPath, stampFor(dbPath), limit}
	agTPSCache.Lock()
	if hit, ok := agTPSCache.entries[key]; ok {
		agTPSCache.Unlock()
		return append([]tpsSample(nil), hit.tps...), append([]liveCacheSample(nil), hit.cache...)
	}
	if len(agTPSCache.entries) >= 64 {
		agTPSCache.entries = map[agTPSKey]struct {
			tps   []tpsSample
			cache []liveCacheSample
		}{}
	}
	agTPSCache.Unlock()

	tps, cache := scanAntigravityTPSUncached(dbPath, limit)
	agTPSCache.Lock()
	agTPSCache.entries[key] = struct {
		tps   []tpsSample
		cache []liveCacheSample
	}{tps, cache}
	agTPSCache.Unlock()
	return append([]tpsSample(nil), tps...), append([]liveCacheSample(nil), cache...)
}

type tokenDeltaKey struct {
	path        string
	stamp       fileStamp
	monthStart  int64
	monthEnd    int64
	after       int64
	afterIsZero bool
	loc         string
}

func tokenDeltaCacheKey(path string, monthStart, monthEnd, after time.Time, loc *time.Location) tokenDeltaKey {
	afterNano, afterZero := timeKey(after)
	return tokenDeltaKey{
		path: path, stamp: stampFor(path),
		monthStart: monthStart.UnixNano(), monthEnd: monthEnd.UnixNano(),
		after: afterNano, afterIsZero: afterZero,
		loc: loc.String(),
	}
}

var ocTokenDeltaCache = struct {
	sync.Mutex
	entries map[tokenDeltaKey]map[string]map[string]int64
}{entries: map[tokenDeltaKey]map[string]map[string]int64{}}

func scanOpenCodeTokenDelta(dbPath string, monthStart, monthEnd, after time.Time, loc *time.Location) map[string]map[string]int64 {
	if dbPath == "" {
		return nil
	}
	key := tokenDeltaCacheKey(dbPath, monthStart, monthEnd, after, loc)
	ocTokenDeltaCache.Lock()
	if hit, ok := ocTokenDeltaCache.entries[key]; ok {
		ocTokenDeltaCache.Unlock()
		return copyTokenTotals(hit)
	}
	if len(ocTokenDeltaCache.entries) >= 64 {
		ocTokenDeltaCache.entries = map[tokenDeltaKey]map[string]map[string]int64{}
	}
	ocTokenDeltaCache.Unlock()

	result := scanOpenCodeTokenDeltaUncached(dbPath, monthStart, monthEnd, after, loc)
	ocTokenDeltaCache.Lock()
	ocTokenDeltaCache.entries[key] = copyTokenTotals(result)
	ocTokenDeltaCache.Unlock()
	return copyTokenTotals(result)
}

var agTokenDeltaCache = struct {
	sync.Mutex
	entries map[tokenDeltaKey]map[string]map[string]int64
}{entries: map[tokenDeltaKey]map[string]map[string]int64{}}

func scanAntigravityTokenDelta(dbPath string, monthStart, monthEnd, after time.Time, loc *time.Location) map[string]map[string]int64 {
	if dbPath == "" {
		return nil
	}
	key := tokenDeltaCacheKey(dbPath, monthStart, monthEnd, after, loc)
	agTokenDeltaCache.Lock()
	if hit, ok := agTokenDeltaCache.entries[key]; ok {
		agTokenDeltaCache.Unlock()
		return copyTokenTotals(hit)
	}
	if len(agTokenDeltaCache.entries) >= 64 {
		agTokenDeltaCache.entries = map[tokenDeltaKey]map[string]map[string]int64{}
	}
	agTokenDeltaCache.Unlock()

	result := scanAntigravityTokenDeltaUncached(dbPath, monthStart, monthEnd, after, loc)
	agTokenDeltaCache.Lock()
	agTokenDeltaCache.entries[key] = copyTokenTotals(result)
	agTokenDeltaCache.Unlock()
	return copyTokenTotals(result)
}

// --- T3 usage-summary cache file ---

// The T3 summary JSON (~100KB with per-day buckets) only changes when T3
// rebuilds it; cache the parsed entries by (path, stamp). Callers treat
// the returned slice as read-only.
var t3TokenCache = struct {
	sync.Mutex
	path    string
	stamp   fileStamp
	entries []tokenUsageEntry
}{}

func loadTokenUsageEntries(path string) ([]tokenUsageEntry, bool) {
	stamp := stampFor(path)
	t3TokenCache.Lock()
	if t3TokenCache.path == path && t3TokenCache.stamp == stamp {
		entries := t3TokenCache.entries
		t3TokenCache.Unlock()
		return entries, entries != nil
	}
	t3TokenCache.Unlock()

	var cache tokenUsageCache
	if readJSON(path, &cache) != nil {
		return nil, false
	}
	t3TokenCache.Lock()
	t3TokenCache.path = path
	t3TokenCache.stamp = stamp
	t3TokenCache.entries = cache.Entries
	t3TokenCache.Unlock()
	return cache.Entries, true
}

// --- Codex session-log contribution cache ---

// codexTokenContribution is one token_count event's normalized output of
// the session-file parser: when it happened, under which model, and the
// token count attributed to it. Window/month filters apply later, over
// these, so one parse serves every scan parameters combination.
type codexTokenContribution struct {
	Input tokenUsageTotals
	ID    string
	At    time.Time
	Model string
	Count int64
}

type codexTokenFileEntry struct {
	size     int64
	modTime  time.Time
	contribs []codexTokenContribution
}

var codexTokenCache = struct {
	sync.Mutex
	entries map[string]codexTokenFileEntry
}{entries: map[string]codexTokenFileEntry{}}

func codexTokenContributions(path string, info os.FileInfo) []codexTokenContribution {
	codexTokenCache.Lock()
	if hit, ok := codexTokenCache.entries[path]; ok && hit.size == info.Size() && hit.modTime.Equal(info.ModTime()) {
		codexTokenCache.Unlock()
		return hit.contribs
	}
	codexTokenCache.Unlock()

	contribs := parseCodexTokenContributions(path)

	codexTokenCache.Lock()
	if len(codexTokenCache.entries) >= 10000 {
		codexTokenCache.entries = map[string]codexTokenFileEntry{}
	}
	codexTokenCache.entries[path] = codexTokenFileEntry{info.Size(), info.ModTime(), contribs}
	codexTokenCache.Unlock()
	return contribs
}

// parseCodexTokenContributions extracts every attributable token_count
// event from a session file, in file order. This is the old
// scanCodexSessionFile loop with the after/month filters removed (they are
// applied by the caller over the returned contributions).
func parseCodexTokenContributions(path string) []codexTokenContribution {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()

	var out []codexTokenContribution
	session := filepath.Base(path)
	modern := false
	// Large attachment lines must not stop the scan before later usage events.
	reader := bufio.NewReaderSize(file, 64*1024)
	model := ""
	var prevTotal *codexTokenUsage
	for {
		line, more, err := reader.ReadLine()
		if err != nil {
			break
		}
		if more {
			// Retain up to the old parser limit, draining larger lines in chunks.
			buf := append([]byte(nil), line...)
			for more && err == nil {
				line, more, err = reader.ReadLine()
				if len(buf) <= 4<<20 {
					buf = append(buf, line...)
				}
			}
			if len(buf) > 4<<20 {
				continue
			}
			line = buf
		}
		if len(line) == 0 || (!bytes.Contains(line, []byte("turn_context")) && !bytes.Contains(line, []byte("session_meta")) && !bytes.Contains(line, []byte("token_usage_record")) && !bytes.Contains(line, []byte("token_count"))) {
			continue
		}
		var record codexSessionLine
		if json.Unmarshal(line, &record) != nil {
			continue
		}
		switch record.Type {
		case "session_meta":
			var meta struct{ ID string }
			if json.Unmarshal(record.Payload, &meta) == nil && meta.ID != "" {
				session = meta.ID
			}
		case "token_usage_record":
			var r struct {
				ResponseID string `json:"response_id"`
				Model      string
				Usage      codexTokenUsage
			}
			ts, err := time.Parse(time.RFC3339Nano, record.Timestamp)
			if err != nil || json.Unmarshal(record.Payload, &r) != nil || r.ResponseID == "" {
				continue
			}
			count := r.Usage.InputTokens + r.Usage.OutputTokens
			if r.Model == "" {
				r.Model = model
			}
			if count > 0 && r.Model != "" {
				modern = true
				out = append(out, codexTokenContribution{ID: "response:" + r.ResponseID, At: ts, Model: r.Model, Count: count, Input: totalInputCacheTotals(r.Usage.InputTokens, r.Usage.CachedInputTokens, r.Usage.CacheWriteInputTokens)})
			}
		case "turn_context":
			var ctx codexTurnContext
			if json.Unmarshal(record.Payload, &ctx) == nil && ctx.Model != "" {
				model = ctx.Model
			}
		case "event_msg":
			// New logs also emit token_count snapshots for the same responses.
			if modern {
				continue
			}
			var event codexTokenCountEvent
			if json.Unmarshal(record.Payload, &event) != nil || event.Type != "token_count" || event.Info == nil {
				continue
			}
			if event.Info.TotalTokenUsage != nil {
				if prevTotal != nil && *prevTotal == *event.Info.TotalTokenUsage {
					continue
				}
				copied := *event.Info.TotalTokenUsage
				prevTotal = &copied
			}
			if model == "" || event.Info.LastTokenUsage == nil {
				continue
			}
			ts, err := time.Parse(time.RFC3339Nano, record.Timestamp)
			if err != nil {
				continue
			}
			lu := event.Info.LastTokenUsage
			count := lu.InputTokens + lu.OutputTokens
			if event.Info.LastUsageIncludesReasoning != nil && !*event.Info.LastUsageIncludesReasoning {
				count += lu.ReasoningOutputTokens
			}
			if count > 0 {
				out = append(out, codexTokenContribution{ID: fmt.Sprintf("legacy:%s:%s:%s:%d", session, record.Timestamp, model, count), At: ts, Model: model, Count: count, Input: totalInputCacheTotals(lu.InputTokens, lu.CachedInputTokens, lu.CacheWriteInputTokens)})
			}
		}
	}
	return out
}

// --- agy CLI conversation DB cache ---

type cliStep struct {
	At    time.Time
	Count int64
}

type cliFileEntry struct {
	stamp fileStamp
	model string
	steps []cliStep
}

var cliCache = struct {
	sync.Mutex
	entries map[string]cliFileEntry
}{entries: map[string]cliFileEntry{}}

func pruneCLICache(files []string) {
	keep := make(map[string]bool, len(files))
	for _, p := range files {
		keep[p] = true
	}
	cliCache.Lock()
	for path := range cliCache.entries {
		if !keep[path] {
			delete(cliCache.entries, path)
		}
	}
	cliCache.Unlock()
}

// cliDBSteps returns the model and every usable generation step of one
// conversation database, reusing the cached parse while the file (and its
// WAL) are unchanged.
func cliDBSteps(path string) (string, []cliStep, bool) {
	stamp := stampFor(path)
	cliCache.Lock()
	if hit, ok := cliCache.entries[path]; ok && hit.stamp == stamp {
		cliCache.Unlock()
		return hit.model, hit.steps, true
	}
	cliCache.Unlock()

	db, err := openSQLiteReadOnly(path)
	if err != nil {
		return "", nil, false
	}
	defer db.Close()
	model := antigravityCLIModel(db)
	var steps []cliStep
	rows, err := db.Query(`SELECT metadata FROM steps`)
	if err == nil {
		for rows.Next() {
			var blob []byte
			if rows.Scan(&blob) != nil || len(blob) == 0 {
				continue
			}
			top := parseProtoFields(blob)
			stampB := parseProtoFields(protoBytes(top, 1))
			sec := protoUvarint(stampB, 1)
			if sec == 0 {
				continue
			}
			usage := parseProtoFields(protoBytes(top, 9))
			count := protoUvarint(usage, 2) + protoUvarint(usage, 5) + protoUvarint(usage, 3)
			if count == 0 {
				continue
			}
			ts := time.Unix(int64(sec), int64(protoUvarint(stampB, 2))).UTC()
			steps = append(steps, cliStep{At: ts, Count: int64(count)})
		}
		rows.Close()
	}
	cliCache.Lock()
	cliCache.entries[path] = cliFileEntry{stamp, model, steps}
	cliCache.Unlock()
	return model, steps, true
}
