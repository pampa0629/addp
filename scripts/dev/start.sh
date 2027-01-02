#!/bin/bash
set -e

restart_started_at=${ADDP_DEV_RESTART_STARTED_AT:-}
unset ADDP_DEV_RESTART_STARTED_AT

# 使用说明
show_usage() {
  echo "用法: $0 [选项]"
  echo ""
  echo "选项:"
  echo "  无参数        启动所有模块"
  echo "  -all          启动所有模块（供自动化生命周期显式声明）"
  echo "  -system       启动 System 模块 (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console)"
  echo "  -manager      启动 Manager 模块 (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console + Transfer)"
  echo "  -meta         启动 Meta 模块 (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console)"
  echo "  -transfer     启动 Transfer 模块 (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console)"
  echo "  -orchestrator 启动 Orchestrator 模块 (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console)"
  echo "  -develop      启动 Develop 模块 (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console)"
  echo "  -service      启动 Service 模块 (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console)"
  echo "  -monitor      启动 Monitor 模块 (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console)"
  echo "  -copilot      启动 Copilot 模块 (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console + Develop)"
  echo "  -agent        启动 Agent 模块 (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console)"
  echo "  -inference    启动 Inference 模块 (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console)"
  echo "  -standard     启动 Standard 模块 (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console)"
  echo "  -model        启动 Model 模块 (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console + Standard)"
  echo "  -quality      启动 Quality 模块 (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console + Standard)"
  echo "  -security     启动 Security 模块 (公共依赖: System Backend + Gateway + Console)"
  echo "  -asset        启动 Asset 模块 (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console)"
  echo "  -catalog      启动 Catalog 模块 (依赖: System Backend + Gateway + Console；Meta 为后台同步软依赖)"
  echo "  -knowledge    Knowledge 知识库前端及已启用的后端（公共依赖 System、Meta、Gateway、Console）"
  echo "  -onemap       启动 OneMap 一张图前端壳层（公共依赖 System、Gateway、Console）"
  echo "  -ontology     启动 Ontology 模块 (依赖: System Backend + Gateway + Console + Infra FalkorDB)"
  echo "  -workbench    启动 Workbench 模块 (依赖: System Backend + Service Backend + Gateway + Console)"
  echo "  -portal       启动 Portal 模块 (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console + Asset)"
  echo "  -graph        启动 Graph 模块 (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console)"
  echo "  -geopython-workflow    启动 GeoPython Workflow (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console)"
  echo "  -math-workflow      启动 Math Workflow Engine (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console)"
  echo "  -model3d-workflow   启动 Model3D Workflow Engine (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console)"
  echo "  -pointcloud-workflow 启动 PointCloud Workflow Engine (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console)"
  echo "  -document-workflow 启动 Document Workflow Engine (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console)"
  echo "  -ai-workflow       启动 AI Workflow Engine (需配置独立服务身份)"
  echo "  -supermap-workflow  启动 SuperMap Workflow Engine (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console，需先构建 C++ 基础镜像)"
  echo "  -spark-workflow     启动 Spark 工作流引擎 (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console)"
  echo "  -jupyter      启动 Jupyter Engine (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console)"
  echo "  -duckdb       启动 DuckDB Federated Query Runtime (公共依赖: System Backend + Meta Backend/Worker + Gateway + Console)"
  echo "  -gateway      启动 Gateway (依赖: 所有后端模块)"
  echo "  -console      启动 Console (依赖: 所有模块)"
  echo "  --exact-process  仅供 addp-online 专用 Runner 启动单个正式进程"
  echo "  --wait-live      与 --exact-process 配合，允许业务进程以 Alive/Not Ready 返回"
  echo ""
  echo "说明:"
  echo "  - 指定模块时,会自动启动其依赖的模块"
  echo "  - 支持多个模块参数，启动其依赖并集；已运行服务跳过启动"
  echo "  - 单模块启动带上 System Backend、Gateway 和 Console；Meta 按模块依赖选择"
  echo "  - Engine Runtime 不随业务模块隐式启动；请使用对应的显式 Runtime 参数"
  echo "  - 核心 Infra 健康时复用现有容器，未就绪时才调用 Infra 启动入口"
  echo ""
  echo "示例:"
  echo "  $0                # 启动所有模块"
  echo "  $0 -system        # 启动 System Backend/Frontend + Meta Backend/Worker + Gateway + Console"
  echo "  $0 -manager       # 启动 Manager + 公共依赖 + Transfer"
  echo "  $0 -develop       # 启动 Develop + 公共依赖"
  echo "  $0 -geopython-workflow     # 启动 GeoPython Workflow + 公共依赖"
  echo "  $0 -math-workflow       # 启动 Math Workflow Engine + 公共依赖"
  echo "  $0 -model3d-workflow    # 启动 Model3D Workflow Engine + 公共依赖"
  echo "  $0 -pointcloud-workflow # 启动 PointCloud Workflow Engine + 公共依赖"
  echo "  $0 -document-workflow  # 启动 Document Workflow Engine + 公共依赖"
  echo "  $0 -supermap-workflow  # 启动 SuperMap Workflow Engine + 公共依赖"
  echo "  $0 -spark-workflow      # 启动 Spark 工作流引擎 + 公共依赖"
  echo "  $0 -jupyter       # 启动 Jupyter Engine + 公共依赖"
  exit 1
}

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/../.." && pwd)"

source "${ROOT_DIR}/scripts/utils/node-runtime.sh"
addp_require_node_runtime || exit 1

cd "${ROOT_DIR}"

source "${SCRIPT_DIR}/lifecycle-lock.sh"
source "${SCRIPT_DIR}/node-dependencies.sh"
if addp_delegate_keepalive_operation start "$@"; then
  exit "${ADDP_LIFECYCLE_DELEGATED_RESULT:-1}"
fi
addp_acquire_lifecycle_lock start "$@"

export PROJECT_ROOT="${ROOT_DIR}"
mkdir -p logs

# 加载 .env 配置
if [ -f ".env" ]; then
    set -a
    source .env
    set +a
fi

# 将后端访问地址与 Vite 监听地址分开。macOS 上 localhost 可能只解析为
# ::1，而部分调用方仍使用 IPv4 回环地址。显式的前端默认监听地址避免
# 只监听 IPv6，同时不改变后端 URL、CORS origin 或发布服务地址。
FRONTEND_BIND_HOST="${FRONTEND_BIND_HOST:-127.0.0.1}"
FRONTEND_HEALTH_HOST="${FRONTEND_HEALTH_HOST:-127.0.0.1}"
export FRONTEND_BIND_HOST FRONTEND_HEALTH_HOST

export -n DEVELOP_ADMISSION_REDIS_PASSWORD
source "${SCRIPT_DIR}/worker-units.sh"
addp_check_native_cdc_secret_source || exit 1
addp_clear_fixture_inputs || exit 1
meta_units=$(addp_worker_units meta-worker) || exit 1
quality_units=$(addp_worker_units quality-worker) || exit 1
QUALITY_WORKER_UNITS=()
while IFS= read -r unit; do QUALITY_WORKER_UNITS+=("$unit"); done <<< "$quality_units"
META_WORKER_UNITS=()
while IFS= read -r unit; do META_WORKER_UNITS+=("$unit"); done <<< "$meta_units"
bounded_units=$(addp_worker_units transfer-bounded-worker) || exit 1
continuous_units=$(addp_worker_units transfer-continuous-worker) || exit 1
TRANSFER_BOUNDED_WORKER_UNITS=()
TRANSFER_CONTINUOUS_WORKER_UNITS=()
while IFS= read -r unit; do TRANSFER_BOUNDED_WORKER_UNITS+=("$unit"); done <<< "$bounded_units"
while IFS= read -r unit; do TRANSFER_CONTINUOUS_WORKER_UNITS+=("$unit"); done <<< "$continuous_units"

export MODEL3D_WORKFLOW_PORT="${MODEL3D_WORKFLOW_PORT:-8101}"
export POINTCLOUD_WORKFLOW_PORT="${POINTCLOUD_WORKFLOW_PORT:-8102}"
export DOCUMENT_WORKFLOW_PORT="${DOCUMENT_WORKFLOW_PORT:-8105}"
export AI_WORKFLOW_PORT="${AI_WORKFLOW_PORT:-8106}"
export SUPERMAP_WORKFLOW_PORT="${SUPERMAP_WORKFLOW_PORT:-8103}"
export DUCKDB_RUNTIME_PORT="${DUCKDB_RUNTIME_PORT:-8104}"
export CATALOG_BACKEND_PORT="${CATALOG_BACKEND_PORT:-8192}"
export CATALOG_FE_PORT="${CATALOG_FE_PORT:-5189}"
export WORKBENCH_BACKEND_PORT="${WORKBENCH_BACKEND_PORT:-8193}"
export WORKBENCH_FE_PORT="${WORKBENCH_FE_PORT:-5190}"
export SECURITY_BACKEND_PORT="${SECURITY_BACKEND_PORT:-8194}"
export SECURITY_FE_PORT="${SECURITY_FE_PORT:-5191}"
export ONTOLOGY_BACKEND_PORT="${ONTOLOGY_BACKEND_PORT:-8195}"
export KNOWLEDGE_FE_PORT="${KNOWLEDGE_FE_PORT:-5193}"
export ONTOLOGY_FE_PORT="${ONTOLOGY_FE_PORT:-5192}"
export ONEMAP_FE_PORT="${ONEMAP_FE_PORT:-5194}"

# 自动生成服务 URL（基于 SERVICE_HOST + XXX_BACKEND_PORT）
addp_dev_load_search_key() {
    local variable=$1 file="$PROJECT_ROOT/.dev-state/meilisearch-owner-keys.env" value=""
    [[ "${ADDP_INFRA_SEARCH_PROVIDER:-meilisearch}" == meilisearch && -z "${!variable:-}" ]] || return 0
    if [[ -f "$file" ]]; then
        value=$(source "$file" && printf '%s' "${!variable:-}") || return 1
    fi
    if [[ -z "$value" ]]; then
        ADDP_INFRA_RESOLVED=1 bash "$PROJECT_ROOT/scripts/infra/init-meilisearch.sh" || return 1
        value=$(source "$file" && printf '%s' "${!variable:-}") || return 1
    fi
    [[ -n "$value" ]] && export "$variable=$value"
}

generate_service_urls() {
    local services=(system manager meta transfer orchestrator develop service copilot monitor standard model quality security asset ontology catalog workbench portal agent graph inference)
    for svc in "${services[@]}"; do
        local port_var="$(echo ${svc} | tr '[:lower:]' '[:upper:]')_BACKEND_PORT"
        local url_var="$(echo ${svc} | tr '[:lower:]' '[:upper:]')_URL"
        local port_val="${!port_var}"
        if [ -n "$port_val" ]; then
            export ${url_var}="http://${SERVICE_HOST}:${port_val}"
        fi
    done

    # 特殊服务
    [ -n "$MEILISEARCH_PORT" ] && export MEILISEARCH_URL="http://${SERVICE_HOST}:${MEILISEARCH_PORT}"
}

generate_service_urls

export RASTER_MOSAIC_RUNTIME_PORT="${RASTER_MOSAIC_RUNTIME_PORT:-8291}"
if [ -z "$RASTER_MOSAIC_RUNTIME_URL" ]; then
    export RASTER_MOSAIC_RUNTIME_URL="http://${SERVICE_HOST:-localhost}:${RASTER_MOSAIC_RUNTIME_PORT}"
fi

# 导出 Python pip 配置（pip 会自动识别这些环境变量）
if [ -n "$PIP_INDEX_URL" ]; then
    export PIP_INDEX_URL
    export PIP_TRUSTED_HOST
fi
mkdir -p .dev-pids
mkdir -p .dev-bins

MAX_WAIT=${MAX_WAIT:-60}

# 加载颜色定义（提前加载，供检查函数使用）
source "${SCRIPT_DIR}/../utils/colors.sh"
source "${SCRIPT_DIR}/build-identity.sh"
addp_dev_go_environment

# ============================================================
# Python 版本选择函数
# ============================================================
# 智能选择 Python 版本：优先 Python 3.11（兼容所有依赖）
# 避免 Python 3.13（NumPy/pydantic 等包兼容性问题）
select_python() {
  # 1. 优先：python3.12（最广泛兼容 pydantic-core 等依赖）
  if command -v python3.12 &> /dev/null; then
    echo "python3.12"
    return
  fi

  # 2. 其次：python3.11
  if command -v python3.11 &> /dev/null; then
    echo "python3.11"
    return
  fi

  # 3. 检查系统 python3 版本（仅接受 3.11/3.12/3.13）
  if command -v python3 &> /dev/null; then
    PYTHON_VERSION=$(python3 -c 'import sys; print(".".join(map(str, sys.version_info[:2])))')
    case $PYTHON_VERSION in
      3.11*|3.12*|3.13*)
        echo "python3"
        return
        ;;
    esac
    # 3.14+ 不兼容 pydantic-core
    echo -e "${YELLOW}⚠️  警告：Python $PYTHON_VERSION 不兼容部分依赖（pydantic-core 等）${NC}" >&2
    echo -e "${YELLOW}   推荐安装 Python 3.12: brew install python@3.12${NC}" >&2
    exit 1
  fi

  # 4. 失败：未找到 Python
  echo -e "${RED}❌ 未找到 Python 3.11+，请先安装 Python${NC}" >&2
  exit 1
}

# ============================================================
# 模块选择逻辑
# ============================================================

# 解析命令行参数
SELECTED_MODULE=""
SELECTED_MODULES=()
SELECTED_MODULE_COUNT=0
START_ALL=true
EXPLICIT_ALL=false
EXACT_PROCESS=false
backend_only=false
if [[ "${1:-}" == --backend-only ]]; then
  addp_validate_backend_reload "$@" && [[ "-${ADDP_BACKEND_HANDOFF:-}" == "$2" ]] || exit 2
  unset ADDP_BACKEND_HANDOFF
  backend_only=true
  shift
fi
WAIT_LIVE=false

for arg in "$@"; do
  case $arg in
    -h|--help)
      show_usage
      ;;
    -all)
      START_ALL=true
      EXPLICIT_ALL=true
      ;;
    -system|-manager|-meta|-transfer|-orchestrator|-develop|-service|-monitor|-copilot|-agent|-inference|-standard|-model|-quality|-security|-asset|-knowledge|-onemap|-ontology|-catalog|-workbench|-portal|-graph|-geopython-workflow|-math-workflow|-model3d-workflow|-pointcloud-workflow|-document-workflow|-ai-workflow|-supermap-workflow|-spark-workflow|-jupyter|-duckdb|-gateway|-console)
      SELECTED_MODULE="${arg#-}"
      if [[ " ${SELECTED_MODULES[*]} " != *" $SELECTED_MODULE "* ]]; then
        SELECTED_MODULES+=("$SELECTED_MODULE")
      fi
      SELECTED_MODULE_COUNT=${#SELECTED_MODULES[@]}
      START_ALL=false
      ;;
    --exact-process)
      EXACT_PROCESS=true
      ;;
    --wait-live)
      WAIT_LIVE=true
      ;;
    *)
      echo -e "${RED}❌ 未知参数: $arg${NC}"
      show_usage
      ;;
  esac
done

if [ "$EXPLICIT_ALL" = true ] && [ "$SELECTED_MODULE_COUNT" -ne 0 ]; then
  echo -e "${RED}❌ -all 不能与单模块参数同时使用${NC}"
  show_usage
fi

if [[ "${ADDP_OBSERVABILITY_METRICS_ENABLED:-false}" == true && -n "${ADDP_DEV_PROCESS_METRICS_PLAN:-}" ]]; then
  python3 "${ROOT_DIR}/scripts/infra/generate-metrics-config.py" --check-budget || exit 1
fi

if [ "$EXACT_PROCESS" = true ]; then
  [ "${ADDP_ONLINE_HOST:-}" = "1" ] || {
    echo "❌ --exact-process 只允许 addp-online 专用 Runner 使用" >&2
    exit 1
  }
  [ "$SELECTED_MODULE_COUNT" -eq 1 ] || {
    echo "❌ --exact-process 必须且只能选择一个正式进程" >&2
    exit 1
  }
  case "$SELECTED_MODULE" in
    system|manager|gateway|copilot|catalog) ;;
    *)
      echo "❌ --exact-process 必须且只能选择 -system、-manager、-gateway、-catalog 或 -copilot" >&2
      exit 1
      ;;
  esac
fi
if [ "$WAIT_LIVE" = true ] && { [ "$EXACT_PROCESS" != true ] || [ "$SELECTED_MODULE" != "manager" ]; }; then
  echo "❌ --wait-live 只允许与 --exact-process -manager 配合使用" >&2
  exit 1
fi

# 定义模块启动标志(默认不启动)
START_SYSTEM_BACKEND=false
START_SYSTEM_FRONTEND=false
START_MANAGER_BACKEND=false
START_MANAGER_FRONTEND=false
START_META_BACKEND=false
START_META_FRONTEND=false
START_META_WORKER=false
START_TRANSFER_BACKEND=false
START_TRANSFER_FRONTEND=false
START_TRANSFER_BOUNDED_WORKER=false
START_TRANSFER_CONTINUOUS_WORKER=false
START_ORCHESTRATOR_BACKEND=false
START_ORCHESTRATOR_FRONTEND=false
START_DEVELOP_BACKEND=false
START_DEVELOP_FRONTEND=false
START_SERVICE_BACKEND=false
START_SERVICE_FRONTEND=false
START_MONITOR_BACKEND=false
START_MONITOR_FRONTEND=false
START_COPILOT_BACKEND=false
START_AGENT_BACKEND=false
START_AGENT_FRONTEND=false
START_INFERENCE_BACKEND=false
START_INFERENCE_FRONTEND=false
START_STANDARD_BACKEND=false
START_STANDARD_FRONTEND=false
START_MODEL_BACKEND=false
START_MODEL_FRONTEND=false
START_QUALITY_BACKEND=false
START_QUALITY_FRONTEND=false
START_QUALITY_WORKER=false
START_SECURITY_BACKEND=false
START_SECURITY_FRONTEND=false
START_SECURITY_WORKER=false
START_ASSET_BACKEND=false
START_ASSET_FRONTEND=false
START_CATALOG_BACKEND=false
START_ONTOLOGY_BACKEND=false
START_KNOWLEDGE_FRONTEND=false
START_ONEMAP_FRONTEND=false
START_ONTOLOGY_FRONTEND=false
START_CATALOG_FRONTEND=false
START_WORKBENCH_BACKEND=false
START_WORKBENCH_FRONTEND=false
START_PORTAL_BACKEND=false
START_PORTAL_FRONTEND=false
START_GRAPH_BACKEND=false
START_GRAPH_FRONTEND=false
START_GATEWAY=false
START_CONSOLE=false
START_PYTHON_WORKFLOW=false
START_MATH_WORKFLOW=false
START_MODEL3D_WORKFLOW=false
START_POINTCLOUD_WORKFLOW=false
START_DOCUMENT_WORKFLOW=false
START_AI_WORKFLOW=false
START_SUPERMAP_WORKFLOW=false
START_SPARK_WORKFLOW=false
START_JUPYTER=false
START_DUCKDB=false


