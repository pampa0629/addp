# ADDP 引擎插件接口规范

本文定义 engine plugin 接口与组合。关联规范见[引擎能力声明](addp引擎能力声明规范.md)和[存储路径](addp存储引擎路径体系规范.md)。

- **接入与目录**　[基础接口](#二基础接口) · [连接池](#共享-sql-连接池生命周期) · [目录模型](#enginecatalogmodelprovider) · [实时浏览](#enginecatalogprovider) · [详情事实](#enginecatalogfactsprovider)
- **读写与执行**　[内容读写](#storeprovider) · [变更流](#changestreamreaderprovider) · [普通查询](#queryruntimeprovider) · [联邦查询](#联邦查询准备与保护读取计划) · [分析编译](#数据库无关分析计算契约) · [图查询](#graphqueryprovider) · [Runtime](#runtime-provider)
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

SuperMap SDX+ 等空间工作区按实例的 `extensions.spatial_workspaces[].bound_runtime_engine_id` 绑定。[目录、Facts 及表会话](#原生目录与空间工作区核验)。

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

首批验收覆盖 Develop 有界 SQL 和 Manager 有界预览；独占流式导出、持续扫描与批量写入事务自管连接。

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
- **定目标。** 用当前 Engine、目录模型及完整类型化路径绑定目标。实时目录与 Meta 快照各有来源，实际 I/O 须核冻结计划和当前权限。[路径转换](#enginecatalogmodelprovider) · [执行绑定](#queryruntimeprovider)。
- **处理失败。** 缺证或不支持沿类型化错误链失败，禁止空结果兜底、更换 Provider 或授权路径。[目录错误契约](#engine-catalog-错误契约)。

### EngineCatalogModelProvider

`EngineCatalogModel()` 声明结构根、根下业务 Levels 与术语，界面用 `I18nKey`。正式路径带根 segment；`StringPath()` 和 ResourceLocator 业务路径去掉结构根。见[目录模型声明](addp引擎能力声明规范.md#31-enginecatalogmodelspec)及[层级与路径转换](addp存储引擎路径体系规范.md#声明层级与公共路径转换)。

### EngineCatalogProvider

`ListChildren` 列直属项，`ResolvePath` 定位路径。`EngineCatalogRootEntry(model, engineID, engineName)` 构根，首层用 `ListChildren(rootPath)`，空路径报错。系统过滤和权限先于 leaf 计数，关系型 schema 至少需 USAGE 或等价权限。原生枚举方法留在插件。[精确叶子解析](#精确叶子解析)

条目以 `Role=branch/leaf` 与原生 `Term` 表达，既非 Meta DataItem，也不使用 is_item／is_container。

#### 列表摘要与详情边界

ListChildren／ResolvePath 返回单层低成本的 `EngineCatalogEntry`。

| 条目字段 | 允许内容 |
| --- | --- |
| `Table *datatype.TableInfo` | Name、Kind、Comment、EstimatedRowCount、SizeBytes、UpdatedAt、Native。RowCount 仅在低成本且精确时填。Fields 和 PrimaryKey 走详情。 |
| `LeafCount` | branch 的直属可见 leaf 数。 |
| `Storage *EngineCatalogStorageFacts`、`UpdatedAt` | 列表级 Path、ContentType、ETag、SizeBytes 与更新时间；Name、Extension 等详情或派生值留给详情接口。 |

字段、主键、索引、图结构、采样与完整存储详情见 [EngineCatalogFactsProvider](#enginecatalogfactsprovider)。条目无 Attributes／Stats 兜底；Meta attributes 与展示统计归上层。

#### 精确叶子解析

关系表用带命名空间及名称谓词的原生 `GetTable` 精确定位。ResolvePath 只返摘要，DescribeEngineCatalogFacts 按同目标读详情；缺失或不可见为 `not_found`。列 branch 才用 `ListTables`。见[错误契约](#engine-catalog-错误契约)。

MongoDB 按名称 `listCollections` 证明普通 collection，仅返原路径与摘要。视图、时序、不可见或缺失对象不可作独立读 Grant 目标；字段、索引、统计和样本另读。

### EngineCatalogFactsProvider

`DescribeEngineCatalogFacts` 接收明确业务叶子，拒绝空路径和结构根。动态字段由 `DynamicSchemaSamplingProvider` 单独采样，不改变 data type，不承担 Manager 剖析。

| 叶子 | 类型化事实 |
| --- | --- |
| Table | `Table *datatype.TableInfo` 保存字段、主键、行数、大小、更新时间、类型、注释和表级 Native。索引、命名约束、分区布局分别归 Indexes、Constraints、Partitioning。 |
| Graph | `Graph *datatype.GraphInfo` 保存节点与关系结构、端点模式、属性及计数。 |
| File／object | `Storage *EngineCatalogStorageFacts` 保存名称、路径、大小、MIME、etag、扩展名等原生存储事实。 |

详情用 `EngineCatalogFactsTableInfo()`、`EngineCatalogFactsGraphInfo()` 或 Storage；列表用 `EngineCatalogEntryTableInfo()`／`EngineCatalogEntryStorageInfo()`。[列表摘要](#列表摘要与详情边界)。

| 关系型详情 | 读取条件与字段约束 |
| --- | --- |
| `IndexFacts` | `IncludeIndexes` 控制索引名、有序键列、唯一性及类型。 |
| `ConstraintFacts` | `IncludeConstraints` 控制 `primary_key / unique / foreign_key`。外键用 `referenced_namespace`、`referenced_table`、`referenced_fields`。主键与 TableInfo／FieldInfo 的 PrimaryKey 一致。 |
| `TablePartitioningFacts` | `IncludePartitioning` 控制主分区／子分区策略、字段键和数量；不保存厂商私有表达式。 |

列表、解析及 Basic 跳过可选详情，Deep 或显式刷新按能力申请。索引、约束和分区不触发 DDL、统计刷新或全表扫描；计数见下文。[扫描消费规则](addp元数据扫描机制规范.md#facts-读取选项与扫描深度)。

PG／HighGo V4.5 按显式 `ProtocolIdentity.CatalogFacts` 共用回调。索引排除 INCLUDE、表达式、部分及无效项；约束按键序逐位记录外键。分区只报字段键与直属数量，同层策略不同则省略统一值。

**字段类型与精度**

- Provider 映射 `FieldInfo.Type` 并保留 `NativeType`。无法映射填 `unknown`；空 Type 为契约错误。normalizer 只校验和规范化，无全局 mapper 或原生类型猜测。
- Decimal 保留原生 Precision（总位数）与 Scale（小数位）。Precision=0 为未声明。有限精度目标须显式声明、满足引擎上限并与已有列精确相符，无默认、截断或浮点中转。
- PostgreSQL 无约束 `NUMERIC` 要求 Scale=0；显式 `NUMERIC(Precision,Scale)` 要求 `1 ≤ Precision ≤ 1000`、`0 ≤ Scale ≤ Precision`。建 schema／表前校验，建表、补字段与 upsert 共用规则。有约束与无约束列不互认，冲突不自动改列。
- FieldInfo 尚无小数秒精度字段，目标须选可稳定无损的精度。MySQL 表写入、upsert 和 partitioned change apply 使用 `TIME(6)`／`DATETIME(6)`，拒绝低精度既有列。

**存储、内容与统计的归属**

- 路径、名称、大小、MIME、etag、hash 和时间由 Entry／Facts.Storage／Facts.UpdatedAt 投影。无 `DataTypeFile`、`FileInfo` 或 `type_info.file`；内容未知为 `datatype.Unknown`。
- DocumentInfo、MediaInfo、ContainerInfo 由 common/format 从 Store 打开的内容解析，内部成员及默认入口也归格式层。
- Kafka `Topic *TopicFacts` 仅含 PartitionCount、ReplicationFactor 及逐分区 leader／replica／ISR／earliest／latest offset。分区不作 child，不采样推断 schema。持久结构未定义前仅作实时诊断，不写 Meta attributes 或 Native。
- Entry.Table／Facts.Table 共用 `datatype.TableInfo`，各保留自身 Native。RowCount 仅存精确值（含 0），估算进 EstimatedRowCount。除[低成本精确摘要](#列表摘要与详情边界)外，仅 `EngineCatalogFactsOptions.IncludeStatistics=true` 或专用计数调用 RowCount callback。

已证同源的插件可共享 helper。标识符引用、限定和 count／sample SQL 归 common/query，路径、可见性、计数归原生 Provider，无统一 SQLCatalogFactsDialect。下表只列目录差异。

| 引擎 | namespace／原生事实 | 过滤与独有边界 |
| --- | --- | --- |
| PostgreSQL | schema；`pg_namespace`、`information_schema.tables/columns`、`pg_class`、`pg_stat_user_tables`。BASE TABLE／VIEW 映射 table／view，其余标准化为小写下划线；约束记录主键，`col_description` 提供注释，`pg_class.reltuples` 估算。 | 以 `pg_namespace`＋USAGE 取可见 schema，不依赖 `information_schema.schemata` 的角色归属过滤。隐藏 pg_catalog、information_schema、pg_toast、pg_temp_*、pg_toast_*；SDX 两种工作区仅在各自 schema 内隐藏已识别的系统表；显式计数不 ANALYZE。 |
| GaussDB Kernel 507.0.T1 | schema；独立 `gaussdb` driver，复用已验目录／普通字段映射。主键依 `pg_constraint.conkey` 的 `generate_subscripts` 顺序，不用 WITH ORDINALITY／相关 FROM SRF。 | PG 过滤加原生精确系统名单。只准非空间只读 Provider；无索引、完整约束或分区扩展。原生 A 模式空串仍存 NULL。 |
| openGauss | schema；`engine_type=opengauss`，显式转发已认证 PG catalog、字段、主键、约束及索引。 | 在 PG 规则之外另排除 blockchain、cstore、db4ai、dbe_perf、dbe_pldeveloper、dbe_sql_util、dbe_pldebugger、snapshot、sqladvisor、pkg_service、coverage。 |
| KingbaseES V9R1C10 PG 模式 | schema；`engine_type=kingbase`，显式转发已认证 PG facts。 | 额外隐藏 anon、dbms_job、dbms_scheduler、dbms_utility、perf、pg_bitmapindex、src_restrict、sys_catalog、sys_hm、sysaudit、sysmac、xlog_record_read 及 public 下 sys_stat_statements／sys_stat_statements_all，计数和解析同规则。 |
| Oracle | schema；ALL_USERS、ALL_TAB_COLUMNS、ALL_OBJECTS、ALL_SECONDARY_OBJECTS、ALL_TAB_COLS（HIDDEN_COLUMN=NO）、ALL_CONSTRAINTS／ALL_CONS_COLUMNS、ALL_INDEXES／ALL_IND_COLUMNS、ALL_PART_TABLES／ALL_PART_KEY_COLUMNS／ALL_SUBPART_KEY_COLUMNS、ALL_TAB_COMMENTS／ALL_COL_COMMENTS、ALL_TABLES、ALL_SDO_GEOM_METADATA、MDSYS.CS_SRS。TABLE／VIEW／MATERIALIZED VIEW 各自映射，NUM_ROWS 估算，SDO_GEOMETRY、SRID／CRS 和空间索引进 SpatialInfo。 | 隐藏原生系统与域索引辅助对象；按实际 ownership comment 排除 Transfer Spatial mirror。自身 schema 保留，其他 schema 须有可见受支持 leaf，空 PDBADMIN 不出现。不枚举 synonym 或 SDE；不全表推导 extent、不刷新统计。Oracle 字典、NUMBER、LOB、分页及空间独立。CDC 经独立 LogMiner 身份 `cdc_user/cdc_password/cdc_database_name`；SDE 走下节。 |
| MySQL | database；`information_schema.schemata/tables/columns/statistics/st_spatial_reference_systems`。BASE TABLE／VIEW 映射 table／view，其他标准化；column_key、column_comment、information_schema.tables.table_rows 分别提供键、注释和估算。 | 隐藏 information_schema、mysql、performance_schema、sys。普通表 Facts 可共享 `MySQLCompatibleCatalogFactsDialect`，空间类型、SRID、nullable、CRS、索引及原生编码归 MySQL，不聚合求 extent；可声明 `Native.engine`。 |
| OceanBase（MySQL 模式） | database；`engine_type=oceanbase`，共享 MySQL 普通 Facts。 | 隐藏 information_schema、mysql、oceanbase。 |
| TiDB | database；`engine_type=tidb`，共享 MySQL 普通 Facts，兼容展示 InnoDB。 | 隐藏 INFORMATION_SCHEMA、INSPECTION_SCHEMA、METRICS_SCHEMA、PERFORMANCE_SCHEMA、mysql、sys。 |
| Doris | database；共用 MySQL 普通表 Facts，注释以原生结果为准。 | MySQL 系统库加 __internal_schema；非空间写入独立，decimal 显式匹配。未证 `information_schema.tables.engine` 稳定前不启用 `Native.engine`。 |
| ClickHouse | database；`system.databases/tables/columns`，按 engine 识别 materialized_view／view／table。由类型推断 nullable，DEFAULT／MATERIALIZED／ALIAS 分别投影字段事实，无主键投影；system.tables.total_rows 估算。 | 隐藏 system、information_schema、INFORMATION_SCHEMA；非空间写入独立，decimal 显式匹配。 |

#### 原生目录与空间工作区核验
**HighGo V4.5。** 独立 `highgo` 以 `ProtocolIdentity.DriverName` 将探测、池和会话绑定 SM3 驱动，认证失败不换驱动。只报普通字段、索引、命名约束及字段分区。非空间 prepare／batch／COPY 和事务替换复用 PG，提交标记 `highgo.table_write_session`；空间及任意写 SQL 连接前拒绝。只删除精确可见 Facts 下 kind=table／relkind=r 的非空间表，无 CASCADE 或删 schema；隐藏或缺失不执行，其他错误上报。见《数据引擎扩展指南》。

**SuperMap。** 目录由 PG 枚举。`supermap/sdx_postgresql` 在 `bound_runtime_engine_id` 绑定实例先验 direct 算子。目录事实由 SDK 描述独立表或网络主项的字段、空间信息及按需行数，业务读取在 SDK 表会话输出虚拟 SmGeometry 和 EWKB。私有 geometry 只在该 Runtime 解码，Meta 不存 bytea，Manager／Transfer／common/spatial 不解码。普通 PG／PostGIS 沿原 Provider；`supermap/sdx_postgis` 可复用 PG／PostGIS，注册、索引、bounds 和刷新归 Workspace Controller。

仅原生 PostgreSQL 插件识别 SDX 工作区。复用 PostgreSQL 协议的其他引擎按自身声明过滤系统表。插件在每个有 USAGE 的 schema 内独立统计已知 SDX 系统表名，同一 schema 至少命中三种才识别为工作区。实例探测、schema 计数、列表与精确查询使用同一判断。工作区外的同名表以及仅有 `sm` 前缀的业务表按原生目录权限呈现。引擎内部读取登记、索引和字段描述由 Provider 负责，业务 Grant 只覆盖目标数据集，直接查询系统表不能借用该 Grant。

引擎插件依据[登记关系和 SDK 事实](../../engines/supermap-workflow/README.md#sdx-for-postgresql-数据集归属)识别主项及专属子项，整组对应一个 DataItem。独立引用的业务表、原始影像按各自 DataItem 核权。Meta、System 和消费模块只使用通用数据项身份、组成和来源，禁止按厂商表名、后缀或类型码推断归属。复合数据集开放前须验证主子关系、实际读取范围和撤权行为。

**Oracle 11g 与后续版本。** 查 ALL_TAB_COLUMNS 确认 SYS.ALL_USERS 是否有 [ORACLE_MAINTAINED（自 12.1.0.2）](https://docs.oracle.com/database/121/REFRN/GUID-DDD25C8F-7EC9-46BC-ABEA-529C64FA09E2.htm)，有则加 `ORACLE_MAINTAINED = 'N'`。聚合前精确排除系统 schema（含 Enterprise Manager、Warehouse Builder、Expression Filter、内置 APEX），可见业务 schema（如 HR、SCOTT）仍保留。探测失败直接报错，不按前缀猜测或遇 ORA-00904 重发。仅证明目录和 Basic／Deep。

Oracle 只读探测 SDE 注册表并写 `extensions.spatial_workspaces`，见[空间工作区能力声明](addp引擎能力声明规范.md#一基本原则)。不枚举 SDE 内部对象或读取 delta/state。

| SDE 边界 | 契约 |
| --- | --- |
| 选择与注册 | `common/engine/instanceprovider.SpatialWorkspace` 仅解析 detected／enabled，其他状态禁选。ArcGISSDEWorkspace 只给 readiness。arcgis/sde 选独立 SDELogicalChangeSourceProvider，无 EnginePlugin 或 Oracle `storage.store.change_stream_read` 要求，无适配器不回退 redo。 |
| 来源 | 仅支持 traditional versioning；branch 明确返回 unsupported。通过 repository registry 发现 registration ID、版本模型／名、稳定非空键、字段与 geometry，不硬编码 OBJECTID、SHAPE 或业务 schema。 |
| 快照与续读 | `OpenSDELogicalChangeSource()` 首次用 `bootstrap_mode=initial`，同 generation 从快照连续读取已提交变化。续读 `arcgis_sde_logical_position/v1` 的 values 由 Provider 解释，state ID／lineage／行号不作通用 offset。compress 使位置失效返 `ErrSDELogicalPositionExpired`，终止该 generation，不跳当前 state。 |
| 输出与传输 | upsert／delete，delete 仅带稳定键，EWKB 的 SRID／类型／维度匹配冻结 descriptor。Capture adapter 把变化与原生位置送入 generation-owned Infra Kafka topic，后续沿[变更流契约](#changestreamreaderprovider)的 Kafka offset、原子账本、租约／fencing、retention 和 continuous worker。原生位置归 capture checkpoint，不入 transfer.sync_states。 |

图目录以 graph 为 leaf。Facts 用 `GraphInfo.NodeShapes`、`GraphInfo.RelationshipShapes` 和 `GraphRelationshipPatternInfo` 保留完整标签集及端点配对，不拆为 `from_labels[]`／`to_labels[]`。结构、计数、样本、路径及算法沿[原生内部数据过滤规则](#知识图谱目标与原生操作)。

`GraphSampleProvider.SampleGraph` 的 `GraphSampleOptions.Filter` 区分 `node_shape`（Labels）与 `relationship_shape`（RelationshipType、FromLabels、ToLabels）。样本和查询返回运行时 `GraphData`；节点、关系不写入 `common/datatype` 或 `type_info.graph`。[Provider 类型定义](../../common/engine/plugin/providers.go)

### StoreProvider

Redis 以已扫描 keyspace 为目录身份；键、前缀和游标仅在授权范围内选内容。`EngineCatalogFacts.keyspace` 只存库编号，值类型、TTL 和样本不落 Meta。须认证 HELLO 证实 standalone 后才 SELECT、DBSIZE。

| 读取 | 输入、结果与失败条件 |
| --- | --- |
| `KeyValueReadableProvider.ListKeyValues` | 每批一次 SCAN，返回数据库编号、键摘要、next_cursor 和 complete。MaxEntries 只是 COUNT 提示，允许空批及重复键，仅以 complete 判断结束。无固定页码、顺序或快照；单批上限 1,000 键、1 MiB，原生解码前检查，超限失败，禁止截断后丢键。 |
| 字面前缀 | `KeyValueReadOptions.Prefix`／Manager `key_prefix` 最多 64 KiB UTF-8，保留空格，转义星号、问号、方括号、反斜杠后 SCAN MATCH。空前缀读全部可见键；可与 key_cursor 同用，与非空 key_name 互斥。同一续页保持前缀，切换或清空从初始游标重读。 |
| 值样本与详情 | 列表 KeyValuePreview 就地含 facts/value/entries/truncated，string ≤256 字节、集合 ≤3 项。`ReadKeyValue` 以 opts.Key 取实时 KeyValueFacts、有界条目及 UTF-8／Base64，保留字段、元素、score、stream ID 和有序重复字段。truncated 不可续导。 |
| 权限与变化 | 两种读取复用原生实现、ACL 和 RESP 解码前预算，详情沿单键预算。消失的键不返回，类型变化或命令权限不足报错。Manager 预览仅接受互斥的 key_cursor／key_name，page 固定为 1。 |

`StoreProvider.StoreSemantics()` 声明内容语义。接口按操作选择，完成与提交条件由各会话定义。见[Store 能力](addp引擎能力声明规范.md#34-storecapability)。

**成果暂存与业务提交的职责。** 注册 Business 引擎、测试连接或获得新建权，都不授权平台在业务存储中自行建立常驻私有目录、桶、Schema 或管理表。按用途区分以下三段。

| 阶段 | 归属与约束 |
| --- | --- |
| 计算中间数据 | Runtime 管理本次执行的私有工作空间及清理。中间文件不登记为业务成果。 |
| 待交付成果 | 单次执行内可沿用 Owner 私有空间。跨服务需要保存副本时优先复用 Infra 暂存，限定租户、执行、有效期及清理责任。按原交付契约核验完整性与目标绑定。暂存不签发业务读取权。 |
| 业务提交 | 优先使用原生事务、条件提交等能力。目标端确需短期资源时，须由对应写入契约明确其范围、可见性、归属证明和清理条件。不得从 `create` 推导额外的列举、读写其他项或删除权限。结果未知只核清原操作，不能按名称、前缀或年龄推断归属。 |

平台暂存完成不能证明正式目标已提交。分别核验流式写入、完整单文件新建、多文件集合和表写入的保证；逐件成功不推导整组原子性。只有确认的业务成果才按原契约办理扫描、血缘和初始授权。现有 NFS 完整单文件发布仍要求管理员预先提供下述私有目录；普通目录内的点号文件及名称过滤均不能证明隔离。

- `ContentReadableProvider.OpenContent()`／`ContentWritableProvider.CreateContent()` 处理完整流。成功 Close 后才由 `ContentWriteCommitter` 提供 ContentWriteEvidence，证明精确目标、created／replaced、字节数和 committed。NFS 新建用原子 GUARDED，撞名失败，覆盖或删后重建为 replaced。证据无账号或 Grant，句柄留在 Provider。
- **完整单文件新建**使用 `NewFilePublicationProvider`，分四个动作：
  1. **PrepareNewFile。** Owner 先存 operation，Provider 同文件系统私有暂存、核长度及 SHA-256，Owner 持久化确认回执。GUARDED 回复、身份或清理未证，用带 CleanupPending 的 NewFilePreparationError 保留原句柄与请求；未确认不派发。
  2. **PublishNewFile。** 从 not_published 原子领取并持久化派发意图。Develop 在 LINK 前绑定原 execution／attempt、批准、目标和 operation，取得 System 原子放行。撤权或取消阻断后续放行，已放行可完成。NFSv3 LINK 无覆盖，明确 EEXIST 拒绝，只在证实 published 后返回 created。
  3. **ResolveNewFile。** 只核清原操作。unknown 禁重发 LINK，事后缺失或身份不同不足以证否。vmware RPC Client 仅在明确 GARBAGE_ARGS 后可重发一次同 XID／载荷；收发失败不重发。一次 Provider 调用可有多个线缆请求。
  4. **CleanupNewFile。** 只清原回执确证的暂存，未知交可信核清或受控运维。分别记 not_published／published／unknown 与清理待办。预备失败不能证明零残留或允许签 Grant；夹具销毁无业务清理效力。

  NFS `publication_staging_path` 是无默认的既有相对私目录，不入地址身份；同文件系统、服务 UID 所有、0700，排除普通目录、Facts、读写及删除。缺配置、只读、跨文件系统、链接或不可核验即拒绝，不临建目录、流写或 RENAME。无掉电持久保证，句柄只作 I/O 证据。

- 内容 Range 见[文件与对象的内容访问](#文件与对象的内容访问)。`BatchReadableProvider.ReadBatch()` 读固定 schema 的有界批；`TableReadSessionProvider.OpenTableReadSession()` 连续读大表（PG／JDBC cursor、Parquet row group）。动态集合或保真导出走[记录会话](#动态记录与原生编码)，图走[图接口](#graphqueryprovider)。
- 表会话证据与初始授权条件见[查询读取会话](#查询读取会话)。
- NFS 首次 I/O 前冻结 typed file，成功打开同一目标才绑定原句柄，不重查或另开。非规范身份 unresolved，内部字符串读及 Range 无证据。Open、Seek、ReadAt、EOF、关闭均不足以证明完整消费、摘要或当前许可。验证入口为 `make test-common-nfs-unit`、`make test-common-nfs-publication`，分别覆盖确定性与原生。
- `SpatialFeatureReadProvider.ReadSpatialFeature()` 按精确 identity field 读取单要素，返回 geometry／centroid EWKB、SRID 和空间事实；先核验 geometry 与 identity 字段再引用标识符。Manager 定位和高亮消费该接口，不自行拼空间 SQL。
- `BatchWritableProvider.WriteBatch()` 写表或集合，图变更走专用 Provider。`TableWriteSessionProvider.OpenTableWriteSession()` 连续写批。PG Replace=true 在同事务 DELETE＋COPY，保留 OID、索引和约束，空批也清行，成功 Close 才提交。Abort、准备或写入失败回滚。收尾或提交错误保留首错与因果链，重复 Close 同错。Transfer DROP／Prepare 在事务外。
- `TableWritePreparer.PrepareTableWrite()` 只准备命名空间和表结构，核安全演进。已有可用命名空间直接复用，不额外要求数据库级 CREATE；仅缺失且有权时创建，不写业务数据或决定 replace／append。
- `TableTargetPreparer.PrepareTableTarget()` 按 RecreateExisting 独占观察、删除与准备，返回 created／recreated／reused；调用前不另删表。PG 缺失用严格 CREATE，撞名失败；已有按请求复用或重建。DROP／Prepare 无整体回滚保证，旧 Prepare、错误或零值不证新建。
- **PG 新建成果补证。** Provider 仅证明创建与提交。签发不要求表仍存在，不加跨库锁／两阶段提交，原生标记不入 Grant。见[初始授权](addp授权上下文规范.md#558-任务产出数据与初始使用权)。
  1. 严格 CREATE 提交前观察集群、启动、database／namespace／relation 及事务标记。TableTargetPreparation.CreationWitness 仅在原执行通过 TableWriteSessionOptions.TargetPreparation 交接，不序列化；OID／32 位 xmin 不作长期身份。
  2. 实际写事务持表级 DDL 冲突锁核标记，提交前复核路径与创建事实。任务期间禁止 schema 改名或迁移；无父 schema 锁，不保证最后复核与提交间的外部 DDL 隔离。可选观察失败用 savepoint 隔离，保留写入权限与成败语义。
  3. 仅 created、两次一致且提交成功，`CreatedTableCommitEvidenceProvider.CreatedTableCommitted()` 才为真。缺权、未知、目录变动、重启、标记失配、Abort 或提交错均无证明。Transfer 在有效租约内随 ReadSet 冻结，回执只投影布尔值，不从行数、CommitMarker 或事后目录补证。
- `TableWriteDefinitionChecker.CheckTableWriteDefinition()` 纯读定义，消费目标字段、空间声明、可选源字段／常量及快照，返回逐字段 supported／unsupported／unknown、稳定码和物理类型。无连接、Context 或业务行，事实不足留 unknown，无接口为未检查。确定拒绝在删除／准备前拦截；Prepare 复用物理规则，实际结构、值、权限及 DDL 仍独立校验。openGauss／KingbaseES 只共享非空间检查。

PG 与 MySQL-compatible 只检查有界纯值、元素及 map key，不调用 `json.Marshaler`、`encoding.TextMarshaler`、`driver.Valuer`，不遍历指针或不透明对象。环、超深度或节点预算为 unknown，其他字段照查。

**目标定义检查的原生差异。** 原生 array 不自动转 JSON。

| 目标 | 须单独检查的条件 |
| --- | --- |
| TiDB、OceanBase（MySQL 模式） | 使用非空间 MySQL-compatible 核心。未认证的 array 拒绝；源 JSON 表示、既有原生类型或时间小数秒精度不足时返回 unknown。 |
| MySQL | 非空间列复用共享核心；空间列按实际 geometry 字段、原生子类型、维度及索引检查，混合表仍检查普通列。快照缺独立 SRID 时为 unknown，运行期核对 SRID／实例 SRS 和实际值。Prepare、session、upsert 共用检查。 |
| Doris | JSON 写 STRING，bytes 以 UNHEX 绑定。Doris 2.1 的 FLOAT／DOUBLE 仅作值列；建表按字段顺序选首个可用 DUPLICATE KEY，无候选拒绝，已有表的 INSERT 投影无需包含 key。Prepare、session、batch 均核定义。原生回归沿 `make test-common-doris-decimal`。 |
| ClickHouse | JSON 写 String，bytes 写原始二进制字符串，按 String／Nullable(String) 校验。拒绝 array 和空间定义；忽略生成列，其他列名区分大小写，空投影拒绝。MergeTree 使用 `ORDER BY tuple()`。原生回归沿 `make test-common-clickhouse-decimal`。 |

Common／Transfer T1 核纯规则，原生 Release／T2 核目标定义及 JSON／bytes。真实结构、逐值、replace 回滚仍以各用例为准。

**ClickHouse bytes。** 仅实时 system.columns.comment 独占行 `addp:type=bytes` 且类型为 String／Nullable(String) 时认定 bytes。Provider 建列时加声明，已有列需核实、补声明再重扫。展示剥除声明、保留原生类型和其余注释；样本、别名和 Meta 缓存无证明效力。

表页与连续读取绑定同一真实表，核投影列及原生类型后复制字节，区分空值和 SQL NULL。自由 SQL 别名、表达式及视图不能借原表声明；结构变化沿保护失配。

**达梦。** 写入 schema 精确匹配认证身份。只读目录使用原生 `ALL_*` 视图，按 owner、表和字段的精确大小写读取源账号可见事实，隐藏原生系统目录。ResolvePath 查摘要，详情另读；写入定义拒绝折叠同名字段。

- 大小写同名对象曾触发 MERGE 列解析错误和服务端 signal 11。PrepareTableUpsert 在 DDL 前、UpsertBatch 在事务／MERGE 前检查认证 schema 下同折叠名 table／view，命中返 `merge_target_name_conflict`。否则用参数化 MERGE。建表、INSERT、精确读不受此限。纯 Checker 无同级目录事实，不能证明并发 DDL 安全。
- Checker／Prepare 共用物理规则。拒绝 LOB 主键、array、空间、非法 decimal 或字段名；全列及约束先验再 ALTER。JSON 仅 CLOB、bytes 仅 BLOB，区分 nil 与空。缺精度／长度／类型为 unknown，常量沿纯值，主键非空，DDL 事务独立。
- `make test-common-dameng` 使用官方 Linux ARM64 驱动与合成表，涵盖大小写／引号、再次准备、追加、目录、有界读取、精确删除、冲突提前拒绝和正常 MERGE，不再执行曾致崩溃的冲突语句。Common／Transfer T1 另验。

**Oracle。** Checker 与 Prepare 共用 JSON／BLOB、decimal、字段和空间规则。连接前拒绝 array、time、非法声明及确定不可安装的约束；纯值不足为 unknown。先核全部列再 ALTER；DDL 可隐式提交，报告不担保空间索引、并发结构或 replace 原子性。

DeleteResource 仅删精确表及当前用户同表 Spatial 登记，支持表缺失时清残留和两者皆无时重删。先核列类型、MDSYS 域索引、登记视图对象／同义词。仅登记入口确证不存在且无对象列或相关索引才跳过；否则即使表缺失或仅标量列，也要精确查询登记，失败停止。表存在则先 DROP 再按原名清登记，无跨步原子保证。`make test-common-oracle-decimal`、Hosted Oracle T2 与 Common／Transfer T1 分别验，`ORACLE_SPATIAL=1` 核空间、残留、重删和精确范围。

Transfer `POST /api/v1/transfer/task-config-checks` 仅检查定义。replace 须另核 `storage.store.delete` 和 `ResourceDeleteProvider`，源端和 append 无删除门槛。主体、`addp.transfer_task_config_check/v1` 三态、`binding_hash` 及实写复核分见[请求与权限](../../transfer/docs/transfer-基本概念及配置说明.md#预检请求权限与读取范围)、[三态](../../transfer/docs/transfer-基本概念及配置说明.md#报告与三态结果)、[目标能力与写入策略](../../transfer/docs/transfer-基本概念及配置说明.md#目标能力与写入策略)及[摘要与输出](../../transfer/docs/transfer-基本概念及配置说明.md#摘要绑定与输出保护)。

有界续读与幂等 upsert 见[水位与幂等](#有界水位与幂等写入)。Kafka、分区原子应用及账本见[变更流与目标提交](#changestreamreaderprovider)。普通 batch、COPY、upsert、Infra CAS 或租约均不继承这些保证。

#### 表写入编码与失败

Session、upsert、batch 分别以打开时 FieldInfo.Type、TableUpsertOptions.Fields、BatchData.Fields 冻结编码类型。共享编码归 common/engine/plugins/shared，空间与二进制归原生 Provider。

| JSON 列输入 | 参数编码 |
| --- | --- |
| Go 数组、对象、数字、布尔值 | 编码为 JSON 文本。typed nil 数组／对象为 JSON `null`，非 nil 空容器为 `[]`／`{}`。 |
| `nil`、nil `[]byte`、nil `json.RawMessage` | SQL NULL，仍须满足非空约束。 |
| `string`、`[]byte`、`json.RawMessage` | 须为完整的合法 UTF-8 JSON 文档；字符串标量自带 JSON 引号。保留精度，不二次编码。非法字节或不可编码值报告字段错误。 |

**物理写入。** 已接入 Provider 共享 JSON 编码；文本、bytes、原生 array 和空间列保留各自类型规则。

- Oracle 的 INSERT 与分区变更 MERGE 共用编码。openGauss 的 COPY／INSERT 复用 PG，原生 MERGE 按 options 校验全部参数及非空约束后再连接写入；支持 JSON、TEXT[]、BYTEA，拒绝空间写入。
- 达梦 INSERT／MERGE 使用 CLOB 存 JSON、BLOB 绑定 bytes。首条写 SQL 前校验整批，拒绝原生 array 和空间值。DELETE replace 与 INSERT 同事务，Abort 可撤销未提交数据；Prepare DDL 在事务之外。
- Doris／ClickHouse 写 JSON 字符串，ClickHouse bytes 区分 nil、空和非 UTF-8。先整批编码，chunk 自动提交。首错阻断后续批次（含空批），Close 与重复 Close 都失败。无写错、未取消且连接关闭成功才记提交；成功空会话为零行／零批，Abort 无标记。无标记不证零副作用或 replace 已恢复。

**错误定位。** `plugin.TableWriteError` 保留因果链及 json_invalid／array_invalid／bytes_invalid／table_write_failed。确定的编码错只附实际 SQL 列序（从 1 起，达梦 MERGE 用实际排序）及声明类型。禁止猜列、用参数数代替列序或披露列名／样本。Owner 投影 v3，并记录调用目标后的副作用。适用已接入 COPY／INSERT／upsert。

**PostgreSQL TEXT[]。** 只支持一维字符串及 NULL 元素。接受 Go 字符串切片／数组、仅含字符串与 nil 的 []interface{}，或读取链的原生数组文本（string／[]byte）。文本须为合法 UTF-8 且不含 NUL，先校验再绑定原文，保留引号、空白、转义和 NULL token。拒绝显式维度／下界、多维、嵌套及非字符串值，错误定位到字段及可确定的下标。nil 容器、非 nil 空容器、NULL 元素、字符串 "NULL" 和空字符串分别保留。

源目录须保留真正的数组及其元素类型，包括带精度／长度修饰的数组。FieldInfo.ElementType 只允许省略或 string；省略要求逐值校验，其他已知类型在 DDL 前拒绝。已有列须为 text[]。对象数组要保存完整结构，必须由配置明确选择 json。

#### 动态记录与原生编码

`RecordReadSessionProvider.OpenRecordReadSession()` 返原生 record map，`EncodedRecordReadSessionProvider.OpenEncodedRecordReadSession()` 返格式化整批。每批 ≤limit，取消尽快返回，关闭回收游标。RecordBatchData 无固定字段；Notebook HTTP 用 `document: JSON` Arrow 字段，SDK 恢复 dict。[记录会话类型](../../common/engine/plugin/providers.go)。

`EncodedRecordBatchData.Content` 含恰好 `Records` 条完整记录，`Records=0` 时为空。`mongodb_extended_jsonl` 为 Canonical Extended JSON v2 的 UTF-8 紧凑行（行尾换行），无 BSON 归档语义。`BeforeEncode` 可整形为 map／slice 并保留原生值（ObjectId、日期、Decimal128、Binary）。失败终止批次，不写该记录。回调只在执行期，Provider 不读 Security 私有规则。

#### 文档记录集合的统一读取与 Elasticsearch 首版

Manager 按 typed path 对 MongoDB collection／Elasticsearch index 有界预览后关闭。MQL／DSL 与原生游标归插件。

Elasticsearch 以 `service -> index` 接 Catalog／Facts、RecordReadSession 和 QueryRuntimeProvider。Mapping 入 TableInfo，小型原生事实入 Native，分析覆盖为 unknown。Meta 仅按字段事实能力落库，缺能力只记目录。

`es_dsl` 限具体单索引及 match_all、term、字面数组 terms、range、exists、match、bool、有限排序和 `_source`。拒绝脚本、terms lookup、跨索引、聚合、自备 PIT／游标和未知节点。同一 PreparedQuery 证明读集、输出和执行，Provider 回收 PIT／search_after；超时、分片失败或未完读不能冒充完整，缺项不补 null。

开 PIT 前后核 `index.uuid`，逐命中核 `_index`，防止误读替换索引或别名。UUID 不改 ADDP 路径和指纹。文档用 `UseNumber` 解码，超出 JS 安全范围的整数以十进制字符串输出，Mapping 保留原类型，查询格式化保留数值词法。nested Mapping 不证明值基数或完整数组，字段保护核结构指纹，未证组件、未映射或结构失配拒绝。

#### 有界水位与幂等写入

- `BoundedWatermarkReadProvider.OpenBoundedWatermarkRead()` 用 `BoundedWatermarkReadOptions` 冻结上界，按稳定顺序读 `(start, upper_bound]`，从实读行产生位置。空 tie_breaker 只支持新增，watermark 必须精确匹配非空主键／唯一约束。非空时支持新增和更新，位置为 `(watermark, tie_breaker...)`，tie breaker 精确匹配非空主键／非部分唯一约束。`WatermarkCursor.Values` 用 canonical string，原生转换归源 Provider。
- PostgreSQL、openGauss、KingbaseES 冻结只读 repeatable-read 上界；MySQL、OceanBase（MySQL 模式）、TiDB 用 InnoDB repeatable-read 语义。兼容插件已开放范围见[实例能力声明](addp引擎能力声明规范.md#一基本原则)，TiDB 一致性与只读例外见[查询运行时](#联邦查询运行时)。
- `TableUpsertProvider.PrepareTableUpsert()/UpsertBatch()` 按稳定 keys 单批事务幂等。PG／KingbaseES 用 `ON CONFLICT(keys)`，openGauss 用 `MERGE INTO`，matched 不更新 keys。MySQL-compatible 用 InnoDB 和 `ON DUPLICATE KEY UPDATE`，拒绝会绕过 keys 的唯一约束。TiDB 8.5 用 `VALUES(column)`。TiDB／OceanBase 先分辨目标是否存在，已有表走结构演进、类型及唯一键检查，缺失才建库建表。
- Transfer 仅在目标提交后更新 `transfer.sync_states`，Provider 不维护任务状态。

`BatchReadOptions.Hints`、`TableReadSessionOptions.Hints` 和 `BatchData.Hints` 限同次读写的字段、空间编码、批大小等提示。禁止进入 `EngineCatalogFacts` 或 Meta attributes。

#### 受控表读取

`GuardedTableReadSessionProvider` 在原只读事务锁实际表并证明 ReadSet 和字段，Owner 再核当前 User 授权与实时保护。失败不读、不回退 BatchRead。`TableReadSessionOptions.Page` 仅传服务端分页／筛选与绑定值，无自定义 SQL。绑定原计划、实例版本和预算，关闭释放连接。

| 引擎／路径 | 证明条件与限制 |
| --- | --- |
| MySQL | 在同一只读事务持元数据锁，确认同名 InnoDB 基表且未被当前会话临时表遮蔽，再调用回调。保留原生空间编码；视图、临时表和自定义 SQL 不在此范围。 |
| HighGo | 仅非空间普通表。使用 ONLY，拒绝视图、继承／分区、RLS、规则以及未证明的类型或索引依赖。MySQL／HighGo 的读取绑定不扩大节点或整引擎 Grant。 |
| GaussDB | 集中式 Kernel 507.0.T1 非空间普通表。复用事务、锁、ONLY 分页、游标和版本共享池；插件用固定原生目录条件核验 pg_rlspolicy／reloptions、parttype、btree／ubtree 和 pg_attrdef.adgencol，按约束数组顺序取主键。缺少 PostgreSQL 目录列不能推导为安全。 |
| PostGIS | 仅一个 geometry 列的普通表。游标打开前核验，至关闭仍持表锁。排除视图、继承、分区、RLS、生成列、表达式／部分索引及未知类型依赖；使用实际安装的扩展函数读取原生 EWKB，保留源坐标。导出期间的 schema／扩展迁移及改名遵循原生运维边界。 |
| StarRocks | 此受控表会话只作隔离技术准入。目录预查、EXPLAIN 或 PREPARE 不证明同一次实际读取；既有普通只读查询按其单独证据认定。 |

#### 文件与对象的内容访问

`OpenContent()`、`OpenRange()`、`CreateContent()` 仅收本引擎 leaf `EngineCatalogPath`（公共构造器或 `EngineCatalogEntry.Path`）。Meta 物理属性限底层；文件系统和对象存储各用自己的目录模型，只共享内容流、MIME 和格式 helper。

`RangeReadableProvider.OpenRange()` 与 `RangeWritableProvider.WriteRange()` 分别读区间、按 offset 写，由 `range_read`／`range_write` 声明。对象存储通常只支持 Range 读取，文件系统可用 pwrite、WriteAt 或 seek + write。atomic_rename、transactions、formats 不属顶层 Store。`WriteOptions.UserMetadata` 只传底层自定义元数据，表读写用 Hints 或强类型 options。[Store 接口](../../common/engine/plugin/providers.go)

### ChangeStreamReaderProvider

`ChangeStreamReaderProvider.OpenChangeStream()` 绑定 topic、分区位置和拉取预算；reader 提供 Poll、PositionRanges、Assignments、Pause、Resume、Close。[变更流接口](../../common/engine/plugin/providers.go)

- `ChangeRecord` 保留原生 topic、partition、offset、timestamp、headers、key／value bytes 和消费后位置。`ChangeRecordBatch.EndPositions` 是目标成功后可提交的逐分区位置，禁止按记录数推算。
- `ChangeStreamPosition` 至少有 type、version、partition 及 canonical string values，Kafka 用 `type=kafka_offset`、`version=v1`、`values.next_offset`（下一条）。`ChangeStreamReadOptions` 传已提交位置、poll timeout 和上限。无状态分区显式选 `earliest|latest`。同 reader 的 `PositionRanges()` 提供 earliest／latest（末尾下一位置）给 lag／retention，无独立长期 consumer，不将 fetch 当提交。
- Kafka 禁自动提交，group 只分配和再均衡。撤销分区即停新 poll，未提交批由调用方完成或放弃。结果未知时不提交。Pause／Resume 只管背压，不改任务或执行状态。
- Transfer 解码原始记录（JSON、Debezium、Avro、Protobuf 等），首版 keyed JSON 生成 upsert。`PartitionedTableChangeApplyProvider.PreparePartitionedTableChangeApply()/ApplyPartitionedTableChanges()` 消费映射后行、键、操作与逐记录位置。PG／MySQL 实现 upsert、delete、skip。skip 无行，先持久化死信。

每批限一个 partition，以不可变 `apply_identity` UUID 校验源、目标、分区与位置类型／版本。业务变更及 end 同事务提交，skip 仅更新 ledger。start/end、去重、单调推进及数据库账本见[目标应用身份与分区账本](tasks/Transfer同步执行.md#目标应用身份与分区账本)和[共享目标提交与 Infra CAS](tasks/Transfer同步执行.md#共享目标提交与-infra-cas)；`transfer.sync_states` 在目标提交后推进。[目标应用与提交顺序](../../transfer/docs/transfer-基本概念及配置说明.md#目标应用与提交顺序)

### QueryRuntimeProvider

按 `QueryRequest.Language` 及 `capabilities.compute.query.languages` 选 Provider。SQL、MQL、表格 Cypher、OpenSearch DSL、Mango Query 共用 QueryResult。Fields 与 Columns 同序，以实际输出描述（SQL 用同一 `sql.Rows.ColumnTypes()`）记录名称、NativeType、类型及精度。未知保留 unknown 和原值。

Develop 用原值与字段缓存，按当前授权重投影并施加保护后再编码 bigint／decimal；抑制同步移除字段事实。execution metadata 只收观察 DTO，HTTP 编码不进入内部搬运。

| 同一查询上的操作 | 接口职责与返回值 |
| --- | --- |
| `QueryRuntimeProvider.QueryLanguages / GenerateSampleQuery / PrepareQuery` | 语言、样例，以及由真实请求冻结的单次消费计划。[接口声明](../../common/engine/plugin/providers.go) |
| `Analysis / EngineReadScope` | 语法、参数、作用域、结构覆盖与诊断；执行前涉及的引擎范围。[诊断类型](../../common/engine/plugin/query_analysis.go) · [引擎范围](../../common/engine/plugin/query_engine_scope.go) |
| `ReadSet / OutputLineage` | 完整的来源 leaf 集合及逐来源字段到结果的绑定。证明失败保留相应类型化错误。[读取计划](../../common/engine/plugin/query_read_set.go) · [输出血缘](../../common/engine/plugin/query_output_lineage.go) |
| `Execute` | 执行上述同一 PreparedQuery 一次。连续读取见[查询读取会话](#查询读取会话)。 |

`QueryRequest` 冻结 Engine、语言、参数、TargetPath、只读属性及原生解析结果。准备、取证、普通执行及连续读取共享该绑定。

`EngineReadScope()` 证明全部可能访问的 Engine，计划保存深拷贝。未知返 `ErrQueryEngineReadScopeUnresolved`，继续按 ReadSet 核验，不采信自报或事后补证。见[保护范围排除](addp数据安全与隐私保护实现规范.md#查询保护的引擎范围排除)。

**物理输出绑定。** ReadSet／OutputLineage 描述保护前逻辑请求。`OutputTransformPreparedQuery.BindOutputTransforms()` 要求已认证且非空的 `SQLQueryOutputCompilerProvider.SQLQueryOutputCompiler()`。仅使用冻结查询和参数绑定中立直接列操作。策略、主体及许可留在 Owner，筛选、连接、排序、分页保留。执行前只绑定一次，失败不执行或退原 SQL；分析检查协议暂不组合。

| 核验点 | 契约与限制 |
| --- | --- |
| 单表通配符 | 原生 PostgreSQL／MySQL 允许普通基表的 `*`、`别名.*` 与同表直接字段／别名混合。按冻结输出血缘的深拷贝展开，保留顺序、结果名唯一，同一敏感列的每个输出别名都要保护。允许一层显式别名的直接分页投影，仅转换最外层。多表、多层派生、CTE 通配符、计算混合或重名不在此范围。 |
| 执行前复核 | 同一只读事务锁实际基表，核身份、全列名称／次序、原生类型、可空及精度。原生零行 `SELECT *` 验权限与实际可见列（含 MySQL 隐藏列）。空结果也复核，失败拒绝；锁持至执行或游标结束。 |
| 普通与连续交付 | Execute 先消费私有核验列；`ConsumeSQLPreparedReadSession()` 逐批 `FinalizeBatch()`，保留类型、精度、偏移和真实会话证据。Rows／Columns／Fields 同步移除私有列和被抑制列，失败不交付部分批次。`ConsumeSQLPreparedQuery()` 拒绝已绑定转换，原子表写不可跳过校验。 |
| PostgreSQL | 直接列及别名支持字符串前后掩码、固定值与移除；显式命名的未保护显示表达式可保留，仅值发生转换的别名／序号排序须绑定回原表达式。只读非递归 SELECT CTE 保留内部筛选和分页；递归或写入 CTE 拒绝。保留显示表达式的认证限普通 Execute。游标须在事务内证明实际读取，仅额外接受编译器使用的显式 pg_catalog 字符串内置函数、text 参数转换和内置操作符，核对原生函数身份；用户函数、源字段转换、自定义类型不在范围。 |
| MySQL | 首期仅编译直接列，单普通表可补全无歧义限定名，JOIN 要求显式来源。Service 派生表包装的每层 SELECT 均须符合只读语法且有直接血缘，只改最外投影。别名／序号排序绑定回原限定列；原问号参数与新增参数按最终语句排序并保持值归属。SQL mode 下无法证明等价的文本字面量或复杂表达式拒绝，使用绑定参数。 |

SM3 等已验证且未下推的标量操作由共享 Go 结果保护执行；要求原生操作但无法安全编译时拒绝。实际覆盖按各出口门禁与 Online 证据。

**诊断。** `QueryAnalysis` 返回稳定码、参数及 typed error／SQLSTATE 因果链。PG 语法、缺表或不可见、函数未解析分别用 `query_syntax_invalid`、`table_not_found`、`function_not_found`。对象证据取本次 AST、typed SQLSTATE／Position、查询摘要和字节偏移。缺证省略，不执行试错或解析 Message／Detail／Hint。

**纯定义检查。** `QueryDefinitionChecker.CheckQueryDefinition(QueryDefinition)` 用固定请求及已存 SourcePath／Source／SchemaCoverage 返回部分 Output、覆盖度和 supported／unsupported／unknown。Owner 绑定请求、快照及摘要；无需连接、Context、PrepareQuery，无读集、血缘或授权。

| SchemaCoverage | 可报告的结论 |
| --- | --- |
| `complete` | 当前分析范围全部可见字段已证明，可判字段缺失。 |
| `sampled` | 仅限样本内事实，未观察字段不能判为不存在。 |
| `unknown` | 只报告可证明的语法、参数、作用域和策略诊断。编辑态裸关系参数缺执行 locator，亦属此类。 |

动态结构默认 sampled／unknown。MongoDB 纯分析限单集合、简单 `$project`（包含、排除、别名）。未观察字段与复杂结构不补 NULL 或默认值；目标声明及常量由 TableWriteDefinitionChecker 核验，确定拒绝优先。见[快照覆盖与未检查项](../../transfer/docs/transfer-基本概念及配置说明.md#快照覆盖与未检查项)。

**原子表结果。** `compute.query.table_result=true` 时，`TableResultProvider.PrepareTableResult()` 冻结同 Engine 只读请求、参数、目标和 append／overwrite。Owner 按同一 ReadSet 核权保护，单次 Execute。Provider 同事务锁两端、复核来源及字段并 INSERT SELECT，overwrite 的 DELETE 在同事务。目标不能是源；拒绝闭包未证的触发器、规则、生成列、RLS、外键、级联、自定义类型和用户函数 CHECK／索引。须覆盖全部原生有效列，避免隐式默认读取。

Provider 注入固定原生目录表达式，复用事务与目标校验，失败不换 SQL。PG／Kingbase 用 `pg_class.relrowsecurity`、`pg_attribute.attgenerated`，openGauss 用 `pg_class.reloptions` 的 `enable_rowsecurity`、`pg_attrdef.adgencol`。Kingbase 内置类型及函数另含 `sys_catalog`。

返回提交行数、实时结构和按目标实际列位的字段映射。别名不决定写位；转换为 derived，无来源为 generated，缺证为 unavailable。Locator、schema hash 和执行事实归 Owner。INSERT SELECT 无读取后脱敏，Owner 对完整 ReadSet 持 unmanaged 门禁至事务结束。

**实际执行绑定（2026-11-18 确认，首批待验收）。** 首读前用原只读连接、事务及实际计划／游标证明全部业务来源。PREPARE、只读标记或目录快照不足；视图、函数、外部表、临时遮蔽、继承／分区、同名替换须有完整证明。区分未知与已证空集。Owner 在下一批和交付前复核许可，失败关闭原会话。各 SQL Provider 单独验来源、读前阻断及 `ReadSessionEvidence`。见[逻辑资源目标与执行约束](addp授权上下文规范.md#554-逻辑资源目标与执行约束)。

- **原生依赖。** 普通列、别名和全列共用业务表 ReadSet。原生内部目录、字典和坐标表沿源库权限，核组件原生成员身份，不建 DataItem 或 Grant。间接业务表及外部源仍须证明。函数目录不全时仅接受已证纯值或字典运算。诊断只记 Engine、函数身份和原因。
- **达梦 DM8。** 首批支持显式 `schema.table` 的本地普通表、普通投影、条件和 JOIN。执行用同一只读事务验证大小写敏感事实，以原生目录证明对象 ID 及表类型，逐表锁定并复核 ID 后裁决全部来源。执行中的限定名规范化为已锁定对象的带引号标识。视图、同义词、临时／外部／分布表、虚拟列及依赖未证语法在读前拒绝。源端目录探测和意向共享锁独立计量。`make test-common-dameng` 使用只获两表读取权限的一次性源账号核对单表、JOIN 和拒权路径，核查账号清理。
- **PG。** 同事务按有效 `search_path` 绑定限定名，保留 CTE 作用域。`COUNT(*)` 核原生聚合，单表整数转换核源列及目标类型。已证 PostGIS `ST_AsText(geometry)` 与 `ST_SRID(ST_Transform(geometry, target_srid))` 可读；JOIN 额外来源与撤权独立核验。
- **MySQL。** 按同一事务的 database 与已证 SQL mode 解析、锁定 InnoDB 表，再核 System 许可。同一计划执行，普通与空间列共用表级判权，函数保留实际输入来源。视图、未证函数或模式拒绝。
- **TiDB。** 须启用元数据锁，无历史快照／陈旧读。同一 REPEATABLE READ 事务以无值原生访问绑定普通表，再由 System 核权。不切会话、改集群变量或开启只读 noop。
- **OceanBase MySQL 模式。** 普通只读账号在同一事务核对 SQL 模式、默认库和每张实际业务基表，再按完整 ReadSet 核权、执行。DBA 将改名、同名重建及表与视图互换安排在相关工作台查询结束后。此范围以源库变更窗口维持对象身份，零行探测用于核对表，不承担元数据锁语义。
- **StarRocks 3.5.21。** Develop 原生只读查询只接受 `default_catalog` 内部普通表。在同一专用只读连接核对当前 Catalog、默认库、SQL 模式及完整 ReadSet，经 System 逐表核权后执行原生语句。对象身份依赖 DBA 将改名、同名重建和表视图互换与工作台查询错峰。此路径使用单语句只读边界。
- **Doris 2.1.0。** Develop 在同一连接核对 `internal` Catalog、默认库、SQL 模式及全部业务基表。Doris 目录以 `BASE TABLE` 和 `ENGINE=Doris` 标识内部 OLAP 表。通过 System 逐表核权后按单语句只读边界执行，表改名、同名重建和表视图互换安排在 DBA 变更窗口。

#### 读取集合与输出血缘

ReadSet 先于 OutputLineage，均取同一 PreparedQuery。Develop、Service、Transfer 用于核权、保护、血缘或审计，无上层重解析或自动授权。未纳管 Tenant 不调用 OutputLineage。

| 事实 | 必须证明 | 证明不足时 |
| --- | --- | --- |
| `QueryReadSet` | 限 ReadOnly=true，按真实方言、命名空间及绑定解析全部 leaf 与间接来源。显式根及 Engine ID 的 `catalog.path/v1` 排序去重，CTE 名不入集。不读取业务值，可按目录模型生成现行指纹。 | 返回类型化 unresolved；TargetPath、对象摘要、文本匹配、调用方 locator 或 Meta 搜索不可替代。不另设 ResolveQueryReadSet，也不声称门禁已安装。 |
| `QueryOutputLineage` | 每 leaf 唯一 QueryOutputSource，实时 Fields 可比对 TableSchemaSnapshotHash；IdentityOutput 表示同路径，Bindings 区分 direct（可别名）／derived（含全部值依赖），OpaqueOutput 表示已知源但字段未证。 | ErrQueryOutputLineageUnresolved 或显式 opaque。仅原生语法证明无字段值输出（如 count(*)）可空绑定；不可按名称猜测或以局部映射放行。 |

过滤、连接条件、排序和分页的行选择依赖单列。CASE 条件和函数参数等属于值依赖。受保护 derived 输出按 Owner 规则拒绝，不继承直接列原值授权。证明字段不授予 SQL 重写能力。

**PostgreSQL。** 结合 AST、当前目录和 `search_path` 解析名称，在各作用域排除 CTE。普通／分区表及物化视图取自身 leaf；普通视图递归纳入 `pg_rewrite/pg_depend` 底层关系。临时表、外部表、系统目录及不可证来源为 unresolved。

- 函数候选含重载、默认／variadic 参数及可见范围。须为非集合返回、非 SECURITY DEFINER 的 IMMUTABLE／STABLE 函数，且是 pg_catalog 中 internal 内置函数或经 OID／pg_depend 认证的扩展成员（目前仅 postgis）。递归核参数、过滤、窗口表达式。VOLATILE、表函数和未证候选或视图依赖拒绝。
- 普通表、非递归 CTE、别名派生表及 JOIN 逐层传字段。直接列／别名／可唯一展开星号为 direct，表达式及位置 UNION 为 derived。UNION 取首分支名，分支匿名或重名不自动构成歧义，按名引用仍须唯一。JOIN USING 按连接类型取值，隐式类型归一可能导致 derived，故统一记 derived。FILTER 和 DISTINCT ON 的行选择不计值来源。
- 视图字段本身可直接绑定，未展开的底层值依赖标 opaque；递归 CTE、标量子查询、窗口输出、有序集聚合、NATURAL JOIN、重名、歧义及未证字段亦标 opaque。openGauss／KingbaseES 显式转发已认证范围，各自保留原生 engine_id 与路径，不继承 PostGIS 或 CDC。

**MySQL、OceanBase（MySQL 模式）、TiDB。** 按当前 database 解析未限定表名，每个来源（含 JOIN 和派生查询）须在 information_schema.tables 唯一证实为 InnoDB BASE TABLE。视图、FEDERATED、临时表、系统库、动态标识符及缺表为 unresolved。

- 函数只接受未限定、无窗口的 `count`、`sum`、`coalesce`、`date_format`、`date_add`、`truncate`、`char_length`、`substring`、`locate` 及可证参数。变量赋值、写入、锁定、递归 CTE、未证集合操作、存储函数或 UDF 均拒绝。
- JOIN、非递归 CTE、别名派生查询传播全部值来源。表达式、聚合、位置 UNION ALL 为 derived，改名保留标志，只合并同源同字段。常量、参数、count(*) 已证时可空绑定。缺派生表别名、重名、歧义或缺列为血缘错误；ReadSet 完整但子查询、DEFAULT 等输出未证时全标 opaque。StarRocks 只共享已证解析范围；星号见[物理输出绑定](#queryruntimeprovider)。

**MongoDB。** find 原结构为 identity，distinct 将指定字段 direct 映到 `value`，count 无字段值输出。aggregate 仅证明由 `$match/$unwind/$project/$sort` 组成且能逐阶段唯一追溯的透明管道；投影限保留、排除、直接别名和 `$ifNull: ["$field", null]`（唯一可作 direct 的空值归一化）。`$unwind.includeArrayIndex` 为派生值；其他阶段、复合对象、动态字段路径、未知表达式或来源不唯一均返回血缘错误。

#### 查询读取会话

`QueryReadSessionProvider.OpenQueryReadSession` 用同一 PreparedQuery，按 `ReadBatch(limit)` 读取后关闭。须 ReadOnly=true、外层 Limit／Offset 为零，保留原语句显式 limit，无循环预览或内存全量累积。[会话接口](../../common/engine/plugin/providers.go)。

表与查询会话通过 `ReadSessionEvidence.ReadSet(ctx)` 从原事务和游标交付独立副本，关闭后可保留。证明须覆盖准备至执行间的 DDL 变化。缺证为 ErrQueryReadSetUnresolved，不用预查或目标表补，不改变读取结果或触发成果自动授权。PG 表会话限显式 schema 普通基表及透明查询，视图、RLS、继承／分区、用户类型／函数／运算符及未证索引、访问方法或表达式不准入。受控读取的读前拒绝另见[受控表读取](#受控表读取)及[实际执行绑定](#queryruntimeprovider)。

| Provider | 会话及实际读取证明 |
| --- | --- |
| PostgreSQL | 表／查询在数据库强制的只读 repeatable-read 事务中使用服务器游标。打开后用该事务目录核验 `ReadSessionEvidence`；证明查询失败用 savepoint 回收，不污染游标或以预查 ReadSet 补证。显式排序算子（ORDER BY ... USING）和 TABLESAMPLE 可能调用额外函数，超出来源证明范围；原查询的执行支持范围独立。 |
| MySQL | 同一只读 repeatable-read 事务校验输出保护，使用单一流式结果集，每批执行计划的 finalizer，保留 decimal／bigint 精度、SQL NULL 和原始字节。取消、失败、提前关闭均回收结果集、事务及连接；无事务内来源证明时不声明会话证据。 |
| MongoDB | 限 find／aggregate，允许 `$project/$unwind/$group/$unionWith` 整形，任一层 `$out/$merge` 拒绝。[字段血缘](#读取集合与输出血缘)独立判定。 |

PostgreSQL 查询游标与 GaussDB 受控表分页的 `FETCH` 按当前游标获取结果描述。物理连接可跨会话复用，前一个游标的列数、类型和结果格式不参与当前读取。字段探测和分批读取遵守同一规则。

**SQL 值。** 按实际结果列的 Provider 类型解码。bytes（含 BYTEA、别名或表达式）用独立 []byte，区分 NULL、空及非 UTF-8，JSON 用 Base64。文本、精确 numeric／JSON 保留原文本；达梦沿共享扫描器读取原生类型与精度。

**空间值。** MySQL 用原生 SRID＋WKB，PostGIS 依已证扩展 OID 解码 EWKB。保留原坐标、维度与逐值 SRID，不猜类型或重放；快照复制字节。保护后 `QueryRowsForJSON` 投影 `{wkt: string, srid: integer}`，保留精度、EMPTY、SRID 0、null 和脱敏字符串；表预览用 RowsForJSON。

页面按 `fields[].type=geometry` 展示类型／SRID，共享弹窗提供完整 WKT，不解析旧二进制、补读或无坐标验证上图。[联邦查询](#联邦查询运行时)。

#### 联邦查询运行时

联邦查询绑定 Runtime、目标与来源，提供语言、分析、引用解析和执行。见[接口／请求](../../common/engine/plugin/providers.go)及[受保护读取计划](#联邦查询准备与保护读取计划)。

| 输入 | Provider 契约 |
| --- | --- |
| `QueryOptions.Args` | 仅作驱动值绑定。调用方用 `common/query.Dialect.Placeholder` 从已有 Args 长度续编占位符（PG `$1/$2…`、Oracle `:1/:2…`、MySQL `?`）。Provider 不二次扫描、改写或插值。 |
| `Parameters` | 当前语言声明 `capabilities.compute.query.parameters` 才接受非空；参数集合须与引用精确一致。SQL 将 `:name` 编译为绑定占位符，Cypher 将 map 交驱动，MongoDB 解析 JSON 后仅替换独占 `{"$param":"name"}` 的值节点。禁插值、字面量格式化和动态标识符。 |
| `Describe=true` | 同一入口完成授权、挂载与对象表改写后做原生 describe，只返回输出结构。禁止通过扫描结果推断；仍须只读校验、Execution Authorization 和资源限制。 |
| `Spatial=true` | 由已发布空间元数据或明确执行上下文选择；探测联邦 SQL 输出或可执行样例可保守启用。DuckDB 在锁定独立会话配置前从随包目录加载 spatial；禁止猜 SQL、请求内联网安装或自动加载。 |
| 连接与身份 | `runtimeConn` 只含 Runtime protocol/host/port。`CallerAccessToken` 是同步 Bearer，标记 `json:"-"`，不入正文／定义／记录／日志。Runtime 用自身 Service Principal 消费 ExecutionAuthorizationID，不索取源 connection_info。 |

`FederatedQueryRuntimeProvider` 当前标准 HTTP 协议为 `addp.query-runtime/v1`：

- `GET /health`：运行时和离线扩展完整性检查。
- `POST /api/v1/queries` 准备只读查询，返回本次会话编号、来源引擎版本及已证明的来源事实。DuckDB 自身承担运行时，无外部计算目标版本。
- `POST /api/v1/queries/{id}/execute` 由同租户、同一服务调用方消费已准备的查询一次，SQL 与参数在准备时固定。
- `DELETE /api/v1/queries/{id}` 关闭会话。结束、失败、取消或达到执行授权与预算中较早的截止时，Runtime 回收连接。Develop 核原人员范围，Service 沿发布定义及现有执行授权。

`TargetEngineID`（`target_engine_id`）仅指外部计算目标，不混入 SourceEngineIDs。目标即 Runtime 时省略，DuckDB 拒绝非零目标。Develop 入队前冻目标、Runtime、执行受众及来源 ID，领取复核，缺绑定即拒绝。受众由同一能力路由确定，源与目标各自授权，不传目标连接或回退 DuckDB。见[引擎绑定](../concepts/addp引擎体系图.md#duckdb-联邦查询-runtime-边界)。

**Spark。** 内置 HTTP Runtime 只派发绑定的 Business 集群，与工作流共享服务但隔离会话。Driver 递归核 Catalyst 未解析 CTE／子查询，只准已证节点、纯内置表达式及授权 JDBC Catalog 三段式名称。拒绝未知节点、外部路径、临时视图、表值函数和命令。不得提前 SparkSession.sql 或继承工作流 UDF、扩展、Catalog。Driver、HTTP、工作台、授权分别验收。

Spark 3.5.0 查询专用 SparkPlugin 在 Driver／Executor 安装同一精确 JDBC 方言，保留原始名称、原生类型和下推；MySQL NULL 排序仍用原 Builder。固定 JAR 编译 Java 11 字节码，执行只核指纹及加载，无现场构建、下载或 Worker 改动。见[Spark 方言与构建](../../engines/spark-workflow/README.md#同步查询与-jvm-方言构建)。

Runtime 按 execution 与 EA 逐源取连接，约束挂载、路径、内存、线程、临时目录、时间和行数。DuckDB 传 HTTP 取消，未实现独立取消时不声明 supports_cancel。结果共用 columns/fields/rows、精确数字及零行 Schema，DuckDB 用 Decimal／STRUCT／LIST，Spark 用 DataFrame schema。消费方无损解码后保护、缓存，未知类型拒绝。

**对象表。** Meta 以 `item.data_type=table`、`item.format`、`item.layout`、`storage.physical_path` 识别，DuckDB 限 Parquet single／whole 原 leaf，无 `lake_table` 或 `lake_mode`。Service 冻 `object_table`、`federated_source_engine_ids`、`federated_object_tables`，实例绑定见[执行快照](../../service/docs/architecture/查询发布与执行.md#执行绑定与依赖快照)。Develop 用 `execution_config.engine_id` 绑 Runtime，候选仍保留真实 Source Engine。缺事实先修复扫描。见[DuckDB Runtime 与离线扩展](../../engines/duckdb/README.md)。

**样例。** `GenerateSampleQuery()` 以 SampleQueryOptions.Path 定 leaf 并核实时目录；联邦另用当前 User 的派生只读授权原生探测。`identifier_quotes.sql` 保留物理标识，仅清洗虚拟别名。词法跳过注释／字符串并拒绝歧义，候选须原生证明。同一 PrepareQuery 验证执行；通配符血缘未证则枚举实时字段。缺源或失败返回不可用，无占位查询或默认库；MongoDB 可见范围由原生 roles 决定。

**只读执行。** ReadOnly=true 时采用真实只读事务、只读路由、只读命令白名单或等价约束。SQL Provider 通过 `ControlledReadOnlySQLProvider.ControlledReadOnlySQLBoundary()` 声明：
- `database_transaction` 建立真实只读事务。
- `validated_statement` 先做共享 SQL 副作用校验，再走该 Provider 已验证的单语句路径。要求一致性快照的读取仍须有事务；未知边界拒绝，不按引擎名单回退。
- **TiDB 8.5.8** 普通查询走 validated_statement，有界水位只在 Snapshot Isolation 上执行 Provider 生成的 SELECT。READ ONLY 是 noop；禁用 `tidb_enable_noop_functions` 伪造只读事务。见[TiDB 能力](addp引擎能力声明规范.md#一基本原则)。
- **StarRocks 3.5.21** 走专用 SELECT 账号、validated_statement 及服务端绑定，不用显式事务、客户端插值或失败切换。复用池、分页和扫描；精度以实测原生结果为准，无跨批快照或有界水位。双架构准入、本 Provider T2、平台 T4 分别认定。

SQLQueryRuntimeProvider.ExecuteSQL() 是 SQL／batch read 适配 helper。新增非 SQL 语言沿普通查询契约，不恢复 DocumentQueryRuntimeProvider。

#### 联邦查询准备与保护读取计划

`PreparedFederatedQueryProvider` 在受控会话交付 QueryReadPlan、各源实际 Catalog Model、单次 Execute 和 Close。Develop 不解析 SQL 或拿候选补证，来源未证拒绝。Spark 只走准备 → 保护 → 执行，首期拒绝已纳管计算目标，未承诺脱敏或跨请求缓存。

**Trino 484。** Business Trino 为联邦计算目标。Develop 承接协调器的受认证回调，以原人员执行绑定签发独立的只读受众 `trino`。首版来源限已登记的 PostgreSQL、MySQL 普通表。入队时固定来源引擎 ID、目标引擎版本及部署批准摘要。准备阶段固定 SQL、来源连接版本和表列集合，执行回调须匹配该集合；实际读前与结果交付前均由 System 重新核验当前来源授权。表列证明还须通过共享数据保护。只有通过上述链路的目标才可在工作台开放。首版仅接受部署时可以核对实际连接的静态 catalog。部署绑定须关联协调器、来源引擎 ID 和连接版本；System 在每次来源授权观察中核对登记类型、主机、端口、数据库及连接账号。静态清单另以 `jdbc_host`、`jdbc_user` 明确容器实际连接的主机和专用只读账号；这两项属于部署事实。JDBC 沿用登记端口及数据库，主机使用登记地址，或由部署方确认 `localhost`／`127.0.0.1` 经 Docker 的 `host.docker.internal` 指向同一宿主端口上的同一实例。镜像核对实际登录的库和 JDBC 账号。MySQL 回调中的 database 必须与已绑定的库一致。来源授权核对当前登记事实和来源连接版本。协调器的首次批准和证书轮换由部署方办理。Develop 从部署方提供的只读目录按租户 ID、目标引擎 ID 及登记版本选择批准记录。记录固定 HTTPS 端点、协调器证书和来源清单。普通引擎编辑与查询请求均无权提供或替换这些信任材料；缺少匹配记录时拒绝提交查询。 Business 镜像在 Worker 实际读取的 JDBC 连接上核验普通表类型，并保持源端事务至读取结束；取消须传到正在等锁的源端语句。视图、无法证明具体表的读取计划均拒绝。部署固定关闭聚合、连接和 Top N 下推，聚合与排序由 Trino 完成。

来源清单每项的 `version` 必须等于 System 的 `connection_version`。迁移时以当前登记版本初始化，不能追认迁移前过期的旧批准。修改描述、名称、刷新能力或只调整连接池不推动连接版本。变更数据库、凭据、地址等连接配置或恢复登记时取新的登记版本，即使以后改回原值也必须重新批准。目标协调器仍按登记版本批准。Spark SQL 等使用自己的运行时来源身份校验，不读取 Trino 清单。

当已批准来源的连接版本发生变化且登记连接身份仍匹配时，System 先核验当前执行资格和本次全部表的当前读取授权，再报告绑定过期。读取仍以批准版本完全匹配为前提。Develop 在查询工作台提示用户联系部署方重新核对并批准来源。System 运维日志记录租户、查询执行、目标和来源引擎 ID、catalog、批准版本及当前版本。登记连接身份不匹配或读取授权不足时沿用已有拒绝结果。

由 Develop 接入原生协议的通用引擎使用 `NativeFederatedQueryProvider` 规范化协调器地址，协议适配和部署批准留在 Develop。System 以协调器 HTTPS 主机和端口登记 Business Trino，声明只读联邦查询能力。连接检测使用 TLS 验证及原生协调器信息，核对 HTTPS 主机名、版本、角色与启动状态。部署方可为 System 的 Trino 探测配置专用 PEM CA，配置后仅使用该 CA 文件中的信任根，未配置时使用系统信任库。手动测试与周期探测共享这一配置。Develop 只展示有部署批准的登记。工作台的来源按当前已批准的来源引擎 ID、登记版本和有效数据可见性筛选。联邦引用的首段使用部署批准的真实 catalog 名，后续各段沿用 Source Owner 确认的原始名称。

Spark 准备响应携带同次授权消费所得的目标和来源版本。PG 按实际关系类型、RLS、继承和持锁证明来源。未投影扩展列不阻断普通列，普通列与全列共用表级判权。JDBC 类型和 Catalyst 函数分别原生验证。

### SQL 文本筛选

`TextPredicateSQLProvider.TextPredicateDialect()` 返回该引擎唯一 `TextPredicateDialect.Contains(valueSQL, substringSQL)`，由结构化 SQL/table 筛选与分析编译共用。仅接可信列式与绑定占位符，nil 为未实现。原生 PostgreSQL／MySQL 已实现，其他 Provider 须独立准入。

`contains` 区分大小写与重音，按字面保留空白、Unicode、`%`、`_` 及反斜线。任一 NULL 得 NULL，空子串匹配非 NULL 文本。Service 用 System Client SDK 核当前 Provider，失败报错，可用性进入消费指纹。Workbench 见[字段筛选参数](addp数据服务消费与数据应用规范.md#71-字段筛选参数)。

### 数据库无关分析计算契约

PostgreSQL、MySQL 与 TiDB 提供 AnalyticalCompilerProvider。声明与实例准入见[分析计算能力](addp引擎能力声明规范.md#411-分析计算能力)，以下规范计划、编译和执行。

#### 所有权与依赖

- `common/query/plan` 拥有中立计划，仅依赖通用类型和纯值。不依赖 `engine/plugin`、`resourcetree`、Owner、数据库驱动或 HTTP client。
- `common/engine/plugin` 定义编译请求、物理绑定及接口，可依赖 `query/plan`。`EngineCatalogPath` 只在绑定层，避免包循环。
- `common/engine/plugins/<engine>` 拥有原生实现，`common/query/sqlcompile` 不导入具体引擎。MySQL／TiDB 共用 `common/engine/plugins/shared/analytical` 的方言与执行核验，各自注入目录、系统库、认证和字段加载器；TiDB 独立认证版本、会话和语义。
- Model 拥有指标修订、业务计算、关系解析与计划构建。引擎只接中立计划，拒绝指标 ID、`count_distinct`／`directional_overlap` 业务操作名及 Outdoor 专用字段。
- Service 拥有发布、消费授权、请求校验、cursor 与结果，将排序／筛选／分页映射到通用请求。Workbench 只消费 Service 契约。

`make test-common-tidb` 核 Common Provider、Model 指标金样及 Service 受控查询；发布持久化走各自 PG 门禁。真实 Gateway、IAM、Meta、Standard、Model、Service 发布链归 Hosted T4。

#### 指标能力扩展影响矩阵

| 变化类型 | 首要修改位置 | 现有引擎是否通常需要修改 | 约束 |
| --- | --- | --- | --- |
| 由现有 `scan/filter/project/join/distinct/aggregate/date_buckets` 组合出的新指标 | Model 指标契约和逻辑计划构建 | 否 | 只增加业务语义，不增加数据库原语 |
| 计划已有节点的新组合或新结果请求 | Model、`common/query/plan` 的组合校验 | 否 | 结果请求必须继续保持数据库无关 |
| 新的统一表达式或计划节点 | `common/query/plan`、`common/query/sqlcompile`、Model | 仅在方言确实不同且无法复用已有原语时 | 先定义跨引擎语义、NULL/错误/精度规则和共享一致性用例 |
| 只有部分引擎能够兑现的原生能力 | 引擎独立方言与实例能力检查 | 只修改支持该能力的引擎 | 使用独立可选能力或明确拒绝，不能静默降级为近似语义 |
| 新增 SQL 引擎 | 新引擎 Provider、目录/类型映射、实例认证和 Provider 门禁 | 不修改 Model/Service 指标逻辑 | 必须消费既有计划和编译契约 |

不支持的扩展由 Check／Compile 拒绝；新增原生原语按矩阵决定方言与 SupportReport。

```mermaid
flowchart LR
    M["Model：指标契约与逻辑计划"] --> P["Common：计划校验与编译入口"]
    S["Service：冻结计划包与结果请求"] --> P
    P --> E["当前引擎：独立编译器"]
    E --> Q["QueryRequest → PreparedQuery"]
    Q --> G["既有授权与数据保护"]
    G --> X["Execute → 统一结果"]
```

#### 契约一：逻辑计划

`addp.query_plan/v1` 的 `relational_analytics_v1` 限同引擎只读表格分析，不含联邦、写入、DDL、递归、任意 UDF、窗口或通用优化器。

Go 节点用类型化载荷与 JSON 标签复用 DTO，无任意 map、原生函数名、查询片段或地址扩展。

| 结构 | 必须表达的内容 |
| --- | --- |
| `Plan` | `schema_version`、`semantic_profile`、节点集合、根节点、参数声明、输出契约及断言 |
| `Node` | 唯一节点 ID、确定操作标签和唯一对应的类型化载荷；输入只能引用当前计划节点 |
| `SourceID` / `ColumnID` | 计划内的数据源与列身份，不是 Model 表／字段 ID，不是原生标识符 |
| `Expr` | 列引用、参数引用、类型化常量、布尔／比较／算术／条件／日期表达式；无 native expression 扩展口 |
| `Parameter` | 唯一名称、类型、必填、允许值等；复用既有参数值和选项语义，实际请求值不进入冻结计划 |
| `OutputContract` | 唯一字段、数据类型、可空性、必要的精度及非空唯一稳定键；复用 `common/datatype`，稳定键由 owner 与通用校验共同约束 |
| `Assertion` | 违例关系节点和通用稳定错误码；`assert_empty` 表示违例关系必须为空。引擎负责执行，不自行定义检查范围 |

- 逻辑名称（含 `ColumnRef{Input, Name}`）最长 128 字符，以字母或下划线起始，其余为字母、数字和下划线。物理标识符按 Provider 规则。
- 首期类型为 string、bool、int、bigint、decimal、date。`Literal{Type, Text, Null}` 保存精确值，decimal 为 DECIMAL(38,18)。多语言标签不进 `Allowed`。字段仅复用 FieldInfo 的 Name、Type、Nullable、Precision、Scale。`StableKey` 校验非空且无重复字段，真实唯一性由 Owner 保证，可显式追加违例断言。
- `plan.Decode` 拒绝未知／大小写别名、重复键与多段 JSON；`Validate` 核悬空、环、节点唯一、类型及预算。上限为 512 节点、关系／表达式深度各 128、16,384 表达式、1 MiB JSON、参数／断言各 128、允许值 100、常量 1,024 行，另限内部遍历。编译 limit ≤100001。
- `CanonicalJSON`／`Fingerprint` 不改输入，规范化数值与无序集合，保留有意义的顺序。

支持 `scan`、`filter`、`project`、`join`（inner/left/cross）、`distinct`、`aggregate`、`union_all`、`constant_rows`、`date_buckets`、`sort`、`limit`。计数、`sum_decimal`、求交、分母和补零用通用组合，不增加指标专用节点。

统一语义：

- **日期与月桶。** DATE 限公历 0001-01-01 至 9999-12-31 的 ASCII `YYYY-MM-DD`，无时区。CAST 前核格式、日历，拒绝自动修正。NULL 传播，非法报求值错误。`date_buckets(start, end, max_months)` 使用左闭右开区间，end>start，max_months 为 1–120。从相交月月初起桶，原区间滤源，结束月初不入桶。节点内独立验证，先限制原生偏移以防越界。
- **日期运算。** `month_start` 取月初。`add_months(date, months)` 用整数偏移，目标月无原日号则取月末，无月末粘性。例如 2026-01-31 → 2026-02-28 → 2026-03-28。零保持，负数向前。运算前核范围，已求值错误不能因 NULL 消失。
- **NULL 和聚合。** NULL 比较为 unknown，filter 仅留 true。`not(is_null(column))` 及其 AND 合取项可收窄该节点输出可空性，无 OR 推导或改源字段。count_rows 数全部行，count_value 数非 NULL；distinct／group 合并相同 NULL 键。不得用 COUNT(DISTINCT) 替代去重后 count_rows。sum_decimal 限 DECIMAL(38,18)，忽略 NULL，空／全 NULL 返回 NULL，溢出报错。Model 显式表达排除 NULL 或补零。
- **文本。** 比较、分组、成员判断保留大小写与尾空格。sort 显式声明方向和 NULL 位置，文本用确定的 UTF-8 二进制顺序。`contains(value, substring)` 沿[文本筛选](#sql-文本筛选)，结果为可空 bool。`text(value)` 保留 string 原样，整数用完整十进制，无正号或多余前导零，decimal 去小数尾零和无用小数点且零固定为 `0`，bool 小写，DATE 用十位格式。无指数、分隔符、浮点中转或会话 DateStyle、时区依赖。NULL 与已有错误各自保留，展示格式归展示层。
- **数值。** `integer` 只接受可精确表示的有符号 64 位值，decimal 小数部分须全零且范围合法。CAST 前生成安全表达式和独立违例，内部 NULL 占位不得当成功。整数加减乘返回 bigint，含 decimal 的加减乘及所有除法返回 DECIMAL(38,18)。小数乘除舍入到 18 位，最近值且中点远离零，再查范围。精确中间值及余数归方言，禁止先溢出或用会话默认精度。非 NULL 除零报错，NULL / 0 仍为 NULL，子表达式错误保留。
- **求值范围。** `case(condition, then, else)` 总求条件，仅求实际分支，false／NULL 走 else；COALESCE 至首个非 NULL。已求值错误不受补值、过滤或内部 NULL 掩盖。业务值和断言同一只读语句，分页、投影、筛选只包结果根。参数只传值并绑定一次。

#### 契约二：编译接口与物理来源

`AnalyticalCompilerProvider` 返回精确 Identity 的编译器。Check、Compile 复核完整请求，不接 I/O 或实参。实例由执行事务内的 validator 认证。[分析编译接口](../../common/engine/plugin/analytical.go)。

`CompileRequest` 包含 Plan、完整 SourceBindings 和无凭据的 AnalyticalInstance（EngineID、AnalyticalCapability）。按 SourceID 及列序绑定同 Engine 的完整 leaf `EngineCatalogPath`。`ColumnBinding{Column, Field}` 带逻辑列身份、原生 Path、Name、类型、可空、长度与精度，Name 取末段，不含业务身份或默认表达式。Common 核根和映射完整，Provider 核层级、真实字段、原生标识符长度和唯一性，无默认库或截断／大小写消歧。

| 边界 | PostgreSQL | MySQL |
| --- | --- | --- |
| 类型子集 | smallint／integer、bigint、boolean、text／character varying、受限 numeric、date；认证 UTF-8 数据库，拦截 numeric NaN | 有符号整数、tinyint(1) 布尔（仅 0／1／NULL）、varchar／text、受限 decimal、date；文本显式转换 utf8mb4 |
| 结构锁与来源 | ACCESS SHARE，限无继承、非分区、未启用 RLS 的普通 heap 表 | 零行 SELECT 获取 metadata lock，仅 InnoDB BASE TABLE |

decimal 的声明整数位最多 20、小数位最多 18，绑定与原生精度须一致。无精度 numeric、浮点、定长 CHAR、unsigned、binary、timestamp、数组、JSON、自定义类型不在子集。扫描节点的 EvaluationCheck 在原求值范围捕获非法日期和数据违例，后续过滤或聚合不能掩盖。

**实例与执行前核验。** `analytical_instance.go` 和 InstanceCapabilitiesResolver 共用 `query/sqlcompile/instance_probe.go`。PreparedQuery／ExecuteSQLWithConnectionPool 使用私有标记与冻结绑定。`AnalyticalSQLExecutionValidator` 在 READ COMMITTED 只读事务内按固定顺序锁表并认证实例，复核路径、列名、原生类型、可空和精度。漂移返 ErrAnalyticalPlanChanged，未绑定的新列不影响。未知来源拒绝，保留目录及权限错。锁持到结束，业务值和断言同语句快照，权限／保护另核。

**诊断。** CompilerIdentity 为登记的 ID＋版本。Check 区分不支持、校验与内部错误。诊断可带 node_id、operation、source_id、column_id，列须有所属源；无物理路径、SQL 或凭据。扫描用 unsupported_source_path／unsupported_source_column／unsupported_source_field_type，其他用 unsupported_plan_node，无法定位才用请求级诊断。

`CompiledQuery` 冻结语言、模板、输出、编译器身份与指纹。Query Provider 独占执行、内部检查与结果规范化。

- `AnalyticalResultLayout` 追加无冲突控制列。业务行标记 `data`，终止行标记 `complete`；控制行业务列 NULL。断言按 code、violation 从 1 编号，可同码；每项恰有 `ok:<index>` 或 `fail:<index>`。空结果也须完整，错形、漏项、重复或未知记录拒绝。
- `EvaluationCheck{Node, Code}` 按 node、code 唯一排序，生成 `eval_ok:<index>`／`eval_fail:<index>` 并入指纹，保留 Owner 冻结断言。同语句返回结果和检查；协议证明记录完整，断言语义须原生库认证。
- `CompiledQuery.QueryRequest` 只收声明的类型化参数和超时。Prepare 核语言、模板、目标、编译器，拒外层 Limit／Offset、Describe、Spatial 和位置参数。首期不流式。Execute 在完整校验后交付，保留 ReadSet，控制列为无业务输出路径的 derived 依赖。整数、decimal、DATE 不经浮点；超精度或非空违约失败。

RelationalCompiler 用 ResultDialect 生成结果、断言、类型化 NULL 和排序，ScanDialect 绑定来源。PG／MySQL 各持 CompilerIdentity；Common 单测核共享组件，`make test-common-postgres` 核真实结果。

DAG 依赖命名固定，共享输入只定义一次。检查按实际求值范围定位：投影／过滤核节点输入，聚合核分组前，JOIN 核左右候选。保留 CASE／COALESCE 边界，下游不可剪检查。

过滤、限行保留排序；投影须完整直映排序列，否则明确不支持。连接、聚合、合并、去重不继承顺序；无明确可继承排序的 limit 拒绝，分页排序须含稳定键。文本分组／去重用精确键，保留原文本类型，不暴露二进制中间键。

`sqlcompile.CompileExpression` 用 `plan.AnalyzeExpression` 校验形状、作用域、参数与类型。列映射限已绑关系，原生引用归引擎；参数保留占位符，常量安全编码，文本保持精确。AND／OR 保留已求值错误，条件范围由 CASE／COALESCE 确定。未实现不拼原生片段。

方言差异归组合／渲染策略／独立编译器，禁止 raw SQL 节点和中央 engine_type switch。认证覆盖路径、NULL、日期、精度、读集、血缘与一致性。

#### 契约三：发布计划包与执行

Model 保存指标身份、实现／定义修订及 dependency_hash。中立 `AnalyticalPlanPackage`（`addp.analytical_plan/v1`）含 Plan、SourceBindings、目标 engine_id、CompilerIdentity 和 package_hash。参数／输出从 Plan 投影，SQL 由精确编译器派生。

- `NewAnalyticalPlanPackage` 校验并 Check 后深拷贝、规范化，置空 package_hash，对规范 JSON 求 SHA-256 小写十六进制。版本、语义、计划、来源、目标、编译器、允许值入摘要，展示、时间戳及请求实值排除。
- `Verify` 核摘要、目标、精确编译器及当前能力，字段用副本。定义、类型、路径、关联、语义或编译漂移即拒绝。变更走新草稿、实现修订、显式服务重绑和应用修订，不自动选最新版或退旧编译。

1. Owner 核租户、权限及精确发布修订，本地加锁前读 System 实例和能力，事务内复核引用及版本。Common 执行上文 Verify，缺证拒绝。
2. Service 的类型化 ResultRequest 由 Common ApplyResultRequest 深拷贝，依次添加过滤、keyset、稳定排序、limit + 1 及投影。保留原节点、分母和断言，稳定键补入排序及隐藏输出。排序字段须非空标量，cursor 逐项匹配有效排序。支持标量比较、IN、NULL 判断及有界布尔组合，无模式匹配或空间运算。
3. 过滤与 cursor 实值经不冲突的独立参数绑定一次，不入冻结包或模板。Service 负责 cursor 加密、版本与审计，编译器仅见解码边界。不使用 offset/page 或在 Service 全量分页。
4. 编译成 QueryRequest，按[查询准备与实际读取](#queryruntimeprovider)证明完整 ReadSet／OutputLineage、核权、保护及交付。SourceBindings 与 package_hash 都不能代替读证或许可，未知的受保护聚合输出拒绝。

非法或不支持的计划为 400，发布、依赖或编译版本漂移为 409，依赖不可用为 503，保留稳定领域码。其他身份、授权及资源错误沿 API 规范。数据断言失败沿执行错误与通用断言码，拒绝部分指标结果。

#### 版本、扩展与验证边界

Plan schema、语义配置、CompilerIdentity、Model 修订及 Service 消费版本独立。变更归属见[指标能力扩展影响矩阵](#指标能力扩展影响矩阵)。声明须过共享语义和真实库门禁，第三方言夹具不进生产登记。删除旧 AnalyticalDialect、ResolveAnalyticalSQLDialect 和指标 SQL 拼接，普通用户 SQL 入口保持。

### GraphQueryProvider

图结构由 `GraphQueryProvider.ExecuteGraphQuery` 返回，表格 Cypher 及 Manager 表格兜底走[普通查询](#queryruntimeprovider)。见 [Facts](#enginecatalogfactsprovider)、[图样本](#原生目录与空间工作区核验)及[Provider 接口](../../common/engine/plugin/providers.go)。

Develop 和共享只读桥接用 `PreparedGraphQueryProvider.PrepareGraphQuery`，沿[同次计划的取证规则](#queryruntimeprovider)核 Analysis、EngineReadScope 和 ReadSet，单次 `ExecuteGraph`。已授权的可信原生操作走普通图接口。Neo4j 仅准已证 openCypher 9 本地只读子集，其余为 `local_read_unsupported`。

#### FalkorDB 业务图查询

FalkorDB 声明 graph、`server -> graph`、Catalog／Facts、Cypher QueryRuntime、GraphSample、GraphQuery 和 PreparedGraphQuery。连接、参数、精确目标同次冻结，Develop 复用 preflight/execution/GraphResultView。

Common 共用 openCypher 9 语法分析，Neo4j 独立核数据库及函数。FalkorDB 限 standalone 单端点、固定 Redis database、显式 graph key、已审查内置函数和 GRAPH.RO_QUERY；过程、UDF、外部导入、额外语句及未知语法拒绝。参数经原生 CYPHER 头保类型编码，严格校验名和值，不替换查询字段。

仅声明读取。Projection v5 消费同一 PreparedGraphQuery 的 EngineReadScope／ReadSet；同步未完成、缺证或命中未接图字段保护的纳管目标即拒绝，不按租户一刀切或按引擎类型跳过。

#### 知识图谱目标与原生操作

Graph 以 `engine_id + catalog_path` 绑定 graph leaf，保留连接目标库。`PropertyGraphProvider` 提供可信领域查询、ID／度数表达式、全文索引和原生唯一约束；Graph 负责本体与过滤。Develop 沿 PreparedGraphQuery。

每 Tenant／Engine 的同一 graph 只绑一个图谱，创建时固定 `index_management=managed|external`。领域配置和 external 复用门槛见 [Graph 索引契约](../../graph/CLAUDE.md#业务图引擎与索引管理)。Provider 的 managed 变更限当前命名空间：Neo4j 按实例前缀，FalkorDB 按共享 label 的字段并集重建，删不再使用的 label 索引；搜索仍限各定义字段。索引变更不改业务节点、关系或属性。

Neo4j managed 搜索定义若首标签和属性集合相同，应在当前 Graph 命名前缀内复用同一个物理全文索引，并分别保留完整标签条件；不能因 `CREATE FULLTEXT INDEX IF NOT EXISTS` 未报错就认定每个请求名称都已创建。不同属性集合不可合并，其他前缀索引不进入清理范围。

全文搜索只用原生索引。跨定义按节点 ID 去重、取最高分后稳定分页；超 10000 要求收窄，不伪造总数。FalkorDB 不开放 GDS、Spatial 或未证高级算法；基础算法按实际能力声明。创建、搜索、构建、浏览保留原失败。

业务图内部节点/关系排除由 PropertyGraphProvider 的原生视图声明：Neo4j Spatial 内部标签和关系仅在 Neo4j 排除，不能把这些名称变为全局保留词；FalkorDB 中的同名业务数据保持可见。Graph 的结果映射不再重复维护 Neo4j 专属名单。

#### 图目标身份与只读恢复证据

Common 只观察原生事实，Graph 保存绑定与控制事实并裁决 reconcile／reopen。代际、操作结果、运行体及在途停止分别取证。观察用可信连接及完整 EngineCatalogPath，仅返身份种类、代际、版本和依据。缺权、超认证范围或缺证均拒绝，不补历史绑定。名称、路径、schema、内容、server run ID、自建 UUID、地址或 Engine version 单独均不够。备份、克隆、迁移分别验证，首期沿现有只读资格，无新账号、控制节点或账本；System／Monitor 不跨读私表。

Neo4j Community 5.26.24 独占 T2 中，同地址用旧归档重建后 `db.info()` 的 id、name、creationDate 不变；整卷克隆也保留 `dbms.info()` 实例 ID、databaseID，却丢失归档后新增数据。因此不能据此 reopen。其他角色、版本及部署待验。FalkorDB 的 GRAPH.LIST／GRAPH.INFO／schema version 尚未证代际，未开放恢复。[固定版本反例 `8.41–8.42](../plan/ADDP任务执行管理统一收口专题.md#841-固定neo4j原生身份反例t2)

后续受控变更须在原生执行点重核目标、禁止驱动自动重发。Neo4j `ExecuteQuery` 的瞬时重试不适用，FalkorDB 用 `MaxRetries=-1`。只读观察不重放写入，缺回执或无活动查询不能判断历史结果。业务写入、异步索引／约束、Copilot 抽取分别核清；通用 unknown 恢复另行确定原子回执或围栏。

### Runtime Provider

| Provider | 调用与归属 |
| --- | --- |
| `WorkflowRuntimeProvider` | 发现算子、执行工作流、调用 direct 算子和查询状态。OperatorDescriptor 的 ParameterDescriptor／OutputPortDescriptor 只描述运行接口。直接存储类型由 Descriptor 投影给 Develop，缺声明则逐项核受控 access plan。[Workflow 能力](addp引擎能力声明规范.md#42-workflowcapability) |
| `ScriptRuntimeProvider` | 按 System Runtime Descriptor 的非敏感连接调用 `OpenSession`，返回 `ScriptSession.Endpoint` 和 mode、language。交互另需 `compute.script.interactive=true`。 |
| `InferenceRuntimeProvider` | 以唯一 active 且 `compute.inference.supported=true` 的 Descriptor 绑定内置实例，调用方自身 Tenant Service Token 访问 `addp.inference/v1`。Profile、模型与凭据归 Inference，按实例提供 chat、embedding、rerank、segmentation；分割首期限 Manager 服务身份。[推理能力](addp引擎能力声明规范.md#44-inferencecapability) · [影像分割契约](<addp AI推理接口规范.md#本机交互式影像分割>) |

健康归 System，调用方不猜 URL。推理多实例显式绑定并整体切换，不取 INFERENCE_URL 或自动择一。[运行时接口](../../common/engine/plugin/providers.go) · [AI 推理契约](<addp AI推理接口规范.md>) · [调用方与凭据](<addp AI推理接口规范.md#七调用方边界>) · [受控测试与真实厂商验证](<addp AI推理接口规范.md#九验证要求>)。

Develop 以 `execution_config.engine_id` 冻结 Notebook 上传、Kernel 发现和执行实例。Jupyter `OpenSession()` 只给服务端 endpoint，由调用模块自身 Tenant Service Token 访问。交互会话独立，一次性 `script` 仍拒绝排队。[Notebook 绑定边界](../concepts/addp引擎体系图.md#develop-notebook-引擎绑定边界) · [任务、历史与授权](tasks/模块任务契约.md#develop-执行监督与授权)

`POST /api/interactive-sessions`、`DELETE /api/interactive-sessions/{session_id}` 限模块自身 Tenant Service Access Token。InteractiveScriptSessionRequest／InteractiveScriptSession 冻结 tenant_id、Owner 任务、User、kernel、代理 base path 与期限。代理、Notebook 保存、kernel 清理和重启失效统一见[Jupyter 控制面](../../engines/jupyter/README.md#4-交互会话控制面)。排队、撤权闭环及 T4 分别取证。[逐次只读授权](addp授权上下文规范.md#53-notebook-会话授权) · [实际验证](../../engines/jupyter/README.md#验证)

---

## 四、接口组合

接口选型遵循 [Provider 共用边界](#三provider-分层)和[实例能力声明](addp引擎能力声明规范.md#一基本原则)。

| 所需操作 | 入口 |
| --- | --- |
| 表、对象、记录或图的目录与事实 | [目录模型](#enginecatalogmodelprovider)、[直属浏览](#enginecatalogprovider)、[精确详情](#enginecatalogfactsprovider) |
| 快照片段、连续读取或持久化 | [Store](#storeprovider)、[动态记录](#动态记录与原生编码)、[水位与 upsert](#有界水位与幂等写入)、[变更流与原子应用](#changestreamreaderprovider) |
| 普通、图结构及联邦查询 | [Query Runtime](#queryruntimeprovider)、[Graph Query](#graphqueryprovider)、[联邦 Runtime](#联邦查询运行时) |
| Workflow、Script 与 Inference | [Runtime Provider](#runtime-provider) |

Redis 限 server → keyspace 与键值读取，无表、记录集合或查询。Business Spark 无 Storage、Catalog 或 Table Session，查询按[联邦 Runtime](#联邦查询运行时)派发。标准 `addp.workflow/v1` Runtime 按[内置插件加载规则](#内置插件加载入口)登记。

---

## 五、上层消费规则

按调用路径查正文：[目录与扫描](#enginecatalogprovider) · [表与文件](#storeprovider) · [查询准备](#queryruntimeprovider) · [读取集合与输出血缘](#读取集合与输出血缘) · [查询连续读取](#查询读取会话) · [业务 Kafka 与 CDC](#changestreamreaderprovider) · [图查询](#graphqueryprovider) · [运行时](#runtime-provider)。

| 消费者 | 入口与职责 |
| --- | --- |
| System | 登记、连接探测与能力刷新。实时 `POST /api/v1/system/engines/:id/catalog/children` 调 ListChildren，Infra 就绪后逐实例巡检。 |
| Meta | 按 `catalog_paths`、模型及 Provider 组合扫描目录、事实和动态结构，公开查询返回已落库快照。 |
| Manager | 以 Meta 树组织探查，preview provider／composer 消费表、图、文件和对象，目录与预览独立判权。 |
| Develop | Notebook 原生 Facade 仅由 common-python 调 ListChildren／DescribeEngineCatalogFacts。图展示走 Facts／GraphQueryProvider，工作流与 Notebook 见[Runtime Provider](#runtime-provider)。 |
| Agent、Copilot、Manager | 推理经 Inference，场景归各 Owner。[调用身份与凭据](#runtime-provider) |
| Service | 普通查询消费 Query Runtime 及 Meta item/spatial 事实；图服务用 GraphQueryProvider，创建向导读 `type_info.graph.node_shapes`。 |
| Transfer | 拥有配置、planner、policy、transform、Worker、checkpoint、日志指标和写后扫描。读写选 [Store](#storeprovider) 或[查询会话](#查询读取会话)。文件经 common/engine/contentadapter → common/contentio → common/format。连续流由 Transfer 解码、ChangeApplyWriter 选原子目标 Provider；Infra Kafka 复用 reader/client，无 System Engine 登记。[变更流与位置提交](#changestreamreaderprovider) |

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
