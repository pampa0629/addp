#!/usr/bin/env bash
# Verify that actual ADDP Infra mappings replace stale values without dropping
# unrelated development ports.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/../.." && pwd)"
STATE_FILE="${ROOT_DIR}/.dev-state/ports.env"
BACKUP="$(mktemp)"
STATE_PRESENT=0
if [ -f "$STATE_FILE" ]; then
  cp "$STATE_FILE" "$BACKUP"
  STATE_PRESENT=1
fi
restore_state() {
  if [ "$STATE_PRESENT" = 1 ]; then
    mkdir -p "$(dirname "$STATE_FILE")"
    cp "$BACKUP" "$STATE_FILE"
  else
    rm -f "$STATE_FILE"
  fi
  rm -f "$BACKUP"
}
trap restore_state EXIT

mkdir -p "$(dirname "$STATE_FILE")"
printf '%s\n' \
  'SYSTEM_BACKEND_PORT=18180' \
  'REDIS_PORT=16379' \
  'POSTGRES_PORT=15432' \
  'TRACE_OTLP_PORT=14318' > "$STATE_FILE"

# Keep this test independent of Docker and limit the scope to one Infra mapping.
source "${ROOT_DIR}/scripts/infra/ports.sh"
ADDP_INFRA_PORT_SCOPE=core
addp_infra_port_specs() {
  printf '%s\n' 'redis REDIS_PORT 6379 16379 addp-redis'
}
addp_infra_verify_container() { return 0; }
addp_infra_mapped_port() { printf '%s\n' 26379; }
addp_infra_apply_endpoints() { :; }

addp_infra_read_actual_ports
[ "${REDIS_PORT:-}" = 26379 ]
grep -qx 'REDIS_PORT=26379' "$STATE_FILE"
# show-redis must use the shared actual-port helpers and state file.
rg -q 'addp_infra_verify_container redis addp-redis' "${ROOT_DIR}/scripts/infra/show-redis.sh"
rg -q '\.dev-state/ports\.env' "${ROOT_DIR}/scripts/infra/show-redis.sh"
grep -qx 'SYSTEM_BACKEND_PORT=18180' "$STATE_FILE"
grep -qx 'POSTGRES_PORT=15432' "$STATE_FILE"
grep -qx 'TRACE_OTLP_PORT=14318' "$STATE_FILE"
! grep -qx 'REDIS_PORT=16379' "$STATE_FILE"

# Exercise show-redis against a fake running ADDP Redis container. The root
# .env deliberately keeps the stale preferred port, while Docker exposes 26379.
SHOW_ROOT=$(mktemp -d)
trap 'rm -rf "$SHOW_ROOT"; restore_state' EXIT
mkdir -p "$SHOW_ROOT/scripts/infra" "$SHOW_ROOT/scripts/utils" "$SHOW_ROOT/.dev-state" "$SHOW_ROOT/bin"
cp "${ROOT_DIR}/scripts/infra/show-redis.sh" "$SHOW_ROOT/scripts/infra/show-redis.sh"
cp "${ROOT_DIR}/scripts/infra/ports.sh" "$SHOW_ROOT/scripts/infra/ports.sh"
cp "${ROOT_DIR}/scripts/utils/observability-env.sh" "$SHOW_ROOT/scripts/utils/observability-env.sh"
printf '%s\n' 'REDIS_PORT=16379' > "$SHOW_ROOT/.env"
printf '%s\n' 'REDIS_PORT=16379' > "$SHOW_ROOT/.dev-state/ports.env"
cat > "$SHOW_ROOT/bin/docker" <<'DOCKER'
#!/usr/bin/env bash
case "$1" in
  inspect)
    if [ "${2:-}" = --format ]; then
      case "$3" in
        *State.Running*) printf 'true\n' ;;
        *com.docker.compose.project*) printf 'addp-infra|redis|%s\n' "${SHOW_ROOT:?}" ;;
        *) exit 1 ;;
      esac
    else
      exit 0
    fi
    ;;
  port) printf '0.0.0.0:26379\n' ;;
  *) exit 1 ;;
esac
DOCKER
cat > "$SHOW_ROOT/bin/redis-cli" <<'REDISCLI'
#!/usr/bin/env bash
case "${*: -1}" in ping) printf 'PONG\n' ;; *) printf '\n' ;; esac
REDISCLI
chmod +x "$SHOW_ROOT/bin/docker" "$SHOW_ROOT/bin/redis-cli"
show_output=$(SHOW_ROOT="$SHOW_ROOT" PATH="$SHOW_ROOT/bin:$PATH" bash "$SHOW_ROOT/scripts/infra/show-redis.sh" --help)
printf '%s\n' "$show_output" | grep -qx '  REDIS_PORT=26379'

printf '%s\n' 'ADDP Infra port state persistence and Redis source resolution OK'
