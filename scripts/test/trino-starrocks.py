"""Local Docker Desktop StarRocks FE TLS and Trino Worker regression, isolated from ADDP."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
from importlib import import_module

from business.starrocks import admission as fixture

trino = import_module("scripts.test.trino-admission")


def prepare(probe, path, *, test_go=True):
    fixture.start()
    name = json.loads((path / "state.json").read_text())["name"]

    def sql(statement):
        return fixture.sql(name, "USE addp_acceptance; " + statement)

    connection = fixture.enable_tls()
    port = connection["port"]
    catalog = probe.directory / "catalog"
    trust = catalog / "sr.p12"
    trino.openssl(path, "pkcs12", "-export", "-jdktrust", "anyExtendedKeyUsage", "-in", "cert",
                  "-out", str(trust), "-passout", "pass:")
    trust.chmod(0o644)
    if test_go:
        subprocess.run(
            ["go", "test", "./engine/plugins/starrocks", "-run", "^TestIntegrationTLSGrantTarget$", "-count=1", "-v"],
            cwd=fixture.ROOT / "common", env=dict(os.environ, GOWORK="off", ADDP_STARROCKS_INTEGRATION="1",
                                                SYSTEM_STARROCKS_PROBE_CA_FILE=str(path / "cert")), check=True)
    sql("""REVOKE SELECT ON VIEW addp_acceptance.visible_view FROM USER fixture_reader;
           REVOKE SELECT ON TABLE addp_acceptance.source FROM USER fixture_reader;
           GRANT SELECT ON ALL TABLES IN DATABASE addp_acceptance TO USER fixture_reader;
           INSERT INTO write_probe VALUES (202);""")
    password = connection["reader_password"]
    source = dict(catalog="sr", engine_id=32, version=1, engine_type="starrocks", host="127.0.0.1", port=port,
                  database="addp_acceptance", user="fixture_reader", jdbc_host="host.docker.internal",
                  jdbc_user="fixture_reader", server_certificate_sha256=trino.certificate_fingerprint(path / "cert"))
    (catalog / "sr.properties").write_text(
        f"connector.name=mysql\nconnection-url=jdbc:mysql://host.docker.internal:{port}?sslMode=VERIFY_IDENTITY"
        "&trustCertificateKeyStoreUrl=file:/etc/trino/catalog/sr.p12&trustCertificateKeyStorePassword=\n"
        f"connection-user=fixture_reader\nconnection-password={password}\n")
    return source, sql


def verify(probe, path):
    source, sql = prepare(probe, path)
    trino.save_json(probe.directory / "sources.json", [source])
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
