"""Rebuild approved ADDP roofs in the original building and texture frame."""

from collections import Counter, defaultdict
import json
import math

import numpy as np
import shapely as sh

from building_facade import TILES
from building_texture import _building_frame, building_arrays, MAX_BYTES
from glb_validation import read_glb, validate_glb_chunks
from scene_polygons import read_polygons


def _require(condition):
    if not condition:
        raise ValueError("Invalid or mismatched building roof data")


def _number(value):
    _require(type(value) in (float, int) and abs(value) <= 20000)
    return float(value)


def _array(value, shape):
    data = np.asarray(value, dtype=object)
    _require(data.shape == shape)
    return np.array([_number(v) for v in data.flat]).reshape(shape)


def _sections(poly, spec):
    axis = _array(spec.get('axis'), (2,))
    slope = _number(spec.get('slope'))
    values = spec.get('sections')
    _require(
        math.isclose(np.linalg.norm(axis), 1, abs_tol=1e-6)
        and abs(slope) <= 0.07
        and isinstance(values, list)
        and 3 <= len(values) <= 256
    )
    sections = _array(values, (len(values), 2))
    _require(sections[0, 0] == 0 and sections[-1, 0] == 1 and np.all(np.diff(sections[:, 0]) > 0))
    corners = sh.get_coordinates(poly)[:-1]
    _require(len(corners) == 4 and poly.equals(poly.convex_hull))
    uv = np.einsum('ij,kj->ik', corners - corners.mean(0), np.array([axis, [-axis[1], axis[0]]]))
    sides = []
    for sign in (-1, 1):
        ids = np.where(sign * uv[:, 0] > 0)[0]
        _require(len(ids) == 2)
        sides.append(corners[ids[np.argsort(uv[ids, 1])]])
    start, end = np.array(sides).transpose(1, 0, 2)
    mid = poly.minimum_rotated_rectangle.centroid.coords[0]
    previous = None
    for t, height in sections:
        pair = start + (end - start) * t if t < 1 else end
        heights = height + slope * np.einsum('ij,j->i', pair - mid, axis)
        if previous is not None:
            a, b = previous
            c, d = zip(map(tuple, pair), heights)
            yield [a, b, d, c]
        previous = list(zip(map(tuple, pair), heights))


def _platform(poly, rect):
    # The DSM fit excluded an 80 cm perimeter. Extend an inferred low
    # platform only through this band plus a pixel-centre allowance.
    axis = rect[1] - rect[0]
    axis /= np.linalg.norm(axis)
    axes = np.array([axis, [-axis[1], axis[0]]])
    xy = np.einsum('ij,kj->ik', sh.get_coordinates(poly), axes)
    uv = np.einsum('ij,kj->ik', rect, axes)
    lo, hi = uv.min(0), uv.max(0)
    low = np.where(lo - xy.min(0) < 1.12, xy.min(0) - 0.2, lo)
    high = np.where(xy.max(0) - hi < 1.12, xy.max(0) + 0.2, hi)
    box = sh.get_coordinates(sh.box(*low, *high))
    return sh.Polygon(np.einsum('ij,jk->ik', box, axes))


def _levels(poly, spec, origin):
    main = _number(spec.get('main'))
    parts = spec.get('parts')
    _require(isinstance(parts, list) and 1 <= len(parts) <= 12)
    patches = []
    for item in parts:
        _require(isinstance(item, list) and len(item) == 2)
        height = _number(item[0])
        _require(0 < min(height, main) <= max(height, main) <= 1100 and 1 <= abs(height - main) <= 8)
        rect = _array_xy(item[1]) - origin
        patch = sh.Polygon(rect)
        _require(
            patch.is_valid
            and patch.area > 1
            and len(set(map(tuple, rect))) == 4
            and poly.contains_properly(patch)
            and all(patch.disjoint(p) for p, _ in patches)
        )
        patches.append((patch, height))

    remainder = poly
    for patch, height in patches:
        expanded = False
        cutter = patch
        if height < main:
            box = _platform(poly, sh.get_coordinates(patch)[:-1])
            extended = poly.intersection(box)
            if (
                extended.geom_type == 'Polygon'
                and not extended.interiors
                and extended.area < poly.area * 0.5
                and remainder.covers(patch)
                and all(box.disjoint(p) for p, _ in patches if p is not patch)
                and remainder.intersection(box).equals(extended)
            ):
                expanded = not poly.contains_properly(box)
                cutter = box
                patch = extended
        # Use the same untrimmed cutter for both overlays. Re-clipping a
        # rounded intersection can leave a thin ledge along the original wall.
        remainder = remainder.difference(cutter)
        yield patch, height, expanded
    for part in sh.get_parts(remainder):
        yield part, main, False


