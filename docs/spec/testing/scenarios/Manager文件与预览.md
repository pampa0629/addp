# ADDP Online 场景：Manager 文件与预览

[返回测试与验收总入口](../../addp测试与验收规范.md) · [返回空间成果场景](Manager与空间成果.md)

[T4 通用准入、取证与清理](../T4-Online验收规范.md)

导航：[case 选择](#明确的验收-case) · [公共准备与收尾](#文件读取-case-的公共准备与收尾) · [GRIB2](科学容器只读验收.md#grib2-单文件只读) · [NetCDF](科学容器只读验收.md#netcdf-单文件只读) · [其他格式读取](#surfer-grd-读取) · [模型与完整场景](#部署模型转换与通用清理)。

## manager-internal-artifact-lineage

### 明确的验收 case

省略 `ADDP_ONLINE_MANAGER_CASE` 时用 `full`，空值或未知值在部署前拒绝。下表对应 workflow `manager_case`、gate 与业务分发器。[文件读取公共要求](#文件读取-case-的公共准备与收尾) · [full 身份与部署](#部署模型转换与通用清理)

| case | 核对范围 |
| --- | --- |
| `full` | 模型、授权、点云、文档及[固定断言](#表格json-与八模型固定断言)。 |
| `native-raster-media` | [IMG／JPEG2000](#img-原生扫描与-cog-快显)、[Surfer GRD](#surfer-grd-读取)、[TIFF 无定位小图](#tiff-无定位小图的-cog-布局回归)。 |
| `nfs-tiff-metadata-grant` | [单份 TIFF 元数据签发和撤销](#nfs-tiff-元数据授权)。 |
| `native-table-orc` | [ORC](#orc-单文件表格-hosted)的嵌套只读和平坦字段批量传输。 |
| `native-table-avro` | [Avro](#avro-单文件表格读取)三种 codec、分页和仅平面批量写 Parquet。 |
| `native-table-feather` | [Feather V2](#feather-v2-基础标量独立-hosted)六源分页、Parquet 与原件。 |
| `delimited-read-settings` | [CSV／TSV GB18030](#csvtsv-gb18030-独立读取设置-case)编码、表头和分页，无派生产物。 |
| `native-netcdf` | [NetCDF](科学容器只读验收.md#netcdf-单文件只读)变量和切片。 |
| `native-grib` | [GRIB2](科学容器只读验收.md#grib2-单文件只读)逐消息数值与切片，[GRIB1](科学容器只读验收.md#grib1-扩展验收限定正式-hosted通过)、[5.3 二阶差分](科学容器只读验收.md#grib2-模板53二阶空间差分扩展限定正式-hosted通过)、[ECMWF CCSDS](科学容器只读验收.md#ecmwf-grib2-ccsds-扩展限定正式-hosted-已通过)、[IFS 累计降水](科学容器只读验收.md#ecmwf-ifs-累计降水扩展限定正式-hosted-已通过)、[IFS 0h 基线](科学容器只读验收.md#ecmwf-ifs-0h-累计降水基线限定正式-hosted-已通过)按各自 profile 认定。 |
| `native-envi` | [ENVI 双文件 COG](#envi-双文件-cog限定-hosted-已验收)的精确组成、节点授权、COG／缓存及恢复。 |
| `kml-export` | [KML 导出](#kml-实际页面导出)的 PostGIS 源、页面按钮及 XML 回读。 |
| `filegdb-export` | [PostGIS→FileGDB](#filegdb-实际页面导出)的 ZIP 回读、跨账号与排队撤权。 |
| `filegdb-mysql-export` | [MySQL→FileGDB](#mysql-filegdb-实际页面导出)的独占 MySQL 源、页面及撤权。 |
| `filegdb-authorization` | [NFS FileGDB 整容器授权](授权与共享.md#nfs-filegdb-整容器授权2026-10-29-接入范围)的子表／ZIP 读取、到期和故障恢复。 |
| `nfs-upload-initial` | [NFS 上传新项授权](授权与共享.md#nfs-上传新项初始授权)。独有可写目录，核新建、覆盖、重放和部分失败，无追加。 |
| `minio-node-rescan` | 独占 Business MinIO 两个 prefix 及同桶对照。删首项／basic→删末项／deep→恢复首项／basic。逐阶段核物理对象、Meta Worker 回执、User 树、Manager 搜索与 Meilisearch 精确指纹集；保留／恢复项守原 ID／指纹，已删详情 404。撤当轮节点 Grant 并核清理。 |

例如 `ADDP_ONLINE_MANAGER_CASE=native-raster-media make test-online ONLINE_SUITE=manager-internal-artifact-lineage`。人工 Hosted 指定 `suite`、`manager_case`、`manager_source_commit`。此输入限本 suite 和现行 workflow。完整 40 位小写 SHA 须等于检出 HEAD，且为 dispatch 提交或其祖先，才备工具及部署。应用、Runtime、夹具、断言同源，分别记录产品与 dispatch SHA。

Job、Artifact 与 `manager-case.json` 记录 case。独立通过与 full 分列，full 模型源授权正向受阻记失败。分发、版本拒绝、退出及归档沿 `make test-manager-online-runner` 和既有 CI 登记。

### NFS TIFF 元数据授权

只读 NFS 单份 TIFF。源管理员加两项扫描权限精确深扫，普通 User 仅有 `meta.catalog.read`。同 User／Catalog 路径核签前 404、`metadata_read` 生效后 200、撤后 404，并核 `file_composition`、Grant 指纹／边界、公开投影及撤销回执。

`nfs-tiff-metadata-grant.json` 记扫描、身份、签撤及耗时。失败按预登记编号撤权，记待回收项，退出另核应用、NFS export 和 Infra。固定源码 Hosted 与 `make test-manager-online-runner` 分列，晕渲、持久化和血缘另验。

### 文件读取 case 的公共准备与收尾

本节供文件读取 case 复用，full、导出、上传和独立持久化按各自断言。[组件及 full 身份](#部署模型转换与通用清理) · [隔离与外层退出](../T4-Online验收规范.md)

| 共同要求 | 验收方式 |
| --- | --- |
| 身份与投影 | 初始化、办理与消费按 case 分工，浏览器仅用消费凭据。`metadata_read` 限目录事实。Meta 核身份／格式／布局／声明 CRS；Manager 内容须独立授权并与 oracle 对照。两类投影分存，未知 CRS 保持未知，拒绝后维持原权限。 |
| 页面与原件 | 核实际 API／按钮；交付 case 逐源比完整字节、大小及 SHA-256，拒绝 case 核状态及无附件、无按钮。诊断区分 DOM／API 精确值与截图可见性。源变化仅按专项步骤恢复。 |
| 清理 | 核授权撤销或到期后失效、当轮定义与成果删除、精确物理缺失及外层 Infra 退出。源在删除前核字节／Meta 保真；任务删除、历史与物理结果分证。未终结或归属不明记待查。分存首败和清理失败，任一均判失败。 |
| 证据 | Native、T1–T3、CI、Hosted 按每轮实际范围记录，报告、异常和下载材料脱敏。SKP 精确组成尚未准入。[固定版本、失败及未覆盖项](../evidence/资源读取与预览历史证据.md) |

| case | 独有准备与边界 |
| --- | --- |
| NetCDF／GRIB | [六项消费权限](科学容器只读验收.md#netcdf-来源与权限)，精确元数据授权数量按各轮。切片零任务／持久缓存，精确内容源授权及 GRIB 气温地图另验。[GRIB1 初始化及 NFS 原件拒绝](科学容器只读验收.md#grib1-扩展验收限定正式-hosted通过) |
| ORC／Avro／Feather | 共用[十一项消费权限](#orc-入口与权限)。Avro／Feather 由十三权限初始化员有界扫描后签精确元数据授权，MinIO 核 API／按钮，NFS 核 403 JSON、无附件／按钮。ORC 双存储核原件。Transfer 限已声明矩阵，Parquet 由独立 PyArrow 核类型、nullable、精度／scale 与原值。 |
| GB18030 | 消费十／准备十三项，初始化 basic 后签精确 Grant，零派生。Transfer 单独验收。 |
| 栅格媒体 | 消费十项。初始化只签、撤本轮 MinIO `raster` 前缀直属非递归 read。GRD 零产物，TIFF 按单文件、授权及组成分验。 |
| ENVI | 消费十／准备十三项。NFS 首扫及变更重扫归初始化，MinIO 归消费者；节点与精确组成分阶段。 |

**栅格媒体。** `manager-native-raster-media.json` 用 `addp.manager-native-raster-media/v2`，核身份、case、`source_formats=[img,jpeg2000,grd,tiff]` 与四子报告，任一失败即失败。页面用 `addp.manager-raster-media-browser/v4`，`online-report.json` 归分发器。只启基础服务、GeoPython／GDAL、物理校验器、Console、Infra、Business MinIO／NFS、临时 registry。沿原夹具及 NFS 读取方式，核失败收尾和 full 组件保持。

公共 `make test-manager-online-runner`／`make test-online-runner` 核分发、报告和失败退出，`make test-geopython-workflow` 发现原生媒体夹具。各 Owner 沿已登记门禁。

**导出。** 共用真实 Console、独立回读、源内容与结构不变的判据；正式会话退出和外层隔离清理各自取证。会话 DELETE／缓存需专门证据。

### GRIB2 单文件只读

[GRIB2 科学容器场景](科学容器只读验收.md#grib2-单文件只读)维护正文与固定证据。

- <a id="grib2-授权与来源"></a>[GRIB2 授权与来源](科学容器只读验收.md#grib2-授权与来源)
- <a id="grib2-逐消息数值"></a>[GRIB2 逐消息数值](科学容器只读验收.md#grib2-逐消息数值)
- <a id="grib2-页面切片与原件"></a>[GRIB2 页面切片与原件](科学容器只读验收.md#grib2-页面切片与原件)
- <a id="grib2-清理与未覆盖项"></a>[GRIB2 清理与未覆盖项](科学容器只读验收.md#grib2-清理与未覆盖项)
- <a id="grib2-验证与历史证据"></a>[GRIB2 验证与历史证据](科学容器只读验收.md#grib2-验证与历史证据)
- <a id="grib1-扩展验收待正式执行"></a><a id="grib1-扩展验收限定正式-hosted通过"></a>[GRIB1 扩展验收（限定正式 Hosted通过）](科学容器只读验收.md#grib1-扩展验收限定正式-hosted通过)

### NetCDF 单文件只读

[NetCDF 科学容器场景](科学容器只读验收.md#netcdf-单文件只读)维护正文与固定证据。

- <a id="netcdf-来源与权限"></a>[NetCDF 来源与权限](科学容器只读验收.md#netcdf-来源与权限)
- <a id="netcdf-变量与切片"></a>[NetCDF 变量与切片](科学容器只读验收.md#netcdf-变量与切片)
- <a id="netcdf-页面与原件"></a>[NetCDF 页面与原件](科学容器只读验收.md#netcdf-页面与原件)
- <a id="netcdf-清理与未覆盖项"></a>[NetCDF 清理与未覆盖项](科学容器只读验收.md#netcdf-清理与未覆盖项)
- <a id="netcdf-验证与历史证据"></a>[NetCDF 验证与历史证据](科学容器只读验收.md#netcdf-验证与历史证据)

### Surfer GRD 读取

阅读导航：[格式准入](#grd-格式准入) · [四份样例](#grd-四份样例) · [页面与原件](#grd-页面与原件) · [清理与能力边界](#grd-清理与能力边界) · [分版本证据](#grd-分版本证据)。

#### GRD 格式准入

`DSRB`／`DSBB`／`DSAA` 签名、≤64 MiB 主文件、完整头／网格、NoData／mask、版本、词法及旁文件拒绝沿[媒体与地图](../../builtin-formats/媒体与地图数据集.md)的[GRD 契约](../../builtin-formats/媒体与地图数据集.md#grd--surfer-数值网格)。

Native 按块核 Binary／ASCII 数值与原生 mask 等价，覆盖 LF、全缺失、跨块 token、无末尾换行及畸形／多余／截断／下溢拒绝，源字节保持。差异即拒绝。

#### GRD 四份样例

沿公共十项权限，四份均5×3、14有效节点＋1 NoData，无CRS：

| 样例 | 类型与独有断言 |
| --- | --- |
| Surfer7 v1 | `DSRB/GS7BG/Float64`，经纬度外观仍无CRS，核版本1。 |
| Surfer7 v2 | `DSRB/GS7BG/Float64`，投影外观仍无CRS；大于BlankValue仍为有效值，核版本2。 |
| `grd-surfer6.grd` | `DSBB/GSBG/Float32`、116字节，小数／大整数与固定精确NoData；`profile=surfer6_binary`，无版本字段。 |
| `grd-surfer6-ascii.grd` | `DSAA/GSAG/Float64`，五行头、CRLF、tab／空格、跨行列表、高精度及`2^53−1`、精确NoData；`profile=surfer6_ascii`，无版本字段。 |

独立 oracle 核 15 个 Float32／64 原值、NoData／mask、行序、节点原点／间距／形状／范围及半像元网格。Manager 核驱动、波段、网格与版本。

#### GRD 页面与原件

Console iframe 逐源核属性及预览，禁地图、破图与 COG 入口。ASCII 头及精确文本由原件／oracle 核，fallback／下载截图只证交互。

等待当前 locator 的 `GET /api/v1/manager/preview`，核同 User Bearer。页面 v4 每源须 `source_preview_verified=true`，v2 缺此项。存 `manager-grd.json`、`manager-grd-browser.json`、四原件、Meta 与截图。

#### GRD 清理与能力边界

清精确源，GRD 零任务／成果／缓存／快显，原 IMG／JPEG2000 四 COG 另验。其他 GRD 变体、任意 ASCII 编码、写出、旁文件、NFS／FTP 和容量未验。

#### GRD 分版本证据

| 固定来源／实际Job | 结论及缺口（完整记录见链接） |
| --- | --- |
| `69623c8847c97fae0bb92d6b42fef281702fbd46`／`121439055657` | [首败](../evidence/资源读取与预览历史证据.md#surfer-7-grd-读取首轮--hosted-失败留证)：等不存在的 capability 超时。数值／API 原件已核，属性／按钮／浏览器后 Meta 未验。 |
| `7d8d738c1839c267c4259e2bd713d083110266e1`／`121493786622` | [复验](../evidence/资源读取与预览历史证据.md#surfer-7-grd-读取复验--普通-user-hosted-t4)仅两份Surfer7及原媒体，不含6／NFS／FTP。 |
| `48aae0a4dbf79131edffd143bedb3407d20bfd18`／`121589927858` | [Binary 三份](../evidence/资源读取与预览历史证据.md#surfer-6-binary-扩展及三份-grd-读取--普通-user-hosted-t4)，首个 Native Job 取消与同 SHA 后续结果分列。 |
| `ff9e2fb512507d5e4ff1a4b1983be38c142dadfe`／`121910269484` | [ASCII 四份](../evidence/资源读取与预览历史证据.md#surfer-6-ascii-扩展及四份-grd-读取--普通-user-hosted-t4)及原媒体。PROJ 失败、重复 subset 停止、父 Platform 取消见证据。 |

### KML 实际页面导出

`kml-export` 以产品镜像和源只读角色访问隔离 PostGIS 合成表，走标准 Manager→Transfer 会话及 Infra 暂存。消费八项 `manager.data_item.read`、`manager.derived_artifact.create`、`manager.derived_artifact.read`、`meta.catalog.read`、`meta.scan_task.execute`、`meta.scan_task.read`、`monitor.execution.read`、`transfer.task.read`。末项是 Monitor 读取 Transfer Owner `sync` 的预检条件。初始化四权限仅经 System 签该表 read，helper 核拒绝→签发→允许，读 `request_id/item_fingerprint/boundary_hash`，不依赖 `id`。Build ID／Ready 含 Transfer。

EPSG:4326／3857 源含七类非空二维几何、内洞／null、int32／bool／double、中文 XML 特殊字符、空串／null。真实 iframe 经共享弹窗选 KML、改名、生成会话并下载。XML oracle 核 Placemark、几何、坐标、Folder、Schema／标量／空值，3857 回 WGS84。留文件名、SHA、截图及同 User 无任务定义的执行归属，LIBKML 跨版本归 Native。

Runner、System Go、共享前端与 Platform 各验路由、身份、实页、oracle 拒绝和失败清理。Hosted 另验，限所列类型；bigint／decimal／时序／嵌套、Z/M、样式、KMZ、其他目标未覆盖。

### Avro 单文件表格读取

阅读导航：[来源与权限](#avro-来源与权限) · [三种 codec](#avro-三种-codec) · [分页与批量传输](#avro-分页与批量传输) · [清理与未覆盖项](#avro-清理与未覆盖项) · [验证与历史证据](#avro-验证与历史证据)。

#### Avro 来源与权限

`native-table-avro` 沿[公共准备](#文件读取-case-的公共准备与收尾)，用 NFS／MinIO、Transfer、GeoPython。平面、嵌套、Enum、Map、普通 fixed 各六源（双存储×三 codec），合计三十源／任务／精确 Grant。六平面写 Parquet，余二十四次拒绝。普通 fixed 扩展保原二十四源字节及断言。[Owner Runner](../../../../scripts/test/manager-avro-online.py)

#### Avro 三种 codec

三种 codec `null/deflate/snappy` 用独立编码与 oracle。

| 来源 | 独有断言 |
| --- | --- |
| 平面 | 每源2503行、多OCF块，标量／nullable、date、bytes／fixed decimal(38,6)：0001／9999、闰日／纪元前、正负大值／尾零／NULL／符号扩展。十三字段含ms/us/ns UTC：零／负计数、ms/us年界、超JS安全整数、ns int64两端及NULL；long独立编码不过浮点／时间对象。 |
| 嵌套 | 每源2503行，根五字段id／detail／items／grid／fixed_values；可空record、record数组、多维数组及具名fixed decimal数组。核NULL对象／全NULL对象、NULL／空数组／NULL元素、大整数／Decimal／日期／三单位UTC／binary及OCF单／多／负块；原平面三文件哈希保持。 |
| Enum | 顶层／嵌套／数组完整枚举名、有序候选、具名引用、null及精确值。 |
| 普通fixed | 完整具名类型、精确1／4／16／32字节、此前声明引用、同宽异名、NULL／全零／首尾零／高位字节；record／array／map内逐值Base64还原，实际第二页和声明／结构详情。 |
| Map | 动态键原文、完整`map_value`树、大整数／小数／UTC纳秒／枚举、NULL／空映射／缺键；真实第二页、结构详情／声明JSON。 |

#### Avro 分页与批量传输

- **结构与实页。** Meta 核完整嵌套树、独立原生 schema、date／decimal、UTC ms／us／ns、timezone=UTC、native_type=long，公开投影无需 format_info。API 核首页／第二页／末页、真总数、全值和缺失。实页核 UTC ISO 3／6／9 位及 Z、嵌套三页和四类 JSON 单元格、Enum／Map／普通 fixed 声明。
- **六平面 Parquet。** 跨批按字段名核公共断言及 scale、binary／NULL；int64 核原 UTC 计数，物理 INT64／TIMESTAMP 核单位与 isAdjustedToUTC=true。禁先转 datetime 或把最小 ns 变 NaT。
- **二十四次拒绝。** 绑定 execution UUID／Tenant，公开读写 0，`error_details.category=execution_failed`。Worker 留存日志核单次 preview-only、闭集原因／位置／行 hash。物理空间只容六 Parquet 和 marker，零副作用须据物理检查判定，禁止读取旧 error_msg 或公开原始错误。

#### Avro 清理与未覆盖项

核三十源／任务／Grant 与六 Parquet、marker 的退出。嵌套／Enum／Map／普通 fixed 批量、其他逻辑类型（含 local-timestamp／time）、whole、写出、其他生产者／压缩及容量未验。

#### Avro 验证与历史证据

现行浏览器 v7。v2 日期小数、v3 UTC、v4 嵌套按固定轮，分别核原件、Transfer 允许／拒绝、Parquet 与清理。截图裁切、视口外声明、动画帧仅作辅助。

| 固定源码／作业 | 分版本结论与首败 |
| --- | --- |
| `40b1468c5576c3660e1d49c8018f8356f5a959c3`／Job128604699236 | [列序 oracle 首败](../evidence/资源读取与预览历史证据.md#avro-单文件标量读取--hosted-验收)，未进页面、未归档 Parquet。 |
| `e706899b69309fa9a7364e4c0f6118b9f5d153dd`／Job128610273652 | [六源三 codec](../evidence/资源读取与预览历史证据.md#限定正式复验通过)，15018 行；ID 截图裁切、相关门禁失败另认。 |
| `7af201a28f237a0ef88aa27a8129e54042ff5d8f`，dispatch `1082c0ed0cd2359be69841085cf5dbf02a20467e`；43584189240／132415063748／attempt1 | [UTC v3](../evidence/资源读取与预览历史证据.md#utc-时间戳限定正式-hosted-通过)，六源十三字段／15018 行原计数、NULL 与 UTC 注解；前两败和长值截图裁切见证据。 |
| `c63888fba953df5545a06b11c7641284c2bbe792`，[43668574041／132673333161](https://github.com/pampa0629/addp/actions/runs/43668574041/job/132673333161) | [Enum 十八源](../evidence/资源读取与预览历史证据.md#avro-enum-正式-hosted-复验2026-11-15)，首败、视口外声明和过渡帧见证据。 |
| `9cf429c4a9a0ffc84f06e5971bed254c7e935faa`，[43677124474／132699620936](https://github.com/pampa0629/addp/actions/runs/43677124474/job/132699620936) | [Map 二十四源](../evidence/资源读取与预览历史证据.md#avro-map-限定正式-hosted2026-11-15)，实页／键树、十八拒绝。 |
| `57d7fa52a5dd122e167d8e8ae4a7df9716f9bdae`，[43885241459／133361505614](https://github.com/pampa0629/addp/actions/runs/43885241459/job/133361505614) | [普通 fixed 三十源](../evidence/资源读取与预览历史证据.md#avro-普通-fixed-限定正式-hosted2026-11-16)，90 页 1290 行、具名／精确字节、二十四拒绝。 |

### ORC 单文件表格 Hosted

[入口与权限](#orc-入口与权限) · [平坦字段与批量传输](#orc-平坦字段与批量传输) · [嵌套对象与数组只读](#orc-嵌套对象与数组只读) · [源变化](#orc-源变化与读取限制) · [清理](#orc-清理与报告) · [历史证据](#orc-分层验证与历史证据) · [格式契约](../../builtin-formats/列式文件与数据容器.md#orc-单文件只读) · [公共准备与退出](#文件读取-case-的公共准备与收尾)

#### ORC 入口与权限

`native-table-orc` 用 `ADDP_ONLINE_MANAGER_CASE=native-table-orc make test-online ONLINE_SUITE=manager-internal-artifact-lineage`。Hosted 只启隔离 NFSv3／Business MinIO、GeoPython 产品镜像、六 Backend 及 Console。

一次性普通 User 精确十一权限为 `manager.content.read`、`manager.data_item.read`、`meta.catalog.read`、`meta.scan_task.execute`、`meta.scan_task.read`、`monitor.execution.read`、`transfer.task.create`、`transfer.task.read`、`transfer.task.execute`、`transfer.task.delete`、`system.execution_authorization.create`。管理员、个人与生产身份均不参与，产品声明保持。以明确 locator 和 source-only plan 绑定，禁枚举兄弟源。

#### ORC 平坦字段与批量传输

双存储各一份同字节源、每源 2503 行，含超 JS 安全整数、decimal(38,9)、NULL／空值／binary。核深扫、原生类型／footer 行数／源版本、三页及真实下一页。两次 Transfer 各按 1000 行写 Parquet，按共用规则全量回读，另核缺失 mask。

#### ORC 嵌套对象与数组只读

双存储各加 43 行 struct/list，只读核完整 Meta 树、三页全值、NULL／空集合、真实下一页及对象／数组详情。四分页、两详情截图。原件按双存储规则，Transfer 仍仅用平坦源。

#### ORC 源变化与读取限制

Runtime `ORC_SOURCE_CHANGED` 映射 Manager `409/preview_source_refresh_required` 及现行 i18n，禁止解析本地化异常。Native decoder／Common reader 拒 Map／Union，`OpenTableReader` 在读行前拒嵌套（含标量投影）。`validation=footer` 仅证 footer；扩展 Hosted 按新源码／产物认定。

#### ORC 清理与报告

清理核本人任务及精确物理产物；源／Meta 按公共保真核验。`manager-orc.json`、`manager-orc-browser.json`、四原件／Meta／截图绑定 `online-report.json` 与源码。

#### ORC 分层验证与历史证据

GeoPython、六 Go owner、Manager／Online runner 各按既有 CI 登记验证。

| 固定源码／实际Job | 结论与限制 |
| --- | --- |
| `c16d563fc2e177521f3924b36b56c9bfc8cce18d`／122074622494 | [平坦读取与搬运](../evidence/资源读取与预览历史证据.md#orc-单文件只读分页与批量读取--nfsminio-普通-user-hosted-t4)，两源／两 Parquet，前三轮失败、预检漏 Transfer 和本地／Linux T2 差异见证据。 |
| `f947636548da8055f7f9cd68c797e6979a1514cd`／122242512428 | [嵌套只读](../evidence/资源读取与预览历史证据.md#orc-对象与数组只读预览--nfsminio-普通-user-hosted-t4)，首败页面 size 未初始化，准备复验取消，详情值据 DOM。 |

源变化、坏输入、预算限 Native；嵌套 reader 拒绝（含标量投影）归 Common T1。Hosted 未验故障注入、嵌套搬运、Map／Union、加密／ACID／whole、ORC 写出／上传界面、任意源目标及容量。

### Feather V2 基础标量独立 Hosted

[身份与基础标量](#feather-身份与基础标量) · [时间](#feather-时间字段) · [日期与小数](#feather-日期与定点小数) · [清理与边界](#feather-清理与未覆盖项) · [分版本](#feather-分版本证据) · [格式契约](../../builtin-formats/列式文件与数据容器.md#feather-v2-单文件只读)。各扩展共用 `native-table-feather`。

#### Feather 身份与基础标量

沿[公共准备与身份差异](#文件读取-case-的公共准备与收尾)，初始化有界 deep 后签单文件 metadata Grant。双存储×无压缩／LZ4／ZSTD，每源 2503 行、多 Arrow batch，核四种有符号整数、bool、float32/64、Unicode、binary、nullable／空值。Manager 核 profile、真总数、源版本、API 页 1／2／126 及真实下一页。

Owner／browser v2 留三份 MinIO 原件与三份 NFS 拒绝。六 Parquet 共 15018 行按公共判据回读。

#### Feather 时间字段

同六源／权限。Meta 核单位／源时区／可空性，Manager 核完整 ISO，Parquet 核逻辑类型／原整数／NULL。含秒时刻、日末纳秒、本地时间戳、纪元前／最小纳秒、纽约夏令时回拨双瞬间及固定偏移。秒→毫秒溢出限确定性验证。

#### Feather 日期与定点小数

同六源，Meta／Manager 核原生日期和 Decimal128/256 精度／scale／nullable。API／实翻页比纪元前、闰日、null、尾零，Parquet 逐行核 DATE／DECIMAL 逻辑类型及精确值。

#### Feather 清理与未覆盖项

沿[公共收尾](#文件读取-case-的公共准备与收尾)，另核六任务 404、六源／六结果／marker 删除。无派生缓存或新内容源授权准入。源变化／类型／预算拒绝归确定性或 Native，跨模块权限与容量未验。Feather V1／IPC stream／unsigned／嵌套／dictionary／duration／写出未支持。

#### Feather 分版本证据

- [基础标量](../evidence/资源读取与预览历史证据.md#feather-v2-基础标量只读--独立-hosted-t4)，保正负零 oracle 首败及 Transfer 预检修复。旧版双存储下载与现行 NFS 拒绝分列。
- [日期／定点小数](../evidence/资源读取与预览历史证据.md#feather-v2-日期和定点小数)：只证当轮DATE／DECIMAL，保相关CI失败，不追认时间戳转存。
- [时刻／时间戳](../evidence/资源读取与预览历史证据.md#feather-v2-时刻与时间戳--正式-hosted)，首轮 NFS 403 后退出，页面／物理 Parquet 仅见正式复验。

### CSV/TSV GB18030 独立读取设置 case

阅读导航：[身份与来源准备](#gb18030-身份与来源准备) · [结构与内容投影](#gb18030-结构与内容投影) · [页面读取与原件](#gb18030-页面读取与原件) · [清理与能力边界](#gb18030-清理与能力边界) · [分层验证与历史证据](#gb18030-分层验证与历史证据)。

`delimited-read-settings` 用 NFS／MinIO、Common Go reader，物理 worker 只备、核、删源。[公共准备](#文件读取-case-的公共准备与收尾) · [表格与矢量交换](../../builtin-formats/表格与矢量交换.md)

#### GB18030 身份与来源准备

沿消费十／准备十三权限，准备者含 `meta.scan_task.execute/read`，basic 后签精确单文件 Grant。双存储各一 CSV／TSV，每源 25 行，含四字节字段名／数据及引号内 CRLF。

#### GB18030 结构与内容投影

按公共投影边界，受保护的 Manager `data.item_meta` 核编码、表头、精确行数、源 hash 及无源字节索引。

#### GB18030 页面读取与原件

实页提交 `encoding=gb18030`，核有头 25 行（20＋5）、无头 26 行（20＋6）及首记录保留，刷新／重开／恢复表头。两个存储均核原件。

#### GB18030 清理与能力边界

沿[公共收尾](#文件读取-case-的公共准备与收尾)核撤权隐藏及四源删除；零派生，Transfer 批量 T4 另验。

#### GB18030 分层验证与历史证据

Runner、System Go T1 及现行登记按层级验收。

| 范围 | 结论与限制 |
| --- | --- |
| [本地／Linux补证](../evidence/资源读取与预览历史证据.md#csv--tsv-的-gb18030-显式读取--本地门禁) | T1／T2／受控T3不代Hosted，旧GBK不追认本case。 |
| [失败与修正](../evidence/资源读取与预览历史证据.md#gb18030-独立-hosted-的失败记录与-meta-完整名修正) | 前三轮Tenant ID类型／误用公开投影／重复全名，第四轮会话轮换旧API凭据401保留，修复／清理不改通过。 |
| [第五轮正式结果](../evidence/资源读取与预览历史证据.md#gb18030-独立正式-hosted-通过与产物复核) | `b362628e725fc8e2fd95264b7bc06b941ea541c4`／Job128749505328：四源设置／分页／原件／全清理，字库缺字／截图浮层／本地失败保留。 |

编码写出、国家标准版本全符合和更多样本未验。

### FileGDB 实际页面导出

`filegdb-export` 用隔离 PostGIS 和 GeoPython 产品镜像。两种 FileGDB 均核同 User 签 read 前经 Gateway 提交 403、零会话／execution UUID／下载入口；获权后各几何一单图层 ZIP、Monitor 归属、hash、截图以及同 Tenant 有读取权的旁观者仍被拒。OpenFileGDB oracle 核 CRS、XY、多部件、内环、标量与 null，线序固定，面允环起点／方向变化。PostGIS 输出 3857 点、4326 MultiLineString／MultiPolygon，NFS FileGDB 读取另验。

两套均验执行前撤权。仅当轮 Linux Hosted 以 pidfd 暂停归属已证的唯一 Transfer bounded Worker。提交 202 后须 pending／attempt=0／未开始，撤 Grant 后仍未领取。恢复同进程后 attempt=1 在来源授权 preparation 失败，公开计数不报内容 IO，会话 failed、无 download_url，文件 409、再提交 403、源不变。异常亦复原，确定性核暂停／恢复／异常。开发进程、配置和权限沿原边界，失败页／物理零读／缓存另验。

两套 Owner v5 绑定 browser v3，核 `execution_revocation`、各表无 Grant 拒绝、三页面与清理。旧 v3 缺撤权证据。运行中撤权／到期、其他引擎、ZM／多层／复杂字段及容量未验。

### MySQL FileGDB 实际页面导出

`filegdb-mysql-export` 沿上节授权、页面及 OpenFileGDB oracle。独立 MySQL 用 T2 固定镜像、随机 loopback、tmpfs 和三表只读账号。准备 13／消费 6／同 Tenant 旁观 1 项权限。

三 InnoDB 普通表各三行，分别点 3857、复线与含内环复面 4326，含中文、空串、null、布尔、小数、空几何。保 server→database→table 身份与数据库轴序／CRS，guarded reader 拒绝视图／自定义 SQL。独立核注册、快照、执行和清理。

报告绑定 case／source_engine_type，v4 缺 MySQL。`business/scripts/online-manager-mysql-fixture.sh` 启停／快照核 case 和容器归属，另核 Registry、GeoPython／部署清理、进程工具与登记。

### TIFF 无定位小图的 COG 布局回归

导读：[MinIO 小图](#tiff-minio-无定位小图) · [NFS 自然到期](#tiff-nfs-渲染与自然到期) · [MSK 组成](#tiff-msk-组成扩展) · [清理与边界](#tiff-清理与共同边界) · [证据](#tiff-分版本证据)。

沿栅格媒体公共身份、预算及报告，保留 IMG／JPEG2000、四 GRD 和原四 COG 回归。[TIFF 布局提示](../../builtin-formats/媒体与地图数据集.md#tiff-云优化布局提示)

#### TIFF MinIO 无定位小图

240×120 Classic TIFF COG，Float64／NaN、512 瓦片、DEFLATE，无 CRS／网格／overview。仅留非定位可选转换按钮，禁用个人成果或提交生成。

- **物理。** 独立公式核 28,800 值、35 NaN、完整 mask／布局；GDAL 验证零错误／警告。核源大小／SHA，拒改源后重签 hash 回执。
- **刷新。** 同 User 经 Gateway 精确刷新，核 Meta 结构、扫描时间和独占源 execution。`full_name`／指纹／item ID、其余 attributes 与字节保持，`storage.last_modified_at` 比实际时刻。Manager 另核 `tiff/cog/true/heuristic`、尺寸、tiled、无 overview／spatial。
- **页面。** 单页 Range 206，核全 Float64 灰阶、透明 NoData、无地图及同一 single 原件。重开零生成／业务失败／警告。除显式刷新外源与 Meta 保持。

#### TIFF NFS 渲染与自然到期

`nfs_tiff_authorization` 用同 SHA 只读副本。初始化另加 `meta.scan_task.execute`／`meta.scan_task.read`，单目录深扫后短签并撤精确 metadata Grant，取得 DataItem ID。消费十权限。

| 阶段 | 独有断言 |
| --- | --- |
| 签撤与 capability | 仅 metadata 时 Meta／preview 200、Range 403，白名单排除内容／统计／产物。加精确 read 后完整 preview／Range 206，撤 read 回白名单，全撤后 Meta／preview 404、Range 403。五阶段核 capability／no-store；无范围保持 unavailable，异常只清本轮精确命令。 |
| 90 秒自然到期 | Range 403→206→403，有效时核 Content-Range、字节与实页灰阶／透明像元；到期后 Meta／preview 404，历史只记到期。 |
| 四阶段实页 | 仅元数据、撤 read、全撤、到期均验中英文首次打开与重开。前两者 single／metadata_only，无影像／下载／统计／快显；后两者祖先链 404、持久不可访问，无 Axios 英文弹窗、空态或旧内容。有效 read 另核 240×120 全像元，重开与原页自动撤权分证。 |
| 隐藏引擎与报告 | `addp.manager-tiff-permission-browser/v1` 每阶段四次，存语言、路径、User、请求状态、DOM／PNG。只允许当次祖先链 GET 404 和限定诊断。全撤／到期后引擎隐藏，以正式 locator 及 Meta 事实提示。组件回归保其他引擎存在／列表为空／引擎仍见但祖先或预览 404 三种。原权限、服务及预算保持。 |

#### TIFF MSK 组成扩展

MSK／四成员以正式指纹与完整 System boundary hash 绑定，精确扫描成功后授整项 read。逐成员核 403→完整 Range 206（大小／Content-Range／SHA）→源在场时撤权 403。跨 DataItem 借 sidecar 返回 400，逐成员核完整组成与身份。

| 专项 | 独有组成、扫描与物理断言 |
| --- | --- |
| `nfs_tiff_msk` | 两份字节相同的有定位TIFF，一份带真实`.tif.msk`。独立公式核全部65,536 Int32、NoData／CRS／仿射；无mask仅1无效，有mask257无效。single与multi分离，主image required=true、mask=false。`scan_progress.files_discovered=3`／`directories_discovered=1`，两个total_known=true，`items_planned/items_completed/items_succeeded=2`、`items_failed=0`、`phase=finalizing`，`metadata.items_scanned=2`；原初始化User／成功终态写入`nfs_tiff_msk.scan`，缺计数／额外项／未完成均签发前拒绝。生成额外一COG，核完整数值／mask／空间／布局及删除后对象缺失。 |
| `nfs_tiff_sidecars` | 一TIFF＋同basename HDR／TFW＋完整主名追加PAM，另有相同主字节single对照，不用个人SRTM。主TIFF无定位，TFW给固定网格、PAM给EPSG:4326、HDR给完整可选成员；主image必需，header／world_file／auxiliary_metadata显式可选，single仍无定位。扫描恰5物理文件／1目录／2逻辑项全成功，System事实与Meta完整对应；五成员逐项Range。额外一COG核65,536 Int32、1 NoData、完整mask／TFW网格／PAM CRS／布局；TFW／PAM缺失或变化不能因主图可读而通过，HDR核组成／组件版本／原字节。 |

#### TIFF 组成的浏览器画布断言

有效授权且成果在场时，Console 用独立公式核 EPSG:4326→Web Mercator、OpenLayers 投影／范围、WebGL postrender RGBA。有效区可见、范围外透明，MSK 16×16 中心透明且邻近可见，四成员同位可见。重开同成果须真实 Range 206、零生成／失败／警告。

`addp.manager-tiff-composition-browser/v1` 绑定 run／profile／身份／源 locator／item／成果 ID／URL，缺项或错误即失败并收权。本地反例拒不透明 mask、移出地图预期范围及错误网格／mask 报告。

#### TIFF 清理与共同边界

沿[公共收尾](#文件读取-case-的公共准备与收尾)分存授权、Range、像元及生成证据。MSK／四成员各增一 COG，小图零生成。原四 COG 另验缓存、删除与模式恢复。

固定证据按单文件、MSK、四成员认定。BigTIFF、其他布局、容量、Float64 地图及专业影像生产未验。

#### TIFF 分版本证据

| 范围 | 最小证据与未覆盖项 |
| --- | --- |
| MinIO 小图 | [限定 Hosted 与布局修复](../evidence/资源读取与预览历史证据.md#tiff-cog-布局误判--有界格式与未知状态修复)，正例与 overview 反例分列。 |
| 刷新／NFS单文件 | [页面、Range与自然到期](../evidence/资源读取与预览历史证据.md#nfs-tiff-渲染授权自然到期与清理--hosted-t4)，首败与最终范围按正文。 |
| MSK本地／准备 | [接入](../evidence/资源读取与预览历史证据.md#msk-纳入-tiff-完整组成2026-11-12) · [本机实操](../evidence/资源读取与预览历史证据.md#msk-singlemulti-本机普通用户实操与清理2026-11-12) · [自动化入口](../evidence/资源读取与预览历史证据.md#msk-自动化验收入口与本地门禁2026-11-12) · [迁移阻断](../evidence/资源读取与预览历史证据.md#tiff-285-已应用迁移被原位修改--system-启动阻断2026-11-12)。 |
| MSK／四成员 Hosted | `ec48ca2d7114363093a767429ee66fd77543860f` 通过组成授权、成员 Range、MSK 透明、四成员定位、首次显示／重开及撤权清理。[复验](../evidence/资源读取与预览历史证据.md#tiff-hidden-engine-hosted-20261118) · [首轮计数失败](../evidence/资源读取与预览历史证据.md#msk-hosted-计数失败与修复后待验2026-11-13) |

### ENVI 双文件 COG（限定 Hosted 已验收）

导航：[身份与来源](#envi-身份与来源) · [精确组成](#envi-精确组成授权) · [节点授权](#envi-minio-持续节点授权) · [COG／缓存](#envi-cog-与缓存) · [撤权／组成变化](#envi-撤权恢复与组成变化) · [清理](#envi-清理与失败) · [现行入口与历史证据](#envi-验证与历史证据)。

#### ENVI 身份与来源

`native-envi` 沿[公共准备](#文件读取-case-的公共准备与收尾)。准备者含 `meta.scan_task.execute`／`meta.scan_task.read`。按存储和阶段留扫描身份、范围及 execution，禁旧 Deny。

双存储各三份 256×256 三波段 Byte，BSQ／WGS84、BIL／UTM50N、BIP 无定位。核 `media/envi/multi`、唯一双 ref、扫描完整、尺寸及两 SHA。[ENVI 正式规范](../../builtin-formats/媒体与地图数据集.md#envi-双文件只读)

#### ENVI 精确组成授权

独立办理者核 System 完整边界，六项各限双文件精确 read 与必要 metadata。消费用实际 `item_id`，缺 ID 的 400 单列。未批／全撤后隐藏、详情 404、下载拒绝，获批核完整 ZIP。Meta 结构与 Manager refs／尺寸／hash／extent 分存。

#### ENVI MinIO 持续节点授权

v4 `minio_node_scope` 在六精确项前，以同 Tenant／身份／MinIO 六临时副本核 metadata 无内容、本级／递归与未来项、相邻拒绝、撤 read 保 metadata、实际 ID／ZIP。成败均清有效来源，核来源零、详情隐藏、副本删除、原输入保持，留命令及检查。到期仅核历史，根及授权页另验。[MinIO 节点授权](授权与共享.md#minio-持续-bucketprefix-授权2026-11-04)

#### ENVI COG 与缓存

正式 action 以当前 User 来源和独立目的 EA 生成四定位 COG，逐份核 196608 值、mask、CRS／网格／布局、HTTP／物理 hash 及 Range。两无定位 BIP 限原件／内容。实页核三色像元、属性、边界及重开复用、零新生成。

原件交付沿公共判据核完整 ZIP，按钮须以当前 User authenticated-fetch／Blob 核账号、精确 locator 及 `current_user_download_verified=true`。Blob URL 限本地保存，禁 Cookie／URL 凭据。

#### ENVI 撤权恢复与组成变化

撤 read 核原件 403、Meta 404、COG 缓存拒绝。同清单重批，原成果 Range 字节恢复且零新产物。双存储各 BSQ 改头名并重扫，旧清单拒绝，撤旧批新后恢复，再还原组成并重批。同名头字节变化另拒旧缓存，还原重扫后恢复。

#### ENVI 清理与失败

沿[公共收尾](#文件读取-case-的公共准备与收尾)，先删成果／任务并核物理／暂存缺失，再撤 read 核六项隐藏／404，最后删精确源。失败先核终态，零成果记 `results_observed=0`，部分成功按清单删。退出后只读核 Tenant COG namespace／暂存，记 `artifact_residuals`。

诊断限本部署 Redpanda 固定状态及末 80 行脱敏日志（≤8 KiB）。读取失败记 `unavailable`，业务与清理独立判定。

#### ENVI 验证与历史证据

`manager-envi.json`／`manager-envi-browser.json` 用 `addp.manager-envi/v6`／媒体页 v4，绑定 case、结构／内容与当前 User 下载。v2／v3 未验节点，v3／v4 未验后增根、授权工作区或 NFS 刷新。[Owner Runner](../../../../scripts/test/manager-envi-online.py)

GeoPython 及 Common／Meta／System／Manager T1／T2 核三 interleave、双端序、七实数类型、NoData／NaN／mask，拒漂移、改头、歧义、外部文件、非法字段及超预算。Runner／登记限接线。

| 固定来源／作业 | 最小结论与版本边界 |
| --- | --- |
| [早期原件／COG／页面](../evidence/资源读取与预览历史证据.md#envi-双文件读取与-cog-hosted-t4)／[授权首败](../evidence/资源读取与预览历史证据.md#envi-现行授权契约复验--待正式结果) | 无效 locator400 不证拒权，旧版不追认新契约。 |
| `beb3925600d6480af5722abe1df58103a4328dcb`／126236035325 | [NFS 初始化 scan403](../evidence/资源读取与预览历史证据.md#envi-现行-nfs-初始化扫描身份修正2026-11-04正式复验待运行)，MinIO 局部／清理不证六项／页面。 |
| `9e5a94b7e48d654cfcb844deec8d2ddb8d0f1557`／126269226975 | [v3 精确组成](../evidence/资源读取与预览历史证据.md#envi-精确双文件现行权限正式复验通过2026-11-04)：六项、原件、四 COG／缓存／页面／清理，不含节点。 |
| `516822366b3d976a3cb7d59ba742be616fc158fa`；[41741133610／126282637030](https://github.com/pampa0629/addp/actions/runs/41741133610/job/126282637030) | [v4 节点＋原六项](../evidence/资源读取与预览历史证据.md#envi-minio-持续节点新建文件及到期独立-hosted-通过2026-11-04)：12 内容判定、5 撤回／1 到期；早期 runner 不代末次清理修正后完整重跑。 |
| `f8da295bbdce679ef0170abe3cb452727c420bed`，[根／授权页](../evidence/数据保护与执行血缘历史证据.md#minio-service-根导航完整-hosted2026-11-15) | 根 API 六项、节点六项、System 授权页七项，原 ENVI／COG／实页、NFS 定向刷新及双层清理通过。消费者导航页与新增实故障注入未验。 |

任意表单、其他引擎／格式、光谱、64bit 整数、复数、压缩、外部资源、导出及容量未验。Byte、节点／根／授权页按对应固定轮认定。

### IMG 原生扫描与 COG 快显

阅读导航：[正文分工与来源](#imgjpeg2000-正文分工与来源) · [COG 与缓存](#imgjpeg2000-cog-与缓存) · [页面与原件](#imgjpeg2000-页面与原件) · [清理与验证](#imgjpeg2000-清理与验证) · [历史证据与未覆盖项](#imgjpeg2000-历史证据与未覆盖项)。

#### IMG／JPEG2000 正文分工与来源

沿栅格媒体公共规则，Meta 深扫结构与受控内容分验。[部署组件](#部署模型转换与通用清理)

| 来源 | 固定夹具与独有断言 |
| --- | --- |
| IMG／HFA | 三份256×256三波段Byte：WGS84／UTM50N／无定位；自包含、同类型、无NoData，核`img/media/single`及HFA。准入归[IMG契约](../../builtin-formats/媒体与地图数据集.md#img--erdas-imagine)。 |
| JPEG2000 | 四份同尺寸三波段Byte可逆无损：GeoJP2 WGS84、GMLJP2 UTM50N、无定位JP2及原J2K；核`jpeg2000/media/single`、JP2OpenJPEG／profile／原大小及hash。准入归[JPEG2000契约](../../builtin-formats/媒体与地图数据集.md#jpeg2000)。 |
| TIFF | 布局／小图／刷新／NFS／到期／MSK归[TIFF专题](#tiff-无定位小图的-cog-布局回归)，不沿用下述无定位提示／按钮规则。 |

#### IMG／JPEG2000 COG 与缓存

各两定位源经 `generate_raster_cog` 共四 COG，核 `source_format=img|jpeg2000`、Runtime 身份、全像元／mask、CRS／仿射／布局、API／物理 hash 和大小、Range 前后缀、越界 416。WGS84／UTM 实页核 WebGL 品红／青／黄，重开复用成果／execution，零新生成。源与 Meta 保真沿公共规则。

#### IMG／JPEG2000 页面与原件

无定位 IMG／JP2／J2K 须提示“不支持直接预览”，无地图／COG 动作／图片组件／源 `<img>`，`source_image_absent=true` 与 `unsupported_message_visible=true`。原件沿公共规则，TIFF 单列。

#### IMG／JPEG2000 清理与验证

四成果及任务正式删除，核内容 404、模式恢复及公共物理清理。`manager-img*.json`／`manager-jpeg2000*.json` 归媒体报告，Runner／Native／登记按既有触发。

#### IMG／JPEG2000 历史证据与未覆盖项

| 范围 | 最小证据与限制 |
| --- | --- |
| IMG早期HFA | [原生链路](../evidence/资源读取与预览历史证据.md#manager-内部产物与-minio-模型入口--hosted-t4)，不证明JPEG2000。 |
| JPEG2000首轮 | [外层成功、独立页面未过](../evidence/资源读取与预览历史证据.md#jpeg2000-初轮--hosted-外层成功独立页面复核未通过)，保留破图／旧报告漏检。 |
| 独立媒体 case | [Hosted 收口](../evidence/资源读取与预览历史证据.md#imgjpeg2000-独立媒体栅格-case--hosted-t4)当轮七源／四 COG／页面／清理。现行报告和 full 另验。[TIFF 证据](#tiff-分版本证据) |

未验 IMG 写出／外部 IGE／RRD／其他依赖／复数／异质波段／自定义 WKT／NFS Hosted，JPEG2000 外部定位／PAM／JPX／NFS／FTP／写出，及任意厂商或容量。GRD、TIFF、全量 CI、full 和专业生产另验。

### 部署、模型转换与通用清理

`online-hosted-manager-gate.sh` 在 GitHub Hosted Linux x86_64 按 case 准备一次性 Infra、Tenant／最小 User、Business MinIO Engine。凭据存当轮仓外 owner-only 目录，禁止分发至 macOS self-hosted。组件就绪与业务分验。[T4 专用环境](../T4-Online验收规范.md#专用环境)

| 组件 | 部署归属 |
| --- | --- |
| 应用 | 标准开发生命周期选 Security／Meta／Manager／Monitor，表格及部分导出另选 Transfer，依赖 System／Gateway／Console 由入口启动。 |
| PointCloud／Document | 对应分支启动原生 Python，以 PID 和回环监听核归属。版本检查不代 COPC／PDF 页面。 |
| Model3D | 正式 Linux amd64 转换器与 Runtime 产品镜像，默认入口。 |
| GeoPython | 共享 Hosted helper 构建并启动产品镜像，NFS case 只读挂载当次夹具。 |

Security 先起，身份夹具等待 Manager 保护投影首同步，核 Build ID／Ready／源码。Runtime 启动前设 `ADDP_ONLINE_TEST_RUN_ID=manager-<GITHUB_RUN_ID>-<GITHUB_RUN_ATTEMPT>`，报告与标签同 ID，模拟保 suite 标签。缺输入在变更前拒绝，前置失败沿生命周期退出并清凭据。

**full 身份与夹具。** 普通 User 十权限，含下载 `manager.content.read`、设置／刷新 `manager.data_item.update`，Owner 拒缺项、多项和管理员。Meta 同轮深扫确定性 LAS、3 页 PPTX、PNG 贴图 DAE／3DS、IFC4 米制立方体、内嵌 DXT5 红贴图的 zlib 单 OSGB。正式 action／task 产 COPC／PDF／GLB，Manager／Monitor 核血缘，iframe 核 GLB 请求、加载、截图。[固定断言](#表格json-与八模型固定断言)

Chromium 用 SwiftShader 软件 WebGL 实际绘制。报告 v5 仅分类 `GPU stall due to ReadPixels`，归档来源及重投影／预览／截图阶段和次数，禁将截图归因于预览。限流计数不证明 GPU 调用或未读取。其他业务警告、错误、失败请求均失败。重投影 T3 核像元及无 Canvas getImageData。

文件 case 沿[公共收尾](#文件读取-case-的公共准备与收尾)。full 按 ID 经正式 API 删十一类任务和产物，核 404、物理缺失及模式恢复，独立回读 PDF／COG。禁直改 DB 或 Infra MinIO。退出清应用、Business 容器／网络／卷和 Infra。入口 `make test-online ONLINE_SUITE=manager-internal-artifact-lineage`。

### 点云与 PPTX

确定性 LAS／多页 PPTX 经 Gateway 扫描取得 locator／item ID／fingerprint。`point_cloud_copc_generation` 用 Business 源及 Manager Infra MinIO，Manager execution 留 `addp.lineage-facts/v1`。PPTX `generate_pptx_pdf` 首次触发 `pptx_pdf_generation`，Document Workflow／LibreOffice 产多页 PDF，重读复用任务与结果，零第二 execution。

Monitor API／实页核同源及 `addp-infra://` 成果，Data Explorer 跨 Engine 刷新保页。两类记录／成果不可读及零残留沿 full 收尾。

### 彩色 FBX 只读预览

官方 `vCube.fbx` 原样置 `model3d/fbx/vCube.fbx`，沿 full 扫描／权限，直接渲染与 `model.fbx` 无颜色索引的 GLB 转换分验。生成入口及缓存各核初始 RGB 真实像素，旋转／恢复／重开至少保 RGB／CMY 中两色。沿原面积、像素、旋转阈值及下载 SHA。

彩色源零任务／成果，扫描后、退出末尾及失败均核源字节与空结果。原十一类清理沿 full。最低 browser v12／Owner v10，完整报告见下文，Hosted 另验。

<a id="max-模型-hosted-验收"></a>

### MAX 模型 Hosted 验收

Business MinIO 原样 CC-BY-SA-3.0 马模型和自建 4×4 RGB(220,30,60) 贴图。实页核默认米、手选毫米、显式 bitmap 映射及正式 `source_unit=mm`。核审计、5 静态网格／12 primitive／444 顶点、米制尺寸、内嵌像素，跨 Blender 版本不固定 PNG 编码 hash。Meta 仅格式身份。MAX 阶段六模型＋点云／PPTX／栅格核九项血缘／缓存／清理，Hosted 待实际取证。

### KML／GML／TopoJSON 的 S3 兼容消费

`full` 用 Business MinIO、GeoPython 产品 Runtime、十权限 User 与三份固定 hash 双图层源。拓扑另用十一权限。[部署与清理](#部署模型转换与通用清理)

- scope-table 返回 HTTP JSON Base64 EWKB，同一解码路径核原始／刷新几何、类型、完整坐标／Z、真实地图／像素，无 GeoJSON 要求。
- 未知 CRS TopoJSON 省略 `source_srid/source_crs`，`transform_status=unknown_crs` 且默认暂停，禁伪造 SRID。核临选、清除、切换、重开及原几何。
- `button.ol-zoom-out` 可访问名为“–”。中英文 T3／Hosted helper 连点两次，各等动画并核缩放减 1、像素／原几何／实例。刷新及下载 hash 另验。
扩展最低 Owner／browser v13，旧版拒绝。[部署前置](#部署模型转换与通用清理) · [full 现行版本](#表格json-与八模型固定断言)

`make test-manager-online-runner` 核夹具、拒绝、浏览器语法及登记。MinIO 仅取证 S3 兼容链路，外部云与本项完整 T4 待验。

### 设备静态轨迹范围读取

复用 `full`、Business MinIO 和十权限 User，零新增服务／任务／成果／权限。[字段、预算与保护](../../../../manager/docs/数据预览与资源树实现规范.md#六设备静态轨迹预览)

- CSV／records JSON／Point GeoJSON 各 3000 合成点，A／B 各 1500 小时。UTC `[2026-01-01T00:00:00Z,2026-01-02T00:00:00Z)` 双设备 48／A 24 点。独立表单核设备／时间／坐标／像素，请求与 `trajectory_scope` selection 一致，`complete=true/scanned_rows=3000`。
- 整文件拒前2000点绘图、保完整性提示，GeoJSON自动CRS不清提示，重开重验。超限API `422/trajectory_point_limit_exceeded`，缩回恢复，不豁免其他业务失败／警告。
三源大小／下载 SHA 保持，沿正式下载 helper。像素只读复制到离屏画布，禁改地图或过滤警告。Owner／browser／CI 拒缺失、篡改、旧版，历史 Owner v9／browser v11 限当轮。

退出沿[full](#部署模型转换与通用清理)。`make test-manager-online-runner`／`make test-online-runner` 核源大小／字节／下载登记、两次生成一致、三格式等价及报告拒绝。[本机、Hosted 与 CI 证据](../验收证据索引.md#manager-静态轨迹历史证据)

### 表格、JSON 与八模型固定断言

full 夹具与报告按下列矩阵验收。[身份与退出](#部署模型转换与通用清理)

| 来源 | 固定断言 |
| --- | --- |
| CSV／TSV GBK | 各 25 行／784 字节、三中文列、20＋5、末页禁用。核真实设置、刷新、无覆盖再刷、重开及原件。`has_header=false` 时 Column1～Column3、旧表头为首数据、26 行／20＋6；刷新、重开保设置，恢复后 25 行。两阶段 Meta 模式、编码、指纹及内容 hash 一致，无字节索引。 |
| XLSX | 7087 字节。Cities 25×2、Readings 2×3、Empty 0×0、HeaderOnly 0 行 2 列。`format=excel`／`data_type=container`／`layout=single`，未知总数 20＋5、末页禁用、切表重置、刷新保页／空表、重开首页、完整下载。dimension 仅估算。 |
| JSON／GeoJSON | 嵌套文档走文档，25 行 records 走 20＋5 表格。相同 Point／LineString FeatureCollection 的 `.geojson/.json` 同为 `preview_type=table` 地图＋表格，核属性／几何、4326／未变换 CRS、Canvas／点击、末页、下载、刷新、重开。普通文档仅文档路径，轨迹另验。 |
| 八模型 | 均核 `model_3d/single`、自包含 GLB 和真实网格。DAE／3DS 核贴图引用与内嵌 PNG，IFC 核 STEP schema、实体摘要及米制几何，OSGB 核内嵌 JPEG 和 UV 三角形，SKP 核英寸转米、共享双实例、彩色 PNG，禁止虚构解析元数据。MAX 沿上节。FBX 核角点、变换、颜色及 12 三角面。OBJ 核尺寸、UV、PNG 像素和不透明度，基础预览仅几何。旧 SKP 套件不补当前关闭的精确组成授权。[固定 FBX 预览边界](../../../../manager/docs/三维模型、点云与高斯泼溅预览说明.md#二数据类型与预览路线) |

**版本绑定索引。** NFS、MinIO 各两份 ASCII CSV／TSV，精确深扫后核绑定及两页。仅 Hosted Linux x86_64、私有根、Run owner 符合才等长改字段和值。NFS 拒符号链接且推进 mtime，MinIO 固定 mc 仅准 `index-source-versions/source.csv|tsv` 的 change／restore，核 ETag 变化，拒其他路径或未知原／变更字节。两页须 `409/preview_source_refresh_required`、无列／行／总数、Meta 不变，同 User 仍可下载实际字节。刷新保 item 身份并更新绑定及两页。成败均先还原、刷新、复核原页与下载，再清私有资源。

**模型原件。** 生成及缓存均核 FBX 单文件 SHA。OBJ ZIP 恰含 model.obj（97 字节）、model.mtl（45）、texture.png（76），共 218 字节，整项与主文件大小分验。API、浏览器、Owner、收尾共用 Python 校验器，核 ZIP／成员完整字节、大小／SHA，拒重复、额外、加密及损坏。两阶段与清理后核成员保真，表格／JSON 零产物。

**执行事件。** 十一转换执行按事件 ID 游标至末页，覆盖 `model_3d_glb_generation/pptx_pdf_generation/raster_cog_generation/point_cloud_copc_generation`。核字段、UUID、首 claim `attempt=1`、递增 ID、带时区保留窗口、唯一首 started／末 completed，拒截断／失败终态。首末无步骤／计数，progress 可零至多条且仅整数百分比。禁参数、样本、Runtime 正文、lease 及授权。报告限 UUID、类型、attempt、页数与安全结果；成果、血缘及清理独立取证。失败、过期和进度写入 T4 另验。

| 报告 | 版本和实际边界 |
| --- | --- |
| GBK 表头扩展 | 最低 Owner／browser v14，v13 不认证该扩展。 |
| `index-source-versions.json` | v2 覆盖四个存储×格式案例，Owner／browser v13 是该批绑定。v1 不补四案例，新版本完整 Hosted 前 MinIO 源变化仍未验。外部 S3／一致性快照另验。 |
| full 与 OBJ 修正 | 现行 Owner／browser v15，拒 v14。 |
| `manager-execution-events.json` | `addp.manager-execution-events/v1`，完整报告与分项共用安全摘要。 |

固定输入或报告缺失／变化由原 runner 和 Hosted 登记拒绝，实际源码、失败、清理与覆盖范围见[证据索引](../验收证据索引.md#manager-预览与私有导入历史证据)。
