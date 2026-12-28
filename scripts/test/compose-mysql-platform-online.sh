#!/usr/bin/env bash
# MySQL Compose acceptance on a disposable GitHub runner or Linux VM.
set -euo pipefail
umask 077
HARNESS=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd -P)
cd "$HARNESS"
hosted=true
linux_session=
scoped_restore=false
transfer_stage=
offline_restore=false
packaged_release=false
native_arch=amd64
if (( $# == 0 )); then
  [[ "${GITHUB_ACTIONS:-}" == true && "${GITHUB_EVENT_NAME:-}" == workflow_dispatch &&
     "${RUNNER_ENVIRONMENT:-}" == github-hosted && "${RUNNER_OS:-}" == Linux && "${RUNNER_ARCH:-}" == X64 ]]
  [[ $(git rev-parse HEAD) == "${GITHUB_SHA:?}" && -z $(git status --porcelain) && ! -e .env ]]
  [[ "${GITHUB_RUN_ID:?}" =~ ^[0-9]+$ && "${GITHUB_RUN_ATTEMPT:?}" =~ ^[0-9]+$ ]]
  docker info >/dev/null
  harness_commit=$GITHUB_SHA
  run_id=$GITHUB_RUN_ID run_attempt=$GITHUB_RUN_ATTEMPT
  work_root=${RUNNER_TEMP:?}
else
  if [[ $# -lt 3 || ! "$2" =~ ^[0-9a-f]{40}$ || "$3" != /* ]]; then
    echo "usage: $0 {--disposable-linux-kafka-cdc|--disposable-linux-standard-restore|--disposable-linux-standard-restore-scoped|--export-linux-standard-backup|--export-linux-standard-backup-full|--import-linux-standard-backup|--import-linux-standard-backup-offline} PRODUCT_SHA /absolute/new-evidence-dir [transfer arguments]" >&2
    exit 2
  fi
  case "$1" in
    --disposable-linux-kafka-cdc)
      [[ $# == 3 ]]
      linux_suite=full-kafka-cdc-restart
      disposable_opt_in=${ADDP_TEST_FULL_KAFKA_DISPOSABLE:-}
      linux_product=mysql-kafka-product
      linux_search=meilisearch
      ;;
    --disposable-linux-standard-restore|--disposable-linux-standard-restore-scoped|--export-linux-standard-backup|--export-linux-standard-backup-full|--import-linux-standard-backup|--import-linux-standard-backup-offline)
      linux_suite=standard-rustfs-restore
      disposable_opt_in=${ADDP_TEST_STANDARD_RESTORE_DISPOSABLE:-}
      linux_product=mysql-standard-product
      linux_search=elasticsearch
      case "$1" in
        --disposable-linux-standard-restore-scoped|--export-linux-standard-backup|--import-linux-standard-backup)
          scoped_restore=true
          linux_search=meilisearch
          ;;
        --import-linux-standard-backup-offline) offline_restore=true ;;
      esac
      case "$1" in
        --export-linux-standard-backup|--export-linux-standard-backup-full)
          [[ $# == 4 && "$4" == /* && -f "$4" ]]
          transfer_stage=export
          recipient_file=$4
          ;;
        --import-linux-standard-backup|--import-linux-standard-backup-offline)
          [[ $# == 6 && "$4" == /* && -f "$4" && "$5" == /* && -f "$5" && "$6" =~ ^[a-f0-9]{64}$ ]]
          transfer_stage=import
          ciphertext=$4 transfer_identity=$5 ciphertext_sha=$6
          ;;
        *) [[ $# == 3 ]] ;;
      esac
      ;;
    *) echo "unknown disposable Linux suite" >&2; exit 2 ;;
  esac
  if [[ "$disposable_opt_in" != 1 || "${GITHUB_ACTIONS:-}" == true || $(id -u) == 0 ]]; then
    echo "acceptance requires an explicitly selected disposable Linux VM and a non-root operator" >&2
    exit 2
  fi
  case "$(uname -sm)" in
    'Linux x86_64'|'Linux amd64') native_arch=amd64 ;;
    'Linux aarch64'|'Linux arm64') native_arch=arm64 ;;
    *) echo "acceptance requires Linux amd64 or arm64" >&2; exit 2 ;;
  esac
  hosted=false
  harness_commit=$(git rev-parse HEAD)
  [[ -z $(git status --porcelain) && ! -e .env ]]
  git merge-base --is-ancestor "$2" "$harness_commit"
  # The full release uses fixed project names and loopback ports on this VM.
  unset DOCKER_HOST DOCKER_TLS_VERIFY DOCKER_CERT_PATH
  export DOCKER_CONTEXT=default
  endpoint=$(docker context inspect default --format '{{.Endpoints.docker.Host}}')
  if [[ "$endpoint" != unix:///var/run/docker.sock ]]; then
    echo "acceptance requires the default Docker context on unix:///var/run/docker.sock" >&2
    exit 2
  fi
  daemon=$(docker info --format '{{.OSType}}/{{.Architecture}}')
  case "$native_arch:$daemon" in
    amd64:linux/x86_64|amd64:linux/amd64|arm64:linux/aarch64|arm64:linux/arm64) ;;
    *) echo "acceptance requires a native Linux Docker engine matching the VM architecture" >&2; exit 2 ;;
  esac
  export DOCKER_DEFAULT_PLATFORM="linux/$native_arch"
  containers=$(docker ps -aq)
  volumes=$(docker volume ls -q)
  networks=$(docker network ls --format '{{.Name}}' | LC_ALL=C sort)
  if [[ -n "$containers" || -n "$volumes" || "$networks" != $'bridge\nhost\nnone' ]]; then
    echo "acceptance requires an empty local Docker engine (no containers, volumes or custom networks)" >&2
    exit 2
  fi
  sudo -n true
  if [[ -n "$transfer_stage" ]]; then command -v age >/dev/null; fi
  if [[ "$offline_restore" == true ]]; then
    [[ "${ADDP_OFFLINE_COMPOSE_PACKAGE:?}" == /* && -d "$ADDP_OFFLINE_COMPOSE_PACKAGE" &&
       "${ADDP_OFFLINE_BACKUP_PYTHON:?}" == /* && -x "$ADDP_OFFLINE_BACKUP_PYTHON" ]]
    unset HTTP_PROXY HTTPS_PROXY ALL_PROXY http_proxy https_proxy all_proxy
    packaged_release=true
  elif [[ "$1" == --export-linux-standard-backup-full && -n "${ADDP_OFFLINE_COMPOSE_PACKAGE:-}" ]]; then
    [[ "$ADDP_OFFLINE_COMPOSE_PACKAGE" == /* && -d "$ADDP_OFFLINE_COMPOSE_PACKAGE" &&
       "${ADDP_OFFLINE_BACKUP_PYTHON:?}" == /* && -x "$ADDP_OFFLINE_BACKUP_PYTHON" ]]
    packaged_release=true
  fi
  evidence=$(realpath -m -- "$3")
  if [[ "$evidence" == "$HARNESS" || "$evidence" == "$HARNESS/"* ]]; then
    echo "the evidence directory must be outside the harness checkout" >&2
    exit 2
  fi
  mkdir -m 700 -- "$evidence"
  export ADDP_ONLINE_ARTIFACT_DIR="$evidence" ADDP_MYSQL_ONLINE_SUITE="$linux_suite"
  export ADDP_MYSQL_PRODUCT_COMMIT_INPUT="$2" ADDP_MYSQL_SEARCH_PROVIDER_INPUT="$linux_search"
  export REGISTRY=localhost:5001
  run_id=$(date +%s)
  run_attempt=$$
  linux_session=$(mktemp -d)
  trap 'rm -rf -- "$linux_session"' EXIT
  work_root=$linux_session
  (
    # Bind-mounted product files must be readable by container UIDs.
    umask 022
    git clone --shared --no-checkout "$HARNESS" "$work_root/$linux_product"
    git -C "$work_root/$linux_product" checkout --detach "$ADDP_MYSQL_PRODUCT_COMMIT_INPUT"
    if [[ "$linux_suite" == standard-rustfs-restore && "$transfer_stage" != import ]]; then
      git clone --shared --no-checkout "$HARNESS" "$work_root/mysql-standard-identity"
      git -C "$work_root/mysql-standard-identity" checkout --detach "$ADDP_MYSQL_PRODUCT_COMMIT_INPUT"
      git -C "$work_root/mysql-standard-identity" apply --ignore-space-change "$HARNESS/scripts/test/standard-document-mysql-identity.patch"
    fi
  )
fi

mask_hosted_secrets() {
  if [[ "$hosted" == true ]]; then printf '::add-mask::%s\n' "$@"; fi
}

prepare_manager_search_cutover_release() {
  # The production launcher reloads .env, so build from the exact target
  # deployment file that will be installed after the original ingress closes.
  cp -p .env "$work/search-cutover-source.env"
  python3 - <<'PYCUTOVERENV'
import os
from pathlib import Path
import shlex

env_file = Path(".env")
target = {key: os.environ[key] for key in
          ("ADDP_ELASTICSEARCH_URL", "ADDP_ELASTICSEARCH_MANAGER_USER", "ADDP_ELASTICSEARCH_MANAGER_PASSWORD")}
origin = "http://127.0.0.1:18081"
target.update(ADDP_INFRA_SEARCH_PROVIDER="elasticsearch", NGINX_PORT="18081",
              ADDP_PUBLIC_ORIGIN=origin, ALLOWED_ORIGINS=origin, CONSOLE_URL=origin, PUBLIC_API_URL=origin)
lines = [line for line in env_file.read_text().splitlines() if line.partition("=")[0] not in target]
lines.extend(f"{key}={shlex.quote(value)}" for key, value in target.items())
env_file.write_text("\n".join(lines) + "\n")
PYCUTOVERENV
  (
    set -a
    source .env
    set +a
    bash scripts/prod/deploy.sh "$ADDP_MYSQL_PRODUCT_COMMIT" --skip-deploy <<<2
    python3 scripts/prod/release-images.py verify > "$work/search-cutover-es-manifest"
  )
  mv .env "$work/search-cutover-target.env"
  mv "$work/search-cutover-source.env" .env
}

export ADDP_DEPLOYMENT_SCOPE=system-meta-gateway ADDP_DEPLOYMENT_MODULES=
export ADDP_MYSQL_ONLINE_SUITE="${ADDP_MYSQL_ONLINE_SUITE:-gateway}"
export ADDP_MYSQL_PRODUCT_COMMIT="$harness_commit"
upgrade_commit=${ADDP_MYSQL_UPGRADE_COMMIT:-}
if [[ -n "$upgrade_commit" ]]; then
  [[ "$hosted" == true && "$ADDP_MYSQL_ONLINE_SUITE" == full-alternative-logs &&
     "$upgrade_commit" =~ ^[0-9a-f]{40}$ && "$upgrade_commit" != "${ADDP_MYSQL_PRODUCT_COMMIT_INPUT:?}" ]]
  git merge-base --is-ancestor "$ADDP_MYSQL_PRODUCT_COMMIT_INPUT" "$upgrade_commit"
  git merge-base --is-ancestor "$upgrade_commit" "$harness_commit"
fi
full_restart=false
full_elasticsearch=false
full_kafka=false
standard_restart=false
standard_restore=false
search_owner=
combined=false
manager_cutover=false
case "$ADDP_MYSQL_ONLINE_SUITE" in
  gateway) ;;
  service-lineage) ADDP_DEPLOYMENT_MODULES=service ;;
  manager|manager-maintenance) ADDP_DEPLOYMENT_MODULES=manager,security; search_owner=manager ;;
  manager-search-cutover) ADDP_DEPLOYMENT_MODULES=manager,security; search_owner=manager; manager_cutover=true ;;
  catalog-search) ADDP_DEPLOYMENT_MODULES=catalog,standard; search_owner=catalog ;;
  asset-search) ADDP_DEPLOYMENT_MODULES=asset,catalog,portal,standard; search_owner=asset ;;
  develop-file) ADDP_DEPLOYMENT_MODULES=develop,security ;;
  quality-worker) ADDP_DEPLOYMENT_MODULES=quality,monitor; export TZ=UTC ;;
  all-modules)
    ADDP_DEPLOYMENT_MODULES=agent,asset,catalog,copilot,develop,graph,inference,knowledge,manager,model,monitor,onemap,ontology,orchestrator,portal,quality,security,service,standard,system,transfer,workbench
    export TZ=UTC POSTGRES_HOST=unavailable.invalid
    ;;
  full-alternative-logs|full-alternative-infra|full-release|full-cache-providers|full-elasticsearch-release|full-kafka-cdc-restart|full-system-diagnostic|standard-rustfs-restart|standard-rustfs-restore)
    export ADDP_DEPLOYMENT_SCOPE=full TZ=UTC POSTGRES_HOST=unavailable.invalid
    export ADDP_SUPERMAP_WORKFLOW_ENABLED=false INFRA_BIND_HOST=127.0.0.1
    if [[ "$ADDP_MYSQL_ONLINE_SUITE" != full-system-diagnostic ]]; then full_restart=true; fi
    if [[ "$ADDP_MYSQL_ONLINE_SUITE" == full-alternative-* ]]; then
      full_elasticsearch=true
      if [[ "$ADDP_MYSQL_ONLINE_SUITE" == full-alternative-infra ]]; then
        combined=true
        full_kafka=true
        standard_restart=true
      fi
      export ADDP_INFRA_CACHE_PROVIDER=valkey ADDP_INFRA_MESSAGE_PROVIDER=kafka ADDP_INFRA_OBJECTSTORE_PROVIDER=rustfs
      export ADDP_INFRA_OBJECTSTORE_BINDINGS=standard=standard-http-documents
    fi
    if [[ "$ADDP_MYSQL_ONLINE_SUITE" == full-elasticsearch-release ]]; then full_elasticsearch=true; fi
    if [[ "$ADDP_MYSQL_ONLINE_SUITE" == full-cache-providers ]]; then
      export ADDP_MYSQL_PRODUCT_COMMIT="${ADDP_MYSQL_PRODUCT_COMMIT_INPUT:?}"
      export ADDP_INFRA_CACHE_PROVIDER="${ADDP_MYSQL_CACHE_PROVIDER_INPUT:?}"
      case "$ADDP_INFRA_CACHE_PROVIDER" in
        redis|valkey) ;;
        *) echo "unknown Hosted cache provider" >&2; exit 2 ;;
      esac
      [[ "$ADDP_MYSQL_PRODUCT_COMMIT" =~ ^[0-9a-f]{40}$ ]]
      cd "$work_root/mysql-cache-product"
      [[ $(git rev-parse HEAD) == "$ADDP_MYSQL_PRODUCT_COMMIT" && -z $(git status --porcelain) && ! -e .env ]]
    fi
    if [[ "$ADDP_MYSQL_ONLINE_SUITE" == full-kafka-cdc-restart ]]; then
      full_kafka=true
      export ADDP_MYSQL_PRODUCT_COMMIT="${ADDP_MYSQL_PRODUCT_COMMIT_INPUT:?}" ADDP_INFRA_MESSAGE_PROVIDER=kafka
      [[ "$ADDP_MYSQL_PRODUCT_COMMIT" =~ ^[0-9a-f]{40}$ ]]
      cd "$work_root/mysql-kafka-product"
      [[ $(git rev-parse HEAD) == "$ADDP_MYSQL_PRODUCT_COMMIT" && -z $(git status --porcelain) && ! -e .env ]]
    fi
    if [[ "$ADDP_MYSQL_ONLINE_SUITE" == standard-rustfs-restore ]]; then
      standard_restore=true
      full_elasticsearch=true
      export ADDP_INFRA_CACHE_PROVIDER=valkey ADDP_INFRA_MESSAGE_PROVIDER=kafka ADDP_INFRA_OBJECTSTORE_PROVIDER=rustfs
      export ADDP_INFRA_OBJECTSTORE_BINDINGS=standard=standard-http-documents
      if [[ "$scoped_restore" == true ]]; then
        export ADDP_DEPLOYMENT_SCOPE=system-meta-gateway ADDP_DEPLOYMENT_MODULES=standard
        export ADDP_INFRA_MESSAGE_PROVIDER=redpanda ADDP_INFRA_SEARCH_PROVIDER=meilisearch
        full_restart=false
        full_elasticsearch=false
      fi
    fi
    if [[ "$ADDP_MYSQL_ONLINE_SUITE" == standard-rustfs-restart || "$standard_restore" == true ]]; then
      standard_restart=true
      export ADDP_MYSQL_PRODUCT_COMMIT="${ADDP_MYSQL_PRODUCT_COMMIT_INPUT:?}"
      [[ "$ADDP_MYSQL_PRODUCT_COMMIT" =~ ^[0-9a-f]{40}$ ]]
      cd "$work_root/mysql-standard-product"
      [[ $(git rev-parse HEAD) == "$ADDP_MYSQL_PRODUCT_COMMIT" && -z $(git status --porcelain) && ! -e .env ]]
      export ADDP_INFRA_OBJECTSTORE_PROVIDER=rustfs
      export ADDP_INFRA_OBJECTSTORE_BINDINGS=standard=standard-http-documents
    fi
    ;;
  *) echo "unknown Hosted MySQL suite" >&2; exit 2 ;;
esac
search_provider=${ADDP_MYSQL_SEARCH_PROVIDER_INPUT:-meilisearch}
case "$search_provider" in
  meilisearch) ;;
  elasticsearch) [[ -n "$search_owner" || "$full_elasticsearch" == true ]] ;;
  *) echo "unknown Hosted search provider" >&2; exit 2 ;;
esac
if [[ "$full_elasticsearch" == true ]]; then
  [[ "$search_provider" == elasticsearch && -n "${ADDP_MYSQL_PRODUCT_COMMIT_INPUT:-}" ]]
fi
if [[ "$manager_cutover" == true ]]; then
  [[ "$search_provider" == meilisearch && -n "${ADDP_MYSQL_PRODUCT_COMMIT_INPUT:-}" ]]
fi
if [[ -n "$search_owner" || "$full_elasticsearch" == true ]]; then
  if [[ -n "${ADDP_MYSQL_PRODUCT_COMMIT_INPUT:-}" ]]; then
    export ADDP_MYSQL_PRODUCT_COMMIT="$ADDP_MYSQL_PRODUCT_COMMIT_INPUT"
    [[ "$ADDP_MYSQL_PRODUCT_COMMIT" =~ ^[0-9a-f]{40}$ ]]
    if [[ "$combined" == true || "$standard_restore" == true ]]; then
      cd "$work_root/mysql-standard-product"
    else
      cd "${RUNNER_TEMP:?}/mysql-search-product"
    fi
    [[ $(git rev-parse HEAD) == "$ADDP_MYSQL_PRODUCT_COMMIT" && -z $(git status --porcelain) && ! -e .env ]]
  fi
  export ADDP_INFRA_SEARCH_PROVIDER="$search_provider"
fi
if [[ "$standard_restore" == true ]] && ! git grep -q -F RESTORE_MYSQL_CONTAINER HEAD -- Makefile; then
  echo "The fixed product must provide the formal MySQL/RustFS backup and restore Make targets" >&2
  exit 2
fi
search_runtime_owners=()
case "$search_owner" in
  catalog) search_runtime_owners=(catalog) ;;
  asset) search_runtime_owners=(asset catalog) ;;
  manager) search_runtime_owners=(manager) ;;
esac
if [[ -n "$search_owner" ]]; then export ADDP_MYSQL_SEARCH_OWNER="$search_owner"; fi
if [[ "$full_elasticsearch" == true ]]; then search_runtime_owners=(manager catalog asset); fi
for owner in "${search_runtime_owners[@]}"; do
  case "$owner" in
    manager) export MANAGER_SEARCH_CONTENT_INDEX=manager_hosted_content_documents ;;
    catalog) export CATALOG_SEARCH_INDEX=catalog_entries_hosted_search ;;
    asset) export ASSET_SEARCH_INDEX=asset_published_hosted_search ;;
  esac
  if [[ "$search_provider" == elasticsearch || "$manager_cutover" == true ]]; then
    export ADDP_ELASTICSEARCH_URL=http://elasticsearch:9200
    export "ADDP_ELASTICSEARCH_${owner^^}_USER=${owner}_runtime"
    export "ADDP_ELASTICSEARCH_${owner^^}_PASSWORD=$(openssl rand -hex 24)"
  fi
done
pinned_product="$PWD"
export ADDP_MYSQL_PRODUCT_DIR="$PWD"
export ADDP_DEPLOYMENT_PROJECT="addp-mysql-platform-${run_id}-${run_attempt}"
export ADDP_DEPLOYMENT_NETWORK="$ADDP_DEPLOYMENT_PROJECT" ADDP_INFRA_DATABASE_PROVIDER=mysql
if [[ "$ADDP_DEPLOYMENT_SCOPE" == full || "$scoped_restore" == true ]]; then
  export ADDP_DEPLOYMENT_PROJECT=addp-platform ADDP_DEPLOYMENT_NETWORK=addp-network
fi
export NGINX_BIND_HOST=127.0.0.1 NGINX_PORT=18080 ADDP_PUBLIC_ORIGIN=http://127.0.0.1:18080
export ALLOWED_ORIGINS="$ADDP_PUBLIC_ORIGIN" CONSOLE_URL="$ADDP_PUBLIC_ORIGIN" PUBLIC_API_URL="$ADDP_PUBLIC_ORIGIN"
export ADDP_MYSQL_HOST=mysql ADDP_MYSQL_PORT=3306 ADDP_MYSQL_SSLMODE=disable
export REDIS_HOST=redis REDIS_PORT=6379
export ADDP_DATABASE_RUNTIME_USER=platform_runtime ADDP_DATABASE_DEPLOY_USER=platform_deploy
export ADDP_DATABASE_RUNTIME_PASSWORD ADDP_DATABASE_DEPLOY_PASSWORD MYSQL_ROOT_PASSWORD
ADDP_DATABASE_RUNTIME_PASSWORD=$(openssl rand -hex 24)
ADDP_DATABASE_DEPLOY_PASSWORD=$(openssl rand -hex 24)
MYSQL_ROOT_PASSWORD=$(openssl rand -hex 24)
export ADDP_OBSERVABILITY_LOGS_ENABLED=false
if [[ "$ADDP_MYSQL_ONLINE_SUITE" == full-alternative-logs ]]; then
  ADDP_OBSERVABILITY_LOGS_ENABLED=true
  export ADDP_HOST_NODE_NAME="hosted-logs-${run_id}-${run_attempt}"
  export LOG_OBSERVER_SYSTEM_URL=http://system-backend:8180 LOG_OBSERVER_MONITOR_URL=http://monitor-backend:8100
fi

artifacts="${ADDP_ONLINE_ARTIFACT_DIR:?}"
mkdir -p "$artifacts"
work=$(mktemp -d "$work_root/addp-mysql-platform.XXXXXXXX")
export ADDP_ONLINE_SECRET_DIR="$work"
export ADDP_MYSQL_FIXTURE_PROJECT="addp-mysql-platform-${run_id}-${run_attempt}-infra"
export ADDP_MYSQL_FIXTURE_NETWORK="$ADDP_DEPLOYMENT_NETWORK"
if [[ "$ADDP_DEPLOYMENT_SCOPE" == full || "$scoped_restore" == true ]]; then
  export ADDP_MYSQL_FIXTURE_NETWORK="$ADDP_MYSQL_FIXTURE_PROJECT"
fi
if [[ "$ADDP_DEPLOYMENT_MODULES" == develop,security ]]; then
  export ADDP_ONLINE_TEST_RUN_ID="develop-file-${run_id}-${run_attempt}"
  export GEOPYTHON_FIXTURE_TAG="hosted-${harness_commit}"
fi
develop_file_fixture() {
  # These flags select the fixture's Hosted guard. The limited release uses
  # the production environment it initialized in the disposable checkout.
  ADDP_ONLINE_HOST=1 ADDP_ONLINE_HOSTED=1 python3 -m scripts.test.mysql-develop-file-online "$@"
}
fixture_compose=(docker compose --env-file /dev/null -f "$work/compose.yml")
fixture() { "${fixture_compose[@]}" "$@"; }
app=(docker compose --env-file .env -f scripts/prod/system-meta-gateway.yml)
infra=(docker compose --env-file .env -f docker-compose.infra.yml)
if [[ "$ADDP_DEPLOYMENT_SCOPE" == full ]]; then
  app=(docker compose --env-file .env -f docker-compose.yml)
fi
if [[ "$search_provider" == elasticsearch ]]; then
  app+=(-f scripts/prod/platform-elasticsearch.yml)
fi
if [[ "$full_elasticsearch" == true ]]; then
  infra+=(-f scripts/infra/external-elasticsearch.yml)
fi
if [[ ${ADDP_INFRA_MESSAGE_PROVIDER:-} == kafka ]]; then
  infra+=(-f scripts/infra/apache-kafka.yml)
fi
if [[ ${ADDP_INFRA_OBJECTSTORE_PROVIDER:-} == rustfs ]]; then
  infra+=(-f scripts/infra/rustfs-platform.yml)
fi
if [[ "${ADDP_INFRA_CACHE_PROVIDER:-}" == valkey ]]; then
  infra+=(-f scripts/infra/valkey-platform.yml)
fi
if [[ -n "$ADDP_DEPLOYMENT_MODULES" ]]; then
  IFS=, read -r -a extra_modules <<< "$ADDP_DEPLOYMENT_MODULES"
  for module in "${extra_modules[@]}"; do
    app+=(--profile "module-$module")
  done
fi
if [[ "$ADDP_OBSERVABILITY_LOGS_ENABLED" == true ]]; then infra+=(--profile observability-logs); fi
infra_started=false
release_started=false
full_network_id=
direct_system_id=
offline_events_pid=
stage=fixture
record_standard_progress() {
  if [[ "$standard_restart" == true || "$ADDP_OBSERVABILITY_LOGS_ENABLED" == true ]]; then
    printf 'source_commit=%s\nharness_commit=%s\nlast_entered_stage=%s\n' \
      "$ADDP_MYSQL_PRODUCT_COMMIT" "$harness_commit" "$stage" > "$artifacts/progress.txt"
  fi
}
record_standard_progress
startup_errors() {
  # runtime-log captures the child streams in the Runner-owned bind mount.
  # Its segments are private to the container UID and already redact secrets.
  sudo -n python3 - "$PWD/logs/runtime" .env "$@" <<'PYSTARTUP'
import json
from pathlib import Path
import re
import shlex
import sys

root = Path(sys.argv[1]).resolve()
secrets = []
for line in Path(sys.argv[2]).read_text().splitlines():
    key, sep, value = line.partition("=")
    if sep and (key == "ENCRYPTION_KEY" or re.fullmatch(r"[A-Z][A-Z0-9_]*_(?:PASSWORD|SECRET|TOKEN|PEPPER|MASTER_KEY|ENCRYPTION_KEY)", key)):
        words = shlex.split(value, comments=True)
        if len(words) == 1 and len(words[0]) >= 12:
            secrets.append(words[0])
secrets.sort(key=len, reverse=True)

def redact(text, limit):
    for secret in secrets:
        text = text.replace(secret, "[REDACTED]")
    text = re.sub(r"(?i)(bearer\s+\S+|(?:password|secret|token|api_key)\s*[=:]\s*[^\s,;]+)", "[REDACTED]", text)
    text = re.sub(r"(?i)(?:https?|postgres(?:ql)?|mysql|redis)://[^\s]+", "[REDACTED]", text)
    return text[:limit]

def failure(line, allow_plain, declared_level=None):
    try:
        fields = json.loads(line)
    except ValueError:
        if allow_plain and re.search(r"(?i)error|fatal|panic|failed|invalid|permission denied|not found|refused|fork/exec|read-only|not permitted", line):
            return {"message": redact(line.strip(), 400)}
        return None
    level = declared_level or (fields.get("level") if isinstance(fields, dict) else None)
    if not isinstance(level, str) or level.lower() not in {"error", "fatal", "panic", "critical"}:
        return None
    message = fields.get("msg") or fields.get("message")
    if not isinstance(message, str):
        return None
    details = {"message": redact(message, 320)}
    if isinstance(fields.get("error"), str):
        details["error"] = redact(fields["error"], 400)
    return details

if len(sys.argv) == 4:
    with Path(sys.argv[3]).open() as stream:
        result = next((details for line in stream if (details := failure(line, True))), {})
    print(json.dumps(result, ensure_ascii=False))
    sys.exit()

errors = {}
for path in sorted(root.glob("*/*/*.jsonl")):
    if path.is_symlink() or path.resolve() != path:
        continue
    with path.open() as stream:
        for line in stream:
            try:
                entry = json.loads(line)
                details = failure(entry["message"], entry.get("channel") == "stderr", entry.get("level"))
                if details is None:
                    continue
                key = f'{entry["module_name"]}/{entry["role"]}'
                errors.setdefault(key, details)
                break
            except (ValueError, KeyError, AttributeError, TypeError):
                continue
print(json.dumps(errors, ensure_ascii=False))
PYSTARTUP
}
full_startup_diagnostics() {
  local system_id schema revisions
  system_id=$("${app[@]}" ps -aq system-backend) || return 1
  if [[ -n "$system_id" ]]; then
    docker inspect --format '{{.State.Status}} exit={{.State.ExitCode}} restarts={{.RestartCount}} {{if .State.Health}}health={{.State.Health.Status}} checks={{range .State.Health.Log}}{{.ExitCode}} {{end}}{{end}}' \
      "$system_id" > "$artifacts/system-startup-state.txt"
    docker logs --tail 60 "$system_id" > "$work/system-wrapper.log" 2>&1
    startup_errors "$work/system-wrapper.log" > "$artifacts/system-wrapper-error.json"
  fi
  for schema in system common; do
    if revisions=$(runtime <<<"SELECT owner, version, pending_version FROM \`$schema\`.startup_schema_revision ORDER BY owner" 2>/dev/null); then
      printf '[%s]\n%s\n' "$schema" "$revisions"
    else
      printf '[%s]\nrevision_read_unavailable\n' "$schema"
    fi
  done > "$artifacts/bootstrap-mysql-versions.txt"
  startup_errors > "$artifacts/startup-errors.json"
}
cleanup() {
  local status=$? cleanup_status=passed project remaining kind
  trap - EXIT INT TERM
  set +e
  if [[ -n "$offline_events_pid" ]]; then
    kill "$offline_events_pid" 2>/dev/null || cleanup_status=failed
    wait "$offline_events_pid" 2>/dev/null
    [[ ! -s "$artifacts/docker-image-events.jsonl" ]] || cleanup_status=failed
  fi
  if [[ "$status" != 0 && "$ADDP_DEPLOYMENT_SCOPE" == full ]]; then
    case "$stage" in deploy|restart-start|upgrade-deploy|restore-start) full_startup_diagnostics || true ;; esac
  fi
  if [[ "$release_started" == true && "$full_restart" == true ]]; then
    docker compose --env-file .env -f docker-compose.runtimes.yml down --volumes --remove-orphans || cleanup_status=failed
  fi
  if [[ -n "$direct_system_id" ]]; then
    docker rm -fv "$direct_system_id" >/dev/null || cleanup_status=failed
  fi
  if [ "$release_started" = true ]; then
    if [[ "$status" != 0 && "$stage" == deploy ]]; then
      # Report application error messages before removing the failed containers.
      # JSON attributes may contain sensitive values, so retain only static messages.
      "${app[@]}" logs --no-color --no-log-prefix --tail 60 2>/dev/null | python3 -c '
import json
import sys

messages = set()
for line in sys.stdin:
    try:
        record = json.loads(line)
    except ValueError:
        continue
    if isinstance(record, dict) and record.get("level") == "ERROR" and isinstance(record.get("msg"), str):
        messages.add(record["msg"])
for message in sorted(messages):
    print(f"Application startup error: {message}")
'
    fi
    "${app[@]}" down --volumes --remove-orphans || cleanup_status=failed
  fi
  if [ "$infra_started" = true ]; then
    fixture down --volumes --remove-orphans || cleanup_status=failed
  fi
  if [[ -n "$full_network_id" ]]; then
    "${infra[@]}" down --volumes --remove-orphans || cleanup_status=failed
    if docker network inspect "$full_network_id" >/dev/null 2>&1; then
      docker network rm "$full_network_id" || cleanup_status=failed
    fi
  fi
  if [[ "$ADDP_DEPLOYMENT_MODULES" == develop,security ]]; then
    develop_file_fixture stop-nfs > "$artifacts/develop-nfs-cleanup.json" || cleanup_status=failed
  fi
  local projects=("$ADDP_DEPLOYMENT_PROJECT" "$ADDP_MYSQL_FIXTURE_PROJECT")
  if [[ -n "$full_network_id" ]]; then projects+=(addp-infra addp-runtimes); fi
  for project in "${projects[@]}"; do
    remaining=$(docker ps -aq --filter "label=com.docker.compose.project=$project") || cleanup_status=failed
    [[ -z "$remaining" ]] || cleanup_status=failed
    for kind in network volume; do
      remaining=$(docker "$kind" ls -q --filter "label=com.docker.compose.project=$project") || cleanup_status=failed
      [[ -z "$remaining" ]] || cleanup_status=failed
    done
  done
  rm -rf -- "$work" || cleanup_status=failed
  rm -f -- .env || cleanup_status=failed
  if [[ -n "$linux_session" ]]; then
    cd "$HARNESS"
    sudo -n rm -rf -- "$linux_session" || cleanup_status=failed
  fi
  local result=failed
  if [[ "$status" == 0 && "$cleanup_status" == passed ]]; then result=passed; fi
  printf 'source_commit=%s\nharness_commit=%s\nprovider=mysql\nstage=%s\nresult=%s\ncleanup=%s\n' \
    "$ADDP_MYSQL_PRODUCT_COMMIT" "$harness_commit" "$stage" "$result" "$cleanup_status" | tee "$artifacts/summary.txt"
  if [[ -n "$upgrade_commit" ]]; then printf 'target_commit=%s\n' "$upgrade_commit" >> "$artifacts/summary.txt"; fi
  [[ "$cleanup_status" == passed ]] || exit 1
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

offline_egress_probe() {
  python3 - <<'PYEGRESS'
import json
import socket

attempts = {}
for address in ("1.1.1.1", "8.8.8.8", "2606:4700:4700::1111"):
    try:
        with socket.create_connection((address, 443), timeout=2):
            attempts[address] = "unexpectedly reachable"
    except OSError as exc:
        attempts[address] = type(exc).__name__
print(json.dumps(attempts))
assert "unexpectedly reachable" not in attempts.values(), "target still has public egress"
PYEGRESS
}

if [[ "$offline_restore" == true ]]; then
  stage=offline-preflight
  record_standard_progress
  offline_started=$SECONDS
  offline_egress_probe > "$artifacts/egress-before.json"
  python3 - "${DOCKER_CONFIG:-$HOME/.docker}/config.json" <<'PYDOCKERCONFIG'
import json
from pathlib import Path
import sys

path = Path(sys.argv[1])
assert not path.exists() or not json.loads(path.read_text()).get("proxies"), "Docker injects client proxies"
PYDOCKERCONFIG
  docker events --since "$(date -u +%Y-%m-%dT%H:%M:%SZ)" --filter type=image --filter event=pull --filter event=build --format '{{json .}}' \
    > "$artifacts/docker-image-events.jsonl" &
  offline_events_pid=$!
fi
if [[ "$packaged_release" == true ]]; then
  (
    cd "$ADDP_OFFLINE_COMPOSE_PACKAGE"
    sha256sum -c SHA256SUMS
  ) > "$artifacts/package-load.txt"
  python3 - "$ADDP_OFFLINE_COMPOSE_PACKAGE" "$linux_session/offline-site" "$ADDP_MYSQL_PRODUCT_COMMIT" "$native_arch" \
    >> "$artifacts/package-load.txt" <<'PYPACKAGE'
import json
from pathlib import Path
import shutil
import stat
import subprocess
import sys

package, target = map(Path, sys.argv[1:3])
manifest = json.loads((package / "dist/compose-release/manifest.json").read_text())
assert (manifest["source_commit"], manifest["platform"]) == (sys.argv[3], f"linux/{sys.argv[4]}")
expected = {"ADDP_DEPLOYMENT_SCOPE": "full", "ADDP_INFRA_DATABASE_PROVIDER": "mysql",
            "ADDP_INFRA_CACHE_PROVIDER": "valkey", "ADDP_INFRA_OBJECTSTORE_PROVIDER": "rustfs",
            "ADDP_INFRA_SEARCH_PROVIDER": "elasticsearch", "ADDP_INFRA_MESSAGE_PROVIDER": "kafka",
            "ADDP_SUPERMAP_WORKFLOW_ENABLED": "false"}
assert all(manifest["selection"][key] == value for key, value in expected.items())
broker_script = package / "scripts/infra/apache-kafka.sh"
if not broker_script.is_file() or not broker_script.stat().st_mode & stat.S_IROTH:
    raise SystemExit("Kafka runtime UID cannot read the packaged apache-kafka.sh; unpack the verified archive with tar -xpf")
subprocess.run(["bash", "load-images.sh"], cwd=package, check=True)
for image in sorted(set(manifest["image_ids"].values())):
    actual = subprocess.check_output(["docker", "image", "inspect", "--format", "{{.Id}}", image], text=True).strip()
    assert actual == image, "loaded image differs from the immutable manifest"
shutil.copytree(package, target, symlinks=True,
                ignore=lambda directory, names: {"images"} if Path(directory) == package else set())
PYPACKAGE
  cp "$ADDP_OFFLINE_COMPOSE_PACKAGE/dist/compose-release/manifest.json" "$artifacts/offline-manifest.json"
  cp "$pinned_product/Makefile" "$linux_session/offline-site/Makefile"
  cd "$linux_session/offline-site"
  export ADDP_MYSQL_PRODUCT_DIR="$PWD"
  "$ADDP_OFFLINE_BACKUP_PYTHON" -c 'import minio'
  package_manifest_sha=$(sha256sum "$artifacts/offline-manifest.json")
  package_manifest_sha=${package_manifest_sha%% *}
  if [[ "$offline_restore" == true ]]; then
    printf 'package_ready_elapsed_seconds=%s\n' "$((SECONDS - offline_started))" > "$artifacts/restore-timing.txt"
  fi
fi

if [[ "$transfer_stage" == import ]]; then
  stage=transfer-open
  record_standard_progress
  transfer="$work/transfer"
  python3 "$HARNESS/scripts/test/standard-document-storage-online.py" open-transfer \
    "$ciphertext" "$transfer_identity" "$ciphertext_sha" "$transfer"
  python3 - "$transfer/standard-document-restart.json" "$ADDP_MYSQL_PRODUCT_COMMIT" "$harness_commit" "$offline_restore" "${package_manifest_sha:-}" <<'PYHANDOFF'
import json
from pathlib import Path
import sys

report = json.loads(Path(sys.argv[1]).read_text())
assert report["suite"] == "standard-rustfs-restore" and report["phase"] == "backed_up"
assert (report["product_sha"], report["harness_sha"]) == tuple(sys.argv[2:4])
if sys.argv[4] == "true":
    assert report["deployment_scope"] == "full", "offline restore requires a full source backup"
    if source_package := report.get("source_package_manifest_sha256"):
        assert source_package == sys.argv[5], "source and target package manifests differ"
PYHANDOFF
  cp "$transfer/backup/source.env" .env
  # The tenant credentials depend on the original site secrets and password pepper.
  ADDP_DATABASE_RUNTIME_PASSWORD=$(source .env && printf '%s' "$ADDP_DATABASE_RUNTIME_PASSWORD")
  [[ -n "$ADDP_DATABASE_RUNTIME_PASSWORD" ]]
  cp "$transfer/standard-tenant.json" "$work/standard-tenant.json"
  export ADDP_TEST_MYSQL_STANDARD_PASSWORD
  ADDP_TEST_MYSQL_STANDARD_PASSWORD=$(<"$transfer/password")
  [[ -n "$ADDP_TEST_MYSQL_STANDARD_PASSWORD" ]]
  transfer_run=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["run"])' "$transfer/standard-document-restart.json")
  cp "$transfer/standard-document-restart.json" "$transfer/source-storage.json" "$transfer/mysql-versions.txt" "$artifacts/"
  printf '%s  %s\n' "$ciphertext_sha" standard-recovery.tar.age > "$artifacts/ciphertext.sha256"
fi

bash scripts/prod/setup-env.sh
# The production entry sources this file again. Store the selected database and
# public endpoint here, keeping the installation credentials in the shell only.
python3 - <<'PY'
import os
from pathlib import Path
import shlex

keys = (
    "ADDP_DEPLOYMENT_SCOPE", "ADDP_DEPLOYMENT_MODULES", "ADDP_DEPLOYMENT_PROJECT",
    "ADDP_DEPLOYMENT_NETWORK", "ADDP_INFRA_DATABASE_PROVIDER", "ADDP_MYSQL_HOST",
    "ADDP_MYSQL_PORT", "ADDP_MYSQL_SSLMODE", "ADDP_DATABASE_RUNTIME_USER",
    "ADDP_DATABASE_RUNTIME_PASSWORD", "REDIS_HOST", "REDIS_PORT", "NGINX_BIND_HOST", "NGINX_PORT",
    "ADDP_PUBLIC_ORIGIN", "ALLOWED_ORIGINS", "CONSOLE_URL", "PUBLIC_API_URL",
    "ADDP_OBSERVABILITY_LOGS_ENABLED",
)
full = os.environ["ADDP_DEPLOYMENT_SCOPE"] == "full"
if full or os.environ["ADDP_MYSQL_ONLINE_SUITE"] in {"quality-worker", "all-modules", "standard-rustfs-restore"}:
    keys += ("TZ",)
if full or os.environ["ADDP_MYSQL_ONLINE_SUITE"] in {"all-modules", "standard-rustfs-restore"}:
    keys += ("POSTGRES_HOST",)
if full or os.environ["ADDP_MYSQL_ONLINE_SUITE"] == "standard-rustfs-restore":
    keys += ("ADDP_SUPERMAP_WORKFLOW_ENABLED", "INFRA_BIND_HOST")
if os.environ["ADDP_MYSQL_ONLINE_SUITE"] in {"standard-rustfs-restart", "full-alternative-infra", "full-alternative-logs", "standard-rustfs-restore"}:
    keys += ("ADDP_INFRA_OBJECTSTORE_PROVIDER", "ADDP_INFRA_OBJECTSTORE_BINDINGS")
if os.environ["ADDP_MYSQL_ONLINE_SUITE"] in {"full-kafka-cdc-restart", "full-alternative-infra", "full-alternative-logs", "standard-rustfs-restore"}:
    keys += ("ADDP_INFRA_MESSAGE_PROVIDER",)
if os.environ["ADDP_MYSQL_ONLINE_SUITE"] in {"full-cache-providers", "full-alternative-infra", "full-alternative-logs", "standard-rustfs-restore"}:
    keys += ("ADDP_INFRA_CACHE_PROVIDER",)
if os.environ["ADDP_MYSQL_ONLINE_SUITE"] == "full-alternative-logs":
    keys += ("ADDP_HOST_NODE_NAME", "LOG_OBSERVER_SYSTEM_URL", "LOG_OBSERVER_MONITOR_URL")
search_owner = os.environ.get("ADDP_MYSQL_SEARCH_OWNER")
if search_owner or (full and os.environ["ADDP_MYSQL_ONLINE_SUITE"] in {"full-elasticsearch-release", "full-alternative-infra", "full-alternative-logs", "standard-rustfs-restore"}):
    indexes = {"catalog": "CATALOG_SEARCH_INDEX", "asset": "ASSET_SEARCH_INDEX",
               "manager": "MANAGER_SEARCH_CONTENT_INDEX"}
    if search_owner == "asset":
        owners = ("asset", "catalog")
    elif search_owner:
        owners = (search_owner,)
    else:
        owners = tuple(indexes)
    keys += ("ADDP_INFRA_SEARCH_PROVIDER", *(indexes[owner] for owner in owners))
    if os.environ["ADDP_INFRA_SEARCH_PROVIDER"] == "elasticsearch":
        keys += ("ADDP_ELASTICSEARCH_URL",)
        keys += tuple(f"ADDP_ELASTICSEARCH_{name.upper()}_{part}" for name in owners for part in ("USER", "PASSWORD"))
env_file = Path(".env")
lines = [line for line in env_file.read_text().splitlines() if line.partition("=")[0] not in keys]
lines.extend(f"{key}={shlex.quote(os.environ[key])}" for key in keys)
env_file.write_text("\n".join(lines) + "\n")
PY
if [[ "$ADDP_DEPLOYMENT_SCOPE" == full && "$hosted" == true ]]; then
  (
    source .env
    while IFS='=' read -r key _; do
      [[ "$key" =~ ^[A-Z][A-Z0-9_]*$ ]] || continue
      case "$key" in
        *_PASSWORD|*_SECRET|*_TOKEN|*_PEPPER|*_MASTER_KEY|*_ENCRYPTION_KEY|ENCRYPTION_KEY)
          credential=${!key:-}
          if [[ ${#credential} -ge 12 ]]; then printf '::add-mask::%s\n' "$credential"; fi
          ;;
      esac
    done < .env
    printf '::add-mask::%s\n' "$MYSQL_ROOT_PASSWORD" "$ADDP_DATABASE_DEPLOY_PASSWORD"
  )
fi
source scripts/infra/platform-database.sh
schemas=(system common)
collect_database_schema() { schemas+=("$1"); }
application_services=$("${app[@]}" config --services)
if [[ "$ADDP_MYSQL_ONLINE_SUITE" != full-system-diagnostic ]]; then
  addp_prepare_selected_databases collect_database_schema "$application_services"
fi

for key in REDIS_PASSWORD MINIO_ROOT_USER MINIO_ROOT_PASSWORD IAM_MFA_ENCRYPTION_KEY MEILISEARCH_MASTER_KEY \
  MANAGER_SEARCH_REDIS_PASSWORD INFRA_FALKORDB_PASSWORD; do
  value=$(source .env && printf '%s' "${!key}")
  [[ -n "$value" ]]
  export "$key=$value"
done
unset value
# The product checkout owns its .env contract, including for fixed historical runs.
DEVELOP_ADMISSION_REDIS_PASSWORD=$(source .env && printf '%s' "${DEVELOP_ADMISSION_REDIS_PASSWORD:-}")
export DEVELOP_ADMISSION_REDIS_PASSWORD
export MYSQL_FIXTURE_IMAGE MEILISEARCH_FIXTURE_IMAGE POSTGRES_FIXTURE_IMAGE SEARCH_SOURCE_ADMIN_PASSWORD
MYSQL_FIXTURE_IMAGE=$(docker compose -f "$pinned_product/scripts/test/docker-compose.local-macos-ci.yml" config --images mysql)
if [[ "$ADDP_DEPLOYMENT_MODULES" == manager,security || "$ADDP_DEPLOYMENT_MODULES" == quality,monitor || "$full_kafka" == true ]]; then
  POSTGRES_FIXTURE_IMAGE=$(ADDP_INFRA_GATE_PASSWORD=fixture ADDP_INFRA_GATE_MANAGER_PASSWORD=fixture \
    docker compose --env-file /dev/null -f scripts/test/docker-compose.system-infra-configuration-t2.yml config --images postgres)
fi
if [[ ( -n "$search_owner" && "$search_provider" == meilisearch ) || "$ADDP_MYSQL_ONLINE_SUITE" == all-modules ]]; then
  MEILISEARCH_FIXTURE_IMAGE=$(docker compose --env-file .env -f docker-compose.infra.yml config --images meilisearch)
fi
if [[ -n "$search_owner" && "$search_provider" == meilisearch ]]; then
  fixture_compose+=(--profile search-meilisearch)
fi
if [[ "$search_owner" == manager || "$combined" == true ]]; then
  SEARCH_SOURCE_ADMIN_PASSWORD=$(openssl rand -hex 24)
  export ADDP_TEST_MYSQL_SEARCH_OPERATOR_PASSWORD SEARCH_SOURCE_READER_PASSWORD
  ADDP_TEST_MYSQL_SEARCH_OPERATOR_PASSWORD=$(openssl rand -hex 24)
  SEARCH_SOURCE_READER_PASSWORD=$(openssl rand -hex 24)
  fixture_compose+=(--profile manager)
fi
if [[ "$ADDP_MYSQL_ONLINE_SUITE" == all-modules ]]; then
  for key in INFRA_KAFKA_ADMIN_PASSWORD INFRA_KAFKA_CONNECT_PASSWORD INFRA_KAFKA_TRANSFER_PASSWORD; do
    value=$(source .env && printf '%s' "${!key}")
    [[ -n "$value" ]]
    export "$key=$value"
  done
  unset value
  fixture_compose+=(--profile all-modules)
fi
if [[ "$ADDP_DEPLOYMENT_MODULES" == quality,monitor ]]; then
  export QUALITY_SOURCE_ADMIN_PASSWORD ADDP_TEST_QUALITY_SOURCE_PASSWORD
  QUALITY_SOURCE_ADMIN_PASSWORD=$(openssl rand -hex 24)
  ADDP_TEST_QUALITY_SOURCE_PASSWORD=$(openssl rand -hex 24)
  fixture_compose+=(--profile quality-worker)
fi
if [[ "$full_kafka" == true ]]; then
  export ADDP_TEST_CDC_SOURCE_PASSWORD
  ADDP_TEST_CDC_SOURCE_PASSWORD=$(openssl rand -hex 24)
  mask_hosted_secrets "$ADDP_TEST_CDC_SOURCE_PASSWORD"
  fixture_compose+=(--profile kafka-cdc)
fi
cat > "$work/compose.yml" <<'YAML'
name: ${ADDP_MYSQL_FIXTURE_PROJECT:?}
services:
  mysql:
    image: ${MYSQL_FIXTURE_IMAGE:?}
    environment:
      MYSQL_ROOT_PASSWORD: ${MYSQL_ROOT_PASSWORD:?}
      MYSQL_ROOT_HOST: "%"
    # Only this disposable instance permits installer-created triggers under binlog.
    command: [--log-bin-trust-function-creators=ON, --character-set-server=utf8mb4, --collation-server=utf8mb4_unicode_ci]
    ports: ["127.0.0.1::3306"]
    volumes: [database:/var/lib/mysql]
    healthcheck:
      test: ["CMD-SHELL", "MYSQL_PWD=$${MYSQL_ROOT_PASSWORD} mysql --protocol=tcp -h127.0.0.1 -uroot -e 'SELECT 1'"]
      interval: 3s
      timeout: 4s
      retries: 40
  redis:
    image: redis:7-alpine
    environment:
      REDIS_PASSWORD: ${REDIS_PASSWORD:?}
      MANAGER_SEARCH_REDIS_PASSWORD: ${MANAGER_SEARCH_REDIS_PASSWORD:-}
      DEVELOP_ADMISSION_REDIS_PASSWORD: ${DEVELOP_ADMISSION_REDIS_PASSWORD:-}
    command: ["sh", "/addp/redis-authentication.sh", "infra"]
    volumes:
      - ${ADDP_MYSQL_PRODUCT_DIR:?}/scripts/infra/redis-authentication.sh:/addp/redis-authentication.sh:ro
  minio:
    build:
      context: ${ADDP_MYSQL_PRODUCT_DIR:?}/scripts/infra
      dockerfile: Dockerfile.minio
    command: [server, /data]
    environment:
      MINIO_ROOT_USER: ${MINIO_ROOT_USER:?}
      MINIO_ROOT_PASSWORD: ${MINIO_ROOT_PASSWORD:?}
    healthcheck:
      test: ["CMD", "curl", "-f", "http://localhost:9000/minio/health/live"]
      interval: 3s
      timeout: 4s
      retries: 30
  meilisearch:
    profiles: [search-meilisearch, all-modules]
    image: ${MEILISEARCH_FIXTURE_IMAGE:-getmeili/meilisearch}
    environment:
      MEILI_ENV: production
      MEILI_MASTER_KEY: ${MEILISEARCH_MASTER_KEY:-}
      MEILI_NO_ANALYTICS: "true"
    healthcheck:
      test: ["CMD", "curl", "-f", "http://localhost:7700/health"]
      interval: 3s
      timeout: 4s
      retries: 30
  falkordb:
    profiles: [all-modules]
    extends:
      file: ${ADDP_MYSQL_PRODUCT_DIR:?}/scripts/infra/falkordb.yml
      service: falkordb
    volumes: [graph-data:/data]
  redpanda:
    profiles: [all-modules]
    extends:
      file: ${ADDP_MYSQL_PRODUCT_DIR:?}/docker-compose.infra.yml
      service: redpanda
    container_name: !reset null
    ports: !reset []
    volumes: !override [redpanda-data:/var/lib/redpanda/data]
    networks: !override [default]
  redpanda-init:
    profiles: [all-modules-init]
    extends:
      file: ${ADDP_MYSQL_PRODUCT_DIR:?}/docker-compose.infra.yml
      service: redpanda-init
    container_name: !reset null
    networks: !override [default]
  search-source:
    profiles: [manager]
    image: ${POSTGRES_FIXTURE_IMAGE:-postgres:15}
    environment:
      POSTGRES_DB: search_fixture
      POSTGRES_PASSWORD: ${SEARCH_SOURCE_ADMIN_PASSWORD:-}
    healthcheck:
      test: ["CMD", "pg_isready", "-h", "127.0.0.1", "-U", "postgres", "-d", "search_fixture"]
      interval: 3s
      timeout: 4s
      retries: 30
  quality-source:
    profiles: [quality-worker]
    image: ${POSTGRES_FIXTURE_IMAGE:-postgres:15}
    environment:
      POSTGRES_DB: quality_fixture
      POSTGRES_PASSWORD: ${QUALITY_SOURCE_ADMIN_PASSWORD:-}
    volumes: [quality-source-data:/var/lib/postgresql/data]
    healthcheck:
      test: ["CMD", "pg_isready", "-h", "127.0.0.1", "-U", "postgres", "-d", "quality_fixture"]
      interval: 3s
      timeout: 4s
      retries: 30
  cdc-source:
    profiles: [kafka-cdc]
    image: ${POSTGRES_FIXTURE_IMAGE:-postgres:15}
    command: [postgres, -c, wal_level=logical, -c, max_replication_slots=10, -c, max_wal_senders=10]
    environment:
      POSTGRES_DB: continuous_fixture
      POSTGRES_PASSWORD: ${ADDP_TEST_CDC_SOURCE_PASSWORD:-}
    volumes: [cdc-source-data:/var/lib/postgresql/data]
    healthcheck:
      test: ["CMD", "pg_isready", "-h", "127.0.0.1", "-U", "postgres", "-d", "continuous_fixture"]
      interval: 3s
      timeout: 4s
      retries: 30
  geopython-workflow-engine:
    profiles: [develop-file]
    image: localhost:5001/addp-geopython-workflow-engine:${GEOPYTHON_FIXTURE_TAG:-unused}
    environment:
      RUNTIME_HOST: geopython-workflow-engine
      PORT: "8099"
      SYSTEM_URL: http://system-backend:8180
      GEOPYTHON_WORKFLOW_SERVICE_CLIENT_SECRET: ${GEOPYTHON_WORKFLOW_SERVICE_CLIENT_SECRET:-}
    healthcheck:
      test: ["CMD", "python", "-c", "import urllib.request; urllib.request.urlopen('http://127.0.0.1:8099/health', timeout=3)"]
      interval: 5s
      timeout: 4s
      retries: 36
  registry:
    image: registry:2
    ports: ["127.0.0.1:5001:5000"]
volumes:
  database:
  graph-data:
  redpanda-data:
  quality-source-data:
  cdc-source-data:
networks:
  default:
    name: ${ADDP_MYSQL_FIXTURE_NETWORK:?}
YAML
if [[ "$search_provider" == elasticsearch || "$manager_cutover" == true ]]; then
  printf 'ELASTICSEARCH_PASSWORD=%s\n' "$(openssl rand -hex 24)" > "$work/elasticsearch.env"
  cat > "$work/elasticsearch.yml" <<'YAML'
services:
  elasticsearch:
    extends:
      file: ${ADDP_MYSQL_PRODUCT_DIR:?}/business/docker-compose.yml
      service: elasticsearch
    container_name: !reset null
    ports: !override ["127.0.0.1::9200"]
    networks: !override [default]
    restart: "no"
    environment:
      ELASTIC_PASSWORD: ${ELASTICSEARCH_PASSWORD:?Hosted search bootstrap password required}
volumes:
  elasticsearch_data:
YAML
  fixture_compose+=(--env-file "$work/elasticsearch.env" -f "$work/elasticsearch.yml")
fi
if [[ "$search_provider" == meilisearch && ( "$search_owner" == catalog || "$search_owner" == asset || "$ADDP_MYSQL_ONLINE_SUITE" == manager-maintenance || "$manager_cutover" == true ) ]]; then
  cat > "$work/search-observer.yml" <<'YAML'
services:
  meilisearch:
    ports: ["127.0.0.1::7700"]
YAML
  fixture_compose+=(-f "$work/search-observer.yml")
fi

if [[ "$ADDP_MYSQL_ONLINE_SUITE" == manager-maintenance ]]; then
  export ADDP_ONLINE_TEST_RUN_ID="manager-maintenance-${run_id}-${run_attempt}"
  export ADDP_MANAGER_FAULT_CONFIG="$work/search-fault.json" ADDP_MANAGER_FAULT_SCRIPT="$HARNESS/scripts/test/native-effect-proxy.py"
  python3 - <<'PYFAULT'
import json
import os
from pathlib import Path

upstream = os.environ["ADDP_INFRA_SEARCH_PROVIDER"]
port = {"elasticsearch": 9200, "meilisearch": 7700}[upstream]
value = dict(run_id=os.environ["ADDP_ONLINE_TEST_RUN_ID"], protocol="http",
             listen_port=port, upstream_host=upstream, upstream_port=port)
Path(os.environ["ADDP_MANAGER_FAULT_CONFIG"]).write_text(json.dumps(value))
PYFAULT
  cat > "$work/manager-search-fault.yml" <<'YAML'
services:
  search-maintenance-fault:
    image: python:3.12-alpine
    command: [python, -B, /fixture/proxy.py, --config, /fixture/config.json]
    environment:
      ADDP_ONLINE_HOSTED: "1"
      ADDP_ONLINE_TEST: "1"
      ADDP_ONLINE_TEST_RUN_ID: ${ADDP_ONLINE_TEST_RUN_ID:?}
      GITHUB_ACTIONS: "true"
      RUNNER_OS: Linux
    volumes:
      - ${ADDP_MANAGER_FAULT_CONFIG:?}:/fixture/config.json:ro
      - ${ADDP_MANAGER_FAULT_SCRIPT:?}:/fixture/proxy.py:ro
    healthcheck:
      test: ["CMD", "python", "-c", "import socket; socket.create_connection(('127.0.0.1', 18087), 2).close()"]
      interval: 2s
      timeout: 3s
      retries: 20
YAML
  fixture_compose+=(-f "$work/manager-search-fault.yml")
fi

configure_restore_targets() {
  cat > "$work/restore-target.yml" <<'YAML'
services:
  mysql:
    labels:
      addp.restore-target: "true"
YAML
  fixture_compose+=(-f "$work/restore-target.yml")
  cat > "$work/restore-object-target.yml" <<'YAML'
services:
  rustfs:
    labels:
      addp.restore-target: "true"
YAML
}
packaged_external_image() {
  local service=$1 reference image actual
  reference=$(fixture config --images "$service")
  [[ "$reference" =~ @sha256:([a-f0-9]{64})$ ]] || {
    printf 'External %s image lacks a fixed digest\n' "$service" >&2
    return 1
  }
  image="sha256:${BASH_REMATCH[1]}"
  actual=$(docker image inspect --format '{{.Id}} {{.Os}}/{{.Architecture}}' "$image") || return 1
  [[ "$actual" == "$image linux/$native_arch" ]] || {
    printf 'External %s image does not match the fixed digest and Linux architecture\n' "$service" >&2
    return 1
  }
  printf '%s\n' "$image"
}

if [[ "$transfer_stage" == import ]]; then configure_restore_targets; fi

if [[ "$ADDP_DEPLOYMENT_SCOPE" == full || "$scoped_restore" == true ]]; then
  for project in addp-platform addp-infra addp-runtimes; do
    existing=$(docker ps -aq --filter "label=com.docker.compose.project=$project")
    [[ -z "$existing" ]] || { echo "Hosted Runner already contains project $project" >&2; exit 1; }
    for kind in network volume; do
      existing=$(docker "$kind" ls -q --filter "label=com.docker.compose.project=$project")
      [[ -z "$existing" ]] || { echo "Hosted Runner already contains $kind resources for $project" >&2; exit 1; }
    done
  done
  if docker network inspect "$ADDP_DEPLOYMENT_NETWORK" >/dev/null 2>&1; then
    echo "Hosted Runner already contains network $ADDP_DEPLOYMENT_NETWORK" >&2
    exit 1
  fi
  full_network_id=$(docker network create --driver bridge \
    --label com.docker.compose.project=addp-infra --label com.docker.compose.network=addp-network "$ADDP_DEPLOYMENT_NETWORK")
fi
infra_started=true
if [[ "$ADDP_DEPLOYMENT_SCOPE" == full || "$scoped_restore" == true ]]; then
  external_services=(mysql)
  fixture_pull=()
  if [[ "$packaged_release" == true ]]; then
    fixture_pull=(--pull never)
    mysql_local_image=$(packaged_external_image mysql)
    elasticsearch_local_image=$(packaged_external_image elasticsearch)
    cat > "$work/offline-external-images.yml" <<YAML
services:
  mysql:
    image: "$mysql_local_image"
  elasticsearch:
    image: "$elasticsearch_local_image"
YAML
    fixture_compose+=(-f "$work/offline-external-images.yml")
    cp "$work/offline-external-images.yml" "$artifacts/"
  else
    external_services+=(registry)
  fi
  if [[ "$full_elasticsearch" == true ]]; then external_services+=(elasticsearch); fi
  if [[ "$full_kafka" == true ]]; then external_services+=(cdc-source); fi
  if [[ "$combined" == true ]]; then external_services+=(search-source); fi
  fixture up -d --wait --wait-timeout 180 "${fixture_pull[@]}" "${external_services[@]}"
  if [[ "$combined" == true ]]; then
    docker network connect --alias search-source "$full_network_id" "$(fixture ps -q search-source)"
  fi
  docker network connect --alias "$ADDP_MYSQL_HOST" "$full_network_id" "$(fixture ps -q mysql)"
  if [[ "$full_elasticsearch" == true ]]; then
    docker network connect --alias elasticsearch "$full_network_id" "$(fixture ps -q elasticsearch)"
  fi
  if [[ "$full_kafka" == true ]]; then
    docker network connect --alias cdc-source "$full_network_id" "$(fixture ps -q cdc-source)"
  fi
else
  fixture up -d --build --wait --wait-timeout 180
fi
prepare_elasticsearch_fixture() {
  export ADDP_MYSQL_SEARCH_FIXTURE_HTTP="http://$(fixture port elasticsearch 9200)"
  for owner in "${search_runtime_owners[@]}"; do
    python3 "$HARNESS/scripts/test/mysql-manager-search-online.py" --prepare-elasticsearch "$work" "$1" "$owner"
  done
}
if [[ "$search_provider" == elasticsearch || "$manager_cutover" == true ]]; then
  stage=search-bootstrap
  prepare_elasticsearch_fixture "$artifacts"
  if [[ "$manager_cutover" == true ]]; then
    export ADDP_MYSQL_CUTOVER_ES_HTTP="$ADDP_MYSQL_SEARCH_FIXTURE_HTTP"
    export ADDP_MYSQL_SEARCH_FIXTURE_HTTP="http://$(fixture port meilisearch 7700)"
  fi
  stage=fixture
elif [[ "$search_owner" == catalog || "$search_owner" == asset ]]; then
  stage=search-bootstrap
  export ADDP_MYSQL_SEARCH_FIXTURE_HTTP="http://$(fixture port meilisearch 7700)"
  MEILISEARCH_URL_LOCAL="$ADDP_MYSQL_SEARCH_FIXTURE_HTTP" python3 scripts/infra/meilisearch-owner-keys.py \
    --output "$work/meilisearch-owner-keys.env"
  unset ADDP_MEILISEARCH_CATALOG_KEY ADDP_MEILISEARCH_ASSET_KEY
  source "$work/meilisearch-owner-keys.env"
  for owner in "${search_runtime_owners[@]}"; do
    key="ADDP_MEILISEARCH_${owner^^}_KEY"
    sed -i "/^$key=/d" .env
    printf '%s=%s\n' "$key" "${!key}" >> .env
  done
  unset key
  stage=fixture
elif [[ "$ADDP_MYSQL_ONLINE_SUITE" == manager-maintenance ]]; then
  export ADDP_MYSQL_SEARCH_FIXTURE_HTTP="http://$(fixture port meilisearch 7700)"
fi
if [[ "$ADDP_MYSQL_ONLINE_SUITE" == all-modules ]]; then
  fixture run --rm --no-deps -T redpanda-init
fi
if [[ "$packaged_release" == false ]]; then
  curl --fail --silent --show-error --retry 10 --retry-connrefused --max-time 5 \
    http://127.0.0.1:5001/v2/ >/dev/null
fi
if [[ "$scoped_restore" == true ]]; then
  mkdir -p -m 700 logs/runtime
  if [[ "$transfer_stage" == import ]]; then
    "${infra[@]}" -f "$work/restore-object-target.yml" up -d --no-build --wait --wait-timeout 180 redis rustfs
  else
    "${infra[@]}" up -d --no-build --wait --wait-timeout 180 redis rustfs
    bash scripts/infra/init-minio.sh </dev/null
  fi
elif [[ "$ADDP_DEPLOYMENT_SCOPE" != full ]]; then
  ADDP_INFRA_RESOLVED=1 bash scripts/infra/init-minio.sh --compose-file "$work/compose.yml" </dev/null
fi
admin() {
  fixture exec -T mysql sh -ec 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql --protocol=tcp -h127.0.0.1 -uroot -NB'
}
runtime() {
  MYSQL_PWD="$ADDP_DATABASE_RUNTIME_PASSWORD" fixture exec -T -e MYSQL_PWD mysql mysql \
    --protocol=tcp -h127.0.0.1 -u"$ADDP_DATABASE_RUNTIME_USER" -NB
}
prepare_mysql_fixture_accounts() {
  admin <<SQL
CREATE USER 'platform_deploy'@'%' IDENTIFIED BY '$ADDP_DATABASE_DEPLOY_PASSWORD';
CREATE USER 'platform_runtime'@'%' IDENTIFIED BY '$ADDP_DATABASE_RUNTIME_PASSWORD';
CREATE DATABASE \`system\`;
GRANT ALL ON \`system\`.* TO 'platform_deploy'@'%' WITH GRANT OPTION;
SQL
  for schema in "${schemas[@]:1}"; do
    admin <<SQL
CREATE DATABASE \`$schema\`;
GRANT ALL ON \`$schema\`.* TO 'platform_deploy'@'%';
GRANT SELECT,INSERT,UPDATE,DELETE ON \`$schema\`.* TO 'platform_runtime'@'%';
SQL
  done
  for schema in "${schemas[@]}"; do
    [[ $(admin <<<"SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='$schema'") == 0 ]]
  done
}
prepare_mysql_fixture_accounts

stage=deploy
record_standard_progress
release_started=true
if [[ -n "$upgrade_commit" || "$standard_restore" == true ]]; then
  df -Pk "$PWD" "$(docker info --format '{{.DockerRootDir}}')" > "$artifacts/space-before-install.txt"
fi
if [[ "$ADDP_MYSQL_ONLINE_SUITE" == full-system-diagnostic ]]; then
  # Reproduce the System bootstrap command with the root Compose environment.
  # The full manifest is required by prod/start.sh and includes every Runtime.
  export IMAGE_TAG="$harness_commit" REGISTRY=localhost:5001
  make build BUILD_ARGS='--services system-backend'
  make build-images IMAGE_BUILD_ARGS="--force --services system-backend,runtime-log --tag $IMAGE_TAG --registry $REGISTRY" <<<2
  PROJECT_ROOT="$PWD"
  source scripts/utils/observability-env.sh
  addp_prepare_observability_env "$PWD/.env"
  export IMAGE_TAG="$harness_commit"
  system_image=$(docker image inspect --format '{{.Id}}' "$REGISTRY/addp-system-backend:$IMAGE_TAG")
  pruner_image=$(docker image inspect --format '{{.Id}}' "$REGISTRY/addp-runtime-log:$IMAGE_TAG")
  python3 -c '
import runpy
from pathlib import Path
import sys
write = runpy.run_path("scripts/prod/release-images.py")["write_override"]
work = Path(sys.argv[1])
write(work / "platform-images.yml", {"system-backend": sys.argv[2]})
write(work / "infra-images.yml", {"runtime-log-pruner": sys.argv[3]}, external_mysql=True)
' "$work" "$system_image" "$pruner_image"
  app+=(-f "$work/platform-images.yml")
  mkdir -m 700 -p "$PWD/logs/runtime"
  diagnostic_infra=(docker compose -f docker-compose.infra.yml -f "$work/infra-images.yml")
  "${diagnostic_infra[@]}" up -d --wait --wait-timeout 180 redis
  "${diagnostic_infra[@]}" up -d --no-build --pull never runtime-log-pruner
  export ADDP_DEPLOYMENT_DISCOVERY_DIR="$PWD/.dev-state/deployment-discovery"
  python3 scripts/utils/deployment-inventory.py service-expectations --state running \
    --compose-file docker-compose.yml --compose-file "$work/platform-images.yml"
  if bash scripts/prod/prepare-module-databases.sh system -f docker-compose.yml -f "$work/platform-images.yml" \
    -f "$ADDP_DEPLOYMENT_DISCOVERY_DIR/platform-service-expectations.json"; then
    printf 'system_installer=0\ncommon_installer=0\n' > "$artifacts/bootstrap-installers.txt"
  else
    install_rc=$?
    printf 'installers_failed=%s\n' "$install_rc" > "$artifacts/bootstrap-installers.txt"
    exit "$install_rc"
  fi
  unset ADDP_DATABASE_DEPLOY_USER ADDP_DATABASE_DEPLOY_PASSWORD
  "${app[@]}" run --rm --no-deps -T --entrypoint bash system-backend -ec '
    if ! exec 3<>"/dev/tcp/$REDIS_HOST/$REDIS_PORT"; then
      printf "redis_tcp=unavailable\nredis_auth=not_run\n"; exit
    fi
    printf "redis_tcp=connected\n"
    printf "*2\r\n\$4\r\nAUTH\r\n\$%s\r\n%s\r\n" "${#REDIS_PASSWORD}" "$REDIS_PASSWORD" >&3
    if IFS= read -r -t 5 reply <&3 && [ "$reply" = $'"'"'+OK\r'"'"' ]; then
      printf "redis_auth=accepted\n"
    else
      printf "redis_auth=rejected\n"
    fi
  ' | tee "$artifacts/bootstrap-redis.txt"
  if "${app[@]}" up -d --wait --wait-timeout 120 system-backend; then
    :
  else
    official_rc=$?
    full_startup_diagnostics || true
    stage=direct-system-diagnostic
    "${app[@]}" stop system-backend
    cat > "$work/direct-system.yml" <<'YAML'
services:
  system-backend:
    entrypoint: [/app/server]
    command: []
    restart: "no"
YAML
    direct_system_id=$("${app[@]}" -f "$work/direct-system.yml" run -d --no-deps -T system-backend)
    argv=$(docker inspect --format '{{.Path}} {{json .Args}}' "$direct_system_id")
    [[ "$argv" == '/app/server []' || "$argv" == '/app/server null' ]]
    deadline=$((SECONDS + 25))
    direct_result=timeout
    while (( SECONDS < deadline )); do
      if [[ $(docker inspect --format '{{.State.Running}}' "$direct_system_id") != true ]]; then
        direct_result=exited
        break
      fi
      if docker exec "$direct_system_id" bash -ec '
        exec 3<>/dev/tcp/127.0.0.1/8180
        printf "GET /health/ready HTTP/1.0\r\n\r\n" >&3
        IFS= read -r -t 2 line <&3
        [[ "$line" == *" 200 "* ]]
      ' >/dev/null 2>&1; then
        direct_result=ready
        break
      fi
      sleep 1
    done
    printf 'result=%s\n' "$direct_result" > "$artifacts/direct-system-state.txt"
    docker inspect --format 'state={{.State.Status}} exit={{.State.ExitCode}}' "$direct_system_id" \
      >> "$artifacts/direct-system-state.txt"
    docker logs --tail 60 "$direct_system_id" > "$work/direct-system.log" 2>&1
    startup_errors "$work/direct-system.log" > "$artifacts/direct-system-error.json"
    exit "$official_rc"
  fi
else
  # The image builder offers option 2 to use the Runner's existing Docker configuration.
  if [[ "$manager_cutover" == true ]]; then
    # Build both immutable releases before obtaining the short-lived search cursor.
    prepare_manager_search_cutover_release
  fi
  if [[ "$packaged_release" == true ]]; then
    python3 scripts/prod/release-images.py verify > "$artifacts/offline-release.txt"
    if [[ "$transfer_stage" == import ]]; then
      "${infra[@]}" -f "$PWD/dist/compose-release/infra-images.yml" -f "$work/restore-object-target.yml" \
        up -d --no-build --pull never --wait --wait-timeout 180 rustfs
    else
      bash scripts/prod/start.sh --prepare-databases
    fi
  elif [[ "$transfer_stage" == import ]]; then
    bash scripts/prod/deploy.sh "$ADDP_MYSQL_PRODUCT_COMMIT" --skip-deploy <<<2
  else
    bash scripts/prod/deploy.sh "$ADDP_MYSQL_PRODUCT_COMMIT" <<<2
  fi
  if [[ "$ADDP_MYSQL_ONLINE_SUITE" == manager-maintenance || "$manager_cutover" == true ]]; then
    printf '%s\n' "$ADDP_DATABASE_DEPLOY_USER" "$ADDP_DATABASE_DEPLOY_PASSWORD" > "$work/search-deployment-account"
  fi
  if [[ -n "$upgrade_commit" || "$standard_restore" == true ]]; then
    deployment_db_user=$ADDP_DATABASE_DEPLOY_USER
    deployment_db_password=$ADDP_DATABASE_DEPLOY_PASSWORD
  fi
  unset ADDP_DATABASE_DEPLOY_USER ADDP_DATABASE_DEPLOY_PASSWORD
fi
inspect_runtime() {
python3 - "$1" "$(fixture ps -q mysql)" "$packaged_release" "$HARNESS" <<'PY'
import json
import os
from pathlib import Path
import subprocess
import sys
import time

manifest = json.loads(Path("dist/compose-release/manifest.json").read_text())
assert manifest["source_commit"] == os.environ["ADDP_MYSQL_PRODUCT_COMMIT"]
assert manifest["selection"]["ADDP_INFRA_DATABASE_PROVIDER"] == "mysql"
assert manifest["selection"]["ADDP_DEPLOYMENT_SCOPE"] == os.environ["ADDP_DEPLOYMENT_SCOPE"]
suite = os.environ["ADDP_MYSQL_ONLINE_SUITE"]
full = os.environ["ADDP_DEPLOYMENT_SCOPE"] == "full"

def project_containers(project, stopped=False):
    ids = subprocess.check_output(["docker", "ps", "-aq" if stopped else "-q", "--no-trunc", "--filter",
                                  f"label=com.docker.compose.project={project}"], text=True).split()
    containers = json.loads(subprocess.check_output(["docker", "inspect", *ids], text=True))
    services = {item["Config"]["Labels"]["com.docker.compose.service"]: item for item in containers}
    assert len(services) == len(ids), f"duplicate containers for {project}"
    return services

services = project_containers(os.environ["ADDP_DEPLOYMENT_PROJECT"])
assert set(services) == set(manifest["projects"]["platform"])
backends = ["system-backend", "meta-backend", "gateway"]
requested = os.environ["ADDP_DEPLOYMENT_MODULES"]
requested_modules = requested.split(",") if requested else []
manifest_modules = manifest["selection"].get("ADDP_DEPLOYMENT_MODULES")
assert sorted(requested_modules) == (manifest_modules.split(",") if manifest_modules else []), "release modules differ from the Hosted selection"
# Knowledge currently ships a static frontend only.
backends.extend(f"{module}-backend" for module in requested_modules if module not in {"knowledge", "portal", "system"})
if full:
    backends = [name for name in services if name == "gateway" or (name.endswith("-backend") and name != "portal-backend")]
worker_runtimes = {
    "meta-worker": ("meta", "scan"),
    "quality-worker": ("quality", "quality-bounded"),
    "security-worker": ("security", "sensitive_data_discovery"),
    "transfer-bounded-worker": ("transfer", "sync"),
    "transfer-continuous-worker": ("transfer", "continuous_sync"),
}
workers = {service: identity for service, identity in worker_runtimes.items()
           if full or identity[0] == "meta" or identity[0] in requested_modules}
all_modules = full or suite == "all-modules"
scoped_restore = not full and suite == "standard-rustfs-restore"
for name in (*backends, *workers):
    container = services[name]
    settings = dict(value.split("=", 1) for value in container["Config"]["Env"])
    assert settings["ADDP_INFRA_DATABASE_PROVIDER"] == "mysql", name
    assert settings["ADDP_MYSQL_HOST"] == "mysql", name
    if name in {"system-backend", "meta-backend", "meta-worker", "gateway", "manager-backend", "develop-backend"}:
        assert (settings["REDIS_HOST"], settings["REDIS_PORT"]) == ("redis", "6379"), name
    else:
        assert not {"REDIS_HOST", "REDIS_PORT", "REDIS_PASSWORD", "REDIS_DB"}.intersection(settings), name
    assert settings["ADDP_DATABASE_RUNTIME_USER"] == "platform_runtime", name
    assert settings["ADDP_DATABASE_RUNTIME_PASSWORD"] == os.environ["ADDP_DATABASE_RUNTIME_PASSWORD"], name
    assert not any(key.startswith("ADDP_DATABASE_DEPLOY_") for key in settings), name
    assert container["Image"] == manifest["image_ids"][manifest["projects"]["platform"][name]], name
    assert container["State"]["Running"] and container["State"].get("Health", {}).get("Status", "none") != "unhealthy", name
    if (name == "manager-backend" or (suite in {"catalog-search", "asset-search"} and name in {"catalog-backend", "asset-backend"})
            or ((all_modules or scoped_restore) and name in backends)):
        assert container["State"]["Health"]["Status"] == "healthy", name
    if all_modules or (suite == "quality-worker" and name in {"quality-backend", "quality-worker", "monitor-backend"}):
        assert settings["TZ"] == "UTC", name
    if all_modules:
        assert settings["POSTGRES_HOST"] in ({"unavailable.invalid", "postgres"} if full else {"unavailable.invalid"}), name
        assert not settings.get("POSTGRES_PASSWORD"), name
        assert settings["ADDP_MYSQL_PORT"] == "3306", name
report = {"provider": "mysql", "verified_services": sorted(services)}
if search_owner := os.environ.get("ADDP_MYSQL_SEARCH_OWNER"):
    search_provider = os.environ["ADDP_INFRA_SEARCH_PROVIDER"]
    indices = {"manager": "MANAGER_SEARCH_CONTENT_INDEX", "catalog": "CATALOG_SEARCH_INDEX", "asset": "ASSET_SEARCH_INDEX"}
    owners = (search_owner, "catalog") if search_owner == "asset" else (search_owner,)
    assert manifest["selection"]["ADDP_INFRA_SEARCH_PROVIDER"] == search_provider
    search_fixtures = project_containers(os.environ["ADDP_MYSQL_FIXTURE_PROJECT"])
    expected = {"mysql", "registry", "redis", "minio", search_provider}
    if suite == "manager-search-cutover":
        expected.add("elasticsearch")
    if search_owner == "manager":
        expected.add("search-source")
    if suite == "manager-maintenance":
        expected.add("search-maintenance-fault")
    assert set(search_fixtures) == expected
    search = search_fixtures[search_provider]
    assert search["State"]["Health"]["Status"] == "healthy"
    for owner in owners:
        settings = dict(value.split("=", 1) for value in services[f"{owner}-backend"]["Config"]["Env"])
        assert settings[indices[owner]] == os.environ[indices[owner]]
        assert settings.get("ADDP_INFRA_SEARCH_PROVIDER", "meilisearch") == search_provider
        es_user = f"ADDP_ELASTICSEARCH_{owner.upper()}_USER"
        es_password = f"ADDP_ELASTICSEARCH_{owner.upper()}_PASSWORD"
        meili_key = f"ADDP_MEILISEARCH_{owner.upper()}_KEY"
        if search_provider == "elasticsearch":
            assert not any(settings.get(key) for key in ("MEILISEARCH_URL", "MEILISEARCH_MASTER_KEY", meili_key))
            for key in ("ADDP_ELASTICSEARCH_URL", es_user, es_password):
                assert settings[key] == os.environ[key], key
            assert settings[es_user] != "elastic"
            elastic_env = dict(value.split("=", 1) for value in search["Config"]["Env"])
            assert elastic_env["ELASTIC_PASSWORD"] not in settings.values(), "bootstrap password reached the search owner"
        else:
            assert settings["MEILISEARCH_URL"] == "http://meilisearch:7700"
            if owner == "manager":
                assert settings["MEILISEARCH_MASTER_KEY"] == os.environ["MEILISEARCH_MASTER_KEY"]
            else:
                assert settings[meili_key] == os.environ[meili_key]
                assert os.environ["MEILISEARCH_MASTER_KEY"] not in settings.values()
            assert not any(settings.get(key) for key in ("ADDP_ELASTICSEARCH_URL", es_password))
        for peer in set(owners) - {owner}:
            key = (f"ADDP_ELASTICSEARCH_{peer.upper()}_PASSWORD" if search_provider == "elasticsearch"
                   else f"ADDP_MEILISEARCH_{peer.upper()}_KEY")
            assert os.environ[key] not in settings.values(), f"{peer} credential reached {owner}"
    report.update(search_owner=search_owner, search_provider=search_provider, search_index=os.environ[indices[search_owner]],
                  search_owner_indexes={owner: os.environ[indices[owner]] for owner in owners},
                  search_fixture_image=search["Config"]["Image"])
if all_modules:
    sys.path.insert(0, sys.argv[4])
    from scripts.utils.hosted_mysql_platform import mysql_read

    portal = services["portal-backend"]
    assert portal["State"]["Health"]["Status"] == "healthy"
    assert not any(value.startswith(("ADDP_DATABASE_", "ADDP_MYSQL_", "POSTGRES_")) for value in portal["Config"]["Env"])
    network = os.environ["ADDP_DEPLOYMENT_NETWORK"]
    fixture_project = os.environ["ADDP_MYSQL_FIXTURE_PROJECT"]
    attachments, = json.loads(subprocess.check_output(["docker", "network", "inspect", network], text=True))
    assert attachments["Labels"]["com.docker.compose.project"] == ("addp-infra" if full else fixture_project)
    fixture_services = project_containers(fixture_project)
    expected_fixtures = {"mysql"} if sys.argv[3] == "true" else {"mysql", "registry"}
    full_search = suite in {"full-elasticsearch-release", "full-alternative-infra", "full-alternative-logs", "standard-rustfs-restore"}
    if full_search:
        expected_fixtures.add("elasticsearch")
    if suite in {"full-kafka-cdc-restart", "full-alternative-infra"}:
        expected_fixtures.add("cdc-source")
    if suite == "full-alternative-infra":
        expected_fixtures.add("search-source")
    if not full:
        expected_fixtures.update({"redis", "minio", "meilisearch", "falkordb", "redpanda"})
    assert set(fixture_services) == expected_fixtures
    assert fixture_services["mysql"]["Id"] == sys.argv[2]
    if full:
        infra = project_containers("addp-infra", stopped=True)
        runtimes = project_containers("addp-runtimes", stopped=True)
        for role, group in (("infra", infra), ("runtimes", runtimes)):
            assert set(group) == set(manifest["projects"][role]), f"{role} differs from the fixed release manifest"
            for name, item in group.items():
                assert item["Image"] == manifest["image_ids"][manifest["projects"][role][name]], name
                if role == "infra" and name.endswith("-init"):
                    assert not item["State"]["Running"] and item["State"]["ExitCode"] == 0, name
                elif role == "infra" and name in {"runtime-log-pruner", "loki", "alloy", "runtime-log-observer"}:
                    assert item["State"]["Running"], name
                    if "Health" in item["State"]:
                        assert item["State"]["Health"]["Status"] == "healthy", name
                else:
                    assert item["State"]["Running"] and item["State"]["Health"]["Status"] == "healthy", name
                assert not any(value.startswith(("ADDP_DATABASE_DEPLOY_", "POSTGRES_PASSWORD=")) for value in item["Config"]["Env"]), name
        assert "postgres" not in infra, "the full release created an internal PostgreSQL service"
        attached = (*services.values(), fixture_services["mysql"],
                    *(item for name, item in infra.items() if not name.endswith("-init") and name not in {"runtime-log-pruner", "loki"}),
                    *(item for name, item in runtimes.items() if name != "jupyter-launcher"))
        report.update(infra_services=sorted(infra), ready_runtime_services=sorted(runtimes),
                      platform_processes={name: item["Id"] for name, item in services.items()},
                      runtime_processes={name: item["Id"] for name, item in runtimes.items()},
                      mysql_container=fixture_services["mysql"]["Id"])
        if suite == "full-alternative-logs":
            if os.environ.get("ADDP_MYSQL_UPGRADE_COMMIT"):
                mounts = {}
                images = {}
                for name, container, path in (
                    ("mysql", fixture_services["mysql"], "/var/lib/mysql"), ("valkey", infra["redis"], "/data"),
                    ("rustfs", infra["rustfs"], "/data"), ("kafka", infra["kafka"], "/var/lib/kafka/data"),
                    ("elasticsearch", fixture_services["elasticsearch"], "/usr/share/elasticsearch/data"),
                ):
                    volume, = [m["Name"] for m in container["Mounts"] if m["Type"] == "volume" and m["Destination"] == path]
                    created = subprocess.check_output(["docker", "volume", "inspect", "--format", "{{.CreatedAt}}", volume], text=True).strip()
                    assert created
                    mounts[name] = {"name": volume, "created_at": created}
                    images[name] = container["Image"]
                report["provider_images"] = images
                report["persistent_volumes"] = mounts
                report["system_image"] = services["system-backend"]["Image"]
                report["release_commit"] = manifest["source_commit"]
            required = {"runtime-log-store-init", "runtime-log-api", "runtime-log-observer", "alloy", "loki"}
            assert required <= infra.keys()
            backend = infra["loki"]["NetworkSettings"]["Networks"]
            assert len(backend) == 1 and network not in backend
            assert backend.keys() <= infra["runtime-log-api"]["NetworkSettings"]["Networks"].keys()
            assert backend.keys() <= infra["rustfs"]["NetworkSettings"]["Networks"].keys()
            loki_env = dict(value.split("=", 1) for value in infra["loki"]["Config"]["Env"])
            assert loki_env["LOKI_S3_ENDPOINT"] == "http://rustfs:9000"
            store = dict(value.split("=", 1) for value in infra["rustfs"]["Config"]["Env"])
            assert loki_env["LOKI_S3_ACCESS_KEY"] and loki_env["LOKI_S3_ACCESS_KEY"] != store["RUSTFS_ACCESS_KEY"]
            assert loki_env["LOKI_S3_SECRET_KEY"] and loki_env["LOKI_S3_SECRET_KEY"] != store["RUSTFS_SECRET_KEY"]
            system = dict(value.split("=", 1) for value in services["system-backend"]["Config"]["Env"])
            observer = dict(value.split("=", 1) for value in infra["runtime-log-observer"]["Config"]["Env"])
            node = os.environ["ADDP_HOST_NODE_NAME"]
            assert observer["ADDP_HOST_NODE_NAME"] == node and observer["LOG_OBSERVER_SERVICE_CLIENT_SECRET"]
            assert observer["SYSTEM_URL"] == "http://system-backend:8180"
            assert observer["MONITOR_URL"] == "http://monitor-backend:8100"
            for name in ("system-backend", "gateway", "monitor-backend"):
                settings = dict(value.split("=", 1) for value in services[name]["Config"]["Env"])
                assert settings["ADDP_HOST_NODE_NAME"] == node
                if name != "gateway":
                    assert settings["ADDP_LOG_OBSERVER_NODES"] == node
            collector = dict(value.split("=", 1) for value in infra["alloy"]["Config"]["Env"])
            assert system["LOKI_URL"] == "http://runtime-log-api:3100" and system["LOKI_READ_TOKEN"]
            assert collector["LOKI_WRITE_URL"] == "http://runtime-log-api:3100/loki/api/v1/push"
            assert collector["LOKI_WRITE_TOKEN"] and collector["LOKI_WRITE_TOKEN"] != system["LOKI_READ_TOKEN"]
            assert collector["LOKI_WRITE_TOKEN"] not in system.values()
            assert system["LOKI_READ_TOKEN"] not in collector.values()
            report["central_logs"] = {"node": node, "observer_system": observer["SYSTEM_URL"],
                                      "observer_monitor": observer["MONITOR_URL"], "services": sorted(required), "bucket": loki_env["LOKI_BUCKET"],
                                      "s3_endpoint": loki_env["LOKI_S3_ENDPOINT"], "query_endpoint": system["LOKI_URL"],
                                      "writer_endpoint": collector["LOKI_WRITE_URL"], "s3_principal": loki_env["LOKI_S3_ACCESS_KEY"]}
        if suite in {"full-cache-providers", "full-alternative-infra", "full-alternative-logs", "standard-rustfs-restore"}:
            provider = os.environ["ADDP_INFRA_CACHE_PROVIDER"]
            assert manifest["selection"]["ADDP_INFRA_CACHE_PROVIDER"] == provider
            owner = services["system-backend"]["Config"]["Env"]
            assert f"ADDP_INFRA_CACHE_PROVIDER={provider}" in owner
            cache = infra["redis"]
            assert cache["Name"] == "/addp-redis"
            assert "redis" in cache["NetworkSettings"]["Networks"][network]["Aliases"]
            data, = [mount["Name"] for mount in cache["Mounts"]
                     if mount["Type"] == "volume" and mount["Destination"] == "/data"]
            volume = json.loads(subprocess.check_output(["docker", "volume", "inspect", data], text=True))[0]
            assert volume["Labels"]["com.docker.compose.project"] == "addp-infra"
            assert volume["Labels"]["com.docker.compose.volume"] == f"{provider}_data"
            sibling_volume = "redis_data" if provider == "valkey" else "valkey_data"
            assert not subprocess.check_output(["docker", "volume", "ls", "-q", "--filter",
                                                "label=com.docker.compose.project=addp-infra", "--filter",
                                                f"label=com.docker.compose.volume={sibling_volume}"], text=True).strip()
            cli = {"redis": "redis-cli", "valkey": "valkey-cli"}[provider]
            server_info = subprocess.check_output(
                ["docker", "exec", cache["Id"], "sh", "-ec",
                 'REDISCLI_AUTH="$REDIS_PASSWORD" exec "$1" --raw INFO server', "cache-info", cli], text=True)
            versions = dict(line.split(":", 1) for line in server_info.splitlines()
                            if line.startswith(("redis_version:", "valkey_version:")))
            if provider == "valkey":
                assert versions["valkey_version"] == "8.1.9"
            else:
                assert "valkey_version" not in versions and versions["redis_version"].startswith("7.")
            report["cache"] = {"provider": provider, "versions": versions, "container": cache["Id"],
                               "data_volume": data, "release_image": manifest["projects"]["infra"]["redis"],
                               "sidecars": {name: {"container": infra[name]["Id"], "image": infra[name]["Image"]}
                                            for name in ("falkordb",)}}
        if suite in {"full-kafka-cdc-restart", "full-alternative-infra", "full-alternative-logs", "standard-rustfs-restore"}:
            assert manifest["selection"]["ADDP_INFRA_MESSAGE_PROVIDER"] == "kafka"
            assert {"kafka", "kafka-init", "kafka-connect"} <= infra.keys()
            assert not {"redpanda", "redpanda-init"} & infra.keys()
            if suite in {"full-kafka-cdc-restart", "full-alternative-infra"}:
                attached = (*attached, fixture_services["cdc-source"])
        if suite == "full-alternative-infra":
            attached = (*attached, fixture_services["search-source"])
        if full_search:
            assert manifest["selection"]["ADDP_INFRA_SEARCH_PROVIDER"] == "elasticsearch"
            assert "meilisearch" not in infra
            volumes = subprocess.check_output(
                ["docker", "volume", "ls", "--filter", "label=com.docker.compose.project=addp-infra",
                 "--format", "{{.Labels}}"], text=True)
            assert "com.docker.compose.volume=meilisearch_" not in volumes
            elastic = fixture_services["elasticsearch"]
            assert elastic["State"]["Health"]["Status"] == "healthy"
            elastic_env = dict(value.split("=", 1) for value in elastic["Config"]["Env"])
            owner_facts = {}
            for owner, variable in (("manager", "MANAGER_SEARCH_CONTENT_INDEX"), ("catalog", "CATALOG_SEARCH_INDEX"),
                                    ("asset", "ASSET_SEARCH_INDEX")):
                settings = dict(value.split("=", 1) for value in services[f"{owner}-backend"]["Config"]["Env"])
                prefix = f"ADDP_ELASTICSEARCH_{owner.upper()}"
                assert settings[variable] == os.environ[variable]
                assert settings["ADDP_INFRA_SEARCH_PROVIDER"] == "elasticsearch"
                assert settings["ADDP_ELASTICSEARCH_URL"] == os.environ["ADDP_ELASTICSEARCH_URL"]
                assert settings[prefix + "_USER"] == os.environ[prefix + "_USER"] != "elastic"
                assert settings[prefix + "_PASSWORD"] == os.environ[prefix + "_PASSWORD"]
                assert not any(settings.get(key) for key in ("MEILISEARCH_URL", "MEILISEARCH_MASTER_KEY",
                           "ADDP_MEILISEARCH_CATALOG_KEY", "ADDP_MEILISEARCH_ASSET_KEY"))
                owner_facts[owner] = {"index": settings[variable], "runtime_identity": settings[prefix + "_USER"]}
            for name, item in (*services.items(), *infra.items(), *runtimes.items()):
                settings = dict(value.split("=", 1) for value in item["Config"]["Env"])
                assert elastic_env["ELASTIC_PASSWORD"] not in settings.values(), name
                for owner in ("manager", "catalog", "asset"):
                    prefix = f"ADDP_ELASTICSEARCH_{owner.upper()}"
                    assert (os.environ[prefix + "_PASSWORD"] in settings.values()) == (name == f"{owner}-backend"), name
                    assert (os.environ[prefix + "_USER"] in settings.values()) == (name == f"{owner}-backend"), name
            attached = (*attached, elastic)
            report.update(search_provider="elasticsearch", external_search_container=elastic["Id"], search_owners=owner_facts)
        if suite in {"standard-rustfs-restart", "full-alternative-infra", "full-alternative-logs", "standard-rustfs-restore"}:
            assert manifest["selection"]["ADDP_INFRA_OBJECTSTORE_PROVIDER"] == "rustfs"
            assert "rustfs" in infra and "minio" not in infra
            standard_env = dict(value.split("=", 1) for value in services["standard-backend"]["Config"]["Env"])
            assert "MYSQL_ROOT_PASSWORD" not in standard_env
            assert standard_env["MINIO_ENDPOINT"] == "rustfs:9000"
            assert standard_env["ADDP_INFRA_OBJECTSTORE_BINDINGS"] == os.environ["ADDP_INFRA_OBJECTSTORE_BINDINGS"]

            def data_volume(container, path):
                volume, = [mount["Name"] for mount in container["Mounts"]
                           if mount["Type"] == "volume" and mount["Destination"] == path]
                return volume

            report.update(objectstore_provider="rustfs", rustfs_container=infra["rustfs"]["Id"],
                          rustfs_data_volume=data_volume(infra["rustfs"], "/data"),
                          mysql_data_volume=data_volume(fixture_services["mysql"], "/var/lib/mysql"),
                          standard_runtime={"database_user": standard_env["ADDP_DATABASE_RUNTIME_USER"],
                                            "database_deploy_credentials_present": False,
                                            "objectstore_endpoint": standard_env["MINIO_ENDPOINT"],
                                            "objectstore_bindings": standard_env["ADDP_INFRA_OBJECTSTORE_BINDINGS"]})
    else:
        attached = (*services.values(), *fixture_services.values())
    assert set(attachments["Containers"]) == {item["Id"] for item in attached}, "platform network has unexpected members"
    worker_instances = {}
    deadline = time.monotonic() + 60
    while True:
        rows = mysql_read(sys.argv[2], """
SELECT d.module_name, JSON_UNQUOTE(JSON_EXTRACT(i.metadata, '$.runtime_name')),
       i.runtime_hostname, i.instance_id
FROM system.module_runtime_instances i JOIN system.module_definitions d ON d.id=i.module_definition_id
WHERE i.role='worker' AND i.status='up' AND i.stopped_at IS NULL AND i.lease_expires_at>UTC_TIMESTAMP(6);
""").splitlines()
        observed = [row.split("\t") for row in rows]
        for service, identity in workers.items():
            hostname = services[service]["Config"]["Hostname"]
            matches = [instance for module, runtime, host, instance in observed if (module, runtime) == identity and host == hostname]
            if len(matches) == 1:
                worker_instances[service] = {"module": identity[0], "runtime": identity[1], "instance_id": matches[0]}
        if set(worker_instances) == set(workers):
            break
        assert time.monotonic() < deadline, f"missing active worker registrations: {sorted(workers.keys() - worker_instances.keys())}"
        worker_instances.clear()
        time.sleep(2)
    report.update(fixture_services=sorted(fixture_services), ready_http_services=sorted((*backends, "portal-backend")),
                  database_runtime_services=sorted((*backends, *workers)), worker_instances=worker_instances)
if scoped_restore:
    assert manifest["projects"]["infra"] == manifest["projects"]["runtimes"] == {}
    assert manifest["selection"]["ADDP_INFRA_CACHE_PROVIDER"] == "valkey"
    assert manifest["selection"]["ADDP_INFRA_OBJECTSTORE_PROVIDER"] == "rustfs"
    infra = project_containers("addp-infra")
    assert set(infra) == {"redis", "rustfs"}
    for name, item in infra.items():
        assert item["State"]["Health"]["Status"] == "healthy", name
    valkey_version = subprocess.check_output(
        ["docker", "exec", infra["redis"]["Id"], "valkey-server", "--version"], text=True).strip()
    assert "Valkey server" in valkey_version and "v=8.1.9" in valkey_version
    env = dict(value.split("=", 1) for value in services["standard-backend"]["Config"]["Env"])
    assert env["MINIO_ENDPOINT"] == "rustfs:9000"
    assert env["ADDP_INFRA_OBJECTSTORE_BINDINGS"] == os.environ["ADDP_INFRA_OBJECTSTORE_BINDINGS"]
    report.update(release_scope="system-meta-gateway", cache="valkey", valkey_version=valkey_version, objectstore_provider="rustfs",
                  infra_services=sorted(infra), platform_processes={name: item["Id"] for name, item in services.items()})
Path(sys.argv[1]).write_text(json.dumps(report) + "\n")
PY
}

verify_schema_versions() {
  (
    printf 'server_version=%s\n' "$(admin <<<'SELECT VERSION()')"
    for schema in "${schemas[@]}"; do
      versions=$(runtime <<<"SELECT owner, version, pending_version FROM \`$schema\`.startup_schema_revision ORDER BY owner")
      [[ -n "$versions" ]]
      awk -F '\t' 'NF != 3 || $2 < 1 || $3 != 0 { exit 1 }' <<<"$versions"
      printf '[%s]\n%s\n' "$schema" "$versions"
      if runtime <<<"CREATE TABLE \`$schema\`.hosted_ddl_probe (id INTEGER)" 2>"$work/ddl.err"; then
        printf 'Runtime unexpectedly created a table in %s\n' "$schema" >&2
        exit 1
      fi
      grep -q 'ERROR 1142 .*CREATE command denied' "$work/ddl.err"
    done
    printf 'restricted_runtime_ddl=denied\n'
    if [[ "$ADDP_MYSQL_ONLINE_SUITE" == all-modules || "$full_restart" == true || "$scoped_restore" == true ]]; then
      expected=$(printf '%s\n' "${schemas[@]}" | LC_ALL=C sort)
      actual=$(admin <<'SQL' | LC_ALL=C sort
SELECT SCHEMA_NAME FROM information_schema.SCHEMATA
WHERE SCHEMA_NAME NOT IN ('information_schema','mysql','performance_schema','sys');
SQL
      )
      [[ "$actual" == "$expected" ]] || { echo 'MySQL schemas differ from the registered owners' >&2; exit 1; }
      printf 'platform_schemas=%s\n' "${#schemas[@]}"
    fi
  ) | tee "$1"
}

verify_system_log_receiver() {
  local executable instance
  executable=$("${app[@]}" exec -T system-backend stat -c '%u:%g:%a' /app/runtime-log)
  [[ "$executable" == '0:0:755' ]]
  instance=$("${app[@]}" exec -T system-backend sh -ec 'tr "\000" "\n" </proc/1/environ | sed -n "s/^ADDP_PROCESS_INSTANCE_ID=//p"')
  [[ "$instance" =~ ^[a-f0-9-]{36}$ ]]
  sudo -n python3 - "$PWD/logs/runtime" "$instance" "$executable" <<'PYRECEIVER' > "$1"
import json
from pathlib import Path
import sys
import time

root = Path(sys.argv[1])
owner = root.stat()
assert owner.st_uid > 0, "the Hosted runtime-log receiver must use the non-root source owner"
instance = sys.argv[2]
path = root / "system" / instance / "status.json"
deadline = time.monotonic() + 15
while True:
    if path.is_file():
        stat = path.stat()
        status = json.loads(path.read_text())
        assert (stat.st_uid, stat.st_gid) == (owner.st_uid, owner.st_gid)
        assert (status["module_name"], status["role"], status["instance_id"]) == ("system", "backend", instance)
        assert status["write_failures"] == 0
        if status["written"] > 0:
            break
    assert time.monotonic() < deadline, "System receiver did not write a startup record"
    time.sleep(1)
print(json.dumps(dict(instance_id=instance, executable=sys.argv[3], source_uid=owner.st_uid,
                      source_gid=owner.st_gid, written=status["written"], write_failures=status["write_failures"])))
PYRECEIVER
}

bootstrap_mysql_iam() {
  local mapping
  mapping=$(fixture port mysql 3306)
  [[ "$mapping" =~ ^127\.0\.0\.1:([0-9]+)$ ]]
  export ADDP_TEST_MYSQL_PORT="${BASH_REMATCH[1]}"
  local phase=${1:-install} destination=${2:-${artifacts:-}}
  if [[ "$phase" != upgraded ]]; then
    if [[ "$packaged_release" == true ]]; then
      ln -s "$PWD/tools/addp-iam-bootstrap" "$work/iam-bootstrap"
    else
      make build-iam-bootstrap GOOS=linux "GOARCH=$native_arch"
      ln -s "$PWD/dist/release-linux-$native_arch/addp-iam-bootstrap" "$work/iam-bootstrap"
    fi
  fi
  if [[ "$ADDP_MYSQL_ONLINE_SUITE" == full-alternative-logs ]]; then
    (
      source .env
      local endpoint proxy key
      endpoint="127.0.0.1:$(addp_infra_mapped_port addp-rustfs 9000)"
      proxy=$("${infra[@]}" ps -q runtime-log-api)
      # Export just the two running-service identities needed by the observer.
      while IFS= read -r key; do export -n "$key"; done < <(compgen -e)
      export PATH HOME TZ=UTC PYTHONPATH="$HARNESS"
      export ADDP_INFRA_DATABASE_PROVIDER=mysql ADDP_MYSQL_HOST=127.0.0.1 ADDP_MYSQL_PORT="$ADDP_TEST_MYSQL_PORT"
      export ADDP_MYSQL_SSLMODE=disable ADDP_DATABASE_RUNTIME_USER ADDP_DATABASE_RUNTIME_PASSWORD IAM_MFA_ENCRYPTION_KEY
      export LOKI_S3_ACCESS_KEY LOKI_S3_SECRET_KEY
      cd "$HARNESS"
      "$work/log-observer/bin/python" -m scripts.test.full-alternative-logs-online \
        "$work" "$destination" "$ADDP_PUBLIC_ORIGIN" "$endpoint" "$proxy" "$phase"
    )
    return
  fi
  ADDP_MYSQL_HOST=127.0.0.1 ADDP_MYSQL_PORT="$ADDP_TEST_MYSQL_PORT" \
    python3 "${pinned_product:-$PWD}/system/backend/cmd/iam-bootstrap/testdata/mysql_cli.py" "$work"
}

standard_observer_python="$work/standard-object-observer/bin/python"
if [[ "$packaged_release" == true ]]; then standard_observer_python="$ADDP_OFFLINE_BACKUP_PYTHON"; fi
standard_document_restart_observe() {
  ADDP_ONLINE_OBJECTSTORE_ENDPOINT="127.0.0.1:$(addp_infra_mapped_port addp-rustfs 9000)" \
    ADDP_STANDARD_RUN_ID="${transfer_run:-$run_id}" ADDP_STANDARD_HARNESS_SHA="$harness_commit" \
    ADDP_STANDARD_RESTORE_STARTED_NS="${restore_started_ns:-}" \
    ADDP_STANDARD_PACKAGE_MANIFEST_SHA256="${package_manifest_sha:-}" \
    ADDP_TEST_STANDARD_BACKUP_DIR="${2:-}" env -u MYSQL_ROOT_PASSWORD "$standard_observer_python" \
    "$HARNESS/scripts/test/standard-document-storage-online.py" "$1" \
    "$work/standard-tenant.json" "$(fixture ps -q mysql)" "$artifacts/standard-document-restart.json"
}

standard_storage_identity() {
  python3 - "$(fixture ps -q mysql)" "$("${infra[@]}" ps -q rustfs)" <<'PYIDENTITY'
import json
import subprocess
import sys

containers = json.loads(subprocess.check_output(["docker", "inspect", *sys.argv[1:]], text=True))
result = {}
for service, item, path in zip(("mysql", "rustfs"), containers, ("/var/lib/mysql", "/data"), strict=True):
    assert item["State"]["Running"] and item["Config"]["Labels"]["com.docker.compose.service"] == service
    name, = [mount["Name"] for mount in item["Mounts"] if mount["Type"] == "volume" and mount["Destination"] == path]
    volume, = json.loads(subprocess.check_output(["docker", "volume", "inspect", name], text=True))
    result[service] = {"container": item["Id"], "image": item["Image"], "volume": name,
                       "volume_created_at": volume["CreatedAt"]}
print(json.dumps(result, indent=2))
PYIDENTITY
}

standard_document_restore() {
  local target="$artifacts/restored" schema data_dir name project volumes
  local backup_root="$work/standard-backup" backup_dir
  local mysql_target
  local -a backups
  mkdir "$target"
  stage=restore-backup
  record_standard_progress
  if [[ "$scoped_restore" == true ]]; then
    COMPOSE_PROFILES=module-standard bash scripts/prod/stop.sh
  else
    bash scripts/prod/stop.sh
  fi
  for project in "$ADDP_DEPLOYMENT_PROJECT" addp-runtimes; do
    [[ -z $(docker ps -q --filter "label=com.docker.compose.project=$project") ]]
  done
  standard_storage_identity > "$artifacts/source-storage.json"
  make infra-backup BACKUP_ROOT="$backup_root" BACKUP_MYSQL_CONTAINER="$(fixture ps -q mysql)" \
    BACKUP_MYSQL_SCHEMAS=system,standard BACKUP_RUSTFS_BUCKETS="${ADDP_INFRA_OBJECTSTORE_BINDINGS#standard=}" \
    INFRA_BACKUP_PYTHON="$standard_observer_python" | tee "$artifacts/backup-command.txt"
  backups=("$backup_root"/*/manifest.json)
  [[ ${#backups[@]} == 1 && -f "${backups[0]}" ]]
  backup_dir=${backups[0]%/manifest.json}
  standard_document_restart_observe backup "$backup_dir"
  if [[ "$transfer_stage" == export ]]; then
    stage=transfer-seal
    record_standard_progress
    local bundle="$work/transfer"
    mkdir "$bundle"
    mv "$backup_dir" "$bundle/backup"
    cp "$work/standard-tenant.json" "$artifacts/standard-document-restart.json" \
      "$artifacts/source-storage.json" "$artifacts/mysql-versions.txt" "$bundle/"
    printf '%s\n' "$ADDP_TEST_MYSQL_STANDARD_PASSWORD" > "$bundle/password"
    python3 "$HARNESS/scripts/test/standard-document-storage-online.py" seal-transfer \
      "$bundle" "$recipient_file" "$work/standard-recovery.tar.age"
    mv "$work/standard-recovery.tar.age" "$artifacts/"
    (cd "$artifacts" && sha256sum standard-recovery.tar.age) > "$artifacts/ciphertext.sha256"
    return
  fi

  stage=restore-isolation
  record_standard_progress
  if [[ "$scoped_restore" == false ]]; then
    docker compose --env-file .env -f docker-compose.runtimes.yml --profile '*' down --volumes --remove-orphans
  fi
  "${app[@]}" down --volumes --remove-orphans
  # Only the registry and its immutable release blobs carry forward.
  local -a external=(mysql)
  if [[ "$scoped_restore" == false ]]; then external+=(elasticsearch); fi
  fixture rm --stop --force --volumes "${external[@]}"
  "${infra[@]}" down --volumes --remove-orphans
  for project in addp-platform addp-runtimes addp-infra "$ADDP_MYSQL_FIXTURE_PROJECT"; do
    volumes=$(docker volume ls -q --filter "label=com.docker.compose.project=$project")
    if [[ "$project" == "$ADDP_MYSQL_FIXTURE_PROJECT" && -n "$volumes" ]]; then
      while IFS= read -r name; do docker volume rm "$name" >/dev/null; done <<<"$volumes"
    else
      [[ -z "$volumes" ]]
    fi
  done
  for project in addp-platform addp-runtimes addp-infra; do
    [[ -z $(docker ps -aq --filter "label=com.docker.compose.project=$project") ]]
  done
  for data_dir in logs data/document-work data/pointcloud-work .dev-state; do
    if [[ -e "$data_dir" ]]; then
      # Do not reuse source runtime outputs or discovery files on the target.
      sudo -n rm -rf -- "$data_dir"
    fi
  done
  git restore --source=HEAD --worktree -- data/document-work
  if docker network inspect "$full_network_id" >/dev/null 2>&1; then
    docker network rm "$full_network_id" >/dev/null
  fi
  full_network_id=$(docker network create --driver bridge \
    --label com.docker.compose.project=addp-infra --label com.docker.compose.network=addp-network "$ADDP_DEPLOYMENT_NETWORK")
  printf 'source_containers_and_volumes_removed=true\n' > "$artifacts/restore-isolation.txt"

  stage=restore-import
  record_standard_progress
  configure_restore_targets
  fixture up -d --wait --wait-timeout 180 "${external[@]}"
  mysql_target=$(fixture ps -q mysql)
  docker network connect --alias "$ADDP_MYSQL_HOST" "$full_network_id" "$mysql_target"
  if [[ "$scoped_restore" == false ]]; then
    docker network connect --alias elasticsearch "$full_network_id" "$(fixture ps -q elasticsearch)"
    prepare_elasticsearch_fixture "$target"
  fi
  ADDP_DATABASE_DEPLOY_USER="$deployment_db_user" ADDP_DATABASE_DEPLOY_PASSWORD="$deployment_db_password" prepare_mysql_fixture_accounts
  if [[ "$scoped_restore" == true ]]; then
    mkdir -p -m 700 logs/runtime
    "${infra[@]}" -f "$work/restore-object-target.yml" up -d --no-build --wait --wait-timeout 180 redis rustfs
  else
    "${infra[@]}" -f "$PWD/dist/compose-release/infra-images.yml" -f "$work/restore-object-target.yml" \
      up -d --no-build --pull never --wait --wait-timeout 180 rustfs
  fi
  import_standard_backup "$backup_dir" "$target"
}

import_standard_backup() {
  local backup_dir=$1 target=$2 schema
  local mysql_target rustfs_target
  mysql_target=$(fixture ps -q mysql)
  for schema in system standard; do
    printf '%s tables=%s\n' "$schema" "$(admin <<<"SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='$schema'")"
  done > "$target/pre-import-mysql.txt"

  rustfs_target=$("${infra[@]}" ps -q rustfs)
  standard_storage_identity > "$target/import-storage.json"
  make infra-restore-drill BACKUP_DIR="$backup_dir" RESTORE_MYSQL_CONTAINER="$mysql_target" \
    RESTORE_RUSTFS_CONTAINER="$rustfs_target" INFRA_BACKUP_PYTHON="$standard_observer_python" | tee "$target/restore-command.txt"
  stage=restore-start
  record_standard_progress
  if [[ "$scoped_restore" == true ]]; then bash scripts/infra/init-minio.sh </dev/null; fi
  ADDP_DATABASE_DEPLOY_USER="$deployment_db_user" ADDP_DATABASE_DEPLOY_PASSWORD="$deployment_db_password" \
    bash scripts/prod/start.sh --prepare-databases
  stage=restore-verify
  record_standard_progress
  unset deployment_db_user deployment_db_password
  if [[ "$scoped_restore" == true ]]; then
    curl -fsS --max-time 10 "$ADDP_PUBLIC_ORIGIN/health" > "$target/health.txt"
  else
    bash scripts/prod/health-check.sh | tee "$target/health.txt"
  fi
  verify_schema_versions "$target/mysql-versions.txt"
  cmp "$artifacts/mysql-versions.txt" "$target/mysql-versions.txt"
  inspect_runtime "$target/runtime.json"
  standard_storage_identity > "$target/storage.json"
  python3 - "$transfer_stage" "$artifacts/source-storage.json" "$target/import-storage.json" "$target/storage.json" <<'PYSTORAGE'
import json
from pathlib import Path
import sys

transfer = sys.argv[1] == "import"
source, imported, target = (json.loads(Path(path).read_text()) for path in sys.argv[2:])
for service in ("mysql", "rustfs"):
    for key in ("image", "volume", "volume_created_at"):
        assert imported[service][key] == target[service][key], (service, key)
    if not transfer:
        assert source[service]["image"] == target[service]["image"], service
    assert source[service]["container"] != imported[service]["container"], service
    assert source[service]["container"] != target[service]["container"], service
    assert source[service]["volume_created_at"] != target[service]["volume_created_at"], service
PYSTORAGE
  standard_document_restart_observe verify "$backup_dir"
}

kafka_cdc_observe() (
  set -a
  source .env
  set +a
  export ADDP_TEST_FULL_KAFKA_DISPOSABLE=1 PYTHONPATH="$HARNESS${PYTHONPATH:+:$PYTHONPATH}"
  python3 -m scripts.test.mysql-transfer-cdc-restart-online "$1" \
    --product-dir "$PWD" --product-commit "$ADDP_MYSQL_PRODUCT_COMMIT" \
    --fixture-project "$ADDP_MYSQL_FIXTURE_PROJECT" --mysql "$(fixture ps -q mysql)" --source "$(fixture ps -q cdc-source)" \
    --facts "$ADDP_TEST_MYSQL_CDC_FACTS" --state "$work/kafka-cdc-private.json" --report "$artifacts/kafka-cdc-restart.json"
)

if [[ "$transfer_stage" == import ]]; then
  stage=restore-import
  record_standard_progress
  mkdir "$artifacts/restored"
  source scripts/infra/ports.sh
  addp_infra_verify_container rustfs addp-rustfs
  if [[ "$offline_restore" == false ]]; then
    python3 -m venv "$work/standard-object-observer"
    "$standard_observer_python" -m pip install "$PWD/common-python[infra-minio]"
  fi
  restore_started=$SECONDS
  if [[ "$offline_restore" == true ]]; then
    restore_started_ns=$(python3 -c 'import time; print(time.monotonic_ns())')
  fi
  import_standard_backup "$transfer/backup" "$artifacts/restored"
  if [[ "$offline_restore" == true ]]; then
    printf 'restore_with_business_cleanup_seconds=%s\nend_to_end_seconds=%s\n' \
      "$((SECONDS - restore_started))" "$((SECONDS - offline_started))" >> "$artifacts/restore-timing.txt"
    offline_egress_probe > "$artifacts/egress-after.json"
  fi
  stage=complete
  record_standard_progress
  exit 0
fi

stage=runtime
record_standard_progress
if [[ "$ADDP_MYSQL_ONLINE_SUITE" == full-system-diagnostic ]]; then
  full_startup_diagnostics
  "${app[@]}" exec -T system-backend sh -ec '
    test "$ADDP_INFRA_DATABASE_PROVIDER:$ADDP_MYSQL_HOST:$ADDP_MYSQL_PORT" = mysql:mysql:3306
    test "$ADDP_DATABASE_RUNTIME_USER" = platform_runtime
    test -n "$ADDP_DATABASE_RUNTIME_PASSWORD"
    if env | grep -q "^ADDP_DATABASE_DEPLOY_"; then exit 1; fi
  '
  verify_schema_versions "$artifacts/mysql-versions.txt"
  verify_system_log_receiver "$artifacts/system-log-receiver.json"
  printf 'system_ready=passed\n' > "$artifacts/system-bootstrap.txt"
  stage=complete
  exit 0
fi
if [[ "$full_restart" == true ]]; then
  bash scripts/prod/health-check.sh | tee "$artifacts/initial-health.txt"
  verify_system_log_receiver "$artifacts/system-log-receiver.json"
fi
inspect_runtime "$artifacts/runtime.json"
if [[ "$full_elasticsearch" == true ]]; then
  python3 "$HARNESS/scripts/test/mysql-manager-search-online.py" --verify-full-search-indexes "$artifacts/search-indexes.json"
fi
verify_schema_versions "$artifacts/mysql-versions.txt"
if [[ "$ADDP_MYSQL_ONLINE_SUITE" == full-alternative-logs ]]; then
  stage=central-logs
  record_standard_progress
  source scripts/infra/ports.sh
  addp_infra_verify_container rustfs addp-rustfs
  python3 -m venv "$work/log-observer"
  "$work/log-observer/bin/python" -m pip install "$PWD/common-python[infra-minio]"
  if [[ -z "$upgrade_commit" ]]; then
    bootstrap_mysql_iam
  else
    bootstrap_mysql_iam source
    upgrade_artifacts="$artifacts/upgraded"
    mkdir "$upgrade_artifacts"
    cp dist/compose-release/manifest.json "$artifacts/source-manifest.json"
    stage=upgrade-stop
    record_standard_progress
    bash scripts/prod/stop.sh
    df -Pk "$PWD" "$(docker info --format '{{.DockerRootDir}}')" > "$artifacts/space-before-upgrade.txt"
    docker system df >> "$artifacts/space-before-upgrade.txt"
    stage=upgrade-deploy
    record_standard_progress
    (umask 022; git checkout --detach "$upgrade_commit")
    [[ $(git rev-parse HEAD) == "$upgrade_commit" ]]
    ADDP_DATABASE_DEPLOY_USER="$deployment_db_user" ADDP_DATABASE_DEPLOY_PASSWORD="$deployment_db_password" \
      bash scripts/prod/deploy.sh "$upgrade_commit" <<<2
    unset deployment_db_user deployment_db_password
    stage=upgrade-verify
    record_standard_progress
    bash scripts/prod/health-check.sh | tee "$upgrade_artifacts/health.txt"
    cp dist/compose-release/manifest.json "$upgrade_artifacts/target-manifest.json"
    ADDP_MYSQL_PRODUCT_COMMIT="$upgrade_commit" inspect_runtime "$upgrade_artifacts/runtime.json"
    verify_system_log_receiver "$upgrade_artifacts/system-log-receiver.json"
    verify_schema_versions "$upgrade_artifacts/mysql-versions.txt"
    grep -Fx $'system_iam_foundation\t31\t0' "$artifacts/mysql-versions.txt"
    grep -Fx $'system_iam_foundation\t32\t0' "$upgrade_artifacts/mysql-versions.txt"
    bootstrap_mysql_iam upgraded "$upgrade_artifacts"
    df -Pk "$PWD" "$(docker info --format '{{.DockerRootDir}}')" > "$artifacts/space-after-upgrade.txt"
  fi
  stage=complete
  exit 0
fi
if [[ "$ADDP_MYSQL_ONLINE_SUITE" == all-modules ]]; then
  stage=complete
  exit 0
fi
if [[ "$full_restart" == true || "$scoped_restore" == true ]]; then
  schema_digests() {
    local schema digest
    for schema in "${schemas[@]}"; do
      digest=$(fixture exec -T mysql sh -ec '
        export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"
        exec mysqldump -uroot --no-data --routines --events --skip-comments --skip-dump-date \
          --skip-lock-tables --no-tablespaces --set-gtid-purged=OFF --databases "$1"
      ' dump "$schema" | sed -E 's/ AUTO_INCREMENT=[0-9]+//g' | sha256sum)
      printf '%s\t%s\n' "$schema" "${digest%% *}"
    done
  }
  if [[ "$standard_restart" == true || "$full_kafka" == true ]]; then
    stage=identity
    record_standard_progress
    export ADDP_TEST_MYSQL_MEMBER_PASSWORD
    ADDP_TEST_MYSQL_MEMBER_PASSWORD=$(openssl rand -hex 24)
    identity_source="$HARNESS"
    identity_cases=()
    if [[ "$standard_restart" == true ]]; then
      export ADDP_TEST_MYSQL_STANDARD_PASSWORD ADDP_TEST_MYSQL_STANDARD_FACTS="$work/standard-tenant.json"
      ADDP_TEST_MYSQL_STANDARD_PASSWORD=$(openssl rand -hex 24)
      identity_source="$work_root/mysql-standard-identity"
      identity_cases+=(StandardDocumentRestartTenant)
    fi
    if [[ "$full_kafka" == true ]]; then
      export ADDP_TEST_MYSQL_CDC_FACTS="$work/kafka-cdc-tenant.json"
      for role in ACTOR PREPARER REGISTRAR; do
        name="ADDP_TEST_MYSQL_CDC_${role}_PASSWORD"
        value=$(openssl rand -hex 24)
        export "$name=$value"
        mask_hosted_secrets "$value"
      done
      unset value name role
      identity_cases+=(KafkaCDCRestartTenant)
    fi
    bootstrap_mysql_iam
    identity_pattern=$(IFS='|'; echo "${identity_cases[*]}")
    ADDP_TEST_MYSQL_USER=root ADDP_TEST_MYSQL_PASSWORD="$MYSQL_ROOT_PASSWORD" ADDP_TEST_MYSQL_TENANT_FACTS="$work/tenant.json" \
      GOWORK=off go -C "$identity_source/system/backend" test ./internal/migration \
      -run "^TestPrepareMySQLGatewayTenant$/^($identity_pattern)$" -count=1 -v
  fi
  if [[ "$standard_restart" == true ]]; then
    [[ -s "$work/standard-tenant.json" ]]
    source scripts/infra/ports.sh
    addp_infra_verify_container rustfs addp-rustfs
    if [[ "$packaged_release" == false ]]; then
      python3 -m venv "$work/standard-object-observer"
      "$standard_observer_python" -m pip install "$PWD/common-python[infra-minio]"
    fi
    stage=standard-upload
    record_standard_progress
    standard_document_restart_observe seed
    if [[ "$standard_restore" == true ]]; then
      standard_document_restore
      stage=complete
      record_standard_progress
      exit 0
    fi
  fi
  if [[ "$full_kafka" == true ]]; then
    [[ -s "$ADDP_TEST_MYSQL_CDC_FACTS" ]]
    stage=kafka-cdc-seed
    kafka_cdc_observe seed
  fi
  schema_digests > "$artifacts/mysql-schema-sha256.tsv"
  stage=restart-stop
  record_standard_progress
  ! grep -Eq '^[[:space:]]*(export[[:space:]]+)?(ADDP_DATABASE_DEPLOY_[A-Z_]+|MYSQL_ROOT_PASSWORD)=' .env
  if [[ "$full_kafka" == true ]]; then
    stage=kafka-cdc-cycle
    kafka_cdc_observe cycle
  else
    bash scripts/prod/stop.sh
    for project in addp-platform addp-runtimes; do
      [[ -z $(docker ps -aq --filter "label=com.docker.compose.project=$project") ]]
    done
    stage=restart-start
    record_standard_progress
    env -u MYSQL_ROOT_PASSWORD -u ADDP_DATABASE_DEPLOY_USER -u ADDP_DATABASE_DEPLOY_PASSWORD bash scripts/prod/start.sh
  fi
  stage=restart-verification
  record_standard_progress
  bash scripts/prod/health-check.sh | tee "$artifacts/restarted-health.txt"
  verify_system_log_receiver "$artifacts/restarted-system-log-receiver.json"
  inspect_runtime "$artifacts/restarted-runtime.json"
  if [[ "$full_elasticsearch" == true ]]; then
    python3 "$HARNESS/scripts/test/mysql-manager-search-online.py" --verify-full-search-indexes "$artifacts/restarted-search-indexes.json"
    cmp "$artifacts/search-indexes.json" "$artifacts/restarted-search-indexes.json"
  fi
  verify_schema_versions "$artifacts/restarted-mysql-versions.txt"
  schema_digests > "$artifacts/restarted-mysql-schema-sha256.tsv"
  cmp "$artifacts/mysql-versions.txt" "$artifacts/restarted-mysql-versions.txt"
  cmp "$artifacts/mysql-schema-sha256.tsv" "$artifacts/restarted-mysql-schema-sha256.tsv"
  python3 - "$artifacts" <<'PY'
import json
from pathlib import Path
import sys

artifacts = Path(sys.argv[1])
installed = json.loads((artifacts / "runtime.json").read_text())
restarted = json.loads((artifacts / "restarted-runtime.json").read_text())
assert installed["mysql_container"] == restarted["mysql_container"], "restart changed the external MySQL instance"
for group in ("platform_processes", "runtime_processes"):
    assert installed[group].keys() == restarted[group].keys(), group
    assert set(installed[group].values()).isdisjoint(restarted[group].values()), group
for service, worker in installed["worker_instances"].items():
    assert worker["instance_id"] != restarted["worker_instances"][service]["instance_id"], service
result = {"external_mysql_unchanged": True,
    "platform_and_runtime_recreated": True, "worker_registrations_recreated": True,
    "owner_versions_unchanged": True, "owner_schema_digests_unchanged": True,
    "database_install_credentials_present_at_start": False}
if "cache" in installed:
    assert installed["cache"] == restarted["cache"], "restart changed the core or adjacent cache infrastructure"
    result["cache_selection_and_identity_unchanged"] = True
if installed.get("search_provider") == "elasticsearch":
    for key in ("external_search_container", "search_owners"):
        assert installed[key] == restarted[key], key
    result.update(external_elasticsearch_unchanged=True, owner_search_indexes_unchanged=True)
if installed.get("objectstore_provider") == "rustfs":
    for key in ("rustfs_container", "rustfs_data_volume", "mysql_data_volume", "standard_runtime"):
        assert installed[key] == restarted[key], key
    for service in ("system-backend", "gateway", "standard-backend", "nginx"):
        assert installed["platform_processes"][service] != restarted["platform_processes"][service], service
    result["rustfs_container_and_volume_unchanged"] = True
    result["mysql_volume_unchanged"] = True
(artifacts / "restart.json").write_text(json.dumps(result) + "\n")
PY
  if [[ "$standard_restart" == true ]]; then
    stage=standard-download-and-cleanup
    record_standard_progress
    standard_document_restart_observe verify
  fi
  if [[ "$combined" != true ]]; then
    stage=complete
    record_standard_progress
    exit 0
  fi
fi

if [[ "$combined" != true ]]; then
  stage=identity
  export ADDP_TEST_MYSQL_MEMBER_PASSWORD
  ADDP_TEST_MYSQL_MEMBER_PASSWORD=$(openssl rand -hex 24)
  if [[ "$ADDP_DEPLOYMENT_MODULES" == service ]]; then
    export ADDP_TEST_LINEAGE_PUBLISHER_PASSWORD
    ADDP_TEST_LINEAGE_PUBLISHER_PASSWORD=$(openssl rand -hex 24)
  fi
  if [[ "$ADDP_DEPLOYMENT_MODULES" == develop,security ]]; then
    export ADDP_TEST_MYSQL_DEVELOP_FILE_FACTS="$work/develop-file-tenant.json"
    export ADDP_TEST_MYSQL_DEVELOP_ACTOR_PASSWORD ADDP_TEST_MYSQL_DEVELOP_APPROVER_PASSWORD ADDP_TEST_MYSQL_DEVELOP_REGISTRAR_PASSWORD
    ADDP_TEST_MYSQL_DEVELOP_ACTOR_PASSWORD=$(openssl rand -hex 24)
    ADDP_TEST_MYSQL_DEVELOP_APPROVER_PASSWORD=$(openssl rand -hex 24)
    ADDP_TEST_MYSQL_DEVELOP_REGISTRAR_PASSWORD=$(openssl rand -hex 24)
  fi
  if [[ "$ADDP_DEPLOYMENT_MODULES" == quality,monitor ]]; then
    export ADDP_TEST_MYSQL_QUALITY_FACTS="$work/quality-tenant.json"
    export ADDP_TEST_MYSQL_QUALITY_ACTOR_PASSWORD ADDP_TEST_MYSQL_QUALITY_AUTHOR_PASSWORD ADDP_TEST_MYSQL_QUALITY_REGISTRAR_PASSWORD
    ADDP_TEST_MYSQL_QUALITY_ACTOR_PASSWORD=$(openssl rand -hex 24)
    ADDP_TEST_MYSQL_QUALITY_AUTHOR_PASSWORD=$(openssl rand -hex 24)
    ADDP_TEST_MYSQL_QUALITY_REGISTRAR_PASSWORD=$(openssl rand -hex 24)
  fi
  bootstrap_mysql_iam
  identity_source="$ADDP_MYSQL_PRODUCT_DIR"
  if [[ "$search_owner" == catalog ]]; then
    export ADDP_TEST_MYSQL_CATALOG_SEARCH_FACTS="$work/catalog-search-tenant.json"
    export "ADDP_TEST_MYSQL_CATALOG_AUTHOR_PASSWORD=$(openssl rand -hex 24)"
    export "ADDP_TEST_MYSQL_CATALOG_READER_PASSWORD=$(openssl rand -hex 24)"
    identity_source="$HARNESS"
  elif [[ "$search_owner" == asset ]]; then
    export ADDP_TEST_MYSQL_ASSET_SEARCH_FACTS="$work/asset-search-tenant.json"
    for actor in AUTHOR READER OUTSIDER; do export "ADDP_TEST_MYSQL_ASSET_${actor}_PASSWORD=$(openssl rand -hex 24)"; done
    identity_source="$HARNESS"
  fi
  ADDP_TEST_MYSQL_USER=root ADDP_TEST_MYSQL_PASSWORD="$MYSQL_ROOT_PASSWORD" ADDP_TEST_MYSQL_TENANT_FACTS="$work/tenant.json" \
    GOWORK=off go -C "$identity_source/system/backend" test ./internal/migration -run '^TestPrepareMySQLGatewayTenant$' -count=1 -v
  [[ -s "$work/tenant.json" ]]

fi
if [[ "$ADDP_DEPLOYMENT_MODULES" == manager,security || "$combined" == true ]]; then
  stage=manager-protection
  tenant_id=$(python3 -c 'import json, sys; print(int(json.load(sys.stdin)["tenant_id"]))' < "$work/tenant.json")
  for ((attempt=0; attempt<45; attempt++)); do
    initialized=$(runtime <<<"SELECT COUNT(*) FROM manager.protection_projection_checkpoints WHERE tenant_id=$tenant_id AND initialized=TRUE")
    [[ "$initialized" != 1 ]] || break
    sleep 2
  done
  [[ "$initialized" == 1 ]] || { echo "Manager protection initialization incomplete for Tenant $tenant_id" >&2; exit 1; }
  printf 'manager_protection_initialized_tenant=%s\n' "$tenant_id" | tee "$artifacts/manager-protection.txt"
  fixture exec -T search-source psql -X -v ON_ERROR_STOP=1 -U postgres -d search_fixture <<SQL
CREATE TABLE hostedcursor_orders (id integer PRIMARY KEY);
CREATE TABLE hostedcursor_shipments (id integer PRIMARY KEY);
INSERT INTO hostedcursor_orders VALUES (1);
INSERT INTO hostedcursor_shipments VALUES (2);
CREATE ROLE search_reader LOGIN PASSWORD '$SEARCH_SOURCE_READER_PASSWORD';
GRANT USAGE ON SCHEMA public TO search_reader;
GRANT SELECT ON hostedcursor_orders, hostedcursor_shipments TO search_reader;
SQL
fi

stage=gateway
python3 - "$work/tenant.json" "$artifacts" <<'PY'
import json
import os
from pathlib import Path
import secrets
import sys
from urllib.error import HTTPError
from urllib.request import ProxyHandler, Request, build_opener

origin = os.environ["ADDP_PUBLIC_ORIGIN"]
facts = json.loads(Path(sys.argv[1]).read_text())
opener = build_opener(ProxyHandler({}))
checks = {}

def call(label, method, path, expected, body=None, token=None, module="system"):
    headers = {"Content-Type": "application/json", "Origin": origin}
    if token:
        headers["Authorization"] = "Bearer " + token
    request = Request(origin + f"/api/v1/{module}" + path, method=method, headers=headers,
                      data=json.dumps(body).encode() if body is not None else None)
    try:
        response = opener.open(request, timeout=10)
    except HTTPError as error:
        response = error
    with response:
        if response.status != expected:
            error_code = response.headers.get("Content-Type", "")
            if error_code.startswith("application/json"):
                value = json.load(response).get("error_code")
                if isinstance(value, str) and value.replace("_", "").isalnum():
                    error_code = value[:80]
            raise AssertionError(f"{label}: expected HTTP {expected}, got {response.status} ({error_code})")
        checks[label] = response.status
        return json.load(response)

def login(label, password):
    result = call(label, "POST", "/login", 200, {"username": "scan-member", "password": password})
    assert result["next_action"] == "session_issued"
    return result["session"]["access_token"]

call("anonymous_profile", "GET", "/users/me", 401)
password = os.environ["ADDP_TEST_MYSQL_MEMBER_PASSWORD"]
token = login("initial_login", password)
identity = call("tenant_identity", "GET", "/auth/context", 200, token=token)
assert identity["principal"]["id"] == str(facts["principal_id"])
assert identity["context"]["tenant_id"] == str(facts["tenant_id"])
assert [role["role_key"] for role in identity["authorization"]["role_assignments"]] == ["tenant.data_steward"]
initial = call("initial_profile", "GET", "/users/me", 200, token=token)
assert initial["local_account"]["username"] == "scan-member"
updated_password = secrets.token_urlsafe(32)
rotation = call("rotate_password", "PUT", "/users/me/password", 200,
                {"current_password": password, "new_password": updated_password}, token)
assert rotation["revoked_family_count"] >= 1 and rotation["changed_at"]
call("old_session_revoked", "GET", "/users/me", 401, token=token)
replacement = login("login_with_new_password", updated_password)
after = call("profile_after_rotation", "GET", "/users/me", 200, token=replacement)
assert after["id"] == initial["id"] and after["local_account"] == initial["local_account"]
Path(sys.argv[2], "gateway.json").write_text(json.dumps(checks))
if os.environ["ADDP_DEPLOYMENT_MODULES"] == "service":
    Path(sys.argv[1]).with_name("lineage-reader.token").write_text(replacement)
if os.environ["ADDP_DEPLOYMENT_MODULES"] == "manager,security" or os.environ["ADDP_MYSQL_ONLINE_SUITE"] == "full-alternative-infra":
    permissions = identity["authorization"]["role_assignments"][0]["permissions"]
    assert {"manager.data_item.read", "manager.search.execute"} <= set(permissions)
    engines = call("manager_engines", "GET", "/engines", 200, token=replacement, module="manager")
    assert isinstance(engines["data"], list)
    term = "hosted_manager_mysql"
    result = call("manager_search", "GET", f"/search?q={term}", 200, token=replacement, module="manager")
    assert result["data"]["results"] == [] and result["data"]["exhausted"] is True
    history = call("manager_search_history", "GET", "/search/history", 200, token=replacement, module="manager")
    assert [item["query"] for item in history["data"]["items"]] == [term]
    call("anonymous_manager_engines", "GET", "/engines", 401, module="manager")
    Path(sys.argv[2], "manager.json").write_text(json.dumps({
        "tenant_id": facts["tenant_id"], "principal_id": facts["principal_id"],
        "visible_engines": len(engines["data"]), "search_term": term,
        "search_history_round_trip": True,
        "http_statuses": {label: status for label, status in checks.items() if "manager_" in label},
    }))
    Path(sys.argv[1]).with_name("manager-reader.token").write_text(replacement)
print(json.dumps(checks))
PY
if [[ "$ADDP_DEPLOYMENT_MODULES" == service ]]; then
  stage=service-lineage
  python3 scripts/test/mysql-service-lineage-online.py "$work" "$(fixture ps -q mysql)" "$artifacts"
fi
if [[ "$ADDP_DEPLOYMENT_MODULES" == manager,security || "$combined" == true ]]; then
  stage=manager-search-cursor
  if [[ "$ADDP_MYSQL_ONLINE_SUITE" == manager-maintenance ]]; then
    stage=manager-search-maintenance
    export ADDP_MANAGER_MAINTENANCE_MYSQL="$(fixture ps -q mysql)"
    export ADDP_MANAGER_MAINTENANCE_PROXY="$(fixture ps -q search-maintenance-fault)"
  elif [[ "$manager_cutover" == true ]]; then
    stage=manager-search-cutover
    export ADDP_MANAGER_MAINTENANCE_MYSQL="$(fixture ps -q mysql)"
    export ADDP_MYSQL_CUTOVER_CACHE="$(fixture ps -q redis)"
  fi
  python3 "$HARNESS/scripts/test/mysql-manager-search-online.py" "$work" "$artifacts"
fi
if [[ "$search_owner" == catalog ]]; then
  stage=catalog-search-visibility
  (cd "$HARNESS" && python3 -m scripts.test.catalog-domain-overview-online --mysql-search "$work" "$artifacts")
elif [[ "$search_owner" == asset ]]; then
  stage=asset-search-visibility
  (cd "$HARNESS" && python3 -m scripts.test.enterprise-catalog-publishing-online --mysql-asset-search "$work" "$artifacts")
fi
if [[ "$ADDP_DEPLOYMENT_MODULES" == develop,security ]]; then
  stage=develop-runtime
  export GEOPYTHON_WORKFLOW_SERVICE_CLIENT_SECRET
  GEOPYTHON_WORKFLOW_SERVICE_CLIENT_SECRET=$(source .env && printf '%s' "$GEOPYTHON_WORKFLOW_SERVICE_CLIENT_SECRET")
  [[ "$GEOPYTHON_WORKFLOW_SERVICE_CLIENT_SECRET" =~ ^[0-9a-f]{64}$ ]]
  make build-images IMAGE_BUILD_ARGS="--services geopython-workflow-engine --tag $GEOPYTHON_FIXTURE_TAG --verify --jobs 1" </dev/null
  fixture_compose+=(--profile develop-file)
  fixture up -d --wait --wait-timeout 240 geopython-workflow-engine
  stage=develop-file-publication
  export ADDP_TEST_MYSQL_CONTAINER="$(fixture ps -q mysql)"
  export ADDP_TEST_GEOPYTHON_CONTAINER="$(fixture ps -q geopython-workflow-engine)"
  export ADDP_TEST_DEVELOP_CONTAINER="$("${app[@]}" ps -q develop-backend)"
  develop_file_fixture run "$artifacts"
fi
if [[ "$ADDP_DEPLOYMENT_MODULES" == quality,monitor ]]; then
  stage=quality-source
  fixture exec -T quality-source psql -X -v ON_ERROR_STOP=1 -U postgres -d quality_fixture <<SQL
CREATE TABLE public.quality_probe (id bigint PRIMARY KEY);
INSERT INTO public.quality_probe VALUES (1), (2), (3);
CREATE ROLE quality_source_reader LOGIN PASSWORD '$ADDP_TEST_QUALITY_SOURCE_PASSWORD';
GRANT USAGE ON SCHEMA public TO quality_source_reader;
GRANT SELECT ON public.quality_probe TO quality_source_reader;
SQL
  stage=quality-worker
  python3 -m scripts.test.mysql-quality-worker-online "$artifacts" "$(fixture ps -q mysql)" \
    "$(fixture ps -q quality-source)" "$("${app[@]}" ps -q quality-worker)"
fi
stage=complete
