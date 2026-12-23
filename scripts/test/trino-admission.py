"""Native Trino 484 admission using disposable PostgreSQL, MySQL and ClickHouse."""
from concurrent.futures import ThreadPoolExecutor
import hashlib
import http.server
from ipaddress import ip_address
import json
import os
import platform
from pathlib import Path
import re
import secrets
import socket
import select
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid

TRINO = "trinodb/trino:484@sha256:0d22d9d4333a49dbb3194118d9a14e6726ed90f7eb76afdfe883df90a8b6ece1"
POSTGRES = "postgres:15@sha256:74e110c41804365e3915fcc09d5e7a1eff50161aaa94d5da0e58e0cd75ae509c"
MYSQL = "mysql:8.0@sha256:7dcddc01f13bab2f15cde676d44d01f61fc9f99fe7785e86196dfc07d358ae2b"
GO_COMPILER = "golang:1.24@sha256:d2d2bc1c84f7e60d7d2438a3836ae7d0c847f4888464e7ec9ba3a1339a1ee804"
PYTHON = "python:3.12-alpine@sha256:c5ba3deef00c7758561a0f03c26f44f10589263d40e732b8748e0d1f38f6dd89"
ADMIN = "fixture-admin-only"
READER = "fixture-reader-only"
REGISTRATION_READER = "fixture-registration-reader"
PG_SQL = ["postgres", "psql", "-XqAt", "-U", "postgres", "-d", "addp_test", "-v", "ON_ERROR_STOP=1"]
MY_SQL = ["mysql", "env", f"MYSQL_PWD={ADMIN}", "mysql", "-h127.0.0.1", "-uroot", "-NB",
          "--unbuffered", "--default-character-set=utf8mb4", "addp_test"]
JOIN = """
SELECT p.id, p.amount, m.label FROM pg_source.public.orders p
JOIN mysql_source.addp_test.customers m ON p.customer_id = m.id ORDER BY p.id
"""
ROWS = [[-9007199254740993, "-200.987654321098765432", None],
        [9007199254740993, "100.123456789012345678", "中文  "]]
CH_SQL = ["clickhouse", "clickhouse-client", "--multiquery"]
CH_QUERY = 'SELECT marker FROM ch_source."default".original ORDER BY id'
ALLOWED = {
    ("dor", "business", "customers"): {"id", "rev", "event_time", "body"},
    ("sr", "addp_acceptance", "source"): {"id"},
    ("ch_source", "default", "original"): {"id", "marker"},
    ("ch_source", "default", "indirect"): {"marker"},
    ("pg_source", "public", "orders"): {"id", "amount", "customer_id"},
    ("pg_source", "public", "stations"): {"site"},
    ("mysql_source", "addp_test", "parcels"): {"id", "boundary", "marker", "payload"},
    ("pg_source", "public", "orders_view"): {"id"},
    ("mysql_source", "addp_test", "customers"): {"id", "label"},
    ("mysql_source", "addp_test", "slow_read"): {"held"},
}

def select_allowed(table):
    key = tuple(table[k] for k in ("catalogName", "schemaName", "tableName"))
    columns = set(table["columns"])
    return key in ALLOWED and columns <= ALLOWED[key]


class Policy(http.server.BaseHTTPRequestHandler):
    """A fixture for Trino's OPA protocol with no access to ADDP."""
    def do_POST(self):
        assert self.path == "/allow" or re.fullmatch(r"/allow/[0-9a-f]{64}", self.path), self.path
        payload = json.loads(self.rfile.read(int(self.headers["Content-Length"])))["input"]
        action = payload["action"]
        operation = action["operation"]
        if operation == "SelectFromColumns":
            table = action["resource"]["table"]
            context = payload["context"]
            allowed = select_allowed(table)
            with open("/tmp/read-checks.jsonl", "a", encoding="utf-8") as log:
                log.write(json.dumps({
                    "query_id": context["queryId"],
                    "user": context["identity"]["user"],
                    "operation": operation,
                    "table": table,
                    "allowed": allowed,
                }) + "\n")
        else:
            # Other operations also pass through Trino's built-in read-only control.
            allowed = True
        reply = json.dumps({"result": allowed}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(reply)))
        self.end_headers()
        self.wfile.write(reply)

    def log_message(self, *_args):
        pass


def save_json(path, data):
    path.write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


