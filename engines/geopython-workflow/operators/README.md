# GeoPython Workflow 算子模块

GeoPython Workflow 使用 GeoPandas、Shapely、GDAL 和 NetCDF/GRIB 读取能力，统一通过 `addp.workflow/v1` 注册。本文是模块导航和边界摘要，参数、数学定义、NoData、数值容差和失败码以[矢量算子契约](../../../docs/spec/workflow/矢量算子契约.md)、[栅格算子契约](../../../docs/spec/workflow/栅格算子契约.md)、[DEM 与水文算子](../../../docs/spec/workflow/DEM与水文算子.md)为准。

## 栅格计算

栅格端口只接受当前 execution 的可信 `raster`/`raster_tiles` 对象，公开资源必须由 Develop 派生 ResourceLocator 和 access plan。统一使用分块、halo、COG 编码、临时文件和失败清理规则。源 mask 在有效性计算后转为波段 NoData，原始源不改写。

| 主题 | 入口与边界 |
|---|---|
| 插值 | `raster_interpolate_idw`，投影点、有限值、重复坐标拒绝，米制半径和精确近邻排序 |
| 密度 | `raster_point_density`、`raster_line_density`，像元中心、uniform/quartic 核、显式非负权重、边界纳入 |
| 距离与地形 | `raster_proximity`、坡度、坡向、晕渲、等值线，要求已知线性单位的北向或严格正交旋转网格 |
| D8 | 流向、汇流、汇水、河网和流长统一使用严格图校验、米制步长与开放边界 |
| 统计 | 邻域、整幅、分区、采样、百分位和直方图遵循正式统计契约 |

