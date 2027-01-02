#!/usr/bin/env bash
# ADDP_T2_SERVICES=postgres
# ADDP_T2_REQUIRED_ENV=ADDP_SYSTEM_POSTGRES_TEST_DSN
# ADDP_T2_INPUT_FILES=common/repository/session_lock.go scripts/test/develop-notebook-identity.patch scripts/test/develop-notebook-storage-online_test.py scripts/test/develop-notebook-storage-online.py scripts/test/standard-document-storage-online.py scripts/utils/online-api.py .github/actions/prepare-python-gate/ common-python/ engines/geopython-workflow/private_file_api.py engines/geopython-workflow/private_files.py engines/geopython-workflow/private_execution.py scripts/test/workflow-private-files-auth-probe.py scripts/test/workflow-private-files-auth-requirements.txt .node-version .github/actions/prepare-frontend-gate/ scripts/utils/node-runtime.sh scripts/test/system-iam-postgres-gate_test.py scripts/test/system-iam-browser-login.mjs console/frontend/e2e/online/local-identity-support.mjs workbench/frontend/src/ workbench/frontend/public/ workbench/frontend/index.html workbench/frontend/vite.config.js workbench/frontend/package.json workbench/frontend/package-lock.json workbench/frontend/e2e/fixtures/metricApplication.js portal/frontend/src/ portal/frontend/public/ portal/frontend/index.html portal/frontend/vite.config.js portal/frontend/package.json portal/frontend/package-lock.json common-frontend/basic/src/ common-frontend/chart/src/ common-frontend/map/src/ scripts/utils/deployment-inventory.py scripts/utils/metrics-project.py scripts/dev/platform-database.sh scripts/dev/process-metrics-launch.py scripts/infra/module-database.py scripts/infra/check-system-isolation.sql scripts/infra/install-knowledge-execution-scope.sql scripts/test/knowledge-execution-scope.sql scripts/infra/install-knowledge-git-sync.sql scripts/infra/install-knowledge-git-history.sql scripts/test/knowledge-git-sync.sql knowledge/backend/migrations/ knowledge/backend/schema.sql scripts/utils/private-state.py scripts/infra/platform-database.sh scripts/utils/run-with-timeout.py scripts/test/dev-platform-database-gate.sh scripts/test/module-platform-startup.py
# ADDP_T2_EXECUTION_INPUT_FILES=meta/backend/go.mod meta/backend/go.sum meta/backend/internal/service/git_scope_integration_test.go meta/backend/internal/service/scan_test_helpers_test.go meta/backend/internal/service/metadata_query_node_identity.go meta/backend/internal/service/metadata_query_items.go meta/backend/internal/service/metadata_query_authorization_facts.go meta/backend/internal/service/metadata_query_authorization_facts_batch.go
# ADDP_T2_EXECUTION_INPUT_FILES=meta/backend/internal/scanruntime/filesystem_catalog_runtime.go meta/backend/internal/scanruntime/file_path_scanner.go meta/backend/internal/scanruntime/file_roots.go meta/backend/internal/scanruntime/file_listing.go meta/backend/internal/scanruntime/file_scan_plan.go meta/backend/internal/scanruntime/file_directory_scan.go meta/backend/internal/scanruntime/file_single_items.go meta/backend/internal/scanresource/node_attributes.go meta/backend/internal/repository/scan_repository_node.go meta/backend/internal/repository/scan_repository_item.go
# ADDP_T2_EXECUTION_INPUT_FILES=manager/backend/go.mod manager/backend/go.sum manager/backend/internal/api/git_scope_integration_test.go manager/backend/internal/api/storage_download_test.go manager/backend/internal/api/explorer_handler.go manager/backend/internal/api/object_preview_visibility.go manager/backend/internal/engineaccess/git_file.go manager/backend/internal/preview/preview_resolver.go manager/backend/internal/preview/preview_provider_file_catalog.go manager/backend/internal/preview/content_reader_engine_catalog.go manager/backend/internal/objectcontent/object_content_plugin.go manager/backend/internal/objectcontent/object_content_plugin_loader.go manager/backend/plugins/content.json
# system-iam-postgres-gate.sh - Run destructive System IAM tests against a disposable PostgreSQL database.

set -euo pipefail

