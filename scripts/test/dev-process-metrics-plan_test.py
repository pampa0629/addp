import contextlib
import io
import importlib
import json
import os
from pathlib import Path
import shlex
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

LAUNCH = importlib.import_module("scripts.dev.process-metrics-launch")
ROOT = Path(__file__).resolve().parents[2]
CDC_SECRET_ENV = "TRANSFER_CONTINUOUS_WORKER_SERVICE_CLIENT_SECRET"
DEDICATED = {"ADDP_ONLINE_HOST": "1"}
OWNER_MANAGED = {**DEDICATED, "ADDP_ONLINE_OWNER_MANAGED": "1"}
HOSTED = {**DEDICATED, "ADDP_ONLINE_HOSTED": "1"}
FIXTURE_INPUTS = dict.fromkeys((
    "ADDP_ONLINE_TEST_USER_USERNAME", "ADDP_ONLINE_TEST_USER_PASSWORD", "ADDP_ONLINE_TEST_USER_ACCESS_TOKEN",
    "ADDP_ONLINE_TEST_TENANT_ADMIN_ACCESS_TOKEN", "ADDP_ONLINE_PLATFORM_ACCESS_TOKEN",
    "ADDP_ONLINE_TEST_ENGINE_PASSWORD", "ADDP_ONLINE_TRANSFER_MYSQL_ROOT_PASSWORD",
    "ADDP_ONLINE_WORKBENCH_MYSQL_USER", "ADDP_ONLINE_MANAGER_MINIO_SECRET_KEY",
    "ADDP_ONLINE_SECURITY_MONGODB_PASSWORD", "ADDP_TEST_POSTGRES_DSN", "addp_online_future_key",
    "ADDP_ONLINE_ENV_FILE", "ADDP_ONLINE_SECRET_DIR", "ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE",
    "ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN", "ADDP_ONLINE_CLEANUP_IAM_ACCESS_TOKEN",
    "ADDP_SYSTEM_POSTGRES_TEST_DSN", "MANAGER_OBJECT_TEST_USER", "MANAGER_OBJECT_TEST_PASSWORD",
    "STANDARD_MINIO_TEST_ACCESS_KEY", "STANDARD_MINIO_TEST_SECRET_KEY", "MANAGER_MEILISEARCH_TEST_KEY",
), "disposable-fixture-input")
LAUNCH_MODES = ({}, DEDICATED, OWNER_MANAGED, HOSTED)
CDC_SECRET_FIXTURE = "disposable-continuous-worker-fixture"


def deployment(module, role, port):
    return {"module_name": module, "role": role, "listen": f"127.0.0.1:{port}",
            "endpoint": f"https://127.0.0.1:{port}/metrics", "tls_dir": f"/external/source-{port}"}