addp_frontend_manifest_rows() {
  python3 "${SCRIPT_DIR}/module-manifest.py" --repository "${ROOT_DIR}" --shell
}

addp_enable_all_frontends() {
  local key flag port_var directory health_path
  while IFS=$'\t' read -r key flag port_var directory health_path; do
    [ -n "$key" ] || continue
    printf -v "$flag" '%s' true
  done < <(addp_frontend_manifest_rows) || return 1
}

enable_single_module_common_dependencies() {
  START_SYSTEM_BACKEND=true
  START_META_BACKEND=true
  START_META_WORKER=true
  START_GATEWAY=true
  START_CONSOLE=true

  # Console exposes every module route through iframe pages.  A scoped
  # backend restart must therefore keep the complete frontend manifest alive
  # as well.  Starting only the selected module frontend leaves the Console
  # menu visible while its other iframe targets have no listener, producing a
  # blank page after a restart.
  addp_enable_all_frontends || exit 1
}

# 根据选择的模块设置启动标志
if [[ "$backend_only" == false && "$EXACT_PROCESS" == false ]] && addp_selects_transfer_workers "$START_ALL" "${SELECTED_MODULES[@]}"; then
  START_TRANSFER_BOUNDED_WORKER=true
  START_TRANSFER_CONTINUOUS_WORKER=true
fi

if [[ "${backend_only:-false}" == true ]]; then
  case "$SELECTED_MODULE" in
    system) START_SYSTEM_BACKEND=true ;;
    asset) START_ASSET_BACKEND=true ;;
  esac
elif [ "$START_ALL" = true ]; then
  # 启动所有模块
  START_SYSTEM_BACKEND=true
  START_SYSTEM_FRONTEND=true
  START_MANAGER_BACKEND=true
  START_MANAGER_FRONTEND=true
  START_META_BACKEND=true
  START_META_FRONTEND=true
  START_META_WORKER=true
  START_TRANSFER_BACKEND=true
  START_TRANSFER_FRONTEND=true
  START_ORCHESTRATOR_BACKEND=true
  START_ORCHESTRATOR_FRONTEND=true
  START_DEVELOP_BACKEND=true
  START_DEVELOP_FRONTEND=true
  START_SERVICE_BACKEND=true
  START_SERVICE_FRONTEND=true
  START_MONITOR_BACKEND=true
  START_MONITOR_FRONTEND=true
  START_COPILOT_BACKEND=true
  START_AGENT_BACKEND=true
  START_AGENT_FRONTEND=true
  START_INFERENCE_BACKEND=true
  START_INFERENCE_FRONTEND=true
  START_STANDARD_BACKEND=true
  START_STANDARD_FRONTEND=true
  START_MODEL_BACKEND=true
  START_MODEL_FRONTEND=true
  START_QUALITY_BACKEND=true
  START_QUALITY_FRONTEND=true
  START_QUALITY_WORKER=true
  START_SECURITY_BACKEND=true
  START_SECURITY_FRONTEND=true
  START_SECURITY_WORKER=true
  START_ASSET_BACKEND=true
  START_ASSET_FRONTEND=true
  START_CATALOG_BACKEND=true
  START_ONTOLOGY_BACKEND=true
  START_KNOWLEDGE_FRONTEND=true
  START_ONEMAP_FRONTEND=true
  START_ONTOLOGY_FRONTEND=true
  START_CATALOG_FRONTEND=true
  START_WORKBENCH_BACKEND=true
  START_WORKBENCH_FRONTEND=true
  START_PORTAL_BACKEND=true
  START_PORTAL_FRONTEND=true
  START_GRAPH_BACKEND=true
  START_GRAPH_FRONTEND=true
  START_GATEWAY=true
  START_CONSOLE=true
  START_PYTHON_WORKFLOW=true
  START_MATH_WORKFLOW=true
  START_MODEL3D_WORKFLOW=true
  START_POINTCLOUD_WORKFLOW=true
  START_DOCUMENT_WORKFLOW=true
  START_SUPERMAP_WORKFLOW=true
  START_SPARK_WORKFLOW=true
  START_JUPYTER=true
  START_DUCKDB=true
else
  if [ "$EXACT_PROCESS" = true ]; then
    case "$SELECTED_MODULE" in
      system)
        START_SYSTEM_BACKEND=true
        ;;
      manager)
        START_MANAGER_BACKEND=true
        ;;
      catalog)
        START_CATALOG_BACKEND=true
        ;;
      copilot)
        START_COPILOT_BACKEND=true
        ;;
      gateway)
        START_GATEWAY=true
        ;;
    esac
  else
    # 根据选择的模块设置依赖
    REQUIRE_META=false
    for SELECTED_MODULE in "${SELECTED_MODULES[@]}"; do
    if [ "$SELECTED_MODULE" != "asset" ] && [ "$SELECTED_MODULE" != "catalog" ] && [ "$SELECTED_MODULE" != "ontology" ]; then
      REQUIRE_META=true
    fi
    case $SELECTED_MODULE in
    system)
      START_SYSTEM_FRONTEND=true
      ;;
    manager)
      START_MANAGER_BACKEND=true
      START_MANAGER_FRONTEND=true
      START_TRANSFER_BACKEND=true
      ;;
    meta)
      START_META_FRONTEND=true
      ;;
    transfer)
      START_TRANSFER_BACKEND=true
      START_TRANSFER_FRONTEND=true
      ;;
    orchestrator)
      START_ORCHESTRATOR_BACKEND=true
      START_ORCHESTRATOR_FRONTEND=true
      ;;
    develop)
      START_DEVELOP_BACKEND=true
      START_DEVELOP_FRONTEND=true
      ;;
    service)
      START_SERVICE_BACKEND=true
      START_SERVICE_FRONTEND=true
      ;;
    monitor)
      START_MONITOR_BACKEND=true
      START_MONITOR_FRONTEND=true
      ;;
    copilot)
      START_DEVELOP_BACKEND=true
      START_COPILOT_BACKEND=true
      ;;
    agent)
      START_AGENT_BACKEND=true
      START_AGENT_FRONTEND=true
      ;;
    inference)
      START_INFERENCE_BACKEND=true
      START_INFERENCE_FRONTEND=true
      ;;
    standard)
      START_STANDARD_BACKEND=true
      START_STANDARD_FRONTEND=true
      ;;
    model)
      START_STANDARD_BACKEND=true
      START_STANDARD_FRONTEND=true
      START_MODEL_BACKEND=true
      START_MODEL_FRONTEND=true
      ;;
    quality)
      START_STANDARD_BACKEND=true
      START_QUALITY_BACKEND=true
      START_QUALITY_FRONTEND=true
      START_QUALITY_WORKER=true
      ;;
    security)
      START_SECURITY_BACKEND=true
      START_SECURITY_FRONTEND=true
      START_SECURITY_WORKER=true
      ;;
    asset)
      START_ASSET_BACKEND=true
      START_ASSET_FRONTEND=true
      ;;
    knowledge)
      START_KNOWLEDGE_FRONTEND=true
      ;;
    onemap)
      START_ONEMAP_FRONTEND=true
      ;;
    ontology)
      START_ONTOLOGY_BACKEND=true
      START_ONTOLOGY_FRONTEND=true
      ;;
    catalog)
      START_CATALOG_BACKEND=true
      START_CATALOG_FRONTEND=true
      ;;
    workbench)
      START_SERVICE_BACKEND=true
      START_WORKBENCH_BACKEND=true
      START_WORKBENCH_FRONTEND=true
      ;;
    portal)
      START_ASSET_BACKEND=true
      START_PORTAL_BACKEND=true
      START_PORTAL_FRONTEND=true
      ;;
    graph)
      START_GRAPH_BACKEND=true
      START_GRAPH_FRONTEND=true
      ;;
    geopython-workflow)
      START_PYTHON_WORKFLOW=true
      ;;
    math-workflow)
      START_MATH_WORKFLOW=true
      ;;
    model3d-workflow)
      START_MODEL3D_WORKFLOW=true
      ;;
    pointcloud-workflow)
      START_POINTCLOUD_WORKFLOW=true
      ;;
    document-workflow)
      START_DOCUMENT_WORKFLOW=true
      ;;
    ai-workflow)
      START_AI_WORKFLOW=true
      ;;
    supermap-workflow)
      START_SUPERMAP_WORKFLOW=true
      ;;
    spark-workflow)
      START_SPARK_WORKFLOW=true
      ;;
    jupyter)
      START_JUPYTER=true
      ;;
    duckdb)
      START_DUCKDB=true
      ;;
    gateway)
      START_MANAGER_BACKEND=true
      START_TRANSFER_BACKEND=true
      START_ORCHESTRATOR_BACKEND=true
      START_DEVELOP_BACKEND=true
      START_SERVICE_BACKEND=true
      START_MONITOR_BACKEND=true
      START_COPILOT_BACKEND=true
      START_STANDARD_BACKEND=true
      START_MODEL_BACKEND=true
      START_QUALITY_BACKEND=true
      START_QUALITY_WORKER=true
      START_SECURITY_BACKEND=true
      START_SECURITY_WORKER=true
      START_CATALOG_BACKEND=true
      START_GATEWAY=true
      START_ONTOLOGY_BACKEND=true
      ;;
    console)
      START_SYSTEM_FRONTEND=true
      START_MANAGER_BACKEND=true
      START_MANAGER_FRONTEND=true
      START_META_FRONTEND=true
      START_TRANSFER_BACKEND=true
      START_TRANSFER_FRONTEND=true
      START_ORCHESTRATOR_BACKEND=true
      START_ORCHESTRATOR_FRONTEND=true
      START_DEVELOP_BACKEND=true
      START_DEVELOP_FRONTEND=true
      START_SERVICE_BACKEND=true
      START_SERVICE_FRONTEND=true
      START_MONITOR_BACKEND=true
      START_MONITOR_FRONTEND=true
      START_COPILOT_BACKEND=true
      START_STANDARD_BACKEND=true
      START_STANDARD_FRONTEND=true
      START_MODEL_BACKEND=true
      START_MODEL_FRONTEND=true
      START_QUALITY_BACKEND=true
      START_QUALITY_FRONTEND=true
      START_QUALITY_WORKER=true
      START_SECURITY_BACKEND=true
      START_SECURITY_FRONTEND=true
      START_SECURITY_WORKER=true
      START_CATALOG_BACKEND=true
      START_CATALOG_FRONTEND=true
      START_GATEWAY=true
      START_ONTOLOGY_BACKEND=true
      START_CONSOLE=true
      START_ONTOLOGY_FRONTEND=true
      ;;
    esac
    done

    # 单模块开发也统一保留 ADDP 基础服务和 Console 入口。
    # 各模块前端和 Console 的 /api 代理都经由 Gateway；资源、任务和审计等通用能力依赖 System/Meta。
    enable_single_module_common_dependencies
    if [ "$REQUIRE_META" = false ]; then
      START_META_BACKEND=false
      START_META_WORKER=false
    fi
  fi
fi

# The shared manifest is the authority for the complete Console frontend set.
# Keep the explicit backend/runtime selection above, but never let a new
# frontend silently disappear from a full or scoped Console startup.
if [ "$START_ALL" = true ] || { [ "$EXACT_PROCESS" = false ] && [ "$SELECTED_MODULE" = "console" ]; }; then
  addp_enable_all_frontends || exit 1
fi

if [ "$START_ALL" = true ] || [ "$START_AI_WORKFLOW" = true ]; then
  START_AI_WORKFLOW=$(addp_select_ai_workflow "$START_ALL" "${SELECTED_MODULES[@]}") || exit 1
fi

START_KNOWLEDGE_BACKEND=$(addp_select_knowledge_backend "$START_ALL" "${SELECTED_MODULES[@]}") || exit 1

source "${SCRIPT_DIR}/platform-database.sh"
addp_dev_select_database || exit 1

# 显示启动计划前核验所需的平台运行凭据
if [[ "${ADDP_ONLINE_HOST:-0}" != 1 && ( "$START_SYSTEM_BACKEND" == true || -n "${ADDP_DATABASE_RUNTIME_MODULES:-}" ) ]]; then
  database_scope=scoped
  if [[ "$START_ALL" == true ]]; then database_scope=all; fi
  if [[ "$backend_only" == true || "${EXACT_PROCESS:-false}" == true ]]; then database_scope=exact; fi
  addp_require_dev_database_runtime "$database_scope" "${SELECTED_MODULES[@]}" || exit 1
fi

if [ "$START_ALL" = true ]; then
  echo "🚀 启动 ADDP 开发环境 (所有模块)"
else
  echo "🚀 启动 ADDP 开发环境 (模块: ${SELECTED_MODULES[*]} + 依赖)"
fi
echo ""

if [ "$START_QUALITY_WORKER" = true ]; then
  addp_check_worker_inventory quality-worker || exit 1
fi
if [ "$START_META_WORKER" = true ]; then
  addp_check_worker_inventory meta-worker || exit 1
fi
if [ "$START_TRANSFER_BOUNDED_WORKER" = true ]; then
  addp_check_worker_inventory transfer-bounded-worker || exit 1
fi
if [ "$START_TRANSFER_CONTINUOUS_WORKER" = true ]; then
  addp_check_worker_inventory transfer-continuous-worker || exit 1
fi

# ============================================================
# 服务运行状态检查函数
# ============================================================

# 批量阶段共用监听快照，单项启动复用同一个查询函数实时检查。
scan_start_listeners() (
  set -o pipefail
  local port="${1:-}" raw status=0 selector="-iTCP"
  [ -z "$port" ] || selector="-iTCP:$port"
  raw=$(lsof -nP -a "$selector" -sTCP:LISTEN -Fpn 2>&1) || status=$?
  if [ "$status" -ne 0 ] && { [ "$status" -ne 1 ] || [ -n "$raw" ]; }; then
    echo "✗ 无法查询监听端口: $raw" >&2
    return 1
  fi
  # -nP 保留数字端口；最后一个冒号同时覆盖 IPv4、IPv6 和通配监听地址。
  printf '%s\n' "$raw" | awk '
    /^p[0-9]+$/ { pid=substr($0,2); next }
    /^f/ { next }
    /^n/ {
      port=$0; sub(/^.*:/,"",port)
      if (pid != "" && port ~ /^[0-9]+$/) { print port, pid; next }
    }
    NF { invalid=1 }
    END { if (invalid) exit 1 }
  ' | LC_ALL=C sort -u || {
    echo "✗ 无法解析监听端口查询结果" >&2
    return 1
  }
)

begin_start_listener_batch() {
  START_LISTENER_SNAPSHOT=$(scan_start_listeners) || return 1
  START_LISTENER_BATCH=true
}

end_start_listener_batch() {
  START_LISTENER_BATCH=false
  START_LISTENER_SNAPSHOT=""
}

require_started_process() {
  local name="$1" pid="$2"
  if [ -z "$pid" ] || ! kill -0 "$pid" 2>/dev/null; then
    echo "✗ ${name} 启动进程已退出 (PID: ${pid:-missing})，不能报告就绪" >&2
    return 1
  fi
}

# 返回 0 可以启动，1 受管进程已运行；冲突或检查失败直接中断当前启动任务。
check_service_running() {
  local service_name="$1" port="${2:-}"
  local pidfile=".dev-pids/${service_name}.pid" pid listeners proc_cmd
  if [ -n "$port" ] && declare -F addp_dev_owned_listener >/dev/null &&
    addp_dev_owned_listener "$service_name" "$port"; then
    echo -e "${YELLOW}⚠️  ${service_name} 已在端口 ${port} 运行，跳过启动${NC}"
    return 1
  fi
  if [ -f "$pidfile" ]; then
    pid=$(cat "$pidfile" 2>/dev/null)
    if [ -n "$pid" ] && ps -p "$pid" > /dev/null 2>&1; then
      case "$service_name" in
        security-worker|quality-worker-[12]|meta-worker-[12]|transfer-bounded-worker-[12]|transfer-continuous-worker-[12]) addp_worker_pid_owned "$pid" "$(addp_worker_binary "$service_name")" || { echo 'Worker PID ownership changed' >&2; exit 1; } ;;
      esac
      if [ -n "$port" ] && declare -F addp_dev_owned_listener >/dev/null; then
        echo "✗ ${service_name} PID 文件中的进程仍在运行，但没有监听分配端口 ${port}" >&2
        exit 1
      fi
      echo -e "${YELLOW}⚠️  ${service_name} 已在运行 (PID: $pid)，跳过启动${NC}"
      return 1
    fi
  fi
  [ -n "$port" ] || return 0

  if [ "${START_LISTENER_BATCH:-false}" = true ]; then
    listeners=$(printf '%s\n' "$START_LISTENER_SNAPSHOT" | awk -v port="$port" '$1 == port { print $2 }')
    [ -n "$listeners" ] || return 0
  fi
  # 单项检查或快照命中均实时核实，避免已退出的监听者产生假冲突。
  listeners=$(scan_start_listeners "$port") || exit 1
  listeners=$(printf '%s\n' "$listeners" | awk -v port="$port" '$1 == port { print $2 }')
  [ -n "$listeners" ] || return 0
  for pid in $listeners; do
    proc_cmd=$(ps -p "$pid" -o command= 2>/dev/null || true)
    [ -n "$proc_cmd" ] || continue
    echo "✗ ${service_name} 端口 ${port} 已被未受管进程占用 (PID: ${pid})" >&2
    echo "  进程: ${proc_cmd:0:120}" >&2
    echo "  请停止占用进程或调整端口配置后重试" >&2
    exit 1
  done
  return 0
}