PACKAGE_FILTER=""
TEST_FILTER=""
SOURCE_ROOT=""
while [ "$#" -gt 0 ]; do
    case "$1" in
        --source-root)
            SOURCE_ROOT="${2:?--source-root requires a checkout path}"
            shift 2
            ;;
        --package)
            PACKAGE_FILTER="${2:-}"
            shift 2
            ;;
        --test)
            TEST_FILTER="${2:-}"
            shift 2
            ;;
        *)
            echo "Real Chromium login against System IAM: --test browser-login-e2e" >&2
            echo "Browser password/MFA/tenant selection: --package iam|api --test browser-login" >&2
            echo "Engine deployment declarations/publication: --package repository|migration --test engine-deployments" >&2
            echo "Host inventory type/state filters: --package repository --test host-nodes" >&2
            echo "Engine credential/JSONB address regression: --package repository --test engine-address" >&2
            echo "Standard platform units: --package migration --test standard-platform-units" >&2
            echo "Platform alert publication: --package migration --test platform-alert-management" >&2
            echo "Production result identity migration: --package migration --test production-results" >&2
            echo "Focused authorization-relation migration: --package migration --test source-grant-relations" >&2
            echo "Manager PG trusted read Runtime: --package migration --test manager-pg-read" >&2
            echo "Manager Parquet content Runtime: --package migration --test manager-parquet-content" >&2
            echo "Manager GRIB COG source authorization: --package migration --test manager-grib-cog" >&2
            echo "Workflow private files Runtime: --package migration|api --test workflow-private-files" >&2
            echo "Develop frozen file facts runtime: --package migration|api --test develop-file-runtime" >&2
            echo "Authorization facts: --package migration|api --test authorization-facts" >&2
            echo "Graph protection runtime: --package migration --test graph-protection-runtime" >&2
            echo "Transfer delegated run approval: --package migration --test transfer-run" >&2
            echo "Transfer production receipt: --package migration --test production-receipt-runtime" >&2
            echo "Current source visibility rules: --package engineaccess --test source-visibility" >&2
            echo "PG production source observation: --package engineaccess --test production-sources" >&2
            echo "Meta PG basic centralized scanning: --package engineaccess|migration --test meta-collection" >&2
            echo "Iceberg exact table Grant and Manager/Develop delegation: --package engineaccess --test iceberg-read" >&2
            echo "Git node Grant, Meta scan and Manager preview: --package engineaccess --test git-scope" >&2
            echo "FTP/NFS file composition Grant/current read: --package engineaccess --test file-composition" >&2
            echo "TIFF mask upgrade from applied 285: --package migration --test tiff-mask" >&2
            echo "Unified human data authorizer: --package migration --test unified-data-authorizer" >&2
            echo "Owned-container crash recovery: --test database-crash-recovery (no external DSN)" >&2
            echo "Execution subject roles: --package iam --test execution-subject-roles" >&2
            echo "Notebook engine fixture: --test notebook-storage-fixture" >&2
            echo "Minimum engine reader publication/assignment: --package migration|online-fixture --test engine-management-reader" >&2
            echo "Ontology rule delegation: --package iam --test ontology-rule-delegation" >&2
            echo "Cleanup execution authorization: --package iam --test cleanup-authorization" >&2
            echo "usage: $0 [--source-root checkout] [--package iam|oauth|api|migration|engineaccess|repository|online-fixture] [--test database-crash-recovery|oauth-client-credentials|prometheus-credential|credential-context|engine-access-coordination|service-account|tenant-invitation|catalog-reference-candidates|catalog-integrity|standard-collection-removal|invitation-enrollment-removal|execution-audience|duckdb-runtime-catalog|security-module-repair|security-access-request-repair|execution-authorization-lease-boundary|internal-task-authorization|portal-runtime-removal|service-execution-audit|develop-execution-audit|workbench-runtime|workbench-data-application|workbench-catalog-read|workbench-resource-grant|model-catalog-read|standard-catalog-read|service-catalog-read|develop-catalog-read|develop-transfer-execution|quality-catalog-read|quality-plans|model-writer-decoupling|catalog-engine-descriptor-read|catalog-project-group-read|transfer-task-provider|transfer-task-create|transfer-run|export-execution-provenance]" >&2
            exit 2
            ;;
    esac
done

if [ "$TEST_FILTER" = cleanup-authorization ] && [ "$PACKAGE_FILTER" != iam ]; then
    echo "cleanup-authorization requires --package iam" >&2
    exit 2
fi
if [ "$TEST_FILTER" = browser-login-e2e ] && [ -n "$PACKAGE_FILTER" ] && [ "$PACKAGE_FILTER" != api ]; then
    echo "browser-login-e2e requires --package api or no package filter" >&2
    exit 2
fi

ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
WORK_DIR=$(mktemp -d "${TMPDIR:-/tmp}/addp-system-iam-postgres.XXXXXX")
BROWSER_FIXTURE_ACTIVE=0

