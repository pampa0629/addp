#!/usr/bin/env bash
# Shared deployment preparation; source from lifecycle owners before Compose.
addp_runtime_logs_enabled() {
  [[ "${ADDP_OBSERVABILITY_LOGS_ENABLED-true}" == true ]]
}

addp_runtime_log_preflight() {
  case "${ADDP_OBSERVABILITY_LOGS_ENABLED-true}" in
    false) return 0 ;;
    true) ;;
    *) echo 'ADDP_OBSERVABILITY_LOGS_ENABLED must be true or false' >&2; return 1 ;;
  esac
  local name value
  for name in LOKI_READ_TOKEN LOKI_WRITE_TOKEN LOKI_S3_SECRET_KEY; do
    value="${!name:-}"
    if [[ ! "$value" =~ ^[a-zA-Z0-9_-]{32,128}$ ]]; then
      echo "Invalid runtime log secret: $name" >&2
      return 1
    fi
  done
  [[ "${LOG_OBSERVER_SERVICE_CLIENT_SECRET:-}" =~ ^[a-zA-Z0-9_-]{32,72}$ ]] || {
    echo 'Invalid runtime log secret: LOG_OBSERVER_SERVICE_CLIENT_SECRET' >&2; return 1;
  }
  while IFS= read -r name; do
    [[ "$name" == LOG_OBSERVER_SERVICE_CLIENT_SECRET ]] && continue
    if [[ "${!name}" == "$LOG_OBSERVER_SERVICE_CLIENT_SECRET" ]]; then
      echo 'Runtime log observer must use an independent OAuth client secret' >&2; return 1
    fi
  done < <(compgen -e | sed -n '/_SERVICE_CLIENT_SECRET$/p')
  [[ -n "${LOKI_S3_ACCESS_KEY:-}" ]] || { echo 'Runtime log account is missing' >&2; return 1; }
  [[ "$LOKI_READ_TOKEN" != "$LOKI_WRITE_TOKEN" ]] || {
    echo 'Runtime log read/write tokens must be different' >&2; return 1;
  }
}

