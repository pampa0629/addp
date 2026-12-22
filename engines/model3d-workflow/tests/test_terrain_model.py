import json

import numpy as np
from PIL import Image
import pytest

from operators import ConverterError, invoke_operator
from scene_compose import _positions, _read, _surface
from .test_building_model import square
from .test_operators import file_plan
from .test_scene_compose import plans


def run(name, src, target, **secondary):
    fmt = {"tif": "tiff", "glb": "glb", "geojson": "geojson"}
    params = {"access_plan": file_plan(src, target, fmt[src.suffix[1:]], "glb")}
    for key, path in secondary.items():
        other = file_plan(path, target, fmt[path.suffix[1:]], "glb")
        del other["target"]
        params[key + "_access_plan"] = other
    return invoke_operator(name, params)["conversion"]


def raster(path, *, rgb=False, offset=0, nodata=False, epsg=32650, west=499990.):
    tags = {33550: (1., 1., 0.), 33922: (0., 0., 0., west, 2500010., 0.),
            34735: (1, 1, 0, 3, 1024, 0, 1, 1, 1025, 0, 1, 1, 3072, 0, 1, epsg)}
    if rgb:
        image = Image.new("RGB", (20, 20), "red")
    else:
        row, col = np.indices((20, 20))
        h = (50 + offset + (col - 9.5)/4 - (row - 9.5)/8).astype("<f4")
        if nodata:
            tags[42113] = "-9999"
            h[10, 10] = -9999
        image = Image.fromarray(h)
    image.save(path, tiffinfo=tags)
    return path


@pytest.fixture
def block(tmp_path):
    aerial = tmp_path / "aerial.glb"
    terrain = tmp_path / "terrain.glb"
    run("aerial_model", raster(tmp_path / "rgb.tif", rgb=True), aerial)
    facts = run("terrain_model", aerial, terrain, dtm=raster(tmp_path / "dtm.tif"))
    assert facts["triangle_count"] == 128
    assert facts["datum_offset_m"] == pytest.approx(50)
    source = tmp_path / "input.geojson"
    source.write_text(json.dumps(dict(
        type="FeatureCollection", crs=dict(type="name", properties=dict(name="EPSG:32650")),
        features=[dict(type="Feature", properties={}, geometry=dict(
            type="Polygon", coordinates=[square(499998, 2499999, 6), square(500001, 2500002, 1)]))]
    )))
    return terrain, source


def test_same_terrain_across_buildings_roads_and_trees(block, tmp_path):
    terrain, source = block
    doc, binary, frame = _read(terrain)
    height = _surface(doc, binary, doc["nodes"][0])
    assert height(4, -3) == pytest.approx(1.375)
    current = terrain
    for layer, op, fit in [("Buildings", "building_extrude", "building_ground"),
                           ("Roads", "road_model", "road_drape"),
                           ("TreeCandidates", "tree_model", "tree_ground")]:
        raw, placed = tmp_path / (op + ".glb"), tmp_path / (fit + ".glb")
        run(op, source, raw)
        original = raw.read_bytes()
        info = run(fit, raw, placed, terrain=terrain)
        assert info["terrain_id"] == frame["terrain_id"] and raw.read_bytes() == original
        doc, binary, layer_frame = _read(placed)
        dx, dz = (np.subtract(layer_frame["origin_m"], frame["origin_m"]) * [1, -1])
        pts = _positions(doc, binary, doc["meshes"][0]["primitives"][0])
        if layer == "Buildings":
            assert pts[:, 1].min() == pytest.approx(height(-2, 1) - .18)
            assert pts[:, 1].max() == pytest.approx(doc["nodes"][0]["extras"]["terrain_m"] - 50 + 10)
        elif layer == "Roads":
            paved = _surface(doc, binary, doc["nodes"][0])
            assert paved(1.5, -2.5) is None  # courtyard
            assert len(pts) > 24
            for x, y, z in pts.reshape(-1, 3, 3).mean(axis=1):
                assert y == pytest.approx(height(x, z) + .04, abs=1e-6)
            assert info["clipped_area_m2"] == pytest.approx(0)
        else:
            roots = pts[pts[:, 1] == 0]
            assert doc["nodes"][0]["translation"][1] == pytest.approx(
                min(height(x+dx, z+dz) for x, _, z in roots) - .08)
        target = tmp_path / (layer + ".glb")
        invoke_operator("scene_compose", plans(current, placed, target))
        current = target
        with pytest.raises(ValueError):
            run(fit, placed, tmp_path / "duplicate.glb", terrain=terrain)
    assert _read(current)[2]["layers"] == ["Aerial", "Buildings", "Roads", "TreeCandidates"]


@pytest.mark.parametrize("options", [dict(epsg=32651), dict(west=499991.), dict(nodata=True), dict(rgb=True)])
def test_dtm_must_be_aligned_valid_and_complete(tmp_path, options):
    aerial, target = tmp_path / "a.glb", tmp_path / "b.glb"
    run("aerial_model", raster(tmp_path / "rgb.tif", rgb=True), aerial)
    with pytest.raises(ValueError):
        run("terrain_model", aerial, target, dtm=raster(tmp_path / "invalid.tif", **options))
    assert not target.exists()


def test_reject_mixed_terrain_and_wrong_input_types(block, tmp_path):
    terrain, source = block
    other, trees = tmp_path / "other.glb", tmp_path / "trees.glb"
    placed, target = tmp_path / "placed.glb", tmp_path / "target.glb"
    run("terrain_model", tmp_path / "aerial.glb", other, dtm=raster(tmp_path / "higher.tif", offset=1))
    run("tree_model", source, trees)
    run("tree_ground", trees, placed, terrain=terrain)
    with pytest.raises(ValueError, match="same terrain"):
        invoke_operator("scene_compose", plans(other, placed, target))
    with pytest.raises(ValueError, match="standalone terrain"):
        run("tree_ground", trees, target, terrain=tmp_path / "aerial.glb")
    with pytest.raises(ConverterError, match="single glb"):
        run("tree_ground", trees, target, terrain=source)
    with pytest.raises(ValueError, match="standalone road"):
        run("road_drape", trees, target, terrain=terrain)
    assert not target.exists()
