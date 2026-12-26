# ADDP 数据类型与文件格式扩展指南

本文是新增或修改数据类型、文件格式、容器、multi/whole 数据集或引擎原生表示时的实施清单。概念和能力契约分别见[数据项体系图](../concepts/addp数据项体系图.md)、[数据类型和格式体系图](../concepts/addp数据类型和格式体系图.md)、[数据类型与格式能力规范](addp数据类型与格式能力规范.md)、[数据项探测器规范](addp数据项探测器规范.md)和[attributes 规范](addp元数据attributes规范.md)。

新增 CAD 时保留原生图层、块、布局和标注语义。DWG/DXF 使用 `data_type=cad`，CAD→GIS 必须显式生成新的 table item。Deep scan 只经 content reader 读取文件头，Manager 预览只经受控文件流和浏览器渲染，不增加第二解析路线。

## 一句话流程

```text
确认 data_type 与 layout → 复用 common/datatype → 实现 FormatPlugin
→ 实现需要的 provider/reader → 注册 descriptor → 接入 Meta detector/attributes
→ 补测试、规范和必要的 Manager/Transfer 消费
```

列式格式若开放 Column Chunk/Data Page 压缩，必须由 plugin 声明唯一默认 codec 和 canonical codec。Transfer 消费动态 capability，不按格式名硬编码。codec、value encoding 和文件压缩封装保持独立。

## 1. 判断数据类型

先按用户理解方式、内容读取方式和治理方式判断。公共模型只在 `common/datatype` 定义。

| data_type | 适用语义 | 主要接口 |
| --- | --- | --- |
| `table` | 字段、行列和记录集合 | `TableInfoProvider`、`TableSampleReader` |
| `document` | 正文、阅读和全文检索 | `DocumentInfoProvider`、必要时 `DocumentTextReader` |
| `media` | 图片、视频、音频 | `MediaInfoProvider` |
| `container` | sheet/table/layer/entry 子对象 | `ContainerInfoProvider`、`ContainerChildResolver` |
| `graph` | 节点、边和关系 | `EngineCatalogFacts`/`GraphSampleProvider` |
| `model_3d` | 网格、场景、构件、BIM | `Model3DInfoProvider` |
| `point_cloud` | 点集合、属性、范围和 LOD | `PointCloudInfoProvider` |
| `gaussian_splat` | 高斯基元、旋转、不透明度和视角颜色 | `GaussianSplatInfoProvider` |
| `unknown` | 暂不能安全归类 | 仅保留 storage/item 基础事实和原始字节读取 |

