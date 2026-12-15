#!/usr/bin/env bash
# ADDP_T2_INPUT_FILES=scripts/infra/init-minio.sh scripts/test/manager-objectstore-gate.sh scripts/test/docker-compose.manager-postgres-t2.yml scripts/infra/Dockerfile.minio scripts/infra/minio-observation/ common/infra/objectstore/ common-python/ engines/jupyter/ scripts/test/module-platform-deployment.sh scripts/test/module-platform-startup.py scripts/infra/platform-database.sh scripts/prod/start.sh scripts/prod/prepare-module-databases.sh scripts/prod/system-meta-gateway.yml scripts/prod/release-images.py scripts/test/common-mysql-data-protection-gate.sh
# ADDP_T2_SERVICES=postgres
# ADDP_T2_REQUIRED_ENV=ADDP_TEST_POSTGRES_PORT,ADDP_TEST_POSTGRES_PASSWORD
# transfer-postgres-gate.sh - Run Transfer execution isolation, continuous events/fencing/recovery, protected export and target override integration (no PostGIS required).

set -euo pipefail

source_root=""
commit_replay=0
while [ "$#" -gt 0 ]; do
    case "$1" in
        --cdc-commit-replay) commit_replay=1; shift ;;
        --source-root)
            source_root="${2:?--source-root requires a checkout path}"
            shift 2
            ;;
        *) echo "usage: $0 [--source-root checkout] [--cdc-commit-replay]" >&2; exit 2 ;;
    esac
done

ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
SOURCE_ROOT=$(cd "${source_root:-$ROOT_DIR}" && pwd -P)
source_checkout=$(git -C "$SOURCE_ROOT" rev-parse --show-toplevel)
source_commit=$(git -C "$SOURCE_ROOT" rev-parse HEAD)
if [ "$source_checkout" != "$SOURCE_ROOT" ] ||
   ! git -C "$ROOT_DIR" merge-base --is-ancestor "$source_commit" HEAD ||
   ! [ -f "$SOURCE_ROOT/transfer/backend/go.mod" ] ||
   ! grep -qx 'module github.com/addp/transfer' "$SOURCE_ROOT/transfer/backend/go.mod"; then
    echo "--source-root must be an ADDP checkout whose commit belongs to this repository" >&2
    exit 2
fi

# Bash 3.2 can return the EXIT trap's success for a failed parameter expansion.
# Replay provisions its own database and never uses the shared test mapping.
if [[ $commit_replay == 0 ]]; then
    : "${ADDP_TEST_POSTGRES_PORT:?Set ADDP_TEST_POSTGRES_PORT to the verified PostgreSQL test service mapping}"
    : "${ADDP_TEST_POSTGRES_PASSWORD:?Set ADDP_TEST_POSTGRES_PASSWORD for the PostgreSQL test service}"
fi

WORK_DIR=$(mktemp -d "${TMPDIR:-/tmp}/addp-transfer-postgres.XXXXXX")
trap 'rm -rf "$WORK_DIR"' EXIT

if [[ $commit_replay == 1 ]]; then
    # Dedicated Infra, targets and broker. Never fall through to the shared test DSNs.
    umask 077
    project="addp-cdc-replay-$(openssl rand -hex 8)"
    ADDP_DATABASE_DEPLOY_PASSWORD=$(openssl rand -hex 24)
    PYTHON_GATE_MYSQL_ROOT_PASSWORD=$(openssl rand -hex 24)
    export ADDP_DATABASE_DEPLOY_PASSWORD PYTHON_GATE_MYSQL_ROOT_PASSWORD
    broker_port=$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])')
    base="$ROOT_DIR/scripts/test/docker-compose.agent-platform-database-t2.yml"
    cat >"$WORK_DIR/replay.yml" <<YAML
services:
  infra:
    extends:
      file: "$base"
      service: postgres
  broker:
    image: docker.redpanda.com/redpandadata/redpanda:v24.3.18@sha256:5c6bdbaf30c97de1ebc2ad417b7d02e0bdb5bf88e243bd3079d74bfde9c7754f
    ports: ["127.0.0.1:$broker_port:29092"]
    command: [redpanda, start, --mode=dev-container, --smp=1, --memory=512M, --overprovisioned,
              --kafka-addr=0.0.0.0:29092, --advertise-kafka-addr=127.0.0.1:$broker_port]
    healthcheck:
      test: ["CMD", "rpk", "cluster", "health", "--exit-when-healthy"]
      interval: 2s
      timeout: 5s
      retries: 30
