"""Local-only Trino Worker experiment. Never targets a registered Doris instance."""
from concurrent.futures import ThreadPoolExecutor
from importlib import import_module
import argparse
import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile
import time

trino = import_module("scripts.test.trino-admission")
ROOT = Path(__file__).resolve().parents[2]
DORIS = "apache/doris:doris-all-in-one-2.1.0@sha256:83538f071c8ea22134b8151d8b751cdf36da9e1a5da315443ba461909ee11835"
JAR = "io.trino_trino-base-jdbc-484.jar"
QUERY = "SELECT id FROM dor.business.customers"
SWAP = 'ALTER TABLE business.customers REPLACE WITH TABLE other PROPERTIES("swap"="true")'
ACCOUNT = "'reader'@'%'"
LIMIT_HEAP = """
set -e
sed -i 's/-Xmx8192m/-Xmx1024m/g; s/-Xms8192m/-Xms256m/g' /opt/apache-doris/fe/conf/fe.conf
echo 'mem_limit = 1G' >> /opt/apache-doris/be/conf/be.conf
"""
BOOT = """
set -e
echo 'enable_fqdn_mode = true' >> /opt/apache-doris/fe/conf/fe.conf
echo 'force_olap_table_replication_num = 1' >> /opt/apache-doris/fe/conf/fe.conf
echo 'skip_localhost_auth_check = false' >> /opt/apache-doris/fe/conf/fe.conf
cat >> /opt/apache-doris/fe/conf/fe.conf <<'CONF'
enable_ssl = true
mysql_ssl_default_ca_certificate = /tls/ca.p12
mysql_ssl_default_server_certificate = /tls/server.p12
mysql_ssl_default_ca_certificate_password = fixture
mysql_ssl_default_server_certificate_password = fixture
CONF
exec bash /usr/local/bin/entry_point.sh
"""


def docker(*args, data=None, check=True):
    return subprocess.run(["docker", *args], input=data, text=True, capture_output=True, timeout=90, check=check)


def run(*args):
    return docker(*args).stdout.strip()


def certificates(path, host):
    # Separate ephemeral CAs with the same subject. Only the expected CA signs the FE.
    for name in ("ca", "wrong"):
        trino.openssl(path, "req", "-newkey", "rsa:2048", "-nodes", "-x509", "-days", "1",
                      "-subj", "/CN=fixture", "-keyout", name + ".key", "-out", name + ".crt")
        trino.openssl(path, "pkcs12", "-export", "-jdktrust", "anyExtendedKeyUsage", "-in", name + ".crt",
                      "-out", name + "-trust.p12", "-passout", "pass:")
        (path / (name + "-trust.p12")).chmod(0o644)
    trino.openssl(path, "req", "-newkey", "rsa:2048", "-nodes", "-subj", "/CN=" + host,
                  "-keyout", "server.key", "-out", "server.csr")
    (path / "ext").write_text(f"subjectAltName=DNS:{host},IP:127.0.0.1\nextendedKeyUsage=serverAuth\n")
    trino.openssl(path, "x509", "-req", "-in", "server.csr", "-CA", "ca.crt", "-CAkey", "ca.key",
                  "-set_serial", "2", "-days", "1", "-extfile", "ext", "-out", "server.crt")
    trino.openssl(path, "pkcs12", "-export", "-jdktrust", "anyExtendedKeyUsage", "-in", "ca.crt",
                  "-out", "ca.p12", "-passout", "pass:fixture")
    trino.openssl(path, "pkcs12", "-export", "-inkey", "server.key", "-in", "server.crt",
                  "-certfile", "ca.crt", "-out", "server.p12", "-passout", "pass:fixture")


