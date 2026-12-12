#!/bin/bash
# Business Database Startup Script
# 业务库启动脚本
#
# 功能: 检查配置、检测架构、启动服务、验证健康、安装 PostGIS/初始化 Oracle 样例
# 服务: PostgreSQL/PostGIS、SuperMap SDX+ for PostgreSQL 专用 PostgreSQL、MinIO 及其他可选业务引擎
# 特性: 幂等执行（可重复运行，已运行的服务会跳过）
#
# 使用方法:
#   bash scripts/start.sh                    # 默认启动 PostgreSQL + MinIO，可选 Polaris
#   bash scripts/start.sh -all               # 启动所有服务
#   bash scripts/start.sh -postgres          # 只启动 PostgreSQL
#   bash scripts/start.sh -oracle            # 只启动 Oracle Free
#   bash scripts/start.sh -supermap-postgresql # 只启动 SuperMap SDX+ for PostgreSQL 专用实例
#   bash scripts/start.sh -minio             # 只启动 MinIO
#   bash scripts/start.sh -clickhouse        # 只启动 ClickHouse
#   bash scripts/start.sh -mongodb           # 只启动 MongoDB
#   bash scripts/start.sh -elasticsearch     # 只启动 Elasticsearch
#   bash scripts/start.sh -falkordb          # 只启动 Business FalkorDB
#   bash scripts/start.sh -redis             # 只启动 Business Redis
#   bash scripts/start.sh -doris             # 只启动 Doris
#   bash scripts/start.sh -spark             # 只启动 Spark
#   bash scripts/start.sh -neo4j             # 只启动 Neo4j
#   bash scripts/start.sh -mysql             # 只启动 MySQL
#   bash scripts/start.sh -oceanbase         # 只启动 OceanBase CE
#   bash scripts/start.sh -tidb              # 只启动 TiDB 8.5.8
#   bash scripts/start.sh -opengauss         # 只启动 openGauss
#   bash scripts/start.sh -kingbase          # 只启动 KingbaseES（必须独立使用）
#   bash scripts/start.sh -dameng            # 只启动 DM8 ARM64 技术夹具（必须独立使用）
#   bash scripts/start.sh -redpanda          # 只启动业务 Redpanda
#   bash scripts/start.sh -nfs               # 只启动 NFS
#   bash scripts/start.sh -postgres -minio   # 启动 PostgreSQL + MinIO
#   bash scripts/start.sh -clickhouse -mongodb  # 启动 ClickHouse + MongoDB

set -e

# 获取脚本所在目录并切换到项目根目录
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
cd "$PROJECT_ROOT"

for arg in "$@"; do
    if [ "$arg" = "-polaris" ]; then
        [ "$#" -eq 1 ] || { echo "-polaris 必须独立使用" >&2; exit 1; }
        exec bash "$SCRIPT_DIR/polaris.sh" start
    fi
    if [ "$arg" = "-rustfs" ]; then
        [ "$#" -eq 1 ] || { echo "-rustfs 必须独立使用" >&2; exit 1; }
        exec bash "$SCRIPT_DIR/rustfs.sh" start
    fi
    if [ "$arg" = "-ftp" ]; then
        [ "$#" -eq 1 ] || { echo "-ftp 必须独立使用" >&2; exit 1; }
        exec bash "$SCRIPT_DIR/ftp.sh" start
    fi
    if [ "$arg" = "-trino" ]; then
        [ "$#" -eq 1 ] || { echo "-trino 必须独立使用" >&2; exit 1; }
        exec bash "$SCRIPT_DIR/trino.sh" start
    fi
    if [ "$arg" = "-starrocks" ]; then
        [ "$#" -eq 1 ] || { echo "-starrocks 必须独立使用" >&2; exit 1; }
        exec bash "$SCRIPT_DIR/starrocks.sh" start
    fi
    if [ "$arg" = "-gaussdb" ]; then
        [ "$#" -eq 1 ] || { echo "-gaussdb 必须独立使用" >&2; exit 1; }
        exec bash "$SCRIPT_DIR/gaussdb.sh" start
    fi
    if [ "$arg" = "-highgo" ]; then
        [ "$#" -eq 1 ] || { echo "-highgo 必须独立使用" >&2; exit 1; }
        exec bash "$SCRIPT_DIR/highgo.sh" start
    fi
    if [ "$arg" = "-kingbase" ]; then
        [ "$#" -eq 1 ] || { echo "-kingbase 必须独立使用" >&2; exit 1; }
        exec bash "$SCRIPT_DIR/kingbase.sh" start
    fi
    if [ "$arg" = "-dameng" ]; then
        [ "$#" -eq 1 ] || { echo "-dameng 必须独立使用" >&2; exit 1; }
        exec bash "$SCRIPT_DIR/dameng.sh" start
    fi
done

# 颜色定义
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
RED='\033[0;31m'
NC='\033[0m'

# 解析启动参数
ENABLE_PG=false
ENABLE_ORACLE=false
ENABLE_SUPERMAP_PG=false
ENABLE_MINIO=false
ENABLE_CLICKHOUSE=false
ENABLE_MONGODB=false
ENABLE_ELASTICSEARCH=false
ENABLE_REDIS=false
ENABLE_FALKORDB=false
ENABLE_DORIS=false
ENABLE_SPARK=false
ENABLE_NEO4J=false
ENABLE_HDFS=false
ENABLE_NFS=false
ENABLE_MYSQL=false
ENABLE_OCEANBASE=false
ENABLE_TIDB=false
ENABLE_OPENGAUSS=false
ENABLE_REDPANDA=false
START_DEFAULTS=false
if [ "$#" -eq 0 ]; then
    START_DEFAULTS=true
fi

for arg in "$@"; do
    case $arg in
        -all)
            START_DEFAULTS=true
            ENABLE_ORACLE=true
            ENABLE_SUPERMAP_PG=true
            ENABLE_CLICKHOUSE=true
            ENABLE_MONGODB=true
            ENABLE_ELASTICSEARCH=true
            ENABLE_REDIS=true
            ENABLE_FALKORDB=true
            ENABLE_DORIS=true
            ENABLE_SPARK=true
            ENABLE_HDFS=true
            ENABLE_NEO4J=true
            ENABLE_NFS=true
            ENABLE_MYSQL=true
            ENABLE_OCEANBASE=true
            ENABLE_TIDB=true
            ENABLE_OPENGAUSS=true
            ENABLE_REDPANDA=true
            ;;
        -postgres)
            ENABLE_PG=true
            ;;
        -oracle)
            ENABLE_ORACLE=true
            ;;
        -supermap-postgresql)
            ENABLE_SUPERMAP_PG=true
            ;;
        -minio)
            ENABLE_MINIO=true
            ;;
        -clickhouse)
            ENABLE_CLICKHOUSE=true
            ;;
        -elasticsearch)
            ENABLE_ELASTICSEARCH=true
            ;;
        -falkordb)
            ENABLE_FALKORDB=true
            ;;
        -redis)
            ENABLE_REDIS=true
            ;;
        -mongodb)
            ENABLE_MONGODB=true
            ;;
        -doris)
            ENABLE_DORIS=true
            ;;
        -spark)
            ENABLE_SPARK=true
            ;;
        -neo4j)
            ENABLE_NEO4J=true
            ;;
        -mysql)
            ENABLE_MYSQL=true
            ;;
        -oceanbase)
            ENABLE_OCEANBASE=true
            ;;
        -tidb)
            ENABLE_TIDB=true
            ;;
        -opengauss)
            ENABLE_OPENGAUSS=true
            ;;
        -redpanda)
            ENABLE_REDPANDA=true
            ;;
        -hdfs)
            ENABLE_HDFS=true
            ;;
        -nfs)
            ENABLE_NFS=true
            ;;
        -h|--help)
            echo "  -polaris                                # 单独启动 Iceberg REST Catalog"
            echo "  -rustfs                                 # 独立 RustFS profile，不属于 -all"
            echo "  -ftp                                    # 独立 FTP/显式FTPS profile，不属于 -all"
            echo "  -trino                                   # 独立 Trino profile，不属于 -all"
            echo "  -starrocks                               # 独立 StarRocks profile，不属于 -all"
            echo "  -gaussdb                                  # 独立 GaussDB profile，不属于 -all"
            echo "使用方法:"
            echo "  bash scripts/start.sh                       # 默认启动 PostgreSQL + MinIO"
            echo "  在 business/.env 设置 POLARIS_AUTO_START=true 可随默认启动和 -all 启动 Polaris"
            echo "  bash scripts/start.sh -all                  # 启动所有服务"
            echo "  bash scripts/start.sh -postgres             # 只启动 PostgreSQL"
            echo "  bash scripts/start.sh -oracle               # 只启动 Oracle Free"
            echo "  bash scripts/start.sh -supermap-postgresql  # 只启动 SuperMap SDX+ for PostgreSQL 专用实例"
            echo "  bash scripts/start.sh -minio                # 只启动 MinIO"
            echo "  bash scripts/start.sh -clickhouse           # 只启动 ClickHouse"
            echo "  bash scripts/start.sh -elasticsearch        # 只启动 Elasticsearch"
            echo "  bash scripts/start.sh -falkordb             # 只启动 Business FalkorDB"
            echo "  bash scripts/start.sh -redis                # 只启动 Business Redis"
            echo "  bash scripts/start.sh -mongodb              # 只启动 MongoDB"
            echo "  bash scripts/start.sh -doris                # 只启动 Doris"
            echo "  bash scripts/start.sh -hdfs                 # HDFS NameNode、DataNode 与三格式样例"
            echo "  bash scripts/start.sh -spark                # 只启动 Spark"
            echo "  bash scripts/start.sh -neo4j                # 只启动 Neo4j"
            echo "  bash scripts/start.sh -mysql               # 只启动 MySQL"
            echo "  bash scripts/start.sh -oceanbase           # 只启动 OceanBase CE"
            echo "  bash scripts/start.sh -tidb                # 只启动 TiDB 8.5.8"
            echo "  bash scripts/start.sh -opengauss           # 只启动 openGauss"
            echo "  bash scripts/start.sh -highgo              # 只启动瀚高（必须独立使用，不属于 -all）"
            echo "  bash scripts/start.sh -kingbase            # 只启动 KingbaseES（必须独立使用，不属于 -all）"
            echo "  bash scripts/start.sh -dameng              # 只启动 DM8 ARM64 技术夹具（必须独立使用，不属于 -all）"
            echo "  bash scripts/start.sh -redpanda            # 只启动业务 Redpanda"
            echo "  bash scripts/start.sh -nfs                  # 只启动 NFS"
            echo "  bash scripts/start.sh -postgres -minio      # 启动 PostgreSQL + MinIO"
            echo "  bash scripts/start.sh -clickhouse -mongodb  # 启动 ClickHouse + MongoDB"
            exit 0
            ;;
        *)
            echo -e "${RED}未知参数: $arg${NC}"
            echo "使用 -h 查看帮助"
            exit 1
            ;;
    esac
