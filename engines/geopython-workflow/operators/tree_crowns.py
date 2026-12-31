"""Reconcile tree detections against RGB, segmentation and optional terrain."""

import math

import geopandas as gpd
import numpy as np
from osgeo import gdal
from pyproj import Transformer
from pyproj.exceptions import ProjError
import shapely as sh
from shapely import affinity

from .base import OperatorCategory, OperatorMetadata, OperatorParam, OperatorType, OutputPort, register_operator
from .building_fusion import FusionInputError
from .building_roofs import _grid_pair, _sample_window
from .geometric_operators import _finite_real_scalar, _prepare_projected_xy_source, _unary_frame_geometry
from .raster_compute import _focal_box_sum, _focal_square_extrema, _blocks, _open, _require_georeferencing


class CrownInputError(ValueError):
    def __init__(self, code='source'):
        self.code = code
        super().__init__(self.message('zh-cn'))

    def message(self, language):
        messages = {
            'source': ('请提供有效、有限、非空的二维面图层。', 'Supply valid, finite, nonempty XY polygons.'),
            'crs': (
                '所有矢量层须在同一 WGS84 UTM 投影中。',
                'Use the same WGS84 UTM projection for all vector layers.',
            ),
            'score': (
                '检测面须有 0 到 1 的 score，类别须为 tree。',
                'Use tree detections with scores from 0 to 1.',
            ),
            'repeat': ('不同证据端口不能重复使用同一组候选面。', 'Supply distinct candidate layers.'),
            'image': ('请提供已定位的三波段字节 RGB 航片。', 'Supply a georeferenced three-band byte RGB image.'),
            'height': (
                '请成对提供同投影、同网格的米制 DSM 和 DTM。',
                'Supply aligned metric DSM and DTM in the vector CRS.',
            ),
        }
        return messages[self.code][int(language == 'en')]


def _layer(frame, crs=None):
    _unary_frame_geometry(frame, CrownInputError)
    geometry = _prepare_projected_xy_source(frame, CrownInputError)
    epsg = geometry.crs.to_epsg()
    if not epsg or not (32601 <= epsg <= 32660 or 32701 <= epsg <= 32760) or (crs and geometry.crs != crs):
        raise CrownInputError('crs')
    if not geometry.geom_type.isin(['Polygon', 'MultiPolygon']).all():
        raise CrownInputError()
    return geometry


def _image(rgb, crs):
    try:
        image = _open(rgb)
        _require_georeferencing(image)
        inverse = gdal.InvGeoTransform(image.GetGeoTransform())
        if image.RasterCount != 3 or not inverse or not np.isfinite(inverse).all():
            raise ValueError
        for i, color in enumerate((gdal.GCI_RedBand, gdal.GCI_GreenBand, gdal.GCI_BlueBand), 1):
            band = image.GetRasterBand(i)
            if (
                band.GetColorInterpretation() != color
                or band.DataType != gdal.GDT_Byte
                or band.GetOffset() not in (None, 0)
                or band.GetScale() not in (None, 1)
            ):
                raise ValueError
        return image, Transformer.from_crs(crs, image.GetProjection(), always_xy=True), inverse
    except (ValueError, RuntimeError, ProjError) as exc:
        raise CrownInputError('image') from exc


