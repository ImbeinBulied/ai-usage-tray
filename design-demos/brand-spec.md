# Brand / visual source for the priority-section previews

This is an iteration on the shipped AI Usage Tray dashboard, not a new brand. The
visual system is taken from the existing widget (`outputs/usage-go/widget.go`) and
the screenshot supplied with the request:

- Surface `#202222`, border `#505450`, muted text `#b6b9b5`, primary text `#dfe1de`
- Track `#3b3f3d`, white pace tick, Cambria serif for the large percentages
- Provider colors: Codex blue `#8fb8dd`, Gemini purple `#c9a9e8`, OpenCode Go green `#8fd0a8`

The shipped dashboard uses **text labels only** for Codex, OpenCode Go, Gemini and
Antigravity — no logos. The previews keep that convention instead of introducing
unofficial marks. All readings are the exact values from the supplied screenshot;
nothing is invented.

Scope: only the top "Usage limits" (priority) section is under review. The lower
"other limits" list and footer are shown unchanged for context, with the requested
removal of the OpenCode Go Weekly pace sub-line applied in all three previews.