# ============================================================
# 编译函数: 快速编译服务为指定名称的二进制
# ============================================================

# 构建阶段独立核验进程；运行中的依赖不检查或更新产物。
# 启动阶段仍重新检查端口和 PID，不跨编译阶段复用监听快照。
build_if_service_stopped() {
    local name="$1" port="$2"
    shift 2
    if check_service_running "$name" "$port"; then
        "$@"
    fi
}

report_backend_startup_failure() {
  [ -n "${BACKEND_STARTUP_ATTEMPT:-}" ] || return 0
  python3 "$ROOT_DIR/scripts/utils/deployment-inventory.py" backend-startup-failure \
    --attempt "$BACKEND_STARTUP_ATTEMPT" --module "$1" --reason "$2" ||
    echo 'Service startup result unavailable; original startup outcome preserved' >&2
}

report_backend_readiness_failure() {
  if [ -n "$2" ] && ! kill -0 "$2" 2>/dev/null; then
    report_backend_startup_failure "$1" process_exited
    echo -e "${RED}✗ ${3} 启动进程退出${NC}"
  else
    report_backend_startup_failure "$1" readiness_timeout
    echo -e "${RED}✗ ${3} 等待就绪超时${NC}"
  fi
}

wait_backend_ready() {
  local module="$1" pid="$2" port="$3" label="$4" request_cap="${5:-$MAX_WAIT}"
  local deadline=$((SECONDS + MAX_WAIT)) remaining request_limit
  while :; do
    if [ -n "$pid" ] && ! kill -0 "$pid" 2>/dev/null; then break; fi
    remaining=$((deadline - SECONDS))
    [ "$remaining" -gt 0 ] || break
    request_limit="$remaining"
    [ "$request_cap" -ge "$request_limit" ] || request_limit="$request_cap"
    if curl -f --connect-timeout "$request_limit" --max-time "$request_limit" \
      "http://localhost:${port}/health/ready" > /dev/null 2>&1; then
      [ "$SECONDS" -ge "$deadline" ] || return 0
      break
    fi
    [ "$SECONDS" -lt "$deadline" ] || break
    sleep 1
  done
  report_backend_readiness_failure "$module" "$pid" "$label"
  echo "查看日志: tail -f logs/runtime/${module}/*/*.jsonl"
  return 1
}

# 编译 Server 二进制
# 参数: $1=服务名称 $2=源码路径
build_service() {
    local name=$1
    local src_dir=$2
    local output_dir=".dev-bins"

    local binary_name="addp-${name}"
    local binary_path="${output_dir}/${binary_name}"

    # 检查是否需要重新编译（增量编译）
    local build_args=()
    if [[ "$name" == "transfer" ]]; then
        build_args+=(-tags sqlite_load_extension)
    fi
    local duckdb_scanner_digest=""
    if [[ "$name" == "duckdb" ]]; then
        duckdb_scanner_digest=$("$src_dir/postgres-scanner/build.sh" \
            "$PROJECT_ROOT/.cache/duckdb/native-build" \
            "${DUCKDB_EXTENSION_DIRECTORY:-$PROJECT_ROOT/.cache/duckdb/extensions}") || return 1
    fi
    build_args+=(./cmd/server)

    if addp_go_build_is_current "$src_dir" "$binary_path" "${build_args[@]}" &&
        { [[ "$name" != "duckdb" ]] || addp_go_build_is_current "$src_dir" "${output_dir}/addp-duckdb-prepare" ./cmd/prepare-extensions; }; then
        echo "  ✓ ${binary_name} 已是最新"
        return 0
    fi

    echo "  🔨 编译 ${binary_name}..."

    addp_atomic_go_build "$name" "$src_dir" "$binary_path" "${build_args[@]}" || {
        report_backend_startup_failure "$name" build_failed
        echo "  ✗ 编译失败: ${name}"
        return 1
    }

    if [[ "$name" == "duckdb" ]]; then
        addp_atomic_go_build "duckdb-prepare" "$src_dir" "${output_dir}/addp-duckdb-prepare" ./cmd/prepare-extensions || {
            echo "  ✗ 编译失败: DuckDB extension preparer"
            return 1
        }
    fi

    echo "  ✓ ${binary_name} 编译完成"
}

# 编译 Worker 二进制
# 参数: $1=服务名称 $2=源码路径
build_worker() {
    local name=$1
    local src_dir=$2
    local output_dir=".dev-bins"

    local binary_name="addp-${name}-worker"
    local binary_path="${output_dir}/${binary_name}"

    # 检查是否需要重新编译（增量编译）
    if addp_go_build_is_current "$src_dir" "$binary_path" ./cmd/worker; then
        echo "  ✓ ${binary_name} 已是最新"
        return 0
    fi

    echo "  🔨 编译 ${binary_name}..."

    addp_atomic_go_build "${name}-worker" "$src_dir" "$binary_path" ./cmd/worker || {
        echo "  ✗ 编译失败: ${name} worker"
        return 1
    }

    echo "  ✓ ${binary_name} 编译完成"
}

build_transfer_bounded_worker() {
    local binary_path=".dev-bins/addp-transfer-bounded-worker"
    if addp_go_build_is_current "transfer/backend" "$binary_path" -tags sqlite_load_extension ./cmd/worker; then
        echo "  ✓ addp-transfer-bounded-worker 已是最新"
        return 0
    fi
    echo "  🔨 编译 addp-transfer-bounded-worker..."
    addp_atomic_go_build "transfer-bounded-worker" "transfer/backend" "$binary_path" -tags sqlite_load_extension ./cmd/worker || {
        echo "  ✗ 编译失败: transfer bounded worker"
        return 1
    }
    echo "  ✓ addp-transfer-bounded-worker 编译完成"
}

build_transfer_continuous_worker() {
    local binary_path=".dev-bins/addp-transfer-continuous-worker"
    if addp_go_build_is_current "transfer/backend" "$binary_path" ./cmd/continuous-worker; then
        echo "  ✓ addp-transfer-continuous-worker 已是最新"
        return 0
    fi
    echo "  🔨 编译 addp-transfer-continuous-worker..."
    addp_atomic_go_build "transfer-continuous-worker" "transfer/backend" "$binary_path" ./cmd/continuous-worker || {
        echo "  ✗ 编译失败: transfer continuous worker"
        return 1
    }
    echo "  ✓ addp-transfer-continuous-worker 编译完成"
}

# 编译 Gateway 二进制
build_gateway() {
    local output_dir=".dev-bins"
    local binary_name="addp-gateway"
    local binary_path="${output_dir}/${binary_name}"

    # 检查是否需要重新编译（增量编译）
    if addp_go_build_is_current "gateway" "$binary_path" ./cmd/gateway; then
        echo "  ✓ ${binary_name} 已是最新"
        return 0
    fi

    echo "  🔨 编译 ${binary_name}..."

    addp_atomic_go_build "gateway" "gateway" "$binary_path" ./cmd/gateway || {
        echo "  ✗ 编译失败: gateway"
        return 1
    }

    echo "  ✓ ${binary_name} 编译完成"
}

# Honor GOPROXY from environment/.env to avoid module i/o timeouts
if [ -n "${GOPROXY}" ]; then
  export GOPROXY
  echo "Go module proxy set: ${GOPROXY}"
fi

if [ -f "${ROOT_DIR}/.env" ]; then
  set -a
  # shellcheck source=/dev/null
  source "${ROOT_DIR}/.env"
  set +a
  addp_check_native_cdc_secret_source || exit 1
  addp_clear_fixture_inputs || exit 1
  export -n DEVELOP_ADMISSION_REDIS_PASSWORD
fi

# 验证和提示 SpatiaLite 扩展配置（用于 Transfer 模块）
if [ -n "${SPATIALITE_EXTENSION_PATH}" ]; then
  # 用户在 .env 中配置了路径，验证是否有效
  if [ -f "${SPATIALITE_EXTENSION_PATH}" ]; then
    echo "✓ 使用 SpatiaLite 扩展: ${SPATIALITE_EXTENSION_PATH}"
  else
    echo "⚠️  警告: .env 中配置的 SPATIALITE_EXTENSION_PATH 文件不存在: ${SPATIALITE_EXTENSION_PATH}"
    echo "   Transfer 模块将尝试使用代码中的兜底路径"
  fi
else
  # 用户未配置，检测系统中是否存在，并给出提示
  detected_path=""
  for candidate_path in \
    "/opt/homebrew/lib/mod_spatialite.dylib" \
    "/usr/local/lib/mod_spatialite.dylib" \
    "/usr/lib/x86_64-linux-gnu/mod_spatialite.so" \
    "/usr/lib64/mod_spatialite.so"; do
    if [ -f "$candidate_path" ]; then
      detected_path="$candidate_path"
      break
    fi
  done

  if [ -n "$detected_path" ]; then
    echo "💡 提示: 检测到 SpatiaLite 扩展在 ${detected_path}"
    echo "   Transfer 模块将使用代码兜底路径自动加载"
    echo "   如需明确指定，可在 .env 中添加: SPATIALITE_EXTENSION_PATH=${detected_path}"
  else
    echo "ℹ️  未检测到 SpatiaLite 扩展，Transfer 模块的 SpatiaLite 读取功能可能不可用"
    echo "   如需支持 SpatiaLite，请安装: brew install libspatialite (macOS)"
  fi
fi

echo "🚀 启动 ADDP 开发环境"
echo ""

# 端口配置
CONSOLE_FE_PORT=${CONSOLE_FE_PORT:-5170}
SYSTEM_FE_PORT=${SYSTEM_FE_PORT:-5173}
MANAGER_FE_PORT=${MANAGER_FE_PORT:-5174}
META_FE_PORT=${META_FE_PORT:-5175}
TRANSFER_FE_PORT=${TRANSFER_FE_PORT:-5176}
ORCHESTRATOR_FE_PORT=${ORCHESTRATOR_FE_PORT:-5177}
DEVELOP_FE_PORT=${DEVELOP_FE_PORT:-5178}
SERVICE_FE_PORT=${SERVICE_FE_PORT:-5180}
MONITOR_FE_PORT=${MONITOR_FE_PORT:-5179}
STANDARD_FE_PORT=${STANDARD_FE_PORT:-5181}
MODEL_FE_PORT=${MODEL_FE_PORT:-5182}
QUALITY_FE_PORT=${QUALITY_FE_PORT:-5183}
ASSET_FE_PORT=${ASSET_FE_PORT:-5184}
PORTAL_FE_PORT=${PORTAL_FE_PORT:-5185}
AGENT_FE_PORT=${AGENT_FE_PORT:-5186}
GRAPH_FE_PORT=${GRAPH_FE_PORT:-5187}
INFERENCE_FE_PORT=${INFERENCE_FE_PORT:-5188}

# 0. 检查 Go 模块依赖
echo -e "${YELLOW}Step 0: 检查 Go 模块依赖${NC}"
echo ""

if [[ "${SKIP_MODTIDY:-0}" != "1" ]]; then
  if bash "${SCRIPT_DIR}/modtidy.sh"; then
    echo -e "${GREEN}✓ Go 依赖检查完成${NC}"
  else
    echo -e "${YELLOW}⚠️  Go 依赖检查失败,继续启动(可能需手动修复)${NC}"
  fi
else
  echo -e "${YELLOW}ℹ️  跳过 Go 依赖检查(设置了 SKIP_MODTIDY=1)${NC}"
fi
echo ""

# Output receiver is a shared launch utility, not a registered business module.
if ! addp_go_build_is_current common .dev-bins/addp-runtime-log ./cmd/runtime-log; then
  addp_atomic_go_build runtime-log common .dev-bins/addp-runtime-log ./cmd/runtime-log || exit 1
