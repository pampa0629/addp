#!/usr/bin/env bash
# ADDP_T2_OWNED_SERVICES=redis-cutover,redis-infra,redis-core-source,valkey
# ADDP_T2_LIFECYCLE_SCRIPT=scripts/test/redis-owned-fixture.sh
# ADDP_T2_COMPOSE_FILE=scripts/test/docker-compose.redis-t2.yml
# ADDP_T2_INPUT_FILES=scripts/test/t2-pull-image.sh scripts/test/redis-core-http-contract.json scripts/test/redis-core-http-online.py scripts/test/redis-core-http-online_test.py scripts/test/redis-core-transport.py scripts/test/redis-core-identity.patch scripts/test/redis-core-identity.go scripts/test/redis-core-identity-test.go scripts/test/redis-core-system-wiring.go scripts/test/redis-core-gateway-wiring.go scripts/test/redis-core-http-preparation.py scripts/test/online-hosted-redis-core-gate.sh scripts/test/redis-core-gate_test.py scripts/test/system-iam-postgres-gate.sh scripts/utils/online-api.py scripts/test/online-engine-registration.py scripts/test/pg-source-authorization-online.py common/ develop/backend/cmd/server/main.go develop/backend/internal/config/ system/backend/internal/ system/backend/docs/ system/backend/i18n/ system/backend/pkg/ system/backend/go.mod system/backend/go.sum gateway/ meta/backend/internal/ meta/backend/docs/ meta/backend/i18n/ meta/backend/go.mod meta/backend/go.sum meta/backend/migrations/ scripts/test/redis-owned-fixture.sh scripts/test/common-redis-core-contract.sh scripts/test/docker-compose.redis-t2.yml scripts/infra/redis-authentication.sh
set -euo pipefail
case "${1:-}" in
  "") : "${ADDP_SYSTEM_POSTGRES_TEST_DSN:?disposable System IAM PostgreSQL gate DSN required}" ;;
  --cutover-only) ;;
  *) echo 'Expected --cutover-only or no arguments' >&2; exit 2 ;;
esac
ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
export ADDP_REDIS_CORE_T2=1
redis_source=$(bash "$ROOT_DIR/scripts/test/redis-owned-fixture.sh" --prepare-core-images "$@")
[[ "$redis_source" == ecr || "$redis_source" == hub ]] || { echo "Invalid Redis preparation result" >&2; exit 1; }
export ADDP_REDIS_CORE_IMAGES_READY=1
bash "$ROOT_DIR/scripts/test/redis-owned-fixture.sh" --cutover bash "$ROOT_DIR/scripts/test/common-redis-core-contract.sh" --cutover
if [[ "${1:-}" == --cutover-only ]]; then exit 0; fi
bash "$ROOT_DIR/scripts/test/redis-owned-fixture.sh" --valkey bash "$ROOT_DIR/scripts/test/common-redis-core-contract.sh" --client-only
export ADDP_REDIS_CORE_SOURCE_T2=1
export ADDP_REDIS_INFRA_PREPARED_SOURCE="$redis_source"
bash "$ROOT_DIR/scripts/test/redis-owned-fixture.sh" bash "$ROOT_DIR/scripts/test/common-redis-core-contract.sh"
