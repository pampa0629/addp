#!/bin/bash
set -e

restart_started_at=$(date +%s)

# 使用说明
show_usage() {
  echo "用法: $0 [-all] [-system] [-manager] [-meta] [-transfer] [-orchestrator] [-develop] [-service] [-monitor] [-gateway] [-model] [-quality] [-security] [-asset] [-catalog] [-knowledge] [-ontology] [-workbench] [-portal] [-inference] [-geopython-workflow] [-math-workflow] [-model3d-workflow] [-pointcloud-workflow] [-document-workflow] [-ai-workflow] [-supermap-workflow] [-copilot] [-agent] [-spark-workflow] [-jupyter] [-duckdb]"
  echo ""
  echo "选项:"
  echo "  --retire-frontend <key> <旧端口> <旧PID> <旧PGID>  仅退出已核实归属的空闲旧 Vite"
  echo "  --backend <system|asset>  仅换载已运行、库版本一致的单个后端"
  echo "  --frontend <key>  仅重载一个清单前端，例如 --frontend manager，不与其他参数混用"
  echo "  无参数        等同 -all，同步文档并按完整构建指纹增量编译"
  echo "  -all         重启所有模块，按构建输入变化增量编译 Go 和容器运行时"
  echo "  -system      重启并按需编译 System 模块"
  echo "  -manager     重启并按需编译 Manager 模块"
  echo "  -meta        重启并按需编译 Meta 模块"
  echo "  -transfer    重启并按需编译 Transfer 模块"
  echo "  -orchestrator 重启并按需编译 Orchestrator 模块"
  echo "  -develop     重启并按需编译 Develop 模块"
  echo "  -service     重启并按需编译 Service 模块"
  echo "  -monitor     重启并按需编译 Monitor 模块"
  echo "  -gateway     重启并按需编译 Gateway 模块"
  echo "  -standard    重启并按需编译 Standard 模块"
  echo "  -model       重启并按需编译 Model 模块"
  echo "  -quality     重启并按需编译 Quality 模块"
  echo "  -security    重启并按需编译 Security 模块"
  echo "  -asset       重启并按需编译 Asset 模块"
  echo "  -catalog     重启并按需编译 Catalog 模块"
  echo "  -knowledge   Knowledge 知识库前端及已启用的后端（公共依赖 System、Meta、Gateway、Console）"
  echo "  -ontology    重启并按需编译 Ontology 模块"
  echo "  -workbench   重启并按需编译 Workbench 模块"
  echo "  -portal      重启并按需编译 Portal 模块"
  echo "  -graph       重启并按需编译 Graph 模块"
  echo "  -inference   重启并按需编译 Inference 模块"
  echo "  -geopython-workflow   重启 GeoPython Workflow (Python 服务)"
  echo "  -math-workflow     重启 Math Workflow Engine (Python 服务)"
  echo "  -model3d-workflow  重启 Model3D Workflow Engine (Python 服务)"
  echo "  -pointcloud-workflow 重启 PointCloud Workflow Engine (原生 Python/PDAL runtime)"
  echo "  -document-workflow 重启 Document Workflow Engine (原生 Python/LibreOffice runtime)"
  echo "  -ai-workflow       重启 AI Workflow Engine (需配置独立服务身份)"
  echo "  -supermap-workflow 重启 SuperMap Workflow Engine (C++ Docker runtime，需先构建基础镜像)"
  echo "  -copilot     重启 Copilot Backend (Python 服务)"
  echo "  -agent       重启 Agent Backend (Python 服务)"
  echo "  -spark-workflow 重启 Spark 工作流 Engine (原生 Python/JDK runtime)"
  echo "  -jupyter     重启 Jupyter Engine (Python 服务)"
  echo "  -duckdb      按需编译并重启 DuckDB Federated Query Runtime"
  echo ""
  echo "增量构建说明:"
  echo "  - 所有 Go 服务统一校验源码、共享依赖、工具链和编译参数"
  echo "  - 构建输入未变化时复用产物，变化或产物缺失时重新编译"
  echo "  - 无参数与 -all 均重新生成全部 Swagger，再校验构建指纹"
  echo "  - 指定模块时只重启所选模块，保留其他模块和运行中的公共依赖"
  echo "  - 支持多个模块参数；-all 不能与模块参数混用"
  echo ""
  echo "注意:"
  echo "  - GeoPython Workflow、Math Workflow Engine、Spark 工作流 Engine、PointCloud Workflow Engine、SuperMap Workflow Engine、Jupyter Engine、Copilot 和 Agent 支持局部重启"
  echo "  - 本机单独重启运行中的 System 时，先检查核心 Infra 并预构建，再停止换载"
  echo ""
  echo "示例:"
  echo "  $0                    # 同步文档 + 增量编译 + 重启"
  echo "  $0 -system -meta      # 重启并按需编译 system 和 meta"
  echo "  $0 -geopython-workflow         # 仅重启 GeoPython Workflow"
  echo "  $0 -all               # 重启并按需编译所有模块 (完整)"
  exit 1
}

