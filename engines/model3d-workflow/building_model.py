"""Local, metre-based building solids from an authorized GeoJSON FeatureCollection."""
from __future__ import annotations

import json
import math
import re
from pathlib import Path

import numpy as np
import shapely
from pyproj import Transformer

MAX_BYTES = 16 * 1024 * 1024
MAX_VERTICES = 200_000
FACADE_STYLES = ('residential', 'office', 'campus', 'industrial')


def _number(value, name, *, positive=True):
    if (type(value) not in (int, float) or not 0 <= value <= float(np.finfo('f').max)
            or (positive and np.float32(value) == 0)):
        raise ValueError(f"{name} must be a finite {'positive' if positive else 'nonnegative'} number")
    return float(value)


def _settings(options):
    if not isinstance(options, dict) or options.keys() - {
        'height_m', 'height_field', 'floors_field', 'floor_height_m', 'min_area_m2', 'facade_style_field'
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

    def resolve(properties):
        if field:
            return _number(properties.get(field), 'height attribute')
        if floors:
            count = _number(properties.get(floors), 'floor count')
            if not count.is_integer():
                raise ValueError("Floor count must be integral")
            return _number(count * floor_height, 'calculated height')
        return height

    return resolve, minimum, 'attribute' if field else 'floors' if floors else 'fixed'


def _source_epsg(data):
    if 'crs' not in data:
        return 4326
    crs = data['crs']
    if isinstance(crs, dict) and crs.get('type') == 'name' and isinstance(crs.get('properties'), dict):
        name = crs['properties'].get('name')
        if name in ('OGC:CRS84', 'urn:ogc:def:crs:OGC:1.3:CRS84'):
            return 4326
        match = re.fullmatch(r'(?:urn:ogc:def:crs:EPSG::|EPSG:)([0-9]{4,5})', str(name), re.I)
        if match:
            code = int(match[1])
            if code in (4326, 3857) or 32601 <= code <= 32660 or 32701 <= code <= 32760:
                return code
    raise ValueError("Expected WGS84, Web Mercator or WGS84 UTM GeoJSON")


def _read_features(data):
    if not isinstance(data, dict) or data.get('type') != 'FeatureCollection':
        raise ValueError("Expected a GeoJSON FeatureCollection")
    features = data.get('features')
    if not isinstance(features, list) or not 1 <= len(features) <= 10000:
        raise ValueError("Expected 1 to 10000 building features")
    shapes = []
    count = 0
    for i, feature in enumerate(features):
        if not isinstance(feature, dict) or feature.get('type') != 'Feature' or 'crs' in feature:
            raise ValueError(f"Invalid feature {i}")
        geom = feature.get('geometry')
        if not isinstance(geom, dict) or geom.get('type') not in ('Polygon', 'MultiPolygon') or 'crs' in geom:
            raise ValueError(f"Expected polygon geometry at feature {i}")
        parts = geom.get('coordinates')
        if geom['type'] == 'Polygon':
            parts = [parts]
        if not isinstance(parts, list) or not parts:
            raise ValueError(f"Empty geometry at feature {i}")
        polygons = []
        for rings in parts:
            if not isinstance(rings, list) or not rings:
                raise ValueError(f"Missing rings at feature {i}")
            for ring in rings:
                if not isinstance(ring, list) or len(ring) < 4 or ring[0] != ring[-1]:
                    raise ValueError(f"Unclosed or short ring at feature {i}")
                count += len(ring)
                if count > MAX_VERTICES:
                    raise ValueError("Building vertex limit exceeded")
                for xy in ring:
                    if not isinstance(xy, list) or len(xy) != 2 or not all(
                        type(v) in (float, int) and math.isfinite(v) for v in xy
                    ):
                        raise ValueError(f"Expected finite XY positions at feature {i}")
            polygons.append(shapely.Polygon(rings[0], rings[1:]))
        shape = shapely.MultiPolygon(polygons)
        if not shape.is_valid:
            raise ValueError(f"Invalid polygon topology at feature {i}")
        shapes.append(shape)
    return shapes


def _project(shapes, source):
    # One projected frame and one origin for the entire scene, including multipart features.
    x0, y0, x1, y1 = shapely.total_bounds(shapes)
    if source == 4326 and not (-180 <= x0 <= x1 <= 180 and -90 <= y0 <= y1 <= 90):
        raise ValueError("Out-of-range WGS84 coordinates")
    geographic = Transformer.from_crs(source, 4326, always_xy=True)
    lon, lat = geographic.transform((x0 + x1) / 2, (y0 + y1) / 2, errcheck=True)
    _, south, _, north = geographic.transform_bounds(x0, y0, x1, y1, errcheck=True)
    if not -80 <= south <= north <= 84:
        raise ValueError("Scene outside UTM coverage")
    epsg = (32600 if lat >= 0 else 32700) + min(60, int((lon + 180) / 6) + 1)
    transformer = Transformer.from_crs(source, epsg, always_xy=True)
    projected = shapely.transform(shapes, transformer.transform, interleaved=False)
    bounds = shapely.total_bounds(projected).reshape(2, 2)
    if not np.isfinite(bounds).all() or np.max(bounds[1] - bounds[0]) > 100_000:
        raise ValueError("Expected a local scene within 100 km")
    origin = bounds.mean(axis=0)
    # Quantize before triangulation. Collapsed edges must not become broken GLB faces.
    local = shapely.transform(projected, lambda xy: (xy - origin).astype('f4').astype('f8'))
    if not shapely.is_valid(local).all():
        raise ValueError("Invalid polygons after projection or float32 conversion")
    return epsg, origin, local, shapely.area(projected)


def _solid(shape, height):
    vertices, faces = [], []
    for polygon in shapely.orient_polygons(shape).geoms:
        indices = {}
        for ring in (polygon.exterior, *polygon.interiors):
            coords = list(ring.coords)
            for x, y in coords[:-1]:
                if (x, y) in indices:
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
    data = json.loads(path.read_text(encoding='utf-8-sig'))
    shapes = _read_features(data)
    epsg, origin, local, areas = _project(shapes, _source_epsg(data))
    frame = dict(crs=f"EPSG:{epsg}", origin_m=origin.tolist(), axes="east,up,south", height_mode=mode)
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
        props = data['features'][i].get('properties')
        if props is not None and not isinstance(props, dict):
            raise ValueError(f"Invalid properties at feature {i}")
        height = resolve(props or {})
        vertices, faces = _solid(shape, height)
        primitive = dict(attributes=dict(POSITION=accessor(vertices)), indices=accessor(faces, index=True))
        node = len(doc['nodes'])
        doc['meshes'].append(dict(primitives=[primitive]))
        doc['nodes'].append(dict(name=f'Building-{i+1}', mesh=node,
                                 extras=dict(feature_index=i, height_m=height, area_m2=float(areas[i]))))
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
    facts = dict(**frame, input_count=len(shapes), building_count=len(doc['nodes']), area_m2=area)
    return doc, bytes(binary), facts
