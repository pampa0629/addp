#!/usr/bin/env bash
# 本地开发端口的唯一解析入口；须在根 .env 加载和 Infra 就绪之后调用。

addp_dev_port_specs() {
  cat <<'EOF'
gateway GATEWAY_PORT 8000
gateway-published GATEWAY_PUBLISHED_PORT 8046
system SYSTEM_BACKEND_PORT 8180
manager MANAGER_BACKEND_PORT 8081
meta META_BACKEND_PORT 8082
transfer TRANSFER_BACKEND_PORT 8083
orchestrator ORCHESTRATOR_BACKEND_PORT 8084
develop DEVELOP_BACKEND_PORT 8185
service SERVICE_BACKEND_PORT 8086
copilot-backend COPILOT_BACKEND_PORT 8087
monitor MONITOR_BACKEND_PORT 8100
standard STANDARD_BACKEND_PORT 8110
model MODEL_BACKEND_PORT 8181
quality QUALITY_BACKEND_PORT 8182
security SECURITY_BACKEND_PORT 8194
asset ASSET_BACKEND_PORT 8183
portal PORTAL_BACKEND_PORT 8184
catalog CATALOG_BACKEND_PORT 8192
ontology ONTOLOGY_BACKEND_PORT 8195
workbench WORKBENCH_BACKEND_PORT 8193
agent-backend AGENT_BACKEND_PORT 8190
knowledge-backend KNOWLEDGE_BACKEND_PORT 8196
graph GRAPH_BACKEND_PORT 8186
inference INFERENCE_BACKEND_PORT 8191
console-frontend CONSOLE_FE_PORT 5170
system-frontend SYSTEM_FE_PORT 5173
manager-frontend MANAGER_FE_PORT 5174
meta-frontend META_FE_PORT 5175
transfer-frontend TRANSFER_FE_PORT 5176
orchestrator-frontend ORCHESTRATOR_FE_PORT 5177
develop-frontend DEVELOP_FE_PORT 5178
monitor-frontend MONITOR_FE_PORT 5179
service-frontend SERVICE_FE_PORT 5180
standard-frontend STANDARD_FE_PORT 5181
model-frontend MODEL_FE_PORT 5182
quality-frontend QUALITY_FE_PORT 5183
asset-frontend ASSET_FE_PORT 5184
portal-frontend PORTAL_FE_PORT 5185
agent-frontend AGENT_FE_PORT 5186
graph-frontend GRAPH_FE_PORT 5187
inference-frontend INFERENCE_FE_PORT 5188
catalog-frontend CATALOG_FE_PORT 5189
workbench-frontend WORKBENCH_FE_PORT 5190
security-frontend SECURITY_FE_PORT 5191
knowledge-frontend KNOWLEDGE_FE_PORT 5193
ontology-frontend ONTOLOGY_FE_PORT 5192
onemap-frontend ONEMAP_FE_PORT 5194
math-workflow-engine MATH_WORKFLOW_PORT 8089
jupyter-api-server JUPYTER_API_PORT 8097
spark-workflow-engine SPARK_WORKFLOW_PORT 8098
geopython-workflow-engine GEOPYTHON_WORKFLOW_PORT 8099
model3d-workflow-engine MODEL3D_WORKFLOW_PORT 8101
pointcloud-workflow-engine POINTCLOUD_WORKFLOW_PORT 8102
supermap-workflow SUPERMAP_WORKFLOW_PORT 8103
duckdb DUCKDB_RUNTIME_PORT 8104
document-workflow-engine DOCUMENT_WORKFLOW_PORT 8105
ai-workflow-engine AI_WORKFLOW_PORT 8106
raster-mosaic-runtime RASTER_MOSAIC_RUNTIME_PORT 8291
EOF
}

addp_dev_saved_port() {
  local variable="$1" state="${ROOT_DIR}/.dev-state/ports.env"
  [ -f "$state" ] || return 0
  sed -n "s/^${variable}=//p" "$state" | head -n 1
}

