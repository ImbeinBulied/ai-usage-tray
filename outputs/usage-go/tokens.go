package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type tokenUsageCache struct {
	Entries []tokenUsageEntry `json:"entries"`
}

type tokenUsageEntry struct {
	Summary tokenUsageSummary `json:"summary"`
}

type tokenUsageSummary struct {
	ReadAt   time.Time          `json:"readAt"`
	TimeZone string             `json:"timeZone"`
	SinceDay string             `json:"sinceDay"`
	Buckets  []tokenUsageBucket `json:"buckets"`
}

type tokenUsageBucket struct {
	Day      string           `json:"day"`
	Provider string           `json:"provider"`
	Model    string           `json:"model"`
	Totals   tokenUsageTotals `json:"totals"`
}

type tokenUsageTotals struct {
	UncachedInputTokens int64 `json:"uncachedInputTokens"`
	CachedInputTokens   int64 `json:"cachedInputTokens"`
	CacheCreationTokens int64 `json:"cacheCreationTokens"`
	OutputTokens        int64 `json:"outputTokens"`
	ReasoningTokens     int64 `json:"reasoningTokens"`
}

func (t tokenUsageTotals) total() int64 {
	return t.UncachedInputTokens + t.CachedInputTokens + t.CacheCreationTokens + t.OutputTokens + t.ReasoningTokens
}

func (t tokenUsageTotals) inputTotal() int64 {
	return t.UncachedInputTokens + t.CachedInputTokens + t.CacheCreationTokens
}

func (t tokenUsageTotals) inputTotals() tokenUsageTotals {
	return tokenUsageTotals{
		UncachedInputTokens: t.UncachedInputTokens,
		CachedInputTokens:   t.CachedInputTokens,
		CacheCreationTokens: t.CacheCreationTokens,
	}
}

func (t *tokenUsageTotals) add(o tokenUsageTotals) {
	t.UncachedInputTokens += o.UncachedInputTokens
	t.CachedInputTokens += o.CachedInputTokens
	t.CacheCreationTokens += o.CacheCreationTokens
	t.OutputTokens += o.OutputTokens
	t.ReasoningTokens += o.ReasoningTokens
}

type tokenModelUsage struct {
	Model  string
	Tokens int64
}

type tokenProviderUsage struct {
	Provider string
	Tokens   int64
	Models   []tokenModelUsage
}

type tokenDayUsage struct {
	Day         string
	Codex       int64
	OpenCode    int64
	Antigravity int64
	Other       int64
}

func (d tokenDayUsage) total() int64 {
	return d.Codex + d.OpenCode + d.Antigravity + d.Other
}

type monthlyTokenUsage struct {
	Available bool
	Month     time.Time
	ReadAt    time.Time
	Providers []tokenProviderUsage
	Totals    tokenUsageTotals
	Days      []tokenDayUsage
}

var monthlyTokens monthlyTokenUsage

// tokenMonthOffset is 0 for the current month and negative for earlier
// months. It is shared with the refresh goroutine, hence atomic.
var tokenMonthOffset atomic.Int32

// shiftTokenMonth moves the displayed month by delta months. Future months
// are not browsable; it reports whether the selection actually changed.
func shiftTokenMonth(delta int) bool {
	next := tokenMonthOffset.Load() + int32(delta)
	if next > 0 {
		return false
	}
	tokenMonthOffset.Store(next)
	return true
}

// monthlyTokensMu guards publication of monthlyTokens: scans run on a
// background goroutine (see localrefresh.go) while painters read it.
var monthlyTokensMu sync.RWMutex

func storeMonthlyTokens(v monthlyTokenUsage) {
	monthlyTokensMu.Lock()
	monthlyTokens = v
	monthlyTokensMu.Unlock()
}

func tokenUsageCacheFile() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".t3", "userdata", "usage-summary-cache-v1.json")
}

func codexSessionsDir() string {
	if codexHome := strings.TrimSpace(os.Getenv("CODEX_HOME")); codexHome != "" {
		return filepath.Join(codexHome, "sessions")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".codex", "sessions")
}