done

# 无参数和 -all 都包含默认服务，单独点选服务时只启动所选项。
if [ "$START_DEFAULTS" = true ]; then
    ENABLE_PG=true
    ENABLE_MINIO=true
fi

echo -e "${GREEN}========================================${NC}"
echo -e "${GREEN}  Business Database Startup${NC}"
echo -e "${GREEN}========================================${NC}"
echo ""
echo -e "${YELLOW}启动模式:${NC}"
if [ "$ENABLE_PG" = true ]; then
    echo -e "  PostgreSQL: ✓"
else
    echo -e "  PostgreSQL: ✗ (使用 -postgres 启用)"
fi
if [ "$ENABLE_ORACLE" = true ]; then
    echo -e "  Oracle Free: ✓"
else
    echo -e "  Oracle Free: ✗ (使用 -oracle 启用)"
fi
if [ "$ENABLE_SUPERMAP_PG" = true ]; then
    echo -e "  SuperMap SDX+ for PostgreSQL: ✓"
else
    echo -e "  SuperMap SDX+ for PostgreSQL: ✗ (使用 -supermap-postgresql 启用)"
fi
if [ "$ENABLE_MINIO" = true ]; then
    echo -e "  MinIO: ✓"
else
    echo -e "  MinIO: ✗ (使用 -minio 启用)"
fi
if [ "$ENABLE_CLICKHOUSE" = true ]; then
    echo -e "  ClickHouse: ✓"
else
    echo -e "  ClickHouse: ✗ (使用 -clickhouse 启用)"
fi
if [ "$ENABLE_MONGODB" = true ]; then
    echo -e "  MongoDB: ✓"
else
    echo -e "  MongoDB: ✗ (使用 -mongodb 启用)"
fi
if [ "$ENABLE_ELASTICSEARCH" = true ]; then
    echo -e "  Elasticsearch: ✓"
else
    echo -e "  Elasticsearch: ✗ (使用 -elasticsearch 启用)"
fi
if [ "$ENABLE_REDIS" = true ]; then
    echo -e "  Business Redis: ✓"
else
    echo -e "  Business Redis: ✗ (使用 -redis 启用)"
fi
if [ "$ENABLE_DORIS" = true ]; then
    echo -e "  Doris: ✓"
else
    echo -e "  Doris: ✗ (使用 -doris 启用)"
fi
if [ "$ENABLE_SPARK" = true ]; then
    echo -e "  Spark: ✓"
else
    echo -e "  Spark: ✗ (使用 -spark 启用)"
fi
if [ "$ENABLE_HDFS" = true ]; then
    echo -e "  HDFS: ✓"
else
    echo -e "  HDFS: ✗ (使用 -hdfs 启用)"
fi
if [ "$ENABLE_NEO4J" = true ]; then
    echo -e "  Neo4j: ✓"
else
    echo -e "  Neo4j: ✗ (使用 -neo4j 启用)"
fi
if [ "$ENABLE_MYSQL" = true ]; then
    echo -e "  MySQL: ✓"
else
    echo -e "  MySQL: ✗ (使用 -mysql 启用)"
fi
if [ "$ENABLE_OCEANBASE" = true ]; then
    echo -e "  OceanBase CE: ✓"
else
    echo -e "  OceanBase CE: ✗ (使用 -oceanbase 启用)"
fi
if [ "$ENABLE_TIDB" = true ]; then
    echo -e "  TiDB 8.5.8: ✓"
else
    echo -e "  TiDB 8.5.8: ✗ (使用 -tidb 启用)"
fi
if [ "$ENABLE_OPENGAUSS" = true ]; then
    echo -e "  openGauss: ✓"
else
    echo -e "  openGauss: ✗ (使用 -opengauss 启用)"
fi
if [ "$ENABLE_REDPANDA" = true ]; then
    echo -e "  Redpanda: ✓"
else
    echo -e "  Redpanda: ✗ (使用 -redpanda 启用)"
fi
if [ "$ENABLE_NFS" = true ]; then
    echo -e "  NFS: ✓"
else
    echo -e "  NFS: ✗ (使用 -nfs 启用)"
fi
echo ""

# 1. 检查并创建 .env
if [ ! -f .env ]; then
    echo -e "${YELLOW}⚠️  .env 不存在，从模板创建...${NC}"
    cp .env.example .env
    echo -e "${GREEN}✓ 已创建 .env${NC}"
    echo -e "${YELLOW}⚠️  请编辑 .env 修改密码后再启动！${NC}"
    echo ""
    read -p "按 Enter 继续或 Ctrl+C 退出..."
fi

# 2. 加载环境变量
unset POLARIS_AUTO_START
# Root Infra selection must never activate Business observation implicitly.
unset ADDP_POSTGRES_METRICS_ENABLED ADDP_POSTGRES_METRICS_TLS_DIR ADDP_POSTGRES_METRICS_LISTEN ADDP_POSTGRES_METRICS_STATE_DIR
unset ADDP_REDIS_METRICS_ENABLED ADDP_REDIS_METRICS_TLS_DIR ADDP_REDIS_METRICS_LISTEN ADDP_REDIS_METRICS_STATE_DIR
unset ADDP_MINIO_METRICS_ENABLED ADDP_MINIO_METRICS_STATE_DIR ADDP_MINIO_METRICS_LISTEN ADDP_MINIO_METRICS_TLS_DIR
if [ -f .env ]; then
    set -a
    source .env
    set +a
fi

if [ "$START_DEFAULTS" = true ]; then
    case "${POLARIS_AUTO_START:-false}" in
        true|false) ;;
        *) echo 'business/.env 中 POLARIS_AUTO_START 必须为 true 或 false' >&2; exit 1 ;;
    esac
fi

if [ "$ENABLE_FALKORDB" = true ] && [ -z "${BUSINESS_FALKORDB_PASSWORD:-}" ]; then
    echo '✗ 请在 business/.env 设置独立的 BUSINESS_FALKORDB_PASSWORD' >&2
    exit 1
