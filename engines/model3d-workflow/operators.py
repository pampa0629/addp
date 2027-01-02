from __future__ import annotations

import os
import copy
import json
import logging
import shutil
import struct
import subprocess
import sys
import tempfile
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Callable
from urllib.parse import urlparse

import aerial_model
import building_facade
import building_model
import building_roof
import building_texture
import glb_viewer
import gim_reader
import scene_compose
import scene_polygons
import vehicle_model
import tree_model
import road_model
import terrain_model
import photogrammetry
from exchange_model import validate_source
from fbx_model import stage_fbx_source
from gltf_model import validate_source as validate_gltf_source, has_used_textures, prepare_converter_source
from glb_validation import read_glb as _read_glb, validate_glb
from max_converter import conversion_options

from addp_common.workflow_access import (
    workflow_subprocess_environment,
    publish_target_directory,
    publish_target_file,
    require_access_plan,
    require_source_plan,
    source_format as plan_source_format,
    stage_source_directory,
    stage_source_file,
    target_name,
)


ENGINE_TYPE = "model3d_workflow"
ENGINE_ROOT = Path(__file__).resolve().parent
CONVERTER_ENV = "MODEL3D_CONVERTER_BIN"
MESH_CONVERTER_ENV = "MODEL3D_MESH_CONVERTER_BIN"
IFC_CONVERTER_ENV = "MODEL3D_IFC_CONVERTER_BIN"
GAUSSIAN_SPLAT_CONVERTER_SCRIPT = str(ENGINE_ROOT / "create_ksplat.mjs")
GAUSSIAN_SPLAT_NODE_ENV = "MODEL3D_GAUSSIAN_SPLAT_NODE_BIN"
SKP_CONVERTER_SCRIPT = str(ENGINE_ROOT / "skp_converter.py")
MAX_CONVERTER_SCRIPT = str(ENGINE_ROOT / "max_converter.py")
BLENDER_ENV = "MODEL3D_BLENDER_BIN"
MAX_ADDON_ENV = "MODEL3D_MAX_ADDON_PATH"
TILE_EXTENSIONS = {".b3dm", ".i3dm", ".pnts", ".cmpt", ".glb", ".gltf"}
TILESET_REF = "tileset.json"


_TWO_FILE_MODELS = {
    "building_texture": ("image", "tiff", building_texture.texture_scene),
    "scene_compose": ("layer", "glb", scene_compose.compose),
    "building_roof_reconstruct": ("roof", "geojson", building_roof.reconstruct),
    "terrain_model": ("dtm", "tiff", terrain_model.build_scene),
    "building_ground": ("terrain", "glb", terrain_model.ground_buildings),
    "road_drape": ("terrain", "glb", terrain_model.drape_roads),
    "tree_ground": ("terrain", "glb", terrain_model.ground_trees),
}


class ConverterError(Exception):
    def __init__(
        self,
        error_code: str,
        message: str,
        *,
        details: str | None = None,
        http_status: int = 400,
    ) -> None:
        super().__init__(message)
        self.error_code = error_code
        self.message = message
        self.details = details
        self.http_status = http_status


@dataclass
class CommandResult:
    returncode: int
    stdout: str = ""
    stderr: str = ""


CommandRunner = Callable[[list[str], int | None], CommandResult]


def converter_dependencies(env: dict[str, str] | None = None) -> dict[str, Any]:
    """Local tools required by the complete advertised conversion catalog."""
    from addp_common.workflow_runtime.health import health_dependency

    values = env if env is not None else os.environ
    blender = _text(values.get(BLENDER_ENV))
    max_addon = _text(values.get(MAX_ADDON_ENV))
    checks = {
        "glb_viewer": glb_viewer.available(),
        "osgb_converter": _executable_available(_converter_bin(env)),
        "assimp": _executable_available(_mesh_converter_bin(env)),
        "ifcconvert": _executable_available(_ifc_converter_bin(env)),
        "gaussian_splat_converter": _gaussian_splat_converter_available(_gaussian_splat_node_bin(env)),
        "blender_max": _executable_available(blender) and Path(max_addon).is_absolute() and Path(max_addon, "import_max.py").is_file(),
    }
    dependencies = {name: health_dependency(available, details="" if available else f"{name} is unavailable")
                    for name, available in checks.items()}
    photogrammetry_ready = photogrammetry.available(values)
    dependencies["photogrammetry"] = health_dependency(
        photogrammetry_ready,
        required=False,
        details="" if photogrammetry_ready else "COLMAP/OpenMVS photogrammetry toolchain is not configured",
    )
    return dependencies


