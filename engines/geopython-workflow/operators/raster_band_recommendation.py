"""Explainable, full-domain OIF recommendations for three data bands."""

import itertools
import math
from fractions import Fraction

import numpy as np
from osgeo import gdal

from .base import OperatorCategory, OperatorMetadata, OperatorParam, OperatorType, OutputPort, register_operator
from .raster_compute import _band, _blocks, _dyadic_units, _open, _sqrt_fraction


def _exact_band(values, limit):
    """Integer units and binary scale for one band's common valid pixels."""
    integral = np.issubdtype(values.dtype, np.integer)
    if (max(abs(values.min().item()), abs(values.max().item())) <= limit
            and (integral or np.equal(values, np.trunc(values)).all())):
        return values.astype(np.int64, copy=False), 0
    if integral:
        return values.astype(object), 0
    return _dyadic_units(values.astype(np.float64, copy=False))


def _joint_moments(dataset, bands):
    """Accumulate exact sums/products on one common domain, including constants."""
    size = len(bands)
    totals = [Fraction(0)] * size
    products = [[Fraction(0)] * size for _ in bands]
    count = 0
    batch = 8192
    for _, _, arrays, masks in _blocks(dataset, bands, native=True):
        common = np.logical_and.reduce(masks)
        n = int(common.sum())
        if not n:
            continue
        count += n
        # Bound every partial dot product before using the Int64 path. Limit
        # temporary arbitrary-precision vectors for wide exponents / 16 bands.
        selected = [a[common] for a in arrays]
        for start in range(0, n, batch):
            limit = math.isqrt((2**63 - 1) // min(batch, n - start))
            vectors = [_exact_band(a[start:start + batch], limit) for a in selected]
            for i, (left, shift) in enumerate(vectors):
                totals[i] += Fraction(int(left.sum()), 1 << shift)
                for j in range(i, size):
                    right, other_shift = vectors[j]
                    products[i][j] += Fraction(int(left @ right), 1 << (shift + other_shift))
    if count < 2:
        raise ValueError('OIF requires at least two common valid pixels')
    # n² times the population covariance. The common factor cancels in r.
    for i in range(size):
        for j in range(i, size):
            products[i][j] = count * products[i][j] - totals[i] * totals[j]
    return count, totals, products


def _score(standard_deviations, correlation_sum):
    try:
        return float(sum(map(Fraction, standard_deviations)) / correlation_sum)
    except OverflowError as exc:
        raise ValueError('OIF score is not representable as a finite Float64 value') from exc


def raster_recommend_band_combination(input_raster, bands):
    if not isinstance(bands, list) or not 3 <= len(bands) <= 16:
        raise ValueError('OIF bands must be a list of 3 to 16 unique data band indices')
    if any(isinstance(index, bool) or not isinstance(index, int) for index in bands):
        raise ValueError('OIF bands must contain integer one-based data band indices')
    if len(set(bands)) != len(bands):
        raise ValueError('OIF bands must not contain duplicate indices')
    bands = sorted(bands)
    dataset = _open(input_raster)
    for index in bands:
        if _band(dataset, index).GetColorInterpretation() == gdal.GCI_AlphaBand:
            raise ValueError('OIF candidate bands must not include alpha')
    for index in range(1, dataset.RasterCount + 1):
        candidate = dataset.GetRasterBand(index)
        if candidate.GetColorInterpretation() == gdal.GCI_AlphaBand and gdal.DataTypeIsComplex(candidate.DataType):
            raise ValueError('OIF complex alpha is not supported')

    size = len(bands)
    count, totals, covariance = _joint_moments(dataset, bands)
    diagonal = [covariance[i][i] for i in range(size)]
    constants = [value == 0 for value in diagonal]
    if constants.count(False) < 3:
        raise ValueError('OIF has no scorable three-band combination: fewer than three nonconstant bands')

    statistics = []
    for index, band in enumerate(bands):
        stddev = _sqrt_fraction(diagonal[index] / (count * count), error=lambda: ValueError(
            'OIF nonzero standard deviation is not representable as Float64'))
        statistics.append({'band': band, 'mean': float(totals[index] / count), 'stddev': stddev,
                           'score_status': 'zero_variance' if constants[index] else 'eligible'})

    correlations = [[None] * size for _ in bands]
    for i in range(size):
        if constants[i]:
            continue
        correlations[i][i] = 1.0
        for j in range(i + 1, size):
            if constants[j]:
                continue
            cross = covariance[i][j]
            squared = cross * cross / (diagonal[i] * diagonal[j])
            if squared > 1:
                raise ValueError('OIF correlation lies outside its mathematical range')
            magnitude = _sqrt_fraction(squared, error=lambda: ValueError(
                'OIF correlation is not representable as a finite Float64 value'))
            correlations[i][j] = correlations[j][i] = -magnitude if cross < 0 else magnitude

    rankings, excluded = [], []
    for indices in itertools.combinations(range(size), 3):
        combination = [bands[index] for index in indices]
        if any(constants[index] for index in indices):
            excluded.append({'bands': combination, 'reason': 'zero_variance'})
            continue
        denominator = sum(Fraction(abs(correlations[i][j])) for i, j in itertools.combinations(indices, 2))
        status = 'unbounded' if denominator == 0 else 'finite'
        score = None if denominator == 0 else _score([statistics[index]['stddev'] for index in indices], denominator)
        rankings.append({'bands': combination, 'score_status': status, 'score': score})
    rankings.sort(key=lambda row: (row['score_status'] != 'unbounded', -(row['score'] or 0), row['bands']))
    for rank, row in enumerate(rankings, 1):
        row['rank'] = rank
    return {'method': 'oif', 'strategy': 'full', 'value_domain': 'stored', 'candidate_bands': bands,
            'common_valid_count': count, 'common_invalid_count': dataset.RasterXSize * dataset.RasterYSize - count,
            'band_statistics': statistics, 'correlation_matrix': correlations, 'rankings': rankings,
            'excluded_combinations': excluded, 'recommended_bands': rankings[0]['bands'].copy()}


_METADATA = OperatorMetadata(
    name='raster_recommend_band_combination', type=OperatorType.SPATIAL,
    category=OperatorCategory.RASTER_STATISTICS, description='栅格三波段组合推荐（OIF）',
    brief_description='按共同有效像元的总体标准差与相关性推荐三波段集合，不分配 RGB 通道',
    overview='全量分块计算全部候选共同有效像元的 OIF 评分，返回可解释排名和推荐集合，不代表专题识别最优。',
    params=[OperatorParam(name='input_raster', data_type='raster', type='input', description='当前工作流的栅格输入'),
            OperatorParam(name='bands', data_type='list[int]', type='param', description='显式选择 3–16 个互不重复的一基数据波段，不能包含 alpha')],
    output_ports=[OutputPort(name='default', type='object', description='共同域统计、相关矩阵、OIF 排名及推荐三波段集合')],
    execution_modes=['workflow'], effects=['read'], attributes={'resource_groups': ['raster']},
    use_cases=['多光谱三波段组合统计建议', '显式选波段前比较信息差异与冗余'],
    notes=['使用全部候选共同有效像元和原始存储值，不隐式应用 scale/offset',
           '零方差候选排除评分；无界评分以 null 和 unbounded 表达，不输出 Infinity',
           '推荐集合不指定 RGB 通道，不生成影像，不保证专题识别效果'],
    workflow_example={'operator': 'raster_recommend_band_combination',
                      'params': {'input_raster': {'$ref': 'source'}, 'bands': [1, 2, 3]}})

OPERATORS = dict([register_operator(_METADATA, raster_recommend_band_combination)])
