import json
import math
from dataclasses import replace

import numpy as np
import pytest
from osgeo import gdal, osr

from detection import Box, DetectionModel, detect
from partitions import Partition
from segmentation import open_rgb
from test_pipeline import image, TRANSFORM

MODEL = DetectionModel("profile", 1, "deployment", "f"*64, 16, 12, .25, targets=("car", "truck"))
CAR = Box(6, 5, 4, 2, 0, .85, "car")


def source(tmp_path, width=11, height=9):
    path = tmp_path / "image.tif"
    image(path, width, height)
    return open_rgb(path)


def pixels(feature, ds):
    spatial = osr.SpatialReference()
    spatial.ImportFromEPSG(4326)
    spatial.SetAxisMappingStrategy(osr.OAMS_TRADITIONAL_GIS_ORDER)
    tx = osr.CoordinateTransformation(spatial, ds.GetSpatialRef())
    ring = feature["geometry"]["coordinates"][0]
    assert ring[0] == ring[-1] and len(ring) == 5
    assert all(-180 <= x <= 180 and -90 <= y <= 90 for x, y in ring)
    return np.array([gdal.ApplyGeoTransform(gdal.InvGeoTransform(TRANSFORM), x, y)
                     for x, y, _ in tx.TransformPoints(ring[:-1])])


def test_rotated_footprint_and_overlap(tmp_path):
    ds = source(tmp_path)
    boxes = [replace(CAR, label="truck", score=.55), CAR,
             replace(CAR, width=2, height=4, angle=math.pi/2, score=.8),
             replace(CAR, width=6, height=1, angle=math.pi/2, score=.9),
             replace(CAR, x=2.1),  # clipped at the source boundary
             replace(CAR, x=7, y=6),  # centre on nodata
             replace(CAR, x=10, score=.30)]
    path, count, summary = detect(ds, tmp_path, MODEL, 1, .31, lambda m, _: (m, boxes), lambda: None)
    features = json.loads(path.read_text())["features"]
    assert count == 1 and summary == {"detection_count": 2}
    assert [f["properties"]["image_axis_deg"] for f in features] == [90, 0]
    assert features[1]["properties"] == dict(label="car", score=.85, image_axis_deg=0)
    actual = pixels(features[1], ds)
    np.testing.assert_allclose(sorted(map(tuple, np.round(actual, 5))), [(2, 2), (2, 4), (6, 2), (6, 4)])


def test_odd_grid_core_and_partial_tile(tmp_path):
    ds = source(tmp_path, 37, 19)
    calls = []

    def predict(model, rgb):
        calls.append(rgb)
        if len(calls) == 1:
            return model, [replace(CAR, x=14)]  # exactly on the next core
        return model, [replace(CAR, x=2), replace(CAR, x=10)]

    path, count, summary = detect(ds, tmp_path, MODEL, 2, .25, predict, lambda: None)
    assert count == 2 and summary["detection_count"] == 1
    feature, = json.loads(path.read_text())["features"]
    np.testing.assert_allclose(pixels(feature, ds).mean(axis=0), (12*37/19, 3*19/10), atol=1e-6)


def test_multiview_inverts_each_rotation(tmp_path):
    ds = source(tmp_path, 9, 9)
    calls = []

    def predict(model, rgb):
        turns = len(calls) % 4
        tile = np.frombuffer(rgb, np.uint8).reshape(16, 16, 3)
        if turns:
            np.testing.assert_array_equal(tile, np.rot90(calls[-turns], turns))
        calls.append(tile)
        if len(calls) > 4:
            return model, []
        x, y = CAR.x, CAR.y
        for _ in range(turns):
            x, y = y, 16 - x
        return model, [replace(CAR, x=x, y=y, angle=-turns*math.pi/2, score=.5+turns/10)]

    path, count, summary = detect(ds, tmp_path, MODEL, 1, .3, predict, lambda: None, multi_view=True)
    assert count == 12 and summary["detection_count"] == 1
    feature, = json.loads(path.read_text())["features"]
    assert feature["properties"]["score"] == .8
    np.testing.assert_allclose(pixels(feature, ds).mean(axis=0), (4, 3), atol=1e-6)