def list_operators(language: str = "zh-cn") -> list[dict[str, Any]]:
    operators = [
        {
            "id": "osgb_to_glb",
            "name": "osgb_to_glb",
            "display_name": "OSGB 转 GLB",
            "engine_type": ENGINE_TYPE,
            "category": "三维模型转换",
            "category_path": ["三维模型转换", "快显"],
            "description": "将单个 OSGB 文件转换为前端可快速预览的 GLB artifact。",
            "execution_modes": ["workflow", "direct"],
            "effects": ["read", "write"],
            "parameters": [
                {
                    "name": "access_plan",
                    "type": "object",
                    "required": True,
                    "description": "源 OSGB 与目标 GLB 的 addp.workflow.access-plan/v1 访问计划。",
                },
                {
                    "name": "options",
                    "type": "object",
                    "required": False,
                    "description": "转换器私有选项，第一版透传给运行时审计，不拼接为命令参数。",
                },
            ],
            "output_ports": [
                {
                    "name": "result",
                    "type": "object",
                    "description": "GLB artifact 的对象引用、大小、发布结果和转换器信息。",
                    "is_default": True,
                }
            ],
        },
        {
            "id": "gltf_to_glb",
            "name": "gltf_to_glb",
            "display_name": "glTF 转 GLB",
            "engine_type": ENGINE_TYPE,
            "category": "三维模型转换",
            "category_path": ["三维模型转换", "快显"],
            "description": "将 glTF 多资源模型打包为前端可快速预览的 GLB artifact。",
            "execution_modes": ["workflow", "direct"],
            "effects": ["read", "write"],
            "parameters": [
                {
                    "name": "access_plan",
                    "type": "object",
                    "required": True,
                    "description": "源 glTF 数据集与目标 GLB 的 addp.workflow.access-plan/v1 访问计划。",
                },
                {
                    "name": "options",
                    "type": "object",
                    "required": False,
                    "description": "转换器私有选项，第一版透传给运行时审计，不拼接为命令参数。",
                },
            ],
            "output_ports": [
                {
                    "name": "result",
                    "type": "object",
                    "description": "GLB artifact 的对象引用、大小、发布结果和转换器信息。",
                    "is_default": True,
                }
            ],
        },
        {
            "id": "fbx_to_glb",
            "name": "fbx_to_glb",
            "display_name": "FBX 转 GLB",
            "engine_type": ENGINE_TYPE,
            "category": "三维模型转换",
            "category_path": ["三维模型转换", "快显"],
            "description": "将 Binary 7400 静态无贴图 FBX 单文件模型转换为 GLB artifact；其他版本、动画和外部资源明确拒绝。",
            "execution_modes": ["workflow", "direct"],
            "effects": ["read", "write"],
            "parameters": [
                {
                    "name": "access_plan",
                    "type": "object",
                    "required": True,
                    "description": "源 FBX 与目标 GLB 的 addp.workflow.access-plan/v1 访问计划。",
                },
                {
                    "name": "options",
                    "type": "object",
                    "required": False,
                    "description": "转换器私有选项，第一版透传给运行时审计，不拼接为命令参数。",
                },
            ],
            "output_ports": [
                {
                    "name": "result",
                    "type": "object",
                    "description": "GLB artifact 的对象引用、大小、发布结果和转换器信息。",
                    "is_default": True,
                }
            ],
        },
        {
            "id": "obj_to_glb",
            "name": "obj_to_glb",
            "display_name": "OBJ 转 GLB",
            "engine_type": ENGINE_TYPE,
            "category": "三维模型转换",
            "category_path": ["三维模型转换", "快显"],
            "description": "将 OBJ 单体网格模型转换为前端可快速预览的 GLB artifact。",
            "execution_modes": ["workflow", "direct"],
            "effects": ["read", "write"],
            "parameters": [
                {
                    "name": "access_plan",
                    "type": "object",
                    "required": True,
                    "description": "源 OBJ 数据集与目标 GLB 的 addp.workflow.access-plan/v1 访问计划。",
                },
                {
                    "name": "options",
                    "type": "object",
                    "required": False,
                    "description": "转换器私有选项，第一版透传给运行时审计，不拼接为命令参数。",
                },
            ],
            "output_ports": [
                {
                    "name": "result",
                    "type": "object",
                    "description": "GLB artifact 的对象引用、大小、发布结果和转换器信息。",
                    "is_default": True,
                }
            ],
        },
        {
            "id": "stl_to_glb",
            "name": "stl_to_glb",
            "display_name": "STL 转 GLB",
            "engine_type": ENGINE_TYPE,
            "category": "三维模型转换",
            "category_path": ["三维模型转换", "快显"],
            "description": "将 STL 单体网格模型转换为前端可快速预览的 GLB artifact。",
            "execution_modes": ["workflow", "direct"],
            "effects": ["read", "write"],
            "parameters": [
                {
                    "name": "access_plan",
                    "type": "object",
                    "required": True,
                    "description": "源 STL 与目标 GLB 的 addp.workflow.access-plan/v1 访问计划。",
                },
                {
                    "name": "options",
                    "type": "object",
                    "required": False,
                    "description": "转换器私有选项，第一版透传给运行时审计，不拼接为命令参数。",
                },
            ],
            "output_ports": [
                {
                    "name": "result",
                    "type": "object",
                    "description": "GLB artifact 的对象引用、大小、发布结果和转换器信息。",
                    "is_default": True,
                }
            ],
        },
        {
            "id": "ifc_to_glb",
            "name": "ifc_to_glb",
            "display_name": "IFC 转 GLB",
            "engine_type": ENGINE_TYPE,
            "category": "三维模型转换",
            "category_path": ["三维模型转换", "快显"],
            "description": "将 IFC BIM 模型通过 IfcConvert 转换为前端可快速预览的 GLB artifact。",
            "execution_modes": ["workflow", "direct"],
            "effects": ["read", "write"],
            "parameters": [
                {
                    "name": "access_plan",
                    "type": "object",
                    "required": True,
                    "description": "源 IFC 与目标 GLB 的 addp.workflow.access-plan/v1 访问计划。",
                },
                {
                    "name": "options",
                    "type": "object",
                    "required": False,
                    "description": "转换选项，第一版支持 center_model 控制是否将模型居中。",
                },
            ],
            "output_ports": [
                {
                    "name": "result",
                    "type": "object",
                    "description": "GLB artifact 的对象引用、大小、发布结果和 IfcConvert 转换摘要。",
                    "is_default": True,
                }
            ],
        },
        {
            "id": "osgb_scene_to_3dtiles",
            "name": "osgb_scene_to_3dtiles",
            "display_name": "OSGB Scene 转 3D Tiles",
            "engine_type": ENGINE_TYPE,
            "category": "三维模型转换",
            "category_path": ["三维模型转换", "倾斜摄影"],
            "description": "将一套 OSGB 倾斜摄影数据集转换为前端高效预览的 3D Tiles 数据集。",
            "execution_modes": ["workflow", "direct"],
            "effects": ["read", "write"],
            "parameters": [
                {
                    "name": "access_plan",
                    "type": "object",
                    "required": True,
                    "description": "OSGB Scene 源目录和 3D Tiles 目标目录的本地访问计划。",
                },
                {
                    "name": "tiles",
                    "type": "object",
                    "required": False,
                    "description": "目标瓦片格式信息。",
                },
                {
                    "name": "options",
                    "type": "object",
                    "required": False,
                    "description": "转换器私有选项，第一版透传给运行时审计，不拼接为命令参数。",
                },
            ],
            "output_ports": [
                {
                    "name": "result",
                    "type": "object",
                    "description": "3D Tiles 数据集的 tileset 引用、瓦片数量和转换器信息。",
                    "is_default": True,
                }
            ],
        },
        {
            "id": "gaussian_splat_to_ksplat",
            "name": "gaussian_splat_to_ksplat",
            "display_name": "Gaussian Splat 转 KSplat",
            "engine_type": ENGINE_TYPE,
            "category": "三维模型转换",
            "category_path": ["三维模型转换", "高斯泼溅"],
            "description": "将 Gaussian Splat PLY / SPLAT 转换并持久化为 KSplat。",
            "execution_modes": ["workflow", "direct"],
            "effects": ["read", "write"],
            "parameters": [
                {
                    "name": "access_plan",
                    "type": "object",
                    "required": True,
                    "description": "高斯泼溅源与目标 KSplat 的 addp.workflow.access-plan/v1 访问计划。",
                },
                {
                    "name": "options",
                    "type": "object",
                    "required": False,
                    "description": "转换器私有选项，支持 compression_level、alpha_threshold 和 spherical_harmonics_degree。",
                },
            ],
            "output_ports": [
                {
                    "name": "result",
                    "type": "object",
                    "description": "KSplat artifact 的对象引用、大小、发布结果和转换器信息。",
                    "is_default": True,
                }
            ],
        },
    ]
    # The static exchange formats use the existing mesh operator contract.
    template = next(op for op in operators if op["name"] == "stl_to_glb")
    for source_format in ("dae", "3ds", "skp", "max"):
        op = copy.deepcopy(template)
        op["id"] = op["name"] = f"{source_format}_to_glb"
        op["display_name"] = f"{source_format.upper()} 转 GLB"
        op["description"] = f"将 {source_format.upper()} 静态网格与 PNG/JPEG 漫反射贴图转换为自包含 GLB。"
        op["parameters"][0]["description"] = "源模型资源目录与目标 GLB 的 addp.workflow.access-plan/v1 访问计划。"
        if source_format == "skp":
            op["description"] = "将 SketchUp 静态网格、组件变换和内嵌贴图转换为自包含 GLB。"
            op["parameters"][0]["description"] = "源 SKP 单文件与目标 GLB 的 addp.workflow.access-plan/v1 访问计划。"
        if source_format == "max":
            op["description"] = "将 MAX 静态网格转换为自包含 GLB；无法识别单位且未选择时默认米。"
            op["parameters"][0]["description"] = "源 MAX 文件（外部贴图需目录输入）与目标 GLB 的 addp.workflow.access-plan/v1 访问计划。"
            op["parameters"][1]["description"] = "source_unit 可选 mm/cm/m/km/in/ft/mi，缺省米；texture_files 显式映射 bitmap 引用到源目录内的相对图片路径。"
        operators.insert(-2, op)
    operators.append({
        "id": "building_extrude", "name": "building_extrude",
        "display_name": "建筑轮廓拉伸建模", "engine_type": ENGINE_TYPE,
        "category": "三维建模", "category_path": ["三维建模", "建筑"],
        "description": "将 GeoJSON 建筑面按固定高度、高度字段、楼层数或受限的轮廓启发式高度拉伸为 GLB，保留内孔。",
        "execution_modes": ["workflow"], "effects": ["read", "write"],
        "parameters": [
            {"name": "access_plan", "type": "object", "required": True,
             "description": "源 GeoJSON 和新建 GLB 的访问计划。"},
            {"name": "options", "type": "object", "required": False,
             "description": "建筑高度、楼层、height_strategy（fixed、attribute、floors 或 footprint_heuristic）、最小面积及可选的立面样式字段。"},
        ],
        "output_ports": [{"name": "result", "type": "object", "is_default": True,
                          "description": "GLB 发布结果、建模要素数、面积与定位信息。"}],
    })
    operators.append({
        "id": "building_texture", "name": "building_texture",
        "display_name": "建筑屋顶影像贴图", "engine_type": ENGINE_TYPE,
        "category": "三维建模", "category_path": ["三维建模", "建筑"],
        "description": "按投影坐标将 RGB GeoTIFF 贴到建筑拉伸模型的屋顶；可选生成带窗格变化的程序立面纹理。",
        "execution_modes": ["workflow"], "effects": ["read", "write"],
        "parameters": [
            {"name": "access_plan", "type": "object", "required": True,
             "description": "建筑拉伸 GLB 和新建 GLB 的访问计划。"},
            {"name": "image_access_plan", "type": "object", "required": True,
             "description": "单文件 GeoTIFF 的只读访问计划。"},
            {"name": "options", "type": "object", "required": False,
             "description": "wall_texture 可选 solid（默认素色）或 procedural（生成程序立面纹理）。"},
        ],
        "output_ports": [{"name": "result", "type": "object", "is_default": True,
                          "description": "嵌入屋顶纹理的 GLB 发布结果与定位信息。"}],
    })
    operators.append({
        "id": "building_facade", "name": "building_facade",
        "display_name": "建筑示意立面", "engine_type": ENGINE_TYPE,
        "category": "三维建模", "category_path": ["三维建模", "建筑"],
        "description": "按墙宽和高度生成示意立面，可结合逐栋样式、建筑形态与屋顶影像配色。",
        "execution_modes": ["workflow"], "effects": ["read", "write"],
        "parameters": [
            {"name": "access_plan", "type": "object", "required": True,
             "description": "拉伸或屋顶贴图模型及新建 GLB 的访问计划。"},
            {"name": "options", "type": "object", "required": False,
             "description": "示意立面样式、参考层高和开间宽度。"},
        ],
        "output_ports": [{"name": "result", "type": "object", "is_default": True,
                          "description": "GLB 发布结果、示意材质参数及贴图墙面数量。"}],
    })

    def tr(zh, en):
        return en if language == "en" else zh

    group = tr("三维建模", "3D modeling")
    operators.append({
        "id": "building_roof_reconstruct", "name": "building_roof_reconstruct",
        "display_name": tr("建筑屋面重建", "Building roof reconstruction"), "engine_type": ENGINE_TYPE,
        "category": group, "category_path": [group, tr("建筑", "Buildings")],
        "description": tr("按高程拟合结果重建已贴图立面模型中的屋面，复核项保留原模型。", "Rebuild fitted roofs on a textured facade model and keep buildings requiring review."),
        "execution_modes": ["workflow"], "effects": ["read", "write"],
        "parameters": [
            {"name": "access_plan", "type": "object", "required": True,
             "description": tr("建筑立面 GLB 和新建 GLB 的访问计划。", "Access plan for a facade GLB and a new GLB.")},
            {"name": "roof_access_plan", "type": "object", "required": True,
             "description": tr("同批建筑屋面结果 GeoJSON 的只读访问计划。", "Read-only plan for the corresponding roof GeoJSON.")},
        ],
        "output_ports": [{"name": "result", "type": "object", "is_default": True,
                          "description": tr("重建 GLB 发布结果、拟合及保留数量。", "Published GLB and reconstructed and retained building counts.")}],
    })
    for name, title, category, description in [
        ("terrain_model", tr("航片地形建模", "Textured terrain"), tr("场景", "Scenes"),
         tr("用同投影的地面高程生成起伏航片底图。", "Fit an aerial GLB to a ground elevation raster in the same UTM projection.")),
        ("building_ground", tr("建筑贴地", "Ground buildings"), tr("建筑", "Buildings"),
         tr("延伸基脚至地形以下，保留拟合屋面高程。", "Extend foundations below terrain while preserving fitted roof elevations.")),
        ("road_drape", tr("道路贴地", "Drape roads"), tr("道路", "Roads"),
         tr("沿地形裁切道路实体的顶面并贴上航片纹理。", "Clip road tops to terrain faces and map the aerial texture.")),
        ("tree_ground", tr("树木贴地", "Ground trees"), tr("树木", "Trees"),
         tr("按树干底部地形高程竖直安放树木。", "Place upright trees by sampling terrain beneath their trunks.")),
    ]:
        port = _TWO_FILE_MODELS[name][0]
        secondary = (tr("地面高程 GeoTIFF 只读访问计划。", "Read-only DTM GeoTIFF plan.") if port == "dtm"
                     else tr("独立地形 GLB 只读访问计划。", "Read-only standalone terrain GLB plan."))
        operators.append({
            "id": name, "name": name, "engine_type": ENGINE_TYPE, "display_name": title,
            "category": group, "category_path": [group, category], "description": description,
            "execution_modes": ["workflow"], "effects": ["read", "write"],
            "parameters": [
                {"name": "access_plan", "type": "object", "required": True,
                 "description": tr("输入 GLB 和新建 GLB 的访问计划。", "Access plan for the input GLB and a new GLB.")},
                {"name": port + "_access_plan", "type": "object", "required": True, "description": secondary},
            ],
            "output_ports": [{"name": "result", "type": "object", "is_default": True,
                              "description": tr("发布结果和地形定位信息。", "Published GLB and terrain reference.")}],
        })
    operators.append({
        "id": "aerial_model", "name": "aerial_model",
        "display_name": tr("影像平面底图", "Aerial ground plane"), "engine_type": ENGINE_TYPE,
        "category": group, "category_path": [group, tr("场景", "Scene")],
        "description": tr("从北向上 RGB GeoTIFF 生成可合成的带定位平面底图，不推断地形。",
                          "Build a georeferenced flat ground GLB from a north-up RGB GeoTIFF without inferring terrain."),
        "execution_modes": ["workflow"], "effects": ["read", "write"],
        "parameters": [{"name": "access_plan", "type": "object", "required": True,
                        "description": tr("源 GeoTIFF 和新建 GLB 的访问计划。", "Access plan for the GeoTIFF and new GLB.")},
                       {"name": "options", "type": "object", "required": False,
                        "description": tr("仅接受空选项。", "Only an empty options object is accepted.")}],
        "output_ports": [{"name": "result", "type": "object", "is_default": True,
                          "description": tr("平面底图 GLB 及空间参考。", "Ground GLB and spatial reference.")}],
    })
    operators.append({
        "id": "photogrammetry_reconstruct", "name": "photogrammetry_reconstruct",
        "display_name": tr("倾斜摄影重建", "Aerial photogrammetry reconstruction"), "engine_type": ENGINE_TYPE,
        "category": group, "category_path": [group, tr("摄影测量", "Photogrammetry")],
        "description": tr("从一组重叠照片生成局部坐标的清理网格 GLB，首期输出逐顶点颜色预览，不宣称测量级地理配准。",
                           "Build a cleaned local-coordinate GLB from overlapping photographs. The first slice uses vertex colors and does not claim surveyed georeferencing."),
        "execution_modes": ["workflow"], "effects": ["read", "write"],
        "parameters": [
            {"name": "access_plan", "type": "object", "required": True,
             "description": tr("照片目录与新建 GLB 的访问计划。", "Access plan for the photograph directory and new GLB.")},
            {"name": "options", "type": "object", "required": False,
             "description": tr("可选分辨率、视图数、网格清理和顶点颜色邻域参数。",
                                "Optional image resolution, view count, mesh cleanup and vertex-color neighborhood settings.")},
        ],
        "output_ports": [{"name": "result", "type": "object", "is_default": True,
                          "description": tr("摄影测量 GLB 发布结果、网格统计和局部坐标说明。",
                                             "Published photogrammetry GLB, mesh statistics and local-coordinate note.")}],
    })
    operators.append({
        "id": "tree_model", "name": "tree_model",
        "display_name": tr("树木实例建模", "Tree instance modeling"), "engine_type": ENGINE_TYPE,
        "category": group, "category_path": [group, tr("树木", "Trees")],
        "description": tr("按树冠候选面或带半径的树木点生成带树干和树冠的程序化实例，保留高度置信度。", "Generate procedural trunk and crown instances from crown polygons or radius-bearing tree points, retaining height confidence."),
        "execution_modes": ["workflow"], "effects": ["read", "write"],
        "parameters": [
            {"name": "access_plan", "type": "object", "required": True,
             "description": tr("源 GeoJSON（树冠面或带 radius_m 的树木点）和新建 GLB 的访问计划。", "Source GeoJSON (crown polygons or tree points with radius_m) and new GLB access plan.")},
            {"name": "options", "type": "object", "required": False,
             "description": tr("可选 height_m、height_field、min_area_m2、max_area_m2、weak_score_threshold、trunk_radius_m 和 segments。点候选默认按绿度和分数过滤弱候选。", "Optional height_m, height_field, min_area_m2, trunk_radius_m and segments.")},
        ],
        "output_ports": [{"name": "result", "type": "object", "is_default": True,
                          "description": tr("程序化树木 GLB 发布结果、数量和空间参考。", "Procedural tree GLB publication, count and spatial reference.")}],
    })
    operators.append({
        "id": "road_model", "name": "road_model",
        "display_name": tr("道路实体建模", "Road solid modeling"), "engine_type": ENGINE_TYPE,
        "category": group, "category_path": [group, tr("道路", "Roads")],
        "description": tr("将道路候选面或带宽度的道路线生成薄实体道路图层，供场景合成和车辆贴地使用。", "Generate a thin road solid layer from road polygons or width-bearing lines for scene composition and vehicle placement."),
        "execution_modes": ["workflow"], "effects": ["read", "write"],
        "parameters": [
            {"name": "access_plan", "type": "object", "required": True,
             "description": tr("源 GeoJSON（道路面或带 width_m 的道路线）和新建 GLB 的访问计划。", "Source GeoJSON (road polygons or road lines with width_m) and new GLB access plan.")},
            {"name": "options", "type": "object", "required": False,
             "description": tr("可选道路厚度和最小面积。", "Optional road thickness and minimum area.")},
        ],
        "output_ports": [{"name": "result", "type": "object", "is_default": True,
                          "description": tr("道路 GLB 发布结果、数量和空间参考。", "Road GLB publication, count and spatial reference.")}],
    })
    operators.append({
        "id": "vehicle_model", "name": "vehicle_model",
        "display_name": tr("车辆实例建模", "Vehicle instance modeling"), "engine_type": ENGINE_TYPE,
        "category": group, "category_path": [group, tr("车辆", "Vehicles")],
        "description": tr("按 GeoJSON 车辆四角框的投影尺寸和类别放置带纹理的示意车模，长轴不代表车头。", "Place textured models by projected vehicle box size and class. The long axis does not identify the front."),
        "execution_modes": ["workflow"], "effects": ["read", "write"],
        "parameters": [
            {"name": "access_plan", "type": "object", "required": True,
             "description": tr("源 GeoJSON 和新建 GLB 的访问计划。", "Access plan for the input GeoJSON and new GLB.")},
            {"name": "options", "type": "object", "required": False,
             "description": tr("vehicle_style 可自动匹配或指定内置车型。", "Set vehicle_style to auto or select a built-in vehicle style.")},
        ],
        "output_ports": [{"name": "result", "type": "object", "is_default": True,
                          "description": tr("带纹理的 GLB 发布结果、车辆数量与定位信息。", "Textured GLB publication, vehicle count and spatial reference.")}],
    })
    operators.append({
        "id": "scene_compose", "name": "scene_compose", "engine_type": ENGINE_TYPE,
        "display_name": tr("三维场景合成", "Compose 3D scene"),
        "category": group, "category_path": [group, tr("场景", "Scenes")],
        "description": tr("将带定位的 GLB 图层对齐到底图，车辆随地形坡度放置。",
                          "Align a georeferenced GLB layer with a base scene and seat vehicles on terrain."),
        "execution_modes": ["workflow"], "effects": ["read", "write"],
        "parameters": [
            {"name": "access_plan", "type": "object", "required": True,
             "description": tr("底图与新建 GLB 的访问计划。", "Base scene and new GLB access plan.")},
            {"name": "layer_access_plan", "type": "object", "required": True,
             "description": tr("待合成 GLB 的只读计划。", "Read-only plan for the added GLB.")},
            {"name": "options", "type": "object", "required": False,
             "description": tr("ground_clearance_m 可选，底图存在时为相对图层增加的地面间隙，默认 0.04 米。",
                                "Optional ground_clearance_m, the offset above an aerial plane, default 0.04 m.")},
        ],
        "output_ports": [{"name": "result", "type": "object", "is_default": True,
                          "description": tr("合成场景与定位信息。", "Composed scene and alignment details.")}],
    })
    operators.append({
        "id": "glb_to_html", "name": "glb_to_html", "engine_type": ENGINE_TYPE,
        "display_name": tr("导出离线三维网页", "Export offline 3D viewer"),
        "category": group, "category_path": [group, tr("场景", "Scenes")],
        "description": tr("将自包含的静态 GLB 和查看器打包到一个 HTML 文件，可离线打开。",
                          "Package a self-contained static GLB and viewer as one offline HTML file."),
        "execution_modes": ["workflow"], "effects": ["read", "write"],
        "parameters": [
            {"name": "access_plan", "type": "object", "required": True,
             "description": tr("源 GLB 与新建 HTML 的访问计划。", "Source GLB and new HTML access plan.")},
            {"name": "options", "type": "object", "required": False,
             "description": tr("可选网页标题 viewer_title。", "Optional page title (viewer_title).")},
        ],
        "output_ports": [{"name": "result", "type": "object", "is_default": True,
                          "description": tr("离线网页发布结果。", "Published offline viewer.")}],
    })
    if gim_reader.available():
        for name, title, detail in (
            ("gim_inventory", tr("读取输电线路清册", "Read transmission line inventory"),
             tr("按工程引用列出杆塔与线记录。", "List referenced towers and wire records.")),
            ("gim_probe", tr("识别输电线路 GIM", "Identify transmission line GIM"),
             tr("核验封装和工程入口。", "Validate the archive and project entry.")),
            ("gim_inspect", tr("读取输电线路 GIM 摘要", "Inspect transmission line GIM"),
             tr("统计可达节点、父子关系、杆塔和线记录。", "Count reachable nodes, child edges, towers and wire records.")),
        ):
            category = tr("工程模型", "Engineering models")
            operators.append({
                "id": name, "name": name, "display_name": title,
                "engine_type": ENGINE_TYPE, "category": category, "category_path": [category],
                "description": detail, "execution_modes": ["direct"], "effects": ["read"],
                "parameters": [], "output_ports": [{"name": "result", "type": "object",
                                                    "is_default": True, "description": detail}],
            })
    return operators


