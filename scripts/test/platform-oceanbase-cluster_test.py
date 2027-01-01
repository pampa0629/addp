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
    def test_s3_readiness_waits_only_for_unavailable_before_one_bucket_create(self):
        source = ENTRY.read_text()
        start = source.index("    wait_objectstore()")
        end = source.index("\n    }", start) + 6
        self.assertLess(source.index('wait_objectstore "$objectstore_address"'), source.index("-X PUT --data-binary"))
        self.assertEqual(source.count("-X PUT --data-binary"), 1)
        for first, expected in (("503", "503\n200\n"), ("403", "403\n")):
            with tempfile.TemporaryDirectory() as tmp:
                work = Path(tmp)
                (work / "fixture").write_text("RUSTFS_ACCESS_KEY=u\nRUSTFS_SECRET_KEY=private\n")
                script = source[start:end] + """
system_http=system
sleep() { :; }
docker() {
  [[ "$*" == *'--aws-sigv4'* && "$*" != *'PUT'* && "$*" != *'private'* ]] || return 8
  grep -qx 'user = "u:private"' || return 9
  if [[ -s history ]]; then printf 200; else printf %s "$first"; fi
}
wait_objectstore 127.0.0.1 fixture history
"""
                result = subprocess.run(["bash", "-euc", script], cwd=work, env=dict(os.environ, first=first),
                                        capture_output=True, text=True, timeout=15)
                self.assertEqual(result.returncode, 0 if first == "503" else 1, result.stderr)
                self.assertEqual((work / "history").read_text(), expected)

    def test_all_platform_connection_profiles_select_oceanbase(self):
        source = ENTRY.read_text()
        self.assertNotIn("ADDP_INFRA_DATABASE_PROVIDER=mysql", source)
        for profile in ("common_env=(", "ADDP_TEST_OCEANBASE_TENANT_REVOKE_FIXTURE=1",
                        "ADDP_TEST_OCEANBASE_SYSTEM_INSTALL=$mode", "owner_env=(", "SYSTEM_BACKEND_PORT=8180"):
            block = source.split(profile, 1)[1].split("\n", 3)
            self.assertIn("ADDP_INFRA_DATABASE_PROVIDER=oceanbase", "\n".join(block[:3]), profile)

    def test_manager_search_reports_the_actual_database_provider(self):
        search = import_module("scripts.test.mysql-manager-search-online")
        with tempfile.TemporaryDirectory() as work:
            path = Path(work)
            for name in ("http-ready", "http-gateway-ready", "meta-ready", "manager-ready", "security-ready", "manager-facts"):
                (path / (name + ".json")).write_text("{}")
            for name in ("manager-reader-password", "manager-operator-password", "meta-source-password"):
                (path / name).write_text("fixture")
            (path / "manager-search.env").write_text("MANAGER_SEARCH_CONTENT_INDEX=fixture")
            with patch.object(search, "import_module"), patch.object(search, "run_gateway_search") as probe:
                search.run_oceanbase(path, path, "gateway", "source", "a" * 40)
            self.assertEqual(probe.call_args.args[8], "oceanbase")
            self.assertEqual(probe.call_args.kwargs["observations"]["via"], "odp")

    def test_storage_layouts_require_the_requested_format_and_consistent_results(self):
        source = ENTRY.read_text()
        self.assertEqual(source.count("\nstage=storage-layouts\n"), 1)
        stage = source.split("\nstage=storage-layouts\n")[1].split("\nstage=claim\n")[0]
        self.assertIn('check_layouts "$reader" elected', source)
        stubs = r"""
work=$1
fault=$2
tenant=1002
sql() {
    if [[ $4 == -e ]]; then
        [[ "$2" == root@addp_platform && "$5" == "ALTER SYSTEM MAJOR FREEZE" ]] || exit 1
        touch "$work/frozen"
    else cat >>"$work/ddl"; fi
}
sys_sql() {
    [[ $3 == *"WHERE TENANT_ID=1002" ]] || exit 1
    if [[ ! -f "$work/frozen" ]]; then echo 100
    elif [[ $fault == freeze-error ]]; then printf '101\t100\tCOMPACTING\tYES\n'
    elif [[ $fault == unchanged ]]; then printf '100\t100\tIDLE\tNO\n'
    elif [[ ! -f "$work/waited" ]]; then printf '101\t100\tCOMPACTING\tNO\n'
    else printf '101\t101\tIDLE\tNO\n'; fi
}
sleep() { touch "$work/waited"; SECONDS=$((SECONDS + 301)); }
runtime_sql() {
    if [[ $2 == --skip-reconnect && $1 == 0 ]]; then
        [[ $4 == *'MIN(ORA_ROWSCN),MAX(ORA_ROWSCN)'* ]] || exit 16
        printf '4\n4\t1797793102319372000\t1797793102319372001\n'
    elif [[ $2 == --skip-reconnect ]]; then
        [[ $4 == *'SELECT ROW_COUNT(); ROLLBACK;'* && $4 == *'SELECT ROW_COUNT(); COMMIT;'* ]] || exit 16
        session=11
        affected=2
        if [[ $fault == reconnect ]]; then session=12; fi
        if [[ $fault == no_update ]]; then affected=0; fi
        scn=1797793102319372001
        if [[ $fault == old_scn ]]; then scn=1797793102319372000; fi
        printf '11\tSTRONG\t%s\n4\n4\t10.10\n%s\n%s\n0\t11\t2.01\n1\t12\t2.02\n2\t13\t3.03\n3\t14\t5.04\n' "$scn" "$affected" "$session"
    elif [[ $3 == *information_schema.partitions* ]]; then
        if [[ $fault == partitions && $3 == *layout_hybrid* ]]; then echo 3; else echo 4; fi
    elif [[ $3 == SHOW* ]]; then
        case "$3" in
            *layout_row) echo 'CREATE TABLE layout_row ...' ;;
            *layout_column) echo 'CREATE TABLE layout_column WITH COLUMN GROUP(each column)' ;;
            *layout_hybrid) if [[ "$fault" != layout ]]; then echo 'CREATE TABLE layout_hybrid WITH COLUMN GROUP(all columns, each column)'; fi ;;
        esac
    elif [[ $3 == SET* ]]; then
        if [[ $fault == stale && $1 == 1 && $3 == *layout_column* ]]; then echo stale; return; fi
        printf '4\t12.10\n13\t3.03\n12\t2.02\n2.01\n'
    fi
}
"""
        for fault in ("pass", "layout", "partitions", "stale", "unchanged", "freeze-error", "no_update", "reconnect", "old_scn"):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as work:
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", stubs + stage + "\ncheck_layouts 1 elected",
                                      "_", work, fault], text=True, capture_output=True, timeout=8)
                self.assertEqual(run.returncode == 0, fault == "pass", run.stderr)
                if fault == "pass":
                    self.assertTrue((Path(work) / "waited").exists())
                    self.assertTrue((Path(work) / "hybrid-compacted.tsv").exists())
                expected = 1 if fault in ("no_update", "reconnect", "old_scn") else 3
                self.assertEqual((Path(work) / "ddl").read_text().count("PARTITIONS 4 WITH COLUMN GROUP("), expected)

    def test_all_owners_require_the_fixed_full_release(self):
        source = ENTRY.read_text()
        code = source.split("<<'PY_RELEASE'\n")[1].split("\nPY_RELEASE")[0]
        commit = "a" * 40
        image = "sha256:" + "b" * 64
        ref = "registry.invalid/system@sha256:" + "c" * 64
        manifest = dict(schema="addp.compose-release/v1", source_commit=commit, platform="linux/arm64",
                        selection=dict(ADDP_DEPLOYMENT_SCOPE="full", ADDP_INFRA_DATABASE_PROVIDER="oceanbase"),
                        projects=dict(platform={"system-backend": ref}), image_ids={ref: image})
        for fault in ("pass", "commit", "selection", "scope", "image", "platform", "tag"):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as work:
                path = Path(work) / "manifest.json"
                fixture = json.loads(json.dumps(manifest))
                if fault == "selection":
                    fixture["selection"]["ADDP_INFRA_DATABASE_PROVIDER"] = "mysql"
                if fault == "scope":
                    fixture["selection"]["ADDP_DEPLOYMENT_SCOPE"] = "system-meta-gateway"
                if fault == "platform":
                    fixture["platform"] = "linux/amd64"
                if fault == "tag":
                    fixture["projects"]["platform"]["system-backend"] = "system:latest"
                    fixture["image_ids"]["system:latest"] = image
                if fault == "image":
                    fixture["image_ids"][ref] = "latest"
                path.write_text(json.dumps(fixture))
                run = subprocess.run([sys.executable, "-c", code, path, "d"*40 if fault == "commit" else commit, "linux/arm64"],
                                     capture_output=True, text=True)
                self.assertEqual(run.returncode == 0, fault == "pass", run.stderr)
                if fault == "pass":
                    self.assertEqual(run.stdout, f"system-backend\t{image}\n")

    def test_all_owners_use_the_production_order_and_reject_partial_installation(self):
        cases = ENTRY.read_text().split("installed_cases=(", 1)[1].split(")", 1)[0]
        planned = [line.strip().strip("'").split() for line in cases.splitlines() if line.strip()]
        self.assertEqual(len(planned), 15)
        self.assertCountEqual([(pkg, probe) for module, pkg, probe in planned if module == "service"], [
            ("repository", "TestInstalledServiceCatalog"),
            ("service", "TestInstalledPeriodicTakeover"),
        ])
        for module, pkg, probe in planned:
            files = (ROOT / module / "backend/internal" / pkg).glob("*_test.go")
            self.assertTrue(any(f"func {probe}(" in source.read_text() for source in files), probe)
        stage = ENTRY.read_text().split("    stage=all-owners\n", 1)[1].split("\n  fi\n\n  stage=system-http", 1)[0]
        stubs = r"""
root=$1 work=$2 fault=$3 iam_build_image=builder
addresses=(192.0.2.10) nodes=(owned)
installer_user=install installer_password=obDeployFixture79 runtime_user=runtime system_runtime_password=obRuntimeFixture83
label=owned http_user_suffix=@addp_platform#addp_disposable http_sql_port=2883
sql() {
    case "${6:-}" in
        -e)
            [[ $7 == *collation_name* && $7 == *sub_part* && $7 == *information_schema.routines* &&
               $7 == *event_object_table* && $7 == *action_order,definer,action_statement* ]] || return 16
            if [[ $fault == drift && $1 == 2 && $5 == meta && $pass == repeat ]]; then printf 'revision\t1\t0\nchanged\n'; return; fi
            printf 'revision\t1\t0\ncolumn\nindex\n' ;;
        *) if [[ $# == 3 ]]; then cat >>"$work/grants"; elif [[ $fault == occupied ]]; then echo 1; else echo 0; fi ;;
    esac
}
docker() {
    if [[ $1 == run ]]; then
        [[ "$*" == *'--pull never'* && "$*" == *'ADDP_INFRA_DATABASE_PROVIDER=oceanbase'* ]] || return 10
        [[ "$*" == *'ADDP_MYSQL_PORT=2883'* && "$*" != *"$installer_password"* && "$*" != *"$system_runtime_password"* ]] || return 11
        if [[ "$*" == *domain-test* ]]; then
            [[ "$ADDP_DATABASE_RUNTIME_PASSWORD" == "$system_runtime_password" && "$*" != *ADDP_DATABASE_DEPLOY* ]] || return 15
            [[ "$*" == *"ADDP_TEST_$(echo "$module" | tr 'a-z' 'A-Z')_DEPLOYMENT=1"* &&
               "$*" == *"$probe.test:/run/domain-test:ro"* && "$*" == *"-test.run ^$probe$"* ]] || return 15
            if [[ "$probe" == TestInstalledPeriodicTakeover && "$fault" == missing_takeover ]]; then
                echo "--- PASS: TestInstalledServiceCatalog (0.51s)"
                return 0
            fi
            if [[ "$probe" == TestInstalledTransferApproval ]]; then
                case "$fault" in
                    skipped) echo "    --- SKIP: $probe/subcase (0.01s)" ;;
                    absent) return 0 ;;
                    nonzero) echo "--- PASS: $probe (0.51s)"; return 1 ;;
                esac
            fi
            echo "--- PASS: $probe (0.51s)"
            return 0
        fi
        if [[ "$*" == *acceptance.py* ]]; then
            [[ "$*" == *ADDP_DATABASE_RUNTIME_USER* ]] || return 12
            if [[ $action == history && $owner == agent ]]; then
                [[ $ADDP_DATABASE_DEPLOY_PASSWORD == "$installer_password" ]] || return 17
                [[ "$*" == *ADDP_DATABASE_DEPLOY_USER=install@addp_platform#addp_disposable* ]] || return 13
            else
                [[ "$*" != *ADDP_DATABASE_DEPLOY* ]] || return 14
            fi
            echo "$owner $action" >>"$work/python"
            if [[ $fault != "$action" ]]; then echo "PASS $owner $action"; fi
            return
        fi
        printf '%s\n' "$*" >>"$work/installers"
        if [[ $fault == command && $module == gateway ]]; then return 3; fi
    elif [[ "$*" == *"CREATE TABLE"* ]]; then
        [[ "$MYSQL_PWD" == "$system_runtime_password" && "$*" == *"-P 2883 -u runtime@addp_platform#addp_disposable -D $owner "* ]] || return 15
        echo "$owner $pass" >>"$work/denials"
        if [[ $owner == transfer && $pass == repeat ]]; then
            case $fault in
                overgrant) return 0 ;;
                wrong-error) echo 'ERROR 1045 (28000): access denied' >&2; return 1 ;;
            esac
        fi
        echo 'ERROR 1142 (42000): CREATE command denied' >&2
        return 1
    elif [[ $fault == pending && $owner == standard ]]; then printf 'revision\t1\t2\n'
    elif [[ $fault != empty || $owner != standard ]]; then printf 'revision\t1\t0\n'; fi
}
"""
        stubs += f"installed_cases=({cases})\n"
        services = ["gateway", "system-backend", "meta-worker"] + [name + "-backend" for name in (
            "meta inference workbench manager security orchestrator monitor standard model service asset "
            "catalog graph ontology develop quality transfer agent copilot").split()]
        for fault in ("pass", "missing", "occupied", "pending", "empty", "drift", "command", "read",
                      "unprepared", "history", "overgrant", "wrong-error", "absent", "skipped", "nonzero",
                      "missing_takeover"):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as work:
                selected = services[:-1] if fault == "missing" else services
                (Path(work) / "owner-images.tsv").write_text("".join(f"{s}\tsha256:{i:064x}\n" for i, s in enumerate(selected)))
                result = subprocess.run(["bash", "-euo", "pipefail", "-c", stubs + stage, "_", ROOT, work, fault],
                                        capture_output=True, text=True, timeout=40)
                self.assertEqual(result.returncode == 0, fault == "pass", result.stderr)
                if fault == "missing_takeover":
                    results = (Path(work) / "domain-results.txt").read_text().splitlines()
                    self.assertIn("TestInstalledServiceCatalog PASS", results)
                    self.assertIn("TestInstalledPeriodicTakeover FAIL", results)
                if fault == "pass":
                    actual = (Path(work) / "domain-results.txt").read_text().splitlines()
                    self.assertEqual(actual, [f"{probe} PASS" for _, _, probe in planned])
                    calls = (Path(work) / "installers").read_text().splitlines()
                    self.assertEqual((Path(work) / "python").read_text().splitlines(), [
                        "agent unprepared", "copilot unprepared", "agent write", "copilot write",
                        "agent read", "copilot read", "agent history"])
                    denials = (Path(work) / "denials").read_text().splitlines()
                    expected = ["common", *[s.removesuffix("-backend") for s in services if s != "meta-worker"]]
                    self.assertCountEqual(denials, [f"{o} {phase}" for phase in ("initial", "repeat") for o in expected])
                    self.assertEqual(len(calls), 44)
                    self.assertEqual(calls[:22], calls[22:])
                    self.assertTrue(calls[0].endswith("prepare-database system"))
                    self.assertTrue(calls[1].endswith("prepare-database common"))
                    self.assertEqual(sum(c.endswith(" -m prepare_database") for c in calls), 4)
                    self.assertEqual((Path(work) / "grants").read_text().count("CREATE DATABASE"), 20)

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
ensure_image() { docker image inspect "$1"; }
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
if [[ $fault == full || $fault == column || $fault == swapped || $fault == definition ]]; then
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
        [[ $q == "SET SESSION time_zone='Asia/Shanghai';"* ]] || return 15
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
      *"SELECT shard,id,amount FROM layout_"*)
        [[ "$2" == addp_runtime@addp_drill && "$3" == runtime && $q == *"ORDER BY shard,id" ]] || return 12
        if [[ $fault == swapped && $q == *layout_hybrid* ]]; then
            printf '0\t11\t2.02\n1\t12\t2.01\n'
        else
            printf '0\t11\t2.01\n1\t12\t2.02\n'
        fi
        printf '2\t13\t3.03\n3\t14\t5.04\n' ;;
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
  if [[ $3 == *"SELECT shard,id,amount FROM layout_"*"ORDER BY shard,id" ]]; then
    printf '0\t11\t2.01\n1\t12\t2.02\n2\t13\t3.03\n3\t14\t5.04\n'
  elif [[ $1 == 2 ]]; then
    printf 'before\t101\nsource_only\t303\n'
    if [[ $fault == leak ]]; then printf 'target_only\t404\n'; fi
  fi
}
"""
        event = dict(result="passed", tenant_id="2", principal_id="19", membership_id="9",
                     revoked_assignment_id="31", authorization_version_after=5, administrator_assignment_id="18")
        for fault in ("pass", "occupied", "archive", "nojob", "sqlerror", "failed", "nolog", "same",
                      "scn", "source", "failedrestore", "role", "wrongid", "pending", "revision",
                      "iam", "index", "full", "column", "swapped", "definition", "late", "lost", "leak", "no-http",
                      "numeric-id", "invalid-id", "oversize-id", "bool-version"):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as work:
                d = Path(work)
                invalid = {"numeric-id": {"principal_id": 19}, "invalid-id": {"membership_id": "9 OR 1"},
                           "oversize-id": {"tenant_id": "9223372036854775808"}, "bool-version": {"authorization_version_after": True}}
                row = {**event, **invalid.get(fault, {})}
                (d / "http-oauth.jsonl").write_text('{"http": 401}\n' + ("" if fault == "no-http" else json.dumps(row)))
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", stubs + stage, "_", work, fault],
                                     capture_output=True, text=True, timeout=10)
                self.assertEqual(run.returncode == 0, fault in ("pass", "full"), run.stdout + run.stderr)
                ledger = (d / "sys").read_text()
                if fault in invalid or fault in ("occupied", "archive", "nojob", "sqlerror", "failed", "nolog", "no-http", "pending"):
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
    for name in ("iam.test", "migration.test", "server.test", "engineaccess.test"):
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
                          "case \"$5\" in ./schema|./execution) touch \"$4\"; chmod 700 \"$4\" ;; *) exit 14 ;; esac\n")
            go.chmod(0o700)
            calls = work / "docker-calls.jsonl"
            env = dict(os.environ, PATH=f"{work}:{os.environ['PATH']}", TMPDIR=str(work), DOCKER_CALLS=str(calls),
                       ADDP_BUILD_GOMODCACHE=str(work / "modules"), ADDP_BUILD_GOCACHE=str(work / "build-cache"))
            for key in list(env):
                if key.startswith("ADDP_TEST_OCEANBASE_"):
                    del env[key]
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
            self.assertIn("GOPROXY=", builder)
            self.assertIn("golang:1.24.2-bookworm@sha256:79390b5e5af9ee6e7b1173ee3eac7fadf6751a545297672916b59bfa0ecf6f71", builder)
            self.assertIn(f"{ROOT}:/workspace:ro", builder)
            self.assertIn(f"{work}/modules:/go/pkg/mod", builder)
            self.assertIn(f"{work}/build-cache:/root/.cache/go-build", builder)
            self.assertTrue(all("ADDP_DATABASE_" not in arg for arg in builder))
            self.assertEqual(builder[-4:], ["./internal/iam", "./internal/migration", "./cmd/server", "./internal/engineaccess"])
            self.assertIn('compile_gate manager manager-build.log ./internal/repository', ENTRY.read_text())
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

    def test_offline_bootstrap_requires_executable_consumers_before_network_creation(self):
        binaries = ("oceanbase-common.test", "oceanbase-claim.test", "iam.test", "migration.test", "server.test", "engineaccess.test")
        for mode, bad_file, expected in (("0", None, 42), ("0", "engineaccess.test", 2),
                                          ("manager-search", "repository.test", 2), ("manager-search", "server.test", 2),
                                          ("0", "oceanbase-claim.test", 2), ("meta-scan", "service.test", 2)):
            with self.subTest(mode=mode, bad_file=bad_file), tempfile.TemporaryDirectory() as directory:
                work = Path(directory).resolve()
                for name in binaries:
                    binary = work / name
                    binary.touch(mode=0o600 if name == bad_file else 0o700)
                docker = work / "docker"
                docker.write_text("""#!/bin/sh
