#!/bin/bash
# setup-env.sh - 生产环境 .env 初始化脚本
#
# 功能:
#   1. 检查 .env 文件是否存在
#   2. 若不存在，从 .env.example 复制并自动生成安全随机密钥
#   3. 生成当前 IAM、基础设施和模块 OAuth Client 所需的独立 Secret
#   4. 已有 .env 时只校验，不静默轮换持久化数据依赖的密钥
#
# 用法: bash scripts/prod/setup-env.sh

GREEN='\033[0;32m'
YELLOW='\033[0;33m'
RED='\033[0;31m'
NC='\033[0m'

if ! command -v openssl > /dev/null 2>&1; then
  echo -e "${RED}错误: 生产环境初始化需要 openssl${NC}"
  exit 1
fi

# 生成 32 字节随机值，以十六进制保存。
gen_secret() {
  openssl rand -hex 32
}

# 生成仅含字母数字的 24 位随机密码。
gen_password() {
  openssl rand -base64 32 | tr -dc 'a-zA-Z0-9' | head -c 24
}

# 生成 Base64 编码的 32 字节密钥。
gen_b64_key() {
  openssl rand -base64 32
}

ENV_FILE=".env"
EXAMPLE_FILE=".env.example"

SERVICE_SECRET_KEYS=(
  AGENT_SERVICE_CLIENT_SECRET
  ASSET_SERVICE_CLIENT_SECRET
  CATALOG_SERVICE_CLIENT_SECRET
  SYSTEM_SERVICE_CLIENT_SECRET
  WORKBENCH_SERVICE_CLIENT_SECRET
  COPILOT_SERVICE_CLIENT_SECRET
  DEVELOP_SERVICE_CLIENT_SECRET
  DOCUMENT_WORKFLOW_SERVICE_CLIENT_SECRET
  DUCKDB_SERVICE_CLIENT_SECRET
  GATEWAY_SERVICE_CLIENT_SECRET
  GRAPH_SERVICE_CLIENT_SECRET
  GEOPYTHON_WORKFLOW_SERVICE_CLIENT_SECRET
  INFERENCE_SERVICE_CLIENT_SECRET
  MANAGER_SERVICE_CLIENT_SECRET
  META_SERVICE_CLIENT_SECRET
  MODEL_SERVICE_CLIENT_SECRET
  ONTOLOGY_SERVICE_CLIENT_SECRET
  MODEL3D_WORKFLOW_SERVICE_CLIENT_SECRET
  MONITOR_SERVICE_CLIENT_SECRET
  LOG_OBSERVER_SERVICE_CLIENT_SECRET
  ORCHESTRATOR_SERVICE_CLIENT_SECRET
  PORTAL_SERVICE_CLIENT_SECRET
  QUALITY_SERVICE_CLIENT_SECRET
  SECURITY_SERVICE_CLIENT_SECRET
  POINTCLOUD_WORKFLOW_SERVICE_CLIENT_SECRET
  SERVICE_SERVICE_CLIENT_SECRET
  STANDARD_SERVICE_CLIENT_SECRET
  SPARK_WORKFLOW_SERVICE_CLIENT_SECRET
  TRANSFER_SERVICE_CLIENT_SECRET
  TRANSFER_CONTINUOUS_WORKER_SERVICE_CLIENT_SECRET
)

env_value() {
  local key="$1"
  sed -n "s/^${key}=//p" "$ENV_FILE" | tail -n 1
}

require_secret() {
  local key="$1"
  local value
  value="$(env_value "$key")"
  case "$value" in
    ""|*change-in-production*|*replace-with-*|*WILL_BE_GENERATED*|dev-internal-key*|\
    addp_password|addp_redis|addp_falkordb|minioadmin|your-master-key-change-in-production|\
    addp_kafka_admin|addp_kafka_connect|addp_kafka_transfer)
      echo -e "${RED}错误: ${key} 未配置有效的生产 Secret${NC}"
      return 1
      ;;
  esac
}

require_b64_key() {
  local key="$1"
  local value decoded_size
  value="$(env_value "$key")"
  decoded_size="$(printf '%s' "$value" | openssl base64 -d -A 2>/dev/null | wc -c | tr -d ' ')"
  if [ "$decoded_size" != "32" ]; then
    echo -e "${RED}错误: ${key} 必须是 Base64 编码的 32 字节密钥${NC}"
    return 1
  fi
}

