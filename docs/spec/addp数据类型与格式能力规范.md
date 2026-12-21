# ADDP 数据类型与格式能力规范

本文规定 `common/format` 的格式插件、格式描述、info provider、content reader、reader/writer provider 与 `common/datatype` 通用模型之间的边界。本文只定义格式和数据类型能力，不定义 Meta item 归并、前端 DTO 或具体引擎连接。

相关入口见 [ADDP 数据类型和格式体系图](../concepts/addp数据类型和格式体系图.md)、[ADDP 数据项体系图](../concepts/addp数据项体系图.md)、[ADDP 内容 I/O 抽象规范](addp内容IO抽象规范.md)、[ADDP 外部格式插件协议](addp外部格式插件协议.md)、[ADDP 内置数据类型与文件格式规范](addp内置数据类型与文件格式规范.md)。实现见[格式包](../../common/format/README.md)和测试，缺口见[格式完善矩阵](../plan/common-format格式完善矩阵.md)。

## 本文边界

| 本文负责 | 不在本文定义 |
|---|---|
| `FormatDescriptor` 的静态身份、识别规则和布局 | item 归并、claims、exclusive、`meta_item.full_name` |
| `FormatPlugin` 注册和当前进程能力发现 | `meta_item.name`、attributes 完整 schema |
| provider、reader、writer 如何返回类型事实和内容数据 | `contentio.Reader/Writer` 的具体实现 |
| 格式编码、解码与通用 `datatype` 归一 | Manager 前端 DTO、展示组件、业务权限签发 |

item 归并由 [ADDP 数据项探测器规范](addp数据项探测器规范.md) 负责，attributes 写入由 [ADDP 元数据 attributes 规范](addp元数据attributes规范.md) 负责。

## 核心原则

1. `FormatDescriptor` 是格式静态事实，已注册 plugin 的接口实现是当前进程能力事实。两者不能互相推断。
2. `common/datatype` 是 `DataType`、`FieldType`、`GeometryType` 和各类 `TypeInfo` 的唯一公共语义源。格式包不得复制这些模型。
3. info provider 只返回元数据事实，sample/text reader 返回轻量内容，continuous reader/writer 面向批量读写，Manager 再组装前端 DTO。
4. 格式层接收调用方已经构造好的 `io.Reader`、`contentio.Reader` 或已授权的 runtime provider，不按 `engine_id` 自己连接、枚举或读取资源。
5. 未知格式保持 `format=unknown`。已确认格式语义非法或必需特性不受支持时返回 `format.DefinitiveParseError`，不得降级成看似正常的 descriptor-only item。瞬时 I/O 错误和未确认语义的探测失败不使用此错误。
6. 声明支持、当前实现和实际验收必须分别表述。能力快照只能诊断当前进程，不能替代正式格式契约或产品验收。

## `common/datatype` 与 `common/format` 分工

`common/datatype` 的公共事实包括：

- `DataType`：`table`、`document`、`media`、`container`、`graph`、`cad`、`model_3d`、`point_cloud`、`gaussian_splat`、`unknown`。
- `FieldType`、`FieldInfo`、`GeometryType`。
- `TableInfo`、`DocumentInfo`、`MediaInfo`、`ContainerInfo`、`GraphInfo`、`CADInfo`、`Model3DInfo`、`PointCloudInfo`、`GaussianSplatInfo`。
- `SpatialInfo` 和 `AccessIndex`。`AccessIndex` 只是可复用的访问索引结构，不是 data type 或 type info。

`file` 不是 ADDP 的基础 `DataType`。文件、目录、bucket、prefix、root 是 catalog/storage 形态，无法识别内容语义时使用 `data_type=unknown`，存储事实写入 `attributes.storage`，格式身份写入 `attributes.item.format`，私有事实写入 `attributes.format_info.<format>`。禁止新增 `DataTypeFile`、`FileInfo` 或 `type_info.file`。