def _vegetation(image, transform, inverse, crown):
    # Sample a bounded interior patch. RGB may still be in the original TIFF CRS.
    cx, cy = crown.centroid.coords[0]
    left, bottom, right, top = crown.bounds
    x, y = np.meshgrid(np.linspace(left, right, 13), np.linspace(bottom, top, 13))
    east, north = transform.transform(cx + (x - cx) * 0.65, cy + (y - cy) * 0.65)
    col = inverse[0] + inverse[1] * east + inverse[2] * north
    row = inverse[3] + inverse[4] * east + inverse[5] * north
    if not ((col >= 0) & (col < image.RasterXSize) & (row >= 0) & (row < image.RasterYSize)).all():
        return None
    indices = np.unique(np.column_stack((col.ravel(), row.ravel())).astype(int), axis=0)
    x0, y0 = indices.min(axis=0)
    w, h = indices.max(axis=0) - (x0, y0) + 1
    if len(indices) < 9 or max(w, h) > 512:
        return None
    window = tuple(map(int, (x0, y0, w, h)))
    _, _, arrays, masks = next(_blocks(image, [1, 2, 3], window=window))
    i, j = indices[:, 1] - y0, indices[:, 0] - x0
    valid = np.logical_and.reduce(masks)[i, j]
    if valid.mean() < 0.8:
        return None
    red, green, blue = (band[i, j][valid].astype(float) for band in arrays)
    if green.std() < 3.5:
        return 0.0
    return float(np.mean((green >= 37) & (green - red >= 7) & (2 * green - red - blue >= -6)))


def _height(pair, crown):
    window = _sample_window(pair, crown.bounds)
    if window is None:
        return None
    east, north, valid, (surface, terrain), _ = window
    inside = sh.contains_xy(crown, east, north)
    values = (surface - terrain)[inside & valid]
    if len(values) < max(3, 0.7 * inside.sum()) or (values >= 2).mean() < 0.45:
        return None
    height = float(np.percentile(values, 85))
    return height if 2.5 <= height <= 28 else None


def _peaks(pair):
    """Smooth CHM and find isolated maxima with a full overlap around each block."""
    surface, terrain = pair
    x0, step, _, y0, _, _ = surface.GetGeoTransform()
    radius = math.ceil(3 / step)
    halo = radius + 1
    width, height = surface.RasterXSize, surface.RasterYSize
    for y in range(halo, height - halo, 384):
        for x in range(halo, width - halo, 384):
            w, h = min(384, width - halo - x), min(384, height - halo - y)
            window = (x - halo, y - halo, w + 2 * halo, h + 2 * halo)
            _, _, (above,), (ok_a,) = next(_blocks(surface, [1], window=window))
            _, _, (below,), (ok_b,) = next(_blocks(terrain, [1], window=window))
            delta = above - below
            valid = ok_a & ok_b & (delta >= 0) & (delta <= 28)
            smooth = _focal_box_sum(np.where(valid, delta, 0.0), 3) / 9
            complete = _focal_box_sum(valid.astype('i2'), 3) == 9
            size = 2 * radius + 1
            maxima = _focal_square_extrema(smooth, complete, 0, 0, (h, w), size, 'max')
            core = np.s_[radius : radius + h, radius : radius + w]
            selected = complete[core] & (smooth[core] >= 4) & (smooth[core] == maxima)
            # Discard horizontal plateaus in bulk before checking full neighbourhoods.
            selected &= smooth[core] != smooth[radius : radius + h, radius - 1 : radius + w - 1]
            for i, j in np.argwhere(selected):
                # A flat roof or plateau must not generate a grid of invented trees.
                if np.count_nonzero(smooth[i : i + size, j : j + size] == maxima[i, j]) != 1:
                    continue
                center = sh.Point(x0 + (x + j + 0.5) * step, y0 - (y + i + 0.5) * step)
                yield (y + i) * width + x + j, center.buffer(
                    float(np.clip(0.32 * maxima[i, j], 1.6, 5.4)), quad_segs=4
                )


def _ellipse(shape):
    left, bottom, right, top = shape.bounds
    return affinity.scale(shape.centroid.buffer(1, quad_segs=4), (right - left) / 2, (top - bottom) / 2)


