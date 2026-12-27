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
