package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type antigravityAccount struct {
	instanceID  string
	displayName string
	email       string
	tokenPath   string
	legacyPath  string
	cacheName   string
}

func antigravityInstanceHash(instanceID string) string {
	sum := sha256.Sum256([]byte(instanceID))
	return fmt.Sprintf("%x", sum)
}

func antigravityTokenEmail(path string) string {
	if path == "" {
		return ""
	}
	var stored struct {
		Email string `json:"id_token_email"`
	}
	if readJSON(path, &stored) == nil {
		return strings.TrimSpace(stored.Email)
	}
	return ""
}

func antigravityCacheEmail(home, cacheName string) string {
	if home == "" || cacheName == "" {
		return ""
	}
	var cache struct {
		Auth struct {
			Status string `json:"status"`
			Email  string `json:"email"`
		} `json:"auth"`
	}
	if readJSON(filepath.Join(home, ".t3", "caches", cacheName+".json"), &cache) == nil && cache.Auth.Status == "authenticated" {
		return strings.TrimSpace(cache.Auth.Email)
	}
	return ""
}

func regularFile(path string) string {
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		return path
	}
	return ""
}

func discoverAntigravityAccounts(home string) []antigravityAccount {
	root := filepath.Join(home, ".t3", "userdata", "providers", "antigravity")
	var settings struct {
		ProviderInstances map[string]struct {
			Driver      string `json:"driver"`
			DisplayName string `json:"displayName"`
			Enabled     *bool  `json:"enabled"`
		} `json:"providerInstances"`
	}
	_ = readJSON(filepath.Join(home, ".t3", "userdata", "settings.json"), &settings)

	claimedHashes := map[string]bool{}
	disabledHashes := map[string]bool{}
	claimedCaches := map[string]bool{}
	var accounts []antigravityAccount

	instanceIDs := make([]string, 0, len(settings.ProviderInstances))
	for id := range settings.ProviderInstances {
		instanceIDs = append(instanceIDs, id)
	}
	sort.Strings(instanceIDs)

	for _, id := range instanceIDs {
		cfg := settings.ProviderInstances[id]
		if cfg.Driver != "antigravity" && !(cfg.Driver == "" && id == "antigravity") {
			continue
		}
		hash := antigravityInstanceHash(id)
		if cfg.Enabled != nil && !*cfg.Enabled {
			disabledHashes[hash] = true
			claimedCaches[id] = true
			continue
		}
		acpDir := filepath.Join(root, hash, "antigravity-acp")
		tokenPath := regularFile(filepath.Join(acpDir, "antigravity-oauth-token"))
		legacyPath := regularFile(filepath.Join(acpDir, "acp_token.json"))
		email := antigravityTokenEmail(tokenPath)
		if email == "" {
			email = antigravityCacheEmail(home, id)
		}
		hasCache := antigravityCacheEmail(home, id) != "" || regularFile(filepath.Join(home, ".t3", "caches", id+".json")) != ""
		if tokenPath == "" && legacyPath == "" && !hasCache {
			continue
		}
		claimedHashes[hash] = true
		claimedCaches[id] = true
		accounts = append(accounts, antigravityAccount{
			instanceID:  id,
			displayName: strings.TrimSpace(cfg.DisplayName),
			email:       email,
			tokenPath:   tokenPath,
			legacyPath:  legacyPath,
			cacheName:   id,
		})
	}

	entries, _ := os.ReadDir(root)
	for _, entry := range entries {
		if !entry.IsDir() || claimedHashes[entry.Name()] || disabledHashes[entry.Name()] {
			continue
		}
		acpDir := filepath.Join(root, entry.Name(), "antigravity-acp")
		tokenPath := regularFile(filepath.Join(acpDir, "antigravity-oauth-token"))
		legacyPath := regularFile(filepath.Join(acpDir, "acp_token.json"))
		if tokenPath == "" && legacyPath == "" {
			continue
		}
		cacheName := ""
		if !claimedCaches["antigravity"] {
			cacheName = "antigravity"
			claimedCaches["antigravity"] = true
		}
		email := antigravityTokenEmail(tokenPath)
		if email == "" {
			email = antigravityCacheEmail(home, cacheName)
		}
		accounts = append(accounts, antigravityAccount{
			instanceID: entry.Name(),
			email:      email,
			tokenPath:  tokenPath,
			legacyPath: legacyPath,
			cacheName:  cacheName,
		})
	}

	sort.SliceStable(accounts, func(i, j int) bool {
		if (accounts[i].instanceID == "antigravity") != (accounts[j].instanceID == "antigravity") {
			return accounts[i].instanceID == "antigravity"
		}
		return accounts[i].instanceID < accounts[j].instanceID
	})
	return accounts
}

