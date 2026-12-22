#!/usr/bin/env bash
# ADDP_T2_INPUT_FILES=scripts/test/module-platform-deployment.sh scripts/test/module-platform-startup.py scripts/infra/platform-database.sh scripts/prod/start.sh scripts/prod/prepare-module-databases.sh scripts/prod/system-meta-gateway.yml scripts/prod/release-images.py scripts/test/common-mysql-data-protection-gate.sh
# ADDP_T2_SERVICES=postgres
# ADDP_T2_REQUIRED_ENV=SERVICE_POSTGRES_TEST_DSN
# service-postgres-gate.sh - Run Service PostgreSQL integration tests against a disposable database.

set -euo pipefail

ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
WORK_DIR=$(mktemp -d "${TMPDIR:-/tmp}/addp-service-postgres.XXXXXX")
trap 'rm -rf "$WORK_DIR"' EXIT

if [ -z "${SERVICE_POSTGRES_TEST_DSN:-}" ]; then
    echo "SERVICE_POSTGRES_TEST_DSN must reference a disposable PostgreSQL 15+ database" >&2
    exit 1
fi
dsn_without_query=${SERVICE_POSTGRES_TEST_DSN%%\?*}
database=${dsn_without_query##*/}
case "$SERVICE_POSTGRES_TEST_DSN" in postgres://*/*|postgresql://*/*) ;; *) echo "SERVICE_POSTGRES_TEST_DSN must use a PostgreSQL URL" >&2; exit 1 ;; esac
case "$database" in *test*|*disposable*) ;; *) echo "SERVICE_POSTGRES_TEST_DSN must identify a disposable test database" >&2; exit 1 ;; esac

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
addp_infra_verify_test_postgres_dsn "$SERVICE_POSTGRES_TEST_DSN"

cd "$ROOT_DIR/service/backend"
go test ./internal/postgis ./internal/api ./internal/protection ./internal/repository ./internal/service -run '^(TestPostGISTableReadAgainstPostgres|TestTileServiceGlobalNameAgainstPostgres|TestSQLOutputContractNullabilityAgainstPostgres|TestServiceExecuteProtectionAgainstPostgres|TestServiceRoleChoiceAgainstPostgres|TestSQLRoleSelectionAgainstPostgres|TestConsumerCatalogAgainstPostgres|TestCatalogQueryServiceChangeFeedAgainstPostgres|TestQueryServiceConsumerContractMigrationAgainstPostgres|TestMetricSourcePublicationAgainstPostgres|TestAnalyticalPublicationMigrationAgainstPostgres|TestAnalyticalQueryExecutionAgainstPostgres|TestQueryServiceVersionAgainstPostgres|TestQueryServiceMetricReferencesAgainstPostgres)$' -count=1 -v 2>&1 | tee "$WORK_DIR/service.log"
if grep -q -- '--- SKIP:' "$WORK_DIR/service.log"; then
    echo "Service PostgreSQL gate refuses skipped tests" >&2
    exit 1
fi