# 运行进程名称到领域模块的唯一映射，用于局部生命周期范围。
addp_dev_process_module() {
  case "$1" in
    quality-worker-[12]) echo quality ;;
    meta-worker-[12]) echo meta ;;
    transfer-bounded-worker|transfer-continuous-worker|transfer-bounded-worker-[12]|transfer-continuous-worker-[12]) echo transfer ;;
    jupyter-api-server) echo jupyter ;;
    raster-mosaic-runtime) echo manager ;;
    *-frontend) echo "${1%-frontend}" ;;
    *-worker) echo "${1%-worker}" ;;
    copilot-backend|agent-backend|knowledge-backend) echo "${1%-backend}" ;;
    *-workflow-engine) echo "${1%-engine}" ;;
    *) echo "$1" ;;
  esac
}

addp_dev_owned_listener() {
  local name="$1" port="$2" pidfile owner listener listeners
  pidfile="${ROOT_DIR}/.dev-pids/${name}.pid"
  case "$name" in
    gateway-published) pidfile="${ROOT_DIR}/.dev-pids/gateway.pid" ;;
    supermap-workflow|jupyter-api-server)
      local container="${name}-engine" labels mapping mode
      [ "$name" != jupyter-api-server ] || container=jupyter-engine
      labels=$(docker inspect --format '{{index .Config.Labels "com.docker.compose.project"}}|{{index .Config.Labels "com.docker.compose.service"}}|{{index .Config.Labels "com.docker.compose.project.working_dir"}}' "$container" 2>/dev/null) || return 1
      [ "$labels" = "addp-runtimes|${container}|${ROOT_DIR}" ] || return 1
      [ "$(docker inspect --format '{{.State.Running}}' "$container")" = true ] || return 1
      mode=$(docker inspect --format '{{.HostConfig.NetworkMode}}' "$container") || return 1
      if [ "$name" = jupyter-api-server ]; then
        [ "$(docker port "$container" 8097/tcp)" = "127.0.0.1:$port" ] || return 1
        return 0
      fi
      if [ "$mode" = host ]; then
        [ "${ADDP_ONLINE_HOSTED:-}" = 1 ] && [ "$(uname -s)" = Linux ] || return 1
        docker inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "$container" |
          awk -v port="$port" '$0 == "PORT=" port { correct_port=1 } $0 == "WORKFLOW_BIND_HOST=127.0.0.1" { loopback=1 } END { exit !(correct_port && loopback) }' || return 1
        owner=$(docker inspect --format '{{.State.Pid}}' "$container") || return 1
        [[ "$owner" =~ ^[0-9]+$ ]] && [ "$owner" -gt 1 ] || return 1
        listeners=$(sudo -n lsof -nP -t -iTCP:"$port" -sTCP:LISTEN 2>/dev/null) || return 1
      else
        mapping=$(docker port "$container" 2>/dev/null | awk -v port="$port" '$0 ~ ":" port "$" { found=1 } END { exit !found }') || return 1
        return 0
      fi
      ;;
  esac
  if [ -z "${owner:-}" ]; then
    [ -f "$pidfile" ] || return 1
    owner=$(cat "$pidfile")
    [[ "$owner" =~ ^[0-9]+$ ]] && kill -0 "$owner" 2>/dev/null || return 1
  fi
  if [ -z "${listeners:-}" ]; then
    listeners=$(lsof -nP -t -iTCP:"$port" -sTCP:LISTEN 2>/dev/null | sort -u)
  fi
  while read -r listener; do
    [ -n "$listener" ] || continue
    if [ "$listener" = "$owner" ] || addp_process_is_descendant_of "$listener" "$owner"; then
      return 0
    fi
  done <<< "$listeners"
  return 1
}

# --strictPort only protects one socket. All dev servers launched from the
# same frontend directory also share node_modules and Vite's optimizer cache.
addp_dev_check_vite_directory() {
  local directory="$1" owner="${2:-}" physical pids pid
  physical=$(cd "$directory" && pwd -P) || return 1
  # Keep only PIDs. Never write another process's command line to the logs.
  pids=$(
    set -o pipefail
    ps -A -ww -o pid=,command= | awk -v bin="$physical/node_modules/.bin/vite" '
      $1 ~ /^[0-9]+$/ && $2 ~ /(^|\/)node$/ {
        pid=$1
        sub(/^[[:space:]]*[0-9]+[[:space:]]+[^[:space:]]+[[:space:]]+/, "")
        if ($0 == bin || index($0, bin " ") == 1) print pid
      }'
  ) || { echo "无法核对 Vite 进程，保留 $physical" >&2; return 1; }
  for pid in $pids; do
    if [[ "$owner" =~ ^[1-9][0-9]+$ ]] && addp_process_is_descendant_of "$pid" "$owner"; then
      continue
    fi
    echo "$physical 已有 Vite PID ${pid}，拒绝重复启动或清理共享缓存，请先核对归属" >&2
    return 1
  done
  return 0
}

