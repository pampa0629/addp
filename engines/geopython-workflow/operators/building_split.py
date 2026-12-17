"""Replace a merged footprint only with a complete, independently supported group."""
from collections import defaultdict
from itertools import combinations

import numpy as np
import pandas as pd
import shapely

from .base import OperatorCategory, OperatorMetadata, OperatorParam, OperatorType, OutputPort, register_operator
from .building_fusion import FusionInputError, _layers, _matches, _model_boundary, _review_score, _iou
from .building_regularize import _collisions
from .geometric_operators import _union_attribute_rows


def _owned(parents, tree, shapes):
    groups = defaultdict(list)
    for row, shape in enumerate(shapes):
        for parent in tree.query(shape):
            if parents[parent].intersection(shape).area > shape.area / 2:
                groups[parent].append(row)
    return groups


def _group_support(parent, rows, support):
    # A different winning pair for each child can conceal contradictory divisions.
    eligible = []
    for key, owned, matches, conflicts in support:
        if len(owned.get(parent, ())) != len(rows):
            continue
        if any(i not in matches or i in conflicts for i in rows):
            continue
        if {matches[i][0] for i in rows} == owned[parent]:
            eligible.append((key, matches))
    best, pair = 0., ''
    for (a, left), (b, right) in combinations(eligible, 2):
        score = 1.
        for i in rows:
            x, sx = left[i]
            y, sy = right[i]
            score = min(score, sx, sy, _iou(x, y, x.intersection(y).area))
        if score > best:
            best, pair = score, a + b
    return best, pair


def _same_extent(parent, parts):
    # A footprint can have a high IoU even after filling an entire courtyard.
    for polygon in shapely.get_parts(parent):
        for ring in polygon.interiors:
            courtyard = shapely.Polygon(ring)
            if any(part.relate_pattern(courtyard, 'T********') for part in parts):
                return False
    if any(parent.intersection(part).area < .8 * part.area for part in parts):
        return False
    combined = shapely.union_all(parts)
    return _iou(parent, combined, parent.intersection(combined).area) >= .8


def building_split(input_gdf, candidates, evidence_a, evidence_b, evidence_c=None):
    frames = [input_gdf, candidates, evidence_a, evidence_b]
    if evidence_c is not None:
        frames.append(evidence_c)
    parents, proposed, *evidence = _layers(frames)
    reserved = {'split_parent', 'split_candidate', 'split_pair', 'split_iou', 'review_reason'}
    required = {'building_decision', 'building_reason', 'building_score', 'building_threshold'}
    if (parents.name != proposed.name or any(reserved.intersection(f.columns) for f in frames[:2])
            or (not candidates.empty and not required.issubset(candidates))):
        raise FusionInputError('schema')
    if _collisions(dict(enumerate(parents.array))):
        raise FusionInputError('split_overlap')

    parent_tree = shapely.STRtree(parents.array)
    candidate_tree = shapely.STRtree(proposed.array)
    groups = _owned(parents.array, parent_tree, proposed.array)
    flagged = {p for p, rows in groups.items() if len(rows) >= 2}
    support = []
    for key, layer in zip('abc', evidence):
        owned = _owned(parents.array, parent_tree, layer.array)
        members = {p: {layer.array[i] for i in rows} for p, rows in owned.items() if len(rows) >= 2}
        flagged.update(members)
        support.append((key, members, *_matches(proposed.array, candidate_tree, layer.array)))
    conflicts = _collisions(dict(enumerate(proposed.array)))
    reasons, replacements = {}, {}
    for p in sorted(flagged):
        rows = groups.get(p, [])
        parent = parents.array[p]
        parts = [proposed.array[i] for i in rows]
        if len(rows) < 2:
            reasons[p] = 'missing_candidates'
        elif any(i in conflicts for i in rows) or any(
                j != p and part.relate_pattern(parents.array[j], 'T********')
                for part in parts for j in parent_tree.query(part)):
            reasons[p] = 'overlap'
        elif any(_review_score(candidates, i) is None for i in rows):
            reasons[p] = 'image_review'
        elif any(shapely.get_num_geometries(part) != 1 or not _model_boundary(part) for part in parts):
            reasons[p] = 'boundary'
        elif not _same_extent(parent, parts):
            reasons[p] = 'extent_change'
        else:
            score, pair = _group_support(p, rows, support)
            if score <= .5:
                reasons[p] = 'missing_support'
            else:
                replacements[p] = (rows, score, pair)

    # Never copy a parent's instance identifier or image score onto its children.
    base = input_gdf.assign(split_parent=np.arange(len(parents)), split_candidate=-1, split_pair='', split_iou=0.)
    result = base.iloc[[p for p in range(len(parents)) if p not in replacements]].copy()
    if replacements:
        selected = [(p, i, score, pair) for p, (rows, score, pair) in replacements.items() for i in rows]
        owners, indices, scores, pairs = zip(*selected)
        children = candidates.iloc[list(indices)].assign(
            split_parent=owners, split_candidate=indices, split_pair=pairs, split_iou=scores)
        for side, other in [(result, children), (children, result)]:
            for field in side.columns.difference(other.columns):
                side[field] = _union_attribute_rows(side[field], range(len(side))).array
        result = pd.concat([result, children], ignore_index=True).sort_values('split_parent', kind='stable')
    review = sorted(reasons)
    return {'result': result.reset_index(drop=True),
            'review': base.iloc[review].assign(review_reason=np.array([reasons[p] for p in review], dtype=object))}


METADATA = OperatorMetadata(
    name='building_split', type=OperatorType.SPATIAL, category=OperatorCategory.VECTOR_PREPARATION,
    description='建筑分栋', brief_description='用多组实例分界核对粘连建筑，整组通过后替换原轮廓。',
    overview='候选子面须全部通过影像复核，且同两组独立分割均支持完整分栋。证据不足时保留原建筑并单列复核。',
    execution_modes=['workflow'], effects=['read'],
    params=[
        OperatorParam(name='input_gdf', type='input', data_type='GeoDataFrame', description='原有不重叠建筑面'),
        OperatorParam(name='candidates', type='input', data_type='GeoDataFrame', description='一组规整并完成影像复核的候选面，含未通过面'),
        *[OperatorParam(name='evidence_' + key, type='input', data_type='GeoDataFrame', required=key != 'c',
                        description='独立分割原始实例面 ' + key.upper()) for key in 'abc'],
    ],
    output_ports=[
        OutputPort(name='result', type='geodataframe', description='保留的原建筑与通过的子面'),
        OutputPort(name='review', type='geodataframe', description='保留原状的疑似粘连建筑与原因', is_default=False),
    ],
    notes=['使用同一投影。仅核对实例分界，不推定产权或实际楼栋归属。'],
    use_cases=['核对粗尺度识别为一栋的相邻屋顶'],
    workflow_example={'id': 'split', 'operator': 'building_split', 'depends_on': ['base', 'fit', 'a', 'b'],
                      'params': {'input_gdf': {'$ref': 'base'}, 'candidates': {'$ref': 'fit'},
                                 'evidence_a': {'$ref': 'a'}, 'evidence_b': {'$ref': 'b'}}},
)
OPERATORS = dict([register_operator(METADATA, building_split)])