fi

# 3. 检测 CPU 架构
if [ "$ENABLE_PG" = true ]; then
    python3 "$PROJECT_ROOT/../scripts/infra/metrics-sources.py" down --resolved-env --scope business --kind postgresql || echo 'Previous PostgreSQL metrics unavailable; business startup continues' >&2
    # Deployment-owned directory mount: atomic host replacement becomes visible
    # inside the read-only container without rewriting repository configuration.
    ADDP_BUSINESS_POSTGRES_AUTH_DIR=$(python3 "$PROJECT_ROOT/../scripts/infra/postgres-observation/authentication.py" prepare-business) || exit 1
    export ADDP_BUSINESS_POSTGRES_AUTH_DIR
fi

if [ "$ENABLE_HDFS" = true ] || [ "$ENABLE_DORIS" = true ]; then
    python3 - <<'PY'
import socket
try:
    address = socket.gethostbyname('host.docker.internal')
except OSError:
    raise SystemExit('HDFS/Doris 本机部署需要 /etc/hosts 映射: 127.0.0.1 host.docker.internal')
if address != '127.0.0.1':
    raise SystemExit('HDFS/Doris 本机部署的 host.docker.internal 必须解析为 127.0.0.1')
PY
fi

ARCH=$(uname -m)
echo -e "${YELLOW}🔍 检测 CPU 架构: ${ARCH}${NC}"

case "${ARCH}" in
    aarch64|arm64)
        export POSTGRES_IMAGE="imresamu/postgis-arm64:15-3.4"
        echo -e "${GREEN}✓ ARM64 架构，使用: ${POSTGRES_IMAGE}${NC}"
        ;;
    x86_64)
        export POSTGRES_IMAGE="postgis/postgis:15-3.4"
        echo -e "${GREEN}✓ AMD64 架构，使用: ${POSTGRES_IMAGE}${NC}"
        ;;
    *)
        echo -e "${RED}✗ 不支持的架构: ${ARCH}${NC}"
        exit 1
        ;;
esac
echo ""

if [ "$ENABLE_OPENGAUSS" = true ]; then
    if [ "$(uname -s)" != "Linux" ] || [ "$ARCH" != "x86_64" ]; then
        echo -e "${RED}✗ openGauss 6.0.6 官方 Docker 介质需要具备 NUMA 的 Linux x86_64 主机；macOS 请使用 GitHub Actions T2${NC}"
        exit 1
    fi
    # shellcheck source=../../scripts/lib/opengauss-official-media.sh
    source "${PROJECT_ROOT}/../scripts/lib/opengauss-official-media.sh"
    opengauss_ensure_official_image x86_64
    echo -e "${GREEN}✓ openGauss ${OPENGAUSS_OFFICIAL_VERSION} 官方介质已校验并加载${NC}"
fi

# 4. 解析本地 Business 端口，已登记的端口在重启后保持不变。
source "$SCRIPT_DIR/ports.sh"
SELECTED_PORT_SERVICES=()
[ "$ENABLE_PG" = true ] && SELECTED_PORT_SERVICES+=(postgres)
[ "$ENABLE_MYSQL" = true ] && SELECTED_PORT_SERVICES+=(mysql)
[ "$ENABLE_MINIO" = true ] && SELECTED_PORT_SERVICES+=(minio)
[ "$ENABLE_ELASTICSEARCH" = true ] && SELECTED_PORT_SERVICES+=(elasticsearch)
[ "$ENABLE_REDIS" = true ] && SELECTED_PORT_SERVICES+=(redis)
[ "$ENABLE_FALKORDB" = true ] && SELECTED_PORT_SERVICES+=(falkordb)
addp_business_resolve_ports "${SELECTED_PORT_SERVICES[@]}"

# 其余 Business 服务仍使用显式端口；启动前提示当前占用。
PG_PORT=${POSTGRES_PORT:-5433}
ORACLE_PORT_VAL=${ORACLE_PORT:-15210}
SUPERMAP_PG_PORT=${SUPERMAP_POSTGRESQL_PORT:-5434}
MINIO_API=${MINIO_API_PORT:-9002}
MINIO_CONSOLE=${MINIO_CONSOLE_PORT:-9003}
CLICKHOUSE_PORT=${CLICKHOUSE_PORT:-9000}
CLICKHOUSE_HTTP_PORT=${CLICKHOUSE_HTTP_PORT:-8123}
MONGO_PORT=${MONGO_PORT:-27017}
DORIS_FE_PORT=${DORIS_FE_PORT:-9030}
DORIS_FE_HTTP_PORT=${DORIS_FE_HTTP_PORT:-8030}
SPARK_MASTER_PORT=${SPARK_MASTER_PORT:-7077}
SPARK_MASTER_UI=${SPARK_MASTER_UI:-18088}

NEO4J_HTTP_PORT_VAL=${NEO4J_HTTP_PORT:-7474}
NEO4J_BOLT_PORT_VAL=${NEO4J_BOLT_PORT:-7687}
MYSQL_PORT_VAL=${MYSQL_PORT:-3306}
OCEANBASE_PORT_VAL=${OCEANBASE_PORT:-2881}
TIDB_PORT_VAL=${TIDB_PORT:-4000}
OPENGAUSS_PORT_VAL=${OPENGAUSS_PORT:-5435}
BUSINESS_KAFKA_PORT_VAL=${BUSINESS_KAFKA_PORT:-29092}

if [ "$ENABLE_OCEANBASE" = true ]; then
    case "${OCEANBASE_DATABASE:-business}" in
        ""|*[!A-Za-z0-9_]*)
            echo -e "${RED}✗ OCEANBASE_DATABASE 只允许字母、数字和下划线${NC}"
            exit 1
            ;;
    esac
fi
if [ "$ENABLE_TIDB" = true ]; then
    case "${TIDB_DATABASE:-business}" in
        ""|*[!A-Za-z0-9_]*)
            echo -e "${RED}✗ TIDB_DATABASE 只允许字母、数字和下划线${NC}"
            exit 1
            ;;
    esac
    case "${TIDB_USER:-root}" in
        ""|*[!A-Za-z0-9_.-]*)
            echo -e "${RED}✗ TIDB_USER 只允许字母、数字、点、短横线和下划线${NC}"
            exit 1
            ;;
    esac
fi
if [ "$ENABLE_OPENGAUSS" = true ]; then
    case "${OPENGAUSS_DATABASE:-business}" in
        ""|*[!A-Za-z0-9_]*)
            echo -e "${RED}✗ OPENGAUSS_DATABASE 只允许字母、数字和下划线${NC}"
            exit 1
            ;;
    esac
fi

check_port_used_by_self() {
    local port=$1
    local container=$2
    if docker ps --filter "name=${container}" --format '{{.Ports}}' 2>/dev/null | grep -q ":${port}->"; then
        return 0
    fi
    return 1
}

echo -e "${YELLOW}检查端口...${NC}"
PORTS_TO_CHECK=""
[ "$ENABLE_ORACLE" = true ] && PORTS_TO_CHECK="$PORTS_TO_CHECK $ORACLE_PORT_VAL"
[ "$ENABLE_SUPERMAP_PG" = true ] && PORTS_TO_CHECK="$PORTS_TO_CHECK $SUPERMAP_PG_PORT"
[ "$ENABLE_CLICKHOUSE" = true ] && PORTS_TO_CHECK="$PORTS_TO_CHECK $CLICKHOUSE_PORT $CLICKHOUSE_HTTP_PORT"
[ "$ENABLE_MONGODB" = true ] && PORTS_TO_CHECK="$PORTS_TO_CHECK $MONGO_PORT"
[ "$ENABLE_DORIS" = true ] && PORTS_TO_CHECK="$PORTS_TO_CHECK $DORIS_FE_PORT $DORIS_FE_HTTP_PORT 8040 9050 9060 8060"
[ "$ENABLE_SPARK" = true ] && PORTS_TO_CHECK="$PORTS_TO_CHECK $SPARK_MASTER_PORT $SPARK_MASTER_UI"
[ "$ENABLE_NEO4J" = true ] && PORTS_TO_CHECK="$PORTS_TO_CHECK $NEO4J_HTTP_PORT_VAL $NEO4J_BOLT_PORT_VAL"
[ "$ENABLE_OCEANBASE" = true ] && PORTS_TO_CHECK="$PORTS_TO_CHECK $OCEANBASE_PORT_VAL"
[ "$ENABLE_TIDB" = true ] && PORTS_TO_CHECK="$PORTS_TO_CHECK $TIDB_PORT_VAL"
[ "$ENABLE_OPENGAUSS" = true ] && PORTS_TO_CHECK="$PORTS_TO_CHECK $OPENGAUSS_PORT_VAL"
[ "$ENABLE_REDPANDA" = true ] && PORTS_TO_CHECK="$PORTS_TO_CHECK $BUSINESS_KAFKA_PORT_VAL"

