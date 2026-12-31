# Check of the release candidate

What was run before a version may go out, on which commit, and what it said. **This is not a release:** the last lines say what
is still open.

| | |
|---|---|
| Commit | `17e28c7b0f46c89ad4e0e9e2216cf479fd3708b4`, 31 December 2026 |
| Machine | Windows 11 (10.0.26300), Intel i7-9750HF, 16 GB, Node 24.11.1, Go 1.26 |

## Clean install, upgrade and the way back

`node scripts/release-check.mjs` takes the commit out of git into an empty folder and builds it from nothing. `57be405` is the
last version before workspaces (its database has no version number yet), `ae1167a` a recent one (version 3).

| | what | |
|---|---|---|
| ✓ | installed and built from a fresh clone, without leftovers | 20 s |
| ✓ | the npm package holds the scanner and nothing else, also with a server built next to it | 143 files, 333 KB |
| ✓ | the npm package installs alone and starts | |
| ✓ | it finds the broken demo shop broken and the repaired one right | exit 1 and 0 |
| ✓ | a new server with an empty data directory checks a shop | 62 findings |
| ✓ | upgrade from `57be405`: everything that was there says the same | 5 answers and files, ready after 0.4 s |
| ✓ | the next check is compared with the one before the upgrade | new 0, gone 0, the same 62 |
| ✓ | the way back to `57be405`: the earlier version answers as before | with the copy the upgrade left |
| ✓ | upgrade from `ae1167a`: everything that was there says the same | 5 answers and files, ready after 0.4 s |
| ✓ | the next check is compared with the one before the upgrade | new 0, gone 0, the same 62 |
| ✓ | the way back to `ae1167a`: the earlier version answers as before | with the copy the upgrade left |

Results found after the upgrade are not in that copy: going back loses them.

## Tests

| | |
|---|---|
| Scanner (`npx vitest run`) | 364 of 364 |
| Service (`go vet`, `go test ./...`) | all packages |
| Service with real browsers (`TAGPROOF_E2E=1`) | 4 of 4 |
| Control set, answers written beforehand | 35 of 35. A purchase sent again nine seconds later, missed on 27 December, is found now that order steps are watched for 10 seconds |
| Under load | [40 checks at once](performance.md#more-at-once-than-it-can-do), in CI |

## Changed since the check before this one

The check before was made on `be1ed60`, 27 December 2026. Everything since then is in the [changelog](../CHANGELOG.md). What a person
who upgrades notices most:

- Steps that name an order event are watched for 10 seconds instead of 5, so a check of a shop takes about 11 seconds longer
  ([measured](performance.md#since-31-december-order-steps-are-watched-for-10-seconds)).
- Reports opened with a share link have no pictures of the pages.
- New: *Trace one order*, *Where to look first*, the sheet to accept a fix, and free audits (off unless asked for).

## Still open

- Five people who never saw it, using it without help.
- A reviewer who did not write it. Everything above was run by who wrote it.
- The connections by *Sign in with Google* and by the Shopify app, with real accounts ([what a review needs](platform-review.md)).
- The slowest audit of a demo shop takes up to 127 seconds, over the budget of 120.
- The owner's yes to publish. The checks are repeated on the commit that is published.
