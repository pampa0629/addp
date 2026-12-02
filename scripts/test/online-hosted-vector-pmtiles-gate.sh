#!/usr/bin/env bash
# Disposable pmtiles workflow, automatic metadata/lineage and Console acceptance.
# ADDP_ONLINE_SUITES=vector-pmtiles-workflow
# ADDP_ONLINE_SUITES=vector-pmtiles-service-lifecycle
# ADDP_ONLINE_RUNNER=github-hosted-linux-x86_64
set -euo pipefail
SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)
ROOT_DIR=$(cd "$SCRIPT_DIR/../.." && pwd -P)
ONLINE_SUITE=${ONLINE_SUITE_INPUT:-vector-pmtiles-workflow}
case "$ONLINE_SUITE" in
  vector-pmtiles-workflow) export ADDP_ONLINE_PMTILES_CASE=workflow ;;
  vector-pmtiles-service-lifecycle) export ADDP_ONLINE_PMTILES_CASE=service-lifecycle ;;
  *) echo "Unknown PMTiles suite" >&2; exit 1 ;;
esac
HOSTED_FIXTURE_CONTAINERS=(addp-pmtiles-source addp-pmtiles-target addp-pmtiles-fixture-worker addp-pmtiles-registry addp-pmtiles-online-runtime addp-pmtiles-nginx)
RUNTIME_CONTAINER=addp-pmtiles-online-runtime
RUNTIME_TAG=pmtiles-online
RUNTIME_IMAGE=localhost:5001/addp-geopython-workflow-engine:$RUNTIME_TAG
export ADDP_ONLINE_PMTILES_RUNTIME_IMAGE="$RUNTIME_IMAGE"
HOSTED_FIXTURE_IMAGES=("$RUNTIME_IMAGE" localhost:5001/python:3.11-slim)
registry_owned=0
nginx_owned=0
stop_online_fixture() {
  local status=0 image
  if [ "$nginx_owned" -eq 1 ] && docker container inspect addp-pmtiles-nginx >/dev/null 2>&1; then
    run_logged docker rm -fv addp-pmtiles-nginx || status=1
    if docker container inspect addp-pmtiles-nginx >/dev/null 2>&1; then status=1; fi
  fi
  run_logged python3 -m business.scripts.online-vector-pmtiles-fixture stop || status=1
  if [ "$registry_owned" -eq 1 ]; then
    run_logged docker rm -fv addp-pmtiles-registry || status=1
    if docker container inspect addp-pmtiles-registry >/dev/null 2>&1; then status=1; fi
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
# This manual scene verifies each accepted output in a browser plus byte/lineage checks.
export ADDP_ONLINE_TEST_TIMEOUT_SECONDS=1740
export MONITOR_URL=http://127.0.0.1:8100 CONSOLE_URL=http://127.0.0.1:5170
export SECURITY_URL=http://127.0.0.1:8194
export ADDP_PUBLISHED_SERVICE_ORIGIN=https://127.0.0.1:18446
export ADDP_ONLINE_PMTILES_PLATFORM_ORIGIN=http://127.0.0.1:18046
export NODE_EXTRA_CA_CERTS="$ADDP_ONLINE_SECRET_DIR/tiles.crt"
for port in 8046 18046 18446; do
  if lsof -nP -iTCP:"$port" -sTCP:LISTEN >/dev/null; then
    fail "PMTiles gateway port $port is already in use"
  fi
done
export ADDP_ONLINE_TEST_RUN_ID="pmtiles-${GITHUB_RUN_ID:?}-${GITHUB_RUN_ATTEMPT:?}"
# Mirror for the independently built product Runtime.
fixture_owned=1
registry_owned=1
run_logged docker run -d --name addp-pmtiles-registry -p 127.0.0.1:5001:5000 registry:2
for attempt in $(seq 1 30); do
  if curl -fsS http://127.0.0.1:5001/v2/ >/dev/null; then break; fi
  [ "$attempt" -lt 30 ] || fail "pmtiles image registry readiness timed out"
  sleep 1
done
run_logged docker pull python:3.11-slim
run_logged docker tag python:3.11-slim localhost:5001/python:3.11-slim
run_logged docker push localhost:5001/python:3.11-slim
infra_owned=1
hosted_start_platform_infra
run_logged python3 -m business.scripts.online-vector-pmtiles-fixture start
application_owned=1
# Owners install their first protection projection from Security before data reads.
hosted_start_native_modules -security -develop -manager -monitor -service
# Keep product route directives intact. Bind the product Nginx to the disposable
# host ports and terminate TLS at the tile listener using the run's certificate.
run_logged openssl req -config /dev/null -x509 -newkey rsa:2048 -sha256 -nodes -days 1 \
  -subj /CN=127.0.0.1 -addext subjectAltName=IP:127.0.0.1 \
  -keyout "$ADDP_ONLINE_SECRET_DIR/tiles.key" -out "$NODE_EXTRA_CA_CERTS"
sed -e 's/server console:80;/server 127.0.0.1:5170;/' \
    -e 's/server gateway:8000;/server 127.0.0.1:8000;/' \
    -e 's/server gateway:8046;/server 127.0.0.1:8046;/' \
    -e 's/listen 80;/listen 127.0.0.1:18046;/' \
    -e 's/listen 8046;/listen 127.0.0.1:18446 ssl; ssl_certificate \/fixture\/tiles.crt; ssl_certificate_key \/fixture\/tiles.key;/' \
  nginx/nginx.conf > "$ADDP_ONLINE_SECRET_DIR/tiles-nginx.conf"
nginx_image=$(awk '$1 == "image:" && $2 ~ /^nginx:/ { print $2; exit }' scripts/infra/traces.yml)
nginx_owned=1
run_logged docker run -d --name addp-pmtiles-nginx --network host \
  --mount "type=bind,source=$ADDP_ONLINE_SECRET_DIR/tiles-nginx.conf,target=/etc/nginx/nginx.conf,readonly" \
  --mount "type=bind,source=$NODE_EXTRA_CA_CERTS,target=/fixture/tiles.crt,readonly" \
  --mount "type=bind,source=$ADDP_ONLINE_SECRET_DIR/tiles.key,target=/fixture/tiles.key,readonly" \
  "$nginx_image"
run_logged curl -sS --retry 5 --retry-connrefused --max-time 5 --cacert "$NODE_EXTRA_CA_CERTS" \
  --output /dev/null "$ADDP_PUBLISHED_SERVICE_ORIGIN/"
start_online_geopython_runtime "$RUNTIME_TAG"
seed=seed
roles=(source target)
if [[ "$ADDP_ONLINE_PMTILES_CASE" == service-lifecycle ]]; then
  seed=seed-service
  roles=(target)
fi
run_logged python3 -m business.scripts.online-vector-pmtiles-fixture "$seed"
run_logged npm --prefix console/frontend exec -- playwright install --with-deps chromium
run_logged bash -c 'cd system/backend && go run ./cmd/online-test-fixture --suite vector-pmtiles-workflow --wait-protection-owners develop,manager,service --output "$1"' _ "$IDENTITY_ENV"
source "$IDENTITY_ENV"
for role in "${roles[@]}"; do
  run_logged python3 scripts/test/online-engine-registration.py \
    --descriptor "$ADDP_ONLINE_SECRET_DIR/pmtiles-$role-engine.json" --output "$ENGINE_RESULT_ENV"
  source "$ENGINE_RESULT_ENV"
  case "$role" in
    source) export ADDP_ONLINE_PMTILES_SOURCE_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID" ;;
    target) export ADDP_ONLINE_PMTILES_TARGET_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID" ;;
  esac
done
unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN
run_logged env -u POSTGRES_PASSWORD make test-online "ONLINE_SUITE=$ONLINE_SUITE"