echo "🔄 重启 ADDP 开发环境"
echo ""

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/../.." && pwd)"

source "${ROOT_DIR}/scripts/utils/node-runtime.sh"
addp_require_node_runtime || exit 1

cd "${ROOT_DIR}"
source "${SCRIPT_DIR}/lifecycle-lock.sh"
# Validate before serialization: keepalive stores one argument per line.
for arg in "$@"; do
  if [[ "$arg" == --backend* ]]; then
    if [[ $# != 2 || "$1" != --backend || ( "$2" != system && "$2" != asset ) ]]; then
      echo "用法: $0 --backend <system|asset>" >&2
      exit 2
    fi
  fi
  if [[ "$arg" == --frontend* || "$arg" == --retire-frontend* ]]; then
    if [[ "$1" == --retire-frontend ]]; then
      if [[ $# != 5 || ! "$2" =~ ^[a-z][a-z0-9-]*$ || ! "$3" =~ ^[1-9][0-9]{0,4}$ ||
            "$3" -gt 65535 || ! "$4" =~ ^[1-9][0-9]+$ || ! "$5" =~ ^[1-9][0-9]+$ ]]; then
        echo "用法: $0 --retire-frontend <key> <port> <pid> <pgid>" >&2
        exit 2
      fi
    elif [[ "$#" != 2 || "$1" != --frontend || ! "$2" =~ ^[a-z][a-z0-9-]*$ ]]; then
      echo "用法: $0 --frontend <key>" >&2
      exit 2
    fi
    rows=$(python3 "${SCRIPT_DIR}/module-manifest.py" --repository "$ROOT_DIR" --repair-shell)
    frontend_row=$(awk -F '\t' -v key="$2" '$1 == key' <<< "$rows")
    if [ -z "$frontend_row" ]; then
      echo "未知前端: $2" >&2
      exit 2
    fi
  fi
done
if addp_delegate_keepalive_operation restart "$@"; then
  exit "${ADDP_LIFECYCLE_DELEGATED_RESULT:-1}"
fi
addp_acquire_lifecycle_lock restart "$@"

if [[ "${1:-}" == --frontend || "${1:-}" == --retire-frontend ]]; then
  # No module stop/start, deployment intent, build or Infra discovery.
  source "${SCRIPT_DIR}/repair-frontends.sh"
  source "${SCRIPT_DIR}/restart-frontend.sh"
  IFS=$'\t' read -r name port_env directory route <<< "$frontend_row"
  if [[ "$1" == --retire-frontend ]]; then
    addp_retire_frontend "$name" "$port_env" "$directory" "$route" "$3" "$4" "$5"
  else
    addp_restart_frontend "$name" "$port_env" "$directory" "$route"
  fi
  exit 0
fi

# 加载 .env 配置
if [ -f ".env" ]; then
    set -a
    source .env
    set +a
fi
source "${SCRIPT_DIR}/worker-units.sh"
addp_check_native_cdc_secret_source || exit 1
addp_clear_fixture_inputs || exit 1
source "${ROOT_DIR}/scripts/infra/ports.sh"
core_ports_ready=false
if addp_infra_ready core; then
    ADDP_INFRA_PORT_SCOPE=core addp_infra_read_actual_ports || exit 1
    core_ports_ready=true
fi
source "${SCRIPT_DIR}/ports.sh"
if [[ "${1:-}" == --backend ]]; then
    addp_dev_restore_port_map || exit 1
elif [ "${ADDP_ONLINE_HOST:-0}" != 1 ]; then
    addp_dev_load_saved_ports
fi
export MODEL3D_WORKFLOW_PORT="${MODEL3D_WORKFLOW_PORT:-8101}"
export POINTCLOUD_WORKFLOW_PORT="${POINTCLOUD_WORKFLOW_PORT:-8102}"
export DOCUMENT_WORKFLOW_PORT="${DOCUMENT_WORKFLOW_PORT:-8105}"
export AI_WORKFLOW_PORT="${AI_WORKFLOW_PORT:-8106}"
export SUPERMAP_WORKFLOW_PORT="${SUPERMAP_WORKFLOW_PORT:-8103}"

# 自动生成服务 URL（与 start.sh 保持一致）
generate_service_urls() {
    local services=(system manager meta transfer orchestrator develop service copilot monitor standard model quality security asset ontology catalog workbench portal agent inference)
    for svc in "${services[@]}"; do
        local port_var="$(echo ${svc} | tr '[:lower:]' '[:upper:]')_BACKEND_PORT"
        local url_var="$(echo ${svc} | tr '[:lower:]' '[:upper:]')_SERVICE_URL"
        local port_val="${!port_var}"
        if [ -n "$port_val" ]; then
            export ${url_var}="http://${SERVICE_HOST}:${port_val}"
        fi
    done
    [ -n "$MEILISEARCH_PORT" ] && export MEILISEARCH_URL="http://${SERVICE_HOST}:${MEILISEARCH_PORT}"
}

generate_service_urls

SWAGGER_MODULES=(system manager meta transfer orchestrator develop service monitor standard model quality security asset ontology catalog workbench portal graph inference)

is_swagger_module() {
  local module="$1"
  [[ " ${SWAGGER_MODULES[*]} " == *" $module "* ]]
}

# Only preparation and documentation commands run without service credentials.
# The stop and start entries retain the caller's environment.
run_python_preparation() (
  addp_prepare_python_environment || exit 1
  "$@"
)

run_swagger_generate() {
  local target="$*"
  local started=$SECONDS
  if run_python_preparation bash "${SCRIPT_DIR}/../swagger/gen-swagger.sh" "$@"; then
    echo "⏱ Swagger 生成耗时: $((SECONDS - started)) 秒"
    return 0
  fi

  echo "❌ [$target] Swagger 文档生成失败，已中断重启"
  return 1
}

run_swagger_coverage_check() {
  run_python_preparation bash "${SCRIPT_DIR}/../swagger/check-route-coverage.sh" "$@"
}

# 保留队列中的原始选择，以下仅复用对应模块的 Swagger 和环境预检。
backend_only=false
if [[ "${1:-}" == --backend ]]; then
  if [[ "${ADDP_ONLINE_HOST:-0}" == 1 || "${ADDP_ONLINE_HOSTED:-0}" == 1 ]]; then
    echo "--backend 仅用于本机开发环境" >&2
    exit 2
  fi
  backend_only=true
  set -- "-$2"
fi

# 解析参数
RESTART_ALL=false
RESTART_MODULES=()
[ $# -eq 0 ] && RESTART_ALL=true

for arg in "$@"; do
  case $arg in
    -h|--help)
      show_usage
      ;;
    -all)
      RESTART_ALL=true
      ;;
    -system|-manager|-meta|-transfer|-orchestrator|-develop|-service|-monitor|-gateway|-standard|-model|-quality|-security|-asset|-knowledge|-ontology|-catalog|-workbench|-portal|-graph|-inference|-geopython-workflow|-math-workflow|-model3d-workflow|-pointcloud-workflow|-document-workflow|-ai-workflow|-supermap-workflow|-copilot|-agent|-spark-workflow|-jupyter|-duckdb)
      module="${arg#-}"  # 移除前导的 -
      [[ " ${RESTART_MODULES[*]} " == *" $module "* ]] || RESTART_MODULES+=("$module")
      ;;
    *)
      echo "❌ 未知参数: $arg"
      show_usage
      ;;
  esac