def get_operator(name: str) -> dict[str, Any] | None:
    return next((operator for operator in list_operators() if operator["name"] == name), None)


def invoke_operator(
    name: str,
    params: dict[str, Any],
    *,
    binary_payload: dict | None = None,
    runner: CommandRunner | None = None,
    env: dict[str, str] | None = None,
    timeout_seconds: int | None = None,
) -> dict[str, Any]:
    if get_operator(name) is None:
        raise ConverterError("OPERATOR_NOT_FOUND", f"Operator not found: {name}", http_status=404)
    if name in gim_reader.OPERATORS:
        if params:
            raise ConverterError("INVALID_PARAMS", "GIM accepts only a binary payload")
        try:
            return gim_reader.invoke(name, binary_payload, timeout_seconds)
        except ValueError:
            raise ConverterError("INVALID_PARAMS", "Invalid GIM payload") from None
        except subprocess.TimeoutExpired:
            raise ConverterError("GIM_TIMEOUT", "GIM inspection timed out", http_status=504) from None
        except (OSError, subprocess.SubprocessError):
            raise ConverterError("GIM_UNAVAILABLE", "GIM reader unavailable", http_status=503) from None
    if name == "photogrammetry_reconstruct":
        return _photogrammetry_reconstruct(params, runner=runner, env=env, timeout_seconds=timeout_seconds)
    if name in _TWO_FILE_MODELS or name in {
        "aerial_model", "building_extrude", "building_facade", "tree_model", "road_model", "vehicle_model"
    }:
        return _scene_glb(params, name)
    if name == "glb_to_html":
        return _glb_to_html(params)
    if name == "osgb_to_glb":
        return osgb_to_glb(params, runner=runner, env=env, timeout_seconds=timeout_seconds)
    if name == "gltf_to_glb":
        return gltf_to_glb(params, runner=runner, env=env, timeout_seconds=timeout_seconds)
    if name == "fbx_to_glb":
        return fbx_to_glb(params, runner=runner, env=env, timeout_seconds=timeout_seconds)
    if name == "obj_to_glb":
        return obj_to_glb(params, runner=runner, env=env, timeout_seconds=timeout_seconds)
    if name == "stl_to_glb":
        return stl_to_glb(params, runner=runner, env=env, timeout_seconds=timeout_seconds)
    if name == "skp_to_glb":
        return skp_to_glb(params, runner=runner, env=env, timeout_seconds=timeout_seconds)
    if name == "max_to_glb":
        return max_to_glb(params, runner=runner, env=env, timeout_seconds=timeout_seconds)
    if name in {"dae_to_glb", "3ds_to_glb"}:
        return _mesh_model_to_glb(params, source_label=name.removesuffix("_to_glb"), runner=runner, env=env, timeout_seconds=timeout_seconds)
    if name == "ifc_to_glb":
        return ifc_to_glb(params, runner=runner, env=env, timeout_seconds=timeout_seconds)
    if name == "osgb_scene_to_3dtiles":
        return osgb_scene_to_3dtiles(params, runner=runner, env=env, timeout_seconds=timeout_seconds)
    if name == "gaussian_splat_to_ksplat":
        return gaussian_splat_to_ksplat(params, runner=runner, env=env, timeout_seconds=timeout_seconds)
    raise ConverterError("OPERATOR_NOT_FOUND", f"Operator not found: {name}", http_status=404)


