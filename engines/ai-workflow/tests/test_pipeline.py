import json
import time
from dataclasses import replace

import numpy as np
import pytest
from osgeo import gdal, osr

from addp_common.workflow_access import SCHEMA_VERSION
from addp_common.workflow_runtime import WorkflowExecutionError, WorkflowValidationError
from workflow_operator_contract import assert_operator_metadata_contract
from api_server import create_app
from segmentation import InstanceSpec, PromptModel, predict_grid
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


@pytest.mark.parametrize("neck", [False, True])
@pytest.mark.parametrize("marker", ["center", "distance"])
@pytest.mark.parametrize("scale", [1, 2, 4])
def test_instances_join_windows_split_touching_foregrounds_and_keep_nodata(tmp_path, marker, scale, neck):
    src, dst = tmp_path/"in.tif", tmp_path/"out.tif"
    width, height = 47*scale-1, 19*scale-1
    image(src, width, height)
    ds = gdal.Open(str(src), gdal.GA_Update)
    rgb = np.full((3, height, width), 1, np.uint8)
    rgb[0, 2*scale:17*scale, 2*scale:45*scale] = 254
    if neck:
        rgb[0, :, 20*scale:26*scale] = 1
        rgb[0, 7*scale:10*scale, 20*scale:26*scale] = 254
    rgb[1, 7*scale:10*scale, 6*scale:9*scale] = 254
    rgb[1, 7*scale:10*scale, 35*scale:38*scale] = 254
    # The two objects touch, both cross tile boundaries. One has a courtyard.
    rgb[0, 11*scale:14*scale, 6*scale:9*scale] = 1
    rgb[2, 5*scale, 10*scale] = 0
    for i, channel in enumerate(rgb, 1):
        ds.GetRasterBand(i).WriteArray(channel)
    ds = None

    def predict(m, data):
        channels = np.frombuffer(data, np.uint8).reshape(m.width, m.width, 3)
        return m, channels[:, :, :2].transpose(2, 0, 1).astype(np.float32)/255

    model = replace(MODEL, instance=InstanceSpec(marker, .4, 5))
    execution, body = plans(src, dst, model, predict, scale=scale)
    body["workflow_def"]["tasks"][1]["operator"] = "instance_segment"
    pipeline = Pipeline(execution, body["runtime"])
    facts = pipeline.execute(body["workflow_def"]).final_result
    assert facts["marker"] == marker and facts["nodata"] == -1
    ds = gdal.Open(str(dst))
    labels = ds.ReadAsArray()
    assert ds.GetGeoTransform() == TRANSFORM and ds.GetSpatialRef().IsSame(gdal.Open(str(src)).GetSpatialRef())
    assert ds.GetRasterBand(1).GetNoDataValue() == -1 and labels.dtype == np.int32
    assert np.unique(labels).tolist() == [-1, 0, 1, 2]
    assert (labels == -1).sum() == 1 and labels[5*scale, 10*scale] == -1
    assert labels[12*scale, 7*scale] == 0
    # Without a neck the courtyard and invalid cell move the distance saddle.
    # Compare the full row with an independent whole-grid result, including the
    # case where the saddle coincides with a tile edge.
    from scipy import ndimage
    from skimage.segmentation import watershed

    w, h = (width+scale-1)//scale, (height+scale-1)//scale
    pixels = gdal.Open(str(src)).ReadAsArray(buf_xsize=w, buf_ysize=h, resample_alg=gdal.GRIORA_Average)
    mask = pixels[0] >= 128
    xs = ((np.arange(width)+.5)*w/width).astype(int)
    ys = ((np.arange(height)+.5)*h/height).astype(int)
    mask[ys[5*scale], xs[10*scale]] = False
    seeds, count = ndimage.label((pixels[1] >= 128) & mask)
    assert count == 2
    expected = watershed(-ndimage.distance_transform_edt(mask), seeds, mask=mask)[ys[:, None], xs]
    expected[5*scale, 10*scale] = -1
    np.testing.assert_array_equal(labels, expected)
    if neck:
        assert np.all(labels[8*scale, 4*scale:17*scale] == 1)
    assert np.all(labels[8*scale, 29*scale:42*scale] == 2)
    assert np.all(labels[8*scale, 4*scale:42*scale] > 0)
    with pytest.raises(WorkflowExecutionError) as failure:
        pipeline.execute(body["workflow_def"])
    assert failure.value.error_code == "TARGET_ALREADY_EXISTS"