def _array_xy(value, count=4):
    _require(isinstance(value, list) and len(value) == count)
    for pair in value:
        _require(
            isinstance(pair, list)
            and len(pair) == 2
            and all(type(v) in (int, float) and abs(v) <= 1e7 for v in pair)
        )
    return np.array(value, dtype=float)


_REVIEW_KINDS = ('wings', 'tiers', 'courtyard', 'podium')


def _surfaces(poly, spec, kind, origin):
    """Validate complete coverage in the same float32 frame as the extruded mesh."""
    values = spec.get('surfaces')
    _require(isinstance(values, list) and 2 <= len(values) <= 12)
    patches = []
    count = 0
    for item in values:
        _require(isinstance(item, list) and len(item) == 2)
        height = _number(item[0])
        ring = item[1]
        _require(0 < height <= 1100 and isinstance(ring, list) and len(ring) >= 3)
        count += len(ring)
        _require(count <= 256)
        xy = (_array_xy(ring, len(ring)) - origin).astype('<f4').astype(float)
        patch = sh.Polygon(xy)
        _require(len(set(map(tuple, xy))) == len(xy) and patch.is_valid and patch.area > 1)
        _require(all(patch.relate_pattern(q, 'F********') for q, _, _ in patches))
        patches.append((patch, height, False))
    levels = {z for _, z, _ in patches}
    _require(sh.union_all([q for q, _, _ in patches]).equals(poly))
    if kind == 'wings':
        _require(len(patches) == 2 and len(levels) == 1 and patches[0][0].disjoint(patches[1][0]))
    else:
        upper = sh.union_all([q for q, z, _ in patches if z > min(levels)])
        _require(len(levels) == 3 and upper.geom_type == 'MultiPolygon' and len(upper.geoms) == 2
                 and upper.geoms[0].disjoint(upper.geoms[1]))
    return patches


