#!/usr/bin/env bash
# ADDP_T2_SERVICES=postgres
# ADDP_T2_OWNED_SERVICES=minio,postgres-cutover
# ADDP_T2_COMPOSE_FILE=scripts/test/docker-compose.standard-minio-t2.yml
# ADDP_T2_INPUT_FILES=scripts/test/module-platform-deployment.sh scripts/test/module-platform-startup.py scripts/infra/platform-database.sh scripts/prod/start.sh scripts/prod/prepare-module-databases.sh scripts/prod/system-meta-gateway.yml scripts/prod/release-images.py scripts/test/common-mysql-data-protection-gate.sh common/domainreference/ scripts/infra/Dockerfile.minio scripts/infra/minio-observation/ scripts/infra/init-minio.sh scripts/test/common-rustfs-gate.sh docker-compose.infra.yml scripts/infra/platform-objectstore.sh scripts/infra/rustfs-platform.yml common/infra/bootstrap/ common/infra/database/ common/config/timezone.go common/infra/objectstore/
# ADDP_T2_REQUIRED_ENV=STANDARD_POSTGRES_TEST_DSN
# standard-postgres-gate.sh - PostgreSQL and gate-owned disposable MinIO integration tests.

set -euo pipefail

cutover_only=false
case "$#:${1:-}" in
    0:) ;;
    1:--objectstore-cutover) cutover_only=true ;;
    *) echo 'Expected --objectstore-cutover or no arguments' >&2; exit 2 ;;
esac
ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd -P)
WORK_DIR=$(mktemp -d "${TMPDIR:-/tmp}/addp-standard-postgres.XXXXXX")
RUN_ID=$(python3 -c 'import uuid; print(uuid.uuid4().hex)')
STANDARD_T2_PROJECT="addp-standard-minio-t2-$RUN_ID"
STANDARD_T2_COMPOSE_FILE="$ROOT_DIR/scripts/test/docker-compose.standard-minio-t2.yml"
export STANDARD_MINIO_TEST_IMAGE="addp-standard-minio-t2-$RUN_ID:RELEASE.2025-10-15T17-29-55Z"
export STANDARD_MINIO_TEST_ACCESS_KEY="standard_t2_$RUN_ID"
export STANDARD_MINIO_TEST_SECRET_KEY
STANDARD_MINIO_TEST_SECRET_KEY=$(python3 -c 'import secrets; print(secrets.token_hex(32))')
export STANDARD_T2_POSTGRES_PASSWORD
STANDARD_T2_POSTGRES_PASSWORD=$(python3 -c 'import secrets; print(secrets.token_hex(24))')
FIXTURE_STARTED=0

compose() {
    docker compose --env-file /dev/null --profile objectstore-cutover -p "$STANDARD_T2_PROJECT" -f "$STANDARD_T2_COMPOSE_FILE" "$@"
}

cleanup() {
    local status=$?
    trap - EXIT INT TERM
    set +e
    if [ "$FIXTURE_STARTED" = 1 ]; then
        if [ "$status" -ne 0 ]; then
            compose logs --no-color --tail=100 >&2
        fi
        compose down --volumes --remove-orphans > "$WORK_DIR/cleanup.log" 2>&1 || {
            cat "$WORK_DIR/cleanup.log" >&2
            status=1
        }
        local remaining
        remaining=$(docker ps -aq --filter "label=com.docker.compose.project=$STANDARD_T2_PROJECT") || status=1
        if [ -n "$remaining" ]; then status=1; fi
        remaining=$(docker network ls -q --filter "label=com.docker.compose.project=$STANDARD_T2_PROJECT") || status=1
        if [ -n "$remaining" ]; then status=1; fi
        remaining=$(docker volume ls -q --filter "label=com.docker.compose.project=$STANDARD_T2_PROJECT") || status=1
        if [ -n "$remaining" ]; then status=1; fi
        if docker image inspect "$STANDARD_MINIO_TEST_IMAGE" >/dev/null 2>&1; then
            docker image rm --no-prune "$STANDARD_MINIO_TEST_IMAGE" >/dev/null 2>&1 || status=1
        fi
        if docker image inspect "$STANDARD_MINIO_TEST_IMAGE" >/dev/null 2>&1; then status=1; fi
        if [ "$status" -eq 0 ]; then
            echo "Standard owned PostgreSQL/MinIO containers, networks, volumes and MinIO image: zero residue"
        fi
    fi
    rm -rf "$WORK_DIR"
    exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

if [[ "$cutover_only" == true ]]; then
    FIXTURE_STARTED=1
    compose up -d --wait --wait-timeout 50 postgres-cutover
    pg_endpoint=$(compose port postgres-cutover 5432)
    [[ "$pg_endpoint" =~ ^127\.0\.0\.1:[0-9]+$ ]]
    export STANDARD_POSTGRES_TEST_DSN="postgres://standard_cutover:$STANDARD_T2_POSTGRES_PASSWORD@$pg_endpoint/addp_test?sslmode=disable"
elif [ -z "${STANDARD_POSTGRES_TEST_DSN:-}" ]; then
    echo "STANDARD_POSTGRES_TEST_DSN must reference a disposable PostgreSQL 15+ database" >&2
    exit 1
fi

case "$STANDARD_POSTGRES_TEST_DSN" in
    postgres://*/*|postgresql://*/*) ;;
    *)
        echo "STANDARD_POSTGRES_TEST_DSN must use a PostgreSQL URL" >&2
        exit 1
        ;;
