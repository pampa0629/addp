#!/usr/bin/env bash
# Playwright invokes apt-get via sudo, which need not inherit APT_CONFIG.
# Scope the override to this install on a disposable GitHub Linux runner.
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_OS:-} == Linux && $# == 1 ]]
test -s /etc/apt/sources.list.d/ubuntu.sources

config=$(sudo mktemp /etc/apt/apt.conf.d/99addp-playwright-XXXXXXXX)
trap 'sudo rm -f -- "$config"' EXIT
sudo tee "$config" >/dev/null <<'APT'
Dir::Etc::sourcelist "/etc/apt/sources.list.d/ubuntu.sources";
Dir::Etc::sourceparts "-";
APT::Get::List-Cleanup "false";
APT::Update::Error-Mode "any";
APT

bash --noprofile --norc -eo pipefail "$1"
