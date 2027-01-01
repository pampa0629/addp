#!/usr/bin/env python3
"""Select one module gate from the shared ADDP change-impact matrix."""

from __future__ import annotations

import argparse
import ast
import hashlib
import importlib.util
import json
import os
import re
import subprocess
import sys
import tempfile
import tomllib
from concurrent.futures import ThreadPoolExecutor
from functools import lru_cache
from pathlib import Path


class SelectionError(RuntimeError):
    pass


CSV_PLUGIN_FILES = {"common/format/plugins/csv/plugin.go", "common/format/plugins/csv/plugin_test.go"}
RELEASE_REGISTRATION = {".github/workflows/release-and-t2-gates.yml", "scripts/ci/check-t2-ci-registration_test.py"}


REUSABLE_RELEASE_GATES = (
    "common-hdfs", "common-redis", "common-redis-core", "common-tidb", "common-neo4j",
    "common-falkordb", "manager-mongodb-security", "common-rustfs", "monitor-traces",
)


def actions_api(endpoint: str, environment: dict[str, str]) -> str:
    if endpoint.endswith("/logs"):
        # The log endpoint redirects to signed storage. Keep credentials out of
        # argv and let curl strip Authorization when the destination host changes.
        job_id = int(endpoint.split("/")[-2])
        token = environment.get("ADDP_CI_GH_TOKEN")
        if not token:
            print(f"PR job {job_id}: missing log credential, running the gate.", file=sys.stderr)
            return ""
        result = subprocess.run(
            ["curl", "--disable", "--silent", "--location", "--proto", "=https", "--max-time", "15",
             "--header", "@-", "--write-out", "%{stderr}%{response_code} %{num_redirects}",
             f"https://api.github.com/{endpoint}"],
            input=f"Authorization: Bearer {token}\n", capture_output=True, text=True, errors="replace",
        )
        status = re.fullmatch(r"([0-9]{3}) ([0-9]+)", result.stderr)
        if result.returncode == 0 and status and status[1] == "200" and result.stdout.strip():
            return result.stdout
        phase = code = "unknown"
        if status:
            phase = "storage" if status[2] != "0" else "api"
            code = status[1]
        print(f"PR job {job_id}: log unavailable ({phase}, HTTP {code}, curl {result.returncode}), "
              "running the gate.", file=sys.stderr)
        return ""

    env = {**os.environ}
    if token := environment.get("ADDP_CI_GH_TOKEN"):
        env["GH_TOKEN"] = token
    return subprocess.check_output(["gh", "api", endpoint], env=env, text=True, errors="replace",
                                   stderr=subprocess.DEVNULL, timeout=8)


def automatic_pr(repository: Path, env: dict[str, str]) -> tuple[int, str, str] | None:
    """Only the original run of a same-repository main PR, on its actual merge ref."""
    if (env.get("ADDP_CI_EVENT") != "pull_request" or env.get("GITHUB_EVENT_NAME") != "pull_request"
            or env.get("GITHUB_RUN_ATTEMPT") != "1" or not env.get("ADDP_CI_GH_TOKEN")
            or env.get("ADDP_CI_FORCE", "").lower() == "true"):
        return None
    event = json.loads(Path(env["GITHUB_EVENT_PATH"]).read_text())
    pr, number = event["pull_request"], event["number"]
    repo, sha = env["GITHUB_REPOSITORY"], env["GITHUB_SHA"]
    if (event["action"] not in {"opened", "synchronize", "reopened"} or type(number) is not int or number < 1
            or pr["base"]["ref"] != "main" or pr["base"]["repo"]["full_name"] != repo
            or pr["head"]["repo"]["full_name"] != repo or env["GITHUB_REF"] != f"refs/pull/{number}/merge"
            or not re.fullmatch("[0-9a-f]{40}", sha) or env["ADDP_CI_HEAD"] != sha):
        return None
    parents = subprocess.check_output(["git", "show", "-s", "--format=%P", sha], cwd=repository, text=True).split()
    if len(parents) == 2 and parents[1] == pr["head"]["sha"]:
        return number, parents[0], parents[1]
    return None


def superseding_run(repository: Path, env: dict[str, str], workflow: str) -> str:
    """Only defer optional fan-out. Never cancel jobs or report a successful check."""
    try:
        identity = automatic_pr(repository, env)
        if not identity:
            return ""
        number, _, original = identity
        repo = env["GITHUB_REPOSITORY"]
        root = f"repos/{repo}"
        ref = f"refs/pull/{number}/head"
        current = json.loads(actions_api(f"{root}/git/ref/pull/{number}/head", env))
        head = current["object"]["sha"]
        if (current["ref"] != ref or current["object"]["type"] != "commit"
                or not re.fullmatch("[0-9a-f]{40}", head) or head == original):
            return ""
        url = f"{root}/actions/workflows/{workflow}/runs?event=pull_request&head_sha={head}&per_page=1"
        newer = json.loads(actions_api(url, env))["workflow_runs"][0]
        if (newer["event"] != "pull_request" or newer["path"] != f".github/workflows/{workflow}"
                or newer["head_repository"]["full_name"] != repo or newer["head_sha"] != head
                or newer["run_attempt"] != 1 or newer["run_number"] <= int(env["GITHUB_RUN_NUMBER"])
                or newer["status"] not in ("queued", "in_progress") or newer["conclusion"] is not None
                or len(newer["pull_requests"]) != 1 or newer["pull_requests"][0]["number"] != number
                or newer["pull_requests"][0]["head"]["sha"] != head
                or newer["pull_requests"][0]["base"]["ref"] != "main"):
            return ""
        comparison = json.loads(actions_api(f"{root}/compare/{original}...{head}?per_page=1", env))
        if comparison["status"] == "ahead" and comparison["merge_base_commit"]["sha"] == original:
            return f"https://github.com/{repo}/actions/runs/{int(newer['id'])}"
    except (IndexError, AttributeError, KeyError, TypeError, ValueError, OSError, subprocess.SubprocessError) as error:
        print(f"PR queue check unavailable ({type(error).__name__}), keeping selected jobs.", file=sys.stderr)
    return ""


def same_tree_pr_jobs(repository: Path, environment: dict[str, str], workflow: str,
                      gates: dict[str, tuple[str, str, set[str]]]):
    """Match job titles to workflow IDs, summary names and all required steps in one PR run."""
    if not gates:
        return
    if environment.get("ADDP_CI_EVENT") != "push" or environment.get("GITHUB_REF") != "refs/heads/main":
        return
    repository_name = environment.get("GITHUB_REPOSITORY", "")
    head = environment.get("ADDP_CI_HEAD", "")
    before = environment.get("ADDP_CI_BEFORE", "")
    if environment.get("ADDP_CI_MAIN_BASE") and environment["ADDP_CI_MAIN_BASE"] != before:
        # Only product-build has its own cumulative plan and checks its exact input set.
        gates = {name: spec for name, spec in gates.items() if spec[0] == "product-build"}
        if not gates:
            return
    if not repository_name or not head or not before:
        return
    parents = subprocess.check_output(["git", "show", "-s", "--format=%P", head], cwd=repository, text=True).split()
    if len(parents) != 2 or parents[0] != before:
        return
    tree = subprocess.check_output(["git", "rev-parse", f"{head}^{{tree}}"], cwd=repository, text=True).strip()
    yield from verified_pr_jobs(environment, workflow, gates, parents, tree)


def verified_pr_jobs(environment, workflow, gates, parents, tree, *, batch=False):
    """Check the source run against a locally established tree and both parents."""
    repository_name = environment["GITHUB_REPOSITORY"]
    root = f"repos/{repository_name}"
    runs_url = f"{root}/actions/workflows/{workflow}/runs?event=pull_request&head_sha={parents[1]}&per_page=1"
    stage = "runs"
    try:
        for run in json.loads(actions_api(runs_url, environment))["workflow_runs"][:1]:
            if (run["head_sha"] != parents[1] or run["event"] != "pull_request"
                    or (run.get("head_repository") or {}).get("full_name") != repository_name):
                continue
            run_id, attempt = run["id"], run["run_attempt"]
            if batch and (workflow != "platform-ci.yml" or run["path"] != PLATFORM_WORKFLOW
                          or run["status"] != "completed" or run["conclusion"] != "success" or attempt != 1
                          or len(run["pull_requests"]) != 1 or run["pull_requests"][0]["base"]["ref"] != "main"
                          or run["pull_requests"][0]["base"]["sha"] != parents[0]
                          or run["pull_requests"][0]["head"]["sha"] != parents[1]):
                continue

            def successful_jobs(number):
                url = f"{root}/actions/runs/{run_id}/attempts/{number}/jobs?per_page=100"
                response = json.loads(actions_api(url, environment))
                candidates = response["jobs"]
                if response["total_count"] != len(candidates):
                    return {}
                names = [job["name"] for job in candidates]
                return {
                    job["name"]: job for job in candidates
                    if job["name"] in gates and names.count(job["name"]) == 1
                    and job["status"] == "completed" and job["conclusion"] == "success"
                    and job.get("labels") == ["ubuntu-24.04"] and (job.get("runner_id") or 0) > 0
                    and gates[job["name"]][2] <= {step["name"] for step in job.get("steps") or []
                                                  if step["conclusion"] == "success"}
                }

            stage = "jobs"
            jobs = list(successful_jobs(attempt).values())
            # An incomplete matrix cannot qualify. Avoid fetching any of its logs.
            monitor = {name for name, (gate, _, _) in gates.items()
                       if gate in {"monitor-metrics", "monitor-metrics-cases"}}
            if monitor - {job["name"] for job in jobs}:
                jobs = [job for job in jobs if job["name"] not in monitor]
            if not jobs:
                continue

            def job_log(job):
                try:
                    return actions_api(f"{root}/actions/jobs/{job['id']}/logs", environment)
                except (OSError, subprocess.SubprocessError) as error:
                    print(f"PR job {job['id']}: log unavailable ({type(error).__name__}), running the gate.",
                          file=sys.stderr)
                    return ""

            # A partial rerun copies untouched jobs with new IDs but the original
            # execution timestamps and log. Only accept a direct predecessor.
            def copied(job):
                return (attempt > 1 and job.get("run_attempt") == attempt
                        and job.get("run_id") == run_id and job.get("head_sha") == parents[1]
                        and job.get("started_at") and job.get("completed_at") and job.get("created_at")
                        and job["started_at"] <= job["completed_at"] < job["created_at"])

            previous = {}
            if any(copied(job) for job in jobs):
                try:
                    previous = successful_jobs(attempt - 1)
                except (AttributeError, KeyError, TypeError, ValueError, OSError, subprocess.SubprocessError) as error:
                    print(f"{workflow}: previous attempt unavailable ({type(error).__name__}), "
                          "running inherited gates.", file=sys.stderr)

            # Only gates registered by this workflow participate. Derive the
            # current-attempt policy once for both log retrieval and identity checks.
            current_only = {name for name, (gate, _, _) in gates.items()
                            if gate.endswith("-postgres") or gate in {
                                "common-elasticsearch", "monitor-metrics", "monitor-metrics-cases"}}

            def execution(job):
                if not copied(job):
                    return job, attempt, job_log(job)
                if job["name"] in current_only:
                    return None
                source = previous.get(job["name"])
                if (not source or source.get("run_attempt") != attempt - 1 or not source.get("id")
                        or source["id"] == job["id"] or any(source.get(key) != job[key] for key in (
                            "run_id", "head_sha", "runner_id", "started_at", "completed_at", "steps"))):
                    return None
                logs = job_log(source)
                if logs and logs == job_log(job):
                    return source, attempt - 1, logs
                return None

            with ThreadPoolExecutor(max_workers=min(5, len(jobs))) as pool:
                executions = list(pool.map(execution, jobs))
            verified_sha = None
            for result in executions:
                if not result:
                    continue
                job, source_attempt, logs = result
                stage = "log record"
                job_id, gate_name, _ = gates[job["name"]]
                records = re.findall(r"(?m)^\S+Z ADDP_CI_GATE_RESULT (\{[^\r\n]+\})\r?$", logs)
                if len(records) != 1:
                    continue
                record = json.loads(records[0])
                expected = {"schema_version": 1, "event": "pull_request", "run_id": str(run_id),
                            "run_attempt": str(source_attempt), "job": job_id, "gate": gate_name,
                            "job_status": "success"}
                if record.get("selected") is not True or any(record.get(key) != value for key, value in expected.items()):
                    continue
                if batch or job["name"] in current_only or job_id in {
                        "system-iam-postgres-verification", "common-mysql-data-protection", "platform-consistency"}:
                    if (job.get("run_id") != run_id or job.get("run_attempt") != source_attempt
                            or job.get("head_sha") != parents[1] or record.get("failure_stage") is not None):
                        continue
                tested_sha = record.get("workflow_sha", "")
                if not re.fullmatch("[0-9a-f]{40}", tested_sha):
                    continue
                checked_out = re.findall(r"(?m)^\S+Z \[command\][^\r\n]*\bgit log -1 --format=%H\r?\n\S+Z ([a-f0-9]{40})\r?$", logs)
                if checked_out != [tested_sha]:
                    continue
                if verified_sha is None:
                    stage = "commit"
                    tested = json.loads(actions_api(f"{root}/git/commits/{tested_sha}", environment))
                    if tested["tree"]["sha"] != tree or [parent["sha"] for parent in tested["parents"]] != parents:
                        break
                    verified_sha = tested_sha
                if tested_sha == verified_sha:
                    url = f"https://github.com/{repository_name}/actions/runs/{run_id}/job/{job['id']}"
                    yield job, record, logs, url
    except (AttributeError, KeyError, TypeError, ValueError, OSError, subprocess.SubprocessError) as error:
        print(f"{workflow}: PR evidence unavailable ({stage}, {type(error).__name__}), running unverified gates.",
              file=sys.stderr)


def release_gate_steps(repository: Path, head: str, *, for_pr: bool) -> dict[str, tuple[str, str, set[str]]]:
    workflow = workflow_snapshots(repository, head, head, RELEASE_WORKFLOW)[0]
    gates = {}
    if not workflow:
        return gates
    names = REUSABLE_RELEASE_GATES
    complete_jobs = ("common-nfs-publication", "business-redis", "monitor-minio-observation")
    if for_pr:
        names += ("common-spark-table", "common-spark-federation", "common-opengauss",
                  "common-doris-decimal", "common-clickhouse-decimal", "common-oceanbase", "monitor-redis-source",
                  *complete_jobs)
    for gate in names:
        job = workflow["jobs"].get(gate, {})
        if (not independent_job_inputs(workflow, gate) or "strategy" in job
                or job.get("runs-on") != "ubuntu-24.04" or "github.event" in json.dumps(job)):
            continue
        commands = [step for step in job["steps"] if "run" in step]
        if (any(step["run"] == f"make test-{gate}" for step in commands)
                and all(step.get("name") for step in commands)):
            required = job["steps"] if gate in complete_jobs else commands
            if all(step.get("name") and not step.get("continue-on-error") for step in required):
                gates[job["name"]] = (gate, job["name"], {step["name"] for step in required})
    return gates


def normal_main_push(environment: dict[str, str]) -> bool:
    """The push payload must independently confirm both endpoints and no force."""
    try:
        event = json.loads(Path(environment["GITHUB_EVENT_PATH"]).read_text())
        return (event["ref"] == "refs/heads/main" and event["forced"] is False
                and event["before"] == environment["ADDP_CI_BEFORE"] and event["after"] == environment["ADDP_CI_HEAD"])
    except (KeyError, OSError, ValueError, TypeError):
        return False


def database_pr_gates(workflow: dict) -> dict:
    gates = {}
    for gate, service in (("system-iam-postgres", "postgres"), ("common-mysql-data-protection", "mysql")):
        job_id = gate + "-verification" if service == "postgres" else gate
        job = workflow["jobs"].get(job_id, {})
        steps = job.get("steps", [])
        if (not independent_job_inputs(workflow, gate) or "strategy" in job or job.get("continue-on-error")
                or job.get("runs-on") != "ubuntu-24.04" or set(job.get("services", {})) != {service}
                or not steps or any(not t.get("name") or t.get("continue-on-error") for t in steps)
                or len({t["name"] for t in steps}) != len(steps)):
            continue
        required = {t["name"] for t in steps if service == "postgres" or t.get("if", "always()") == "always()"}
        gates[job["name"]] = (job_id, job["name"], required | {"Initialize containers", "Stop containers"})
    return gates


def verified_database_cases(repository: Path, workflow: dict, job: dict, record: dict, logs: str) -> list[str]:
    iam = record["job"] == "system-iam-postgres-verification"
    service = "postgres" if iam else "mysql"
    spec = workflow["jobs"][record["job"]]
    image = spec["services"][service].get("image", "")
    module = (repository / ("system/backend/go.mod" if iam else "common/go.mod")).read_text()
    versions = re.findall(r"(?m)^toolchain go(\S+)$", module) or re.findall(r"(?m)^go (\S+)$", module)
    if (record.get("workflow") != workflow["name"] or record.get("gate_outcome") != ("success" if iam else None)
            or not re.fullmatch(service + r":[\d.]+@sha256:[a-f0-9]{64}", image)
            or not re.search(r"(?m)^\S+Z ##\[command\]\S*/docker pull " + re.escape(image) + r"\r?$", logs)
            or f"Z {service} service is healthy." not in logs or len(versions) != 1
            or re.findall(r"(?m)^\S+Z go version go(\S+) linux/amd64\r?$", logs) != versions):
        return []
    commands = re.findall(r"(?m)^\S+Z ##\[group\]Run (make [^\r\n]+)\r?$", logs)
    if iam:
        node = (repository / ".node-version").read_text().strip()
        if (commands == ["make test-system-iam-postgres", "make test-dev-platform-database"]
                and re.findall(r"(?m)^\S+Z node: v(\d+)\.\d+\.\d+\r?$", logs) == [node]
                and re.findall(r"(?m)^\S+Z Successfully set up CPython \((\d+\.\d+)\.\d+\)\r?$", logs) == ["3.12"]
                and "Z Verified native preparation, read-only repeat, missing checksum rejection and explicit recovery." in logs
                and "Z System IAM PostgreSQL completed successfully." in logs):
            return ["system-iam-postgres"]
        return []

    # Bind every conditional step to its registered case, including skipped ones.
    results = {step["name"]: step["conclusion"] for step in job["steps"]}
    if len(results) != len(job["steps"]):
        return []
    registered, passed, expected = [], [], []
    for step in spec["steps"]:
        if step.get("if", "always()") == "always()":
            continue
        match = re.fullmatch(r"contains\(fromJSON\(needs.selection.outputs.mysql_cases\), '([\w-]+)'\)", step["if"])
        status = results.get(step["name"])
        if not match or status not in ("success", "skipped"):
            return []
        registered.append(match[1])
        if status == "success":
            passed.append(match[1])
            expected.append(step.get("run"))
    return passed if registered == list(MYSQL_TEST_PACKAGES) and commands == expected else []


def monitor_pr_gates(workflow: dict, *, service_only: bool) -> dict:
    """Only the fixed group controlled by METRICS_SELECTED can share one proof."""
    jobs = workflow["jobs"]
    matrix = jobs.get("monitor-metrics-cases", {})
    aggregate = jobs.get("monitor-metrics", {})
    title = "Monitor metrics infrastructure"
    if (matrix.get("needs") != "selection" or matrix.get("if") != "needs.selection.outputs.monitor_metrics == 'true'"
            or matrix.get("name") != title + " (${{ matrix.case }})" or aggregate.get("name") != title
            or matrix.get("strategy", {}).get("matrix") != {"case": "${{ fromJSON(needs.selection.outputs.monitor_metrics_cases) }}"}
            or aggregate.get("needs") != ["selection", "monitor-metrics-cases"]
            or any(j.get("runs-on") != "ubuntu-24.04" or j.get("continue-on-error")
                   or any(s.get("continue-on-error") for s in j.get("steps", [])) for j in (matrix, aggregate))):
        return {}
    # The other two selectors have independent inputs and must still run.
    steps = jobs.get("selection", {}).get("steps", [])
    combiners = [s for s in steps if s.get("id") == "monitor_metrics_matrix"]
    if (len(combiners) != 1 or combiners[0].get("env", {}).get("METRICS_SELECTED") != "${{ steps.monitor_metrics.outputs.run }}"
            or not combiners[0].get("run", "").startswith("[4,")):
        return {}
    body = json.loads(combiners[0]["run"])[1]
    group = re.findall(
        r'(?m)^if \[\[ "\$METRICS_SELECTED" == true && "\$\{ADDP_CI_MONITOR_SERVICE_ONLY:-\}" == true \]\]; then\n'
        r'  cases\+=\(([a-z0-9 -]+)\)\nelif \[\[ "\$METRICS_SELECTED" == true \]\]; then\n'
        r'  cases\+=\(([a-z0-9\s-]+)\)\nfi$', body,
    )
    if len(group) != 1 or body.count("$METRICS_SELECTED") != 3:
        return {}
    service, full = (value.split() for value in group[0])
    if (service != ["http-quality", "process-alerts", "host-resources", "filesystem-alerts"]
            or full != ["postgres-source", *service, "cgroup-source", "target-budget", "block-capacity", "cdc-native"]):
        return {}
    cases = service if service_only else full
    gates = {title: ("monitor-metrics", title, {"Require every selected metrics case", "Summarize complete metrics gate"})}
    for case in cases:
        name = f"{title} ({case})"
        required = {"Verify isolated metrics lifecycle", "Summarize metrics case"}
        if case == "http-quality":
            required.add("Preserve HTTP functional budget evidence")
        gates[name] = ("monitor-metrics-cases", name, required)
    return gates


def verified_monitor_job(repository: Path, workflow: dict, job: dict, record: dict, logs: str) -> bool:
    if (record.get("workflow") != workflow["name"] or record.get("failure_stage") is not None
            or record.get("gate_outcome") is not None):
        return False
    if record["job"] == "monitor-metrics":
        return all(f"Z {line}" in logs for line in (
            "  METRICS_SELECTED: true", "  METRICS_SELECTION_RESULT: success", "  METRICS_CASES_RESULT: success",
            "Monitor metrics infrastructure completed successfully.",
        ))
    case = job["name"].split("(")[1].removesuffix(")")
    try:
        module = (repository / "common/go.mod").read_text()
    except (OSError, UnicodeError):
        return False
    versions = re.findall(r"(?m)^toolchain go(\S+)$", module) or re.findall(r"(?m)^go (\S+)$", module)
    if (len(versions) != 1 or re.findall(r"(?m)^\S+Z go version go(\S+) linux/amd64\r?$", logs) != versions
            or re.findall(r"(?m)^\S+Z ##\[group\]Run (make [^\r\n]+)\r?$", logs) != ["make test-monitor-metrics"]
            or re.findall(r"(?m)^\S+Z   MONITOR_METRICS_TEST_ARGS: ([^\r\n]+)\r?$", logs) != ["--case=" + case]):
        return False
    if case != "http-quality":
        return True
    reports = re.findall(r"(?m)^\S+Z HTTP functional budget result: (\{[^\r\n]+\})\r?$", logs)
    if len(reports) != 1:
        return False
    try:
        report = json.loads(reports[0])
    except ValueError:
        return False
    return (isinstance(report, dict) and report.get("case") == case and report.get("result") == "passed"
            and report.get("exit_code") == 0 and report.get("inputs_unchanged") is True
            and report.get("cleanup_verified") is True and report.get("private_directory_removed") is True
            and f"Z Artifact monitor-http-budget-{job['run_id']}-{job['run_attempt']} successfully finalized." in logs)


def provider_pr_gates(workflow: dict) -> dict:
    """Index actual jobs, not the module names shared with unrelated gates."""
    gates = {}
    jobs = workflow["jobs"]
    for gate in ("common-postgres", "develop-postgres", "catalog-postgres", "common-elasticsearch",
                 "asset-postgres", "quality-postgres", "transfer-postgres", "model-postgres",
                 "standard-postgres", "monitor-postgres", "orchestrator-postgres", "service-postgres"):
        job = jobs.get(gate, {})
        steps = job.get("steps", [])
        search = gate == "common-elasticsearch"
        if (job.get("needs") != "selection" or job.get("runs-on") != "ubuntu-24.04"
                or "strategy" in job or job.get("continue-on-error") or not steps
                or "github.event" in json.dumps(job) or any(not s.get("name") or s.get("continue-on-error") for s in steps)
                or len({s["name"] for s in steps}) != len(steps)):
            continue
        required = {s["name"] for s in steps}
        if search:
            if not independent_job_inputs(workflow, gate):
                continue
            names = re.fullmatch(r"\$\{\{ needs.selection.outputs.elasticsearch == 'true' && '([^']+)' \|\| '([^']+)' \}\}",
                                 job["name"])
            if not names or len(set(names.groups())) != 2 or sum("run" in s for s in steps) != 3:
                continue
            required -= {s["name"] for s in steps if "run" in s}
            for title in names.groups():
                gates[title] = (gate, title, required)
        else:
            module = gate.removesuffix("-postgres")
            condition = f"needs.selection.outputs.{module} == 'true'"
            if module == "common":
                condition += " || needs.selection.outputs.sdx_catalog == 'true'"
            if module not in {"common", "catalog", "develop"}:
                # Reusing this output must never suppress a second job sharing the module.
                selector = f"python3 scripts/ci/select-module-gate.py --module {module}"
                if module == "monitor":
                    selector += " --t2-gate monitor-postgres"
                selection = jobs["selection"]
                others = json.dumps({key: value for key, value in jobs.items() if key != gate})
                if module == "service":
                    sources = [s for s in selection["steps"] if s.get("id") == module]
                    if (len(sources) != 1 or sources[0].get("env", {}).get("ADDP_CI_RELEASE_WORKFLOW_JOB") != gate
                            or not sources[0].get("run", "").startswith("[4,")
                            or not json.loads(sources[0]["run"])[1].startswith(
                                'bash scripts/ci/select-gate-by-paths.sh "Service PostgreSQL" ')):
                        continue
                    selector = sources[0]["run"]
                if (re.search(rf"needs\.selection\.outputs\.{module}\b|needs(?:\[|\.selection\[|\.selection\.outputs(?!\.))", others)
                        or selection["outputs"].get(module) != "${{ steps." + module + ".outputs.run }}"
                        or [s.get("run") for s in selection["steps"] if s.get("id") == module]
                        != [selector]):
                    continue
            if job.get("if") != condition or set(job.get("services", {})) != {"postgres"}:
                continue
            gates[job["name"]] = (gate, job["name"], required | {"Initialize containers", "Stop containers"})
    return gates


def verified_search_cases(job: dict, logs: str, commands: list[str]) -> list[str]:
    # A provider-only job can run either or both adapters. It never covers Spark.
    steps = {"Run Elasticsearch and distributed Spark contracts": "elasticsearch",
             "Run Catalog search providers": "catalog_search", "Run Manager search providers": "manager_search"}
    results = {s["name"]: s["conclusion"] for s in job["steps"]}
    if len(results) != len(job["steps"]) or any(results.get(s) not in {"success", "skipped"} for s in steps):
        return []
    cases = [key for name, key in steps.items() if results[name] == "success"]
    full = cases == ["elasticsearch"]
    if (not cases or ("elasticsearch" in cases and not full)
            or full != job["name"].endswith(" and distributed Spark contracts")):
        return []
    expected = ["make test-common-elasticsearch"] if full else [
        f"make test-common-elasticsearch COMMON_ELASTICSEARCH_TEST_ARGS='--test platform-{key.removesuffix('_search')}'"
        for key in cases]
    scope = "PLATFORM_SEARCH_SCOPE_PASS catalog_and_asset_indexes=isolated cluster_admin=denied key_admin=denied"
    clean = r"(?m)^\S+Z ELASTICSEARCH_T2_CLEANUP_PASS project=addp-elasticsearch-t2-\d+-\d+ containers=0 volumes=0 networks=0\r?$"
    if commands != expected or logs.count("Z " + scope) != len(cases) or len(re.findall(clean, logs)) != len(cases):
        return []
    if full:
        if ("Z ES_SPARK_PASS rows=25 amount_sum=562.5 empty=true multi_shard=true distributed=true" not in logs
                or "Z ELASTICSEARCH_T2_PASS plugin, consumers and distributed Spark contracts" not in logs):
            return []
        cases.extend(["catalog_search", "manager_search"])
    required = []
    if "catalog_search" in cases:
        required.append("TestPlatformCatalogSearchProviders")
    if "manager_search" in cases:
        required.append("TestPlatformManagerCandidateIdentityIndexes")
        for test in ("lost_response_write_purge_delete", "partial_bulk_isolated", "whole_index_maintenance"):
            if f"--- PASS: TestElasticsearchManagerDeliveryProof/{test} " not in logs:
                return []
    if full:
        required.append("TestPlatformAssetSearchProviders")
    return cases if all(f"--- PASS: {name}/{engine} " in logs
                        for name in required for engine in ("elasticsearch", "meilisearch")) else []


