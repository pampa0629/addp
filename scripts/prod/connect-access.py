#!/usr/bin/env python3
"""Prepare a deployment's local Connect transport and CDC signing identities."""
import json
import os
import secrets
import shutil
import subprocess
import tempfile
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
FILES = {
    "server/keystore.p12", "server/store-password", "server/users.properties",
    "server/login.conf", "server/health.netrc", "server/ca.pem", "server/cdc-source-public.pem",
    "transfer/password", "transfer/ca.pem", "operator/password", "operator/ca.pem", "operator/netrc",
    "system/cdc-source-private.pem",
}


def openssl(stage, *args, env=None):
    subprocess.run(["openssl", *args], cwd=stage, env=env, stdout=subprocess.DEVNULL,
                   stderr=subprocess.PIPE, check=True)


def prepare(destination):
    if destination.exists():
        if not all((destination / name).is_file() for name in FILES):
            raise ValueError("Connect security material is incomplete; restore the original deployment directory")
        return
    destination.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix=".prepare-connect-", dir=destination.parent) as temporary:
        stage = Path(temporary) / "state"
        stage.mkdir(mode=0o700)
        for principal in ("server", "transfer", "operator", "system"):
            (stage / principal).mkdir(mode=0o755)

        openssl(stage, "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "825",
                "-subj", "/CN=ADDP Connect", "-addext",
                "subjectAltName=DNS:kafka-connect,DNS:kafka-connect-2,DNS:localhost,IP:127.0.0.1",
                "-keyout", "tls.key", "-out", "server/ca.pem")
        password = secrets.token_hex(32)
        openssl(stage, "pkcs12", "-export", "-in", "server/ca.pem", "-inkey", "tls.key",
                "-out", "server/keystore.p12", "-passout", "env:ADDP_CONNECT_STORE_OUTPUT_PASSWORD",
                env={**os.environ, "ADDP_CONNECT_STORE_OUTPUT_PASSWORD": password})
        (stage / "tls.key").unlink()
        openssl(stage, "genpkey", "-algorithm", "Ed25519", "-out", "system/cdc-source-private.pem")
        openssl(stage, "pkey", "-in", "system/cdc-source-private.pem", "-pubout", "-out", "server/cdc-source-public.pem")

        controller, operator = secrets.token_hex(32), secrets.token_hex(32)
        (stage / "server/store-password").write_text(password + "\n")
        (stage / "server/users.properties").write_text(f"addp-transfer={controller}\naddp-cdc-operator={operator}\n")
        (stage / "server/login.conf").write_text(
            'KafkaConnect {\n  org.apache.kafka.connect.rest.basic.auth.extension.PropertyFileLoginModule required\n'
            '  file="/run/addp-connect/users.properties";\n};\n')
        (stage / "server/health.netrc").write_text(f"machine localhost login addp-transfer password {controller}\n")
        (stage / "operator/netrc").write_text(f"default login addp-cdc-operator password {operator}\n")
        for role, secret in (("transfer", controller), ("operator", operator)):
            (stage / role / "password").write_text(secret + "\n")
            shutil.copyfile(stage / "server/ca.pem", stage / role / "ca.pem")

        # Parent 0700 keeps credentials private on the host; service users only
        # see their own read-only bind mount inside the container.
        for name in FILES:
            (stage / name).chmod(0o444)
        stage.rename(destination)


def require_guarded_upgrade():
    existing = subprocess.run(
        ["docker", "ps", "-aq", "--filter", "name=^/addp-kafka-connect$"],
        text=True, capture_output=True, check=True,
    ).stdout.strip()
    if not existing:
        return
    document = json.loads(subprocess.check_output(["docker", "inspect", existing]))[0]
    settings = document["Config"]["Env"] or []
    if "CONNECT_ADDP_CDC_SOURCE_PUBLIC_KEY_FILE=/run/addp-connect/cdc-source-public.pem" in settings:
        return

    mappings = document["NetworkSettings"]["Ports"] or {}
    ports = mappings.get("8083/tcp") or []
    if not document["State"]["Running"] or not ports:
        raise ValueError("start the existing Connect version and stop its PostgreSQL captures before upgrading")
    url = f"http://127.0.0.1:{int(ports[0]['HostPort'])}/connectors?expand=info&expand=status"
    with urllib.request.urlopen(url, timeout=5) as response:
        connectors = json.load(response)
    for connector in connectors.values():
        conf = connector["info"]["config"]
        state = connector["status"]["connector"]["state"]
        if conf["connector.class"] == "io.debezium.connector.postgresql.PostgresConnector" and state != "STOPPED":
            raise ValueError("stop existing PostgreSQL CDC capture with its slot retained before upgrading Connect")


if __name__ == "__main__":
    try:
        require_guarded_upgrade()
        prepare(ROOT / ".dev-state/connect-access")
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        raise SystemExit(f"Unable to prepare Connect deployment security: {error}") from None
