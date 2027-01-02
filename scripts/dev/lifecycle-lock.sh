#!/bin/bash
# lifecycle-lock.sh - ADDP 开发服务工作区生命周期互斥锁

# 普通源码启动复用已经安装的平台库。先检查部署交付，尤其在 restart 停服务前。
addp_require_dev_database_runtime() {
  if [[ -n "${ADDP_DATABASE_RUNTIME_MODULES:-}" ]]; then
    python3 "$ROOT_DIR/scripts/infra/module-database.py" check "$ROOT_DIR" "$@"
    return $?
  fi
  if [[ -z "${ADDP_DATABASE_RUNTIME_USER:-}" || -z "${ADDP_DATABASE_RUNTIME_PASSWORD:-}" ]]; then
    echo '缺少平台数据库运行凭据。请在根 .env 配置 ADDP_DATABASE_RUNTIME_USER 和 ADDP_DATABASE_RUNTIME_PASSWORD。' >&2
    echo '已有开发库须先核对运行账号与 System、Common、Meta、Gateway 版本。见 docs/guide/addp部署和开发步骤.md 的“开发模式”。' >&2
    return 1
  fi
}

# Knowledge 运行库、专用索引和运行身份由部署方预置。未启用时只选择前端。
addp_select_knowledge_backend() {
  local all="$1" key LC_ALL=C
  shift
  if [[ "$all" != true && " $* " != *" knowledge "* ]]; then
    echo false
    return 0
  fi
  case "${ADDP_DEV_KNOWLEDGE_ENABLED:-false}" in
    false) echo false; return 0 ;;
    true) ;;
    *) echo '✗ ADDP_DEV_KNOWLEDGE_ENABLED 仅支持 true 或 false' >&2; return 1 ;;
  esac
  if [[ "${ADDP_ONLINE_HOST:-0}" = 1 || "${ADDP_ONLINE_HOSTED:-0}" = 1 ]]; then
    echo '✗ ADDP_DEV_KNOWLEDGE_ENABLED 只适用于本机开发环境' >&2
    return 1
  fi
  for key in KNOWLEDGE_DSN KNOWLEDGE_SEARCH_KEY KNOWLEDGE_SERVICE_CLIENT_SECRET; do
    if [[ ! "${!key:-}" =~ [^[:space:]] ]]; then
      echo "✗ Knowledge 缺少 $key" >&2
      return 1
    fi
  done
  if [[ ${#KNOWLEDGE_SERVICE_CLIENT_SECRET} -lt 32 || ${#KNOWLEDGE_SERVICE_CLIENT_SECRET} -gt 72 ||
        "$KNOWLEDGE_SERVICE_CLIENT_SECRET" =~ ^[[:space:]]|[[:space:]]$ ]]; then
    echo '✗ KNOWLEDGE_SERVICE_CLIENT_SECRET 需要 32 至 72 字节且首尾无空白' >&2
    return 1
  fi
  local security="${KNOWLEDGE_SECURITY_ENABLED:-}"
  security="${security#"${security%%[![:space:]]*}"}"
  security="${security%"${security##*[![:space:]]}"}"
  case "$security" in
    1|[Tt][Rr][Uu][Ee]|[Yy][Ee][Ss])
      if [[ ! "${KNOWLEDGE_SECURITY_URL:-}" =~ [^[:space:]] ]]; then
        echo '✗ 启用 Knowledge 保护需要 KNOWLEDGE_SECURITY_URL' >&2
        return 1
      fi ;;
    ''|0|[Ff][Aa][Ll][Ss][Ee]|[Nn][Oo]) ;;
    *) echo '✗ KNOWLEDGE_SECURITY_ENABLED 需要 true/false、yes/no 或 1/0' >&2; return 1 ;;
  esac
  if [[ -n "${KNOWLEDGE_SOURCE_URL:-}" && ! "$KNOWLEDGE_SOURCE_URL" =~ [^[:space:]] ]]; then
    echo '✗ KNOWLEDGE_SOURCE_URL 不能只包含空白' >&2
    return 1
  fi
  if [[ -n "${KNOWLEDGE_SOURCE_URL:-}" || -n "${KNOWLEDGE_READER:-}" || -n "${KNOWLEDGE_DOCREADER_PORT:-}" ]]; then
    if [[ "${KNOWLEDGE_READER:-}" != /* || ! -f "$KNOWLEDGE_READER" || ! -x "$KNOWLEDGE_READER" ||
          ! "${KNOWLEDGE_DOCREADER_PORT:-}" =~ ^[0-9]{1,5}$ ]] ||
       (( 10#$KNOWLEDGE_DOCREADER_PORT < 1 || 10#$KNOWLEDGE_DOCREADER_PORT > 65535 )); then
      echo '✗ Knowledge 需要可执行的 KNOWLEDGE_READER 绝对路径和有效的 KNOWLEDGE_DOCREADER_PORT' >&2
      return 1
    fi
  fi
  echo true
}

# 全量启动允许留空。显式选择或配置了非空值时，与 runtime_server.py 的要求一致。
addp_select_ai_workflow() {
  local all="$1" value="${AI_WORKFLOW_SERVICE_CLIENT_SECRET:-}"
  shift
  if [[ "$all" != true && " $* " != *" ai-workflow "* ]]; then
    echo false
    return 0
  fi
  value="${value#"${value%%[![:space:]]*}"}"
  value="${value%"${value##*[![:space:]]}"}"
  if [[ "$all" = true && -z "$value" ]]; then
    echo false
  elif [ "${#value}" -lt 32 ]; then
    echo '✗ AI Workflow 需要独立的 AI_WORKFLOW_SERVICE_CLIENT_SECRET（至少 32 个字符）' >&2
    return 1
  else
    echo true
  fi
}

# Apply after every configuration load, including launch paths without a Go receiver.
# Keep deployment paths local to this shell until the selected helper needs them.
addp_clear_fixture_inputs() {
  local keys key
  export -n KNOWLEDGE_DSN KNOWLEDGE_SEARCH_KEY KNOWLEDGE_SERVICE_CLIENT_SECRET || return 1
  keys=$(python3 "$SCRIPT_DIR/process-metrics-launch.py" --list-fixture-keys) || return 1
  while IFS= read -r key; do
    case "$key" in
      '') continue ;;
      ADDP_ONLINE_ENV_FILE|ADDP_ONLINE_SECRET_DIR) export -n "$key" || return 1 ;;
      *) unset -v "$key" || return 1 ;;
    esac
  done <<< "$keys"
}

# Only in the selected runtime subshell. Keep values as non-exported shell
# variables until the service exec. Never pass them as command arguments.
addp_prepare_python_environment() {
  export -n POSTGRES_USER POSTGRES_PASSWORD ADDP_DATABASE_RUNTIME_USER ADDP_DATABASE_RUNTIME_PASSWORD \
    ADDP_DATABASE_DEPLOY_USER ADDP_DATABASE_DEPLOY_PASSWORD KNOWLEDGE_DSN ADDP_INFRA_PG_CONFIG_PASSWORD \
    ADDP_DATABASE_BOOTSTRAP_USER ADDP_DATABASE_BOOTSTRAP_PASSWORD PGUSER PGPASSWORD PGPASSFILE MYSQL_PWD MYSQL_ROOT_PASSWORD || return 1
  local key restore_case=0
  if ! shopt -q nocasematch; then
    shopt -s nocasematch
    restore_case=1
  fi
  while IFS= read -r key; do
    if [[ "$key" == *_SERVICE_CLIENT_SECRET ]]; then
      export -n "$key" || return 1
    fi
  done < <(compgen -e)
  if [ "$restore_case" = 1 ]; then shopt -u nocasematch; fi
  if [[ "${ADDP_ONLINE_HOST:-0}" == 1 || "${ADDP_ONLINE_HOSTED:-0}" == 1 ]]; then
    unset ADDP_DEV_ENV_READY
  else
    export ADDP_DEV_ENV_READY=1
  fi
}

# Python editable 安装会改写共享源码目录的元数据；仅安装命令需要串行。
# exec 保持同一 PID，文件描述符随安装进程退出而关闭，失败也不会遗留占用。
addp_with_python_dependency_lock() {
  local project_root="$1"
  shift
  mkdir -p "${project_root}/.dev-state"
  python3 - "${project_root}/.dev-state/python-dependencies.lock" "$@" <<'PY'
import fcntl
import os
import sys

with open(sys.argv[1], "a") as lock:
    fcntl.flock(lock, fcntl.LOCK_EX)
    os.set_inheritable(lock.fileno(), True)
    os.execvp(sys.argv[2], sys.argv[2:])
PY
}

# 输入和实际安装环境共同决定是否可复用；不依赖源码时间戳。
addp_python_dependency_fingerprint() {
  local project_root="$1" runtime_dir="$2"
  shift 2
  "$runtime_dir/venv/bin/python" - "$project_root" "$runtime_dir" "$@" <<'PY'
import hashlib
import importlib.metadata
import json
import os
from pathlib import Path
import shlex
import sys

root, runtime = map(Path, sys.argv[1:3])
editable_projects = sorted({Path(value).resolve() for value in sys.argv[3:]})
files = set()

def collect_requirements(path):
    path = path.resolve()
    if path in files:
        return
    files.add(path)
    for line in path.read_text().replace('\\\n', '').splitlines():
        parts = shlex.split(line, comments=True)
        if not parts:
            continue
        option = parts[0]
        if option in ('-r', '-c', '--requirement', '--constraint'):
            collect_requirements(path.parent / parts[1])
        elif option.startswith(('--requirement=', '--constraint=')):
            collect_requirements(path.parent / option.split('=', 1)[1])
        elif option.startswith(('-r', '-c')):
            collect_requirements(path.parent / option[2:])

collect_requirements(runtime / 'requirements.txt')
for project in editable_projects:
    if not project.is_dir():
        raise NotADirectoryError(project)
    for directory, children, filenames in os.walk(project):
        children[:] = [name for name in children
                       if name not in ('.git', 'venv', '.venv', '__pycache__', '.cache',
                                       '.pytest_cache', '.mypy_cache', '.ruff_cache', 'build', 'dist')
                       and not name.endswith(('.egg-info', '.dist-info'))]
        files.update(Path(directory) / name for name in filenames
                     if not name.endswith(('.pyc', '.pyo')))
inputs = [('python-dependencies-v2', [str(path) for path in editable_projects])]
inputs.extend((str(path), hashlib.sha256(path.read_bytes()).hexdigest())
              for path in sorted(files))

# Missing METADATA yields empty fields on older Python and raises
# MetadataNotFound on newer Python. Keep the entry so loss and repair both
# invalidate the cache, while unrelated read errors still fail preparation.
missing_metadata = getattr(importlib.metadata, 'MetadataNotFound', ())

def package_record(dist):
    try:
        metadata = dist.metadata
        name, version = metadata.get('Name') or '', metadata.get('Version') or ''
        requires = dist.requires or []
    except missing_metadata:
        name, version, requires = '', '', []
    return name, version, str(dist.locate_file('')), requires, dist.read_text('direct_url.json') or ''

packages = sorted(package_record(dist) for dist in importlib.metadata.distributions())
environment = (sys.executable, sys.prefix, sys.base_prefix, sys.version, packages)

def digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True).encode()).hexdigest()

print(digest(inputs) + ':' + digest(environment))
PY
}

addp_python_dependencies_current() {
  local runtime_dir="$1" fingerprint="$2" label="$3"
  local fingerprint_file="$runtime_dir/venv/.addp-dependency-fingerprint"
  if [ -f "$fingerprint_file" ] &&
     [ "$(cat "$fingerprint_file")" = "$fingerprint" ] &&
     "$runtime_dir/venv/bin/python" -m pip check >/dev/null 2>&1; then
    echo "✓ $label Python 依赖未变化，跳过安装"
    return 0
  fi
  return 1
}

# Editable common-python builds use setuptools from pyproject.toml.  Reuse a
# compliant build backend already present in the selected venv so pip does not
# need to create a temporary build environment and fetch setuptools again.
# If the backend is absent or cannot be inspected, keep pip's normal isolated
# build path.  This preserves the existing configured index and TLS policy.
addp_python_build_backend_ready() {
  local python_bin="$1" pyproject="$2/pyproject.toml"
  [ -f "$pyproject" ] || return 1
  "$python_bin" - "$pyproject" <<'PY'
import re
import sys
import tomllib
from importlib.metadata import PackageNotFoundError, version

path = sys.argv[1]
try:
    with open(path, "rb") as stream:
        build_system = tomllib.load(stream).get("build-system", {})
except (OSError, tomllib.TOMLDecodeError):
    raise SystemExit(1)

requirements = build_system.get("requires", [])
if not requirements:
    raise SystemExit(1)

# The repository's editable Python package currently declares only
# setuptools>=61.  Unknown build requirements deliberately fall back to pip's
# isolated mode instead of being guessed or silently ignored.
for requirement in requirements:
    match = re.fullmatch(r"\s*setuptools\s*>=\s*([0-9]+)(?:\.([0-9]+))?.*", requirement, re.I)
    if not match:
        raise SystemExit(1)
    try:
        installed = version("setuptools")
    except PackageNotFoundError:
        raise SystemExit(1)
    installed_match = re.match(r"^(\d+)(?:\.(\d+))?", installed)
    if not installed_match:
        raise SystemExit(1)
    installed_version = tuple(int(value or 0) for value in installed_match.groups())
    required_version = tuple(int(value or 0) for value in match.groups())
    if installed_version < required_version:
        raise SystemExit(1)
raise SystemExit(0)
PY
}

# A requirements file may contain source distributions with a build backend
# different from the editable project.  Applying --no-build-isolation to the
# whole install would make pip import that backend from the runtime venv and
# can fail before the package's own build-system requirements are installed.
# Keep pip isolation whenever a non-editable direct/source requirement is
# present.  Editable-only files retain the existing local-backend fast path.
addp_python_requirements_need_build_isolation() {
  local requirements_file="$1" line stripped
  [ -f "$requirements_file" ] || return 1
  while IFS= read -r line || [ -n "$line" ]; do
    stripped="${line#"${line%%[![:space:]]*}"}"
    case "$stripped" in
      ''|'#'*) continue ;;
      -r\ *|-c\ *|--requirement\ *|--constraint\ *|-e\ *|--editable\ *|--editable=*) continue ;;
    esac
    if [[ "$stripped" == *' @ http://'*
       || "$stripped" == *' @ https://'*
       || "$stripped" == *' @ git+'*
       || "$stripped" == *' @ file:'*
       || "$stripped" == file:*
       || "$stripped" == ../*
       || "$stripped" == ./* ]]; then
      return 0
    fi
  done < "$requirements_file"
  return 1
}

# 仅失效环境进入安装锁；锁内重查，避免等待者重复安装。
addp_install_python_dependencies() {
  local project_root="$1"
  local runtime_dir="$2"
  local label="$3"
  shift 3
  local python_bin="$runtime_dir/venv/bin/python"
  local fingerprint_file="$runtime_dir/venv/.addp-dependency-fingerprint"
  local fingerprint installed_fingerprint temporary
  local pip_args=(-m pip install -r "$runtime_dir/requirements.txt")
  local editable_project
  for editable_project in "$@"; do
    pip_args+=(-e "$editable_project")
  done

  fingerprint=$(addp_python_dependency_fingerprint "$project_root" "$runtime_dir" "$@") || return 1
  addp_python_dependencies_current "$runtime_dir" "$fingerprint" "$label" && return 0
  rm -f "$fingerprint_file" || return 1

  if [ -n "${PIP_INDEX_URL:-}" ]; then
    pip_args+=(-i "$PIP_INDEX_URL")
    if [ -n "${PIP_TRUSTED_HOST:-}" ]; then
      pip_args+=(--trusted-host "$PIP_TRUSTED_HOST")
    fi
  fi

  if addp_python_requirements_need_build_isolation "$runtime_dir/requirements.txt"; then
    echo "ℹ $label requirements 含外部源码包，保留 pip 构建隔离" >&2
  elif [ "$#" -gt 0 ] && addp_python_build_backend_ready "$python_bin" "$1"; then
    pip_args+=(--no-build-isolation)
    echo "复用 $label venv 中已验证的 setuptools 构建后端"
  else
    echo "ℹ $label 未检测到可复用的 setuptools 构建后端，保留 pip 构建隔离" >&2
  fi

  echo "同步 $label Python 依赖..."
  if ! (cd "$runtime_dir" && "$python_bin" "${pip_args[@]}") ||
     ! "$python_bin" -m pip check; then
    echo "✗ $label Python 依赖同步失败" >&2
    return 1
  fi
  installed_fingerprint=$(addp_python_dependency_fingerprint "$project_root" "$runtime_dir" "$@") || return 1
  if [ "${fingerprint%%:*}" != "${installed_fingerprint%%:*}" ]; then
    echo "✗ $label 依赖输入在安装期间变化，请重新执行" >&2
    return 1
  fi
  temporary=$(mktemp "$fingerprint_file.XXXXXX") || return 1
  if ! printf '%s\n' "$installed_fingerprint" > "$temporary" ||
     ! mv -f "$temporary" "$fingerprint_file"; then
    rm -f "$temporary"
    return 1
  fi
  echo "✓ $label Python 依赖同步完成"
}

# 宿主机 Python Runtime 按完整声明检查与同步；后续实参为显式 editable 包目录。
addp_sync_python_dependencies() {
  local project_root="$1" runtime_dir="$2" label="$3" fingerprint
  shift 3
  if [ ! -x "$runtime_dir/venv/bin/python" ]; then
    echo "✗ $label 虚拟环境不存在或不可执行，请先使用 start.sh 创建环境" >&2
    return 1
  fi
  fingerprint=$(addp_python_dependency_fingerprint "$project_root" "$runtime_dir" "$@") || return 1
  addp_python_dependencies_current "$runtime_dir" "$fingerprint" "$label" && return 0
  addp_with_python_dependency_lock "$project_root" bash -c '
    source "$1"
    shift
    addp_install_python_dependencies "$@"
  ' _ "${BASH_SOURCE[0]}" "$project_root" "$runtime_dir" "$label" "$@"
}


# Python Backend 的启动与 OpenAPI 导出共用依赖准备。Knowledge 仅导出文档。
addp_prepare_python_backend() {
  local project_root="$1" module="$2" runtime_dir
  case "$module" in agent|copilot|knowledge) ;; *) echo "✗ 未知 Python Backend: $module" >&2; return 1;; esac
  runtime_dir="$project_root/$module/backend"
  # 环境创建也使用共享安装锁，等待者必须在锁内重查。
  addp_with_python_dependency_lock "$project_root" bash -c '
    set -e
    runtime_dir="$1"; module="$2"
    supported_python() {
      "$1" -c "
import sys
version = sys.version_info[:2]
supported = (3, 11) <= version < (3, 14) if sys.argv[1] == \"copilot\" else version == (3, 12)
sys.exit(not supported)
" "$module"
    }
    if [ ! -x "$runtime_dir/venv/bin/python" ]; then
      for candidate in python3.12 python3.11 python3; do
        if command -v "$candidate" >/dev/null 2>&1 && supported_python "$candidate" >/dev/null 2>&1; then
          bootstrap="$candidate"; break
        fi
      done
      [ -n "$bootstrap" ] || { echo "✗ $module 缺少符合声明的 Python（Agent 和 Knowledge 需要 3.12）" >&2; exit 1; }
      "$bootstrap" -m venv "$runtime_dir/venv"
    fi
    supported_python "$runtime_dir/venv/bin/python" || {
      echo "✗ $module 虚拟环境 Python 版本不符；请停止服务并将旧 venv 移到仓库外备份后重建" >&2; exit 1;
    }
  ' _ "$runtime_dir" "$module" || return 1
  addp_sync_python_dependencies "$project_root" "$runtime_dir" "$module" "$project_root/common-python"
}

addp_process_is_descendant_of() {
  local process_pid="$1"
  local ancestor_pid="$2"
  local current_pid="$process_pid"

  while [ -n "$current_pid" ] && [ "$current_pid" -gt 1 ] 2>/dev/null; do
    if [ "$current_pid" = "$ancestor_pid" ]; then
      return 0
    fi
    current_pid=$(ps -p "$current_pid" -o ppid= 2>/dev/null | tr -d ' ' || true)
  done
  return 1
}

addp_read_lifecycle_lock_field() {
  local field="$1"
  local metadata_file="$2"
  sed -n "s/^${field}=//p" "$metadata_file" 2>/dev/null | head -n 1
}

# PID alone is not a safe owner identity because the operating system may
# reuse it after a process exits.  Keep the process start token when the lock
# is created and compare it before treating an existing owner as live.  An
# empty token means that the platform could not provide the value, so callers
# fail closed instead of deleting a possibly live lock.
addp_lifecycle_process_start_token() {
  local pid="$1"
  ps -p "$pid" -o lstart= 2>/dev/null | sed 's/^[[:space:]]*//;s/[[:space:]]*$//' | head -n 1
}

addp_lifecycle_process_command() {
  local pid="$1"
  ps -p "$pid" -o command= 2>/dev/null | sed 's/^[[:space:]]*//;s/[[:space:]]*$//' | head -n 1
}

addp_lifecycle_pid_is_owned() {
  local pid="$1" entry owner_pid
  [[ "$pid" =~ ^[0-9]+$ ]] || return 1
  if [ "${ADDP_LIFECYCLE_CLEANUP_OWNED_ONLY:-0}" != 1 ]; then
    return 0
  fi
  local manifest="${ADDP_LIFECYCLE_LOCK_DIR:-${ROOT_DIR}/.dev-state/lifecycle.lock}/managed-pids"
  [ -f "$manifest" ] || return 1
  while IFS='|' read -r entry owner_pid; do
    [[ "$owner_pid" =~ ^[0-9]+$ ]] || continue
    if [ "$pid" = "$owner_pid" ] || addp_process_is_descendant_of "$pid" "$owner_pid"; then
      return 0
    fi
  done < "$manifest"
  return 1
}

addp_lifecycle_capture_preexisting_pids() {
  local manifest="${ADDP_LIFECYCLE_LOCK_DIR}/preexisting-pids" pidfile pid
  : > "$manifest" || return 1
  for pidfile in "$ROOT_DIR"/.dev-pids/*.pid; do
    [ -f "$pidfile" ] || continue
    pid=$(cat "$pidfile" 2>/dev/null || true)
    [[ "$pid" =~ ^[0-9]+$ ]] || continue
    printf '%s|%s\n' "${pidfile##*/}" "$pid" >> "$manifest"
  done
  : > "${ADDP_LIFECYCLE_LOCK_DIR}/managed-pids"
}

