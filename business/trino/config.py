"""Local Business Trino configuration and pinned HTTPS readiness."""
import hashlib
from http.client import HTTPSConnection, HTTPException
import json
import os
from pathlib import Path
import re
import ssl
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


def main():
    try:
        deployment = read_deployment(Path(os.environ.get("TRINO_CONFIG_DIR", "")))
    except (ValueError, OSError, TypeError) as error:
        print(f"Trino 配置校验失败（{error}）", file=sys.stderr)
        return 2
    action = sys.argv[1]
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
