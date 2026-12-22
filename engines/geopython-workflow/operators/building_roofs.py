"""Fit roofs in a shared metric DSM/DTM grid. Preserve one record per source feature."""

import json

import numpy as np
import shapely as sh
from osgeo import gdal

from .base import (
    OperatorCategory,
    OperatorMetadata,
    OperatorParam,
    OperatorType,
    OutputPort,
    register_operator,
)
from .building_fusion import FusionInputError, _polygons
from .raster_compute import _blocks, _crs, _open, _require_same_grid


def _grid_pair(crs, dsm, dtm):
    try:
        surface, terrain = _open(dsm), _open(dtm)
        _require_same_grid(surface, terrain)
        code = crs.to_epsg()
        if (
            not code
            or not (32601 <= code <= 32660 or 32701 <= code <= 32760)
            or not _crs(surface.GetProjection()).IsSame(_crs(crs.to_wkt()))
        ):
            raise ValueError
        for ds in (surface, terrain):
            band = ds.GetRasterBand(1)
            if (
                ds.RasterCount != 1
                or band.GetUnitType().lower() not in ('', 'm', 'metre', 'meter')
                or band.GetScale() not in (None, 1)
                or band.GetOffset() not in (None, 0)
                or gdal.DataTypeIsComplex(band.DataType)
            ):
                raise ValueError
        _, dx, rx, _, ry, dy = surface.GetGeoTransform()
        if (
            rx
            or ry
            or not 0.25 <= dx <= 1
            or dy != -dx
            or surface.GetDescription() == terrain.GetDescription()
        ):
            raise ValueError
    except (ValueError, RuntimeError) as exc:
        raise FusionInputError('elevation_grid') from exc
    return surface, terrain


def _sample_window(pair, bounds):
    ds = pair[0]
    x0, step, _, y0, _, _ = ds.GetGeoTransform()
    left, bottom, right, top = bounds
    x, y = int(np.floor((left - x0) / step)), int(np.floor((y0 - top) / step))
    end_x, end_y = int(np.ceil((right - x0) / step)), int(np.ceil((y0 - bottom) / step))
    w, h = end_x - x, end_y - y
    if min(x, y) < 0 or end_x > ds.RasterXSize or end_y > ds.RasterYSize or w * h > 65536:
        return None
    rows, cols = np.indices((h, w))
    east, north = x0 + (x + cols + 0.5) * step, y0 - (y + rows + 0.5) * step
    valid = np.ones((h, w), dtype=bool)
    bands = []
    for grid in pair:
        values = np.empty_like(east)
        for i, j, arrays, masks in _blocks(grid, [1], window=(x, y, w, h)):
            ny, nx = arrays[0].shape
            region = np.s_[j - y : j - y + ny, i - x : i - x + nx]
            valid[region] &= masks[0]
            values[region] = arrays[0]
        bands.append(values)
    return east, north, valid, bands, step


def _samples(pair, polygon):
    if polygon.geom_type != 'Polygon' or polygon.interiors or len(polygon.exterior.coords) > 257:
        return None
    inner = polygon.buffer(-0.8)
    if inner.is_empty:
        return None
    window = _sample_window(pair, inner.bounds)
    if window is None:
        return None
    east, north, valid, bands, step = window
    inside = sh.contains_xy(inner, east, north)
    valid &= inside
    if valid.sum() < 100 or valid.sum() < 0.95 * inside.sum():
        return None
    surface, terrain = (band[valid] for band in bands)
    ground = float(np.median(terrain))
    if (
        np.max(np.abs(surface)) > 20000
        or abs(ground) > 20000
        or np.ptp(surface) > 1200
        or not 4 <= np.median(surface) - ground <= 1000
    ):
        return None
    return np.column_stack((east[valid], north[valid])), surface, ground, step


def _axes(polygon):
    box = polygon.minimum_rotated_rectangle
    vectors = np.diff(sh.get_coordinates(box), axis=0)
    lengths = np.linalg.norm(vectors, axis=1)
    axis = vectors[lengths.argmax()] / lengths.max()
    return (
        np.array([axis, [-axis[1], axis[0]]]),
        np.array(box.centroid.coords[0]),
        lengths.max(),
        lengths.min(),
    )


def _design(t, kind, b):
    u, v = t.T
    if kind == 'twin':
        left, right = np.minimum(v - b, 0), np.maximum(v - b, 0)
        return np.c_[np.ones(len(u)), u, left, left * left, right, right * right]
    plane = np.c_[np.ones(len(u)), u, v]
    if kind == 'plane':
        return plane
    return np.c_[plane, v * v if kind == 'arch' else abs(v - b)]


