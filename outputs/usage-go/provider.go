package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type quota struct {
	Left        float64
	Reset       time.Time
	Length      time.Duration
	Plan        *pacePlan
	CheckedAt   time.Time
	fallbackErr string
}
type quotas map[string]quota

const week = 7 * 24 * time.Hour

func limit(n float64) float64 { return math.Max(0, math.Min(100, n)) }

func readJSON(path string, out any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf}), out)
}

var client = &http.Client{
	Timeout: 10 * time.Second,
	Transport: &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConns:        16,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     90 * time.Second,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func api(method, address, auth, content, agent string, body io.Reader, out any) error {
	return apiContext(context.Background(), method, address, auth, content, agent, body, out)
}

func apiContext(ctx context.Context, method, address, auth, content, agent string, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return err
	}
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	if content != "" {
		req.Header.Set("Content-Type", content)
	}
	if agent != "" {
		req.Header.Set("User-Agent", agent)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(out)
}

type codexSession struct {
	mu        sync.Mutex
	cmd       *exec.Cmd
	in        io.WriteCloser
	lines     chan []byte
	done      chan struct{}
	stop      chan struct{}
	startedAt time.Time
	nextID    int
}

var codexClient codexSession

// codexMaxSessionAge bounds how long a persistent codex app-server child is
// reused before being recycled so its RSS cannot grow unbounded.
var codexMaxSessionAge = time.Hour

func closeCodexClient() {
	codexClient.mu.Lock()
	defer codexClient.mu.Unlock()
	codexClient.resetLocked()
}

func (s *codexSession) resetLocked() {
	hadStop := s.stop != nil
	if s.stop != nil {
		close(s.stop)
		s.stop = nil
	}
	if s.in != nil {
		_ = s.in.Close()
		s.in = nil
	}
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	if hadStop && s.done != nil {
		select {
		case <-s.done:
		case <-time.After(2 * time.Second):
		}
	}
	if s.cmd != nil {
		_ = s.cmd.Wait()
		s.cmd = nil
	}
	s.lines = nil
	s.done = nil
	s.startedAt = time.Time{}
	s.nextID = 0
}

func (s *codexSession) drainStaleLinesLocked(lastID int) {
	if s.lines == nil {
		return
	}
	var keep [][]byte
	for n := len(s.lines); n > 0; n-- {
		select {
		case line := <-s.lines:
			var m struct{ ID int }
			if json.Unmarshal(line, &m) == nil && m.ID > lastID {
				keep = append(keep, line)
			}
		default:
			n = 0
		}
	}
	for _, line := range keep {
		select {
		case s.lines <- line:
		default:
		}
	}
}

func (s *codexSession) startLocked() error {
	if s.cmd != nil {
		expired := !s.startedAt.IsZero() && codexMaxSessionAge > 0 && time.Since(s.startedAt) >= codexMaxSessionAge
		select {
		case <-s.done:
			s.resetLocked()
		default:
			if expired {
				s.resetLocked()
			} else {
				return nil
			}
		}
	}
	cmd := codexCommand(context.Background())
	cmd.WaitDelay = 2 * time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		return err
	}
	if err = cmd.Start(); err != nil {
		_ = in.Close()
		return err
	}
	lines := make(chan []byte, 32)
	done := make(chan struct{})
	stop := make(chan struct{})
	go func() {
		defer close(done)
		scan := bufio.NewScanner(out)
		scan.Buffer(make([]byte, 8192), 1<<20)
		for scan.Scan() {
			b := append([]byte(nil), scan.Bytes()...)
			select {
			case lines <- b:
			case <-stop:
				return
			}
		}
	}()
	for _, message := range []string{
		"{\"id\":1,\"method\":\"initialize\",\"params\":{\"clientInfo\":{\"name\":\"usage_tray\",\"title\":\"Usage Tray\",\"version\":\"2.0\"}}}",
		"{\"method\":\"initialized\",\"params\":{}}",
	} {
		if _, err = fmt.Fprintln(in, message); err != nil {
			close(stop)
			_ = in.Close()
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			select {
			case <-done:
			case <-time.After(2 * time.Second):
			}
			_ = cmd.Wait()
			return err
		}
	}
	s.cmd = cmd
	s.in = in
	s.lines = lines
	s.done = done
	s.stop = stop
	s.startedAt = time.Now()
	s.nextID = 1
	return nil
}