// pickMonthlySummary returns the newest cache entry covering the start of
// monthStart. T3 stores summaries for several ranges (e.g. last 7 days and
// last 30 days) sharing one readAt; taking the first would silently use a
// short rolling window as the "monthly" total.
func pickMonthlySummary(entries []tokenUsageEntry, monthStart time.Time) tokenUsageSummary {
	var best tokenUsageSummary
	found := false
	monthKey := monthStart.Format("2006-01-02")
	for _, entry := range entries {
		s := entry.Summary
		if s.SinceDay == "" || s.SinceDay > monthKey {
			continue
		}
		if !found || s.ReadAt.After(best.ReadAt) || (s.ReadAt.Equal(best.ReadAt) && s.SinceDay < best.SinceDay) {
			best, found = s, true
		}
	}
	if found {
		return best
	}
	for _, entry := range entries {
		if !found || entry.Summary.ReadAt.After(best.ReadAt) {
			best, found = entry.Summary, true
		}
	}
	return best
}

// localTokenDeltas holds the day → model → token breakdown deltas from the
// three local providers that overlap with T3's usage cache for one scan
// boundary. Standalone agy CLI conversation DBs are never in T3's cache and
// are scanned once across the full month.
type localTokenDeltas struct {
	codex         map[string]map[string]tokenUsageTotals
	codexOK       bool
	openCode      map[string]map[string]tokenUsageTotals
	openCodeOK    bool
	antigravity   map[string]map[string]tokenUsageTotals
	antigravityOK bool
}

// scanLocalTokenDeltas scans the independent local records for one `after`
// boundary. Callers merge the result with a day window so one scan can fill a
// month prefix missing from T3's cache and another can cover the trailing
// delta after that cache without double-counting.
func scanLocalTokenDeltas(monthStart, monthEnd time.Time, after time.Time, location *time.Location) localTokenDeltas {
	var out localTokenDeltas
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		out.codex, out.codexOK = scanCodexSessionTokens(codexSessionsDir(), monthStart, after)
	}()
	go func() {
		defer wg.Done()
		out.openCode, out.openCodeOK = scanOpenCodeTokenDelta(openCodeDBFile(), monthStart, monthEnd, after, location)
	}()
	go func() {
		defer wg.Done()
		out.antigravity, out.antigravityOK = scanAntigravityTokenDelta(t3StateDBFile(), monthStart, monthEnd, after, location)
	}()
	wg.Wait()
	return out
}

// mergeTokenDeltas folds one provider's delta into extra, optionally limited
// to days strictly before beforeDay (empty means all days). It reports
// whether anything was added.
func mergeTokenDeltas(extra map[string]map[string]map[string]tokenUsageTotals, provider string, delta map[string]map[string]tokenUsageTotals, beforeDay string) bool {
	added := false
	for day, models := range delta {
		if beforeDay != "" && day >= beforeDay {
			continue
		}
		for model, tokens := range models {
			if model == "" || tokens.total() <= 0 {
				continue
			}
			if extra[provider] == nil {
				extra[provider] = map[string]map[string]tokenUsageTotals{}
			}
			if extra[provider][day] == nil {
				extra[provider][day] = map[string]tokenUsageTotals{}
			}
			cur := extra[provider][day][model]
			cur.add(tokens)
			extra[provider][day][model] = cur
			added = true
		}
	}
	return added
}

func loadMonthlyTokens(now time.Time) {
	loadMonthlyTokensForMonth(now, int(tokenMonthOffset.Load()))
}

