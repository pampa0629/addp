#!/usr/bin/env bash
# Elasticsearch catalog, scan, document preview and DSL Console acceptance on GitHub Hosted.
# ADDP_ONLINE_SUITES=elasticsearch-consumer-flow
# ADDP_ONLINE_RUNNER=github-hosted-linux-x86_64
set -euo pipefail
SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)
ROOT_DIR=$(cd "$SCRIPT_DIR/../.." && pwd -P)
ONLINE_SUITE=elasticsearch-consumer-flow
HOSTED_FIXTURE_CONTAINERS=(addp-elasticsearch-online-disposable addp-elasticsearch-online-master addp-elasticsearch-online-worker addp-elasticsearch-online-registry addp-elasticsearch-online-runtime)
HOSTED_SPARK_REGISTRY=addp-elasticsearch-online-registry
RUNTIME_CONTAINER=addp-elasticsearch-online-runtime
RUNTIME_IMAGE=localhost:5001/addp-spark-workflow-engine:online-elasticsearch
HOSTED_FIXTURE_IMAGES=("$RUNTIME_IMAGE" localhost:5001/python:3.11-slim-bookworm localhost:5001/eclipse-temurin:11-jre-jammy)
data_access_preparation_started=0
before_online_application_stop() {
  [ "$data_access_preparation_started" -eq 1 ] || return 0
  run_logged bash -c 'source "$1"; python3 scripts/test/elasticsearch-consumer-flow-online.py --cleanup-data-access' _ "$IDENTITY_ENV"
}
stop_online_fixture() {
  local status=0
  run_logged bash business/scripts/online-elasticsearch-consumer-fixture.sh stop || status=1
  stop_online_spark_image_registry || status=1
  return "$status"
}
source "$ROOT_DIR/scripts/utils/hosted-online.sh"
export CONSOLE_URL=http://127.0.0.1:5170
export SPARK_WORKFLOW_SHARED_HOST=127.0.0.1 REGISTRY=localhost:5001 IMAGE_TAG=online-elasticsearch
[ -z "${SPARK_MODE:-}" ] || fail 'SPARK_MODE override is forbidden'
export ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE="$ADDP_ONLINE_SECRET_DIR/elasticsearch-engine.json"
infra_owned=1
hosted_start_platform_infra
fixture_owned=1
run_logged bash business/scripts/online-elasticsearch-consumer-fixture.sh start
start_online_spark_image_registry
application_owned=1
hosted_start_native_modules -security -meta -manager -develop
start_online_spark_runtime online-elasticsearch elasticsearch
run_logged npm --prefix console/frontend exec -- playwright install --with-deps chromium
run_logged bash -c 'cd system/backend && go run ./cmd/online-test-fixture --suite elasticsearch-consumer-flow --wait-protection-owners develop,manager --output "$1"' _ "$IDENTITY_ENV"
source "$IDENTITY_ENV"
run_logged python3 scripts/test/online-engine-registration.py \
  --descriptor "$ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE" --output "$ENGINE_RESULT_ENV"
source "$ENGINE_RESULT_ENV"
export ADDP_ONLINE_ELASTICSEARCH_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID"
run_logged python3 scripts/test/online-engine-registration.py \
  --descriptor "$ADDP_ONLINE_SECRET_DIR/spark-engine.json" --output "$ENGINE_RESULT_ENV"
source "$ENGINE_RESULT_ENV"
export ADDP_ONLINE_SPARK_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID"
export ADDP_ONLINE_SPARK_RUNTIME_URL="http://127.0.0.1:$SPARK_WORKFLOW_PORT"
export ADDP_ONLINE_TEST_RUN_ID="run-$(python3 -c 'import uuid; print(uuid.uuid4().hex)')"
data_access_preparation_started=1
run_logged python3 scripts/test/elasticsearch-consumer-flow-online.py --prepare-data-access
unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN
run_logged make test-online "ONLINE_SUITE=$ONLINE_SUITE"
# The initial Grant and the two-index Console baseline precede all new fixtures.
bash business/scripts/online-elasticsearch-consumer-fixture.sh seed-future > "$ADDP_ONLINE_SECRET_DIR/es-resolved.json"
run_logged bash -c 'source "$1"; python3 scripts/test/elasticsearch-consumer-flow-online.py --verify-node-access' _ "$IDENTITY_ENV"
