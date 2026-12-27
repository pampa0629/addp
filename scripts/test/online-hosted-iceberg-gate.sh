#!/usr/bin/env bash
# ADDP_ONLINE_SUITES=iceberg-table-read
# ADDP_ONLINE_SUITES=iceberg-rustfs-table-read
# ADDP_ONLINE_RUNNER=github-hosted-linux-x86_64
set -euo pipefail
ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd -P)
ONLINE_SUITE=${ONLINE_SUITE_INPUT:-iceberg-table-read}
case "$ONLINE_SUITE" in
  iceberg-table-read) storage=minio; seed_args=() ;;
  iceberg-rustfs-table-read) storage=rustfs; seed_args=(warehouse-conflict) ;;
  *) echo "Unsupported Iceberg Hosted suite: $ONLINE_SUITE" >&2; exit 2 ;;
esac
export ADDP_ONLINE_ICEBERG_STORAGE="$storage"
project=addp-iceberg-online
RUNTIME_CONTAINER=addp-iceberg-online-runtime
HOSTED_SPARK_REGISTRY=addp-iceberg-online-registry
RUNTIME_IMAGE=localhost:5001/addp-spark-workflow-engine:online-iceberg
HOSTED_FIXTURE_IMAGES=("$RUNTIME_IMAGE" localhost:5001/python:3.11-slim-bookworm localhost:5001/eclipse-temurin:11-jre-jammy)
HOSTED_FIXTURE_CONTAINERS=("$RUNTIME_CONTAINER" "$HOSTED_SPARK_REGISTRY")
HOSTED_FIXTURE_COMPOSE_PROJECTS=("$project")
catalog_proxy_pid=
compose() { docker compose -p "$project" -f "$ADDP_ONLINE_SECRET_DIR/compose.json" "$@"; }
stop_online_fixture() {
  local status=0 kind remaining
  if [[ -n "$catalog_proxy_pid" ]]; then
    if kill -0 "$catalog_proxy_pid" 2>/dev/null; then
      kill "$catalog_proxy_pid" || status=1
    fi
    wait "$catalog_proxy_pid" || [[ $? == 143 ]] || status=1
  fi
  if [[ -f "$ADDP_ONLINE_SECRET_DIR/compose.json" ]]; then
    compose down --volumes --remove-orphans || status=1
    for kind in container network volume; do
      remaining=$(docker "$kind" ls -q --filter "label=com.docker.compose.project=$project" $([[ $kind != container ]] || echo -a)) || status=1
      [[ -z "$remaining" ]] || status=1
    done
  fi
  stop_online_spark_image_registry || status=1
  return "$status"
}
before_online_application_stop() {
  [[ ! -f "$IDENTITY_ENV" ]] ||
    (source "$IDENTITY_ENV"; python3 -m scripts.test.iceberg-table-read-online cleanup)
}
source "$ROOT_DIR/scripts/utils/hosted-online.sh"
# MinIO runs the Security lifecycle after the browser suite. Leave the
# browser's 900 s cap intact and budget another 600 s for that second phase.
if [[ "$storage" == minio ]]; then
  export ADDP_ONLINE_TEST_TIMEOUT_SECONDS=1500