func loadMonthlyTokensForMonth(now time.Time, offset int) {
	var entries []tokenUsageEntry
	if path := tokenUsageCacheFile(); path != "" {
		entries, _ = loadTokenUsageEntries(path)
	}
	hasCache := len(entries) > 0
	location := now.Location()
	var newest tokenUsageSummary
	for _, entry := range entries {
		if newest.ReadAt.IsZero() || entry.Summary.ReadAt.After(newest.ReadAt) {
			newest = entry.Summary
		}
	}
	if newest.TimeZone != "" {
		if loaded, err := time.LoadLocation(newest.TimeZone); err == nil {
			location = loaded
		}
	}
	localNow := now.In(location)
	currentMonth := time.Date(localNow.Year(), localNow.Month(), 1, 0, 0, 0, 0, location)
	month := currentMonth.AddDate(0, offset, 0)
	latest := pickMonthlySummary(entries, month)

	// A cached summary may be a rolling window (e.g. the last 7 days) rather
	// than the whole month. Local records still hold the earlier turns, so
	// the month is always tallied from its first day to the end of that month
	// (up to today for the current one): scan the uncovered prefix from the
	// 1st, then the trailing delta after the cache was read.
	monthKey := month.Format("2006-01-02")
	monthEnd := month.AddDate(0, 1, 0)
	baselineStart := latest.SinceDay
	prefixMissing := !hasCache || (baselineStart != "" && baselineStart > monthKey)
	extra := map[string]map[string]map[string]tokenUsageTotals{}
	scanned := false
	hasLocalSource := false

	// T3's usage-summary-cache-v1.json never includes standalone agy CLI
	// conversation DBs, so always scan them across the full month once.
	var cliDelta map[string]map[string]tokenUsageTotals
	var cliOK bool
	var cliWG sync.WaitGroup
	cliWG.Add(1)
	go func() {
		defer cliWG.Done()
		cliDir := antigravityCLIConversationsDir()
		if cliDir != "" {
			if _, err := os.Stat(cliDir); err == nil {
				cliOK = true
			}
		}
		cliDelta = scanAntigravityCLITokenDelta(cliDir, month, monthEnd, time.Time{}, location)
	}()

	if prefixMissing {
		prefixAfter := month
		if !hasCache {
			prefixAfter = time.Time{}
		}
		d := scanLocalTokenDeltas(month, monthEnd, prefixAfter, location)
		if d.codexOK || d.openCodeOK || d.antigravityOK {
			hasLocalSource = true
		}
		limit := ""
		if hasCache {
			limit = baselineStart
		}
		if d.codexOK && mergeTokenDeltas(extra, "codex", d.codex, limit) {
			scanned = true
		}
		if d.openCodeOK && mergeTokenDeltas(extra, "opencode", d.openCode, limit) {
			scanned = true
		}
		if d.antigravityOK && mergeTokenDeltas(extra, "antigravity", d.antigravity, limit) {
			scanned = true
		}
	}

	if hasCache {
		d := scanLocalTokenDeltas(month, monthEnd, latest.ReadAt, location)
		if d.codexOK || d.openCodeOK || d.antigravityOK {
			hasLocalSource = true
		}
		if d.codexOK && mergeTokenDeltas(extra, "codex", d.codex, "") {
			scanned = true
		}
		if d.openCodeOK && mergeTokenDeltas(extra, "opencode", d.openCode, "") {
			scanned = true
		}
		if d.antigravityOK && mergeTokenDeltas(extra, "antigravity", d.antigravity, "") {
			scanned = true
		}
	}

	cliWG.Wait()
	if cliOK {
		hasLocalSource = true
	}
	if mergeTokenDeltas(extra, "antigravity", cliDelta, "") {
		scanned = true
	}

	if !hasCache && !scanned {
		empty := aggregateMonthlyTokens(tokenUsageSummary{}, nil, month)
		if offset == 0 && !hasLocalSource {
			empty.Available = false
		}
		storeMonthlyTokens(empty)
		return
	}
	if scanned {
		latest.ReadAt = now
	}
	storeMonthlyTokens(aggregateMonthlyTokens(latest, extra, month))
}

type codexSessionLine struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type codexTurnContext struct {
	Model string `json:"model"`
}

type codexTokenCountEvent struct {
	Type string `json:"type"`
	Info *struct {
		TotalTokenUsage            *codexTokenUsage `json:"total_token_usage"`
		LastTokenUsage             *codexTokenUsage `json:"last_token_usage"`
		LastUsageIncludesReasoning *bool            `json:"last_usage_includes_reasoning"`
	} `json:"info"`
}

type codexTokenUsage struct {
	InputTokens           int64 `json:"input_tokens"`
	CachedInputTokens     int64 `json:"cached_input_tokens"`
	CacheWriteInputTokens int64 `json:"cache_write_input_tokens"`
	OutputTokens          int64 `json:"output_tokens"`
	ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
	TotalTokens           int64 `json:"total_tokens"`
}

// Read the same provider configuration as T3 without changing the tray's
// own Codex login. A session may have been copied, continued or archived.
func codexLogDirs(primary string) []string {
	var dirs []string
	add := func(dir string) {
		if dir != "" {
			dirs = append(dirs, dir, filepath.Join(filepath.Dir(dir), "archived_sessions"))
		}
	}
	add(primary)
	home, err := os.UserHomeDir()
	if err != nil {
		return dirs
	}
	for _, dir := range t3CodexHomeDirs(home) {
		add(dir)
	}
	return dirs
}