def verified_provider_cases(repository: Path, workflow: dict, job: dict, record: dict, logs: str) -> list[str]:
    gate = record["job"]
    spec = workflow["jobs"][gate]
    module = gate.split("-")[0]
    modfile = "common/go.mod" if module == "common" else f"{module}/backend/go.mod"
    if (record.get("workflow") != workflow["name"] or record.get("gate_outcome") is not None
            or [s.get("with", {}).get("go-version-file") for s in spec["steps"] if s["name"] == "Set up Go"] != [modfile]):
        return []
    try:
        mod = (repository / modfile).read_text()
    except (OSError, UnicodeError):
        return []
    versions = re.findall(r"(?m)^toolchain go(\S+)$", mod) or re.findall(r"(?m)^go (\S+)$", mod)
    if len(versions) != 1 or re.findall(r"(?m)^\S+Z go version go(\S+) linux/amd64\r?$", logs) != versions:
        return []
    parts = re.split(r"(?m)^\S+Z ##\[group\]Run ((?:make |bash scripts/test/)[^\r\n]+)\r?$", logs)
    commands = parts[1::2]
    if gate == "common-elasticsearch":
        return verified_search_cases(job, logs, commands)

    owner = "graph" if module == "common" else module
    image = spec["services"]["postgres"].get("image", "")
    prefix = "postgis/postgis:" if module in {"common", "monitor", "orchestrator", "service"} else "postgres:"
    # Some owners have a separate MySQL business gate before the two
    # installation checks. Keep each assertion in its own command's log.
    def mysql(case):
        return f"make test-common-mysql-data-protection COMMON_MYSQL_TEST_ARGS='--local-disposable --test platform-{owner}-{case}'"

    extra = {
        "service": ("repository", ["TestConsumerCatalogAgainstMySQL"]),
        "model": ("repository", ["TestModelRepositoryReadsAgainstMySQL"]),
        "standard": ("repository", ["TestStandardKeywordSearchAgainstMySQL", "TestElementPublicationAgainstMySQL"]),
        "monitor": ("runtime", ["TestMonitorRuntimeMetricsAgainstMySQL", "TestMonitorNotificationLeasesAgainstMySQL"]),
    }
    if module in {*extra, "orchestrator"} and re.search(r"(?m)^\S+Z\s+--- (?:FAIL|SKIP):", logs):
        return []
    if module in extra:
        case, required = extra[module]
        if (not commands or commands[0] != mysql(case)
                or any(parts[2].count(f"Z --- PASS: {test} ") != 1 for test in required)):
            return []
        commands = commands[1:]
        parts = parts[2:]
    install = "execution" if module == "orchestrator" else "install"
    if (not re.fullmatch(prefix + r"[\d.-]+@sha256:[a-f0-9]{64}", image)
            or not re.search(r"(?m)^\S+Z ##\[command\]\S*/docker pull " + re.escape(image) + r"\r?$", logs)
            or "Z postgres service is healthy." not in logs
            or commands != [mysql(install),
                            f'bash scripts/test/module-platform-deployment.sh "$PLATFORM_CI_PG_ID" {owner}',
                            f"make test-{gate}"]):
        return []
    installed = {"graph": ["GraphOntology"], "develop": ["DevelopTask"],
                 "service": ["ServiceCatalog", "PeriodicTakeover", "MapPublicationTakeover"],
                 "asset": ["AssetCategories"], "quality": ["QualityStorage"],
                 "model": ["ModelEntity"], "monitor": ["ActiveAlertUniqueness"],
                 "standard": ["ElementPublication", "MetricDependencyTransactions"], "orchestrator": [],
                 "transfer": ["TransferStorage", "TransferApproval"],
                 "catalog": ["CatalogFulfillment", "CatalogSharingDecision"]}
    for engine, section in zip(("mysql", "postgres"), parts[2:5:2]):
        cycles = re.findall(rf"(?m)^\S+Z {engine}: runtime cycle (\d+) exited normally; Common and {owner} schema SHA-256 ([0-9a-f]{{64}})\r?$", section)
        if len(cycles) != 2 or [n for n, _ in cycles] != ["1", "2"] or cycles[0][1] != cycles[1][1]:
            return []
        if any(section.count(f"Z --- PASS: TestInstalled{name} ") != 1 for name in installed[owner]):
            return []
    if module == "orchestrator" and parts[2].count("Z --- PASS: TestMySQLOrchestratorExecutionReliability ") != 1:
        return []
    logs = parts[-1]
    if module == "common":
        if re.findall(r"(?m)^\S+Z   COMMON_POSTGRES_TEST_ARGS: *([^\r\n]*)", logs) != [""]:
            return []
        tests = ["TestIntegrationPostgresCatalogPreciseReadOnlySDXDatasets", "TestIntegrationPostgresSharedSQLPool",
                 "TestIntegrationPostgresPartitionedTableChangeApplyIsMonotonic"]
    elif module == "develop":
        tests = ["TestProductionPairAgainstPostgres/" + case for case in ("query", "workflow", "workflow-write")]
    elif module == "catalog":
        tests = ["TestPostgresFulfillmentProtectsCurationAndSyncCheckpoint"]
    elif module == "monitor":
        if logs.count("Z Monitor PostgreSQL case: all\n") != 1:
            return []
        tests = ["TestIntegrationPostgres" + name for name in (
            "ExecutionRuntimeMetricsRetryAndRecovery", "ExecutionTraceOwnerRead", "AlertRuleLifecycleAndRoutedOutbox",
            "PlatformLogSubscriptionsRejectEscalation", "WebhookDeliveryClaimAndDispatch")]
    elif module == "model":
        tests = ["TestExecutionAuthorizationFactsMigrationAgainstPostgres", "TestPostgresModelDatabaseStartup",
                 "TestPostgresDomainStandardReferencesKeepFrozenEvidenceAndTenantBoundary",
                 "TestPostgresMaterializationExecutionLifecycle", "TestPostgresPhysicalCleanupDeletesOnlyTargetTenantAtomically"]
    elif module == "standard":
        tests = ["TestStandardAreaAgainstMinIO", "TestDatabaseStartupAgainstPostgres", "TestMigrateAgainstPostgres",
                 "TestPostgresStandardReferenceDeletionRestoresAfterForeignKeyFailure",
                 "TestDocumentFileLifecycleAgainstPostgresAndS3", "TestStandardObjectstoreCutoverAgainstPostgres"]
    elif module == "orchestrator":
        tests = ["TestIntegrationApplySQLMigrationsDropsLegacyStepOrchestrations",
                 "TestIntegrationPostgresQualityPlanReferences", "TestIntegrationPostgresExecutionReliability",
                 "TestIntegrationPostgresSupervisorProcess", "TestIntegrationPostgresSupervisorAbruptExit",
                 "TestIntegrationOrchestrationExecutionTraceTransactions"]
    elif module == "service":
        # Match the entire Test...AgainstPostgres list, including future additions.
        try:
            script = (repository / "scripts/test/service-postgres-gate.sh").read_text()
        except (OSError, UnicodeError):
            return []
        groups = re.findall(r" -run '\^\((Test\w+(?:\|Test\w+)*)\)\$' -count=1 -v", script)
        if len(groups) != 1:
            return []
        tests = groups[0].split("|")
        if (not {"TestServiceExecuteProtectionAgainstPostgres", "TestSQLRoleSelectionAgainstPostgres",
                 "TestQueryServiceConsumerContractMigrationAgainstPostgres"} <= set(tests)
                or sorted(re.findall(r"(?m)^\S+Z --- PASS: (Test\w+) ", logs)) != sorted(tests)):
            return []
    elif module == "asset":
        tests = [f"Test{name}AgainstPostgres" for name in (
            "AssetSchemaMigration", "GrantFulfillmentClaim", "AssetPublicationDuringConcurrentEdit",
            "ApplicationConcurrency", "DashboardStats", "AssetKeywordSearchCurrentFacts", "CategoryServiceSubtree")]
    elif module == "quality":
        tests = ["TestIntegrationPostgres" + name for name in (
            "QualityPlanMigration", "AcceptanceMigrationPreservesManualHistory", "QualityExecutionEvents",
            "PlanCopiesParentAuthorizationLineage", "QualityPlanReferences")]
    elif module == "transfer":
        tests = ["TestIntegrationPostgres" + name for name in (
            "ExportArtifactProtection", "BoundedExportMasksBeforeTargetWrite", "InitialAuthorizationContinuation",
            "RunApprovalAtomicity", "TransferExecutionReadIsolation", "ProductionReceiptRead")]
    else:
        return []
    if not all(f"--- PASS: {test} " in logs for test in tests):
        return []
    return ["common", "sdx_catalog"] if module == "common" else [module]


def provider_pr_evidence(args: argparse.Namespace, environment: dict[str, str]) -> str | None:
    if (environment.get("ADDP_CI_RELEASE_SELECTION") != "true" or args.frontend
            or environment.get("ADDP_CI_EVENT") != "push" or environment.get("GITHUB_REF") != "refs/heads/main"
            or environment.get("ADDP_CI_FORCE", "").lower() == "true"):
        return None
    key = {
        ("common", None, None): "common",
        ("catalog", None, None): "catalog",
        ("develop", None, None): "develop",
        ("asset", None, None): "asset",
        ("quality", None, None): "quality",
        ("transfer", None, None): "transfer",
        ("model", None, None): "model",
        ("standard", None, None): "standard",
        ("orchestrator", None, None): "orchestrator",
        ("monitor", "monitor-postgres", None): "monitor",
        ("common", "common-postgres", "sdx-catalog"): "sdx_catalog",
        ("common", "common-elasticsearch", None): "elasticsearch",
        ("common", "common-elasticsearch", "platform-catalog"): "catalog_search",
        ("common", "common-elasticsearch", "platform-manager"): "manager_search",
    }.get((args.module, args.t2_gate, args.t2_case))
    if not key or not (url := environment.get("ADDP_CI_PR_provider_" + key)) or not normal_main_push(environment):
        return None
    reason = f"reused successful same-tree PR job {url}"
    if summary := environment.get("GITHUB_STEP_SUMMARY"):
        with Path(summary).open("a") as stream:
            print(f"- {key}: {reason}", file=stream)
    return reason


def record_release_pr_coverage(repository: Path, environment: dict[str, str]) -> None:
    if environment.get("ADDP_CI_EVENT") == "pull_request":
        if url := superseding_run(repository, environment, "release-and-t2-gates.yml"):
            with Path(environment["GITHUB_ENV"]).open("a") as output:
                print(f"ADDP_CI_NEWER_RELEASE={url}", file=output)
        return
    if environment.get("ADDP_CI_EVENT") != "push" or environment.get("GITHUB_REF") != "refs/heads/main":
        return
    head = environment["ADDP_CI_HEAD"]
    gates = release_gate_steps(repository, head, for_pr=True)
    workflow = workflow_snapshots(repository, head, head, RELEASE_WORKFLOW)[0]
    normal = workflow and normal_main_push(environment)
    databases = database_pr_gates(workflow) if normal else {}
    snapshot = read_release_inputs(repository, environment) if normal else None
    service_only = bool(snapshot and snapshot["monitor_service_only"])
    metrics = monitor_pr_gates(workflow, service_only=service_only) if normal else {}
    verified = {}
    providers = provider_pr_gates(workflow) if normal else {}
    targets = gates | databases | metrics | providers
    with Path(environment["GITHUB_ENV"]).open("a") as output:
        for job, record, logs, url in same_tree_pr_jobs(repository, environment, "release-and-t2-gates.yml", targets):
            gate = record["job"]
            if job["name"] in providers:
                for case in verified_provider_cases(repository, workflow, job, record, logs):
                    print(f"ADDP_CI_PR_provider_{case}={url}", file=output)
                continue
            if job["name"] in metrics:
                if verified_monitor_job(repository, workflow, job, record, logs):
                    verified[job["name"]] = url
                continue
            if job["name"] in databases:
                cases = verified_database_cases(repository, workflow, job, record, logs)
                if not cases:
                    continue
                if gate == "common-mysql-data-protection":
                    print(f"ADDP_CI_PR_mysql_cases={','.join(cases)}", file=output)
                else:
                    gate = "system-iam-postgres"
            print(f"ADDP_CI_PR_{gate.replace('-', '_')}={url}", file=output)
        if metrics and verified.keys() == metrics.keys():
            key = "monitor_metrics_service" if service_only else "monitor_metrics"
            print(f"ADDP_CI_PR_{key}={verified['Monitor metrics infrastructure']}", file=output)
            for name, source in verified.items():
                print(f"{name} PR evidence: {source}")


def registered_t2_inputs(
    repository: Path, module_name: str, gate: str, case: str | None = None,
) -> tuple[str, ...]:
    if not re.fullmatch(rf"{re.escape(module_name)}-[a-z0-9-]+", gate):
        raise SelectionError(f"{gate}: expected a {module_name} T2 gate name")
    script = repository / f"scripts/test/{gate}-gate.sh"
    content = script.read_text(encoding="utf-8") if script.is_file() else ""
    key = "ADDP_T2_INPUT_FILES" if case is None else f"ADDP_T2_CASE_INPUT_FILES[{case}]"
    declaration = re.search(rf"(?m)^# {re.escape(key)}=(.+)$", content)
    inputs = tuple(declaration[1].split()) if declaration else ()
    if not inputs:
        raise SelectionError(f"{gate}: registered inputs are required")
    # Job-only dependencies must not make the whole Common owner consume
    # each backend in the shared module matrix.
    if case is None:
        for extra in re.findall(r"(?m)^# ADDP_T2_EXECUTION_INPUT_FILES=(.+)$", content):
            inputs += tuple(extra.split())
    compose = re.search(r"(?m)^# ADDP_T2_COMPOSE_FILE=(\S+)\s*$", content)
    if compose and case is None:
        inputs += (compose[1],)
    return (*inputs, script.relative_to(repository).as_posix())


def t2_direct_inputs_only(repository: Path, module_name: str, gate: str) -> bool:
    """Return whether a T2 gate opts out of the shared-module fallback."""
    if not re.fullmatch(rf"{re.escape(module_name)}-[a-z0-9-]+", gate):
        raise SelectionError(f"{gate}: expected a {module_name} T2 gate name")
    script = repository / f"scripts/test/{gate}-gate.sh"
    if not script.is_file():
        return False
    return bool(re.search(
        r"(?m)^# ADDP_T2_DIRECT_INPUTS_ONLY=true\s*$",
        script.read_text(encoding="utf-8"),
    ))


def load_changed_gate(repository: Path):
    path = repository / "scripts/test/changed-gate.py"
    spec = importlib.util.spec_from_file_location("addp_changed_gate", path)
    if spec is None or spec.loader is None:
        raise SelectionError(f"cannot load shared change-impact matrix: {path}")
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module
    spec.loader.exec_module(module)
    return module


def required_environment(environment: dict[str, str], name: str) -> str:
    value = environment.get(name, "")
    if not value:
        raise SelectionError(f"{name} is required")
    return value


def push_or_parent_base(
    repository: Path,
    event: str,
    head: str,
    environment: dict[str, str],
) -> str | None:
    if event == "schedule":
        return environment.get("ADDP_CI_SCHEDULE_BASE") or None
    before = environment.get("ADDP_CI_BEFORE", "")
    if event == "push" and before and before != "0" * 40:
        return before
    parent = subprocess.run(
        ["git", "rev-parse", "--verify", f"{head}^"],
        cwd=repository,
        capture_output=True,
        text=True,
    )
    return f"{head}^" if parent.returncode == 0 else None


def schedule_push_coverage(repository: Path, environment: dict[str, str], workflow: str) -> dict[str, str]:
    """One lookup per schedule selector. Never infer a test from overall run success."""
    head = environment["ADDP_CI_HEAD"]
    repo = environment["GITHUB_REPOSITORY"]
    root = f"repos/{repo}/actions"
    role = environment.get("GITHUB_JOB")
    if (environment.get("GITHUB_EVENT_NAME") != "schedule" or environment.get("GITHUB_REF") != "refs/heads/main"
            or not re.fullmatch("[0-9a-f]{40}", head)):
        return {}
    endpoint = f"{root}/workflows/{workflow}/runs?branch=main&event=push&head_sha={head}&per_page=1"
    runs = json.loads(actions_api(endpoint, environment))["workflow_runs"]
    if len(runs) != 1:
        return {}
    run = runs[0]
    if (run["head_sha"] != head or run["event"] != "push" or run["head_branch"] != "main"
            or run["head_repository"]["full_name"] != repo or run["path"] != f".github/workflows/{workflow}"):
        return {}
    run_id, attempt = int(run["id"]), int(run["run_attempt"])
    response = json.loads(actions_api(f"{root}/runs/{run_id}/attempts/{attempt}/jobs?per_page=100", environment))
    jobs = response["jobs"]
    if response["total_count"] != len(jobs) or len({j["name"] for j in jobs}) != len(jobs):
        return {}
    successes = {}
    for job in jobs:
        if (job["status"] != "completed" or job["conclusion"] != "success" or (job.get("runner_id") or 0) <= 0
                or job["head_sha"] != head or job["run_attempt"] != attempt or job["run_id"] != run_id
                or job["labels"] != ["ubuntu-24.04"]):
            continue
        steps = {s["name"] for s in job["steps"] if s["conclusion"] == "success"}
        if "Check out repository" in steps or any(step.startswith("Run actions/checkout@") for step in steps):
            successes[job["name"]] = (steps, f"https://github.com/{repo}/actions/runs/{run_id}/job/{int(job['id'])}")
    coverage = {}
    if workflow == "platform-ci.yml" and role == "platform-build-scope":
        steps, url = successes.get("Go workspace tests", (set(), ""))
        for key, step in (("go", "Run all tracked Go module tests"),
                          ("cdc", "Verify the CDC source lease with the JVM receiver")):
            if {"Set up Go", step, "Summarize Go workspace gate"} <= steps:
                coverage[key] = url
    elif workflow == "platform-ci.yml" and role == "frontend-ci-registration":
        for title, (steps, url) in successes.items():
            match = re.fullmatch(r"([A-Z][a-z0-9-]*) frontend \(test, build\)", title)
            if not match:
                continue
            name = match[1]
            if {f"Prepare {name} frontend environment", f"Run {name} frontend gate",
                    f"Summarize {name} frontend gate"} <= steps:
                coverage[name.lower()] = url
                if f"Install Chromium for {name} Playwright tests" in steps:
                    coverage[name.lower() + "_browser"] = url
    elif workflow == "release-and-t2-gates.yml" and role == "selection":
        for title, (gate, _, required) in release_gate_steps(repository, head, for_pr=False).items():
            steps, url = successes.get(title, (set(), ""))
            if required <= steps:
                coverage[gate] = url
    return coverage


def record_push_coverage(repository: Path, environment: dict[str, str], workflow: str) -> None:
    try:
        coverage = schedule_push_coverage(repository, environment, workflow)
    except (KeyError, TypeError, ValueError, OSError, subprocess.SubprocessError) as error:
        print(f"Push evidence unavailable ({type(error).__name__}), running selected gates.", file=sys.stderr)
        return
    if coverage:
        with Path(environment["GITHUB_ENV"]).open("a") as output:
            for key, url in coverage.items():
                print(f"ADDP_CI_PUSH_{key.replace('-', '_')}={url}", file=output)


def resolve_main_push_base(repository: Path, environment: dict[str, str], workflow: str) -> None:
    """Carry unfinished main pushes into the next selector, independently per workflow."""
    if environment.get("GITHUB_EVENT_NAME") != "push" or environment.get("GITHUB_REF") != "refs/heads/main":
        return
    before = environment.get("ADDP_CI_BEFORE", "")
    head = required_environment(environment, "ADDP_CI_HEAD")
    repo = required_environment(environment, "GITHUB_REPOSITORY")
    current = required_environment(environment, "GITHUB_RUN_ID")
    base, source = "0" * 40, "full"
    reason = "invalid or forced push"
    if (environment.get("ADDP_CI_FORCED") == "false" and re.fullmatch("[a-f0-9]{40}", before)
            and before != base and before != head):
        history = subprocess.check_output(
            ["git", "rev-list", "--first-parent", head], cwd=repository, text=True,
        ).splitlines()
        reason = "before is outside the first-parent chain"
        if before in history:
            endpoint = (f"repos/{repo}/actions/workflows/{workflow}/runs"
                        "?branch=main&event=push&status=success&per_page=100")
            try:
                response = subprocess.check_output(["gh", "api", endpoint], text=True, timeout=15)
                runs = json.loads(response)["workflow_runs"]
                successes = {
                    run["head_sha"]: str(int(run["id"])) for run in runs
                    if run["event"] == "push" and run["head_branch"] == "main"
                    and run["path"] == f".github/workflows/{workflow}"
                    and run["head_repository"]["full_name"] == repo
                    and run["status"] == "completed" and run["conclusion"] == "success"
                    and str(run["id"]) != current
                }
            except (OSError, ValueError, KeyError, TypeError, subprocess.SubprocessError) as error:
                reason = f"push history unavailable ({type(error).__name__})"
            else:
                reason = "no successful main push ancestor in history"
                for sha in history[history.index(before):]:
                    if sha in successes:
                        base, source = sha, successes[sha]
                        break
    if source == "full":
        print(f"::warning::{workflow}: {reason}. Selecting all gates.")
    print(f"{workflow}: before={before} base={base} head={head} source_run={source}")
    with Path(environment["GITHUB_ENV"]).open("a") as output:
        print(f"ADDP_CI_MAIN_BASE={base}", file=output)
    with Path(environment["GITHUB_OUTPUT"]).open("a") as output:
        print(f"base={base}", file=output)
        print(f"source_run={source}", file=output)


def release_schedule_base(
    repository: Path, environment: dict[str, str], workflow: str = "release-and-t2-gates.yml",
) -> str:
    head = required_environment(environment, "ADDP_CI_HEAD")
    repository_name = required_environment(environment, "GITHUB_REPOSITORY")
    current_run = required_environment(environment, "GITHUB_RUN_ID")
    endpoint = (
        f"repos/{repository_name}/actions/workflows/{workflow}/runs"
        "?branch=main&event=schedule&status=success&per_page=100"
    )
    runs = json.loads(subprocess.check_output(["gh", "api", endpoint], text=True, timeout=20))["workflow_runs"]
    validated_shas = {
        run["head_sha"] for run in runs
        if run["event"] == "schedule" and run["status"] == "completed"
        and run["conclusion"] == "success" and str(run["id"]) != current_run
    }
    history = subprocess.check_output(
        ["git", "rev-list", "--first-parent", head], cwd=repository, text=True,
    ).splitlines()
    return next((sha for sha in history if sha in validated_shas), "")


def only_adds_unrelated_engine_messages(
    repository: Path, base: str, head: str, path: str, engines: tuple[str, ...],
) -> bool:
    if path not in {"common/middleware/i18n/locales/en.toml", "common/middleware/i18n/locales/zh-cn.toml"}:
        return False
    snapshots = [
        subprocess.run(["git", "show", f"{revision}:{path}"], cwd=repository, capture_output=True)
        for revision in (base, head)
    ]
    if any(snapshot.returncode for snapshot in snapshots):
        return False
    try:
        before, after = (tomllib.loads(snapshot.stdout.decode("utf-8")) for snapshot in snapshots)
    except (UnicodeDecodeError, tomllib.TOMLDecodeError):
        return False
    added = after.keys() - before.keys()
    if not added or any(after.get(key) != value for key, value in before.items()):
        return False
    for key in added:
        engine_key = re.fullmatch(r"engine\.([a-z0-9_-]+)\.[a-z0-9_.-]+", key)
        message = after[key]
        if not engine_key or engine_key[1] in engines:
            return False
        if not isinstance(message, dict) or message.keys() != {"other"}:
            return False
        value = message["other"]
        if not isinstance(value, str) or not value.strip() or "{{" in value or "}}" in value:
            return False
    return True


RELEASE_WORKFLOW = ".github/workflows/release-and-t2-gates.yml"
PLATFORM_WORKFLOW = ".github/workflows/platform-ci.yml"
PLATFORM_PYTHON_JOBS = {
    "common-python": "common-python-tests", "agent": "agent-offline-evaluation", "copilot": "copilot-tests",
    "knowledge": "knowledge-tests",
}
CHANGE_SELECTOR = "scripts/test/changed-gate.py"
FRONTEND_REGISTRATION = "scripts/ci/check-frontend-ci-registration.py"
PLAYWRIGHT_INSTALLER = ".github/actions/prepare-frontend-gate/playwright-ubuntu.sh"
FRONTEND_OTHER_CI_FILES = frozenset({
    "scripts/ci/check-build-registration.py",
    "scripts/ci/check-online-ci-registration.py",
    "scripts/ci/check-online-ci-registration_test.py",
    "scripts/ci/select-image-services.py",
    "scripts/ci/check-frontend-ci-registration_test.py",
    "scripts/ci/check-python-ci-registration.py",
    "scripts/ci/check-python-ci-registration_test.py",
    "scripts/test/changed-gate_test.py",
    "scripts/test/module-gate_test.py",
})
MODULE_SELECTOR = "scripts/ci/select-module-gate.py"
RELEASE_OTHER_CI_FILES = frozenset({
    "scripts/ci/check-build-registration.py",
    PLATFORM_WORKFLOW, "scripts/ci/select-module-gate_test.py",
    "scripts/ci/check-frontend-ci-registration.py", "scripts/ci/check-frontend-ci-registration_test.py",
    "scripts/ci/check-t2-ci-registration_test.py",
    "scripts/test/changed-gate_test.py", "scripts/test/module-gate_test.py",
})
RELEASE_PATH_JOBS = {"cli-product-macos-verification", "duckdb-postgres-scanner", "service-postgres"}


def browser_shell_only(snapshots: list[dict | None], *, platform: bool) -> bool:
    """Allow only the Chromium launcher switch. Compare all other steps, guards and output wiring."""
    job = "frontend-deterministic" if platform else "system-iam-postgres-verification"
    install = ({
        "name": "Install Chromium for ${{ matrix.name }} Playwright tests",
        "if": "matrix.playwright == true",
        "working-directory": "${{ matrix.module }}/frontend",
        "run": "npx playwright install --with-deps chromium",
    } if platform else {
        "name": "Install Workbench Playwright Chromium",
        "working-directory": "workbench/frontend",
        "run": "npm exec --offline -- playwright install --with-deps chromium",
    })
    wrapped = {**install, "shell": f"bash --noprofile --norc ../../{PLAYWRIGHT_INSTALLER} {{0}}"}
    for before, after in (snapshots, snapshots[::-1]):
        if not before or not after:
            return False
        jobs = before.get("jobs", {})
        target = jobs.get(job, {})
        steps = target.get("steps", [])
        if steps.count(install) != 1 or wrapped in steps:
            continue
        updated = {**target, "steps": [wrapped if step == install else step for step in steps]}
        return {**before, "jobs": {**jobs, job: updated}} == after
    return False


@lru_cache(maxsize=16)
def platform_browser_shell_only(repository: Path, base: str, head: str) -> bool:
    return browser_shell_only(workflow_snapshots(repository, base, head, PLATFORM_WORKFLOW), platform=True)


def release_consumers_unchanged(snapshots: list[dict | None], module: str, gate: str | None) -> bool:
    """A module output can feed several jobs. Keep all of them, including shared jobs."""
    before, after = snapshots
    if not before or not after:
        return False
    old, new = before.get("jobs", {}), after.get("jobs", {})
    if "selection" not in old or old.keys() != new.keys() or {**before, "jobs": new} != after:
        return False
    command = f"python3 scripts/ci/select-module-gate.py --module {module}"
    if gate:
        command += f" --t2-gate {gate}"
    outputs = set()
    for jobs in (old, new):
        selection = jobs.get("selection", {})
        # Monitor combines three selectors into two outputs on one step.
        # Keep the complete combiner and its inputs in both comparisons.
        if gate == "monitor-metrics":
            bindings = {"monitor_metrics": "run", "monitor_metrics_cases": "cases"}
            if any(selection.get("outputs", {}).get(key) != "${{ steps.monitor_metrics_matrix.outputs." + field + " }}"
                   for key, field in bindings.items()):
                return False
            sources = {"monitor_metrics", "monitor_node_recovery", "monitor_directory_publication"}
            matched = {step.get("id") for step in selection.get("steps", [])
                       if step.get("run", "").startswith(command + " ")}
            if matched != sources or not any(step.get("id") == "monitor_metrics_matrix" for step in selection["steps"]):
                return False
            outputs.update(bindings)
            outputs.update(sources)
            continue
        for step in selection.get("steps", []):
            run = step.get("run", "")
            if run == command or (gate and run.startswith(command + " ")):
                name = step.get("id")
                if not name or selection.get("outputs", {}).get(name) != "${{ steps." + name + ".outputs.run }}":
                    return False
                outputs.add(name)
    if not outputs:
        return False
    if old["selection"] != new["selection"]:
        previous = selection_inputs(old["selection"], outputs)
        if previous is None or previous != selection_inputs(new["selection"], outputs):
            return False
    for name, job in old.items():
        if name == "selection" or job == new[name]:
            continue
        for definition in (job, new[name]):
            condition = str(definition.get("if"))
            if definition.get("needs") != "selection" or not re.search(r"needs\.selection\.outputs\.\w+", condition):
                return False
            if job.get("if") != new[name].get("if") and not re.fullmatch(
                r"needs\.selection\.outputs\.\w+ == 'true'(?: \|\| needs\.selection\.outputs\.\w+ == 'true')*", condition,
            ):
                return False
            body = json.dumps({key: value for key, value in definition.items() if key != "needs"})
            # Required checks read the selection status alongside their module output.
            # Keep indirect references and unknown properties on the full path.
            if re.search(r'\bneeds\b(?!\.selection\.(?:outputs\.\w+|result)(?=[\s"!),=]))', body):
                return False
            if outputs.intersection(re.findall(r"needs\.selection\.outputs\.(\w+)", body)):
                return False
    return True