def _scene_plan(params: dict[str, Any], expected: str, output_format: str) -> dict[str, Any]:
    plan = require_access_plan(params)
    source, target = plan["source"], plan["target"]
    name = target_name(plan)
    if (source["kind"] != "file" or plan_source_format(plan) != expected or source.get("related_files")
            or target["kind"] != "file" or target.get("format") != output_format
            or target["write_mode"] != "create" or target.get("requested_write_mode", "create") != "create"
            or target["access"]["method"] != "mounted_path"
            or not name.lower().endswith("." + output_format) or Path(target["access"]["path"]).name != name):
        raise ConverterError("INVALID_PARAMS", f"Expected a {expected} file and a new mounted {output_format.upper()} file")
    return plan


def _glb_to_html(params: dict[str, Any]) -> dict[str, Any]:
    plan = _scene_plan(params, "glb", "html")
    with tempfile.TemporaryDirectory(prefix="addp-model3d-") as folder:
        work = Path(folder)
        model = stage_source_file(plan, work, max_bytes=building_texture.MAX_BYTES)
        output = work / "viewer.html"
        facts = glb_viewer.write_viewer(model, output, params.get("options", {}))
        publication = publish_target_file(output, plan)
        return {
            "html_uri": _published_uri(publication), "html_ref": _published_ref(publication),
            "size_bytes": publication["uploaded_bytes"], "publish": publication,
            "source_format": "glb", "conversion": facts,
        }


def _photogrammetry_reconstruct(
    params: dict[str, Any],
    *,
    runner: CommandRunner | None,
    env: dict[str, str] | None,
    timeout_seconds: int | None,
) -> dict[str, Any]:
    plan = require_access_plan(params)
    source = plan["source"]
    target = plan["target"]
    if (source.get("kind") != "directory" or plan_source_format(plan) not in {"photographs", "images"}
            or source.get("entrypoint")
            or target.get("kind") != "file" or target.get("format") != "glb"
            or target.get("write_mode") != "create" or target.get("requested_write_mode", "create") != "create"
            or not target_name(plan).lower().endswith(".glb")):
        raise ConverterError(
            "INVALID_PARAMS",
            "photogrammetry_reconstruct expects a photograph directory and a new mounted or object-store GLB",
        )
    options = params.get("options", {})
    if not isinstance(options, dict):
        raise ConverterError("INVALID_PARAMS", "photogrammetry options must be an object")
    with tempfile.TemporaryDirectory(prefix="addp-photogrammetry-input-") as folder:
        source_root = stage_source_directory(plan, Path(folder))
        output = Path(folder) / target_name(plan)
        try:
            facts = photogrammetry.reconstruct(
                source_root,
                output,
                options,
                runner=runner,
                timeout_seconds=timeout_seconds,
                env=env,
            )
        except photogrammetry.PhotogrammetryError as exc:
            raise ConverterError(exc.code, exc.message, details=exc.details, http_status=503 if exc.code == "CONVERTER_UNAVAILABLE" else 500) from exc
        _validate_glb_artifact(output, basic_static=True)
        publication = publish_target_file(output, plan)
        return {
            "glb_uri": _published_uri(publication),
            "glb_ref": _published_ref(publication),
            "size_bytes": publication["uploaded_bytes"],
            "publish": publication,
            "source_format": "photographs",
            "conversion": facts,
        }


