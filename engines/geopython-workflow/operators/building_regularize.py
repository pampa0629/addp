"""Orthogonalize projected building footprints and retain uncertain originals for review."""
import geopandas as gpd
import numpy as np
import shapely

from .base import OperatorCategory, OperatorMetadata, OperatorParam, OperatorType, OutputPort, register_operator
from .geometric_operators import _finite_real_scalar, _prepare_projected_xy_source, _unary_frame_geometry


class BuildingInputError(ValueError):
    def __init__(self, code):
        self.code = code
        super().__init__(self.message('zh-cn'))

    def message(self, language):
        messages = {
            'source': ('需要有效、有限、非空的二维建筑面，且不能含 review_reason 列。',
                       'Supply valid nonempty finite XY polygons without a review_reason column.'),
            'crs': ('建筑轮廓规整需要投影坐标系。', 'Building regularization requires a projected CRS.'),
            'coverage': ('有效范围应为与建筑同投影的二维面。', 'Use XY coverage polygons in the building CRS.'),
            'adaptive': ('自适应规整开关须为布尔值。', 'Use a boolean for adaptive regularization.'),
            'options': ('请核对长度、面积、角度及面积变化率的数值范围。',
                        'Check length, area, angle and area change limits.'),
        }
        return messages[self.code][int(language == 'en')]


def _exterior(part, tolerance):
    return np.asarray(part.simplify(tolerance, preserve_topology=True).exterior.coords)


def _segments(xy):
    delta = np.diff(xy, axis=0)
    return xy, np.linalg.norm(delta, axis=1), np.arctan2(delta[:, 1], delta[:, 0])


def _axis(lengths, angles, direction):
    # The fourth circular moment treats opposite and perpendicular walls alike.
    if direction is not None:
        return np.radians(direction)
    return np.angle(np.sum(lengths**2 * np.exp(4j * angles))) / 4


def _offsets(angles, axis):
    return (angles - axis + np.pi / 4) % (np.pi / 2) - np.pi / 4


def _aligned(angles, axis, angle_tolerance):
    return np.abs(_offsets(angles, axis)) <= np.radians(angle_tolerance) + 1e-12


def _fit_part(part, tolerance, angle_tolerance, direction, min_edge, max_change, adaptive):
    # Simplification only estimates wall directions. Courtyards are never filled.
    coarse = _segments(_exterior(part, tolerance))
    _, lengths, angles = coarse
    if len(lengths) < 4:
        return None, 'triangle'
    axis = _axis(lengths, angles, direction)
    primary = _fit_walls(part, coarse, axis, tolerance, angle_tolerance, min_edge, max_change)
    if not adaptive or not primary[1]:
        return primary

    if direction is None:
        for i in np.argsort(-lengths, kind='stable')[:2]:
            if lengths[i] <= 2 * tolerance:
                break
            fitted, reason = _fit_walls(part, coarse, angles[i], tolerance, angle_tolerance, min_edge, max_change)
            if not reason:
                return fitted, ''
    for reduced in (tolerance * .75, tolerance * .5):
        fine = _segments(_exterior(part, reduced))
        _, fine_lengths, fine_angles = fine
        fine_axis = _axis(fine_lengths, fine_angles, direction)
        # Finer detail must not hide a long diagonal or create extra staircase walls.
        if not _aligned(angles[lengths > 2 * tolerance], fine_axis, angle_tolerance).all():
            continue
        fitted, reason = _fit_walls(part, fine, fine_axis, reduced, angle_tolerance, min_edge, max_change)
        if not reason and len(fitted.exterior.coords) - 1 <= len(lengths):
            return fitted, ''
    if direction is None:
        wings = _fit_wings(part, coarse, tolerance, angle_tolerance, min_edge, max_change)
        if wings is not None:
            return wings, ''
        recovered = _recover_corners(part, coarse, axis, tolerance, angle_tolerance, min_edge, max_change,
                                     refit=primary[1] == 'area_change')
        if recovered is not None:
            return recovered, ''
        traced = _fit_trace(part, coarse, axis, tolerance, angle_tolerance, min_edge, max_change)
        if traced is not None:
            return traced, ''
    return primary