esac
dsn_without_query=${STANDARD_POSTGRES_TEST_DSN%%\?*}
database=${dsn_without_query##*/}
case "$database" in
    *test*|*disposable*) ;;
    *)
        echo "STANDARD_POSTGRES_TEST_DSN must identify a disposable test database" >&2
        exit 1
        ;;
esac

if [[ "$cutover_only" == false ]]; then
    source "$ROOT_DIR/scripts/infra/ports.sh"
    addp_infra_verify_test_postgres_dsn "$STANDARD_POSTGRES_TEST_DSN"
fi

FIXTURE_STARTED=1
compose build minio > "$WORK_DIR/build.log" 2>&1 || {
    cat "$WORK_DIR/build.log" >&2
    exit 1
}
compose up -d --wait --wait-timeout 90 minio
export STANDARD_MINIO_TEST_ENDPOINT
STANDARD_MINIO_TEST_ENDPOINT=$(compose port minio 9000)
case "$STANDARD_MINIO_TEST_ENDPOINT" in
    127.0.0.1:*) ;;
    *) echo "Disposable MinIO must bind only loopback" >&2; exit 1 ;;
esac
export ADDP_STANDARD_MINIO_INTEGRATION=1

run_without_skips() {
    local package=$1
    local pattern=$2
    local log_path
    log_path=$(mktemp "$WORK_DIR/tests.XXXXXX")

    go test "$package" -run "$pattern" -count=1 -timeout=180s -v 2>&1 | tee "$log_path"
    if grep -q -- '--- SKIP:' "$log_path"; then
        echo "Standard PostgreSQL gate refuses skipped tests in $package" >&2
        exit 1
    fi
}

# Exercise the deployment initializer on the gate-owned compose project only.
export ADDP_INFRA_OBJECTSTORE_PROVIDER=minio
export MINIO_ENDPOINT="$STANDARD_MINIO_TEST_ENDPOINT" MINIO_ROOT_USER="$STANDARD_MINIO_TEST_ACCESS_KEY" MINIO_ROOT_PASSWORD="$STANDARD_MINIO_TEST_SECRET_KEY" MINIO_USE_SSL=false
for binding in '' 'standard=project-a-standard-docs'; do
    ADDP_INFRA_RESOLVED=1 COMPOSE_PROJECT_NAME="$STANDARD_T2_PROJECT" ADDP_INFRA_OBJECTSTORE_BINDINGS="$binding" \
        bash "$ROOT_DIR/scripts/infra/init-minio.sh" --compose-file "$STANDARD_T2_COMPOSE_FILE"
done
export ADDP_INFRA_OBJECTSTORE_BINDINGS=standard=project-a-standard-docs
if [[ "$cutover_only" == true ]]; then
    bash "$ROOT_DIR/scripts/test/common-rustfs-gate.sh" --test platform-standard-cutover
    exit 0
fi
(cd "$ROOT_DIR/common" && run_without_skips ./infra/objectstore/bootstrap '^TestStandardAreaAgainstMinIO$')

cd "$ROOT_DIR/standard/backend"
run_without_skips ./cmd/server '^TestDatabaseStartup(AgainstPostgres|Failure)$'
run_without_skips ./internal/repository '^(TestMigrateAgainstPostgres|TestMigrateConvertsLegacyDocumentToStableIdentityAndRevision|TestPostgresDeletePolicies|TestPostgresCodeSetScopeConstraint|TestPostgresElementScopeConstraint|TestPostgresExactElementRevisionResolutionKeepsPublishedHistory|TestPostgresGlossaryScopeConstraint|TestPostgresDocumentRevisionAndExtractionConstraints|TestPostgresMetricRevisionEffectiveIntervals|TestPostgresRemovesRetiredCollectionTables|TestPostgresCatalogMetricChangeFeedCapturesOwnerLifecycle|TestPostgresCatalogFiveStandardTypesCaptureRevisionsAndRollback|TestPostgresReferenceCandidatesFilterAndPaginateOwnerFacts|TestPostgresDocumentCandidateComparisonTargets|TestPostgresDocumentCandidateFormalization|TestPostgresDocumentCandidateFamilyDecision)$'
run_without_skips ./internal/repository '^TestPostgres(UnitCatalogMigrationKeepsReferences|UnitCatalogConcurrentStartup|RemovesElementExtraQualityRules|SimplifiesStandardDefinitions|GlossaryMappingsPreserveIdentityLifecycle)$'
run_without_skips ./internal/service '^TestPostgres(UnitCatalog|StandardReferenceDeletion|MetricProfessionalRelations|DocumentCandidateGroups|StandardRevisionLifecycle)'
export ADDP_STANDARD_S3_TEST_PROVIDER=minio
export STANDARD_S3_TEST_ENDPOINT="$STANDARD_MINIO_TEST_ENDPOINT"
export STANDARD_S3_TEST_ACCESS_KEY="$STANDARD_MINIO_TEST_ACCESS_KEY"
export STANDARD_S3_TEST_SECRET_KEY="$STANDARD_MINIO_TEST_SECRET_KEY"
run_without_skips ./internal/service '^TestDocumentFileLifecycleAgainstPostgresAndS3$'
bash "$ROOT_DIR/scripts/test/common-rustfs-gate.sh" --test platform-standard-cutover
