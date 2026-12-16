"""AI Workflow computation over backend-approved plans and an execution-bound predictor."""
from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path
from tempfile import TemporaryDirectory
from time import monotonic
from typing import Callable

import numpy as np
from osgeo import gdal
from addp_common.workflow_access import (
    WorkflowAccessError, WorkflowTargetExistsError, publish_target_file,
    require_source_plan, require_target_plan, stage_source_file,
)
from addp_common.workflow_runtime import (
    WorkflowExecutionError, WorkflowRunner, WorkflowValidationError,
    validate_execution_authorization, validate_workflow_def,
)
from segmentation import Model, open_rgb, segment, valid_threshold

gdal.UseExceptions()


def operators(language="zh-cn"):
    def tr(zh, en):
        return en if language == "en" else zh

    def param(name, kind, text, *, required=True, **options):
        return dict(name=name, type=kind, required=required, description=text, **options)

    def spec(key, title, effect, params, output):
        group = tr("智能识别", "Image recognition")
        return dict(id=key, name=key, engine_type="ai_workflow", display_name=title,
                    category=group, category_path=[group], description=title,
                    execution_modes=["workflow"], effects=[effect], parameters=params,
                    output_ports=[dict(name="result", type=output, is_default=True)])

    def segmentation(key, title):
        return spec(key, title, "read", [
            param("image", "raster", tr("输入影像", "Input image"), param_type="input"),
            param("model_profile_id", "string", tr("分割模型档案", "Segmentation model profile")),
            param("scale", "integer", tr("采样倍率（1、2 或 4）", "Downsampling factor (1, 2 or 4)"),
                  required=False, default=1, min=1, max=4),
            param("threshold", "float", tr("前景概率阈值，留空沿用模型设置", "Foreground threshold, defaults to model setting"), required=False),
        ], "raster")

    return [
        spec("raster_load", tr("读取 RGB GeoTIFF", "Read RGB GeoTIFF"), "read", [
            param("access_plan", "object", tr("单文件源读取计划", "Single-file read plan")),
        ], "raster"),
        segmentation("semantic_segment", tr("影像语义分割", "Semantic segmentation")),
        segmentation("instance_segment", tr("影像实例分割", "Instance segmentation")),
        spec("raster_save", tr("新建分割 GeoTIFF", "Create segmentation GeoTIFF"), "write", [
            param("input_raster", "raster", tr("分割栅格", "Segmentation raster"), param_type="input"),
            param("access_plan", "object", tr("新建目标计划", "Target creation plan")),
        ], "object"),
    ]


@dataclass(frozen=True)
class Execution:
    """Produced by the trusted dispatcher, never deserialized from a workflow."""
    tenant_id: int
    authorization_id: int
    model: Model
    source_plan: dict
    target_plan: dict
    check: Callable[[], None]
    predict: Callable[[Model, bytes], tuple[Model, np.ndarray]]
    scale: int = 1
    threshold: float | None = None


