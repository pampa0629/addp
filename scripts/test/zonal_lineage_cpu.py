"""Passive CPU observations for the one fixed zonal lineage diagnostic run."""
import importlib
import json
import os
import subprocess
import threading
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
from pathlib import Path


@contextmanager
def observe_cpu():
    suite = importlib.import_module("scripts.test.pg-source-authorization-online")
    if (os.environ.get("GITHUB_ACTIONS"), os.environ.get("RUNNER_OS"),
            os.environ.get("ADDP_ONLINE_HOSTED"), os.environ.get("ONLINE_SUITE_INPUT")) != (
            "true", "Linux", "1", "raster-zonal-weighted-persistence"):
        raise suite.SuiteError("CPU observation requires the isolated Hosted zonal job")
    root = Path(__file__).resolve().parents[2]
    artifact = Path(os.environ["ADDP_ONLINE_ARTIFACT_DIR"])
    # Only read ownership labels and process identity, never container credentials.
    fmt = ('{{.Id}}\t{{.State.Pid}}\t{{index .Config.Labels "com.docker.compose.project"}}'
           '\t{{index .Config.Labels "com.docker.compose.service"}}'
           '\t{{index .Config.Labels "com.docker.compose.project.working_dir"}}')
    identity = subprocess.check_output(
        ["docker", "inspect", "--type", "container", "--format", fmt, "addp-postgres"],
        text=True, timeout=5).strip().split("\t")
    container_id, pid, project, service, working_dir = identity
    if (project, service, working_dir) != ("addp-infra", "postgres", str(root)):
        raise suite.SuiteError("diagnostic PostgreSQL ownership differs")
    observer = suite.LoadCPUObservation(root, int(pid), container_id)
    first = observer.sample()
    if first["processes"]["system"] is None or first["postgres_cgroup"] is None:
        raise suite.SuiteError("diagnostic preflight lacks System or PostgreSQL CPU")
    stop = threading.Event()
    with (artifact / "meta-lineage-cpu.jsonl").open("x", buffering=1) as stream:
        def write(row):
            print(json.dumps(row, separators=(",", ":")), file=stream)

        write({"schema": "addp.zonal-lineage-cpu/v1", "cpu_clock_ticks_per_second": os.sysconf("SC_CLK_TCK"),
               "sample_interval_ms": 250, "postgres_container_id": container_id,
               "github_sha": os.environ["GITHUB_SHA"], "run_id": os.environ["GITHUB_RUN_ID"],
               "attempt": os.environ["GITHUB_RUN_ATTEMPT"]})
        write(first)

        def collect():
            while not stop.wait(0.25):
                write(observer.sample())

        with ThreadPoolExecutor(max_workers=1) as pool:
            collector = pool.submit(collect)
            try:
                yield
            finally:
                stop.set()
                collector.result()
                write(observer.sample())
