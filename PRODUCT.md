# Product

<!-- impeccable:product-schema 1 -->

## Users

Developers who keep AI coding tools (Codex, OpenCode Go, Gemini/Antigravity) in use throughout a work session and watch quotas without leaving their current task.

## Product Purpose

A lightweight desktop widget that brings quota windows, daily pace, and reset times into one compact view. Success is a glanceable answer to two questions: can I keep working now, and which provider should I use next.

## Positioning

Reads existing provider sign-ins and local caches directly; no separate account credentials. Shows remaining quota, daily allowance, pace verdict, and reset timing in a small floating dashboard, with alerts and health/token panels alongside it.

## Operating Context

- Floating desktop dashboard about 370 px wide; Windows paints the full dashboard, Linux provides a launcher and system tray.
- Short 5h windows and long weekly/monthly windows coexist; the top section carries the three long-window priorities.
- Refresh about once a minute; readings may come from live checks or T3 snapshots.

## Capabilities and Constraints

- The top priority section must always show all three windows: Codex Weekly, OpenCode Go Monthly, Gemini Weekly.
- For each one, remaining percentage, reset time, pace verdict, and "left today" must remain visible.
- The lower "other limits" list and footer (Tokens / Health / Refresh) stay outside this redesign's scope.
- OpenCode Go Weekly is not a priority window; its pace sub-line has been removed at the user's request.
- Platform: native desktop (Windows GDI dashboard; Linux Tk launcher). The UI is painted from Go code, not a web view.

## Evidence on Hand

- `README.md` — product overview, supported providers, refresh behaviour.
- `outputs/usage-go/widget.go` — the dashboard painter and current layout.
- Supplied screenshot of the current dashboard (values used in all previews): Codex Weekly 94%, 8.3% left today, resets Dec 19 10:02 AM; OpenCode Go Monthly 97%, 1.3% left today, resets Jan 10 10:45 AM; Gemini Weekly 26%, 25.5% left today, resets Dec 13 10:06 AM.

## Product Principles

1. Answer "can I keep working now" before showing detail.
2. Make provider comparison possible without reading fine print.
3. Preserve reset timing; it is the secondary but recurring question.
4. Keep every reading in one glance-sized widget.