class Probe:
    def __init__(self, directory, output):
        self.directory = directory
        self.output = output
        self.project = "addp-trino-" + uuid.uuid4().hex[:12]
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def compose(self, *args, **kwargs):
        return subprocess.run(
            ["docker", "compose", "-p", self.project, "-f", str(self.directory / "compose.json"), *args],
            text=True, check=True, timeout=90 if args[0] in ("up", "stop", "down") else 20, **kwargs,
        )

    def configure(self):
        directory = self.directory
        catalog = directory / "catalog"
        catalog.mkdir()
        for name, plugin, url in [
            ("pg_source", "postgresql", "jdbc:postgresql://postgres:5432/addp_test"),
            ("mysql_source", "mysql", "jdbc:mysql://mysql:3306"),
        ]:
            (catalog / f"{name}.properties").write_text(
                f"connector.name={plugin}\nconnection-url={url}\nconnection-user=reader\n"
                f"connection-password={READER}\n", encoding="utf-8")
        save_json(directory / "sources.json", [
            dict(catalog="pg_source", engine_id=11, version=2, engine_type="postgresql", host="postgres",
                 port=5432, database="addp_test", user="registration_reader", jdbc_host="postgres", jdbc_user="reader"),
            dict(catalog="mysql_source", engine_id=12, version=3, engine_type="mysql", host="mysql",
                 port=3306, database="addp_test", user="registration_reader", jdbc_host="mysql", jdbc_user="reader"),
        ])
        (directory / "access-control.properties").write_text(
            "access-control.name=opa\nopa.policy.uri=http://policy:8081/allow\n", encoding="utf-8")
        (directory / "readonly.properties").write_text("access-control.name=read-only\n", encoding="utf-8")
        (directory / "config.properties").write_text(
            "coordinator=true\nnode-scheduler.include-coordinator=true\nhttp-server.http.port=8080\n"
            "discovery.uri=http://127.0.0.1:8080\n"
            "access-control.config-files=/etc/trino/access-control.properties,/etc/trino/readonly.properties\n",
            encoding="utf-8",
        )
        save_json(directory / "compose.json", {"services": {
            "postgres": {"image": POSTGRES, "environment": {"POSTGRES_DB": "addp_test", "POSTGRES_PASSWORD": ADMIN},
                         "command": ["postgres", "-c", "logging_collector=on", "-c", "log_destination=jsonlog"]},
            "pg-twin": {"image": POSTGRES, "environment": {"POSTGRES_DB": "addp_test", "POSTGRES_PASSWORD": ADMIN}},
            "mysql": {"image": MYSQL, "environment": {"MYSQL_DATABASE": "addp_test", "MYSQL_ROOT_PASSWORD": ADMIN}},
            "policy": {"image": PYTHON, "command": ["python", "/probe.py", "--policy"],
                       "volumes": [f"{Path(__file__).resolve()}:/probe.py:ro"]},
            "trino": {"image": TRINO, "ports": ["127.0.0.1::8080"],
                      "volumes": [
                          f"{catalog}:/etc/trino/catalog:ro",
                          f"{directory / 'sources.json'}:/etc/addp-trino/sources.json:ro",
                          *(f"{directory / item}:/etc/trino/{item}:ro" for item in
                            ("config.properties", "access-control.properties", "readonly.properties")),
                      ]},
        }})

    def wait(self, callback, label, seconds=15, *, interval=0.25):
        cutoff = time.monotonic() + seconds
        while time.monotonic() < cutoff:
            if value := callback():
                return value
            time.sleep(interval)
        raise TimeoutError(label)

    def ready(self, service, *args):
        try:
            self.compose("exec", "-T", service, *args, capture_output=True)
        except subprocess.CalledProcessError:
            return False
        return True

    def seed(self, *, native_admission=True):
        self.wait(lambda: self.ready("postgres", "pg_isready", "-h127.0.0.1", "-U", "postgres"),
                  "PostgreSQL readiness", 90)
        self.wait(lambda: self.ready(*MY_SQL, "-e", "SELECT 1"), "MySQL readiness", 150)
        self.sql(PG_SQL, f"""
            CREATE TABLE orders (id bigint PRIMARY KEY, customer_id int, amount numeric(38,18), restricted int);
            INSERT INTO orders VALUES
                (9007199254740993, 1, 100.123456789012345678, 701),
                (-9007199254740993, 2, -200.987654321098765432, 702);
            CREATE USER reader WITH PASSWORD '{READER}';
            CREATE USER registration_reader WITH PASSWORD '{REGISTRATION_READER}';
            GRANT USAGE ON SCHEMA public TO reader, registration_reader;
            GRANT SELECT ON orders TO reader, registration_reader;
        """)
        if native_admission:
            self.sql(PG_SQL, "CREATE VIEW orders_view AS SELECT id FROM orders; GRANT SELECT ON orders_view TO reader;")
            twin = ["pg-twin", *PG_SQL[1:]]
            self.wait(lambda: self.ready("pg-twin", "pg_isready", "-h127.0.0.1", "-U", "postgres"),
                      "second PostgreSQL readiness", 90)
            self.sql(twin, f"""
                CREATE TABLE orders (id bigint, customer_id int, amount decimal(38,18), restricted int);
                CREATE USER reader WITH PASSWORD '{READER}';
                GRANT SELECT ON orders TO reader;
            """)
            self.sql(PG_SQL, """
                CREATE TABLE stations (site point);
                INSERT INTO stations VALUES (point(1,1));
                GRANT SELECT ON stations TO reader;
            """)
            self.sql(twin, "INSERT INTO orders VALUES (73,1,1,0)")
            assert self.sql(twin, "SET ROLE reader; SELECT id FROM public.orders") == "73"
        self.sql(MY_SQL, f"""
            CREATE TABLE customers (id int PRIMARY KEY, label varchar(64));
            INSERT INTO customers VALUES (1, '中文  '), (2, NULL);
            CREATE USER 'reader'@'%' IDENTIFIED BY '{READER}';
            CREATE USER 'registration_reader'@'%' IDENTIFIED BY '{REGISTRATION_READER}';
            GRANT SELECT ON addp_test.customers TO 'reader'@'%';
            GRANT SELECT ON addp_test.customers TO 'registration_reader'@'%';
        """)
        if native_admission:
            self.sql(MY_SQL, """
                CREATE TABLE parcels (id int PRIMARY KEY, boundary polygon, marker geometry, payload varbinary(32));
                INSERT INTO parcels VALUES
                    (1, ST_GeomFromText('POLYGON((0 0,2 0,2 2,0 2,0 0))',32650), POINT(1,2), X'000000000101000000000000000000F03F0000000000000040'),
                    (2, ST_GeomFromText('POLYGON((3 3,4 3,4 4,3 4,3 3))',32650), NULL, NULL),
                    (3, NULL, NULL, NULL);
                GRANT SELECT ON addp_test.parcels TO 'reader'@'%';
                CREATE VIEW slow_read AS SELECT IF(SLEEP(45)=0, id, NULL) AS held FROM customers;
                GRANT SELECT ON addp_test.slow_read TO 'reader'@'%';
            """)

    def sql(self, command, statement):
        return self.compose("exec", "-T", *command, capture_output=True,
                            input=statement + "\n").stdout.strip()

    def http(self, uri, method="GET", statement=None):
        uri = self.endpoint + uri if uri.startswith("/") else uri
        assert uri.startswith(self.endpoint + "/"), uri
        request = urllib.request.Request(
            uri, data=statement.encode() if statement else None, method=method,
            headers={"X-Trino-User": "admission", "X-Trino-Source": "addp-trino-admission"},
        )
        with self.opener.open(request, timeout=12) as response:
            return json.load(response) if response.status == 200 else response.status

    def start(self, statement):
        return self.http("/v1/statement", "POST", statement)

    def query(self, statement, expected_error=None, expected_message=None):
        status = self.start(statement)
        rows = []
        for _ in range(100):
            rows.extend(status.get("data", []))
            if not status.get("nextUri"):
                assert status.get("error", {}).get("errorName") == expected_error, status
                if expected_message is not None:
                    assert expected_message in status["error"]["message"], status
                return status["id"], rows
            status = self.http(status["nextUri"])
        raise TimeoutError("Trino query did not terminate")

    def coordinator_ready(self):
        try:
            return not self.http("/v1/info")["starting"]
        except (OSError, urllib.error.URLError):
            return False

    def coordinator_status(self, query_id):
        detail = self.http("/v1/query/" + query_id)
        return detail.get("errorCode", {}).get("name") if detail["state"] == "FAILED" else None

    def cancel(self, statement, command, observation, lock=None, release=None):
        locker = None
        try:
            if lock:
                locker = subprocess.Popen(
                    ["docker", "compose", "-p", self.project, "-f", str(self.directory / "compose.json"),
                     "exec", "-T", *command], text=True, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                )
                locker.stdin.write(lock + "\nSELECT 'ready';\n")
                locker.stdin.flush()
                assert select.select([locker.stdout], [], [], 10)[0]
                assert locker.stdout.readline().strip() == "ready"
            state = self.start(statement)
            query_id = state["id"]
            for _ in range(60):
                assert state.get("nextUri"), state
                if native_wait := self.sql(command, observation):
                    break
                state = self.http(state["nextUri"])
            else:
                raise TimeoutError(f"source did not reach the intended SQL state for {query_id}")
            start = time.monotonic()
            assert self.http(state["nextUri"], "DELETE") == 204
            assert self.wait(lambda: self.coordinator_status(query_id), "Trino cancellation") == "USER_CANCELED"
            result = {"query_id": query_id, "source_state_at_cancel": native_wait,
                      "coordinator_ms": round(1000 * (time.monotonic() - start))}
            try:
                self.wait(lambda: not self.sql(command, observation), "source SQL still active", 8)
                result["source_cleared_ms"] = round(1000 * (time.monotonic() - start))
            except TimeoutError:
                result["source_still_active_after_ms"] = round(1000 * (time.monotonic() - start))
            return result
        finally:
            if locker:
                locker.communicate(release + "\n", timeout=12)

    def read_checks(self):
        log = self.compose("exec", "-T", "policy", "cat", "/tmp/read-checks.jsonl", capture_output=True)
        return [json.loads(line) for line in log.stdout.splitlines()]

    def assert_reads(self, query_id, *expected):
        checks = [item for item in self.read_checks() if item["query_id"] == query_id]
        actual = set()
        for item in checks:
            assert item["user"] == "admission", item
            table = item["table"]
            actual.add((table["catalogName"], table["schemaName"], table["tableName"],
                        frozenset(table["columns"]), item["allowed"]))
        assert actual == set(expected), (query_id, expected, checks)
        return checks

    def run(self):
        self.endpoint = "http://" + self.compose("port", "trino", "8080", capture_output=True).stdout.strip()
        def info_ready():
            try:
                info = self.http("/v1/info")
            except (OSError, urllib.error.URLError):
                return None
            return info if not info["starting"] else None

        trino_info = self.wait(info_ready, "Trino readiness", 120)
        assert trino_info["nodeVersion"]["version"] == "484", trino_info
        join_id, rows = self.query(JOIN)
        assert rows == ROWS, rows
        joined_sources = (
            ("pg_source", "public", "orders", frozenset({"id", "amount", "customer_id"}), True),
            ("mysql_source", "addp_test", "customers", frozenset({"id", "label"}), True),
        )
        join_checks = self.assert_reads(join_id, *joined_sources)
        preparation_id, prepared = self.query("EXPLAIN (TYPE VALIDATE) " + JOIN)
        assert preparation_id != join_id and prepared == [[True]], prepared
        preparation_checks = self.assert_reads(preparation_id, *joined_sources)
        slow_sql = "SELECT held FROM mysql_source.addp_test.slow_read"
        # Use MySQL's statement log only on this disposable server. The
        # 45-second view expression provides a second witness for data access.
        self.sql(MY_SQL, "SET GLOBAL log_output='TABLE'; SET GLOBAL general_log=ON;")
        try:
            started = time.monotonic()
            slow_prepare_id, prepared = self.query("EXPLAIN (TYPE VALIDATE) " + slow_sql)
            duration_ms = round((time.monotonic() - started) * 1000)
            assert prepared == [[True]] and duration_ms < 15000, (prepared, duration_ms)
            slow_checks = self.assert_reads(slow_prepare_id, (
                "mysql_source", "addp_test", "slow_read", frozenset({"held"}), True,
            ))
            content_reads = self.sql(MY_SQL, """
                SELECT COUNT(*) FROM mysql.general_log
                WHERE user_host LIKE 'reader[reader]%'
                  AND command_type IN ('Query', 'Execute')
                  AND LOWER(REPLACE(argument, '`', '')) REGEXP
                      '^[[:space:]]*select.*from[[:space:]]+(addp_test[.])?slow_read([[:space:]]|$)';
            """)
            assert content_reads == "0", content_reads
        finally:
            self.sql(MY_SQL, "SET GLOBAL general_log=OFF;")
        save_json(self.output / "preparation.json", {
            "execution_query_id": join_id,
            "validation_read_checks": preparation_checks,
            "slow_view_read_checks": slow_checks,
            "slow_view_validation_ms": duration_ms,
            "mysql_slow_view_content_statements": int(content_reads),
        })
        _, rows = self.query("SELECT id FROM pg_source.public.orders WHERE id > 0")
        assert rows == [[9007199254740993]], rows
        denied, rows = self.query("SELECT id FROM pg_source.public.orders WHERE restricted > 0",
                                  "PERMISSION_DENIED")
        assert not rows
        denied_checks = self.assert_reads(denied, (
            "pg_source", "public", "orders", frozenset({"id", "restricted"}), False,
        ))
        for target in ("pg_source.public.orders", "mysql_source.addp_test.customers"):
            _, rows = self.query(f"DELETE FROM {target}", "PERMISSION_DENIED")
            assert not rows
        save_json(self.output / "authorization.json",
                  {"trino": trino_info, "rows": ROWS, "linked_checks": join_checks, "denials": denied_checks})

        pg = self.cancel(
            "SELECT max(amount) FROM pg_source.public.orders", PG_SQL,
            "SELECT pid || ':' || wait_event FROM pg_stat_activity WHERE usename='reader' "
            "AND wait_event_type='Lock' AND query ILIKE '%orders%';",
            "BEGIN; LOCK TABLE orders IN ACCESS EXCLUSIVE MODE;", "ROLLBACK;",
        )
        mysql_lock = self.cancel(
            "SELECT max(label) FROM mysql_source.addp_test.customers", MY_SQL,
            "SELECT CONCAT(ID, ':', STATE) FROM information_schema.PROCESSLIST WHERE USER='reader' "
            "AND STATE='Waiting for table metadata lock' AND INFO LIKE '%customers%';",
            "LOCK TABLES customers WRITE;", "UNLOCK TABLES;",
        )
        mysql_running = self.cancel(
            slow_sql, MY_SQL,
            "SELECT CONCAT(ID, ':', STATE) FROM information_schema.PROCESSLIST WHERE USER='reader' "
            "AND STATE='User sleep' AND INFO LIKE '%slow_read%';",
        )
        assert self.query(JOIN)[1] == ROWS
        cancellation = {"postgres_lock": pg, "mysql_lock": mysql_lock, "mysql_running": mysql_running}
        save_json(self.output / "cancellation.json", cancellation)
        print(json.dumps(cancellation, ensure_ascii=False), flush=True)

    def verify_pg_only(self):
        # The child row is deliberately readable by the same isolated source
        # account. The assertion distinguishes physical scan semantics from ACLs.
        self.sql(PG_SQL, """
            CREATE TABLE child_orders () INHERITS (orders);
            GRANT SELECT ON child_orders TO reader;
            INSERT INTO child_orders VALUES (73,1,1,0);
            ALTER ROLE reader SET log_statement = 'all';
        """)
        statement = "SELECT id FROM pg_source.public.orders ORDER BY id"
        _, stock = self.query(statement)
        assert stock == [[-9007199254740993], [73], [9007199254740993]], stock

        assert self.query("SELECT typeof(boundary) FROM mysql_source.addp_test.parcels LIMIT 1")[1] == [["varbinary"]]
        context = Path(__file__).resolve().parents[2] / "business" / "trino"
        image = self.project + ":business-trino-484"
        subprocess.run(["docker", "build", "-t", image, str(context)], check=True, timeout=300)
        config = self.directory / "compose.json"
        definition = json.loads(config.read_text())
        definition["services"]["trino"]["image"] = image
        save_json(config, definition)
        swapped = self.directory / "pg-twin.properties"
        approved_settings = (self.directory / "catalog/pg_source.properties").read_text()
        swapped.write_text(approved_settings.replace("postgres:5432", "pg-twin:5432"))
        from importlib.util import module_from_spec, spec_from_file_location

        spec = spec_from_file_location("trino_config", context / "config.py")
        preflight = module_from_spec(spec)
        spec.loader.exec_module(preflight)
        verify_starrocks_url(preflight, image)
        preflight.check_catalogs(self.directory, image)
        catalog = self.directory / "catalog/pg_source.properties"
        catalog.write_text(swapped.read_text())
        try:
            preflight.check_catalogs(self.directory, image)
        except preflight.PreflightError as error:
            assert str(error) == "pg_source：JDBC 目标与批准来源不一致", str(error)
        else:
            raise AssertionError("offline preflight accepted a repointed JDBC catalog")
        finally:
            catalog.write_text(approved_settings)
        command = ["docker", "compose", "-p", self.project, "-f", str(config), "run", "--rm", "--no-deps",
                   "-v", f"{swapped}:/etc/trino/catalog/pg_source.properties:ro", "--entrypoint", "java",
                   "trino", "-cp", "/opt/addp-trino:/usr/lib/trino/lib/*:/usr/lib/trino/plugin/postgresql/*:/usr/lib/trino/plugin/mysql/*", "StaticCatalogDeployment"]
        rejected = subprocess.run(command, capture_output=True, text=True, timeout=30)
        assert rejected.returncode != 0 and "catalog endpoint differs" in rejected.stderr, "same-name database admission"
        # Keep the host and account fixed, but redirect the catalog to the
        # PostgreSQL instance's existing maintenance database.
        swapped.write_text(approved_settings.replace("/addp_test", "/postgres"))
        changed_database = subprocess.run(command, capture_output=True, text=True, timeout=30)
        assert changed_database.returncode != 0 and "catalog endpoint differs" in changed_database.stderr
        swapped.write_text(approved_settings.replace("connection-user=reader", "connection-user=registration_reader"))
        wrong_account = subprocess.run(command, capture_output=True, text=True, timeout=30)
        assert wrong_account.returncode != 0 and "unverified connector configuration" in wrong_account.stderr
        swapped.write_text(approved_settings.replace("connection-password=" + READER, "connection-password=unusable-fixture"))
        bad_login = subprocess.run(command, capture_output=True, text=True, timeout=30)
        assert bad_login.returncode != 0 and "source database login could not be verified" in bad_login.stderr
        assert "unusable-fixture" not in bad_login.stderr
        save_json(self.output / "deployment.json", {"second_pg_marker": 73, "repointed_catalog_rejected": True,
                                                   "offline_preflight_repointed_catalog_rejected": True,
                                                   "same_server_database_change_rejected": True,
                                                   "unapproved_jdbc_account_rejected": True,
                                                   "unverified_login_rejected": True})
        self.compose("up", "-d", "--no-deps", "--force-recreate", "trino")
        self.endpoint = "http://" + self.compose("port", "trino", "8080", capture_output=True).stdout.strip()
        self.wait(self.coordinator_ready, "Trino with isolated PostgreSQL ONLY connector", 120)
        patched_id, physical = self.query(statement)
        assert physical == [[-9007199254740993], [9007199254740993]], physical
        self.assert_reads(patched_id, ("pg_source", "public", "orders", frozenset({"id"}), True))
        aggregate = self.query("SELECT count(*) FROM pg_source.public.orders")[1]
        assert aggregate == [[2]], aggregate
        assert self.query(JOIN)[1] == ROWS
        self.sql(PG_SQL, "REVOKE SELECT ON orders FROM reader;")
        try:
            _, denied_rows = self.query(statement, "JDBC_ERROR", "ADDP_SOURCE_READ_DENIED")
            assert not denied_rows
        finally:
            self.sql(PG_SQL, "GRANT SELECT ON orders TO reader;")
        assert self.query(JOIN)[1] == ROWS

        def source_reads():
            log = self.sql(PG_SQL, "SELECT pg_read_file(pg_current_logfile('jsonlog'));")
            messages = [record["message"] for line in log.splitlines() if line.strip()
                        and (record := json.loads(line)).get("user") == "reader" and record.get("dbname") == "addp_test"]
            reads = [msg for msg in messages if re.search(r'\bFROM\s+ONLY\s+(?:"addp_test"\.)?"public"\."orders"', msg)]
            if not reads:
                save_json(self.output / "pg-reader-statements.json", [msg for msg in messages if "orders" in msg])
            return reads
        source_statements = self.wait(source_reads, "PostgreSQL reader's logged FROM ONLY on public.orders")
        save_json(self.output / "pg-only.json", {
            "business_image_id": subprocess.check_output(["docker", "image", "inspect", "--format", "{{.Id}}", image], text=True).strip(), "stock_rows": stock, "only_rows": physical,
            "only_aggregate": aggregate, "source_statements": source_statements,
            "connector_source_sha256": hashlib.sha256((context / "CollationAwareQueryBuilder.java").read_bytes()).hexdigest(),
        })

    def verify_spatial(self):
        spatial_id, spatial = self.query("""
            SELECT f.id, ST_GeometryType(f.boundary), ST_Intersects(s.site, f.boundary),
                   ST_X(f.marker), ST_Y(f.marker), to_hex(f.payload)
            FROM pg_source.public.stations s CROSS JOIN mysql_source.addp_test.parcels f
            ORDER BY f.id
        """)
        assert spatial == [
            [1, "ST_Polygon", True, 1, 2, "000000000101000000000000000000F03F0000000000000040"],
            [2, "ST_Polygon", False, None, None, None],
            [3, None, None, None, None, None],
        ], spatial
        spatial_checks = self.assert_reads(
            spatial_id,
            ("pg_source", "public", "stations", frozenset({"site"}), True),
            ("mysql_source", "addp_test", "parcels", frozenset({"id", "boundary", "marker", "payload"}), True))
        save_json(self.output / "spatial.json", {"query_id": spatial_id, "rows": spatial, "checks": spatial_checks})

    def prepare_clickhouse(self, *, sealed_only=False):
        # Keep the ordinary multi-user instance as a negative control. Reopen
        # only the disposable volume with immutable users and no DDL grants.
        config = self.directory / "compose.json"
        spec = json.loads(config.read_text())
        service = spec["services"]["clickhouse"] = {
            "image": "clickhouse/clickhouse-server:25.12.1.649@sha256:7234d193fbeb3a375f21f0bb99040396f68bb2e82cada4f4947d7fcf9638bbf3",
            "environment": {"CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT": "1"},
            "volumes": ["ch_data:/var/lib/clickhouse"],
        }
        if sealed_only:
            service.update(mem_limit="1024m", cpus=2)
        spec.setdefault("volumes", {})["ch_data"] = {}
        save_json(config, spec)
        subprocess.run(["docker", "compose", "-p", self.project, "-f", str(config),
                        "up", "-d", "clickhouse"], check=True, timeout=180)
        self.wait(lambda: self.ready(*CH_SQL, "--query", "SELECT 1"), "ClickHouse", 60)
        self.sql(CH_SQL, """
            CREATE TABLE original (id Int64, marker Int64) ENGINE=MergeTree ORDER BY id;
            INSERT INTO original VALUES (1,101),(2,102);
            CREATE TABLE replacement (id Int64, marker Int64) ENGINE=MergeTree ORDER BY id;
            INSERT INTO replacement VALUES (1,202);
            CREATE VIEW indirect AS SELECT * FROM original;
        """)
        instance = self.sql(CH_SQL, "SELECT serverUUID()")
        users = self.directory / "users.xml"
        server = self.directory / "server.xml"
        server.write_text("""<clickhouse>
            <user_directories replace="replace"><users_xml><path>/etc/clickhouse-server/fixed.xml</path></users_xml></user_directories>
            <access_control_path remove="remove"/>
        </clickhouse>""")
        template = """<clickhouse>
            <profiles><default/><readonly><readonly>1</readonly></readonly></profiles>
            <quotas><default/></quotas>
            <users>
                <default><password/><networks><ip>127.0.0.1</ip><ip>::1</ip></networks><profile>default</profile><quota>default</quota>
                    <grants><query>GRANT SELECT ON system.*</query><query>GRANT {rights} ON default.*</query></grants>
                </default>
                <reader><password>{password}</password><networks><ip>::/0</ip></networks><profile>readonly</profile><quota>default</quota>
                    <grants><query>GRANT SELECT ON default.original</query><query>GRANT SELECT ON default.indirect</query>
                        <query>GRANT SELECT ON system.tables</query><query>GRANT SELECT ON system.columns</query>
                        <query>GRANT SELECT ON system.databases</query><query>GRANT SELECT ON system.user_directories</query>
                        <query>GRANT SELECT ON system.grants</query><query>GRANT SELECT ON system.row_policies</query>
                    </grants>
                </reader>
            </users></clickhouse>"""
        service["volumes"].extend([f"{users}:/etc/clickhouse-server/fixed.xml:ro",
                                   f"{server}:/etc/clickhouse-server/config.d/fixed.xml:ro"])
        save_json(config, spec)
        manifest = self.directory / "sources.json"
        sources = json.loads(manifest.read_text())
        sources.append(dict(catalog="ch_source", engine_id=13, version=4, engine_type="clickhouse",
                            host="clickhouse", port=9000, database="default", user="default",
                            jdbc_host="clickhouse", jdbc_user="reader", jdbc_port=8123, server_uuid=instance))
        save_json(manifest, sources)
        (self.directory / "catalog/ch_source.properties").write_text(
            "connector.name=clickhouse\nconnection-url=jdbc:clickhouse://clickhouse:8123/default\n"
            f"connection-user=reader\nconnection-password={READER}\n")

        def load(rights):
            users.write_text(template.format(rights=rights, password=READER))
            self.compose("up", "-d", "--force-recreate", "clickhouse")
            self.wait(lambda: self.ready(*CH_SQL, "--query", "SELECT 1"), "ClickHouse ACL", 60)
            assert self.sql(CH_SQL, "SELECT serverUUID()") == instance

        if sealed_only:
            load("SELECT, INSERT")
            return
        load("SELECT, INSERT, CREATE TABLE, DROP TABLE")
        other = self.directory / "wrong-instance.json"
        for change, reason in [({"server_uuid": str(uuid.uuid4())}, "ClickHouse identity differs"),
                               ({"jdbc_port": 8124}, "catalog endpoint differs")]:
            save_json(other, [*sources[:-1], {**sources[-1], **change}])
            rejected = subprocess.run([
                "docker", "compose", "-p", self.project, "-f", str(config), "run", "--rm", "--no-deps",
                "-v", f"{other}:/etc/addp-trino/sources.json:ro", "--entrypoint", "java", "trino", "-cp",
                "/opt/addp-trino:/usr/lib/trino/lib/*:/usr/lib/trino/plugin/postgresql/*:/usr/lib/trino/plugin/mysql/*:/usr/lib/trino/plugin/clickhouse/*",
                "StaticCatalogDeployment"], capture_output=True, text=True, timeout=30)
            assert rejected.returncode != 0 and reason in rejected.stderr, reason
        exchange = "EXCHANGE TABLES original AND replacement"
        self.sql(CH_SQL, exchange)
        assert self.sql(CH_SQL, "SELECT marker FROM original") == "202"
        self.sql(CH_SQL, exchange)
        self.compose("up", "-d", "--no-deps", "--force-recreate", "trino")
        self.endpoint = "http://" + self.compose("port", "trino", "8080", capture_output=True).stdout.strip()
        self.wait(self.coordinator_ready, "ClickHouse connector", 90)
        rejected, rows = self.query(CH_QUERY, "JDBC_ERROR", "uncertified ordinary table")
        assert not rows
        self.compose("stop", "clickhouse")
        load("SELECT, INSERT")
        assert self.query(CH_QUERY)[1] == [[101], [102]]
        _, rows = self.query('SELECT marker FROM ch_source."default".indirect', "JDBC_ERROR", "uncertified ordinary table")
        assert not rows
        save_json(self.output / "clickhouse.json", {"mutable_source_denied": rejected, "view_denied": True,
                                                  "wrong_uuid_denied": True, "wrong_jdbc_port_denied": True})

    def verify_worker_ordinary_reads(self):
        # Pause the unchanged source check immediately after it takes the lock
        # so the independent DDL session can observe contention deterministically.
        directory = self.directory / "worker-jdbc"
        directory.mkdir()
        context = Path(__file__).resolve().parents[2] / "business/trino"
        source = (context / "OrdinaryRelations.java").read_text()
        anchor = "            active = null;\n        }"
        assert source.count(anchor) == 1
        (directory / "OrdinaryRelations.java").write_text(source.replace(
            anchor, anchor + "\n        OrdinaryReadObservation.afterLock(product);"))
        observer = context / "test/OrdinaryReadObservation.java"
        (directory / observer.name).write_bytes(observer.read_bytes())
        jar = "io.trino_trino-base-jdbc-484.jar"
        subprocess.run(["docker", "run", "--rm", "--network", "none", "--user", f"{os.getuid()}:{os.getgid()}",
                        "-v", f"{directory}:/work", "--entrypoint", "/bin/bash", self.project + ":business-trino-484", "-ec",
                        "mkdir /work/classes && javac --release 25 -proc:none -cp '/usr/lib/trino/plugin/postgresql/*:/usr/lib/trino/lib/*' "
                        "-d /work/classes /work/*.java && "
                        f"cp -L /usr/lib/trino/plugin/postgresql/{jar} /work/worker.jar && "
                        "jar uf /work/worker.jar -C /work/classes ."], check=True, timeout=120)
        compose = self.directory / "compose.json"
        original = compose.read_bytes()
        spec = json.loads(original)
        spec["services"]["trino"]["volumes"].extend(
            f"{directory}/worker.jar:/usr/lib/trino/plugin/{connector}/{jar}:ro" for connector in ("postgresql", "mysql", "clickhouse"))
        save_json(compose, spec)
        try:
            self.compose("up", "-d", "--no-deps", "--force-recreate", "trino")
            self.endpoint = "http://" + self.compose("port", "trino", "8080", capture_output=True).stdout.strip()
            self.wait(self.coordinator_ready, "instrumented Trino worker", 120)
            results = {}
            for product, admin, ddl, code, query, expected in [
                ("ClickHouse", CH_SQL, "EXCHANGE TABLES original AND replacement", "Code: 497.", CH_QUERY, [[101], [102]]),
                ("PostgreSQL", PG_SQL,
                 "\\set VERBOSITY verbose\nBEGIN; LOCK TABLE ONLY public.orders IN ACCESS EXCLUSIVE MODE NOWAIT; ROLLBACK;",
                 "55P03", "SELECT id FROM pg_source.public.orders ORDER BY id", [[ROWS[0][0]], [ROWS[1][0]]]),
                ("MySQL", MY_SQL, "SET SESSION lock_wait_timeout=1; RENAME TABLE customers TO customers_probe, customers_probe TO customers;",
                 "ERROR 1205", "SELECT id FROM mysql_source.addp_test.customers ORDER BY id", [[1], [2]]),
            ]:
                self.compose("exec", "-T", "trino", "touch", "/tmp/addp-hold-ordinary")
                with ThreadPoolExecutor(max_workers=1) as pool:
                    pending = pool.submit(self.query, query)
                    try:
                        def waiting():
                            if pending.done():
                                raise AssertionError(f"{product} read finished before DDL observation: {pending.result()}")
                            return self.ready("trino", "test", "-f", "/tmp/addp-locked-" + product)
                        self.wait(waiting, product + " worker read lock", 25)
                        try:
                            self.sql(admin, ddl)
                        except subprocess.CalledProcessError as error:
                            assert code in error.stderr, error.stderr
                        else:
                            raise AssertionError(f"{product} concurrent DDL unexpectedly succeeded")
                    finally:
                        self.compose("exec", "-T", "trino", "rm", "-f", "/tmp/addp-hold-ordinary")
                    query_id, rows = pending.result(timeout=25)
                assert rows == expected, rows
                if product == "ClickHouse":
                    assert self.sql(CH_SQL, "SELECT marker FROM replacement") == "202"
                else:
                    self.sql(admin, ddl)
                results[product] = {"query_id": query_id, "rows": rows, "blocked_ddl": code, "ddl_after_read": product != "ClickHouse"}
        finally:
            compose.write_bytes(original)
        self.compose("up", "-d", "--no-deps", "--force-recreate", "trino")
        self.endpoint = "http://" + self.compose("port", "trino", "8080", capture_output=True).stdout.strip()
        self.wait(self.coordinator_ready, "Business Trino with the ordinary table check", 120)
        query_id, rows = self.query(JOIN)
        assert rows == ROWS, rows
        results["join"] = {"query_id": query_id, "rows": rows}
        triple_id, triple_rows = self.query("""
            SELECT p.id, p.amount, m.label, c.marker FROM pg_source.public.orders p
            JOIN mysql_source.addp_test.customers m ON p.customer_id = m.id
            JOIN ch_source."default".original c ON c.id = m.id ORDER BY p.id
        """)
        assert triple_rows == [ROWS[0] + [102], ROWS[1] + [101]], triple_rows
        checks = self.assert_reads(triple_id,
            ("pg_source", "public", "orders", frozenset({"id", "amount", "customer_id"}), True),
            ("mysql_source", "addp_test", "customers", frozenset({"id", "label"}), True),
            ("ch_source", "default", "original", frozenset({"id", "marker"}), True))
        results["three_sources"] = {"query_id": triple_id, "rows": triple_rows, "checks": checks}
        results["views"] = {}
        for product, statement in [
            ("PostgreSQL", "SELECT id FROM pg_source.public.orders_view"),
            ("MySQL", "SELECT held FROM mysql_source.addp_test.slow_read"),
        ]:
            query_id, rows = self.query(statement, "JDBC_ERROR", "uncertified ordinary table")
            assert not rows, rows
            results["views"][product] = {"query_id": query_id, "rows": rows, "worker_denied": True}
        query_id, rows = self.query("SELECT max(amount) FROM pg_source.public.orders")
        assert rows == [[ROWS[1][1]]], rows
        results["coordinator_aggregate"] = {"query_id": query_id, "rows": rows}
        results["cancel"] = {}
        for product, query, admin, observation, lock, release in [
            ("PostgreSQL", "SELECT id FROM pg_source.public.orders", PG_SQL,
             "SELECT pid || ':' || wait_event FROM pg_stat_activity WHERE usename='reader' "
             "AND wait_event_type='Lock' AND query ILIKE 'LOCK TABLE ONLY %orders%';",
             "BEGIN; LOCK TABLE ONLY public.orders IN ACCESS EXCLUSIVE MODE;", "ROLLBACK;"),
            ("MySQL", "SELECT id FROM mysql_source.addp_test.customers", MY_SQL,
             "SELECT CONCAT(ID, ':', STATE) FROM information_schema.PROCESSLIST WHERE USER='reader' "
             "AND STATE='Waiting for table metadata lock' AND (INFO LIKE 'SELECT 1 FROM %customers%LIMIT 0%' "
             "OR INFO LIKE 'SELECT CASE%information_schema.tables%customers%');",
             "LOCK TABLES customers WRITE;", "UNLOCK TABLES;"),
        ]:
            canceled = self.cancel(query, admin, observation, lock, release)
            assert "source_cleared_ms" in canceled, canceled
            results["cancel"][product] = canceled
        recovery_id, recovered = self.query(JOIN)
        assert recovered == ROWS, recovered
        results["recovery"] = {"query_id": recovery_id, "rows": recovered}
        save_json(self.output / "worker-ordinary.json", results)

    def verify_develop_callback(self):
        # Only the short-lived coordinator certificate leaves its owner. Mount
        # the callback server key and coordinator key into separate processes.
        certs = self.directory / "certs"
        generate_tls(certs, "127.0.0.1")
        configure_tls(self.directory, "127.0.0.1", 8444)
        compose = self.directory / "compose.json"
        spec = json.loads(compose.read_text())
        spec["services"]["trino"]["volumes"].extend(
            f"{certs / name}:/proof/{name}:ro" for name in ("client-ca.crt", "coordinator.p12"))
        save_json(compose, spec)
        self.compose("up", "-d", "--no-deps", "--force-recreate", "trino")
        self.endpoint = "http://" + self.compose("port", "trino", "8080", capture_output=True).stdout.strip()
        self.wait(self.coordinator_ready, "Business Trino HTTPS and authenticated OPA", 120)
        container = self.compose("ps", "-q", "trino", capture_output=True).stdout.strip()
        binary = self.directory / "callback-test"
        package = Path(__file__).resolve().parents[2] / "develop/backend/internal/trino"
        subprocess.run(["go", "test", "-c", "-tags", "trino_admission", "-o", str(binary),
                        *(str(f) for f in sorted(package.glob("*.go")))], check=True, timeout=180,
                       env={**os.environ, "CGO_ENABLED": "0", "GOOS": "linux", "GOWORK": "off", "GO111MODULE": "off"})
        mounts = [arg for name in ("server.crt", "server.key", "client-ca.crt")
                  for arg in ("-v", f"{certs / name}:/proof/{name}:ro")]
        registration = self.directory / "coordinator.json"
        save_json(registration, {"endpoint": "https://127.0.0.1:8443",
                                 "certificate_sha256": certificate_fingerprint(certs / "coordinator.crt")})
        approved = "/proof/coordinators/7/21/1"
        run_probe = ["docker", "run", "--rm", "--user", f"{os.getuid()}:{os.getgid()}",
                     "--network", "container:" + container, *mounts,
                     "-v", f"{self.directory / 'sources.json'}:{approved}/sources.json:ro",
                     "-v", f"{registration}:{approved}/coordinator.json:ro",
                     "-v", f"{self.output}:/evidence"]
        subprocess.run([*run_probe, "-v", f"{binary}:/probe:ro", PYTHON,
                        "/probe", "-test.run", "^TestNativeCoordinatorCallback$", "-test.v"], check=True, timeout=90)
        root = package.parents[3]
        develop_binary = self.build_linux_test(root, "develop/backend", "./internal/service", "develop-trino-test")
        system_binary = self.build_linux_test(root, "system/backend", "./internal/engineaccess", "system-trino-test")
        state = self.directory / "authority-state"
        state.mkdir(mode=0o700)
        subprocess.run([*run_probe, "-v", f"{develop_binary}:/develop-probe:ro",
                        "-v", f"{system_binary}:/system-probe:ro", "-v", f"{state}:/state",
                        "-e", f"ADDP_TRINO_PROJECTION_DSN=postgres://postgres:{ADMIN}@postgres:5432/addp_test?sslmode=disable",
                        "-e", f"ADDP_TRINO_SYSTEM_TEST_DSN=postgres://postgres:{ADMIN}@pg-twin:5432/addp_test?sslmode=disable",
                        "-v", f"{Path(__file__).resolve()}:/probe.py:ro", PYTHON,
                        "python", "/probe.py", "--develop-authority"], check=True, timeout=260)

    def build_linux_test(self, root, module, package, name):
        binary = self.directory / name
        build = ["go", "test", "-c", "-tags", "trino_admission,netgo,osusergo", "-ldflags",
                 "-linkmode=external -extldflags=-static", "-o"]
        build_env = {**os.environ, "CGO_ENABLED": "1", "GOWORK": "off"}
        if platform.system() == "Linux":
            subprocess.run([*build, str(binary), package], check=True,
                           timeout=300, cwd=root / module, env=build_env)
        else:
            module_cache = subprocess.check_output(["go", "env", "GOMODCACHE"], text=True, timeout=10).strip()
            cache = subprocess.check_output(["go", "env", "GOCACHE"], text=True, timeout=10).strip()
            subprocess.run(["docker", "run", "--rm", "--user", f"{os.getuid()}:{os.getgid()}",
                            "-v", f"{root}:/source:ro", "-v", f"{module_cache}:/deps:ro",
                            "-v", f"{cache}:/cache", "-v", f"{self.directory}:/work", "-w", "/source/" + module,
                            "-e", "GOMODCACHE=/deps", "-e", "GOWORK=off", "-e", "GOCACHE=/cache",
                            "-e", "CGO_ENABLED=1", GO_COMPILER, *build, "/work/" + binary.name, package],
                           check=True, timeout=420)
        return binary

    def cleanup(self):
        self.compose("down", "--volumes", "--remove-orphans", capture_output=True)
        image = self.project + ":business-trino-484"
        if subprocess.check_output(["docker", "image", "ls", "-q", image], text=True).strip():
            subprocess.run(["docker", "image", "rm", image], check=True, timeout=30)
        filters = ["--filter", f"label=com.docker.compose.project={self.project}"]
        remaining = {
            kind: subprocess.check_output(["docker", kind, "ls", flag, *filters], text=True, timeout=10).split()
            for kind, flag in [("container", "-aq"), ("volume", "-q"), ("network", "-q")]
        }
        save_json(self.output / "cleanup.json", remaining)
        assert not any(remaining.values()), remaining


