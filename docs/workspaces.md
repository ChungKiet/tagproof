# Workspaces, people and roles

One server can hold several clients or teams. Each has a **workspace**: its own shops, audits, reports, keys, people and
history. Nobody sees anything of a workspace they are not in, not even that it exists.

You do not need any of this to use TagProof alone. A server without accounts works as before: the token of the server
opens everything, and all of it lies in one workspace.

## What belongs to what

```mermaid
erDiagram
  WORKSPACE ||--o{ MEMBERSHIP : has
  USER ||--o{ MEMBERSHIP : "is in, with a role"
  USER ||--o{ SESSION : "is signed in"
  WORKSPACE ||--o{ INVITATION : sends
  WORKSPACE ||--o{ API_TOKEN : "lets programs in"
  WORKSPACE ||--o{ PROJECT : owns
  WORKSPACE ||--o{ AUDIT : owns
  WORKSPACE ||--o{ HISTORY : "who did what"
  PROJECT ||--o{ SCAN : "job and report"
  PROJECT ||--o{ COMPARISON : "job and report"
  PROJECT ||--o{ CONNECTION : "key, encrypted"
  PROJECT ||--o{ MESSAGE : "alert on its way"
  AUDIT ||--o{ SHARE_LINK : "until a date"
```

- A **job** is a scan, comparison or audit that waits or runs. It has no owner of its own: it is the project's or the
  audit's, and so the workspace's.
- **Files** (reports, pictures, uploaded orders, the logo) lie in folders named after the scan, audit, project or
  workspace they belong to. They are only sent through a page that has asked the database whose they are.
- A project name is unique within a workspace. Two workspaces can both have a *Demo shop*.

## Who may do what

| | viewer | analyst | owner | operator |
|---|:-:|:-:|:-:|:-:|
| read projects, audits, reports and problems | ✓ | ✓ | ✓ | ✓ |
| start audits and scans, change what is checked, approve it, compare orders | | ✓ | ✓ | ✓ |
| choose who gets alerts, share a report, see the deploy address and the share link | | ✓ | ✓ | ✓ |
| give a problem to somebody, read and write private notes, approve a report | | ✓ | ✓ | ✓ |
| connect a shop or GA4, delete projects and audits, set name and logo | | | ✓ | ✓ |
| invite and remove people, make API tokens, read the history | | | ✓ | ✓ |
| make, limit and delete workspaces, see the work of the whole server | | | | ✓ |

The **operator** is whoever runs the server and has its token (`TAGPROOF_API_TOKEN`). The token opens every workspace, so
it belongs in a password manager and nowhere else. Somebody who can read the disk of the server can read everything too.

The role is looked up for every request, in the workspace of the thing that is asked for. The rules are one table,
[`routes.go`](../server/internal/api/routes.go), used for the pages, the API and the files alike. What somebody may not
do is also left out of their pages. A viewer's page of a project is a page of its own: what is
wrong in plain words, what that means for the shop, since when, and the report. *See it as your client* on a project shows
it to analysts and owners; the link changes nothing and gives nobody more rights. What belongs to others answers *not found*, the same as what does not exist.

## Start with it

1. Open *About → Clients and teams on this server* and create a workspace.
2. On its *Team* page, invite its owner. With a mail server set up they get an email. Without one you get a link to send
   yourself. It works once, for seven days.
3. They choose a password and are in. From then on they invite the others.

### Let people sign up by themselves

Off unless you start the server with `-signup` (or `TAGPROOF_SIGNUP=1`). Then */signup* asks for an email address and a website,
and whoever makes an account gets a workspace of their own and the first check of that site.

- With a mail server the address is proved first: the link works for a day, and the password is chosen behind it. The page answers
  the same whether the address has an account or not. Without a mail server the password is asked for at once, and the server
  starts like that only when its address is this machine.
- It needs `TAGPROOF_API_TOKEN`, and refuses `-audit-allow-private` and `-recon-allow-private`: strangers could reach your network.
  Webhooks for alerts can then only be public addresses, also the one in `TAGPROOF_NOTIFY`.
- Such a workspace runs one check at a time and has three waiting; change that on the page *Workspaces*. It sends 5 invitations an
  hour. **Test orders and test enquiries stay with the operator**, because they arrive at a real shop.
- 5 tries an hour from one place, 3 mails an hour to one address, 100 an hour in all.

