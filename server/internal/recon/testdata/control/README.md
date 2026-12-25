# Ten orders, answered by hand

Ten small orders and what two tools say they received. The answers below were worked out with a pencil before the
program read the files; `control_test.go` holds the program to them.

Order 1009 was refunded, so nine orders count. Their totals: 29 + 53 + 24.50 + 100 + 77 + 29 + 41 + 65 + 48.50 = **467.00**.

**GA4** (gets the goods, without shipping)

- received 1001, 1002, 1003, 1004, 1006, 1008, 1010: **7 of 9**
- never received: 1005 (77) and 1007 (41): **2 orders, 118.00**
- more than once: 1002, one extra purchase of **48.00**
- wrong value: 1003 has 24.50 (with shipping) instead of 19.50: **1 order, +5.00**
- no such order: TEST-1: **1**; the purchase of the refunded order 1009 is left out: **1**

**Meta** (gets what the customer paid)

- received all but 1004: **8 of 9**, missing **100.00**
- wrong value: 1008 has 60 instead of 65: **1 order, -5.00**
- other currency: 1005 in USD: **1**
- so orders without the right value, the figure the report shows: 1008 and 1005: **2**. (The first version of this
  page expected 1 here. The program was right by its own definition, but the label in the report said only "value
  differs"; the label was corrected.)
- repeats and unknown orders: **none**
