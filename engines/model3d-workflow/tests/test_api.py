import sys
import time
from pathlib import Path

import pytest


for parent in Path(__file__).resolve().parents:
    contract_path = parent / "docs" / "workflow_operator_contract.py"
    if contract_path.exists():
        sys.path.insert(0, str(contract_path.parent))
        break

from workflow_operator_contract import assert_operator_metadata_contract


WRITE_RUNTIME = {
    "tenant_id": 7,
    "execution_authorization": {"id": 71, "effects": ["read", "write"]},
}


@pytest.fixture
def client():
    from api_server import app, executions

    app.config["TESTING"] = True
    executions.clear()
    with app.test_client() as client:
        yield client


@pytest.mark.parametrize("ifc_available,expected_code,status", [(True, 200, "healthy"), (False, 503, "unhealthy")])
def test_health_requires_complete_catalog(client, monkeypatch, ifc_available, expected_code, status):
    import api_server
    monkeypatch.setattr(api_server, "converter_dependencies", lambda: {
        "assimp": {"required": True, "available": True},
        "ifcconvert": {"required": True, "available": ifc_available},
    })
    response = client.get("/health")
    assert response.status_code == expected_code
    data = response.get_json()
    assert data["status"] == status
    assert data["service"] == "model3d-workflow-engine"
    assert data["version"] == "1.0.0"
    assert data["operators_count"] == 29
    assert "conversion_ready" not in data
    assert data["dependencies"]["ifcconvert"]["available"] == ifc_available


def test_get_operators(client):
    response = client.get("/api/operators")
    assert response.status_code == 200
    data = response.get_json()
    assert data["status"] == "success"
    assert data["count"] == 29
    assert_operator_metadata_contract(data["operators"], expected_engine_type="model3d_workflow")


def test_workflow_endpoint_rejects_invalid_definition(client):
    response = client.post("/api/workflow", json={"workflow_def": {}})
    assert response.status_code == 400
    data = response.get_json()
    assert data["error_code"] == "WORKFLOW_INVALID"


def test_workflow_endpoint_runs_asynchronously(client, monkeypatch):
    import api_server

    monkeypatch.setattr(api_server, "invoke_operator", lambda operator, params, timeout_seconds=None: {"operator": operator})
    response = client.post("/api/workflow", json={
        "workflow_def": {"tasks": [
            {"id": "convert", "operator": "osgb_to_glb", "params": {}, "depends_on": []}
        ]},
        "runtime": WRITE_RUNTIME,
    })
    assert response.status_code == 202
    execution_id = response.get_json()["execution_id"]
    deadline = time.time() + 2
    while time.time() < deadline:
        status = client.get(f"/api/executions/{execution_id}").get_json()
        if status["status"] == "success":
            break
        time.sleep(0.01)
    assert status["result"] == {"operator": "osgb_to_glb"}
    assert status["all_results"] == {"convert": {"operator": "osgb_to_glb"}}
    assert status["task_order"] == ["convert"]
    assert [entry["event"] for entry in status["logs"]] == [
        "workflow_started", "task_progress", "task_progress", "workflow_succeeded",
    ]
    assert status["logs"][-1]["level"] == "INFO"


def test_workflow_status_exposes_standard_failure_log(client, monkeypatch):
    import api_server
    from operators import ConverterError

    def fail_operator(operator, params, timeout_seconds=None):
        raise ConverterError("TEST_FAILURE", "deterministic test failure")

    monkeypatch.setattr(api_server, "invoke_operator", fail_operator)
    response = client.post("/api/workflow", json={
        "workflow_def": {"tasks": [
            {"id": "convert", "operator": "osgb_to_glb", "params": {}, "depends_on": []}
        ]},
        "runtime": WRITE_RUNTIME,
    })
    assert response.status_code == 202
    execution_id = response.get_json()["execution_id"]
    deadline = time.time() + 2
    status = None
    while time.time() < deadline:
        status = client.get(f"/api/executions/{execution_id}").get_json()
        if status["status"] == "failed":
            break
        time.sleep(0.01)
    assert status["status"] == "failed"
    assert [entry["event"] for entry in status["logs"]] == [
        "workflow_started", "task_progress", "workflow_failed",
    ]
    assert status["logs"][-1]["level"] == "ERROR"


def test_workflow_endpoint_rejects_insufficient_execution_authorization(client):
    response = client.post("/api/workflow", json={
        "workflow_def": {"tasks": [
            {"id": "convert", "operator": "osgb_to_glb", "params": {}, "depends_on": []}
        ]},
        "runtime": {"tenant_id": 7, "execution_authorization": {"id": 71, "effects": ["read"]}},
    })

    assert response.status_code == 400
    assert response.get_json()["error_code"] == "WORKFLOW_INVALID"


def test_invoke_unknown_operator(client):
    response = client.post("/api/operators/unknown/invoke", json={"params": {}})
    assert response.status_code == 404
    data = response.get_json()
    assert data["error_code"] == "OPERATOR_NOT_FOUND"
    assert "execution_id" in data