# A module restart must discover foreign servers before stopping any services.
addp_dev_check_restart_frontends() {
  local all="$1" name variable preferred module directory owner
  shift
  while read -r name variable preferred; do
    [[ "$name" == *-frontend ]] || continue
    module=$(addp_dev_process_module "$name")
    [[ "$all" == true || " $* " == *" $module "* ]] || continue
    directory="$ROOT_DIR/$module/frontend"
    [ -d "$directory" ] || continue
    owner=$(cat "$ROOT_DIR/.dev-pids/$name.pid" 2>/dev/null || true)
    addp_dev_check_vite_directory "$directory" "$owner" || return 1
  done < <(addp_dev_port_specs)
  return 0
}

addp_dev_port_busy() {
  lsof -nP -iTCP:"$1" -sTCP:LISTEN >/dev/null 2>&1
}

addp_dev_remove_owned_container() {
  local container="$1" labels
  docker inspect "$container" >/dev/null 2>&1 || return 0
  labels=$(docker inspect --format '{{index .Config.Labels "com.docker.compose.project"}}|{{index .Config.Labels "com.docker.compose.service"}}|{{index .Config.Labels "com.docker.compose.project.working_dir"}}' "$container" 2>/dev/null) || return 1
  if [ "$labels" != "addp-runtimes|${container}|${ROOT_DIR}" ]; then
    echo "✗ 容器名 ${container} 已存在，但不属于当前工作区" >&2
    return 1
  fi
  docker rm -f "$container" >/dev/null
}

