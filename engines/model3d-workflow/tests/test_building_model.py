import json
from collections import Counter

import numpy as np
import pytest

from addp_common.workflow_access import WorkflowTargetExistsError
from glb_validation import read_glb
from operators import ConverterError, invoke_operator
from .test_operators import file_plan


def square(x, y, size):
    return [[x, y], [x+size, y], [x+size, y+size], [x, y+size], [x, y]]


@pytest.fixture
def buildings(tmp_path):
    path, target = tmp_path / "source.geojson", tmp_path / "model.glb"
    # The courtyard is deliberately wound like the exterior.
    outer = square(500000, 2500000, 10)
    hole = square(500002, 2500002, 6)
    other = square(500015, 2500000, 2)
    data = {
        "type": "FeatureCollection",
        "crs": {"type": "name", "properties": {"name": "urn:ogc:def:crs:EPSG::32650"}},
        "features": [
            {"type": "Feature", "properties": {"h": 14.5, "levels": 4},
             "geometry": {"type": "MultiPolygon", "coordinates": [[outer, hole], [other]]}},
            {"type": "Feature", "properties": {},
             "geometry": {"type": "Polygon", "coordinates": [square(500020, 2500000, 1)]}},
        ],
    }
    path.write_text(json.dumps(data))
    return path, target, file_plan(path, target, "geojson", "glb")


@pytest.mark.parametrize("options,height", [
    ({}, 10), ({"height_m": 7.5}, 7.5), ({"height_field": "h"}, 14.5),
    ({"floors_field": "levels", "floor_height_m": 3.25}, 13),
])
def test_building_solids_preserve_courtyard_and_multipart_area(buildings, options, height):
    _, target, plan = buildings
    result = invoke_operator("building_extrude", {"access_plan": plan, "options": {**options, "min_area_m2": 68}})
    facts = result["conversion"]
    assert (facts["input_count"], facts["building_count"], facts["area_m2"]) == (2, 1, 68)
    doc, chunks = read_glb(target)
    assert doc["scenes"][0]["extras"]["origin_m"] == [500010.5, 2500005]
    assert doc["nodes"][0]["extras"]["height_m"] == height
    assert doc["scenes"][0]["extras"]["crs"] == "EPSG:32650"
    binary = chunks[1][1]
    positions, indices = doc["bufferViews"]
    vertices = np.frombuffer(binary[:positions["byteLength"]], "<f4").reshape(-1, 3)
    triangles = np.frombuffer(binary[indices["byteOffset"]:], "<u4").reshape(-1, 3)
    assert set(vertices[:, 1]) == {0, height}
    edges = Counter((a, b) for face in triangles for a, b in zip(face, np.roll(face, -1)))
    assert all(a != b and count == edges[b, a] == 1 for (a, b), count in edges.items())
    a, b, c = vertices[triangles].transpose(1, 0, 2)
    normals = np.cross(b-a, c-a)
    roof = a[:, 1] == height
    assert normals[roof, 1].sum() / 2 == 68
    assert normals[~roof, 1].sum() / 2 == -68
    assert (np.linalg.norm(normals, axis=1) > 0).all()


def test_wgs84_defaults_to_geographic_and_publishes_once(buildings):
    path, target, plan = buildings
    data = json.loads(path.read_text())
    del data["crs"]
    data["features"] = [data["features"][1]]
    data["features"][0]["geometry"]["coordinates"] = [square(114, -22, .0001)]
    path.write_text(json.dumps(data))
    facts = invoke_operator("building_extrude", {"access_plan": plan})["conversion"]
    assert facts["crs"] == "EPSG:32750"
    assert 110 < facts["area_m2"] < 120
    original = target.read_bytes()
    with pytest.raises(WorkflowTargetExistsError):
        invoke_operator("building_extrude", {"access_plan": plan, "options": {"height_m": 20}})
    assert target.read_bytes() == original


@pytest.mark.parametrize("options", [
    {"height_field": "h"}, {"height_field": "h", "floors_field": "levels"},
    {"height_m": True}, {"height_m": 0}, {"height_m": 1e-60}, {"floors_field": "h"},
    {"min_area_m2": -1}, {"min_area_m2": 69}, {"floor_height_m": float("inf")}, {"extra": 1},
])
def test_bad_options_missing_attributes_or_empty_output_never_publish(buildings, options):
    _, target, plan = buildings
    with pytest.raises(ValueError):
        invoke_operator("building_extrude", {"access_plan": plan, "options": options})
    assert not target.exists()


@pytest.mark.parametrize("problem", ["open", "self-intersection", "crs", "missing-crs", "nan", "line"])
def test_bad_geojson_never_publishes_partial_scene(buildings, problem):
    path, target, plan = buildings
    data = json.loads(path.read_text())
    geometry = data["features"][1]["geometry"]
    ring = geometry["coordinates"][0]
    if problem == "open":
        ring.pop()
    elif problem == "self-intersection":
        ring[1], ring[2] = ring[2], ring[1]
    elif problem == "crs":
        data["crs"]["properties"]["name"] = "EPSG:9999"
    elif problem == "missing-crs":
        del data["crs"]
    elif problem == "nan":
        ring[2][0] = float("nan")
    else:
        geometry["type"] = "LineString"
    path.write_text(json.dumps(data))
    with pytest.raises(ValueError):
        invoke_operator("building_extrude", {"access_plan": plan})
    assert not target.exists()


def test_building_requires_new_glb(buildings):
    _, target, plan = buildings
    for patch in ({"write_mode": "replace"}, {"format": "obj"}, {"name": "other.glb"}):
        invalid = {**plan, "target": {**plan["target"], **patch}}
        with pytest.raises(ConverterError):
            invoke_operator("building_extrude", {"access_plan": invalid})
    assert not target.exists()
