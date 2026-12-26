# The cases that are easy to get wrong

18 orders, 15 purchases, each answer worked out by hand.

| Order | What is special | Answer |
| --- | --- | --- |
| `00417` | leading zeros in both files | received |
| `00418` | the purchase says `418` | undecided: said, not joined |
| `A-100`, `a-100` | equal but for letter case; the purchase says `A-100` | the first is received, the second has no purchase |
| `B-200`, `b-200` | the purchase says `#B-200` | both undecided |
| line 8 | no id | left out, and said |
| `500` | three lines, one of them empty | one order, received |
| `501` | two lines with different totals | received, amount not judged |
| `502` | two lines, paid and cancelled | undecided |
| `503` | GA4 has a purchase of the same amount and minute, without an id | no purchase; the purchase is listed as having no id |
| `600` | 25.00 of goods, 10.00 refunded; GA4 has 15.00 | received; explained by the refund |
| `601` | GA4 has a purchase of the same amount and minute with the id `Z-9` | no purchase, and an unknown id: amounts never join |
| `700` to `705` | nothing | received |

So of 18 orders 4 are undecided and 14 are compared: 11 received (`00417`, `A-100`, `500`, `501`, `600`, six from `700`),
3 without a purchase (`a-100` 36.00, `503` 58.00, `601` 77.00, together 171.00).