def verify_starrocks_url(preflight, image):
    # Offline URL validation only. The launcher checks the truststore contents at login.
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        catalog = root / "catalog"
        catalog.mkdir()
        save_json(root / "sources.json", [dict(catalog="sr", engine_id=32, version=1, engine_type="starrocks",
                  host="fe", port=9030, database="business", user="reader", jdbc_host="fe", jdbc_user="reader",
                  server_certificate_sha256="a" * 64)])
        (catalog / "sr.p12").touch()
        endpoint = "jdbc:mysql://fe:9030"
        tls = "?sslMode=VERIFY_IDENTITY&trustCertificateKeyStoreUrl=file:/etc/trino/catalog/sr.p12&trustCertificateKeyStorePassword="
        for suffix in (tls, "/business" + tls, "", "?sslMode=PREFERRED"):
            (catalog / "sr.properties").write_text(
                f"connector.name=mysql\nconnection-user=reader\nconnection-url={endpoint}{suffix}\n")
            try:
                preflight.check_catalogs(root, image)
            except preflight.PreflightError as error:
                assert suffix != tls and str(error) == "sr：JDBC 目标与批准来源不一致", str(error)
            else:
                assert suffix == tls, "accepted unapproved StarRocks URL"


def openssl(certs, *args):
    subprocess.run(["openssl", *args], cwd=certs, check=True, stdout=subprocess.DEVNULL,
                   stderr=subprocess.PIPE, timeout=20)


