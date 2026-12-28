#!/usr/bin/env bash
# What deploy/azure.sh asks of Azure, with an az and an ssh that only write down what they were told. No account is used.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd); box=$(mktemp -d); mkdir -p "$box/bin" "$box/home/.ssh"
export HOME=$box/home PATH=$box/bin:$PATH BOX=$box TRIES=1
cat > "$box/bin/az" <<'FAKE'
#!/usr/bin/env bash
echo "az $*" >> "$BOX/calls"
case "$*" in
  "vm list "*) cat "$BOX/group" 2>/dev/null || true;;
  "vm show "*) echo 203.0.113.7;;
  "policy "*) printf '%b' "${MAY:-}";;
  "vm create "*)
    for a in "$@"; do [ "${last:-}" = -l ] && region=$a; [ "${last:-}" = --size ] && size=$a; last=$a; done
    [ "$region/$size" = "$GIVES" ] || { echo "SkuNotAvailable in $region" >&2; exit 1; }
    [ "$last" = --validate ] || { echo "tagproof-$region" > "$BOX/group"; echo k > "$HOME/.ssh/id_rsa"; };;
esac
FAKE
cat > "$box/bin/ssh" <<'FAKE'
#!/usr/bin/env bash
echo "ssh $*" >> "$BOX/calls"
FAKE
cat > "$box/bin/ssh-keygen" <<'FAKE'
#!/usr/bin/env bash
echo new > "$HOME/.ssh/id_rsa"; echo new-public > "$HOME/.ssh/id_rsa.pub"
FAKE
chmod +x "$box"/bin/*
run() { : > "$box/calls"; bash "$root/deploy/azure.sh" "$@" > "$box/out" 2>&1; }
want() { grep -qF -- "$2" "$box/$1" || { echo "::error title=Failed::no \"$2\" in $1: $(tr '\n' '|' < "$box/$1")"; exit 1; }; }
never() { if grep -qF -- "$2" "$box/$1"; then echo "::error title=Failed::\"$2\" in $1"; exit 1; fi; }

if run stop; then exit 1; fi; want out "There is no server yet"
if MAY='uaenorth\n' GIVES=none run; then exit 1; fi
want out "SkuNotAvailable in uaenorth"; never calls "ssh "; echo "✓ says what Azure answered when no region gives a machine"
export MAY='Poland Central\nkoreacentral\nswedencentral\n' GIVES=koreacentral/Standard_B2ls_v2
run; want out "This account may use: koreacentral polandcentral swedencentral"; never calls "-l southeastasia"
want calls "--size Standard_B2als_v2"; want calls "open-port -g tagproof-koreacentral"; want calls "sudo bash tagproof/deploy/setup.sh"; echo "✓ takes the first allowed region and size that there is"
run; never calls "vm create"; want calls "pull -q --ff-only"; echo "✓ the second time it updates what is there"
mv "$HOME/.ssh/id_rsa" "$HOME/.ssh/lost"
run token; want calls "--ssh-key-value new-public"; want calls "tagproof@203.0.113.7 sudo grep API_TOKEN"; echo "✓ a forgotten key is replaced"
run stop; want calls "vm deallocate -g tagproof-koreacentral"; run start; want calls "vm start"; echo "✓ stops and starts"
if run nonsense; then exit 1; fi; echo "✓ refuses what it does not know"