// codexRetryDelay is the pause before retrying a transient RPC error on the
// same session. It is a variable so tests can set it to zero.
var codexRetryDelay = time.Second

func (s *codexSession) readRateLimits(timeout time.Duration) (quotas, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if err := s.startLocked(); err != nil {
			return nil, err
		}
		s.drainStaleLinesLocked(s.nextID)
		s.nextID++
		reqID := s.nextID
		if _, err := fmt.Fprintf(s.in, "{\"id\":%d,\"method\":\"account/rateLimits/read\"}\n", reqID); err != nil {
			s.resetLocked()
			continue
		}
		timer := time.NewTimer(timeout)
		result, retry, err := s.waitRateLimitsLocked(reqID, timer)
		timer.Stop()
		if err == nil {
			return result, nil
		}
		lastErr = err
		switch retry {
		case codexRetrySameSession:
			// Transient RPC error (e.g. the upstream wham/usage fetch
			// timed out): the app-server process is healthy, so keep
			// the session and retry once after a short pause.
			if attempt == 0 {
				time.Sleep(codexRetryDelay)
			}
			continue
		case codexRetryFreshSession:
			s.resetLocked()
			continue
		default:
			// Timeout or other wedged-session failure: reset and give up.
			s.resetLocked()
			return nil, err
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, errors.New("Codex limits unavailable")
}

type codexRetry int

const (
	codexRetryNone codexRetry = iota
	// codexRetrySameSession: transient RPC error or empty result; the
	// app-server process is healthy and should be reused.
	codexRetrySameSession
	// codexRetryFreshSession: the app-server process died, or it rejected
	// the credentials it loaded at startup (e.g. token revoked after a
	// re-login); kill and respawn so the new process re-reads auth.json.
	codexRetryFreshSession
)

// codexAuthError reports whether an RPC error means the app-server's
// cached OAuth token was rejected. Retrying on the same session can never
// succeed: the process keeps using the token it loaded at startup, so the
// caller must respawn it to pick up a later `codex login`.
func codexAuthError(message string) bool {
	m := strings.ToLower(message)
	return strings.Contains(m, "401 unauthorized") ||
		strings.Contains(m, "token_revoked") ||
		strings.Contains(m, "invalidated oauth token")
}

func codexRPCError(code int, message string) error {
	// No "Codex limits unavailable" prefix: alert titles and health rows
	// already name the provider, so surface the server message as-is.
	message = strings.Join(strings.Fields(message), " ")
	if message == "" {
		return fmt.Errorf("Codex RPC error (code %d)", code)
	}
	return errors.New(message)
}

func (s *codexSession) waitRateLimitsLocked(reqID int, timer *time.Timer) (quotas, codexRetry, error) {
	type window struct {
		UsedPercent        *float64
		ResetsAt           int64
		WindowDurationMins int
	}
	for {
		select {
		case line := <-s.lines:
			var m struct {
				ID    int
				Error *struct {
					Code    int
					Message string
				}
				Result struct {
					RateLimits struct{ Primary, Secondary window }
				}
			}
			if json.Unmarshal(line, &m) != nil || m.ID != reqID {
				continue
			}
			if m.Error != nil {
				retry := codexRetrySameSession
				if codexAuthError(m.Error.Message) {
					retry = codexRetryFreshSession
				}
				return nil, retry, codexRPCError(m.Error.Code, m.Error.Message)
			}
			result := quotas{}
			for _, w := range []window{m.Result.RateLimits.Primary, m.Result.RateLimits.Secondary} {
				key := ""
				switch w.WindowDurationMins {
				case 300:
					key = "Codex/5h"
				case 10080:
					key = "Codex/Weekly"
				}
				if key != "" && w.UsedPercent != nil {
					var reset time.Time
					if w.ResetsAt != 0 {
						reset = time.Unix(w.ResetsAt, 0)
					}
					result[key] = quota{Left: limit(100 - *w.UsedPercent), Reset: reset, Length: time.Duration(w.WindowDurationMins) * time.Minute}
				}
			}
			if len(result) > 0 {
				return result, codexRetryNone, nil
			}
			return nil, codexRetrySameSession, errors.New("Codex limits unavailable")
		case <-s.done:
			return nil, codexRetryFreshSession, errors.New("Codex limits unavailable")
		case <-timer.C:
			return nil, codexRetryNone, errors.New("Codex limits timed out")
		}
	}
}

func codex() (quotas, error) {
	return codexClient.readRateLimits(15 * time.Second)
}
func openCode() (quotas, error) {
	result, err := openCodeLive()
	return t3Fallback(result, err, openCodeT3Cache)
}

// openCodeKeyCache remembers a resolved key file's contents keyed by its
// (path, size, modtime) stamp; the refresh loop runs every minute and
// re-reading auth.json each time is pure waste while it is unchanged.
var openCodeKeyCache struct {
	sync.Mutex
	path  string
	size  int64
	mod   int64
	value string
}

func cachedKeyFile(path string, read func() (string, error)) (string, error) {
	info, statErr := os.Stat(path)
	openCodeKeyCache.Lock()
	defer openCodeKeyCache.Unlock()
	if statErr == nil && openCodeKeyCache.path == path &&
		openCodeKeyCache.size == info.Size() && openCodeKeyCache.mod == info.ModTime().UnixNano() {
		return openCodeKeyCache.value, nil
	}
	if statErr != nil && openCodeKeyCache.path == path {
		openCodeKeyCache.path = ""
		openCodeKeyCache.value = ""
	}
	value, err := read()
	if err != nil {
		return "", err
	}
	if statErr == nil {
		openCodeKeyCache.path = path
		openCodeKeyCache.size = info.Size()
		openCodeKeyCache.mod = info.ModTime().UnixNano()
		openCodeKeyCache.value = value
	}
	return value, nil
}

func openCodeGoKey() (string, error) {
	if key := strings.TrimSpace(os.Getenv("OPENCODE_API_KEY")); key != "" {
		return key, nil
	}
	if path := os.Getenv("OPENCODE_GO_KEY_FILE"); path != "" {
		return cachedKeyFile(path, func() (string, error) {
			content, err := os.ReadFile(path)
			if err != nil {
				return "", errors.New("OpenCode Go key file unavailable")
			}
			return strings.TrimSpace(string(content)), nil
		})
	}
	if dataHome := openCodeDataHome(); dataHome != "" {
		path := filepath.Join(dataHome, "opencode", "auth.json")
		return cachedKeyFile(path, func() (string, error) {
			var auth map[string]struct{ Key string }
			if err := readJSON(path, &auth); err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return "", nil
				}
				return "", err
			}
			return strings.TrimSpace(auth["opencode-go"].Key), nil
		})
	}
	return "", nil
}

