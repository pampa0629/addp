import json
import time
from pathlib import Path

import numpy as np
from osgeo import gdal

from addp_common.workflow_access import SCHEMA_VERSION
from api_server import create_app


def write_rgb(path: Path, color):
    ds = gdal.GetDriverByName("GTiff").Create(str(path), 16, 12, 3, gdal.GDT_Byte)
    for index, value in enumerate(color, 1):
        ds.GetRasterBand(index).WriteArray(np.full((12, 16), value, dtype=np.uint8))
    ds = None


def test_land_conversion_is_a_standard_authorized_workflow(tmp_path):
    early, late = tmp_path / "early.tif", tmp_path / "late.tif"
    manifest_path, output_path = tmp_path / "manifest.json", tmp_path / "result.geojson"
    write_rgb(early, (40, 120, 50))
    write_rgb(late, (140, 100, 60))
    manifest_path.write_text(json.dumps({
        "schema": "addp.land_conversion_monitor.suspected.v1",
        "status": "user_confirmed",
        "candidates": [{
            "dataset": "demo", "candidate_id": "C-01", "suspected_type": "施工",
            "review_status": "user_confirmed", "image_pixel_bbox": [2, 3, 10, 9],
            "early_image": str(early), "late_image": str(late),
        }],
    }), encoding="utf-8")
    source = {"schema_version": SCHEMA_VERSION, "source": {
        "kind": "file", "format": "json", "access": {"method": "mounted_path", "path": str(manifest_path)},
    }}
    target = {"schema_version": SCHEMA_VERSION, "target": {
        "kind": "file", "format": "geojson", "name": output_path.name, "write_mode": "create",
        "requested_write_mode": "create", "access": {"method": "mounted_path", "path": str(output_path)},
    }}
    body = {
        "input_data": {},
        "runtime": {
            "tenant_id": 8,
            "execution_authorization": {"id": 7, "effects": ["read", "write"]},
            "land_conversion_execution": {"allowed_root": str(tmp_path)},
        },
        "workflow_def": {"tasks": [
            {"id": "load_confirmed_candidates", "operator": "land_conversion_load",
             "params": {"access_plan": source}, "depends_on": []},
            {"id": "dual_temporal_evidence_review", "operator": "land_conversion_review",
             "params": {"manifest": {"$ref": "load_confirmed_candidates", "port": "result"}},
             "depends_on": ["load_confirmed_candidates"]},
            {"id": "save_review_result", "operator": "land_conversion_save",
             "params": {"reviewed": {"$ref": "dual_temporal_evidence_review", "port": "result"},
                        "access_plan": target},
             "depends_on": ["dual_temporal_evidence_review"]},
        ]},
    }
    app = create_app(lambda request: None, lambda request, tenant, operation: None)
    client = app.test_client()
    for field, value in (("manifest", {"schema": "forged"}), ("reviewed", str(early)),
                         ("reviewed", {"$ref": "dual_temporal_evidence_review", "port": "other"})):
        index = 1 if field == "manifest" else 2
        params = body["workflow_def"]["tasks"][index]["params"]
        ref, params[field] = params[field], value
        assert client.post("/api/workflow", json=body).status_code == 400
        params[field] = ref
        assert not output_path.exists()
    auth = body["runtime"]["execution_authorization"]
    auth["id"] = 0
    assert client.post("/api/workflow", json=body).status_code == 400
    auth["id"] = 7
    auth["effects"] = ["read"]
    assert client.post("/api/workflow", json=body).status_code == 400
    auth["effects"] = ["read", "write"]

    def deny(*args):
        raise PermissionError

    forbidden = create_app(deny, deny).test_client()
    assert forbidden.post("/api/workflow", json=body).status_code == 403
    assert not output_path.exists()
    response = client.post("/api/workflow", json=body)
    assert response.status_code == 202
    execution_id = response.json["execution_id"]
    for _ in range(200):
        status = client.get(f"/api/executions/{execution_id}")
        if status.json["status"] not in {"pending", "running"}:
            break
        time.sleep(0.01)
    assert status.json["status"] == "success", status.json
    assert status.json["task_order"] == ["load_confirmed_candidates", "dual_temporal_evidence_review", "save_review_result"]
    assert status.json["result"]["uploaded_files"] == 1
    assert output_path.exists()
    result = json.loads(output_path.read_text(encoding="utf-8"))
    assert result["properties"]["candidate_count"] == 1
    assert result["features"][0]["properties"]["review_status"] == "user_confirmed"
    assert str(tmp_path) not in status.text
    assert result["properties"]["workflow_tasks"] == status.json["task_order"]

    # Editor-generated IDs may differ. A rerun must still refuse replacement.
    previous = output_path.read_bytes()
    tasks = body["workflow_def"]["tasks"]
    tasks[0]["id"] = "source_1"
    tasks[1]["depends_on"] = ["source_1"]
    tasks[1]["params"]["manifest"] = {"$ref": "source_1"}
    response = client.post("/api/workflow", json=body)
    assert response.status_code == 202
    for _ in range(200):
        status = client.get("/api/executions/" + response.json["execution_id"])
        if status.json["status"] not in {"pending", "running"}:
            break
        time.sleep(0.01)
    assert status.json["status"] == "failed"
    assert status.json["error_code"] == "TARGET_ALREADY_EXISTS"
    assert output_path.read_bytes() == previous


def test_land_conversion_rejects_target_outside_bound_root(tmp_path):
    manifest_path = tmp_path / "manifest.json"
    manifest_path.write_text(json.dumps({"schema": "addp.land_conversion_monitor.suspected.v1",
                                         "status": "user_confirmed", "candidates": []}), encoding="utf-8")
    source = {"schema_version": SCHEMA_VERSION, "source": {
        "kind": "file", "format": "json", "access": {"method": "mounted_path", "path": str(manifest_path)},
    }}
    target = {"schema_version": SCHEMA_VERSION, "target": {
        "kind": "file", "format": "geojson", "name": "outside.geojson", "write_mode": "create",
        "access": {"method": "mounted_path", "path": str(tmp_path.parent / "outside.geojson")},
    }}
    definition = {"tasks": [
        {"id": "load_confirmed_candidates", "operator": "land_conversion_load", "params": {"access_plan": source}, "depends_on": []},
        {"id": "dual_temporal_evidence_review", "operator": "land_conversion_review", "params": {"manifest": {"$ref": "load_confirmed_candidates"}}, "depends_on": ["load_confirmed_candidates"]},
        {"id": "save_review_result", "operator": "land_conversion_save", "params": {"reviewed": {"$ref": "dual_temporal_evidence_review"}, "access_plan": target}, "depends_on": ["dual_temporal_evidence_review"]},
    ]}
    app = create_app(lambda request: None, lambda request, tenant, operation: None)
    response = app.test_client().post("/api/workflow", json={
        "input_data": {}, "runtime": {"tenant_id": 8, "execution_authorization": {"id": 7, "effects": ["read", "write"]},
                                          "land_conversion_execution": {"allowed_root": str(tmp_path)}},
        "workflow_def": definition,
    })
    assert response.status_code == 400