for port in $PORTS_TO_CHECK; do
    if lsof -nP -i ":${port}" >/dev/null 2>&1; then
        if check_port_used_by_self $port "business-postgres" || \
           check_port_used_by_self $port "business-oracle" || \
           check_port_used_by_self $port "business-supermap-postgresql" || \
           check_port_used_by_self $port "business-minio" || \
           check_port_used_by_self $port "business-clickhouse" || \
           check_port_used_by_self $port "business-mongodb" || \
           check_port_used_by_self $port "business-doris-fe" || \
           check_port_used_by_self $port "business-spark-master" || \
           check_port_used_by_self $port "business-neo4j" || \
           check_port_used_by_self $port "business-mysql" || \
           check_port_used_by_self $port "business-oceanbase" || \
           check_port_used_by_self $port "business-tidb" || \
           check_port_used_by_self $port "business-opengauss" || \
           check_port_used_by_self $port "business-redpanda"; then
            echo -e "${GREEN}✓ 端口 ${port} 已被业务库容器使用${NC}"
        else
            echo -e "${YELLOW}⚠️  端口 ${port} 被其他进程占用${NC}"
        fi
    fi
done
echo ""

# OceanBase 的单节点数据记录了容器内网地址；先核对旧地址，再启动任何 Business 容器。
OCEANBASE_PERSISTED_IP=''
if [ "$ENABLE_OCEANBASE" = true ]; then
    OCEANBASE_PERSISTED_IP=$(addp_business_oceanbase_persisted_ip) || exit 1
    if [ -n "$OCEANBASE_PERSISTED_IP" ] &&
       { [[ "$OCEANBASE_PERSISTED_IP" == *$'\n'* ]] ||
         ! python3 -c 'import ipaddress, sys; ipaddress.IPv4Address(sys.argv[1])' "$OCEANBASE_PERSISTED_IP" >/dev/null 2>&1; }; then
        echo '✗ OceanBase OBD 集群配置必须包含唯一的 IPv4 地址' >&2
        exit 1
    fi
fi

for service_flag in ENABLE_PG ENABLE_ORACLE ENABLE_SUPERMAP_PG ENABLE_MINIO ENABLE_CLICKHOUSE \
                    ENABLE_MONGODB ENABLE_ELASTICSEARCH ENABLE_REDIS ENABLE_FALKORDB ENABLE_DORIS ENABLE_SPARK ENABLE_NEO4J ENABLE_MYSQL \
                    ENABLE_OCEANBASE ENABLE_TIDB ENABLE_OPENGAUSS ENABLE_REDPANDA ENABLE_HDFS; do
    if [ "${!service_flag}" = true ]; then
        addp_business_ensure_network "$OCEANBASE_PERSISTED_IP" || exit 1
        addp_business_use_network_override || exit 1
        break
    fi
done

if [ -n "$OCEANBASE_PERSISTED_IP" ]; then
    addp_business_check_oceanbase_ip "$OCEANBASE_PERSISTED_IP" || exit 1
fi

if [ "$ENABLE_FALKORDB" = true ]; then
    docker compose up -d --wait --wait-timeout 120 falkordb
fi

# 5. 启动服务（幂等）
echo -e "${YELLOW}🚀 启动服务...${NC}"

# PostgreSQL
if [ "$ENABLE_PG" = true ]; then
    if docker ps --filter "name=business-postgres" --format '{{.Status}}' | grep -q "Up"; then
        echo -e "${GREEN}✓ PostgreSQL 已运行，跳过启动${NC}"
    else
        docker compose up -d postgres
        echo -e "${GREEN}✓ PostgreSQL 已启动${NC}"
    fi
fi

# Oracle Free
if [ "$ENABLE_ORACLE" = true ]; then
    if docker ps --filter "name=business-oracle" --format '{{.Status}}' | grep -q "Up"; then
        echo -e "${GREEN}✓ Oracle 已运行，跳过启动${NC}"
    else
        docker compose up -d oracle
        echo -e "${GREEN}✓ Oracle 已启动${NC}"
    fi
fi

# SuperMap SDX+ for PostgreSQL 专用实例
if [ "$ENABLE_SUPERMAP_PG" = true ]; then
    if docker ps --filter "name=business-supermap-postgresql" --format '{{.Status}}' | grep -q "Up"; then
        echo -e "${GREEN}✓ SuperMap PostgreSQL 已运行，跳过启动${NC}"
    else
        docker compose up -d supermap-postgresql
        echo -e "${GREEN}✓ SuperMap PostgreSQL 已启动${NC}"
    fi
fi

# MinIO
if [ "$ENABLE_MINIO" = true ]; then
    if docker ps --filter "name=business-minio" --format '{{.Status}}' | grep -q "Up"; then
        echo -e "${GREEN}✓ MinIO 已运行，跳过启动${NC}"
    else
        if ! docker image inspect addp-minio:RELEASE.2025-10-15T17-29-55Z >/dev/null 2>&1; then
            docker compose build minio
        fi
        docker compose up -d minio
        echo -e "${GREEN}✓ MinIO 已启动${NC}"
    fi
fi

# ClickHouse
if [ "$ENABLE_CLICKHOUSE" = true ]; then
    if docker ps --filter "name=business-clickhouse" --format '{{.Status}}' | grep -q "Up"; then
        echo -e "${GREEN}✓ ClickHouse 已运行，跳过启动${NC}"
    else
        docker compose up -d clickhouse
        echo -e "${GREEN}✓ ClickHouse 已启动${NC}"
    fi
fi

# Docker Desktop resolves the same stable hostname in both host and containers.
if [ "$ENABLE_HDFS" = true ]; then
    docker compose up -d hdfs-namenode hdfs-datanode
    docker compose run --rm --no-deps hdfs-samples
    echo "✓ HDFS Simple 样例已就绪: WebHDFS=http://127.0.0.1:${HDFS_WEB_PORT:-9870}, RPC=hdfs://host.docker.internal:${HDFS_RPC_PORT:-8020}, root=/addp, user=addp_business_reader"
fi

# Redis
if [ "$ENABLE_REDIS" = true ]; then
    python3 "$PROJECT_ROOT/../scripts/infra/metrics-sources.py" down --resolved-env --scope business --kind redis || echo 'Previous Redis metrics unavailable; business startup continues' >&2
    docker compose up -d --wait --wait-timeout 120 redis
    docker compose exec -T redis sh /addp/redis/init.sh
    echo "✓ Business Redis 已就绪，只读账号 addp_business_reader"
fi

# Elasticsearch
if [ "$ENABLE_ELASTICSEARCH" = true ]; then
    docker compose up -d --wait --wait-timeout 180 elasticsearch
    ELASTICSEARCH_ENDPOINT="http://127.0.0.1:${ELASTICSEARCH_PORT:-9200}" \
    ELASTICSEARCH_PASSWORD="${ELASTICSEARCH_PASSWORD:-addp_business_elastic_admin}" \
    ELASTICSEARCH_READER_USER="${ELASTICSEARCH_READER_USER:-addp_business_reader}" \
    ELASTICSEARCH_READER_PASSWORD="${ELASTICSEARCH_READER_PASSWORD:-addp_business_elastic_reader}" \
        python3 elasticsearch/init.py
    echo "✓ Elasticsearch 已就绪，ADDP 接入请使用只读用户 ${ELASTICSEARCH_READER_USER:-addp_business_reader}"
fi

# MongoDB
if [ "$ENABLE_MONGODB" = true ]; then
    if docker ps --filter "name=business-mongodb" --format '{{.Status}}' | grep -q "Up"; then
        echo -e "${GREEN}✓ MongoDB 已运行，跳过启动${NC}"
    else
        docker compose up -d mongodb
        echo -e "${GREEN}✓ MongoDB 已启动${NC}"
    fi
fi

# Doris
if [ "$ENABLE_DORIS" = true ]; then
    if docker ps --filter "name=business-doris-fe" --format '{{.Status}}' | grep -q "Up"; then
        echo -e "${GREEN}✓ Doris 已运行，跳过启动${NC}"
    else
        docker compose up -d doris-fe
        echo -e "${GREEN}✓ Doris 已启动${NC}"
    fi