def _scene_glb(params: dict[str, Any], operator: str) -> dict[str, Any]:
    expected = "geojson" if operator in {"building_extrude", "tree_model", "road_model", "vehicle_model"} else "glb"
    if operator == "aerial_model":
        expected = "tiff"
    plan = _scene_plan(params, expected, "glb")
    with tempfile.TemporaryDirectory(prefix="addp-model3d-") as folder:
        work = Path(folder)
        if operator == "aerial_model":
            if params.get("options", {}) != {}:
                raise ConverterError("INVALID_PARAMS", "Unexpected aerial options")
            image = stage_source_file(plan, work, max_bytes=aerial_model.MAX_BYTES)
            doc, binary, facts = aerial_model.build_scene(image)
        elif operator == "building_facade":
            model = stage_source_file(plan, work, max_bytes=building_texture.MAX_BYTES)
            doc, binary, facts = building_facade.facade_scene(model, params.get("options", {}))
        elif operator in _TWO_FILE_MODELS:
            port, fmt, build = _TWO_FILE_MODELS[operator]
            other = require_source_plan({"access_plan": params.get(port + "_access_plan")})
            if (other["source"]["kind"] != "file" or plan_source_format(other) != fmt
                    or other["source"].get("related_files")):
                raise ConverterError("INVALID_PARAMS", f"Expected a single {fmt} input")
            model = stage_source_file(plan, work / "base", max_bytes=building_texture.MAX_BYTES)
            limit = scene_polygons.MAX_BYTES if fmt == "geojson" else building_texture.MAX_BYTES
            path = stage_source_file(other, work / port, max_bytes=limit)
            options = params.get("options", {})
            if operator == "building_texture":
                if (not isinstance(options, dict)
                        or options.keys() - {"wall_texture"}
                        or options.get("wall_texture", "solid") not in {"solid", "procedural"}):
                    raise ConverterError("INVALID_PARAMS", "wall_texture must be solid or procedural")
                doc, binary, facts = build(model, path)
                wall_texture = options.get("wall_texture", "solid")
                if wall_texture == "procedural":
                    # Keep the roof projection as the first stage, then apply
                    # the existing facade operator to the temporary GLB. This
                    # makes the richer wall appearance opt-in while retaining
                    # the compact roof-only contract by default.
                    intermediate = work / "textured.glb"
                    _write_glb(intermediate, doc, [(b"BIN\0", binary)])
                    doc, binary, facade_facts = building_facade.facade_scene(
                        intermediate, {"facade_style": "auto"})
                    facts = dict(facts, wall_texture="procedural",
                                 facade_walls=facade_facts["facade_walls"])
                else:
                    facts = dict(facts, wall_texture="solid")
            elif operator == "scene_compose":
                doc, binary, facts = build(model, path, options)
            else:
                if options:
                    raise ConverterError("INVALID_PARAMS", f"{operator} does not accept options")
                doc, binary, facts = build(model, path)
        else:
            path = stage_source_file(plan, work, max_bytes=scene_polygons.MAX_BYTES)
            if operator == "vehicle_model":
                build = vehicle_model.build_scene
            elif operator == "tree_model":
                build = tree_model.build_scene
            elif operator == "road_model":
                build = road_model.build_scene
            else:
                build = building_model.build_scene
            doc, binary, facts = build(path, params.get("options", {}))
        output = work / "scene.glb"
        _write_glb(output, doc, [(b"BIN\0", binary)])
        _validate_glb_artifact(output, basic_static=True)
        publication = publish_target_file(output, plan)
        return {
            "glb_uri": _published_uri(publication), "glb_ref": _published_ref(publication),
            "size_bytes": publication["uploaded_bytes"], "publish": publication,
            "source_format": expected, "conversion": facts,
        }


def gaussian_splat_to_ksplat(
    params: dict[str, Any],
    *,
    runner: CommandRunner | None = None,
    env: dict[str, str] | None = None,
    timeout_seconds: int | None = None,
) -> dict[str, Any]:
    access_plan = require_access_plan(params)
    options = _optional_object(params, "options")
    source_format = plan_source_format(access_plan)
    file_name = target_name(access_plan)
    if source_format not in {"ply", "splat"}:
        raise ConverterError(
            "UNSUPPORTED_SOURCE_FORMAT",
            "gaussian_splat_to_ksplat supports only PLY or SPLAT sources",
            details=f"source format: {source_format or '<empty>'}",
        )
    if not file_name.lower().endswith(".ksplat"):
        raise ConverterError("INVALID_PARAMS", "access_plan.target.name must end with .ksplat")

    temp_dir = Path(tempfile.mkdtemp(prefix="addp-gaussian-ksplat-"))
    target_file = temp_dir / file_name
    try:
        source_file = _stage_model_source(access_plan, temp_dir)
        node_bin = _gaussian_splat_node_bin(env)
        _ensure_gaussian_splat_converter_available(node_bin)
        conversion_options = _gaussian_splat_conversion_options(options)
        command = [
            node_bin,
            GAUSSIAN_SPLAT_CONVERTER_SCRIPT,
            str(source_file),
            str(target_file),
            source_format,
            str(_int_option(options, "compression_level", 1, 0, 2)),
            str(_int_option(options, "alpha_threshold", 1, 0, 255)),
            str(_int_option(options, "spherical_harmonics_degree", 0, 0, 2)),
            str(conversion_options["section_size"]),
            _scene_center_arg(conversion_options["scene_center"]),
            _number_arg(conversion_options["block_size"]),
            str(conversion_options["bucket_size"]),
        ]
        result = _run_executable(command, runner=runner, env_name=GAUSSIAN_SPLAT_NODE_ENV, timeout_seconds=timeout_seconds)
        if not target_file.is_file():
            raise ConverterError(
                "OUTPUT_NOT_FOUND",
                "KSplat output file was not generated",
                details=str(target_file),
                http_status=500,
            )

        publish_result = publish_target_file(target_file, access_plan)
        return {
            "ksplat_uri": _published_uri(publish_result),
            "ksplat_ref": _published_ref(publish_result),
            "size_bytes": publish_result["uploaded_bytes"],
            "publish": publish_result,
            "source_format": source_format,
            "target_format": "ksplat",
            "converter": GAUSSIAN_SPLAT_CONVERTER_SCRIPT,
            "section_size": conversion_options["section_size"],
            "scene_center": conversion_options["scene_center"],
            "scene_center_source": conversion_options["scene_center_source"],
            "block_size": conversion_options["block_size"],
            "bucket_size": conversion_options["bucket_size"],
            "converter_facts": _json_object_from_stdout(result.stdout),
            "command": _redact_command(command),
            "stdout": result.stdout,
            "stderr": result.stderr,
        }
    finally:
        shutil.rmtree(temp_dir, ignore_errors=True)


def osgb_to_glb(
    params: dict[str, Any],
    *,
    runner: CommandRunner | None = None,
    env: dict[str, str] | None = None,
    timeout_seconds: int | None = None,
) -> dict[str, Any]:
    return _single_model_to_glb(
        params,
        source_label="OSGB",
        converter_format="gltf",
        runner=runner,
        env=env,
        timeout_seconds=timeout_seconds,
    )


def _single_model_to_glb(
    params: dict[str, Any],
    *,
    source_label: str,
    converter_format: str,
    runner: CommandRunner | None,
    env: dict[str, str] | None,
    timeout_seconds: int | None,
    command_factory: Callable[[str, str], list[str]] | None = None,
    conversion_facts_suffix: str | None = None,
) -> dict[str, Any]:
    access_plan = require_access_plan(params)
    file_name = target_name(access_plan)

    temp_dir = Path(tempfile.mkdtemp(prefix="addp-model3d-glb-"))
    target_file = temp_dir / file_name

    try:
        source_path = str(_stage_model_source(access_plan, temp_dir))
        if command_factory is None:
            converter = _converter_bin(env)
            command = [converter, "-f", converter_format, "-i", source_path, "-o", str(target_file)]
            result = _run_converter(command, runner=runner, env=env, timeout_seconds=timeout_seconds)
        else:
            command = command_factory(source_path, str(target_file))
            converter = command[1]
            result = _run_executable(command, runner=runner, env_name="", timeout_seconds=timeout_seconds)
        if not target_file.is_file():
            raise ConverterError(
                "OUTPUT_NOT_FOUND",
                "GLB output file was not generated",
                details=str(target_file),
                http_status=500,
            )

        _validate_glb_artifact(target_file, basic_static=source_label in {"SKP", "MAX"})
        conversion_facts = {}
        if conversion_facts_suffix:
            try:
                conversion_facts = json.loads(target_file.with_suffix(conversion_facts_suffix).read_text())
            except (OSError, ValueError) as error:
                raise ConverterError("INVALID_CONVERSION_FACTS", "Missing or invalid conversion facts", details=str(error)) from error
            if not isinstance(conversion_facts, dict):
                raise ConverterError("INVALID_CONVERSION_FACTS", "Invalid conversion facts")
        publish_result = publish_target_file(target_file, access_plan)
        return {
            **({"conversion": conversion_facts} if conversion_facts_suffix else {}),
            "glb_uri": _published_uri(publish_result),
            "glb_ref": _published_ref(publish_result),
            "size_bytes": publish_result["uploaded_bytes"],
            "publish": publish_result,
            "source_format": source_label.lower(),
            "converter": converter,
            "command": _redact_command(command),
            "stdout": result.stdout,
            "stderr": result.stderr,
        }
    finally:
        shutil.rmtree(temp_dir, ignore_errors=True)


