package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const (
	tpsRollingWindow        = 20
	tpsMinOutput            = 20
	liveTPSRefreshInterval  = time.Second
	hoverTPSRefreshInterval = 4 * time.Second
	// liveCacheWindow bounds the live cache-hit figure: only turns/steps from
	// the trailing window count, so it tracks current sessions instead of
	// being pinned by month-to-date totals.
	liveCacheWindow = 24 * time.Hour
	// openCodeLiveScanLimit covers a full day of OpenCode assistant steps
	// (the cache window needs far more rows than the TPS rolling window).
	openCodeLiveScanLimit = 3000
)

type tpsSample struct {
	Provider  string
	Model     string
	TPS       float64
	TTFT      float64 // negative when unavailable
	OutTokens int64
	At        time.Time
	Kind      string // "decode", "step", "turn"
}

type modelSpeed struct {
	Provider   string
	Model      string
	LastTPS    float64
	MedianTPS  float64
	MedianTTFT float64 // negative when unavailable
	Samples    int
	LastAt     time.Time
	Kind       string
}

type providerSpeed struct {
	Provider  string
	MedianTPS float64
	Models    int
}

type liveSpeedSummary struct {
	Available bool
	UpdatedAt time.Time
	Models    []modelSpeed
	Providers []providerSpeed
	Fastest   *modelSpeed
}

var liveTPS liveSpeedSummary

// liveCacheSample is one turn/step's input-token breakdown, normalized to
// the disjoint fields of tokenUsageTotals (uncached + cached + creation).
type liveCacheSample struct {
	responseKey string
	Provider    string
	Model       string
	Totals      tokenUsageTotals
	At          time.Time
}

type liveCacheSummary struct {
	Available bool
	UpdatedAt time.Time
	Totals    tokenUsageTotals
	Samples   int
}

var liveCache liveCacheSummary

// liveMu guards publication of liveTPS/liveCache (background scans publish
// while painters read; see localrefresh.go).
var liveMu sync.RWMutex

// lockTokenSnapshots holds read locks on both published summaries for one
// paint. Paint entry points (paintDashboard, paintHover) are its only
// callers; loaders take the matching write lock only to publish.
func lockTokenSnapshots() func() {
	monthlyTokensMu.RLock()
	liveMu.RLock()
	return func() {
		liveMu.RUnlock()
		monthlyTokensMu.RUnlock()
	}
}

func liveTPSUpdatedAt() time.Time {
	liveMu.RLock()
	defer liveMu.RUnlock()
	return liveTPS.UpdatedAt
}

func liveSpeedPollInterval(dashboardVisible, healthVisible, hoverVisible bool) time.Duration {
	if dashboardVisible {
		if healthVisible {
			return 0
		}
		return liveTPSRefreshInterval
	}
	if hoverVisible {
		return hoverTPSRefreshInterval
	}
	return 0
}

// totalInputCacheTotals normalizes sources whose input count already
// includes the cached subset (Codex, T3 turns): uncached is the remainder.
func totalInputCacheTotals(input, cached, creation int64) tokenUsageTotals {
	uncached := input - cached - creation
	if uncached < 0 {
		uncached = 0
	}
	return tokenUsageTotals{
		UncachedInputTokens: uncached,
		CachedInputTokens:   cached,
		CacheCreationTokens: creation,
	}
}

func openCodeDBFile() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	candidates := []string{
		filepath.Join(home, ".local", "share", "opencode", "opencode.db"),
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
		candidates = append([]string{filepath.Join(xdg, "opencode", "opencode.db")}, candidates...)
	}
	if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
		candidates = append(candidates, filepath.Join(localAppData, "opencode", "opencode.db"))
	}
	for _, path := range candidates {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

func t3StateDBFile() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	path := filepath.Join(home, ".t3", "userdata", "statev2.sqlite")
	if _, err := os.Stat(path); err == nil {
		return path
	}
	return ""
}

func openSQLiteReadOnly(path string) (*sql.DB, error) {
	slashed := filepath.ToSlash(path)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed
	}
	u := url.URL{
		Scheme:   "file",
		Path:     slashed,
		RawQuery: "mode=ro&_pragma=busy_timeout(500)",
	}
	return sql.Open("sqlite", u.String())
}