func scanCodexSessionTokens(dir string, month time.Time, after time.Time) (map[string]map[string]tokenUsageTotals, bool) {
	type candidate struct {
		path string
		info os.FileInfo
	}
	var files []candidate
	roots := map[string]bool{}
	var cleanRoots []string
	present := map[string]bool{}
	for _, walkRoot := range codexLogDirs(dir) {
		if roots[walkRoot] {
			continue
		}
		if _, err := os.Stat(walkRoot); err != nil {
			continue
		}
		roots[walkRoot] = true
		walkHadErr := false
		walkErr := filepath.WalkDir(walkRoot, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				walkHadErr = true
				return nil
			}
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
				return nil
			}
			present[path] = true
			info, statErr := entry.Info()
			if statErr != nil {
				return nil
			}
			if !after.IsZero() && !info.ModTime().After(after) {
				return nil
			}
			files = append(files, candidate{path, info})
			return nil
		})
		if walkErr == nil && !walkHadErr {
			cleanRoots = append(cleanRoots, filepath.Clean(walkRoot))
		}
	}
	if len(roots) == 0 {
		return nil, false
	}
	pruneCodexTokenCache(cleanRoots, present)

	seen := map[string]bool{}
	loc := month.Location()
	monthKey := month.Format("2006-01")
	totals := map[string]map[string]tokenUsageTotals{}
	var totalsMu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, f := range files {
		wg.Add(1)
		sem <- struct{}{}
		go func(f candidate) {
			defer wg.Done()
			defer func() { <-sem }()
			events, ok := codexTokenContributions(f.path, f.info)
			if !ok {
				return
			}
			totalsMu.Lock()
			for _, c := range events {
				ts := c.At.In(loc)
				if !c.At.After(after) || ts.Format("2006-01") != monthKey || seen[c.ID] {
					continue
				}
				seen[c.ID] = true
				day := ts.Format("2006-01-02")
				if totals[day] == nil {
					totals[day] = map[string]tokenUsageTotals{}
				}
				cur := totals[day][c.Model]
				cur.add(c.Totals)
				totals[day][c.Model] = cur
			}
			totalsMu.Unlock()
		}(f)
	}
	wg.Wait()
	return totals, true
}

// scanOpenCodeTokenDelta sums OpenCode assistant-message tokens from the
// local OpenCode DB for messages in [monthStart, monthEnd) created after
// `after`, by day then model. Returns ok=false when the DB cannot be read.
func scanOpenCodeTokenDeltaUncached(dbPath string, monthStart, monthEnd, after time.Time, loc *time.Location) (map[string]map[string]tokenUsageTotals, bool) {
	if dbPath == "" {
		return nil, false
	}
	db, err := openSQLiteReadOnly(dbPath)
	if err != nil {
		return nil, false
	}
	defer db.Close()
	afterMs := monthStart.UnixMilli() - 1
	if !after.IsZero() {
		afterMs = after.UnixMilli()
	}
	// time_created mirrors data.time.created (verified across the table);
	// filtering on the column avoids parsing every row's JSON on each scan.
	// Older schemas without the column simply yield no delta.
	rows, err := db.Query(`SELECT data FROM session_message WHERE type IN ('assistant', 'compaction') AND time_created >= ? AND time_created < ? AND time_created > ?`,
		monthStart.UnixMilli(), monthEnd.UnixMilli(), afterMs)
	if err != nil {
		return nil, false
	}
	defer rows.Close()
	totals := map[string]map[string]tokenUsageTotals{}
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) != nil {
			continue
		}
		var msg openCodeMessageData
		if json.Unmarshal([]byte(raw), &msg) != nil || msg.Model == nil || msg.Time == nil || msg.Tokens == nil {
			continue
		}
		model := strings.TrimSpace(msg.Model.ID)
		if model == "" || msg.Time.Created <= 0 {
			continue
		}
		var cacheRead, cacheWrite int64
		if msg.Tokens.Cache != nil {
			cacheRead, cacheWrite = msg.Tokens.Cache.Read, msg.Tokens.Cache.Write
		}
		// Mirror T3's summary counting, which adds reasoning on top of
		// output (verified against its cache buckets per model).
		t := tokenUsageTotals{
			UncachedInputTokens: msg.Tokens.Input,
			CachedInputTokens:   cacheRead,
			CacheCreationTokens: cacheWrite,
			OutputTokens:        msg.Tokens.Output + msg.Tokens.Reasoning,
			ReasoningTokens:     msg.Tokens.Reasoning,
		}
		if t.total() <= 0 {
			continue
		}
		dayKey := time.UnixMilli(msg.Time.Created).In(loc).Format("2006-01-02")
		if totals[dayKey] == nil {
			totals[dayKey] = map[string]tokenUsageTotals{}
		}
		cur := totals[dayKey][model]
		cur.add(t)
		totals[dayKey][model] = cur
	}
	if rows.Err() != nil {
		return nil, false
	}
	return totals, true
}

