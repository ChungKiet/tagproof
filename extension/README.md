# TagProof for Chrome

Shows what a page sends to GA4, Meta Pixel, TikTok Pixel and Google Ads while you use it, and what looks wrong: events sent twice, a value without a currency, a purchase without an order number, email addresses in the data.

## Install from source

```bash
npm ci && npm run build:extension
```

Open `chrome://extensions`, switch on *Developer mode*, click *Load unpacked* and choose `build/extension`. Open the site you want to check, click the TagProof icon, then *Start checking*.

## Privacy

- Chrome asks for access to one site at a time, when you start checking it. Other tabs are never recorded.
- Recorded events stay in the browser's memory and are gone when it closes. The extension sends nothing anywhere.
- Email addresses found in the data are masked before they are kept.
- *Audit this site* opens your own TagProof server with the site's address filled in. Nothing starts until you press the button there.

## Limits

It sees the requests of the page you use. Events sent by your server, by a service worker, or stopped by another extension before they leave are not visible (blocked ones are marked when Chrome reports them). Whether tags wait for the cookie banner is checked by the full audit.
