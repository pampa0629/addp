"""Fuse instance-level support without moving proposed walls or averaging IDs."""
from itertools import combinations

import numpy as np
import pandas as pd
import shapely

from .base import OperatorCategory, OperatorMetadata, OperatorParam, OperatorType, OutputPort, register_operator
from .building_regularize import _collisions
from .geometric_operators import _finite_real_scalar, _prepare_projected_xy_source, _unary_frame_geometry


class FusionInputError(ValueError):
    def __init__(self, code='source'):
        self.code = code
        super().__init__(self.message('zh-cn'))

    def message(self, language):
        messages = {
            'source': ('请提供有效、有限、非空的二维建筑面图层。',
                       'Supply layers of valid, finite, nonempty XY building polygons.'),
            'crs': ('各建筑图层须使用同一投影坐标系。',
                    'All building layers must use the same projected CRS.'),
            'repeat': ('请分别传入不同的输入图层。', 'Use distinct input layers.'),
            'schema': ('请核对输入的几何列、复核字段和分数，避免与输出字段重名。',
                       'Check geometry columns, review fields, scores and reserved output fields.'),
            'elevation_grid': ('请提供与建筑同一 UTM 投影、同网格的单波段米制 DSM 和 DTM。',
                               'Supply single-band metric DSM and DTM rasters on the same grid and UTM CRS as the buildings.'),
            'roof_grid': ('每个窗口须传入同网格的航片和两份分割栅格。',
                          'Supply an image and two segmentation rasters on the same grid per window.'),
            'roof_bands': ('请使用原始 RGB 字节航片、Int32 实例编号和 0/1 字节前景掩膜。',
                           'Use raw byte RGB imagery, Int32 instance IDs and a binary byte foreground mask.'),
            'split_overlap': ('原有建筑面内部不得相交。', 'Original buildings must have disjoint interiors.'),
            'base': ('基准建筑须已通过复核，边界简单且内部互不相交。',
                     'Base buildings must be approved with simple boundaries and disjoint interiors.'),
            'coverage': ('覆盖分析须为布尔值，候选属性不能与本次输出的 cover_* 列重名。',
                         'Use a boolean for coverage reporting and avoid collisions with generated cover_* fields.'),
            'field': ('候选图层已含 fusion_iou、fusion_pair 或 review_reason 列。',
                      'The candidate layer already contains fusion_iou, fusion_pair or review_reason.'),
        }
        return messages[self.code][int(language == 'en')]


def _polygons(frame):
    _unary_frame_geometry(frame, FusionInputError)
    geometry = _prepare_projected_xy_source(frame, FusionInputError)
    if not geometry.geom_type.isin(['Polygon', 'MultiPolygon']).all():
        raise FusionInputError()
    return geometry


def _iou(a, b, intersection):
    return intersection / (a.area + b.area - intersection)


def _matches(candidates, tree_candidates, evidence):
    # A merged roof covering most of two proposals cannot confirm either boundary,
    # even when the larger proposal alone would pass the IoU threshold.
    matches = {}
    ambiguous = set()
    for polygon in evidence:
        owners = []
        for i in tree_candidates.query(polygon):
            candidate = candidates[i]
            area = candidate.intersection(polygon).area
            if area > candidate.area / 2:
                owners.append((i, area))
        if len(owners) > 1:
            ambiguous.update(i for i, _ in owners)
        elif owners:
            i, area = owners[0]
            if i in matches:
                ambiguous.add(i)
            matches[i] = (polygon, _iou(candidates[i], polygon, area))
    return matches, ambiguous


def _layers(frames):
    if len(set(map(id, frames))) != len(frames):
        raise FusionInputError('repeat')
    layers = list(map(_polygons, frames))
    if any(layer.crs != layers[0].crs for layer in layers[1:]):
        raise FusionInputError('crs')
    return layers


def _ports(frame, accepted, reasons):
    review = sorted(reasons)
    return {
        'result': frame.iloc[accepted].copy(),
        'review': frame.iloc[review].assign(review_reason=np.array([reasons[i] for i in review], dtype=object)),
    }


def _coverage(candidates, evidence):
    # Dissolve only inside one proposal at a time. Multiple instances can support
    # the same roof pixels without confirming the boundary of an individual building.
    trees = {key: shapely.STRtree(layer.array) for key, layer in zip('abc', evidence)}
    pairs = list(combinations(trees, 2))
    names = list(trees) + [a + b for a, b in pairs]
    fields = {key: np.zeros(len(candidates)) for key in names}
    if any('cover_' + key in candidates for key in fields):
        raise FusionInputError('coverage')
    for i, polygon in enumerate(candidates.geometry.array):
        area = polygon.area
        clips = {}
        for key, tree in trees.items():
            hits = tree.geometries[tree.query(polygon)]
            clips[key] = shapely.union_all(shapely.intersection(hits, polygon))
            fields[key][i] = min(1., clips[key].area / area)
        for a, b in pairs:
            # Roundoff in overlay can put the intersection slightly above the smaller clip.
            shared = clips[a].intersection(clips[b]).area / area
            fields[a + b][i] = min(fields[a][i], fields[b][i], shared)
    return {'cover_' + key: values for key, values in fields.items()}


