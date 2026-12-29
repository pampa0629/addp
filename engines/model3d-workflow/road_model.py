"""Thin road solids from georeferenced road polygons."""
from __future__ import annotations

from pathlib import Path

import numpy as np

import building_model
from scene_polygons import read_lines, read_polygons


def build_scene(path: Path, options: dict):
    if not isinstance(options, dict) or options.keys() - {"thickness_m", "min_area_m2"}:
        raise ValueError("Invalid road options")
    thickness = options.get("thickness_m", 0.08)
    minimum = options.get("min_area_m2", 0)
    if type(thickness) not in (int, float) or not np.isfinite(thickness) or thickness <= 0:
        raise ValueError("thickness_m must be a finite positive number")
    if type(minimum) not in (int, float) or not np.isfinite(minimum) or minimum < 0:
        raise ValueError("min_area_m2 must be a finite nonnegative number")
    try:
        features, frame, local, areas = read_polygons(path)
        geometry_source = "polygon"
    except ValueError as error:
        if "Expected Polygon, MultiPolygon geometry" not in str(error):
            raise
        features, frame, local, areas = read_lines(path)
        geometry_source = "line_buffer"
    frame.update(layer="Roads", thickness_m=float(thickness), appearance="procedural",
                 geometry_source=geometry_source)
    doc = dict(asset=dict(version="2.0", generator="ADDP Model3D road_model"), scene=0,
               scenes=[dict(nodes=[], extras=frame)], nodes=[], meshes=[], accessors=[], bufferViews=[])
    binary = bytearray()

    def accessor(values, *, index=False):
        array = np.asarray(values, dtype='<u4' if index else '<f4').reshape(-1, 1 if index else 3)
        view = len(doc['bufferViews'])
        doc['bufferViews'].append(dict(buffer=0, byteOffset=len(binary), byteLength=array.nbytes,
                                       target=34963 if index else 34962))
        binary.extend(array.tobytes())
        doc['accessors'].append(dict(bufferView=view, componentType=5125 if index else 5126, count=len(array),
                                     type='SCALAR' if index else 'VEC3', min=array.min(0).tolist(), max=array.max(0).tolist()))
        return len(doc['accessors']) - 1

    count = 0
    for i, (shape, area) in enumerate(zip(local, areas)):
        if area < minimum:
            continue
        vertices, faces = building_model._solid(shape, float(thickness), allow_touching_rings=True)
        position = accessor(vertices)
        indices = accessor(faces, index=True)
        doc['meshes'].append({"name": f"RoadMesh-{i + 1}", "primitives": [
            {"attributes": {"POSITION": position}, "indices": indices,
             "material": 0}
        ]})
        node = len(doc['nodes'])
        doc['nodes'].append(dict(name=f"Road-{i + 1}", mesh=node,
                                 extras={"feature_index": i, "area_m2": float(area), "thickness_m": float(thickness)}))
        doc['scenes'][0]['nodes'].append(node)
        count += 1
    if not count:
        raise ValueError("No road features meet the minimum area")
    # Keep the road surface visibly distinct from the aerial texture.  The
    # previous near-black material disappeared against dark orthophotos.
    doc['materials'] = [{"name": "road", "pbrMetallicRoughness": {
        "baseColorFactor": [0.32, 0.34, 0.37, 1], "metallicFactor": 0,
        "roughnessFactor": .92
    }}]
    doc['buffers'] = [dict(byteLength=len(binary))]
    return doc, bytes(binary), dict(**frame, input_count=len(features), road_count=count)
