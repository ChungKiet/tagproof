# A better address for a TagProof server

A Cloudflare Worker that passes everything on to the server and tells it who the visitor is. The free plan has 100,000 requests a day.

1. Make a secret of 32 characters or more. Start the server with it as `TAGPROOF_FRONT_SECRET`, and with the address of the Worker as `TAGPROOF_PUBLIC_URL`.
2. Put `FRONT_SECRET=...` with the same secret in a file `.env`. It is ignored by git.
3. `npx wrangler deploy --var UPSTREAM:https://where-the-server-runs.example --secrets-file .env`

Sign-in with Google and connected apps come back to the public address: add the new one to their redirect addresses.
