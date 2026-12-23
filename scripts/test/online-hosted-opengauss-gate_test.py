import json
import os
import signal
import shutil
import subprocess
import tempfile
import textwrap
import unittest
from pathlib import Path


SCRIPT = Path(__file__).with_name("online-hosted-opengauss-gate.sh")
POSTGRES_DOCKERFILE = SCRIPT.parents[1] / "infra/Dockerfile.postgres"


class OnlineHostedOpenGaussGateTest(unittest.TestCase):
    def create_workspace(self) -> None:
        self.temporary = tempfile.TemporaryDirectory(
            prefix="addp-online-hosted-opengauss-"
        )
        self.root = Path(self.temporary.name).resolve()
        self.repository = self.root / "repository"
        self.bin = self.root / "bin"
        self.artifacts = self.root / "artifacts"
        self.secrets = self.root / "addp-online-secret-test"
        self.trace = self.root / "trace.log"
        self.background_pids = self.root / "background-pids"

    def setUp(self) -> None:
        self.create_workspace()
        (self.repository / "scripts/test").mkdir(parents=True)
        shutil.copy2(SCRIPT.with_name("online_browser.py"), self.repository / "scripts/test")
        (self.repository / "scripts/lib").mkdir(parents=True)
        (self.repository / "scripts/infra").mkdir(parents=True)
        self.bin.mkdir()
        (self.repository / ".gitignore").write_text(".dev-bins/\nvenv/\n__pycache__/\n")
        shutil.copy2(SCRIPT, self.repository / "scripts/test/online-hosted-opengauss-gate.sh")
        shutil.copy2(SCRIPT.with_name("hosted-platform-database.sh"), self.repository / "scripts/test/hosted-platform-database.sh")
        shutil.copy2(
            SCRIPT.parents[1] / "lib/opengauss-official-media.sh",
            self.repository / "scripts/lib/opengauss-official-media.sh",
        )
        shutil.copy2(
            SCRIPT.parents[1] / "infra/Dockerfile.postgres",
            self.repository / "scripts/infra/Dockerfile.postgres",
        )
        (self.repository / "scripts/utils").mkdir(parents=True)
        shutil.copy2(SCRIPT.parents[1] / "utils/hosted-online.sh", self.repository / "scripts/utils/hosted-online.sh")
        shutil.copy2(SCRIPT.parents[1] / "utils/hosted-product-runtime.sh", self.repository / "scripts/utils/hosted-product-runtime.sh")
        shutil.copy2(SCRIPT.parents[1] / "utils/observability-env.sh", self.repository / "scripts/utils/observability-env.sh")
        shutil.copy2(SCRIPT.parents[1] / "infra/platform-database.sh", self.repository / "scripts/infra/platform-database.sh")
        self._executable(
            "uname",
            """
            #!/usr/bin/env bash
            if [ "${1:-}" = "-s" ]; then
              printf '%s\n' "${ADDP_TEST_UNAME_S:-Linux}"
            else
              printf '%s\n' "${ADDP_TEST_UNAME_M:-x86_64}"
            fi
            """,
        )
        self._executable(
            "docker",
            """
            #!/usr/bin/env bash
            if [ "$1 $2" = "exec -i" ] && [ "${ADDP_TEST_RECORD_NAMESPACES:-0}" = 1 ]; then
              if [ "${@: -2:1}" = _ ]; then
                echo "namespace:${!#}" >> "$ADDP_TEST_GATE_TRACE"
              fi
              cat >/dev/null
              exit 0
            fi
            if [ "$1 $2" = "compose version" ]; then
              exit 0
            fi
            if [ "$1 $2" = "container inspect" ]; then
              exit 1
            fi
            if [ "$1 $2" = "image inspect" ]; then
              [ "${ADDP_TEST_PREEXIST_IMAGE:-0}" = "1" ]
              exit
            fi
            exit 0
            """,
        )
        subprocess.run(["git", "init", "-q"], cwd=self.repository, check=True)
        # This disposable repository is removed synchronously by tearDown.
        # Detached maintenance must not write into it after a commit returns.
        for key, value in (("maintenance.auto", "false"), ("gc.auto", "0")):
            subprocess.run(
                ["git", "config", "--local", key, value],
                cwd=self.repository,
                check=True,
            )
        subprocess.run(
            ["git", "config", "user.email", "online@example.invalid"],
            cwd=self.repository,
            check=True,
        )
        subprocess.run(
            ["git", "config", "user.name", "Online Gate Test"],
            cwd=self.repository,
            check=True,
        )
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        subprocess.run(
            ["git", "commit", "-qm", "fixture"], cwd=self.repository, check=True
        )

    def tearDown(self) -> None:
        if self.background_pids.exists():
            for value in self.background_pids.read_text(
                encoding="utf-8"
            ).splitlines():
                try:
                    os.kill(int(value), signal.SIGTERM)
                except (ProcessLookupError, ValueError):
                    pass
        self.temporary.cleanup()

    def fail_install(self, fail):
        marker = self.bin / "fail-install"
        if fail:
            marker.touch()
        else:
            marker.unlink(missing_ok=True)

    def _executable(self, name: str, content: str) -> None:
        path = self.bin / name
        if name == "npm":
            # npm sees no harness controls. Keep its trace and failure marker local.
            content = content.replace('$ADDP_TEST_GATE_TRACE', str(self.trace))
        path.write_text(textwrap.dedent(content).lstrip(), encoding="utf-8")
        path.chmod(0o755)

    def test_fixture_commits_leave_no_background_git_writer(self) -> None:
        trace = self.root / "git-processes.jsonl"
        subprocess.run(
            ["git", "commit", "--allow-empty", "-qm", "lifecycle probe"],
            cwd=self.repository,
            env=dict(os.environ, GIT_TRACE2_EVENT=str(trace)),
            check=True,
        )
        events = [json.loads(line) for line in trace.read_text().splitlines()]
        writers = [
            event["argv"]
            for event in events
            if event.get("event") == "child_start"
            and any(argument in ("maintenance", "gc") for argument in event.get("argv", []))
        ]
        self.assertEqual(writers, [], "temporary repositories must have no unowned Git maintenance writer")

    def run_check(self, **overrides: str) -> subprocess.CompletedProcess[str]:
        environment = dict(os.environ)
        environment.update(
            {
                "PATH": f"{self.bin}:{environment['PATH']}",
                "GITHUB_ACTIONS": "true",
                "RUNNER_OS": "Linux",
                "RUNNER_TEMP": str(self.root),
                "ADDP_ONLINE_HOST": "1",
                "ADDP_ONLINE_HOSTED": "1",
                "ONLINE_SUITE_INPUT": "opengauss-consumer-flow",
                "ADDP_ONLINE_ARTIFACT_DIR": str(self.artifacts),
                "ADDP_ONLINE_SECRET_DIR": str(self.secrets),
            }
        )
        environment.update(overrides)
        return subprocess.run(
            ["bash", "scripts/test/online-hosted-opengauss-gate.sh", "--check-only"],
            cwd=self.repository,
            env=environment,
            capture_output=True,
            text=True,
        )

    def _write_repository_script(self, relative_path: str, content: str) -> None:
        path = self.repository / relative_path
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(textwrap.dedent(content).lstrip(), encoding="utf-8")
        path.chmod(0o755)

    def prepare_run_fixture(self) -> None:
        (self.repository / ".env.example").write_text("\n", encoding="utf-8")
        (self.repository / "system/backend").mkdir(parents=True)
        self._write_repository_script(
            "scripts/infra/up.sh",
            """
            #!/usr/bin/env bash
            echo infra-up >> "$ADDP_TEST_GATE_TRACE"
            """,
        )
        self._write_repository_script(
            "scripts/infra/down.sh",
            """
            #!/usr/bin/env bash
            echo infra-down >> "$ADDP_TEST_GATE_TRACE"
            """,
        )
        self._write_repository_script(
            "business/scripts/online-opengauss-consumer-fixture.sh",
            """
            #!/usr/bin/env bash
            echo "fixture:$1" >> "$ADDP_TEST_GATE_TRACE"
            if [ "$1" = start ]; then
              printf '{}\n' > "$ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE"
            fi
            """,
        )
        self._write_repository_script("scripts/infra/ports.sh", """
            addp_infra_verify_container() { [ "$1:$2" = postgres:addp-postgres ] && [ "${ADDP_TEST_FOREIGN_DATABASE:-0}" = 0 ]; }
            addp_infra_mapped_port() { [ "$1:$2" = addp-postgres:5432 ] && echo 25432; }
            addp_infra_read_actual_ports() {
              [ "${ADDP_INFRA_PORT_SCOPE:-}" = core ] || return 1
              export POSTGRES_PORT=25432 MEILISEARCH_URL=http://127.0.0.1:27700
            }
        """)
        self._write_repository_script("scripts/dev/lifecycle-lock.sh", """
            addp_prepare_python_backend() {
                mkdir -p "$1/$2/backend/venv/bin"
                cat > "$1/$2/backend/venv/bin/python" <<'INSTALLER'
            #!/usr/bin/env bash
            set -eu
            test "$ADDP_DATABASE_DEPLOY_USER" = platform_deploy
            test "$1 $2" = "-m prepare_database"
            owner=$(basename "$(dirname "$PWD")")
            echo "install:$owner:prepare_database" >> "$ADDP_TEST_GATE_TRACE"
            INSTALLER
                chmod +x "$1/$2/backend/venv/bin/python"
            }
        """)
        self._write_repository_script("scripts/test/fixture-database-installer.sh", """
            #!/usr/bin/env bash
            set -eu
            [ "$POSTGRES_DB:$POSTGRES_PORT" = addp_online:25432 ]
            [ "$ADDP_DATABASE_DEPLOY_USER:$ADDP_DATABASE_RUNTIME_USER" = platform_deploy:platform_runtime ]
            [ -n "$ADDP_DATABASE_DEPLOY_PASSWORD" ] && [ -n "$ADDP_DATABASE_RUNTIME_PASSWORD" ]
            [ "$ADDP_DATABASE_DEPLOY_PASSWORD" != "$ADDP_DATABASE_RUNTIME_PASSWORD" ]
            echo "install:${0##*/}:$*" >> "$ADDP_TEST_GATE_TRACE"
            [ "${ADDP_TEST_INSTALL_FAIL:-}" != "$*" ]
        """)
        self._write_repository_script("scripts/dev/build-identity.sh", """
            addp_go_build_is_current() { return 1; }
            addp_atomic_go_build() {
                mkdir -p .dev-bins
                ln -sf "$ROOT_DIR/scripts/test/fixture-database-installer.sh" "$3"
            }
        """)
        self._write_repository_script(
            "scripts/dev/start.sh",
            """
            #!/usr/bin/env bash
            if [ -n "${ADDP_DATABASE_RUNTIME_USER:-}" ]; then
              [ "$ADDP_DATABASE_RUNTIME_USER" = platform_runtime ] && [ -n "$ADDP_DATABASE_RUNTIME_PASSWORD" ] &&
                [ -z "${ADDP_DATABASE_DEPLOY_USER+x}${ADDP_DATABASE_DEPLOY_PASSWORD+x}${hosted_deploy_password+x}" ] || exit 1
            fi
            echo "start:$*" >> "$ADDP_TEST_GATE_TRACE"
            sleep 30 &
            echo "$!" >> "$ADDP_TEST_BACKGROUND_PIDS"
            echo "started:$*"
            """,
        )
        self._write_repository_script(
            "scripts/dev/stop.sh",
            """
            #!/usr/bin/env bash
            if [ -f "$ADDP_TEST_BACKGROUND_PIDS" ]; then
              while IFS= read -r pid; do
                kill "$pid" 2>/dev/null || true
              done < "$ADDP_TEST_BACKGROUND_PIDS"
            fi
            echo application-stop >> "$ADDP_TEST_GATE_TRACE"
            """,
        )
        self._write_repository_script(
            "scripts/test/online-engine-registration.py",
            """
            #!/usr/bin/env python3
            import argparse

            parser = argparse.ArgumentParser()
            parser.add_argument("--descriptor", required=True)
            parser.add_argument("--output", required=True)
            arguments = parser.parse_args()
            with open(arguments.output, "w", encoding="utf-8") as output:
                output.write("ADDP_ONLINE_CONSUMER_ENGINE_ID=17\\n")
            """,
        )
        self._executable(
            "go",
            """
            #!/usr/bin/env bash
            if [ "$ONLINE_SUITE_INPUT" = opengauss-consumer-flow ]; then
              echo "identity:$*" >> "$ADDP_TEST_GATE_TRACE"
              [[ "$*" == *'--wait-protection-owners manager,develop,service,transfer'* ]] || exit 1
              [ "${ADDP_TEST_PROTECTION_WAIT_FAIL:-0}" != 1 ] || exit 1
            fi
            previous=
            for argument in "$@"; do
              if [ "$previous" = "--output" ]; then
                cat > "$argument" <<'EOF'
            export ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN=provisioner-token
            export ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN=source-initializer-token
            export ADDP_ONLINE_TEST_TENANT_ID=2
            export ADDP_ONLINE_TEST_USER_ACCESS_TOKEN=consumer-token
            EOF
                exit 0
              fi
              previous=$argument
            done
            exit 2
            """,
        )
        self._executable(
            "make",
            """
            #!/usr/bin/env bash
            echo "make:$*" >> "$ADDP_TEST_GATE_TRACE"
            """,
        )
        self._write_repository_script(
            "scripts/test/relational-consumer-flow-online.py",
            """
            #!/usr/bin/env python3
            import os, sys
            assert sys.argv[1:] == ["--initialize-source-read"]
            assert os.environ["ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN"] == "source-initializer-token"
            assert "ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN" not in os.environ
            with open(os.environ["ADDP_TEST_GATE_TRACE"], "a") as output:
                output.write("prepare:exact-two-table-read\\n")
            if os.environ.get("ADDP_TEST_SOURCE_READ_FAIL") == "1":
                raise SystemExit(1)
            """,
        )
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        subprocess.run(
            ["git", "commit", "-qm", "run fixture"],
            cwd=self.repository,
            check=True,
        )

    def run_gate(self, **overrides) -> subprocess.CompletedProcess[str]:
        environment = dict(os.environ)
        environment.update(
            {
                "PATH": f"{self.bin}:{environment['PATH']}",
                "GITHUB_ACTIONS": "true",
                "RUNNER_OS": "Linux",
                "RUNNER_TEMP": str(self.root),
                "ADDP_ONLINE_HOST": "1",
                "ADDP_ONLINE_HOSTED": "1",
                "ONLINE_SUITE_INPUT": "opengauss-consumer-flow",
                "ADDP_ONLINE_ARTIFACT_DIR": str(self.artifacts),
                "ADDP_ONLINE_SECRET_DIR": str(self.secrets),
                "ADDP_TEST_GATE_TRACE": str(self.trace),
                "ADDP_TEST_BACKGROUND_PIDS": str(self.background_pids),
            }
        )
        environment.update(overrides)
        return subprocess.run(
            ["bash", "scripts/test/online-hosted-opengauss-gate.sh"],
            cwd=self.repository,
            env=environment,
            capture_output=True,
            text=True,
            timeout=10,
        )

    def test_foreign_database_stops_before_installation(self):
        self.prepare_run_fixture()
        result = self.run_gate(ADDP_TEST_FOREIGN_DATABASE="1")
        self.assertNotEqual(result.returncode, 0)
        trace = self.trace.read_text()
        self.assertNotIn("install:", trace)
        self.assertNotIn("start:", trace)
        self.assertNotIn("make:test-online", trace)
        self.assertFalse(self.secrets.exists())

    def test_database_install_failure_stops_before_system(self):
        self.prepare_run_fixture()
        result = self.run_gate(ADDP_TEST_INSTALL_FAIL="prepare-database common")
        self.assertNotEqual(result.returncode, 0)
        trace = self.trace.read_text()
        self.assertIn("install:addp-system:prepare-database common", trace)
        self.assertNotIn("start:", trace)
        self.assertNotIn("make:test-online", trace)
        self.assertFalse(self.secrets.exists())

    def test_native_targets_follow_the_product_registry_and_isolate_installer_credentials(self):
        self.prepare_run_fixture()
        registry = self.repository / "scripts/infra/platform-database.sh"
        registry.write_text(registry.read_text().replace("meta|gateway|", "future|meta|gateway|"))
        script = r"""
            set -euo pipefail
            source scripts/test/hosted-platform-database.sh
            run_logged() { "$@"; }
            run_daemon_launcher_logged() { "$@" >> "$ADDP_TEST_GATE_TRACE.launch" 2>&1; }
            infra_owned=1
            hosted_start_platform_infra
            hosted_start_native_modules -future -geopython-workflow -security
        """
        env = dict(os.environ, PATH=f"{self.bin}:{os.environ['PATH']}", ROOT_DIR=str(self.repository),
                   ADDP_TEST_GATE_TRACE=str(self.trace), ADDP_TEST_BACKGROUND_PIDS=str(self.background_pids),
                   ADDP_TEST_RECORD_NAMESPACES="1", ADDP_ONLINE_HOSTED="1", POSTGRES_DB="addp_online", ADDP_DATABASE_DEPLOY_USER="ambient",
                   ADDP_DATABASE_DEPLOY_PASSWORD="ambient", hosted_deploy_password="ambient")
        result = subprocess.run(["bash", "-c", script], cwd=self.repository, env=env,
                                stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, text=True, timeout=10)
        self.assertEqual(result.returncode, 0, result.stderr)
        trace = self.trace.read_text().splitlines()
        self.assertEqual([line for line in trace if line.startswith("install:")], [
            "install:addp-system:prepare-database system", "install:addp-system:prepare-database common",
            "install:addp-meta:prepare-database", "install:addp-gateway:prepare-database",
            "install:addp-future:prepare-database", "install:addp-security:prepare-database"])
        first_install = trace.index("install:addp-system:prepare-database system")
        self.assertEqual([line for line in trace[:first_install] if line.startswith("namespace:")], [
            "namespace:system", "namespace:common", "namespace:meta", "namespace:gateway",
            "namespace:future", "namespace:security"])
        self.assertLess(trace.index("install:addp-security:prepare-database"), trace.index("start:-future"))
        self.assertIn("start:-geopython-workflow", trace)

    def test_split_checkout_uses_the_selected_products_database_contract(self):
        helper = SCRIPT.with_name("hosted-platform-database.sh")
        product = self.root / "selected"
        (product / "scripts/infra").mkdir(parents=True)
        (product / "scripts/test").mkdir()
        env = dict(os.environ, ROOT_DIR=str(product), HARNESS_DATABASE=str(helper))
        script = r"""
            set -eu
            source "$HARNESS_DATABASE"
            run_logged() { echo "old product: $*"; }
            hosted_start_platform_infra() { echo current-infra; }
            hosted_prepare_native_database() { echo "current-install: $*"; }
            hosted_start_selected_platform_infra
            hosted_prepare_selected_native_database "$@"
        """
        def run(*targets):
            return subprocess.check_output(["bash", "-c", script, "_", *targets], env=env, text=True).splitlines()

        self.assertEqual(run("manager", "security", "-standard"), ["old product: bash scripts/infra/up.sh"])
        (product / "scripts/test/hosted-platform-database.sh").write_text(
            'hosted_start_platform_infra() { echo pinned-infra; }\n'
            'hosted_prepare_native_database() { echo "pinned-install: $#"; }\n')
        self.assertEqual(run("manager", "security", "-standard"), ["pinned-infra", "pinned-install: 0"])
        registry = product / "scripts/infra/platform-database.sh"
        registry.write_text('addp_prepare_module_database() { [[ "$1" == manager ]]; }\n')
        self.assertEqual(run("manager", "security", "-standard"), ["current-infra", "current-install: system meta gateway manager"])
        registry.write_text('addp_prepare_module_database() { [[ "$1" == manager || "$1" == standard || "$1" == workbench ]]; }\n')
        self.assertEqual(run("manager", "security", "-standard"), ["current-infra", "current-install: system meta gateway manager standard"])
        standard_gate = SCRIPT.with_name("online-hosted-standard-document-gate.sh").read_text().splitlines()
        preparation = next(line for line in standard_gate if line.startswith("hosted_prepare_selected_native_database"))
        self.assertEqual(run(*preparation.split()[1:]), ["current-infra", "current-install: system meta gateway standard"])
        self.assertEqual(run("-workbench"), ["current-infra", "current-install: system meta gateway workbench"])
        self.assertEqual(run("-portal"), ["current-infra", "current-install: system meta gateway"])
        shutil.copy2(SCRIPT.parents[1] / "infra/platform-database.sh", registry)
        self.assertEqual(run("-workbench"), ["current-infra", "current-install: system meta gateway workbench service"])
        self.assertEqual(run("-portal"), ["current-infra", "current-install: system meta gateway asset"])
        self.assertIn("asset", run("-gateway", "-portal")[1].split())
        self.assertEqual(run("-copilot"), ["current-infra", "current-install: system meta gateway copilot develop"])
        notebook_gate = SCRIPT.with_name("online-hosted-notebook-storage-gate.sh").read_text().splitlines()
        notebook_targets = next(line.split()[1:] for line in notebook_gate if line.startswith("hosted_prepare_selected_native_database"))
        self.assertEqual(run(*notebook_targets), ["current-infra", "current-install: system meta gateway develop"])

    def test_initialization_failure_prevents_registration_and_scene(self):
        self.prepare_run_fixture()
        result = self.run_gate(ADDP_TEST_PROTECTION_WAIT_FAIL="1")
        self.assertNotEqual(result.returncode, 0)
        trace = self.trace.read_text()
        self.assertIn("start:-security", trace)
        self.assertIn("--wait-protection-owners manager,develop,service,transfer", trace)
        self.assertNotIn("make:test-online", trace)
        self.assertFalse(self.secrets.exists())

    def test_exact_read_preparation_precedes_unprivileged_consumer(self):
        self.prepare_run_fixture()
        self._executable("make", """
            #!/usr/bin/env bash
            [ -z "${ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN+x}" ] || exit 1
            [ -z "${ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN+x}" ] || exit 1
            grep -q '^prepare:exact-two-table-read$' "$ADDP_TEST_GATE_TRACE" || exit 1
            echo "make:$*" >> "$ADDP_TEST_GATE_TRACE"
        """)
        result = self.run_gate()
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        trace = self.trace.read_text()
        self.assertLess(trace.index("install:addp-service:prepare-database"), trace.index("start:-security"))
        self.assertLess(trace.index("prepare:exact-two-table-read"), trace.index("make:test-online"))

    def test_source_grant_failure_cleans_up_without_starting_consumers(self):
        self.prepare_run_fixture()
        result = self.run_gate(ADDP_TEST_SOURCE_READ_FAIL="1")
        self.assertNotEqual(result.returncode, 0)
        trace = self.trace.read_text()
        self.assertIn("prepare:exact-two-table-read", trace)
        self.assertNotIn("make:test-online", trace)
        self.assertIn("application-stop", trace)
        self.assertIn("fixture:stop", trace)
        self.assertIn("infra-down", trace)
        self.assertFalse(self.secrets.exists())

    def test_check_only_accepts_clean_github_linux_and_separates_secrets(self) -> None:
        result = self.run_check()

        self.assertEqual(result.returncode, 0, result.stderr)
        readiness = (self.artifacts / "readiness.txt").read_text(encoding="utf-8")
        self.assertIn("runner=github-hosted-linux-x86_64", readiness)
        self.assertIn("database=addp_online", readiness)
        self.assertIn("secret_dir_external=true", readiness)
        self.assertFalse(self.secrets.exists())

    def test_rejects_repository_env_before_lifecycle(self) -> None:
        (self.repository / ".env").write_text("POSTGRES_DB=unsafe\n", encoding="utf-8")

        result = self.run_check()

        self.assertNotEqual(result.returncode, 0)
        self.assertIn("forbids a repository root .env", result.stderr)
        self.assertFalse(self.artifacts.exists())

    def test_rejects_shared_artifact_and_secret_directory(self) -> None:
        result = self.run_check(ADDP_ONLINE_SECRET_DIR=str(self.artifacts))

        self.assertNotEqual(result.returncode, 0)
        self.assertIn("must be different", result.stderr)

    def test_rejects_preexisting_opengauss_image(self) -> None:
        result = self.run_check(ADDP_TEST_PREEXIST_IMAGE="1")

        self.assertNotEqual(result.returncode, 0)
        self.assertIn("refusing to reuse existing image", result.stderr)

    def test_infra_builds_repository_postgres_image_before_image_checks(self) -> None:
        script = (SCRIPT.parents[1] / "infra/up.sh").read_text(encoding="utf-8")

        selection = script.index("BUILD_REPOSITORY_POSTGRES_IMAGE=true")
        build = script.index("docker build --file scripts/infra/Dockerfile.postgres")
        image_checks = script.index('COMPOSE_IMAGES=$(compose config --images "${CORE_SERVICES[@]}")')
        self.assertLess(selection, build)
        self.assertLess(build, image_checks)
        self.assertNotIn("postgis/postgis:15-3.4", script)

    def test_postgres_image_uses_supported_debian_base_and_installs_postgis(self) -> None:
        dockerfile = POSTGRES_DOCKERFILE.read_text(encoding="utf-8")

        self.assertIn("ARG POSTGRES_BASE_IMAGE=postgres:15-bookworm", dockerfile)
        self.assertIn("postgresql-15-postgis-3", dockerfile)
        self.assertNotIn("postgis/postgis:", dockerfile)
        self.assertNotIn("Check-Valid-Until=false", dockerfile)

    def test_daemon_launchers_do_not_keep_the_gate_log_pipe_open(self) -> None:
        self.prepare_run_fixture()

        result = self.run_gate()

        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("started:-manager", result.stdout)
        self.assertIn("started:-develop", result.stdout)
        self.assertIn("started:-service", result.stdout)
        self.assertIn(
            "make:test-online ONLINE_SUITE=opengauss-consumer-flow",
            self.trace.read_text(encoding="utf-8"),
        )
        summary = (self.artifacts / "summary.txt").read_text(encoding="utf-8")
        self.assertIn("result=passed", summary)
        self.assertIn("cleanup=passed", summary)


if __name__ == "__main__":
    unittest.main()
