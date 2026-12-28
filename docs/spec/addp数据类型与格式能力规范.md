# ADDP 数据类型与格式能力规范

[返回数据项探测器](addp数据项探测器规范.md) · [返回引擎插件接口](addp引擎插件接口规范.md) · [返回格式验收](testing/验收证据索引.md)

本文定义 `common/datatype`、`common/format`、FormatPlugin、Provider、Reader/Writer 和 layout 的唯一边界。Manager、Transfer、Meta 和前端不得在模块内复制格式识别或布局裁决。

## 1. datatype 与 format 分工

`datatype` 定义平台稳定数据类型、字段、空间/模型/点云/容器事实和公共能力。`format` 定义格式身份、扩展/魔数识别、布局、私有事实、Reader/Writer 和转换能力。未知对象使用内置 `unknown` + `BinaryContentReader`，不能新增普通 binary 类型或按扩展名伪造空间事实。

FormatPlugin 通过 Descriptor 注册 `Identification`、默认 DataType、Layouts、Priority、Info/Content/Transfer Provider。Priority 只解决格式冲突，不决定 DataItem 优先级。旧 `FileMetadataExtractor` 不得恢复。

## 2. 身份、布局与事实

格式身份分 `single`、`multi`、`whole`，表示格式理论能力；已识别 DataItem 的实际 layout 仍由 Meta detector 裁决。single 是单资源，multi 是 primary+related refs，whole 是目录/prefix/schema 等范围。`meta_item.full_name` 来自 primary 或 whole 根范围，refs 不保存 whole 的全部叶子。

事实按分区写入：`attributes.type_info.*`、`capabilities.*`、`access_index.*`、`format_info.*`。样本、正文、缩略图、原始内容和下载 URL 不写入类型事实。空间统一为 `FieldTypeGeometry` + `GeometryType`，SRID/CRS、extent、维度和索引进入 SpatialInfo，不能直接暴露 PostGIS/GeoJSON 私有类型。

## 3. Provider 与读取边界

| Provider | 责任 |
| --- | --- |
| Info Provider | 结构、字段、文档、媒体、容器、模型、点云和 Gaussian Splat 事实 |
| Sample/Text/Binary Reader | 分页样本、正文片段、缩略图和有界字节 |
| Table/Multi/Scope Reader/Writer | single/multi/whole 的连续批读写与提交 |
| ContainerChildResolver | 受父 Reader/Ref 约束的 sheet、表、图层或归档子项 |
| Runtime-bound Factory | 绑定已授权 Runtime、Tenant、实例和 source/target access plan |

Provider 只消费已确认资源、format/layout 和权限后的 plan，不连接其他引擎、不读取凭据、不返回 Manager DTO、不创建 DataItem。Manager/Transfer 组装页面/任务结果，Engine 负责连接和提交，format 负责编码/解码。

## 4. 表格、文档与容器

Table Info、Sample、Reader、Writer 分离。Sample 不是 Transfer 全量读取。multi/whole 读写必须显式传完整 refs/scope，失败不能静默退回 single。checkpoint/resume 是不透明 marker，必须绑定资源/Schema/refs/options fingerprint，未支持时明确返回 unsupported，不能从头读或覆盖写。

DocumentTextReader 只读受支持文档正文；WPS/OCR/摘要/脱敏另立能力。BinaryContentReader 只返回有界字节。ContainerInfoProvider 只保存一层轻量索引和入口，子项读取复用父授权与定位，不把内部对象自动升格为 DataItem。

## 5. 专业类型边界

- **Media**：尺寸、MIME、时长、编码和可选空间事实；缩略图/Range/流式 URL 走内容层。
- **Model3D**：GLB/glTF、OBJ、STL、OSGB、3D Tiles、IFC 等统一 model_3d；原始模型、渲染协议、转换产物和构件查询不写类型事实。
- **PointCloud**：LAS/LAZ/COPC、PCD、E57 等统一 point_cloud；点样本、LOD tile 和渲染协议走内容/预览层。
- **Gaussian Splat**：独立 gaussian_splat，不按点云或网格处理；大规模 bounds 仅可标记 sampled，不能用于精确空间治理。
- **Graph/Engine Catalog**：只提供业务图形状和轻量样本，过滤内部索引/插件，不以 sample 代替图查询或持久 schema。

## 6. Transfer、空间编码与 CRS

Transfer 按引擎能力、类型、layout 和实际 Provider 选择读写，不按引擎名白名单。Geometry encoding 只在两端明确声明且无转换时直通，否则使用已声明的公共 EWKB/转换路径。GeoJSON writer 不自动重投影、不写旧 `crs`；非 4326 或 CRS 缺定义时拒绝。CRS 定义独立保存为 WKT/ESRI WKT/proj4/projjson，EPSG 不能冒充定义文本。

Shapefile、TIFF sidecar、GeoPackage/FileGDB、Parquet dataset、raster mosaic 和多文件模型的组成由 detector/format 共同声明。格式 writer 不能修改输入身份、字段、范围或授权事实。创建、失败、checkpoint、原子提交和清理分别取证。

## 7. 验收与后续

最低证据包括固定源码、format identity/layout/refs、Provider 绑定、授权、物理读取/写入、失败首因、清理和未覆盖项。格式声明、实际 DataItem 归并、Provider 执行和页面材料分层验收。新增格式先更新探测器、术语表、Provider 接口、Transfer/Manager 消费者和验收入口，再删除旧旁路。


## 兼容旧链接

以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。

<a id="binarycontentreader"></a>
<a id="checkpoint-resume-契约"></a>
<a id="commondatatype-与-commonformat-分工"></a>
<a id="containerinfoprovider-containerchildresolver"></a>
<a id="content-reader"></a>
<a id="documentinfoprovider-documenttextreader"></a>
<a id="enginecatalogfactsprovider-graphsampleprovider"></a>
<a id="format-identity-与-format-detection"></a>
<a id="formatdescriptor"></a>
<a id="formatdescriptor-与能力分层"></a>
<a id="formatplugin-抽象接口"></a>
<a id="gaussiansplatinfoprovider"></a>
<a id="identification"></a>
<a id="info-facts"></a>
<a id="info-provider-与-content-reader"></a>
<a id="layout-layout"></a>
<a id="manager-结果组装边界"></a>
<a id="mediainfoprovider"></a>
<a id="model3dinfoprovider"></a>
<a id="pointcloudinfoprovider"></a>
<a id="provider-输入边界"></a>
<a id="table-info-sample-reader-writer-provider"></a>
<a id="transfer"></a>
<a id="transfer-边界"></a>
<a id="列式压缩能力"></a>
<a id="后续空间格式专题"></a>
<a id="子目录封装要求"></a>
<a id="旧-filemetadataextractor-退出说明"></a>
<a id="本文边界"></a>
<a id="核心原则"></a>
<a id="注册方式"></a>
<a id="能力诊断快照"></a>
<a id="设计约束"></a>
<a id="读取入口边界"></a>
