#!/usr/bin/env bash
# Disposable PostgreSQL SQL ETL and field lineage acceptance on GitHub Hosted.
# ADDP_ONLINE_SUITES=transfer-relational-sql-etl
# ADDP_ONLINE_SUITES=transfer-delimited-headers
# ADDP_ONLINE_RUNNER=github-hosted-linux-x86_64
set -euo pipefail
SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)
ROOT_DIR=$(cd "$SCRIPT_DIR/../.." && pwd -P)
ONLINE_SUITE=${ONLINE_SUITE_INPUT:-transfer-relational-sql-etl}
case "$ONLINE_SUITE" in
  transfer-relational-sql-etl|transfer-delimited-headers) ;;
  *) echo 'Unsupported Hosted Transfer suite' >&2; exit 1 ;;
esac
HOSTED_FIXTURE_CONTAINERS=(addp-transfer-online-disposable addp-transfer-mongodb-online-disposable addp-transfer-doris-online-disposable addp-transfer-clickhouse-online-disposable addp-transfer-upload-online-disposable addp-transfer-rustfs-online-disposable)
stop_online_fixture() {
  run_logged bash business/scripts/online-transfer-relational-sql-etl-fixture.sh stop
}
source "$ROOT_DIR/scripts/utils/hosted-online.sh"
[ -n "${GITHUB_RUN_ID:-}" ] && [ -n "${GITHUB_RUN_ATTEMPT:-}" ] || fail 'GitHub run ID and attempt are required before fixture startup'
export ADDP_ONLINE_TEST_RUN_ID="transfer-${GITHUB_RUN_ID:?}-${GITHUB_RUN_ATTEMPT:?}"
export ORCHESTRATOR_URL=http://127.0.0.1:8084 MONITOR_URL=http://127.0.0.1:8100
export CONSOLE_URL=http://127.0.0.1:5170
export SECURITY_URL=http://127.0.0.1:8194
export ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE="$ADDP_ONLINE_SECRET_DIR/transfer-engine.json"
export ADDP_ONLINE_FIXTURE_MONGODB_ENGINE_DESCRIPTOR_FILE="$ADDP_ONLINE_SECRET_DIR/transfer-mongodb-engine.json"
infra_owned=1
hosted_start_platform_infra
ADDP_ONLINE_SCAN_POSTGRES_ID=$(docker inspect --format '{{.Id}}' addp-postgres)
[[ "$ADDP_ONLINE_SCAN_POSTGRES_ID" =~ ^[0-9a-f]{64}$ ]] || fail 'Hosted scan requires the exact Infra PostgreSQL container ID'
export ADDP_ONLINE_SCAN_POSTGRES_ID
fixture_owned=1
run_logged bash business/scripts/online-transfer-relational-sql-etl-fixture.sh start
application_owned=1
# Owners require the initial Security protection projection before data reads.
hosted_start_native_modules -security -transfer -manager -develop -orchestrator -monitor
run_logged npm --prefix console/frontend exec -- playwright install --with-deps chromium
run_logged bash -c 'cd system/backend && go run ./cmd/online-test-fixture --suite transfer-relational-sql-etl --wait-protection-owners manager,transfer,develop --output "$1"' _ "$IDENTITY_ENV"
source "$IDENTITY_ENV"
run_logged python3 scripts/test/online-engine-registration.py \
  --descriptor "$ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE" --output "$ENGINE_RESULT_ENV"
source "$ENGINE_RESULT_ENV"
export ADDP_ONLINE_TEST_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID"
export ADDP_ONLINE_TEST_ENGINE_NAME='Hosted Transfer PostgreSQL'
MONGODB_ENGINE_RESULT_ENV="$ADDP_ONLINE_SECRET_DIR/transfer-mongodb-engine.env"
run_logged python3 scripts/test/online-engine-registration.py \
  --descriptor "$ADDP_ONLINE_FIXTURE_MONGODB_ENGINE_DESCRIPTOR_FILE" --output "$MONGODB_ENGINE_RESULT_ENV"
source "$MONGODB_ENGINE_RESULT_ENV"
export ADDP_ONLINE_TEST_MONGODB_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID"
export ADDP_ONLINE_TEST_MONGODB_ENGINE_NAME='Hosted Transfer MongoDB'
for target_type in doris clickhouse; do
  target_result="$ADDP_ONLINE_SECRET_DIR/transfer-$target_type-engine.env"
  run_logged python3 scripts/test/online-engine-registration.py \
    --descriptor "$ADDP_ONLINE_SECRET_DIR/transfer-$target_type-engine.json" --output "$target_result"
  source "$target_result"
  if [ "$target_type" = doris ]; then
    export ADDP_ONLINE_TEST_DORIS_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID"
  else
    export ADDP_ONLINE_TEST_CLICKHOUSE_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID"
  fi
done
MINIO_ENGINE_RESULT_ENV="$ADDP_ONLINE_SECRET_DIR/transfer-minio-engine.env"
run_logged python3 scripts/test/online-engine-registration.py \
  --descriptor "$ADDP_ONLINE_SECRET_DIR/transfer-minio-engine.json" --output "$MINIO_ENGINE_RESULT_ENV"
source "$MINIO_ENGINE_RESULT_ENV"
export ADDP_ONLINE_TRANSFER_MINIO_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID"
RUSTFS_ENGINE_RESULT_ENV="$ADDP_ONLINE_SECRET_DIR/transfer-rustfs-engine.env"
run_logged python3 scripts/test/online-engine-registration.py \
  --descriptor "$ADDP_ONLINE_SECRET_DIR/transfer-rustfs-engine.json" --output "$RUSTFS_ENGINE_RESULT_ENV"
source "$RUSTFS_ENGINE_RESULT_ENV"
export ADDP_ONLINE_TEST_RUSTFS_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID"
unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN
run_logged make test-online "ONLINE_SUITE=$ONLINE_SUITE"
if [ "$ONLINE_SUITE" = transfer-relational-sql-etl ]; then
  run_logged bash business/scripts/online-transfer-relational-sql-etl-fixture.sh verify
fi
