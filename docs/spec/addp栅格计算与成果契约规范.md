# ADDP 栅格计算与成果契约规范

对象、发布和资源准入由本文规范。公开参数以[栅格算子契约](workflow/栅格算子契约.md#栅格计算契约)及算子元数据为准，验收样例不作默认值。展示、规模和待验事项见[后续专题](../plan/栅格算子体系后续专题.md)。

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
| `raster_zonal_statistics` | 同网格数值／整数分区、显式波段 | 同类非连通区域合并，输出每类计数及五项统计的普通表；原九列保持。多百分位或同网格外部权重互斥。[分区与扩展](#65-栅格分区统计验收边界)。 |
| `raster_focal_statistics` | raster、数据波段、3／5 像元方窗或算子契约已开放的扩展窗口 | 同网格 Float64。中心无效保留 NaN，忽略无效邻居，外缘只计实际像元。多百分位按序输出波段，单项仍单波段；其余方法单波段。方法及精度见[邻域验收](#66-栅格邻域统计验收边界)和算子契约。 |
| `raster_vector_zonal_statistics` | raster、同 CRS 有效二维面、显式数据波段、可选覆盖及列前缀 | 每面独立，重叠分别计入，保留几何、属性、行序和原八项统计，沿矢量保存。[权重、百分位、面积及验收](#67-矢量分区统计验收边界)。 |
| `raster_proximity` | raster、至多 32 位整数数据波段、显式目标值 | 正交投影网格内，计算到最近有效目标中心的米制欧氏距离。源无效为 NoData、不作障碍，无有效目标失败。[分网格验收](#68-栅格邻近距离验收边界)。 |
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

DEM 基础四项需二维投影和显式高程单位（米／国际英尺／美制测量英尺），水平单位取 CRS。坡度、坡向及晕渲支持北向矩形与保留手性的严格正交旋转网格，等值线仍限北向无旋转。邻域、边缘、平地和空等值线见[工作流栅格契约](workflow/栅格算子契约.md#栅格计算契约)。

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

分类蚕食与邻近距离共用精确距离核心。邻近距离支持北向矩形和严格正交旋转网格，按实际横纵轴长度选点；蚕食仍限北向方形。[几何准入](workflow/栅格算子契约.md#邻近距离)。

- **预留。** 距离及供体私有文件同时存活的逻辑上界为 32 字节／像元。无目标命中的蚕食只估输出，非法分类或无供体沿原失败规则。工作影像创建、后续编码分别再估，核实际尺寸、dtype、瓦片补齐、mask、overview、压缩膨胀与 COG 中间副本。CPU／内存及未知后续尺寸或远端容量不在磁盘保证内。
- **账本。** 同进程按文件系统，在同一锁内检查、登记及协调删除。先读活动私有文件已分配块，再读空闲空间，只扣尚未落盘的承诺。工作影像／编码阶段不抵扣在写文件。各文件系统保留 **2 GiB**，每任务不重复扣。
- **编码。** 线程内固定 GDAL `CPL_TMPDIR` 为当前工作目录，结束或异常恢复上层设置，不改全局或转移到未检查的文件系统。[GDAL 3.8.4 COG 的目录选择实现](https://github.com/OSGeo/gdal/blob/v3.8.4/frmts/gtiff/cogdriver.cpp#L67)。
- **失败。** 空间不足报阶段、所需／可用／待写／余量字节；容量或实际分配不可读时报告未知，不暴露宿主路径。冻结提交的 `Accept-Language`（默认中文），状态查询不改诊断，沿 `EXECUTION_FAILED`。释放登记、清私有文件，保留已确认成果。无队列、重试或新配置与 API。

保护只协调同一 Runtime 的受保护阶段，无实际预分配、文件系统配额或跨进程锁。固定容量、低盘拒绝与恢复分别按[证据](../plan/栅格算子体系后续专题.md#距离计算的临时磁盘保护验收)判定。

## 六、验收入口与有效结论

### 6.1 标准入口

变更前按 owner 和共享消费者确认门禁，使用根 Makefile 及已登记 CI。已有自动发现覆盖时不另建入口；共享执行核心变化须按规范扩散到其他 Runtime。

| 入口 | 覆盖 |
| --- | --- |
| `make test-changed` | 当前工作区受影响 owner 的 T0–T3，缺少 T2 条件时预检失败关闭。 |
| `make test-geopython-workflow` | 真实 GDAL 像元、有效性、网格、COG、内部对象、异步 API、清理及既有工作流回归；Platform CI 的 GeoPython Job 使用同一入口。 |
| `make test-raster-online-runner` | 场景编排、严格成果校验、自动扫描／血缘、浏览器及清理的确定性回归。 |
| `make test-python-ci-registration` | Python owner 和 CI 登记一致性。 |
| `make test-module MODULE=develop` | Develop 授权、Adapter、稳定输出及相应 T0–T3。 |
| `make test-meta-postgres` | Meta 自动扫描身份与固定切片资源叶子的真实 PostgreSQL 回归。 |
| `make test-system-iam-postgres` | System 资源策略、额度、版本及管理员身份的 PostgreSQL 回归。 |
| `make test-common-python` | 公共执行与准入核心；改动时同时验证受影响 Runtime。 |
| `make test-system-frontend` / `make test-console-frontend` | 配置入口、权限、引擎层级及页面交互。 |
| `make test-common-frontend` / `make test-develop-frontend` | 共享资源选择与批量构图；跨引擎／搜索勾选同步、顺序、取消、整批撤销／重做、保存重载及窄屏操作。 |
| `make test-online ONLINE_SUITE=raster-workflow-capacity` | 四波段受限容量矩阵，独立手工 Hosted，不证明默认配置安全。 |
| `make test-online ONLINE_SUITE=raster-contour-persistence` | 等值线两种高程模式，见 [6.2](#62-dem-验收边界)。 |
| `make test-online ONLINE_SUITE=raster-polygonize-persistence` | 分类转面三链，见 [6.3](#63-分类栅格转面验收边界)。 |
| `make test-online ONLINE_SUITE=raster-proximity-persistence` | 原方形距离双链，见 [6.8](#68-栅格邻近距离验收边界)。 |
| `make test-online ONLINE_SUITE=vector-zonal-statistics-persistence` | 矢量分区三链，见 [6.7](#67-矢量分区统计验收边界)。 |
| `make test-online ONLINE_SUITE=raster-band-recommendation-workflow` | 只读 OIF，见 [6.10](#610-oif-推荐只读验收边界)。 |
| `make test-online ONLINE_SUITE=raster-nibble-persistence` | 分类蚕食三链，见 [6.11](#611-分类栅格蚕食验收边界)。 |
| `make test-online ONLINE_SUITE=raster-boundary-clean-persistence` | 单轮边界清理三链，见 [6.12](#612-分类栅格边界清理验收边界)。 |
| `make test-online ONLINE_SUITE=raster-focal-mode-persistence` | 分类众数三链，见 [6.9](#69-分类众数滤波验收边界)。 |
| `make test-online ONLINE_SUITE=raster-focal-statistics-persistence` | 邻域六链，见 [6.6](#66-栅格邻域统计验收边界)。 |
| `make test-online ONLINE_SUITE=raster-zonal-statistics-persistence` | 整数栅格分区四链，见 [6.5](#65-栅格分区统计验收边界)。 |
| `make test-online ONLINE_SUITE=vector-rasterize-persistence` | 矢量栅格化三链，见 [6.4](#64-矢量栅格化验收边界)。 |
| `make test-online ONLINE_SUITE=raster-workflow` | 原栅格主场景 T4，仅 GitHub Hosted 独占部署，保留 1740 秒业务预算。 |

日常计算用 `make test-geopython-workflow`；改发布、授权或扫描时补对应 Owner 门禁与场景。本地 Infra 连接前执行 `bash scripts/infra/status.sh`，只使用规范允许的 PostgreSQL 测试库。重启由用户走标准生命周期。

#### 持久化与证据共用判据

下列保存专项按各自登记的隔离部署、身份、期限、归档和权限执行。共同前提覆盖的五项沿原同源 Runtime、NFS、普通 User 12 项权限及 600 秒，首次源扫描所用的准备身份与业务执行者分别取证，限时元数据授权逐笔撤销。[独立持久化公共前提](testing/scenarios/Manager与空间成果.md#独立持久化专项公共前提) · [水文与分区共同要求](testing/scenarios/Manager与空间成果.md#水文与分区统计专项共同要求)。

- **物理成果。** Runtime 按授权目标写，Meta 经真实数据面回读。以独立期望核全部物理结果和同次原网格／结构；COG 核像元、mask、布局及适用概览，artifact／物理／Meta 的大小严格为同一正整数。CSV／GeoPackage 按各自 Schema 和物理大小核验。普通表或矢量沿既有 `save`，不新增 RasterArtifact。
- **扫描与血缘。** 只核本次确认的精确目标，按父 execution、实际 User、Tenant 和 Engine 认定。血缘读当前执行的实际输入并核 Monitor，源和先前成果须保持。只读结果无持久化成果、目标扫描或派生血缘。
- **失败与退出。** 领域负例命中当次入口或节点及冻结语言，按场景核零发布、零新增扫描与零派生。已确认发布后的失败另沿 [4.3](#43-发布失败事实)。核工作区、NFS、Runtime、部署、Infra 及专项声明的资源确实清理。
- **认定。** Runner、Native、Linux、Hosted API、普通用户页面、业务 DELETE、覆盖冲突和容量分别取证。固定通过仅适用该版本与矩阵；归档没有原件时不计离线物理复核。

### 6.2 DEM 验收边界

坡度、坡向、晕渲在原 Raster T4 核 COG、扫描、血缘及页面参数，等值线在该轮只核计算及 JSON 预览。独立 `raster-contour-persistence` 的 `54acffb1c` 另验两种高程模式、NFS 单文件 GeoPackage、普通发起人、大小、精确扫描、当前执行血缘／Monitor 和清理；内部图层沿容器边界。本轮不含 Manager 绘制、HTTP Range、业务删除、覆盖冲突或容量。[当前验收基线](../plan/栅格算子体系后续专题.md#二当前验收基线)

| 水文专项 | 固定 Hosted 结果 |
| --- | --- |
| 填洼／流向／无权累积 | `8599f94ed`／`3944846c9`／`4fba03313` 各自通过 API 保存。无权累积同源码 Linux Native 全量 2,360 项通过。 |
| 出口分区 `raster_drainage_basins_d8` | `6bf471fc2` 的 4 COG／14 次双语失败通过，核开放终点按行列编号、全幅唯一归属与守恒。 |
| 统一流长 | 唯一 `raster_flow_length_d8`，必填 `method=downstream/upstream_longest`。`fdbe2d58d` 每种 6 COG／14 次双语失败通过，业务 543,430／414,932 毫秒。相关输入 `093a685b8` Linux Native 8,413 项通过。 |
| Strahler | `bde58e038751d932888bd7696046715e4ba21410` 的 6 COG／16 次双语失败通过（436,228 毫秒），核同最高级汇合升级、断流、闭包和有效零。 |

证据按各轮实际场景独立认定。水文现场物理核验已记，原 TIFF 未归档的轮次无离线重算；统一流长不证明旧 DAG 批迁、任意河网、UI、容量、业务 DELETE 或当前 HEAD。[水文固定证据](testing/scenarios/D8水文分析.md#水文专项的固定结果与待验边界) · [后续专题](../plan/栅格算子体系后续专题.md)。

### 6.3 分类栅格转面验收边界

固定 `6cd2bb7b0` 的独立 `raster-polygonize-persistence` 通过四邻接、八邻接及重分类接转面三链。独立核完整像元和连通区域、Int64 分类、二维 MultiPolygon、源 CRS，以及三次精确扫描、当前血缘与清理。该结果限 API 保存，矢量栅格化另验。[固定结果](../plan/栅格算子体系后续专题.md#二当前验收基线)。

### 6.4 矢量栅格化验收边界

固定 `764bf53a9` 的独立 `vector-rasterize-persistence` 通过属性／中心覆盖、常量／全部触及和转面后栅格化三条 COG。独立核完整像元、mask、Float64／NaN、旋转网格与非法字段拒绝；成果、三次精确扫描、血缘及清理沿[共用判据](#持久化与证据共用判据)。点线栅格化、自动范围、插值和完整 Int64 分类往返未覆盖。[固定结果](../plan/栅格算子体系后续专题.md#二当前验收基线)。

### 6.5 栅格分区统计验收边界

固定 `5e49199e8` 的独立 `raster-zonal-statistics-persistence` 通过显式多波段、重分类接统计、超预览上限与全无效分区四份 CSV。核完整分类、计数、统计、null、固定列与有限预览，以及非法波段／网格失败、四次精确扫描、两源血缘及清理。该轮未验矢量分区、分位数、面积加权或自动对齐。[当前验收基线](../plan/栅格算子体系后续专题.md#二当前验收基线)。

扩展保留原九列。显式非空严格递增 percentiles 按序追加 percentile_i／percentile_value_i，共用外排序归并；同网格外部权重与百分位互斥，追加 weight_sum／weighted_sum／weighted_mean，全 1 与原 sum／mean 等价，缺权重或非法值失败。严格布尔 `include_weighted_stddev=True` 可追加总体标准差，分母 Σw，全 1 沿原 stddev，全零／无有效数值为 null，一个正权重为 0。默认关闭不改 Schema；精确方差直接开方舍入。仅走原 CSV 保存。[法则](workflow/栅格算子契约.md#栅格与矢量面分区的外部权重) · [分项验收](testing/scenarios/分区统计.md#栅格分区统计)。

### 6.6 栅格邻域统计验收边界

固定 `fe0d7cc8e` 的独立 `raster-focal-statistics-persistence` 通过 3×3 sum/min、5×5 mean/max/stddev、重分类接 3×3 stddev 六条 COG。519×515 旋转多波段独立核像元、mask、边缘、跨块、无效中心及 Float64／NaN，非法波段或窗口失败清理。预检及业务 359,770／600,000 毫秒，归档已审计；同源 Linux Native 1,251 项及 Platform 通过。该轮未验全部组合、权重、半径、分位数、众数、客户端写 NFS 或页面。众数另见 [6.9](#69-分类众数滤波验收边界)。[验收基线](../plan/栅格算子体系后续专题.md#二当前验收基线) · [各窗口与扩展证据](testing/scenarios/邻域统计与IDW.md)。

支持方法及窗口以算子契约为准。percentile 仅收严格递增非空列表，移除旧单值参数；median 的偶数有效邻居取中间两值均值。weighted_sum 只收显式非负权重、不归一化，全 1 等价 sum，真正溢出沿 sum 写 NaN。

### 6.7 矢量分区统计验收边界

固定 `9b2830a39` 的独立 `vector-zonal-statistics-persistence` 通过三份 GeoPackage（98,304／98,304／131,072 字节，169,803／600,000 毫秒）。已登记面与旋转多波段 TIFF 覆盖重叠、孔洞、多部件、网格外及全无效。独立核原几何、属性、行序、字段类型、计数／统计／null。前两链各核两源血缘，重分类→转面→统计只核实际 TIFF 输入。非法波段、统计列冲突须零发布／扫描，归档及退出已复核。该轮无重投影、修复、面积加权或百分位。[验收基线](../plan/栅格算子体系后续专题.md#二当前验收基线)。

- **外部权重。** 成对提供同网格权重栅格和波段，与 percentile 互斥。沿中心或全部触及，重叠面独立，不按面积分摊。追加前缀化权重和／加权和／加权均值，原八列及几何属性保持。全 1 沿原 sum／mean，必需位置缺失或负权重失败。
- **外部权重总体标准差。** `include_weighted_stddev=True` 可追加前缀字段，全 1 沿原 stddev，全零／无覆盖／无有效值为 null，单正权重或常量为 0。默认关闭，字段冲突拒绝。沿有界精确累计及直接平方根。
- **面积加权。** `include_area_weighted=True` 追加 covered_area_m2／valid_area_m2／area_weighted_mean（带前缀）。用投影坐标的实际正交叠面积，平方米计量，独立于 all_touched，孔洞扣除、重叠分别计算。有效面积零时均值 null。与外部权重、百分位、加权标准差互斥。`include_area_weighted_stddev=True` 可再追加前缀化 area_weighted_stddev，按总体分母及未舍入均值，保持数值单位；正有效面积的常量／单像元为 0，无有效面积为 null。关闭不算二阶矩。

扩展沿 GeoDataFrame／GeoPackage，无新权限、资源身份或自动对齐。[算子契约](workflow/栅格算子契约.md) · [分项验收](testing/scenarios/分区统计.md#矢量面分区统计)。

### 6.8 栅格邻近距离验收边界

方形基线 `7c2d47ed5`；共享距离核扩展后 `e712b3b13` 的 `raster-proximity-persistence` 通过米制 Int32 多波段与美制测量英尺 UInt32 两条 COG。独立核全幅像元、mask、米制单位、源网格及 CRS。两份严格大小仍为 1,025,454／2,116,652 字节，有效像元 265,676／267,235，预检及业务 130,686／600,000 毫秒。非法波段、无有效目标拒绝，扫描、当前血缘及清理通过，归档已审计。[验收基线](../plan/栅格算子体系后续专题.md#二当前验收基线)。

现行算法还接受北向矩形及严格正交旋转网格，横纵实际米制长度独立，拒绝剪切、单轴镜像及未知单位。矩形与旋转已有 Native／runner，真实 Hosted 按各自场景认定；方形结果不覆盖它们。数值极限、故障注入及等距目标身份按 Native；测地／成本距离、最短路径及任意网格不在契约内。[分网格证据](testing/scenarios/邻近距离.md) · [精确距离契约](workflow/栅格算子契约.md#邻近距离)。

### 6.9 分类众数滤波验收边界

固定 `a7d627e5a` 的独立 `raster-focal-mode-persistence` 通过 3×3、5×5、重分类接 3×3。最高频并列时优先中心原类，其次较小分类。独立逐窗口 Counter 核旋转跨块完整精确数组与 mask，包括零、负值、±(2^53−1)、相邻大值及未选波段中的非法值；不以近似比较掩盖整数误差。非法波段、小数及越界分类拒绝。三份大小 23,355／24,782／13,789 字节，各 267,227 个有效像元，预检及业务 166,599／600,000 毫秒。物理、扫描、血缘及清理已审计，其他窗口组合、边界清理和容量未覆盖。[验收基线](../plan/栅格算子体系后续专题.md#二当前验收基线)。

### 6.10 OIF 推荐只读验收边界

固定 `e712b3b13` 的独立 `raster-band-recommendation-workflow` 通过 API 只读。独立全量 NumPy／解析参考核专业执行的完整 object、共同域、相关矩阵及 560 组合。16 候选的共同有效像元 267,275、无效 10；455 个有限评分和 105 个常量排除，候选逆序同结果。正交样本核零相关无界与并列。源 locator／参数匹配公开 DAG，Monitor 只核安全投影。

五类失败及成功均只做显式源扫描，无成果、额外扫描或派生血缘。源原件、mask、定位、scale、大小、元数据和血缘保持。预检及业务 32,421／600,000 毫秒，零残留及归档审计通过。无 UI、影像保存、自动 RGB、专题效果或容量证据。[验收基线](../plan/栅格算子体系后续专题.md#二当前验收基线)。

### 6.11 分类栅格蚕食验收边界

固定 `a7d627e5a` 的独立 `raster-nibble-persistence` 通过直接蚕食、重分类接蚕食与无命中等值三链。519×515 北向方形多波段，独立全幅整数平方枚举从原稀疏供体按行列裁决，精确核分类／mask、零／负值、安全整数、等距及跨无效区。禁止用产品 EDT 或近似数组自证。非法波段、越界分类或无供体时无发布／扫描。三份大小 27,216／27,216／13,871 字节，各 265,670 个有效像元；160,978／600,000 毫秒，归档与清理通过。细化、边界清理、任意网格或容量另验。

同固定版本 Linux Native 1,652 项通过（21 warnings，零失败／跳过），`make test-platform` 通过。macOS 1,652 项及 Ubuntu／NumPy 2.2.6／GDAL 3.8.4 专项 233 项另计。26 条新回归核 UInt64、NoData 混同及显式 mask。众数、蚕食、OIF 的独立 Hosted 和标准 Native 回归分层认定。[验收基线](../plan/栅格算子体系后续专题.md#二当前验收基线)。

### 6.12 分类栅格边界清理验收边界

[Hosted 39625363775／Job 119309061524](https://github.com/pampa0629/addp/actions/runs/39625363775/job/119309061524) 固定 `1b5a26bc1a0a18d0e9133a8b4c4544f7faf277dd`，通过直接、重分类后及全无效三条 COG。519×515、EPSG:4326 旋转六波段；独立全图 Counter 和两阶段全幅 oracle 核安全整数并列、像元／mask、布局／金字塔及未继承 scale／offset／色表。严格大小 31,270／13,788／10,787 字节，有效像元 267,227／267,227／0。非法波段、小数及越界三次均命中真实诊断，无发布／扫描／派生。194,662／600,000 毫秒，扫描、血缘、源旧保持和清理通过。

已复核归档与日志，TIFF 未归档，不计离线回读。同版本 Linux／Platform 当轮缺已审计终态；UI、容量、业务 DELETE、覆盖冲突、双向多轮与细化另验。[当前验收基线](../plan/栅格算子体系后续专题.md#二当前验收基线)。

#### 其他 D8 首期与准备证据

下列 Native 与 Runner 记录限相应输入，独立 Hosted 未取得通过证据。完整图、精确输出与失败规则见[算子契约](workflow/栅格算子契约.md)。准备状态见[后续工作](../plan/栅格算子体系后续专题.md#三后续工作)。

| 专项 | 独有规则与已验范围 |
| --- | --- |
| 加权累积 `raster_flow_accumulation_weighted_d8` | 显式同网格同覆盖双输入，权重非负有限，不计自身。逐源路径核全幅、全 1 等价及出口总量守恒。本地 `make test-geopython-workflow` 全量 3,296 项通过，含真实 COG、双语失败和清理。[持久化场景](testing/scenarios/D8水文分析.md#raster-flow-accumulation-weighted-d8-persistence)。 |
| 指定点完整汇水区 | 保留唯一正编号，含点自身及完整上游，拒绝嵌套；未选有效区为零、原无效为 NaN。本地 3,553 项通过，核完整路径／mask、编号、准确双语失败及异步 COG 清理。[持久化场景](testing/scenarios/D8水文分析.md#raster-watershed-d8-persistence)。 |
| 河段编号 | 显式流向与同网格同覆盖 0／1 河网，河源和汇合点开启新段，汇合点归下游，起点按行列从 1 编号。断流或非法全图失败，非河网有效零。本地全量 3,852 项；独立 GDAL 50、脚本 63 项与登记另计。准备矩阵 6 COG／16 次双语拒绝。[场景](testing/scenarios/D8水文分析.md#d8-河段编号独立持久化)。 |
| Shreve | `raster_stream_order_d8` 复用唯一图校验，`method=strahler/shreve`，默认 Strahler；Shreve 河源为 1，汇合求和，超 2^53−1 拒绝。非河网有效零、无效 NaN。本地全量 4,136 项；`5898d1aa18f9db66ce80b121e0ed2182c0865939` Linux 同数通过，`883aed7b5` 扩展夹具后 Linux 4,189 项通过。 |

### Shreve 独立持久化验收

独立 `raster-stream-shreve-d8-persistence` 准备 6 条 Shreve COG 和默认／显式 Strahler 两条对照，9 类共 18 次准确双语失败，沿原 12 权限、600 秒和[共用判据](#持久化与证据共用判据)。逐源头路径核完整量级、mask、出口源头数守恒、排除非河网供体及对角交叉；两份 Strahler 物理结果相等。整数累计越界只按 Native，Hosted 的非法 64 位方向码不代替它。

本地 Native 专项 53、独立 runner 65、共享入口 24 组及登记已验，固定 `883aed7b5` Linux Native 4,189 项通过；真实 Hosted 未有通过证据。[准备矩阵](testing/scenarios/D8水文分析.md#shreve-独立持久化验收) · [固定证据](../plan/栅格算子体系后续专题.md#三后续工作)。

### D8 河网转矢量线首期验收边界

`raster_stream_to_vector_d8` 沿唯一河段编号生成源 CRS 二维线。每条真实河网边恰一次，汇合边归上游，保留全部中心、原 ID（可间隔）、零基起止行列与米制长度。孤立单像元整次失败，单像元汇合终点只作端点，不产零长度线。沿矢量 save／GeoPackage。[算子契约](workflow/栅格算子契约.md#栅格计算契约)。

本地修正提交 `5419a73ad` 全量 4,392 项通过（候选树 `9502d54c6f6b360e74ad4992cd79b6bce82e25aa`，日志 SHA-256 `6a1ee21d37cf3508e08e3b790ff88b2406e4d1ac2703166df6afbf7f85245503`），核独立逐边、几何、字段、单位及异步双语失败清理，零失败／跳过／筛除，无新增崩溃。固定 `9e4339d5583e0d22b5253e44b716bd6d0d2795ec` Linux Native 全量 4,527 项通过，零失败／跳过／筛除，含后续独立夹具。真实平台扫描、血缘、Monitor、UI 和容量另验。[专题终审](../plan/栅格算子体系后续专题.md#原生稳定性)。

### D8 河网转矢量线独立 Hosted 验收

`raster-stream-to-vector-d8-persistence` 按 8 GeoPackage、10 类共 20 次准确双语失败准备。三种单位、累积阈值、DEM／填洼及空河网／全无效各有样例。独立逐边核完整几何、ID、行列、米制长度及交叉；空成果核 Schema／CRS，数值极限归 Native。[完整矩阵](testing/scenarios/D8水文分析.md#d8-河网转矢量线独立-hosted-验收)。

| 准备证据 | 固定范围 |
| --- | --- |
| `make test-geopython-workflow`（`-k stream_to_vector_d8`） | 候选树 `2290b776308c6e0c86940a4a6f0557a48f598906`，158 通过／4,280 筛除，含 46 个新增夹具、8 原 GeoPackage、20 双语失败及 23 类篡改拒绝。日志 SHA-256 `89cf9b3e1ae6efbe5dbb9c3cc8c0faeb1d4afc409da51eb8ce7f48b6f6f9157e`。 |
| `make test-raster-stream-to-vector-d8-online-runner` | Node 24.11.1，63 项及登记通过。日志 SHA-256 `a5a53ce92de30f6d24e240ea662b64d2e84b181b958ff72c832be4d700c4e6fc`。 |
| `make test-raster-online-runner` | 25 组 Python、215 项生命周期及隔离身份 Go T1；与专项有重叠。日志 SHA-256 `b52e1fa5f190351d166207ca1186873a9322c9a1f1184a243412926ae6c2c496`。 |

三种单位直接样本各 21 线／444 边／465 顶点，跳过终点 ID 2。阈值、DEM、填洼链分别 34／7／5 线、3,542／3,612／2,582 边。按同源 Runtime、NFS、原 12 权限和 600 秒准备，登记与本地门禁已验，真实 Hosted、平台扫描血缘与隔离退出仍待取证。

### 汇水点吸附首期验收边界

`raster_snap_pour_points` 在米制圆半径内取最大未加权累积计数，允许跨分水岭，按距离／行／列决胜。保留唯一编号，碰撞整次失败；嵌套由汇水区算子独立拒绝。本地 Native 全量 4,786 项通过，核完整像元／mask、单位与边界、双语诊断及异步 COG 清理。独立 Hosted 入口及夹具已准备，实际运行待验。[算子契约](workflow/栅格算子契约.md) · [证据与缺口](../plan/栅格算子体系后续专题.md#三后续工作)。

### D8 增量子汇水区首期

`raster_subcatchments_d8` 允许嵌套正编号，包含点自身，按下游遇到的第一个指定点分出互不重叠子区。未选有效区为零、原无效为 NaN。严格校验全图、网格、覆盖及编号；`raster_watershed_d8` 仍是拒绝嵌套的完整上游语义。[算子契约](workflow/栅格算子契约.md)。

本地 Native 全量 5,073 项通过，核逐路径、mask、嵌套对照、双语失败及 COG 清理；后续登记变更后的 398 项专项不计新全量。独立 `raster-subcatchments-d8-persistence` 准备 7 链／30 次准确双语拒绝，含非嵌套等价、嵌套拒绝及吸附接入。新增夹具所在 Native 专项 247 项（新增 73、筛除 4,912）、runner 63 项及登记通过；实际 Hosted 待验。[后续专题](../plan/栅格算子体系后续专题.md#三后续工作) · [场景](testing/scenarios/D8水文分析.md#raster-subcatchments-d8-persistence)。

### D8 汇流面积扩展

`raster_flow_accumulation_d8` 的 `measure=count/area` 共用 D8 图校验与计数核心。默认 count 不计自身，area 含自身，按投影矩形像元及线性单位统一平方米。开放终点累入，无效覆盖保留。本地 Native 全量 5,264 项通过；既有计数 Hosted 不覆盖面积模式，独立面积保存按对应场景取证，尚无 Hosted 通过证据。[算子契约](workflow/栅格算子契约.md) · [后续专题](../plan/栅格算子体系后续专题.md#三后续工作)。

### D8 汇流面积独立 Hosted 验收

验收见 [D8 汇流面积持久化场景](testing/scenarios/D8水文分析.md#raster-flow-accumulation-area-d8-persistence)。

### D8 到河网沿流距离首期

显式同网格同覆盖 D8 方向与二值河网。沿既有流路到首次河网中心，河网自身零，未达为 NoData。非法全图、断流拒绝。只准已知线性单位的北向矩形投影网格，横纵及对角中心步长统一米制，原网格／CRS 的 Float64／NaN 沿 COG。[算子契约](workflow/栅格算子契约.md)。

本地 Native 全量 5,605 项通过，含独立逐源路径、首次命中、完整像元／mask、三种单位、十万像元长路径、COG／概览、双语失败及异步保存清理。Linux 与平台层按[后续专题](../plan/栅格算子体系后续专题.md#三后续工作)认定。

### D8 到河网沿流距离独立 Hosted 验收

验收见 [D8 到河网沿流距离持久化场景](testing/scenarios/D8水文分析.md#raster-distance-to-stream-d8-persistence)。

### D8 到河网相对高程（HAND）首期

显式 D8 方向、二值河网和 DEM 三个同网格同覆盖输入。全图下游高程允许持平，逆坡拒绝。到首次河网的高差统一米制，河网及等高非河网为合法零，未达及原无效为 NoData。[算子契约](workflow/栅格算子契约.md)。

本地 `make test-geopython-workflow` 全量 6,007 项通过（含新增 313 项，零失败／跳过／筛除），JUnit 与通用进度一致，输入未漂移。独立 Hosted 按下列场景认定。

### D8 到河网相对高程（HAND）独立 Hosted 验收

验收见 [D8 到河网相对高程（HAND）持久化场景](testing/scenarios/D8水文分析.md#raster-hand-d8-persistence)。

### DEM 平均曲率首期

`raster_curvature(input_raster, band, elevation_unit, method='mean')` 的四种方法共用完整有效 3×3 九点等权二次曲面拟合（含自由常数项）、显式波段、三种高程单位及独立水平换算。使用北向矩形投影网格和原生 64 位高程相对差值，带 halo 单次读不超 512×512。边缘或无完整邻域为 NoData，整幅无有效邻域仍可成功。米制步长不可表示或高差、导数、结果非有限时失败。保持原网格／CRS、Float64／NaN 和 COG。默认 mean 为平均曲率，凸正凹负、单位 `1/metre`。[算子契约](workflow/栅格算子契约.md)。

本地 `make test-geopython-workflow` 全量 6,271 项通过（含平均曲率 151 项，零失败／跳过／筛除），候选树 `b5aab7222f5ce61f83fe60d47101d94befae8284`，日志 SHA-256 `b1ebc6193e7b96f9aa004b36d967564649c6f6253a3e6b6ad078089aae9e1ca4`。`3fe8aa81c` 的 Linux Native 6,394 项只证当时平均曲率及夹具。后续 `05e44e4a0` 的 Hosted 8 链／24 次双语失败通过。保留 GDAL 概览整数减半修正与旧崩溃边界。[固定 Job 和证据](testing/scenarios/DEM曲率与地形指标.md#dem-平均曲率独立-hosted-验收)。

### DEM 剖面曲率扩展

`method=profile` 取最大坡降方向的竖剖面曲率，凸正凹负、`1/metre`。仅九点原高程严格相等的水平平地为零；其他零梯度为 NaN NoData，不设近零阈值。方向未定不掩盖非有限失败，共用[拟合与保存规则](#dem-平均曲率首期)。

`cb2a25b5b` Linux Native 6,643 项及 Platform 通过，本地 6,642 通过加 1 项范围外 Parquet-PyArrow 失败分记。Hosted 前两轮在 600 秒超时，首轮无最终报告，第二轮完成 12 链但仍缺负例及源最终回读。`7157fb44f` 复验通过 12 链／26 次双语失败、物理、扫描血缘与清理。[固定 Job 和失败](testing/scenarios/DEM曲率与地形指标.md#dem-剖面曲率独立-hosted-验收) · [后续专题](../plan/栅格算子体系后续专题.md)。

### DEM 切向曲率

`method=tangential` 沿等高线切向取曲面法向曲率，横向凸正凹负、`1/metre`。平地严格为零，其他零梯度为 NoData，无坡度阈值。直接计算，`2×mean−profile` 仅供交叉核验。既有 mean／profile 结果、非有限拒绝及[共用拟合](#dem-平均曲率首期)保持。

本地专项 562 项与旧 runner 66 项通过，本地标准全量 6,917 通过／1 项既有 Parquet-PyArrow 失败。Hosted 首轮 `2f704eb17` 超时、无最终报告；`909be4e7b` 复验通过 13 链／26 次双语失败，完整 Job 日志未补取。Linux 另以 `6cdc38dff` 的 6,918 项认定。[当前验收基线](../plan/栅格算子体系后续专题.md#二当前验收基线) · [后续专题](../plan/栅格算子体系后续专题.md) · [测试场景](testing/scenarios/Manager与空间成果.md) · [固定证据](testing/scenarios/DEM曲率与地形指标.md#dem-切向曲率独立-hosted-验收) · [算子契约](workflow/栅格算子契约.md)。

### DEM 平面曲率首期

`raster_curvature(method=plan)` 是等高线水平投影曲率，横向凸正凹负、`1/metre`。九点原高程严格相等及倾斜平面为零；其他精确零梯度为 NoData，极小非零梯度继续计算。不可表示或非有限拒绝。沿[共用拟合](#dem-平均曲率首期)，保留另三种结果。[算子契约](workflow/栅格算子契约.md)。

本地 Native 全量 7,149 项通过（含新增／扩展 165 及原相关 626 项）。固定 `79ebc6ff9` Linux Native 7,253 项及同源 Hosted 15 链／26 次双语失败通过；父 Platform 的 crypto 依赖冲突另记。四种曲率的固定门禁各自认定，均不外推 UI 或容量。[平面曲率基线](../plan/栅格算子体系后续专题.md#二当前验收基线) · [固定 Job 和失败](testing/scenarios/DEM曲率与地形指标.md#dem-平面曲率独立-hosted-验收)。

#### DEM 三维表面积

`raster_surface_area` 返回普通 DataFrame，含面片数、参与投影面积和双对角逐面片较小／较大／平均表面积及比值。仅计算四角有效像元中心之间的区域，外缘不补面积，统一 m²；双对角平均是离散估算，无实测面积或误差界。沿 CSV 保存。[数学与失败契约](workflow/栅格算子契约.md#dem-三维表面积统计)。

Native 专项 114 项纳入受影响回归 592 项通过，8,056 筛除不计。核独立向量叉积、单位／64 位相对差值、完整覆盖、数值拒绝、异步 CSV／语言及清理。独立 Hosted 准备 12 成功／36 次双语拒绝／510 全检、存 12 原 CSV、600 秒；实际扫描和血缘以正式场景为准。[测试场景](testing/scenarios/Manager与空间成果.md#dem-三维表面积统计独立-hosted-验收)。

### DEM 两点通视

`raster_line_of_sight`返回一行普通表，记录两点水平距离（米）和可见、遮挡或无法判定的稳定状态码。可接现有`save`保存CSV，沿用普通表预览、授权和失败清理，不生成RasterArtifact。网格边界、端点和NoData判定见[算子契约](workflow/栅格算子契约.md#dem-两点通视)。

### 地形湿度指数 TWI

`raster_twi` 用含自身的平方米汇流面积、同网格 degree/percent 坡度及方形像元的米制边长，取自然对数 ln((A/d)/tanβ)，d 为米制边长。零坡度 NoData、非零无阈值，保留负指数及合法零。单位冲突或非法有效值拒绝，输出保留共同有效域并沿 COG。[算子契约](workflow/栅格算子契约.md#地形湿度指数-twi)。

Native 受影响回归 734 项通过（含 155 专项），8,174 筛除不计。固定 `128a533078` 的[独立 Hosted](https://github.com/pampa0629/addp/actions/runs/40818720334/job/123265876421)通过 14 成功／52 次双语失败／833 全检，421,186／600,000 毫秒。14 原 COG、精确扫描血缘及清理已审计，不外推 Linux 全量、UI、容量或数值极限。[基线](../plan/栅格算子体系后续专题.md#二当前验收基线) · [场景](testing/scenarios/Manager与空间成果.md#地形湿度指数-twi-独立-hosted-验收)。

### 水流功率指数 SPI

显式面积与坡度双源，固定 (A/d)×tanβ，单位 `metre`，零坡度为 0，非零无近零阈值。复用准入、原生分块和 COG，TWI 保持。独立 Hosted 准备 14／52／833、14 原 COG 和 600 秒；实际通过依场景。[算子契约](workflow/栅格算子契约.md#水流功率指数-spi) · [测试场景](testing/scenarios/Manager与空间成果.md#水流功率指数-spi-独立-hosted-验收)。

### 分类栅格小斑块筛除

`raster_sieve` 按原 4／8 邻接及像元数筛选，由原始达标的直接相邻斑块供值。无供体保留，单轮冻结，不填洞或传播。保留原无效覆盖、网格、CRS，沿 COG。独立 Hosted 准备 6／28／189、6 原 COG 及 600 秒，Linux 与实际 Hosted 各按证据。[算子契约](workflow/栅格算子契约.md#分类栅格小斑块筛除) · [测试场景](testing/scenarios/分类栅格与形态处理.md#分类栅格小斑块筛除独立-hosted-验收)。
