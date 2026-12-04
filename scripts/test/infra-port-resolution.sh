#!/usr/bin/env bash
# infra-port-resolution.sh - Check ADDP Infra port ownership and collision resolution without starting containers.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "${SCRIPT_DIR}/../infra/ports.sh"

MOCK_PRESENT=0
MOCK_FOREIGN=0
MOCK_EXTRA_BUSY=''
MOCK_LOGS_DOWN=0
unset KAFKA_CONNECT_JOLOKIA_PORT KAFKA_CONNECT_METRICS_URL
unset ADDP_ONLINE_HOST
unset GITHUB_ACTIONS ADDP_LOCAL_CI_POSTGRES
unset ADDP_OBSERVABILITY_LOGS_ENABLED ADDP_OBSERVABILITY_METRICS_ENABLED ADDP_OBSERVABILITY_TRACES_ENABLED ADDP_INFRA_PORT_SCOPE

mock_service() {
  case "$1" in
    addp-postgres) echo postgres ;;
    addp-redis) echo redis ;;
    addp-manager-search-redis) echo manager-search-redis ;;
    addp-falkordb) echo falkordb ;;
    addp-minio) echo minio ;;
    addp-runtime-log-api) echo runtime-log-api ;;
    addp-alloy) echo alloy ;;
    addp-meilisearch) echo meilisearch ;;
    addp-redpanda) echo redpanda ;;
    addp-kafka-connect) echo kafka-connect ;;
    *) return 1 ;;
  esac
}

docker() {
  local container format='' service
  case "$1" in
    inspect)
      if [ "${2:-}" = --format ]; then
        format="$3"
        container="$4"
      else
        container="$2"
      fi
      [ "$MOCK_PRESENT" = 1 ] || return 1
      service=$(mock_service "$container") || return 1
      case "$format" in
        *com.docker.compose.project*)
          if [ "$MOCK_FOREIGN" = 1 ] && [ "$container" = addp-postgres ]; then
            echo "scp|${service}|${SCRIPT_DIR}/../.."
          else
            echo "addp-infra|${service}|$(cd "${SCRIPT_DIR}/../.." && pwd)"
          fi
          ;;
        *State.Running*)
          if [ "$MOCK_LOGS_DOWN" = 1 ] && [[ "$service" = alloy || "$service" = runtime-log-api ]]; then echo false:unhealthy; return; fi
          if [[ "$format" == *State.Health* ]]; then echo 'true:healthy'; else echo true; fi
          ;;
      esac
      ;;
    port)
      [ "$MOCK_PRESENT" = 1 ] || return 1
      case "$2:$3" in
        addp-postgres:5432/tcp) echo '0.0.0.0:25432' ;;
        addp-redis:6379/tcp) echo '0.0.0.0:26379' ;;
        addp-manager-search-redis:6379/tcp) echo '127.0.0.1:26380' ;;
        addp-falkordb:6379/tcp) echo '127.0.0.1:16479' ;;
        addp-runtime-log-api:3100/tcp) echo '127.0.0.1:13100' ;;
        addp-alloy:12345/tcp) echo '127.0.0.1:12345' ;;
        addp-minio:9000/tcp) echo '0.0.0.0:19000' ;;
        addp-minio:9001/tcp) echo '0.0.0.0:19001' ;;
        addp-meilisearch:7700/tcp) echo '0.0.0.0:17700' ;;
        addp-redpanda:9092/tcp) echo '0.0.0.0:19092' ;;
        addp-kafka-connect:8083/tcp) echo '127.0.0.1:18083' ;;
        addp-kafka-connect:8778/tcp) echo '127.0.0.1:28778' ;;
        *) return 1 ;;
      esac
      ;;
    *) return 1 ;;
  esac
}

lsof() {
  local argument port=''
  for argument in "$@"; do
    case "$argument" in -iTCP:*) port="${argument#-iTCP:}" ;; esac
  done
  case " 15432 16379 ${MOCK_EXTRA_BUSY} " in
    *" ${port} "*) return 0 ;;
    *) return 1 ;;
  esac
}

