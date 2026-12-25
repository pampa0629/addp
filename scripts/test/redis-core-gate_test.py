"""The owned core gate must observe every real Redis/PG test, not a skipped run."""
import os
import re
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]

class RedisCoreGateTest(unittest.TestCase):
    def test_contract_requires_actual_cases_and_rejects_skip_or_missing_case(self):
        with tempfile.TemporaryDirectory(prefix="redis-core-entry-") as directory:
            root=Path(directory)
            (root/"scripts/test").mkdir(parents=True)
            for module in ("common", "gateway", "system/backend", "meta/backend"):
                (root/module).mkdir(parents=True)
            contract=root/"scripts/test/common-redis-core-contract.sh"
            contract.write_text((ROOT/"scripts/test/common-redis-core-contract.sh").read_text())
            binary=root/"bin"; binary.mkdir()
            go=binary/"go"
            go.write_text("""#!/bin/sh
if [ "$2" = ./events ]; then
    test "$4" = '^Test(DevelopAdmissionACL|PlatformCacheNotifications)AgainstRedis$' || exit 2
    case "$PROBE_RESULT" in
        missing-admission) ;;
        skipped-admission) echo '--- SKIP: TestDevelopAdmissionACLAgainstRedis (0.01s)' ;;
        *) echo '--- PASS: TestDevelopAdmissionACLAgainstRedis (0.01s)' ;;
    esac
    case "$PROBE_RESULT" in
        missing-notifications) ;;
        skipped-notifications) echo '--- SKIP: TestPlatformCacheNotificationsAgainstRedis (0.01s)' ;;
        *) echo '--- PASS: TestPlatformCacheNotificationsAgainstRedis (0.01s)' ;;
    esac
    exit 0
fi
if [ "$PROBE_RESULT" = skip ]; then echo '--- SKIP: TestRequiredRedisAgainstRedis'; exit 0; fi
if [ "$PROBE_RESULT" = missing ]; then echo 'PASS'; exit 0; fi
case "$PWD" in
 */common) echo '--- PASS: TestRequiredRedisAgainstRedis (0.01s)'; echo '--- PASS: TestRedisReadinessAgainstRedis (0.01s)' ;;
 */meta/backend) if [ "$PROBE_RESULT" != missing-meta ]; then echo '--- PASS: TestScanExecutionLockAgainstRedis (0.01s)'; fi ;;
 */gateway) echo '--- PASS: TestConsumerRateLimitAgainstRedis (0.01s)' ;;
 */system/backend) echo '--- PASS: TestOAuthRateLimitAgainstRedis (0.01s)' ;;
esac
""")
            make=binary/"make"
            make.write_text("""#!/bin/sh
case "$*" in
 *redis-core-wiring*)
 if [ "$PROBE_RESULT" != missing-wiring ]; then echo 'Redis pinned identity and cross-process System/Gateway wiring: passed; product=690754af4890f493e5ec3fe560e7a5d12ba60c9d'; fi
 exit 0 ;;
esac
if [ "$PROBE_RESULT" = missing-pg ]; then echo PASS; else echo '    --- PASS: TestIAMOAuthClientCredentialsAuthContextAgainstPostgres/Redis_core_outage_preserves_Token_and_grant_facts (0.01s)'; fi
""")
            go.chmod(0o755); make.chmod(0o755)
            for mode in ([], ["--client-only"]):
                cases = {"pass": 0, "skip": 1, "missing": 1, "missing-admission": 1, "skipped-admission": 1,
                         "missing-notifications": 1, "skipped-notifications": 1,
                         "missing-meta": 1, "missing-pg": 0 if mode else 1, "missing-wiring": 0 if mode else 1}
                for result, code in cases.items():
                    with self.subTest(mode=mode, result=result):
                        run=subprocess.run(["bash",str(contract),*mode],env={**os.environ,"PATH":str(binary)+os.pathsep+os.environ["PATH"],"PROBE_RESULT":result,
                            "ADDP_REDIS_CORE_ENDPOINT":"127.0.0.1:6379","ADDP_REDIS_CORE_PASSWORD":"fixture-only"},capture_output=True,text=True)
                        self.assertEqual(run.returncode,code,run.stdout+run.stderr)
                        if code == 0:
                            self.assertIn("--- PASS: TestDevelopAdmissionACLAgainstRedis ", run.stdout)
                            self.assertIn("--- PASS: TestPlatformCacheNotificationsAgainstRedis ", run.stdout)

    def test_gate_requires_cutover_before_both_existing_provider_runs(self):
        with tempfile.TemporaryDirectory(prefix="redis-core-providers-") as directory:
            scripts = Path(directory) / "scripts/test"
            scripts.mkdir(parents=True)
            gate = scripts / "common-redis-core-gate.sh"
            gate.write_bytes((ROOT / "scripts/test/common-redis-core-gate.sh").read_bytes())
            (scripts / "redis-owned-fixture.sh").write_text("""#!/usr/bin/env bash
set -eu
test "$ADDP_REDIS_CORE_T2" = 1
if [[ "$1" == --prepare-core-images ]]; then
    if [[ "${PROBE_PULL_FAIL:-}" == 1 ]]; then exit 43; fi
    echo "prepare:${2:-all}" >&2
    echo ecr
    exit 0
fi
test "$ADDP_REDIS_CORE_IMAGES_READY" = 1
if [[ "$1" == --cutover ]]; then
    test "${ADDP_REDIS_CORE_SOURCE_T2:-0}" = 0
    test "$4" = --cutover
    if [[ "${PROBE_CUTOVER_FAIL:-}" == 1 ]]; then exit 42; fi
    echo cutover
elif [[ "$1" == --valkey ]]; then
    test "${ADDP_REDIS_CORE_SOURCE_T2:-0}" = 0
    test "$4" = --client-only
    echo valkey
else
    test "$ADDP_REDIS_CORE_SOURCE_T2" = 1
    test "$ADDP_REDIS_INFRA_PREPARED_SOURCE" = ecr
    test "$#" = 2
    echo redis
fi
""")
            env = dict(os.environ, ADDP_SYSTEM_POSTGRES_TEST_DSN="fixture-only")
            env.pop("ADDP_REDIS_CORE_T2", None)
            env.pop("ADDP_REDIS_CORE_SOURCE_T2", None)
            run = subprocess.run(["bash", str(gate)], env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
            self.assertEqual(run.returncode, 0, run.stdout)
            self.assertEqual(run.stdout.splitlines(), ["prepare:all", "cutover", "valkey", "redis"])
            cutover = subprocess.run(["bash", str(gate), "--cutover-only"],
                                     env={k: v for k, v in env.items() if k != "ADDP_SYSTEM_POSTGRES_TEST_DSN"},
                                     stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
            self.assertEqual(cutover.returncode, 0, cutover.stdout)
            self.assertEqual(cutover.stdout.splitlines(), ["prepare:--cutover-only", "cutover"])
            failed = subprocess.run(["bash", str(gate)], env={**env, "PROBE_CUTOVER_FAIL": "1"},
                                    stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
            self.assertEqual(failed.returncode, 42, failed.stdout)
            self.assertEqual(failed.stdout.splitlines(), ["prepare:all"])
            unavailable = subprocess.run(["bash", str(gate)], env={**env, "PROBE_PULL_FAIL": "1"},
                                         capture_output=True, text=True)
            self.assertEqual(unavailable.returncode, 43, unavailable.stdout + unavailable.stderr)
            self.assertEqual(unavailable.stdout, "")

    def test_fixture_prepares_declared_images_without_creating_services(self):
        fixture = ROOT / "scripts/test/redis-owned-fixture.sh"
        with tempfile.TemporaryDirectory(prefix="redis-core-image-preparation-") as directory:
            docker = Path(directory) / "docker"
            docker.write_text("""#!/bin/sh
while [ "$#" -gt 0 ]; do
    case "$1" in
        pull) printf '%s\\n' "$*"; exit "${PULL_STATUS:-0}" ;;
        exec) exit 0 ;;
        up) printf '%s\\n' "$*"; exit 0 ;;
        down|ps|port|volume|network) exit 0 ;;
    esac
    shift
done
exit 1
""")
            docker.chmod(0o755)
            env = {**os.environ, "PATH": directory + os.pathsep + os.environ["PATH"]}
            for mode, images in [([], "redis-cutover valkey redis-infra redis-core-source"),
                                 (["--cutover-only"], "redis-cutover valkey")]:
                with self.subTest(mode=mode):
                    run = subprocess.run(["bash", str(fixture), "--prepare-core-images", *mode],
                                         env=env, capture_output=True, text=True)
                    self.assertEqual(run.returncode, 0, run.stdout + run.stderr)
                    self.assertEqual(run.stderr.splitlines(), [f"pull --policy missing {service}"
                                                               for service in images.split()])
            prepared = subprocess.run(["bash", str(fixture), "--cutover", "true"],
                                      env={**env, "ADDP_REDIS_CORE_IMAGES_READY": "1"},
                                      capture_output=True, text=True)
            self.assertEqual(prepared.returncode, 0, prepared.stdout + prepared.stderr)
            self.assertIn("up --pull never -d --wait --wait-timeout 120 redis-cutover valkey",
                          prepared.stdout.splitlines())

            compose = (ROOT / "scripts/test/docker-compose.redis-t2.yml").read_text()
            images = dict(re.findall(r"^  (redis|redis-infra):\n(?:    profiles:.*\n)?    image: (\S+)$", compose, re.M))
            self.assertEqual(images["redis"], images["redis-infra"])
            observation = {**env, "ADDP_REDIS_OBSERVATION_T2": "1"}
            for status in (0, 43):
                with self.subTest(pull_status=status):
                    run = subprocess.run(["bash", str(fixture), "true"], capture_output=True, text=True,
                                         env={**observation, "PULL_STATUS": str(status)})
                    self.assertEqual(run.returncode, status, run.stdout + run.stderr)
                    self.assertEqual(run.stderr.splitlines(), ["pull --policy missing redis"])
                    self.assertEqual(run.stdout.splitlines(), [] if status else [
                        "pull --policy missing valkey", "up --pull never -d --wait --wait-timeout 120 redis redis-infra valkey",
                        "Redis disposable containers, networks and volumes: zero residue"])

    def test_single_service_pulls_retry_only_explicit_registry_limits(self):
        with tempfile.TemporaryDirectory(prefix="t2-pull-") as directory:
            work = Path(directory)
            for name, script in {
                "docker": r"""#!/bin/bash
while (( $# )); do
    case "$1" in
        -f)
            if [[ "$2" == - ]]; then
                overlay=$(cat)
                [[ $(grep '^  [^ ]' <<< "$overlay") == '  redis:' ]] || exit 97
                image=$(awk '/^    image:/ {print $2;exit}' <<< "$overlay")
            else
                image=$(awk '/^    image:/ {print $2;exit}' "$2")
            fi
            shift ;;
        config)
            [[ "$*" == "config --images $SERVICE" ]] || exit 98
            if [[ "$image" == "$REJECT"/* ]]; then echo "$image-changed"; else echo "$image"; fi
            exit 0 ;;
        pull)
            if [[ "$4" == "$SERVICE" ]]; then echo "$image" >> "$IMAGES"; fi
            echo "$*" >> "$CALLS"
            if [[ -n "$LIMIT_SERVICE" && "$4" != "$LIMIT_SERVICE" ]]; then exit 0; fi
            if [[ $(grep -Fxc "$*" "$CALLS") == 1 && -n "$FIRST" ]]; then
                echo "$FIRST" >&2
                exit 43
            fi
            if [[ "$SECOND" != 0 ]]; then echo 'toomanyrequests: Rate exceeded' >&2; fi
            exit "$SECOND" ;;
        up)
            if [[ "$*" == *" $SERVICE" ]]; then echo "$image" >> "$IMAGES"; fi
            echo "$*" >> "$CALLS"
            echo 'toomanyrequests: Rate exceeded' >&2
            exit 45 ;;
        down) echo "$*" >> "$CALLS"; exit 0 ;;
        ps|network|volume) exit 0 ;;
    esac
    shift
done
exit 99
""",
                "sleep": '#!/bin/sh\necho "sleep $1" >> "$CALLS"\n',
            }.items():
                tool = work / name
                tool.write_text(script)
                tool.chmod(0o755)
            calls = work / "calls"
            env = {"PATH": directory + os.pathsep + os.environ["PATH"], "CALLS": str(calls)}
            rate = "toomanyrequests: Rate exceeded"
            data = "Error response from daemon: toomanyrequests: Data limit exceeded"
            images = work / "images"
            env["IMAGES"] = str(images)
            for service, entry, args, pin in (
                ("redis", "redis-owned-fixture.sh", ["false"],
                 "7.2.13@sha256:37aa82f9fdff30517603b2e2c5376b34b106d353c2b508262260d3bb0d2c21ba"),
                ("postgres", "inference-postgres-gate.sh", [],
                 "15@sha256:74e110c41804365e3915fcc09d5e7a1eff50161aaa94d5da0e58e0cd75ae509c"),
            ):
                env["SERVICE"] = service
                primary = f"public.ecr.aws/docker/library/{service}:{pin}"
                hub = f"docker.io/library/{service}:{pin}"
                for error, second, retries, status in (
                    ("", 0, 0, 45), (rate, 0, 1, 45), (data, 0, 1, 45), (data, 44, 1, 44),
                    ("unauthorized: denied", 0, 0, 43), ("manifest unknown", 0, 0, 43),
                    ("digest mismatch", 0, 0, 43), ("toomanyrequests: unknown", 0, 0, 43),
                ):
                    with self.subTest(service=service, error=error, second=second):
                        calls.write_text("")
                        images.write_text("")
                        run = subprocess.run(["bash", str(ROOT / "scripts/test" / entry), *args],
                                             env=dict(env, FIRST=error, SECOND=str(second)),
                                             capture_output=True, text=True, timeout=10)
                        self.assertEqual(run.returncode, status, run.stderr)
                        expected = [primary] + ([hub] if retries else [])
                        if status == 45:
                            expected.append(expected[-1])
                        self.assertEqual(images.read_text().splitlines(), expected)
                        events = calls.read_text().splitlines()
                        pull = "pull --policy missing " + service
                        self.assertEqual(events.pop(0), pull)
                        if error:
                            self.assertIn(error, run.stderr)
                        if retries:
                            self.assertRegex(events.pop(0), r"^sleep ([5-9]|1[0-4])$")
                            self.assertEqual(events.pop(0), pull)
                        if status == 45:
                            self.assertEqual(events.pop(0), "up --pull never -d --wait " +
                                             ("--wait-timeout 120 redis" if service == "redis" else "postgres"))
                        self.assertEqual(events, ["down --volumes --remove-orphans"])

                for error, reject, status in ((data, "public.ecr.aws", 1), (rate, "docker.io", 1),
                                              (data + "\ndigest mismatch", "", 43)):
                    with self.subTest(service=service, reject=reject):
                        calls.write_text("")
                        images.write_text("")
                        run = subprocess.run(["bash", str(ROOT / "scripts/test" / entry), *args],
                                             env=dict(env, FIRST=error, SECOND="0", REJECT=reject),
                                             capture_output=True, text=True, timeout=10)
                        self.assertEqual(run.returncode, status, run.stderr)
                        self.assertIn(error, run.stderr)
                        self.assertEqual(images.read_text().splitlines(), [primary])
                        events = calls.read_text().splitlines()
                        if reject:
                            self.assertRegex(events.pop(1), r"^sleep ([5-9]|1[0-4])$")
                        self.assertEqual(events, [f"pull --policy missing {service}", "down --volumes --remove-orphans"])

            # Only the rate-limited image can be retried, even midway through core preparation.
            for error, second, expected in ((rate, 0, 0), (data, 44, 44), ("digest mismatch", 0, 43)):
                with self.subTest(core_error=error, second=second):
                    calls.write_text("")
                    run = subprocess.run(["bash", str(ROOT / "scripts/test/redis-owned-fixture.sh"),
                                          "--prepare-core-images"],
                                         env=dict(env, FIRST=error, SECOND=str(second), LIMIT_SERVICE="valkey"),
                                         capture_output=True, text=True, timeout=10)
                    self.assertEqual(run.returncode, expected, run.stderr)
                    self.assertIn(error, run.stderr)
                    events = calls.read_text().splitlines()
                    self.assertEqual(events[:2], ["pull --policy missing redis-cutover", "pull --policy missing valkey"])
                    rest = events[2:]
                    if error in (rate, data):
                        self.assertRegex(rest.pop(0), r"^sleep ([5-9]|1[0-4])$")
                        self.assertEqual(rest.pop(0), "pull --policy missing valkey")
                    self.assertEqual(rest, [] if expected else [
                        "pull --policy missing redis-infra", "pull --policy missing redis-core-source"])

    def test_core_redis_uses_same_pinned_source_for_pull_and_start(self):
        with tempfile.TemporaryDirectory(prefix="redis-infra-source-") as directory:
            work = Path(directory)
            scripts = work / "scripts/test"
            scripts.mkdir(parents=True)
            for name in ("common-redis-core-gate.sh", "redis-owned-fixture.sh", "t2-pull-image.sh",
                         "docker-compose.redis-t2.yml"):
                (scripts / name).write_bytes((ROOT / "scripts/test" / name).read_bytes())
            (scripts / "common-redis-core-contract.sh").write_text('echo "contract $*" >> "$CALLS"\n')
            # Do not run the source PG probe or a real Docker client in this offline test.
            tools = {
                "python3": 'if [[ "$1" == -m ]]; then echo pg-probe >> "$CALLS"; else echo fixture; fi',
                "sleep": 'echo "sleep $1" >> "$CALLS"',
                "docker": r"""
[[ "$1" == compose ]] || exit 0
source=ecr
while (( $# )); do
    case "$1" in
        -f)
            if [[ "$2" == - ]]; then
                source=hub
                overlay=$(cat)
                ref=$(awk '/image:/ {print $2;exit}' <<< "$overlay")
                if [[ -n "${OBSERVE:-}" ]]; then
                    [[ $(grep -c "image: $ref" <<< "$overlay") == 2 ]] || exit 94
                    grep -q '^  redis:$' <<< "$overlay" && grep -q '^  redis-infra:$' <<< "$overlay" || exit 95
                fi
            else
                ref=$(awk '/^  redis-infra:/ {found=1} found && /image:/ {print $2; exit}' "$2")
            fi
            shift 2 ;;
        config)
            [[ "$*" == 'config --images redis-infra' || "$*" == 'config --images redis' ]] || exit 91
            if [[ -n "${OBSERVE:-}" && "$3" == "${BAD_SERVICE:-}" ]]; then ref=unknown; fi
            if [[ "$BAD" == "$source" ]]; then ref="${ref%?}X"; fi
            echo "$ref"; exit 0 ;;
        pull|up)
            echo "$source $*" >> "$CALLS"
            if [[ "$*" == "pull --policy missing ${OBSERVE:-redis-infra}" ]]; then
                if [[ "$source" == ecr && -n "$FIRST" ]]; then echo "$FIRST" >&2; exit 43; fi
                if [[ "$source" == hub ]]; then exit "$SECOND"; fi
            fi
            exit 0 ;;
        exec) echo valkey_version:8.1.9; exit 0 ;;
        port|ps|down) exit 0 ;;
        *) shift ;;
    esac
done
exit 92
""",
            }
            for name, body in tools.items():
                (work / name).write_text("#!/bin/bash\nset -eu\n" + body + "\n")
                (work / name).chmod(0o755)
            calls = work / "calls"
            limited = (" redis-infra Pulling \n redis-infra Error toomanyrequests: Data limit exceeded\n"
                       "Error response from daemon: toomanyrequests: Data limit exceeded")
            for first, bad, second, expected in (
                ("", "", 0, 0), (limited, "", 0, 0), ("toomanyrequests: Rate exceeded", "", 0, 0),
                (limited, "", 44, 44), (limited, "ecr", 0, 1), (limited, "hub", 0, 1),
                ("digest mismatch", "", 0, 43), (limited + "\ndigest mismatch", "", 0, 43), ("unauthorized: denied", "", 0, 43),
                ("toomanyrequests: unknown", "", 0, 43),
            ):
                with self.subTest(first=first, bad=bad, second=second):
                    calls.write_text("")
                    env = dict(PATH=directory + os.pathsep + os.environ["PATH"], CALLS=str(calls),
                               FIRST=first, SECOND=str(second), BAD=bad, ADDP_SYSTEM_POSTGRES_TEST_DSN="fixture-only")
                    run = subprocess.run(["bash", str(scripts / "common-redis-core-gate.sh")],
                                         env=env, capture_output=True, text=True, timeout=10)
                    self.assertEqual(run.returncode, expected, run.stdout + run.stderr)
                    self.assertIn(first, run.stderr)
                    events = calls.read_text().splitlines()
                    self.assertEqual(events[:3], [f"ecr pull --policy missing {s}"
                                                   for s in ("redis-cutover", "valkey", "redis-infra")])
                    rest = events[3:]
                    if first and expected != 43:
                        self.assertRegex(rest.pop(0), r"^sleep ([5-9]|1[0-4])$")
                        if not bad:
                            self.assertEqual(rest.pop(0), "hub pull --policy missing redis-infra")
                    if expected:
                        self.assertEqual(rest, [])
                        continue
                    source = "hub" if first else "ecr"
                    self.assertEqual(rest, [
                        "ecr pull --policy missing redis-core-source",
                        "ecr up --pull never -d --wait --wait-timeout 120 redis-cutover valkey",
                        "contract --cutover",
                        "ecr up --pull never -d --wait --wait-timeout 120 valkey",
                        "contract --client-only",
                        f"{source} up --pull never -d --wait --wait-timeout 120 redis-infra",
                        "ecr up --pull never -d redis-core-source",
                        "pg-probe", "contract ",
                    ])

            for error, bad_service, second, expected in (
                (limited, "", 0, 0), (limited, "", 44, 44), (limited, "redis", 0, 1),
                (limited, "redis-infra", 0, 1), ("unauthorized: denied", "", 0, 43),
            ):
                with self.subTest(observation=error, bad_service=bad_service, second=second):
                    calls.write_text("")
                    env = dict(PATH=directory + os.pathsep + os.environ["PATH"], CALLS=str(calls), FIRST=error,
                               SECOND=str(second), OBSERVE="redis", BAD="", BAD_SERVICE=bad_service,
                               ADDP_REDIS_OBSERVATION_T2="1")
                    run = subprocess.run(["bash", str(scripts / "redis-owned-fixture.sh"), "true"], env=env,
                                         capture_output=True, text=True, timeout=10)
                    self.assertEqual(run.returncode, expected, run.stderr)
                    self.assertIn(error, run.stderr)
                    events = calls.read_text().splitlines()
                    self.assertEqual(events.pop(0), "ecr pull --policy missing redis")
                    if error == limited:
                        self.assertRegex(events.pop(0), r"^sleep ([5-9]|1[0-4])$")
                        if not bad_service:
                            self.assertEqual(events.pop(0), "hub pull --policy missing redis")
                    self.assertEqual(events, [] if expected else [
                        "hub pull --policy missing valkey",
                        "hub up --pull never -d --wait --wait-timeout 120 redis redis-infra valkey"])

    def test_missing_pg_configuration_fails_before_docker(self):
        env=dict(os.environ);env.pop("ADDP_SYSTEM_POSTGRES_TEST_DSN",None)
        run=subprocess.run(["bash",str(ROOT/"scripts/test/common-redis-core-gate.sh")],env=env,capture_output=True,text=True)
        self.assertNotEqual(run.returncode,0)
        self.assertIn("disposable System IAM PostgreSQL",run.stderr)

if __name__=="__main__": unittest.main()