def _evaluate(row, image, pair, roofs, roads):
    shape = row['geometry']
    left, bottom, right, top = shape.bounds
    rx, ry = (right - left) / 2, (top - bottom) / 2
    radius = math.sqrt(rx * ry)
    if not 1.05 < radius < 9 or max(rx, ry) > 2.5 * min(rx, ry):
        return 'size'
    center = shape.centroid
    if len(sh.get_parts(shape)) != 1 or not shape.covers(center):
        return 'shape'
    crown = _ellipse(shape)
    if roofs.intersects(center) or (
        roofs.intersects(crown) and roofs.intersection(crown).area > 0.15 * crown.area
    ):
        return 'building'
    if roads.intersects(center):
        return 'road'
    green = _vegetation(*image, crown)
    if green is None:
        return 'rgb_coverage'
    if green < 0.33:
        return 'vegetation'
    # A single RGB orthophoto cannot prove that a large green surface is a
    # tree crown.  Without an aligned DSM/DTM, keep broad or very irregular
    # green areas for review instead of turning lawns into procedural trees.
    # With elevation, `_height` below can provide the missing vertical
    # evidence and the candidate is evaluated using the measured height.
    compactness = 4 * math.pi * shape.area / max(shape.length * shape.length, 1e-9)
    if pair is None and green >= 0.55 and (
        shape.area > 72 or (shape.area > 36 and compactness < 0.42)
    ):
        return 'grassland'
    height = _height(pair, crown) if pair else min(17.0, 2.7 + 1.6 * radius)
    if height is None:
        return 'elevation'
    row.update(
        green=round(green, 3),
        height_m=round(height, 2),
        height_method='dsm_minus_dtm_p85' if pair else 'crown_estimate',
        crown_radius_m=round(radius, 2),
    )
    return None


def _select(rows):
    centers = [row['geometry'].centroid for row in rows]
    index = sh.STRtree(centers)
    radii = [row['crown_radius_m'] for row in rows]
    ranked = []
    for i, row in enumerate(rows):
        peers = {row['source']}
        for j in index.query(centers[i], predicate='dwithin', distance=9):
            if 0.45 < radii[i] / radii[j] < 2.2 and centers[i].distance(centers[j]) < 0.46 * (radii[i] + radii[j]):
                peers.add(rows[j]['source'])
        row['support'] = '+'.join(sorted(peers))
        score = row['score'] if row['score'] is not None else 0.0
        if (
            len(peers) == 1
            and row['source'] != 'segments'
            and (row['green'] < 0.55 or (row['source'] != 'peak' and score < 0.4))
        ):
            row['review_reason'] = 'weak'
            continue
        ranked.append((row['source'] == 'peak', -(score + 0.23 * (len(peers) - 1) + 0.1 * row['green']), i))
    chosen = set()
    for peak, _, i in sorted(ranked):
        if any(
            j in chosen
            and centers[i].distance(centers[j])
            < max(4.0 if peak else 0.0, 0.65 * (radii[i] + radii[j]), 0.85 * max(radii[i], radii[j]))
            for j in index.query(centers[i], predicate='dwithin', distance=12)
        ):
            rows[i]['review_reason'] = 'duplicate'
            continue
        chosen.add(i)
        rows[i]['geometry'] = _ellipse(rows[i]['geometry'])


