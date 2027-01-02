#!/bin/bash
# keepalive.sh - 在托管命令环境中保活 ADDP 开发服务
#
# 功能:
#   1. 调用现有 start.sh 或 restart.sh 启动开发服务
#   2. 由唯一持锁进程承载后台服务生命周期
#   3. 命令会话退出时保留开发服务；显式 stop.sh 请求负责清理
#
# 用法:
#   bash scripts/dev/keepalive.sh [--detach] start [start.sh options]
#   bash scripts/dev/keepalive.sh [--detach] restart [restart.sh options]
#
# 示例:
#   bash scripts/dev/keepalive.sh restart -orchestrator
#   bash scripts/dev/keepalive.sh start -system

set -euo pipefail

show_usage() {
  echo "用法: $0 [--detach] {start|restart} [options]"
  echo ""
  echo "说明:"
  echo "  --detach   独立会话保活，等待初始启动完成后返回，退出调用窗口不停止服务"
  echo "  start      调用 scripts/dev/start.sh 后前台保活"
  echo "  restart    调用 scripts/dev/restart.sh 后前台保活"
  echo ""
  echo "示例:"
  echo "  $0 restart -orchestrator"
  echo "  $0 restart -all"
  echo "  $0 start -system"
}

if [ $# -lt 1 ]; then
  show_usage
  exit 1
fi

MODE="$1"
shift

# Record the initial scope for diagnostics. Only explicit full stops end the loop.
ADDP_KEEPALIVE_STOP_REQUESTED=0
ADDP_STOPPED_FRONTENDS=''
KEEPALIVE_STOP_ARGS=("$@")
if [ ${#KEEPALIVE_STOP_ARGS[@]} -eq 0 ]; then
  KEEPALIVE_STOP_ARGS=(-all)
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/../.." && pwd)"

if [ "$MODE" = --detach ]; then
  case "${1:-}" in
    start|restart) ;;
    -h|--help) show_usage; exit 0 ;;
    *) show_usage >&2; exit 2 ;;
  esac
  for arg in "$@"; do
    case "$arg" in -h|--help) show_usage; exit 0 ;; esac
  done
  exec python3 "$SCRIPT_DIR/keepalive-session.py" "$@"
fi

session_id="${ADDP_KEEPALIVE_SESSION_ID:-}"
unset ADDP_KEEPALIVE_SESSION_ID
source "${ROOT_DIR}/scripts/utils/node-runtime.sh"
addp_require_node_runtime || exit 1

cd "${ROOT_DIR}"

source "${SCRIPT_DIR}/lifecycle-lock.sh"
addp_acquire_lifecycle_lock keepalive "${MODE}" "$@"

KEEPALIVE_EXIT_LOG="${ROOT_DIR}/.dev-state/keepalive-exit.log"
record_keepalive_exit() {
  local reason="$1" exit_code="$2"
  mkdir -p "${ROOT_DIR}/.dev-state" 2>/dev/null || return 0
  {
    printf 'timestamp=%s\n' "$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
    printf 'reason=%s\n' "$reason"
    printf 'exit_code=%s\n' "$exit_code"
    printf 'pid=%s\n' "$$"
    printf 'mode=%s\n' "$MODE"
    printf 'scope=%s\n' "${KEEPALIVE_STOP_ARGS[*]}"
    printf '\n'
  } >>"${KEEPALIVE_EXIT_LOG}" 2>/dev/null || true
}

preserve_on_interrupt() {
  local exit_code=130
  trap - EXIT INT TERM
  record_keepalive_exit signal-int "$exit_code"
  echo ""
  echo "ℹ️ keepalive 收到 SIGINT，保留已托管服务并释放生命周期锁"
  addp_release_lifecycle_lock || true
  exit "$exit_code"
}

preserve_on_exit() {
  local exit_code=$?
  trap - EXIT INT TERM
  record_keepalive_exit "${ADDP_KEEPALIVE_EXIT_REASON:-normal-exit}" "$exit_code"
  echo ""
  echo "ℹ️ keepalive 退出，保留已托管服务；如需停止请显式执行 scripts/dev/stop.sh"
  addp_release_lifecycle_lock || true
  exit "$exit_code"
}

preserve_on_term() {
  trap - EXIT INT TERM
  record_keepalive_exit signal-term 143
  echo ""
  echo "ℹ️ keepalive 收到宿主 TERM，保留已托管服务并释放生命周期锁"
  addp_release_lifecycle_lock || true
  exit 143
}

trap preserve_on_exit EXIT
trap preserve_on_interrupt INT
trap preserve_on_term TERM

case "${MODE}" in
  -h|--help)
    show_usage
    exit 0
    ;;
  start)
    "${SCRIPT_DIR}/start.sh" "$@"
    ;;
  restart)
    "${SCRIPT_DIR}/restart.sh" "$@"
    ;;
  *)
    echo "❌ 未知模式: ${MODE}"
    echo ""
    show_usage
    exit 1
    ;;
esac

last_frontend_reconcile=0
reconcile_missing_frontends() {
  local now missing_log="${ROOT_DIR}/logs/frontend-readiness.log"
  now=${SECONDS}
  [ $((now - last_frontend_reconcile)) -ge 30 ] || return 0
  last_frontend_reconcile=$now
  if python3 "${SCRIPT_DIR}/frontend-readiness.py" --repository "${ROOT_DIR}" --routes \
      --host "${FRONTEND_HEALTH_HOST:-127.0.0.1}" >/dev/null 2>>"${missing_log}"; then
    return 0
  fi
  echo "⚠️ 检测到模块前端缺失，仅补起缺失前端；不停止健康后端" >&2
  # The repair helper reads the same manifest and only starts missing Vite
  # frontends. It never invokes stop.sh or restarts a healthy listener.
  if ! ADDP_STOPPED_FRONTENDS="$ADDP_STOPPED_FRONTENDS" ADDP_LIFECYCLE_REQUEST_PROCESSING=1 "${SCRIPT_DIR}/repair-frontends.sh" \
      >>"${missing_log}" 2>&1; then
    echo "⚠️ 前端定向补起未完成，详见 ${missing_log}" >&2
  fi
}

echo ""
if [ -n "$session_id" ]; then
  # Only this owner can acknowledge its launch, after start/restart succeeds.
  printf '%s\n' "$session_id" > "$ADDP_LIFECYCLE_LOCK_DIR/session-ready"
fi
echo "✅ ADDP 开发环境已启动，keepalive 正在保活。"
echo "   适用于 Codex 等命令结束后会回收后台进程的托管执行环境。"
echo "   按 Ctrl+C 退出托管命令并保留服务；停止服务请显式执行 scripts/dev/stop.sh。"

while true; do
  addp_process_keepalive_requests
  if [ "${ADDP_KEEPALIVE_STOP_REQUESTED:-0}" = 1 ]; then
    ADDP_KEEPALIVE_EXIT_REASON=explicit-stop-request
    echo "ℹ️ 已完成显式 stop 请求，keepalive 退出并保留锁清理结果"
    exit 0
  fi
  reconcile_missing_frontends
  sleep 1 &
  wait $!
done