def independent_job_inputs(workflow: dict, gate: str, *, execution_inputs: bool = False) -> dict | None:
    """Compare a direct selection consumer with its own output and shared setup."""
    jobs = workflow.get("jobs", {})
    iam = gate == "system-iam-postgres"
    job_id = f"{gate}-verification" if iam else gate
    job = jobs.get(job_id, {})
    selection = jobs.get("selection", {})
    expression = str(job.get("if", ""))
    output_condition = r"needs\.selection\.outputs\.(\w+) == 'true'"
    condition = re.fullmatch(r"(?:always\(\) && (?:!cancelled\(\) && )?)?" + output_condition, expression)
    if iam:
        # The required job also checks the selection result. Compare its full
        # condition and evidence steps below, retaining the failure path.
        condition = re.search(
            r"needs\.selection\.result == 'success'.*needs\.selection\.outputs\.(system) == 'true'",
            expression,
        )
    if gate == "common-ftp":
        condition = re.fullmatch(
            r"always\(\) && (?:!cancelled\(\) && )?"
            r"\(\(github\.event_name == 'workflow_dispatch' && inputs\.release_suite == 'ftp-admission'\) \|\| "
            + output_condition + r"\)", expression,
        )
    if gate == "common-elasticsearch" and not condition:
        condition = re.fullmatch(r" \|\| ".join([output_condition] * 3), expression)
    if gate == "common-mysql-data-protection":
        condition = re.fullmatch(r"needs\.selection\.outputs\.(mysql_cases) != '\[\]'", expression)
    if job.get("needs") != "selection" or selection.get("needs") or not condition:
        return None
    consumer_outputs = condition.groups()
    consumer_refs = r"needs\.selection\.outputs\.(?:" + "|".join(map(re.escape, consumer_outputs)) + r")\b"
    # A consumer reading another result or output needs the complete workflow.
    body = json.dumps({k: v for k, v in job.items() if k != "needs"})
    if iam:
        body = body.replace("needs.selection.result", "")
    if "needs" in re.sub(consumer_refs, "", body):
        return None
    outputs = selection.get("outputs", {})
    other_jobs = json.dumps({key: value for key, value in jobs.items() if key not in (job_id, "selection")})
    if re.search(consumer_refs, other_jobs) or re.search(
        r"needs(?:\[|\.selection\[|\.selection\.outputs(?!\.))", other_jobs
    ):
        return None
    steps = selection["steps"]

    def direct_output(name: str) -> bool:
        field = "cases" if name == "mysql_cases" else "run"
        return outputs.get(name) == "${{ steps." + name + ".outputs." + field + " }}"

    for output in consumer_outputs:
        if not direct_output(output):
            return None
        source = next((step for step in steps if step.get("id") == output), {})
        if output == "mysql_cases":
            if source.get("run") != "python3 scripts/ci/select-module-gate.py --mysql-cases":
                return None
        elif not re.search(rf"(?:^| )--t2-gate {re.escape(gate)}(?: |$)", source.get("run", "")):
            return None
    scoped = selection_inputs(selection, set(consumer_outputs), execution_inputs=execution_inputs)
    if scoped is None:
        return None
    return {**workflow, "jobs": {job_id: job, "selection": scoped}}


def selection_inputs(selection: dict, consumer_outputs: set[str], *, execution_inputs: bool = False) -> dict | None:
    """Keep shared setup and indirect inputs. Drop only independent run outputs."""
    outputs = selection.get("outputs", {})
    steps = [
        step for step in selection.get("steps", [])
        if step.get("env", {}).get("ADDP_CI_META_ONLY") != "true"
    ]
    expressions = json.dumps(steps)
    if re.search(r"\bsteps\b(?!\.[\w-]+\.)", expressions):
        return None
    retained_steps = []
    retained_outputs = dict(outputs)
    for step in steps:
        step_id = step.get("id")
        command = step.get("run", "")
        ordinary_selector = re.fullmatch(
            r"python3 scripts/ci/select-module-gate\.py (?:--mysql-cases|--module [a-z0-9-]+"
            r"(?: --t2-gate [a-z0-9-]+(?: --(?:isolated-plugin-inputs|t2-execution-inputs|t2-inputs-only|t2-case [a-z0-9-]+(?: --t2-execution-inputs)?))?"
            r"(?: --runtime-engine-messages(?: [a-z0-9_-]+)*)?)?)", command,
        )
        ordinary_selector = ordinary_selector or command.startswith(
            'bash scripts/ci/select-gate-by-paths.sh "Release audit" '
        )
        if execution_inputs and command.startswith("[4,") and step.get("env", {}).get("ADDP_CI_OUTPUT_KEY", "run") == "run":
            # Psych stores a literal block as [4, content]. A plain invocation
            # of the shared path selector writes only its own run output.
            _, literal = json.loads(command)
            ordinary_selector = ordinary_selector or re.fullmatch(
                r'''bash scripts/ci/select-gate-by-paths\.sh "[\w ./()-]+"(?:[ \t]+'[\w./?*-]+')+''',
                literal.replace("\\\n", "").strip(),
            )
        field = "cases" if step_id == "mysql_cases" else "run"
        if (step_id and step_id not in consumer_outputs
                and set(step) <= {"name", "id", "if", "env", "run"}
                and all(key.startswith("ADDP_CI_") for key in step.get("env", {}))
                and ordinary_selector
                and f"steps.{step_id}." not in expressions
                and outputs.get(step_id) == "${{ steps." + step_id + ".outputs." + field + " }}"):
            retained_outputs.pop(step_id)
        else:
            retained_steps.append(step)
    return {**selection, "outputs": retained_outputs, "steps": retained_steps}


def _merge_base(repository: Path, base: str, head: str) -> str:
    return subprocess.check_output(["git", "merge-base", base, head], cwd=repository, text=True).strip()


_commit_merge_base = lru_cache(maxsize=32)(_merge_base)


def merge_base(repository: Path, base: str, head: str) -> str:
    # Symbolic revisions can move between comparisons, even in one checkout.
    if all(re.fullmatch(r"[0-9a-f]{40}", ref) for ref in (base, head)):
        return _commit_merge_base(repository.resolve(), base, head)
    return _merge_base(repository, base, head)


@lru_cache(maxsize=8)
def parsed_workflows(sources: tuple[str, ...]) -> str:
    # Preserve scalar spelling and quoting. A YAML 1.1 loader alone folds
    # e.g. a changed env value from "yes" to "on" into the same boolean.
    parse_workflows = """
      puts JSON.generate(JSON.parse(STDIN.read).map do |source|
        tree = Psych.parse_stream(source)
        next nil if tree.any? { |n| (n.respond_to?(:anchor) && n.anchor) || (n.respond_to?(:tag) && n.tag) }
        tree.grep(Psych::Nodes::Scalar).each do |n|
          n.value = [n.style, n.value].to_json unless n.plain
          n.tag = 'tag:yaml.org,2002:str'
          # Emit the explicit tag even when Psych would infer a boolean.
          n.plain = n.quoted = false
        end
        YAML.safe_load(tree.yaml)
      end)
    """
    return subprocess.check_output(
        ["ruby", "-rjson", "-ryaml", "-e", parse_workflows],
        input=json.dumps(sources), text=True,
    )


def workflow_snapshots(repository: Path, base: str, head: str, path: str) -> list[dict | None]:
    ancestor = merge_base(repository, base, head)
    sources = []
    for revision in dict.fromkeys((ancestor, head)):
        snapshot = subprocess.run(["git", "show", f"{revision}:{path}"], cwd=repository, capture_output=True)
        if snapshot.returncode:
            return [None, None]
        sources.append(snapshot.stdout.decode())
    # Consumers pop jobs and steps. Only share the immutable JSON, never a mutable tree.
    if sources[0] == sources[-1]:
        encoded = parsed_workflows((sources[0],))
        return [json.loads(encoded)[0], json.loads(encoded)[0]]
    return compare_selector_checkouts(path, json.loads(parsed_workflows(tuple(sources))))


def compare_selector_checkouts(path: str, snapshots: list[dict | None]) -> list[dict | None]:
    # Only the two selectors compare the synthetic PR merge with its first
    # parent. Leave actual job checkouts and single-revision evidence intact.
    selector = {PLATFORM_WORKFLOW: "platform-build-scope", RELEASE_WORKFLOW: "selection"}.get(path)
    before, after = snapshots
    if not selector or not before or not after:
        return snapshots
    old = before.get("jobs", {}).get(selector, {}).get("steps", [])
    new = after.get("jobs", {}).get(selector, {}).get("steps", [])
    if not old or not new or not re.fullmatch(r"actions/checkout@[0-9a-f]{40}", old[0].get("uses", "")):
        return snapshots
    depth = "${{ github.event_name == 'pull_request' && startsWith(github.ref, 'refs/pull/') && endsWith(github.ref, '/merge') && 2 || 0 }}"
    if (old[0].get("with") == {"fetch-depth": "0", "persist-credentials": "false"}
            and new[0] == {**old[0], "with": {"fetch-depth": depth, "persist-credentials": "false"}}):
        old[0]["with"]["fetch-depth"] = depth
    return snapshots


def connect_switch_inputs(command: str) -> tuple[str, str] | None:
    # The owner selector writes frontend_scope and Go outputs before the
    # Connect-only flag. Keep the prefix and the complete path selector.
    if not command.startswith("[4,"):
        return None
    _, body = json.loads(command)
    before, call, paths = body.partition('ADDP_CI_OUTPUT_KEY=connect ADDP_CI_FORCE=')
    prefix, marker, flags = before.rpartition(")'\n")
    flag, _, paths = paths.partition("\n")
    if not marker or not call or not paths.lstrip().startswith('bash scripts/ci/select-gate-by-paths.sh "Connect CDC authorization"'):
        return None
    for line in flags.splitlines():
        line = line.strip()
        if not line or line.startswith("#") or line in {"connect_force=true", "connect_force=false", "fi"}:
            continue
        if line == 'git merge-base --is-ancestor "$ADDP_CI_BEFORE" "$ADDP_CI_HEAD"; then':
            continue
        if not re.fullmatch(r'(?:el)?if \[\[ [ "$A-Z_a-z0-9!=&-]+ \]\](?:; then| &&)', line):
            return None
    if not re.fullmatch(r'''"(?:\$connect_force|\$\{\{ [\w. !=&'|-]+ \}\})" \\''', flag):
        return None
    return prefix, paths


def changed_platform_outputs(old: dict, new: dict) -> set[str] | None:
    """Return isolated output changes, or None for a shared or unknown change."""
    if not old or not new or old.get("needs"):
        return None
    previous, current = dict(old), dict(new)
    steps, updates = previous.pop("steps", []), current.pop("steps", [])
    outputs, revised = previous.pop("outputs", {}), current.pop("outputs", {})
    if (previous != current or len(steps) != len(updates)
            or (outputs.keys() ^ revised.keys()) - {"platform_covered", "documentation_checked"}):
        return None
    changed = {key for key in outputs.keys() | revised.keys() if outputs.get(key) != revised.get(key)}
    for left, right in zip(steps, updates):
        if left == right:
            continue
        producer = left.get("id")
        if producer != right.get("id"):
            return None
        if producer == "selection" and (left | {"run": right.get("run")}) == right:
            original = connect_switch_inputs(left.get("run", ""))
            if (original and original == connect_switch_inputs(right["run"])
                    and outputs.get("connect") == "${{ steps.selection.outputs.connect }}"
                    and "steps.selection.outputs.connect" not in json.dumps(steps + updates)):
                changed.add("connect")
                continue
        if producer not in {"runtimes", "go_workspace", "execution_online", "common_python", "agent", "copilot", "knowledge"}:
            return None
        # Only plain selector invocations are isolated. Shell blocks, shared
        # environment writes or forwarding an output to another step are not.
        if (left.get("run") != right.get("run") or not left.get("run", "").startswith("python3 scripts/")
                or (left.keys() | right.keys()) - {"id", "name", "run", "env"}
                or f"steps.{producer}." in json.dumps(steps + updates)):
            return None
        changed.update(key for key, value in outputs.items() if f"steps.{producer}." in value)
    return changed


def unchanged_platform_jobs(repository: Path, base: str, head: str) -> set[str]:
    before, after = workflow_snapshots(repository, base, head, PLATFORM_WORKFLOW)
    if not before or not after:
        return set()
    old = before.pop("jobs", {})
    new = after.pop("jobs", {})
    scope = "platform-build-scope"
    changed = changed_platform_outputs(old.get(scope, {}), new.get(scope, {}))
    if before != after or changed is None:
        return set()
    unchanged = set()
    for name, job in old.items():
        if job.get("needs") != scope or job != new.get(name):
            continue
        body = json.dumps({key: value for key, value in job.items() if key != "needs"})
        ref = r"\bneeds\.platform-build-scope\.outputs\.(\w+)\b"
        if changed and (re.search(r"\bneeds\b", re.sub(ref, "", body)) or changed.intersection(re.findall(ref, body))):
            continue
        unchanged.add(name)
    if old.get("frontend-deterministic") != new.get("frontend-deterministic") or (
        old.get("frontend-deterministic", {}).get("needs") != "frontend-ci-registration"
    ):
        unchanged.discard("frontend-ci-registration")
    return unchanged


def release_job_unchanged(snapshots: list[dict | None], gate: str, *, execution_inputs: bool = False) -> bool:
    if gate in RELEASE_PATH_JOBS:
        # Shell selectors share the full selection job. Compare it and the
        # consumer while leaving independent Release/T2 jobs out of scope.
        scoped = []
        for workflow in snapshots:
            jobs = workflow.get("jobs", {}) if workflow else {}
            if jobs.get(gate, {}).get("needs") != "selection" or "selection" not in jobs:
                return False
            scoped.append({**workflow, "jobs": {gate: jobs[gate], "selection": jobs["selection"]}})
        return scoped[0] == scoped[1]
    before, after = (independent_job_inputs(workflow, gate, execution_inputs=execution_inputs) if workflow else None
                     for workflow in snapshots)
    return before is not None and before == after


@lru_cache(maxsize=16)
def frontend_workflow_unchanged(repository: Path, base: str, head: str, *, skip_archive: bool = False) -> bool:
    # Registration still validates routing before it expands the matrix.
    if "frontend-ci-registration" in unchanged_platform_jobs(repository, base, head):
        return True
    before, after = workflow_snapshots(repository, base, head, PLATFORM_WORKFLOW)
    if not before or not after:
        return False
    # Registration may read prior evidence on the first PR attempt. Compare
    # every other input, including the command and the permissions.
    push = "github.event_name == 'push' && github.ref == 'refs/heads/main'"
    first_pr = "github.event_name == 'pull_request' && github.run_attempt == 1"
    for snapshot in (before, after):
        steps = snapshot.get("jobs", {}).get("frontend-ci-registration", {}).get("steps", [])
        for step in steps:
            if (step.get("id") == "frontends"
                    and step.get("run") == "python3 scripts/ci/check-frontend-ci-registration.py --select-matrix"
                    and step.get("env", {}).get("ADDP_CI_GH_TOKEN") ==
                    "${{ ((" + push + ") || (" + first_pr + ")) && github.token || '' }}"):
                step["env"]["ADDP_CI_GH_TOKEN"] = "${{ " + push + " && github.token || '' }}"
    if before == after:
        return True
    # Compare the complete matrix after removing only the archive preparation
    # that cannot run for this module. Keep all owners and all shared changes.
    if skip_archive:
        guards = {
            "Configure Console Ubuntu archive": "matrix.module == 'console'",
            "Configure Console and Manager Ubuntu archive": "matrix.module == 'console' || matrix.module == 'manager'",
            "Configure Console, Develop and Manager Ubuntu archive": "matrix.module == 'console' || matrix.module == 'develop' || matrix.module == 'manager'",
        }
        for snapshot in (before, after):
            steps = snapshot.get("jobs", {}).get("frontend-deterministic", {}).get("steps", [])
            steps[:] = [step for step in steps if not (
                set(step) == {"name", "if", "run"} and step["name"] in guards
                and step["if"] == guards[step["name"]]
            )]
        if before == after:
            return True
    old, new = before.pop("jobs", {}), after.pop("jobs", {})
    scope = "platform-build-scope"
    # A cumulative diff may also contain unrelated selector edits. Only the
    # upstream outputs used by the registration guards and diff must stay stable.
    changed = changed_platform_outputs(old.get(scope, {}), new.get(scope, {}))
    if (before != after or changed is None or changed & {"frontend_scope", "image_control", "main_base"}
            or old.get("frontend-deterministic") != new.get("frontend-deterministic")
            or old.get("frontend-deterministic", {}).get("needs") != "frontend-ci-registration"):
        return False
    registrar = "frontend-ci-registration"
    guard = "needs.platform-build-scope.outputs.frontend_scope != 'backend-only'"
    guarded = guard + " && needs.platform-build-scope.outputs.image_control != 'true'"
    previous, current = old.get(registrar, {}), new.get(registrar, {})
    if previous.get("if") == guarded:
        previous, current = current, previous
    if previous.get("needs") != scope or previous.get("if") != guard or current.get("if") != guarded:
        return False
    if changed and re.search(r"\bneeds\b", json.dumps({
        key: value for key, value in previous.items() if key not in {"if", "needs"}
    }).replace("${{ needs.platform-build-scope.outputs.main_base }}", "")):
        return False
    # Moving the same image-only predicate upstream leaves ordinary PRs
    # and pushes with the exact original event and comparison base.
    producer = [step for step in old[scope].get("steps", []) if step.get("id") == "image_control"]
    steps = previous.get("steps", [])
    if (old[scope].get("outputs", {}).get("image_control") != "${{ steps.image_control.outputs.only }}"
            or len(producer) != 1 or steps[1:2] != producer
            or producer[0].get("run") != "python3 scripts/ci/select-image-services.py --image-control-scope"):
        return False
    selection = [step for step in steps if step.get("id") == "frontends"]
    if len(selection) != 1:
        return False
    env = selection[0].get("env", {})
    for key, value, original in (("EVENT", "'push'", "github.event_name"),
                                 ("BEFORE", "github.sha", "github.event.before")):
        mapped = "${{ steps.image_control.outputs.only == 'true' && " + value + " || " + original + " }}"
        if env.get("ADDP_CI_" + key) != mapped:
            return False
        env["ADDP_CI_" + key] = "${{ " + original + " }}"
    steps.pop(1)
    return (previous | {"if": guarded}) == current


