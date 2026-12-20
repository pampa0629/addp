#!/usr/bin/env bash
# ADDP_T2_SERVICES=postgres
# ADDP_T2_OWNED_SERVICES=minio
# ADDP_T2_COMPOSE_FILE=scripts/test/docker-compose.manager-postgres-t2.yml
# ADDP_T2_LIFECYCLE_SCRIPT=scripts/test/manager-objectstore-gate.sh
# ADDP_T2_INPUT_FILES=orchestrator/backend/internal/api/production_pair_test.go orchestrator/backend/internal/api/versions.go orchestrator/backend/internal/models/release.go orchestrator/backend/internal/models/orchestration.go orchestrator/backend/internal/repository/versions.go orchestrator/backend/internal/repository/upgrade.go orchestrator/backend/internal/repository/production_view.go orchestrator/backend/internal/service/executor.go orchestrator/backend/internal/service/execution_advance.go orchestrator/backend/internal/service/execution_service.go orchestrator/backend/internal/service/execution_ownership.go orchestrator/backend/internal/service/execution_plan.go develop/module-declaration.json scripts/infra/init-minio.sh scripts/test/manager-objectstore-gate.sh scripts/test/docker-compose.manager-postgres-t2.yml scripts/infra/Dockerfile.minio scripts/infra/minio-observation/ common/infra/objectstore/ common-python/ engines/jupyter/ scripts/test/module-platform-deployment.sh scripts/test/module-platform-startup.py scripts/infra/platform-database.sh scripts/prod/start.sh scripts/prod/prepare-module-databases.sh scripts/prod/system-meta-gateway.yml scripts/prod/release-images.py scripts/test/common-mysql-data-protection-gate.sh
# ADDP_T2_REQUIRED_ENV=DEVELOP_POSTGRES_TEST_DSN
# develop-postgres-gate.sh - Run Develop PostgreSQL tests and the paired Orchestrator release test.

set -euo pipefail

pair_only=false
table_only=false
source_root=""
while [ "$#" -gt 0 ]; do
    case "$1" in
        --geopython-table) table_only=true; shift ;;
        --production-pair) pair_only=true; shift ;;
        --source-root) source_root="${2:?--source-root requires a checkout path}"; shift 2 ;;
        *) echo 'usage: develop-postgres-gate.sh [--source-root checkout] [--production-pair | --geopython-table]' >&2; exit 2 ;;
    esac
done

ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
SOURCE_ROOT=$(cd "${source_root:-$ROOT_DIR}" && pwd -P)
source_checkout=$(git -C "$SOURCE_ROOT" rev-parse --show-toplevel)
source_commit=$(git -C "$SOURCE_ROOT" rev-parse HEAD)
if [ "$source_checkout" != "$SOURCE_ROOT" ] ||
   ! git -C "$ROOT_DIR" merge-base --is-ancestor "$source_commit" HEAD ||
   ! [ -f "$SOURCE_ROOT/develop/backend/go.mod" ] ||
   ! grep -qx 'module github.com/addp/develop/backend' "$SOURCE_ROOT/develop/backend/go.mod"; then
    echo '--source-root must be an ADDP checkout whose commit belongs to this repository' >&2
    exit 2
fi
WORK_DIR=$(mktemp -d "${TMPDIR:-/tmp}/addp-develop-postgres.XXXXXX")
trap 'rm -rf "$WORK_DIR"' EXIT

if [ -z "${DEVELOP_POSTGRES_TEST_DSN:-}" ]; then
    echo "DEVELOP_POSTGRES_TEST_DSN must reference a disposable PostgreSQL 15+ database" >&2
    exit 1
fi
dsn_without_query=${DEVELOP_POSTGRES_TEST_DSN%%\?*}
database=${dsn_without_query##*/}
case "$DEVELOP_POSTGRES_TEST_DSN" in postgres://*/*|postgresql://*/*) ;; *) echo "DEVELOP_POSTGRES_TEST_DSN must use a PostgreSQL URL" >&2; exit 1 ;; esac
case "$database" in *test*|*disposable*) ;; *) echo "DEVELOP_POSTGRES_TEST_DSN must identify a disposable test database" >&2; exit 1 ;; esac

