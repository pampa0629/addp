"""A private-file DAG uses the ordinary Runner in an owned child process."""
from __future__ import annotations

import json
import os
import signal
import subprocess
import sys
import threading
import time
from pathlib import Path


_WORKER_COMMAND = (sys.executable, str(Path(__file__).resolve()))


def _project_private_result(value):
    import geopandas as gpd
    import pandas as pd

    if isinstance(value, pd.DataFrame):
        return {"runtime_type": "geodataframe" if isinstance(value, gpd.GeoDataFrame) else "dataframe",
                "row_count": len(value)}
    if type(value) is dict and value.get("artifact_type") == "raster" and value.get("profile") == "cog":
        keys = ("artifact_type", "format", "profile", "size_bytes", "uploaded_files", "width", "height", "band_count",
                "bands", "crs", "source_crs", "extent_srid", "transform", "extent")
        return {key: value[key] for key in keys}
    return {"runtime_type": "value"}


def _professional_table(value):
    import pandas as pd

    if (not isinstance(value, pd.DataFrame) or len(value) > 1000 or
            not value.columns.is_unique or
            any(not isinstance(name, str) or not name for name in value.columns) or
            any(str(dtype) == "geometry" for dtype in value.dtypes)):
        return None
    try:
        encoded = json.dumps({"schema_version": "addp.workflow.table-result/v1",
                              "columns": list(value.columns), "rows": value.to_dict(orient="records"),
                              "row_count": len(value)}, ensure_ascii=False, allow_nan=False).encode("utf-8")
    except (TypeError, ValueError, OverflowError):
        return None
    return encoded if len(encoded) <= 64 * 1024 else None


def _run_private_dag(directory: str, workflow: dict, language: str, deadline: float, cache_bytes=None) -> None:
    # Only private local files are passed in. Source access and final publication
    # belong to Develop, and neither is performed by this worker.
    # The POSIX child also owns its deadline: loss of the HTTP parent must not
    # leave native computation running without the supervisor's timer.
    remaining = deadline - time.time()
    if remaining <= 0:
        return
    signal.signal(signal.SIGALRM, signal.SIG_DFL)
    signal.setitimer(signal.ITIMER_REAL, remaining)
    from addp_common.workflow_runtime import WorkflowExecutionError, WorkflowValidationError, append_execution_log
    from workflow_engine import GeoPythonWorkflowRunner

    if cache_bytes is not None:
        from osgeo import gdal
        gdal.SetCacheMax(cache_bytes)

    os.umask(0o077)
    logs = []
    append_execution_log(logs, "workflow_started")
    try:
        final_value = None

        def project(value):
            nonlocal final_value
            final_value = value
            return _project_private_result(value)

        result = GeoPythonWorkflowRunner(language=language, result_projector=project).execute(
            workflow, progress=lambda status, percent, task: append_execution_log(
                logs, "task_progress", task_id=task, progress=percent))
        report = {"status": "success", "result": result.final_result,
                  "all_results": result.all_results, "task_order": result.task_order}
        if not any(task["operator"] in ("save", "raster_save") for task in workflow["tasks"]):
            table = _professional_table(final_value)
            if table is not None:
                with (Path(directory) / "professional-result.json").open("xb") as stream:
                    stream.write(table)
    except WorkflowExecutionError as exc:
        # The diagnostic is the existing controlled projection. Native exception
        # text can contain local paths and is not a private-file API response.
        report = {"status": "failed", "error_code": exc.error_code,
                  "all_results": exc.all_results, "task_order": exc.task_order,
                  "diagnostic": exc.diagnostic}
    except WorkflowValidationError:
        report = {"status": "failed", "error_code": "WORKFLOW_INVALID"}
    except Exception:
        report = {"status": "failed", "error_code": "EXECUTION_FAILED"}
    append_execution_log(logs, "workflow_succeeded" if report["status"] == "success" else "workflow_failed")
    report["logs"] = logs
    root = Path(directory)
    # A result file avoids a pipe buffer making child exit depend on the parent
    # draining a potentially large result before join.
    with (root / "result.pending").open("x", encoding="utf-8") as stream:
        json.dump(report, stream, ensure_ascii=False, allow_nan=False)
    (root / "result.pending").replace(root / "result.json")


