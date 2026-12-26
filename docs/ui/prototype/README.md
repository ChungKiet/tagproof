# Prototype: from an address to a retest

Open `index.html` in a browser. It needs no server and visits nothing. Switch between *Shop owner* and *Developer* at the top.

The two results are real audits of the [sample shop](../../../demo-shop/) made on 26 December 2026: one with its planted mistakes, one repaired. Only the address was replaced (`data.js`). The address you type changes the heading, not the result.

| Screen | Shop owner | Developer |
|---|---|---|
| Address, What we do, Check | one field, then what will and will not be done | the same |
| Result | verdict and what each problem costs | evidence, how to see it, how to fix it |
| Ticket | a text to pass on | the same text, with a choice of problems |
| Check again | fixed, still open, new, could not compare, not checked | the same, with evidence |

Neither role sees a configuration file.

"Fixed" is only said when the same step was checked again. The second button on the ticket screen shows a check that did not reach the checkout; that gap is made up, the findings are real.

**Not in the product yet:** one ticket for several problems, and the before and after comparison of two audits. The choice of a product is.

## Questions for a test person

Give them the first screen and no explanation.

1. What will this do on your site, and what will it not do?
2. Is something wrong with this shop? What would you do now?
3. Does this shop count its purchases correctly? (Right answer: it was not checked.)
4. Send the problems to the person who can fix them.
5. After the repair: is everything fine now?
