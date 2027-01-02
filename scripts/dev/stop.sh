#!/bin/bash

# 加载颜色定义
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/../.." && pwd)"
source "${SCRIPT_DIR}/../utils/colors.sh"

cd "${ROOT_DIR}"
source "${SCRIPT_DIR}/lifecycle-lock.sh"
source "${SCRIPT_DIR}/ports.sh"
backend_only=false
if [[ "${1:-}" == --backend-only ]]; then
  addp_validate_backend_reload "$@" || exit 2
  backend_only=true
  shift
fi
STOP_ALL=true
STOP_MODULES=()
for arg in "$@"; do
  case "$arg" in
    -h|--help)
      echo "用法: $0 [-all | -<模块名> ...]；无参数停止全部，指定模块只停止所属进程"
      exit 0 ;;
    -all) ;;
    -*)
      module="${arg#-}"
      found=false
      while read -r name variable preferred; do
        if [ "$(addp_dev_process_module "$name")" = "$module" ]; then
          found=true
          break
        fi
      done < <(addp_dev_port_specs)
      if [ "$found" != true ]; then
        echo "❌ 未知模块: $arg" >&2
        exit 1
      fi
      STOP_ALL=false
      [[ " ${STOP_MODULES[*]} " == *" $module "* ]] || STOP_MODULES+=("$module") ;;
    *) echo "❌ 未知参数: $arg" >&2; exit 1 ;;
  esac
done
if [ "$#" -gt 1 ] && [[ " $* " == *" -all "* ]]; then
  echo "❌ -all 不能与模块参数同时使用" >&2
  exit 1
fi

if addp_delegate_keepalive_operation stop "$@"; then
  exit "${ADDP_LIFECYCLE_DELEGATED_RESULT:-1}"
fi
addp_acquire_lifecycle_lock stop "$@"

# Commit the planned stop before any launchd/process/container stop action.
intent_args=(--all)
if [ "$STOP_ALL" = false ]; then intent_args=(--modules "${STOP_MODULES[@]}"); fi
(
  if [ -f .env ]; then set -a; source .env || exit 1; set +a; fi
  unset TRANSFER_CONTINUOUS_WORKER_SERVICE_CLIENT_SECRET
  python3 "$ROOT_DIR/scripts/utils/deployment-inventory.py" service-expectations --state planned_stopped "${intent_args[@]}"
) || { echo '无法发布计划停用，尚未停止服务；请修复部署意图目录后重试' >&2; exit 1; }

stop_process_selected() {
  if [[ "$backend_only" == true ]]; then
    [[ "$1" == "${STOP_MODULES[0]}" ]]
    return
  fi
  [ "$STOP_ALL" = true ] && return 0
  local module
  module=$(addp_dev_process_module "$1")
  [[ " ${STOP_MODULES[*]} " == *" $module "* ]]
}

if [ "$STOP_ALL" = true ]; then
  echo "🛑 停止 ADDP 开发环境"
else
  echo "🛑 局部停止 ADDP 模块: ${STOP_MODULES[*]}"
fi