def compile_worker(path):
    # Keep the real page source and cancellation, adding a test-only check at its JDBC boundary.
    src = ROOT / "business/trino"
    original = (src / "OrdinaryRelations.java").read_text()
    anchor = 'if (product.equalsIgnoreCase("ClickHouse")) {'
    assert original.count(anchor) == 1
    branch = """if (product.equals("MySQL")) {
            try (var statement = connection.createStatement()) {
                checking(statement);
                DorisObservation.check(statement, remote);
            }
        }
        else """
    (path / "OrdinaryRelations.java").write_text(original.replace(anchor, branch + anchor))
    for file in (src / "JdbcPageSource.java", src / "StarRocksRead.java", src / "test/OrdinaryReadObservation.java",
                 ROOT / "scripts/test/testdata/trino-doris/DorisObservation.java",
                 ROOT / "scripts/test/testdata/trino-doris/DorisTls.java"):
        (path / file.name).write_bytes(file.read_bytes())
    page = path / "JdbcPageSource.java"
    code = page.read_text()
    for anchor, replacement in [
        ("private long completedPositions;", """private long completedPositions;
    private final String queryId;
    private long started;
    private long firstPage;
    private int pages;"""),
        ("ordinary = new OrdinaryRelations(handle);", "queryId = session.getQueryId(); ordinary = new OrdinaryRelations(handle);"),
        ("ordinary.check(connection);", "started = nanoTime(); ordinary.check(connection);"),
        ("pageBuilder.reset();", """pageBuilder.reset();
        if (page.getPositionCount() > 0 && ++pages == 1) {
            firstPage = nanoTime() - started;
        }
        if (finished) {
            try {
                java.nio.file.Files.writeString(java.nio.file.Path.of("/tmp/scan-" + queryId),
                        completedPositions + " " + pages + " " + firstPage + " " + (nanoTime() - started),
                        java.nio.file.StandardOpenOption.CREATE_NEW);
            }
            catch (java.io.IOException e) {
                throw new java.io.UncheckedIOException(e);
            }
        }"""),
    ]:
        assert code.count(anchor) == 1
        code = code.replace(anchor, replacement)
    page.write_text(code)
    run("run", "--rm", "--network", "none", "--pull=never", "--user", f"{os.getuid()}:{os.getgid()}",
        "-v", f"{path}:/work", "--entrypoint", "bash", trino.TRINO, "-ec",
        "mkdir /work/classes; javac --release 25 -proc:none -cp '/usr/lib/trino/plugin/mysql/*:/usr/lib/trino/lib/*' "
        f"-d /work/classes /work/*.java; cp -L /usr/lib/trino/plugin/mysql/{JAR} /work/worker.jar; "
        "jar uf /work/worker.jar -C /work/classes .")