echo "$@" >> "$TMPDIR/calls"
case "$1 $2" in
    "compose --env-file") echo oceanbase/oceanbase-ce:4.4.2-lts@sha256:"$(printf '%064d' 0)" ;;
    "image inspect") echo arm64 ;;
    "network create") echo owned-network ;;
    "run --init"*) exit 42 ;;
    "network rm"|"volume ls"|"network ls"|"ps -aq") ;;
    *) exit 77 ;;
esac
""")
                docker.chmod(0o700)
                env = dict(PATH=f"{work}:{os.environ['PATH']}", TMPDIR=str(work),
                           ADDP_TEST_OCEANBASE_PRECOMPILED_DIR=str(work), ADDP_TEST_OCEANBASE_SYSTEM_HTTP=mode)
                run = subprocess.run(["bash", ENTRY], cwd=work, text=True, capture_output=True, env=env, timeout=8)
                self.assertEqual(run.returncode, expected, run.stderr)
                calls = (work / "calls").read_text()
                self.assertEqual("network create" in calls, expected == 42)
                if bad_file:
                    self.assertIn(bad_file, run.stderr)
                evidence, = work.glob("addp-oceanbase-platform.*")
                self.assertIn(f"exit={expected}\ncleanup=passed\n", (evidence / "summary.txt").read_text())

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

    def test_partition_plans_require_pruning_and_both_audit_records(self):
        stage = ENTRY.read_text().split("\nstage=partition-plans\n", 1)[1].split("\nstage=storage-layouts\n", 1)[0]
        script = r"""
