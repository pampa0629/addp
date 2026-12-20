#!/usr/bin/env bash
# ADDP_T2_SERVICES=postgres
# ADDP_T2_INPUT_FILES=scripts/test/module-platform-deployment.sh scripts/test/module-platform-startup.py scripts/infra/platform-database.sh scripts/prod/start.sh scripts/prod/prepare-module-databases.sh scripts/prod/system-meta-gateway.yml scripts/prod/release-images.py scripts/test/common-mysql-data-protection-gate.sh
# ADDP_T2_REQUIRED_ENV=ADDP_TEST_POSTGRES_PORT,ADDP_TEST_POSTGRES_PASSWORD
# Orchestrator execution ownership, scheduling transactions and recovery.
set -euo pipefail
: "${ADDP_TEST_POSTGRES_PORT:?Set the verified PostgreSQL test service mapping}"
: "${ADDP_TEST_POSTGRES_PASSWORD:?Set the PostgreSQL test service password}"
ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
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
database=${ADDP_TEST_POSTGRES_DATABASE:-addp_test}
addp_infra_verify_test_postgres_target "${ADDP_TEST_POSTGRES_HOST:-localhost}" "$ADDP_TEST_POSTGRES_PORT" "$database"
WORK_DIR=$(mktemp -d "${TMPDIR:-/tmp}/addp-orchestrator-postgres.XXXXXX")
trap 'rm -rf "$WORK_DIR"' EXIT
cd "$ROOT_DIR/orchestrator/backend"
GOWORK=off ADDP_POSTGRES_INTEGRATION=1 ADDP_TEST_POSTGRES_DATABASE="$database" \
  go test -p 1 ./internal/repository ./internal/service -run '^TestIntegration' \
  -count=1 -v 2>&1 | tee "$WORK_DIR/orchestrator-postgres.log"
if grep -Eq -- '--- SKIP:|\[no tests to run\]' "$WORK_DIR/orchestrator-postgres.log"; then
  echo 'Orchestrator PostgreSQL gate refuses missing or skipped integration tests' >&2
  exit 1
fi
