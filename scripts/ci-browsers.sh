#!/usr/bin/env bash
# Installs the browsers of Playwright and what they need, for CI: ci-browsers.sh chromium webkit
# Downloads hang now and then, and would hold a job for hours. Each part is ended after some minutes and tried once more.
set -euo pipefail

part() { # seconds, command
  local limit=$1; shift
  timeout -k 10 "$limit" "$@" || { echo "::warning::again: $*"; sleep 5; timeout -k 10 "$limit" "$@"; }
}

part 240 npx playwright install "$@"

# As root from the start, so that the time limit also reaches apt and leaves no lock behind.
export DEBIAN_FRONTEND=noninteractive
root() { sudo env "PATH=$PATH" "DEBIAN_FRONTEND=$DEBIAN_FRONTEND" "$@"; }
# A server of packages that says nothing is left after 15 seconds. What was loaded is kept from one try to the next.
printf 'Acquire::Retries "4";\nAcquire::http::Timeout "15";\nAcquire::https::Timeout "15";\n' | sudo tee /etc/apt/apt.conf.d/99-impatient >/dev/null
root timeout -k 10 240 npx playwright install-deps "$@" || {
  echo "::warning::again: packages of the system, without the mirror of the machine"
  # GitHub's machines ask the mirror of Azure first; the next in the list is Ubuntu itself.
  if grep -qv azure /etc/apt/apt-mirrors.txt 2>/dev/null; then sudo sed -i '/azure/d' /etc/apt/apt-mirrors.txt; fi
  root dpkg --configure -a
  root timeout -k 10 480 npx playwright install-deps "$@"
}
