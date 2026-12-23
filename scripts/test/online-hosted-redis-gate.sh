#!/usr/bin/env bash
# Native Redis catalog, scan and Console preview acceptance on GitHub Hosted.
# ADDP_ONLINE_SUITES=redis-consumer-flow
# ADDP_ONLINE_RUNNER=github-hosted-linux-x86_64
set -euo pipefail
SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)
ROOT_DIR=$(cd "$SCRIPT_DIR/../.." && pwd -P)
ONLINE_SUITE=redis-consumer-flow
HOSTED_FIXTURE_CONTAINERS=(addp-redis-online-disposable)
data_access_preparation_started=0
data_access_cleanup_failed=0
before_online_application_stop() {
  [ "$data_access_preparation_started" -eq 1 ] || return 0
  [ "$data_access_cleanup_failed" -eq 0 ] || return 1
  data_access_cleanup_failed=1
  run_logged bash -c 'source "$1"; python3 scripts/test/redis-consumer-flow-online.py --cleanup-data-access' _ "$IDENTITY_ENV" || return 1
  data_access_preparation_started=0
  data_access_cleanup_failed=0
}
stop_online_fixture() {
  run_logged bash business/scripts/online-redis-consumer-fixture.sh stop
}
source "$ROOT_DIR/scripts/utils/hosted-online.sh"
export CONSOLE_URL=http://127.0.0.1:5170 SECURITY_URL=http://127.0.0.1:8194
export ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE="$ADDP_ONLINE_SECRET_DIR/redis-engine.json"
infra_owned=1
hosted_start_platform_infra
fixture_owned=1
run_logged bash business/scripts/online-redis-consumer-fixture.sh start
application_owned=1
hosted_start_native_modules -security -meta -manager
run_logged npm --prefix console/frontend exec -- playwright install --with-deps chromium
run_logged bash -c 'cd system/backend && go run ./cmd/online-test-fixture --suite redis-consumer-flow --wait-protection-owners manager --output "$1"' _ "$IDENTITY_ENV"
source "$IDENTITY_ENV"
run_logged python3 scripts/test/online-engine-registration.py \
  --descriptor "$ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE" --output "$ENGINE_RESULT_ENV"
source "$ENGINE_RESULT_ENV"
export ADDP_ONLINE_REDIS_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID"
data_access_preparation_started=1
run_logged python3 scripts/test/redis-consumer-flow-online.py --prepare-data-access
unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN
run_logged make test-online "ONLINE_SUITE=$ONLINE_SUITE"
# Exercise the root alone after the exact browser Grant has been withdrawn.
before_online_application_stop
run_logged bash -c 'source "$1"; python3 scripts/test/redis-consumer-flow-online.py --verify-root' _ "$IDENTITY_ENV"