What this does not do: there is no captcha and no payment, and nobody proves that the website is theirs. An account can write its
own steps, so it can make a browser of your server click and type on any public site. Look at the page *Workspaces* now and
then, delete what does not belong there, and read [when not to share a server](#when-not-to-share-a-server) first.

*Your account → Delete the account* takes everything along that only this person was in.

A person can be in several workspaces with the same account and a different role in each. They switch at the top of the
page.

| | |
|---|---|
| Session | 12 hours, or 30 days with *keep me signed in*. Signing out ends it on the server |
| Password | 10 characters or more, stored as PBKDF2-SHA256 with 600,000 rounds. A new one signs out all other devices |
| Forgotten | *Forgotten your password?* sends a link for one hour. Without a mail server the operator makes that link on the page *Workspaces*. An owner cannot: they could take over an account that is in another client's workspace too |
| Wrong tries | five from one address on the network, or for one account, stop the sign-in for a minute |
| Taken away | a changed role, a removed person, a deleted API token and a share link that was turned off count from the next request on |
| Deleted by its owner | the workspaces nobody else is in go with the account. Whoever is the only owner of one with others in it makes somebody else an owner first |
| History | who did what on the *Team* page: the last 5,000 lines, or as long as `-keep-days`. What was deleted appears with its number only |

A program gets an **API token** on the *Team* page, with a role. It works for that workspace only. With the token of the
server, a program names the workspace in the header `X-TagProof-Workspace: 2`; without it, it works in the first one.

What visitors start on the public page (`-public-audit`) belongs to the first workspace.

## Share the work

*Projects → Open problems* lists what is open in every shop, what is yours, and what nobody looks after. Under each
problem, and on the page of an audit, you

- give it to a member who may work on it. With a mail server set up they get an email. Whoever leaves, or may only read
  from now on, loses it, and it is nobody's again
- write notes for your team. A viewer does not see them, nor who looks after what, and neither does a report, a share
  link or an alert. Whoever wrote a note can delete it, and so can an owner

A problem that is repaired and comes back is the same problem: the notes from last time are there.

A report goes out like this, and *What was done* on the audit says who did each step and when:

1. somebody reads it and presses *I read it, it can go out*. TagProof does not insist on it: a link can be made without
2. *Create a share link*, for 7, 30 or 90 days. The report carries your name and logo
3. after the repair, *Check again* makes a new report next to the old one
4. *Turn the link off* stops it at once

## Limits

On the page *Workspaces* the operator sets for each one how many scans and audits run at once and how many audits may
wait. Without limits the workspaces still take turns: a client who starts fifty audits does not hold up the next one.

## When not to share a server

Workspaces keep people apart, by the rules above. They do not keep the browsers apart that open the websites: all of them
run as the same user of the same machine. If a client's contract asks for separation, or the sites that are checked are
not trusted, [give that client a server of its own](pilots.md).

There is no sign-in with Google or a company account, no second factor, and no role for one project only.

## Move one client away or end the service

*Workspaces → End the service for …* deletes the projects, audits, reports, stored keys, people and history of a
workspace. People who are in no other workspace lose their account. Backups still hold all of it until you delete them.

There is no export of a single workspace. To move one client, restore a backup on a new server and delete the other
workspaces there.

## Why SQLite

One file, nothing to install, and a backup that is one file as well. It stays as long as one server is enough, because
only one process may write. What it did on a Windows laptop on 27 December 2026,
with 20 workspaces, 200 shops and 100,000 scans (168 MB), before → after pages stopped waiting for the scans that write:

| | one person, one scan at a time | 20 people who click as fast as the answers come, 4 scans at a time |
|---|---|---|
| list of 10 shops, half of the answers within | 0.10 → 0.02 s | 0.84 → 0.13 s |
| the same, 95 of 100 within | 0.12 → 0.03 s | 1.08 → 0.21 s |
| page of a shop, 95 of 100 within | 0.04 → 0.03 s | 0.39 → 0.13 s |
| pages in a second | 26 → 94 | 55 → 308 |
| scans started, evaluated and saved in a second | 29 → 37 | 17 → 15 |
| failed or refused | 0 | 0 |

The right column is far more than 20 agencies do: people read a page before they open the next. 200 shops that are
checked every hour are one scan in 18 seconds.

`TAGPROOF_LOAD=1 go test ./internal/api -run TestLoad -v` in `server` repeats it. Numbers from another machine will differ.

A scan takes minutes in the browser and some hundredths of a second in the database, so the browsers are the limit long before the
database is. It would be time for PostgreSQL when one of these is true:

- scans have to run on more than one machine, or the service has to survive the loss of one
- pages of a normal day take more than half a second (95 of 100), measured on the page *This server* or with the test above
- the database outgrows what can be copied and checked within the time you may lose
