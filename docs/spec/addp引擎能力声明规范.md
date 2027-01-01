# ADDP 引擎能力声明规范

[返回引擎总入口](../concepts/addp引擎体系图.md) · [返回插件接口](addp引擎插件接口规范.md)

能力声明是引擎与 Provider 的机器契约。声明必须与实际接口、运行时和验收一致，缺少实现时写 `unknown` 或 `not_supported`，不能按引擎类型、名称或历史经验推断。

## 1. 基本原则

每个 Engine 保存 `schema_version=engine.capabilities/v1`、实例探测结果、版本、目录模型、存储能力、计算能力、限制和扩展。`engine_family` 只作粗分类。System 以实例探测和 Provider 生成普通 API、目录和版本事实；业务模块消费声明，不自行复制能力表。

平台登记的独立格式引擎使用 `engine_type=format_runtime`、`engine_family=format` 和 `extensions.format_plugins`。System 只接收独立 [HTTPS 格式服务](addp外部格式插件协议.md#登记独立-https-runtime)的发布清单，不据此授予工作流、存储或写入能力。启用范围由平台核准和租户绑定决定。

能力生命周期为探测、登记、展示、实际调用和验收。连通、健康或目录可见不证明字段事实、内容读取、写入、CDC 或空间能力。未安装使用 `not_installed`，未知使用 `unknown`，不得用 `engine_unavailable` 掩盖声明缺口。

## 2. 顶层结构

| 字段 | 责任 |
| --- | --- |
| `schema_version` | 固定契约版本 |
| `engine_type`/`engine_family` | 实例类型和粗分类 |
| `limits` | Provider 的结构化执行边界 |
| `storage` | 目录、Facts、内容读写、会话、变更流和恢复能力 |
| `compute` | 普通/联邦/图查询、Workflow、Script、Inference |
| `extensions` | 引擎特有扩展，不能替代核心字段 |
| `not_supported` | 容易误判但明确不支持的能力 |

### limits

`limits` 只描述真实执行边界。当前稳定项是 `table_write.decimal`，要求显式 precision/scale，字段省略不代表可无限写入。MySQL/TiDB/OceanBase 为 65/30，Oracle/Doris/ClickHouse 为 38/38，实际以 Provider 声明与真实库建表复核为准。

## 3. 目录与存储

### EngineCatalogModelSpec

`storage.catalog_model.path_version` 固定 `catalog.path/v1`。模型声明 `root_term`、`levels.term`、`kinds`、`role=branch|leaf`、`optional` 和 `i18n_key`。推荐模型如下：

| 引擎 | 模型 |
| --- | --- |
| PostgreSQL | server → schema → table/view/materialized_view |
| MySQL/Doris/ClickHouse | server → database → table/view |
| MongoDB | server → database → collection |
| Neo4j | server → database → graph |
| FalkorDB | server → graph |
| S3/MinIO/RustFS | service → bucket → prefix → object |
| NFS | root → directory → file |
| Kafka | service → topic |

模型与 Provider 返回必须完全一致。Provider 决定可浏览、Facts、采样和内容读取，Meta 不按 family 写特例。

### Catalog 与 Facts

`catalog` 声明实时目录、搜索、过滤和系统噪声过滤；`facts` 分别声明 field_info、statistics、indexes、constraints、partitioning、spatial_facts、sampling 和 native_facts。某一子能力为 false 或缺失时，调用方不能从 Provider 私有字段推导。

### StoreCapability

| 能力 | 绑定接口 | 边界 |
| --- | --- | --- |
| `stream_read/write` | ContentReadable/Writable | 单对象/文件流，不自动具备 Range 或恢复 |
| `range_read/write` | RangeReadable/Writable | 真实 offset/length 或写入接口才可声明 |
| `key_value_read` | KeyValueReadable | 只读有界 key、类型、长度、TTL，不声明表语义 |
| `batch_read/write` | BatchReadable/Writable | 固定 schema 的有界批次 |
| `table_read_session/write_session` | TableRead/WriteSession | 同一会话连续批量读写 |
| `record_read_session` | RecordReadSession | 动态 record，不提升 collection 为 table |
| `encoded_record_read_session` | EncodedRecordReadSession | `formats` 必须非空且稳定 |
| `table_write_prepare` | TableWritePreparer | 表定义和安全演进，不包含业务行写入 |
| `table_upsert` | TableUpsert | 稳定键、单批事务和幂等必须同时声明 |
| `bounded_watermark_read` | BoundedWatermarkRead | execution 冻结上界和稳定位置 |
| `change_stream_read` | ChangeStreamReader | partition seek、pause/resume/close 和 position types |
| `partitioned_table_change_apply` | PartitionedTableChangeApply | 业务行与 ledger 同事务提交 |
| `delete` | ResourceDelete | 只表达原生删除，不决定级联和回收策略 |
| `table_spatial_encoding` | 读写 Provider | 标准 EWKB/GeoJSON 等协商编码 |

`read`、`write`、`transactions` 和 `atomic_rename` 不放在 Store 顶层。Range、delete、resume、CDC、空间编码各自独立声明，不能由普通流读写推导。

PostgreSQL/MySQL/PostGIS 的空间 Provider 以 EWKB/GeoJSON 和 read_transform 协商，Oracle 只声明已实现的 EWKB。MySQL 首期限二维，Z/M 拒绝。空间函数必须与 `SpatialFeatureReadProvider` 双向匹配，不暴露数据库私有二进制。

`bounded_watermark_read` 的上界与 execution 绑定，游标字段必须是非空主键或适用唯一约束。`table_upsert` 要求唯一键校验和重复批次幂等。`change_stream_read` 不包含解码、目标应用或 exactly-once。`partitioned_table_change_apply` 必须声明 `atomic_position_commit`、`monotonic`、position types 和 operations，`skip` 只能在 DLQ 已持久化后推进 ledger。

### Checkpoint/Resume

普通流读、批读、Range 和进程内 cursor 不自动获得恢复能力。只有同时具备 fingerprint、schema、排序、条件、快照、提交边界和幂等语义的 Provider 才能声明 ResumeMarker。未实现 ResumeMarker 时必须明确 unsupported，不能忽略标记后从头执行。

## 4. ComputeCapabilities

普通查询统一使用 `QueryRuntimeProvider.PrepareQuery()`，联邦查询必须有 `FederatedQueryRuntimeProvider` 和 `runtime_api`，图查询走专用 provider。参数声明必须真实绑定类型化值并拒绝缺失／未知／未使用参数。业务窗口需声明 relation、timestamp、UTC 和 `[start,end)`。

Workflow 必须有 `WorkflowRuntimeProvider` 或 `HTTPWorkflowRuntimeProvider`，Script 必须有 `ScriptRuntimeProvider`，Inference 必须有 `InferenceRuntimeProvider`、`runtime_api=addp.inference/v1` 和非空 operations。Notebook 派发、交互 Session 和排队任务边界见任务契约，不由 capability 声明扩权。

## 5. 展示、校验与发布

System 生成 `capabilities_view`，用 `label_key`、`description_key`、`reason_key`、`value_key` 和参数供前端解释。主展示以业务结论为主，JSON 视图保留技术字段。未知结构可展示 key-value，不把 false、空数组和未安装混为失败。

校验规则：

- catalog supported 必须有 EngineCatalogProvider；facts supported 必须有 Facts 或明确采样 Provider；目录模型与 Provider 返回完全一致。
- Store 子项按接口双向校验；变更流 position types、分区应用 operations、upsert idempotent、encoded formats 必须非空且已实现。
- Query、Workflow、Script、Inference 的 capability 与 Provider 必须双向一致。离线 checker 只检查已存结构，不证明实时实例可执行。
- 普通 API、自注册和 Registry 能力由实例探测生成，旧结构不兼容，不能从类型推断未声明能力。
- Runtime 注册失败不影响通用 readiness，但实际调用必须报告不可用；健康通过不能替代能力验收。

## 6. 示例与首版边界

PostgreSQL 以 server→schema→table 声明目录、字段、统计、约束、空间和批读；MinIO 以 service→bucket→prefix→object 声明 stream/range read，拒绝 real_directory/range_write；Kafka 以 service→topic 声明 partitioned change stream，仅支持声明的 offset 位置。Elasticsearch 首期只声明 service→index、Mapping Facts、精确计数和 RecordReadSession，不声明写入、CDC、空间或完整 `_source` 结构。

验证必须区分声明、Provider 接线、真实引擎调用、页面消费和 Hosted 产品验收。固定版本、失败、未覆盖和旧链接按对应专题保留。

<a id="原生实例概况"></a><a id="服务发布能力"></a><a id="一、基本原则"></a><a id="实例探测与版本"></a><a id="原生引擎准入"></a><a id="空间工作区"></a><a id="二、顶层结构"></a><a id="2.1-limits"></a><a id="三、storagecapabilities"></a><a id="3.1-enginecatalogmodelspec"></a><a id="3.2-enginecatalogcapability"></a><a id="3.3-enginecatalogfactscapability"></a><a id="3.4-storecapability"></a><a id="checkpoint--resume-能力"></a><a id="四、computecapabilities"></a><a id="五、能力展示模型"></a><a id="八、校验规则"></a><a id="九、示例"></a><a id="elasticsearch-首版能力边界"></a>


<!-- 兼容旧链接：主题已归并到现行规范，保留旧锚点。 -->
<a id="21-limits"></a>
<a id="31-enginecatalogmodelspec"></a>
<a id="32-enginecatalogcapability"></a>
<a id="33-enginecatalogfactscapability"></a>
<a id="34-storecapability"></a>
<a id="41-querycapability"></a>
<a id="411-分析计算能力"></a>
<a id="42-workflowcapability"></a>
<a id="43-scriptcapability"></a>
<a id="44-inferencecapability"></a>
<a id="checkpoint-resume-能力"></a>
<a id="一基本原则"></a>
<a id="三storagecapabilities"></a>
<a id="九示例"></a>
<a id="二顶层结构"></a>
<a id="五能力展示模型"></a>
<a id="八校验规则"></a>
<a id="四computecapabilities"></a>