@pytest.mark.parametrize("change", [dict(label="other"), dict(score=True), dict(angle=math.nan),
                                   dict(width=-1), dict(score=2)])
def test_invalid_window_fails_closed(tmp_path, change):
    with pytest.raises(ValueError):
        detect(source(tmp_path), tmp_path, MODEL, 1, .25,
               lambda m, _: (m, [replace(CAR, **change)]), lambda: None)
    assert not (tmp_path / "detections.geojson").exists()


def test_empty_revoke_and_rebind(tmp_path):
    ds = source(tmp_path)
    with pytest.raises(ValueError):
        detect(ds, tmp_path, MODEL, 1, .24, lambda *_: pytest.fail(), lambda: None)
    with pytest.raises(ValueError):
        detect(ds, tmp_path, MODEL, 1, .25, lambda m, _: (replace(m, digest="a"*64), []), lambda: None)
    calls = []

    def check():
        if calls:
            raise PermissionError
        calls.append(True)

    with pytest.raises(PermissionError):
        detect(ds, tmp_path, MODEL, 1, .25, lambda m, _: (m, []), check)
    assert not (tmp_path / "detections.geojson").exists()
    path, _, summary = detect(ds, tmp_path, MODEL, 1, .25, lambda m, _: (m, []), lambda: None)
    assert summary["detection_count"] == 0
    assert json.loads(path.read_text()) == {"type": "FeatureCollection", "features": []}


@pytest.mark.parametrize("degrees,expected", [(1.25e-6, 2), (2.55e-6, 1), (6e-7, 4)])
def test_detection_ground_scale_geographic(tmp_path, degrees, expected):
    from detection import ground_scale

    path = tmp_path / "degrees.tif"
    ds = gdal.GetDriverByName("GTiff").Create(str(path), 401, 387, 3)
    crs = osr.SpatialReference()
    crs.ImportFromEPSG(4326)
    ds.SetSpatialRef(crs)
    ds.SetGeoTransform((121, degrees, 0, 25, 0, -degrees))
    ds = None
    scale, metres = ground_scale(open_rgb(path), 224, 64)
    assert scale == expected
    assert metres == pytest.approx(degrees * 105750, rel=.01)


@pytest.mark.parametrize("value", [True, None, "64", 0, .75, float("inf"), float("nan"), 64])
def test_window_rejected_before_inference(tmp_path, value):
    from test_pipeline import plans
    from workflow import Pipeline, WorkflowValidationError

    src, dst = tmp_path / "image.tif", tmp_path / "trees.geojson"
    execution, body = plans(src, dst, MODEL, lambda *_: pytest.fail("unauthorized window"))
    _, step, save = body["workflow_def"]["tasks"]
    step["operator"], save["operator"] = "oriented_object_detect", "candidate_save"
    step["params"]["window_m"] = value
    save["params"]["reviewed"] = save["params"].pop("input_raster")
    save["params"]["access_plan"]["target"]["format"] = "geojson"
    if value != 64:
        del step["params"]["scale"]
    with pytest.raises(WorkflowValidationError):
        Pipeline(execution, body["runtime"]).execute(body["workflow_def"])
    step["params"].pop("scale", None)
    step["params"]["window_m"] = 64
    with pytest.raises(PermissionError):
        Pipeline(execution, body["runtime"]).execute(body["workflow_def"])
    assert not dst.exists()


@pytest.mark.parametrize("multi_view", [False, True])
def test_partition_scan_order_and_exact_output(tmp_path, multi_view):
    ds = source(tmp_path, 89, 45)
    calls = []

    def predict(m, rgb):
        calls.append(rgb)
        return m, [CAR, replace(CAR, angle=.3, x=11)]

    def run(**kw):
        path, count, summary = detect(ds, tmp_path, MODEL, 2, .25, predict, lambda: None,
                                      multi_view=multi_view, tenant_id=8, **kw)
        return path, count, summary

    path, expected_count, _ = run()
    expected = path.read_bytes()
    ordered = calls.copy()
    calls.clear()
    prior, total = None, 0
    for i in (1, 2, 3):
        path, count, stats = run(partition=Partition(i, 3), previous=prior)
        assert stats["complete"] == (i == 3)
        assert stats["total_windows"] == expected_count
        total += count
        prior = path.rename(tmp_path / f"{i}.geojson")
    assert calls == ordered and total == expected_count
    assert prior.read_bytes() == expected