def _recover_corners(part, coarse, axis, tolerance, angle_tolerance, min_edge, max_change, *, refit):
    xy, lengths, angles = coarse
    if np.any(lengths <= 2 * tolerance):
        return None
    offsets = _offsets(angles, axis)
    # Keep every wall in its original direction family. At 45 degrees the
    # choice is ambiguous. Never rotate the whole roof to hide a chamfer.
    limit = np.radians(angle_tolerance)
    low, high = offsets.max() - limit, offsets.min() + limit
    if low > high or np.max(np.abs(offsets)) >= np.pi / 4 - 1e-12:
        return None
    rotate = low > 0 or high < 0
    if len(lengths) == 4 and (rotate or not refit):
        return None
    raw = np.asarray(part.exterior.coords)[:-1]
    indices = {tuple(point): i for i, point in enumerate(raw)}
    starts = np.array([indices[tuple(point)] for point in xy[:-1]])
    directions = np.rint((angles - axis) / (np.pi / 2)).astype(int)
    turns = np.flatnonzero((directions - np.roll(directions, 1)) % 4 == 2)
    if rotate or (refit and not len(turns)):
        # A chord between noisy corners can bias even an aligned wall. Use
        # the original arc, weighted by length, keeping a feasible axis fixed.
        trace = np.roll(raw, -starts[0], axis=0) - xy[0]
        following = np.roll(trace, -1, axis=0)
        weights = np.linalg.norm(following - trace, axis=1)
        cuts = (starts - starts[0]) % len(raw)
        spans = np.add.reduceat(weights, cuts)
        # A straight diagonal in the source is not a noisy corner.
        straight = np.isclose(spans, lengths, rtol=1e-12, atol=0)
        if np.all(straight) or np.any((np.abs(offsets) > limit) & straight):
            return None
        totals = np.add.reduceat((trace + following) * weights[:, None], cuts)
        centres = totals / (2 * spans[:, None])
        axis += np.clip(0., low, high)
        return _fit_walls(part, coarse, axis, tolerance, angle_tolerance, min_edge, max_change,
                          centres=centres)[0]

    restored = _restore_returns(xy, directions, turns, axis, raw, starts, tolerance, angle_tolerance)
    if restored is not None:
        fitted, reason = _fit_walls(part, restored, axis, tolerance, angle_tolerance, min_edge, max_change)
        if not reason and len(fitted.exterior.coords) <= len(xy):
            return fitted
    return None


def _restore_returns(xy, directions, turns, axis, raw, starts, tolerance, angle_tolerance):
    # Simplification can erase the transverse end of a recess, making
    # opposite walls merge. Only restore an edge present at the original tip.
    if not len(turns):
        return None
    neighbours = raw[(starts[turns, None] + [-1, 1]) % len(raw)]
    delta = neighbours - xy[turns, None]
    widths = np.linalg.norm(delta, axis=2)
    ends = np.arctan2(delta[..., 1], delta[..., 0])
    transverse = np.rint((ends - axis) / (np.pi / 2)).astype(int) % 2 != directions[turns, None] % 2
    present = (widths > 0) & (widths <= 2 * tolerance) & transverse & _aligned(ends, axis, angle_tolerance)
    if np.any(present.sum(axis=1) != 1):
        return None
    ring = np.insert(xy[:-1], turns + present[:, 1], neighbours[present], axis=0)
    segments = _segments(np.vstack((ring, ring[0])))
    return segments if _aligned(segments[2], axis, angle_tolerance).all() else None


