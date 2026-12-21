# AI Usage Tray

Build from this directory with Go 1.22 or newer.

## Linux

Use a desktop with a StatusNotifierItem tray and a D-Bus session. KDE Plasma supports this directly. On GNOME, enable an AppIndicator extension if your desktop does not already provide one. The graphical widget uses Python 3 with Tk (the `python3-tkinter` package on Fedora) and an X11 display. KDE Wayland sessions can use XWayland.

```sh
go build -trimpath -ldflags="-s -w" -o usage-tray .
./usage-tray
```

Click the floating button for the dashboard, hover over it for the compact preview, or drag it to move it. Click outside the dashboard or press Escape to dismiss it. Press F5 to refresh, or right-click the launcher to open its menu. On Wayland, the floating button uses XWayland for positioning. The system tray menu also provides **Open dashboard**, **Monthly tokens**, **Provider health**, and **Compact preview**, plus textual usage details. Configure low-quota, over-pace, and provider-failure notifications from the **Alerts** submenu. Alerts are deduplicated by quota reset, pace day, or provider failure streak, with a 15-minute per-provider cooldown on failure alerts. Provider-failure alerts additionally require three consecutive failed checks (each check retries once first — including an in-session retry for transient Codex rate-limit errors, keeping the warm app-server alive), and show the underlying provider error plus the consecutive-failure count; the count is also recorded in the local provider health state.

The **Tokens** dashboard view shows the current month's token totals by provider and model, always covering the month from its first day through today using T3's local `usage-summary-cache-v1.json` as baseline, backfilling any earlier days missing from a rolling-window cache, and scanning local provider records for activity newer than that cache — Codex session logs (`~/.codex/sessions` or `$CODEX_HOME/sessions`), OpenCode's local DB, T3 Antigravity turn records, and standalone `agy` CLI conversation databases (`~/.gemini/antigravity-cli/conversations`) — whenever the view is opened, every few seconds while the dashboard is open, and on every refresh. Refreshing tokens therefore does not require opening T3's Tokens page first (only building the initial T3 cache once). Its cache-hit figure is live instead: the trailing 24 hours pooled across providers from OpenCode's local DB, Codex session logs, and T3 Antigravity turns (falling back to the monthly breakdown when no recent turns exist), and the dashboard/hover strips show the same live figure. The < and > buttons in the Tokens header browse earlier months (> is disabled on the current month). The **Health** dashboard view reports each provider's latest source, last attempt, last success, next attempt, and latest error. In the 10 minutes before a DeepSeek transition, the icon changes color and a floating pill counts down in seconds. The pill briefly confirms the new period after the switch. The menu includes **Refresh usage** and **Quit**. Codex and OpenCode Go refresh every minute on Linux. Antigravity refreshes every five minutes. Manual refresh checks all three immediately, reusing a warm `codex app-server` process and pooled HTTP keep-alive connections.

The tray reads Codex from the signed-in `codex` CLI on `PATH`, OpenCode Go from `OPENCODE_API_KEY`, a private file pointed to by `OPENCODE_GO_KEY_FILE`, or `${XDG_DATA_HOME:-$HOME/.local/share}/opencode/auth.json`. For Antigravity, it reads quota directly from the Antigravity API while the most recently updated T3 sign-in under `~/.t3/userdata/providers/antigravity` holds a valid access token, and otherwise runs `agy usage --json` (CLI 1.5.22 or newer) with that sign-in. With no T3 sign-in at all, it instead runs `agy usage --json` with your own `agy` login (keyring or file storage), and monthly Antigravity tokens are then scanned from the standalone CLI conversation databases. Set `ANTIGRAVITY_USAGE_BIN` to use a specific CLI binary. Direct checks run independently of the T3 app. If a direct usage check fails or credentials are unavailable, the tray can read signed-in OpenCode Go and Antigravity quota snapshots from T3’s local cache. It shows when T3 last checked each snapshot. T3 refreshes that snapshot. Run `./usage-tray --check-providers` to see which providers currently return quota data.

## Windows

```powershell
go build -trimpath -ldflags="-s -w -H windowsgui" -o UsageTray.exe .
```

The Windows executable uses the floating widget and dashboard. Right-click the
floating button to open **Monthly tokens**, inspect **Provider health**, or
configure **Alerts**.
