#!/usr/bin/env python3
"""Regression checks for immutable Compose images and production build boundaries."""

import hashlib
import importlib
import importlib.util
import json
import os
import re
from pathlib import Path
import shlex
import shutil
import subprocess
import sys
import tempfile
import traceback
import unittest
from unittest.mock import Mock, patch


ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))
spec = importlib.util.spec_from_file_location("compose_release", ROOT / "scripts/prod/release-images.py")
release = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = release
spec.loader.exec_module(release)
REFERENCE = "registry.invalid/addp-fixture@sha256:" + "a" * 64
IMAGE_ID = "sha256:" + "c" * 64


class HostedMySQLReleaseTest(unittest.TestCase):
    def test_full_kafka_disposable_checkout_preserves_mount_and_private_modes(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            harness, commands = root / "harness", root / "commands"
            commands.mkdir()
            entry = harness / "scripts/test/compose-mysql-platform-online.sh"
            entry.parent.mkdir(parents=True)
            entry_source = (ROOT / entry.relative_to(harness)).read_text()
            bootstrap = entry_source.split("\nbootstrap_mysql_iam() {\n", 1)[1].split("\n}\n", 1)[0]
            # Run the real Linux preflight and Git checkout without provisioning services.
            entry.write_text(entry_source.split("\nmask_hosted_secrets() {", 1)[0] + "\nbootstrap_mysql_iam() {\n"
                             + bootstrap + "\n}\n" + f"""
cd "$work_root/$linux_product"
if [[ "$linux_suite" == standard-rustfs-restore ]]; then
  test "$(cat "$work_root/mysql-standard-identity/identity-fixture")" = prepared
  test "$(cat identity-fixture)" = original
fi
if [[ "$scoped_restore" == true ]]; then
  test "$linux_suite" = standard-rustfs-restore
  test "$ADDP_MYSQL_SEARCH_PROVIDER_INPUT" = meilisearch
fi
test "$DOCKER_CONTEXT" = default
test -z "${{DOCKER_HOST+x}}${{DOCKER_TLS_VERIFY+x}}${{DOCKER_CERT_PATH+x}}"
test "$DOCKER_DEFAULT_PLATFORM" = "linux/$FIXTURE_NATIVE_ARCH"
bash scripts/prod/setup-env.sh >/dev/null
work=$work_root
fixture() {{ echo 127.0.0.1:33060; }}
bootstrap_mysql_iam
test "$(readlink "$work/iam-bootstrap")" = "$PWD/dist/release-linux-$FIXTURE_NATIVE_ARCH/addp-iam-bootstrap"
: > "$work_root/credential"
: > "$ADDP_ONLINE_ARTIFACT_DIR/facts.json"
{shlex.quote(sys.executable)} - "$work_root" "$ADDP_ONLINE_ARTIFACT_DIR" <<'PY'
import json
from pathlib import Path
import stat
import sys

session, evidence = map(Path, sys.argv[1:])
paths = {{"session": session, "product": Path.cwd(), "infra": Path("scripts/infra"),
         "apache-kafka.sh": Path("scripts/infra/apache-kafka.sh"), "setup-env.sh": Path("scripts/prod/setup-env.sh"),
         ".env": Path(".env"), "credential": session / "credential", "evidence": evidence, "facts.json": evidence / "facts.json"}}
print(json.dumps({{name: [path.stat().st_uid, stat.S_IMODE(path.stat().st_mode)] for name, path in paths.items()}}))
PY
""")
            kafka = harness / "scripts/infra/apache-kafka.sh"
            kafka.parent.mkdir()
            kafka.write_text("# fixture for the read-only bind mount\n")
            kafka.chmod(0o644)
            setup = harness / "scripts/prod/setup-env.sh"
            setup.parent.mkdir()
            shutil.copyfile(ROOT / setup.relative_to(harness), setup)
            setup.chmod(0o755)
            shutil.copyfile(ROOT / ".env.example", harness / ".env.example")
            iam_probe = harness / "system/backend/cmd/iam-bootstrap/testdata/mysql_cli.py"
            iam_probe.parent.mkdir(parents=True)
            iam_probe.write_text("from pathlib import Path\nimport sys\nassert (Path(sys.argv[1]) / 'iam-bootstrap').is_file()\n")
            stubs = {
                "uname": 'echo "Linux $FIXTURE_MACHINE"',
                "id": "echo 501",
                "sudo": 'test "$*" = "-n true"',
                "realpath": 'test "$1 $2" = "-m --" && printf "%s\\n" "$3"',
                "make": """set -e
test "$*" = "build-iam-bootstrap GOOS=linux GOARCH=$FIXTURE_NATIVE_ARCH"
mkdir -p "dist/release-linux-$FIXTURE_NATIVE_ARCH"
touch "dist/release-linux-$FIXTURE_NATIVE_ARCH/addp-iam-bootstrap"
""",
                "docker": """test "${DOCKER_CONTEXT:-}" = default || exit 96
test -z "${DOCKER_HOST+x}${DOCKER_TLS_VERIFY+x}${DOCKER_CERT_PATH+x}" || exit 96
case "$*" in
  'context inspect default --format {{.Endpoints.docker.Host}}') echo unix:///var/run/docker.sock ;;
  'info --format {{.OSType}}/{{.Architecture}}') echo "linux/$FIXTURE_DOCKER_ARCH" ;;
  'ps -aq'|'volume ls -q') ;;
  'network ls --format {{.Name}}') printf 'bridge\nhost\nnone\n' ;;
  *) exit 97 ;;
esac""",
            }
            for name, source in stubs.items():
                path = commands / name
                path.write_text("#!/bin/sh\n" + source + "\n")
                path.chmod(0o700)
            env = {"PATH": f"{commands}:{os.environ['PATH']}", "GIT_CONFIG_NOSYSTEM": "1",
                   "GIT_CONFIG_GLOBAL": os.devnull, "ADDP_TEST_FULL_KAFKA_DISPOSABLE": "1",
                   "DOCKER_CONTEXT": "external", "DOCKER_HOST": "tcp://fixture.invalid:2376",
                   "DOCKER_TLS_VERIFY": "1", "DOCKER_CERT_PATH": str(root), "DOCKER_DEFAULT_PLATFORM": "linux/386"}

            def git(*args):
                return subprocess.check_output(["git", "-C", harness, *args], env=env, text=True).strip()

            git("init", "-q")
            (harness / "identity-fixture").write_text("original\n")
            (entry.parent / "standard-document-mysql-identity.patch").write_text(
                "diff --git a/identity-fixture b/identity-fixture\n--- a/identity-fixture\n+++ b/identity-fixture\n"
                "@@ -1 +1 @@\n-original\n+prepared\n")
            git("add", ".")
            git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "fixture")
            commit = git("rev-parse", "HEAD")
            for machine, arch in (("x86_64", "amd64"), ("aarch64", "arm64")):
                for suite in ("kafka-cdc", "standard-restore", "standard-restore-scoped"):
                    with self.subTest(arch=arch, suite=suite):
                        evidence = root / f"{arch}-{suite}" / "evidence"
                        evidence.parent.mkdir()
                        result = subprocess.run(
                            ["bash", "-c", 'umask 077; exec bash "$@"', "fixture", entry,
                             f"--disposable-linux-{suite}", commit, evidence],
                            env=dict(env, ADDP_TEST_STANDARD_RESTORE_DISPOSABLE="1", FIXTURE_MACHINE=machine, FIXTURE_NATIVE_ARCH=arch, FIXTURE_DOCKER_ARCH=arch),
                            capture_output=True, text=True,
                        )
                        self.assertEqual(result.returncode, 0, result.stderr)
                        modes = json.loads(result.stdout)
                        foreign_uid = os.getuid() + 1
                        for path, mode in (("apache-kafka.sh", 0o644), ("setup-env.sh", 0o755),
                                           ("product", 0o755), ("infra", 0o755)):
                            self.assertNotEqual(modes[path][0], foreign_uid)
                            self.assertEqual(modes[path][1], mode, path)
                        for path, mode in ((".env", 0o600), ("credential", 0o600), ("evidence", 0o700),
                                           ("facts.json", 0o600), ("session", 0o700)):
                            self.assertEqual(modes[path][1], mode, path)

    def test_full_kafka_disposable_linux_rejects_shared_docker_and_keeps_hosted_guard(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            entry = root / "scripts/test/compose-mysql-platform-online.sh"
            entry.parent.mkdir(parents=True)
            shutil.copyfile(ROOT / entry.relative_to(root), entry)
            commands = root / "commands"
            commands.mkdir()
            commit = "a" * 40
            endpoint_query = "context inspect default --format {{.Endpoints.docker.Host}}"
            stubs = {
                "git": f'case "$1" in rev-parse) echo {commit} ;; status|merge-base) ;; *) exit 97 ;; esac',
                "uname": "echo Linux x86_64",
                "id": "echo 1000",
                "docker": """printf '%s\n' "$*" >> "$DOCKER_CALLS"
case "$*" in
  'context inspect default --format {{.Endpoints.docker.Host}}') echo "${FIXTURE_DOCKER_ENDPOINT:-unix:///var/run/docker.sock}" ;;
  'info --format {{.OSType}}/{{.Architecture}}') echo "linux/${FIXTURE_DOCKER_ARCH:-x86_64}" ;;
  'ps -aq') echo existing-container ;;
  'volume ls -q') ;;
  'network ls --format {{.Name}}') printf 'bridge\nhost\nnone\n' ;;
  *) exit 97 ;;
esac""",
            }
            for name, source in stubs.items():
                path = commands / name
                path.write_text("#!/bin/sh\n" + source + "\n")
                path.chmod(0o700)
            evidence, calls = root / "evidence", root / "docker-calls"
            env = {"PATH": f"{commands}:{os.environ['PATH']}", "DOCKER_CALLS": str(calls),
                   "ADDP_TEST_FULL_KAFKA_DISPOSABLE": "1"}
            hosted = subprocess.run(["bash", entry], env=env, capture_output=True, text=True)
            self.assertNotEqual(hosted.returncode, 0)
            self.assertFalse(calls.exists())
            args = ["bash", entry, "--disposable-linux-kafka-cdc", commit, evidence]
            wrong_socket = subprocess.run(args, env=dict(env, FIXTURE_DOCKER_ENDPOINT="unix:///tmp/another.sock"),
                                          capture_output=True, text=True)
            self.assertEqual(wrong_socket.returncode, 2)
            self.assertIn("default Docker context on unix:///var/run/docker.sock", wrong_socket.stderr)
            self.assertFalse(evidence.exists())
            self.assertEqual(calls.read_text().splitlines(), [endpoint_query])
            calls.unlink()
            foreign_engine = subprocess.run(args, env=dict(env, FIXTURE_DOCKER_ARCH="arm64"),
                                            capture_output=True, text=True)
            self.assertEqual(foreign_engine.returncode, 2)
            self.assertIn("native Linux Docker engine matching the VM architecture", foreign_engine.stderr)
            self.assertFalse(evidence.exists())
            self.assertEqual(calls.read_text().splitlines(), [
                endpoint_query, "info --format {{.OSType}}/{{.Architecture}}",
            ])
            calls.unlink()
            shared = subprocess.run(
                args, env=env, capture_output=True, text=True,
            )
            self.assertEqual(shared.returncode, 2)
            self.assertIn("requires an empty local Docker engine", shared.stderr)
            self.assertFalse(evidence.exists())
            self.assertEqual(calls.read_text().splitlines(), [
                endpoint_query, "info --format {{.OSType}}/{{.Architecture}}", "ps -aq",
                "volume ls -q", "network ls --format {{.Name}}",
            ])

            calls.unlink()
            standard = ["bash", entry, "--disposable-linux-standard-restore", commit, evidence]
            refused = subprocess.run(standard, env=env, capture_output=True, text=True)
            self.assertEqual(refused.returncode, 2)
            self.assertFalse(calls.exists())
            shared = subprocess.run(standard, env=dict(env, ADDP_TEST_STANDARD_RESTORE_DISPOSABLE="1"),
                                    capture_output=True, text=True)
            self.assertEqual(shared.returncode, 2)
            self.assertIn("requires an empty local Docker engine", shared.stderr)
            self.assertFalse(evidence.exists())

    def test_full_kafka_broker_timeout_does_not_include_credentials(self):
        cdc = importlib.import_module("scripts.test.mysql-transfer-cdc-restart-online")
        shared = importlib.import_module("scripts.utils.hosted_mysql_platform")
        probe = object.__new__(cdc.RestartProbe)
        user, password = "fixture-scram-user", "fixture-scram-password"
        topic = "__addp_cdc.2.1.1"

        def time_out(argv, *, capture_output, text, timeout):
            self.assertIn("user=" + user, argv)
            self.assertIn("pass=" + password, argv)
            self.assertEqual(timeout, 25)
            raise subprocess.TimeoutExpired(argv, timeout, output=b"private stdout", stderr=b"private stderr")

        with patch.dict(os.environ, REDPANDA_IMAGE="fixture-rpk:fixed", INFRA_KAFKA_ADMIN_USERNAME=user,
                        INFRA_KAFKA_ADMIN_PASSWORD=password), patch.object(cdc.subprocess, "run", side_effect=time_out):
            with self.assertRaisesRegex(shared.SuiteError, "broker read timed out after 25s: topic/describe") as caught:
                probe.broker_command("topic", "describe", topic)
        diagnostic = "".join(traceback.format_exception(caught.exception))
        for private in (user, password, topic, "private stdout", "private stderr", "TimeoutExpired"):
            self.assertNotIn(private, diagnostic)

    def test_full_kafka_cycle_keeps_original_task_and_rejects_an_offline_checkpoint_change(self):
        cdc = importlib.import_module("scripts.test.mysql-transfer-cdc-restart-online")
        initial = "bc7f2f45-9c03-41f9-add9-6fc59a3d6fea"
        replacement = "bd6366cb-07a0-45f8-88e1-a26ce5d27b76"
        point = {"generation": 1, "topic": "__addp_cdc.2.1.1", "group": "owned-group",
                 "connector": "owned-connector", "source": "owned-source", "apply": initial,
                 "slot": "owned_slot", "publication": "owned_publication", "desired": "running",
                 "partition": "0", "type": "kafka_offset", "version": "v1",
                 "position": {"partition": "0", "type": "kafka_offset", "version": "v1", "values": {"next_offset": "2"}},
                 "owner": "old", "fencing": 4, "active_execution": initial}
        stopped = {**point, "owner": None, "fencing": None, "active_execution": None}
        opened = {**point, "owner": "new", "fencing": 5, "active_execution": replacement, "position_execution": replacement,
                  "position": {**point["position"], "values": {"next_offset": "3"}}}
        marker = json.dumps({"topic": point["topic"], "partition": 0, "offset": 2,
                             "value": json.dumps({"op": "c", "after": {"id": 2, "label": cdc.FINAL[1][1]}})})
        for unexpected_advance in (False, True):
            with self.subTest(unexpected_advance=unexpected_advance), tempfile.TemporaryDirectory() as work:
                probe = object.__new__(cdc.RestartProbe)
                probe.tenant, probe.mysql = 2, "owned-mysql"
                probe.state = Path(work) / "state.json"
                probe.state.write_text(json.dumps(dict(task=1, engine=3, initial=initial, point=point, offset=2, resources={})))
                probe.lifecycle, probe.record, probe.pg_sql = Mock(), Mock(), Mock()
                probe.actor = Mock()
                probe.actor.return_value.request.return_value.payload = {"status": "running", "metadata": {
                    "recovery_reason": "worker_shutdown", "recovered_from_execution_id": initial}}
                probe.checkpoint = Mock(side_effect=[stopped, opened if unexpected_advance else stopped, opened])
                probe.target_offset = Mock(side_effect=[2, 2, 3])
                probe.rows = Mock(side_effect=[cdc.SEED, cdc.SEED, cdc.FINAL])
                probe.resources = Mock(return_value={})
                probe.tail = Mock(return_value=3)
                probe.broker_command = Mock(return_value=marker)
                with patch.object(cdc, "command", return_value=""), patch.object(cdc, "mysql_read", return_value=json.dumps({
                    "status": "cancelled", "reason": "worker_shutdown", "confirmed": 1})):
                    if unexpected_advance:
                        with self.assertRaisesRegex(Exception, "advanced while application containers were absent"):
                            probe.cycle()
                        probe.lifecycle.assert_called_once_with("stop.sh")
                    else:
                        probe.cycle()
                        self.assertEqual([item.args[0] for item in probe.lifecycle.call_args_list],
                                         ["stop.sh", "start.sh", "health-check.sh"])
                        self.assertEqual(probe.record.call_args.kwargs["resumed_execution"], replacement)
                        self.assertEqual(probe.record.call_args.kwargs["unique_target_marker_count"], 1)
                probe.pg_sql.assert_called_once()

    def test_fixture_file_carries_the_project_used_by_minio_initialization(self):
        entry = ROOT / "scripts/test/compose-mysql-platform-online.sh"
        source = entry.read_text()
        fixture = source.split("<<'YAML'\n", 1)[1].split("\nYAML\n", 1)[0]
        elasticsearch = source.split('cat > "$work/elasticsearch.yml" <<\'YAML\'\n', 1)[1].split("\nYAML\n", 1)[0]
        meilisearch_observer = source.split('cat > "$work/search-observer.yml" <<\'YAML\'\n', 1)[1].split("\nYAML\n", 1)[0]
        env = dict(os.environ, ADDP_MYSQL_FIXTURE_PROJECT="hosted-infra-test", ADDP_MYSQL_FIXTURE_NETWORK="hosted-net",
                   MYSQL_FIXTURE_IMAGE="mysql:8.0", MYSQL_ROOT_PASSWORD="fixture", REDIS_PASSWORD="fixture",
                   MINIO_ROOT_USER="fixture", MINIO_ROOT_PASSWORD="fixture", INFRA_FALKORDB_PASSWORD="fixture",
                   ADDP_MYSQL_PRODUCT_DIR=str(ROOT))
        env.pop("COMPOSE_PROJECT_NAME", None)
        env.pop("ELASTICSEARCH_PASSWORD", None)
        with tempfile.TemporaryDirectory() as directory:
            compose = Path(directory, "compose.yml")
            compose.write_text(fixture)
            command = ["docker", "compose", "--env-file", "/dev/null", "-f", compose]
            config = json.loads(subprocess.check_output([*command, "config", "--format", "json"], env=env))
            manager = json.loads(subprocess.check_output(
                [*command, "--profile", "manager", "--profile", "search-meilisearch", "config", "--format", "json"], env=env,
            ))
            elasticsearch_override = Path(directory, "elasticsearch.yml")
            elasticsearch_override.write_text(elasticsearch)
            elasticsearch_credentials = Path(directory, "elasticsearch.env")
            elasticsearch_credentials.write_text("ELASTICSEARCH_PASSWORD=bootstrap-fixture\n")
            manager_elasticsearch = json.loads(subprocess.check_output(
                [*command, "--profile", "manager", "--env-file", elasticsearch_credentials, "-f", elasticsearch_override,
                 "config", "--format", "json"], env=env,
            ))
            meilisearch_override = Path(directory, "search-observer.yml")
            meilisearch_override.write_text(meilisearch_observer)
            cutover = json.loads(subprocess.check_output(
                [*command, "--profile", "manager", "--profile", "search-meilisearch",
                 "--env-file", elasticsearch_credentials, "-f", elasticsearch_override, "-f", meilisearch_override,
                 "config", "--format", "json"], env=env,
            ))
            develop = json.loads(subprocess.check_output(
                [*command, "--profile", "develop-file", "config", "--format", "json"], env=env,
            ))
            quality = json.loads(subprocess.check_output(
                [*command, "--profile", "quality-worker", "config", "--format", "json"], env=env,
            ))
            all_modules = json.loads(subprocess.check_output(
                [*command, "--profile", "all-modules", "config", "--format", "json"], env=env,
            ))
            init = json.loads(subprocess.check_output(
                [*command, "--profile", "all-modules", "--profile", "all-modules-init", "config", "--format", "json"], env=env,
            ))["services"]["redpanda-init"]
        self.assertEqual(config["name"], "hosted-infra-test")
        self.assertEqual(config["networks"]["default"]["name"], "hosted-net")
        self.assertIn("minio", config["services"])
        self.assertNotIn("manager-search-redis", config["services"])
        self.assertNotIn("meilisearch", config["services"])
        self.assertNotIn("search-source", config["services"])
        self.assertNotIn("geopython-workflow-engine", config["services"])
        self.assertNotIn("quality-source", config["services"])
        quality_source = quality["services"]["quality-source"]
        self.assertEqual(quality_source["environment"]["POSTGRES_DB"], "quality_fixture")
        self.assertFalse(quality_source.get("ports"))
        self.assertEqual(quality_source["volumes"][0]["source"], "quality-source-data")
        runtime = develop["services"]["geopython-workflow-engine"]
        self.assertEqual(runtime["environment"]["SYSTEM_URL"], "http://system-backend:8180")
        self.assertFalse(runtime.get("ports"))
        self.assertFalse(runtime.get("volumes"))
        manager_base = {"mysql", "redis", "minio", "registry", "search-source"}
        self.assertEqual(set(manager["services"]), manager_base | {"meilisearch"})
        self.assertEqual(set(manager_elasticsearch["services"]), manager_base | {"elasticsearch"})
        self.assertEqual(set(cutover["services"]), manager_base | {"meilisearch", "elasticsearch"})
        self.assertEqual(cutover["networks"]["default"]["name"], "hosted-net")
        self.assertEqual(cutover["services"]["meilisearch"]["ports"],
                         [{"mode": "ingress", "host_ip": "127.0.0.1", "target": 7700, "protocol": "tcp"}])
        self.assertEqual(cutover["services"]["elasticsearch"], manager_elasticsearch["services"]["elasticsearch"])
        search = manager_elasticsearch["services"]["elasticsearch"]
        self.assertEqual(search["ports"], [{"mode": "ingress", "host_ip": "127.0.0.1", "target": 9200, "protocol": "tcp"}])
        self.assertEqual(search["environment"]["ELASTIC_PASSWORD"], "bootstrap-fixture")
        self.assertEqual(set(search["networks"]), {"default"})
        self.assertNotIn("container_name", search)
        self.assertIn("@sha256:", search["image"])
        infra = all_modules["services"]
        self.assertEqual(set(infra), {"mysql", "redis", "minio", "registry", "meilisearch", "falkordb", "redpanda"})
        for service in ("falkordb", "redpanda"):
            self.assertFalse(infra[service].get("ports"))
            self.assertNotIn("container_name", infra[service])
            self.assertEqual(set(infra[service]["networks"]), {"default"})
        init_script = next(mount["source"] for mount in init["volumes"] if mount["target"] == "/opt/addp/init-redpanda.sh")
        self.assertEqual(Path(init_script), ROOT / "scripts/infra/init-redpanda.sh")
        source = manager["services"]["search-source"]
        self.assertEqual(source["environment"]["POSTGRES_DB"], "search_fixture")
        self.assertFalse(source.get("ports"))
        mounts = manager["services"]["redis"]["volumes"]
        script = next(mount["source"] for mount in mounts if mount["target"] == "/addp/redis-authentication.sh")
        self.assertEqual(Path(script).resolve(), ROOT / "scripts/infra/redis-authentication.sh")

    def test_hosted_selection_survives_production_env_loading(self):
        entry = ROOT / "scripts/test/compose-mysql-platform-online.sh"
        env_writer = entry.read_text().split("<<'PY'\n", 1)[1].split("\nPY\n", 1)[0]
        keys = (
            "ADDP_DEPLOYMENT_SCOPE", "ADDP_DEPLOYMENT_MODULES", "ADDP_DEPLOYMENT_PROJECT",
            "ADDP_DEPLOYMENT_NETWORK", "ADDP_INFRA_DATABASE_PROVIDER", "ADDP_MYSQL_HOST",
            "ADDP_MYSQL_PORT", "ADDP_MYSQL_SSLMODE", "ADDP_DATABASE_RUNTIME_USER",
            "ADDP_DATABASE_RUNTIME_PASSWORD", "REDIS_HOST", "REDIS_PORT", "NGINX_BIND_HOST", "NGINX_PORT",
            "ADDP_PUBLIC_ORIGIN", "ALLOWED_ORIGINS", "CONSOLE_URL", "PUBLIC_API_URL",
            "ADDP_OBSERVABILITY_LOGS_ENABLED",
        )
        env = dict(os.environ, **dict.fromkeys(keys, "fixture"))
        env.update(ADDP_INFRA_DATABASE_PROVIDER="mysql", ADDP_DEPLOYMENT_MODULES="quality,monitor", TZ="UTC",
                   ADDP_MYSQL_ONLINE_SUITE="quality-worker",
                   NGINX_PORT="18080", REDIS_HOST="redis", REDIS_PORT="6379", ADDP_DATABASE_DEPLOY_PASSWORD="deploy-fixture-only")
        with tempfile.TemporaryDirectory() as work:
            path = Path(work, ".env")
            path.write_text("ADDP_INFRA_DATABASE_PROVIDER=postgres\nNGINX_PORT=80\nREDIS_HOST=localhost\nREDIS_PORT=16379\nTZ=Asia/Shanghai\n")
            subprocess.run([sys.executable, "-c", env_writer], cwd=work, env=env, check=True)
            sourced = subprocess.check_output(
                ["bash", "-ec", 'source .env; printf "%s %s %s:%s" "$ADDP_INFRA_DATABASE_PROVIDER" "$NGINX_PORT" "$REDIS_HOST" "$REDIS_PORT"'],
                cwd=work, text=True,
            )
            self.assertEqual(sourced, "mysql 18080 redis:6379")
            self.assertIn("\nTZ=UTC\n", path.read_text())
            self.assertNotIn("ADDP_DATABASE_DEPLOY_", path.read_text())
            env.update(ADDP_MYSQL_ONLINE_SUITE="standard-rustfs-restart", ADDP_DEPLOYMENT_SCOPE="full",
                       ADDP_SUPERMAP_WORKFLOW_ENABLED="false", INFRA_BIND_HOST="127.0.0.1", POSTGRES_HOST="unavailable.invalid",
                       ADDP_INFRA_OBJECTSTORE_PROVIDER="rustfs", ADDP_INFRA_OBJECTSTORE_BINDINGS="standard=standard-http-documents")
            path.write_text("ADDP_INFRA_OBJECTSTORE_PROVIDER=minio\nADDP_INFRA_OBJECTSTORE_BINDINGS=\n")
            subprocess.run([sys.executable, "-c", env_writer], cwd=work, env=env, check=True)
            self.assertEqual(path.read_text().count("ADDP_INFRA_OBJECTSTORE_PROVIDER=rustfs"), 1)
            self.assertIn("ADDP_INFRA_OBJECTSTORE_BINDINGS=standard=standard-http-documents", path.read_text())

            # A single full deployment must persist all five selections across reloading .env.
            selected = {"ADDP_INFRA_DATABASE_PROVIDER": "mysql", "ADDP_INFRA_CACHE_PROVIDER": "valkey",
                        "ADDP_INFRA_OBJECTSTORE_PROVIDER": "rustfs", "ADDP_INFRA_SEARCH_PROVIDER": "elasticsearch",
                        "ADDP_INFRA_MESSAGE_PROVIDER": "kafka"}
            env.update(selected, ADDP_MYSQL_ONLINE_SUITE="full-alternative-infra",
                       ADDP_ELASTICSEARCH_URL="http://elasticsearch:9200", MANAGER_SEARCH_CONTENT_INDEX="manager_docs",
                       CATALOG_SEARCH_INDEX="catalog_docs", ASSET_SEARCH_INDEX="asset_docs")
            for owner in ("MANAGER", "CATALOG", "ASSET"):
                env[f"ADDP_ELASTICSEARCH_{owner}_USER"] = owner.lower()
                env[f"ADDP_ELASTICSEARCH_{owner}_PASSWORD"] = f"fixture-{owner}"
            subprocess.run([sys.executable, "-c", env_writer], cwd=work, env=env, check=True)
            persisted = dict(line.split("=", 1) for line in path.read_text().splitlines())
            self.assertEqual({key: persisted[key] for key in selected}, selected)
            for owner in ("MANAGER", "CATALOG", "ASSET"):
                self.assertEqual(persisted[f"ADDP_ELASTICSEARCH_{owner}_USER"], owner.lower())
            self.assertNotIn("ADDP_DATABASE_DEPLOY_PASSWORD", persisted)

            env.update(ADDP_MYSQL_ONLINE_SUITE="full-alternative-logs", ADDP_OBSERVABILITY_LOGS_ENABLED="true",
                       ADDP_HOST_NODE_NAME="hosted-logs-100-1", LOG_OBSERVER_SYSTEM_URL="http://system-backend:8180",
                       LOG_OBSERVER_MONITOR_URL="http://monitor-backend:8100")
            subprocess.run([sys.executable, "-c", env_writer], cwd=work, env=env, check=True)
            persisted = dict(line.split("=", 1) for line in path.read_text().splitlines())
            self.assertEqual({key: persisted[key] for key in selected}, selected)
            self.assertEqual(persisted["ADDP_OBSERVABILITY_LOGS_ENABLED"], "true")
            for key in ("ADDP_HOST_NODE_NAME", "LOG_OBSERVER_SYSTEM_URL", "LOG_OBSERVER_MONITOR_URL"):
                self.assertEqual(persisted[key], env[key])

    def test_scoped_standard_reuses_formal_release_without_unrelated_runtime_images(self):
        env = release.release_environment(dict(os.environ, ADDP_DEPLOYMENT_SCOPE="system-meta-gateway",
            ADDP_DEPLOYMENT_PROJECT="addp-platform", ADDP_DEPLOYMENT_NETWORK="addp-network", NGINX_PORT="18080",
            ADDP_DEPLOYMENT_MODULES="standard", ADDP_INFRA_DATABASE_PROVIDER="mysql",
            ADDP_INFRA_OBJECTSTORE_PROVIDER="rustfs", ADDP_INFRA_CACHE_PROVIDER="valkey",
            ADDP_INFRA_SEARCH_PROVIDER="meilisearch"), "test", "localhost:5001", "linux/arm64")
        services = release.compose_model("platform", env)
        self.assertEqual(set(services), {"system-backend", "meta-backend", "meta-worker", "meta-frontend",
                         "gateway", "console", "nginx", "standard-backend", "standard-frontend"})
        self.assertEqual(services["standard-backend"]["environment"]["MINIO_ENDPOINT"], "rustfs:9000")
        self.assertEqual(release.compose_model("infra", env), {})
        self.assertEqual(release.compose_model("runtimes", env), {})

    def test_standard_restore_reads_only_formal_backup_for_the_source_object(self):
        storage = importlib.import_module("scripts.test.standard-document-storage-online")
        content = b"original"
        key = "tenant_2/documents/1/revisions/1/original.bin"
        digest = hashlib.sha256(content).hexdigest()
        original = dict(bucket="bound-standard", key=key, bytes=len(content), sha256=digest)
        source = "a" * 64
        with tempfile.TemporaryDirectory() as directory:
            work = Path(directory)
            (work / "objects").mkdir()
            backup = work / "objects/0"
            backup.write_bytes(content)
            report = dict(mysql_container=source, before=dict(s3_object=original))
            manifest = dict(format="addp-infra-mysql-rustfs-backup/v2", schemas=["system", "standard"],
                            buckets=[original["bucket"]], source={"mysql": {"container": source, "image": "sha256:" + "c" * 64,
                                    "index": "sha256:" + "d" * 64, "member": "sha256:" + "e" * 64,
                                    "platform": "linux/arm64"}},
                            objects=[dict(file="objects/0", bucket=original["bucket"], key=key, size=len(content),
                                          sha256=digest, content_type="application/octet-stream")],
                            files={"objects/0": {"size": len(content), "sha256": digest}})
            path = work / "manifest.json"
            path.write_text(json.dumps(manifest))
            self.assertEqual(storage.verified_standard_backup(work, report), (content, manifest))
            with self.assertRaisesRegex(storage.api.SuiteError, "source or scope"):
                storage.verified_standard_backup(work, dict(report, mysql_container="b" * 64))
            path.write_text(json.dumps(dict(manifest, objects=manifest["objects"] * 2)))
            with self.assertRaisesRegex(storage.api.SuiteError, "only the one"):
                storage.verified_standard_backup(work, report)
            path.write_text(json.dumps(manifest))
            backup.write_bytes(b"tampered")
            with self.assertRaisesRegex(storage.api.SuiteError, "backup bytes"):
                storage.verified_standard_backup(work, report)

    def test_offline_restore_only_accepts_fixed_full_package_with_local_images(self):
        source = (ROOT / "scripts/test/compose-mysql-platform-online.sh").read_text()
        validator = source.split("<<'PYPACKAGE'\n", 1)[1].split("\nPYPACKAGE", 1)[0]
        with tempfile.TemporaryDirectory() as directory:
            work = Path(directory)
            package = work / "package"
            manifest = package / "dist/compose-release/manifest.json"
            manifest.parent.mkdir(parents=True)
            broker_script = package / "scripts/infra/apache-kafka.sh"
            broker_script.parent.mkdir(parents=True)
            broker_script.write_text("#!/bin/bash\n")
            loader = package / "load-images.sh"
            loader.write_text("printf '%s\\n' loaded > \"$LOAD_PROOF\"\n")
            (package / "images").mkdir()
            (package / "images/release.tar").write_text("already loaded")
            docker = work / "docker"
            docker.write_text("#!/bin/sh\ntest \"$1 $2\" = 'image inspect' || exit 9\nprintf '%s\\n' \"$5\"\n")
            docker.chmod(0o700)
            load_proof = work / "load-proof"
            env = dict(os.environ, PATH=str(work) + ":" + os.environ["PATH"], LOAD_PROOF=str(load_proof))
            selection = dict(ADDP_DEPLOYMENT_SCOPE="full", ADDP_INFRA_DATABASE_PROVIDER="mysql",
                             ADDP_INFRA_CACHE_PROVIDER="valkey", ADDP_INFRA_OBJECTSTORE_PROVIDER="rustfs",
                             ADDP_INFRA_SEARCH_PROVIDER="elasticsearch", ADDP_INFRA_MESSAGE_PROVIDER="kafka",
                             ADDP_SUPERMAP_WORKFLOW_ENABLED="false")
            sha = "a" * 40
            release_info = dict(source_commit=sha, platform="linux/amd64", selection=selection,
                                image_ids={"example": "sha256:" + "b" * 64})
            for name, info, broker_mode, expected in (
                ("good", release_info, 0o644, True),
                ("private-bind", release_info, 0o600, False),
                ("wrong-platform", dict(release_info, platform="linux/arm64"), 0o644, False),
                ("wrong-product", dict(release_info, source_commit="c" * 40), 0o644, False),
                ("scoped", dict(release_info, selection=dict(selection, ADDP_DEPLOYMENT_SCOPE="system-meta-gateway")), 0o644, False),
            ):
                manifest.write_text(json.dumps(info))
                broker_script.chmod(broker_mode)
                load_proof.unlink(missing_ok=True)
                site = work / name
                proc = subprocess.run([sys.executable, "-c", validator, package, site, sha, "amd64"], env=env,
                                      text=True, capture_output=True)
                self.assertEqual(proc.returncode == 0, expected, proc.stderr)
                self.assertEqual(site.exists(), expected)
                self.assertEqual(load_proof.exists(), expected)
                self.assertFalse((site / "images").exists())
                if expected:
                    self.assertEqual((site / broker_script.relative_to(package)).stat().st_mode & 0o777, 0o644)
                if name == "private-bind":
                    self.assertIn("tar -xpf", proc.stderr)

    def test_packaged_standard_export_uses_prepared_python_after_stopping_source(self):
        source = (ROOT / "scripts/test/compose-mysql-platform-online.sh").read_text()
        python_selection = source.split('\nstandard_observer_python=', 1)[1].split('\nstandard_document_restart_observe()', 1)[0]
        export = source.split('\nstandard_document_restore() {\n', 1)[1].split('\n}\n', 1)[0]
        script = "standard_observer_python=" + python_selection + "\nstandard_document_restore() {\n" + export + """
}
scoped_restore=false
transfer_stage=export
artifacts="$work/evidence"
ADDP_DEPLOYMENT_PROJECT=addp-platform
ADDP_INFRA_OBJECTSTORE_BINDINGS=standard=standard-http-documents
ADDP_TEST_MYSQL_STANDARD_PASSWORD=fixture
recipient_file="$work/recipient"
mkdir "$artifacts"
touch "$work/standard-tenant.json" "$artifacts/standard-document-restart.json" "$artifacts/mysql-versions.txt"
record_standard_progress() { :; }
bash() { test "$*" = 'scripts/prod/stop.sh' && touch "$work/stopped"; }
docker() { test -f "$work/stopped"; }
standard_storage_identity() { printf '{}\\n'; }
fixture() { test "$*" = 'ps -q mysql' && printf 'mysql-fixture\\n'; }
standard_document_restart_observe() { test "$1" = backup; }
make() {
  test "$1" = infra-backup && test -f "$work/stopped" &&
    test "${!#}" = "INFRA_BACKUP_PYTHON=$ADDP_OFFLINE_BACKUP_PYTHON" &&
    mkdir -p "$work/standard-backup/created" &&
    touch "$work/standard-backup/created/manifest.json"
}
python3() { touch "${!#}"; }
standard_document_restore
test -s "$artifacts/ciphertext.sha256"
"""
        with tempfile.TemporaryDirectory() as directory:
            proc = subprocess.run(["bash", "-euo", "pipefail", "-c", script], text=True, capture_output=True,
                                  env=dict(os.environ, work=directory, packaged_release="true",
                                           ADDP_OFFLINE_BACKUP_PYTHON=sys.executable, HARNESS=directory))
            self.assertEqual(proc.returncode, 0, proc.stderr)

    def test_packaged_external_image_uses_the_locked_local_digest_and_native_platform(self):
        source = (ROOT / "scripts/test/compose-mysql-platform-online.sh").read_text()
        function = "packaged_external_image() {" + source.split("packaged_external_image() {", 1)[1].split("\n}", 1)[0] + "\n}"
        script = function + """
fixture() { test "$*" = 'config --images mysql' && echo "$REF"; }
docker() {
  test "$*" = "image inspect --format {{.Id}} {{.Os}}/{{.Architecture}} $IMAGE" || return 9
  echo "$INSPECTION"
}
native_arch=amd64
packaged_external_image mysql
"""
        image = "sha256:" + "a" * 64
        for reference, inspection, expected in (
            ("mysql:8.0@" + image, image + " linux/amd64", True),
            ("mysql:8.0", image + " linux/amd64", False),
            ("mysql:8.0@" + image, image + " linux/arm64", False),
            ("mysql:8.0@" + image, "sha256:" + "b" * 64 + " linux/amd64", False),
        ):
            result = subprocess.run(["bash", "-eu", "-c", script], capture_output=True, text=True,
                                    env=dict(os.environ, REF=reference, IMAGE=image, INSPECTION=inspection))
            self.assertEqual(result.returncode == 0, expected, result.stderr)
            if expected:
                self.assertEqual(result.stdout.strip(), image)

    def test_standard_encrypted_transfer_accepts_only_expected_regular_members(self):
        from io import BytesIO
        import tarfile

        storage = importlib.import_module("scripts.test.standard-document-storage-online")

        def archive(entries):
            stream = BytesIO()
            with tarfile.open(fileobj=stream, mode="w") as tar:
                for name, kind in entries:
                    member = tarfile.TarInfo(name)
                    member.type = kind
                    if kind == tarfile.REGTYPE:
                        member.size = 4
                        tar.addfile(member, BytesIO(b"fact"))
                    else:
                        member.linkname = "backup/source.env"
                        tar.addfile(member)
            stream.seek(0)
            return stream

        expected = [(name, tarfile.REGTYPE) for name in sorted(storage.TRANSFER_FILES)]
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            storage.extract_transfer(archive(expected), root / "valid")
            self.assertEqual((root / "valid/backup/mysql.sql").read_bytes(), b"fact")
            for index, negative in enumerate((
                [("../escape", tarfile.REGTYPE), *expected],
                [("backup/source.env", tarfile.SYMTYPE), *expected],
                [expected[0], *expected],
                expected[:-1],
            )):
                with self.assertRaisesRegex(storage.api.SuiteError, "unexpected|incomplete"):
                    storage.extract_transfer(archive(negative), root / f"negative-{index}")
            self.assertFalse((root / "escape").exists())

    def test_full_logs_distinguishes_completed_request_and_physical_chunks(self):
        observer = importlib.import_module("scripts.test.full-alternative-logs-online")
        self.assertEqual(observer.chunk_interval("fake/abc/10:20:abc"), (16, 32))
        for key in ("index/runtime_index_20300", "fake/seed", "fake/abc/20:10:abc", "another/abc/10:20:abc"):
            self.assertIsNone(observer.chunk_interval(key))
        message = {"msg": "http.request.completed", "request_id": "request",
                   "route": "/api/v1/system/auth/context", "method": "GET", "status": 200}
        event = {"module_name": "system", "role": "backend", "instance_id": "instance", "node_name": "node",
                 "request_id": "request", "entry_id": "entry", "timestamp": "2026-01-01T00:00:00Z",
                 "message": json.dumps(message)}
        self.assertEqual(observer.completed_event([event], "instance", "request", "node")["entry_id"], "entry")
        for wrong in ({"node_name": "another"}, {"instance_id": "old"}, {"request_id": "foreign"},
                      {"message": json.dumps(dict(message, status=403))}):
            self.assertIsNone(observer.completed_event([dict(event, **wrong)], "instance", "request", "node"))

    def test_upgrade_reader_reuses_private_source_credentials_after_bootstrap_closes(self):
        observer = importlib.import_module("scripts.test.full-alternative-logs-online")
        with tempfile.TemporaryDirectory() as directory:
            work = Path(directory)
            credentials = ["fixture-reader", "fixture-password", "fixture-totp"]
            bootstrap = Mock(return_value=credentials)
            old_mask = os.umask(0)
            try:
                self.assertEqual(observer.log_reader(work, "source", bootstrap), credentials)
            finally:
                os.umask(old_mask)
            path = work / "upgrade-log-reader.json"
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            self.assertEqual(observer.log_reader(work, "upgraded", bootstrap), credentials)
            bootstrap.assert_called_once_with(work, return_system_admin=True)
            with self.assertRaises(FileExistsError):
                observer.log_reader(work, "source", Mock(return_value=["other"]))
            self.assertEqual(json.loads(path.read_text()), credentials)

    def test_full_logs_upgrade_requires_original_event_and_distinct_instance(self):
        observer = importlib.import_module("scripts.test.full-alternative-logs-online")
        runtime = dict(release_commit="before", system_image="old", central_logs={"node": "same-node"},
                       provider_images={"mysql": "unchanged"}, persistent_volumes={"mysql": {"name": "v", "created_at": "old"}})
        target = dict(runtime, release_commit="after", system_image="new")
        old_event = dict(instance_id="old", entry_id="old:17", timestamp="2026-12-01T00:00:00Z")
        old = dict(request={"request_id": "old-id"}, reader_principal_id=13, event=old_event)
        new = dict(request={"request_id": "new-id"}, reader_principal_id=13, event={"instance_id": "new"})
        observer.verify_upgrade(runtime, target, old, new, old_event)
        for changed_runtime, changed_new, recovered in [
            (dict(target, system_image="old"), new, old_event),
            (dict(target, provider_images={"mysql": "different"}), new, old_event),
            (dict(target, persistent_volumes={"mysql": {"name": "v", "created_at": "new"}}), new, old_event),
            (target, dict(new, reader_principal_id=14), old_event),
            (target, dict(new, event=old_event), old_event),
            (target, dict(new, request=old["request"]), old_event),
            (target, new, dict(old_event, entry_id="old:18")),
            (target, new, None),
        ]:
            with self.assertRaises(AssertionError):
                observer.verify_upgrade(runtime, changed_runtime, old, changed_new, recovered)

    def test_full_logs_requires_system_observation_from_selected_node(self):
        from datetime import datetime, timezone
        observer = importlib.import_module("scripts.test.full-alternative-logs-online")
        now = datetime.now(timezone.utc).isoformat()
        receipt = {"node": "hosted", "sampled_at": now, "received_at": now, "complete": True}
        page = {"observation": receipt, "data": []}
        self.assertEqual(observer.system_source_receipt(page, "hosted"), receipt)
        self.assertIsNone(observer.system_source_receipt({"observation": None}, "hosted"))
        self.assertIsNone(observer.system_source_receipt({"observation": dict(receipt, received_at=None)}, "hosted"))
        self.assertIsNone(observer.system_source_receipt({"observation": dict(receipt, received_at="2000-01-01T00:00:00Z")}, "hosted"))
        with self.assertRaisesRegex(AssertionError, "another observer"):
            observer.system_source_receipt(page, "other")

    def test_manager_search_cutover_prebuild_uses_target_deployment_file_and_restores_source(self):
        source = (ROOT / "scripts/test/compose-mysql-platform-online.sh").read_text()
        start = "prepare_manager_search_cutover_release() {\n"
        prepare = start + source.split(start, 1)[1].split("\n}", 1)[0] + "\n}\n"
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            scratch = root / "work"
            scratch.mkdir(mode=0o700)
            for name in ("scripts/prod/deploy.sh", "scripts/utils/observability-env.sh"):
                target = root / name
                target.parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(ROOT / name, target)
            (root / "scripts/prod/setup-env.sh").write_text("test -f .env\n")
            (root / "scripts/prod/release-images.py").write_text(r"""
import json, os, sys
from pathlib import Path
keys = ("ADDP_INFRA_SEARCH_PROVIDER", "MANAGER_SEARCH_CONTENT_INDEX", "NGINX_PORT",
        "ADDP_PUBLIC_ORIGIN", "ADDP_ELASTICSEARCH_URL", "ADDP_ELASTICSEARCH_MANAGER_USER",
        "ADDP_ELASTICSEARCH_MANAGER_PASSWORD")
with Path("calls.jsonl").open("a") as log:
    log.write(json.dumps([sys.argv[1], [os.environ.get(key) for key in keys]]) + "\n")
if sys.argv[1] == "verify":
    print("/fixtures/target/manifest.json")
""")
            env_file = root / ".env"
            original = ("ADDP_INFRA_SEARCH_PROVIDER=meilisearch\nMANAGER_SEARCH_CONTENT_INDEX=existing_index\n"
                        "NGINX_PORT=18080\nADDP_PUBLIC_ORIGIN=http://127.0.0.1:18080\n")
            env_file.write_text(original)
            env_file.chmod(0o600)
            git_dir = subprocess.check_output(["git", "rev-parse", "--absolute-git-dir"], cwd=ROOT, text=True).strip()
            env = dict(os.environ, ENV="production", GIT_DIR=git_dir, ADDP_ONLINE_HOST="0", ADDP_MYSQL_PRODUCT_COMMIT="a" * 40,
                       ADDP_INFRA_SEARCH_PROVIDER="elasticsearch", ADDP_ELASTICSEARCH_URL="http://elasticsearch:9200",
                       ADDP_ELASTICSEARCH_MANAGER_USER="manager-runtime", ADDP_ELASTICSEARCH_MANAGER_PASSWORD="test key",
                       ADDP_DATABASE_DEPLOY_PASSWORD="deploy-fixture", work=str(scratch))
            subprocess.run(["bash", "scripts/prod/deploy.sh", "fixture", "--skip-deploy"], cwd=root, env=env, check=True)
            subprocess.run(["bash", "-euc", "umask 077\n" + prepare + "\nprepare_manager_search_cutover_release"],
                           cwd=root, env=env, check=True)
            calls = [json.loads(line) for line in (root / "calls.jsonl").read_text().splitlines()]
            self.assertEqual(calls[0][1][:4], ["meilisearch", "existing_index", "18080", "http://127.0.0.1:18080"])
            target_values = ["elasticsearch", "existing_index", "18081", "http://127.0.0.1:18081",
                             "http://elasticsearch:9200", "manager-runtime", "test key"]
            self.assertEqual(calls[1:], [["prepare", target_values], ["verify", target_values]])
            self.assertEqual(env_file.read_text(), original)
            target_file = scratch / "search-cutover-target.env"
            self.assertTrue(target_file.is_file())
            self.assertNotIn("ADDP_DATABASE_DEPLOY_", target_file.read_text())
            self.assertEqual(env_file.stat().st_mode & 0o777, 0o600)
            self.assertEqual(target_file.stat().st_mode & 0o777, 0o600)
            self.assertEqual((scratch / "search-cutover-es-manifest").read_text().strip(), "/fixtures/target/manifest.json")

    def test_hosted_runtime_accepts_the_normalized_multi_module_manifest(self):
        entry = ROOT / "scripts/test/compose-mysql-platform-online.sh"
        check = entry.read_text().split("inspect_runtime() {\n", 1)[1].split("<<'PY'\n", 1)[1].split("\nPY\n", 1)[0]
        env = dict(ADDP_DEPLOYMENT_SCOPE="system-meta-gateway", ADDP_DEPLOYMENT_MODULES="quality,monitor,knowledge",
                   ADDP_MYSQL_ONLINE_SUITE="quality-worker", ADDP_INFRA_DATABASE_PROVIDER="mysql",
                   ADDP_DEPLOYMENT_PROJECT="test-scoped", ADDP_DATABASE_RUNTIME_PASSWORD="fixture", ADDP_MYSQL_PRODUCT_COMMIT="fixture")
        settings = ["ADDP_INFRA_DATABASE_PROVIDER=mysql", "ADDP_MYSQL_HOST=mysql",
                    "ADDP_DATABASE_RUNTIME_USER=platform_runtime",
                    "ADDP_DATABASE_RUNTIME_PASSWORD=fixture", "TZ=UTC"]
        names = ("system-backend", "meta-backend", "meta-worker", "gateway", "quality-backend", "quality-worker", "monitor-backend", "knowledge-frontend")
        cache = ["REDIS_HOST=redis", "REDIS_PORT=6379"]
        containers = [dict(Config=dict(Labels={"com.docker.compose.service": name},
                                       Env=[] if name == "knowledge-frontend" else settings + (cache if name in names[:4] else [])),
                           Image=IMAGE_ID, State=dict(Running=True)) for name in names]
        inspect_results = ["\n".join(names), json.dumps(containers)]
        manifest = dict(source_commit=env["ADDP_MYSQL_PRODUCT_COMMIT"], selection=release.selection(env),
                        projects={"platform": dict.fromkeys(names, REFERENCE)}, image_ids={REFERENCE: IMAGE_ID})
        with tempfile.TemporaryDirectory() as work, patch.dict(os.environ, env), \
                patch.object(sys, "argv", [str(entry), str(Path(work, "runtime.json"))]):
            with patch.object(Path, "read_text", return_value=json.dumps(manifest)), \
                    patch.object(subprocess, "check_output", side_effect=inspect_results):
                exec(compile(check, str(entry), "exec"), {})
            self.assertEqual(json.loads(Path(work, "runtime.json").read_text())["verified_services"], sorted(names))
            manifest["selection"]["ADDP_DEPLOYMENT_MODULES"] = "monitor,standard"
            with patch.object(Path, "read_text", return_value=json.dumps(manifest)), \
                    patch.object(subprocess, "check_output", side_effect=inspect_results), \
                    self.assertRaisesRegex(AssertionError, "release modules differ"):
                exec(compile(check, str(entry), "exec"), {})

    def test_packaged_runtime_inspection_imports_from_harness_without_changing_directory(self):
        entry = ROOT / "scripts/test/compose-mysql-platform-online.sh"
        body = entry.read_text().split("inspect_runtime() {\n", 1)[1].split("\nPY\n}", 1)[0]
        function = "inspect_runtime() {\n" + body + "\nPY\n}"
        with tempfile.TemporaryDirectory() as directory:
            package = Path(directory)
            workers = ("meta-worker", "quality-worker", "security-worker", "transfer-bounded-worker", "transfer-continuous-worker")
            names = ("portal-backend", *workers)
            manifest = package / "dist/compose-release/manifest.json"
            manifest.parent.mkdir(parents=True)
            manifest.write_text(json.dumps(dict(source_commit="fixture", selection={
                "ADDP_INFRA_DATABASE_PROVIDER": "mysql", "ADDP_DEPLOYMENT_SCOPE": "full",
            }, projects={"platform": dict.fromkeys(names, REFERENCE)}, image_ids={REFERENCE: IMAGE_ID})))
            settings = ["ADDP_INFRA_DATABASE_PROVIDER=mysql", "ADDP_MYSQL_HOST=mysql", "ADDP_MYSQL_PORT=3306",
                        "ADDP_DATABASE_RUNTIME_USER=platform_runtime", "ADDP_DATABASE_RUNTIME_PASSWORD=fixture",
                        "POSTGRES_HOST=unavailable.invalid", "TZ=UTC"]
            (package / "containers.json").write_text(json.dumps([
                dict(Config=dict(Labels={"com.docker.compose.service": name}, Env=settings + ["REDIS_HOST=redis", "REDIS_PORT=6379"] if name == "meta-worker" else settings if name in workers else []),
                     Image=IMAGE_ID, State=dict(Running=True, Health=dict(Status="healthy"))) for name in names
            ]))
            docker = package / "docker"
            docker.write_text("""#!/bin/sh
case "$1 $2" in
  'ps -q') printf '%s\\n' portal meta quality security transfer-bounded transfer-continuous ;;
  'inspect portal') cat containers.json ;;
  'network inspect') printf 'reached network check from the package directory\\n' >&2; exit 42 ;;
  *) exit 99 ;;
esac
""")
            docker.chmod(0o700)
            env = dict(os.environ, HARNESS=str(ROOT), packaged_release="true", ADDP_DEPLOYMENT_SCOPE="full",
                       ADDP_DEPLOYMENT_MODULES="", ADDP_MYSQL_ONLINE_SUITE="standard-rustfs-restore",
                       ADDP_DEPLOYMENT_PROJECT="addp-platform", ADDP_DEPLOYMENT_NETWORK="addp-network",
                       ADDP_MYSQL_FIXTURE_PROJECT="fixture", ADDP_MYSQL_PRODUCT_COMMIT="fixture",
                       ADDP_DATABASE_RUNTIME_PASSWORD="fixture",
                       PATH=f"{package}:{os.environ['PATH']}")
            env.pop("PYTHONPATH", None)
            proc = subprocess.run(["bash", "-euc", function + "\nfixture() { echo mysql-fixture; }\ninspect_runtime runtime.json"],
                                  cwd=package, env=env, text=True, capture_output=True)
            self.assertIn("reached network check from the package directory", proc.stderr)
            self.assertNotIn("ModuleNotFoundError", proc.stderr)

    def test_full_hosted_restart_requires_same_mysql_and_new_runtime_instances(self):
        entry = ROOT / "scripts/test/compose-mysql-platform-online.sh"
        branch = entry.read_text().split("stage=restart-stop\n", 1)[1]
        self.assertRegex(branch, r"(?m)^    env -u MYSQL_ROOT_PASSWORD -u ADDP_DATABASE_DEPLOY_USER -u ADDP_DATABASE_DEPLOY_PASSWORD bash scripts/prod/start\.sh$")
        self.assertLess(entry.read_text().index("kafka_cdc_observe seed"), entry.read_text().index("stage=restart-stop"))
        self.assertLess(branch.index("kafka_cdc_observe cycle"), branch.index("restarted-health.txt"))
        self.assertLess(entry.read_text().index("standard_document_restart_observe seed"), entry.read_text().index("stage=restart-stop"))
        self.assertLess(branch.index('cmp "$artifacts/mysql-schema-sha256.tsv"'), branch.index("standard_document_restart_observe verify"))
        self.assertLess(branch.index('cmp "$artifacts/mysql-schema-sha256.tsv"'), branch.index("restart.json"))
        check = branch.split("<<'PY'\n", 1)[1].split("\nPY\n", 1)[0]
        initial = dict(mysql_container="owned-mysql", platform_processes={"system-backend": "system-1"},
                       runtime_processes={"duckdb-engine": "duckdb-1"}, worker_instances={"meta-worker": {"instance_id": "worker-1"}})
        restarted = dict(mysql_container="owned-mysql", platform_processes={"system-backend": "system-2"},
                         runtime_processes={"duckdb-engine": "duckdb-2"}, worker_instances={"meta-worker": {"instance_id": "worker-2"}})
        with tempfile.TemporaryDirectory() as work, patch.object(sys, "argv", [str(entry), work]):
            Path(work, "runtime.json").write_text(json.dumps(initial))
            second = Path(work, "restarted-runtime.json")
            second.write_text(json.dumps(restarted))
            exec(compile(check, str(entry), "exec"), {})
            self.assertTrue(json.loads(Path(work, "restart.json").read_text())["owner_schema_digests_unchanged"])
            for key in initial:
                with self.subTest(key=key), self.assertRaises(AssertionError):
                    wrong_value = "foreign-mysql" if key == "mysql_container" else initial[key]
                    second.write_text(json.dumps(restarted | {key: wrong_value}))
                    exec(compile(check, str(entry), "exec"), {})
            persistence = {"objectstore_provider": "rustfs", "rustfs_container": "rustfs-before",
                           "rustfs_data_volume": "owned-rustfs-data", "mysql_data_volume": "owned-mysql-data",
                           "standard_runtime": {"objectstore_endpoint": "rustfs:9000"}}
            names = ("system-backend", "gateway", "standard-backend", "nginx")
            initial.update(persistence, platform_processes={name: name + "-old" for name in names})
            restarted.update(persistence, platform_processes={name: name + "-new" for name in names})
            Path(work, "runtime.json").write_text(json.dumps(initial))
            second.write_text(json.dumps(restarted))
            exec(compile(check, str(entry), "exec"), {})
            self.assertTrue(json.loads(Path(work, "restart.json").read_text())["rustfs_container_and_volume_unchanged"])
            for key in ("rustfs_container", "rustfs_data_volume", "mysql_data_volume", "standard_runtime"):
                with self.subTest(key=key), self.assertRaisesRegex(AssertionError, key):
                    second.write_text(json.dumps(restarted | {key: "different"}))
                    exec(compile(check, str(entry), "exec"), {})

    def test_full_startup_archive_redacts_credentials_and_keeps_the_first_error(self):
        entry = ROOT / "scripts/test/compose-mysql-platform-online.sh"
        collector = entry.read_text().split("<<'PYSTARTUP'", 1)[1].split("\n", 1)[1].split("\nPYSTARTUP\n", 1)[0]
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            env_file = root / ".env"
            env_file.write_text("MEILISEARCH_MASTER_KEY=fixture-search-key\nENCRYPTION_KEY='fixture-encryption-key'\n")
            log = root / "system" / "fixture" / "0001.jsonl"
            log.parent.mkdir(parents=True)
            first_error = dict(msg="Database initialization failed", error="rejected fixture-search-key and fixture-encryption-key",
                               payload="unused payload")
            log.write_text("\n".join(json.dumps(dict(module_name="system", role="backend", level=level, message=json.dumps(body)))
                                     for level, body in [("info", {"msg": "routine"}), ("error", first_error),
                                                         ("error", {"msg": "subsequent error"})]))
            result = subprocess.check_output([sys.executable, "-c", collector, str(root), str(env_file)], text=True)
            wrapper = root / "wrapper.log"
            wrapper.write_text("routine output\nfork/exec /app/runtime-log: permission denied\nsecond error\n")
            direct = subprocess.check_output([sys.executable, "-c", collector, str(root), str(env_file), str(wrapper)], text=True)
        self.assertEqual(json.loads(result), {"system/backend": {"message": "Database initialization failed",
                         "error": "rejected [REDACTED] and [REDACTED]"}})
        self.assertEqual(json.loads(direct), {"message": "fork/exec /app/runtime-log: permission denied"})

    def test_manual_hosted_gate_shell_and_python_syntax(self):
        entry = ROOT / "scripts/test/compose-mysql-platform-online.sh"
        subprocess.run(["bash", "-n", entry], check=True)
        parts = entry.read_text().split("<<'PY'\n")
        self.assertEqual(len(parts), 5)
        for part in parts[1:]:
            compile(part.split("\nPY\n", 1)[0], str(entry), "exec")
        receiver = entry.read_text().split("<<'PYRECEIVER'", 1)[1].split("\n", 1)[1]
        compile(receiver.split("\nPYRECEIVER\n", 1)[0], str(entry), "exec")
        workflow = (ROOT / ".github/workflows/online-mysql-platform.yml").read_text()
        events = workflow.split("\non:\n", 1)[1].split("\npermissions:", 1)[0]
        self.assertEqual(re.findall(r"^  ([\w-]+):", events, re.MULTILINE), ["workflow_dispatch"])
        self.assertIn("options: [gateway, service-lineage, manager, manager-search-providers, manager-maintenance-search-providers, manager-search-cutover, catalog-search-providers, asset-search-providers, develop-file, quality-worker, all-modules, full-release, full-alternative-infra, full-alternative-logs, full-cache-providers, full-elasticsearch-release, full-kafka-cdc-restart, full-system-diagnostic, standard-rustfs-restart, standard-rustfs-restore]", events)
        self.assertIn("product_commit:", events)
        self.assertIn("""fromJSON(endsWith(inputs.suite, '-search-providers') && '["meilisearch","elasticsearch"]' || '["meilisearch"]')""", workflow)
        self.assertIn("""fromJSON(inputs.suite == 'full-cache-providers' && '["redis","valkey"]' || '["redis"]')""", workflow)
        self.assertIn('git -C "$RUNNER_TEMP/mysql-search-product" checkout --detach "$ADDP_MYSQL_PRODUCT_COMMIT_INPUT"', workflow)
        self.assertIn('git -C "$RUNNER_TEMP/mysql-kafka-product" checkout --detach "$ADDP_MYSQL_PRODUCT_COMMIT_INPUT"', workflow)
        self.assertIn('git -C "$RUNNER_TEMP/mysql-cache-product" checkout --detach "$ADDP_MYSQL_PRODUCT_COMMIT_INPUT"', workflow)
        self.assertIn("timeout-minutes: ${{ inputs.suite == 'full-alternative-logs' && inputs.upgrade_commit != '' && 360 || (inputs.suite == 'full-alternative-infra' || inputs.suite == 'full-alternative-logs' || inputs.suite == 'standard-rustfs-restore') && 240 || (inputs.suite == 'standard-rustfs-restart' || inputs.suite == 'manager-search-cutover' || inputs.suite == 'full-elasticsearch-release' || inputs.suite == 'full-kafka-cdc-restart' || inputs.suite == 'full-cache-providers') && 180 || 90 }}", workflow)
        self.assertIn("ADDP_MYSQL_SEARCH_PROVIDER_INPUT: ${{ (inputs.suite == 'full-alternative-infra' || inputs.suite == 'full-alternative-logs' || inputs.suite == 'full-elasticsearch-release' || inputs.suite == 'standard-rustfs-restore') && 'elasticsearch' || matrix.search_provider }}", workflow)
        self.assertIn("ADDP_MYSQL_CACHE_PROVIDER_INPUT: ${{ matrix.cache_provider }}", workflow)
        self.assertIn('stage=deploy\nrecord_standard_progress', entry.read_text())
        self.assertIn("checkout --detach \"$ADDP_MYSQL_PRODUCT_COMMIT_INPUT\"", workflow)
        for name in ("mysql-service-lineage-online.py", "mysql-manager-search-online.py", "mysql-develop-file-online.py",
                     "mysql-quality-worker-online.py", "mysql-transfer-cdc-restart-online.py", "standard-document-storage-online.py"):
            probe = ROOT / "scripts/test" / name
            compile(probe.read_text(), str(probe), "exec")
        self.assertIn("\npermissions:\n  contents: read\n", workflow)
        self.assertIn(f"run: bash {entry.relative_to(ROOT)}", workflow)

    def test_manager_maintenance_fault_sidecar_has_no_published_or_host_network_port(self):
        entry = (ROOT / "scripts/test/compose-mysql-platform-online.sh").read_text()
        start = 'cat > "$work/manager-search-fault.yml" <<\'YAML\'\n'
        overlay = entry.split(start, 1)[1].split("\nYAML\n", 1)[0]
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            config, proxy = root / "search-fault.json", root / "proxy.py"
            source = root / "manager-search-fault.yml"
            source.write_text(overlay)
            project = subprocess.check_output(
                ["docker", "compose", "--env-file", "/dev/null", "-f", str(source), "config", "--format", "json"],
                env=dict(os.environ, ADDP_ONLINE_TEST_RUN_ID="manager-maintenance-model",
                         ADDP_MANAGER_FAULT_CONFIG=str(config), ADDP_MANAGER_FAULT_SCRIPT=str(proxy)), text=True,
            )
        service = json.loads(project)["services"]["search-maintenance-fault"]
        self.assertNotIn("ports", service)
        self.assertNotIn("network_mode", service)
        self.assertEqual(set(service["networks"]), {"default"})
        self.assertEqual({mount["target"] for mount in service["volumes"]}, {"/fixture/config.json", "/fixture/proxy.py"})
        self.assertTrue(all(mount["read_only"] for mount in service["volumes"]))

    def test_catalog_search_compares_real_index_identities_and_refuses_visibility_leaks(self):
        catalog = importlib.import_module("scripts.test.catalog-domain-overview-online")
        inventory = {"data": [{"id": "entry-a", "source_identity": "11"},
                              {"id": "entry-b", "source_identity": "12"}], "total": 2}
        denied = Mock(status=403)
        hidden = Mock(payload={"total": 0, "data": []})
        documents = {("entry-a", 7), ("entry-b", 7)}
        author = Mock()
        author.request.return_value = Mock(payload=inventory)
        reader = Mock()
        reader.request.side_effect = [denied, hidden]
        native = Mock(return_value=documents)
        report = catalog.verify_search_visibility(author, reader, 7, {"11", "12"}, native)
        native.assert_called_once_with({"entry-a", "entry-b"})
        self.assertEqual(report["index_document_ids"], ["entry-a", "entry-b"])
        self.assertEqual(report["reader_inventory_http_status"], 403)
        self.assertIn("search=catalogscopepair", reader.request.call_args_list[0].args[1])
        self.assertEqual(reader.request.call_args_list[0].args[2], (403,))
        self.assertIn("view=governance", reader.request.call_args_list[1].args[1])
        reader.request.side_effect = [denied, Mock(payload=inventory)]
        with self.assertRaisesRegex(AssertionError, "leaked"):
            catalog.verify_search_visibility(author, reader, 7, {"11", "12"}, native)
        with self.assertRaises(AssertionError):
            catalog.verify_search_visibility(author, reader, 7, {"11", "12"}, Mock(return_value={("entry-a", 8)}))

    def test_asset_search_requires_published_scope_and_current_physical_status(self):
        asset = importlib.import_module("scripts.test.enterprise-catalog-publishing-online")
        reader = Mock()
        reader.request.return_value.payload = {"total": 1, "data": [{"id": 5}]}
        outsider = Mock()
        outsider.request.return_value.payload = {"total": 0, "data": []}
        query = "/api/v1/portal/search?keyword=assetscopepair"
        statuses = {5: "published", 7: "offline"}
        report = asset.check_portal_search(reader, outsider, Mock(return_value=statuses), query, statuses, {5})
        self.assertEqual(report, {"visible_ids": [5], "index_statuses": statuses, "other_tenant_hits": 0})
        outsider.request.assert_called_once_with("GET", query, (200,))
        outsider.request.return_value.payload = {"total": 1, "data": [{"id": 5}]}
        with self.assertRaisesRegex(AssertionError, "another tenant"):
            asset.check_portal_search(reader, outsider, Mock(return_value=statuses), query, statuses, {5})
        with self.assertRaisesRegex(AssertionError, "draft or unknown"):
            asset.check_portal_search(reader, outsider, Mock(return_value=statuses | {8: "draft"}), query, statuses, {5})

    def test_full_search_indexes_use_three_independent_runtime_identities(self):
        hosted = importlib.import_module("scripts.test.mysql-manager-search-online")
        settings = {}
        for owner, variable in hosted.SEARCH_INDEX_ENV.items():
            prefix = f"ADDP_ELASTICSEARCH_{owner.upper()}"
            settings.update({variable: f"{owner}_index", prefix + "_USER": f"{owner}_runtime",
                             prefix + "_PASSWORD": f"{owner}_fixture_credential"})

        def response(method, path, user, password):
            index = path.split("/")[1]
            owner = index.removesuffix("_index")
            self.assertEqual(method, "GET")
            self.assertTrue(path.endswith("/_settings/index.uuid?flat_settings=true"))
            self.assertEqual((user, password), (f"{owner}_runtime", f"{owner}_fixture_credential"))
            return {index: {"settings": {"index.uuid": index}}}

        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, settings):
            path = Path(directory, "search-indexes.json")
            with patch.object(hosted, "elasticsearch_request", side_effect=response):
                hosted.verify_full_search_indexes(path)
            observed = json.loads(path.read_text())
            self.assertEqual(set(observed), {"manager", "catalog", "asset"})
            self.assertEqual(observed["asset"], {"index": "asset_index", "uuid": "asset_index", "runtime_identity": "asset_runtime"})
            self.assertNotIn("fixture_credential", path.read_text())
            with patch.object(hosted, "elasticsearch_request", side_effect=lambda method, path, user, password: {
                path.split("/")[1]: {"settings": {"index.uuid": "duplicate"}},
            }), self.assertRaises(AssertionError):
                hosted.verify_full_search_indexes(path)

    def test_develop_probe_uses_business_pid_and_requires_an_unleased_original_row(self):
        develop = importlib.import_module("scripts.test.mysql-develop-file-online")
        raw = ("Name:\tserver\nUid:\t10001\t10001\t10001\t10001\nGid:\t10001\t10001\t10001\t10001\n"
               "Groups:\t\nCapEff:\t0000000000000000\nNoNewPrivs:\t1")
        with patch.object(develop, "command", return_value=raw) as run:
            self.assertEqual(develop.develop_process_identity("container"),
                             dict(pid=1, uid=10001, gid=10001, supplementary_groups=[],
                                  effective_capabilities=0, no_new_privileges=True))
            run.assert_called_once_with(["docker", "exec", "container", "cat", "/proc/1/status"])
        for wrong in (raw.replace("server", "runtime-log"), raw.replace("10001", "0", 1), raw.replace("CapEff:\t0000000000000000", "CapEff:\t1")):
            with patch.object(develop, "command", return_value=wrong), self.assertRaises(develop.SuiteError):
                develop.develop_process_identity("container")
        waiting = dict(status="pending", attempt=0, lease_absent=True, unstarted=True, admission_state="pending",
                       admission_approval_ids=[], runtime_execution_id=None, authorization_id="7", runtime_status="-")
        develop.verify_pending(waiting, "7")
        for value in (dict(attempt=1), dict(lease_absent=False), dict(admission_approval_ids=["a"]), dict(authorization_id="8")):
            with self.subTest(value=value), self.assertRaises(develop.SuiteError):
                develop.verify_pending(waiting | value, "7")

    def test_manager_keyword_cursor_checks_the_same_withdrawn_document_for_both_rankings(self):
        hosted = importlib.import_module("scripts.test.mysql-manager-search-online")
        documents = {"orders-doc": hosted.TABLES[0], "shipments-doc": hosted.TABLES[1]}
        cursor = "opaque-first-page-cursor"

        def page(size, *ids, continuation=None):
            return {"page_size": size, "exhausted": continuation is None, "next_cursor": continuation,
                    "results": [{"document_id": key, "engine_id": 8, "data_item_type": "table",
                                 "full_name": "public." + documents[key], "match_methods": ["keyword"]} for key in ids]}

        denied = {"error_code": "search_context_changed"}
        for first, second in (tuple(documents), tuple(reversed(documents))):
            with self.subTest(first=first):
                search = Mock(side_effect=[page(1, first, continuation=cursor), page(1, second), denied, page(4, "orders-doc")])
                revoke = Mock()
                evidence = {}
                hosted.verify_keyword_cursor(search, documents, 8, revoke, lambda **facts: evidence.update(facts))
                revoke.assert_called_once_with("shipments-doc")
                self.assertEqual([call.args for call in search.call_args_list], [(1,), (1, cursor), (1, cursor), (4,)])
                self.assertEqual(search.call_args_list[2].kwargs, {"expected": 409})
                self.assertEqual(evidence["paged_tables"], [documents[first], documents[second]])
                self.assertEqual(evidence["fresh_tables"], [hosted.TABLES[0]])
                self.assertNotIn(cursor, json.dumps(evidence))

        first_page = page(1, "orders-doc", continuation=cursor)
        second_page = page(1, "shipments-doc")
        for sequence in (
            [first_page, page(1, "orders-doc")],
            [first_page, second_page, denied | {"data": {"results": []}}],
            [first_page, second_page, denied, page(4, "orders-doc", "shipments-doc")],
        ):
            with self.subTest(sequence=sequence), self.assertRaises(AssertionError):
                hosted.verify_keyword_cursor(Mock(side_effect=sequence), documents, 8, Mock(), Mock())

    def test_hosted_manager_elasticsearch_bootstrap_uses_an_exact_index_role(self):
        hosted = importlib.import_module("scripts.test.mysql-manager-search-online")
        index = "manager-hosted-index"
        user = "manager_runtime"
        role = "addp_hosted_manager"
        other_index = "unrelated_hosted_content_documents"
        privileges = hosted.ELASTICSEARCH_INDEX_PRIVILEGES
        response = {
            "cluster": dict.fromkeys(("manage_security", "manage", "monitor"), False),
            "index": {index: dict.fromkeys(privileges, True), other_index: dict.fromkeys(privileges, False)},
        }
        env = dict(MANAGER_SEARCH_CONTENT_INDEX=index, ADDP_ELASTICSEARCH_MANAGER_USER=user,
                   ADDP_ELASTICSEARCH_MANAGER_PASSWORD="runtime-only")
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, env):
            work = Path(directory)
            (work / "elasticsearch.env").write_text("ELASTICSEARCH_PASSWORD=bootstrap-only\n")
            provisioned = [{"role": {"created": True}}, {"created": True}, None, {"username": user, "roles": [role]}]
            with patch.object(hosted, "elasticsearch_request", side_effect=provisioned + [response]) as request:
                hosted.prepare_elasticsearch(work, work)
                role_request, user_request, absent, identity, privilege_check = [call.args for call in request.call_args_list]
                self.assertEqual(role_request, ("PUT", f"/_security/role/{role}", "elastic", "bootstrap-only",
                    {"cluster": [], "indices": [{"names": [index], "privileges": privileges}]}))
                self.assertEqual(user_request, ("PUT", f"/_security/user/{user}", "elastic", "bootstrap-only",
                    {"password": "runtime-only", "roles": [role]}))
                self.assertEqual(absent, ("HEAD", "/" + index, "elastic", "bootstrap-only"))
                self.assertEqual(request.call_args_list[2].kwargs, {"expected": 404})
                self.assertEqual(identity[2:], (user, "runtime-only"))
                self.assertEqual(privilege_check[2:4], (user, "runtime-only"))
            report = (work / "manager-elasticsearch-role.json").read_text()
            self.assertTrue(json.loads(report)["index_absent_before_release"])
            self.assertTrue(json.loads(report)["other_index_privileges_denied"])
            self.assertNotIn("bootstrap-only", report)
            self.assertNotIn("runtime-only", report)
            wrong = response | {"index": response["index"] | {other_index: dict.fromkeys(privileges, True)}}
            with patch.object(hosted, "elasticsearch_request", side_effect=provisioned + [wrong]), self.assertRaises(AssertionError):
                hosted.prepare_elasticsearch(work, work)
            with patch.object(hosted, "elasticsearch_request", return_value={index: {"mappings": {"_meta": {"owner": "manager", "schema": "content-v1"}}}}):
                self.assertEqual(hosted.manager_elasticsearch_index(index), {"owner": "manager", "schema": "content-v1"})

    def test_develop_fixture_guard_does_not_select_native_mode_for_production(self):
        entry = (ROOT / "scripts/test/compose-mysql-platform-online.sh").read_text()
        fixture = re.search(r"(?m)^develop_file_fixture\(\) \{\n[^}]*^\}", entry).group()
        subprocess.run(["bash", "-ec", fixture + r'''
            python3() { [[ "$ADDP_ONLINE_HOST" == 1 && "$ADDP_ONLINE_HOSTED" == 1 ]]; }
            unset ADDP_ONLINE_HOST ADDP_ONLINE_HOSTED
            develop_file_fixture stop-nfs
            [[ -z "${ADDP_ONLINE_HOST+x}${ADDP_ONLINE_HOSTED+x}" ]]
        '''], check=True)
        self.assertNotRegex(entry, r"(?m)^\s*export .*\bADDP_ONLINE_(?:HOST|HOSTED)=")

    def test_develop_partial_approval_uses_the_public_omitted_receipt(self):
        develop = importlib.import_module("scripts.test.mysql-develop-file-online")
        original = dict(authorization_id="7", scope_digest="authority", execution_id="original")
        first = original | dict(state="approved", approval={"approval_id": "receipt"})
        second = original | dict(state="awaiting_approval")
        develop.verify_one_approval(first, second, "original", "receipt", ("7", "authority"))
        for value in (dict(approval=first["approval"]), dict(state="approved"), dict(execution_id="other")):
            with self.subTest(value=value), self.assertRaises(develop.SuiteError):
                develop.verify_one_approval(first, second | value, "original", "receipt", ("7", "authority"))

    def test_quality_requires_the_original_live_worker_claim(self):
        hosted = importlib.import_module("scripts.test.mysql-quality-worker-online")
        shared = importlib.import_module("scripts.utils.hosted_mysql_platform")
        running = dict(execution_id="original", status="running", attempt=1, source_task_id="7", triggered_by=21,
                       authorized=1, lease_present=1, lease_live=1, started_at="start", completed_at=None,
                       worker_instance="quality-fixture", worker_owner="quality-fixture-1")
        hosted.verify_live_claim(running, "original", 7, 21)
        for change in (dict(execution_id="different"), dict(attempt=2), dict(lease_live=0), dict(worker_owner="other-1"),
                       dict(worker_instance=None), dict(triggered_by=22), dict(worker_owner="quality-fixture-extra")):
            with self.subTest(change=change), self.assertRaises(shared.SuiteError):
                hosted.verify_live_claim(running | change, "original", 7, 21)

    def test_develop_nfs_exports_only_to_the_owned_bridge_and_loopback(self):
        nfs = importlib.import_module("scripts.utils.online_nfs_fixture")
        network = {"Name": "fixture-bridge", "Driver": "bridge", "Scope": "local",
                   "Labels": {"com.docker.compose.project": "fixture-infra", "com.docker.compose.network": "default"},
                   "IPAM": {"Config": [{"Subnet": "172.28.0.0/16", "Gateway": "172.28.0.1"}]}}
        with tempfile.TemporaryDirectory() as work, tempfile.TemporaryDirectory(prefix="addp-develop-file-", dir="/tmp") as owned:
            secret, root = Path(work).resolve(), Path(owned).resolve()
            export = ""

            def run(args, **kwargs):
                nonlocal export
                if args[:3] == ["docker", "network", "inspect"]:
                    return json.dumps([network])
                if args[:2] == ["sudo", "tee"]:
                    export = kwargs["input"]
                if args[:2] == ["showmount", "-e"]:
                    return "Export list:\n" + export
                if args == ["sudo", "exportfs", "-s"]:
                    return export
                return ""

            fixture = nfs.NFSExport("develop-file", run, publication=True)
            with self.assertRaisesRegex(nfs.FixtureError, "owned Compose fixture bridge"):
                fixture.lifecycle("start", secret, "develop-file-1-1", compose_bridge=("fixture-bridge", "wrong"))
            with patch.object(nfs.tempfile, "mkdtemp", return_value=str(root)):
                evidence = fixture.lifecycle("start", secret, "develop-file-1-1", compose_bridge=("fixture-bridge", "fixture-infra"))
            self.assertEqual(evidence, {"started": True, "root_squash": True, "clients": ["127.0.0.1", "172.28.0.0/16"]})
            _, loopback, bridge = export.split()
            self.assertEqual(loopback, "127.0.0.1(rw,sync,no_subtree_check,insecure,root_squash)")
            self.assertEqual(bridge, "172.28.0.0/16(rw,sync,no_subtree_check,insecure,root_squash)")
            descriptor = json.loads((secret / "develop-file-nfs-engine.json").read_text())
            self.assertEqual(descriptor["connection_info"]["server"], "172.28.0.1")
            self.assertEqual((root / "outputs").stat().st_mode & 0o7777, 0o755)