def _mesh(poly, spec, kind, origin, panels, atlas, facade):
    points, roof, floor, walls, texture = [], [], [], [], []
    links = defaultdict(list)

    def position(xy, h):
        return [xy[0], h, -xy[1]]

    def cap(triangle):
        i = len(points)
        points.extend(position(p, h) for p, h in triangle)
        points.extend(position(p, 0) for p, h in triangle)
        roof.extend([i, i + 1, i + 2])
        floor.extend([i + 3, i + 5, i + 4])

    def boundary(ring):
        for a, b in zip(ring, ring[1:] + ring[:1]):
            links[tuple(sorted([a[0], b[0]]))].append((a, b))

    inferred = False
    flat = kind == 'levels' or kind in _REVIEW_KINDS
    if flat:
        _require(isinstance(facade, dict))
        bay = _number(facade.get('bay_width_m'))
        storey = _number(facade.get('floor_height_m'))
        _require(1 <= bay <= 12 and 1 <= storey <= 12)
        if kind == 'courtyard':
            main = _number(spec.get('main'))
            _require(0 < main <= 1100 and set(spec) == {'main', 'ground', 'epsg'})
            surfaces = [(poly, main, False)]
        elif kind in ('wings', 'tiers'):
            surfaces = _surfaces(poly, spec, kind, origin)
        else:
            surfaces = list(_levels(poly, spec, origin))
            if kind == 'podium':
                _require(len(spec['parts']) == 1 and len(surfaces) == 2
                         and surfaces[0][1] - surfaces[1][1] >= 4)
        for surface, height, expanded in surfaces:
            inferred |= expanded
            # Quantize before triangulation. A sliver between an inferred
            # platform edge and a wall can flip winding at GLB precision.
            surface = sh.transform(surface, lambda xy: xy.astype('<f4').astype(float))
            _require(surface.is_valid and not surface.is_empty)
            surface = sh.orient_polygons(surface)
            for ring in [surface.exterior, *surface.interiors]:
                boundary([(p, height) for p in list(ring.coords)[:-1]])
            for tri in sh.orient_polygons(sh.constrained_delaunay_triangles(surface)).geoms:
                cap([(p, height) for p in list(tri.exterior.coords)[:-1]])
    else:
        for strip in _sections(poly, spec):
            boundary(strip)
            cap(strip[:3])
            cap([strip[0], strip[2], strip[3]])

    def solid(vertices):
        floor.extend(range(len(points), len(points) + len(vertices)))
        points.extend(vertices)

    starts = panels[:, 0, ::2] * [1, -1]
    directions = panels[:, 1, ::2] * [1, -1] - starts
    lengths = np.sum(directions**2, axis=1)
    _require((lengths > 0).all())
    # Split every outer wall at the same heights so a lower platform
    # reaching the facade never produces a hanging edge.
    levels = sorted({point[1] for point in points})
    _require(len(levels) >= 2 and levels[0] == 0)
    if not flat:
        levels = [0.0, levels[1] - 0.13]
        _require(levels[1] > 0)
    for segments in links.values():
        _require(len(segments) <= 2)
        (a, h), (b, k) = max(segments, key=lambda pair: pair[0][1])
        _require(0 < h <= 1100 and 0 < k <= 1100)
        if len(segments) == 2 and not flat:
            continue
        low = min(edge[0][1] for edge in segments) if len(segments) == 2 else 0.0
        if low == h:
            continue
        # Recover the same facade bay coordinates even when a wall is subdivided.
        delta = np.array([a, b])[:, None, :] - starts
        t = (delta * directions).sum(axis=2) / lengths
        residual = delta - np.clip(t, 0, 1)[:, :, None] * directions
        error = np.linalg.norm(residual, axis=2).max(axis=0)
        i = error.argmin()
        cuts = [z for z in levels if low < z < min(h, k)]
        # Evaluate the whole exposed wall, even when another roof level cuts it into strips.
        facade_step = len(segments) == 2 and (
            kind == 'tiers' or (kind in ('levels', 'podium') and h - low >= 2 * storey)
        ) and math.dist(a, b) >= bay * .6
        base = low
        for high_a, high_b in [*((z, z) for z in cuts), (h, k)]:
            vertices = [
                position(a, base),
                position(b, base),
                position(b, high_b),
                position(a, base),
                position(b, high_b),
                position(a, high_a),
            ]
            # Keep a continuous window grid across the exposed facade.
            if facade_step:
                cols = max(1, round(math.dist(a, b) / bay))
                rows = max(1, round((h - low) / storey))
                for point, side in zip(vertices, [0, 1, 1, 0, 1, 0]):
                    texture.append([cols * side / TILES, rows * (h - point[1]) / (h - low) / TILES])
                walls.extend(vertices)
            elif len(segments) == 2 or error[i] > 0.002 or (not flat and base > 0):
                solid(vertices)
            else:
                uv = atlas[i]
                span = h if flat else levels[1]
                for point, side in zip(vertices, [0, 1, 1, 0, 1, 0]):
                    texture.append(
                        [
                            uv[0, 0] + (uv[1, 0] - uv[0, 0]) * t[side, i],
                            uv[0, 1] + (uv[2, 1] - uv[0, 1]) * point[1] / span,
                        ]
                    )
                walls.extend(vertices)
            base = high_a

    _require(walls)
    points = np.asarray(points, dtype='<f4')
    triangles = np.concatenate([points[roof], points[floor], walls]).astype('<f4').reshape(-1, 3, 3)
    edges = Counter(
        (tuple(a), tuple(b)) for face in triangles for a, b in zip(face, np.roll(face, 1, axis=0))
    )
    _require(all(a != b and n == edges[b, a] == 1 for (a, b), n in edges.items()))
    a, b, c = triangles.astype(float).transpose(1, 0, 2)
    normal = np.cross(b - a, c - a)
    _require(
        (np.linalg.norm(normal, axis=1) > 0).all()
        and (normal[: len(roof) // 3, 1] > 0).all()
        and math.isclose(normal[: len(roof) // 3, 1].sum() / 2, poly.area, rel_tol=1e-5)
    )
    return points, floor, roof, walls, texture, inferred


def _attribute(doc, binary, index, width):
    accessor = doc['accessors'][index]
    view = doc['bufferViews'][accessor['bufferView']]
    _require(
        accessor['type'] == f'VEC{width}'
        and accessor['componentType'] == 5126
        and not accessor.get('byteOffset')
        and 'sparse' not in accessor
        and 'byteStride' not in view
        and view['byteLength'] == accessor['count'] * width * 4
    )
    return (
        np.frombuffer(binary, '<f4', count=accessor['count'] * width, offset=view['byteOffset'])
        .reshape(-1, width)
        .astype(float)
    )


def _replace(doc, binary, items):
    start = len(binary)
    for i, array in items:
        accessor = doc['accessors'][i]
        data = np.asarray(array, dtype='<u4' if accessor['type'] == 'SCALAR' else '<f4')
        accessor.update(
            count=len(data),
            byteOffset=len(binary) - start,
            min=np.atleast_1d(data.min(0)).tolist(),
            max=np.atleast_1d(data.max(0)).tolist(),
        )
        binary.extend(data.tobytes())
    _require(len(binary) <= MAX_BYTES)
    doc['bufferViews'][accessor['bufferView']].update(byteOffset=start, byteLength=len(binary) - start)


def reconstruct(model, path):
    features, reference, shapes, _ = read_polygons(path)
    doc, chunks = read_glb(model)
    validate_glb_chunks(doc, chunks, basic_static=True)
    frame = _building_frame(doc, textured=True)
    count = len(doc['nodes'])
    _require(
        doc.get("images")
        and 'facade' in frame
        and 'roof_reconstruction' not in frame
        and reference['crs'] == frame['crs']
        and count == len(features)
        and np.allclose(reference['origin_m'], frame['origin_m'], rtol=0, atol=0.001)
    )
    binary = bytearray(chunks[1][1])
    # Reject shared or aliased streams before changing any view.
    users = defaultdict(set)
    for j, ac in enumerate(doc['accessors']):
        users[ac['bufferView']].add(j)
    for image in doc['images']:
        _require(not users[image['bufferView']])
    stats = Counter()
    review_rows = []
    used = set()
    for i, (feature, shape, node, mesh) in enumerate(zip(features, shapes, doc['nodes'], doc['meshes'])):
        properties = feature.get('properties')
        meta = node.get('extras', {})
        _require(
            isinstance(properties, dict)
            and type(properties.get('roof_row')) is int
            and properties['roof_row'] == i == meta.get('feature_index')
        )
        kind = properties.get('roof_kind')
        _require(kind in ('keep', 'gable', 'arch', 'twin', 'levels', *_REVIEW_KINDS))
        _require((kind in _REVIEW_KINDS) == (properties.get('roof_reason') == 'review_only'))
        stats[kind] += 1
        primitives = mesh['primitives']
        _require(len(primitives) in (2, 3))
        base, top = primitives[:2]
        p, idx, ri, uv = 2 * i, 2 * i + 1, 2 * count + 2 * i, 2 * count + 2 * i + 1
        _require(
            base == dict(attributes=dict(POSITION=p), indices=idx, material=0)
            and top == dict(attributes=dict(POSITION=p, TEXCOORD_0=uv), indices=ri, material=1)
        )
        vertices, _ = building_arrays(doc, binary, p, idx)
        xy = vertices[::2, ::2].astype(float) * [1, -1]
        expected = np.asarray(
            [
                pt
                for part in sh.orient_polygons(shape).geoms
                for ring in (part.exterior, *part.interiors)
                for pt in list(ring.coords)[:-1]
            ]
        )
        _require(
            xy.shape == expected.shape
            and np.allclose(xy, expected, rtol=0, atol=0.001)
            and np.array_equal(vertices[::2, ::2], vertices[1::2, ::2])
            and (vertices[::2, 1] == 0).all()
            and (vertices[1::2, 1] == vertices[1, 1]).all()
        )
        if len(primitives) == 3:
            wall = primitives[2]['attributes']
            wp, wu = wall['POSITION'], wall['TEXCOORD_0']
            _require(wp >= 4 * count and wu == wp + 1 and not used.intersection([wp, wu]))
            used.update([wp, wu])
        if kind == 'keep':
            continue
        _require(
            len(primitives) == 3 and len(shape.geoms) == (2 if kind == 'wings' else 1)
            and all(len(part.interiors) == (1 if kind == 'courtyard' else 0) for part in shape.geoms)
            and len(xy) <= 256
        )
        if kind in _REVIEW_KINDS:
            _require(properties.get('parts_reason') == kind)
            meta['review_only'] = True
            review_rows.append(i)
        for ids in [{p}, {idx, ri}, {uv}, {wp}, {wu}]:
            _require(all(users[doc['accessors'][j]['bufferView']] == ids for j in ids))
        value = properties.get('roof_spec')
        _require(isinstance(value, str) and value.startswith('v1:') and len(value) <= 32768)
        spec = json.loads(value[3:])
        _require(
            isinstance(spec, dict)
            and type(spec.get('epsg')) is int
            and frame['crs'] == f"EPSG:{spec['epsg']}"
        )
        ground = _number(spec.get('ground'))
        panels = _attribute(doc, binary, wp, 3).reshape(-1, 6, 3)
        atlas = _attribute(doc, binary, wu, 2).reshape(-1, 6, 2)
        _require(0 < len(panels) == len(atlas) <= len(xy))
        footprint = shape if kind == 'wings' else sh.orient_polygons(shape.geoms[0])
        points, floor, roof, walls, texture, inferred = _mesh(
            footprint,
            spec, kind, frame['origin_m'], panels, atlas, frame['facade']
        )
        original_uv = _attribute(doc, binary, uv, 2)[::2]
        basis = np.c_[xy, np.ones(len(xy))]
        transform = np.linalg.lstsq(basis, original_uv, rcond=None)[0]
        _require(np.max(abs(basis @ transform - original_uv)) < 1e-5)
        mapped = np.c_[points[:, 0], -points[:, 2], np.ones(len(points))] @ transform
        _replace(doc, binary, [(p, points)])
        _replace(doc, binary, [(idx, floor), (ri, roof)])
        _replace(doc, binary, [(uv, mapped.clip(0, 1))])
        _replace(doc, binary, [(wp, walls)])
        _replace(doc, binary, [(wu, texture)])
        meta.pop("height_confidence", None)
        meta.update(
            previous_height_m=meta['height_m'],
            height_m=float(points[:, 1].max()),
            roof_profile=kind,
            inferred_platform_edges=inferred,
            terrain_m=ground,
            height_source='dsm_dtm',
        )
    doc['buffers'][0]['byteLength'] = len(binary)
    frame['roof_reconstruction'] = dict(stats)
    checked = count - stats['keep']
    return doc, bytes(binary), dict(
        **frame, building_count=count, reconstructed_count=checked,
        closed_mesh_count=checked, review_rows=review_rows,
    )