def issue_tls_leaf(certs, name, subject, host, usage, serial):
    openssl(certs, "req", "-newkey", "rsa:2048", "-nodes", "-subj", "/CN=" + subject,
            "-keyout", name + ".key", "-out", name + ".csr")
    (certs / "extensions").write_text(f"subjectAltName=IP:{host}\nextendedKeyUsage={usage}\n")
    openssl(certs, "x509", "-req", "-in", name + ".csr", "-CA", "client-ca.crt", "-CAkey", "ca.key",
            "-set_serial", serial, "-days", "1", "-extfile", "extensions", "-out", name + ".crt")


def issue_coordinator(certs, name, serial):
    issue_tls_leaf(certs, name, "coordinator", "127.0.0.1", "serverAuth,clientAuth", serial)
    openssl(certs, "pkcs12", "-export", "-inkey", name + ".key", "-in", name + ".crt",
            "-certfile", "client-ca.crt", "-out", name + ".p12", "-passout", "pass:fixture")
    # Trino runs as UID 1000 and reads the explicit mount from a private directory.
    (certs / (name + ".p12")).chmod(0o644)


def generate_tls(certs, callback_host):
    certs.mkdir()
    openssl(certs, "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-subj", "/CN=Trino admission CA",
            "-days", "1", "-keyout", "ca.key", "-out", "client-ca.crt")
    issue_tls_leaf(certs, "server", "server", callback_host, "serverAuth", "2")
    issue_coordinator(certs, "coordinator", "3")
    (certs / "client-ca.crt").chmod(0o644)