fi

# Spark
if [ "$ENABLE_SPARK" = true ]; then
    if docker ps --filter "name=business-spark-master" --format '{{.Status}}' | grep -q "Up"; then
        echo -e "${GREEN}✓ Spark Master 已运行，跳过启动${NC}"
    else
        docker compose up -d spark-master
        echo -e "${GREEN}✓ Spark Master 已启动${NC}"
    fi

    if docker ps --filter "name=business-spark-worker-1" --format '{{.Status}}' | grep -q "Up"; then
        echo -e "${GREEN}✓ Spark Worker 1 已运行，跳过启动${NC}"
    else
        docker compose up -d spark-worker-1
        echo -e "${GREEN}✓ Spark Worker 1 已启动${NC}"
    fi
fi

# Neo4j
if [ "$ENABLE_NEO4J" = true ]; then
    mkdir -p "${PROJECT_ROOT}/neo4j/plugins"

    # 自动下载 Neo4j 插件（GDS + Spatial）
    # 插件版本需与 docker-compose.yml 中的 neo4j 镜像版本匹配
    NEO4J_VERSION="5.26.0"
    GDS_VERSION="2.13.9"
    GDS_JAR="neo4j-graph-data-science-${GDS_VERSION}.jar"
    SPATIAL_JAR="neo4j-spatial-${NEO4J_VERSION}-server-plugin.jar"
    PLUGINS_DIR="${PROJECT_ROOT}/neo4j/plugins"

    download_plugin() {
        local jar_name="$1"
        local url="$2"
        local dest="${PLUGINS_DIR}/${jar_name}"
        if [ -f "$dest" ]; then
            echo -e "${GREEN}✓ ${jar_name} 已存在，跳过下载${NC}"
            return 0
        fi
        echo -e "${YELLOW}⬇️  下载 ${jar_name}...${NC}"
        python3 -c "
import urllib.request, sys
url = '${url}'
dest = '${dest}'
try:
    urllib.request.urlretrieve(url, dest)
    import os
    size = os.path.getsize(dest)
    print(f'  已下载: {size:,} bytes')
except Exception as e:
    print(f'  下载失败: {e}', file=sys.stderr)
    sys.exit(1)
"
        if [ $? -eq 0 ]; then
            echo -e "${GREEN}✓ ${jar_name} 下载完成${NC}"
        else
            echo -e "${RED}✗ ${jar_name} 下载失败，请手动下载到 ${PLUGINS_DIR}/${NC}"
        fi
    }

    echo -e "${YELLOW}🔍 检查 Neo4j 插件...${NC}"
    download_plugin "$GDS_JAR" \
        "https://github.com/neo4j/graph-data-science/releases/download/${GDS_VERSION}/neo4j-graph-data-science-${GDS_VERSION}.jar"
    download_plugin "$SPATIAL_JAR" \
        "https://github.com/neo4j-contrib/spatial/releases/download/${NEO4J_VERSION}/neo4j-spatial-${NEO4J_VERSION}-server-plugin.jar"
    echo ""

    if docker ps --filter "name=business-neo4j" --format '{{.Status}}' | grep -q "Up"; then
        echo -e "${GREEN}✓ Neo4j 已运行，跳过启动${NC}"
    else
        docker compose up -d neo4j
        echo -e "${GREEN}✓ Neo4j 已启动${NC}"
    fi
fi

# MySQL
if [ "$ENABLE_MYSQL" = true ]; then
    docker compose up -d mysql
    echo -e "${GREEN}✓ MySQL 配置已同步${NC}"
fi

# OceanBase CE
if [ "$ENABLE_OCEANBASE" = true ]; then
    if [ -z "$OCEANBASE_PERSISTED_IP" ]; then
        docker compose up -d oceanbase
    else
        oceanbase_running=false
        if docker container inspect business-oceanbase >/dev/null 2>&1; then
            addp_business_verify_container oceanbase business-oceanbase || exit 1
            if [ "$(docker inspect business-oceanbase --format '{{.State.Running}}')" = true ]; then
                oceanbase_running=true
                running_ip=$(docker inspect business-oceanbase --format '{{(index .NetworkSettings.Networks "business_business-network").IPAddress}}')
                if [ "$running_ip" != "$OCEANBASE_PERSISTED_IP" ]; then
                    echo "✗ 正在运行的 OceanBase 地址 $running_ip 与旧数据地址 $OCEANBASE_PERSISTED_IP 不一致" >&2
                    exit 1
                fi
            fi
        fi
        if [ "$oceanbase_running" != true ]; then
            docker compose create oceanbase
        fi
        assigned_ip=$(docker inspect business-oceanbase --format '{{with (index .NetworkSettings.Networks "business_business-network").IPAMConfig}}{{.IPv4Address}}{{end}}')
        if [ "$assigned_ip" != "$OCEANBASE_PERSISTED_IP" ]; then
            if [ "$oceanbase_running" = true ]; then
                docker stop business-oceanbase >/dev/null
            fi
            docker network disconnect business_business-network business-oceanbase
            docker network connect --ip "$OCEANBASE_PERSISTED_IP" \
                --alias oceanbase --alias business-oceanbase \
                business_business-network business-oceanbase
        fi
        if [ "$oceanbase_running" != true ] || [ "$assigned_ip" != "$OCEANBASE_PERSISTED_IP" ]; then
            docker compose start oceanbase
        fi
        current_ip=$(docker inspect business-oceanbase --format '{{(index .NetworkSettings.Networks "business_business-network").IPAddress}}')
        if [ "$current_ip" != "$OCEANBASE_PERSISTED_IP" ]; then
            echo "✗ OceanBase 容器获得 $current_ip，而旧集群要求 $OCEANBASE_PERSISTED_IP" >&2
            exit 1
        fi
    fi
    echo -e "${GREEN}✓ OceanBase CE 地址已校验并启动${NC}"
fi

if [ "$ENABLE_TIDB" = true ]; then
    docker compose up -d tidb-pd tidb-tikv tidb
    echo -e "${GREEN}✓ TiDB 8.5.8 三组件配置已同步${NC}"
fi

# openGauss
if [ "$ENABLE_OPENGAUSS" = true ]; then
    docker compose up -d opengauss
    echo -e "${GREEN}✓ openGauss 配置已同步${NC}"
fi

# Redpanda
if [ "$ENABLE_REDPANDA" = true ]; then
    docker compose up -d business-redpanda
    echo -e "${GREEN}✓ Redpanda 配置已同步${NC}"
fi

# NFS（macOS 内置 NFS）
if [ "$ENABLE_NFS" = true ]; then
    NFS_EXPORT_PATH="${PROJECT_ROOT}/nfs/data"
    mkdir -p "${NFS_EXPORT_PATH}/gis-data"

    if [ "$(uname -s)" != "Darwin" ]; then
        echo -e "${RED}✗ -nfs 当前仅支持 macOS 内置 NFS${NC}"
        exit 1
    fi

    EXPORTS_FILE="/etc/exports"
    OLD_EXPORT="${PROJECT_ROOT}/nas-data"
    NEW_EXPORT="${NFS_EXPORT_PATH}"
    if grep -Fqx "${NEW_EXPORT} -alldirs -mapall=501 -noresvport" "$EXPORTS_FILE" 2>/dev/null &&
       nfsd status 2>/dev/null | grep -q 'nfsd is running' &&
       showmount -e localhost 2>/dev/null | grep -Fq "$NEW_EXPORT"; then
        echo -e "${GREEN}✓ macOS NFS 导出已运行，沿用现有配置${NC}"
    else
        if [ "$EUID" -ne 0 ]; then
            echo -e "${RED}✗ 配置 macOS NFS 需要 sudo 权限${NC}"
            echo -e "${YELLOW}请在仓库根目录使用: sudo bash business/scripts/start.sh -nfs${NC}"
            exit 1
        fi
        if [ -f "${EXPORTS_FILE}" ]; then
            sed -i '' "s|${OLD_EXPORT}|${NEW_EXPORT}|g" "${EXPORTS_FILE}"
        fi
        if ! grep -Fqx "${NEW_EXPORT} -alldirs -mapall=501 -noresvport" "${EXPORTS_FILE}" 2>/dev/null; then
            echo "${NEW_EXPORT} -alldirs -mapall=501 -noresvport" >> "${EXPORTS_FILE}"
        fi
        nfsd restart >/dev/null 2>&1 || nfsd enable >/dev/null 2>&1 || true
        nfsd checkexports >/dev/null 2>&1 || true
        echo -e "${GREEN}✓ macOS NFS 导出已配置并重载${NC}"
    fi
