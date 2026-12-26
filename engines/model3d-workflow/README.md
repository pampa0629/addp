# Model3D Workflow

`model3d_workflow` 是 ADDP 三维建模与格式转换运行时，统一实现 `addp.workflow/v1`。本文只保留算子契约、输入输出边界、授权、部署和验收入口，详细格式规则以 Common 格式规范和对应工作流规范为准。

## 影像平面底图

`aerial_model` 只接受单文件、北向上、PixelIsArea、无 NoData 的 8 位 RGB GeoTIFF。单边不超过 8192、总像素不超过 67,108,864、文件不超过 192 MiB、投影后每轴跨度不超过 100 km。输出为带定位和内嵌影像的平面 GLB，地面高程为零，最多按 4096 长边压缩纹理。它不表达实测地形。

## 共享地形与贴地

`terrain_model`、`building_ground`、`road_drape`、`tree_ground` 仅在 workflow 中运行。每份输入最多 64 MiB，输出只能在已授权挂载目录新建 GLB。Develop 和 Orchestrator 必须分别核对各输入的读取授权、数据保护、目标写入和血缘。DTM 必须是与底图同一 WGS84 UTM、PixelIsArea 的单波段米制栅格，完整覆盖底图。遇到 NoData、无效值、投影或垂直基准不一致、边界越界时拒绝发布。

| 算子 | 主输入 | 第二输入 | 独有规则 |
|---|---|---|---|
| `terrain_model` | 平面底图 | DTM | 约 2.5 m 采样并保留真实高差 |
| `building_ground` | 建筑 GLB | 地形 GLB | 按底面边界采样，保留 `terrain_m` |
| `road_drape` | 道路 GLB | 地形 GLB | 三角面裁切插值，记录 `clipped_area_m2`，不推断桥隧 |
| `tree_ground` | 树木 GLB | 地形 GLB | 树干底环贴地并保持竖直 |

各贴地步骤必须绑定同一 `terrain_resource.locator`，通过 `scene_compose` 按地形、道路、建筑、树木、车辆顺序合成。不同 `terrain_id`、相对层混用或越界均失败。

## 树木实例建模

`tree_model` 接受 GeoJSON 树冠面，生成带定位的示意树。`height_strategy` 为 `fixed`、`attribute` 或 `crown_heuristic`，高度来源、置信度和要素序号写入节点元数据。树干、枝叶和颜色均为示意，不能推断树种或真实枝叶分布。贴图只使用随运行时内置的原创资产，禁止外部路径和 URL。

## 道路实体建模

`road_model` 接受 GeoJSON 道路面，生成 `Roads` 层的薄实体 GLB，默认厚度 0.08 m，支持 `min_area_m2`。道路应在车辆前加入场景。算子只生成几何和素色材质，不做路网识别、匹配或外部数据写回。

## 车辆实例建模

`vehicle_model` 接受无孔、四凸角、具有长轴的二维 Polygon，`label` 为 `small-vehicle|large-vehicle`，`score` 为 0–1。非法要素、空集合和不合类别整批拒绝。模型、漆色、车牌和高度均为示意，节点保留 `feature_index`、类别、分数、轴向、样式和定位。车辆贴地时从地形与道路顶面取较高值，不能用像素角替代投影方位。

## 三维场景合成

`scene_compose` 每次向一个底图追加一个图层。两个输入均须为单场景、自包含、静态 GLB，具有相同 WGS84 UTM、`axes=east,up,south` 和 `origin_m`。输出只在挂载目录新建，禁止重复图层、动画、外链资源、不同投影和无定位模型。Develop 独立派发底图 `access_plan` 与图层只读 `layer_access_plan`，记录两条血缘；Orchestrator 可按次绑定 `source_resource.locator` 和 `layer_resource.locator`。

合成按底图原点对齐新增根节点，保留子节点变换和来源署名。`conversion` 记录投影、原点、图层、平移和车辆贴地状态。合成不会重跑识别、纠正误检或补造缺失地形。