done

if [ "$RESTART_ALL" = true ] && [ ${#RESTART_MODULES[@]} -gt 0 ]; then
  echo "❌ -all 不能与模块参数同时使用" >&2
  exit 1
fi

if [[ "$backend_only" == false ]]; then
  addp_dev_check_restart_frontends "$RESTART_ALL" "${RESTART_MODULES[@]}" || exit 1
fi

# 停止任何服务之前核对可选运行时的身份配置。
addp_select_knowledge_backend "$RESTART_ALL" "${RESTART_MODULES[@]}" >/dev/null || exit 1
addp_select_ai_workflow "$RESTART_ALL" "${RESTART_MODULES[@]}" >/dev/null || exit 1

if [ "${ADDP_ONLINE_HOSTED:-0}" != 1 ] && addp_selects_transfer_workers "$RESTART_ALL" "${RESTART_MODULES[@]}"; then
  python3 "${SCRIPT_DIR}/process-metrics-launch.py" --check-native-cdc-secret "$ROOT_DIR" || exit 1
fi

if [[ "${ADDP_ONLINE_HOST:-0}" != 1 ]]; then
  source "${SCRIPT_DIR}/platform-database.sh"
  addp_dev_select_database || exit 1
  database_scope=scoped
  if [[ "$RESTART_ALL" == true ]]; then database_scope=all; fi
  if [[ "$backend_only" == true ]]; then database_scope=exact; fi
  addp_require_dev_database_runtime "$database_scope" "${RESTART_MODULES[@]}" || exit 1
fi

echo "📦 构建计划: 同步 Swagger，按完整构建指纹复用或编译产物"
echo ""

# 全量先停止；局部在所选 Go 模块的 Swagger 检查通过后停止。
if [[ "${ADDP_OBSERVABILITY_METRICS_ENABLED:-false}" == true && -n "${ADDP_DEV_PROCESS_METRICS_PLAN:-}" ]]; then
  python3 "${ROOT_DIR}/scripts/infra/generate-metrics-config.py" --check-budget || exit 1
fi
for family in quality-worker meta-worker transfer-bounded-worker transfer-continuous-worker; do
  addp_worker_units "$family" >/dev/null || exit 1
done

# Python OpenAPI 导入需要的依赖只在停止后准备；与 start 复用同一函数。
STOP_ARGS=()
if [ "$RESTART_ALL" = true ]; then
  "${SCRIPT_DIR}/stop.sh" || exit 1
else
  for module in "${RESTART_MODULES[@]}"; do
    STOP_ARGS+=("-$module")
  done
fi

# 2. Swagger 是 Go 构建输入，先生成，再由 start.sh 统一校验产物指纹。
if [ "$RESTART_ALL" = true ]; then
  for module in agent copilot knowledge; do
    run_python_preparation addp_prepare_python_backend "$ROOT_DIR" "$module"
  done
  echo "📄 重新生成所有模块 Swagger 文档..."
  run_swagger_generate all
  echo "🔎 校验所有模块 Swagger 路由覆盖..."
  run_swagger_coverage_check all
elif [ ${#RESTART_MODULES[@]} -gt 0 ]; then
  SWAGGER_TARGETS=()
  for module in "${RESTART_MODULES[@]}"; do
    if is_swagger_module "$module" && [[ " ${SWAGGER_TARGETS[*]} " != *" $module "* ]]; then
      SWAGGER_TARGETS+=("$module")
    fi
  done
  if [ ${#SWAGGER_TARGETS[@]} -gt 0 ]; then
    run_swagger_generate "${SWAGGER_TARGETS[@]}"
    run_swagger_coverage_check "${SWAGGER_TARGETS[@]}"
  fi
fi
stop_selected_modules() {
  if ! "${SCRIPT_DIR}/stop.sh" "${STOP_ARGS[@]}"; then
    echo "❌ 停止所选模块失败，已中断重启" >&2
    return 1
  fi
}

# 在生命周期锁内准备候选文件。子 shell 的退出清理不覆盖外层锁的 trap。
stop_with_backend_preflight() (
  local module="$1" pid="$2" port_var port token name src target binary stage
  export PROJECT_ROOT="$ROOT_DIR"
  source "${SCRIPT_DIR}/build-identity.sh"
  addp_dev_go_environment
  port_var="$(echo "$module" | tr '[:lower:]' '[:upper:]')_BACKEND_PORT"
  port=$(addp_dev_saved_port "$port_var")
  token=$(addp_lifecycle_process_start_token "$pid")
  if [[ "$core_ports_ready" != true || -z "$token" || ! "$port" =~ ^[1-9][0-9]{0,4}$ ||
        "$port" != "${!port_var:-}" ]] || ! addp_dev_owned_listener "$module" "$port"; then
    echo "❌ 核心 Infra 或 $module 监听归属未确认，尚未停止服务" >&2
    return 1
  fi

  mkdir -p .dev-bins/.tmp
  stage=$(mktemp -d .dev-bins/.tmp/backend-restart.XXXXXX)
  trap 'rm -rf "$stage"' EXIT
  for name in runtime-log "$module"; do
    case "$name" in
      runtime-log) src=common; target=./cmd/runtime-log ;;
      *) src="$module/backend"; target=./cmd/server ;;
    esac
    binary=".dev-bins/addp-$name"
    if addp_go_build_is_current "$src" "$binary" "$target"; then
      continue
    fi
    echo "停服前编译 addp-$name"
    binary="$stage/addp-$name"
    if ! addp_atomic_go_build "$name" "$src" "$binary" "$target" ||
       [[ ! -x "$binary" || ! -s "$binary" || ! -s "$binary.fingerprint" ]]; then
      echo "❌ addp-$name 预构建失败，保留运行中的 $module" >&2
      return 1
    fi
  done

  if [[ "$backend_only" == true ]]; then
    if [[ "$module" == asset ]] && ! curl -fsS --max-time 3 "http://127.0.0.1:${SYSTEM_BACKEND_PORT:?}/health/ready" >/dev/null; then
      echo "❌ System 未就绪，保留 Asset" >&2
      return 1
    fi
    addp_dev_database_container >/dev/null || return 1
    local verify=("$binary" check-database)
    if [[ -n "${ADDP_DATABASE_RUNTIME_MODULES:-}" ]]; then
      verify=(python3 scripts/infra/module-database.py verify "$ROOT_DIR" "$module" "$binary")
    fi
    if ! python3 scripts/utils/run-with-timeout.py --timeout 30 -- "${verify[@]}"; then
      echo "❌ $module 运行账号或数据库版本预检失败，尚未停止服务。请核对部署迁移。" >&2
      return 1
    fi
  fi
  if ! addp_infra_ready core || [[ "$(cat ".dev-pids/$module.pid")" != "$pid" ||
        "$(addp_lifecycle_process_command "$pid")" != "$ROOT_DIR/.dev-bins/addp-$module" ||
        "$(addp_lifecycle_process_start_token "$pid")" != "$token" ]] ||
     ! addp_dev_owned_listener "$module" "$port"; then
    echo "❌ $module 监听归属或核心 Infra 变化，尚未停止服务" >&2
    return 1
  fi
  ADDP_RELOAD_PID="$pid" ADDP_RELOAD_START="$token" stop_selected_modules || return 1
  if kill -0 "$pid" 2>/dev/null || addp_dev_port_busy "$port"; then
    echo "❌ 旧进程或端口仍在使用，拒绝覆盖 $module" >&2
    return 1
  fi
  for binary in "$stage"/addp-*; do
    [ -f "$binary" ] || continue
    mv -f "$binary" .dev-bins/
  done
)

if [ "$RESTART_ALL" = false ]; then
  module="${RESTART_MODULES[0]}"
  if [[ "$backend_only" == true ]]; then
    STOP_ARGS=(--backend-only "-$module")
  fi
  if [[ ( "$backend_only" == true || "${STOP_ARGS[*]}" == -system ) &&
        "${ADDP_ONLINE_HOST:-0}" != 1 && "${ADDP_ONLINE_HOSTED:-0}" != 1 ]] &&
     pid=$(cat ".dev-pids/$module.pid" 2>/dev/null) && [[ "$pid" =~ ^[1-9][0-9]*$ ]] &&
     kill -0 "$pid" 2>/dev/null; then
    stop_with_backend_preflight "$module" "$pid"
  elif [[ "$backend_only" == true ]]; then
    echo "❌ $module 缺少运行中的受管 PID，拒绝单后端换载" >&2
    exit 1
  else
    stop_selected_modules
  fi
fi
# Python Backend 的文档必须在依赖同步之后导入；局部不触碰未选环境。
if [ "$RESTART_ALL" = false ]; then
  PYTHON_SWAGGER_TARGETS=()
  for module in "${RESTART_MODULES[@]}"; do
    case "$module" in
      agent|copilot|knowledge)
        run_python_preparation addp_prepare_python_backend "$ROOT_DIR" "$module"
        PYTHON_SWAGGER_TARGETS+=("$module")
        ;;
    esac
  done
  if [ ${#PYTHON_SWAGGER_TARGETS[@]} -gt 0 ]; then
    run_swagger_generate "${PYTHON_SWAGGER_TARGETS[@]}"
    run_swagger_coverage_check "${PYTHON_SWAGGER_TARGETS[@]}"
  fi
fi
echo "✅ 保留已有产物，启动时校验构建指纹并按需编译"
echo ""

# 4. 启动服务
# restart 时跳过 go mod tidy（模块依赖在重启间不会改变，避免网络调用拖慢速度）
START_ARGS=()
if [ "$RESTART_ALL" = false ]; then
  START_ARGS=("${STOP_ARGS[@]}")
fi
if [[ "$backend_only" == true ]]; then export ADDP_BACKEND_HANDOFF="$module"; fi
export ADDP_DEV_RESTART_STARTED_AT="$restart_started_at"
export KNOWLEDGE_DSN KNOWLEDGE_SEARCH_KEY KNOWLEDGE_SERVICE_CLIENT_SECRET
export ADDP_ONLINE_ENV_FILE ADDP_ONLINE_SECRET_DIR || exit 1
exec env SKIP_MODTIDY=1 "${SCRIPT_DIR}/start.sh" "${START_ARGS[@]}"