addp_lifecycle_record_new_pids() {
  local preexisting="${ADDP_LIFECYCLE_LOCK_DIR}/preexisting-pids"
  local managed="${ADDP_LIFECYCLE_LOCK_DIR}/managed-pids"
  [ -f "$preexisting" ] || return 0
  local pidfile pid name old_pid
  for pidfile in "$ROOT_DIR"/.dev-pids/*.pid; do
    [ -f "$pidfile" ] || continue
    name="${pidfile##*/}"
    pid=$(cat "$pidfile" 2>/dev/null || true)
    [[ "$pid" =~ ^[0-9]+$ ]] || continue
    old_pid=$(sed -n "s/^${name//./\.}|//p" "$preexisting" | head -n 1)
    [ "$pid" = "$old_pid" ] && continue
    grep -Fqx -- "$name|$pid" "$managed" 2>/dev/null || printf '%s|%s\n' "$name" "$pid" >> "$managed"
  done
}

addp_keepalive_request_root() {
  printf '%s\n' "${ADDP_LIFECYCLE_STATE_DIR:-${ROOT_DIR}/.dev-state}/lifecycle-requests"
}

addp_delegate_keepalive_operation() {
  local operation="$1"
  shift || true
  ADDP_LIFECYCLE_DELEGATED=0
  ADDP_LIFECYCLE_DELEGATED_RESULT=1

  # The keepalive owner processes requests itself.  Without this guard, the
  # worker would enqueue the same request recursively instead of inheriting
  # the owner's lock.
  [ "${ADDP_LIFECYCLE_REQUEST_PROCESSING:-0}" = 1 ] && return 1
  case "$operation" in
    start|restart|stop) ;;
    *) return 1 ;;
  esac

  local lock_dir="${ROOT_DIR}/.dev-state/lifecycle.lock"
  local metadata_file="$lock_dir/owner"
  [ -d "$lock_dir" ] && [ -f "$metadata_file" ] || return 1
  [ "$(addp_read_lifecycle_lock_field operation "$metadata_file")" = keepalive ] || return 1

  local owner_pid owner_start_token current_start_token
  owner_pid=$(addp_read_lifecycle_lock_field pid "$metadata_file")
  [ -n "$owner_pid" ] && ps -p "$owner_pid" >/dev/null 2>&1 || return 1
  owner_start_token=$(addp_read_lifecycle_lock_field pid_start "$metadata_file")
  [ -n "$owner_start_token" ] || return 1
  current_start_token=$(addp_lifecycle_process_start_token "$owner_pid")
  [ -n "$current_start_token" ] && [ "$current_start_token" = "$owner_start_token" ] || return 1
  if [ "$owner_pid" = "${ADDP_LIFECYCLE_OWNER_PID:-}" ] &&
     addp_process_is_descendant_of "$$" "$owner_pid"; then
    return 1
  fi

  local request_root request_dir request_id arg
  request_root=$(addp_keepalive_request_root)
  mkdir -p "$request_root" || return 1
  request_id="${$}-$(date +%s)-${RANDOM}"
  request_dir="$request_root/$request_id"
  mkdir "$request_dir" || return 1
  {
    printf '%s\n' "$operation"
  } > "$request_dir/operation"
  : > "$request_dir/args"
  for arg in "$@"; do
    printf '%s\n' "$arg" >> "$request_dir/args"
  done
  printf '%s\n' "$owner_pid:$owner_start_token" > "$request_dir/owner"
  : > "$request_dir/pending"

  ADDP_LIFECYCLE_DELEGATED=1
  echo "⏳ 当前 keepalive 正在运行，已排队执行 ${operation} $*"
  while [ ! -f "$request_dir/result" ]; do
    if ! ps -p "$owner_pid" >/dev/null 2>&1; then
      echo "✗ keepalive 在处理请求前已退出" >&2
      ADDP_LIFECYCLE_DELEGATED_RESULT=1
      return 0
    fi
    sleep 0.2
  done

  if [ -s "$request_dir/stdout" ]; then cat "$request_dir/stdout"; fi
  if [ -s "$request_dir/stderr" ]; then cat "$request_dir/stderr" >&2; fi
  ADDP_LIFECYCLE_DELEGATED_RESULT=$(cat "$request_dir/result" 2>/dev/null || printf '1')
  return 0
}

