# Check of the release candidate

What was run before a version may go out, on which commit, and what it said. **This is not a release:** the last lines say what
is still open.

| | |
|---|---|
| Commit | `43192a9cb02b945a0cefe444decf80c139bbb2d7`, 27 December 2026 |
| Machine | Windows 11 (10.0.26300), Intel i7-9750HF, 16 GB, Node 24.11.1, Go 1.26 |

## Clean install, upgrade and the way back

`node scripts/release-check.mjs` takes the commit out of git into an empty folder and builds it from nothing. `57be405` is the
last version before workspaces (its database has no version number yet), `ae1167a` a recent one (version 3).

| | what | |
|---|---|---|
| ✓ | installed and built from a fresh clone, without leftovers | 18 s |
| ✓ | the npm package holds the scanner and nothing else | 133 files, 257 KB |
| ✓ | the npm package installs alone and starts | |
| ✓ | it finds the broken demo shop broken and the repaired one right | exit 1 and 0 |
| ✓ | a new server with an empty data directory checks a shop | 62 findings |
| ✓ | upgrade from `57be405`: everything that was there says the same | 5 answers and files, ready after 0.4 s |
| ✓ | the next check is compared with the one before the upgrade | new 0, gone 0, the same 62 |
| ✓ | the way back to `57be405`: the earlier version answers as before | with the copy the upgrade left |
| ✓ | upgrade from `ae1167a`: everything that was there says the same | 5 answers and files, ready after 0.2 s |
| ✓ | the next check is compared with the one before the upgrade | new 0, gone 0, the same 62 |
| ✓ | the way back to `ae1167a`: the earlier version answers as before | with the copy the upgrade left |

Results found after the upgrade are not in that copy: going back loses them.

## Tests

| | |
|---|---|
| Scanner (`npx vitest run`) | 341 of 341 |
| Service (`go vet`, `go test ./...`) | all packages |
| Service with real browsers (`TAGPROOF_E2E=1`) | 4 of 4 |
| Control set, answers written beforehand | 34 of 35. The one that is missed is a known limit: a purchase sent again nine seconds later |
| Under load | [40 checks at once](performance.md#more-at-once-than-it-can-do), in CI |

On Linux one test failed now and then: it gave a problem to two people in a random order and expected the second. The test was
wrong, not the service. It is repaired in the commit after this one.

## Still open

- Five people who never saw it, using it without help.
- A reviewer who did not write it. Everything above was run by who wrote it.
- The connections by *Sign in with Google* and by the Shopify app, with real accounts ([what a review needs](platform-review.md)).
- The owner's yes to publish. The checks are repeated on the commit that is published.