def test_invoke_requires_params_object(client):
    response = client.post("/api/operators/osgb_scene_to_3dtiles/invoke", json={})
    assert response.status_code == 400
    data = response.get_json()
    assert data["error_code"] == "INVALID_PARAMS"


def test_invoke_scene_success_and_execution_status(client, tmp_path, monkeypatch):
    import operators

    source = tmp_path / "scene"
    target = tmp_path / "tiles"
    source.mkdir()

    def fake_run_command(command, timeout_seconds):
        runtime_target = Path(command[-1])
        runtime_target.mkdir(exist_ok=True)
        (runtime_target / "tileset.json").write_text("{}", encoding="utf-8")
        (runtime_target / "0.b3dm").write_bytes(b"tile")
        return operators.CommandResult(returncode=0, stdout="ok")

    monkeypatch.setattr(operators, "run_command", fake_run_command)
    monkeypatch.setenv("MODEL3D_CONVERTER_BIN", sys.executable)

    response = client.post(
        "/api/operators/osgb_scene_to_3dtiles/invoke",
        json={
            "params": {
                "access_plan": {
                    "schema_version": "addp.workflow.access-plan/v1",
                    "source": {"kind": "directory", "format": "osgb_scene", "access": {"method": "mounted_path", "path": str(source)}},
                    "target": {"kind": "directory", "format": "3dtiles", "name": "tiles", "write_mode": "create", "access": {"method": "mounted_path", "path": str(target)}},
                }
            }
        },
    )

    assert response.status_code == 200
    data = response.get_json()
    assert data["status"] == "success"
    assert data["result"]["tileset_ref"] == "tileset.json"
    assert data["result"]["tile_count"] == 1

    status_response = client.get(f"/api/executions/{data['execution_id']}")
    assert status_response.status_code == 200
    status = status_response.get_json()
    assert status["status"] == "success"
    assert status["progress"] == 100


def test_converter_unavailable_response(client, tmp_path, monkeypatch):
    monkeypatch.setenv("MODEL3D_CONVERTER_BIN", str(tmp_path / "missing_converter"))
    source = tmp_path / "source"
    source.mkdir()

    response = client.post(
        "/api/operators/osgb_scene_to_3dtiles/invoke",
        json={
            "params": {
                "access_plan": {
                    "schema_version": "addp.workflow.access-plan/v1",
                    "source": {"kind": "directory", "format": "osgb_scene", "access": {"method": "mounted_path", "path": str(source)}},
                    "target": {"kind": "directory", "format": "3dtiles", "name": "target", "write_mode": "create", "access": {"method": "mounted_path", "path": str(tmp_path / "target")}},
                }
            }
        },
    )

    assert response.status_code == 503
    data = response.get_json()
    assert data["status"] == "failed"
    assert data["error_code"] == "CONVERTER_UNAVAILABLE"


def test_register_to_system_posts_model3d_workflow_payload(monkeypatch, tmp_path):
    import addp_common.client
    import api_server

    calls = []

    def fake_register_runtime_engine(system_url, client_id, client_secret, payload):
        calls.append((system_url, client_id, client_secret, payload))
        return 202, '{"engine_id":1}'

    monkeypatch.setattr(addp_common.client, "register_runtime_engine", fake_register_runtime_engine)
    monkeypatch.setenv("SYSTEM_URL", "http://system:8180")
    monkeypatch.setenv("MODEL3D_WORKFLOW_SERVICE_CLIENT_SECRET", "model3d-secret")
    monkeypatch.setenv("PORT", "8101")
    monkeypatch.setenv("MODEL3D_CONVERTER_BIN", sys.executable)
    monkeypatch.setenv("MODEL3D_IFC_CONVERTER_BIN", sys.executable)
    monkeypatch.setenv("MODEL3D_MESH_CONVERTER_BIN", sys.executable)
    monkeypatch.setenv("MODEL3D_BLENDER_BIN", sys.executable)
    addon = tmp_path / "source"
    addon.mkdir()
    (addon / "import_max.py").write_text("# engine-bound test fixture")
    monkeypatch.setenv("MODEL3D_MAX_ADDON_PATH", str(addon))

    assert api_server.register_to_system() is True
    assert calls == [(
        "http://system:8180",
        "addp-model3d",
        "model3d-secret",
        {
                "engine_type": "model3d_workflow",
                "name": "Model3D 工作流引擎",
                "description": "三维建模与格式转换工作流运行时，转换算子支持受控 direct 调用",
                "connection_info": {"protocol": "http", "port": 8101, "host": "localhost"},
                "capabilities": {
                    "schema_version": "engine.capabilities/v1",
                    "engine_type": "model3d_workflow",
                    "engine_family": "workflow",
                    "compute": {
                        "workflow": {
                            "supported": True,
                            "runtime_api": "addp.workflow/v1",
                            "dynamic_operators": True,
                        }
                    },
                },
                "is_builtin": True,
            },
    )]


