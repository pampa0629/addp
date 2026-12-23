#!/usr/bin/env bash
# ADDP_T2_OWNED_SERVICES=redis,redis-infra,valkey,promtool
# ADDP_T2_LIFECYCLE_SCRIPT=scripts/test/redis-owned-fixture.sh
# ADDP_T2_COMPOSE_FILE=scripts/test/docker-compose.redis-t2.yml
# ADDP_T2_INPUT_FILES=scripts/test/t2-pull-image.sh scripts/utils/metrics-project.py scripts/test/metrics-project_test.py scripts/test/metrics-source-recovery_test.py scripts/infra/metrics-sources.py scripts/test/metrics-sources_test.py monitor/backend/internal/sourceserver/ scripts/utils/metrics-source.py scripts/test/metrics-source-fixture.py monitor/backend/internal/resourcequery/ monitor/backend/internal/redissource/ monitor/backend/internal/frontendprobe/ monitor/backend/internal/metricsdiscovery/ monitor/backend/cmd/redis-metrics-source/ monitor/backend/go.mod monitor/backend/go.sum common/datatype/ common/engine/plugin/ common/inference/ common/jsonmap/ common/logger/ common/middleware/i18n/ common/models/ common/query/ common/resume/ common/go.mod common/go.sum business/redis/ business/docker-compose.yml business/scripts/start.sh business/scripts/stop.sh business/scripts/ports.sh business/scripts/restart.sh business/.env.example scripts/infra/redis-metrics.py scripts/infra/redis-authentication.sh scripts/infra/Dockerfile.redis-metrics scripts/utils/private-state.py scripts/utils/deployment-docker.py scripts/utils/deployment-inventory.py scripts/test/redis-owned-fixture.sh scripts/test/common-redis-contract.sh scripts/test/docker-compose.redis-t2.yml scripts/test/docker-compose.system-infra-configuration-t2.yml scripts/infra/valkey-platform.yml scripts/test/redis-metrics-lifecycle-probe.py scripts/test/redis-metrics-lifecycle_test.py docker-compose.infra.yml scripts/infra/up.sh scripts/infra/down.sh .env.example
# Deployment-side fixed INFO/ACL proof; no personal instance or platform identity.
set -euo pipefail
[[ $# == 0 ]] || { echo 'Redis observation T2: unexpected arguments' >&2; exit 2; }
ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
make -C "$ROOT_DIR" test-monitor-redis-source-unit
export ADDP_REDIS_OBSERVATION_T2=1
bash "$ROOT_DIR/scripts/test/redis-owned-fixture.sh" bash "$ROOT_DIR/scripts/test/common-redis-contract.sh" --monitor-only