`common/format` 只负责 format identity、descriptor、detection、plugin registry、provider/reader/writer 和 native type mapper。它不定义通用字段、展示概念、最终 attributes、item layout 裁决或 item 归并。页面策略和前端 renderer 属于 Manager/Frontend。

## FormatPlugin 抽象接口

格式主入口位于 `common/format/provider.go`，概念形态如下：

```go
type FormatPlugin interface { Format() FormatType }
type FormatDescriptorProvider interface {
    FormatPlugin
    Descriptor() FormatDescriptor
}
```

`Format()` 返回稳定格式 ID。`Descriptor()` 返回静态身份、默认 data type、layout 和识别规则。它不读取资源，不判断某个文件最终是否为 item，也不决定 Shapefile refs 的归并。

### FormatDescriptor

新增格式至少声明：

| 字段 | 约束 |
|---|---|
| `ID` | 稳定 plugin/descriptor ID |
| `Format` | 稳定 canonical format ID |
| `DataType` | 默认数据类型 |
| `Layouts` | `single`、`multi`、`whole` 等布局 |
| `Identification` | 见[识别字段](#identification) |

descriptor 只描述静态事实。info provider、content reader、writer 是否可调用，必须通过当前已注册 plugin 的接口断言发现。descriptor 不能声明 `TransferRead` 或 `TransferWrite`。

内置格式放在 `common/format/plugins/<format>/`，由 `common/format/builtin/init.go` blank import 加载。新增或调整格式时先修改格式包的 `Descriptor()`，再按需实现 provider/reader/writer，并补 descriptor、能力和关键样本测试。根包只负责 registry、查询和冲突诊断，不维护第二份内置格式大清单。

### 注册方式

| 注册层 | 作用 |
|---|---|
| `RegisterFormatDescriptor` 或 `Descriptor()` | 声明格式身份、默认 data type、layout 和识别规则 |
| `RegisterFormatPlugin` | 注册该格式的唯一 Go 实现入口 |

`RegisterFormatPlugin` 校验 `Format()` 与 `Descriptor().Format` 一致，并在需要时登记 descriptor。能力查询统一通过 `Get*Provider`、`Get*Reader`、`Get*Writer`，不得按格式名复制能力表。可注册的能力包括 `FormatInfoProvider`、各类 `Table*`、`DocumentInfoProvider`、`DocumentTextReader`、`BinaryContentReader`、`MediaInfoProvider`、`ContainerInfoProvider`、`ContainerChildResolver`、`Model3DInfoProvider`、`PointCloudInfoProvider`、`GaussianSplatInfoProvider` 和 type mapper。

Meta、Manager 和测试进程要使用完整内置格式时，必须显式导入：

```go
import _ "github.com/addp/common/format/builtin"
```

### 子目录封装要求

一个格式原则上只在 `common/format/plugins/<format>/` 内维护 plugin、解析器和测试。上层模块只能使用 `common/format` registry 与公开接口，不得 import 格式子目录的内部 parser。

## FormatDescriptor 与能力分层

能力分为以下层级：

| 能力段 | 事实或结果 | 主要消费者 |
|---|---|---|
| Identification | 扩展名、MIME、magic bytes、内容签名 | Meta、registry |
| Layout | `single`、`multi`、`whole`、primary/ref/manifest 规则 | Meta detector |
| Info/Facts | `type_info`、`capabilities`、`access_index`、`format_info` | Meta、Manager、Transfer |
| Content Reader | 行样本、文本片段、容器 child、二进制片段 | Manager、Transfer |
| Runtime provider | 当前进程可调用的 reader/writer 或 runtime-bound provider | Transfer、受控 Runtime |

### 列式压缩能力

Parquet、ORC 的列块或数据页压缩属于 `ColumnarCompressionCapabilityProvider` 动态能力，不写入 descriptor，也不与 ZIP/GZIP 文件封装混淆。provider 声明唯一默认值与规范 codec 列表，上层只从注册表读取，通过 `WriteOptions.ExtraParams["compression"]` 传值，未声明值必须报错，不能静默回退。Parquet 当前默认 `zstd`，支持 `zstd`、`snappy`、`lz4_raw`、`brotli`、`gzip`、`uncompressed`，普通 Parquet 与 GeoParquet 共用 writer，所有列共用一个 codec 和固定默认级别。值编码由底层选择，不能通过压缩参数配置。不开放逐列设置或压缩级别，不接受 `lzo`、legacy `lz4`、`none` 等别名。

### Format Identity 与 Format Detection

`FormatType`、`FormatPlugin.Format()` 和 `FormatDescriptor.Format`共同定义格式身份。detection 是针对当前 content 的动态识别，输入可包括文件名、MIME、magic bytes、内容片段和 ref 上下文，输出格式候选，不直接决定最终 item。

`NormalizeFormat` 只归一化 canonical format、扩展名、MIME 或文件名，不读取内容。未知扩展名保持 `unknown`。`DetectFormat(filename, peek)` 可以在内容前缀严格证明 UTF-8 文本时识别为 `format=text`，上层再落为 document，否则由 unknown 的 `BinaryContentReader` 兜底。`.json` 只有在前缀严格证明 GeoJSON `FeatureCollection` 时才识别为 `geojson`，不能凭扩展名伪造空间事实。

Shapefile 的 `.shp`、`.dbf`、`.shx` 识别不等于 item 归并，最终边界由 Meta detector 根据 layout 和 related refs 裁决。

### Identification

[静态描述](../../common/format/descriptor.go)的 `Identification` 保存 Extensions、FileNames、RelativePaths、MimeTypes、ContentSignatures。默认类型和布局归 `DataType`、`Layouts`，`Priority` 用于格式冲突排序，不决定 item 优先级。根包只保留启动所需主扩展名、主 MIME 和魔数等算法判断，变体与通配规则归格式包。

`IsDocumentFormat`、`IsTableFormat`、`IsImageFormat` 由默认类型或 MIME 派生。Excel 能读表，默认仍为容器。

### Layout / Layout

layout 有两层语义。descriptor 描述格式理论上支持的布局，已确认 item 的 `format.Layout` 描述实际采用的布局。两者均使用 `single`、`multi`、`whole`。布局规则可包含 `ScopeKind`、`PrimaryRefRole`、`RequiredRefs`、`OptionalRefs`、同名规则、跨目录匹配和 `WholeScopeExclusive`。

CSV 通常是 `single`，Shapefile 是 primary ref 加同 basename related refs 的 `multi`，Parquet dataset 或 FileGDB 可是 `whole`。Iceberg REST Catalog 原生表按 `LoadTable` 返回的表身份确认，不能从文件目录猜测。layout 只服务 Meta 调度，不替代 item 归并。

### Info / Facts

解析结果按分区写入 attributes：

| 结果 | 落点 |
|---|---|
| table/document/media/container/model/point cloud/gaussian splat | `attributes.type_info.*` |
| 空间、统计、提取等横切事实 | `attributes.capabilities.*` |
| 访问索引 | `attributes.access_index.<data_type>` |
| 格式私有事实 | `attributes.format_info.<format>` |

provider 一次解析可以返回同级 `TypeInfo`、`SpatialInfo`、`AccessIndex` 和 `FormatInfo`，不得把横切事实或访问索引塞进某个 `TypeInfo`。Meta 归一写入各分区。以 `TableDescribeResult` 为例，`Table`、`Spatial`、`AccessIndex`、`FormatInfo` 分别归表结构、空间事实、表访问索引及格式私有事实。访问索引须说明定位单位、锚点及失效依据。样本、正文、缩略图和原始内容不进类型信息。

空间字段统一为 `FieldTypeGeometry` 加 `datatype.GeometryType`。canonical 拓扑值包括 `Geometry`、`Point`、`MultiPoint`、`LineString`、`MultiLineString`、`Polygon`、`MultiPolygon`、`GeometryCollection`。SRID/CRS、extent、维度和空间索引进入 `SpatialInfo`，并通过字段名关联几何列。native shape type、PostGIS typmod 或 GeoJSON 字符串必须先由 format/type mapper 归一，不能直接写入公共字段。

连续读取用 `ParseOptions.GeometryEncoding` 选择声明的编码，样本遵循 `DefaultReadEncoding`。EWKB 内嵌的 SRID 不替代 `SpatialInfo.SRID`。Shapefile sample/preview 默认 `wkt`，GeoJSON 默认 `geojson`。跨格式、跨引擎或需要 CRS 转换的批量链路优先使用 `ewkb`，二进制值用 `[]byte`。`geom.T` 仅是 `common/spatial` 内部临时模型，不得进入公共 row value、DTO、API、任务配置或 payload。FlatGeobuf 是 Manager 快显材料编码，不是 geometry row encoding。

Shapefile 可声明 native `shapefile_shape`，但 sample/preview 仍默认 `wkt`，只有源和目标均声明支持且不需要转换时才可直通。GeoJSON writer 不执行 CRS 转换，不写旧版 `crs`，明确非 4326 `SpatialInfo` 时必须失败。CRS 写出参数必须是定义文本，不得把裸 `EPSG:<code>` 当定义。`SpatialInfo.CRSDefinitions` 使用 `wkt`、`esri_wkt`、`proj4` 或 `projjson`。

子项身份及授权读取见[容器与切片](#containerinfoprovider--containerchildresolver)。

### Content Reader

content reader 返回平台可继续组装的数据，不直接负责展示协议或最终 attributes。常见结果是 table rows、document text、media thumbnail、container child sample、graph sample 和 binary fragment。

`raw_content`、`range_content`、预签名 URL 和下载由 engine/contentio/fetcher 负责，不能写入 descriptor 或 plugin registry。Manager DTO、`preview_material` 和 renderer 也属于 Manager/Frontend。GeoJSON 对象预览可返回 `content.kind=json`、`preview_material=geojson`、`frontend_renderer=map`，但不能因为 `data_type=table` 改成通用表格材料。

合理链路为：Manager/Transfer/Meta 构造读取抽象，provider/reader 解码并返回 facts 或内容，调用方按自身边界组装。FormatPlugin 不得根据 engine id 读取文件，不得返回 Manager DTO。

### Transfer

按[表格布局](#table-info--sample--reader--writer-provider)分别发现批量读写、组成和提交能力。容器可用单文件 `TableWriterProvider` 写一张表或图层，输出仍是容器。空间写出与失败条件见 [Transfer 边界](#transfer-边界)。

## 能力诊断快照

`ListFormatCapabilitySnapshots()` 由 descriptor 与当前已注册 plugin 接口临时派生，只用于诊断。`descriptor` 只应包含身份、默认 data type、layout 和识别规则，`implementations` 只反映实际已注册接口。业务调用方直接查询具体 provider/reader/writer，不把快照当成产品能力清单。

未知非文本对象继续使用内置 `unknown` format 的 `BinaryContentReader`，不得新增普通 `binary` format。DOCX/PPTX 当前已有 `DocumentTextReader`，WPS 当前只有 document 静态身份和 raw/content 通道，不能把声明支持写成已完成后端文本解析。

## 旧 FileMetadataExtractor 退出说明

早期 `FileMetadataExtractor` 混合 storage、type info、format info、capabilities 和内容数据，已从 `common/format` 删除。新增格式不得恢复同类注册表。当前统一路径是：通用元数据进入对应 info provider，格式私有事实进入 `FormatInfoProvider`，样本/文本/缩略图/raw/range 进入 content reader 或 reader provider，Meta 仅编排结果并写入标准 attributes 分区。

## Info Provider 与 Content Reader

| 能力 | 责任 | 示例 |
|---|---|---|
| info provider | 对应 data type 的元数据 | `TableInfoProvider`、`DocumentInfoProvider`、`MediaInfoProvider`、`ContainerInfoProvider`、`Model3DInfoProvider`、`PointCloudInfoProvider`、`GaussianSplatInfoProvider` |
| sample/text reader | 预览、探查和轻量片段 | `TableSampleReader`、`DocumentTextReader`、thumbnail/binary reader |
| continuous reader | 全量批量读 | `TableReaderProvider`、`MultiTableReaderProvider`、`ScopeTableReaderProvider` |
| writer provider | 全量批量写 | `TableWriterProvider`、`MultiTableWriterProvider`、`ScopeTableWriterProvider` |
| runtime-bound factory | 绑定已授权 runtime 与 access plan | media/container/scope provider factory |

### Table Info / Sample / Reader / Writer Provider

表格能力按消费意图拆分：

- `TableInfoProvider` 返回表结构和字段元数据，空间事实、访问索引、格式私有事实以同级 describe result 返回。
- `TableSampleReader` 只用于分页或采样预览，不得冒充 Transfer 全量读取。
- `TableReaderProvider`/`TableWriterProvider` 处理单资源连续读写。
- `MultiTableInfoProvider`、`MultiTableSampleReader`、`MultiTableReaderProvider`、`MultiTableWriterProvider` 处理 Shapefile 等 multi ref。
- `ScopeTableInfoProvider`、`ScopeTableSampleReader`、`ScopeTableReaderProvider`、`ScopeTableWriterProvider` 处理 dataset、FileGDB 等 whole scope。scope writer 负责整个 scope 的创建、关闭、失败清理和提交。
- `RuntimeMediaInfoProviderFactory`、`RuntimeContainerInfoProviderFactory`、`RuntimeTableProviderFactory` 和 `RuntimeScopeTableProviderFactory` 只声明并绑定 direct 算子、Runtime Instance、Tenant 和 source/target-only access plan。factory 不是可执行 reader/writer，不持有全局凭据，也不授予访问权限。

Transfer 按 layout 选择入口：

| layout | 读/写入口 | 关键边界 |
|---|---|---|
| `single` | `TableReaderProvider` / `TableWriterProvider` | 通过 contentio Reader/Writer 处理单 file/object |
| `multi` | `MultiTableReaderProvider` / `MultiTableWriterProvider` | 必须显式传 `[]format.RelatedRef`，优先使用 Meta 已确认 refs |
| `whole` | `ScopeTableReaderProvider` / `ScopeTableWriterProvider` | 从已确认 scope ref 读取或整体提交目录 |

字段选择使用 `field_selection`，是通用 table 读取语义，不属于某个格式私有能力。只做元数据/预览的格式可以只提供 Describe/Sample，不需要实现 WriteSession。

### Checkpoint / Resume 契约

checkpoint/resume 是批量执行恢复契约，不是 sample offset 或行号分页。provider 产生和解释不透明 `common/resume.Marker`，Transfer 只保存、回传并检查任务语义。

- `resume_marker` 必须可 JSON 序列化，并由 provider 解释。
- `position_unit` 仅用于能力说明，`read_position` 表示稳定读到的位置，`commit_position` 表示稳定写入的位置。
- provider 必须返回 `fingerprint`，资源、schema、refs 或读取选项变化时拒绝恢复。
- reader 通过 `ParseOptions.ResumeMarker`，writer 通过 `WriteOptions.ResumeMarker` 消费 marker。未实现时必须显式返回 unsupported，不能静默从头读或覆盖写。
- writer 只有证明目标提交边界幂等时才能支持恢复。multi ref writer 不能只恢复某个 ref 的局部状态。
- `checkpoint_offset` 只是观测进度，不能替代 provider marker。

### DocumentInfoProvider / DocumentTextReader

面向 PDF、Word、Markdown、纯文本、富文本对象等 document item。`DocumentInfoProvider` 返回文档元信息和页码/范围上下文，`DocumentTextReader` 返回正文片段。MongoDB collection 等动态 schema 记录集合不在此边界。DOCX/PPTX 可通过内置 reader 提取片段，WPS 不声明后端文本解析，raw 文件继续由 engine/contentio 提供。OCR、摘要、脱敏和导出需另立 extraction 能力，不能把正文塞进 `DocumentInfo`。

### BinaryContentReader

`unknown` 是内置 format identity 和默认 data type。`BinaryContentReader` 接受调用方的 `io.Reader`，按 limit 返回字节片段及截断状态。它不做文本判断，不生成 `type_info.binary`，不新增 binary data type。文本必须先识别为 `format=text` 并走 `DocumentTextReader`。

### MediaInfoProvider

面向图片、音频、视频等 media item，返回 kind、MIME、尺寸、时长、编码、色彩和大小等已确认事实，可返回同级 `SpatialInfo`。缩略图、raw/range content、流式 URL 由其他 content/engine 能力表达。EXIF、codec、帧率、采样率、码率和轨道数等细粒度事实进入受控 `format_info` 或 extraction capability，不扩展 `MediaInfo`。

### Model3DInfoProvider

面向 GLB/glTF、OBJ、STL、OSGB、3D Tiles、IFC/Revit 等，统一为 `data_type=model_3d`，通过 `ModelKind`、format、layout 和 capabilities 区分 mesh、倾斜摄影、BIM、分块场景。返回节点、mesh、顶点、面、材质、纹理、动画、LOD、包围盒、单位和 up axis，可同级返回 `SpatialInfo` 和格式私有摘要。原始模型、渲染协议、缩略图、转换产物、派生瓦片和构件查询结果不写入 `Model3DInfo`。

### PointCloudInfoProvider

面向 LAS/LAZ/COPC、PCD、点云 PLY、EPT/Potree、E57 等，统一为 `data_type=point_cloud`。返回点数、点格式、维度、包围盒、scale/offset 以及颜色、intensity、classification 能力，可同级返回空间事实和格式私有 header/VLR/hierarchy/manifest 摘要。点样本、抽稀点集、LOD tile 和渲染协议走 content/preview 产物，不能因为记录可展开为 x/y/z 列而归为 table。

### GaussianSplatInfoProvider

面向 3D Gaussian Splatting PLY、`.splat`、`.ksplat`、`.spz`，统一为 `data_type=gaussian_splat`。返回 representation、基元数量、opacity/scale/rotation/spherical harmonics 能力、球谐阶数和可选空间事实、格式私有摘要。禁止按点云或网格模型处理，基元内容、排序、渲染及派生产物不写入类型信息。

- `bounds_3d` 仅限精确范围。大规模 PLY／SPLAT 不全扫正文求范围，在一次 `DescribeGaussianSplat` 中用顺序流与可选 Range、ref、大小返回 `sampled_bounds_3d`、`sampled_bounds_method` 和 `sampled_bounds_sample_count`。采样仅供初始定位，禁用于空间检索、治理和精确判断。
- PLY 保留完整流的原生 `io.ReaderAt`／`io.Seeker`。按完整资源起点定位，不动顺序游标，前缀流不得冒充。仅无原生能力时由 contentio 适配 RangeReader，原生失败不得切换路径。NFS 复用句柄，不逐点解析路径，打开方关闭，不跨任务缓存或影响写提交。
- Meta 只按实际范围字节与正字节读取次数计进度，不计顺序头部。保持采样数、位置和取消语义。

### ContainerInfoProvider / ContainerChildResolver

目录、归档包、工作簿和 SQLite／GeoPackage 父项只保存一层轻量索引、默认入口和统计。选中后按需读取完整字段、样本或嵌套容器。MongoDB collection 不走容器接口。

- `child_name` 定位本层对象，`ref_path` 仅定位 multi 成员，`nested_child_path` 仅定位容器子项内的相对路径。
- 调用方提供父 Reader／Ref，`ContainerChildResolver` 不连接引擎。ZIP entry、目录文件返回独立 Reader／Ref，按子格式读。sheet、表或图层复用父资源和定位参数，按父格式读。
- [网格切片](../../common/format/container_slice.go)用 `GridSliceSelection`／`GridSliceResult`，不新建类型或 DataItem。父级仅存变量名、原生类型、维序／大小及有限属性。`RuntimeContainerSliceProviderFactory` 复用容器绑定，`ContainerSliceReader` 按同一授权来源计划读指定变量的有界二维窗口，完整属性、数值和掩膜不回填父项。NetCDF 的 `value_mode=raw_storage`，GRIB 为 `decoded_native_units`，仅解码打包值，不换单位或经度。
- 回执须匹配来源版本、变量、选择、值模式及数值和有效掩膜的形状。普通窗口每边至多 128、总计至多 4096 格。NetCDF 剖面单独按原始深度和经纬度索引校验，禁止混用矩形参数。
- 批读另须 `ContainerSliceBatchReader`。同变量、同来源计划按顺序读 2–9 窗、合计至多 12288 格，超过 4 窗只允许通过 `isGlobeRestore` 校验的组合。单窗可读不证明支持批读。

### EngineCatalogFactsProvider / GraphSampleProvider

面向引擎原生图的结构描述和轻量样本。`EngineCatalogFacts.Graph` 进入 `datatype.GraphInfo`，样本只用于预览，不作为 Meta 主事实。provider 必须返回业务图视图，过滤插件、扩展、索引和空间实现的内部节点/关系，不把 Neo4j Spatial、R-tree 等实现规则写入通用 graph facts。`GraphSampleFilter` 的 label set 是采样执行条件，不写入持久化 schema。按节点或关系形状取样，主事实为 `NodeShapes`、`RelationshipShapes`、`Patterns` 与统计。样本不代替 `GraphQueryProvider`。

## Provider 输入边界

provider 输入保持轻量，只接收：

- 已确认的资源定位或引擎原生对象定位。
- 所需的 `item`、`type_info`、`format_info`、`capabilities` 片段。
- 分页、字段选择、采样大小、目标格式选项等调用参数。

provider 不重新推断 format、layout、sibling、完整 engine 模型或权限。权限和凭据由上层在创建读取抽象时核实。

## 读取入口边界

Meta、Manager 或 Transfer 先根据 engine capability 构造 `io.Reader`/`contentio.Reader` 或 runtime-bound provider，format 再解码并返回事实、样本或 `DataBatch`。连接、凭据、权限、重试、审计和对象枚举留在 engine 层，编码/解码留在 format 层。受控 Runtime 使用 `addp.workflow.access-plan/v1` 绑定已选 Runtime Instance，不能在全局 plugin 中硬编码 Runtime URL、engine id、存储凭据或本地命令。

绑定按当前 Tenant、实例与 direct 算子核验。媒体和容器检查使用只读来源计划，单表和范围读写分别绑定来源或目标。缺实例时不得按工厂注册推断可执行。

## Manager 结果组装边界

FormatPlugin 提供格式事实或记录样本，info provider/content reader 提供平台语义，Manager service 负责前端 DTO。新增 DTO 字段应向 provider、reader 或 engine/format provider 提需求，不能把 Manager DTO 下沉为 format 公共模型。`preview_material`、renderer、下载 URL 和页面状态都属于 Manager/Frontend。

## Transfer 边界

Transfer 按引擎连接及原生能力、endpoint 表示、类型、布局和实际 Provider 规划读写，不按引擎名或源目标组合开白名单。格式 writer 负责编码，Engine 负责存储提交。须分别核对列举、分区、组成、seek／恢复、原子性、并行写、schema 和空间事实来源。

| 操作 | 选择与失败边界 |
| --- | --- |
| 几何编码 | 两端只声明读写能力，不设 `PreferredTransferEncoding`。两端均声明相同原生编码且无转换、Python 或中间算子时可直通，如 `shapefile_shape`。跨格式、跨引擎或进入公共空间处理优先 EWKB。原生目标按字段、空间事实与实际值核验，不支持须报错。 |
| 纯编码转换 | 只能采用 `common/spatial` 已声明的转换，不改坐标、CRS、字段或行数。主路径尚无独立 `geometry_encoding_convert`，优先直接匹配 EWKB，无可用路径则规划失败。 |
| 坐标重投影 | `SpatialEncodingCapability.RequiredWriteCRS` 为空即不强制，固定目标须真实转换。可按 `table_spatial_encoding.read_transform=true` 在源侧执行，或走仅接受 Arrow + EWKB 的 `vector_reproject`。同步更新批次及目标 CRS，清除未重算的源范围、空间索引状态及名称。 |
| GeoJSON | 规划 `geometry_target_srid=4326`，源 CRS 不明或缺必需转换时拒绝。writer 不转坐标、不写旧 `crs`，显式非 4326 必须失败。 |
| Shapefile | 按拓扑与 Dimension 写原生形态，维度 ≥3 选 PointZ、PolyLineZ、PolygonZ 或 MultiPointZ，不以 M 冒充 Z。`crs_definition` 只接受 WKT、ESRI WKT、proj4 定义文本，禁止裸 EPSG ID。 |

**CRS 定义序列化。** 定义与 `crs_ref` 分存，`SpatialInfo.CRSDefinitions` 支持 wkt、esri_wkt、proj4、projjson。由 `CRSDefinitionWriteRequirementProvider` 按引用与编码提出需求。无需求表示当前事实满足要求。GeoParquet 通过 PROJJSON 往返，CRS84、按 x/y 写出的 EPSG:4326、未知 CRS 均免转换，其他已知 CRS 缺匹配定义才申请。

完成源结构变换后、创建 writer 前，按唯一 `crs_ref` 各调用一次 GeoPython `crs_to_projjson`。只更新本次执行副本，不覆盖源和 Meta，不改身份、坐标、字段、范围或索引。EPSG 仅用 Runtime 固定本地 PROJ 库，禁止联网。`ADDP:CRS:<sha256>` 须有原定义，结果顶层 ID 保留 `authority=ADDP` 和 `code=CRS:<sha256>`。Runtime 不可用、缺定义、身份冲突或编码错误均失败，禁止省略已知 CRS、写 null 或回退私有参数。

格式能力、实际绑定和授权读写须分别取证。未知格式、未支持能力和确定性解析失败不得混用。

## 设计约束

1. `common/format` 不放 item resolver，不决定最终 layout、claims、exclusive 或 `meta_item.full_name`。
2. provider 只接收已确认定位、必要属性片段和调用参数，不重复做资源发现和权限裁决。
3. FormatPlugin、info provider、content reader 不按 `engine_id` 反向构造 engine reader。
4. Manager DTO、前端 renderer、下载协议和页面状态不进入 format 层。
5. 静态声明、当前进程实现、实际验证范围必须分开写，unknown、unsupported、definitive parse failure 不能互相替代。
6. GeoJSON 是独立 `format=geojson`，默认 `data_type=table`、`layout=single`，空间事实仍写入 `capabilities.spatial`。

## 后续空间格式专题

空间公共模型已收敛为 `FieldType=geometry` 加 `datatype.GeometryType`。后续格式先补 native geometry、CRS 定义和标准 GeometryType 映射，再接读写链路。待办包括：

1. 细化 GeoPackage、SpatiaLite、MySQL 的混合拓扑、SRID 和 CRS 定义文本映射。
2. 补 Shapefile → PostGIS → Shapefile/GeoJSON 的端到端转换样例。
3. 新格式不得把精确拓扑重新塞入 `FieldType`，也不得为绕过类型不匹配而默认降级为 `Geometry`。