addp_process_keepalive_requests() {
  local request_root request_dir operation arg exit_code
  local request_args=()
  request_root=$(addp_keepalive_request_root)
  [ -d "$request_root" ] || return 0
  for request_dir in "$request_root"/*; do
    [ -d "$request_dir" ] || continue
    [ -f "$request_dir/pending" ] || continue
    rm -f "$request_dir/pending"
    # A request queued during a full stop must not be replayed by the next owner.
    if [ "$(cat "$request_dir/owner" 2>/dev/null || true)" != "$$:$(addp_lifecycle_process_start_token "$$")" ]; then
      echo '原 keepalive 已退出，未执行旧请求' > "$request_dir/stderr"
      printf '1\n' > "$request_dir/result"
      continue
    fi
    operation=$(cat "$request_dir/operation" 2>/dev/null || true)
    case "$operation" in
      start|restart|stop) ;;
      *) printf '2\n' > "$request_dir/result"; continue ;;
    esac
    : > "$request_dir/stdout"
    : > "$request_dir/stderr"
    request_args=()
    while IFS= read -r arg; do
      request_args+=("$arg")
    done < "$request_dir/args"
    set +e
    ADDP_LIFECYCLE_REQUEST_PROCESSING=1 "$ROOT_DIR/scripts/dev/$operation.sh" ${request_args[@]+"${request_args[@]}"} >"$request_dir/stdout" 2>"$request_dir/stderr"
    exit_code=$?
    set -e
    printf '%s\n' "$exit_code" > "$request_dir/result"
    [ "$exit_code" -eq 0 ] || continue
    if [ "$operation" = stop ]; then
      if [ "${#request_args[@]}" -eq 0 ] || [[ "${request_args[*]}" == -all ]]; then
        ADDP_KEEPALIVE_STOP_REQUESTED=1
        return 0
      fi
      for arg in "${request_args[@]}"; do
        ADDP_STOPPED_FRONTENDS="${ADDP_STOPPED_FRONTENDS:-} ${arg#-}"
      done
    elif [[ "${request_args[0]:-}" == --frontend ]]; then
      local remaining=''
      for arg in ${ADDP_STOPPED_FRONTENDS:-}; do
        [[ "$arg" == "${request_args[1]}" ]] || remaining="$remaining $arg"
      done
      ADDP_STOPPED_FRONTENDS="$remaining"
    elif [[ "${request_args[0]:-}" != --retire-frontend && "${request_args[0]:-}" != --backend ]]; then
      # Normal start/restart enables the full Console manifest.
      ADDP_STOPPED_FRONTENDS=''
    fi
  done
}

addp_quarantine_stale_lifecycle_lock() {
  local lock_dir="$1" state_dir="$2" reason="$3" stamp stale_dir
  stamp="$(date -u '+%Y%m%dT%H%M%SZ')-${$}-${RANDOM}"
  stale_dir="$state_dir/lifecycle-stale/$stamp"
  mkdir -p "${stale_dir%/*}" || return 1
  if mv "$lock_dir" "$stale_dir" 2>/dev/null; then
    printf '%s\n' "$reason" > "$stale_dir/quarantined_reason"
    echo "⚠️ 已将失效生命周期锁隔离到 ${stale_dir}，不会停止现有进程" >&2
    return 0
  fi
  return 1
}

addp_acquire_lifecycle_lock() {
  local operation="$1"
  shift || true

  ADDP_LIFECYCLE_STATE_DIR="${ROOT_DIR}/.dev-state"
  ADDP_LIFECYCLE_LOCK_DIR="${ADDP_LIFECYCLE_STATE_DIR}/lifecycle.lock"
  ADDP_LIFECYCLE_LOCK_METADATA="${ADDP_LIFECYCLE_LOCK_DIR}/owner"
  mkdir -p "$ADDP_LIFECYCLE_STATE_DIR"

  if [ -n "${ADDP_LIFECYCLE_OWNER_PID:-}" ] && [ -d "$ADDP_LIFECYCLE_LOCK_DIR" ]; then
    local recorded_owner
    recorded_owner=$(addp_read_lifecycle_lock_field pid "$ADDP_LIFECYCLE_LOCK_METADATA")
    if [ "$recorded_owner" = "$ADDP_LIFECYCLE_OWNER_PID" ] &&
      addp_process_is_descendant_of "$$" "$ADDP_LIFECYCLE_OWNER_PID"; then
      if [ "$$" = "$ADDP_LIFECYCLE_OWNER_PID" ]; then
        ADDP_LIFECYCLE_LOCK_INHERITED=0
        trap addp_release_lifecycle_lock EXIT
        trap 'exit 130' INT
        trap 'exit 143' TERM
      else
        ADDP_LIFECYCLE_LOCK_INHERITED=1
      fi
      export ADDP_LIFECYCLE_OWNER_PID ADDP_LIFECYCLE_LOCK_DIR ADDP_LIFECYCLE_LOCK_INHERITED
      return 0
    fi
    echo "❌ 无效的开发环境生命周期锁继承，已拒绝执行 ${operation}" >&2
    return 1
  fi

  if ! mkdir "$ADDP_LIFECYCLE_LOCK_DIR" 2>/dev/null; then
    local holder_pid holder_operation holder_args holder_started holder_command holder_workspace holder_start_token current_start_token
    if [ ! -s "$ADDP_LIFECYCLE_LOCK_METADATA" ]; then
      echo "❌ 生命周期锁身份尚未写入，拒绝执行 ${operation}" >&2
      return 1
    fi
    holder_pid=$(addp_read_lifecycle_lock_field pid "$ADDP_LIFECYCLE_LOCK_METADATA")
    holder_operation=$(addp_read_lifecycle_lock_field operation "$ADDP_LIFECYCLE_LOCK_METADATA")
    holder_args=$(addp_read_lifecycle_lock_field args "$ADDP_LIFECYCLE_LOCK_METADATA")
    holder_started=$(addp_read_lifecycle_lock_field started_at "$ADDP_LIFECYCLE_LOCK_METADATA")
    holder_command=$(addp_read_lifecycle_lock_field command "$ADDP_LIFECYCLE_LOCK_METADATA")
    holder_workspace=$(addp_read_lifecycle_lock_field workspace "$ADDP_LIFECYCLE_LOCK_METADATA")
    holder_start_token=$(addp_read_lifecycle_lock_field pid_start "$ADDP_LIFECYCLE_LOCK_METADATA")

    if ! [[ "$holder_pid" =~ ^[1-9][0-9]*$ ]]; then
      echo "❌ 生命周期锁 PID 无效，拒绝执行 ${operation}" >&2
      return 1
    fi
    if ! kill -0 "$holder_pid" 2>/dev/null && ! ps -p "$holder_pid" >/dev/null 2>&1; then
      addp_quarantine_stale_lifecycle_lock "$ADDP_LIFECYCLE_LOCK_DIR" "$ADDP_LIFECYCLE_STATE_DIR" \
        "owner_pid=${holder_pid:-unknown}; owner process is absent" || {
          echo "❌ 检测到失效的开发环境生命周期锁，但无法原子隔离：${ADDP_LIFECYCLE_LOCK_DIR}" >&2
          return 1
        }
      mkdir "$ADDP_LIFECYCLE_LOCK_DIR" 2>/dev/null || {
        echo "❌ 生命周期锁在失效锁隔离后被其他操作占用，请稍后重试 ${operation}" >&2
        return 1
      }
    else
      if [ -z "$holder_start_token" ]; then
        echo "❌ 生命周期锁缺少 PID 启动身份，拒绝执行 ${operation} 以避免误杀存活服务。" >&2
        return 1
      fi
      current_start_token=$(addp_lifecycle_process_start_token "$holder_pid" || true)
      if [ -z "$current_start_token" ] || [ "$current_start_token" != "$holder_start_token" ]; then
        echo "❌ 生命周期锁 PID 已被复用或启动身份无法确认，保留存活进程 ${holder_pid} 和锁，拒绝执行 ${operation}" >&2
        return 1
      fi

      echo "❌ ADDP 开发环境正在执行生命周期操作，拒绝并行执行 ${operation}" >&2
      echo "   当前操作: ${holder_operation:-unknown} ${holder_args:-}" >&2
      echo "   持有进程: ${holder_pid:-unknown}" >&2
      echo "   开始时间: ${holder_started:-unknown}" >&2
      echo "   持有命令: ${holder_command:-unknown}" >&2
      echo "   工作树: ${holder_workspace:-unknown}" >&2
      return 1
    fi
  fi

  ADDP_LIFECYCLE_OWNER_PID="$$"
  ADDP_LIFECYCLE_LOCK_INHERITED=0
  export ADDP_LIFECYCLE_OWNER_PID ADDP_LIFECYCLE_LOCK_DIR ADDP_LIFECYCLE_LOCK_INHERITED
  {
    printf 'pid=%s\n' "$$"
    printf 'operation=%s\n' "$operation"
    printf 'args=%s\n' "$*"
    printf 'started_at=%s\n' "$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
    printf 'pid_start=%s\n' "$(addp_lifecycle_process_start_token "$$")"
    printf 'command=%s\n' "$(addp_lifecycle_process_command "$$")"
    printf 'workspace=%s\n' "$ROOT_DIR"
  } > "$ADDP_LIFECYCLE_LOCK_METADATA"
  addp_lifecycle_capture_preexisting_pids || {
    rm -rf "$ADDP_LIFECYCLE_LOCK_DIR"
    return 1
  }

  trap addp_release_lifecycle_lock EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
}

addp_release_lifecycle_lock() {
  local exit_code=$?
  trap - EXIT INT TERM
  addp_lifecycle_record_new_pids || true
  if [ "${ADDP_LIFECYCLE_LOCK_INHERITED:-1}" = "0" ] &&
    [ "${ADDP_LIFECYCLE_OWNER_PID:-}" = "$$" ] &&
    [ -d "${ADDP_LIFECYCLE_LOCK_DIR:-}" ]; then
    rm -rf "$ADDP_LIFECYCLE_LOCK_DIR"
  fi
  return "$exit_code"
}

# Internal stop/start argument. The parent restart has already acquired the
# lifecycle lock and checked the candidate against the running database.
addp_validate_backend_reload() {
  [[ $# == 2 && "$1" == --backend-only && ( "$2" == -system || "$2" == -asset ) &&
     "${ADDP_ONLINE_HOST:-0}" != 1 && "${ADDP_ONLINE_HOSTED:-0}" != 1 &&
     -n "${ADDP_LIFECYCLE_OWNER_PID:-}" &&
     "$(addp_read_lifecycle_lock_field pid "$ROOT_DIR/.dev-state/lifecycle.lock/owner")" == "$ADDP_LIFECYCLE_OWNER_PID" ]] &&
    addp_process_is_descendant_of "$$" "$ADDP_LIFECYCLE_OWNER_PID"
}
