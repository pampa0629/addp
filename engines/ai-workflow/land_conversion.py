"""Deterministic two-temporal farmland conversion review workflow.

This workflow consumes an authorized, user-confirmed candidate manifest and emits
an evidence-bearing pixel-coordinate GeoJSON. It deliberately does not infer a
legal land-use change from color alone. The execution is deterministic and keeps
the two source images, candidate identity, and review status in the result.
"""
from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path
from tempfile import NamedTemporaryFile
import shutil
from typing import Any
import json
import math

import numpy as np
from osgeo import gdal

from addp_common.workflow_access import (
    WorkflowAccessError,
    publish_target_file,
    require_source_plan,
    require_target_plan,
    stage_source_file,
)

gdal.UseExceptions()

SCHEMA = "addp.land_conversion_review.v1"
MAX_CANDIDATES = 256
MAX_IMAGE_PIXELS = 128 << 20


class LandConversionError(ValueError):
    """Invalid input or an unavailable evidence source."""


LAND_CONVERSION_OPERATORS = frozenset({"land_conversion_load", "land_conversion_review", "land_conversion_save"})


@dataclass(frozen=True)
class ReviewTask:
    id: str
    operator: str
    depends_on: tuple[str, ...]


DEFAULT_TASKS = (
    ReviewTask("load_confirmed_candidates", "candidate_load", ()),
    ReviewTask("dual_temporal_evidence_review", "land_conversion_review", ("load_confirmed_candidates",)),
    ReviewTask("save_review_result", "candidate_save", ("dual_temporal_evidence_review",)),
)


def _tasks(definition: dict[str, Any] | None) -> tuple[ReviewTask, ...]:
    if definition is None:
        return DEFAULT_TASKS
    raw = definition.get("tasks") if isinstance(definition, dict) else None
    if not isinstance(raw, list) or not raw:
        raise LandConversionError("workflow_def.tasks must be a non-empty array")
    result = []
    ids = set()
    for item in raw:
        if not isinstance(item, dict) or not isinstance(item.get("id"), str):
            raise LandConversionError("workflow task must have a string id")
        task_id = item["id"]
        if task_id in ids:
            raise LandConversionError("duplicate workflow task id")
        ids.add(task_id)
        deps = item.get("depends_on")
        if not isinstance(deps, list) or not all(isinstance(d, str) for d in deps):
            raise LandConversionError("workflow task depends_on must be a string array")
        result.append(ReviewTask(task_id, item.get("operator"), tuple(deps)))
    expected = {task.id: task for task in DEFAULT_TASKS}
    actual = {task.id: task for task in result}
    if set(actual) != set(expected) or any(
        actual[key].operator != expected[key].operator or actual[key].depends_on != expected[key].depends_on
        for key in expected
    ):
        raise LandConversionError("invalid land conversion workflow shape")
    _topological_order(result)
    return tuple(result)


def _topological_order(tasks: list[ReviewTask] | tuple[ReviewTask, ...]) -> list[str]:
    by_id = {task.id: task for task in tasks}
    if len(by_id) != len(tasks):
        raise LandConversionError("duplicate workflow task id")
    for task in tasks:
        if any(dep not in by_id for dep in task.depends_on):
            raise LandConversionError("workflow dependency does not exist")
    visiting: set[str] = set()
    visited: set[str] = set()
    order: list[str] = []

    def visit(task_id: str):
        if task_id in visiting:
            raise LandConversionError("workflow contains a cycle")
        if task_id in visited:
            return
        visiting.add(task_id)
        for dep in by_id[task_id].depends_on:
            visit(dep)
        visiting.remove(task_id)
        visited.add(task_id)
        order.append(task_id)

    for task in tasks:
        visit(task.id)
    return order


def _number(value: Any, name: str) -> float:
    if isinstance(value, bool) or not isinstance(value, (int, float)) or not math.isfinite(value):
        raise LandConversionError(f"{name} must be a finite number")
    return float(value)


