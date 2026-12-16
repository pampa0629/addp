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


def texture_inputs(buildings, *, left=499990, epsg=32650, mode="RGB"):
    from PIL import Image, TiffImagePlugin
    _, model, source = buildings
    invoke_operator("building_extrude", {"access_plan": source})
    raster = model.with_suffix(".tif")
    tags = TiffImagePlugin.ImageFileDirectory_v2()
    tags[33550] = (1., 1., 0.)
    tags[33922] = (0., 0., 0., float(left), 2500020., 0.)
    tags[34735] = (1, 1, 0, 3, 1024, 0, 1, 1, 1025, 0, 1, 1, 3072, 0, 1, epsg)
    image = Image.new(mode, (40, 32), "red")
    image.putpixel((11, 10), (0, 255, 0) if mode == "RGB" else 24)
    image.save(raster, tiffinfo=tags)
    target = model.with_name("textured.glb")
    plan = file_plan(raster, target, "tiff", "glb")
    del plan["target"]
    return target, {"access_plan": file_plan(model, target, "glb", "glb"), "image_access_plan": plan}


def test_roof_uv_matches_pixels_excludes_other_areas_and_preserves_solids(buildings):
    from PIL import Image
    from io import BytesIO
    target, params = texture_inputs(buildings)
    original = buildings[1].read_bytes()
    facts = invoke_operator("building_texture", params)["conversion"]
    assert facts["image_crs"] == facts["crs"] == "EPSG:32650"
    doc, chunks = read_glb(target)
    binary = chunks[1][1]
    view = doc["bufferViews"][doc["images"][0]["bufferView"]]
    with Image.open(BytesIO(binary[view["byteOffset"]:])) as texture:
        assert texture.getpixel((11, 10)) == (0, 255, 0)
        assert texture.getpixel((15, 15)) == texture.getpixel((0, 0)) == (175, 175, 175)
    assert len(doc["meshes"]) == 2
    for mesh in doc["meshes"]:
        wall, roof = mesh["primitives"]
        assert wall["material"] == 0 and "TEXCOORD_0" not in wall["attributes"]
        assert doc["materials"][roof["material"]]["pbrMetallicRoughness"]["baseColorTexture"] == {"index": 0}

        def read(index, dtype, cols):
            ac = doc["accessors"][index]
            start = doc["bufferViews"][ac["bufferView"]]["byteOffset"] + ac.get("byteOffset", 0)
            return np.frombuffer(binary, dtype, ac["count"] * (cols if ac["type"] != "SCALAR" else 1), start).reshape(-1, cols)
        xyz = read(roof["attributes"]["POSITION"], "<f4", 3)
        uv = read(roof["attributes"]["TEXCOORD_0"], "<f4", 2)
        np.testing.assert_allclose(uv * [40, 32], xyz[:, [0, 2]] + [20.5, 15])
        assert (xyz[read(roof["indices"], "<u4", 3), 1] == 10).all()
        assert (xyz[read(wall["indices"], "<u4", 3), 1] == 0).any(axis=1).all()
    with pytest.raises(WorkflowTargetExistsError):
        invoke_operator("building_texture", params)
    assert buildings[1].read_bytes() == original


@pytest.mark.parametrize("options", [{"left": 500005}, {"epsg": 9999}, {"mode": "L"}])
def test_invalid_raster_never_creates_texture(buildings, options):
    target, params = texture_inputs(buildings, **options)
    with pytest.raises(ValueError):
        invoke_operator("building_texture", params)
    assert not target.exists()


def test_texture_requires_independent_read_plan_and_unmodified_source(buildings):
    from addp_common.workflow_access import WorkflowAccessError
    from operators import _write_glb
    target, params = texture_inputs(buildings)
    for plan in (None, params["access_plan"]):
        with pytest.raises(WorkflowAccessError):
            invoke_operator("building_texture", {**params, "image_access_plan": plan})
    doc, chunks = read_glb(buildings[1])
    doc["nodes"][0]["translation"] = [0, 2, 0]
    _write_glb(buildings[1], doc, chunks)
    with pytest.raises(ValueError, match="georeferenced"):
        invoke_operator("building_texture", params)
    assert not target.exists()