addp_observability_profiles() {
  # Explicit services are used by lifecycle owners; arbitrary COMPOSE_PROFILES
  # must not activate an unselected capability.
  unset COMPOSE_PROFILES
  local profiles=()
  if addp_runtime_logs_enabled; then profiles+=(observability-logs); fi
  if addp_traces_enabled; then profiles+=(observability-traces); fi
  if addp_metrics_enabled; then
    profiles+=(observability-metrics)
  fi
  if (( ${#profiles[@]} )); then
    local IFS=,
    export COMPOSE_PROFILES="${profiles[*]}"
  fi
}

addp_prepare_observability_env() {
  local runtime_env_file=$1
  if [[ "${ADDP_ONLINE_HOST:-0}" == 1 ]]; then
    python3 - "$PROJECT_ROOT" "$runtime_env_file" <<'PYBOUNDARY' || return 1
from pathlib import Path
import os, sys
root = Path(sys.argv[1]).resolve()
p = Path(sys.argv[2])
if not p.is_absolute() or p.resolve().is_relative_to(root):
    raise SystemExit('ADDP_ONLINE_ENV_FILE must be absolute and outside the repository')
artifact = os.environ.get('ADDP_ONLINE_ARTIFACT_DIR')
if artifact and p.resolve().is_relative_to(Path(artifact).resolve()):
    raise SystemExit('ADDP_ONLINE_ENV_FILE must not be inside artifacts')
if os.path.lexists(root / '.env'):
    raise SystemExit('Online lifecycle forbids a repository root .env')
PYBOUNDARY
  fi
  if [[ -f "$runtime_env_file" ]]; then
    set -a
    source "$runtime_env_file" || return 1
    set +a
  fi
  if [[ "${2-}" == metrics ]]; then
    addp_observability_profiles
    return 0
  fi
  if [[ "${ENV:-development}" != production ]]; then
    python3 - "$runtime_env_file" <<'PYLOGENV' || echo 'Runtime log configuration preparation failed; core startup remains independent' >&2
from pathlib import Path
import os, re, secrets, socket, sys, tempfile
p = Path(sys.argv[1])
s = p.read_text() if p.exists() else ''
updates = {}
if os.environ.get('ADDP_OBSERVABILITY_LOGS_ENABLED', 'true') == 'true':
    for key in ('LOKI_READ_TOKEN', 'LOKI_WRITE_TOKEN', 'LOKI_S3_SECRET_KEY', 'LOG_OBSERVER_SERVICE_CLIENT_SECRET'):
        if not os.environ.get(key):
            updates[key] = secrets.token_hex(32)
    if not os.environ.get('LOKI_S3_ACCESS_KEY'):
        updates['LOKI_S3_ACCESS_KEY'] = 'addp-runtime-logs'
if os.environ.get('ADDP_OBSERVABILITY_TRACES_ENABLED', 'false') == 'true':
    if not os.environ.get('TEMPO_S3_SECRET_KEY'):
        updates['TEMPO_S3_SECRET_KEY'] = secrets.token_hex(32)
    if not os.environ.get('TEMPO_S3_ACCESS_KEY'):
        updates['TEMPO_S3_ACCESS_KEY'] = 'addp-runtime-traces'
if not os.environ.get('ADDP_HOST_NODE_NAME'):
    node = socket.gethostname().split('.')[0]
    if not re.fullmatch(r'[a-zA-Z0-9][a-zA-Z0-9_.-]{0,99}', node):
        raise SystemExit('Set ADDP_HOST_NODE_NAME explicitly')
    updates['ADDP_HOST_NODE_NAME'] = node
for key, value in updates.items():
    pattern = re.compile(r'^' + key + r'=.*$', re.M)
    line = key + '=' + value
    s = pattern.sub(line, s) if pattern.search(s) else s.rstrip() + '\n' + line + '\n'
if updates:
    with tempfile.NamedTemporaryFile(mode='w', dir=p.parent, prefix='.runtime-log-', delete=False) as output:
        temporary = Path(output.name)
        try:
            os.chmod(temporary, 0o600)
            output.write(s)
            output.flush()
            os.fsync(output.fileno())
            temporary.replace(p)
        finally:
            temporary.unlink(missing_ok=True)
PYLOGENV
    if [[ -f "$runtime_env_file" ]]; then
      set -a
      source "$runtime_env_file" || return 1
      set +a
    fi
  fi
  # Host-mode producers, observer and pruner share one owner. Container-only
  # deployments can explicitly provide their producer's numeric UID:GID.
  export ADDP_RUNTIME_LOG_OWNER="${ADDP_RUNTIME_LOG_OWNER:-$(id -u):$(id -g)}"
  [[ "$ADDP_RUNTIME_LOG_OWNER" =~ ^[0-9]+:[0-9]+$ ]] || {
    echo 'ADDP_RUNTIME_LOG_OWNER must be numeric UID:GID' >&2
    return 1
  }
  addp_observability_profiles
}

addp_metrics_enabled() {
  [[ "${ADDP_OBSERVABILITY_METRICS_ENABLED-false}" == true ]]
}

addp_traces_enabled() { [[ "${ADDP_OBSERVABILITY_TRACES_ENABLED-false}" == true ]]; }

addp_traces_preflight() {
  case "${ADDP_OBSERVABILITY_TRACES_ENABLED-false}" in false) return 0 ;; true) ;; *) echo 'Invalid Trace capability selection' >&2; return 1 ;; esac
  [[ "${TEMPO_S3_SECRET_KEY:-}" =~ ^[a-zA-Z0-9_-]{32,128}$ && "${TEMPO_S3_ACCESS_KEY:-}" =~ ^[a-zA-Z0-9_-]{3,64}$ ]] || { echo 'Trace storage credential is missing or invalid' >&2; return 1; }
  [[ "${TEMPO_S3_SECRET_KEY}" != "${LOKI_S3_SECRET_KEY:-}" && "${TEMPO_S3_SECRET_KEY}" != "${MINIO_ROOT_PASSWORD:-}" ]] || { echo 'Trace storage requires an independent credential' >&2; return 1; }
  [[ "${TEMPO_BUCKET:-addp-runtime-traces}" != "${LOKI_BUCKET:-addp-runtime-logs}" ]] || { echo 'Trace and log buckets must be separate' >&2; return 1; }
  python3 "$PROJECT_ROOT/scripts/infra/generate-trace-config.py"
}