def scoped_selector_tree(source: str, path: str, consumer: str) -> ast.Module | None:
    def independent_body(main: ast.FunctionDef, omitted: list[ast.stmt]) -> bool:
        # Bindings can shadow a global used elsewhere in main. A yield would
        # turn every invocation into a generator, even on an inactive branch.
        referenced = {n.id for n in ast.walk(main) if isinstance(n, ast.Name) and isinstance(n.ctx, ast.Load)}
        referenced -= {n.id for n in ast.walk(main) if isinstance(n, ast.Name) and isinstance(n.ctx, ast.Store)}
        for stmt in omitted:
            for n in ast.walk(stmt):
                if isinstance(n, (ast.Yield, ast.YieldFrom, ast.Global, ast.Nonlocal, ast.Import, ast.ImportFrom,
                                  ast.FunctionDef, ast.AsyncFunctionDef, ast.ClassDef, ast.ExceptHandler, ast.Match)):
                    return False
                if isinstance(n, ast.Name) and n.id in referenced and isinstance(n.ctx, (ast.Store, ast.Del)):
                    return False
        return True

    tree = ast.parse(source)
    if path == CHANGE_SELECTOR and consumer in {"owner-go", "selector-suite", "platform-checks"}:
        # Only Connect sets this output key. Keep the shared path computation,
        # the guard and the Production Owner elif in the comparison.
        mains = [n for n in tree.body if isinstance(n, ast.FunctionDef) and n.name == "main"]
        if len(mains) != 1:
            return None
        main = mains[0]
        guard = "os.environ.get('ADDP_CI_OUTPUT_KEY') == 'connect'"
        branches = [branch for block in main.body if isinstance(block, ast.Try)
                    for dispatch in block.body if isinstance(dispatch, ast.If) and not dispatch.orelse
                    and ast.unparse(dispatch.test) == "args.runtime_paths"
                    for branch in dispatch.body if isinstance(branch, ast.If) and ast.unparse(branch.test) == guard]
        if len(branches) == 1:
            branch = branches[0]
            body, branch.body = branch.body, [ast.Pass()]
            if not independent_body(main, body):
                return None
        if consumer == "owner-go":
            return tree
        if consumer == "selector-suite":
            for scope in tree.body:
                if not isinstance(scope, ast.FunctionDef) or scope.name != "select_platform_scope":
                    continue
                # The shared frontend unit-file branch only selects the existing
                # frontend gate. Keep its predecessor, fallback and every output.
                unit = ast.parse(r"""
if (files and environment["ADDP_CI_EVENT"] in {"pull_request", "push"}
    and all(re.fullmatch(r"common-frontend/(basic|chart|map|graph)/tests/[A-Za-z0-9_-]+\.test\.mjs", path)
            for path in files)
    and all(row.startswith(":100644 100644 ") for row in git_paths(
        repository, ["diff", "--raw", "--no-renames", "-z", base, head, "--"])[::2])):
    platform_checks = "frontend"
elif frontend_platform_only(files):
    platform_checks = "frontend"
""").body[0]
                for parent in ast.walk(scope):
                    if (isinstance(parent, ast.If) and len(parent.orelse) == 1
                            and ast.dump(parent.orelse[0]) == ast.dump(unit)):
                        parent.orelse = unit.orelse
                        break
                # Compare the Online plan signature, caller and output verbatim.
                plans = [n for n in scope.body if isinstance(n, ast.FunctionDef)
                         and n.name == "platform_online_targets"]
                if len(plans) == 1 and not plans[0].decorator_list:
                    if any(isinstance(n, (ast.Global, ast.Nonlocal, ast.Yield, ast.YieldFrom))
                           for n in ast.walk(plans[0])):
                        return None
                    plans[0].body = [ast.Pass()]
    if path == "scripts/ci/select-image-services.py":
        # Release invokes --image-control-scope and imports registered_services
        # through release-images.py. Only Platform plans images and looks up prior jobs.
        constants = {"RUNTIME_SUITES", "GO_STEPS", "PYTHON_GATES"}
        private = {"platform_pr_coverage", "platform_pr_gates", "verified_platform_outputs",
                   "added_frontend_image"} | constants
        mains = [n for n in tree.body if isinstance(n, ast.FunctionDef) and n.name == "main"]
        if len(mains) != 1:
            return None
        main = mains[0]
        guards = [i for i, n in enumerate(main.body) if isinstance(n, ast.If) and not n.orelse
                  and ast.unparse(n.test) == "args.image_control_scope" and isinstance(n.body[-1], ast.Return)]
        if len(guards) != 1:
            return None
        tail = main.body[guards[0] + 1:]
        main.body = main.body[:guards[0] + 1]
        if not independent_body(main, tail):
            return None
        for node in list(tree.body):
            if isinstance(node, ast.FunctionDef) and node.name == "changed_image_paths":
                # Retain the diff reader and any caller outside the exact
                # registration filter, including the shared release registry.
                registration = ast.parse("""
if "scripts/build/build-images.sh" in paths and added_frontend_image(repository, base, head, paths):
    paths.remove("scripts/build/build-images.sh")
""").body[0]
                node.body = [stmt for stmt in node.body if ast.dump(stmt) != ast.dump(registration)]
            if (isinstance(node, ast.FunctionDef) and node.name in private
                    and node.name not in constants):
                if node.decorator_list or node.args.defaults or any(node.args.kw_defaults):
                    return None
                tree.body.remove(node)
            elif (isinstance(node, ast.Assign) and len(node.targets) == 1
                  and ast.unparse(node.targets[0]) in constants):
                try:
                    ast.literal_eval(node.value)
                except (ValueError, TypeError):
                    return None
                tree.body.remove(node)
        if any(isinstance(n, ast.Name) and n.id in private for n in ast.walk(tree)):
            return None
        return tree
    guide_paths = set()
    if path == CHANGE_SELECTOR and consumer in {
        "frontend-matrix", "frontend-paths", "runtime", "platform-python",
        "release", "isolated_plugin_inputs", "t2_execution_inputs",
    }:
        # These commands never execute the platform/local documentation gate.
        # Normalize just the reviewed Markdown ownership contract, not the
        # underlying diff, declared inputs or the shared fallback. Go and the
        # platform still compare their own fixture and frozen-source checks.
        private = {"REVIEWED_MODULE_DOCS", "MODULE_GUIDE_PATHS", "MODULE_GUIDES", "GEOPYTHON_CATALOGUE",
                   "guidance_document", "reviewed_module_docs", "requires_platform_review"}
        # Capture the top-level guide list before removing its declaration.
        normalized = []
        ignored = private | {"reviewed", "json"}
        for node in tree.body:
            if isinstance(node, ast.Import) and ast.unparse(node) == "import json":
                continue
            if isinstance(node, ast.Assign) and len(node.targets) == 1:
                key = ast.unparse(node.targets[0])
                if key == "MODULE_GUIDES" and isinstance(node.value, ast.Set) and all(
                    isinstance(x, ast.Constant) and isinstance(x.value, str)
                    and re.fullmatch(r"[a-z][a-z0-9-]*", x.value) for x in node.value.elts
                ):
                    guide_paths.update(x.value + "/CLAUDE.md" for x in node.value.elts)
                    continue
                if key == "MODULE_GUIDE_PATHS" and ast.unparse(node.value) == (
                    "frozenset((f'{name}/CLAUDE.md' for name in MODULE_GUIDES))"
                ):
                    continue
                if key == "GEOPYTHON_CATALOGUE" and ast.unparse(node.value) == (
                    "'engines/geopython-workflow/operators/README.md'"
                ):
                    continue
                if (key == "REVIEWED_MODULE_DOCS" and isinstance(node.value, ast.Call)
                        and ast.unparse(node.value.func) == "frozenset" and not node.value.keywords
                        and len(node.value.args) == 1 and isinstance(node.value.args[0], ast.Set)
                        and all(ast.unparse(x) in {"*MODULE_GUIDE_PATHS", "GEOPYTHON_CATALOGUE"}
                                or isinstance(x, ast.Constant) and isinstance(x.value, str)
                                and re.fullmatch(r"[a-z][a-z0-9-]*/(?:[^/]+/)*[^/]+\.md", x.value)
                                for x in node.value.args[0].elts)):
                    continue
            if isinstance(node, ast.FunctionDef):
                if node.name == "reviewed_module_docs":
                    # Do not hide a broadened filter (e.g. dropping mixed code).
                    if (node.decorator_list or ast.unparse(node.args) != "files: list[str]"
                            or len(node.body) != 2 or not isinstance(node.body[0], ast.If)
                            or node.body[0].orelse or ast.unparse(node.body[0].test) not in {
                                "set(files) <= REVIEWED_MODULE_DOCS | MODULE_DOCUMENTATION",
                                "all((path in REVIEWED_MODULE_DOCS or guidance_document(path) for path in files))",
                            } or len(node.body[0].body) != 1 or ast.unparse(node.body[0].body[0]) !=
                            "return set(files).intersection(REVIEWED_MODULE_DOCS)" or ast.unparse(node.body[1]) != "return set()"):
                        return None
                    continue
                if node.name == "guidance_document":
                    guidance_bodies = {
                        "return path in {'AGENTS.md', 'CLAUDE.md', 'docs/projects/hunan-bigdata/AGENTS.md', "
                        "'docs/projects/guoneng/AGENTS.md'} or path in MODULE_DOCUMENTATION or path in "
                        "MODULE_GUIDE_PATHS or (path.startswith(NARRATIVE_DOCUMENTATION) and path.endswith('.md'))",
                        "return path in {'AGENTS.md', 'CLAUDE.md', 'docs/projects/hunan-bigdata/AGENTS.md', "
                        "'docs/projects/guoneng/AGENTS.md'} or path in MODULE_DOCUMENTATION or path in "
                        "MODULE_GUIDE_PATHS or (path.startswith('knowledge/docs/') and path.endswith('.md')) or "
                        "(path.startswith(NARRATIVE_DOCUMENTATION) and path.endswith('.md'))",
                    }
                    if (node.decorator_list or ast.unparse(node.args) != "path: str" or len(node.body) != 1
                            or ast.unparse(node.body[0]) not in guidance_bodies):
                        return None
                    continue
                if (node.name == "requires_platform_review" and not node.decorator_list
                        and not node.args.defaults and not node.args.kw_defaults):
                    continue
                if node.name == "affected_modules":
                    node.body = [stmt for stmt in node.body if ast.unparse(stmt) not in {
                        "reviewed = reviewed_module_docs(files)",
                        "if reviewed:\n    owner_files = [path for path in owner_files if path not in reviewed]",
                    }]
                    for stmt in node.body:
                        if not (isinstance(stmt, ast.Assign) and isinstance(stmt.value, ast.SetComp)):
                            continue
                        # The template guide guard has its own comparison below.
                        # Keep it intact on both sides of an ownership change.
                        for prefix in ("", "path != ORCHESTRATOR_TEMPLATE_GUIDE and "):
                            expected = ast.parse(
                                "roots = {path.split('/', 1)[0] for path in files if "
                                f"{prefix}path not in reviewed and '/' in path}}"
                            ).body[0]
                            if ast.dump(stmt) == ast.dump(expected):
                                stmt.value.generators[0].ifs[0] = ast.parse(prefix + "'/' in path", mode="eval").body
                                break
                if node.name == "main":
                    for block in node.body:
                        if isinstance(block, ast.Try):
                            for stmt in block.body:
                                if (isinstance(stmt, ast.If) and not stmt.orelse and ast.unparse(stmt.test) ==
                                        "build or (documentation_only(files) and (not requires_platform_review(repository, files)))"):
                                    stmt.test.values[1] = stmt.test.values[1].values[0]
                if node.name == "documentation_only":
                    # Prior revisions kept this list local to documentation_only.
                    for stmt in node.body:
                        if (isinstance(stmt, ast.Assign) and len(stmt.targets) == 1
                                and ast.unparse(stmt.targets[0]) == "guides" and isinstance(stmt.value, ast.Set)):
                            guide_paths.update(x.value + "/CLAUDE.md" for x in stmt.value.elts
                                               if isinstance(x, ast.Constant) and isinstance(x.value, str)
                                               and re.fullmatch(r"[a-z][a-z0-9-]*", x.value))
                if node.name in {"select_go_workspace", "select_platform_scope", "documentation_only"}:
                    normalized.append(node)
                    continue
            if any(isinstance(ref, ast.Name) and ref.id in ignored for ref in ast.walk(node)):
                return None
            normalized.append(node)
        tree.body = normalized
    if path == CHANGE_SELECTOR:
        # Only test-changed reaches the local worktree scan. Keep any change to
        # the dispatch, the scan itself or shared consumer functions.
        local = ast.parse("""
if files and all(path.startswith("scripts/") for path in files):
    from platform_test_scope import run_local
    if run_local(repository, files, args, MODULE_GATE, validate_documentation, declared_gate_inputs):
        return 0
""").body[0]
        previous_local = ast.parse("""
if files and all(path.endswith("_test.py") for path in files):
    from platform_test_scope import run_local
    if run_local(repository, files, args, MODULE_GATE, validate_whitespace, declared_gate_inputs):
        return 0
""").body[0]
        for main in tree.body:
            if not isinstance(main, ast.FunctionDef) or main.name != "main":
                continue
            for block in main.body:
                if not isinstance(block, ast.Try):
                    continue
                for i, stmt in enumerate(block.body):
                    if (i >= 2 and isinstance(stmt, ast.If) and ast.dump(stmt) in {ast.dump(local), ast.dump(previous_local)}
                            and ast.unparse(block.body[i - 2]) == "files = changed_files(repository, args.base_ref)"
                            and not any(isinstance(ref, ast.Name) and ref.id == "run_local" and ref not in ast.walk(stmt)
                                        for ref in ast.walk(main))):
                        block.body.pop(i)
                        break
                # Only the local documentation branch executes this extra test.
                # Keep its enclosing gate, other commands and any changed guard visible.
                manual = ast.parse("""
if DEPLOYMENT_GUIDE in files and not build:
    steps.append(MODULE_GATE.Step("release manual", (
        sys.executable, "-m", "unittest",
        "scripts.ci.check-build-registration_test.MonolithSiteTest.test_release_unpacked_commands_and_optional_extensions",
    ), repository))
""").body[0]
                for stmt in block.body:
                    if (isinstance(stmt, ast.If) and not stmt.orelse
                            and ast.unparse(stmt.test) in {
                                "build or documentation_only(files)",
                                "build or (documentation_only(files) and (not requires_platform_review(repository, files)))",
                            }):
                        stmt.body = [step for step in stmt.body if ast.dump(step) != ast.dump(manual)]
        # Ignore only reviewed Markdown exclusions in directory ownership.
        # Declared T2 reads, mixed inputs and the actual matrix still use the new rules.
        guide = "ORCHESTRATOR_TEMPLATE_GUIDE"
        declaration = f"{guide} = 'orchestrator/docs/参数化模板说明.md'"
        for node in list(tree.body):
            if isinstance(node, ast.Assign) and ast.unparse(node) == declaration:
                tree.body.remove(node)
                for fn in tree.body:
                    if not isinstance(fn, ast.FunctionDef) or fn.name != "affected_modules":
                        continue
                    for stmt in fn.body:
                        if (isinstance(stmt, ast.Assign) and len(stmt.targets) == 1
                                and ast.unparse(stmt.targets[0]) in {"affected", "roots"}
                                and isinstance(stmt.value, ast.SetComp) and len(stmt.value.generators) == 1):
                            filters = stmt.value.generators[0].ifs
                            if (len(filters) == 1 and isinstance(filters[0], ast.BoolOp)
                                    and isinstance(filters[0].op, ast.And)
                                    and ast.unparse(filters[0].values[0]) == f"path != {guide}"):
                                filters[0].values.pop(0)
                                if len(filters[0].values) == 1:
                                    filters[0] = filters[0].values[0]
                break
        # Only normalize this literal. Keep every other input and the
        # global fallback visible to all consumers of the path classifier.
        for node in tree.body:
            if (isinstance(node, ast.Assign) and len(node.targets) == 1
                    and ast.unparse(node.targets[0]) == "SCOPED_CI_CONTROL_FILES"
                    and isinstance(node.value, ast.Set)):
                node.value.elts = [item for item in node.value.elts if not (
                    isinstance(item, ast.Constant) and item.value in {
                        "scripts/ci/select-gate-by-paths.sh", "scripts/ci/check-quality-online-ci-registration_test.py",
                    })]
        if consumer in {"runtime", "frontend-matrix", "frontend-paths", "platform-python",
                        "platform-checks", "go-workspace"}:
            # Platform does not set Release selection. Compare the shared
            # body, signature and every fallback, including any else branch.
            for node in tree.body:
                if isinstance(node, ast.FunctionDef) and node.name == "affected_modules":
                    node.body = [stmt for stmt in node.body if not (
                        isinstance(stmt, ast.If) and not stmt.orelse
                        and isinstance(stmt.test, ast.Name) and stmt.test.id == "release_selection"
                    )]
        if consumer in {"release", "isolated_plugin_inputs", "t2_execution_inputs"}:
            # A literal module-guide exclusion only changes directory ownership.
            # Actual mixed paths still use the current rule and declared inputs.
            for fn in tree.body:
                if not isinstance(fn, ast.FunctionDef) or fn.name != "affected_modules":
                    continue
                for block in fn.body:
                    if not (isinstance(block, ast.If) and ast.unparse(block.test) == "release_selection"
                            and not block.orelse and len(block.body) == 1):
                        continue
                    owner = block.body[0]
                    if not (isinstance(owner, ast.Assign) and isinstance(owner.value, ast.ListComp)
                            and len(owner.value.generators) == 1
                            and ast.unparse(owner).startswith("owner_files = [path for path in files if ")):
                        continue
                    filters = owner.value.generators[0].ifs
                    if (len(filters) != 1 or not isinstance(filters[0], ast.BoolOp)
                            or not isinstance(filters[0].op, ast.And) or len(filters[0].values) < 3):
                        continue
                    terms = filters[0].values
                    for term in terms:
                        if (isinstance(term, ast.Compare) and ast.unparse(term.left) == "path"
                                and len(term.ops) == 1 and isinstance(term.ops[0], ast.NotIn)
                                and isinstance(term.comparators[0], ast.Set)
                                and all(isinstance(item, ast.Constant) and item.value in guide_paths
                                        for item in term.comparators[0].elts)):
                            terms.remove(term)
                            break
        # Platform and test-changed evaluate these predicates directly. The
        # runtime, Release and matrix commands never use them to filter files.
        predicates = {"documentation_only", "external_table_format_only"}
        for node in tree.body:
            if isinstance(node, ast.FunctionDef) and node.name in predicates:
                node.body = [ast.Pass()]
                if (node.name == "documentation_only" and len(node.args.kwonlyargs) == 1
                        and node.args.kwonlyargs[0].arg == "standalone"
                        and isinstance(node.args.kw_defaults[0], ast.Constant) and node.args.kw_defaults[0].value is True):
                    node.args.kwonlyargs.clear()
                    node.args.kw_defaults.clear()
            elif not (isinstance(node, ast.FunctionDef) and node.name in {"main", "select_platform_scope"}):
                if any(isinstance(ref, ast.Name) and ref.id in predicates for ref in ast.walk(node)):
                    return None
        if consumer in {"runtime", "platform-checks", "platform-python", "go-workspace", "selector-suite"}:
            # This control only routes platform preflight and frontend registration.
            for node in tree.body:
                if isinstance(node, ast.FunctionDef) and node.name == "selector_checks_only":
                    node.body = [ast.Pass()]
                elif not (isinstance(node, ast.FunctionDef) and node.name == "select_platform_scope"):
                    if any(isinstance(ref, ast.Name) and ref.id == "selector_checks_only" for ref in ast.walk(node)):
                        return None
        if consumer in {"runtime", "frontend-matrix", "selector-suite", "go-workspace",
                        "platform-python", "frontend-paths", "platform-checks", "release",
                        "isolated_plugin_inputs", "t2_execution_inputs"}:
            # Only the exact Makefile branch is independent of other paths.
            # Mixed diffs still use the current parser before this comparison.
            release_tests = ast.parse("""
if "Makefile" in files and not MODULE_GATE.gate_input_covers(inputs, "Makefile"):
    changes = scoped_make_changes(repository, base, head)
    if changes and changes <= {"test-k3s-release", "test-k3s-pilot", "test-compose-release"}:
        files.remove("Makefile")
""").body[0]
            recipes = {"TEST_RECIPE", "PLATFORM_TEST_RECIPES", "PLATFORM_TEST_COMMAND"}
            for node in list(tree.body):
                if (isinstance(node, ast.Assign) and len(node.targets) == 1
                        and isinstance(node.targets[0], ast.Name) and node.targets[0].id in recipes
                        and isinstance(node.value, ast.Call) and ast.unparse(node.value.func) == "re.compile"
                        and not node.value.keywords and len(node.value.args) == 1
                        and isinstance(node.value.args[0], ast.Constant) and isinstance(node.value.args[0].value, str)):
                    tree.body.remove(node)
                elif isinstance(node, ast.FunctionDef) and node.name == "scoped_make_changes":
                    node.body = [ast.Pass()]
                elif any(isinstance(ref, ast.Name) and ref.id in recipes for ref in ast.walk(node)):
                    return None
                elif (isinstance(node, ast.FunctionDef) and node.name == "module_paths_between"
                      and len(node.body) >= 2 and ast.dump(node.body[-2]) == ast.dump(release_tests)
                      and ast.unparse(node.body[-1]) == "return files"):
                    node.body.pop(-2)
        if consumer in {"runtime", "frontend-matrix", "platform-python", "go-workspace"}:
            # --runtime-paths is a separate CLI operation for shell gates.
            # Preserve its condition, the shared parser and all other dispatch.
            main = next((n for n in tree.body if isinstance(n, ast.FunctionDef) and n.name == "main"), None)
            if main is None:
                return None
            for block in main.body:
                if not isinstance(block, ast.Try):
                    continue
                for stmt in block.body:
                    if isinstance(stmt, ast.If) and not stmt.orelse and ast.unparse(stmt.test) == "args.runtime_paths":
                        stmt.body = [ast.Pass()]
        if consumer in {"frontend-paths", "frontend-matrix", "platform-checks"}:
            if consumer in {"frontend-paths", "frontend-matrix"}:
                platform_helpers = {"_platform_consumer_targets", "platform_swagger_targets",
                                    "platform_prepare_targets", "PLATFORM_SWAGGER_MODULES",
                                    "PLATFORM_SWAGGER_FASTAPI"}
                for node in tree.body:
                    if isinstance(node, ast.FunctionDef) and node.name == "select_platform_scope":
                        node.body = [ast.Pass()]
                tree.body = [node for node in tree.body
                             if not (isinstance(node, ast.FunctionDef) and node.name in platform_helpers)
                             and not (isinstance(node, ast.Assign) and len(node.targets) == 1
                                      and isinstance(node.targets[0], ast.Name)
                                      and node.targets[0].id in platform_helpers)]
                if any(isinstance(ref, ast.Name) and ref.id in platform_helpers
                       for node in tree.body for ref in ast.walk(node)):
                    return None
            return tree
    if consumer in {"runtime", "platform-python", "go-workspace", "selector-suite"}:
        # Ignore only commands the consumer never runs. Verify every reference
        # before masking bodies so a new call between commands stays visible.
        main = next((n for n in tree.body if isinstance(n, ast.FunctionDef) and n.name == "main"), None)
        commands = {}
        if consumer != "selector-suite":
            commands["select_platform_scope"] = "platform_ci"
        if consumer != "go-workspace":
            commands["select_go_workspace"] = "go_workspace"
        if consumer != "runtime":
            commands["select_runtime_jobs"] = "runtime_jobs"
        else:
            # Compare the actual Runtime inputs and dispatch. Only the two
            # guards that remove this selector's own path are interchangeable.
            runtime = [n for n in tree.body if isinstance(n, ast.FunctionDef) and n.name == "select_runtime_jobs"]
            if len(runtime) != 1:
                return None
            body = runtime[0].body
            legacy = ast.parse("""
if "scripts/test/changed-gate.py" in files:
    selector = runpy.run_path(str(Path(__file__).parents[1] / "ci/select-module-gate.py"))
    if selector["scoped_selector_unchanged"](repository, base, environment["ADDP_CI_HEAD"],
                                            "scripts/test/changed-gate.py", consumer="runtime"):
        files.remove("scripts/test/changed-gate.py")
""").body[0]
            scoped = ast.parse("""
selector_path = "scripts/test/changed-gate.py"
affected = None
if selector_path in files:
    selector = runpy.run_path(str(Path(__file__).parents[1] / "ci/select-module-gate.py"))
    affected = selector["runtime_selector_changes"](repository, base, environment["ADDP_CI_HEAD"])
    if affected is not None and not affected.issubset(runtime_inputs):
        affected = None
""").body
            guard = ast.parse("if affected is not None and runtime not in affected: matches.remove(selector_path)").body[0]
            original_size = len(body)
            scoped_signature = [ast.dump(n) for n in scoped]
            for index, stmt in enumerate(body):
                if (isinstance(stmt, ast.If) and ast.dump(stmt) == ast.dump(legacy)
                        and index + 1 < len(body) and isinstance(body[index + 1], ast.Assign)
                        and ast.unparse(body[index + 1].targets[0]) == "shared"):
                    del body[index]
                    break
                if (isinstance(stmt, ast.Assign) and ast.dump(stmt) == scoped_signature[0]
                        and [ast.dump(n) for n in body[index:index + 3]] == scoped_signature
                        and index + 3 < len(body) and isinstance(body[index + 3], ast.With)):
                    loops = [n for n in ast.walk(runtime[0]) if isinstance(n, ast.For)
                             and ast.unparse(n.iter) == "runtime_inputs.items()"]
                    if len(loops) != 1:
                        return None
                    guards = [n for n, after in zip(loops[0].body, loops[0].body[1:])
                              if isinstance(n, ast.If) and ast.dump(n) == ast.dump(guard)
                              and isinstance(after, ast.If) and ast.unparse(after.test) == "job in unchanged"]
                    if len(guards) != 1:
                        return None
                    loops[0].body.remove(guards[0])
                    del body[index:index + 3]
                    break
            # Leave unknown forms intact, including older functions without a filter.
            if len(body) < original_size:
                if any(isinstance(n, ast.Name) and n.id in {"selector", "selector_path", "affected"}
                       for n in ast.walk(runtime[0])):
                    return None
                # Removing the guard altogether must remain a visible change.
                body.append(legacy)
        for name, flag in commands.items():
            dispatch = next((n for n in ast.walk(main) if isinstance(n, ast.If)
                             and ast.unparse(n.test) == f"args.{flag}"), None) if main else None
            refs = [n for n in ast.walk(tree) if isinstance(n, ast.Name) and n.id == name]
            if len(refs) != 1 or not dispatch or dispatch.orelse or refs[0] not in ast.walk(dispatch):
                return None
        for node in tree.body:
            if isinstance(node, ast.FunctionDef) and node.name in commands:
                node.body = [ast.Pass()]
        return tree
    if path == FRONTEND_REGISTRATION:
        # The System-only argument is applied after selection. Registration
        # tests exercise the generated Make command, including full fallbacks.
        # Keep changes to discovery, the guard or other callers visible.
        superseded = ast.parse("""
if selected and (newer := selector["superseding_run"](repository, environment, "platform-ci.yml")):
    print(f"Frontend matrix superseded before expansion by {newer}")
    if summary := environment.get("GITHUB_STEP_SUMMARY"):
        with Path(summary).open("a") as stream:
            print(f"- Frontend matrix superseded before expansion by {newer}", file=stream)
    selected = []
""").body[0]
        batch_label = ast.parse("""
source_kind = {"schedule": "main push", "pull_request": "batch source PR"}.get(
    environment.get("ADDP_CI_EVENT"), "same-tree PR")
""").body[0]
        spec_guard = ast.parse(
            "if module == 'system' and entry.get('playwright'):\n"
            "    entry = system_browser_entry(repository, matrix_inputs, selector, entry)"
        ).body[0]
        for node in list(tree.body):
            if isinstance(node, ast.FunctionDef) and node.name == "system_browser_entry":
                if (node.decorator_list or ast.unparse(node.args) !=
                        "repository: Path, inputs, selector: dict, entry: dict" or not node.returns
                        or ast.unparse(node.returns) != "dict"):
                    return None
                tree.body.remove(node)
            if isinstance(node, ast.FunctionDef) and node.name == "select_frontend_matrix":
                for block in ast.walk(node):
                    if (isinstance(block, ast.If) and ast.unparse(block.test) == "run"
                            and len(block.body) == 2 and ast.dump(block.body[0]) == ast.dump(spec_guard)
                            and ast.unparse(block.body[1]) == "selected.append(entry)"):
                        block.body.pop(0)
        if any(isinstance(ref, ast.Name) and ref.id == "system_browser_entry" for ref in ast.walk(tree)):
            return None
        # Validation runs as a separate invocation before --select-matrix.
        # Preserve dispatch, imports, module discovery and every matrix helper.
        checks = {"validate_frontend_matrix_routing", "validate_registration",
                  "validate_independent_frontend_jobs", "workflow_jobs"}
        archive_checks = {"validate_console_browser_preparation", "validate_browser_archive"}
        for node in list(tree.body):
            if (isinstance(node, ast.FunctionDef) and node.name in archive_checks and not node.decorator_list
                    and ast.unparse(node.args) in {"jobs: list[str]", "jobs: list[str], *, has_console: bool=True"}
                    and node.returns and ast.unparse(node.returns) == "list[str]"):
                tree.body.remove(node)
                continue
            if isinstance(node, ast.FunctionDef) and node.name in checks and not node.decorator_list:
                node.body = [ast.Pass()]
                if node.name == "validate_registration" and ast.unparse(node.args).endswith(
                    ", *, jobs: list[str] | None=None"
                ):
                    node.args.kwonlyargs.clear()
                    node.args.kw_defaults.clear()
            if isinstance(node, ast.FunctionDef) and node.name == "main":
                for block in node.body:
                    if (isinstance(block, ast.Try) and block.body and ast.unparse(block.body[0]) ==
                            "if args.select_matrix:\n    select_frontend_matrix(repository, dict(os.environ))\n    return 0"):
                        block.body = block.body[:1]
            if any(isinstance(ref, ast.Name) and ref.id in checks | archive_checks for ref in ast.walk(node)):
                return None
            if not isinstance(node, ast.FunctionDef):
                continue
            if node.name == "batch_service_source":
                if (node.decorator_list or node.returns or ast.unparse(node.args) !=
                        "repository: Path, environment: dict[str, str], selector: dict"):
                    return None
                tree.body.remove(node)
            if node.name == "reused_frontends":
                node.body = [ast.Pass()]
            if node.name == "select_frontend_matrix":
                # Only the exact stale-run guard immediately before evidence lookup.
                for i, stmt in enumerate(node.body[:-1]):
                    if (ast.dump(stmt) == ast.dump(superseded) and ast.unparse(node.body[i + 1]) ==
                            "reused = reused_frontends(repository, environment, selected, selector)"):
                        node.body.pop(i)
                        break
                node.body = [stmt for stmt in node.body if ast.dump(stmt) != ast.dump(batch_label) and not (
                    isinstance(stmt, ast.Assign) and ast.unparse(stmt.targets[0]) == "source_kind"
                    and isinstance(stmt.value, ast.IfExp))]
                for loop in ast.walk(node):
                    if (isinstance(loop, ast.For) and ast.unparse(loop.iter) == "reused.items()"
                            and len(loop.body) == 1 and isinstance(loop.body[0], ast.Expr)
                            and isinstance(call := loop.body[0].value, ast.Call)
                            and ast.unparse(call.func) in {"print", "handle.write"}
                            and call.args and isinstance(call.args[0], ast.JoinedStr)
                            and all(isinstance(x, (ast.Constant, ast.FormattedValue, ast.Name, ast.Load, ast.JoinedStr))
                                    for x in ast.walk(call.args[0]))):
                        call.args[0] = ast.Constant("")
        if any(isinstance(ref, ast.Name) and ref.id == "batch_service_source" for ref in ast.walk(tree)):
            return None
        return tree
    change = path == CHANGE_SELECTOR
    target = "affected_modules" if change else "select_module"
    functions = [node for node in tree.body if isinstance(node, ast.FunctionDef) and node.name == target]
    if len(functions) != 1:
        return None
    function = functions[0]
    if not change:
        # Only the main-push evidence lookup runs after the ordinary selection.
        # Keep any change to its dispatch, assignment or other call sites visible.
        provider = ast.dump(ast.parse(
            "if selected and (proof := provider_pr_evidence(args, environment)):\n"
            "    selected, reason = False, proof"
        ).body[0])
        for main in tree.body:
            if isinstance(main, ast.FunctionDef) and main.name == "main":
                for block in main.body:
                    if isinstance(block, ast.Try):
                        block.body = [stmt for stmt in block.body if ast.dump(stmt) != provider]
                if any(isinstance(ref, ast.Name) and ref.id in {"proof", "provider_pr_evidence"} for ref in ast.walk(main)):
                    return None
        # Other commands never consume the MySQL case list. Keep dispatch,
        # parameters and shared helpers visible, and reject any additional caller.
        mysql = [n for n in tree.body if isinstance(n, ast.FunctionDef) and n.name == "select_mysql_cases"]
        if mysql:
            calls = [n for n in ast.walk(tree) if isinstance(n, ast.Name) and n.id == "select_mysql_cases"]
            guards = [stmt for main in tree.body if isinstance(main, ast.FunctionDef) and main.name == "main"
                      for block in main.body if isinstance(block, ast.Try) for stmt in block.body
                      if isinstance(stmt, ast.If) and ast.unparse(stmt.test) == "args.mysql_cases"]
            if (len(mysql) != 1 or len(calls) != 1 or len(guards) != 1 or not guards[0].body
                    or calls[0] not in ast.walk(guards[0].body[0])
                    or ast.unparse(guards[0].body[0]) != "cases = select_mysql_cases(repository, dict(os.environ))"):
                return None
            mysql[0].body = [ast.Pass()]
        # Only the exact owner guard may differ in the workflow comparator call.
        for node in tree.body:
            if (isinstance(node, ast.FunctionDef) and node.name == "frontend_workflow_unchanged"
                    and ast.unparse(node.args) == "repository: Path, base: str, head: str, *, skip_archive: bool=False"):
                node.args.kwonlyargs.clear()
                node.args.kw_defaults.clear()
        for call in ast.walk(function):
            if isinstance(call, ast.Call) and ast.unparse(call) in {
                "frontend_workflow_unchanged(repository, base, head, skip_archive=module_name not in {'console', 'manager'})",
                "frontend_workflow_unchanged(repository, base, head, skip_archive=module_name not in {'console', 'develop', 'manager'})",
            }:
                call.keywords.clear()
        # Checkout comparison is covered by preflight. Keep YAML parsing,
        # the single-revision evidence path and any other callers visible.
        for node in list(tree.body):
            if not isinstance(node, ast.FunctionDef):
                continue
            if node.name == "compare_selector_checkouts" and not node.decorator_list:
                tree.body.remove(node)
            elif node.name == "workflow_snapshots" and isinstance(node.body[-1], ast.Return):
                value = node.body[-1].value
                if ast.unparse(value) == "compare_selector_checkouts(path, json.loads(parsed_workflows(tuple(sources))))":
                    node.body[-1].value = value.args[1]
        if any(isinstance(n, ast.Name) and n.id == "compare_selector_checkouts" for n in ast.walk(tree)):
            return None
        # Only the literal list of isolated Platform recipes is covered by
        # the Make graph tests. Keep workflow parsing, callers and fallbacks.
        for helper in tree.body:
            if not isinstance(helper, ast.FunctionDef) or helper.name != "release_reads_make_changes":
                continue
            # Only the complete set of extracted Online fixture targets can
            # join the existing check. Keep the Make graph traversal visible.
            online = ast.parse(
                "{'test-online-core-runner', 'test-online-go-fixture-unit', "
                "'test-online-engine-registration-unit', 'test-raster-source-permissions-unit'} <= changes",
                mode="eval",
            ).body
            for guard in helper.body:
                if (isinstance(guard, ast.If) and isinstance(guard.test, ast.BoolOp)
                        and isinstance(guard.test.op, ast.Or) and len(guard.test.values) == 2):
                    last = guard.test.values[-1]
                    if (isinstance(last, ast.UnaryOp) and isinstance(last.op, ast.Not)
                            and isinstance(last.operand, ast.BoolOp) and isinstance(last.operand.op, ast.Or)
                            and len(last.operand.values) == 2 and ast.dump(last.operand.values[0]) == ast.dump(online)):
                        last.operand = last.operand.values[1]
            for check in ast.walk(helper):
                if not (isinstance(check, ast.Compare) and isinstance(check.left, ast.Name)
                        and check.left.id == "target" and len(check.ops) == 1
                        and isinstance(check.ops[0], ast.In) and isinstance(check.comparators[0], ast.Set)):
                    continue
                targets = check.comparators[0]
                for extracted in (
                    {"test-raster-contour-fixture-unit", "test-raster-online-runner",
                     "test-vector-topology-online-runner"},
                    {"test-online-core-runner", "test-online-shared-unit"},
                    {"test-vector-topology-capacity-runner"},
                ):
                    if extracted <= {item.value for item in targets.elts if isinstance(item, ast.Constant)}:
                        targets.elts = [item for item in targets.elts
                                        if not (isinstance(item, ast.Constant) and item.value in extracted)]
        # Compare the previous two-selector form with the three-selector form.
        # Do not mask additions of business paths or changes to the filters.
        for node in tree.body:
            if isinstance(node, ast.FunctionDef) and node.name in {"prepare_release_inputs", "release_changed_paths"}:
                for loop in ast.walk(node):
                    if (isinstance(loop, (ast.For, ast.comprehension)) and ast.unparse(loop.target) == "path"
                            and ast.unparse(loop.iter) ==
                            "(CHANGE_SELECTOR, MODULE_SELECTOR, 'scripts/ci/select-image-services.py')"):
                        loop.iter.elts.pop()
        # These helpers only compare CI wiring. The real workflow diff still
        # goes through them below for each affected job.
        tree.body = [node for node in tree.body
                     if not (isinstance(node, ast.FunctionDef) and node.name == "selection_inputs")]
        for node in tree.body:
            if isinstance(node, ast.FunctionDef) and node.name in {"independent_job_inputs", "release_consumers_unchanged"}:
                node.body = [ast.Pass()]
            elif any(isinstance(ref, ast.Name) and ref.id == "selection_inputs" for ref in ast.walk(node)):
                return None
        # Source caching belongs only to the self-comparison. A new caller
        # outside this boundary makes the change a shared input again.
        cache_helpers = {"_selector_source", "_selector_signature", "_frontend_inputs_equal",
                         "_frontend_input_signature", "runtime_selector_changes"}
        for node in list(tree.body):
            if isinstance(node, ast.FunctionDef) and node.name in cache_helpers:
                tree.body.remove(node)
            elif isinstance(node, ast.FunctionDef) and node.name in {
                "scoped_selector_unchanged", "frontend_change_selector_unchanged",
            }:
                node.body = [ast.Pass()]
                node.decorator_list = [d for d in node.decorator_list if ast.unparse(d) != "lru_cache(maxsize=16)"]
            elif any(isinstance(ref, ast.Name) and ref.id in cache_helpers for ref in ast.walk(node)):
                return None
        # Compare the code that selects product inputs, not the selector's
        # decision to remove its own path. Never discard a general files filter.
        test_path = "scripts/ci/select-module-gate_test.py"
        control_paths = {
            test_path, "scripts/ci/check-frontend-ci-registration_test.py",
            "scripts/ci/select-image-services.py", "scripts/ci/check-build-registration.py",
        }
        for node in list(tree.body):
            # The registration check and its own tests still run before the
            # matrix. Only the exact control path may be filtered here.
            if (isinstance(node, ast.Assign) and len(node.targets) == 1
                    and ast.unparse(node.targets[0]) == "FRONTEND_REGISTRATION"
                    and isinstance(node.value, ast.Constant) and node.value.value == FRONTEND_REGISTRATION):
                tree.body.remove(node)
            if isinstance(node, ast.FunctionDef) and node.name == "frontend_change_selector_unchanged":
                if (len(node.args.kwonlyargs) == 1 and node.args.kwonlyargs[0].arg == "matrix"
                        and isinstance(node.args.kw_defaults[0], ast.Constant) and node.args.kw_defaults[0].value is False):
                    node.args.kwonlyargs.clear()
                    node.args.kw_defaults.clear()
            if (isinstance(node, ast.Assign) and len(node.targets) == 1
                    and isinstance(node.targets[0], ast.Name)
                    and node.targets[0].id in {"FRONTEND_OTHER_CI_FILES", "RELEASE_OTHER_CI_FILES"}
                    and isinstance(node.value, ast.Call) and len(node.value.args) == 1
                    and isinstance(node.value.args[0], ast.Set)):
                # Only normalize the reviewed build check for Release. Other
                # edits to its exclusion list must still select the gates.
                ignored = control_paths if node.targets[0].id == "FRONTEND_OTHER_CI_FILES" else {
                    "scripts/ci/check-build-registration.py",
                }
                paths = node.value.args[0]
                paths.elts = [x for x in paths.elts if not (isinstance(x, ast.Constant) and x.value in ignored)]

        # Preflight owns these private frontend classifiers. Keep changed
        # callers, signatures, decorators and any other references visible.
        for helper, condition in (
            ("console_frontend_inputs", "module_name == 'console'"),
            ("registration_frontend_inputs", "not release_selection and "
             "(environment.get('ADDP_CI_EVENT') == 'pull_request' or "
             "environment.get('ADDP_CI_EVENT') == 'push' and environment.get('ADDP_CI_BEFORE', '').strip('0'))"),
            ("diagnostic_frontend_inputs", "SHARED_FRONTEND_CATALOGS.issubset(files) and "
             "(environment.get('ADDP_CI_EVENT') == 'pull_request' or "
             "environment.get('ADDP_CI_EVENT') == 'push' and environment.get('ADDP_CI_BEFORE', '').strip('0'))"),
        ):
            call = ast.parse(f"if {condition}:\n    files = {helper}(repository, base, head, files)").body[0]
            for node in list(tree.body):
                if isinstance(node, ast.FunctionDef) and node.name == helper:
                    if (node.decorator_list or ast.unparse(node.args) !=
                            "repository: Path, base: str, head: str, files: list[str]" or not node.returns
                            or ast.unparse(node.returns) != "list[str]"):
                        return None
                    tree.body.remove(node)
                    for block in function.body:
                        if isinstance(block, ast.If) and ast.unparse(block.test) == "frontend" and not block.orelse:
                            block.body = [stmt for stmt in block.body if ast.dump(stmt) != ast.dump(call)]
            if any(isinstance(ref, ast.Name) and ref.id == helper for ref in ast.walk(tree)):
                return None

        for helper, last in (("diagnostic_consumers", "includes_test: bool"),
                             ("registration_consumers", "shared: tuple[str, ...]")):
            result = "frozenset[str]" if helper == "diagnostic_consumers" else "frozenset[str] | None"
            for node in list(tree.body):
                if isinstance(node, ast.FunctionDef) and node.name == helper:
                    if ([ast.unparse(d) for d in node.decorator_list] != ["lru_cache(maxsize=32)"]
                            or ast.unparse(node.args) != f"repository: Path, base: str, head: str, {last}"
                            or not node.returns or ast.unparse(node.returns) != result):
                        return None
                    tree.body.remove(node)
            if any(isinstance(ref, ast.Name) and ref.id == helper for ref in ast.walk(tree)):
                return None

        # The route classifier is private to this exact frontend assignment.
        route_reader = "added_authorization_route_consumers"
        readers = [n for n in ast.walk(tree) if isinstance(n, ast.Name) and n.id == route_reader]
        for node in tree.body:
            if isinstance(node, ast.FunctionDef) and node.name == route_reader:
                calls = [n for n in function.body if isinstance(n, ast.If)
                         and ast.unparse(n.test) == "has_shared_route" and n.body and ast.unparse(n.body[0]) ==
                         "route_owners = added_authorization_route_consumers(repository, diff_base, head)"]
                if len(calls) != 1 or len(readers) != 1 or readers[0] not in ast.walk(calls[0].body[0]):
                    return None
                node.body = [ast.Pass()]

        def self_filter(statement: ast.stmt) -> bool:
            if not isinstance(statement, ast.If) or statement.orelse:
                return False
            return (re.fullmatch(
                r"MODULE_SELECTOR in files and scoped_selector_unchanged\(repository, base, head, MODULE_SELECTOR, consumer='(?:module|frontend)'(?: if frontend else 'module')?\)",
                ast.unparse(statement.test),
            ) is not None and len(statement.body) == 1 and ast.unparse(statement.body[0]) == "files.remove(MODULE_SELECTOR)")

        for node in list(function.body):
            if (isinstance(node, ast.Assign) and len(node.targets) == 1
                    and isinstance(node.targets[0], ast.Name) and node.targets[0].id == "consumer"
                    and isinstance(node.value, ast.IfExp)
                    and all(isinstance(x, (ast.IfExp, ast.Compare, ast.Eq, ast.Load))
                            or isinstance(x, ast.Name) and x.id in {"t2_gate", "isolated_plugin_inputs", "t2_execution_inputs"}
                            or isinstance(x, ast.Constant) and x.value in {
                                "iam", "system-iam-postgres", "release", "isolated_plugin_inputs", "t2_execution_inputs",
                            } for x in ast.walk(node.value))):
                # Only the comparison above uses this scope. Keep calls, argument
                # defaults and the actual gate dispatch in the signature.
                function.body.remove(node)
            if not isinstance(node, ast.If) or node.orelse:
                continue
            if isinstance(node.test, ast.Name) and node.test.id == "frontend":
                registration_filter = ast.parse(
                    "if FRONTEND_REGISTRATION in files and scoped_selector_unchanged("
                    "repository, base, head, FRONTEND_REGISTRATION, consumer='frontend'):\n"
                    "    files.remove(FRONTEND_REGISTRATION)"
                ).body[0]
                for call in ast.walk(node):
                    if isinstance(call, ast.Call) and ast.unparse(call) == (
                        "frontend_change_selector_unchanged(repository, base, head, matrix=True)"
                    ):
                        call.keywords.clear()
                node.body = [part for part in node.body if not self_filter(part)
                             and ast.dump(part) != ast.dump(registration_filter)]
            if (ast.dump(node.test) == ast.dump(ast.parse("not release_selection and not t2_gate", mode="eval").body)
                    and len(node.body) == 2 and self_filter(node.body[1])
                    and ast.unparse(node.body[0]) == f"files = [path for path in files if path != '{test_path}']"):
                function.body.remove(node)

        # This conservative check can only add jobs. Keep any other mutation of
        # the selected files or decision visible to the comparison.
        guard = ast.parse(
            "if frontend and not release_selection:\n"
            "    if files != original and (CHANGE_SELECTOR in original or MODULE_SELECTOR in original):\n"
            "        return True, 'selector maintenance changed the input paths'"
        ).body[0]
        declared_make = ast.parse(
            "if t2_gate and 'Makefile' in files and changed_gate.MODULE_GATE.gate_input_covers(inputs, 'Makefile'):\n"
            "    return True, f'{t2_gate}: matched its registered inputs'"
        ).body[0]
        initial_manager = ast.parse(
            "if frontend and module_name == 'manager' and environment.get('ADDP_CI_EVENT') == 'push' "
            "and not environment.get('ADDP_CI_BEFORE', '').strip('0'):\n"
            "    return True, 'cannot exclude Manager frontend changes without the push base'"
        ).body[0]
        additive_guards = {ast.dump(guard), ast.dump(declared_make), ast.dump(initial_manager)}
        function.body = [stmt for stmt in function.body if ast.dump(stmt) not in additive_guards]

        # These options are mutually exclusive. Strip only unreachable branches
        # without an else. A change to a default, dispatch or shared code remains visible.
        inactive = {"isolated_plugin_inputs", "t2_execution_inputs"} - {consumer}
        for node in list(function.body):
            if not isinstance(node, ast.If) or node.orelse:
                continue
            guard = node.test
            if isinstance(guard, ast.BoolOp) and isinstance(guard.op, ast.And):
                guard = guard.values[0]
            if isinstance(guard, ast.Name) and guard.id in inactive:
                function.body.remove(node)
        if "t2_execution_inputs" in inactive:
            # The Go command is separate. A new reference in shared module
            # selection makes the helper relevant to that consumer again.
            tree.body = [node for node in tree.body if not (
                isinstance(node, ast.FunctionDef) and node.name == "frontend_make_base")]
            if any(isinstance(node, ast.Name) and node.id == "frontend_make_base" for node in ast.walk(tree)):
                return None
            packages = {"EXECUTION_TEST_PACKAGES", "RUSTFS_TEST_PACKAGES"}
            for node in list(tree.body):
                if (isinstance(node, ast.Assign) and len(node.targets) == 1
                        and isinstance(node.targets[0], ast.Name) and node.targets[0].id in packages):
                    try:
                        ast.literal_eval(node.value)
                    except (ValueError, TypeError):
                        return None
                    tree.body.remove(node)
            if any(isinstance(node, ast.Name) and node.id in packages for node in ast.walk(tree)):
                return None
        # Coverage only supplies evidence to an already selected gate. Keep
        # the decision to use it, the event guards and the business inputs.
        if consumer not in {"frontend", "without-pr-evidence"}:
            evidence_helpers = {"normal_main_push", "monitor_pr_gates", "verified_monitor_job",
                                "provider_pr_gates", "verified_search_cases", "verified_provider_cases", "provider_pr_evidence",
                                "database_pr_gates", "verified_database_cases", "release_gate_steps",
                                "record_release_pr_coverage", "schedule_push_coverage"}
            # These helpers are private to evidence collection. Preserve
            # signatures, decorators and any new reference from input selection.
            readers = {"same_tree_pr_jobs", "verified_pr_jobs", "automatic_pr", "superseding_run", "actions_api"}
            for node in tree.body:
                if isinstance(node, ast.FunctionDef) and node.name in readers:
                    node.body = [ast.Pass()]
            tree.body = [node for node in tree.body
                         if not (isinstance(node, ast.FunctionDef) and node.name in evidence_helpers)]
            for node in tree.body:
                dispatcher = isinstance(node, ast.FunctionDef) and node.name in {"main", "record_push_coverage"}
                forbidden = readers if dispatcher else readers | evidence_helpers
                if any(isinstance(ref, ast.Name) and ref.id in forbidden for ref in ast.walk(node)):
                    return None
        # CLI help text is not an option name, action or default.
        for parser in tree.body:
            if not isinstance(parser, ast.FunctionDef) or parser.name != "parse_args":
                continue
            for call in ast.walk(parser):
                if not (isinstance(call, ast.Call) and isinstance(call.func, ast.Attribute)
                        and call.func.attr == "add_argument"):
                    continue
                for keyword in call.keywords:
                    if (keyword.arg == "help" and isinstance(keyword.value, ast.Constant)
                            and isinstance(keyword.value.value, str)):
                        keyword.value.value = ""
    if consumer == "frontend":
        # Frontend registration imports select_module directly, with no T2
        # gate. Keep shared filters, defaults and any references to other
        # commands outside their own dispatch.
        tree.body = [node for node in tree.body if not (isinstance(node, ast.FunctionDef) and node.name == "main")]
        for node in tree.body:
            if isinstance(node, ast.FunctionDef) and node.name == "parse_args":
                node.body = [stmt for stmt in node.body if not (
                    isinstance(stmt, ast.Expr) and isinstance(stmt.value, ast.Call)
                    and isinstance(stmt.value.func, ast.Attribute) and stmt.value.func.attr == "add_argument"
                    and stmt.value.args and isinstance(stmt.value.args[0], ast.Constant)
                    and stmt.value.args[0].value in {"--release-pr-coverage", "--reuse-spark-pr"})]
        # A packaging filter may replace the raw diff reader. Its result
        # must match the raw paths before treating that edit as control-only.
        for node in tree.body:
            if isinstance(node, ast.FunctionDef) and node.name in {"select_module", "release_changed_paths"}:
                for call in ast.walk(node):
                    if isinstance(call, ast.Call) and ast.unparse(call.func) == "changed_gate.module_paths_between":
                        if ast.unparse(call) in {"changed_gate.module_paths_between(repository, base, head, inputs)",
                                                 "changed_gate.module_paths_between(repository, base, head, declared_inputs)"}:
                            call.func.attr = "changed_files_between"
                            call.args.pop()
        for node in list(function.body):
            if (isinstance(node, ast.If) and not node.orelse and isinstance(node.test, ast.Compare)
                    and ast.unparse(node.test.left) == "t2_gate" and len(node.test.ops) == 1
                    and isinstance(node.test.ops[0], ast.In) and isinstance(node.test.comparators[0], ast.Set)
                    and all(isinstance(x, ast.Constant) and isinstance(x.value, str) for x in node.test.comparators[0].elts)):
                function.body.remove(node)
    # Frontend, Go, Execution and Release never enter the Platform-only Python branch.
    if not change and consumer != "module":
        function.body = [stmt for stmt in function.body if not (
            isinstance(stmt, ast.If) and not stmt.orelse and ast.unparse(stmt.test) ==
            "not (frontend or release_selection or t2_gate) and module_name in PLATFORM_PYTHON_JOBS"
        )]
    if consumer in {"without-pr-evidence", "frontend", "frontend-paths", "frontend-matrix"}:
        if consumer == "without-pr-evidence":
            # Compare the entire path to the Go dispatch. Release evidence
            # and matrix expansion after its unconditional return cannot run.
            main = next((n for n in tree.body if isinstance(n, ast.FunctionDef) and n.name == "main"), None)
            dispatch = ast.parse("""
if args.owner_go_runners:
    select_owner_go_runners(repository, dict(os.environ))
    return 0
""").body[0]
            guards = [(block, index) for block in main.body if isinstance(block, ast.Try)
                      for index, stmt in enumerate(block.body) if isinstance(stmt, ast.If)
                      and ast.dump(stmt) == ast.dump(dispatch)] if main else []
            if len(guards) == 1:
                block, index = guards[0]
                tail = block.body[index + 1:]
                del block.body[index + 1:]
                if not independent_body(main, tail):
                    return None
        # Go, Execution and frontend input selection do not read PR results.
        # Keep dispatch, shared helpers and any new references in the comparison.
        for node in tree.body:
            # The workflow comparison itself runs on this diff. Do not expand
            # every matrix just because its output comparison implementation changed.
            if isinstance(node, ast.FunctionDef) and node.name == "changed_platform_outputs":
                node.body = [ast.Pass()]
            # The private Go classifier is tested in preflight. Business paths
            # still go through the current classifier individually.
            if isinstance(node, ast.FunctionDef) and node.name in {
                "scoped_selector_tree", "private_backend_go", "frontend_workflow_unchanged",
                "select_platform_scope",
            }:
                node.body = [ast.Pass()]
        platform_helpers = {"_platform_consumer_targets", "platform_swagger_targets",
                            "platform_prepare_targets", "PLATFORM_SWAGGER_MODULES",
                            "PLATFORM_SWAGGER_FASTAPI"}
        tree.body = [node for node in tree.body
                     if not (isinstance(node, ast.FunctionDef) and node.name in platform_helpers)
                     and not (isinstance(node, ast.Assign) and len(node.targets) == 1
                              and isinstance(node.targets[0], ast.Name)
                              and node.targets[0].id in platform_helpers)]
        if any(isinstance(ref, ast.Name) and ref.id in platform_helpers
               for node in tree.body for ref in ast.walk(node)):
            return None
        # Frontend and Platform do not enter Release selection. Keep the
        # shared dispatcher and signatures, and reject new helper callers.
        release_helpers = {"release_reads_make_changes", "monitor_service_only"}
        for node in list(tree.body):
            if not isinstance(node, ast.FunctionDef):
                continue
            if node.name in {"prepare_release_inputs", "release_changed_paths"}:
                node.body = [ast.Pass()]
            elif (node.name in release_helpers and not node.decorator_list
                  and not node.args.defaults and not any(node.args.kw_defaults)):
                tree.body.remove(node)
        if any(isinstance(ref, ast.Name) and ref.id in release_helpers for ref in ast.walk(tree)):
            return None
        evidence = {"normal_main_push", "monitor_pr_gates", "verified_monitor_job",
                    "provider_pr_gates", "verified_search_cases", "verified_provider_cases", "provider_pr_evidence",
                    "database_pr_gates", "verified_database_cases", "release_gate_steps", "record_release_pr_coverage",
                    "same_tree_pr_jobs", "verified_pr_jobs", "automatic_pr", "superseding_run", "actions_api", "release_api",
                    "schedule_push_coverage", "record_push_coverage"}
        if consumer == "frontend":
            evidence.update({"spark_pr_job", "select_owner_go_runners"})
            constants = {"SPARK_PR_STEPS", "REUSABLE_RELEASE_GATES", "CSV_PLUGIN_FILES", "RELEASE_REGISTRATION"}
            for node in list(tree.body):
                if isinstance(node, ast.Assign) and len(node.targets) == 1 and ast.unparse(node.targets[0]) in constants:
                    try:
                        ast.literal_eval(node.value)
                    except (TypeError, ValueError):
                        return None
                    tree.body.remove(node)
            evidence.update(constants)
        tree.body = [node for node in tree.body
                     if not (isinstance(node, ast.FunctionDef) and node.name in evidence)
                     and not (isinstance(node, ast.ImportFrom) and node.module == "concurrent.futures"
                              and ast.unparse(node) == "from concurrent.futures import ThreadPoolExecutor")]
        for node in tree.body:
            if isinstance(node, ast.FunctionDef) and node.name == "main":
                continue
            if any(isinstance(ref, ast.Name) and ref.id in evidence | {"ThreadPoolExecutor"}
                   for ref in ast.walk(node)):
                return None
        return tree
    if consumer == "module":
        # Only the frontend branch consumes the workflow comparison. Keep
        # any new reference outside that branch visible to plain modules.
        frontend_blocks = [n for n in function.body if isinstance(n, ast.If) and not n.orelse
                           and isinstance(n.test, ast.Name) and n.test.id == "frontend"]
        if len(frontend_blocks) != 1:
            return None
        allowed = set(ast.walk(frontend_blocks[0]))
        if any(isinstance(n, ast.Name) and n.id == "frontend_workflow_unchanged" and n not in allowed
               for n in ast.walk(tree)):
            return None
        # Plain module selection runs neither the Go owner command nor a Release job comparator.
        releases = {"independent_job_inputs", "release_job_unchanged", "release_gate_steps", "database_pr_gates"}
        other_nodes = [node for node in tree.body
                       if not isinstance(node, ast.FunctionDef) or node.name not in releases]
        if any(isinstance(node, ast.Name) and node.id == "independent_job_inputs"
               for root in other_nodes for node in ast.walk(root)):
            return None
        for node in tree.body:
            if isinstance(node, ast.FunctionDef) and node.name in {
                    "private_backend_go", "select_owner_go_runners", "frontend_workflow_unchanged",
                    "scoped_selector_tree", "scoped_selector_unchanged"}:
                node.body = [ast.Pass()]
            if isinstance(node, ast.FunctionDef) and node.name == "main":
                continue
            if any(isinstance(ref, ast.Name) and ref.id == "select_owner_go_runners" for ref in ast.walk(node)):
                return None
        return tree

    # Only the frontend command enters these blocks. Keep the shared code
    # around them, including the argument defaults and Release path filtering.
    blocks = [statement for statement in function.body if isinstance(statement, ast.If)
              and isinstance(statement.test, ast.Name) and statement.test.id == "frontend"]
    if len(blocks) != 1 or blocks[0].orelse:
        return None
    function.body.remove(blocks[0])

    if change:
        excluded = {"FRONTEND_PRIVATE_STORAGE_INPUTS", "unchanged_platform_consumers",
                    "select_go_workspace", "select_runtime_jobs", "select_platform_scope", "selector_checks_only",
                    "redis_browser_only"}
        # These helpers are dispatched only by select_platform_scope. Their
        # implementation belongs to Platform selection and must not make the
        # frontend or Release consumers appear changed when their inputs stay
        # identical.
        excluded.update({"_platform_consumer_targets", "platform_swagger_targets",
                         "platform_prepare_targets", "PLATFORM_SWAGGER_MODULES",
                         "PLATFORM_SWAGGER_FASTAPI"})
        commands = {"go_workspace": "select_go_workspace", "runtime_jobs": "select_runtime_jobs",
                    "platform_ci": "select_platform_scope"}
        tree.body = [node for node in tree.body if not (isinstance(node, ast.Import)
                     and ast.unparse(node) == "import runpy")]
    else:
        # The comparison helpers only classify the selector files. Their
        # callers and the paths they may filter remain part of the comparison.
        excluded = {"OWNER_GO_FIXTURES", "SYSTEM_IAM_CATALOGS", "system_iam_vocabulary_changed", "private_backend_go",
                    "select_owner_go_runners", "unchanged_platform_jobs", "frontend_and_evidence_paths",
                    "frontend_workflow_unchanged", "changed_platform_outputs", "connect_switch_inputs",
                    "scoped_selector_tree", "scoped_selector_unchanged"}
        commands = {"owner_go_runners": "select_owner_go_runners"}
    entries = {ast.dump(ast.parse(
        f"if args.{flag}:\n    {name}(repository, dict(os.environ))\n    return 0"
    ).body[0]) for flag, name in commands.items()}
    for node in tree.body:
        if not isinstance(node, ast.FunctionDef):
            continue
        if node.name == "main":
            for body in node.body:
                if isinstance(body, ast.Try):
                    body.body = [statement for statement in body.body if ast.dump(statement) not in entries]
                    # Release paths use --release-paths, never the separate
                    # --runtime-paths shell output. Keep the shared path helpers.
                    if change:
                        body.body = [stmt for stmt in body.body if not (
                            isinstance(stmt, ast.If) and not stmt.orelse and ast.unparse(stmt.test) == "args.runtime_paths"
                        )]
        if not change and node.name == "parse_args":
            argument = ast.dump(ast.parse('operation.add_argument("--owner-go-runners", action="store_true")').body[0])
            node.body = [statement for statement in node.body if ast.dump(statement) != argument]
    tree.body = [node for node in tree.body
                 if not (isinstance(node, ast.FunctionDef) and node.name in excluded)
                 and not (isinstance(node, ast.Assign) and len(node.targets) == 1
                          and isinstance(node.targets[0], ast.Name) and node.targets[0].id in excluded)]
    if change:
        excluded.add("runpy")
    for root in tree.body:
        forbidden = excluded
        if isinstance(root, ast.FunctionDef) and root.name in {"release_changed_paths", "select_module", "prepare_release_inputs"}:
            forbidden = excluded - {"scoped_selector_unchanged"}
        if any((isinstance(node, ast.Name) and node.id in forbidden)
               or (isinstance(node, ast.Attribute) and node.attr in commands) for node in ast.walk(root)):
            return None
    return tree


