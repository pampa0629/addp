"""Local, metre-based building solids from an authorized GeoJSON FeatureCollection."""
from __future__ import annotations

import math
from pathlib import Path

import numpy as np
import shapely

from scene_polygons import read_polygons

FACADE_STYLES = ('residential', 'office', 'campus', 'industrial')


def _number(value, name, *, positive=True):
    if (type(value) not in (int, float) or not 0 <= value <= float(np.finfo('f').max)
            or (positive and np.float32(value) == 0)):
        raise ValueError(f"{name} must be a finite {'positive' if positive else 'nonnegative'} number")
    return float(value)


def _settings(options):
    if not isinstance(options, dict) or options.keys() - {
        'height_m', 'height_field', 'floors_field', 'floor_height_m', 'min_area_m2',
        'facade_style_field', 'height_strategy'
    }:
        raise ValueError("Invalid building options")
    if not isinstance(options.get('facade_style_field', ''), str):
        raise ValueError("Expected a facade style field name")
    field = options.get('height_field', '')
    floors = options.get('floors_field', '')
    if not isinstance(field, str) or not isinstance(floors, str) or (field and floors):
        raise ValueError("Specify either height_field or floors_field")
    height = _number(options.get('height_m', 10), 'height_m')
    floor_height = _number(options.get('floor_height_m', 3), 'floor_height_m')
    minimum = _number(options.get('min_area_m2', 0), 'min_area_m2', positive=False)
    strategy = options.get('height_strategy', 'attribute' if field else 'floors' if floors else 'fixed')
    if not isinstance(strategy, str) or strategy not in {'fixed', 'attribute', 'floors', 'footprint_heuristic'}:
        raise ValueError("Invalid height_strategy")
    if strategy in {'fixed', 'footprint_heuristic'} and (field or floors):
        raise ValueError("height_strategy cannot be combined with height_field or floors_field")
    if strategy == 'attribute' and not field:
        raise ValueError("height_strategy=attribute requires height_field")
    if strategy == 'floors' and not floors:
        raise ValueError("height_strategy=floors requires floors_field")

    def resolve(properties):
        if field:
            return _number(properties.get(field), 'height attribute')
        if floors:
            count = _number(properties.get(floors), 'floor count')
            if not count.is_integer():
                raise ValueError("Floor count must be integral")
            return _number(count * floor_height, 'calculated height')
        return height

    return resolve, minimum, strategy


def _footprint_height(shape, properties):
    """Estimate a display height continuously from footprint evidence.

    A single orthophoto has no elevation signal. This intentionally remains a
    bounded, low-confidence heuristic and is recorded as such in the GLB.
    The logarithmic area term avoids putting most city blocks into one height
    bucket, while compactness and detector score only make small adjustments.
    """
    area = max(float(shape.area), 1e-6)
    minx, miny, maxx, maxy = shape.bounds
    short, long = sorted((maxx - minx, maxy - miny))
    aspect = long / max(short, 1e-6)
    compactness = min(1.0, 4.0 * math.pi * area / max(float(shape.length) ** 2, 1e-6))
    score = properties.get('score', 0.8)
    score = float(score) if type(score) in (int, float) and math.isfinite(score) else 0.8
    score_factor = 0.96 + 0.08 * min(max(score, 0.0), 1.0)
    shape_factor = 0.92 + 0.08 * min(aspect / 4.0, 1.0) + 0.04 * compactness
    height = (4.0 + 2.5 * math.log1p(area / 100.0)) * shape_factor * score_factor
    return min(24.0, max(4.0, height))


def _solid(shape, height, *, allow_touching_rings=False):
    vertices, faces = [], []
    for polygon in shapely.orient_polygons(shape).geoms:
        indices = {}
        for ring in (polygon.exterior, *polygon.interiors):
            coords = list(ring.coords)
            # A valid road island may meet its exterior at exactly one point.
            # Share that vertex, while still rejecting collapsed ring edges.
            if len(set(coords[:-1])) != len(coords) - 1:
                raise ValueError("Duplicate or collapsed building vertex")
            for x, y in coords[:-1]:
                if (x, y) in indices:
                    if allow_touching_rings:
                        continue
                    raise ValueError("Duplicate or collapsed building vertex")
                indices[x, y] = len(vertices)
                vertices.extend(((x, 0, -y), (x, height, -y)))
            # CCW exterior, CW holes. GLB uses +Y up and -Z north.
            for start, end in zip(coords, coords[1:]):
                a, b = indices[start], indices[end]
                faces.extend(((a, b, b+1), (a, b+1, a+1)))
        caps = shapely.constrained_delaunay_triangles(polygon)
        if not math.isclose(caps.area, polygon.area, rel_tol=1e-8):
            raise ValueError("Triangulation did not preserve footprint area")
        for tri in shapely.orient_polygons(caps).geoms:
            a, b, c = (indices[pt] for pt in list(tri.exterior.coords)[:-1])
            faces.extend(((a+1, b+1, c+1), (c, b, a)))
    return vertices, faces


def build_scene(path: Path, options: dict):
    resolve, minimum, mode = _settings(options)
    features, frame, local, areas = read_polygons(path)
    frame['height_mode'] = mode
    doc = dict(asset=dict(version="2.0", generator="ADDP Model3D"), scene=0,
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
        return view

    area = 0.0
    for i, shape in enumerate(local):
        if areas[i] < minimum:
            continue
        props = features[i].get('properties')
        if props is not None and not isinstance(props, dict):
            raise ValueError(f"Invalid properties at feature {i}")
        properties = props or {}
        height = (_footprint_height(shape, properties) if mode == 'footprint_heuristic'
                  else resolve(properties))
        vertices, faces = _solid(shape, height)
        primitive = dict(attributes=dict(POSITION=accessor(vertices)), indices=accessor(faces, index=True))
        node = len(doc['nodes'])
        doc['meshes'].append(dict(primitives=[primitive]))
        node_extras = dict(feature_index=i, height_m=height, area_m2=float(areas[i]))
        if mode == 'footprint_heuristic':
            node_extras.update(height_source='footprint_heuristic', height_confidence=0.35,
                               height_method='bounded_area_shape_estimate')
        elif properties.get('height_source'):
            node_extras['height_source'] = properties['height_source']
            if properties.get('height_confidence') is not None:
                node_extras['height_confidence'] = properties['height_confidence']
        doc['nodes'].append(dict(name=f'Building-{i+1}', mesh=node, extras=node_extras))
        field = options.get('facade_style_field')
        if field:
            hint = (props or {}).get(field)
            if hint not in (None, ''):
                if hint not in FACADE_STYLES:
                    raise ValueError(f"Invalid facade style at feature {i}")
                doc['nodes'][-1]['extras']['facade_hint'] = hint
        doc['scenes'][0]['nodes'].append(node)
        area += float(areas[i])
    if not doc['nodes']:
        raise ValueError("No building features meet the minimum area")
    doc['buffers'] = [dict(byteLength=len(binary))]
    facts = dict(**frame, input_count=len(features), building_count=len(doc['nodes']), area_m2=area)
    return doc, bytes(binary), facts
