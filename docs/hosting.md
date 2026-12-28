# Put it on a server

One command sets up a server with Ubuntu 24.04: TagProof in a container, HTTPS, and a backup every night. The server needs
4 GB of memory (8 GB is comfortable), 30 GB of disk, a public IPv4 address, and ports 80 and 443 open. CI runs the whole setup
on x86. On Arm nobody has tried it yet.

No credit card? [Azure for Students](#azure-for-students).

## Google Cloud

New customers get $300 for 90 days. Then the server stops, unless you upgrade to a paid account. Look up what the machine costs
today in the [price calculator](https://cloud.google.com/products/calculator), and set a budget alert under *Billing*.

Open [Cloud Shell](https://shell.cloud.google.com), choose your project, and paste. The machine is in Singapore; take another
region if your people are elsewhere.

```bash
gcloud config set compute/region asia-southeast1
gcloud config set compute/zone asia-southeast1-b
gcloud services enable compute.googleapis.com
gcloud compute addresses create tagproof
gcloud compute firewall-rules create tagproof-web --allow=tcp:80,tcp:443,udp:443 --target-tags=tagproof
gcloud compute instances create tagproof --machine-type=e2-standard-2 \
  --image-family=ubuntu-2404-lts-amd64 --image-project=ubuntu-os-cloud \
  --boot-disk-size=30GB --boot-disk-type=pd-balanced \
  --address=tagproof --tags=tagproof --no-service-account --no-scopes
```

`--no-service-account` matters: a machine that opens the pages of strangers must not hold a key to your cloud.

Then, a minute later:

```bash
gcloud compute ssh tagproof --command="git clone https://github.com/ChungKiet/tagproof && sudo bash tagproof/deploy/setup.sh"
```

It ends with the address, made from the IP of the server (`https://34-1-2-3.sslip.io`), and says how to see the token for the
first sign-in. With any other provider, run the part between the quotes on the server.

## Azure for Students

$100 for 12 months without a credit card, for students with an address of their school. Sign up at
[azure.microsoft.com/free/students](https://azure.microsoft.com/free/students), open the
[portal](https://portal.azure.com), start *Cloud Shell* (the `>_` at the top) with *Bash*, and paste:

```bash
git clone https://github.com/ChungKiet/tagproof
bash tagproof/deploy/azure.sh
```

A student account may use a few regions only, and not the same ones for everybody. The script asks which, takes the first that has
a machine with two processors and 4 GB, and sets everything up.

The $100 do not last 12 months if the machine runs day and night. On 28 December 2026 the list prices of Microsoft were, for a month:

| | Southeast Asia | Central India |
|---|---|---|
| machine (`B2als_v2`) | $34.50 | $18.00 |
| disk (64 GB) and address | about $9 | about $9 |
| **$100 last** | **about 2 months** | **about 4 months** |

So stop it while nobody uses it. Disk and address go on costing, the machine does not, and the address stays the same:

```bash
bash tagproof/deploy/azure.sh stop
bash tagproof/deploy/azure.sh start
bash tagproof/deploy/azure.sh token    # for the first sign-in
```

When the $100 are used up, Azure stops everything. Look at *Cost Management* now and then, and copy a backup elsewhere before.
Where this page says `gcloud compute ssh tagproof`, use `bash tagproof/deploy/azure.sh shell`.

## Let people in

- **Without a mail account:** sign in with the token, open *Team*, invite somebody, and send them the link yourself.
- **With a mail account** people make their own account at `/signup`. Any provider with SMTP works:

```bash
gcloud compute ssh tagproof
sudo bash tagproof/deploy/setup.sh mail
```

## A domain of your own

Make an A record for the domain with the IP of the server. When `ping qa.example.com` shows that IP:

```bash
sudo bash tagproof/deploy/setup.sh qa.example.com
```

Links that were sent with the old address stop working.

## Look after it

| | |
|---|---|
| update | `cd tagproof && git pull && sudo bash deploy/setup.sh` |
| what it says | `sudo docker logs --tail 100 tagproof-tagproof-1` |
| settings | `/etc/tagproof/env`, then run `setup.sh` again |
| backup now | `sudo tagproof-backup` |

A week of backups is in `/var/backups/tagproof`, **on the same disk**. Copy them elsewhere: if the disk or the account is gone,
so are they. They do not hold the key of connected shops, so those have to be connected again after a move.

To move to another server, run `setup.sh` there and copy the newest backup to it as `backup.tar.gz`. It goes into a new volume,
and nothing is overwritten:

```bash
sudo docker run --rm --user root -v tagproof_moved:/data -v "$PWD/backup.tar.gz:/backup.tar.gz:ro" tagproof \
  sh -c 'tagproof-server restore -data /data /backup.tar.gz && chown -R pwuser /data'
echo "TAGPROOF_VOLUME='tagproof_moved'" | sudo tee -a /etc/tagproof/env
sudo bash tagproof/deploy/setup.sh
```

When you are done, delete the machine, the address and the firewall rule in the Google Cloud console, or the resource groups
`tagproof-...` in the portal of Azure. Until then they use up the credit.