密度的详细核函数、边界和精度见[点数据密度](../../../docs/spec/workflow/栅格算子契约.md#米制圆形点密度栅格)与[线密度](../../../docs/spec/workflow/栅格算子契约.md#米制圆形线密度栅格)。邻域、整幅与分区入口见[邻域统计](#邻域统计)、[整幅与分区统计](#整幅与分区统计)和[栅格采样](#栅格采样)。

### 本模块实现注意

`raster_to_cog` 是唯一通用 COG 转换入口，`raster_inspect` 只读 direct 入口，`build_raster_mosaic` 服务 Manager 目录型数据集。D8 `raster_flow_accumulation_d8` 只有 `count|area`，`area` 含自身并按 CRS 线性单位换算平方米。所有实现细节和数值失败边界回到正式栅格契约。

## 目录结构

| 文件 | 职责 |
|---|---|
| `base.py`、`__init__.py` | 元数据模型、分类、注册和公开协议出口 |
| `io_operators.py`、`format_operators.py` | 数据读写、WKT 与格式转换 |
| `geometric_operators.py`、`spatial_relations.py` | 几何、空间关系和拓扑 |
| `data_operations.py`、`attribute_operators.py`、`filter_operators.py` | 数据、属性和筛选 |
| `spatial_transform_operators.py` | CRS 变换 |
| `raster_compute.py`、`raster_operators.py` | 栅格计算、镶嵌和分块 |
| `netcdf.py`、`grib.py` | 数值容器只读目录和有界切片 |
| `gdal_vector_dataset.py` | GDAL 矢量数据集批协议 |

## 算子分类

分类由 Runtime `OperatorCategory` 声明，面板只显示 `workflow` 模式算子，direct 算子不计入面板。`category` 是末级组名，`category_path` 是完整两级路径，数量以当前注册表为准，不在本文维护第二份清单。

| 一级分组 | 主要二级主题 |
|---|---|
| 通用处理 | 数据读写、字段处理、清洗、筛选、数值统计 |
| 矢量处理 | 几何构造、整理、拓扑检查、线网、叠加、空间关系、量测、筛选、转换、成果 |
| 栅格处理 | 读写、网格、范围、波段、基础计算、分类、地形、水流、汇水、河网、统计、检查、成果 |

算子注册和公开元数据只维护 `OPERATORS` 一份事实，详见[算子元数据与实现规范](../../../docs/spec/workflow/算子元数据与实现.md)。D8 流长使用 `raster_flow_length_d8` 的 `downstream|upstream_longest`，普通与多距缓冲共用正式入口，不保留旧别名。

## 融合几何

`dissolve` 按显式分组字段求面并集，保留 `fusion_id/member_count` 和全部成员诊断，不隐式取首值、求和或平均。详见[融合几何契约](../../../docs/spec/workflow/建筑处理与矢量叠加.md#融合几何契约)。

## 联合叠加

`union` 只接受两个有效二维面图层和显式来源 ID，输出交叠、仅 A、仅 B 三类完整结果，缺侧是真空值。正面积重叠、属性归属和旧多层路线按[联合叠加契约](../../../docs/spec/workflow/建筑处理与矢量叠加.md#联合叠加契约)执行。

## 裁剪几何

`clip` 按整体面掩膜与每个 A 求交，保留 A 的属性和多部件。空掩膜返回空 Schema，GeometryCollection 不按维度静默丢弃。具体边界见[裁剪几何契约](../../../docs/spec/workflow/建筑处理与矢量叠加.md#裁剪几何契约)。

## 拓扑构面

`polygonize` 产生 `result` 和 `diagnostics` 两个输出，交点打断、孔洞、余线、容量和保存规则以[拓扑构面契约](../../../docs/spec/workflow/矢量算子契约.md#拓扑构面契约)为准。

## 重合规整

`normalize_line_network` 用精确交会和重合端点细分线网，保留成员和原始属性，不选主来源、不吸附、不补缝。见[重合规整契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#重合规整契约)。

## 链路合并

`merge_line_chains` 只在全图非分支端点按显式字段同值串联，`result` 与 `members` 分端口输出。不自动修复未打断交会、自交或重合，见[链路合并契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#链路合并契约)。

## 连通分组

`group_line_components` 按精确 XY 相交关系分组，保留每个部件的来源、属性和几何，只分组，不打断、吸附、合并或修复。

## 交点打断

`split_line_intersections` 通过 `scope=between|all` 明确是否包含内部交会，保留原属性、方向和片段编号。正长度重合整批拒绝，见[交点打断契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#交点打断契约)。

## 线内自交

`check_line_self_intersection` 只报告同一要素内部的孤立点交会，不改线。相邻段、闭环首尾和自叠排除规则见[线内自交契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#线内自交契约)。

## 线交检查

`check_line_intersection` 逐对报告不同线要素的精确点交会，点按 XY 去重，不修改输入。见[线交检查契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#线交检查契约)。

## 线内自叠

`check_line_self_overlap` 报告同要素内重复走线和部件间重合，只检查不修复，见[线内自叠契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#线内自叠契约)。

## 面界提取

`extract_polygon_rings` 按外环、内环逐环输出，保留来源、属性、方向和孔洞角色，不计算度量或去重。见[面界提取契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#面界提取契约)。

## 线叠检查

`check_line_overlap` 报告不同线要素的精确重合段、来源和长度，点接触不计重合。见[线叠检查契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#线叠检查契约)。

## 悬点检查

`check_dangling_points` 报告去重线网中度为一的端点并关联来源，只检查不修改。见[悬点检查契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#悬点检查契约)。

## 近接检查

`check_line_proximity` 只报告严格容差内的悬点与参考线距离，落在参考线上的点整体排除，不改线。见[近接检查契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#近接检查契约)。

## 端点吸附

`snap_line_endpoints` 只移动可处理的开口端点到唯一精确最近位置，`details` 保留移动事实。等距、闭环、不能落线、塌缩或无效均整批失败，见[端点吸附契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#端点吸附契约)。

## 几何检查与修复

`check_geometry` 诊断单要素有效性，`repair_geometry` 修复并保留退化结果，两者不替代跨要素拓扑检查。输入、字段、修复、NULL/EMPTY、未知 CRS 和失败诊断见[几何检查与修复契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#几何检查与修复契约)。

## 面叠检查

`check_polygon_overlap` 报告同层面要素的正面积交集，来源、面积单位和稳定去重见[面叠检查契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#面叠检查契约)。

## 面邻检查

`check_polygon_adjacency` 报告有效面之间的精确公共线，点接触不报，正面积重叠失败，多部件和孔洞共同参与。见[面邻检查契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#面邻检查契约)。

## 面缝检查

`check_polygon_gap` 只报告显式覆盖范围减去面整体覆盖后的缺口，不自动填补。见[面缝检查契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#面缝检查契约)。

## 参考吸附

`snap_geometry` 将输入顶点匹配到固定参考顶点，要求投影 CRS、有限非负容差和确定决胜；无效输出失败，见[参考吸附契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#参考吸附契约)。

## 使用方式

公开参数和资源 locator 遵循 [Develop 资源与执行规范](../../../docs/spec/workflow/Develop资源与执行.md#算子契约分层)，执行期访问计划由后端可信注入。HTTP 封装、认证和错误响应见 [HTTP 协议](../../../docs/spec/workflow/HTTP协议.md)。

`OPERATORS` 是注册事实，`get_operator` 取实现，`list_operators` 生成协议元数据，`GET /api/operators` 供发现。DAG、引用解析和端口适配由公共 `WorkflowRuntimeProvider` 负责。

## 新增算子开发指南

1. 在职责对应文件实现函数和元数据，使用 `OperatorMetadata`、`OperatorParam`、`OutputPort`。
2. 通过 `register_operator` 写入分类 `OPERATORS`，由 `__init__.py` 汇总，不维护第二份元数据。
3. 明确 `execution_modes`、effects、端口、公开参数和类别路径，内部 `data_type` 不直接暴露为 HTTP 模型。
4. 补行为和发现回归，使用标准门禁核对元数据、分类、授权和端口。

详细规则统一见[算子元数据与实现规范](../../../docs/spec/workflow/算子元数据与实现.md)。

## 测试

```bash
make test-geopython-workflow
make test-module MODULE=engines
```

门禁覆盖依赖准备、GDAL/栅格/矢量、元数据、端口和 API 契约。注册数量以当前注册表为准。确定性测试不能外推跨模块、产品镜像或 Hosted 业务验收。

## 故障排查

| 问题 | 处理 |
|---|---|
| 原生库或导入失败 | 使用标准 GeoPython 环境和生命周期入口，不在宿主全局 Python 另装依赖 |
| 算子缺失或分类异常 | 核对分类模块、`__init__.py`、`execution_modes` 和当前注册表 |
| 元数据/端口不一致 | 用 `list_operators()` 与公共校验器核对正式协议 |
| 参数或资源访问失败 | 区分公开 locator、执行参数、access plan 和授权，不把原始路径写入请求 |

## 参考资料

- [工作流计算引擎接口规范](../../../docs/spec/addp工作流计算引擎接口规范.md)
- [矢量算子契约](../../../docs/spec/workflow/矢量算子契约.md)
- [栅格算子契约](../../../docs/spec/workflow/栅格算子契约.md)
- [ADDP 开发原则](../../../docs/spec/addp开发原则.md)

## DEM 与水文

`raster_hand_d8`、`raster_curvature`、TPI、TRI、粗糙度、TWI、SPI 共用 DEM 准入、完整邻域、米制、原网格和 COG 规则。曲率方向、九点指标、坡度精度和水文失败边界以[DEM 与水文算子](../../../docs/spec/workflow/DEM与水文算子.md)及[栅格算子契约](../../../docs/spec/workflow/栅格算子契约.md)为准。本文不重复公式。

## 分类栅格

`raster_region_group` 按 4/8 邻接生成局部标签，`raster_boundary_clean` 支持 1/2 轮，`raster_sieve` 在 `min_pixels` 与 `min_area_m2` 中二选一，支持保护值和精确阈值。原始无效区、连通规则、临时文件和失败清理统一见栅格契约。

## 邻域统计

`raster_focal_statistics` 复用窗口、有效性、halo、边缘和 NoData 规则，先按原生类型判无效，再转 Float64。中心无效为 NaN、边缘不补零，结果沿原网格保存并清理中间文件。

## 整幅与分区统计

整幅百分位、栅格分区、矢量分区、分类频数和加权统计使用统一有效像元、容差、语言诊断和结果保真规则。整幅与多百分位矩阵、栅格／矢量面来源和物理回读的差异见[分区统计](../../../docs/spec/workflow/栅格采样统计与分类.md#分区统计)和[验收专题](../../../docs/spec/addp栅格计算与成果契约规范.md#六验收入口与有效结论)。

## 栅格采样

`raster_sample_points`、`raster_sample_lines` 按明确采样方式和有效性返回原值；点、线、沿线窗口、分页和单位规则不在本 README 重复定义，见正式栅格采样规范。

## 线端延伸

`extend_line_endpoints` 只沿端点方向延伸到确定目标，无法唯一命中或生成无效几何时失败。字段、单位和来源保真见矢量拓扑契约。

## 线端修剪

`trim_line_endpoints` 只裁剪端点，不隐式吸附或修复其他拓扑。严格容差、方向和空结果规则见矢量拓扑契约。

## 节点提取

`extract_line_nodes` 只输出由明确拓扑规则提取的节点和来源，不把近接或几何修复当作节点生成。

## 包含与相交筛选

空间关系筛选必须显式选择关系和方向，保留来源与属性，不把空结果当作权限失败。详细谓词和边界见矢量算子契约。

## 泰森多边形

`voronoi` 要求有限二维点和明确边界，重复点、无效值和不可构面结果按正式失败规则处理。

## 普通与多距缓冲统一

普通和多距缓冲均处理单图层，距离使用输入 CRS 的已知线性单位。多距离结果保留距离来源，禁止通过未登记的 `batch_centroid` 或旧参数兼容。

## 建筑轮廓与屋面

建筑规整、融合、补面、分割、屋面分层和高程对齐由[建筑处理与矢量叠加](../../../docs/spec/workflow/建筑处理与矢量叠加.md)统一定义，本文只保留入口导航和失败边界。

## 几何变换与量测

`vector_reproject`、面积、长度、边界和距离量测均要求 CRS 与单位明确。地理坐标不直接当米制输入，失败时保留原来源和诊断。

## 多部拆分

`split_multipart` 按显式部件顺序拆分并保留来源、部件号和全部属性，不借此修复无效几何。

## 顶点提取

`extract_vertices` 按原几何顺序输出顶点和来源索引，闭环首尾、部件和孔洞角色按正式契约保留。

## 通视与可视域

`raster_line_of_sight` 和 `raster_viewshed` 要求投影栅格、明确观察点和高程单位，遮挡、边界和 NoData 结果以 DEM 契约为准。失败不生成部分成功结果。

## 面连通分组

`group_polygon_components` 按精确面相交关系分组，保留来源与全部属性，不替代面邻、重叠或缝隙检查。
