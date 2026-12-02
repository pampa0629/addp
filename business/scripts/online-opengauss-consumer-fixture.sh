#!/usr/bin/env bash
# Lifecycle owner for the disposable Linux x86_64 openGauss consumer-chain T4 fixture.

set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)
ROOT_DIR=$(cd "${SCRIPT_DIR}/../.." && pwd -P)
# shellcheck source=../../scripts/lib/opengauss-official-media.sh
source "$ROOT_DIR/scripts/lib/opengauss-official-media.sh"

CONTAINER_NAME=addp-opengauss-online-disposable
DATABASE_NAME=addp_opengauss_online
DATABASE_USER=gaussdb
DATABASE_PASSWORD='AddpGauss606@'
SOURCE_TABLE=addp_online_consumer_source
TARGET_TABLE=addp_online_consumer_target
SOURCE_AUDIT_DIRECTORY=/tmp/addp-source-grants-log
SOURCE_AUDIT_PREFIX='pid=%p user=%u '
CONSUMER_SUITE=${ONLINE_SUITE:-opengauss-consumer-flow}
case "$CONSUMER_SUITE" in
  opengauss-consumer-flow|opengauss-source-grants) ;;
  *) echo 'unsupported openGauss fixture suite' >&2; exit 1 ;;
esac
OPENGAUSS_HOME=/usr/local/opengauss
OPENGAUSS_EXEC_PATH=/usr/local/opengauss/bin:/scws/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
OPENGAUSS_LIBRARY_PATH=/usr/local/opengauss/lib:/scws/lib

fail() {
  echo "Online openGauss consumer fixture failed: $*" >&2
  exit 1
}

[ "${ADDP_ONLINE_HOSTED:-}" = "1" ] || fail "ADDP_ONLINE_HOSTED must be exactly 1"
[ "${GITHUB_ACTIONS:-}" = "true" ] || fail "the fixture is restricted to GitHub Actions"
[ "${RUNNER_OS:-}" = "Linux" ] || fail "RUNNER_OS must be Linux"
[ "$(uname -s)" = "Linux" ] && [ "$(uname -m)" = "x86_64" ] ||
  fail "the official openGauss fixture requires Linux x86_64"

action=${1:-}
case "$action" in
  start|advance|stop|status|online-audit|online-node-future|online-root-future) ;;
  *) fail "usage: bash business/scripts/online-opengauss-consumer-fixture.sh start|advance|stop|status|online-audit|online-node-future|online-root-future" ;;
esac
[ "$#" -eq 1 ] || fail "exactly one action is required"

opengauss_exec() {
  docker exec --interactive --user omm \
    --env "GAUSSHOME=$OPENGAUSS_HOME" \
    --env "PATH=$OPENGAUSS_EXEC_PATH" \
    --env "LD_LIBRARY_PATH=$OPENGAUSS_LIBRARY_PATH" \
    "$CONTAINER_NAME" "$@"
}

opengauss_gsql() {
  opengauss_exec "$OPENGAUSS_HOME/bin/gsql" -v ON_ERROR_STOP=1 "$@"
}

container_running() {
  [ "$(docker inspect --format '{{.State.Running}}' "$CONTAINER_NAME" 2>/dev/null || true)" = "true" ]
}

container_exists() {
  docker container inspect "$CONTAINER_NAME" >/dev/null 2>&1
}

validate_container_ownership() {
  if ! docker container inspect "$CONTAINER_NAME" >/dev/null 2>&1; then
    return 0
  fi
  [ "$(docker inspect --format '{{ index .Config.Labels "com.addp.online-fixture" }}' "$CONTAINER_NAME")" = "$CONSUMER_SUITE" ] ||
    fail "$CONTAINER_NAME is not owned by the openGauss consumer fixture"
}