// scanAntigravityTokenDelta sums Antigravity turn tokens from T3's local
// state DB for turns in [monthStart, monthEnd) completed after `after`, by
// day then model. Returns ok=false when the DB cannot be read.
func scanAntigravityTokenDeltaUncached(dbPath string, monthStart, monthEnd, after time.Time, loc *time.Location) (map[string]map[string]tokenUsageTotals, bool) {
	if dbPath == "" {
		return nil, false
	}
	db, err := openSQLiteReadOnly(dbPath)
	if err != nil {
		return nil, false
	}
	defer db.Close()
	// shortcut: newest 5000 turns; raise if a stale T3 cache can ever hold
	// more than that many unflushed Antigravity turns.
	rows, err := db.Query(`SELECT started_at, completed_at, payload_json FROM orchestration_v2_projection_provider_turns WHERE provider_turn_id LIKE '%:antigravity:%' ORDER BY rowid DESC LIMIT 5000`)
	if err != nil {
		return nil, false
	}
	defer rows.Close()
	// Rows arrive newest-first; once timestamps fall a day behind the
	// window, nothing newer remains (margin covers out-of-order finishes).
	cutoff := after
	if cutoff.Before(monthStart) {
		cutoff = monthStart
	}
	cutoff = cutoff.Add(-24 * time.Hour)
	totals := map[string]map[string]tokenUsageTotals{}
	for rows.Next() {
		var startedStr, completedStr, raw sql.NullString
		if rows.Scan(&startedStr, &completedStr, &raw) != nil || !raw.Valid {
			continue
		}
		tsStr := completedStr.String
		if !completedStr.Valid || tsStr == "" {
			tsStr = startedStr.String
		}
		ts, err := time.Parse(time.RFC3339Nano, tsStr)
		if err != nil {
			continue
		}
		if ts.Before(cutoff) {
			break
		}
		if ts.Before(monthStart) || !ts.Before(monthEnd) || !ts.After(after) {
			continue
		}
		var payload t3TurnPayload
		if json.Unmarshal([]byte(raw.String), &payload) != nil || payload.TurnTokenUsage == nil {
			continue
		}
		usage := payload.TurnTokenUsage
		t := totalInputCacheTotals(usage.InputTokens, usage.CachedInputTokens, usage.CacheCreation)
		t.OutputTokens = usage.OutputTokens
		t.ReasoningTokens = usage.ReasoningTokens
		if t.total() <= 0 {
			continue
		}
		model := strings.TrimSpace(payload.Model)
		if model == "" && len(usage.Models) > 0 {
			model = strings.TrimSpace(usage.Models[0])
		}
		if model == "" {
			model = "unknown"
		}
		dayKey := ts.In(loc).Format("2006-01-02")
		if totals[dayKey] == nil {
			totals[dayKey] = map[string]tokenUsageTotals{}
		}
		cur := totals[dayKey][model]
		cur.add(t)
		totals[dayKey][model] = cur
	}
	if rows.Err() != nil {
		return nil, false
	}
	return totals, true
}

func antigravityCLIConversationsDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity-cli", "conversations")
}