func loadLiveTPS(now time.Time) {
	// The three sources are independent; scan them concurrently and
	// concatenate in the original order afterwards.
	type scanned struct {
		tps   []tpsSample
		cache []liveCacheSample
	}
	var ocRes, codexRes, agRes scanned
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		if dbPath := openCodeDBFile(); dbPath != "" {
			ocRes.tps, ocRes.cache = scanOpenCodeTPS(dbPath, openCodeLiveScanLimit)
		}
	}()
	go func() {
		defer wg.Done()
		if dir := codexSessionsDir(); dir != "" {
			codexRes.tps, codexRes.cache = scanCodexTPS(dir, 40)
		}
	}()
	go func() {
		defer wg.Done()
		if t3Path := t3StateDBFile(); t3Path != "" {
			agRes.tps, agRes.cache = scanAntigravityTPS(t3Path, 200)
		}
	}()
	wg.Wait()

	var all []tpsSample
	var cacheSamples []liveCacheSample
	for _, r := range []scanned{ocRes, codexRes, agRes} {
		all = append(all, r.tps...)
		cacheSamples = append(cacheSamples, r.cache...)
	}
	liveMu.Lock()
	defer liveMu.Unlock()
	liveCache = aggregateLiveCache(cacheSamples, now)
	if len(all) == 0 {
		return
	}
	liveTPS = aggregateLiveTPS(all, now)
}

func aggregateLiveCache(samples []liveCacheSample, now time.Time) liveCacheSummary {
	cutoff := now.Add(-liveCacheWindow)
	var totals tokenUsageTotals
	count := 0
	for _, s := range samples {
		if s.At.IsZero() || s.At.Before(cutoff) || s.At.After(now) || s.Totals.inputTotal() <= 0 {
			continue
		}
		totals.UncachedInputTokens += s.Totals.UncachedInputTokens
		totals.CachedInputTokens += s.Totals.CachedInputTokens
		totals.CacheCreationTokens += s.Totals.CacheCreationTokens
		count++
	}
	return liveCacheSummary{
		Available: totals.inputTotal() > 0,
		UpdatedAt: now,
		Totals:    totals,
		Samples:   count,
	}
}

type openCodeMessageData struct {
	Model *struct {
		ID         string `json:"id"`
		ProviderID string `json:"providerID"`
	} `json:"model"`
	Time *struct {
		Created    int64 `json:"created"`
		FirstToken int64 `json:"firstToken"`
		Streamed   int64 `json:"streamed"`
		Completed  int64 `json:"completed"`
	} `json:"time"`
	Tokens *struct {
		Output    int64 `json:"output"`
		Reasoning int64 `json:"reasoning"`
		// OpenCode's input count excludes cache reads/writes; the three
		// fields are disjoint (unlike Codex/T3 totals).
		Input int64 `json:"input"`
		Cache *struct {
			Read  int64 `json:"read"`
			Write int64 `json:"write"`
		} `json:"cache"`
	} `json:"tokens"`
}