class FormatImageVerificationTest(unittest.TestCase):
    def test_matches_only_running_container_platform_manifest(self):
        container = "a" * 64
        digest = "sha256:" + "b" * 64
        manifest = {"mediaType": "application/vnd.oci.image.manifest.v1+json", "digest": digest,
                    "platform": {"os": "linux", "architecture": "arm64"}}
        state = {"id": container, "status": "running", "started_at": "2026-12-06T01:02:03Z", "manifest": manifest}
        inventory = release.load_module("test_format_inventory", "scripts/utils/deployment-inventory.py")
        docker = Mock(return_value=json.dumps(state))
        with patch.object(release, "load_module", return_value=inventory), patch.object(
                inventory, "local_docker", return_value=(docker, {"id": "docker-fixture"}, "linux_docker")):
            self.assertEqual(release.verify_format_image(container, digest), {
                "container_id": container, "docker_engine_id": "docker-fixture", "started_at": state["started_at"],
                "platform": "linux/arm64", "manifest_digest": digest})
            for changes in ({"status": "paused"}, {"id": "d" * 64}, {"manifest": None},
                            {"manifest": dict(manifest, digest=IMAGE_ID)}, {"manifest": dict(manifest, platform={})},
                            {"manifest": dict(manifest, mediaType="application/vnd.oci.image.index.v1+json")},
                            {"manifest": dict(manifest, mediaType="application/vnd.oci.image.config.v1+json")}):
                with self.subTest(changes=changes), self.assertRaises(ValueError):
                    docker.return_value = json.dumps(dict(state, **changes))
                    release.verify_format_image(container, digest)
            docker.reset_mock()
            for identity, expected in ((container[:12], digest), (container, "latest")):
                with self.assertRaises(ValueError):
                    release.verify_format_image(identity, expected)
            docker.assert_not_called()


class ReleaseVerificationTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.root = Path(self.temporary.name)
        self.root_patch = patch.object(release, "ROOT", self.root)
        self.root_patch.start()
        for name in (*release.COMPOSE_FILES.values(), "scripts/infra/traces-platform.yml", "scripts/prod/geopython-metrics.yml",
                     "scripts/prod/connect-infra.yml", "scripts/prod/connect-platform.yml"):
            path = self.root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("services: {}\n")
        self.directory = self.root / "dist/compose-release"
        self.directory.mkdir(parents=True)
        self.filename = self.directory / "manifest.json"
        self.manifest = {
            "schema": "addp.compose-release/v1", "source_commit": "b" * 40,
            "build_root": "/builder/source", "platform": "linux/arm64",
            "version": "fixture", "registry": "registry.invalid",
            "selection": release.selection({}), "inputs": release.compose_inputs(),
            "projects": {project: {project + "-service": REFERENCE} for project in release.COMPOSE_FILES},
            "sources": {}, "image_ids": {REFERENCE: IMAGE_ID},
        }
        self.models = {project: {project + "-service": {"image": IMAGE_ID, "pull_policy": "never"}}
                       for project in release.COMPOSE_FILES}
        self.save()

    def tearDown(self):
        self.root_patch.stop()
        self.temporary.cleanup()

    def save(self):
        self.filename.write_text(json.dumps(self.manifest))

    def verify(self, env=None):
        with patch.object(release, "native_platform", return_value="linux/arm64"), \
             patch.object(release, "inspect_image", return_value={"Id": IMAGE_ID}) as inspect, \
             patch.object(release, "execute") as execute, \
             patch.object(release, "compose_model", side_effect=lambda project, *_: self.models[project]):
            result = release.verify(self.filename, env or {})
            return result, inspect, execute

    def test_fixed_release_is_verified_without_build_or_mutable_tag_pull(self):
        result, inspect, execute = self.verify()
        self.assertEqual(result, self.filename.resolve())
        inspect.assert_called_once()
        execute.assert_not_called()

    def test_postgres_capability_probe_is_platform_bound(self):
        env = {}
        with patch.object(release, "execute") as execute:
            release.verify_postgres_capabilities(REFERENCE, "linux/arm64", env)
        execute.assert_called_once_with(
            ["docker", "run", "--rm", "--network", "none", "--platform", "linux/arm64",
             "--entrypoint", "sh", REFERENCE, "-ec",
             "test -r /usr/share/postgresql/15/extension/postgis.control && "
             "test -r /usr/share/postgresql/15/extension/vector.control"], env)

    def test_postgres_capability_probe_rejects_missing_extension(self):
        with patch.object(release, "execute", side_effect=subprocess.CalledProcessError(1, ["docker"])), \
                self.assertRaisesRegex(ValueError, "缺少 PostGIS 或 pgvector"):
            release.verify_postgres_capabilities(REFERENCE, "linux/amd64", {})

    def test_missing_manifest_stops_before_docker(self):
        self.filename.unlink()
        with patch.object(release, "native_platform") as engine:
            with self.assertRaises(FileNotFoundError):
                release.verify(self.filename, {})
            engine.assert_not_called()

    def test_changed_compose_file_is_rejected(self):
        (self.root / "docker-compose.yml").write_text("services: {changed: {}}")
        with self.assertRaisesRegex(ValueError, "Compose source inputs"):
            self.verify()

    def test_infra_selection_is_frozen_and_unverified_full_stack_is_rejected(self):
        for key, selected in release.INFRA_PROVIDERS.items():
            with self.subTest(key=key):
                self.assertEqual(self.manifest["selection"][key], selected)
                with self.assertRaisesRegex(ValueError, key):
                    release.selection({key: "unverified"})

    def test_oceanbase_full_release_owns_no_database_container_or_port(self):
        command = """
source scripts/infra/platform-database.sh
source scripts/infra/ports.sh
docker() { [[ "$1" == ps ]] || return 1; echo "$EXISTING"; }
addp_select_managed_database "$PWD"
addp_infra_port_specs
"""
        for service, manifest, ok in (("", "fixed", True), ("postgres", "fixed", False), ("", "", False)):
            with self.subTest(service=service, manifest=manifest):
                env = dict(PATH=os.environ["PATH"], ADDP_INFRA_DATABASE_PROVIDER="oceanbase",
                           ADDP_RELEASE_MANIFEST=manifest, EXISTING=service)
                result = subprocess.run(["bash", "-ec", command], cwd=ROOT, env=env, text=True, capture_output=True)
                self.assertEqual(result.returncode == 0, ok, result.stderr)
                if ok:
                    self.assertNotIn("POSTGRES_PORT", result.stdout)
                    self.assertIn("redis REDIS_PORT ", result.stdout)
                    self.assertNotIn("MANAGER_SEARCH_REDIS_PORT", result.stdout)

    def test_existing_scoped_mysql_selection(self):
        prefix = """
source "$1"
docker() {
    case "$1" in
      ps) echo "${SYSTEM_ID:-}" ;;
      inspect)
        case "$3" in
          *NetworkSettings*) echo "${NETWORK:-fixture-net}" ;;
          *Config.Env*) echo "${STORED_PROVIDER:-mysql}" ;;
          *) return 1 ;;
        esac ;;
      *) return 1 ;;
    esac
}
"""
        for settings, expected in [
            ({"SYSTEM_ID": "system1"}, "mysql"),
            ({"SYSTEM_ID": "system1", "STORED_PROVIDER": "oceanbase", "ADDP_MYSQL_HOST": "odp", "ADDP_MYSQL_PORT": "2883"}, "oceanbase"),
            ({"SYSTEM_ID": "system1", "STORED_PROVIDER": "oceanbase", "ADDP_INFRA_DATABASE_PROVIDER": "mysql"}, None),
            ({"ADDP_INFRA_DATABASE_PROVIDER": "oceanbase", "ADDP_MYSQL_HOST": "odp", "ADDP_MYSQL_PORT": "65536"}, None),
            ({"ADDP_INFRA_DATABASE_PROVIDER": "oceanbase"}, None),
            ({"ADDP_INFRA_DATABASE_PROVIDER": "postgres"}, "postgres"),
            ({}, None),
            ({"SYSTEM_ID": "system1", "ADDP_INFRA_DATABASE_PROVIDER": "postgres"}, None),
            ({"SYSTEM_ID": "system1", "NETWORK":"other"}, None),
        ]:
            with self.subTest(settings=settings):
                env = dict(PATH=os.environ["PATH"], ADDP_DEPLOYMENT_SCOPE="system-meta-gateway",
                           ADDP_DEPLOYMENT_PROJECT="fixture", ADDP_DEPLOYMENT_NETWORK="fixture-net", **settings)
                result = subprocess.run(["bash", "-ec", prefix + 'addp_select_release_database && echo "$ADDP_INFRA_DATABASE_PROVIDER"',
                                         "_", str(ROOT / "scripts/infra/platform-database.sh")],
                                        env=env, text=True, capture_output=True)
                if expected:
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertEqual(result.stdout.splitlines()[-1], expected)
                else:
                    self.assertNotEqual(result.returncode, 0)


    def test_scoped_database_release_uses_only_external_infra(self):
        for provider in ("postgres", "mysql", "oceanbase"):
            env = {"ADDP_DEPLOYMENT_SCOPE": "system-meta-gateway", "ADDP_INFRA_DATABASE_PROVIDER": provider}
            self.assertEqual(release.selection(env)["ADDP_INFRA_DATABASE_PROVIDER"], provider)
            for project in ("infra", "runtimes"):
                self.assertEqual(release.compose_model(project, env), {})
        self.assertEqual(release.selection({"ADDP_INFRA_DATABASE_PROVIDER": "mysql"})["ADDP_INFRA_DATABASE_PROVIDER"], "mysql")

    def test_capability_change_requires_another_prepared_release(self):
        with self.assertRaisesRegex(ValueError, "Capability selection"):
            self.verify({"ADDP_OBSERVABILITY_LOGS_ENABLED": "false"})

    def test_supermap_selection_change_requires_another_prepared_release(self):
        with self.assertRaisesRegex(ValueError, "Capability selection"):
            self.verify({"ADDP_SUPERMAP_WORKFLOW_ENABLED": "false"})

    def test_mysql_and_oceanbase_releases_cannot_be_interchanged(self):
        for prepared, requested in (("mysql", "oceanbase"), ("oceanbase", "mysql")):
            self.manifest["selection"]["ADDP_INFRA_DATABASE_PROVIDER"] = prepared
            self.save()
            with self.assertRaisesRegex(ValueError, "Capability selection"):
                self.verify({"ADDP_INFRA_DATABASE_PROVIDER": requested})

    def test_cache_provider_must_match_the_prepared_release(self):
        for prepared, requested in (("redis", "valkey"), ("valkey", "redis")):
            with self.subTest(prepared=prepared, requested=requested):
                self.manifest["selection"]["ADDP_INFRA_CACHE_PROVIDER"] = prepared
                self.save()
                with self.assertRaisesRegex(ValueError, "Capability selection"):
                    self.verify({"ADDP_INFRA_CACHE_PROVIDER": requested})

    def test_wrong_architecture_is_rejected(self):
        self.manifest["platform"] = "linux/amd64"
        self.save()
        with self.assertRaisesRegex(ValueError, "platform differs"):
            self.verify()

    def test_mutable_tag_is_rejected(self):
        self.manifest["projects"]["infra"]["infra-service"] = "registry.invalid/image:latest"
        self.save()
        with self.assertRaisesRegex(ValueError, "repository digest"):
            self.verify()

    def test_build_definition_cannot_survive_the_production_merge(self):
        self.models["runtimes"]["runtimes-service"]["build"] = {"context": "."}
        with self.assertRaisesRegex(ValueError, "Compose image is not frozen"):
            self.verify()

    def test_changed_image_or_extra_service_is_rejected(self):
        self.models["infra"]["unexpected"] = {"image": IMAGE_ID, "pull_policy": "never"}
        with self.assertRaisesRegex(ValueError, "services differ"):
            self.verify()
        del self.models["infra"]["unexpected"]
        self.models["platform"]["platform-service"]["image"] = "registry.invalid/image:latest"
        with self.assertRaisesRegex(ValueError, "not frozen"):
            self.verify()

    def test_missing_local_image_is_pulled_by_digest(self):
        error = subprocess.CalledProcessError(1, ["docker", "image", "inspect"])
        with patch.object(release, "native_platform", return_value="linux/arm64"), \
             patch.object(release, "inspect_image", side_effect=[error, {"Id": IMAGE_ID}]), \
             patch.object(release, "execute") as execute, \
             patch.object(release, "compose_model", side_effect=lambda project, *_: self.models[project]):
            release.verify(self.filename, {})
            self.assertEqual(execute.call_args.args[0], ["docker", "pull", REFERENCE])

    def test_digest_pull_must_match_the_frozen_image_id(self):
        error = subprocess.CalledProcessError(1, ["docker", "image", "inspect"])
        with patch.object(release, "native_platform", return_value="linux/arm64"), \
             patch.object(release, "inspect_image", side_effect=[error, {"Id": "sha256:" + "d" * 64}]), \
             patch.object(release, "execute"):
            with self.assertRaisesRegex(ValueError, "image ID differs"):
                release.verify(self.filename, {})

    def test_failed_digest_pull_never_falls_back_to_build(self):
        error = subprocess.CalledProcessError(1, ["docker", "image", "inspect"])
        with patch.object(release, "native_platform", return_value="linux/arm64"), \
             patch.object(release, "inspect_image", side_effect=error), \
             patch.object(release, "execute", side_effect=error) as execute:
            with self.assertRaises(subprocess.CalledProcessError):
                release.verify(self.filename, {})
            self.assertEqual(execute.call_args.args[0], ["docker", "pull", REFERENCE])

    def test_actual_repository_extends_files_are_part_of_the_input_fingerprint(self):
        (self.root / "scripts/infra/shared.yml").write_text("services: {}\n")
        (self.root / "docker-compose.infra.yml").write_text(
            "services:\n  sample:\n    extends: {file: scripts/infra/shared.yml, service: sample}\n")
        self.assertIn("scripts/infra/shared.yml", release.compose_inputs())

    def test_override_removes_build_and_disables_implicit_pull(self):
        path = self.directory / "infra-images.yml"
        release.write_override(path, {"minio": REFERENCE})
        self.assertIn("build: !reset null", path.read_text())
        self.assertIn("profiles: !reset []", path.read_text())
        self.assertIn("pull_policy: never", path.read_text())
        self.assertIn(REFERENCE, path.read_text())

    def test_current_release_switch_keeps_the_previous_release(self):
        self.filename.unlink()
        self.directory.rmdir()
        first = self.root / "dist/releases/first"
        second = self.root / "dist/releases/second"
        first.mkdir(parents=True)
        second.mkdir()
        (first / "manifest.json").write_text("first")
        (second / "manifest.json").write_text("second")
        release.activate(first)
        release.activate(second)
        self.assertEqual((self.directory / "manifest.json").read_text(), "second")
        self.assertEqual((first / "manifest.json").read_text(), "first")


