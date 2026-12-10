#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)
PROJECT_ROOT=$(cd "$SCRIPT_DIR/.." && pwd -P)
source "$SCRIPT_DIR/ports.sh"
action=${1:-}
[[ "$action" =~ ^(start|stop|restart|status|check)$ && ( "$#" = 1 || "$action" = check ) ]] ||
    { echo '用法：trino.sh start|stop|restart|status 或 check [--engine-id ID --approval-root PATH]' >&2; exit 1; }

cd "$PROJECT_ROOT"
if [ -f .env ]; then set -a; source .env; set +a; fi
export TRINO_CONFIG_DIR=${TRINO_CONFIG_DIR:-}
if [ "$action" = check ] && [ "$#" -gt 1 ]; then
    shift
    exec python3 "$PROJECT_ROOT/trino/config.py" preflight "$@"
fi
if [[ "$action" =~ ^(check|start|restart)$ ]]; then
    ADDP_TRINO_HTTPS_PORT=$(python3 "$PROJECT_ROOT/trino/config.py" check)
    export ADDP_TRINO_HTTPS_PORT
fi
if [ "$action" = check ]; then
    echo "Trino 配置已通过文件、批准地址及 CA 检查，HTTPS 回环端口为 ${ADDP_TRINO_HTTPS_PORT}。"
    exit 0
fi

compose() {
    local override
    override=$(addp_business_network_override)
    local args=(--project-name business --env-file /dev/null --file "$PROJECT_ROOT/docker-compose.yml")
    [ ! -f "$override" ] || args+=(--file "$override")
    docker compose "${args[@]}" --profile trino "$@"
}

container=business-trino
running=false
if docker container inspect "$container" >/dev/null 2>&1; then
    addp_business_verify_container trino "$container"
    running=$(docker inspect --format '{{.State.Running}}' "$container")
fi

case "$action" in
    stop) compose stop trino; exit ;;
    status) compose ps trino; exit ;;
esac

mapping="127.0.0.1:$ADDP_TRINO_HTTPS_PORT"
if [ "$running" = true ] && [ "$(docker port "$container" 8443/tcp)" != "$mapping" ]; then
    echo 'Trino 运行地址与配置不一致。应先确认 System 登记和部署批准，再显式停止并按新地址启动。' >&2
    exit 1
fi
if [ "$running" = false ] && addp_business_port_busy "$ADDP_TRINO_HTTPS_PORT"; then
    echo "Trino 端口 $ADDP_TRINO_HTTPS_PORT 已被占用。" >&2
    exit 1
fi
if [ "$running" = false ] || [ "$action" = restart ]; then
    addp_business_ensure_network
    compose up -d --build --force-recreate trino
fi

for ((attempt=0; attempt<60; attempt++)); do
    status=0
    python3 "$PROJECT_ROOT/trino/config.py" probe || status=$?
    if [ "$status" = 0 ]; then
        echo "Business Trino 484 已就绪，HTTPS 端口 ${ADDP_TRINO_HTTPS_PORT}。"
        exit 0
    fi
    if [ "$status" = 2 ]; then exit 1; fi
    [ "$(docker inspect --format '{{.State.Running}}' "$container")" = true ] ||
        { echo 'Trino 已退出，请检查 Business Trino 容器日志。' >&2; exit 1; }
    sleep 2
done
echo 'Trino HTTPS 就绪检查超时。' >&2
exit 1
