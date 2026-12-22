#!/usr/bin/env bash
# HDFS catalog, scan, preview and formal distributed Spark Console acceptance.
# ADDP_ONLINE_SUITES=hdfs-spark-consumer-flow
# ADDP_ONLINE_RUNNER=github-hosted-linux-x86_64
set -euo pipefail
SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)
ROOT_DIR=$(cd "$SCRIPT_DIR/../.." && pwd -P)
ONLINE_SUITE=hdfs-spark-consumer-flow
HOSTED_FIXTURE_CONTAINERS=(addp-hdfs-online-namenode addp-hdfs-online-datanode addp-hdfs-online-master addp-hdfs-online-worker addp-hdfs-online-master-b addp-hdfs-online-worker-b addp-hdfs-online-postgres addp-hdfs-online-minio addp-hdfs-online-mysql addp-hdfs-online-doris addp-hdfs-online-runtime addp-hdfs-online-registry)
RUNTIME_CONTAINER=addp-hdfs-online-runtime
RUNTIME_IMAGE=localhost:5001/addp-spark-workflow-engine:online-hdfs
HOSTED_FIXTURE_IMAGES=("$RUNTIME_IMAGE" localhost:5001/python:3.11-slim-bookworm localhost:5001/eclipse-temurin:11-jre-jammy)
HOSTED_SPARK_REGISTRY=addp-hdfs-online-registry
export ADDP_ONLINE_HDFS_CASE="${ADDP_ONLINE_HDFS_CASE:-full}"
case "$ADDP_ONLINE_HDFS_CASE" in
  full) engines=(hdfs spark spark-b postgres minio mysql doris); cleanup_action=--cleanup-data-access ;;
  hdfs-node-grants) engines=(hdfs spark); cleanup_action=--cleanup-node-access ;;
  *) echo 'Unknown Hosted HDFS case' >&2; exit 2 ;;
esac
data_access_preparation_started=0
before_online_application_stop() {
  # Close owned Grants while System/Meta and the domain stores still run.
  [ "$data_access_preparation_started" -eq 1 ] || return 0
  run_logged bash -c 'source "$1"; python3 scripts/test/hdfs-spark-consumer-flow-online.py "$2"' _ "$IDENTITY_ENV" "$cleanup_action"
}
stop_online_fixture() {
  local status=0 image
  run_logged bash business/scripts/online-hdfs-spark-fixture.sh stop || status=1
  stop_online_spark_image_registry || status=1
  return "$status"
}
source "$ROOT_DIR/scripts/utils/hosted-online.sh"
export CONSOLE_URL=http://127.0.0.1:5170
export SECURITY_URL=http://127.0.0.1:8194
export HADOOP_USER_NAME=addp_business_reader SPARK_WORKFLOW_SHARED_HOST=127.0.0.1
export ADDP_ONLINE_TEST_RUN_ID="run-$(python3 -c 'import uuid; print(uuid.uuid4().hex)')"
# Explicitly refuse inherited local-mode settings; real Worker evidence is mandatory.
[ -z "${SPARK_MODE:-}" ] || fail 'SPARK_MODE override is forbidden'
infra_owned=1
hosted_start_platform_infra
fixture_owned=1
run_logged bash business/scripts/online-hdfs-spark-fixture.sh start
application_owned=1
hosted_start_native_modules -security -meta -manager -develop
start_online_spark_image_registry
start_online_spark_runtime online-hdfs hdfs
if [ "$ADDP_ONLINE_HDFS_CASE" = full ]; then
  run_logged npm --prefix console/frontend exec -- playwright install --with-deps chromium
fi
run_logged bash -c 'cd system/backend && go run ./cmd/online-test-fixture --suite hdfs-spark-consumer-flow --wait-protection-owners develop,manager --output "$1"' _ "$IDENTITY_ENV"
source "$IDENTITY_ENV"
for engine in "${engines[@]}"; do
  run_logged python3 scripts/test/online-engine-registration.py \
    --descriptor "$ADDP_ONLINE_SECRET_DIR/$engine-engine.json" --output "$ENGINE_RESULT_ENV"
  source "$ENGINE_RESULT_ENV"
  if [ "$engine" = hdfs ]; then
    export ADDP_ONLINE_HDFS_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID"
  elif [ "$engine" = spark-b ]; then
    export ADDP_ONLINE_SPARK_B_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID"
  elif [ "$engine" = postgres ]; then
    export ADDP_ONLINE_POSTGRES_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID"
  elif [ "$engine" = minio ]; then
    export ADDP_ONLINE_MINIO_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID"
  elif [ "$engine" = mysql ]; then
    export ADDP_ONLINE_MYSQL_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID"
  elif [ "$engine" = doris ]; then
    export ADDP_ONLINE_DORIS_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID"
  else
    export ADDP_ONLINE_SPARK_ENGINE_ID="$ADDP_ONLINE_CONSUMER_ENGINE_ID"
  fi
done
data_access_preparation_started=1
if [ "$ADDP_ONLINE_HDFS_CASE" = full ]; then
  run_logged python3 scripts/test/hdfs-spark-consumer-flow-online.py --prepare-data-access
  unset ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN
fi
run_logged make test-online "ONLINE_SUITE=$ONLINE_SUITE"
