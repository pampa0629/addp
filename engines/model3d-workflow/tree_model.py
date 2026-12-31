"""Procedural low-poly tree instances from georeferenced crown polygons."""
from __future__ import annotations

import math
from pathlib import Path

import numpy as np

from scene_polygons import read_points, read_polygons


def _number(value, name, *, positive=True):
    if type(value) not in (int, float) or not math.isfinite(float(value)) or (positive and value <= 0) or (not positive and value < 0):
        raise ValueError(f"{name} must be a finite {'positive' if positive else 'nonnegative'} number")
    return float(value)


def _crown_height(area, properties):
    score = properties.get('score', .8)
    score = float(score) if type(score) in (int, float) and math.isfinite(score) else .8
    # Crown area is the only stable height signal in a single orthophoto.
    # Keep the estimate bounded and mark it low confidence in the output GLB.
    return min(18., max(3.5, 2.8 + 2.7 * math.log1p(max(float(area), 0.) / 8.)
                * (.94 + .12 * min(max(score, 0.), 1.))))


def _settings(options):
    if not isinstance(options, dict) or options.keys() - {"height_m", "height_field", "height_strategy", "min_area_m2", "max_area_m2", "weak_score_threshold", "trunk_radius_m", "segments"}:
        raise ValueError("Invalid tree options")
    field = options.get("height_field", "")
    if not isinstance(field, str):
        raise ValueError("height_field must be a string")
    strategy = options.get('height_strategy', 'attribute' if field else 'fixed')
    if strategy not in {'fixed', 'attribute', 'crown_heuristic'}:
        raise ValueError("Invalid height_strategy")
    if strategy == 'attribute' and not field:
        raise ValueError("height_strategy=attribute requires height_field")
    if strategy != 'attribute' and field:
        raise ValueError("height_field requires height_strategy=attribute")
    height = _number(options.get("height_m", 6), "height_m")
    minimum = _number(options.get("min_area_m2", 0), "min_area_m2", positive=False)
    maximum = _number(options.get("max_area_m2", 120), "max_area_m2", positive=False)
    weak_score_threshold = _number(options.get("weak_score_threshold", 0.4), "weak_score_threshold", positive=False)
    if weak_score_threshold > 1:
        raise ValueError("weak_score_threshold must not exceed 1")
    trunk = _number(options.get("trunk_radius_m", 0.12), "trunk_radius_m")
    segments = options.get("segments", 8)
    if type(segments) is not int or not 6 <= segments <= 16:
        raise ValueError("segments must be an integer between 6 and 16")

    def resolve(properties):
        if field:
            return _number(properties.get(field), "tree height")
        return height

    return resolve, minimum, maximum, weak_score_threshold, trunk, segments, strategy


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


def _foliage(cx, cy, radius, height, trunk_radius, segments, stretch, angle, phase):
    """Use one closed core with tapered limbs and overlapping, inclined leaf sprays."""
    vertices, faces, groups = _mesh(cx, cy, .75 * radius, height, trunk_radius, segments,
                                    stretch=stretch, angle=angle)
    # The core samples the opaque centre. Sprays use the entire cutout.
    uv = [(.5, .5)] * (2 * segments + 2)
    for level in range(5):
        for i in range(segments):
            a = i * math.tau / segments
            r = .13 if level % 2 else .24
            uv.append((.5 + r * math.cos(a), .5 + r * math.sin(a)))

    cos, sin = math.cos(angle), math.sin(angle)

    def point(a, reach, z, across=0.):
        u = (reach * math.cos(a) - across * math.sin(a)) * stretch
        v = (reach * math.sin(a) + across * math.cos(a)) / stretch
        return cx + u*cos - v*sin, z * height, -(cy + u*sin + v*cos)

    # Each branch starts inside the trunk. Its narrow tip ends inside the crown.
    for i in range(5):
        a = phase + i * math.tau / 5
        start = len(vertices)
        for reach, z, width in [(0, .16 + .02*i, .42), (.48*radius, .46, .16)]:
            for j in range(4):
                t = j * math.pi / 2
                vertices.append(point(a, reach + width*trunk_radius*math.cos(t), z,
                                      width*trunk_radius*math.sin(t)))
                uv.append((.5, .5))
        for j in range(4):
            lo, hi = start + j, start + (j+1) % 4
            faces.extend(((lo, hi, hi+4), (lo, hi+4, lo+4)))
            groups.extend((0, 0))

    # Three staggered whorls. Keep the lowest leaves above the trunk base and
    # the highest below the measured tip, even on narrow crowns.
    for layer, (z, lower, upper) in enumerate(((.5, .41, 1.12), (.65, 1.02, .81), (.8, 1., .08))):
        for i in range(segments):
            a = phase + (i + .43 * layer) * math.tau / segments
            mid = z + .045 * math.sin(3*a + layer)
            width = radius * (.60 + .14*math.sin(5*a))
            start = len(vertices)
            for reach, offset, side in ((lower, -.14, -1), (lower, -.14, 1),
                                        (upper, .14, 1), (upper, .14, -1)):
                vertices.append(point(a, radius * (reach + .105 * math.cos(4*a + layer)),
                                      mid + offset + .014 * side * math.sin(a), width * side))
            uv.extend(((0., 1.), (1., 1.), (1., 0.), (0., 0.)))
            faces.extend(((start, start+1, start+2), (start, start+2, start+3)))
            groups.extend((1, 1))
    return vertices, faces, groups, uv