def tree_crown_fusion(
    input_gdf, rgb, secondary=None, segments=None, buildings=None, roads=None, dsm=None, dtm=None
):
    geometry = _layer(input_gdf)
    crs = geometry.crs
    image = _image(rgb, crs)
    if (dsm is None) != (dtm is None):
        raise CrownInputError('height')
    try:
        pair = _grid_pair(crs, dsm, dtm) if dsm is not None else None
    except FusionInputError as exc:
        raise CrownInputError('height') from exc
    masks = []
    for layer in (buildings, roads):
        mask = sh.union_all(_layer(layer, crs).array) if layer is not None else sh.Polygon()
        sh.prepare(mask)
        masks.append(mask)
    rows, viable, seen = [], [], set()
    for source, frame in [('primary', input_gdf), ('secondary', secondary), ('segments', segments)]:
        if frame is None:
            continue
        shapes = geometry if source == 'primary' else _layer(frame, crs)
        signature = frozenset(sh.to_wkb(sh.normalize(shapes.array)))
        if signature and signature in seen:
            raise CrownInputError('repeat')
        seen.add(signature)
        for i, shape in enumerate(shapes):
            if 'label' in frame and (
                not isinstance(frame['label'].iloc[i], str) or frame['label'].iloc[i] != 'tree'
            ):
                raise CrownInputError('score')
            score = None
            if source != 'segments' or 'score' in frame:
                if 'score' not in frame:
                    raise CrownInputError('score')
                score = _finite_real_scalar(frame['score'].iloc[i], CrownInputError, 'score')
                if not 0 <= score <= 1:
                    raise CrownInputError('score')
            row = dict(source=source, source_row=i, score=score, geometry=shape)
            row['review_reason'] = _evaluate(row, image, pair, *masks)
            rows.append(row)
            if not row['review_reason']:
                viable.append(row)
    if pair:
        for pixel, shape in _peaks(pair):
            row = dict(source='peak', source_row=int(pixel), score=None, geometry=shape)
            reason = _evaluate(row, image, pair, *masks)
            if not reason:
                row['review_reason'] = None
                rows.append(row)
                viable.append(row)
    _select(viable)
    columns = [
        'source',
        'source_row',
        'score',
        'green',
        'support',
        'height_m',
        'height_method',
        'crown_radius_m',
        'review_reason',
        'geometry',
    ]
    frame = gpd.GeoDataFrame(rows, columns=columns, geometry='geometry', crs=crs)
    frame = frame.astype(
        {
            'source_row': 'int64',
            'score': 'float64',
            'green': 'float64',
            'height_m': 'float64',
            'crown_radius_m': 'float64',
        }
    )
    passed = frame.review_reason.isna()
    return {'result': frame[passed].drop(columns='review_reason'), 'review': frame[~passed].copy()}


METADATA = OperatorMetadata(
    name='tree_crown_fusion',
    type=OperatorType.SPATIAL,
    category=OperatorCategory.VECTOR_PREPARATION,
    description='树冠候选融合',
    brief_description='用航片复核树冠，融合多组检测面和分割面，估算树高。',
    overview='核对植被、建筑、道路与可选高程，按来源支持和模型分数去重。返回建模用树冠和待核原面。',
    execution_modes=['workflow'],
    effects=['read'],
    attributes={'resource_groups': ['raster']},
    params=[
        OperatorParam(
            name=k,
            type='input',
            data_type='raster' if k in ('rgb', 'dsm', 'dtm') else 'GeoDataFrame',
            required=k in ('input_gdf', 'rgb'),
            description=v,
        )
        for k, v in [
            ('input_gdf', '含 score 的树木检测面'),
            ('rgb', '已定位 RGB 字节航片'),
            ('secondary', '另一组树木检测面'),
            ('segments', '独立的单株分割面'),
            ('buildings', '建筑面'),
            ('roads', '道路面'),
            ('dsm', '地表高程，须与 DTM 配对'),
            ('dtm', '地面高程，须与 DSM 配对'),
        ]
    ],
    output_ports=[
        OutputPort(name='result', type='geodataframe', description='带 height_m 的树冠面'),
        OutputPort(name='review', type='geodataframe', description='未采用的原候选面及原因', is_default=False),
    ],
    notes=['各矢量层使用同一 WGS84 UTM 投影。无高程时按冠幅估高，不代表实测树高。'],
    use_cases=['复核树木检测并为三维建模生成单株树冠'],
    workflow_example={
        'id': 'trees',
        'operator': 'tree_crown_fusion',
        'depends_on': ['boxes', 'image'],
        'params': {'input_gdf': {'$ref': 'boxes'}, 'rgb': {'$ref': 'image'}},
    },
)
OPERATORS = dict([register_operator(METADATA, tree_crown_fusion)])
