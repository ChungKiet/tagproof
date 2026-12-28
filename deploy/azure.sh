#!/usr/bin/env bash
# Makes a server on Azure and sets TagProof up on it. For the Cloud Shell (Bash) of the Azure portal, see docs/hosting.md.
#   bash deploy/azure.sh          # make it, or update what is there
#   bash deploy/azure.sh stop     # the machine costs nothing while it is stopped, its disk and address still do
#   bash deploy/azure.sh start
#   bash deploy/azure.sh token    # shows the token for the first sign-in
#   bash deploy/azure.sh shell    # a command line on the server
# A student account may use a few regions only, others for everybody, and not every size of machine. So this asks first.
set -euo pipefail
vm=tagproof key=$HOME/.ssh/id_rsa
find_group() { az vm list --query "[?name=='$vm'].resourceGroup | [0]" -o tsv; }
address() { az vm show -d -g "$group" -n "$vm" --query publicIps -o tsv; }
group=$(find_group); [ "$group" != None ] || group=
need() { [ -n "$group" ] || { echo "There is no server yet. Run it without a word behind." >&2; exit 1; }; }
# The Cloud Shell can forget its files. Then a new key takes the place of the lost one.
connect() {
  if [ ! -f "$key" ]; then
    ssh-keygen -q -t rsa -b 4096 -N '' -f "$key"; az vm user update -g "$group" -n "$vm" -u tagproof --ssh-key-value "$(cat "$key.pub")" -o none
  fi
  ip=$(address)
}
on() { ssh -i "$key" -o StrictHostKeyChecking=accept-new -o ConnectTimeout=10 "tagproof@$ip" "$@"; }

case ${1:-} in
  stop) need; az vm deallocate -g "$group" -n "$vm" -o none; echo "Stopped."; exit;;
  start) need; az vm start -g "$group" -n "$vm" -o none; echo "Started: $(address)"; exit;;
  token) need; connect; on 'sudo grep API_TOKEN /etc/tagproof/env'; exit;;
  shell) need; connect; on; exit;;
  '') ;;
  *) echo "Use it with stop, start, token, shell, or nothing." >&2; exit 1;;
esac

if [ -z "$group" ]; then
  # The regions this account may use, those near Vietnam first. Without such a rule, all of these are tried.
  near="southeastasia malaysiawest indonesiacentral koreacentral japaneast eastasia centralindia australiaeast"
  may=$(az policy assignment list --query "[].parameters.listOfAllowedLocations.value[]" -o tsv 2>/dev/null | tr -d ' ' | tr '[:upper:]' '[:lower:]' | sort -u || true)
  regions=$near
  if [ -n "$may" ]; then
    regions=
    for r in $near; do if grep -qx "$r" <<<"$may"; then regions+="$r "; fi; done
    for r in $may; do case " $near " in *" $r "*) ;; *) regions+="$r ";; esac; done
    echo "This account may use: $regions"
  fi
  echo "Asking for machines and networks. The first time this takes a few minutes ..."
  az provider register -n Microsoft.Compute --wait -o none; az provider register -n Microsoft.Network --wait -o none
  log=$(mktemp)
  for region in $regions; do
    az group create -n "tagproof-$region" -l "$region" -o none 2>"$log" || continue
    for size in Standard_B2als_v2 Standard_B2ls_v2 Standard_B2s; do # two processors and 4 GB, the cheapest first
      echo "Trying $size in $region ..."
      create=(az vm create -g "tagproof-$region" -n "$vm" -l "$region" --size "$size" --image Ubuntu2404 --admin-username tagproof
        --generate-ssh-keys --os-disk-size-gb 64 --storage-sku StandardSSD_LRS --public-ip-sku Standard -o none)
      if "${create[@]}" --validate >/dev/null 2>"$log" && "${create[@]}" 2>"$log"; then group=tagproof-$region; break 2; fi
    done
  done
  [ -n "$group" ] || { echo "No region gave a machine. The last answer of Azure:" >&2; tail -c 1500 "$log" >&2; exit 1; }
fi
az vm open-port -g "$group" -n "$vm" --port 80,443 --priority 900 -o none

connect
echo "The server is $ip. Setting it up ..."
for _ in $(seq 1 "${TRIES:-30}"); do on true 2>/dev/null && up=1 && break; sleep 5; done
[ -n "${up:-}" ] || { echo "The server does not answer. Is it stopped? bash $0 start" >&2; exit 1; }
on 'if [ -d tagproof ]; then git -C tagproof pull -q --ff-only; else git clone -q https://github.com/ChungKiet/tagproof; fi && sudo bash tagproof/deploy/setup.sh'
echo "From here, the token is shown by: bash $0 token"
