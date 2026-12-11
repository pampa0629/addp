#!/usr/bin/env bash
# ADDP_ONLINE_SUITES=starrocks-consumer-flow
# ADDP_ONLINE_SUITES=trino-consumer-flow
# ADDP_ONLINE_SUITES=doris-consumer-flow
# ADDP_ONLINE_SUITES=clickhouse-consumer-flow
# ADDP_ONLINE_SUITES=oracle-consumer-flow
# ADDP_ONLINE_SUITES=opengauss-source-grants
# ADDP_ONLINE_RUNNER=github-hosted-linux-x86_64
set -euo pipefail
SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)
ROOT_DIR=$(cd "$SCRIPT_DIR/../.." && pwd -P)
ONLINE_SUITE=${ONLINE_SUITE_INPUT:?}
case "$ONLINE_SUITE" in
  trino-consumer-flow) engine_type=trino; HOSTED_FIXTURE_CONTAINERS=(business-trino) ;;
  starrocks-consumer-flow) engine_type=starrocks; HOSTED_FIXTURE_CONTAINERS=() ;;
  doris-consumer-flow) engine_type=doris; HOSTED_FIXTURE_CONTAINERS=(addp-doris-source-online) ;;
  clickhouse-consumer-flow) engine_type=clickhouse; HOSTED_FIXTURE_CONTAINERS=(addp-clickhouse-source-online) ;;
  oracle-consumer-flow) engine_type=oracle; HOSTED_FIXTURE_CONTAINERS=(addp-oracle-source-online) ;;
  opengauss-source-grants)
    engine_type=opengauss
    source "$ROOT_DIR/scripts/lib/opengauss-official-media.sh"
    HOSTED_FIXTURE_CONTAINERS=(addp-opengauss-online-disposable)
    HOSTED_FIXTURE_IMAGES=("$OPENGAUSS_OFFICIAL_IMAGE")
    ;;
  *) exit 2 ;;
