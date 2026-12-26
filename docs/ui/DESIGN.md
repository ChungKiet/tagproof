# TagProof console — design system ("instrument")

TagProof is a release gate for marketing tracking. It drives real browsers through shop journeys, captures what GA4, Meta Pixel, TikTok Pixel and Google Ads received, and decides PASS or BLOCKED against a tracking plan. The UI should read like a measuring instrument an engineer trusts before a release: every mark on screen stands for something that was counted.

References that shaped it (style only, nothing copied): a threat-monitoring "deadband" dot chart, monochrome monitoring dashboards with pixel type and bracketed labels, compliance screens that show one square per control, and dark uptime-monitoring landing pages.

## Principles

1. **Count, don't decorate.** A dot or a square is one hit, one finding, or a stated number of them (the unit is printed next to the chart). No decorative charts, gradients, glow or illustrations.
2. **One verdict per screen.** The gate pill and one hero number (`66`, `Δ +68`) are the loudest things on a page. Everything else is quiet and dense.
3. **Signal colours are reserved.** Red = blocking error, amber = warning, green = pass or fixed. Lime is the action colour and never means status.
4. **Both themes are first-class.** Dark is the instrument at night, light is the same instrument on paper. The sign-in page's left half is always dark.

## Colour

| Token | Light | Dark | Use |
|---|---|---|---|
| canvas | `#E8E6DE` paper + 1px dot grid every 16px | `#08080A` + dot grid | page background |
| panel / sunken | `#FBFAF6` / `#F1EFE8` | `#0F0F11` / `#0B0B0D` | panels, table heads, code |
| ink / 2 / 3 | `#0C0C0D` / `#4F4F55` / `#85847F` | `#F0F0EB` / `#A2A2A8` / `#66666D` | text, labels |
| frame | `#17171A` | `#2E2E34` | panel, header and table-head rules: the instrument casing |
| line / dash | `#D6D3C9` / `#C9C6BB` | `#1E1E22` / `#29292E` | inner rules / inner separators (dashed) |
| red | `#C92F16` | `#FF5A36` | errors. BLOCKED is white on `#B92D16` in both themes |
| amber | `#9A5B00` | `#FFB224` | warnings |
| green | `#0F7441` | `#3DDC84` | pass, fixed |
| signal (lime) | `#D4FF3A` on `#0C0C0D` text | same | primary button, active nav marker, selection |
| hit | `#BDBDB6` | `#3A3A41` | captured hits in charts |
| accent | `#2B4BE0` | `#8FA4FF` | links, deploy markers, focus ring |

## Type

- **Departure Mono** (pixel, OFL) for everything that is a reading off the instrument: eyebrows, table heads, tags, pills, legends, counters and hero numbers. Sizes are multiples of 11px (11, 22, 33, 44) so the pixels stay crisp.
- **Inter** for sentences and titles. Page title 30px/600, tracking -0.03em.
- Panel titles are Inter 15px/600 in sentence case ("All problems", "Real data"); no code-like caps or `///` prefixes, so a marketer reads them as plainly as an engineer.
- Every page answers its question first (verdict sentence, what to fix first, one primary action); detail is collapsed (`More detail`, `Edit the files`). Rule ids appear only as a small grey code under the plain title.
- **JetBrains Mono** 12px for data: ids, URLs, event names, timestamps, YAML.
- Eyebrows can be bracketed: `[ TRACKING QA · SELF-HOSTED ]`.

## Shape

- Square corners everywhere. Panels sit in a 1px `frame` rule (near-black on paper), inner rules stay light and dashed. No shadows.
- Corner ticks (10px L-marks on all four corners) frame the panels that carry the verdict: the deadband chart, the problem matrix and the tracking gate.
- Severity rules on banners and finding cards are dashed (6px on, 3px off), like a strip-chart trace.

## Signature components

- **Readout** (project page): always-dark panel. A 120px pixel number (errors in the last scan), the gate state with its streak, four small readings (hits with delta, warnings, journeys hit, streak length) and the deadband chart underneath.
- **Deadband chart** (project page, sign-in page): one column per completed scan. Dots above the dotted baseline are hits captured, dots below are problems (red errors first, then amber warnings). The busiest scan fills its side; the unit (`▪ = 3 hits`, `▪ = 2 findings`) is printed in the left gutter. Event chips are pinned above the columns with a dashed drop line: `DEPLOY v1.4.2` (accent outline), `BROKE #5` (solid red) and `FIXED #11` (solid green) where the gate flips. A chip that would overlap its neighbour drops to a second row. Each column links to its scan.
- **Gate score + checklist** (scan page): a ring showing how many release checks pass (`0/7`), the verdict pill, then each check with `pass`, `n fail` or `n warn` and a row of 9px squares, one per finding (capped at 30, then `+n`).
- **Problem matrix** (scan page): journeys × tools. Every cell is a block of 24 squares: red per error, amber per warning, the rest tinted red in a failing cell and green in a clean one. The busiest cell fills its block (`▪ = n findings` when a square stands for more than one). The failing area is outlined with a dashed red border.
- **Register** (scan page, when there is a baseline): three big counts (new / still open / fixed, each a link to its tab) over a table of checks: baseline count, this scan's count, and the evidence `▲ new`, `▲ worse · +n`, `= unchanged`, `▼ better · −n`, `▼ fixed`.
- **KPI band** (projects page): four cells with 44px pixel numbers; a cell whose number is bad gets a red top rule.
- **History strip** (projects table): two pixel rows per scan, result on the bottom, hits on top.
- **Gate pill**: square marker, pixel caps. BLOCKED is a solid red block with a blinking marker; PASSING is a green outline on a green tint.

- **Audit box** (projects, audits, public page): one address field and one lime button. It is the first thing on the first page, because typing an address needs no knowledge of plans or journeys.
- **Area strip** (audit result): five cells, one per question the audit answers, each `OK`, `Improve`, `Fix` or `Not checked`. Below it the findings are in order of importance and the first one is open.

## Layout

- 76px icon rail: logo, stops with pixel captions, a lime bar marks the active stop; theme toggle and sign-out at the bottom.
- Header: eyebrow breadcrumb, title, mono meta line separated by `/`, and on the right the verdict (gate pill + hero number) and actions, the primary one in lime.
- Work area: three columns on the scan page (runs and change log | matrix and findings | gate and details), two on the others.

## Voice

Short, factual, engineer-to-engineer: "68 new problems since #4", "Meta Pixel sent Purchase twice, no event_id", "blocked by consent · 16 findings". No exclamation marks, no emojis.