def skp_to_glb(
    params: dict[str, Any],
    *,
    runner: CommandRunner | None = None,
    env: dict[str, str] | None = None,
    timeout_seconds: int | None = None,
) -> dict[str, Any]:
    plan = require_access_plan(params)
    if plan["source"]["kind"] != "file" or plan_source_format(plan) != "skp":
        raise ConverterError("UNSUPPORTED_MODEL_SOURCE", "Source model is outside supported conversion scope", details="SKP requires a file/skp access plan")
    return _single_model_to_glb(
        params, source_label="SKP", converter_format="glb", runner=runner,
        env=env, timeout_seconds=timeout_seconds,
        command_factory=lambda source, target: [sys.executable, SKP_CONVERTER_SCRIPT, source, target],
    )


def max_to_glb(params, *, runner=None, env=None, timeout_seconds=None):
    plan = require_access_plan(params)
    if plan_source_format(plan) != "max" or plan["source"]["kind"] not in {"file", "directory"}:
        raise ConverterError("UNSUPPORTED_MODEL_SOURCE", "MAX requires a file or directory/max access plan")
    options = params.get("options", {})
    try:
        conversion_options(options)
    except ValueError as error:
        raise ConverterError("INVALID_MAX_OPTIONS", "Invalid MAX conversion options", details=str(error)) from error
    values = env if env is not None else os.environ
    blender, addon = _text(values.get(BLENDER_ENV)), _text(values.get(MAX_ADDON_ENV))
    if runner is None and (not Path(addon).is_absolute() or not Path(addon, "import_max.py").is_file()):
        raise ConverterError("CONVERTER_UNAVAILABLE", "Engine-owned MAX importer is unavailable", http_status=503)
    def command(source, target):
        configuration = Path(target).with_suffix(".max-options.json")
        configuration.write_text(json.dumps(options))
        return [blender, "--background", "--factory-startup", "--disable-autoexec", "--python-exit-code", "7",
                "--python-expr", "import sys; sys.dont_write_bytecode = True", "--python", MAX_CONVERTER_SCRIPT,
                "--", source, target, str(configuration), addon]
    result = _single_model_to_glb(params, source_label="MAX", converter_format="glb", runner=runner,
                                  env=env, timeout_seconds=timeout_seconds, command_factory=command,
                                  conversion_facts_suffix=".max-facts.json")
    result["converter"] = blender
    return result


def gltf_to_glb(
    params: dict[str, Any],
    *,
    runner: CommandRunner | None = None,
    env: dict[str, str] | None = None,
    timeout_seconds: int | None = None,
) -> dict[str, Any]:
    return _mesh_model_to_glb(
        params,
        source_label="glTF",
        runner=runner,
        env=env,
        timeout_seconds=timeout_seconds,
    )


def fbx_to_glb(
    params: dict[str, Any],
    *,
    runner: CommandRunner | None = None,
    env: dict[str, str] | None = None,
    timeout_seconds: int | None = None,
) -> dict[str, Any]:
    return _mesh_model_to_glb(
        params,
        source_label="FBX",
        runner=runner,
        env=env,
        timeout_seconds=timeout_seconds,
    )


def obj_to_glb(
    params: dict[str, Any],
    *,
    runner: CommandRunner | None = None,
    env: dict[str, str] | None = None,
    timeout_seconds: int | None = None,
) -> dict[str, Any]:
    return _mesh_model_to_glb(
        params,
        source_label="OBJ",
        runner=runner,
        env=env,
        timeout_seconds=timeout_seconds,
    )


def stl_to_glb(
    params: dict[str, Any],
    *,
    runner: CommandRunner | None = None,
    env: dict[str, str] | None = None,
    timeout_seconds: int | None = None,
) -> dict[str, Any]:
    return _mesh_model_to_glb(
        params,
        source_label="STL",
        runner=runner,
        env=env,
        timeout_seconds=timeout_seconds,
    )


def ifc_to_glb(
    params: dict[str, Any],
    *,
    runner: CommandRunner | None = None,
    env: dict[str, str] | None = None,
    timeout_seconds: int | None = None,
) -> dict[str, Any]:
    access_plan = require_access_plan(params)
    file_name = target_name(access_plan)

    temp_dir = Path(tempfile.mkdtemp(prefix="addp-ifc-glb-"))
    target_file = temp_dir / file_name
    try:
        source_path = str(_stage_model_source(access_plan, temp_dir))
        converter = _ifc_converter_bin(env)
        command = [converter]
        options = params.get("options")
        options = options if isinstance(options, dict) else {}
        if bool(options.get("center_model", True)):
            command.append("--center-model")
        command.extend([source_path, str(target_file)])
        result = _run_executable(command, runner=runner, env_name=IFC_CONVERTER_ENV, timeout_seconds=timeout_seconds)
        if not target_file.is_file():
            raise ConverterError(
                "OUTPUT_NOT_FOUND",
                "GLB output file was not generated",
                details=str(target_file),
                http_status=500,
            )

        _validate_glb_artifact(target_file)
        publish_result = publish_target_file(target_file, access_plan)
        return {
            "glb_uri": _published_uri(publish_result),
            "glb_ref": _published_ref(publish_result),
            "size_bytes": publish_result["uploaded_bytes"],
            "publish": publish_result,
            "source_format": "ifc",
            "converter": converter,
            "command": _redact_command(command),
            "stdout": result.stdout,
            "stderr": result.stderr,
        }
    finally:
        shutil.rmtree(temp_dir, ignore_errors=True)


def _mesh_model_to_glb(
    params: dict[str, Any],
    *,
    source_label: str,
    runner: CommandRunner | None,
    env: dict[str, str] | None,
    timeout_seconds: int | None,
) -> dict[str, Any]:
    access_plan = require_access_plan(params)
    if source_label == 'FBX' and (access_plan['source']['kind'] != 'file' or plan_source_format(access_plan) != 'fbx'):
        raise ConverterError('UNSUPPORTED_MODEL_SOURCE', 'Source model is outside supported conversion scope',
                             details='FBX requires a file/fbx access plan')
    file_name = target_name(access_plan)

    temp_dir = Path(tempfile.mkdtemp(prefix="addp-model3d-glb-"))
    target_file = temp_dir / file_name

    try:
        source_path = str(_stage_model_source(access_plan, temp_dir, reject_symlinks=source_label.lower() == "gltf"))
        source_texture_refs = []
        source_profile = None
        if source_label == 'FBX':
            try:
                staged, source_facts = stage_fbx_source(Path(source_path), temp_dir)
                source_path = str(staged)
                source_profile = source_facts['profile']
            except (ValueError, OSError) as error:
                raise ConverterError('UNSUPPORTED_MODEL_SOURCE', 'Source model is outside supported conversion scope', details=str(error)) from error
        if source_label.lower() == "gltf":
            try:
                gltf_source = validate_gltf_source(Path(source_path))
                if has_used_textures(gltf_source):
                    source_texture_refs = ["gltf core material"]
                source_path = str(prepare_converter_source(gltf_source, temp_dir))
            except (ValueError, OSError) as error:
                raise ConverterError("UNSUPPORTED_MODEL_SOURCE", "Source model is outside supported conversion scope", details=str(error)) from error
        if source_label.lower() in {"dae", "3ds", "obj"}:
            try:
                source_texture_refs = validate_source(Path(source_path), source_label.lower())
            except (ValueError, OSError) as error:
                raise ConverterError("UNSUPPORTED_MODEL_SOURCE", "Source model is outside supported conversion scope", details=str(error)) from error
        converter = _mesh_converter_bin(env)
        command = [converter, "export", source_path, str(target_file), "-embtex"]
        result = _run_executable(command, runner=runner, env_name=MESH_CONVERTER_ENV, timeout_seconds=timeout_seconds)
        if not target_file.is_file():
            raise ConverterError(
                "OUTPUT_NOT_FOUND",
                "GLB output file was not generated",
                details=str(target_file),
                http_status=500,
            )

        try:
            doc = _validate_glb_artifact(target_file, basic_static=source_label.lower() in {"dae", "3ds", "fbx"})
            if source_label == 'FBX' and doc.get('images'):
                raise ConverterError('INVALID_GLB', 'Untextured FBX conversion produced images', http_status=500)
        except ConverterError as error:
            logging.getLogger(__name__).error(
                "Mesh GLB validation failed: source_format=%s details=%s stdout=%s stderr=%s",
                source_label.lower(), error.details, result.stdout[-4096:], result.stderr[-4096:],
            )
            raise
        if source_texture_refs:
            uses_color_texture = any(
                "material" in primitive and doc["materials"][primitive["material"]].get("pbrMetallicRoughness", {}).get("baseColorTexture")
                for mesh in doc["meshes"] for primitive in mesh["primitives"]
            )
            if not doc.get("images") or (source_label.lower() != "gltf" and not uses_color_texture):
                raise ConverterError("INVALID_GLB", "Converter dropped declared model textures", http_status=500)
        postprocess = {}
        if source_label.lower() == "obj":
            postprocess = _repair_obj_glb_fully_transparent_textured_materials(target_file)

        if postprocess:
            _validate_glb_artifact(target_file)
        publish_result = publish_target_file(target_file, access_plan)
        facts = {
            "glb_uri": _published_uri(publish_result),
            "glb_ref": _published_ref(publish_result),
            "size_bytes": publish_result["uploaded_bytes"],
            "publish": publish_result,
            "source_format": source_label.lower(),
            "converter": converter,
            "command": _redact_command(command),
            "stdout": result.stdout,
            "stderr": result.stderr,
        }
        if postprocess:
            facts["postprocess"] = postprocess
        if source_profile is not None:
            facts['source_profile'] = source_profile
        return facts
    finally:
        shutil.rmtree(temp_dir, ignore_errors=True)


