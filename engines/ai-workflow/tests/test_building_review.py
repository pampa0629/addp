import copy
import json
from dataclasses import replace

import numpy as np
import pytest
from osgeo import gdal, osr

from addp_common.workflow_runtime import WorkflowExecutionError, WorkflowValidationError
from test_pipeline import MODEL, TRANSFORM, image, plans, red
from workflow import Pipeline


def review_plans(src, polygons, dst, scale=1, predict=red):
    execution, body = plans(src, dst, MODEL, predict, scale=scale)
    candidate = copy.deepcopy(execution.source_plan)
    candidate["source"]["access"]["path"] = str(polygons)
    candidate["source"]["format"] = "geojson"
    execution.target_plan["target"]["format"] = "geojson"
    tasks = body["workflow_def"]["tasks"]
    tasks.append(dict(id="polygons", operator="candidate_load", params=dict(access_plan=candidate), depends_on=[]))
    tasks[1].update(operator="building_review", depends_on=["polygons", "load"])
    tasks[1]["params"]["candidates"] = {"$ref": "polygons", "port": "result"}
    tasks[2]["operator"] = "candidate_save"
    tasks[2]["params"]["reviewed"] = tasks[2]["params"].pop("input_raster")
    return replace(execution, candidate_plan=candidate), body


def ring(left, top, right, bottom):
    return [gdal.ApplyGeoTransform(TRANSFORM, x, y)
            for x, y in [(left, top), (right, top), (right, bottom), (left, bottom), (left, top)]]


def write_features(path, rings):
    features = [dict(type="Feature", id=i, properties=dict(class_value=100*i, title="街区"),
                     geometry=dict(type="Polygon", coordinates=coords)) for i, coords in enumerate(rings, 1)]
    data = dict(type="FeatureCollection", crs=dict(type="name", properties=dict(name="EPSG:32650")), features=features)
    path.write_text(json.dumps(data))
    return data