func openCodeLive() (quotas, error) {
	key, keyErr := openCodeGoKey()
	if keyErr != nil {
		return nil, keyErr
	}
	if key == "" {
		return nil, errors.New("OpenCode Go sign-in unavailable")
	}
	var raw struct {
		Usage map[string]struct {
			Percent  *float64
			ResetsAt string
		}
	}
	// Healthy responses take ~0.3s; cap the hang so a stuck endpoint
	// falls back to the T3 snapshot instead of stalling the refresh.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := apiContext(ctx, "GET", "https://opencode.ai/zen/go/v1/usage", key, "", "", nil, &raw); err != nil {
		return nil, err
	}
	result := quotas{}
	for k, w := range raw.Usage {
		if w.Percent == nil {
			continue
		}
		reset, _ := time.Parse(time.RFC3339, w.ResetsAt)
		if key, duration := openCodeWindow(k, reset); key != "" {
			result[key] = quota{Left: limit(100 - *w.Percent), Reset: reset, Length: duration}
		}
	}
	if len(result) == 0 {
		return nil, errors.New("OpenCode Go limits unavailable")
	}
	return result, nil
}

// openCodeWindow returns the provider fallback length for a quota. The
// monthly usage response carries only the reset time. Pace replaces this
// calendar fallback with the span between successive API reset times once
// the previous reset has been observed.
func openCodeWindow(kind string, reset time.Time) (string, time.Duration) {
	switch kind {
	case "rolling":
		return "OpenCode Go/5h", 5 * time.Hour
	case "weekly":
		return "OpenCode Go/Weekly", week
	case "monthly":
		if reset.IsZero() {
			return "OpenCode Go/Monthly", 0
		}
		r := reset.UTC()
		first := time.Date(r.Year(), r.Month(), 1, r.Hour(), r.Minute(), r.Second(), r.Nanosecond(), r.Location()).AddDate(0, -1, 0)
		day := min(r.Day(), time.Date(first.Year(), first.Month()+1, 0, 0, 0, 0, 0, first.Location()).Day())
		return "OpenCode Go/Monthly", r.Sub(first.AddDate(0, 0, day-1))
	default:
		return "", 0
	}
}

