"""Procedural low-poly tree instances from georeferenced crown polygons."""
from __future__ import annotations

import math
from pathlib import Path

import numpy as np

from scene_polygons import read_polygons


def _number(value, name, *, positive=True):
    if type(value) not in (int, float) or not math.isfinite(float(value)) or (positive and value <= 0) or (not positive and value < 0):
        raise ValueError(f"{name} must be a finite {'positive' if positive else 'nonnegative'} number")
    return float(value)


def _settings(options):
    if not isinstance(options, dict) or options.keys() - {"height_m", "height_field", "min_area_m2", "trunk_radius_m", "segments"}:
        raise ValueError("Invalid tree options")
    field = options.get("height_field", "")
    if not isinstance(field, str):
        raise ValueError("height_field must be a string")
    height = _number(options.get("height_m", 6), "height_m")
    minimum = _number(options.get("min_area_m2", 0), "min_area_m2", positive=False)
    trunk = _number(options.get("trunk_radius_m", 0.12), "trunk_radius_m")
    segments = options.get("segments", 8)
    if type(segments) is not int or not 6 <= segments <= 16:
        raise ValueError("segments must be an integer between 6 and 16")

    def resolve(properties):
        if field:
            return _number(properties.get(field), "tree height")
        return height

    return resolve, minimum, trunk, segments


def _mesh(cx, cy, radius, height, trunk_radius, segments):
    # Local x/east, y/up, z/south. The crown is a compact two-ring cone.
    vertices = []
    faces = []
    materials = []

    def ring(z, r):
        start = len(vertices)
        vertices.extend((cx + r * math.cos(2 * math.pi * i / segments), z,
                         -(cy + r * math.sin(2 * math.pi * i / segments))) for i in range(segments))
        return start

    trunk_bottom = ring(0, trunk_radius)
    trunk_top = ring(height * 0.55, trunk_radius * 0.85)
    for i in range(segments):
        j = (i + 1) % segments
        faces.append((trunk_bottom + i, trunk_bottom + j, trunk_top + j))
        materials.append(0)
        faces.append((trunk_bottom + i, trunk_top + j, trunk_top + i))
        materials.append(0)

    crown_bottom = ring(height * 0.42, radius * 0.45)
    crown_mid = ring(height * 0.72, radius)
    apex = len(vertices)
    vertices.append((cx, height, -cy))
    for i in range(segments):
        j = (i + 1) % segments
        faces.append((crown_bottom + i, crown_mid + i, crown_mid + j))
        materials.append(1)
        faces.append((crown_bottom + i, crown_mid + j, crown_bottom + j))
        materials.append(1)
        faces.append((crown_mid + i, apex, crown_mid + j))
        materials.append(1)
    return vertices, faces, materials


def build_scene(path: Path, options: dict):
    resolve_height, minimum, trunk_radius, segments = _settings(options)
    features, frame, local, areas = read_polygons(path)
    frame.update(layer="TreeCandidates", appearance="procedural", height_mode="attribute" if options.get("height_field") else "fixed")
    doc = dict(asset=dict(version="2.0", generator="ADDP Model3D tree_model"), scene=0,
               scenes=[dict(nodes=[], extras=frame)], nodes=[], meshes=[], materials=[
                   {"name": "trunk", "pbrMetallicRoughness": {"baseColorFactor": [0.25, 0.11, 0.04, 1]}},
                   {"name": "canopy", "pbrMetallicRoughness": {"baseColorFactor": [0.08, 0.32, 0.10, 1]}},
               ], accessors=[], bufferViews=[])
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
    for i, (feature, shape, area) in enumerate(zip(features, local, areas)):
        if area < minimum:
            continue
        properties = feature.get("properties") or {}
        if not isinstance(properties, dict):
            raise ValueError(f"Invalid properties at feature {i}")
        height = resolve_height(properties)
        center = shape.centroid
        radius = max(math.sqrt(float(area) / math.pi), trunk_radius * 2)
        vertices, faces, material_ids = _mesh(center.x, center.y, radius, height, trunk_radius, segments)
        position = accessor(vertices)
        primitives = []
        for material_id in (0, 1):
            group = [face for face, face_material in zip(faces, material_ids) if face_material == material_id]
            if not group:
                continue
            primitives.append({"attributes": {"POSITION": position}, "indices": accessor(group, index=True), "material": material_id})
        doc['meshes'].append({"name": f"TreeMesh-{i + 1}", "primitives": primitives})
        node = len(doc['nodes'])
        doc['nodes'].append(dict(name=f"Tree-{i + 1}", mesh=node, extras={
            "feature_index": i, "height_m": height, "crown_radius_m": radius,
            "height_confidence": properties.get("height_confidence", "low"),
        }))
        doc['scenes'][0]['nodes'].append(node)
        count += 1
    if not count:
        raise ValueError("No tree features meet the minimum area")
    doc['buffers'] = [dict(byteLength=len(binary))]
    return doc, bytes(binary), dict(**frame, input_count=len(features), tree_count=count)
