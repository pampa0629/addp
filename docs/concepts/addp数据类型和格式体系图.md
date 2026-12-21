# ADDP 数据类型和格式体系图

本文从概念层说明 ADDP 的数据类型、文件格式、格式插件和横切能力。数据项、资源链条和模块职责边界见 [ADDP 数据项体系图](addp数据项体系图.md)。

## 核心结论

`data_type` 决定如何理解与处理数据项，`format` 描述编码。两者多对多。例如 `table` 可由 CSV、Parquet、Shapefile 或 JSON 记录集合承载，JSON 也可表示文档。引擎原生表、动态 schema 集合和图可无文件格式，仍须有数据类型。

## 数据类型

数据特征、读取、处理与治理相近的数据项共用同一类型及类型信息。模块不得按展示或读写方式另立类型。`common/datatype/data_type.go` 定义 10 种具体类型及 `unknown`。

| 数据类型 | 含义 | 典型处理方式 |
|---|---|---|
| `table` | 有字段、行列或可推断字段的结构化数据 | 字段信息、表格样本、批量读写、统计分析 |
| `document` | 以阅读、解析和全文提取为主的数据 | 文档信息、文本片段、全文索引、摘要 |
| `media` | 图片、视频、音频等可感知媒体内容 | 媒体信息、原始内容、缩略图、播放、转码 |
| `container` | 内部包含子对象或子资源的数据 | 内部对象枚举、默认入口、子对象读取 |
| `graph` | 节点、边、关系结构的数据 | 图结构信息、关系查询、子图样本 |
| `key_value` | 按原始键定位值的键值数据集 | 游标浏览键、实时原生值预览；不推断统一表结构 |
| `cad` | 保留 CAD 图层、块、布局、标注等设计图纸原生语义的数据 | 图纸结构摘要、专业渲染、原文件传输、显式 CAD→GIS 导入 |
| `model_3d` | 三维空间对象、网格、场景、构件或倾斜摄影模型 | 模型结构信息、三维预览、空间定位、LOD 或构件摘要 |
| `point_cloud` | 三维点集合及其点属性、空间范围和抽样结构 | 点云信息、抽样预览、空间定位、LOD / 分块读取 |
| `gaussian_splat` | 三维高斯泼溅场景数据 | 高斯基元信息、高斯泼溅预览、压缩或派生 splat 产物 |
| `unknown` | 暂未识别或暂不接入的数据 | 基础存储信息、原始内容或下载 |

### 当前支持汇总

