# Polish log

Round 1 — all three directions rendered at 760px with `html_preview`.

| Direction | Worst three findings | Fix |
| --- | --- | --- |
| A — Refined columns | Reset text wrapped to two lines and crossed the section divider; "Claude & GPT · Weekly" wrapped into the footer rule; column content too tall for 352px section. | Shortened reset to date + time, `white-space:nowrap` at 18px, section 362px, lower labels 20px on a wider grid column. |
| B — Ledger rows | "Claude & GPT · Weekly" wrapped and collided with the footer rule. | Lower labels 20px on a 240px grid column with `white-space:nowrap`. |
| C — Triage stack | Side tiles overflowed the section; horizontal divider cut through the OpenCode Go reset line; lower "Codex" row overlapped the hero area. | Section height 460px → 500px, smaller hero/tile numerals and tighter spacing, nowrap resets. |

Round 2 — re-rendered all three: no wrapping, no overlapping rules, no console
errors. The hero in C has intentional empty space below its reset line; it reads as
a dedicated card and was kept.

User asked for another hand ("other ideas, use ui skills for redesign"). Ran
`impeccable concept-seed` (operate mode), confirmed product truth in PRODUCT.md,
and authored three new directions: D meter typography, E daily budget first,
F vertical gauges.

Round 3 — first render of D/E/F:

| Direction | Worst three findings | Fix |
| --- | --- | --- |
| D — Meter typography | Ink numerals unreadable on blue and green fills; Gemini's `%` too muted. | Set the numeral and its percent sign to the dark paper color inside every fill. |
| E — Daily budget first | "25.5 % left today" overran the column edge; reset lines wrapped awkwardly. | Percent sign joined the numeral, "left today" moved to its own line, reset copy 18px. |
| F — Vertical gauges | Numerals invisible on filled gauges; short Gemini gauge put its number at the fill foot. | Dark paper numerals on every fill; `max(4px, …)` keeps the numeral inside the gauge. |

Round 4 — re-rendered D/E/F: fills, numerals, rules and columns all clean; no
console errors. E's reset lines still break before AM at the narrow column width,
which is acceptable: the date and time stay legible.

Second reroll ("Another reroll"). New hand from concept-seed: G type as gauge,
H comparison matrix, I split-flap digits.

Round 5 — first render of G/H/I:

| Direction | Worst three findings | Fix |
| --- | --- | --- |
| G — Type as gauge | Large dead space under the mono readouts; Gemini reset wrapped before AM. | Section 362px → 280px; mono 16px with `white-space:nowrap`. |
| H — Comparison matrix | None material. | Kept. |
| I — Split-flap digits | Dead space under details; pace lamp read as an empty grey rule. | Section 362px → 300px; lamp filled blue/green to carry pace. |

Round 6 — re-rendered G/H/I: no wrapping, no overlap, no console errors.

User locked H for the priority section and asked for low-priority section ideas.
H was implemented in `outputs/usage-go/widget.go` as `paintPriorityMatrix`.

Round 7 — first render of the bottom-section ideas J/K/L, each with H applied:

| Direction | Worst three findings | Fix |
| --- | --- | --- |
| J — Flat limit table | First column too narrow: "OpenCode Go Weekly" and "Antigravity Gemini 5h" wrapped mid-label. | Column widths 240/290/130, mini bar 210px, shortened "Gemini 5h". |
| K — Time-scale split | "Claude & GPT 5h" was misfiled under longer windows. | Moved to the 5h strip; grid changed to 2 columns. |
| L — Reset ordered | None material. | Kept. |

Round 8 — re-rendered J/K/L: labels, bars, rules and footer all clean; no
console errors.

User locked L for the lower section. Implemented in `paintOthers`: rows are built
from `otherGroups`, sorted by reset, split into "Next resets today" and "Later",
and rendered as clock / name / meter / percentage. The OpenCode Go Weekly pace
sub-line is gone in this layout, satisfying the original removal request.