def building_fusion(input_gdf, evidence_a, evidence_b, evidence_c=None, report_coverage=False):
    frames = [input_gdf, evidence_a, evidence_b]
    if evidence_c is not None:
        frames.append(evidence_c)
    candidates, *evidence = _layers(frames)
    if {'fusion_iou', 'review_reason'}.intersection(input_gdf.columns) or (
            evidence_c is not None and 'fusion_pair' in input_gdf):
        raise FusionInputError('field')

    if not isinstance(report_coverage, bool):
        raise FusionInputError('coverage')
    coverage = _coverage(input_gdf, evidence) if report_coverage else {}
    tree = shapely.STRtree(candidates.array)
    support = [_matches(candidates.array, tree, layer.array) for layer in evidence]
    reasons = dict.fromkeys(_collisions(dict(enumerate(candidates.array))), 'overlap')
    scores = np.zeros(len(candidates))
    pairs = np.full(len(candidates), '', dtype=object)
    for i in range(len(candidates)):
        if i in reasons:
            continue
        unique = [(key, *matches[i]) for key, (matches, conflicts) in zip('abc', support)
                  if i in matches and i not in conflicts]
        if len(unique) < 2:
            ambiguous = any(i in conflicts for _, conflicts in support)
            reasons[i] = 'ambiguous' if ambiguous else 'missing_support'
            continue
        for (a, left, x), (b, right, y) in combinations(unique, 2):
            score = min(x, y, _iou(left, right, left.intersection(right).area))
            if not pairs[i] or score > scores[i]:
                scores[i], pairs[i] = score, a + b
        if scores[i] <= .5:
            reasons[i] = 'inconsistent'

    result = input_gdf.assign(fusion_iou=scores, **coverage)
    if evidence_c is not None:
        result['fusion_pair'] = pairs
    return _ports(result, [i for i in range(len(result)) if i not in reasons], reasons)


def _probability(value):
    number = _finite_real_scalar(value, FusionInputError, 'schema')
    if not 0 <= number <= 1:
        raise FusionInputError('schema')
    return number


def _model_boundary(geometry):
    if not geometry.boundary.is_simple:
        return False
    for part in shapely.get_parts(geometry):
        if len(part.exterior.coords) < 5:
            return False
        for ring in [part.exterior, *part.interiors]:
            if len(set(ring.coords[:-1])) != len(ring.coords) - 1:
                return False
    return True


def _review_score(frame, row):
    decision = frame['building_decision'].iat[row]
    if not isinstance(decision, str) or decision not in ('pass', 'review'):
        raise FusionInputError('schema')
    if decision == 'review':
        return None
    score = _probability(frame['building_score'].iat[row])
    threshold = _probability(frame['building_threshold'].iat[row])
    reason = frame['building_reason'].iat[row]
    if not isinstance(reason, str) or reason != 'supported' or not 0 < threshold < 1 or score < threshold:
        raise FusionInputError('schema')
    return score


def building_supplement(input_gdf, candidate_a, candidate_b=None, candidate_c=None, candidate_d=None):
    inputs = [('base', input_gdf), ('a', candidate_a)]
    inputs.extend((key, frame) for key, frame in zip('bcd', [candidate_b, candidate_c, candidate_d])
                  if frame is not None)
    layers = _layers([frame for _, frame in inputs])
    if _collisions(dict(enumerate(layers[0].array))):
        raise FusionInputError('base')

    ranked, reasons, groups = [], {}, []
    offset = 0
    required = {'building_decision', 'building_score', 'building_threshold', 'building_reason'}
    for (key, frame), layer in zip(inputs, layers):
        if {'review_reason', 'supplement_source', 'source_row'}.intersection(frame.columns):
            raise FusionInputError('schema')
        if frame.empty:
            continue
        if (layer.name != layers[0].name or not required.issubset(frame)
                or (key != 'base' and 'fusion_iou' not in frame)):
            raise FusionInputError('schema')
        groups.append(frame.assign(supplement_source=key, source_row=np.arange(len(frame))))
        for row, geometry in enumerate(layer.array):
            i = offset + row
            score = _review_score(frame, row)
            if score is None:
                reasons[i] = 'image_review'
            elif not _model_boundary(geometry):
                reasons[i] = 'boundary'
            elif key != 'base':
                support = _probability(frame['fusion_iou'].iat[row])
                if support <= .5:
                    reasons[i] = 'missing_support'
                else:
                    ranked.append((-support, -score, i))
            if key == 'base' and i in reasons:
                raise FusionInputError('base')
        offset += len(frame)

    if groups:
        combined = pd.concat(groups, ignore_index=True)
    else:
        combined = input_gdf.assign(supplement_source=np.array([], dtype=object), source_row=np.array([], dtype=int))
    # One static index, but only a previously accepted feature can block a later one.
    shapes = combined.geometry.array
    tree = shapely.STRtree(shapes)
    accepted = list(range(len(input_gdf)))
    chosen = set(accepted)
    for _, _, i in sorted(ranked):
        if any(j in chosen and shapes[i].relate_pattern(shapes[j], 'T********') for j in tree.query(shapes[i])):
            reasons[i] = 'overlap'
        else:
            accepted.append(i)
            chosen.add(i)
    return _ports(combined, accepted, reasons)