def certificate_fingerprint(path):
    leaf = subprocess.check_output(["openssl", "x509", "-in", str(path), "-outform", "DER"], timeout=10)
    return hashlib.sha256(leaf).hexdigest()


def configure_tls(directory, callback_host, callback_port):
    opa = directory / "access-control.properties"
    opa.write_text(f"access-control.name=opa\nopa.policy.uri=https://{callback_host}:{callback_port}/v1/trino/allow\n"
                   "opa.identity.extra-credentials-keys=addp_phase\n"
                   "opa.http-client.key-store-path=/proof/coordinator.p12\n"
                   "opa.http-client.key-store-password=fixture\nopa.http-client.trust-store-path=/proof/client-ca.crt\n")
    with (directory / "config.properties").open("a") as f:
        f.write("http-server.https.enabled=true\nhttp-server.https.port=8443\n"
                "http-server.https.keystore.path=/proof/coordinator.p12\n"
                "http-server.https.keystore.key=fixture\n"
                f"internal-communication.shared-secret={secrets.token_hex(64)}\n")


def configure_online_worker(directory, spec):
    coordinator = directory / "config.properties"
    config = coordinator.read_text().replace("node-scheduler.include-coordinator=true",
                                             "node-scheduler.include-coordinator=false")
    config = config.replace("discovery.uri=http://127.0.0.1:8080", "discovery.uri=http://business-trino:8080")
    coordinator.write_text(config + "query-manager.required-workers-max-wait=8s\n")
    worker = directory / "worker.properties"
    worker.write_text("\n".join(
        "coordinator=false" if line == "coordinator=true" else line
        for line in config.splitlines()
        if not line.startswith(("node-scheduler.", "http-server.https."))
    ) + "\n")
    access_control = directory / "worker-access-control.properties"
    access_control.write_text("\n".join(
        line for line in (directory / "access-control.properties").read_text().splitlines()
        if not line.startswith("opa.http-client.key-store-")
    ) + "\n")
    spec["services"]["trino-worker"] = {
        "image": "addp/business-trino:484",
        "mem_limit": "2g",
        "volumes": [
            f"{directory / 'sources.json'}:/etc/addp-trino/sources.json:ro",
            f"{directory / 'catalog'}:/etc/trino/catalog:ro",
            f"{worker}:/etc/trino/config.properties:ro",
            f"{access_control}:/etc/trino/access-control.properties:ro",
            f"{directory / 'readonly.properties'}:/etc/trino/readonly.properties:ro",
            f"{directory / 'client-ca.crt'}:/proof/client-ca.crt:ro",
        ],
    }