按[内置插件](../../common/format/builtin/init.go)的 `Descriptor()` 默认类型归类，JSON、PLY 另列内容判定结果。变更时同步[内置格式总览](../spec/addp内置数据类型与文件格式规范.md#总览)的布局和限制。注册仅确认身份，扫描、预览、读写须核对应 Provider、Reader、Writer 及专题契约。Excel、GeoTIFF、GeoParquet、JSON Lines 分别用 `excel`、`tiff`、`parquet`、`json`。

表中仅列来源示例。文件与对象引擎提供存储，类型由格式识别、Provider 与扫描确认。GeoPython、Spark、Math Workflow 及 Jupyter 等计算或脚本引擎不列作原生存储。

| 数据类型 | 原生 / 承载引擎示例 | 当前内置格式与容器 child | 说明 |
|---|---|---|---|
| `table` | 原生表格引擎：PostgreSQL、MySQL、Doris、ClickHouse、Spark SQL。动态 schema 引擎：MongoDB collection。文件 / 对象承载：NFS、S3、MinIO。 | `csv`、`tsv`、`geojson`、`shapefile`、`parquet`、`iceberg`、`feather`、`orc`、`avro`；严格记录集合型 `json` / JSON Lines 按内容归为 table。容器 child 可归一为 table：Excel sheet、SQLite / GeoPackage / UDBX 内部表、FileGDB / PGeo 内部 feature class / table、KML / GML / TopoJSON 图层、ZIP 内部表格文件。 | 表格数据可以来自引擎原生 catalog leaf，也可以来自文件格式。空间语义通过 `capabilities.spatial` 表达，不新增空间表 data type。Feather V2 与 Arrow IPC file 使用同一 `feather` 身份，当前只读，不支持 Feather V1 或 IPC stream。 |
| `key_value` | 原生键值引擎：Redis 的已连接逻辑数据库。 | 不定义 Redis 文件格式。 | keyspace 是数据项，key/value 是实时内容；原生值结构不扩展为独立 datatype。 |
| `document` | 文件 / 对象承载：NFS、S3、MinIO。当前没有专用原生 document catalog 引擎。 | `pdf`、`doc`、`docx`、`rtf`、`pptx`、`wps`、`text`、`markdown`、`html`、`xml`、`smwu`、默认文档型 `json`。ZIP 内部文档文件可作为 container child 被识别。 | MongoDB query 可以返回 document 形态结果，但 MongoDB collection data item 在当前语义中仍按动态 schema 记录集合归为 `table`。 |
| `media` | 文件 / 对象承载：NFS、S3、MinIO。当前没有专用原生 media catalog 引擎。 | 图片：`image`、`jpeg`、`png`、`gif`、`tiff`、`webp`、`bmp`、`svg`、`avif`、`heic`。栅格：`img`、`jpeg2000`、`envi`、`grd`。地图数据集：`pmtiles`、`raster_mosaic`。视频：`video`、`mp4`、`mov`、`mkv`、`avi`、`webm`。音频：`audio`、`mp3`、`wav`、`flac`、`aac`、`ogg`。ZIP 内部媒体文件可作为 container child 被识别。 | ENVI 为数据文件与头文件组成的双文件 item；GRD 限 Surfer 7 / 6 Binary / 6 ASCII 数值网格。SVG / AVIF / HEIC 及音视频当前仅注册静态格式身份，不能据此推断 Go 元信息解析能力。`pmtiles` 为 PMTiles v3 矢量瓦片归档；`raster_mosaic` 为 manifest 声明的 whole-scope 栅格镶嵌数据集。 |
| `container` | 文件 / 对象承载：NFS、S3、MinIO。当前没有专用原生 container catalog 引擎；目录、prefix、bucket 只是 catalog / storage 形态，不是 `container` data type。 | `excel`、`sqlite`、`geopackage`、`udb`、`udbx`、`access`、`filegdb`、`pgeo`、`kml`、`kmz`、`gml`、`topojson`、`netcdf`、`grib`、`zip`。 | 容器 item 先记录轻量 children；child 按内容具有 table、media 等语义，不改变父容器身份。Access 当前只有识别声明，深扫确认 PGeo 后才沿 PGeo 只读链路读取；UDBX 不承诺完整 SuperMap 空间语义。NetCDF 为变量数组容器，GRIB 当前限 GRIB2 消息容器，二者提供有界网格切片。JSON 尚无容器信息 provider，不计入当前 container 格式。 |
| `graph` | 原生图引擎：Neo4j。 | 当前没有内置 graph 文件格式 descriptor。 | RDF、GraphML、GEXF、图结构 JSON 仍是概念层典型来源；进入内置主线前需要先补 format descriptor、provider 和扫描规则。 |
| `cad` | 文件 / 对象承载：NFS、S3、MinIO；Meta deep scan 直接读取文件头识别格式与版本，Manager 预览在浏览器使用 LibreDWG Worker/WASM 与 WebGL。 | 当前内置：`dwg`、`dxf`。 | DWG、DXF 源 item 保留 CAD 语义，不因 entity 可投影为记录而归为 `table`。扫描和预览都不依赖 SuperMap；CAD→GIS 输出是新的 `table + capabilities.spatial` item。 |
| `model_3d` | 文件 / 对象承载：NFS、S3、MinIO。当前没有专用原生三维模型 catalog 引擎。 | `glb`、`gltf`、`obj`、`stl`、`fbx`、`dae`、`3ds`、`sgm`、`skp`、`max`、`ifc`、网格型 `ply`、`osgb`、`osgb_scene`、`s3m`、`3dtiles`。 | 网格场景、倾斜摄影、BIM、分块场景等子形态由 `type_info.model_3d.model_kind` 表达，不新增平行 data type。SGM、SKP、MAX 的 Common plugin 当前仅注册静态身份，Manager 的受控 Runtime 转换能力另由专题限定。Develop 可将 OSGB scene 生成业务 S3M / 3D Tiles item；Manager 可将同一源分别生成 infra 快显结果。 |
| `point_cloud` | 文件 / 对象承载：NFS、S3、MinIO。当前没有专用原生点云 catalog 引擎。 | `las`、`laz`、`copc`、`e57`、`pcd`、`xyz`、`ept`；点云型 `ply` 按内容归类。 | 点云即使可被展开为 x/y/z 等列，也不默认归为 `table`；点数、点格式、维度、三维包围盒、scale / offset 等进入 `type_info.point_cloud`，空间参考进入 `capabilities.spatial`。 |
| `gaussian_splat` | 文件 / 对象承载：NFS、S3、MinIO。当前没有专用原生高斯泼溅 catalog 引擎。 | `splat`、`ksplat`；3DGS 型 `ply` 按内容归类，含受支持的 SuperSplat 压缩 PLY。 | 高斯泼溅虽然通常由 PLY vertex 或 splat record 承载，但每条记录表示可渲染高斯基元，不是普通点云采样点；尺度、旋转、不透明度、球谐颜色等进入 `type_info.gaussian_splat`，格式私有事实进入 `format_info.<format>`。 |
| `unknown` | 文件 / 对象承载：NFS、S3、MinIO；其他存储扫描中无法判断内容语义的叶子也可落为 `unknown`。 | `unknown`、`mongodb_extended_jsonl`。 | `unknown` format 提供原始二进制兜底。`mongodb_extended_jsonl` 是 MongoDB Canonical Extended JSON Lines 的专用导出编码身份，descriptor 默认 data type 为 unknown，当前不提供通用 table / document reader 或 writer；这不改变源 MongoDB collection 的 table 语义。 |

[KMZ](../spec/builtin-formats/表格与矢量交换.md#kmz-单主文件只读) 已注册为单文件容器，只读自包含归档，唯一成员须为根目录 KML 文件。RDF、GraphML、GEXF、Revit RVT、3MX、SLPK、Potree、SPZ、RAR 和 TAR 仅作示例或后续方向。`postgres`、`mysql` 常量也不代表已注册文件格式。

### table

按行列消费的 CSV、TSV 和记录型 JSON 归 `table`。MongoDB collection 是动态 schema 的 JSON/BSON 记录集合，保留引擎原生术语。Iceberg REST Catalog 表同属原生表。

- JSON 默认 `document`，只将严格记录集合（顶层对象数组、JSON Lines）识别为表。不得按 `{"data":[...]}` 或 `{"rows":[...]}` 猜测。`FeatureCollection.features` 由独立 `geojson` 格式处理。
- JSON／GeoJSON 实际记录含 GeoJSON geometry 或字段可严格解析为 WKB／EWKB 时，才附 `capabilities.spatial`，供 Manager 叠加空间展示。

### document

以阅读、正文提取和片段检索为主，含配置、嵌套 JSON 或单条阅读型记录。分类不保证后端能解析全文。DOC、DOCX、RTF、WPS 各保留格式身份，Manager 可只供原件或 Range，由浏览器 Office renderer 统一解释。旧 DOC、WPS 和 RTF 仅承诺正文可读。

### media

图片、视频和音频以媒体信息区分。容器、编码与横切能力分层。音视频编码、帧率、采样率、码率和轨道数暂不作主事实。GeoTIFF 与 GPS 图片另记空间能力。栅格镶嵌由 manifest、index、leaf COG 和 overview COG 组成。

### container

`container` 表示子对象关系，外层通常仍是单资源（如 Excel、SQLite、GeoPackage、ZIP），内部对象记为 child 摘要。

### graph

图以整体为查询、采样、预览与治理单元。原生图通常无需文件解码。Neo4j label、relationship type、RDF class 和推断的结构簇供 Manager 或 Graph 展示与筛选，不另设类型。

类型信息只记节点与关系形状、连接模式、属性和计数。节点样本、路径探索、算法结果及组件数据归读取、查询或 Graph。

### cad

`cad` 表示需要保留图层、块、布局、文字、标注、线型和外部引用等 CAD 原生组织语义的设计图纸。当前内置 `format=dwg|dxf`，只承诺二维图纸。

CAD entity 可在查询界面投影为行，也可经显式导入转换为 GIS Geometry，但源 DWG、DXF 仍是 `data_type=cad`。`cad.import` 的输出是新的 `data_type=table + capabilities.spatial` item，不覆盖或改写源 item。

### model_3d

网格、倾斜摄影、BIM 和分块场景由 `type_info.model_3d.model_kind` 区分，建议值 `mesh_scene`、`photogrammetry_scene`、`bim_model`、`tiled_scene`、`generic`。格式组织、构件、LOD、纹理与空间参考按布局、格式私有信息、类型摘要和空间能力分层，示例见[文件格式](#文件格式)。

Manager 根据入库项和标准 attributes 选择原内容或派生预览。转换产物、缩略图、瓦片和构件查询结果不得写入类型摘要。

### point_cloud

点云以抽样、三维预览、空间范围、点属性、LOD 和分块读取为主。可展开成坐标、强度或分类列的文本点云（如 XYZ、PTS、PTX）仍按点云理解。属性摘要进 `type_info.point_cloud` 或 `capabilities.statistics`，真实样本、抽稀点集和瓦片归内容读取或 Manager 派生，不写 attributes。

### gaussian_splat

高斯基元具备尺度、旋转、不透明度与视角相关颜色，使用专用渲染，既不作普通采样点，也不转 mesh／GLB。`format=ply` 按 header 分三类。

- `element face` 数量大于 0：`data_type=model_3d`，`format=ply`，`format_info.ply.layout=mesh`。
- 没有 face，且具备受支持的传统 3DGS 属性组合，或 SuperSplat 压缩 PLY 的 `chunk` element 与 `packed_position` / `packed_rotation` / `packed_scale` / `packed_color` vertex 属性：`data_type=gaussian_splat`，`format=ply`，`format_info.ply.layout=gaussian_splat`；完整判定规则见 [PLY 专题](../spec/builtin-formats/PLY与高斯泼溅.md#ply)。
- 没有 face，且不满足高斯泼溅字段组合：`data_type=point_cloud`，`format=ply`，`format_info.ply.layout=point_cloud`。

`.splat` 和 `.ksplat` 单文件按格式身份归为 `data_type=gaussian_splat`、`format=splat|ksplat`，复用高斯泼溅预览路线。

### unknown

未识别或暂未接入的项保留 `data_type=unknown`，可管理、检索、按权限下载和重新扫描。文件、对象、目录、bucket、prefix 和 root 归 catalog／storage，路径、名称、大小、MIME、etag、hash、last_modified 沿用标准字段，禁设 `data_type=file` 或 `type_info.file`。

## 文件格式

完整清单见[当前支持汇总](#当前支持汇总)。下表按 `format` 对照 `data_type` 与 `layout`，同一类型可有不同组成。

| 格式 | 类型／布局 | 组成或能力边界 |
|---|---|---|
| `shapefile`、`geojson` | table／multi、single | 前者具备空间能力，后者按实际几何判定。 |
| `tiff`（GeoTIFF）、`pmtiles` | media／single | 均具空间能力。矢量瓦片集 v3 header、层级和压缩进 `format_info.pmtiles`。 |
| `raster_mosaic` | media／whole | 空间镶嵌数据集。 |
| `excel`、`iceberg` | container、table／均 single | 工作簿与 Iceberg REST Catalog 原生表分别识别。 |
| `glb`、`obj`、`stl`、`fbx` | model_3d／single | 后三者为 mesh_scene，均可生成 GLB 快显。 |
| `gltf` | model_3d／multi | 主引用为 .gltf manifest，只收 `buffers[].uri`、`images[].uri` 命中的本地相对资源。 |
| `ifc` | model_3d／single | bim_model。Meta 识别并提取轻量摘要，`model3d_workflow.ifc_to_glb` 生成快显。 |
| `ply`、`splat`、`ksplat` | single | PLY 依[头部判据](#gaussian_splat)区分网格、点云与高斯，SPLAT 和 KSPLAT 固定为高斯。 |
| `3dtiles`、`s3m` | model_3d／whole | tiled_scene。前者以 `tileset.json` 为 manifest，1.0／1.1 进 `format_info.3dtiles`。ADDP 的 S3M 产物以 `config/scene.scp` 为 manifest，XML SCP + .s3m 与 JSON SCP + .s3mb 分记 `format_info.s3m.manifest_encoding` 和 `tile_extension`。 |
| `osgb`、`osgb_scene` | model_3d／single、whole | 单文件转 GLB 快显，倾斜摄影场景由 `metadata.xml` 和 `Data/` 组成。 |
| `las`、`laz`、`copc` | point_cloud／single | LAS／LAZ 的 CRS 和范围进空间能力。COPC 为分块点云，点数、bounds、scale／offset 进类型摘要，profile、压缩和 Info VLR 进 `format_info.copc`。 |
| `e57`、`pcd`、`xyz` | point_cloud／single | E57 读 header 与预算内 XML 形成多站摘要。PCD 的 fields、points、宽高及编码进点云摘要与 `format_info.pcd`。XYZ 无标准头，仅预算内采样。 |
| `ept` | point_cloud／whole | scope Provider 依据 `ept.json` 写 manifest 级 `type_info.point_cloud`、`format_info.ept` 及可解析空间能力。 |

## 类型信息与格式信息

`xxx info` 是对应数据类型的通用元数据。每个 data type 只有一类通用 type info：

| 数据类型 | 类型信息示例 |
|---|---|
| `table` | 字段列表、字段类型、主键、行数、大小、表级原生摘要 |
| `document` | 标题、语言、编码、页数、字数、大小 |
| `media` | 媒体种类、MIME、宽高、时长、编码、颜色空间 |
| `container` | child 数量、默认 child、child 轻量摘要、child refs |
| `graph` | node shapes、relationship shapes、连接模式、属性结构、节点数、关系数 |
| `model_3d` | model_kind、mesh / node / material / texture / animation 数量、LOD 数量、三维包围盒、单位、up axis |
| `point_cloud` | point_cloud_kind、点数、点格式、维度列表、三维包围盒、scale / offset、颜色 / intensity / classification 能力 |
| `gaussian_splat` | representation、splat_count、opacity / scale / rotation / spherical harmonics 能力、三维包围盒 |

格式、引擎和扫描只提供事实。下表列格式私有信息，与类型摘要分别存放。

| 文件格式 | 格式信息示例 |
|---|---|
| `csv` | delimiter、encoding、has_header、quote_char |
| `shapefile` | base_name、ref_extensions、has_prj、shape_type、dbf_version |
| `json` | structure、encoding、对象层级摘要 |
| `geojson` | structure、feature_count、properties、geometry_types、bbox、crs |
| `sqlite` | sqlite_version、table_count、tables |
| `zip` | compression_method、entry_count、encrypted |
| `ifc` | schema identifiers、schema version、entity count、entity type counts |

样本、原文、缩略图、视频流或原始字节由 content reader、sample reader、query provider 或业务模块提供，不写类型摘要。稀疏行索引等只加速定位，单列为 `access_index`。

## 格式能力

格式插件声明身份与探测、single／multi／whole 布局、主引用、相关引用和 manifest。按实现提供类型与格式信息、样本、文本片段、缩略图、原件和范围读取、横切候选事实，以及 Transfer 批量读写、相关引用写入和提交边界。

插件不构造引擎 Reader，不凭 `engine_id` 回访存储，不裁定最终数据项、不直接写 `meta_item.attributes`，也不返回 Manager 或前端专用协议。

## 格式身份与格式识别

- **Identity** 静态注册 ID、名称、默认类型与能力。
- **Detection** 根据文件名、MIME、magic bytes、内容签名、片段和引用上下文给出候选。Meta detector 结合布局与现场确认边界，单个 .shp、.dbf 或 .shx 不能证明 Shapefile 已归并。
- **Normalization** 归一已有字符串，未识别用 `unknown`，不得直接写裸后缀或未知字符串。

常规探测失败后，前缀有文本证据可用 `format=text`，缺证据保持 `unknown`。其余未知非文本只按原始字节兜底，不新增 binary 类型或格式。见 [Format Identity 与 Format Detection](../spec/addp数据类型与格式能力规范.md#format-identity-与-format-detection)。

## 横切能力

横切能力是不属于单一数据类型、也不属于单一文件格式，但会影响平台处理能力的附加语义。

| 横切能力 | 含义 |
|---|---|
| `spatial` | 空间字段、CRS、extent、geometry type、空间索引 |
| `temporal` | 时间字段、时间范围、时间粒度 |
| `statistics` | Meta scan、catalog、system table、格式头或结构推断获得的紧凑统计与采样过程事实；不承载 Manager 数据剖析结果 |
| `extraction` | OCR、文本提取、摘要、提取状态 |
| `semantic` | embedding、语义索引、向量表示 |
| `partitioning` | 分区字段、分区范围、分区样例 |
| `indexing` | 空间索引、全文索引、向量索引等能力描述 |

例如 PostGIS 表、Shapefile、GeoTIFF 和栅格镶嵌共用 `capabilities.spatial`，保留各自类型，不把空间能力写成格式私有字段。

## attributes 分层

基于上述概念，data item attributes 分层表达。具体 JSON 字段和写入规则见元数据 attributes 规范。

| 分区 | 回答的问题 | 示例 |
|---|---|---|
| `storage` | 这个 item 在引擎侧的存储和访问属性是什么 | bucket、path、physical_path、size、etag、content_type |
| `item` | 这个 data item 的核心语义是什么 | layout、data_type、format、refs、scope_exclusive |
| `type_info` | 对应数据类型的通用元数据是什么 | table fields、media width/height、document page_count、container children |
| `format_info` | 对应文件、容器或格式解析层面的私有信息是什么 | CSV encoding、Shapefile refs、SQLite version |
| `access_index` | 面向内容读取的通用访问索引是什么 | table sparse_row_index |
| `capabilities` | 这个 item 有哪些横切能力 | spatial、temporal、statistics、extraction |

`meta_item` 表字段仍是 item 身份和归属的事实源。attributes 不重复保存 `id`、`tenant_id`、`engine_id`、`node_id`、`name`、`full_name`、`fingerprint` 等表字段。

文件 / 对象 / 目录没有独立的 file type info；基础事实属于 storage，内容语义属于对应 data type。

## 后续阅读

- [ADDP 术语表](addp术语表.md)
- [ADDP 数据项体系图](addp数据项体系图.md)
- [ADDP 数据项探测器规范](../spec/addp数据项探测器规范.md)
- [ADDP 数据类型与格式能力规范](../spec/addp数据类型与格式能力规范.md)
- [ADDP 内置数据类型与文件格式规范](../spec/addp内置数据类型与文件格式规范.md)
- [ADDP 数据类型与文件格式扩展指南](../spec/addp数据类型与文件格式扩展指南.md)
