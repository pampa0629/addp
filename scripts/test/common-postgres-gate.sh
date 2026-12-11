#!/usr/bin/env bash
# ADDP_T2_SERVICES=postgres
# ADDP_T2_INPUT_FILES=graph/backend/ scripts/test/raster-workflow-capacity-online.py scripts/test/raster-workflow-capacity-online_test.py scripts/test/module-platform-deployment.sh scripts/test/module-platform-startup.py scripts/infra/platform-database.sh scripts/prod/start.sh scripts/prod/prepare-module-databases.sh scripts/prod/system-meta-gateway.yml scripts/prod/release-images.py scripts/test/common-mysql-data-protection-gate.sh
# ADDP_T2_CASE_INPUT_FILES[sdx-catalog]=common/engine/plugins/supermap_workflow/table_session.go common/engine/plugins/supermap_workflow/table_session_test.go common/engine/plugins/postgresql/sdx_catalog_integration_test.go
# ADDP_T2_REQUIRED_ENV=ADDP_TEST_POSTGRES_PORT,ADDP_TEST_POSTGRES_PASSWORD
# common-postgres-gate.sh - Run Common PostgreSQL Engine Provider integration tests.

set -euo pipefail

test_group=all
highgo_native=false
source_root=""
while [ "$#" -gt 0 ]; do
    case "$1" in
        --test)
            case "${2:-}" in
                all|shared-sql-pool|query-read-set|query-untrusted-ddl|instance-overview|typed-write|highgo-write|graph|projection-store|execution-retention|execution-lifecycle|execution-events|kml-export|online-capacity-snapshots|sdx-catalog) test_group="$2"; shift 2 ;;
                *) echo "usage: $0 [--test all|shared-sql-pool|query-read-set|query-untrusted-ddl|instance-overview|typed-write|highgo-write|graph|projection-store|execution-retention|execution-lifecycle|execution-events|kml-export|online-capacity-snapshots|sdx-catalog] [--highgo-native] [--source-root checkout]" >&2; exit 2 ;;
            esac
            ;;
        --highgo-native) highgo_native=true; shift ;;
        --source-root)
            [ -n "${2:-}" ] || { echo '--source-root requires a checkout path' >&2; exit 2; }
            source_root="$2"; shift 2 ;;
        *) echo "usage: $0 [--test all|shared-sql-pool|query-read-set|query-untrusted-ddl|instance-overview|typed-write|highgo-write|graph|projection-store|execution-retention|execution-lifecycle|execution-events|kml-export|online-capacity-snapshots|sdx-catalog] [--highgo-native] [--source-root checkout]" >&2; exit 2 ;;
    esac
done

if [ "$highgo_native" = true ]; then
    case "$test_group" in
        highgo-write) highgo_test=TestIntegrationHighGoTableWrite ;;
        shared-sql-pool) highgo_test=TestIntegrationHighGoSharedSQLPoolTimeout ;;
        *) echo "--highgo-native requires --test highgo-write or shared-sql-pool" >&2; exit 2 ;;
    esac
    for required in ADDP_TEST_HIGHGO_HOST ADDP_TEST_HIGHGO_PORT ADDP_TEST_HIGHGO_DATABASE ADDP_TEST_HIGHGO_USER ADDP_TEST_HIGHGO_PASSWORD; do
        [ -n "${!required:-}" ] || { echo "$required is required for native HighGo verification" >&2; exit 2; }
    done
else
    : "${ADDP_TEST_POSTGRES_PORT:?Set ADDP_TEST_POSTGRES_PORT to the verified PostgreSQL test service mapping}"
    : "${ADDP_TEST_POSTGRES_PASSWORD:?Set ADDP_TEST_POSTGRES_PASSWORD for the PostgreSQL test service}"