class RuntimeSelectionTest(unittest.TestCase):
    def test_infra_postgres_healthcheck_runs_directly_under_container_init(self):
        env = release.release_environment(
            dict(os.environ, ADDP_INFRA_DATABASE_PROVIDER="postgres", ADDP_DEPLOYMENT_SCOPE="full",
                 POSTGRES_USER="postgres-fixture", COMPOSE_DISABLE_ENV_FILE="1",
                 REDIS_PASSWORD="redis-fixture", INFRA_FALKORDB_PASSWORD="graph-fixture"),
            "fixture", "fixture.example", "linux/amd64",
        )
        postgres = release.compose_model("infra", env)["postgres"]
        self.assertIs(postgres.get("init"), True)
        self.assertEqual(postgres["healthcheck"]["test"], ["CMD", "pg_isready", "-U", "postgres-fixture"])

    def test_full_connect_release_scopes_private_material(self):
        env = release.release_environment(
            dict(os.environ, ADDP_DEPLOYMENT_SCOPE="full", ADDP_INFRA_DATABASE_PROVIDER="postgres",
                 ADDP_INFRA_MESSAGE_PROVIDER="redpanda", COMPOSE_DISABLE_ENV_FILE="1",
                 REDIS_PASSWORD="redis-fixture", INFRA_FALKORDB_PASSWORD="graph-fixture"),
            "fixture", "fixture.example", "linux/amd64")
        infra = release.compose_model("infra", env)
        platform = release.compose_model("platform", env)
        connect = infra["kafka-connect"]
        self.assertEqual(release.owned_image("infra", "kafka-connect", connect, env, {}), "infra-connect")
        self.assertEqual(connect["environment"]["CONNECT_REST_EXTENSION_CLASSES"], "io.addp.cdc.ConnectManagementAccess")
        self.assertEqual(connect["environment"]["CONNECT_LISTENERS"], "https://0.0.0.0:8083")
        self.assertEqual(platform["transfer-backend"]["environment"]["KAFKA_CONNECT_URL"], "https://kafka-connect:8083")
        mounts = {
            name: {Path(volume["source"]).name for volume in service.get("volumes", [])
                   if "connect-access" in volume.get("source", "")}
            for name, service in {"kafka-connect": connect, **platform}.items()
        }
        self.assertEqual({name: paths for name, paths in mounts.items() if paths}, {
            "kafka-connect": {"server"}, "system-backend": {"system"}, "transfer-backend": {"transfer"},
        })


    def test_log_observer_credential_only_reaches_infra_observer(self):
        key = "LOG_OBSERVER_SERVICE_CLIENT_SECRET"
        marker = "disposable-log-observer-fixture"
        env = {"PATH": os.environ["PATH"], "HOME": os.environ["HOME"], key: marker,
               "ADDP_DEPLOYMENT_PROJECT": "observer-fixture", "ADDP_DEPLOYMENT_NETWORK": "observer-network"}
        for files, expected in ((("docker-compose.yml",), set()),
                                (("scripts/prod/system-meta-gateway.yml",), set()),
                                (("docker-compose.infra.yml", "scripts/infra/runtime-logs.yml"), {"runtime-log-observer"})):
            with self.subTest(files=files):
                command = ["docker", "compose", "--env-file", ".env.example"]
                for compose in files:
                    command.extend(["-f", compose])
                result = subprocess.run(command + ["--profile", "*", "config", "--format", "json"],
                                        cwd=ROOT, env=env, check=True, capture_output=True)
                services = json.loads(result.stdout)["services"]
                environments = {name: service.get("environment", {}) for name, service in services.items()}
                self.assertEqual({name for name, values in environments.items() if key in values}, expected)
                self.assertEqual({name for name, values in environments.items() if marker in values.values()}, expected)
                for name in expected:
                    self.assertEqual(environments[name][key], marker)

    def test_private_database_override_is_removed_on_success_and_failure(self):
        source = (ROOT / "scripts/prod/start.sh").read_text()
        prepare = source[source.index("addp_release_lifecycle_lock_with_database()"):source.index('if [[ "$(sed -n')]
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp).resolve()
            private = root / ".dev-state/database-runtime"
            private.mkdir(mode=0o700, parents=True)
            path = private / "system.env"
            path.write_text("ADDP_DATABASE_RUNTIME_USER=addp_system_runtime\nADDP_DATABASE_RUNTIME_PASSWORD=fixture_private_database_password_123\n")
            path.chmod(0o600)
            for status in (0, 7):
                command = """
platform_compose() { echo system-backend; }
addp_release_lifecycle_lock() { echo released; }
PLATFORM_COMPOSE_FILES=()
""" + prepare + """
test -s "${PLATFORM_COMPOSE_FILES[1]}"
exit "$1"
"""
                result = subprocess.run(["bash", "-euc", command, "_", str(status)], cwd=ROOT,
                                        env=dict(PATH=os.environ["PATH"], ROOT_DIR=str(root), ADDP_DATABASE_RUNTIME_MODULES="system"),
                                        capture_output=True, text=True)
                self.assertEqual(result.returncode, status, result.stderr)
                self.assertEqual(result.stdout.strip(), "released")
                self.assertEqual(list(private.iterdir()), [path])

    def test_database_owners_receive_only_their_own_runtime_login(self):
        policy = importlib.import_module("scripts.infra.module-database")
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp).resolve()
            private = policy.directory(root)
            private.mkdir(mode=0o700, parents=True)
            env = dict(PATH=os.environ["PATH"], ADDP_DEPLOYMENT_PROJECT="iam-fixture", ADDP_DEPLOYMENT_NETWORK="iam-net",
                       ADDP_DATABASE_RUNTIME_USER="shared", ADDP_DATABASE_RUNTIME_PASSWORD="shared-fixture")
            for owner in policy.OWNERS:
                path = private / (owner + ".env")
                path.write_text(f"{policy.USER}=addp_{owner}_runtime\n{policy.PASSWORD}={owner * 8}1234567890\n")
                path.chmod(0o600)
            for source in ("docker-compose.yml", "scripts/prod/system-meta-gateway.yml"):
                command = ["docker", "compose", "--env-file", ".env.example", "-f", source, "--profile", "*"]
                def services(*args):
                    result = subprocess.run([*command, *args, "config", "--format", "json"], cwd=ROOT,
                                            env=env, check=True, text=True, capture_output=True)
                    return json.loads(result.stdout)["services"]
                original = services()
                for switched in (policy.OWNERS, {"transfer", "system"}):
                    env[policy.MODULES] = ",".join(sorted(switched))
                    result = subprocess.run([sys.executable, "scripts/infra/module-database.py", "compose", str(root)],
                                            input="\n".join(original), cwd=ROOT, env=env, check=True, text=True, capture_output=True)
                    override = Path(result.stdout.strip())
                    self.assertEqual(override.stat().st_mode & 0o777, 0o600)
                    self.assertNotIn("1234567890", result.stdout + result.stderr)
                    rendered = services("-f", str(override))
                    self.assertEqual(set(rendered), set(original))
                    for name, service in rendered.items():
                        with self.subTest(source=source, service=name, count=len(switched)):
                            values = service.get("environment", {})
                            before = original[name].get("environment", {})
                            if policy.USER not in before:
                                self.assertFalse({policy.USER, policy.PASSWORD} & values.keys())
                                continue
                            owner = name.split("-")[0]
                            self.assertIn(owner, policy.OWNERS)
                            self.assertEqual(values[policy.USER], f"addp_{owner}_runtime" if owner in switched else "shared")
                            self.assertEqual(values[policy.PASSWORD], owner * 8 + "1234567890" if owner in switched else "shared-fixture")
                            self.assertEqual({k: v for k, v in values.items() if k not in (policy.USER, policy.PASSWORD)},
                                             {k: v for k, v in before.items() if k not in (policy.USER, policy.PASSWORD)})

    def test_cdc_target_credential_only_reaches_system_and_continuous_worker(self):
        key = "TRANSFER_CONTINUOUS_WORKER_SERVICE_CLIENT_SECRET"
        credential = "fixed-cdc-test-credential"
        env = {**os.environ, key: credential, "ADDP_DEPLOYMENT_PROJECT": "cdc-fixture",
               "ADDP_DEPLOYMENT_NETWORK": "cdc-network"}
        for compose in ("docker-compose.yml", "scripts/prod/system-meta-gateway.yml"):
            with self.subTest(compose=compose):
                result = subprocess.run(
                    ["docker", "compose", "--env-file", ".env.example", "-f", compose,
                     "--profile", "*", "config", "--format", "json"],
                    cwd=ROOT, env=env, check=True, capture_output=True,
                )
                services = json.loads(result.stdout)["services"]
                recipients = {name for name, service in services.items()
                              if credential in service.get("environment", {}).values()}
                self.assertEqual(recipients, {"system-backend", "transfer-continuous-worker"})
                for recipient in recipients:
                    self.assertEqual(services[recipient]["environment"][key], credential)

    def test_develop_admission_redis_credentials_in_rendered_services(self):
        scoped = "isolated-admission-subscriber"
        default = "isolated-platform-redis"
        env = dict(os.environ, DEVELOP_ADMISSION_REDIS_PASSWORD=scoped, REDIS_PASSWORD=default,
                   MANAGER_SEARCH_REDIS_PASSWORD="search-only",
                   ADDP_DEPLOYMENT_PROJECT="admission-fixture", ADDP_DEPLOYMENT_NETWORK="admission-network")
        for compose, receiver in (("docker-compose.infra.yml", "redis"),
                                  ("docker-compose.yml", "develop-backend"),
                                  ("scripts/prod/system-meta-gateway.yml", "develop-backend")):
            with self.subTest(compose=compose):
                command = ["docker", "compose", "--env-file", ".env.example", "-f", compose,
                           "--profile", "*", "config", "--format", "json"]
                result = subprocess.run(command, cwd=ROOT, env=env, check=True, capture_output=True)
                services = json.loads(result.stdout)["services"]
                recipients = {name for name, service in services.items()
                              if scoped in service.get("environment", {}).values()}
                self.assertEqual(recipients, {receiver})
                self.assertEqual(services[receiver]["environment"]["DEVELOP_ADMISSION_REDIS_PASSWORD"], scoped)
                search_receivers = {name for name, svc in services.items()
                                    if "search-only" in svc.get("environment", {}).values()}
                self.assertEqual(search_receivers, {"redis"} if receiver == "redis" else {"manager-backend"})
                if receiver == "develop-backend":
                    shared = {name for name, svc in services.items()
                              if "REDIS_HOST" in svc.get("environment", {})}
                    self.assertEqual(shared, {"system-backend", "gateway", "manager-backend",
                                              "meta-backend", "meta-worker", "develop-backend"})
                    self.assertEqual({name for name, svc in services.items()
                                      if default in svc.get("environment", {}).values()}, shared - {"develop-backend"})
                    develop = services[receiver]["environment"]
                    self.assertNotIn(default, develop.values())
                    self.assertNotIn("REDIS_PASSWORD", develop)
                    self.assertEqual(services["system-backend"]["environment"]["REDIS_PASSWORD"], default)

    def test_develop_admission_redis_secret_generation_and_existing_deployment(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            shutil.copy(ROOT / ".env.example", root)
            docker = root / "docker"
            docker.write_text("#!/bin/sh\nexit 1\n")
            docker.chmod(0o700)
            def setup():
                return subprocess.run(["bash", str(ROOT / "scripts/prod/setup-env.sh")], cwd=root,
                                      env=dict(os.environ, PATH=f"{root}:{os.environ['PATH']}"),
                                      capture_output=True)
            self.assertEqual(setup().returncode, 0)
            config = root / ".env"
            self.assertEqual(config.stat().st_mode & 0o777, 0o600)
            initial = config.read_text()
            key = "DEVELOP_ADMISSION_REDIS_PASSWORD"
            scoped = re.search(rf"^{key}=([a-f0-9]{{64}})$", initial, re.M)
            self.assertIsNotNone(scoped)
            default = re.search(r"^REDIS_PASSWORD=(.+)$", initial, re.M).group(1)
            self.assertTrue(scoped.group(1) != default)
            self.assertEqual(setup().returncode, 0)
            self.assertTrue(initial == config.read_text())
            config.write_text(initial.replace(scoped.group(0), f"{key}={default}"))
            self.assertNotEqual(setup().returncode, 0)
            without_secret = initial.replace(scoped.group(0), "")
            config.write_text(without_secret + "\nADDP_DEPLOYMENT_SCOPE=system-meta-gateway\nADDP_DEPLOYMENT_MODULES=develop\n")
            self.assertNotEqual(setup().returncode, 0)
            config.write_text(without_secret + "\nADDP_DEPLOYMENT_SCOPE=system-meta-gateway\nADDP_DEPLOYMENT_MODULES=system\n")
            self.assertEqual(setup().returncode, 0)

    def runtime_model(self, enabled, platform="linux/amd64"):
        env = release.release_environment(dict(os.environ, ADDP_SUPERMAP_WORKFLOW_ENABLED=enabled),
                                          "fixture", "registry.invalid", platform)
        return release.compose_model("runtimes", env), env

    def test_runtime_probes_keep_health_status_and_model_catalog_gate(self):
        from http.server import BaseHTTPRequestHandler, HTTPServer
        from threading import Thread

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self):
                self.send_response(self.server.code if self.path == "/health" else 404)
                self.end_headers()
                self.wfile.write(self.server.body)

            def log_message(self, *args):
                pass

        model, _ = self.runtime_model("false")
        with HTTPServer(("127.0.0.1", 0), Handler) as server:
            thread = Thread(target=server.serve_forever, kwargs={"poll_interval": 0.02})
            thread.start()
            try:
                for engine, port in (("geopython", 8099), ("model3d", 8101), ("pointcloud", 8102), ("document", 8105)):
                    kind, *probe = model[engine + "-workflow-engine"]["healthcheck"]["test"]
                    self.assertIn(str(port), probe[-1])
                    probe[-1] = probe[-1].replace(str(port), str(server.server_port))
                    if kind == "CMD-SHELL":
                        probe = ["sh", "-c", *probe]
                    else:
                        probe[0] = sys.executable
                    cases = [(200, b'{"status":"healthy"}', True), (503, b'{"status":"healthy"}', False)]
                    if engine == "model3d":
                        cases += [(200, b'{"status":"unhealthy"}', False), (200, b'invalid', False)]
                    for server.code, server.body, expected in cases:
                        with self.subTest(engine=engine, status=server.code, body=server.body):
                            result = subprocess.run(probe, capture_output=True, timeout=5)
                            self.assertEqual(result.returncode == 0, expected, result.stderr)
            finally:
                server.shutdown()
                thread.join()

    def test_full_mysql_preserves_formal_infra_application_and_runtime_selection(self):
        inherited = dict(os.environ, ADDP_DEPLOYMENT_SCOPE="full", ADDP_DEPLOYMENT_MODULES="",
                         ADDP_SUPERMAP_WORKFLOW_ENABLED="false", ADDP_OBSERVABILITY_LOGS_ENABLED="false",
                         REDIS_PASSWORD="fixture", INFRA_FALKORDB_PASSWORD="fixture", TZ="Asia/Tokyo",
                         ADDP_DATABASE_RUNTIME_PASSWORD="fixture", ADDP_MYSQL_SSLMODE="verify-full")
        models = {}
        endpoints = {"mysql": ("mysql", "3306", "runtime"), "oceanbase": ("odp", "2883", "runtime@tenant#cluster")}
        for provider in ("postgres", "mysql", "oceanbase"):
            host, port, user = endpoints.get(provider, ("", "", "runtime"))
            env = release.release_environment(dict(inherited, ADDP_INFRA_DATABASE_PROVIDER=provider,
                                                   ADDP_MYSQL_HOST=host, ADDP_MYSQL_PORT=port,
                                                   ADDP_DATABASE_RUNTIME_USER=user),
                                              "fixture", "registry.invalid", "linux/amd64")
            models[provider] = {project: release.compose_model(project, env) for project in release.COMPOSE_FILES}
        postgres, mysql = (models[provider] for provider in ("postgres", "mysql"))
        self.assertEqual(set(mysql["infra"]), set(postgres["infra"]) - {"postgres"})
        self.assertEqual(set(mysql["platform"]), set(postgres["platform"]))
        self.assertEqual(set(mysql["runtimes"]), set(postgres["runtimes"]))
        self.assertIn("spark-workflow-engine", mysql["runtimes"])
        self.assertIn("jupyter-launcher", mysql["runtimes"])
        expected = {name for name in postgres["platform"] if name.endswith(("-backend", "-worker"))}
        expected.remove("portal-backend")
        expected.add("gateway")
        self.assertEqual(len(expected), 26)
        for provider, (host, port, user) in endpoints.items():
            consumers = set()
            for name, definition in models[provider]["platform"].items():
                settings = definition.get("environment", {})
                if "ADDP_INFRA_DATABASE_PROVIDER" in settings:
                    self.assertEqual(settings.pop("ADDP_INFRA_DATABASE_PROVIDER"), provider, name)
                    self.assertEqual(settings.pop("ADDP_MYSQL_HOST"), host, name)
                    self.assertEqual(settings.pop("ADDP_MYSQL_PORT"), port, name)
                    self.assertEqual(settings.pop("ADDP_DATABASE_RUNTIME_USER"), user, name)
                    self.assertEqual(settings["ADDP_DATABASE_RUNTIME_PASSWORD"], "fixture", name)
                    self.assertEqual(settings["ADDP_MYSQL_SSLMODE"], "verify-full", name)
                    self.assertEqual(settings["TZ"], "Asia/Tokyo", name)
                    self.assertFalse(any(k.startswith(("ADDP_DATABASE_DEPLOY_", "ADDP_DATABASE_BOOTSTRAP_")) for k in settings))
                    consumers.add(name)
            self.assertEqual(consumers, expected, provider)
        self.assertEqual(models["oceanbase"], mysql)

    def test_full_cache_provider_changes_only_core_cache_and_tracks_overlay(self):
        self.assertEqual(release.selection({})["ADDP_INFRA_CACHE_PROVIDER"], "redis")
        with self.assertRaisesRegex(ValueError, "ADDP_INFRA_CACHE_PROVIDER"):
            release.selection({"ADDP_INFRA_CACHE_PROVIDER": "unknown"})
        inherited = dict(os.environ, ADDP_DEPLOYMENT_SCOPE="full", ADDP_DEPLOYMENT_MODULES="",
                         ADDP_INFRA_DATABASE_PROVIDER="mysql", ADDP_MYSQL_HOST="mysql", ADDP_MYSQL_PORT="3306",
                         ADDP_SUPERMAP_WORKFLOW_ENABLED="false", ADDP_OBSERVABILITY_LOGS_ENABLED="false",
                         REDIS_PASSWORD="fixture", INFRA_FALKORDB_PASSWORD="fixture")
        environments = {
            provider: release.release_environment(dict(inherited, ADDP_INFRA_CACHE_PROVIDER=provider),
                                                  "fixture", "registry.invalid", "linux/amd64")
            for provider in ("redis", "valkey")
        }
        models = {
            provider: {project: release.compose_model(project, env) for project in release.COMPOSE_FILES}
            for provider, env in environments.items()
        }
        original, alternate = models["redis"], models["valkey"]
        for provider, model in models.items():
            system = model["platform"]["system-backend"]["environment"]
            self.assertEqual(system.pop("ADDP_INFRA_CACHE_PROVIDER"), provider)
            self.assertFalse(any("ADDP_INFRA_CACHE_PROVIDER" in config.get("environment", {})
                                 for name, config in model["platform"].items() if name != "system-backend"))
        self.assertEqual(alternate["platform"], original["platform"])
        self.assertEqual(alternate["runtimes"], original["runtimes"])
        self.assertEqual({name: config for name, config in alternate["infra"].items() if name != "redis"},
                         {name: config for name, config in original["infra"].items() if name != "redis"})
        for provider, model in models.items():
            with self.subTest(provider=provider):
                item = model["infra"]["redis"]
                self.assertEqual(item["container_name"], "addp-redis")
                self.assertEqual(release.selection(environments[provider])["ADDP_INFRA_CACHE_PROVIDER"], provider)
                self.assertEqual([mount["source"] for mount in item["volumes"] if mount["target"] == "/data"],
                                 [provider + "_data"])
        self.assertEqual(alternate["infra"]["redis"]["ports"], original["infra"]["redis"]["ports"])
        self.assertEqual(alternate["infra"]["redis"]["networks"], original["infra"]["redis"]["networks"])
        self.assertEqual(alternate["infra"]["redis"]["image"],
                         "ghcr.io/valkey-io/valkey:8.1.9-alpine@sha256:4934d214fd7e091d4ee77b398945b3fd62c6dd0ac71d8b79e2e3cbad8364f3b1")
        self.assertIn("scripts/infra/valkey-platform.yml", release.input_fingerprints(environments["valkey"]))

    def test_full_elasticsearch_replaces_only_internal_search_and_scopes_runtime_credentials(self):
        inherited = dict(os.environ, ADDP_DEPLOYMENT_SCOPE="full", ADDP_DEPLOYMENT_MODULES="",
                         ADDP_SUPERMAP_WORKFLOW_ENABLED="false", ADDP_OBSERVABILITY_LOGS_ENABLED="false",
                         ADDP_MEILISEARCH_METRICS_ENABLED="false", ADDP_MYSQL_HOST="mysql", ADDP_MYSQL_PORT="3306",
                         REDIS_PASSWORD="fixture", INFRA_FALKORDB_PASSWORD="fixture",
                         MINIO_ROOT_USER="fixture", MINIO_ROOT_PASSWORD="fixture-password",
                         ADDP_ELASTICSEARCH_URL="http://elasticsearch:9200", MEILISEARCH_MASTER_KEY="meili-fixture-only")
        search_owners = {"manager": "MANAGER_SEARCH_CONTENT_INDEX", "catalog": "CATALOG_SEARCH_INDEX",
                         "asset": "ASSET_SEARCH_INDEX"}
        for owner, variable in search_owners.items():
            prefix = f"ADDP_ELASTICSEARCH_{owner.upper()}"
            inherited.update({variable: owner + "_fixture_index", prefix + "_USER": owner + "_fixture_user",
                              prefix + "_PASSWORD": owner + "_fixture_password"})
        for database in ("mysql", "postgres"):
            with self.subTest(database=database):
                environments = {
                    provider: release.release_environment(
                        dict(inherited, ADDP_INFRA_DATABASE_PROVIDER=database, ADDP_INFRA_SEARCH_PROVIDER=provider),
                        "fixture", "registry.invalid", "linux/amd64",
                    )
                    for provider in ("meilisearch", "elasticsearch")
                }
                models = {provider: {project: release.compose_model(project, env) for project in release.COMPOSE_FILES}
                          for provider, env in environments.items()}
                meili, elasticsearch = (models[provider] for provider in ("meilisearch", "elasticsearch"))
                self.assertEqual(set(elasticsearch["infra"]), set(meili["infra"]) - {"meilisearch"})
                self.assertEqual(elasticsearch["runtimes"], meili["runtimes"])
                self.assertEqual(set(elasticsearch["platform"]), set(meili["platform"]))
                for name, service in elasticsearch["platform"].items():
                    settings = service.get("environment", {})
                    for owner, variable in search_owners.items():
                        active = name == owner + "-backend"
                        prefix = f"ADDP_ELASTICSEARCH_{owner.upper()}"
                        for key in (prefix + "_USER", prefix + "_PASSWORD"):
                            self.assertEqual(settings.get(key), inherited[key] if active else None, (name, key))
                        if active:
                            self.assertEqual(settings[variable], inherited[variable])
                            self.assertEqual(settings["ADDP_ELASTICSEARCH_URL"], inherited["ADDP_ELASTICSEARCH_URL"])
                            self.assertFalse(settings["MEILISEARCH_URL"])
                            self.assertNotIn(inherited["MEILISEARCH_MASTER_KEY"], settings.values())

    def test_full_rustfs_release_replaces_minio_and_tracks_its_deployment_input(self):
        common_env = dict(os.environ, ADDP_DEPLOYMENT_SCOPE="full", ADDP_DEPLOYMENT_MODULES="",
                          ADDP_INFRA_DATABASE_PROVIDER="postgres", ADDP_SUPERMAP_WORKFLOW_ENABLED="false",
                          ADDP_OBSERVABILITY_LOGS_ENABLED="false", ADDP_OBSERVABILITY_TRACES_ENABLED="false",
                          REDIS_PASSWORD="fixture", INFRA_FALKORDB_PASSWORD="fixture",
                          MINIO_ROOT_USER="fixture", MINIO_ROOT_PASSWORD="fixture-password")
        env = {provider: release.release_environment(dict(common_env, ADDP_INFRA_OBJECTSTORE_PROVIDER=provider),
                                                      "fixture", "registry.invalid", "linux/amd64")
               for provider in ("minio", "rustfs")}
        models = {provider: release.compose_model("infra", provider_env) for provider, provider_env in env.items()}
        self.assertEqual(set(models["rustfs"]), set(models["minio"]) - {"minio"} | {"rustfs"})
        self.assertRegex(models["rustfs"]["rustfs"]["image"], r"^rustfs/rustfs:[^@]+@sha256:[0-9a-f]{64}$")
        overlay = "scripts/infra/rustfs-platform.yml"
        self.assertNotIn(overlay, release.input_fingerprints(env["minio"]))
        self.assertIn(overlay, release.input_fingerprints(env["rustfs"]))
        combined = dict(env["rustfs"], ADDP_INFRA_DATABASE_PROVIDER="mysql", ADDP_MYSQL_HOST="mysql", ADDP_MYSQL_PORT="3306",
                        ADDP_INFRA_OBJECTSTORE_BINDINGS="standard=standard-http-documents")
        self.assertEqual(set(release.compose_model("infra", combined)), set(models["rustfs"]) - {"postgres"})
        standard = release.compose_model("platform", combined)["standard-backend"]["environment"]
        self.assertEqual(standard["ADDP_INFRA_DATABASE_PROVIDER"], "mysql")
        self.assertEqual(standard["MINIO_ENDPOINT"], "rustfs:9000")
        self.assertEqual(standard["ADDP_INFRA_OBJECTSTORE_BINDINGS"], "standard=standard-http-documents")

    def test_scoped_database_modules_match_installer_and_runtime_services(self):
        base = {"console", "nginx", "gateway", "system-backend", "meta-backend", "meta-worker", "meta-frontend"}
        entry = (ROOT / "scripts/test/compose-mysql-platform-online.sh").read_text()
        selection = entry.split("export ADDP_DEPLOYMENT_SCOPE=", 1)[1].split("\nesac", 1)[0]
        all_modules = subprocess.check_output(
            ["bash", "-ec", 'export ADDP_DEPLOYMENT_SCOPE=' + selection + '\nesac\nprintf "%s" "$ADDP_DEPLOYMENT_MODULES"'],
            env=dict(os.environ, ADDP_MYSQL_ONLINE_SUITE="all-modules"), text=True,
        )
        for provider, modules in (("mysql", ""), ("mysql", "knowledge"), ("mysql", all_modules), ("oceanbase", all_modules), ("postgres", "system,workbench,orchestrator,monitor,standard,model,service,asset,portal,agent,copilot,catalog,graph,ontology,develop,quality,transfer")):
            with self.subTest(provider=provider, modules=modules), tempfile.TemporaryDirectory() as temporary:
                env = release.release_environment(dict(os.environ, ADDP_DEPLOYMENT_SCOPE="system-meta-gateway",
                    ADDP_DEPLOYMENT_NETWORK="test-net", ADDP_DEPLOYMENT_PROJECT="test-scoped", NGINX_PORT="8080",
                    ADDP_INFRA_DATABASE_PROVIDER=provider, ADDP_DEPLOYMENT_MODULES=modules,
                    ADDP_MYSQL_HOST="mysql", ADDP_MYSQL_PORT="3306", ADDP_DATABASE_RUNTIME_USER="platform_runtime",
                    ADDP_DATABASE_RUNTIME_PASSWORD="fixture", POSTGRES_HOST="unavailable.invalid", TZ="UTC"),
                    "fixture", "registry.invalid", "linux/amd64")
                model = release.compose_model("platform", env)
                expected = base | {f"{m}-{part}" for m in modules.split(",") if m for part in ("backend", "frontend")}
                expected.discard("copilot-frontend")
                expected.discard("knowledge-backend")
                expected.discard("onemap-backend")
                if "quality" in modules.split(","):
                    expected.add("quality-worker")
                if "transfer" in modules.split(","):
                    expected.update({"transfer-bounded-worker","transfer-continuous-worker"})
                if "security" in modules.split(","):
                    expected.add("security-worker")
                self.assertEqual(set(model), expected)
                if "knowledge" in modules.split(","):
                    frontend = model["knowledge-frontend"]
                    self.assertEqual(frontend["image"], "registry.invalid/addp-knowledge-frontend:fixture")
                    self.assertFalse(frontend.get("environment"))
                if modules == all_modules:
                    full_env = release.release_environment(dict(env, ADDP_DEPLOYMENT_SCOPE="full", ADDP_DEPLOYMENT_MODULES="",
                                                                 ADDP_INFRA_DATABASE_PROVIDER="postgres"),
                                                           "fixture", "registry.invalid", "linux/amd64")
                    self.assertEqual(set(model), set(release.compose_model("platform", full_env)))
                    schemas = subprocess.check_output(["bash", "-ec", """
source scripts/infra/platform-database.sh
collect_database_schema() { printf '%s\n' "$1"; }
printf 'system\ncommon\n'
addp_prepare_selected_databases collect_database_schema "$1"
""", "_", "\n".join(model)], cwd=ROOT, text=True).splitlines()
                    expected_schemas = (set(all_modules.split(",")) | {"common", "meta", "gateway"}) - {"knowledge", "onemap", "portal"}
                    self.assertCountEqual(schemas, expected_schemas)
                    installed_services = {"gateway" if schema == "gateway" else f"{schema}-backend"
                                          for schema in schemas if schema != "common"}
                    worker_services = {name for name in model if name.endswith("-worker")}
                    db_services = {name for name, service in model.items()
                                   if "ADDP_INFRA_DATABASE_PROVIDER" in service.get("environment", {})}
                    self.assertEqual(db_services, installed_services | worker_services)
                    for name in db_services:
                        runtime = model[name]["environment"]
                        self.assertEqual(runtime["ADDP_INFRA_DATABASE_PROVIDER"], provider, name)
                        self.assertEqual((runtime["ADDP_MYSQL_HOST"], runtime["ADDP_MYSQL_PORT"]), ("mysql", "3306"), name)
                        self.assertEqual(runtime["POSTGRES_HOST"], "unavailable.invalid", name)
                        self.assertFalse(any(key.startswith("ADDP_DATABASE_DEPLOY_") for key in runtime), name)
                for owner in {"orchestrator", "monitor", "standard", "model", "service", "asset", "agent", "copilot", "catalog", "graph", "ontology", "develop", "quality", "transfer"}.intersection(modules.split(",")):
                    runtime = model[f"{owner}-backend"]["environment"]
                    self.assertEqual(runtime["ADDP_INFRA_DATABASE_PROVIDER"], provider)
                    for key in ("ADDP_DATABASE_RUNTIME_USER", "ADDP_DATABASE_RUNTIME_PASSWORD", "ADDP_MYSQL_HOST", "ADDP_MYSQL_PORT"):
                        self.assertIn(key, runtime)
                    for key in ("POSTGRES_PASSWORD", "ADDP_DATABASE_DEPLOY_USER", "ADDP_DATABASE_DEPLOY_PASSWORD"):
                        self.assertNotIn(key, runtime)
                if "portal-backend" in model:
                    portal = model["portal-backend"]["environment"]
                    self.assertEqual(portal["ASSET_URL"], "http://asset-backend:8183")
                    self.assertFalse(any(key.startswith(("ADDP_DATABASE_", "POSTGRES_", "ADDP_MYSQL_")) for key in portal))
                override = Path(temporary) / "release.yml"
                release.write_override(override, {name: IMAGE_ID for name in model})
                env.pop("COMPOSE_PROFILES", None)
                self.assertEqual(set(release.compose_model("platform", env, override)), expected)
        for scope, modules in (("full", "workbench"), ("system-meta-gateway", "unknown")):
            with self.assertRaisesRegex(ValueError, "ADDP_DEPLOYMENT_MODULES"):
                release.selection({"ADDP_DEPLOYMENT_SCOPE": scope, "ADDP_DEPLOYMENT_MODULES": modules})

    def test_scoped_release_keeps_python_images_out_of_go_compilation(self):
        registry, version, platform = "registry.invalid", "fixture", "linux/amd64"
        env = dict(os.environ, ADDP_DEPLOYMENT_SCOPE="system-meta-gateway", ADDP_DEPLOYMENT_NETWORK="fixture-net",
                   ADDP_DEPLOYMENT_PROJECT="fixture", ADDP_INFRA_DATABASE_PROVIDER="mysql", NGINX_PORT="18080",
                   ADDP_DEPLOYMENT_MODULES="agent,copilot,quality,security")
        platform_model = release.compose_model("platform", release.release_environment(env, version, registry, platform))
        output = release.output

        def output_for_fixture(arguments, env=None):
            if arguments == ["git", "rev-parse", "HEAD"]:
                return "b" * 40
            return output(arguments, env)

        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, env), \
                patch.object(release, "ROOT", Path(directory)), patch.object(release, "native_platform", return_value=platform), \
                patch.object(release, "subprocess", wraps=subprocess) as process, \
                patch.object(release, "output", side_effect=output_for_fixture), \
                patch.object(release, "compose_model", side_effect=lambda project, *_: platform_model if project == "platform" else {}), \
                patch.object(release, "execute", side_effect=[None, RuntimeError("image build reached")]) as execute:
            (Path(directory) / "scripts").symlink_to(ROOT / "scripts", target_is_directory=True)
            process.run.return_value = subprocess.CompletedProcess(["git", "diff", "--quiet", "HEAD"], 0)
            with self.assertRaisesRegex(RuntimeError, "image build reached"):
                release.prepare(version, registry)
        compile_command, image_command = [call.args[0] for call in execute.call_args_list]
        compile_services = compile_command[-1].removeprefix("BUILD_ARGS=--services ").split(",")
        image_args = shlex.split(image_command[-1].removeprefix("IMAGE_BUILD_ARGS="))
        image_services = image_args[image_args.index("--services") + 1].split(",")
        self.assertTrue({"quality-worker", "security-worker"} <= set(compile_services))
        self.assertFalse({"agent-backend", "copilot-backend"} & set(compile_services))
        self.assertCountEqual(image_services, platform_model)

    def test_amd64_release_explicitly_excludes_supermap(self):
        model, _ = self.runtime_model("false")
        self.assertNotIn("supermap-workflow-engine", model)
        self.assertIn("geopython-workflow-engine", model)
        self.assertTrue(all(service.get("platform", "linux/amd64") == "linux/amd64" for service in model.values()))

    def test_supermap_selection_is_strict_boolean(self):
        for value in ("auto", "TRUE", ""):
            with self.subTest(value=value), self.assertRaisesRegex(ValueError, "true or false"):
                release.selection({"ADDP_SUPERMAP_WORKFLOW_ENABLED": value})

    def test_runtime_override_freezes_selected_profiles_for_standard_startup(self):
        for enabled in ("true", "false"):
            with self.subTest(enabled=enabled), tempfile.TemporaryDirectory() as temporary:
                model, env = self.runtime_model(enabled, "linux/arm64")
                override = Path(temporary) / "runtimes-images.yml"
                release.write_override(override, {name: IMAGE_ID for name in model})
                # Startup's shared environment selects observability profiles only.
                env.pop("COMPOSE_PROFILES", None)
                actual = release.compose_model("runtimes", env, override)
                self.assertEqual(set(actual), set(model))
                self.assertEqual("supermap-workflow-engine" in actual, enabled == "true")
                self.assertTrue(all(service["image"] == IMAGE_ID for service in actual.values()))

    def test_selected_arm64_supermap_is_rejected_before_amd64_build(self):
        model, _ = self.runtime_model("true")
        with patch.object(release, "native_platform", return_value="linux/amd64"), \
             patch.object(release, "subprocess") as process, \
             patch.object(release, "output", return_value="b" * 40), \
             patch.object(release, "compose_model", side_effect=lambda project, *_: model if project == "runtimes" else {}), \
             patch.object(release, "execute") as execute:
            process.run.return_value.returncode = 0
            with self.assertRaisesRegex(ValueError, "Selected service platform differs.*supermap-workflow-engine"):
                release.prepare("fixture", "registry.invalid")
            execute.assert_not_called()