work=$1
scenario=$2
tenant=1002
runtime_sql() {
    test "$1" = 1 && test "$2" = -e
    case "$3" in
        'EXPLAIN EXTENDED SELECT payload AS addp_ob_point '*'WHERE shard=0 AND id=1')
            if [[ "$scenario" == unpruned ]]; then echo 'partitions(p[0-3])'; else echo 'partitions(p0)'; fi ;;
        'EXPLAIN EXTENDED SELECT payload AS addp_ob_fanout '*'WHERE id=1')
            case "$scenario" in
                list) echo 'partitions(p0, p1, p2, p3)' ;;
                missing_partition) echo 'partitions(p[0-2])' ;;
                *) echo 'partitions(p[0-3])' ;;
            esac ;;
        'SELECT payload AS addp_ob_point '*) echo 101 ;;
        'SELECT payload AS addp_ob_fanout '*) if [[ "$scenario" == wrong_row ]]; then echo 102; else echo 101; fi ;;
        *) exit 43 ;;
    esac
}
sys_sql() {
    [[ "$1" == 0 && "$2" == -e && "$3" == *'GV$OB_SQL_AUDIT WHERE TENANT_ID=1002 AND RET_CODE=0'* ]]
    [[ "$3" == *'TRACE_ID,PLAN_TYPE,PARTITION_CNT,RETURN_ROWS,MEMSTORE_READ_ROW_COUNT,SSSTORE_READ_ROW_COUNT,ELAPSED_TIME'* ]]
    printf 'point\ttrace-p\t1\t1\t1\t1\t0\t36\n'
    case "$scenario" in
        missing_audit) return 0 ;;
        bad_metric) printf 'fanout\ttrace-f\t3\t4\t1\tNULL\t0\t44\n' ;;
        *) printf 'fanout\ttrace-f\t3\t4\t1\t1\t0\t44\n' ;;
    esac
}
sleep() { SECONDS=$((SECONDS + 16)); }
"""
        for case in ("range", "list", "unpruned", "missing_partition", "wrong_row", "missing_audit", "bad_metric"):
            with self.subTest(case=case), tempfile.TemporaryDirectory() as directory:
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", script + stage, "plans", directory, case],
                                     text=True, capture_output=True, timeout=5)
                self.assertEqual(run.returncode == 0, case in ("range", "list"), run.stderr)
                if case in ("missing_audit", "bad_metric"):
                    self.assertIn("Incomplete partition audit", run.stderr)

    def test_source_plans_require_both_batches_using_resume_runtime(self):
        stage = ENTRY.read_text().split("\nstage=source-plans\n", 1)[1].split("\nstage=system-http\n", 1)[0]
        script = r"""
