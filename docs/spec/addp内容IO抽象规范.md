# ADDP 内容 I/O 抽象规范

[返回内置格式规范](addp内置数据类型与文件格式规范.md) · [格式扩展指南](addp数据类型与文件格式扩展指南.md) · [引擎插件接口](addp引擎插件接口规范.md)

本文定义平台级内容 I/O 最小边界。它服务于 Meta、Manager、Transfer 对 FormatPlugin、info provider 和 content reader 的统一调用，不属于 `common/format`，也不直接沉到 `common/engine/plugin`。

## 命名和职责

正式包为 `common/contentio`，包含：

- `Ref`：已确定 content 的路径和 role，不含凭据、Engine 连接或展示语义。
- `Reader`/`Writer`：按 Ref 打开或创建内容流。
- `Lister`：按 scope Ref 列举子 content。
- `RangeReader`：按 Ref 读取字节范围。

Engine 到 contentio 的适配放在 `common/engine/contentadapter`。`contentio` 不依赖 engine、SDK、权限或格式解析。`common/resourcetree` 只负责目录视图、ResourceLocator 和 EngineCatalogPath 转换。

Ref 可来自 `meta_item.full_name`、`attributes.item.refs`、`attributes.storage.physical_path` 或经过编排层适配的 catalog path。`NewRef` 只规范路径和 role，不推导 primary、required、格式或显示名。多 content 使用上层 `[]format.RelatedRef`，不在 contentio 引入独立 multi 原语。

## RelatedRef 与格式规则

`format.RelatedRefSpec` 是格式层的组成规则，不是定位器。一个集合必须且只能有一个 `Primary=true` 的 RelatedRef。`format.ValidateRelatedRefs` 和 `PrimaryRelatedRef` 负责校验和取主项。计划 refs 不表示真实 content 已存在，真实读取优先使用 Meta 已确认的 refs；写出后回扫使用 writer 实际成功创建的 refs。

例如 Shapefile 的 `.shp` 是 `main/primary`，`.shx`、`.dbf` 是 required auxiliary，`.prj`、`.cpg` 可选。格式层声明 required/primary，底层 contentio 只按 Ref 读写。

## Reader、Writer 与调用边界

接口不负责 Engine registry、凭据、权限、格式探测、临时目录、缓存、DTO 或提交策略。需要事务、清理或整组提交时由具体 Engine writer、模块编排或格式 writer 负责。完整文件发布由 `NewFilePublicationProvider` 承接，contentio.Writer 不增加 Commit/Abort。普通流写入成功不等于完整文件命名发布。

```text
Meta/Manager/Transfer 编排
  -> 按 capability、权限和连接信息构造 Reader/Writer
  -> 对 multi 传递 []format.RelatedRef
  -> FormatPlugin 解码/编码
  -> info provider/content reader 归一平台语义
  -> 业务模块组装结果
```

## 与 common/dataitem 的关系

`common/dataitem` 识别 item 边界、layout、primary、related refs 和 claims。`common/contentio` 只负责按 Ref 访问。对 `layout=multi`，`meta_item.full_name` 只是 primary，真实读取和重扫必须优先使用 `attributes.item.refs`。refs 缺失或非法时应回扫修正，不在 format provider 内重新枚举 sibling。

| 层级 | 负责 | 不负责 |
| --- | --- | --- |
| dataitem | item 边界、layout、refs、claims | 打开流、凭据、权限 |
| contentio | Ref 读写、列举 scope、Range | item 边界、格式、权限和 Engine 连接 |

## 表格来源与三类调用

| 来源 | 抽象 | FormatPlugin |
| --- | --- | --- |
| single/multi content table | Reader，multi 另传 RelatedRef | 是 |
| scope 表 | Reader + Lister + scope Ref | 是 |
| engine-native 表 | batch/session | 通常否 |

上层用 `TableInfoProvider`、`TableSampleReader`、`TableReaderProvider` 获取字段、样本、分页和空间语义。Transfer 全量读取 whole scope 必须使用 Meta 已确认 scope ref 和 `ScopeTableReaderProvider`，不能以 sample reader 冒充。

## Runtime 适配边界

格式必须运行在受控 Workflow Runtime 时，唯一例外是 `RuntimeContainerInfoProviderFactory`/`RuntimeScopeTableProviderFactory`。调用方从已确认 locator 和 Engine Instance 派生 `addp.workflow.access-plan/v1`，再绑定 Provider。Runtime 只返回有界 child 索引和格式摘要，不解析 ADDP locator、不读取 System、不保存 Engine ID、Runtime URL 或凭据。普通格式继续使用进程内 contentio，禁止同一格式同时保留 contentio 解码和本地 CLI 主路径。

ENVI 的 `source.kind=file` 表达主入口，`related_files` 只列 Meta 已确认的 header/auxiliary 真实路径。头文件、主数据和可选 `.aux.xml` 共享同一连接，受 1 MiB/512 MiB 等预算约束，失败只撤销本次私有暂存，不删除其他文件。访问计划是执行期 I/O 参数，不是 Grant、Meta 组成或当前授权裁决。

## Engine-native 与所有权

EngineCatalog、CatalogFacts、stream/range read/write、batch read/write 等 Engine 能力必须经 contentadapter 或模块编排适配，不能直接成为 FormatPlugin 输入。Engine capability 决定是否可构造 contentio，FormatPlugin 决定如何解码，info provider 决定平台语义，Manager/Transfer 决定业务结果。任何底层 Provider 直接接 Engine ID 并自行构造读取器都会混入 registry、凭据、权限和连接池，违反单一所有权。

## 设计约束

1. FormatPlugin、info provider 和 content reader 的直接输入不是 Engine ID。
2. Manager/Frontend DTO 不进入 contentio。
3. contentio 不依赖 common/format、engine plugin、MinIO SDK 或具体存储。
4. multi 组合、权限、提交和清理由上层显式负责。
5. 新增格式必须同步 RelatedRefSpec、读取/写入 Provider、Meta refs 和验收边界。

## 兼容旧链接

<!-- 目录迁移后保留的历史片段名，正文以现行章节为准。 -->
<a id="命名和位置"></a>
<a id="调用链"></a>