type antigravityAccountResult struct {
	account antigravityAccount
	quotas  quotas
	err     error
}

func antigravity() (quotas, error) {
	antigravityTempCleanupOnce.Do(func() {
		cleanupStaleAntigravityTempDirs(os.TempDir(), time.Now())
	})
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	accounts := discoverAntigravityAccounts(home)
	if len(accounts) == 0 {
		// No T3 sign-in on this system: fall back to the user's own agy
		// login, then to T3's cache if present.
		result, directErr := antigravityCLIDirect()
		return t3Fallback(result, directErr, antigravityT3Cache)
	}
	results := make([]antigravityAccountResult, len(accounts))
	var wg sync.WaitGroup
	for i, acc := range accounts {
		wg.Add(1)
		go func(idx int, account antigravityAccount) {
			defer wg.Done()
			q, err := fetchAntigravityAccount(home, account)
			results[idx] = antigravityAccountResult{account: account, quotas: q, err: err}
		}(i, acc)
	}
	wg.Wait()
	return mergeAntigravityAccounts(results)
}

func fetchAntigravityAccount(home string, account antigravityAccount) (quotas, error) {
	q, err := antigravityLiveAccount(account)
	if err == nil {
		return q, nil
	}
	if account.cacheName != "" {
		if cached, cacheErr := antigravityT3CacheFor(home, account.cacheName); cacheErr == nil {
			return markT3FallbackError(cached, err), nil
		}
	}
	return nil, err
}

type cachedOAuthToken struct {
	accessToken string
	expiresAt   time.Time
}

var antigravityOAuthCache struct {
	mu     sync.Mutex
	tokens map[string]cachedOAuthToken
}