fi
export ADDP_RUNTIME_LOG_ROOT="${ADDP_RUNTIME_LOG_ROOT:-${PROJECT_ROOT}/logs/runtime}"
case "$ADDP_RUNTIME_LOG_ROOT" in /*) ;; *) export ADDP_RUNTIME_LOG_ROOT="${PROJECT_ROOT}/${ADDP_RUNTIME_LOG_ROOT}" ;; esac

# Deployment discovery is optional observation. Stop the previous watcher before
# lifecycle work so it cannot compete with restart/Infra Docker API calls, and
# bound every discovery command so a stuck Docker enumeration never blocks the
# business startup path.
deployment_inventory_command() {
  [[ "${backend_only:-false}" == false ]] || return 0
  local timeout_seconds="${ADDP_DEPLOYMENT_DISCOVERY_TIMEOUT_SECONDS:-10}"
  [[ "$timeout_seconds" =~ ^[1-9][0-9]*$ ]] || timeout_seconds=10
  python3 "$ROOT_DIR/scripts/utils/run-with-timeout.py" \
    --timeout "$timeout_seconds" -- \
    python3 "$ROOT_DIR/scripts/utils/deployment-inventory.py" "$@"
}
deployment_inventory_command stop --directory "${ADDP_DEPLOYMENT_DISCOVERY_DIR:-${ROOT_DIR}/.dev-state/deployment-discovery}" \
  || echo 'Deployment discovery observer stop unavailable; business startup continues' >&2

# 1. 启动基础设施
echo -e "${YELLOW}Step 1/7: 检查基础设施（PostgreSQL, Redis, FalkorDB, MinIO, Meilisearch）${NC}"
echo ""

source "${ROOT_DIR}/scripts/infra/ports.sh"
infra_optional_result=0
infra_optional_failures=()
if [[ "${backend_only:-false}" == true ]]; then
  addp_infra_ready core || exit 1
elif addp_infra_ready core; then
  echo -e "${GREEN}✓ 核心 Infra 容器健康，复用现有容器，跳过镜像构建和 Compose 更新${NC}"
  if ! addp_runtime_log_preflight; then
    infra_optional_result=1
    infra_optional_failures+=('日志配置预检')
  elif ! addp_metrics_preflight --check; then
    infra_optional_result=1
    infra_optional_failures+=('指标配置预检')
  elif ! addp_infra_ready; then
    infra_optional_result=1
    infra_optional_failures+=('可选Infra容器健康检查')
  fi
  if [[ "$infra_optional_result" != 0 ]]; then
    echo -e "${YELLOW}⚠️  ${infra_optional_failures[0]}未通过；继续启动业务，设施修复请显式运行 bash scripts/infra/up.sh${NC}"
  fi
else
  echo -e "${YELLOW}启动基础设施服务...${NC}"
  if ! (export ADDP_ONLINE_ENV_FILE && exec bash "${ROOT_DIR}/scripts/infra/up.sh"); then
    if addp_infra_ready core; then
      infra_optional_result=1
      infra_optional_failures+=('可选Infra设施应用')
      echo -e "${YELLOW}⚠️  可选观测设施未就绪；业务所需 Infra 健康，继续启动应用${NC}"
    else
      echo -e "${RED}✗ 基础设施启动失败,请检查 Docker 是否运行${NC}"
      echo -e "${YELLOW}提示: 运行 'docker info' 检查 Docker 状态${NC}"
      exit 1
    fi
  fi
  echo -e "${GREEN}✓ 基础设施启动完成${NC}"
fi

if [ "${ADDP_ONLINE_HOST:-0}" != 1 ] && [ -f "${ROOT_DIR}/.env" ]; then
  set -a
  source "${ROOT_DIR}/.env"
  set +a
  addp_check_native_cdc_secret_source || exit 1
  addp_clear_fixture_inputs || exit 1
  export -n DEVELOP_ADMISSION_REDIS_PASSWORD
  export ADDP_RUNTIME_LOG_ROOT="${ADDP_RUNTIME_LOG_ROOT:-${PROJECT_ROOT}/logs/runtime}"
  case "$ADDP_RUNTIME_LOG_ROOT" in /*) ;; *) export ADDP_RUNTIME_LOG_ROOT="${PROJECT_ROOT}/${ADDP_RUNTIME_LOG_ROOT}" ;; esac
fi
export ADDP_LOG_OBSERVER_NODES="${ADDP_LOG_OBSERVER_NODES:-${ADDP_HOST_NODE_NAME:-}}"
ADDP_INFRA_PORT_SCOPE=core addp_infra_read_actual_ports
if addp_runtime_logs_enabled && ! ADDP_INFRA_PORT_SCOPE=logs addp_infra_read_actual_ports; then
  infra_optional_result=1
  infra_optional_failures+=('日志端口读取')
  export LOKI_URL=''
  echo 'Cannot read optional runtime log mappings; business ports remain available' >&2
fi
echo "  PostgreSQL: localhost:${POSTGRES_PORT}  Redis: localhost:${REDIS_PORT}  MinIO: localhost:${MINIO_API_PORT}"

# Runtime 容器归属与清理在所有部署模式都需要；仅本地模式解析开发端口。
source "${SCRIPT_DIR}/ports.sh"
if [ "${ADDP_ONLINE_HOST:-0}" != 1 ]; then
  if [[ "${backend_only:-false}" == true ]]; then
    addp_dev_restore_port_map || exit 1
  else
    addp_dev_resolve_ports
  fi
  generate_service_urls
  export RASTER_MOSAIC_RUNTIME_URL="http://${SERVICE_HOST:-localhost}:${RASTER_MOSAIC_RUNTIME_PORT}"
fi

echo ""

# Only full local startup may recover already-installed optional sources.
if [[ "$START_ALL" == true && "${ADDP_ONLINE_HOST:-0}" != 1 ]]; then
  source "$ROOT_DIR/scripts/utils/observability-env.sh"
  if ! addp_recover_metrics_sources; then
    infra_optional_result=1
    infra_optional_failures+=('采集来源恢复')
    echo '采集来源自动恢复未通过，继续启动业务。原因见上方失败项，末尾统一汇总。' >&2
  fi
fi

# Refresh deployment-side facts even when healthy Infra was reused above.
export ADDP_DEPLOYMENT_DISCOVERY_DIR="${ADDP_DEPLOYMENT_DISCOVERY_DIR:-${ROOT_DIR}/.dev-state/deployment-discovery}"
BACKEND_STARTUP_ATTEMPT=''
if ! BACKEND_STARTUP_ATTEMPT=$(addp_dev_publish_service_expectations --observe-startup); then
  echo 'Service expectations or startup results unavailable; business startup continues' >&2
fi
deployment_inventory_command start --directory "$ADDP_DEPLOYMENT_DISCOVERY_DIR" || echo 'Deployment discovery unavailable; business startup continues' >&2
for deployment_scope in infra business; do
  deployment_inventory_command refresh --scope "$deployment_scope" --directory "$ADDP_DEPLOYMENT_DISCOVERY_DIR" || echo "Deployment discovery unavailable: $deployment_scope; business startup continues" >&2
done

MAX_WAIT=60

# 2. 启动 System Backend 并发布所选模块声明
# 正式恢复验收独立控制声明的发布时间。
publish_module_declarations() (
  export ADDP_ONLINE_SECRET_DIR || exit 1
  local exit_code=0
  if python3 scripts/prod/publish-module-declarations.py "$@"; then
    return 0
  else
    exit_code=$?
  fi
  if [ "$exit_code" -eq 75 ]; then
    echo '⚠ 模块声明暂时未发布，已记录待补发项；继续启动其他业务服务' >&2
    return 0
  fi
  return "$exit_code"
)
declaration_modules=()
if [ "${ONLINE_SUITE:-}" != module-registry-recovery ] || [ "$EXACT_PROCESS" != true ]; then
  if [ "$START_SYSTEM_BACKEND" = true ]; then declaration_modules+=(system); fi
  for declaration_file in */module-declaration.json; do
    module_name=${declaration_file%/*}
    [ "$module_name" != system ] || continue
    flag=START_$(printf '%s' "$module_name" | tr '[:lower:]' '[:upper:]')_BACKEND
    if [ "$module_name" = gateway ]; then flag=START_GATEWAY; fi
    if [ "${!flag:-false}" = true ]; then declaration_modules+=("$module_name"); fi
  done
  if [ "${#declaration_modules[@]}" -gt 0 ]; then
    publish_module_declarations --prepare "${declaration_modules[@]}" || exit 1
  fi
fi

if [ "$START_SYSTEM_BACKEND" = true ]; then
  echo -e "${YELLOW}Step 2/7: 启动 System Backend${NC}"

  # 获取端口配置（从环境变量读取，默认 8180）
  SYSTEM_PORT=${SYSTEM_BACKEND_PORT:-8180}

  # 检查服务是否已在运行
  if check_service_running "system" "$SYSTEM_PORT"; then
    build_service "system" "system/backend"
    if [[ "${backend_only:-false}" == false ]]; then addp_dev_prepare_database system || exit 1; fi
    (
      # System 单独重启也要保留已配置的运行身份，空凭据会撤销既有令牌。
      if [ "${ADDP_DEV_KNOWLEDGE_ENABLED:-false}" = true ]; then export KNOWLEDGE_SERVICE_CLIENT_SECRET; fi
      exec python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" system system backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-system"
    ) &
    SYSTEM_PID=$!
    echo $SYSTEM_PID > .dev-pids/system.pid

  else
    # 服务已运行，从 PID 文件读取 PID
    SYSTEM_PID=$(cat .dev-pids/system.pid 2>/dev/null)
    echo -e "${GREEN}✓ System Backend 已在运行 (PID: $SYSTEM_PID)${NC}"
  fi
  echo "等待 System Backend 就绪..."
  wait_backend_ready system "${SYSTEM_PID:-}" "$SYSTEM_PORT" "System Backend" || exit 1
  echo -e "${GREEN}✓ System Backend 就绪 (PID: $SYSTEM_PID, 端口: $SYSTEM_PORT)${NC}"
  echo ""
else
  echo -e "${YELLOW}Step 2/7: 跳过 System Backend${NC}"
  echo ""
fi

if [ "${#declaration_modules[@]}" -gt 0 ]; then
  publish_module_declarations --provision "${declaration_modules[@]}" || exit 1
  publish_module_declarations "${declaration_modules[@]}" || exit 1
fi

# 3. 并行启动所有后端服务 + Workers (System 已就绪)
# 跳过检查：如果没有任何后端模块需要启动
if [ "$START_MANAGER_BACKEND" = true ] || [ "$START_META_BACKEND" = true ] || [ "$START_TRANSFER_BACKEND" = true ] || [ "$START_ORCHESTRATOR_BACKEND" = true ] || [ "$START_DEVELOP_BACKEND" = true ] || [ "$START_SERVICE_BACKEND" = true ] || [ "$START_QUALITY_BACKEND" = true ] || [ "$START_SECURITY_BACKEND" = true ] || [ "$START_STANDARD_BACKEND" = true ] || [ "$START_MONITOR_BACKEND" = true ] || [ "$START_MODEL_BACKEND" = true ] || [ "$START_ASSET_BACKEND" = true ] || [ "$START_ONTOLOGY_BACKEND" = true ] || [ "$START_CATALOG_BACKEND" = true ] || [ "$START_PORTAL_BACKEND" = true ] || [ "$START_GRAPH_BACKEND" = true ] || [ "$START_INFERENCE_BACKEND" = true ] || [ "$START_DUCKDB" = true ]; then
  echo -e "${YELLOW}Step 3/5: 并行启动后端服务和选定 Worker${NC}"

  # ============================================================
  # Phase 1: 并行检查进程，仅为未运行的 Go 服务准备构建产物
  # ============================================================
  echo "  [1/3] 检查本次后端和 Worker 的运行状态，仅为未运行的进程按需并行编译..."

  # 并行编译后端服务(仅编译需要启动的)
  BUILD_PIDS=()

  if [ "$START_DUCKDB" = true ]; then
    build_if_service_stopped "duckdb" "$DUCKDB_RUNTIME_PORT" build_service "duckdb" "engines/duckdb" &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_MANAGER_BACKEND" = true ]; then
    build_if_service_stopped "manager" "$MANAGER_BACKEND_PORT" build_service "manager" "manager/backend" &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_META_BACKEND" = true ]; then
    build_if_service_stopped "meta" "$META_BACKEND_PORT" build_service "meta" "meta/backend" &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_TRANSFER_BACKEND" = true ]; then
    build_if_service_stopped "transfer" "$TRANSFER_BACKEND_PORT" build_service "transfer" "transfer/backend" &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_ORCHESTRATOR_BACKEND" = true ]; then
    build_if_service_stopped "orchestrator" "$ORCHESTRATOR_BACKEND_PORT" build_service "orchestrator" "orchestrator/backend" &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_DEVELOP_BACKEND" = true ]; then
    build_if_service_stopped "develop" "$DEVELOP_BACKEND_PORT" build_service "develop" "develop/backend" &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_SERVICE_BACKEND" = true ]; then
    build_if_service_stopped "service" "$SERVICE_BACKEND_PORT" build_service "service" "service/backend" &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_MONITOR_BACKEND" = true ]; then
    build_if_service_stopped "monitor" "$MONITOR_BACKEND_PORT" build_service "monitor" "monitor/backend" &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_STANDARD_BACKEND" = true ]; then
    build_if_service_stopped "standard" "$STANDARD_BACKEND_PORT" build_service "standard" "standard/backend" &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_MODEL_BACKEND" = true ]; then
    build_if_service_stopped "model" "$MODEL_BACKEND_PORT" build_service "model" "model/backend" &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_QUALITY_BACKEND" = true ]; then
    build_if_service_stopped "quality" "$QUALITY_BACKEND_PORT" build_service "quality" "quality/backend" &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_SECURITY_BACKEND" = true ]; then
    build_if_service_stopped "security" "$SECURITY_BACKEND_PORT" build_service "security" "security/backend" &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_ASSET_BACKEND" = true ]; then
    build_if_service_stopped "asset" "$ASSET_BACKEND_PORT" build_service "asset" "asset/backend" &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_CATALOG_BACKEND" = true ]; then
    build_if_service_stopped "catalog" "$CATALOG_BACKEND_PORT" build_service "catalog" "catalog/backend" &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_ONTOLOGY_BACKEND" = true ]; then
    build_if_service_stopped "ontology" "$ONTOLOGY_BACKEND_PORT" build_service "ontology" "ontology/backend" &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_WORKBENCH_BACKEND" = true ]; then
    build_if_service_stopped "workbench" "$WORKBENCH_BACKEND_PORT" build_service "workbench" "workbench/backend" &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_PORTAL_BACKEND" = true ]; then
    build_if_service_stopped "portal" "$PORTAL_BACKEND_PORT" build_service "portal" "portal/backend" &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_GRAPH_BACKEND" = true ]; then
    build_if_service_stopped "graph" "$GRAPH_BACKEND_PORT" build_service "graph" "graph/backend" &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_INFERENCE_BACKEND" = true ]; then
    build_if_service_stopped "inference" "$INFERENCE_BACKEND_PORT" build_service "inference" "inference/backend" &
    BUILD_PIDS+=($!)
  fi

  # 并行编译 Workers(仅编译需要启动的)
  if [ "$START_META_WORKER" = true ]; then
    (
      for unit in "${META_WORKER_UNITS[@]}"; do
        if check_service_running "$unit" ""; then
          build_worker "meta" "meta/backend"
          break
        fi
      done
    ) &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_QUALITY_WORKER" = true ]; then
    (
      for unit in "${QUALITY_WORKER_UNITS[@]}"; do
        if check_service_running "$unit" ""; then
          build_worker "quality" "quality/backend"
          break
        fi
      done
    ) &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_SECURITY_WORKER" = true ]; then
    build_if_service_stopped "security-worker" "" build_worker "security" "security/backend" &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_TRANSFER_BOUNDED_WORKER" = true ]; then
    (
      for unit in "${TRANSFER_BOUNDED_WORKER_UNITS[@]}"; do
        if check_service_running "$unit" ""; then
          build_transfer_bounded_worker
          break
        fi
      done
    ) &
    BUILD_PIDS+=($!)
  fi

  if [ "$START_TRANSFER_CONTINUOUS_WORKER" = true ]; then
    (
      for unit in "${TRANSFER_CONTINUOUS_WORKER_UNITS[@]}"; do
        if check_service_running "$unit" ""; then
          build_transfer_continuous_worker
          break
        fi
      done
    ) &
    BUILD_PIDS+=($!)
  fi

  # 等待所有编译完成；任何一个构建失败都禁止进入服务启动阶段。
  if ! addp_wait_for_parallel_tasks "构建" "${BUILD_PIDS[@]}"; then
    echo -e "${RED}✗ 一个或多个后端服务编译失败，已终止启动${NC}"
    exit 1
  fi

  echo -e "  ${GREEN}✓ 需要启动的后端和 Worker 构建产物已就绪${NC}"
else
  echo -e "${YELLOW}Step 3/5: 跳过后端服务启动${NC}"
fi

# ============================================================
# Phase 2: 并行启动所有 Backend 服务
# ============================================================
# 一个模块的 Worker 只等待自己的 Backend；不同模块的等待任务并行。
start_module_workers() (
  local module="$1" backend_pid="$2" port="$3"
  shift 3
  local worker binary pid
  if ! require_started_process "$module" "$backend_pid"; then
    report_backend_startup_failure "$module" process_exited
    return 1
  fi
  wait_backend_ready "$module" "$backend_pid" "$port" "$module Backend" || return 1
  if ! require_started_process "$module" "$backend_pid"; then
    report_backend_startup_failure "$module" process_exited
    return 1
  fi
  for worker in "$@"; do
    if check_service_running "$worker" ""; then
      binary=$(addp_worker_binary "$worker")
      python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" "$worker" "$module" worker "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-${binary}" &
      pid=$!
      echo "$pid" > ".dev-pids/${worker}.pid"
      echo "  ✓ ${worker} 已启动，所属 Backend 已就绪 (PID: $pid)"
    fi
  done
)

require_started_backends() {
  local started_backend name pid
  if [ "${#BACKEND_STARTS[@]}" -gt 0 ]; then
    for started_backend in "${BACKEND_STARTS[@]}"; do
      IFS=':' read -r name pid <<< "$started_backend"
      require_started_process "$name" "$pid" || {
        report_backend_startup_failure "$name" process_exited
        return 1
      }
    done
  fi
}

TRANSFER_WORKERS=()
BACKEND_STARTS=()
HEALTH_CHECK_PIDS=()
if [ "$START_MANAGER_BACKEND" = true ] || [ "$START_META_BACKEND" = true ] || [ "$START_TRANSFER_BACKEND" = true ] || [ "$START_ORCHESTRATOR_BACKEND" = true ] || [ "$START_DEVELOP_BACKEND" = true ] || [ "$START_SERVICE_BACKEND" = true ] || [ "$START_QUALITY_BACKEND" = true ] || [ "$START_SECURITY_BACKEND" = true ] || [ "$START_STANDARD_BACKEND" = true ] || [ "$START_MONITOR_BACKEND" = true ] || [ "$START_MODEL_BACKEND" = true ] || [ "$START_ASSET_BACKEND" = true ] || [ "$START_ONTOLOGY_BACKEND" = true ] || [ "$START_CATALOG_BACKEND" = true ] || [ "$START_PORTAL_BACKEND" = true ] || [ "$START_GRAPH_BACKEND" = true ] || [ "$START_INFERENCE_BACKEND" = true ]; then
  echo "  [2/3] 并行启动 Backends..."
  begin_start_listener_batch

  # 启动 Manager Backend（带检查）
  if [ "$START_MANAGER_BACKEND" = true ]; then
    if check_service_running "manager" "$MANAGER_BACKEND_PORT"; then
      manager_table_cursor_key="${MANAGER_TABLE_CURSOR_KEY:-}"
      if [[ -z "$manager_table_cursor_key" && "${ENV:-development}" == development && "${ADDP_ONLINE_HOST:-0}" != 1 ]]; then
        key_file="$PROJECT_ROOT/.dev-state/manager-table-cursor.key"
        mkdir -p "$(dirname "$key_file")"
        if [[ ! -e "$key_file" ]]; then
          tmp_key=$(mktemp "${key_file}.XXXXXX")
          openssl rand -base64 32 > "$tmp_key" && { ln "$tmp_key" "$key_file" 2>/dev/null || [[ -s "$key_file" ]]; } || { rm -f "$tmp_key"; exit 1; }
          rm -f "$tmp_key"
        fi
        manager_table_cursor_key=$(cat "$key_file")
      fi
      addp_dev_prepare_database manager || exit 1
      MANAGER_TABLE_CURSOR_KEY="$manager_table_cursor_key" python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" manager manager backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-manager" &
      MANAGER_PID=$!
      echo $MANAGER_PID > .dev-pids/manager.pid
      BACKEND_STARTS+=("manager:$MANAGER_PID")
    else
      MANAGER_PID=$(cat .dev-pids/manager.pid 2>/dev/null)
    fi
  fi

  # 启动 Meta Backend（带检查）
  if [ "$START_META_BACKEND" = true ]; then
    if check_service_running "meta" "$META_BACKEND_PORT"; then
      addp_dev_prepare_database meta || exit 1
      python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" meta meta backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-meta" &
      META_PID=$!
      echo $META_PID > .dev-pids/meta.pid
      BACKEND_STARTS+=("meta:$META_PID")
    else
      META_PID=$(cat .dev-pids/meta.pid 2>/dev/null)
    fi
  fi

  # 启动 Transfer Backend（带检查）
  if [ "$START_TRANSFER_BACKEND" = true ]; then
    if check_service_running "transfer" "$TRANSFER_BACKEND_PORT"; then
      addp_dev_prepare_database transfer || exit 1
      python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" transfer transfer backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-transfer" &
      TRANSFER_PID=$!
      echo $TRANSFER_PID > .dev-pids/transfer.pid
      BACKEND_STARTS+=("transfer:$TRANSFER_PID")
    else
      TRANSFER_PID=$(cat .dev-pids/transfer.pid 2>/dev/null)
    fi
  fi

  # 启动 Orchestrator Backend（带检查）
  if [ "$START_ORCHESTRATOR_BACKEND" = true ]; then
    if check_service_running "orchestrator" "$ORCHESTRATOR_BACKEND_PORT"; then
      addp_dev_prepare_database orchestrator || exit 1
      python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" orchestrator orchestrator backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-orchestrator" &
      ORCHESTRATOR_PID=$!
      echo $ORCHESTRATOR_PID > .dev-pids/orchestrator.pid
      BACKEND_STARTS+=("orchestrator:$ORCHESTRATOR_PID")
    else
      ORCHESTRATOR_PID=$(cat .dev-pids/orchestrator.pid 2>/dev/null)
    fi
  fi

  # 启动 Develop Backend（带检查）
  if [ "$START_DEVELOP_BACKEND" = true ]; then
    if check_service_running "develop" "$DEVELOP_BACKEND_PORT"; then
      addp_dev_prepare_database develop || exit 1
      develop_system_url="$SYSTEM_URL"
      if [ -n "${ADDP_ONLINE_DEVELOP_SYSTEM_OBSERVER:-}" ]; then
        if [ "${ADDP_ONLINE_HOSTED:-0}" != 1 ] || [ "${ADDP_ONLINE_ORCHESTRATOR_CASE:-}" != scheduled-controlled-file ] ||
          [[ ! "$ADDP_ONLINE_DEVELOP_SYSTEM_OBSERVER" =~ ^http://127\.0\.0\.1:[1-9][0-9]{0,4}$ ]]; then
          echo 'Invalid Hosted Develop System observer' >&2
          exit 1
        fi
        develop_system_url="$ADDP_ONLINE_DEVELOP_SYSTEM_OBSERVER"
      fi
      (
        unset REDIS_PASSWORD ADDP_INFRA_REDIS_CONFIG_PASSWORD
        if [[ -z "${DEVELOP_ADMISSION_REDIS_PASSWORD:-}" && "${ENV:-development}" == development && -r "$PROJECT_ROOT/.dev-state/develop-admission-redis.key" ]]; then
          DEVELOP_ADMISSION_REDIS_PASSWORD=$(cat "$PROJECT_ROOT/.dev-state/develop-admission-redis.key")
        fi
        export DEVELOP_ADMISSION_REDIS_PASSWORD
        SYSTEM_URL="$develop_system_url" exec python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" develop develop backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-develop"
      ) &
      DEVELOP_PID=$!
      echo $DEVELOP_PID > .dev-pids/develop.pid
      BACKEND_STARTS+=("develop:$DEVELOP_PID")
    else
      DEVELOP_PID=$(cat .dev-pids/develop.pid 2>/dev/null)
    fi
  fi

  # 启动 Service Backend（带检查）
  if [ "$START_SERVICE_BACKEND" = true ]; then
    if check_service_running "service" "$SERVICE_BACKEND_PORT"; then
      addp_dev_prepare_database service || exit 1
      python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" service service backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-service" &
      SERVICE_PID=$!
      echo $SERVICE_PID > .dev-pids/service.pid
      BACKEND_STARTS+=("service:$SERVICE_PID")
    else
      SERVICE_PID=$(cat .dev-pids/service.pid 2>/dev/null)
    fi
  fi

  # 启动 Monitor Backend（带检查）
  if [ "$START_MONITOR_BACKEND" = true ]; then
    if check_service_running "monitor" "$MONITOR_BACKEND_PORT"; then
      addp_dev_prepare_database monitor || exit 1
      python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" monitor monitor backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-monitor" &
      MONITOR_PID=$!
      echo $MONITOR_PID > .dev-pids/monitor.pid
      BACKEND_STARTS+=("monitor:$MONITOR_PID")
    else
      MONITOR_PID=$(cat .dev-pids/monitor.pid 2>/dev/null)
    fi
  fi

  # 启动 Standard Backend（带检查）
  if [ "$START_STANDARD_BACKEND" = true ]; then
    if check_service_running "standard" "$STANDARD_BACKEND_PORT"; then
      addp_dev_prepare_database standard || exit 1
      python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" standard standard backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-standard" &
      STANDARD_PID=$!
      echo $STANDARD_PID > .dev-pids/standard.pid
      BACKEND_STARTS+=("standard:$STANDARD_PID")
    else
      STANDARD_PID=$(cat .dev-pids/standard.pid 2>/dev/null)
    fi
  fi

  # 启动 Model Backend（带检查）
  if [ "$START_MODEL_BACKEND" = true ]; then
    if check_service_running "model" "$MODEL_BACKEND_PORT"; then
      addp_dev_prepare_database model || exit 1
      python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" model model backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-model" &
      MODEL_PID=$!
      echo $MODEL_PID > .dev-pids/model.pid
      BACKEND_STARTS+=("model:$MODEL_PID")
    else
      MODEL_PID=$(cat .dev-pids/model.pid 2>/dev/null)
    fi
  fi

  # 启动 Quality Backend（带检查）
  if [ "$START_QUALITY_BACKEND" = true ]; then
    if check_service_running "quality" "$QUALITY_BACKEND_PORT"; then
      addp_dev_prepare_database quality || exit 1
      python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" quality quality backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-quality" &
      QUALITY_PID=$!
      echo $QUALITY_PID > .dev-pids/quality.pid
      BACKEND_STARTS+=("quality:$QUALITY_PID")
    else
      QUALITY_PID=$(cat .dev-pids/quality.pid 2>/dev/null)
    fi
  fi

  if [ "$START_SECURITY_BACKEND" = true ]; then
    if check_service_running "security" "$SECURITY_BACKEND_PORT"; then
      addp_dev_prepare_database security || exit 1
      python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" security security backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-security" &
      SECURITY_PID=$!
      echo $SECURITY_PID > .dev-pids/security.pid
      BACKEND_STARTS+=("security:$SECURITY_PID")
    else
      SECURITY_PID=$(cat .dev-pids/security.pid 2>/dev/null)
    fi
  fi

  # 启动 Asset Backend（带检查）
  if [ "$START_ASSET_BACKEND" = true ]; then
    if check_service_running "asset" "$ASSET_BACKEND_PORT"; then
      if [[ "${backend_only:-false}" == false ]]; then addp_dev_prepare_database asset || exit 1; fi
      addp_dev_load_search_key ADDP_MEILISEARCH_ASSET_KEY || echo "Asset search credentials unavailable; starting Asset with keyword search disabled" >&2
      python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" asset asset backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-asset" &
      ASSET_PID=$!
      echo $ASSET_PID > .dev-pids/asset.pid
      BACKEND_STARTS+=("asset:$ASSET_PID")
    else
      ASSET_PID=$(cat .dev-pids/asset.pid 2>/dev/null)
    fi
  fi

  # 启动 Catalog Backend（Meta / Model 同步由进程后台重试，不是启动依赖）
  if [ "$START_CATALOG_BACKEND" = true ]; then
    if check_service_running "catalog" "$CATALOG_BACKEND_PORT"; then
      addp_dev_prepare_database catalog || exit 1
      addp_dev_load_search_key ADDP_MEILISEARCH_CATALOG_KEY || exit 1
      python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" catalog catalog backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-catalog" &
      CATALOG_PID=$!
      echo $CATALOG_PID > .dev-pids/catalog.pid
      BACKEND_STARTS+=("catalog:$CATALOG_PID")
    else
      CATALOG_PID=$(cat .dev-pids/catalog.pid 2>/dev/null)
    fi
  fi

  # 启动 Ontology Backend；Service 仅用于按需业务求值。
  if [ "$START_ONTOLOGY_BACKEND" = true ]; then
    if check_service_running "ontology" "$ONTOLOGY_BACKEND_PORT"; then
      addp_dev_prepare_database ontology || exit 1
      SERVICE_URL="http://localhost:${SERVICE_BACKEND_PORT}" python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" ontology ontology backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-ontology" &
      ONTOLOGY_PID=$!
      echo $ONTOLOGY_PID > .dev-pids/ontology.pid
      BACKEND_STARTS+=("ontology:$ONTOLOGY_PID")
    else
      ONTOLOGY_PID=$(cat .dev-pids/ontology.pid 2>/dev/null)
    fi
  fi

  # 启动 Workbench Backend；Service 可暂时离线，不影响 Workbench Ready。
  if [ "$START_WORKBENCH_BACKEND" = true ]; then
    if check_service_running "workbench" "$WORKBENCH_BACKEND_PORT"; then
      addp_dev_prepare_database workbench || exit 1
      python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" workbench workbench backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-workbench" &
      WORKBENCH_PID=$!
      echo $WORKBENCH_PID > .dev-pids/workbench.pid
      BACKEND_STARTS+=("workbench:$WORKBENCH_PID")
    else
      WORKBENCH_PID=$(cat .dev-pids/workbench.pid 2>/dev/null)
    fi
  fi

  # 启动 Portal Backend（带检查）
  if [ "$START_PORTAL_BACKEND" = true ]; then
    if check_service_running "portal" "$PORTAL_BACKEND_PORT"; then
      python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" portal portal backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-portal" &
      PORTAL_PID=$!
      echo $PORTAL_PID > .dev-pids/portal.pid
      BACKEND_STARTS+=("portal:$PORTAL_PID")
    else
      PORTAL_PID=$(cat .dev-pids/portal.pid 2>/dev/null)
    fi
  fi

  # 启动 Graph Backend（带检查）
  if [ "$START_GRAPH_BACKEND" = true ]; then
    if check_service_running "graph" "$GRAPH_BACKEND_PORT"; then
      addp_dev_prepare_database graph || exit 1
      python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" graph graph backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-graph" &
      GRAPH_PID=$!
      echo $GRAPH_PID > .dev-pids/graph.pid
      BACKEND_STARTS+=("graph:$GRAPH_PID")
    else
      GRAPH_PID=$(cat .dev-pids/graph.pid 2>/dev/null)
    fi
  fi

  if [ "$START_INFERENCE_BACKEND" = true ]; then
    if check_service_running "inference" "${INFERENCE_BACKEND_PORT:-8191}"; then
      addp_dev_prepare_database inference || exit 1
      python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" inference inference backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-inference" &
      INFERENCE_PID=$!
      echo $INFERENCE_PID > .dev-pids/inference.pid
      BACKEND_STARTS+=("inference:$INFERENCE_PID")
    else
      INFERENCE_PID=$(cat .dev-pids/inference.pid 2>/dev/null)
    fi
  fi

  # 每个模块独立等待自己的 Backend，就绪后启动该模块 Worker。
  if [ "$START_META_WORKER" = true ]; then
    start_module_workers meta "$META_PID" "$META_BACKEND_PORT" "${META_WORKER_UNITS[@]}" &
    HEALTH_CHECK_PIDS+=($!)
  fi
  if [ "$START_QUALITY_WORKER" = true ]; then
    start_module_workers quality "$QUALITY_PID" "$QUALITY_BACKEND_PORT" "${QUALITY_WORKER_UNITS[@]}" &
    HEALTH_CHECK_PIDS+=($!)
  fi
  if [ "$START_SECURITY_WORKER" = true ]; then
    start_module_workers security "$SECURITY_PID" "$SECURITY_BACKEND_PORT" security-worker &
    HEALTH_CHECK_PIDS+=($!)
  fi
  TRANSFER_WORKERS=()
  [ "$START_TRANSFER_BOUNDED_WORKER" != true ] || TRANSFER_WORKERS+=("${TRANSFER_BOUNDED_WORKER_UNITS[@]}")
  [ "$START_TRANSFER_CONTINUOUS_WORKER" != true ] || TRANSFER_WORKERS+=("${TRANSFER_CONTINUOUS_WORKER_UNITS[@]}")
  if [ "${#TRANSFER_WORKERS[@]}" -gt 0 ]; then
    start_module_workers transfer "$TRANSFER_PID" "$TRANSFER_BACKEND_PORT" "${TRANSFER_WORKERS[@]}" &
    HEALTH_CHECK_PIDS+=($!)
  fi

  end_start_listener_batch
  echo -e "  ${GREEN}✓ 所有服务已启动，等待健康检查...${NC}"
fi

if [ "$START_MANAGER_BACKEND" = true ] && [ "$EXACT_PROCESS" != true ]; then
  echo "启动 Raster Mosaic Runtime..."
  source "${SCRIPT_DIR}/raster-mosaic-runtime.sh"
  if check_service_running "raster-mosaic-runtime" "$RASTER_MOSAIC_RUNTIME_PORT"; then
    if (addp_prepare_python_environment && addp_prepare_raster_mosaic_runtime); then
      (addp_prepare_python_environment && addp_launch_raster_mosaic_runtime) || exit 1
      RASTER_MOSAIC_RUNTIME_PID=$(cat .dev-pids/raster-mosaic-runtime.pid)
    else
      echo -e "${YELLOW}⚠️  Raster Mosaic Runtime 准备失败，已跳过启动；Manager 主服务继续启动。${NC}"
    fi
  else
    RASTER_MOSAIC_RUNTIME_PID=$(cat .dev-pids/raster-mosaic-runtime.pid 2>/dev/null)
    addp_wait_raster_mosaic_runtime "$RASTER_MOSAIC_RUNTIME_PID" "$RASTER_MOSAIC_RUNTIME_PORT" || exit 1
  fi
fi

# ============================================================
# Phase 3: 并行等待所有 Backends 健康检查
# ============================================================
if [ "$START_MANAGER_BACKEND" = true ] || [ "$START_META_BACKEND" = true ] || [ "$START_TRANSFER_BACKEND" = true ] || [ "$START_ORCHESTRATOR_BACKEND" = true ] || [ "$START_DEVELOP_BACKEND" = true ] || [ "$START_SERVICE_BACKEND" = true ] || [ "$START_MONITOR_BACKEND" = true ] || [ "$START_STANDARD_BACKEND" = true ] || [ "$START_MODEL_BACKEND" = true ] || [ "$START_QUALITY_BACKEND" = true ] || [ "$START_SECURITY_BACKEND" = true ] || [ "$START_ASSET_BACKEND" = true ] || [ "$START_INFERENCE_BACKEND" = true ] || [ "$START_CATALOG_BACKEND" = true ] || [ "$START_WORKBENCH_BACKEND" = true ] || [ "$START_ONTOLOGY_BACKEND" = true ] || [ "$START_PORTAL_BACKEND" = true ] || [ "$START_GRAPH_BACKEND" = true ]; then
  echo "  [3/3] 并行健康检查..."
  # 已排入的 Worker 任务同时负责所属 Backend 的就绪检查。
  if [ "$START_MANAGER_BACKEND" = true ]; then
    if [ "$WAIT_LIVE" = true ]; then
      (
        WAIT_COUNT=0
        until curl -f "http://localhost:${MANAGER_BACKEND_PORT}/health/live" > /dev/null 2>&1; do
          sleep 1
          WAIT_COUNT=$((WAIT_COUNT + 1))
          if [ "$WAIT_COUNT" -ge "$MAX_WAIT" ]; then
            echo -e "${RED}✗ Manager Backend 启动超时${NC}"
            echo "查看日志: tail -f logs/runtime/manager/*/*.jsonl"
            exit 1
          fi
        done
      ) &
    else
      wait_backend_ready manager "${MANAGER_PID:-}" "$MANAGER_BACKEND_PORT" "Manager Backend" &
    fi
    HEALTH_CHECK_PIDS+=($!)
  fi

  if [ "$START_META_BACKEND" = true ] && [ "$START_META_WORKER" != true ]; then
    wait_backend_ready meta "${META_PID:-}" "$META_BACKEND_PORT" "Meta Backend" &
    HEALTH_CHECK_PIDS+=($!)
  fi

  if [ "$START_TRANSFER_BACKEND" = true ] && [ "${#TRANSFER_WORKERS[@]}" -eq 0 ]; then
    wait_backend_ready transfer "${TRANSFER_PID:-}" "$TRANSFER_BACKEND_PORT" "Transfer Backend" &
    HEALTH_CHECK_PIDS+=($!)
  fi

  if [ "$START_ORCHESTRATOR_BACKEND" = true ]; then
    wait_backend_ready orchestrator "${ORCHESTRATOR_PID:-}" "$ORCHESTRATOR_BACKEND_PORT" "Orchestrator Backend" &
    HEALTH_CHECK_PIDS+=($!)
  fi

  if [ "$START_DEVELOP_BACKEND" = true ]; then
    wait_backend_ready develop "${DEVELOP_PID:-}" "$DEVELOP_BACKEND_PORT" "Develop Backend" &
    HEALTH_CHECK_PIDS+=($!)
  fi

  if [ "$START_SERVICE_BACKEND" = true ]; then
    wait_backend_ready service "${SERVICE_PID:-}" "$SERVICE_BACKEND_PORT" "Service Backend" &
    HEALTH_CHECK_PIDS+=($!)
  fi

  if [ "$START_MONITOR_BACKEND" = true ]; then
    wait_backend_ready monitor "${MONITOR_PID:-}" "$MONITOR_BACKEND_PORT" "Monitor Backend" &
    HEALTH_CHECK_PIDS+=($!)
  fi

  if [ "$START_STANDARD_BACKEND" = true ]; then
    wait_backend_ready standard "${STANDARD_PID:-}" "$STANDARD_BACKEND_PORT" "Standard Backend" &
    HEALTH_CHECK_PIDS+=($!)
  fi

  if [ "$START_MODEL_BACKEND" = true ]; then
    wait_backend_ready model "${MODEL_PID:-}" "$MODEL_BACKEND_PORT" "Model Backend" &
    HEALTH_CHECK_PIDS+=($!)
  fi

  if [ "$START_QUALITY_BACKEND" = true ] && [ "$START_QUALITY_WORKER" != true ]; then
    wait_backend_ready quality "${QUALITY_PID:-}" "$QUALITY_BACKEND_PORT" "Quality Backend" &
    HEALTH_CHECK_PIDS+=($!)
  fi

  if [ "$START_SECURITY_BACKEND" = true ] && [ "$START_SECURITY_WORKER" != true ]; then
    wait_backend_ready security "${SECURITY_PID:-}" "$SECURITY_BACKEND_PORT" "Security Backend" &
    HEALTH_CHECK_PIDS+=($!)
  fi

  if [ "$START_ASSET_BACKEND" = true ]; then
    wait_backend_ready asset "${ASSET_PID:-}" "$ASSET_BACKEND_PORT" "Asset Backend" &
    HEALTH_CHECK_PIDS+=($!)
  fi

  if [ "$START_INFERENCE_BACKEND" = true ]; then
    wait_backend_ready inference "${INFERENCE_PID:-}" "${INFERENCE_BACKEND_PORT:-8191}" "Inference Backend" &
    HEALTH_CHECK_PIDS+=($!)
  fi

  if [ "$START_CATALOG_BACKEND" = true ]; then
    wait_backend_ready catalog "${CATALOG_PID:-}" "$CATALOG_BACKEND_PORT" "Catalog Backend" &
    HEALTH_CHECK_PIDS+=($!)
  fi

  if [ "$START_WORKBENCH_BACKEND" = true ]; then
    wait_backend_ready workbench "${WORKBENCH_PID:-}" "$WORKBENCH_BACKEND_PORT" "Workbench Backend" &
    HEALTH_CHECK_PIDS+=($!)
  fi

  if [ "$START_ONTOLOGY_BACKEND" = true ]; then
    wait_backend_ready ontology "${ONTOLOGY_PID:-}" "$ONTOLOGY_BACKEND_PORT" "Ontology Backend" 5 >&2 &
    HEALTH_CHECK_PIDS+=($!)
  fi

  if [ "$START_PORTAL_BACKEND" = true ]; then
    wait_backend_ready portal "${PORTAL_PID:-}" "$PORTAL_BACKEND_PORT" "Portal Backend" &
    HEALTH_CHECK_PIDS+=($!)
  fi

  if [ "$START_GRAPH_BACKEND" = true ]; then
    wait_backend_ready graph "${GRAPH_PID:-}" "$GRAPH_BACKEND_PORT" "Graph Backend" &
    HEALTH_CHECK_PIDS+=($!)
  fi

  HEALTH_CHECK_FAILED=false
  for pid in "${HEALTH_CHECK_PIDS[@]}"; do
    if ! wait "$pid"; then
      HEALTH_CHECK_FAILED=true
    fi
  done
  if [ "$HEALTH_CHECK_FAILED" = true ]; then
    echo -e "${RED}✗ 一个或多个后端未达到目标健康状态${NC}"
    exit 1
  fi

  echo ""
