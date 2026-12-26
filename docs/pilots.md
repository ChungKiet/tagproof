# Working for several clients

There are two ways to keep clients apart:

| | One server for all | A server for each |
|---|---|---|
| How | a [workspace](workspaces.md) for each client, with its own people and roles | what this page describes |
| Kept apart by | the rules of TagProof | the operating system |
| Good for | your own team, clients who trust you with their shops | a contract that asks for separation, sites you do not trust |

A server is one container and one volume, and it is thrown away when the work is done.

## Start one

```bash
docker network create tagproof-acme
docker run -d --name tagproof-acme --network tagproof-acme \
  --init --memory 4g --pids-limit 2048 --shm-size 1g --restart unless-stopped \
  --cap-drop ALL --security-opt no-new-privileges \
  -p 127.0.0.1:8081:8080 -v tagproof-acme:/data \
  -e TAGPROOF_API_TOKEN="$(openssl rand -hex 24)" \
  -e TAGPROOF_PUBLIC_URL=https://acme.qa.example.com \
  -e TAGPROOF_KEEP_DAYS=60 \
  tagproof
```

| Each client gets its own | Why |
|---|---|
| volume | reports, pictures, order files and the database are all in it. A second server on the same volume refuses to start |
| token | it opens everything on that server. Do not reuse one, and do not give it to the client: send a share link |
| host name, with HTTPS | browsers send cookies to every port of a host, so two servers on `example.com:8081` and `example.com:8082` would sign each other out. `acme.qa.example.com` and `bolt.qa.example.com` do not |
| network | the containers cannot reach each other |
| keep days | what the client agreed to. Older scans, comparisons, audits and uploaded order files are deleted by themselves, once an hour |

Before the first address of a client goes in, check that:

- the server was started **without** `-audit-allow-private`, and `/audit` asks for a sign-in unless you want it public
- `docker inspect tagproof-acme` shows the memory limit, the dropped capabilities and the client's own volume
- the token is new, and the site opens over HTTPS only

A browser that a page broke out of would still run as the user of the server and could read this client's data. Docker's
default rules switch off Chromium's own sandbox; [the README](../README.md) says how to allow it. A workspace does not protect
against that, a server of its own does.

## What the client sees

Make a share link on the page of an audit and choose 7, 30 or 90 days.

- It shows that one report and its PDFs. No other audit, no project, no settings, no log.
- Nothing can be changed through it, neither an alert address nor a note, and none is shown.
- It ends by itself. *Turn the link off* ends it at once, and it never works again: a new link has a new address.
- Whoever has the link can read the report and save it, so send it only to people who may.

On a server with the public page (`-public-audit`), the visitor who starts a check can ask for daily checks from the
browser it was started in. If they pass the link on, others read the report and cannot see or change that request.

## Delete

| To delete | Do this |
|---|---|
| one audit | *Delete* on its page, or `DELETE /api/audits/{id}` |
| one project | *Settings → Delete project*, or `DELETE /api/projects/{id}?audits=1`. Its scans, reports, pictures and order files go with it. Files that a running scan still uses are deleted within the hour |
| one order file | tick *remove* at its source on the *Real data* tab of the project |
| a connection to Shopify or GA4 | *Disconnect* on its page: the key and everything loaded with it. The client should then uninstall the app or delete the service account |
| everything | `docker rm -f tagproof-acme && docker volume rm tagproof-acme && docker network rm tagproof-acme` |

Deleted rows are overwritten in the database, and its log is emptied. The number of a deleted project or scan is not
used again, so an old link in an alert cannot open the result of somebody else.

Keys of a client's shop and Google account are encrypted, and `secret.key` in the data directory opens them. A backup of
the whole volume holds both. Set `TAGPROOF_SECRET_KEY` and keep it elsewhere, or keep `secret.key` out of the backup:
[docs/connections.md](connections.md#keys).

## Back up, restore, upgrade, go back

```bash
docker exec tagproof-acme tagproof-server backup /data/backups/acme.tar.gz    # while it runs
docker cp tagproof-acme:/data/backups/acme.tar.gz . && docker exec tagproof-acme rm /data/backups/acme.tar.gz
tagproof-server check-backup acme.tar.gz                                      # every file and row is there
tagproof-server restore -data new-directory acme.tar.gz                       # only into an empty directory
```

The file has the database and all reports, with a list of what must be in it. It does not have the key for stored secrets
unless you add `-with-key`. Restore it somewhere now and then: a backup nobody has restored is a hope.

A new version changes the database when it starts for the first time. It tries that on a copy first, counts what was there
before and after, and does not start if a row is missing. The copy from before stays in `backups/` in the data directory
for 30 days. `tagproof-server upgrade -dry-run` does the trial alone.

To go back to the earlier version: stop the server, put `backups/version-….db` in the place of `tagproof.db`, delete
`tagproof.db-wal` and `tagproof.db-shm`, and start the earlier version. What happened since the upgrade is lost, so keep
the newer database until you are sure.

What TagProof cannot delete for you: your backups, the logs of your host and proxy, alerts that were already sent, and
copies the client saved. On an SSD, erased blocks can survive until the drive reuses them; if that matters, put the
volume on an encrypted disk.
