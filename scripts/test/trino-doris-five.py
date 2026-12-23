"""Isolated five-source test with synthetic records and the production Trino image."""
import json
import os
import subprocess
import tempfile
from importlib import import_module
from pathlib import Path

doris = import_module("scripts.test.trino-doris")
sr = import_module("scripts.test.trino-starrocks")
trino = doris.trino


def seed(sql):
    sql("""CREATE TABLE business.customers (id BIGINT NOT NULL, rev BIGINT NOT NULL,
           event_time DATETIME NOT NULL, body STRING NOT NULL) DUPLICATE KEY(id)
           PARTITION BY RANGE(id) (PARTITION p1 VALUES LESS THAN ("2"), PARTITION p2 VALUES LESS THAN ("100"))
           DISTRIBUTED BY HASH(id) BUCKETS 1 PROPERTIES("replication_num"="1","storage_medium"="HDD")""")
    print("Doris single-byte repeat length", sql("SELECT length(repeat('x',262144))"))
    sql("""INSERT INTO business.customers VALUES
           (1,76,'2026-12-21 12:34:56','small'),(2,77,'2026-12-22 12:34:56',repeat(repeat('x',64),4096))""")
    assert sql("SELECT length(body) FROM business.customers WHERE id=2") == "262144"


def prepare(root, fixture):
    fixture.start_source(seed=seed, compact=True, pin_leaf=True)
    fe, cluster, _ = fixture.approval()
    parts = [line.split("\t") for line in fixture.source("SHOW PARTITIONS FROM business.customers").splitlines()]
    assert len(parts) == 2
    versions = ",".join(f"{p[0]}:{p[2]}" for p in sorted(parts, key=lambda row: int(row[0])))
    fixture.seal()
    fixture.ddl_checks()
    trust = root / "catalog/dor.p12"
    trino.openssl(fixture.directory, "pkcs12", "-export", "-jdktrust", "anyExtendedKeyUsage", "-in", "server.crt",
                  "-out", str(trust), "-passout", "pass:")
    trust.chmod(0o644)
    url = fixture.url.replace("file:/tmp/trust.p12", "file:/etc/trino/catalog/dor.p12")
    (root / "catalog/dor.properties").write_text(
        f"connector.name=mysql\nconnection-url={url}\nconnection-user=reader\nconnection-password={fixture.reader}\n")
    return dict(catalog="dor", engine_id=41, version=1, engine_type="doris", host="origin.invalid", port=9030,
                database="business", user="owner", jdbc_host=fixture.project, jdbc_user="reader",
                server_certificate_sha256=trino.certificate_fingerprint(fixture.directory / "server.crt"),
                replica=dict(engine_id=42, version=2, host=fixture.project, port=9030, user="reader", fe=fe,
                             cluster_id=int(cluster), table="customers", partitions=versions, sealed=True))


def reject(probe, source):
    replica = source["replica"]
    wrong = probe.directory / "wrong.json"
    for change, reason in [
        (dict(server_certificate_sha256="0" * 64), "FE certificate differs"),
        (dict(replica=dict(replica, sealed=False)), "invalid sealed Doris deployment"),
        (dict(replica=dict(replica, fe="other")), "Doris FE changed"),
        (dict(replica=dict(replica, partitions="1:1")), "Doris snapshot changed"),
    ]:
        trino.save_json(wrong, [{**source, **change}])
        try:
            probe.compose("run", "--rm", "--no-deps", "-v", f"{wrong}:/etc/addp-trino/sources.json:ro",
                          "--entrypoint", "java", "trino", "-cp",
                          "/opt/addp-trino:/usr/lib/trino/lib/*:/usr/lib/trino/plugin/postgresql/*:/usr/lib/trino/plugin/mysql/*:/usr/lib/trino/plugin/clickhouse/*",
                          "StaticCatalogDeployment", capture_output=True)
        except subprocess.CalledProcessError as exc:
            assert reason in exc.stderr, exc.stderr[-400:]
            print("refused", reason)
        else:
            raise AssertionError(reason)


def verify(probe, fixture, path):
    root = probe.directory
    image = probe.project + ":business-trino-484"
    subprocess.run(["docker", "build", "-t", image, str(doris.ROOT / "business/trino")], check=True, timeout=300)
    config = root / "compose.json"
    spec = json.loads(config.read_text())
    spec["networks"] = {"default": {}, "sealed": {"external": True, "name": fixture.project}}
    services = spec["services"]
    services["trino"].update(image=image, mem_limit="2400m", cpus=2, networks=["default", "sealed"])
    services["postgres"].update(mem_limit="320m")
    services["mysql"].update(mem_limit="640m")
    trino.save_json(config, spec)
    probe.prepare_clickhouse(sealed_only=True)
    source = prepare(root, fixture)
    reject(probe, source)
    probe.compose("up", "-d", "--no-deps", "postgres", "mysql", "policy")
    probe.seed(native_admission=False)
    star, _ = sr.prepare(probe, path, test_go=False)
    manifest = root / "sources.json"
    trino.save_json(manifest, [*json.loads(manifest.read_text()), star, source])
    probe.compose("up", "-d", "--no-deps", "trino")
    probe.endpoint = "http://" + probe.compose("port", "trino", "8080", capture_output=True).stdout.strip()
    try:
        probe.wait(probe.coordinator_ready, "five sources", 120)
    except TimeoutError:
        print(probe.compose("logs", "--tail", "10", "trino", capture_output=True).stdout)
        raise
    query_id, rows = probe.query("""
        SELECT o.id, m.id, c.marker, s.id, d.rev,
               d.event_time = TIMESTAMP '2026-12-22 12:34:56', length(to_utf8(d.body))
        FROM pg_source.public.orders o
        JOIN mysql_source.addp_test.customers m ON o.customer_id=m.id
        JOIN ch_source."default".original c ON c.id=m.id
        JOIN sr.addp_acceptance.source s ON s.id=c.id
        JOIN dor.business.customers d ON d.id=s.id
    """)
    assert rows == [[-9007199254740993, 2, 102, 2, 77, True, 262144]], rows
    probe.assert_reads(query_id,
        ("pg_source", "public", "orders", frozenset({"id", "customer_id"}), True),
        ("mysql_source", "addp_test", "customers", frozenset({"id"}), True),
        ("ch_source", "default", "original", frozenset({"id", "marker"}), True),
        ("sr", "addp_acceptance", "source", frozenset({"id"}), True),
        ("dor", "business", "customers", frozenset({"id", "rev", "event_time", "body"}), True))
    print("five sources", query_id, rows)


def main():
    with tempfile.TemporaryDirectory(prefix="trino-five-") as tmp:
        root = Path(tmp).resolve()
        path = root / "starrocks"
        path.mkdir(mode=0o700)
        os.environ["ADDP_STARROCKS_ADMISSION_DIR"] = str(path)
        probe = trino.Probe(root, root)
        probe.configure()
        with doris.managed(root / "doris") as fixture:
            try:
                verify(probe, fixture, path)
            finally:
                try:
                    probe.cleanup()
                finally:
                    if (path / "state.json").exists():
                        sr.fixture.stop()


if __name__ == "__main__":
    main()
