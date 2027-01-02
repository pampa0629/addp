# Model3D Workflow

`model3d_workflow` 是 ADDP 三维建模与格式转换工作流运行时，遵循 `addp.workflow/v1` HTTP 接口。

## 输电线路 GIM

`gim_probe`、`gim_inspect` 和 `gim_inventory` 只支持只读 direct 调用。调用方负责精确单文件授权，向已有 `POST /api/operators/<name>/invoke` 提交空对象 `params` 和 `binary_payload`。后者只有 `content_type=application/octet-stream`、`encoding=base64` 和 `data` 三个字段。文件大小及工程计数口径见[三维模型规范](../../docs/spec/builtin-formats/三维模型与场景.md#gim)。

成功响应的 `result.outcome` 为 `matched`、`not_matched`、`unsupported` 或 `limit_exceeded`。匹配时，摘要算子返回 `result.summary`，清册算子返回 `result.inventory`。清册按工程引用去重，每条返回版本内 ID、种类和三个固定字段。`result.details` 按相同 ID 关联线路段和耐张段索引、原始塔号、经坐标和挂串共同验证的端点或杆塔模板中心线。杆塔可选的 `offset_dm` 仅含局部东、北和相对高度三个分米整数，不含地理原点。对应的 `axis_mdeg` 给出局部纵轴的角度。线记录可带 `attachments`，按模型端点次序列出挂串位置、同名模板挂点和逐根分裂子线的端点，以塔位局部毫米表示。保留原始 `k_value`，不计算弧垂。中心线按塔身、塔腿、塔脚分组，每六个整数表示一根杆件的两端 XYZ 毫米坐标。缺少有效几何时省略整组模型。执行历史不保留清册和详情。进程不可用或超时分别返回 HTTP 503 或 504。系统依赖支持 7z 的 libarchive 和 Python 绑定 libarchive-c，缺少依赖时不公布这三个算子。已有宿主在 System 更新后需以原有 `addp-model3d` 身份重新注册，才能进入格式能力清单。

`gim_inventory` 可在 `result.gim_strings` 中返回同次清册共享的挂串模型。线端的 `assembly` 引用 `assemblies`，`basis` 给出实例三个局部轴的九个分量，平移取 `anchor_mm`。装配中的部件按源序号排列，含 `kind`（`insulator` 或 `fittings`）、`mesh` 和 `pose`（九个轴分量及毫米平移 XYZ）。`meshes` 中的 `xyz` 为小端 float32 毫米顶点，`indices` 为小端 uint16 三角形索引，两者均用 Base64 编码。只返回网格数据，不返回 STL 头、文件名和外部地址。详见 [GIM 读取范围与预算](../../docs/spec/builtin-formats/三维模型与场景.md#gim)。

## 倾斜摄影重建

`photogrammetry_reconstruct` 是首期单塔体照片闭环。输入为一个照片目录，目录成员使用 `jpg`、`jpeg` 或 `png`，输出为新建的自包含 GLB。算子沿用 workflow access plan 的目录读取和文件新建授权，不能覆盖已有结果。当前输出使用局部坐标和逐顶点颜色，先完成 COLMAP CPU 稀疏重建、OpenMVS 稠密点云、网格清理和颜色回填，再由现有 `glb_to_html` 算子导出离线网页。没有 GCP、RTK 或已核验的尺度控制点时，结果不宣称测量级地理配准。

该算子需要运行时显式配置可选的本机工具链：

```text
MODEL3D_COLMAP_BIN=/path/to/colmap
MODEL3D_OPENMVS_BIN_DIR=/path/to/openmvs/bin
```

健康检查会把这套工具链报告为可选依赖。未配置时既有 Model3D 算子仍可用，摄影测量任务会以 `CONVERTER_UNAVAILABLE` 失败。首期参数只允许受限的输入缩放、视图数量、网格清理和颜色邻域范围，不接受外部命令或任意路径。

## 影像平面底图

`aerial_model` 仅用于 workflow。将单文件、北向上、无 NoData 的 8 位 RGB GeoTIFF 转为带定位和内嵌影像的平面 GLB。采用与屋顶贴图相同的 PixelIsArea、坐标和方向检查。单边不超过 8192 像素，总计不超过 67,108,864 像素，文件不超过 192 MiB，投影后每轴跨度不超过 100 千米。大图等比缩放到最长边 4096 像素后写入 JPEG，缩放不改变地面范围。屋顶贴图仍遵守自己的输入上限。

在 Develop 选择「影像平面底图」、源文件和未占用的挂载目标。Orchestrator 可按次绑定 `source_resource.locator`。场景根节点为 Aerial，原点取投影后包围盒中心，高程为零。地面按约 400 米以内的网格分片，三角网顶点及纹理坐标共用像元角点索引。使用 `scene_compose` 依次追加图层。平面不表示实测地形。

## 共享地形与贴地

平面流程可继续直接合成。需要起伏地形时，先用 `aerial_model` 生成底图，再在 Develop 选择下表算子。四项均限 workflow，每份输入限 64 MiB 单文件，输出只在已授权挂载目录下新建 GLB。主输入绑定 `source_resource.locator`。第二输入单独选择或由 Orchestrator 按下表绑定。未绑定时沿用已保存的默认值。Develop 独立核验两个实际来源、目标和数据保护，保留两条输入血缘。第二份访问计划只读。

| 算子 | 主输入 | 第二输入 | 处理 |
|---|---|---|---|
| 航片地形建模 `terrain_model` | 平面底图 GLB | `dtm_resource.locator`，地面高程 GeoTIFF | 保留影像与纹理坐标，按约 2.5 米间距细分，双线性采样，细分辨率时在一米范围内做局部平均。 |
| 建筑贴地 `building_ground` | 拉伸、屋顶贴图、立面或屋面重建 GLB | `terrain_resource.locator`，独立地形 GLB | 按底面边界每隔至多 25 厘米采样。保留重建的 `terrain_m`，其余取地面中位数，延伸基脚至最低采样点下方至少 18 厘米。最低屋面顶点不高于外沿最高地面时，节点名列入 `conversion.review` 供复核。 |
| 道路贴地 `road_drape` | `road_model` 的道路实体 GLB | 同上 | 取实体顶面并集，在地形每个三角面内裁切、插值并映射航片，抬高 4 厘米。仅保留可见路面，`clipped_area_m2` 记录裁去的面积，不推断桥隧。 |
| 树木贴地 `tree_ground` | `tree_model` 的树木 GLB | 同上 | 树干底环最低地面以下 8 厘米放置，保持竖直。 |

DTM 须为北向上、PixelIsArea、与底图同一 WGS84 UTM 投影的单波段原始米值，最多 16,777,216 像素，支持浮点和整数高程。须完整覆盖底图，采样涉及无效值、NoData 或地形超过 20 万个三角面时停止。DTM 和拟合屋面必须使用同一垂直基准，算子无法从单张影像判定高程基准或区分 DSM 与 DTM。地形以采样中位数为 `datum_offset_m`，保留真实高差。

假设地形步骤名为 `terrain`，内部任务为 `model`，三项贴地任务均绑定 `terrain_resource.locator = {{terrain.outputs.model.resource.locator}}`。以同一地形为首个 `scene_compose` 的底图，依次合入贴地建筑、道路、树木和原车辆模型，再用 `glb_to_html` 导出。已贴地图层携带由网格、原点、投影与高程偏移确定的 `terrain_id`，合成时不得与其他地形或未贴地的相对层混用。建筑边界和树根超出范围时失败。车轮仍按实际地形与路面就高采样。

## 树木实例建模

`tree_model` 仅用于 workflow。输入为 GeoJSON 树冠候选面，或带 `radius_m` 属性的树木点，输出带程序化树干和树冠的定位 GLB。点输入按半径缓冲为树冠面，并保留每株高度和置信度元数据。默认 `max_area_m2=120`，面积超过该值或面积超过 36 平方米且面紧致度低于 0.42 的宽面会计入 `ground_cover_filtered_count` 并跳过，避免未经过树冠复核的草坪生成树木。传入 `max_area_m2=0` 可关闭面积保护，但正式任务应优先使用 `tree_crown_fusion` 的 `result`。点输入还会按树冠融合的弱候选规则处理，默认 `weak_score_threshold=0.4`，当点属性同时提供 `green` 且不低于 0.55、`score` 又低于阈值时计入 `weak_candidate_filtered_count` 并跳过。传入 `weak_score_threshold=0` 可关闭该规则。`height_strategy` 可选 `fixed`、`attribute` 和 `crown_heuristic`。`attribute` 配合 `height_field` 读取上游高度估计结果，指定后每个要素须有有效树高。`fixed` 使用 `height_m`（默认 6 米），`crown_heuristic` 根据树冠面积和检测分数逐株生成有界的低置信度示意高度，并在节点中记录 `height_source`。缺少置信度时写入 `height_confidence=low`。树干半径 `trunk_radius_m` 默认为 0.12 米，分段数 `segments` 为 6 至 16，默认 8。树冠按输入面面积计算等效半径，沿最小外接矩形的长轴定向，长短轴比例上限为 2.25。树干、分枝和叶色用于示意，单幅正射影像无法确定树种和真实枝叶分布。

树冠由闭合内层和三层错开的枝叶面片组成。每棵树的树干底环用于贴地，五条分枝和枝叶均位于地面以上。树木共享三角形索引、纹理坐标和一张[原创枝叶贴图](assets/foliage.png)。贴图由参数化叶簇生成，随引擎私有部署，导出时内嵌一次。模型包属于 Infra 私有运行时资产，任务不接受外部贴图路径或 URL。

## 道路实体建模

`road_model` 仅用于 workflow。输入为 GeoJSON 道路面，或带 `width_m` 属性的道路线，输出薄实体道路 GLB，场景层标记为 `Roads`。线输入按道路宽度缓冲为道路面。`thickness_m` 默认 0.08 米。树木和道路均支持按 `min_area_m2` 过滤，以新建方式输出挂载文件，可在 Develop 选择源文件并由 Orchestrator 绑定 `source_resource.locator`。道路应在 `scene_compose` 中先于车辆加入，有 Aerial 时，车辆逐轮采样地面与道路顶面，取两者中较高者。相对高程道路、建筑和树木整体抬高 4 厘米避免与平面底图重叠，已贴地车辆不重复抬高。道路实体适用于平面底图，不沿起伏地形变形。算子只生成几何和素色材质，不把道路识别、路网匹配或外部数据自动写入结果。

## 车辆实例建模

`vehicle_model` 仅用于 workflow。在 Develop 的 Model3D 画布选择「三维建模 → 车辆 → 车辆实例建模」，选择单个 GeoJSON、挂载目录与新的 GLB 文件名。保存的输入可由 Orchestrator 按次绑定 `source_resource.locator`。读授权、目标授权、新建及 Meta 补扫同[建筑轮廓建模](#建筑轮廓建模)。输入可来自 [AI Workflow 旋转框检测](../../docs/spec/workflow/智能计算工作流.md#旋转框处理)，本算子不执行检测或筛除低分候选。

- 输入沿用建筑面的投影和规模限制，每辆车必须是无孔、四个凸角、具有长轴的二维 Polygon。属性 `label` 取 `small-vehicle` 或 `large-vehicle`，也可用 `name` 提供“小型车辆”或“大型车辆”并由算子转换。`score` 为 0 至 1 的数值。空集合、非车辆和非法框均拒绝整批发布。可传字符串或整数 `id`。可选的 `color` 分类 white、silver、dark、green 限定示意色系，其他情况按位置稳定配色。
- `vehicle_style` 默认 auto。用投影后最小外接矩形量取长宽。大车长达 8 米选客车 coach，其余选商务车 shuttle。小车长达 5.6 米优先选旅行车 estate，否则宽达 2.2 米选 SUV utility，其余按长度小于 4.7 米选轿跑 sport，其他选轿车 saloon。也可指定上述任一车型用于全部要素。按车模含后视镜的占地等比缩放，最多放大至 1.1 倍。
- 输出位于局部零高程，使用与建筑相同的轴向与定位约定。合场景时应按各自的 `crs` 和 `origin_m` 对齐。节点记录原始 `feature_index`、类别、分数、框长宽、`axis_deg`（投影东向逆时针，模 180 度）、`visual_style`、`visual_paint`。不使用像素角代替地面方位。车头未知，`heading_known=false`。车型、漆色、车牌标记和高度仅作示意。结果 `conversion` 含 `vehicle_count`、`style_counts` 和定位信息。

[内置车模库](assets/vehicles.glb) 为本项目原创参数化模型，含六种网格及八张程序化 PNG，未嵌入航片和业务记录。引擎仅加载随包资产，不接受任务指定路径或 URL。新增车款时按米制、车头 +X、上方 +Y、轮胎底面 Y=0 制作静态 mesh。用唯一网格名作为车款标识，`extras.footprint_m` 记录以中心对称包围车身、后视镜和灯组的长宽，排除接地阴影。车漆面使用 pearl 材质槽。同步调整匹配规则、Develop 枚举、双语说明和测试。相同车型共享几何缓冲，相同车型和漆色共享网格。

## 三维场景合成

`scene_compose` 仅用于 workflow。Develop 的「三维建模 → 场景 → 三维场景合成」每次向一个底图添加一个图层。将前次结果作为下一次的底图即可继续添加。Orchestrator 可按次绑定底图 `source_resource.locator` 和图层 `layer_resource.locator`，未覆盖的参数沿用保存值。Develop 对两个实际来源独立核验读取权限与数据保护，派发底图和目标的 `access_plan` 与图层只读 `layer_access_plan`，记录两条输入血缘。每个输入限 64 MiB 单文件。输出仅允许在挂载目录下新建 GLB，校验后发布，同名失败。

两份模型均须为单场景、自包含的静态 GLB。场景 `extras` 必须给出相同的 WGS84 UTM `crs`、`axes=east,up,south` 和各自的 `origin_m=[东,北]`。以底图为准，按东坐标差和北坐标差的相反数平移新增图层根节点，保留子节点相对变换。各轴原点差不超过 100 千米。仅接受静态三角网、稠密访问器和内嵌基础色贴图，允许车辆清漆材质。不同投影、重复图层、动画、外链资源或无定位模型拒绝发布。

| 输入场景 | 合成约定 |
|---|---|
| 建筑与车辆均以零为地面 | 直接用建筑拉伸、屋顶贴图或立面输出作底图，叠加车辆实例建模结果。 |
| 已准备高程的街区 | 以地形为底，依次加入道路、建筑、树木，再加车辆。输入场景 `extras.layer` 可声明 Roads、Buildings、TreeCandidates、Vehicles。已定位层用 `datum_offset_m` 表示实际高程减去模型 Y，须采用同一垂直基准。算子按偏移差对齐。未提供高程的建筑、道路和树木需要先做地形适配。 |
| 车辆贴地 | 底图根节点 Aerial 为地形，Roads 为可选路面。地形与普通路面使用单个紧密排列的非索引三角网，允许平移，每层最多 20 万个三角面。平面底图还可使用 road_model 的索引实体，逐个读取顶面并计入图层偏移。未设置高程偏移的 vehicle_model 车辆取四个轮胎底部中心，在地形与路面中取较高者，以最小二乘平面拟合车身坡度。车体保持刚性，崎岖地面可能有局部间隙。超出地形或同一表面有多种高度时失败。 |

合成保留节点、纹理、原图层定位及来源署名，结果场景 `extras.layers` 按顺序记录添加的层。输出 `conversion` 记录投影、原点、新增图层、根节点数、平移量、地面间隙和是否执行车辆贴地。可选 `options.ground_clearance_m` 调整平面底图上相对高程图层的抬高量，范围 0 到 1 米，默认 0.04 米。图层根节点数不代表道路段数。合成不会重跑识别、自动纠正误检或生成缺失的树木和地形。

## 导出离线三维网页

在 Develop 的 Model3D 画布选择「三维建模 → 场景 → 导出离线三维网页」（`glb_to_html`），选择单个 GLB、挂载目录和新的 `.html` 文件名。可用 `viewer_title` 设置网页标题，最多 120 个字符。算子只在工作流中运行，沿用源文件读取、目标目录写入授权与 Meta 补扫，同名时保留已有文件并报错。

该算子生成的 HTML 会内嵌受控的 `offline_model3d/v1` 预览策略事实，Meta 深度扫描后写入 `format_info.html.preview_policy`。这只是工作流产物类型标记，不是读取授权。Manager 仍逐次核验当前用户来源读取权和 Security 投影，存在预览保护规则时继续拒绝。其他 HTML 不会因扩展名、路径或相似文本获得该策略。

在 Orchestrator 中把网页导出任务放到场景合成任务之后。例如合成步骤 ID 为 `build`，其 Develop 节点 ID 为 `compose`，导出节点 ID 为 `viewer`，将上游契约声明的 `{{build.outputs.compose.resource.locator}}` 绑定到 `viewer.source_resource.locator`。运行时按实际来源重新授权，不绑定时使用保存的 GLB。后续步骤可通过导出任务的 `outputs.viewer.resource.locator` 引用 HTML。重跑要指定新的目标名。GLB 和 HTML 分别保留。

- 输入限 64 MiB，采用引擎的静态 GLB 校验，允许内嵌 PNG、JPEG 基础色贴图和清漆、无光照、纹理变换扩展。外链、动画、蒙皮、变形目标及需要额外解码器的模型不支持。
- HTML 包含原始 GLB 的全部数据和元信息、引擎锁定版本的 Three.js 和许可。分享前按源模型的敏感级别核查接收范围。导出不会自动上架 Asset。
- 下载后在支持 WebGL 2 和导入映射的现代浏览器中打开，无需服务器。默认场景按根节点切换，根节点超过 32 个时合并为一个开关。数字统计引用网格的 GLB 节点，同一节点的多个材质只计一次，合并网格无法还原要素数。运行结果 `conversion` 单独记录原文件字节数、网格定义数和图像数。

新导出的网页会优化带 ADDP 坐标标记且有至少 32 个子节点的组合图层。建筑、道路和树冠按材质和顶点布局分组，每批最多合并 128 个网格，透明材质和重复引用的几何保留原样。示意车辆在预计车长小于 16 个设备像素时采用简化的实例模型，拉近后恢复原始网格和贴图。图层开关和统计仍按原始 GLB 计算。这些调整仅在浏览时生效，已有 HTML 需重新导出，原 GLB 无需重建。

在本目录运行 `npm ci --ignore-scripts` 安装锁定的 Three.js 后，可用 `node --test tests/viewer-layers.test.mjs` 单独验证合批、远近切换与视野裁剪。

## 建筑轮廓建模

`building_extrude` 只支持 workflow。Develop 根据已登记的运行时目录展示资源选择器和参数。可保存默认 GeoJSON，也可由 Orchestrator 将上游已登记的面数据定位绑定到该节点的 `source_resource.locator`。输入按单文件读取授权，输出按目标目录写入授权，二者通过 `addp.workflow.access-plan/v1` 派发。只在支持硬链接的挂载目录中新建 `.glb`，同名冲突失败。校验通过后发布，沿用 Develop 的 Meta 补扫和资源输出。

输入为自包含的 GeoJSON FeatureCollection，每个要素为有效的二维 Polygon 或 MultiPolygon，坐标按 XY 顺序，环须闭合。文件最多 16 MiB、10,000 个要素、200,000 个坐标点（含闭合点）。无 CRS 时按 WGS84 经纬度读取，也支持具名的 EPSG:4326、3857 和 WGS84 UTM。场景以中心所在 UTM 带计量，覆盖范围限南纬 80 度至北纬 84 度，投影后宽高各不超过 100 千米。其他坐标系先经 GeoPython 重投影。

| Develop 参数 | 处理规则 |
|---|---|
| `height_m` | 高度字段和楼层字段均留空时采用的固定示意高度，默认 10 米。 |
| `height_strategy` | 可选 `fixed`、`attribute`、`floors` 或 `footprint_heuristic`。后者根据面积、形状和识别置信度生成连续的有界展示估计，并将低置信度及估计方法写入节点元数据。 |
| `height_field` | 高度属性名，字段值必须为正数，单位米。 |
| `floors_field` 和 `floor_height_m` | 楼层数属性名与每层高度。正整数层数乘以层高，默认每层 3 米。 |
| `roof_style` 和 `roof_pitch_deg` | `flat` 保持平顶，`gable` 为简单矩形轮廓生成与长边方向一致的山墙坡屋面，坡度范围为 5 到 40 度。含内孔或不规则轮廓时回退到平顶，并把样式和坡度写入节点元数据。 |
| `facade_style_field` | 可选的立面样式属性名。只向节点 `extras.facade_hint` 写入下述四种模板之一。缺值、空字符串或 null 时不写入，其他非法值使任务失败。 |
| `min_area_m2` | 过滤净面积低于阈值的要素，默认 0。多面按扣除内孔后的总面积判定。 |

高度字段和楼层字段互斥。指定字段后，保留要素缺值或值非法会使任务失败。全部被过滤时不生成空模型。每个保留要素对应一个封闭网格，保留多部件及内孔。场景 `extras` 记录投影、平面原点、轴向和高度模式，节点记录原始要素序号（从 0 开始）、面积和高度。GLB 使用米，X 向东、Y 向上、Z 向南，底面高程为零。示意高度及按楼层估算的高度不能作为实测值。

## 建筑屋顶贴图

`building_texture` 仅用于 workflow。模型选择器 `source_resource.locator` 绑定 `building_extrude` 输出的原始 GLB。影像选择器 `image_resource.locator` 绑定覆盖全部建筑的单文件 RGB GeoTIFF。两者可使用保存的默认值，也可在执行时分别绑定。Develop 按实际来源检查读授权和数据保护，派发模型与目标的 `access_plan` 和影像的只读 `image_access_plan`，登记两个输入到同一目标的血缘。输出沿用挂载目录新建 GLB 的规则。

建筑模型输入最大 64 MiB，影像输入最大 192 MiB。影像需北向上，采用 PixelIsArea、单个定位点和像元比例，8 位 RGB，无 NoData 标记，最长边不超过 8192 像素，总计不超过 67,108,864 像素。超过内嵌纹理预算时，算子按最长边 4096 像素且总计不超过 16,777,216 像素自动缩小，并同步调整像元比例和定位点，不要求用户另行制作副本。支持 EPSG:4326、3857 和 WGS84 UTM。其他格式先经 GeoPython 转换。缺少模型定位、模型被变换或屋顶越界时不发布。使用模型的投影原点、轴向及影像地理参考计算屋顶 UV，按屋顶三角面遮罩后内嵌 PNG。默认墙和底面使用素色，`options.wall_texture=procedural` 时在同一任务内继续调用程序立面生成，按建筑高度和轮廓选择窗格模板并复用屋顶色调，结果会记录 `conversion.wall_texture=procedural` 和 `facade_walls`。程序立面是可视化估计，不能替代侧视影像或实测立面。影像遮挡和分割误差会反映在屋顶和立面配色上。

## 建筑示意立面

`building_facade` 仅用于 workflow，可接在 `building_extrude` 或 `building_texture` 之后。需要航片屋顶时先贴屋顶，再生成立面。输入为上述算子直接输出的单个 GLB，最大 64 MiB。可在 `source_resource.locator` 保存默认模型或绑定上游输出。Develop 按实际模型检查读授权，按目标目录检查写授权。沿用挂载目录新建 GLB 的规则，无需再次访问原始影像资源，也不调用外部模型。

| Develop 参数 | 处理规则 |
|---|---|
| `facade_style` | 可指定统一模板，也可用 `auto` 逐栋选取。统一模板包括住宅窗格 `residential`（默认）、办公窗带 `office`、校园长窗 `campus` 和工业板墙 `industrial`。 |
| `floor_height_m` | 参考层高，默认 3.2 米。模型高度除以参考层高，取最近整数，至少一排，超过 4096 排时拒绝。 |
| `bay_width_m` | 参考开间宽度，默认 3 米。逐墙段取整布置窗格，宽度不足参考开间 60% 的墙段保留素色。 |

指定统一模板时优先使用该参数。选用 `auto` 时，逐个要素读取拉伸阶段的样式提示，未指定时按水平最小外接矩形的短边、长边与模型高度依次选择模板。宽而低的体块使用工业板墙，低层长条形体块使用校园长窗，较宽的体块使用办公窗带，其余使用住宅窗格。统一示意高度可能影响选择。这些规则只为可视化服务。

`auto` 在有屋顶贴图时按三角面纹理面积分配 256 个采样点，逐通道取中位数，选择暖沙、蓝灰、石灰或象牙白配色。未贴屋顶时使用模板原色。节点 `extras` 中的 `facade_template`、`facade_basis`、`facade_tone` 分别记录实际模板、选择依据（`attribute`、`geometry` 或 `parameter`）和色调。参与取色的屋顶还记录 `facade_roof_rgb`。航片中的阴影、植被与遮挡可能影响取色。

两个尺寸参数的范围均为 1 至 12 米。每种模板的外墙和内院墙共用一张内嵌 PNG，通过每段独立的纹理坐标控制重复次数。保留模型几何、地理定位、高度和已有屋顶贴图。变换过的模型、已生成立面的模型或全部墙段过窄时不发布。

场景 `extras.facade` 记录 `source=procedural`、样式和参考尺寸，有贴图的节点以 `extras.facade_rows` 记录示意窗格排数，结果 `conversion.facade_walls` 记录已贴图墙段数。窗格、配色和层间带只用于展示，无法据此推断真实楼层、建筑用途或立面材质。

## 建筑屋面重建

`building_roof_reconstruct` 仅用于 workflow。在 Develop 选择「三维建模 → 建筑 → 建筑屋面重建」。输入须为依次经过 `building_extrude → building_texture → building_facade` 的建筑 GLB（最多 64 MiB）以及 [GeoPython 高程屋面重建](../../docs/spec/workflow/建筑处理与矢量叠加.md#高程屋面重建) 的完整投影 GeoJSON（最多 16 MiB）。先在上游统一筛选体块，拉伸时不要额外过滤。尚未合成其他图层或重建过的原始立面模型才能用于此步。

例如在估高工作流 `heights` 中，将同一批建筑面同时交给拉伸的输入保存节点和曲线拟合节点。分层的 `result` 由 `roof_result` 保存，`review` 单独保存。Orchestrator 中新增步骤 `rebuild`，依赖 `facade` 和 `heights`。若两项建模任务内的节点均名为 `model`，按已登记的资源输出绑定。

| 运行参数 | 上游引用 |
|---|---|
| `model.source_resource.locator` | `{{facade.outputs.model.resource.locator}}` |
| `model.roof_resource.locator` | `{{heights.outputs.roof_result.resource.locator}}` |

未绑定的输入沿用各自默认值。Develop 独立检查两份实际输入的读授权、数据保护及目标目录写授权，派发主 `access_plan` 和只读 `roof_access_plan`，记录两条输入血缘。只允许在挂载目录新建 GLB。后续 `scene_compose` 可将 `{{rebuild.outputs.model.resource.locator}}` 绑定到图层输入，最后用 `glb_to_html` 导出。

重建逐行核对分区、原点、编号及轮廓顶点。错位、缺行、无效参数或网格未闭合时整批停止发布。`keep` 保留原几何和材质，全部保留时仍可新建结果。新面复用屋顶影像与立面纹理，普通分层中，竖面高差达到两倍设定层高且宽度至少为窗格宽度的 60% 时，沿用建筑立面纹理。较低的台阶、山墙和窄墙使用素色。低平台距外缘不足 1.12 米时可推断延至外墙，节点 `inferred_platform_edges` 标识实际延伸。节点记录 `previous_height_m`、`height_m`（最高点相对地面）、`terrain_m` 和 `roof_profile`。结果 `conversion.roof_reconstruction` 按类型计数，`reconstructed_count` 只计重建的建筑。输出仍采用局部水平底面。

若接入 `building_roof_parts`，默认用完整 `result`。对照建模时将完整 `review` 另存为 `parts_review`，拉伸的 `model.source_resource.locator` 和屋面重建的 `model.roof_resource.locator` 同时改绑 `{{heights.outputs.parts_review.resource.locator}}`，立面模型继续由同一条拉伸链生成。两个分支使用不同目标文件名。

`wings`、`tiers`、`courtyard` 和 `podium` 仅接受 `roof_reason=review_only` 且 `parts_reason` 与 `roof_kind` 一致的候选。分区在模型精度下须无重叠、无缺口地覆盖对应轮廓。两翼保留一个节点，连接面以上的宽墙按原窗格宽度和层高复用示意纹理。节点标记 `review_only=true`。`conversion.review_rows` 列出复核行号，`closed_mesh_count` 只统计此次重建并通过闭合检查的网格。

[疑似内院与裙房](../../docs/spec/workflow/建筑处理与矢量叠加.md#疑似内院与裙房复核) 都保留原建筑编号。`courtyard` 要求单面恰有一个内环，按 `roof_spec.main` 拉伸，保留贯通开口和内壁。`podium` 要求无孔单面，`main` 为裙房高度，`parts` 中恰有一个高出 4 至 8 米的主体。两种高度都相对于同一地面基准。默认和复核分支须各自从拉伸到重建使用同一份完整图层，不能混用。

## 格式转换

以下转换算子同时支持 Develop workflow 和 Manager direct 调用：

- `osgb_to_glb`：单个 `.osgb` 文件转换为持久化 GLB。
- `gltf_to_glb`：`.gltf` manifest 声明的多资源模型打包为持久化 GLB。

glTF 首期只接受静态 glTF 2.0 core：主清单至多 16 MiB，单次 URI 解码，精确本地 buffer（不限定后缀）、PNG/JPEG、合法 data URI 与 bufferView 图片。跨语言正反例位于 `common/format/plugins/gltf/testdata/composition-cases.json`，与 Common 的唯一 `ParseGLTFComposition` 入口一致；动画、蒙皮、morph、非空未支持扩展、越界/歧义 URI、缺失/短 buffer、非法图片及非有限浮点数据在调用转换器前拒绝。组成证明与实际内容验证不同，外部图片字节由 Runtime 实际解码。

固定 Assimp 5.2.5 对百分号外部 URI 和非 base64 data URI 的处理不完整。Runtime 只使用已核验的同一份 buffer/图片缓冲，在既有私有临时目录中生成全部资源为标准 base64 data URI 的转换副本，再调用唯一 Assimp 路线；不重新枚举源目录、不额外重开源、不修改原始 manifest、依赖文件、名称或原文件 ZIP。合法 buffer 尾随数据不交给要求长度相等的 Assimp，副本只使用声明的 byteLength 字节。转换副本从不发布，随现有临时目录销毁；输出仍通过统一 GLB 验证后才发布。根 `make test-model3d-workflow MODEL3D_WORKFLOW_PYTHON=engines/model3d-workflow/venv/bin/python` 验证 profile、源失败保留旧产物及私有适配；显式绑定现有 `MODEL3D_MESH_CONVERTER_BIN` 时，同一入口另跑真实转换与两三角/UV/红蓝贴图字节 oracle。没有绑定时的原生用例跳过不得计为原生通过；三引擎授权、ZIP、缓存及删除/清理由消费 Owner 的 Hosted 独立验收。
- `fbx_to_glb`：Binary 7400 静态无贴图 FBX 单文件模型转换为持久化 GLB。
- `obj_to_glb`：OBJ 单体网格模型转换为持久化 GLB。
- `stl_to_glb`：STL 单体网格模型转换为持久化 GLB。
- `dae_to_glb`：Collada 1.4.0 / 1.4.1 静态模型及 PNG/JPEG 漫反射贴图转换为自包含 GLB。
- `3ds_to_glb`：3DS 静态网格及 PNG/JPEG 漫反射贴图转换为自包含 GLB。
- `skp_to_glb`：SketchUp 单文件中的静态网格、组件变换及内嵌 PNG/JPEG 贴图转换为自包含 GLB。
- `max_to_glb`：MAX 静态网格、节点变换及明确声明的漫反射贴图转换为自包含 GLB。
- `ifc_to_glb`：IFC BIM 模型转换为持久化 GLB。
- `osgb_scene_to_3dtiles`：一套 OSGB 倾斜摄影数据集转换为 3D Tiles，支持 NFS/localfs/MinIO/S3 source 输出到 NFS/localfs/MinIO/S3 target。
- `gaussian_splat_to_ksplat`：`gaussian_splat` 的 `ply` / `splat` 源转换为持久化 `.ksplat` 文件。源格式已经是 `ksplat` 时直接读取，不进入转换算子。

Runtime Operator Spec 统一消费 `addp.workflow.access-plan/v1`。Manager direct 调用选择 infra 目标并登记私有快显 artifact；Develop workflow 调用保存公开 ResourceLocator 参数、选择业务目标，并在成功后触发 Meta scan。Runtime 不解析 ADDP locator，也不决定产物归属。

对象存储源暂存保留实际对象键和目录成员的原始名称；目录主入口也不裁剪首尾空格，避免读取到另一个同名文件。目录返回集合必须全部属于给定前缀并能安全落盘，越界或路径别名直接拒绝，不以 basename 改名兜底；源授权仍由调用 Owner 独立核验。

## 转换工具与格式边界

运行时通过随引擎绑定的专业转换器执行实际转换。OSGB / OSGB Scene 使用绑定的 `_3dtile`；glTF、FBX、OBJ、STL、DAE 和 3DS 使用 Assimp；IFC 使用专用 IfcConvert，默认传入 `--center-model`。SKP 使用 OpenSKP Python 子进程，MAX 使用引擎内部的 Blender 子进程，不增加 Blender 服务。高斯泼溅使用运行时内置 Node 脚本与现有锁定依赖。转换器必须绑定当前部署中的真实原生文件，不从系统 PATH 搜索。可用环境变量覆盖到同一运行时部署中的实际可执行文件路径，但不能只写 `_3dtile`、`assimp` 或 `IfcConvert` 这类依赖系统 `PATH` 的命令名。

本运行时的稳定集成面是 ADDP operator 契约，不是转换器内部 SDK。本地必需转换工具缺失时，`/health` 返回 HTTP 503 + unhealthy，并按工具名称列出结构化依赖事实，实例不作为可执行候选。健康不代替单次转换验收；执行失败或输出缺失仍由算子报错，不生成伪结果。

SKP 使用固定的 MIT 许可 `openskp[textures]==1.3.0`，在当前 Python Runtime 的独立子进程中执行 `skp_converter.py`，不调用 SuperMap、SketchUp 桌面 SDK 或 Assimp。输入为单文件，贴图须已内嵌；导出的毫米坐标通过统一场景根缩放为米，保持 Y 上轴和实例变换。只发布经过统一校验的 GLB，临时 JSON 与缩略图不会发布。首期不声明动态组件、动画、标注、孤立线段或全部 SKP 版本支持；固定版本的导出器未应用可见性，含隐藏组件、隐藏面或关闭图层的模型明确拒绝，避免发布错误场景。解析失败、空场景、缺失贴图和非法 GLB 保留旧产物。项目与发行版依据见平台内置格式规范。

MAX 的工具版本与校验值集中在 `blender-assets.json`。macOS arm64 使用私有工具包内的 Blender 4.5.3；Linux 产品镜像使用 Debian Trixie 的 Blender 4.3.2 和显式安装的 NumPy。两者均使用固定提交的 `io_scene_max` 1.9.2。安装时校验下载归档，保留上游源码及许可：仓库 LICENSE、源码 GPL 许可声明和插件 manifest 的 GPL-3.0-or-later 声明均原样保留。开发工具包逐文件校验完整性，转换不向包内写入 Python 缓存。

MAX 首期覆盖静态网格、实例变换、基础颜色和漫反射图片，不声明动画、骨架或第三方渲染器材质保真。单个 MAX 文件的解析预算为 64 MiB。固定导入器目前不能可靠识别原始系统单位：用户可选择 `options.source_unit`（`mm/cm/m/km/in/ft/mi`）；未选则默认米 `m`。Manager 的 MAX 生成入口提供同一选项，缺省值无需用户确认。结果 `conversion` 记录实际单位、`unit_source=user|default` 与米制换算系数，不把默认米说成自动识别。

外部贴图必须通过 `options.texture_files` 明确映射，key 是 MAX 内保存的 bitmap 引用，value 是输入目录内的相对文件路径。不会读取原电脑绝对路径或猜测同名图片。Manager 的数据探查和任务创建入口提供相同的单位及外部贴图声明组件；声明传入既有快显动作并保存到任务 options，Develop/direct 算子沿用同一映射。缺失贴图、解析错误及不支持的贴图通道会使转换失败，保留旧产物。内置回归样例来自 `tests/fixtures/max/ATTRIBUTION.txt` 所列的 CC-BY-SA-3.0 模型，纹理是 ADDP 自建测试图片。

## 启动

macOS Apple Silicon 开发态使用 `.dev-state/model3d-native/<指纹>/` 中的私有工具包，不调用 Docker wrapper。`scripts/dev/model3d-workflow.sh` 是 start/restart 共用的唯一准备与启动实现，Python 使用隔离的 3.12 venv。工具包固定现有 3dtiles 源码、vcpkg baseline、Cargo.lock、ADDP patch、Assimp 5.2.5 与官方 IfcConvert 0.8.4-e8eb5e4。版本更新改变指纹；运行中发现依赖漂移时先拒绝，不能修改活动环境或偷偷使用旧工具。

首次安装需要 Conda、Rust 1.92.0、CMake 4.4.0 和 Xcode Command Line Tools。原生依赖只装入私有 Conda 前缀，OSGB 第三方库静态链接，GDAL/PROJ 资源随包提供。首次冷构建耗时较长，安装过程记录到工具包构建日志；后续启动校验缓存并做真实转换预检，不重复编译。当前只验证 Darwin arm64；其他开发平台明确拒绝，不能以容器回退替代未验证的原生安装。

开发工具准备（不启动、停止或注册服务）：

```bash
engines/model3d-workflow/venv/bin/python engines/model3d-workflow/native_setup.py prepare .dev-state/model3d-native
engines/model3d-workflow/venv/bin/python engines/model3d-workflow/blender_setup.py prepare .dev-state/model3d-blender
```

工具包完整性损坏时不会覆盖旧缓存或使用其他转换器：先停止该 Runtime，把报错中的单个指纹目录移出 `.dev-state/model3d-native`，再执行准备命令重建；下载、固定提交源码和 vcpkg 二进制缓存仍可复用。

准备成功后，由用户在自己的终端执行以下重启命令。全量和局部重启均先通过 stop.sh 停止所选服务，再由 start.sh 执行同一准备与转换验证；准备失败的服务不启动，入口返回非零。

```bash
./scripts/dev/restart.sh -model3d-workflow
```

## 产物校验与失败保留

统一 OSGB 转换器的 Rust → C++ 输入路径使用 NUL 终止的 `CString`，转换失败返回非零。Linux 产品与 macOS 原生工具包消费同一补丁，不增加备用转换路线；长暂存路径、无效 OSGB 的失败退出和旧产物保留分别验证。

OSGB 基础颜色贴图统一由 OSG 读取 RGB／RGBA／BGRA 与 DXT1／DXT3／DXT5 像素，含透明或半透明像素时内嵌 RGBA PNG 并给关联材质设置 `alphaMode=BLEND`；全不透明图片继续输出 RGB JPEG。源行对齐和 PNG alpha 必须保留，不能仅改材质模式而丢弃图片 alpha；未知／损坏图片不能替换为白色占位图。该规则同时作用于共享的 OSGB 单体与场景转换代码；不声明源 AlphaFunc 阈值及全部材质保真；透明模式遵循 [glTF 2.0 Alpha Coverage](https://registry.khronos.org/glTF/specs/2.0/glTF-2.0.html#alpha-coverage)。现有 Linux 产品构建和 macOS 原生 prepare／verify 均运行同一 `osgb_compression_smoke.cpp`，增加压缩及原始透明像素、MIME、材质和行对齐断言；根 `make test-model3d-workflow`、`make test-module MODULE=engines`、开发生命周期及已有 Platform CI／产品构建登记覆盖变更，无新服务、API、依赖或公共测试入口。

SDK 压缩图片的 `dataType=0` 由实际压缩像素格式决定 DXT 解码，不套用原始 RGB 的 component type 校验。压缩及原始透明像素、MIME、材质和行对齐由同一构建自检验证。

DAE / 3DS 的源引用必须是模型目录内大小写一致的相对路径，缺失贴图、动画及复杂贴图明确拒绝。全部单体 GLB 快显转换产物发布前统一校验容器结构、自包含资源、PNG/JPEG 实际解码，以及网格索引编码、对齐、范围和绘制数量；稀疏索引按替换后的有效值校验。转换器退出码为零不代表校验通过，校验失败时保留已有快显文件。 图片 URI 校验失败的诊断仅记录图片索引、URI 类型／长度及是否存在 bufferView，不输出 URI 内容；mesh 输出校验失败时在 Runtime 日志保留有界的转换器 stdout／stderr。Manager Hosted 退出前收集属于该 suite 的 Model3D Runtime 日志，再销毁容器；日志收集失败仍执行其余清理并使验收失败。受影响门禁为现有 `make test-model3d-workflow`、`make test-manager-online-runner` 及产品构建／Manager Hosted 编排，现有路径登记覆盖这些改动，无新增依赖或入口。该确定性门禁通过根 `make test-model3d-workflow`、`make test-module MODULE=engines` 和 Platform CI 注册；真实转换器及整个平台快显验收属于另行执行的集成验证。

DAE / 3DS 的基础颜色贴图还必须关联到网格实际使用的材质和有效 `TEXCOORD_n`：仅嵌入图片、未绑定材质、UV 缺失、顶点数不匹配或越界，都不能发布为成功产物。发布失败保留之前有效的目标文件。

POSITION 与基础颜色 UV 的存储偏移、分量对齐和步长同时按 glTF 2.0 校验；显式步长必须按 4 字节对齐并位于 4–252 字节内，无符号整数 UV 必须提供步长。合法紧密排列与交错排列均可使用，非法存储布局在发布前拒绝。

DAE 源贴图引用的百分号转义必须完整且合法，仅解码一次，再检查目录范围和文件名大小写；非法转义在调用转换器前拒绝。3DS 使用字面文件名，不解码百分号。源摘要中的声明引用保持原样。

DAE 的 XML 解析器直接拒绝 DTD 和实体声明，UTF-8 / UTF-16 下执行相同边界；普通注释中的声明字面文本不会误判为 DTD。相应测试自动进入同一 Model3D 门禁。

所有单体 GLB 快显发布前还校验场景与节点：默认场景（未声明时为第一个场景）必须能引用到网格；节点索引、父子层级及变换必须有效。循环、多父节点、空白场景、非有限变换和非法四元数不能发布为成功。合法单位缩放、上轴转换、平移及负缩放保持原样，沿用转换器与统一 GLB 发布路线。

原生准备先从宿主 PATH 的 CMake 启动器解析 `CMAKE_COMMAND`，只在该解析子进程中移除继承的 `PYTHONNOUSERSITE`，以支持通过 pip 用户目录安装的启动器。随后只调用已绑定的原生 CMake 程序，在隔离环境中核对固定版本并构建；构建、Runtime 以及父进程继续禁用用户 site-packages。`make test-dev-lifecycle` 以真实 Python 用户包启动器覆盖此顺序，不修改活动环境或全局包。

## Linux amd64 / arm64 容器

本节仅用于 Linux 产品镜像构建和 Hosted 产品验收；本机开发使用前述私有原生工具包。

Linux mesh 转换器固定使用 Assimp 5.4.3 源码归档（SHA-256 `66dfbaee288f2bc43172440a55d0235dfc7bf885dda6435c038e8000e79582cb`），在 Converter 构建阶段静态编译到同一工具包的 `bin/assimp`，不再安装发行版 `assimp-utils`。唯一补丁检查 Unix `stat()` 的返回值：失败时立即返回不存在，避免读取未初始化的 `statbuf`，把当前工作目录中不存在的贴图误判为存在，继而放弃模型目录中的正确贴图。保持自包含 GLB 校验，不增加重试、别名或补打包路线。

默认上游引用固定为 `fanvanzh/3dtiles@acbcf603f33fdfe3c34b704a8b019c4fd32a8376`。构建依赖与补丁见 [Converter Dockerfile](docker/converter/Dockerfile) 和 [原生准备实现](native_setup.py)。

vcpkg baseline 保持上游固定版本。tinygltf `2.9.7` 通过其 overlay port 固定到发布提交 `488a70a3df62a4df1a736e9e56fb8836580c4888`，下载提交归档并执行 SHA-512 校验，替换 baseline 中已无法通过校验的 tag 归档；不关闭完整性检查，也不升级其他原生依赖。构建入口与 overlay 安装契约由 `make test-dev-lifecycle` 验证，完整 Linux amd64 编译及实际转换由 Hosted Manager T4 验收。

Linux Converter 在 Cargo 编译前校验 Fontconfig 2.17.1 的 vcpkg 缓存。官方 GitLab 有时在 `.tar.gz` 地址返回 bzip2。仅在单个压缩流完整、无尾随内容，且未解包的 tar 长度和 SHA-512 与原锁定包内的 tar 完全相同时，才用 GNU `gzip -n -6` 恢复原封装。最终文件仍须通过固定 port 的 SHA-512 校验才能写入缓存。已有缓存校验失败直接停止，禁止把意外摘要加入允许列表。

Linux Converter 在 Cargo 编译前校验 FreeType 2.13.3 的 vcpkg 下载缓存。空缓存从 FreeType 官方 GitLab 下载，归档入口返回 403、404 或 429 时只尝试一次同项目同标签的归档 API。遇 429 时，按 Retry-After 指定的秒数等待并从第二次请求的 90 秒预算扣除。未给出等待时间时直接转 API，格式无法识别或等待达到 90 秒则停止。两条路径均须匹配固定 port 的 SHA-512，校验失败直接终止。

Linux 产品只链接和打包 Release 库。Converter 在固定 vcpkg 的 `x64-linux` 与 `arm64-linux` triplet 中显式设置 `VCPKG_BUILD_TYPE=release`，避免默认额外编译未使用的 Debug ports；保留原架构、静态链接、全部依赖版本和转换 smoke。此设置采用 [vcpkg 官方 triplet 契约](https://learn.microsoft.com/en-us/vcpkg/users/triplets#vcpkg_build_type)，不改变 macOS 原生工具包准备方式。`make test-dev-lifecycle` 执行实际 Dockerfile 配置片段并用 CMake 核对两种架构、链接策略和缺失 triplet 拒绝；完整新 Linux 镜像及 smoke 仍由已有 Product binary build 验证，不能以确定性测试代替，也不保证一次冷构建必然落在 Hosted 预算内。

Linux 与 macOS 的 vcpkg 资产统一由固定版本 vcpkg 的原生下载器取得，`X_VCPKG_ASSET_SOURCES=clear` 排除外部资产缓存脚本，保留 port 声明的完整 URL／官方镜像列表及原 SHA-512 校验。不能用只接收首个 URL 的 `x-script` 下载器配合 `x-block-origin` 代替 origin 下载：SourceForge 首地址返回 403 时会截断原有镜像处理。其语义见 [vcpkg 官方资产缓存契约](https://learn.microsoft.com/en-us/vcpkg/users/assetcaching)。Linux 构建缓存 vcpkg 下载目录，复用仍由 vcpkg 校验内容；不改变依赖版本、目标架构或 smoke 门禁。

`native_setup.py` 的清单下载器只负责清单内的 Conda、IfcConvert 等直接声明资产，校验原 SHA-512／SHA-256。TLS 断连、连接错误和超时最多尝试三次，间隔 1、2 秒并记录传输重试；证书校验错误、HTTP 错误及内容 hash 不符立即失败。vcpkg 不经过该下载器。

固定 vcpkg baseline 中，libgta 1.0.8 仍指向已在部署节点连续超时的 Savannah 下载地址。同一 overlay 目录中的 libgta port 将下载源固定为[作者当前官方发布站点](https://marlam.de/gta/download/)的 `https://marlam.de/gta/releases/libgta-1.0.8.tar.xz`；保留 baseline 的版本、port-version、依赖、文件名、原 SHA-512 和构建选项，不增加备用下载分支。不能原地改写 baseline 工作目录：manifest 版本解析会从 Git 版本库取得 port，忽略该改写。官方归档为 315332 字节，已核验与原 SHA-512 一致。该 overlay 由 Linux Converter 和 macOS 原生准备入口共用，并纳入原生工具包指纹；后续准备生成新的指纹目录，仍可复用已校验的二进制缓存，不修改活动工具包。`make test-dev-lifecycle` 执行实际 overlay port 并核对下载参数；正式 Linux 镜像构建与 smoke 另行验证。

标准构建入口按宿主机 CPU 选择 `linux/amd64` 或 `linux/arm64`，一次仅构建一个平台；内部构建脚本通过 `MODEL3D_DOCKER_PLATFORM` 接收选定目标，其他架构明确拒绝。GitHub Hosted Ubuntu x86_64 使用 amd64，不通过 QEMU 运行 arm64 转换器。IfcConvert 固定同一上游版本并按 Docker 目标架构下载官方二进制；两个架构共用一个 Dockerfile 和 Linux 构建 patch。

从仓库根目录构建并验证产品镜像：

```bash
make build-images IMAGE_BUILD_ARGS='--services model3d-workflow-engine --verify --jobs 1'
```

根入口调用 [build-linux-images.sh](scripts/build-linux-images.sh)，构建 Converter 与 Runtime 两层镜像，标准镜像名为：

- `${REGISTRY}/addp-model3d-converter:${IMAGE_TAG}`
- `${REGISTRY}/addp-model3d-workflow-engine:${IMAGE_TAG}`

Linux 静态 OSG 显式注册 zlib compressor，以读取超图等工具导出的压缩 OSGB。Converter 镜像构建在复制生产产物前，用自建三角形生成 zlib 压缩 OSGB、调用同一 `_3dtile` 转换，再校验 GLB 2.0 及顶点/三角面数量；该构建门禁不依赖 SuperMap SDK 或许可。

产品工具和资源由 [Runtime Dockerfile](docker/runtime/Dockerfile) 固定绑定：

```text
MODEL3D_CONVERTER_BIN=/opt/addp/model3d-workflow/bin/_3dtile
MODEL3D_MESH_CONVERTER_BIN=/opt/addp/model3d-workflow/bin/assimp
MODEL3D_IFC_CONVERTER_BIN=/opt/addp/model3d-workflow/bin/IfcConvert
MODEL3D_GAUSSIAN_SPLAT_NODE_BIN=/usr/bin/node
MODEL3D_BLENDER_BIN=/usr/bin/blender
MODEL3D_MAX_ADDON_PATH=/opt/addp/model3d-workflow/max-importer/source
GDAL_DATA=/opt/addp/model3d-workflow/bin/gdal
PROJ_DATA=/opt/addp/model3d-workflow/bin/proj
OSG_LIBRARY_PATH=/opt/addp/model3d-workflow/bin/osgPlugins-3.6.5
```

开发环境绑定私有工具包的绝对可执行文件路径；容器内绑定 `/opt/addp/model3d-workflow/bin/` 的原生转换器。

这些工具与资源路径由 Runtime 镜像唯一定义，正式 Compose 直接继承，不重复覆盖。容器健康检查只认 HTTP 200 + `status=healthy`；任一必需工具缺失时返回 HTTP 503 + unhealthy。Runtime 监听后仍异步登记身份，System 将未就绪实例标为 offline，工具恢复后由周期探测恢复 online；注册成功不能作为页面验收中的可执行证据。

## ADDP Docker 部署集成

[Local](../../scripts/local/start.sh) 与 [Prod](../../scripts/prod/start.sh) 通过根 [docker-compose.runtimes.yml](../../docker-compose.runtimes.yml) 启动 `model3d-workflow-engine`，默认端口为 8101。完整步骤见[部署指南](../../docs/guide/addp部署和开发步骤.md)。

NFS/localfs 源路径必须在 Runtime 容器内可见。通过 Runtime Compose 的 `MODEL3D_DATA_HOST_PATH` 与 `MODEL3D_DATA_CONTAINER_PATH` 配置只读数据根挂载，保持调用方派生的路径在容器内仍可访问；实际默认值与网络配置以 Compose 为准。

三维模型 GLB 和高斯泼溅 KSplat 快显 artifact 由 `model3d_workflow` 直接上传到 Manager infra MinIO。MinIO endpoint 统一来自 ADDP infra MinIO 配置，不为 `model3d_workflow` 另设专用 endpoint。Docker Compose 部署时，Manager 与 runtime 同在 Compose 网络内，统一使用 `minio:9000`；macOS 本机开发使用宿主机 Python Runtime 与私有原生转换器，Manager 与 Runtime 统一访问实际 Infra MinIO 宿主机端口。

OSGB Scene 的对象存储 source 由运行时 staging：先递归下载到本地临时 workspace，再调用 `_3dtile`。对象存储 target 由运行时发布：转换器先输出到本地临时 workspace，再递归上传到 MinIO/S3，并最后上传 `tileset.json`。

Manager 与 Develop 只通过 Common Engine 的 `WorkflowRuntimeProvider` 调用前述算子，不直接调用 `_3dtile`、Assimp、IfcConvert 或其他转换器；注册、能力与协议探测统一见 [Runtime 注册规范](../../docs/spec/workflow/Runtime注册与扩展.md#引擎注册)。

## 测试

```bash
python3 -m venv engines/model3d-workflow/.venv
engines/model3d-workflow/.venv/bin/python -m pip install -r engines/model3d-workflow/requirements-dev.txt -e ./common-python
engines/model3d-workflow/.venv/bin/python engines/model3d-workflow/skp_dependency.py prepare
make test-model3d-workflow
```

SKP 继续使用固定 OpenSKP 1.3.0 的唯一实例化 GLB 路线；`skp_dependency.py prepare` 在停止态统一修正精确图片读取、完整内容去重、正背面材质绑定和未支持材质拒绝，并更新安装 RECORD。未知源码拒绝准备，Worker 和标准测试入口均校验当前修正哈希。开发脚本只在停止态持安装锁准备，活动依赖漂移要求先停止，不现场修包；Linux CI 和产品镜像执行同一准备。其边界见[SKP 规范](../../docs/spec/builtin-formats/三维模型与场景.md#固定-openskp-转换依赖修正)。这不开放 SKP 精确组成授权。

VFF 的材质身份由 `skp_materials.validate_vff_material_bindings` 在固定 SDK 解析后、GLB 写出前复核：原始登记中的重复 ID、XML 重名、名称/目录冲突、缺失绑定，以及全部定义与根节点的正背面和实例悬空引用均明确失败；SDK 绑定结果必须与唯一源候选一致。XML 名和目录名不同但唯一可定位、多个 ID 指向同一材质、没有显式材质的默认面仍允许。该校验复用固定 SDK 的记录边界，不修改其五份源码修正或 RECORD，不解释未知模型/资源语义，也不开放新精确组成授权。现有 Model3D 标准入口覆盖原反例、合法控制和旧产物保留；产品镜像的同一验证脚本增加三项实际拒绝及旧 GLB 保留 smoke，不新增测试入口或服务。

`MODEL3D_WORKFLOW_PYTHON` 可为本页测试或 `make test-module MODULE=engines` 指定原生 Python 3.12（如 `engines/model3d-workflow/venv/bin/python`）。`make test-dev-lifecycle` 核开发生命周期，`make test-manager-online-runner` 和 `make test-online-runner` 核编排。

**产品构建**　Product binary build CI 按变更选镜像。最终 Runtime 用真实 Blender 核静态 GLB、贴图及默认米与手选毫米的 1000 倍比例。统一核源文件不变、失败保留旧产物。网格按世界坐标、三角面、节点实例、材质和实际 UV／贴图核验，允许语义等价的顶点合并。

**FBX**　只收 `binary7400_static_untextured`，唯一主文件 ≤64 MiB，所有网格和图层索引有效，无 Texture、Video、外部引用、动画、蒙皮或形变。ASCII、其他版本和越界声明拒绝。Common 与 Runtime 独立执行 [共同语料](../../common/format/plugins/fbx/testdata/composition-cases.json)。Common 不判授权。Runtime 核 `file/fbx` 计划，只把通过校验的同字节私有快照交 Assimp。禁止换源、修复或改用其他转换器。

FBX 正向夹具 `tests/fixtures/mesh/static-two-triangles.fbx` 为 ADDP 自建的两个静态三角形，13740 字节，SHA-256 `7d585849dadf512d973a0262bd1ef9bc6e1d105b15596e99b50cdb864d06ef30`。制作时从自建 OBJ／MTL 经绑定的 Assimp 5.2.5 导出，再为自有夹具编写 Binary 7400 framing、明确米单位及不透明材质，移除未使用的空图层声明；这只用于夹具制作，产品运行不修改 FBX 源。两个三角形世界坐标分别为 `(0,0,0),(2,0,0),(0,3,1)` 与 `(4,0,0),(6,0,0),(4,3,1)`，Y 向上，材质 RGBA 为 `(0.2,0.4,0.8,1)`。原 Assimp `v5.4.3` 的 `box.fbx`（SHA-256 `ad2d79fe89d4d646bc7930dc952eb28e69976a321b387bf7851ecd3f37e667f8`，原许可保留于 `LICENSE-assimp.txt`）缺少颜色索引，保留为转换前拒绝并保留旧成果的反例。共同语料还保留 Three.js `vCube.fbx` 与原始 `LICENSE-three.txt`，验证合法的索引颜色／法线／UV。OBJ 继续使用自建三角形及漫反射 PNG。构建另核颜色和不透明度。

**OBJ**　FTP／NFS／MinIO 按 Go 格式层的精确组成校验。以 `.obj` 为入口，每行 `mtllib` 的全部余部为一个文件名。MTL 同目录，可多份，读取前核总预算。PNG／JPEG 可在子目录。用目录描述符和 no-follow/nonblock 只开明确依赖，拒绝软链、FIFO、大小写错误和越界，不按 basename 回退。沿 `validate_source` 和 Assimp → GLB 发布，声明贴图却未输出时拒绝。复杂材质仍限基本静态检查。

`obj_to_glb` 探针用两份带空格的同目录 MTL 和两个子目录下同名异色 PNG。核两面几何、UV、材质对应的 PNG 原字节和像元。嵌套 MTL、缺图或越界须在调用转换器前拒绝。

**3DS 与文件判定**　模拟 `stat()` 失败但输出结构残留普通文件标志，并核真实文件、目录及缺失路径。最终 Runtime 经真实 Assimp 反复转换带相对 PNG 的 3DS，检查几何、UV 和内嵌像素。保留 OSGB 等原检查。

MAX 的跨模块验收沿既有 `manager-internal-artifact-lineage`，核对源授权、单位与 bitmap 映射、转换结果、缓存、血缘和零残留清理。专用 Business MinIO 夹具、完整断言及标准入口统一见[Manager MAX Hosted 场景](../../docs/spec/testing/scenarios/Manager文件与预览.md#max-模型-hosted-验收)，实际通过范围按固定版本证据认定。

**SKP**　`make test-model3d-workflow` 以自建共享组件及内嵌贴图核米制尺寸、Y 上轴、实例共享、像素、隐藏及损坏输入拒绝。生产 Runtime 另生成并转换 SKP，核 GLB 和米制尺寸。

**结果认定**　[测试与验收规范的证据索引](../../docs/spec/testing/验收证据索引.md#addp-验收证据索引)分列本机原生、NFS 页面、Linux arm64／amd64 镜像及 S3／Hosted。仅 Converter 或组合依赖通过，不证明完整新 Runtime 镜像可用。Manager 页面、真实三引擎认证与源授权、对象存储、缓存、Monitor 和退出清理须单独验证。失败、超时及下载阻断不算通过，后续成功不解释早期未知故障。
