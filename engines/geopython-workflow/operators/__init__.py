"""
GeoPython Workflow 算子模块

提供空间与非空间算子，支持：
- 数据 I/O、几何处理、空间关系分析
- 属性计算、数据筛选、统计分析
模块化重构后的算子按功能分类管理。
"""

from .base import OperatorMetadata, OperatorParam, OperatorCategory, OperatorType, OutputPort

# 导入所有空间算子实现
from .io_operators import load, save
from .geometric_operators import (
    buffer, intersection, union, centroid, representative_point, difference,
    simplify, convex_hull, minimum_rotated_rectangle, envelope, dissolve, split_multipart, extract_vertices, polygonize, extract_polygon_rings, check_geometry, repair_geometry, snap_geometry, snap_line_endpoints, extend_line_endpoints,
    check_polygon_overlap, check_polygon_adjacency, check_polygon_gap, check_dangling_points, check_line_proximity, check_line_overlap
)
from .tree_crowns import OPERATORS as TREE_OPERATORS
from .building_fusion import building_fusion, OPERATORS as FUSION_OPERATORS
from .building_split import OPERATORS as SPLIT_OPERATORS
from .building_elevation_align import OPERATORS as ELEVATION_ALIGN_OPERATORS
from .building_roof_parts import OPERATORS as ROOF_PART_OPERATORS
from .building_roofs import OPERATORS as ROOF_OPERATORS
from .building_roof_sections import OPERATORS as ROOF_SECTION_OPERATORS
from .building_regularize import building_regularize, OPERATORS as BUILDING_OPERATORS
from .building_review_merge import OPERATORS as BUILDING_REVIEW_OPERATORS
from .spatial_relations import contains, intersects, distance_to
from .properties_operators import get_area, get_length, get_bounds
from .format_operators import load_from_wkt, export_to_wkt
from .spatial_transform_operators import crs_to_projjson, vector_reproject
from .raster_operators import build_raster_mosaic
from .raster_compute import OPERATORS as RASTER_COMPUTE_OPERATORS
from .raster_band_recommendation import OPERATORS as RASTER_BAND_RECOMMENDATION_OPERATORS
from .vector_tile_operators import vector_to_pmtiles
from .gdal_vector_dataset import OPERATORS as GDAL_VECTOR_DATASET_OPERATORS
from .orc_table import OPERATORS as ORC_TABLE_OPERATORS
from .feather_table import OPERATORS as FEATHER_TABLE_OPERATORS
from .netcdf import OPERATORS as NETCDF_OPERATORS
from .grib import OPERATORS as GRIB_OPERATORS
from .data_operations import (
    clip, voronoi, split_by_area,
    batch_buffer
)

# 导入所有非空间算子实现
from .attribute_operators import (
    add_field, calculate_field, rename_fields, drop_fields,
    type_cast, fill_null, normalize_field, encode_categorical, bin_field
)
from .filter_operators import (
    filter_by_attribute, sort_by_field, select_top_n, drop_duplicates,
    sample, filter_by_geometry_type, drop_null_geometry, random_split
)

# 导入所有算子元数据
from .io_operators import OPERATORS as IO_OPERATORS
from .geometric_operators import OPERATORS as GEOMETRIC_OPERATORS
from .spatial_relations import OPERATORS as SPATIAL_OPERATORS
from .properties_operators import OPERATORS as PROPERTIES_OPERATORS
from .format_operators import OPERATORS as FORMAT_OPERATORS
from .spatial_transform_operators import OPERATORS as SPATIAL_TRANSFORM_OPERATORS
from .raster_operators import OPERATORS as RASTER_OPERATORS
from .vector_tile_operators import OPERATORS as VECTOR_TILE_OPERATORS
from .data_operations import OPERATORS as DATA_OPERATORS
from .attribute_operators import OPERATORS as ATTRIBUTE_OPERATORS
from .filter_operators import OPERATORS as FILTER_OPERATORS

# 合并所有算子元数据
OPERATORS = {}
for ops_dict in [
    IO_OPERATORS,
    GEOMETRIC_OPERATORS,
    BUILDING_OPERATORS,
    BUILDING_REVIEW_OPERATORS,
    FUSION_OPERATORS,
    SPLIT_OPERATORS,
    ROOF_SECTION_OPERATORS,
    ELEVATION_ALIGN_OPERATORS,
    ROOF_OPERATORS,
    ROOF_PART_OPERATORS,
    TREE_OPERATORS,
    SPATIAL_OPERATORS,
    PROPERTIES_OPERATORS,
    FORMAT_OPERATORS,
    SPATIAL_TRANSFORM_OPERATORS,
    RASTER_OPERATORS,
    RASTER_COMPUTE_OPERATORS,
    RASTER_BAND_RECOMMENDATION_OPERATORS,
    VECTOR_TILE_OPERATORS,
    GDAL_VECTOR_DATASET_OPERATORS,
    ORC_TABLE_OPERATORS,
    FEATHER_TABLE_OPERATORS,
    NETCDF_OPERATORS,
    GRIB_OPERATORS,
    DATA_OPERATORS,
    ATTRIBUTE_OPERATORS,
    FILTER_OPERATORS
]:
    OPERATORS.update(ops_dict)


def get_operator(operator_name: str):
    """获取算子函数"""
    if operator_name not in OPERATORS:
        raise ValueError(f"Unknown operator: {operator_name}")
    return OPERATORS[operator_name]['function']