@pytest.mark.parametrize("scale", [1, 2, 4])
def test_overlapping_candidates_hole_sparse_windows_and_reference_grid(tmp_path, scale):
    src, polygons, dst = tmp_path/"in.tif", tmp_path/"in.geojson", tmp_path/"out.geojson"
    width, height = 139, 103
    image(src, width, height)
    outer, hole = ring(7, 4, 45, 26), ring(10, 7, 33, 22)
    data = write_features(polygons, [[outer, hole], [outer], [outer, hole]])
    ex, body = review_plans(src, polygons, dst, scale)
    calls = []

    def predict(model, rgb):
        calls.append(1)
        return red(model, rgb)

    ex = replace(ex, predict=predict, threshold=.65)
    body["workflow_def"]["tasks"][1]["params"]["threshold"] = .65
    result = Pipeline(ex, body["runtime"]).execute(body["workflow_def"])
    output = json.loads(dst.read_text())
    assert output["crs"] == data["crs"] and len(output["features"]) == 3
    assert str(tmp_path) not in json.dumps(result.all_results) and "街区" not in json.dumps(result.all_results, ensure_ascii=False)
    w, h = (width+scale-1)//scale, (height+scale-1)//scale
    assert 0 < len(calls) == result.final_result["window_count"] < ((w+9)//10)*((h+9)//10)
    source = gdal.Open(str(src))
    values = source.GetRasterBand(1).ReadAsArray(buf_xsize=w, buf_ysize=h, resample_alg=gdal.GRIORA_Average)
    ds = gdal.GetDriverByName("MEM").Create("", w, h, 1, gdal.GDT_Float32)
    ds.GetRasterBand(1).WriteArray(values.astype(np.float32)/255)
    expected = ds.ReadAsArray(buf_xsize=width, buf_ysize=height, resample_alg=gdal.GRIORA_Bilinear)
    for before, after in zip(data["features"], output["features"], strict=True):
        assert before["geometry"] == after["geometry"] and before["id"] == after["id"]
        p = after["properties"]
        assert before["properties"].items() <= p.items()
        selected = np.zeros(expected.shape, dtype=bool)
        selected[4:26, 7:45] = True
        if before["id"] != 2:
            selected[7:22, 10:33] = False
        assert p["building_pixels"] == selected.sum()
        assert p["building_score"] == pytest.approx(expected[selected].mean(dtype=np.float64), abs=1e-7)
        assert p["building_decision"] == "review" and p["building_threshold"] == .65
    assert result.final_result["review_count"] == 3


def test_no_data_partial_outside_empty_and_multipolygon(tmp_path):
    src, polygons, dst = tmp_path/"in.tif", tmp_path/"in.geojson", tmp_path/"out.geojson"
    image(src)
    data = write_features(polygons, [[ring(18, 9, 19, 10)], [ring(15, 8, 20, 12)], [ring(-1, 1, 4, 3)],
                                    [ring(1, 1, 2, 2)]])
    data["features"][-1]["geometry"] = dict(type="MultiPolygon", coordinates=[[ring(1, 1, 3, 3)], [ring(7, 4, 9, 6)]])
    polygons.write_text(json.dumps(data))

    def half(m, data):
        return m, np.full((m.width, m.width), .5, dtype=np.float32)

    ex, body = review_plans(src, polygons, dst, predict=half)
    pipeline = Pipeline(ex, body["runtime"])
    result = pipeline.execute(body["workflow_def"]).final_result
    rows = [f["properties"] for f in json.loads(dst.read_text())["features"]]
    assert [(p["building_reason"], p["building_pixels"], p["building_score"]) for p in rows] == [
        ("no_valid_pixels", 0, None), ("partial_data", 19, .5), ("outside_image", 0, None), ("supported", 8, .5)]
    assert result["pass_count"] == 1 and result["review_count"] == 3
    previous = dst.read_bytes()
    with pytest.raises(WorkflowExecutionError) as err:
        pipeline.execute(body["workflow_def"])
    assert err.value.error_code == "TARGET_ALREADY_EXISTS" and dst.read_bytes() == previous
    write_features(polygons, [])
    ex, body = review_plans(src, polygons, tmp_path/"empty.geojson")
    result = Pipeline(ex, body["runtime"]).execute(body["workflow_def"]).final_result
    assert result["candidate_count"] == result["window_count"] == 0


def test_lon_lat_reprojection_and_access_guards(tmp_path):
    src, polygons, dst = tmp_path/"in.tif", tmp_path/"in.geojson", tmp_path/"out.geojson"
    image(src)
    data = write_features(polygons, [[ring(3, 2, 9, 8)]])
    del data["crs"]
    wgs84 = osr.SpatialReference()
    wgs84.ImportFromEPSG(4326)
    wgs84.SetAxisMappingStrategy(osr.OAMS_TRADITIONAL_GIS_ORDER)
    source = gdal.Open(str(src))
    transform = osr.CoordinateTransformation(source.GetSpatialRef(), wgs84)
    coords = data["features"][0]["geometry"]["coordinates"]
    coords[0] = [list(transform.TransformPoint(*pt))[:2] for pt in coords[0]]
    polygons.write_text(json.dumps(data))
    ex, body = review_plans(src, polygons, dst)
    with pytest.raises(WorkflowValidationError):
        Pipeline(replace(ex, model=replace(MODEL, label="road")), body["runtime"]).execute(body["workflow_def"])
    with pytest.raises(PermissionError):
        Pipeline(replace(ex, candidate_plan=ex.source_plan), body["runtime"]).execute(body["workflow_def"])
    revoked = []

    def predict(m, data):
        revoked.append(True)
        return red(m, data)

    def check():
        if revoked:
            raise PermissionError

    with pytest.raises(WorkflowExecutionError):
        Pipeline(replace(ex, check=check, predict=predict), body["runtime"]).execute(body["workflow_def"])
    assert revoked == [True] and not dst.exists()
    Pipeline(ex, body["runtime"]).execute(body["workflow_def"])
    feature = json.loads(dst.read_text())["features"][0]
    assert feature["geometry"]["coordinates"] == coords and feature["properties"]["building_pixels"] == 36


@pytest.mark.parametrize("problem", ["reserved", "crs", "invalid", "point"])
def test_invalid_candidates_stop_before_inference(tmp_path, problem):
    src, polygons, dst = tmp_path/"in.tif", tmp_path/"in.geojson", tmp_path/"out.geojson"
    image(src)
    data = write_features(polygons, [[ring(1, 1, 4, 5)]])
    feature = data["features"][0]
    if problem == "reserved":
        feature["properties"]["building_score"] = 1
    elif problem == "crs":
        data["crs"]["properties"]["name"] = "unknown"
    elif problem == "invalid":
        feature["geometry"]["coordinates"] = [[[0, 0], [1, 1], [0, 1], [1, 0], [0, 0]]]
    else:
        feature["geometry"] = dict(type="Point", coordinates=[1, 2])
    polygons.write_text(json.dumps(data))
    calls = []
    ex, body = review_plans(src, polygons, dst, predict=lambda *_: calls.append(True))
    with pytest.raises(WorkflowExecutionError):
        Pipeline(ex, body["runtime"]).execute(body["workflow_def"])
    assert not calls and not dst.exists()