// scanAntigravityCLITokenDelta sums tokens from standalone agy CLI
// conversation databases for generation steps in [monthStart, monthEnd)
// after `after`, by day then model. These records never appear in T3's
// state DB, so they cannot double-count the state-DB delta. Step metadata
// field 9 layout verified against `agy --print --output-format json` usage
// output: 2 = uncached input, 5 = cached input, 3 = output including
// thinking (9 = thinking, a subset of 3, excluded from totals).
func scanAntigravityCLITokenDelta(dir string, monthStart, monthEnd, after time.Time, loc *time.Location) map[string]map[string]tokenUsageTotals {
	if dir == "" {
		return nil
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.db"))
	// Gate on file (or WAL) mtime even with no cache baseline: a database
	// untouched since the cutoff cannot hold in-window steps.
	cutoff := after
	if cutoff.Before(monthStart) {
		cutoff = monthStart
	}
	totals := map[string]map[string]tokenUsageTotals{}
	// Parse (or reuse cached parses of) the databases with bounded SQLite
	// concurrency; the window filters below then run over the cached step
	// lists, which makes repeat scans against unchanged DBs nearly free.
	type parsed struct {
		model string
		steps []cliStep
		ok    bool
	}
	results := make([]parsed, len(files))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, path := range files {
		if !fileChangedAfter(path, cutoff) {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, path string) {
			defer wg.Done()
			defer func() { <-sem }()
			model, steps, ok := cliDBSteps(path)
			results[i] = parsed{model, steps, ok}
		}(i, path)
	}
	wg.Wait()
	pruneCLICache(dir, files)
	for _, r := range results {
		if !r.ok {
			continue
		}
		for _, step := range r.steps {
			ts := step.At
			if ts.Before(monthStart) || !ts.Before(monthEnd) || !ts.After(after) {
				continue
			}
			dayKey := ts.In(loc).Format("2006-01-02")
			if totals[dayKey] == nil {
				totals[dayKey] = map[string]tokenUsageTotals{}
			}
			cur := totals[dayKey][r.model]
			cur.add(step.Totals)
			totals[dayKey][r.model] = cur
		}
	}
	return totals
}

// antigravityCLIModel returns the response model recorded in a CLI
// conversation database's generation metadata (field 1.19), falling back to
// the requested model (field 3.28).
func fileChangedAfter(path string, after time.Time) bool {
	for _, p := range []string{path, path + "-wal"} {
		if info, err := os.Stat(p); err == nil && info.ModTime().After(after) {
			return true
		}
	}
	return false
}

func antigravityCLIModel(db *sql.DB) (string, bool) {
	rows, err := db.Query(`SELECT data FROM gen_metadata`)
	if err != nil {
		return "", false
	}
	defer rows.Close()
	requested := ""
	for rows.Next() {
		var blob []byte
		if rows.Scan(&blob) != nil || len(blob) == 0 {
			continue
		}
		top := parseProtoFields(blob)
		if model := string(protoBytes(parseProtoFields(protoBytes(top, 1)), 19)); model != "" {
			return model, true
		}
		if requested == "" {
			requested = string(protoBytes(parseProtoFields(protoBytes(top, 3)), 28))
		}
	}
	if rows.Err() != nil {
		return "", false
	}
	if requested != "" {
		return requested, true
	}
	return "unknown", true
}

type protoField struct {
	num     int
	uvarint uint64
	bytes   []byte
}

func parseProtoFields(b []byte) []protoField {
	var fields []protoField
	for len(b) > 0 {
		key, n := consumeUvarint(b)
		if n <= 0 {
			return fields
		}
		b = b[n:]
		num := int(key >> 3)
		if num <= 0 {
			return fields
		}
		switch key & 7 {
		case 0:
			v, n := consumeUvarint(b)
			if n <= 0 {
				return fields
			}
			b = b[n:]
			fields = append(fields, protoField{num: num, uvarint: v})
		case 1:
			if len(b) < 8 {
				return fields
			}
			b = b[8:]
		case 2:
			ln, n := consumeUvarint(b)
			if n <= 0 || uint64(len(b)-n) < ln {
				return fields
			}
			b = b[n:]
			fields = append(fields, protoField{num: num, bytes: b[:ln]})
			b = b[ln:]
		case 5:
			if len(b) < 4 {
				return fields
			}
			b = b[4:]
		default:
			return fields
		}
	}
	return fields
}

func consumeUvarint(b []byte) (uint64, int) {
	var v uint64
	var shift uint
	for i, c := range b {
		v |= uint64(c&0x7f) << shift
		if c&0x80 == 0 {
			return v, i + 1
		}
		shift += 7
		if shift >= 64 {
			return 0, -1
		}
	}
	return 0, -1
}

func protoUvarint(fields []protoField, num int) uint64 {
	for _, f := range fields {
		if f.num == num {
			return f.uvarint
		}
	}
	return 0
}

func protoBytes(fields []protoField, num int) []byte {
	for _, f := range fields {
		if f.num == num {
			return f.bytes
		}
	}
	return nil
}

func aggregateMonthlyTokens(summary tokenUsageSummary, extra map[string]map[string]map[string]tokenUsageTotals, now time.Time) monthlyTokenUsage {
	location := now.Location()
	if summary.TimeZone != "" {
		if loaded, err := time.LoadLocation(summary.TimeZone); err == nil {
			location = loaded
		}
	}
	localNow := now.In(location)
	monthKey := localNow.Format("2006-01")
	month := time.Date(localNow.Year(), localNow.Month(), 1, 0, 0, 0, 0, location)
	summaryByProvider := map[string]map[string]int64{}
	byDay := map[string]*tokenDayUsage{}
	addToDay := func(dayKey, provider string, n int64) {
		day := byDay[dayKey]
		if day == nil {
			day = &tokenDayUsage{Day: dayKey}
			byDay[dayKey] = day
		}
		switch strings.ToLower(provider) {
		case "codex":
			day.Codex += n
		case "opencode":
			day.OpenCode += n
		case "antigravity":
			day.Antigravity += n
		default:
			day.Other += n
		}
	}
	var totals tokenUsageTotals
	for _, bucket := range summary.Buckets {
		if !strings.HasPrefix(bucket.Day, monthKey) || bucket.Provider == "" || bucket.Model == "" {
			continue
		}
		if summaryByProvider[bucket.Provider] == nil {
			summaryByProvider[bucket.Provider] = map[string]int64{}
		}
		n := bucket.Totals.total()
		summaryByProvider[bucket.Provider][bucket.Model] += n
		totals.add(bucket.Totals)
		addToDay(bucket.Day, bucket.Provider, n)
	}
	for provider, byDayDelta := range extra {
		for dayKey, models := range byDayDelta {
			if !strings.HasPrefix(dayKey, monthKey) {
				continue
			}
			for model, delta := range models {
				n := delta.total()
				if model == "" || n <= 0 {
					continue
				}
				if summaryByProvider[provider] == nil {
					summaryByProvider[provider] = map[string]int64{}
				}
				summaryByProvider[provider][model] += n
				totals.add(delta)
				addToDay(dayKey, provider, n)
			}
		}
	}

	days := make([]tokenDayUsage, 0, len(byDay))
	for _, day := range byDay {
		if day.total() > 0 {
			days = append(days, *day)
		}
	}
	sort.Slice(days, func(a, b int) bool {
		return days[a].Day < days[b].Day
	})

	providers := []tokenProviderUsage{
		{Provider: "codex"},
		{Provider: "opencode"},
		{Provider: "antigravity"},
	}
	seen := map[string]bool{"codex": true, "opencode": true, "antigravity": true}
	for provider := range summaryByProvider {
		if !seen[provider] {
			providers = append(providers, tokenProviderUsage{Provider: provider})
			seen[provider] = true
		}
	}
	for i := range providers {
		models := summaryByProvider[providers[i].Provider]
		for model, tokens := range models {
			if tokens > 0 {
				providers[i].Models = append(providers[i].Models, tokenModelUsage{Model: model, Tokens: tokens})
				providers[i].Tokens += tokens
			}
		}
		sort.Slice(providers[i].Models, func(a, b int) bool {
			if providers[i].Models[a].Tokens == providers[i].Models[b].Tokens {
				return providers[i].Models[a].Model < providers[i].Models[b].Model
			}
			return providers[i].Models[a].Tokens > providers[i].Models[b].Tokens
		})
	}
	sort.SliceStable(providers[3:], func(a, b int) bool {
		return providers[3+a].Provider < providers[3+b].Provider
	})

	return monthlyTokenUsage{
		Available: true,
		Month:     month,
		ReadAt:    summary.ReadAt,
		Providers: providers,
		Totals:    totals,
		Days:      days,
	}
}

func tokenProviderName(provider string) string {
	switch strings.ToLower(provider) {
	case "codex":
		return "Codex"
	case "opencode":
		return "OpenCode"
	case "antigravity":
		return "Antigravity"
	default:
		if provider == "" {
			return "Unknown"
		}
		return strings.ToUpper(provider[:1]) + provider[1:]
	}
}

func compactTokenCount(tokens int64) string {
	switch {
	case tokens >= 1_000_000_000:
		return fmt.Sprintf("%.2fB", float64(tokens)/1_000_000_000)
	case tokens >= 1_000_000:
		return fmt.Sprintf("%.2fM", float64(tokens)/1_000_000)
	case tokens >= 1_000:
		return fmt.Sprintf("%.1fK", float64(tokens)/1_000)
	default:
		return fmt.Sprintf("%d", tokens)
	}
}
