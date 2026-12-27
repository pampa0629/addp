from pathlib import Path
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


def test_footprint_heuristic_is_continuous_and_records_low_confidence(buildings):
    _, target, plan = buildings
    result = invoke_operator("building_extrude", {
        "access_plan": plan,
        "options": {"height_strategy": "footprint_heuristic"},
    })
    assert result["conversion"]["height_mode"] == "footprint_heuristic"
    doc, _ = read_glb(target)
    assert doc["scenes"][0]["extras"]["height_method"] == "bounded_area_shape_estimate"
    assert doc["scenes"][0]["extras"]["height_confidence"] == 0.35
    heights = [node["extras"]["height_m"] for node in doc["nodes"]]
    assert len(set(heights)) == 2
    assert all(4 <= height <= 24 for height in heights)
    assert all(node["extras"]["height_source"] == "footprint_heuristic"
               and node["extras"]["height_confidence"] == 0.35
               for node in doc["nodes"])


def test_gable_roof_has_ridge_and_preserves_building_height(buildings):
    _, target, plan = buildings
    invoke_operator("building_extrude", {
        "access_plan": plan,
        "options": {"roof_style": "gable", "roof_pitch_deg": 18},
    })
    doc, chunks = read_glb(target)
    binary = chunks[1][1]
    vertices = np.frombuffer(binary[:doc["bufferViews"][0]["byteLength"]], "<f4").reshape(-1, 3)
    assert vertices[:, 1].min() == 0
    assert vertices[:, 1].max() == 10
    assert len(set(vertices[:, 1])) > 2
    assert doc["scenes"][0]["extras"]["roof_style"] == "gable"
    assert doc["nodes"][0]["extras"]["roof_style"] == "gable"