class RuntimeHealthSelectionTest(unittest.TestCase):
    def run_health(self, enabled, missing_override=False, infra_service="fixture", state="healthy", exit_code=0):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            script = root / "scripts/prod/health-check.sh"
            script.parent.mkdir(parents=True)
            shutil.copyfile(ROOT / "scripts/prod/health-check.sh", script)
            infra = root / "scripts/infra"
            infra.mkdir()
            shutil.copyfile(ROOT / "scripts/infra/platform-objectstore.sh", infra / "platform-objectstore.sh")
            for project, filename in release.COMPOSE_FILES.items():
                name = infra_service if project == "infra" else "fixture"
                services = f"  {name}:\n    image: registry:2\n"
                if project == "runtimes":
                    services += "  supermap-workflow-engine:\n    image: registry:2\n    profiles: [supermap-workflow]\n"
                (root / filename).write_text("services:\n" + services)
            override = root / "dist/compose-release/runtimes-images.yml"
            override.parent.mkdir(parents=True)
            for project in ("infra", "platform"):
                name = infra_service if project == "infra" else "fixture"
                release.write_override(override.parent / f"{project}-images.yml", {name: IMAGE_ID})
            if not missing_override:
                selected = {"fixture": IMAGE_ID}
                if enabled:
                    selected["supermap-workflow-engine"] = IMAGE_ID
                release.write_override(override, selected)
            tools = root / "tools"
            tools.mkdir()
            docker = tools / "docker"
            docker.write_text("#!/bin/sh\n"
                              "case \" $* \" in\n"
                              "  *' config '*) exec " + shlex.quote(shutil.which("docker")) + " \"$@\" ;;\n"
                              "  *' ps '*) for service do :; done; echo \"$service\" ;;\n"
                              "  *' port '*) echo 127.0.0.1:28080 ;;\n"
                              "  *' inspect '*) for service do :; done;\n"
                              "    if [ \"$service\" != \"$TEST_INFRA_SERVICE\" ]; then echo healthy;\n"
                              "    elif [ \"$3\" = '{{.State.ExitCode}}' ]; then echo \"$TEST_EXIT_CODE\";\n"
                              "    else echo \"$TEST_STATE\"; fi ;;\n"
                              "  *) exit 90 ;;\nesac\n")
            docker.chmod(0o700)
            curl = tools / "curl"
            curl.write_text("#!/bin/sh\nexit 0\n")
            curl.chmod(0o700)
            env = dict(os.environ, PATH=str(tools) + os.pathsep + os.environ["PATH"])
            env.update(TEST_INFRA_SERVICE=infra_service, TEST_STATE=state, TEST_EXIT_CODE=str(exit_code))
            env.pop("COMPOSE_PROFILES", None)
            return subprocess.run(["bash", str(script)], env=env, capture_output=True, text=True)

    def test_only_completed_infra_initializers_pass_health(self):
        for service, state, code, expected in (
            ("runtime-log-store-init", "exited", 0, 0),
            ("trace-store-init", "exited", 0, 0),
            ("redpanda-init", "exited", 0, 0),
            ("runtime-log-store-init", "exited", 1, 1),
            ("runtime-log-store-init", "running", 0, 1),
            ("loki", "exited", 0, 1),
        ):
            with self.subTest(service=service, state=state, code=code):
                result = self.run_health(False, infra_service=service, state=state, exit_code=code)
                self.assertEqual(result.returncode, expected, result.stdout + result.stderr)
                self.assertIn(("✓ " if expected == 0 else "✗ ") + service + ":", result.stdout)

    def test_selected_supermap_is_checked_without_startup_profile_environment(self):
        result = self.run_health(True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("✓ supermap-workflow-engine: healthy", result.stdout)

    def test_unselected_supermap_is_not_required_for_health(self):
        result = self.run_health(False)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("supermap-workflow-engine", result.stdout)

    def test_missing_frozen_runtime_selection_fails_health(self):
        result = self.run_health(False, missing_override=True)
        self.assertNotEqual(result.returncode, 0)


class OntologyPackageCoverageTest(unittest.TestCase):
    def setUp(self):
        self.registration = release.load_module("ontology_release_registration", "scripts/ci/select-image-services.py")
        self.registrations = self.registration.registered_services(ROOT)
        env = release.release_environment(os.environ, "fixture", "registry.invalid", "linux/arm64")
        # Resolve the real Compose definition, rather than inventing a service fixture.
        self.frontend = release.compose_model("platform", env)["ontology-frontend"]
        self.temporary = tempfile.TemporaryDirectory()
        self.root = Path(self.temporary.name)

    def tearDown(self):
        self.temporary.cleanup()

    def prepare(self, registrations):
        models = {"infra": {}, "platform": {"ontology-frontend": self.frontend}, "runtimes": {}}
        reference = "registry.invalid/addp-ontology-frontend@sha256:" + "a" * 64
        with patch.object(release, "ROOT", self.root), \
             patch.object(release, "native_platform", return_value="linux/arm64"), \
             patch.object(release, "subprocess") as process, \
             patch.object(release, "output", return_value="b" * 40), \
             patch.object(release, "load_module", return_value=self.registration), \
             patch.object(self.registration, "registered_services", return_value=registrations), \
             patch.object(release, "compose_model", side_effect=lambda project, *_: models[project]), \
             patch.object(release, "execute") as execute, \
             patch.object(release, "publish_image", return_value=reference), \
             patch.object(release, "inspect_image", return_value={"Id": IMAGE_ID}), \
             patch.object(release, "prepare_metric_sources", return_value={}), \
             patch.object(release, "input_fingerprints", return_value={}), \
             patch.object(release, "verify"):
            process.run.return_value.returncode = 0
            release.prepare("fixture", "registry.invalid")
            return json.loads((self.root / "dist/compose-release/manifest.json").read_text()), execute.call_args_list

    def test_real_ontology_registration_reaches_manifest_and_offline_export(self):
        manifest, commands = self.prepare(self.registrations)
        reference = manifest["projects"]["platform"]["ontology-frontend"]
        self.assertEqual(manifest["image_ids"][reference], IMAGE_ID)
        self.assertIn("--services ontology-frontend", commands[1].args[0][-1])
        self.assertIn(IMAGE_ID, (self.root / "dist/compose-release/platform-images.yml").read_text())

        # Exercise the actual exporter without a Docker daemon or real image archives.
        source = (ROOT / "scripts/build/package.sh").read_text()
        exporter = source[source.index("export_images() {"):source.index("# Function: Create load-images.sh")]
        executable = self.root / "bin/docker"
        executable.parent.mkdir()
        executable.write_text("#!/usr/bin/env python3\nimport json,os,sys\nfrom pathlib import Path\n"
                              "Path(os.environ['EXPORT_TRACE']).write_text(json.dumps(sys.argv[1:]))\n"
                              "Path(sys.argv[sys.argv.index('-o')+1]).write_bytes(b'image archive fixture')\n")
        executable.chmod(0o755)
        trace = self.root / "export.json"
        subprocess.run(["bash", "-ec", exporter + "\nexport_images\n"],
                       env=dict(os.environ, OUTPUT_DIR=str(self.root), EXPORT_TRACE=str(trace),
                                PATH=str(executable.parent) + os.pathsep + os.environ["PATH"]),
                       capture_output=True, text=True, check=True)
        images = self.root / "images"
        self.assertEqual(json.loads(trace.read_text()), ["save", "-o", str(images / "release.tar.partial"), IMAGE_ID])
        self.assertEqual((images / "references.txt").read_text().splitlines(), [IMAGE_ID])
        self.assertTrue((images / "release.tar").is_file())
        self.assertFalse((images / "release.tar.partial").exists())

    def test_missing_ontology_build_registration_rejects_release_preparation(self):
        registrations = [(name, directory) for name, directory in self.registrations if name != "ontology-frontend"]
        with self.assertRaisesRegex(ValueError, "Product image is not registered: ontology-frontend"):
            self.prepare(registrations)
        self.assertFalse((self.root / "dist/compose-release/manifest.json").exists())


class SuperMapServingComposeTest(unittest.TestCase):
    def test_local_publisher_is_opt_in_and_reuses_scoped_inputs_and_options(self):
        env = {**os.environ, "ISERVER_LICENSE_FILE": "/licenses/vendor.lic12",
               "ISERVER_NFS_ROOT": "/managed", "ISERVER_DATA_SUBDIR": "maps/survey",
               "ISERVER_PORT": "18091", "ISERVER_OPTIONS_VOLUME": "existing-iserver-options"}
        command = ["docker", "compose", "--env-file", ".env.example", "-f", "docker-compose.runtimes.yml"]

        def resolve(*args):
            result = subprocess.run([*command, *args, "config", "--format", "json"],
                                    cwd=ROOT, env=env, check=True, text=True, capture_output=True)
            return json.loads(result.stdout)

        self.assertNotIn("supermap-iserver", resolve("--profile", "supermap-workflow")["services"])
        runtime = resolve("--profile", "supermap-iserver")
        self.assertNotIn("ports", runtime["services"]["supermap-iserver"])
        local = resolve("-f", "scripts/dev/docker-compose.iserver.yml", "--profile", "supermap-iserver")
        self.assertEqual(local["name"], "addp-runtimes")
        self.assertEqual(local["volumes"]["iserver-options"], {"external": True, "name": "existing-iserver-options"})
        engine = local["services"]["supermap-iserver"]
        self.assertRegex(engine["image"], r"@sha256:[0-9a-f]{64}$")
        self.assertFalse(engine.get("privileged"))
        self.assertEqual([(p["host_ip"], p["published"], p["target"]) for p in engine["ports"]],
                         [("127.0.0.1", "18091", 8090)])
        mounts = {v["target"]: v for v in engine["volumes"]}
        self.assertEqual(mounts["/opt/iserverOPTs"]["type"], "volume")
        self.assertEqual(mounts["/opt/iserverOPTs"]["source"], "iserver-options")
        self.assertEqual({path: v["source"] for path, v in mounts.items() if v["type"] == "bind"},
                         {"/opt/SuperMap/License/addp.lic12": "/licenses/vendor.lic12",
                          "/mnt/addp-business-nfs/maps/survey": "/managed/maps/survey"})
        for v in mounts.values():
            if v["type"] == "bind":
                self.assertTrue(v["read_only"])
                self.assertFalse(v["bind"].get("create_host_path", False))


class GeoServerServingComposeTest(unittest.TestCase):
    def resolve(self, *args):
        command = ["docker", "compose", "--env-file", ".env.example", "-f", "docker-compose.runtimes.yml"]
        env = {**os.environ, "GEOSERVER_ADMIN_PASSWORD_FILE": "/secrets/geoserver-admin", "GEOSERVER_PORT": "18092"}
        result = subprocess.run([*command, *args, "config", "--format", "json"],
                                cwd=ROOT, env=env, check=True, text=True, capture_output=True)
        return json.loads(result.stdout)

    def test_local_geoserver_is_opt_in_with_persistent_data_and_loopback_port(self):
        self.assertNotIn("geoserver", self.resolve("--profile", "supermap-iserver")["services"])
        base = self.resolve("--profile", "geoserver")
        self.assertNotIn("ports", base["services"]["geoserver"])
        local = self.resolve("-f", "scripts/dev/docker-compose.geoserver.yml", "--profile", "geoserver")
        self.assertEqual(local["name"], "addp-runtimes")
        engine = local["services"]["geoserver"]
        self.assertRegex(engine["image"], r"^docker\.osgeo\.org/geoserver:.+@sha256:[0-9a-f]{64}$")
        self.assertFalse(engine.get("privileged"))
        self.assertEqual([(p["host_ip"], p["published"], p["target"]) for p in engine["ports"]],
                         [("127.0.0.1", "18092", 8080)])
        mounts = {v["target"]: v for v in engine["volumes"]}
        self.assertEqual(mounts["/opt/geoserver_data"]["source"], "geoserver-data")
        secret = mounts["/run/secrets/geoserver-admin-password"]
        self.assertEqual(secret["source"], "/secrets/geoserver-admin")
        self.assertTrue(secret["read_only"])
        self.assertFalse(secret["bind"].get("create_host_path", False))

    def test_geoserver_passes_admin_secret_only_to_bootstrap(self):
        engine = self.resolve("--profile", "geoserver")["services"]["geoserver"]
        self.assertNotIn("GEOSERVER_ADMIN_PASSWORD_FILE", engine["environment"])
        shell, flags, entrypoint = engine["entrypoint"]
        with tempfile.TemporaryDirectory() as directory:
            data_dir = Path(directory)
            password_file = data_dir / "admin-password"
            startup = data_dir / "startup.sh"
            startup.write_text('printf "%s\\n" "${GEOSERVER_ADMIN_PASSWORD_FILE:-preserved}"\n')
            # Compose can escape dollars in config output so it can be parsed again.
            command = [shell, flags, entrypoint.replace("$$", "$")
                       .replace("/opt/startup.sh", shlex.quote(str(startup)))
                       .replace("/run/secrets/geoserver-admin-password", shlex.quote(str(password_file)))]
            env = {**os.environ, "GEOSERVER_DATA_DIR": str(data_dir)}
            env.pop("GEOSERVER_ADMIN_PASSWORD_FILE", None)

            password_file.write_text("\n")
            no_password = subprocess.run(command, env=env, text=True, capture_output=True)
            self.assertEqual(no_password.returncode, 1)
            self.assertIn("requires a non-empty admin password file", no_password.stderr)
            self.assertEqual(no_password.stdout, "")

            password_file.write_text("bootstrap-fixture\n")
            bootstrap = subprocess.run(command, env=env, text=True, capture_output=True, check=True)
            self.assertEqual(bootstrap.stdout.strip(), str(password_file))

            (data_dir / "security").mkdir()
            restart = subprocess.run(command, env=env, text=True, capture_output=True, check=True)
            self.assertEqual(restart.stdout.strip(), "preserved")


class MapServerServingComposeTest(unittest.TestCase):
    def test_opt_in_runtime_and_service_share_directory_with_distinct_access(self):
        env = dict(os.environ, ADDP_SUPERMAP_WORKFLOW_ENABLED="false",
                   ADDP_MAPSERVER_MAPS_DIR="/maps", ADDP_MAPSERVER_TOKEN_FILE="/secrets/token",
                   ADDP_MAPSERVER_PGPASS_FILE="/secrets/pgpass", ADDP_MAPSERVER_PORT="18093")
        default = release.release_environment(dict(env, ADDP_MAPSERVER_ENABLED="false"), "test", "registry.test", "linux/amd64")
        self.assertNotIn("mapserver", release.compose_model("runtimes", default))
        self.assertNotIn("scripts/prod/mapserver-platform.yml", release.input_fingerprints(default))
        enabled = release.release_environment(dict(env, ADDP_MAPSERVER_ENABLED="true"), "test", "registry.test", "linux/amd64")
        self.assertIn("scripts/prod/mapserver-platform.yml", release.input_fingerprints(enabled))
        runtime = release.compose_model("runtimes", enabled)["mapserver"]
        service = release.compose_model("platform", enabled)["service-backend"]
        self.assertNotIn("ports", runtime)
        self.assertNotIn("depends_on", runtime)
        self.assertIn("/run/addp-mapserver", runtime["tmpfs"])
        self.assertEqual(service["environment"]["ADDP_MAPSERVER_MAPS_DIR"], "/var/lib/addp/mapserver")
        runtime_mounts = {mount["target"]: mount for mount in runtime["volumes"]}
        service_mounts = {mount["target"]: mount for mount in service["volumes"]}
        map_directory = "/var/lib/addp/mapserver"
        runtime_sources = {map_directory: "/maps", "/run/secrets/mapserver-token": "/secrets/token",
                           "/run/secrets/mapserver-pgpass": "/secrets/pgpass"}
        for filename, service_name, mounts, sources, read_only in (
            ("docker-compose.runtimes.yml", "mapserver", runtime_mounts, runtime_sources, True),
            ("scripts/prod/mapserver-platform.yml", "service-backend", service_mounts, {map_directory: "/maps"}, False),
        ):
            # Compose 2.38 omits false in the rendered bind model. Verify the
            # explicit opt-out in each corresponding source mount as well.
            service_block = re.search(rf"(?m)^  {service_name}:\n(?:^    [^\n]*\n|^\n)*", (ROOT / filename).read_text())
            self.assertIsNotNone(service_block, f"{filename}: missing {service_name}")
            declarations = re.split(r"(?m)^      - ", service_block.group())
            for target, source in sources.items():
                with self.subTest(service=service_name, target=target):
                    mount = mounts[target]
                    self.assertEqual(mount["type"], "bind")
                    self.assertEqual(mount["source"], source)
                    self.assertIs(mount.get("read_only", False), read_only)
                    self.assertIs(mount["bind"].get("create_host_path", False), False)
                    declaration = next((block for block in declarations if f"\n        target: {target}\n" in block), "")
                    self.assertRegex(declaration, r"(?m)^        bind:(?: \{create_host_path: false\}|\n          create_host_path: false)$")
        local = json.loads(subprocess.check_output([
            "docker", "compose", "--env-file", ".env.example", "-f", "docker-compose.runtimes.yml",
            "-f", "scripts/dev/docker-compose.mapserver.yml", "--profile", "mapserver", "config", "--format", "json",
        ], cwd=ROOT, env=enabled, text=True))
        ports = local["services"]["mapserver"]["ports"]
        self.assertEqual([(port["host_ip"], port["published"], port["target"]) for port in ports], [("127.0.0.1", "18093", 8080)])


class ProductionServiceAddressTest(unittest.TestCase):
    def test_shutdown_budget_for_bounded_workers(self):
        result = subprocess.run([
            "docker", "compose", "--env-file", ".env.example", "-f", "docker-compose.yml",
            "--profile", "*", "config", "--format", "json",
        ], cwd=ROOT, capture_output=True, text=True, check=True)
        services = json.loads(result.stdout)["services"]
        for name in ("meta-worker", "quality-worker", "transfer-bounded-worker", "security-worker"):
            with self.subTest(service=name):
                self.assertEqual(services[name]["stop_grace_period"], "30s")
        self.assertEqual(services["transfer-continuous-worker"]["stop_grace_period"], "10s")

    def test_protection_consumers_use_the_internal_security_address(self):
        result = subprocess.run([
            "docker", "compose", "--env-file", ".env.example", "-f", "docker-compose.yml",
            "--profile", "*", "config", "--format", "json",
        ], cwd=ROOT, capture_output=True, text=True, check=True)
        services = json.loads(result.stdout)["services"]
        for name in (
            "manager-backend", "transfer-backend", "transfer-bounded-worker", "transfer-continuous-worker",
            "develop-backend", "service-backend", "graph-backend",
        ):
            with self.subTest(service=name):
                self.assertEqual(services[name]["environment"].get("SECURITY_URL"),
                                 "http://security-backend:8194")

    def test_meta_processes_resolve_transfer_receipts_via_compose_service(self):
        result = subprocess.run([
            "docker", "compose", "--env-file", ".env.example", "-f", "docker-compose.yml",
            "config", "--format", "json",
        ], cwd=ROOT, capture_output=True, text=True, check=True)
        services = json.loads(result.stdout)["services"]
        for name in ("meta-backend", "meta-worker"):
            with self.subTest(service=name):
                self.assertEqual(services[name]["environment"].get("TRANSFER_URL"),
                                 "http://transfer-backend:8083")


class ProductionMetricImageTest(unittest.TestCase):
    def test_source_consumes_frozen_image_from_builder_and_never_builds(self):
        module = release.load_module("production_metric_image_test", "scripts/utils/metrics-source.py")
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            (root / "input.go").write_text("package fixture")
            digest = hashlib.sha256(b"input.go\0package fixture").hexdigest()
            manifest = root / "manifest.json"
            manifest.write_text(json.dumps({"build_root": "/builder/source", "sources": {
                "addp-redis-metrics:" + digest: REFERENCE}, "image_ids": {REFERENCE: IMAGE_ID}}))
            docker = Mock()
            source = module.Source(docker, "infra", root, root, "redis", "fixture")
            image = "sha256:" + "c" * 64
            fact = {"Id": image, "RepoDigests": [], "Config": {"Labels": {source.owner: "/builder/source"}}}
            docker.run.return_value = json.dumps([fact])
            with patch.dict(os.environ, {"ADDP_RELEASE_MANIFEST": str(manifest)}):
                self.assertEqual(source.build(["input.go"]), image)
            self.assertTrue(all(call.args[0][0] == "image" for call in docker.run.call_args_list))
            self.assertEqual(source.root, root)

    def test_unpublished_source_is_rejected_before_build(self):
        module = release.load_module("unpublished_metric_image_test", "scripts/utils/metrics-source.py")
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            (root / "input.go").write_text("package fixture")
            manifest = root / "manifest.json"
            manifest.write_text(json.dumps({"sources": {}}))
            docker = Mock()
            source = module.Source(docker, "infra", root, root, "redis", "fixture")
            with patch.dict(os.environ, {"ADDP_RELEASE_MANIFEST": str(manifest)}), \
                 self.assertRaisesRegex(ValueError, "missing from the prepared"):
                source.build(["input.go"])
            docker.run.assert_not_called()


if __name__ == "__main__":
    unittest.main()