class ProcessMetricsPlanTest(unittest.TestCase):
    def test_duckdb_credentials_only_reach_runtime(self):
        for flags in LAUNCH_MODES:
            with self.subTest(flags=flags):
                self.check_duckdb_credentials(flags)

    def check_duckdb_credentials(self, flags):
        source = (ROOT / "scripts/dev/start.sh").read_text()
        start = source.index("start_runtime_duckdb() (")
        function = source[start:source.index("\n)\n", start) + 2]
        probe = f"#!{sys.executable}\n" + """
import json, os, sys
from pathlib import Path
Path(Path(sys.argv[0]).name + ".json").write_text(json.dumps({
    "names": sorted(k for k in os.environ if k.upper().endswith("_SERVICE_CLIENT_SECRET")),
    "own": os.getenv("DUCKDB_SERVICE_CLIENT_SECRET") == "duck-fixture",
    "directory": os.environ["DUCKDB_EXTENSION_DIRECTORY"],
    "pid": os.getpid(),
}))
"""
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for folder in (".dev-bins", ".dev-pids", "logs"):
                (root / folder).mkdir()
            for name in ("addp-duckdb-prepare", "addp-duckdb"):
                executable = root / ".dev-bins" / name
                executable.write_text(probe)
                executable.chmod(0o700)
            script = """
set -e
source "$SOURCE/scripts/utils/node-runtime.sh"
source "$SOURCE/scripts/dev/lifecycle-lock.sh"
check_service_running() { return 0; }
curl() { [[ -f .dev-pids/duckdb.pid ]] && wait "$DUCKDB_PID"; }
""" + function + """
start_runtime_duckdb
test "$OTHER_SERVICE_CLIENT_SECRET" = other-fixture
"""
            subprocess.run(["bash", "-c", script], cwd=root, check=True, capture_output=True,
                           env={**flags, "PATH": os.environ["PATH"], "SOURCE": str(ROOT), "PROJECT_ROOT": directory,
                                "MAX_WAIT": "2", "DUCKDB_SERVICE_CLIENT_SECRET": "duck-fixture",
                                "OTHER_SERVICE_CLIENT_SECRET": "other-fixture", "mixed_Service_Client_Secret": "mixed"})
            prepare = json.loads((root / "addp-duckdb-prepare.json").read_text())
            runtime = json.loads((root / "addp-duckdb.json").read_text())
            self.assertEqual(prepare["names"], [])
            self.assertEqual(runtime["names"], ["DUCKDB_SERVICE_CLIENT_SECRET"])
            self.assertTrue(runtime["own"])
            self.assertEqual(prepare["directory"], runtime["directory"])
            self.assertEqual(runtime["pid"], int((root / ".dev-pids/duckdb.pid").read_text()))

    def test_knowledge_runtime_launch_is_private_and_reader_is_optional(self):
        source = (ROOT / "scripts/dev/start.sh").read_text()
        start = source.index("start_runtime_knowledge() (")
        launch = source[start:source.index("\n)\n", start) + 2]
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            (root / ".dev-bins").mkdir()
            (root / ".dev-pids").mkdir()
            (root / "knowledge/backend").mkdir(parents=True)
            (root / "scripts").symlink_to(ROOT / "scripts")
            receiver = root / ".dev-bins/addp-runtime-log"
            receiver.write_text(f"#!{sys.executable}\n" + """
import json, os, sys
from pathlib import Path
keys = ("KNOWLEDGE_SECURITY_ENABLED", "KNOWLEDGE_SECURITY_URL", "KNOWLEDGE_SOURCE_URL", "KNOWLEDGE_BATCH_EXECUTOR_DIR")
options = {k: os.environ[k] for k in keys if k in os.environ}
Path("receipt").write_text(json.dumps([sys.argv[1:], sorted(os.environ), os.environ["SERVICE_HOST"], os.getpid(), options]))
""")
            receiver.chmod(0o755)
            command = r"""
source "$SCRIPT_DIR/lifecycle-lock.sh"
addp_clear_fixture_inputs
check_service_running() { return 0; }
addp_prepare_python_backend() { ! env | grep -Eq '^KNOWLEDGE_(DSN|SEARCH_KEY|SERVICE_CLIENT_SECRET)='; }
addp_prepare_python_build_identity() { export ADDP_BUILD_ID=fixture; }
wait_backend_ready() { wait "$2"; }
addp_dev_owned_listener() { test "$1" = knowledge-backend && test "$2" = 18236; }
""" + launch + "\nstart_runtime_knowledge\n"
            protection = {"KNOWLEDGE_SECURITY_ENABLED": "true", "KNOWLEDGE_SECURITY_URL": "http://security.invalid"}
            source = {"KNOWLEDGE_SOURCE_URL": "http://system.invalid", "KNOWLEDGE_BATCH_EXECUTOR_DIR": "/trusted/executor"}
            for reader, options in ((False, {}), (True, {}), (False, protection), (True, protection),
                                    (True, source), (True, {**source, **protection})):
                env = dict(PATH=os.environ["PATH"], ROOT_DIR=folder, PROJECT_ROOT=folder, SCRIPT_DIR=str(root / "scripts/dev"),
                           KNOWLEDGE_BACKEND_PORT="18236", KNOWLEDGE_DSN="private", KNOWLEDGE_SEARCH_KEY="search",
                           KNOWLEDGE_SERVICE_CLIENT_SECRET="x"*32, MANAGER_URL="http://manager.invalid",
                           GRPC_AUTH_TOKEN="fixture", SERVICE_HOST="other.invalid", **options)
                if reader:
                    env.update(KNOWLEDGE_READER=sys.executable, KNOWLEDGE_DOCREADER_PORT="18080")
                subprocess.run(["bash", "-ec", command], env=env, cwd=folder, check=True, capture_output=True)
                args, keys, host, pid, received = json.loads((root / "knowledge/backend/receipt").read_text())
                self.assertEqual(received, options)
                self.assertEqual("MANAGER_URL" in keys, reader and "KNOWLEDGE_SOURCE_URL" not in options)
                self.assertEqual(args[:6], ["launch", "--module", "knowledge", "--role", "backend", "--"])
                self.assertEqual(args[6:10], ["./venv/bin/python", "-m", "uvicorn", "main:app"])
                self.assertEqual(args[args.index("--host") + 1], host)
                self.assertEqual(host, "127.0.0.1")
                self.assertEqual(args[args.index("--port") + 1], env["KNOWLEDGE_BACKEND_PORT"])
                self.assertEqual(pid, int((root / ".dev-pids/knowledge-backend.pid").read_text()))
                self.assertTrue({"KNOWLEDGE_DSN", "KNOWLEDGE_SEARCH_KEY", "KNOWLEDGE_SERVICE_CLIENT_SECRET",
                                 "ADDP_BUILD_ID"} <= set(keys))
                for name in ("GRPC_AUTH_TOKEN", "KNOWLEDGE_READER"):
                    self.assertEqual(name in keys, reader)

    def test_service_credentials_follow_exact_launch_unit(self):
        suffix = "_SERVICE_CLIENT_SECRET"
        declared = {line.split("=", 1)[0] for line in (ROOT / ".env.example").read_text().splitlines()
                    if line.split("=", 1)[0].endswith(suffix)}
        declared.add("KNOWLEDGE_SERVICE_CLIENT_SECRET")
        system = declared - {"LOG_OBSERVER_SERVICE_CLIENT_SECRET"}
        units = {("system", "system", "backend"): system,
                 ("gateway", "gateway", "ingress"): {"GATEWAY" + suffix},
                 ("security-worker", "security", "worker"): {"SECURITY" + suffix}}
        for module in ("agent asset catalog copilot develop graph inference knowledge manager meta model monitor "
                       "ontology orchestrator portal quality security service standard transfer workbench").split():
            units[module, module, "backend"] = {module.upper() + suffix}
        for family in ("meta", "quality", "transfer-bounded", "transfer-continuous"):
            module = family.split("-")[0]
            for replica in (1, 2):
                keys = {module.upper() + suffix}
                if family == "transfer-continuous":
                    keys.add(CDC_SECRET_ENV)
                units[f"{family}-worker-{replica}", module, "worker"] = keys
        self.assertEqual(len(units), 32)
        for invalid in (("system", "system", "worker"), ("meta", "system", "backend"),
                        ("gateway", "gateway", "backend"), ("future", "future", "backend"),
                        ("transfer-continuous-worker-1", "meta", "worker"),
                        ("transfer-continuous-worker-3", "transfer", "worker")):
            units[invalid] = set()

        with tempfile.TemporaryDirectory() as root:
            private = Path(root) / LAUNCH.CDC_SECRET_FILE
            private.parent.mkdir(mode=0o700)
            private.write_text(CDC_SECRET_FIXTURE)
            private.chmod(0o600)
            env = {key: "fixture-" + key for key in declared | {"FUTURE" + suffix, "meta_service_client_secret"}}
            env.update(FIXTURE_INPUTS)
            knowledge = dict(KNOWLEDGE_DSN="private", KNOWLEDGE_SEARCH_KEY="index", KNOWLEDGE_SECURITY_ENABLED="true",
                             KNOWLEDGE_SECURITY_URL="http://security.invalid", KNOWLEDGE_SOURCE_URL="http://system.invalid", KNOWLEDGE_BATCH_EXECUTOR_DIR="/trusted/executor")
            env.update(PROJECT_ROOT=root, SYSTEM_SERVICE_URL="http://example.invalid", SYSTEM_URL="http://system.invalid",
                       **knowledge, KNOWLEDGE_PUBLISHER_SECRET="publisher",
                       MEILISEARCH_MASTER_KEY="master", POSTGRES_PASSWORD="superuser", MINIO_ROOT_PASSWORD="object",
                       ADDP_DATABASE_RUNTIME_PASSWORD="platform")
            for flags in (*LAUNCH_MODES, {"ADDP_ONLINE_HOSTED": "1"}):
                hosted = flags.get("ADDP_ONLINE_HOSTED") == "1"
                deployment_env = dict(env, **flags, ADDP_DEV_ENV_READY="foreign")
                for binding, expected in units.items():
                    with self.subTest(binding=binding, flags=flags), mock.patch.object(os, "execvpe") as receiver:
                        LAUNCH.launch([*binding, "receiver", "program"], deployment_env)
                        child = receiver.call_args.args[2]
                        self.assertEqual({name for name in child if name.upper().endswith(suffix)}, expected)
                        self.assertFalse(FIXTURE_INPUTS.keys() & child.keys())
                        self.assertTrue(FIXTURE_INPUTS.items() <= deployment_env.items())
                        for key in expected:
                            value = CDC_SECRET_FIXTURE if key == CDC_SECRET_ENV and not hosted else env[key]
                            self.assertEqual(child[key], value)
                        if flags:
                            self.assertNotIn("ADDP_DEV_ENV_READY", child)
                            self.assertNotIn("ADDP_DEV_WORKER_UNIT", child)
                        else:
                            self.assertEqual(child["ADDP_DEV_ENV_READY"], "1")
                        self.assertEqual(child["SYSTEM_URL"], env["SYSTEM_URL"])
                        if binding == ("knowledge", "knowledge", "backend"):
                            self.assertTrue(knowledge.items() <= child.items())
                            self.assertFalse({"KNOWLEDGE_PUBLISHER_SECRET", "MEILISEARCH_MASTER_KEY", "POSTGRES_PASSWORD",
                                              "MINIO_ROOT_PASSWORD", "ADDP_DATABASE_RUNTIME_PASSWORD"} & child.keys())
                        else:
                            self.assertEqual(child["SYSTEM_SERVICE_URL"], env["SYSTEM_SERVICE_URL"])
                            self.assertFalse(knowledge.keys() & child.keys())

    def test_fixture_inputs_stop_at_business_launch_boundary(self):
        for script, end in (("start.sh", "meta_units=$("), ("restart.sh", 'source "${ROOT_DIR}/scripts/infra/ports.sh"')):
            source = (ROOT / "scripts/dev" / script).read_text()
            preflight = source[source.index("# 加载 .env 配置"):source.index(end)]
            for flags in LAUNCH_MODES:
                with self.subTest(script=script, flags=flags), tempfile.TemporaryDirectory() as folder:
                    if not flags:
                        (Path(folder) / ".env").write_text("ADDP_TEST_RELOADED_DSN=disposable\n")
                    required = dict(flags, ADDP_DATABASE_RUNTIME_PASSWORD="runtime", SYSTEM_SERVICE_CLIENT_SECRET="service",
                                    ADDP_ONLINE_PG_CPU_ARM="comparison", ADDP_ONLINE_ORCHESTRATOR_CASE="scheduled-controlled-file",
                                    ADDP_ONLINE_DEVELOP_SYSTEM_OBSERVER="http://127.0.0.1:9000")
                    env = dict(FIXTURE_INPUTS, **required, PATH=os.environ["PATH"], SCRIPT_DIR=str(ROOT / "scripts/dev"))
                    # Only compare names. The acceptance controller must still own its original inputs.
                    probe = "import json, os; print(json.dumps(sorted(os.environ)))"
                    command = ('source "$SCRIPT_DIR/lifecycle-lock.sh"\n(\n' + preflight +
                               'python3 -c "$1"\n) || exit 1\npython3 -c "$1"')
                    output = subprocess.check_output(["bash", "-ec", command, "probe", probe], cwd=folder, env=env, text=True)
                    child, parent = map(json.loads, output.splitlines())
                    self.assertTrue(required.keys() <= set(child))
                    self.assertFalse((FIXTURE_INPUTS.keys() | {"ADDP_TEST_RELOADED_DSN"}) & set(child))
                    self.assertTrue(FIXTURE_INPUTS.keys() <= set(parent))

    def test_invalid_fixture_key_stops_before_shell_import(self):
        env = {"ADDP_ONLINE_TEST_USER\nPATH": "disposable-fixture-input"}
        with mock.patch.dict(os.environ, env, clear=True), contextlib.redirect_stdout(io.StringIO()) as output, \
                contextlib.redirect_stderr(io.StringIO()) as errors:
            self.assertEqual(LAUNCH.main(["--list-fixture-keys"]), 1)
        self.assertEqual(output.getvalue(), "")
        self.assertEqual(errors.getvalue(), "Invalid fixture environment variable name\n")

    def test_publisher_gets_private_directory_without_reexporting_it(self):
        source = (ROOT / "scripts/dev/start.sh").read_text()
        publish = source[source.index("publish_module_declarations()"):source.index("declaration_modules=()")]
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            (root / "scripts/prod").mkdir(parents=True)
            script = Path("scripts/prod/publish-module-declarations.py")
            (root / script).symlink_to(ROOT / script)
            for online in (False, True):
                with self.subTest(online=online):
                    env = dict(PATH=os.environ["PATH"], SCRIPT_DIR=str(ROOT / "scripts/dev"))
                    if online:
                        env.update(HOSTED, ADDP_ONLINE_SECRET_DIR=str(root / "private"))
                    command = ('source "$SCRIPT_DIR/lifecycle-lock.sh"\naddp_clear_fixture_inputs\n' +
                               publish + 'publish_module_declarations --prepare system\n' +
                               'python3 -c \'import os; assert "ADDP_ONLINE_SECRET_DIR" not in os.environ\'')
                    subprocess.run(["bash", "-ec", command], env=env, cwd=root, check=True)
                    expected = root / ("private/publishers" if online else ".dev-state/module-publishers")
                    self.assertTrue((expected / "system").is_file())

    def test_hosted_missing_cdc_credential_never_reads_native_file(self):
        with mock.patch.object(LAUNCH, "read_native_cdc_secret") as read, mock.patch.object(os, "execvpe") as receiver:
            for unit in ("system", "transfer-continuous-worker-1", "transfer-continuous-worker-2"):
                binding = ("system", "backend") if unit == "system" else ("transfer", "worker")
                with self.subTest(unit=unit):
                    LAUNCH.launch([unit, *binding, "receiver", "program"], HOSTED)
                    read.assert_not_called()
                    self.assertNotIn(CDC_SECRET_ENV, receiver.call_args.args[2])

    def test_dedicated_worker_requires_private_file_even_with_inherited_credential(self):
        with tempfile.TemporaryDirectory() as root, mock.patch.object(os, "execvpe") as receiver:
            for flags in (DEDICATED, OWNER_MANAGED):
                env = {**flags, "PROJECT_ROOT": root, CDC_SECRET_ENV: CDC_SECRET_FIXTURE}
                with self.subTest(flags=flags), contextlib.redirect_stderr(io.StringIO()) as errors:
                    status = LAUNCH.launch(["transfer-continuous-worker-1", "transfer", "worker",
                                            "receiver", "program"], env)
                    self.assertEqual(status, 1)
                    self.assertIn(LAUNCH.CDC_SECRET_FILE, errors.getvalue())
                    self.assertNotIn(CDC_SECRET_FIXTURE, errors.getvalue())
                    receiver.assert_not_called()

    def test_claim_observation_is_only_enabled_for_native_workers(self):
        for role, flags, expected in (("worker", {}, "meta-worker-1"), ("backend", {}, None),
                                      ("worker", {"ADDP_ONLINE_HOST": "1"}, None),
                                      ("worker", {"ADDP_ONLINE_HOSTED": "1"}, None)):
            with mock.patch.object(os, "execvpe") as receiver:
                LAUNCH.launch(["meta-worker-1", "meta", role, "receiver", "program"],
                              dict(flags, ADDP_DEV_WORKER_UNIT="foreign"))
                self.assertEqual(receiver.call_args.args[2].get("ADDP_DEV_WORKER_UNIT"), expected)

    def test_backend_ready_alone_does_not_prove_registration(self):
        ready = dict(status="ready", module="model", role="backend", instance_id="current")
        with mock.patch("http.client.HTTPConnection") as connection:
            response = connection.return_value.getresponse.return_value
            response.status = 200
            for fields, expected in (({}, "未提供注册状态"), (dict(registration_state="recovering"), "recovering"),
                                     (dict(registration_state="registered"), "registered"),
                                     (dict(module="other", registration_state="registered"), "未确认实例"),
                                     (dict(instance_id="", registration_state="registered"), "未确认实例")):
                response.read.return_value = json.dumps(dict(ready, **fields)).encode()
                self.assertEqual(LAUNCH.backend_registration("model", 8181), expected)
            connection.return_value.request.assert_called_with("GET", "/health/ready")
            response.read.return_value = json.dumps(dict(ready, registration_state="registered")).encode().ljust(32769)
            self.assertEqual(LAUNCH.backend_registration("model", 8181), "未取得有效响应")
            response.status = 503
            self.assertEqual(LAUNCH.backend_registration("model", 8181), "未确认就绪")

    def test_only_fresh_worker_observations_count_and_cleanup_is_scoped(self):
        with tempfile.TemporaryDirectory() as tmp, contextlib.redirect_stdout(io.StringIO()) as output:
            state = Path(tmp) / ".dev-state"
            stale = state / "claim-security-worker-33" / "open"
            stale.mkdir(parents=True)
            def respond(_):
                (state / "claim-meta-worker-1-11" / "open").mkdir()
                (state / "claim-meta-worker-2-22" / "waiting").mkdir()
            with mock.patch("time.monotonic", side_effect=[0, 0, 6]), mock.patch("time.sleep", side_effect=respond):
                LAUNCH.background_check(["worker:meta-worker-1:11", "worker:meta-worker-2:22",
                                         "worker:security-worker:33", "worker:quality-worker-1:44"], Path(tmp))
            self.assertIn("✓ meta-worker-1  领取检查通过", output.getvalue())
            self.assertIn("⚠ meta-worker-2  暂不能领取", output.getvalue())
            self.assertIn("⚠ security-worker  无法创建本次检查目录", output.getvalue())
            self.assertIn("⚠ quality-worker-1  未确认领取检查", output.getvalue())
            self.assertEqual(list(state.iterdir()), [stale.parent])
            self.assertTrue(stale.is_dir())

    def test_database_preflight_matches_actual_scoped_dependencies(self):
        policy = importlib.import_module("scripts.infra.module-database")
        source = (ROOT / "scripts/dev/start.sh").read_text()
        plan = source[source.index("# 解析命令行参数"):source.index("# The shared manifest")]
        plan = plan[:plan.index("addp_frontend_manifest_rows()")] + "addp_enable_all_frontends() { :; }\n" + plan[plan.index("enable_single_module_common_dependencies()"):]
        plan = "source scripts/dev/worker-units.sh\n" + plan + "\nset | grep '^START_.*=true$'"
        for name in sorted(policy.OWNERS | {"portal", "knowledge", "console", "duckdb"}):
            with self.subTest(name=name):
                flags = subprocess.check_output(["bash", "-ec", plan, "_", "-" + name],
                                                cwd=ROOT, env={"PATH": os.environ["PATH"]}, text=True)
                expected = {owner for owner in policy.OWNERS if f"START_{owner.upper()}_BACKEND=true" in flags}
                if "START_GATEWAY=true" in flags:
                    expected.add("gateway")
                self.assertEqual(policy.native_selection("scoped", [name]), expected)

    def test_private_database_login_follows_owner_and_exact_unit(self):
        policy = importlib.import_module("scripts.infra.module-database")
        owners = (LAUNCH.BACKEND_MODULES - {"knowledge", "portal"}) | {"system", "gateway"}
        self.assertEqual(policy.OWNERS, owners)
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp).resolve()
            private = policy.directory(root)
            private.mkdir(mode=0o700, parents=True)
            cdc = root / LAUNCH.CDC_SECRET_FILE
            cdc.write_text(CDC_SECRET_FIXTURE)
            cdc.chmod(0o600)
            env = dict(PROJECT_ROOT=str(root), ADDP_DATABASE_RUNTIME_MODULES=",".join(sorted(owners)),
                       POSTGRES_USER="bootstrap", POSTGRES_PASSWORD="bootstrap-fixture",
                       ADDP_DATABASE_DEPLOY_USER="deploy", ADDP_DATABASE_DEPLOY_PASSWORD="deploy-fixture",
                       ADDP_DATABASE_RUNTIME_USER="shared", ADDP_DATABASE_RUNTIME_PASSWORD="shared-fixture",
                       KNOWLEDGE_DSN="private-dsn")
            extra = {"ADDP_DATABASE_BOOTSTRAP_USER", "ADDP_DATABASE_BOOTSTRAP_PASSWORD", "PGUSER",
                     "PGPASSWORD", "PGPASSFILE", "MYSQL_PWD", "MYSQL_ROOT_PASSWORD"}
            env.update(dict.fromkeys(extra, "installer-only"))
            env["ADDP_INFRA_PG_CONFIG_PASSWORD"] = "system-only"
            for owner in owners:
                path = private / (owner + ".env")
                path.write_text(f"{policy.USER}=addp_{owner}_runtime\n{policy.PASSWORD}={owner * 8}1234567890\n")
                path.chmod(0o600)
            units = [(m, m, "ingress" if m == "gateway" else "backend") for m in owners]
            units.extend((u, m, "worker") for u, m in LAUNCH.WORKER_MODULES.items())
            denied = [("portal", "portal", "backend"), ("knowledge", "knowledge", "backend"),
                      ("meta-worker-1", "transfer", "worker"), ("asset", "system", "backend"),
                      ("system", "system", "worker"), ("transfer-bounded-worker-3", "transfer", "worker")]
            for unit in units + denied:
                with self.subTest(unit=unit), mock.patch.object(os, "execvpe") as receiver:
                    LAUNCH.launch([*unit, "receiver", "program"], env)
                    actual = receiver.call_args.args[2]
                    self.assertFalse({"POSTGRES_USER", "POSTGRES_PASSWORD", "ADDP_DATABASE_DEPLOY_USER",
                                      "ADDP_DATABASE_DEPLOY_PASSWORD", policy.MODULES} & actual.keys())
                    self.assertFalse(extra & actual.keys())
                    self.assertEqual(actual.get("ADDP_INFRA_PG_CONFIG_PASSWORD"),
                                     "system-only" if unit == ("system", "system", "backend") else None)
                    self.assertEqual(actual.get("KNOWLEDGE_DSN"), "private-dsn" if unit[1] == "knowledge" else None)
                    if unit in denied:
                        self.assertFalse({policy.USER, policy.PASSWORD} & actual.keys())
                    else:
                        self.assertEqual(actual[policy.USER], f"addp_{unit[1]}_runtime")
                        self.assertEqual(actual[policy.PASSWORD], unit[1] * 8 + "1234567890")
            self.assertEqual(env[policy.USER], "shared")
            env[policy.MODULES] = "system"
            with mock.patch.object(os, "execvpe") as receiver:
                LAUNCH.launch(["meta", "meta", "backend", "receiver", "program"], env)
                self.assertEqual(receiver.call_args.args[2][policy.USER], "shared")
            path = private / "system.env"
            good = path.read_text()
            path.unlink()
            def rejected():
                with mock.patch.object(os, "execvpe") as receiver, contextlib.redirect_stderr(io.StringIO()) as errors:
                    self.assertEqual(LAUNCH.launch(["system", "system", "backend", "receiver", "program"], env), 1)
                    receiver.assert_not_called()
                    self.assertNotIn("1234567890", errors.getvalue())
            rejected()
            path.symlink_to(private / "meta.env")
            rejected()
            path.unlink()
            for content in [good, good.replace("system", "manager"), good + "EXTRA=1\n", "", good.replace("system", "$")]:
                path.write_text(content)
                path.chmod(0o644 if content == good else 0o600)
                rejected()
            path.write_text(good)
            path.chmod(0o600)
            private.chmod(0o755)
            rejected()
            private.chmod(0o700)
            for value in ("system,unknown", "system,system", "portal", "system,"):
                env[policy.MODULES] = value
                rejected()

    def test_database_credentials_not_exported_to_python_or_node_tools(self):
        names = ("POSTGRES_USER", "POSTGRES_PASSWORD", "ADDP_DATABASE_DEPLOY_USER", "ADDP_DATABASE_DEPLOY_PASSWORD",
                 "ADDP_DATABASE_RUNTIME_USER", "ADDP_DATABASE_RUNTIME_PASSWORD", "KNOWLEDGE_DSN",
                 "ADDP_DATABASE_BOOTSTRAP_USER", "ADDP_DATABASE_BOOTSTRAP_PASSWORD", "ADDP_INFRA_PG_CONFIG_PASSWORD",
                 "PGUSER", "PGPASSWORD", "PGPASSFILE", "MYSQL_PWD", "MYSQL_ROOT_PASSWORD")
        for script, function in (("dev/lifecycle-lock.sh", "addp_prepare_python_environment"),
                                 ("utils/node-runtime.sh", "addp_clear_node_service_credentials")):
            result = subprocess.check_output(["bash", "-ec", f"source scripts/{script}; {function}; compgen -e"],
                                             cwd=ROOT, env=dict.fromkeys(names, "fixture"), text=True)
            self.assertFalse(set(names) & set(result.splitlines()))

    def test_hosted_process_receives_only_its_database_runtime_credentials(self):
        install_keys = ("POSTGRES_USER", "POSTGRES_PASSWORD",
                        "ADDP_DATABASE_DEPLOY_USER", "ADDP_DATABASE_DEPLOY_PASSWORD")
        env = dict.fromkeys(install_keys, "bootstrap-fixture")
        env.update(ADDP_ONLINE_HOSTED="1", ADDP_DATABASE_RUNTIME_USER="platform_runtime",
                   ADDP_DATABASE_RUNTIME_PASSWORD="runtime-fixture")
        for module, role in (("system", "backend"), ("meta", "backend"), ("meta", "worker"),
                             ("gateway", "ingress"), ("inference", "backend"), ("workbench", "backend"), ("agent", "backend"), ("copilot", "backend"), ("orchestrator", "backend"), ("monitor", "backend"), ("standard", "backend"), ("model", "backend"), ("service", "backend"), ("asset", "backend"), ("catalog", "backend"), ("graph", "backend"), ("ontology", "backend"), ("develop", "backend"), ("quality", "backend"), ("quality", "worker"), ("transfer", "backend"), ("transfer", "worker")):
            with self.subTest(module=module, role=role), mock.patch.object(os, "execvpe") as receiver:
                unit = module if role != "worker" else ("transfer-bounded-worker-1" if module == "transfer" else module + "-worker-1")
                LAUNCH.launch([unit, module, role, "receiver", "program"], env)
                actual = receiver.call_args.args[2]
                self.assertEqual({key for key in install_keys if key in actual},
                                 set())
                self.assertEqual(actual["ADDP_DATABASE_RUNTIME_PASSWORD"], "runtime-fixture")

    def test_cgroup_observation_is_an_explicit_per_unit_boolean(self):
        for value in (True, False):
            plan = {"meta-worker-1": dict(deployment("meta", "worker", 19106), cgroup_v2=value)}
            result = LAUNCH.select_deployment(json.dumps(plan), "meta-worker-1", "meta", "worker")
            self.assertIs(json.loads(result)[0]["cgroup_v2"], value)
        for value in (None, "true", 1, [], {}):
            plan = {"meta-worker-1": dict(deployment("meta", "worker", 19106), cgroup_v2=value)}
            with self.assertRaises(ValueError):
                LAUNCH.select_deployment(json.dumps(plan), "meta-worker-1", "meta", "worker")

    def setUp(self):
        self.plan = {
            "meta": deployment("meta", "backend", 19104),
            "meta-worker-1": deployment("meta", "worker", 19106),
            "transfer-bounded-worker-1": deployment("transfer", "worker", 19107),
            "transfer-continuous-worker-1": deployment("transfer", "worker", 19108),
        }
        self.raw = json.dumps(self.plan)

    def test_cache_credentials_follow_the_actual_consumer(self):
        endpoint = {"REDIS_HOST", "REDIS_PORT"}
        platform = endpoint | {"REDIS_PASSWORD", "REDIS_DB"}
        manager = {"MANAGER_SEARCH_REDIS_PASSWORD", "MANAGER_SEARCH_REDIS_PASSWORD_FILE"}
        system = {"ADDP_INFRA_REDIS_CONFIG_PASSWORD"}
        develop = {"DEVELOP_ADMISSION_REDIS_PASSWORD"}
        keys = platform | manager | system | develop
        env = dict.fromkeys(keys, "fixture")
        env["ADDP_ONLINE_HOSTED"] = "1"
        for module, role, expected in (
            ("system", "backend", platform | system), ("manager", "backend", platform | manager),
            ("meta", "worker", platform), ("gateway", "ingress", platform),
            ("develop", "backend", endpoint | develop), ("transfer", "worker", set()),
            ("monitor", "backend", set()), ("asset", "backend", set()),
        ):
            with self.subTest(module=module), mock.patch.object(os, "execvpe") as receiver:
                LAUNCH.launch([module, module, role, "receiver", "program"], env)
                self.assertEqual(keys.intersection(receiver.call_args.args[2]), expected)

    def test_each_launch_unit_receives_only_its_own_sdk_deployment(self):
        for unit, entry in self.plan.items():
            result = LAUNCH.select_deployment(self.raw, unit, entry["module_name"], entry["role"])
            self.assertEqual(json.loads(result), [entry])
        self.assertEqual(LAUNCH.select_deployment(self.raw, "monitor", "monitor", "backend"), "")
        self.assertEqual(LAUNCH.select_deployment("", "meta-worker-1", "meta", "worker"), "")
        self.assertEqual(LAUNCH.select_deployment("{}", "meta-worker-1", "meta", "worker"), "")

    def test_future_same_type_units_do_not_share_a_deployment(self):
        # Selection can isolate units; this does not add replica startup.
        plan = {"meta-worker-1": deployment("meta", "worker", 19106),
                "meta-worker-2": deployment("meta", "worker", 19109)}
        for unit, entry in plan.items():
            self.assertEqual(json.loads(LAUNCH.select_deployment(json.dumps(plan), unit, "meta", "worker")), [entry])

    def test_binding_must_match_the_current_formal_module_and_role(self):
        for module, role in (("meta", "worker"), ("transfer", "backend")):
            with self.subTest(module=module, role=role), self.assertRaises(ValueError):
                LAUNCH.select_deployment(self.raw, "meta", module, role)

    def test_duplicate_objects_and_trailing_content_are_rejected(self):
        entry = json.dumps(self.plan["meta"])
        for raw in ('{"meta":'+entry+',"meta":'+entry+'}',
                    '{"meta":'+entry[:-1]+',"role":"backend"}}',
                    self.raw+' {}', '[]', 'null', 'true', '{', '{"meta":null}'):
            with self.subTest(raw=raw), self.assertRaises(ValueError):
                LAUNCH.select_deployment(raw, "meta", "meta", "backend")

    def test_invalid_structure_anywhere_rejects_the_complete_plan(self):
        bad_entries = [dict(self.plan["meta"], extra="unused"),
                       dict(self.plan["meta"], tls_dir=""),
                       dict(self.plan["meta"], listen=None),
                       dict(self.plan["meta"], module_name="Bad Module"),
                       dict(self.plan["meta"], role="continuous-worker"),
                       dict(self.plan["meta"], tls_dir="a" * 1025),
                       {k: v for k, v in self.plan["meta"].items() if k != "role"}]
        for entry in bad_entries:
            with self.subTest(entry=entry), self.assertRaises(ValueError):
                LAUNCH.select_deployment(json.dumps({"other": entry}), "meta", "meta", "backend")
        for key in ("", "../meta", "meta worker", "a" * 101):
            with self.subTest(key=key), self.assertRaises(ValueError):
                LAUNCH.select_deployment(json.dumps({key: self.plan["meta"]}), "meta", "meta", "backend")

    def test_independent_sources_cannot_repeat_addresses_or_tls_directories(self):
        for field in ("listen", "endpoint", "tls_dir"):
            plan = json.loads(self.raw)
            plan["transfer-continuous-worker-1"][field] = plan["transfer-bounded-worker-1"][field]
            with self.subTest(field=field), self.assertRaises(ValueError):
                LAUNCH.select_deployment(json.dumps(plan), "meta", "meta", "backend")

    def test_plan_size_and_unit_count_are_bounded(self):
        large = {f"unit-{i}": deployment("meta", "worker", 20000+i) for i in range(1001)}
        with self.assertRaises(ValueError):
            LAUNCH.select_deployment(json.dumps(large), "meta", "meta", "backend")
        with self.assertRaises(ValueError):
            LAUNCH.select_deployment(' ' * (256 << 10) + '{}', "meta", "meta", "backend")
        with self.assertRaises(ValueError):
            LAUNCH.select_deployment('界' * (100 << 10), "meta", "meta", "backend")

    def run_receiver(self, unit, module, role, plan, inherited="", *, cdc_secret_source=None):
        with tempfile.TemporaryDirectory(prefix="addp-dev-process-metrics-") as folder:
            directory = Path(folder)
            output = directory / "received.json"
            receiver = directory / "receiver.py"
            receiver.write_text("""import json, os, sys
from pathlib import Path
Path(os.environ['TEST_OUTPUT']).write_text(json.dumps({
    'args': sys.argv[1:], 'pid': os.getpid(),
    'has_sdk': 'ADDP_PROCESS_METRICS_DEPLOYMENTS' in os.environ,
    'sdk': os.environ.get('ADDP_PROCESS_METRICS_DEPLOYMENTS'),
    'has_plan': 'ADDP_DEV_PROCESS_METRICS_PLAN' in os.environ,
    'business': os.environ.get('TEST_BUSINESS_VALUE'),
    'fixture': any(key in os.environ for key in ('ADDP_ONLINE_TEST_USER_ACCESS_TOKEN',
                   'ADDP_ONLINE_SECRET_DIR', 'ADDP_SYSTEM_POSTGRES_TEST_DSN')),
    'foreign': 'FUTURE_SERVICE_CLIENT_SECRET' in os.environ,
    'transfer': os.getenv('TRANSFER_SERVICE_CLIENT_SECRET') == 'transfer-fixture',
    'cdc_secret_present': 'TRANSFER_CONTINUOUS_WORKER_SERVICE_CLIENT_SECRET' in os.environ,
    'cdc_secret_matches': os.environ.get('TRANSFER_CONTINUOUS_WORKER_SERVICE_CLIENT_SECRET')
                          == 'disposable-continuous-worker-fixture'}))
""")
            # Execute the existing shell/interpreter, not a fresh executable
            # shebang file whose startup can consume the 10s deadline. The
            # shell reads the real action argument as its script name; $0
            # forwards that same argument so the exact argv assertion remains.
            (directory / "launch").write_text(
                "exec " + shlex.quote(sys.executable) + " "
                + shlex.quote(str(receiver)) + ' "$0" "$@"\n')
            env = dict(os.environ, ADDP_DEV_PROCESS_METRICS_PLAN=plan,
                       ADDP_PROCESS_METRICS_DEPLOYMENTS=inherited,
                       TEST_OUTPUT=str(output), TEST_BUSINESS_VALUE="unchanged")
            env.update(FIXTURE_INPUTS)
            env["PROJECT_ROOT"] = str(directory)
            for flag in ("ADDP_ONLINE_HOSTED", "ADDP_ONLINE_HOST", "ADDP_ONLINE_OWNER_MANAGED"):
                env.pop(flag, None)
            env.pop(CDC_SECRET_ENV, None)
            if cdc_secret_source in ("dedicated", "hosted"):
                env.update(HOSTED if cdc_secret_source == "hosted" else DEDICATED,
                           TRANSFER_SERVICE_CLIENT_SECRET="transfer-fixture", FUTURE_SERVICE_CLIENT_SECRET="foreign-fixture")
            if cdc_secret_source in ("native", "native-empty", "dedicated"):
                secret_file = directory / ".dev-state/transfer-continuous-worker.key"
                secret_file.parent.mkdir()
                secret_file.touch(mode=0o600)
                if cdc_secret_source != "native-empty":
                    secret_file.write_text(CDC_SECRET_FIXTURE + "\n")
            elif cdc_secret_source == "hosted":
                env[CDC_SECRET_ENV] = CDC_SECRET_FIXTURE
            with subprocess.Popen([sys.executable, str(ROOT / "scripts/dev/process-metrics-launch.py"),
                                   unit, module, role, "/bin/sh", "/owned/program", "argument with spaces"],
                                  cwd=directory, env=env, stdout=subprocess.PIPE,
                                  stderr=subprocess.PIPE, text=True) as process:
                try:
                    stdout, stderr = process.communicate(timeout=10)
                finally:
                    if process.poll() is None:
                        process.kill()
                    process.communicate()
            self.assertEqual(process.returncode, 0, stderr)
            self.assertEqual(stdout, "")
            result = json.loads(output.read_text())
            self.assertEqual(result["pid"], process.pid)
            self.assertEqual(result["args"], ["launch", "--module", module, "--role", role,
                                             "--", "/owned/program", "argument with spaces"])
            self.assertTrue(result["has_sdk"])
            self.assertFalse(result["has_plan"])
            self.assertFalse(result["fixture"])
            self.assertEqual(result["business"], "unchanged")
            return result, stderr

    def test_receiver_timeout_reaps_owned_process_and_closes_pipes(self):
        communicate = subprocess.Popen.communicate
        processes = []

        def timeout_once(process, *args, **kwargs):
            if not processes:
                processes.append(process)
                self.assertEqual(kwargs["timeout"], 10)
                raise subprocess.TimeoutExpired(process.args, kwargs["timeout"])
            return communicate(process, *args, **kwargs)

        try:
            with mock.patch.object(subprocess.Popen, "communicate", timeout_once):
                with self.assertRaises(subprocess.TimeoutExpired):
                    self.run_receiver("meta", "meta", "backend", self.raw)
            self.assertEqual(len(processes), 1)
            self.assertIsNotNone(processes[0].poll())
            self.assertTrue(processes[0].stdout.closed)
            self.assertTrue(processes[0].stderr.closed)
        finally:
            # Keep the regression itself isolated even if cleanup regresses.
            for process in processes:
                if process.poll() is None:
                    process.kill()
                communicate(process)

    def test_real_exec_preserves_receiver_pid_arguments_and_business_environment(self):
        for unit, entry in self.plan.items():
            secret_source = "native" if unit == "transfer-continuous-worker-1" else None
            result, stderr = self.run_receiver(
                unit, entry["module_name"], entry["role"], self.raw, cdc_secret_source=secret_source,
            )
            self.assertEqual(json.loads(result["sdk"]), [entry])
            self.assertEqual(stderr, "")

    def test_cdc_secret_is_injected_only_into_its_owners(self):
        units = (
            ("system", "system", "backend", True),
            ("transfer-continuous-worker-1", "transfer", "worker", True),
            ("transfer-continuous-worker-2", "transfer", "worker", True),
            ("transfer", "transfer", "backend", False),
            ("transfer-bounded-worker-1", "transfer", "worker", False),
            ("transfer-bounded-worker-2", "transfer", "worker", False),
            ("meta-worker-1", "meta", "worker", False),
            ("gateway", "gateway", "ingress", False),
            ("agent", "agent", "backend", False),
        )
        for source in ("native", "dedicated", "hosted"):
            for unit, module, role, expected in units:
                with self.subTest(source=source, unit=unit):
                    result, stderr = self.run_receiver(unit, module, role, "", cdc_secret_source=source)
                    self.assertIs(result["cdc_secret_present"], expected)
                    self.assertIs(result["cdc_secret_matches"], expected)
                    if source in ("dedicated", "hosted"):
                        self.assertFalse(result["foreign"])
                        self.assertIs(result["transfer"], module in {"system", "transfer"})
                    self.assertEqual(stderr, "")

    def test_native_lifecycle_rejects_a_cdc_secret_in_root_dotenv(self):
        with tempfile.TemporaryDirectory(prefix="addp-dev-cdc-dotenv-") as folder:
            (Path(folder) / ".env").write_text(f"{CDC_SECRET_ENV}={CDC_SECRET_FIXTURE}\n")
            env = dict(os.environ, ADDP_ONLINE_HOSTED="0", SCRIPT_DIR=str(ROOT / "scripts/dev"))
            for script in ("start.sh", "restart.sh"):
                source = (ROOT / "scripts/dev" / script).read_text()
                guard = "addp_check_native_cdc_secret_source || exit 1"
                preflight = source[source.index('# 加载 .env 配置'):source.index(guard) + len(guard)]
                with self.subTest(script=script):
                    result = subprocess.run(
                        ["bash", "-c", preflight], cwd=folder, env=env,
                        capture_output=True, text=True, timeout=10,
                    )
                    self.assertEqual(result.returncode, 1)
                    self.assertIn(".dev-state/transfer-continuous-worker.key", result.stderr)
                    self.assertNotIn(CDC_SECRET_FIXTURE, result.stderr)

    def test_system_can_start_without_enabling_the_optional_cdc_identity(self):
        for source in (None, "native-empty"):
            with self.subTest(source=source):
                result, stderr = self.run_receiver("system", "system", "backend", "", cdc_secret_source=source)
                self.assertFalse(result["cdc_secret_present"])
                self.assertEqual(stderr, "")

    def test_unselected_and_disabled_sources_receive_explicit_empty_sdk_input(self):
        for plan in ("", "{}", self.raw):
            result, stderr = self.run_receiver("monitor", "monitor", "backend", plan)
            self.assertEqual(result["sdk"], "")
            self.assertEqual(stderr, "")

    def test_legacy_input_never_falls_back_and_business_still_executes(self):
        for plan in ("", self.raw):
            result, stderr = self.run_receiver("meta", "meta", "backend", plan, self.raw)
            self.assertEqual(result["sdk"], "")
            self.assertEqual(stderr.strip(), LAUNCH.INVALID)
            self.assertNotIn("/external", stderr)

    def test_bad_plan_and_binding_clear_metrics_but_keep_business_running(self):
        for raw, module, role in (("bad json with private data", "meta", "backend"),
                                  (self.raw, "transfer", "backend"),
                                  ("[" * 2000, "meta", "backend")):
            result, stderr = self.run_receiver("meta", module, role, raw)
            self.assertEqual(result["sdk"], "")
            self.assertEqual(stderr.strip(), LAUNCH.INVALID)

    def test_standard_entry_has_no_direct_go_receiver_launch_remaining(self):
        source = (ROOT / "scripts/dev/start.sh").read_text()
        self.assertNotRegex(source, r'addp-runtime-log" launch .* -- "\$\{PROJECT_ROOT\}/\.dev-bins/addp-')
        self.assertIn('process-metrics-launch.py" "$worker" "$module" worker', source)
        for unit, role in (("system", "backend"), ("meta", "backend"),
                           ("transfer", "backend"), ("monitor", "backend"), ("gateway", "ingress")):
            self.assertIn(f'process-metrics-launch.py" {unit} {unit} {role}', source)
        example = (ROOT / ".env.example").read_text()
        self.assertIn("ADDP_DEV_PROCESS_METRICS_PLAN=", example)
        self.assertNotRegex(example, r"(?m)^ADDP_PROCESS_METRICS_DEPLOYMENTS=")