def _bbox(candidate: dict[str, Any], width: int, height: int) -> tuple[int, int, int, int]:
    raw = candidate.get("image_pixel_bbox")
    if not isinstance(raw, list) or len(raw) != 4:
        raise LandConversionError("candidate image_pixel_bbox must have four values")
    values = [_number(value, "image_pixel_bbox") for value in raw]
    if any(value != int(value) for value in values):
        raise LandConversionError("candidate image_pixel_bbox must use integer pixels")
    x1, y1, x2, y2 = map(int, values)
    if not (0 <= x1 < x2 <= width and 0 <= y1 < y2 <= height):
        raise LandConversionError("candidate image_pixel_bbox is outside the source image")
    return x1, y1, x2, y2


def _resolve(path_value: Any, allowed_root: Path | None) -> Path:
    if not isinstance(path_value, str) or not path_value:
        raise LandConversionError("image path must be a non-empty string")
    path = Path(path_value).expanduser().resolve()
    if allowed_root is not None:
        root = allowed_root.expanduser().resolve()
        try:
            path.relative_to(root)
        except ValueError:
            raise LandConversionError("image path is outside the authorized root") from None
    if not path.is_file():
        raise LandConversionError("image source is unavailable")
    return path


def _open_rgb(path: Path):
    dataset = gdal.Open(str(path), gdal.GA_ReadOnly)
    if dataset is None or dataset.RasterCount < 3:
        raise LandConversionError("source image must contain at least three RGB bands")
    if dataset.RasterXSize * dataset.RasterYSize > MAX_IMAGE_PIXELS:
        raise LandConversionError("source image is too large")
    return dataset


def _window_stats(dataset, bbox: tuple[int, int, int, int]) -> dict[str, Any]:
    x1, y1, x2, y2 = bbox
    width, height = x2 - x1, y2 - y1
    bands = dataset.ReadAsArray(x1, y1, width, height, band_list=[1, 2, 3])
    if bands is None or bands.shape[0] < 3:
        raise LandConversionError("failed to read source image window")
    rgb = bands[:3].astype(np.float32)
    finite = np.isfinite(rgb).all(axis=0)
    if not finite.any():
        raise LandConversionError("source image window contains no valid pixels")
    values = rgb[:, finite]
    gray = values.mean(axis=0)
    return {
        "bbox_width": width,
        "bbox_height": height,
        "valid_pixel_count": int(finite.sum()),
        "mean_rgb": [round(float(v), 3) for v in values.mean(axis=1)],
        "mean_brightness": round(float(gray.mean()), 3),
        "brightness_stddev": round(float(gray.std()), 3),
    }


def _feature(candidate: dict[str, Any], early: Path, late: Path, early_stats: dict[str, Any], late_stats: dict[str, Any]):
    x1, y1, x2, y2 = map(int, candidate["image_pixel_bbox"])
    props = {
        "dataset": candidate.get("dataset"),
        "candidate_id": candidate.get("candidate_id"),
        "suspected_type": candidate.get("suspected_type") or candidate.get("type"),
        "confidence": candidate.get("confidence"),
        "review_status": candidate.get("review_status"),
        "user_confirmation": candidate.get("user_confirmation"),
        "formal_geospatial": False,
        "early_image": str(early),
        "late_image": str(late),
        "early_window": early_stats,
        "late_window": late_stats,
        "evidence_policy": "candidate_preserved_for_review",
    }
    return {
        "type": "Feature",
        "properties": props,
        "geometry": {"type": "Polygon", "coordinates": [[[x1, y1], [x2, y1], [x2, y2], [x1, y2], [x1, y1]]]},
    }