fi

ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
SOURCE_ROOT="$ROOT_DIR"
if [ -n "$source_root" ]; then
    SOURCE_ROOT=$(cd "$source_root" && pwd -P) || exit 1
    source_checkout=$(git -C "$SOURCE_ROOT" rev-parse --show-toplevel 2>/dev/null) || { echo '--source-root must be an ADDP checkout' >&2; exit 1; }
    source_commit=$(git -C "$SOURCE_ROOT" rev-parse HEAD 2>/dev/null) || { echo '--source-root must have a source commit' >&2; exit 1; }
    if [ "$source_checkout" != "$SOURCE_ROOT" ] ||
       ! git -C "$ROOT_DIR" merge-base --is-ancestor "$source_commit" HEAD ||
       ! [ -f "$SOURCE_ROOT/common/go.mod" ] ||
       ! grep -qx 'module github.com/addp/common' "$SOURCE_ROOT/common/go.mod"; then
        echo '--source-root must be an ADDP checkout whose commit belongs to this repository' >&2
        exit 1
    fi
fi
WORK_DIR=$(mktemp -d "${TMPDIR:-/tmp}/addp-common-postgres.XXXXXX")
trap 'rm -rf "$WORK_DIR"' EXIT

if [ "$highgo_native" = true ]; then
    cd "$SOURCE_ROOT/common"
    ADDP_HIGHGO_INTEGRATION=1 ADDP_POSTGRES_INTEGRATION=0 \
        go test ./engine/plugins/highgo -run "^${highgo_test}$" \
        -count=1 -v 2>&1 | tee "$WORK_DIR/highgo-native.log"
    if grep -q -- '--- SKIP:' "$WORK_DIR/highgo-native.log"; then
        echo "Native HighGo verification refuses skipped tests" >&2
        exit 1
    fi
    grep -q -- "--- PASS: ${highgo_test} " "$WORK_DIR/highgo-native.log" || {
        echo "Native HighGo verification requires ${highgo_test}" >&2
        exit 1
    }
    echo "Native HighGo $test_group group passed (not the full PostgreSQL gate)"
    exit 0
fi

database=${ADDP_TEST_POSTGRES_DATABASE:-addp_test}
case "$database" in
    *test*|*disposable*) ;;
    *)
        echo "ADDP_TEST_POSTGRES_DATABASE must identify addp_test or an isolated disposable database" >&2
        exit 1
        ;;
esac

source "$ROOT_DIR/scripts/infra/ports.sh"
addp_infra_verify_test_postgres_target "${ADDP_TEST_POSTGRES_HOST:-localhost}" "$ADDP_TEST_POSTGRES_PORT" "$database"
if [ -n "${ADDP_TEST_EXECUTION_POSTGRES_DSN:-}" ]; then
    addp_infra_verify_test_postgres_dsn "$ADDP_TEST_EXECUTION_POSTGRES_DSN"
fi

