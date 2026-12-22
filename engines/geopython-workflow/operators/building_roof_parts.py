"""Review paired roof masses without asserting separate building identities."""

import json

import numpy as np
import shapely as sh

from .building_elevation_align import _iou
from .building_fusion import FusionInputError, _polygons
from .building_roofs import _CURVES, _FIELDS, _axes, _grid_pair, _register, _sample_window


def _screen(mask, surface, ground, height, step, area):
    # Work in integer pixel space: rounding projected cell edges can break connectivity.
    def groups(fraction, minimum):
        y, x = np.nonzero(mask & (surface > ground + height * fraction))
        cells = sh.box(x, y, x + 1, y + 1)
        return [p for p in sh.get_parts(sh.coverage_union_all(cells)) if p.area * step**2 >= minimum]

    unequal = False
    previous = []
    for fraction in (0.82, 0.86, 0.90):
        parts = groups(fraction, max(60, 0.10 * area))
        if len(parts) != 2:
            return 'no_pair'
        a, b = parts
        ratio = min(a.area, b.area) / max(a.area, b.area)
        unequal |= ratio < 0.55
        if ratio < 0.25:
            return 'unbalanced'
        if previous and any(max(_iou(q, p) for p in previous) < 0.72 for q in parts):
            return 'unstable'
        previous = parts

    lower = groups(0.56, 0.10 * area)
    if len(lower) == 1 and all(lower[0].covers(q) for q in parts):
        return 'unequal' if unequal else 'tiers'
    if unequal:
        return 'unbalanced'
    if len(lower) == 2 and all(sum(p.covers(q) for q in parts) == 1 for p in lower):
        return 'wings'
    return 'ambiguous'


def _strips(costs, penalty):
    """Partition columns with an integral image. Each strip can carry one level or a step up."""
    nx, ny, count = costs.shape
    sums = np.pad(costs.cumsum(0).cumsum(1), ((1, 0), (1, 0), (0, 0)))
    best = [(np.inf, []) for _ in range(nx + 1)]
    best[0] = (0.0, [])
    # At 50 cm per cell, require a 2 m width and a 2.5 m depth.
    for end in range(4, nx + 1):
        start = np.arange(end - 3)
        prefix = sums[end] - sums[start]
        ground = prefix[:, :, 0]
        delta = prefix - ground[:, :, None]
        prior = np.array([best[j][0] for j in start]) + ground[:, -1]
        values = np.full((len(start), ny + 1, count), np.inf)
        values[:, :, 0] = prior[:, None]
        left = -delta
        if count == 4:
            # An upper surface may start exactly where the main surface ends.
            main = delta[:, :, 2]
            step = main[:, 5:] - np.maximum.accumulate(main, axis=1)[:, :-5] + 28
            left[:, 5:, 3] += np.minimum(step, 0)
        values[:, 5:, 1:] = (
            prior[:, None, None]
            + delta[:, 5:, 1:]
            + np.minimum.accumulate(left[:, :, 1:], axis=1)[:, :-5]
            + penalty
        )
        j, r, k = np.unravel_index(values.argmin(), values.shape)
        spans = []
        if k:
            u = left[j, : r - 4, k].argmin()
            spans.append((j, end, u, r, k))
            if k == 3 and left[j, u, 3] < -delta[j, u, 3]:
                spans.append((j, end, left[j, : u - 4, 2].argmin(), u, 2))
        best[end] = (float(values[j, r, k]), best[j][1] + spans)
    return best[nx][1]


