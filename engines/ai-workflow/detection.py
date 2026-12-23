"""Stitch oriented detections in source pixels and publish geographic footprints."""
from dataclasses import dataclass
import json
import math

import numpy as np
from osgeo import gdal, ogr, osr

from segmentation import _blocks, _window, valid_threshold, validate_image_model


@dataclass(frozen=True)
class DetectionModel:
    profile_id: str
    profile_version: int
    deployment_id: str
    digest: str
    width: int
    step: int
    threshold: float
    targets: tuple[str, ...]

    def validate(self):
        validate_image_model(self)
        if (not isinstance(self.targets, tuple) or not 1 <= len(self.targets) <= 64
                or not all(isinstance(t, str) and t.strip() == t and 0 < len(t.encode()) <= 64 for t in self.targets)
                or len(set(self.targets)) != len(self.targets)):
            raise ValueError("invalid detection profile")


@dataclass(frozen=True)
class Box:
    x: float
    y: float
    width: float
    height: float
    angle: float
    score: float
    label: str

    def validate(self, model):
        if (self.label not in model.targets
                or not all(type(v) in (float, int) and math.isfinite(v)
                           for v in (self.x, self.y, self.width, self.height, self.angle, self.score))
                or min(self.width, self.height) <= 0 or not 0 <= self.score <= 1):
            raise ValueError("invalid oriented box")

    def corners(self, x, y, turns):
        angle = self.angle + turns*math.pi/2
        c, s = math.cos(angle), math.sin(angle)
        a, b = self.width / 2, self.height / 2
        return [(x + u*c - v*s, y + u*s + v*c) for u, v in ((-a, -b), (a, -b), (a, b), (-a, b))]


def _polygon(points):
    ring = ogr.Geometry(ogr.wkbLinearRing)
    for x, y in [*points, points[0]]:
        ring.AddPoint_2D(x, y)
    poly = ogr.Geometry(ogr.wkbPolygon)
    poly.AddGeometry(ring)
    if not poly.IsValid() or poly.GetArea() <= 0:
        raise ValueError("invalid footprint")
    return poly


