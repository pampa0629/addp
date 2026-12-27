"""Explicitly combine accepted and review building rows for an opt-in downstream branch.

Building topology operators intentionally keep uncertain rows on a separate ``review``
port.  A three-dimensional preview may still need to show those rows, for example to
let a reviewer inspect a triangular roof or a candidate that only has one supporting
segmentation.  This operator makes that choice explicit while retaining the review
provenance on every merged row.
"""

import geopandas as gpd
import pandas as pd

from .base import OperatorCategory, OperatorMetadata, OperatorType, OperatorParam, OutputPort, register_operator
from .building_fusion import FusionInputError, _layers


def building_review_merge(result: gpd.GeoDataFrame, review: gpd.GeoDataFrame) -> gpd.GeoDataFrame:
    """Merge a topology operator's ``result`` and ``review`` ports.

    The operation is deliberately separate from the topology operators.  Their
    default result remains conservative, while a workflow author can add this
    node before a visualization or exploratory 3D branch.  Review rows are never
    silently promoted: ``building_review`` is true and the existing
    ``review_reason`` is preserved.
    """
    if not isinstance(result, gpd.GeoDataFrame) or not isinstance(review, gpd.GeoDataFrame):
        raise FusionInputError('source')
    layers = _layers([result, review])
    if result.geometry.name != review.geometry.name:
        raise FusionInputError('schema')
    if 'building_review' in result.columns or 'building_review' in review.columns:
        raise FusionInputError('field')
    if not review.empty and 'review_reason' not in review.columns:
        raise FusionInputError('field')

    accepted = result.copy()
    accepted['building_review'] = False
    uncertain = review.copy()
    uncertain['building_review'] = True
    # Keep accepted rows first so stable source ordering remains useful to model
    # generation and to a reviewer comparing the merged file with its inputs.
    merged = pd.concat([accepted, uncertain], ignore_index=True)
    return gpd.GeoDataFrame(merged, geometry=result.geometry.name, crs=layers[0].crs)


METADATA = OperatorMetadata(
    name='building_review_merge', type=OperatorType.SPATIAL, category=OperatorCategory.VECTOR_PREPARATION,
    description='建筑复核面合并',
    brief_description='显式合并已通过和待复核建筑，保留复核标记供三维对照。',
    overview='将建筑处理算子的 result 与 review 端口合并为一个可视化输入。复核面保留原始几何和 review_reason，并以 building_review=true 标记，不改变原算子的保守输出。',
    execution_modes=['workflow'], effects=['read'],
    params=[
        OperatorParam(name='result', type='input', data_type='GeoDataFrame', description='已通过处理的建筑面'),
        OperatorParam(name='review', type='input', data_type='GeoDataFrame', description='待复核的建筑面，须含 review_reason'),
    ],
    output_ports=[OutputPort(name='result', type='geodataframe', description='合并后的建筑面，复核行含 building_review=true')],
    use_cases=['将三角形或单组证据候选纳入三维对照', '在人工复核前生成完整建筑预览', '比较保守结果与待复核覆盖范围'],
    notes=['此算子不会把复核面改判为通过', '复核行保留 review_reason 和原始属性', '建议只接入可标注复核状态的三维或审查分支'],
    workflow_example={'id': 'merge_for_preview', 'operator': 'building_review_merge',
                      'params': {'result': {'$ref': 'regularize', 'port': 'result'},
                                 'review': {'$ref': 'regularize', 'port': 'review'}},
                      'depends_on': ['regularize']},
)

OPERATORS = dict([register_operator(METADATA, building_review_merge)])