def _fit_wings(part, segments, tolerance, angle_tolerance, min_edge, max_change):
    # A bent building has a convex and a concave turn at the junction. Each
    # wing must independently support a run of at least three long walls.
    _, lengths, angles = segments
    if len(lengths) < 6 or np.any(lengths <= 2 * tolerance):
        return None
    turn = (angles - np.roll(angles, 1) + np.pi) % (2 * np.pi) - np.pi
    order = np.argsort(np.abs(turn), kind='stable')
    i, j = sorted(order[:2])
    if min(j - i, len(lengths) - (j - i)) >= 3 and turn[i] * turn[j] < 0:
        first = np.zeros(len(lengths), dtype=bool)
        first[i:j] = True
        axes = np.where(first, _axis(lengths[first], angles[first], None),
                        _axis(lengths[~first], angles[~first], None))
        pair = _fit_runs(part, segments, axes, turn, tolerance, angle_tolerance, min_edge, max_change)
        if pair is not None:
            return pair

    # Three wings joined by a straight central span. Its two opposite walls
    # separate the end runs, each of which must turn back on itself.
    if (len(lengths) < 8 or abs(turn[order[3]]) >= np.pi / 4 - 1e-12
            or abs(turn[order[4]]) <= np.pi / 4 + 1e-12):
        return None
    cuts = np.sort(order[:4])
    gaps = (np.roll(cuts, -1) - cuts) % len(angles)
    if gaps[0] != 1:
        cuts, gaps = np.roll(cuts, -1), np.roll(gaps, -1)
    if not (np.all(gaps[::2] == 1) and np.all(gaps[1::2] >= 3)):
        return None
    if np.any(turn[cuts[1::2]] * turn[cuts[[2, 0]]] >= 0):
        return None
    middle = cuts[::2]
    axes = np.empty_like(angles)
    for run in (middle, (cuts[1] + np.arange(gaps[1])) % len(angles),
                (cuts[3] + np.arange(gaps[3])) % len(angles)):
        axes[run] = _axis(lengths[run], angles[run], None)
    directions = np.rint((angles[middle] - axes[middle]) / (np.pi / 2)).astype(int)
    if (directions[0] - directions[1]) % 4 != 2:
        return None
    return _fit_runs(part, segments, axes, turn, tolerance, angle_tolerance, min_edge, max_change)


def _fit_runs(part, segments, axes, turn, tolerance, angle_tolerance, min_edge, max_change):
    xy, _, angles = segments
    if not _aligned(angles, axes, angle_tolerance).all():
        return None

    # Intersect the orthogonal runs without adding corners or changing
    # concavity. Only the junctions may depart from a right angle.
    quarter = np.pi / 2
    fitted = axes + np.rint((angles - axes) / quarter) * quarter
    bends = (fitted - np.roll(fitted, 1) + np.pi) % (2 * np.pi) - np.pi
    if (np.any(bends * turn <= 0) or np.any(np.abs(bends) > quarter + 1e-12)
            or np.any(np.abs(bends) < 1e-12)):
        return None
    normals = np.column_stack((-np.sin(fitted), np.cos(fitted)))
    local = xy - xy[0]
    mids = (local[:-1] + local[1:]) / 2
    offsets = (normals * mids).sum(axis=1)
    matrix = np.stack((np.roll(normals, 1, axis=0), normals), axis=1)
    rhs = np.column_stack((np.roll(offsets, 1), offsets))
    corners = np.linalg.solve(matrix, rhs[..., None])[..., 0]
    walls = np.roll(corners, -1, axis=0) - corners
    along = walls[:, 0] * normals[:, 1] - walls[:, 1] * normals[:, 0]
    if np.any(along < min_edge) or np.any(np.linalg.norm(corners - local[:-1], axis=1) > 2 * tolerance):
        return None
    return _check_fit(part, corners + xy[0], tolerance, max_change)[0]