work=$1
scenario=$2
nodes=(first second third)
addresses=(192.0.2.10 192.0.2.11 192.0.2.12)
observer_home=/root/platform-ob
runtime_user=addp_system_resume_runtime
system_runtime_password=test-only
docker() {
    if [[ "$1" == cp ]]; then
        test "$*" = "cp $work/engineaccess.test first:/root/platform-ob/engineaccess.test"
        return
    fi
    [[ "$1" == exec && "$*" == *'ADDP_MYSQL_HOST=192.0.2.11 '* && "$*" != *ADDP_DATABASE_DEPLOY* ]]
    [[ "$*" == *'ADDP_DATABASE_RUNTIME_USER=addp_system_resume_runtime@addp_platform '* ]]
    [[ "$ADDP_DATABASE_RUNTIME_PASSWORD" == test-only && "$*" == *'-test.run ^TestOceanBaseSourcePlans$ '* ]]
    for n in 1 128; do
        if [[ "$scenario" != "$n" ]]; then echo "plan=source-rules-$n"; fi
    done
    if [[ "$scenario" == skip ]]; then return 0; fi
    echo '--- PASS: TestOceanBaseSourcePlans (0.01s)'
}
"""
        for case in ("ok", "skip", "1", "128"):
            with self.subTest(case=case), tempfile.TemporaryDirectory() as directory:
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", script + stage, "plans", directory, case],
                                     text=True, capture_output=True, timeout=5)
                self.assertEqual(run.returncode == 0, case == "ok", run.stderr)

    def test_installed_manager_profile_uses_runtime_only_and_requires_rollback(self):
        source = ENTRY.read_text()
        stage = source.split("        stage=manager-profile\n", 1)[1].split("\n      fi", 1)[0]
        self.assertIn("$module-revisions.tsv", source.split("stage=manager-profile")[0])
        script = r"""
work=$1
result=$2
module_user=addp_manager_runtime
module_password=fixture
observer_home=/root/platform-ob
nodes=(first-observer)
common_env=(-e ADDP_MYSQL_HOST=192.0.2.10)
docker() {
    if [[ "$1" == cp ]]; then return; fi
    [[ "$1" == exec && "$ADDP_DATABASE_RUNTIME_PASSWORD" == fixture ]]
    [[ "$*" == *"ADDP_TEST_OCEANBASE_PROFILE=1"* ]]
    [[ "$*" == *"ADDP_DATABASE_RUNTIME_USER=addp_manager_runtime@addp_platform"* ]]
    [[ "$*" == *"ADDP_DATABASE_RUNTIME_PASSWORD first-observer /root/platform-ob/oceanbase-manager.test"* ]]
    [[ "$*" == *'-test.run ^TestOceanBaseManagerProfile$ '* ]]
    [[ "$*" != *"ADDP_DATABASE_DEPLOY"* && "$*" != *"fixture"* ]]
    printf -- '    --- %s: TestOceanBaseManagerProfile/wide_replacement (0.01s)\n' "$result"
    echo '--- PASS: TestOceanBaseManagerProfile (0.02s)'
}
"""
        for result in ("PASS", "SKIP"):
            with self.subTest(result=result), tempfile.TemporaryDirectory() as work:
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", script + stage, "profile", work, result],
                                     text=True, capture_output=True)
                self.assertEqual(run.returncode == 0, result == "PASS", run.stderr)
                self.assertIn("--- PASS: TestOceanBaseManagerProfile ", (Path(work) / "manager-profile.log").read_text())

    def test_transaction_recovery_rejects_skipped_checks(self):
        stage = ENTRY.read_text().split("\nverify_transaction_recovery() {\n", 1)[1].split("\n}", 1)[0]
        script = r"""
work=$1
nodes=(one two three)
addresses=(192.0.2.10 192.0.2.11 192.0.2.12)
observer_home=/root/platform-ob
common_runtime_password=disposable
docker() {
    if [[ "$1" == cp ]]; then return; fi
    printf -- '--- PASS: TestOceanBaseTransactionRecovery (0.01s)\n'
    for scenario in rollback_after_event rollback_after_update lost_before_commit lost_after_commit lock_wait deadlock; do
        status=PASS
        if [[ "$scenario" == "$missing" ]]; then status=SKIP; fi
        printf -- '    --- %s: TestOceanBaseTransactionRecovery/%s (0.01s)\n' "$status" "$scenario"
    done
}
"""
        for case in ("lost_after_commit", "deadlock", "lock_wait", "rollback_after_event", "lost_before_commit", "rollback_after_update"):
            with self.subTest(case=case), tempfile.TemporaryDirectory() as directory:
                result = subprocess.run(["bash", "-euo", "pipefail", "-c", script + stage, "tx", directory],
                                        env={**os.environ, "missing": case}, capture_output=True, text=True)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(f"SKIP: TestOceanBaseTransactionRecovery/{case} ",
                              (Path(directory) / "transaction-recovery.log").read_text())

    def test_leader_failure_requires_live_transaction_and_no_partial_writes(self):
        stage = ENTRY.read_text().split("\nstage=failover\n", 1)[1]
        fixture = r"""
work=$1
scenario=$2
check_layouts() { test "$1" = 2 && test "$2" = elected; }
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
http_mode=0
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
            if [[ "$*" == *'ADDP_TEST_OCEANBASE_COMMON_PHASE=ready'* && "$result" != SKIP_READ ]]; then
                printf -- '    --- PASS: TestOceanBaseCommonRuntime/read_consistency (0.01s)\\n'
            fi
            test -n "${ADDP_DATABASE_RUNTIME_PASSWORD:-}" && test -z "${ADDP_DATABASE_DEPLOY_PASSWORD:-}"
            if [[ "$*" == *'ADDP_TEST_OCEANBASE_COMMON_PHASE=ready'* && "$result" != SKIP_RESOURCES ]]; then
                printf -- '--- PASS: TestOceanBaseCommonRuntime/execution_resources (0.01s)\\n'
            fi
            printf -- '--- PASS: TestOceanBaseCommonRuntime (0.01s)\\n'
            if [[ "$*" == *'ADDP_TEST_OCEANBASE_COMMON_PHASE=ready'* ]]; then
                for name in string_order storage_semantics execution_references session_lifecycle named_locks sql_limits execution_references/delete_first_{true,false}_commit_{true,false}; do
                    if [[ "$name" != "$result" ]]; then echo "--- PASS: TestOceanBaseCommonRuntime/$name (0.01s)"; fi
                done
                for outcome in {claim,renew,complete}_{rolled_back,committed}; do
                    conclusion=PASS
                    if [[ "$result" = "$outcome" ]]; then conclusion=SKIP; fi
                    printf -- '        --- %s: TestOceanBaseCommonRuntime/worker_commit_recovery/%s (0.01s)\\n' "$conclusion" "$outcome"
                done
            fi
            ;;
        *'-test.run ^TestOceanBaseTransactionRecovery$'*)
            test -n "$ADDP_DATABASE_RUNTIME_PASSWORD" && test -z "${ADDP_DATABASE_DEPLOY_PASSWORD:-}"
            echo '--- PASS: TestOceanBaseTransactionRecovery (0.01s)'
            for name in rollback_after_event rollback_after_update lost_before_commit lost_after_commit lock_wait deadlock; do
                echo "--- PASS: TestOceanBaseTransactionRecovery/$name (0.01s)"
            done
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
            if [[ "$result" != query_results ]]; then echo '--- PASS: TestOceanBaseClaimSkipsLockedHead/query_results (0.01s)'; fi
            for name in claim claim-next recovery authorized-count authorized-page; do
                if [[ "$name" != "$result" ]]; then echo "plan=$name"; fi
            done
            if [[ "$result" == SKIP ]]; then result=SKIP; else result=PASS; fi
            printf -- '--- %s: TestOceanBaseClaimSkipsLockedHead (0.01s)\\n' "$result"
            ;;
    esac
}
"""
        for result in ("PASS", "SKIP", "SKIP_IDS", "SKIP_RESOURCES", "WRONG_ZONE", "RETRY", "TIMEOUT", "WRONG_ERROR"):
            with self.subTest(result=result), tempfile.TemporaryDirectory() as directory:
                work = Path(directory)
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", script + stage, "claim", ROOT, work, result],
                                     text=True, capture_output=True, env=env)
                self.assertEqual(run.returncode == 0, result in ("PASS", "RETRY"), run.stderr)
                if result == "PASS":
                    with tempfile.TemporaryDirectory() as skipped:
                        missing = subprocess.run(["bash", "-euo", "pipefail", "-c", script + stage,
                                                  "claim", ROOT, skipped, "SKIP_READ"],
                                                 text=True, capture_output=True, env=env)
                        self.assertNotEqual(missing.returncode, 0)
                        self.assertIn("--- PASS: TestOceanBaseCommonRuntime ", (Path(skipped) / "common-ready.log").read_text())
                        self.assertFalse((Path(skipped) / "claim.log").exists())
                system_sql = (work / "sys.sql").read_text()
                self.assertIn("SET SESSION ob_query_timeout=100000000;", system_sql)
                self.assertIn("module=timezone tenant='addp_platform' infile='etc/'", system_sql)
                self.assertIn("ob_tcp_invited_nodes='127.0.0.1,::1,192.0.2.10'", system_sql)
                timezones = (work / "claim-timezone.tsv").read_text().splitlines()
                if result == "SKIP_RESOURCES":
                    self.assertIn("--- PASS: TestOceanBaseCommonRuntime ", (work / "common-ready.log").read_text())
                    self.assertFalse((work / "claim.log").exists())
                    continue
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
                        self.assertIn("ADDP_TEST_OB_SECOND=192.0.2.11", call)
                        self.assertNotIn("ADDP_DATABASE_DEPLOY_", call)
                        self.assertIn("ADDP_TEST_OB_SECOND=192.0.2.11", call)
                claim, = [call for call in calls if "ADDP_TEST_OCEANBASE_CLAIM=1" in call]
                self.assertIn("ADDP_TEST_OB_FIRST=192.0.2.10 -e ADDP_TEST_OB_SECOND=192.0.2.11", claim)
                self.assertIn("ADDP_DATABASE_RUNTIME_PASSWORD first-observer /root/platform-ob/oceanbase-claim.test", claim)
                self.assertNotIn("ADDP_DATABASE_DEPLOY_", claim)

        for missing in ("string_order", "storage_semantics", "execution_references", "session_lifecycle", "named_locks",
                        "sql_limits", "execution_references/delete_first_true_commit_false", "query_results", "claim-next"):
            with self.subTest(missing=missing), tempfile.TemporaryDirectory() as directory:
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", script + stage, "claim", ROOT, directory, missing],
                                     text=True, capture_output=True, env=env)
                self.assertNotEqual(run.returncode, 0)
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
        stage = ENTRY.read_text().split("\nstage=system-installation\n", 1)[1].split("\nstage=system-published-catalog\n", 1)[0]
        script = """
