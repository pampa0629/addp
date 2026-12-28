# ADDP 栅格计算与成果契约规范

[栅格算子契约](workflow/栅格算子契约.md)定义公开参数和数学语义，[栅格成果验收范围](栅格成果验收范围.md)定义场景证据。本文只维护资源、执行、结果发布和栅格算子共有边界。

## 一、资源与执行模型

公开源使用 ResourceLocator，公开目标使用父目录 locator、目标名和 `create/replace`。Develop 在执行期解析并授权源、目标，派生 `addp.workflow.access-plan/v1`。任务和公开契约不保存凭据、明文连接、GDAL URI 或访问计划。

| 对象 | 稳定边界 |
| --- | --- |
| RasterDataset | 当前 execution 私有源快照，只沿 DAG `$ref` 流转，计算生成新文件，不修改上游。 |
| RasterTiles | 私有源快照和切片网格，不是公开 JSON 数组、whole DataItem 或通用 foreach。 |
| RasterRef | 只投影尺寸、波段、CRS、transform、extent、NoData、overview。 |
| RasterArtifact | 已持久化成果事实，由 Develop 按授权目标构造 locator，不信任 Runtime 路径。 |

`raster_load` 只接受 Meta 已确认身份、layout 和完整 refs 的自包含 TIFF/COG、PNG、JPEG、JP2/J2K、HFA IMG。TIFF 至多带同名 PAM，计划组成缺失即拒绝；VRT 伪装、HFA spill／RRD 和未登记 sidecar 不准入。缺 CRS 可显式补 `source_crs`，空间操作必须有可信 CRS 和 geotransform。

`raster_save` 的 profile 为 `geotiff/cog/png/jpeg`。PNG 支持 Byte／UInt16 灰度、Gray+Alpha、RGB、RGBA，逐块回读像元和 mask；JPEG 只支持 Byte 灰度／RGB，无 alpha，`jpeg_quality` 为 1–100，默认 90。普通图片不携定位、旁件、EXIF/GPS 或金字塔。COG 复用 TIFF 编码，压缩为 DEFLATE/LZW/ZSTD/NONE，块大小为 128–4096 的 16 倍数。

所有执行按最多 512×512 分块，排除 NoData、无效 mask、非有限值及非有限或不大于零的 alpha。合法零和部分透明有效数据照常参与，结果 Float64，不承诺大整数逐位精度。异步 workflow 返回 202，成功和失败均清理工作目录，当前公共协议没有主动取消接口。

## 二、算子契约摘要

以下只列唯一边界，完整参数与数学定义以[栅格算子契约](workflow/栅格算子契约.md)为准。

| 类别 | 算子 | 关键约束 |
| --- | --- | --- |
| 输入／输出 | `raster_load`、`raster_save`、`raster_info`、`validate_cog` | source／target 计划分离；结果发布前校验，失败不覆盖目标。 |
| 网格 | `raster_tile`、`raster_save_tiles`、`raster_align`、`raster_resample`、`raster_reproject` | 保留真实边缘尺寸、旋转和有效性；目标网格参数互斥。 |
| 组合／更新 | `raster_stack`、`raster_mosaic`、`raster_update`、`raster_clip` | 输入顺序和覆盖顺序是契约；无效更新保留基底，inside/outside 不混淆。 |
| 波段／像元 | `raster_select_bands`、`raster_band_math`、`raster_reclassify`、`raster_aggregate`、`raster_histogram` | 表达式受限、区间不重叠、无效值不重归一，Float64／NaN 规则固定。 |
| 栅格转矢量 | `raster_polygonize`、`raster_footprint`、`raster_contour` | 连接性、孔洞、CRS、真实边界和高程单位必须显式，extent 不能代替边界。 |
| 统计 | `raster_statistics`、`raster_focal_statistics`、`raster_zonal_statistics`、`raster_vector_zonal_statistics` | 百分位列表严格递增；权重、百分位、分区来源按专题互斥，空值和分母保留原口径。 |
| 距离／分类 | `raster_proximity`、`raster_nibble`、`raster_boundary_clean`、`raster_thin`、`raster_recommend_band_combination` | 目标值、供体、邻域和 OIF 输入必须显式；无目标、非法分类、平坦区按失败或 NoData 处理。 |
| DEM／水文 | `raster_slope`、`raster_aspect`、`raster_hillshade`、`raster_twi`、`raster_snap_pour_points`、`raster_stream_to_vector_d8` | 高程单位、水平单位、网格方向、米制距离、D8 输入和端点规则固定；旋转网格仅在声明支持的算子开放。 |

