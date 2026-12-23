"""Loopback only. Use the product Gunicorn entry and the public ADDP contracts."""
import base64
import hashlib
import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import threading
import time
from types import SimpleNamespace

import numpy as np
from osgeo import gdal
import httpx
import pytest
from flask import Flask, jsonify, request
from werkzeug.serving import make_server

from test_building_review import review_plans, ring, write_features
from test_pipeline import MODEL, image, plans, red

ENTRY = Path(__file__).resolve().parents[1] / "runtime_server.py"
AUTH = {"Authorization": "Bearer develop-fixture"}
EXECUTION = "249cc393-1c34-40ab-a9e8-3436d400dd4c"


def identity(token):
    tenant = "9" if token == "other-tenant" else "8"
    issued = "2025-01-01T00:00:00Z"
    return dict(schema_version="addp.auth_context/v1", organization=None, delegation=None,
                principal=dict(id="1", type="service_principal"),
                context=dict(type="tenant", tenant_id=tenant, tenant_membership_id="12"),
                authentication=dict(methods=["client_credentials"], assurance_level="not_applicable",
                                    authenticated_at=issued, step_up_expires_at=None),
                client=dict(client_id="addp-meta" if token == "other" else "addp-develop",
                            scope_mode="unrestricted", audiences=["addp.api"], scopes=[]),
                authorization=dict(authorization_version="3", role_assignments=[dict(
                    assignment_id="13", role_key="tenant.develop_runtime",
                    scope=dict(type="tenant", tenant_id=tenant),
                    permissions=["develop.task.read" if token == "missing" else "inference.prompt_profile.read" if token == "prompt" else "inference.detection_profile.read" if token == "detection" else "inference.semantic_profile.read"],
                    valid_from=issued, valid_until=None, source_type="bootstrap")]),
                token=dict(type="service_access_token", issued_at=issued,
                           expires_at=issued if token == "expired" else "2099-01-01T00:00:00Z"))


def dispatch(src, dst, origin, *, instance=False, polygons=None, multi_view=False, detection=False, prompt=None, window_m=None, partition=None, previous=None):
    if polygons is None:
        _, body = plans(src, dst, MODEL, red)
    else:
        _, body = review_plans(src, polygons, dst)
    if instance:
        body["workflow_def"]["tasks"][1]["operator"] = "instance_segment"
    tasks = body["workflow_def"]["tasks"]
    if partition:
        tasks[1]["params"].update(partition_index=partition, partition_count=2)
    if previous:
        plan = json.loads(json.dumps(tasks[0]["params"]["access_plan"]))
        plan["source"]["access"]["path"] = str(previous)
        tasks.append(dict(id="prior", operator="partition_load", params=dict(access_plan=plan), depends_on=[]))
        tasks[1]["params"]["previous"] = {"$ref": "prior"}
        tasks[1]["depends_on"].append("prior")
    if detection:
        _, step, save = tasks[:3]
        step["operator"] = "oriented_object_detect"
        if window_m is not None:
            del step["params"]["scale"]
            step["params"]["window_m"] = window_m
        if polygons is None:
            save["operator"] = "candidate_save"
            save["params"]["reviewed"] = save["params"].pop("input_raster")
        save["params"]["access_plan"]["target"]["format"] = "geojson"
    if prompt:
        task = body["workflow_def"]["tasks"][1]
        task["operator"] = "prompt_segment"
        task["params"]["target"] = prompt
    if multi_view:
        body["workflow_def"]["tasks"][1]["params"]["multi_view"] = True
    body["input_data"] = {}
    raw = httpx.Request("POST", origin, json=body["workflow_def"]).content
    binding = dict(tenant_id="8", authorization_id="7", execution_id=EXECUTION,
                   engine_id="11", connection_version="1", attempt=1,
                   dispatch_sha256=hashlib.sha256(origin.encode() + b"\n" + raw).hexdigest(),
                   profile=dict(schema_version="addp.inference/v1", model_profile_id=MODEL.profile_id,
                                deployment_id=MODEL.deployment_id, profile_version=1, dimension=0))
    if prompt:
        binding["prompt_target"] = prompt
    if detection:
        binding["detection"] = True
    if instance:
        binding["instance"] = True
    body["runtime"]["semantic_execution"] = binding
    return body


