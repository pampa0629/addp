#!/usr/bin/env bash
# ADDP_T2_SERVICES=mysql
# ADDP_T2_INPUT_FILES=docker-compose.infra.yml common/domainreference/ scripts/test/docker-compose.local-macos-ci.yml scripts/test/inference-platform-startup.py scripts/test/mysql-gateway-login.py scripts/test/mysql-manager-install-contract.sh scripts/test/mysql-gateway-install-contract.sh scripts/test/mysql-meta-install-contract.sh scripts/test/meta-database-restart-contract.py scripts/test/mysql-source-grant-boundary.sh system/backend/internal/migration/mysql_source_grant/persist_source_grant.sql system/backend/internal/migration/mysql_source_grant_catalog/003_initial_production_results.sql system/backend/internal/migration/mysql_source_grant_catalog/004_initial_upload_results.sql scripts/test/mysql-common-install-contract.sh scripts/test/mysql-system-install-contract.sh scripts/test/mysql-system-startup.py scripts/test/docker-compose.system-infra-configuration-t2.yml system/backend/cmd/iam-bootstrap/testdata/mysql_cli.py system/backend/internal/migration/mysql_source_grant_node.sql system/backend/internal/migration/mysql_source_grant_node_v4.sql
# ADDP_T2_CASE_INPUT_FILES[platform-execution]=common/ scripts/test/docker-compose.local-macos-ci.yml system/backend/internal/ system/backend/cmd/server/ system/backend/docs/ system/backend/i18n/ system/backend/pkg/ system/backend/go.mod system/backend/go.sum manager/backend/ security/backend/ scripts/test/mysql-manager-install-contract.sh
# ADDP_T2_CASE_INPUT_FILES[platform-common-install]=common/ scripts/test/docker-compose.local-macos-ci.yml system/backend/internal/ system/backend/cmd/server/ system/backend/docs/ system/backend/i18n/ system/backend/pkg/ system/backend/go.mod system/backend/go.sum scripts/test/mysql-common-install-contract.sh
# ADDP_T2_CASE_INPUT_FILES[platform-inference-install]=common/ scripts/test/docker-compose.local-macos-ci.yml inference/backend/ scripts/test/inference-platform-startup.py
# ADDP_T2_CASE_INPUT_FILES[platform-system-install]=common/ scripts/test/docker-compose.local-macos-ci.yml system/backend/internal/ system/backend/cmd/server/ system/backend/docs/ system/backend/i18n/ system/backend/pkg/ system/backend/go.mod system/backend/go.sum system/backend/cmd/iam-bootstrap/ gateway/ scripts/test/docker-compose.system-infra-configuration-t2.yml scripts/infra/redis-authentication.sh scripts/test/mysql-system-install-contract.sh scripts/test/mysql-system-startup.py scripts/test/mysql-gateway-install-contract.sh scripts/test/mysql-gateway-login.py
# ADDP_T2_CASE_INPUT_FILES[platform-system-iam-foundation]=common/ scripts/test/docker-compose.local-macos-ci.yml system/backend/internal/ system/backend/pkg/ system/backend/go.mod system/backend/go.sum system/backend/i18n/
# ADDP_T2_CASE_INPUT_FILES[platform-system-registry]=common/ scripts/test/docker-compose.local-macos-ci.yml system/backend/internal/ system/backend/pkg/ system/backend/go.mod system/backend/go.sum system/backend/i18n/
# ADDP_T2_CASE_INPUT_FILES[platform-system-request]=common/ scripts/test/docker-compose.local-macos-ci.yml system/backend/internal/ system/backend/pkg/ system/backend/go.mod system/backend/go.sum system/backend/i18n/
# ADDP_T2_CASE_INPUT_FILES[platform-source-grant-boundary]=common/ scripts/test/docker-compose.local-macos-ci.yml system/backend/internal/ system/backend/cmd/server/ system/backend/docs/ system/backend/i18n/ system/backend/pkg/ system/backend/go.mod system/backend/go.sum scripts/test/mysql-source-grant-boundary.sh
# ADDP_T2_CASE_INPUT_FILES[platform-meta-scan]=common/ scripts/test/docker-compose.local-macos-ci.yml system/backend/internal/ system/backend/cmd/server/ system/backend/docs/ system/backend/i18n/ system/backend/pkg/ system/backend/go.mod system/backend/go.sum meta/backend/ scripts/test/mysql-meta-install-contract.sh scripts/test/meta-database-restart-contract.py
# ADDP_T2_CASE_INPUT_FILES[platform-projection-store]=common/ scripts/test/docker-compose.local-macos-ci.yml
# ADDP_T2_CASE_INPUT_FILES[platform-cleanup-results]=common/ scripts/test/docker-compose.local-macos-ci.yml
# ADDP_T2_CASE_INPUT_FILES[platform-manager-storage]=common/ scripts/test/docker-compose.local-macos-ci.yml manager/backend/ docker-compose.infra.yml
# ADDP_T2_CASE_INPUT_FILES[platform-export-store]=common/ scripts/test/docker-compose.local-macos-ci.yml
# ADDP_T2_CASE_INPUT_FILES[platform-database]=common/ gateway/
# ADDP_T2_CASE_INPUT_FILES[data-protection]=common/ go.work go.work.sum manager/backend/ develop/backend/internal/protection/ develop/backend/go.mod develop/backend/go.sum service/backend/internal/ service/backend/go.mod service/backend/go.sum transfer/backend/internal/ transfer/backend/pkg/ transfer/backend/go.mod transfer/backend/go.sum
# ADDP_T2_CASE_INPUT_FILES[model-mysql]=common/ go.work go.work.sum scripts/test/model-mysql-gate.sh model/backend/internal/ model/backend/i18n/ model/backend/go.mod model/backend/go.sum
# ADDP_T2_REQUIRED_ENV=ADDP_TEST_MYSQL_PASSWORD|ADDP_LOCAL_CI_MYSQL
# common-mysql-data-protection-gate.sh - Verify the MySQL read contract and all four data-protection owners.

set -euo pipefail

test_group=all
local_disposable=false
recovery_mode=
recovery_names=()
while [ "$#" -gt 0 ]; do
    case "$1" in
        --local-disposable)
            [ "$local_disposable" = false ] || { echo 'duplicate --local-disposable' >&2; exit 2; }
            local_disposable=true
            shift
            ;;
        --test)
            [ "$#" -eq 2 ] || { echo 'expected --test all|shared-sql-pool|cdc-target|typed-write|guarded-spatial-read|platform-database|platform-execution|platform-common-install|platform-projection-store|platform-export-store|platform-manager-storage|platform-standard-repository|platform-model-repository|platform-service-repository|platform-orchestrator-execution|platform-monitor-runtime|platform-monitor-install|platform-standard-install|platform-model-install|platform-service-install|platform-asset-install|platform-catalog-install|platform-graph-install|platform-ontology-install|platform-develop-install|platform-quality-install|platform-transfer-install|platform-cleanup-results|platform-system-request|platform-source-grant-boundary|platform-system-iam-foundation|platform-system-registry|platform-system-install|platform-gateway-install|platform-inference-install|platform-workbench-install|platform-meta-scan' >&2; exit 2; }
            case "$2" in all|shared-sql-pool|cdc-target|typed-write|guarded-spatial-read|platform-database|platform-execution|platform-common-install|platform-projection-store|platform-export-store|platform-manager-storage|platform-standard-repository|platform-model-repository|platform-service-repository|platform-orchestrator-execution|platform-monitor-runtime|platform-monitor-install|platform-standard-install|platform-model-install|platform-service-install|platform-asset-install|platform-catalog-install|platform-graph-install|platform-ontology-install|platform-develop-install|platform-quality-install|platform-transfer-install|platform-cleanup-results|platform-system-request|platform-source-grant-boundary|platform-system-iam-foundation|platform-system-registry|platform-system-install|platform-gateway-install|platform-inference-install|platform-workbench-install|platform-meta-scan) test_group="$2" ;; *) echo 'unknown MySQL test group' >&2; exit 2 ;; esac
            shift 2
            ;;
        --inspect-owned-databases)
            [ "$#" -eq 1 ] || { echo 'inspection takes no names' >&2; exit 2; }
            recovery_mode=inspect
            shift
            ;;
        --cleanup-owned-databases)
            shift
            [ "$#" -gt 0 ] || { echo 'explicit owned fixture names required' >&2; exit 2; }
            for name in "$@"; do
                [[ "$name" =~ ^addp_common_mysql_it_[0-9]{19}$ ]] || { echo 'invalid owned MySQL fixture name' >&2; exit 2; }
                recovery_names+=("$name")
            done
            recovery_mode=cleanup
            shift "$#"
            ;;
        *) echo 'unknown Common MySQL gate argument' >&2; exit 2 ;;
    esac