func antigravityAccessToken(auth map[string]string) (string, error) {
	refreshToken := auth["refresh_token"]
	antigravityOAuthCache.mu.Lock()
	if entry, ok := antigravityOAuthCache.tokens[refreshToken]; ok &&
		entry.accessToken != "" &&
		time.Now().Add(time.Minute).Before(entry.expiresAt) {
		tok := entry.accessToken
		antigravityOAuthCache.mu.Unlock()
		return tok, nil
	}
	antigravityOAuthCache.mu.Unlock()

	vals := url.Values{"grant_type": {"refresh_token"}}
	for _, key := range []string{"client_id", "client_secret", "refresh_token"} {
		if auth[key] == "" {
			return "", errors.New("Antigravity sign-in incomplete")
		}
		vals.Set(key, auth[key])
	}
	var token struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := api("POST", "https://oauth2.googleapis.com/token", "", "application/x-www-form-urlencoded", "", strings.NewReader(vals.Encode()), &token); err != nil {
		return "", err
	}
	ttl := time.Duration(token.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = 55 * time.Minute
	}
	antigravityOAuthCache.mu.Lock()
	if antigravityOAuthCache.tokens == nil {
		antigravityOAuthCache.tokens = map[string]cachedOAuthToken{}
	}
	antigravityOAuthCache.tokens[refreshToken] = cachedOAuthToken{
		accessToken: token.AccessToken,
		expiresAt:   time.Now().Add(ttl),
	}
	antigravityOAuthCache.mu.Unlock()
	return token.AccessToken, nil
}

func antigravityLiveAccount(account antigravityAccount) (quotas, error) {
	var cliErr error
	if path := account.tokenPath; path != "" {
		// Fast path: while the saved access token is valid, the direct
		// quota API answers in about a second and the agy CLI is skipped.
		// Any failure (expired token, endpoint change) falls through to
		// the CLI, which refreshes the token itself.
		if token := antigravitySavedAccessToken(path, time.Now()); token != "" {
			if q, err := fetchAntigravityQuotas(token, ""); err == nil {
				return q, nil
			}
		}
		q, err := antigravityCLI(path)
		if err == nil {
			return q, nil
		}
		cliErr = err
	}
	legacy := account.legacyPath
	if legacy == "" {
		if cliErr != nil {
			return nil, cliErr
		}
		return nil, errors.New("Antigravity sign-in unavailable")
	}
	var rawAuth map[string]json.RawMessage
	if err := readJSON(legacy, &rawAuth); err != nil {
		return nil, err
	}
	auth := make(map[string]string)
	for _, key := range []string{"client_id", "client_secret", "refresh_token", "project_id"} {
		var value string
		if json.Unmarshal(rawAuth[key], &value) == nil {
			auth[key] = value
		}
	}
	accessToken, err := antigravityAccessToken(auth)
	if err != nil {
		return nil, err
	}
	return fetchAntigravityQuotas(accessToken, auth["project_id"])
}

func antigravityTierScore(q quotas) int {
	score := 0
	for key := range q {
		if strings.HasPrefix(key, "Antigravity/Claude & GPT/") {
			score |= 4
		} else if key == "Antigravity/Gemini/5h" {
			score |= 2
		}
	}
	return score
}

func antigravityIsSnapshot(q quotas) bool {
	for _, item := range q {
		if !item.CheckedAt.IsZero() {
			return true
		}
	}
	return false
}

func antigravityPreferredPrimary(a, b antigravityAccountResult) bool {
	if sa, sb := antigravityTierScore(a.quotas), antigravityTierScore(b.quotas); sa != sb {
		return sa > sb
	}
	if da, db := a.account.instanceID == "antigravity", b.account.instanceID == "antigravity"; da != db {
		return da
	}
	if sna, snb := antigravityIsSnapshot(a.quotas), antigravityIsSnapshot(b.quotas); sna != snb {
		return !sna
	}
	if a.account.instanceID != b.account.instanceID {
		return a.account.instanceID < b.account.instanceID
	}
	return a.account.email < b.account.email
}

func antigravityBaseLabel(account antigravityAccount, localCounts map[string]int) string {
	if name := strings.TrimSpace(account.displayName); name != "" && !strings.EqualFold(name, "Antigravity") {
		if len(name) > len("Antigravity") && strings.EqualFold(name[:len("Antigravity")], "Antigravity") {
			rest := strings.TrimLeft(name[len("Antigravity"):], "_-: ")
			if rest != "" {
				name = rest
			}
		}
		return strings.ReplaceAll(name, "/", "-")
	}
	if email := strings.TrimSpace(account.email); email != "" {
		local, _, ok := strings.Cut(email, "@")
		if ok && local != "" && localCounts[strings.ToLower(local)] <= 1 {
			return strings.ReplaceAll(local, "/", "-")
		}
		return strings.ReplaceAll(email, "/", "-")
	}
	id := account.instanceID
	if len(id) > 12 {
		id = id[:8]
	}
	if id == "" {
		id = "alt"
	}
	return strings.ReplaceAll(id, "/", "-")
}