class Fixture(trino.Probe):
    def __init__(self, path):
        super().__init__(path, path)
        self.worker = self.project + "-worker"
        self.owner = "com.addp.doris.fixture=" + self.project
        self.reader = secrets.token_hex(24)
        self.maintainer = secrets.token_hex(32)

    def owned(self):
        return run("ps", "-aq", "--filter", "label=" + self.owner).split()

    def stop_worker(self):
        for cid in self.owned():
            if run("inspect", "--format", "{{.Name}}", cid) == "/" + self.worker:
                run("rm", "-fv", cid)

    def cleanup(self):
        ids = self.owned()
        if ids:
            run("rm", "-fv", *ids)
        run("network", "rm", self.project)
        assert not self.owned() and not run("network", "ls", "-q", "--filter", "label=" + self.owner)
        print("fixture removed", self.project, flush=True)

    def source(self, query, *, user="reader", password=None, denied=None):
        # All inputs are internal fixture values. Keep credentials off command lines and out of errors.
        result = docker("exec", "-i", self.project, "bash", "-ec",
                        'read -r MYSQL_PWD; export MYSQL_PWD; exec mysql -h127.0.0.1 -P9030 --ssl-mode=VERIFY_IDENTITY --ssl-ca=/tls/ca.crt --connect-timeout=4 -BN -u' + user,
                        data=(self.reader if password is None else password) + "\n" + query + ";\n", check=False)
        if denied:
            assert result.returncode and f"ERROR {denied} " in result.stderr, (query.split()[0], denied)
        elif result.returncode:
            raise RuntimeError("Doris fixture failed at " + query.split()[0])
        return result.stdout.strip()

    def maintenance(self, statement):
        if len(self.owned()) != 1:
            raise RuntimeError("stop the worker before maintenance")
        return self.source(statement, user="root", password=self.maintainer)

    def start_source(self, *, snapshot=None):
        certificates(self.directory, self.project)
        memory = "3200m" if snapshot else "6g"
        run("run", "-d", "--pull=never", "--name", self.project,
            "-v", f"{self.directory}/ca.p12:/tls/ca.p12:ro", "-v", f"{self.directory}/ca.crt:/tls/ca.crt:ro",
            "-v", f"{self.directory}/server.p12:/tls/server.p12:ro", "--label", self.owner,
            f"--cpus={2 if snapshot else 4}", f"--memory={memory}", f"--memory-swap={memory}", "--network", self.project, "--hostname", "doris",
            "-e", "BUILD_TYPE=production", "--entrypoint", "bash", DORIS, "-c", (LIMIT_HEAP if snapshot else "") + BOOT)

        def bootstrap(q):
            return self.source(q, user="root", password="")

        def ready():
            try:
                fields = bootstrap("SHOW BACKENDS").split("\t")
            except RuntimeError:
                return False
            return (len(fields) > 16 and fields[9:11] == ["true", "false"] and int(fields[11]) > 0
                    and float(fields[14].split()[0]) > 0)

        self.wait(ready, "single Doris backend with capacity and initial tablets", 180, interval=2)
        bootstrap("CREATE DATABASE business")
        if snapshot:
            seed_snapshot(bootstrap, snapshot)
        else:
            for name, marker in (("customers", 1), ("other", 2)):
                bootstrap(f"""CREATE TABLE business.{name} (id BIGINT NOT NULL) DUPLICATE KEY(id)
                              PARTITION BY RANGE(id) (PARTITION p1 VALUES LESS THAN ("100"))
                              DISTRIBUTED BY HASH(id) BUCKETS 1 PROPERTIES("replication_num"="1","storage_medium"="HDD")""")
                bootstrap(f"INSERT INTO business.{name} VALUES({marker})")
        bootstrap(f"CREATE USER {ACCOUNT} IDENTIFIED BY '{self.reader}'")
        bootstrap(f"GRANT SELECT_PRIV ON business.customers TO {ACCOUNT}")
        bootstrap("REVOKE 'admin' FROM 'admin'@'%'")
        bootstrap(f"SET PASSWORD FOR 'admin'@'%' = PASSWORD('{secrets.token_hex(32)}')")
        bootstrap(f"SET PASSWORD FOR 'root'@'%' = PASSWORD('{self.maintainer}')")
        self.url = (f"jdbc:mysql://{self.project}:9030?sslMode=VERIFY_IDENTITY"
                    "&trustCertificateKeyStoreUrl=file:/tmp/trust.p12&trustCertificateKeyStorePassword=")
        catalog = self.directory / "catalog"
        catalog.mkdir()
        (catalog / "dor.properties").write_text(
            f"connector.name=mysql\nconnection-url={self.url.replace('trust.p12', 'trust0.p12')}\n"
            "mysql.auto-reconnect=false\nmysql.connection-timeout=1s\n"
            f"connection-user=reader\nconnection-password={self.reader}\n")

    def check_tls(self):
        for ca in ("ca", "wrong"):
            result = docker("run", "--rm", "-i", "--network", self.project, "--pull=never", "--memory=512m",
                            "--label", self.owner, "-v", f"{self.directory}/{ca}-trust.p12:/tmp/trust.p12:ro",
                            "-v", f"{self.directory}/classes/DorisTls.class:/tmp/DorisTls.class:ro",
                            "--entrypoint", "java", trino.TRINO, "-cp", "/tmp:/usr/lib/trino/plugin/mysql/*",
                            "DorisTls", self.url, data=self.reader + "\n")
            expected = "verified" if ca == "ca" else "untrusted certificate"
            assert result.stdout.strip() == expected
            print("JDBC", expected, flush=True)

    def approval(self):
        fe, cluster = self.source("SELECT Name,ClusterId FROM frontends()").split("\t")
        partitions = self.source("SHOW PARTITIONS FROM business.customers").splitlines()
        ids = sorted(row.split("\t")[0] for row in partitions)
        assert ids and all(item.isdigit() for item in ids) and len(set(ids)) == len(ids)
        return fe, cluster, ",".join(ids)

    def start_worker(self, approval, *, additional=()):
        options = []
        for index, (source, (fe, cluster, partitions)) in enumerate([(self, approval), *additional]):
            options.extend(["-e", f"FIXTURE_{index}={source.project}|{fe}|{cluster}|{partitions}",
                            "-v", f"{source.directory}/ca-trust.p12:/tmp/trust{index}.p12:ro"])
        options.extend(["-e", f"HOLD_HOST={self.project}"])
        run("run", "-d", "--pull=never", "--network", self.project, "--name", self.worker, "--label", self.owner,
            "--cpus=3", "--memory=4g", "--memory-swap=4g", *options, "-v", f"{self.directory}/worker.jar:/usr/lib/trino/plugin/mysql/{JAR}:ro",
            "-v", f"{self.directory}/catalog:/etc/trino/catalog:ro", trino.TRINO)
        for source, _ in additional:
            run("network", "connect", source.project, self.worker)
        self.wait(self.coordinator_ready, "Trino Worker", 120, interval=1)

    def http(self, uri, method="GET", statement=None):
        if uri.startswith("/"):
            uri = "http://localhost:8080" + uri
        assert uri.startswith("http://localhost:8080/")
        response = docker("exec", self.worker, "curl", "-sf", "--max-time", "10", "-H", "X-Trino-User: admission",
                          "-X", method, *([] if statement is None else ["-d", statement]), uri, check=False)
        if response.returncode:
            raise OSError("Trino HTTP unavailable")
        return json.loads(response.stdout)

    def verify(self, marker=None, error=None):
        qid, rows = self.query(QUERY, "JDBC_ERROR" if error else None, error)
        assert rows == ([] if error else [[marker]]), qid
        print(qid, error or rows, flush=True)

    def paused(self, action, read=None, **expected):
        run("exec", self.worker, "sh", "-ec", "rm -f /tmp/addp-locked-Doris; touch /tmp/addp-hold-ordinary")
        with ThreadPoolExecutor(1) as pool:
            query = pool.submit(read or self.verify, **expected)
            try:
                def observed():
                    if query.done():
                        query.result()
                        raise AssertionError("query completed before observation")
                    return not docker("exec", self.worker, "test", "-f", "/tmp/addp-locked-Doris", check=False).returncode
                self.wait(observed, "Worker before physical read", 20)
                action()
            finally:
                run("exec", self.worker, "rm", "/tmp/addp-hold-ordinary")
            query.result()

    def seal(self):
        grants = [row.split("\t") for row in self.maintenance("SHOW ALL GRANTS").splitlines()]
        expected = {"'root'@'%'", "'admin'@'%'", ACCOUNT}
        assert len(grants) == 3 and {row[0] for row in grants} == expected
        for row in grants:
            assert row[1] == "Yes"
            if row[0] != "'root'@'%'":
                assert row[2:5] == ["", "NULL", "NULL"]
                assert row[5].strip() == "internal.information_schema: Select_priv ; internal.mysql: Select_priv"
                assert row[6].strip() == ("internal.business.customers: Select_priv" if row[0] == ACCOUNT else "NULL")
                assert row[7:9] == ["NULL", "NULL"]
        assert self.maintenance("ADMIN SHOW FRONTEND CONFIG LIKE 'skip_localhost_auth_check'").split("\t")[1] == "false"
        assert len(self.maintenance("SHOW PROCESSLIST").splitlines()) == 1
        # Only for a disposable copy. Destroy it after serving, never rotate a shared account here.
        self.maintenance(f"SET PASSWORD FOR 'root'@'%' = PASSWORD('{secrets.token_hex(32)}')")

    def ddl_checks(self):
        self.source("SELECT 1", user="root", password=self.maintainer, denied=1045)
        for stmt, code in [(SWAP, 1142), ("ALTER TABLE business.customers RENAME old_customers", 1142),
                           ("CREATE VIEW business.v AS SELECT id FROM business.customers", 1227),
                           ("DROP TABLE business.customers", 1227)]:
            self.source(stmt, denied=code)
        print("maintenance login and four DDL operations refused", flush=True)

    def test(self):
        self.start_source()
        self.check_tls()
        old = self.approval()
        self.start_worker(old)
        self.verify(1)
        # Mutable control only. Revoke the table after the Worker's checks but before SELECT.
        self.paused(lambda: self.source(f"REVOKE SELECT_PRIV ON business.customers FROM {ACCOUNT}",
                                        user="root", password=self.maintainer), error="ADDP_SOURCE_READ_DENIED")
        self.source(f"GRANT SELECT_PRIV ON business.customers TO {ACCOUNT}", user="root", password=self.maintainer)
        self.verify(1)
        self.stop_worker()
        self.maintenance(SWAP)
        new = self.approval()
        assert old[:2] == new[:2] and old[2] != new[2]
        self.start_worker(old)
        self.verify(error="Doris partition changed")
        self.stop_worker()
        self.maintenance("ALTER TABLE business.customers RENAME newer")
        self.maintenance("CREATE VIEW business.customers AS SELECT id FROM business.newer")
        self.start_worker(new)
        self.verify(error="not a Doris table")
        self.stop_worker()
        self.maintenance("DROP VIEW business.customers")
        self.maintenance("ALTER TABLE business.newer RENAME customers")
        assert self.approval() == new
        self.seal()
        self.start_worker(("different", *new[1:]))
        self.verify(error="Doris FE changed")
        self.stop_worker()
        self.start_worker(new)
        self.paused(self.ddl_checks, marker=2)
        assert self.approval() == new
        self.verify(2)


