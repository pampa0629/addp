# ADDP 栅格计算与成果契约规范

对象、发布和资源准入由本文规范。公开参数以[栅格算子契约][doc1]及算子元数据为准，验收样例不作默认值。展示、规模和待验事项见[后续专题](../plan/栅格算子体系后续专题.md)。

## 一、适用范围

适用于 GeoPython 通用栅格算子（含 DEM）、Develop 工作流成果与引擎资源策略。Manager 快显和 Service 地图发布沿各自 Owner 契约。

## 二、资源与执行模型

### 2.1 公开资源和内部对象

公开源使用 ResourceLocator；公开目标使用父目录 ResourceLocator、目标名和 `create/replace` 模式。Develop 在执行期分别解析、授权源与目标，派生唯一的 `addp.workflow.access-plan/v1`。任务定义和公开契约不保存凭据、明文连接、GDAL URI 或访问计划。`raster_load` 为 source-only，`raster_save` 为 target-only，`raster_to_cog` 使用两端计划。

| 对象 | 用途与边界 |
| --- | --- |
| RasterDataset | 当前 execution 内由私有文件支撑的 raster 对象，只通过当前 DAG 的 `$ref` 流转；加载创建快照，计算生成新文件，不修改上游。 |
| RasterTiles | 私有源快照与切片网格描述，通过 raster_tiles 端口惰性流转；不是公开 JSON 数组、whole scope 数据项或通用 foreach。 |
| RasterRef | 只投影尺寸、波段、CRS、transform、四角 extent、NoData 和 overview 等摘要，不建立第二种公开资源身份。 |
| RasterArtifact | 已持久化栅格的成果事实；Develop 根据授权目标构造稳定 locator，不信任 Runtime 返回的路径或 locator。 |

`raster_load` 接受与 GDAL driver 相符的自包含 JP2／J2K、TIFF、PNG、JPEG、HFA IMG。JPEG2000 使用内部定位，HFA 不含 spill、dependent file 或 RRD；伪装为 TIFF 的 VRT 拒绝。TIFF 接受主文件及至多一份同名 PAM（主文件名加 `.aux.xml`）。以 Meta 已提交 DataItem 的身份、layout 和完整 refs 为准，System 和读取方不重组授权对象。未登记 PAM 的单文件 TIFF 可直接读；计划内 PAM 缺失须报组成变化、刷新元数据。存在时一同快照，由 GDAL 解释统计、定位和波段属性。其他 sidecar 沿各自准入，不支持的已登记组合明确拒绝。仅缺 CRS 时可补 `source_crs`；空间操作须有可信 CRS 和 geotransform，像素重采样保留缺失定位事实。

`raster_save` 的 `profile=geotiff/cog/png/jpeg` 分别对应 `tiff/tiff/png/jpeg` 和 `.tif/.tiff`、`.png`、`.jpg/.jpeg`。普通图片不携 CRS、仿射、GCP、RPC、定位旁件、源 EXIF/GPS 或金字塔。批量切片只写 TIFF，IMG 写出暂缓。

| 图片 | 准入与发布前验证 |
| --- | --- |
| PNG | Byte／UInt16 的灰度、Gray+Alpha、RGB、RGBA。逐块精确回读源像元和有效 mask。 |
| JPEG | Byte 灰度／RGB，无 alpha 或无效像元。有损，`jpeg_quality` 为 1–100 整数，默认 90。核全部像元可解码及有效覆盖。 |

单波段 Undefined 作灰度，多波段须有显式颜色角色。无色表、多光谱、浮点、复数或隐式减位深、拉伸、选带和 alpha 合成。私有编码禁 PAM／worldfile，回读主文件、尺寸、波段、类型、颜色角色和全部可解码像元；定位、旁件或校验异常均不调用目标发布。沿既有 create/replace、稳定输出、扫描与清理，Native 和 Hosted 独立取证。