def wait_for_active_workers(probe, coordinator, expected):
    # A stopped container can still be scheduled until Trino refreshes its node view.
    # Read the coordinator JVM locally without a SQL query or a management port.
    started = time.monotonic()

    def observed():
        output = subprocess.check_output(
            ["docker", "exec", "-i", coordinator, "java", "-Xmx48m", "--source", "25", "/dev/stdin"],
            text=True, timeout=10, input="""
import com.sun.tools.attach.VirtualMachine;
import javax.management.ObjectName;
import javax.management.remote.*;
void main() throws Exception {
    var vm = VirtualMachine.attach("1");
    var url = new JMXServiceURL(vm.startLocalManagementAgent());
    vm.detach();
    try (var connection = JMXConnectorFactory.connect(url)) {
        var manager = new ObjectName("trino.node:name=CoordinatorNodeManager");
        System.out.println(connection.getMBeanServerConnection().getAttribute(manager, "ActiveWorkerCount"));
    }
}
""")
        count = int(output)
        if count == expected:
            return {"count": count, "elapsed_ms": round((time.monotonic() - started) * 1000)}

    return probe.wait(observed, f"coordinator to observe {expected} active Trino Workers", 30)


def online_worker(probe, network):
    container = probe.compose("ps", "-q", "trino-worker", capture_output=True).stdout.strip()
    if not container:
        raise ValueError("Trino fixture Worker is not running")
    image, address = online_node(container, network)

    def ready():
        try:
            with urllib.request.urlopen(f"http://{address}:8080/v1/info", timeout=2) as response:
                info = json.load(response)
        except OSError:
            return False
        return info["coordinator"] is False and info["starting"] is False and info["nodeVersion"]["version"] == "484"

    probe.wait(ready, "dedicated Trino Worker", 120)
    return container, image, address


def online_node(container, network):
    value = subprocess.check_output(["docker", "inspect", "-f",
                                     '{{.Image}}|{{with index .NetworkSettings.Networks "' + network +
                                     '"}}{{.IPAddress}}{{end}}', container], text=True, timeout=15).strip()
    image, address = value.split("|")
    return image, str(ip_address(address))