## 导出离线三维网页

`glb_to_html` 只在 workflow 中运行，输入单个 GLB，输出新的 HTML。输入最多 64 MiB，只接受静态 GLB、内嵌 PNG/JPEG、允许的材质和纹理扩展，拒绝外链、动画、蒙皮、变形目标和额外解码器。输出包含原 GLB 数据和版本锁定的 Three.js，分享前按源模型敏感级别复核接收范围，不自动上架 Asset。HTML 旧结果不会自动更新，重导出必须使用新目标名。

## 建筑轮廓建模

`building_extrude` 接受自包含 GeoJSON Polygon/MultiPolygon，最多 16 MiB、10,000 要素、200,000 坐标点，支持 WGS84、EPSG:4326、3857 和 WGS84 UTM，投影后每轴不超过 100 km。`height_strategy` 为 `fixed|attribute|floors|footprint_heuristic`，高度字段与楼层字段互斥，非法值整批失败。输出按要素生成封闭网格并记录原始序号、面积、高度、投影、原点和轴向。示意高度不能当作实测值。

## 建筑屋顶贴图

`building_texture` 绑定 `building_extrude` GLB 和覆盖全部建筑的单文件 RGB GeoTIFF。模型最多 64 MiB，影像最多 192 MiB，影像必须北向上、PixelIsArea、8 位 RGB、无 NoData，最长边 8192、总像素 67,108,864。超过纹理预算自动等比缩小并同步定位。模型缺少定位、变换或屋顶越界时拒绝发布。

## 建筑示意立面

`building_facade` 只接收 `building_extrude` 或 `building_texture` 产物，提供 `residential|office|campus|industrial|auto` 模板。`floor_height_m`、`bay_width_m` 均为 1–12 m。模板、选取依据、色调和墙段计数写入 `extras` 与 `conversion`。结果只作可视化，不能推断真实楼层、用途或材质。

## 建筑屋面重建

`building_roof_reconstruct` 需要按 `building_extrude → building_texture → building_facade` 生成的 GLB 和 GeoPython 高程屋面重建 GeoJSON。Develop 必须独立核对两份输入和目标目录的授权，并记录两条血缘。分区错位、缺行、轮廓无效或网格未闭合时整批拒绝。`result` 与 `review` 必须使用不同目标名，复核分支只能显式声明 `review_only`。输出记录旧高度、新高度、地形、屋面类型和重建计数。

## 格式转换

以下算子同时支持 Develop workflow 和 Manager direct，实际能力由格式规范和 Provider 登记决定：

- `osgb_to_glb`、`gltf_to_glb`、`fbx_to_glb`、`obj_to_glb`、`stl_to_glb`、`dae_to_glb`、`3ds_to_glb`、`skp_to_glb`、`max_to_glb`、`ifc_to_glb`
- `osgb_scene_to_3dtiles`
- `gaussian_splat_to_ksplat`

首期 glTF 只接受静态 glTF 2.0 core。所有转换前校验 manifest、URI、buffer、图片、有限数值和扩展，转换后统一校验 GLB 容器、自包含资源、场景层级、索引、UV、材质和实际图片解码。转换器退出 0 不等于发布成功，失败时保留已有目标文件。组成证明与内容验证分开，遵循 Common 唯一解析入口。

Runtime 统一消费 `addp.workflow.access-plan/v1`。Manager direct 负责 infra 目标和私有快显 artifact，Develop workflow 负责业务 ResourceLocator、目标选择和成功后的 Meta scan。Runtime 不解析 ADDP locator，也不决定产物归属。对象存储目录必须保留原始对象键和首尾空格，越界、别名和 basename 改名均拒绝。

## 转换工具与格式边界