work=$1
result=$2
iam49=${3:-}
iam_hosts=192.0.2.10:2881,192.0.2.11:2881,192.0.2.12:2881,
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
        if [[ "$*" == *"^TestOceanBaseIAM49Upgrade$"* ]]; then
            if [[ "$result" == PASS ]]; then echo "--- PASS: TestOceanBaseIAM49Upgrade (0.01s)"; fi
            return 0
        fi
        for name in registry_restrict registry_queries simple_platform_administrator simple_platform_administrator/identity_integrity; do
            if [[ "$result" != "$name" ]]; then echo "--- PASS: TestOceanBaseSystemInstallation/$name (0.01s)"; fi
        done
        if [[ "$*" = *"ADDP_TEST_OCEANBASE_SYSTEM_INSTALL=$result "* ]]; then
            printf -- '--- SKIP: TestOceanBaseSystemInstallation (0.01s)\\n'
        else
            printf -- '--- PASS: TestOceanBaseSystemInstallation (0.01s)\\n'
        fi
    fi
}
"""
        for result in ("PASS", "clean", "resume", "registry_queries", "registry_restrict", "simple_platform_administrator/identity_integrity"):
            with self.subTest(result=result), tempfile.TemporaryDirectory() as directory:
                work = Path(directory)
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", script + stage, "install", work, result],
                                     text=True, capture_output=True)
                self.assertEqual(run.returncode == 0, result == "PASS", run.stderr)
                copy, *executions = (work / "docker.txt").read_text().splitlines()
                self.assertIn("first-observer:/root/platform-ob/oceanbase-system-server.test", copy)
                modes = ("clean",) if result not in ("PASS", "resume") else ("clean", "resume")
                sql = (work / "sql.txt").read_text()
                self.assertEqual(sql.count("DROP DATABASE system;"), len(modes))
                self.assertEqual(sql.count("CREATE DATABASE system;"), len(modes))
                self.assertNotIn("DROP DATABASE common", sql)
                for mode, execution in zip(modes, executions, strict=True):
                    self.assertIn(f"ADDP_TEST_OCEANBASE_SYSTEM_INSTALL={mode}", execution)
                    self.assertIn("ADDP_INFRA_DATABASE_PROVIDER=oceanbase", execution)
                    self.assertIn("ADDP_MYSQL_HOST=192.0.2.10", execution)
                    self.assertIn(f"ADDP_DATABASE_DEPLOY_USER=addp_system_{mode}_deploy@addp_platform", execution)
                    self.assertIn(f"ADDP_DATABASE_RUNTIME_USER=addp_system_{mode}_runtime@addp_platform", execution)
                    self.assertIn("^TestOceanBaseSystemInstallation$", execution)
                    self.assertIn(f"GRANT SELECT ON system.* TO 'addp_system_{mode}_runtime'@'192.0.2.10';", sql)
                    for schema in ("common", "system"):
                        self.assertIn(f"GRANT ALL ON {schema}.* TO 'addp_system_{mode}_deploy'@'192.0.2.10' WITH GRANT OPTION;", sql)

        for result in ("PASS", "missing_upgrade", "clean"):
            with self.subTest(upgrade=result), tempfile.TemporaryDirectory() as directory:
                work = Path(directory)
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", script + stage, "install", work, result, "v49"],
                                     text=True, capture_output=True)
                self.assertEqual(run.returncode == 0, result == "PASS", run.stderr)
                calls = [line for line in (work / "docker.txt").read_text().splitlines() if line.startswith("exec ")]
                self.assertIn("oceanbase-system-v49.test", calls[0])
                self.assertIn("ADDP_TEST_OCEANBASE_SYSTEM_INSTALL=clean ", calls[0])
                if result == "clean":
                    self.assertEqual(len(calls), 1)
                    continue
                self.assertIn("oceanbase-system-server.test", calls[1])
                self.assertIn("^TestOceanBaseIAM49Upgrade$", calls[1])
                self.assertIn("ADDP_TEST_OCEANBASE_SYSTEM_INSTALL=upgrade ", calls[1])
                for call in calls[:2]:
                    self.assertIn("ADDP_DATABASE_DEPLOY_USER=addp_system_upgrade_deploy@", call)
                    self.assertIn("ADDP_DATABASE_RUNTIME_USER=addp_system_upgrade_runtime@", call)
                databases = (work / "sql.txt").read_text().count("CREATE DATABASE system;")
                self.assertEqual(databases, 3 if result == "PASS" else 1)
                self.assertEqual(len(calls), 4 if result == "PASS" else 2)

    def test_published_catalog_uses_only_public_manifests_and_runtime_after_resume(self):
        stage = ENTRY.read_text().split("\nstage=system-published-catalog\n", 1)[1].split("\nstage=source-plans\n", 1)[0]
        script = """