@lru_cache(maxsize=16)
def _selector_source(repository: Path, commit: str, path: str) -> str:
    return subprocess.check_output(["git", "show", f"{commit}:{path}"], cwd=repository,
                                   text=True, stderr=subprocess.PIPE)


@lru_cache(maxsize=16)
def _selector_signature(repository: Path, commit: str, path: str, consumer: str) -> str | None:
    # Each consumer rewrites its own AST. Only immutable text is shared.
    tree = scoped_selector_tree(_selector_source(repository, commit, path), path, consumer)
    return ast.dump(tree) if tree is not None else None


def scoped_selector_unchanged(repository: Path, base: str, head: str, path: str, *, consumer: str = "release") -> bool:
    repository = repository.resolve()
    if not re.fullmatch(r"[0-9a-f]{40}", head):
        head = subprocess.check_output(["git", "rev-parse", "--verify", "--end-of-options", f"{head}^{{commit}}"],
                                       cwd=repository, text=True).strip()
    ancestor = merge_base(repository, base, head)
    try:
        before = _selector_signature(repository, ancestor, path, consumer)
        return before is not None and before == _selector_signature(repository, head, path, consumer)
    except (SyntaxError, subprocess.CalledProcessError):
        return False


def runtime_selector_changes(repository: Path, base: str, head: str) -> set[str] | None:
    """Compare static per-engine inputs once. None retains every runtime."""
    if not re.fullmatch(r"[0-9a-f]{40}", head):
        head = subprocess.check_output(["git", "rev-parse", "--verify", "--end-of-options", f"{head}^{{commit}}"],
                                       cwd=repository, text=True).strip()
    versions = []
    for revision in (merge_base(repository, base, head), head):
        try:
            source = _selector_source(repository, revision, CHANGE_SELECTOR)
            tree = scoped_selector_tree(source, CHANGE_SELECTOR, "runtime")
        except (SyntaxError, subprocess.CalledProcessError):
            return None
        if tree is None:
            return None
        owners = {}
        for node in tree.body:
            if not isinstance(node, ast.FunctionDef):
                continue
            if node.name == "geopython_fixture_input":
                owners["geopython-workflow", node.name] = ast.dump(node)
                node.body = [ast.Pass()]
            if node.name != "select_runtime_jobs":
                continue
            for stmt in node.body:
                if not isinstance(stmt, ast.Assign) or len(stmt.targets) != 1:
                    continue
                target = stmt.targets[0]
                if isinstance(target, ast.Name) and target.id in {"extra_inputs", "related_targets", "job_names"}:
                    if not isinstance(stmt.value, ast.Dict):
                        return None
                    for key, value in zip(stmt.value.keys, stmt.value.values):
                        if not isinstance(key, ast.Constant) or not isinstance(key.value, str):
                            return None
                        slot = (key.value, target.id)
                        if slot in owners or not isinstance(value, (ast.Tuple, ast.Constant)):
                            return None
                        values = value.elts if isinstance(value, ast.Tuple) else [value]
                        if not all(isinstance(item, ast.Constant) and isinstance(item.value, str) for item in values):
                            return None
                        owners[slot] = ast.dump(value)
                    # Keep additions/removals of runtime keys visible to the common loop.
                    stmt.value.values = [ast.Constant(None) for _ in stmt.value.keys]
                elif (isinstance(target, ast.Subscript) and ast.unparse(target.value) == "runtime_inputs"
                      and isinstance(target.slice, ast.Constant) and isinstance(stmt.value, ast.Tuple)):
                    slot = (target.slice.value, "runtime_inputs")
                    if slot in owners or not isinstance(target.slice.value, str):
                        return None
                    for item in stmt.value.elts:
                        if isinstance(item, ast.Constant) and isinstance(item.value, str):
                            continue
                        if ast.unparse(item) != "*sorted(SUPERMAP_TABLE_INPUTS)":
                            return None
                    owners[slot] = ast.dump(stmt.value)
                    stmt.value = ast.Constant(None)
        versions.append((ast.dump(tree), owners))
    (before, previous), (after, current) = versions
    if before != after or previous.keys() != current.keys():
        return None
    return {runtime for (runtime, field), value in previous.items() if current[runtime, field] != value}


def release_identity(repository: Path, environment: dict[str, str]) -> list[str]:
    return [str(repository.resolve()), *(environment.get(key, "") for key in (
        "GITHUB_RUN_ID", "GITHUB_RUN_ATTEMPT", "GITHUB_REF", "ADDP_CI_EVENT", "ADDP_CI_HEAD",
        "ADDP_CI_BEFORE", "ADDP_CI_MAIN_BASE", "ADDP_CI_PR_BASE", "ADDP_CI_SCHEDULE_BASE",
    ))]