YAML
    replay_compose() {
        docker compose --env-file /dev/null -p "$project" -f "$base" -f "$WORK_DIR/replay.yml" "$@"
    }
    cleanup_replay() {
        local result=$?
        replay_compose down -v --remove-orphans || result=1
        rm -rf "$WORK_DIR"
        exit "$result"
    }
    trap cleanup_replay EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
    replay_compose up -d --wait --wait-timeout 150 infra postgres mysql broker
    replay_port() {
        local addr
        addr=$(replay_compose port "$1" "$2")
        [[ $addr =~ ^127\.0\.0\.1:([0-9]+)$ ]] || return 1
        echo "${BASH_REMATCH[1]}"
    }
    ADDP_TEST_POSTGRES_PORT=$(replay_port infra 5432)
    ADDP_TEST_BUSINESS_POSTGRES_PORT=$(replay_port postgres 5432)
    ADDP_TEST_BUSINESS_MYSQL_PORT=$(replay_port mysql 3306)
    [[ $(replay_port broker 29092) == "$broker_port" ]]
    export ADDP_TEST_POSTGRES_PORT ADDP_TEST_BUSINESS_POSTGRES_PORT ADDP_TEST_BUSINESS_MYSQL_PORT
    export ADDP_TEST_POSTGRES_HOST=127.0.0.1 ADDP_TEST_BUSINESS_POSTGRES_HOST=127.0.0.1 ADDP_TEST_BUSINESS_MYSQL_HOST=127.0.0.1
    export ADDP_TEST_POSTGRES_USER=python_deploy ADDP_TEST_BUSINESS_POSTGRES_USER=python_deploy
    export ADDP_TEST_POSTGRES_DATABASE=addp_python_disposable ADDP_TEST_BUSINESS_POSTGRES_DATABASE=addp_python_disposable
    export ADDP_TEST_POSTGRES_PASSWORD="$ADDP_DATABASE_DEPLOY_PASSWORD" ADDP_TEST_BUSINESS_POSTGRES_PASSWORD="$ADDP_DATABASE_DEPLOY_PASSWORD"
    export ADDP_TEST_POSTGRES_SSLMODE=disable ADDP_TEST_BUSINESS_POSTGRES_SSLMODE=disable
    export ADDP_TEST_KAFKA_BOOTSTRAP_SERVERS="127.0.0.1:$broker_port"
    cd "$SOURCE_ROOT/transfer/backend"
    GOWORK=off ADDP_CDC_COMMIT_REPLAY=1 go test ./internal/continuous -run '^TestIntegrationCDCCommitReplay$' \
        -count=1 -v -timeout=3m 2>&1 | tee "$WORK_DIR/replay.log"
    if grep -q -- '--- SKIP:' "$WORK_DIR/replay.log"; then
        echo "CDC replay requires both database cases" >&2
        exit 1
    fi
    for target in postgresql mysql; do
        grep -Eq "^[[:space:]]*--- PASS: TestIntegrationCDCCommitReplay/$target " "$WORK_DIR/replay.log"
    done
    exit 0
fi

database=${ADDP_TEST_POSTGRES_DATABASE:-addp_test}
case "$database" in
    *test*|*disposable*) ;;
    *)
        echo "ADDP_TEST_POSTGRES_DATABASE must identify a disposable test database" >&2
        exit 1
        ;;
esac

source "$ROOT_DIR/scripts/infra/ports.sh"
addp_infra_verify_test_postgres_target "${ADDP_TEST_POSTGRES_HOST:-localhost}" "$ADDP_TEST_POSTGRES_PORT" "$database"

cd "$SOURCE_ROOT/transfer/backend"
ADDP_POSTGRES_INTEGRATION=1 \
    ADDP_TEST_POSTGRES_DATABASE="$database" \
    go test -p 1 ./internal/repository ./internal/protection ./internal/planner ./internal/service ./internal/capture \
    -run '^(TestIntegrationPostgresInfraObjectReferenceUpgrade|TestIntegrationPostgresCaptureReservation|TestIntegrationPostgresCaptureTargetConnectionAfterSourceChecks|TestIntegrationPostgresCDCBufferObservation|TestIntegrationPostgresCDCClaimedTargetApproval|TestIntegrationPostgresCDCMetricHistory|TestIntegrationPostgresCaptureHealthSchemaUpgrade|TestIntegrationPostgresCDCTaskList|TestIntegrationPostgresCDCRiskInventory|TestIntegrationPostgresRunApprovalAtomicity|TestIntegrationPostgresTransferCleanupRuntimeAtomicity|TestIntegrationPostgresScheduledAuthorizationClaim|TestIntegrationPostgresFileGDBClaimWaitsForSourceAuthorization|TestIntegrationPostgresExecutionEventsRemoveRetiredText|TestIntegrationPostgresContinuousExecutionEvents|TestIntegrationPostgresContinuousLeaseFencingAndCancellation|TestIntegrationPostgresContinuousAutomaticRecoveryCreatesNewExecution|TestIntegrationPostgresContinuousRecoveryBackoffAndCircuitBreaker|TestIntegrationPostgresPendingSchemaChangePreventsLeaseExpiryRecovery|TestIntegrationPostgresSchemaChangeSourceReinspection|TestIntegrationPostgresBoundedExportMasksBeforeTargetWrite|TestIntegrationPostgresExportArtifactProtection|TestIntegrationPlannerTargetOverrideAppendsOnlyToExistingPostgresTable|TestIntegrationPlannerMultiSourceQueryFieldLineage|TestIntegrationPlannerWriteDefinitionBeforeReplace|TestIntegrationPlannerDelimitedHeaderBeforeReplace|TestIntegrationPlannerJSONLinesToPostgres|TestIntegrationPlannerTargetPreparationOutcomes|TestIntegrationPostgresTargetProductionReceipts|TestIntegrationPostgresProductionMetadataSerialization|TestIntegrationPostgresInitialAuthorizationContinuation)$' \
    -count=1 -v 2>&1 | tee "$WORK_DIR/transfer.log"
if grep -q -- '--- SKIP:' "$WORK_DIR/transfer.log"; then
    echo "Transfer PostgreSQL gate refuses skipped tests" >&2
    exit 1
fi

ADDP_POSTGRES_INTEGRATION=1 ADDP_TEST_POSTGRES_DATABASE="$database" \
    go test ./internal/api -run '^(TestIntegrationPostgresTransferExecutionReadIsolation|TestIntegrationPostgresProductionReceiptRead)$' \
    -count=1 -v 2>&1 | tee "$WORK_DIR/transfer-api.log"
if grep -q -- '--- SKIP:' "$WORK_DIR/transfer-api.log"; then
    echo "Transfer PostgreSQL API gate refuses skipped tests" >&2
    exit 1
fi