cleanup() {
    status=$?
    cleanup_failed=0
    trap - EXIT
    if [ "$BROWSER_FIXTURE_ACTIVE" = 1 ]; then
        # If the test process failed or was interrupted, still own the IAM
        # lock while resetting its disposable schemas.
        if ! go test ./internal/testsupport -run '^TestResetDisposablePostgresForGate$' \
            -count=1 -timeout=1m -v > "$WORK_DIR/browser-cleanup.log" 2>&1 ||
           ! grep -q -- '^--- PASS: TestResetDisposablePostgresForGate ' "$WORK_DIR/browser-cleanup.log"; then
            echo "System IAM browser fixture cleanup failed" >&2
            status=1
            cleanup_failed=1
        fi
    fi
    if [ -f "$WORK_DIR/crash-recovery-owner" ]; then
        # The Go test normally removes its container. This owner-marked sweep
        # also handles an interrupted/failed test process or partial creation.
        python3 - "$WORK_DIR/crash-recovery-owner" <<'PY' || { status=1; cleanup_failed=1; }
import json, re, subprocess, sys
from pathlib import Path

owner = Path(sys.argv[1]).read_text().strip()
if not re.fullmatch(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", owner):
    sys.exit("invalid IAM crash-recovery cleanup owner")
label = "addp.test.iam-crash-recovery=" + owner
def docker(*args):
    result = subprocess.run(["docker", *args], text=True, capture_output=True, timeout=45)
    if result.returncode:
        sys.exit("IAM crash-recovery cleanup could not verify Docker state")
    return result.stdout.strip()
volumes = []
for identity in docker("ps", "-aq", "--no-trunc", "--filter", "label=" + label).split():
    fact = json.loads(docker("inspect", "--format", "{{json .}}", identity))
    mounts = fact.get("Mounts", [])
    if (not re.fullmatch(r"[0-9a-f]{64}", identity) or fact.get("Id") != identity
            or fact.get("Config", {}).get("Labels", {}).get("addp.test.iam-crash-recovery") != owner
            or len(mounts) != 1 or mounts[0].get("Type") != "volume"
            or mounts[0].get("Destination") != "/var/lib/postgresql/data"):
        sys.exit("refusing foreign IAM crash-recovery cleanup target")
    volumes.append(mounts[0]["Name"])
    docker("rm", "--force", "--volumes", identity)
if docker("ps", "-aq", "--no-trunc", "--filter", "label=" + label):
    sys.exit("IAM crash-recovery cleanup left a container")
remaining = docker("volume", "ls", "--format", "{{.Name}}").splitlines()
if set(volumes).intersection(remaining):
    sys.exit("IAM crash-recovery cleanup left a volume")
PY
    fi
    if [ "$cleanup_failed" = 1 ]; then
        echo "System IAM cleanup evidence retained: $WORK_DIR" >&2
    else
        rm -rf "$WORK_DIR"
    fi
    exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

if [ "$TEST_FILTER" != database-crash-recovery ] && [ -z "${ADDP_SYSTEM_POSTGRES_TEST_DSN:-}" ]; then
    echo "ADDP_SYSTEM_POSTGRES_TEST_DSN must reference a disposable PostgreSQL 15+ database" >&2
    exit 1
fi

SOURCE_ROOT="${SOURCE_ROOT:-$ROOT_DIR}"
SOURCE_ROOT=$(cd "$SOURCE_ROOT" && pwd -P)
source_checkout=$(git -C "$SOURCE_ROOT" rev-parse --show-toplevel)
source_commit=$(git -C "$SOURCE_ROOT" rev-parse HEAD)
if [ "$source_checkout" != "$SOURCE_ROOT" ] ||
   ! git -C "$ROOT_DIR" merge-base --is-ancestor "$source_commit" HEAD ||
   ! [ -f "$SOURCE_ROOT/system/backend/go.mod" ] ||
   ! grep -qx 'module github.com/addp/system' "$SOURCE_ROOT/system/backend/go.mod"; then
    echo "--source-root must be an ADDP checkout whose commit belongs to this repository" >&2
    exit 1
fi

if [ "$TEST_FILTER" != database-crash-recovery ]; then
    source "$ROOT_DIR/scripts/infra/ports.sh"
    addp_infra_verify_test_postgres_dsn "$ADDP_SYSTEM_POSTGRES_TEST_DSN"
elif [ -n "$PACKAGE_FILTER" ] && [ "$PACKAGE_FILTER" != api ]; then
    echo "database-crash-recovery requires --package api or no package filter" >&2
    exit 2
fi

# All checkouts share the same local IAM test database. Keep the open file
# description alive in this shell and its children until the entire gate exits.
# Never unlink the file: another process could otherwise lock a new inode.
exec 9>>/tmp/addp-system-iam-postgres-gate.lock
python3 - <<'PY'
import fcntl
import sys

try:
    fcntl.flock(9, fcntl.LOCK_EX | fcntl.LOCK_NB)
except BlockingIOError:
    sys.exit("System IAM PostgreSQL gate is already running; run gates serially")
PY

cd "$SOURCE_ROOT/system/backend"

run_without_skips() {
    package=$1
    pattern=$2
    log_name=$(printf '%s' "$package" | tr '/.' '__')
    log_path="$WORK_DIR/$log_name.log"

    # Full forward-migration replay can exceed Go's default 10-minute package
    # budget. Keep every package bounded; CI separately bounds the whole job.
    go test "$package" -run "$pattern" -count=1 -timeout=20m -v 2>&1 | tee "$log_path"
    if grep -q -- '--- SKIP:' "$log_path"; then
        echo "PostgreSQL release gate refuses skipped tests in $package" >&2
        exit 1
    fi
    if [ "$TEST_FILTER" = develop-file-definition ] && [ "$package" = ./internal/migration ]; then
        grep -q -- '^--- PASS: TestRunnerAgainstPostgres ' "$log_path" || { echo "PostgreSQL gate requires full migration runner PASS" >&2; exit 1; }
        grep -q -- '^--- PASS: TestDevelopFileReadPermissionDefinitionAgainstPostgres ' "$log_path" || {
            echo "PostgreSQL gate requires the real unassigned permission definition migration test" >&2
            exit 1
        }
    fi
    if [ "$TEST_FILTER" = workflow-private-files ] && { [ "$package" = ./internal/migration ] || [ "$package" = ./internal/api ]; }; then
        case "$package" in
            ./internal/migration) required_test=TestWorkflowPrivateFilesRuntimeForwardMigrationAgainstPostgres ;;
            ./internal/api) required_test=TestWorkflowPrivateFilesRuntimeAuthAgainstPostgres ;;
        esac
        grep -q -- "^--- PASS: $required_test " "$log_path" || { echo "PostgreSQL gate requires real Workflow private files Runtime PASS in $package" >&2; exit 1; }
    fi
    if [ "$TEST_FILTER" = develop-file-runtime ] && { [ "$package" = ./internal/migration ] || [ "$package" = ./internal/api ]; }; then
        case "$package" in
            ./internal/migration) required_test=TestDevelopFileExecutionRuntimeForwardMigrationAgainstPostgres ;;
            ./internal/api) required_test=TestDevelopFileRuntimeAuthContextAgainstPostgres ;;
        esac
        grep -q -- "^--- PASS: $required_test " "$log_path" || { echo "PostgreSQL gate requires real Develop file runtime PASS in $package" >&2; exit 1; }
    fi
    if [ "$TEST_FILTER" = develop-file-inputs ] && [ "$package" = ./internal/migration ]; then
        grep -q -- '^--- PASS: TestDevelopControlledFileInputsForwardMigrationAgainstPostgres ' "$log_path" || { echo "PostgreSQL gate requires real controlled file input migration PASS" >&2; exit 1; }
    fi
    if [ "$TEST_FILTER" = develop-file-authorization ] && [ "$package" = ./internal/iam ]; then
        grep -q -- '^--- PASS: TestDevelopFileAuthorizationAgainstPostgres ' "$log_path" || {
            echo "PostgreSQL gate requires real Develop file authorization test" >&2
            exit 1
        }
    fi
    if [ "$TEST_FILTER" = cleanup-authorization ] && [ "$package" = ./internal/iam ]; then
        grep -q -- '^--- PASS: TestCleanupAuthorizationAgainstPostgres ' "$log_path" || {
            echo "PostgreSQL release gate requires the real Cleanup authorization test" >&2
            exit 1
        }
    fi
}