def _fit_trace(part, coarse, axis, tolerance, angle_tolerance, min_edge, max_change):
    # A short return can block the all-long-wall recovery above. Keep long
    # wall constraints from both traces, even if a finer trace divides a wall.
    xy, lengths, angles = coarse
    long = lengths > 2 * tolerance
    if len(lengths) < 5 or np.count_nonzero(long) < 2:
        return None
    raw = np.asarray(part.exterior.coords)[:-1]
    if len(raw) <= len(lengths):
        return None
    indices = {tuple(p): i for i, p in enumerate(raw)}
    cuts = np.array([indices[tuple(p)] for p in xy[:-1]])
    steps = np.linalg.norm(np.roll(raw, -1, axis=0) - raw, axis=1)
    spans = np.add.reduceat(np.roll(steps, -cuts[0]), (cuts - cuts[0]) % len(raw))
    straight = np.isclose(spans, lengths, rtol=1e-12, atol=0)
    if straight.all() or np.any(straight & long & ~_aligned(angles, axis, angle_tolerance)):
        return None
    limit = np.radians(angle_tolerance)
    for scale in (1., .75, .5):
        trace = coarse if scale == 1 else _segments(_exterior(part, tolerance * scale))
        _, sizes, bearings = trace
        # The extra samples only refine wall placement. Keep the original
        # displacement budget and never create additional staircase walls.
        offsets = _offsets(np.concatenate((angles[long], bearings[sizes > 2 * tolerance])), axis)
        low, high = offsets.max() - limit, offsets.min() + limit
        if low > high or np.max(np.abs(offsets)) >= np.pi / 4 - 1e-12:
            continue
        estimate = _axis(sizes, bearings, None)
        constrained = axis + np.clip(_offsets(estimate, axis), low, high)
        fitted, reason = _fit_walls(part, trace, constrained, tolerance, angle_tolerance, min_edge, max_change)
        if not reason and len(fitted.exterior.coords) <= len(xy):
            return fitted
    return None


def _fit_walls(part, segments, axis, tolerance, angle_tolerance, min_edge, max_change, *, pin_first=False, centres=None):
    xy, lengths, angles = segments
    aligned = _aligned(angles, axis, angle_tolerance)
    if np.any((~aligned) & (lengths > 2 * tolerance)):
        return None, 'oblique'
    co, si = np.cos(axis), np.sin(axis)
    basis = np.array([[co, -si], [si, co]])
    frame = (xy - xy[0]) @ basis
    if centres is not None:
        centres = centres @ basis
        # When even the chord midpoint would protrude by more than one
        # tolerance, use the inward end of the chord minus that allowance.
        delta = np.diff(frame, axis=0)
        inward = np.sign(np.column_stack((-delta[:, 1], delta[:, 0])))
        if not part.exterior.is_ccw:
            inward = -inward
        limit = (frame[1:] + frame[:-1]) / 2 + inward * (np.abs(delta) / 2 - tolerance)
        centres = np.where(np.abs(delta) > 2 * tolerance, limit, centres)
    if pin_first:
        # The shared wall starts at xy[0] along the local x axis. It must be
        # bounded by two distinct perpendicular walls, never a merged run.
        adjacent = np.abs(np.diff(frame, axis=0)[[1, -1]])
        if not aligned[[1, -1]].all() or np.any(adjacent[:, 1] <= adjacent[:, 0]):
            return None, 'ambiguous'
    # Each wall is represented by its constant coordinate in the local frame.
    # Merge adjacent parallel segments, including a run spanning the ring seam.
    walls = []
    for i in np.flatnonzero(aligned):
        dim = int(abs(frame[i+1, 0] - frame[i, 0]) >= abs(frame[i+1, 1] - frame[i, 1]))
        pos = (frame[i+1, dim] + frame[i, dim]) / 2 if centres is None else centres[i, dim]
        if not walls or walls[-1][0] != dim:
            walls.append([dim, 0., 0.])
        walls[-1][1] += pos * lengths[i]
        walls[-1][2] += lengths[i]
    if len(walls) > 1 and walls[0][0] == walls[-1][0]:
        _, total, weight = walls.pop()
        walls[0][1] += total
        walls[0][2] += weight
    if len(walls) < 4:
        return None, 'ambiguous'
    corners = np.empty((len(walls), 2))
    for i, (dim, total, weight) in enumerate(walls):
        corners[[i-1, i], dim] = total / weight
    if pin_first:
        corners[1, 0], corners[-2, 0] = frame[1, 0], 0.
    if np.any(np.linalg.norm(corners - np.roll(corners, 1, axis=0), axis=1) < min_edge):
        return None, 'short_edge'
    world = corners @ basis.T + xy[0]
    if pin_first:
        world[[-1, 0]] = xy[:2]  # Keep both vertices bit-identical across the two rings.
    return _check_fit(part, world, tolerance, max_change)


