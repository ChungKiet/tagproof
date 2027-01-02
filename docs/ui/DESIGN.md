# TagProof: design system ("ink and paper")

A colour print is made of a few inks laid over each other. If one is missing, comes twice or lands beside the others, everybody sees it. TagProof looks for the same thing: every tool of a shop should be told about every step, once. So **every tool is an ink, and every step is a square that is printed with them.** All tools told once: the square is black. Anything else shows colour, and the eye goes there.

Where it comes from: [research.md](research.md). Styles: `server/internal/api/web/static/app.css` (tokens, tables, forms, charts), `sheet.css` (the squares), `workspace.css` (the parts below), `report.css` (the page of a report, everything under `.rep`), `daily.css` (what the pages of every day add to it: Today, a shop, a scan, the reports, a new check), `problems.css` (problems, what is checked, alerts), `motion.css` (movement). Reports that leave the service (audit, one page, scan, crawl, container) share `src/look.ts` and `src/sheet.ts`, an audit adds `src/audit/report-css.ts` (`PAGE_CSS` for the page, `PAPER_CSS` for the two PDFs); the reconciliation report has the same look in `server/internal/reconreport/template.go`.

The squares are worked out twice, in Go (`internal/api/sheet.go`) for the pages and in TypeScript (`src/sheet.ts`) for the files. `sheet_test.go` and `test/unit/sheet.test.ts` expect the same sheet of the same report, and a test compares the two copies of `sheet.css`. Change both.

## Principles

1. **The answer is a sentence.** "2 things need you today", "6 problems to fix". It is the largest text of the page.
2. **The picture is data, never decoration.** Without data there is no sheet. The one drawing without data is on the page for visitors, and says that it is an example.
3. **Not checked is drawn as not checked.** A dashed square. It never looks like a pass.
4. **A state is a shape and a word.** Ink alone says nothing: a square that is not black has its words below it, and every square has them for a screen reader.
5. **Rules, not boxes.** A 2 px rule opens a section, a 1 px rule parts two rows. Nothing sits in a card.
6. **Red is a pen.** A ring drawn by hand goes round what is proven wrong, and round nothing else. What only needs a look gets no ring.
7. **Each reader gets their own first page.** See below.

## Who sees what first

| Reader | First page |
|---|---|
| Visitor without an account | One address field, beside it a shop page pulled apart into what each tool saw of it, below it a real example of what comes back |
| Viewer (a client) | Their shops in plain words. A shop's page says what is wrong, what that means for them and since when, with the way to the report. No rule names, no files, no messages of the machine, no empty panel for something they may not do |
| Analyst, owner | One field to check a site, then "Needs you": what broke, what stopped, alerts that are lost or go to nobody, what was given to them, each with one link. Then all projects. "See it as your client" on a project shows the page a viewer gets |
| Whoever runs the server | Trouble with the server stands above everything else |
| Viewer, on a report | The verdict, one button for the page to keep, the sheet with the score, how to use the report, the findings |
| Analyst, on a report | The verdict, "Check again", the sheet with the score, the steps from a finding to a repair, what changed since the earlier audit |
| Owner, on a report | The verdict, "Share report", the sheet with the score, the steps from the report to a result: approve, give, share, keep |
| Who gets a report | The verdict, the sheet with the score, who needs which part, then the points in order. Each point says what and why; the repair and the proof open below it. The PDF has the verdict and the sheet on its cover, one page to read in a minute, the points, and the evidence for the person who repairs at the end |
| Analyst, on the problems | How many causes, then who looks after what: a lane for each person, a square for each place. Below it the causes in order, with "Give all 3 places" in the one that is open |
| Viewer, on the problems | What is wrong in plain words and how often it was seen. No names, no notes, nothing to fill in |
| Analyst, on what is checked | Whether somebody signed the list, the list as a sheet, what changed since the last signature, the signature |
| Who follows a wrong link | A page that says so and leads back. Programs still get a line of text |
| Viewer, on a scan | What was wrong in plain words, what was repaired, when it is checked again. No way to start anything |
| On a phone | The same, the navigation in a row that scrolls, the rest behind "Menu", the steps running down |