除 `raster_to_cog` 外，算子只支持 workflow。波段表达式拒绝属性访问、索引、导入和任意 Python。跨源计算须先显式对齐，任一引用波段无效则结果无效。DEM 需要二维投影和高程单位；等值线限北向无旋转，邻域、边界和空结果按算子契约判定。

## 三、工作流、切片与发布失败

常见组合为 `load → 对齐／重投影／裁剪／波段计算 → save`，拼接使用有序 `raster_mosaic`，批量切片使用 `raster_tile → raster_save_tiles`。内部对象不作为公开调度输入，统计和只读轮廓不虚构持久成果。

切片从左上角按行列递增，无重叠、不重采样、不补像元，保存稳定键 `r<行偏移>_c<列偏移>`。`create` 要求目标子目录为空，`replace` 只替换本次网格同名片。每片独立 ResourceLocator，Meta 不递归搜索 JSON 或整个 prefix。逐片发布无整批事务，已确认片和扫描保留，失败片结果未知，未尝试片为 `not_attempted`，后续节点失败不撤回已确认产物。

## 四、引擎资源策略与磁盘保护

平台管理员配置进程运行上限、等待上限和 GDAL 块缓存，租户只能在平台上限内覆盖运行／等待额度。额度属于实例控制面，不进入任务参数或 capabilities。排队不下载、不建工作目录、不打开 GDAL。策略版本化，缩容不影响已受理工作，超新上限拒绝入队。

距离和蚕食共享同一精确距离核心。每像元逻辑上界 32 字节，各文件系统保留 2 GiB，同进程锁内核对已分配块、空闲空间和未落盘承诺。编码阶段固定 GDAL `CPL_TMPDIR` 为当前工作目录，容量未知报未知而不是宿主路径。失败释放登记、清理私有文件并保留已确认成果，不引入队列、重试或隐式新配置。固定容量和低盘证据见[栅格算子体系后续专题](../plan/栅格算子体系后续专题.md#距离计算的临时磁盘保护验收)。

## 五、验收边界

单算子数学 oracle、持久化物理回读、页面／缓存、Platform CI、Hosted 和产品验收分开记录。`replace` 成功、页面展示、扫描血缘或 Platform 通过都不能代替数学判据、物理回读和真实业务链路。固定场景入口见[栅格成果验收范围](栅格成果验收范围.md)。

## 兼容旧链接
历史章节已归并到现行主题，以下锚点用于旧链接定位。
<a id="61-标准入口"></a><a id="持久化与证据共用判据"></a><a id="62-dem-验收边界"></a><a id="63-分类栅格转面验收边界"></a><a id="64-矢量栅格化验收边界"></a><a id="65-栅格分区统计验收边界"></a><a id="66-栅格邻域统计验收边界"></a><a id="67-矢量分区统计验收边界"></a><a id="68-栅格邻近距离验收边界"></a><a id="69-分类众数滤波验收边界"></a><a id="610-oif-推荐只读验收边界"></a><a id="611-分类栅格蚕食验收边界"></a><a id="612-分类栅格边界清理验收边界"></a><a id="其他-d8-首期与准备证据"></a><a id="shreve-独立持久化验收"></a><a id="d8-河网转矢量线首期验收边界"></a><a id="d8-河网转矢量线独立-hosted-验收"></a><a id="汇水点吸附首期验收边界"></a><a id="d8-增量子汇水区首期"></a><a id="d8-汇流面积扩展"></a><a id="d8-汇流面积独立-hosted-验收"></a><a id="d8-到河网沿流距离首期"></a><a id="d8-到河网沿流距离独立-hosted-验收"></a><a id="d8-到河网相对高程hand首期"></a><a id="d8-到河网相对高程hand独立-hosted-验收"></a><a id="dem-平均曲率首期"></a><a id="dem-剖面曲率扩展"></a><a id="dem-切向曲率"></a><a id="dem-平面曲率首期"></a><a id="dem-三维表面积"></a><a id="dem-两点通视"></a><a id="地形湿度指数-twi"></a><a id="水流功率指数-spi"></a><a id="分类栅格小斑块筛除"></a><a id="addp-栅格计算与成果契约规范"></a><a id="一适用范围"></a><a id="二资源与执行模型"></a><a id="21-公开资源和内部对象"></a><a id="22-生命周期与有效性"></a><a id="三已实现能力"></a><a id="31-通用算子"></a><a id="四工作流使用与批量切片"></a><a id="41-常用组合"></a><a id="42-自动批量切片约定"></a><a id="43-发布失败事实"></a><a id="五引擎资源配置"></a><a id="51-距离计算的临时磁盘保护"></a><a id="六验收入口与有效结论"></a>