POSTGRES_PORT=15432
REDIS_PORT=16379
addp_infra_resolve_ports >/dev/null
[ "$POSTGRES_PORT" = 25432 ]
[ "$REDIS_PORT" = 26379 ]
[ "$MEILISEARCH_PORT" = 17700 ]
[ "$INFRA_KAFKA_BOOTSTRAP_SERVERS" = localhost:19092 ]
[ "$KAFKA_CONNECT_METRICS_URL" = http://127.0.0.1:18778 ]
[ "$KAFKA_CONNECT_URL" = http://127.0.0.1:18083 ]
if addp_infra_ready; then
  echo 'missing containers were incorrectly considered ready' >&2
  exit 1
fi

ADDP_ONLINE_HOST=1
POSTGRES_PORT=15432
if addp_infra_resolve_ports >/dev/null 2>&1; then
  echo 'online runner changed its explicit Infra port' >&2
  exit 1
fi
unset ADDP_ONLINE_HOST

MOCK_EXTRA_BUSY='16479 19001 19092'
POSTGRES_PORT=15432
REDIS_PORT=16379
FALKORDB_PORT=16479
MINIO_CONSOLE_PORT=19001
INFRA_KAFKA_PORT=19092
addp_infra_resolve_ports >/dev/null
[ "$FALKORDB_PORT" = 26479 ]
[ "$MINIO_API_PORT" = 19000 ]
[ "$MINIO_CONSOLE_PORT" = 29001 ]
[ "$INFRA_KAFKA_PORT" = 29093 ]
[ "$INFRA_FALKORDB_ADDRESS" = 127.0.0.1:26479 ]
[ "$INFRA_KAFKA_BOOTSTRAP_SERVERS" = localhost:29093 ]
MOCK_EXTRA_BUSY=''

MOCK_PRESENT=1
POSTGRES_PORT=15432
REDIS_PORT=16379
addp_infra_resolve_ports >/dev/null
[ "$POSTGRES_PORT" = 25432 ]
[ "$REDIS_PORT" = 26379 ]
addp_infra_read_actual_ports
[ "$MANAGER_SEARCH_REDIS_PORT" = 26380 ]
[ "$KAFKA_CONNECT_METRICS_URL" = http://127.0.0.1:28778 ]
[ "$POSTGRES_PORT" = 25432 ]
[ "$REDIS_PORT" = 26379 ]
addp_infra_ready
MOCK_LOGS_DOWN=1
if addp_infra_ready; then echo 'unhealthy logging was considered healthy' >&2; exit 1; fi
addp_infra_ready core
addp_infra_read_actual_ports
[ -z "$LOKI_URL" ]
[ -z "$LOKI_PORT" ]
[ -z "$ALLOY_PORT" ]
MOCK_LOGS_DOWN=0

ADDP_OBSERVABILITY_LOGS_ENABLED=false
MOCK_LOGS_DOWN=1
LOKI_PORT=invalid
ALLOY_PORT=invalid
addp_infra_resolve_ports >/dev/null
addp_infra_read_actual_ports
addp_infra_ready
[ -z "$LOKI_URL" ]
unset ADDP_OBSERVABILITY_LOGS_ENABLED
MOCK_LOGS_DOWN=0
unset LOKI_PORT ALLOY_PORT

addp_infra_verify_test_postgres_target localhost 25432 addp_test
addp_infra_verify_test_postgres_dsn 'postgres://addp:secret@127.0.0.1:25432/addp_iam_test?sslmode=disable'
if addp_infra_verify_test_postgres_target localhost 15432 addp_test >/dev/null 2>&1; then
  echo 'stale PostgreSQL test port was accepted' >&2
  exit 1
fi
if addp_infra_verify_test_postgres_target 127.0.0.2 15432 addp_test >/dev/null 2>&1; then
  echo 'alternate loopback address bypassed PostgreSQL test port verification' >&2
  exit 1
fi
if addp_infra_verify_test_postgres_dsn 'postgres://addp:secret@localhost/addp_test' >/dev/null 2>&1; then
  echo 'PostgreSQL test DSN without a port was accepted' >&2
  exit 1
fi
if addp_infra_verify_test_postgres_target localhost 25432 addp >/dev/null 2>&1; then
  echo 'development database was accepted as a test database' >&2
  exit 1
fi
MOCK_PRESENT=0
if addp_infra_verify_test_postgres_target localhost 15432 addp_test >/dev/null 2>&1; then
  echo 'PostgreSQL test target was accepted without an ADDP container' >&2
  exit 1
fi
MOCK_PRESENT=1
MOCK_FOREIGN=1
if addp_infra_verify_test_postgres_target localhost 25432 addp_test >/dev/null 2>&1; then
  echo 'foreign PostgreSQL container was accepted as ADDP Infra' >&2
  exit 1
fi
MOCK_FOREIGN=0
GITHUB_ACTIONS=true addp_infra_verify_test_postgres_target localhost 5432 addp_ci_test
ADDP_LOCAL_CI_POSTGRES=1 addp_infra_verify_test_postgres_target 127.0.0.1 15432 addp_test

while IFS= read -r gate; do
  if ! rg -q 'addp_infra_verify_test_postgres_(dsn|target)' "$gate"; then
    echo "PostgreSQL T2 gate lacks local target verification: $gate" >&2
    exit 1
  fi
done < <(rg -l '^# ADDP_T2_SERVICES=.*postgres' "${SCRIPT_DIR}"/*-gate.sh)

MOCK_FOREIGN=1
if addp_infra_resolve_ports >/dev/null 2>&1; then
  echo 'foreign container was incorrectly accepted as ADDP Infra' >&2
  exit 1
fi
if addp_infra_ready; then
  echo 'foreign container was incorrectly considered ready' >&2
  exit 1
fi

echo 'ADDP Infra port resolution OK'

# The lifecycle entry must never erase local volumes from a non-interactive
# worktree cleanup, even when --force was supplied by an automation wrapper.
TEST_DIR=$(mktemp -d)
trap 'result=$?; if [[ $result != 0 && -f "$TEST_DIR/online.log" ]]; then cat "$TEST_DIR/online.log" >&2; fi; rm -rf "$TEST_DIR"' EXIT
mkdir -p "$TEST_DIR/bin" "$TEST_DIR/repo/scripts/infra"
cp "${SCRIPT_DIR}/../infra/down.sh" "$TEST_DIR/repo/scripts/infra/down.sh"
cp "${SCRIPT_DIR}/../infra/platform-objectstore.sh" "$TEST_DIR/repo/scripts/infra/platform-objectstore.sh"
cp "${SCRIPT_DIR}/../infra/metrics-sources.py" "$TEST_DIR/repo/scripts/infra/metrics-sources.py"
cp -R "${SCRIPT_DIR}/../infra/postgres-observation" "$TEST_DIR/repo/scripts/infra/"
cp "${SCRIPT_DIR}/../infra/cdc-metrics.py" "$TEST_DIR/repo/scripts/infra/cdc-metrics.py"
cp "${SCRIPT_DIR}/../infra/redis-metrics.py" "$TEST_DIR/repo/scripts/infra/redis-metrics.py"
cp "${SCRIPT_DIR}/../infra/minio-observation.py" "$TEST_DIR/repo/scripts/infra/minio-observation.py"
cp -R "${SCRIPT_DIR}/../infra/minio-observation" "$TEST_DIR/repo/scripts/infra/"
printf 'ADDP_POSTGRES_METRICS_ENABLED=false\nADDP_REDIS_METRICS_ENABLED=false\nADDP_MINIO_METRICS_ENABLED=false\nADDP_POSTGRES_METRICS_STATE_DIR="%s"\nADDP_REDIS_METRICS_STATE_DIR="%s"\nADDP_MINIO_METRICS_STATE_DIR="%s"\n' \
  "$TEST_DIR/postgres-state" "$TEST_DIR/redis-state" "$TEST_DIR/minio-state" > "$TEST_DIR/online.env"
mkdir -p "$TEST_DIR/repo/scripts/utils"
for dependency in deployment-inventory.py metrics-project.py private-state.py deployment-docker.py metrics-source.py; do
  cp "${SCRIPT_DIR}/../utils/$dependency" "$TEST_DIR/repo/scripts/utils/$dependency"
done
export ADDP_DEPLOYMENT_DISCOVERY_DIR="$TEST_DIR/repo/.dev-state/deployment-discovery"
export ADDP_POSTGRES_METRICS_STATE_DIR="$TEST_DIR/postgres-state"
export ADDP_REDIS_METRICS_STATE_DIR="$TEST_DIR/redis-state"
export ADDP_MINIO_METRICS_STATE_DIR="$TEST_DIR/minio-state"
export ADDP_MINIO_METRICS_ENABLED=false
cat > "$TEST_DIR/bin/docker" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
if [[ "$1" == --context ]]; then [[ "$2" == test-local ]] || exit 2; shift 2; fi
case "$1" in
  context)
    case "$2" in
      show) echo test-local ;;
      inspect) echo '"unix:///var/run/docker.sock"' ;;
      *) exit 2 ;;
    esac ;;
  info)
    if [[ "$(uname)" == Darwin ]]; then os='Docker Desktop'; else os='Linux'; fi
    printf '{"id":"fixture-engine","os_type":"linux","operating_system":"%s"}\n' "$os" ;;
  ps)
    # The real transport strips MOCK_* and ADDP_* values. Derive the owned
    # workspace through the same copied module, never through parent mock state.
    owned_project=$(python3 -c 'import runpy; print(runpy.run_path("scripts/utils/metrics-project.py")["PROJECT"])')
    [[ "$#" == 7 && "$2" == -aq && "$3" == --no-trunc && "$4" == --filter &&
       "$5" == "label=com.docker.compose.project=$owned_project" && "$6" == --filter ]] || exit 2
    case "$7" in
      label=com.docker.compose.service=infra-postgres-metrics|label=com.docker.compose.service=infra-postgres-metrics-web) ;;
      *) exit 2 ;;
    esac
    # This cleanup fixture has never deployed an optional PG metrics source.
    ;;
  compose)
    if [[ "$2" == version ]]; then exit 0; fi
    [[ "$2" == --profile && "$3" == observability-traces ]] || exit 2
    [[ "${TRACE_QUERY_PORT:-}" == 0 && "${TRACE_OTLP_PORT:-}" == 0 && "${LOKI_PORT:-}" == 0 && "${ALLOY_PORT:-}" == 0 && "${PROMETHEUS_PORT:-}" == 0 ]] || exit 2
    shift 3
    [[ "$1" == --profile && "$2" == observability-logs ]] || exit 2
    shift 2
    [[ "$1" == --profile && "$2" == observability-metrics ]] || exit 2
    shift 2
    [[ "$1" == -f && "$2" == docker-compose.infra.yml ]] || exit 2
    shift 2
    case "$1" in
      ps) echo addp-postgres ;;
      down) printf '%s\n' "${2:-down}" > "$MOCK_DOWN_MARKER" ;;
      *) exit 2 ;;
    esac
    ;;
  inspect)
    [[ "$*" != *postgres-metrics* ]] || exit 1
    printf '%s\n' "$MOCK_WORKING_DIR"
    ;;
  *) exit 2 ;;
esac
EOF
chmod +x "$TEST_DIR/bin/docker"
DOWN_SCRIPT="$TEST_DIR/repo/scripts/infra/down.sh"
MOCK_MARKER="$TEST_DIR/down-called"

if env -u GITHUB_ACTIONS -u ADDP_ONLINE_HOST -u ADDP_ONLINE_TEST \
  PATH="$TEST_DIR/bin:$PATH" MOCK_DOWN_MARKER="$MOCK_MARKER" \
  MOCK_WORKING_DIR="$TEST_DIR/repo" \
  bash "$DOWN_SCRIPT" --volumes --force </dev/null >"$TEST_DIR/local.log" 2>&1; then
  echo 'non-interactive local volume deletion was accepted' >&2
  exit 1
fi
[ ! -e "$MOCK_MARKER" ]

if env PATH="$TEST_DIR/bin:$PATH" MOCK_DOWN_MARKER="$MOCK_MARKER" \
  MOCK_WORKING_DIR="$TEST_DIR/foreign" \
  bash "$DOWN_SCRIPT" --force </dev/null >"$TEST_DIR/foreign.log" 2>&1; then
  echo 'foreign-worktree container removal was accepted' >&2
  exit 1
fi
[ ! -e "$MOCK_MARKER" ]

env GITHUB_ACTIONS=true ADDP_ONLINE_HOST=1 ADDP_ONLINE_TEST=1 \
  ADDP_ONLINE_HOSTED=1 ADDP_ONLINE_ENV_FILE="$TEST_DIR/online.env" POSTGRES_DB=addp_online \
  PATH="$TEST_DIR/bin:$PATH" MOCK_DOWN_MARKER="$MOCK_MARKER" \
  MOCK_WORKING_DIR="$TEST_DIR/repo" \
  bash "$DOWN_SCRIPT" --volumes --force </dev/null >"$TEST_DIR/online.log" 2>&1
[ "$(cat "$MOCK_MARKER")" = -v ]
expected_stopped_sources=(
  'Infra PostgreSQL' 'Infra Redis' 'Infra MinIO'
  'Infra Redpanda' 'Infra Kafka Connect' 'Infra Meilisearch' 'Infra FalkorDB'
)
for source in "${expected_stopped_sources[@]}"; do
  grep -Eq "^${source}[[:space:]]+已停用$" "$TEST_DIR/online.log"
done
grep -Fq "汇总：共 ${#expected_stopped_sources[@]} 项，失败 0 项。" "$TEST_DIR/online.log"

echo 'ADDP Infra down safety OK'