# A linked checkout can test its own sources against the Infra owner's verified mapping.
infra_root="$ROOT_DIR"
if [[ -n "${ADDP_TEST_INFRA_ROOT:-}" ]]; then
  infra_root=$(cd "$ADDP_TEST_INFRA_ROOT" && pwd -P)
  owner=$(git -C "$infra_root" rev-parse --path-format=absolute --git-common-dir)
  current=$(git -C "$ROOT_DIR" rev-parse --path-format=absolute --git-common-dir)
  [[ "$owner" == "$current" ]] && cmp -s "$ROOT_DIR/scripts/infra/ports.sh" "$infra_root/scripts/infra/ports.sh" || {
    echo "Infra must belong to the same repository with the same PostgreSQL guards" >&2
    exit 1
  }
fi
source "$infra_root/scripts/infra/ports.sh"
addp_infra_verify_test_postgres_dsn "$DEVELOP_POSTGRES_TEST_DSN"

# Optional local native/PostGIS integration. The Go-only T2 runner has no
# GeoPython environment. Reuse the exact same owner and DSN checks above.
if "$table_only"; then
    if "$pair_only" || [[ "$SOURCE_ROOT" != "$ROOT_DIR" ]]; then exit 2; fi
    source "$ROOT_DIR/scripts/dev/geopython-workflow.sh"
    addp_geopython_native_environment
    cd "$ROOT_DIR/engines/geopython-workflow"
    PYTHONPATH="$ROOT_DIR/common-python" ADDP_TEST_VERIFIED_GEO_TABLE=1 \
        "${GEOPYTHON_WORKFLOW_PYTHON:-$PWD/venv/bin/python}" -m pytest -q --tb=short existing_table_postgres_gate.py
    exit 0
fi

# Use separate test processes so neither module imports the other's internals.
(cd "$SOURCE_ROOT/orchestrator/backend" && GOWORK=off go test -c -o "$WORK_DIR/orchestrator.test" ./internal/api)
cd "$SOURCE_ROOT/develop/backend"
ADDP_PAIR_PEER="$WORK_DIR/orchestrator.test" go test ./internal/api \
    -run '^TestProductionPairAgainstPostgres$' -count=1 -v 2>&1 | tee "$WORK_DIR/pair.log"
for scenario in query workflow workflow-write; do
    grep -qE "^[[:space:]]+--- PASS: TestProductionPairAgainstPostgres/$scenario " "$WORK_DIR/pair.log" || {
        echo "Develop production pair did not pass: $scenario" >&2
        exit 1
    }
done
if "$pair_only"; then exit 0; fi

go test ./internal/repository \
    -run '^(TestFileExecutionAgainstPostgres|TestCatalogDevTaskChangeFeedAgainstPostgres|TestExportSessionScopeAgainstPostgres|TestQueryExecutionQueueAgainstPostgres|TestQueryExecutionEventsAgainstPostgres|TestExecutionPolicyMigrationAgainstPostgres|TestQueryResultMigrationAgainstPostgres|TestNotebookStorageMigrationAgainstPostgres|TestSharedEditorLayoutMigrationAgainstPostgres)$' \
    -count=1 -v 2>&1 | tee "$WORK_DIR/develop.log"
if grep -q -- '--- SKIP:' "$WORK_DIR/develop.log"; then
    echo "Develop PostgreSQL gate refuses skipped tests" >&2
    exit 1
fi

go test ./internal/service \
    -run '^(TestTableResultOwner.*AgainstPostgres|TestQueryFailureDiagnosticsAgainstPostgres|TestQueryResultPersistenceAgainstPostgres|TestWorkflowDisplayLanguageAgainstPostgres|TestWorkflowCommittedEffectsAgainstPostgres|TestQueryTraceAdmissionAgainstPostgres)$' \
    -count=1 -v 2>&1 | tee "$WORK_DIR/develop-table-result.log"
if grep -q -- '--- SKIP:' "$WORK_DIR/develop-table-result.log"; then
    echo "Develop table result PostgreSQL gate refuses skipped tests" >&2
    exit 1
fi

bash "$ROOT_DIR/scripts/test/manager-objectstore-gate.sh" "$SOURCE_ROOT" --notebook