fi
# 父进程从已通过健康检查的启动任务回收 Worker PID。
if [ "$START_META_WORKER" = true ]; then
  META_WORKER_PID=''
  for unit in "${META_WORKER_UNITS[@]}"; do
    worker_pid=$(cat ".dev-pids/${unit}.pid")
    META_WORKER_PID="${META_WORKER_PID:+$META_WORKER_PID,}$worker_pid"
    BACKEND_STARTS+=("$unit:$worker_pid")
  done
fi
TRANSFER_BOUNDED_WORKER_PID=''
TRANSFER_CONTINUOUS_WORKER_PID=''
for unit in "${TRANSFER_WORKERS[@]}"; do
  worker_pid=$(cat ".dev-pids/${unit}.pid")
  case "$unit" in
    transfer-bounded-worker-*) TRANSFER_BOUNDED_WORKER_PID="${TRANSFER_BOUNDED_WORKER_PID:+$TRANSFER_BOUNDED_WORKER_PID,}$worker_pid" ;;
    transfer-continuous-worker-*) TRANSFER_CONTINUOUS_WORKER_PID="${TRANSFER_CONTINUOUS_WORKER_PID:+$TRANSFER_CONTINUOUS_WORKER_PID,}$worker_pid" ;;
  esac
  BACKEND_STARTS+=("$unit:$worker_pid")
