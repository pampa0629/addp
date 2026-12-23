"""Local Business Trino configuration and pinned HTTPS readiness."""
import argparse
import asyncio
import csv
import hashlib
from http.client import HTTPSConnection, HTTPException
import io
import json
import os
from pathlib import Path
import re
import ssl
import subprocess
import sys
from urllib.parse import urlsplit


def read_deployment(directory):
    if not directory.is_absolute() or not directory.is_dir() or directory.stat().st_mode & 0o077:
        raise ValueError("TRINO_CONFIG_DIR 必须是绝对路径的 0700 私有目录")
    for name in ("coordinator.json", "sources.json", "config.properties", "access-control.properties",
                 "readonly.properties", "coordinator.p12", "client-ca.crt"):
        if not (directory / name).is_file():
            raise ValueError(f"Trino 配置缺少 {name}")
    if not (directory / "catalog").is_dir():
        raise ValueError("Trino 配置缺少 catalog 目录")
    manifest = json.loads((directory / "sources.json").read_bytes())
    if not isinstance(manifest, list) or not manifest:
        raise ValueError("Trino 来源清单必须是非空数组")
    approval = json.loads((directory / "coordinator.json").read_bytes())
    if not isinstance(approval, dict) or set(approval) != {"endpoint", "certificate_sha256"}:
        raise ValueError("Trino 协调器批准格式无效")
    endpoint = approval["endpoint"]
    fingerprint = approval["certificate_sha256"]
    if not isinstance(endpoint, str) or not re.fullmatch(r"https://(?:127\.0\.0\.1|localhost):[1-9][0-9]{0,4}", endpoint):
        raise ValueError("Trino endpoint 须使用回环 HTTPS 地址和显式端口")
    parsed = urlsplit(endpoint)
    if parsed.port < 1024:
        raise ValueError("Trino 端口须在 1024 至 65535 之间")
    if not isinstance(fingerprint, str) or not re.fullmatch(r"[0-9a-fA-F]{64}", fingerprint):
        raise ValueError("Trino 叶证书指纹须是 DER SHA-256")
    roots = ssl.create_default_context(cafile=directory / "client-ca.crt")
    return parsed.hostname, parsed.port, fingerprint.lower(), roots


def probe(deployment):
    host, port, fingerprint, roots = deployment
    conn = HTTPSConnection(host, port, context=roots, timeout=2)
    try:
        conn.connect()
        if hashlib.sha256(conn.sock.getpeercert(binary_form=True)).hexdigest() != fingerprint:
            raise ValueError("Trino 实际叶证书与部署批准不一致")
        conn.request("GET", "/v1/info")
        response = conn.getresponse()
        if response.status != 200:
            return False
        info = json.loads(response.read(65536))
        return (isinstance(info, dict) and info.get("nodeVersion") == {"version": "484"}
                and info.get("coordinator") is True and info.get("starting") is False)
    finally:
        conn.close()


class PreflightError(Exception):
    """A diagnostic safe to display without connection configuration or credentials."""


def check_catalogs(directory, image="addp/business-trino:484"):
    # Use the same Java parser and validation as the launcher. Source-file mode
    # also allows checking a checkout against the already built local image.
    command = ["docker", "run", "--rm", "--pull", "never", "--network", "none",
               "--read-only", "--entrypoint", "java"]
    for path, destination in (
        (directory / "catalog", "/etc/trino/catalog"),
        (directory / "sources.json", "/etc/addp-trino/sources.json"),
        (Path(__file__).resolve().with_name("StaticCatalogDeployment.java"), "/preflight/StaticCatalogDeployment.java"),
    ):
        mount = io.StringIO()
        csv.writer(mount, lineterminator="\n").writerow(
            ["type=bind", f"source={path}", f"target={destination}", "readonly"]
        )
        command.extend(["--mount", mount.getvalue().removesuffix("\n")])
    command.extend([image, "--class-path", "/usr/lib/trino/lib/*",
                    "/preflight/StaticCatalogDeployment.java", "--check-sources"])
    try:
        result = subprocess.run(command, capture_output=True, text=True, timeout=30, check=False)
    except (OSError, subprocess.TimeoutExpired):
        raise PreflightError("Trino JDBC 配置检查无法运行，请核对本机 Docker 和镜像") from None
    if result.returncode == 0:
        return
    match = re.fullmatch(r"([a-z][a-z0-9_]*): (catalog endpoint differs from registered source|unverified connector configuration)",
                         result.stderr.strip())
    if match:
        reason = "JDBC 目标与批准来源不一致" if match[2].startswith("catalog endpoint") else "JDBC 连接器或专用账号与批准来源不一致"
        raise PreflightError(f"{match[1]}：{reason}")
    raise PreflightError("Trino JDBC 配置无法核对，请检查私有配置目录及本机 Business Trino 镜像")


