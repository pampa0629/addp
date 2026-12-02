from importlib import import_module
from types import SimpleNamespace
from unittest.mock import Mock, patch
import json
import os
import shutil
import subprocess
import tempfile
import textwrap
import unittest
from pathlib import Path


SCRIPT = (
    Path(__file__).parents[2]
    / "business/scripts/online-opengauss-consumer-fixture.sh"
)
MEDIA_HELPER = Path(__file__).parents[1] / "lib/opengauss-official-media.sh"


class OpenGaussSourceAuditTest(unittest.TestCase):
    def test_counts_cursor_and_select_only_for_fixture_user_and_tables(self):
        flow = import_module('scripts.test.readonly-sql-consumer-flow-online')
        log = (
            'pid=10 user=addp_grant_reader  0 [BACKEND] LOG:  statement: SELECT id FROM pg_catalog.pg_class\n'
            'pid=10 user=addp_grant_reader  14 [BACKEND] LOG:  statement: LOCK TABLE ONLY public.addp_online_consumer_source IN ACCESS SHARE MODE\n'
            'pid=10 user=addp_grant_reader  15 [BACKEND] LOG:  execute <unnamed>: DECLARE addp_query_read_cursor NO SCROLL CURSOR FOR\n'
            'SELECT id FROM ONLY "public"."addp_online_consumer_source"\n'
            'pid=10 user=addp_grant_reader  16 [BACKEND] LOG:  statement: FETCH FORWARD 1 FROM addp_query_read_cursor\n'
            'pid=11 user=omm  17 [BACKEND] LOG:  statement: SELECT id FROM public.addp_online_consumer_target\n'
            'pid=10 user=addp_grant_reader  18 [BACKEND] LOG:  statement: SELECT id FROM public.addp_online_consumer_target\n'
            'pid=10 user=addp_grant_reader  19 [BACKEND] LOG:  statement: SELECT id FROM public.addp_online_consumer_target_extra\n'
            'pid=12 user=addp_grant_reader  20 [BACKEND] LOG:  statement: SELECT id FROM public.addp_online_consumer_future\n'
            'pid=12 user=addp_grant_reader  21 [BACKEND] LOG:  statement: SELECT id FROM "node_control"."addp_online_consumer_source"\n'
            'pid=12 user=addp_grant_reader  22 [BACKEND] LOG:  statement: SELECT id FROM node_future.addp_online_consumer_future\n'
            'pid=12 user=addp_grant_reader  23 [BACKEND] LOG:  statement: SELECT id FROM node_future.addp_online_consumer_source\n'
        )
        with patch.object(flow.subprocess, 'check_output', return_value=log) as audit:
            self.assertEqual(flow.opengauss_business_audit().splitlines(), ['10:3', '10:6', '12:8', '12:9', '12:10'])
        self.assertEqual(audit.call_args.args[0][-1], 'online-audit')

    def test_requires_exactly_one_calibration_read_before_grant_preparation(self):
        flow = import_module('scripts.test.readonly-sql-consumer-flow-online')
        profile = flow.PROFILES['opengauss']
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, {'ADDP_ONLINE_ARTIFACT_DIR': directory}):
            evidence = Path(directory) / 'opengauss-source-audit-calibration.json'
            for ids, count in (('', 0), ('10:1\n10:2', 2)):
                with self.subTest(count=count), patch.object(flow, 'opengauss_business_audit', return_value=ids), \
                     patch.object(flow, 'private_directory') as preparation:
                    with self.assertRaisesRegex(RuntimeError, 'calibration did not observe exactly one'):
                        flow.prepare(profile, 1, 1)
                    preparation.assert_not_called()
                    self.assertEqual(json.loads(evidence.read_text())['source_selects'], count)
            with patch.object(flow, 'opengauss_business_audit', return_value='10:1'):
                flow.calibrate_opengauss_audit()
            self.assertEqual(json.loads(evidence.read_text()), {
                'expected_source_selects': 1, 'source_selects': 1, 'native_query_ids': ['10:1']})

    def test_cleanup_distinguishes_root_expiry_and_revocation_conflict(self):
        flow = import_module('scripts.test.readonly-sql-consumer-flow-online')
        profile = flow.PROFILES['opengauss']
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            journal = flow.create_grant_journal(directory)
            pending = dict(engine=1, request_id='root', action='read', target={'engine_id':1},
                           expires_at='2030-01-01T00:00:00Z')
            journal.write_text(json.dumps([pending]))
            consumer, operator = Mock(), Mock()
            consumer.request.return_value.payload = {
                'observed_at':'2030-01-01T00:00:01Z', 'targets':[dict(target=pending['target'], visible=False)]}
            operator.request.return_value = SimpleNamespace(status=409, payload={'error_code':'engine_access_grant_expired'})
            report = flow.cleanup_exact_read_grants(profile, journal, directory, operator, consumer)
            self.assertEqual(report['expired_grants'], [pending])
            self.assertEqual(report['grants'], [])
            self.assertTrue(report['read_denied'])
            operator.request.return_value.payload['error_code'] = 'engine_access_grant_revocation_conflict'
            with self.assertRaisesRegex(flow.API.SuiteError, 'Grant cleanup incomplete'):
                flow.cleanup_exact_read_grants(profile, journal, directory, operator, consumer)
            report = json.loads((directory / 'opengauss-grant-cleanup.json').read_text())
            self.assertEqual(report['failed_requests'], ['root'])
            self.assertEqual(json.loads(journal.read_text()), [pending])