GLB/glTF、OBJ、STL、OSGB、3D Tiles、IFC/Revit 归 `model_3d`。LAS/LAZ/COPC、PCD、点云 PLY、EPT/E57 归 `point_cloud`。高斯 PLY、`.splat`、`.ksplat`、`.spz` 归 `gaussian_splat`，不能仅因底层记录可列化就归 table。PLY 由[头部分类表](builtin-formats/PLY与高斯泼溅.md#ply)区分有面模型、传统点云和高斯泼溅。CRS、空间范围和访问索引属于横切 `capabilities.spatial`/`access_index`，不放入专用 data_type。

不得在格式包内复制 `FieldType`、`TableInfo`、`DocumentInfo`、`MediaInfo`、`ContainerInfo`、`Model3DInfo`、`PointCloudInfo` 或 `GaussianSplatInfo`。新增 data_type 前必须先修订概念和能力规范。

## 2. 判断内容布局

| layout | 规则 | 典型实现 |
| --- | --- | --- |
| `single` | 一个引擎资源形成一个 item | entry 规则和 `meta_item.full_name` |
| `multi` | 明确相关 refs 共同组成 item | 主 ref、必需/可选 ref、claims |
| `whole` | 目录、prefix、schema 或扫描范围构成 item | 根范围、manifest、exclusive |

Excel、SQLite、GeoPackage、ZIP 等外层通常仍是 `single + container`。布局、主资源和 claims 归[探测器规范](addp数据项探测器规范.md)，首批格式规则归[内置格式规范](addp内置数据类型与文件格式规范.md)。

## 3. 实现 FormatPlugin

主实现放在 `common/format/plugins/<format>/`，至少包含 `plugin.go` 和测试。稳定 `format ID` 只对应一个长期维护包。`Descriptor()` 声明 `ID`、`Format`、默认 `DataType`、`Layouts` 和确定性 `Identification`（扩展名、直接子文件、相对路径、MIME 或内容签名）。嵌套 manifest 用 `RelativePaths`，不能退化为任意文件名匹配。

Descriptor 是静态身份事实，不代表当前进程已经加载 provider/reader。弱扩展名/MIME 只能声明基础格式候选，专用格式必须由内容或受控 Runtime 确认。例如 Access/PGeo 和 XML/OSGB 的专用归类不能仅凭后缀或 MIME 产生。只有识别或默认 data_type 而没有解析实现时，也要提供 descriptor-only plugin。不要在 `common/format` 根包集中维护内置清单。

## 4. 实现 provider 和 reader

按 data_type、layout 和消费意图拆分接口，不能用 info、sample 代替全量读取。

| 消费 | 接口 |
| --- | --- |
| 格式身份/Runtime 精化 | `FormatPlugin`、`RuntimeFormatDetectorFactory` |
| 格式和类型信息 | `FormatInfoProvider`、`TableInfoProvider`、`MultiTableInfoProvider`、`ScopeTableInfoProvider` |
| 样本/全量读取 | `TableSampleReader`、`TableReaderProvider`、`MultiTableSampleReader`、`MultiTableReaderProvider`、`ScopeTableSampleReader`、明确的 `ScopeTableReaderProvider` |
| 写入 | `TableWriterProvider`、`MultiTableWriterProvider` |
| ref/容器 | `RelatedRefSpecProvider`、`RefDescriptorProvider`、`ContainerInfoProvider`、`ContainerChildResolver` |
| 文档/媒体/三维 | `DocumentInfoProvider`、`DocumentTextReader`、`MediaInfoProvider`、`Model3DInfoProvider`、`PointCloudInfoProvider`、`ScopePointCloudInfoProvider`、`GaussianSplatInfoProvider` |
| 横切事实 | `datatype.SpatialInfo` 和 `datatype.AccessIndex` |

multi/scope 的 info、sample、continuous read 必须使用对应接口。绑定原生表格可由 `RuntimeTableProviderFactory` 返回精确源的 `BoundTableProvider`，不得接受任意 `io.Reader`、改变 layout 或用 sample 伪装全量。连续读取必须绑定源版本并返回独立 reader。

Provider 结果按同级事实交给 Meta normalizer。`TableInfo` 写入 `attributes.type_info.table`，三维/点云/高斯信息写入各自 `type_info`，空间事实写 `capabilities.spatial`，访问索引写 `access_index.<data_type>`，格式候选写 `format_info.<format>`。不得把 `SpatialInfo`、`AccessIndex`、内容样本或前端渲染状态塞进 `TableInfo`。

## 5. 注册方式

格式包可在 `init()` 注册 `FormatPlugin`，注册器校验 `Format()` 与 Descriptor 一致，并把 provider/reader/writer 查询统一落到同一 plugin。仅身份声明用 `RegisterFormatDescriptor`，有实现用 `RegisterFormatPlugin`。内置格式统一从 `common/format/builtin` blank import 加载，业务模块和测试不分别导入具体格式包。

| 变更 | 位置 |
| --- | --- |
| 新内置 format ID | 新建 plugin 目录、Descriptor、builtin init 和测试 |
| 既有格式增加实现 | 修改原 plugin 和同目录测试 |
| 实验/第三方格式 | 独立包或 manifest 注册，不进入内置入口 |
| Manager 消费 | 复用 descriptor、provider/reader 和入库 attributes，不按后缀或引擎 switch |

## 6. 确认 Meta 是否已有通用消费链路

新增格式优先只改 `common/format`。以下均可复用时不改 Meta：single/multi/whole 规则可表达，descriptor 能确定 data_type/format，provider 结果能写入既有 attributes，访问索引可复用，容器 child 可用现有模型。只有新增 manifest、whole 规则、内容探测后的 data_type、标准属性或访问索引语义时才补 Meta detector/normalizer。

同一事实只写一个位置。原始内容、前端 renderer、Manager DTO 不得写 `type_info`/`format_info`；Manager 不按后缀硬编码；Transfer 不重复推断字段、组件或 layout。

## 7. 验证清单

1. Descriptor 的 format、data_type、layouts、identification 正确。
2. 注册后 provider/reader/writer 能按实际接口返回或明确失败。
3. Meta item 数量、`name/full_name/item_type/node_id` 符合探测器规则。
4. `item/type_info/format_info/access_index/capabilities` 不重复写事实。
5. multi/whole 不重复落库，Manager 只消费入库事实，Transfer 不重复推断。

代码变更建议运行：

```bash
go test ./common/format/...
go test ./manager/backend/internal/service
go test ./meta/backend/internal/metaitem ./meta/backend/internal/service
```

只改文档时检查链接、旧术语和 provider 名称即可。