async def compare_registration(directory, approval_root, host, port, tenant_id, engine_id, client):
    target = await client.get_engine(engine_id)
    connection = target.get("connection_info", {})
    if (target.get("id") != engine_id or target.get("engine_type") != "trino"
            or target.get("lifecycle_state") != "active"
            or (str(connection.get("host", "")).casefold(), connection.get("port"), connection.get("protocol"))
            != (host.casefold(), port, "https")):
        raise PreflightError("Trino 当前登记的类型、状态或 HTTPS 地址与部署批准不一致")
    version = target.get("version")
    if type(version) is not int or version <= 0:
        raise PreflightError("Trino 当前登记缺少有效版本")
    connection_version = target.get("connection_version")
    if type(connection_version) is not int or not 0 < connection_version <= version:
        raise PreflightError("Trino 当前登记缺少有效连接版本")
    approval = approval_root / "coordinators" / str(tenant_id) / str(engine_id) / str(connection_version)
    if not approval.is_dir():
        raise PreflightError(f"找不到当前 Trino 连接版本的部署批准（引擎 {engine_id}，连接版本 {connection_version}）")
    manifest = (directory / "sources.json").read_bytes()
    if (approval / "sources.json").read_bytes() != manifest:
        raise PreflightError("Business 和 Develop 的 Trino 来源清单字节不一致")
    if json.loads((approval / "coordinator.json").read_bytes()) != json.loads((directory / "coordinator.json").read_bytes()):
        raise PreflightError("Business 和 Develop 的 Trino 协调器批准不一致")

    check_catalogs(directory)
    sources = json.loads(manifest)
    problems = []

    async def compare(source, original_id=None):
        source_id = source["engine_id"]
        label = f"{source['catalog']}（来源引擎 {source_id}）"
        registered = await client.get_engine(source_id)
        identity = registered.get("connection_info") or {}
        kind = registered.get("engine_type")
        registered_port = int(identity.get("port") or {"postgresql": 5432, "mysql": 3306, "clickhouse": 9000, "starrocks": 9030, "doris": 9030}.get(kind, 0))
        if (registered.get("id") != source_id or registered.get("lifecycle_state") != "active"
                or registered.get("doris_source_id") != original_id
                or kind != source["engine_type"]
                or str(identity.get("host", "")).casefold() != source["host"].casefold()
                or registered_port != source["port"]
                or any(identity.get(key) != source[key] for key in ("database", "user"))):
            problems.append(f"{label}：当前登记的连接身份与批准来源不一致")
        else:
            current = registered.get("connection_version")
            if type(current) is not int or current <= 0:
                problems.append(f"{label}：当前登记缺少有效连接版本")
            elif current != source["version"]:
                problems.append(f"{label}：来源绑定过期，批准版本 {source['version']}，当前连接版本 {current}")

    for source in sources:
        await compare(source)
        if source["engine_type"] == "doris":
            await compare(dict(source["replica"], catalog=source["catalog"], database=source["database"],
                               engine_type="doris"), source["engine_id"])
    if problems:
        raise PreflightError("\n".join(problems))
    return len(sources)


async def preflight(directory, deployment, arguments):
    try:
        from addp_common.auth import resolve_authorization_context
        from addp_common.client.system import SystemClient
        from addp_common.oauth import OAuthLoginError, refresh_access_token
        import httpx
    except ImportError:
        raise PreflightError("请使用装有 ADDP CLI 的 Python 环境") from None

    base_url = os.environ.get("ADDP_BASE_URL", "http://localhost:8000")
    try:
        token = await refresh_access_token(base_url)
        actor = await resolve_authorization_context(base_url, token)
        if actor.principal_type != "user" or actor.context_type != "tenant" or not actor.tenant_id:
            raise PreflightError("请使用当前租户的 ADDP CLI 用户会话")
        async with SystemClient(base_url=base_url, user_token=token, timeout=10) as client:
            host, port, _, _ = deployment
            return await compare_registration(directory, arguments.approval_root, host, port,
                                              actor.tenant_id, arguments.engine_id, client)
    except OAuthLoginError:
        raise PreflightError("ADDP CLI 登录不可用，请登录后重试") from None
    except httpx.HTTPStatusError as error:
        raise PreflightError(f"无法核对 System 登记（HTTP {error.response.status_code}）") from None
    except httpx.HTTPError:
        raise PreflightError("无法连接 System 登记接口") from None
    except OSError:
        raise PreflightError("无法读取对应当前 Trino 连接版本的 Develop 批准文件") from None
    except (ValueError, TypeError, KeyError, AttributeError):
        raise PreflightError("Trino 来源清单或 System 登记格式无效") from None


def main():
    action = sys.argv[1]
    directory = Path(os.environ.get("TRINO_CONFIG_DIR", ""))
    if action == "preflight":
        parser = argparse.ArgumentParser(prog="trino.sh check", description="只读核对 Trino 来源绑定")
        parser.add_argument("--engine-id", type=int, required=True)
        parser.add_argument("--approval-root", type=Path, required=True)
        arguments = parser.parse_args(sys.argv[2:])
        if arguments.engine_id <= 0 or not arguments.approval_root.is_absolute():
            parser.error("引擎 ID 须为正整数，批准目录须为绝对路径")
    try:
        deployment = read_deployment(directory)
    except (ValueError, OSError, TypeError) as error:
        print(f"Trino 配置校验失败（{error}）", file=sys.stderr)
        return 2
    if action == "preflight":
        try:
            count = asyncio.run(preflight(directory, deployment, arguments))
        except PreflightError as error:
            print(str(error), file=sys.stderr)
            return 2
        print(f"Trino 来源绑定预检通过，共核对 {count} 个 catalog。")
        return 0
    if action == "check":
        print(deployment[1])
        return 0
    if action == "probe":
        try:
            return 0 if probe(deployment) else 1
        except ssl.SSLCertVerificationError:
            print("Trino HTTPS 证书或主机名验证失败", file=sys.stderr)
            return 2
        except ValueError as error:
            print(f"Trino 就绪校验失败（{error}）", file=sys.stderr)
            return 2
        except (OSError, HTTPException):
            return 1
    return 2


if __name__ == "__main__":
    sys.exit(main())
