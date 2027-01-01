"""Stitch oriented detections in source pixels and publish geographic footprints."""
from dataclasses import asdict, dataclass
import hashlib
import json
import math

import numpy as np
from osgeo import gdal, ogr, osr

from segmentation import _window, valid_threshold, validate_image_model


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


def _is_clockwise(points):
    """Return ring winding without relying on version-specific OGR helpers."""
    ring = points if points[-1] == points[0] else [*points, points[0]]
    return sum(x1 * y2 - x2 * y1 for (x1, y1), (x2, y2) in zip(ring, ring[1:])) < 0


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
    ogr_ring = polygon.GetGeometryRef(0)
    clockwise = (ogr_ring.IsClockwise() if hasattr(ogr_ring, "IsClockwise")
                 else _is_clockwise(ring))
    if clockwise:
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


@dataclass(frozen=True)
class Partition:
    index: int
    count: int

    def validate(self):
        if (type(self.index) is not int or type(self.count) is not int
                or not 2 <= self.count <= 64 or not 1 <= self.index <= self.count):
            raise ValueError("invalid detection partition")


@dataclass(frozen=True)
class Grid:
    width: int
    height: int
    columns: int
    start: int
    stop: int

    def origin(self, block, step):
        row, col = divmod(block - self.start, self.columns)
        return col * step, row * step


def _grids(width, height, step, scale, multi_view):
    start = 0
    for factor in ((1, .75, 1.25) if multi_view else (1,)):
        divisor = scale * factor
        w, h = math.ceil(width/divisor), math.ceil(height/divisor)
        columns = math.ceil(w/step)
        stop = start + columns * math.ceil(h/step)
        yield Grid(w, h, columns, start, stop)
        start = stop


def _views(source, model, grids, rotations, start, stop, check):
    # Slice the global scan order, never crop or independently resample a partition.
    for grid in grids:
        blocks = range(max(start, grid.start), min(stop, grid.stop))
        if not blocks:
            continue
        work = source
        if (grid.width, grid.height) != (source.RasterXSize, source.RasterYSize):
            work = gdal.Translate("", source, format="VRT", width=grid.width, height=grid.height,
                                  resampleAlg="average", overviewLevel="NONE")
        for block in blocks:
            check()
            data = _window(work, *grid.origin(block, model.step), model, 0)
            yield block * rotations, data
            if rotations > 1:
                pixels = np.frombuffer(data, np.uint8).reshape(model.width, model.width, 3)
                for turns in (1, 2, 3):
                    check()
                    yield block * rotations + turns, np.rot90(pixels, turns).tobytes()


def _encode(value):
    return json.dumps(value, allow_nan=False, separators=(",", ":")).encode()


def _checkpoint(features, identity, index):
    data = dict(type="FeatureCollection", features=features,
                detection_partition=dict(identity=identity, completed=index))
    data["checksum"] = hashlib.sha256(_encode(data)).hexdigest()
    return _encode(data)


def _restore(path, identity, index, limit, accept, check):
    # A checkpoint is an authorized candidate dataset, never an execution credential.
    # Replay geometry checks from the original window coordinates, not rounded lon/lat.
    raw = path.read_bytes()
    data = json.loads(raw)
    features = data.get("features") if isinstance(data, dict) else None
    if (not isinstance(features, list) or len(features) > 50000
            or data.get("detection_partition") != dict(identity=identity, completed=index)):
        raise ValueError("invalid partition candidates")
    last = 0
    per_window = 0
    for i, feature in enumerate(features):
        if i % 1024 == 0:
            check()
        props = feature["properties"]
        number = props["window"]
        if type(number) is not int or not last <= number < limit:
            raise ValueError("invalid partition order")
        per_window = per_window + 1 if number == last else 1
        if per_window > 4096:
            raise ValueError("too many window candidates")
        last = number
        box = Box(props["x"], props["y"], props["width"], props["height"], props["angle"],
                  props["score"], props["label"])
        if accept(number, box) != feature:
            raise ValueError("inconsistent partition geometry")
    if raw != _checkpoint(features, identity, index):
        raise ValueError("inconsistent detection partition")


