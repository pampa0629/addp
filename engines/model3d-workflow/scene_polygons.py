"""Validated polygon collections in a common local east/north frame."""
import json
import math
import re

import numpy as np
import shapely
from pyproj import Transformer

MAX_BYTES = 16 * 1024 * 1024
MAX_VERTICES = 200_000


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
        raise ValueError("Expected 1 to 10000 polygon features")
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
                    raise ValueError("Polygon vertex limit exceeded")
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


def read_polygons(path):
    data = json.loads(path.read_text(encoding='utf-8-sig'))
    shapes = _read_features(data)
    epsg, origin, local, areas = _project(shapes, _source_epsg(data))
    frame = dict(crs=f"EPSG:{epsg}", origin_m=origin.tolist(), axes="east,up,south")
    return data['features'], frame, local, areas