@pytest.mark.parametrize("multi_view", [False, True])
def test_instances_mask_before_watershed_and_reject_small_seeds(tmp_path, multi_view):
    src, dst = tmp_path/"in.tif", tmp_path/"out.tif"
    image(src, 40, 18)
    ds = gdal.Open(str(src), gdal.GA_Update)
    pixels = np.full((18, 40), 255, np.uint8)
    pixels[:, 18] = 0
    pixels[:, 36] = 0
    ds.GetRasterBand(1).WriteArray(pixels)
    pixels.fill(1)
    pixels[6:10, 7:10] = 255
    pixels[6:10, 37:39] = 255
    ds.GetRasterBand(2).WriteArray(pixels)
    ds.GetRasterBand(3).Fill(1)
    ds = None

    def infer(m, data):
        rgb = np.frombuffer(data, np.uint8).reshape(m.width, m.width, 3)
        return m, np.stack([np.ones((m.width, m.width), np.float32), rgb[:, :, 1].astype(np.float32)/255])

    model = replace(MODEL, instance=InstanceSpec("distance", .5, 60))
    execution, body = plans(src, dst, model, infer)
    execution = replace(execution, multi_view=multi_view)
    body["workflow_def"]["tasks"][1]["operator"] = "instance_segment"
    body["workflow_def"]["tasks"][1]["params"]["multi_view"] = multi_view
    Pipeline(execution, body["runtime"]).execute(body["workflow_def"])
    labels = gdal.Open(str(dst)).ReadAsArray()
    assert np.all(labels[:, :18] == 1)
    assert np.all(labels[:, [18, 36]] == -1)
    assert np.all(labels[:, 19:36] == 0) and np.all(labels[:, 37:] == 0)


@pytest.mark.parametrize("problem", ["nan", "missing", "changed", "revoked", "size", "no_hits"])
def test_instance_publication_guards(tmp_path, problem):
    src, dst = tmp_path/"in.tif", tmp_path/"out.tif"
    image(src, 2049, 2048) if problem == "size" else image(src)
    model = replace(MODEL, instance=InstanceSpec("center", .4, 1))
    calls = []

    def predict(m, data):
        calls.append(1)
        scores = np.zeros((2, m.width, m.width), np.float32)
        if problem == "nan":
            scores[1, 1, 1] = np.nan
        if problem == "changed":
            m = replace(m, instance=InstanceSpec("distance", .5, 1))
        return m, scores[0] if problem == "missing" else scores

    def check():
        if problem == "revoked" and len(calls) == 8:
            raise PermissionError

    execution, body = plans(src, dst, model, predict, check)
    body["workflow_def"]["tasks"][1]["operator"] = "instance_segment"
    pipeline = Pipeline(execution, body["runtime"])
    if problem == "no_hits":
        pipeline.execute(body["workflow_def"])
        assert np.unique(gdal.Open(str(dst)).ReadAsArray()).tolist() == [-1, 0]
    else:
        with pytest.raises(WorkflowExecutionError):
            pipeline.execute(body["workflow_def"])
        assert not dst.exists() and len(calls) == {"size": 0, "revoked": 8}.get(problem, 1)


@pytest.mark.parametrize("width,height,scale", [(37, 19, 1), (39, 25, 2), (91, 47, 4), (1, 17, 2), (1, 1, 4)])
def test_multi_view_matches_whole_image_rotations(tmp_path, width, height, scale):
    src = tmp_path/"in.tif"
    image(src, width, height)
    source = gdal.Open(str(src))
    model = replace(MODEL, instance=InstanceSpec("center", .4, 1))
    border = (model.width-model.step)//2
    windows = []
    means = []
    for factor in (scale, 2*scale):
        w, h = (width+factor-1)//factor, (height+factor-1)//factor
        rgb = gdal.Translate("", source, format="MEM", width=w, height=h, resampleAlg="average").ReadAsArray()
        means.append(rgb[:2].astype(np.float32)/512 + .15)
        for turns in range(4):
            view = np.rot90(rgb.transpose(1, 2, 0), turns)
            padded = np.pad(view, ((border, model.width), (border, model.width), (0, 0)), mode="reflect")
            for y in range(0, view.shape[0], model.step):
                for x in range(0, view.shape[1], model.step):
                    windows.append((turns, padded[y:y+model.width, x:x+model.width]))

    def predict(m, data):
        turns, expected = windows.pop(0)
        pixels = np.frombuffer(data, np.uint8).reshape(m.width, m.width, 3)
        np.testing.assert_array_equal(pixels, expected)
        return m, pixels[:, :, :2].transpose(2, 0, 1).astype(np.float32)/512 + turns/10

    total = len(windows)
    planes, count = predict_grid(source, tmp_path, model, scale, predict, lambda: None, multi_view=True)
    assert not windows and count == total
    fine, coarse = means
    layer = gdal.GetDriverByName("MEM").Create("", coarse.shape[2], coarse.shape[1], 1, gdal.GDT_Float32)
    layer.GetRasterBand(1).WriteArray(coarse[0])
    restored = layer.ReadAsArray(buf_xsize=fine.shape[2], buf_ysize=fine.shape[1],
                                 resample_alg=gdal.GRIORA_Bilinear)
    expected = np.maximum((fine[0]+restored)/2, (2*fine[0]+restored)/3)
    np.testing.assert_allclose(planes[0], expected, atol=1e-6)
    np.testing.assert_allclose(planes[1], fine[1], atol=1e-6)