validate_production_env() {
  if [ "$(env_value ENV)" != "production" ]; then
    echo -e "${RED}错误: 生产启动要求 ENV=production${NC}"
    return 1
  fi

  local key value previous
  for key in \
    POSTGRES_PASSWORD REDIS_PASSWORD INFRA_FALKORDB_PASSWORD MINIO_ROOT_PASSWORD \
    INFRA_KAFKA_ADMIN_PASSWORD INFRA_KAFKA_CONNECT_PASSWORD \
    INFRA_KAFKA_TRANSFER_PASSWORD; do
    require_secret "$key" || return 1
  done

  if [[ "$(env_value ADDP_INFRA_SEARCH_PROVIDER)" == elasticsearch ]]; then
    local owner
    for owner in manager catalog asset; do
      if [[ "$(env_value ADDP_DEPLOYMENT_SCOPE)" != system-meta-gateway || ",$(env_value ADDP_DEPLOYMENT_MODULES)," == *,"$owner",* ]]; then
        local prefix="ADDP_ELASTICSEARCH_$(printf '%s' "$owner" | tr '[:lower:]' '[:upper:]')"
        require_secret "${prefix}_PASSWORD" || return 1
        [[ -n "$(env_value "${prefix}_USER")" ]] || { echo "$owner Elasticsearch user required" >&2; return 1; }
      fi
    done
  else
    if [[ "$(env_value ADDP_DEPLOYMENT_SCOPE)" != system-meta-gateway || ",$(env_value ADDP_DEPLOYMENT_MODULES)," == *,manager,* ]]; then
      require_secret MEILISEARCH_MASTER_KEY || return 1
    fi
    local search_owner
    for search_owner in catalog asset; do
      if [[ "$(env_value ADDP_DEPLOYMENT_SCOPE)" == system-meta-gateway && ",$(env_value ADDP_DEPLOYMENT_MODULES)," == *,"$search_owner",* ]]; then
        require_secret "ADDP_MEILISEARCH_$(printf '%s' "$search_owner" | tr '[:lower:]' '[:upper:]')_KEY" || return 1
      fi
    done
  fi

  if [[ "$(env_value ADDP_DEPLOYMENT_SCOPE)" != system-meta-gateway || ",$(env_value ADDP_DEPLOYMENT_MODULES)," == *,manager,* ]]; then
    require_b64_key MANAGER_TABLE_CURSOR_KEY || return 1
    require_secret MANAGER_SEARCH_REDIS_PASSWORD || return 1
    if [ "$(env_value MANAGER_SEARCH_REDIS_PASSWORD)" = "$(env_value REDIS_PASSWORD)" ]; then
      echo "Manager 搜索凭据与 Infra Redis 密码不得复用" >&2
      return 1
    fi
  fi

  if [[ "$(env_value ADDP_DEPLOYMENT_SCOPE)" != system-meta-gateway || ",$(env_value ADDP_DEPLOYMENT_MODULES)," == *,develop,* ]]; then
    require_secret DEVELOP_ADMISSION_REDIS_PASSWORD || return 1
    if [[ "$(env_value DEVELOP_ADMISSION_REDIS_PASSWORD)" == "$(env_value REDIS_PASSWORD)" ]]; then
      echo "Develop 审批订阅凭据与 Infra Redis 密码不得复用" >&2
      return 1
    fi
  fi

  if [ "$(env_value INFRA_FALKORDB_PASSWORD)" = "$(env_value REDIS_PASSWORD)" ]; then
    echo -e "${RED}错误: FalkorDB 与 Redis 密码不得复用${NC}"
    return 1
  fi

  for key in ENCRYPTION_KEY OAUTH_USER_CODE_PEPPER IAM_MFA_ENCRYPTION_KEY; do
    require_secret "$key" || return 1
    require_b64_key "$key" || return 1
  done

  local seen_secrets=()
  # AI Workflow is externally provisioned. Validate it only when enabled.
  for key in "${SERVICE_SECRET_KEYS[@]}" AI_WORKFLOW_SERVICE_CLIENT_SECRET; do
    if [ "$key" = "AI_WORKFLOW_SERVICE_CLIENT_SECRET" ] && [ -z "$(env_value "$key")" ]; then continue; fi
    if [ "$key" = "LOG_OBSERVER_SERVICE_CLIENT_SECRET" ]; then continue; fi
    if [ "$key" = "SYSTEM_SERVICE_CLIENT_SECRET" ] && [ -z "$(env_value "$key")" ]; then
      continue
    fi
    require_secret "$key" || return 1
    value="$(env_value "$key")"
    if [ "${#value}" -lt 32 ] || [ "${#value}" -gt 72 ]; then
      echo -e "${RED}错误: ${key} 长度必须为 32-72 字节${NC}"
      return 1
    fi
    for previous in "${seen_secrets[@]}"; do
      if [ "$value" = "$previous" ]; then
        echo -e "${RED}错误: 模块 OAuth Client Secret 不得复用${NC}"
        return 1
      fi
    done
    seen_secrets+=("$value")
  done
}