def release_reads_make_changes(gate, repository: Path, base: str, head: str, files: list[str]) -> bool:
    """Only isolate test recipes outside the Release workflow's Make graph."""
    if "Makefile" not in files or RELEASE_WORKFLOW in files:
        return True
    changes = gate.scoped_make_changes(repository, base, head)
    if not changes or not ({"test-online-core-runner", "test-online-go-fixture-unit",
                            "test-online-engine-registration-unit", "test-raster-source-permissions-unit"} <= changes or all(
        target in {"test-platform-checks", "test-platform-preflight", "test-python-ci-registration",
                   "test-online-core-runner", "test-online-shared-unit", "test-vector-topology-capacity-runner",
                   "test-raster-contour-fixture-unit", "test-raster-online-runner", "test-vector-topology-online-runner"}
        or re.fullmatch(r"test-raster-[a-z0-9-]+-preparation", target) for target in changes
    )):
        return True
    workflow = repository / RELEASE_WORKFLOW
    if not workflow.is_file():
        return True
    targets = set()
    for line in workflow.read_text().splitlines():
        if not re.search(r"\bmake\b", line):
            continue
        command = re.fullmatch(
            r"\s*(?:run: )?make (test-[a-z0-9-]+)(?: [A-Z0-9_]+=(?:'[-a-z0-9 ]+'|[-a-z0-9]+))*", line,
        )
        if not command:
            return True
        targets.add(command[1])
    return not targets or gate.make_targets_read_changes(repository, tuple(targets), changes)


def monitor_service_only(repository: Path, gate, snapshot: dict) -> bool:
    """Only four metrics probes build Monitor internal/service, including its Go dependencies."""
    paths = snapshot["original"]
    service_inputs = {path for path in paths if re.fullmatch(
        r"common/(?:client|dataitem/authorizationfacts)/[^/]+\.go", path)}
    if not service_inputs or "monitor" not in snapshot["modules"]:
        return False
    inputs = registered_t2_inputs(repository, "monitor", "monitor-metrics")
    if any(gate.MODULE_GATE.gate_input_covers(inputs, path) for path in paths):
        return False
    # Apply the same plugin isolation as the metrics gate, then let the
    # shared matrix check every other input of the combined PR.
    rest = [path for path in paths if path not in service_inputs
            and not path.startswith(("common/engine/plugins/", "common/format/plugins/"))]
    return "monitor" not in gate.affected_modules(
        repository, rest, include_t2_inputs=False, release_selection=True, release_inputs=snapshot,
    )


def prepare_release_inputs(repository: Path, environment: dict[str, str]) -> None:
    """Share inputs only between the read-only steps of one Release selection job."""
    if environment.get("ADDP_CI_RELEASE_SELECTION") != "true":
        raise SelectionError("expected a Release selection job")
    gate = load_changed_gate(repository)
    base, head = selection_range(gate, repository, environment)
    if not base or not all(re.fullmatch(r"[0-9a-f]{40}", ref) for ref in (base, head)):
        return  # Full runs and moving refs keep the standalone selection path.
    original = gate.changed_files_between(repository, base, head)
    registry = gate.MODULE_GATE.ModuleRegistry(repository)
    snapshot = {
        "identity": release_identity(repository, environment),
        "base": base, "original": original, "modules": sorted(registry.modules),
        "release_make": release_reads_make_changes(gate, repository, base, head, original),
        "declarations": gate.declared_gate_inputs(registry.scripts),
        "common_go": sorted(gate.file_consumers(repository, "*/go.mod", "github.com/addp/common"))
        if any(path.startswith("common/") for path in original) else [],
        "unchanged": {
            consumer: [path for path in (CHANGE_SELECTOR, MODULE_SELECTOR, "scripts/ci/select-image-services.py")
                       if path in original and scoped_selector_unchanged(repository, base, head, path, consumer=consumer)]
            for consumer in ("release", "isolated_plugin_inputs", "t2_execution_inputs")
        },
        "workflow": workflow_snapshots(repository, base, head, RELEASE_WORKFLOW) if RELEASE_WORKFLOW in original else None,
    }
    main_push = (environment["ADDP_CI_EVENT"] == "push" and environment.get("GITHUB_REF") == "refs/heads/main"
                 and environment.get("ADDP_CI_FORCED") == "false" and environment.get("ADDP_CI_BEFORE") == base)
    snapshot["monitor_service_only"] = (
        (environment["ADDP_CI_EVENT"] == "pull_request" or main_push)
        and monitor_service_only(repository, gate, snapshot)
    )
    data = json.dumps(snapshot).encode()
    with tempfile.NamedTemporaryFile(prefix="release-", dir=required_environment(environment, "RUNNER_TEMP"),
                                     delete=False) as output:
        output.write(data)
    with Path(required_environment(environment, "GITHUB_ENV")).open("a") as env:
        if snapshot["monitor_service_only"]:
            print("Monitor metrics: only probes compiling internal/service are affected.")
            print("ADDP_CI_MONITOR_SERVICE_ONLY=true", file=env)
        print(f"ADDP_CI_RELEASE_INPUTS={Path(output.name).name}:{hashlib.sha256(data).hexdigest()}", file=env)


def read_release_inputs(repository: Path, environment: dict[str, str]) -> dict | None:
    if (environment.get("ADDP_CI_RELEASE_SELECTION") != "true"
            or environment.get("ADDP_CI_FORCE", "").lower() == "true"
            or "ADDP_CI_RELEASE_INPUTS" not in environment):
        return None
    name, _, digest = environment["ADDP_CI_RELEASE_INPUTS"].partition(":")
    if not re.fullmatch(r"release-[A-Za-z0-9_-]+", name):
        raise SelectionError("invalid Release input reference")
    try:
        data = (Path(required_environment(environment, "RUNNER_TEMP")) / name).read_bytes()
    except OSError as error:
        raise SelectionError("Release selection inputs unavailable") from error
    if hashlib.sha256(data).hexdigest() != digest:
        raise SelectionError("Release selection inputs changed")
    snapshot = json.loads(data)
    if snapshot["identity"] != release_identity(repository, environment):
        raise SelectionError("Release selection range changed")
    return snapshot


def release_changed_paths(changed_gate, repository: Path, base: str, head: str,
                          declared_inputs: tuple[str, ...] = (), *, consumer: str = "release",
                          snapshot: dict | None = None) -> list[str]:
    files = changed_gate.module_paths_between(repository, base, head, declared_inputs,
                                              original=snapshot["original"] if snapshot else None)
    ignored = set(RELEASE_OTHER_CI_FILES)
    if "Makefile" in files and not (snapshot["release_make"] if snapshot else
                                    release_reads_make_changes(changed_gate, repository, base, head, files)):
        ignored.add("Makefile")
    for path in (CHANGE_SELECTOR, MODULE_SELECTOR, "scripts/ci/select-image-services.py"):
        if path in files and (path in snapshot["unchanged"][consumer] if snapshot else
                              scoped_selector_unchanged(repository, base, head, path, consumer=consumer)):
            ignored.add(path)
    ignored = {path for path in ignored if not changed_gate.MODULE_GATE.gate_input_covers(declared_inputs, path)}
    ignored.update(changed_gate.backend_gate_exclusions(declared_inputs))
    return [path for path in files if path not in ignored]


def frontend_change_selector_unchanged(repository: Path, base: str, head: str, *, matrix: bool = False) -> bool:
    repository = repository.resolve()
    if not re.fullmatch(r"[0-9a-f]{40}", head):
        head = subprocess.check_output(["git", "rev-parse", "--verify", "--end-of-options", f"{head}^{{commit}}"],
                                       cwd=repository, text=True).strip()
    ancestor = merge_base(repository, base, head)
    try:
        before = _frontend_input_signature(repository, ancestor, matrix)
        return before is not None and before == _frontend_input_signature(repository, head, matrix)
    except subprocess.CalledProcessError:
        return False


@lru_cache(maxsize=16)
def _frontend_input_signature(repository: Path, revision: str, matrix: bool) -> str | None:
    # Many comparisons share a parent. Cache only the immutable result for
    # this revision and consumer, never the AST rewritten below.
    snapshot = _selector_source(repository, revision, CHANGE_SELECTOR)
    # The Runtime and Go workspace commands do not run when the frontend selector
    # imports this module or calls the separate --ci-pr-base command.
    source = snapshot.replace('ci.add_argument("--python-runtime-jobs", action="store_true")',
                              'ci.add_argument("--runtime-jobs", action="store_true")')
    source = source.replace("if args.python_runtime_jobs:\n            select_python_runtime_jobs(",
                            "if args.runtime_jobs:\n            select_runtime_jobs(")
    try:
        source_tree = scoped_selector_tree(source, CHANGE_SELECTOR,
                                           "frontend-matrix" if matrix else "frontend-paths")
    except SyntaxError:
        return None
    if source_tree is None:
        return None
    runtime_names = {"select_python_runtime_jobs", "select_runtime_jobs"}
    main = next((node for node in source_tree.body if isinstance(node, ast.FunctionDef) and node.name == "main"), None)
    for flag, names in (("runtime_jobs", runtime_names), ("go_workspace", {"select_go_workspace"}),
                        ("platform_ci", {"select_platform_scope"})):
        references = [node for node in ast.walk(source_tree) if isinstance(node, ast.Name) and node.id in names]
        dispatch = next((node for node in ast.walk(main) if isinstance(node, ast.If)
                         and ast.unparse(node.test) == f"args.{flag}"), None) if main else None
        if len(references) != 1 or not dispatch or references[0] not in ast.walk(dispatch):
            return None
        for definition in source_tree.body:
            if isinstance(definition, ast.FunctionDef) and definition.name in names:
                definition.name = f"select_{flag}"
                definition.body = []
    source_tree.body = [node for node in source_tree.body
                        if not (isinstance(node, ast.FunctionDef) and node.name == "selector_checks_only")]
    if any(isinstance(ref, ast.Name) and ref.id == "selector_checks_only" for ref in ast.walk(source_tree)):
        return None
    if matrix:
        # The frontend caller checks the actual path list against Git
        # before disregarding packaging-only changes.
        packaging = {"standalone_package_only", "standalone_release_added", "module_paths_between"}
        for node in source_tree.body:
            if isinstance(node, ast.FunctionDef) and node.name == "runtime_paths_between":
                node.body = []
        source_tree.body = [node for node in source_tree.body
                            if not (isinstance(node, ast.FunctionDef) and node.name in packaging)]
        if main:
            for block in main.body:
                if isinstance(block, ast.Try):
                    block.body = [stmt for stmt in block.body if not (
                        isinstance(stmt, ast.Assign) and ast.unparse(stmt) in {
                            "build = build_registration_only(files)",
                            "build = build_registration_only(files) or standalone_package_only(repository, files, args.base_ref or 'HEAD')",
                        })]
        if any(isinstance(ref, ast.Name) and ref.id in packaging for ref in ast.walk(source_tree)):
            return None
    return ast.dump(source_tree, include_attributes=False)


SHARED_FRONTEND_CATALOGS = frozenset(
    f"common-frontend/basic/src/i18n/{locale}.json" for locale in ("en", "zh-cn")
)
ENGINE_FIELD_LABEL = r"storageEngine\.[a-zA-Z][a-zA-Z0-9_]*"
SHARED_ROUTE_ACCESS = "common-frontend/basic/src/authorization/consoleRouteAccess.js"
ENGINE_APPROVAL_SOURCE = "common-frontend/basic/src/utils/engineApprovalInitialization.mjs"
ENGINE_APPROVAL_PATHS = frozenset({ENGINE_APPROVAL_SOURCE, "common-frontend/basic/tests/engineApprovalInitialization.test.mjs"})
RESOURCE_TREE_SOURCE = "common-frontend/basic/src/components/ResourceTreePicker.vue"
ROUTE_RULE = r"(?:platform|tenant)\('[a-z0-9_.-]+'(?:, '[a-z0-9_.-]+')*\)"


