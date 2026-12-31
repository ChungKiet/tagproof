# Preparing a sample walkthrough

## Static demo

Run these commands in PowerShell from the project root with Node, Go and Python installed. Keep the executable and all runtime data outside the ZIP.

```powershell
npm.cmd ci
npm.cmd run build
python -m pip install beautifulsoup4
go -C server build -o "$env:TEMP/tagproof-preview.exe" ./cmd/tagproof-server
python scripts/package-pages.py "$env:TEMP/tagproof-preview.exe" "$env:TEMP/tagproof-pages.zip"
python -m zipfile -t "$env:TEMP/tagproof-pages.zip"
```

The exporter starts a temporary server with a fresh data directory, fetches the sample pages on loopback and stops the server. It checks the static links before writing the archive. Only distribute the ZIP after reviewing its sample content. The demo uses root-relative links and extensionless HTML routes. Test it with a Pages-compatible server.

- Try Interactive Demo should lead to a sample report. Switch the view, copy an issue and open the order details.
- Request Live Demo opens a message that the visitor can copy into Upwork. It sends nothing.
- At 320 CSS pixels the order findings should wrap. Select dark mode, open a report and reload it. The selection should persist if cookies are enabled.

## Guided local session

Start Docker Desktop with Linux containers. Build the image again after changing the scanner or server.

```powershell
python scripts/live-demo.py --build --check
python scripts/live-demo.py
```

Open http://127.0.0.1:18376/demo and share the window. For a storefront you have permission to test, use http://127.0.0.1:18376/audit. Press Ctrl+C to end the session. The container stores data in memory. Stopping it discards its reports.

The check verifies the local port, resource limits, account, storage and access to selected routes. It opens a sample report in Chromium. The container has outbound network access. Keep this session on loopback and supervised. A successful check covers this local setup only.

## Optional free checks for approved sites

Enable this mode on a dedicated server with its own persistent data directory. Use one server and one audit worker. For the public entry point use the free mode alone. The normal guided demo enables a different, unrestricted visitor form for use on loopback.

| Variable | Purpose |
|---|---|
| TAGPROOF_FREE_AUDIT | Set to 1 to enable the protected form |
| TAGPROOF_API_TOKEN | Private administrator token |
| TAGPROOF_PUBLIC_URL | HTTPS origin of the audit service, without a path |
| TAGPROOF_TURNSTILE_SITE_KEY | Widget key registered for the audit hostname |
| TAGPROOF_TURNSTILE_SECRET | Server-side secret, also used to key the visitor identifier |
| TAGPROOF_AUDIT_HOSTS | Comma-separated exact storefront hostnames the operator has permission to check |

Use a secret manager for credentials. Never put them in a Pages archive. Keep signup and private-network flags off. Behind a proxy, use TAGPROOF_TRUST_PROXY=1 only if direct access is blocked and your proxy supplies the verified client IP as the last X-Forwarded-For entry. Otherwise visitors may share a quota. Test the actual proxy before accepting clients.

The visitor confirms permission and completes [Turnstile](https://developers.cloudflare.com/turnstile/get-started/server-side-validation/). Use the storefront's final HTTPS address. The main document and sitemap reads stay on the submitted origin. Third-party resources such as analytics scripts may still load. A checkout on a different origin may be unavailable. This mode records no visit screenshots. A visitor can start two checks per rolling 24 hours per IPv4 address or IPv6 /64. Changing the secret or discarding the database resets this quota. Storefront approval covers visits by anyone using the form. The checkbox does not establish ownership.

Links expire 24 hours after submission. The worker removes expired rows and files on the next cleanup cycle after it is idle between jobs. Existing backups are separate. Use the appropriate retention policy for backups and logs.

### Testing and packaging

The loopback check uses the four variables for the public URL, both Turnstile keys and the approved hostnames. The helper creates its own API token. It does not publish a URL. Stopping the container discards the database, including quota history.

```powershell
python scripts/live-demo.py --free-audit --check
python scripts/package-pages.py "$env:TEMP/tagproof-preview.exe" "$env:TEMP/tagproof-pages-free.zip" --audit-origin "$env:TAGPROOF_PUBLIC_URL"
```

With an origin set, the static page enables Try Free Website Audit only when the anonymous status endpoint responds, and checks again on click. Without an origin the exporter keeps both existing demo actions and omits the free audit button. To test the browser states offline, package with the origin https://audit.example.invalid, extract that temporary ZIP and run `node scripts/test-free-audit.mjs <folder>`. The script simulates availability and never contacts that hostname. Before publishing, test real Turnstile on the intended hostname and verify access, cleanup, quota isolation and latency through the actual deployment.