reset_fixture() {
  opengauss_gsql -d "$DATABASE_NAME" -p 5432 <<SQL >/dev/null
DROP TABLE IF EXISTS "$TARGET_TABLE";
DROP TABLE IF EXISTS "$SOURCE_TABLE";
CREATE TABLE "$SOURCE_TABLE" (
  id BIGINT PRIMARY KEY,
  item_code VARCHAR(32) NOT NULL,
  quantity INTEGER NOT NULL,
  amount NUMERIC(12, 2) NOT NULL,
  updated_at TIMESTAMP(6) NOT NULL
);
CREATE TABLE "$TARGET_TABLE" (
  id BIGINT PRIMARY KEY,
  item_code VARCHAR(32) NOT NULL,
  quantity INTEGER NOT NULL,
  amount NUMERIC(12, 2) NOT NULL,
  updated_at TIMESTAMP(6) NOT NULL
);
INSERT INTO "$SOURCE_TABLE" (id, item_code, quantity, amount, updated_at) VALUES
  (1, 'OG-1001', 2, 19.90, TIMESTAMP '2026-09-01 08:00:00.000001'),
  (2, 'OG-1002', 4, 39.50, TIMESTAMP '2026-09-01 08:00:00.000002'),
  (3, 'OG-1003', 1, 99.00, TIMESTAMP '2026-09-01 08:00:00.000003'),
  (4, 'OG-1004', 8, 12.25, TIMESTAMP '2026-09-01 08:00:00.000004'),
  (5, 'OG-1005', 3, 50.75, TIMESTAMP '2026-09-01 08:00:00.000005');
SQL
  opengauss_gsql -At -d "$DATABASE_NAME" -p 5432 -c \
    "SELECT COUNT(*) FROM \"$SOURCE_TABLE\"" | grep -Fxq '5' ||
    fail "openGauss source fixture must contain exactly five rows"
  opengauss_gsql -At -d "$DATABASE_NAME" -p 5432 -c \
    "SELECT COUNT(*) FROM \"$TARGET_TABLE\"" | grep -Fxq '0' ||
    fail "openGauss target fixture must be empty after reset"
}

advance_fixture() {
  opengauss_gsql -d "$DATABASE_NAME" -p 5432 <<SQL >/dev/null
UPDATE "$SOURCE_TABLE"
SET quantity = 5, amount = 44.50, updated_at = TIMESTAMP '2026-09-02 09:30:00.000002'
WHERE id = 2;
MERGE INTO "$SOURCE_TABLE" AS target
USING (
  SELECT 6::BIGINT AS id, 'OG-1006'::VARCHAR(32) AS item_code,
         6::INTEGER AS quantity, 66.60::NUMERIC(12, 2) AS amount,
         TIMESTAMP '2026-09-02 09:30:00.000006' AS updated_at
) AS source
ON target.id = source.id
WHEN MATCHED THEN UPDATE SET
  item_code = source.item_code,
  quantity = source.quantity,
  amount = source.amount,
  updated_at = source.updated_at
WHEN NOT MATCHED THEN INSERT (id, item_code, quantity, amount, updated_at)
VALUES (source.id, source.item_code, source.quantity, source.amount, source.updated_at);
SQL
  opengauss_gsql -At -d "$DATABASE_NAME" -p 5432 -c \
    "SELECT COUNT(*) FROM \"$SOURCE_TABLE\" WHERE updated_at > TIMESTAMP '2026-09-01 08:00:00.000005'" |
    grep -Fxq '2' || fail "openGauss fixture advance must expose exactly two watermark rows"
}

