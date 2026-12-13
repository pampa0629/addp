"""Execution-owned local bytes; no business storage connection or publication."""
from __future__ import annotations

import hashlib
import json
import re
import shutil
import tempfile
import threading
import time
from contextlib import contextmanager
from dataclasses import dataclass
from datetime import datetime
from pathlib import Path
from uuid import UUID

from private_execution import PrivateWorkflowProcess


class PrivateFileError(ValueError):
    def __init__(self, code, status=409):
        super().__init__(code)
        self.code, self.status = code, status


@dataclass(frozen=True)
class InputFile:
    node_id: str
    size: int
    sha256: str
    format: str

    @property
    def suffix(self):
        return {"geopackage": "gpkg", "geojson": "geojson", "tiff": "tif"}[self.format]


@dataclass(frozen=True)
class FileManifest:
    tenant_id: str
    execution_id: str
    attempt: int
    authorization_id: str
    scope_digest: str
    deadline: float
    workflow_json: str
    inputs: tuple[InputFile, ...]
    outputs: tuple[str, ...]
    output_formats: tuple[str, ...]
    raster: bool

    @classmethod
    def parse(cls, value: dict) -> FileManifest:
        """The HTTP boundary converts the external manifest exactly once."""
        fields = {"schema_version", "tenant_id", "execution_id", "attempt", "authorization_id",
                  "scope_digest", "deadline", "workflow_json", "inputs", "outputs"}
        if not isinstance(value, dict) or set(value) != fields or value["schema_version"] != "addp.workflow.private-files/v2":
            raise PrivateFileError("PRIVATE_FILES_INVALID", 400)
        if any(not isinstance(value[k], str) or re.fullmatch(r"[1-9][0-9]*", value[k]) is None
               for k in ["tenant_id", "authorization_id"]):
            raise PrivateFileError("PRIVATE_FILES_INVALID", 400)
        try:
            identifier = UUID(value["execution_id"])
            deadline = datetime.fromisoformat(value["deadline"].replace("Z", "+00:00"))
        except (ValueError, TypeError, AttributeError):
            raise PrivateFileError("PRIVATE_FILES_INVALID", 400) from None
        if str(identifier) != value["execution_id"] or identifier.int == 0 or deadline.utcoffset() is None:
            raise PrivateFileError("PRIVATE_FILES_INVALID", 400)
        if type(value["attempt"]) is not int or value["attempt"] < 1:
            raise PrivateFileError("PRIVATE_FILES_INVALID", 400)
        if not isinstance(value["scope_digest"], str) or re.fullmatch(r"[0-9a-f]{64}", value["scope_digest"]) is None:
            raise PrivateFileError("PRIVATE_FILES_INVALID", 400)
        if not isinstance(value["workflow_json"], str):
            raise PrivateFileError("PRIVATE_FILES_INVALID", 400)
        try:
            workflow = json.loads(value["workflow_json"])
            json.dumps(workflow, allow_nan=False)
        except ValueError:
            raise PrivateFileError("PRIVATE_FILES_INVALID", 400) from None
        if not isinstance(workflow, dict) or not isinstance(workflow.get("tasks"), list) or not workflow["tasks"]:
            raise PrivateFileError("PRIVATE_FILES_INVALID", 400)
        if not isinstance(value["inputs"], list) or not value["inputs"]:
            raise PrivateFileError("PRIVATE_FILES_INVALID", 400)
        inputs = []
        for item in value["inputs"]:
            if not isinstance(item, dict) or set(item) != {"node_id", "format", "size_bytes", "sha256"}:
                raise PrivateFileError("PRIVATE_FILES_INVALID", 400)
            if (item["format"] not in ("geopackage", "geojson", "tiff") or not isinstance(item["node_id"], str) or not item["node_id"] or
                    not isinstance(item["size_bytes"], str) or re.fullmatch(r"0|[1-9][0-9]*", item["size_bytes"]) is None or
                    not isinstance(item["sha256"], str) or re.fullmatch(r"[0-9a-f]{64}", item["sha256"]) is None):
                raise PrivateFileError("PRIVATE_FILES_INVALID", 400)
            inputs.append(InputFile(item["node_id"], int(item["size_bytes"]), item["sha256"], item["format"]))
        outputs = value["outputs"]
        if (not isinstance(outputs, list) or
                any(not isinstance(node, str) or not node for node in outputs)):
            raise PrivateFileError("PRIVATE_FILES_INVALID", 400)
        ids = [part.node_id for part in inputs] + outputs
        if len(set(ids)) != len(ids):
            raise PrivateFileError("PRIVATE_FILES_INVALID", 400)
        from operators import OPERATORS

        input_formats = {item.node_id: item.format for item in inputs}
        output_ids = set(outputs)
        output_formats = {}
        raster = False
        seen = set()
        for task in workflow["tasks"]:
            if not isinstance(task, dict):
                raise PrivateFileError("PRIVATE_FILES_WORKFLOW_MISMATCH", 400)
            node, operator, params = task.get("id"), task.get("operator"), task.get("params", {})
            if (not isinstance(node, str) or not node or node in seen or
                    not isinstance(operator, str) or operator not in OPERATORS or not isinstance(params, dict)):
                raise PrivateFileError("PRIVATE_FILES_WORKFLOW_MISMATCH", 400)
            metadata = OPERATORS[operator]
            if "workflow" not in metadata["execution_modes"]:
                raise PrivateFileError("PRIVATE_FILES_WORKFLOW_MISMATCH", 400)
            seen.add(node)
            raster |= "raster" in (metadata.get("attributes") or {}).get("resource_groups", [])
            if operator == "load":
                allowed = input_formats.get(node) in ("geopackage", "geojson") and node not in output_ids and set(params) <= {"geom_column"}
            elif operator == "raster_load":
                allowed = input_formats.get(node) == "tiff" and set(params) <= {"source_crs"}
            elif operator == "save":
                allowed = node in output_ids and set(params) == {"input_df", "mode"} and params["mode"] == "fail"
                output_formats[node] = "geopackage"
            elif operator == "raster_save":
                allowed = (node in output_ids and {"input_raster", "profile"} <= set(params) <=
                           {"input_raster", "profile", "compression", "blocksize", "overview_resampling"}
                           and params["profile"] == "cog")
                output_formats[node] = "tiff"
            else:
                # Read effects also cover external readers. Only local operators
                # and the explicitly bound I/O above may run in this workflow.
                storage_params = {"connection_info", "path", "access_plan", "locator", "source_resource",
                                  "target_resource", "target_parent_locator", "target_name", "engine_id", "schema", "table"}
                allowed = (node not in input_formats and node not in output_ids and set(metadata["effects"]) == {"read"}
                           and not storage_params.intersection(p["name"] for p in metadata["param_schema"])
                           and not storage_params.intersection(params))
            if not allowed:
                raise PrivateFileError("PRIVATE_FILES_WORKFLOW_MISMATCH", 400)
        if not input_formats.keys() <= seen or output_formats.keys() != output_ids:
            raise PrivateFileError("PRIVATE_FILES_WORKFLOW_MISMATCH", 400)
        formats = set(input_formats.values())
        mixed_raster = formats == {"geopackage", "tiff"}
        # System seals the exact business targets. This worker only admits the
        # corresponding private encodings, never a caller-supplied destination.
        tiff_save = formats == {"tiff"} and 1 <= len(inputs) <= 2 and (
            list(output_formats.values()) == ["geopackage"] or set(output_formats.values()) == {"tiff"}
        )
        if raster and not (mixed_raster or tiff_save):
            raise PrivateFileError("PRIVATE_FILES_WORKFLOW_MISMATCH", 400)
        return cls(value["tenant_id"], value["execution_id"], value["attempt"], value["authorization_id"],
                   value["scope_digest"], deadline.timestamp(), value["workflow_json"], tuple(inputs), tuple(outputs),
                   tuple(output_formats[node] for node in outputs), raster)


