#!/usr/bin/env bash
# ADDP_T2_OWNED_SERVICES=redis
# ADDP_T2_LIFECYCLE_SCRIPT=scripts/test/redis-owned-fixture.sh
# ADDP_T2_COMPOSE_FILE=scripts/test/docker-compose.redis-t2.yml
# ADDP_T2_INPUT_FILES=business/redis/ business/docker-compose.yml scripts/test/redis-owned-fixture.sh scripts/test/common-redis-contract.sh common/ system/backend/internal/ system/backend/docs/ system/backend/i18n/ system/backend/pkg/ system/backend/go.mod system/backend/go.sum meta/backend/internal/ meta/backend/docs/ meta/backend/i18n/ meta/backend/go.mod meta/backend/go.sum meta/backend/migrations/ manager/backend/internal/ manager/backend/docs/ manager/backend/i18n/ manager/backend/go.mod manager/backend/go.sum manager/backend/migrations/ manager/backend/plugins/ scripts/utils/register-business.sh scripts/infra/redis-authentication.sh scripts/test/docker-compose.redis-t2.yml
set -euo pipefail
ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
bash "$ROOT_DIR/scripts/test/redis-owned-fixture.sh" bash "$ROOT_DIR/scripts/test/common-redis-contract.sh"