## The square

| Square | Means |
|---|---|
| Black, a thin edge of each ink | every tool was told, once |
| Inks apart, inside corner marks | tools were told before the answer or after a refusal; it has to be empty |
| Empty corner marks | nobody was told, as it should be |
| Some inks on a frame | some tools were told, others not |
| Empty frame | it happened, and nobody was told |
| One ink printed again beside the black | that tool was told twice |
| Dashed | nobody looked there, so nothing is known |
| A dash | the plan does not ask for it, or no case was found |
| One ink inside a frame | that tool was told, and one value is wrong; on the list of what is checked: that tool has to be told here |
| Crossed | closed without a proof: the settings were changed in between |

A square leads to its finding. "One by one" pulls the inks of all squares apart into a strip for each tool. The sheet says what the browser **sent**, never what a tool counted.

A scan that stopped early draws the steps it never reached dashed, and its release checks say "Not checked" instead of "Passed" when nothing was sent at all.

A report file of a scan has one plain mark for each step and no sheet: the sheet of a scan is on its page.

## Colour

| Token | Light | Dark | Use |
|---|---|---|---|
| paper / tint | `#FFFFFF` / `#EDEDED` | `#171717` / `#262626` | page / the table under a sheet, quotes, notices |
| ink / 2 | `#000000` / `#4A4A4A` | `#FFFFFF` / `#C9C9C9` | text, buttons, rules |
| line | `#CFCFCF` | `#414141` | rules between rows |
| red | `#D3200B` | `#FF7561` | the pen: proven wrong |
| yellow, cyan, magenta | `#FFD400` `#00AEEF` `#EC1380` | the same | GA4, Meta, TikTok. Other tools are greys |
| table | yellow | tint | under the sheet of an audit, of the page of a client and of a visitor |

On black paper the inks add up to white instead of black. Charts of orders use darker steps of the same three hues (`#8A6D00` `#0079A8` `#C40E69`, dark `#B89800` `#009AD4` `#F0308F`), because a thin yellow line cannot be seen on white.

## Type

**Libre Franklin** (SIL Open Font License) for everything, from 400 to 900. The answer is set at 900 and close. Nothing on a page is smaller than 15 px; print goes down to 11.5 px. What is typed or copied, such as code and YAML, is set in the monospaced font of the system. Report files carry the Latin part of the font in themselves, so they look the same without a connection. Sentence case.

## Shape

No round corners, no shadows, no gradients, no pills. Buttons have a 2 px edge; the one that matters most is black. Icons only where there is no room for a word.

## Parts

