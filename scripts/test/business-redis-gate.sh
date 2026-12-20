#!/usr/bin/env bash
# ADDP_T2_OWNED_SERVICES=redis
# ADDP_T2_LIFECYCLE_SCRIPT=scripts/test/redis-owned-fixture.sh
# ADDP_T2_COMPOSE_FILE=scripts/test/docker-compose.redis-t2.yml
# ADDP_T2_INPUT_FILES=scripts/test/t2-pull-image.sh business/redis/ business/docker-compose.yml business/scripts/start.sh business/scripts/stop.sh business/scripts/ports.sh business/scripts/restart.sh business/.env.example scripts/test/business-redis-contract.py scripts/test/redis-owned-fixture.sh scripts/infra/redis-authentication.sh scripts/test/docker-compose.redis-t2.yml
set -euo pipefail
ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
bash "$ROOT_DIR/scripts/test/redis-owned-fixture.sh" python3 "$ROOT_DIR/scripts/test/business-redis-contract.py"