def _check_fit(part, corners, tolerance, max_change):
    result = shapely.Polygon(corners, part.interiors)
    if not result.is_valid or result.is_empty:
        return None, 'topology'
    # A signed area delta alone would allow large but cancelling displacements.
    if result.symmetric_difference(part).area > max_change * part.area:
        return None, 'area_change'
    if result.exterior.hausdorff_distance(part.exterior) > 2 * tolerance:
        return None, 'displacement'
    return result, ''


def _collisions(candidates):
    # Retain a unique peer only for isolated pairs. A cluster stays in review.
    rows = list(candidates)
    shapes = list(candidates.values())
    tree = shapely.STRtree(shapes)
    peers = {}
    for i, shape in enumerate(shapes):
        for j in tree.query(shape):
            if j > i and shape.relate_pattern(shapes[j], 'T********'):
                a, b = rows[i], rows[j]
                peers[a] = b if a not in peers else None
                peers[b] = a if b not in peers else None
    return peers


def _fit_neighbours(left, right, boundary, tolerance, angle_tolerance, min_edge, max_change):
    # Only an existing, complete, straight edge can constrain both buildings.
    # Never bridge a gap, split a merged roof or move an original overlap.
    if shapely.get_num_geometries(left) != 1 or shapely.get_num_geometries(right) != 1:
        return None
    shared = left.intersection(right)
    if shared.geom_type != 'LineString' or len(shared.coords) != 2 or shared.length <= 2 * tolerance:
        return None
    start, end = shared.coords
    pair = []
    for shape in (left, right):
        part = shapely.get_geometry(shape, 0)
        xy = _exterior(part, tolerance)
        forward = (xy[:-1] == start).all(axis=1) & (xy[1:] == end).all(axis=1)
        reverse = (xy[:-1] == end).all(axis=1) & (xy[1:] == start).all(axis=1)
        match = np.flatnonzero(forward | reverse)
        if not len(match):
            return None
        k = match[0]
        segments = _segments(np.concatenate((xy[k:], xy[1:k+1])))
        _, _, angles = segments
        fitted, reason = _fit_walls(part, segments, angles[0], tolerance, angle_tolerance,
                                    min_edge, max_change, pin_first=True)
        if reason or (boundary is not None and not boundary.contains_properly(fitted)):
            return None
        pair.append(shapely.MultiPolygon([fitted]) if shape.geom_type == 'MultiPolygon' else fitted)
    return pair


def building_regularize(input_gdf: gpd.GeoDataFrame, tolerance=1., angle_tolerance=20.,
                        direction=None, min_edge=1., min_area=10., max_area_change=.2, coverage=None,
                        adaptive=False):
    _unary_frame_geometry(input_gdf, BuildingInputError)
    geometry = _prepare_projected_xy_source(input_gdf, BuildingInputError)
    if ('review_reason' in input_gdf or not geometry.geom_type.isin(['Polygon', 'MultiPolygon']).all()):
        raise BuildingInputError('source')
    if not isinstance(adaptive, bool):
        raise BuildingInputError('adaptive')
    tolerance, angle_tolerance, min_edge, min_area, max_area_change = (
        _finite_real_scalar(value, BuildingInputError, 'options')
        for value in (tolerance, angle_tolerance, min_edge, min_area, max_area_change))
    if direction is not None:
        direction = _finite_real_scalar(direction, BuildingInputError, 'options') % 90
    if not (tolerance > 0 and 0 <= angle_tolerance < 45 and min_edge >= 0 and min_area >= 0
            and 0 <= max_area_change <= 1):
        raise BuildingInputError('options')

    boundary = None
    if coverage is not None:
        _unary_frame_geometry(coverage, BuildingInputError)
        mask = _prepare_projected_xy_source(coverage, BuildingInputError)
        if mask.crs != geometry.crs or not mask.geom_type.isin(['Polygon', 'MultiPolygon']).all():
            raise BuildingInputError('coverage')
        boundary = shapely.union_all(mask.array)
        shapely.prepare(boundary)

    candidates, reasons = {}, {}
    for i, shape in enumerate(geometry):
        if shape.area < min_area:
            reasons[i] = 'small_area'
            continue
        parts = []
        for part in shapely.get_parts(shape):
            fitted, reason = _fit_part(part, tolerance, angle_tolerance, direction, min_edge, max_area_change, adaptive)
            if reason:
                reasons[i] = reason
                break
            parts.append(fitted)
        else:
            fitted = shapely.MultiPolygon(parts) if shape.geom_type == 'MultiPolygon' else parts[0]
            if not fitted.is_valid:
                reasons[i] = 'topology'
            elif boundary is not None and not (boundary.contains_properly(shape) and boundary.contains_properly(fitted)):
                reasons[i] = 'coverage'
            else:
                candidates[i] = fitted

    peers = _collisions(candidates)
    if adaptive and direction is None and peers:
        retries = {}
        for i, j in peers.items():
            if j is None or i >= j or peers[j] != i:
                continue
            pair = _fit_neighbours(geometry.iloc[i], geometry.iloc[j], boundary, tolerance,
                                   angle_tolerance, min_edge, max_area_change)
            if pair:
                retries[i], retries[j] = pair
        if retries:
            # Check all proposals together. Accept a pair atomically, without
            # displacing previously accepted buildings or depending on row order.
            conflicts = _collisions({**candidates, **retries})
            for i, fitted in retries.items():
                if i not in conflicts and peers[i] not in conflicts:
                    candidates[i] = fitted
                    del peers[i]
    reasons.update(dict.fromkeys(peers, 'overlap'))
    accepted = [i for i in candidates if i not in reasons]
    result = input_gdf.iloc[accepted].copy()
    result[geometry.name] = gpd.GeoSeries([candidates[i] for i in accepted], index=result.index, crs=geometry.crs)
    rejected = sorted(reasons)
    review = input_gdf.iloc[rejected].copy()
    review['review_reason'] = np.array([reasons[i] for i in rejected], dtype=object)
    return {'result': result, 'review': review}


