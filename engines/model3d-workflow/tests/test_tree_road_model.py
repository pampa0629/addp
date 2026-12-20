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


def test_tree_surfaces_face_outwards():
    import numpy as np
    from tree_model import _mesh

    vertices, faces, _ = _mesh(0, 0, 2, 8, 0.12, 8)
    triangles = np.asarray(vertices)[faces]
    a, b, c = triangles.transpose(1, 0, 2)
    normals = np.cross(b - a, c - a)
    radial = triangles.mean(axis=1)
    radial[:, 1] = 0
    assert ((radial * normals).sum(axis=1) > 0).all()


def test_road_island_can_touch_outer_ring_at_a_vertex(tmp_path):
    source = tmp_path / "roads.geojson"
    target = tmp_path / "roads.glb"
    polygons(source)
    data = json.loads(source.read_text())
    data["features"][0]["geometry"]["coordinates"].append(
        [[350000, 2770000], [350002, 2770004], [350004, 2770002], [350000, 2770000]])
    source.write_text(json.dumps(data))
    result = invoke_operator("road_model", {"access_plan": plan(source, target)})
    assert result["conversion"]["road_count"] == 1
