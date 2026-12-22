"""Refine unresolved building outlines before zonal heights are computed."""

from functools import lru_cache

import numpy as np
import shapely as sh

from .building_fusion import FusionInputError, _polygons
from .building_roofs import (
    _FIELDS,
    _axes,
    _grid_pair,
    _levels,
    _profile,
    _register,
    _sample_window,
    _samples,
)


def _cuts(index, support, span, step):
    # Normalize projections by the number of observations left in each fold.
    ratio = np.bincount(index, weights=support) / np.maximum(np.bincount(index), 1)
    changes = abs(np.diff(ratio * span))
    cuts = [0, len(ratio)]
    for i in np.argsort(-changes):
        if len(cuts) >= 9 or changes[i] * step < 1.5:
            break
        if min(abs(i + 1 - other) for other in cuts) * step >= 2:
            cuts.append(int(i + 1))
    return sorted(cuts)


def _partition(ix, iy, support, step):
    # Integral image of signed votes. Penalize each split by 2.5 square metres.
    nx, ny = ix.max() + 1, iy.max() + 1
    if nx * ny > 262144:
        return None
    votes = np.zeros((nx, ny))
    np.add.at(votes, (ix, iy), np.where(support, 1, -1))
    grid = np.pad(votes.cumsum(0).cumsum(1), ((1, 0), (1, 0)))
    xs, ys = _cuts(ix, support, ny, step), _cuts(iy, support, nx, step)

    @lru_cache(None)
    def best(a, b, c, e):
        count = grid[c, e] - grid[a, e] - grid[c, b] + grid[a, b]
        score, boxes = (count, [(a, b, c, e)]) if count > 0 else (0, [])
        for u in xs:
            if a < u < c:
                left, right = best(a, b, u, e), best(u, b, c, e)
                gain = left[0] + right[0] - 2.5 / step**2
                if gain > score:
                    score, boxes = gain, left[1] + right[1]
        for u in ys:
            if b < u < e:
                bottom, top = best(a, b, c, u), best(a, u, c, e)
                gain = bottom[0] + top[0] - 2.5 / step**2
                if gain > score:
                    score, boxes = gain, bottom[1] + top[1]
        return score, boxes

    _, boxes = best(0, 0, nx, ny)
    best.cache_clear()
    if not boxes:
        return None
    union = sh.union_all([sh.box(*box) for box in boxes]).simplify(0.001)
    return max(sh.get_parts(union), key=lambda part: part.area)


def _iou(a, b):
    return a.intersection(b).area / a.union(b).area


def _validate(original, candidate, xy, z, fit):
    scores = []
    for shift in (0, 1):
        folds = (((xy[:, 0] + shift) // 2 + 2 * ((xy[:, 1] + shift) // 2)) % 5).astype(int)
        totals = np.zeros((2, 2))
        for fold in range(5):
            test = folds == fold
            fitted, base = fit(~test)
            if fitted is None or _iou(candidate, fitted) < 0.85:
                return None
            support = (z[test] > base - 2) & (z[test] < base + 8)
            counts = []
            for polygon in (original, fitted):
                mask = sh.contains_xy(polygon, *xy[test].T)
                counts.append(((mask & support).sum(), (mask | support).sum()))
            (a, b), (c, e) = counts
            if not b or not e or a * e >= c * b:
                return None
            totals += counts
        old, new = totals[:, 0] / totals[:, 1]
        scores.append((old, new))
    return min(scores, key=lambda pair: pair[1] - pair[0]), min(s[1] for s in scores)


def _propose(pair, original):
    polygon = sh.get_geometry(original, 0) if sh.get_num_geometries(original) == 1 else original
    sample = _samples(pair, polygon)
    if sample is None:
        return 'coverage', None, None
    _, surface, ground, step = sample
    base = np.median(surface)
    if base - ground < 10 or (abs(surface - base) < 0.6).mean() < 0.45:
        return 'support', None, None
    window = _sample_window(pair, polygon.buffer(3).bounds)
    if window is None:
        return 'coverage', None, None
    east, north, valid, bands, _ = window
    if not valid.all() or any(np.max(abs(values)) > 20000 for values in bands):
        return 'coverage', None, None
    xy = np.column_stack((east.ravel(), north.ravel()))
    z = bands[0].ravel()
    axes, center, _, _ = _axes(polygon)
    cells = np.floor(np.einsum('ij,kj->ik', xy - center, axes) / step).astype(int)
    inner = sh.contains_xy(polygon.buffer(-0.8), *xy.T)

    def fit(train):
        # Keep the original coordinate frame, but estimate the reference height
        # and occupied cells from this fold's training points alone.
        inside = inner[train]
        if not inside.any():
            return None, None
        values, grid_cells = z[train], cells[train]
        level = np.median(values[inside])
        support = (values > level - 2) & (values < level + 8)
        start = grid_cells.min(axis=0)
        shape = _partition(*(grid_cells - start).T, support, step)
        if shape is None or shape.interiors:
            return None, None
        outline = sh.transform(shape, lambda uv: np.einsum('ij,jk->ik', (uv + start) * step, axes) + center)
        return outline, level

    candidate, _ = fit(slice(None))
    if candidate is None or not candidate.is_valid or _iou(polygon, candidate) < 0.70:
        return 'shape', None, None
    validation = _validate(polygon, candidate, xy, z, fit)
    if validation is None:
        return 'unstable', None, None
    scores, minimum = validation
    if minimum < 0.80 or scores[1] - scores[0] < 0.05:
        return 'gain', None, scores
    if not isinstance(_profile(polygon, *sample), str) or not isinstance(_levels(polygon, *sample), str):
        return 'existing', None, scores
    adjusted = _samples(pair, candidate)
    if adjusted is None or isinstance(_levels(candidate, *adjusted), str):
        return 'levels', None, scores
    if original.geom_type == 'MultiPolygon':
        candidate = sh.MultiPolygon([candidate])
    return 'adjusted', candidate, scores


def building_elevation_align(input_gdf, dsm, dtm):
    geometry = _polygons(input_gdf)
    if set(_FIELDS).intersection(input_gdf) or any(str(k).startswith('align_') for k in input_gdf):
        raise FusionInputError('schema')
    pair = _grid_pair(geometry.crs, dsm, dtm)
    rows = [_propose(pair, polygon) for polygon in geometry.array]
    originals = sh.STRtree(geometry.array)
    candidates = sh.STRtree([candidate for _, candidate, _ in rows])
    output = geometry.copy()
    reasons = []
    for i, (reason, candidate, _) in enumerate(rows):
        if candidate is not None:
            # Reject both sides of a conflict, independent of row ordering.
            if any(
                j != i
                for tree in (originals, candidates)
                for j in tree.query(candidate, predicate='intersects')
            ):
                reason = 'neighbor'
            else:
                output.iloc[i] = candidate
        reasons.append(reason)
    review = input_gdf.assign(
        align_row=range(len(rows)),
        align_reason=reasons,
        align_before=[score[0] if score else None for _, _, score in rows],
        align_after=[score[1] if score else None for _, _, score in rows],
    )
    return {'result': review.set_geometry(output), 'review': review}


OPERATORS = dict(
    [
        _register(
            building_elevation_align,
            '建筑轮廓高程校正',
            '估高前用 DSM 和 DTM 校正可稳定分层的建筑轮廓，逐行保留原面供复核。',
            result='原序建筑面，未通过者保留原轮廓',
            review='全部原轮廓、校正判定与留出交并比',
        )
    ]
)