def _suppress(candidates, check):
    # Compare actual rotated rectangles, not their axis-aligned envelopes.
    # A grid limits comparisons to earlier winners in overlapping cells.
    grid = {}
    for index, (box, points) in enumerate(sorted(candidates, key=lambda pair: -pair[0].score)):
        if index % 128 == 0:
            check()
        poly = _polygon(points)
        left, right, top, bottom = poly.GetEnvelope()
        cells = [(i, j) for i in range(int(left//128), int(right//128)+1)
                 for j in range(int(top//128), int(bottom//128)+1)]
        seen = {k: g for cell in cells for k, g in grid.get(cell, ())}
        for other in seen.values():
            if not poly.Intersects(other):
                continue
            intersection = poly.Intersection(other)
            if intersection is None:
                raise ValueError("invalid intersection")
            area = intersection.GetArea() if intersection.GetDimension() == 2 else 0
            if area >= 0.45 * (poly.GetArea() + other.GetArea() - area):
                break
        else:
            for cell in cells:
                grid.setdefault(cell, []).append((index, poly))
            yield box, points


def _feature(box, points, transform, affine):
    world = [gdal.ApplyGeoTransform(affine, x, y) for x, y in points]
    ring = [[lon, lat] for lon, lat, *_ in transform.TransformPoints(world)]
    if (not all(-180 <= x <= 180 and -90 <= y <= 90 for x, y in ring)
            or max(x for x, _ in ring) - min(x for x, _ in ring) > 180):
        raise ValueError("unsupported geographic footprint")
    polygon = _polygon(ring)
    if polygon.GetGeometryRef(0).IsClockwise():
        ring.reverse()
    ring.append(ring[0])
    # Odd-sized grids can rescale the axes by slightly different factors.
    a, b = max(zip(points[:2], points[1:3]), key=lambda edge: math.dist(*edge))
    axis = math.degrees(math.atan2(b[1]-a[1], b[0]-a[0])) % 180
    return dict(type="Feature", properties=dict(label=box.label, score=box.score, image_axis_deg=axis),
                geometry=dict(type="Polygon", coordinates=[ring]))


def ground_scale(source, window_pixels, target_m):
    """Measure the central pixel in Earth-centred metres, including rotation and shear."""
    centre = (source.RasterXSize / 2, source.RasterYSize / 2)
    affine = source.GetGeoTransform()
    earth = osr.SpatialReference()
    earth.ImportFromEPSG(4978)
    transform = osr.CoordinateTransformation(source.GetSpatialRef(), earth)

    def point(dx, dy):
        xy = gdal.ApplyGeoTransform(affine, centre[0] + dx, centre[1] + dy)
        return np.asarray(transform.TransformPoint(*xy))

    x = point(.5, 0) - point(-.5, 0)
    y = point(0, .5) - point(0, -.5)
    gsd = math.sqrt(float(np.linalg.norm(np.cross(x, y))))
    if not math.isfinite(gsd) or gsd <= 0:
        raise ValueError("invalid ground resolution")
    base = window_pixels * gsd
    scale = min((1, 2, 4), key=lambda n: abs(math.log(base * n) - math.log(target_m)))
    return scale, gsd


def _views(source, model, scale, multi_view, check):
    width, height = source.RasterXSize, source.RasterYSize
    for factor in ((1, .75, 1.25) if multi_view else (1,)):
        divisor = scale * factor
        w, h = math.ceil(width/divisor), math.ceil(height/divisor)
        work = gdal.Translate("", source, format="VRT", width=w, height=h, resampleAlg="average",
                              overviewLevel="NONE") if divisor != 1 else source
        for x, y, dx, dy in _blocks(w, h, model.step):
            check()
            data = _window(work, x, y, model, 0)
            yield data, w, h, x, y, dx, dy, 0
            if multi_view:
                pixels = np.frombuffer(data, np.uint8).reshape(model.width, model.width, 3)
                for turns in (1, 2, 3):
                    check()
                    yield np.rot90(pixels, turns).tobytes(), w, h, x, y, dx, dy, turns


def detect(source, folder, model, scale, threshold, predict, check, *, multi_view=False):
    model.validate()
    if (type(scale) is not int or scale not in (1, 2, 4) or type(multi_view) is not bool
            or not valid_threshold(threshold) or threshold < model.threshold):
        raise ValueError("invalid detection parameters")
    width, height = source.RasterXSize, source.RasterYSize
    crs = osr.SpatialReference()
    crs.ImportFromEPSG(4326)
    crs.SetAxisMappingStrategy(osr.OAMS_TRADITIONAL_GIS_ORDER)
    transform = osr.CoordinateTransformation(source.GetSpatialRef(), crs)
    masks = [source.GetRasterBand(i).GetMaskBand() for i in (1, 2, 3)]
    border = (model.width - model.step)//2
    candidates = []
    count = 0
    for rgb, w, h, x, y, dx, dy, turns in _views(source, model, scale, multi_view, check):
        actual, boxes = predict(model, rgb)
        if actual != model or not isinstance(boxes, list) or len(boxes) > 4096:
            raise ValueError("inconsistent detection response")
        count += 1
        for box in boxes:
            box.validate(model)
            cx, cy = box.x, box.y
            for _ in range(turns):
                cx, cy = model.width - cy, cx
            cx, cy = cx - border, cy - border
            if box.score < threshold or not (0 <= cx < dx and 0 <= cy < dy):
                continue
            cx, cy = x + cx, y + cy
            points = box.corners(cx, cy, turns)
            if not all(-1e-9 <= a <= w+1e-9 and -1e-9 <= b <= h+1e-9
                       and abs(a-cx) <= model.width and abs(b-cy) <= model.width
                       for a, b in points):
                continue
            if any(mask.ReadAsArray(int(cx*width/w), int(cy*height/h), 1, 1)[0, 0] == 0 for mask in masks):
                continue
            # Clamp sub-nanopixel trigonometric roundoff at exact right angles.
            candidates.append((box, [(min(w, max(0, a))*width/w, min(h, max(0, b))*height/h)
                                     for a, b in points]))
            if len(candidates) > 50000:
                raise ValueError("too many detection candidates")
    features = [_feature(box, points, transform, source.GetGeoTransform())
                for box, points in _suppress(candidates, check)]
    check()
    output = folder / "detections.geojson"
    data = json.dumps(dict(type="FeatureCollection", features=features), allow_nan=False, separators=(",", ":")).encode()
    if len(data) > 16 << 20:
        raise ValueError("detection output too large")
    output.write_bytes(data)
    return output, count, dict(detection_count=len(features))
