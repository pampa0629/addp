"""Fuse instance-level support without moving proposed walls or averaging IDs."""
import numpy as np
import shapely

from .base import OperatorCategory, OperatorMetadata, OperatorParam, OperatorType, OutputPort, register_operator
from .building_regularize import _collisions
from .geometric_operators import _prepare_projected_xy_source, _unary_frame_geometry


class FusionInputError(ValueError):
    def __init__(self, code='source'):
        self.code = code
        super().__init__(self.message('zh-cn'))

    def message(self, language):
        messages = {
            'source': ('请提供三个有效、有限、非空的二维建筑面图层。',
                       'Supply three layers of valid, finite, nonempty XY building polygons.'),
            'crs': ('三个建筑图层须使用同一投影坐标系。',
                    'All three building layers must use the same projected CRS.'),
            'repeat': ('请分别传入独立生成的候选与两组证据。', 'Use distinct candidate and evidence layers.'),
            'field': ('候选图层已含 fusion_iou 或 review_reason 列。',
                      'The candidate layer already contains fusion_iou or review_reason.'),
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


def building_fusion(input_gdf, evidence_a, evidence_b):
    candidates, a, b = map(_polygons, (input_gdf, evidence_a, evidence_b))
    if input_gdf is evidence_a or input_gdf is evidence_b or evidence_a is evidence_b:
        raise FusionInputError('repeat')
    if candidates.crs != a.crs or candidates.crs != b.crs:
        raise FusionInputError('crs')
    if {'fusion_iou', 'review_reason'}.intersection(input_gdf.columns):
        raise FusionInputError('field')

    tree = shapely.STRtree(candidates.array)
    first, conflicts_a = _matches(candidates.array, tree, a.array)
    second, conflicts_b = _matches(candidates.array, tree, b.array)
    reasons = dict.fromkeys(conflicts_a | conflicts_b, 'ambiguous')
    reasons.update(dict.fromkeys(_collisions(dict(enumerate(candidates.array))), 'overlap'))
    scores = np.zeros(len(candidates))
    for i in range(len(candidates)):
        if i in reasons:
            continue
        if i not in first or i not in second:
            reasons[i] = 'missing_support'
            continue
        left, x = first[i]
        right, y = second[i]
        scores[i] = min(x, y, _iou(left, right, left.intersection(right).area))
        if scores[i] <= .5:
            reasons[i] = 'inconsistent'

    result = input_gdf.assign(fusion_iou=scores)
    review = sorted(reasons)
    return {
        'result': result.iloc[[i for i in range(len(result)) if i not in reasons]].copy(),
        'review': result.iloc[review].assign(review_reason=np.array([reasons[i] for i in review], dtype=object)),
    }


METADATA = OperatorMetadata(
    name='building_fusion', type=OperatorType.SPATIAL, category=OperatorCategory.VECTOR_PREPARATION,
    description='建筑候选融合', brief_description='用两组已配准的实例面交叉核对候选分界。',
    overview='保留候选墙位和属性。三组轮廓两两交并比均大于 0.5 且对应关系唯一时通过，粘连和证据不足的候选转复核。',
    execution_modes=['workflow'], effects=['read'],
    params=[
        OperatorParam(name='input_gdf', type='input', data_type='GeoDataFrame', description='待核对的投影建筑候选面'),
        OperatorParam(name='evidence_a', type='input', data_type='GeoDataFrame', description='第一组独立分割实例面'),
        OperatorParam(name='evidence_b', type='input', data_type='GeoDataFrame', description='第二组独立分割实例面'),
    ],
    output_ports=[
        OutputPort(name='result', type='geodataframe', description='分界一致的候选面及最小交并比'),
        OutputPort(name='review', type='geodataframe', description='需核对的原候选面及原因', is_default=False),
    ],
    notes=['三组使用同一投影，分别来自不同分割结果。实例编号只在本图层有效。'],
    use_cases=['核对不同采样倍率或旋转方向下的建筑分界'],
    workflow_example={'id': 'fuse', 'operator': 'building_fusion', 'depends_on': ['fit', 'east', 'west'],
                      'params': {'input_gdf': {'$ref': 'fit', 'port': 'result'},
                                 'evidence_a': {'$ref': 'east'}, 'evidence_b': {'$ref': 'west'}}},
)
OPERATORS = dict([register_operator(METADATA, building_fusion)])