def _fit(poly, axes, center, xy, surface, terrain, step, mode):
    # The metric fitting grid is independent of the original raster resolution.
    uv = np.einsum("ij,kj->ik", xy - center, axes)
    corners = np.einsum("ij,kj->ik", sh.get_coordinates(poly) - center, axes)
    ground = float(np.median(terrain))
    level = np.percentile(surface, 65)
    split = mode == 'wings'
    if split:
        top = surface[surface > ground + 0.65 * (level - ground)]
        if not len(top):
            return None
        heights = np.array([ground, np.median(top)])
        uv = uv[:, ::-1]
        lo = np.floor(corners.min(0)[::-1] * 2) / 2
        hi = np.ceil(corners.max(0)[::-1] * 2) / 2
    else:
        main = surface[abs(surface - level) < 1.4]
        if not len(main):
            return None
        level = np.median(main)
        lower = surface[(surface > ground + 0.54 * (level - ground)) & (surface < level - 4)]
        upper = surface[surface > level + 2.3]
        if min(len(lower), len(upper)) <= 0.05 * len(surface):
            return None
        heights = np.array([ground, np.median(lower), level, np.median(upper)])
        lo, hi = np.floor(uv.min(0)), np.ceil(uv.max(0))
    if not 0 < heights[1] - ground <= heights[-1] - ground <= 1100:
        return None
    nx, ny = np.rint((hi - lo) * 2).astype(int)
    if min(nx, ny) < 5 or max(nx, ny) > 200:
        return None
    ix, iy = np.minimum(np.floor((uv - lo) * 2).astype(int), [nx - 1, ny - 1]).T
    costs = np.zeros((nx, ny, len(heights)))
    # Cap residuals to keep local low returns from punching holes in a roof.
    np.add.at(costs, (ix, iy), np.minimum(abs(surface[:, None] - heights), 10) * step**2)
    y = lo[1] + (np.arange(ny) + 0.5) / 2
    regions = []
    if split:
        for sign in (-1, 1):
            scores = costs.copy()
            scores[:, y * sign < 0, 1] = scores[:, y * sign < 0, 0] + 2.5
            boxes = [
                sh.box(lo[1] + u / 2, lo[0] + j / 2, lo[1] + r / 2, lo[0] + end / 2)
                for j, end, u, r, _ in _strips(scores, 28.75)
            ]
            if not boxes:
                return None
            wing = sh.union_all(boxes).intersection(sh.box(*corners.min(0), *corners.max(0))).simplify(0.01)
            regions.append((1, wing))
    else:
        x = lo[0] + (np.arange(nx) + 0.5) / 2
        inside = sh.contains_xy(
            sh.transform(poly, lambda points: np.einsum("ij,kj->ik", points - center, axes)), x[:, None], y
        )
        costs[~inside, 1:] += 2
        zones = {}
        for j, end, u, r, k in _strips(costs, 48):
            q = sh.box(lo[0] + j / 2, lo[1] + u / 2, lo[0] + end / 2, lo[1] + r / 2)
            zones.setdefault(k, []).append(q)
        if set(zones) != {1, 2, 3}:
            return None
        merged = [(k, sh.union_all(v)) for k, v in zones.items()]
        # Node all shared boundaries before rotating back to UTM.
        edges = sh.union_all([q.boundary for _, q in merged])
        for face in sh.get_parts(sh.polygonize(sh.get_parts(edges))):
            for k, q in merged:
                if q.covers(face.representative_point()):
                    regions.append((k, face))
                    break
    if not 2 <= len(regions) <= 12 or any(
        q.geom_type != 'Polygon' or q.interiors or q.area <= 1 for _, q in regions
    ):
        return None
    if sum(len(q.exterior.coords) for _, q in regions) > 256:
        return None
    surfaces = [
        (sh.transform(q, lambda points: np.einsum("ij,jk->ik", points, axes) + center), float(heights[k]))
        for k, q in regions
    ]
    outline = sh.union_all([q for q, _ in surfaces])
    high = sh.union_all([q for (k, _), (q, _) in zip(regions, surfaces) if split or k > 1])
    if (
        not outline.is_valid
        or sh.get_num_geometries(high) != 2
        or any(q.area < 60 for q in sh.get_parts(high))
        or not sh.get_geometry(high, 0).disjoint(sh.get_geometry(high, 1))
        or (split and (outline.geom_type != 'MultiPolygon' or surfaces[0][0].distance(surfaces[1][0]) < step))
        or (not split and (outline.geom_type != 'Polygon' or outline.interiors))
        or _iou(outline, poly) < 0.5
        or outline.difference(poly).area > 0.05 * outline.area
    ):
        return None
    return ground, surfaces, outline


