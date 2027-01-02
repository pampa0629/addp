# ADDP 数据类型和格式体系图

本文定义 `data_type`、`format`、类型信息、格式私有信息与横切能力的归属。数据项、资源链条和模块职责见[ADDP 数据项体系图](addp数据项体系图.md)。实现细节和完整格式矩阵以[内置数据类型与文件格式规范](../spec/addp内置数据类型与文件格式规范.md)为准。

## 核心结论

`data_type` 表达处理语义，`format` 表达编码和组成，两者多对多。注册只确认身份，扫描、读取、预览和传输必须由对应 Provider、Reader、Writer 及专题契约确认。空间、时间、统计等能力使用 `capabilities`，不另造数据类型。

## 数据类型

平台定义 `table`、`document`、`media`、`container`、`graph`、`key_value`、`cad`、`model_3d`、`point_cloud`、`gaussian_splat` 与 `unknown`。典型边界如下。

| 类型 | 语义与主要消费 | 典型承载及独有约束 |
|---|---|---|
| `table` | 字段、行列、样本、批量读写和统计 | PostgreSQL、MySQL、Doris、ClickHouse、Spark SQL、MongoDB collection，以及 CSV、Parquet、Iceberg、Shapefile 等。记录型 JSON／JSON Lines 才归表。 |
| `document` | 阅读、正文提取、片段检索 | PDF、Office、文本、HTML、XML 和默认文档型 JSON。格式身份不等于全文解析能力。 |
| `media` | 图片、栅格、视频、音频和地图数据集 | 图片、GeoTIFF、IMG、JPEG2000、PMTiles、raster mosaic 以及音视频。栅格和地图能力需独立验证。 |
| `container` | 子对象枚举、默认入口和 child 读取 | Excel、SQLite、GeoPackage、UDB/UDBX、FileGDB、PGeo、KML/KMZ、NetCDF、GRIB、ZIP。child 按内容拥有自己的语义。 |
| `graph` | 节点、边、关系查询和子图样本 | Neo4j 为当前原生图引擎。RDF、GraphML、GEXF 等仍需独立 descriptor/provider 后才能列为内置能力。 |
| `key_value` | 按键浏览原生值 | Redis 逻辑数据库。key/value 不推断为统一表结构。 |
| `cad` | 保留图层、块、布局、标注和外部引用 | DWG、DXF 保留 CAD 身份。显式 CAD→GIS 导入产生新的空间表项，不覆盖源项。 |
| `model_3d` | 网格、BIM、倾斜摄影、构件与 LOD | GLB、GLTF、OBJ、STL、IFC、OSGB、S3M、3D Tiles 等。`model_kind` 区分 mesh、BIM、photogrammetry、tiled scene。 |
| `point_cloud` | 点属性、范围、抽样、LOD 和分块读取 | LAS/LAZ/COPC、E57、PCD、XYZ、EPT 及按内容识别的 PLY。即使可展开为坐标列仍保持点云语义。 |
| `gaussian_splat` | 高斯基元、专用渲染和派生产物 | SPLAT、KSPLAT 及满足头部判据的 PLY。尺度、旋转、不透明度和球谐颜色进入专用类型信息。 |
| `unknown` | 未识别项的管理、下载和重新扫描 | 保留存储事实和原始内容，不创建 `file` 类型。 |

### 当前支持汇总