fi
echo ""

# 6. 等待服务就绪
echo -e "${YELLOW}⏳ 等待服务就绪...${NC}"

if [ "$ENABLE_PG" = true ]; then
    PG_READY=false
    for i in {1..30}; do
        if docker exec business-postgres pg_isready -h 127.0.0.1 -U business >/dev/null 2>&1; then
            echo -e "${GREEN}✓ PostgreSQL 就绪${NC}"
            PG_READY=true
            break
        fi
        sleep 1
    done
    if [ "$PG_READY" != true ]; then
        echo -e "${RED}✗ PostgreSQL 未在 30 秒内就绪${NC}"
        exit 1
    fi
fi

if [ "$ENABLE_ORACLE" = true ]; then
    ORACLE_READY=false
    for i in {1..120}; do
        if docker inspect --format '{{.State.Health.Status}}' business-oracle 2>/dev/null | grep -q '^healthy$'; then
            echo -e "${GREEN}✓ Oracle 就绪${NC}"
            ORACLE_READY=true
            break
        fi
        sleep 2
    done
    if [ "$ORACLE_READY" != true ]; then
        echo -e "${RED}✗ Oracle 未在 240 秒内就绪${NC}"
        exit 1
    fi
    bash oracle/init-cdc.sh
    bash oracle/test-data.sh
fi

if [ "$ENABLE_SUPERMAP_PG" = true ]; then
    SUPERMAP_PG_READY=false
    for i in {1..30}; do
        if docker exec business-supermap-postgresql pg_isready \
            -U "${SUPERMAP_POSTGRESQL_USER:-supermap}" \
            -d "${SUPERMAP_POSTGRESQL_DB:-supermap}" >/dev/null 2>&1; then
            echo -e "${GREEN}✓ SuperMap PostgreSQL 就绪${NC}"
            SUPERMAP_PG_READY=true
            break
        fi
        sleep 1
    done
    if [ "$SUPERMAP_PG_READY" != true ]; then
        echo -e "${RED}✗ SuperMap PostgreSQL 未在 30 秒内就绪${NC}"
        exit 1
    fi
    if docker exec business-supermap-postgresql psql \
        -U "${SUPERMAP_POSTGRESQL_USER:-supermap}" \
        -d "${SUPERMAP_POSTGRESQL_DB:-supermap}" -tAc \
        "SELECT EXISTS(SELECT 1 FROM pg_extension WHERE extname='postgis');" | grep -qx 't'; then
        echo -e "${RED}✗ SuperMap SDX+ for PostgreSQL 专用实例禁止安装 PostGIS${NC}"
        exit 1
    fi
fi

if [ "$ENABLE_MINIO" = true ]; then
    MINIO_READY=false
    for i in {1..30}; do
        if curl -sf http://localhost:${MINIO_API}/minio/health/live >/dev/null 2>&1; then
            echo -e "${GREEN}✓ MinIO 就绪${NC}"
            MINIO_READY=true
            break
        fi
        sleep 1
    done
    if [ "$MINIO_READY" != true ]; then
        echo -e "${RED}✗ MinIO 未在 30 秒内就绪${NC}"
        exit 1
    fi
fi

wait_for_business_probe() {
    local service=$1 attempts=$2 i
    shift 2
    for ((i=1; i<=attempts; i++)); do
        if "$@" >/dev/null 2>&1; then
            echo -e "${GREEN}✓ ${service} 就绪${NC}"
            return 0
        fi
        if ((i < attempts)); then sleep 1; fi
    done
    echo -e "${RED}✗ ${service} 连续 ${attempts} 次就绪检查失败${NC}" >&2
    return 1
}

if [ "$ENABLE_CLICKHOUSE" = true ]; then
    wait_for_business_probe ClickHouse 30 docker exec business-clickhouse clickhouse-client --query 'SELECT 1'
fi

if [ "$ENABLE_MONGODB" = true ]; then
    wait_for_business_probe MongoDB 30 docker exec business-mongodb mongosh --eval "db.adminCommand('ping')"
fi

if [ "$ENABLE_DORIS" = true ]; then
    echo -e "${YELLOW}等待 Doris 启动 (可能需要 60-90 秒)...${NC}"
    DORIS_READY=false
    for i in {1..180}; do
        if docker exec business-doris-fe bash /addp/doris/init.sh --health >/dev/null 2>&1; then
            echo -e "${GREEN}✓ Doris FE/BE 就绪，BE 使用 host.docker.internal${NC}"
            DORIS_READY=true
            break
        fi
        sleep 1
    done
    if [ "$DORIS_READY" != true ]; then
        echo -e "${RED}✗ Doris FE/BE 未就绪；请检查 Backend 地址与 Docker 日志${NC}" >&2
        exit 1
    fi
fi