def online(action):
    if (os.environ.get("GITHUB_ACTIONS") != "true" or os.environ.get("ADDP_ONLINE_HOSTED") != "1"
            or os.environ.get("ADDP_ONLINE_TEST") != "1" or os.environ.get("ONLINE_SUITE") != "trino-consumer-flow"
            or platform.system() != "Linux" or platform.machine() != "x86_64"):
        raise ValueError("Trino Online requires the isolated Linux x86_64 Hosted profile")
    private = Path(os.environ["ADDP_ONLINE_SECRET_DIR"])
    output = Path(os.environ["ADDP_ONLINE_ARTIFACT_DIR"])
    directory = private / "trino"
    state = directory / "project"
    root = Path(__file__).resolve().parents[2]
    business_network = "business_business-network"
    business_state = root / "business/.business-state"
    business_resources = (("network", business_network), ("container", "business-trino"),
                          ("image", "addp/business-trino:484"))

    def business(operation):
        script = root / "business/scripts" / f"{operation}.sh"
        subprocess.run(["bash", str(script), "-trino"], check=True, timeout=600,
                       env={**os.environ, "TRINO_CONFIG_DIR": str(directory)})
    if action == "stop" and not state.exists():
        return
    probe = Probe(directory, output)
    if action == "start":
        if business_state.exists():
            raise ValueError("Trino Online requires a fresh Business deployment state")
        for resource, name in business_resources:
            if subprocess.run(["docker", resource, "inspect", name], capture_output=True, timeout=15).returncode == 0:
                raise ValueError(f"Trino Online requires a fresh Business {resource}")
        directory.mkdir(mode=0o700)
        state.write_text(probe.project)
        probe.configure()
        spec = json.loads((directory / "compose.json").read_text())
        spec["services"].pop("pg-twin")
        spec["services"].pop("policy")
        spec["services"]["postgres"]["command"].extend(("-c", "log_statement=all"))
        spec["services"].pop("trino")
        spec["networks"] = {"default": {"name": business_network, "labels": {"com.addp.owner": "business"}}}
        save_json(directory / "compose.json", spec)
        probe.compose("up", "-d", "postgres", "mysql")
        probe.seed(native_admission=False)
        probe.sql(MY_SQL, "SET GLOBAL log_output='TABLE'; SET GLOBAL general_log=ON;")
        network = business_network
        port = 8444
        gateway = subprocess.check_output(["docker", "network", "inspect", "-f", "{{(index .IPAM.Config 0).Gateway}}",
                                           network], text=True, timeout=15).strip()
        ip_address(gateway)
        certs = directory / "certs"
        generate_tls(certs, gateway)
        configure_tls(directory, gateway, port)
        for name in ("client-ca.crt", "coordinator.p12"):
            (directory / name).write_bytes((certs / name).read_bytes())
            (directory / name).chmod(0o644)
        configure_online_worker(directory, spec)
        save_json(directory / "compose.json", spec)
        with socket.socket() as endpoint:
            endpoint.bind(("127.0.0.1", 0))
            https_port = endpoint.getsockname()[1]
        save_json(directory / "coordinator.json", {"endpoint": f"https://127.0.0.1:{https_port}",
                                                   "certificate_sha256": certificate_fingerprint(certs / "coordinator.crt")})
        (directory / "callback-listen").write_text(f"{gateway}:{port}")
        return

    probe.project = state.read_text()
    if not re.fullmatch(r"addp-trino-[0-9a-f]{12}", probe.project):
        raise ValueError("unexpected Trino fixture project")
    if action == "stop":
        try:
            container = subprocess.run(["docker", "container", "inspect", "business-trino"],
                                       capture_output=True, timeout=15)
            if container.returncode == 0:
                # The public stop command first verifies Compose ownership.
                business("stop")
                subprocess.run(["docker", "container", "rm", "business-trino"], check=True, timeout=20)
        finally:
            probe.cleanup()
        image = "addp/business-trino:484"
        if subprocess.run(["docker", "image", "inspect", image], capture_output=True, timeout=15).returncode == 0:
            subprocess.run(["docker", "image", "rm", image], check=True, timeout=30)
        for name in ("network.env", "docker-compose.network.yml"):
            (business_state / name).unlink(missing_ok=True)
        if business_state.exists():
            business_state.rmdir()
        remaining = {
            kind: subprocess.run(["docker", kind, "inspect", name], capture_output=True, timeout=15).returncode == 0
            for kind, name in business_resources
        }
        save_json(output / "trino-business-cleanup.json", remaining)
        if any(remaining.values()):
            raise ValueError(f"Business Trino cleanup left resources: {remaining}")
        return

    from importlib import import_module
    support = import_module("scripts.test.security-transfer-protection-online")
    registration = import_module("scripts.test.online-engine-registration")
    gateway = support.required_environment("GATEWAY_URL")
    def client(key):
        return support.GatewayClient(gateway, support.required_environment(key), 30)

    def verify_registration(expected, approval):
        operator = client("ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN")
        registered = operator.request("GET", f"/api/v1/system/engines/{expected['id']}", (200,)).payload
        endpoint = urllib.parse.urlsplit(approval["endpoint"])
        address = {"host": endpoint.hostname, "port": endpoint.port, "protocol": endpoint.scheme}
        if (registered["id"] != expected["id"] or registered["version"] != expected["version"]
                or registered["connection_version"] != expected["connection_version"]
                or any(registered["connection_info"].get(key) != value for key, value in address.items())):
            raise ValueError("Trino coordinator registration changed")
        for source in expected["sources"]:
            current = operator.request("GET", f"/api/v1/system/engines/{source['engine_id']}", (200,)).payload
            if (current["id"] != source["engine_id"] or current["connection_version"] != source["version"]
                    or current["engine_type"] != source["engine_type"]
                    or any(current["connection_info"].get(key) != source[key]
                           for key in ("host", "port", "database", "user"))):
                raise ValueError("Trino source registration changed")

    grants_file = directory / "grants.json"
    expected_file = directory / "expectations.json"
    if action == "prepare":
        consumer = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
        operator = client("ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN")
        authorizer = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
        tenant = int(support.required_environment("ADDP_ONLINE_TEST_TENANT_ID"))
        auth = consumer.request("GET", "/api/v1/system/auth/context", (200,)).payload
        permissions = {"system.engine_catalog.read", "meta.catalog.read", "manager.data_item.read", "manager.content.read",
                       "develop.task.read", "develop.task.execute", "develop.data_read.execute", "system.execution_authorization.create"}
        if auth["context"]["tenant_id"] != str(tenant) or auth["principal"]["type"] != "user" or {
                permission for role in auth["authorization"]["role_assignments"] for permission in role["permissions"]
        } != permissions:
            raise ValueError("unexpected Trino Online consumer")
        network = business_network
        sources, items = [], []
        grants = []
        def pending(engine, request_id, target):
            grants.append({"engine": engine, "request_id": request_id})
            save_json(grants_file, grants)
        for kind, service, catalog, port, namespace, term, table in (
            ("postgresql", "postgres", "pg_source", 5432, "public", "schema", "orders"),
            ("mysql", "mysql", "mysql_source", 3306, "addp_test", "database", "customers"),
        ):
            container = probe.compose("ps", "-q", service, capture_output=True).stdout.strip()
            address = subprocess.check_output(["docker", "inspect", "-f",
                                               '{{with index .NetworkSettings.Networks "' + network + '"}}{{.IPAddress}}{{end}}',
                                               container], text=True, timeout=15).strip()
            if not re.fullmatch(r"\d+\.\d+\.\d+\.\d+", address):
                raise ValueError("source has no address on the owned Trino fixture network")
            name = "Trino source " + kind
            info = {"host": address, "port": port, "database": "addp_test",
                    "user": "registration_reader", "password": REGISTRATION_READER}
            if kind == "postgresql":
                info["sslmode"] = "disable"
            descriptor = {"name": name, "engine_type": kind, "engine_origin": "general", "connection_info": info}
            engine = registration.register_engine(operator.base_url, operator.token, descriptor)
            registered = operator.request("GET", f"/api/v1/system/engines/{engine}", (200,)).payload
            version = int(registered["connection_version"])
            sources.append({"engine_id": engine, "version": version, "engine_type": kind, "catalog": catalog,
                            "host": address, "port": port, "database": "addp_test", "user": info["user"],
                            "jdbc_host": address, "jdbc_user": "reader"})
            sql_url = f"jdbc:{kind}://{address}:{port}" + ("/addp_test" if kind == "postgresql" else "")
            (directory / "catalog" / f"{catalog}.properties").write_text(
                f"connector.name={kind}\nconnection-url={sql_url}\nconnection-user=reader\nconnection-password={READER}\n")
            support.wait_for_scan(authorizer, engine, time.monotonic() + 120, scan_depth="basic",
                                  targets=[f"addp://engine/{engine}/path/{namespace}/{table}?type=table"])
            registration.initialize_exact_record_read_grants(
                authorizer, consumer, tenant, [(engine, term, namespace, table)],
                scan_preparation=True, on_pending=pending,
            )
            item = support.find_item(consumer, engine, f"{namespace}.{table}", "table")
            items.append({"id": engine, "name": name, "catalog": catalog, "namespace": namespace,
                          "table": table, "locator": support.build_item_locator(engine, item)})
        save_json(directory / "sources.json", sources)
        # The same public entry used by a local owner builds and starts the coordinator.
        business("start")
        probe.compose("up", "-d", "--no-deps", "trino-worker")
        worker_container, worker_image, worker_address = online_worker(probe, business_network)
        approval = json.loads((directory / "coordinator.json").read_text())
        endpoint = urllib.parse.urlsplit(approval["endpoint"])
        descriptor = {"name": "Hosted Business Trino", "engine_type": "trino", "engine_origin": "general",
                      "connection_info": {"host": endpoint.hostname, "port": endpoint.port, "protocol": endpoint.scheme}}
        target = registration.register_engine(operator.base_url, operator.token, descriptor)
        registered = operator.request("GET", f"/api/v1/system/engines/{target}", (200,)).payload
        options = "/api/v1/develop/engines"
        if any(entry["id"] == target for entry in consumer.request("GET", options, (200,)).payload):
            raise ValueError("unapproved Trino target was available to the ordinary consumer")
        approved = directory / "certs" / "coordinators" / str(tenant) / str(target) / str(registered["connection_version"])
        approved.mkdir(parents=True, mode=0o700)
        for name in ("coordinator.json", "sources.json"):
            (approved / name).write_bytes((directory / name).read_bytes())
        if not any(entry["id"] == target for entry in consumer.request("GET", options, (200,)).payload):
            raise ValueError("approved Trino target was absent from normal Develop discovery")
        # Exercise both public entry points before the actual browser query.
        def container_id():
            return subprocess.check_output(["docker", "inspect", "-f", "{{.Id}}", "business-trino"],
                                           text=True, timeout=15).strip()
        original_container = container_id()
        business("start")
        if container_id() != original_container:
            raise ValueError("duplicate Trino start replaced the running coordinator")
        business("restart")
        restarted_container = container_id()
        current = operator.request("GET", f"/api/v1/system/engines/{target}", (200,)).payload
        if restarted_container == original_container or current["version"] != registered["version"]:
            raise ValueError("Trino restart changed the registration version or failed to recreate")
        for name in ("coordinator.json", "sources.json"):
            if (approved / name).read_bytes() != (directory / name).read_bytes():
                raise ValueError("Trino restart changed the approved deployment")
        if not any(entry["id"] == target for entry in consumer.request("GET", options, (200,)).payload):
            raise ValueError("Trino restart invalidated the current deployment approval")
        verify_registration({"id": target, "version": current["version"],
                             "connection_version": registered["connection_version"], "sources": sources}, approval)
        coordinator_image, coordinator_address = online_node(restarted_container, business_network)
        if coordinator_image != worker_image or coordinator_address == worker_address:
            raise ValueError("Trino requires two distinct nodes using the same Business image")
        save_json(output / "trino-worker-topology.json", {
            "coordinator_address": coordinator_address, "worker_address": worker_address,
            "image_id": worker_image, "worker_container": worker_container,
            "coordinator_config": {"coordinator": True, "include_coordinator": False},
            "worker_config": {"coordinator": False},
        })
        save_json(output / "trino-business-lifecycle.json", {
            "engine_id": target, "engine_version": current["version"], "endpoint": approval["endpoint"],
            "original_container": original_container, "restarted_container": restarted_container,
            "idempotent_start": True, "approval_reused": True, "sources": sources,
        })
        save_json(expected_file, {"name": descriptor["name"], "id": target, "version": current["version"],
                                 "connection_version": current["connection_version"], "worker_address": worker_address,
                                 "items": items, "sources": sources, "tenant": str(tenant),
                                 "user": auth["principal"]["id"], "permissions": sorted(permissions), "query": JOIN.strip()})
        return
    if action in ("rotate", "approve-rotation"):
        expected = json.loads(expected_file.read_text())
        certs = directory / "certs"
        approved = certs / "coordinators" / expected["tenant"] / str(expected["id"]) / str(expected["connection_version"])
        business_approval = directory / "coordinator.json"
        develop_approval = approved / "coordinator.json"
        initial = json.loads(develop_approval.read_text())
        deployment = json.loads(business_approval.read_text())
        if ((approved / "sources.json").read_bytes() != (directory / "sources.json").read_bytes()
                or initial["endpoint"] != deployment["endpoint"]):
            raise ValueError("certificate rotation changed the Trino endpoint or source bindings")
        if action == "rotate":
            if initial != deployment:
                raise ValueError("Trino rotation must begin with the current approved certificate")
            issue_coordinator(certs, "coordinator-next", "4")
            deployment["certificate_sha256"] = certificate_fingerprint(certs / "coordinator-next.crt")
            if deployment == initial:
                raise ValueError("Trino rotation did not issue a new leaf certificate")
            (certs / "coordinator-next.p12").replace(directory / "coordinator.p12")
            save_json(business_approval, deployment)
            business("restart")
            if json.loads(develop_approval.read_text()) != initial:
                raise ValueError("Business rotation modified Develop's approval")
            return
        verify_registration(expected, deployment)
        if initial == deployment:
            raise ValueError("Trino rotation no longer has an earlier approved leaf")
        next_approval = develop_approval.with_suffix(".next")
        save_json(next_approval, deployment)
        next_approval.replace(develop_approval)
        save_json(output / "trino-certificate-rotation.json", {
            "engine_id": expected["id"], "engine_version": expected["version"], "endpoint": deployment["endpoint"],
            "previous_leaf_sha256": initial["certificate_sha256"],
            "current_leaf_sha256": deployment["certificate_sha256"],
            "sources_sha256": hashlib.sha256((approved / "sources.json").read_bytes()).hexdigest(),
            "ca_sha256": hashlib.sha256((certs / "client-ca.crt").read_bytes()).hexdigest(),
        })
        return
    if action in ("advance-source-version", "approve-source-version"):
        expected = json.loads(expected_file.read_text())
        source_file = directory / "sources.json"
        approval = json.loads((directory / "coordinator.json").read_text())
        approved_file = directory / "certs" / "coordinators" / expected["tenant"] / str(expected["id"]) / str(expected["connection_version"]) / "sources.json"
        original = source_file.read_bytes()
        if original != approved_file.read_bytes() or json.loads(original) != expected["sources"]:
            raise ValueError("Trino started with different Business and Develop source bindings")
        operator = client("ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN")
        pg = expected["sources"][0]
        if pg["engine_type"] != "postgresql":
            raise ValueError("expected an isolated PostgreSQL source")
        path = f"/api/v1/system/engines/{pg['engine_id']}"
        evidence_file = output / "trino-source-binding-versions.json"
        grants_sha256 = hashlib.sha256(grants_file.read_bytes()).hexdigest()
        if action == "advance-source-version":
            verify_registration(expected, approval)
            before = operator.request("GET", path, (200,)).payload
            metadata = operator.request("PUT", path, (200,), {"version": before["version"],
                                        "description": "Isolated Trino binding version acceptance"}).payload
            if metadata["version"] <= before["version"] or metadata["connection_version"] != pg["version"]:
                raise ValueError("metadata edit invalidated the approved source")
            verify_registration(expected, approval)
            # Change only the isolated registration credential. The JDBC reader and grants stay fixed.
            rotated = REGISTRATION_READER + "-rotated"
            probe.sql(PG_SQL, f"ALTER ROLE registration_reader PASSWORD '{rotated}';")
            current = operator.request("PUT", path, (200,), {"version": metadata["version"],
                                       "connection_info": {"password": rotated}}).payload
            next_version = current["connection_version"]
            if next_version <= metadata["version"] or next_version != current["version"]:
                raise ValueError("registration credential rotation did not advance the source binding")
            evidence = {"source_engine_id": pg["engine_id"], "catalog": pg["catalog"],
                        "approved_version": pg["version"], "current_version": next_version,
                        "metadata_edit_version": metadata["version"], "unchanged_connection_version": metadata["connection_version"],
                        "before_manifest_sha256": hashlib.sha256(original).hexdigest(),
                        "grants_sha256": grants_sha256}
            pg["version"] = next_version
            verify_registration(expected, approval)
            save_json(evidence_file, evidence)
            return
        stale_report = json.loads((output / "trino-source-binding-stale.json").read_text())
        evidence = json.loads(evidence_file.read_text())
        if (evidence["approved_version"] != pg["version"] or evidence["source_engine_id"] != pg["engine_id"]
                or evidence["before_manifest_sha256"] != hashlib.sha256(original).hexdigest()
                or evidence["grants_sha256"] != grants_sha256
                or stale_report["error_code"] != "trino_source_binding_stale"
                or stale_report["native_source_selects"] != {"postgresql": 0, "mysql": 0}):
            raise ValueError("missing stale binding proof or original table grants")
        log_fields = {
            "msg": "Trino source binding is stale", "execution_id": stale_report["execution_id"],
            "tenant_id": int(expected["tenant"]), "trino_engine_id": str(expected["id"]),
            "source_engine_id": pg["engine_id"], "catalog": pg["catalog"],
            "approved_version": str(pg["version"]), "current_version": evidence["current_version"],
        }
        log_root = Path(os.environ.get("ADDP_RUNTIME_LOG_ROOT") or root / "logs/runtime")

        def matching_system_log():
            for log in (log_root / "system").glob("*/*.jsonl"):
                with log.open() as entries:
                    for line in entries:
                        if not line.endswith("\n") or log_fields["msg"] not in line:
                            continue
                        entry = json.loads(json.loads(line)["message"])
                        if all(entry.get(key) == value for key, value in log_fields.items()):
                            return {key: entry[key] for key in log_fields}

        evidence["operator_log"] = probe.wait(matching_system_log, "Trino stale binding in System runtime logs")
        pg["version"] = evidence["current_version"]
        verify_registration(expected, approval)
        probe.compose("stop", "trino-worker")
        save_json(source_file, expected["sources"])
        next_approval = approved_file.with_suffix(".next")
        next_approval.write_bytes(source_file.read_bytes())
        next_approval.replace(approved_file)
        business("restart")
        probe.compose("start", "trino-worker")
        _, _, expected["worker_address"] = online_worker(probe, business_network)
        verify_registration(expected, approval)
        save_json(expected_file, expected)
        evidence["approved_manifest_sha256"] = hashlib.sha256(approved_file.read_bytes()).hexdigest()
        save_json(evidence_file, evidence)
        return

    if action in ("revoke", "cleanup"):
        if not grants_file.exists():
            return
        if action == "revoke":
            verify_registration(json.loads(expected_file.read_text()),
                                json.loads((directory / "coordinator.json").read_text()))
            lifecycle = output / "trino-worker-rejoin.json"
            evidence = json.loads(lifecycle.read_text())
            evidence["registration_verified_after_recovery"] = True
            save_json(lifecycle, evidence)
        authorizer = client("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")
        grants = json.loads(grants_file.read_text())
        for grant in reversed(grants if action == "cleanup" else grants[1:]):
            authorizer.request("POST", f"/api/v1/system/engines/{grant['engine']}/access_grants/{grant['request_id']}/revoke",
                               (200, 404) if action == "cleanup" else (200,), {"reason": "Close this isolated Trino Online source grant"})
            grants.remove(grant)
            save_json(grants_file, grants)
        return

    if any(os.environ.get(key) for key in ("ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN", "ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN")):
        raise ValueError("Trino Worker lifecycle and browser phases must run without fixture operator credentials")
    expected = json.loads(expected_file.read_text())
    if action in ("stop-worker", "rejoin-worker"):
        coordinator = subprocess.check_output(["docker", "inspect", "-f", "{{.Id}}", "business-trino"],
                                              text=True, timeout=15).strip()
        lifecycle = output / "trino-worker-rejoin.json"
        previous_topology = json.loads((output / "trino-worker-topology.json").read_text())
        approved = directory / "certs" / "coordinators" / expected["tenant"] / str(expected["id"]) / str(expected["connection_version"])
        state_before = {
            "coordinator_container": coordinator, "engine_id": expected["id"], "engine_version": expected["version"],
            "approved_files_sha256": {name: hashlib.sha256((approved / name).read_bytes()).hexdigest()
                                      for name in ("coordinator.json", "sources.json")},
            "fixture_grants_sha256": hashlib.sha256(grants_file.read_bytes()).hexdigest(),
        }
        if action == "stop-worker":
            before = wait_for_active_workers(probe, coordinator, 1)
            probe.compose("stop", "trino-worker")
            running = subprocess.check_output(["docker", "inspect", "-f", "{{.State.Running}}",
                                               previous_topology["worker_container"]], text=True, timeout=15).strip()
            if running != "false":
                raise ValueError("Trino Worker was still running after stop")
            stopped = wait_for_active_workers(probe, coordinator, 0)
            save_json(lifecycle, {"before_rejoin": state_before, "worker_stopped": True,
                                  "active_workers_before_stop": before, "active_workers_after_stop": stopped,
                                  "previous_worker_address": expected["worker_address"]})
            return
        evidence = json.loads(lifecycle.read_text())
        if evidence["before_rejoin"] != state_before or not evidence["worker_stopped"]:
            raise ValueError("Trino registration prerequisites changed while the Worker was stopped")
        probe.compose("start", "trino-worker")
        worker, image, address = online_worker(probe, business_network)
        if worker != previous_topology["worker_container"] or image != previous_topology["image_id"]:
            raise ValueError("Trino rejoin did not restart the same fixture Worker")
        evidence["active_workers_after_rejoin"] = wait_for_active_workers(probe, coordinator, 1)
        expected["worker_address"] = address
        save_json(expected_file, expected)
        evidence.update(worker_rejoined=True, worker_container=worker, rejoined_worker_address=address)
        save_json(lifecycle, evidence)
        return

    reports = {"run": "trino-workbench", "denied": "trino-workbench-denied",
               "rotation-blocked": "trino-rotation-blocked", "rotation-recovered": "trino-rotation-recovered",
               "worker-unavailable": "trino-worker-unavailable", "worker-recovered": "trino-worker-recovered",
               "source-binding-stale": "trino-source-binding-stale", "source-binding-recovered": "trino-source-binding-recovered"}
    if action not in reports:
        raise ValueError(f"unknown Trino Hosted action: {action}")
    report = output / (reports[action] + ".json")
    consumer = client("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")

    def query_target_online():
        targets = consumer.request("GET", "/api/v1/develop/engines", (200,)).payload
        return any(target["id"] == expected["id"] and target["connection_status"] == "online" for target in targets)

    # The coordinator may be ready before System's scheduled health check observes
    # the restart. The workbench takes its engine options when the page opens.
    probe.wait(query_target_online, "Trino target online in the consumer workbench", 60, interval=2)

    def read_log(command, statement):
        try:
            return json.loads(probe.sql(command, statement))
        except subprocess.CalledProcessError as error:
            raise RuntimeError(f"{command[0]} content-read log query failed: {error.stderr.strip()}") from None

    def source_reads():
        return {
            "postgresql": read_log(PG_SQL, """
                SELECT COALESCE(json_object_agg(address, read_count), '{}'::json) FROM (
                  SELECT COALESCE(NULLIF(entry::json->>'remote_host', ''), 'unknown') AS address, count(*) AS read_count
                  FROM regexp_split_to_table(pg_read_file(pg_current_logfile('jsonlog')), chr(10)) entry
                  WHERE CASE WHEN entry <> '' THEN entry::json->>'user'='reader'
                    AND entry::json->>'message' LIKE 'execute % FROM ONLY %orders%' ELSE false END
                  GROUP BY address
                ) source_reads
            """),
            "mysql": read_log(MY_SQL, """
                SELECT COALESCE(JSON_OBJECTAGG(address, read_count), JSON_OBJECT()) FROM (
                  SELECT COALESCE(NULLIF(SUBSTRING_INDEX(SUBSTRING_INDEX(user_host,'[',-1),']',1),''),'unknown') AS address,
                         count(*) AS read_count
                  FROM mysql.general_log
                  WHERE SUBSTRING_INDEX(user_host,'[',1)='reader' AND command_type IN ('Query','Execute')
                    AND lower(convert(argument using utf8mb4)) regexp
                      '^[[:space:]]*select[^;]*[[:space:]]from[[:space:]]+(`?addp_test`?[.])?`?customers`?([[:space:]]|$)'
                    AND lower(convert(argument using utf8mb4)) NOT LIKE '%limit 0%'
                    AND lower(convert(argument using utf8mb4)) NOT LIKE '%where 1=0%'
                  GROUP BY address
                ) source_reads
            """),
        }
    # Only Online runs in the repository. Both container probes mount /probe.py alone.
    from scripts.test import online_browser

    before = source_reads()
    subprocess.run(["npm", "exec", "--", "playwright", "test", "e2e/online/readonly-sql-consumer-flow.spec.js",
                    "--grep", "Business Trino", "--config=playwright.online.config.js"], cwd=root / "console/frontend",
                   env={**online_browser.browser_env(os.environ, *online_browser.USER_LOGIN), "ADDP_ONLINE_TRINO_EXPECTATIONS": str(expected_file), "ADDP_ONLINE_TRINO_REPORT": str(report),
                        "ADDP_ONLINE_TRINO_PHASE": action}, check=True, timeout=240)
    if not report.is_file():
        raise ValueError("missing Trino workbench evidence")
    after = source_reads()
    evidence = json.loads(report.read_text())
    evidence["initial_target_connection_status"] = "online"
    reads_by_address = {
        kind: {address: count for address in current.keys() | before[kind].keys()
               if (count := current.get(address, 0) - before[kind].get(address, 0)) != 0}
        for kind, current in after.items()
    }
    evidence["native_source_selects_by_address"] = reads_by_address
    evidence["native_source_selects"] = {kind: sum(reads.values()) for kind, reads in reads_by_address.items()}
    save_json(report, evidence)
    blocked = action in ("denied", "rotation-blocked", "worker-unavailable", "source-binding-stale")
    worker_address = expected["worker_address"]
    for engine, reads in reads_by_address.items():
        if (blocked and reads) or (not blocked and (set(reads) != {worker_address} or reads[worker_address] <= 0)):
            raise ValueError(f"unexpected {engine} content reads for {action} from {reads}")
    print(json.dumps(evidence, ensure_ascii=False, sort_keys=True))