METADATA = OperatorMetadata(
    name='building_regularize', type=OperatorType.SPATIAL, category=OperatorCategory.VECTOR_PREPARATION,
    description='建筑轮廓规整', brief_description='按主方向拟合直角外墙，将可疑原面送到复核端口。',
    overview='逐个投影建筑面拟合正交外环，保持内孔、属性和部件归属。小面、三角形、拟合超限及相互重叠的要素保留原几何并附复核原因。',
    execution_modes=['workflow'], effects=['read'],
    params=[
        OperatorParam(name='input_gdf', type='input', data_type='GeoDataFrame', description='有效二维投影建筑面'),
        OperatorParam(name='coverage', type='input', data_type='GeoDataFrame', required=False,
                      description='同投影有效范围面，原面或规整面触边、越界时转复核'),
        *[OperatorParam(name=name, type='param', data_type='float', required=False, default=value, description=label)
          for name, value, label in [
              ('tolerance', 1., '简化容差，投影单位，须大于零'),
              ('angle_tolerance', 20., '方向偏差上限，度，含 0 且小于 45'),
              ('direction', None, '指定主方向，正东起逆时针度数，留空自动判断'),
              ('min_edge', 1., '最短外墙，非负投影长度'),
              ('min_area', 10., '最小净面积，非负投影面积'),
              ('max_area_change', .2, '对称差面积占原净面积的上限，范围 0 到 1'),
          ]],
        OperatorParam(name='adaptive', type='param', data_type='bool', required=False, default=False,
                      description='尝试其他朝向和更小容差，自动判向时可分翼或沿已有共墙拟合，保留几何约束')],
    output_ports=[
        OutputPort(name='result', type='geodataframe', description='通过约束的规整面'),
        OutputPort(name='review', type='geodataframe', description='待复核的原始面及 review_reason', is_default=False)],
    use_cases=['建筑分割转面后处理', '清理栅格阶梯边', '筛查可疑轮廓', '三维拉伸前检查'],
    notes=['距离和面积沿用投影单位', '保留内孔，不推断粘连建筑的分界',
           '多部件任一部件未通过则整行复核', '复核端口保留原属性和原始几何'],
    workflow_example={'id': 'fit', 'operator': 'building_regularize',
                      'params': {'input_gdf': {'$ref': 'roof'}, 'tolerance': 1.}, 'depends_on': ['roof']},
)
OPERATORS = dict([register_operator(METADATA, building_regularize)])
