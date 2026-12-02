#!/usr/bin/env bash
# 可选 Business Iceberg REST Catalog，停止时保留独立 PostgreSQL 卷。
set -euo pipefail
SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)
PROJECT_ROOT=$(cd "$SCRIPT_DIR/.." && pwd -P)
source "$SCRIPT_DIR/ports.sh"
cd "$PROJECT_ROOT"
if [[ -f .env ]]; then set -a; source .env; set +a; fi
compose() {
    local args=(-p business --env-file /dev/null -f "$PROJECT_ROOT/docker-compose.yml") override
    override=$(addp_business_network_override)
    [[ ! -f "$override" ]] || args+=(-f "$override")
    docker compose "${args[@]}" --profile polaris "$@"
}
case "${1:-}" in
    start)
        : "${POLARIS_DB_PASSWORD:?须配置 Polaris 专用数据库密码}"
        : "${POLARIS_BOOTSTRAP_SECRET:?须配置 Polaris 初始化凭据}"
        : "${POLARIS_STORAGE_ACCESS_KEY:?须配置 warehouse 专用的 MinIO Access Key}"
        : "${POLARIS_STORAGE_SECRET_KEY:?须配置 warehouse 专用的 MinIO Secret Key}"
        [[ "$POLARIS_BOOTSTRAP_SECRET" != *,* ]] || { echo 'Polaris 初始化凭据不能包含逗号' >&2; exit 1; }
        addp_business_ensure_network
        compose up -d --wait --wait-timeout 150 polaris
        echo "Polaris REST Catalog: http://127.0.0.1:${POLARIS_PORT:-18181}/api/catalog"
        ;;
    stop) compose stop polaris polaris-bootstrap polaris-db ;;
    *) echo '用法：polaris.sh start|stop' >&2; exit 2 ;;
esac
