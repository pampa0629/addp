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
from building_review import review
from detection import Box, DetectionModel, detect, ground_scale
from partitions import Partition
from segmentation import PROMPT_TARGETS, Model, PromptModel, open_rgb, segment, valid_threshold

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
        threshold = (tr("面内平均建筑分数阈值，留空沿用模型设置", "Mean building score threshold, defaults to model setting")
                     if key == "building_review" else tr("前景概率阈值，留空沿用模型设置", "Foreground threshold, defaults to model setting"))
        fields = [
            param("image", "raster", tr("输入影像", "Input image"), param_type="input"),
            param("model_profile_id", "string", tr("分割模型档案", "Segmentation model profile")),
            param("scale", "integer", tr("采样倍率（1、2 或 4）", "Downsampling factor (1, 2 or 4)"),
                  required=False, default=1, min=1, max=4),
            param("threshold", "float", threshold, required=False),
        ]
        if key == "prompt_segment":
            fields[1]["description"] = tr("批量分割档案", "Batch segmentation profile")
            fields[3] = param("target", "string", tr("地物类别", "Target class"), enum=list(PROMPT_TARGETS))
        if key == "oriented_object_detect":
            fields[2].pop("default")
            fields.append(param("window_m", "float", tr("目标窗口边长（米）", "Target window side (metres)"),
                                required=False, min=1))
            fields[1]["description"] = tr("旋转目标检测档案", "Oriented detection profile")
            fields[3]["description"] = tr("最低分数，不低于模型阈值", "Minimum score, at least the model threshold")
        if key in ("instance_segment", "oriented_object_detect"):
            fields.append(param("multi_view", "boolean", tr("多尺度、多方向", "Multiple scales and orientations"),
                                required=False, default=False))
        if key != "building_review":
            fields.extend([
                param("partition_count", "integer", tr("分区总数", "Partition count"), required=False, min=2, max=64),
                param("partition_index", "integer", tr("分区序号", "Partition index"), required=False, min=1, max=64),
            ])
        if key == "oriented_object_detect":
            fields.append(param("candidates", "vector", tr("上一区累计候选", "Previous cumulative candidates"),
                                required=False, param_type="input"))
            return spec(key, title, "read", fields, "vector")
        if key == "building_review":
            fields.append(param("candidates", "vector", tr("候选面", "Candidate polygons"), param_type="input"))
            return spec(key, title, "read", fields, "vector")
        fields.append(param("previous", "raster", tr("上一区分割状态", "Previous segmentation checkpoint"),
                            required=False, param_type="input"))
        return spec(key, title, "read", fields, "raster")

    return [
        spec("raster_load", tr("读取 RGB GeoTIFF", "Read RGB GeoTIFF"), "read", [
            param("access_plan", "object", tr("单文件源读取计划", "Single-file read plan")),
        ], "raster"),
        spec("partition_load", tr("读取分割续算文件", "Read segmentation checkpoint"), "read", [
            param("access_plan", "object", tr("单文件源读取计划", "Single-file read plan")),
        ], "raster"),
        segmentation("semantic_segment", tr("影像语义分割", "Semantic segmentation")),
        segmentation("prompt_segment", tr("按地物类别分割", "Segment by land cover class")),
        segmentation("instance_segment", tr("影像实例分割", "Instance segmentation")),
        segmentation("oriented_object_detect", tr("旋转目标检测", "Oriented object detection")),
        spec("candidate_load", tr("读取候选面 GeoJSON", "Read candidate GeoJSON"), "read", [
            param("access_plan", "object", tr("单文件源读取计划", "Single-file read plan")),
        ], "vector"),
        segmentation("building_review", tr("建筑候选复核", "Review building candidates")),
        spec("candidate_save", tr("新建候选面 GeoJSON", "Create candidate GeoJSON"), "write", [
            param("reviewed", "vector", tr("检测或复核结果", "Detected or reviewed candidates"), param_type="input"),
            param("access_plan", "object", tr("新建目标计划", "Target creation plan")),
        ], "object"),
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
    model: Model | DetectionModel | PromptModel
    source_plan: dict
    target_plan: dict
    check: Callable[[], None]
    predict: Callable[[Model | DetectionModel | PromptModel, bytes], tuple[Model | DetectionModel | PromptModel, np.ndarray | list[Box]]]
    scale: int = 1
    threshold: float | None = None
    candidate_plan: dict | None = None
    multi_view: bool = False
    window_m: float | None = None
    partition: Partition | None = None
    previous_plan: dict | None = None


def inference_partition(params):
    if "partition_count" not in params and "partition_index" not in params:
        return None
    part = Partition(params.get("partition_index"), params.get("partition_count"))
    try:
        part.validate()
    except ValueError:
        raise WorkflowValidationError("invalid partition") from None
    return part


def workflow_shape(tasks, instance, detection=False, prompt=False):
    by_op = {task["operator"]: task for task in tasks}
    op, save = ("instance_segment" if instance else "semantic_segment"), "raster_save"
    expected = {"raster_load"}
    if prompt:
        if instance or detection:
            raise WorkflowValidationError("incompatible inference modes")
        op = "prompt_segment"
    elif detection:
        if instance:
            raise WorkflowValidationError("incompatible inference modes")
        op, save = "oriented_object_detect", "candidate_save"
    elif "building_review" in by_op and not instance:
        expected.add("candidate_load")
        op, save = "building_review", "candidate_save"
    if op in by_op and op != "building_review":
        params = by_op[op]["params"]
        part = inference_partition(params)
        resume = part is not None and part.index > 1
        port, loader = ("candidates", "candidate_load") if detection else ("previous", "partition_load")
        if (port in params) != resume:
            raise WorkflowValidationError("incorrect partition input")
        if resume:
            expected.add(loader)
    expected.update((op, save))
    if len(tasks) != len(expected) or set(by_op) != expected:
        raise WorkflowValidationError("invalid recognition workflow")
    return by_op, op, save


def validate(definition, runtime, execution):
    specs = {op["id"]: op for op in operators()}
    validate_execution_authorization(definition, runtime=runtime,
                                     operator_effects={key: spec["effects"] for key, spec in specs.items()})
    tasks = validate_workflow_def(definition, operator_ids=specs)
    detecting = isinstance(execution.model, DetectionModel)
    by_op, segment_op, save_op = workflow_shape(
        tasks, not detecting and execution.model.instance, detecting, isinstance(execution.model, PromptModel))
    vector = save_op == "candidate_save"
    with_candidates = "candidate_load" in by_op
    if segment_op == "building_review" and execution.model.label != "building":
        raise WorkflowValidationError("expected a building foreground model")
    for key, task in by_op.items():
        params = set(task["params"])
        fields = specs[key]["parameters"]
        if not {p["name"] for p in fields if p["required"]} <= params <= {p["name"] for p in fields}:
            raise WorkflowValidationError("invalid parameters")
    load, infer, save = by_op["raster_load"], by_op[segment_op], by_op[save_op]
    links = [(infer, "image", load), (save, "reviewed" if vector else "input_raster", infer)]
    if with_candidates:
        links.append((infer, "candidates", by_op["candidate_load"]))
    if "partition_load" in by_op:
        links.append((infer, "previous", by_op["partition_load"]))
    for task in tasks:
        if set(task["depends_on"]) != {p["id"] for child, _, p in links if child is task}:
            raise WorkflowValidationError("incorrect dependencies")
    for task, field, parent in links:
        ref = task["params"][field]
        if ref not in ({"$ref": parent["id"]}, {"$ref": parent["id"], "port": "result"}):
            raise WorkflowValidationError("incorrect source connection")
    params = infer["params"]
    if segment_op == "prompt_segment" and params["target"] != execution.model.label:
        raise PermissionError
    window_m = params.get("window_m")
    if "window_m" in params and ("scale" in params or type(window_m) not in (int, float)
                                  or not 1 <= window_m < float("inf")):
        raise WorkflowValidationError("invalid ground window")
    if window_m != execution.window_m or inference_partition(params) != execution.partition:
        raise PermissionError
    scale = params.get("scale", 1)
    multi_view = params.get("multi_view", False)
    if (type(multi_view) is not bool or type(scale) is not int or scale not in (1, 2, 4)
            or not valid_threshold(params.get("threshold", execution.model.threshold))
            or detecting and params.get("threshold", execution.model.threshold) < execution.model.threshold):
        raise WorkflowValidationError("invalid inference parameters")
    if (runtime["tenant_id"] != execution.tenant_id or runtime["execution_authorization"]["id"] != execution.authorization_id
            or multi_view is not execution.multi_view or scale != execution.scale or params.get("threshold") != execution.threshold
            or params["model_profile_id"] != execution.model.profile_id
            or load["params"]["access_plan"] != execution.source_plan
            or (by_op["candidate_load"]["params"]["access_plan"] if with_candidates else None) != execution.candidate_plan
            or (by_op["partition_load"]["params"]["access_plan"] if "partition_load" in by_op else None) != execution.previous_plan
            or save["params"]["access_plan"] != execution.target_plan):
        raise PermissionError
    execution.model.validate()
    try:
        source = require_source_plan(load["params"])["source"]
        if with_candidates:
            candidate = require_source_plan(by_op["candidate_load"]["params"])["source"]
            if candidate["format"] != "geojson" or candidate.get("related_files"):
                raise WorkflowValidationError("expected a single GeoJSON")
        if "partition_load" in by_op:
            previous = require_source_plan(by_op["partition_load"]["params"])["source"]
            if previous["format"] != "tiff" or previous.get("related_files"):
                raise WorkflowValidationError("expected one segmentation checkpoint")
        target = require_target_plan(save["params"])["target"]
    except WorkflowAccessError:
        raise WorkflowValidationError("invalid access plan") from None
    if (source["format"] != "tiff" or source.get("related_files") or target["format"] != ("geojson" if vector else "tiff")
            or target["kind"] != "file" or target["write_mode"] != "create"
            or target["access"]["method"] != "mounted_path"
            or Path(target["access"]["path"]).name != target["name"]
            or Path(target["name"]).suffix.lower() not in ((".geojson",) if vector else (".tif", ".tiff"))):
        raise WorkflowValidationError("invalid source or create-only destination")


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
            if name == "partition_load":
                return stage_source_file(ctx.previous_plan, folder / "previous", max_bytes=512 << 20)
            if name == "candidate_load":
                return stage_source_file(ctx.candidate_plan, folder / "candidates", max_bytes=16 << 20)
            if name in ("semantic_segment", "prompt_segment", "instance_segment", "building_review", "oriented_object_detect"):
                scale = params.get("scale", 1)
                if name == "oriented_object_detect" and ctx.window_m is not None:
                    scale, gsd = ground_scale(params["image"], model.width, ctx.window_m)
                    facts.update(window_m=ctx.window_m, gsd_m=gsd, effective_window_m=gsd * scale * model.width)
                threshold = params.get("threshold", model.threshold)
                args = folder, model, scale, threshold, ctx.predict, self.check
                if name == "oriented_object_detect":
                    output, count, summary = detect(
                        params["image"], *args, multi_view=ctx.multi_view, partition=ctx.partition,
                        previous=params.get("candidates"), tenant_id=ctx.tenant_id, window_m=ctx.window_m)
                    facts.update(summary, targets=list(model.targets), multi_view=ctx.multi_view)
                elif name == "building_review":
                    output, count, summary = review(params["image"], params["candidates"], *args)
                    facts.update(summary)
                else:
                    output, count, summary = segment(
                        params["image"], *args, multi_view=ctx.multi_view, partition=ctx.partition,
                        previous=params.get("previous"), tenant_id=ctx.tenant_id)
                    facts.update(summary)
                    if ctx.multi_view:
                        facts.update(multi_view=True, scales=[scale, 2*scale], rotations=[0, 90, 180, 270])
                facts.update(model_profile_id=model.profile_id, profile_version=model.profile_version,
                             deployment_id=model.deployment_id,
                             scale=scale, threshold=threshold, window_count=count, window_size=model.width,
                             step=model.step)
                if isinstance(model, PromptModel):
                    facts.update(target=model.label)
                else:
                    facts.update(device="cpu", digest=model.digest)
                if isinstance(model, Model):
                    facts.update(label=model.label)
                if isinstance(model, Model) and model.instance:
                    facts.update(marker=model.instance.marker, marker_threshold=model.instance.threshold,
                                 min_pixels=model.instance.min_pixels)
                return output
            receipt = publish_target_file(params["reviewed" if name == "candidate_save" else "input_raster"], ctx.target_plan)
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
