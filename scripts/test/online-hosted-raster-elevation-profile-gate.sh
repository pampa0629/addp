#!/usr/bin/env bash
# ADDP_ONLINE_SUITES=raster-elevation-profile-persistence
# ADDP_ONLINE_RUNNER=github-hosted-linux-x86_64
set -euo pipefail
SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)
exec bash "$SCRIPT_DIR/online-hosted-raster-sample-lines-gate.sh" --elevation-profile "$@"
