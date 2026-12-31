# Speed, memory and what a check costs

What the service has to do, what it does, and how to measure it on your own machine.

## The budget

Fixed on 27 December 2026, before the changes below were measured. It comes from what people do with the service, not from
what it happened to reach. "The demo check" is `examples/demo-shop` as it is: the same journeys on a desktop and an iPhone,
against the four demo shops, on the machine described below.

| | at most | why |
|---|---|---|
| the demo check, half of them within | 60 s | somebody has published a change and waits for the answer |
| the demo check, 95 of 100 within | 90 s | |
| audit of a demo shop, 95 of 100 within | 120 s | a visitor waits in front of the page |
| memory of one check with its browsers | 1.5 GB | two at a time fit on a server with 4 GB |
| files of one check | 5 MB | 200 shops a day for 90 days fit on a disk of 100 GB |
| a page of the service while all workers are busy, 95 of 100 within | 500 ms | people work in it while the checks run |
| the demo checks in an hour with 2 workers | at least 90 | 500 shops between midnight and six in the morning |
| runs that come to a result | all | |
| what is found | the same | speed that is paid for with something not looked at is not speed |

## Before and after

Measured on 27 December 2026 with `scripts/measure.mjs`: four demo shops (broken and repaired, with and without Tag Manager),
16 checks and 4 audits for each number of workers, all queued at once. Windows 11 laptop with an Intel
i7-9750HF (12 threads) and 16 GB. Before is commit `c2d7262`, after is `9d3cbf5`, on the same machine, one after the other, with nothing else running
but an idle second server.

| the demo check | budget | 1 worker | 2 workers | 4 workers |
|---|---|---|---|---|
| half of them within | 60 s | 85.5 → **46.6 s** | 85.3 → **46.8 s** | 85.9 → **47.6 s** |
| 95 of 100 within | 90 s | 100.6 → **51.8 s** | 100.4 → **51.9 s** | 101.0 → **52.6 s** |
| in an hour | 90 with 2 workers | 39 → 73 | 78 → **145** | 149 → 272 |
| processor time of one | | 6.1 → 6.0 s | 6.0 → 6.2 s | 6.3 → 6.8 s |
| most memory of one | 1.5 GB | 1.25 → 1.32 GB | 1.22 → 1.34 GB | 1.22 → 1.31 GB |
| files of one | 5 MB | 0.3 MB | 0.3 MB | 0.3 MB |

| audit of a demo shop | budget | 1 worker | 2 workers | 4 workers |
|---|---|---|---|---|
| half of them within | | 59.9 → 60.6 s | 60.0 → 60.2 s | 61.0 → 62.0 s |
| the slowest of four | 120 s | 115.2 → 115.6 s | 116.3 → 119.7 s | 111.1 → 111.1 s |
| most memory of one | | 0.54 → 0.58 GB | 0.55 → 0.54 GB | 0.58 → 0.55 GB |

All 96 checks and 24 audits came to a result. Every run of a shop found the same, and the same as before the change: 62 problems in
one broken shop, 36 in the other, none in the repaired ones; audits 12, 5, 3 and 0. The list of projects took 13 to 18 ms
(95 of 100) meanwhile.

**What was slow, and what was changed on 27 December.** A check used 6 seconds of processor time in 85 seconds: it was waiting for events
that come late, which is the point of it. That waiting was not shortened. Instead two visits look at the shop at the same
time. A visit that places an order is still alone, and so are all visits of a project whose server reports events, because
those do not say which visit they belong to. Audits were not changed. They are close to their budget, and with four of them
"95 of 100" is simply the slowest.

**What this does not say.** The demo shops answer from the same machine and at once. A real shop with a slow server, or with
more journeys, takes longer; *This server* shows the numbers of your own. The code of the change was written before the
budget was fixed, but measured after it.

### Since 31 December: order steps are watched for 10 seconds