GeoTIFF 和 COG 均属 TIFF 布局 profile，COG 复用唯一编码实现。COG 压缩 DEFLATE/LZW/ZSTD/NONE，块大小为 128–4096 内的 16 倍数。TIFF 压缩及金字塔参数仅用于 TIFF／COG，JPEG 质量仅用于 JPEG。全局 overview 和内部金字塔取完整全局网格，不复用 leaf 局部抽样。

### 2.2 生命周期与有效性

合法异步工作流由 `POST /api/workflow` 返回 202，沿标准 execution 接口查询。部署使用单 worker、多线程，保证进程内状态可查询；目录镶嵌的 GDAL 全局配置操作串行化。成功和失败均清理执行工作目录；当前公共协议没有主动取消接口。

数值分析按最多 512×512 分块，统一排除 NoData、无效 mask、非有限值及非有限或不大于零的 alpha。合法零及部分透明的有效数据正常参与计算，不按透明度缩放原数值；各数据波段独立判断有效性。数值结果使用 Float64，不承诺大整数逐位精度。

## 三、已实现能力

### 3.1 通用算子

| 算子 | 输入及配置 | 结果与约束 |
| --- | --- | --- |
| `raster_load` | source-only 访问计划、可选 `source_crs` | 内部 raster 源快照。 |
| `raster_save` | raster、target-only 计划、GeoTIFF/COG/PNG/JPEG 编码 | 持久化成果摘要；图片不携带 GIS 定位，PNG 无损、JPEG 有损；发布前完成对应校验，转换失败不覆盖目标。 |
| `raster_tile` | raster、单片像素宽高 | 执行内惰性切片集合；右侧和底部保留实际尺寸，不补像元。 |
| `raster_save_tiles` | raster_tiles、target-only 子目录计划、GeoTIFF/COG profile | 按行列顺序逐片发布，稳定片名；失败保留已确认写入事实，每片独立登记资源。 |
| `raster_info` | raster | 尺寸、band dtype/nodata、CRS、transform、四角范围及 overview。 |
| `validate_cog` | raster | GDAL 完整布局校验的 valid、warnings、errors；不靠扩展名或 tiled 标记判断。 |
| `raster_to_cog` | source/target 计划、转换选项 | 唯一通用 COG 转换入口，支持 workflow/direct；旧 TIFF 专用入口删除。 |
| `raster_build_overviews` | raster、递增倍率、算法 | 新栅格金字塔，不改写源。 |
| `raster_reproject` | raster、目标 CRS、可选分辨率、算法 | 新栅格；源 CRS 与空间定位必须有效。 |
| `raster_resample` | raster、尺寸或分辨率、算法 | 两种目标网格配置互斥。 |
| `raster_clip` | raster、bbox 或 GeoJSON Polygon/MultiPolygon、边界 CRS、mode=inside/outside | 默认保留区域内；区域外模式保留源完整网格，将区域内设为 NaN，保留孔洞中的原有效值；Float64 与 alpha 表达有效性，拒绝复数波段。 |
| `raster_mosaic` | 有序 `input_rasters`、目标 CRS/分辨率、first/last、算法 | 至少两个输入，在共同网格完成一次镶嵌；Float64 输出，空白区域为 NaN；拒绝复数波段。输入顺序是计算契约，不由集合排序重排。 |
| `raster_align` | raster、参考 raster、算法 | 输出参考栅格的完整网格，保留旋转；参考像元值不参与计算，源范围外为 NaN。 |
| `raster_update` | 基底及同网格更新源 | 有效更新像元逐数据波段覆盖，无效更新保留基底；保持基底网格，多来源顺序串联。 |
| `raster_stack` | 两个同网格 raster | 按输入顺序追加全部数据波段；网格不一致时拒绝，多个输入通过成对节点组合。 |
| `raster_select_bands` | raster、波段序号数组、multispectral/rgb | 可重排和重复；RGB 必须恰好三个数据波段，不自动推荐或拉伸。 |
| `raster_band_math` | raster、受限表达式 | Float64 单波段；每块最多 512×512，传播 mask、nodata 和无效计算。 |
| `raster_reclassify` | raster、规则数组、band、unmatched=nodata/keep | 精确值或左闭右开区间重分类；同网格 Float64 单波段，源无效像元始终为 NaN。 |
| `raster_aggregate` | raster、整数列/行倍数、sum/mean/min/max | 从左上角分组，忽略无效像元，保留边缘不足整组的像元；无需空间定位，输出 Float64 数据波段。 |
| `raster_polygonize` | raster、必填 band、connectivity=4/8 | 相同整数分类值的连通区域；每区一条 Int64 class_value 与有效二维 MultiPolygon，保留源 CRS、孔洞和旋转，复用矢量保存。 |
| `vector_rasterize` | 有效二维面、同 CRS 参考网格、数值属性／常量二选一、可选所有触及像元 | 输出单波段 Float64／NaN NoData；按当前行序后者覆盖，保留参考完整旋转网格，不继承参考有效性；整数限于 ±(2^53−1)。 |
| `raster_footprint` | `raster` → `GeoDataFrame` | 所选数据波段有效范围的并集/交集，保留源 CRS、孔洞与分离面片。 |
| `raster_statistics` | raster、从 1 开始的 band、可选非空严格递增 percentiles 列表 | 原min/max/mean/总体标准差及有效／无效计数与比例保持；可附加多个0–100固定线性百分位，共享一次全量私有分块排序，不采样；全无效时统计值为null。 |
| `raster_zonal_statistics` | 同网格数值／整数分区、显式波段 | 同类非连通区域合并，输出每类计数及五项统计的普通表；原九列保持。多百分位或同网格外部权重互斥。[分区与扩展](栅格成果验收范围.md#65-栅格分区统计验收边界)。 |
| `raster_focal_statistics` | raster、数据波段、3／5 像元方窗或算子契约已开放的扩展窗口 | 同网格 Float64。中心无效保留 NaN，忽略无效邻居，外缘只计实际像元。多百分位按序输出波段，单项仍单波段；其余方法单波段。方法及精度见[邻域验收](栅格成果验收范围.md#66-栅格邻域统计验收边界)和算子契约。 |
| `raster_vector_zonal_statistics` | raster、同 CRS 有效二维面、显式数据波段、可选覆盖及列前缀 | 每面独立，重叠分别计入，保留几何、属性、行序和原八项统计，沿矢量保存。[权重、百分位、面积及验收](栅格成果验收范围.md#67-矢量分区统计验收边界)。 |
| `raster_proximity` | raster、至多 32 位整数数据波段、显式目标值 | 正交投影网格内，计算到最近有效目标中心的米制欧氏距离。源无效为 NoData、不作障碍，无有效目标失败。[分网格验收](栅格成果验收范围.md#68-栅格邻近距离验收边界)。 |
| `raster_recommend_band_combination` | raster、显式 3–16 个候选数据波段 | 全量共同有效像元的 OIF 三波段排名和推荐 object，取原始存储值，不自动 RGB。 |
| `raster_nibble` | raster、显式分类数据波段、目标值列表 | 北向方形投影网格内取最近原始非目标有效供体，等距按行列顺序，保持无效覆盖。 |
| `raster_boundary_clean` | raster、显式分类数据波段 | 冻结原分类计数，默认 3×3 八邻域单轮扩张／收缩，计数并列取较小分类；保持网格及无效覆盖，Float64／NaN。 |
| `raster_thin` | raster、分类波段与单个前景值 | Guo–Hall 八邻域两子迭代同步收敛，同网格 Float64 骨架 1／有效背景 0／原无效 NaN。 |
| `raster_histogram` | raster、band、bins、可选范围 | 按块全量计数，返回 edges/counts、有效/无效和范围外计数。 |
| `raster_twi` | 汇流面积raster、坡度raster、显式两波段与degree/percent | 同网格Float64地形湿度指数；固定A/米制边长，零坡度NoData，复用COG。 |
| `raster_slope` | raster、必填高程单位、band、degree/percent | 同网格单波段坡度，默认角度。 |
| `raster_aspect` | raster、必填高程单位、band | 投影网格北起顺时针坡向；平坦区域为 NaN。 |
| `raster_hillshade` | raster、必填高程单位、band、方位角／高度角 | 同网格地形晕渲，常规有效灰度 1–255；不表示三维场景。 |
| `raster_contour` | raster、必填高程单位、band、等高距或指定高程 | 源 CRS 的二维 LineString GeoDataFrame，`elevation` 为米；可接既有矢量保存节点。 |
| `raster_snap_pour_points` | 未加权累积计数、同网格同有效覆盖的唯一正编号标记、两个显式波段及米制半径 | 圆内最大计数、再按距离／行／列决胜；保留编号、碰撞失败，嵌套仍由汇水区检查。Native／Linux／Hosted分别记账。 |
| `raster_stream_to_vector_d8` | 既有D8方向、同网格／同有效覆盖0／1河网、两个显式数据波段 | 源CRS二维LineString与既有河段ID／零基起止行列／米制中心间长度；上游补到汇合中心，孤立单像元失败，终点单像元只作端点，复用矢量save。Native／Linux／Hosted分别记账。 |

除 `raster_to_cog` 外，上表算子只支持 workflow。波段表达式允许 `b1/b2/...`、常量、加减乘除、有限常数幂及 `abs/sqrt/log/minimum/maximum`，拒绝属性访问、索引、导入和任意 Python 执行。

跨源表达式须先显式对齐和组合，引用波段任一无效则结果无效，不跳值重归一。多次局部更新按连接顺序执行，后一次有效像元优先。重分类默认 `unmatched=nodata`，区间不能重叠；整数分组全无效为 NaN，有定位时缩放仿射行列向量。区域内裁剪须有正面积交集；轮廓默认各选定数据波段并集，四角 extent 不可代替真实边界。

DEM 基础四项需二维投影和显式高程单位（米／国际英尺／美制测量英尺），水平单位取 CRS。坡度、坡向及晕渲支持北向矩形与保留手性的严格正交旋转网格，等值线仍限北向无旋转。邻域、边缘、平地和空等值线见[工作流栅格契约][doc1]。

## 四、工作流使用与批量切片

### 4.1 常用组合

在 Develop 选择 GeoPython Workflow，从资源树选择源文件，连接计算与保存节点。表格、矢量、普通 object、raster 和 raster_tiles 遵循各自端口类型；内部对象不作为公开调度输入。

| 用途 | 节点组合 |
| --- | --- |
| 单幅计算保存 | raster_load → 重投影／重采样／裁剪／波段计算 → raster_save |
| 跨文件加权 | 两个 raster_load → 显式 raster_align → raster_stack → raster_band_math → raster_save |
| 多文件拼接 | 多个 raster_load → raster_mosaic（有序 input_rasters）→ raster_save；在输入连接区增删或上下调整来源顺序。 |
| RGB 通道生成 | 成对 raster_stack → raster_select_bands（恰好三个数据波段，rgb）→ raster_save |
| 局部更新 | 基底与更新源分别加载 → 必要时对齐／选波段 → raster_update → raster_save |
| 自动批量切片 | raster_load → raster_tile → raster_save_tiles |
| 有效轮廓 | raster_load → raster_footprint → 既有矢量计算／保存节点或 JSON 预览 |
| 地形与水文 | DEM 基础计算可接 `raster_save`，等值线接矢量保存或 JSON 预览。`raster_fill_depressions` 可显式接 `raster_flow_direction_d8`，再接计数／面积／加权累积、上下游流长或出口分区。河流分级、指定点汇水区分别另接二值河网或正编号标记。输入、节点顺序和选择矩阵见 [D8 场景](testing/scenarios/D8水文分析.md)。 |

`raster_info`、统计、直方图及只读轮廓结果可在执行详情查看，不虚构持久成果或目标扫描。Manager 普通查看不隐式触发计算和业务保存，私有 COG 仍由显式快显任务生成；相关规则见 `manager/docs/快显实现规范.md`。

### 4.2 自动批量切片约定

正式名称为“栅格切片” `raster_tile` 和“栅格切片批量保存” `raster_save_tiles`。“语义分割”“实例分割”等名称保留给 AI 图像识别；这里不生成在线地图瓦片。

- 用户设置单片像素宽高，系统自动划分整幅源栅格；从左上角按行、列递增，无重叠、不重采样、不补像元，保留边缘实际尺寸及全无效片。
- 保留源数据类型、原始像元、NoData、mask、alpha、颜色解释和色表；有定位时平移完整仿射网格原点，不复制源整幅金字塔作为切片金字塔。
- 保存目标为已授权父目录下的单段子目录名；片键固定为 `r<行偏移>_c<列偏移>`，文件名为 `<片键>.tif`。逐片物化、编码与发布，不同时加载整批中间成果。
- `create` 要求目标子目录为空；`replace` 仅替换当前网格生成的同名切片，保留其他文件。单幅与批量目标重叠的 DAG 在派发前拒绝。
- 每片具有独立 file/object ResourceLocator，稳定输出为 `outputs.<保存节点>.tiles.<片键>.resource`。Meta 只消费固定层级的已确认资源叶子，沿用父执行、租户和发起人校验，不递归搜索 JSON 或扫描整个 prefix。
- 动态成果采用命名映射 Schema；Orchestrator 尚不支持按任意动态片键绑定调度输入。

### 4.3 发布失败事实

逐片发布无整批事务。失败时保留此前已确认的成果、稳定输出及扫描。当前写入失败的片为结果未知，既不进入确认清单，也不能据此断定远端未写。确认后清理失败仍保留已确认片，下一未发布片为 `not_attempted`，整次 execution 为 failed；后续节点失败不撤回先前确认产物。

失败自动扫描只读冻结的确认成果。顶层 `lineage_facts` 仅写成功终态。确定性和原 Hosted T4 已验第二片拒写、首片发布后清理失败及全部确认后清理失败。[原场景与固定结果](testing/scenarios/栅格工作流.md#栅格主场景固定结果与验收边界)。

## 五、引擎资源配置

Console → System 配置管理 → 引擎配置 → 所选实例 → 栅格引擎资源策略。组合组件统一加载和选择实例，编辑器只收实例 ID。

| 配置 | 初始默认值 | 修改范围与约束 |
| --- | ---: | --- |
| 进程栅格运行上限 | 2 | 平台管理员；所有租户的 workflow/direct 合计共享。 |
| 进程工作流等待上限 | 2 | 平台管理员；有界等待，满额明确拒绝。 |
| 进程 GDAL 块缓存预算 | 256 MiB | 平台管理员；全进程共享，租户不可覆盖。 |
| 租户运行额度 | 继承平台默认 2 | 当前租户的有权限管理员，可在平台上限内覆盖或恢复继承。 |
| 租户等待额度 | 继承平台默认 2 | 当前租户的有权限管理员，可在平台上限内覆盖或恢复继承。 |

租户共享进程总额，额度属于实例控制面，无任务参数、connection_info 或静态 capabilities。普通消费者不获管理权限。按 `resource_groups` 声明需求（含目录镶嵌），一个栅格 execution 只占一个运行名额；direct 立即准入或报繁忙。排队不下载、不建工作目录或打开 GDAL。

运行与等待额度版本化热更新，缩容保留已受理工作，超新上限拒绝新入队。Runtime 首次栅格请求读权威策略并启动轮询，健康探针不初始化，不可用时暂停准入。缓存首次应用，修改须重启。页面分别展示已保存与已应用版本、运行／等待、实际缓存及待重启状态。

建议由有效 CPU、quota/cpuset、内存限额推导，展示时间和依据，采样失败不造建议。管理员手动采用。GDAL 缓存不是 RSS 或总内存上限，建议不保证全部算子安全，无自动容量调整。

### 5.1 距离计算的临时磁盘保护

分类蚕食与邻近距离共用精确距离核心。邻近距离支持北向矩形和严格正交旋转网格，按实际横纵轴长度选点；蚕食仍限北向方形。[几何准入](workflow/栅格采样统计与分类.md#邻近距离)。

- **预留。** 距离及供体私有文件同时存活的逻辑上界为 32 字节／像元。无目标命中的蚕食只估输出，非法分类或无供体沿原失败规则。工作影像创建、后续编码分别再估，核实际尺寸、dtype、瓦片补齐、mask、overview、压缩膨胀与 COG 中间副本。CPU／内存及未知后续尺寸或远端容量不在磁盘保证内。
- **账本。** 同进程按文件系统，在同一锁内检查、登记及协调删除。先读活动私有文件已分配块，再读空闲空间，只扣尚未落盘的承诺。工作影像／编码阶段不抵扣在写文件。各文件系统保留 **2 GiB**，每任务不重复扣。
- **编码。** 线程内固定 GDAL `CPL_TMPDIR` 为当前工作目录，结束或异常恢复上层设置，不改全局或转移到未检查的文件系统。[GDAL 3.8.4 COG 的目录选择实现](https://github.com/OSGeo/gdal/blob/v3.8.4/frmts/gtiff/cogdriver.cpp#L67)。
- **失败。** 空间不足报阶段、所需／可用／待写／余量字节；容量或实际分配不可读时报告未知，不暴露宿主路径。冻结提交的 `Accept-Language`（默认中文），状态查询不改诊断，沿 `EXECUTION_FAILED`。释放登记、清私有文件，保留已确认成果。无队列、重试或新配置与 API。

保护只协调同一 Runtime 的受保护阶段，无实际预分配、文件系统配额或跨进程锁。固定容量、低盘拒绝与恢复分别按[证据](../plan/栅格算子体系后续专题.md#距离计算的临时磁盘保护验收)判定。

## 六、验收入口与有效结论

按场景查标准入口和固定证据。单算子、产品链路、容量与页面分别认定。

<a id="61-标准入口"></a><a id="持久化与证据共用判据"></a><a id="62-dem-验收边界"></a><a id="63-分类栅格转面验收边界"></a><a id="64-矢量栅格化验收边界"></a><a id="65-栅格分区统计验收边界"></a><a id="66-栅格邻域统计验收边界"></a><a id="67-矢量分区统计验收边界"></a><a id="68-栅格邻近距离验收边界"></a><a id="69-分类众数滤波验收边界"></a><a id="610-oif-推荐只读验收边界"></a><a id="611-分类栅格蚕食验收边界"></a><a id="612-分类栅格边界清理验收边界"></a><a id="其他-d8-首期与准备证据"></a><a id="shreve-独立持久化验收"></a><a id="d8-河网转矢量线首期验收边界"></a><a id="d8-河网转矢量线独立-hosted-验收"></a><a id="汇水点吸附首期验收边界"></a><a id="d8-增量子汇水区首期"></a><a id="d8-汇流面积扩展"></a><a id="d8-汇流面积独立-hosted-验收"></a><a id="d8-到河网沿流距离首期"></a><a id="d8-到河网沿流距离独立-hosted-验收"></a><a id="d8-到河网相对高程hand首期"></a><a id="d8-到河网相对高程hand独立-hosted-验收"></a><a id="dem-平均曲率首期"></a><a id="dem-剖面曲率扩展"></a><a id="dem-切向曲率"></a><a id="dem-平面曲率首期"></a><a id="dem-三维表面积"></a><a id="dem-两点通视"></a><a id="地形湿度指数-twi"></a><a id="水流功率指数-spi"></a><a id="分类栅格小斑块筛除"></a>[栅格成果验收范围](栅格成果验收范围.md)

[doc1]: workflow/栅格算子契约.md#栅格计算契约
