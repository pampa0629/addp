import json
import time
from dataclasses import replace

import numpy as np
import pytest
from osgeo import gdal, osr

from addp_common.workflow_access import SCHEMA_VERSION
from addp_common.workflow_runtime import WorkflowExecutionError
from workflow_operator_contract import assert_operator_metadata_contract
from api_server import create_app
from workflow import Execution, Model, Pipeline

gdal.UseExceptions()
TRANSFORM = (320000, 0.2, 0.03, 3000000, 0.01, -0.25)


def image(path, width=37, height=19, *, crs=True, transform=True, rgb=True):
    data = np.random.default_rng(41).integers(1, 255, (3, height, width), dtype=np.uint8)
    data[:, height//2, width//2] = 0
    ds = gdal.GetDriverByName("GTiff").Create(str(path), width, height, 3)
    if transform:
        ds.SetGeoTransform(TRANSFORM)
    if crs:
        spatial = osr.SpatialReference()
        spatial.ImportFromEPSG(32650)
        ds.SetSpatialRef(spatial)
    for i, pixels in enumerate(data, 1):
        band = ds.GetRasterBand(i)
        band.SetNoDataValue(0)
        band.WriteArray(pixels)
        if not rgb:
            band.SetColorInterpretation(gdal.GCI_GrayIndex)
    ds.FlushCache()
    return data


def plans(src, dst, model, predict, check=lambda: None, scale=1):
    def resource(path):
        return dict(kind="file", format="tiff", access={"method": "mounted_path", "path": str(path)})
    source = dict(schema_version=SCHEMA_VERSION, source=resource(src))
    target = dict(schema_version=SCHEMA_VERSION, target=dict(resource(dst), write_mode="create", name=dst.name))
    runtime = {"tenant_id": 8, "execution_authorization": {"id": 7, "effects": ["read", "write"]}}
    tasks = [
        dict(id="load", operator="raster_load", params=dict(access_plan=source), depends_on=[]),
        dict(id="infer", operator="semantic_segment", params=dict(image={"$ref": "load"}, scale=scale,
             model_profile_id=model.profile_id), depends_on=["load"]),
        dict(id="save", operator="raster_save", params=dict(access_plan=target,
             input_raster={"$ref": "infer", "port": "result"}), depends_on=["infer"]),
    ]
    return Execution(8, 7, model, source, target, check, predict, scale), dict(workflow_def=dict(tasks=tasks), runtime=runtime)


def red(model, data):
    pixels = np.frombuffer(data, np.uint8).reshape(model.width, model.width, 3)
    return model, pixels[:, :, 0].astype(np.float32)/255


MODEL = Model("profile", 1, "deployment", "f"*64, "building", 16, 10, 0.5)


@pytest.mark.parametrize("width,height,scale", [(37, 19, 1), (37, 19, 2), (1173, 557, 4), (1, 1, 1), (3, 17, 2)])
def test_full_grid_matches_independent_whole_image(tmp_path, width, height, scale):
    src, dst = tmp_path/"in.tif", tmp_path/"out.tif"
    image(src, width, height)
    execution, body = plans(src, dst, MODEL, red, scale=scale)
    body["workflow_def"]["tasks"][1]["params"]["threshold"] = 0.42
    execution = replace(execution, threshold=0.42)
    result = Pipeline(execution, body["runtime"]).execute(body["workflow_def"])
    assert result.task_order == ["load", "infer", "save"]
    assert str(tmp_path) not in json.dumps(result.all_results)
    assert result.final_result["uploaded_bytes"] == dst.stat().st_size
    source, output = gdal.Open(str(src)), gdal.Open(str(dst))
    assert output.GetGeoTransform() == source.GetGeoTransform()
    assert output.GetSpatialRef().IsSame(source.GetSpatialRef())
    assert output.GetRasterBand(1).GetNoDataValue() == 255
    w, h = (width+scale-1)//scale, (height+scale-1)//scale
    assert result.final_result["window_count"] == ((w+9)//10)*((h+9)//10)
    pixels = source.GetRasterBand(1).ReadAsArray(buf_xsize=w, buf_ysize=h, resample_alg=gdal.GRIORA_Average)
    layer = gdal.GetDriverByName("MEM").Create("", w, h, 1, gdal.GDT_Float32)
    layer.GetRasterBand(1).WriteArray(pixels.astype(np.float32)/255)
    expected = (layer.ReadAsArray(buf_xsize=width, buf_ysize=height, resample_alg=gdal.GRIORA_Bilinear) >= 0.42).astype(np.uint8)
    expected[height//2, width//2] = 255
    np.testing.assert_array_equal(output.ReadAsArray(), expected)
    with pytest.raises(WorkflowExecutionError) as failure:
        Pipeline(execution, body["runtime"]).execute(body["workflow_def"])
    assert failure.value.error_code == "TARGET_ALREADY_EXISTS"
    np.testing.assert_array_equal(output.ReadAsArray(), expected)


@pytest.mark.parametrize("problem", ["crs", "transform", "rgb", "version", "digest", "nan", "shape", "range", "revoked"])
def test_invalid_or_revoked_preserves_no_target(tmp_path, problem):
    src, dst = tmp_path/"in.tif", tmp_path/"out.tif"
    image(src, **({problem: False} if problem in ("crs", "transform", "rgb") else {}))
    calls = []

    def check():
        if problem == "revoked" and len(calls) == 1:
            raise PermissionError("sensitive data")

    def predict(model, data):
        calls.append(1)
        model, result = red(model, data)
        if problem == "version":
            model = replace(model, profile_version=2)
        if problem == "digest":
            model = replace(model, digest="a"*64)
        if problem == "nan":
            result[0, 0] = np.nan
        if problem == "range":
            result[0, 0] = 1.1
        return model, result[:-1] if problem == "shape" else result

    execution, body = plans(src, dst, MODEL, predict, check)
    with pytest.raises(WorkflowExecutionError) as failure:
        Pipeline(execution, body["runtime"]).execute(body["workflow_def"])
    assert "sensitive" not in str(failure.value) and str(tmp_path) not in str(failure.value)
    assert not dst.exists()
    assert len(calls) == (0 if problem in ("crs", "transform", "rgb") else 1)


def test_api_catalog_dispatch_and_status(tmp_path):
    src, dst = tmp_path/"in.tif", tmp_path/"out.tif"
    image(src)
    execution, body = plans(src, dst, MODEL, red)

    def require_dispatcher(request, tenant):
        if not request.headers.get("Fixture") or tenant != 8:
            raise PermissionError

    app = create_app(lambda r: execution if r.headers.get("Fixture") else None, require_dispatcher)
    headers = {"Fixture": "authenticated"}
    client = app.test_client()
    assert client.get("/health").json["status"] == "healthy"
    for lang in ("zh-cn", "en"):
        items = client.get("/api/operators", headers={"Accept-Language": lang}).json["operators"]
        assert_operator_metadata_contract(items, expected_engine_type="ai_workflow")
        assert len(items) == 3 and all(op["execution_modes"] == ["workflow"] for op in items)
    assert client.post("/api/operators/semantic_segment/invoke").status_code == 403
    assert client.post("/api/workflow", json=body).status_code == 403
    for change, code in [
        (lambda req: req["runtime"].update(tenant_id=9), 403),
        (lambda req: req["runtime"]["execution_authorization"].update(effects=["read"]), 400),
        (lambda req: req["workflow_def"]["tasks"][1]["params"].update(model_profile_id="other"), 403),
        (lambda req: req["workflow_def"]["tasks"][1]["params"].update(url="https://example.invalid"), 400),
        (lambda req: req["workflow_def"]["tasks"][1]["params"].update(scale=True), 400),
        (lambda req: req["workflow_def"]["tasks"][1]["params"].update(scale=3), 400),
        (lambda req: req["workflow_def"]["tasks"][1]["params"].update(image={"$ref":"load","port":"missing"}), 400),
        (lambda req: req["workflow_def"]["tasks"][2]["params"]["access_plan"]["target"].update(write_mode="replace"), 403),
        (lambda req: req.update(input_data={"path":"/tmp"}), 400),
    ]:
        request = json.loads(json.dumps(body))
        change(request)
        assert client.post("/api/workflow", json=request, headers=headers).status_code == code
    assert not dst.exists()
    result = client.post("/api/workflow", json=body, headers=headers)
    assert result.status_code == 202
    url = "/api/executions/" + result.json["execution_id"]
    assert client.get(url).status_code == 404
    for _ in range(200):
        response = client.get(url, headers=headers)
        if response.json["status"] not in ("pending", "running"):
            break
        time.sleep(0.01)
    assert response.json["status"] == "success"
    assert response.json["result"]["window_count"] == 8
    assert str(tmp_path) not in response.text
