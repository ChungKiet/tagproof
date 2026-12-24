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
| canvas | `#EFEFEA` + 1px dot grid every 16px | `#08080A` + dot grid | page background |
| panel / sunken | `#FFFFFF` / `#F6F6F2` | `#0F0F11` / `#0B0B0D` | panels, table heads, code |
| ink / 2 / 3 | `#0C0C0D` / `#55555C` / `#8B8B91` | `#F0F0EB` / `#A2A2A8` / `#66666D` | text, labels |
| line / dash | `#E0E0DA` / `#D3D3CC` | `#1E1E22` / `#29292E` | panel borders / inner separators (dashed) |
| red | `#E0361A` | `#FF5A36` | errors, BLOCKED (solid fill on the gate pill) |
| amber | `#C27400` | `#FFB224` | warnings |
| green | `#12884C` | `#3DDC84` | pass, fixed |
| signal (lime) | `#D4FF3A` on `#0C0C0D` text | same | primary button, active nav marker, focus ring, selection |
| hit | `#BDBDB6` | `#3A3A41` | captured hits in charts |
| accent | `#2B4BE0` | `#8FA4FF` | links, deploy markers |

## Type

- **Departure Mono** (pixel, OFL) for everything that is a reading off the instrument: eyebrows, table heads, tags, pills, legends, counters and hero numbers. Sizes are multiples of 11px (11, 22, 33, 44) so the pixels stay crisp.
- **Inter** for sentences and titles. Page title 30px/600, tracking -0.03em. Panel titles 14px/600.
- **JetBrains Mono** 12px for data: ids, URLs, event names, timestamps, YAML.
- Eyebrows can be bracketed: `[ TRACKING QA · SELF-HOSTED ]`.

## Shape

- Radius 3px (2px on pills and tags). Hairline borders, no shadows.
- Corner ticks (10px L-marks on all four corners) frame the panels that carry the verdict: the deadband chart, the problem matrix and the tracking gate.
- Severity rules on banners and finding cards are dashed (6px on, 3px off), like a strip-chart trace.

## Signature components

- **Deadband chart** (project page, sign-in page): one column per completed scan. Dots above the dotted baseline are hits captured, dots below are problems (red errors first, then amber warnings). The busiest scan fills its side; the unit (`▪ = 3 hits`, `▪ = 2 findings`) is printed in the left gutter. Deploy scans get a dashed accent line with the ref. Each column links to its scan.
- **Gate checklist** (scan page): each release check shows `PASS`, `n FAIL` or `n WARN`, and a row of 9px squares, one per finding (capped at 30, then `+n`).
- **Problem matrix** (scan page): journeys × tools. Failing cells hold a cluster of 7px squares (one per error, max 16) and `Δ n`; the failing area is outlined with a dashed red border over a red dot pattern.
- **KPI band** (projects page): four cells with 44px pixel numbers; a cell whose number is bad gets a red top rule.
- **History strip** (projects table): two pixel rows per scan, result on the bottom, hits on top.
- **Gate pill**: square marker, pixel caps. BLOCKED is a solid red block with a blinking marker; PASSING is a green outline on a green tint.

## Layout

- 76px icon rail: logo, stops with pixel captions, a lime bar marks the active stop; theme toggle and sign-out at the bottom.
- Header: eyebrow breadcrumb, title, mono meta line separated by `/`, and on the right the verdict (gate pill + hero number) and actions, the primary one in lime.
- Work area: three columns on the scan page (runs and change log | matrix and findings | gate and details), two on the others.

## Voice

Short, factual, engineer-to-engineer: "68 new problems since #4", "Meta Pixel sent Purchase twice, no event_id", "blocked by consent · 16 findings". No exclamation marks, no emojis.
