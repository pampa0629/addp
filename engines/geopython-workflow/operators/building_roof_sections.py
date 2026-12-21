"""Propose roof sections for review from two offset RGB and prediction windows."""
from typing import NamedTuple

import geopandas as gpd
import numpy as np
from osgeo import gdal
import shapely

from .base import OperatorCategory, OperatorMetadata, OperatorParam, OperatorType, OutputPort, register_operator
from .building_fusion import FusionInputError, _layers, _polygons
from .raster_compute import _blocks, _crs, _open, _require_same_grid


def _window(rgb, instances, semantic, crs):
    try:
        image, labels, mask = map(_open, (rgb, instances, semantic))
        _require_same_grid(image, labels)
        _require_same_grid(image, mask)
    except ValueError as exc:
        raise FusionInputError('roof_grid') from exc
    if not _crs(image.GetProjection()).IsSame(_crs(crs.to_wkt())):
        raise FusionInputError('crs')
    for ds, dtype, colors in [
        (image, gdal.GDT_Byte, (gdal.GCI_RedBand, gdal.GCI_GreenBand, gdal.GCI_BlueBand)),
        (labels, gdal.GDT_Int32, (gdal.GCI_GrayIndex,)),
        (mask, gdal.GDT_Byte, (gdal.GCI_GrayIndex,)),
    ]:
        if ds.RasterCount != len(colors):
            raise FusionInputError('roof_bands')
        for index, color in enumerate(colors, 1):
            band = ds.GetRasterBand(index)
            if (band.DataType != dtype or band.GetColorInterpretation() != color
                    or band.GetScale() not in (None, 1) or band.GetOffset() not in (None, 0)):
                raise FusionInputError('roof_bands')
    return image, labels, mask


def _axes(geometry):
    parts = shapely.get_parts(geometry)
    if len(parts) != 1 or len(parts[0].exterior.coords) != 5 or parts[0].interiors:
        return None
    # Normalize the ring so vertex order cannot change section numbers or peak ties.
    xy = np.asarray(parts[0].normalize().exterior.coords)[::-1]
    edges = np.diff(xy, axis=0)
    i = np.linalg.norm(edges, axis=1).argmax()
    long, short = edges[i], -edges[i - 1]
    width, height = np.linalg.norm(long), np.linalg.norm(short)
    if (width < 1.5 * height or abs(long @ short) > width * height * 1e-8
            or np.linalg.norm(edges[(i + 2) % 4] + long) > height * 1e-8):
        return None
    # Orient the long axis eastward (northward for vertical walls).
    if tuple(long) < (0, 0):
        return xy[(i + 2) % 4], -long, -short
    return xy[i], long, short


def _sample(window, axes):
    image = window[0]
    inverse = np.asarray(gdal.InvGeoTransform(image.GetGeoTransform())).reshape(2, 3)
    origin, dx, dy = np.asarray(axes) @ inverse[:, 1:].T
    origin += inverse[:, 0]
    lengths = np.linalg.norm([dx, dy], axis=1)
    if not ((lengths >= 64) & (lengths <= 1024)).all() or not np.isfinite(origin).all():
        return None
    w, h = np.rint(lengths).astype(int)
    u = (np.arange(w) + .5) / w
    v = (np.arange(h)[:, None] + .5) / h
    indices = []
    for start, a, b, limit in zip(origin, dx, dy, (image.RasterXSize, image.RasterYSize)):
        pixels = start + a * u + b * v
        if pixels.min() < 0 or pixels.max() >= limit:
            return None
        indices.append(pixels.astype(np.int64))
    return _sample_pixels(window, *indices)


def _sample_pixels(window, x, y):
    h, w = x.shape
    left, top = int(x.min()), int(y.min())
    bounds = (left, top, int(x.max()) - left + 1, int(y.max()) - top + 1)
    # Only retain the three colour bands and two foreground flags for this roof.
    sampled = np.empty((h, w, 5), dtype=np.uint8)
    for ds, offset in zip(window, (0, 3, 4)):
        for i, j, bands, valid in _blocks(ds, range(1, ds.RasterCount + 1), window=bounds, native=True):
            rows, cols = bands[0].shape
            take = (x >= i) & (x < i + cols) & (y >= j) & (y < j + rows)
            local = y[take] - j, x[take] - i
            for k, (band, mask) in enumerate(zip(bands, valid)):
                if not mask[local].all():
                    return None
                values = band[local]
                if (offset == 3 and (values < 0).any()) or (offset == 4 and (values > 1).any()):
                    raise FusionInputError('roof_bands')
                sampled[:, :, offset + k][take] = values > 0 if offset else values
    return sampled