def test_cross_partition_chain_needs_one_global_suppression(tmp_path):
    ds = source(tmp_path, 24, 9)
    # Centres 11, 13, 15. B overlaps both A and C. A suppresses B, so C survives.
    # Partition-local suppression of C by B would be irreversible.
    boxes = [[replace(CAR, x=13, width=6)],
             [replace(CAR, x=3, width=6), replace(CAR, x=5, width=6)]]
    prior = None
    for i, group in enumerate(boxes, 1):
        path, count, stats = detect(ds, tmp_path, MODEL, 1, .25, lambda m, _: (m, group), lambda: None,
                                    partition=Partition(i, 2), previous=prior, tenant_id=8)
        assert count == 1
        prior = path.rename(tmp_path / f"{i}.geojson")
    assert stats["detection_count"] == 2
    features = json.loads(prior.read_text())["features"]
    np.testing.assert_allclose([pixels(f, ds).mean(axis=0)[0] for f in features], [11, 15], atol=1e-6)


def test_partition_rejects_mismatch_before_predict(tmp_path):
    ds = source(tmp_path, 48, 19)
    path, _, _ = detect(ds, tmp_path, MODEL, 1, .25, lambda m, _: (m, [CAR]), lambda: None,
                        tenant_id=8, partition=Partition(1, 3))
    prior = path.rename(tmp_path / "part.geojson")

    def reject(**changes):
        options = dict(source=ds, model=MODEL, scale=1, threshold=.25, tenant_id=8,
                       partition=Partition(2, 3), previous=prior)
        options.update(changes)
        with pytest.raises(ValueError):
            detect(folder=tmp_path, predict=lambda *_: pytest.fail(), check=lambda: None, **options)
        assert not path.exists()

    for part in [None, Partition(1, 3), Partition(3, 3), Partition(2, 4),
                 Partition(True, 3), Partition(2, 65), Partition(2, 9)]:
        reject(partition=part)
    reject(previous=None)
    reject(tenant_id=9)
    reject(threshold=.5)
    reject(window_m=42)
    reject(multi_view=True)
    reject(scale=2)
    reject(model=replace(MODEL, digest="1"*64))
    reject(model=replace(MODEL, deployment_id="different"))
    reject(model=replace(MODEL, profile_version=2))
    other = tmp_path / "other"
    other.mkdir()
    reject(source=source(other, 49, 19))
    data = json.loads(prior.read_bytes())
    data["features"].pop()
    prior.write_text(json.dumps(data, separators=(",", ":")))
    reject()


def test_resume_after_empty_partition_and_failed_window(tmp_path):
    ds = source(tmp_path, 48, 9)
    calls = []

    def predict(m, rgb):
        calls.append(rgb)
        if len(calls) == 4:
            raise TimeoutError
        return m, []

    def run(index, previous=None):
        return detect(ds, tmp_path, MODEL, 1, .25, predict, lambda: None,
                      tenant_id=8, partition=Partition(index, 2), previous=previous)

    path, _, stats = run(1)
    assert stats["candidate_count"] == 0 and not stats["complete"]
    prior = path.rename(tmp_path / "first.geojson")
    snapshot = prior.read_bytes()
    with pytest.raises(TimeoutError):
        run(2, prior)
    assert not path.exists() and prior.read_bytes() == snapshot
    path, count, stats = run(2, prior)
    assert count == 2 and len(calls) == 6 and calls[2:4] == calls[4:]
    assert stats["complete"] and stats["detection_count"] == 0
    assert json.loads(path.read_bytes()) == {"type": "FeatureCollection", "features": []}