def unique_json_object(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError(f"duplicate JSON key: {key}")
        result[key] = value
    return result


OWNER_GO_FIXTURES = {
    "system": {
        "scripts/test/execution-online-contract.json",
        "scripts/test/execution-events-pagination-online.py",
        "scripts/test/cleanup-native-effects-online.py",
    },
    "develop": {"console/frontend/e2e/online/execution-navigation-local-support.mjs"},
    "transfer": {"scripts/test/transfer-relational-sql-etl-online.py"},
}
SYSTEM_IAM_CATALOGS = frozenset(
    f"system/frontend/src/i18n/{locale}.json" for locale in ("en", "zh-cn")
)


# The independent archive receiver starts this fixture from its PostgreSQL test.
# Neither file is compiled into cmd/server or the Redis and MySQL test packages.
AUDIT_RECEIVER_TESTS = frozenset({
    "system/backend/internal/auditarchive/receiver_postgres_test.go",
    "system/backend/internal/auditarchive/testdata/start-audit-source.sh",
})
AUDIT_TEST_DOC = "system/docs/tables/audit_logs表.md"


@lru_cache(maxsize=256)
def private_backend_go(repository: Path, base: str, head: str, path: str) -> bool:
    if path in AUDIT_RECEIVER_TESTS or path == AUDIT_TEST_DOC:
        return all(frontend_literal_consumers(repository, ref, [Path(path).name]) == set()
                   for ref in (base, head))
    # The grant catalog SQL is embedded in Go. Keep direct UI fixture reads
    # (including deleted inputs) and fall back to registration on grep errors.
    if re.fullmatch(r"system/backend/internal/migration/(?:catalog_test\.go|mysql_source_grant_catalog/[^/]+\.sql)", path):
        directory, _, name = path.rpartition("/")
        return all(frontend_literal_consumers(repository, ref, [name, directory.split("/")[-1] + "/"]) == set()
                   for ref in (base, head))
    if path.startswith("common/") and path.endswith(".go"):
        return True
    match = re.fullmatch(r"[a-z][a-z0-9-]*/backend/internal/(repository|service)/[^/]+\.go", path)
    runtime = path in {
        "orchestrator/backend/cmd/server/main.go",
        "orchestrator/backend/internal/service/execution_supervisor.go",
        "orchestrator/backend/internal/service/scheduler.go",
    }
    supervisor = path == "manager/backend/internal/worker/bounded_execution_supervisor.go"
    replay = path == "transfer/backend/internal/continuous/data_runner.go"
    if path in {"orchestrator/backend/cmd/server/main_test.go",
                "transfer/backend/internal/continuous/data_runner_test.go",
                "manager/backend/internal/worker/bounded_execution_supervisor_test.go"}:
        return True
    manager_reads = path in {
        "manager/backend/internal/models/protection_read.go",
        "manager/backend/internal/protection/read_boundary.go",
        "manager/backend/internal/protection/read_boundary_postgres_integration_test.go",
    }
    if manager_reads:
        # The browser uses the API, not the read registry. Check fixture reads
        # on both revisions before dropping even the database test.
        markers = ["protection_read.go", "read_boundary.go", "read_boundary_postgres_integration_test.go",
                   "ProtectionRead", "ReadBoundary", "protection_reads"]
        if any(frontend_literal_consumers(repository, ref, markers) != set() for ref in (base, head)):
            return False
    if not match and not runtime and not supervisor and not replay and not manager_reads:
        return False
    if path.endswith("_test.go"):
        return True

    # One service file can contain both queue workers and public response structs.
    # Inspect changed declarations and method bodies, never a whole directory.
    patch = subprocess.check_output([
        "git", "diff", "--no-renames", "--no-ext-diff", "--no-textconv", "--unified=0",
        f"{base}...{head}", "--", path,
    ], cwd=repository, text=True)
    sections = re.findall(r"(?m)^@@ .*? @@(.*)$", patch)
    if not sections or "new file mode " in patch or "deleted file mode " in patch:
        return False
    lines = "\n".join(line[1:] for line in patch.splitlines()
                      if line.startswith(("+", "-")) and not line.startswith(("+++", "---")))
    # Catalog's search adapters return UUIDs. Only their local provider hit
    # records consume these JSON tags; response types and policy stay visible.
    if path.startswith("catalog/backend/internal/service/search_"):
        name = Path(path).name
        if name == "search_projection.go":
            internal = all(re.fullmatch(r"//.*|const catalogSearchBatchSize = [1-9][0-9]*", line)
                           for line in lines.splitlines())
        elif name in {"search_elasticsearch.go", "search_meilisearch.go"}:
            internal = (all(section == " import (" or re.match(
                r" func \(\w+ \*(?:Elasticsearch|Meilisearch)CatalogIndex\) SearchCatalogEntries\(", section,
            ) for section in sections)
                and not re.search(r"(?m)^\S|binding:|gin\.|\.JSON\(|@|[Aa]ccess|[Tt]enant|[Vv]isibility|"
                                  r"[Pp]ermission|[Aa]uthoriz|[Rr]oute|[Dd]epartment|[Ff]ilter(?!\.Search,)", lines)
                and all(tag in {"hits", "sort", "id", "_id"} for tag in re.findall(r'json:"([^"]*)"', lines)))
        else:
            internal = False
        if internal:
            markers = [name, "SearchCatalogEntries", "catalogSearchBatchSize"]
            return all(frontend_literal_consumers(repository, ref, markers) == set() for ref in (base, head))
    if re.search(r"json:|binding:|gin\.|\.JSON\(|[Pp]ermission|[Aa]uthorize|[Cc]heckAccess|[Rr]oute|"
                 r"\.(?:GET|POST|PUT|DELETE|PATCH|Handle|Use|Group)\(|@(?:Param|Success|Failure)", lines):
        return False
    if manager_reads:
        # Only the private GORM record and registry lifecycle. Public methods
        # keep their signatures even when a delegate collapses to a one-liner.
        if path.endswith("/protection_read.go"):
            return all(re.fullmatch(
                r'//.*|import "[^"]+"|type ProtectionRead (?:struct \{|projectionstore\.ProtectionRead)|}'
                r'|\s+\w+\s+[\w.]+\s+`gorm:"[^"]+"`', line,
            ) for line in lines.splitlines() if line)
        if not all(section == " import (" or section == " type ReadBoundary struct {" or re.match(
            r" func (?:NewReadBoundary|\(\w+ \*ReadBoundary\) \w+)\(", section,
        ) for section in sections):
            return False

        def exported_methods(sign: str) -> list[str]:
            return sorted(re.findall(
                rf"(?m)^{sign}(func \(\w+ \*ReadBoundary\) [A-Z]\w*\([^\n{{]*\{{)", patch,
            ))

        return not re.search(
            r"(?m)^(?!//|}|func \(\w+ \*ReadBoundary\) \w+\([^\n{]*\{)\S|\bapi\.", lines,
        ) and exported_methods("-") == exported_methods(r"\+")
    if replay:
        # Offset replay is internal. Keep declarations, diagnostics and
        # changes outside the worker loop visible to the frontend.
        return all(section == " import (" or re.match(r" func \(\w+ \*DataSessionRunner\) Run\(", section)
                   for section in sections) and not re.search(
            r"(?m)^\S|\bapi\.|[Dd]iagnostic|[Pp]rogress|[Hh]ealth|ProtectionGate|RequireSourceConfig|"
            r"TenantID|CheckCDCSource|WithCDCTargetWrite|[Aa]pproved|^\s*[A-Z]\w*:\s", lines,
        )
    if supervisor:
        # Manager wires Run in cmd/app. Only its private claim loop may
        # change signature; retain interface, dispatch and recovery checks.
        return all(re.match(r" func \(\w+ \*BoundedExecutionSupervisor\) (?:Run|claimAvailable)\(", section)
                   for section in sections) and not re.search(
            r"(?m)^(?!func \(\w+ \*BoundedExecutionSupervisor\) claimAvailable\()\S|\bapi\.", lines,
        )
    if runtime:
        # Scheduler and supervisor lifecycle methods are exported for main,
        # not HTTP handlers. Reject new types, unrelated exports and API wiring.
        return not re.search(
            r"(?m)^(?!(?://|}|func (?:newRuntimeLifecycle|\(\w+ \*(?:ExecutionSupervisor|Scheduler)\) "
            r"(?:Run|Stop|Wait))\())\S|\bapi\.", lines,
        )
    # The supervisor calls Advance directly. Only the lifetime of its context
    # is private here; keep changes to dispatch and stored results visible.
    if path == "orchestrator/backend/internal/service/execution_advance.go" and all(
        re.match(r" func \(\w+ \*Executor\) Advance\(", section) for section in sections
    ):
        return all(re.fullmatch(
            r"\s+(?://.*|ctx, \w+ := context\.With(?:Deadline|Timeout)\(ctx, \*?[\w.]+\)|defer cancel\(\))",
            line,
        ) for line in lines.splitlines())
    # A new queue probe before ClaimNext is attributed to the preceding
    # import block by git. Only accept a single, wholly added private method.
    if (path == "orchestrator/backend/internal/service/execution_ownership.go"
            and len(sections) == 1 and not re.search(r"(?m)^-(?!-- )", patch)
            and re.fullmatch(
                r"(?://[^\n]*\n)*func \(\w+ \*ExecutionService\) [a-z]\w*\(ctx context\.Context\) "
                r"\((?:\w+, )*\w+ bool, \w+ error\) \{\n(?:\t[^\n]*\n)+\}\n?", lines,
            )):
        return True
    # A repository method can acquire a context without changing its inputs
    # or result type. Require the same signature on both sides otherwise.
    if path == "orchestrator/backend/internal/repository/repository.go":
        declarations = [line for line in patch.splitlines() if line.startswith(("-func ", "+func "))]
        if (len(declarations) == 2 and declarations[0].startswith("-func (")
                and declarations[1].startswith("+func (")
                and "Internal(ctx context.Context, " in declarations[1]
                and declarations[0][1:] == declarations[1][1:].replace("(ctx context.Context, ", "(", 1)):
            return not any(line and not line[0].isspace() and not line.startswith("func ")
                           for line in lines.splitlines())
    function = r" func (?:\([^)]*\) )?" + ("[a-z]" if match[1] == "service" else "[a-zA-Z]")
    if any(section != " import (" and not re.match(function, section) for section in sections):
        return False
    return not re.search(r"(?m)^\S", lines)


def system_iam_vocabulary_changed(repository: Path, base: str, head: str, path: str) -> bool:
    scopes = []
    for revision in (base, head):
        try:
            messages = json.loads(
                subprocess.check_output(["git", "show", f"{revision}:{path}"], cwd=repository,
                                        stderr=subprocess.PIPE),
                object_pairs_hook=unique_json_object,
            )
            roles = messages["system"]["iam"]["roles"]
            scopes.append((roles["actions"], roles["resources"]))
        except (ValueError, KeyError, TypeError, subprocess.CalledProcessError):
            return True
    return scopes[0] != scopes[1]


def frontend_and_evidence_paths(repository: Path, base: str, head: str, files: list[str]) -> set[str]:
    paths = {PLAYWRIGHT_INSTALLER, "scripts/ci/check-frontend-ci-registration.py",
             "scripts/ci/check-frontend-ci-registration_test.py",
             "scripts/ci/select-module-gate_test.py"}.intersection(files)
    if MODULE_SELECTOR in files and scoped_selector_unchanged(
        repository, base, head, MODULE_SELECTOR, consumer="without-pr-evidence",
    ):
        paths.add(MODULE_SELECTOR)
    return paths


def select_owner_go_runners(repository: Path, environment: dict[str, str]) -> None:
    changed_gate = load_changed_gate(repository)
    event = required_environment(environment, "ADDP_CI_EVENT")
    head = required_environment(environment, "ADDP_CI_HEAD")
    base = (environment.get("ADDP_CI_SCHEDULE_BASE") if event == "schedule"
            else changed_gate.ci_change_base(repository, environment))
    original = changed_gate.changed_files_between(repository, base, head) if base else []
    files = changed_gate.module_paths_between(repository, base, head, original=original) if base else []
    go_roots = set()
    if files:
        base = merge_base(repository, base, head)
        for revision in (base, head):
            go_roots.update(path.removesuffix("go.mod") for path in changed_gate.git_paths(
                repository, ["ls-tree", "-r", "-z", "--name-only", revision],
            ) if re.fullmatch(r"[^/]+/(?:[^/]+/)?go\.mod", path))
    shared = {path for path in files if path in {"Makefile", ".node-version", "go.work", "go.work.sum"}
              or (path.startswith("common/") and suite_input(path, set()))
              or path.startswith((".github/", "scripts/ci/", "scripts/test/module-gate",
                                  "scripts/test/changed-gate.py"))}
    shared.difference_update(changed_gate.COMMON_GUIDES)
    shared.difference_update(changed_gate.BUILD_REGISTRATION_TESTS)
    # Only Connect uses the shell selector in this step. Its own paths
    # still include the script, independently of the three Go suites.
    shared.discard("scripts/ci/select-gate-by-paths.sh")
    # test-quality-online-runner owns this test. Keep the original paths
    # for explicit fixtures, Online registration and the frontend selector.
    shared.discard("scripts/ci/check-quality-online-ci-registration_test.py")
    # Image plans and build registration are checked by platform preflight.
    shared.difference_update({"scripts/ci/check-build-registration.py", "scripts/ci/select-image-services.py"})
    if "Makefile" in shared:
        changes = changed_gate.scoped_make_changes(repository, base, head)
        # GO_ONLY enters test-module after check-node-runtime. Retain shared
        # settings and unknown recipes, even alongside an image selector edit.
        if changes and not changed_gate.make_targets_read_changes(
            repository, ("test-module", "check-node-runtime"), changes,
        ):
            shared.remove("Makefile")
    shared.difference_update(path for path in changed_gate.REGISTRATION_ONLY_FILES if path.startswith("scripts/ci/"))
    if CHANGE_SELECTOR in shared and (
        frontend_change_selector_unchanged(repository, base, head)
        or scoped_selector_unchanged(repository, base, head, CHANGE_SELECTOR, consumer="owner-go")
    ):
        shared.remove(CHANGE_SELECTOR)
    shared.difference_update(RELEASE_REGISTRATION)
    shared.difference_update(frontend_and_evidence_paths(repository, base, head, files))
    unchanged = unchanged_platform_jobs(repository, base, head) if PLATFORM_WORKFLOW in shared else set()
    iam_inputs = {path for path in SYSTEM_IAM_CATALOGS.intersection(files)
                  if system_iam_vocabulary_changed(repository, base, head, path)}
    with Path(required_environment(environment, "GITHUB_OUTPUT")).open("a", encoding="utf-8") as output:
        inputs = [path for path in files if not (path.startswith("docs/") and path.endswith(".md"))]
        internal = bool(inputs) and all(
            path in changed_gate.COMMON_GUIDES or path in changed_gate.BUILD_REGISTRATION_TESTS
            or path in {"monolith/Dockerfile.prebuilt", "monolith/deployment.py", "monolith/addp"}
            or path in {"scripts/prod/k3s-lima-watch.py", "scripts/prod/k3s-release.md",
                        "scripts/test/k3s-lima-watch_test.py"}
            or (path.endswith(".go") and path.startswith(changed_gate.FRONTEND_PRIVATE_STORAGE_INPUTS))
            or private_backend_go(repository, base, head, path)
            for path in inputs
        )
        skip_registration = internal or changed_gate.documentation_only(files) or changed_gate.book_only(files)
        if not skip_registration and environment.get("ADDP_CI_FORCE", "false").lower() != "true":
            # A Python implementation or test can also be a frontend fixture.
            # Require ordinary edits and check both revisions before skipping registration.
            raster_compute = bool(original) and set(original) <= {
                "engines/geopython-workflow/operators/raster_compute.py",
                "engines/geopython-workflow/test_raster_compute.py",
            } and not subprocess.check_output(
                ["git", "diff", "--summary", "--no-renames", base, head], cwd=repository,
            )
            if raster_compute or changed_gate.raster_fixture_only(repository, base, head, original):
                skip_registration = all(
                    frontend_literal_consumers(repository, revision, [Path(path).stem for path in original]) == set()
                    for revision in (base, head)
                )
            else:
                skip_registration = (changed_gate.redis_browser_only(repository, base, head, original)
                                     or bool(base) and changed_gate.oceanbase_runner_only(repository, original, base, head))
        if not skip_registration:
            skip_registration = changed_gate.selector_checks_only(repository, base, head, files)
        print(f"frontend_scope={'backend-only' if skip_registration else 'standard'}", file=output)
        print(f"Frontend registration: {'skipped (no frontend inputs)' if skip_registration else 'selected'}")
        for owner, fixtures in OWNER_GO_FIXTURES.items():
            roots = tuple(root for root in go_roots if root.startswith(owner + "/"))
            matches = shared | fixtures.intersection(files) | {path for path in files if path.startswith(roots)}
            if f"{owner}-go-ci-runner" in unchanged:
                matches.discard(PLATFORM_WORKFLOW)
            if owner == "system":
                matches.update(iam_inputs)
            selected = not base or bool(matches)
            reason = ", ".join(sorted(matches)) if matches else ("full run" if selected else "no consumed input changed")
            if (selected and event == "push" and environment.get("GITHUB_REF") == "refs/heads/main"
                    and base and base == environment.get("ADDP_CI_BEFORE")
                    and (source := environment.get(f"ADDP_CI_PR_{owner}_go"))):
                selected = False
                reason = f"reused successful same-tree PR job {source}"
                if summary := environment.get("GITHUB_STEP_SUMMARY"):
                    with Path(summary).open("a") as stream:
                        print(f"- {owner} Go T1: {reason}", file=stream)
            print(f"{owner} Go CI runner {'selected' if selected else 'skipped'}: {reason}.")
            print(f"{owner}={str(selected).lower()}", file=output)


@lru_cache(maxsize=32)
def added_connection_labels(repository: Path, base: str, head: str) -> frozenset[str]:
    label_sets = []
    for path in sorted(SHARED_FRONTEND_CATALOGS):
        try:
            before, after = (
                json.loads(
                    subprocess.check_output(["git", "show", f"{revision}:{path}"], cwd=repository, stderr=subprocess.PIPE),
                    object_pairs_hook=unique_json_object,
                )
                for revision in (base, head)
            )
        except (ValueError, subprocess.CalledProcessError):
            return frozenset()
        if not isinstance(before, dict) or not isinstance(after, dict):
            return frozenset()
        old_labels = before.pop("storageEngine", None)
        new_labels = after.pop("storageEngine", None)
        if json.dumps(before, sort_keys=True) != json.dumps(after, sort_keys=True):
            return frozenset()
        if not isinstance(old_labels, dict) or not isinstance(new_labels, dict):
            return frozenset()
        retained_labels = {key: new_labels[key] for key in old_labels.keys() & new_labels.keys()}
        if json.dumps(old_labels, sort_keys=True) != json.dumps(retained_labels, sort_keys=True):
            return frozenset()
        added = new_labels.keys() - old_labels.keys()
        if not added or any(
            not re.fullmatch(ENGINE_FIELD_LABEL, f"storageEngine.{key}")
            or not isinstance(new_labels[key], str)
            or not new_labels[key].strip()
            or any(char in new_labels[key] for char in "{}@")
            for key in added
        ):
            return frozenset()
        label_sets.append(frozenset(f"storageEngine.{key}" for key in added))
    if label_sets[0] != label_sets[1]:
        return frozenset()
    labels = label_sets[0]
    declarations = subprocess.run(
        ["git", "grep", "-h", "-o", "-E", r'LabelKey:[[:space:]]*"'+ENGINE_FIELD_LABEL+'"',
         head, "--", "common/engine/plugins/", ":(exclude)*_test.go"],
        cwd=repository, capture_output=True, text=True,
    )
    if declarations.returncode != 0 or not labels <= set(re.findall(ENGINE_FIELD_LABEL, declarations.stdout)):
        return frozenset()
    return labels


@lru_cache(maxsize=32)
def frontend_label_consumers(repository: Path, head: str, labels: frozenset[str]) -> frozenset[str]:
    # System renders the API connection descriptor. Agent loads the shared
    # catalog while mounting the real module login adapters.
    consumers = frontend_literal_consumers(repository, head, sorted(labels))
    return frozenset() if consumers is None else frozenset({"system", "agent"} | consumers)


def frontend_literal_consumers(
    repository: Path, head: str, literals: list[str], *, exclude: tuple[str, ...] = (),
) -> set[str] | None:
    patterns = [argument for literal in literals for argument in ("-e", literal)]
    paths = ["*/frontend/**", "common-frontend/", *(f":(exclude){path}" for path in exclude)]
    references = subprocess.run(
        ["git", "grep", "-l", "-z", "-F", *patterns, head, "--", *paths],
        cwd=repository, capture_output=True, text=True,
    )
    if references.returncode not in (0, 1):
        return None
    consumers = set()
    for reference in references.stdout.split("\0"):
        if not reference:
            continue
        owner = reference.split(":", 1)[1].split("/", 1)[0]
        if owner == "common-frontend":
            return None
        consumers.add(owner)
    return consumers


def registration_frontend_inputs(repository: Path, base: str, head: str, files: list[str]) -> list[str]:
    shared = tuple(sorted(path for path in files if path.startswith("common-frontend/")))
    if not shared:
        return files
    if not re.fullmatch(r"[0-9a-f]{40}", head):
        head = subprocess.check_output(["git", "rev-parse", "--verify", "--end-of-options", f"{head}^{{commit}}"],
                                       cwd=repository, text=True).strip()
    owners = registration_consumers(repository, merge_base(repository, base, head), head, shared)
    if owners is None:
        return files
    return [path for path in files if path not in shared] + [f"{owner}/frontend/" for owner in sorted(owners)]


@lru_cache(maxsize=32)
def registration_consumers(
    repository: Path, base: str, head: str, shared: tuple[str, ...],
) -> frozenset[str] | None:
    """Recognize additive registrations only. Unknown shared readers retain the full matrix."""
    root = "common-frontend/basic/"
    ports = root + "src/utils/moduleFrontend.mjs"
    origin = root + "src/utils/consoleOrigin.js"
    changes = set(shared)
    tests = {path for path in changes if re.fullmatch(
        r"common-frontend/(basic|chart|map|graph)/tests/[A-Za-z0-9_-]+\.test\.mjs", path)}
    if tests and changes != tests and not tests <= {
        root + "tests/moduleFrontend.test.mjs", root + "tests/taskOwnerUrl.test.mjs", root + "tests/rolePresentation.test.mjs",
    }:
        return None
    if changes - tests - {ports, origin, SHARED_ROUTE_ACCESS} - SHARED_FRONTEND_CATALOGS:
        return None
    raw = subprocess.check_output(
        ["git", "diff", "--raw", "-z", "--no-renames", base, head, "--", *shared], cwd=repository, text=True,
    ).split("\0")[:-1]
    if set(raw[1::2]) != changes or not all(row.startswith(":100644 100644 ") for row in raw[::2]):
        return None

    def source(rev: str, path: str) -> str:
        return subprocess.check_output(["git", "show", f"{rev}:{path}"], cwd=repository,
                                       stderr=subprocess.PIPE, text=True)

    owners = set()
    markers = [Path(path).stem for path in tests]
    known = ["common-frontend/docs/", "common-frontend/README.md", "common-frontend/CLAUDE.md",
             root + "composables/AUTH_USAGE_GUIDE.md", root + "tests/moduleFrontend.test.mjs",
             root + "tests/taskOwnerUrl.test.mjs", root + "tests/rolePresentation.test.mjs", *tests]
    if SHARED_ROUTE_ACCESS in changes:
        route = added_authorization_route_consumers(repository, base, head)
        if not route:
            return None
        owners.update(route)
    if changes & {ports, origin}:
        if not {ports, origin} <= changes:
            return None
        old, new = (source(rev, ports) for rev in (base, head))
        table = re.search(r"(?m)^const frontendPorts = \{\n((?:  [a-z0-9_:, ]+\n)+)\}$", old)
        if not table or not re.fullmatch(r"\s*[a-z][a-z0-9_]*: \d+(?:,\s+[a-z][a-z0-9_]*: \d+)*\n", table[1]):
            return None
        pairs = re.findall(r"([a-z][a-z0-9_]*): (\d+)", table[1])
        port = 5173 + len(pairs)
        if [int(n) for _, n in pairs] != list(range(5173, port)) or len(dict(pairs)) != len(pairs):
            return None
        end = table.end(1) - 1
        addition = re.fullmatch(re.escape(old[:end]) + rf", ([a-z][a-z0-9_]*): {port}" + re.escape(old[end:]), new)
        if not addition or addition[1] in dict(pairs):
            return None
        owner = addition[1]
        before, after = (source(rev, origin) for rev in (base, head))
        bound = f"numericPort <= {port - 1}"
        if before.count(bound) != 1 or after != before.replace(bound, f"numericPort <= {port}"):
            return None
        try:
            vite = source(head, f"{owner}/frontend/vite.config.js")
        except subprocess.CalledProcessError:
            return None
        if f"withModuleFrontend('{owner}'," not in vite or f"process.env.{owner.upper()}_FE_PORT || {port})" not in vite:
            return None
        owners.update({"console", owner})
        markers.extend([str(port), "createModuleFrontendProxies", "resolveConsoleOrigin"])
        known.extend([ports, origin, root + "src/utils/taskOwnerUrl.js", root + "src/composables/useUnsavedChangesGuard.js"])
    if changes & SHARED_FRONTEND_CATALOGS:
        if not SHARED_FRONTEND_CATALOGS <= changes:
            return None
        roles = set()
        try:
            for path in SHARED_FRONTEND_CATALOGS:
                old, new = (json.loads(source(rev, path), object_pairs_hook=unique_json_object)
                            for rev in (base, head))
                platform = new["roles"]["platform"]
                key, = platform.keys() - old["roles"]["platform"].keys()
                text = platform.pop(key)
                if (not re.fullmatch(r"[a-z][a-z0-9_]*_runtime", key) or not isinstance(text, dict)
                        or text.keys() != {"name", "description"}
                        or not all(isinstance(v, str) and v.strip() and not re.search(r"[{}@|]", v) for v in text.values())
                        or json.dumps(old, sort_keys=True) != json.dumps(new, sort_keys=True)):
                    return None
                roles.add(key)
            key, = roles
            manifest = source(head, "system/authorization/builtin_roles.yaml")
        except (ValueError, KeyError, TypeError, AttributeError, subprocess.CalledProcessError):
            return None
        if (f"  - key: platform.{key}\n    role_type: platform_builtin\n"
                f"    name_i18n_key: roles.platform.{key}.name\n"
                f"    description_i18n_key: roles.platform.{key}.description\n") not in manifest:
            return None
        owners.update({"console", "system"})
        markers.extend([key, "rolePresentation", "resolveRoleName", "resolveRoleDescription", "role_key",
                        "name_i18n_key", "description_i18n_key", "roles.${", "roles.platform"])
        known.extend([*SHARED_FRONTEND_CATALOGS, root + "src/index.js", root + "src/utils/rolePresentation.mjs"])
    if markers:
        for rev in (base, head):
            readers = frontend_literal_consumers(repository, rev, markers, exclude=tuple(known))
            if readers is None:
                return None
            owners.update(readers)
    return frozenset(owners)


def diagnostic_frontend_inputs(repository: Path, base: str, head: str, files: list[str]) -> list[str]:
    """Narrow only paired plain-text changes to existing execution diagnostics."""
    shared = {path for path in files if path.startswith("common-frontend/")}
    test = "common-frontend/basic/tests/executionFailure.test.mjs"
    if shared - SHARED_FRONTEND_CATALOGS - {test}:
        return files
    owners = diagnostic_consumers(repository, merge_base(repository, base, head), head, test in shared)
    if not owners:
        return files
    return [path for path in files if path not in shared] + [f"{owner}/frontend/" for owner in sorted(owners)]


@lru_cache(maxsize=32)
def diagnostic_consumers(repository: Path, base: str, head: str, includes_test: bool) -> frozenset[str]:
    test = "common-frontend/basic/tests/executionFailure.test.mjs"
    paths = sorted(SHARED_FRONTEND_CATALOGS) + ([test] if includes_test else [])
    # Reject additions, removals and type/mode changes, including symlinks.
    raw = subprocess.check_output(
        ["git", "diff", "--raw", "-z", "--no-renames", base, head, "--", *paths],
        cwd=repository, text=True,
    ).split("\0")[:-1]
    if set(raw[1::2]) != set(paths) or not all(row.startswith(":100644 100644 ") for row in raw[::2]):
        return frozenset()
    edits = set()
    for path in sorted(SHARED_FRONTEND_CATALOGS):
        try:
            before, after = (
                json.loads(subprocess.check_output(
                    ["git", "show", f"{revision}:{path}"], cwd=repository, stderr=subprocess.PIPE,
                ), object_pairs_hook=unique_json_object)
                for revision in (base, head)
            )
            changed = set()
            for group in ("reasons", "actions"):
                old = before["common"]["executionFailure"][group]
                new = after["common"]["executionFailure"][group]
                if not isinstance(old, dict) or not isinstance(new, dict) or old.keys() != new.keys():
                    return frozenset()
                for key, value in old.items():
                    if not isinstance(value, str) or not isinstance(new[key], str):
                        return frozenset()
                    if value != new[key]:
                        if (not re.fullmatch(r"[a-z][a-z0-9_]*", key) or not new[key].strip()
                                or any(char in value + new[key] for char in "{}@|%")):
                            return frozenset()
                        changed.add((group, key))
                        new[key] = value
            if not changed or json.dumps(before, sort_keys=True) != json.dumps(after, sort_keys=True):
                return frozenset()
            edits.add(frozenset(changed))
        except (ValueError, KeyError, TypeError, subprocess.CalledProcessError):
            return frozenset()
    if len(edits) != 1:
        return frozenset()
    # Include direct catalog fixtures and the components wrapping the
    # diagnostic presenter. Unknown shared wrappers invalidate the shortcut.
    markers = [
        "executionFailure", "ExecutionFailure", "execution-failure", "ExecutionResultPage", "execution-result-page",
        "ExecutionSteps", "execution-steps", "ProductionHealth", "production-health", "ProductionImpact",
        "production-impact", "common-frontend/basic/src/i18n/", "failureReasons",
        *sorted({key for _, key in edits.pop()}),
    ]
    known = ("common-frontend/basic/src/index.js", "common-frontend/basic/src/utils/executionFailure.mjs",
             "common-frontend/basic/src/components/ExecutionFailure.vue",
             "common-frontend/basic/src/components/ExecutionResultPage.vue",
             "common-frontend/basic/src/components/ExecutionSteps.vue",
             "common-frontend/basic/src/components/ProductionHealth.vue",
             "common-frontend/basic/src/components/ProductionImpact.vue",
             "common-frontend/basic/tests/", "common-frontend/docs/", *SHARED_FRONTEND_CATALOGS)
    owners = set()
    for revision in (base, head):
        refs = frontend_literal_consumers(repository, revision, markers, exclude=known)
        if not refs:
            return frozenset()
        owners.update(refs)
    return frozenset(owners | {"console"})


def console_frontend_inputs(repository: Path, base: str, head: str, files: list[str]) -> list[str]:
    """Console mounts owner pages and imports fixtures, not standalone browser tests."""
    specs = {path for path in files if re.fullmatch(
        r"(?:system/frontend/e2e/[\w-]+\.e2e\.js|(?:manager|develop)/frontend/e2e/[\w-]+\.spec\.m?js)", path
    )}
    if not specs:
        return files
    names = sorted({Path(path).stem for path in specs})
    ancestor = merge_base(repository, base, head)
    # A support file can also be loaded by Online, Console or a platform
    # script. Only omit it together with all its local Playwright callers.
    helpers = set(files) - specs
    helper = next(iter(helpers)) if len(helpers) == 1 else ""
    if (re.fullmatch(r"manager/frontend/e2e/[\w-]+-support\.js", helper)
            and all(path.startswith("manager/frontend/e2e/") for path in specs)):
        changes = subprocess.check_output(
            ["git", "diff", "--raw", "-z", "--no-renames", ancestor, head, "--", *files],
            cwd=repository, text=True,
        ).split("\0")[:-1]
        if set(changes[1::2]) != set(files) or not all(
            row.startswith((":000000 100644 ", ":100644 100644 ")) for row in changes[::2]
        ):
            return files
        for revision in (ancestor, head):
            refs = subprocess.run(
                ["git", "grep", "-l", "-z", "-F", "-e", Path(helper).stem, revision, "--"],
                cwd=repository, capture_output=True, text=True,
            )
            callers = {ref.partition(":")[2] for ref in refs.stdout.split("\0") if ref}
            if refs.returncode not in (0, 1) or not callers <= specs or (revision == head and not callers):
                return files
            external = subprocess.run(
                ["git", "grep", "-q", "-F", *(arg for name in names for arg in ("-e", name)), revision, "--"],
                cwd=repository,
            )
            if external.returncode != 1:
                return files
        return []
    for revision in (ancestor, head):
        if frontend_literal_consumers(repository, revision, names) != set():
            return files
    return [path for path in files if path not in specs]


@lru_cache(maxsize=32)
def resource_tree_consumers(repository: Path, base: str, head: str) -> frozenset[str]:
    markers = [
        "ResourceTreePicker", "resource-tree-picker", "ResourceTreeSelect", "resource-tree-select",
        "ExecutionParameterForm", "execution-parameter-form",
    ]
    known_shared_references = (
        RESOURCE_TREE_SOURCE,
        "common-frontend/basic/src/components/ResourceTreeSelect.vue",
        "common-frontend/basic/src/components/ExecutionParameterForm.vue",
        "common-frontend/basic/src/index.js",
        "common-frontend/basic/src/types/resourceLocator.js",
        "common-frontend/basic/src/utils/engineCatalogTree.mjs",
        "common-frontend/basic/tests/",
        "common-frontend/docs/",
    )
    consumers = set()
    for revision in (base, head):
        references = frontend_literal_consumers(repository, revision, markers, exclude=known_shared_references)
        if references is None:
            return frozenset()
        consumers.update(references)
    # Console's iframe tests mount module pages using the shared picker.
    return frozenset(consumers | {"console"}) if consumers else frozenset()


@lru_cache(maxsize=32)
def added_authorization_route_consumers(repository: Path, base: str, head: str) -> frozenset[str]:
    snapshots = []
    for revision in (base, head):
        source = subprocess.run(
            ["git", "show", f"{revision}:{SHARED_ROUTE_ACCESS}"],
            cwd=repository, capture_output=True, text=True,
        )
        if source.returncode:
            return frozenset()
        snapshots.append(source.stdout)
    before, after = snapshots
    old, new = before.splitlines(keepends=True), after.splitlines(keepends=True)
    if len(new) != len(old) + 1:
        return frozenset()
    index = next((i for i, (left, right) in enumerate(zip(old, new)) if left != right), len(old))
    if new[:index] + new[index + 1:] != old:
        return frozenset()
    table = re.search(r"(?ms)^export const CONSOLE_ROUTE_ACCESS = \{\n.*?^\}", after)
    offset = sum(map(len, new[:index]))
    rule = re.fullmatch(rf"  '(/([a-z0-9-]+)/([a-z0-9-]+))': \[{ROUTE_RULE}(?:, {ROUTE_RULE})*\],\n", new[index])
    if not rule and "const anyOf = (context, ...permissions) => ({ context, permissions })" in before.splitlines():
        rule = re.fullmatch(
            r"  '(/([a-z0-9-]+)/([a-z0-9-]+))': \[anyOf\('(?:tenant|platform)'(?:, '\2\.[a-z0-9_.-]+'){2,}\)\],\n",
            new[index],
        )
    if not table or not table.start() < offset < table.end() or not rule:
        return frozenset()
    route, owner, leaf = rule.groups()
    if re.search(rf"['\"]{re.escape(route)}(?:/|['\"])", before):
        return frozenset()
    declaration = subprocess.run(
        ["git", "grep", "-q", "-E", rf"^[[:blank:]]*([{{][[:blank:]]*)?path:[[:blank:]]*['\"]/?{leaf}['\"]", head,
         "--", f"{owner}/frontend/src/router/"],
        cwd=repository, capture_output=True,
    )
    if declaration.returncode != 0:
        return frozenset()
    consumers = frontend_literal_consumers(repository, head, [route], exclude=(SHARED_ROUTE_ACCESS,))
    return frozenset() if consumers is None else frozenset({"console", owner} | consumers)


@lru_cache(maxsize=32)
def engine_approval_consumers(repository: Path, base: str, head: str) -> frozenset[str]:
    names = set()
    for revision in (base, head):
        snapshot = subprocess.run(
            ["git", "show", f"{revision}:{ENGINE_APPROVAL_SOURCE}"], cwd=repository,
            capture_output=True, text=True,
        )
        if snapshot.returncode:
            return frozenset()
        declarations = re.findall(r"(?m)^[ \t]*export\b[^\n]*", snapshot.stdout)
        for declaration in declarations:
            function = re.match(r"export (?:async )?function ([\w$]+)\(", declaration.lstrip())
            if function is None:
                return frozenset()
            names.add(function[1])
    if not names:
        return frozenset()
    consumers = set()
    for revision in (base, head):
        references = frontend_literal_consumers(repository, revision, sorted(names), exclude=(
            ENGINE_APPROVAL_SOURCE, "common-frontend/basic/tests/", "common-frontend/docs/",
        ))
        if references is None:
            return frozenset()
        consumers.update(references)
    return frozenset(consumers)


def selection_range(changed_gate, repository: Path, environment: dict[str, str]) -> tuple[str | None, str]:
    """Return base and head, or no base and the reason to run everything."""
    if environment.get("ADDP_CI_FORCE", "false").lower() == "true":
        return None, "forced by caller"
    event = required_environment(environment, "ADDP_CI_EVENT")
    if event == "workflow_dispatch" or (event == "schedule" and not environment.get("ADDP_CI_SCHEDULE_BASE")):
        return None, f"{event} event"

    head = required_environment(environment, "ADDP_CI_HEAD")
    if event == "pull_request":
        try:
            base = changed_gate.pull_request_base(repository, head, environment)
        except changed_gate.MODULE_GATE.ModuleGateError as error:
            raise SelectionError(str(error)) from error
    elif event == "push" and environment.get("GITHUB_REF") == "refs/heads/main" and environment.get("ADDP_CI_MAIN_BASE"):
        base = changed_gate.ci_change_base(repository, environment)
        if not base:
            return None, "no reliable main push base"
    else:
        base = push_or_parent_base(repository, event, head, environment)
    if base is None:
        return None, "no parent revision is available"
    return base, head


# go test compiles tests in the named packages, not in their dependencies.
EXECUTION_TEST_PACKAGES = {
    "common-rustfs": {
        "common/infra/objectstore/s3", "common/infra/objectstore/bootstrap", "common/exportartifact",
        "common/engine/plugins/rustfs", "standard/backend/internal/service", "system/backend/internal/service",
        "meta/backend/internal/service", "manager/backend/internal/preview", "manager/backend/internal/api",
        "transfer/backend/internal/planner",
    },
    "common-tidb": {
        "common/engine/plugins/tidb", "model/backend/internal/service", "service/backend/internal/service",
        "meta/backend/internal/scanadapter", "transfer/backend/internal/executor",
    },
    "manager-mongodb-security": {
        "common/engine/plugins/mongodb", "manager/backend/internal/api",
        "transfer/backend/internal/protection", "transfer/backend/internal/service",
    },
}
MYSQL_TEST_PACKAGES = {
    "platform-execution": {
        "common/schema", "common/execution", "manager/backend/internal/repository",
        "manager/backend/internal/service", "security/backend/internal/repository", "security/backend/internal/service",
    },
    "platform-common-install": {"system/backend/internal/repository"},
    "platform-inference-install": {"inference/backend/internal/repository"},
    "platform-system-install": {
        "common/infra/bootstrap", "gateway/internal/router", "system/backend/internal/api",
        "system/backend/internal/iam", "system/backend/internal/iam/oauth", "system/backend/internal/infraconfig",
        "system/backend/internal/migration", "system/backend/internal/repository", "system/backend/internal/service",
    },
    "platform-system-iam-foundation": {"system/backend/internal/migration", "system/backend/internal/service"},
    "platform-system-registry": {"system/backend/internal/repository"},
    "platform-system-request": {"system/backend/internal/engineaccess"},
    "platform-source-grant-boundary": {"system/backend/internal/engineaccess"},
    "platform-meta-scan": {
        "common/infra/bootstrap", "meta/backend/internal/service", "meta/backend/internal/scanruntime",
        "system/backend/internal/service",
    },
    "platform-projection-store": {"common/dataprotection/projectionstore"},
    "platform-cleanup-results": {"common/cleanup"},
    "platform-manager-storage": {"manager/backend/internal/repository", "manager/backend/internal/service"},
    "platform-export-store": {"common/exportartifact"},
    "platform-database": {"common/infra/database/mysql", "common/domainreference", "common/schema",
                          "gateway/internal/middleware"},
    "data-protection": {
        "common/engine/plugins/mysql", "manager/backend/internal/api", "manager/backend/internal/protection",
        "develop/backend/internal/protection", "service/backend/internal/protection", "service/backend/internal/service",
        "transfer/backend/internal/protection", "transfer/backend/internal/executor", "transfer/backend/internal/service",
    },
    "model-mysql": {"model/backend/internal/service"},
}


def suite_input(path: str, test_packages: set[str]) -> bool:
    if path.endswith("_test.go"):
        return path.rpartition("/")[0] in test_packages
    # Standalone commands are not imported by the backend packages.
    return not path.startswith(("common/cmd/runtime-log/", "common/authorization/cmd/manifest/"))


def select_mysql_cases(repository: Path, environment: dict[str, str]) -> list[str]:
    gate = "common-mysql-data-protection"
    inputs = {case: registered_t2_inputs(repository, "common", gate, case) for case in MYSQL_TEST_PACKAGES}
    changed_gate = load_changed_gate(repository)
    base, head = selection_range(changed_gate, repository, environment)
    if not base:
        return list(inputs)
    def uncovered(cases: list[str]) -> list[str]:
        if (cases and environment.get("ADDP_CI_EVENT") == "push" and environment.get("GITHUB_REF") == "refs/heads/main"
                and environment.get("ADDP_CI_BEFORE") == base and environment.get("ADDP_CI_FORCE") != "true"
                and environment.get("ADDP_CI_PR_mysql_cases") == ",".join(cases)
                and (url := environment.get("ADDP_CI_PR_common_mysql_data_protection"))):
            message = f"MySQL {','.join(cases)}: reused successful same-tree PR job {url}"
            print(message)
            if summary := environment.get("GITHUB_STEP_SUMMARY"):
                with Path(summary).open("a") as stream:
                    print(f"- {message}", file=stream)
            return []
        return cases

    files = release_changed_paths(changed_gate, repository, base, head)
    if environment.get("ADDP_CI_EVENT") != "push" or environment.get("ADDP_CI_BEFORE") == base:
        files = [path for path in files if path not in AUDIT_RECEIVER_TESTS or any(
            path in declared for declared in inputs.values()
        )]
    if any(path.startswith(".github/actions/ci-gate-summary/") for path in files) or (
        RELEASE_WORKFLOW in files and not release_job_unchanged(
            workflow_snapshots(repository, base, head, RELEASE_WORKFLOW), gate, execution_inputs=True,
        )
    ):
        return uncovered(list(inputs))
    selected = set()
    # These standalone MySQL suites compile only Common, Gateway and
    # Inference. Other suites load builtins (including through test imports).
    plugin_inputs = {path for path in files if path in {
        "common/engine/plugins/starrocks/plugin.go", "common/engine/plugins/doris/plugin.go",
        "common/engine/plugins/shared/mysql_compatible_query_read_session.go",
        "common/engine/plugins/shared/mysql_compatible_query_read_set.go",
    }}
    if plugin_inputs and not (environment.get("ADDP_CI_EVENT") == "push"
                              and not environment.get("ADDP_CI_BEFORE", "").strip("0")):
        groups = {"platform-inference-install", "platform-projection-store",
                  "platform-cleanup-results", "platform-database"}
        roots = {"inference/backend/cmd/server"}.union(*(MYSQL_TEST_PACKAGES[k] for k in groups))
        # Union both revisions and all build tags. Follow production imports
        # transitively, but go test compiles test files only in the named roots.
        revisions = (merge_base(repository, base, head), head)
        refs = subprocess.run([
            "git", "grep", "-z", "-o", "-E", "github[.]com/addp/[[:alnum:]_./-]+",
            *revisions, "--", "common/*.go", "gateway/*.go", "inference/backend/*.go",
        ], cwd=repository, capture_output=True, text=True)
        if refs.returncode not in (0, 1):
            raise SelectionError("cannot determine MySQL plugin consumers")
        imports = {}
        observed = set()
        for row in refs.stdout.splitlines():
            filename, reference = row.split("\0")
            revision, _, path = filename.partition(":")
            owner = path.rpartition("/")[0]
            if path.endswith("_test.go") and owner not in roots:
                continue
            observed.add((revision, owner))
            dependency = reference.removeprefix("github.com/addp/")
            if dependency.startswith("inference/"):
                dependency = "inference/backend/" + dependency.removeprefix("inference/")
            imports.setdefault(owner, set()).add(dependency)
        pending = roots.copy()
        seen = set()
        while pending:
            package = pending.pop()
            if package.startswith("common/engine/plugins/") or not package.startswith(
                ("common/", "gateway/", "inference/backend/")
            ):
                break
            seen.add(package)
            pending.update(imports.get(package, set()) - seen)
        else:
            if all((rev, root) in observed for rev in revisions for root in roots):
                selected.update(inputs.keys() - groups)
                files = [path for path in files if path not in plugin_inputs]
    # Only these cases build projectionstore, directly or via Manager and
    # the protection owners. Do not discard any other path in a mixed change.
    projection = {path for path in files if not path.endswith("_test.go") and
                  re.fullmatch(r"common/dataprotection/projectionstore/[^/]+\.go", path)}
    if projection and not (environment.get("ADDP_CI_EVENT") == "push"
                           and not environment.get("ADDP_CI_BEFORE", "").strip("0")):
        # Check both trees in one scan. Include indirect imports through
        # conformance and owner modules. A new caller restores all common/ inputs.
        refs = subprocess.run([
            "git", "grep", "-l", "-z", "-E",
            r"github\.com/addp/(common/dataprotection/(projectionstore|conformance)|manager|develop|service|transfer|graph|monolith)",
            merge_base(repository, base, head), head, "--", "*.go",
            ":(exclude)manager/backend/", ":(exclude)develop/backend/", ":(exclude)service/backend/",
            ":(exclude)transfer/backend/", ":(exclude)graph/backend/", ":(exclude)monolith/cmd/server/",
        ], cwd=repository, capture_output=True, text=True)
        known = {
            "common/dataprotection/conformance/query_output.go",
            "common/engine/plugins/mysql/query_output_rewrite_integration_test.go",
            "common/engine/plugins/postgresql/query_output_rewrite_integration_test.go",
            "common/engine/plugins/falkordb/integration_test.go",
            "common/engine/plugins/neo4j/query_scope_integration_test.go",
            "system/backend/cmd/online-test-fixture/protection_readiness.go",
        }
        consumers = {hit.partition(":")[2] for hit in refs.stdout.split("\0") if hit}
        if refs.returncode == 0 and consumers and consumers <= known:
            selected.update({"platform-execution", "platform-manager-storage",
                             "platform-projection-store", "data-protection"})
            files = [path for path in files if path not in projection]
        elif refs.returncode not in (0, 1):
            raise SelectionError("cannot determine MySQL projectionstore consumers")
    if "Makefile" in files:
        changes = changed_gate.scoped_make_changes(repository, base, head)
        if not changes:
            return uncovered(list(inputs))
        if changed_gate.make_targets_read_changes(repository, (f"test-{gate}",), changes):
            selected.update(inputs.keys() - {"model-mysql"})
        if changed_gate.make_targets_read_changes(repository, ("test-model-mysql",), changes):
            selected.add("model-mysql")
    return uncovered([case for case, paths in inputs.items() if case in selected or any(
        suite_input(path, MYSQL_TEST_PACKAGES[case]) and changed_gate.MODULE_GATE.gate_input_covers(paths, path)
        for path in files
    )])


class FrontendMatrixInputs:
    """One matrix evaluation, never shared across revisions or CI events."""

    def __init__(self, repository: Path, environment: dict[str, str]):
        self.gate = load_changed_gate(repository)
        self.registry = self.gate.MODULE_GATE.ModuleRegistry(repository)
        self.base, self.head = selection_range(self.gate, repository, environment)
        self.original = self.gate.changed_files_between(repository, self.base, self.head) if self.base else []
        self.paths = self.gate.module_paths_between(
            repository, self.base, self.head, original=self.original,
        ) if self.base else []
        self.affected: dict[tuple[str, ...], list[str]] = {}

    def affected_modules(self, repository: Path, files: list[str]) -> list[str]:
        # A module-specific Make target can change the effective paths within one matrix.
        key = tuple(files)
        if key not in self.affected:
            self.affected[key] = self.gate.affected_modules(repository, files, frontend=True, registry=self.registry)
        return self.affected[key]


def frontend_make_base(repository: Path, base: str, head: str) -> str | None:
    """Return the original Makefile only for an isolated frontend wrapper change."""
    ancestor = merge_base(repository, base, head)
    mode_changes = subprocess.check_output(
        ["git", "diff", "--no-renames", "--summary", ancestor, head, "--", "Makefile"],
        cwd=repository, text=True,
    )
    if not mode_changes:
        before, after = (subprocess.check_output(
            ["git", "show", f"{rev}:Makefile"], cwd=repository, text=True,
        ) for rev in (ancestor, head))
        normalized = re.sub(
            r"(?m)(?<!\\\n)^(?:#[^\n$\\]*\n)?test-%-frontend: SHELL := "
            r"/bin/bash scripts/utils/node-runtime\.sh --frontend\n\n?",
            "", after,
        )
        normalized = re.sub(
            r"(?m)(^test-sql-pool-online-runner: check-node-runtime[^\n]*\n(?:\t[^\n]*\n)*?\t@)"
            r"bash scripts/utils/node-runtime\.sh --frontend -c "
            r"'(cd console/frontend && npm exec -- playwright test [a-zA-Z0-9_./= -]+ --list)'$",
            r"\1\2", normalized,
        )
        if normalized != after and normalized == before:
            return before
    return None


def select_module(
    repository: Path,
    module_name: str,
    environment: dict[str, str],
    *,
    t2_gate: str | None = None,
    frontend: bool = False,
    matrix: FrontendMatrixInputs | None = None,
    playwright: bool = True,
    isolated_plugin_inputs: bool = False,
    t2_inputs_only: bool = False,
    t2_execution_inputs: bool = False,
    t2_case: str | None = None,
    runtime_engine_messages: tuple[str, ...] | None = None,
) -> tuple[bool, str]:
    if matrix and (not frontend or t2_gate or environment.get("ADDP_CI_RELEASE_SELECTION") == "true"):
        raise SelectionError("matrix inputs require a standalone frontend selection")
    changed_gate = matrix.gate if matrix else load_changed_gate(repository)
    snapshot = read_release_inputs(repository, environment)
    registry = matrix.registry if matrix else None
    if snapshot:
        registered = snapshot["modules"]
    else:
        registry = registry or changed_gate.MODULE_GATE.ModuleRegistry(repository)
        registered = registry.modules
    if module_name not in registered:
        raise SelectionError(f"unknown module {module_name!r}")
    inputs = registered_t2_inputs(repository, module_name, t2_gate, t2_case) if t2_gate else ()
    if (isolated_plugin_inputs or t2_inputs_only or t2_execution_inputs or t2_case or runtime_engine_messages is not None) and not inputs:
        raise SelectionError("scoped T2 selection requires a registered T2 gate")

    if snapshot:
        base, head = snapshot["base"], environment["ADDP_CI_HEAD"]
    else:
        base, head = (matrix.base, matrix.head) if matrix else selection_range(changed_gate, repository, environment)
    if not base:
        return True, head
    release_selection = environment.get("ADDP_CI_RELEASE_SELECTION") == "true"
    backend_selection = release_selection or environment.get("ADDP_CI_BACKEND_SELECTION") == "true"
    if release_selection and changed_gate.oceanbase_cluster_gate_only(
        repository, changed_gate.changed_files_between(repository, base, head), base, head,
    ):
        if t2_gate == "common-oceanbase-cluster":
            return True, "common-oceanbase-cluster: dedicated registration gate selected"
        return False, "OceanBase cluster registration is isolated to its dedicated gate"
    consumer = ("isolated_plugin_inputs" if isolated_plugin_inputs else
                "t2_execution_inputs" if t2_execution_inputs else "release")
    if matrix:
        original = matrix.original
        files = matrix.paths.copy()
    elif release_selection:
        files = release_changed_paths(changed_gate, repository, base, head, inputs, consumer=consumer, snapshot=snapshot)
    else:
        original = changed_gate.changed_files_between(repository, base, head)
        files = changed_gate.module_paths_between(repository, base, head, inputs, original=original)
    # A parent fallback cannot establish the full range of an initial push.
    if (environment.get("ADDP_CI_EVENT") == "push" and not environment.get("ADDP_CI_BEFORE", "").strip("0")
            and {PLAYWRIGHT_INSTALLER, PLATFORM_WORKFLOW, RELEASE_WORKFLOW}.intersection(files)):
        return True, "workflow inputs without a reliable push base"
    # Shell selectors keep the original path. Explicit T2 inputs take precedence.
    if release_selection and PLAYWRIGHT_INSTALLER in files and not changed_gate.MODULE_GATE.gate_input_covers(
        inputs, PLAYWRIGHT_INSTALLER,
    ):
        files.remove(PLAYWRIGHT_INSTALLER)
    if frontend and not release_selection:
        if files != original and (CHANGE_SELECTOR in original or MODULE_SELECTOR in original):
            return True, "selector maintenance changed the input paths"
    if backend_selection and not release_selection:
        excluded = changed_gate.backend_gate_exclusions(inputs)
        files = [path for path in files if path not in excluded]
    if not release_selection and not t2_gate:
        files = [path for path in files if path != "scripts/ci/select-module-gate_test.py"]
        if MODULE_SELECTOR in files and scoped_selector_unchanged(
            repository, base, head, MODULE_SELECTOR, consumer="frontend" if frontend else "module",
        ):
            files.remove(MODULE_SELECTOR)
    if (frontend and module_name == "manager" and environment.get("ADDP_CI_EVENT") == "push"
            and not environment.get("ADDP_CI_BEFORE", "").strip("0")):
        return True, "cannot exclude Manager frontend changes without the push base"
    if frontend:
        files = [path for path in files if path not in FRONTEND_OTHER_CI_FILES
                 and not private_backend_go(repository, base, head, path)]
        # A fallback parent on an initial push does not prove a single-file change.
        if (module_name == "console" and not release_selection
                and environment.get("ADDP_CI_EVENT") in {"pull_request", "push", "schedule"}
                and (environment["ADDP_CI_EVENT"] != "push" or environment.get("ADDP_CI_BEFORE", "").strip("0"))
                and changed_gate.redis_browser_only(repository, base, head, original)):
            return False, "Redis browser spec runs only in Online"
        if not release_selection and (
            environment.get("ADDP_CI_EVENT") == "pull_request"
            or environment.get("ADDP_CI_EVENT") == "push" and environment.get("ADDP_CI_BEFORE", "").strip("0")
        ):
            files = registration_frontend_inputs(repository, base, head, files)
        if SHARED_FRONTEND_CATALOGS.issubset(files) and (
            environment.get("ADDP_CI_EVENT") == "pull_request"
            or environment.get("ADDP_CI_EVENT") == "push" and environment.get("ADDP_CI_BEFORE", "").strip("0")
        ):
            files = diagnostic_frontend_inputs(repository, base, head, files)
        if module_name == "console":
            files = console_frontend_inputs(repository, base, head, files)
        if FRONTEND_REGISTRATION in files and scoped_selector_unchanged(
            repository, base, head, FRONTEND_REGISTRATION, consumer="frontend",
        ):
            files.remove(FRONTEND_REGISTRATION)
        if not playwright and PLAYWRIGHT_INSTALLER in files:
            files.remove(PLAYWRIGHT_INSTALLER)
        if PLATFORM_WORKFLOW in files and (
            frontend_workflow_unchanged(repository, base, head, skip_archive=module_name not in {"console", "develop", "manager"})
            or not playwright and platform_browser_shell_only(repository, base, head)
        ):
            files.remove(PLATFORM_WORKFLOW)
        if CHANGE_SELECTOR in files and frontend_change_selector_unchanged(repository, base, head, matrix=True):
            files.remove(CHANGE_SELECTOR)
    if not (frontend or release_selection or t2_gate) and module_name in PLATFORM_PYTHON_JOBS:
        # Release jobs have their own selection. These three Python suites
        # consume Platform steps, never the Release job definitions.
        files = [path for path in files if path not in {
            "scripts/ci/check-build-registration.py",
            "scripts/ci/check-online-ci-registration_test.py", PLAYWRIGHT_INSTALLER, RELEASE_WORKFLOW,
            FRONTEND_REGISTRATION, "scripts/ci/check-frontend-ci-registration_test.py",
            "scripts/test/changed-gate_test.py", "scripts/test/module-gate_test.py",
        }]
        if "Makefile" in files:
            changes = changed_gate.scoped_make_changes(repository, base, head)
            target = "test-agent-eval" if module_name == "agent" else f"test-{module_name}"
            if changes and not changed_gate.make_targets_read_changes(repository, (target,), changes):
                files.remove("Makefile")
        # The three jobs see --image-control-scope, never the PR evidence lookup.
        image = "scripts/ci/select-image-services.py"
        if image in files and scoped_selector_unchanged(repository, base, head, image, consumer="platform-python"):
            files.remove(image)
        if PLATFORM_WORKFLOW in files and PLATFORM_PYTHON_JOBS[module_name] in unchanged_platform_jobs(repository, base, head):
            files.remove(PLATFORM_WORKFLOW)
        if CHANGE_SELECTOR in files and scoped_selector_unchanged(
            repository, base, head, CHANGE_SELECTOR, consumer="platform-python",
        ):
            files.remove(CHANGE_SELECTOR)
    if t2_execution_inputs and "Makefile" in files and t2_gate in {
        "common-hdfs", "common-spark-table", "common-spark-federation", "common-redis",
    } and not changed_gate.MODULE_GATE.gate_input_covers(inputs, "Makefile"):
        # A direct shell gate has no dependency on the frontend recipe shell
        # or the Playwright listing. Keep all declared inputs and shared edits.
        before = frontend_make_base(repository, base, head)
        if before is not None:
            # Accept only unchanged targets with one direct gate invocation.
            target = f"test-{t2_gate}"
            recipe = re.compile(
                rf"(?m)(?<!\\\n)^{re.escape(target)}:[ \t]*(?:#[^\n\\]*)?\n"
                rf"\t@bash scripts/test/{re.escape(t2_gate)}-gate\.sh\n(?!\t)"
            )
            if recipe.search(before) and len(re.findall(rf"(?m)^[^:\n\t]*\b{target}\s*:", before)) == 1:
                files.remove("Makefile")
    if t2_gate and "Makefile" in files and changed_gate.MODULE_GATE.gate_input_covers(inputs, "Makefile"):
        return True, f"{t2_gate}: matched its registered inputs"
    if "Makefile" in files and (frontend or t2_gate):
        make_changes = changed_gate.scoped_make_changes(repository, base, head)
        target = f"test-{module_name}-frontend" if frontend else f"test-{t2_gate}"
        targets = (target,)
        if t2_gate == "system-iam-postgres":
            targets += ("test-dev-platform-database", "test-workflow-security")
        if make_changes and not changed_gate.make_targets_read_changes(repository, targets, make_changes):
            files.remove("Makefile")
    frontend_owners = frozenset()
    route_owners = frozenset()
    has_engine_approval = frontend and bool(ENGINE_APPROVAL_PATHS.intersection(files))
    has_resource_tree = frontend and RESOURCE_TREE_SOURCE in files
    has_shared_frontend_catalogs = frontend and SHARED_FRONTEND_CATALOGS.issubset(files)
    has_shared_route = frontend and SHARED_ROUTE_ACCESS in files
    filters_backend_catalog = frontend or runtime_engine_messages is not None
    has_backend_catalog = filters_backend_catalog and any(path.startswith("common/middleware/i18n/locales/") for path in files)
    if has_shared_frontend_catalogs or has_shared_route or has_engine_approval or has_resource_tree or has_backend_catalog:
        diff_base = merge_base(repository, base, head)
    if has_shared_frontend_catalogs:
        labels = added_connection_labels(repository, diff_base, head)
        if labels:
            frontend_owners = frontend_label_consumers(repository, head, labels)
        if frontend_owners:
            files = [path for path in files if path not in SHARED_FRONTEND_CATALOGS]
    if has_shared_route:
        route_owners = added_authorization_route_consumers(repository, diff_base, head)
        if route_owners:
            files.remove(SHARED_ROUTE_ACCESS)
    if has_engine_approval:
        approval_owners = engine_approval_consumers(repository, diff_base, head)
        if approval_owners:
            files = [path for path in files if path not in ENGINE_APPROVAL_PATHS]
            files.extend(f"{owner}/frontend/" for owner in sorted(approval_owners))
    if has_resource_tree:
        tree_owners = resource_tree_consumers(repository, diff_base, head)
        if tree_owners:
            files.remove(RESOURCE_TREE_SOURCE)
            files.extend(f"{owner}/frontend/" for owner in sorted(tree_owners))
    if has_backend_catalog:
        files = [path for path in files if not only_adds_unrelated_engine_messages(
            repository, diff_base, head, path, runtime_engine_messages or (),
        )]
    # Keep the System owner (the archive gate) and explicit declarations. Only
    # Redis's broad System directory registrations reach Common for this fixture.
    if release_selection and (environment.get("ADDP_CI_EVENT") != "push"
                              or environment.get("ADDP_CI_BEFORE") == base):
        if t2_gate in {"system-iam-postgres", "system-cleanup"}:
            files = [path for path in files if (path not in AUDIT_RECEIVER_TESTS and path != AUDIT_TEST_DOC)
                     or changed_gate.MODULE_GATE.gate_input_covers(inputs, path)]
        if module_name == "common" and t2_gate in {None, "common-redis", "common-redis-core"} and (
            AUDIT_RECEIVER_TESTS.intersection(files)
        ):
            declarations = snapshot["declarations"] if snapshot else changed_gate.declared_gate_inputs(registry.scripts)
            direct = tuple(item for script, (_, paths) in declarations.items()
                           if script.startswith("scripts/test/common-") for item in paths
                           if item != "system/backend/internal/" or script not in {
                               "scripts/test/common-redis-gate.sh", "scripts/test/common-redis-core-gate.sh",
                           })
            files = [path for path in files if path not in AUDIT_RECEIVER_TESTS
                     or changed_gate.MODULE_GATE.gate_input_covers(direct, path)]
    if t2_execution_inputs and t2_gate in EXECUTION_TEST_PACKAGES:
        files = [path for path in files if suite_input(path, EXECUTION_TEST_PACKAGES[t2_gate])]
    if any(changed_gate.MODULE_GATE.gate_input_covers(inputs, path) for path in files):
        return True, f"{t2_gate}: matched its registered inputs"
    if t2_gate and t2_direct_inputs_only(repository, module_name, t2_gate):
        controls = {"Makefile", MODULE_SELECTOR, CHANGE_SELECTOR, "scripts/test/module-gate.py",
                    RELEASE_WORKFLOW}
        if t2_execution_inputs:
            selected = ("Makefile" in files or RELEASE_WORKFLOW in files
                        or any(path.startswith(".github/actions/ci-gate-summary/") for path in files))
            return selected, f"{t2_gate}: direct-input gate configuration {'changed' if selected else 'unchanged'}"
        if t2_inputs_only or t2_case:
            if any(path in controls or path.startswith(".github/actions/ci-gate-summary/") for path in files):
                return True, f"{t2_gate}: direct-input selector control changed"
        return False, f"{t2_gate}: no direct registered inputs changed"
    if release_selection and t2_gate == "system-iam-postgres":
        # Go does not build dependency test files. Keep explicitly declared inputs above.
        files = [path for path in files if not (
            path.endswith("_test.go") and (path.startswith("common/")
                                          or path.rpartition("/")[0] == "system/backend/internal/service")
        )]
    if t2_gate:
        # Registration tests are exercised by the platform preflight. Explicitly
        # declared runtime inputs have already been selected above.
        files = [path for path in files if path != "scripts/ci/check-t2-ci-registration_test.py"]
    if RELEASE_WORKFLOW in files and (release_selection or t2_gate):
        snapshots = snapshot["workflow"] if snapshot else workflow_snapshots(repository, base, head, RELEASE_WORKFLOW)
        if browser_shell_only(snapshots, platform=False):
            if t2_gate == "system-iam-postgres":
                return True, "Workbench Chromium installer changed"
            files.remove(RELEASE_WORKFLOW)
        elif (release_selection and release_consumers_unchanged(snapshots, module_name, t2_gate)
              or t2_gate and release_job_unchanged(snapshots, t2_gate, execution_inputs=t2_execution_inputs)):
            files.remove(RELEASE_WORKFLOW)
    if t2_execution_inputs:
        selected = ("Makefile" in files or RELEASE_WORKFLOW in files
                    or any(path.startswith(".github/actions/ci-gate-summary/") for path in files))
        return selected, f"{t2_gate}: gate execution configuration {'changed' if selected else 'unchanged'}"
    if t2_inputs_only or t2_case:
        controls = {"Makefile", "scripts/ci/select-module-gate.py", "scripts/test/changed-gate.py",
                    "scripts/test/module-gate.py", ".github/workflows/release-and-t2-gates.yml"}
        if controls.intersection(files) or any(path.startswith(".github/actions/ci-gate-summary/") for path in files):
            return True, "gate command or selector changed"
        return False, f"{t2_gate}: no registered inputs changed"
    if (t2_gate or backend_selection) and not frontend:
        frontends = ("common-frontend/", *(f"{owner}/frontend/" for owner in registered))
        files = [path for path in files if not path.startswith(frontends)]
    if t2_gate in {"monitor-traces", "monitor-minio-observation", "monitor-postgres"}:
        # These probes use Monitor packages without the CSV registry. Explicit
        # declarations above take precedence over the shared module fallback.
        files = [path for path in files if path not in CSV_PLUGIN_FILES]
    if isolated_plugin_inputs:
        # Directly declared inputs already matched above. Monitor's metrics
        # probes compile neither the engine nor the format plugin registry.
        plugins = ("common/engine/plugins/",)
        if t2_gate == "monitor-metrics":
            plugins += ("common/format/plugins/",)
        files = [path for path in files if not path.startswith(plugins)]
    affected = matrix.affected_modules(repository, files) if matrix else changed_gate.affected_modules(
        repository, files, frontend=frontend, include_t2_inputs=t2_gate is None, release_selection=release_selection,
        registry=registry, release_inputs=snapshot,
    )
    if not (frontend or release_selection or t2_gate) and module_name in PLATFORM_PYTHON_JOBS:
        source = environment.get("ADDP_CI_PR_python_" + module_name.replace("-", "_"))
        if (source and module_name in affected and (module_name == "common-python" or backend_selection)
                and environment.get("ADDP_CI_EVENT") == "push" and environment.get("GITHUB_REF") == "refs/heads/main"
                and environment.get("ADDP_CI_BEFORE") == base):
            reason = f"reused successful same-tree PR job {source}"
            if summary := environment.get("GITHUB_STEP_SUMMARY"):
                with Path(summary).open("a") as stream:
                    print(f"- {module_name}: {reason}", file=stream)
            return False, reason
    if module_name in frontend_owners:
        return True, f"{module_name} consumes the new connection field labels"
    if module_name in route_owners:
        return True, f"{module_name} consumes the new authorization route"
    if module_name in affected:
        return True, f"shared matrix selected {module_name} from {len(files)} changed files"
    return False, f"shared matrix did not select {module_name} from {len(files)} changed files"


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser()
    parser.add_argument("--repository", type=Path, default=Path.cwd())
    operation = parser.add_mutually_exclusive_group(required=True)
    operation.add_argument("--module")
    operation.add_argument("--prepare-release-inputs", action="store_true")
    operation.add_argument("--mysql-cases", action="store_true")
    operation.add_argument("--main-push-base", choices=("platform-ci.yml", "release-and-t2-gates.yml"))
    operation.add_argument("--release-schedule-base", action="store_true")
    operation.add_argument("--platform-schedule-base", action="store_true")
    operation.add_argument("--owner-go-runners", action="store_true")
    operation.add_argument("--release-workflow-job", nargs=3, metavar=("JOB", "BASE", "HEAD"))
    operation.add_argument("--release-paths", nargs=2, metavar=("BASE", "HEAD"))
    parser.add_argument("--t2-gate", help="include the inputs declared by this T2 gate")
    parser.add_argument("--frontend", action="store_true", help="select inputs consumed by the frontend gate")
    scope = parser.add_mutually_exclusive_group()
    scope.add_argument("--isolated-plugin-inputs", action="store_true",
                       help="select engine plugins (also format plugins for Monitor metrics) via declared inputs")
    scope.add_argument("--t2-inputs-only", action="store_true", help="select only declared T2 inputs and CI controls")
    scope.add_argument("--t2-execution-inputs", action="store_true",
                       help="select declared T2 inputs and the execution workflow configuration")
    parser.add_argument("--t2-case", help="select the declared inputs for one T2 case")
    parser.add_argument("--runtime-engine-messages", nargs="*", default=None, metavar="ENGINE",
                        help="defer additive messages for other engines to workspace and nightly validation")
    operation.add_argument("--release-pr-coverage", action="store_true")
    return parser.parse_args()


def main() -> int:
    args = parse_args()
    repository = args.repository.resolve()
    try:
        if args.main_push_base:
            resolve_main_push_base(repository, dict(os.environ), args.main_push_base)
            return 0
        if args.prepare_release_inputs:
            prepare_release_inputs(repository, dict(os.environ))
            return 0
        if args.mysql_cases:
            cases = select_mysql_cases(repository, dict(os.environ))
            with Path(required_environment(os.environ, "GITHUB_OUTPUT")).open("a", encoding="utf-8") as handle:
                print(f"cases={json.dumps(cases)}", file=handle)
            print("Common MySQL cases:", ", ".join(cases) or "skipped")
            return 0
        if args.owner_go_runners:
            select_owner_go_runners(repository, dict(os.environ))
            return 0
        if args.release_schedule_base or args.platform_schedule_base:
            workflow = "platform-ci.yml" if args.platform_schedule_base else "release-and-t2-gates.yml"
            base = release_schedule_base(repository, dict(os.environ), workflow)
            if base and os.environ.get("GITHUB_ENV"):
                record_push_coverage(repository, dict(os.environ), workflow)
            print(base)
            return 0
        if args.release_workflow_job:
            job, base, head = args.release_workflow_job
            if job not in RELEASE_PATH_JOBS:
                raise SelectionError(f"unknown Release path selector job {job!r}")
            snapshots = workflow_snapshots(repository, base, head, RELEASE_WORKFLOW)
            print(str(release_job_unchanged(snapshots, job)).lower())
            return 0
        if args.release_paths:
            paths = release_changed_paths(load_changed_gate(repository), repository, *args.release_paths)
            sys.stdout.buffer.write(b"".join(os.fsencode(path) + b"\0" for path in paths))
            return 0
        if args.release_pr_coverage:
            record_release_pr_coverage(repository, dict(os.environ))
            return 0
        environment = dict(os.environ)
        selected, reason = select_module(repository, args.module, environment, t2_gate=args.t2_gate,
                                         frontend=args.frontend, isolated_plugin_inputs=args.isolated_plugin_inputs,
                                         t2_inputs_only=args.t2_inputs_only, t2_execution_inputs=args.t2_execution_inputs,
                                         t2_case=args.t2_case,
                                         runtime_engine_messages=None if args.runtime_engine_messages is None else
                                         tuple(args.runtime_engine_messages))
        if (selected and args.t2_gate == "monitor-metrics" and not args.t2_case
                and environment.get("ADDP_CI_EVENT") == "pull_request"
                and environment.get("ADDP_CI_RELEASE_SELECTION") == "true"
                and environment.get("GITHUB_RUN_ATTEMPT") == "1"
                and environment.get("ADDP_CI_FORCE", "").lower() != "true"
                and (newer := environment.get("ADDP_CI_NEWER_RELEASE"))
                and re.fullmatch(r"https://github.com/" + re.escape(environment["GITHUB_REPOSITORY"])
                                 + r"/actions/runs/[1-9][0-9]*", newer)):
            selected, reason = False, f"superseded before matrix expansion by {newer}"
            if summary := environment.get("GITHUB_STEP_SUMMARY"):
                with Path(summary).open("a") as stream:
                    print(f"- Monitor metrics: {reason}", file=stream)
        if selected and (proof := provider_pr_evidence(args, environment)):
            selected, reason = False, proof
        if selected and args.t2_gate and not args.t2_case:
            key = args.t2_gate.replace("-", "_")
            url = None
            if environment.get("ADDP_CI_EVENT") == "schedule" and environment.get("ADDP_CI_SCHEDULE_BASE"):
                url = environment.get("ADDP_CI_PUSH_" + key)
                source = "main push"
            elif environment.get("ADDP_CI_EVENT") == "push" and environment.get("GITHUB_REF") == "refs/heads/main":
                if key == "monitor_metrics" and environment.get("ADDP_CI_MONITOR_SERVICE_ONLY") == "true":
                    key = "monitor_metrics_service"
                url = environment.get("ADDP_CI_PR_" + key)
                source = "same-tree PR job"
            if url:
                selected, reason = False, f"reused successful {source} {url}"
                if summary := environment.get("GITHUB_STEP_SUMMARY"):
                    with Path(summary).open("a") as stream:
                        print(f"- {args.t2_gate}: {reason}", file=stream)
        output = required_environment(environment, "GITHUB_OUTPUT")
        catalog_feed_sizes = "401,1601,3201"
        if args.t2_gate == "common-oceanbase-cluster" and selected:
            changed_gate = load_changed_gate(repository)
            scope_base, scope_head = selection_range(changed_gate, repository, environment)
            if scope_base and changed_gate.oceanbase_runner_maintenance_only(
                repository,
                changed_gate.changed_files_between(repository, scope_base, scope_head),
                scope_base,
                scope_head,
            ):
                catalog_feed_sizes = "401"
        with Path(output).open("a", encoding="utf-8") as handle:
            handle.write(f"run={'true' if selected else 'false'}\n")
            if args.t2_gate == "common-oceanbase-cluster":
                handle.write(f"catalog_feed_sizes={catalog_feed_sizes}\n")
        print(f"{args.module} gate {'selected' if selected else 'skipped'}: {reason}.")
    except (SelectionError, subprocess.SubprocessError) as error:
        print(f"Module gate selection failed: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