run_browser_login() {
    (
        source "$SOURCE_ROOT/scripts/utils/node-runtime.sh"
        addp_clear_node_service_credentials || exit 1
        addp_require_node_runtime || exit 1
        for frontend in workbench portal; do
            npm --prefix "$SOURCE_ROOT/$frontend/frontend" run build -- --outDir "$WORK_DIR/$frontend"
        done
    )
    run_without_skips ./internal/testsupport '^TestResetDisposablePostgresForGate$'
    BROWSER_FIXTURE_ACTIVE=1
    ADDP_SYSTEM_LOGIN_BROWSER_BUILD_DIR="$WORK_DIR" \
        run_without_skips ./internal/api '^TestBrowserLoginE2E$'
    for name in Workbench Portal; do
        grep -q -- "^    --- PASS: TestBrowserLoginE2E/$name " "$WORK_DIR/__internal_api.log" || {
            echo "PostgreSQL release gate requires successful real browser login through $name" >&2
            exit 1
        }
    done
    BROWSER_FIXTURE_ACTIVE=0
}

run_notebook_identity_fixture() {
    # The parent gate owns the disposable IAM DB lock throughout the patched
    # identity checkout. The unmodified product checkout is never patched.
    (
        cd "$ROOT_DIR"
        ADDP_NOTEBOOK_IDENTITY_POSTGRES=1 ADDP_NOTEBOOK_IDENTITY_SOURCE_ROOT="$SOURCE_ROOT" python3 -m unittest \
            scripts.test.develop-notebook-storage-online_test.NotebookFixtureCompileTest
    )
}

if [ "$TEST_FILTER" = browser-login-e2e ]; then
    run_browser_login
    exit 0
fi

if [ "$TEST_FILTER" = database-crash-recovery ] || { [ -z "$PACKAGE_FILTER" ] && [ -z "$TEST_FILTER" ]; }; then
    ADDP_SYSTEM_DATABASE_CRASH_RECOVERY_INTEGRATION=1 ADDP_SYSTEM_DATABASE_CRASH_RECOVERY_STATE_DIR="$WORK_DIR" \
        run_without_skips ./internal/api '^TestIAMDatabaseCrashRecovery$'
    if [ "$TEST_FILTER" = database-crash-recovery ]; then
        exit 0
    fi
fi

run_without_skips ./internal/testsupport '^TestResetDisposablePostgresForGate$'
if [ "$TEST_FILTER" = redis-core-wiring ]; then
    : "${ADDP_REDIS_CORE_ENDPOINT:?owned Redis core endpoint required}"
    : "${ADDP_REDIS_CORE_PASSWORD:?owned Redis core credential required}"
    # The standard IAM gate owns its disposable PG lock until both protocol
    # processes exit and the exact fixed-source identity has been discarded.
    BROWSER_FIXTURE_ACTIVE=1
    (cd "$ROOT_DIR" && python3 -m scripts.test.redis-core-http-online_test --real-wiring)
    exit 0
fi
if [ "$TEST_FILTER" = notebook-storage-fixture ]; then
    if [ -n "$PACKAGE_FILTER" ] && [ "$PACKAGE_FILTER" != online-fixture ]; then
        echo "notebook-storage-fixture requires --package online-fixture or no package filter" >&2
        exit 2
    fi
    run_notebook_identity_fixture
    exit 0
fi
case "$PACKAGE_FILTER" in
    "") packages=(./internal/iam ./internal/iam/oauth ./internal/api ./internal/migration ./internal/engineaccess ./internal/repository ./cmd/online-test-fixture) ;;
    iam) packages=(./internal/iam) ;;
    oauth) packages=(./internal/iam/oauth) ;;
    api) packages=(./internal/api) ;;
    migration) packages=(./internal/migration) ;;
    repository) packages=(./internal/repository) ;;
    engineaccess) packages=(./internal/engineaccess) ;;
    online-fixture) packages=(./cmd/online-test-fixture) ;;
    *)
        echo "unsupported System IAM PostgreSQL gate package: $PACKAGE_FILTER" >&2
        exit 2
        ;;