def execute_land_conversion_workflow(
    manifest: dict[str, Any],
    output_path: str | Path,
    *,
    workflow_def: dict[str, Any] | None = None,
    allowed_root: str | Path | None = None,
) -> dict[str, Any]:
    """Execute the deterministic review DAG and atomically write GeoJSON output."""
    tasks = _tasks(workflow_def)
    if not isinstance(manifest, dict) or not manifest.get("schema", "").startswith("addp.land_conversion"):
        raise LandConversionError("invalid land conversion manifest schema")
    if manifest.get("status") not in {"user_confirmed", "suspected_pending"}:
        raise LandConversionError("manifest must be user_confirmed or suspected_pending")
    candidates = manifest.get("candidates")
    if not isinstance(candidates, list) or not candidates or len(candidates) > MAX_CANDIDATES:
        raise LandConversionError("manifest candidates must be a non-empty bounded array")
    root = Path(allowed_root).expanduser().resolve() if allowed_root is not None else None
    features = []
    for candidate in candidates:
        if not isinstance(candidate, dict):
            raise LandConversionError("candidate must be an object")
        early = _resolve(candidate.get("early_image"), root)
        late = _resolve(candidate.get("late_image"), root)
        early_ds = _open_rgb(early)
        late_ds = _open_rgb(late)
        early_bbox = _bbox(candidate, early_ds.RasterXSize, early_ds.RasterYSize)
        late_bbox = _bbox(candidate, late_ds.RasterXSize, late_ds.RasterYSize)
        if early_bbox != late_bbox:
            raise LandConversionError("candidate pixel bbox differs between temporal images")
        early_stats = _window_stats(early_ds, early_bbox)
        late_stats = _window_stats(late_ds, late_bbox)
        features.append(_feature(candidate, early, late, early_stats, late_stats))
        early_ds = None
        late_ds = None
    result = {
        "type": "FeatureCollection",
        "name": "用户确认耕地占用候选_全景像素坐标",
        "properties": {
            "schema": SCHEMA,
            "workflow_tasks": [task.id for task in tasks],
            "workflow_status": "success",
            "candidate_count": len(features),
            "coordinate_reference": "panorama_pixel",
            "crs": None,
            "formal_geospatial": False,
            "evidence_policy": "candidate_preserved_for_review",
        },
        "features": features,
    }
    destination = Path(output_path).expanduser().resolve()
    destination.parent.mkdir(parents=True, exist_ok=True)
    with NamedTemporaryFile("w", encoding="utf-8", dir=destination.parent, delete=False) as temporary:
        json.dump(result, temporary, ensure_ascii=False, indent=2)
        temporary.write("\n")
        temporary_path = Path(temporary.name)
    temporary_path.replace(destination)
    return {"status": "success", "task_order": [task.id for task in tasks], "candidate_count": len(features), "output": str(destination)}


def execute_manifest_file(manifest_path: str | Path, output_path: str | Path, *, workflow_path: str | Path | None = None,
                          allowed_root: str | Path | None = None) -> dict[str, Any]:
    manifest = json.loads(Path(manifest_path).read_text(encoding="utf-8"))
    workflow = json.loads(Path(workflow_path).read_text(encoding="utf-8")) if workflow_path else None
    return execute_land_conversion_workflow(manifest, output_path, workflow_def=workflow, allowed_root=allowed_root)


def is_land_conversion_workflow(definition: Any) -> bool:
    """Return whether a definition is the fixed, three-step land conversion DAG."""
    if not isinstance(definition, dict) or not isinstance(definition.get("tasks"), list):
        return False
    return {task.get("operator") for task in definition["tasks"] if isinstance(task, dict)} == LAND_CONVERSION_OPERATORS


