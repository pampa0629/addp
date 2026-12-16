"""Review building polygons against authorized, grid-aligned foreground scores."""
import json
import math
import re

import numpy as np
from osgeo import gdal, ogr, osr

from segmentation import predict_grid

FIELDS = {"building_score", "building_decision", "building_reason", "building_pixels", "building_threshold"}


def _unique(items):
    result = dict(items)
    if len(result) != len(items):
        raise ValueError("duplicate GeoJSON field")
    return result


def _transform(data, source):
    crs = data.get("crs", {"type": "name", "properties": {"name": "OGC:CRS84"}})
    if crs["type"] != "name":
        raise ValueError("expected named CRS")
    name = crs["properties"]["name"]
    if name in ("OGC:CRS84", "urn:ogc:def:crs:OGC:1.3:CRS84"):
        name = "EPSG:4326"
    match = re.fullmatch(r"(?:urn:ogc:def:crs:EPSG::|EPSG:)([0-9]{4,5})", name, re.I)
    spatial = osr.SpatialReference()
    if not match or spatial.ImportFromEPSG(int(match[1])) != 0 or not (spatial.IsProjected() or spatial.IsGeographic()):
        raise ValueError("invalid candidate CRS")
    spatial.SetAxisMappingStrategy(osr.OAMS_TRADITIONAL_GIS_ORDER)
    return osr.CoordinateTransformation(spatial, source.GetSpatialRef())


def _candidate(feature, transform, inverse, width, height):
    properties = feature["properties"]
    geometry = feature["geometry"]
    if (feature["type"] != "Feature" or "crs" in feature or not isinstance(properties, dict)
            or FIELDS.intersection(properties) or "crs" in geometry
            or geometry["type"] not in ("Polygon", "MultiPolygon")):
        raise ValueError("invalid candidate or review field collision")
    geom = ogr.CreateGeometryFromJson(json.dumps(geometry, allow_nan=False))
    if (geom is None or geom.IsEmpty() or not geom.IsValid() or geom.Transform(transform) != 0
            or not geom.IsValid() or geom.GetArea() <= 0):
        raise ValueError("invalid candidate geometry")
    # Inverse transform the actual vertices, not the world envelope of a
    # rotated image. Do not let a clipped sliver pass as a whole building.
    polygons = [geom] if geometry["type"] == "Polygon" else geom
    pixels = np.array([gdal.ApplyGeoTransform(inverse, x, y)
                       for poly in polygons for x, y, *_ in poly.GetGeometryRef(0).GetPoints()])
    if not np.isfinite(pixels).all():
        raise ValueError("invalid candidate coordinates")
    left, top = pixels.min(axis=0)
    right, bottom = pixels.max(axis=0)
    if left < -1e-6 or top < -1e-6 or right > width+1e-6 or bottom > height+1e-6:
        return None
    bounds = max(0, math.floor(left)), max(0, math.floor(top)), min(width, math.ceil(right)), min(height, math.ceil(bottom))
    return geom, bounds


def _score(candidate, source, scores, check):
    if candidate is None:
        return None, 0, "outside_image"
    geom, (left, top, right, bottom) = candidate
    vectors = ogr.GetDriverByName("MEM" if int(gdal.VersionInfo()) >= 3110000 else "Memory").CreateDataSource("")
    layer = vectors.CreateLayer("candidate", source.GetSpatialRef(), geom.GetGeometryType())
    feature = ogr.Feature(layer.GetLayerDefn())
    feature.SetGeometry(geom)
    if layer.CreateFeature(feature) != 0:
        raise ValueError("invalid polygon")
    total, valid, covered = 0., 0, 0
    gt = source.GetGeoTransform()
    for y in range(top, bottom, 512):
        for x in range(left, right, 512):
            check()
            dx, dy = min(right-x, 512), min(bottom-y, 512)
            mask = gdal.GetDriverByName("MEM").Create("", dx, dy, 1, gdal.GDT_Byte)
            ox, oy = gdal.ApplyGeoTransform(gt, x, y)
            mask.SetGeoTransform((ox, gt[1], gt[2], oy, gt[4], gt[5]))
            mask.SetSpatialRef(source.GetSpatialRef())
            layer.ResetReading()
            if gdal.RasterizeLayer(mask, [1], layer, burn_values=[1]) != 0:
                raise ValueError("cannot rasterize candidate")
            inside = mask.ReadAsArray().astype(bool)
            covered += int(inside.sum())
            for i in (1, 2, 3):
                inside &= source.GetRasterBand(i).GetMaskBand().ReadAsArray(x, y, dx, dy) != 0
            valid += int(inside.sum())
            total += float(scores.ReadAsArray(x, y, dx, dy)[inside].sum(dtype=np.float64))
    if not valid:
        return None, 0, "no_valid_pixels"
    return total / valid, valid, "partial_data" if valid < covered else ""


def review(source, path, folder, model, scale, threshold, predict, check):
    data = json.loads(path.read_text(encoding="utf-8-sig"), object_pairs_hook=_unique)
    features = data["features"]
    if data["type"] != "FeatureCollection" or not isinstance(features, list) or len(features) > 10000:
        raise ValueError("invalid candidate collection")
    transform = _transform(data, source)
    inverse = gdal.InvGeoTransform(source.GetGeoTransform())
    candidates = [_candidate(f, transform, inverse, source.RasterXSize, source.RasterYSize) for f in features]
    regions = [c[1] for c in candidates if c is not None]
    scores, count = predict_grid(source, folder, model, scale, predict, check, regions)
    accepted = 0
    for feature, candidate in zip(features, candidates):
        score, pixels, reason = _score(candidate, source, scores, check)
        if not reason:
            reason = "supported" if score >= threshold else "low_score"
        passed = reason == "supported"
        accepted += passed
        feature["properties"].update(building_score=score, building_pixels=pixels, building_threshold=threshold,
                                     building_decision="pass" if passed else "review", building_reason=reason)
    output = folder / "review.geojson"
    output.write_text(json.dumps(data, ensure_ascii=False, allow_nan=False), encoding="utf-8")
    return output, count, dict(candidate_count=len(features), pass_count=accepted, review_count=len(features)-accepted)
