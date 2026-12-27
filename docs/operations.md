# When something goes wrong

For whoever runs a TagProof server. Each case below was tried with a real server, real browsers and a demo shop. The
sources of orders and purchases were simulated. `node scripts/drill.mjs` repeats it, and every push does so on Linux.

## Where to look first

1. *About → This server* (or `GET /api/health`): what runs, what waits, what failed lately, how old the last scan is.
2. The page of the project: *not checked* is never the same as *passed*, and says why.
3. The log of the server. It names projects and runs by number and holds no key, no link and no order.

## What happens, and what to do

| Case | What TagProof does by itself | What you do |
|---|---|---|
| The server stops or is killed during a scan | the scan begins again once at the next start, and its page says so. If it is interrupted a second time it ends with an error. A scan that may place a test order is never repeated: it ends with an error that says to look for an order | start it again. Look at the memory if it happens twice |
| The shop does not answer | the scan says *not checked*. No open problem is called fixed, and none is lost | nothing. If the shop refuses browsers, ask its owner to let them in |
| Shopify or GA4 refuses the key | *needs you* on the project and in the list of projects. Its days are *not compared*, never missing orders. Other sources go on | connect again, or put the permission back and press *Load now* |
| Shopify or GA4 is down or busy | waits and tries again by itself, up to six hours apart | nothing |
| One client asks for too much | the limits of the workspace: more audits get the answer 429 with the reason, and other clients do not wait behind it | set the limits under *This server → Workspaces* |
| The disk is lost | nothing | restore the last backup, below |
| `secret.key` or `TAGPROOF_SECRET_KEY` is lost | all results are there. Connections say *needs you* | connect the shops and properties again |
| A new version does not start | it changed only a copy, and says which rows are missing | start the earlier version and report it |
| Somebody saw a link or token they should not have | nothing | turn the link off, delete the token under *Team*, or remove the person. It counts from the next request. The token of the server: start it with a new one, which ends every sign-in made with it |

## Restore on another machine

```bash
tagproof-server check-backup acme.tar.gz              # every file and row is there
tagproof-server restore -data new-directory acme.tar.gz
TAGPROOF_SECRET_KEY=… tagproof-server -data new-directory …
```

1. Stop the old server, if it still runs. Two servers with the same projects would both scan and send alerts.
2. Restore into an empty directory. Over existing data it refuses.
3. Start with the key that is kept apart. Without it, everything but the connections works.
4. Shops that installed the TagProof app say *needs you*: their keys change every hour, so the one in the backup is old. Ask
   each owner to open the app in the shop once. Google sign-ins and keys made by hand go on.
5. Open one project of each client and one report. A scan that ran during the backup begins again by itself.
6. Point the host name to the new machine.

What happened after the backup is lost: how often you back up decides how much that is.

**What was deleted after the backup is back.** That includes orders a customer asked to have deleted through Shopify, and
Shopify does not ask twice. TagProof cannot know about it after a restore. Keep backups no longer than 30 days, and restore
the newest one, so that as little as possible comes back. It holds no name, email or address of the customer.

**To try a restore, cut the copy off the internet** or let it have another `TAGPROOF_SECRET_KEY`. Otherwise it renews the keys
of installed shops, and the real server may lose them.

## End the service for one client

1. Make the reports the client should keep: *Audits → the audit → PDF*, and the comparison under *Real data*.
2. *This server → Workspaces → Delete*, and type its name. Projects, reports, orders, keys, notes, people, tokens, links and
   the history go. The files go at once, or within the hour if one is in use.
3. Ask the client to uninstall the app in the shop, to remove TagProof at
   [myaccount.google.com/connections](https://myaccount.google.com/connections), or to delete the service account. Only that
   ends the access at Shopify and Google for certain.
4. Delete your backups that hold the client, and the copy in `backups/` in the data directory, made before the last
   upgrade. It goes by itself after 30 days.

## What is kept, and for how long

| | Until |
|---|---|
| scans, reports, comparisons, audits, loaded orders, history | `TAGPROOF_KEEP_DAYS`; without it until somebody deletes them |
| audits visitors asked for | 30 days |
| a key that was checked and not confirmed, a file that was uploaded and not saved | 1 hour |
| a sign-in with Google or Shopify that was not finished | 1 hour |
| the key of a shop that installed the app and was given to no project | 24 hours |
| orders, and comparisons made with them, after the app was removed | when Shopify asks (48 hours), or 28 days |
| what a customer asked for through Shopify | 90 days |
| the copy of the database from before an upgrade | 30 days, or `TAGPROOF_KEEP_DAYS` if that is less |
| your backups, the logs of your host and proxy, alerts that were sent | you decide: TagProof cannot reach them |

## The drill of 27 December 2026

Windows 11 laptop, one server with two workspaces, about 1.5 MB of data. The restored server had nothing of the old one but
the backup file and the key, and ran on the same machine.

| Tried | Result |
|---|---|
| a client with a limit of 2 waiting audits asks for 6 | 2 accepted, 4 refused with the reason; the other client's audit started meanwhile |
| GA4 takes the access back, then gives it again | *needs you*, the shop's orders go on loading; works again after *Load now* |
| the shop is down | 3 s; 20 problems open before, 23 after, none called fixed |
| the server is killed during a scan | answers again after 0.3 s, the scan was done 2 minutes later |
| backup during a scan, check, restore, start | 1.0 s, 0.2 s, 0.2 s, 0.4 s |
| 61 answers and files of both clients, before and after | all equal |
| the service ends for one client | nothing of it on the disk; project, token and link answer 404, 401, 404; 42 answers of the other client unchanged |

The times say little about a large server: they grow with the size of the reports. How long a list of 200 shops takes is in
[workspaces.md](workspaces.md). Not tried: a full disk, a broken file system, and a restore on a machine of another
provider.