def _peaks(kind, b, q):
    if kind == 'arch' and q[3] < 0:
        return [-q[2] / (2 * q[3])]
    if kind == 'gable' and q[3] < -abs(q[2]):
        return [b]
    if kind == 'twin' and max(q[3], q[5]) < 0:
        return [b - q[2] / (2 * q[3]), b - q[4] / (2 * q[5])]
    return []


def _fit(t, z, width, kinds):
    candidates = []
    for kind in kinds:
        best = None
        for b in np.linspace(-0.18, 0.18, 13) * width if kind in ('twin', 'gable') else [0.0]:
            matrix = _design(t, kind, b)
            q = np.linalg.lstsq(matrix, z, rcond=None)[0]
            # Huber weighting limits the influence of vegetation and isolated returns.
            for _ in range(6):
                w = np.sqrt(np.minimum(1, 0.18 / np.maximum(0.001, abs(z - np.einsum('ij,j->i', matrix, q)))))
                q = np.linalg.lstsq(matrix * w[:, None], z * w, rcond=None)[0]
            loss = np.minimum(1, abs(z - np.einsum('ij,j->i', matrix, q))).mean()
            if best is None or loss < best[0]:
                best = loss, kind, b, q
        # A two-piece quadratic also approximates a single arch. It must have
        # two distinct crests before competing against the simpler profiles.
        if kind == 'twin' and len(kinds) > 1:
            _, _, b, q = best
            peaks = _peaks(kind, b, q)
            if len(peaks) != 2 or not peaks[0] < b - 0.12 * width < b + 0.12 * width < peaks[1]:
                continue
        candidates.append(best)
    return min(candidates, key=lambda model: model[0])


def _profile(polygon, xy, z, ground, step):
    axes, center, length, width = _axes(polygon)
    t = np.einsum('ij,kj->ik', xy - center, axes)
    fold = np.clip(((t[:, 0] / length + 0.5) * 5).astype(int), 0, 4)
    if (
        len(polygon.exterior.coords) != 5
        or polygon.area < 0.98 * length * width
        or width < 5
        or len(z) < 170
        or min(np.bincount(fold, minlength=5)) < 10
    ):
        return 'profile_extent'
    if _fit(t, z, width, ['plane'])[0] < 0.14:
        return 'plane'
    kinds = ('gable', 'arch', 'twin')
    _, kind, b, q = _fit(t, z, width, kinds)
    peaks = _peaks(kind, b, q)
    if (
        not peaks
        or max(map(abs, peaks)) >= 0.34 * width
        or abs(q[1]) > 0.07
        or (kind == 'twin' and not peaks[0] < b - 0.12 * width < b + 0.12 * width < peaks[1])
        or (abs(np.einsum('ij,j->i', _design(t, kind, b), q) - z) < 0.35).mean() < 0.8
    ):
        return 'profile_shape'

    def height(v):
        return (np.einsum('ij,j->i', _design(np.array([[0, v]]), kind, b), q))[0]

    drops = [height(peaks[0]) - height(-width / 2 + 0.8), height(peaks[-1]) - height(width / 2 - 0.8)]
    if kind == 'twin':
        drops.extend(height(v) - height(b) for v in peaks)
    if min(drops) < 0.18 or max(drops) > 4:
        return 'profile_shape'
    errors, baseline, matches = 0.0, 0.0, 0
    for i in range(5):
        train = fold != i
        _, selected, offset, coef = _fit(t[train], z[train], width, kinds)
        matches += int(selected == kind)
        if selected != kind:
            _, _, pivot, params = _fit(t[train], z[train], width, [kind])
        else:
            pivot, params = offset, coef
        check = _peaks(kind, pivot, params)
        if len(check) != len(peaks) or max(abs(np.subtract(check, peaks))) > 0.5:
            return 'profile_unstable'
        flat = _fit(t[train], z[train], width, ['plane'])[3]
        test = t[~train]
        error = abs(np.einsum('ij,j->i', _design(test, selected, offset), coef) - z[~train]).sum()
        reference = abs(np.einsum('ij,j->i', _design(test, 'plane', 0), flat) - z[~train]).sum()
        if error >= reference:
            return 'profile_unstable'
        errors += error
        baseline += reference
    if matches < 4 or baseline - errors < 0.12 * len(z) or errors > 0.32 * len(z):
        return 'profile_unstable'
    # Transfer sampled sections, not executable formulas or unbounded coefficients.
    knots = sorted([-width / 2, *peaks, width / 2] + ([b] if kind == 'twin' else []))
    if width > 100:
        return 'profile_extent'
    sections = []
    for lo, hi in zip(knots, knots[1:]):
        count = 1 if kind == 'gable' else int(np.ceil((hi - lo) / 0.42))
        for v in np.linspace(lo, hi, count + 1)[:-1]:
            sections.append([v / width + 0.5, height(v) - ground])
    sections.append([1.0, height(width / 2) - ground])
    if min(h for _, h in sections) - abs(q[1]) * length / 2 < 1:
        return 'profile_shape'
    return (
        kind,
        dict(axis=axes[0].tolist(), slope=q[1], sections=sections),
        baseline / len(z),
        errors / len(z),
    )


