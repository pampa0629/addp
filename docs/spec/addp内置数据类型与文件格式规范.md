# ADDP 内置数据类型与文件格式规范

本文是当前内置格式的确定性契约。概念分类见[数据类型和格式体系图](../concepts/addp数据类型和格式体系图.md#当前支持汇总)，item 识别见[数据项探测器规范](addp数据项探测器规范.md)，字段归属见[attributes 规范](addp元数据attributes规范.md)。格式 descriptor 位于 `common/format/plugins/<format>/`，由 `common/format/builtin/init.go` 统一加载。

## 专题导航

| 主题 | 正文 |
|---|---|
| CAD | [CAD](builtin-formats/CAD.md) |
| 三维与 PLY | [三维模型与场景](builtin-formats/三维模型与场景.md)、[PLY 与高斯泼溅](builtin-formats/PLY与高斯泼溅.md) |
| 点云 | [点云](builtin-formats/点云.md) |
| 表格与容器 | [表格与矢量交换](builtin-formats/表格与矢量交换.md)、[列式文件与数据容器](builtin-formats/列式文件与数据容器.md) |
| 媒体与地图 | [媒体与地图数据集](builtin-formats/媒体与地图数据集.md) |
| 文档 | [文档](builtin-formats/文档.md) |

专题正文必须说明 `data_type`、`format`、`layout`、主资源/whole scope、refs、attributes 归属、消费方式和能力边界。`make test-format-documentation` 校验本页、概念汇总和 descriptor 的身份/布局一致性，但不证明 Runtime、完整读写或 Hosted 已通过。

## 编写模板

格式变更只在对应专题维护一次，再同步导航和概念汇总。常量、fallback、示例或规划格式不得列入已注册矩阵。格式私有事实进入 `format_info.<format>`，跨格式能力进入 `capabilities.<capability>`，类型信息进入 `type_info.<data_type>`。

## 通用写入与消费约束

1. `attributes.item` 只保存 layout、data_type、format、refs、scope_exclusive、claim_policy 等核心语义。
2. `type_info` 只保存字段、页数、尺寸、children、模型/点云摘要等类型事实。
3. `format_info` 只保存分隔符、引用、版本、EXIF、容器和 header 等私有事实。
4. `capabilities` 只保存已验证的 spatial、statistics、extraction、partitioning 等横切能力。
5. Manager、Transfer、Search 等只能消费已登记 `meta_item`，不得按扩展名、MIME、engine_type 或前端组件二次猜测核心语义。
6. child 默认是父容器轻量摘要，未形成独立 item 契约前不自动展开。
7. 样本、正文、原始字节、缩略图和转换产物通过 reader、对象流或任务产物提供，不写入 attributes。

## 总览

| 类型 | 当前格式与关键边界 |
|---|---|
| table | `csv`、`tsv`、严格记录集合 `json`、`geojson`、`shapefile`、`parquet`、`iceberg`、`feather`、`orc`、`avro`。Parquet whole、Feather V2、ORC/Avro 单文件等按专题限制读取。 |
| document | `pdf`、`doc`、`docx`、`rtf`、`pptx`、`wps`、`text`、`markdown`、`html`、`xml`、`smwu`。格式身份不等于全文解析。 |
| media | 图片、`tiff`、`img`、`jpeg2000`、`envi`、`grd`、`pmtiles`、`raster_mosaic` 及音视频。ENVI 需完整双文件，GRD 仅支持声明的 Surfer 编码。 |
| container | `excel`、`sqlite`、`geopackage`、`udb/udbx`、`access`、`filegdb`、`pgeo`、`kml/kmz/gml/topojson`、`netcdf`、`grib`、`zip`。child 由各自 provider 读取。 |
| cad | `dwg`、`dxf`，保留 CAD 原生语义。 |
| model_3d | `glb`、`gltf`、`obj`、`stl`、`fbx`、`dae`、`3ds`、`ifc`、`gim`、`ply`(mesh)、`3dtiles`、`s3m`、`osgb`、`osgb_scene`、`sgm`、`skp`、`max`。 |
| point_cloud | `las`、`laz`、`copc`、`e57`、`pcd`、`xyz`、`ept` 及按 header 识别的点云 PLY。 |
| gaussian_splat | `splat`、`ksplat` 及满足 3DGS/SuperSplat 判据的 PLY。 |
| unknown | 未识别二进制和 `mongodb_extended_jsonl`。不创建 `file` 或 `binary` data type。 |

关键判定：JSON 默认 document，仅严格记录集合归 table；GeoJSON 空间能力须解析；Shapefile 需完整 refs；KMZ 只接受唯一根 KML；Access 只有深扫确认 PGeo 后沿 PGeo 读取；NetCDF/GRIB 只读且变量/消息为 array child；PMTiles 固定 v3；PLY 按 face、3DGS 属性和普通点云分三类；音视频和 SVG/AVIF/HEIC 当前仅静态身份，不能推断媒体元信息能力。

## 尚未内置注册的规范示例与识别候选

RDF、GraphML、GEXF、RVT、3MX、SLPK、Potree、SPZ、RAR、TAR 以及未声明的其他后缀仍是示例或规划。Iceberg 只登记 REST Catalog 原生表，不按 metadata 文件名猜格式。`FormatPostgres`/`FormatMySQL` 常量不代表文件格式 plugin。

## 原生引擎数据项

原生表、MongoDB collection、Redis keyspace 和图数据无需文件 `format`，分别归 `table`、`key_value` 或 `graph`。Redis keyspace 作为 `item_type=keyspace`、`data_type=key_value`、`layout=single`，值结构由原生读取提供，单键不登记为 Meta item。

## 兼容旧链接

<a id="专题导航"></a><a id="编写模板"></a><a id="通用写入与消费约束"></a><a id="总览"></a><a id="尚未内置注册的规范示例与识别候选"></a><a id="原生引擎数据项"></a><a id="原生键值数据集"></a>