# 卸载由 launchd KeepAlive 托管的当前工作区服务，避免进程被杀死后立即重启。
stop_workspace_launchd_jobs() {
  if [ "$(uname -s)" != "Darwin" ] || ! command -v launchctl >/dev/null 2>&1; then
    return 0
  fi

  local phase="$1" job_phase job_pid label
  local domain="gui/$(id -u)"
  local labels
  local cleanup_failed=false
  labels=$(launchctl list 2>/dev/null | awk '$3 ~ /^com\.addp\.codex\./ {print $1, $3}' || true)

  if [ -z "$labels" ]; then
    return 0
  fi

  while read -r job_pid label; do
    [ -n "$label" ] || continue

    local service_target="${domain}/${label}"
    local job_info
    job_info=$(launchctl print "$service_target" 2>/dev/null || true)

    case "$job_info" in
      *"$ROOT_DIR/"*) ;;
      *) continue ;;
    esac

    if [ "$STOP_ALL" = false ]; then
      local selected=false process_name module
      # launchd 的 ProgramArguments 保留正式产物路径；不能按作业 label 猜模块。
      for process_name in $(printf '%s\n' "$job_info" | sed -n 's|.*\.dev-bins/addp-\([a-z0-9-]*\).*|\1|p'); do
        stop_process_selected "$process_name" && selected=true
      done
      for module in "${STOP_MODULES[@]}"; do
        case "$job_info" in
          *"$ROOT_DIR/$module/frontend"$'\n'*|*"$ROOT_DIR/$module/frontend "*|*"$ROOT_DIR/$module/frontend\""*|*"$ROOT_DIR/$module/frontend") selected=true ;;
        esac
      done
      [ "$selected" = true ] || continue
    fi

    job_phase=modules
    case "$job_info" in
      *"$ROOT_DIR/.dev-bins/addp-system"$'\n'*|*"$ROOT_DIR/.dev-bins/addp-system "*|*"$ROOT_DIR/.dev-bins/addp-system") job_phase=system ;;
      *"$ROOT_DIR/.dev-bins/addp-meta-worker"$'\n'*|*"$ROOT_DIR/.dev-bins/addp-meta-worker "*|*"$ROOT_DIR/.dev-bins/addp-meta-worker")
        if [ "$drain_meta" = true ]; then job_phase=meta-worker; fi ;;
    esac
    [ "$phase" = "$job_phase" ] || continue

    # 无监听端口的 Worker 也可能只登记在 launchd，卸载前纳入排空等待。
    if [ "$phase" = meta-worker ]; then
      add_workspace_stop_pid "$job_pid"
    fi
    echo "  卸载 launchd 托管作业: $label"
    if launchctl bootout "$service_target" >/dev/null 2>&1; then
      continue
    fi

    # 作业可能在 list 和 bootout 之间自行退出；仅在仍存在时视为失败。
    if launchctl print "$service_target" >/dev/null 2>&1; then
      echo -e "${RED}  ✗ 无法卸载 launchd 托管作业: $label${NC}"
      cleanup_failed=true
    fi
  done <<< "$labels"

  if [ "$cleanup_failed" = true ]; then
    return 1
  fi
}

