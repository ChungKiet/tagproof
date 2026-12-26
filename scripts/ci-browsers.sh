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
root timeout -k 10 300 npx playwright install-deps "$@" || {
  echo "::warning::again: packages of the system"
  root dpkg --configure -a
  root timeout -k 10 420 npx playwright install-deps "$@"
}
