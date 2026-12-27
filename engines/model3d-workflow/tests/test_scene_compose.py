import math

import numpy as np
import pytest

from addp_common.workflow_access import WorkflowAccessError, WorkflowTargetExistsError
from glb_validation import read_glb, validate_glb
from operators import ConverterError, _write_glb, invoke_operator
from .test_operators import file_plan
from .test_vehicle_model import box, inputs


def surface(path, name="Aerial", shift=0):
    # Local y = 2 + x/10 - z/20. The car's center is (1, -2.5).
    xz = np.array([[-8, -8], [-8, 8], [8, -8], [8, -8], [-8, 8], [8, 8]])
    x, z = xz.T
    xyz = np.column_stack((x, 2 + x/10 - z/20 + shift, z)).astype('<f4')
    frame = dict(crs="EPSG:32650", origin_m=[500000, 2500000], axes="east,up,south",
                 layer=name, datum_offset_m=50)
    doc = dict(asset=dict(version="2.0"), scene=0, scenes=[dict(nodes=[0], extras=frame)],
               nodes=[dict(name=name, mesh=0)], meshes=[dict(primitives=[dict(attributes=dict(POSITION=0))])],
               accessors=[dict(bufferView=0, componentType=5126, type="VEC3", count=6,
                               min=xyz.min(0).tolist(), max=xyz.max(0).tolist())],
               buffers=[dict(byteLength=xyz.nbytes)], bufferViews=[dict(buffer=0, byteLength=xyz.nbytes)])
    _write_glb(path, doc, [(b"BIN\0", xyz.tobytes())])


def plans(base, layer, target):
    second = file_plan(layer, target, "glb", "glb")
    del second["target"]
    return dict(access_plan=file_plan(base, target, "glb", "glb"), layer_access_plan=second)


@pytest.fixture
def scene_files(tmp_path):
    layer, params = inputs(tmp_path, [box()])
    invoke_operator("vehicle_model", params)
    folder = tmp_path / "base"
    folder.mkdir()
    base = folder / layer.name
    surface(base)
    return base, layer, tmp_path / "composed.glb"


def test_seats_vehicle_on_sloped_road_and_preserves_mesh_references(scene_files):
    base, layer, target = scene_files
    roads = target.with_name("roads.glb")
    surface(roads, "Roads", .03)
    street = target.with_name("street.glb")
    invoke_operator("scene_compose", plans(base, roads, street))
    facts = invoke_operator("scene_compose", plans(street, layer, target))["conversion"]
    assert facts["terrain_placed"] and facts["translation_m"] == [1, 0, -2.5]
    doc = validate_glb(target, basic_static=True)
    assert doc["scenes"][0]["extras"]["layers"] == ["Roads", "Vehicles"]
    group = doc["nodes"][doc["scenes"][0]["nodes"][-1]]
    car = doc["nodes"][group["children"][0]]
    assert car["translation"] == pytest.approx([1, 2.255, -2.5])
    q = np.array(car["rotation"])
    up = np.array([0., 1., 0.])
    v = 2 * np.cross(q[:3], up)
    normal = np.array([-.1, 1., .05])
    assert up + q[3]*v + np.cross(q[:3], v) == pytest.approx(normal / np.linalg.norm(normal))
    assert car["extras"]["heading_known"] is False
    assert car["mesh"] == 2 and len(doc["images"]) == 8
    assert read_glb(target)[1][1][1] == read_glb(street)[1][1][1] + read_glb(layer)[1][1][1]
    roots = [doc["nodes"][i] for i in doc["scenes"][0]["nodes"]]
    assert "translation" not in group  # Wheels already sit on the sampled road.
    saved = target.read_bytes()
    with pytest.raises(WorkflowTargetExistsError):
        invoke_operator("scene_compose", plans(base, layer, target))
    assert target.read_bytes() == saved
    with pytest.raises(ValueError, match="distinct"):
        invoke_operator("scene_compose", plans(target, layer, target.with_name("duplicate.glb")))


def test_vertical_datum_and_nested_transforms(scene_files):
    base, layer, target = scene_files
    surface(layer, "TreeCandidates")
    doc, chunks = read_glb(layer)
    doc["scenes"][0]["extras"].update(origin_m=[500001, 2499995], datum_offset_m=43)
    doc["nodes"].append(dict(mesh=0, translation=[1, 2, 3]))
    doc["nodes"][0] = dict(children=[1], translation=[4, 5, 6])
    _write_glb(layer, doc, chunks)
    invoke_operator("scene_compose", plans(base, layer, target))
    nodes = validate_glb(target, basic_static=True)["nodes"]
    assert nodes[1]["translation"] == [5, -2, 11]
    assert nodes[1]["children"] == [2] and nodes[2]["translation"] == [1, 2, 3]


@pytest.mark.parametrize("problem", ["crs", "axis", "origin", "outside", "missing_tread", "bad_index",
                                     "write", "format", "replace", "datum", "sparse"])
