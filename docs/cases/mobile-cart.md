# Case: the button only a phone shows

**A lab case.** The shop is the demo shop of this repository, the mistake was put there on purpose, and nobody's data is in it.
It shows how such a mistake is found and how a repair is checked, not what it cost a real shop.

[Film, 50 seconds](mobile-cart.mp4)

| Before | After one line |
|---|---|
| ![On a phone nobody is told about "add to cart"](mobile-cart-before.png) | ![Every square is black](mobile-cart-after.png) |

## What was wrong

The product page has two buttons. The one in the page runs the tracking. The one that sticks to the bottom of a phone was added
later, and nobody connected it. The mug goes into the cart either way, so nothing looks broken. Only GA4 and Meta never hear of
the carts that phones fill.

## How it was found

One command, with nothing but the address of the shop. It opens the shop as a visitor on a computer and on a phone, answers the
cookie banner, chooses a product and walks to the checkout. It places no order.

| Step | Computer | Phone |
|---|---|---|
| Any page, product page, checkout | GA4 and Meta told once | GA4 and Meta told once |
| Add to cart | GA4 and Meta told once | **nobody was told** |
| Purchase | not checked | not checked |

The same step was seen to work on the computer. That is why the report calls it a mistake of the phone page, and not a tool that
does not use the event.

## The repair

[`demo-shop/public/app.js`](../../demo-shop/public/app.js): the second button calls the same function with tracking on, as the
first one does. Then the same product and the same pages are checked again: **2 fixed, 0 new.** One point stays open in both
reports: the code of TikTok loads and sent nothing. In this shop it only reports purchases, which an audit does not make, so the
report asks for a look and does not call it a mistake.

## Do it yourself

Node 24, no account.

```sh
git clone https://github.com/ChungKiet/tagproof && cd tagproof
npm ci && npx playwright install chromium && npm run build

node demo-shop/server.mjs --only mobile-cart        # the shop with this one mistake, leave it running
node dist/cli.js audit http://127.0.0.1:4173 --allow-private --stub-libraries --out before

# stop the shop, start it repaired
node demo-shop/server.mjs --fixed
node dist/cli.js audit http://127.0.0.1:4173 --allow-private --stub-libraries --out after --compare before/audit.json
```

Open `before/audit.html` and `after/audit.html`. Or let `node scripts/case-mobile-cart.mjs --check` do all of it: it stops if the
reports say anything else than this page. A [test](../../test/integration/case-mobile-cart.test.ts) does the same on every change.

## What this does not show

- Whether GA4 or Meta **counted** what was sent. The audit sees what leaves the browser.
- The purchase. It needs a test order and the permission of the owner.
- A real shop: other themes hide buttons in other ways, and the audit can take the wrong button. Then the report says
  "not checked", not "fine".

## Who did what

The shop, the mistake, the tool and this page were made by the author of TagProof, with AI assistance. No client was involved.