@pytest.mark.parametrize("problem", ["revoked", "drift", "type", "binding", "size"])
def test_multi_view_rejects_invalid_or_interrupted_run(tmp_path, problem):
    src, dst = tmp_path/"in.tif", tmp_path/"out.tif"
    image(src, 2049, 2048) if problem == "size" else image(src)
    model = replace(MODEL, instance=InstanceSpec("distance", .5, 1))
    calls = 0

    def check():
        if problem == "revoked" and calls == 39:
            raise PermissionError

    def predict(m, data):
        nonlocal calls
        calls += 1
        if problem == "drift" and calls == 40:
            m = replace(m, profile_version=2)
        return m, np.zeros((2, m.width, m.width), np.float32)

    execution, body = plans(src, dst, model, predict, check)
    task = body["workflow_def"]["tasks"][1]
    task["operator"] = "instance_segment"
    task["params"]["multi_view"] = 1 if problem == "type" else True
    execution = replace(execution, multi_view=problem != "binding")
    error = {"type": WorkflowValidationError, "binding": PermissionError}.get(problem, WorkflowExecutionError)
    with pytest.raises(error):
        Pipeline(execution, body["runtime"]).execute(body["workflow_def"])
    assert not dst.exists() and calls == {"revoked": 39, "drift": 40}.get(problem, 0)


def test_api_catalog_dispatch_and_status(tmp_path):
    src, dst = tmp_path/"in.tif", tmp_path/"out.tif"
    image(src)
    execution, body = plans(src, dst, MODEL, red)

    def require_dispatcher(request, tenant, detection):
        if not request.headers.get("Fixture") or tenant != 8:
            raise PermissionError

    app = create_app(lambda r: execution if r.headers.get("Fixture") else None, require_dispatcher)
    headers = {"Fixture": "authenticated"}
    client = app.test_client()
    assert client.get("/health").json["status"] == "healthy"
    for lang in ("zh-cn", "en"):
        items = client.get("/api/operators", headers={"Accept-Language": lang}).json["operators"]
        assert_operator_metadata_contract(items, expected_engine_type="ai_workflow")
        assert {op["id"] for op in items} == {"raster_load", "semantic_segment", "prompt_segment", "instance_segment", "raster_save",
                                              "candidate_load", "building_review", "candidate_save", "oriented_object_detect",
                                              "land_conversion_load", "land_conversion_review", "land_conversion_save"}
        assert len(items) == 12 and all(op["execution_modes"] == ["workflow"] for op in items)
    assert client.post("/api/operators/semantic_segment/invoke").status_code == 403
    assert client.post("/api/operators/instance_segment/invoke").status_code == 403
    assert client.post("/api/workflow", json=body).status_code == 403
    for change, code in [
        (lambda req: req["runtime"].update(tenant_id=9), 403),
        (lambda req: req["runtime"]["execution_authorization"].update(effects=["read"]), 400),
        (lambda req: req["workflow_def"]["tasks"][1]["params"].update(model_profile_id="other"), 403),
        (lambda req: req["workflow_def"]["tasks"][1]["params"].update(url="https://example.invalid"), 400),
        (lambda req: req["workflow_def"]["tasks"][1]["params"].update(multi_view=False), 400),
        (lambda req: req["workflow_def"]["tasks"][1]["params"].update(scale=True), 400),
        (lambda req: req["workflow_def"]["tasks"][1]["params"].update(scale=3), 400),
        (lambda req: req["workflow_def"]["tasks"][1]["params"].update(image={"$ref":"load","port":"missing"}), 400),
        (lambda req: req["workflow_def"]["tasks"][2]["params"]["access_plan"]["target"].update(write_mode="replace"), 403),
        (lambda req: req["workflow_def"]["tasks"][2]["params"]["access_plan"]["target"].update(requested_write_mode="overwrite"), 403),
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


@pytest.mark.parametrize("scale", [2, 4])
def test_prompt_preserves_discrete_cells_on_odd_grid(tmp_path, scale):
    src, dst = tmp_path / "in.tif", tmp_path / "out.tif"
    image(src, 37, 19)
    model = PromptModel("profile", 1, "sam3", "car")
    w, h = (37+scale-1)//scale, (19+scale-1)//scale
    cells = (np.indices((h, w)).sum(axis=0) % 3 == 1).astype(np.uint8)

    def predict(expected, rgb):
        tile = np.zeros((1024, 1024), dtype=np.float32)
        tile[96:96+h, 96:96+w] = cells
        return expected, tile

    execution, body = plans(src, dst, model, predict, scale=scale)
    task = body["workflow_def"]["tasks"][1]
    task["operator"] = "prompt_segment"
    task["params"]["target"] = "car"
    result = Pipeline(execution, body["runtime"]).execute(body["workflow_def"])
    assert result.final_result["target"] == "car" and "digest" not in result.final_result
    expected = cells[((np.arange(19)+.5)*h/19).astype(int)[:, None], ((np.arange(37)+.5)*w/37).astype(int)]
    expected[9, 18] = 255
    output = gdal.Open(str(dst))
    assert output.GetGeoTransform() == TRANSFORM
    np.testing.assert_array_equal(output.ReadAsArray(), expected)