fi
export ADDP_OBSERVABILITY_LOGS_ENABLED=false
export CONSOLE_URL=http://127.0.0.1:5170 SECURITY_URL=http://127.0.0.1:8194
export SPARK_WORKFLOW_SHARED_HOST=127.0.0.1
export ADDP_ONLINE_ICEBERG_COMPOSE_PROJECT="$project"
export ADDP_ONLINE_TEST_RUN_ID="iceberg-$GITHUB_RUN_ID-$GITHUB_RUN_ATTEMPT"
infra_owned=1
hosted_start_platform_infra
fixture_owned=1
(
umask 077
export POLARIS_BOOTSTRAP_SECRET=$(openssl rand -hex 24)
export POLARIS_DB_PASSWORD=$(openssl rand -hex 24)
export MINIO_ROOT_USER=iceberg_fixture MINIO_ROOT_PASSWORD=$(openssl rand -hex 24)
export POLARIS_STORAGE_ACCESS_KEY=$MINIO_ROOT_USER POLARIS_STORAGE_SECRET_KEY=$MINIO_ROOT_PASSWORD
export RUSTFS_ACCESS_KEY=$POLARIS_STORAGE_ACCESS_KEY RUSTFS_SECRET_KEY=$POLARIS_STORAGE_SECRET_KEY
docker compose --env-file /dev/null -f business/docker-compose.yml --profile polaris --profile "$storage" config --format json |
  python3 -m scripts.test.iceberg-table-read-online compose
compose up -d --wait --wait-timeout 240 "$storage" polaris spark-master spark-worker
export POLARIS_TEST_URI="http://$(compose port polaris 8181)"
storage_ip=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$(compose ps -q "$storage")")
export POLARIS_TEST_STORAGE_ENDPOINT="http://$storage_ip:9000"
if [[ "$storage" == minio ]]; then
  compose exec -T minio sh -ec 'mc alias set fixture http://localhost:9000 "$MINIO_ROOT_USER" "$MINIO_ROOT_PASSWORD" >/dev/null; mc mb fixture/lake-fixture'
else
  curl --fail --silent --show-error --max-time 15 --aws-sigv4 'aws:amz:us-east-1:s3' \
    --user "$RUSTFS_ACCESS_KEY:$RUSTFS_SECRET_KEY" -X PUT "$POLARIS_TEST_STORAGE_ENDPOINT/lake-fixture" >/dev/null
fi
python3 scripts/test/polaris-catalog.py create "$ADDP_ONLINE_SECRET_DIR/table.json"
python3 scripts/test/polaris-catalog.py reader "$ADDP_ONLINE_SECRET_DIR/reader.json"
# The writer is fixture-only. The browser and both product runtimes receive no writer credentials.
mkdir -m 755 "$RUNNER_TEMP/iceberg-jars"
PYTHONPATH=engines/spark-workflow python3 -c 'from spark_dependencies import ensure_iceberg_jars; import sys; ensure_iceberg_jars(sys.argv[1])' "$RUNNER_TEMP/iceberg-jars"
chmod 644 "$RUNNER_TEMP"/iceberg-jars/*.jar
compose cp "$RUNNER_TEMP/iceberg-jars" spark-master:/tmp/iceberg-jars
compose cp scripts/test/iceberg-table-seed.py spark-master:/tmp/iceberg-table-seed.py
if ! AWS_ACCESS_KEY_ID="$POLARIS_STORAGE_ACCESS_KEY" AWS_SECRET_ACCESS_KEY="$POLARIS_STORAGE_SECRET_KEY" \
  compose exec -T -e AWS_ACCESS_KEY_ID -e AWS_SECRET_ACCESS_KEY \
  -e POLARIS_TEST_URI -e POLARIS_TEST_STORAGE_ENDPOINT -e POLARIS_BOOTSTRAP_SECRET spark-master sh -ec '
  jars=$(find /tmp/iceberg-jars -name "*.jar" | paste -sd, -)
  exec /opt/spark/bin/spark-submit --jars "$jars" /tmp/iceberg-table-seed.py "$@"' \
  sh "${seed_args[@]}" > "$ADDP_ONLINE_SECRET_DIR/seed.log" 2>&1; then
  # Report exception types only. Driver messages can contain storage configuration.
  python3 -c 'import re,sys; from pathlib import Path
log = Path(sys.argv[1]).read_text(errors="replace")
for line in log.splitlines():
    if line in ("Fixture stage: write Iceberg samples", "Fixture stage: write independent Parquet samples"):
        print(line)
print("Fixture writer failed:", sorted(set(re.findall(r"\b[\w.]+(?:Exception|Error)\b", log)))[:20])' "$ADDP_ONLINE_SECRET_DIR/seed.log"
  exit 1
fi
echo 'Iceberg fixture contains 41 rows'
python3 scripts/test/polaris-catalog.py decimal-reader "$ADDP_ONLINE_SECRET_DIR/reader.json"
if [[ "$storage" == minio ]]; then
  compose cp spark-master:/tmp/addp-parquet-scan "$ADDP_ONLINE_SECRET_DIR/parquet"
  # Use the repository-locked Arrow version in the disposable fixture only.
  python3 -m venv "$ADDP_ONLINE_SECRET_DIR/arrow"
  "$ADDP_ONLINE_SECRET_DIR/arrow/bin/pip" --disable-pip-version-check install --no-deps --only-binary=:all: pyarrow==25.0.0
  "$ADDP_ONLINE_SECRET_DIR/arrow/bin/python" -m scripts.test.iceberg-table-read-online seed-geoparquet "$ADDP_ONLINE_SECRET_DIR/parquet"
  "$ADDP_ONLINE_SECRET_DIR/arrow/bin/python" -m scripts.test.iceberg-table-read-online seed-parquet-append
  compose cp "$ADDP_ONLINE_SECRET_DIR/parquet" minio:/tmp/addp-parquet-scan
  compose exec -T minio mc cp --recursive /tmp/addp-parquet-scan/ fixture/lake-fixture/ >/dev/null
  compose exec -T minio mc ls --recursive --json fixture/lake-fixture/ |
    python3 -m scripts.test.iceberg-table-read-online inventory
else
  compose cp spark-master:/tmp/addp-parquet-scan/warehouse-neighbor/sales.parquet "$ADDP_ONLINE_SECRET_DIR/sales.parquet"
  curl --fail --silent --show-error --max-time 15 --aws-sigv4 'aws:amz:us-east-1:s3' \
    --user "$RUSTFS_ACCESS_KEY:$RUSTFS_SECRET_KEY" --upload-file "$ADDP_ONLINE_SECRET_DIR/sales.parquet" \
    "$POLARIS_TEST_STORAGE_ENDPOINT/lake-fixture/warehouse-neighbor/sales.parquet" >/dev/null
  curl --fail --silent --show-error --max-time 15 --aws-sigv4 'aws:amz:us-east-1:s3' \
    --user "$RUSTFS_ACCESS_KEY:$RUSTFS_SECRET_KEY" "$POLARIS_TEST_STORAGE_ENDPOINT/lake-fixture?list-type=2" |
    python3 -m scripts.test.iceberg-table-read-online inventory
fi
# Save fixture-only controls in the run's private directory before discarding
# the bootstrap identity from the platform startup environment.
python3 -m scripts.test.iceberg-table-read-online storage "$project"
unset POLARIS_BOOTSTRAP_SECRET POLARIS_DB_PASSWORD POLARIS_STORAGE_ACCESS_KEY POLARIS_STORAGE_SECRET_KEY
)
python3 -m scripts.test.iceberg-table-read-online catalog-proxy > "$ADDP_ONLINE_SECRET_DIR/catalog-proxy.log" 2>&1 &
catalog_proxy_pid=$!
for attempt in {1..50}; do
  [[ ! -s "$ADDP_ONLINE_SECRET_DIR/catalog-proxy.json" ]] || break
  kill -0 "$catalog_proxy_pid"
  sleep 0.1
done
test -s "$ADDP_ONLINE_SECRET_DIR/catalog-proxy.json"
application_owned=1
modules=(-system -security -meta -manager -develop -duckdb)
owners=develop,manager
if [[ "$storage" == minio ]]; then
  # Enrollment activates only after every required owner acknowledges its gate.
  modules+=(-service -transfer -graph)
  owners=develop,graph,manager,service,transfer
fi
hosted_start_native_modules "${modules[@]}"
start_online_spark_image_registry
start_online_spark_runtime online-iceberg iceberg
run_logged npm --prefix console/frontend exec -- playwright install --with-deps chromium
run_logged bash -c 'cd system/backend && go run ./cmd/online-test-fixture --suite iceberg-table-read --wait-protection-owners "$2" --output "$1"' _ "$IDENTITY_ENV" "$owners"
(source "$IDENTITY_ENV"; python3 -m scripts.test.iceberg-table-read-online prepare)
(source "$IDENTITY_ENV"; python3 -m scripts.test.iceberg-table-read-online configure-lifecycle-policy)
source "$IDENTITY_ENV"
unset ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN ADDP_ONLINE_ICEBERG_POLICY_TOKEN
unset ADDP_ONLINE_FIXTURE_SECURITY_ACCESS_TOKEN ADDP_ONLINE_ICEBERG_APPLICANT_TOKEN ADDP_ONLINE_ICEBERG_REVIEWER_TOKEN
run_logged make test-online "ONLINE_SUITE=$ONLINE_SUITE"