def fixture_services(state):
    app = Flask(__name__)

    @app.get("/api/v1/system/auth/context")
    def context():
        token = request.headers.get("Authorization", "").removeprefix("Bearer ")
        if token not in {"develop-fixture", "prompt", "detection", "other", "other-tenant", "missing", "expired"}:
            return "", 401
        return jsonify(identity(token))

    @app.post("/api/v1/system/oauth/token")
    def token():
        if not request.authorization or request.authorization.username != "addp-ai-workflow":
            return "", 401
        scope = "platform" if request.form.get("context_type") == "platform" else request.form.get("tenant_id")
        assert scope in {"platform", "8"}
        return jsonify(access_token="addp_at_" + scope, token_type="Bearer", expires_in=240)

    @app.post("/api/v1/system/runtime/engines")
    def register():
        assert request.headers["Authorization"] == "Bearer addp_at_platform"
        payload = request.json
        with httpx.Client(trust_env=False) as client:
            assert client.get(state.url + "/health").json()["status"] == "healthy"
        state.registration = payload
        return "", 202

    @app.get("/api/v1/system/runtime/prompt-inference")
    @app.get("/api/v1/system/runtime/detection-inference")
    @app.get("/api/v1/system/runtime/semantic-inference")
    def discover():
        assert request.headers.get("Authorization") == "Bearer addp_at_8"
        if state.offline:
            return "", 503
        return jsonify(origin=state.origin)

    @app.post("/api/v1/inference/internal/prompt/<action>")
    @app.post("/api/v1/inference/internal/detection/<action>")
    @app.post("/api/v1/inference/internal/semantic/<action>")
    def inference(action):
        assert request.headers.get("Authorization") == "Bearer addp_at_8"
        state.calls += 1
        body = request.json
        b = body if action == "check" else body["execution"]
        if b != state.binding or state.revoked:
            if state.cancel:
                state.denied.set()
            return "private-upstream", 403
        if state.redirect:
            return "", 307, {"Location": state.origin + "/unexpected"}
        model = dict(digest=MODEL.digest, revision="fixture", label=MODEL.label, width=MODEL.width,
                     height=MODEL.width, step=MODEL.step, threshold=MODEL.threshold, reused=True)
        assert ("/detection/" in request.path) == b.get("detection", False)
        if b.get("prompt_target"):
            assert "/prompt/" in request.path
            if action == "check":
                return jsonify(target=b["prompt_target"])
            pixels = np.frombuffer(base64.b64decode(body["rgb"]), dtype=np.uint8).reshape(1024,1024,3)
            state.windows += 1
            if b["prompt_target"] == "building_instances":
                ids = np.where(pixels[:, :, 0] >= 128, 2, 1).astype("uint8")
                return jsonify(target=b["prompt_target"], scores=state.scores,
                               mask=base64.b64encode(ids.tobytes()).decode())
            return jsonify(target=b["prompt_target"], mask=base64.b64encode((pixels[:,:,0] >= 128).tobytes()).decode())
        if b.get("detection"):
            model["targets"] = ["car"]
            if action == "check":
                return jsonify(model=model, boxes=None)
            state.windows += 1
            return jsonify(model=model, boxes=[dict(x=6, y=6, width=4, height=2, score=.88, angle=.2, label="car")])
        if b.get("instance") and not getattr(state, "undeclared", False):
            model["instance"] = dict(marker="distance", threshold=.5, min_pixels=1)
        if action == "check":
            return jsonify(model=model)
        assert action == "window" and body["width"] == body["height"] == MODEL.width
        _, scores = red(MODEL, base64.b64decode(body["rgb"], validate=True))
        if b.get("instance"):
            scores = np.stack([scores, scores])
        state.windows += 1
        if state.cancel:
            state.revoked = True
        return jsonify(model=model, scores=base64.b64encode(scores.astype("<f4").tobytes()).decode())

    @app.route("/unexpected", methods=["GET", "POST"])
    def unexpected():
        state.leaked = True
        return "", 403

    return app