ROWS = 1_048_576
PARTS = 8


def seed_snapshot(sql, version):
    count = 1 if version == 1 else PARTS
    ranges = ", ".join(f'PARTITION p{i} VALUES LESS THAN ("{(i + 1) * ROWS // count}")' for i in range(count))
    sql(f"""CREATE TABLE business.customers (id BIGINT NOT NULL, rev BIGINT NOT NULL, payload VARCHAR(64) NOT NULL)
            DUPLICATE KEY(id) PARTITION BY RANGE(id) ({ranges})
            DISTRIBUTED BY HASH(id) BUCKETS 1 PROPERTIES("replication_num"="1","storage_medium"="HDD")""")
    sql(f"""INSERT INTO business.customers SELECT number, {version}, repeat('x', 64)
            FROM numbers("number"="{ROWS}")""")
    assert sql("SELECT count(*) FROM business.customers") == str(ROWS)


def scan(worker, catalog, version, label):
    # Trino-specific expressions keep the aggregation above the JDBC scan.
    sql = f"""SELECT CAST(id AS bigint) / {ROWS // PARTS} AS bucket, count(*), min(rev), max(rev),
                      sum(id), sum(length(to_utf8(payload))), count(DISTINCT id)
              FROM {catalog}.business.customers GROUP BY 1 ORDER BY 1"""
    start = time.monotonic()
    qid, rows = worker.query(sql)
    wall = time.monotonic() - start
    n = ROWS // PARTS
    expected = [[i, n, version, version, (2 * i * n + n - 1) * n // 2, 64 * n, n] for i in range(PARTS)]
    assert rows == expected, (qid, rows)
    sample = run("exec", worker.worker, "cat", f"/tmp/scan-{qid}")
    positions, pages, first, total = map(int, sample.split())
    assert positions == ROWS and pages > 1 and 0 < first <= total
    result = dict(test=label, query=qid, version=version, rows=positions, pages=pages,
                  first_ms=round(first / 1e6, 2), scan_ms=round(total / 1e6, 2),
                  wall_ms=round(wall * 1000), rows_per_sec=round(ROWS * 1e9 / total))
    print(json.dumps(result), flush=True)
    return result


def snapshots(worker, candidate):
    for version, fixture in enumerate((worker, candidate), 1):
        start = time.monotonic()
        fixture.start_source(snapshot=version)
        fixture.seal()
        print("sealed", version, round(time.monotonic() - start, 2), "s", flush=True)
    old, new = worker.approval(), candidate.approval()
    assert old[:2] != new[:2] and len(old[2].split(",")) == 1 and len(new[2].split(",")) == PARTS
    catalog = worker.directory / "catalog"
    settings = (candidate.directory / "catalog/dor.properties").read_text()
    (catalog / "updated.properties").write_text(settings.replace("trust0.p12", "trust1.p12"))
    # A single local publisher. Resolve once per request, never once per partition.
    route = worker.directory / "active"

    def publish(name):
        pending = route.with_suffix(".next")
        pending.write_text(name)
        pending.replace(route)

    def read(version, label):
        return scan(worker, route.read_text(), version, label)

    publish("dor")
    stale = (*new[:2], new[2].rsplit(",", 1)[0])
    worker.start_worker(old, additional=[(candidate, stale)])
    qid, rows = worker.query("SELECT id FROM updated.business.customers LIMIT 1", "JDBC_ERROR", "Doris partition changed")
    assert not rows
    print(qid, "incomplete partition approval rejected", flush=True)
    read(1, "unchanged_after_rejection")
    worker.stop_worker()

    worker.start_worker(old, additional=[(candidate, new)])
    targets = (("dor", 1), ("updated", 2))
    for target in targets:
        scan(worker, *target, "warmup")
    for i in range(3):
        for target in targets:
            scan(worker, *target, f"repeat_{i + 1}")

    def switch():
        publish("updated")
        read(2, "new_during_old")

    worker.paused(switch, read=lambda: read(1, "in_flight_old"))
    read(2, "after_switch")

    # Fail the candidate for real. No failed query is retried on another version.
    run("kill", candidate.project)
    assert run("wait", candidate.project) == "137"
    start = time.monotonic()
    qid, rows = worker.query(f"SELECT id FROM {route.read_text()}.business.customers LIMIT 1", "JDBC_ERROR")
    assert not rows
    elapsed = time.monotonic() - start
    print(qid, "candidate offline, rejected in", round(elapsed, 2), "s", flush=True)
    publish("dor")
    read(1, "rollback")
    assert elapsed < 5, f"offline feedback took {elapsed:.2f}s"


def main():
    if not __debug__:
        raise RuntimeError("assertions required")
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--snapshots", action="store_true")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="trino-doris-") as directory:
        path = Path(directory).resolve()
        compile_worker(path)
        fixture = Fixture(path)
        run("network", "create", "--internal", "--label", fixture.owner, fixture.project)
        try:
            if args.snapshots:
                directory = path / "candidate"
                directory.mkdir()
                candidate = Fixture(directory)
                run("network", "create", "--internal", "--label", candidate.owner, candidate.project)
                try:
                    snapshots(fixture, candidate)
                finally:
                    fixture.stop_worker()
                    candidate.cleanup()
            else:
                fixture.test()
        finally:
            fixture.cleanup()


if __name__ == "__main__":
    main()