def validate_land_conversion_workflow(definition: dict[str, Any], runtime: dict[str, Any]) -> tuple[list[dict[str, Any]], Path]:
    """Validate the public access-plan contract for the land conversion DAG.

    The allowed root is bound by the trusted runtime envelope. It is never read
    from a workflow parameter, which prevents a user-authored DAG from widening
    the image source scope.
    """
    from addp_common.workflow_runtime import validate_execution_authorization, validate_workflow_def

    effects = {name: ["read"] for name in ("land_conversion_load", "land_conversion_review")}
    effects["land_conversion_save"] = ["write"]
    validate_execution_authorization(definition, operator_effects=effects, runtime=runtime)
    tasks = validate_workflow_def(definition, operator_ids=effects)
    by_id = {task["id"]: task for task in tasks}
    expected = {
        "load_confirmed_candidates": ("land_conversion_load", ()),
        "dual_temporal_evidence_review": ("land_conversion_review", ("load_confirmed_candidates",)),
        "save_review_result": ("land_conversion_save", ("dual_temporal_evidence_review",)),
    }
    if set(by_id) != set(expected) or any(
        by_id[key]["operator"] != operator or tuple(by_id[key]["depends_on"]) != deps
        for key, (operator, deps) in expected.items()
    ):
        raise LandConversionError("invalid land conversion workflow shape")
    binding = runtime.get("land_conversion_execution")
    if not isinstance(binding, dict) or set(binding) != {"allowed_root"}:
        raise LandConversionError("runtime.land_conversion_execution.allowed_root is required")
    root = Path(binding["allowed_root"]).expanduser().resolve()
    if not root.is_dir():
        raise LandConversionError("land conversion allowed root is unavailable")
    load_plan = by_id["load_confirmed_candidates"]["params"].get("access_plan")
    save_plan = by_id["save_review_result"]["params"].get("access_plan")
    try:
        source = require_source_plan({"access_plan": load_plan})["source"]
        target = require_target_plan({"access_plan": save_plan})["target"]
    except WorkflowAccessError as exc:
        raise LandConversionError("invalid land conversion access plan") from exc
    if source.get("kind") != "file" or source.get("format") not in {"json", "geojson"}:
        raise LandConversionError("land conversion manifest must be a JSON file")
    if target.get("kind") != "file" or target.get("format") != "geojson" or target.get("write_mode") != "create":
        raise LandConversionError("land conversion output must be a create-only GeoJSON file")
    for resource in (source, target):
        access = resource.get("access")
        if isinstance(access, dict) and access.get("method") == "mounted_path":
            try:
                Path(access["path"]).expanduser().resolve().relative_to(root)
            except (KeyError, TypeError, ValueError):
                raise LandConversionError("land conversion access path is outside the authorized root") from None
    return tasks, root


class LandConversionPipeline:
    """Standard WorkflowRunner adapter for the deterministic review DAG."""

    def __init__(self, runtime: dict[str, Any], workspace: Path):
        self.runtime = runtime
        self.workspace = workspace

    def execute(self, workflow_def: dict[str, Any], input_data=None, progress=None):
        if input_data not in (None, {}):
            raise LandConversionError("land conversion workflow does not accept arbitrary input_data")
        from addp_common.workflow_runtime import WorkflowRunner

        tasks, allowed_root = validate_land_conversion_workflow(workflow_def, self.runtime)
        by_id = {task["id"]: task for task in tasks}
        source_plan = by_id["load_confirmed_candidates"]["params"]["access_plan"]
        target_plan = by_id["save_review_result"]["params"]["access_plan"]
        review_path = self.workspace / "land-conversion-review.geojson"

        def invoke(name, params):
            if name == "land_conversion_load":
                path = stage_source_file(source_plan, self.workspace / "manifest", max_bytes=16 << 20)
                try:
                    manifest = json.loads(path.read_text(encoding="utf-8"))
                except (OSError, UnicodeDecodeError, json.JSONDecodeError) as exc:
                    raise LandConversionError("land conversion manifest is not valid UTF-8 JSON") from exc
                return manifest
            if name == "land_conversion_review":
                execute_land_conversion_workflow(params["manifest"], review_path, allowed_root=allowed_root)
                body = json.loads(review_path.read_text(encoding="utf-8"))
                return {"__ports__": {"reviewed": review_path, "result": {
                    "status": body["properties"]["workflow_status"],
                    "candidate_count": body["properties"]["candidate_count"],
                    "coordinate_reference": body["properties"]["coordinate_reference"],
                }}}
            if name == "land_conversion_save":
                receipt = publish_target_file(params["reviewed"], target_plan)
                return {"uploaded_files": receipt["uploaded_files"], "uploaded_bytes": receipt["uploaded_bytes"],
                        "content_type": receipt["content_type"]}
            raise LandConversionError("unsupported land conversion operator")

        def project(value):
            if isinstance(value, dict) and "candidates" in value and "schema" in value:
                return {"schema": value.get("schema"), "status": value.get("status"),
                        "candidate_count": len(value.get("candidates", []))}
            if isinstance(value, dict) and "reviewed" in value and "result" in value:
                return value["result"]
            return value

        runner = WorkflowRunner(LAND_CONVERSION_OPERATORS, invoke, result_projector=project)
        try:
            return runner.execute(workflow_def, progress=progress)
        finally:
            shutil.rmtree(self.workspace, ignore_errors=True)