if __name__ == "__main__":
    unittest.main()


class PythonSourcePlanTest(unittest.TestCase):
    def test_python_workflow_environment(self):
        for flags in LAUNCH_MODES:
            with self.subTest(flags=flags):
                self.check_python_workflow_environment(flags)

    def check_python_workflow_environment(self, flags):
        # Exercise the actual start functions and exec blocks. Only the dependency
        # setup and the HTTP server are probes, without a port or live credentials.
        start = (ROOT / "scripts/dev/start.sh").read_text()
        suffix = "_SERVICE_CLIENT_SECRET"
        names = ("geopython", "spark", "model3d", "pointcloud", "document")
        markers = {name.upper() + "_WORKFLOW" + suffix: "fixture-" + name for name in names}
        markers.update(AGENT_SERVICE_CLIENT_SECRET="other", future_Service_Client_Secret="other")
        for name in (*names, "math", "raster-mosaic"):
            with self.subTest(runtime=name), tempfile.TemporaryDirectory() as folder:
                root = Path(folder)
                mosaic = name == "raster-mosaic"
                directory = "manager/raster-mosaic-runtime" if mosaic else f"engines/{name}-workflow"
                runtime = root / directory
                (runtime / "venv/bin").mkdir(parents=True)
                (root / ".dev-pids").mkdir()
                (root / "logs").mkdir()
                probe = runtime / "venv/bin/python"
                probe.write_text(f"#!{sys.executable}\n" + """
import json, os, sys
from pathlib import Path
phase = 'check' if sys.argv[1] == '-c' else 'service'
keys = sorted(k for k in os.environ if k.upper().endswith('_SERVICE_CLIENT_SECRET'))
with Path(os.environ['ROOT_DIR'], phase).open('a') as log:
    print(json.dumps([keys, os.getenv('ADDP_DEV_ENV_READY')]), file=log)
""")
                probe.chmod(0o700)
                script = '''
set -e
source "$SOURCE/scripts/dev/lifecycle-lock.sh"
check_service_running() { return 0; }
curl() { return 0; }
addp_dev_port_busy() { return 1; }
addp_dev_owned_listener() { return 1; }
cd "$ROOT_DIR"
'''
                if mosaic:
                    section = start.split('  echo "启动 Raster Mosaic Runtime..."', 1)[1].split('\nfi\n', 1)[0]
                else:
                    section = start.split(f"start_runtime_{name}() (", 1)[1].split("\n)\n", 1)[0]
                if name != "math":
                    helper = "raster-mosaic-runtime" if mosaic else name + "-workflow"
                    unit = helper.replace("-", "_")
                    dev = root / "scripts/dev"
                    dev.mkdir(parents=True)
                    source = (ROOT / f"scripts/dev/{helper}.sh").read_text()
                    launch = source.split(f"addp_launch_{unit}() {{", 1)[1].split('\n  pid=$!', 1)[0]
                    # Keep the original child environment setup, but wait directly for the probe.
                    (dev / (helper + ".sh")).write_text(f"""
probe_check() {{ "$ROOT_DIR/{directory}/venv/bin/python" -c check; }}
addp_prepare_{unit}() {{ probe_check; }}
addp_launch_{unit}() {{
{launch}
  wait "$!"
  echo 123 > "$pidfile"
}}
addp_{name}_native_environment() {{ probe_check; }}
addp_gdal_native_environment() {{ probe_check; }}
addp_spark_configure_network() {{ probe_check; }}
addp_spark_configure_java() {{ :; }}
addp_spark_shared_host() {{ echo localhost; }}
addp_start_spark_workflow() {{ addp_prepare_spark_workflow && addp_launch_spark_workflow; }}
""")
                script += "(\n" + section + "\nwait\n)\n"
                script += 'test "$AGENT_SERVICE_CLIENT_SECRET" = other\n'
                env = dict(markers, **flags, PATH=os.environ["PATH"], SOURCE=str(ROOT), ROOT_DIR=folder,
                           SCRIPT_DIR=str(root / "scripts/dev"), MATH_WORKFLOW_PORT="1234")
                subprocess.run(["bash", "-c", script], env=env, check=True, capture_output=True, timeout=10)
                expected = [name.upper() + "_WORKFLOW" + suffix] if name in names else []
                checks = (root / "check").read_text().splitlines()
                self.assertTrue(checks)
                ready = None if flags else "1"
                for check in checks:
                    self.assertEqual(json.loads(check), [[], ready])
                self.assertEqual(json.loads((root / "service").read_text()), [expected, ready])

    def test_python_backends_use_the_same_launch_adapter(self):
        source=(ROOT/'scripts/dev/start.sh').read_text()
        for module in ('agent','copilot'):
            self.assertIn('process-metrics-launch.py" '+module+' '+module+' backend',source)
            entry=deployment(module,'backend',19444 if module=='agent' else 19445)
            self.assertEqual(json.loads(LAUNCH.select_deployment(json.dumps({module:entry}),module,module,'backend')),[entry])
