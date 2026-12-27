# TagProof console: design system ("signal line")

TagProof follows what a website sends to its analytics and advertising tools and says what is broken. The page should answer the reader's question before they look for it: does something need me, what is it, and what do I do. Charcoal and lime are the identity. Everything else is quiet.

References (style only, nothing copied): [research.md](research.md). Styles: `server/internal/api/web/static/app.css` (tokens, tables, forms, charts), `workspace.css` (shell and the parts below), `motion.css` (movement). Exported reports have their own styles and do not change with the console.

## Principles

1. **The answer is the largest thing on the page.** "2 projects need you", "Scan #1 found 18 problems", "Is your tracking working?". One dark panel or one lime mark per screen carries it.
2. **Each role gets its own first page.** See the table below.
3. **A mark stands for something real.** One capsule is one shop or one visit. A dashed outline was not checked, and is never drawn as a pass.
4. **Status colours are reserved.** Red is broken, amber needs a look, green passed. Lime is the brand and the action, never a status.
5. **Movement means something, once.** A result arrives, a line reaches the next step. Only work that is still running keeps moving.

## Who sees what first

| Reader | First page |
|---|---|
| Visitor without an account | One address field, and an example of one visit that plays once |
| Viewer (a client) | Their shops as cards in plain words, then the numbers. No table of codes |
| Analyst, owner | "Needs you": problems given to them, requests from visitors, what broke today. What can wait is counted under it, not shown beside it. Then the numbers and the table |
| Whoever runs the server | Trouble with the server stands above everything else |
| On a phone | The same, with the navigation under the thumb |

## Colour

| Token | Light | Dark | Use |
|---|---|---|---|
| canvas | `#ECEFE8` | `#0F1113` | page |
| panel / sunken | `#FFFFFF` / `#F4F6F1` | `#181B1E` / `#131618` | cards / what lies in a card |
| ink / 2 / 3 | `#121416` / `#484C4A` / `#5A5F5B` | `#F1F3EE` / `#ABB0AC` / `#9EA4A0` | text |
| line / edge | `#E1E5DB` / `#B9C0B2` | `#2A2F33` / `#4A5157` | rules / borders of fields and buttons |
| red, amber, green | `#C22C14` `#8F5400` `#0E6E3D` | `#FF6A48` `#FFB938` `#46DD8B` | status, each with a tint for its background |
| signal (lime) | `#D4FF3A` with `#121416` text | same | main action, where you are, the mark in a title |
| accent | `#2B4BE0` | `#93A7FF` | focus ring, deploy markers |

`.night` puts the dark tokens on one part of a light page: the rail, the verdict of a project, the example visit, the left of the sign-in page.

## Type

- **Familjen Grotesk** for titles and numbers: 46 px on the first page, 34 px on others, 17 px on a card.
- **Inter** for sentences, labels, buttons and tags, in sentence case.
- **JetBrains Mono** only for what a machine wrote: ids, event names, addresses, times, YAML.

## Shape

Cards have a 20 px radius and no border on light. Buttons, tabs and tags are pills. Fields have a 12 px radius and a visible border. No shadows, except under the bar on a phone and the toast.

## Parts

- **Rail:** dark and rounded, beside the page. 232 px wide from 1100 px, 92 px with the words under the icons from 721 px or when folded. On a phone the five stops are a bar at the bottom and the account is at the top. The active stop is a lime pill.
- **Needs you** (`.todos`): at most four cards, each with what it is, where, why and one link.
- **Capsules** (`.cells`): a row of results with a text for screen readers.
- **Tiles** (`.bento`): four numbers, the first one dark and wider.
- **Shop card** (`.shop`): name, state, the reason in words, when it was checked.
- **Problem group** (`.pg`): problems of one kind under one line with the tools and the count. The first is open.
- **Verdict** (`.status-card`): the last scan in one sentence, its visits as capsules, one button.
- **Folded card** (`details.fold`): what is set up once and read rarely. A link to something inside opens it.
- **Tick meter** (`.meter`) and **steps** (`.parts`): how far an audit is.
- **Example visit** (`.wt`): plays for about five seconds; "Play again" repeats it. All its text is on the page from the start.
- **Deadband chart** (`.db`): one column per scan, hits above the line, problems below. The unit is printed beside it.

## Movement

All of it is in `motion.css` and inside `prefers-reduced-motion: no-preference`.

- Page to page: the lime pill slides to the new stop (`@view-transition`). Browsers without it just open the page.
- Arriving: cards rise 14 px one after the other within half a second, the mark in the title is drawn, capsules grow.
- Opening: details unfold where the browser can animate it.
- Pages that load themselves again carry `data-still` and skip their entrance.
- Nothing is hidden until a script runs, and no text waits for an animation to be readable for longer than half a second (the example visit excepted, which repeats what the page says).

## Voice

Short and factual: "20 new problems since 27 Dec", "The orders cannot be loaded any more". No exclamation marks, no emojis.

## Checks

`node scripts/test-access-ui.mjs` opens every page at 1280, 640 and 360 px, light and dark: width, reach by keyboard, visible focus, and WCAG AA rules of axe-core.