work=$1
result=$2
nodes=(first-observer)
addresses=(192.0.2.10)
observer_home=/root/platform-ob
runtime_user=addp_system_resume_runtime
system_runtime_password=fixture
docker() {
    if [[ "$1" == cp ]]; then
        [[ "$2" == "$work/iam-manifests" && "$3" == "first-observer:$observer_home/iam-manifests" ]]
        return
    fi
    [[ "$1" == exec && "$ADDP_DATABASE_RUNTIME_PASSWORD" == fixture && "$*" != *DEPLOY* ]]
    [[ "$*" == *"ADDP_DATABASE_RUNTIME_USER=addp_system_resume_runtime@addp_platform"* ]]
    [[ "$*" == *"ADDP_TEST_OCEANBASE_IAM_MANIFESTS=$observer_home/iam-manifests"* ]]
    [[ "$*" == *"oceanbase-iam-migration.test -test.run ^TestOceanBasePublishedCatalog$ "* ]]
    echo "--- $result (0.01s)"
}
"""
        for result in ("PASS: TestOceanBasePublishedCatalog", "SKIP: TestOceanBasePublishedCatalog",
                       "PASS: TestOceanBasePublishedCatalogExtra"):
            with self.subTest(result=result), tempfile.TemporaryDirectory() as directory:
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", script + stage, "catalog", directory, result],
                                     cwd=ROOT, capture_output=True, text=True)
                self.assertEqual(run.returncode == 0, result == "PASS: TestOceanBasePublishedCatalog", run.stderr)
                staged = Path(directory) / "iam-manifests"
                actual = {p.relative_to(staged) for p in staged.rglob("*") if p.is_file()}
                expected = {p.relative_to(ROOT) for p in ROOT.glob("*/authorization/permissions.yaml")}
                self.assertEqual(actual, expected | {Path("system/authorization/builtin_roles.yaml")})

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
        *DBA_OB_TABLEGROUP_TABLES*) test -s "$work/prepared-sql" ;;
        *) if [[ -e "$work/prepared" ]]; then cat >"$work/prepared-sql"; else cat >"$work/sql.txt"; fi ;;
    esac
}
docker() {
    test "$*" = 'exec -e ADDP_DATABASE_DEPLOY_USER=installer@addp_platform#addp_disposable -e ADDP_DATABASE_DEPLOY_PASSWORD system /release/meta prepare-database'
    test "$ADDP_DATABASE_DEPLOY_PASSWORD" = "$installer_password"
    touch "$work/prepared"
}
"""
        for existing, layout in (("0", ""), ("0", "baseline"), ("0", "grouped"), ("1", "grouped")):
            with self.subTest(existing=existing, layout=layout), tempfile.TemporaryDirectory() as directory:
                work = Path(directory)
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", stubs + stage, "meta", work],
                                     env=dict(os.environ, existing=existing, meta_layout=layout),
                                     text=True, capture_output=True, timeout=8)
                self.assertEqual(run.returncode == 0, existing == "0", run.stderr)
                self.assertEqual((work / "prepared").exists(), existing == "0")
                ddl = work / "prepared-sql"
                if existing == "0" and layout == "grouped":
                    tables = ("meta_item", "authorization_basis_revisions", "data_item_changes", "catalog_feed_position")
                    self.assertEqual(ddl.read_text().splitlines(), ["CREATE TABLEGROUP addp_meta_inventory SHARDING = 'NONE';"]
                                     + [f"ALTER TABLE meta.{table} TABLEGROUP = 'addp_meta_inventory';" for table in tables]
                                     + ["CALL DBMS_BALANCE.TRIGGER_PARTITION_BALANCE();"])
                else:
                    self.assertFalse(ddl.exists())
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
        self.assertIn('-w "/workspace/$module/backend"', source)
        self.assertIn('compile_gate meta meta-build.log ./internal/service', source)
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

    def test_meta_inventory_layout_requires_stable_replicas_and_complete_final_transactions(self):
        stage = ENTRY.read_text().split('docker stop --time 10 "$meta_worker" "$meta_http" >/dev/null\n', 1)[1]
        stage = stage.split("  else\n  verify_http()", 1)[0]
        stub = r"""
work=$1 root=$2 credentials=$1 meta_layout=$3 change=$4 batch_count=$5 http_mode=meta-scan tenant=1002
nodes=(first second third)
addresses=(a b c)
observer_home=/acceptance
meta_user=addp_meta_runtime
sys_sql() {
  [[ "$3" == *'TENANT_ID=1002'* ]]
  cat "$work/replicas"
  if [[ -e "$work/calls" && "$change" == drift ]]; then echo moved; fi
}
sql() {
  [[ "$2" == root@addp_platform && "$5" == *'GV$OB_SQL_AUDIT'* && "$5" != *QUERY_SQL* ]]
  cat "$work/audit"
}
docker() {
  if [[ "$1" == exec ]]; then
    echo "$*" >"$work/calls"
    for i in 0 1; do
      echo "scope=$i rows=$ADDP_TEST_CATALOG_FEED_SIZE batches=$batch_count barrier_included_before_wait=1ms tenant_wait=2ms first_update=1s first_return_to_commit_response=1.1s total=2.103s"
    done
    echo '--- PASS: TestCatalogFeedConcurrentAppend/inventory (1s)'
    echo '--- PASS: TestCatalogFeedConcurrentAppend (2s)'
  fi
}
"""
        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp)
            (work / "meta.env").touch()
            (work / "meta-scan.json").write_text(json.dumps(dict(sha="a" * 40, result="passed")))
            (work / "servers.tsv").write_text("a\tz1\tACTIVE\nb\tz2\tACTIVE\nc\tz3\tACTIVE\n")
            tables = ["meta_item", "authorization_basis_revisions", "data_item_changes", "catalog_feed_position"]
            names = tables + ["uq_meta_item_fingerprint", "idx_meta_item_node", "idx_meta_item_engine_tenant",
                              "idx_data_item_changes_source", "uq_catalog_feed_seq"]
            (work / "meta-group.tsv").write_text("".join(t + "\tNONE\n" for t in tables))
            def placements(leaders):
                return "".join(f"{name}\t{tablet}\t{leaders[tablet]}\tz{zone}\t{ip}\t"
                               f"{'LEADER' if leaders[tablet] == zone else 'FOLLOWER'}\tFULL\n"
                               for tablet, name in enumerate(names) for zone, ip in enumerate("abc", 1))
            together = placements([3] * 9)
            apart = placements([3, 1, 2, 2, 3, 3, 3, 2, 2])
            def inventory_audit(full_count, tail):
                data = ("1\tb\told\tsql\t9\t700\t90\t0\t0\t800\tUPDATE\n"
                        "2\tc\tseed\tinsert\t10\t800\t5\t0\t0\t100\tINSERT\n")
                for side, ip in enumerate("ca"):
                    tx = 11 + side
                    start = 3 + side * (full_count + 1)
                    for batch in range(full_count):
                        i = side * full_count + batch
                        data += f"{start+batch}\t{ip}\tt{i}\tsql\t{tx}\t900\t{10+i}\t0\t0\t800\tUPDATE\n"
                    data += f"{start+full_count}\t{ip}\ttail{side}\tsql\t{tx}\t200\t99\t2\t0\t{tail}\tUPDATE\n"
                return data

            audit = inventory_audit(2, 1)
            def run(layout, replicas, data=audit, drift="", size=1601, batches=3):
                (work / "calls").unlink(missing_ok=True)
                (work / "replicas").write_text(replicas)
                (work / "audit").write_text(data)
                return subprocess.run(["bash", "-euc", stub + stage, "_", tmp, ROOT, layout, drift, str(batches)],
                                      env=dict(os.environ, ADDP_TEST_CATALOG_FEED_SIZE=str(size)),
                                      capture_output=True, text=True, timeout=8)
            for layout, rows in (("baseline", apart), ("grouped", together)):
                for size, full_count, tail in ((401, 0, 401), (1601, 2, 1), (3201, 4, 1)):
                    with self.subTest(layout=layout, size=size):
                        result = run(layout, rows, inventory_audit(full_count, tail), size=size, batches=full_count+1)
                        self.assertEqual(result.returncode, 0, result.stderr)
                        calls = (work / "calls").read_text()
                        self.assertIn("ADDP_MYSQL_HOST=c -e ADDP_TEST_META_PEER=a -e ADDP_TEST_META_READER=b", calls)
                        self.assertIn(f"ADDP_TEST_CATALOG_FEED_SIZE={size} ", calls)
                        report = json.loads((work / "meta-layout.json").read_text())
                        self.assertEqual(report["layout"], layout)
                        writers = report["writers"]
                        self.assertEqual([w["tx_id"] for w in writers], ["11", "12"])
                        self.assertEqual([w["rpc_per_full_batch"] for w in writers],
                                         [list(range(10, 10 + full_count)), list(range(10 + full_count, 10 + 2 * full_count))])
                        self.assertEqual([w["full_batch_elapsed_us"] for w in writers], [[900] * full_count] * 2)
                        self.assertEqual([w["full_batch_retries"] for w in writers], [[0] * full_count] * 2)
            self.assertNotEqual(run("baseline", together).returncode, 0)
            observer = import_module("scripts.test.platform-oceanbase-meta-scan")
            (work / "meta-layout-before.tsv").write_text(placements([3] * 8 + [2]))
            with self.assertRaises(SystemExit) as pending:
                observer.inventory_hosts(work, "grouped")
            self.assertEqual(pending.exception.code, 3)
            self.assertNotEqual(run("grouped", together.replace("FULL", "LOGONLY", 1)).returncode, 0)
            self.assertNotEqual(run("grouped", together, drift="drift").returncode, 0)
            # Preserve the global row counts and both transactions, but move one tail to the wrong writer.
            swapped = audit.replace("\t10\t0\t0\t800\t", "\t10\t0\t0\t1\t").replace(
                "tail1\tsql\t12\t200\t99\t2\t0\t1\t", "tail1\tsql\t12\t200\t99\t2\t0\t800\t")
            self.assertIn("unexpected writer batches", run("grouped", together, swapped).stderr)
            for bad in (audit.rsplit("\n", 2)[0], audit.replace("\t1\tUPDATE", "\t2\tUPDATE"),
                        audit.replace("t3", "t2"), audit.replace("\t12\t900", "\t11\t900", 1),
                        audit.replace("\t12\t", "\t11\t"),
                        audit.replace("t2\tsql", "t2\tother"), audit.replace("\t0\t800", "\t1\t800"),
                        audit.replace("\t13\t0", "\tNULL\t0"), audit.replace("\ta\tt3", "\tb\tt3")):
                self.assertNotEqual(run("grouped", together, bad).returncode, 0)

    def test_worker_fault_rechecks_task_leader_and_preserves_processes(self):
        stage = ENTRY.read_text().split("      stage=meta-worker-placement\n", 1)[1]
        stage = stage.split('    elif ! "${driver[@]}"', 1)[0]
        stubs = r"""
work=$1
result=$2
tenant=1002
system_http=system gateway_http=gateway meta_http=meta
meta_worker=first peer_worker=second odp_http=odp meta_user=meta_runtime
nodes=(namespace observer2 observer3)
addresses=(192.0.2.10 192.0.2.11 192.0.2.12)
iam_fault_node=
sys_sql() {
    [[ "$3" == *"TABLE_NAME='task_executions'"* && "$3" == *"DATABASE_NAME='common'"* ]] || return 7
    local address=192.0.2.12
    if [[ -s "$work/stopped" || ( "$result" == moved && -f "$work/worker-inject" ) ]]; then
        address=192.0.2.11
    fi
    printf '1002\t%s\n' "$address"
}
sql() {
    [[ "$5" == *"PROXY_SESSID > 0"* && "$5" == *"USER='meta_runtime'"* ]]
    printf '192.0.2.11\t45\n'
}
docker() {
    case "$1" in
        inspect)
            if [[ "$4" == observer3 ]]; then echo false; return; fi
            [[ "${*:4}" == 'system gateway meta first second odp' ]] || return 8
            for name in "${@:4}"; do
                if [[ -s "$work/stopped" && "$result" == restarted && "$name" == first ]]; then
                    echo "$name true 44 now 1"
                else
                    echo "$name true 22 before 0"
                fi
            done ;;
        stop)
            if [[ "$*" == 'stop --time 10 second' ]]; then return; fi
            echo "$*" >>"$work/stopped"
            [[ "$*" == 'stop --time 0 observer3' && -s "$work/worker-stop-ns" ]] ;;
        logs) : ;;
        *) return 9 ;;
    esac
}
probe() {
    [[ "$1" == --worker-failover ]]
    touch "$work/worker-inject"
    for i in {1..200}; do
        if [[ -s "$work/worker-elected-ns" || -e "$work/finish" ]]; then
            if [[ "$result" == expired ]]; then return 12; fi
            return 0
        fi
        sleep .02
    done
    return 1
}
driver=(probe)
trap 'touch "$work/finish"; wait' EXIT
"""
        for result in ("passed", "moved", "restarted", "expired"):
            with self.subTest(result=result), tempfile.TemporaryDirectory() as directory:
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", stubs + stage, "worker", directory, result],
                                     capture_output=True, text=True, timeout=8)
                self.assertEqual(run.returncode == 0, result == "passed", run.stdout + run.stderr)
                if result == "expired":
                    self.assertEqual(run.returncode, 12)
                    self.assertTrue((Path(directory) / "worker-after.txt").is_file())
                stopped = Path(directory) / "stopped"
                if result == "moved":
                    self.assertFalse(stopped.exists())
                else:
                    self.assertEqual(stopped.read_text().splitlines(), ["stop --time 0 observer3"])
                    self.assertIn("192.0.2.11", (Path(directory) / "worker-after.tsv").read_text())

    def test_worker_lease_rejects_fencing_expiry_regression_and_reclaim(self):
        scan = import_module("scripts.test.platform-oceanbase-meta-scan")
        original = dict(token="a", owner="worker-1", deadline="10:02:00", remaining=120, status="running", attempt=1)
        renewed = dict(original, deadline="10:02:30")
        scan.verify_lease(renewed, original, original)
        for change in [dict(token="b"), dict(owner="worker-2"), dict(remaining=0), dict(attempt=2),
                       dict(deadline="10:02:00"), dict(status="failed")]:
            with self.subTest(change=change), self.assertRaises(scan.claim.ClaimError):
                scan.verify_lease(dict(renewed, **change), original, renewed)

    def test_worker_failover_spans_initial_deadline_and_records_odp_gap(self):
        scan = import_module("scripts.test.platform-oceanbase-meta-scan")
        def sample(age, expiry):
            return [dict(owner="worker-1", token="digest-only", status="running", attempt=1,
                         age=age*10**6, remaining=(expiry-age)*10**6, lifetime=expiry*10**6, deadline=str(expiry))]
        for renew in (True, False):
            with self.subTest(renew=renew), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                (root / "worker-stop-ns").write_text("1")
                (root / "worker-elected-ns").write_text("2")
                readings = iter([sample(0, 120), sample(27, 120), subprocess.TimeoutExpired("query", 8),
                                 sample(39, 159), sample(61, 180), sample(91, 210 if renew else 180),
                                 sample(123, 210 if renew else 180)])
                def read(_):
                    value = next(readings)
                    if isinstance(value, Exception):
                        raise value
                    return value
                report = {}
                with patch.object(scan, "source_count", return_value=1), patch.object(scan.time, "sleep"):
                    if renew:
                        scan.observe_renewals(read, "id", "worker-1", "source", root, report)
                        self.assertEqual(report["held_past_initial_expiry_us"], 3_000_000)
                    else:
                        with self.assertRaisesRegex(scan.claim.ClaimError, "original lease"):
                            scan.observe_renewals(read, "id", "worker-1", "source", root, report)
                self.assertTrue((root / "worker-inject").exists())
                log = (root / "worker-samples.jsonl").read_text()
                self.assertNotIn("digest-only", log + json.dumps(report))
                self.assertIn("TimeoutExpired", log)

    def test_worker_expiry_diagnostic_rejects_premature_expiry_and_multiple_starts(self):
        scan = import_module("scripts.test.platform-oceanbase-meta-scan")
        running = dict(owner="worker-1", token="digest-only", status="running", attempt=1, age=27_000_000,
                       remaining=93_000_000, lifetime=120_000_000, deadline="10:02:00")
        failure = dict(code="meta.execution.lease_expired_recovery_required", duration_us=120_001_000, starts=1)
        for change in ({}, dict(code="unknown"), dict(starts=2), dict(duration_us=119_000_000)):
            with self.subTest(change=change), tempfile.TemporaryDirectory() as directory:
                report = dict(result="failed")
                readings = iter([[running], [running], [dict(status="failed", attempt=1, token=None)],
                                 [dict(failure, **change)]])
                with patch.object(scan, "source_count", return_value=1), patch.object(scan.time, "sleep"):
                    if change:
                        with self.assertRaisesRegex(scan.claim.ClaimError, "unexpected failed scan"):
                            scan.observe_renewals(lambda _: next(readings), "id", "worker-1", "source", Path(directory), report)
                    else:
                        scan.observe_renewals(lambda _: next(readings), "id", "worker-1", "source", Path(directory), report)
                        self.assertEqual(report["failed_scan"], failure)
                        self.assertEqual(report["result"], "failed")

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
                return "5.7.25-OceanBase_CE-v4.4.2.1", "MYSQL", "READ-COMMITTED", "STRONG", "Asia/Shanghai", "utf8mb4", "utf8mb4_0900_bin"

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
        self.assertIn("collation_name", statements[2][0])
        self.assertIn("sub_part", statements[3][0])
        self.assertIn("@@session.time_zone", statements[0][0])
        self.assertIn("@@session.character_set_connection", statements[0][0])
        self.assertIn("@@session.collation_connection", statements[0][0])
        # Evaluate the actual lease predicate with deterministic clocks, one microsecond apart.
        import sqlite3
        predicate = statements[-1][0].split("WHERE ", 1)[1]
        predicate = predicate.replace("CURRENT_TIMESTAMP(6)", "'2026-01-01 12:00:00.000001'")
        predicate = predicate.replace("UTC_TIMESTAMP(6)", "'2026-01-01 04:00:00.000001'")
        conn = sqlite3.connect(":memory:")
        self.addCleanup(conn.close)
        for micros, live in ((0, 0), (1, 0), (2, 1)):
            with self.subTest(micros=micros):
                query = ("SELECT " + predicate + " FROM (SELECT 'worker' role, 'up' status, "
                         "NULL stopped_at, ? lease_expires_at) i")
                self.assertEqual(conn.execute(query, (f"2026-01-01 12:00:00.{micros:06d}",)).fetchone(), (live,))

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
                    env = ["TZ=Asia/Shanghai", "ADDP_INFRA_DATABASE_PROVIDER=oceanbase", "ADDP_MYSQL_HOST=odp", "ADDP_MYSQL_PORT=2883",
                           "ADDP_MYSQL_SSLMODE=disable", "ADDP_DATABASE_RUNTIME_USER=runtime@tenant#cluster",
                           "ADDP_DATABASE_RUNTIME_PASSWORD=private"]
                    if fault == "empty_tls":
                        env.append("ADDP_MYSQL_SSLMODE=")
                    if name == "meta-worker":
                        if fault == "zone":
                            env.append("TZ=UTC")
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
            if fault == "stale":
                rows.append(["meta", "scan", "previous-host", "meta-workera"])
            databases = {name: dict(schema=("b" if fault == "schema" else "a") * 64,
                                    revisions=[[name, 1, int(fault == "pending")]]) for name in owners}
            if fault == "missing":
                del databases["system"]
            return json.dumps(dict(version="5.7.25-OceanBase_CE-v4.4.2.1", mode="MYSQL", databases=databases,
                                   zone="UTC" if fault == "session_zone" else "Asia/Shanghai",
                                   collation="utf8mb4_general_ci" if fault == "collation" else "utf8mb4_0900_bin",
                                   charset="latin1" if fault == "charset" else "utf8mb4",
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
            for failure in ("zone", "session_zone", "charset", "collation", "stale", "binding", "deploy", "init", "image",
                            "missing", "weak", "pending", "duplicate", "schema", "worker", "process"):
                fault = failure
                with self.subTest(fault=fault), self.assertRaises(ValueError):
                    api.release_snapshot(evidence, "restarted")
                self.assertFalse((evidence / "restarted.json").exists())
            # Both Common clients default to disable when the release variable is empty.
            fault = "empty_tls"
            api.release_snapshot(evidence, "restarted")
            self.assertEqual(len(json.loads((evidence / "restarted.json").read_text())["workers"]), 5)

    def test_snapshot_mode_cannot_fall_through_to_cluster_creation(self):
        for phase, restore in (("", ""), ("unknown", ""), ("installed", "1")):
            env = dict(os.environ, ADDP_TEST_OCEANBASE_RELEASE_PHASE=phase, ADDP_TEST_OCEANBASE_EVIDENCE="/invalid",
                       ADDP_TEST_OCEANBASE_RESTORE=restore)
            result = subprocess.run(["bash", ENTRY], env=env, text=True, capture_output=True)
            self.assertEqual(result.returncode, 2, result.stderr)
            self.assertNotIn("OceanBase evidence:", result.stdout)

    def test_tenant_bootstrap_waits_before_mfa_without_replaying_login(self):
        iam = import_module("scripts.test.platform-oceanbase-system-http")
        for now, expected in ((301, 32), (335, 0)):
            with self.subTest(now=now), tempfile.TemporaryDirectory() as tmp:
                work = Path(tmp)
                (work / "bootstrap-totp-next-window").write_text("330")
                (work / "oauth-test-administrators.json").write_text(
                    json.dumps({"platform.system_administrator": ["fixture", "password", "key"]}))
                system = iam.SystemAPI("gateway")
                calls = []
                with patch.object(iam.time, "time", return_value=now), patch.object(
                        iam.time, "sleep", side_effect=calls.append), patch.object(
                        system, "login", side_effect=RuntimeError("MFA rejected")) as login:
                    with self.assertRaisesRegex(RuntimeError, "MFA rejected"):
                        iam.create_tenant(work, system, "code", "user")
                    login.assert_called_once()
                    self.assertEqual(calls, [expected])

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
observer_home=/root/platform-ob
common_runtime_password=fixture-only
http_user_suffix=@addp_platform#addp_disposable
http_sql_port=2883
nodes=(sql-endpoint iam-leader third-observer)
addresses=(192.0.2.10 192.0.2.11 192.0.2.12)
verify_http() {
    printf '%s\n' "$1" >>"$work/order.txt"
    if [[ "$1" == after-switch ]]; then
        [[ -s "$work/http-fault-new-leader-ns" && -s "$work/http-fault-valid-recovered-ns" ]]
    fi
}
docker() {
    if [[ "$1" == exec && "$*" == *'ADDP_TEST_OB_ODP_SESSION=1'* ]]; then
        [[ "$ADDP_DATABASE_RUNTIME_PASSWORD" == fixture-only && "$*" != *ADDP_DATABASE_DEPLOY* ]]
        [[ "$*" == *'ADDP_DATABASE_RUNTIME_USER=addp_common_runtime@addp_platform#addp_disposable'* ]]
        [[ "$*" == *'ADDP_MYSQL_HOST=192.0.2.10 -e ADDP_MYSQL_PORT=2883'* ]]
        [[ "$*" == *'sql-endpoint /root/platform-ob/oceanbase-common.test -test.run ^TestOceanBaseODPSession$'* ]]
        if [[ "$result" == no-ready ]]; then echo no-ready >>"$work/order.txt"; return 1; fi
        echo pool-ready >>"$work/order.txt"
        echo ODP_SESSION_READY
        until [[ -f "$work/recovered" ]]; do sleep 0.05; done
        if [[ "$result" == skipped ]]; then echo '--- SKIP: TestOceanBaseODPSession (0.01s)'; return; fi
        if [[ "$result" != no-lock ]]; then echo '--- PASS: TestOceanBaseODPSession/named_locks (0.01s)'; fi
        echo '--- PASS: TestOceanBaseODPSession (0.01s)'
        if [[ "$result" == probe-error ]]; then return 1; fi
        return 0
    fi
    if [[ "$*" == 'exec sql-endpoint touch /root/platform-ob/odp-recovered' ]]; then
        [[ -s "$work/http-fault-new-leader-ns" && -f "$work/http-fault-finished" ]]
        echo pool-resume >>"$work/order.txt"
        touch "$work/recovered"
        return
    fi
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
    elif [[ "$result" != no-live-session ]]; then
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
                             ("odp-failover", "no-live-session"), ("odp-failover", "no-ready"),
                             ("odp-failover", "no-lock"), ("odp-failover", "skipped"), ("odp-failover", "probe-error")):
            with self.subTest(mode=mode, result=result), tempfile.TemporaryDirectory() as directory:
                run = subprocess.run(["bash", "-euo", "pipefail", "-c", stubs + stage,
                                      "fault", directory, mode, result],
                                     text=True, capture_output=True, timeout=8)
                self.assertEqual(run.returncode == 0, result == "passed", run.stderr)
                work = Path(directory)
                order = (work / "order.txt").read_text().splitlines()
                if result in ("no-live-session", "no-ready"):
                    self.assertEqual(order, ["before-switch"] + (["no-ready"] if result == "no-ready" else []))
                    self.assertFalse((work / "http-fault-started-ns").exists())
                    continue
                expected = ["before-switch", "seeded", "stopped", "after-switch"]
                if mode == "odp-failover":
                    expected.insert(1, "pool-ready")
                    expected.append("pool-resume")
                self.assertEqual(order, expected)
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
