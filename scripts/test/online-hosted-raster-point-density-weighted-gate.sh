#!/usr/bin/env bash
# ADDP_ONLINE_SUITES=raster-point-density-weighted-persistence
# ADDP_ONLINE_RUNNER=github-hosted-linux-x86_64
# Independent point or line density COG persistence.
set -euo pipefail
SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)
ROOT_DIR=$(cd "$SCRIPT_DIR/../.." && pwd -P)
ONLINE_SUITE=raster-point-density-weighted-persistence
RUNTIME_CONTAINER=addp-raster-point-density-weighted-runtime
RUNTIME_TAG=raster-point-density-weighted
RUNTIME_IMAGE=localhost:5001/addp-geopython-workflow-engine:$RUNTIME_TAG
HOSTED_FIXTURE_CONTAINERS=(addp-raster-point-density-weighted-registry "$RUNTIME_CONTAINER" "$RUNTIME_CONTAINER-oracle")
HOSTED_FIXTURE_IMAGES=("$RUNTIME_IMAGE" localhost:5001/python:3.11-slim)
registry_owned=0
stop_online_fixture() {
  local status=0 image
  if docker container inspect "$RUNTIME_CONTAINER-oracle" >/dev/null 2>&1; then
    run_logged docker rm -fv "$RUNTIME_CONTAINER-oracle" || status=1
  fi
  run_logged python3 business/scripts/online-raster-point-density-weighted-fixture.py stop || status=1
  if [ "$registry_owned" -eq 1 ]; then
    run_logged docker rm -fv addp-raster-point-density-weighted-registry || status=1
    if docker container inspect addp-raster-point-density-weighted-registry >/dev/null 2>&1; then status=1; fi
  fi
  for image in "${HOSTED_FIXTURE_IMAGES[@]}"; do
    if docker image inspect "$image" >/dev/null 2>&1; then
      run_logged docker image rm "$image" || status=1
      if docker image inspect "$image" >/dev/null 2>&1; then status=1; fi
    fi
  done
  return "$status"
}
source "$ROOT_DIR/scripts/utils/hosted-online.sh"
export ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600
export ADDP_ONLINE_TEST_RUN_ID="raster-point-density-weighted-${GITHUB_RUN_ID:?}-${GITHUB_RUN_ATTEMPT:?}"
export MONITOR_URL=http://127.0.0.1:8100 SECURITY_URL=http://127.0.0.1:8194
export MANAGER_SERVICE_CLIENT_SECRET="$(openssl rand -hex 32)"
fixture_owned=1
registry_owned=1
run_logged docker run -d --name addp-raster-point-density-weighted-registry --label "com.addp.online-runtime=$ONLINE_SUITE" -p 127.0.0.1:5001:5000 registry:2
for attempt in $(seq 1 30); do
  if curl -fsS http://127.0.0.1:5001/v2/ >/dev/null; then break; fi
  [ "$attempt" -lt 30 ] || fail 'density registry readiness timed out'
  sleep 1
done
run_logged docker pull python:3.11-slim
run_logged docker tag python:3.11-slim localhost:5001/python:3.11-slim
run_logged docker push localhost:5001/python:3.11-slim
infra_owned=1
hosted_start_platform_infra
run_logged python3 business/scripts/online-raster-point-density-weighted-fixture.py start
application_owned=1
hosted_start_native_modules -security -develop -manager -monitor
start_online_geopython_runtime_bounded "$RUNTIME_TAG"
run_logged python3 business/scripts/online-raster-point-density-weighted-fixture.py seed
# Reuse the existing ordinary raster identity and its exact twelve permissions.
run_logged bash -c 'cd system/backend && go run ./cmd/online-test-fixture --suite raster-sample-points-persistence --wait-protection-owners develop,manager --output "$1"' _ "$IDENTITY_ENV"
source "$IDENTITY_ENV"
run_logged python3 scripts/test/online-engine-registration.py --descriptor "$ADDP_ONLINE_SECRET_DIR/raster-point-density-weighted-nfs-engine.json" --output "$ENGINE_RESULT_ENV"
source "$ENGINE_RESULT_ENV"
export ADDP_ONLINE_RASTER_POINT_DENSITY_WEIGHTED_NFS_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID"
run_logged python3 scripts/utils/online_raster_lineage.py prepare
unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN
run_logged env -u POSTGRES_PASSWORD make test-online "ONLINE_SUITE=$ONLINE_SUITE"