def _validate_glb_artifact(path: Path, *, basic_static: bool = False) -> dict[str, Any]:
    try:
        return validate_glb(path, basic_static=basic_static)
    except (ValueError, OSError, TypeError, AttributeError) as error:
        raise ConverterError("INVALID_GLB", "GLB output failed artifact validation", details=str(error), http_status=500) from error


def _repair_obj_glb_fully_transparent_textured_materials(glb_path: Path) -> dict[str, Any]:
    doc, chunks = _read_glb(glb_path)
    materials = doc.get("materials")
    if not isinstance(materials, list):
        return {}

    textured_materials = [material for material in materials if _material_has_base_color_texture(material)]
    if not textured_materials:
        return {}
    if any(not _material_alpha_is_fully_transparent(material) for material in textured_materials):
        return {}

    repaired = 0
    for material in textured_materials:
        if _set_material_alpha(material, 1.0):
            repaired += 1
        if material.get("alphaMode") == "BLEND":
            material.pop("alphaMode", None)
    if repaired == 0:
        return {}

    _write_glb(glb_path, doc, chunks)
    return {
        "obj_textured_material_alpha": "normalized_to_opaque",
        "material_count": repaired,
    }


def _material_has_base_color_texture(material: Any) -> bool:
    if not isinstance(material, dict):
        return False
    pbr = material.get("pbrMetallicRoughness")
    if isinstance(pbr, dict) and isinstance(pbr.get("baseColorTexture"), dict):
        return True
    specular = _material_specular_glossiness_extension(material)
    return isinstance(specular, dict) and isinstance(specular.get("diffuseTexture"), dict)


def _material_alpha_is_fully_transparent(material: Any) -> bool:
    if not isinstance(material, dict):
        return False
    alpha_values: list[float] = []
    pbr = material.get("pbrMetallicRoughness")
    if isinstance(pbr, dict):
        factor = pbr.get("baseColorFactor")
        if isinstance(factor, list) and len(factor) >= 4:
            alpha_values.append(_float(factor[3], 1.0))
    specular = _material_specular_glossiness_extension(material)
    if isinstance(specular, dict):
        factor = specular.get("diffuseFactor")
        if isinstance(factor, list) and len(factor) >= 4:
            alpha_values.append(_float(factor[3], 1.0))
    return bool(alpha_values) and all(value <= 0.001 for value in alpha_values)


def _set_material_alpha(material: dict[str, Any], alpha: float) -> bool:
    changed = False
    pbr = material.get("pbrMetallicRoughness")
    if isinstance(pbr, dict):
        factor = pbr.get("baseColorFactor")
        if isinstance(factor, list) and len(factor) >= 4 and _float(factor[3], 1.0) <= 0.001:
            factor[3] = alpha
            changed = True
    specular = _material_specular_glossiness_extension(material)
    if isinstance(specular, dict):
        factor = specular.get("diffuseFactor")
        if isinstance(factor, list) and len(factor) >= 4 and _float(factor[3], 1.0) <= 0.001:
            factor[3] = alpha
            changed = True
    return changed


def _material_specular_glossiness_extension(material: dict[str, Any]) -> dict[str, Any] | None:
    extensions = material.get("extensions")
    if not isinstance(extensions, dict):
        return None
    specular = extensions.get("KHR_materials_pbrSpecularGlossiness")
    return specular if isinstance(specular, dict) else None


def _float(value: Any, default: float) -> float:
    try:
        return float(value)
    except (TypeError, ValueError):
        return default