METADATA = OperatorMetadata(
    name='building_fusion', type=OperatorType.SPATIAL, category=OperatorCategory.VECTOR_PREPARATION,
    description='建筑候选融合', brief_description='用两至三组已配准的实例面交叉核对候选分界。',
    overview='保留候选墙位和属性。候选与至少两组证据唯一对应且两两交并比均大于 0.5 时通过，粘连和证据不足的候选转复核。',
    execution_modes=['workflow'], effects=['read'],
    params=[
        OperatorParam(name='input_gdf', type='input', data_type='GeoDataFrame', description='待核对的投影建筑候选面'),
        OperatorParam(name='evidence_a', type='input', data_type='GeoDataFrame', description='第一组独立分割实例面'),
        OperatorParam(name='evidence_b', type='input', data_type='GeoDataFrame', description='第二组独立分割实例面'),
        OperatorParam(name='evidence_c', type='input', data_type='GeoDataFrame', required=False,
                      description='第三组独立分割实例面，提供时按最小交并比择优选两组'),
        OperatorParam(name='report_coverage', type='param', data_type='bool', required=False, default=False,
                      description='统计候选面内各组覆盖比例与两两共同覆盖比例，便于筛选待复核建筑，不改变分界判定'),
    ],
    output_ports=[
        OutputPort(name='result', type='geodataframe', description='分界一致的候选面及最小交并比'),
        OutputPort(name='review', type='geodataframe', description='需核对的原候选面及原因', is_default=False),
    ],
    notes=['各组使用同一投影，分别来自不同分割结果。实例编号只在本图层有效。',
           '开启覆盖分析后，cover_a、cover_b 为各组比例，cover_ab 为同位置共同覆盖比例。第三组同理。多栋粘连也可能高覆盖。'],
    use_cases=['核对不同采样倍率或旋转方向下的建筑分界'],
    workflow_example={'id': 'fuse', 'operator': 'building_fusion', 'depends_on': ['fit', 'east', 'west'],
                      'params': {'input_gdf': {'$ref': 'fit', 'port': 'result'},
                                 'evidence_a': {'$ref': 'east'}, 'evidence_b': {'$ref': 'west'}}},
)

SUPPLEMENT = OperatorMetadata(
    name='building_supplement', type=OperatorType.SPATIAL, category=OperatorCategory.VECTOR_PREPARATION,
    description='建筑补漏', brief_description='保留基准轮廓，按分界与影像复核分数补入未覆盖的建筑。',
    overview='基准建筑须已通过影像复核。补充候选须经建筑候选融合和影像复核。重复、低分和边界异常的面转复核。',
    execution_modes=['workflow'], effects=['read'],
    params=[
        OperatorParam(name='input_gdf', type='input', data_type='GeoDataFrame', description='已通过复核的基准建筑面'),
        *[OperatorParam(name='candidate_' + key, type='input', data_type='GeoDataFrame', required=key == 'a',
                        description='已核对分界并完成影像复核的补充候选 ' + key.upper()) for key in 'abcd'],
    ],
    output_ports=[
        OutputPort(name='result', type='geodataframe', description='基准和补入的建筑面及来源'),
        OutputPort(name='review', type='geodataframe', description='未补入的候选面和原因', is_default=False),
    ],
    notes=['各组使用同一投影。按分界交并比、影像评分降序选择，同分时按输入端口和行序选择。'],
    use_cases=['从错位窗口和多方向分割结果中补回漏提的建筑'],
    workflow_example={'id': 'supplement', 'operator': 'building_supplement', 'depends_on': ['base', 'fused'],
                      'params': {'input_gdf': {'$ref': 'base'}, 'candidate_a': {'$ref': 'fused', 'port': 'result'}}},
)
OPERATORS = dict([register_operator(METADATA, building_fusion), register_operator(SUPPLEMENT, building_supplement)])
