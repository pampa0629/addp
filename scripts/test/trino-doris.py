"""Local-only Trino Worker experiment. Never targets a registered Doris instance."""
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
from importlib import import_module
import argparse
import json
import os
from pathlib import Path
import secrets
import subprocess
from threading import Barrier, Event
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
printf '\\nmem_limit = 3G\\nmax_sys_mem_available_low_water_mark_bytes = 268435456\\nstorage_page_cache_limit = 128M\\n' >> /opt/apache-doris/be/conf/be.conf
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


def certificates(path, host, *, pin_leaf=False):
    if pin_leaf:
        # Connector/J requires the sole trusted certificate to anchor the chain.
        trino.openssl(path, "req", "-newkey", "rsa:2048", "-nodes", "-x509", "-days", "1",
                      "-subj", "/CN=" + host, "-addext", f"subjectAltName=DNS:{host},IP:127.0.0.1",
                      "-keyout", "server.key", "-out", "server.crt")
        (path / "ca.crt").write_bytes((path / "server.crt").read_bytes())
        trino.openssl(path, "pkcs12", "-export", "-jdktrust", "anyExtendedKeyUsage", "-in", "server.crt",
                      "-out", "ca.p12", "-passout", "pass:fixture")
        trino.openssl(path, "pkcs12", "-export", "-inkey", "server.key", "-in", "server.crt",
                      "-out", "server.p12", "-passout", "pass:fixture")
        return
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
    for file in (src / "JdbcPageSource.java", src / "StarRocksRead.java", src / "DorisRead.java", src / "test/OrdinaryReadObservation.java",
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
    private long readStart;
    private int pages;"""),
        ("ordinary = new OrdinaryRelations(handle);", "queryId = session.getQueryId(); ordinary = new OrdinaryRelations(handle);"),
        ("ordinary.check(connection);", "started = nanoTime(); ordinary.check(connection);"),
        ("return statement.executeQuery();", "readStart = nanoTime(); return statement.executeQuery();"),
        ("pageBuilder.reset();", """pageBuilder.reset();
        if (page.getPositionCount() > 0 && ++pages == 1) {
            firstPage = nanoTime() - started;
        }
        if (finished) {
            try {
                java.nio.file.Files.writeString(java.nio.file.Path.of("/tmp/scan-" + queryId),
                        completedPositions + " " + pages + " " + firstPage + " " + (nanoTime() - started),
                        java.nio.file.StandardOpenOption.CREATE_NEW);
                if (System.getenv("WIDE_TIMINGS") != null) {
                    java.nio.file.Files.writeString(java.nio.file.Path.of("/tmp/read-" + queryId),
                            readStart + " " + nanoTime(), java.nio.file.StandardOpenOption.CREATE_NEW);
                }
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

    def start_source(self, *, snapshot=None, seed=None, compact=False, pin_leaf=False):
        certificates(self.directory, self.project, pin_leaf=pin_leaf)
        limited = snapshot or seed
        memory = "2304m" if compact else ("4608m" if seed else ("3200m" if limited else "6g"))
        run("run", "-d", "--pull=never", "--name", self.project,
            "-v", f"{self.directory}/ca.p12:/tls/ca.p12:ro", "-v", f"{self.directory}/ca.crt:/tls/ca.crt:ro",
            "-v", f"{self.directory}/server.p12:/tls/server.p12:ro", "--label", self.owner,
            f"--cpus={2 if limited else 4}", f"--memory={memory}", f"--memory-swap={memory}", "--network", self.project, "--hostname", "doris",
            "-e", "BUILD_TYPE=production", "--entrypoint", "bash", DORIS, "-c", (LIMIT_HEAP if limited else "") + BOOT)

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
        if limited:
            config = json.loads(run("exec", self.project, "curl", "-fsS", "http://127.0.0.1:8040/api/show_config"))
            settings = {row[0]: row[2] for row in config}
            assert settings["mem_limit"] == "3G"
            assert settings["storage_page_cache_limit"] == "128M"
            assert settings["max_sys_mem_available_low_water_mark_bytes"] == "268435456"
        bootstrap("CREATE DATABASE business")
        if seed:
            seed(bootstrap)
        elif snapshot:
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

    def start_worker(self, approval, *, additional=(), timings=False, compact=False):
        memory = "3g" if compact else "4g"
        options = ["-e", "WIDE_TIMINGS=1"] if timings else []
        for index, (source, (fe, cluster, partitions)) in enumerate([(self, approval), *additional]):
            options.extend(["-e", f"FIXTURE_{index}={source.project}|{fe}|{cluster}|{partitions}",
                            "-v", f"{source.directory}/ca-trust.p12:/tmp/trust{index}.p12:ro"])
        options.extend(["-e", f"HOLD_HOST={self.project}"])
        run("run", "-d", "--pull=never", "--network", self.project, "--name", self.worker, "--label", self.owner,
            "--cpus=3", f"--memory={memory}", f"--memory-swap={memory}", *options, "-v", f"{self.directory}/worker.jar:/usr/lib/trino/plugin/mysql/{JAR}:ro",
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
        if method == "DELETE":
            assert not response.stdout
            return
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


def add_catalog(worker, candidate):
    catalog = worker.directory / "catalog"
    settings = (candidate.directory / "catalog/dor.properties").read_text()
    (catalog / "updated.properties").write_text(settings.replace("trust0.p12", "trust1.p12"))


def publish_catalog(route, name):
    pending = route.with_suffix(".next")
    pending.write_text(name)
    pending.replace(route)


def snapshots(worker, candidate):
    for version, fixture in enumerate((worker, candidate), 1):
        start = time.monotonic()
        fixture.start_source(snapshot=version)
        fixture.seal()
        print("sealed", version, round(time.monotonic() - start, 2), "s", flush=True)
    old, new = worker.approval(), candidate.approval()
    assert old[:2] != new[:2] and len(old[2].split(",")) == 1 and len(new[2].split(",")) == PARTS
    add_catalog(worker, candidate)
    # A single local publisher. Resolve once per request, never once per partition.
    route = worker.directory / "active"

    def publish(name):
        publish_catalog(route, name)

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


# Use a paused writer and fixed ranges. Only these synthetic, non-null numeric/hex
# fields can be passed as raw TSV. This is not a general backup format.
CHUNK = 262_144
LARGE = 10 * ROWS


def scale_table(sql):
    ranges = ", ".join(f'PARTITION p{i} VALUES LESS THAN ("{(i + 1) * LARGE // PARTS + 1}")'
                       for i in range(PARTS))
    sql(f"""CREATE TABLE business.customers (id BIGINT NOT NULL, rev BIGINT NOT NULL, payload VARCHAR(64) NOT NULL)
            UNIQUE KEY(id) PARTITION BY RANGE(id) ({ranges})
            DISTRIBUTED BY HASH(id) BUCKETS 2 PROPERTIES("replication_num"="1","storage_medium"="HDD",
            "enable_unique_key_merge_on_write"="true")""")


def export_chunks(fixture, folder, size):
    start = time.monotonic()
    for offset in range(0, size, CHUNK):
        path = folder / f"{offset}.tsv"
        lower = offset + int(size == LARGE)
        query = (f"SELECT id,rev,payload FROM business.customers WHERE id >= {lower} "
                 f"AND id < {lower + CHUNK} ORDER BY id;")
        with path.open("wb") as out:
            subprocess.run(["docker", "exec", "-i", fixture.project, "bash", "-ec",
                            "read -r MYSQL_PWD; export MYSQL_PWD; exec mysql -h127.0.0.1 -P9030 "
                            "--ssl-mode=VERIFY_IDENTITY --ssl-ca=/tls/ca.crt --quick -BNr -ureader"],
                           input=(fixture.reader + "\n" + query + "\n").encode(), stdout=out, check=True, timeout=90)
    print("exported", size, sum(p.stat().st_size for p in folder.glob("*.tsv")),
          "bytes", round(time.monotonic() - start, 2), "s", flush=True)


def build_versions(source, folders):
    source.start_source(seed=scale_table)
    start = time.monotonic()
    for i in range(LARGE // CHUNK):
        source.maintenance(f"""INSERT INTO business.customers
            SELECT number + {i * CHUNK}, 1, sha2(cast(number + {i * CHUNK} as string),256)
            FROM numbers("number"="{CHUNK}")""")
        if (i + 1) * CHUNK == ROWS:
            export_chunks(source, folders[0], ROWS)
    source.maintenance("DELETE FROM business.customers WHERE id=0")
    source.maintenance("UPDATE business.customers SET rev=2, payload=repeat('z',64) WHERE id=1")
    source.maintenance(f"INSERT INTO business.customers VALUES({LARGE},3,repeat('y',64))")
    assert source.source("SELECT count(*),min(id),max(id),sum(rev) FROM business.customers") == f"{LARGE}\t1\t{LARGE}\t{LARGE + 3}"
    print("source changes verified", round(time.monotonic() - start, 2), "s", flush=True)
    export_chunks(source, folders[1], LARGE)


def load_chunks(fixture, folder, size):
    start = time.monotonic()
    # Send to the local BE only. No external listener, redirects or persisted credentials.
    for offset in range(0, size, CHUNK):
        with (folder / f"{offset}.tsv").open("rb") as data:
            result = subprocess.run(["docker", "exec", "-i", fixture.project, "bash", "-ec",
                                     """read -r password
exec curl -fsS --max-time 75 -K /dev/fd/3 -T - -H 'Expect: 100-continue' -H 'strict_mode: true' \
http://127.0.0.1:8040/api/business/customers/_stream_load 3<<<"user=root:$password" """],
                                    input=(fixture.maintainer + "\n").encode() + data.read(),
                                    capture_output=True, check=True, timeout=90)
        stats = json.loads(result.stdout)
        assert stats["Status"] == "Success", (offset, stats["Status"], stats.get("Message"))
        assert stats["NumberLoadedRows"] == stats["NumberTotalRows"] == CHUNK
        assert stats["NumberFilteredRows"] == stats["NumberUnselectedRows"] == 0
    print("loaded", size, round(time.monotonic() - start, 2), "s", flush=True)


def cgroup(container):
    data = run("exec", container, "cat", "/sys/fs/cgroup/memory.current",
               "/sys/fs/cgroup/memory.peak", "/sys/fs/cgroup/memory.events").splitlines()
    assert "oom_kill 0" in data
    return dict(current=round(int(data[0]) / 1048576, 1), peak=round(int(data[1]) / 1048576, 1))


@contextmanager
def memory_samples(fixture, tag="end-memory"):
    # Sample anonymous memory independently of file cache, once per quarter second.
    with ThreadPoolExecutor(2) as pool:
        def monitor(container):
            values = subprocess.run(["docker", "exec", container, "bash", "-ec",
                         f'while [ ! -f /tmp/{tag} ]; do read -r name bytes < /sys/fs/cgroup/memory.stat; '
                         'test "$name" = anon; echo "$bytes"; sleep 0.25; done'],
                         capture_output=True, text=True, timeout=600, check=True).stdout
            samples = list(map(int, values.splitlines()))
            return dict(anon_peak_mib=round(max(samples) / 1048576, 1), samples=len(samples))
        pending = {c: pool.submit(monitor, c) for c in (fixture.worker, fixture.project)}
        try:
            yield
        finally:
            for c in pending:
                run("exec", c, "touch", f"/tmp/{tag}")
        for c, future in pending.items():
            print("worker" if c == fixture.worker else "doris", future.result(), flush=True)


# Keep each result well below the default Doris workload group limit.
SCAN_ROWS = 2 * ROWS


def scale_scan(fixture, size, label):
    updated = int(size == LARGE)
    columns = "count(*), min(id), max(id), sum(id), sum(rev), sum(length(to_utf8(payload)))"
    if label == "verify":
        # Check payload and revision for every row independently of the stream loader.
        columns += f""", count_if(rev <> CASE WHEN id=1 AND {updated}=1 THEN 2 WHEN id={LARGE} THEN 3 ELSE 1 END
                       OR payload <> CASE WHEN id=1 AND {updated}=1 THEN rpad('z',64,'z')
                       WHEN id={LARGE} THEN rpad('y',64,'y')
                       ELSE lower(to_hex(sha256(to_utf8(cast(id AS varchar))))) END)"""
    queries = []
    pages = total_ns = 0
    start = time.monotonic()
    for offset in range(0, size, SCAN_ROWS):
        count = min(size - offset, SCAN_ROWS)
        first = offset + updated
        last = first + count - 1
        revisions = count + updated * (int(first == 1) + 2 * int(last == LARGE))
        expected = [count, first, last, (first + last) * count // 2, revisions, 64 * count]
        if label == "verify":
            expected.append(0)
        qid, rows = fixture.query(f"SELECT {columns} FROM dor.business.customers WHERE id BETWEEN {first} AND {last}")
        assert rows == [expected], (qid, rows)
        sample = run("exec", fixture.worker, "cat", f"/tmp/scan-{qid}")
        positions, batch_pages, batch_first, elapsed = map(int, sample.split())
        assert positions == count and batch_pages > 1 and 0 < batch_first <= elapsed
        if not queries:
            first_ns = batch_first
        queries.append(qid)
        pages += batch_pages
        total_ns += elapsed
    wall = time.monotonic() - start
    print(json.dumps(dict(test=label, queries=queries, rows=size, pages=pages, first_ms=round(first_ns / 1e6),
                          scan_ms=round(total_ns / 1e6), wall_ms=round(wall * 1000),
                          rows_per_sec=round(size * 1e9 / total_ns),
                          worker_mib=cgroup(fixture.worker), doris_mib=cgroup(fixture.project))),
          flush=True)


def check_source_reads(fixture, size):
    # Check actual range pushdown, including the cold verification scan.
    def scans():
        lines = run("exec", fixture.project, "grep", "-F", "User=reader|", "/opt/apache-doris/fe/log/fe.audit.log")
        # Slow queries also emit a [slow_query] copy with the same QueryId.
        records = [dict(field.split("=", 1) for field in line.split("|") if "=" in field)
                   for line in lines.splitlines() if " [query] " in line and " FROM `business`.`customers`" in line]
        return records if len(records) >= 4 * batches else None

    batches = (size + SCAN_ROWS - 1) // SCAN_ROWS
    records = fixture.wait(scans, "Doris scan audit")
    assert len(records) == len({r["QueryId"] for r in records}) == 4 * batches
    for i, record in enumerate(records):
        count = min(size - (i % batches) * SCAN_ROWS, SCAN_ROWS)
        assert record["State"] == "EOF" and int(record["ScanRows"]) == int(record["ReturnRows"]) == count
    peaks = [int(r["peakMemoryBytes"]) for r in records]
    assert min(peaks) > 0
    print("Doris scans", len(records), "max query MiB", round(max(peaks) / 1048576, 1), flush=True)


def replica(fixture, folder, size):
    start = time.monotonic()
    fixture.start_source(seed=scale_table)
    load_chunks(fixture, folder, size)
    first = int(size == LARGE)
    assert fixture.source("SELECT count(*),min(id),max(id) FROM business.customers") == (
        f"{size}\t{first}\t{first + size - 1}")
    fixture.seal()
    approval = fixture.approval()
    assert len(approval[2].split(",")) == PARTS
    storage = run("exec", fixture.project, "du", "-sk", "/opt/apache-doris/be/storage/data").split()[0]
    print("sealed", size, round(time.monotonic() - start, 2), "s", storage, "KiB", flush=True)
    fixture.start_worker(approval)
    print("ready", size, "worker MiB", cgroup(fixture.worker),
          "doris MiB", cgroup(fixture.project), flush=True)
    with memory_samples(fixture):
        scale_scan(fixture, size, "verify")
        for i in range(3):
            scale_scan(fixture, size, f"repeat_{i + 1}")
    check_source_reads(fixture, size)
    if size == LARGE:
        cancel_read(fixture)


def cancel_read(fixture):
    def sessions():
        # Doris 2.1 returns CurrentConnected before Id. Prefix with our ID to
        # preserve the first row's empty leading field when stripping the output.
        own, *rows = fixture.source("SELECT connection_id(); SHOW PROCESSLIST").splitlines()
        ids = {row.split("\t")[1] for row in rows}
        assert own in ids and all(value.isdigit() for value in ids)
        return ids - {own}

    state = fixture.start(f"SELECT id, rev, payload FROM dor.business.customers WHERE id BETWEEN 1 AND {SCAN_ROWS}")
    qid = state["id"]
    for _ in range(30):
        assert state.get("nextUri") and not state.get("error"), qid
        if state.get("data"):
            break
        state = fixture.http(state["nextUri"])
    else:
        raise AssertionError("no scan progress before cancellation")
    active = sessions() & sessions()
    assert active, "no persistent Doris session during scan"
    start = time.monotonic()
    fixture.http(state["nextUri"], "DELETE")
    assert fixture.wait(lambda: fixture.coordinator_status(qid), "cancel") == "USER_CANCELED"
    fixture.wait(lambda: active.isdisjoint(sessions()), "Doris session release", 45)
    print(qid, "canceled after", len(state["data"]), "rows delivered, released in",
          round(time.monotonic() - start, 2), "s", flush=True)
    _, rows = fixture.query("SELECT rev FROM dor.business.customers WHERE id=1")
    assert rows == [[2]]
    print("read after cancellation passed", flush=True)


@contextmanager
def managed(path):
    path.mkdir(exist_ok=True)
    fixture = Fixture(path)
    run("network", "create", "--internal", "--label", fixture.owner, fixture.project)
    try:
        yield fixture
    finally:
        fixture.cleanup()


def scale(path):
    folders = [path / "old", path / "new"]
    for folder in folders:
        folder.mkdir()
    with managed(path / "source") as source:
        build_versions(source, folders)
    for size, folder in zip((ROWS, LARGE), folders):
        (folder / "worker.jar").hardlink_to(path / "worker.jar")
        with managed(folder) as fixture:
            replica(fixture, folder, size)


WIDE_ROWS = 4096
WIDTH = 32


def wide_table(sql):
    extra = ", ".join(f"v{i} VARCHAR(64) NOT NULL" for i in range(WIDTH))
    sql(f"""CREATE TABLE business.customers (
        id BIGINT NOT NULL, body STRING NOT NULL, doc JSON NOT NULL,
        amount DECIMAL(18,4), event_time DATETIME NOT NULL, {extra})
        DUPLICATE KEY(id) DISTRIBUTED BY HASH(id) BUCKETS 4
        PROPERTIES("replication_num"="1","storage_medium"="HDD")""")
    cells = ", ".join(f"sha2(cast(number + {i} as string),256)" for i in range(WIDTH))
    sql(f"""INSERT INTO business.customers SELECT number,
        repeat(sha2(cast(number as string),256),if(number % 128=0,4096,256)),
        cast(concat('{{"key":',cast(number as string),'}}') as JSON),
        if(number % 4=0,NULL,cast(number as decimal(18,4)) + 0.1234),
        '2026-12-22 12:34:56', {cells} FROM numbers("number"="{WIDE_ROWS}")""")
    assert sql("SELECT count(*), max(length(body)) FROM business.customers") == f"{WIDE_ROWS}\t262144"


def wide_query(first, count):
    digest = "lower(to_hex(sha256(to_utf8(cast(id + {} AS varchar)))))"
    checks = [f"v{i} <> {digest.format(i)}" for i in range(WIDTH)]
    checks.extend([
        f"body <> array_join(repeat({digest.format(0)},if(id % 128 = 0,4096,256)), '')",
        "CAST(json_extract_scalar(doc, '$.key') AS bigint) IS DISTINCT FROM id",
        "amount IS DISTINCT FROM if(id % 4 = 0, NULL, id + DECIMAL '0.1234')",
        "event_time <> TIMESTAMP '2026-12-22 12:34:56'",
    ])
    return f"""SELECT count(*), count(DISTINCT id), min(id), max(id),
                      sum(length(to_utf8(body))), count_if({' OR '.join(checks)})
               FROM dor.business.customers WHERE id BETWEEN {first} AND {first + count - 1}"""


def wide_audit(fixture, expected, concurrency, block):
    def complete():
        data = run("exec", fixture.project, "grep", "-F", "User=reader|", "/opt/apache-doris/fe/log/fe.audit.log")
        rows = [line for line in data.splitlines()
                if " [query] " in line and " FROM `business`.`customers`" in line]
        return rows if len(rows) >= expected else None

    rows = fixture.wait(complete, "wide scan audit")
    records = [dict(field.split("=", 1) for field in line.split("|") if "=" in field) for line in rows]
    assert len(records) == len({r["QueryId"] for r in records}) == expected
    for record in records[-concurrency:]:
        assert record["State"] == "EOF" and int(record["ReturnRows"]) == block
        assert int(record["ScanRows"]) == block and int(record["peakMemoryBytes"]) > 0
    return dict(query_peak_mib=round(max(int(r["peakMemoryBytes"])
                for r in records[-concurrency:]) / 1048576, 2))


def wide_run(fixture):
    columns = fixture.query('SHOW COLUMNS FROM dor.business.customers')[1]
    print(columns[:5],flush=True)
    assert len(columns) == WIDTH + 5 and [c[1] for c in columns[2:5]] == ["json", "decimal(18,4)", "timestamp(0)"]
    # Keep work per query constant. Eight requests project at most 318 MiB
    # of body and v0..v31 combined, accounting for the oversized rows.
    block = WIDE_ROWS // 2
    physical = 0
    _, warm = fixture.query(wide_query(0, block))
    assert warm == [[block, block, 0, block - 1, block * 18304, 0]]
    physical += 1
    for concurrency in (1, 2, 4, 8):
        with memory_samples(fixture, f"end-{concurrency}"):
            for trial in range(3):
                barrier = Barrier(concurrency)
                def read(i):
                    first = (i % 2) * block
                    sql = wide_query(first, block)
                    barrier.wait(timeout=15)
                    start = time.monotonic()
                    qid, rows = fixture.query(sql)
                    end = time.monotonic()
                    expected = [block, block, first, first + block - 1, block * 18304, 0]
                    assert rows == [expected], (qid, rows)
                    sample = run("exec", fixture.worker, "cat", f"/tmp/scan-{qid}")
                    positions, pages, _, _ = map(int, sample.split())
                    assert positions == block and pages > 1
                    return qid, start, end, pages

                with ThreadPoolExecutor(concurrency) as pool:
                    results = list(pool.map(read, range(concurrency)))
                physical += concurrency
                audit = wide_audit(fixture, physical, concurrency, block)
                files = [f"/tmp/read-{result[0]}" for result in results]
                stamps = run("exec", fixture.worker, "sh", "-ec", 'for f do cat "$f"; echo; done', "sh", *files)
                spans = [tuple(map(int, line.split())) for line in stamps.splitlines()]
                assert len(spans) == concurrency and all(a < b for a, b in spans)
                overlap = max(sum(a <= t < b for a, b in spans) for t, _ in spans)
                print(json.dumps(dict(**audit, read_overlap=overlap, concurrency=concurrency, trial=trial, batch=block,
                      queries=[r[0] for r in results], pages=sum(r[3] for r in results),
                      wave_ms=round((max(r[2] for r in results)-min(r[1] for r in results))*1000),
                      latency_ms=[round((r[2]-r[1])*1000) for r in results],
                      worker_mib=cgroup(fixture.worker), doris_mib=cgroup(fixture.project))), flush=True)


def wide(fixture):
    fixture.start_source(seed=wide_table)
    catalog = fixture.directory / 'catalog/dor.properties'
    with catalog.open("a") as out:
        out.write("mysql.jdbc.use-information-schema=false\njdbc-types-mapped-to-varchar=STRING,TEXT,LONGTEXT,MEDIUMTEXT\n")
    fixture.seal()
    fixture.start_worker(fixture.approval(), timings=True)
    wide_run(fixture)


LIVE_ROWS = 512


def live_table(sql):
    sql("""CREATE TABLE business.customers (id BIGINT NOT NULL, rev BIGINT NOT NULL, marker BIGINT NOT NULL)
           UNIQUE KEY(id) DISTRIBUTED BY HASH(id) BUCKETS 2
           PROPERTIES("replication_num"="1","storage_medium"="HDD","enable_unique_key_merge_on_write"="true")""")


def live(source, old, new):
    # One writer replaces every row in one statement. The marker range shifts
    # with each generation so that both the previous and new contents are checked.
    for fixture in (source, old, new):
        fixture.start_source(seed=live_table, compact=True)
        print("ready", fixture.project, cgroup(fixture.project), flush=True)

    def write():
        version = 0
        while not stopped.is_set():
            version += 1
            source.maintenance(f"""INSERT INTO business.customers SELECT number, {version},
                            number + {version} * {LIVE_ROWS} FROM numbers("number"="{LIVE_ROWS}")""")
            commits.append(version)
            stopped.wait(0.3)

    def advance(previous):
        if writer.done():
            writer.result()
        return len(commits) > previous

    def capture(where=""):
        return [tuple(map(int, row.split("\t"))) for row in
                source.source(f"SELECT id,rev,marker FROM business.customers {where} ORDER BY id").splitlines()]

    def valid(rows):
        if len(rows) != LIVE_ROWS:
            return False
        version = rows[0][1]
        return version > 0 and all(row == (i, version, i + version * LIVE_ROWS) for i, row in enumerate(rows))

    def build(target, rows):
        if not valid(rows):
            return None
        for start in range(0, LIVE_ROWS, 128):
            values = ",".join(f"({i},{v},{m})" for i, v, m in rows[start:start + 128])
            target.maintenance("INSERT INTO business.customers VALUES " + values)
        actual = [tuple(map(int, row.split("\t"))) for row in
                  target.source("SELECT id,rev,marker FROM business.customers ORDER BY id").splitlines()]
        assert actual == rows
        target.seal()
        return rows[0][1]

    def read(version, label, catalog=None):
        name = catalog or route.read_text()
        qid, rows = old.query(f"SELECT id,rev,marker FROM {name}.business.customers ORDER BY id")
        assert valid([tuple(row) for row in rows]) and rows[0][1] == version
        print(label, qid, name, version, "writer", len(commits), flush=True)

    def exercise():
        source.wait(lambda: advance(0), "first commit", 40)
        start = len(commits)
        before = build(old, capture())
        assert before
        publish("dor")
        source.wait(lambda: advance(start), "write during old build", 30)
        # Negative control. Read the two halves across a committed change.
        first = capture(f"WHERE id < {LIVE_ROWS // 2}")
        source.wait(lambda: advance(first[0][1]), "next generation", 30)
        second = capture(f"WHERE id >= {LIVE_ROWS // 2}")
        assert first[0][1] < second[0][1]
        assert build(new, first + second) is None and build(new, first) is None
        assert new.source("SELECT count(*) FROM business.customers") == "0" and route.read_text() == "dor"
        print("mixed and partial copies rejected", first[0][1], second[0][1], flush=True)
        start = len(commits)
        after = build(new, capture())
        assert after > before
        assert advance(start), "no source progress while rebuilding"
        print("sealed", before, after, "writer", len(commits), flush=True)
        old_id, new_id = old.approval(), new.approval()
        assert old_id[:2] != new_id[:2]
        add_catalog(old, new)
        old.start_worker(old_id, additional=[(new, new_id)], compact=True)
        read(before, "old")
        read(after, "preflight", "updated")
        start = len(commits)

        def switch():
            publish("updated")
            read(after, "switched")

        old.paused(switch, read=lambda: read(before, "old_in_flight"))
        read(after, "new")
        assert advance(start)
        start = len(commits)
        run("kill", new.project)
        assert run("wait", new.project) == "137"
        qid, failed = old.query(f"SELECT id FROM {route.read_text()}.business.customers LIMIT 1", "JDBC_ERROR")
        assert not failed
        print("failed closed", qid, flush=True)
        publish("dor")
        read(before, "rollback")
        assert advance(start)
        print("source commits", len(commits), flush=True)

    route = old.directory / "active"

    def publish(name):
        publish_catalog(route, name)

    stopped = Event()
    commits = []
    with ThreadPoolExecutor(1) as pool:
        writer = pool.submit(write)
        try:
            exercise()
        finally:
            stopped.set()
            writer.result()
            old.stop_worker()


def main():
    if not __debug__:
        raise RuntimeError("assertions required")
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_mutually_exclusive_group()
    modes.add_argument("--snapshots", action="store_true")
    modes.add_argument("--live", action="store_true")
    modes.add_argument("--wide", action="store_true")
    modes.add_argument("--scale", action="store_true")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="trino-doris-") as directory:
        path = Path(directory).resolve()
        compile_worker(path)
        if args.scale:
            scale(path)
            return
        with managed(path) as fixture:
            if args.live:
                with managed(path / "writer") as source, managed(path / "candidate") as candidate:
                    live(source, fixture, candidate)
            elif args.wide:
                wide(fixture)
            elif args.snapshots:
                with managed(path / "candidate") as candidate:
                    try:
                        snapshots(fixture, candidate)
                    finally:
                        fixture.stop_worker()
            else:
                fixture.test()


if __name__ == "__main__":
    main()
