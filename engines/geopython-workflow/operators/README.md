# GeoPython Workflow 算子模块

GeoPython Workflow 的空间算子模块，采用模块化架构设计，底层使用 GeoPandas / Shapely 与 GDAL 提供矢量和栅格分析能力。

## 栅格计算

**插值与密度**　同投影 CRS 的模板只供网格和坐标系，支持有限可逆的矩形、旋转和剪切网格，不继承 NoData、mask 或 alpha。共用分块、COG 保存和失败清理，无新增权限或依赖。

- `raster_interpolate_idw` 属基础计算。二维 Point 指定数值字段，拒绝重复 XY 或非法值。power 取 1／2／3（默认 2），默认全体，米制半径含边界。`min_points` 正整数默认 1，`max_points` 省略不限，否则正整数且不小于前者。先精确筛半径，再按距离平方、X、Y 取最近 N 点。精确重合保原值，否则支撑不足为 NaN。同网格单波段 Float64。[完整IDW契约](../../../docs/spec/workflow/栅格算子契约.md#点数据idw插值)

- `raster_point_density` 按记录累加，重复 XY 分计，原生整数精确累计。单位 points/m²，加权为 weight/m²。[完整点密度契约](../../../docs/spec/workflow/栅格算子契约.md#米制圆形点密度栅格)

- `raster_line_density` 全量校验二维 LineString／MultiLineString。重复、重叠、折返按原段累加，所有分量用原要素权重。解析裁圆，四次核沿段解析积分，有理区间最终舍入，禁 buffer、epsilon 或离散采点。相切为有效 0。Float64 单位 metre/m²，加权为 weight/metre。[完整线密度契约](../../../docs/spec/workflow/栅格算子契约.md#米制圆形线密度栅格)

两种密度以像元中心和显式米制半径计算。`method=uniform/quartic` 默认 uniform，点数或圆内米制线长除完整圆面积。quartic 用二维四次核，中心最大、边界为 0。无支持返回有效 0（点含空批）。可选 weight_field 逐项乘有限非负权重，不按总权重归一化。缺失、负值即使在范围外也整次失败。省略保原单位，全 1 须与未加权数值、mask 一致。

栅格统计与取样见[邻域](#邻域统计)、[整幅与分区](#整幅与分区统计)、[点位与沿线](#栅格采样)。

通用算子由 [raster_compute.py](raster_compute.py) 聚合，分类与算子归属见[算子分类](#算子分类)。栅格通过当前 execution 的 `raster` / `raster_tiles` 私有对象在 DAG 中流转；公开资源使用 ResourceLocator，由 Develop 派生访问计划，不能用原始路径或普通 JSON 代替栅格端口。

| 阅读目的 | 正式契约 |
| --- | --- |
| 公开资源、内部对象、生命周期与有效像元 | [资源与执行模型](../../../docs/spec/addp栅格计算与成果契约规范.md#二资源与执行模型) |
| 逐项参数、网格与数值规则；裁剪、重分类、聚合、转面、栅格化及各类统计、邻近距离、OIF 与蚕食 | [栅格算子契约](../../../docs/spec/workflow/栅格算子契约.md#栅格计算契约) |
| 跨文件加权、RGB 通道、多文件拼接与局部更新的节点组合 | [常用组合](../../../docs/spec/addp栅格计算与成果契约规范.md#41-常用组合) |
| 批量切片的网格、命名、目标范围与逐片身份 | [自动批量切片约定](../../../docs/spec/addp栅格计算与成果契约规范.md#42-自动批量切片约定) |
| 部分发布、发布未知与清理失败时的确认事实 | [发布失败事实](../../../docs/spec/addp栅格计算与成果契约规范.md#43-发布失败事实) |
| 运行／等待额度与进程缓存 | [资源准入](../../../docs/spec/workflow/栅格算子契约.md#geopython-栅格资源准入)、[引擎资源配置](../../../docs/spec/addp栅格计算与成果契约规范.md#五引擎资源配置) |
| 标准门禁、Native 与各项真实链路的验收范围 | [验收入口与有效结论](../../../docs/spec/addp栅格计算与成果契约规范.md#六验收入口与有效结论) |

`raster_proximity`支持已知线性单位二维投影下的北向矩形与正交旋转像元，按完整仿射列／行轴的精确长度平方选择最近目标，点积精确为0且行列式为负，不设epsilon；同尺寸／完整网格／Float64／NaN／米制单位保持，目标0、无效不作障碍。原北向方形结果逐值保持；蚕食仍只允许北向方形。共享唯一精确下包络、32字节／像元私有预留及临时磁盘保护／COG／失败清理，不新增算子或参数；一般剪切、单轴镜像、测地和成本距离不在本扩展内。详细数值与准入见栅格算子契约。

`raster_slope`沿原入口支持北向矩形与保持北向轴手性的严格正交旋转矩形：完整仿射两轴点积精确为0、行列式为负，不设epsilon。Horn 3×3按实际轴长及CRS米制换算计算梯度模长；仅执行私有DEM使用等长北向计算网格，不重采样，COG保留原六项仿射及CRS。原北向像元结果、degree／percent、完整九点有效性和COG保存保持；等值线及D8的北向准入保持。Linux及独立Hosted分别验收，不由本地结果替代。

`raster_aspect`复用坡度的严格正交网格准入与 Horn 3×3，按列轴、行轴实际长度换算后，将下坡方向转到投影坐标轴。输出投影网格北起顺时针的 [0,360) 角度，平地、边缘与任一无效邻点均为 NoData。保持原北向结果、六项仿射、CRS 及 COG 保存契约。

`raster_hillshade`复用严格正交网格准入与 Horn 3×3。用户按投影网格北起顺时针指定光源，Runtime 按实际像元轴长计算并将光源方位换算到像元坐标。保留原北向灰度、平地和背光有效值、九点有效性、六项仿射、CRS 与 COG 保存。

### 本模块实现注意

- `raster_mosaic`：显式源 mask 在分块有效性计算后转为各波段 NoData，避免 GDAL 同时遇到 mask 和 NoData 时忽略 mask；原始源保持不变。
- `raster_save_tiles`：每次只物化与编码一片，随后清除该片中间文件；源快照和逐片摘要保留至执行结束，摘要内存随片数增长。

`raster_to_cog` 是唯一通用 COG 转换入口，支持受控 direct 调用；`raster_inspect` 是只读媒体元数据 direct 入口，不进入工作流面板；其余通用栅格算子在工作流中运行。`raster_operators.py` 的 `build_raster_mosaic` 继续服务 Manager 目录型业务数据集，两者复用同一 COG 编码实现。

D8汇流累积`raster_flow_accumulation_d8`仅有一个`measure=count/area`选择器，默认count沿原图不计自身；area包含自身并按投影网格及CRS线性单位换算平方米（波段单位m2）。共用完整图校验与计数核心，矩形像元允许，面积数值无法有限正表示或累积溢出失败；不表示椭球面积或径流，汇水点吸附仍须显式提供未加权计数。详见[栅格算子契约](../../../docs/spec/workflow/栅格算子契约.md)。

## 目录结构

| 文件 | 职责 |
| --- | --- |
| [base.py](base.py) / [__init__.py](__init__.py) | 内部元数据模型、分类与注册工具；聚合算子并生成标准公开元数据 |
| [io_operators.py](io_operators.py) | 数据加载与保存 |
| [geometric_operators.py](geometric_operators.py) / [spatial_relations.py](spatial_relations.py) / [properties_operators.py](properties_operators.py) | 几何处理、空间关系与几何属性 |
| [data_operations.py](data_operations.py) / [attribute_operators.py](attribute_operators.py) / [filter_operators.py](filter_operators.py) | 数据操作、属性计算与筛选 |
| [format_operators.py](format_operators.py) / [spatial_transform_operators.py](spatial_transform_operators.py) | WKT 格式与坐标参考转换 |
| [raster_compute.py](raster_compute.py) / [raster_band_recommendation.py](raster_band_recommendation.py) | 通用栅格计算与波段组合建议 |
| [raster_operators.py](raster_operators.py) / [vector_tile_operators.py](vector_tile_operators.py) | Manager 栅格镶嵌与矢量瓦片成果生成 |
| [netcdf.py](netcdf.py) / [grib.py](grib.py) | 单文件数值容器的只读目录及有界切片；复用共享预览协议，分别声明原存储值和原单位解码值 |
| [gdal_vector_dataset.py](gdal_vector_dataset.py) | GDAL 矢量数据集批协议 |

## 算子分类

`load` 对空间文件、Parquet 与 Feather 按源 Schema 保留可空整型与布尔型，避免空值导致整型提升为浮点并损失精度；统一使用 Arrow→pandas 的选择性类型映射，其他字段不按取值重新推断。空间文件按 Arrow 几何声明解码并保留真实几何列，不固定写入 `geometry` 或覆盖同名业务列；无物理名时可显式绑定无冲突的逻辑几何名。边界与验证见[文件字段类型契约](../../../docs/spec/workflow/矢量算子契约.md#load-文件字段类型契约)。

分类由 Runtime 的 `OperatorCategory` 声明。工作流面板只显示支持 `workflow` 的算子，实际数量以当前注册表为准。所有分组名称为四个字，`category` 为末级组名，`category_path` 为完整两级目录；同级顺序由 Runtime 分类声明决定。

| 一级分组 | 二级分组 | 数量 | 算子 |
|---|---|---:|---|
| 通用处理 | 数据读写 | 2 | `load`、`save` |
| 通用处理 | 字段处理 | 5 | `add_field`、`calculate_field`、`rename_fields`、`drop_fields`、`type_cast` |
| 通用处理 | 数据清洗 | 2 | `fill_null`、`drop_duplicates` |
| 通用处理 | 数据筛选 | 5 | `filter_by_attribute`、`sort_by_field`、`select_top_n`、`sample`、`random_split` |
| 通用处理 | 数值统计 | 4 | `normalize_field`、`encode_categorical`、`bin_field`、`aggregate` |
| 矢量处理 | 几何构造 | 8 | `buffer`、`centroid`、`representative_point`、`convex_hull`、`minimum_rotated_rectangle`、`envelope`、`voronoi`、`batch_buffer` |
| 矢量处理 | 几何整理 | 20 | `building_regularize`、`building_fusion`、`building_supplement`、`building_split`、`building_roof_sections`、`building_elevation_align`、`building_roof_profile`、`building_roof_levels`、`building_roof_parts`、`simplify`、`dissolve`、`check_geometry`、`repair_geometry`、`snap_geometry`、`snap_line_endpoints`、`extend_line_endpoints`、`trim_line_endpoints`、`group_polygon_components`、`split_multipart`、`extract_vertices` |
| 矢量处理 | 拓扑检查 | 9 | `check_polygon_overlap`、`check_polygon_adjacency`、`check_polygon_gap`、`check_dangling_points`、`check_line_proximity`、`check_line_overlap`、`check_line_self_overlap`、`check_line_intersection`、`check_line_self_intersection` |
| 矢量处理 | 线网处理 | 7 | `polygonize`、`extract_polygon_rings`、`split_line_intersections`、`group_line_components`、`merge_line_chains`、`normalize_line_network`、`extract_line_nodes` |
| 矢量处理 | 叠加分析 | 4 | `intersection`、`union`、`difference`、`clip` |
| 矢量处理 | 空间关系 | 3 | `contains`、`intersects`、`distance_to` |
| 矢量处理 | 几何量测 | 3 | `get_area`、`get_length`、`get_bounds` |
| 矢量处理 | 要素筛选 | 3 | `filter_by_geometry_type`、`drop_null_geometry`、`split_by_area` |
| 矢量处理 | 坐标转换 | 1 | `vector_reproject` |
| 矢量处理 | 格式转换 | 2 | `load_from_wkt`、`export_to_wkt` |
| 矢量处理 | 成果生成 | 1 | `vector_to_pmtiles` |
| 栅格处理 | 数据读写 | 3 | `raster_load`、`raster_save`、`raster_save_tiles` |
| 栅格处理 | 网格处理 | 3 | `raster_reproject`、`raster_resample`、`raster_align` |
| 栅格处理 | 范围处理 | 5 | `raster_clip`、`raster_mosaic`、`raster_update`、`raster_tile`、`raster_footprint` |
| 栅格处理 | 波段处理 | 2 | `raster_stack`、`raster_select_bands` |
| 栅格处理 | 基础计算 | 6 | `raster_band_math`、`raster_aggregate`、`raster_proximity`、`raster_interpolate_idw`、`raster_point_density`、`raster_line_density` |
| 栅格处理 | 分类处理 | 6 | `raster_reclassify`、`raster_nibble`、`raster_boundary_clean`、`raster_sieve`、`raster_region_group`、`raster_thin` |
| 栅格处理 | 地形分析 | 13 | `raster_slope`、`raster_aspect`、`raster_hillshade`、`raster_curvature`、`raster_tpi`、`raster_tri`、`raster_roughness`、`raster_twi`、`raster_spi`、`raster_elevation_profile`、`raster_contour`、`raster_line_of_sight`、`raster_viewshed` |
| 栅格处理 | 水流分析 | 5 | `raster_fill_depressions`、`raster_flow_direction_d8`、`raster_flow_accumulation_d8`、`raster_flow_accumulation_weighted_d8`、`raster_flow_length_d8` |
| 栅格处理 | 汇水分析 | 4 | `raster_drainage_basins_d8`、`raster_snap_pour_points`、`raster_watershed_d8`、`raster_subcatchments_d8` |
| 栅格处理 | 河网分析 | 5 | `raster_stream_order_d8`、`raster_stream_link_d8`、`raster_stream_to_vector_d8`、`raster_distance_to_stream_d8`、`raster_hand_d8` |
| 栅格处理 | 格式转换 | 2 | `raster_polygonize`、`vector_rasterize` |
| 栅格处理 | 栅格统计 | 10 | `raster_statistics`、`raster_cut_fill`、`raster_surface_area`、`raster_zonal_statistics`、`raster_focal_statistics`、`raster_vector_zonal_statistics`、`raster_sample_points`、`raster_sample_lines`、`raster_recommend_band_combination`、`raster_histogram` |
| 栅格处理 | 栅格检查 | 2 | `raster_info`、`validate_cog` |
| 栅格处理 | 成果生成 | 3 | `raster_to_cog`、`raster_build_overviews`、`build_raster_mosaic` |

`raster_inspect`、`crs_to_projjson` 和 GDAL vector dataset 批协议算子仅供受控 direct 调用，不进入工作流面板计数。分类调整不改变算子身份、参数、端口和已有工作流定义；不增加第三级目录或前端名称映射。原像元计算拆为基础计算、分类处理、地形分析、水流分析、汇水分析和河网分析；转面／栅格化归格式转换，等值线归地形分析，河网转线归河网分析。

D8流长只保留`raster_flow_length_d8`一个入口，必填`method=downstream`／`upstream_longest`分别计算下游／上游最长流长；原独立上游ID删除，旧DAG需显式改写，不保留兼容别名。两种模式的米制、中心步长、开放边界、无效覆盖和严格图校验保持。

“多距缓冲”（`batch_buffer`）把同一图层的多距离完整缓冲展开为一个图层，保留源属性和 CRS 并追加 `distance` 列，源列重名时报错；可直接接现有保存节点。删除“多图质心”（`batch_centroid`）的函数与入口，多个图层分别连接普通 `centroid`，旧 ID 不保留别名。普通缓冲和质心均已对单图层逐要素执行。“外包矩形”（`envelope`）为轴对齐包络。输入输出与验证边界见[多距缓冲与质心入口契约](../../../docs/spec/workflow/建筑处理与矢量叠加.md#多距缓冲与质心入口契约)。

## 融合几何

`dissolve(input_gdf,id_field,group_fields)` 按显式字段组合求面并集，[]为全局，空值保留成组。result保分组字段、fusion_id/member_count，members保全部来源属性和原始几何；不取首值、不隐式sum/mean、不保留by旧路线。见[融合几何契约](../../../docs/spec/workflow/建筑处理与矢量叠加.md#融合几何契约)。

## 联合叠加

`union(input_gdf, gdf_b, id_field, reference_id_field)` 只接受两个有效二维面图层及显式来源 ID，同层正面积重叠拒绝。输出交叠、仅 A、仅 B 三类完整面结果，保留双方属性与来源，缺侧为真实空值；不额外报共边／共点、不拆多部件、不自动改名或修复。旧 gdf_list 多层路线删除；边界见[联合叠加契约](../../../docs/spec/workflow/建筑处理与矢量叠加.md#联合叠加契约)。

## 裁剪几何

`clip(input_gdf, mask_gdf, id_field)` 按整体面掩膜逐 A 求完整交集，保留 A 的来源与全部业务属性；共边、共点和 GeometryCollection 不按维度丢弃，多部件不拆行。空掩膜返回保完整 Schema 的空结果。与逐对保留 A/B 属性的 intersection 及整体范围扣除的 difference 边界见[裁剪几何契约](../../../docs/spec/workflow/建筑处理与矢量叠加.md#裁剪几何契约)。

## 拓扑构面

`polygonize` 从线网提取闭合面，面结果 `result` 与余线诊断 `diagnostics` 可分别连接 `save`。输入限制、交点打断与去重、孔洞、诊断含义和内存边界统一见[拓扑构面契约](../../../docs/spec/workflow/矢量算子契约.md#拓扑构面契约)。

## 重合规整

`normalize_line_network` 按原始顶点、精确交会和重合端点细分线网，默认输出唯一边，`members` 保留每次原始经过及全部业务属性。共享边不选主来源、不吸附或补缝、不自动合并链路。双端口、方向、编号与零长度段的边界见[重合规整契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#重合规整契约)。

## 链路合并

`merge_line_chains` 在全图非分支端点处按显式业务字段精确同值串联。默认 `result` 保存链路和共同属性，`members` 保存每个原始部件、全部原属性及沿链顺序／反向标记；两个端口分别接既有 save。输入需先处理未打断交会、内部自交和重合；完整边界与稳定编号见[链路合并契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#链路合并契约)。不选择主路、不吸附或修复。

## 连通分组

`group_line_components` 按原始线部件的精确 XY 相交关系传递归组，每部件保留来源、全部属性和原几何；同源不相连部件可以分属不同组。稳定编号、空批及保存边界见[连通分组契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#连通分组契约)。只分组，不打断、吸附、合并或修复。

## 交点打断

`split_line_intersections` 以`scope=between`处理跨要素点交会；显式`scope=all`统一处理要素内部及跨要素的全部精确点交会，共用原始段切分主路径。每片保留原属性、来源、原方向和部件／片段编号，同一XY的多次经过分别切分，任何正长度重合均整批拒绝。闭环接缝、重复坐标、范围拒绝及保存规则见[交点打断契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#交点打断契约)。

## 线内自交

`check_line_self_intersection` 报告同一线要素内部的孤立点交会，每源按 XY 去重，保留来源，不改线。相邻段、闭环首尾、跨部件接触与自叠位置排除规则见[线内自交契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#线内自交契约)。

## 线交检查

`check_line_intersection` 逐对报告不同线要素的精确点交会，每对按 XY 去重，保留双方来源，只检查不改线。十字、T形、端点接触及重合不造点等边界见[线交检查契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#线交检查契约)。

## 线内自叠

`check_line_self_overlap` 检查同一个线要素内部的重复走线和部件间重合，每源汇总去重后报告来源、线和长度，只检查不修复。重复次数、点交集和保存边界见[线内自叠契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#线内自叠契约)。

## 面界提取

`extract_polygon_rings` 按原始面部件的外环、内环逐环生成闭合线，保留来源、全部属性、原始坐标、起点及方向，共有边和重复面分别保留。`ring_id`为本次结果内唯一环号，`source_id/part_no/ring_no/is_hole`记录原始面及环角色；不计算度量、去重或修复。来源字段冲突及后续显式重命名规则见[面界提取契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#面界提取契约)。

## 线叠检查

`check_line_overlap` 逐对报告不同线要素的精确重合段、双方来源与长度，只检查不改线。点接触、单要素内部重复、长度单位与逐对计数边界见[线叠检查契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#线叠检查契约)。

## 悬点检查

`check_dangling_points` 报告去重平面线网中度为一的端点，并逐条关联原始来源 ID。它不修改线、吸附或判断质量，连接语义与构面余线的区别见[悬点检查契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#悬点检查契约)。

## 近接检查

`check_line_proximity` 复用源线悬点提取；精确落在任一参考线上的点整体排除，其余逐参考要素报告严格容差内的原悬点、双方来源、距离和最近位置。只检查不改线，详见[近接检查契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#近接检查契约)。

## 端点吸附

`snap_line_endpoints` 将可仅移动原始开口部件端部完整处理的悬点，一次移到严格容差内参考线的唯一精确最近位置。默认`result`保留原业务属性与部件，`details`保留原端点Point、双方来源和全部移动事实；等距异点、内部／闭环覆盖、不能精确落线或塌缩／无效时整批失败。复用近接候选内核，不改变近接检查的诊断语义，详见[端点吸附契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#端点吸附契约)。

## 几何检查与修复

`check_geometry` 追加单要素有效性诊断，`repair_geometry` 修复无效几何并保留退化结果；它们不替代跨要素拓扑检查。二维输入、字段冲突、修复方法、属性与空缺失值保留规则见[几何检查与修复契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#几何检查与修复契约)。 两者既有输入拒绝与检查的输出字段配置错误沿统一v3诊断展示，不回显自定义字段名；原生失败不冒充参数错误，NULL/EMPTY/未知CRS和原修复规则不变。

复查请设置新的结果字段名，保留修复前诊断。

## 面叠检查

`check_polygon_overlap` 检查单个面图层内要素对的正面积交集。来源标识、稳定去重、面积单位、接触与空结果、容量及保存边界统一见[面叠检查契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#面叠检查契约)。

## 面邻检查

`check_polygon_adjacency`逐对提取有效非空面的精确公共线，保双方来源和原单位长度，点接触不报告、正面积重叠整批拒绝。多部件及孔洞边界共同参与，所有公共线段保留在一行MultiLineString；不吸附、补缝或修复，详见[面邻检查契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#面邻检查契约)。

## 面缝检查

`check_polygon_gap` 检查显式覆盖范围减去待检查面整体覆盖后的缺口，只报告面几何和面积，不自动填补。范围孔洞、空输入、结果顺序、面积单位及保存边界统一见[面缝检查契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#面缝检查契约)。

## 参考吸附

`snap_geometry` 将输入原始顶点一次匹配到固定参考图层的原有顶点。投影 CRS、容差单位与严格边界、等距决胜、无效输出拒绝及容量限制统一见[参考吸附契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#参考吸附契约)。 既有源／参考准入、CRS和有限非负容差拒绝接入统一v3诊断，零容差、NULL/EMPTY和空参考行为保持；原生异常或吸附后无效仍为执行失败，不回显用户字段、坐标或参数值。

## 使用方式

工作流定义、公开资源参数和执行期访问计划遵循 [Develop 资源与执行规范](../../../docs/spec/workflow/Develop资源与执行.md#算子契约分层)。用户与 AI 侧保存公开参数，由后端完成资源适配并注入可信租户和执行授权；不得把内部连接示例当作完整可执行请求。HTTP 封装、授权与错误响应统一见 [HTTP 协议](../../../docs/spec/workflow/HTTP协议.md)。

包内 `OPERATORS` 保存注册结果，`get_operator(name)` 获取实现函数，`list_operators()` 生成 `addp.workflow/v1` 标准元数据。服务通过 `GET /api/operators` 发布发现结果，业务模块通过 `WorkflowRuntimeProvider` 消费。DAG、引用解析和端口适配见 [workflow_engine.py](../workflow_engine.py)与[公共执行核心](../../../common-python/addp_common/workflow_runtime/)。

## 新增算子开发指南

1. 按上面的目录职责选择实现文件，在同一模块定义函数和元数据。命名、active geometry 访问和函数参数要求遵循[算子实现规范](../../../docs/spec/workflow/算子元数据与实现.md#算子实现规范)。
2. 使用 [base.py](base.py) 的 `OperatorMetadata`、`OperatorParam` 和 `OutputPort`，显式声明执行模式、effects 与端口；必填字段、类型与多端口规则统一见[算子元数据规范](../../../docs/spec/workflow/算子元数据与实现.md#算子描述结构)，不在此另维护模型模板。
3. 通过 `register_operator(metadata, func)` 写入分类模块的 `OPERATORS`，再由 [__init__.py](__init__.py) 汇总并维护必要导出。`OperatorMetadata.to_runtime_dict()` 生成内部注册结构，`list_operators()` 统一转成协议字段；不另维护第二份 API 元数据。
4. 补充算子行为和注册发现验证，通过下面的标准入口检查实际元数据、分类、执行模式、effects 和端口；需要公开资源适配时同步遵循 Develop 分层契约。

内部 `OperatorParam.type` 表示 input/output/param 角色，`data_type` 表示内部数据类型；公开 `parameters[]` 由统一出口转换，不能把内部模型字段原样当作 HTTP 契约。分类由 `OperatorCategory` 的两级元组声明，序列化时生成末级 `category` 和完整 `category_path`；同级顺序由枚举声明决定，完整算子归属见[算子分类](#算子分类)。

## 测试

在仓库根目录使用标准入口：

```bash
make test-geopython-workflow
```

该入口准备本 Runtime 的原生依赖环境，覆盖真实 GDAL 栅格、矢量、多端口、元数据及 API 契约；元数据与类别回归见 [test_operator_metadata.py](../test_operator_metadata.py)和 [test_non_spatial_operators.py](../test_non_spatial_operators.py)。算子发现验证以当前注册表与 `GET /api/operators` 的对应关系为准，不在测试样例中固定可能随扩展变化的数量。

完整 owner 门禁为 `make test-module MODULE=engines`。协议元数据的独立校验方法见[公共校验入口](../../docs/README.md#元数据校验)，测试层级与真实运行验收分别见[测试与验收规范](../../../docs/spec/addp测试与验收规范.md)及[运行说明](../docs/geopython-workflow容器管理指南.md#验证)。确定性回归不替代跨模块或产品镜像验收。

## 故障排查

| 问题 | 核对入口 |
| --- | --- |
| 导入或原生库错误 | 使用 [GeoPython 标准运行环境](../docs/geopython-workflow容器管理指南.md#本地开发)，检查依赖准备结果，避免在宿主机全局 Python 中另装依赖或绕过标准启动脚本 |
| 算子缺失或分类不符 | 检查分类模块注册、`__init__.py` 聚合和 `execution_modes`；仅供 direct 的算子不进入 workflow 面板 |
| 元数据不完整或端口不匹配 | 按[正式元数据规范](../../../docs/spec/workflow/算子元数据与实现.md)核对实际 `list_operators()` 输出，并使用[公共校验器](../../docs/README.md#元数据校验)检查协议结果 |
| 工作流参数或资源访问失败 | 区分公开参数与 Runtime 执行参数，按 [Develop 资源适配规范](../../../docs/spec/workflow/Develop资源与执行.md)核对 locator 派生、访问计划及授权，不把原始路径写入公开参数 |

## 参考资料

- [工作流计算引擎接口规范](../../../docs/spec/addp工作流计算引擎接口规范.md)
- [矢量算子契约](../../../docs/spec/workflow/矢量算子契约.md)
- [栅格算子契约](../../../docs/spec/workflow/栅格算子契约.md)
- [ADDP 开发原则](../../../docs/spec/addp开发原则.md)

## DEM 与水文

`raster_hand_d8` 提供显式D8方向／河网／DEM的到河网相对高程：全图下游高程不升高、允许平坦，逆坡失败；相对首次河网高程差统一米制，河网与等高非河网0、未到达NoData。三波段及高程单位必填，复用原COG主路径；完整输入／数值／失败边界见平台栅格算子契约。

`raster_curvature`：DEM曲率，`method=mean/profile/tangential/plan`默认mean保留平均曲率；同一完整有效3×3九点等权二次曲面，凸正凹负，单位`1/metre`。profile沿最大坡降方向，tangential沿等高线切向计算法向曲率；plan为等高线水平投影的几何曲率；三种方向方法九点严格等高平地为0、其他零梯度点NoData；无完整邻域NoData。显式波段与高程单位，复用原COG主路径，详见平台栅格算子契约。

`raster_tpi`计算完整有效3×3窗口的中心高程减周围8点等权均值，统一米制，合法零不排除；复用DEM准入、带halo分块、已有raster端口及COG保存。边缘与无效邻域为NaN；原生高差与抵消保留至最终Float64转换，溢出／非零下溢严格失败。详见[栅格算子契约](../../../docs/spec/workflow/栅格算子契约.md#dem-地形位置指数tpi)。

`raster_tri`提供固定3×3 Riley DEM地形崎岖度：中心与8邻居高差平方和开方、统一米制，完整九点有效才计算；水平平地合法0，倾斜平面通常为正。沿用DEM准入、带halo分块、原网格和COG保存，原始高差及平方和保留至最终开方舍入；范围和数值边界见[栅格算子契约](../../../docs/spec/workflow/栅格算子契约.md#dem-地形崎岖度tri)。

`raster_roughness`计算完整有效3×3九点的最大原始高程减最小原始高程，包含中心、统一米制。水平平地合法0、倾斜平面通常为正；保留原始64位高差及最终Float64范围校验，沿用DEM准入、带halo分块、原网格和COG保存。原TPI／TRI／曲率保持，详见[栅格算子契约](../../../docs/spec/workflow/栅格算子契约.md#dem-地形粗糙度roughness)。

TWI只有`raster_twi`一个工作流入口：显式面积m2与degree/percent坡度两源，固定A/方形像元米制边长，零坡度NoData、非零无阈值；既有坡度与D8面积可直接连接，结果是潜在湿润倾向指标，不代表含水量。

SPI只有`raster_spi`一个入口：显式m2汇流面积与degree/percent坡度，固定(A/米制方形像元边长)×tanβ，零坡度0，非零无阈值，输出metre；不取对数或表示实际侵蚀量，原TWI结果保持。

## 分类栅格

`raster_region_group`对相同有效分类的4／8邻接斑块分别编号，按最前原始行列从1排序；保留合法零／负分类、无效覆盖、网格／旋转和CRS／缺定位事实。仅输出同网格Float64／NaN标签，可接现有分区统计和COG保存；编号是本幅局部标签。与筛除共用唯一游程／连通标记和临时文件生命周期，不改变原筛除规则，不新增映射表、权限或依赖；完整数值、清理及验收边界见栅格算子契约。

`raster_boundary_clean`默认一轮，可显式指定`rounds=2`。两轮共用原始全图类别优先级，第二轮以完整首轮结果为基准。详见[栅格算子契约](../../../docs/spec/workflow/栅格算子契约.md)。

`raster_sieve`显式波段／4或8邻接，min_pixels与min_area_m2必须且只能提供一个；后者使用已知线性单位的北向无旋转投影网格平面平方米，允许非方形像元，精确比较、等于阈值保留；原像元模式仍支持旋转及缺定位。按原始连通斑块大小一次冻结，只合并到相邻达标供体，大小并列按较小分类／最前行列决定；无供体保留、不跨无效区、不填洞。可选protected_values保护整类有效像元免于替换，供体仍须原始大小达标；空列表／省略保持原结果，未命中分类允许，非法／重复保护值明确失败。原边界清理／蚕食结果保持。

## 邻域统计

`raster_focal_statistics` 的 12 种方法共用[窗口及有效性规则](../../../docs/spec/workflow/栅格采样统计与分类.md#邻域统计)。先按原生类型判 NoData，再转 Float64，保留 64 位哨兵相邻的有效值。中心无效写 NaN，无效邻居排除，边缘不补零。沿原网格、CRS、有界 halo 和 COG 保存，成功失败均清理。

- 默认 `square_pixels` 用 3、5 或 7 阶方窗。7 阶用 360×360 核心块和三像元 halo。
- `window_type=circle_metres` 用显式正 `radius_metres`，禁传 `window_size`。按中心距离含边界，外接窗口最多 7×7。限已知线性单位的二维投影，北向矩形或正交旋转，轴点积精确为 0，行列式为负。
- `median` 对含中心的有效值排序，偶数取中间两值平均。`percentile` 必填下节列表，每块只读、排序一次，按顺序输出以 `percentile=<Float64 repr>` 描述的波段，COG 保持描述。其他方法禁传列表，含 null。
- `variety` 沿 `mode` 的精确安全整数准入，保留零和负码，禁截断或舍入。计不同编码数，方窗有效结果从 1 到 9、25 或 49。

只有三种加权方法接收 `weights`。矩阵有限非负、至少一个正值，按行列直接对应。方窗同尺寸，圆窗用最小外接方阵（1／3／5／7 阶），圆外须填 0。只计有效正权位置，无支持写 NaN，全 1 方窗复用对应无权结果。

| 方法 | 数值约束 |
|---|---|
| `weighted_mean` | 以有效权重和重新归一化。 |
| `weighted_sum` | 不归一化。精确累加乘积后舍入，保留零与负结果，真实溢出写 NaN。不提供负权卷积或距离核。 |
| `weighted_stddev` | 精确累计一、二阶矩，按总体分母开方并最终舍入。常量或单样本为 0。 |

## 整幅与分区统计

邻域、整幅与分区共用[百分位规则](../../../docs/spec/workflow/栅格采样统计与分类.md#百分位输入插值与排序)。`percentiles` 为非空严格递增的 0–100 有限非布尔实数列表，单项也用列表，旧单值 DAG 须显式改写，整幅结果不再提供 `percentile_value`。按 `h=(n−1)p/100` 线性插值，P50 等于中位数。先判原生有效性，再按 Float64 计算。整幅与分区可省略列表，此时不作百分位排序。提供时同一统计范围只读、私有分块排序及归并一次，留足 2 GiB 磁盘余量，成败均清理。

- `raster_statistics` 保留原只读结果，按序追加 `percentiles=[{"percentile":p,"value":v},…]`。全无效时各值为 null。不采样、不近似、不生成持久成果。
- [栅格分区统计](../../../docs/spec/workflow/栅格采样统计与分类.md#栅格分区统计) `raster_zonal_statistics` 用同网格、同 CRS 双源，同整数码跨非连通区域合并。默认 `summary` 每区一行九列，沿普通表、CSV 与最多 50 行预览。共享排序，不逐区驻留样本或文件句柄。
- [矢量面分区统计](../../../docs/spec/workflow/栅格采样统计与分类.md#矢量面分区统计) `raster_vector_zonal_statistics` 默认每面一行八项，按中心或全部触及覆盖，扣孔洞，重叠独立，逐面释放。保留原属性、几何、行序、索引、CRS 与 GeoPackage 路径，不自动重投影。新增列沿原前缀，重名失败。

两类分区保留空批 Schema。百分位从 1 起按序追加 Float64 `percentile_i/percentile_value_i`，空组或无覆盖保留行和请求值，统计值为 null。单项套件只迁移列表和列名，矩阵与预算不变。

**外部权重**　两类分区均须成对指定同网格 `weights_raster/weights_band`，与百分位互斥。仅在统计所需位置要求有效、有限、非负，不补零或按交叠面积分摊。保留原统计，追加 `weight_sum/weighted_sum/weighted_mean`，全零为 0／0／null，无值均为 null。显式 `include_weighted_stddev=True` 可再加总体 `weighted_stddev`（分母 Σw，零权或空组为 null）。全 1 复用原和、均值和标准差。按块精确累计，最终舍入，真实溢出失败。

**面积权重**　仅矢量面支持 `include_area_weighted=True`。限已知线性单位的二维投影，可用旋转仿射网格。原八项沿 `all_touched`，另按实际正交叠面积追加覆盖平方米、有效覆盖平方米及面积加权均值。可用 `include_area_weighted_stddev=True` 再加同数值单位的总体标准差，常量为 0。无有效面积时均值与标准差为 null。与外部权重、外权标准差及百分位互斥，数值越界失败。

**分类频数**　`method=class_frequency` 按原值计精确安全整数，先判 NoData、mask 和全部 alpha，不应用 scale/offset，不自动对齐。不与百分位或任何加权合用。比例分母为区内有效分类数，无有效分类保留 null 类别、0 计数、null 比例。内存随实际组合及行数增长。

- 栅格按 Int64 分区、类别升序出长表。
- 矢量面须显式指定唯一非空 `id_field`，按面行序、类别升序展开，保留原属性与完整几何。

## 栅格采样

`raster_sample_points` 以同 CRS 二维 Point 取显式波段，保留全部点、属性、顺序、索引和活动几何。追加 nullable Float64 `sample_value` 和 `sample_status=ok/outside/nodata`。原仿射精确判半开边界，支持旋转，先判原生 NoData／mask／alpha，不隐式应用 scale/offset。有效整数须能精确表示，数值越界失败。见[点位栅格采样契约](../../../docs/spec/workflow/栅格采样统计与分类.md#点位栅格采样)。

- 默认 `method=cell` 取所在像元原值。
- `method=bilinear` 按像元中心插值，精确累计后舍入。所有正权位置须有效，精确中心只需一格。范围外为 outside，范围内支持缺失为 nodata，不补边、外推或重新归一化。

`raster_sample_lines`按显式米制间距沿二维LineString生成里程Point，保留起终点、源编号与全部业务属性，再调用唯一点位取样核心提供cell／bilinear值及outside／nodata状态。要求同一已知线性单位二维投影CRS、有效正长度及显式唯一非空来源ID；不自动投影、修复、插补或截断样本数，源值不转高程单位。DEM 沿线高程剖面共用同一取样路径，沿[高程剖面契约](../../../docs/spec/workflow/栅格算子契约.md#dem-沿线高程剖面)显式准入高程单位并输出米制高程。

点位、沿线与剖面复用 GeoPackage 保存，保护原件与旧成果，失败须清理。统计与采样均不新增面板入口或权限。Native、Linux、Hosted、UI 和容量分别取证。原 cell 证据不覆盖双线性插值，多百分位、分类频数及采样扩展的独立 Hosted 范围须单独确认。

## 线端延伸

`extend_line_endpoints` 沿原始开口部件朝外方向，将悬点延伸到显式距离上限内首次参考交点；上限包含等号，共线取入口，同点参考来源全部保留。原顶点、方向及业务属性不变，`details`为原端点指向目标的新增段；方向不一致、不能精确连接或结果无效整批失败。无目标不变，不连锁或隐式修复。详见[线端延伸契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#线端延伸契约)。

## 线端修剪

`trim_line_endpoints` 沿原始悬端向内按原路径搜索首个精确参考交会，共线取入口，累计长度上限含等号，不跨部件或越过原线网分支。保留源属性、方向、行与部件；result为修剪线，details为目标Point及逐端点全部参考来源明细。内部自交／源正长度重合、两端冲突／整段消失或不能精确落线整批拒绝。复用统一参数诊断，详见[线端修剪契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#线端修剪契约)。不自动补缝、吸附或修复。

## 节点提取

`extract_line_nodes`对已打断且无重合线网，按原始部件首尾提取Point节点、度数及完整端部来源Point明细。闭环首尾计两次，同源多部件分别计，拒绝未打断交会／自交／正长度重合，不去重或修复。两端口及原属性、来源与诊断边界见[节点提取契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#节点提取契约)。

## 包含与相交筛选

`contains(input_gdf, gdf_b)` 和 `intersects(input_gdf, gdf_b)` 逐 A 判断与任一 B 的精确关系，仅返回命中的 A 原始行，完整保留几何、属性、类型、索引及行序，不新增或覆盖同名布尔字段，不按匹配数复制 A，不附加 B 属性或要求来源 ID。包含不等于 covers/contains_properly；相交含共点共边。有效有限二维混合几何及空批沿[包含与相交筛选契约](../../../docs/spec/workflow/矢量算子契约.md#包含与相交筛选契约)准入；相同已知二维地理或投影 CRS 均可，地理坐标仍为平面判断，不隐式重投影。空间索引仅选候选，错误接入既有闭合参数诊断。

## 泰森多边形

`voronoi(input_gdf, mask_gdf, id_field)` 必须显式提供源点、覆盖面范围及唯一非空来源标识，仅接受同已知投影CRS的有限有效二维Point和面范围。重复原始XY整批拒绝，不自动去重；单点覆盖整个范围，共线点合法，范围外点也参与竞争。先按原点精确绑定未裁剪分区，再裁覆盖范围，逐源最多一条完整Polygon/MultiPolygon，保留来源和全部业务属性、活动几何名及CRS，不复制范围属性。仅线点接触不输出，空批保Schema，不设置面积阈值；旧无来源单参路线删除。详见[泰森多边形契约](../../../docs/spec/workflow/矢量算子契约.md#泰森多边形契约)。

## 普通与多距缓冲统一

`buffer` 与 `batch_buffer` 统一接收已知投影 CRS 的有效非空有限二维几何，距离沿原单位，不默认为米，不自动投影或修复。距离可正、零、负；resolution 是每四分之一圆的正整数线段数，默认16。普通缓冲保原索引/行数及全部属性，空面仍保行，不新增 distance 字段；多距按数组顺序展开，保重复距离，新增 float64 distance 并保留原有重名保护。两者共用一次源准入及同一几何内核，不自动融合。标量距离、数组、精度、源和 CRS 沿现有 v3 参数诊断闭合登记，详见[统一契约](../../../docs/spec/workflow/建筑处理与矢量叠加.md#普通缓冲与多距缓冲统一契约)。

## 建筑轮廓与屋面

[建筑候选融合](../../../docs/spec/workflow/矢量算子契约.md#建筑候选融合) `building_fusion` 从两至三组实例面中选两组核对分界。可开启[双尺度覆盖复核](../../../docs/spec/workflow/建筑处理与矢量叠加.md#双尺度覆盖复核)查看各组及共同覆盖比例。[建筑补漏](../../../docs/spec/workflow/建筑处理与矢量叠加.md#建筑补漏) `building_supplement` 保留基准建筑，从已核对分界并完成影像复核的候选中择优补入不重叠的建筑。两步均单独输出待复核面。

[高程屋面重建](../../../docs/spec/workflow/建筑处理与矢量叠加.md#高程屋面重建) 使用同网格的 DSM 和 DTM。估高前可选 `building_elevation_align` 修正轮廓，`review` 保留全部原面与判定依据。`building_roof_profile` 识别双坡、单拱和双拱，`building_roof_levels` 识别低平台和突出部。两步可串接，保存完整的 `result` 供 Model3D 使用。可再接 `building_roof_parts` 评估双高区、低连接面、疑似内院与裙房，默认保留原轮廓，另存完整的 `review` 供对照建模。

[屋顶分段候选](../../../docs/spec/workflow/建筑处理与矢量叠加.md#屋顶分段候选) `building_roof_sections` 用两组错位航片、实例和语义掩膜提取待核子面。默认分析长矩形，连接可选的 `reference_parts` 时仅核对完整拼合原面的两个参考子面之间的直线共墙。`candidates` 送影像复核，`review` 保留未分段原面。

[建筑分栋](../../../docs/spec/workflow/建筑处理与矢量叠加.md#建筑分栋) `building_split` 只在同两组证据支持整组分界时用已复核子面替换原建筑。未确认的疑似粘连建筑在结果中保留，同时列入复核。

[建筑轮廓规整](../../../docs/spec/workflow/建筑处理与矢量叠加.md#建筑轮廓规整) `building_regularize` 按朝向拟合正交外墙，将规整面和需复核的原面分开输出。

## 几何变换与量测

简化几何的 preserve_topology 发现类型为 boolean、默认 True，与实际函数一致；仅保单个几何拓扑。量测仍沿原平面坐标单位：面积为单位平方，长度为单位，bounds 为四个坐标列；返回保源几何的 GeoDataFrame 副本，不自动换算米制。简化准入见下文统一契约；量测的几何/CRS/空值政策保持既有范围。

简化几何 `simplify` 的严格准入、原单位非负容差、默认单几何保拓扑、零容差可去共线顶点及空结果保行遵循[矢量算子契约](../../../docs/spec/workflow/建筑处理与矢量叠加.md#简化几何统一契约)。仅检查输入，不自动修复、投影或维持跨要素共享边；参数诊断与计算失败分开。

`convex_hull`（凸包）及`minimum_rotated_rectangle`（最小外接矩形）逐源保行，合法单点/同位点保Point、精确共线保LineString、非共线输出面；单行多部件共同计算，跨行不隐式汇总。唯一实际几何、有效非空有限XY与已知投影准入、属性/index/CRS保护及闭合诊断遵循[统一契约](../../../docs/spec/workflow/矢量算子契约.md#凸包与最小外接矩形统一契约)。`envelope`按[轴对齐契约](../../../docs/spec/workflow/矢量算子契约.md#轴对齐外包矩形统一契约)取逐源全部件极值：同位Point、单轴同位LineString、双轴跨度Polygon；统一已知投影/有限有效XY准入，不扩宽或自动修复。

`centroid`（计算质心）逐源保行，沿投影平面原单位计算原生权重：多点等权、线按原段长、面按扣孔后的面积；混合集合只计最高维度，重复贡献保留。面外/孔内/线外Point正常成功，不当作沿线中点、中心线或面内代表点。唯一实际几何/有效非空有限XY/已知投影、属性与index保护及闭合诊断见[统一契约](../../../docs/spec/workflow/矢量算子契约.md#计算质心统一契约)。不新增weight参数或batch_centroid入口，不自动修复/投影/融合。

`representative_point`（面内点）只接投影CRS下有效非空有限XY Polygon/MultiPolygon，逐源取最大净面积部件，精确等面积原部件顺序；原生求点后必须严格位于选中部件和原源内部，否则整批计算失败，不挪点/换次优。保属性类型/null/index/CRS及实际几何列，唯一Point图层输出；无数值参数或point_on_surface别名。详见[面内点契约](../../../docs/spec/workflow/矢量算子契约.md#面内点统一契约)。

`get_area`、`get_length`及`split_by_area`遵循[统一量测契约](../../../docs/spec/workflow/矢量算子契约.md#面积长度与面积分流统一契约)：已知投影原单位、有效有限XY，NULL拒绝、EMPTY0保行；面积扣孔洞、周长计全部环，集合/重复部件按原生贡献累加不融合。普通area/length列更新，活动几何重名报错；面积分流复用唯一面积计算，有限非负threshold，large严格大于、small小于等于，每源恰入一端口。

`distance_to`按[距离契约](../../../docs/spec/workflow/矢量算子契约.md#distance_to-活动几何列)逐源计算到目标整体的最近平面距离：双方有效非NULL/整体非EMPTY有限XY及相同已知投影，空目标拒绝，空源仍验全部输入后返回空结果；原单位、源字段（包括已有非活动几何列）及distance更新/几何重名规则保留，不输出最近目标ID或边界距离，不自动修复/投影或补无效距离。

获取边界框 `get_bounds` 只追加原XY四极值，可用已知二维地理/投影CRS；NULL拒绝，合法EMPTY四值为空，活动几何与minx/miny/maxx/maxy重名拒绝，具体以[矢量算子契约](../../../docs/spec/workflow/矢量算子契约.md#获取边界框统一契约)为准。

## 多部拆分

`split_multipart(input_gdf,id_field)`按源行/原部件顺序生成单部件，完整保留来源属性并追加source_id/part_no；单部件保一行，面孔洞不拆出，重复部件不去重。GeometryCollection、NULL/EMPTY及固定字段重名明确拒绝，已知二维地理/投影CRS沿原坐标不变。边界以[多部拆分契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#多部拆分契约)为准。

## 顶点提取

`extract_vertices(input_gdf,id_field)`逐原始坐标位置输出Point，保闭环首尾、重复坐标/部件/孔洞及全部来源属性，追加source_id/part_no/ring_no/vertex_no/vertex_id；不去重、不补交点或计算网络度数。部件和源准入复用多部拆分，原XY/CRS不变；GeometryCollection/NULL/EMPTY及固定字段重名整批拒绝。完整规则见[顶点提取契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#顶点提取契约)。

## 通视与可视域

`raster_line_of_sight`与`raster_viewshed`共用严格正交网格准入：已知线性单位二维投影，轴点积精确为0、行列式为负，支持北向矩形和正交旋转矩形；按完整六参数仿射定位与计算米制距离，不设epsilon，剪切和单轴镜像拒绝，不改变其他DEM准入。可视域采用显式米制半径和同网格Byte三态（遮挡0／可见1／路径未知2，半径外及无效目标NoData255），半径等号纳入、精确重合中心可见。原两点结果、逐格地表、贴地／格角／格边、NoData优先级、源瓦片缓存和块写保持，沿原COG保存及失败清理，不计容量认证。正交旋转扩展的Linux及独立Hosted分别验收，Hosted范围另议，不挪用既有固定版本证据。详见[通视契约](../../../docs/spec/workflow/栅格算子契约.md#dem-两点通视)与[可视域契约](../../../docs/spec/workflow/栅格算子契约.md#dem-单观察点可视域)。

## 面连通分组

`group_polygon_components` 逐原始面部件按精确共边传递归组，点接触不连通，同源多部件可跨组。保留全部属性、原始几何及来源；正面积重叠明确拒绝，不融合或修复。见[面连通分组契约](../../../docs/spec/workflow/矢量拓扑与几何检查.md#面连通分组契约)。
