"""Deterministic ownership and failure-cleanup checks for the OceanBase gate."""

from contextlib import redirect_stdout
from importlib import import_module
import io
import json
import os
from pathlib import Path
import runpy
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import patch


ROOT = Path(__file__).resolve().parents[2]
ENTRY = ROOT / "scripts/test/platform-oceanbase-cluster.sh"


class PlatformOceanBaseClusterTest(unittest.TestCase):
    def test_odp_fixture_enables_session_configuration_required_by_migration_locks(self):
        stage = ENTRY.read_text().split("  http_sql_port=2881\n", 1)[1].split("\n  stage=system-http\n", 1)[0]
        script = """
work=$1
http_mode=odp-failover
label=owned
nodes=(first second third)
addresses=(192.0.2.10 192.0.2.11 192.0.2.12)
runtime_user=system_runtime
system_runtime_password=fixture
printf 'oceanbase\\n' >"$work/version.txt"
sys_sql() { cat >/dev/null; }
docker() {
    case "$1" in
        image) test "$2" = inspect ;;
        run)
            printf '%s\\n' "$@" >"$work/odp-run.txt"
            echo proxy
            ;;
        exec) echo oceanbase ;;
        *) return 11 ;;
    esac
}
"""
        with tempfile.TemporaryDirectory() as directory:
            run = subprocess.run(["bash", "-euo", "pipefail", "-c", script + stage, "odp", directory],
                                 text=True, capture_output=True, timeout=8)
            self.assertEqual(run.returncode, 0, run.stderr)
            arguments = (Path(directory) / "odp-run.txt").read_text().splitlines()
            options = {value for previous, value in zip(arguments, arguments[1:]) if previous == "-e"}
            self.assertIn("ODP_PROXY_ID=1", options)
            self.assertIn("ODP_CLIENT_SESSION_ID_VERSION=2", options)
            self.assertIn("ODP_ENABLE_SINGLE_LEADER_NODE_ROUTING=false", options)

    def test_restore_checks_each_log_stream_on_the_target_tenant(self):
        stage = ENTRY.read_text().split("check_log_streams() {", 1)[1].split('\n}\ncheck_log_streams', 1)[0]
        script = """
work=$1
sys_sql() {
    [[ $3 == *"WHERE TENANT_ID=1004 "* ]] || return 12
    cat "$work/locations"
}
check_log_streams() {
""" + stage + """
}
check_log_streams 1004 "$work/out"
"""
        with tempfile.TemporaryDirectory() as work:
            directory = Path(work)
            (directory / "servers.tsv").write_text("".join(f"ip{i}\taddpz{i}\tACTIVE\n" for i in (1, 2, 3)))
            rows = "".join(f"1\taddpz{i}\tip{i}\t{'LEADER' if i == 1 else 'FOLLOWER'}\t3\tFULL\n" for i in (1, 2, 3))
            for sample in (rows, "", rows.replace("FULL", "READONLY"), rows.replace("LEADER", "FOLLOWER"),
                           rows.replace("addpz2", "addpz1"), rows + rows.splitlines(True)[0].replace("1\t", "2\t", 1)):
                (directory / "locations").write_text(sample)
                run = subprocess.run(["bash", "-eu", "-c", script, "_", work], text=True, capture_output=True)
                self.assertEqual(run.returncode == 0, sample == rows, run.stderr)

    def test_restore_requires_fresh_backup_exact_point_and_isolated_writes(self):
        stage = ENTRY.read_text().split("  stage=restore-baseline\n", 1)[1].split("\nfi\n\nstage=failover", 1)[0]
        stubs = r"""
work=$1 fault=$2 tenant=1002 http_mode=1 runtime_password=runtime
if [[ $fault == full || $fault == column || $fault == definition ]]; then
    for layout in row column hybrid; do echo original >"$work/$layout-ddl.txt"; done
    http_mode=all-owners
    owners=(system common meta gateway inference workbench manager security orchestrator monitor standard
            model service asset catalog graph ontology develop quality transfer agent copilot)
fi
check_log_streams() { [[ "$1" == 1004 && "$2" == "$work/restored-log-streams.tsv" ]]; }
sleep() { SECONDS=$((SECONDS+1201)); }
sys_sql() {
    echo "$3" >> "$work/sys"
    case "$3" in
      *"SELECT COUNT"*) if [[ $fault == occupied ]]; then echo 1; else echo 0; fi ;;
      *CREATE*|*'ALTER SYSTEM'*) ;;
      *CDB_OB_ARCHIVELOG*) if [[ $fault == archive ]]; then echo INTERRUPTED; else echo DOING; fi ;;
      *CDB_OB_BACKUP_JOB_HISTORY*)
        case $fault in
          nojob) return 0 ;;
          sqlerror) return 7 ;;
          failed) printf '1\t-4000\tON\n' ;;
          nolog) printf '1\t0\tOFF\n' ;;
          *) printf '1\t0\tON\n' ;;
        esac ;;
      *CDB_OB_BACKUP_SET_FILES*) echo 1777777777777777777 ;;
      *CDB_OB_RESTORE_HISTORY*)
        local target=1004 source=1002 scn=1777777777777777777 status=SUCCESS
        case $fault in
          source) source=1006 ;;
          same) target=1002 ;;
          scn) scn=1777777777777777778 ;;
          failedrestore) status=FAILED ;;
        esac
        printf '%s\t%s\t%s\t%s\n' "$target" "$source" "$scn" "$status" ;;
      *"SELECT TENANT_ROLE"*) if [[ $fault == role ]]; then echo PRIMARY; else echo STANDBY; fi ;;
      *"SELECT TENANT_ID"*) if [[ $fault == wrongid ]]; then echo 1008; else echo 1004; fi ;;
      *) return 8 ;;
    esac
}
sql() {
    local q="${!#}"
    echo "$q" >> "$work/tenant"
    case "$q" in
      *'FROM principals'*)
        [[ $q == *"b.id=18"* && $q == *"a.status='revoked'"* && $q == *"t.role_key='tenant.administrator'"* ]] || return 13
        if [[ $fault == iam && $1 == 2 ]]; then return 0; fi
        printf '19\t5\t9\t31\n' ;;
      *information_schema*)
        if [[ $http_mode == all-owners ]]; then printf '%s\n' "${owners[@]}" | LC_ALL=C sort
        else printf 'common\ngateway\nsystem\n'; fi ;;
      *startup_schema_revision*)
        if [[ $http_mode == all-owners ]]; then
          for db in "${owners[@]}"; do
            [[ $q == *"FROM \`$db\`.startup_schema_revision"* ]] || return 14
            printf '%s\towner\t1\t0\n' "$db"
          done
          return
        fi
        printf 'common\tcommon\t3\t0\ngateway\tgateway\t1\t0\n'
        if [[ $fault == pending ]]; then printf 'system\tiam\t36\t37\n'
        elif [[ $fault == revision && $1 == 1 ]]; then printf 'system\tiam\t35\t0\n'
        else printf 'system\tiam\t36\t0\n'; fi ;;
      *"SHOW CREATE TABLE layout_"*)
        if [[ $fault == definition && $q == *layout_hybrid* ]]; then echo changed; else echo original; fi ;;
      *"SUM(amount) FROM layout_"*)
        if [[ $fault == column && $q == *layout_column* ]]; then echo 0
        else printf '4\t12.10\n'; fi ;;
      *"FORCE INDEX (uk_probe_ref)"*) if [[ $fault != index ]]; then echo 101; fi ;;
      *"SELECT ref,payload"*)
        [[ "$2" == addp_runtime@addp_drill && "$3" == runtime ]] || return 11
        printf 'before\t101\n'
        if [[ $fault == late ]]; then printf 'source_only\t303\n'; fi
        if [[ $1 == 2 && $fault != lost ]]; then printf 'target_only\t404\n'; fi ;;
      *CREATE*|*'ALTER SYSTEM'*|*INSERT*) ;;
      *) return 10 ;;
    esac
}
runtime_sql() {
  if [[ $1 == 2 ]]; then
    printf 'before\t101\nsource_only\t303\n'
    if [[ $fault == leak ]]; then printf 'target_only\t404\n'; fi
  fi
}
"""
        event = dict(result="passed", tenant_id=2, principal_id=19, membership_id=9,
                     revoked_assignment_id=31, authorization_version_after=5, administrator_assignment_id=18)
        for fault in ("pass", "occupied", "archive", "nojob", "sqlerror", "failed", "nolog", "same",
                      "scn", "source", "failedrestore", "role", "wrongid", "pending", "revision",
                      "iam", "index", "full", "column", "definition", "late", "lost", "leak", "no-http"):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as work:
                d = Path(work)
                (d / "http-oauth.jsonl").write_text('{"http": 401}\n' + ("" if fault == "no-http" else json.dumps(event)))
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", stubs + stage, "_", work, fault],
                                     capture_output=True, text=True, timeout=10)
                self.assertEqual(run.returncode == 0, fault in ("pass", "full"), run.stdout + run.stderr)
                ledger = (d / "sys").read_text()
                if fault in ("occupied", "archive", "nojob", "sqlerror", "failed", "nolog", "no-http", "pending"):
                    self.assertNotIn("ALTER SYSTEM RESTORE", ledger)
                if fault in ("same", "scn", "source", "failedrestore", "role"):
                    self.assertNotIn("ACTIVATE", ledger)
                if fault == "full":
                    for layout in ("row", "column", "hybrid"):
                        self.assertTrue((d / ("restored-" + layout + ".tsv")).is_file())
                if fault == "pass":
                    self.assertIn("BACKUP DATABASE PLUS ARCHIVELOG", (d / "tenant").read_text())
                    self.assertIn("UNTIL SCN=1777777777777777777", ledger)
                    self.assertEqual(ledger.count("ACTIVATE STANDBY TENANT addp_drill"), 1)
                    self.assertEqual(len(list(d.glob("restored-iam-*.tsv"))), 3)

    def test_second_observer_failure_removes_only_owned_resources(self):
        with tempfile.TemporaryDirectory() as directory:
            work = Path(directory).resolve()
            docker = work / "docker"
            docker.write_text(f"#!{sys.executable}\n" + """
import json
import os
from pathlib import Path
import sys

args = sys.argv[1:]
with Path(os.environ["DOCKER_CALLS"]).open("a") as log:
    log.write(json.dumps(args) + "\\n")

if args[0] == "compose":
    print("oceanbase/oceanbase-ce:4.4.2-lts@sha256:" + "a" * 64)
elif args[:2] == ["volume", "create"]:
    Path(os.environ["TMPDIR"], "vol_label").write_text(args[-1].split("=")[1])
    print("a" * 64)
elif args[:2] == ["volume", "inspect"]:
    if os.environ.get("FOREIGN_VOLUME"):
        print("unowned")
    else:
        print(Path(os.environ["TMPDIR"], "vol_label").read_text())
elif args[:2] == ["network", "create"]:
    print("owned-network")
elif args[:2] == ["image", "inspect"] and "--format" in args:
    print("arm64")
elif args[0] == "create":
    print("owned-iam-builder")
elif args[:3] == ["start", "-a", "owned-iam-builder"]:
    if os.environ.get("SIMULATE_IAM_BUILD_FAILURE") == "1":
        sys.exit(45)
    output, = Path(os.environ["TMPDIR"]).glob("addp-oceanbase-platform.*")
    for name in ("iam.test", "migration.test", "server.test"):
        binary = output / name
        binary.touch()
        binary.chmod(0o700)
elif args[0] == "run":
    if args[args.index("--name") + 1].endswith("-2"):
        sys.exit(42)
    print("owned-node")
elif args[0] == "inspect":
    print("true" if "State.Running" in args[2] else "192.0.2.5")
""")
            docker.chmod(0o700)
            go = work / "go"
            go.write_text("#!/bin/sh\n"
                          "test \"$GOOS/$GOARCH:$CGO_ENABLED:$GOWORK:$1:$2:$3\" = "
                          "'linux/arm64:0:off:test:-c:-o' || exit 13\n"
                          "case \"$5\" in ./schema|./execution) touch \"$4\" ;; *) exit 14 ;; esac\n")
            go.chmod(0o700)
            calls = work / "docker-calls.jsonl"
            env = dict(os.environ, PATH=f"{work}:{os.environ['PATH']}", TMPDIR=str(work), DOCKER_CALLS=str(calls),
                       ADDP_BUILD_GOMODCACHE=str(work / "modules"), ADDP_BUILD_GOCACHE=str(work / "build-cache"))
            result = subprocess.run(
                ["bash", ENTRY], cwd=work, text=True, capture_output=True,
                env=env,
            )
            self.assertEqual(result.returncode, 42, result.stderr)
            evidence, = work.glob("addp-oceanbase-platform.*")
            self.assertIn("stage=bootstrap\nexit=42\ncleanup=passed\n", (evidence / "summary.txt").read_text())
            commands = [json.loads(line) for line in calls.read_text().splitlines()]
            network, = [args for args in commands if args[:2] == ["network", "create"]]
            self.assertIn("--internal", network)
            builder, = [args for args in commands if args[0] == "create"]
            self.assertIn("linux/arm64", builder)
            self.assertIn("CGO_ENABLED=1", builder)
            self.assertIn("GOTOOLCHAIN=local", builder)
            self.assertIn("golang:1.24.2-bookworm@sha256:79390b5e5af9ee6e7b1173ee3eac7fadf6751a545297672916b59bfa0ecf6f71", builder)
            self.assertIn(f"{ROOT}:/workspace:ro", builder)
            self.assertIn(f"{work}/modules:/go/pkg/mod", builder)
            self.assertIn(f"{work}/build-cache:/root/.cache/go-build", builder)
            self.assertTrue(all("ADDP_DATABASE_" not in arg for arg in builder))
            self.assertEqual(builder[-5:], ["-o", "/acceptance/", "./internal/iam", "./internal/migration", "./cmd/server"])
            for args in [args for args in commands if args[0] == "run"]:
                self.assertEqual(args[args.index("--network") + 1], "owned-network")
                self.assertNotIn("-p", args)
                self.assertNotIn("--publish", args)
            self.assertEqual([args for args in commands if args[0] == "rm"],
                             [["rm", "-v", "owned-iam-builder"], ["rm", "-fv", "owned-node"]])
            self.assertEqual([args for args in commands if args[:2] == ["network", "rm"]],
                             [["network", "rm", "owned-network"]])

            for foreign in ("", "1"):
                calls.unlink()
                directory = work / ("foreign" if foreign else "owned")
                directory.mkdir()
                restore_env = dict(env, TMPDIR=str(directory), ADDP_TEST_OCEANBASE_SYSTEM_HTTP="1", ADDP_TEST_OCEANBASE_RESTORE="1",
                                   FOREIGN_VOLUME=foreign)
                result = subprocess.run(["bash", ENTRY], cwd=work, text=True, capture_output=True, env=restore_env)
                self.assertEqual(result.returncode, 1 if foreign else 42, result.stdout + result.stderr)
                commands = [json.loads(line) for line in calls.read_text().splitlines()]
                self.assertEqual([args for args in commands if args[:2] == ["volume", "rm"]],
                                 [] if foreign else [["volume", "rm", "a" * 64]])
                runs = [args for args in commands if args[0] == "run"]
                self.assertEqual(len(runs), 2)
                for args in runs:
                    self.assertIn("a" * 64 + ":/addp-drill", args)

            calls.unlink()
            result = subprocess.run(["bash", ENTRY], cwd=work, text=True, capture_output=True,
                                    env=dict(env, SIMULATE_IAM_BUILD_FAILURE="1"))
            self.assertEqual(result.returncode, 45, result.stderr)
            build_failure, = [path for path in work.glob("addp-oceanbase-platform.*") if path != evidence]
            self.assertIn("stage=compile-iam\nexit=45\ncleanup=passed\n", (build_failure / "summary.txt").read_text())
            commands = [json.loads(line) for line in calls.read_text().splitlines()]
            self.assertFalse(any(args[:2] == ["network", "create"] for args in commands))
            self.assertEqual([args for args in commands if args[0] == "rm"], [["rm", "-fv", "owned-iam-builder"]])

    def test_schema_discovery_requires_exact_pass_before_runtime(self):
        stage = ENTRY.read_text().split("\nstage=common-discovery\n", 1)[1].split("\nstage=common-install\n", 1)[0]
        script = """
work=$1
result=$2
nodes=(first)
observer_home=/root/platform-ob
common_env=(-e ADDP_TEST_OCEANBASE_COMMON=1)
deployment_password=fixture
docker() { echo "--- $result (0.01s)"; }
"""
        for result in ("SKIP: TestOceanBaseSchemaDiscovery", "PASS: TestOceanBaseSchemaDiscoveryExtra",
                       "PASS: TestOceanBaseSchemaDiscovery"):
            with self.subTest(result=result), tempfile.TemporaryDirectory() as directory:
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", script + stage, "discovery", directory, result],
                                     text=True, capture_output=True)
                self.assertEqual(run.returncode == 0, result == "PASS: TestOceanBaseSchemaDiscovery", run.stderr)

    def test_leader_failure_requires_live_transaction_and_no_partial_writes(self):
        stage = ENTRY.read_text().split("\nstage=failover\n", 1)[1]
        fixture = r"""
work=$1
scenario=$2
nodes=(one two three)
addresses=(192.0.2.1 192.0.2.2 192.0.2.3)
locations=locations
tenant=1002
iam_fault_node=
tx_pid=
trap 'if [[ -n "$tx_pid" ]]; then exec 9>&-; kill "$tx_pid" 2>/dev/null || true; wait "$tx_pid" || true; fi' EXIT
if [[ "$scenario" == http ]]; then iam_fault_node=1; iam_new_node=0; fi
sys_sql() {
  if [[ "$3" == locations ]]; then
    printf '1\t2\tp0\t1001\tz2\t192.0.2.2\tLEADER\tFULL\tuk_probe_ref\n'
  elif [[ -f "$work/stopped" || "$scenario" == moved ]]; then
    echo 192.0.2.1
  else
    echo 192.0.2.2
  fi
}
docker() {
  case "$*" in
    "stop --time 1 two") touch "$work/stopped";;
    "inspect --format {{.State.Running}} two") if [[ "$scenario" == still_alive ]]; then echo true; else echo false; fi;;
    *) exit 72;;
  esac
}
runtime_sql() {
  if [[ "$2" == --unbuffered ]]; then
    test "$1" = 1 && test "$3" = --skip-reconnect || exit 71
    while IFS= read -r statement; do
      echo "$statement" >>"$work/sent"
      case "$statement" in
        'SELECT ref,payload'*)
          if [[ "$scenario" == disconnected ]]; then exit 12; fi
          printf 'after\t404\nbefore\t303\n';;
        "SELECT 'pending'"*)
          printf 'pending\t404\n'
          while [[ ! -e "$work/stopped" ]]; do sleep 0.02; done
          if [[ "$scenario" == normal ]]; then return 0; fi
          return 137;;
      esac
    done
    return 0
  fi
  case "$3" in
    *"INSERT INTO index_probe VALUES (1,3,'control',505)")
      test "$1" = 0 && test "$scenario" != http && [[ "$3" == SELECT* ]] || exit 76
      printf '86400000000\t10000000\t-1\tSTRONG\n'
      touch "$work/control";;
    *"INSERT INTO index_probe VALUES (1,2,'after',202)")
      test "$1" = 0
      echo attempt >>"$work/attempts"
      if [[ "$scenario" != http ]]; then
        [[ "$3" == "SET SESSION ob_trx_timeout=90000000, ob_query_timeout=90000000, ob_trx_lock_timeout=90000000;"* ]] || exit 74
        if [[ "$scenario" == blocked ]]; then echo 'ERROR 1205' >&2; return 1; fi
        printf '90000000\t90000000\t90000000\n'
      else
        [[ "$3" == "INSERT INTO"* ]] || exit 75
      fi
      touch "$work/reused";;
    "INSERT INTO index_probe VALUES (2,3,'after',303)")
      echo "ERROR 1062 uk_probe_ref" >&2; return 1;;
    *"PRIMARY"*)
      test "$1" = 0
      if [[ "$scenario" == dirty_update ]]; then printf 'before\t303\n'; else printf 'before\t101\n'; fi;;
    *"uk_probe_ref"*)
      test "$1" = 2
      if [[ -e "$work/reused" ]]; then printf 'after\t202\n'
      elif [[ "$scenario" == dirty_read || ( "$scenario" == leaked_index && -e "$work/stopped" ) ]]; then
        printf 'after\t404\n'
      fi
      printf 'before\t101\n'
      if [[ -e "$work/control" && "$scenario" != missing_control ]]; then printf 'control\t505\n'; fi;;
    *) exit 73;;
  esac
}
"""
        for case in ("pass", "moved", "disconnected", "dirty_read", "still_alive", "normal", "dirty_update", "leaked_index", "missing_control", "blocked", "http"):
            with self.subTest(case=case), tempfile.TemporaryDirectory() as directory:
                work = Path(directory)
                result = subprocess.run(["bash", "-euo", "pipefail", "-c", fixture + stage, "leader", directory, case],
                                        capture_output=True, text=True, timeout=8)
                self.assertEqual(result.returncode == 0, case in ("pass", "http"), result.stderr)
                self.assertEqual((work / "stopped").exists(), case in ("pass", "still_alive", "normal", "dirty_update", "leaked_index", "missing_control", "blocked"))
                if case in ("pass", "blocked", "http"):
                    self.assertEqual((work / "attempts").read_text().splitlines(), ["attempt"])
                if case == "missing_control":
                    self.assertFalse((work / "attempts").exists())
                if case == "blocked":
                    self.assertIn("ERROR 1205", result.stderr)
                self.assertEqual((work / "reused").exists(), case in ("pass", "http"))
                if case == "pass":
                    stamps = [line.split() for line in (work / "inflight-timing.tsv").read_text().splitlines()]
                    self.assertEqual([key for key, _ in stamps], ["stop", "stopped", "elected", "read", "control", "confirmed", "written"])
                    times = [int(t) for _, t in stamps]
                    self.assertEqual(times, sorted(times))
                    statements = (work / "sent").read_text()
                    self.assertIn("START TRANSACTION;", statements)
                    self.assertIn("UPDATE index_probe SET payload=303 WHERE shard=0 AND id=1;", statements)
                    self.assertIn("INSERT INTO index_probe VALUES (1,2,'after',404);", statements)
                    self.assertNotIn("COMMIT", statements)
                    self.assertNotIn("ROLLBACK", statements)
                    self.assertEqual((work / "inflight-client-exit.txt").read_text().strip(), "137")
                if case == "http":
                    self.assertFalse((work / "sent").exists())

    def test_claim_uses_two_node_addresses_and_requires_the_exact_case_to_pass(self):
        stage = ENTRY.read_text().split("\nstage=claim\n", 1)[1].split("\nstage=system-iam-principal-locks\n", 1)[0]
        env = os.environ.copy()
        env.pop("ADDP_DATABASE_DEPLOY_PASSWORD", None)
        env.pop("ADDP_DATABASE_RUNTIME_PASSWORD", None)
        script = """
root=$1
work=$2
result=$3
nodes=(first-observer second-observer third-observer)
addresses=(192.0.2.10 192.0.2.11 192.0.2.12)
observer_home=/root/platform-ob
sys_sql() { cat >"$work/sys.sql"; }
sql() {
    if [[ "${4:-}" == -e ]]; then
        test "$5" = "SET SESSION time_zone='Asia/Shanghai'; SELECT @@session.time_zone"
        printf '%s\\n' "$1" >>"$work/timezone-queries.txt"
        if [[ "$result" == WRONG_ZONE && "$1" == 1 ]]; then echo UTC; return; fi
        if [[ "$result" == WRONG_ERROR && "$1" == 1 ]]; then echo "ERROR 1045 (28000): denied" >&2; return 1; fi
        if [[ "$1" == 1 && ( "$result" == TIMEOUT || ( "$result" == RETRY && ! -e "$work/waited" ) ) ]]; then
            echo "ERROR 1298 (HY000): Unknown or incorrect time zone 'Asia/Shanghai'" >&2
            return 1
        fi
        echo Asia/Shanghai
    else
        test "$*" = '0 root@addp_platform '
        cat >>"$work/tenant.sql"
    fi
}
sleep() {
    test "$1" = 2
    touch "$work/waited"
    if [[ "$result" == TIMEOUT ]]; then SECONDS=$((SECONDS + 60)); fi
}
docker() {
    printf '%s\\n' "$*" >>"$work/docker.txt"
    case "$*" in
        *'-test.run ^TestOceanBaseSchemaDiscovery$'*)
            test -n "${ADDP_DATABASE_DEPLOY_PASSWORD:-}" && test -z "${ADDP_DATABASE_RUNTIME_PASSWORD:-}"
            printf -- '--- PASS: TestOceanBaseSchemaDiscovery (0.01s)\\n'
            ;;
        *'-test.run ^TestOceanBaseCommonInstallation$'*)
            test -n "${ADDP_DATABASE_DEPLOY_PASSWORD:-}" && test -z "${ADDP_DATABASE_RUNTIME_PASSWORD:-}"
            printf -- '--- PASS: TestOceanBaseCommonInstallation (0.01s)\\n'
            ;;
        *'-test.run ^TestOceanBaseCommonRuntime$'*)
            test -n "${ADDP_DATABASE_RUNTIME_PASSWORD:-}" && test -z "${ADDP_DATABASE_DEPLOY_PASSWORD:-}"
            printf -- '--- PASS: TestOceanBaseCommonRuntime (0.01s)\\n'
            if [[ "$*" == *'ADDP_TEST_OCEANBASE_COMMON_PHASE=ready'* ]]; then
                for outcome in {claim,renew,complete}_{rolled_back,committed}; do
                    conclusion=PASS
                    if [[ "$result" = "$outcome" ]]; then conclusion=SKIP; fi
                    printf -- '        --- %s: TestOceanBaseCommonRuntime/worker_commit_recovery/%s (0.01s)\\n' "$conclusion" "$outcome"
                done
            fi
            ;;
        *'-test.run ^TestOceanBaseExecutionIDBackfill$'*)
            test -n "${ADDP_DATABASE_RUNTIME_PASSWORD:-}" && test -z "${ADDP_DATABASE_DEPLOY_PASSWORD:-}"
            if [[ "$result" == SKIP_IDS ]]; then
                echo '--- SKIP: TestOceanBaseExecutionIDBackfill (0.01s)'
            else
                echo '--- PASS: TestOceanBaseExecutionIDBackfill (0.01s)'
            fi
            ;;
        *'-test.run ^TestOceanBaseClaimSkipsLockedHead$'*)
            test -n "$ADDP_DATABASE_RUNTIME_PASSWORD"
            if [[ "$result" == SKIP ]]; then result=SKIP; else result=PASS; fi
            printf -- '--- %s: TestOceanBaseClaimSkipsLockedHead (0.01s)\\n' "$result"
            ;;
    esac
}
"""
        for result in ("PASS", "SKIP", "SKIP_IDS", "WRONG_ZONE", "RETRY", "TIMEOUT", "WRONG_ERROR"):
            with self.subTest(result=result), tempfile.TemporaryDirectory() as directory:
                work = Path(directory)
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", script + stage, "claim", ROOT, work, result],
                                     text=True, capture_output=True, env=env)
                self.assertEqual(run.returncode == 0, result in ("PASS", "RETRY"), run.stderr)
                system_sql = (work / "sys.sql").read_text()
                self.assertIn("SET SESSION ob_query_timeout=100000000;", system_sql)
                self.assertIn("module=timezone tenant='addp_platform' infile='etc/'", system_sql)
                self.assertIn("ob_tcp_invited_nodes='127.0.0.1,::1,192.0.2.10'", system_sql)
                timezones = (work / "claim-timezone.tsv").read_text().splitlines()
                if result == "WRONG_ZONE":
                    self.assertEqual(timezones, ["192.0.2.10\tAsia/Shanghai", "192.0.2.11\tUTC"])
                    self.assertFalse((work / "claim.log").exists())
                    continue
                if result in ("RETRY", "TIMEOUT", "WRONG_ERROR"):
                    first_error = (work / "claim-timezone-1.first-error").read_text()
                    queries = (work / "timezone-queries.txt").read_text().splitlines()
                    if result == "WRONG_ERROR":
                        self.assertIn("ERROR 1045", first_error)
                        self.assertEqual(queries, ["0", "1"])
                        self.assertFalse((work / "waited").exists())
                        self.assertFalse((work / "claim.log").exists())
                        continue
                    self.assertIn("ERROR 1298", first_error)
                    self.assertTrue((work / "waited").exists())
                    if result == "TIMEOUT":
                        self.assertIn("within 60s", run.stderr)
                        self.assertEqual(queries, ["0", "1", "1"])
                        self.assertFalse((work / "claim.log").exists())
                        continue
                    self.assertEqual(queries, ["0", "1", "1", "2"])
                self.assertEqual(timezones, [f"192.0.2.{node}\tAsia/Shanghai" for node in (10, 11, 12)])
                sql = (work / "tenant.sql").read_text()
                self.assertIn("CREATE DATABASE common;", sql)
                self.assertNotIn("CREATE TABLE IF NOT EXISTS common.task_executions", sql)
                self.assertIn("GRANT ALL ON common.* TO 'addp_common_deploy'@'192.0.2.10';", sql)
                self.assertIn("GRANT SELECT, INSERT, UPDATE, DELETE ON common.* TO 'addp_common_runtime'@'192.0.2.10';", sql)
                calls = (work / "docker.txt").read_text().splitlines()
                ids, = [call for call in calls if "TestOceanBaseExecutionIDBackfill" in call]
                self.assertIn("ADDP_TEST_OB_ID_HOSTS=192.0.2.10,192.0.2.11,192.0.2.12", ids)
                self.assertIn("ADDP_DATABASE_RUNTIME_USER=addp_common_runtime@addp_platform", ids)
                self.assertNotIn("ADDP_DATABASE_DEPLOY_", ids)
                if result == "SKIP_IDS":
                    self.assertFalse((work / "claim.log").exists())
                    continue
                self.assertIn("GRANT SELECT, INSERT, UPDATE, DELETE ON common.task_executions TO 'addp_claim'@'192.0.2.10';", sql)
                common_calls = [call for call in calls if "ADDP_TEST_OCEANBASE_COMMON_PHASE=" in call]
                self.assertEqual(len(common_calls), 5)
                for phase, call in zip(("interrupt", "pending", "prepare", "discovery", "ready"), common_calls, strict=True):
                    self.assertIn(f"ADDP_TEST_OCEANBASE_COMMON_PHASE={phase}", call)
                    self.assertIn("ADDP_TEST_OCEANBASE_COMMON_HOSTS=192.0.2.10,192.0.2.11,192.0.2.12", call)
                    if phase in ("interrupt", "prepare", "discovery"):
                        self.assertIn("ADDP_DATABASE_DEPLOY_USER=addp_common_deploy@addp_platform", call)
                        self.assertNotIn("ADDP_DATABASE_RUNTIME_", call)
                    else:
                        self.assertIn("ADDP_DATABASE_RUNTIME_USER=addp_common_runtime@addp_platform", call)
                        self.assertNotIn("ADDP_DATABASE_DEPLOY_", call)
                        self.assertIn("ADDP_TEST_OB_SECOND=192.0.2.11", call)
                claim, = [call for call in calls if "ADDP_TEST_OCEANBASE_CLAIM=1" in call]
                self.assertIn("ADDP_TEST_OB_FIRST=192.0.2.10 -e ADDP_TEST_OB_SECOND=192.0.2.11", claim)
                self.assertIn("ADDP_DATABASE_RUNTIME_PASSWORD first-observer /root/platform-ob/oceanbase-claim.test", claim)
                self.assertNotIn("ADDP_DATABASE_DEPLOY_", claim)

        for operation in ("claim", "renew", "complete"):
            for outcome in ("rolled_back", "committed"):
                name = f"{operation}_{outcome}"
                with self.subTest(skipped=name), tempfile.TemporaryDirectory() as directory:
                    run = subprocess.run(["bash", "-euo", "pipefail", "-c", script + stage, "claim", ROOT, directory, name],
                                         text=True, capture_output=True, env=env)
                    self.assertNotEqual(run.returncode, 0)
                    self.assertIn(f"--- SKIP: TestOceanBaseCommonRuntime/worker_commit_recovery/{name} ",
                                  (Path(directory) / "common-ready.log").read_text())
                    self.assertFalse((Path(directory) / "claim.log").exists())

    def test_iam_uses_exact_ddl_and_requires_both_revocation_cases_to_pass(self):
        stage = ENTRY.read_text().split("\nstage=system-iam-principal-locks\n", 1)[1].split("\nstage=system-iam-tenant-revocation\n", 1)[0]
        script = """
root=$1
work=$2
result=$3
nodes=(first-observer second-observer third-observer)
addresses=(192.0.2.10 192.0.2.11 192.0.2.12)
observer_home=/root/platform-ob
sql() {
    test "$*" = '0 root@addp_platform '
    cat >>"$work/tenant.sql"
}
docker() {
    printf '%s\\n' "$*" >>"$work/docker.txt"
    if [[ "$1" = exec ]]; then
        test -n "$ADDP_DATABASE_RUNTIME_PASSWORD"
        test -z "${ADDP_DATABASE_DEPLOY_PASSWORD:-}"
        printf -- '--- PASS: TestOceanBasePrincipalAuthorizationLocks (0.01s)\\n'
        printf -- '    --- PASS: TestOceanBasePrincipalAuthorizationLocks/direct_write_false (0.01s)\\n'
        printf -- '    --- %s: TestOceanBasePrincipalAuthorizationLocks/direct_write_true (0.01s)\\n' "$result"
    fi
}
"""
        for result in ("PASS", "SKIP"):
            with self.subTest(result=result), tempfile.TemporaryDirectory() as directory:
                work = Path(directory)
                env = os.environ.copy()
                env.pop("ADDP_DATABASE_DEPLOY_PASSWORD", None)
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", script + stage, "iam", ROOT, work, result],
                                     text=True, capture_output=True, env=env)
                self.assertEqual(run.returncode == 0, result == "PASS", run.stderr)
                ddl = (work / "tenant.sql").read_text()
                self.assertIn("CREATE DATABASE system;", ddl)
                self.assertIn("GRANT SELECT, INSERT, UPDATE, DELETE ON system.* TO 'addp_iam_runtime'@'192.0.2.10';", ddl)
                migrations = ROOT / "system/backend/internal/migration"
                expected_files = ("mysql_iam/001_principals.sql",
                                  "oceanbase_iam/001_principal_lock_slots.sql",
                                  "oceanbase_iam/002_lock_principal_writer.sql",
                                  "oceanbase_iam/003_seed_principal_lock_slots.sql",
                                  "oceanbase_iam/004_guard_principal_version.sql",
                                  "oceanbase_iam/005_guard_principal_delete.sql")
                self.assertEqual(ddl.split("USE system;\nDELIMITER $$\n")[1:], [
                    (migrations / name).read_text().rstrip("\n") + "\n$$\nDELIMITER ;\n" for name in expected_files
                ])
                copy, execution = (work / "docker.txt").read_text().splitlines()
                self.assertIn("first-observer:/root/platform-ob/oceanbase-iam.test", copy)
                self.assertIn("ADDP_TEST_OCEANBASE_IAM_HOSTS=192.0.2.10:2881,192.0.2.11:2881,192.0.2.12:2881", execution)
                self.assertIn("-e ADDP_DATABASE_RUNTIME_USER=addp_iam_runtime@addp_platform -e ADDP_DATABASE_RUNTIME_PASSWORD", execution)
                self.assertIn("first-observer /root/platform-ob/oceanbase-iam.test -test.run ^TestOceanBasePrincipalAuthorizationLocks$", execution)
                self.assertNotIn("ADDP_DATABASE_DEPLOY_", execution)

    def test_tenant_revocation_resets_only_system_and_keeps_identities_separate(self):
        stage = ENTRY.read_text().split("\nstage=system-iam-tenant-revocation\n", 1)[1].split("\nstage=system-installation\n", 1)[0]
        script = """
work=$1
result=$2
nodes=(first-observer second-observer third-observer)
addresses=(192.0.2.10 192.0.2.11 192.0.2.12)
observer_home=/root/platform-ob
iam_hosts=192.0.2.10:2881,192.0.2.11:2881,192.0.2.12:2881,
sql() {
    test "$*" = '0 root@addp_platform '
    cat >"$work/owned-system.sql"
}
docker() {
    printf '%s\\n' "$*" >>"$work/docker.txt"
    case "$*" in
        *'-test.run ^TestPrepareOceanBaseTenantRoleRevocationFixture$'*)
            test -n "$ADDP_DATABASE_DEPLOY_PASSWORD"
            test -z "${ADDP_DATABASE_RUNTIME_PASSWORD:-}"
            if [[ "$result" = SKIP_PREPARE ]]; then return 0; fi
            printf -- '--- PASS: TestPrepareOceanBaseTenantRoleRevocationFixture (0.01s)\\n'
            ;;
        *'-test.run ^TestOceanBaseTenantRoleRevocation$'*)
            test -n "$ADDP_DATABASE_DEPLOY_PASSWORD" && test -n "$ADDP_DATABASE_RUNTIME_PASSWORD"
            if [[ "$result" = SKIP ]]; then
                printf -- '--- SKIP: TestOceanBaseTenantRoleRevocation (0.01s)\\n'
                return 0
            fi
            printf -- '--- PASS: TestOceanBaseTenantRoleRevocation (0.01s)\\n'
            for subtest in revocation_commit_recovery oauth_readers_and_revocation oauth_rejects_a_stale_authorization_snapshot tenant_initialization_and_administrator_guard membership_and_principal_lifecycle; do
                conclusion=PASS
                if [[ "$result" = "$subtest" ]]; then conclusion=SKIP; fi
                printf -- '    --- %s: TestOceanBaseTenantRoleRevocation/%s (0.01s)\\n' "$conclusion" "$subtest"
            done
            ;;
    esac
}
"""
        for result in ("PASS", "SKIP_PREPARE", "SKIP", "revocation_commit_recovery", "oauth_readers_and_revocation",
                       "oauth_rejects_a_stale_authorization_snapshot",
                       "tenant_initialization_and_administrator_guard", "membership_and_principal_lifecycle"):
            with self.subTest(result=result), tempfile.TemporaryDirectory() as directory:
                work = Path(directory)
                env = os.environ.copy()
                env.pop("ADDP_DATABASE_RUNTIME_PASSWORD", None)
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", script + stage, "tenant", work, result],
                                     text=True, capture_output=True, env=env)
                self.assertEqual(run.returncode == 0, result == "PASS", run.stderr)
                sql = (work / "owned-system.sql").read_text().splitlines()
                self.assertEqual(sql[:3], ["DROP USER 'addp_iam_runtime'@'192.0.2.10';", "DROP DATABASE system;",
                                          "CREATE DATABASE system;"])
                self.assertEqual([line for line in sql if line.startswith("GRANT ")], [
                    "GRANT ALL ON system.* TO 'addp_tenant_deploy'@'192.0.2.10' WITH GRANT OPTION;",
                    "GRANT SELECT ON system.* TO 'addp_tenant_runtime'@'192.0.2.10';",
                ])
                copy, prepare, *revocation = (work / "docker.txt").read_text().splitlines()
                self.assertIn("first-observer:/root/platform-ob/oceanbase-iam-migration.test", copy)
                self.assertIn("ADDP_MYSQL_HOST=192.0.2.10", prepare)
                self.assertIn("ADDP_DATABASE_DEPLOY_USER=addp_tenant_deploy@addp_platform", prepare)
                self.assertNotIn("ADDP_DATABASE_RUNTIME_", prepare)
                if result == "SKIP_PREPARE":
                    self.assertFalse(revocation)
                    continue
                execution, = revocation
                self.assertIn("ADDP_TEST_OCEANBASE_IAM_HOSTS=192.0.2.10:2881,192.0.2.11:2881,192.0.2.12:2881", execution)
                self.assertIn("ADDP_DATABASE_RUNTIME_USER=addp_tenant_runtime@addp_platform", execution)
                self.assertIn("^TestOceanBaseTenantRoleRevocation$", execution)

    def test_system_installation_uses_separate_empty_schemas_and_requires_each_mode(self):
        stage = ENTRY.read_text().split("\nstage=system-installation\n", 1)[1].split("\nstage=system-http\n", 1)[0]
        script = """
work=$1
result=$2
nodes=(first-observer second-observer third-observer)
addresses=(192.0.2.10 192.0.2.11 192.0.2.12)
observer_home=/root/platform-ob
sql() {
    test "$*" = '0 root@addp_platform '
    cat >>"$work/sql.txt"
}
docker() {
    printf '%s\\n' "$*" >>"$work/docker.txt"
    if [[ "$1" = exec ]]; then
        test -n "$ADDP_DATABASE_DEPLOY_PASSWORD" && test -n "$ADDP_DATABASE_RUNTIME_PASSWORD"
        if [[ "$*" = *"ADDP_TEST_OCEANBASE_SYSTEM_INSTALL=$result "* ]]; then
            printf -- '--- SKIP: TestOceanBaseSystemInstallation (0.01s)\\n'
        else
            printf -- '--- PASS: TestOceanBaseSystemInstallation (0.01s)\\n'
        fi
    fi
}
"""
        for result in ("PASS", "clean", "resume"):
            with self.subTest(result=result), tempfile.TemporaryDirectory() as directory:
                work = Path(directory)
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", script + stage, "install", work, result],
                                     text=True, capture_output=True)
                self.assertEqual(run.returncode == 0, result == "PASS", run.stderr)
                copy, *executions = (work / "docker.txt").read_text().splitlines()
                self.assertIn("first-observer:/root/platform-ob/oceanbase-system-server.test", copy)
                modes = ("clean",) if result == "clean" else ("clean", "resume")
                sql = (work / "sql.txt").read_text()
                self.assertEqual(sql.count("DROP DATABASE system;"), len(modes))
                self.assertEqual(sql.count("CREATE DATABASE system;"), len(modes))
                self.assertNotIn("DROP DATABASE common", sql)
                for mode, execution in zip(modes, executions, strict=True):
                    self.assertIn(f"ADDP_TEST_OCEANBASE_SYSTEM_INSTALL={mode}", execution)
                    self.assertIn("ADDP_MYSQL_HOST=192.0.2.10", execution)
                    self.assertIn(f"ADDP_DATABASE_DEPLOY_USER=addp_system_{mode}_deploy@addp_platform", execution)
                    self.assertIn(f"ADDP_DATABASE_RUNTIME_USER=addp_system_{mode}_runtime@addp_platform", execution)
                    self.assertIn("^TestOceanBaseSystemInstallation$", execution)
                    self.assertIn(f"GRANT SELECT ON system.* TO 'addp_system_{mode}_runtime'@'192.0.2.10';", sql)
                    for schema in ("common", "system"):
                        self.assertIn(f"GRANT ALL ON {schema}.* TO 'addp_system_{mode}_deploy'@'192.0.2.10' WITH GRANT OPTION;", sql)

    def test_meta_installation_uses_scoped_credentials_and_requires_an_empty_database(self):
        stage = ENTRY.read_text().split("    stage=meta-installation\n", 1)[1]
        stage = stage.split('\n  fi\n  if [[ "$http_mode" == manager-search ]]', 1)[0]
        stubs = """
work=$1
credentials=$work
addresses=(192.0.2.10)
installer_user=installer
installer_password=installation-secret
http_user_suffix=@addp_platform#addp_disposable
system_http=system
printf '%s\\n' META_SERVICE_CLIENT_SECRET=meta-secret SYSTEM_SERVICE_CLIENT_SECRET=other-secret >"$work/runtime.env"
sql() {
    case "${5:-}" in
        *information_schema.tables*) echo "$existing" ;;
        *meta.startup_schema_revision*) printf '%s\\t1\\t0\\n' meta meta_scan_catalog meta_scan_changes meta_scan_tasks ;;
        *) cat >"$work/sql.txt" ;;
    esac
}
docker() {
    test "$*" = 'exec -e ADDP_DATABASE_DEPLOY_USER=installer@addp_platform#addp_disposable -e ADDP_DATABASE_DEPLOY_PASSWORD system /release/meta prepare-database'
    test "$ADDP_DATABASE_DEPLOY_PASSWORD" = "$installer_password"
    touch "$work/prepared"
}
"""
        for existing in ("0", "1"):
            with self.subTest(existing=existing), tempfile.TemporaryDirectory() as directory:
                work = Path(directory)
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", stubs + stage, "meta", work],
                                     env=dict(os.environ, existing=existing), text=True, capture_output=True, timeout=8)
                self.assertEqual(run.returncode == 0, existing == "0", run.stderr)
                self.assertEqual((work / "prepared").exists(), existing == "0")
                sql = (work / "sql.txt").read_text()
                self.assertIn("GRANT REFERENCES ON system.engines TO 'installer'@'192.0.2.10';", sql)
                self.assertIn("GRANT SELECT, INSERT, UPDATE, DELETE ON meta.* TO 'addp_meta_runtime'@'192.0.2.10';", sql)
                if existing == "0":
                    runtime = (work / "meta.env").read_text()
                    self.assertIn("META_SERVICE_CLIENT_SECRET=meta-secret", runtime)
                    self.assertNotIn("other-secret", runtime)
                    self.assertNotIn("installation-secret", runtime)

    def test_meta_inventory_requires_two_writers_reader_and_real_subtest(self):
        source = ENTRY.read_text()
        self.assertIn("compile_gate meta meta-build.log ./internal/service", source)
        after_stop = source.split('docker stop --time 10 "$meta_worker" "$meta_http" >/dev/null\n', 1)[1]
        stage = after_stop.split("  else\n  verify_http()", 1)[0]
        stub = """
work=$1
credentials=$work
http_mode=$2
nodes=(first second third)
addresses=(192.0.2.1 192.0.2.2 192.0.2.3)
observer_home=/acceptance
meta_user=meta_runtime
docker() {
  echo "$@" >> "$work/calls"
  if [[ "$1" == exec ]]; then
    echo '--- PASS: TestCatalogFeedConcurrentAppend (1s)'
    echo "--- ${RESULT}: TestCatalogFeedConcurrentAppend/inventory (1s)"
  fi
}
"""
        with tempfile.TemporaryDirectory() as tmp:
            calls = Path(tmp) / "calls"
            (Path(tmp) / "meta.env").write_text("ADDP_DATABASE_RUNTIME_PASSWORD=fixture\nREDIS_PASSWORD=unused\n")
            def run(mode, result):
                return subprocess.run(["bash", "-euc", stub + stage, "_", tmp, mode],
                                      env=dict(os.environ, RESULT=result), capture_output=True, text=True)
            run("manager-search", "PASS").check_returncode()
            self.assertFalse(calls.exists())
            self.assertNotEqual(run("meta-scan", "SKIP").returncode, 0)
            run("meta-scan", "PASS").check_returncode()
            self.assertEqual((Path(tmp) / "inventory.env").read_text(), "ADDP_DATABASE_RUNTIME_PASSWORD=fixture\n")
            command = calls.read_text().splitlines()[-1]
            for option in ("ADDP_MYSQL_HOST=192.0.2.1", "ADDP_TEST_META_PEER=192.0.2.2",
                           "ADDP_TEST_META_READER=192.0.2.3", "ADDP_MYSQL_PORT=2881",
                           "ADDP_DATABASE_RUNTIME_USER=meta_runtime@addp_platform", "ADDP_TEST_CATALOG_FEED=1"):
                self.assertIn(option, command)

    def test_meta_observer_requires_the_same_release_before_querying_worker(self):
        observer = import_module("scripts.test.platform-oceanbase-meta-scan")
        sha = "a" * 40
        with tempfile.TemporaryDirectory() as directory:
            work = Path(directory)
            (work / "meta.env").touch()
            for module, name in (("system", "http-ready"), ("gateway", "http-gateway-ready"),
                                 ("meta", "meta-ready")):
                ready = dict(status="ready", module=module, git_commit=sha if module != "meta" else "b" * 40,
                             build_id="build", source_fingerprint="fingerprint", built_at="time", started_at="time")
                (work / f"{name}.json").write_text(json.dumps(ready))
            with patch.object(observer.claim, "wait_for") as wait:
                with self.assertRaisesRegex(observer.preflight.PreflightError, "meta health git_commit="):
                    observer.observe(work, work, "gateway", "observer", "source", "192.0.2.1", sha, {})
                wait.assert_not_called()

    def test_release_query_only_reads_the_runtime_owners(self):
        api = import_module("scripts.test.platform-oceanbase-system-http")
        statements = []

        class Connection:
            def connect(self):
                return self

            def __enter__(self):
                return self

            def __exit__(self, *args):
                pass

            def exec_driver_sql(self, query, args=None):
                statements.append((query, args))
                if query.startswith("SELECT VERSION()"):
                    return self
                if "startup_schema_revision" in query:
                    return [("iam", 36, 0)]
                if "information_schema." in query:
                    return [("table", 1)]
                if "module_runtime_instances" in query:
                    return [("meta", "scan", "hostname", "id")]
                raise AssertionError(query)

            def one(self):
                return "5.7.25-OceanBase_CE-v4.4.2.1", "MYSQL", "READ-COMMITTED", "STRONG"

        from unittest.mock import Mock
        db = Mock()
        db.open_sync_database.return_value = Connection()
        with patch.dict(sys.modules, {"addp_common.infra.database": db}), \
                patch.object(sys, "argv", ["-", "system", "meta"]), redirect_stdout(io.StringIO()) as output:
            exec(api.RELEASE_QUERY, {})
        db.platform_target.assert_called_once_with("system")
        db.open_sync_database.assert_called_once_with(db.platform_target.return_value)
        result = json.loads(output.getvalue())
        self.assertEqual(result["databases"]["system"]["revisions"], [["iam", 36, 0]])
        self.assertEqual([args for _, args in statements if args], [("system",)] * 2 + [("meta",)] * 2)
        self.assertTrue(all(q.startswith("SELECT ") and ";" not in q for q, _ in statements))
        self.assertIn("i.lease_expires_at>UTC_TIMESTAMP(6)", statements[-1][0])

    def test_release_snapshots_require_full_runtime_revision_and_worker_replacement(self):
        api = import_module("scripts.test.platform-oceanbase-system-http")
        owners = ("system common meta gateway inference workbench manager security orchestrator monitor standard "
                  "model service asset catalog graph ontology develop quality transfer agent copilot").split()
        services = [x + "-backend" for x in owners if x not in {"common", "gateway"}]
        groups = {"platform": [*services, "portal-backend", "gateway", "nginx", *api.WORKER_ROLES],
                  "infra": ["redis", "kafka-init"], "runtimes": ["launcher"]}
        images = {name: "image-" + name for items in groups.values() for name in items}
        manifest = dict(schema="addp.compose-release/v1", source_commit="fixed", image_ids=images,
                        projects={group: {name: name for name in names} for group, names in groups.items()},
                        selection={"ADDP_DEPLOYMENT_SCOPE": "full", "ADDP_INFRA_DATABASE_PROVIDER": "oceanbase"})
        generation = "a"
        fault = ""
        actual = subprocess.check_output

        def command(args, **kw):
            if args[0] == "git":
                return "fixed"
            if args[0] == "bash":
                return actual(args, **kw)
            if args[:2] == ["docker", "ps"]:
                return args[-1].split("addp-")[-1]
            if args[:2] == ["docker", "inspect"]:
                containers = []
                for name in groups[args[-1]]:
                    init = name.endswith("-init")
                    env = ["ADDP_INFRA_DATABASE_PROVIDER=oceanbase", "ADDP_MYSQL_HOST=odp", "ADDP_MYSQL_PORT=2883",
                           "ADDP_MYSQL_SSLMODE=disable", "ADDP_DATABASE_RUNTIME_USER=runtime@tenant#cluster",
                           "ADDP_DATABASE_RUNTIME_PASSWORD=private"]
                    if name == "meta-worker":
                        if fault == "binding":
                            env.append("ADDP_MYSQL_PORT=2881")
                        if fault == "deploy":
                            env.append("ADDP_DATABASE_DEPLOY_USER=unexpected")
                    config = {"Hostname": name, "Env": env, "Labels": {"com.docker.compose.service": name}}
                    state = {"Status": "exited" if init else "running", "Running": not init,
                             "Health": {"Status": "healthy"}, "ExitCode": int(fault == "init")}
                    containers.append(dict(Id=name + ("a" if fault == "process" and name == "gateway" else generation),
                                           Config=config, State=state, Image=images[name] if fault != "image" else "bad"))
                return json.dumps(containers)
            self.assertEqual(args[:6], ["docker", "exec", "-i", "agent-backend" + generation, "python", "-"])
            self.assertEqual(args[6:], owners)
            compile(kw["input"], "agent-runtime-query", "exec")
            self.assertNotIn("password", kw["input"].lower())
            rows = [[mod, runtime, name, name + ("a" if fault == "worker" else generation)]
                    for name, (mod, runtime) in api.WORKER_ROLES.items()]
            databases = {name: dict(schema=("b" if fault == "schema" else "a") * 64,
                                    revisions=[[name, 1, int(fault == "pending")]]) for name in owners}
            if fault == "missing":
                del databases["system"]
            return json.dumps(dict(version="5.7.25-OceanBase_CE-v4.4.2.1", mode="MYSQL", databases=databases,
                                   isolation="READ-COMMITTED", consistency="WEAK" if fault == "weak" else "STRONG",
                                   registrations=rows + (rows[:1] if fault == "duplicate" else [])))

        with tempfile.TemporaryDirectory() as work, patch.object(api, "ROOT", Path(work)), \
                patch.object(api.subprocess, "check_output", side_effect=command), redirect_stdout(io.StringIO()):
            path = Path(work) / "dist/compose-release/manifest.json"
            path.parent.mkdir(parents=True)
            path.write_text(json.dumps(manifest))
            evidence = Path(work) / "evidence"
            api.release_snapshot(evidence, "installed")
            data = (evidence / "installed.json").read_text()
            self.assertNotIn("private", data)
            self.assertNotIn("runtime@tenant", data)
            self.assertEqual(len(json.loads(data)["database_processes"]), 26)
            generation = "b"
            for failure in ("binding", "deploy", "init", "image", "missing", "weak", "pending", "duplicate",
                            "schema", "worker", "process"):
                fault = failure
                with self.subTest(fault=fault), self.assertRaises(ValueError):
                    api.release_snapshot(evidence, "restarted")
                self.assertFalse((evidence / "restarted.json").exists())
            fault = ""
            api.release_snapshot(evidence, "restarted")
            self.assertEqual(len(json.loads((evidence / "restarted.json").read_text())["workers"]), 5)

    def test_snapshot_mode_cannot_fall_through_to_cluster_creation(self):
        for phase, restore in (("", ""), ("unknown", ""), ("installed", "1")):
            env = dict(os.environ, ADDP_TEST_OCEANBASE_RELEASE_PHASE=phase, ADDP_TEST_OCEANBASE_EVIDENCE="/invalid",
                       ADDP_TEST_OCEANBASE_RESTORE=restore)
            result = subprocess.run(["bash", ENTRY], env=env, text=True, capture_output=True)
            self.assertEqual(result.returncode, 2, result.stderr)
            self.assertNotIn("OceanBase evidence:", result.stdout)

    def test_browser_mfa_keeps_the_same_refresh_cookie_without_sending_it_to_other_routes(self):
        iam = import_module("scripts.test.platform-oceanbase-system-http")
        api = iam.SystemAPI("gateway", browser_session=True)
        response = subprocess.CompletedProcess([], 0, 'HTTP/1.1 200 OK\n'
            'Set-Cookie: addp_refresh_token=fixture-refresh; Path=/api/v1/system; Secure; HttpOnly\n'
            'Set-Cookie: resource=fixture-resource; Path=/api/v1/meta\n\n{}\n200', "")
        with patch.object(iam.subprocess, "run", return_value=response) as run:
            self.assertEqual(api.request("POST", "/login"), (200, "{}"))
            api.request("POST", "/auth/mfa/totp-enrollments", token="fixture-bearer")
            self.assertIn('cookie = "addp_refresh_token=fixture-refresh"', run.call_args.kwargs["input"])
            self.assertNotIn("fixture-resource", run.call_args.kwargs["input"])
            api.request("GET", "/auth/context", token="fixture-bearer")
            self.assertNotIn("fixture-refresh", run.call_args.kwargs["input"])

    def test_http_switchover_requires_actual_iam_leader_and_unchanged_processes(self):
        stage = ENTRY.read_text().split("\n  verify_http before-switch\n", 1)[1]
        stage = "verify_http before-switch\n" + stage.split('\n  fi\n  docker stop --time 10 "$gateway_http"', 1)[0]
        stubs = r"""
work=$1
result=$2
http_mode=1
tenant=1002
system_http=system
gateway_http=gateway
addresses=(192.0.2.10 192.0.2.11 192.0.2.12)
verify_http() {
    printf '%s\n' "$1" >>"$work/order.txt"
    if [[ "$1" == after-switch ]]; then cmp "$work/http-iam-leader-expected.tsv" "$work/http-iam-leader-after.tsv"; fi
}
docker() {
    test "$1" = inspect && test "$4 $5" = 'system gateway'
    local gateway_pid=200
    if [[ "$result" == replaced ]] && grep -qx after-switch "$work/order.txt"; then gateway_pid=201; fi
    printf 'system true 100 started 0\ngateway true %s started 0\n' "$gateway_pid"
}
sys_sql() {
    test "$1 $2" = '0 -e'
    if [[ "$3" == "ALTER SYSTEM SWITCH REPLICA LEADER LS = 1001 SERVER = '192.0.2.12:2882' TENANT = addp_platform;" ]]; then
        printf 'switch\n' >>"$work/order.txt"
        return
    fi
    [[ "$3" == *'CDB_OB_TABLE_LOCATIONS'* && "$3" == *"DATABASE_NAME='system'"* ]] || return 19
    local address=192.0.2.11
    if grep -qx switch "$work/order.txt" && [[ "$result" != no-leader ]]; then address=192.0.2.12; fi
    printf 'oauth_device_authorizations\t1001\t%s\nprincipals\t1001\t%s\n' "$address" "$address"
}
sleep() { SECONDS=$((SECONDS + 61)); }
"""
        for result in ("passed", "no-leader", "replaced"):
            with self.subTest(result=result), tempfile.TemporaryDirectory() as directory:
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", stubs + stage, "switch", directory, result],
                                     text=True, capture_output=True, timeout=5)
                self.assertEqual(run.returncode == 0, result == "passed", run.stderr)
                order = (Path(directory) / "order.txt").read_text().splitlines()
                self.assertEqual(order, ["before-switch", "switch"] + ([] if result == "no-leader" else ["after-switch"]))

    def test_http_fault_stops_the_iam_leader_after_gateway_warms(self):
        stage = ENTRY.read_text().split("\n  verify_http before-switch\n", 1)[1]
        stage = "verify_http before-switch\n" + stage.split('\n  fi\n  docker stop --time 10 "$gateway_http"', 1)[0]
        stubs = r"""
work=$1
root=$work
credentials=$work
http_mode=$2
result=$3
tenant=1002
system_http=system
gateway_http=gateway
odp_http=odp
runtime_user=system_runtime
nodes=(sql-endpoint iam-leader third-observer)
addresses=(192.0.2.10 192.0.2.11 192.0.2.12)
verify_http() {
    printf '%s\n' "$1" >>"$work/order.txt"
    if [[ "$1" == after-switch ]]; then
        [[ -s "$work/http-fault-new-leader-ns" && -s "$work/http-fault-valid-recovered-ns" ]]
    fi
}
docker() {
    if [[ "$*" == 'stop --time 0 iam-leader' ]]; then
        [[ -s "$work/http-fault-revoked-ready" && -s "$work/http-fault-valid-ready" ]]
        printf 'stopped\n' >>"$work/order.txt"
        printf 'iam-leader\n'
        return
    fi
    if [[ "$1" == inspect && "$4" == iam-leader ]]; then
        printf 'false\n'
    elif [[ "$1" == inspect && "$4" == odp ]]; then
        printf 'odp true 300 started 0\n'
    else
        test "$1" = inspect && test "$4 $5" = 'system gateway'
        printf 'system true 100 started 0\ngateway true 200 started 0\n'
    fi
}
sys_sql() {
    [[ "$1 $2" == '0 -e' && "$3" == *'CDB_OB_TABLE_LOCATIONS'* ]] || return 19
    local address=192.0.2.11
    if grep -qx stopped "$work/order.txt"; then address=192.0.2.12; fi
    printf 'oauth_device_authorizations\t1002\t%s\nprincipals\t1002\t%s\n' "$address" "$address"
}
sql() {
    [[ "$1 $2 $4" == '0 root@addp_platform -e' && "$5" == *'GV$OB_PROCESSLIST'* &&
       "$5" == *"USER='system_runtime'"* && "$5" == *'PROXY_SESSID > 0'* ]]
    if grep -qx stopped "$work/order.txt"; then
        printf '192.0.2.12\t12345\n'
    elif [[ "$result" == passed ]]; then
        printf '192.0.2.11\t12344\n'
    else
        printf '192.0.2.10\t12344\n'
    fi
}
python3() {
    if [[ "$1" == -c ]]; then command python3 "$@"; return; fi
    test "$2 $4" = 'observe-failover gateway'
    printf 'seeded\n' >>"$work/order.txt"
    printf '100\n' | tee "$work/http-fault-valid-ready" >"$work/http-fault-revoked-ready"
    until [[ -s "$work/http-fault-stopped-ns" ]]; do sleep 0.05; done
    printf '200\n' | tee "$work/http-fault-valid-recovered-ns" >"$work/http-fault-revoked-recovered-ns"
    until [[ -f "$work/http-fault-finished" ]]; do sleep 0.05; done
    printf '{"result":"passed"}\n'
}
"""
        for mode, result in (("failover", "passed"), ("odp-failover", "passed"),
                             ("odp-failover", "no-live-session")):
            with self.subTest(mode=mode, result=result), tempfile.TemporaryDirectory() as directory:
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", stubs + stage,
                                      "fault", directory, mode, result],
                                     text=True, capture_output=True, timeout=8)
                self.assertEqual(run.returncode == 0, result == "passed", run.stderr)
                work = Path(directory)
                order = (work / "order.txt").read_text().splitlines()
                if result != "passed":
                    self.assertEqual(order, ["before-switch"])
                    self.assertFalse((work / "http-fault-started-ns").exists())
                    continue
                self.assertEqual(order, ["before-switch", "seeded", "stopped", "after-switch"])
                self.assertIn("192.0.2.12", (work / "http-iam-leader-after-oauth.tsv").read_text())
                self.assertLess(int((work / "http-fault-started-ns").read_text()),
                                int((work / "http-fault-new-leader-ns").read_text()))
                if mode == "odp-failover":
                    self.assertEqual((work / "http-odp-sessions-at-injection.tsv").read_text(), "192.0.2.11\t12344\n")
                    self.assertEqual((work / "http-odp-sessions-after.tsv").read_text(), "192.0.2.12\t12345\n")

    def test_post_switch_uses_original_token_and_reads_administrator_assignment(self):
        verify = runpy.run_path(str(ENTRY.with_name("platform-oceanbase-system-http.py")))["verify_after_switch"]
        identity = {"principal": {"id": 112}, "context": {"tenant_id": 1, "tenant_membership_id": 1},
                    "token": {"type": "oauth_access_token"}, "client": {"client_id": "addp-cli"}}
        context = dict(identity, authorization={"authorization_version": 4})
        fresh_context = dict(identity, authorization={"authorization_version": 5, "role_assignments": []})
        calls = []

        class System:
            def call(self, stage, method, path, status, *, token):
                calls.append((path, status, token))
                if stage == "new-token-context":
                    return fresh_context
                if stage == "new-session-retains-administrator":
                    return {"status": "active", "role_key": "tenant.administrator"}
                return {}

            def device_token(self, browser):
                calls.append(("issue", 200, browser))
                return {"access_token": "new-oauth"}

        with tempfile.TemporaryDirectory() as directory, redirect_stdout(io.StringIO()) as evidence:
            work = Path(directory)
            state = work / "oauth-switchover.json"
            state.write_text(json.dumps({"oauth": "old-oauth", "browser": "browser-session",
                                         "context": context, "administrator_id": 12,
                                         "revoked_id": 135, "expires_at": time.monotonic() + 300}))
            verify(work, System())
            self.assertFalse(state.exists())
            self.assertEqual(json.loads(evidence.getvalue())["administrator_assignment_id"], 12)
            self.assertGreater(json.loads(evidence.getvalue())["old_token_remaining_seconds"], 0)
        self.assertEqual(calls, [("/engine-types", 401, "old-oauth"), ("/auth/context", 401, "old-oauth"),
                                 ("issue", 200, "browser-session"), ("/engine-types", 403, "new-oauth"),
                                 ("/auth/context", 200, "new-oauth"),
                                 ("/tenant/role_assignments/12", 200, "browser-session")])

    def test_fault_samples_do_not_count_transport_errors_or_accept_revoked_tokens(self):
        sample = runpy.run_path(str(ENTRY.with_name("platform-oceanbase-system-http.py")))["sample_authorization"]
        identity = {"principal": {"id": 1}, "context": {"tenant_id": 2}, "token": {"type": "oauth_access_token"},
                    "client": {"client_id": "addp-cli"}}
        before = dict(identity, authorization={"authorization_version": 4})
        after = dict(identity, authorization={"authorization_version": 5, "role_assignments": []})

        class System:
            def __init__(self, *statuses):
                self.statuses = iter(statuses)
            def request(self, method, path, *, token, timeout):
                status = next(self.statuses)
                if status is None:
                    raise subprocess.TimeoutExpired(["curl"], timeout)
                return status, json.dumps(after)

        class Timeline:
            def __init__(self, samples):
                self.samples = samples
            def is_set(self):
                return self.samples == 0
            def wait(self, _):
                self.samples -= 1

        with tempfile.TemporaryDirectory() as directory:
            evidence = Path(directory)
            (evidence / "http-fault-stopped-ns").write_text(str(time.monotonic_ns()))
            samples = sample(System(200, None, 200, 200, 200), "valid", "control", before, evidence, Timeline(5))
            self.assertIsNone(samples[1]["status"])
            self.assertEqual(samples[1]["transport_error"], "timeout")
            recovered = int((evidence / "http-fault-valid-recovered-ns").read_text())
            self.assertEqual(recovered, samples[2]["ended_ns"])
            with self.assertRaisesRegex(RuntimeError, "revoked token"):
                sample(System(200), "revoked", "old", before, evidence, Timeline(1))


if __name__ == "__main__":
    unittest.main()
