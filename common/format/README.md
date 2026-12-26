# common/format

`common/format` 是 ADDP 的格式基础包，负责格式身份、检测、静态 descriptor、provider/reader/writer 注册和通用类型映射。它不负责 Meta item 归并、Manager DTO、engine 连接、Transfer 编排或前端渲染。

## 职责边界

格式层只回答“内容是什么格式、有哪些可用能力”。上层先构造 content I/O 和可信 ResourceLocator，再把 reader 或 `[]format.RelatedRef` 交给 provider。Engine ID、凭据、连接池和权限留在编排层。

## 职责清单与目录归位

| 职责 | 位置 |
|---|---|
| 格式常量、layout、检测 | `format_type.go`、`layout.go`、`detection*.go` |
| descriptor、快照和冲突诊断 | `descriptor.go`、`discovery.go` |
| plugin/provider/reader 接口 | `provider.go` |
| 注册和动态查询 | `provider_registry.go`、`provider_register.go`、`provider_views.go` |
| 通用数据模型 | `common/datatype` |
| 类型映射 | `type_mapper.go`、`mappers/`、`plugins/<format>/` |
| 内置加载 | `builtin/` |
| 格式实现 | `plugins/<format>/` |

Meta item、claims、refs、Manager 预览、engine reader、Transfer planner 和通用配置工具均不属于本包。

## 格式识别

`FormatType` 是格式事实，不是 data item 类型。统一入口为 `DetectFormat`、`NormalizeFormat`、`MIMEToFormat`、`FormatToMIME` 和 `GuessContentType`。识别不到时返回 `FormatUnknown`，不得把裸扩展名或任意字符串写入 Meta、Manager 或 Transfer。

扩展名、MIME、magic bytes 和 descriptor identification 共同决定候选格式。GeoJSON、Shapefile、Parquet、KML/GML/TopoJSON 等 multi/whole 格式的内容组成仍由 Meta 负责。`.shp/.dbf/.shx` 的识别不等于 item 归并，manifest 必须通过内容校验。

## Format Identity 与 Detection

Identity 说明格式是谁、默认 data type、layout 和识别事实。Detection 只给出候选格式，不决定 item 边界。上层不维护第二份扩展名表，识别失败保留 `FormatUnknown`。

## Descriptor 与能力发现

`FormatDescriptor` 是静态事实，`FormatPlugin` 是代码入口。当前进程是否能读、写或提供 info，只看已注册 plugin 是否实现对应接口，descriptor 本身不声明可执行性。

```go
descriptor, ok := format.GetFormatDescriptor(format.FormatParquet)
snapshot, ok := format.GetFormatCapabilitySnapshot(format.FormatParquet)
diagnostics := format.ListFormatConflictDiagnostics()
```

内置格式通过 `import _ "github.com/addp/common/format/builtin"` 加载。第三方 manifest 可以先登记 descriptor，但实际 provider/reader 仍需当前进程显式注册。冲突诊断用于启动或测试排查，不是业务事实。

## Info Provider 与 Content Reader

### Provider 选择矩阵

| 能力 | 典型接口 | 事实范围 |
|---|---|---|
| 表结构/样本 | `TableInfoProvider`、`TableSampleReader` | 结构、字段和有界样本 |
| 多文件/目录 | `MultiTable*`、`ScopeTable*` | 已声明 scope 内的组成与表 |
| 文档/媒体 | `DocumentInfoProvider`、`DocumentTextReader`、`MediaInfoProvider` | 元数据、文本或媒体事实 |
| 容器/模型 | `Container*`、`Model3D*`、`PointCloud*`、`GaussianSplat*` | 容器成员和模型结构 |
| 写入 | `TableWriterProvider`、`MultiTableWriterProvider` | 格式层写入能力，不负责任务提交 |

同一 plugin 的 provider 和 reader 通过接口断言获取。内容样本不进入 info 结构，失败不得伪造空结构。

### 实现要求

Provider 必须从可信 reader 读取，返回明确的 `datatype.*Info`，保留原生类型、单位、CRS、layout、source version 和必要组成事实。不能读取 engine 配置、猜测权限、把当前名称替代冻结修订或以字符串替换 SQL。

### 命名规则与现状评估

接口名称表达格式能力和读取范围，descriptor 只维护静态身份。旧 `FileMetadataExtractor` 旁路已删除，新格式必须走 plugin/provider/reader 主线。现状和能力快照只作诊断，不能当作已验收声明。

## Document Info Provider / Text Reader

文档 provider 返回格式、编码、页数或文本事实。文本读取使用有界 reader，敏感内容按调用方权限和脱敏规则处理。HTML、PDF、Office 等格式的具体解析边界由内置格式规范维护。

## Binary Content Reader

Binary reader 只提供有界、完整性可验证的原始内容或 Range 读取。客户端必须区分状态码、Content-Length、Range、校验和响应截断。reader 不负责公开下载授权和临时文件清理。

## Media Info Provider

媒体 provider 返回尺寸、编码、波段/帧和必要的物理元数据。不存在的事实返回明确 unknown，不从文件名猜测。影像、音视频和模型的预览、下载和发布由消费模块负责。

## Table Operation Schema

表格能力通过 provider 声明 schema、字段、分页、样本和写入支持。单文件、目录 dataset、multi refs 和原生表 target 的组成与权限由正式数据类型/Transfer 契约定义，common/format 不重复保存任务状态。

## 字段类型与类型映射

`datatype.FieldType` 是上层稳定类型，原生类型通过 `TypeMapper` 映射。可空整型、布尔、decimal、日期和空间类型必须保留精度与 nullable，不按样本值重新推断。未映射原生类型明确返回 unknown 或拒绝，不能静默降级。

## 旧 FileMetadataExtractor 已删除

不得新增旁路注册表或恢复旧入口。迁移格式实现时更新 plugin、provider、reader、builtin 注册和相应门禁。

## 新增格式的推荐步骤

1. 在 `plugins/<format>` 声明 descriptor、识别事实和版本。
2. 通过 `FormatPlugin` 注册所需 provider/reader/writer，并复用 `datatype`。
3. 补充正反例、组成、类型映射和失败保留测试。
4. 更新 builtin 注册、格式规范、Meta/Manager/Transfer 消费者和正式门禁。

## 测试

```bash
make test-common-format
make test-module MODULE=common
```

测试至少覆盖 identity/detection、descriptor 冲突、provider 选择、原始内容完整性、类型映射和失败语义。通过本包门禁不代表 Meta item、Manager 预览、Transfer 或产品 Hosted 验收。

## 相关文档

- [数据类型与格式能力规范](../../docs/spec/addp数据类型与格式能力规范.md)
- [元数据扫描机制规范](../../docs/spec/tasks/元数据扫描机制规范.md)
- [Transfer 任务配置](../../transfer/docs/transfer-任务语义与同步模式.md)
- [栅格和矢量算子契约](../../docs/spec/workflow/栅格算子契约.md)

### 模型组成与深度描述

Model3D、点云和 Gaussian Splat 的组成检查由对应 provider 和引擎规范定义。format 只返回可验证的结构事实，不声明浏览器或产品渲染成功。

### 表格与媒体的绑定读取

表格和媒体读取必须绑定当前用户、租户、ResourceLocator 和 access plan。读取失败、来源撤权和响应截断应保留原始结果，不能用缓存或空结果替代。

## 外部单文件表格读取客户端

外部客户端使用 `contentio.Reader` 和已登记 provider，不直接打开 engine 连接。Range、字符集、压缩、原件校验和清理由消费专题负责。
