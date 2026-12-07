#!/usr/bin/env bash
# ADDP_ONLINE_SUITES=raster-sample-lines-persistence
# ADDP_ONLINE_RUNNER=github-hosted-linux-x86_64
# Independent hosted line sampling GeoPackage persistence.
set -euo pipefail
SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)
ROOT_DIR=$(cd "$SCRIPT_DIR/../.." && pwd -P)
case "${1:-}" in
  --elevation-profile)
    ONLINE_SUITE=raster-elevation-profile-persistence
    RUNTIME_TAG=raster-elevation-profile
    shift
    ;;
  *)
    ONLINE_SUITE=raster-sample-lines-persistence
    RUNTIME_TAG=raster-sample-lines
    ;;
esac
RUNTIME_CONTAINER="addp-$RUNTIME_TAG-runtime"
registry="addp-$RUNTIME_TAG-registry"
RUNTIME_IMAGE=localhost:5001/addp-geopython-workflow-engine:$RUNTIME_TAG
HOSTED_FIXTURE_CONTAINERS=("$registry" "$RUNTIME_CONTAINER" "$RUNTIME_CONTAINER-oracle")
HOSTED_FIXTURE_IMAGES=("$RUNTIME_IMAGE" localhost:5001/python:3.11-slim)
registry_owned=0
stop_online_fixture() {
  local status=0 image
  if docker container inspect "$RUNTIME_CONTAINER-oracle" >/dev/null 2>&1; then
    run_logged docker rm -fv "$RUNTIME_CONTAINER-oracle" || status=1
  fi
  run_logged python3 business/scripts/online-raster-sample-lines-fixture.py stop || status=1
  if [ "$registry_owned" -eq 1 ]; then
    run_logged docker rm -fv "$registry" || status=1
    if docker container inspect "$registry" >/dev/null 2>&1; then status=1; fi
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
export MANAGER_SERVICE_CLIENT_SECRET="$(openssl rand -hex 32)"
export ADDP_ONLINE_TEST_TIMEOUT_SECONDS=600
export ADDP_ONLINE_TEST_RUN_ID="${RUNTIME_TAG}-${GITHUB_RUN_ID:?}-${GITHUB_RUN_ATTEMPT:?}"
export MONITOR_URL=http://127.0.0.1:8100 SECURITY_URL=http://127.0.0.1:8194
fixture_owned=1
registry_owned=1
run_logged docker run -d --name "$registry" --label "com.addp.online-runtime=$ONLINE_SUITE" -p 127.0.0.1:5001:5000 registry:2
for attempt in $(seq 1 30); do
  if curl -fsS http://127.0.0.1:5001/v2/ >/dev/null; then break; fi
  [ "$attempt" -lt 30 ] || fail 'line-sampling registry readiness timed out'
  sleep 1
done
run_logged docker pull python:3.11-slim
run_logged docker tag python:3.11-slim localhost:5001/python:3.11-slim
run_logged docker push localhost:5001/python:3.11-slim
infra_owned=1
hosted_start_platform_infra
run_logged python3 business/scripts/online-raster-sample-lines-fixture.py start
application_owned=1
hosted_start_native_modules -security -develop -manager -monitor
start_online_geopython_runtime "$RUNTIME_TAG"
run_logged python3 business/scripts/online-raster-sample-lines-fixture.py seed
# Reuse the existing ordinary raster identity and its exact twelve permissions.
run_logged bash -c 'cd system/backend && go run ./cmd/online-test-fixture --suite raster-sample-points-persistence --wait-protection-owners develop,manager --output "$1"' _ "$IDENTITY_ENV"
source "$IDENTITY_ENV"
run_logged python3 scripts/test/online-engine-registration.py --descriptor "$ADDP_ONLINE_SECRET_DIR/$RUNTIME_TAG-nfs-engine.json" --output "$ENGINE_RESULT_ENV"
source "$ENGINE_RESULT_ENV"
if [ "$ONLINE_SUITE" = raster-elevation-profile-persistence ]; then
  export ADDP_ONLINE_RASTER_ELEVATION_PROFILE_NFS_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID"
else
  export ADDP_ONLINE_RASTER_SAMPLE_LINES_NFS_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID"
fi
run_logged python3 scripts/utils/online_raster_lineage.py prepare
unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN
run_logged env -u POSTGRES_PASSWORD make test-online "ONLINE_SUITE=$ONLINE_SUITE"