def _write_glb(glb_path: Path, doc: dict[str, Any], chunks: list[tuple[bytes, bytes]]) -> None:
    json_bytes = json.dumps(doc, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
    json_bytes += b" " * ((4 - len(json_bytes) % 4) % 4)

    next_chunks: list[tuple[bytes, bytes]] = []
    json_written = False
    for chunk_type, chunk_data in chunks:
        if chunk_type == b"JSON":
            next_chunks.append((b"JSON", json_bytes))
            json_written = True
        else:
            padded = chunk_data + b"\x00" * ((4 - len(chunk_data) % 4) % 4)
            next_chunks.append((chunk_type, padded))
    if not json_written:
        next_chunks.insert(0, (b"JSON", json_bytes))

    total_length = 12 + sum(8 + len(chunk_data) for _, chunk_data in next_chunks)
    output = bytearray(struct.pack("<4sII", b"glTF", 2, total_length))
    for chunk_type, chunk_data in next_chunks:
        output += struct.pack("<I4s", len(chunk_data), chunk_type)
        output += chunk_data
    glb_path.write_bytes(output)


def osgb_scene_to_3dtiles(
    params: dict[str, Any],
    *,
    runner: CommandRunner | None = None,
    env: dict[str, str] | None = None,
    timeout_seconds: int | None = None,
) -> dict[str, Any]:
    access_plan = require_access_plan(params)
    work_dir = Path(tempfile.mkdtemp(prefix="addp-model3d-scene-"))
    source_dir = stage_source_directory(access_plan, work_dir)
    target_dir = work_dir / "target"
    try:
        target_dir.mkdir(parents=True, exist_ok=True)

        converter = _converter_bin(env)
        command = [converter, "-f", "osgb", "-i", str(source_dir), "-o", str(target_dir)]
        result = _run_converter(command, runner=runner, env=env, timeout_seconds=timeout_seconds)

        tileset_path = target_dir / TILESET_REF
        if not tileset_path.exists():
            raise ConverterError(
                "OUTPUT_NOT_FOUND",
                "3D Tiles tileset.json was not generated",
                details=str(tileset_path),
                http_status=500,
            )

        publish_result = publish_target_directory(target_dir, access_plan, completion_marker=TILESET_REF)

        tile_count = _count_tiles(target_dir)
        return {
            "tileset_locator": publish_result.get("target_root_uri") or publish_result.get("locator") or publish_result.get("path"),
            "tileset_ref": TILESET_REF,
            "tile_count": tile_count,
            "target_root_uri": publish_result.get("target_root_uri") or publish_result.get("path"),
            "publish": publish_result,
            "converter": converter,
            "command": _redact_command(command),
            "stdout": result.stdout,
            "stderr": result.stderr,
        }
    finally:
        shutil.rmtree(work_dir, ignore_errors=True)


def _stage_model_source(access_plan: dict[str, Any], work_dir: Path, *, reject_symlinks: bool = False) -> Path:
    source = _required_object(access_plan, "source")
    if source.get("kind") == "file":
        return stage_source_file(access_plan, work_dir)
    root = stage_source_directory(access_plan, work_dir)
    entrypoint = source.get("entrypoint")
    if not isinstance(entrypoint, str) or not entrypoint:
        raise ConverterError("INVALID_PARAMS", "directory source requires access_plan.source.entrypoint")
    if reject_symlinks:
        if Path(entrypoint).is_absolute() or any(part in ('', '.', '..') for part in entrypoint.split('/')) or '\\' in entrypoint or '\x00' in entrypoint:
            raise ConverterError("SOURCE_OUTSIDE_INPUT", "Model source entrypoint is not a safe relative path")
        member = root
        if root.is_symlink():
            raise ConverterError("UNSUPPORTED_MODEL_SOURCE", "Source model cannot be a symlink")
        for part in Path(entrypoint).parts:
            member = member / part
            if member.is_symlink():
                raise ConverterError("UNSUPPORTED_MODEL_SOURCE", "Source model cannot contain symlink components")
    path = (root / entrypoint).resolve()
    if Path(entrypoint).is_absolute() or not path.is_relative_to(root.resolve()):
        raise ConverterError("SOURCE_OUTSIDE_INPUT", "model source entrypoint escapes the input directory")
    if not path.is_file():
        raise ConverterError("SOURCE_NOT_FOUND", "model source entrypoint was not found", details=str(path), http_status=404)
    return path


def _published_uri(publish_result: dict[str, Any]) -> str:
    return _text(publish_result.get("object_uri")) or _text(publish_result.get("locator")) or _text(publish_result.get("path"))


def _published_ref(publish_result: dict[str, Any]) -> str:
    return _text(publish_result.get("object_name")) or _text(publish_result.get("path"))


def run_command(command: list[str], timeout_seconds: int | None) -> CommandResult:
    try:
        completed = subprocess.run(
            command,
            env=workflow_subprocess_environment(),
            check=False,
            capture_output=True,
            text=True,
            timeout=timeout_seconds,
        )
    except subprocess.TimeoutExpired as exc:
        raise ConverterError(
            "EXECUTION_TIMEOUT",
            "model3d converter timed out",
            details=str(exc),
            http_status=504,
        ) from exc
    return CommandResult(
        returncode=completed.returncode,
        stdout=completed.stdout,
        stderr=completed.stderr,
    )


def _run_converter(
    command: list[str],
    *,
    runner: CommandRunner | None,
    env: dict[str, str] | None,
    timeout_seconds: int | None,
) -> CommandResult:
    if runner is None:
        _ensure_executable_available(command[0], CONVERTER_ENV)
        runner = run_command

    return _handle_command_result(runner(command, timeout_seconds))


def _run_executable(
    command: list[str],
    *,
    runner: CommandRunner | None,
    env_name: str,
    timeout_seconds: int | None,
) -> CommandResult:
    if runner is None:
        _ensure_executable_available(command[0], env_name)
        runner = run_command

    return _handle_command_result(runner(command, timeout_seconds))


def _handle_command_result(result: CommandResult) -> CommandResult:
    if result.returncode != 0:
        raise ConverterError(
            "EXECUTION_FAILED",
            "model3d converter failed",
            details=(result.stderr or result.stdout or "").strip() or f"exit code {result.returncode}",
            http_status=500,
        )
    return result


def _converter_bin(env: dict[str, str] | None) -> str:
    values = env if env is not None else os.environ
    return _text(values.get(CONVERTER_ENV))


def _mesh_converter_bin(env: dict[str, str] | None) -> str:
    values = env if env is not None else os.environ
    return _text(values.get(MESH_CONVERTER_ENV))


def _ifc_converter_bin(env: dict[str, str] | None) -> str:
    values = env if env is not None else os.environ
    return _text(values.get(IFC_CONVERTER_ENV))


def _gaussian_splat_node_bin(env: dict[str, str] | None) -> str:
    values = env if env is not None else os.environ
    configured = _text(values.get(GAUSSIAN_SPLAT_NODE_ENV))
    if configured:
        return configured
    return shutil.which("node") or "node"


def _executable_available(path: str) -> bool:
    if not _is_explicit_file_path(path):
        return False
    return Path(path).is_file() and os.access(path, os.X_OK)


def _ensure_executable_available(path: str, env_name: str) -> None:
    if _executable_available(path):
        return
    raise ConverterError(
        "CONVERTER_UNAVAILABLE",
        "model3d converter executable was not found",
        details=_executable_unavailable_detail(env_name, path),
        http_status=503,
    )


def _gaussian_splat_converter_available(node_bin: str) -> bool:
    if not _executable_available(node_bin):
        return False
    return Path(GAUSSIAN_SPLAT_CONVERTER_SCRIPT).is_file()


def _ensure_gaussian_splat_converter_available(node_bin: str) -> None:
    if _gaussian_splat_converter_available(node_bin):
        return
    raise ConverterError(
        "CONVERTER_UNAVAILABLE",
        "Gaussian splat KSplat converter is unavailable",
        details=_gaussian_splat_converter_unavailable_detail(node_bin),
        http_status=503,
    )


def _gaussian_splat_converter_unavailable_detail(node_bin: str) -> str:
    details = []
    if not _executable_available(node_bin):
        details.append(_executable_unavailable_detail(GAUSSIAN_SPLAT_NODE_ENV, node_bin))
    if not Path(GAUSSIAN_SPLAT_CONVERTER_SCRIPT).is_file():
        details.append(f"{GAUSSIAN_SPLAT_CONVERTER_SCRIPT} was not found")
    return "; ".join(details)


def _is_explicit_file_path(converter: str) -> bool:
    return bool(
        converter
        and (
            os.path.isabs(converter)
            or os.path.sep in converter
            or (os.path.altsep is not None and os.path.altsep in converter)
        )
    )


def _executable_unavailable_detail(env_name: str, path: str) -> str:
    if not _is_explicit_file_path(path):
        return f"{env_name} must point to the engine-bound executable file, not a PATH command name: {path}"
    return f"{path} was not found or is not executable"


def _count_tiles(root: Path) -> int:
    return sum(1 for path in root.rglob("*") if path.is_file() and path.suffix.lower() in TILE_EXTENSIONS)


def _required_object(payload: dict[str, Any], key: str) -> dict[str, Any]:
    value = payload.get(key)
    if not isinstance(value, dict):
        raise ConverterError("INVALID_PARAMS", f"{key} must be an object")
    return value


def _optional_object(payload: dict[str, Any], key: str) -> dict[str, Any]:
    value = payload.get(key)
    return value if isinstance(value, dict) else {}


def _required_text(payload: dict[str, Any], key: str) -> str:
    value = _text(payload.get(key))
    if not value:
        raise ConverterError("INVALID_PARAMS", f"{key} is required")
    return value


def _first_text(payload: dict[str, Any], *keys: str) -> str:
    for key in keys:
        value = _text(payload.get(key))
        if value:
            return value
    return ""


def _text(value: Any) -> str:
    return value.strip() if isinstance(value, str) else ""


def _int_option(options: dict[str, Any], key: str, default: int, min_value: int, max_value: int) -> int:
    value = options.get(key)
    if isinstance(value, bool):
        return default
    try:
        parsed = int(value)
    except (TypeError, ValueError):
        return default
    return max(min_value, min(max_value, parsed))


def _float_option(options: dict[str, Any], key: str, default: float, min_value: float, max_value: float) -> float:
    value = options.get(key)
    if isinstance(value, bool):
        return default
    try:
        parsed = float(value)
    except (TypeError, ValueError):
        return default
    return max(min_value, min(max_value, parsed))


def _gaussian_splat_conversion_options(options: dict[str, Any]) -> dict[str, Any]:
    scene_center, source = _scene_center_option(options)
    if scene_center is None:
        scene_center = [0.0, 0.0, 0.0]
        source = "default"
    return {
        "section_size": _int_option(options, "section_size", 262144, 1, 2_147_483_647),
        "scene_center": scene_center,
        "scene_center_source": source,
        "block_size": _float_option(options, "block_size", 5.0, 0.000001, 1_000_000_000.0),
        "bucket_size": _int_option(options, "bucket_size", 256, 1, 2_147_483_647),
    }


def _scene_center_option(options: dict[str, Any]) -> tuple[list[float] | None, str]:
    for key in ("scene_center", "center"):
        center = _vector3_option(options.get(key))
        if center is not None:
            return center, key
    center = _bounds_center_option(options.get("bounds_3d"))
    if center is not None:
        return center, "bounds_3d"
    center = _bounds_center_option(options.get("sampled_bounds_3d"))
    if center is not None:
        return center, "sampled_bounds_3d"
    return None, ""


def _vector3_option(value: Any) -> list[float] | None:
    if isinstance(value, str):
        parts = [part.strip() for part in value.split(",")]
        if len(parts) != 3:
            return None
        return _float_vector(parts)
    if isinstance(value, (list, tuple)) and len(value) == 3:
        return _float_vector(value)
    if isinstance(value, dict):
        return _float_vector([value.get("x"), value.get("y"), value.get("z")])
    return None


def _bounds_center_option(value: Any) -> list[float] | None:
    if not isinstance(value, dict):
        return None
    min_values = _float_vector([value.get("min_x"), value.get("min_y"), value.get("min_z")])
    max_values = _float_vector([value.get("max_x"), value.get("max_y"), value.get("max_z")])
    if min_values is None or max_values is None:
        return None
    return [
        (min_values[0] + max_values[0]) / 2.0,
        (min_values[1] + max_values[1]) / 2.0,
        (min_values[2] + max_values[2]) / 2.0,
    ]


def _float_vector(values: list[Any] | tuple[Any, ...]) -> list[float] | None:
    vector: list[float] = []
    for value in values:
        if isinstance(value, bool):
            return None
        try:
            vector.append(float(value))
        except (TypeError, ValueError):
            return None
    return vector


def _scene_center_arg(values: list[float]) -> str:
    return ",".join(_number_arg(value) for value in values)


def _number_arg(value: float) -> str:
    return f"{value:.12g}"


def _json_object_from_stdout(stdout: str) -> dict[str, Any]:
    text = (stdout or "").strip()
    if not text:
        return {}
    try:
        parsed = json.loads(text)
    except json.JSONDecodeError:
        return {}
    return parsed if isinstance(parsed, dict) else {}


def _redact_command(command: list[str]) -> list[str]:
    return list(command)


def _normal_endpoint(endpoint: str) -> str:
    parsed = urlparse(endpoint)
    if parsed.scheme in {"http", "https"} and parsed.netloc:
        return parsed.netloc
    return endpoint.strip().strip("/")


def _content_type_for_object(object_name: str) -> str:
    ext = Path(object_name).suffix.lower()
    if object_name.endswith(TILESET_REF):
        return "application/vnd.ogc.3dtiles+json"
    if ext == ".json":
        return "application/json"
    if ext == ".glb":
        return "model/gltf-binary"
    if ext == ".gltf":
        return "model/gltf+json"
    if ext == ".ksplat":
        return "application/vnd.gaussian-ksplat"
    return "application/octet-stream"