def _smooth(a, radius, axis=0):
    data = np.moveaxis(a, axis, 0)
    padded = np.pad(data, [(radius, radius)] + [(0, 0)] * (a.ndim - 1), mode='edge')
    sums = np.cumsum(padded, axis=0, dtype=float)
    size = 2 * radius + 1
    sums[size:] -= sums[:-size]
    return np.moveaxis(sums[size - 1:] / size, 0, axis)


def _texture(rgb):
    # Allow a slight lateral deviation along the seam. Clip very bright edges so
    # a short, high contrast feature cannot outweigh a continuous roof boundary.
    d = max(1, round(rgb.shape[0] * .01))
    radius = max(1, d // 2)
    smoothed = _smooth(_smooth(rgb, radius), radius, 1)
    contrast = np.sqrt(np.mean((smoothed[:, 2*d:] - smoothed[:, :-2*d]) ** 2, axis=2))
    padded = np.pad(contrast, ((0, 0), (2*d, 2*d)))
    peaks = np.lib.stride_tricks.sliding_window_view(padded, 2*d + 1, axis=1).max(axis=-1)
    return _smooth((peaks > 18).mean(0), d), _smooth(np.minimum(peaks, 42).mean(0), d)


def _peaks(score, span, strength, valid=None):
    candidates = []
    for i in range(span, len(score) - span):
        if valid is not None and not valid[i]:
            continue
        if score[i] < max(score[i - 1], score[i + 1]):
            continue
        floor = max(score[i-span:i].min(), score[i+1:i+span].min())
        if score[i] - floor > strength:
            candidates.append((score[i], i))
    chosen = []
    for _, i in sorted(candidates, reverse=True):
        if all(abs(i - j) >= span for j in chosen):
            chosen.append(i)
    return sorted(chosen)


def _seams(data):
    h = data.shape[0]
    span = round(.35 * h)
    continuity, score = _texture(data[:, :, :3])
    cuts = _peaks(score, span, 10, continuity > .8)
    for k in (3, 4):
        valleys = _peaks(-_smooth(data[:, :, k].mean(0), max(1, round(.035 * h))), span, .18)
        if any(not any(abs(i - j) <= .1 * h for j in valleys) for i in cuts):
            return cuts, False
    return cuts, bool(cuts)


def _extent(data):
    h = data.shape[0]
    continuity, score = _texture(data[:, :, :3].transpose(1, 0, 2))
    margin = round(.15 * h)
    j = int(score[margin:-margin].argmax()) + margin
    if continuity[j] > .95 and score[j] > 38:
        before = data[:j, :, 3:].mean(axis=(0, 1))
        after = data[j:, :, 3:].mean(axis=(0, 1))
        if before.max() < .35 and after.min() > .65:
            return j, h
        if after.max() < .35 and before.min() > .65:
            return 0, j
    return 0, h


def _sections(axes, data, cuts):
    pt, long, short = axes
    h, w = data.shape[:2]
    spans = [(l, r, *(_extent(data[:, l:r]) if l == 0 or r == w else (0, h)))
             for l, r in zip([0] + cuts, cuts + [w])]

    def side(x, start, stop, neighbor):
        # Insert the identical junction in both rings where a shortened end meets
        # a full-length section. Interpolating it twice can introduce an overlap.
        ends = spans[neighbor][2:] if 0 <= neighbor < len(spans) else ()
        ys = [start, *(y for y in ends if start < y < stop), stop]
        return [pt + long * (x / w) + short * (y / h) for y in ys]

    for i, (left, right, start, stop) in enumerate(spans):
        points = side(left, start, stop, i - 1) + side(right, start, stop, i + 1)[::-1]
        yield shapely.MultiPolygon([shapely.Polygon(points)])


def _propose(geometry, windows):
    axes = _axes(geometry)
    if axes is None:
        return (), 'shape'
    first, second = (_sample(window, axes) for window in windows)
    if first is None or second is None:
        return (), 'sampling'
    a, ok_a = _seams(first)
    b, ok_b = _seams(second)
    if not a and not b:
        return (), 'no_seam'
    if len(a) != len(b) or any(abs(i / first.shape[1] - j / second.shape[1]) > .02 for i, j in zip(a, b)):
        return (), 'unstable'
    if not (ok_a or ok_b):
        return (), 'missing_support'
    sections = _sections(axes, first, a) if ok_a else _sections(axes, second, b)
    return sections, None


class _WallSample(NamedTuple):
    seam: bool
    supported: bool
    shift: np.ndarray
    resolution: float


def _wall_sample(window, endpoints, parts):
    # Evaluate one narrow strip in native pixels. Never move a reference wall
    # to a nearby edge or use an instance identifier as independent evidence.
    transform = np.asarray(window[0].GetGeoTransform()).reshape(2, 3)
    inverse = np.asarray(gdal.InvGeoTransform(window[0].GetGeoTransform())).reshape(2, 3)
    start, stop = endpoints @ inverse[:, 1:].T + inverse[:, 0]
    delta = stop - start
    length = np.linalg.norm(delta)
    if not 16 <= length <= 1024:
        return None
    normal = np.array([-delta[1], delta[0]]) / length
    line = start + np.linspace(.1, .9, round(.8 * length))[:, None] * delta
    pixels = line[:, None, :] + np.arange(-6, 7)[None, :, None] * normal
    x, y = np.floor(pixels).transpose(2, 0, 1)
    image = window[0]
    if x.min() < 0 or y.min() < 0 or x.max() >= image.RasterXSize or y.max() >= image.RasterYSize:
        return None
    # Exclude street, courtyard and neighbouring pixels from both side tests.
    centres = (np.stack((x, y), axis=-1) + .5) @ transform[:, 1:].T + transform[:, 0]
    sides = (slice(0, 3), slice(-3, None))
    inside = []
    for side in sides:
        sx, sy = centres[:, side].transpose(2, 0, 1)
        masks = [shapely.contains_xy(part, sx, sy) for part in parts]
        inside.append(max(enumerate(masks), key=lambda item: item[1].sum()))
    if inside[0][0] == inside[1][0] or any(mask.mean() < .8 for _, mask in inside):
        return None
    data = _sample_pixels(window, x.astype(np.int64), y.astype(np.int64))
    if data is None:
        return None
    supported = all(data[:, side, 3:][mask].mean(axis=0).min() > .5
                    for side, (_, mask) in zip(sides, inside))
    rgb = data[:, :, :3].astype(float)
    contrast = np.abs(rgb[:, 2:] - rgb[:, :-2]).mean(axis=2)
    # A consistent offset across the wall is required, not unrelated local peaks.
    # Repeating roof stripes and noisy patches can pass the continuity test
    # everywhere. Require a peak above the background on both sides too.
    profile = np.minimum(contrast, 64).mean(axis=0)
    peaks = []
    for offset in range(-3, 4):
        column = contrast[:, 4 + offset:7 + offset].max(axis=1)
        i = 5 + offset
        background = max(profile[:i-1].mean(), profile[i+2:].mean())
        if (column >= 24).mean() >= .8 and profile[i] - background > 10:
            peaks.append((profile[i], -abs(offset), offset))
    step = transform[:, 1:] @ normal
    shift = max(peaks)[2] if peaks else 0
    return _WallSample(bool(peaks), supported, shift * step, np.linalg.norm(step))


def _reference_sections(parent, references, windows):
    # Reject partial coverage and competing proposals instead of choosing a subset.
    indices = sorted(i for i in references.query(parent)
                     if parent.relate_pattern(references.geometries[i], 'T********'))
    if len(indices) != 2:
        return (), 'shape'
    parts = [shapely.get_parts(references.geometries[i]) for i in indices]
    if any(len(group) != 1 or group[0].interiors or len(group[0].simplify(0).exterior.coords) < 5 for group in parts):
        return (), 'shape'
    left, right = (group[0] for group in parts)
    if left.relate_pattern(right, 'T********') or not parent.equals(left.union(right)):
        return (), 'shape'
    shared = left.boundary.intersection(right.boundary)
    if shared.geom_type not in ('LineString', 'MultiLineString'):
        return (), 'shape'
    wall = shapely.line_merge(shared)
    if wall.geom_type != 'LineString' or wall.is_empty:
        return (), 'shape'
    endpoints = np.asarray(wall.normalize().coords)[[0, -1]]
    if not wall.equals(shapely.LineString(endpoints)):
        return (), 'shape'
    a, b = (_wall_sample(window, endpoints, (left, right)) for window in windows)
    if a is None or b is None:
        return (), 'sampling'
    if not a.seam and not b.seam:
        return (), 'no_seam'
    if not (a.seam and b.seam) or np.linalg.norm(a.shift - b.shift) > max(a.resolution, b.resolution):
        return (), 'unstable'
    if not (a.supported and b.supported):
        return (), 'missing_support'
    return [shapely.MultiPolygon([part]) for part in (left, right)], None


def building_roof_sections(input_gdf, rgb_a, instances_a, semantic_a, rgb_b, instances_b, semantic_b,
                           reference_parts=None):
    references = None
    if reference_parts is None:
        geometry = _polygons(input_gdf)
    else:
        geometry, parts = _layers([input_gdf, reference_parts])
        references = shapely.STRtree(parts.array)
    if 'roof_reason' in input_gdf or geometry.name in ('roof_row', 'roof_part'):
        raise FusionInputError('schema')
    windows = (_window(rgb_a, instances_a, semantic_a, geometry.crs),
               _window(rgb_b, instances_b, semantic_b, geometry.crs))
    if windows[0][0].GetGeoTransform()[::3] == windows[1][0].GetGeoTransform()[::3]:
        raise FusionInputError('repeat')

    rows, parts, polygons, skipped = [], [], [], {}
    for row, shape in enumerate(geometry.array):
        sections, reason = (_propose(shape, windows) if references is None
                            else _reference_sections(shape, references, windows))
        if reason:
            skipped[row] = reason
        for part, polygon in enumerate(sections):
            rows.append(row)
            parts.append(part)
            polygons.append(polygon)
    candidates = gpd.GeoDataFrame({'roof_row': np.asarray(rows, dtype=np.int64),
                                   'roof_part': np.asarray(parts, dtype=np.int64),
                                   geometry.name: polygons}, geometry=geometry.name, crs=geometry.crs)
    review = input_gdf.iloc[list(skipped)].assign(roof_reason=np.asarray(list(skipped.values()), dtype=object))
    return {'candidates': candidates, 'review': review}


_INPUTS = {'input_gdf': '待核建筑面'}
for suffix, title in [('a', '窗口 A'), ('b', '窗口 B')]:
    _INPUTS.update({'rgb_' + suffix: title + ' 的 RGB 航片', 'instances_' + suffix: title + ' 的实例编号栅格',
                    'semantic_' + suffix: title + ' 的建筑前景栅格'})


METADATA = OperatorMetadata(
    name='building_roof_sections', type=OperatorType.SPATIAL, category=OperatorCategory.VECTOR_PREPARATION,
    description='屋顶分段候选', brief_description='对照两组错位航片与模型掩膜，为粘连建筑提取待核子面。',
    overview='在长矩形屋顶上寻找分界，或核对两个参考面之间的直线共墙。仅生成候选，不能直接认定分栋。',
    execution_modes=['workflow'], effects=['read'], attributes={'resource_groups': ['raster']},
    params=[OperatorParam(name=name, type='input', data_type='GeoDataFrame' if name == 'input_gdf' else 'raster',
                          description=label) for name, label in _INPUTS.items()] + [
        OperatorParam(name='reference_parts', type='input', data_type='GeoDataFrame', required=False,
                      description='可选参考子面。提供时仅核对完整拼合原面的两个相邻子面，按参考行序输出候选。')],
    output_ports=[
        OutputPort(name='candidates', type='geodataframe', description='待影像复核的候选子面'),
        OutputPort(name='review', type='geodataframe', description='未生成候选的原建筑及原因', is_default=False),
    ],
    notes=['统一使用相同投影。每组航片与掩膜须同网格，两组窗口须错位。候选不能充当独立分栋证据。'],
    use_cases=['从疑似粘连的长矩形建筑中提取屋顶分段候选'],
    workflow_example={'id': 'sections', 'operator': 'building_roof_sections', 'depends_on': list(_INPUTS),
                      'params': {name: {'$ref': name} for name in _INPUTS}},
)
OPERATORS = dict([register_operator(METADATA, building_roof_sections)])