addp_metrics_preflight() {
  case "${ADDP_OBSERVABILITY_METRICS_ENABLED-false}" in
    false) return 0 ;;
    true) ;;
    *) echo 'ADDP_OBSERVABILITY_METRICS_ENABLED must be true or false' >&2; return 1 ;;
  esac
  case "${ADDP_METRICS_TLS_DIR:-}" in
    /*) ;;
    *) echo 'ADDP_METRICS_TLS_DIR must be an absolute directory with deployment certificates' >&2; return 1 ;;
  esac
  local name
  for name in ca.crt server.crt server.key health.crt health.key; do
    [[ -f "$ADDP_METRICS_TLS_DIR/$name" && -r "$ADDP_METRICS_TLS_DIR/$name" ]] || {
      echo "Missing or unreadable metrics certificate file: $name" >&2; return 1;
    }
  done
  python3 "$PROJECT_ROOT/scripts/infra/generate-metrics-config.py" "$@"
}

addp_metrics_platform_preflight() {
  addp_metrics_enabled || return 1
  local name value
  for name in MONITOR_METRICS_CA_FILE MONITOR_METRICS_CLIENT_CERT_FILE MONITOR_METRICS_CLIENT_KEY_FILE; do
    value="${!name:-}"
    [[ "$value" == /* && -f "$value" && -r "$value" ]] || {
      echo "Missing absolute Monitor admission certificate file: $name" >&2; return 1;
    }
  done
}

# Query credentials have their own preflight and mount; never substitute health,
# admission or collector files when query credentials are absent.
addp_metrics_query_preflight() {
  addp_metrics_enabled || return 1
  [[ -n "${MONITOR_PROMETHEUS_URL:-}" ]] || return 1
  local name value
  for name in MONITOR_PROMETHEUS_CA_FILE MONITOR_PROMETHEUS_CLIENT_CERT_FILE MONITOR_PROMETHEUS_CLIENT_KEY_FILE; do
    value="${!name:-}"
    [[ "$value" == /* && -f "$value" && -r "$value" ]] || {
      echo "Missing absolute Monitor query certificate file: $name" >&2; return 1;
    }
  done
}


# Full local development startup only. Each deployment owns its configuration;
# neither scope inherits the other scope's selection or secret-file locations.
addp_recover_metrics_sources() {
  local result=0 timeout_seconds
  timeout_seconds="${ADDP_METRICS_RECOVER_TIMEOUT_SECONDS:-60}"
  [[ "$timeout_seconds" =~ ^[1-9][0-9]*$ ]] || timeout_seconds=60
  # Keep the closed per-source receipt in this startup only. FD 4 preserves
  # terminal stdout while FD 3 returns JSON through command substitution.
  # The wrapper creates a process group, so a hung collector and its children
  # cannot hold the business startup pipe after the hard timeout.
  ADDP_STARTUP_METRICS_RECEIPT=$(python3 "$PROJECT_ROOT/scripts/utils/run-with-timeout.py" \
    --timeout "$timeout_seconds" --pass-fd 3 -- \
    python3 "$PROJECT_ROOT/scripts/infra/metrics-sources.py" recover \
    --scope host --scope infra --scope business --receipt-fd 3 3>&1 1>&4) || result=$?
  if [ "$result" -eq 124 ]; then
    echo "⚠ 采集来源恢复超过 ${timeout_seconds}s，终止可选观测步骤并继续业务启动" >&4
  fi
  return "$result"
} 4>&1

# Reuse Infra ownership checks; a running container is not proof of valid samples.
addp_metrics_component_summary() {
  local label="$1" service="$2" container="$3" state
  if ! addp_infra_verify_container "$service" "$container" >/dev/null 2>&1; then
    echo "${label}：未部署或无法确认当前工作区归属"
    return 1
  fi
  state=$(docker inspect --format '{{.State.Running}}:{{if .State.Health}}{{.State.Health.Status}}{{end}}' "$container" 2>/dev/null) || {
    echo "${label}：状态读取失败"
    return 1
  }
  case "$state" in
    true:healthy|true:) echo "${label}：运行中（未验证实际采样）" ;;
    *) echo "${label}：未运行或健康检查未通过"; return 1 ;;
  esac
}

addp_startup_metrics_summary() {
  local result=0
  echo ''
  echo 'ADDP 启动监控摘要（只读检查）'
  case "${ADDP_OBSERVABILITY_METRICS_ENABLED-false}" in
    false) echo '指标中心：未启用' ;;
    true)
      addp_metrics_component_summary '指标中心' prometheus addp-prometheus || result=1
      if [[ -n "${GATEWAY_METRICS_CONTROL_LISTEN:-}" ]]; then
        echo '采集控制入口：已选择 Gateway 私有监听，需验证 mTLS 与 OAuth。'
      else
        echo '采集控制入口：未选择 Gateway 私有监听。'
      fi
      ;;
    *) echo '指标中心：配置无效'; result=1 ;;
  esac
  if [[ "${ADDP_STARTUP_METRICS_RECEIPT+set}" == set ]]; then
    python3 "$PROJECT_ROOT/scripts/infra/metrics-sources.py" status --receipt-fd 3 3<<< "$ADDP_STARTUP_METRICS_RECEIPT" || result=1
  else
    python3 "$PROJECT_ROOT/scripts/infra/metrics-sources.py" status || result=1
  fi
  echo '服务进程：运行状态由启动入口检查；运行就绪不代表指标采样成功。'
  echo '实际采样、主机关联及有效指标请在 Monitor 的主机／引擎／服务监控中核对。'
  return "$result"
}
