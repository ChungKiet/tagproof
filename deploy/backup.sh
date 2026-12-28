#!/usr/bin/env bash
# One file with the database and all reports, read back once, in /var/backups/tagproof. A week of them is kept.
set -euo pipefail
umask 077
box=$(docker ps -q --filter label=com.docker.compose.project=tagproof --filter label=com.docker.compose.service=tagproof)
[ -n "$box" ] || { echo "TagProof is not running" >&2; exit 1; }
file=/var/backups/tagproof/tagproof-$(date -u +%Y%m%d-%H%M%S).tar.gz
mkdir -p /var/backups/tagproof
docker exec "$box" sh -c 'mkdir -p /data/backups && rm -f /data/backups/nightly.tar.gz && tagproof-server backup /data/backups/nightly.tar.gz && tagproof-server check-backup /data/backups/nightly.tar.gz'
docker cp "$box:/data/backups/nightly.tar.gz" /var/backups/tagproof/unfinished
mv /var/backups/tagproof/unfinished "$file"
docker exec "$box" rm -f /data/backups/nightly.tar.gz
# Only now, with a new one in place, the old ones go.
find /var/backups/tagproof -name 'tagproof-*.tar.gz' -mtime +7 -delete
echo "$file"