def _peaks_z(z):
    # Bin relative to the local minimum, including peaks at either end.
    lo = np.floor(z.min()) - 1
    hist, edges = np.histogram(z, bins=np.arange(lo, z.max() + 1.1, 0.1))
    weights = np.exp(-0.5 * (np.arange(-8, 9) / 2) ** 2)
    mass = np.convolve(hist, weights / weights.sum(), mode='same')
    ids = np.where((mass[1:-1] > mass[:-2]) & (mass[1:-1] >= mass[2:]))[0] + 1
    peaks = []
    for i in ids[np.argsort(-mass[ids])]:
        level = edges[i] + 0.05
        if all(abs(level - v) > 0.95 for v, _ in peaks):
            peaks.append((level, (abs(z - level) < 0.4).mean()))
    return sorted(peaks, key=lambda p: -p[1])


def _groups(xy):
    points = sh.points(xy)
    tree = sh.STRtree(points)
    remaining = set(range(len(points)))
    while remaining:
        group = [remaining.pop()]
        for i in group:
            for j in tree.query(points[i], predicate='dwithin', distance=1.3):
                if j in remaining:
                    remaining.remove(j)
                    group.append(j)
        if len(group) >= 35:
            yield group


def _detect(polygon, xy, z, ground, step, ratio):
    peaks = _peaks_z(z)
    if not peaks or peaks[0][1] < 0.4 or peaks[0][0] - ground < 4:
        return None, []
    main = float(np.median(z[abs(z - peaks[0][0]) < 0.35]))
    if (z < main - 8).mean() > 0.22:
        return None, []
    axes, center, _, _ = _axes(polygon)
    parts = []
    for level, support in peaks[1:]:
        if not (1.5 <= abs(level - main) <= 7.5 and level - ground >= 4 and support > 0.035):
            continue
        ids = np.flatnonzero(abs(z - level) < 0.47)
        for group in _groups(xy[ids]):
            idx = ids[group]
            h = float(np.median(z[idx]))
            lo, hi = np.percentile(np.einsum('ij,kj->ik', xy[idx] - center, axes), [1, 99], axis=0)
            if (hi - lo).min() < 1.9:
                continue
            p = sh.Polygon(
                np.einsum(
                    'ij,jk->ik', sh.get_coordinates(sh.box(*(lo - step * 0.44), *(hi + step * 0.44))), axes
                )
                + center
            )
            if not polygon.buffer(-0.18).contains(p) or p.area > polygon.area * 0.42:
                continue
            inside = sh.contains_xy(p, *xy.T)
            if (
                not inside.any()
                or (abs(z[inside] - h) < 0.47).mean() < 0.72
                or len(group) * step**2 / ratio / p.area < 0.62
                or any(a.distance(p) < 0.12 for a, _ in parts)
            ):
                continue
            parts.append((p, h))
    return main, parts