done
if [ "$START_QUALITY_WORKER" = true ]; then
  QUALITY_WORKER_PID=''
  for unit in "${QUALITY_WORKER_UNITS[@]}"; do
    worker_pid=$(cat ".dev-pids/${unit}.pid")
    QUALITY_WORKER_PID="${QUALITY_WORKER_PID:+$QUALITY_WORKER_PID,}$worker_pid"
    BACKEND_STARTS+=("$unit:$worker_pid")
  done
fi
for worker_spec in "security-worker|$START_SECURITY_WORKER|SECURITY_WORKER_PID"; do
  IFS='|' read -r worker_name worker_selected worker_pid_var <<< "$worker_spec"
  if [ "$worker_selected" = true ]; then
    worker_pid=$(cat ".dev-pids/${worker_name}.pid")
    printf -v "$worker_pid_var" '%s' "$worker_pid"
    BACKEND_STARTS+=("$worker_name:$worker_pid")
  fi
done
echo "  Manager Backend:    PID $MANAGER_PID (http://localhost:${MANAGER_BACKEND_PORT})"
echo "  Meta Backend:       PID $META_PID (http://localhost:${META_BACKEND_PORT})"
echo "  Transfer Backend:   PID $TRANSFER_PID (http://localhost:${TRANSFER_BACKEND_PORT})"
echo "  Orchestrator Backend: PID $ORCHESTRATOR_PID (http://localhost:${ORCHESTRATOR_BACKEND_PORT})"
echo "  Develop Backend:    PID $DEVELOP_PID (http://localhost:${DEVELOP_BACKEND_PORT})"
echo "  Service Backend:    PID $SERVICE_PID (http://localhost:${SERVICE_BACKEND_PORT})"
echo "  Workbench Backend:  PID $WORKBENCH_PID (http://localhost:${WORKBENCH_BACKEND_PORT})"
echo "  Meta Worker:        PID $META_WORKER_PID"
echo "  Quality Worker:     PID $QUALITY_WORKER_PID"
echo "  Transfer Bounded Worker: PID $TRANSFER_BOUNDED_WORKER_PID"
echo "  Transfer Continuous Worker: PID $TRANSFER_CONTINUOUS_WORKER_PID"
echo ""

# 快照后端口仍可能被其他进程抢占；HTTP 成功不能掩盖新进程退出。
if [ "${#BACKEND_STARTS[@]}" -gt 0 ]; then
  require_started_backends || exit 1
  echo -e "${GREEN}✓ 后端就绪检查通过，选定 Worker 进程存活${NC}"
fi

if [[ "${backend_only:-false}" == true ]]; then
  addp_dev_background_check || echo '⚠ 后台检查未完成，请核对注册状态' >&2
  echo "✓ 单后端 $SELECTED_MODULE 就绪，未换载前端、Worker 或 Runtime"
  exit 0
fi