def _supported_sliver(hole, window, base, height):
    # A narrow gap in a raster outline may cross a continuous raised roof.
    # Require direct returns inside it, independently of the fitted surfaces.
    if hole.area > 2 or _axes(hole)[-1] > 1:
        return False
    east, north, valid, (surface, terrain), _ = window
    inside = sh.contains_xy(hole, east, north)
    around = sh.contains_xy(hole.buffer(1), east, north) & ~inside
    if inside.sum() < 3 or around.sum() < 8 or not valid[inside | around].all():
        return False
    z = surface[inside]
    return (
        np.all(z - terrain[inside] >= 3)
        and np.all(z >= base + 0.82 * height)
        and np.all(abs(z - np.median(surface[around])) <= 1.5)
    )


def _tower_pair(surfaces, xy, surface, base, height):
    # A large podium can make outline IoU insensitive to a misplaced small tower.
    low = min(z for _, z in surfaces)
    high = sh.union_all([q for q, z in surfaces if z > low])
    groups = []
    for q in high.geoms:
        samples = surface[sh.contains_xy(q, *xy.T)]
        if len(samples) < 10 or np.mean(samples > base + 0.86 * height) < 0.8:
            return None
        groups.append((float(np.median(samples)), q))
    groups.sort(key=lambda item: item[0])
    if groups[1][0] - groups[0][0] < 4:
        return None
    return [q for _, q in groups]


def _metrics():
    return dict(
        parts_reason='coverage',
        parts_points=0,
        parts_support=None,
        parts_base_mae=None,
        parts_fit_mae=None,
        parts_iou=None,
        parts_gap_m=None,
    )