addp_dev_resolve_ports() {
  local name variable preferred desired saved selected candidate state_tmp
  local allocated=' ' dev_keys=' ' state="${ROOT_DIR}/.dev-state/ports.env"
  mkdir -p "${ROOT_DIR}/.dev-state"
  state_tmp=$(mktemp "${ROOT_DIR}/.dev-state/ports.env.XXXXXX") || return 1
  while read -r name variable preferred; do
    desired="${!variable:-$preferred}"
    if ! [[ "$desired" =~ ^[0-9]+$ ]] || (( 10#$desired < 1 || 10#$desired > 65535 )); then
      echo "✗ ${variable} 不是有效 TCP 端口: ${desired}" >&2
      rm -f "$state_tmp"
      return 1
    fi
    selected="$desired"
    saved=$(addp_dev_saved_port "$variable")
    if [ "${ADDP_ONLINE_HOST:-0}" != 1 ] && [[ "$saved" =~ ^[0-9]+$ ]] && addp_dev_owned_listener "$name" "$saved"; then
      selected="$saved"
    elif addp_dev_owned_listener "$name" "$desired"; then
      selected="$desired"
    elif addp_dev_port_busy "$selected" || [[ "$allocated" == *" $selected "* ]]; then
      if [ "${ADDP_ONLINE_HOST:-0}" = 1 ]; then
        echo "✗ 专用 Runner 配置的 ${variable}=${selected} 已被占用" >&2
        rm -f "$state_tmp"
        return 1
      fi
      selected=''
      for ((candidate = preferred + 10000; candidate < preferred + 10100; candidate++)); do
        if ! addp_dev_port_busy "$candidate" && [[ "$allocated" != *" $candidate "* ]]; then
          selected="$candidate"
          break
        fi
      done
      if [ -z "$selected" ]; then
        echo "✗ ${variable} 找不到空闲宿主机端口" >&2
        rm -f "$state_tmp"
        return 1
      fi
    fi
    if [[ "$allocated" == *" $selected "* ]]; then
      echo "✗ 开发端口 ${selected} 被重复分配" >&2
      rm -f "$state_tmp"
      return 1
    fi
    allocated+="${selected} "
    printf -v "$variable" '%s' "$selected"
    export "$variable"
    dev_keys+="${variable} "
    printf '%s=%s\n' "$variable" "$selected" >> "$state_tmp" || { rm -f "$state_tmp"; return 1; }
    [ "$selected" = "$desired" ] || echo "  ${name} ${variable}: ${desired} → ${selected}"
  done < <(addp_dev_port_specs)
  # Infra has already saved its actual mappings, including optional scopes.
  # Keep them in file order without sourcing state or reusing stale dev values.
  if [ -f "$state" ]; then
    awk -F= -v dev="$dev_keys" '
      /^[A-Z][A-Z0-9_]*_PORT=[0-9]+$/ && $2 > 0 && $2 <= 65535 && !index(dev, " " $1 " ")
    ' "$state" >> "$state_tmp" || { rm -f "$state_tmp"; return 1; }
  fi
  mv "$state_tmp" "$state" || { rm -f "$state_tmp"; return 1; }
  export ADDP_DEV_PORTS_RESOLVED=1
  addp_dev_apply_endpoints
}

# Backend-only reloads must keep every existing proxy endpoint. The selected
# port is temporarily unbound, so normal dynamic port allocation is unsafe.
addp_dev_restore_port_map() {
  local name variable preferred saved
  while read -r name variable preferred; do
    saved=$(addp_dev_saved_port "$variable")
    if ! [[ "$saved" =~ ^[1-9][0-9]{0,4}$ && "$saved" -le 65535 ]]; then
      echo "无法复用开发端口 $variable" >&2
      return 1
    fi
    export "$variable=$saved"
  done < <(addp_dev_port_specs)
  addp_dev_apply_endpoints
}

addp_dev_load_saved_ports() {
  local name variable preferred saved
  while read -r name variable preferred; do
    saved=$(addp_dev_saved_port "$variable")
    if [[ "$saved" =~ ^[0-9]+$ ]] && addp_dev_owned_listener "$name" "$saved"; then
      printf -v "$variable" '%s' "$saved"
      export "$variable"
    fi
  done < <(addp_dev_port_specs)
  addp_dev_apply_endpoints
}

addp_dev_apply_endpoints() {
  local host="${SERVICE_HOST:-localhost}" name variable preferred origin port origin_url origins="${ALLOWED_ORIGINS:-}"
  export PUBLIC_API_URL="http://${host}:${GATEWAY_PORT:-8000}"
  export ADDP_PUBLISHED_SERVICE_ORIGIN="${ADDP_PUBLISHED_SERVICE_ORIGIN:-http://${host}:${GATEWAY_PUBLISHED_PORT:-8046}}"
  export CONSOLE_URL="http://${host}:${CONSOLE_FE_PORT:-5170}"
  export MONITOR_CONSOLE_BASE_URL="$CONSOLE_URL"
  export VITE_ADDP_GATEWAY_PORT="${GATEWAY_PORT:-8000}"
  export VITE_ADDP_CONSOLE_PORT="${CONSOLE_FE_PORT:-5170}"
  export VITE_ADDP_CONSOLE_ORIGIN="$CONSOLE_URL"
  export VITE_ADDP_SERVICE_BACKEND_PORT="${SERVICE_BACKEND_PORT:-8086}"
  for origin in localhost 127.0.0.1 "$host"; do
    while read -r name variable preferred; do
      case "$variable" in
        *_FE_PORT)
          port="${!variable:-$preferred}"
          origin_url="http://${origin}:${port}"
          [[ ",${origins}," == *",${origin_url},"* ]] || origins="${origins:+${origins},}${origin_url}"
          ;;
      esac
    done < <(addp_dev_port_specs)
  done
  export ALLOWED_ORIGINS="$origins"
  export VITE_ADDP_FRONTEND_PORTS
  VITE_ADDP_FRONTEND_PORTS=''
  export VITE_ADDP_BACKEND_PORTS
  VITE_ADDP_BACKEND_PORTS=''
  while read -r name variable preferred; do
    case "$variable" in
      *_FE_PORT) VITE_ADDP_FRONTEND_PORTS="${VITE_ADDP_FRONTEND_PORTS}${VITE_ADDP_FRONTEND_PORTS:+,}${name%-frontend}:${!variable:-$preferred}" ;;
      *_BACKEND_PORT) VITE_ADDP_BACKEND_PORTS="${VITE_ADDP_BACKEND_PORTS}${VITE_ADDP_BACKEND_PORTS:+,}${name%-backend}:${!variable:-$preferred}" ;;
    esac
  done < <(addp_dev_port_specs)
}