def _levels(polygon, xy, z, ground, step):
    main, parts = _detect(polygon, xy, z, ground, step, 1)
    if main is None or abs(main - np.median(z)) > 1.6:
        return 'main_uncertain'
    if not parts or len(parts) > 12:
        return 'no_stable_levels'
    fold = ((xy[:, 0] // 2 + 2 * (xy[:, 1] // 2)) % 5).astype(int)
    errors, baseline = 0.0, 0.0
    for i in range(5):
        train = fold != i
        if min(train.sum(), (~train).sum()) < 10:
            return 'levels_sparse'
        base, candidates = _detect(polygon, xy[train], z[train], ground, step, train.mean())
        if base is None or len(parts) != len(candidates):
            return 'levels_unstable'
        predicted = np.full((~train).sum(), base)
        for p, h in parts:
            matches = [
                (a, v)
                for a, v in candidates
                if abs(v - h) < 0.35 and p.intersection(a).area >= 0.67 * p.union(a).area
            ]
            if len(matches) != 1:
                return 'levels_unstable'
            match, value = matches[0]
            predicted[sh.contains_xy(match, *xy[~train].T)] = value
        error = abs(predicted - z[~train]).sum()
        ref = abs(base - z[~train]).sum()
        if error >= ref:
            return 'levels_unstable'
        errors += error
        baseline += ref
    if errors >= 1.25 * len(z) or baseline - errors <= 0.12 * len(z):
        return 'levels_unstable'
    return (
        'levels',
        dict(main=main - ground, parts=[[h - ground, sh.get_coordinates(p)[:-1].tolist()] for p, h in parts]),
        baseline / len(z),
        errors / len(z),
    )


_FIELDS = (
    'roof_row',
    'roof_kind',
    'roof_spec',
    'roof_reason',
    'roof_points',
    'roof_base_mae',
    'roof_fit_mae',
)
_CURVES = ('gable', 'arch', 'twin')


def _run(input_gdf, dsm, dtm, fit):
    geometry = _polygons(input_gdf)
    existing = set(_FIELDS).intersection(input_gdf)
    if existing and (
        fit is not _levels
        or len(existing) != len(_FIELDS)
        or geometry.name in existing
        or input_gdf.roof_row.isna().any()
        or list(input_gdf.roof_row) != list(range(len(geometry)))
        or not input_gdf.roof_kind.isin([*_CURVES, 'keep']).all()
    ):
        raise FusionInputError('schema')
    pair = _grid_pair(geometry.crs, dsm, dtm)
    rows = []
    for i, polygon in enumerate(geometry.array):
        if existing and input_gdf.roof_kind.iloc[i] in _CURVES:
            rows.append(tuple(input_gdf[name].iloc[i] for name in _FIELDS))
            continue
        if polygon.geom_type == "MultiPolygon" and len(polygon.geoms) == 1:
            polygon = polygon.geoms[0]
        sample = _samples(pair, polygon)
        result = 'coverage' if sample is None else fit(polygon, *sample)
        count = 0 if sample is None else len(sample[1])
        if isinstance(result, str):
            rows.append((i, 'keep', '', result, count, None, None))
        else:
            kind, data, base, error = result
            data.update(epsg=geometry.crs.to_epsg(), ground=sample[2])
            rows.append(
                (
                    i,
                    kind,
                    'v1:' + json.dumps(data, allow_nan=False, separators=(',', ':')),
                    '',
                    count,
                    base,
                    error,
                )
            )
    output = input_gdf.assign(**{key: [row[j] for row in rows] for j, key in enumerate(_FIELDS)})
    return {'result': output, 'review': output.loc[output.roof_kind == 'keep'].copy()}


def building_roof_profile(input_gdf, dsm, dtm):
    return _run(input_gdf, dsm, dtm, _profile)


def building_roof_levels(input_gdf, dsm, dtm):
    return _run(input_gdf, dsm, dtm, _levels)


def _register(
    func, title, overview, *,
    result='原序建筑及屋面参数，未通过者保留原模型',
    review='保留原模型的建筑与复核原因',
):
    inputs = {'input_gdf': '同一 UTM 分区内的建筑面', 'dsm': '地表高程（米）', 'dtm': '同基准地面高程（米）'}
    meta = OperatorMetadata(
        name=func.__name__,
        type=OperatorType.SPATIAL,
        category=OperatorCategory.VECTOR_PREPARATION,
        description=title,
        brief_description=overview,
        overview=overview,
        execution_modes=['workflow'],
        effects=['read'],
        attributes={'resource_groups': ['raster']},
        params=[
            OperatorParam(
                name=k,
                type='input',
                data_type='GeoDataFrame' if k == 'input_gdf' else 'raster',
                description=v,
            )
            for k, v in inputs.items()
        ],
        output_ports=[
            OutputPort(
                name='result', type='geodataframe', description=result
            ),
            OutputPort(
                name='review', type='geodataframe', description=review, is_default=False
            ),
        ],
        notes=['同网格、北向、单波段正方形像元，分辨率 0.25 至 1 米。使用前核实垂直基准和单位。'],
        use_cases=['对比五折留出误差，筛选可重建的屋面'],
        workflow_example={
            'id': 'roofs',
            'operator': func.__name__,
            'depends_on': list(inputs),
            'params': {name: {'$ref': name} for name in inputs},
        },
    )
    return register_operator(meta, func)


OPERATORS = dict(
    [
        _register(
            building_roof_profile, '建筑屋面曲线拟合', '按地表与地面高程识别矩形建筑的双坡、单拱和双拱屋面。'
        ),
        _register(
            building_roof_levels, '建筑屋面高程分层', '识别稳定的低平台和突出部，保留上游已通过的曲面。'
        ),
    ]
)