func scanOpenCodeTPSUncached(dbPath string, limit int) ([]tpsSample, []liveCacheSample, bool) {
	db, err := openSQLiteReadOnly(dbPath)
	if err != nil {
		return nil, nil, false
	}
	defer db.Close()

	rows, err := db.Query(`SELECT data FROM session_message WHERE type='assistant' ORDER BY rowid DESC LIMIT ?`, limit)
	if err != nil {
		return nil, nil, false
	}
	defer rows.Close()

	var out []tpsSample
	var cacheOut []liveCacheSample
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
		var cacheRead, cacheWrite int64
		if msg.Tokens.Cache != nil {
			cacheRead, cacheWrite = msg.Tokens.Cache.Read, msg.Tokens.Cache.Write
		}
		if model != "" && msg.Time.Created > 0 && msg.Tokens.Input+cacheRead+cacheWrite > 0 {
			cacheOut = append(cacheOut, liveCacheSample{
				Provider: "opencode",
				Model:    model,
				Totals: tokenUsageTotals{
					UncachedInputTokens: msg.Tokens.Input,
					CachedInputTokens:   cacheRead,
					CacheCreationTokens: cacheWrite,
				},
				At: time.UnixMilli(msg.Time.Created),
			})
		}
		tokens := msg.Tokens.Output + msg.Tokens.Reasoning
		ft, st, cr := msg.Time.FirstToken, msg.Time.Streamed, msg.Time.Created
		if model == "" || tokens < tpsMinOutput || ft <= 0 || st <= ft {
			continue
		}
		dur := float64(st-ft) / 1000.0
		if dur < 0.15 || dur > 600 {
			continue
		}
		ttft := -1.0
		if cr > 0 && ft >= cr {
			ttft = float64(ft-cr) / 1000.0
		}
		out = append(out, tpsSample{
			Provider:  "opencode",
			Model:     model,
			TPS:       float64(tokens) / dur,
			TTFT:      ttft,
			OutTokens: tokens,
			At:        time.UnixMilli(st),
			Kind:      "decode",
		})
	}
	if rows.Err() != nil {
		return nil, nil, false
	}
	return out, cacheOut, true
}

func scanCodexTPS(dir string, maxFiles int) ([]tpsSample, []liveCacheSample) {
	if dir == "" {
		return nil, nil
	}
	type fileEntry struct {
		path    string
		modTime time.Time
		size    int64
	}
	var files []fileEntry
	roots := map[string]bool{}
	for _, root := range codexLogDirs(dir) {
		if roots[root] {
			continue
		}
		roots[root] = true
		_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
				return nil
			}
			if info, statErr := entry.Info(); statErr == nil {
				files = append(files, fileEntry{path: path, modTime: info.ModTime(), size: info.Size()})
			}
			return nil
		})
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].modTime.After(files[j].modTime)
	})
	// The speed sample limit must not truncate the 24-hour cache window.
	cutoff := time.Now().Add(-liveCacheWindow)
	for len(files) > maxFiles && files[len(files)-1].modTime.Before(cutoff) {
		files = files[:len(files)-1]
	}
	seen := map[string]bool{}
	speeds := map[tpsSample]bool{}
	// Session files are append-only and repeat scans (every refresh and
	// every second while the dashboard is open) otherwise reparse all of them.
	// Reuse samples for files whose size and modtime are unchanged.
	var out []tpsSample
	var cacheOut []liveCacheSample
	keep := make(map[string]bool, len(files))
	for i, f := range files {
		keep[f.path] = true
		codexTPSCache.Lock()
		entry, hit := codexTPSCache.entries[f.path]
		codexTPSCache.Unlock()
		if !hit || entry.size != f.size || !entry.modTime.Equal(f.modTime) {
			tps, cache, ok := scanCodexTPSFileChecked(f.path)
			if !ok {
				continue
			}
			entry = codexTPSCacheEntry{size: f.size, modTime: f.modTime, tps: tps, cache: cache}
			codexTPSCache.Lock()
			codexTPSCache.entries[f.path] = entry
			codexTPSCache.Unlock()
		}
		if i < maxFiles {
			for _, sample := range entry.tps {
				if !speeds[sample] {
					speeds[sample] = true
					out = append(out, sample)
				}
			}
		}
		for _, sample := range entry.cache {
			if !seen[sample.responseKey] {
				seen[sample.responseKey] = true
				cacheOut = append(cacheOut, sample)
			}
		}
	}
	codexTPSCache.Lock()
	for path := range codexTPSCache.entries {
		if !keep[path] {
			delete(codexTPSCache.entries, path)
		}
	}
	codexTPSCache.Unlock()
	return out, cacheOut
}

type codexTPSCacheEntry struct {
	size    int64
	modTime time.Time
	tps     []tpsSample
	cache   []liveCacheSample
}

var codexTPSCache = struct {
	sync.Mutex
	entries map[string]codexTPSCacheEntry
}{entries: map[string]codexTPSCacheEntry{}}

