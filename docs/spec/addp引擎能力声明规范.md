# ADDP 引擎能力声明规范

本文规范结构化引擎能力声明。原生实现见[引擎插件接口规范][doc1]，目录、ResourceLocator 和指纹见[存储引擎路径规范](addp存储引擎路径体系规范.md)。

按主题查阅：[实例探测与版本](#实例探测与版本) · [原生引擎准入](#原生引擎准入) · [空间工作区](#空间工作区) · [存储能力](#三storagecapabilities) · [计算能力](引擎计算能力声明.md#四computecapabilities) · [校验规则](#八校验规则)。

### 原生实例概况

`instance_overview` 由 `InstanceOverviewProvider` 提供按需原生统计。缺失或 false 不开放。不可沿用表级 `facts.statistics`。返回指标 key、单位、范围及名称（`database/server/account`）、语义（`gauge/counter/rate`）和状态（`available/permission_denied/unavailable`）。只有 available 含 value，HTTP 整数用十进制字符串，缺值与零分开。System 绑定实际 Engine ID、配置 version 与查询完成时间，不存历史或改连接状态。查询不调用 Monitor、写源或读取 DataItem 内容。

原生 PostgreSQL 提供当前库大小、连接数、累计提交／回滚。Redis 提供所选逻辑 DB 键数和可选 INFO 的服务内存、连接、即时命令率。MinIO 只报当前账号可列桶数，与默认 bucket 或桶内容授权无关。兼容插件须独立准入。MinIO 容量和对象数仍处技术准入，禁遍历对象、缺统计补零或用外部采集补值。分组缺权只记 permission_denied，不提权、换凭据或标离线。

声明版本固定为 `engine.capabilities/v1`。

## 服务发布能力

`serving` 与 `storage`、`compute` 并列。一个实例的服务发布能力由若干完整发布组合组成，每个组合同时限定来源类型、来源中的对象类型、服务类型、协议及其版本和操作。消费者按一个组合整体匹配；不得将不同组合中的字段拼接成可发布能力。可选对象以本次选定来源为范围。发布能力的声明、实例可用性、来源访问权限和发布功能权限分别判定。

同一来源的地图出图与底层要素数据发布分别声明。只有能履行对应管理操作的适配器才可声明发布组合；仅可读取现有 WMS 的实例走已有服务注册。协议发现文档给出的调用能力不证明发布管理权。实例上线范围依正式适配器及相应验证确定。[Service 发布案例和绑定边界](../../service/docs/service核心概念和架构设计.md#多服务引擎发布)

## 一、基本原则

- 能力取实例原生事实及实际 Provider 承诺。Engine Catalog、Facts、Store、Query、Workflow、Script 分开声明。有可调用能力须有对应 Provider 或明确执行面。
- 官方介质夹具、`common/engine/certification` 协议测试只供技术认证。生产进程能合法加载独立插件及 Provider 后才可登记 `engine_type`、创建实例或发布能力。
- 跨模块 DTO 原样投影 System 保存的 `capabilities`。Meta／Manager 等消费方按字段与接口判断，不按 `engine_type`、`engine_family` 或名单猜测。
- 原生查询、完整来源证明和实际执行绑定各自核验。兼容或转发不继承原生授权读取准入。来源未知、不完整或无法绑定须在首读前拒绝。Security 未命中或隐藏无权引擎不构成授权。见[引擎插件接口规范][doc1]。
- 核心只表达引擎与 Provider 能兑现、已有消费方的能力。模块适配、执行参数和 UI 派生入口由各自维护。引擎独有事实放 `extensions`，不得覆盖核心字段。

### 实例探测与版本

`Capabilities()` 给离线模板，System 保存或刷新时执行可选的实例只读解析，并将结果以 JSONB 写入 `system.engines.capabilities`。探测不进模块启动／readiness，System 就绪后逐实例刷新。失败留最后一次成功声明并记失败，不清空、不影响其他实例。新建、改连接／凭据和显式测试可以同步返回失败。仅改名称、描述或生命周期不探测、不要求在线。

在线通用引擎的周期检查和已保存连接的手动测试成功后，System 同步核对插件静态能力。需要实例解析的插件仍在启动、恢复在线等完整刷新时探测，避免每轮重复访问来源。测试临时连接参数不更新登记。

按已校验的结构比较能力，JSONB 键序及空白不推进 Engine 聚合版本。健康检查、手动测试和恢复在线时，等价能力只更新连接观测，保留既有快显的来源版本。真实变化推进版本，继续按源授权及成果读取规则复核。

同一地址的 Runtime 自注册沿用永久 Engine ID，校验并完整刷新声明，删除已撤下的接入类型。保留管理员维护的名称、描述、启用状态、地址、凭据及最新连接观测。相同能力不升版本。真实变化按实例乐观锁局部更新并发 Engine update 事件。删除中拒绝注册。

### 原生引擎准入

各条目只列已声明能力、介质及排除项。原生目录、写入失败、事务与复用条件分别见[目录事实][doc3]、[Store][doc2]、[有界水位与幂等][doc4]及[查询运行时](addp引擎插件接口规范.md#queryruntimeprovider)。

- **Oracle。** Catalog、Facts、参数 SQL、BatchRead、TableReadSession、普通表准备／写入／删除及基础空间 Facts、EWKB 读写。普通写会话可处理 `MDSYS.SDO_GEOMETRY`，不注册 SDE 或改 geodatabase 系统表。CDC 目标另声明分区原子应用，捕获归 Transfer，普通 Engine 不声明 `change_stream_read` 或 SDE 逻辑变化源。见[Oracle CDC 与 bounded 写入边界](tasks/CDC事件与源类型.md#oracle-cdc-与-bounded-写入能力)。
- **OceanBase（MySQL 模式）与 TiDB。** 均声明 database/table 目录、字段／统计 Facts、参数 SQL、BatchRead、非空间有界水位、表准备／写会话／删除和幂等 upsert。不声明 BatchWrite、CDC、分区应用或空间，也不由协议推导 Oracle 模式、MySQL replication 或 TiCDC。OceanBase 限真实 MySQL 模式认证。TiDB 普通路径以 8.5.8 T2 为首版证据，普通查询用 `validated_statement`，水位只在 Snapshot Isolation 执行 Provider 生成的 SELECT。InnoDB 是兼容元数据，不等同存储引擎。分析能力另验。[TiDB 只读边界](addp引擎插件接口规范.md#联邦查询运行时) · [分析计算能力](引擎计算能力声明.md#411-分析计算能力)。
- **GaussDB。** `engine_type=gaussdb`，固定混合云开发者版 10.0、gaussdb-go v1.0.0-rc1。仅非空间 schema/table 目录、基础字段及主键 Facts、BatchRead、TableReadSession、QueryReadSession 和参数化只读 SQL。独立 Driver 识别已认证内核，用数据库只读事务。不声明写入、COPY、TableResult、水位、空间、CDC、索引／分区或 PostgreSQL 扩展。真实 Provider 与 System／Meta／Manager 消费分别经 T2／T4，Business 生命周期与协议认证不代替消费验收。
- **HighGo。** `engine_type=highgo`，限 V4.5 SM3、非空间 schema/table 目录、字段／索引／命名约束／字段分区 Facts、BatchRead、TableReadSession、QueryReadSession、参数只读 SQL。写侧为非空间 TableWritePrepare、BatchWrite、COPY TableWriteSession、可见普通表 Delete。无任意写 SQL、upsert、空间、CDC 或分析编译。[原生回滚和不级联删除][doc5]。原生隔离提交／回滚与 PostgreSQL 协议回归分别取证，JDBC 调查不代替 Go Provider。
- **KingbaseES。** 仅 `DB_MODE=pg`、V9R1C10 `V009R001C010B0004`，声明 schema/table 目录、普通表 Facts、参数 SQL、BatchRead、TableReadSession、QueryReadSession、非空间水位、表准备／写会话／删除和 upsert。仅显式转发已验 PostgreSQL wire/catalog、`lib/pq`、COPY、repeatable-read、`ON CONFLICT(keys)`。系统对象过滤覆盖枚举、计数和精确目录。无 PostGIS、GIS、CDC、PG 扩展、分区变化应用、其他数据库模式或 openGauss MERGE。扩展须同固定介质、合法 License 并完成 T5／T2。
- **DM8。** 固定官方 ARM64 介质及同版 Go 驱动，Linux ARM64 Docker 真实 T2。声明 schema/table 目录、字段／统计／主键和唯一约束 Facts、参数只读 SQL、BatchRead、TableReadSession、QueryReadSession、非空间水位、表准备／写会话／删除和 upsert。独立 dameng SQLDialect 使用 `?`，upsert 用原生 MERGE。无空间、CDC、分区应用、Oracle Provider、宿主 macOS 数据面或通用 ARM64／生产认证。无官方驱动时不得执行或报告在线。
- **StarRocks。** `engine_type=starrocks`，仅 3.5.21 的 `default_catalog` 内部普通表目录、字段／有序主键／统计 Facts、BatchRead 和参数只读 SQL。`validated_statement`、专用 SELECT 账号、服务端绑定，Decimal 取固定协议元数据并保留 QueryResult.Fields。无视图、外部 catalog、游标、取消、跨批快照、写入、空间、CDC 或 Spark。原生协议准入、Provider T2 与平台 T4 分开认定。
- **Doris／ClickHouse。** database/table 目录、Facts、SQL、BatchRead、TableReadSession，非空间表准备／写会话／删除。可作 snapshot 目标，无 BoundedWatermarkRead、TableUpsert、空间或 CDC 声明。

### 空间工作区

`extensions.spatial_workspaces` 供 System 识别空间工作区、执行显式高危启用及选择 Provider。`can_enable` 表示具备启用条件，实际动作仅由 System 入口执行。调用方不改能力 JSON。SuperMap 两种 kind 分开声明，不合并为 `sdx+`。

**ArcGIS。** `arcgis/sde` 由 Oracle 字典只读探测。同一 `SDE` owner 须同时可见 `TABLE_REGISTRY`、`GDB_ITEMS`、`GDB_ITEMTYPES`、`GEOMETRY_COLUMNS`。`STATES`、`STATE_LINEAGES`、`VERSIONS`、`LAYERS` 另记为版本化和要素类证据。仅 schema、单表或 `SDO_GEOMETRY` 列不足。登记 `backend_engine_type=oracle`、`can_enable=false`、`risk_level=high`，缺组合为 `state=not_detected`，字典可见但核心表拒读为 `state=permission_denied`。不改变 `storage.store` 或开放启用／change_stream_read。后续数据面沿[独立逻辑变化源][doc5]。

SuperMap workspace kind 固定如下：

| `ecosystem/kind` | 前置条件 | geometry 存储 | ADDP table Provider |
| --- | --- | --- | --- |
| `supermap/sdx_postgis` | PostgreSQL 已启用 PostGIS，且实例未启用 `sdx_postgresql` | PostGIS geometry | PostgreSQL/PostGIS 原生 Provider，SuperMap 生命周期操作可附加 Workspace Controller |
| `supermap/sdx_postgresql` | PostgreSQL 可与 PostGIS 扩展共存，实例不得启用 `sdx_postgis` | SuperMap 私有 geometry，默认业务 schema 为 `sdx` | `bound_runtime_engine_id` 指向的兼容 Workflow Runtime 通过 SDK 读写，边界编码为 EWKB |

同一 PostgreSQL 实例的两种 SuperMap workspace 互斥，检测其一即禁启另一。PostGIS 扩展可与任一种共存。

`supermap/sdx_postgresql` 的 `bound_runtime_engine_id` 是 Transfer table session 与 Meta Facts 的唯一长期绑定。按[工作流能力][doc6]查 System 同租户 Descriptor。缺失、不可见、非 active、协议或 direct 算子不符即拒绝，不换实例或退回 PG 私有 Blob。

`capabilities_view` 归 System 生成，主页面只消费[展示模型](#五能力展示模型)。

修改 `engine.capabilities/v1`、能力展示 API 或模型时，同步核本规范、[引擎插件接口规范][doc1]、`system/docs/tables/engines表.md` 和使用能力的 Manager 文档。

---

## 二、顶层结构

Go 类型以 [capabilities.go](../../common/engine/plugin/capabilities.go) 为准。本文保留字段语义、Provider 一致性与 JSON 示例。下文 Store、Compute 和目录字段同样由该文件定义。

| 字段 | 说明 | 保留要求 |
| --- | --- | --- |
| `schema_version` | 能力声明结构版本，必须为 `engine.capabilities/v1`。 | 必须保留。 |
| `engine_type` | 插件类型，如 `postgresql`、`minio`、`neo4j`、`inference_runtime`。 | 必须保留。 |
| `instance_overview` | 原生实例概况。 | 可选，由 [InstanceOverviewProvider](#原生实例概况) 提供。 |
| `engine_family` | 主引擎族，如 `tabular`、`dynamic_schema`、`key_value`、`graph`、`object`、`file`、`event_stream`、`workflow`、`script`、`inference`。 | 必须保留，但只作为粗分类。 |
| `storage` | 存储、目录、元数据、内容访问能力。 | 具备存储能力的引擎必须声明。 |
| `compute` | 查询、工作流、脚本与推理能力。 | 具备计算能力的引擎必须声明。 |
| `limits` | Provider 执行面的结构化边界；当前只定义 `table_write.decimal`。 | 可选，有真实调用方时声明。 |
| `extensions` | 引擎特有扩展。 | 可选，不得替代核心字段。 |

Meta 据 `EngineCatalogModelSpec` 与实际 Provider 决定目录扫描、内容读取及动态采样。`engine_family` 仅粗分类，消费规则见[目录模型](#31-enginecatalogmodelspec)。

Redis 声明 `engine_family=key_value`、`server -> keyspace`、Catalog／Facts 和 `storage.store.key_value_read`。一个连接指定库即一个 leaf，空库也返回，目录不全量 SCAN。Meta 登记单个 `data_type=key_value` 数据集，无表、记录集合、查询或写入声明。键浏览和样本属内容读取。连通不证明 key 权限。[原生键值读取][doc2]。

### 2.1 Limits

`limits` 只声明 Provider 实际执行的边界，消费方以字段是否存在为准。引擎类型、模块策略及经验默认值不参与推断。

当前稳定结构为：

```json
{
  "limits": {
    "table_write": {
      "decimal": {
        "requires_explicit_precision_scale": true,
        "max_precision": 65,
        "max_scale": 30
      }
    }
  }
}
```

- `table_write.decimal` 要求实际 `TableWritePreparer`。`requires_explicit_precision_scale=true` 要求成对显式声明，不以默认值收窄无界 decimal。

- `max_precision` 必须为正整数；`max_scale` 必须为非负整数，且不得大于 `max_precision`。字段省略表示该维度无统一上限。
- MySQL、MySQL 模式 OceanBase、TiDB 声明显式 precision/scale，最大 65／30。Oracle、Doris、ClickHouse 为 38／38。数值是 Provider 的写入边界。Transfer 只消费该声明。新增或调整须有单测和真实库建表后 precision/scale T2。

---

## 三、StorageCapabilities

`storage` 表达存储能力。主类型用顶层 `engine_family`，无 `storage.families`。

| 字段 | 说明 | 保留要求 |
| --- | --- | --- |
| `catalog_model` | 目录层级稳定模型，决定页面树、路径解析、扫描范围和指纹计算。 | 具备 catalog 的存储引擎必须声明。 |
| `catalog` | 是否能实时列出引擎里的 catalog branch / leaf。 | 需要浏览或扫描真实目录时声明。 |
| `facts` | 是否能描述 catalog leaf 的字段、统计、索引、约束、空间信息或原生属性。 | Meta 扫描和资产描述需要时声明。 |
| `store` | 内容访问方式，如流式读、范围读、批量读写。 | 需要预览、导入导出或内容访问时声明。 |
| `semantics` | 补充稳定机器语义，如 `bucket`、`prefix_listing`、`object`。 | 可选，仅在核心字段不足以表达差异且有调用方时声明。 |
| `not_supported` | 显式声明容易误判但不支持的能力，如 `real_directory`、`range_write`。 | 可选，对容易混淆的引擎建议声明。 |

### 3.1 EngineCatalogModelSpec

`path_version` 当前固定为 `catalog.path/v1`。

| 字段 | 说明 |
| --- | --- |
| `path_version` | 目录路径模型版本。 |
| `root_term` | 结构根语义，如 `server`、`service`、`root`。 |
| `levels.term` | 层级语义，如 `bucket`、`prefix`、`object`。 |
| `levels.kinds` | 该层可能出现的节点类型，如 `table`、`view`、`object`。 |
| `levels.role` | catalog 结构角色，只允许 `branch` / `leaf`。 |
| `levels.optional` | 该层是否可省略。 |
| `levels.i18n_key` | 展示层使用的原生术语国际化 key。内置模型必须声明，推荐格式为 `engine.term.<term>`。 |

推荐层次：

| 引擎 | 层次模型 |
| --- | --- |
| PostgreSQL | `server -> schema -> table/view/materialized_view` |
| MySQL / Doris / ClickHouse | `server -> database -> table/view` |
| MongoDB | `server -> database -> collection` |
| Neo4j | `server -> database -> graph` |
| FalkorDB | `server -> graph`；Redis database 固定在连接身份中 |
| S3 / MinIO / RustFS | `service -> bucket -> prefix -> object` |
| NFS | `root -> directory -> file` |
| Kafka | `service -> topic` |

`root_term` 是结构根。`levels[0]` 从业务 branch 开始（如 schema、bucket、directory）。界面展示完整层次时可加根，`levels` 本身不含根。

`storage.catalog_model` 对外发布目录模型，与 `EngineCatalogModelProvider.EngineCatalogModel()` 的返回必须完全一致。

`levels.term` 供机器使用，UI 优先用 `levels.i18n_key` 展示 Schema、数据库、Bucket、目录等原生术语，避免公开内部 `catalog node`。

模型定义层级及角色，Provider 定义可执行的浏览、Facts、采样和内容读取。上层按二者决策，不维护 family 专属目录。见[目录路径与转换](addp引擎插件接口规范.md#enginecatalogmodelprovider)。

### 3.2 EngineCatalogCapability

| 字段 | 说明 | 保留要求 |
| --- | --- | --- |
| `supported` | 插件是否能提供统一 catalog 浏览。 | 声明 catalog 时必须保留。 |
| `real_time` | 目录是否来自真实引擎实时查询，而不是平台扫描快照。 | 声明 catalog 时必须保留。 |
| `supports_search` | catalog 浏览是否支持搜索。 | 可选，有 Provider 和调用方时声明。 |
| `supports_filter` | catalog 浏览是否支持过滤。 | 可选，有 Provider 和调用方时声明。 |
| `system_filtering` | 是否能过滤系统库、系统 schema、实例已识别的厂商系统表等噪声。 | 数据库类引擎建议声明。 |
| `node_kinds` | catalog 可能返回的节点类型集合。 | 建议声明。 |

### 3.3 EngineCatalogFactsCapability

| 字段 | 说明 |
| --- | --- |
| `supported` | 是否能描述叶子数据项。 |
| `field_info` | 是否能获取字段、列或文档字段信息。 |
| `statistics` | 是否能获取行数、大小、采样统计等统计信息。 |
| `indexes` | 是否能获取索引信息。 |
| `constraints` | 是否能获取主键、唯一约束、外键等约束信息。 |
| `partitioning` | 是否能获取表分区策略、分区键和分区数量等正式分区事实。 |
| `spatial_facts` | 是否能获取空间字段、SRID、范围等空间事实。 |
| `sampling` | 是否需要或支持通过采样推断结构。 |
| `native_facts` | 是否能获取引擎原生事实，如对象大小、ETag、修改时间、存储类别等。 |

字段、约束、统计、索引、分区、空间、采样和原生详情分别声明。`constraints=true` 要求至少一类正式约束，`partitioning=true` 要求正式 `TablePartitioningFacts`。Provider 实现或私有 `native` 不证明其他子能力。[Facts 取值约束][doc3]。

### 3.4 StoreCapability

| 字段 | 含义 | 必须对应的 Provider |
| --- | --- | --- |
| `key_value_read` | 读取一个 key 的有界原生样本和实时类型、长度、TTL，不声明表或记录集合能力。 | `KeyValueReadableProvider`，能力与接口做双向校验 |
| `stream_read` | 顺序流式读取单个对象、文件或二进制内容。 | `ContentReadableProvider` |
| `stream_write` | 顺序流式创建或覆盖单个对象、文件内容。 | `ContentWritableProvider` |
| `new_file_publication` | 校验完整字节后无覆盖发布精确叶子，分开取证、核清未知结果和清理。IAM 权限另核。NFS 准入见[同目录临时文件与发布](providers/存储读写与变更流.md#storeprovider)。 | `NewFilePublicationProvider` |
| `range_read` | 从指定 byte range 读取内容。 | `RangeReadableProvider`，或 `OpenContent()` 明确支持 offset / length |
| `range_write` | 向指定 byte range / offset 写入内容。 | `RangeWritableProvider` |
| `delete` | 删除 catalog leaf 或空 branch 对应的外部资源。 | `ResourceDeleteProvider` |
| `batch_read` | 一次有界固定 schema 读取。动态记录、图样本及图查询各走专用接口。 | `BatchReadableProvider` |
| `table_read_session` | 打开一次表读取会话并连续读取批次，避免大表 `LIMIT/OFFSET` 翻页退化。 | `TableReadSessionProvider` |
| `record_read_session` | 打开一次动态 schema 记录游标并连续读取原生 record；collection 不因此获得 table 语义。 | `RecordReadSessionProvider` |
| `encoded_record_read_session` | 按声明的类型保真交换格式连续读取已编码动态记录；`formats` 必须列出稳定格式标识。 | `EncodedRecordReadSessionProvider` |
| `table_read_spatial_transform` | 读取表时是否可通过 read hints 执行空间 CRS 转换。该字段是早期布尔声明，后续优先使用 `table_spatial_encoding.read_transform`。 | `BatchReadableProvider` / `TableReadSessionProvider` |
| `batch_write` | 按批次写入结构化 item。 | `BatchWritableProvider` |
| `table_write_session` | 打开一次表写入会话并连续写入批次，避免每批重复建立 COPY / bulk load 会话。 | `TableWriteSessionProvider` |
| `table_write_prepare` | 命名空间、表定义及安全演进准备。业务行写入和 replace／append 策略另行处理。 | `TableWritePreparer` |
| `bounded_watermark_read` | 在一致性读边界内冻结单字段或复合 watermark 上界，并稳定读取 `(committed, upper_bound]`。 | `BoundedWatermarkReadProvider` |
| `change_stream_read` | 按 partition position seek 并持续 poll 原始变化记录，支持受控 pause/resume/close。 | `ChangeStreamReaderProvider` |
| `table_upsert` | 按稳定键批量新增或更新；`idempotent=true` 表示同一批重复应用得到相同目标状态。 | `TableUpsertProvider` |
| `partitioned_table_change_apply` | 将单 partition 的 mapped table changes 与目标 apply ledger position 在同一数据库事务提交；必须声明支持的 position types 和 operations。 | `PartitionedTableChangeApplyProvider` |
| `table_spatial_encoding` | Provider 边界可交换的 geometry 行编码。 | 读侧 BatchReadableProvider／TableReadSessionProvider，写侧 BatchWritableProvider／TableWriteSessionProvider |

`read`／`write` 总开关及 `atomic_rename`、`transactions`、`formats` 不进 Store 顶层。`delete` 只表达原生资源删除，回收流程、级联及业务策略另行裁决。

`table_spatial_encoding` 只声明 Provider 边界的标准几何行值。PostgreSQL／PostGIS 与 MySQL 声明 `geometry_read_encodings=["ewkb","geojson"]`、`geometry_write_encodings=["ewkb"]`、`read_transform=true`、`native_spatial_functions=true`。Oracle 两向均为 EWKB，声明原生空间函数，未声明 transform。不得暴露数据库私有二进制或从普通 batch／DDL 推导空间编码。MySQL 8 限二维，Z/M 拒绝。见[Oracle 能力登记](../../common/engine/plugins/oracle/plugin.go)。

`native_spatial_functions=true` 与 `SpatialFeatureReadProvider` 双向校验。按稳定 identity field 精确读取单要素，返回 EWKB、centroid EWKB、SRID 和 SpatialInfo。原生函数与轴序归插件，不形成第二套表读取路径。见[Store 接口][doc2]。

`bounded_watermark_read` 须冻结 execution 上界，并从实读行生成稳定位置。单字段游标只读新增，水位字段精确匹配非空主键或唯一约束。复合游标可读新增及更新，tie breaker 同样须精确匹配非空主键或适用唯一约束。`table_upsert` 须承诺唯一键校验及单批事务幂等，普通读写声明不包含这两项。PostgreSQL、MySQL、MySQL 模式 OceanBase、TiDB、openGauss、KingbaseES 及固定介质 DM8 均声明两项，后五种限非空间。PG／MySQL 空间读取须使用协商后的标准行编码。各引擎的事务、键约束和原生 upsert 见[有界水位与幂等写入][doc4]。

`change_stream_read` 是原始 record／position 读取。业务 Kafka 要求 `partitioned=true`、`seek=true`、`pause_resume=true` 及 `position_types=["kafka_offset/v1"]`。同一 reader 返回每分区 earliest／latest，供 lag 和 retention。能力不包含解码、目标应用或 exactly-once，Infra Kafka 无 System 能力记录。[变更流接口](addp引擎插件接口规范.md#changestreamreaderprovider)。

`partitioned_table_change_apply` 要求原子提交业务行及目标 ledger，并声明 `atomic_position_commit=true`、`monotonic=true`、`position_types=["kafka_offset/v1"]` 与 `operations=["upsert","delete","skip"]`，操作须已实现且去重。业务 Kafka 目标为 PostgreSQL／MySQL。Oracle 同样声明这些操作，范围由 CDC 目标契约限定。`skip` 只在已持久化死信后推进 ledger，不改业务行。目标账本位置、MySQL InnoDB 及同名结构拒绝、Oracle schema 范围见[分区账本](tasks/Kafka连续消费与位点.md#目标应用身份与分区账本)和[Oracle 目标应用](tasks/CDC事件与源类型.md#oracle-目标应用约束)。目标原子提交不构成跨 Kafka／目标／Infra 的 exactly-once。

### Checkpoint / Resume 能力

连续会话、批读和 Range 不自动获得断点恢复资格。契约仅由实际消费标记的 Provider 声明。

1. 读取方使用 `common/resume.Marker`，由 `TableReadSessionOptions.ResumeMarker` 传入、`ResumeMarkerProvider` 输出。须能以同一语义重新打开，关联 `fingerprint` 核资源、schema、排序、条件、选项和快照。

2. 进程内／事务内 cursor 在进程失败后失效。`LIMIT/OFFSET` 可用于从头重跑。缺稳定排序、快照或版本标记时不声明 checkpoint resume。

3. 可续写须有提交边界和幂等语义，`TableWriteSessionOptions.ResumeMarker`／`CommitMarkerProvider` 分别传入、交出标记。普通 INSERT、COPY、对象或文件流写不自动具备。
4. 两类会话未实现 ResumeMarker 时须明确 unsupported，不忽略标记后从头执行。
5. 未来正式声明应在具体 Store 能力中扩展，无独立顶层布尔值。

对象存储通常声明流读与 Range 读，流写、删除依真实 Provider，通常无 Range 写。文件系统按实际 Range 写与删除能力声明。

---

## 四、ComputeCapabilities

按运行时、查询和工作流核对能力，声明须与实际 Provider 匹配。

<a id="41-querycapability"></a><a id="411-分析计算能力"></a><a id="42-workflowcapability"></a><a id="43-scriptcapability"></a><a id="44-inferencecapability"></a>[引擎计算能力声明](引擎计算能力声明.md)

## 五、能力展示模型

System 生成 `capabilities_view` 的 `summary`、`sections` 和 `json_view`，前端按当前语言解释 i18n key。类型见 [capabilities_view.go](../../common/models/capabilities_view.go)。

展示模型决定分组、排序、结论和解释，返回 `label_key`、`description_key`、`reason_key`、`value_key` 与参数。

页面遵循以下展示规则。

- 主展示使用业务结论。空分组、空数组、false 只在影响操作时出现。`schema_version`、`path_version`、`i18n_key`、`supported` 留技术视图。

- `extensions` 存在即展示，未知结构按 key-value。未安装状态用 `not_installed`，不报 `engine_unavailable`。

- PostgreSQL 突出影响能力的 PostGIS、pgvector 等扩展，Topology、Tiger Geocoder 可并入“其他已安装扩展”。
- 完整声明由“查看 JSON”以 key-value 树展示。

---

## 八、校验规则

- 必填 `schema_version=engine.capabilities/v1`。目录声明 `storage.catalog.supported=true` 要求 `EngineCatalogProvider`，返回值须符合 [EngineCatalogModelSpec](#31-enginecatalogmodelspec)。`storage.facts.supported=true` 要求 `EngineCatalogFactsProvider` 或明确采样 Provider。
- 按[Store 能力表及子项](#34-storecapability)核接口、变更流 `partitioned`／`seek`／`pause_resume` 全真及非空 `position_types`。分区应用须 `atomic_position_commit`、`monotonic` 为真，`position_types` 和 `operations` 非空。Range 也可由 `ContentReadableProvider.OpenContent()` 明确支持 offset／length。upsert 须 `idempotent=true`。编码记录 `formats` 非空、去重且已登记。

- 普通查询以 `QueryRuntimeProvider.PrepareQuery()` 为唯一入口，QueryAnalysis 受 `schema_coverage` 约束。联邦须 `FederatedQueryRuntimeProvider` 及非空 `runtime_api`。`TableResultProvider` 和 `QueryReadSessionProvider` 分别与 `compute.query.table_result`、`compute.query.read_session` 双向匹配。禁在查询未支持时声明写表结果，会话须从同一 PreparedQuery 打开。
- `QueryDefinitionChecker`／`TableWriteDefinitionChecker` 为可选离线接口，无 capability 开关。缺接口为 unknown。只用已存结构，不调用 PreparedQuery、实时 Catalog 或采样，也不证明实例可执行。
- `compute.query.parameters.supported=true` 要求每种声明语言实际绑定类型化值，并拒绝缺失、未知或未使用参数。
- `compute.query.business_window` 用于 Develop SQL 业务窗口时，必须同时声明 `relation` 与 `timestamp` 参数类型，`boundary` 固定为 `[start,end)`，`timezone` 固定为 `UTC`，并给出非空的 `relation_binding` 与去重的 `source_types`。当前 PostgreSQL、openGauss 和 KingbaseES 使用 `postgresql_ast` 关系绑定，连接会话须显式采用 UTC。
- 编译期 workflow 须 `WorkflowRuntimeProvider`。外部 `addp.workflow/v1` Runtime 由唯一 `HTTPWorkflowRuntimeProvider` 消费，按[注册探测][doc6]核验。Script 须 `ScriptRuntimeProvider`。Inference 须 `InferenceRuntimeProvider`、`runtime_api="addp.inference/v1"` 及非空 `operations`。

- [Provider](addp引擎插件接口规范.md) 反向校验覆盖目录模型／浏览／Facts／动态采样、具体 Store、变更流、普通／联邦／图查询及各 Runtime。实现须声明能力，`StoreProvider` marker 自身无开关。
- 编译期引擎的普通 API、内部自注册与 Registry 忽略提交的 `capabilities`，按[实例探测与版本](#实例探测与版本)生成。无独立编译插件的 `addp.workflow/v1` 须提交完整声明，System 校验保存，不按类型推断。脚本不提交平行的 `workflow_runtime`／`script_runtime`。旧结构不兼容，可刷新或清空。
- Runtime 就绪后异步注册。System 不预置或等待，注册失败不影响 readiness，实际调用时报告不可用。

---

## 九、示例

以下声明均使用 `catalog.path/v1` 和实时目录。从根到叶，非末级为分支，层级的 `i18n_key` 为 `engine.term.<term>`，未另注时 `kinds` 只含同名项。

| engine_type / engine_family | 路径 | 示例声明 |
| --- | --- | --- |
| `postgresql` / `tabular` | server → schema → table（含 view、materialized_view） | 过滤系统对象，提供字段、统计、索引、约束和空间事实及批读。查询默认 SQL，返回 table 或 scalar。 |
| `minio` / `object` | service → bucket → 可选 prefix → object | 原生事实。声明 bucket、prefix_listing、object、stream_read、range_read，拒绝 range_write、real_directory。 |
| `kafka` / `event_stream` | service → topic，`node_kinds` 仅 topic | 插件实现后才可落库。原生事实，`change_stream_read` 支持 partitioned、seek、pause_resume，位置仅 `kafka_offset/v1`。 |

## Elasticsearch 首版能力边界

`engine_type=elasticsearch`、dynamic_schema、`service -> index`。仅声明已有验证的目录、Mapping 字段 Facts、显式精确计数、RecordReadSession 及 `es_dsl`，无写入、CDC、查询搬运、空间或动态采样。`schema_type=mapping`、`is_sampled=false` 仅标明字段来源，不能证明 `_source` 结构完整。见[实际读取约束](addp引擎插件接口规范.md#文档记录集合的统一读取与-elasticsearch-首版)。

[doc1]: addp引擎插件接口规范.md
[doc2]: addp引擎插件接口规范.md#storeprovider
[doc3]: addp引擎插件接口规范.md#enginecatalogfactsprovider
[doc4]: addp引擎插件接口规范.md#有界水位与幂等写入
[doc5]: addp引擎插件接口规范.md#原生目录与空间工作区核验
[doc6]: 引擎计算能力声明.md#42-workflowcapability