postgres_host=${ADDP_TEST_POSTGRES_HOST:-localhost}
postgres_port=$ADDP_TEST_POSTGRES_PORT
postgres_user=${ADDP_TEST_POSTGRES_USER:-addp}
postgres_password=$ADDP_TEST_POSTGRES_PASSWORD
postgres_sslmode=${ADDP_TEST_POSTGRES_SSLMODE:-disable}
execution_dsn=${ADDP_TEST_EXECUTION_POSTGRES_DSN:-postgres://${postgres_user}:${postgres_password}@${postgres_host}:${postgres_port}/${database}?sslmode=${postgres_sslmode}}

# All Common PostgreSQL groups share execution storage with the default gate's
# migration tests. Keep the same descriptor locked through Go child processes.
exec 9>>/tmp/addp-common-postgres-gate.lock
python3 - <<'PY'
import fcntl
import sys
try:
    fcntl.flock(9, fcntl.LOCK_EX | fcntl.LOCK_NB)
except BlockingIOError:
    print('Common PostgreSQL gate is already running; no database operation started', file=sys.stderr)
    sys.exit(1)
PY

# Run the actual Online SQL against connection-local temporary relations only.
if [ "$test_group" = all ] || [ "$test_group" = online-capacity-snapshots ]; then
    (cd "$SOURCE_ROOT" && ADDP_CAPACITY_SNAPSHOT_POSTGRES_DSN="$execution_dsn" \
        python3 -m scripts.test.raster-workflow-capacity-online_test --postgres)
    if [ "$test_group" = online-capacity-snapshots ]; then
        echo 'Online capacity snapshot PostgreSQL group passed (not the full Common gate)'
        exit 0
    fi
fi

if [ "$test_group" = execution-retention ]; then
    cd "$SOURCE_ROOT/common"
    ADDP_TEST_EXECUTION_POSTGRES_DSN="$execution_dsn" \
        go test ./execution -run '^TestExecutionRetentionAssessmentAgainstPostgres$' \
        -count=1 -v 2>&1 | tee "$WORK_DIR/common-retention-postgres.log"
    if grep -q -- '--- SKIP:' "$WORK_DIR/common-retention-postgres.log" ||
       ! grep -q -- '--- PASS: TestExecutionRetentionAssessmentAgainstPostgres ' "$WORK_DIR/common-retention-postgres.log"; then
        echo 'Common execution retention gate requires the real read-only assessment test without skips' >&2
        exit 1
    fi
    echo 'Common execution retention read-only group passed (not the full PostgreSQL gate)'
    exit 0
fi

run_projection_store_postgres() {
    (cd "$SOURCE_ROOT/common" && ADDP_TEST_PROJECTIONSTORE_POSTGRES_DSN="$execution_dsn" \
        go test ./dataprotection/projectionstore \
        -run '^TestProjectionStore.*AgainstPostgres$' \
        -count=1 -v) 2>&1 | tee "$WORK_DIR/common-projectionstore-postgres.log"
    if grep -q -- '--- SKIP:' "$WORK_DIR/common-projectionstore-postgres.log"; then
        echo "Common protection projection store PostgreSQL gate refuses skipped tests" >&2
        exit 1
    fi
    grep -q -- '--- PASS: TestProjectionStoreSchemaContractAgainstPostgres ' "$WORK_DIR/common-projectionstore-postgres.log" || {
        echo 'Common protection projection store gate requires the real schema and migration contract test' >&2
        exit 1
    }
}
if [ "$test_group" = projection-store ]; then
    run_projection_store_postgres
    echo 'Common protection projection store group passed (not the full PostgreSQL gate)'
    exit 0
fi

run_execution_postgres() {
    local execution_pattern='^TestExecution(AuthorizationFactsMigration|Events|EventRetention|RetentionAssessment|Lifecycle)AgainstPostgres$'
    if [ "$test_group" = execution-lifecycle ]; then
        execution_pattern='^TestExecutionLifecycleAgainstPostgres$'
    elif [ "$test_group" = execution-events ]; then
        execution_pattern='^TestExecution(Events|EventRetention)AgainstPostgres$'
    fi
    if [ "$test_group" != execution-events ]; then
        (cd "$SOURCE_ROOT/common" && ADDP_INFRA_DATABASE_PROVIDER=postgres \
            ADDP_TEST_POSTGRES_HOST="$postgres_host" ADDP_TEST_POSTGRES_PORT="$postgres_port" \
            ADDP_TEST_POSTGRES_USER="$postgres_user" ADDP_TEST_POSTGRES_PASSWORD="$postgres_password" \
            ADDP_TEST_POSTGRES_DATABASE="$database" ADDP_TEST_POSTGRES_SSLMODE="$postgres_sslmode" \
            go test ./infra/bootstrap -run '^TestBoundConnectionAgainstPostgres$' -count=1 -v) \
            2>&1 | tee "$WORK_DIR/bootstrap.log"
        if grep -q -- '--- SKIP:' "$WORK_DIR/bootstrap.log" || ! grep -q -- '^--- PASS: TestBoundConnectionAgainstPostgres ' "$WORK_DIR/bootstrap.log"; then
            echo 'Common bootstrap PostgreSQL gate requires the real bound connection test without skips' >&2
            return 1
        fi
    fi
    (cd "$SOURCE_ROOT/common" && ADDP_TEST_EXECUTION_POSTGRES_DSN="$execution_dsn" \
        go test ./execution -run "$execution_pattern" -count=1 -v) \
        2>&1 | tee "$WORK_DIR/common-execution-postgres.log"
    if grep -q -- '--- SKIP:' "$WORK_DIR/common-execution-postgres.log"; then
        echo "Common execution PostgreSQL gate refuses skipped tests" >&2
        exit 1
    fi
    if [ "$test_group" = execution-events ]; then
        local execution_test
        for execution_test in TestExecutionEventsAgainstPostgres TestExecutionEventRetentionAgainstPostgres; do
            grep -q -- "--- PASS: $execution_test " "$WORK_DIR/common-execution-postgres.log" || {
                echo "Common execution PostgreSQL gate requires $execution_test" >&2
                exit 1
            }
        done
    else
        grep -q -- '--- PASS: TestExecutionLifecycleAgainstPostgres ' "$WORK_DIR/common-execution-postgres.log" || {
            echo 'Common execution PostgreSQL gate requires the real lifecycle matrix test' >&2
            exit 1
        }
    fi
    if [ "$test_group" = all ]; then
        grep -q -- '--- PASS: TestExecutionRetentionAssessmentAgainstPostgres ' "$WORK_DIR/common-execution-postgres.log" || {
            echo 'Common execution PostgreSQL gate requires the read-only retention assessment test' >&2
            exit 1
        }
    fi
    if [ "$test_group" = all ] || [ "$test_group" = execution-lifecycle ]; then
        (cd "$SOURCE_ROOT/common" && ADDP_TEST_EXECUTION_POSTGRES_DSN="$execution_dsn" \
            go test ./cleanup -run '^TestPostgresCleanupProfessionalResultAtomicity$' \
            -count=1 -v) 2>&1 | tee "$WORK_DIR/common-cleanup-postgres.log"
        if grep -q -- '--- SKIP:' "$WORK_DIR/common-cleanup-postgres.log"; then
            echo 'Common Cleanup PostgreSQL gate refuses skipped tests' >&2
            exit 1
        fi
        grep -Eq -- '^--- PASS: TestPostgresCleanupProfessionalResultAtomicity \(' "$WORK_DIR/common-cleanup-postgres.log" || {
            echo 'Common Cleanup PostgreSQL gate requires the real professional result atomicity test' >&2
            exit 1
        }
    fi
}
if [ "$test_group" = execution-lifecycle ] || [ "$test_group" = execution-events ]; then
    run_execution_postgres
    echo "Common $test_group PostgreSQL group passed (not the full gate)"
    exit 0
fi

run_graph_postgres() {
    (cd "$SOURCE_ROOT/graph/backend" && ADDP_POSTGRES_INTEGRATION=1 GOWORK=off go test ./internal/repository -run '^TestIntegrationPostgresGraph' -count=1 -v) 2>&1 | tee "$WORK_DIR/graph-postgres.log"
    if grep -q -- '--- SKIP:' "$WORK_DIR/graph-postgres.log"; then echo 'Graph PostgreSQL gate refuses skipped tests' >&2; exit 1; fi
    grep -q -- '--- PASS: TestIntegrationPostgresGraphTargetContract' "$WORK_DIR/graph-postgres.log" || {
        echo 'Graph PostgreSQL gate requires the real target contract test' >&2
        exit 1
    }
    (cd "$SOURCE_ROOT/graph/backend" && ADDP_POSTGRES_INTEGRATION=1 GOWORK=off \
        go test ./internal/service -run '^TestIntegrationPostgresGraph(BuildInputRuntime|CleanupRuntime)$' \
        -count=1 -v) 2>&1 | tee "$WORK_DIR/graph-service-postgres.log"
    if grep -q -- '--- SKIP:' "$WORK_DIR/graph-service-postgres.log"; then
        echo 'Graph service PostgreSQL gate refuses skipped tests' >&2
        exit 1
    fi
    local graph_test
    for graph_test in TestIntegrationPostgresGraphBuildInputRuntime TestIntegrationPostgresGraphCleanupRuntime; do
        grep -Eq -- "^--- PASS: ${graph_test} \(" "$WORK_DIR/graph-service-postgres.log" || {
            echo "Graph service PostgreSQL gate requires $graph_test" >&2
            exit 1
        }
    done
}
if [ "$test_group" = graph ]; then
    run_graph_postgres
    echo 'Graph PostgreSQL target, schema, execution and Cleanup runtime contracts passed'
    exit 0
fi

cd "$SOURCE_ROOT/common"
test_pattern='^(TestIntegrationPostgresInstanceOverview|TestIntegrationPostgresCatalogPreciseReadOnly|TestIntegrationPostgresPrepareTableWrite|TestIntegrationPostgresTableResult|TestIntegrationPostgresSharedSQLPool|TestIntegrationPostgresAnalyticalInstance|TestIntegrationPostgresAnalyticalText|TestIntegrationPostgresAnalyticalDateBuckets|TestIntegrationPostgresAnalyticalScan|TestIntegrationPostgresAnalyticalRelations|TestIntegrationPostgresAnalyticalCalendar|TestIntegrationPostgresAnalyticalExpressions|TestIntegrationPostgresAnalyticalArithmetic|TestIntegrationPostgresLosslessAnalyticalInteger|TestIntegrationPostgresAnalyticalResultAssertions|TestIntegrationPostgresBoundedWatermarkResumeAndIdempotentUpsert|TestIntegrationPostgresReadBatchHonorsSpatialEncoding|TestIntegrationPostgresQueryReadSession|TestIntegrationResolvePostgresQuery(ReadSet|OutputLineage|OutputRewrite))'
if [ "$test_group" = query-read-set ]; then
    test_pattern='^(TestIntegrationResolvePostgresQuery(ReadSet|OutputLineage|OutputRewrite)|TestIntegrationPostgresQueryReadSession)'
else
    test_pattern="$test_pattern|^TestIntegrationPostgresTyped(JSON|Array)Writes$"
fi
if [ "$test_group" = query-untrusted-ddl ]; then
    test_pattern='^TestDiagnosticPostgresQueryUntrustedDDL$'
fi
if [ "$test_group" = instance-overview ]; then
    test_pattern='^TestIntegrationPostgresInstanceOverview$'
fi
if [ "$test_group" = shared-sql-pool ]; then
    test_pattern='^TestIntegrationPostgresSharedSQLPool$'
fi
if [ "$test_group" = typed-write ]; then
    test_pattern='^TestIntegrationPostgresTyped(JSON|Array)Writes$'
fi
if [ "$test_group" = sdx-catalog ]; then
    test_pattern='^TestIntegrationPostgresCatalogPreciseReadOnlySDXDatasets$'
fi
if [ "$test_group" = all ]; then
    test_pattern="$test_pattern|^TestIntegrationPostgresPartitionedTableChangeApplyIsMonotonic$"
fi
test_packages=(./engine/plugins/postgresql)
if [ "$test_group" = all ] || [ "$test_group" = highgo-write ]; then
    test_packages+=(./engine/plugins/highgo)
    test_pattern="$test_pattern|^TestIntegrationHighGoTableWrite$"
fi
if [ "$test_group" = highgo-write ]; then
    test_packages=(./engine/plugins/highgo)
    test_pattern='^TestIntegrationHighGoTableWrite$'
fi
if [ "$test_group" = all ] || [ "$test_group" = shared-sql-pool ]; then
    if [ "$test_group" = shared-sql-pool ]; then
        test_packages+=(./engine/plugins/highgo)
    fi
    test_pattern="$test_pattern|^TestIntegrationHighGoSharedSQLPoolTimeout$"
fi
if [ "$test_group" = all ] || [ "$test_group" = kml-export ]; then
    test_packages+=(./format/plugins/kml)
    test_pattern="$test_pattern|^TestIntegrationPostgresKMLWriter$"
fi
if [ "$test_group" = kml-export ]; then
    test_packages=(./format/plugins/kml)
    test_pattern='^TestIntegrationPostgresKMLWriter$'
fi
ADDP_POSTGRES_INTEGRATION=1 \
ADDP_HIGHGO_INTEGRATION=0 \
    go test "${test_packages[@]}" \
    -run "$test_pattern" \
    -count=1 -v 2>&1 | tee "$WORK_DIR/common-postgres.log"

if [ "$test_group" = all ] && ! grep -q '^--- PASS: TestIntegrationPostgresPartitionedTableChangeApplyIsMonotonic ' "$WORK_DIR/common-postgres.log"; then
    echo 'Common PostgreSQL gate requires CDC apply against a pre-provisioned target ledger' >&2
    exit 1
fi

if grep -q -- '--- SKIP:' "$WORK_DIR/common-postgres.log"; then
    echo "Common PostgreSQL gate refuses skipped tests" >&2
    exit 1
fi

if [ "$test_group" = sdx-catalog ] && ! grep -q '^--- PASS: TestIntegrationPostgresCatalogPreciseReadOnlySDXDatasets ' "$WORK_DIR/common-postgres.log"; then
    echo 'Common PostgreSQL SDX catalog gate requires the SDX dataset integration test' >&2
    exit 1
fi

if [ "$test_group" = all ] || [ "$test_group" = shared-sql-pool ]; then
    grep -q -- '--- PASS: TestIntegrationPostgresSharedSQLPool ' "$WORK_DIR/common-postgres.log" || {
        echo 'Common PostgreSQL gate requires the native shared SQL pool test' >&2
        exit 1
    }
    grep -q -- '--- PASS: TestIntegrationHighGoSharedSQLPoolTimeout ' "$WORK_DIR/common-postgres.log" || {
        echo 'Common PostgreSQL gate requires the HighGo shared SQL pool protocol test' >&2
        exit 1
    }
fi

if [ "$test_group" = query-untrusted-ddl ]; then
    grep -q -- '--- PASS: TestDiagnosticPostgresQueryUntrustedDDL ' "$WORK_DIR/common-postgres.log" || {
        echo "Untrusted-DDL diagnostic did not pass its native oracle" >&2
        exit 1
    }
fi
if [ "$test_group" = all ] || [ "$test_group" = query-read-set ]; then
    grep -q -- '--- PASS: TestIntegrationPostgresQueryReadSessionGuardedSources ' "$WORK_DIR/common-postgres.log" || {
        echo "Common PostgreSQL gate requires the trusted-admin business-source contract" >&2
        exit 1
    }
    grep -q -- '--- PASS: TestIntegrationResolvePostgresQueryOutputRewrite ' "$WORK_DIR/common-postgres.log" || {
        echo "Common PostgreSQL gate requires the real output rewrite equivalence test" >&2
        exit 1
    }
fi
if [ "$test_group" = all ] || [ "$test_group" = highgo-write ]; then
    grep -q -- '--- PASS: TestIntegrationHighGoTableWrite ' "$WORK_DIR/common-postgres.log" || {
        echo "Common PostgreSQL gate requires the HighGo write protocol contract test" >&2
        exit 1
    }
fi

if [ "$test_group" = all ] || [ "$test_group" = kml-export ]; then
    grep -q -- '--- PASS: TestIntegrationPostgresKMLWriter ' "$WORK_DIR/common-postgres.log" || {
        echo 'KML export gate requires real transformed PostGIS rows, writer and fixture cleanup' >&2
        exit 1
    }
fi

if [ "$test_group" != all ]; then
    echo "Common PostgreSQL $test_group group passed (not the full gate)"
    exit 0
fi


run_execution_postgres

ADDP_TEST_EXECUTION_POSTGRES_DSN="$execution_dsn" \
    go test ./exportartifact -run '^TestExportExecutionSourceAgainstPostgres$' \
    -count=1 -v 2>&1 | tee "$WORK_DIR/common-export-source-postgres.log"
if grep -q -- '--- SKIP:' "$WORK_DIR/common-export-source-postgres.log"; then
    echo "Common export source PostgreSQL gate refuses skipped tests" >&2
    exit 1
fi

run_projection_store_postgres

ADDP_TEST_TABLE_RESULT_POSTGRES_DSN="$execution_dsn" \
    go test ./dbbridge -run '^TestTableResult.*AgainstPostgres$' \
    -count=1 -v 2>&1 | tee "$WORK_DIR/common-table-result-postgres.log"
if grep -q -- '--- SKIP:' "$WORK_DIR/common-table-result-postgres.log"; then
    echo "Common table result PostgreSQL gate refuses skipped tests" >&2
    exit 1
fi

run_graph_postgres