def main():
    output = Path(os.environ["ADDP_TRINO_ARTIFACT_DIR"])
    output.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="addp-trino-") as work:
        probe = Probe(Path(work), output)
        probe.configure()
        config = probe.directory / "compose.json"
        spec = json.loads(config.read_text())
        spec["services"]["trino"]["mem_limit"] = "4g"
        save_json(config, spec)
        try:
            subprocess.run(
                ["docker", "compose", "-p", probe.project, "-f", str(probe.directory / "compose.json"), "up", "-d"],
                check=True, timeout=600,
            )
            probe.seed()
            probe.run()
            probe.verify_pg_only()
            probe.verify_spatial()
            probe.prepare_clickhouse()
            probe.verify_worker_ordinary_reads()
            probe.verify_develop_callback()
        finally:
            try:
                logs = probe.compose("logs", "--no-color", "trino", "policy", capture_output=True)
                (output / "services.log").write_text(logs.stdout, encoding="utf-8")
            finally:
                probe.cleanup()


def verify_develop_authority():
    state = Path("/state")
    with subprocess.Popen(["/system-probe", "-test.run", "^TestTrinoSourceAuthority$", "-test.v"]) as system:
        try:
            deadline = time.monotonic() + 130
            while not (state / "identity.json").exists():
                assert system.poll() is None, "System source authority exited before readiness"
                if time.monotonic() >= deadline:
                    raise TimeoutError("System source authority did not become ready")
                time.sleep(0.2)
            subprocess.run(["/develop-probe", "-test.run", "^TestTrinoDevelopPreparedFederation$", "-test.v"],
                           check=True, timeout=105)
        finally:
            (state / "done").touch()
            assert system.wait(timeout=12) == 0, "System source authority gate failed"


if __name__ == "__main__":
    if sys.argv[1:] == ["--policy"]:
        http.server.ThreadingHTTPServer(("0.0.0.0", 8081), Policy).serve_forever()
    elif len(sys.argv) == 3 and sys.argv[1] == "--online":
        online(sys.argv[2])
    elif sys.argv[1:] == ["--develop-authority"]:
        verify_develop_authority()
    else:
        main()