esac
grants_cleaned=0
before_online_application_stop() {
  if [ "$engine_type" = trino ]; then
    if [ -f "$ADDP_ONLINE_SECRET_DIR/trino/grants.json" ]; then
      run_logged bash -c 'source "$1"; python3 -m scripts.test.trino-admission --online cleanup' _ "$IDENTITY_ENV" || return 1
    fi
    return 0
  fi
  if [ "$grants_cleaned" -eq 0 ] && [ -f "$ADDP_ONLINE_SECRET_DIR/readonly-sql-grants.json" ]; then
    run_logged bash -c 'source "$1"; python3 -m scripts.test.readonly-sql-consumer-flow-online --engine-type "$2" cleanup' _ "$IDENTITY_ENV" "$engine_type" || return
    grants_cleaned=1
  fi
}
stop_online_fixture() {
  if [ "$engine_type" = trino ]; then
    run_logged python3 -m scripts.test.trino-admission --online stop || return 1
    return 0
  fi
  if [ "$engine_type" = opengauss ]; then
    run_logged bash business/scripts/online-opengauss-consumer-fixture.sh stop || return "$?"
    return 0
  fi
  if [ "$engine_type" != starrocks ]; then
    run_logged bash "scripts/test/common-$engine_type-decimal-gate.sh" online-stop || return 1
    return 0
  fi
  run_logged python3 business/starrocks/admission.py stop
  local evidence
  for evidence in facts backend-readiness business-lifecycle business-launch cleanup; do
    [ ! -f "$ADDP_ONLINE_SECRET_DIR/$evidence.json" ] || cp "$ADDP_ONLINE_SECRET_DIR/$evidence.json" "$ADDP_ONLINE_ARTIFACT_DIR/starrocks-$evidence.json"
  done
}
source "$ROOT_DIR/scripts/utils/hosted-online.sh"
export ADDP_STARROCKS_ADMISSION_DIR="$ADDP_ONLINE_SECRET_DIR"
export CONSOLE_URL=http://127.0.0.1:5170
export DEVELOP_URL=http://127.0.0.1:8185
export SECURITY_URL=http://127.0.0.1:8194
infra_owned=1
hosted_start_platform_infra
fixture_owned=1
if [ "$engine_type" = trino ]; then
  run_logged python3 -m scripts.test.trino-admission --online start
  export DEVELOP_TRINO_CALLBACK_TLS_DIR="$ADDP_ONLINE_SECRET_DIR/trino/certs"
  DEVELOP_TRINO_CALLBACK_LISTEN=$(cat "$ADDP_ONLINE_SECRET_DIR/trino/callback-listen")
  export DEVELOP_TRINO_CALLBACK_LISTEN SSL_CERT_FILE="$DEVELOP_TRINO_CALLBACK_TLS_DIR/client-ca.crt"
  application_owned=1
  hosted_start_native_modules -security -meta -manager -develop
  run_logged npm --prefix console/frontend exec -- playwright install --with-deps chromium
  run_logged bash -c 'cd system/backend && go run ./cmd/online-test-fixture --suite "$2" --wait-protection-owners manager,develop --output "$1"' _ "$IDENTITY_ENV" "$ONLINE_SUITE"
  source "$IDENTITY_ENV"
  run_logged python3 -m scripts.test.trino-admission --online prepare
  unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN
  run_logged make test-online "ONLINE_SUITE=$ONLINE_SUITE"
  run_logged python3 -m scripts.test.trino-admission --online rotate
  run_logged python3 -m scripts.test.trino-admission --online rotation-blocked
  run_logged bash -c 'source "$1"; python3 -m scripts.test.trino-admission --online approve-rotation' _ "$IDENTITY_ENV"
  run_logged python3 -m scripts.test.trino-admission --online rotation-recovered
  run_logged python3 -m scripts.test.trino-admission --online stop-worker
  # Recover the owned Worker even if its unavailable assertion fails, so the
  # independent stale-binding and revocation checks still produce evidence.
  trino_worker_status=0
  run_logged python3 -m scripts.test.trino-admission --online worker-unavailable || trino_worker_status=$?
  run_logged python3 -m scripts.test.trino-admission --online rejoin-worker
  run_logged python3 -m scripts.test.trino-admission --online worker-recovered
  run_logged bash -c 'source "$1"; python3 -m scripts.test.trino-admission --online advance-source-version' _ "$IDENTITY_ENV"
  run_logged python3 -m scripts.test.trino-admission --online source-binding-stale
  run_logged bash -c 'source "$1"; python3 -m scripts.test.trino-admission --online approve-source-version' _ "$IDENTITY_ENV"
  run_logged python3 -m scripts.test.trino-admission --online source-binding-recovered
  run_logged bash -c 'source "$1"; python3 -m scripts.test.trino-admission --online revoke' _ "$IDENTITY_ENV"
  run_logged python3 -m scripts.test.trino-admission --online denied
  exit "$trino_worker_status"
fi
if [ "$engine_type" = opengauss ]; then
  export ADDP_OPENGAUSS_MEDIA_CACHE="${RUNNER_TEMP}/addp-opengauss-media-cache"
  export ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE="$ADDP_ONLINE_SECRET_DIR/opengauss-engine.json"
  run_logged bash business/scripts/online-opengauss-consumer-fixture.sh start
elif [ "$engine_type" != starrocks ]; then
  run_logged bash "scripts/test/common-$engine_type-decimal-gate.sh" online-start
else
  run_logged python3 business/starrocks/admission.py start
  run_logged python3 business/starrocks/admission.py persistence
fi
application_owned=1
hosted_start_native_modules -security -manager -develop
if [ "$engine_type" = starrocks ]; then
  run_logged npm --prefix console/frontend exec -- playwright install --with-deps chromium
fi
run_logged bash -c 'cd system/backend && go run ./cmd/online-test-fixture --suite "$2" --wait-protection-owners manager,develop --output "$1"' _ "$IDENTITY_ENV" "$ONLINE_SUITE"
source "$IDENTITY_ENV"
run_logged python3 scripts/test/online-engine-registration.py --descriptor "$ADDP_ONLINE_SECRET_DIR/$engine_type-engine.json" --output "$ENGINE_RESULT_ENV"
source "$ENGINE_RESULT_ENV"
export ADDP_ONLINE_CONSUMER_ENGINE_ID
run_logged python3 -m scripts.test.readonly-sql-consumer-flow-online --engine-type "$engine_type" prepare
unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN
run_logged make test-online "ONLINE_SUITE=$ONLINE_SUITE"
before_online_application_stop
run_logged python3 -m scripts.test.readonly-sql-consumer-flow-online --engine-type "$engine_type" verify-revoked