esac
test_pattern='AgainstPostgres$'
case "$TEST_FILTER" in
    engine-management-reader)
        case "$PACKAGE_FILTER" in
            migration) test_pattern='^TestEngineManagementReaderForwardMigrationAgainstPostgres$' ;;
            online-fixture) test_pattern='^TestNotebookEngineReaderIdentityAgainstPostgres$' ;;
            *) echo "engine-management-reader requires --package migration or online-fixture" >&2; exit 2 ;;
        esac
        ;;
    browser-login)
        case "$PACKAGE_FILTER" in
            iam) test_pattern='^Test(BrowserLoginAndContextOptions|ContextSelectionServices|MFAService|MFASessionClosure|ContextSwitchService)AgainstPostgres$' ;;
            api) test_pattern='^Test(BootstrapBrowserLogin|SimplePlatformAdministratorLogin)AgainstPostgres$' ;;
            *) echo "browser-login requires --package iam or api" >&2; exit 2 ;;
        esac
        ;;
    develop-file-definition)
        [ "$PACKAGE_FILTER" = migration ] || { echo "develop-file-definition requires --package migration" >&2; exit 2; }
        test_pattern='^Test(DevelopFileReadPermissionDefinition|Runner)AgainstPostgres$'
        ;;
    manager-pg-read)
        [ "$PACKAGE_FILTER" = migration ] || { echo "manager-pg-read requires --package migration" >&2; exit 2; }
        test_pattern='^Test(ManagerPGReadCheckRuntimeForwardMigration|Runner)AgainstPostgres$'
        ;;
    manager-parquet-content)
        [ "$PACKAGE_FILTER" = migration ] || { echo "manager-parquet-content requires --package migration" >&2; exit 2; }
        test_pattern='^TestManagerParquetContentRuntimeForwardMigrationAgainstPostgres$'
        ;;
    workflow-private-files)
        case "$PACKAGE_FILTER" in
            migration) test_pattern='^TestWorkflowPrivateFilesRuntimeForwardMigrationAgainstPostgres$' ;;
            api) test_pattern='^TestWorkflowPrivateFilesRuntimeAuthAgainstPostgres$' ;;
            *) echo "workflow-private-files requires --package migration or api" >&2; exit 2 ;;
        esac
        ;;
    develop-file-runtime)
        case "$PACKAGE_FILTER" in
            migration) test_pattern='^TestDevelopFileExecutionRuntimeForwardMigrationAgainstPostgres$' ;;
            api) test_pattern='^TestDevelopFileRuntimeAuthContextAgainstPostgres$' ;;
            *) echo "develop-file-runtime requires --package migration or api" >&2; exit 2 ;;
        esac
        ;;
    develop-file-inputs)
        [ "$PACKAGE_FILTER" = migration ] || { echo "develop-file-inputs requires --package migration" >&2; exit 2; }
        test_pattern='^TestDevelopControlledFileInputsForwardMigrationAgainstPostgres$'
        ;;
    develop-file-authorization)
        [ "$PACKAGE_FILTER" = iam ] || { echo "develop-file-authorization requires --package iam" >&2; exit 2; }
        test_pattern='^TestDevelopFileAuthorizationAgainstPostgres$'
        ;;
    cleanup-authorization)
        test_pattern='^TestCleanupAuthorizationAgainstPostgres$'
        ;;
    catalog-browser)
        [ "$PACKAGE_FILTER" = "online-fixture" ] || { echo "catalog-browser requires --package online-fixture" >&2; exit 2; }
        test_pattern='^TestCatalogBrowserIdentitiesAgainstPostgres$'
        ;;
    develop-query-read)
        case "$PACKAGE_FILTER" in
            iam) test_pattern='^TestExecutionAuthorizationServiceAgainstPostgres$' ;;
            engineaccess) test_pattern='^TestFulfillmentArbitrationAgainstPostgres$/^production_first_acceptance_and_historical_retry$/^current_complete_source_read_rules$/^trusted_current_User_credential_and_precise_rules$/^Develop_query_current_Grants_and_final_Meta_recheck$' ;;
            migration) test_pattern='^TestDevelopQueryReadCheckRuntimeForwardMigrationAgainstPostgres$' ;;
            *) echo "develop-query-read requires --package iam|engineaccess|migration" >&2; exit 2 ;;
        esac
        ;;
    execution-subject-roles)
        if [ "$PACKAGE_FILTER" != "iam" ]; then
            echo "execution-subject-roles test requires --package iam" >&2
            exit 2
        fi
        test_pattern='^TestExecutionAuthorizationServiceAgainstPostgres$'
        ;;
    ontology-rule-delegation)
        [ "$PACKAGE_FILTER" = "iam" ] || { echo "ontology-rule-delegation requires --package iam" >&2; exit 2; }
        test_pattern='^TestDelegationServiceAgainstPostgres$'
        ;;
    administrator-governance)
        case "$PACKAGE_FILTER" in
            iam) test_pattern='^TestAdministratorGovernanceAgainstPostgres$' ;;
            api) test_pattern='^TestAdministratorGovernanceAPIAuthenticationAgainstPostgres$' ;;
            migration) test_pattern='^Test(AdministratorGovernanceForwardMigration|Runner)AgainstPostgres$' ;;
            *) echo "administrator-governance requires --package iam, api or migration" >&2; exit 2 ;;
        esac
        ;;
    tenant-functional-roles)
        case "$PACKAGE_FILTER" in
            migration) test_pattern='^Test(TenantFunctionalRolesForwardMigration|Runner)AgainstPostgres$' ;;
            iam) test_pattern='^Test(TenantAdministrationClosure|AuthContextService)AgainstPostgres$' ;;
            *) echo "tenant-functional-roles requires --package iam or migration" >&2; exit 2 ;;
        esac
        ;;
    tiff-mask)
        [ "$PACKAGE_FILTER" = migration ] || { echo "tiff-mask requires --package migration" >&2; exit 2; }
        test_pattern='^Test(TIFFMaskForwardMigration|Runner)AgainstPostgres$'
        ;;
    production-results)
        [ "$PACKAGE_FILTER" = migration ] || { echo "production-results requires --package migration" >&2; exit 2; }
        test_pattern='^TestProductionResultIdentityForwardMigrationAgainstPostgres$'
        ;;
    production-sources)
        [ "$PACKAGE_FILTER" = engineaccess ] || { echo "production-sources requires --package engineaccess" >&2; exit 2; }
        test_pattern='^TestFulfillmentArbitrationAgainstPostgres$/^production_first_acceptance_and_historical_retry$/^(initial_production_observes_actual_sources_and_persistent_target_history_without_issuing|initial_production_grant_terminal_lifecycle|file_production_grant_lifecycle)$'
        ;;
    meta-collection)
        case "$PACKAGE_FILTER" in
            engineaccess) test_pattern='^TestFulfillmentArbitrationAgainstPostgres$/^(meta_collection_runtime|collection_current_function_and_engine_scope)$' ;;
            migration) test_pattern='^TestMetaCollectionRetirementForwardMigrationAgainstPostgres$' ;;
            *) echo "meta-collection requires --package engineaccess or migration" >&2; exit 2 ;;
        esac
        ;;
    iceberg-read)
        [ "$PACKAGE_FILTER" = engineaccess ] || { echo "iceberg-read requires --package engineaccess" >&2; exit 2; }
        test_pattern='^TestFulfillmentArbitrationAgainstPostgres$/^production_first_acceptance_and_historical_retry$/^file_composition_source_grants$/^iceberg_rest$/^iceberg$'
        ;;
    file-composition)
        case "$PACKAGE_FILTER" in
            engineaccess) test_pattern='^TestFulfillmentArbitrationAgainstPostgres$/^production_first_acceptance_and_historical_retry$/^file_composition_source_grants$' ;;
            migration) test_pattern='^TestExactNativeObjectGrants(CompositionModes)?ForwardMigrationAgainstPostgres$' ;;
            *) echo "file-composition requires --package engineaccess or migration" >&2; exit 2 ;;
        esac
        ;;
    source-visibility)
        [ "$PACKAGE_FILTER" = engineaccess ] || { echo "source-visibility requires --package engineaccess" >&2; exit 2; }
        test_pattern='^TestFulfillmentArbitrationAgainstPostgres$/^production_first_acceptance_and_historical_retry$/^current_complete_source_read_rules$'
        ;;
    manager-grib-cog)
        [ "$PACKAGE_FILTER" = migration ] || { echo "manager-grib-cog requires --package migration" >&2; exit 2; }
        test_pattern='^TestManagerGRIBCOGForwardMigrationAgainstPostgres$'
        ;;
    git-scope)
        [ "$PACKAGE_FILTER" = engineaccess ] || { echo "git-scope requires --package engineaccess" >&2; exit 2; }
        test_pattern='^TestFulfillmentArbitrationAgainstPostgres$/^production_first_acceptance_and_historical_retry$/^independent_grant_formal_commands$/^Git_repository_grant_covers_only_its_live_files$/^scan_and_preview$'
        ;;
    manager-search)
        [ "$PACKAGE_FILTER" = engineaccess ] || { echo "manager-search requires --package engineaccess" >&2; exit 2; }
        test_pattern='^TestFulfillmentArbitrationAgainstPostgres$/^production_first_acceptance_and_historical_retry$/^current_complete_source_read_rules$/^trusted_current_User_credential_and_precise_rules$/^Manager_search_uses_current_source_rules_and_exact_delegation$'
        ;;
    manager-source)
        [ "$PACKAGE_FILTER" = engineaccess ] || { echo "manager-source requires --package engineaccess" >&2; exit 2; }
        test_pattern='^TestFulfillmentArbitrationAgainstPostgres$/^production_first_acceptance_and_historical_retry$/^(current_complete_source_read_rules|file_composition_source_grants)$/^(Manager_complete_source_execution_authorization|ftp|nfs)$'
        ;;
    filegdb-export-source)
        [ "$PACKAGE_FILTER" = engineaccess ] || { echo "filegdb-export-source requires --package engineaccess" >&2; exit 2; }
        test_pattern='^TestFulfillmentArbitrationAgainstPostgres$/^production_first_acceptance_and_historical_retry$/^current_complete_source_read_rules$/^FileGDB_export_exact_source_authorization$'
        ;;
    engine-deployments)
        case "$PACKAGE_FILTER" in
            repository) test_pattern='^TestEngineDeploymentDeclarationsAgainstPostgres$' ;;
            api) test_pattern='^TestEngineDeploymentHTTPAuditAgainstPostgres$' ;;
            migration) test_pattern='^Test(EngineDeploymentPublication|Runner)AgainstPostgres$' ;;
            *) echo "engine-deployments requires --package repository, api or migration" >&2; exit 2 ;;
        esac
        ;;
    discovery-routing)
        [ "$PACKAGE_FILTER" = repository ] || { echo "discovery-routing requires --package repository" >&2; exit 2; }
        test_pattern='^TestDiscoveryWriterFailoverAgainstPostgres$'
        ;;
    host-nodes)
        [ "$PACKAGE_FILTER" = repository ] || { echo "host-nodes requires --package repository" >&2; exit 2; }
        test_pattern='^TestHostNodeIdentityVersionAndBindingAgainstPostgres$'
        ;;
    observability-identity)
        [ "$PACKAGE_FILTER" = repository ] || { echo "observability-identity requires --package repository" >&2; exit 2; }
        test_pattern='^TestObservabilityIdentityProjectionAgainstPostgres$'
        ;;
    agent-session-organization)
        [ "$PACKAGE_FILTER" = migration ] || { echo "agent-session-organization requires --package migration" >&2; exit 2; }
        test_pattern='^TestAgentSessionOrganizationForwardMigrationAgainstPostgres$'
        ;;
    unified-data-authorizer)
        [ "$PACKAGE_FILTER" = migration ] || { echo "unified-data-authorizer requires --package migration" >&2; exit 2; }
        test_pattern='^Test(UnifiedDataAuthorizer(AssignedSessionRefresh|ForwardMigration)|Runner)AgainstPostgres$'
        ;;
    task-authorization)
        case "$PACKAGE_FILTER" in
            iam) test_pattern='^TestTaskAuthorizationSubjectAgainstPostgres$' ;;
            migration) test_pattern='^Test(TransferTaskAuthorizationForwardMigration|Runner)AgainstPostgres$' ;;
            *) echo "task-authorization requires --package iam or migration" >&2; exit 2 ;;
        esac
        ;;
    standard-platform-units)
        [ "$PACKAGE_FILTER" = migration ] || { echo "standard-platform-units requires --package migration" >&2; exit 2; }
        test_pattern='^TestStandardPlatformUnitsForwardMigrationAgainstPostgres$'
        ;;
    resource-alert-rules)
        [ "$PACKAGE_FILTER" = migration ] || { echo "resource-alert-rules requires --package migration" >&2; exit 2; }
        test_pattern='^Test(PlatformResourceAlertRulesForwardMigration|Runner)AgainstPostgres$'
        ;;
    platform-alert-management)
        [ "$PACKAGE_FILTER" = migration ] || { echo "platform-alert-management requires --package migration" >&2; exit 2; }
        test_pattern='^Test(PlatformAlertManagementForwardMigration|PlatformServiceAvailabilityRulesForwardMigration|PlatformHTTPQualityForwardMigration|PlatformTraceForwardMigration|Runner)AgainstPostgres$'
        ;;
    engine-address)
        [ "$PACKAGE_FILTER" = repository ] || { echo "engine-address requires --package repository" >&2; exit 2; }
        test_pattern='^TestEngineCredentialUpdateAfterJSONBAddressAgainstPostgres$'
        ;;
    authorization-facts)
        case "$PACKAGE_FILTER" in
            migration) test_pattern='^Test((Meta|Catalog)AuthorizationFacts|MetaNodeIdentity)ForwardMigrationAgainstPostgres$' ;;
            api) test_pattern='^TestEngineAccessDelegationAgainstPostgres$' ;;
            *) echo "authorization-facts test requires --package migration or api" >&2; exit 2 ;;
        esac
        ;;
    source-grant-relations)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "source-grant-relations test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^Test(SourceGrantRelations|SourceDataItemBoundary(Identity)?|SourceSingleRecordTargets|ExactNativeObjectGrants(CompositionModes)?|MinIONodeSourceGrants|RecursiveEngineRoot|CatalogNodeScopes|CatalogDatabaseNamespace)ForwardMigrationAgainstPostgres$'
        ;;
    oauth-client-credentials)
        if [ "$PACKAGE_FILTER" != "api" ]; then
            echo "oauth-client-credentials test requires --package api" >&2
            exit 2
        fi
        test_pattern='^TestIAMOAuthClientCredentialsAuthContextAgainstPostgres$'
        ;;
    prometheus-credential)
        if [ "$PACKAGE_FILTER" != "iam" ]; then
            echo "prometheus-credential test requires --package iam" >&2
            exit 2
        fi
        test_pattern='^TestPrometheusCredentialAgainstPostgres$'
        ;;
    export-execution-provenance)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "export-execution-provenance test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestExportExecutionProvenanceMigrationAgainstPostgres$'
        ;;
    "") ;;
    credential-context)
        if [ "$PACKAGE_FILTER" != "iam" ]; then
            echo "credential-context test requires --package iam" >&2
            exit 2
        fi
        test_pattern='^Test(DelegationService|ExecutionAuthorizationService|NotebookSessionAuthorizationService|CredentialValidationEvidence|BrowserAuthenticationClock)AgainstPostgres$'
        ;;
    engine-access-coordination)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "engine-access-coordination test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^Test(NodeSourceGrants|SourceDeny|SourceDenyRelease|FulfillmentOutcome|FulfillmentGrant|FulfillmentGrantRevocation|FulfillmentGrantRevocationExpiry|FulfillmentRecoveryPermission|FulfillmentHandlingPermission|FulfillmentBasis|ApprovalRequirement|SharingExpiry|SourceGrantRelations)ForwardMigrationAgainstPostgres$'
        ;;
    ontology-backend)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "ontology-backend test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^Test(Ontology(Runtime|Backend)|PlatformOntologyInspection)ForwardMigrationAgainstPostgres$'
        ;;
    internal-task-authorization)
        if [ "$PACKAGE_FILTER" != "iam" ]; then
            echo "internal-task-authorization test requires --package iam" >&2
            exit 2
        fi
        test_pattern='^Test(InternalTaskAuthorization|ExecutionAuthorizationService)AgainstPostgres$'
        ;;
    quality-plans)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "quality-plans test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestQuality(Plans|Rules|StandardReference|EngineDescriptor)ForwardMigrationAgainstPostgres$'
        ;;
    service-account)
        if [ "$PACKAGE_FILTER" != "iam" ]; then
            echo "service-account test requires --package iam" >&2
            exit 2
        fi
        test_pattern='^TestTenantServiceAccountServiceAgainstPostgres$'
        ;;
    tenant-invitation)
        if [ "$PACKAGE_FILTER" != "iam" ]; then
            echo "tenant-invitation test requires --package iam" >&2
            exit 2
        fi
        test_pattern='^TestTenantInvitationServiceAgainstPostgres$'
        ;;
    catalog-reference-candidates)
        if [ "$PACKAGE_FILTER" != "iam" ]; then
            echo "catalog-reference-candidates test requires --package iam" >&2
            exit 2
        fi
        test_pattern='^TestCatalogReferenceCandidatesAgainstPostgres$'
        ;;
    catalog-integrity)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "catalog-integrity test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^Test(Runner|QueryDraftForwardMigration|KnowledgeBatchForwardMigration|KnowledgeRegistryForwardMigration|DetectionWorkflowForwardMigration|PromptWorkflowForwardMigration|EngineAccessDelegationRoleForwardMigration|SourceDataAuthorizerRoleForwardMigration|MonitorCDCRiskForwardMigration|TransferCDCTargetConnectionForwardMigration)AgainstPostgres$'
        ;;
    standard-collection-removal)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "standard-collection-removal test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestStandardCollectionRemovalForwardMigrationAgainstPostgres$'
        ;;
    execution-audience)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "execution-audience test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestExecutionAudience.*AgainstPostgres$'
        ;;
    duckdb-runtime-catalog)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "duckdb-runtime-catalog test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestDuckDBRuntimeCatalogForwardMigrationAgainstPostgres$'
        ;;
    security-module-repair)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "security-module-repair test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestSecurityModuleDirtyMigrationRepairAgainstPostgres$'
        ;;
    security-access-request-repair)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "security-access-request-repair test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestSecurityProtectionAccessRequestDirtyMigrationRepairAgainstPostgres$'
        ;;
    process-cgroup-repair)
        [ "$PACKAGE_FILTER" = migration ] || { echo "process-cgroup-repair requires --package migration" >&2; exit 2; }
        test_pattern='^TestProcessCgroupDirtyMigrationRepairAgainstPostgres$'
        ;;
    invitation-enrollment-removal)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "invitation-enrollment-removal test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestInvitationEnrollmentTicketRemovalForwardMigrationAgainstPostgres$'
        ;;
    execution-authorization-lease-boundary)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "execution-authorization-lease-boundary test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestExecutionAuthorizationLeaseBoundaryForwardMigrationAgainstPostgres$'
        ;;
    portal-runtime-removal)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "portal-runtime-removal test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestPortalTenantRuntimeRemovalForwardMigrationAgainstPostgres$'
        ;;
    service-execution-audit)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "service-execution-audit test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestServiceExecutionAuditForwardMigrationAgainstPostgres$'
        ;;
    develop-execution-audit)
        if [ "$PACKAGE_FILTER" != "api" ]; then
            echo "develop-execution-audit test requires --package api" >&2
            exit 2
        fi
        test_pattern='^TestDevelopExecutionServiceAuditPersistsAgainstPostgres$'
        ;;
    workbench-runtime)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "workbench-runtime test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestWorkbenchRuntimeForwardMigrationAgainstPostgres$'
        ;;
    workbench-data-application)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "workbench-data-application test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestWorkbenchDataApplicationForwardMigrationAgainstPostgres$'
        ;;
    workbench-catalog-read)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "workbench-catalog-read test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestWorkbenchCatalogReadForwardMigrationAgainstPostgres$'
        ;;
    workbench-resource-grant)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "workbench-resource-grant test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestWorkbenchResourceGrantForwardMigrationAgainstPostgres$'
        ;;
    model-catalog-read)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "model-catalog-read test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestModelCatalogReadForwardMigrationAgainstPostgres$'
        ;;
    standard-catalog-read)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "standard-catalog-read test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestStandardCatalogReadForwardMigrationAgainstPostgres$'
        ;;
    service-catalog-read)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "service-catalog-read test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestServiceCatalogReadForwardMigrationAgainstPostgres$'
        ;;
    develop-catalog-read)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "develop-catalog-read test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestDevelopCatalogReadForwardMigrationAgainstPostgres$'
        ;;
    develop-transfer-execution)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "develop-transfer-execution test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestDevelopTransferExecutionForwardMigrationAgainstPostgres$'
        ;;
    quality-catalog-read)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "quality-catalog-read test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestQualityCatalogReadForwardMigrationAgainstPostgres$'
        ;;
    model-writer-decoupling)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "model-writer-decoupling test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestModelWriterDecouplingForwardMigrationAgainstPostgres$'
        ;;
    catalog-engine-descriptor-read)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "catalog-engine-descriptor-read test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestCatalogEngineDescriptorReadForwardMigrationAgainstPostgres$'
        ;;
    catalog-project-group-read)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "catalog-project-group-read test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestCatalogProjectGroupReadForwardMigrationAgainstPostgres$'
        ;;
    transfer-task-provider)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "transfer-task-provider test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestTransferTaskProviderForwardMigrationAgainstPostgres$'
        ;;
    production-receipt-runtime)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "production-receipt-runtime requires --package migration" >&2; exit 2
        fi
        test_pattern='^Test((ProductionReceipt|DevelopProductionReceipt)ForwardMigration|FileProductionRuntimeForwardMigration)AgainstPostgres$'
        ;;
    graph-protection-runtime)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "graph-protection-runtime requires --package migration" >&2; exit 2
        fi
        test_pattern='^TestGraphProtectionRuntimeForwardMigrationAgainstPostgres$'
        ;;
    transfer-run)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "transfer-run test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestTransferRunDelegationMigrationAgainstPostgres$'
        ;;
    transfer-task-create)
        if [ "$PACKAGE_FILTER" != "migration" ]; then
            echo "transfer-task-create test requires --package migration" >&2
            exit 2
        fi
        test_pattern='^TestTransferTaskCreateDelegationMigrationAgainstPostgres$'
        ;;
    *)
        echo "unsupported System IAM PostgreSQL gate test: $TEST_FILTER" >&2
        exit 2
        ;;