done
if [ "$local_disposable" = true ] && [ -n "$recovery_mode" ]; then
    echo 'fixture inspection or recovery requires an explicit test server' >&2
    exit 2
fi

case "$test_group" in
    platform-execution|platform-common-install|platform-projection-store|platform-export-store|platform-manager-storage|platform-standard-repository|platform-model-repository|platform-service-repository|platform-orchestrator-execution|platform-monitor-runtime|platform-monitor-install|platform-standard-install|platform-model-install|platform-service-install|platform-asset-install|platform-catalog-install|platform-graph-install|platform-ontology-install|platform-develop-install|platform-quality-install|platform-transfer-install|platform-cleanup-results|platform-system-request|platform-source-grant-boundary|platform-system-iam-foundation|platform-system-registry|platform-system-install|platform-gateway-install|platform-inference-install|platform-workbench-install|platform-meta-scan)
        if [ "$local_disposable" != true ]; then
            echo "$test_group requires a gate-owned instance (--local-disposable)" >&2
            exit 2
        fi
        ;;
esac

ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
WORK_DIR=$(mktemp -d "${TMPDIR:-/tmp}/addp-mysql-data-protection.XXXXXX")
export ADDP_MYSQL_PROVIDER_FIXTURE_MANIFEST="$WORK_DIR/owned-databases"
: > "$ADDP_MYSQL_PROVIDER_FIXTURE_MANIFEST"
chmod 600 "$ADDP_MYSQL_PROVIDER_FIXTURE_MANIFEST"
MYSQL_PROJECT="addp-common-mysql-t2-${PPID}-$$"
mysql_owned=false
mysql_compose() {
    docker compose --env-file /dev/null -p "$MYSQL_PROJECT" -f "$WORK_DIR/mysql.json" "$@"
}
cleanup() {
    local status=$?
    local cleanup_failed=false
    trap - EXIT INT TERM
    if [ -s "$ADDP_MYSQL_PROVIDER_FIXTURE_MANIFEST" ]; then
        if ! (cd "$ROOT_DIR/common" && ADDP_MYSQL_INTEGRATION=1 go test ./engine/plugins/mysql \
            -run '^TestIntegrationMySQLProviderFixtureCleanup$' -count=1 -v); then
            echo "MySQL fixture cleanup failed; exact ownership manifest retained: $ADDP_MYSQL_PROVIDER_FIXTURE_MANIFEST" >&2
            status=1
            cleanup_failed=true
        fi
    fi
    if [ "$mysql_owned" = true ]; then
        mysql_compose down --volumes --remove-orphans >/dev/null 2>&1 || { status=1; cleanup_failed=true; }
        local remaining
        remaining=$(docker ps -aq --filter "label=com.docker.compose.project=$MYSQL_PROJECT") || { status=1; cleanup_failed=true; remaining=unknown; }
        if [ -n "$remaining" ]; then
            echo "MySQL gate left owned containers: $MYSQL_PROJECT" >&2
            status=1
            cleanup_failed=true
        fi
    fi
    if [ "$cleanup_failed" = false ]; then rm -rf "$WORK_DIR"; else echo "MySQL gate evidence retained: $WORK_DIR" >&2; fi
    exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# 本地巡检只向聚合门禁传递作用域标记；真实连接参数在本 owner 门禁内生成，
# 避免其他集成门禁继承 MySQL 凭据或意外连接外部 MySQL。
if [ "${ADDP_LOCAL_CI_MYSQL:-0}" = "1" ]; then
    export ADDP_TEST_MYSQL_HOST=127.0.0.1
    export ADDP_TEST_MYSQL_PORT=13306
    export ADDP_TEST_MYSQL_USER=root
    export ADDP_TEST_MYSQL_PASSWORD=addp_local_ci_mysql_password
fi

if [ "$local_disposable" = true ]; then
    # Reuse the registered fixed MySQL fixture image and native healthcheck,
    # with a unique project/container and an OS-assigned loopback-only port.
    docker compose --env-file /dev/null -f "$ROOT_DIR/scripts/test/docker-compose.local-macos-ci.yml" config --format json > "$WORK_DIR/base.json"
    python3 - "$WORK_DIR/base.json" "$WORK_DIR/mysql.json" "$MYSQL_PROJECT" "$test_group" <<'PY'
import json, sys
source, destination, project, group = sys.argv[1:]
with open(source) as handle:
    mysql = json.load(handle)['services']['mysql']
mysql['container_name'] = project
mysql['ports'] = [{'target': 3306, 'published': '0', 'host_ip': '127.0.0.1', 'protocol': 'tcp'}]
mysql['networks'] = {'default': None}
mysql['environment']['MYSQL_DATABASE'] = {
    'platform-execution': 'common',
    'platform-common-install': 'common',
    'platform-projection-store': 'manager',
    'platform-export-store': 'manager',
    'platform-manager-storage': 'manager',
    'platform-standard-repository': 'standard',
    'platform-model-repository': 'model',
    'platform-service-repository': 'service',
    'platform-orchestrator-execution': 'orchestrator',
    'platform-monitor-runtime': 'common',
    'platform-monitor-install': 'monitor',
    'platform-standard-install': 'standard',
    'platform-model-install': 'model',
    'platform-service-install': 'service',
    'platform-asset-install': 'asset',
    'platform-catalog-install': 'catalog',
    'platform-graph-install': 'graph',
    'platform-ontology-install': 'ontology',
    'platform-develop-install': 'develop',
    'platform-quality-install': 'quality',
    'platform-transfer-install': 'transfer',
    'platform-cleanup-results': 'manager',
    'platform-system-request': 'system',
    'platform-source-grant-boundary': 'system',
    'platform-system-iam-foundation': 'system',
    'platform-system-registry': 'system',
    'platform-system-install': 'system',
    'platform-meta-scan': 'meta',
    'platform-gateway-install': 'gateway',
    'platform-inference-install': 'inference',
    'platform-workbench-install': 'workbench',
}.get(group, 'addp_platform_mysql_test')

with open(destination, 'w') as handle:
    json.dump({'services': {'mysql': mysql}}, handle)
PY
    if [ "$test_group" = platform-system-install ]; then
        export REDIS_PASSWORD=$(openssl rand -hex 24)
        ADDP_INFRA_GATE_PASSWORD="$REDIS_PASSWORD" ADDP_INFRA_GATE_MANAGER_PASSWORD="$(openssl rand -hex 24)" \
            docker compose --env-file /dev/null -f "$ROOT_DIR/scripts/test/docker-compose.system-infra-configuration-t2.yml" \
            config --format json > "$WORK_DIR/redis-base.json"
        python3 - "$WORK_DIR/mysql.json" "$WORK_DIR/redis-base.json" <<'PYTHON'
import json, sys
from pathlib import Path
config = Path(sys.argv[1])
spec = json.loads(config.read_text())
redis = json.loads(Path(sys.argv[2]).read_text())["services"]["redis"]
spec["services"]["redis"] = redis
spec["volumes"] = {"redis_config_data": {}}
config.write_text(json.dumps(spec))
PYTHON
    fi
    if [ "$test_group" = platform-manager-storage ]; then
        export MANAGER_MEILISEARCH_TEST_KEY=$(openssl rand -hex 24)
        python3 - "$WORK_DIR/mysql.json" "$ROOT_DIR/docker-compose.infra.yml" <<'MEILI'
import json, os, re, sys
from pathlib import Path
spec = Path(sys.argv[1])
config = json.loads(spec.read_text())
image = re.search(r'image: (getmeili/meilisearch:[^\s]+@sha256:[0-9a-f]{64})', Path(sys.argv[2]).read_text())
if not image:
    sys.exit("Pinned Meilisearch image required")
config['services']['meilisearch'] = {
    'image': image[1], 'tmpfs': ['/meili_data'], 'ports': ['127.0.0.1::7700'],
    'environment': {'MEILI_MASTER_KEY': os.environ['MANAGER_MEILISEARCH_TEST_KEY'], 'MEILI_NO_ANALYTICS': 'true'},
    'healthcheck': {'test': ['CMD','curl','-fsS','http://localhost:7700/health'], 'interval': '2s','timeout': '3s','retries': 30},
}
spec.write_text(json.dumps(config))
MEILI
    fi
    existing=$(docker ps -aq --filter "label=com.docker.compose.project=$MYSQL_PROJECT")
    if [ -n "$existing" ]; then
        echo "MySQL gate refuses to reuse an existing project: $MYSQL_PROJECT" >&2
        exit 1
    fi
    mysql_owned=true
    mysql_compose up -d --wait --wait-timeout 120 mysql
    if [ "$test_group" = platform-system-install ]; then
        mysql_compose up -d --wait --wait-timeout 90 redis
        redis_binding=$(mysql_compose port redis 6379)
        [[ "$redis_binding" =~ ^127\.0\.0\.1:[0-9]+$ ]]
        export REDIS_PORT=${redis_binding##*:}
    fi
    if [ "$test_group" = platform-manager-storage ]; then
        mysql_compose up -d --wait --wait-timeout 90 meilisearch
        binding=$(mysql_compose port meilisearch 7700)
        [[ "$binding" =~ ^127\.0\.0\.1:[0-9]+$ ]]
        export MANAGER_MEILISEARCH_TEST_URL="http://$binding"
    fi
    mysql_binding=$(docker inspect --format '{{with index (index .NetworkSettings.Ports "3306/tcp") 0}}{{.HostIp}}:{{.HostPort}}{{end}}' "$MYSQL_PROJECT")
    [[ "$mysql_binding" =~ ^127\.0\.0\.1:[0-9]+$ ]] || { echo 'MySQL gate requires a mapped loopback port' >&2; exit 1; }
    mysql_port=${mysql_binding##*:}
    [ "$mysql_port" -gt 0 ] && [ "$mysql_port" -le 65535 ] || { echo 'MySQL gate received an invalid mapped port' >&2; exit 1; }
    export ADDP_TEST_MYSQL_HOST=127.0.0.1
    export ADDP_TEST_MYSQL_PORT="$mysql_port"
    export ADDP_TEST_MYSQL_USER=root
    export ADDP_TEST_MYSQL_PASSWORD=addp_local_ci_mysql_password
fi

if [ -z "${ADDP_TEST_MYSQL_PASSWORD:-}" ]; then
    echo "ADDP_TEST_MYSQL_PASSWORD is required for the disposable MySQL protection gate" >&2
    exit 1
fi

if [ "$test_group" = platform-projection-store ]; then
    export ADDP_TEST_MYSQL_PROJECTION_DATABASE=manager
    (cd "$ROOT_DIR/common" && GOWORK=off go test ./dataprotection/projectionstore -run '^TestOwnerStoreAgainstMySQL$' -count=1 -timeout=60s -v) | tee "$WORK_DIR/projection-store.log"
    grep -q '^--- PASS: TestOwnerStoreAgainstMySQL ' "$WORK_DIR/projection-store.log"
    exit 0
fi

if [ "$test_group" = platform-cleanup-results ]; then
    (cd "$ROOT_DIR/common" && ADDP_TEST_MYSQL_CLEANUP_RESULTS=1 GOWORK=off go test ./cleanup -run '^TestMySQLCleanupResultsRetainOriginal$' -count=1 -timeout=60s -v) | tee "$WORK_DIR/cleanup-results.log"
    grep -q '^--- PASS: TestMySQLCleanupResultsRetainOriginal ' "$WORK_DIR/cleanup-results.log"
    exit 0
fi

if [ "$test_group" = platform-monitor-runtime ]; then
    (cd "$ROOT_DIR/monitor/backend" && ADDP_TEST_MYSQL_MONITOR_METRICS=1 GOWORK=off go test ./internal/repository \
        -run '^TestMonitorRuntimeMetricsAgainstMySQL$' -count=1 -timeout=90s -v) | tee "$WORK_DIR/monitor.log"
    grep -q '^--- PASS: TestMonitorRuntimeMetricsAgainstMySQL ' "$WORK_DIR/monitor.log"
    mysql_compose exec -T mysql sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot -e "CREATE DATABASE monitor"'
    (cd "$ROOT_DIR/monitor/backend" && ADDP_TEST_MYSQL_MONITOR_DELIVERY=1 GOWORK=off go test ./internal/service \
        -run '^TestMonitorNotificationLeasesAgainstMySQL$' -count=1 -timeout=90s -v) | tee "$WORK_DIR/monitor-delivery.log"
    grep -q '^--- PASS: TestMonitorNotificationLeasesAgainstMySQL ' "$WORK_DIR/monitor-delivery.log"
    exit 0
fi

if [[ "$test_group" == platform-orchestrator-execution || "$test_group" == platform-monitor-install || "$test_group" == platform-standard-install || "$test_group" == platform-model-install || "$test_group" == platform-service-install || "$test_group" == platform-asset-install || "$test_group" == platform-catalog-install || "$test_group" == platform-graph-install || "$test_group" == platform-ontology-install || "$test_group" == platform-develop-install || "$test_group" == platform-quality-install || "$test_group" == platform-transfer-install ]]; then
    owner=orchestrator
    if [[ "$test_group" == *-install ]]; then owner=${test_group#platform-}; owner=${owner%-install}; fi
    export ADDP_INFRA_DATABASE_PROVIDER=mysql ADDP_MYSQL_HOST=127.0.0.1 ADDP_MYSQL_PORT="$mysql_port"
    export ADDP_DATABASE_DEPLOY_USER=platform_install ADDP_DATABASE_RUNTIME_USER=platform_run
    ADDP_DATABASE_DEPLOY_PASSWORD=$(openssl rand -hex 20)
    ADDP_DATABASE_RUNTIME_PASSWORD=$(openssl rand -hex 20)
    export ADDP_DATABASE_DEPLOY_PASSWORD ADDP_DATABASE_RUNTIME_PASSWORD
    mysql_compose exec -T mysql sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot' <<SQL
CREATE DATABASE common;
CREATE USER 'platform_install'@'%' IDENTIFIED BY '$ADDP_DATABASE_DEPLOY_PASSWORD';
CREATE USER 'platform_run'@'%' IDENTIFIED BY '$ADDP_DATABASE_RUNTIME_PASSWORD';
GRANT ALL ON common.* TO 'platform_install'@'%';
GRANT ALL ON $owner.* TO 'platform_install'@'%';
GRANT SELECT,INSERT,UPDATE,DELETE ON common.* TO 'platform_run'@'%';
GRANT SELECT,INSERT,UPDATE,DELETE ON $owner.* TO 'platform_run'@'%';
SQL
    bash "$ROOT_DIR/scripts/test/module-platform-deployment.sh" "$MYSQL_PROJECT" "$owner"
    if [[ "$owner" == develop ]]; then
        (cd "$ROOT_DIR/develop/backend" && ADDP_TEST_MYSQL_DEVELOP_FILE_DELIVERY=1 GOWORK=off go test ./internal/repository \
            -run '^TestMySQLFileProductionDelivery$' -count=1 -timeout=90s -v) | tee "$WORK_DIR/develop-delivery.log"
        grep -q '^--- PASS: TestMySQLFileProductionDelivery ' "$WORK_DIR/develop-delivery.log"
    fi
    if [[ "$owner" != orchestrator ]]; then exit 0; fi
    (cd "$ROOT_DIR/orchestrator/backend" && ADDP_TEST_MYSQL_ORCHESTRATOR=1 GOWORK=off go test ./internal/service \
        -run '^TestMySQLOrchestratorExecutionReliability$' -count=1 -timeout=90s -v) | tee "$WORK_DIR/orchestrator.log"
    grep -q '^--- PASS: TestMySQLOrchestratorExecutionReliability ' "$WORK_DIR/orchestrator.log"
    exit 0
fi

if [ "$test_group" = platform-service-repository ]; then
    mysql_compose exec -T mysql sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot -e "ALTER DATABASE service CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin"'
    (cd "$ROOT_DIR/service/backend" && ADDP_TEST_MYSQL_SERVICE_REPOSITORY=1 GOWORK=off go test ./internal/repository \
        -run '^TestConsumerCatalogAgainstMySQL$' -count=1 -v) | tee "$WORK_DIR/service-repository.log"
    grep -q '^--- PASS: TestConsumerCatalogAgainstMySQL ' "$WORK_DIR/service-repository.log"
    exit 0
fi

if [ "$test_group" = platform-model-repository ]; then
    mysql_compose exec -T mysql sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot -e "ALTER DATABASE model CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin"'
    (cd "$ROOT_DIR/model/backend" && ADDP_TEST_MYSQL_MODEL_REPOSITORY=1 GOWORK=off go test ./internal/repository \
        -run '^TestModelRepositoryReadsAgainstMySQL$' -count=1 -v) | tee "$WORK_DIR/model-repository.log"
    grep -q '^--- PASS: TestModelRepositoryReadsAgainstMySQL ' "$WORK_DIR/model-repository.log"
    exit 0
fi

if [ "$test_group" = platform-standard-repository ]; then
    mysql_compose exec -T mysql sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot -e "ALTER DATABASE standard CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin"'
    (cd "$ROOT_DIR/standard/backend" && ADDP_TEST_MYSQL_STANDARD_REPOSITORY=1 GOWORK=off go test ./internal/repository \
        -run '^(TestStandardKeywordSearchAgainstMySQL|TestElementPublicationAgainstMySQL)$' -count=1 -v) | tee "$WORK_DIR/standard-repository.log"
    grep -q '^--- PASS: TestElementPublicationAgainstMySQL ' "$WORK_DIR/standard-repository.log"
    grep -q '^--- PASS: TestStandardKeywordSearchAgainstMySQL ' "$WORK_DIR/standard-repository.log"
    exit 0
fi

if [ "$test_group" = platform-manager-storage ]; then
    (cd "$ROOT_DIR/manager/backend" && ADDP_TEST_MYSQL_MANAGER_STORAGE=1 GOWORK=off go test ./internal/repository -run '^TestIntegrationMySQLManager(ImportSourceIsPrivateAndBoundOnce|PreviewState|ContentReceipt|SearchHistory|ProfileProtectedResultRoundTrip|UnifiedTaskDefinitionLifecycle|PreviewPolicies|PreviewArtifactIdentity)$' -count=1 -timeout=60s -v) | tee "$WORK_DIR/manager-storage.log"
    grep -q '^--- PASS: TestIntegrationMySQLManagerImportSourceIsPrivateAndBoundOnce ' "$WORK_DIR/manager-storage.log"
    grep -q '^--- PASS: TestIntegrationMySQLManagerPreviewState ' "$WORK_DIR/manager-storage.log"
    grep -q '^--- PASS: TestIntegrationMySQLManagerSearchHistory ' "$WORK_DIR/manager-storage.log"
    grep -q '^--- PASS: TestIntegrationMySQLManagerProfileProtectedResultRoundTrip ' "$WORK_DIR/manager-storage.log"
    grep -q '^--- PASS: TestIntegrationMySQLManagerUnifiedTaskDefinitionLifecycle ' "$WORK_DIR/manager-storage.log"
    grep -q '^--- PASS: TestIntegrationMySQLManagerPreviewPolicies ' "$WORK_DIR/manager-storage.log"
    grep -q '^--- PASS: TestIntegrationMySQLManagerPreviewArtifactIdentity ' "$WORK_DIR/manager-storage.log"
    grep -q '^--- PASS: TestIntegrationMySQLManagerContentReceipt ' "$WORK_DIR/manager-storage.log"
    (cd "$ROOT_DIR/manager/backend" && GOWORK=off go build -o "$WORK_DIR/manager-backend" ./cmd/server &&
        ADDP_TEST_MYSQL_MANAGER_STORAGE=1 MANAGER_MAINTENANCE_TEST_BINARY="$WORK_DIR/manager-backend" GOWORK=off go test ./internal/service -run '^TestIntegrationMySQLManagerSearchMaintenance$' -count=1 -v) | tee "$WORK_DIR/manager-maintenance.log"
    grep -q '^--- PASS: TestIntegrationMySQLManagerSearchMaintenance ' "$WORK_DIR/manager-maintenance.log"
    exit 0
fi

if [ "$test_group" = platform-export-store ]; then
    (cd "$ROOT_DIR/common" && ADDP_TEST_MYSQL_EXPORT_STORE=1 GOWORK=off go test ./exportartifact -run '^TestExportSessionStoreAgainstMySQL$' -count=1 -timeout=60s -v) | tee "$WORK_DIR/export-store.log"
    grep -q '^--- PASS: TestExportSessionStoreAgainstMySQL ' "$WORK_DIR/export-store.log"
    exit 0
fi

if [ "$test_group" = platform-execution ]; then
    mysql_compose exec -T mysql sh -ec 'exec mysql --user=root --password="$MYSQL_ROOT_PASSWORD" --execute="CREATE DATABASE manager"'
    # 两个包共用 MySQL，按顺序执行测试，依赖编译保留 Go 默认并行度。
    (
        cd "$ROOT_DIR/common" || exit 1
        for package in ./schema ./execution; do
            ADDP_TEST_MYSQL_COMMON_EXECUTION=1 GOWORK=off go test "$package" \
                -run '^(TestPlatformMySQLExecutionLifecycle|TestExecutionRetentionAssessmentAgainstMySQL|TestCleanupScanReceiptAgainstMySQL)$' -count=1 -timeout=90s -v || exit $?
        done
    ) | tee "$WORK_DIR/platform-execution.log"
    for scenario in execution_resources storage_semantics string_order session_lifecycle sql_limits \
        execution_references execution_references/delete_first_{true,false}_commit_{true,false}; do
        grep -Fq -- "--- PASS: TestPlatformMySQLExecutionLifecycle/$scenario " "$WORK_DIR/platform-execution.log"
    done
    grep -q '^--- PASS: TestPlatformMySQLExecutionLifecycle ' "$WORK_DIR/platform-execution.log"
    for outcome in {claim,renew,complete}_{rolled_back,committed}; do
        grep -Fq -- "--- PASS: TestPlatformMySQLExecutionLifecycle/worker_commit_recovery/$outcome " "$WORK_DIR/platform-execution.log"
    done
    grep -q '^--- PASS: TestCleanupScanReceiptAgainstMySQL ' "$WORK_DIR/platform-execution.log"
    grep -Fq -- '--- PASS: TestPlatformMySQLExecutionLifecycle/read_consistency ' "$WORK_DIR/platform-execution.log"
    grep -q '^--- PASS: TestExecutionRetentionAssessmentAgainstMySQL ' "$WORK_DIR/platform-execution.log"
    grep -Fq -- '--- PASS: TestExecutionRetentionAssessmentAgainstMySQL/query_results ' "$WORK_DIR/platform-execution.log"
    (cd "$ROOT_DIR/system/backend" && GOWORK=off go build -o "$WORK_DIR/system-server" ./cmd/server)
    (cd "$ROOT_DIR/manager/backend" && GOWORK=off go build -o "$WORK_DIR/manager-backend" ./cmd/server)
    bash "$ROOT_DIR/scripts/test/mysql-manager-install-contract.sh" "$WORK_DIR" "$MYSQL_PROJECT" "$mysql_port"
    (cd "$ROOT_DIR/manager/backend" && ADDP_TEST_MYSQL_MANAGER_QUEUE=1 GOWORK=off go test ./internal/repository \
        -run '^TestIntegrationMySQLManager(Queue|ProfileActorPersistenceAndReuse|GLBOutputPublication)$' -count=1 -timeout=60s -v) | tee "$WORK_DIR/manager-queue.log"
    grep -q '^--- PASS: TestIntegrationMySQLManagerGLBOutputPublication ' "$WORK_DIR/manager-queue.log"
    grep -q '^--- PASS: TestIntegrationMySQLManagerProfileActorPersistenceAndReuse ' "$WORK_DIR/manager-queue.log"
    grep -q '^--- PASS: TestIntegrationMySQLManagerQueue ' "$WORK_DIR/manager-queue.log"
    (cd "$ROOT_DIR/manager/backend" && ADDP_TEST_MYSQL_MANAGER_QUEUE=1 GOWORK=off go test ./internal/service \
        -run '^TestIntegrationMySQLManagerUploadContinuationNeverReplaysWrites$' -count=1 -v) | tee "$WORK_DIR/manager-upload.log"
    grep -q '^--- PASS: TestIntegrationMySQLManagerUploadContinuationNeverReplaysWrites ' "$WORK_DIR/manager-upload.log"
    (
        export ADDP_INFRA_DATABASE_PROVIDER=mysql ADDP_MYSQL_HOST=127.0.0.1 ADDP_MYSQL_PORT="$mysql_port"
        export ADDP_DATABASE_DEPLOY_USER=security_deploy_gate ADDP_DATABASE_RUNTIME_USER=security_run_gate
        ADDP_DATABASE_DEPLOY_PASSWORD=$(openssl rand -hex 24)
        ADDP_DATABASE_RUNTIME_PASSWORD=$(openssl rand -hex 24)
        export ADDP_DATABASE_DEPLOY_PASSWORD ADDP_DATABASE_RUNTIME_PASSWORD
        mysql_compose exec -T mysql sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot' <<SQL
CREATE DATABASE security;
CREATE USER 'security_deploy_gate'@'%' IDENTIFIED BY '$ADDP_DATABASE_DEPLOY_PASSWORD';
CREATE USER 'security_run_gate'@'%' IDENTIFIED BY '$ADDP_DATABASE_RUNTIME_PASSWORD';
GRANT ALL ON security.* TO 'security_deploy_gate'@'%';
GRANT SELECT ON common.* TO 'security_deploy_gate'@'%';
GRANT SELECT,INSERT,UPDATE,DELETE ON security.* TO 'security_run_gate'@'%';
GRANT SELECT ON common.* TO 'security_run_gate'@'%';
SQL
        cd "$ROOT_DIR/security/backend"
        GOWORK=off go build -o "$WORK_DIR/security-backend" ./cmd/server
        ADDP_TEST_SECURITY_PREPARED_RUNTIME=missing GOWORK=off go test ./internal/repository -run '^TestSecurityPreparedRuntime$' -count=1
        "$WORK_DIR/security-backend" prepare-database
        before=$(mysql_compose exec -T mysql sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysqldump --no-data --skip-comments --no-tablespaces -uroot security' | shasum -a 256)
        ADDP_TEST_SECURITY_PREPARED_RUNTIME=ready GOWORK=off go test ./internal/repository -run '^TestSecurityPreparedRuntime$' -count=1
        "$WORK_DIR/security-backend" prepare-database
        ADDP_TEST_SECURITY_PREPARED_RUNTIME=ready GOWORK=off go test ./internal/repository -run '^TestSecurityPreparedRuntime$' -count=1
        after=$(mysql_compose exec -T mysql sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysqldump --no-data --skip-comments --no-tablespaces -uroot security' | shasum -a 256)
        test "$before" = "$after"
    )
    (cd "$ROOT_DIR/security/backend" && ADDP_TEST_MYSQL_SECURITY_STORAGE=1 GOWORK=off go test ./internal/service \
        -run '^TestProtectionAccessScopesAgainstMySQL$' -count=1 -v) | tee "$WORK_DIR/security-storage.log"
    grep -q '^--- PASS: TestProtectionAccessScopesAgainstMySQL ' "$WORK_DIR/security-storage.log"
    exit 0
fi

if [ "$test_group" = platform-common-install ]; then
    (cd "$ROOT_DIR/system/backend" && GOWORK=off go build -o "$WORK_DIR/system-server" ./cmd/server &&
        GOWORK=off go test -c -o "$WORK_DIR/common-startup.test" ./internal/repository)
    bash "$ROOT_DIR/scripts/test/mysql-common-install-contract.sh" "$WORK_DIR" "$MYSQL_PROJECT" "$mysql_port"
    exit 0
fi

if [ "$test_group" = platform-system-install ] || [ "$test_group" = platform-source-grant-boundary ]; then
    (cd "$ROOT_DIR/system/backend" && GOWORK=off go build -o "$WORK_DIR/system-server" ./cmd/server)
fi

if [ "$test_group" = platform-system-install ]; then
    (cd "$ROOT_DIR/system/backend" && GOWORK=off go build -o "$WORK_DIR/iam-bootstrap" ./cmd/iam-bootstrap)
    (cd "$ROOT_DIR/gateway" && GOWORK=off go build -o "$WORK_DIR/gateway" ./cmd/gateway)
    bash "$ROOT_DIR/scripts/test/mysql-system-install-contract.sh" "$WORK_DIR" "$MYSQL_PROJECT" "$mysql_port"
    exit 0
fi

if [[ "$test_group" == platform-inference-install || "$test_group" == platform-workbench-install ]]; then
    owner=inference
    if [[ "$test_group" == platform-workbench-install ]]; then owner=workbench; fi
    export ADDP_INFRA_DATABASE_PROVIDER=mysql ADDP_MYSQL_HOST=127.0.0.1 ADDP_MYSQL_PORT="$mysql_port"
    export ADDP_DATABASE_DEPLOY_USER=platform_deploy ADDP_DATABASE_RUNTIME_USER=platform_runtime
    ADDP_DATABASE_DEPLOY_PASSWORD=$(openssl rand -hex 24)
    ADDP_DATABASE_RUNTIME_PASSWORD=$(openssl rand -hex 24)
    export ADDP_DATABASE_DEPLOY_PASSWORD ADDP_DATABASE_RUNTIME_PASSWORD
    docker exec -i "$MYSQL_PROJECT" sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot' <<SQL
CREATE USER 'platform_deploy'@'%' IDENTIFIED BY '$ADDP_DATABASE_DEPLOY_PASSWORD';
CREATE USER 'platform_runtime'@'%' IDENTIFIED BY '$ADDP_DATABASE_RUNTIME_PASSWORD';
GRANT ALL ON ${owner}.* TO 'platform_deploy'@'%';
GRANT SELECT,INSERT,UPDATE,DELETE ON ${owner}.* TO 'platform_runtime'@'%';
SQL
    if [[ "$owner" == workbench ]]; then
        cd "$ROOT_DIR/workbench/backend"
        GOWORK=off go build -o "$WORK_DIR/workbench" ./cmd/server
        python3 "$ROOT_DIR/scripts/test/module-platform-startup.py" "$WORK_DIR/workbench" missing workbench
        status=0
        "$WORK_DIR/workbench" prepare-database > "$WORK_DIR/triggers.sql" || status=$?
        case "$status" in
            0) ;;
            3) docker exec -i "$MYSQL_PROJECT" sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot workbench' < "$WORK_DIR/triggers.sql" ;;
            *) exit "$status" ;;
        esac
        "$WORK_DIR/workbench" prepare-database
        unset ADDP_DATABASE_DEPLOY_USER ADDP_DATABASE_DEPLOY_PASSWORD
        workbench_schema_fingerprint() {
            mysql_compose exec -T mysql sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysqldump --no-data --skip-comments --no-tablespaces -uroot workbench' | shasum -a 256
        }
        before=$(workbench_schema_fingerprint)
        python3 "$ROOT_DIR/scripts/test/module-platform-startup.py" "$WORK_DIR/workbench" ready
        python3 "$ROOT_DIR/scripts/test/module-platform-startup.py" "$WORK_DIR/workbench" ready
        [[ "$before" == "$(workbench_schema_fingerprint)" ]]
        echo 'Workbench MySQL schema unchanged across both restricted runtime starts'
        ADDP_TEST_WORKBENCH_PLATFORM=1 GOWORK=off go test ./internal/repository -run '^TestWorkbenchDataApplicationRepositoryAgainstMySQL$' -count=1 -v | tee "$WORK_DIR/workbench.log"
        grep -q '^--- PASS: TestWorkbenchDataApplicationRepositoryAgainstMySQL ' "$WORK_DIR/workbench.log"
        exit 0
    fi
    cd "$ROOT_DIR/inference/backend"
    GOWORK=off go build -o "$WORK_DIR/inference" ./cmd/server
    python3 "$ROOT_DIR/scripts/test/inference-platform-startup.py" "$WORK_DIR/inference" unprepared
    "$WORK_DIR/inference" prepare-database
    "$WORK_DIR/inference" prepare-database
    unset ADDP_DATABASE_DEPLOY_USER ADDP_DATABASE_DEPLOY_PASSWORD
    python3 "$ROOT_DIR/scripts/test/inference-platform-startup.py" "$WORK_DIR/inference"
    ADDP_TEST_INFERENCE_PLATFORM=1 GOWORK=off go test ./internal/repository -run '^TestInferencePlatformStore$' -count=1 -v | tee "$WORK_DIR/inference.log"
    grep -q '^--- PASS: TestInferencePlatformStore ' "$WORK_DIR/inference.log"
    exit 0
fi

if [ "$test_group" = platform-gateway-install ]; then
    export ADDP_DATABASE_DEPLOY_USER=platform_deploy ADDP_DATABASE_RUNTIME_USER=platform_runtime
    ADDP_DATABASE_DEPLOY_PASSWORD=$(openssl rand -hex 24)
    ADDP_DATABASE_RUNTIME_PASSWORD=$(openssl rand -hex 24)
    export ADDP_DATABASE_DEPLOY_PASSWORD ADDP_DATABASE_RUNTIME_PASSWORD
    docker exec -i "$MYSQL_PROJECT" sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql --protocol=TCP -h127.0.0.1 -uroot' <<SQL
CREATE USER 'platform_deploy'@'%' IDENTIFIED BY '$ADDP_DATABASE_DEPLOY_PASSWORD';
CREATE USER 'platform_runtime'@'%' IDENTIFIED BY '$ADDP_DATABASE_RUNTIME_PASSWORD';
GRANT ALL ON gateway.* TO 'platform_deploy'@'%';
GRANT SELECT,INSERT,UPDATE,DELETE ON gateway.* TO 'platform_runtime'@'%';
SQL
    (cd "$ROOT_DIR/gateway" && GOWORK=off go build -o "$WORK_DIR/gateway" ./cmd/gateway)
    bash "$ROOT_DIR/scripts/test/mysql-gateway-install-contract.sh" "$WORK_DIR" "$MYSQL_PROJECT" "$mysql_port"
    exit 0
fi

if [ "$test_group" = platform-system-registry ]; then
    (cd "$ROOT_DIR/system/backend" && ADDP_TEST_MYSQL_SYSTEM_REGISTRY=1 GOWORK=off go test ./internal/repository \
        -run '^TestModuleRegistryAgainstMySQL$' -count=1 -timeout=90s -v) | tee "$WORK_DIR/platform-system-registry.log"
    grep -q '^--- PASS: TestModuleRegistryAgainstMySQL ' "$WORK_DIR/platform-system-registry.log"
    exit 0
fi

if [ "$test_group" = platform-system-iam-foundation ]; then
    # Both historical states must start without the revision 35 permission.
    for binding_state in binding_already_exists binding_skipped_by_the_old_upgrade; do
        if [ "$binding_state" = binding_skipped_by_the_old_upgrade ]; then
            # This instance belongs exclusively to --local-disposable. Recreate
            # its empty System fixture with the same server defaults.
            mysql_compose exec -T mysql sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot' <<'SQL'
DROP DATABASE `system`;
CREATE DATABASE `system`;
SQL
        fi
        log="$WORK_DIR/platform-system-iam-foundation-$binding_state.log"
        (cd "$ROOT_DIR/system/backend" && ADDP_TEST_MYSQL_SYSTEM_IAM_FOUNDATION=1 ADDP_TEST_MYSQL_REV33_BINDING="$binding_state" \
            GOWORK=off go test ./internal/migration -run '^TestMySQLIAMFoundation$' -count=1 -timeout=90s -v) | tee "$log"
        grep -q "^ *--- PASS: TestMySQLIAMFoundation/revision_33_map_publication/$binding_state " "$log"
        grep -q '^--- PASS: TestMySQLIAMFoundation ' "$log"
    done
    mysql_compose exec -T mysql sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot' <<'SQL'
CREATE DATABASE cdc_business;
CREATE USER 'cdc_registrar'@'%' IDENTIFIED BY 'registrar-test-only';
CREATE USER 'cdc_worker'@'%' IDENTIFIED BY 'worker-test-only';
SQL
    mysql_compose exec -T mysql sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot cdc_business' < "$ROOT_DIR/common/engine/plugins/mysql/cdc_target_registration.sql"
    mysql_compose exec -T mysql sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot' <<'SQL'
GRANT SELECT, INSERT(apply_identity,tenant_id,task_id,engine_id,target_name,server_uuid,engine_version,definition_hash,revision,expires_at), UPDATE(revision,engine_version,definition_hash,expires_at) ON cdc_business._addp_transfer_cdc_approvals TO 'cdc_registrar'@'%';
GRANT CREATE, SELECT, INSERT, UPDATE, DELETE ON cdc_business.orders TO 'cdc_worker'@'%';
REVOKE CREATE ON cdc_business.orders FROM 'cdc_worker'@'%';
SQL
    (cd "$ROOT_DIR/system/backend" && ADDP_TEST_MYSQL_CDC_REGISTRATION=1 GOWORK=off go test ./internal/service \
        -run '^Test(MySQLCDCTargetRegistrar|TableWriteNativeIdentityAgainstMySQL)$' -count=1 -timeout=60s -v) | tee "$WORK_DIR/cdc-registration.log"
    grep -q '^--- PASS: TestTableWriteNativeIdentityAgainstMySQL ' "$WORK_DIR/cdc-registration.log"
    grep -q '^--- PASS: TestMySQLCDCTargetRegistrar ' "$WORK_DIR/cdc-registration.log"
    exit 0
fi

if [ "$test_group" = platform-source-grant-boundary ]; then
    bash "$ROOT_DIR/scripts/test/mysql-source-grant-boundary.sh" "$MYSQL_PROJECT" "$WORK_DIR"
    exit 0
fi

if [ "$test_group" = platform-system-request ]; then
    (cd "$ROOT_DIR/system/backend" && ADDP_TEST_MYSQL_SYSTEM_REQUEST_LOCK=1 GOWORK=off go test ./internal/engineaccess \
        -run '^TestSystemAccess(Request|Target)LockAgainstMySQL$' -count=1 -timeout=90s -v) | tee "$WORK_DIR/platform-system-request.log"
    grep -q '^--- PASS: TestSystemAccessRequestLockAgainstMySQL ' "$WORK_DIR/platform-system-request.log"
    grep -q '^--- PASS: TestSystemAccessTargetLockAgainstMySQL ' "$WORK_DIR/platform-system-request.log"
    exit 0
fi

if [ "$test_group" = platform-meta-scan ]; then
    mysql_compose exec -T mysql sh -ec 'exec mysql --user=root --password="$MYSQL_ROOT_PASSWORD" --execute="CREATE DATABASE common"'
    (cd "$ROOT_DIR/system/backend" && GOWORK=off go build -o "$WORK_DIR/system-server" ./cmd/server)
    (cd "$ROOT_DIR/meta/backend" && GOWORK=off go build -o "$WORK_DIR/meta-server" ./cmd/server)
    export ADDP_TEST_META_SOURCE_PASSWORD
    ADDP_TEST_META_SOURCE_PASSWORD=$(openssl rand -hex 24)
    export ADDP_DATABASE_RUNTIME_USER=worker_gate
    ADDP_DATABASE_RUNTIME_PASSWORD=$(openssl rand -hex 24)
    export ADDP_DATABASE_RUNTIME_PASSWORD
    bash "$ROOT_DIR/scripts/test/mysql-meta-install-contract.sh" "$WORK_DIR" "$MYSQL_PROJECT" "$mysql_port"
    (cd "$ROOT_DIR/meta/backend" && ADDP_TEST_MYSQL_META_SCAN=1 GOWORK=off go test ./internal/service \
        -run '^TestMetaClaimAndTaskSummaryAgainstMySQL$' -count=1 -timeout=90s -v) | tee "$WORK_DIR/platform-meta-scan.log"
    grep -q '^--- PASS: TestMetaClaimAndTaskSummaryAgainstMySQL ' "$WORK_DIR/platform-meta-scan.log"
    (cd "$ROOT_DIR/meta/backend" && GOWORK=off go build -o "$WORK_DIR/meta-worker" ./cmd/worker)
    mysql_container=$(mysql_compose ps -q mysql)
    mysql_admin_command=(docker exec -i "$mysql_container" sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -h127.0.0.1 -uroot -NB meta')
    mysql_admin() { "${mysql_admin_command[@]}"; }
    mysql_admin <<SQL
GRANT SELECT, INSERT, UPDATE, DELETE ON meta.* TO 'worker_gate'@'%';
GRANT SELECT, INSERT, UPDATE, DELETE ON common.* TO 'worker_gate'@'%';
SQL
    (cd "$ROOT_DIR/meta/backend" && ADDP_TEST_META_MYSQL_CATALOG=1 GOWORK=off go test ./internal/scanruntime \
        -run '^TestMySQLScanCatalog$' -count=1 -timeout=90s -v) | tee "$WORK_DIR/meta-catalog.log"
    grep -q '^--- PASS: TestMySQLScanCatalog ' "$WORK_DIR/meta-catalog.log"
    (cd "$ROOT_DIR/meta/backend" && ADDP_INFRA_DATABASE_PROVIDER=mysql ADDP_MYSQL_HOST=127.0.0.1 ADDP_MYSQL_PORT="$mysql_port" ADDP_TEST_LINEAGE_CONCURRENCY=1 ADDP_TEST_CATALOG_FEED=1 GOWORK=off go test ./internal/service -run '^Test(LineageProjectionConcurrency|CatalogFeedConcurrentAppend)$' -count=1 -timeout=60s -v) | tee "$WORK_DIR/lineage-concurrency.log"
    grep -q '^--- PASS: TestLineageProjectionConcurrency ' "$WORK_DIR/lineage-concurrency.log"
    grep -q '^--- PASS: TestCatalogFeedConcurrentAppend ' "$WORK_DIR/lineage-concurrency.log"
    (cd "$ROOT_DIR/system/backend" && ADDP_INFRA_DATABASE_PROVIDER=mysql ADDP_MYSQL_HOST=127.0.0.1 ADDP_MYSQL_PORT="$mysql_port" ADDP_TEST_HEARTBEAT_RETENTION=1 GOWORK=off go test ./internal/service -run '^TestSystemRuntimeHeartbeatRetention$' -count=1 -v) | tee "$WORK_DIR/retention.log"
    grep -q '^--- PASS: TestSystemRuntimeHeartbeatRetention ' "$WORK_DIR/retention.log"
    mysql_admin <<'SQL'
SET GLOBAL log_output='TABLE';
SET GLOBAL general_log=ON;
SQL
    restart_status=0
    python3 "$ROOT_DIR/scripts/test/meta-database-restart-contract.py" "$WORK_DIR" mysql "${mysql_admin_command[@]}" || restart_status=$?
    echo "SET GLOBAL general_log=OFF" | mysql_admin
    runtime_ddl=$(echo "SELECT COUNT(*) FROM mysql.general_log WHERE SUBSTRING_INDEX(user_host,'[',1) = 'worker_gate' AND command_type IN ('Query','Execute') AND CAST(argument AS CHAR CHARACTER SET utf8mb4) REGEXP '^[[:space:]]*(CREATE|DROP|ALTER|TRUNCATE|RENAME)[[:space:]]'" | mysql_admin)
    stopped_heartbeats=$(echo "SELECT COUNT(*) FROM common.background_runtime_heartbeats WHERE module='meta' AND runtime_name='scan' AND stopped_at IS NOT NULL" | mysql_admin)
    echo "MySQL Meta restart: runtime DDL=$runtime_ddl (expected 0), stopped heartbeats=$stopped_heartbeats (expected 2)"
    test "$runtime_ddl" = 0
    test "$stopped_heartbeats" = 2
    echo 'MySQL: no runtime DDL in the general query log during two starts and stops'
    test "$restart_status" = 0
    test "$(echo "SELECT COUNT(*) FROM startup_schema_revision WHERE owner='meta' AND version>0 AND pending_version=0" | mysql_admin)" = 1
    echo "DELETE FROM startup_schema_revision WHERE owner='meta'" | mysql_admin
    (cd "$ROOT_DIR/common" && ADDP_TEST_STARTUP_BINARY="$WORK_DIR/meta-server" ADDP_TEST_STARTUP_REASON='schema meta version mismatch: database=0' GOWORK=off go test ./infra/bootstrap -run '^TestMySQLRuntimeStartupRefusal$' -count=1 -v)
    export ADDP_TEST_STARTUP_BINARY="$WORK_DIR/meta-worker"
    (cd "$ROOT_DIR/common" && ADDP_TEST_STARTUP_REASON='schema meta version mismatch: database=0' GOWORK=off go test ./infra/bootstrap -run '^TestMySQLRuntimeStartupRefusal$' -count=1 -v)
    echo "UPDATE common.startup_schema_revision SET pending_version=version+1 WHERE owner='common'" | mysql_admin
    (cd "$ROOT_DIR/common" && ADDP_TEST_STARTUP_REASON='schema common has unfinished MySQL migration' GOWORK=off go test ./infra/bootstrap -run '^TestMySQLRuntimeStartupRefusal$' -count=1 -v)
    exit 0
fi

if [ "$test_group" = platform-database ]; then
    if [ "$local_disposable" = true ]; then
        export ADDP_TEST_MYSQL_PLATFORM_DATABASE=addp_platform_mysql_test
    fi
    : "${ADDP_TEST_MYSQL_PLATFORM_DATABASE:?Use a pre-created disposable platform test database}"
    case "$ADDP_TEST_MYSQL_PLATFORM_DATABASE" in
        addp_ci|addp_platform_mysql_test) ;;
        *) echo 'unsupported platform test database name' >&2; exit 2 ;;
    esac
    (cd "$ROOT_DIR/common" && GOWORK=off go test ./infra/database/mysql -run '^TestPlatformConnectionAgainstMySQL$' -count=1 -timeout=45s -v) \
        | tee "$WORK_DIR/platform-mysql.log"
    grep -q '^--- PASS: TestPlatformConnectionAgainstMySQL ' "$WORK_DIR/platform-mysql.log"
    (cd "$ROOT_DIR/common" && GOWORK=off go test ./domainreference -run '^TestReferencePageAgainstMySQL$' -count=1 -timeout=45s -v) | tee "$WORK_DIR/platform-references.log"
    grep -q '^--- PASS: TestReferencePageAgainstMySQL ' "$WORK_DIR/platform-references.log"
    (cd "$ROOT_DIR/common" && GOWORK=off go test ./schema -run '^TestPlatformMySQLSchemaMigration$' -count=1 -timeout=60s -v) \
        | tee "$WORK_DIR/platform-migration.log"
    grep -q '^--- PASS: TestPlatformMySQLSchemaMigration ' "$WORK_DIR/platform-migration.log"
    (cd "$ROOT_DIR/gateway" && GOWORK=off go test ./internal/middleware -run '^TestGatewayAccessLogAgainstMySQL$' -count=1 -timeout=60s -v) \
        | tee "$WORK_DIR/platform-gateway.log"
    grep -q '^--- PASS: TestGatewayAccessLogAgainstMySQL ' "$WORK_DIR/platform-gateway.log"
    exit 0
fi

if [ "$recovery_mode" = inspect ]; then
    (cd "$ROOT_DIR/common" && ADDP_MYSQL_INTEGRATION=1 ADDP_MYSQL_PROVIDER_FIXTURE_INSPECT=1 \
        go test ./engine/plugins/mysql -run '^TestIntegrationMySQLProviderFixtureInspect$' -count=1 -v)
    echo 'Read-only test catalog inspection finished (not a Provider T2 pass)'
    exit 0
fi
if [ "$recovery_mode" = cleanup ]; then
    printf '%s\n' "${recovery_names[@]}" > "$ADDP_MYSQL_PROVIDER_FIXTURE_MANIFEST"
    echo 'Explicit test fixture recovery requested (not a Provider T2 pass)'
    exit 0
fi

test_pattern='^TestIntegrationMySQL(CDCExactTargetCreation|TypedJSONWrites|AnalyticalInstance|AnalyticalText|AnalyticalDateBuckets|AnalyticalScan|AnalyticalRelations|AnalyticalCalendar|AnalyticalExpressions|AnalyticalArithmetic|LosslessAnalyticalInteger|BoundedWatermarkResumeAndIdempotentUpsert|DataProtectionReadContracts|GuardedSpatialTableRead|FileGDBSourceShapes|ResultSchema|SharedSQLPool|OutputRewrite|QueryReadSession)$'
if [ "$test_group" = shared-sql-pool ]; then
    test_pattern='^TestIntegrationMySQLSharedSQLPool$'
fi
if [ "$test_group" = cdc-target ]; then
    test_pattern='^TestIntegrationMySQLCDCExactTargetCreation$'
fi
if [ "$test_group" = typed-write ]; then
    test_pattern='^TestIntegrationMySQLTypedJSONWrites$'
fi
if [ "$test_group" = guarded-spatial-read ]; then
    test_pattern='^TestIntegrationMySQL(GuardedSpatialTableRead|FileGDBSourceShapes)$'
fi

cd "$ROOT_DIR/common"
ADDP_MYSQL_INTEGRATION=1 \
    go test ./engine/plugins/mysql \
    -run "$test_pattern" \
    -count=1 -v 2>&1 | tee "$WORK_DIR/common-mysql-data-protection.log"

if grep -q -- '--- SKIP:' "$WORK_DIR/common-mysql-data-protection.log"; then
    echo "MySQL data protection provider gate refuses skipped tests" >&2
    exit 1
fi

if [ "$test_group" = all ] || [ "$test_group" = cdc-target ]; then
    grep -q -- '--- PASS: TestIntegrationMySQLCDCExactTargetCreation ' "$WORK_DIR/common-mysql-data-protection.log" || {
        echo 'MySQL CDC exact target creation test did not pass' >&2
        exit 1
    }
fi

if [ "$test_group" = all ] || [ "$test_group" = shared-sql-pool ]; then
    grep -q -- '--- PASS: TestIntegrationMySQLSharedSQLPool ' "$WORK_DIR/common-mysql-data-protection.log" || {
        echo 'MySQL gate requires the native shared SQL pool test' >&2
        exit 1
    }
fi

if [ "$test_group" = all ] || [ "$test_group" = guarded-spatial-read ]; then
    grep -q -- '--- PASS: TestIntegrationMySQLGuardedSpatialTableRead ' "$WORK_DIR/common-mysql-data-protection.log" || {
        echo 'MySQL guarded spatial table read test did not pass' >&2
        exit 1
    }
    grep -q -- '--- PASS: TestIntegrationMySQLFileGDBSourceShapes ' "$WORK_DIR/common-mysql-data-protection.log" || {
        echo 'MySQL FileGDB source shapes test did not pass' >&2
        exit 1
    }
fi

if [ "$test_group" != all ]; then
    echo "Common MySQL $test_group group passed (not the full gate)"
    exit 0
fi

grep -q -- '--- PASS: TestIntegrationMySQLOutputRewrite ' "$WORK_DIR/common-mysql-data-protection.log" || {
    echo 'MySQL output rewrite equivalence test did not pass' >&2
    exit 1
}

cd "$ROOT_DIR/manager/backend"
go test ./internal/api ./internal/protection \
    -run '^(TestPreviewProtection|TestProtectProfile)' \
    -count=1 -v 2>&1 | tee "$WORK_DIR/manager-protection-contract.log"

cd "$ROOT_DIR/develop/backend"
go test ./internal/protection \
    -run '^(TestGate|TestExecutionBarrier)' \
    -count=1 -v 2>&1 | tee "$WORK_DIR/develop-protection-contract.log"

cd "$ROOT_DIR/service/backend"
go test ./internal/protection ./internal/service \
    -run '^(TestGate|TestAcknowledgementBarrier|TestTableQueryPlanUsesPublishedColumnsWithoutWildcard)' \
    -count=1 -v 2>&1 | tee "$WORK_DIR/service-protection-contract.log"

cd "$ROOT_DIR/transfer/backend"
go test ./internal/protection ./internal/executor ./internal/service \
    -run '^(TestGate|TestProtectedTableBatchReader|TestPrepareBoundedTableSourceProtection)' \
    -count=1 -v 2>&1 | tee "$WORK_DIR/transfer-protection-contract.log"
