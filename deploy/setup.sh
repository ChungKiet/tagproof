#!/usr/bin/env bash
# Puts TagProof on a server with Ubuntu, with HTTPS and a backup every night. Run it again to update.
#   sudo bash deploy/setup.sh                       # address made from the IP of the server
#   sudo bash deploy/setup.sh qa.example.com        # your own domain; it must point to this server first
#   sudo bash deploy/setup.sh mail                  # asks for a mail account, then people can sign up by themselves
set -euo pipefail
[ "$(id -u)" = 0 ] || { echo "Run it with sudo." >&2; exit 1; }
here=$(cd "$(dirname "$0")" && pwd); conf=/etc/tagproof/env
umask 077; mkdir -p /etc/tagproof; touch "$conf"; chmod 600 "$conf"
get() { sed -n "s/^$1='\(.*\)'$/\1/p" "$conf" | tail -n 1; }
put() {
  case $2 in *\'*|*$'\n'*) echo "$1 must not contain a single quote." >&2; exit 1;; esac
  { grep -v "^$1=" "$conf" || true; printf "%s='%s'\n" "$1" "$2"; } > "$conf.new"; mv "$conf.new" "$conf"
}

domain=$(get TAGPROOF_DOMAIN)
if [ "${1:-}" = mail ]; then
  read -rp "Mail server (for example smtp-relay.brevo.com): " host; read -rp "Port [587]: " port; read -rp "User: " user
  read -rsp "Password or key (not shown): " password; echo; read -rp "Sender address: " from
  [ -n "$host" ] && [ -n "$from" ] || { echo "Mail server and sender are needed." >&2; exit 1; }
  put TAGPROOF_SMTP_HOST "$host"; put TAGPROOF_SMTP_PORT "${port:-587}"; put TAGPROOF_SMTP_USER "$user"
  put TAGPROOF_SMTP_PASSWORD "$password"; put TAGPROOF_SMTP_FROM "$from"; put TAGPROOF_SIGNUP 1
elif [ -n "${1:-}" ]; then domain=$1
fi
if [ -z "$domain" ]; then
  ip=$(curl -sf -m 3 -H "Metadata-Flavor: Google" http://169.254.169.254/computeMetadata/v1/instance/network-interfaces/0/access-configs/0/external-ip || curl -sf -m 10 https://api.ipify.org || true)
  [[ $ip =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "The public address of this server was not found. Give a domain: sudo bash $0 qa.example.com" >&2; exit 1; }
  domain=${ip//./-}.sslip.io
fi
[[ $domain =~ ^[A-Za-z0-9.-]+$ ]] || { echo "\"$domain\" is not a domain. Type it without https:// and without a slash." >&2; exit 1; }
put TAGPROOF_DOMAIN "$domain"; put TAGPROOF_PUBLIC_URL "https://$domain"
[ -n "$(get TAGPROOF_API_TOKEN)" ] || put TAGPROOF_API_TOKEN "$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')"
[ -n "$(get TAGPROOF_PUBLIC_AUDIT)" ] || put TAGPROOF_PUBLIC_AUDIT 1
[ -n "$(get TAGPROOF_KEEP_DAYS)" ] || put TAGPROOF_KEEP_DAYS 60

if ! docker compose version >/dev/null 2>&1; then
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -q; apt-get install -yq docker.io docker-compose-v2 docker-buildx
fi
# Room for a page that is made to be huge.
if [ "$(swapon --noheadings | wc -l)" = 0 ] && [ ! -e /swapfile ]; then
  fallocate -l 4G /swapfile; mkswap /swapfile >/dev/null; swapon /swapfile; echo '/swapfile none swap sw 0 0' >> /etc/fstab
fi

# A cloud hands the keys of its machine to whoever asks this address from inside. TagProof opens pages of strangers and
# refuses private addresses itself; this is the second lock. 168.63.129.16 is the same on Azure. Port 53 stays open: names
# are looked up there.
cat > /etc/systemd/system/tagproof-guard.service <<'UNIT'
[Unit]
Description=Keep containers away from the metadata of the cloud
After=docker.service
PartOf=docker.service
[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/bin/sh -c 'for ip in 169.254.169.254 168.63.129.16; do iptables -C DOCKER-USER -d $$ip -p tcp ! --dport 53 -j DROP 2>/dev/null || iptables -I DOCKER-USER -d $$ip -p tcp ! --dport 53 -j DROP || exit 1; done'
[Install]
WantedBy=docker.service multi-user.target
UNIT
install -m 755 "$here/backup.sh" /usr/local/sbin/tagproof-backup
cat > /etc/systemd/system/tagproof-backup.service <<'UNIT'
[Unit]
Description=Backup of TagProof
[Service]
Type=oneshot
ExecStart=/usr/local/sbin/tagproof-backup
UNIT
cat > /etc/systemd/system/tagproof-backup.timer <<'UNIT'
[Unit]
Description=Backup of TagProof every night
[Timer]
OnCalendar=*-*-* 19:30:00 UTC
Persistent=true
[Install]
WantedBy=timers.target
UNIT
systemctl daemon-reload; systemctl enable -q tagproof-guard.service tagproof-backup.timer
systemctl restart tagproof-guard.service; systemctl start tagproof-backup.timer

total=$(awk '/MemTotal/ {print int($2/1024)}' /proc/meminfo)
[ "$total" -ge 3500 ] || echo "Warning: this server has $total MB of memory. One check can need 1.5 GB, plan 4 GB." >&2
TAGPROOF_VOLUME=$(get TAGPROOF_VOLUME); export TAGPROOF_VOLUME
export TAGPROOF_DOMAIN=$domain TAGPROOF_MEMORY=$((total > 6000 ? total - 1500 : total * 3 / 4))m
TAGPROOF_VERSION=$(git -c safe.directory='*' -C "$here" rev-parse --short HEAD 2>/dev/null || echo dev); export TAGPROOF_VERSION
chmod 644 "$here/Caddyfile"
docker compose -f "$here/compose.yml" build
docker compose -f "$here/compose.yml" up -d --remove-orphans
box=$(docker compose -f "$here/compose.yml" ps -q tagproof)
for _ in $(seq 1 60); do docker exec "$box" node -e 'fetch("http://127.0.0.1:8080/healthz").then((r)=>process.exit(r.ok?0:1),()=>process.exit(1))' && ok=1 && break; sleep 1; done
[ -n "${ok:-}" ] || { docker logs --tail 30 "$box" >&2; echo "TagProof did not start." >&2; exit 1; }
docker image prune -f >/dev/null

echo
echo "TagProof runs: https://$domain"
echo "The first visit can take a minute, until the certificate is there."
echo "Sign in the first time with the token of the server. It opens everything, so keep it to yourself:"
echo "  sudo grep API_TOKEN $conf"
if [ -n "$(get TAGPROOF_SIGNUP)" ]; then echo "People can make an account at https://$domain/signup"
else echo "To let people sign up by themselves, run: sudo bash $here/setup.sh mail"; echo "Until then, invite them on https://$domain/team and send them the link yourself."; fi