class PrivateWorkflowProcess:
    """Supervise one already-bound private DAG; never restart its computation.

    This object does not own business resources, authorization, or NFS cleanup.
    Its caller owns the private directory until this process has actually exited.
    """

    def __init__(self, directory: Path, workflow: dict, language: str, deadline: float, *, cache_bytes=None):
        self.directory = directory
        self.workflow = workflow
        self.language = language
        self.deadline = deadline
        self.cache_bytes = cache_bytes
        self._lock = threading.RLock()
        self._process = None
        self._monitor = None
        self._terminal = threading.Event()
        self._stop_reason = None
        self._report = {"status": "pending"}

    def start(self) -> None:
        with self._lock:
            if self._process is not None or self._terminal.is_set():
                raise RuntimeError("private workflow has already been dispatched")
            if time.time() >= self.deadline:
                self._report = {"status": "failed", "error_code": "EXECUTION_EXPIRED"}
                self._terminal.set()
                return
            try:
                from operators import _native_process

                # Keep private paths and the bound DAG off argv and out of the environment.
                payload = json.dumps([str(self.directory), self.workflow, self.language,
                                      self.deadline, self.cache_bytes], allow_nan=False).encode()
                self._process = _native_process.start(_WORKER_COMMAND, stdin=subprocess.PIPE)
                self._monitor = threading.Thread(target=self._observe, args=(payload,), daemon=True)
                self._monitor.start()
            except Exception:
                self._report = {"status": "failed", "error_code": "EXECUTION_FAILED"}
                if self._process is not None:
                    self._stop(self._process)
                    self._process.stdin.close()
                    self._report["cleanup_pending"] = self._process.poll() is None
                self._terminal.set()
                raise
            self._report = {"status": "running"}

    def submit(self, admission, tenant):
        def run():
            with self._lock:
                if self._terminal.is_set():
                    return
                self.start()
            self.wait()
            process = self._process
            if process is not None:
                process.wait()

        def failed(_error):
            with self._lock:
                self._report = {"status": "failed", "error_code": "EXECUTION_FAILED"}
                self._terminal.set()

        admission.submit(tenant, run, on_start_failure=failed)

    def _observe(self, payload: bytes) -> None:
        process = self._process
        failure = None
        try:
            process.communicate(input=payload, timeout=max(0, self.deadline - time.time()))
        except subprocess.TimeoutExpired:
            failure = "EXECUTION_EXPIRED"
        except Exception:
            failure = "EXECUTION_FAILED"
            self._stop(process)
            process.stdin.close()
        with self._lock:
            self._stop_reason = self._stop_reason or failure
            if process.poll() is None:
                self._report = {"status": "failed", "error_code": self._stop_reason,
                                "cleanup_pending": True}
            elif self._stop_reason is not None or time.time() >= self.deadline:
                self._report = {"status": "failed", "error_code": self._stop_reason or "EXECUTION_EXPIRED"}
            elif process.returncode != 0:
                self._report = {"status": "failed", "error_code": "EXECUTION_FAILED"}
            else:
                try:
                    self._report = json.loads((self.directory / "result.json").read_text(encoding="utf-8"))
                except (OSError, ValueError):
                    self._report = {"status": "failed", "error_code": "EXECUTION_FAILED"}
            self._terminal.set()

    @staticmethod
    def _stop(process) -> None:
        process.terminate()
        try:
            process.wait(1)
        except subprocess.TimeoutExpired:
            process.kill()
            try:
                process.wait(1)
            except subprocess.TimeoutExpired:
                pass  # Report cleanup_pending until the supervisor observes exit.

    def cancel(self) -> None:
        with self._lock:
            if self._terminal.is_set():
                return
            self._stop_reason = "EXECUTION_CANCELLED"
            if self._process is None:
                self._report = {"status": "failed", "error_code": self._stop_reason}
                self._terminal.set()
            elif self._process.poll() is None:
                self._process.terminate()

    def wait(self, timeout: float | None = None) -> bool:
        return self._terminal.wait(timeout)

    def snapshot(self) -> dict:
        with self._lock:
            # API callers cannot mutate the process's terminal observation.
            return json.loads(json.dumps(self._report))

    def stopped(self) -> bool:
        with self._lock:
            return self._terminal.is_set() and (self._process is None or self._process.poll() is not None)


if __name__ == "__main__":
    _run_private_dag(*json.load(sys.stdin.buffer))
