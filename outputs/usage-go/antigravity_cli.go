package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func latestAntigravityToken(root, name string) string {
	entries, _ := os.ReadDir(root)
	var latest string
	var modified time.Time
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name(), "antigravity-acp", name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.ModTime().After(modified) {
			latest, modified = path, info.ModTime()
		}
	}
	return latest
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

func antigravityCLI(tokenPath string) (quotas, error) {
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
	if err := os.WriteFile(filepath.Join(dir, "antigravity-oauth-token"), token, 0600); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "usage", "--json")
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
	return runAntigravityUsage(cmd, cancel)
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
	if previous, ok := out[key]; !ok || q.Left < previous.Left || (q.Left == previous.Left && q.Reset.Before(previous.Reset)) {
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