if [ "$ENABLE_SPARK" = true ]; then
    echo -e "${YELLOW}等待 Spark Master 和 Worker 就绪 (最多90秒)...${NC}"
    SPARK_READY=false
    SPARK_DEADLINE=$((SECONDS + 90))
    while [ "$SECONDS" -lt "$SPARK_DEADLINE" ]; do
        SPARK_PROBE_TIMEOUT=$((SPARK_DEADLINE - SECONDS))
        [ "$SPARK_PROBE_TIMEOUT" -le 3 ] || SPARK_PROBE_TIMEOUT=3
        if (set -o pipefail
            curl --noproxy '*' --max-time "$SPARK_PROBE_TIMEOUT" -sf "http://localhost:${SPARK_MASTER_UI}/json/" | python3 -c '
import json, sys
try:
    state = json.load(sys.stdin)
    ready = state.get("status") == "ALIVE" and type(state.get("aliveworkers")) is int and state["aliveworkers"] > 0
except (ValueError, AttributeError):
    ready = False
sys.exit(0 if ready else 1)
' >/dev/null 2>&1); then
            SPARK_READY=true
            break
        fi
        sleep 1
    done
    if [ "$SPARK_READY" != true ]; then
        echo -e "${RED}✗ Spark Master 或 Worker 未就绪；请检查集群日志${NC}" >&2
        exit 1
    fi
    echo -e "${GREEN}✓ Spark Master 和 Worker 就绪（计算集群，无固定数据视图）${NC}"
fi

if [ "$ENABLE_NEO4J" = true ]; then
    echo -e "${YELLOW}等待 Neo4j 启动 (可能需要 30-60 秒)...${NC}"
    wait_for_business_probe Neo4j 60 curl -sf "http://localhost:${NEO4J_HTTP_PORT_VAL}"
fi

if [ "$ENABLE_NFS" = true ]; then
    NFS_EXPORT_PATH="${PROJECT_ROOT}/nfs/data"
    if [ -d "${NFS_EXPORT_PATH}" ] &&
       nfsd status 2>/dev/null | grep -q 'nfsd is running' &&
       showmount -e localhost 2>/dev/null | grep -Fq "${NFS_EXPORT_PATH}"; then
        echo -e "${GREEN}✓ NFS 就绪${NC}"
    else
        echo -e "${RED}✗ NFS 导出不可访问: ${NFS_EXPORT_PATH}${NC}"
        exit 1
    fi
fi

if [ "$ENABLE_MYSQL" = true ]; then
    MYSQL_READY=false
    for i in {1..30}; do
        if docker exec business-mysql mysql -h127.0.0.1 -u root -p"${MYSQL_ROOT_PASSWORD:-password}" --connect-timeout=5 -e "SELECT 1" >/dev/null 2>&1; then
            echo -e "${GREEN}✓ MySQL 就绪${NC}"
            MYSQL_READY=true
            break
        fi
        sleep 1
    done
    if [ "$MYSQL_READY" != true ]; then
        echo -e "${RED}✗ MySQL 未在 30 秒内就绪${NC}"
        exit 1
    fi

    bash mysql/init-cdc.sh
fi

if [ "${#SELECTED_PORT_SERVICES[@]}" -gt 0 ]; then
    addp_business_save_actual_ports
fi

if [ "$ENABLE_OCEANBASE" = true ]; then
    OCEANBASE_READY=false
    echo -e "${YELLOW}等待 OceanBase CE 启动 (首次可能需要数分钟)...${NC}"
    for i in {1..180}; do
        if docker exec business-oceanbase obclient \
            -h127.0.0.1 -P2881 \
            -u"root@${OCEANBASE_TENANT_NAME:-test}" \
            --password="${OCEANBASE_PASSWORD:-business_oceanbase_password}" \
            --default-character-set=utf8mb4 \
            -e "SELECT 1" >/dev/null 2>&1; then
            docker exec business-oceanbase obclient \
                -h127.0.0.1 -P2881 \
                -u"root@${OCEANBASE_TENANT_NAME:-test}" \
                --password="${OCEANBASE_PASSWORD:-business_oceanbase_password}" \
                --default-character-set=utf8mb4 \
                -e "CREATE DATABASE IF NOT EXISTS \`${OCEANBASE_DATABASE:-business}\`"
            docker exec -i business-oceanbase obclient \
                -h127.0.0.1 -P2881 \
                -u"root@${OCEANBASE_TENANT_NAME:-test}" \
                --password="${OCEANBASE_PASSWORD:-business_oceanbase_password}" \
                --default-character-set=utf8mb4 \
                -D"${OCEANBASE_DATABASE:-business}" < oceanbase/init.sql
            docker exec business-oceanbase obclient \
                -h127.0.0.1 -P2881 \
                -u"root@${OCEANBASE_TENANT_NAME:-test}" \
                --password="${OCEANBASE_PASSWORD:-business_oceanbase_password}" \
                --default-character-set=utf8mb4 \
                -D"${OCEANBASE_DATABASE:-business}" \
                -e "SELECT COUNT(*) FROM addp_engine_probe" >/dev/null
            echo -e "${GREEN}✓ OceanBase CE 就绪且样例数据可查询${NC}"
            OCEANBASE_READY=true
            break
        fi
        sleep 2
    done
    if [ "$OCEANBASE_READY" != true ]; then
        echo -e "${RED}✗ OceanBase CE 未在 360 秒内完成初始化${NC}"
        exit 1
    fi
    if [ -z "$OCEANBASE_PERSISTED_IP" ]; then
        initialized_ip=$(addp_business_oceanbase_persisted_ip) || exit 1
        current_ip=$(docker inspect business-oceanbase --format '{{(index .NetworkSettings.Networks "business_business-network").IPAddress}}')
        if [ "$initialized_ip" != "$current_ip" ]; then
            echo "✗ OceanBase 首次初始化地址 $initialized_ip 与实际地址 $current_ip 不一致" >&2
            exit 1
        fi
        docker stop business-oceanbase >/dev/null
        docker network disconnect business_business-network business-oceanbase
        docker network connect --ip "$initialized_ip" \
            --alias oceanbase --alias business-oceanbase \
            business_business-network business-oceanbase
        docker start business-oceanbase >/dev/null
        for i in {1..180}; do
            if docker exec business-oceanbase obclient \
                -h127.0.0.1 -P2881 \
                -u"root@${OCEANBASE_TENANT_NAME:-test}" \
                --password="${OCEANBASE_PASSWORD:-business_oceanbase_password}" \
                -D"${OCEANBASE_DATABASE:-business}" \
                -e 'SELECT COUNT(*) FROM addp_engine_probe' >/dev/null 2>&1; then
                echo -e "${GREEN}✓ OceanBase CE 首次部署地址 $initialized_ip 已固定${NC}"
                break
            fi
            if [ "$i" -eq 180 ]; then
                echo -e "${RED}✗ OceanBase CE 固定内网地址后未恢复就绪${NC}"
                exit 1
            fi
            sleep 2
        done
    fi
fi

if [ "$ENABLE_TIDB" = true ]; then
    TIDB_READY=false
    TIDB_CLIENT_IMAGE=mysql:8.0@sha256:7dcddc01f13bab2f15cde676d44d01f61fc9f99fe7785e86196dfc07d358ae2b
    tidb_mysql() {
        docker run --rm -i --network business_business-network \
            -e "MYSQL_PWD=${TIDB_PASSWORD:-}" \
            "$TIDB_CLIENT_IMAGE" mysql \
            -hbusiness-tidb -P4000 -u"${TIDB_USER:-root}" \
            --protocol=tcp --connect-timeout=5 --default-character-set=utf8mb4 "$@"
    }
    echo -e "${YELLOW}等待 TiDB 8.5.8 三组件启动...${NC}"
    for i in {1..180}; do
        if tidb_mysql -Nse 'SELECT 1' >/dev/null 2>&1; then
            tidb_mysql -e "CREATE DATABASE IF NOT EXISTS \`${TIDB_DATABASE:-business}\` CHARACTER SET utf8mb4"
            tidb_mysql -D"${TIDB_DATABASE:-business}" < tidb/init.sql
            tidb_mysql -Nse "SELECT COUNT(*) FROM \`${TIDB_DATABASE:-business}\`.addp_engine_probe" | grep -qx '1'
            echo -e "${GREEN}✓ TiDB 8.5.8 就绪且样例数据可查询${NC}"
            TIDB_READY=true
            break
        fi
        sleep 2
    done
    if [ "$TIDB_READY" != true ]; then
        echo -e "${RED}✗ TiDB 8.5.8 未在 360 秒内完成初始化${NC}"
        exit 1
    fi
fi

if [ "$ENABLE_OPENGAUSS" = true ]; then
    OPENGAUSS_READY=false
    OPENGAUSS_HOME=/usr/local/opengauss
    OPENGAUSS_EXEC_PATH=/usr/local/opengauss/bin:/scws/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
    OPENGAUSS_LIBRARY_PATH=/usr/local/opengauss/lib:/scws/lib
    opengauss_gsql() {
        docker exec --interactive --user omm \
            --env "GAUSSHOME=$OPENGAUSS_HOME" \
            --env "PATH=$OPENGAUSS_EXEC_PATH" \
            --env "LD_LIBRARY_PATH=$OPENGAUSS_LIBRARY_PATH" \
            business-opengauss "$OPENGAUSS_HOME/bin/gsql" "$@"
    }
    echo -e "${YELLOW}等待 openGauss 启动 (首次可能需要数分钟)...${NC}"
    for i in {1..120}; do
        if opengauss_official_container_ready business-opengauss opengauss_gsql; then
            if ! opengauss_gsql -At -d postgres -p 5432 -c "SELECT 1 FROM pg_database WHERE datname = '${OPENGAUSS_DATABASE:-business}'" | grep -Fxq '1'; then
                opengauss_gsql -d postgres -p 5432 -c "CREATE DATABASE ${OPENGAUSS_DATABASE:-business} DBCOMPATIBILITY 'PG'"
            fi
            opengauss_gsql -d "${OPENGAUSS_DATABASE:-business}" -p 5432 < opengauss/init.sql
            opengauss_gsql -At -d "${OPENGAUSS_DATABASE:-business}" -p 5432 -c 'SELECT COUNT(*) FROM addp_engine_probe' | grep -Fxq '1'
            echo -e "${GREEN}✓ openGauss 就绪且样例数据可查询${NC}"
            OPENGAUSS_READY=true
            break
        fi
        if [ "$(docker inspect --format '{{.State.Running}}' business-opengauss 2>/dev/null || true)" != "true" ]; then
            echo -e "${RED}✗ openGauss 容器在就绪前退出${NC}"
            exit 1
        fi
        sleep 5
    done
    if [ "$OPENGAUSS_READY" != true ]; then
        echo -e "${RED}✗ openGauss 未在 600 秒内完成初始化${NC}"
        exit 1
    fi
fi

if [ "$ENABLE_REDPANDA" = true ]; then
    REDPANDA_READY=false
    for i in {1..60}; do
        if docker inspect --format '{{.State.Health.Status}}' business-redpanda 2>/dev/null | grep -q '^healthy$'; then
            echo -e "${GREEN}✓ Redpanda 就绪${NC}"
            REDPANDA_READY=true
            break
        fi
        sleep 1
    done
    if [ "$REDPANDA_READY" != true ]; then
        echo -e "${RED}✗ Redpanda 未在 60 秒内就绪${NC}"
        exit 1
    fi

    ADMIN_ARGS=(
        -X brokers=localhost:29092
        -X "user=${BUSINESS_KAFKA_ADMIN_USERNAME:-admin}"
        -X "pass=${BUSINESS_KAFKA_ADMIN_PASSWORD:-addp_business_kafka_admin}"
        -X sasl.mechanism=SCRAM-SHA-256
    )
    READER_USERNAME="${BUSINESS_KAFKA_READER_USERNAME:-addp_transfer}"
    READER_PASSWORD="${BUSINESS_KAFKA_READER_PASSWORD:-addp_business_kafka_reader}"
    EXISTING_USERS="$(docker exec business-redpanda rpk security user list "${ADMIN_ARGS[@]}")"
    if awk 'NR > 1 {print $1}' <<<"${EXISTING_USERS}" | grep -Fxq "${READER_USERNAME}"; then
        docker exec business-redpanda rpk security user update "${READER_USERNAME}" \
            --new-password "${READER_PASSWORD}" --mechanism SCRAM-SHA-256 "${ADMIN_ARGS[@]}" >/dev/null
    else
        docker exec business-redpanda rpk security user create "${READER_USERNAME}" \
            --password "${READER_PASSWORD}" --mechanism SCRAM-SHA-256 "${ADMIN_ARGS[@]}" >/dev/null
    fi
    docker exec business-redpanda rpk acl create --allow-principal "User:${READER_USERNAME}" \
        --topic '*' --operation read,describe "${ADMIN_ARGS[@]}" >/dev/null
    docker exec business-redpanda rpk acl create --allow-principal "User:${READER_USERNAME}" \
        --group '*' --operation read,describe "${ADMIN_ARGS[@]}" >/dev/null
    docker exec business-redpanda rpk acl create --allow-principal "User:${READER_USERNAME}" \
        --cluster --operation describe "${ADMIN_ARGS[@]}" >/dev/null
    echo -e "${GREEN}✓ Redpanda 只读 Engine 账号已同步${NC}"
fi
echo ""

# 7. 验证 PostGIS（幂等，仅当 PostgreSQL 启用时）
if [ "$ENABLE_PG" = true ]; then
    echo -e "${YELLOW}🔍 验证 PostGIS 扩展...${NC}"

    POSTGIS_INSTALLED=$(docker exec business-postgres psql -U business -d business -tAc \
        "SELECT EXISTS(SELECT 1 FROM pg_extension WHERE extname='postgis');" 2>/dev/null || echo "false")

    if [ "$POSTGIS_INSTALLED" = "t" ]; then
        echo -e "${GREEN}✓ PostGIS 已安装${NC}"
        VERSION=$(docker exec business-postgres psql -U business -d business -tAc \
            "SELECT PostGIS_Version();" 2>/dev/null || echo "unknown")
        echo -e "${GREEN}  版本: ${VERSION}${NC}"
    else
        echo -e "${YELLOW}⚠️  PostGIS 未安装，正在安装...${NC}"
        docker exec business-postgres psql -U business -d business -c \
            "CREATE EXTENSION IF NOT EXISTS postgis;" >/dev/null 2>&1
        docker exec business-postgres psql -U business -d business -c \
            "CREATE EXTENSION IF NOT EXISTS postgis_topology;" >/dev/null 2>&1
        echo -e "${GREEN}✓ PostGIS 已安装${NC}"
    fi
    echo ""
fi

# 动态显示已启动的服务访问信息
if [ "$ENABLE_PG" = true ]; then
    echo -e "PostgreSQL: localhost:${PG_PORT}"
fi
if [ "$ENABLE_ORACLE" = true ]; then
    echo -e "Oracle: localhost:${ORACLE_PORT_VAL} (service: ${ORACLE_SERVICE_NAME:-FREEPDB1}, CDC 用户: ${ORACLE_CDC_USER:-C##ADDP_CDC})"
fi
if [ "$ENABLE_SUPERMAP_PG" = true ]; then
    echo -e "SuperMap SDX+ for PostgreSQL: localhost:${SUPERMAP_PG_PORT}"
fi
if [ "$ENABLE_MINIO" = true ]; then
    echo -e "MinIO API: http://localhost:${MINIO_API}"
    echo -e "MinIO Console: http://localhost:${MINIO_CONSOLE}"
fi
if [ "$ENABLE_CLICKHOUSE" = true ]; then
    echo -e "ClickHouse (Native): localhost:${CLICKHOUSE_PORT}"
    echo -e "ClickHouse (HTTP): http://localhost:${CLICKHOUSE_HTTP_PORT}"
fi
if [ "$ENABLE_MONGODB" = true ]; then
    echo -e "MongoDB: localhost:${MONGO_PORT}"
fi
if [ "$ENABLE_DORIS" = true ]; then
    echo -e "Doris FE (MySQL): localhost:${DORIS_FE_PORT}"
    echo -e "Doris FE (HTTP): http://localhost:${DORIS_FE_HTTP_PORT}"
    echo -e "Doris BE: host.docker.internal (HTTP 8040, heartbeat 9050, RPC 9060, brpc 8060)"
fi
if [ "$ENABLE_SPARK" = true ]; then
    echo -e "Spark Master: spark://localhost:${SPARK_MASTER_PORT}"
    echo -e "Spark Master UI: http://localhost:${SPARK_MASTER_UI}"
fi
if [ "$ENABLE_NEO4J" = true ]; then
    echo -e "Neo4j Browser: http://localhost:${NEO4J_HTTP_PORT_VAL}"
    echo -e "Neo4j Bolt: bolt://localhost:${NEO4J_BOLT_PORT_VAL}"
fi
if [ "$ENABLE_MYSQL" = true ]; then
    echo -e "MySQL: localhost:${MYSQL_PORT_VAL:-3306}  (CDC 用户: ${MYSQL_CDC_USER:-addp_cdc})"
fi
if [ "$ENABLE_OCEANBASE" = true ]; then
    echo -e "OceanBase CE: localhost:${OCEANBASE_PORT_VAL} (database: ${OCEANBASE_DATABASE:-business}, user: root@${OCEANBASE_TENANT_NAME:-test})"
fi
if [ "$ENABLE_TIDB" = true ]; then
    echo -e "TiDB 8.5.8: localhost:${TIDB_PORT_VAL} (database: ${TIDB_DATABASE:-business}, user: ${TIDB_USER:-root})"
fi
if [ "$ENABLE_OPENGAUSS" = true ]; then
    echo -e "openGauss: localhost:${OPENGAUSS_PORT_VAL} (database: ${OPENGAUSS_DATABASE:-business}, user: gaussdb)"
fi
if [ "$ENABLE_REDPANDA" = true ]; then
    echo -e "Kafka API: localhost:${BUSINESS_KAFKA_PORT_VAL}  (Engine 用户: ${BUSINESS_KAFKA_READER_USERNAME:-addp_transfer})"
fi
if [ "$ENABLE_NFS" = true ]; then
    echo -e "NFS Server: localhost:2049 (export: ${PROJECT_ROOT}/nfs/data)"
fi

echo ""
echo -e "查看日志: docker-compose logs -f"
echo -e "停止服务: bash scripts/stop.sh"

if [ "$ENABLE_ELASTICSEARCH" = true ]; then
    echo "Elasticsearch: http://127.0.0.1:${ELASTICSEARCH_PORT:-9200}（只读用户 ${ELASTICSEARCH_READER_USER:-addp_business_reader}）"
fi
if [ "$ENABLE_REDIS" = true ]; then
    echo "Business Redis: 127.0.0.1:${BUSINESS_REDIS_PORT:-6380}，DB 0（只读用户 addp_business_reader）"
fi

if [ "$ENABLE_FALKORDB" = true ]; then
    echo "Business FalkorDB: 127.0.0.1:${BUSINESS_FALKORDB_PORT}，DB 0（用户 default）"
fi

python3 "$PROJECT_ROOT/../scripts/utils/deployment-inventory.py" start || echo 'Business deployment discovery unavailable; business services remain running' >&2
observation_kinds=()
if [ "$ENABLE_PG" = true ]; then observation_kinds+=(--kind postgresql); fi
if [ "$ENABLE_REDIS" = true ]; then observation_kinds+=(--kind redis); fi
if [ "$ENABLE_MINIO" = true ]; then observation_kinds+=(--kind minio); fi
observation_result=0
if [ ${#observation_kinds[@]} -gt 0 ]; then
    python3 "$PROJECT_ROOT/../scripts/infra/metrics-sources.py" up --resolved-env --scope business "${observation_kinds[@]}" || observation_result=1
fi
if [ "$START_DEFAULTS" = true ] && [ "${POLARIS_AUTO_START:-false}" = true ]; then
    bash "$SCRIPT_DIR/polaris.sh" start
fi

echo -e "${GREEN}========================================${NC}"
echo -e "${GREEN}  ✓ 业务库启动完成！${NC}"
echo -e "${GREEN}========================================${NC}"
exit "$observation_result"
