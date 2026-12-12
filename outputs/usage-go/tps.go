package main

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	tpsRollingWindow = 20
	tpsMinOutput     = 20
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
	var all []tpsSample
	if dbPath := openCodeDBFile(); dbPath != "" {
		all = append(all, scanOpenCodeTPS(dbPath, 400)...)
	}
	if dir := codexSessionsDir(); dir != "" {
		all = append(all, scanCodexTPS(dir, 40)...)
	}
	if t3Path := t3StateDBFile(); t3Path != "" {
		all = append(all, scanAntigravityTPS(t3Path, 200)...)
	}
	if len(all) == 0 {
		return
	}
	liveTPS = aggregateLiveTPS(all, now)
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
	} `json:"tokens"`
}

func scanOpenCodeTPS(dbPath string, limit int) []tpsSample {
	db, err := openSQLiteReadOnly(dbPath)
	if err != nil {
		return nil
	}
	defer db.Close()

	rows, err := db.Query(`SELECT data FROM session_message WHERE type='assistant' ORDER BY rowid DESC LIMIT ?`, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var out []tpsSample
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
	return out
}

func scanCodexTPS(dir string, maxFiles int) []tpsSample {
	if dir == "" {
		return nil
	}
	type fileEntry struct {
		path    string
		modTime time.Time
	}
	var files []fileEntry
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			return nil
		}
		if info, statErr := entry.Info(); statErr == nil {
			files = append(files, fileEntry{path: path, modTime: info.ModTime()})
		}
		return nil
	})
	sort.Slice(files, func(i, j int) bool {
		return files[i].modTime.After(files[j].modTime)
	})
	if len(files) > maxFiles {
		files = files[:maxFiles]
	}

	var out []tpsSample
	for _, f := range files {
		out = append(out, scanCodexTPSFile(f.path)...)
	}
	return out
}

func scanCodexTPSFile(path string) []tpsSample {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var out []tpsSample
	model := ""
	var stepStart time.Time
	var prevTotal *codexTokenUsage

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var record codexSessionLine
		if json.Unmarshal(line, &record) != nil || record.Timestamp == "" {
			continue
		}
		ts, err := time.Parse(time.RFC3339Nano, record.Timestamp)
		if err != nil {
			continue
		}
		switch record.Type {
		case "turn_context":
			var ctx codexTurnContext
			if json.Unmarshal(record.Payload, &ctx) == nil && ctx.Model != "" {
				model = ctx.Model
			}
		case "response_item":
			var item struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(record.Payload, &item) == nil {
				if item.Type == "custom_tool_call_output" || item.Type == "function_call_output" {
					stepStart = ts
				}
			}
		case "event_msg":
			var event codexTokenCountEvent
			if json.Unmarshal(record.Payload, &event) != nil {
				continue
			}
			switch event.Type {
			case "task_started":
				stepStart = ts
			case "token_count":
				if event.Info == nil {
					continue
				}
				if event.Info.TotalTokenUsage != nil {
					if prevTotal != nil && *prevTotal == *event.Info.TotalTokenUsage {
						continue
					}
					copied := *event.Info.TotalTokenUsage
					prevTotal = &copied
				}
				if model == "" || stepStart.IsZero() || event.Info.LastTokenUsage == nil {
					stepStart = ts
					continue
				}
				lu := event.Info.LastTokenUsage
				tokens := lu.OutputTokens
				if event.Info.LastUsageIncludesReasoning != nil && !*event.Info.LastUsageIncludesReasoning {
					tokens += lu.ReasoningOutputTokens
				}
				dur := ts.Sub(stepStart).Seconds()
				if tokens >= tpsMinOutput && dur >= 0.2 && dur <= 300 {
					out = append(out, tpsSample{
						Provider:  "codex",
						Model:     model,
						TPS:       float64(tokens) / dur,
						TTFT:      -1,
						OutTokens: tokens,
						At:        ts,
						Kind:      "step",
					})
				}
				stepStart = ts
			}
		}
	}
	return out
}

type t3TurnPayload struct {
	Model          string `json:"model"`
	TurnTokenUsage *struct {
		OutputTokens    int64    `json:"outputTokens"`
		ReasoningTokens int64    `json:"reasoningTokens"`
		Models          []string `json:"models"`
	} `json:"turnTokenUsage"`
}

func scanAntigravityTPS(dbPath string, limit int) []tpsSample {
	db, err := openSQLiteReadOnly(dbPath)
	if err != nil {
		return nil
	}
	defer db.Close()

	rows, err := db.Query(
		`SELECT started_at, completed_at, payload_json FROM orchestration_v2_projection_provider_turns WHERE provider_turn_id LIKE '%:antigravity:%' AND status='completed' ORDER BY rowid DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var out []tpsSample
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
	return out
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