def _assess(pair, shape, kind):
    info = _metrics()
    poly = sh.get_geometry(shape, 0) if sh.get_num_geometries(shape) == 1 else shape
    if poly.geom_type != 'Polygon' or len(sh.get_coordinates(poly)) > 256:
        info['parts_reason'] = 'geometry'
        return info, None
    window = _sample_window(pair, poly.bounds)
    if window is None:
        return info, None
    east, north, valid, bands, step = window
    inside = sh.contains_xy(poly, east, north)
    mask = valid & inside
    count = int(mask.sum())
    info['parts_points'] = count
    if count < 100 or count < 0.95 * inside.sum():
        return info, None
    surface, terrain = [band[mask] for band in bands]
    if (
        not np.isfinite([surface, terrain]).all()
        or np.max(np.abs([surface, terrain])) > 20000
        or np.ptp(surface) > 1200
    ):
        return info, None
    base = np.median(terrain)
    height = np.percentile(surface, 65) - base
    info['parts_support'] = float(np.mean(surface - terrain >= 3))
    if kind != 'keep' or poly.area < 120 or height < 12:
        info['parts_reason'] = 'fitted' if kind != 'keep' else 'small' if poly.area < 120 else 'low'
        return info, None
    mode = _screen(mask, bands[0], base, height, step, poly.area)
    info['parts_reason'] = mode
    unequal = mode == 'unequal'
    if unequal:
        mode = 'tiers'
    if mode not in ('wings', 'tiers'):
        return info, None
    holes = [sh.Polygon(ring) for ring in poly.interiors]
    if mask.sum() != inside.sum() or any(
        not _supported_sliver(hole, window, base, height) if unequal else hole.area > 1
        for hole in holes
    ):
        info['parts_reason'] = 'incomplete'
        return info, None
    axes, _, length, _ = _axes(poly)
    if length > 96:
        info['parts_reason'] = 'span'
        return info, None
    if axes[0, 0] < 0:
        axes = -axes
    center = np.array(poly.centroid.coords[0])
    xy = np.column_stack([east[mask], north[mask]])

    def fit(rows):
        fitted = _fit(poly, axes, center, xy[rows], surface[rows], terrain[rows], step, mode)
        if unequal and fitted is not None:
            for hole in holes:
                if not any(q.covers(hole) for q, _ in fitted[1]):
                    return None
        return fitted

    final = fit(slice(None))
    info['parts_reason'] = 'unstable'
    if final is None:
        return info, None
    ground, surfaces, outline = final
    if unequal:
        towers = _tower_pair(surfaces, xy, surface, ground, height)
        if towers is None:
            return info, None
    errors = baseline = 0.0
    minimum = 1.0
    for shift in (0, 1):
        folds = (((xy[:, 0] + shift) // 2 + 2 * ((xy[:, 1] + shift) // 2)) % 5).astype(int)
        for j in range(5):
            test = folds == j
            if min(test.sum(), (~test).sum()) < 10:
                return info, None
            trial = fit(~test)
            if trial is None:
                return info, None
            minimum = min(minimum, _iou(trial[2], outline))
            if unequal:
                training = surface[~test]
                pair_height = np.percentile(training, 65) - trial[0]
                fitted = _tower_pair(trial[1], xy[~test], training, trial[0], pair_height)
                if fitted is None or any(_iou(a, b) < 0.9 for a, b in zip(towers, fitted)):
                    return info, None
            prediction = terrain[test].copy()
            for q, z in trial[1]:
                prediction[sh.intersects_xy(q, *xy[test].T)] = z
            error = abs(prediction - surface[test]).sum()
            reference = abs(np.median(surface[~test]) - surface[test]).sum()
            if minimum < 0.9 or error >= reference or (unequal and error > 0.8 * reference):
                return info, None
            errors += error
            baseline += reference
    info.update(
        parts_reason=mode,
        parts_base_mae=float(baseline / (2 * count)),
        parts_fit_mae=float(errors / (2 * count)),
        parts_iou=minimum,
    )
    if mode == 'wings':
        info['parts_gap_m'] = surfaces[0][0].distance(surfaces[1][0])
    spec = dict(
        ground=ground, surfaces=[[h - ground, sh.get_coordinates(q)[:-1].tolist()] for q, h in surfaces]
    )
    return info, (outline, spec)


def building_roof_parts(input_gdf, dsm, dtm):
    geometry = _polygons(input_gdf)
    if (
        not set(_FIELDS).issubset(input_gdf)
        or geometry.name in _FIELDS
        or any(str(k).startswith('parts_') for k in input_gdf)
        or input_gdf.roof_row.dtype.kind not in ('i', 'u')
        or input_gdf.roof_row.isna().any()
        or list(input_gdf.roof_row) != list(range(len(geometry)))
        or not input_gdf.roof_kind.isin([*_CURVES, 'levels', 'keep']).all()
    ):
        raise FusionInputError('schema')
    pair = _grid_pair(geometry.crs, dsm, dtm)
    rows = [_assess(pair, q, kind) for q, kind in zip(geometry.array, input_gdf.roof_kind)]
    trees = [sh.STRtree(geometry.array), sh.STRtree([item[0] if item else None for _, item in rows])]
    proposed = geometry.copy()
    fields = {name: input_gdf[name].tolist() for name in _FIELDS}
    for i, (info, item) in enumerate(rows):
        if item is None:
            continue
        outline, spec = item
        if any(j != i for tree in trees for j in tree.query(outline, predicate='intersects')):
            info['parts_reason'] = 'neighbor'
            continue
        proposed.iloc[i] = outline
        spec['epsg'] = geometry.crs.to_epsg()
        fields['roof_row'][i] = i
        fields['roof_kind'][i] = info['parts_reason']
        fields['roof_spec'][i] = 'v1:' + json.dumps(spec, allow_nan=False, separators=(',', ':'))
        fields['roof_reason'][i] = 'review_only'
        fields['roof_points'][i] = info['parts_points']
        fields['roof_base_mae'][i] = info['parts_base_mae']
        fields['roof_fit_mae'][i] = info['parts_fit_mae']
    result = input_gdf.assign(**{key: [info[key] for info, _ in rows] for key in _metrics()})
    return {'result': result, 'review': result.assign(**fields).set_geometry(proposed)}


OPERATORS = dict(
    [
        _register(
            building_roof_parts,
            '建筑分栋与连接面复核',
            '评估原轮廓支持度，识别疑似分栋和低层连接面，候选仅供复核。',
            result='全部原轮廓和屋面，附高程支持度与分块拟合质量',
            review='供复核建模的完整原序图层，替换稳定候选，保留其余体块',
        )
    ]
)
