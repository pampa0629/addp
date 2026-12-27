#!/usr/bin/env bash
# Validate the effective production Compose port boundary before containers start.
set -euo pipefail

mode="${1:-}"
shift || true
case "$mode" in
  --platform|--infra) ;;
  *) echo "Usage: $0 --platform|--infra -f compose.yml [...]" >&2; exit 2 ;;
esac

env_value() {
  local key="$1" value
  if [[ -n "${!key+x}" ]]; then
    printf '%s' "${!key}"
    return
  fi
  value=$(sed -n "s/^${key}=//p" .env 2>/dev/null | tail -n 1 || true)
  printf '%s' "$value"
}

if [[ "$(env_value ENV)" != production ]]; then
  exit 0
fi

if [[ "$mode" == --platform ]]; then
  public_origin="$(env_value ADDP_PUBLIC_ORIGIN)"
  if [[ -n "$public_origin" ]]; then
    python3 - "$public_origin" <<'PY'
import ipaddress
import sys
from urllib.parse import urlsplit

value = sys.argv[1]
parsed = urlsplit(value)
if parsed.scheme not in {"http", "https"} or not parsed.hostname or parsed.username or parsed.password or parsed.path not in {"", "/"} or parsed.query or parsed.fragment:
    raise SystemExit("✗ ADDP_PUBLIC_ORIGIN 必须是没有路径、查询参数和凭据的 HTTP(S) origin")
if parsed.scheme == "https":
    raise SystemExit(0)
try:
    address = ipaddress.ip_address(parsed.hostname)
    local_or_private = address.is_loopback or address.is_private
except ValueError:
    local_or_private = parsed.hostname in {"localhost", "localhost."} or parsed.hostname.endswith(".local")
if not local_or_private:
    raise SystemExit("✗ 生产 ADDP_PUBLIC_ORIGIN 对公网域名必须使用 HTTPS")
PY
  fi
fi

if ! command -v docker >/dev/null 2>&1 || ! docker compose version >/dev/null 2>&1; then
  echo "✗ 生产安全预检需要可用的 docker compose" >&2
  exit 1
fi

config_json=$(docker compose "$@" config --format json) || {
  echo "✗ 无法解析生产 Compose 配置，已阻止启动" >&2
  exit 1
}
config_file=$(mktemp "${TMPDIR:-/tmp}/addp-security-preflight.XXXXXX")
trap 'rm -f "$config_file"' EXIT
printf '%s' "$config_json" > "$config_file"

python3 - "$mode" "$config_file" <<'PY'
import json
import sys

mode = sys.argv[1]
try:
    with open(sys.argv[2], encoding="utf-8") as stream:
        document = json.load(stream)
except json.JSONDecodeError as exc:
    raise SystemExit(f"✗ Compose 配置不是有效 JSON: {exc}")

services = document.get("services") or {}
if not services:
    raise SystemExit("✗ Compose 配置没有服务，已阻止启动")

def host_ip(port):
    if isinstance(port, dict):
        return str(port.get("host_ip") or "")
    return ""

def target_port(port):
    if isinstance(port, dict):
        return int(port.get("target") or 0)
    return 0

if mode == "--infra":
    violations = []
    for service, definition in services.items():
        for port in definition.get("ports") or []:
            host = host_ip(port)
            if host not in {"127.0.0.1", "::1"}:
                violations.append(f"{service}:{host or '<unspecified>'}->{target_port(port)}")
    if violations:
        raise SystemExit("✗ 生产 Infra 端口必须只绑定回环地址: " + ", ".join(violations))
else:
    violations = []
    for service, definition in services.items():
        ports = definition.get("ports") or []
        if service != "nginx" and ports:
            violations.append(f"{service} 发布了 {len(ports)} 个宿主端口")
        if service == "nginx":
            for port in ports:
                target = target_port(port)
                host = host_ip(port)
                if target == 8046 and host not in {"127.0.0.1", "::1"}:
                    violations.append(f"nginx:{host or '<unspecified>'}->8046 必须只绑定回环地址")
                if target not in {80, 8046}:
                    violations.append(f"nginx 发布了未批准的容器端口 {target}")
    if violations:
        raise SystemExit("✗ 生产平台端口边界不符合要求: " + ", ".join(violations))
PY

echo "✓ 生产 ${mode#--} Compose 端口边界预检通过"
