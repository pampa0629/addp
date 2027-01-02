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


def test_large_window_preserves_color_and_review_context(tmp_path):
    item = manifest(tmp_path)
    candidate = item["candidates"][0]
    candidate.update(image_pixel_bbox=[0, 0, 1024, 1024], note="早期已有施工",
                     priority="最高", evidence_grade="A")
    for field in ("early_image", "late_image"):
        ds = gdal.GetDriverByName("GTiff").Create(candidate[field], 1024, 1024, 3, gdal.GDT_Byte)
        for index, value in enumerate((151, 141, 123), 1):
            ds.GetRasterBand(index).Fill(value)
        ds = None
    output = tmp_path / "result.geojson"
    execute_land_conversion_workflow(item, output, allowed_root=tmp_path)
    props = json.loads(output.read_text())["features"][0]["properties"]
    assert props["early_window"]["mean_rgb"] == [151, 141, 123]
    assert props["early_window"]["mean_brightness"] == 138.333
    assert props["early_window"]["brightness_stddev"] == 0
    assert props["formal_enforcement"] is False
    for key in ("note", "priority", "evidence_grade"):
        assert props[key] == candidate[key]


def test_land_conversion_rejects_different_panorama_dimensions(tmp_path):
    body = manifest(tmp_path)
    late = body["candidates"][0]["late_image"]
    ds = gdal.GetDriverByName("GTiff").Create(late, 32, 24, 3, gdal.GDT_Byte)
    ds = None
    with pytest.raises(LandConversionError, match="different pixel dimensions"):
        execute_land_conversion_workflow(body, tmp_path / "result.geojson", allowed_root=tmp_path)