def build_scene(path: Path, options: dict):
    resolve_height, minimum, maximum, weak_score_threshold, trunk_radius, segments, height_strategy = _settings(options)
    try:
        features, frame, local, areas = read_polygons(path)
        geometry_source = "polygon"
    except ValueError as error:
        if "Expected Polygon, MultiPolygon geometry" not in str(error):
            raise
        features, frame, local, areas = read_points(path)
        geometry_source = "point_buffer"
    frame.update(layer="TreeCandidates", appearance="procedural", height_mode=height_strategy,
                 geometry_source=geometry_source)
    # These are illustrative, non-metallic materials shared by the whole layer.
    palette = ((.18, .09, .04), (.23, .46, .28), (.34, .57, .31), (.21, .51, .43), (.45, .58, .27))
    materials = [dict(name=f"canopy-{i}" if i else "trunk",
                      pbrMetallicRoughness=dict(baseColorFactor=[*color, 1], metallicFactor=0))
                 for i, color in enumerate(palette)]
    for canopy in materials[1:]:
        canopy.update(alphaMode="MASK", alphaCutoff=.45, doubleSided=True)
        canopy["pbrMetallicRoughness"]["baseColorTexture"] = {"index": 0}
    texture = Path(__file__).with_name("assets").joinpath("foliage.png").read_bytes()
    doc = dict(asset=dict(version="2.0", generator="ADDP Model3D tree_model"), scene=0,
               scenes=[dict(nodes=[], extras=frame)], nodes=[], meshes=[],
               materials=materials, accessors=[], textures=[dict(source=0)],
               images=[dict(bufferView=0, mimeType="image/png")],
               bufferViews=[dict(buffer=0, byteOffset=0, byteLength=len(texture))])
    binary = bytearray(texture)
    binary.extend(bytes(-len(binary) % 4))

    def accessor(values, components=3):
        index = components == 1
        array = np.asarray(values, dtype='<u4' if index else '<f4').reshape(-1, components)
        view = len(doc['bufferViews'])
        doc['bufferViews'].append(dict(buffer=0, byteOffset=len(binary), byteLength=array.nbytes,
                                       target=34963 if index else 34962))
        binary.extend(array.tobytes())
        doc['accessors'].append(dict(bufferView=view, componentType=5125 if index else 5126, count=len(array),
                                     type='SCALAR' if index else f'VEC{components}',
                                     min=array.min(0).tolist(), max=array.max(0).tolist()))
        return len(doc['accessors']) - 1

    east, north = frame["origin_m"]
    count = 0
    ground_cover_filtered = 0
    weak_candidate_filtered = 0
    for i, (feature, shape, area) in enumerate(zip(features, local, areas)):
        if area < minimum:
            continue
        compactness = 4 * math.pi * float(area) / max(shape.length * shape.length, 1e-9)
        if maximum and (area > maximum or (area > 36 and compactness < 0.42)):
            ground_cover_filtered += 1
            continue
        properties = feature.get("properties") or {}
        score = properties.get("score")
        green = properties.get("green")
        if (geometry_source == "point_buffer" and weak_score_threshold and
                type(score) in (int, float) and math.isfinite(float(score)) and
                type(green) in (int, float) and math.isfinite(float(green)) and
                float(green) >= 0.55 and float(score) < weak_score_threshold):
            weak_candidate_filtered += 1
            continue
        if not isinstance(properties, dict):
            raise ValueError(f"Invalid properties at feature {i}")
        height = (_crown_height(area, properties) if height_strategy == 'crown_heuristic'
                  else resolve_height(properties))
        center = shape.centroid
        radius = max(math.sqrt(float(area) / math.pi), trunk_radius * 2)
        stretch, angle = _crown_axes(shape)
        seed = round(east + center.x) + 3 * round(north + center.y)
        shade = 1 + seed % (len(materials) - 1)
        vertices, faces, groups, uv = _foliage(center.x, center.y, radius, height, trunk_radius,
                                               segments, stretch, angle, seed % 31 * math.tau / 31)
        # Cross sections and spray counts are constant for the layer, so share
        # indices and UVs without changing the ground operator's per-tree frame.
        if count == 0:
            texcoord = accessor(uv, 2)
            indices = [accessor([f for f, g in zip(faces, groups) if g == part], 1) for part in (0, 1)]
        position = accessor(vertices)
        primitives = [
            dict(attributes=dict(POSITION=position), indices=indices[0], material=0),
            dict(attributes=dict(POSITION=position, TEXCOORD_0=texcoord), indices=indices[1], material=shade),
        ]
        doc['meshes'].append({"name": f"TreeMesh-{i + 1}", "primitives": primitives})
        node = len(doc['nodes'])
        doc['nodes'].append(dict(name=f"Tree-{i + 1}", mesh=node, extras={
            "feature_index": i, "height_m": height, "crown_radius_m": radius,
            "height_confidence": properties.get("height_confidence", "low"),
            "height_source": "crown_heuristic" if height_strategy == 'crown_heuristic' else
                            properties.get("height_source", "attribute" if height_strategy == 'attribute' else "fixed"),
        }))
        doc['scenes'][0]['nodes'].append(node)
        count += 1
    if not count:
        raise ValueError("No tree features meet the area and ground-cover filters")
    doc['buffers'] = [dict(byteLength=len(binary))]
    return doc, bytes(binary), dict(**frame, input_count=len(features), tree_count=count,
                                 ground_cover_filtered_count=ground_cover_filtered,
                                 ground_cover_max_area_m2=maximum,
                                 weak_candidate_filtered_count=weak_candidate_filtered,
                                 weak_candidate_score_threshold=weak_score_threshold)
