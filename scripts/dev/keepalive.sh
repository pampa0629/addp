#!/bin/bash
# keepalive.sh - 在托管命令环境中前台保活 ADDP 开发服务
#
# 功能:
#   1. 调用现有 start.sh 或 restart.sh 启动开发服务
#   2. 以前台阻塞进程承载后台服务生命周期
#   3. 显式中断时调用 stop.sh 清理开发服务；宿主回收时保留服务
#
# 用法:
#   bash scripts/dev/keepalive.sh start [start.sh options]
#   bash scripts/dev/keepalive.sh restart [restart.sh options]
#
# 示例:
#   bash scripts/dev/keepalive.sh restart -orchestrator
#   bash scripts/dev/keepalive.sh start -system

set -euo pipefail

show_usage() {
  echo "用法: $0 {start|restart} [options]"
  echo ""
  echo "说明:"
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

# Keep the requested scope for EXIT cleanup. A local keepalive must only stop
# the modules it was asked to manage. An empty scope means start.sh's default
# full workspace startup and therefore maps to an explicit -all cleanup.
KEEPALIVE_STOP_ARGS=("$@")
if [ ${#KEEPALIVE_STOP_ARGS[@]} -eq 0 ]; then
  KEEPALIVE_STOP_ARGS=(-all)
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/../.." && pwd)"

source "${ROOT_DIR}/scripts/utils/node-runtime.sh"
addp_require_node_runtime || exit 1

cd "${ROOT_DIR}"

source "${SCRIPT_DIR}/lifecycle-lock.sh"
addp_acquire_lifecycle_lock keepalive "${MODE}" "$@"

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

cleanup_on_interrupt() {
  local exit_code=130
  trap - EXIT INT TERM
  echo ""
  echo "🛑 收到显式中断，停止本次托管范围: ${KEEPALIVE_STOP_ARGS[*]}"
  # The owner manifest is populated by start/restart before their inherited
  # lock is released.  Stop only processes created by this keepalive owner.
  # Pre-existing services remain untouched even when the requested scope is
  # broad, which prevents one session from tearing down another session's
  # healthy runtime.
  ADDP_LIFECYCLE_CLEANUP_OWNED_ONLY=1 \
    ADDP_LIFECYCLE_REQUEST_PROCESSING=1 \
    "${SCRIPT_DIR}/stop.sh" "${KEEPALIVE_STOP_ARGS[@]}" || true
  addp_release_lifecycle_lock || true
  exit "$exit_code"
}

preserve_on_exit() {
  local exit_code=$?
  trap - EXIT INT TERM
  echo ""
  echo "ℹ️ keepalive 退出，保留已托管服务；如需停止请显式执行 scripts/dev/stop.sh"
  addp_release_lifecycle_lock || true
  exit "$exit_code"
}

preserve_on_term() {
  trap - EXIT INT TERM
  echo ""
  echo "ℹ️ keepalive 收到宿主 TERM，保留已托管服务并释放生命周期锁"
  addp_release_lifecycle_lock || true
  exit 143
}

trap preserve_on_exit EXIT
trap cleanup_on_interrupt INT
trap preserve_on_term TERM

KEEPALIVE_FRONTEND_HEALTH_INTERVAL="${ADDP_CONSOLE_FRONTEND_HEALTH_INTERVAL:-30}"
if ! [[ "$KEEPALIVE_FRONTEND_HEALTH_INTERVAL" =~ ^[0-9]+$ ]] || [ "$KEEPALIVE_FRONTEND_HEALTH_INTERVAL" -lt 1 ]; then
  KEEPALIVE_FRONTEND_HEALTH_INTERVAL=30
fi
KEEPALIVE_FRONTEND_HEALTH_FAILURES=0
KEEPALIVE_FRONTEND_HEALTH_LAST=0
KEEPALIVE_FRONTEND_HEALTH_LOG="${ROOT_DIR}/.dev-state/console-frontend-health.log"
KEEPALIVE_FRONTEND_UNHEALTHY="${ROOT_DIR}/.dev-state/lifecycle-unhealthy"

check_console_frontend_health() {
  local now=$SECONDS output exit_code
  [ $((now - KEEPALIVE_FRONTEND_HEALTH_LAST)) -ge "$KEEPALIVE_FRONTEND_HEALTH_INTERVAL" ] || return 0
  KEEPALIVE_FRONTEND_HEALTH_LAST=$now
  output=$(bash "${SCRIPT_DIR}/console-frontend-health.sh" 2>&1) || exit_code=$?
  exit_code=${exit_code:-0}
  if [ "$exit_code" -eq 2 ]; then
    # Console is outside this keepalive scope. Do not turn a deliberately
    # scoped backend/runtime keepalive into an unhealthy lifecycle.
    return 0
  fi
  if [ "$exit_code" -eq 0 ]; then
    KEEPALIVE_FRONTEND_HEALTH_FAILURES=0
    rm -f "$KEEPALIVE_FRONTEND_UNHEALTHY"
    return 0
  fi

  KEEPALIVE_FRONTEND_HEALTH_FAILURES=$((KEEPALIVE_FRONTEND_HEALTH_FAILURES + 1))
  printf '%s failure=%s %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
    "$KEEPALIVE_FRONTEND_HEALTH_FAILURES" "$output" >> "$KEEPALIVE_FRONTEND_HEALTH_LOG"
  echo "⚠ Console 前端健康巡检失败，尝试仅补齐缺失前端 (连续 ${KEEPALIVE_FRONTEND_HEALTH_FAILURES} 次)" >&2
  # The inherited lifecycle lock makes this an in-owner repair. The dedicated
  # helper only starts missing Vite frontends and never touches backends.
  if "${SCRIPT_DIR}/repair-console-frontends.sh" >> "$KEEPALIVE_FRONTEND_HEALTH_LOG" 2>&1; then
    echo "✓ Console 前端缺口补齐请求已完成" >&2
  fi
  if [ "$KEEPALIVE_FRONTEND_HEALTH_FAILURES" -ge 3 ]; then
    printf '%s consecutive_failures=%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
      "$KEEPALIVE_FRONTEND_HEALTH_FAILURES" > "$KEEPALIVE_FRONTEND_UNHEALTHY"
    echo "✗ Console 前端连续巡检失败，已标记生命周期 unhealthy；健康后端保持运行" >&2
  fi
}

echo ""
echo "✅ ADDP 开发环境已启动，keepalive 正在前台保活。"
echo "   适用于 Codex 等命令结束后会回收后台进程的托管执行环境。"
echo "   按 Ctrl+C 退出并停止开发服务。"

while true; do
  addp_process_keepalive_requests
  check_console_frontend_health || true
  if [ "${ADDP_KEEPALIVE_STOP_REQUESTED:-0}" = 1 ]; then
    echo "ℹ️ 已完成显式 stop 请求，keepalive 退出并保留锁清理结果"
    exit 0
  fi
  sleep 1 &
  wait $!
done
