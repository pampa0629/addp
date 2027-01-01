#!/usr/bin/env bash
# Repair only missing manifest frontends. This script never stops a process.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/../.." && pwd)"
FRONTEND_BIND_HOST="${FRONTEND_BIND_HOST:-127.0.0.1}"
FRONTEND_HEALTH_HOST="${FRONTEND_HEALTH_HOST:-127.0.0.1}"
MAX_WAIT="${ADDP_FRONTEND_REPAIR_TIMEOUT:-30}"

show_usage() {
  echo "用法: $0 [--help]"
  echo "说明: 只补起 manifest 中缺失且未被占用的前端，不停止现有进程。"
}

if [[ "${BASH_SOURCE[0]}" == "$0" && "$#" -gt 0 ]]; then
  case "$1" in
    -h|--help)
      show_usage
      exit 0
      ;;
    *)
      echo "未知参数: $1" >&2
      show_usage >&2
      exit 2
      ;;
  esac
fi

source "${SCRIPT_DIR}/node-dependencies.sh"
source "${SCRIPT_DIR}/ports.sh"
if [ -f "${ROOT_DIR}/.dev-state/ports.env" ]; then
  # Keep repaired Vite processes on the same dynamically allocated frontend
  # ports as Console.  The state file contains shell assignments, so export
  # them before deriving the proxy map used by createModuleFrontendProxies().
  set -a
  # shellcheck disable=SC1091
  source "${ROOT_DIR}/.dev-state/ports.env"
  set +a
  addp_dev_apply_endpoints
fi

check_url() {
  curl -fsS --connect-timeout 2 --max-time 2 "$1" >/dev/null 2>&1
}

port_listeners() {
  lsof -nP -t -iTCP:"$1" -sTCP:LISTEN 2>/dev/null || true
}

start_one() {
  local name="$1" port="$2" directory="$3" route="$4"
  shift 4
  local pidfile="${ROOT_DIR}/.dev-pids/${name}-frontend.pid" pid listeners count=0
  local root_url="http://${FRONTEND_HEALTH_HOST}:${port}/"
  local route_url="${root_url}module-ui/${route}/"
  if [ "$#" -eq 0 ] && check_url "$root_url" && { [ -z "$route" ] || check_url "$route_url"; }; then
    return 0
  fi
  if [ -f "$pidfile" ]; then
    pid=$(cat "$pidfile" 2>/dev/null || true)
    if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
      echo "${name}: existing PID ${pid} is alive but not ready" >&2
      return 1
    fi
  fi
  listeners=$(port_listeners "$port")
  if [ -n "$listeners" ]; then
    echo "${name}: port ${port} is occupied by unmanaged PID(s): ${listeners}" >&2
    return 1
  fi
  addp_dev_check_vite_directory "$ROOT_DIR/$directory" || return 1
  if [ ! -x "${ROOT_DIR}/${directory}/node_modules/.bin/vite" ]; then
    addp_install_node_dependencies "${ROOT_DIR}/${directory}"
  fi
  mkdir -p "${ROOT_DIR}/.dev-pids" "${ROOT_DIR}/logs"
  (
    cd "${ROOT_DIR}/${directory}"
    addp_clear_node_service_credentials || exit 1
    exec nohup npm run dev -- --host "$FRONTEND_BIND_HOST" --port "$port" --strictPort "$@" \
      < /dev/null > "${ROOT_DIR}/logs/${name}-frontend.log" 2>&1
  ) &
  pid=$!
  echo "$pid" > "$pidfile"
  while [ "$count" -lt "$MAX_WAIT" ]; do
    if check_url "$root_url" && { [ -z "$route" ] || check_url "$route_url"; }; then
      echo "${name}: repaired PID ${pid}"
      return 0
    fi
    sleep 1
    count=$((count + 1))
  done
  echo "${name}: repair timed out (PID ${pid})" >&2
  return 1
}

# restart.sh reuses the port map and launcher under the lifecycle lock.
if [[ "${BASH_SOURCE[0]}" != "$0" ]]; then
  return 0
fi

failures=()
while IFS=$'\t' read -r name port_env directory route; do
  [ -n "$name" ] || continue
  [[ " ${ADDP_STOPPED_FRONTENDS:-} " == *" $name "* ]] && continue
  port="${!port_env:-}"
  if ! [[ "$port" =~ ^[0-9]+$ ]]; then
    echo "${name}: ${port_env} is not a valid port" >&2
    failures+=("${name}:invalid-port")
    continue
  fi
  if ! start_one "$name" "$port" "$directory" "$route"; then
    failures+=("${name}:${port}")
  fi
done < <(python3 "${SCRIPT_DIR}/module-manifest.py" --repository "${ROOT_DIR}" --repair-shell)

if [ "${#failures[@]}" -gt 0 ]; then
  printf 'repair-failed %s\n' "${failures[@]}" >&2
  exit 1
fi
echo 'repair-ok'