@pytest.fixture
def runtime(tmp_path):
    state = SimpleNamespace(offline=False, calls=0, windows=0, revoked=False, redirect=False, cancel=False,
                            registration=None, leaked=False)
    server = make_server("127.0.0.1", 0, fixture_services(state), threaded=True)
    state.origin = f"http://127.0.0.1:{server.server_port}"
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    state.url = f"http://127.0.0.1:{port}"
    env = dict(os.environ, PORT=str(port), WORKFLOW_BIND_HOST="127.0.0.1", RUNTIME_HOST="127.0.0.1",
               RUNTIME_PUBLIC_PORT=str(port), SYSTEM_URL=state.origin,
               AI_WORKFLOW_SERVICE_CLIENT_SECRET="fixture-" + "a"*32)
    with (tmp_path / "worker.log").open("w+") as log:
        process = subprocess.Popen([sys.executable, str(ENTRY)], env=env, stdout=log, stderr=log)
        try:
            deadline = time.monotonic() + 25
            while not state.registration:
                if process.poll() is not None or time.monotonic() >= deadline:
                    log.seek(0)
                    pytest.fail(log.read()[-1800:])
                time.sleep(.05)
            with httpx.Client(base_url=state.url, timeout=10, trust_env=False) as client:
                yield state, client
        finally:
            process.terminate()
            process.wait(timeout=12)
            server.shutdown()
            server.server_close()
            thread.join(timeout=2)


def test_host_dispatch_and_status(tmp_path, runtime):
    state, client = runtime
    payload = state.registration
    assert payload["engine_type"] == "ai_workflow" and payload["is_builtin"]
    assert payload["capabilities"]["compute"]["workflow"]["runtime_api"] == "addp.workflow/v1"
    assert payload["connection_info"]["port"] == client.base_url.port
    items = client.get("/api/operators").json()["operators"]
    assert {op["id"] for op in items} == {"raster_load", "semantic_segment", "instance_segment", "raster_save",
                                              "partition_load", "candidate_load", "building_review", "candidate_save", "oriented_object_detect", "prompt_segment"}
    assert len(items) == 10
    prompt = next(op for op in items if op["id"] == "prompt_segment")
    fields = {p["name"]: p for p in prompt["parameters"]}
    assert set(fields) == {"image", "model_profile_id", "scale", "target", "partition_count", "partition_index", "previous"}
    assert fields["target"]["required"] and fields["target"]["enum"] == ["building", "building_instances", "road", "tree", "car"]
    # The shared Go operator descriptor decodes enum into []string.
    params = {p["name"]: p for item in items for p in item["parameters"]}
    assert all(isinstance(v, str) for p in params.values() for v in p.get("enum", []))
    assert [op["id"] for op in items if any(p["name"] == "multi_view" for p in op["parameters"])] == ["instance_segment", "oriented_object_detect"]
    assert params["multi_view"]["type"] == "boolean" and params["multi_view"]["default"] is False
    assert params["scale"]["type"] == "integer" and params["scale"]["default"] == 1
    src, dst = tmp_path / "街区 & A.tif", tmp_path / "mask.tif"
    image(src)
    body = dispatch(src, dst, state.origin)
    state.binding = body["runtime"]["semantic_execution"]
    assert client.post("/api/workflow", json=body).status_code == 403
    for token in ("other", "other-tenant", "missing", "expired"):
        r = client.post("/api/workflow", json=body, headers={"Authorization": "Bearer " + token})
        assert r.status_code == 403, r.text
    for field, value in [("source", "/changed.tif"), ("target", "/other.tif")]:
        altered = json.loads(json.dumps(body))
        node = altered["workflow_def"]["tasks"][0 if field == "source" else 2]
        node["params"]["access_plan"][field]["access"]["path"] = value
        assert client.post("/api/workflow", json=altered, headers=AUTH).status_code == 403
    elsewhere = dispatch(src, dst, "http://other.invalid:8191")
    assert client.post("/api/workflow", json=elsewhere, headers=AUTH).status_code == 403
    state.offline = True
    assert client.post("/api/workflow", json=body, headers=AUTH).status_code == 503
    state.offline = False
    assert state.calls == 0
    # Recomputing the digest cannot replace the attempt frozen by Develop.
    altered = dispatch(src, tmp_path / "replacement.tif", state.origin)
    assert client.post("/api/workflow", json=altered, headers=AUTH).status_code == 403
    forged = dispatch(src, dst, state.origin)
    forged["runtime"]["semantic_execution"]["attempt"] += 1
    assert client.post("/api/workflow", json=forged, headers=AUTH).status_code == 403
    state.redirect = True
    assert client.post("/api/workflow", json=body, headers=AUTH).status_code == 503
    assert not state.leaked and not dst.exists()
    state.redirect = False
    r = client.post("/api/workflow", json=body, headers=AUTH)
    assert r.status_code == 202, r.text
    path = "/api/executions/" + r.json()["execution_id"]
    assert client.get(path).status_code == 404
    assert client.get(path, headers={"Authorization": "Bearer other-tenant"}).status_code == 404
    for _ in range(150):
        status = client.get(path, headers=AUTH)
        if status.json()["status"] not in ("running", "pending"):
            break
        time.sleep(.02)
    assert status.json()["status"] == "success", status.text
    assert status.json()["result"]["window_count"] == state.windows == 8
    assert dst.is_file() and str(tmp_path) not in status.text
    state.revoked = True
    assert client.get(path, headers=AUTH).status_code == 404