完整格式和布局以[内置格式总览](../spec/addp内置数据类型与文件格式规范.md#总览)为准。文件／对象引擎提供存储，格式识别和 Meta 扫描确认类型。GeoPython、Spark、Math Workflow、Jupyter 等是计算或脚本引擎，不是原生存储类型。

- `table` 主要覆盖 `csv`、`tsv`、`geojson`、`shapefile`、`parquet`、`iceberg`、`feather`、`orc`、`avro`，以及严格记录集合 JSON。Excel sheet、SQLite/GeoPackage/UDBX 内表、FileGDB/PGeo feature class、KML/GML/TopoJSON 图层可作为 child。
- `document` 覆盖 `pdf`、`doc`、`docx`、`rtf`、`pptx`、`wps`、`text`、`markdown`、`html`、`xml` 和文档型 JSON。
- `media` 覆盖图片、`img`、`jpeg2000`、`envi`、`grd`、`pmtiles`、`raster_mosaic` 及音视频。ENVI 是双文件组成，GRD 当前限 Surfer 7／6 Binary／6 ASCII。
- `container` 覆盖 `excel`、`sqlite`、`geopackage`、`udb`、`udbx`、`access`、`filegdb`、`pgeo`、`kml`、`kmz`、`gml`、`topojson`、`netcdf`、`grib`、`zip`。Access 仅识别声明，深扫确认 PGeo 后才沿只读链路读取。JSON 不作为 container。
- `model_3d` 覆盖 `glb`、`gltf`、`obj`、`stl`、`fbx`、`dae`、`3ds`、`sgm`、`skp`、`max`、`ifc`、`gim`、网格 PLY、`osgb`、`osgb_scene`、`s3m`、`3dtiles`。
- `point_cloud` 覆盖 `las`、`laz`、`copc`、`e57`、`pcd`、`xyz`、`ept`，点云型 PLY 按内容归类。`gaussian_splat` 覆盖 `splat`、`ksplat` 及相应 PLY。

`KMZ` 是单文件只读容器，唯一成员必须是根目录 KML。RDF、GraphML、GEXF、RVT、3MX、SLPK、Potree、SPZ、RAR、TAR 仍是示例或后续方向，不能列为已注册内置格式。

### table

只有严格记录集合才按 `table` 处理。JSON 默认 `document`，不得根据 `data`、`rows` 等字段猜测。`FeatureCollection` 由 `geojson` 专题处理。真实 geometry 或可严格解析的 WKB/EWKB 才附 `capabilities.spatial`。

### document

文档类型表达阅读语义，不能由类型名推断后端全文解析。旧 DOC、WPS、RTF 仍保留格式身份，Manager 可仅提供原件或 Range。

### media

媒体事实与编码分层。音视频编码、帧率、码率和轨道数尚不作为统一主事实。GeoTIFF、GPS 图片、栅格镶嵌的空间能力单独登记，mosaic 由 manifest、index、leaf COG 和 overview COG 组成。

### container

容器先记录轻量 child 摘要，child 读取沿各自类型契约。目录、prefix、bucket 是 catalog/storage 形态，不是 `container` 类型。

### graph

图以整体作为查询、采样、预览和治理单元。Neo4j label、relationship type、RDF class 和结构簇属于图事实，不另设平行类型。

### cad

源 DWG、DXF 保留 `data_type=cad`。`cad.import` 输出新的 `table + capabilities.spatial` item，源项不可被覆盖或改写。

### model_3d

`type_info.model_3d.model_kind` 区分网格、倾斜摄影、BIM 和分块场景。转换产物、缩略图、瓦片和构件查询结果属于读取或业务派生，不写入类型摘要。

### point_cloud

点数、点格式、维度、三维包围盒和 scale/offset 进入 `type_info.point_cloud`，样本和抽稀点集由内容读取或 Manager 派生。不能把点云文本展开后改成表。

### gaussian_splat

PLY 按头部判据区分三类：有 `face` 为 `model_3d`，满足传统 3DGS 或 SuperSplat 属性组合为 `gaussian_splat`，其余为 `point_cloud`。完整判定见[PLY 专题](../spec/builtin-formats/PLY与高斯泼溅.md#ply)。

### unknown

未知项保留 `unknown`，可按权限管理、下载和重新扫描。路径、大小、MIME、etag、hash、last_modified 属于 storage，禁止创建 `type_info.file`。

## 文件格式

格式插件声明身份、探测方式、single/multi/whole 布局、主引用、相关引用和 manifest。常见边界如下，完整表由正式规范维护。

| 格式 | 布局与类型 | 关键限制 |
|---|---|---|
| `shapefile`、`geojson` | table / single 或 multi | 组成完整且空间事实经解析后才可发布。 |
| `tiff`、`pmtiles` | media / single | 空间能力和 PMTiles v3 header、层级、压缩分开记录。 |
| `raster_mosaic` | media / whole | manifest 声明的 whole-scope 数据集。 |
| `excel`、`sqlite`、`geopackage` | container | child 以独立内容语义读取。 |
| `glb`、`obj`、`ifc` | model_3d / single | IFC 由 Meta 识别，快显由专用 workflow 生成。 |
| `gltf`、`3dtiles`、`s3m` | model_3d / multi 或 whole | manifest 只允许声明的相对引用和版本。 |
| `las`、`laz`、`copc`、`ept` | point_cloud / single 或 whole | CRS、范围、点数和分块事实按专用格式信息保存。 |
| `ply`、`splat`、`ksplat` | single | PLY 按头部判据分网格、点云、高斯。 |

## 类型信息与格式信息

`type_info` 是每个 data type 的通用事实，`format_info` 是格式私有事实。

| 分层 | 示例 | 禁止事项 |
|---|---|---|
| `storage` | bucket、path、size、etag、content_type | 不承载内容语义。 |
| `item` | layout、data_type、format、refs、scope_exclusive | 不重复资源表身份。 |
| `type_info` | table fields、media 尺寸、container children、model_kind | 不写派生预览或业务结果。 |
| `format_info` | CSV encoding、Shapefile refs、SQLite version、PLY layout | 不替代通用类型事实。 |
| `access_index` | 稀疏行索引等定位辅助 | 只加速读取，不是权限或内容快照。 |
| `capabilities` | spatial、temporal、statistics、extraction、semantic、partitioning、indexing | 只描述已验证能力。 |

`meta_item` 表字段仍是身份和归属事实源，attributes 不重复保存 `id`、`tenant_id`、`engine_id`、`node_id`、`name`、`full_name`、`fingerprint`。样本、正文、缩略图、视频流和原始字节由 reader、query provider 或业务模块提供。

## 格式能力

插件只负责身份、探测、类型／格式信息、样本、原件、范围读取、横切候选事实以及 Transfer 读写。插件不得构造引擎 Reader，不得回访存储，不得裁定最终 DataItem，不得直接写 `meta_item.attributes`，也不得返回 Manager/前端专用协议。

## 格式身份与格式识别

Identity 提供静态注册信息，Detection 根据文件名、MIME、magic bytes、内容签名、片段和引用上下文产生候选，Normalization 归一已有字符串。单个 `.shp`、`.dbf` 或 `.shx` 不能证明完整 Shapefile；常规探测无证据时保持 `unknown`，文本前缀有事实才可用 `format=text`。

## 横切能力

| 能力 | 内容 |
|---|---|
| `spatial` | geometry、CRS、extent、空间索引 |
| `temporal` | 时间字段、范围、粒度 |
| `statistics` | Meta scan、catalog、系统表或格式头得到的紧凑统计；不承载 Manager 剖析结果 |
| `extraction` | OCR、正文提取、摘要及状态 |
| `semantic` | embedding、语义索引、向量表示 |
| `partitioning` / `indexing` | 分区事实和空间、全文、向量索引能力 |

## attributes 分层

具体字段和写入规则见[元数据 attributes 规范](../spec/addp元数据attributes规范.md)。文件、对象、目录没有独立的 file type info，基础事实归 storage，内容语义归对应 data type。

## 后续阅读

- [ADDP 术语表](addp术语表.md)
- [ADDP 数据项体系图](addp数据项体系图.md)
- [ADDP 数据项探测器规范](../spec/addp数据项探测器规范.md)
- [ADDP 数据类型与格式能力规范](../spec/addp数据类型与格式能力规范.md)
- [ADDP 内置数据类型与文件格式规范](../spec/addp内置数据类型与文件格式规范.md)
- [ADDP 数据类型与文件格式扩展指南](../spec/addp数据类型与文件格式扩展指南.md)