@pytest.mark.parametrize("options", [
    {"facade_style_field": 1}, {"facade_style_field": "h"},
    {"height_field": "h"}, {"height_field": "h", "floors_field": "levels"},
    {"height_m": True}, {"height_m": 0}, {"height_m": 1e-60}, {"floors_field": "h"},
    {"min_area_m2": -1}, {"min_area_m2": 69}, {"floor_height_m": float("inf")}, {"extra": 1},
    {"height_strategy": "attribute"}, {"height_strategy": "floors"},
    {"height_strategy": "fixed", "height_field": "h"},
    {"height_strategy": "attribute", "floors_field": "levels"},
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


def texture_inputs(buildings, *, left=499990, epsg=32650, mode="RGB", options=None):
    from PIL import Image, TiffImagePlugin
    _, model, source = buildings
    invoke_operator("building_extrude", {"access_plan": source, "options": options or {}})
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


def test_building_texture_can_generate_procedural_wall_texture(buildings):
    target, params = texture_inputs(buildings)
    params = {**params, "options": {"wall_texture": "procedural"}}
    facts = invoke_operator("building_texture", params)["conversion"]
    assert facts["wall_texture"] == "procedural"
    assert facts["facade_walls"] > 0
    doc, _ = read_glb(target)
    assert doc["scenes"][0]["extras"]["facade"]["source"] == "procedural"
    assert any(len(mesh["primitives"]) == 3 for mesh in doc["meshes"])
    assert len(doc["images"]) >= 2


@pytest.mark.parametrize("options", [{"wall_texture": "bad"}, {"wall_texture": 1}, {"other": 1}])
def test_building_texture_rejects_unknown_wall_texture_options(buildings, options):
    target, params = texture_inputs(buildings)
    with pytest.raises(ConverterError):
        invoke_operator("building_texture", {**params, "options": options})
    assert not target.exists()


def test_large_texture_is_downsampled_with_georeference_preserved(buildings):
    from io import BytesIO
    from PIL import Image, TiffImagePlugin

    source, model, source_plan = buildings
    invoke_operator("building_extrude", {"access_plan": source_plan})
    raster = model.with_name("large.tif")
    tags = TiffImagePlugin.ImageFileDirectory_v2()
    tags[258] = (8, 8, 8)
    tags[262] = 2
    tags[274] = 1
    tags[33550] = (1., 1., 0.)
    tags[33922] = (0., 0., 0., 500000., 2500020., 0.)
    tags[34735] = (1, 1, 0, 3, 1024, 0, 1, 1, 1025, 0, 1, 1, 3072, 0, 1, 32650)
    Image.new("RGB", (4200, 4000), "red").save(raster, tiffinfo=tags, compression="tiff_deflate")
    target = model.with_name("large-textured.glb")
    image_plan = file_plan(raster, target, "tiff", "glb")
    del image_plan["target"]
    invoke_operator("building_texture", {
        "access_plan": file_plan(model, target, "glb", "glb"),
        "image_access_plan": image_plan,
    })
    doc, chunks = read_glb(target)
    image = doc["images"][0]
    view = doc["bufferViews"][image["bufferView"]]
    with Image.open(BytesIO(chunks[1][1][view["byteOffset"]:])) as embedded:
        assert max(embedded.size) <= 4096
        assert embedded.width * embedded.height <= 16_777_216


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
    with pytest.raises(ValueError, match="georeferenced"):
        invoke_operator("building_facade", {"access_plan": params["access_plan"]})
    assert not target.exists()


def test_facade_requires_at_least_one_sufficiently_wide_wall(buildings):
    source, model, plan = buildings
    data = json.loads(source.read_text())
    data["features"] = data["features"][1:]
    source.write_text(json.dumps(data))
    invoke_operator("building_extrude", {"access_plan": plan})
    target = model.with_name("narrow.glb")
    with pytest.raises(ValueError, match="No walls wide enough"):
        invoke_operator("building_facade", {"access_plan": file_plan(model, target, "glb", "glb")})
    assert not target.exists()


@pytest.mark.parametrize("with_roof,style", [(False, "office"), (True, "residential")])
def test_facade_preserves_geometry_and_roof_and_separates_wall_uv(buildings, with_roof, style):
    from io import BytesIO
    from PIL import Image
    target, texture = texture_inputs(buildings)
    if with_roof:
        invoke_operator("building_texture", texture)
        model = target
    else:
        model = buildings[1]
    output = target.with_name("facade.glb")
    options = {"facade_style": style, "bay_width_m": 3., "floor_height_m": 3.2}
    params = {"access_plan": file_plan(model, output, "glb", "glb"), "options": options}
    before, source = read_glb(model)
    facts = invoke_operator("building_facade", params)["conversion"]
    assert facts["facade_walls"] == 12  # outer ring, courtyard, second part. Narrow returns stay plain.
    assert facts["facade"]["source"] == "procedural" and facts["facade"]["style"] == style
    doc, chunks = read_glb(output)
    assert len(doc["images"]) == 1 + with_roof
    assert doc["nodes"][0]["extras"]["facade_rows"] == 3
    assert "facade_rows" not in doc["nodes"][1]["extras"]

    def payload(data, buf, view_id):
        v = data["bufferViews"][view_id]
        start = v["byteOffset"]
        return buf[1][1][start:start + v["byteLength"]]

    def array(data, buf, index):
        ac = data["accessors"][index]
        dim = {"VEC2": 2, "VEC3": 3, "SCALAR": 1}[ac["type"]]
        block = payload(data, buf, ac["bufferView"])
        return np.frombuffer(block, "<u4" if dim == 1 else "<f4", ac["count"]*dim,
                             ac.get("byteOffset", 0)).reshape(-1, dim if dim > 1 else 3)

    def triangles(data, buf):
        result = Counter()
        for mesh in data["meshes"]:
            for pr in mesh["primitives"]:
                xyz = array(data, buf, pr["attributes"]["POSITION"])
                faces = xyz[array(data, buf, pr["indices"])] if "indices" in pr else xyz.reshape(-1, 3, 3)
                result.update(tuple(face.flatten()) for face in faces)
        return result

    assert triangles(before, source) == triangles(doc, chunks)
    if with_roof:
        assert payload(doc, chunks, doc["images"][0]["bufferView"]) == payload(before, source, before["images"][0]["bufferView"])
        for mesh in before["meshes"]:
            index = mesh["primitives"][1]["attributes"]["TEXCOORD_0"]
            np.testing.assert_array_equal(array(before, source, index), array(doc, chunks, index))
    wall = doc["meshes"][0]["primitives"][-1]
    mat = doc["materials"][wall["material"]]["pbrMetallicRoughness"]
    image = doc["textures"][mat["baseColorTexture"]["index"]]["source"]
    with Image.open(BytesIO(payload(doc, chunks, doc["images"][image]["bufferView"]))) as atlas:
        assert atlas.format == "PNG" and atlas.getextrema()[0][0] < 100 < atlas.getextrema()[0][1]
    xyz = array(doc, chunks, wall["attributes"]["POSITION"]).reshape(-1, 6, 3)
    uv = array(doc, chunks, wall["attributes"]["TEXCOORD_0"]).reshape(-1, 6, 2)
    np.testing.assert_allclose(uv[:, :, 1]*4, np.where(xyz[:, :, 1] == 0, 3, 0))
    np.testing.assert_allclose(np.ptp(uv[:, :, 0], axis=1)*4, [3]*4 + [2]*4 + [1]*4)
    with pytest.raises(WorkflowTargetExistsError):
        invoke_operator("building_facade", params)
    with pytest.raises(ValueError):
        invoke_operator("building_facade", {"access_plan": file_plan(output, output.with_name("again.glb"), "glb", "glb")})


@pytest.mark.parametrize("opts", [{"facade_style": "photo"}, {"bay_width_m": 0}, {"floor_height_m": True},
                                  {"bay_width_m": float("nan")}, {"height_m": 23}, {"floor_height_m": 13}])
def test_invalid_facade_parameters_do_not_publish(buildings, opts):
    target, params = texture_inputs(buildings)
    with pytest.raises(ValueError):
        invoke_operator("building_facade", {"access_plan": params["access_plan"], "options": opts})
    assert not target.exists()


def test_auto_facade_uses_per_roof_pixels_and_only_explicit_hints(buildings):
    from PIL import Image
    source, base, _ = buildings
    data = json.loads(source.read_text())
    data["features"] = []
    for i, x in enumerate((500000, 500010, 500020)):
        data["features"].append({
            "type": "Feature",
            "properties": {"style": "campus" if i < 2 else None, "other": "private"},
            "geometry": {"type": "Polygon", "coordinates": [square(x, 2500000, 6)]},
        })
    source.write_text(json.dumps(data))
    roof, params = texture_inputs(buildings, options={"facade_style_field": "style"})
    raster = base.with_suffix(".tif")
    with Image.open(raster) as image:
        tags = image.tag_v2
        rgb = image.copy()
    rgb.paste((20, 70, 110), (19, 12, 27, 22))
    rgb.save(raster, tiffinfo=tags)
    invoke_operator("building_texture", params)
    assert b'private' not in roof.read_bytes()

    def apply(style, name, model=roof):
        path = base.with_name(name)
        invoke_operator("building_facade", {
            "access_plan": file_plan(model, path, "glb", "glb"), "options": {"facade_style": style}})
        return path

    path = apply("auto", "mixed.glb")
    assert path.read_bytes() == apply("auto", "repeat.glb").read_bytes()
    doc, _ = read_glb(path)
    nodes = [node["extras"] for node in doc["nodes"]]
    assert [(n["facade_template"], n["facade_basis"], n["facade_tone"]) for n in nodes] == [
        ("campus", "attribute", "sand"), ("campus", "attribute", "slate"),
        ("residential", "geometry", "sand")]
    assert nodes[1]["facade_roof_rgb"] == [20, 70, 110]
    assert len(doc["images"]) == 3  # Two tints of the same template share one atlas.
    mats = [doc["materials"][m["primitives"][-1]["material"]]["pbrMetallicRoughness"] for m in doc["meshes"]]
    assert mats[0]["baseColorTexture"] == mats[1]["baseColorTexture"] != mats[2]["baseColorTexture"]
    assert mats[0]["baseColorFactor"] != mats[1]["baseColorFactor"]
    forced, _ = read_glb(apply("industrial", "forced.glb"))
    assert all(n["extras"]["facade_template"] == "industrial" for n in forced["nodes"])
    plain, _ = read_glb(apply("auto", "plain.glb", base))
    assert all(n["extras"]["facade_tone"] == "neutral" for n in plain["nodes"])
    assert all("facade_roof_rgb" not in n["extras"] for n in plain["nodes"])


def test_auto_facade_samples_courtyard_ring_and_rejects_invalid_hint(buildings):
    from operators import _write_glb
    roof, params = texture_inputs(buildings)
    invoke_operator("building_texture", params)
    target = roof.with_name("auto.glb")
    plan = file_plan(roof, target, "glb", "glb")
    invoke_operator("building_facade", {"access_plan": plan, "options": {"facade_style": "auto"}})
    assert read_glb(target)[0]["nodes"][0]["extras"]["facade_roof_rgb"] == [255, 0, 0]
    doc, chunks = read_glb(roof)
    doc["nodes"][0]["extras"]["facade_hint"] = "unregistered"
    _write_glb(roof, doc, chunks)
    other = roof.with_name("bad.glb")
    with pytest.raises(ValueError, match="Invalid facade hint"):
        invoke_operator("building_facade", {
            "access_plan": file_plan(roof, other, "glb", "glb"), "options": {"facade_style": "auto"}})
    assert not other.exists()


def test_geometry_templates_do_not_depend_on_map_rotation(buildings):
    path, base, plan = buildings
    data = json.loads(path.read_text())
    data["features"] = []
    expected = []
    for i, (width, depth, style) in enumerate([
            (18, 18, "residential"), (22, 30, "office"), (10, 35, "campus"), (26, 40, "industrial")]):
        for j, angle in enumerate((0, np.pi/4)):
            ring = np.asarray([[0, 0], [width, 0], [width, depth], [0, depth], [0, 0]])
            c, s = np.cos(angle), np.sin(angle)
            coords = ring @ [[c, -s], [s, c]] + [500000 + i*100, 2500000 + j*100]
            data["features"].append({"type": "Feature", "properties": {},
                                     "geometry": {"type": "Polygon", "coordinates": [coords.tolist()]}})
            expected.append(style)
    path.write_text(json.dumps(data))
    invoke_operator("building_extrude", {"access_plan": plan})
    target = base.with_name("auto.glb")
    invoke_operator("building_facade", {
        "access_plan": file_plan(base, target, "glb", "glb"), "options": {"facade_style": "auto"}})
    doc, _ = read_glb(target)
    assert [n["extras"]["facade_template"] for n in doc["nodes"]] == expected
    assert len(doc["images"]) == 4


def test_aerial_plane_uv_and_rooftop_projection_agree_at_every_vertex(buildings):
    from PIL import Image
    from building_texture import _projection
    target, params = texture_inputs(buildings)
    src = Path(params["image_access_plan"]["source"]["access"]["path"])
    result = invoke_operator("aerial_model", {"access_plan": file_plan(src, target, "tiff", "glb")})
    assert result["conversion"]["layer"] == "Aerial"
    doc, chunks = read_glb(target)
    binary = chunks[1][1]
    frame = doc["scenes"][0]["extras"]
    assert frame["layers"] == ["Aerial"]
    points = np.frombuffer(binary, "<f4", 18).reshape(-1, 3)
    uv = np.frombuffer(binary, "<f4", 12, 72).reshape(-1, 2)
    with Image.open(src) as image:
        np.testing.assert_allclose(uv, _projection(image, frame)[0](points), atol=1e-6)
    np.testing.assert_equal(uv, [[0, 0], [0, 1], [1, 0], [1, 0], [0, 1], [1, 1]])


def test_aerial_rejects_unreferenced_or_non_rgb_rasters(buildings):
    from PIL import Image
    _, model, _ = buildings
    src = model.with_suffix(".tif")
    for mode in ("RGB", "L"):
        Image.new(mode, (32, 32)).save(src)
        with pytest.raises(ValueError):
            invoke_operator("aerial_model", {"access_plan": file_plan(src, model, "tiff", "glb")})
        assert not model.exists()


def roof_inputs(buildings, kind, facade_options=None):
    path, model, _ = buildings
    data = json.loads(path.read_text())
    data["features"][0]["geometry"] = {"type": "Polygon", "coordinates": [square(500000, 2500000, 10)]}
    if kind in ("courtyard", "podium"):
        data["features"][0]["properties"].update(parts_reason=kind, roof_reason="review_only")
        if kind == "courtyard":
            data["features"][0]["geometry"]["coordinates"].append(square(500003, 2500003, 4))
    if kind in ("tiers", "wings"):
        def strip(x0, x1):
            return [[500000+x, 2500000+y] for x, y in [(x0, 0), (x1, 0), (x1, 10), (x0, 10)]]

        left, right = strip(0, 4), strip(6, 10)
        data["features"][0]["properties"].update(parts_reason=kind, roof_reason="review_only")
        if kind == "wings":
            data["features"][0]["geometry"] = {
                "type": "MultiPolygon", "coordinates": [[left + left[:1]], [right + right[:1]]]
            }
    path.write_text(json.dumps(data))
    source, texture = texture_inputs(buildings)
    invoke_operator("building_texture", texture)
    facade = model.with_name("facade.glb")
    invoke_operator("building_facade", {
        "access_plan": file_plan(source, facade, "glb", "glb"), "options": facade_options or {},
    })
    spec = dict(epsg=32650, ground=22)
    if kind == "courtyard":
        spec.update(main=18)
    elif kind == "podium":
        spec.update(main=8, parts=[[15, square(500002, 2500002, 6)[:-1]]])
    elif kind == "tiers":
        spec.update(surfaces=[[12, left], [7, strip(4, 6)], [15, right]])
    elif kind == "wings":
        spec.update(surfaces=[[12, left], [12, right]])
    elif kind == "levels":
        spec.update(main=10, parts=[
            [7, square(500000.8, 2500002, 3)[:-1]], [14, square(500005, 2500005, 3)[:-1]],
        ])
    else:
        spec.update(axis=[1, 0], slope=0, sections=[[0, 8], [.5, 11], [1, 8]])
    data["features"][0]["properties"].update(roof_row=0, roof_kind=kind, roof_spec="v1:" + json.dumps(spec))
    data["features"][1]["properties"].update(roof_row=1, roof_kind="keep", roof_spec="")
    path.write_text(json.dumps(data))
    target = model.with_name("rebuilt.glb")
    other = file_plan(path, target, "geojson", "glb")
    del other["target"]
    return facade, target, {"access_plan": file_plan(facade, target, "glb", "glb"), "roof_access_plan": other}


@pytest.mark.parametrize("kind,heights", [("gable", {8, 11}), ("levels", {7, 10, 14}),
                                        ("tiers", {7, 12, 15}), ("wings", {12}),
                                        ("courtyard", {18}), ("podium", {8, 15})])
def test_roof_reconstruction_closes_mesh_preserves_atlas_and_review(buildings, kind, heights):
    facade, target, params = roof_inputs(buildings, kind)
    initial, source = read_glb(facade)
    facts = invoke_operator("building_roof_reconstruct", params)["conversion"]
    assert facts["reconstructed_count"] == 1 and facts["roof_reconstruction"] == {kind: 1, "keep": 1}
    doc, chunks = read_glb(target)
    assert facts["closed_mesh_count"] == 1
    review = kind in ("tiers", "wings", "courtyard", "podium")
    assert facts["review_rows"] == ([0] if review else [])
    assert doc["nodes"][0]["extras"].get("review_only", False) is review
    assert doc["nodes"][1] == initial["nodes"][1]
    assert doc["meshes"] == initial["meshes"]
    assert doc["nodes"][0]["extras"]["height_m"] == max(heights)
    assert doc["materials"] == initial["materials"]
    assert chunks[1][1].startswith(source[1][1])
    for image in doc["images"]:
        i = image["bufferView"]
        assert doc["bufferViews"][i] == initial["bufferViews"][i]

    def read(index, dtype, cols):
        ac = doc["accessors"][index]
        start = doc["bufferViews"][ac["bufferView"]]["byteOffset"] + ac.get("byteOffset", 0)
        return np.frombuffer(chunks[1][1], dtype, ac["count"] * cols, start).reshape(-1, cols)

    floor, roof, wall = doc["meshes"][0]["primitives"]
    positions = read(roof["attributes"]["POSITION"], "<f4", 3)
    uv = read(roof["attributes"]["TEXCOORD_0"], "<f4", 2)
    np.testing.assert_allclose(uv * [40, 32], positions[:, [0, 2]] + [20.5, 15], atol=1e-5)
    top = positions[read(roof["indices"], "<u4", 1).ravel()]
    assert set(top[:, 1]) == heights
    if kind == "courtyard":
        import shapely as sh
        faces = sh.polygons(top.reshape(-1, 3, 3)[:, :, ::2])
        roof_area = sh.union_all(faces)
        assert roof_area.area == pytest.approx(84) and len(roof_area.interiors) == 1
    if kind == "levels":
        assert top[top[:, 1] == 7, 0].min() == positions[:, 0].min()
    bottom = positions[read(floor["indices"], "<u4", 1).ravel()]
    walls = read(wall["attributes"]["POSITION"], "<f4", 3)
    if kind == "tiers":
        # The two inner step walls get textured above the connector.
        faces = walls.reshape(-1, 3, 3)
        for x, expected_height in [(-6.5, 12), (-4.5, 15)]:
            inner = faces[np.isclose(faces[:, :, 0], x).all(axis=1)]
            assert len(inner) == (2 if x == -6.5 else 4)
            assert inner[:, :, 1].min() == 7 and inner[:, :, 1].max() == expected_height
    if kind == "wings":
        assert np.all((top[:, 0] <= -6.5) | (top[:, 0] >= -4.5))
    triangles = np.concatenate([top, bottom, walls]).reshape(-1, 3, 3)
    edges = Counter((tuple(a), tuple(b)) for tri in triangles for a, b in zip(tri, np.roll(tri, 1, axis=0)))
    assert all(a != b and edges[b, a] == n == 1 for (a, b), n in edges.items())
    with pytest.raises(WorkflowTargetExistsError):
        invoke_operator("building_roof_reconstruct", params)


@pytest.mark.parametrize("bad", ["order", "footprint", "projection", "nan", "overlap", "untyped", "readonly"])
def test_roof_reconstruction_rejects_mismatch_before_publication(buildings, bad):
    from addp_common.workflow_access import WorkflowAccessError
    _, target, params = roof_inputs(buildings, "levels")
    path = buildings[0]
    data = json.loads(path.read_text())
    props = data["features"][0]["properties"]
    spec = json.loads(props["roof_spec"][3:])
    if bad == "order":
        props["roof_row"] = 1
    elif bad == "footprint":
        data["features"][0]["geometry"]["coordinates"] = [square(500000, 2500000, 9)]
    elif bad == "projection":
        spec["epsg"] = 32651
    elif bad == "nan":
        spec["main"] = float("nan")
    elif bad == "overlap":
        spec["parts"].append(spec["parts"][0])
    elif bad == "untyped":
        params["roof_access_plan"]["source"]["format"] = "glb"
    else:
        params["roof_access_plan"]["target"] = params["access_plan"]["target"]
    props["roof_spec"] = "v1:" + json.dumps(spec)
    path.write_text(json.dumps(data))
    error = {"readonly": WorkflowAccessError, "untyped": ConverterError}.get(bad, ValueError)
    with pytest.raises(error):
        invoke_operator("building_roof_reconstruct", params)
    assert not target.exists()


@pytest.mark.parametrize("bad", ["missing", "reason", "gap", "overlap", "outside", "height", "connected",
                                 "crossed", "non_numeric", "too_many", "unequal_wings"])
def test_roof_rejects_ambiguous_review_surfaces(buildings, bad):
    _, target, params = roof_inputs(buildings, "wings" if bad == "unequal_wings" else "tiers")
    path = buildings[0]
    data = json.loads(path.read_text())
    props = data["features"][0]["properties"]
    spec = json.loads(props["roof_spec"][3:])
    parts = spec["surfaces"]
    if bad == "missing":
        del props["roof_reason"]
    elif bad == "reason":
        props["parts_reason"] = "no_pair"
    elif bad == "gap":
        parts[1][1][0][0] += .1
    elif bad == "overlap":
        parts[1][1][0][0] -= .1
    elif bad == "outside":
        parts[0][1][0][0] -= .1
    elif bad == "height":
        parts[0][0] = float("nan")
    elif bad == "connected":
        parts[0][0] = 5
    elif bad == "crossed":
        ring = parts[0][1]
        ring[0], ring[1] = ring[1], ring[0]
    elif bad == "non_numeric":
        parts[0][1][0][0] = True
    elif bad == "too_many":
        parts[0][1] *= 65
    else:
        parts[0][0] += 1
    props["roof_spec"] = "v1:" + json.dumps(spec)
    path.write_text(json.dumps(data))
    with pytest.raises(ValueError):
        invoke_operator("building_roof_reconstruct", params)
    assert not target.exists()


@pytest.mark.parametrize('rise,storey,bay,textured', [
    (7, 3.5, 3, True), (6.9, 3.5, 3, False), (7, 4, 3, False), (7, 3.5, 6, False),
])
def test_roof_podium_respects_storeys_and_bay_width(buildings, rise, storey, bay, textured):
    _, target, params = roof_inputs(buildings, 'levels', dict(floor_height_m=storey, bay_width_m=bay))
    path = buildings[0]
    data = json.loads(path.read_text())
    props = data['features'][0]['properties']
    spec = json.loads(props['roof_spec'][3:])
    spec['parts'] = [[10 + rise, square(500003, 2500003, 3)[:-1]]]
    props['roof_spec'] = 'v1:' + json.dumps(spec)
    path.write_text(json.dumps(data))
    result = invoke_operator('building_roof_reconstruct', params)['conversion']
    assert result['closed_mesh_count'] == 1
    doc, chunks = read_glb(target)
    wall = doc['meshes'][0]['primitives'][2]['attributes']

    def attribute(name, width):
        ac = doc['accessors'][wall[name]]
        start = doc['bufferViews'][ac['bufferView']]['byteOffset'] + ac.get('byteOffset', 0)
        return np.frombuffer(chunks[1][1], '<f4', ac['count'] * width, start).reshape(-1, 6, width)

    panels = attribute('POSITION', 3)
    upper = panels[:, :, 1].min(axis=1) >= 10
    assert upper.sum() == (4 if textured else 0)
    if textured:
        from building_facade import TILES
        uv = attribute('TEXCOORD_0', 2)[upper]
        np.testing.assert_allclose(np.ptp(uv, axis=1) * TILES, [[1, 2]] * 4)
        np.testing.assert_allclose(panels[upper, :, 1].max(axis=1), 10 + rise)


@pytest.mark.parametrize("kind", ["courtyard", "podium"])
@pytest.mark.parametrize("bad", ["marker", "reason", "spec", "downgrade"])
def test_roof_inset_rejects_mislabeled_or_invalid_candidate(buildings, kind, bad):
    _, target, params = roof_inputs(buildings, kind)
    path = buildings[0]
    data = json.loads(path.read_text())
    props = data["features"][0]["properties"]
    if bad == "downgrade":
        props["roof_kind"] = "keep"
    elif bad == "marker":
        del props["roof_reason"]
    elif bad == "reason":
        props["parts_reason"] = "unstable"
    else:
        spec = json.loads(props["roof_spec"][3:])
        if kind == "courtyard":
            spec["main"] = -1
        else:
            spec["parts"][0][0] = 5
        props["roof_spec"] = "v1:" + json.dumps(spec)
    path.write_text(json.dumps(data))
    with pytest.raises(ValueError):
        invoke_operator("building_roof_reconstruct", params)
    assert not target.exists()