replace_env() {
  local key="$1"
  local value="$2"
  sed -i.bak "s|^${key}=.*|${key}=${value}|" "$ENV_FILE"
  rm -f "${ENV_FILE}.bak"
}

if [ -f "$ENV_FILE" ]; then
  validate_production_env || exit 1
  chmod 600 "$ENV_FILE"
  echo -e "${GREEN}✓ 已有 .env 通过生产配置校验，未修改任何 Secret${NC}"
  exit 0
fi

# PostgreSQL 密码只在数据目录首次初始化时生效。若已有数据卷却重新随机生成 .env，
# 应用会使用新密码连接旧数据库，导致 password authentication failed。
if docker volume inspect addp-infra_postgres_data > /dev/null 2>&1; then
  echo -e "${RED}错误: 检测到已有 PostgreSQL 数据卷 addp-infra_postgres_data，但当前目录没有 .env${NC}"
  echo -e "${YELLOW}请从原部署目录恢复 .env 后再启动；不要因缺少配置文件而直接删除数据卷。${NC}"
  echo -e "${YELLOW}如果确需全新部署，先核验可恢复备份和卷归属，再走 Infra 独立删卷流程。${NC}"
  exit 1
fi

if [ ! -f "$EXAMPLE_FILE" ]; then
  echo -e "${RED}错误: .env.example 不存在，无法初始化 .env${NC}"
  exit 1
fi

echo -e "${YELLOW}未找到 .env 文件，正在从 .env.example 自动生成...${NC}"

cp "$EXAMPLE_FILE" "$ENV_FILE"
chmod 600 "$ENV_FILE"

replace_env ENV production
replace_env POSTGRES_PASSWORD "$(gen_password)"
replace_env REDIS_PASSWORD "$(gen_password)"
replace_env DEVELOP_ADMISSION_REDIS_PASSWORD "$(gen_secret)"
replace_env MANAGER_TABLE_CURSOR_KEY "$(gen_b64_key)"
replace_env MANAGER_SEARCH_REDIS_PASSWORD "$(gen_secret)"
replace_env INFRA_FALKORDB_PASSWORD "$(gen_password)"
replace_env MINIO_ROOT_PASSWORD "$(gen_password)"
replace_env MEILISEARCH_MASTER_KEY "$(gen_secret)"
if [ "$(env_value ADDP_OBSERVABILITY_LOGS_ENABLED)" = true ]; then
  replace_env LOKI_READ_TOKEN "$(gen_secret)"
  replace_env LOKI_WRITE_TOKEN "$(gen_secret)"
  replace_env LOKI_S3_SECRET_KEY "$(gen_secret)"
fi
replace_env ENCRYPTION_KEY "$(gen_b64_key)"
replace_env OAUTH_USER_CODE_PEPPER "$(gen_b64_key)"
replace_env IAM_MFA_ENCRYPTION_KEY "$(gen_b64_key)"
replace_env INFRA_KAFKA_ADMIN_PASSWORD "$(gen_secret)"
replace_env INFRA_KAFKA_CONNECT_PASSWORD "$(gen_secret)"
replace_env INFRA_KAFKA_TRANSFER_PASSWORD "$(gen_secret)"

for key in "${SERVICE_SECRET_KEYS[@]}"; do
  if [ "$key" = LOG_OBSERVER_SERVICE_CLIENT_SECRET ] && [ "$(env_value ADDP_OBSERVABILITY_LOGS_ENABLED)" != true ]; then continue; fi
  replace_env "$key" "$(gen_secret)"
done

validate_production_env || exit 1

echo -e "${GREEN}✓ .env 已生成，密钥已自动随机化${NC}"
echo -e "${YELLOW}所有 Secret 仅保存在 .env，未输出到终端。${NC}"
echo -e "${YELLOW}启动前请复核公共 URL、反向代理网段与 Business Engine 连接信息。${NC}"
