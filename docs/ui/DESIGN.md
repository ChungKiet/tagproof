# TagProof: design system ("station signs")

TagProof follows a shopper through a shop and says at which step a tool was told nothing. A railway has solved that picture: a line, its stops, and a mark at the stop where the train does not call. The interface takes its look from there and from nowhere else: enamel signs, the line diagram above a train door, the printed timetable.

Where it comes from: [research.md](research.md). Styles: `server/internal/api/web/static/app.css` (tokens, tables, forms, charts), `workspace.css` (sign, lines and the parts below), `motion.css` (movement). Reports that leave the service (audit, one page, scan, crawl, container) share `src/look.ts`; the reconciliation report has the same colours in `server/internal/reconreport/template.go`.

## Principles

1. **The answer is a sentence on the sign.** "2 projects need you", "Scan #1 found 18 problems in 3 of 3 journeys". It is the largest text of the page.
2. **The line diagram is data, never decoration.** Without data there is no diagram.
3. **Not checked is drawn as not checked.** A broken line to an open stop. It never looks like a pass.
4. **A state is a mark and a word.** Colour alone says nothing.
5. **Rules, not boxes.** A 2 px rule opens a section, a 1 px rule parts two rows. Nothing sits in a card.
6. **Each reader gets their own first page.** See below.

## Who sees what first

| Reader | First page |
|---|---|
| Visitor without an account | One address field on the sign, below it a real example of what comes back |
| Viewer (a client) | Their shops in plain words: what is wrong, when it was checked. No table of codes, no setting up |
| Analyst, owner | "Needs you": what broke, what stopped, what was given to them, each with one link. Then all projects |
| Whoever runs the server | Trouble with the server stands above everything else |
| Who gets a report | The verdict, what to fix first, what was not checked, then the lines |
| On a phone | The same, the navigation under the thumb, the lines running down |

## Colour

| Token | Light | Dark | Use |
|---|---|---|---|
| canvas / sunken | `#FFFFFF` / `#F1F3F6` | `#11151B` / `#191F28` | page / quotes, instructions, notices |
| ink / 2 / 3 | `#14181F` `#4A5260` `#5B6472` | `#EEF1F5` `#B4BCC8` `#9AA3B1` | text |
| line / edge | `#D5DAE1` / `#7C8695` | `#2B333F` / `#66717F` | rules / borders of fields |
| sign | `#0B3A82` | `#0D3578` | the head of every page, white text |
| go, route, accent | `#0B3A82` | `#9DBDFF` | buttons, lines, links |
| red, amber, green | `#C4260F` `#8A5200` `#0B6B3A` | `#FF8069` `#F0B34A` `#6CCB91` | missing or wrong, needs a look, passed |

Blue is the only colour that is not a state.

## Type

**Overpass**, drawn after the letters on road signs, for everything. **Overpass Mono** only for what is typed or copied: code, YAML, addresses of the API. Nothing is smaller than 14 px on a computer (12 px for a device name above a line on a phone). Sentence case, no small capitals above a title. Reports carry no font files and fall back to the system's.

## Shape

4 px corners on what can be pressed or typed into, none elsewhere. No shadows, no gradients, no pills. Icons only where there is no room for a word: the bar on a phone, the theme.

## Parts

- **Sign** (`.rail`, `.head`): navigation, where you are, the answer (`.say`), at most three facts, the actions.
- **Lines** (`.lines`): a tool on a device is a line, a step is a stop. Two devices with the same result share a line, so a second line always means a difference. A step that is not required is passed without a stop. More than eight stops, or a phone: the lines run down.
- **To do** (`.todos`): what, why, kind, one link.
- **Shops** (`.shops`): name, reason in words, last check, state.
- **State** (`.gate-pill`): the mark of the diagram and its word.
- **Latest scans** (`.strip`): one bar each, oldest first.
- **Problem group** (`.pg`), **finding** (`.fcard`): one line each; it unfolds to the proof and the repair.
- **Folded section** (`details.fold`, `.more`): what is set up once or read rarely.
- **Progress of an audit** (`.parts`): the same line, running down, with the current stop blinking.

## Movement

All of it is in `motion.css` and inside `prefers-reduced-motion: no-preference`. A line is drawn from stop to stop when a result has just come in, once. The current stop blinks. A part that opens unfolds. The bar of a running check moves. Pages, lists and numbers do not arrive, rise or count up.

## Voice

Short and factual: "20 new problems since 27 Dec", "The orders cannot be loaded any more". No exclamation marks. Commas between facts, not dots.

## What this must not turn into

A test for every change: would this part look the same in any other product? If so, it is not finished. In particular: rows of number tiles, cards in cards, words in coloured capsules, a coloured bar at the left of a box, a marked word in a title, everything fading in, a decorative icon beside every heading, invented figures.

## Checks

`node scripts/test-access-ui.mjs` opens every page at 1280, 640 and 360 px, light and dark: width, reach by keyboard, visible focus, and WCAG AA rules of axe-core. `node scripts/test-audit-ui.mjs` walks the public pages and the way the lines run.
