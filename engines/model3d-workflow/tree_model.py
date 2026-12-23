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


def _crown_axes(shape):
    # Keep the equivalent circular area, limiting distortion for long or merged crowns.
    a, b, c = list(shape.minimum_rotated_rectangle.exterior.coords)[:3]
    if math.dist(b, c) > math.dist(a, b):
        a, c = c, a
    return min(1.5, math.sqrt(math.dist(a, b) / math.dist(b, c))), math.atan2(b[1] - a[1], b[0] - a[0])


def _mesh(cx, cy, radius, height, trunk_radius, segments, *, stretch=1., angle=0.):
    # Local x/east, y/up, z/south. Keep the trunk vertical and circular.
    vertices = []
    faces = []
    materials = []
    cos, sin = math.cos(angle), math.sin(angle)

    def ring(z, r, aspect=1.):
        start = len(vertices)
        for i in range(segments):
            theta = 2 * math.pi * i / segments
            u, v = r * aspect * math.cos(theta), r / aspect * math.sin(theta)
            vertices.append((cx + u * cos - v * sin, z, -(cy + u * sin + v * cos)))
        return start

    def join(lower, upper, material):
        for i in range(segments):
            j = (i + 1) % segments
            faces.extend(((lower + i, lower + j, upper + j), (lower + i, upper + j, upper + i)))
            materials.extend((material, material))

    join(ring(0, trunk_radius), ring(height * .55, trunk_radius * .85), 0)
    # Close the underside inside the trunk and round the shoulders below the tip.
    bottom = len(vertices)
    vertices.extend(((cx, height * .29, -cy), (cx, height, -cy)))
    rings = [ring(height * h, radius * r, stretch)
             for h, r in ((.37, .62), (.53, .94), (.70, 1.), (.86, .81), (.96, .46))]
    for lower, upper in zip(rings, rings[1:]):
        join(lower, upper, 1)
    for i in range(segments):
        j = (i + 1) % segments
        faces.extend(((bottom, rings[0] + j, rings[0] + i), (rings[-1] + i, rings[-1] + j, bottom + 1)))
        materials.extend((1, 1))
    return vertices, faces, materials


def build_scene(path: Path, options: dict):
    resolve_height, minimum, trunk_radius, segments = _settings(options)
    features, frame, local, areas = read_polygons(path)
    frame.update(layer="TreeCandidates", appearance="procedural", height_mode="attribute" if options.get("height_field") else "fixed")
    # These are illustrative, non-metallic materials shared by the whole layer.
    palette = ((.18, .09, .04), (.055, .19, .061), (.115, .27, .078), (.077, .235, .106), (.15, .29, .064))
    materials = [dict(name=f"canopy-{i}" if i else "trunk",
                      pbrMetallicRoughness=dict(baseColorFactor=[*color, 1], metallicFactor=0))
                 for i, color in enumerate(palette)]
    doc = dict(asset=dict(version="2.0", generator="ADDP Model3D tree_model"), scene=0,
               scenes=[dict(nodes=[], extras=frame)], nodes=[], meshes=[],
               materials=materials, accessors=[], bufferViews=[])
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

    east, north = frame["origin_m"]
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
        stretch, angle = _crown_axes(shape)
        vertices, faces, material_ids = _mesh(center.x, center.y, radius, height, trunk_radius, segments,
                                             stretch=stretch, angle=angle)
        shade = 1 + (round(east + center.x) + 3 * round(north + center.y)) % (len(materials) - 1)
        position = accessor(vertices)
        primitives = []
        for material_id in (0, 1):
            group = [face for face, face_material in zip(faces, material_ids) if face_material == material_id]
            if not group:
                continue
            primitives.append({"attributes": {"POSITION": position}, "indices": accessor(group, index=True),
                               "material": shade if material_id else 0})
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