esac
# The default API gate also runs the actual Python Runtime authentication probe.
# T1 Go runs may skip this cross-language integration; a selected T2 may not.
if { [ -z "$TEST_FILTER" ] || [ "$TEST_FILTER" = workflow-private-files ]; } && { [ -z "$PACKAGE_FILTER" ] || [ "$PACKAGE_FILTER" = api ]; }; then
    export ADDP_WORKFLOW_PRIVATE_FILES_PYTHON="${ADDP_WORKFLOW_PRIVATE_FILES_PYTHON:-$SOURCE_ROOT/engines/geopython-workflow/venv/bin/python}"
    [ -x "$ADDP_WORKFLOW_PRIVATE_FILES_PYTHON" ] || { echo "Workflow private files T2 requires the standard GeoPython Python environment (or ADDP_WORKFLOW_PRIVATE_FILES_PYTHON)" >&2; exit 1; }
fi

for package in "${packages[@]}"; do
    if [ "$package" = ./internal/engineaccess ] && { [ -z "$TEST_FILTER" ] || [ "$TEST_FILTER" = git-scope ]; }; then
        # Build before issuing short-lived credentials. Each peer owns its module's internal APIs.
        go -C "$SOURCE_ROOT/meta/backend" test -tags git_scope_integration -c -o "$WORK_DIR/meta" ./internal/service
        go -C "$SOURCE_ROOT/manager/backend" test -tags git_scope_integration -c -o "$WORK_DIR/manager" ./internal/api
        ADDP_GIT_SCOPE_TEST_DIR="$WORK_DIR" run_without_skips "$package" "$test_pattern"
        grep -Eq -- '--- PASS: .*/Git_repository_grant_covers_only_its_live_files/scan_and_preview ' "$WORK_DIR/__internal_engineaccess.log" || {
            echo "Git scope gate did not execute the Meta scan and Manager preview" >&2
            exit 1
        }
    else
        run_without_skips "$package" "$test_pattern"
    fi
    if [ "$package" = ./internal/engineaccess ] && [ -z "$TEST_FILTER" ]; then
        run_without_skips ./internal/service '^TestTableWriteNativeIdentityAgainstPostgres$'
    fi
    if [ "$TEST_FILTER" = manager-search ]; then
        grep -Eq -- '--- PASS: .*/Manager_search_uses_current_source_rules_and_exact_delegation ' "$WORK_DIR/$(printf '%s' "$package" | tr '/.' '__').log" || {
            echo "Manager search PostgreSQL gate did not execute the actual search fixture" >&2
            exit 1
        }
    fi
done

if [ -z "$TEST_FILTER" ] && { [ -z "$PACKAGE_FILTER" ] || [ "$PACKAGE_FILTER" = online-fixture ]; }; then
    run_notebook_identity_fixture
fi

if [ -z "$PACKAGE_FILTER" ] && [ -z "$TEST_FILTER" ]; then
    run_browser_login
fi