A step that names an order event used to be watched for 5 seconds after the page had settled. An order that is sent again by a
later script came after that and was not seen. It is watched for 10 seconds now. Measured on 31 December 2026 in the same way and
on the same laptop, one after the other: before is commit `08acf01`, after is `53b0c6c`. The budget is still the one of
27 December.

| the demo check | budget | 1 worker | 2 workers | 4 workers |
|---|---|---|---|---|
| half of them within | 60 s | 46.8 → 57.6 s | 47.1 → 57.8 s | 48.6 → 57.6 s |
| 95 of 100 within | 90 s | 52.0 → 62.8 s | 52.0 → 62.7 s | 54.0 → 62.6 s |
| in an hour | 90 with 2 workers | 73 → 60 | 144 → 120 | 269 → 229 |
| processor time of one | | 6.5 → 6.8 s | 6.4 → 6.6 s | 7.4 → 7.0 s |
| most memory of one | 1.5 GB | 1.35 → 1.38 GB | 1.38 → 1.35 GB | 1.35 → 1.35 GB |

| audit of a demo shop | budget | 1 worker | 2 workers | 4 workers |
|---|---|---|---|---|
| half of them within | | 60.0 → 61.1 s | 60.5 → 60.2 s | 62.2 → 61.2 s |
| the slowest of four | 120 s | 118.0 → **126.8 s** | **122.0** → **121.7 s** | **125.4** → **123.4 s** |

- All 96 checks and 24 audits came to a result, and every shop gave the same findings before and after. The demo shops have no
  order that comes that late; the control set has one.
- **A check takes 11 seconds longer.** It stays within its budget, with 2 seconds to spare for the middle one. That is the price
  of seeing a late repeat.
- **The slowest audit is over its budget of 120 seconds**, by 2 to 7 seconds, and two of three were before this change as well. Audits
  were not touched by it. The budget stays, and this is open.
- `late_events_ms` in the journeys file sets the time for all steps, if a project has to be faster.

## More at once than it can do

`node scripts/overload.mjs dist/tagproof-server`, also in every CI run. 40 shops are checked at the same moment by 2 workers.
Two of the shops take every call and never answer, audits are added until the workspace may have no more, and after 20 seconds
the server is killed. On the machine above, with checks of a single page:

- All 40 came to an end in 83 seconds, over the killed server: 38 with their right result, the two silent ones as
  *incomplete* after 31 seconds each.
- Pressing *Scan* again started nothing twice. The audit over the limit got the answer 429 and the reason.
- Whoever waited read how many come first and about how long that takes. **Before the first check has ended nobody knows how
  long one takes;** two minutes are assumed, which was far too much here.
- 95 of 100 pages answered within 22 ms.
- Afterwards nothing ran, nothing waited, no browser was left, and the next check began after 1.2 seconds.

What is told when a check runs into `-scan-timeout`, and that its browsers are closed then, is tested in
`server/internal/scanner/command_test.go`.

## How many workers, and what it costs

Memory decides, not the processor. Plan 1.5 GB for each `-workers` and 3 GB for each `-audit-workers` if strangers may audit
(a page can be made to be huge), and 0.5 GB for the rest. On the machine above:

- 2 workers do 120 demo checks in an hour: 200 shops in an hour and three quarters, 500 shops in a little over four.
- A check costs *price of the server in a month ÷ 730 ÷ checks in an hour*, if the server is busy all the time. At 20 a month and
  120 an hour that is 0.23 for 1000 checks. A server that checks 200 shops once a day costs the same 20 and does 6000 checks,
  so 3.33 for 1000: the empty hours are the cost. The 20 is an example, not an offer of anybody.

## Measure it yourself

```bash
npm run build && (cd server && go build -o ../dist/tagproof-server ./cmd/tagproof-server)
node scripts/measure.mjs dist/tagproof-server --workers 1,2 --rounds 2 --audits 4 --price 20 --out before.json
# ...change something, build again...
node scripts/measure.mjs dist/tagproof-server --workers 1,2 --rounds 2 --audits 4 --price 20 --against before.json
```

It fails if a run does not come to a result, if two runs of one shop find different things, or if `--against` found others.
