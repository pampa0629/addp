#!/usr/bin/env bash
# ADDP_T2_INPUT_FILES=common/domainreference/ scripts/test/module-platform-deployment.sh scripts/test/module-platform-startup.py scripts/infra/platform-database.sh scripts/prod/start.sh scripts/prod/prepare-module-databases.sh scripts/prod/system-meta-gateway.yml scripts/prod/release-images.py scripts/test/common-mysql-data-protection-gate.sh
# ADDP_T2_SERVICES=postgres
# ADDP_T2_REQUIRED_ENV=CATALOG_POSTGRES_TEST_DSN
# catalog-postgres-gate.sh - Run Catalog PostgreSQL integration tests against a disposable database.

set -euo pipefail

case "$#:${1:-}:${2:-}" in
    0::|2:--test:all) group=all ;;
    2:--test:projection) group=projection ;;
    *) echo "usage: $0 [--test all|projection]" >&2; exit 2 ;;
esac

ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
WORK_DIR=$(mktemp -d "${TMPDIR:-/tmp}/addp-catalog-postgres.XXXXXX")
trap 'rm -rf "$WORK_DIR"' EXIT

if [ -z "${CATALOG_POSTGRES_TEST_DSN:-}" ]; then
    echo "CATALOG_POSTGRES_TEST_DSN must reference a disposable PostgreSQL 15+ database" >&2
    exit 1
fi
dsn_without_query=${CATALOG_POSTGRES_TEST_DSN%%\?*}
database=${dsn_without_query##*/}
case "$CATALOG_POSTGRES_TEST_DSN" in postgres://*/*|postgresql://*/*) ;; *) echo "CATALOG_POSTGRES_TEST_DSN must use a PostgreSQL URL" >&2; exit 1 ;; esac
case "$database" in *test*|*disposable*) ;; *) echo "CATALOG_POSTGRES_TEST_DSN must identify a disposable test database" >&2; exit 1 ;; esac

source "$ROOT_DIR/scripts/infra/ports.sh"
addp_infra_verify_test_postgres_dsn "$CATALOG_POSTGRES_TEST_DSN"

cd "$ROOT_DIR/catalog/backend"
service_tests=ProjectionRefreshAndLease
if [ "$group" = all ]; then
    go test ./internal/repository -run '^TestCatalog(Migrate|FulfillmentChecks)AgainstPostgres$' -count=1 -v 2>&1 | tee "$WORK_DIR/catalog.log"
    service_tests+="|DomainOverviewUsesExactViewAndApprovedReferenceEvidence|RecommendedSuccessorUsesCatalogAggregateAndTenantBoundary|EntryGovernanceCertificationLifecycle|GovernanceCoverageAndSourceResolution|BatchGovernanceUsesPerEntryVersionsAndRollsBackAtomically|ResponsibilityRecoveryUsesEntryVisibility|FulfillmentProtectsCurationAndSyncCheckpoint|SharingDecisionIsAtomicImmutableAndRetryable|SharingFulfillmentRecovery"
fi
go test ./internal/service -run "^TestPostgres(${service_tests})$" -count=1 -v 2>&1 | tee -a "$WORK_DIR/catalog.log"
if [ "$group" = all ]; then
    go test ./internal/api -run '^TestPostgres(LifecycleRoutesUseCurrentVisibilityAndIndependentPermissions|CollectionRoutesSeparateFunctionsFromOrganizationResources|SharingDecisionRoutesUseExplicitPermissionAndUserIdentity)$' -count=1 -v 2>&1 | tee -a "$WORK_DIR/catalog.log"
fi
if ! grep -q '^--- PASS: TestPostgresProjectionRefreshAndLease ' "$WORK_DIR/catalog.log"; then
    echo "Catalog PostgreSQL projection check did not pass" >&2
    exit 1
fi
if grep -q -- '--- SKIP:' "$WORK_DIR/catalog.log"; then
    echo "Catalog PostgreSQL gate refuses skipped tests" >&2
    exit 1
fi