// antigravitySavedAccessToken returns the access token stored in T3's
// antigravity-oauth-token file while it is still valid. The file is also
// handed to the agy CLI, but the CLI's quota call takes most of a refresh
// while the direct quota API answers in about a second with this token.
func antigravitySavedAccessToken(path string, now time.Time) string {
	var stored struct {
		Token struct {
			AccessToken string `json:"access_token"`
			Expiry      string `json:"expiry"`
		} `json:"token"`
	}
	if readJSON(path, &stored) != nil || stored.Token.AccessToken == "" {
		return ""
	}
	expiry, err := time.Parse(time.RFC3339Nano, stored.Token.Expiry)
	if err != nil || !now.Add(time.Minute).Before(expiry) {
		return ""
	}
	return stored.Token.AccessToken
}

var antigravityTempCleanupOnce sync.Once

func cleanupStaleAntigravityTempDirs(tempDir string, now time.Time) {
	entries, err := os.ReadDir(tempDir)
	if err != nil {
		return
	}
	cutoff := now.Add(-time.Hour)
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "usage-tray-agy-") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.RemoveAll(filepath.Join(tempDir, entry.Name()))
		}
	}
}

func persistRefreshedAntigravityToken(tokenPath, tempTokenPath string, original []byte) {
	updated, err := os.ReadFile(tempTokenPath)
	if err != nil || len(updated) == 0 || bytes.Equal(updated, original) || !json.Valid(updated) {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(tokenPath), ".antigravity-oauth-token-*.tmp")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return
	}
	_, writeErr := tmp.Write(updated)
	closeErr := tmp.Close()
	if writeErr == nil && closeErr == nil {
		_ = os.Rename(tmpName, tokenPath)
	}
}

func antigravityCLI(tokenPath string) (quotas, error) {
	antigravityTempCleanupOnce.Do(func() {
		cleanupStaleAntigravityTempDirs(os.TempDir(), time.Now())
	})
	binary := os.Getenv("ANTIGRAVITY_USAGE_BIN")
	if binary == "" {
		binary = "agy"
	}
	bin, err := exec.LookPath(binary)
	if err != nil {
		return nil, errors.New("Antigravity usage CLI unavailable")
	}
	token, err := os.ReadFile(tokenPath)
	if err != nil {
		return nil, errors.New("Antigravity sign-in unavailable")
	}
	// Match the CLI's isolated file layout so a desktop or keyring login
	// cannot override the selected T3 account.
	home, err := os.MkdirTemp("", "usage-tray-agy-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(home)
	dir := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	tempTokenPath := filepath.Join(dir, "antigravity-oauth-token")
	if err := os.WriteFile(tempTokenPath, token, 0600); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "usage", "--json")
	cmd.WaitDelay = 2 * time.Second
	hideCommandWindow(cmd)
	cmd.Dir = home
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(key) {
		case "GEMINI_HOME", "GEMINI_API_KEY", "GOOGLE_API_KEY", "GOOGLE_APPLICATION_CREDENTIALS",
			"GOOGLE_CLOUD_PROJECT", "GOOGLE_CLOUD_LOCATION", "GOOGLE_CLOUD_QUOTA_PROJECT",
			"GOOGLE_GENAI_USE_VERTEXAI", "GCLOUD_PROJECT", "CLOUDSDK_CORE_PROJECT",
			"AGY_ADC_AUTH", "AGY_ACP_CCPA_PROJECT", "AGY_ACP_ENABLE_OAUTH":
			continue
		}
		cmd.Env = append(cmd.Env, entry)
	}
	cmd.Env = append(cmd.Env, "HOME="+home, "USERPROFILE="+home,
		"AGY_ACP_FORCE_FILE_STORAGE=1", "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1",
		"AGY_CLI_DISABLE_AUTO_UPDATE=true", "SSH_CONNECTION=127.0.0.1 0 127.0.0.1 0",
		// This short-lived quota check benefits more from a smaller heap
		// than from using all the CPU cores available to the CLI.
		"GOMAXPROCS=2", "GOGC=35", "GOMEMLIMIT=80MiB")
	result, runErr := runAntigravityUsage(cmd, cancel)
	persistRefreshedAntigravityToken(tokenPath, tempTokenPath, token)
	return result, runErr
}

