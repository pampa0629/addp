"""Resuming a segmentation must preserve window order, full-grid resampling and IDs."""
from copy import deepcopy
from dataclasses import replace

import numpy as np
import pytest
from osgeo import gdal

from addp_common.workflow_runtime import WorkflowExecutionError, WorkflowValidationError
from partitions import Partition
from segmentation import InstanceSpec, PromptModel
from test_pipeline import MODEL, image, plans
from workflow import Pipeline


def job(src, dst, model, predict, part=None, previous=None, multi=False, scale=2):
    ctx, body = plans(src, dst, model, predict, scale=scale)
    tasks = body["workflow_def"]["tasks"]
    step = tasks[1]
    if isinstance(model, PromptModel):
        step["operator"] = "prompt_segment"
        step["params"]["target"] = model.label
    elif model.instance:
        step["operator"] = "instance_segment"
        step["params"]["multi_view"] = multi
    if part:
        step["params"].update(partition_index=part.index, partition_count=part.count)
    plan = None
    if previous:
        plan = deepcopy(ctx.source_plan)
        plan["source"]["access"]["path"] = str(previous)
        tasks.append(dict(id="prior", operator="partition_load", params=dict(access_plan=plan), depends_on=[]))
        step["depends_on"].append("prior")
        step["params"]["previous"] = {"$ref": "prior", "port": "result"}
    return Pipeline(replace(ctx, partition=part, previous_plan=plan, multi_view=multi), body["runtime"]), body["workflow_def"]


@pytest.mark.parametrize("mode", ["semantic", "prompt", "instance", "multi"])
def test_checkpoint_matches_uninterrupted(tmp_path, mode):
    src, dst = tmp_path/"image.tif", tmp_path/"all.tif"
    model = MODEL
    if mode == "prompt":
        model = PromptModel("prompt", 1, "sam3", "road")
        image(src, 1691, 843)
    else:
        image(src, 103, 53)
        if mode != "semantic":
            model = replace(model, instance=InstanceSpec("center", .3, 1))
    calls = []

    def predict(m, rgb):
        calls.append(rgb)
        pixels = np.frombuffer(rgb, np.uint8).reshape(m.width, m.width, 3)
        if mode == "prompt":
            return m, (pixels[:, :, 0] > 120).astype(np.float32)
        if m.instance:
            return m, pixels[:, :, :2].transpose(2, 0, 1).astype(np.float32)/255
        return m, pixels[:, :, 0].astype(np.float32)/255

    def run(path, part=None, prior=None):
        runner, definition = job(src, path, model, predict, part, prior, mode == "multi", 1 if mode == "prompt" else 2)
        return runner.execute(definition).final_result

    baseline = run(dst)
    expected = calls.copy()
    calls.clear()
    prior = None
    parts = 7 if mode == "multi" else 3
    for index in range(1, parts+1):
        path = tmp_path/f"{index}.tif"
        before = len(calls)
        receipt = run(path, Partition(index, parts), prior)
        assert receipt["window_count"] == len(calls)-before > 0
        assert receipt["total_windows"] == baseline["window_count"]
        assert receipt["complete"] == (index == parts)
        ds = gdal.Open(str(path))
        if index < parts:
            assert "nodata" not in receipt
            assert ds.GetMetadataItem("ADDP_COMPLETED") == str(index)
            assert ds.RasterCount == {"instance": 2, "multi": 4}.get(mode, 1)
        else:
            assert ds.GetMetadataItem("ADDP_COMPLETED") is None
            assert receipt["nodata"] == baseline["nodata"]
            assert path.read_bytes() == dst.read_bytes()
        prior = path
    assert calls == expected


def test_checkpoint_fails_closed_and_resumes_only_failed_part(tmp_path):
    src, prior, out = (tmp_path/f"{n}.tif" for n in ("source", "first", "final"))
    image(src, 79, 19)
    calls = []

    def predict(m, rgb):
        calls.append(rgb)
        if len(calls) == 4:
            raise TimeoutError
        return m, np.zeros((16, 16), dtype=np.float32)

    first, one = job(src, prior, MODEL, predict, Partition(1, 2))
    first.execute(one)
    snapshot = prior.read_bytes()
    assert len(calls) == 2
    runner, two = job(src, out, MODEL, predict, Partition(2, 2), prior)
    for changes in (dict(model=replace(MODEL, digest="1"*64)), dict(model=replace(MODEL, profile_version=2)),
                    dict(part=Partition(2, 3)), dict(scale=1)):
        options = dict(model=MODEL, part=Partition(2, 2), scale=2)
        options.update(changes)
        invalid, definition = job(src, out, predict=predict, previous=prior, **options)
        with pytest.raises(WorkflowExecutionError):
            invalid.execute(definition)
    forged = deepcopy(two)
    forged["tasks"][-1]["params"]["access_plan"]["source"]["access"]["path"] = str(src)
    with pytest.raises(PermissionError):
        runner.execute(forged)
    missing, dag = job(src, out, MODEL, predict, Partition(2, 2))
    with pytest.raises(WorkflowValidationError):
        missing.execute(dag)
    ds = gdal.Open(str(prior), gdal.GA_Update)
    ds.GetRasterBand(1).Fill(.25)
    ds = None
    with pytest.raises(WorkflowExecutionError):
        runner.execute(two)
    assert len(calls) == 2 and not out.exists()
    prior.write_bytes(snapshot)
    with pytest.raises(WorkflowExecutionError):
        runner.execute(two)
    assert len(calls) == 4 and not out.exists() and prior.read_bytes() == snapshot
    assert runner.execute(two).final_result["complete"]
    assert calls[2:4] == calls[4:] and len(calls) == 6