@pytest.mark.parametrize("multi_view", [False, True])
def test_instance_binding_and_two_plane_windows(tmp_path, runtime, multi_view):
    state, client = runtime
    src, dst = tmp_path / "input.tif", tmp_path / "instances.tif"
    pixels = image(src)
    body = dispatch(src, dst, state.origin, instance=True, multi_view=multi_view)
    altered = json.loads(json.dumps(body))
    altered["workflow_def"]["tasks"][1]["params"]["multi_view"] = not multi_view
    assert client.post("/api/workflow", json=altered, headers=AUTH).status_code == 403
    state.binding = body["runtime"]["semantic_execution"]
    forged = json.loads(json.dumps(body))
    del forged["runtime"]["semantic_execution"]["instance"]
    assert client.post("/api/workflow", json=forged, headers=AUTH).status_code == 403
    assert state.calls == 0
    state.undeclared = True
    assert client.post("/api/workflow", json=body, headers=AUTH).status_code == 503
    assert not dst.exists() and state.windows == 0
    state.undeclared = False
    r = client.post("/api/workflow", json=body, headers=AUTH)
    assert r.status_code == 202
    path = "/api/executions/" + r.json()["execution_id"]
    for _ in range(200):
        status = client.get(path, headers=AUTH).json()
        if status["status"] not in ("pending", "running"):
            break
        time.sleep(.02)
    assert status["status"] == "success" and status["result"]["marker"] == "distance"
    facts = status["result"]
    labels = gdal.Open(str(dst)).ReadAsArray()
    assert labels.dtype == np.int32 and labels.max() > 1
    if multi_view:
        assert state.windows == facts["window_count"] == 40
        assert facts["multi_view"] is True and facts["scales"] == [1, 2]
        assert facts["rotations"] == [0, 90, 180, 270]
        np.testing.assert_array_equal(labels == -1, pixels[0] == 0)
    else:
        assert state.windows == facts["window_count"] == 8 and "multi_view" not in facts
        np.testing.assert_array_equal(labels > 0, pixels[0] >= 128)


def test_host_cancellation_prevents_publication(tmp_path, runtime):
    state, client = runtime
    src, dst = tmp_path / "input.tif", tmp_path / "output.tif"
    image(src)
    body = dispatch(src, dst, state.origin)
    state.binding = body["runtime"]["semantic_execution"]
    state.cancel = True
    state.denied = threading.Event()
    r = client.post("/api/workflow", json=body, headers=AUTH)
    assert r.status_code == 202
    # Wait for the worker's next authorization check before polling status.
    assert state.denied.wait(timeout=5) and state.revoked
    assert client.get("/api/executions/" + r.json()["execution_id"], headers=AUTH).status_code == 404
    assert state.windows == 1 and not dst.exists()


def test_unconfigured_service_disabled():
    env = dict(os.environ, AI_WORKFLOW_SERVICE_CLIENT_SECRET="")
    proc = subprocess.run([sys.executable, str(ENTRY)], env=env, timeout=10, capture_output=True)
    assert proc.returncode != 0 and b"disabled" in proc.stderr


def test_review_binds_both_inputs_and_publishes_only_counts(tmp_path, runtime):
    state, client = runtime
    src, polygons, dst = tmp_path / "in.tif", tmp_path / "in.geojson", tmp_path / "out.geojson"
    image(src)
    write_features(polygons, [[ring(1, 1, 5, 6)]])
    body = dispatch(src, dst, state.origin, polygons=polygons)
    state.binding = body["runtime"]["semantic_execution"]
    forged = json.loads(json.dumps(body))
    forged["workflow_def"]["tasks"][3]["params"]["access_plan"]["source"]["access"]["path"] = "/other.geojson"
    assert client.post("/api/workflow", json=forged, headers=AUTH).status_code == 403
    assert client.post("/api/operators/building_review/invoke", headers=AUTH).status_code == 403
    assert state.calls == 0
    response = client.post("/api/workflow", json=body, headers=AUTH)
    assert response.status_code == 202
    path = "/api/executions/" + response.json()["execution_id"]
    for _ in range(200):
        status = client.get(path, headers=AUTH).json()
        if status["status"] not in ("pending", "running"):
            break
        time.sleep(.02)
    assert status["status"] == "success" and state.windows == 1
    assert status["result"]["candidate_count"] == 1 and "geometry" not in json.dumps(status)
    assert json.loads(dst.read_text())["features"][0]["properties"]["building_pixels"] == 20


