import json
from pathlib import Path

from operators import invoke_operator


def plan(source: Path, target: Path):
    return {
        "schema_version": "addp.workflow.access-plan/v1",
        "source": {"kind": "file", "format": "geojson", "access": {"method": "mounted_path", "path": str(source)}},
        "target": {"kind": "file", "format": "glb", "name": target.name, "write_mode": "create",
                   "access": {"method": "mounted_path", "path": str(target)}},
    }


def polygons(path: Path):
    path.write_text(json.dumps({
        "type": "FeatureCollection",
        "crs": {"type": "name", "properties": {"name": "EPSG:32651"}},
        "features": [{"type": "Feature", "properties": {"height_m": 8},
                      "geometry": {"type": "Polygon", "coordinates": [[[350000, 2770000], [350010, 2770000], [350010, 2770010], [350000, 2770010], [350000, 2770000]]]}}],
    }), encoding="utf-8")


def test_tree_model_publishes_procedural_scene(tmp_path):
    source = tmp_path / "trees.geojson"
    target = tmp_path / "trees.glb"
    polygons(source)
    facts = invoke_operator("tree_model", {"access_plan": plan(source, target), "options": {"height_field": "height_m"}})
    assert target.is_file()
    assert facts["conversion"]["tree_count"] == 1
    assert facts["conversion"]["layer"] == "TreeCandidates"


def test_road_model_publishes_thin_road_scene(tmp_path):
    source = tmp_path / "roads.geojson"
    target = tmp_path / "roads.glb"
    polygons(source)
    facts = invoke_operator("road_model", {"access_plan": plan(source, target), "options": {"thickness_m": 0.1}})
    assert target.is_file()
    assert facts["conversion"]["road_count"] == 1
    assert facts["conversion"]["layer"] == "Roads"