func antigravityAccountLabels(accounts []antigravityAccount) []string {
	localCounts := map[string]int{}
	for _, acc := range accounts {
		if local, _, ok := strings.Cut(strings.TrimSpace(acc.email), "@"); ok && local != "" {
			localCounts[strings.ToLower(local)]++
		}
	}
	labels := make([]string, len(accounts))
	seen := map[string]int{}
	for i, acc := range accounts {
		base := antigravityBaseLabel(acc, localCounts)
		seen[base]++
		if seen[base] > 1 {
			base = fmt.Sprintf("%s #%d", base, seen[base])
		}
		labels[i] = base
	}
	return labels
}

var (
	antigravityPrimaryMu   sync.Mutex
	antigravityLastPrimary string
)

func mergeAntigravityAccounts(results []antigravityAccountResult) (quotas, error) {
	var okCount int
	var firstErr error
	for _, r := range results {
		if r.err == nil && len(r.quotas) > 0 {
			okCount++
		} else if firstErr == nil && r.err != nil {
			firstErr = r.err
		}
	}
	if okCount == 0 {
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, errors.New("Antigravity limits unavailable")
	}

	primaryIdx := -1
	if okCount == len(results) {
		primaryIdx = 0
		for i := 1; i < len(results); i++ {
			if antigravityPreferredPrimary(results[i], results[primaryIdx]) {
				primaryIdx = i
			}
		}
		if id := results[primaryIdx].account.instanceID; id != "" {
			antigravityPrimaryMu.Lock()
			antigravityLastPrimary = id
			antigravityPrimaryMu.Unlock()
		}
	} else {
		antigravityPrimaryMu.Lock()
		lastPrimary := antigravityLastPrimary
		antigravityPrimaryMu.Unlock()

		if lastPrimary != "" {
			for i, r := range results {
				if r.account.instanceID == lastPrimary {
					primaryIdx = i
					break
				}
			}
		}
		if primaryIdx < 0 {
			for i, r := range results {
				if r.account.instanceID == "antigravity" {
					primaryIdx = i
					break
				}
			}
		}
		if primaryIdx < 0 {
			primaryIdx = 0
			for i := 1; i < len(results); i++ {
				if results[i].account.instanceID < results[primaryIdx].account.instanceID ||
					(results[i].account.instanceID == results[primaryIdx].account.instanceID &&
						results[i].account.email < results[primaryIdx].account.email) {
					primaryIdx = i
				}
			}
		}
	}

	out := make(quotas)
	if primary := results[primaryIdx]; primary.err == nil && len(primary.quotas) > 0 {
		for key, q := range primary.quotas {
			out[key] = q
		}
	}

	var secondaries []antigravityAccountResult
	for i, r := range results {
		if i != primaryIdx {
			secondaries = append(secondaries, r)
		}
	}
	if len(secondaries) == 0 {
		return out, nil
	}
	sort.SliceStable(secondaries, func(i, j int) bool {
		return secondaries[i].account.instanceID < secondaries[j].account.instanceID
	})
	secAccounts := make([]antigravityAccount, len(secondaries))
	for i, r := range secondaries {
		secAccounts[i] = r.account
	}
	labels := antigravityAccountLabels(secAccounts)
	for i, r := range secondaries {
		if r.err != nil || len(r.quotas) == 0 {
			continue
		}
		label := labels[i]
		for key, q := range r.quotas {
			rest := strings.TrimPrefix(key, "Antigravity/")
			out["Antigravity/"+label+"/"+rest] = q
		}
	}
	return out, nil
}

