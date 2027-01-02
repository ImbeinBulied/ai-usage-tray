# AI Usage Tray

A lightweight Windows and Linux desktop app for watching AI quota usage without
leaving your current task.

AI Usage Tray brings Codex, OpenCode Go, and Antigravity limits into one compact
dashboard. It shows the remaining quota, reset times, daily pace, and DeepSeek
peak-period transitions in a floating widget and, on Linux, a system tray.

## Dashboard views

Usage — quota windows, daily pace, and reset times:

![AI Usage Tray usage dashboard](work/go-live-expanded.png)

Hover preview — the compact summary shown on launcher hover:

![AI Usage Tray compact preview](work/go-live-hover.png)

Monthly tokens — token totals by provider and model:

![AI Usage Tray monthly tokens](work/go-live-tokens.png)

Model speed — live tokens per second by model:

![AI Usage Tray model speed](work/go-live-tps.png)

Provider health — data sources, attempts, and errors:

![AI Usage Tray provider health](work/go-live-health.png)

## Features

- Shows a small Linux or Windows badge in the dashboard header, so readings
  are tied to the operating system of the machine running the tray.
- Shows quota windows for Codex, OpenCode Go, and Antigravity in one place.
- Shows how much of each long-lived quota remains for today based on daily pace.
- Highlights whether usage is on pace, ahead of pace, or behind pace.
- Displays reset dates and times, including short quota windows.
- Provides a compact hover preview and a draggable floating launcher.
- Supports Light, Dark, and Follow Windows themes on Windows.
- Shows the OpenCode Go DeepSeek schedule. Peak hours are Monday through Friday
  01:00–04:00 and 06:00–10:00 UTC, [including Chinese public holidays](https://github.com/anomalyco/opencode/issues/53071).
- Warns during the final ten minutes before a DeepSeek transition.
- Sends deduplicated low-quota and over-pace alerts, and provider-failure
  alerts only after sustained failures (see [Alerts and provider
  health](#alerts-and-provider-health)).
- Provides a provider health panel with source, timestamps, errors, and retry
  status.
- Shows current-month token totals by provider and model from T3's local usage
  cache plus live local scans (Codex session logs, OpenCode DB, Antigravity
  turn records) for activity newer than the cache, refreshed from the Tokens
  page itself without opening T3's Tokens page.
- Refreshes providers in parallel using a warm `codex app-server`, pooled HTTP
  keep-alive connections, and cached Antigravity OAuth tokens, retrying failed
  checks with backoff.
- Falls back to authenticated T3 quota snapshots for OpenCode Go and
  Antigravity when direct checks are unavailable.
- Supports manual refresh with F5 or the dashboard buttons.

## Supported providers

| Provider | Usage source | Fallback |
| --- | --- | --- |
| Codex | Signed-in `codex app-server` | Last cached reading |
| OpenCode Go | OpenCode usage API | Signed-in T3 quota snapshot |
| Antigravity | Antigravity CLI or direct OAuth check | Signed-in T3 quota snapshot |

The app uses existing provider sign-ins. It does not ask for separate account
credentials.

## Quick start

The application is in [`outputs/usage-go`](outputs/usage-go). Go 1.22 or newer
is required.

### Windows

Build a windowless executable from PowerShell:

```powershell
cd outputs/usage-go
go build -trimpath -ldflags="-s -w -H windowsgui" -o UsageTray.exe .
.\UsageTray.exe
```

`-trimpath -ldflags="-s -w"` strips symbol/DWARF data: the resulting
executable is about a third smaller and loads noticeably faster.

The floating button appears near the bottom-right corner of the desktop. Click
it to open the dashboard, hover it for the compact preview, or drag it to move
it.

### Linux

Linux requires a desktop with StatusNotifierItem tray support, a D-Bus session,
Python 3 with Tk, and an X11 display. KDE Plasma works directly. GNOME users may
need an AppIndicator extension. KDE Wayland sessions can use XWayland.

On Fedora, install the Tk bindings with:

```sh
sudo dnf install python3-tkinter
```

Build and run:

```sh
cd outputs/usage-go
go build -trimpath -ldflags="-s -w" -o usage-tray .
./usage-tray
```

Click the floating button for the dashboard, hover over it for the compact
preview, or use the system tray menu. Click outside the dashboard or press
Escape to dismiss it. Press F5 to refresh.

Open **Monthly tokens** or **Provider health** from the dashboard or system
tray. Configure alerts under **Alerts** in the system tray menu.

## Provider setup

### Codex

Sign in with the Codex CLI and make `codex` available on `PATH`. The app reads
rate limits from Codex's local app-server interface.

### OpenCode Go

Provide the key using any one of these methods:

1. Set `OPENCODE_API_KEY`.
2. Set `OPENCODE_GO_KEY_FILE` to a file containing the key.
3. Keep the existing OpenCode sign-in in `auth.json`.

On Linux, the default OpenCode data directory is
`${XDG_DATA_HOME:-$HOME/.local/share}`. On Windows it is
`%USERPROFILE%\.local\share`.

### Antigravity

Sign in through T3 Code, or with the Antigravity CLI (`agy`) itself. While
T3's saved Antigravity access token is valid, the app reads quota directly
from the Antigravity API; otherwise it runs `agy usage --json` through the
Antigravity CLI. With no T3 sign-in at all, it runs `agy usage --json` with
your own `agy` login (keyring or file storage), and monthly tokens are
scanned from the standalone `agy` CLI conversation databases
(`~/.gemini/antigravity-cli/conversations`) instead of T3's cache/state DB.
Set `ANTIGRAVITY_USAGE_BIN` to use a specific binary.

If the direct check fails, the app can use a signed-in T3 quota snapshot. The
dashboard labels these readings as T3 snapshots and shows when T3 last checked
them.

## Check provider availability

Run the diagnostic check if a provider is missing or stale:

```sh
cd outputs/usage-go
go run . --check-providers
```

You can also pass a file path as a second argument to write the result to that
file.

## Refresh behavior

- Codex and OpenCode Go refresh every minute on Linux.
- Antigravity refreshes every five minutes on Linux.
- The current Windows build refreshes all providers every minute.
- Manual refresh checks every configured provider immediately and rescans
  local records for monthly token totals; opening the Tokens view (or keeping
  the dashboard open) also rescans them every few seconds.
- Codex keeps a warm `codex app-server` process across refreshes. If the
  app-server closes unexpectedly it is restarted and the check retried once.
  Transient rate-limit errors — for example an upstream request that times
  out — are also retried once after a short pause, reusing the same session;
  the underlying error message is retained when a check ultimately fails.
- Failed checks retry with increasing backoff.
- Cached readings remain visible while a provider is temporarily unavailable.

## Alerts and provider health

Alerts are enabled by default. Open them from the right-click menu on Windows or
the system tray menu on Linux.

- Toggle all alerts on or off.
- Choose a low-quota threshold of 5%, 10%, 20%, or 30% remaining.
- Enable or disable over-pace warnings.
- Enable or disable provider connection failure warnings.

Alerts use native desktop notifications. Duplicate alerts are suppressed for the
same quota reset, the same pace day, or the same provider failure streak, with a
15-minute cooldown per provider to prevent notification spam on brief glitches.
Alert preferences and sent-alert state are stored locally.

Provider-failure alerts have an additional sustained-failure requirement: they
fire only after three consecutive failed checks (each check already retries
once internally), so a single transient failure stays silent. The notification
names the provider, shows the underlying error returned by the provider, and
reports how many consecutive checks failed. The consecutive-failure count is
recorded in the local provider health state alongside the latest error.

Select **Health** in the dashboard to inspect all providers. The panel shows
each provider's latest data source, last attempt, last success, next attempt,
and most recent error. Selecting **Usage** returns to the quota dashboard.

## Monthly token usage

Select **Tokens** in the dashboard to see the current calendar month's token
totals for each provider. Each provider section lists its models in descending
token order.

Token totals always cover the whole month so far, from the first day to the
current day (and the whole month for earlier months). T3's local
`usage-summary-cache-v1.json` is used as the baseline for Codex, OpenCode, and
Antigravity; when that cache holds only a rolling window (for example, the
last 7 days), the earlier days are backfilled from local provider records.
The same local records are scanned for activity newer than the cache — Codex
session logs (`~/.codex/sessions` or `$CODEX_HOME/sessions`), OpenCode's local
DB, T3's Antigravity turn records, and standalone `agy` CLI conversation
databases — on startup, on every refresh, when the Tokens view is opened, and
periodically while the dashboard stays open. Refreshing the Tokens page
therefore updates all three providers without opening T3's Tokens page first.
Cached input tokens and reasoning tokens are included in the combined total.
The page shows the last scan time and does not send session contents anywhere. Use the < and > buttons in its header to browse earlier months; > is disabled while viewing the current month.

The cache-hit percentage is the exception to the monthly view: it is live,
pooled over the trailing 24 hours across all providers from local OpenCode,
Codex, and Antigravity turn records, so it moves as you work instead of
tracking the month-to-date average. If no turns were recorded in the last
24 hours, it falls back to the monthly breakdown.

## Local data and privacy

Provider credentials remain in the locations created by Codex, OpenCode, and
T3. The app reads those existing sign-ins and makes requests directly to the
corresponding provider services.

The app stores small local caches and UI state so it can start quickly and show
recent readings when a provider is unavailable.

- Windows stores app data under `%LOCALAPPDATA%\AI Usage Tray`.
- Linux stores app data under `$XDG_CONFIG_HOME/AI Usage Tray`, which defaults
  to `~/.config/AI Usage Tray`.

The cache files contain quota percentages, reset times, display position,
theme preferences, alert settings, and provider health. Monthly token totals are
read from T3's local usage cache. Provider API keys are not copied into the
app's files.

## Project layout

```text
outputs/
  usage-go/              Go application for Windows and Linux
work/
  go-live-*.png          Dashboard screenshots embedded in this README
  go/                    Local Go toolchain (ignored; see go.dev to reinstall)
```

See [`outputs/usage-go/README.md`](outputs/usage-go/README.md) for additional
package-specific build notes.

## Development

Run the Go tests from the application directory:

```sh
cd outputs/usage-go
go test ./...
```

Run the Linux widget tests when Tk and an X11 display are available:

```sh
cd outputs/usage-go
python3 widget_linux_test.py
```

[CI](.github/workflows/ci.yml) runs these checks on Go 1.22 and the latest
stable Go, along with race tests, `go vet`, Linux widget tests under Xvfb, and
Windows cross-builds.

## License

MIT — see [LICENSE](LICENSE).
