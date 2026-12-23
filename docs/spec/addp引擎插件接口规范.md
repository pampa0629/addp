# ADDP 引擎插件接口规范

本文定义 engine plugin 接口与组合。关联规范见[引擎能力声明](addp引擎能力声明规范.md)和[存储路径](addp存储引擎路径体系规范.md)。

- **接入与目录**　[基础接口](#二基础接口) · [连接池](#共享-sql-连接池生命周期) · [目录模型](providers/引擎目录与结构事实.md#enginecatalogmodelprovider) · [实时浏览](providers/引擎目录与结构事实.md#enginecatalogprovider) · [详情事实](providers/引擎目录与结构事实.md#enginecatalogfactsprovider)
- **读写与执行**　[内容读写](providers/存储读写与变更流.md#storeprovider) · [变更流](providers/存储读写与变更流.md#changestreamreaderprovider) · [普通查询](providers/查询运行与联邦执行.md#queryruntimeprovider) · [联邦查询](providers/查询运行与联邦执行.md#联邦查询准备与保护读取计划) · [分析编译](providers/分析计划与编译.md#数据库无关分析计算契约) · [图查询](providers/图查询与运行时.md#graphqueryprovider) · [Runtime](providers/图查询与运行时.md#runtime-provider)
- **模块接入**　[接口组合](#四接口组合) · [上层消费](#五上层消费规则) · [目录错误](#engine-catalog-错误契约)

`InstanceOverviewProvider.ReadInstanceOverview(ctx, connInfo)` 由 `capabilities.instance_overview` 声明，独立于连接探测。System `GET /api/v1/system/engines/:id/overview` 核 Tenant 和 `system.engine.read`，使用已存配置、预算 5 秒，无 query／正文。删除中和墓碑拒绝；不支持为 422，整体故障为安全 503。仅返 engine_id、version、queried_at、metrics。页面刷新／失败清旧值，离页丢弃结果，无自动轮询或重试。指标投影、缺权和时间语义见[原生实例概况](addp引擎能力声明规范.md#原生实例概况)。

MinIO 只报账号可列桶数。固定 `RELEASE.2025-10-15T17-29-55Z` 的 AccountInfo 无法区分缺样与空桶，可能对前缀受限账号暴露桶统计；DataUsageInfo 需管理权，集群扫描时刻不证明单桶新鲜度。部署磁盘容量归 Monitor。[桶统计缓存](https://github.com/minio/minio/blob/9e49d5e7a648f00e26f2246f4dc28e6b07f8c84a/cmd/bucket-quota.go#L59-L87) · [隔离准入证据](testing/evidence/引擎与空间计算历史证据.md#minio-容量隔离准入)。

---

## 一、定位

System 登记 Engine Instance。插件提供连接、能力与原生接口；扫描、权限、任务和结果由各 Owner 维护，模型配置和凭据归 Inference。[消费分工](#五上层消费规则)。

---

## 二、基础接口

所有插件实现 `EnginePlugin`。方法签名及选配接口见 [interfaces.go](../../common/engine/plugin/interfaces.go)。

- `Type()` 稳定、小写、唯一。`EngineOrigin()` 区分 `general` 与 `extension`，不决定操作能力。
- `connection_info` 采用稳定英文键。`ConnectionSpecProvider.ConnectionSpec()` 返回 `engine.connection/v1`，统一表单、默认值、字段身份和校验规则；`DefaultPort()`、`RequiredFields()`、`SensitiveFields()`、`ConnectionIdentityFields()` 由此派生。`ValidateConnectionInfo()` 核协议及字段条件。编辑和临时测试先投影现行字段再合并校验，拒绝非法提交，废弃密文不泄露，未编辑记录不改写。
- 地址键归一默认端口后比较非敏感 `identity=true` 字段的 JSON。MongoDB 为 host、port、user、auth_source，database 仅作初始库；对象存储为 endpoint，NFS 为 server、export_path；未编入的 extension 为 `protocol + host + port`。搬迁须经 `system.engine.update` 显式确认，System 核冲突并重置观测。见[实例身份与生命周期](../concepts/addp引擎体系图.md#engine-instance-身份与生命周期)。
- `GET /api/v1/system/engine-types` 只投影进程内 general 类型及目录模型，不含连接值。`registration_group` 优先取 `EngineRegistrationGroupProvider.RegistrationGroup()`，否则取 engine_family；Business Spark 显式归 compute。注册分组不授予能力。
- 受再分发或平台限制的官方驱动用专用 build tag。无驱动进程只登记和展示，连接测试与数据面明确失败，禁止改走 TCP、CLI 或第三方驱动。
- `TestConnection()` 以当前凭据执行最小原生只读操作，禁止只测 TCP 或写入。无 RPC 认证的计算集群核原生状态和实际容量，见[连接探测与实例版本](#连接探测与实例版本)。
- `Capabilities()` 给出离线 `engine.capabilities/v1` 与类型化限制（如 `limits.table_write.decimal`）。`InstanceCapabilitiesResolver.ResolveCapabilities` 按实例配置收窄。见[实例刷新及失败隔离](addp引擎能力声明规范.md#一基本原则)和 [Limits](addp引擎能力声明规范.md#21-limits)。

### 连接探测与实例版本

`ConnectionProbeProvider.ProbeConnection(ctx, connInfo)` 为统一首选入口，已实现插件的 `TestConnection` 也复用。一次核连通性和原生 `ServerVersion`；瀚高取 `SELECT version()` 的厂商版本。

Amazon S3 已配置 `bucket` 时，连接探测使用该桶的 `HeadBucket`，目录根也只发现该桶。未指定桶时使用 `ListBuckets`。采用最小权限配置时，同时填写 `bucket` 和该桶的实际 `region`，连接测试使用目标桶的 `s3:ListBucket` 权限。省略 `region` 时，SDK 可能在 `HeadBucket` 前对同一桶请求 `GetBucketLocation`，该操作使用 `s3:GetBucketLocation` 权限。[AWS S3 操作权限](https://docs.aws.amazon.com/AmazonS3/latest/userguide/using-with-s3-policy-actions.html)

使用 AWS STS 临时凭据时，在 `access_key` 和 `secret_key` 之外提交 `session_token`，由插件在原生请求中使用。System 通过既有敏感字段机制加密和脱敏三个凭据字段。管理员通过引擎编辑入口轮换整套凭据，AWS 校验会话是否有效。Iceberg 内容读取仍按所选表向 Catalog 取得运行时会话。

System 仅在成功且版本非空时，按同一地址键原子更新 `server_version` 与 `server_version_checked_at`，保留 `version` 和 `updated_at`。失败、缺版本和临时配置保留旧值；能力声明及业务写入不接观测字段。

普通手动或周期探测共用只读路径与 10 秒预算，取消或超期释放连接，真实失败更新离线。Workflow Runtime 用专用探测。

Business Spark 按 host、port（表单默认 7077）定 Master，必填 `web_ui_url` 仅作探测。须 RPC 可达、原生 `/json/` 返回合法 Master URI、`status=ALIVE`，且在线 Worker 非零并与明细一致。公布地址不改登记和派发目标。只验无 RPC 认证的开发集群，不提交应用。UI 禁凭据、跳转和跳过 TLS；不用 `database`、`username`、`password`、`master_port` 或 Thrift。

### 内置插件加载入口

各插件在包内通过 `init()` 注册，上层按所需 origin 导入聚合包。

| 聚合包 | 覆盖范围 | 典型使用方 |
|---|---|---|
| `common/engine/plugins/builtin/general` | `EngineOrigin() == "general"` 的通用引擎 | Meta、Manager、Develop 等只需要通用数据引擎的进程 |
| `common/engine/plugins/builtin/extension` | `EngineOrigin() == "extension"` 的扩展运行时 | 需要工作流、Notebook、脚本运行时的进程 |
| `common/engine/plugins/builtin/all` | general + extension 全量内置插件 | 集成测试、诊断工具、需要完整注册表的进程 |

实现 `addp.workflow/v1` 的端点由 System 登记并复用 `HTTPWorkflowRuntimeProvider`。extension 仅加载具有独立控制面或 Provider 语义的运行时。

SuperMap SDX+ 等空间工作区按实例的 `extensions.spatial_workspaces[].bound_runtime_engine_id` 绑定。[目录、Facts 及表会话](providers/引擎目录与结构事实.md#原生目录与空间工作区核验)。

### DSNProvider

需要 driver DSN 的 SQL、MongoDB、Neo4j 等插件可实现 `DSNProvider.BuildDSN(ConnectionInfo)`。System 仍以 `connection_info` 管理连接；生成的 DSN 限驱动使用，禁止持久化或据此判断能力。MinIO、S3、NFS、Workflow、Script 无需提供 DSN。

### 共享 SQL 连接池生命周期

PostgreSQL／MySQL 的共享池按进程和 Engine Instance 应用连接表单参数。参数均为非敏感、非身份字段。

| `connection_info` 字段 | 范围 | 缺省值 | 约束 |
| --- | --- | --- | --- |
| `pool_max_open_conns` | 1–1000 | 10 | 打开连接总数上限 |
| `pool_max_idle_conns` | 0–1000 | 5 | 不超过打开上限，0 不留空闲连接 |
| `pool_prewarm_validation` | `ping`、`select_1` | `ping` | Manager 预热每条物理连接时执行驱动探活，或执行固定的 `SELECT 1` 并核对返回 1。初始连接数为 0 时不执行 |
| `pool_initial_conns` | 0–1000 | 0 | Manager 每进程预热条数，不超过最大空闲连接数；0 表示按需建池 |
| `pool_max_idle_seconds` | 0–86400 | 0 | 0 关闭空闲时间限制 |
| `pool_max_lifetime_seconds` | 0–86400 | 3600 | 0 关闭物理连接寿命限制 |

Develop 有界 SQL、Manager 有界预览和 Transfer 带引擎版本的 PostgreSQL 有界目标表准备复用登记引擎的连接池。目标表准备保留独立事务和写入授权复核。独占流式导出、持续扫描与批量写入事务自管连接。

- **池身份与切换。** 按 Engine ID、类型、全量连接与 PoolConfig 私有摘要匹配；未登记用临时池，未填参数用调用方配置。旧版本不建池或换池，无版本只复用相同配置。池参数不入 DSN、地址键或指纹；ConnMaxLifetime 只管物理连接，旧事务沿原连接完成。
- **Manager 预热。** 启动 HTTP 服务时同步启动独立的后台协调，立即开始检查并每 15 秒核对 System 已登记配置，仅为同租户在线、启用且配置了正数的引擎取得同租户连接。首次发现或池连接配置、预热条数或验证方式变化时，创建或补齐原共享池，借齐不同物理连接，逐条探活并归还后才允许该配置的表预览开始读源。预热中的配置沿预览来源不可用错误返回，其他引擎不受影响。探活不读取业务表，预览继续执行原用户授权。已就绪的池仍按空闲时间和寿命正常回收，不持续补齐。初始连接数恢复为 0 或禁用、删除引擎时回收本进程预热的池。该参数不参与 Develop 等其他进程的建池策略或池身份。
- **超时与回收。** 同一引擎的建池、替换、关闭串行，实例间独立。创建失败不缓存或回退。`ClosePool` 移池并报告关闭错误，`CloseAllPools` 同时回收在途创建，新请求可重建。统计与访问时间并发安全。借出前是连接获取超时，之后是 SQL 超时，保留 context 和因果链。独占会话、StarRocks、权限和保护错误各循自身契约。
- **MySQL 预算。** 支持时借出后取剩余毫秒与原非零 `max_execution_time` 的较小值，SELECT 前再收紧；Context 限整次。MAX_EXECUTION_TIME 不放大预算，不可证明的 SET_VAR 拒绝，忽略普通注释／字符串。3024 映射 `sql_execution_timeout`。独立有界 Context 恢复原值，失败报错并弃连接。

Common PostgreSQL／MySQL T2 验证饱和、配置切换、旧连接释放与迟到版本拒绝。专项入口为 `make test-common-postgres COMMON_POSTGRES_TEST_ARGS='--test shared-sql-pool'`、`make test-common-mysql-data-protection COMMON_MYSQL_TEST_ARGS='--local-disposable --test shared-sql-pool'`。前者也验 HighGo 协议两段超时与只读恢复。设置 `ADDP_TEST_HIGHGO_*` 后追加 `--highgo-native` 只使用已启动 HighGo V4.5／SM3／TLS 实例，跳过 PG 和写入，不建表或改权限。

---

## 三、Provider 分层

引擎目录公共类型用 `EngineCatalog*`，Catalog／CatalogEntry 属企业资源目录。`/engines/:id/catalog/...`、`storage.catalog*` 和 `catalog.path/v1` 均由当前 Engine 限定。

目录、Store 与 Query 共用以下边界。原生驱动、GORM 和 database/sql 留在 Provider 实现。

- **选接口。** 同时核当前实例声明与具体接口。协议相似、可浏览或能生成样例，均不能据此授予读写、保护或执行能力。[能力声明与原生准入](addp引擎能力声明规范.md#一基本原则)。
- **定目标。** 用当前 Engine、目录模型及完整类型化路径绑定目标。实时目录与 Meta 快照各有来源，实际 I/O 须核冻结计划和当前权限。[路径转换](providers/引擎目录与结构事实.md#enginecatalogmodelprovider) · [执行绑定](providers/查询运行与联邦执行.md#queryruntimeprovider)。
- **处理失败。** 缺证或不支持沿类型化错误链失败，禁止空结果兜底、更换 Provider 或授权路径。[目录错误契约](#engine-catalog-错误契约)。

<a id="enginecatalogfactsprovider"></a>
<a id="enginecatalogmodelprovider"></a>
<a id="enginecatalogprovider"></a>
<a id="列表摘要与详情边界"></a>
<a id="原生目录与空间工作区核验"></a>
<a id="精确叶子解析"></a>

**引擎目录与结构事实**　[EngineCatalogModelProvider](providers/引擎目录与结构事实.md#enginecatalogmodelprovider) · [EngineCatalogProvider](providers/引擎目录与结构事实.md#enginecatalogprovider) · [列表摘要与详情边界](providers/引擎目录与结构事实.md#列表摘要与详情边界) · [精确叶子解析](providers/引擎目录与结构事实.md#精确叶子解析) · [EngineCatalogFactsProvider](providers/引擎目录与结构事实.md#enginecatalogfactsprovider) · [原生目录与空间工作区核验](providers/引擎目录与结构事实.md#原生目录与空间工作区核验)

<a id="changestreamreaderprovider"></a>
<a id="storeprovider"></a>
<a id="动态记录与原生编码"></a>
<a id="受控表读取"></a>
<a id="文件与对象的内容访问"></a>
<a id="文档记录集合的统一读取与-elasticsearch-首版"></a>
<a id="有界水位与幂等写入"></a>
<a id="表写入编码与失败"></a>

**存储读写与变更流**　[StoreProvider](providers/存储读写与变更流.md#storeprovider) · [表写入编码与失败](providers/存储读写与变更流.md#表写入编码与失败) · [动态记录与原生编码](providers/存储读写与变更流.md#动态记录与原生编码) · [文档记录集合的统一读取与 Elasticsearch 首版](providers/存储读写与变更流.md#文档记录集合的统一读取与-elasticsearch-首版) · [有界水位与幂等写入](providers/存储读写与变更流.md#有界水位与幂等写入) · [受控表读取](providers/存储读写与变更流.md#受控表读取) · [文件与对象的内容访问](providers/存储读写与变更流.md#文件与对象的内容访问) · [ChangeStreamReaderProvider](providers/存储读写与变更流.md#changestreamreaderprovider)

<a id="queryruntimeprovider"></a>
<a id="sql-文本筛选"></a>
<a id="查询读取会话"></a>
<a id="联邦查询准备与保护读取计划"></a>
<a id="联邦查询运行时"></a>
<a id="读取集合与输出血缘"></a>

**查询运行与联邦执行**　[QueryRuntimeProvider](providers/查询运行与联邦执行.md#queryruntimeprovider) · [读取集合与输出血缘](providers/查询运行与联邦执行.md#读取集合与输出血缘) · [查询读取会话](providers/查询运行与联邦执行.md#查询读取会话) · [联邦查询运行时](providers/查询运行与联邦执行.md#联邦查询运行时) · [联邦查询准备与保护读取计划](providers/查询运行与联邦执行.md#联邦查询准备与保护读取计划) · [SQL 文本筛选](providers/查询运行与联邦执行.md#sql-文本筛选)

<a id="契约一逻辑计划"></a>
<a id="契约三发布计划包与执行"></a>
<a id="契约二编译接口与物理来源"></a>
<a id="所有权与依赖"></a>
<a id="指标能力扩展影响矩阵"></a>
<a id="数据库无关分析计算契约"></a>
<a id="版本扩展与验证边界"></a>

**分析计划与编译**　[数据库无关分析计算契约](providers/分析计划与编译.md#数据库无关分析计算契约) · [所有权与依赖](providers/分析计划与编译.md#所有权与依赖) · [指标能力扩展影响矩阵](providers/分析计划与编译.md#指标能力扩展影响矩阵) · [契约一：逻辑计划](providers/分析计划与编译.md#契约一逻辑计划) · [契约二：编译接口与物理来源](providers/分析计划与编译.md#契约二编译接口与物理来源) · [契约三：发布计划包与执行](providers/分析计划与编译.md#契约三发布计划包与执行) · [版本、扩展与验证边界](providers/分析计划与编译.md#版本扩展与验证边界)

<a id="falkordb-业务图查询"></a>
<a id="graphqueryprovider"></a>
<a id="runtime-provider"></a>
<a id="图目标身份与只读恢复证据"></a>
<a id="知识图谱目标与原生操作"></a>

**图查询与运行时**　[GraphQueryProvider](providers/图查询与运行时.md#graphqueryprovider) · [FalkorDB 业务图查询](providers/图查询与运行时.md#falkordb-业务图查询) · [知识图谱目标与原生操作](providers/图查询与运行时.md#知识图谱目标与原生操作) · [图目标身份与只读恢复证据](providers/图查询与运行时.md#图目标身份与只读恢复证据) · [Runtime Provider](providers/图查询与运行时.md#runtime-provider)

## 四、接口组合

接口选型遵循 [Provider 共用边界](#三provider-分层)和[实例能力声明](addp引擎能力声明规范.md#一基本原则)。

| 所需操作 | 入口 |
| --- | --- |
| 表、对象、记录或图的目录与事实 | [目录模型](providers/引擎目录与结构事实.md#enginecatalogmodelprovider)、[直属浏览](providers/引擎目录与结构事实.md#enginecatalogprovider)、[精确详情](providers/引擎目录与结构事实.md#enginecatalogfactsprovider) |
| 快照片段、连续读取或持久化 | [Store](providers/存储读写与变更流.md#storeprovider)、[动态记录](providers/存储读写与变更流.md#动态记录与原生编码)、[水位与 upsert](providers/存储读写与变更流.md#有界水位与幂等写入)、[变更流与原子应用](providers/存储读写与变更流.md#changestreamreaderprovider) |
| 普通、图结构及联邦查询 | [Query Runtime](providers/查询运行与联邦执行.md#queryruntimeprovider)、[Graph Query](providers/图查询与运行时.md#graphqueryprovider)、[联邦 Runtime](providers/查询运行与联邦执行.md#联邦查询运行时) |
| Workflow、Script 与 Inference | [Runtime Provider](providers/图查询与运行时.md#runtime-provider) |

Redis 限 server → keyspace 与键值读取，无表、记录集合或查询。Business Spark 无 Storage、Catalog 或 Table Session，查询按[联邦 Runtime](providers/查询运行与联邦执行.md#联邦查询运行时)派发。标准 `addp.workflow/v1` Runtime 按[内置插件加载规则](#内置插件加载入口)登记。

---

## 五、上层消费规则

按调用路径查正文：[目录与扫描](providers/引擎目录与结构事实.md#enginecatalogprovider) · [表与文件](providers/存储读写与变更流.md#storeprovider) · [查询准备](providers/查询运行与联邦执行.md#queryruntimeprovider) · [读取集合与输出血缘](providers/查询运行与联邦执行.md#读取集合与输出血缘) · [查询连续读取](providers/查询运行与联邦执行.md#查询读取会话) · [业务 Kafka 与 CDC](providers/存储读写与变更流.md#changestreamreaderprovider) · [图查询](providers/图查询与运行时.md#graphqueryprovider) · [运行时](providers/图查询与运行时.md#runtime-provider)。

| 消费者 | 入口与职责 |
| --- | --- |
| System | 登记、连接探测与能力刷新。实时 `POST /api/v1/system/engines/:id/catalog/children` 调 ListChildren，Infra 就绪后逐实例巡检。 |
| Meta | 按 `catalog_paths`、模型及 Provider 组合扫描目录、事实和动态结构，公开查询返回已落库快照。 |
| Manager | 以 Meta 树组织探查，preview provider／composer 消费表、图、文件和对象，目录与预览独立判权。 |
| Develop | Notebook 原生 Facade 仅由 common-python 调 ListChildren／DescribeEngineCatalogFacts。图展示走 Facts／GraphQueryProvider，工作流与 Notebook 见[Runtime Provider](providers/图查询与运行时.md#runtime-provider)。 |
| Agent、Copilot、Manager | 推理经 Inference，场景归各 Owner。[调用身份与凭据](providers/图查询与运行时.md#runtime-provider) |
| Service | 普通查询消费 Query Runtime 及 Meta item/spatial 事实；图服务用 GraphQueryProvider，创建向导读 `type_info.graph.node_shapes`。 |
| Transfer | 拥有配置、planner、policy、transform、Worker、checkpoint、日志指标和写后扫描。读写选 [Store](providers/存储读写与变更流.md#storeprovider) 或[查询会话](providers/查询运行与联邦执行.md#查询读取会话)。文件经 common/engine/contentadapter → common/contentio → common/format。连续流由 Transfer 解码、ChangeApplyWriter 选原子目标 Provider；Infra Kafka 复用 reader/client，无 System Engine 登记。[变更流与位置提交](providers/存储读写与变更流.md#changestreamreaderprovider) |

Backend／Worker 零实例可启动。新绑定仅选 System active、能力匹配且 online 的实例，其他健康态可见但禁选。已有绑定保留并在执行时复核，System 仍列全部可见实例。[启动与就绪](../concepts/addp引擎体系图.md#模块启动独立性)。

### Engine Catalog 错误契约

Catalog／Facts 用 `common/engine/plugin.EngineCatalogError` 分类；System、Develop 和 Python SDK 不解析原生错误正文。

| 类别 | 语义 | HTTP 映射 |
| --- | --- | --- |
| `invalid_path` | `EngineCatalogPath` 版本、Engine ID、层级或 segment 不合法 | 400 |
| `not_found` | 已确认的 Engine 原生 branch / leaf 不存在 | 404 |
| `unsupported` | 当前 capabilities、Engine Catalog Model 或 Provider 不支持请求操作 | 422 |
| `unavailable` | Engine 连接暂时不可建立或当前不可服务 | 503 |

原生 Provider 分类并保留 errors.Is／As。外层按预算映射 DeadlineExceeded／Canceled 为 504 或客户端取消。未分类保留 Provider failure，不猜缺失／离线。公开层隐藏 DSN、凭据、host、驱动正文和查询。

---

## 六、禁止事项

- 上层沿[公共路径与 Provider 边界](#三provider-分层)。原生 Facade 留在 SDK；Kafka partition 不建 ResourceLocator，对象存储不套 POSIX 目录。浏览、详情和探测均为只读。
- 能力声明不承载任务参数，DSN 遵循[驱动边界](#dsnprovider)。
- 目录 HTTP 状态、错误码及 SDK 异常沿[Engine Catalog 错误契约](#engine-catalog-错误契约)。
