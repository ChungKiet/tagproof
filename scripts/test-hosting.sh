#!/usr/bin/env bash
# Runs deploy/setup.sh for real, more than once, on a machine that is thrown away. Used by CI: it installs services.
set -euo pipefail
[ "${CI:-}" = true ] || { echo "Only for CI: it changes the machine." >&2; exit 1; }
box=tagproof-tagproof-1
fail() { trap - ERR; echo "::error title=Failed::$*"; docker logs --tail 20 "$box" 2>&1 || true; docker logs --tail 20 tagproof-caddy-1 2>&1 || true; exit 1; }
trap 'fail "line $LINENO: $BASH_COMMAND"' ERR
say() { echo "✓ $*"; }
web() { curl -sk --retry 20 --retry-delay 1 --retry-all-errors -f "$@"; }
code() { curl -sk -o /dev/null -w '%{http_code}' "$@"; }
setting() { sudo sed -n "s/^$1='\(.*\)'$/\1/p" /etc/tagproof/env; }

if sudo bash deploy/setup.sh 'https://x/' 2>/dev/null; then fail "took an address for a domain"; fi
# A fresh CI machine sometimes holds one of the two ports for a moment.
for _ in $(seq 1 30); do
  held=$(sudo ss -Htnap '( sport = :80 or sport = :443 )'); [ -n "$held" ] || break
  echo "waiting for port 80 and 443: $held"; sleep 2
done
sudo bash deploy/setup.sh localhost > "$RUNNER_TEMP/out" 2>&1 || fail "setup: $(tail -n 8 "$RUNNER_TEMP/out" | tr '\n' ' ')"
tail -n 8 "$RUNNER_TEMP/out"
token=$(setting TAGPROOF_API_TOKEN); auth="Authorization: Bearer $token"
[ ${#token} = 48 ] || fail "the token has ${#token} characters"
if grep -q "$token" "$RUNNER_TEMP/out"; then fail "the token is printed"; fi
[ "$(sudo stat -c %a /etc/tagproof/env)" = 600 ]; say "the token is made once, kept from others and not printed"
[ "$(web https://localhost/healthz)" = ok ]; say "answers over HTTPS"
[ "$(curl -s -o /dev/null -w '%{http_code} %{redirect_url}' http://localhost/)" = "308 https://localhost/" ]; say "plain HTTP is sent to HTTPS"
if curl -s -m 3 http://localhost:8080/healthz; then fail "reached past the proxy"; fi
[ "$(code https://localhost/api/projects)" = 401 ]
[ "$(code -H "$auth" https://localhost/api/projects)" = 200 ]; say "only the token opens it"
[ "$(code https://localhost/signup)" = 404 ]; say "nobody signs up before there is a mail account"

docker exec "$box" node -e 'fetch("https://example.com").then(()=>process.exit(0),()=>process.exit(1))'; say "sites are reached from inside"
for ip in 169.254.169.254 168.63.129.16; do
  hits() { sudo iptables -nvxL DOCKER-USER | awk -v ip="$ip" '$0 ~ ip {print $1}'; }
  before=$(hits)
  docker exec "$box" node -e 'const s=require("net").connect(80,process.argv[1]);s.on("connect",()=>process.exit(1));s.on("error",()=>process.exit(0));setTimeout(()=>process.exit(0),3000)' "$ip"
  [ "$(hits)" -gt "$before" ]
done; say "the metadata of the cloud is out of reach"

web -X POST -H "$auth" https://localhost/api/audits -d '{"url":"https://example.com/"}' >/dev/null
state() { web -H "$auth" https://localhost/api/audits/1 | jq -r "$1"; }
for _ in $(seq 1 100); do status=$(state .status); if [ "$status" = done ] || [ "$status" = error ]; then break; fi; sleep 3; done
[ "$status" = done ] || fail "the check ended with $status: $(state .message)"; say "checks a public site"

sudo systemctl start tagproof-backup.service
[ "$(sudo find /var/backups/tagproof -name 'tagproof-*.tar.gz' | wc -l)" = 1 ]; say "the backup of the night works"
printf 'smtp.example.com\n\nann\npa$$ "w#rd\nqa@example.com\n' | sudo bash deploy/setup.sh mail >/dev/null 2>&1
[ "$(setting TAGPROOF_API_TOKEN)" = "$token" ]
[ "$(state .status)" = done ]; say "an update keeps the token and the data"
[ "$(docker exec "$box" printenv TAGPROOF_SMTP_PASSWORD)" = 'pa$$ "w#rd' ]; say "the password of the mail account arrives as it was typed"
web https://localhost/signup > signup.html; grep -q 'Create an account' signup.html; say "with a mail account people can sign up"

# The move of docs/hosting.md: the backup goes into a new volume, the old one stays as it is.
sudo find /var/backups/tagproof -name 'tagproof-*.tar.gz' -exec cp {} backup.tar.gz \;
sudo docker run --rm --user root -v tagproof_moved:/data -v "$PWD/backup.tar.gz:/backup.tar.gz:ro" tagproof sh -c 'tagproof-server restore -data /data /backup.tar.gz && chown -R pwuser /data'
echo "TAGPROOF_VOLUME='tagproof_moved'" | sudo tee -a /etc/tagproof/env >/dev/null
sudo bash deploy/setup.sh >/dev/null 2>&1
[ "$(docker inspect -f '{{range .Mounts}}{{.Name}} {{end}}' "$box")" = "tagproof_moved " ]
[ "$(state .status)" = done ]; say "a backup opens on a new volume"

sudo systemctl restart docker
[ "$(web https://localhost/healthz)" = ok ]
sudo iptables -nL DOCKER-USER > rules; grep -q 169.254.169.254 rules; grep -q 168.63.129.16 rules; say "all of it is back after a restart"