def test_checkpoint_rejects_different_tenant_image_and_target(tmp_path):
    src, prior, out = (tmp_path/f"{n}.tif" for n in ("source", "first", "final"))
    image(src, 995, 12)
    model = PromptModel("profile", 1, "sam3", "building")
    first, dag = job(src, prior, model, lambda m, _: (m, np.zeros((1024, 1024), np.float32)),
                     Partition(1, 2), scale=1)
    first.execute(dag)
    for drift in ("tenant", "deployment", "target", "source"):
        changed = model
        if drift == "source":
            ds = gdal.Open(str(src), gdal.GA_Update)
            ds.GetRasterBand(1).Fill(2)
            ds = None
        if drift == "deployment":
            changed = replace(model, deployment_id="other")
        if drift == "target":
            changed = replace(model, label="road")
        runner, definition = job(src, out, changed, lambda *_: pytest.fail(), Partition(2, 2), prior, scale=1)
        if drift == "tenant":
            runner.runtime["tenant_id"] = 9
            runner.execution = replace(runner.execution, tenant_id=9)
        with pytest.raises(WorkflowExecutionError):
            runner.execute(definition)
        assert not out.exists()


def test_building_ids_across_partition_seams(tmp_path):
    src, prior, out = (tmp_path/f"{n}.tif" for n in ("source", "part", "final"))
    image(src, 1001, 901)
    model = PromptModel("profile", 1, "sam3", "building_instances")
    calls = []

    def predict(m, rgb):
        i = len(calls) % 4
        calls.append(i)
        y, x = np.ogrid[:1024, :1024]
        x = x + i % 2 * 832 - 96
        y = y + i // 2 * 832 - 96
        tile = np.zeros((1024, 1024), np.float32)
        # Two touching buildings. The first spans all four windows, with different local IDs.
        tile[(x >= 790) & (x < 860) & (y >= 800) & (y < 880)] = 64-i
        tile[(x >= 860) & (x < 890) & (y >= 800) & (y < 880)] = i+1
        # A masked source pixel cuts a one-pixel bridge in two.
        tile[(x >= 450) & (x < 550) & (y == 450)] = 7
        return m, tile

    full = tmp_path/"whole.tif"
    runner, dag = job(src, full, model, predict, scale=1)
    runner.execute(dag)
    runner, dag = job(src, prior, model, predict, Partition(1, 2), scale=1)
    assert runner.execute(dag).final_result["complete"] is False
    binary, dag = job(src, out, replace(model, label="building"), predict, Partition(2, 2), prior, scale=1)
    with pytest.raises(WorkflowExecutionError):
        binary.execute(dag)
    assert calls == [0, 1, 2, 3, 0, 1] and not out.exists()
    runner, dag = job(src, out, model, predict, Partition(2, 2), prior, scale=1)
    result = runner.execute(dag).final_result
    assert result["complete"] and result["nodata"] == -1 and result["window_count"] == 2
    assert calls == [0, 1, 2, 3]*2 and out.read_bytes() == full.read_bytes()
    ds = gdal.Open(str(out))
    assert ds.GetRasterBand(1).DataType == gdal.GDT_Int32 and ds.GetRasterBand(1).GetNoDataValue() == -1
    expected = np.zeros((901, 1001), np.int32)
    expected[450, 450:500], expected[450, 500], expected[450, 501:550] = 1, -1, 2
    expected[800:880, 790:860], expected[800:880, 860:890] = 3, 4
    np.testing.assert_array_equal(ds.ReadAsArray(), expected)


def test_building_seam_keeps_ambiguous_or_tiny_contacts_separate():
    from segmentation import _seam_pairs
    left = np.array([1]*60 + [2]*29 + [3]*30, np.uint8)
    right = np.array([1]*30 + [2]*30 + [3]*29 + [4]*30, np.uint8)
    assert list(_seam_pairs(left, right)) == [(3, 4)]


def test_building_instances_empty_and_bad_windows(tmp_path):
    src, dst = tmp_path/"image.tif", tmp_path/"out.tif"
    image(src, 43, 19)
    model = PromptModel("profile", 1, "sam3", "building_instances")
    tile = np.zeros((1024, 1024), np.float32)
    for invalid in (65, 1.5):
        tile[96, 96] = invalid
        runner, dag = job(src, dst, model, lambda m, _: (m, tile))
        with pytest.raises(WorkflowExecutionError):
            runner.execute(dag)
        assert not dst.exists()
    tile.fill(0)
    runner, dag = job(src, dst, model, lambda m, _: (m, tile))
    runner.execute(dag)
    expected = np.zeros((19, 43), np.int32)
    expected[9, 21] = -1
    np.testing.assert_array_equal(gdal.Open(str(dst)).ReadAsArray(), expected)


def test_building_instances_reject_oversized_grids_before_inference(tmp_path):
    model = PromptModel("profile", 1, "sam3", "building_instances")
    for width, height in [(2049, 2048), (129*832, 1)]:
        src, dst = tmp_path/f"image{width}.tif", tmp_path/"out.tif"
        image(src, width, height)
        runner, dag = job(src, dst, model, lambda *_: pytest.fail("must not infer"), scale=1)
        with pytest.raises(WorkflowExecutionError):
            runner.execute(dag)
        assert not dst.exists()
