# 110 orders with known answers

An orders file in the layout of a Shopify export (newest first, further lines for further products, `Name` and `Id`),
and the purchases GA4 got (`Id` as the transaction id, times in UTC). All made up. The answers were fixed when the files
were written and added up by another program than the one under test; `control_test.go` holds the program to them.

| | |
| --- | --- |
| Orders in the file | 110, on 146 lines |
| Left out | 10: 4 cancelled (the status still says paid), 3 refunded, 1 voided, 2 paid with the test gateway |
| **Compared** | **100**, order value 5,047.61 USD |
| **Received** | **92** |
| **Without a purchase** | **8**, order value 397.44 USD: 2009, 2020, 2033, 2041, 2056, 2069, 2080, 2097 |
| Received twice | 2: 2027 and 2075, 61.74 USD more if counted again |
| Purchases that are no order | 3, one of them a test |
| Purchases of orders left out | 5 |
| Wrong amounts | none. 2060 was partly refunded; its purchase has the first amount, which is right |
| Purchases in all | 92 + 2 + 3 + 5 = 102 |