class OnlineOpenGaussConsumerFixtureTest(unittest.TestCase):
    def setUp(self) -> None:
        self.temporary = tempfile.TemporaryDirectory(
            prefix="addp-online-opengauss-consumer-"
        )
        self.root = Path(self.temporary.name)
        self.repository = self.root / "repository"
        self.bin = self.root / "bin"
        self.state = self.root / "state"
        self.log = self.root / "docker.log"
        self.descriptor_file = (
            self.root / "addp-online-secret-test/opengauss-engine.json"
        )
        (self.repository / "business/scripts").mkdir(parents=True)
        (self.repository / "scripts/lib").mkdir(parents=True)
        self.bin.mkdir()
        self.state.mkdir()
        shutil.copy2(
            SCRIPT,
            self.repository
            / "business/scripts/online-opengauss-consumer-fixture.sh",
        )
        shutil.copy2(
            MEDIA_HELPER,
            self.repository / "scripts/lib/opengauss-official-media.sh",
        )
        self._write_fake_commands()
        self.environment = dict(os.environ)
        self.environment.update(
            {
                "PATH": f"{self.bin}:{self.environment['PATH']}",
                "GITHUB_ACTIONS": "true",
                "RUNNER_OS": "Linux",
                "RUNNER_TEMP": str(self.root),
                "ADDP_ONLINE_HOSTED": "1",
                "ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE": str(
                    self.descriptor_file
                ),
                "ADDP_OPENGAUSS_MEDIA_CACHE": str(self.root / "media"),
                "ADDP_TEST_DOCKER_LOG": str(self.log),
                "ADDP_TEST_STATE": str(self.state),
            }
        )

    def tearDown(self) -> None:
        self.temporary.cleanup()

    def _executable(self, name: str, content: str) -> None:
        path = self.bin / name
        path.write_text(textwrap.dedent(content).lstrip(), encoding="utf-8")
        path.chmod(0o755)

    def _write_fake_commands(self) -> None:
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
            "curl",
            """
            #!/usr/bin/env bash
            previous=
            for argument in "$@"; do
              if [ "$previous" = "--output" ]; then
                : > "$argument"
                exit 0
              fi
              previous=$argument
            done
            exit 2
            """,
        )
        self._executable(
            "sha256sum",
            """
            #!/usr/bin/env bash
            cat >/dev/null
            exit 0
            """,
        )
        self._executable(
            "sleep",
            """
            #!/usr/bin/env bash
            printf 'sleep %s\n' "$*" >> "$ADDP_TEST_DOCKER_LOG"
            """,
        )
        self._executable(
            "docker",
            """
            #!/usr/bin/env bash
            printf '%s\n' "$*" >> "$ADDP_TEST_DOCKER_LOG"
            image=$ADDP_TEST_STATE/image
            container=$ADDP_TEST_STATE/container
            volume=$ADDP_TEST_STATE/volume
            image_id=sha256:$(printf '%064d' "${ADDP_TEST_IMAGE_ID:-1}")
            case "$1 $2" in
              "image inspect")
                if [ "${3:-}" = "--format" ]; then
                  if [ "$4" = '{{.Id}}' ]; then printf '%s\n' "$image_id"; else printf '%s\n' amd64; fi
                else
                  [ "${ADDP_TEST_PREEXIST_IMAGE:-0}" = "1" ] || [ -f "$image" ]
                fi
                ;;
              "container inspect")
                [ -f "$container" ]
                ;;
              "image ls")
                if [ -f "$image" ]; then printf '%s\n' "$image_id"; fi
                ;;
              "image rm")
                if [ "${ADDP_TEST_KEEP_IMAGE:-0}" != 1 ]; then rm -f "$image"; fi
                ;;
              "volume ls")
                if [ -f "$volume" ]; then printf '%s\n' fixture-volume; fi
                ;;
              "rm --force")
                rm -f "$container"
                if [ "$3" = --volumes ]; then rm -f "$volume"; fi
                ;;
              *)
                case "$1" in
                  load) touch "$image" ;;
                  run) touch "$container" "$volume"; printf '%s\n' fake-container ;;
                  inspect)
                    [ -f "$container" ] || exit 1
                    case "$*" in
                      *com.addp.online-fixture*) printf '%s\n' "${ADDP_TEST_OWNER:-${ONLINE_SUITE:-opengauss-consumer-flow}}" ;;
                      *Mounts*) printf '%s\n' fixture-volume ;;
                      *) printf '%s\n' "${ADDP_TEST_RUNNING:-true}" ;;
                    esac
                    ;;
                  port) printf '%s\n' 127.0.0.1:35432 ;;
                  exec)
                    input=$(cat)
                    if [[ "$*" == *'-U addp_grant_reader'* || "$input" == 'CREATE USER addp_grant_reader'* ]]; then
                      input=$(printf '%s\n' "$input" | tail -n +2)
                    fi
                    [ -z "$input" ] || printf 'stdin:%s\n' "$input" >> "$ADDP_TEST_DOCKER_LOG"
                    if [[ "$*" == *"cat /proc/1/comm"* ]]; then
                      readiness_state=$ADDP_TEST_STATE/readiness-state
                      readiness_attempt=0
                      [ ! -f "$readiness_state" ] || readiness_attempt=$(cat "$readiness_state")
                      readiness_attempt=$((readiness_attempt + 1))
                      printf '%s\n' "$readiness_attempt" > "$readiness_state"
                      if [ "${ADDP_TEST_BOOTSTRAP_TRANSITION:-0}" = "1" ] && [ "$readiness_attempt" = "1" ]; then
                        printf '%s\n' bash
                      else
                        printf '%s\n' gaussdb
                      fi
                      exit
                    fi
                    case "$* $input" in
                      *"SHOW data_directory"*) printf '%s\n' /var/lib/opengauss/data ;;
                      *"SHOW logging_collector"*) printf '%s\n' on ;;
                      *"SHOW log_directory"*) printf '%s\n' /tmp/addp-source-grants-log ;;
                      *"SHOW log_line_prefix"*) printf '%s\n' 'pid=%p user=%u ' ;;
                      *"SHOW log_statement"*) printf '%s\n' all ;;
                      *"DECLARE addp_query_read_cursor"*) printf '%s\n' OG-1001 ;;
                      *"updated_at >"*) printf '%s\n' 2 ;;
                      *"COUNT"*addp_online_consumer_source*) printf '%s\n' 5 ;;
                      *"COUNT"*addp_online_consumer_target*) printf '%s\n' 0 ;;
                      *"SELECT 1"*) printf '%s\n' 1 ;;
                    esac
                    ;;
                  *) exit 9 ;;
                esac
                ;;
            esac
            """,
        )

    def run_fixture(
        self, action: str, **overrides: str
    ) -> subprocess.CompletedProcess[str]:
        environment = dict(self.environment)
        environment.update(overrides)
        return subprocess.run(
            [
                "bash",
                "business/scripts/online-opengauss-consumer-fixture.sh",
                action,
            ],
            cwd=self.repository,
            env=environment,
            capture_output=True,
            text=True,
        )

    def test_uses_official_media_resets_advances_and_removes_owned_container(self) -> None:
        started = self.run_fixture("start")
        advanced = self.run_fixture("advance")
        stopped = self.run_fixture("stop")

        self.assertEqual(started.returncode, 0, started.stderr)
        self.assertEqual(advanced.returncode, 0, advanced.stderr)
        self.assertEqual(stopped.returncode, 0, stopped.stderr)
        commands = self.log.read_text(encoding="utf-8")
        self.assertIn("load --input", commands)
        self.assertIn("--label com.addp.online-fixture=opengauss-consumer-flow", commands)
        self.assertIn("exec --interactive --user omm", commands)
        self.assertIn("CREATE DATABASE addp_opengauss_online DBCOMPATIBILITY 'PG'", commands)
        self.assertGreaterEqual(
            commands.count('DROP TABLE IF EXISTS "addp_online_consumer_target"'), 2
        )
        self.assertIn("MERGE INTO \"addp_online_consumer_source\"", commands)
        self.assertIn("rm --force addp-opengauss-online-disposable", commands)
        self.assertFalse((self.state / "container").exists())
        self.assertEqual(self.descriptor_file.stat().st_mode & 0o777, 0o600)
        descriptor = json.loads(self.descriptor_file.read_text(encoding="utf-8"))
        self.assertEqual(descriptor["engine_type"], "opengauss")
        self.assertEqual(descriptor["engine_origin"], "general")
        self.assertEqual(descriptor["connection_info"]["port"], 35432)
        self.assertEqual(
            set(descriptor),
            {"name", "engine_type", "engine_origin", "connection_info", "description"},
        )
        self.assertNotIn(
            "ADDP_TEST_OPENGAUSS",
            self.descriptor_file.read_text(encoding="utf-8"),
        )

    def test_rejects_non_github_environment_before_docker(self) -> None:
        result = self.run_fixture("start", GITHUB_ACTIONS="false")

        self.assertNotEqual(result.returncode, 0)
        self.assertIn("restricted to GitHub Actions", result.stderr)
        self.assertFalse(self.log.exists())

    def test_waits_for_final_gaussdb_process_before_sql_readiness(self) -> None:
        started = self.run_fixture(
            "start", ADDP_TEST_BOOTSTRAP_TRANSITION="1"
        )

        self.assertEqual(started.returncode, 0, started.stderr)
        commands = self.log.read_text(encoding="utf-8")
        self.assertGreaterEqual(commands.count("cat /proc/1/comm"), 2)
        self.assertEqual(commands.count("SELECT 1"), 1)
        self.assertIn("sleep 5", commands)

    def test_rejects_engine_descriptor_inside_repository(self) -> None:
        result = self.run_fixture(
            "start",
            ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE=str(
                self.repository / "opengauss-engine.json"
            ),
        )

        self.assertNotEqual(result.returncode, 0)
        self.assertIn("must be outside the repository", result.stderr)
        self.assertNotIn("load --input", self.log.read_text(encoding="utf-8"))

    def test_refuses_preexisting_image_before_loading_media(self) -> None:
        result = self.run_fixture("start", ADDP_TEST_PREEXIST_IMAGE="1")

        self.assertNotEqual(result.returncode, 0)
        self.assertIn("refusing to reuse existing image", result.stderr)
        self.assertNotIn("load --input", self.log.read_text(encoding="utf-8"))

    def test_refuses_to_remove_container_owned_by_another_fixture(self) -> None:
        (self.state / "container").touch()

        result = self.run_fixture("stop", ADDP_TEST_OWNER="another-owner")

        self.assertNotEqual(result.returncode, 0)
        self.assertIn("not owned", result.stderr)
        self.assertTrue((self.state / "container").exists())

    def test_removes_owned_container_even_after_it_has_stopped(self) -> None:
        (self.state / "container").touch()

        result = self.run_fixture("stop", ADDP_TEST_RUNNING="false")

        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse((self.state / "container").exists())

    def test_source_grants_calibrates_as_reader_and_verifies_all_owned_resources_removed(self):
        suite = 'opengauss-source-grants'
        start = self.run_fixture('start', ONLINE_SUITE=suite)
        self.assertEqual(start.returncode, 0, start.stderr)
        for action in ('online-node-future', 'online-root-future'):
            creation = self.run_fixture(action, ONLINE_SUITE=suite)
            self.assertEqual(creation.returncode, 0, creation.stderr)
        descriptor = json.loads(self.descriptor_file.read_text())
        self.assertEqual(descriptor['connection_info']['user'], 'addp_grant_reader')
        receipt = self.descriptor_file.with_suffix('.json.image-id')
        self.assertEqual(receipt.stat().st_mode & 0o777, 0o600)
        stop = self.run_fixture('stop', ONLINE_SUITE=suite)
        self.assertEqual(stop.returncode, 0, stop.stderr)
        self.assertIn('zero residual container, volumes and image', stop.stdout)
        commands = self.log.read_text()
        self.assertIn('-U addp_grant_reader', commands)
        self.assertEqual(commands.count('DECLARE addp_query_read_cursor'), 1)
        self.assertIn('CREATE TABLE node_control.addp_online_consumer_source', commands)
        self.assertIn('CREATE TABLE public.addp_online_consumer_future', commands)
        self.assertIn('CREATE TABLE node_future.addp_online_consumer_future', commands)
        self.assertNotIn(descriptor['connection_info']['password'], commands)
        self.assertIn('image rm opengauss:6.0.6', commands)
        self.assertFalse(receipt.exists())
        self.assertEqual(sorted(p.name for p in self.state.iterdir()), ['readiness-state'])

    def test_source_grants_preserves_a_replaced_image_and_flags_a_residual_image(self):
        suite = 'opengauss-source-grants'
        start = self.run_fixture('start', ONLINE_SUITE=suite)
        self.assertEqual(start.returncode, 0, start.stderr)
        replaced = self.run_fixture('stop', ONLINE_SUITE=suite, ADDP_TEST_IMAGE_ID='2')
        self.assertNotEqual(replaced.returncode, 0)
        self.assertIn('image reference changed', replaced.stderr)
        self.assertNotIn('image rm', self.log.read_text())
        remaining = self.run_fixture('stop', ONLINE_SUITE=suite, ADDP_TEST_KEEP_IMAGE='1')
        self.assertNotEqual(remaining.returncode, 0)
        self.assertIn('owned fixture image remains', remaining.stderr)


if __name__ == "__main__":
    unittest.main()
