import json
import math

import pytest

from addp_common.workflow_access import WorkflowTargetExistsError
from glb_validation import validate_glb
from operators import invoke_operator
from .test_operators import file_plan


def box(x=500000, length=5, width=2, label="small-vehicle"):
    y = 2500000
    ring = [[x, y], [x, y + length], [x + width, y + length], [x + width, y], [x, y]]
    return {"type": "Feature", "geometry": {"type": "Polygon", "coordinates": [ring]},
            "properties": {"id": "A1", "label": label, "score": .75, "image_axis_deg": 0, "color": "green"}}


def inputs(tmp_path, features):
    path, target = tmp_path / "cars.geojson", tmp_path / "cars.glb"
    path.write_text(json.dumps({
        "type": "FeatureCollection", "features": features,
        "crs": {"type": "name", "properties": {"name": "EPSG:32650"}},
    }))
    return target, {"access_plan": file_plan(path, target, "geojson", "glb")}


def test_instances_reuse_textures_and_project_ground_axis(tmp_path):
    other = box(500010)
    other["geometry"]["coordinates"][0].reverse()
    target, params = inputs(tmp_path, [box(), other, box(500020, 11, 3, "large-vehicle")])
    facts = invoke_operator("vehicle_model", params)["conversion"]
    assert facts["style_counts"] == {"saloon": 2, "coach": 1}
    assert facts["origin_m"] == [500011.5, 2500005.5]
    doc = validate_glb(target, basic_static=True)
    first, second, third = doc["nodes"]
    assert len(doc["meshes"]) == 2 and first["mesh"] == second["mesh"] != third["mesh"]
    assert first["translation"] == [-10.5, 0, 3]
    assert second["rotation"] == first["rotation"] == pytest.approx([0, math.sqrt(.5), 0, math.sqrt(.5)])
    meta = first["extras"]
    assert (meta["score"], meta["id"], meta["visual_paint"], meta["heading_known"]) == (.75, "A1", "spruce", False)
    assert (meta["length_m"], meta["width_m"], meta["axis_deg"]) == (5, 2, 90)
    assert len(set(first["scale"])) == 1
    assert len(doc["images"]) == 8 and all("bufferView" in im for im in doc["images"])
    previous = target.read_bytes()
    with pytest.raises(WorkflowTargetExistsError):
        invoke_operator("vehicle_model", params)
    assert target.read_bytes() == previous


def test_auto_style_and_shared_geometry_across_paints(tmp_path):
    rows = [box(length=4.5), box(500010, 5, 2.4), box(500020, 6), box(500030, 7, 2.4, "large-vehicle")]
    rows[1]["properties"]["color"] = "white"
    target, params = inputs(tmp_path, rows)
    assert invoke_operator("vehicle_model", params)["conversion"]["style_counts"] == {
        "sport": 1, "utility": 1, "estate": 1, "shuttle": 1,
    }
    target = tmp_path / "uniform.glb"
    params["access_plan"]["target"].update(name=target.name, access={"method": "mounted_path", "path": str(target)})
    params["options"] = {"vehicle_style": "utility"}
    assert invoke_operator("vehicle_model", params)["conversion"]["style_counts"] == {"utility": 4}
    a, b = validate_glb(target, basic_static=True)["meshes"]
    assert a["primitives"][0]["attributes"] == b["primitives"][0]["attributes"]
    assert a["primitives"][0]["material"] != b["primitives"][0]["material"]


def test_detector_numeric_label_with_readable_name_is_normalized(tmp_path):
    row = box()
    row["properties"].pop("label")
    row["properties"]["name"] = "小型车辆"
    target, params = inputs(tmp_path, [row])
    facts = invoke_operator("vehicle_model", params)["conversion"]
    assert facts["vehicle_count"] == 1
    assert facts["style_counts"] == {"saloon": 1}


@pytest.mark.parametrize("problem", ["empty", "label", "score", "square", "triangle", "concave", "style", "path"])
def test_invalid_vehicle_input_cannot_publish_partial_file(tmp_path, problem):
    row = box(500010)
    ring = row["geometry"]["coordinates"][0]
    options = {}
    if problem == "label":
        row["properties"]["label"] = "ship"
    elif problem == "score":
        row["properties"]["score"] = True
    elif problem == "triangle":
        ring.pop(2)
    elif problem == "concave":
        ring[2] = [500010.5, 2500001]
    elif problem == "square":
        row = box(500010, 2, 2)
    elif problem == "style":
        options["vehicle_style"] = "../sport"
    elif problem == "path":
        options["asset_path"] = "other.glb"
    target, params = inputs(tmp_path, [] if problem == "empty" else [box(), row])
    with pytest.raises(ValueError):
        invoke_operator("vehicle_model", dict(params, options=options))
    assert not target.exists()