def detect(source, folder, model, scale, threshold, predict, check, *, multi_view=False,
           partition=None, previous=None, tenant_id=None, window_m=None):
    model.validate()
    if (type(scale) is not int or scale not in (1, 2, 4) or type(multi_view) is not bool
            or not valid_threshold(threshold) or threshold < model.threshold):
        raise ValueError("invalid detection parameters")
    width, height = source.RasterXSize, source.RasterYSize
    grids = list(_grids(width, height, model.step, scale, multi_view))
    rotations = 4 if multi_view else 1
    start, stop = 0, grids[-1].stop
    if partition is not None:
        partition.validate()
        if type(tenant_id) is not int or tenant_id < 1 or partition.count > stop:
            raise ValueError("invalid partition context")
        check()
        with open(source.GetDescription(), "rb") as stream:
            digest = hashlib.file_digest(stream, "sha256").hexdigest()
        identity = hashlib.sha256(_encode(["detection/v1", tenant_id, digest, asdict(model), scale,
                                           window_m, threshold, multi_view, partition.count])).hexdigest()
        start = stop * (partition.index-1) // partition.count
        stop = stop * partition.index // partition.count
    if (previous is not None) != (start > 0):
        raise ValueError("incorrect partition input")
    crs = osr.SpatialReference()
    crs.ImportFromEPSG(4326)
    crs.SetAxisMappingStrategy(osr.OAMS_TRADITIONAL_GIS_ORDER)
    transform = osr.CoordinateTransformation(source.GetSpatialRef(), crs)
    affine = source.GetGeoTransform()
    masks = [source.GetRasterBand(i).GetMaskBand() for i in (1, 2, 3)]
    border = (model.width - model.step)//2
    candidates = []
    partial = stop < grids[-1].stop
    features = []

    def accept(number, box):
        box.validate(model)
        block, turns = divmod(number, rotations)
        grid = next(g for g in grids if block < g.stop)
        w, h = grid.width, grid.height
        x, y = grid.origin(block, model.step)
        dx, dy = min(model.step, w-x), min(model.step, h-y)
        cx, cy = box.x, box.y
        for _ in range(turns):
            cx, cy = model.width - cy, cx
        cx, cy = cx - border, cy - border
        if box.score < threshold or not (0 <= cx < dx and 0 <= cy < dy):
            return
        cx, cy = x + cx, y + cy
        points = box.corners(cx, cy, turns)
        if not all(-1e-9 <= a <= w+1e-9 and -1e-9 <= b <= h+1e-9
                   and abs(a-cx) <= model.width and abs(b-cy) <= model.width
                   for a, b in points):
            return
        if any(mask.ReadAsArray(int(cx*width/w), int(cy*height/h), 1, 1)[0, 0] == 0 for mask in masks):
            return
        # Clamp sub-nanopixel trigonometric roundoff at exact right angles.
        points = [(min(w, max(0, a))*width/w, min(h, max(0, b))*height/h) for a, b in points]
        candidates.append((box, points))
        if len(candidates) > 50000:
            raise ValueError("too many detection candidates")
        if partial or block < start:
            feature = _feature(box, points, transform, affine)
            feature["properties"].update(window=number, **asdict(box))
            if partial:
                features.append(feature)
            return feature

    if previous is not None:
        _restore(previous, identity, partition.index-1, start * rotations, accept, check)
    count = 0
    for number, rgb in _views(source, model, grids, rotations, start, stop, check):
        actual, boxes = predict(model, rgb)
        if actual != model or not isinstance(boxes, list) or len(boxes) > 4096:
            raise ValueError("inconsistent detection response")
        count += 1
        for box in boxes:
            accept(number, box)
    summary = {}
    if partition:
        summary.update(partition_index=partition.index, partition_count=partition.count,
                       total_windows=grids[-1].stop * rotations, complete=not partial)
    if partial:
        data = _checkpoint(features, identity, partition.index)
        summary.update(candidate_count=len(features))
    else:
        features = [_feature(box, points, transform, affine) for box, points in _suppress(candidates, check)]
        data = _encode(dict(type="FeatureCollection", features=features))
        summary.update(detection_count=len(features))
    check()
    if len(data) > 16 << 20:
        raise ValueError("detection output too large")
    output = folder / "detections.geojson"
    output.write_bytes(data)
    return output, count, summary
