from pathlib import Path
import json
import numpy as np
from osgeo import gdal
import pytest

from land_conversion import LandConversionError, execute_land_conversion_workflow


def write_rgb(path: Path, color):
    driver = gdal.GetDriverByName("GTiff")
    ds = driver.Create(str(path), 16, 12, 3, gdal.GDT_Byte)
    for idx, value in enumerate(color, 1):
        ds.GetRasterBand(idx).WriteArray(np.full((12, 16), value, dtype=np.uint8))
    ds.FlushCache()
    ds = None


def manifest(tmp_path):
    early, late = tmp_path / "early.tif", tmp_path / "late.tif"
    write_rgb(early, (40, 120, 50)); write_rgb(late, (140, 100, 60))
    return {
        "schema": "addp.land_conversion_monitor.suspected.v1",
        "status": "user_confirmed",
        "candidates": [{
            "dataset": "示例", "candidate_id": "C-01", "suspected_type": "施工",
            "confidence": "medium", "review_status": "user_confirmed",
            "user_confirmation": "test", "image_pixel_bbox": [2, 3, 10, 9],
            "early_image": str(early), "late_image": str(late)
        }]
    }


def test_land_conversion_workflow_writes_evidence_geojson(tmp_path):
    output = tmp_path / "result.geojson"
    result = execute_land_conversion_workflow(manifest(tmp_path), output, allowed_root=tmp_path)
    assert result["status"] == "success"
    assert result["task_order"] == ["load_confirmed_candidates", "dual_temporal_evidence_review", "save_review_result"]
    body = json.loads(output.read_text())
    assert body["properties"]["candidate_count"] == 1
    feature = body["features"][0]
    assert feature["properties"]["review_status"] == "user_confirmed"
    assert feature["geometry"]["coordinates"][0][0] == [2, 3]
    assert feature["properties"]["early_window"]["valid_pixel_count"] == 48
    assert feature["properties"]["late_window"]["mean_rgb"] == [140.0, 100.0, 60.0]


def test_land_conversion_workflow_rejects_outside_root(tmp_path):
    body = manifest(tmp_path)
    body["candidates"][0]["early_image"] = "/tmp/outside.jpg"
    with pytest.raises(LandConversionError, match="outside the authorized root"):
        execute_land_conversion_workflow(body, tmp_path / "result.geojson", allowed_root=tmp_path)


def test_land_conversion_workflow_rejects_mismatched_bbox(tmp_path):
    body = manifest(tmp_path)
    body["candidates"][0]["image_pixel_bbox"] = [2, 3, 30, 9]
    with pytest.raises(LandConversionError, match="outside the source image"):
        execute_land_conversion_workflow(body, tmp_path / "result.geojson", allowed_root=tmp_path)


def test_land_conversion_workflow_rejects_invalid_graph(tmp_path):
    with pytest.raises(LandConversionError, match="workflow_def.tasks must be a non-empty array"):
        execute_land_conversion_workflow(manifest(tmp_path), tmp_path / "result.geojson", workflow_def={"tasks": []}, allowed_root=tmp_path)