- **Bar** (`.rail`): 64 px, where you are is black. Below 1060 px Account, About and Sign out are behind "Menu".
- **Head** (`.head`): the answer (`h1`, `.say`), at most three facts, the actions.
- **Sheet** (`.table`, `.sheet`, `.pr`): the squares on a white sheet with trim marks, the key of the inks above and what the squares mean below. Below 760 px the steps run down.
- **The last checks** (`.runs`): up to eleven, oldest first. Choosing one puts it on the sheet; "Play them in order" goes through them.
- **Findings** (in `.rep`): Fix, Improve, Look at it yourself. On a wide screen the list stays on the left and one finding is open on the right, with the square now and after the repair. In a report for a client each one is a `details.point`, because that page has no script.
- **Score** (`.health`): the number, a hundred dots, one for each point, and a mark with its word for every part of the check. It stands on the same paper as the squares. Where no tool runs there is no score, and no part is called right because of it.
- **Steps** (in `.rep`): what this reader does next, four across, the next one open. What is done is read from the work, never ticked by hand.
- **Since the earlier audit**: how many were fixed, are left, are new or cannot be compared, in one line above the findings. A square that was repaired since then shows its old inks leaving (`.mended`).
- **To do** (`.todo-l`): the square, what, why, one button. At most four, the rest is a link to the list. What was on it at the last visit and is done gets one line, "Done.", once.
- **All shops** (`.walls`): a row for each shop, a pair of squares for each step, the last checks as small squares, the result in words. Search and four filters, each with its number.
- **A scan**: the verdict, what it means for the release in a band, the sheet, the release marks, then what to do in order, a line for each visit, what was repaired, why something was not checked. No tabs: all of it is on one page, and a square leads to its line.
- **A printed card** (`.prints`): a report in the list is its own small sheet, its score in a hundred dots, and whether it was approved and shared.
- **A new check**: four questions, and for the one that is chosen the seven squares it looks at. What it cannot see is dashed there, before anybody starts it.
- **Letterhead** (`.letterhead`): how the name and the logo will stand on a report, while they are typed.
- **Who looks after what** (`.lanes-by`): a lane for each person and one for nobody. A cause is a heap of squares with the pen around it, and leads to its card.
- **A cause** (`.rcard`, one open at a time): the square now and after the repair, how to fix it, who does it, and the places as boxes to tick. Everything that one repair can end is one card. Without a script it is a plain form.
- **Scan by scan** (`.lives`): a row for each cause and a square for each scan, from the first time it was seen to the repair.
- **The list to sign** (`.proof`): a row for each tool, a square for each step, with the names of the events in them. Signed, it carries a stamp; when anything in it changes, the stamp is gone.
- **The way of a message** (`.route`): TagProof, their server, the inbox. The letter stands where it got to. The last station is never reached, because nobody can see from here whether a message was read.
- **Orders** (`.od`): a square for each order, black when the shop and the tool agree. Above 400 orders one square stands for several, and the page says for how many.
- **State** (`.gate-pill`): a mark and its word.
- **Folded section** (`details.fold`, `.more`): what is set up once or read rarely.
- **Progress of a check** (`.parts`, `.track`): each part with its square, printed when it is done.

## Movement

All of it is inside `prefers-reduced-motion: no-preference`; without it the end is there at once. Whatever moves says something.

- The page for visitors is pulled apart once, and the slider under it does it again.
- On the sign-in page an ink is laid down with each field that is filled in.
- The inks of the squares come apart and together with "One by one" and "All together".
- A ring is drawn when its square comes on the sheet.
- On a report the inks are laid down film by film, then the pen goes round what is wrong, then the dots of the score are printed up to the number.
- In a finding the square of today goes over into the square after the repair.
- On the sheet of a second audit, the inks that were wrong leave the squares that were repaired.
- On Today what is done shrinks to one line, and the list closes up behind it.
- A scan that blocks a release brings its band down once; a shop's checks play in order when asked to.
- A problem that is given to somebody: its squares slide from one lane to the other, and a square flies from a heap to its card.
- A square turns solid in the last scan of a problem that was just repaired, and the stamp comes down on a list that was just signed.
- A letter goes as far as it got, once. Who is taken off the list folds away.
- From page to page the bar stays, and the black mark goes to where you are now.

Every movement starts from a state and ends in the plain page, so a browser that plays none of it shows the same page. Pages, lists and numbers do not arrive, rise or count up. Paper does not move: a PDF is the end state.

## Making an account

Three films beside the form, one each for the address, the site and the password. A film is dashed while it waits, its ink rises with what is typed, and it moves closer once it was given. When the account is there, the three fall into register and print black. The picture only repeats what the page says in words, so it is hidden from screen readers.

## Voice

Short and factual: "20 new problems since 27 Dec", "The orders cannot be loaded any more". No exclamation marks. Commas between facts, not dots.

## What this must not turn into

A test for every change: would this part look the same in any other product? If so, it is not finished. In particular: rows of number tiles, cards in cards, words in coloured capsules, a coloured bar at the left of a box, a marked word in a title, everything fading in, a decorative icon beside every heading, invented figures.

## Checks

`node scripts/test-access-ui.mjs` opens every page at 1280, 640 and 360 px, light and dark: width, reach by keyboard, visible focus, and WCAG AA rules of axe-core. `node scripts/test-audit-ui.mjs` walks the public pages the squares, the findings and the ticket text.