@pytest.mark.parametrize("window_m", [None, 7])
def test_detection_service_and_vector_result(tmp_path, runtime, window_m):
    state, client = runtime
    src, dst = tmp_path / "source.tif", tmp_path / "vehicles.geojson"
    size = 13 if window_m else 9
    image(src, size, size)
    body = dispatch(src, dst, state.origin, detection=True, window_m=window_m)
    state.binding = body["runtime"]["semantic_execution"]
    auth = {"Authorization": "Bearer detection"}
    assert client.post("/api/workflow", json=body, headers=AUTH).status_code == 403
    assert client.post("/api/workflow", json=dict(body, timeout_seconds=9999), headers=auth).status_code == 400
    forged = json.loads(json.dumps(body))
    forged["runtime"]["semantic_execution"]["instance"] = True
    assert client.post("/api/workflow", json=forged, headers=auth).status_code == 403
    assert not dst.exists() and state.windows == 0
    r = client.post("/api/workflow", json=body, headers=auth)
    assert r.status_code == 202, r.text
    path = "/api/executions/" + r.json()["execution_id"]
    assert client.get(path, headers=AUTH).status_code == 404
    for _ in range(200):
        status = client.get(path, headers=auth).json()
        if status["status"] not in ("pending", "running"):
            break
        time.sleep(.02)
    assert status["status"] == "success" and status["result"]["detection_count"] == 1
    assert state.windows == 1 and status["result"]["targets"] == ["car"]
    if window_m:
        result = status["result"]
        assert result["window_m"] == window_m and result["scale"] == 2
        assert result["gsd_m"] == pytest.approx(.224, abs=.002)
        assert result["effective_window_m"] == pytest.approx(32 * result["gsd_m"])
    else:
        assert status["result"]["scale"] == 1 and "window_m" not in status["result"]
    feature, = json.loads(dst.read_text())["features"]
    assert feature["properties"]["label"] == "car" and feature["geometry"]["type"] == "Polygon"
    state.revoked = True
    assert client.get(path, headers=auth).status_code == 404


def test_batch_segment_frozen_target_and_seams(tmp_path, runtime):
    state, client = runtime
    src, dst = tmp_path / "image.tif", tmp_path / "road.tif"
    rgb = image(src, 941, 81)
    body = dispatch(src, dst, state.origin, prompt="road")
    state.binding = body["runtime"]["semantic_execution"]
    auth = {"Authorization": "Bearer prompt"}
    assert client.post("/api/workflow", json=body, headers=AUTH).status_code == 403
    for invalid in ("building", "custom", ["road"]):
        forged = json.loads(json.dumps(body))
        forged["runtime"]["semantic_execution"]["prompt_target"] = invalid
        assert client.post("/api/workflow", json=forged, headers=auth).status_code == 403
    r = client.post("/api/workflow", json=body, headers=auth)
    assert r.status_code == 202, r.text
    path = "/api/executions/" + r.json()["execution_id"]
    assert client.get(path, headers=AUTH).status_code == 404
    for _ in range(200):
        status = client.get(path, headers=auth).json()
        if status["status"] not in ("pending", "running"):
            break
        time.sleep(.025)
    assert status["status"] == "success" and state.windows == 2
    expected = (rgb[0] >= 128).astype(np.uint8)
    expected[40, 470] = 255
    np.testing.assert_array_equal(gdal.Open(str(dst)).ReadAsArray(), expected)
    state.revoked = True
    assert client.get(path, headers=auth).status_code == 404


