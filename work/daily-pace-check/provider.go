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
	"syscall"
	"time"
)

type quota struct {
	Left   float64
	Reset  time.Time
	Length time.Duration
	Plan   *pacePlan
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

var client = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func api(method, address, auth, content, agent string, body io.Reader, out any) error {
	req, err := http.NewRequest(method, address, body)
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
func codex() (quotas, error) {
	path, err := exec.LookPath("codex.exe")
	if err != nil {
		// The Windows sign-in environment may not have the CLI directory on PATH yet.
		installed := filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "OpenAI", "Codex", "bin", "codex.exe")
		if info, statErr := os.Stat(installed); statErr == nil && !info.IsDir() {
			path, err = installed, nil
		}
	}
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "app-server")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	defer func() { in.Close(); cmd.Process.Kill(); cmd.Wait() }()
	for _, message := range []string{
		"{\"id\":1,\"method\":\"initialize\",\"params\":{\"clientInfo\":{\"name\":\"usage_tray\",\"title\":\"Usage Tray\",\"version\":\"2.0\"}}}",
		"{\"method\":\"initialized\",\"params\":{}}",
		"{\"id\":2,\"method\":\"account/rateLimits/read\"}",
	} {
		if _, err = fmt.Fprintln(in, message); err != nil {
			return nil, err
		}
	}
	type window struct {
		UsedPercent        *float64
		ResetsAt           int64
		WindowDurationMins int
	}
	scan := bufio.NewScanner(out)
	scan.Buffer(make([]byte, 8192), 1<<20)
	for scan.Scan() {
		var m struct {
			ID     int
			Result struct {
				RateLimits struct{ Primary, Secondary window }
			}
		}
		if json.Unmarshal(scan.Bytes(), &m) != nil || m.ID != 2 {
			continue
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
			return result, nil
		}
		break
	}
	return nil, errors.New("Codex limits unavailable")
}
func openCode() (quotas, error) {
	key := os.Getenv("OPENCODE_API_KEY")
	if key == "" {
		var auth map[string]struct{ Key string }
		_ = readJSON(filepath.Join(os.Getenv("USERPROFILE"), ".local", "share", "opencode", "auth.json"), &auth)
		key = auth["opencode-go"].Key
	}
	if key == "" {
		return nil, errors.New("OpenCode Go key unavailable")
	}
	var raw struct {
		Usage map[string]struct {
			Percent  *float64
			ResetsAt string
		}
	}
	if err := api("GET", "https://opencode.ai/zen/go/v1/usage", key, "", "", nil, &raw); err != nil {
		return nil, err
	}
	result := quotas{}
	for k, w := range raw.Usage {
		if w.Percent == nil {
			continue
		}
		reset, _ := time.Parse(time.RFC3339, w.ResetsAt)
		var duration time.Duration
		var period string
		switch k {
		case "rolling":
			period = "5h"
			duration = 5 * time.Hour
		case "weekly":
			period = "Weekly"
			duration = week
		case "monthly":
			period = "Monthly"
			if !reset.IsZero() {
				r := reset.UTC()
				first := time.Date(r.Year(), r.Month(), 1, r.Hour(), r.Minute(), r.Second(), r.Nanosecond(), r.Location()).AddDate(0, -1, 0)
				day := min(r.Day(), time.Date(first.Year(), first.Month()+1, 0, 0, 0, 0, 0, first.Location()).Day())
				duration = r.Sub(first.AddDate(0, 0, day-1))
			}
		default:
			continue
		}
		result["OpenCode Go/"+period] = quota{Left: limit(100 - *w.Percent), Reset: reset, Length: duration}
	}
	if len(result) == 0 {
		return nil, errors.New("OpenCode Go limits unavailable")
	}
	return result, nil
}
func antigravity() (quotas, error) {
	files, _ := filepath.Glob(filepath.Join(os.Getenv("USERPROFILE"), ".t3", "userdata", "providers", "antigravity", "*", "antigravity-acp", "acp_token.json"))
	var latest string
	var modified time.Time
	for _, f := range files {
		if info, e := os.Stat(f); e == nil && info.ModTime().After(modified) {
			latest, modified = f, info.ModTime()
		}
	}
	if latest == "" {
		return nil, errors.New("Antigravity sign-in unavailable")
	}
	var rawAuth map[string]json.RawMessage
	if err := readJSON(latest, &rawAuth); err != nil {
		return nil, err
	}
	auth := make(map[string]string)
	for _, key := range []string{"client_id", "client_secret", "refresh_token", "project_id"} {
		var value string
		if json.Unmarshal(rawAuth[key], &value) == nil {
			auth[key] = value
		}
	}
	vals := url.Values{"grant_type": {"refresh_token"}}
	for _, key := range []string{"client_id", "client_secret", "refresh_token"} {
		if auth[key] == "" {
			return nil, errors.New("Antigravity sign-in incomplete")
		}
		vals.Set(key, auth[key])
	}
	var token struct {
		AccessToken string `json:"access_token"`
	}
	if err := api("POST", "https://oauth2.googleapis.com/token", "", "application/x-www-form-urlencoded", "", strings.NewReader(vals.Encode()), &token); err != nil {
		return nil, err
	}
	body := map[string]string{}
	if project := auth["project_id"]; project != "" {
		body["project"] = project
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
	result := quotas{}
	for _, host := range []string{"daily-cloudcode-pa.googleapis.com", "cloudcode-pa.googleapis.com"} {
		var response struct {
			Groups  []group
			Buckets []bucket
		}
		if api("POST", "https://"+host+"/v1internal:retrieveUserQuotaSummary", token.AccessToken, "application/json", "antigravity/hub/2.26.0 (aidev_client; os_type=win32; arch=x64; cl=963137146)", bytes.NewReader(payload), &response) != nil {
			continue
		}
		groups := append(response.Groups, group{Buckets: response.Buckets})
		for _, g := range groups {
			for _, b := range g.Buckets {
				if b.Disabled || b.RemainingFraction == nil || b.BucketID == "" {
					continue
				}
				name := g.DisplayName
				switch {
				case strings.HasPrefix(b.BucketID, "gemini-argon-"):
					name = "Gemini Argon"
				case strings.HasPrefix(b.BucketID, "gemini-"):
					name = "Gemini"
				case strings.HasPrefix(b.BucketID, "3p-"):
					name = "Claude & GPT"
				case name == "":
					name = b.BucketID
				}
				period := b.DisplayName
				if period == "" {
					period = "Quota"
				}
				var length time.Duration
				switch b.Window {
				case "weekly":
					period = "Weekly"
					length = week
				case "5h":
					period = "5h"
					length = 5 * time.Hour
				}
				reset, _ := time.Parse(time.RFC3339, b.ResetTime)
				q := quota{Left: limit(100 * *b.RemainingFraction), Reset: reset, Length: length}
				key := "Antigravity/" + name + "/" + period
				if prev, ok := result[key]; !ok || q.Left < prev.Left || (q.Left == prev.Left && q.Reset.Before(prev.Reset)) {
					result[key] = q
				}
			}
		}
	}
	if len(result) == 0 {
		return nil, errors.New("Antigravity limits unavailable")
	}
	return result, nil
}
func extras(data quotas) []string {
	var keys []string
	for k := range data {
		if strings.HasPrefix(k, "Antigravity/") && k != "Antigravity/Gemini/5h" && k != "Antigravity/Gemini/Weekly" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

var holidays = map[int][]string{2026: {"0101-0103", "0215-0223", "0404-0406", "0501-0505", "0619-0621", "0925-0927", "1001-1007"}, 2027: {"0101-0103", "0205-0213", "0403-0405", "0501-0505", "0609-0609", "0915-0915", "1001-1007"}}

func day(d time.Time) string {
	if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
		return "Off-peak"
	}
	intervals, ok := holidays[d.Year()]
	if !ok {
		return "Unverified"
	}
	for _, r := range intervals {
		if s := d.Format("0102"); s >= r[:4] && s <= r[5:] {
			return "Off-peak"
		}
	}
	return "Weekday"
}
func deep(now time.Time) (string, string, time.Time) {
	now = now.UTC()
	start := now.Truncate(24 * time.Hour)
	period := "Off-peak"
	h := now.Hour()
	if h >= 1 && h < 4 || h >= 6 && h < 10 {
		switch day(start) {
		case "Weekday":
			period = "Peak"
		case "Unverified":
			period = "Unverified"
		}
	}
	for i := 0; i < 14; i++ {
		d := start.AddDate(0, 0, i)
		s := day(d)
		if s == "Unverified" {
			break
		}
		if s != "Weekday" {
			continue
		}
		for _, hr := range []int{1, 4, 6, 10} {
			if next := d.Add(time.Duration(hr) * time.Hour); next.After(now) {
				upcoming := "Off-peak"
				if hr == 1 || hr == 6 {
					upcoming = "Peak"
				}
				return period, upcoming, next
			}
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