// codexLineMayMatter reports whether a session line can affect TPS/cache
// state (model, step start, token counts). Most lines are tool traffic;
// skipping their JSON decode keeps repeat scans cheap.
func codexLineMayMatter(line []byte) bool {
	return bytes.Contains(line, []byte("session_meta")) ||
		bytes.Contains(line, []byte("token_usage_record")) ||
		bytes.Contains(line, []byte("turn_context")) ||
		bytes.Contains(line, []byte("task_started")) ||
		bytes.Contains(line, []byte("token_count")) ||
		bytes.Contains(line, []byte("function_call")) ||
		bytes.Contains(line, []byte("custom_tool_call")) ||
		bytes.Contains(line, []byte("local_shell_call")) ||
		bytes.Contains(line, []byte("web_search_call")) ||
		bytes.Contains(line, []byte("reasoning")) ||
		bytes.Contains(line, []byte(`"role":"assistant"`)) ||
		bytes.Contains(line, []byte(`"role": "assistant"`))
}

// codexGeneratedItem reports whether a response_item was produced by the
// model. Codex can append tool outputs before the token_count for the
// response that requested them, so output timestamps must not be used as
// generation boundaries.
func codexGeneratedItem(itemType, role string) bool {
	if itemType == "message" {
		return role == "assistant"
	}
	if itemType == "reasoning" {
		return true
	}
	return strings.HasSuffix(itemType, "_call") &&
		itemType != "function_call_output" &&
		itemType != "custom_tool_call_output"
}

func scanCodexTPSFile(path string) ([]tpsSample, []liveCacheSample) {
	tps, cache, _ := scanCodexTPSFileChecked(path)
	return tps, cache
}

func scanCodexTPSFileChecked(path string) ([]tpsSample, []liveCacheSample, bool) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, false
	}
	defer file.Close()

	beforeInfo, statErr := file.Stat()

	var out []tpsSample
	var contribs []codexTokenContribution
	session := filepath.Base(path)
	modern := false
	model := ""
	var stepStart, stepEnd time.Time
	var prevTotal *codexTokenUsage

	readErr := forEachCodexLine(file, func(line []byte) {
		if !codexLineMayMatter(line) {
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
		case "turn_context":
			var ctx codexTurnContext
			if json.Unmarshal(record.Payload, &ctx) == nil && ctx.Model != "" {
				model = ctx.Model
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
				contribs = append(contribs, codexTokenContribution{
					ID:     "response:" + r.ResponseID,
					At:     ts,
					Model:  r.Model,
					Totals: t,
				})
			}
		case "response_item":
			if record.Timestamp == "" {
				return
			}
			ts, err := time.Parse(time.RFC3339Nano, record.Timestamp)
			if err != nil {
				return
			}
			var item struct {
				Type string `json:"type"`
				Role string `json:"role"`
			}
			if json.Unmarshal(record.Payload, &item) == nil {
				if codexGeneratedItem(item.Type, item.Role) {
					stepEnd = ts
				}
			}
		case "event_msg":
			if record.Timestamp == "" {
				return
			}
			ts, err := time.Parse(time.RFC3339Nano, record.Timestamp)
			if err != nil {
				return
			}
			var event codexTokenCountEvent
			if json.Unmarshal(record.Payload, &event) != nil {
				return
			}
			switch event.Type {
			case "task_started":
				stepStart = ts
				stepEnd = time.Time{}
			case "token_count":
				if event.Info == nil {
					return
				}
				if event.Info.TotalTokenUsage != nil {
					if prevTotal != nil && *prevTotal == *event.Info.TotalTokenUsage {
						return
					}
					copied := *event.Info.TotalTokenUsage
					prevTotal = &copied
				}
				if !modern && model != "" && event.Info.LastTokenUsage != nil {
					lu := event.Info.LastTokenUsage
					t := totalInputCacheTotals(lu.InputTokens, lu.CachedInputTokens, lu.CacheWriteInputTokens)
					t.OutputTokens = lu.OutputTokens
					if event.Info.LastUsageIncludesReasoning != nil && !*event.Info.LastUsageIncludesReasoning {
						t.ReasoningTokens = lu.ReasoningOutputTokens
					}
					if count := t.total(); count > 0 {
						contribs = append(contribs, codexTokenContribution{
							ID:     fmt.Sprintf("legacy:%s:%s:%s:%d", session, record.Timestamp, model, count),
							At:     ts,
							Model:  model,
							Totals: t,
						})
					}
				}
				if model == "" || stepStart.IsZero() || event.Info.LastTokenUsage == nil {
					stepStart = ts
					stepEnd = time.Time{}
					return
				}
				lu := event.Info.LastTokenUsage
				tokens := lu.OutputTokens
				if event.Info.LastUsageIncludesReasoning != nil && !*event.Info.LastUsageIncludesReasoning {
					tokens += lu.ReasoningOutputTokens
				}
				end := stepEnd
				if end.IsZero() || end.Before(stepStart) {
					end = ts
				}
				dur := end.Sub(stepStart).Seconds()
				if tokens >= tpsMinOutput && dur >= 0.2 && dur <= 300 {
					out = append(out, tpsSample{
						Provider:  "codex",
						Model:     model,
						TPS:       float64(tokens) / dur,
						TTFT:      -1,
						OutTokens: tokens,
						At:        end,
						Kind:      "step",
					})
				}
				stepStart = ts
				stepEnd = time.Time{}
			}
		}
	})
	if readErr != nil {
		return nil, nil, false
	}

	// Reuse the single-pass contributions in codexTokenCache when the file did
	// not change mid-read so monthly scans do not reopen and reparse it.
	if statErr == nil {
		if afterInfo, err := file.Stat(); err == nil &&
			beforeInfo.Size() == afterInfo.Size() &&
			beforeInfo.ModTime().Equal(afterInfo.ModTime()) {
			storeCodexTokenContributions(path, afterInfo, contribs)
		}
	}

	var cacheOut []liveCacheSample
	for _, c := range contribs {
		in := c.Totals.inputTotals()
		if in.inputTotal() > 0 {
			cacheOut = append(cacheOut, liveCacheSample{
				responseKey: c.ID,
				Provider:    "codex",
				Model:       c.Model,
				Totals:      in,
				At:          c.At,
			})
		}
	}
	return out, cacheOut, true
}