def list_operators():
    """
    列出所有算子 - 返回符合统一标准的算子元数据列表
    """
    operators_list = []

    # Python类型到标准类型的映射
    type_mapping = {
        'float': 'float',
        'int': 'integer',
        'bool': 'boolean',
        'str': 'string',
        'string': 'string',
        'object': 'object',
        'dict': 'object',
        'DataFrame': 'object',
        'dataframe': 'object',
        'geodataframe': 'object',
        'GeoDataFrame': 'object',
        'list[float]': 'array',
        'list[list[float]]': 'array',
        'list[str]': 'array',
        'list[str|null]': 'array',
        'list[int]': 'array',
        'list[dict]': 'array',
        'list[raster]': 'array',
        'raster': 'raster',
    }

    category_order = {category.value: index for index, category in enumerate(OperatorCategory)}
    for name, meta in sorted(OPERATORS.items(), key=lambda item: category_order[tuple(item[1]["category_path"])]):
        # 使用内部 param_schema 生成 addp.workflow/v1 参数元数据
        parameters = []
        if 'param_schema' in meta:
            for param in meta['param_schema']:
                # param 已经是字典（来自 to_runtime_dict()），直接使用
                param_meta = {
                    "name": param['name'],
                    "type": type_mapping.get(param['type'], 'string'),
                    "param_type": param.get('param_type', 'param'),
                    "required": param.get('required', True),
                    "description": param.get('description', '')
                }

                # 数组类型需要指定item_type
                if param['type'] in ['list[float]', 'list[str]', 'list[int]', 'list[dict]', 'list[raster]', 'list[list[float]]']:
                    param_meta["item_type"] = {'list[list[float]]': 'array', 'list[float]': 'float', 'list[str]': 'string', 'list[int]': 'integer', 'list[dict]': 'object', 'list[raster]': 'raster'}[param['type']]

                if param.get('enum'):
                    param_meta["enum"] = param['enum']
                if param.get('default') is not None:
                    param_meta["default"] = param['default']
                if param.get('notes'):
                    param_meta["notes"] = param['notes']

                # 添加依赖和条件显示字段（如果存在）
                if param.get('depends_on'):
                    param_meta["depends_on"] = param['depends_on']
                if param.get('show_when'):
                    param_meta["show_when"] = param['show_when']

                parameters.append(param_meta)

        # 处理输出端口
        if 'output_ports' in meta:
            # 多输出算子：使用自定义端口定义
            output_ports = meta['output_ports']
        else:
            # 单输出算子：自动生成 default 端口
            output_ports = [{
                "name": "default",
                "type": "geodataframe",
                "description": f"{meta['description']}结果",
                "is_default": True
            }]

        # 构建标准化的算子元数据
        operator = {
            "id": name,
            "name": name,
            "display_name": meta['description'],
            "type": meta.get('type', 'general'),  # 从元数据读取类型，默认为 general
            "engine_type": "geopython_workflow",
            "category": meta['category'],
            "category_path": meta['category_path'],
            "description": meta['description'],
            "execution_modes": meta['execution_modes'],
            "effects": meta['effects'],
            "parameters": parameters,
            "inputs": [p['type'] for p in parameters if p['param_type'] == 'input'],
            "output_ports": output_ports
        }

        # 添加简要描述 (如果存在)
        if 'brief_description' in meta:
            operator['brief_description'] = meta['brief_description']

        # 添加详细描述 (如果存在)
        if 'detailed_description' in meta:
            detailed_description = dict(meta['detailed_description'])
            workflow_example = detailed_description.get('workflow_example')
            if isinstance(workflow_example, dict) and isinstance(workflow_example.get('params'), dict):
                workflow_example = dict(workflow_example)
                detailed_description['workflow_example'] = workflow_example
            operator['detailed_description'] = detailed_description

        if 'attributes' in meta:
            operator['attributes'] = meta['attributes']

        operators_list.append(operator)

    return operators_list


__all__ = [
    # 核心接口
    'OPERATORS',
    'get_operator',
    'list_operators',

    # 基础类型
    'OperatorMetadata',
    'OperatorParam',
    'OperatorCategory',
    'OperatorType',
    'OutputPort',

    # I/O 算子
    'load',
    'save',

    # 几何处理算子
    'buffer',
    'intersection',
    'union',
    'centroid',
    'representative_point',
    'difference',
    'simplify', 'building_regularize',
    'convex_hull',
    'minimum_rotated_rectangle',
    'envelope',
    'split_multipart',
    'extract_vertices',
    'polygonize',
    'extract_polygon_rings',
    'check_geometry',
    'repair_geometry',
    'snap_geometry',
    'snap_line_endpoints',
    'extend_line_endpoints',
    'check_polygon_overlap',
    'check_polygon_adjacency',
    'check_polygon_gap',
    'check_dangling_points',
    'check_line_overlap',

    # 空间关系算子
    'contains',
    'intersects',
    'distance_to',

    # 几何属性算子
    'get_area',
    'get_length',
    'get_bounds',

    # 格式转换算子
    'load_from_wkt',
    'export_to_wkt',
    'crs_to_projjson',
    'vector_reproject',
    'build_raster_mosaic',

    # 数据操作算子
    'clip',
    'voronoi',
    'split_by_area',
    'dissolve',
    'batch_buffer',

    # 属性计算算子
    'add_field',
    'calculate_field',
    'rename_fields',
    'drop_fields',
    'type_cast',
    'fill_null',
    'normalize_field',
    'encode_categorical',
    'bin_field',

    # 数据筛选算子
    'filter_by_attribute',
    'sort_by_field',
    'select_top_n',
    'drop_duplicates',
    'sample',
    'filter_by_geometry_type',
    'drop_null_geometry',
    'random_split',
]