def test_registration_is_independent_of_missing_converters(monkeypatch):
    import api_server
    monkeypatch.setattr(api_server, "converter_dependencies", lambda: {"ifcconvert": {"available": False, "required": True}})
    calls = []
    monkeypatch.setattr("addp_common.client.register_runtime_engine", lambda *args: (calls.append(args) or (202, "accepted")))
    assert api_server.register_to_system() is True
    assert len(calls) == 1


def test_script_entry_defers_registration_until_listener(monkeypatch):
    import api_server
    import runpy
    from unittest.mock import patch
    from addp_common.client.runtime_registration import register_after_listener

    monkeypatch.setenv("PORT", "28101")
    with patch("threading.Thread") as thread, patch("flask.Flask.run") as run:
        runpy.run_path(api_server.__file__, run_name="__main__")
    thread.assert_called_once()
    assert thread.call_args.kwargs["target"] is register_after_listener
    callback, port = thread.call_args.kwargs["args"]
    assert callable(callback) and port == 28101
    assert thread.call_args.kwargs["daemon"] is True
    run.assert_called_once()


@pytest.mark.parametrize("name", ["building_extrude", "building_texture", "building_facade", "building_roof_reconstruct", "terrain_model", "building_ground", "road_drape", "tree_ground", "vehicle_model", "scene_compose", "glb_to_html"])
def test_scene_requires_workflow_and_write_effect(client, name):
    denied = client.post(f"/api/operators/{name}/invoke", json={"params": {}})
    assert denied.status_code == 403
    assert denied.get_json()["error_code"] == "DIRECT_NOT_SUPPORTED"
    denied = client.post("/api/workflow", json={
        "workflow_def": {"tasks": [{"id": "build", "operator": name, "params": {}, "depends_on": []}]},
        "runtime": {"tenant_id": 7, "execution_authorization": {"id": 71, "effects": ["read"]}},
    })
    assert denied.status_code == 400
    assert denied.get_json()["error_code"] == "WORKFLOW_INVALID"


def test_vehicle_operator_language_and_category(client):
    response = client.get("/api/operators", query_string={"category": "3D modeling"},
                          headers={"Accept-Language": "en"})
    vehicle = next(op for op in response.get_json()["operators"] if op["id"] == "vehicle_model")
    roof = next(op for op in response.get_json()["operators"] if op["id"] == "building_roof_reconstruct")
    assert roof["display_name"] == "Building roof reconstruction"
    assert roof["category_path"] == ["3D modeling", "Buildings"]
    assert [p["name"] for p in roof["parameters"]] == ["access_plan", "roof_access_plan"]
    assert vehicle["display_name"] == "Vehicle instance modeling"
    assert vehicle["category_path"] == ["3D modeling", "Vehicles"]


@pytest.mark.parametrize("operator", ["building_extrude", "vehicle_model"])
def test_model_workflow_publishes_a_valid_glb(client, tmp_path, operator):
    import json
    from glb_validation import validate_glb
    from .test_operators import file_plan

    source = tmp_path / "footprint.geojson"
    target = tmp_path / "building.glb"
    params = {"access_plan": file_plan(source, target, "geojson", "glb")}
    if operator == "vehicle_model":
        source.write_text(json.dumps({
            "type": "FeatureCollection",
            "features": [{"type": "Feature", "properties": {"label": "small-vehicle", "score": .8},
                          "geometry": {"type": "Polygon", "coordinates": [
                              [[114, 22], [114.00005, 22], [114.00005, 22.00002], [114, 22.00002], [114, 22]],
                          ]}}],
        }))
    else:
        source.write_text(json.dumps({
            "type": "FeatureCollection",
            "crs": {"type": "name", "properties": {"name": "urn:ogc:def:crs:EPSG::3857"}},
            "features": [{"type": "Feature", "properties": {"floors": 4},
                          "geometry": {"type": "Polygon", "coordinates": [
                              [[0, 0], [10, 0], [10, 10], [0, 10], [0, 0]],
                          ]}}],
        }))
        params["options"] = {"floors_field": "floors"}
    response = client.post("/api/workflow", json={
        "workflow_def": {"tasks": [{"id": "build", "operator": operator, "params": params, "depends_on": []}]},
        "runtime": WRITE_RUNTIME,
    })
    assert response.status_code == 202
    execution_id = response.get_json()["execution_id"]
    deadline = time.monotonic() + 5
    while time.monotonic() < deadline:
        status = client.get(f"/api/executions/{execution_id}").get_json()
        if status["status"] in ("success", "failed"):
            break
        time.sleep(0.01)
    assert status["status"] == "success", status
    if operator == "vehicle_model":
        assert status["result"]["conversion"]["vehicle_count"] == 1
        assert validate_glb(target, basic_static=True)["nodes"][0]["extras"]["score"] == .8
        return
    assert status["result"]["conversion"]["building_count"] == 1
    assert validate_glb(target, basic_static=True)["nodes"][0]["extras"]["height_m"] == 12
