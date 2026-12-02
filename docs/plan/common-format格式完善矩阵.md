# common/format 后续事项与验收边界

格式身份、布局、attributes 及已开放能力以[内置格式规范](../spec/addp内置数据类型与文件格式规范.md)和[类型与格式能力规范](../spec/addp数据类型与格式能力规范.md)为准。本页跟踪剩余缺口及证据适用范围。

## 当前优先缺口

- **SGM** 已验证静态几何、基础 RGB／alpha 贴图及同目录／Textures 精确解析的本地样例与隔离技术路径。正式许可 SDK 环境下的 Linux Runner T4 待验。私有厂商样例不得上传公开 Hosted，材质与版本按实际组合认定。
- **FBX** 正常彩色样例的基础预览已有本机页面证据。固定盒子源声明 IndexToDirect 但缺颜色索引，基础预览未验成功，GLB 快显另计。升级 Three.js 需同时满足 CAD／Giro3D 等消费者约束，维持单一 loader 和依赖实例。
- **MrSID／ECW** 按 2026-10-24 确认继续暂缓，暂不联系厂商。识别、读取、转换快显和目标导出分别验收。

| 优先范围 | 限定证据与剩余范围 |
| --- | --- |
| Avro／ORC | 单文件读取、只读结构与批量转存分别按[后续能力准入](#后续能力准入)核定。 |
| ENVI 双文件 | NFS／MinIO 已验精确组成 Grant、元数据、原件 ZIP 与 COG。固定 `81be9c022` 的六份 Byte 源、四 COG 数值／mask／CRS／网格、六次按钮下载、缓存／授权与清理通过。本机基础类型／端序／NoData 的 Native 62 项单列，FTP、外部引用、复数／64 位整数、写出及更广页面或容量待验。[正式 Hosted](../spec/testing/evidence/资源读取与预览历史证据.md#envi-双文件读取与-cog-hosted-t4) · [ENVI 契约](../spec/builtin-formats/媒体与地图数据集.md#envi-双文件只读) |
| Excel 206／B205 二维矢量导出 | KML 单文件二维简单要素 writer 已有本地分项，正式页面／Hosted 待验。复杂字段、Z／M、样式／KMZ、DWG／VCT／UDB 独立推进，读侧扩展属性与空几何沿现行限制。[KML 契约](../spec/builtin-formats/表格与矢量交换.md#kml--gml--topojson) |
| Excel 207／B206 栅格导出 | GeoTIFF／COG 与普通 PNG／JPEG 已实现。普通图片的源 `07585a53632922e9861040dcdfca05418c7e1f23`、[Run 40270870466](https://github.com/pampa0629/addp/actions/runs/40270870466)／Job `121403189296` 通过 MinIO 页面、像元／mask／哈希／三方大小、扫描和清理。定位图片、NFS Hosted、IMG／GRD 写出未覆盖。IMG 写出暂缓，已有读取和 COG 快显单列。相关 Platform 整体失败保留。[图片导出契约](../spec/builtin-formats/媒体与地图数据集.md#工作流普通图片导出) · [导出证据](../spec/testing/evidence/资源读取与预览历史证据.md#导出与执行前撤权) |
| GRD | 单一 GeoPython 路线支持 Surfer 7、6 Binary 与 6 ASCII，限完整单主文件、至少 2×2、64 MiB 与精确 NoData。Surfer 6 原生掩膜或 ASCII 像元不等价即拒绝。固定 `ff9e2fb51` 的[MinIO Hosted](https://github.com/pampa0629/addp/actions/runs/40419549644/job/121910269484)通过四源数值／网格、Meta、页面、原件及清理，IMG／JP2 回归另证。本地和 Linux Native 各 7406 项、GRD 专项 72 项通过，整轮 Platform 未计通过。未知 CRS 不显示地图或生成 Manager COG。写出、旁文件定位和其他 GRD 编码未开放，NFS／FTP Hosted 与容量待验。[GRD 契约](../spec/builtin-formats/媒体与地图数据集.md#grd--surfer-数值网格) |
| VCT／UDB、KMZ | VCT／UDB 尚无统一导出，先核官方格式与现有引擎。KMZ 尚无内置插件。 |

GRD 原格式依据保留：[Surfer 6 Binary](https://surferhelp.goldensoftware.com/topics/surfer_6_grid_file_format.htm) · [Surfer 6 ASCII](https://surferhelp.goldensoftware.com/topics/ascii_grid_file_format.htm) · [GSAG](https://gdal.org/en/stable/drivers/raster/gsag.html) · [Surfer 7](https://surferhelp.goldensoftware.com/topics/surfer_7_grid_file_format.htm)。

静态轨迹已完成 CSV、records JSON、Point GeoJSON 的限定 Hosted 与本机样例，每个选定范围最多 2000 点，轨迹回放另议。XLSX、3DS／DAE、SGM 按各自报告认定。已解决的 Assimp 文件存在性及 SGM 秋树贴图／alpha 不再列为当前故障。[验收证据索引](../spec/testing/验收证据索引.md)

## 已有格式的后续覆盖

| 格式 | 已验边界与待覆盖项 |
| --- | --- |
| CSV／TSV | 表头模式、分页、刷新和原件已有证据。GB18030 从[本地门禁](../spec/testing/evidence/资源读取与预览历史证据.md#csv--tsv-的-gb18030-显式读取--本地门禁)推进到正式 Hosted，`b362628e725fc8e2fd95264b7bc06b941ea541c4`／Run `42486526334`／Job `128749505328` 验显式设置、分页、重载和原件字节，字库覆盖、Transfer 批量和编码导出未验。UTF-32 未支持，大小／ETag／修改时间全不变的原位写入仍无法由索引版本检出，该路径无不可变读取快照。原 Meta PG 的 Transfer schema-change 拒绝子例失败独立保留。[读取证据](../spec/testing/evidence/资源读取与预览历史证据.md#gb18030-独立正式-hosted-通过与产物复核) · [历史索引](../spec/testing/验收证据索引.md#manager-预览与私有导入历史证据) |
| JSON／GeoJSON | 本机四份 NFS 样例验可空字段、20＋5 分页、空集合、临时 CRS 地图和原件。跨批空值、S3 协议及 Parquet 为确定性回归，缺真实存储／原生数据库集成和对应 Hosted。动态 reader 缺字段时沿同格式 Describe；records JSON 的 EWKB 连续输出未开放。大文件、复杂嵌套及其他 WKB／EWKB 变体待补。 |
| Parquet | whole 描述、分页和连续读取复用 Range，缺可用大小的流仍须完整读取。待补流读取成本、footer／单页预算、不兼容 schema 诊断及复杂结构。 |
| Shapefile | DBF `N` 精确小数已贯通，FTP／NFS farmland 本机表格、地图和 127 行精确值单列证据。待补 NFS／MinIO／嵌套 ZIP refs、物化 fallback 的 shx 分页与未支持 shape 诊断。 |
| Excel | 待验大文件和复杂工作簿。公式计算、宏和原样图表超出现有预览。 |
| SQLite／GeoPackage | 登记几何共用 EWKB 与 SRID／坐标／null，普通 BLOB 按原字节。归档 snapped.gpkg 本地复现、Manager child 编码及四模块 Go T1 已验。Hosted `39269000076` 整体失败保留，第四地图、失败页和最终 v3 待原 suite 复验。多表／layer 切换、只读失败及大库成本也待补，child 沿自身字段契约。 |
| ZIP | entry 截断、逐层嵌套、大包和远端 Range。动态识别不回写 Meta。 |
| Text／Markdown | 编码、大文件截断、安全渲染、链接、代码块和性能。 |
| 图片 | 编码变体、异常／预算及真实样例。EXIF、曝光和动画摘要限已声明范围。 |
| PDF | 加密诊断、真实 metadata、raw／range 和大文件传输。正文提取另行确认。 |
| DOC／DOCX／PPTX／WPS | DOCX 修订与复杂关系、PPTX 母版与隐藏页、大文件及格式变体。DOC 的正文读取能力待确认。 |
| 容器／特殊结构 | 共用逻辑归 format provider／dataitem／datatype。嵌套 child、动态预览和静态能力分别裁决。 |

## 后续能力准入

- **Avro。** 单文件 OCF 三 codec（null／deflate／snappy）的平面字段、date、decimal 与 UTC 时间戳已分轮验证。record／array／Enum／Map／普通 fixed 只开放声明与分页，整源拒绝批量。保留[平面标量 Hosted](../spec/testing/evidence/资源读取与预览历史证据.md#avro-单文件标量读取--hosted-验收)与[普通 fixed 复验](../spec/testing/evidence/资源读取与预览历史证据.md#avro-普通-fixed-限定正式-hosted2026-11-16)。复杂 union、递归、额外逻辑类型、schema 演进、whole reader、写出及容量待补。[Avro 契约](../spec/builtin-formats/列式文件与数据容器.md#avro-单文件读取)
- **ORC。** GeoPython 内置 PyORC 单文件平面字段已有 NFS／MinIO 分页与 Transfer→Parquet，struct／list 限元数据和预览。嵌套整源批量、Map／Union、加密／ACID、whole 和写出未开放。[ORC 正式规范](../spec/builtin-formats/列式文件与数据容器.md#orc-单文件只读) · [分层证据](../spec/testing/evidence/资源读取与预览历史证据.md#表格读取与-parquet-转存)
- **SVG／AVIF／HEIC、Video／Audio。** 分别确认安全渲染、解码依赖、MediaInfoProvider、`type_info.media` 与受控通道。URL 播放与后端容器解析分别验收。

## 三维、点云与高斯后续路线

现行格式、GLB／COPC／KSplat 快显、受控读取和相机规则见[内置格式规范](../spec/addp内置数据类型与文件格式规范.md)、[Manager 三维预览说明](../../manager/docs/三维模型、点云与高斯泼溅预览说明.md)和[快显规范](../../manager/docs/快显实现规范.md)。

### 后续能力

| 方向 | 待决条件与验收范围 |
| --- | --- |
| SGM | 正式许可 Linux T4 统一见[当前优先缺口](#当前优先缺口)。其他材质、目录布局、源 AlphaFunc／颜色因子、透明排序及朝向／CRS 各自取证。 |
| 普通模型 | DAE／3DS 更多版本、动画与复杂材质，以及未验证的 MAX／SKP 变体，须补真实样例和失败语义。沿现有转换入口。 |
| IFC／BIM | 定义构件标识与属性、空间／楼层树、选择查询及属性服务。IFC→GLB 的几何结果只用于几何验收。 |
| 3MX | 先定 refs、目录 manifest、whole 范围、几何／贴图及源生命周期，再选原生预览或通用转换。 |
| SLPK／I3S | 确认 ZIP 容器、场景层类型、属性／贴图、Range、版本／许可与稳定 whole 身份。 |
| STL 包 | 确认多文件组成、单位／坐标及属性关联，单独验证项目包。 |
| 原始点云 | 沿 LAS／LAZ／E57／PCD／XYZ 到受管 COPC 的主线补字段、坐标、容量和异常证据。 |
| EPT／Potree | [EPT 现行身份](../spec/builtin-formats/点云.md#ept)按根 `ept.json` 识别为 whole 点云。Potree 的 whole manifest 和分块边界待定。按真实样例选定原生分块预览或转 COPC 的单一路线，转换后 COPC 独立登记。 |
| 城市级点云／3D Tiles | 有明确规模、坐标、分层和发布场景后，单独验证城市数据集。 |
| SPZ | 仍为格式候选，待定版本、压缩语义、reader 或转换路线及真实样例。 |
| KSplat／Gaussian | 按实际需求定义渐进加载、可见性和大场景预算。流式能力须用相应规模验证。 |

### 统一约束

每类格式复用唯一转换和渲染入口，Runtime 不解析 ADDP locator，Manager 管理快显任务、权限、缓存及清理。新增实现按[格式扩展指南](../spec/addp数据类型与文件格式扩展指南.md)核对现有 Provider、消费者和构建门禁，替换后删除旧路径，同步镜像、测试与 CI 登记。私有厂商样例限获许可的隔离环境，禁止上传公开仓库或无许可 Hosted。

### 三维与点云验收

沿 `make test-module MODULE=manager`、相应 Runtime 标准入口及已登记 Manager Hosted suite。Three.js 或共享 renderer 变更验证实际消费者。核几何、贴图、透明度、源字节及物理清理，分别记录本机样例、分项门禁、许可 SDK 和 Hosted 证据。

优先补许可环境 SGM 验收，再按需求选择 BIM 或 EPT。完成项回写正式规范。

## 验证与维护

`ListFormatCapabilitySnapshots()` 沿当前进程接口，raw／range 属 engine／contentio／URL 通道。unknown 留给剩余二进制，文本识别沿 `LooksLikeTextContent`。格式完成后回写规范，删除跨 Owner 重复分支。按实际 Owner 选根 Makefile 与既有 Manager suite，许可样例按对应环境隔离。固定证据、失败、中止和未覆盖分别更新。