转换器必须绑定当前部署中的真实可执行文件，不从系统 PATH 猜测。OSGB/OSGB Scene 用绑定的 `_3dtile`，glTF/FBX/OBJ/STL/DAE/3DS 用 Assimp，IFC 用 IfcConvert，SKP 用固定版本 OpenSKP，MAX 用随包 Blender，高斯泼溅用锁定 Node 依赖。缺少必需工具时 `/health` 返回 `503 unhealthy` 和结构化依赖事实，实例不可执行；健康不代替单次转换验收。

SKP 只接受单文件和内嵌贴图，固定 `openskp[textures]==1.3.0`，拒绝动态组件、动画、孤立线段和隐藏内容不确定的模型。MAX 的工具版本、校验值和许可集中在 `blender-assets.json`，macOS 与 Linux 使用各自已锁定的 Blender 版本。MAX 首期只承诺静态网格、实例变换、基础色和明确映射的外部贴图，单位未指定时默认米并在 `conversion` 标出 `unit_source=default`。不读取原电脑绝对路径，不猜测同名贴图。

## 启动

macOS Apple Silicon 开发态使用 `.dev-state/model3d-native/<指纹>/` 的私有工具包和隔离 Python 3.12 venv，不用 Docker wrapper。`scripts/dev/model3d-workflow.sh` 是 start/restart 唯一准备入口，依赖漂移先拒绝。当前只验证 Darwin arm64，其他开发平台不能用容器伪装为原生通过。

准备只做依赖检查，不启动服务：

```bash
engines/model3d-workflow/venv/bin/python engines/model3d-workflow/native_setup.py prepare .dev-state/model3d-native
engines/model3d-workflow/venv/bin/python engines/model3d-workflow/blender_setup.py prepare .dev-state/model3d-blender
```

准备成功后使用标准生命周期入口：

```bash
./scripts/dev/restart.sh -model3d-workflow
```

准备失败时只移出报错的指纹目录后重建，不覆盖其他缓存、不换用未知转换器。产品部署保留 Linux 容器方式，验收必须按产品镜像和实际依赖边界执行。

## 产物校验与失败保留

OSGB 贴图保留 RGB/RGBA/BGRA、DXT 和 alpha，材质与图片 MIME 必须一致。DAE/3DS 路径只允许模型目录内大小写一致的相对引用，非法百分号转义、DTD、实体、UV、材质关联、节点循环、多父节点、空场景、非有限变换或非法四元数均在发布前拒绝。GLB 统一校验场景、网格、索引、对齐、范围、纹理和自包含性。失败不得覆盖已有有效产物，诊断只记录有界的索引和类型信息，不输出敏感 URI。

确定性门禁使用：

```bash
make test-model3d-workflow MODEL3D_WORKFLOW_PYTHON=engines/model3d-workflow/venv/bin/python
make test-module MODULE=engines
```

本地原生、产品构建、Manager Hosted 和浏览器验收分层记录。没有绑定真实转换器时的跳过不能计为原生转换通过，Hosted 退出前仍须收集本 suite 日志并完成清理。详细证据归属消费 Owner 的 Hosted 专题。

## Linux amd64 / arm64 容器

产品镜像必须在目标架构内安装与当前锁定版本一致的转换器、动态库和资源，启动时执行依赖健康检查。镜像内不挂载开发 venv 或 macOS 工具包，输出路径和临时目录按产品挂载边界配置。镜像健康、单次转换、产物校验和 Manager 消费验收分别记录，不能用任一层替代其他层。

## ADDP Docker 部署集成

Model3D 由根 Compose/产品编排归属，不单独复制数据库、对象存储或认证实现。开发模式用原生依赖提高迭代效率，产品部署保留容器。模块选择、日志、停止和数据卷遵循部署指南与生命周期规范，禁止在本文重复一套启停流程。

## 测试

Provider、格式解析、GLB 发布、失败保留、访问计划和生命周期分别使用已登记门禁。推荐入口：`make test-model3d-workflow`、`make test-module MODULE=engines`、相关 Manager Hosted suite 和产品镜像验收。测试通过只代表对应层级，不能外推为公开入口、三引擎授权或完整业务验收。