type t3TurnPayload struct {
	Model          string `json:"model"`
	TurnTokenUsage *struct {
		InputTokens       int64    `json:"inputTokens"`
		CachedInputTokens int64    `json:"cachedInputTokens"`
		CacheCreation     int64    `json:"cacheCreationTokens"`
		OutputTokens      int64    `json:"outputTokens"`
		ReasoningTokens   int64    `json:"reasoningTokens"`
		Models            []string `json:"models"`
	} `json:"turnTokenUsage"`
}

func scanAntigravityTPSUncached(dbPath string, limit int) ([]tpsSample, []liveCacheSample, bool) {
	db, err := openSQLiteReadOnly(dbPath)
	if err != nil {
		return nil, nil, false
	}
	defer db.Close()

	rows, err := db.Query(
		`SELECT started_at, completed_at, payload_json FROM orchestration_v2_projection_provider_turns WHERE provider_turn_id LIKE '%:antigravity:%' AND status='completed' ORDER BY rowid DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, nil, false
	}
	defer rows.Close()

	var out []tpsSample
	var cacheOut []liveCacheSample
	for rows.Next() {
		var startedStr, completedStr, raw sql.NullString
		if rows.Scan(&startedStr, &completedStr, &raw) != nil || !startedStr.Valid || !completedStr.Valid || !raw.Valid {
			continue
		}
		started, err1 := time.Parse(time.RFC3339Nano, startedStr.String)
		completed, err2 := time.Parse(time.RFC3339Nano, completedStr.String)
		if err1 != nil || err2 != nil {
			continue
		}
		var payload t3TurnPayload
		if json.Unmarshal([]byte(raw.String), &payload) != nil || payload.TurnTokenUsage == nil {
			continue
		}
		model := strings.TrimSpace(payload.Model)
		if model == "" && len(payload.TurnTokenUsage.Models) > 0 {
			model = strings.TrimSpace(payload.TurnTokenUsage.Models[0])
		}
		usage := payload.TurnTokenUsage
		if usage.InputTokens+usage.CachedInputTokens+usage.CacheCreation > 0 {
			cacheOut = append(cacheOut, liveCacheSample{
				Provider: "antigravity",
				Model:    model,
				Totals:   totalInputCacheTotals(usage.InputTokens, usage.CachedInputTokens, usage.CacheCreation),
				At:       completed,
			})
		}
		tokens := payload.TurnTokenUsage.OutputTokens + payload.TurnTokenUsage.ReasoningTokens
		dur := completed.Sub(started).Seconds()
		if model == "" || tokens < tpsMinOutput || dur < 0.3 || dur > 300 {
			continue
		}
		out = append(out, tpsSample{
			Provider:  "antigravity",
			Model:     model,
			TPS:       float64(tokens) / dur,
			TTFT:      -1,
			OutTokens: tokens,
			At:        completed,
			Kind:      "turn",
		})
	}
	if rows.Err() != nil {
		return nil, nil, false
	}
	return out, cacheOut, true
}

func medianFloat(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	mid := len(cp) / 2
	if len(cp)%2 == 1 {
		return cp[mid]
	}
	return (cp[mid-1] + cp[mid]) / 2
}

func aggregateLiveTPS(samples []tpsSample, now time.Time) liveSpeedSummary {
	type key struct{ provider, model string }
	grouped := map[key][]tpsSample{}
	for _, s := range samples {
		if s.Provider == "" || s.Model == "" || s.TPS <= 0 {
			continue
		}
		k := key{strings.ToLower(s.Provider), s.Model}
		grouped[k] = append(grouped[k], s)
	}

	models := make([]modelSpeed, 0, len(grouped))
	byProv := map[string][]float64{}
	provModels := map[string]int{}

	for k, list := range grouped {
		sort.Slice(list, func(i, j int) bool {
			return list[i].At.After(list[j].At)
		})
		if len(list) > tpsRollingWindow {
			list = list[:tpsRollingWindow]
		}
		tpsVals := make([]float64, 0, len(list))
		var ttftVals []float64
		for _, s := range list {
			tpsVals = append(tpsVals, s.TPS)
			if s.TTFT >= 0 {
				ttftVals = append(ttftVals, s.TTFT)
			}
		}
		medTPS := medianFloat(tpsVals)
		medTTFT := -1.0
		if len(ttftVals) > 0 {
			medTTFT = medianFloat(ttftVals)
		}
		ms := modelSpeed{
			Provider:   k.provider,
			Model:      k.model,
			LastTPS:    list[0].TPS,
			MedianTPS:  medTPS,
			MedianTTFT: medTTFT,
			Samples:    len(list),
			LastAt:     list[0].At,
			Kind:       list[0].Kind,
		}
		models = append(models, ms)
		byProv[k.provider] = append(byProv[k.provider], medTPS)
		provModels[k.provider]++
	}

	// Sort models by most recently used first.
	sort.Slice(models, func(i, j int) bool {
		if models[i].LastAt.Equal(models[j].LastAt) {
			return models[i].MedianTPS > models[j].MedianTPS
		}
		return models[i].LastAt.After(models[j].LastAt)
	})

	providers := []providerSpeed{
		{Provider: "codex", MedianTPS: medianFloat(byProv["codex"]), Models: provModels["codex"]},
		{Provider: "opencode", MedianTPS: medianFloat(byProv["opencode"]), Models: provModels["opencode"]},
		{Provider: "antigravity", MedianTPS: medianFloat(byProv["antigravity"]), Models: provModels["antigravity"]},
	}

	var fastest *modelSpeed
	for i := range models {
		if fastest == nil || models[i].LastTPS > fastest.LastTPS {
			cp := models[i]
			fastest = &cp
		}
	}

	return liveSpeedSummary{
		Available: len(models) > 0,
		UpdatedAt: now,
		Models:    models,
		Providers: providers,
		Fastest:   fastest,
	}
}