func fetchAntigravityQuotas(accessToken, projectID string) (quotas, error) {
	body := map[string]string{}
	if projectID != "" {
		body["project"] = projectID
	}
	payload, _ := json.Marshal(body)
	type bucket struct {
		Disabled                                 bool
		RemainingFraction                        *float64
		BucketID, Window, DisplayName, ResetTime string
	}
	type group struct {
		DisplayName string
		Buckets     []bucket
	}
	hosts := []string{"daily-cloudcode-pa.googleapis.com", "cloudcode-pa.googleapis.com"}
	type hostResult struct {
		idx int
		q   quotas
	}
	results := make(chan hostResult, len(hosts))
	for i, host := range hosts {
		go func(idx int, h string) {
			q := quotas{}
			var response struct {
				Groups  []group
				Buckets []bucket
			}
			if api("POST", "https://"+h+"/v1internal:retrieveUserQuotaSummary", accessToken, "application/json", "antigravity/hub/2.26.0 (aidev_client; os_type=win32; arch=x64; cl=963137146)", bytes.NewReader(payload), &response) == nil {
				groups := append(response.Groups, group{Buckets: response.Buckets})
				for _, g := range groups {
					for _, b := range g.Buckets {
						if b.Disabled || b.RemainingFraction == nil || b.BucketID == "" {
							continue
						}
						addAntigravityQuota(q, b.BucketID, g.DisplayName, b.DisplayName,
							b.Window, b.ResetTime, *b.RemainingFraction)
					}
				}
			}
			results <- hostResult{idx, q}
		}(i, host)
	}
	// The daily host is authoritative; the plain host only fills gaps it
	// misses. Once either host returns data, give the other a short grace
	// period instead of letting a hung host hold the refresh to the HTTP
	// client timeout. Empty results keep waiting: the other host is
	// bounded by the client timeout and may still succeed.
	hostQuotas := make([]quotas, len(hosts))
	got := make([]bool, len(hosts))
	var grace <-chan time.Time
	var timer *time.Timer
	for !got[0] || !got[1] {
		select {
		case r := <-results:
			hostQuotas[r.idx], got[r.idx] = r.q, true
			if len(r.q) > 0 && grace == nil && (!got[0] || !got[1]) {
				timer = time.NewTimer(2 * time.Second)
				grace = timer.C
			}
		case <-grace:
			goto merged
		}
	}
merged:
	if timer != nil {
		timer.Stop()
	}
	result := mergeAntigravityHosts(hostQuotas[0], hostQuotas[1])
	if len(result) == 0 {
		return nil, errors.New("Antigravity limits unavailable")
	}
	return result, nil
}

// OpenCode Go uses UTC weekdays, including Chinese holidays.
// https://github.com/anomalyco/opencode/issues/53071
func deep(now time.Time) (string, string, time.Time) {
	now = now.UTC()
	start := now.Truncate(24 * time.Hour)
	period := "Off-peak"
	for i := 0; i <= 3; i++ {
		d := start.AddDate(0, 0, i)
		if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
			continue
		}
		for _, hr := range []int{1, 4, 6, 10} {
			upcoming := "Off-peak"
			if hr == 1 || hr == 6 {
				upcoming = "Peak"
			}
			if next := d.Add(time.Duration(hr) * time.Hour); next.After(now) {
				return period, upcoming, next
			}
			period = upcoming
		}
	}
	return period, "", time.Time{}
}

func deepWarning(now, next time.Time) bool {
	return next.After(now) && next.Sub(now) <= 10*time.Minute
}

func deepCountdown(now, next time.Time) string {
	if next.IsZero() || !next.After(now) {
		return ""
	}
	minutes := int((next.Sub(now) + time.Minute - 1) / time.Minute)
	if minutes >= 60 {
		return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
	}
	return fmt.Sprintf("%dm", minutes)
}