def validate(definition, runtime, execution):
    specs = {op["id"]: op for op in operators()}
    validate_execution_authorization(definition, runtime=runtime,
                                     operator_effects={key: spec["effects"] for key, spec in specs.items()})
    tasks = validate_workflow_def(definition, operator_ids=specs)
    by_op = {task["operator"]: task for task in tasks}
    segment_op = "instance_segment" if execution.model.instance else "semantic_segment"
    if len(tasks) != 3 or set(by_op) != {"raster_load", segment_op, "raster_save"}:
        raise WorkflowValidationError("expected one read, segment and save")
    for key, task in by_op.items():
        params = set(task["params"])
        fields = specs[key]["parameters"]
        if not {p["name"] for p in fields if p["required"]} <= params <= {p["name"] for p in fields}:
            raise WorkflowValidationError("invalid parameters")
    load, infer, save = by_op["raster_load"], by_op[segment_op], by_op["raster_save"]
    for task, field, parent in ((infer, "image", load), (save, "input_raster", infer)):
        ref = task["params"][field]
        if ref not in ({"$ref": parent["id"]}, {"$ref": parent["id"], "port": "result"}):
            raise WorkflowValidationError("incorrect raster connection")
    params = infer["params"]
    scale = params.get("scale", 1)
    if (type(scale) is not int or scale not in (1, 2, 4)
            or not valid_threshold(params.get("threshold", execution.model.threshold))):
        raise WorkflowValidationError("invalid inference parameters")
    if (runtime["tenant_id"] != execution.tenant_id or runtime["execution_authorization"]["id"] != execution.authorization_id
            or scale != execution.scale or params.get("threshold") != execution.threshold
            or params["model_profile_id"] != execution.model.profile_id
            or load["params"]["access_plan"] != execution.source_plan
            or save["params"]["access_plan"] != execution.target_plan):
        raise PermissionError
    execution.model.validate()
    try:
        source = require_source_plan(load["params"])["source"]
        target = require_target_plan(save["params"])["target"]
    except WorkflowAccessError:
        raise WorkflowValidationError("invalid access plan") from None
    if (source["format"] != "tiff" or source.get("related_files") or target["format"] != "tiff"
            or target["kind"] != "file" or target["write_mode"] != "create"
            or target["access"]["method"] != "mounted_path"
            or Path(target["access"]["path"]).name != target["name"]
            or Path(target["name"]).suffix.lower() not in (".tif", ".tiff")):
        raise WorkflowValidationError("expected single TIFF and create-only mounted TIFF destination")


class Pipeline:
    def __init__(self, execution: Execution, runtime, language="zh-cn", deadline=None):
        self.execution = execution
        self.runtime = runtime
        self.language = language
        self.deadline = deadline

    def check(self):
        if self.deadline is not None and monotonic() >= self.deadline:
            raise TimeoutError
        self.execution.check()

    def execute(self, workflow_def, input_data=None, progress=None):
        if input_data:
            raise WorkflowValidationError("unexpected workflow input")
        validate(workflow_def, self.runtime, self.execution)
        ctx = self.execution
        model = ctx.model
        facts = {}

        def invoke(name, params):
            self.check()
            if name == "raster_load":
                path = stage_source_file(ctx.source_plan, folder, max_bytes=512 << 20)
                source = open_rgb(path)
                width, height = source.RasterXSize, source.RasterYSize
                if width * height > 128 << 20:
                    raise ValueError("image too large")
                facts.update(width=width, height=height)
                return source
            if name in ("semantic_segment", "instance_segment"):
                scale = params.get("scale", 1)
                threshold = params.get("threshold", model.threshold)
                output, count = segment(params["image"], folder, model, scale, threshold, ctx.predict, self.check)
                facts.update(model_profile_id=model.profile_id, profile_version=model.profile_version,
                             deployment_id=model.deployment_id, digest=model.digest, label=model.label,
                             scale=scale, threshold=threshold, window_count=count, window_size=model.width,
                             step=model.step, device="cpu", nodata=-1 if model.instance else 255)
                if model.instance:
                    facts.update(marker=model.instance.marker, marker_threshold=model.instance.threshold,
                                 min_pixels=model.instance.min_pixels)
                return output
            receipt = publish_target_file(params["input_raster"], ctx.target_plan)
            return dict(facts, uploaded_files=receipt["uploaded_files"], uploaded_bytes=receipt["uploaded_bytes"])

        def project(value):
            return value if isinstance(value, dict) else dict(facts)

        runner = WorkflowRunner({op["id"] for op in operators()}, invoke, result_projector=project)
        try:
            with TemporaryDirectory(prefix="addp-ai-") as workspace:
                folder = Path(workspace)
                return runner.execute(workflow_def, progress=progress)
        except WorkflowExecutionError as exc:
            conflict = exc.error_code == "TARGET_ALREADY_EXISTS"
            if self.language == "en":
                message = "Target already exists" if conflict else "Image processing failed"
            else:
                message = "目标已存在" if conflict else "影像处理失败"
            raise WorkflowExecutionError(message, error_code=exc.error_code,
                                         all_results=exc.all_results, task_order=exc.task_order) from None
