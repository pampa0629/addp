# ADDP 内置数据类型与文件格式规范

本文汇总 ADDP 当前内置数据类型与文件格式的确定性落地规则。概念边界及按 data type 分类的支持清单见 [ADDP 数据类型和格式体系图](../concepts/addp数据类型和格式体系图.md#当前支持汇总)，item 识别规则见 [ADDP 数据项探测器规范](addp数据项探测器规范.md)，attributes 写入规则见 [ADDP 元数据 attributes 规范](addp元数据attributes规范.md)。

本文只记录已经形成规范共识的格式。尚未定稿的格式、插件 manifest、whole scope explain / confidence 等问题，分别进入 `docs/plan/` 下的对应构想文档或后续事项文档，不再依赖 `docs/plan/` 里的公共待规范页。

代码实现中，内置格式的静态身份声明由各格式包自己的 `Descriptor()` 维护，位置为 `common/format/plugins/<format>/`；统一加载入口为 `common/format/builtin/init.go`。本文是规范语义来源，代码中的 descriptor 应与本文保持一致；`common/format` 根包承担运行时注册、能力发现和冲突诊断，不再维护集中式内置 descriptor 清单。

## 专题导航

按阅读主题分组；格式身份、`data_type`、`layout` 和能力边界以各格式正文为准。

| 主题 | 格式与内容 |
| --- | --- |
| [CAD](builtin-formats/CAD.md) | DWG、DXF |
| [三维模型与场景](builtin-formats/三维模型与场景.md) | GLB、glTF、OBJ、STL、FBX、IFC、3D Tiles、S3M、MAX、SKP、SGM、OSGB、OSGB Scene、DAE / 3DS |
| [PLY 与高斯泼溅](builtin-formats/PLY与高斯泼溅.md) | PLY 内容分类、SPLAT、KSPLAT |
| [点云](builtin-formats/点云.md) | LAS、LAZ、COPC、E57、PCD、XYZ、EPT |
| [表格与矢量交换](builtin-formats/表格与矢量交换.md) | CSV / TSV、JSON、GeoJSON、Shapefile、KML / KMZ / GML / TopoJSON |
| [列式文件与数据容器](builtin-formats/列式文件与数据容器.md) | Excel、Parquet / ORC / Avro / Feather、SQLite / GeoPackage、FileGDB / PGeo、ZIP；Iceberg 为 REST Catalog 原生表格式 |
| [媒体与地图数据集](builtin-formats/媒体与地图数据集.md) | 图片、ENVI、Surfer GRD、NetCDF、GRIB1／GRIB2、JPEG EXIF / GPS、GIF / WebP 动画、TIFF 分页、PMTiles、Raster mosaic、视频、音频 |
| [文档](builtin-formats/文档.md) | PDF、DOC / DOCX / RTF / PPTX / WPS |

跨格式的预览材料与组件协议见[Manager 数据预览语义协议](../../manager/docs/数据预览语义协议.md)。

## 编写模板

新增或调整内置格式时，在对应专题中按以下结构补充，并同步本页总览与[概念文档的当前支持汇总](../concepts/addp数据类型和格式体系图.md#当前支持汇总)；新增阅读主题时同步专题导航。核对各格式 descriptor 的默认 data type、支持的 layout、内容分类结果和实际能力边界；只有常量或 fallback 识别的格式不得列为已注册内置格式。

`make test-format-documentation` 校验两份汇总的 datatype、format 和 layout 记录，并自动发现 `builtin-formats/*.md` 各专题“识别与组织”中的结构化布局表，由 `make test-platform` 接入现有 Platform CI。专题文件与本页导航必须对应；支持按行列出格式的表和以“维度”为首列的转置表。表内身份使用反引号标注，同一单元格的多个 ID 表示该行或该列的组合；每个专题已列出的格式须完整记录其声明布局和内容分类。未注册格式的规范示例在布局表外说明，避免与当前支持记录混列；attributes、PLY header 分类和具体路径示例等其他表不作为格式布局声明。检查直接读取已加载的内置 descriptor，JSON / PLY 的额外内容分类通过现有 provider 的小样本验证；它不证明 Runtime 可用、全格式读写能力或 Hosted 验收。

| 小节 | 必须说明 |
|---|---|
| 识别与组织 | `layout`、`data_type`、`format`、主资源或 whole scope、ref 规则 |
| attributes 写入 | `storage`、`item`、`type_info`、`format_info`、`capabilities` 的事实归属 |
| 消费要求 | Manager、Transfer、Search 等模块应如何消费已入库 meta item |
| 格式约束 | 不得重复推断、不得写入错误分区、不得保留旧字段等约束 |

格式私有字段只进入 `format_info.<format>`；跨格式能力只进入 `capabilities.<capability>`；字段、行数、页数、宽高、子对象等类型信息只进入 `type_info.<data_type>`。

## 通用写入与消费约束

除非具体格式小节另有说明，内置格式统一遵守以下规则：

1. `attributes.item` 只写 data item 核心语义，例如 `layout`、`data_type`、`format`、`refs`、`scope_exclusive`、`claim_policy`。
2. `type_info.<data_type>` 只写对应数据类型的通用元信息，例如表字段、文档页数、媒体宽高、容器 children。
3. `format_info.<format>` 只写格式私有信息，例如分隔符、ref 摘要、footer、EXIF、容器版本。
4. `capabilities.<capability>` 只写横切能力，例如 spatial、statistics、extraction、partitioning。
5. Manager、Transfer、Search 等消费者必须基于已入库 `meta_item` 和标准 attributes 消费，不得按扩展名、MIME、`engine_type` 或前端预览类型二次决定核心语义。
6. 子对象默认只作为父容器的轻量 children；未形成子 item 规范前，不得自动展开成独立 `meta_item`。
7. 样本行、正文、大文件原始内容、缩略图、转换产物等内容数据不得直接塞入 attributes，应通过 content reader、对象流、外部索引或任务产物获取。

## 总览

下表覆盖 `common/format/builtin/init.go` 当前加载的内置格式身份；同一格式的不同布局或内容分类可分行列出。`data_type` 默认来自 descriptor，JSON 记录集合和 PLY 按实际内容分类。表中有格式身份不等于具备完整解析、预览或读写能力，具体能力按已注册 plugin 的接口及专题约束判断；Runtime 绑定能力还要求存在满足所需算子的可用 Runtime。尚未内置注册的规范示例与 fallback 候选在表后单列。

| 格式 / 场景 | `layout` | `data_type` | `format` | 说明 |
|---|---|---|---|---|
| CSV | `single` | `table` | `csv` | 单资源表格文件 |
| TSV | `single` | `table` | `tsv` | 单资源表格文件 |
| Excel | `single` | `container` | `excel` | 外层工作簿先作为容器 item |
| records JSON / JSON Lines | `single` | `table` | `json` | descriptor 默认为 document；内容严格符合顶层对象数组或 JSON Lines 记录集合时归为 table。结构化字段保留嵌套数字、显式空值和缺失键 |
| GeoJSON / FeatureCollection | `single` | `table` | `geojson` | GeoJSON 格式；spatial 为解析后的横切能力 |
| 文档型 JSON / 配置 JSON | `single` | `document` | `json` | 当前 JSON 默认类型；不满足严格记录集合条件时保留 document，未提供容器信息 provider |
| Shapefile | `multi` | `table` | `shapefile` | 同目录或同 prefix 的同 basename refs |
| Iceberg REST Catalog 原生表 | `single` | `table` | `iceberg` | 已登记格式身份，目录发现与内容读取按各 Provider 单独验证 |
| 单个 Parquet / GeoParquet | `single` | `table` | `parquet` | 单文件表；GeoParquet 仍使用 `format=parquet`，空间语义进入 `capabilities.spatial` |
| Parquet 分区表目录 | `whole` | `table` | `parquet` | 当前 descriptor 声明 single / whole；只有满足 whole scope 探测和组成规则时才归并，不声明 multi 文件组路径 |
| Feather V2 / Arrow IPC file | `single` | `table` | `feather` | 同一静态格式；基础标量、日期、定点小数、时刻和时间戳只读，支持分页与连续读取，拒绝V1及IPC stream |
| ORC / Avro 单文件 | `single` | `table` | `orc` / `avro` | 单文件表 |
| Avro whole scope 声明 | `whole` | `table` | `avro` | descriptor 已声明此布局，但当前 plugin 未实现 scope table provider / reader；不能据静态声明认定目录表可读取 |
| SQLite | `single` | `container` | `sqlite` | 内部表先写入 `type_info.container.children` |
| GeoPackage | `single` | `container` | `geopackage` | 内部 layer 先写入 `type_info.container.children` |
| SuperMap UDB 数据源 | `multi` | `container` | `udb` | 同目录同名的 .udb 与 .udd 共同构成来源数据项 |
| UDBX | `single` | `container` | `udbx` | 复用 SQLite 容器与内部表读取；不代表已完整解释 SuperMap 原生空间语义 |
| Microsoft Access | `single` | `container` | `access` | 当前仅注册识别声明；`.mdb` 与 MIME 不能直接证明 PGeo，深扫确认后精化为 pgeo；不提供通用 Access 内容 reader |
| File Geodatabase | `whole` | `container` | `filegdb` | `.gdb` 目录整体构成容器，内部 feature class / table 为 child |
| Personal Geodatabase | `single` | `container` | `pgeo` | `.mdb` 单文件容器，只允许作为只读 source |
| KML / GML / TopoJSON | `single` | `container` | `kml` / `gml` / `topojson` | 通过 GDAL Runtime 枚举图层 children，选层后按 table 读取；GML / TopoJSON 只读，KML 另有二维简单要素 writer，父文件仍为 container |
| KMZ | `single` | `container` | `kmz` | 首期只读根目录含唯一 KML 成员的单一自包含归档；沿用 KML 图层读取 |
| NetCDF | `single` | `container` | `netcdf` | CDF-1/2/5 与受支持的自包含 NetCDF-4 根组数值网格；变量作为 array child，Runtime 提供有界切片，只读，不把父文件当单张影像 |
| GRIB1／GRIB2 | `single` | `container` | `grib` | 受支持的规则经纬网消息各为独立二维 array child；GRIB1标准参数／简单打包子集与GRIB2分开准入及验收，复用Runtime有界切片；不支持写出或COG快显，具体实现及验收边界见媒体专题 |
| ZIP | `single` | `container` | `zip` | 压缩包 entry 先写入 `type_info.container.children` |
| 图片 | `single` | `media` | `jpeg` / `png` / `gif` / `webp` / `bmp` / `image` | 图片 GPS 空间语义进入 spatial |
| TIFF / GeoTIFF | `single` / `multi` | `media` | `tiff` | 无旁文件时为 single；存在已确认的 TIFF sidecar 时按 multi 组织，空间语义进入 spatial |
| SVG / AVIF / HEIC | `single` | `media` | `svg` / `avif` / `heic` | 当前仅注册静态格式身份，不提供 Go MediaInfoProvider；`.svgz` 归 svg，`.heif` 归 heic |
| Raster mosaic | `whole` | `media` | `raster_mosaic` | 由 `mosaic.addp.json` manifest 声明的栅格镶嵌数据集 |
| ERDAS Imagine IMG | `single` | `media` | `img` | 自包含 HFA；Runtime 深扫确认，快显派生受管 COG；外部 spill / dependent 组件暂不支持 |
| JPEG2000 | `single` | `media` | `jpeg2000` | 自包含 JP2 / J2K；JP2OpenJPEG 原生检查，内部定位，快显派生受管 COG |
| ENVI | `multi` | `media` | `envi` | 同目录一份数据文件与一份必需头文件，经完整配对证明后读取；Runtime 支持受限 ENVI Standard 栅格和 COG 派生，不以单个后缀确认身份，不写出 ENVI |
| Surfer GRD | `single` | `media` | `grd` | 限 Surfer 7 / 6 Binary / 6 ASCII 数值网格，Runtime 按内容确认 GS7BG / GSBG / GSAG；不泛指所有 `.grd` 编码 |
| 矢量瓦片集 | `single` | `media` | `pmtiles` | PMTiles v3 单文件；当前内部瓦片编码固定为 MVT |
| 视频 | `single` | `media` | `mp4` / `mov` / `mkv` / `avi` / `webm` / `video` | 当前 plugin 仅注册静态身份；内容通道与浏览器播放不等于已实现 Go 媒体元信息解析 |
| 音频 | `single` | `media` | `mp3` / `wav` / `flac` / `aac` / `ogg` / `audio` | 当前 plugin 仅注册静态身份；`.m4a` 归 aac，`.opus` 归 ogg；内容播放不等于已实现 Go 媒体元信息解析 |
| HTML | `single` | `document` | `html` | 识别 .html 与 text/html，按 UTF-8 有界读取源码。NFS 单文件的原件按[精确授权](../../manager/docs/存储流与原始下载语义.md#html-单文件)下载，不执行网页脚本。 |
| 纯文本 / Markdown | `single` | `document` | `text` / `markdown` | 提供 UTF-8 文档信息与有界文本读取；Markdown 保留独立格式身份 |
| XML | `single` | `document` | `xml` | 提供 UTF-8 文档信息与有界文本读取，不代表 XML Schema 或领域语义解析；已确认的 KML / GML 使用其独立身份 |
| SuperMap 工作空间文档 | `single` | `document` | `smwu` | 地图定义及数据源引用由 SuperMap 解释 |
| PDF | `single` | `document` | `pdf` | 文档元信息和提取状态分区写入 |
| DOC | `single` | `document` | `doc` | Word 97-2003 二进制文档；浏览器端统一 Office 预览 |
| DOCX | `single` | `document` | `docx` | 已提供文档信息与有界正文读取；浏览器预览通过原始内容通道消费 |
| RTF | `single` | `document` | `rtf` | 富文本交换文档；浏览器端统一 Office 预览并按 RTF 声明的代码页解码 |
| PPTX | `single` | `document` | `pptx` | 已提供文档信息与有界正文读取；源文档保持 PPTX 身份，在线预览使用受管静态 PDF |
| WPS | `single` | `document` | `wps` | 第一阶段以内置格式识别和 raw / range 预览为主 |
| DWG | `single` | `cad` | `dwg` | 二维 CAD 图纸；scan 读取 header，预览使用浏览器端 LibreDWG/WebGL |
| DXF | `single` | `cad` | `dxf` | 二维 CAD 交换图纸；scan 读取 ASCII/Binary DXF header，预览使用浏览器端 LibreDWG/WebGL |
| GLB | `single` | `model_3d` | `glb` | 第一阶段三维模型代表格式；预览优先走 raw / range / storage stream + 前端 Three.js |
| glTF | `multi` | `model_3d` | `gltf` | 由 `.gltf` manifest 声明的多资源三维模型，buffers / images 作为 related refs |
| OBJ | `single` | `model_3d` | `obj` | Wavefront OBJ 单体网格模型；第一阶段支持识别和轻量摘要 |
| STL | `single` | `model_3d` | `stl` | STL 单体网格模型；支持识别、轻量摘要和 GLB 快显 |
| PLY | `single` | `model_3d` / `point_cloud` / `gaussian_splat` | `ply` | 按 header 区分 mesh、点云与高斯泼溅，写入对应类型的轻量摘要 |
| FBX | `single` | `model_3d` | `fbx` | FBX 单体网格模型；快显通过 GLB artifact 实现 |
| DAE / Collada | `single` | `model_3d` | `dae` | Collada 1.4.0 / 1.4.1；摘要记录版本、单位、上轴、网格和贴图引用；静态模型经 Assimp 生成 GLB 快显 |
| 3DS | `single` | `model_3d` | `3ds` | 3DS chunk 模型；摘要记录网格、顶点、三角面、材质和贴图引用；静态模型经 Assimp 生成 GLB 快显 |
| SKP | `single` | `model_3d` | `skp` | SketchUp 原生文件；格式身份识别，静态网格经 Model3D 生成自包含 GLB 快显 |
| MAX | `single` | `model_3d` | `max` | 3ds Max 原生场景；格式身份识别，支持范围内的静态网格经 Model3D 生成 GLB 快显 |
| SGM | `single` | `model_3d` | `sgm` | SuperMap Global Model；Common 当前仅注册静态身份，Manager 经受控 SuperMap / Model3D Runtime 生成 GLB，具体组成与材质限制见专题 |
| IFC | `single` | `model_3d` | `ifc` | IFC BIM 模型；第一阶段支持识别和轻量 BIM 摘要 |
| 3D Tiles | `whole` | `model_3d` | `3dtiles` | 由 `tileset.json` manifest 声明的分块三维场景 |
| S3M | `whole` | `model_3d` | `s3m` | SCP manifest 与场景资源组成整体；版本及瓦片扩展差异保留在 format_info.s3m，不拆分 data type |
| OSGB | `single` | `model_3d` | `osgb` | 单个 `.osgb` 三维模型文件；快显通过 GLB artifact 实现 |
| OSGB Scene | `whole` | `model_3d` | `osgb_scene` | 由 `metadata.xml` manifest 声明的一套 OSGB 倾斜摄影三维模型场景 |
| LAS | `single` | `point_cloud` | `las` | LAS 原始点云格式；deep scan 读取 header 和轻量摘要，预算内可做 JSON 小样本基础预览，可视化主线转 COPC |
| LAZ | `single` | `point_cloud` | `laz` | LAS 压缩点云格式；deep scan 读取 LAS-family header 和轻量摘要，不复用 `format=las` |
| COPC | `single` | `point_cloud` | `copc` | Cloud Optimized Point Cloud；第一阶段读取 LAS-family header 摘要，作为分块点云主线格式接入 |
| E57 | `single` | `point_cloud` | `e57` | ASTM E57 单文件扫描点云；deep scan 读取 header 和预算内 XML 轻量摘要 |
| PCD | `single` | `point_cloud` | `pcd` | Point Cloud Data 单文件点云；deep scan 读取 PCD header 轻量摘要 |
| XYZ | `single` | `point_cloud` | `xyz` | 文本 XYZ 点云；deep scan 做预算内采样摘要 |
| EPT | `whole` | `point_cloud` | `ept` | Entwine Point Tiles whole-scope 点云数据集；`ept.json` manifest 强命中 |
| SPLAT | `single` | `gaussian_splat` | `splat` | 固定记录式高斯泼溅场景；保留高斯基元语义，不按普通点云或 GLB 网格处理 |
| KSPLAT | `single` | `gaussian_splat` | `ksplat` | 分块高斯泼溅场景；版本、压缩与分块事实进入 format_info.ksplat，复用高斯泼溅预览路线 |
| 未识别二进制 | `single` | `unknown` | `unknown` | 提供 BinaryContentReader 读取原始字节；不是独立 binary 或 file data type |
| MongoDB Canonical Extended JSON Lines | `single` | `unknown` | `mongodb_extended_jsonl` | `.ejsonl` 专用导出编码身份，descriptor 版本为 2；编码由源引擎承担，当前无通用 table / document reader 或 writer，不改变源 collection 的 table 类型 |

## 尚未内置注册的规范示例与识别候选

- Iceberg 格式登记只表达 REST Catalog 原生表身份。元数据目录名、元数据文件编号与对象后缀均不能确定当前提交。计算端按固定版本实测分别声明读写能力。
- JSON 作为 container 在概念上可表达，但当前内置 JSON plugin 未提供容器信息 provider；已接入路径为默认 document 与严格记录集合 table。
- RDF / GraphML / GEXF、Revit RVT / 3MX / SLPK、Potree、SPZ、RAR / TAR 等未在当前内置插件中注册。存在格式名称、概念示例或规划，不等于实现支持。
- `FormatPostgres` / `FormatMySQL` 常量未对应内置文件格式 plugin，不能据常量名给原生数据库表填入文件 format。

## 原生引擎数据项

原生数据库表、MongoDB collection、键值数据集和图数据项可以没有文件 `format`。它们分别按记录集合、键值或图语义归入 `table`、`key_value`、`graph`，不因缺少文件格式而降为 unknown；当前没有内置 graph 文件格式 descriptor。引擎事实与读取能力由各 engine plugin 提供，不纳入上述文件格式清单。

### 原生键值数据集

Redis 的连接指定逻辑数据库识别为单个 `item_type=keyspace`、`data_type=key_value`、`layout=single` 数据项。没有统一表字段，不声明 `format=redis`；值结构由原生内容读取提供。空键空间也可识别，单个键不登记 Meta item，原始字节、原生类型、长度和 TTL 不落库。详见键值数据集路径、attributes 和 Engine Provider 规范。
