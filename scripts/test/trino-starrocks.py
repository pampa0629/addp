"""Local Docker Desktop StarRocks FE TLS and Trino Worker regression, isolated from ADDP."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
from importlib import import_module

from business.starrocks import admission as fixture

trino = import_module("scripts.test.trino-admission")


def configure_fe(path, name, catalog):
    # Use a throwaway certificate and the disposable fixture's reader only.
    def openssl(*args):
        trino.openssl(path, *args)

    openssl("req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1", "-subj", "/CN=host.docker.internal",
            "-addext", "subjectAltName=DNS:host.docker.internal,IP:127.0.0.1", "-keyout", "key", "-out", "cert")
    openssl("pkcs12", "-export", "-in", "cert", "-inkey", "key", "-out", "fe.p12", "-passout", "pass:fixture-only")
    trust = catalog / "sr.p12"
    openssl("pkcs12", "-export", "-jdktrust", "anyExtendedKeyUsage", "-in", "cert", "-out", str(trust), "-passout", "pass:")
    trust.chmod(0o644)
    fixture.run("docker", "cp", str(path / "fe.p12"), name + ":/tmp/fe.p12")
    fixture.run("docker", "exec", "-i", name, "sh", "-c", "cat >> /data/deploy/starrocks/fe/conf/fe.conf", input="""
ssl_keystore_location = /tmp/fe.p12
ssl_keystore_password = fixture-only
ssl_key_password = fixture-only
ssl_force_secure_transport = true
""")
    fixture.run("docker", "restart", name, timeout=90)


def verify(probe, path):
    fixture.start()
    name = json.loads((path / "state.json").read_text())["name"]

    def sql(statement):
        return fixture.sql(name, "USE addp_acceptance; " + statement)

    sql("""REVOKE SELECT ON VIEW addp_acceptance.visible_view FROM USER fixture_reader;
           REVOKE SELECT ON TABLE addp_acceptance.source FROM USER fixture_reader;
           GRANT SELECT ON ALL TABLES IN DATABASE addp_acceptance TO USER fixture_reader;
           INSERT INTO write_probe VALUES (202);""")
    catalog = probe.directory / "catalog"
    configure_fe(path, name, catalog)

    def ready():
        try:
            return "9007199254740993" in sql("SELECT id FROM source")
        except RuntimeError:
            return False

    probe.wait(ready, "StarRocks TLS", 100, interval=1)
    # Docker can reassign the published port when the fixture restarts for TLS.
    mapping = fixture.owned("container", name, json.loads((path / "state.json").read_text()))["NetworkSettings"]["Ports"]["9030/tcp"]
    if len(mapping) != 1 or mapping[0]["HostIp"] != "127.0.0.1":
        raise RuntimeError("random loopback-only SQL binding required")
    port = int(mapping[0]["HostPort"])
    descriptor = path / "connection.json"
    connection = json.loads(descriptor.read_text())
    connection["port"] = port
    descriptor.write_text(json.dumps(connection))
    subprocess.run(
        ["go", "test", "./engine/plugins/starrocks", "-run", "^TestIntegrationTLSGrantTarget$", "-count=1", "-v"],
        cwd=fixture.ROOT / "common", env=dict(os.environ, GOWORK="off", ADDP_STARROCKS_INTEGRATION="1"), check=True)
    password = connection["reader_password"]
    source = dict(catalog="sr", engine_id=32, version=1, engine_type="starrocks", host="127.0.0.1", port=port,
                  database="addp_acceptance", user="fixture_reader", jdbc_host="host.docker.internal",
                  jdbc_user="fixture_reader", server_certificate_sha256=trino.certificate_fingerprint(path / "cert"))
    trino.save_json(probe.directory / "sources.json", [source])
    (catalog / "sr.properties").write_text(
        f"connector.name=mysql\nconnection-url=jdbc:mysql://host.docker.internal:{port}?sslMode=VERIFY_IDENTITY"
        "&trustCertificateKeyStoreUrl=file:/etc/trino/catalog/sr.p12&trustCertificateKeyStorePassword=\n"
        f"connection-user=fixture_reader\nconnection-password={password}\n")
    config = probe.directory / "compose.json"
    spec = json.loads(config.read_text())
    image = probe.project + ":business-trino-484"
    subprocess.run(["docker", "build", "-t", image, str(fixture.ROOT / "business/trino")], check=True, timeout=300)
    spec["services"]["trino"].update(image=image, mem_limit="4g")
    trino.save_json(config, spec)
    probe.compose("up", "-d", "--no-deps", "policy", "trino")
    probe.endpoint = "http://" + probe.compose("port", "trino", "8080", capture_output=True).stdout.strip()
    probe.wait(probe.coordinator_ready, "Trino TLS source", 120)

    def query(error=None, message=None):
        query_id, rows = probe.query("SELECT id FROM sr.addp_acceptance.source ORDER BY id", error, message)
        assert rows == ([] if error else [[2], [9007199254740993]]), query_id
        print(query_id, error or "PASS", len(rows), flush=True)

    query()
    sql("ALTER TABLE source SWAP WITH write_probe;")
    query("JDBC_ERROR", "StarRocks tablets changed")
    sql("ALTER TABLE source SWAP WITH write_probe;")
    query()
    sql("REVOKE SELECT ON ALL TABLES IN DATABASE addp_acceptance FROM USER fixture_reader;")
    query("SCHEMA_NOT_FOUND")
    sql("GRANT SELECT ON ALL TABLES IN DATABASE addp_acceptance TO USER fixture_reader;")
    query()
    sql("GRANT SELECT ON VIEW addp_acceptance.visible_view TO USER fixture_reader;")
    query("JDBC_ERROR", "unverified StarRocks grants")


def main():
    with tempfile.TemporaryDirectory(prefix="trino-starrocks-") as work:
        root = Path(work).resolve()
        path = root / "starrocks"
        path.mkdir(mode=0o700)
        os.environ["ADDP_STARROCKS_ADMISSION_DIR"] = str(path)
        probe = trino.Probe(root, root)
        probe.configure()
        try:
            verify(probe, path)
        finally:
            try:
                probe.cleanup()
            finally:
                fixture.stop()


if __name__ == "__main__":
    main()
