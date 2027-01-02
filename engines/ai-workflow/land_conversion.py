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
    ReviewTask("load_confirmed_candidates", "land_conversion_load", ()),
    ReviewTask("dual_temporal_evidence_review", "land_conversion_review", ("load_confirmed_candidates",)),
    ReviewTask("save_review_result", "land_conversion_save", ("dual_temporal_evidence_review",)),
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
        if not task_id.strip() or task_id != task_id.strip() or task_id in ids:
            raise LandConversionError("invalid or duplicate workflow task id")
        ids.add(task_id)
        deps = item.get("depends_on")
        if not isinstance(deps, list) or not all(isinstance(d, str) for d in deps):
            raise LandConversionError("workflow task depends_on must be a string array")
        result.append(ReviewTask(task_id, item.get("operator"), tuple(deps)))
    by_operator = {task.operator: task for task in result if isinstance(task.operator, str)}
    if len(result) != 3 or set(by_operator) != LAND_CONVERSION_OPERATORS:
        raise LandConversionError("invalid land conversion workflow shape")
    load, review, save = (by_operator[step.operator] for step in DEFAULT_TASKS)
    if load.depends_on or review.depends_on != (load.id,) or save.depends_on != (review.id,):
        raise LandConversionError("invalid land conversion workflow shape")
    return load, review, save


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
    rgb = bands[:3]
    finite = np.isfinite(rgb).all(axis=0)
    if not finite.any():
        raise LandConversionError("source image window contains no valid pixels")
    values = rgb[:, finite]
    gray = values.mean(axis=0, dtype=np.float64)
    return {
        "bbox_width": width,
        "bbox_height": height,
        "valid_pixel_count": int(finite.sum()),
        "mean_rgb": [round(float(v), 3) for v in values.mean(axis=1, dtype=np.float64)],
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
        "evidence_grade": candidate.get("evidence_grade"),
        "priority": candidate.get("priority"),
        "note": candidate.get("note"),
        "formal_enforcement": False,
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
    if (not isinstance(manifest, dict) or not isinstance(manifest.get("schema"), str)
            or not manifest["schema"].startswith("addp.land_conversion")):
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
        if (early_ds.RasterXSize, early_ds.RasterYSize) != (late_ds.RasterXSize, late_ds.RasterYSize):
            raise LandConversionError("temporal images have different pixel dimensions")
        bbox = _bbox(candidate, early_ds.RasterXSize, early_ds.RasterYSize)
        early_stats = _window_stats(early_ds, bbox)
        late_stats = _window_stats(late_ds, bbox)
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
    tasks = definition["tasks"]
    return (len(tasks) == 3 and all(isinstance(task, dict) and isinstance(task.get("operator"), str)
                                   for task in tasks)
            and {task["operator"] for task in tasks} == LAND_CONVERSION_OPERATORS)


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
    load, review, save = (by_id[step.id] for step in _tasks({"tasks": tasks}))

    def refers_to(value, parent):
        return value in ({"$ref": parent["id"]}, {"$ref": parent["id"], "port": "result"})

    if (set(load["params"]) != {"access_plan"} or set(review["params"]) != {"manifest"}
            or set(save["params"]) != {"reviewed", "access_plan"}
            or not refers_to(review["params"]["manifest"], load)
            or not refers_to(save["params"]["reviewed"], review)):
        raise LandConversionError("invalid land conversion workflow parameters")
    binding = runtime.get("land_conversion_execution")
    if (not isinstance(binding, dict) or set(binding) != {"allowed_root"}
            or not isinstance(binding["allowed_root"], str) or not Path(binding["allowed_root"]).is_absolute()):
        raise LandConversionError("runtime.land_conversion_execution.allowed_root is required")
    root = Path(binding["allowed_root"]).expanduser().resolve()
    if not root.is_dir():
        raise LandConversionError("land conversion allowed root is unavailable")
    load_plan = load["params"]["access_plan"]
    save_plan = save["params"]["access_plan"]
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
    return [load, review, save], root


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
        load, _, save = tasks
        source_plan = load["params"]["access_plan"]
        target_plan = save["params"]["access_plan"]
        review_path = self.workspace / "land-conversion-review.geojson"

        summary = {}

        def invoke(name, params):
            if name == "land_conversion_load":
                path = stage_source_file(source_plan, self.workspace / "manifest", max_bytes=16 << 20)
                try:
                    manifest = json.loads(path.read_text(encoding="utf-8"))
                except (OSError, UnicodeDecodeError, json.JSONDecodeError) as exc:
                    raise LandConversionError("land conversion manifest is not valid UTF-8 JSON") from exc
                return manifest
            if name == "land_conversion_review":
                result = execute_land_conversion_workflow(params["manifest"], review_path, allowed_root=allowed_root,
                                                          workflow_def=workflow_def)
                summary.update(status=result["status"], candidate_count=result["candidate_count"],
                               coordinate_reference="panorama_pixel")
                return review_path
            if name == "land_conversion_save":
                receipt = publish_target_file(params["reviewed"], target_plan)
                return {"uploaded_files": receipt["uploaded_files"], "uploaded_bytes": receipt["uploaded_bytes"],
                        "content_type": receipt["content_type"]}
            raise LandConversionError("unsupported land conversion operator")

        def project(value):
            if isinstance(value, dict) and "candidates" in value and "schema" in value:
                return {"schema": value.get("schema"), "status": value.get("status"),
                        "candidate_count": len(value.get("candidates", []))}
            if value == review_path:
                return summary
            return value

        runner = WorkflowRunner(LAND_CONVERSION_OPERATORS, invoke, result_projector=project)
        try:
            return runner.execute(workflow_def, progress=progress)
        finally:
            shutil.rmtree(self.workspace, ignore_errors=True)