# DuckDB 等 Runtime 保留现有 Go 后端就绪前置条件。
start_runtime_duckdb() (
  # Keep only DuckDB's identity in this shell, unexported during setup and probes.
  export -n DUCKDB_SERVICE_CLIENT_SECRET || exit 1
  addp_clear_node_service_credentials || exit 1
  echo -e "${YELLOW}Step 3.5/5: 准备并启动 DuckDB Federated Query Runtime${NC}"
  if curl -fsS "http://localhost:${DUCKDB_RUNTIME_PORT}/health" > /dev/null 2>&1; then
    DUCKDB_LISTENER_PID=$(lsof -ti :"${DUCKDB_RUNTIME_PORT}" -sTCP:LISTEN 2>/dev/null | head -1)
    DUCKDB_MANAGED_PID=$(cat .dev-pids/duckdb.pid 2>/dev/null || true)
    DUCKDB_LISTENER_COMMAND=$(ps -p "${DUCKDB_LISTENER_PID}" -o command= 2>/dev/null || true)
    if [ -n "$DUCKDB_MANAGED_PID" ] && [ "$DUCKDB_LISTENER_PID" = "$DUCKDB_MANAGED_PID" ] &&
      echo "$DUCKDB_LISTENER_COMMAND" | grep -qE '(^|/)addp-duckdb([[:space:]]|$)'; then
      DUCKDB_PID=$DUCKDB_MANAGED_PID
      echo "复用已就绪的本地 DuckDB Runtime (PID: $DUCKDB_PID)"
    else
      echo -e "${RED}✗ 端口 ${DUCKDB_RUNTIME_PORT} 上存在非 dev 脚本管理的 DuckDB Runtime${NC}"
      echo -e "${YELLOW}  监听进程: ${DUCKDB_LISTENER_COMMAND:-unknown} (PID: ${DUCKDB_LISTENER_PID:-unknown})${NC}"
      echo -e "${YELLOW}  开发模式只启动本地二进制；如为镜像实例，请先执行: docker compose stop duckdb-engine${NC}"
      exit 1
    fi
  else
    DUCKDB_EXTENSION_DIRECTORY="${DUCKDB_EXTENSION_DIRECTORY:-.cache/duckdb/extensions}"
    if [[ "$DUCKDB_EXTENSION_DIRECTORY" != /* ]]; then
      DUCKDB_EXTENSION_DIRECTORY="${PROJECT_ROOT}/${DUCKDB_EXTENSION_DIRECTORY}"
    fi
    export DUCKDB_EXTENSION_DIRECTORY

    echo "准备 DuckDB 扩展: ${DUCKDB_EXTENSION_DIRECTORY}"
    .dev-bins/addp-duckdb-prepare --output "${DUCKDB_EXTENSION_DIRECTORY}"

    if ! check_service_running "duckdb" "$DUCKDB_RUNTIME_PORT"; then
      echo -e "${RED}✗ DuckDB Runtime 端口已占用但健康检查失败${NC}"
      exit 1
    fi
    (export DUCKDB_SERVICE_CLIENT_SECRET && exec .dev-bins/addp-duckdb) > logs/duckdb-runtime.log 2> logs/duckdb-runtime-stderr.log &
    DUCKDB_PID=$!
    echo "$DUCKDB_PID" > .dev-pids/duckdb.pid
  fi

  echo -n "等待 DuckDB Runtime 就绪"
  WAIT_COUNT=0
  until curl -f "http://localhost:${DUCKDB_RUNTIME_PORT}/health" > /dev/null 2>&1; do
    echo -n "."
    sleep 1
    WAIT_COUNT=$((WAIT_COUNT + 1))
    if [ "$WAIT_COUNT" -ge "$MAX_WAIT" ]; then
      echo ""
      echo -e "${RED}✗ DuckDB Runtime 启动超时${NC}"
      echo "查看日志: tail -f logs/duckdb-runtime-stderr.log"
      exit 1
    fi
  done
  echo ""
  echo -e "${GREEN}✓ DuckDB Runtime 就绪 (PID: ${DUCKDB_PID}, 端口: ${DUCKDB_RUNTIME_PORT})${NC}"
  echo ""
)

start_runtime_geopython() (
  addp_prepare_python_environment || exit 1
  source "${SCRIPT_DIR}/geopython-workflow.sh"
  addp_prepare_geopython_workflow || exit 1
  if check_service_running "geopython-workflow-engine" "$GEOPYTHON_WORKFLOW_PORT"; then
    addp_launch_geopython_workflow || exit 1
  fi
)

start_runtime_math() (
  addp_prepare_python_environment || exit 1
  echo -e "${BLUE}Step 4.2/5: 启动 Math Workflow Engine${NC}"

# 检查并创建虚拟环境（幂等）
NEED_INSTALL=false
if [ ! -d "engines/math-workflow/venv" ]; then
    echo "首次启动，创建 Python 虚拟环境..."
    cd engines/math-workflow
    # 使用智能 Python 选择（优先 3.11）
    SELECTED_PYTHON=$(select_python)
    PYTHON_VER=$($SELECTED_PYTHON --version)
    echo "  使用 $PYTHON_VER"
    $SELECTED_PYTHON -m venv venv
    NEED_INSTALL=true
else
    # 检查关键依赖是否已安装
    if ! ./engines/math-workflow/venv/bin/python -c "import flask, addp_common.workflow_runtime" &> /dev/null; then
        echo "检测到虚拟环境缺少依赖，重新安装..."
        cd engines/math-workflow
        NEED_INSTALL=true
    else
        echo "虚拟环境已存在且依赖完整，跳过安装"
    fi
fi

if [ "$NEED_INSTALL" = true ]; then
    # 使用 pip 安装依赖
    echo "使用 pip 安装依赖..."

    # 构建 pip 安装命令（支持镜像源配置）
    PIP_CMD="./venv/bin/python -m pip install"
    if [ -n "$PIP_INDEX_URL" ]; then
        echo "  使用镜像源: $PIP_INDEX_URL"
        PIP_CMD="$PIP_CMD -i $PIP_INDEX_URL"
        if [ -n "$PIP_TRUSTED_HOST" ]; then
            PIP_CMD="$PIP_CMD --trusted-host $PIP_TRUSTED_HOST"
        fi
    fi

    # 升级 pip 并安装依赖
    addp_with_python_dependency_lock "$ROOT_DIR" $PIP_CMD --upgrade pip
    addp_with_python_dependency_lock "$ROOT_DIR" $PIP_CMD -r requirements.txt
    addp_with_python_dependency_lock "$ROOT_DIR" $PIP_CMD -e ../../common-python

    if [ $? -eq 0 ]; then
        echo -e "${GREEN}✓ Python 依赖安装完成${NC}"
    else
        echo -e "${RED}✗ Python 依赖安装失败${NC}"
        exit 1
    fi
    cd ../..
fi

# 启动 Math Workflow Engine
if check_service_running "math-workflow-engine" "$MATH_WORKFLOW_PORT"; then
  echo "启动 Math Workflow Engine..."
  cd engines/math-workflow

  # 设置环境变量
  export PORT=$MATH_WORKFLOW_PORT
  # 直接使用虚拟环境的 Python
  ./venv/bin/python api_server.py > ../../logs/math-workflow-engine.log 2> ../../logs/math-workflow-engine-stderr.log &
  MATH_WORKFLOW_PID=$!
  echo $MATH_WORKFLOW_PID > ../../.dev-pids/math-workflow-engine.pid
  cd ../..

  echo -e "${GREEN}✓ Math Workflow Engine 已启动 (PID: $MATH_WORKFLOW_PID)${NC}"

  # 等待服务就绪
  echo -n "  等待服务就绪"
  MAX_WAIT=60
  WAIT_COUNT=0
  while ! curl -fsS --max-time 2 http://localhost:${MATH_WORKFLOW_PORT}/health > /dev/null 2>&1; do
    sleep 1
    echo -n "."
    WAIT_COUNT=$((WAIT_COUNT + 1))
    if [ $WAIT_COUNT -ge $MAX_WAIT ]; then
      echo -e " ${RED}✗${NC}"
      echo -e "${RED}✗ Math Workflow Engine 启动超时（60秒）${NC}"
      echo -e "${YELLOW}查看日志: tail -f logs/math-workflow-engine.log${NC}"
      echo -e "${YELLOW}或检查错误: tail -f logs/math-workflow-engine-stderr.log${NC}"
      exit 1
    fi
  done
  echo -e " ${GREEN}✓${NC}"
  echo -e "${GREEN}✓ Math Workflow Engine 就绪 (http://localhost:${MATH_WORKFLOW_PORT})${NC}"
else
  MATH_WORKFLOW_PID=$(cat .dev-pids/math-workflow-engine.pid 2>/dev/null)
  echo -e "${GREEN}✓ Math Workflow Engine 已在运行 (PID: $MATH_WORKFLOW_PID)${NC}"
fi
  echo ""
)

start_runtime_model3d() (
  addp_prepare_python_environment || exit 1
  echo -e "${BLUE}Step 4.3/5: 启动原生 Model3D Workflow Engine${NC}"
  source "$ROOT_DIR/scripts/dev/model3d-workflow.sh"
  addp_prepare_model3d_workflow || exit 1
  if addp_dev_owned_listener model3d-workflow-engine "$MODEL3D_WORKFLOW_PORT"; then
    curl --noproxy '*' --max-time 2 -fsS "http://127.0.0.1:$MODEL3D_WORKFLOW_PORT/health" |
      python3 -c 'import json,sys; sys.exit(0 if json.load(sys.stdin).get("status") == "healthy" else 1)' || exit 1
    echo '✓ 复用当前工作区的原生 Model3D 服务'
  else
    addp_launch_model3d_workflow || exit 1
  fi
)

start_runtime_pointcloud() (
  addp_prepare_python_environment || exit 1
  echo -e "${BLUE}Step 4.4/5: 启动原生 PointCloud Workflow Engine${NC}"
  source "$ROOT_DIR/scripts/dev/pointcloud-workflow.sh"
  addp_prepare_pointcloud_workflow || exit 1
  if addp_dev_owned_listener pointcloud-workflow-engine "$POINTCLOUD_WORKFLOW_PORT"; then
    curl --max-time 2 -fsS "http://127.0.0.1:$POINTCLOUD_WORKFLOW_PORT/health" |
      python3 -c 'import json,sys; sys.exit(0 if json.load(sys.stdin).get("status") == "healthy" else 1)' || exit 1
    echo '✓ 复用当前工作区的原生 PointCloud 服务'
  else
    addp_launch_pointcloud_workflow || exit 1
  fi
)

start_runtime_document() (
  addp_prepare_python_environment || exit 1
  echo -e "${BLUE}Step 4.44/5: 启动原生 Document Workflow Engine${NC}"
  source "$ROOT_DIR/scripts/dev/document-workflow.sh"
  addp_prepare_document_workflow || exit 1
  if addp_dev_owned_listener document-workflow-engine "$DOCUMENT_WORKFLOW_PORT"; then
    echo '✓ 复用当前工作区的原生 Document 服务'
  else
    addp_launch_document_workflow || exit 1
  fi
)

start_runtime_ai() (
  addp_prepare_python_environment || exit 1
  source "$ROOT_DIR/scripts/dev/ai-workflow.sh"
  addp_start_ai_workflow || exit 1
)

start_runtime_supermap() (
  echo -e "${BLUE}Step 4.45/5: 启动 SuperMap Workflow Engine${NC}"

start_supermap_workflow_engine_process() {
  bash "${SCRIPT_DIR}/supermap-workflow.sh"
  SUPERMAP_WORKFLOW_PID=$(cat .dev-pids/supermap-workflow-engine.pid 2>/dev/null || echo supermap-workflow-engine)
}

if curl -s "http://localhost:${SUPERMAP_WORKFLOW_PORT}/health" 2>/dev/null | grep -q '"service":"supermap-workflow-engine"'; then
  if docker ps --filter "name=^/supermap-workflow-engine$" --format '{{.Names}}' 2>/dev/null | grep -qx "supermap-workflow-engine"; then
    if curl -s "http://localhost:${SUPERMAP_WORKFLOW_PORT}/health" | grep -q '"status":"healthy"'; then
      SUPERMAP_WORKFLOW_PID=$(cat .dev-pids/supermap-workflow-engine.pid 2>/dev/null || echo supermap-workflow-engine)
      echo -e "${GREEN}✓ SuperMap Workflow Engine Docker runtime 已在运行 (${SUPERMAP_WORKFLOW_PID})${NC}"
    else
      echo -e "${YELLOW}⚠️  SuperMap Workflow Engine 当前不是 healthy，重建 Docker runtime${NC}"
      start_supermap_workflow_engine_process
    fi
  else
    echo -e "${RED}✗ ${SUPERMAP_WORKFLOW_PORT} 上运行着非受管 SuperMap Workflow Engine，请先停止该进程${NC}"
    exit 1
  fi
elif check_service_running "supermap-workflow-engine" "$SUPERMAP_WORKFLOW_PORT"; then
  start_supermap_workflow_engine_process
else
  occupying_pid=$(lsof -ti :${SUPERMAP_WORKFLOW_PORT} -sTCP:LISTEN 2>/dev/null || true)
  occupying_cmd=$(ps -p "$occupying_pid" -o command= 2>/dev/null || true)
  echo -e "${RED}✗ SuperMap Workflow Engine 端口 ${SUPERMAP_WORKFLOW_PORT} 被占用，无法启动 Docker runtime${NC}"
  echo -e "${YELLOW}  进程: $(echo "$occupying_cmd" | cut -c1-80)${NC}"
  exit 1
fi
  echo ""
)

start_runtime_spark() (
  addp_prepare_python_environment || exit 1
  source "${SCRIPT_DIR}/spark-workflow.sh"
  if check_service_running "spark-workflow-engine" "$SPARK_WORKFLOW_PORT"; then
    addp_start_spark_workflow
  fi
  SPARK_WORKFLOW_PID=$(cat "${ROOT_DIR}/.dev-pids/spark-workflow-engine.pid")
)

start_jupyter_engine_compose() (
  set -e
  local tag="$1" compose_attempt launcher_health
  for compose_attempt in $(seq 1 3); do
    if IMAGE_TAG="$tag" docker compose -f docker-compose.runtimes.yml -f scripts/dev/docker-compose.jupyter.yml \
        up -d --wait --wait-timeout 120 --no-build --pull never jupyter-engine; then
      return 0
    fi
    launcher_health="$(docker inspect --format '{{if .State.Health}}{{.State.Health.Status}}{{end}}' jupyter-launcher 2>/dev/null || true)"
    if [ "$compose_attempt" -eq 3 ] || { [ "$launcher_health" != "starting" ] && [ "$launcher_health" != "unhealthy" ]; }; then
      echo "✗ Jupyter launcher 依赖未就绪，已尝试 ${compose_attempt} 次" >&2
      return 1
    fi
    echo "⚠ Jupyter launcher 仍在健康检查，${compose_attempt}/3 次启动失败，5 秒后重试" >&2
    sleep 5
  done
)

start_runtime_jupyter() (
  set -e
  local container current
  if addp_dev_owned_listener jupyter-api-server "$JUPYTER_API_PORT"; then
    curl --noproxy '*' -fsS --max-time 5 "http://127.0.0.1:$JUPYTER_API_PORT/health" >/dev/null
    echo "✓ 复用当前工作区的 Jupyter 容器"
    return
  fi
  for container in jupyter-engine jupyter-launcher; do
    if docker container inspect "$container" >/dev/null 2>&1; then
      echo "✗ 已有 $container，请核对工作区归属并通过标准生命周期停止原实例" >&2
      return 1
    fi
  done
  if addp_dev_port_busy "$JUPYTER_API_PORT" || { [ -f .dev-pids/jupyter-api-server.pid ] && read -r current < .dev-pids/jupyter-api-server.pid &&
       [[ "$current" =~ ^[0-9]+$ ]] && kill -0 "$current" 2>/dev/null; }; then
    echo "✗ 发现已有 Jupyter 监听或原生进程，请先通过标准生命周期停止" >&2
    return 1
  fi
  local tag="jupyter-dev"
  make build-images IMAGE_BUILD_ARGS="--verify --services jupyter-engine --tag $tag"
  start_jupyter_engine_compose "$tag"
  addp_dev_owned_listener jupyter-api-server "$JUPYTER_API_PORT"
  echo jupyter-engine > .dev-pids/jupyter-api-server.pid
)

start_runtime_copilot() (
  addp_prepare_python_environment || exit 1
  echo -e "${YELLOW}Step 5/6: 启动 Copilot Backend...${NC}"

# 正在运行的服务只复用；不能在检查 PID/端口之前改写其环境。
if check_service_running "copilot-backend" "$COPILOT_BACKEND_PORT"; then
  addp_prepare_python_backend "$ROOT_DIR" copilot || exit 1
  (export ADDP_DATABASE_RUNTIME_USER ADDP_DATABASE_RUNTIME_PASSWORD ADDP_DATABASE_DEPLOY_USER ADDP_DATABASE_DEPLOY_PASSWORD
   addp_dev_prepare_database copilot) || exit 1
  addp_prepare_python_build_identity "$ROOT_DIR" copilot || exit 1
  echo "启动 Copilot Backend..."
  cd copilot/backend

  # 设置环境变量
  export PORT=$COPILOT_BACKEND_PORT
  # SYSTEM_URL 已由 generate_service_urls() 自动生成

  # 直接使用虚拟环境的 Python
  (export COPILOT_SERVICE_CLIENT_SECRET ADDP_DATABASE_RUNTIME_USER ADDP_DATABASE_RUNTIME_PASSWORD && exec python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" copilot copilot backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" ./venv/bin/python main.py) &
  COPILOT_PID=$!
  echo $COPILOT_PID > ../../.dev-pids/copilot-backend.pid
  cd ../..

  echo -e "${GREEN}✓ Copilot Backend 已启动 (PID: $COPILOT_PID)${NC}"

  # 等待健康检查通过
  echo -n "等待 Copilot Backend 就绪..."
  WAIT_COUNT=0
  MAX_WAIT=60
  until curl -f http://localhost:${COPILOT_BACKEND_PORT}/health/ready > /dev/null 2>&1; do
    echo -n "."
    sleep 1
    WAIT_COUNT=$((WAIT_COUNT + 1))
    if [ $WAIT_COUNT -ge $MAX_WAIT ]; then
      echo -e " ${RED}✗${NC}"
      echo -e "${RED}✗ Copilot Backend 启动超时（60秒）${NC}"
      echo -e "${YELLOW}查看日志: tail -f logs/runtime/copilot/*/*.jsonl${NC}"
      echo -e "${YELLOW}或检查错误: tail -f logs/runtime/copilot/*/*.jsonl${NC}"
      exit 1
    fi
  done
  echo -e " ${GREEN}✓${NC}"
    echo -e "${GREEN}✓ Copilot Backend 就绪 (http://localhost:${COPILOT_BACKEND_PORT})${NC}"
else
  COPILOT_PID=$(cat .dev-pids/copilot-backend.pid 2>/dev/null)
  echo -e "${GREEN}✓ Copilot Backend 已在运行 (PID: $COPILOT_PID)${NC}"
fi
  echo ""
)

start_runtime_agent() (
  addp_prepare_python_environment || exit 1
  echo -e "${YELLOW}Step 5b: 启动 Agent Backend...${NC}"

  if check_service_running "agent-backend" "$AGENT_BACKEND_PORT"; then
    addp_prepare_python_backend "$ROOT_DIR" agent || exit 1
    (export ADDP_DATABASE_RUNTIME_USER ADDP_DATABASE_RUNTIME_PASSWORD ADDP_DATABASE_DEPLOY_USER ADDP_DATABASE_DEPLOY_PASSWORD
     addp_dev_prepare_database agent) || exit 1
    addp_prepare_python_build_identity "$ROOT_DIR" agent || exit 1
    echo "启动 Agent Backend..."
    cd agent/backend
    export PORT=$AGENT_BACKEND_PORT
    # 使用 main.py 绝对路径启动，便于停止脚本核对进程身份。
    (export AGENT_SERVICE_CLIENT_SECRET ADDP_DATABASE_RUNTIME_USER ADDP_DATABASE_RUNTIME_PASSWORD && exec python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" agent agent backend "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" ./venv/bin/python "${PROJECT_ROOT}/agent/backend/main.py") &
    AGENT_PID=$!
    echo $AGENT_PID > ../../.dev-pids/agent-backend.pid
    cd ../..

    echo -e "${GREEN}✓ Agent Backend 已启动 (PID: $AGENT_PID)${NC}"

    echo -n "等待 Agent Backend 就绪..."
    WAIT_COUNT=0
    MAX_WAIT=60
    until curl -f http://localhost:${AGENT_BACKEND_PORT}/health/ready > /dev/null 2>&1; do
      echo -n "."
      sleep 1
      WAIT_COUNT=$((WAIT_COUNT + 1))
      if [ $WAIT_COUNT -ge $MAX_WAIT ]; then
        echo -e " ${RED}✗${NC}"
        echo -e "${RED}✗ Agent Backend 启动超时（60秒）${NC}"
        echo -e "${YELLOW}查看日志: tail -f logs/runtime/agent/*/*.jsonl${NC}"
        echo -e "${YELLOW}或检查错误: tail -f logs/runtime/agent/*/*.jsonl${NC}"
        exit 1
      fi
    done
    echo -e " ${GREEN}✓${NC}"
    echo -e "${GREEN}✓ Agent Backend 就绪 (http://localhost:${AGENT_BACKEND_PORT})${NC}"
  else
    AGENT_PID=$(cat .dev-pids/agent-backend.pid 2>/dev/null)
    echo -e "${GREEN}✓ Agent Backend 已在运行 (PID: $AGENT_PID)${NC}"
  fi
  echo ""
)

start_runtime_knowledge() (
  local pidfile="$ROOT_DIR/.dev-pids/knowledge-backend.pid" pid
  if check_service_running knowledge-backend "$KNOWLEDGE_BACKEND_PORT"; then
    addp_prepare_python_environment || exit 1
    addp_prepare_python_backend "$ROOT_DIR" knowledge || exit 1
    addp_prepare_python_build_identity "$ROOT_DIR" knowledge || exit 1
    cd "$ROOT_DIR/knowledge/backend" || exit 1
    # generate_service_urls 自动生成的 Manager 地址不能覆盖显式选择的 System 取件通道。
    if [ -z "${KNOWLEDGE_READER:-}" ]; then
      unset MANAGER_URL GRPC_AUTH_TOKEN KNOWLEDGE_SOURCE_URL
    elif [ -n "${KNOWLEDGE_SOURCE_URL:-}" ]; then
      unset MANAGER_URL
    fi
    (
      export SERVICE_HOST=127.0.0.1
      export KNOWLEDGE_SERVICE_CLIENT_SECRET KNOWLEDGE_DSN KNOWLEDGE_SEARCH_KEY
      exec python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" knowledge knowledge backend \
        "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" ./venv/bin/python -m uvicorn main:app \
        --host 127.0.0.1 --port "$KNOWLEDGE_BACKEND_PORT" --lifespan on --no-access-log
    ) &
    pid=$!
    echo "$pid" > "$pidfile"
  else
    pid=$(cat "$pidfile") || exit 1
  fi
  wait_backend_ready knowledge "$pid" "$KNOWLEDGE_BACKEND_PORT" "Knowledge Backend" || exit 1
  addp_dev_owned_listener knowledge-backend "$KNOWLEDGE_BACKEND_PORT" || exit 1
  echo "✓ Knowledge Backend 就绪 (PID: $pid, 端口: $KNOWLEDGE_BACKEND_PORT)"
)

# Runtime 启动阶段：Go 后端就绪后并行执行，完成后才进入 Gateway/前端。
start_selected_runtimes() {
  local tasks=(
    "duckdb|START_DUCKDB|DUCKDB_PID|duckdb"
    "geopython|START_PYTHON_WORKFLOW|GEOPYTHON_WORKFLOW_PID|geopython-workflow-engine"
    "math|START_MATH_WORKFLOW|MATH_WORKFLOW_PID|math-workflow-engine"
    "model3d|START_MODEL3D_WORKFLOW|MODEL3D_WORKFLOW_PID|model3d-workflow-engine"
    "pointcloud|START_POINTCLOUD_WORKFLOW|POINTCLOUD_WORKFLOW_PID|pointcloud-workflow-engine"
    "document|START_DOCUMENT_WORKFLOW|DOCUMENT_WORKFLOW_PID|document-workflow-engine"
    "ai|START_AI_WORKFLOW|AI_WORKFLOW_PID|ai-workflow-engine"
    "supermap|START_SUPERMAP_WORKFLOW|SUPERMAP_WORKFLOW_PID|supermap-workflow-engine"
    "spark|START_SPARK_WORKFLOW|SPARK_WORKFLOW_PID|spark-workflow-engine"
    "jupyter|START_JUPYTER|API_SERVER_PID|jupyter-api-server"
    "copilot|START_COPILOT_BACKEND|COPILOT_PID|copilot-backend"
    "agent|START_AGENT_BACKEND|AGENT_PID|agent-backend"
    "knowledge|START_KNOWLEDGE_BACKEND|KNOWLEDGE_PID|knowledge-backend"
  )
  local task name flag pidvar pidfile
  local task_pids=()
  local task_names=()
  local started=$SECONDS
  local runtime_failures_file="$ROOT_DIR/.dev-state/runtime-failures"
  local required_failure=0 index exit_code selected_optional="" failure_rows=""
  failed_optional_runtimes=""

  # Native workflow runtimes are optional capabilities of the development
  # environment.  Their failure must remain visible, but it must not prevent
  # Gateway and the selected frontends from becoming available.  Python
  # backends remain part of the selected application surface and therefore
  # keep the existing startup barrier.
  runtime_is_optional() {
    case "$1" in
      duckdb|geopython|math|model3d|pointcloud|document|ai|supermap|spark|jupyter)
        return 0 ;;
      *)
        return 1 ;;
    esac
  }

  mkdir -p "$(dirname "$runtime_failures_file")" || return 1

  echo "并行启动 Runtime/Python 服务..."
  for task in "${tasks[@]}"; do
    IFS='|' read -r name flag pidvar pidfile <<< "$task"
    if [ "${!flag}" != true ]; then
      printf -v "$pidvar" '%s' ''
      continue
    fi
    if runtime_is_optional "$name"; then
      selected_optional="$selected_optional $name"
    fi
    (
      task_started=$SECONDS
      "start_runtime_${name}"
      echo "✓ Runtime/Python ${name} 完成 ($((SECONDS - task_started))s)"
    ) &
    task_names+=("$name")
    task_pids+=("$!")
  done

  for index in "${!task_pids[@]}"; do
    if wait "${task_pids[$index]}"; then
      continue
    else
      exit_code=$?
    fi
    name="${task_names[$index]}"
    if runtime_is_optional "$name"; then
      failed_optional_runtimes="${failed_optional_runtimes:+$failed_optional_runtimes }$name"
      printf -v failure_rows '%s%s\texit=%s\n' "$failure_rows" "$name" "$exit_code"
      echo "⚠ Runtime/Python ${name} 启动失败 (PID: ${task_pids[$index]}, 退出码: ${exit_code})，继续启动 Gateway/前端；详情见 ${runtime_failures_file}" >&2
    else
      required_failure=1
      echo "✗ Runtime/Python ${name} 启动失败 (PID: ${task_pids[$index]}, 退出码: ${exit_code})，停止后续 Gateway/前端启动" >&2
    fi
  done
  # 在生命周期锁内合并本次结果。未选中任何可选 Runtime 时不写文件。
  # 即使必选后端失败，已执行的可选项仍要保留准确结果。
  local retained=""
  if [[ -s "$runtime_failures_file" ]]; then
    retained=$(awk -F '\t' -v selected="$selected_optional " 'index(selected, " " $1 " ") == 0' \
      "$runtime_failures_file")
  fi
  if [[ -n "$selected_optional" ]]; then
    if [[ -n "$retained" || -n "$failure_rows" ]]; then
      (
        tmp=$(mktemp "$runtime_failures_file.XXXXXX")
        trap 'rm -f "$tmp"' EXIT
        printf '%s%s' "${retained:+$retained$'\n'}" "$failure_rows" > "$tmp"
        mv -f "$tmp" "$runtime_failures_file"
      )
    else
      rm -f "$runtime_failures_file"
    fi
  fi
  if [[ -n "$retained" ]]; then
    echo "⚠ 仍有本次未复验的可选 Runtime 失败记录，见 $runtime_failures_file" >&2
  fi
  if [ "$required_failure" -ne 0 ]; then
    return 1
  fi
  for task in "${tasks[@]}"; do
    IFS='|' read -r name flag pidvar pidfile <<< "$task"
    [ "${!flag}" = true ] || continue
    if [[ " $failed_optional_runtimes " == *" $name "* ]]; then
      printf -v "$pidvar" '%s' ''
      continue
    fi
    # PID 文件也是 stop.sh 的事实来源；未由脚本管理的复用服务可能没有 PID 文件。
    printf -v "$pidvar" '%s' "$(cat "${ROOT_DIR}/.dev-pids/${pidfile}.pid" 2>/dev/null || true)"
  done
  if [[ -n "$failed_optional_runtimes" ]]; then
    echo "⚠ Runtime/Python 部分未就绪: $failed_optional_runtimes ($((SECONDS - started))s)，继续启动 Gateway/前端" >&2
  elif [[ -z "$retained" && ${#task_pids[@]} -gt 0 ]]; then
    echo "✓ Runtime/Python 全部就绪 ($((SECONDS - started))s)"
  fi
}

report_start_completion() {
  if [[ -n "$failed_optional_runtimes" ]]; then
    echo "⚠ ADDP 开发环境已降级启动，可选 Runtime 未就绪: $failed_optional_runtimes" >&2
  elif [[ -s "$ROOT_DIR/.dev-state/runtime-failures" ]]; then
    echo "⚠ 本次启动完成，仍有可选 Runtime 失败记录未复验" >&2
  else
    echo -e "${GREEN}✓ ADDP 开发环境启动完成！${NC}"
  fi
}

start_selected_runtimes

# 6. 启动 Gateway
if [ "$START_GATEWAY" = true ]; then
  echo -e "${YELLOW}Step 6/7: 启动 Gateway${NC}"

  if check_service_running "gateway" "$GATEWAY_PORT"; then
  build_gateway
  # 重置 PORT 环境变量为 Gateway 的端口
  export PORT=$GATEWAY_PORT
  addp_dev_prepare_database gateway || exit 1
  python3 "${PROJECT_ROOT}/scripts/dev/process-metrics-launch.py" gateway gateway ingress "${PROJECT_ROOT}/.dev-bins/addp-runtime-log" "${PROJECT_ROOT}/.dev-bins/addp-gateway" &
  GATEWAY_PID=$!
  echo $GATEWAY_PID > .dev-pids/gateway.pid

  # 等待 Gateway 就绪
  echo "等待 Gateway 就绪..."
  WAIT_COUNT=0
  until curl -f http://localhost:${GATEWAY_PORT}/health/ready > /dev/null 2>&1; do
    echo -n "."
    sleep 1
    WAIT_COUNT=$((WAIT_COUNT + 1))
    if [ $WAIT_COUNT -ge $MAX_WAIT ]; then
      echo -e "${RED}✗ Gateway 启动超时${NC}"
      echo "查看日志: tail -f logs/runtime/gateway/*/*.jsonl"
      exit 1
    fi
  done
  echo -e "${GREEN}✓ Gateway 就绪 (PID: $GATEWAY_PID)${NC}"
else
  GATEWAY_PID=$(cat .dev-pids/gateway.pid 2>/dev/null)
  echo -e "${GREEN}✓ Gateway 已在运行 (PID: $GATEWAY_PID)${NC}"
fi
  echo ""
else
  echo -e "${YELLOW}Step 6/7: 跳过 Gateway${NC}"
  echo ""
fi

if [ "$EXACT_PROCESS" = true ]; then
  echo -e "${GREEN}✓ Online T4 正式进程已达到目标健康状态: ${SELECTED_MODULE}${NC}"
  exit 0
fi

# 7. 启动前端服务（保持原有并行逻辑）
echo -e "${YELLOW}Step 7/7: 启动前端服务${NC}"

# 创建 PID 目录
mkdir -p .dev-pids

# 等待 HTTP 服务就绪的小工具函数
wait_for_http() {
  local name="$1"
  local url="$2"
  local max_wait="${3:-60}"
  local count=0
  echo "等待 ${name} 就绪 (${url})..."
  until curl -fsS "$url" > /dev/null 2>&1; do
    echo -n "."
    sleep 1
    count=$((count + 1))
    if [ "$count" -ge "$max_wait" ]; then
      echo -e "\n${RED}✗ ${name} 启动超时${NC}"
      return 1
    fi
  done
  echo -e "\n${GREEN}✓ ${name} 就绪${NC}"
}

# 缺依赖时自动安装
ensure_node_modules() {
  local dir="$1"
  local vite_bin="$dir/node_modules/.bin/vite"
  if [ ! -d "$dir/node_modules" ]; then
    echo "检测到 $dir 缺少依赖，执行 npm ci ..."
    addp_install_node_dependencies "$dir"
  fi
  # 某些情况下 node_modules 存在但 devDependencies 未装全，补装一次
  if [ ! -x "$vite_bin" ]; then
    echo "未发现 Vite，可执行文件缺失：$vite_bin"
    echo "在 $dir 通过 npm ci 重新安装依赖 (包含 devDependencies)..."
    addp_install_node_dependencies "$dir"
  fi
  if [ ! -x "$vite_bin" ]; then
    echo -e "${RED}✗ 依赖安装后仍未找到 Vite: $vite_bin${NC}"
    echo "请检查网络代理或手动执行: (cd $dir && npm ci)"
    exit 1
  fi
}

# ============================================================
# 并发启动所有前端服务（Bash 3.2 兼容）
# ============================================================
# The manifest is validated before any frontend process is touched.  A missing
# entry is a startup error instead of a silent Console iframe failure.
python3 "${SCRIPT_DIR}/module-manifest.py" --repository "${ROOT_DIR}" --check || exit 1
FRONTEND_CONFIGS=()
while IFS=$'\t' read -r name flag port_var dir health_path; do
  [ -n "$name" ] || continue
  if [ "${!flag:-false}" = true ]; then
    port="${!port_var:-}"
    [ -n "$port" ] || { echo "✗ ${port_var} 未解析" >&2; exit 1; }
    FRONTEND_CONFIGS+=("${name}:${port}:${dir}:${health_path}")
  fi
done < <(addp_frontend_manifest_rows)

if [ "${#FRONTEND_CONFIGS[@]}" -gt 0 ]; then
  printf '本次前端清单:'
  for config in "${FRONTEND_CONFIGS[@]}"; do
    IFS=':' read -r name port dir health_path <<< "$config"
    printf ' %s(%s)' "$name" "$port"
  done
  printf '\n'
  echo "启动本次清单中的前端，已运行进程复用..."
  begin_start_listener_batch

  # 存储 PIDs（使用临时文件）
  FRONTEND_PID_FILE="/tmp/addp-frontend-pids-$$"
  > "$FRONTEND_PID_FILE"  # 清空文件

# 并发启动所有前端
for config in "${FRONTEND_CONFIGS[@]}"; do
  IFS=':' read -r name port dir health_path <<< "$config"

  # 检查前端服务是否已在运行
  if check_service_running "${name}-frontend" "$port"; then
    # Dependency installation is preparation, not part of the HTTP readiness budget.
    # Keep it in the launcher so a failed npm ci also prevents the health batch.
    addp_dev_check_vite_directory "$ROOT_DIR/$dir" || exit 1
    ensure_node_modules "$dir"
    (
      cd "$dir"
      addp_clear_node_service_credentials || exit 1
      # Background Vite must not read the launching terminal after this script exits.
      npm run dev -- --host "$FRONTEND_BIND_HOST" --port "$port" --strictPort < /dev/null > "../../logs/${name}-frontend.log" 2>&1
    ) &

    pid=$!
    echo "${name}:${pid}" >> "$FRONTEND_PID_FILE"
    echo "  启动 ${name} Frontend (PID: $pid, Port: $port)"
  else
    # 服务已运行，从 PID 文件读取
    existing_pid=$(cat ".dev-pids/${name}-frontend.pid" 2>/dev/null)
    if [ -n "$existing_pid" ]; then
      echo "${name}:${existing_pid}" >> "$FRONTEND_PID_FILE"
    fi
  fi
done
  end_start_listener_batch

echo ""
echo "并发检查本次前端清单的就绪状态..."

# 并发等待所有前端的健康检查
MAX_WAIT=60
HEALTH_CHECK_PIDS=()
for config in "${FRONTEND_CONFIGS[@]}"; do
  IFS=':' read -r name port dir health_path <<< "$config"

  (
    pid=$(grep "^${name}:" "$FRONTEND_PID_FILE" | cut -d: -f2)
    require_started_process "$name" "$pid"
    WAIT_COUNT=0
    until curl -fsS "http://${FRONTEND_HEALTH_HOST}:${port}${health_path}" > /dev/null 2>&1; do
      require_started_process "$name" "$pid"
      sleep 1
      WAIT_COUNT=$((WAIT_COUNT + 1))
      if [ $WAIT_COUNT -ge $MAX_WAIT ]; then
        echo -e "${RED}✗ ${name} Frontend 启动超时 (Port: ${port})${NC}"
        echo "查看日志: tail -f logs/${name}-frontend.log"
        exit 1
      fi
    done
    require_started_process "$name" "$pid"
    echo -e "${GREEN}✓ ${name} Frontend 就绪 (PID: ${pid}, Port: ${port})${NC}"
  ) &
  HEALTH_CHECK_PIDS+=($!)
done

# 只等待健康检查进程完成（不等待前端 npm 进程）
for pid in "${HEALTH_CHECK_PIDS[@]}"; do
  wait "$pid"
done

echo ""
echo -e "${GREEN}✓ 本次前端清单全部就绪${NC}"

# 保存前端 PIDs 到 .dev-pids 目录
while IFS=: read -r name pid; do
  echo "$pid" > ".dev-pids/${name}-frontend.pid"
done < "$FRONTEND_PID_FILE"

# 为了兼容性，设置这些变量（从临时文件读取）
CONSOLE_PID=$(grep "^console:" "$FRONTEND_PID_FILE" | cut -d: -f2)
SYSTEM_FE_PID=$(grep "^system:" "$FRONTEND_PID_FILE" | cut -d: -f2)
MANAGER_FE_PID=$(grep "^manager:" "$FRONTEND_PID_FILE" | cut -d: -f2)
META_FE_PID=$(grep "^meta:" "$FRONTEND_PID_FILE" | cut -d: -f2)
TRANSFER_FE_PID=$(grep "^transfer:" "$FRONTEND_PID_FILE" | cut -d: -f2)
ORCHESTRATOR_FE_PID=$(grep "^orchestrator:" "$FRONTEND_PID_FILE" | cut -d: -f2)
DEVELOP_FE_PID=$(grep "^develop:" "$FRONTEND_PID_FILE" | cut -d: -f2)

# 清理临时文件
rm -f "$FRONTEND_PID_FILE"

echo ""
echo -e "${GREEN}========================================${NC}"
require_started_backends || exit 1
report_start_completion
echo -e "${GREEN}========================================${NC}"
echo ""
echo "服务地址:"
echo "  Console FE:    http://localhost:${CONSOLE_FE_PORT}"
echo "  Gateway:  http://localhost:${GATEWAY_PORT}"
echo "  System:   http://localhost:${SYSTEM_BACKEND_PORT}"
echo "  Manager:  http://localhost:${MANAGER_BACKEND_PORT}"
echo "  Meta:     http://localhost:${META_BACKEND_PORT}"
echo "  Transfer: http://localhost:${TRANSFER_BACKEND_PORT}"
echo "  Orchestrator: http://localhost:${ORCHESTRATOR_BACKEND_PORT}"
echo "  Develop:  http://localhost:${DEVELOP_BACKEND_PORT}"
echo "  Service:  http://localhost:${SERVICE_BACKEND_PORT}"
echo "  Copilot:  http://localhost:${COPILOT_BACKEND_PORT}"
echo "  Monitor:  http://localhost:${MONITOR_BACKEND_PORT}"
echo "  Standard: http://localhost:${STANDARD_BACKEND_PORT}"
echo "  Model:    http://localhost:${MODEL_BACKEND_PORT}"
echo "  Quality:  http://localhost:${QUALITY_BACKEND_PORT}"
  echo "  Asset:    http://localhost:${ASSET_BACKEND_PORT}"
  echo "  Portal:   http://localhost:${PORTAL_BACKEND_PORT}"
echo "  Jupyter Runtime:     http://localhost:${JUPYTER_API_PORT}"
echo "  Spark 工作流引擎: http://localhost:${SPARK_WORKFLOW_PORT}"
echo "  GeoPython Workflow:    http://localhost:${GEOPYTHON_WORKFLOW_PORT}"
echo "  Model3D Workflow Engine:   http://localhost:${MODEL3D_WORKFLOW_PORT}"
echo "  PointCloud Workflow Engine: http://localhost:${POINTCLOUD_WORKFLOW_PORT}"
echo "  Document Workflow Engine:   http://localhost:${DOCUMENT_WORKFLOW_PORT}"
if [ "$START_AI_WORKFLOW" = true ]; then echo "  AI Workflow Engine:         http://localhost:${AI_WORKFLOW_PORT}"; fi
echo "  SuperMap Workflow Engine:  http://localhost:${SUPERMAP_WORKFLOW_PORT}"
echo "  DuckDB Runtime:            http://localhost:${DUCKDB_RUNTIME_PORT}"
echo "  Raster Mosaic Runtime:     http://localhost:${RASTER_MOSAIC_RUNTIME_PORT}"
echo "  System FE:    http://localhost:${SYSTEM_FE_PORT}"
echo "  Manager FE:   http://localhost:${MANAGER_FE_PORT}"
echo "  Meta FE:      http://localhost:${META_FE_PORT}"
echo "  Transfer FE:  http://localhost:${TRANSFER_FE_PORT}"
echo "  Orchestrator FE: http://localhost:${ORCHESTRATOR_FE_PORT}"
echo "  Develop FE:   http://localhost:${DEVELOP_FE_PORT}"
echo "  Service FE:   http://localhost:${SERVICE_FE_PORT}"
echo "  Monitor FE:   http://localhost:${MONITOR_FE_PORT}"
echo "  Standard FE:  http://localhost:${STANDARD_FE_PORT}"
echo "  Model FE:     http://localhost:${MODEL_FE_PORT}"
echo "  Quality FE:   http://localhost:${QUALITY_FE_PORT}"
  echo "  Asset FE:     http://localhost:${ASSET_FE_PORT}"
  echo "  Portal FE:    http://localhost:${PORTAL_FE_PORT}"
echo ""
echo "后端服务 PID:"
echo "  System Backend:       $SYSTEM_PID"
echo "  Manager Backend:      $MANAGER_PID"
echo "  Meta Backend:         $META_PID"
echo "  Transfer Backend:     $TRANSFER_PID"
echo "  Orchestrator Backend: $ORCHESTRATOR_PID"
echo "  Develop Backend:      $DEVELOP_PID"
echo "  Service Backend:      $SERVICE_PID"
echo "  DuckDB Runtime:       $DUCKDB_PID"
echo "  Raster Mosaic Runtime:      $RASTER_MOSAIC_RUNTIME_PID"
echo "  GeoPython Workflow:     $GEOPYTHON_WORKFLOW_PID"
echo "  Model3D Workflow Engine:    $MODEL3D_WORKFLOW_PID"
echo "  PointCloud Workflow Engine: $POINTCLOUD_WORKFLOW_PID"
echo "  Document Workflow Engine:   $DOCUMENT_WORKFLOW_PID"
if [ "$START_AI_WORKFLOW" = true ]; then echo "  AI Workflow Engine:         $AI_WORKFLOW_PID"; fi
echo "  SuperMap Workflow Engine:  $SUPERMAP_WORKFLOW_PID"
echo "  Spark 工作流引擎:  $SPARK_WORKFLOW_PID"
echo "  Jupyter Engine:       $API_SERVER_PID"
echo "  Copilot Backend:      $COPILOT_PID"
echo "  Monitor Backend:      $MONITOR_PID"
echo "  Standard Backend:     $STANDARD_PID"
echo "  Model Backend:        $MODEL_PID"
echo "  Quality Backend:      $QUALITY_PID"
echo "  Inference Backend:    $INFERENCE_PID"
echo "  Gateway:              $GATEWAY_PID"
echo ""
echo "Workers PID:"
echo "  Meta Worker:          $META_WORKER_PID"
echo "  Quality Worker:       $QUALITY_WORKER_PID"
echo "  Transfer Bounded Worker: $TRANSFER_BOUNDED_WORKER_PID"
echo "  Transfer Continuous Worker: $TRANSFER_CONTINUOUS_WORKER_PID"
echo ""
echo "日志文件:"
echo "  System:   logs/runtime/system/*/*.jsonl"
echo "  Manager:  logs/runtime/manager/*/*.jsonl"
echo "  Meta:     logs/runtime/meta/*/*.jsonl"
echo "  Transfer: logs/runtime/transfer/*/*.jsonl"
echo "  Orchestrator: logs/runtime/orchestrator/*/*.jsonl"
echo "  Develop:  logs/runtime/develop/*/*.jsonl"
echo "  Service:  logs/runtime/service/*/*.jsonl"
echo "  DuckDB Runtime: logs/duckdb-runtime.log"
echo "  Copilot:  logs/runtime/copilot/*/*.jsonl"
echo "  Agent:    logs/runtime/agent/*/*.jsonl"
echo "  Monitor:  logs/runtime/monitor/*/*.jsonl"
echo "  Standard: logs/runtime/standard/*/*.jsonl"
echo "  Model:    logs/runtime/model/*/*.jsonl"
echo "  Quality:  logs/runtime/quality/*/*.jsonl"
echo "  Catalog:  logs/runtime/catalog/*/*.jsonl"
echo "  Workbench: logs/runtime/workbench/*/*.jsonl"
echo "  Inference: logs/runtime/inference/*/*.jsonl"
echo "  GeoPython Workflow: logs/geopython-workflow-engine.log"
echo "  Math Workflow Engine: logs/math-workflow-engine.log (显式 -math-workflow 启动时)"
echo "  Model3D Workflow Engine: logs/model3d-workflow-engine.log"
echo "  PointCloud Workflow Engine: tail -f logs/pointcloud-workflow-engine.log"
echo "  Document Workflow Engine: tail -f logs/document-workflow-engine.log"
if [ "$START_AI_WORKFLOW" = true ]; then echo "  AI Workflow Engine:         tail -f logs/ai-workflow-engine.log"; fi
echo "  SuperMap Workflow Engine: docker logs supermap-workflow-engine"
echo "  Spark 工作流引擎: logs/spark-workflow-engine.log"
echo "  Jupyter Engine: logs/jupyter-engine.log"
echo "  Gateway:  logs/runtime/gateway/*/*.jsonl"
echo "  Transfer Bounded Worker: logs/transfer-bounded-worker.log"
echo "  Transfer Continuous Worker: logs/transfer-continuous-worker.log"
echo "  Meta Worker: logs/meta-worker.log"
echo "  Quality Worker: logs/quality-worker.log"
echo "  Meta FE:  logs/meta-frontend.log"
echo "  Transfer FE:  logs/transfer-frontend.log"
echo "  Develop FE:  logs/develop-frontend.log"
echo "  Service FE:  logs/service-frontend.log"
echo ""
echo "停止所有服务: make dev-stop 或 ./scripts/dev/stop.sh"
echo ""
else
  echo -e "${YELLOW}Step 8/8: 跳过前端服务启动${NC}"
  echo ""
  echo -e "${GREEN}========================================${NC}"
  require_started_backends || exit 1
  report_start_completion
  echo -e "${GREEN}========================================${NC}"
  echo ""
  echo "停止所有服务: make dev-stop 或 ./scripts/dev/stop.sh"
  echo ""
fi

addp_dev_background_check || echo '⚠ 本次后台工作检查未完成，请核对注册状态与 Worker 日志' >&2
require_started_backends || exit 1

# Full local startup monitoring summary; partial and Hosted launches stay scoped.
if [[ "$START_ALL" == true && "${ADDP_ONLINE_HOST:-0}" != 1 ]]; then
  if ! addp_startup_metrics_summary; then
    # The summary is a read-only observation.  Docker/metrics API timeouts
    # must remain visible while leaving already healthy business processes up.
    echo '⚠ 末尾监控摘要未完成；仅记录观测失败，不阻断已启动业务' >&2
  fi
  if [[ "$infra_optional_result" != 0 ]]; then
    echo '业务已启动。以下观测步骤未通过，详情见对应步骤的输出。' >&2
    for observation_failure in "${infra_optional_failures[@]}"; do
      echo "  - ${observation_failure}" >&2
    done
    echo '启动命令因上述步骤返回非零退出码。采集容器的当前状态见上方只读摘要。' >&2
  fi
fi

if [ -n "$restart_started_at" ]; then
  IFS=' ' read -r restart_finished_at restart_finished_local <<< "$(date '+%s %Y-%m-%d %H:%M:%S')"
  echo "🕒 重启完成时间：$restart_finished_local"
  echo "⏱ 重启总耗时：$((restart_finished_at - restart_started_at)) 秒"
fi
exit "$infra_optional_result"
