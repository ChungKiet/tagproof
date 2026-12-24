# TagProof console — design system

TagProof is a release gate for marketing tracking. It drives real browsers through shop journeys, captures what GA4, Meta Pixel, TikTok Pixel and Google Ads received, and decides PASS or BLOCKED against a tracking plan. The UI should feel like an evaluation console that an engineer trusts before a release, not a marketing dashboard.

## Mood

Precise, editorial, calm until something is wrong. Paper-white surfaces, ink text, thin dashed grid lines, monospace metadata, and a single signal red that only appears where something blocks a release. One strong verdict per screen ("GATE · BLOCKED", "Δ +68 new problems"), the rest is quiet and dense.

## Color

- Canvas `#F2F1EC` (warm grey paper). Panels `#FFFFFF`. Sunken areas (code, matrix cells) `#F7F6F2`.
- Ink `#17171A`, secondary `#5E5E66`, tertiary/labels `#8C8C94`.
- Lines: solid hairline `#E4E2DC`; grid and separators inside panels are dashed `#D9D6CE`.
- Signal red `#C8321F` (blocking errors, BLOCKED gate, destructive button). Soft red tint `#FBEDEA` for the selected blocking row and for the gate pill background.
- Amber `#B26A00` for warnings only. Green `#23824F` for PASS / fixed only.
- Accent for links and focus `#2443D6`, used sparingly.
- Never use gradients, glow, glassmorphism or purple.

## Type

- UI text: Inter 14px/20px, weights 400/500/600.
- Headings: Inter 600, tight tracking (-0.01em). Page title 22px. Section titles 15px.
- Metadata, ids, event names, parameters, URLs, timestamps, counts: JetBrains Mono 12px.
- Eyebrow labels: JetBrains Mono 11px, UPPERCASE, letter-spacing 0.12em, tertiary color (for example `EVALUATIONS / SCAN #5 · DATASET demo-shop · 4 JOURNEYS`).
- Hero numbers (the one verdict number per screen, like `Δ +68` or `66`): JetBrains Mono 40–48px, weight 700, tabular figures.

## Shape and depth

- Radius 6px on panels and inputs, 4px on pills and tags, 999px only on round avatars/markers.
- Panels: 1px solid hairline border, no shadow. The app frame may have one very soft shadow.
- Density: 12px/16px paddings in lists, 20px in panels. Row height 40–44px.

## Layout

- Left icon rail 64px wide: logo mark on top, then vertical stops with a circle icon and a tiny mono caption below (PROJECTS, SCANS, FINDINGS, CRAWL, GTM, SETTINGS), connected by a thin vertical line like a pipeline; the active stop is a filled ink circle.
- Top header inside content: eyebrow breadcrumb in mono, page title, mono meta line, and on the right the verdict block (gate pill + hero number + small caption).
- Three-column work area where it makes sense: left list (runs / journeys), center main analysis, right "gate" checklist panel with the primary action at the bottom.

## Components

- **Gate pill**: soft red tint background, red dot, mono uppercase `GATE · BLOCKED`; green tint `GATE · PASSING`.
- **Status tag** in lists: small mono uppercase tag with 1px border — `CANDIDATE` (ink filled), `BASELINE`, `RUNNING`, `FAILED` (red text, red border), `PASSED` (green).
- **Run list item**: `#47` mono, title, mono sub-line (dataset · author), tag on the right; the selected item has a 3px ink bar on its left edge.
- **Decision / event log**: append-only list, each entry `09:41 · scheduler · blocked` in mono with red for blocked; the newest blocking entry has a red left border and a soft red tint.
- **Matrix**: rows = journeys, columns = vendors (GA4, Meta, TikTok, Google Ads) or devices; cells contain a dot sized by finding count; failing cluster outlined by a dashed red rounded shape with a light red dot pattern inside; dashed grid lines; red labels `Δ 16` under failing dots.
- **Finding card**: white, 1px border, red left rule 3px for errors (amber for warnings); first line mono red caps `CONSENT_VIOLATION × GA4 · IPHONE`; second line a plain sentence; third line red mono hint (the root cause).
- **Gate checklist**: rows `Consent respected ≥ 100%` … value right-aligned in mono with ✓ (green) or ✗ (red); the failing row is tinted red.
- **Primary destructive/blocking action**: full-width red button with icon at the bottom of the gate panel, caption below in tiny mono.
- **Charts**: thin 1.5px lines, dashed threshold line with mono label, small dark tooltip chip (ink background, white mono text).
- **Tables**: column headers in mono uppercase 11px, numbers right-aligned mono, dashed row separators.

## Voice

Short, factual, engineer-to-engineer: "68 new problems since #4", "Meta Pixel sent Purchase twice, no event_id", "blocked by consent · 16 findings". No exclamation marks, no emojis.