// antigravityCLIDirect runs `agy usage` with the user's own environment and
// login (keyring or file storage), for systems with no T3 Antigravity
// sign-in. It is only consulted when no T3 token files exist, so a keyring
// login never overrides a selected T3 account.
func antigravityCLIDirect() (quotas, error) {
	binary := os.Getenv("ANTIGRAVITY_USAGE_BIN")
	if binary == "" {
		binary = "agy"
	}
	bin, err := exec.LookPath(binary)
	if err != nil {
		return nil, errors.New("Antigravity usage CLI unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "usage", "--json")
	cmd.WaitDelay = 2 * time.Second
	hideCommandWindow(cmd)
	// Keep the short-lived child bounded like the isolated-T3 path; the
	// user's login (keyring/file) is untouched by these variables.
	cmd.Env = append(os.Environ(),
		"AGY_CLI_DISABLE_AUTO_UPDATE=true",
		"GOMAXPROCS=2", "GOGC=35", "GOMEMLIMIT=80MiB")
	return runAntigravityUsage(cmd, cancel)
}

func runAntigravityUsage(cmd *exec.Cmd, cancel context.CancelFunc) (quotas, error) {
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	const outputLimit = 256 * 1024
	output, readErr := io.ReadAll(io.LimitReader(stdout, outputLimit+1))
	if readErr != nil || len(output) > outputLimit {
		cancel()
		_ = cmd.Wait()
		return nil, errors.New("Antigravity usage response unavailable")
	}
	if err := cmd.Wait(); err != nil {
		return nil, errors.New("Antigravity usage command failed")
	}
	return parseAntigravityUsage(output)
}

func parseAntigravityUsage(output []byte) (quotas, error) {
	var response struct {
		Status  string
		Command struct {
			Name string
			Data struct {
				Groups []struct {
					Name    string
					Buckets []struct {
						ID, Name, Window  string
						RemainingFraction *float64 `json:"remaining_fraction"`
						ResetTime         string   `json:"reset_time"`
					}
				}
			}
		}
	}
	if json.Unmarshal(output, &response) != nil || response.Status != "SUCCESS" || response.Command.Name != "usage" {
		return nil, errors.New("Antigravity usage response unavailable")
	}
	out := quotas{}
	for _, group := range response.Command.Data.Groups {
		for _, bucket := range group.Buckets {
			if bucket.ID != "" && bucket.RemainingFraction != nil {
				addAntigravityQuota(out, bucket.ID, group.Name, bucket.Name, bucket.Window, bucket.ResetTime, *bucket.RemainingFraction)
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("Antigravity limits unavailable")
	}
	return out, nil
}

func addAntigravityQuota(out quotas, id, group, label, window, resetTime string, remaining float64) {
	switch {
	case strings.HasPrefix(id, "gemini-argon-"):
		group = "Gemini Argon"
	case strings.HasPrefix(id, "gemini-"):
		group = "Gemini"
	case strings.HasPrefix(id, "3p-"):
		group = "Claude & GPT"
	case group == "":
		group = id
	}
	if label == "" {
		label = "Quota"
	}
	var length time.Duration
	switch window {
	case "weekly":
		label, length = "Weekly", week
	case "5h":
		label, length = "5h", 5*time.Hour
	}
	reset, _ := time.Parse(time.RFC3339, resetTime)
	if !reset.IsZero() && reset.Unix() <= 0 {
		reset = time.Time{}
	}
	key := "Antigravity/" + group + "/" + label
	q := quota{Left: limit(100 * remaining), Reset: reset, Length: length}
	if previous, ok := out[key]; !ok || q.Left < previous.Left ||
		(q.Left == previous.Left && !q.Reset.IsZero() && (previous.Reset.IsZero() || q.Reset.Before(previous.Reset))) {
		out[key] = q
	}
}

// The daily host serves the live windows (its weekly reset matches T3 Code
// and the agy CLI); the plain host can lag a full window behind, so its
// buckets only fill gaps the daily host does not report.
func mergeAntigravityHosts(primary, fallback quotas) quotas {
	out := make(quotas, len(primary)+len(fallback))
	for key, value := range primary {
		out[key] = value
	}
	for key, value := range fallback {
		if _, ok := out[key]; !ok {
			out[key] = value
		}
	}
	return out
}