prepare_source_grants() {
  local data_directory
  DATABASE_USER=addp_grant_reader
  DATABASE_PASSWORD="Aa1_$(openssl rand -hex 12)"
  if ! opengauss_gsql -d "$DATABASE_NAME" -p 5432 >/dev/null 2>&1 <<SQL
CREATE USER $DATABASE_USER PASSWORD '$DATABASE_PASSWORD';
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT CONNECT ON DATABASE $DATABASE_NAME TO $DATABASE_USER;
GRANT USAGE ON SCHEMA public TO $DATABASE_USER;
GRANT SELECT ON public.$SOURCE_TABLE, public.$TARGET_TABLE TO $DATABASE_USER;
CREATE SCHEMA node_control;
CREATE TABLE node_control.$SOURCE_TABLE (id BIGINT PRIMARY KEY, item_code VARCHAR(32) NOT NULL);
INSERT INTO node_control.$SOURCE_TABLE VALUES (1, 'OG-OUTSIDE');
GRANT USAGE ON SCHEMA node_control TO $DATABASE_USER;
GRANT SELECT ON node_control.$SOURCE_TABLE TO $DATABASE_USER;
SQL
  then
    fail 'could not create the isolated SELECT-only source reader'
  fi
  data_directory=$(opengauss_gsql -At -d "$DATABASE_NAME" -p 5432 -c 'SHOW data_directory')
  [ "$(opengauss_gsql -At -d "$DATABASE_NAME" -p 5432 -c 'SHOW logging_collector')" = on ] ||
    fail 'native logging collector is required'
  opengauss_exec mkdir -m 700 "$SOURCE_AUDIT_DIRECTORY"
  opengauss_exec "$OPENGAUSS_HOME/bin/gs_guc" reload -Z datanode -D "$data_directory" \
    -c "log_directory='$SOURCE_AUDIT_DIRECTORY'" -c "log_destination='stderr'" \
    -c "log_line_prefix='$SOURCE_AUDIT_PREFIX'" -c "log_statement='all'" >/dev/null
  for _ in $(seq 1 10); do
    if [ "$(opengauss_gsql -At -d "$DATABASE_NAME" -p 5432 -c 'SHOW log_directory')" = "$SOURCE_AUDIT_DIRECTORY" ] &&
       [ "$(opengauss_gsql -At -d "$DATABASE_NAME" -p 5432 -c 'SHOW log_line_prefix')" = "$SOURCE_AUDIT_PREFIX" ] &&
       [ "$(opengauss_gsql -At -d "$DATABASE_NAME" -p 5432 -c 'SHOW log_statement')" = all ]; then
      # gsql does not read PGPASSWORD. Pass the fixture secret to its container via stdin.
      if ! opengauss_exec bash -ec 'IFS= read -r password; exec "$@" -W "$password"' _ \
        "$OPENGAUSS_HOME/bin/gsql" -v ON_ERROR_STOP=1 -XAtq -h 127.0.0.1 \
        -U "$DATABASE_USER" -d "$DATABASE_NAME" -p 5432 <<SQL | grep -Fx 'OG-1001' >/dev/null
$DATABASE_PASSWORD
BEGIN READ ONLY;
DECLARE addp_query_read_cursor NO SCROLL CURSOR FOR
  SELECT item_code FROM public.$SOURCE_TABLE WHERE id = 1;
FETCH FORWARD 1 FROM addp_query_read_cursor;
COMMIT;
SQL
      then
        fail 'openGauss source audit calibration query did not return the fixture row'
      fi
      echo 'openGauss source read logging and isolated reader ready'
      return
    fi
    sleep 1
  done
  fail 'openGauss source read logging did not activate'
}