class PrivateFiles:
    """One creator's execution files, addressed by ordinal, never caller paths."""

    def __init__(self, manifest: FileManifest, creator: tuple[str, str], *, parent=None):
        if creator[1] != manifest.tenant_id:
            raise PrivateFileError("PRIVATE_FILES_NOT_FOUND", 404)
        if time.time() >= manifest.deadline:
            raise PrivateFileError("PRIVATE_FILES_CLOSED")
        self.manifest = manifest
        self.creator = creator
        self.directory = Path(tempfile.mkdtemp(prefix="addp-workflow-", dir=parent))
        self._lock = threading.RLock()
        self._inputs = ["missing"] * len(manifest.inputs)
        self._active_transfers = 0
        self._closing = False
        self._cleaned = False
        self.worker = None
        self._outputs = []

    def _admit(self, creator, *, active=True):
        if creator != self.creator:
            raise PrivateFileError("PRIVATE_FILES_NOT_FOUND", 404)
        if active and (self._closing or time.time() >= self.manifest.deadline):
            raise PrivateFileError("PRIVATE_FILES_CLOSED")

    def put_input(self, creator, index: int, stream):
        with self._lock:
            self._admit(creator)
            if type(index) is not int or not 0 <= index < len(self.manifest.inputs):
                raise PrivateFileError("PRIVATE_FILES_NOT_FOUND", 404)
            if self.worker is not None or self._inputs[index] != "missing":
                raise PrivateFileError("PRIVATE_FILES_INPUT_ALREADY_CLAIMED")
            self._inputs[index] = "receiving"
            self._active_transfers += 1
        part = self.manifest.inputs[index]
        pending = self.directory / f"input-{index}.pending"
        digest, remaining = hashlib.sha256(), part.size
        try:
            with pending.open("xb") as target:
                while remaining:
                    if time.time() >= self.manifest.deadline or self._closing:
                        raise PrivateFileError("PRIVATE_FILES_CLOSED")
                    data = stream.read(min(remaining, 64 * 1024))
                    if not data:
                        raise PrivateFileError("PRIVATE_FILES_INPUT_MISMATCH", 400)
                    target.write(data)
                    digest.update(data)
                    remaining -= len(data)
                with self._lock:
                    self._admit(creator)
                if stream.read(1) or digest.hexdigest() != part.sha256:
                    raise PrivateFileError("PRIVATE_FILES_INPUT_MISMATCH", 400)
            with self._lock:
                self._admit(creator)
                pending.rename(self.directory / f"input-{index}.{self.manifest.inputs[index].suffix}")
                self._inputs[index] = "ready"
        except Exception:
            with self._lock:
                self._inputs[index] = "failed"
            raise
        finally:
            with self._lock:
                self._active_transfers -= 1

    def output_path(self, index):
        suffix = {"geopackage": "gpkg", "tiff": "tif"}[self.manifest.output_formats[index]]
        return self.directory / f"output-{index}.{suffix}"

    def start(self, creator, language: str, *, admission=None, cache_bytes=None):
        with self._lock:
            self._admit(creator)
            if self.worker is not None:
                raise PrivateFileError("PRIVATE_FILES_ALREADY_DISPATCHED")
            if any(state != "ready" for state in self._inputs):
                raise PrivateFileError("PRIVATE_FILES_INPUTS_INCOMPLETE")
            workflow = json.loads(self.manifest.workflow_json)
            inputs = {part.node_id: i for i, part in enumerate(self.manifest.inputs)}
            outputs = {node: i for i, node in enumerate(self.manifest.outputs)}
            for task in workflow["tasks"]:
                node, operator, params = task["id"], task["operator"], task.get("params", {})
                if operator == "load":
                    params = {**params, "path": f"input-{inputs[node]}.{self.manifest.inputs[inputs[node]].suffix}"}
                elif operator == "save":
                    params = {**params, "path": self.output_path(outputs[node]).name}
                elif operator == "raster_load":
                    source = self.directory / f"input-{inputs[node]}.tif"
                    task["params"] = {**params, "access_plan": {"schema_version": "addp.workflow.access-plan/v1",
                        "source": {"kind": "file", "format": "tiff", "access": {"method": "mounted_path", "path": str(source)}}}}
                    continue
                elif operator == "raster_save":
                    target = self.output_path(outputs[node])
                    task["params"] = {**params, "access_plan": {"schema_version": "addp.workflow.access-plan/v1",
                        "target": {"kind": "file", "format": "tiff", "write_mode": "create", "name": target.name,
                                   "access": {"method": "mounted_path", "path": str(target)}}}}
                    continue
                else:
                    continue
                task["params"] = {**params, "connection_info": {"mount_path": str(self.directory)}}
            worker = PrivateWorkflowProcess(self.directory, workflow, language, self.manifest.deadline, cache_bytes=cache_bytes)
            if self.manifest.raster:
                if admission is None or cache_bytes is None:
                    raise PrivateFileError("PRIVATE_FILES_WORKFLOW_MISMATCH", 400)
                worker.submit(admission, int(self.manifest.tenant_id))
            else:
                worker.start()
            self.worker = worker

    def status(self, creator):
        with self._lock:
            self._admit(creator, active=False)
            report = self.worker.snapshot() if self.worker else {"status": "pending"}
            if report["status"] == "success" and not self._outputs and self.manifest.outputs and not self._cleaned:
                receipts = []
                for index, node in enumerate(self.manifest.outputs):
                    digest = hashlib.sha256()
                    with self.output_path(index).open("rb") as stream:
                        for data in iter(lambda: stream.read(64 * 1024), b""):
                            digest.update(data)
                        size = stream.tell()
                    receipts.append({"node_id": node, "size_bytes": str(size), "sha256": digest.hexdigest()})
                self._outputs = receipts
            return {"execution_id": self.manifest.execution_id, "attempt": self.manifest.attempt,
                    "scope_digest": self.manifest.scope_digest, "inputs": list(self._inputs),
                    "execution": report, "outputs": [dict(x) for x in self._outputs],
                    "cleanup_pending": self._closing and not self._cleaned}

    @contextmanager
    def open_output(self, creator, index: int):
        with self._lock:
            self._admit(creator)
            if type(index) is not int or not 0 <= index < len(self.manifest.outputs):
                raise PrivateFileError("PRIVATE_FILES_NOT_FOUND", 404)
            if self.status(creator)["execution"]["status"] != "success":
                raise PrivateFileError("PRIVATE_FILES_OUTPUT_UNAVAILABLE")
            stream = self.output_path(index).open("rb")
            self._active_transfers += 1
        try:
            yield stream
        finally:
            stream.close()
            with self._lock:
                self._active_transfers -= 1

    def professional_result(self, creator):
        with self._lock:
            self._admit(creator)
            if self.worker is None or self.worker.snapshot()["status"] != "success":
                raise PrivateFileError("PRIVATE_FILES_OUTPUT_UNAVAILABLE")
            path = self.directory / "professional-result.json"
            value = json.loads(path.read_bytes()) if not self.manifest.outputs and path.is_file() else None
            return {"execution_id": self.manifest.execution_id, "attempt": self.manifest.attempt,
                    "scope_digest": self.manifest.scope_digest, "available": value is not None, "result": value}

    def cleanup(self, creator):
        with self._lock:
            self._admit(creator, active=False)
            self._closing = True
            if self.worker:
                self.worker.cancel()
                if not self.worker.stopped():
                    return {"cleanup": "pending"}
            if self._active_transfers:
                return {"cleanup": "pending"}
            if not self._cleaned:
                try:
                    shutil.rmtree(self.directory)
                except OSError:
                    return {"cleanup": "pending", "error_code": "PRIVATE_FILES_CLEANUP_FAILED"}
                self._cleaned = True
            return {"cleanup": "passed"}
