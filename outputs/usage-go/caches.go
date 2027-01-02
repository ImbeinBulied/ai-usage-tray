package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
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

func copyTokenTotals(m map[string]map[string]tokenUsageTotals) map[string]map[string]tokenUsageTotals {
	if m == nil {
		return nil
	}
	out := make(map[string]map[string]tokenUsageTotals, len(m))
	for day, models := range m {
		inner := make(map[string]tokenUsageTotals, len(models))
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

func pathUnderAnyRoot(path string, cleanRoots []string) bool {
	clean := filepath.Clean(path)
	for _, root := range cleanRoots {
		if clean == root {
			return true
		}
		prefix := root
		if !strings.HasSuffix(prefix, string(filepath.Separator)) {
			prefix += string(filepath.Separator)
		}
		if strings.HasPrefix(clean, prefix) {
			return true
		}
	}
	return false
}

// --- SQLite scan result caches ---

type tpsCacheKey struct {
	path  string
	limit int
}

type tpsCacheEntry struct {
	stamp fileStamp
	tps   []tpsSample
	cache []liveCacheSample
}

var ocTPSCache = struct {
	sync.Mutex
	entries map[tpsCacheKey]tpsCacheEntry
}{entries: map[tpsCacheKey]tpsCacheEntry{}}

func scanOpenCodeTPS(dbPath string, limit int) ([]tpsSample, []liveCacheSample) {
	if dbPath == "" {
		return nil, nil
	}
	stamp := stampFor(dbPath)
	key := tpsCacheKey{path: dbPath, limit: limit}
	ocTPSCache.Lock()
	if hit, ok := ocTPSCache.entries[key]; ok && hit.stamp == stamp {
		ocTPSCache.Unlock()
		return append([]tpsSample(nil), hit.tps...), append([]liveCacheSample(nil), hit.cache...)
	}
	ocTPSCache.Unlock()

	tps, cache, ok := scanOpenCodeTPSUncached(dbPath, limit)
	if !ok {
		return nil, nil
	}
	ocTPSCache.Lock()
	if _, exists := ocTPSCache.entries[key]; !exists && len(ocTPSCache.entries) >= 64 {
		ocTPSCache.entries = map[tpsCacheKey]tpsCacheEntry{}
	}
	ocTPSCache.entries[key] = tpsCacheEntry{stamp: stamp, tps: tps, cache: cache}
	ocTPSCache.Unlock()
	return append([]tpsSample(nil), tps...), append([]liveCacheSample(nil), cache...)
}

var agTPSCache = struct {
	sync.Mutex
	entries map[tpsCacheKey]tpsCacheEntry
}{entries: map[tpsCacheKey]tpsCacheEntry{}}

func scanAntigravityTPS(dbPath string, limit int) ([]tpsSample, []liveCacheSample) {
	if dbPath == "" {
		return nil, nil
	}
	stamp := stampFor(dbPath)
	key := tpsCacheKey{path: dbPath, limit: limit}
	agTPSCache.Lock()
	if hit, ok := agTPSCache.entries[key]; ok && hit.stamp == stamp {
		agTPSCache.Unlock()
		return append([]tpsSample(nil), hit.tps...), append([]liveCacheSample(nil), hit.cache...)
	}
	agTPSCache.Unlock()

	tps, cache, ok := scanAntigravityTPSUncached(dbPath, limit)
	if !ok {
		return nil, nil
	}
	agTPSCache.Lock()
	if _, exists := agTPSCache.entries[key]; !exists && len(agTPSCache.entries) >= 64 {
		agTPSCache.entries = map[tpsCacheKey]tpsCacheEntry{}
	}
	agTPSCache.entries[key] = tpsCacheEntry{stamp: stamp, tps: tps, cache: cache}
	agTPSCache.Unlock()
	return append([]tpsSample(nil), tps...), append([]liveCacheSample(nil), cache...)
}

type tokenDeltaKey struct {
	path        string
	monthStart  int64
	monthEnd    int64
	after       int64
	afterIsZero bool
	loc         string
}

type tokenDeltaCacheEntry struct {
	stamp fileStamp
	data  map[string]map[string]tokenUsageTotals
}

func tokenDeltaCacheKey(path string, monthStart, monthEnd, after time.Time, loc *time.Location) tokenDeltaKey {
	afterNano, afterZero := timeKey(after)
	locName := ""
	if loc != nil {
		locName = loc.String()
	}
	return tokenDeltaKey{
		path:       path,
		monthStart: monthStart.UnixNano(), monthEnd: monthEnd.UnixNano(),
		after: afterNano, afterIsZero: afterZero,
		loc: locName,
	}
}

var ocTokenDeltaCache = struct {
	sync.Mutex
	entries map[tokenDeltaKey]tokenDeltaCacheEntry
}{entries: map[tokenDeltaKey]tokenDeltaCacheEntry{}}

func scanOpenCodeTokenDelta(dbPath string, monthStart, monthEnd, after time.Time, loc *time.Location) (map[string]map[string]tokenUsageTotals, bool) {
	if dbPath == "" {
		return nil, false
	}
	stamp := stampFor(dbPath)
	key := tokenDeltaCacheKey(dbPath, monthStart, monthEnd, after, loc)
	ocTokenDeltaCache.Lock()
	if hit, ok := ocTokenDeltaCache.entries[key]; ok && hit.stamp == stamp {
		ocTokenDeltaCache.Unlock()
		return copyTokenTotals(hit.data), true
	}
	ocTokenDeltaCache.Unlock()

	result, ok := scanOpenCodeTokenDeltaUncached(dbPath, monthStart, monthEnd, after, loc)
	if !ok {
		return nil, false
	}
	ocTokenDeltaCache.Lock()
	if _, exists := ocTokenDeltaCache.entries[key]; !exists && len(ocTokenDeltaCache.entries) >= 64 {
		ocTokenDeltaCache.entries = map[tokenDeltaKey]tokenDeltaCacheEntry{}
	}
	ocTokenDeltaCache.entries[key] = tokenDeltaCacheEntry{stamp: stamp, data: copyTokenTotals(result)}
	ocTokenDeltaCache.Unlock()
	return copyTokenTotals(result), true
}

var agTokenDeltaCache = struct {
	sync.Mutex
	entries map[tokenDeltaKey]tokenDeltaCacheEntry
}{entries: map[tokenDeltaKey]tokenDeltaCacheEntry{}}

func scanAntigravityTokenDelta(dbPath string, monthStart, monthEnd, after time.Time, loc *time.Location) (map[string]map[string]tokenUsageTotals, bool) {
	if dbPath == "" {
		return nil, false
	}
	stamp := stampFor(dbPath)
	key := tokenDeltaCacheKey(dbPath, monthStart, monthEnd, after, loc)
	agTokenDeltaCache.Lock()
	if hit, ok := agTokenDeltaCache.entries[key]; ok && hit.stamp == stamp {
		agTokenDeltaCache.Unlock()
		return copyTokenTotals(hit.data), true
	}
	agTokenDeltaCache.Unlock()

	result, ok := scanAntigravityTokenDeltaUncached(dbPath, monthStart, monthEnd, after, loc)
	if !ok {
		return nil, false
	}
	agTokenDeltaCache.Lock()
	if _, exists := agTokenDeltaCache.entries[key]; !exists && len(agTokenDeltaCache.entries) >= 64 {
		agTokenDeltaCache.entries = map[tokenDeltaKey]tokenDeltaCacheEntry{}
	}
	agTokenDeltaCache.entries[key] = tokenDeltaCacheEntry{stamp: stamp, data: copyTokenTotals(result)}
	agTokenDeltaCache.Unlock()
	return copyTokenTotals(result), true
}

// --- T3 usage-summary cache file ---

// The T3 summary JSON (~100KB with per-day buckets) only changes when T3
// rebuilds it; cache the parsed entries by (path, stamp). Callers treat
// the returned slice as read-only.
var t3TokenCache = struct {
	sync.Mutex
	valid   bool
	path    string
	stamp   fileStamp
	entries []tokenUsageEntry
}{}

func loadTokenUsageEntries(path string) ([]tokenUsageEntry, bool) {
	if path == "" {
		return nil, false
	}
	stamp := stampFor(path)
	t3TokenCache.Lock()
	if t3TokenCache.valid && t3TokenCache.path == path && t3TokenCache.stamp == stamp {
		entries := t3TokenCache.entries
		t3TokenCache.Unlock()
		return entries, true
	}
	t3TokenCache.Unlock()

	var cache tokenUsageCache
	if readJSON(path, &cache) != nil {
		return nil, false
	}
	t3TokenCache.Lock()
	t3TokenCache.valid = true
	t3TokenCache.path = path
	t3TokenCache.stamp = stamp
	t3TokenCache.entries = cache.Entries
	t3TokenCache.Unlock()
	return cache.Entries, true
}

// --- T3 settings.json Codex home directory cache ---

var t3CodexHomesCache = struct {
	sync.Mutex
	valid   bool
	path    string
	home    string
	size    int64
	modTime time.Time
	dirs    []string
}{}

func expandHomePath(home, path string) string {
	path = strings.TrimSpace(path)
	if path == "" || home == "" {
		return path
	}
	if path == "~" {
		return home
	}
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		rest := strings.ReplaceAll(path[2:], `\`, string(filepath.Separator))
		return filepath.Join(home, rest)
	}
	return path
}

func t3CodexHomeDirs(home string) []string {
	if home == "" {
		return nil
	}
	settingsPath := filepath.Join(home, ".t3", "userdata", "settings.json")
	info, err := os.Stat(settingsPath)
	if err != nil {
		return nil
	}
	t3CodexHomesCache.Lock()
	if t3CodexHomesCache.valid &&
		t3CodexHomesCache.path == settingsPath &&
		t3CodexHomesCache.home == home &&
		t3CodexHomesCache.size == info.Size() &&
		t3CodexHomesCache.modTime.Equal(info.ModTime()) {
		dirs := append([]string(nil), t3CodexHomesCache.dirs...)
		t3CodexHomesCache.Unlock()
		return dirs
	}
	t3CodexHomesCache.Unlock()

	data, err := os.ReadFile(settingsPath)
	if err != nil {
		return nil
	}
	var settings struct {
		ProviderInstances map[string]struct {
			Driver string
			Config struct{ HomePath string }
		}
	}
	if json.Unmarshal(data, &settings) != nil {
		return nil
	}
	var dirs []string
	for _, provider := range settings.ProviderInstances {
		if provider.Driver != "codex" {
			continue
		}
		path := expandHomePath(home, provider.Config.HomePath)
		if path == "" || !filepath.IsAbs(path) {
			continue
		}
		dirs = append(dirs, filepath.Join(path, "sessions"))
	}
	sort.Strings(dirs)

	t3CodexHomesCache.Lock()
	t3CodexHomesCache.valid = true
	t3CodexHomesCache.path = settingsPath
	t3CodexHomesCache.home = home
	t3CodexHomesCache.size = info.Size()
	t3CodexHomesCache.modTime = info.ModTime()
	t3CodexHomesCache.dirs = dirs
	t3CodexHomesCache.Unlock()
	return append([]string(nil), dirs...)
}

// --- Shared Codex JSONL line reader ---

// forEachCodexLine streams lines from a Codex .jsonl file, retaining lines up
// to 4 MiB and draining larger lines (such as base64 attachments) in chunks so
// they never stop the scan before later events.
func forEachCodexLine(file *os.File, fn func(line []byte)) error {
	reader := bufio.NewReaderSize(file, 64*1024)
	for {
		line, more, err := reader.ReadLine()
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		if more {
			buf := append([]byte(nil), line...)
			for more {
				line, more, err = reader.ReadLine()
				if len(buf) <= 4<<20 {
					buf = append(buf, line...)
				}
				if err != nil {
					if err == io.EOF {
						break
					}
					return err
				}
			}
			if len(buf) > 4<<20 {
				if err == io.EOF {
					return nil
				}
				continue
			}
			line = buf
		}
		if len(line) > 0 {
			fn(line)
		}
		if err == io.EOF {
			return nil
		}
	}
}

// --- Codex session-log contribution cache ---

const maxCodexTokenCacheEntries = 4096

// codexTokenContribution is one token_count/token_usage_record event's
// normalized output of the session-file parser: when it happened, under which
// model, and the token breakdown attributed to it. Window/month filters apply
// later, over these, so one parse serves every scan parameters combination.
type codexTokenContribution struct {
	Totals tokenUsageTotals
	ID     string
	At     time.Time
	Model  string
}

type codexTokenFileEntry struct {
	size     int64
	modTime  time.Time
	lastUsed uint64
	contribs []codexTokenContribution
}

var codexTokenCache = struct {
	sync.Mutex
	seq     uint64
	entries map[string]codexTokenFileEntry
}{entries: map[string]codexTokenFileEntry{}}

func storeCodexTokenContributions(path string, info os.FileInfo, contribs []codexTokenContribution) {
	codexTokenCache.Lock()
	defer codexTokenCache.Unlock()
	codexTokenCache.seq++
	if _, exists := codexTokenCache.entries[path]; !exists && len(codexTokenCache.entries) >= maxCodexTokenCacheEntries {
		// Evict the oldest 25% of entries by last-used order instead of
		// dropping the whole cache at once.
		type item struct {
			path     string
			lastUsed uint64
		}
		items := make([]item, 0, len(codexTokenCache.entries))
		for p, e := range codexTokenCache.entries {
			items = append(items, item{p, e.lastUsed})
		}
		sort.Slice(items, func(i, j int) bool {
			return items[i].lastUsed < items[j].lastUsed
		})
		evict := len(items) / 4
		if evict < 1 {
			evict = 1
		}
		for _, it := range items[:evict] {
			delete(codexTokenCache.entries, it.path)
		}
	}
	codexTokenCache.entries[path] = codexTokenFileEntry{
		size:     info.Size(),
		modTime:  info.ModTime(),
		lastUsed: codexTokenCache.seq,
		contribs: contribs,
	}
}

func pruneCodexTokenCache(cleanRoots []string, present map[string]bool) {
	if len(cleanRoots) == 0 {
		return
	}
	codexTokenCache.Lock()
	for path := range codexTokenCache.entries {
		if present[path] {
			continue
		}
		if pathUnderAnyRoot(path, cleanRoots) {
			delete(codexTokenCache.entries, path)
		}
	}
	codexTokenCache.Unlock()
}

func codexTokenContributions(path string, info os.FileInfo) ([]codexTokenContribution, bool) {
	codexTokenCache.Lock()
	if hit, ok := codexTokenCache.entries[path]; ok && hit.size == info.Size() && hit.modTime.Equal(info.ModTime()) {
		codexTokenCache.seq++
		hit.lastUsed = codexTokenCache.seq
		codexTokenCache.entries[path] = hit
		codexTokenCache.Unlock()
		return hit.contribs, true
	}
	codexTokenCache.Unlock()

	contribs, ok := parseCodexTokenContributions(path)
	if !ok {
		return nil, false
	}

	storeCodexTokenContributions(path, info, contribs)
	return contribs, true
}

// parseCodexTokenContributions extracts every attributable token_count or
// token_usage_record event from a session file, in file order.
func parseCodexTokenContributions(path string) ([]codexTokenContribution, bool) {
	file, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer file.Close()

	var out []codexTokenContribution
	session := filepath.Base(path)
	modern := false
	model := ""
	var prevTotal *codexTokenUsage
	readErr := forEachCodexLine(file, func(line []byte) {
		if !bytes.Contains(line, []byte("turn_context")) &&
			!bytes.Contains(line, []byte("session_meta")) &&
			!bytes.Contains(line, []byte("token_usage_record")) &&
			!bytes.Contains(line, []byte("token_count")) {
			return
		}
		var record codexSessionLine
		if json.Unmarshal(line, &record) != nil {
			return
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
				return
			}
			t := totalInputCacheTotals(r.Usage.InputTokens, r.Usage.CachedInputTokens, r.Usage.CacheWriteInputTokens)
			t.OutputTokens = r.Usage.OutputTokens
			if r.Model == "" {
				r.Model = model
			}
			if t.total() > 0 && r.Model != "" {
				modern = true
				out = append(out, codexTokenContribution{
					ID:     "response:" + r.ResponseID,
					At:     ts,
					Model:  r.Model,
					Totals: t,
				})
			}
		case "turn_context":
			var ctx codexTurnContext
			if json.Unmarshal(record.Payload, &ctx) == nil && ctx.Model != "" {
				model = ctx.Model
			}
		case "event_msg":
			// New logs also emit token_count snapshots for the same responses.
			if modern {
				return
			}
			var event codexTokenCountEvent
			if json.Unmarshal(record.Payload, &event) != nil || event.Type != "token_count" || event.Info == nil {
				return
			}
			if event.Info.TotalTokenUsage != nil {
				if prevTotal != nil && *prevTotal == *event.Info.TotalTokenUsage {
					return
				}
				copied := *event.Info.TotalTokenUsage
				prevTotal = &copied
			}
			if model == "" || event.Info.LastTokenUsage == nil {
				return
			}
			ts, err := time.Parse(time.RFC3339Nano, record.Timestamp)
			if err != nil {
				return
			}
			lu := event.Info.LastTokenUsage
			t := totalInputCacheTotals(lu.InputTokens, lu.CachedInputTokens, lu.CacheWriteInputTokens)
			t.OutputTokens = lu.OutputTokens
			if event.Info.LastUsageIncludesReasoning != nil && !*event.Info.LastUsageIncludesReasoning {
				t.ReasoningTokens = lu.ReasoningOutputTokens
			}
			if count := t.total(); count > 0 {
				out = append(out, codexTokenContribution{
					ID:     fmt.Sprintf("legacy:%s:%s:%s:%d", session, record.Timestamp, model, count),
					At:     ts,
					Model:  model,
					Totals: t,
				})
			}
		}
	})
	if readErr != nil {
		return nil, false
	}
	return out, true
}

// --- agy CLI conversation DB cache ---

type cliStep struct {
	At     time.Time
	Totals tokenUsageTotals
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

func pruneCLICache(dir string, files []string) {
	if dir == "" {
		return
	}
	keep := make(map[string]bool, len(files))
	for _, p := range files {
		keep[p] = true
	}
	roots := []string{filepath.Clean(dir)}
	cliCache.Lock()
	for path := range cliCache.entries {
		if !keep[path] && pathUnderAnyRoot(path, roots) {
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

	model, ok := antigravityCLIModel(db)
	if !ok {
		return "", nil, false
	}
	var steps []cliStep
	rows, err := db.Query(`SELECT metadata FROM steps`)
	if err != nil {
		return "", nil, false
	}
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
		t := tokenUsageTotals{
			UncachedInputTokens: int64(protoUvarint(usage, 2)),
			CachedInputTokens:   int64(protoUvarint(usage, 5)),
			OutputTokens:        int64(protoUvarint(usage, 3)),
		}
		if t.total() == 0 {
			continue
		}
		ts := time.Unix(int64(sec), int64(protoUvarint(stampB, 2))).UTC()
		steps = append(steps, cliStep{At: ts, Totals: t})
	}
	rowsErr := rows.Err()
	rows.Close()
	if rowsErr != nil {
		return "", nil, false
	}

	cliCache.Lock()
	cliCache.entries[path] = cliFileEntry{stamp, model, steps}
	cliCache.Unlock()
	return model, steps, true
}
