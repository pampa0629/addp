#!/usr/bin/env bash
# 在所选运行时的独立子 shell 中调用，端口与 System 地址由 start.sh 解析。
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/gdal-env.sh"

addp_prepare_ai_workflow() {
  local runtime_dir="$ROOT_DIR/engines/ai-workflow" python_bin
  python_bin="$runtime_dir/venv/bin/python"
  addp_gdal_native_environment || return 1
  if [ ! -x "$python_bin" ]; then
    command -v python3.12 >/dev/null || { echo '✗ AI Workflow 需要 Python 3.12' >&2; return 1; }
    python3.12 -m venv "$runtime_dir/venv" || return 1
  fi
  "$python_bin" -c 'import sys; from pathlib import Path; sys.exit(0 if sys.version_info[:2] == (3, 12) and "include-system-site-packages = false" in Path(sys.prefix, "pyvenv.cfg").read_text() else 1)' || {
    echo '✗ AI Workflow 需要独立的 Python 3.12 环境，请备份并移走旧 venv 后重试' >&2
    return 1
  }
  addp_sync_python_dependencies "$ROOT_DIR" "$runtime_dir" 'AI Workflow' "$ROOT_DIR/common-python" || return 1
  addp_prepare_gdal_binding "$python_bin" 'AI Workflow' || return 1
  (cd "$runtime_dir" && "$python_bin" - <<'PY'
import api_server, runtime_server
from osgeo import gdal, gdal_array, osr
gdal.UseExceptions()
osr.UseExceptions()
for driver in ("GTiff", "VRT"):
    if not gdal.GetDriverByName(driver):
        raise RuntimeError("缺少 " + driver)
if osr.SpatialReference().ImportFromEPSG(4326) != 0:
    raise RuntimeError("PROJ 坐标系解析失败")
PY
  )
}

addp_ai_workflow_healthy() {
  curl --noproxy '*' --max-time 2 -fsS "http://127.0.0.1:$AI_WORKFLOW_PORT/health" |
    python3 -c 'import json,sys; h=json.load(sys.stdin); sys.exit(0 if h.get("service")=="ai-workflow-engine" and h.get("status")=="healthy" else 1)'
}

addp_start_ai_workflow() {
  local pidfile="$ROOT_DIR/.dev-pids/ai-workflow-engine.pid" pid attempt
  unset PYTHONHOME PYTHONPATH RUNTIME_PUBLIC_PORT GUNICORN_CMD_ARGS
  export PYTHONNOUSERSITE=1
  if addp_dev_owned_listener ai-workflow-engine "$AI_WORKFLOW_PORT"; then
    addp_ai_workflow_healthy || { echo '✗ 当前工作区的 AI Workflow 健康检查失败' >&2; return 1; }
    echo '✓ 复用当前工作区的 AI Workflow'
    return 0
  fi
  if [ -f "$pidfile" ]; then
    pid=$(cat "$pidfile") || return 1
    if [[ "$pid" =~ ^[0-9]+$ ]] && kill -0 "$pid" 2>/dev/null; then
      echo '✗ AI Workflow 进程仍在运行，请先停止再准备依赖' >&2
      return 1
    fi
  fi
  if addp_dev_port_busy "$AI_WORKFLOW_PORT"; then
    echo '✗ AI Workflow 端口已被占用' >&2
    return 1
  fi
  addp_prepare_ai_workflow || return 1
  mkdir -p "$ROOT_DIR/.dev-pids" "$ROOT_DIR/logs" || return 1
  if addp_dev_port_busy "$AI_WORKFLOW_PORT"; then
    echo '✗ AI Workflow 依赖准备期间端口被占用' >&2
    return 1
  fi
  (
    cd "$ROOT_DIR/engines/ai-workflow" || exit 1
    export PORT="$AI_WORKFLOW_PORT" WORKFLOW_BIND_HOST=127.0.0.1 RUNTIME_HOST=localhost
    export SYSTEM_URL AI_WORKFLOW_SERVICE_CLIENT_SECRET
    exec "$PWD/venv/bin/python" runtime_server.py
  ) > "$ROOT_DIR/logs/ai-workflow-engine.log" 2>&1 &
  pid=$!
  if printf '%s\n' "$pid" > "$pidfile"; then
    for attempt in $(seq 1 "${MAX_WAIT:-60}"); do
      kill -0 "$pid" 2>/dev/null || break
      if addp_dev_owned_listener ai-workflow-engine "$AI_WORKFLOW_PORT" &&
         addp_ai_workflow_healthy && kill -0 "$pid" 2>/dev/null; then
        echo "✓ AI Workflow 本地就绪 (PID $pid)"
        return 0
      fi
      sleep 1
    done
  fi
  echo '✗ AI Workflow 未就绪，请查看 logs/ai-workflow-engine.log' >&2
  kill -TERM "$pid" 2>/dev/null || true
  for attempt in {1..5}; do kill -0 "$pid" 2>/dev/null || break; sleep 1; done
  if kill -0 "$pid" 2>/dev/null; then kill -KILL "$pid" 2>/dev/null || true; fi
  wait "$pid" 2>/dev/null || true
  rm -f "$pidfile"
  return 1
}