def test_bad_scene_inputs_do_not_publish(scene_files, problem):
    base, layer, target = scene_files
    doc, chunks = read_glb(layer)
    frame = doc["scenes"][0]["extras"]
    params = plans(base, layer, target)
    if problem == "crs":
        frame["crs"] = "EPSG:32649"
    elif problem == "axis":
        frame["axes"] = "east,north,up"
    elif problem == "origin":
        frame["origin_m"][0] = math.inf
    elif problem == "outside":
        frame["origin_m"][1] += 30
    elif problem == "missing_tread":
        next(m for m in doc["materials"] if m["name"] == "rubber")["name"] = "other"
    elif problem == "bad_index":
        doc["meshes"][0]["primitives"][0]["attributes"]["NORMAL"] = -1
    elif problem == "sparse":
        doc["accessors"][0]["sparse"] = {}
    elif problem == "write":
        params["layer_access_plan"]["target"] = params["access_plan"]["target"]
    elif problem == "format":
        params["layer_access_plan"]["source"]["format"] = "tiff"
    elif problem == "replace":
        params["access_plan"]["target"]["write_mode"] = "replace"
    elif problem == "datum":
        del frame["vehicle_style"]
        frame["layer"] = "TreeCandidates"
    _write_glb(layer, doc, chunks)
    with pytest.raises((ValueError, ConverterError, WorkflowAccessError)):
        invoke_operator("scene_compose", params)
    assert not target.exists()


def test_flat_building_and_vehicle_models_can_be_composed(scene_files):
    base, layer, target = scene_files
    footprint = layer.with_suffix(".geojson")
    invoke_operator("building_extrude", {"access_plan": file_plan(
        footprint, base.with_name("flat.glb"), "geojson", "glb")})
    facts = invoke_operator("scene_compose", plans(base.with_name("flat.glb"), layer, target))["conversion"]
    assert facts["layer"] == "Vehicles" and not facts["terrain_placed"]
    doc = validate_glb(target, basic_static=True)
    assert doc["nodes"][0]["extras"]["height_m"] == 10
    assert doc["nodes"][1]["translation"] == [0, 0, 0]


def test_flat_aerial_with_road_solids_trees_and_seated_vehicles(scene_files):
    base, layer, target = scene_files
    doc, chunks = read_glb(base)
    del doc["scenes"][0]["extras"]["datum_offset_m"]
    xyz = np.frombuffer(chunks[1][1], "<f4").copy().reshape(-1, 3)
    xyz[:, 1] = 0
    doc["accessors"][0].update(min=xyz.min(0).tolist(), max=xyz.max(0).tolist())
    _write_glb(base, doc, [(b"BIN\0", xyz.tobytes())])
    source = layer.with_suffix(".geojson")
    for op in ("road_model", "tree_model"):
        overlay = target.with_name(op + ".glb")
        invoke_operator(op, {"access_plan": file_plan(source, overlay, "geojson", "glb")})
        composed = target.with_name("with_" + op + ".glb")
        invoke_operator("scene_compose", plans(base, overlay, composed))
        base = composed
    invoke_operator("scene_compose", plans(base, layer, target))
    result = validate_glb(target, basic_static=True)
    scene = result["scenes"][0]
    assert scene["extras"]["layers"] == ["Roads", "TreeCandidates", "Vehicles"]
    roots = [result["nodes"][i] for i in scene["nodes"]]
    assert roots[1]["translation"] == [0, 0.04, 0]
    car = result["nodes"][roots[-1]["children"][0]]
    assert car["translation"][1] == pytest.approx(0.12)
    assert "translation" not in roots[-1]


def test_scene_compose_allows_explicit_ground_clearance(scene_files):
    base, layer, target = scene_files
    doc, chunks = read_glb(base)
    del doc["scenes"][0]["extras"]["datum_offset_m"]
    xyz = np.frombuffer(chunks[1][1], "<f4").copy().reshape(-1, 3)
    xyz[:, 1] = 0
    doc["accessors"][0].update(min=xyz.min(0).tolist(), max=xyz.max(0).tolist())
    _write_glb(base, doc, [(b"BIN\0", xyz.tobytes())])
    roads = target.with_name("roads-clearance.glb")
    invoke_operator("road_model", {"access_plan": file_plan(
        layer.with_suffix(".geojson"), roads, "geojson", "glb")})
    composed = target.with_name("clearance.glb")
    params = plans(base, roads, composed)
    result = invoke_operator("scene_compose", {**params, "options": {"ground_clearance_m": 0.12}})
    assert result["conversion"]["ground_clearance_m"] == 0.12
    scene = validate_glb(composed, basic_static=True)
    root = scene["nodes"][scene["scenes"][0]["nodes"][-1]]
    assert root["translation"] == [0.0, 0.12, 0.0]
    assert root["extras"]["vertical_clearance_m"] == 0.12