addp_dev_pid_owned_by_workspace() {
  local pid="$1" cwd
  cwd=$(lsof -nP -a -p "$pid" -d cwd -Fn 2>/dev/null | sed -n 's/^n//p' | head -n 1)
  case "$cwd" in
    "$ROOT_DIR"|"$ROOT_DIR"/*) return 0 ;;
  esac
  return 1
}

# PID 文件和残留监听者合并后，使用相同的分阶段停止流程。
add_workspace_stop_pid() {
  local pid="$1" known proc_cmd pidfile owner
  [[ "$pid" =~ ^[0-9]+$ ]] || return 0
  if ! addp_lifecycle_pid_is_owned "$pid"; then
    echo -e "${YELLOW}  ⚠️  跳过本次 keepalive 未托管的进程 (PID: $pid)${NC}"
    return 0
  fi
  for known in "${meta_pids[@]}" "${all_pids[@]}" "${system_pids[@]}"; do
    [ "$pid" != "$known" ] || return 0
  done
  proc_cmd=$(ps -p "$pid" -o command= 2>/dev/null) || return 0
  if ! addp_dev_pid_owned_by_workspace "$pid"; then
    echo -e "${YELLOW}  ⚠️  跳过其他工作区进程 (PID: $pid)${NC}"
    return 0
  fi
  if [ "$STOP_ALL" = false ]; then
    # PID 可能已被复用，不能因为所选模块的陈旧 PID 文件而停止其他受管模块。
    for pidfile in .dev-pids/*.pid; do
      [ -f "$pidfile" ] || continue
      stop_process_selected "$(basename "$pidfile" .pid)" && continue
      owner=$(cat "$pidfile" 2>/dev/null)
      [[ "$owner" =~ ^[0-9]+$ ]] || continue
      if [ "$pid" = "$owner" ] || addp_process_is_descendant_of "$pid" "$owner"; then
        echo -e "${YELLOW}  ⚠️  跳过未选择模块的进程 (PID: $pid)${NC}"
        return 0
      fi
    done
  fi
  stop_identity[$pid]=$(ps -p "$pid" -o lstart= -o command= 2>/dev/null) || return 0
  local binary=${proc_cmd#"$ROOT_DIR/"}
  binary=${binary#./}
  binary=${binary%% *}
  stop_grace[$pid]=$(stop_grace_seconds "$binary")
  case "$binary" in
    .dev-bins/addp-system) system_pids+=("$pid") ;;
    .dev-bins/addp-meta-worker)
      if [ "$drain_meta" = true ]; then meta_pids+=("$pid"); else all_pids+=("$pid"); fi ;;
    *) all_pids+=("$pid") ;;
  esac
  echo "  发现工作区进程 (PID: $pid): ${proc_cmd:0:100}"
}

collect_workspace_listeners() {
  local ports='' name variable preferred saved listener_pids pid raw status=0
  while read -r name variable preferred; do
    stop_process_selected "$name" || continue
    saved=$(addp_dev_saved_port "$variable")
    ports="${ports:+${ports},}${saved:-${!variable:-$preferred}}"
  done < <(addp_dev_port_specs)
  [ -n "$ports" ] || return 0
  raw=$(lsof -nP -a -iTCP:"$ports" -sTCP:LISTEN -Fp 2>&1) || status=$?
  if [ "$status" -ne 0 ] && { [ "$status" -ne 1 ] || [ -n "$raw" ]; }; then
    echo "❌ 无法查询所选模块的监听端口: $raw" >&2
    return 1
  fi
  listener_pids=$(printf '%s\n' "$raw" | sed -n 's/^p\([0-9][0-9]*\)$/\1/p' | sort -u)
  for pid in $listener_pids; do
    add_workspace_stop_pid "$pid"
  done
}

collect_selected_descendants() {
  [ "$STOP_ALL" = false ] || return 0
  local snapshot parent pid ppid pidfile index=0
  snapshot=$(ps -axo pid=,ppid=) || return 1
  # 前端 PID 是 npm 启动器；其监听进程和其他子进程均属于所选生命周期。
  local parents=()
  for pidfile in .dev-pids/*-frontend.pid; do
    [ -f "$pidfile" ] || continue
    stop_process_selected "$(basename "$pidfile" .pid)" || continue
    parent=$(cat "$pidfile" 2>/dev/null)
    [[ " ${all_pids[*]} " == *" $parent "* ]] || continue
    parents+=("$parent")
  done
  while [ "$index" -lt "${#parents[@]}" ]; do
    parent="${parents[$index]}"
    index=$((index + 1))
    while read -r pid ppid; do
      [ "$ppid" = "$parent" ] || continue
      [[ " ${parents[*]} " != *" $pid "* ]] || continue
      parents+=("$pid")
      add_workspace_stop_pid "$pid"
    done <<< "$snapshot"
  done
}

# Match the native Worker binaries, not a PID filename or a command argument.
# RunClaimLoop allows 20s for active work. Leave time for deregistration as
# in Compose, without extending the deadline for unrelated processes.
stop_grace_seconds() {
  case "$1" in
    .dev-bins/addp-meta-worker|.dev-bins/addp-quality-worker|.dev-bins/addp-security-worker|.dev-bins/addp-transfer-bounded-worker) echo 30 ;;
    .dev-bins/addp-transfer-continuous-worker) echo 10 ;;
    *) echo 5 ;;
  esac
}

stop_pid_group() {
  local label="$1" pid tick=0 failed=0
  local pending=() waiting=() identity
  shift
  [ "$#" -gt 0 ] || return 0
  echo -e "${YELLOW}停止 ${label}，等待优雅退出（常规 5 秒，持续 Worker 10 秒，有限任务 Worker 30 秒）...${NC}"
  for pid in "$@"; do
    identity=$(ps -p "$pid" -o lstart= -o command= 2>/dev/null) || continue
    if [[ -z "$identity" || "$identity" != "${stop_identity[$pid]}" ]]; then
      echo "等待期间进程身份已变化，拒绝停止 PID: $pid" >&2
      failed=1
      continue
    fi
    kill -TERM "$pid" 2>/dev/null || true
    pending+=("$pid")
  done
  while [ "${#pending[@]}" -gt 0 ]; do
    waiting=()
    for pid in "${pending[@]}"; do
      ps -p "$pid" >/dev/null 2>&1 || continue
      if (( tick < 2 * stop_grace[pid] )); then
        waiting+=("$pid")
        continue
      fi
      # A PID may have been reused while the original Worker was draining.
      if [[ -z "${stop_identity[$pid]}" || "$(ps -p "$pid" -o lstart= -o command= 2>/dev/null)" != "${stop_identity[$pid]}" ]] ||
         ! addp_lifecycle_pid_is_owned "$pid" || ! addp_dev_pid_owned_by_workspace "$pid"; then
        ps -p "$pid" >/dev/null 2>&1 || continue
        echo "进程身份或归属已变化，拒绝强制停止 PID: $pid" >&2
        failed=1
        continue
      fi
      echo -e "${YELLOW}  ⚠️  $label 超时（${stop_grace[$pid]} 秒），强制停止 PID: $pid${NC}"
      if ! kill -KILL "$pid" 2>/dev/null && ps -p "$pid" >/dev/null 2>&1; then
        echo "强制停止失败 PID: $pid" >&2
        failed=1
      fi
    done
    pending=("${waiting[@]}")
    [ "${#pending[@]}" -gt 0 ] || break
    sleep 0.5
    tick=$((tick + 1))
  done
  return "$failed"
}

stop_services_concurrent() {
  local meta_pids=() all_pids=() system_pids=() stop_identity=() stop_grace=() pidfile pid
  local cleanup_failed=false

  # Meta 在途扫描直接向 Manager 提交索引。只在共同停机时拆分阶段。
  local drain_meta=false
  if stop_process_selected meta-worker && stop_process_selected manager; then
    drain_meta=true
  fi

  # 先收集 PID，再卸载 launchd，避免卸载后丢失进程身份。
  if [ -d .dev-pids ]; then
    for pidfile in .dev-pids/*.pid; do
      [ -f "$pidfile" ] || continue
      stop_process_selected "$(basename "$pidfile" .pid)" || continue
      pid=$(cat "$pidfile" 2>/dev/null)
      add_workspace_stop_pid "$pid"
    done
  fi
  echo -e "${YELLOW}检查工作区残留监听者...${NC}"
  if [[ "$backend_only" == true ]]; then
    # Only the prechecked process may be targeted, never another same-worktree
    # listener that races to claim its port or a launchd wrapper.
    local backend="${STOP_MODULES[0]}"
    pid=$(cat ".dev-pids/$backend.pid") || return 1
    [[ "$(addp_lifecycle_process_command "$pid")" == "$ROOT_DIR/.dev-bins/addp-$backend" &&
       " ${all_pids[*]} ${system_pids[*]} " == *" $pid "* ]] || return 1
    [[ "$pid" == "${ADDP_RELOAD_PID:-}" && -n "${ADDP_RELOAD_START:-}" &&
       "$(addp_lifecycle_process_start_token "$pid")" == "$ADDP_RELOAD_START" ]] || return 1
    kill -TERM "$pid" || return 1
    local count=0
    while kill -0 "$pid" 2>/dev/null; do
      (( count < 50 )) || { echo "旧后端未退出，拒绝强制停止" >&2; return 1; }
      sleep 0.2
      count=$((count+1))
    done
    return 0
  fi
  collect_workspace_listeners || return 1
  collect_selected_descendants || return 1

  if [ "$drain_meta" = true ]; then
    stop_workspace_launchd_jobs meta-worker || return 1
    stop_pid_group "Meta 扫描 Worker" "${meta_pids[@]}" || return 1
  fi

  # 保留 System 的 HTTP 和鉴权能力，供其他实例完成注销。
  stop_workspace_launchd_jobs modules || cleanup_failed=true
  stop_pid_group "模块、Worker 和前端" "${all_pids[@]}" || return 1

  local name container labels timeout
  for container in supermap-workflow-engine jupyter-engine jupyter-launcher; do
    case "$container" in
      supermap-workflow-engine) name=supermap-workflow; timeout=5 ;;
      *) name=jupyter-api-server; timeout=30 ;;
    esac
    stop_process_selected "$name" || continue
    labels=$(docker inspect --format '{{index .Config.Labels "com.docker.compose.project"}}|{{index .Config.Labels "com.docker.compose.service"}}|{{index .Config.Labels "com.docker.compose.project.working_dir"}}' "$container" 2>/dev/null) || continue
    if [ "$labels" = "addp-runtimes|${container}|${ROOT_DIR}" ]; then
      if ! docker stop -t "$timeout" "$container" >/dev/null 2>&1 ||
         ! docker rm "$container" >/dev/null 2>&1; then
        echo -e "${RED}  ✗ Runtime 容器停止失败: $container${NC}"
        cleanup_failed=true
      fi
    fi
  done

  stop_workspace_launchd_jobs system || cleanup_failed=true
  stop_pid_group "System Backend" "${system_pids[@]}" || return 1

  echo -e "${YELLOW}等待端口释放...${NC}"
  sleep 2
  if [ "$cleanup_failed" = true ]; then
    echo -e "${RED}✗ 托管作业或 Runtime 容器未完全停止${NC}"
    return 1
  fi
  echo -e "${GREEN}✓ 清理完成${NC}"
}

# ============================================================
# 执行并发停止
# ============================================================
STOP_STATUS=0
stop_services_concurrent || STOP_STATUS=$?

# 清理 Vite 缓存（避免旧代码被缓存）
echo ""
echo -e "${YELLOW}清理前端缓存...${NC}"

while read -r name variable preferred; do
  case "$name" in *-frontend) ;; *) continue ;; esac
  stop_process_selected "$name" || continue
  frontend_dir="$ROOT_DIR/$(addp_dev_process_module "$name")/frontend"
  if [ -d "$frontend_dir" ] && addp_dev_check_vite_directory "$frontend_dir"; then
    rm -rf "$frontend_dir/node_modules/.vite" "$frontend_dir/.vite" 2>/dev/null || true
  fi
done < <(addp_dev_port_specs)
echo "✓ 已完成未占用前端的缓存清理"

# 保留开发二进制文件（加速重启）
# 如需清理二进制，请手动删除: rm -rf .dev-bins

# 清理 PID 文件
if [ "$STOP_STATUS" -eq 0 ] && [ -d ".dev-pids" ]; then
  for pidfile in .dev-pids/*.pid; do
    [ -f "$pidfile" ] || continue
    stop_process_selected "$(basename "$pidfile" .pid)" || continue
    if [ "${ADDP_LIFECYCLE_CLEANUP_OWNED_ONLY:-0}" = 1 ]; then
      pid=$(cat "$pidfile" 2>/dev/null || true)
      if ! addp_lifecycle_pid_is_owned "$pid"; then
        continue
      fi
    fi
    rm -f "$pidfile"
  done
  rmdir .dev-pids 2>/dev/null || true
  echo "✓ 所选 PID 文件已清理"
fi

echo ""
if [ "$STOP_STATUS" -ne 0 ]; then
  echo -e "${RED}========================================${NC}"
  echo -e "${RED}✗ 服务停止未完成，请先处理上述错误${NC}"
  echo -e "${RED}========================================${NC}"
  exit "$STOP_STATUS"
fi

echo -e "${GREEN}========================================${NC}"
echo -e "${GREEN}✓ 所选服务已停止并清理完成${NC}"
echo -e "${GREEN}========================================${NC}"