def test_detection_checkpoint_dispatch(tmp_path, runtime):
    state, client = runtime
    src = tmp_path / "source.tif"
    image(src, 20, 9)
    auth = {"Authorization": "Bearer detection"}
    previous = None
    for index in (1, 2):
        dst = tmp_path / f"part{index}.geojson"
        body = dispatch(src, dst, state.origin, detection=True, polygons=previous, partition=index)
        state.binding = body["runtime"]["semantic_execution"]
        forged = json.loads(json.dumps(body))
        forged["workflow_def"]["tasks"][1]["params"]["partition_count"] = 3
        assert client.post("/api/workflow", json=forged, headers=auth).status_code == 403
        r = client.post("/api/workflow", json=body, headers=auth)
        assert r.status_code == 202, r.text
        path = "/api/executions/" + r.json()["execution_id"]
        for _ in range(200):
            status = client.get(path, headers=auth).json()
            if status["status"] not in ("pending", "running"):
                break
            time.sleep(.02)
        assert status["status"] == "success", status
        result = status["result"]
        assert result["window_count"] == 1 and state.windows == index
        assert result["complete"] == (index == 2)
        assert result["candidate_count" if index == 1 else "detection_count"] == index
        assert "geometry" not in json.dumps(status)
        previous = dst


@pytest.mark.parametrize("cancel", [False, True])
def test_segmentation_resume_checks_both_dispatch_and_live_grant(tmp_path, runtime, cancel):
    state, client = runtime
    src = tmp_path / "rgb.tif"
    rgb = image(src, 20, 9)
    previous = None
    for index in (1, 2):
        dst = tmp_path / f"step{index}.tif"
        body = dispatch(src, dst, state.origin, partition=index, previous=previous)
        state.binding = body["runtime"]["semantic_execution"]
        if previous:
            original = previous.read_bytes()
            forged = json.loads(json.dumps(body))
            forged["workflow_def"]["tasks"][-1]["params"]["access_plan"]["source"]["access"]["path"] = str(src)
            assert client.post("/api/workflow", json=forged, headers=AUTH).status_code == 403
            assert state.windows == 1 and not dst.exists()
            state.cancel = cancel
            state.denied = threading.Event()
        r = client.post("/api/workflow", json=body, headers=AUTH)
        assert r.status_code == 202, r.text
        path = "/api/executions/" + r.json()["execution_id"]
        if previous and cancel:
            assert state.denied.wait(timeout=5) and state.revoked
            assert client.get(path, headers=AUTH).status_code == 404
            assert not dst.exists() and previous.read_bytes() == original
            return
        for _ in range(200):
            status = client.get(path, headers=AUTH).json()
            if status["status"] not in ("pending", "running"):
                break
            time.sleep(.02)
        assert status["status"] == "success", status
        assert status["result"]["complete"] == (index == 2)
        assert status["result"]["window_count"] == 1 and state.windows == index
        assert str(tmp_path) not in json.dumps(status)
        previous = dst
    expected = (rgb[0] >= 128).astype(np.uint8)
    expected[4, 10] = 255
    np.testing.assert_array_equal(gdal.Open(str(dst)).ReadAsArray(), expected)


@pytest.mark.parametrize("scores", [[.6, .8], [.6], [0, 1.1]])
def test_building_window_ids_require_matching_scores(tmp_path, runtime, scores):
    state, client = runtime
    src, dst = tmp_path / "img.tif", tmp_path / "buildings.tif"
    rgb = image(src)
    body = dispatch(src, dst, state.origin, prompt="building_instances")
    state.scores = scores
    state.binding = body["runtime"]["semantic_execution"]
    auth = {"Authorization": "Bearer prompt"}
    forged = json.loads(json.dumps(body))
    forged["runtime"]["semantic_execution"]["prompt_target"] = "building"
    assert client.post("/api/workflow", json=forged, headers=auth).status_code == 403
    result = client.post("/api/workflow", json=body, headers=auth)
    assert result.status_code == 202
    path = "/api/executions/" + result.json()["execution_id"]
    for _ in range(200):
        status = client.get(path, headers=auth).json()
        if status["status"] not in ("pending", "running"):
            break
        time.sleep(.025)
    if scores != [.6, .8]:
        assert status["status"] == "failed" and not dst.exists()
        return
    assert status["status"] == "success" and status["result"]["nodata"] == -1
    from skimage.measure import label
    expected = np.where(rgb[0] >= 128, 2, 1)
    expected[9, 18] = 0
    components = label(expected, connectivity=1)
    components[9, 18] = -1
    np.testing.assert_array_equal(gdal.Open(str(dst)).ReadAsArray(), components)