validate_engine_descriptor_path() {
  local resolved_descriptor
  [ -n "${ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE:-}" ] ||
    fail "ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE is required"
  case "$ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE" in
    /*) ;;
    *) fail "ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE must be absolute" ;;
  esac
  command -v python3 >/dev/null 2>&1 || fail "missing required command: python3"
  resolved_descriptor=$(python3 - "$ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE" <<'PY'
import os
import sys

print(os.path.realpath(sys.argv[1]))
PY
  )
  case "$resolved_descriptor" in
    "$ROOT_DIR"|"$ROOT_DIR"/*)
      fail "ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE must be outside the repository"
      ;;
  esac
}

write_engine_descriptor() {
  validate_engine_descriptor_path
  local host_mapping host_port temporary
  host_mapping=$(docker port "$CONTAINER_NAME" 5432/tcp)
  host_port=${host_mapping##*:}
  [[ "$host_port" =~ ^[0-9]+$ ]] || fail "cannot resolve openGauss host port"
  mkdir -p "$(dirname "$ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE")"
  temporary="$ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE.tmp"
  umask 077
  python3 - "$temporary" "$host_port" "$DATABASE_NAME" "$DATABASE_USER" "$DATABASE_PASSWORD" <<'PY'
import json
import pathlib
import sys

path, port, database, user, password = sys.argv[1:]
payload = {
    "name": "Hosted Online openGauss",
    "engine_type": "opengauss",
    "engine_origin": "general",
    "connection_info": {
        "host": "127.0.0.1",
        "port": int(port),
        "database": database,
        "user": user,
        "password": password,
        "sslmode": "disable",
    },
    "description": "Disposable GitHub Hosted openGauss consumer-flow fixture",
}
pathlib.Path(path).write_text(json.dumps(payload, sort_keys=True) + "\n", encoding="utf-8")
PY
  chmod 600 "$temporary"
  mv "$temporary" "$ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE"
}

validate_container_ownership

if [ "$CONSUMER_SUITE" = opengauss-source-grants ] && { [ "$action" = start ] || [ "$action" = stop ]; }; then
  validate_engine_descriptor_path
  image_receipt=$ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE.image-id
fi

case "$action" in
  start)
    validate_engine_descriptor_path
    if docker container inspect "$CONTAINER_NAME" >/dev/null 2>&1; then
      fail "refusing to replace existing container: $CONTAINER_NAME"
    fi
    if docker image inspect "$OPENGAUSS_OFFICIAL_IMAGE" >/dev/null 2>&1; then
      fail "refusing to reuse existing image: $OPENGAUSS_OFFICIAL_IMAGE"
    fi
    opengauss_ensure_official_image x86_64
    if [ "$CONSUMER_SUITE" = opengauss-source-grants ]; then
      image_id=$(docker image inspect --format '{{.Id}}' "$OPENGAUSS_OFFICIAL_IMAGE")
      [[ "$image_id" =~ ^sha256:[a-f0-9]{64}$ ]] || fail 'cannot identify the loaded fixture image'
      (umask 077; mkdir -p "$(dirname "$image_receipt")"; printf '%s\n' "$image_id" > "$image_receipt")
    fi
    export GS_PASSWORD=$DATABASE_PASSWORD
    docker run --detach \
      --name "$CONTAINER_NAME" \
      --label "com.addp.online-fixture=$CONSUMER_SUITE" \
      --privileged=true \
      --publish 127.0.0.1::5432 \
      --env GS_PASSWORD \
      "$OPENGAUSS_OFFICIAL_IMAGE" >/dev/null
    unset GS_PASSWORD
    for _ in $(seq 1 120); do
      if container_running && opengauss_official_container_ready "$CONTAINER_NAME" opengauss_gsql; then
        opengauss_gsql -d postgres -p 5432 -c "CREATE DATABASE $DATABASE_NAME DBCOMPATIBILITY 'PG'" >/dev/null
        reset_fixture
        if [ "$CONSUMER_SUITE" = opengauss-source-grants ]; then
          prepare_source_grants
        fi
        write_engine_descriptor
        echo "Online openGauss consumer fixture is ready"
        exit 0
      fi
      container_running || fail "openGauss disposable container exited before readiness"
      sleep 5
    done
    fail "openGauss disposable container did not become ready within 600 seconds"
    ;;
  online-audit)
    [ "$CONSUMER_SUITE" = opengauss-source-grants ] || fail 'source audit requires the source-grants suite'
    container_running || fail "$CONTAINER_NAME is not running"
    opengauss_exec bash -c 'set -e; LC_ALL=C; cat "$1"/*.log' _ "$SOURCE_AUDIT_DIRECTORY"
    ;;
  online-node-future|online-root-future)
    [ "$CONSUMER_SUITE" = opengauss-source-grants ] || fail 'node fixture requires the source-grants suite'
    container_running || fail "$CONTAINER_NAME is not running"
    namespace=public
    item_code=OG-NODE-FUTURE
    create_namespace=''
    if [ "$action" = online-root-future ]; then
      namespace=node_future
      item_code=OG-ROOT-FUTURE
      create_namespace='CREATE SCHEMA node_future;'
    fi
    opengauss_gsql -d "$DATABASE_NAME" -p 5432 >/dev/null <<SQL
BEGIN;
$create_namespace
CREATE TABLE $namespace.addp_online_consumer_future (id BIGINT PRIMARY KEY, item_code VARCHAR(32) NOT NULL);
INSERT INTO $namespace.addp_online_consumer_future VALUES (1, '$item_code');
GRANT USAGE ON SCHEMA $namespace TO addp_grant_reader;
GRANT SELECT ON $namespace.addp_online_consumer_future TO addp_grant_reader;
COMMIT;
SQL
    ;;
  advance)
    [ "$CONSUMER_SUITE" = opengauss-consumer-flow ] || fail 'source read fixture has no write phase'
    container_running || fail "$CONTAINER_NAME is not running"
    advance_fixture
    echo "Online openGauss consumer fixture advanced by two watermark rows"
    ;;
  stop)
    if container_exists; then
      if [ "$CONSUMER_SUITE" = opengauss-source-grants ]; then
        volumes=$(docker inspect --format '{{range .Mounts}}{{if eq .Type "volume"}}{{println .Name}}{{end}}{{end}}' "$CONTAINER_NAME")
        docker rm --force --volumes "$CONTAINER_NAME" >/dev/null
        for volume in $volumes; do
          remaining_volume=$(docker volume ls -q --filter "name=^$volume$")
          [ -z "$remaining_volume" ] || fail "owned fixture volume remains"
        done
      else
        if container_running; then
          reset_fixture || true
        fi
        docker rm --force "$CONTAINER_NAME" >/dev/null
      fi
    fi
    container_exists && fail "$CONTAINER_NAME still exists after cleanup"
    if [ "$CONSUMER_SUITE" = opengauss-source-grants ]; then
      current_image=$(docker image ls -aq --no-trunc --filter "reference=$OPENGAUSS_OFFICIAL_IMAGE")
      if [ -f "$image_receipt" ]; then
        image_id=$(cat "$image_receipt")
        [[ "$image_id" =~ ^sha256:[a-f0-9]{64}$ ]] || fail 'invalid fixture image receipt'
        if [ -n "$current_image" ]; then
          [ "$current_image" = "$image_id" ] || fail 'fixture image reference changed; refusing removal'
          docker image rm "$OPENGAUSS_OFFICIAL_IMAGE" >/dev/null
        fi
        remaining_images=$(docker image ls -aq --no-trunc)
        if grep -Fxq "$image_id" <<< "$remaining_images"; then
          fail 'owned fixture image remains'
        fi
        rm "$image_receipt"
      elif [ -n "$current_image" ]; then
        fail 'fixture image ownership was not recorded; refusing removal'
      fi
      echo 'openGauss fixture cleanup: zero residual container, volumes and image'
    fi
    echo "Online openGauss consumer fixture is stopped"
    ;;
  status)
    container_running || fail "$CONTAINER_NAME is not running"
    opengauss_gsql -At -d "$DATABASE_NAME" -p 5432 -c 'SELECT 1' | grep -Fxq '1' ||
      fail "openGauss fixture database is not ready"
    echo "Online openGauss consumer fixture is ready"
    ;;
esac
