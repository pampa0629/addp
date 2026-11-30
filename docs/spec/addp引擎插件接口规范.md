# ADDP 引擎插件接口规范

本文只规范 engine plugin 的接口边界和 provider 组合。能力声明结构见 [addp引擎能力声明规范.md](addp引擎能力声明规范.md)，存储路径语义见 [addp存储引擎路径体系规范.md](addp存储引擎路径体系规范.md)。

原生实例概况沿可选 `InstanceOverviewProvider.ReadInstanceOverview(ctx, connInfo)` 单一路径提供，由顶层 `capabilities.instance_overview` 声明。它与 `ConnectionProbeProvider` 分离，不扩大连接测试或定时健康检查的命令权限。Provider 只返回固定统计字段；System 的 `GET /api/v1/system/engines/:id/overview` 使用既有详情凭据、Tenant 与 `system.engine.read` 边界，读取已保存配置，最多执行五秒原生读取，不接受 query 或正文。响应包含 engine_id、version、queried_at 与 metrics；不返回账号凭据、原始错误、会话 SQL、账号策略、桶名列表或通用诊断对象。删除中/墓碑继续拒绝读取；能力不支持返回 422，整体源读取失败返回安全的 503，各项权限不足可在成功响应中独立说明。此入口不授予表/文件内容权限。前端显示查询范围、查询时间和累计语义；刷新开始及失败立即清除旧值，离开详情后丢弃旧请求，不自动轮询或重试。MinIO 容量仍不在正式能力中。

MinIO 容量准入结论：固定版本 `RELEASE.2025-10-15T17-29-55Z` 的 `AccountInfo` 使用[桶统计缓存](https://github.com/minio/minio/blob/9e49d5e7a648f00e26f2246f4dc28e6b07f8c84a/cmd/bucket-quota.go#L59-L87)，缺样与已扫描空桶均可返回零；前缀受限账号若有桶位置查询权限，也可能收到整个桶的统计。`DataUsageInfo` 要求原生管理权限，返回整个集群的扫描汇总，`lastUpdate` 无法证明单桶统计已覆盖最新写入。两条接口均未通过以登记账号提供实例概况容量的准入，正式能力仍为账号桶数。部署级磁盘总量和剩余空间沿 Monitor 现有采集路径读取。实测见[MinIO 容量隔离准入](testing/evidence/引擎与空间计算历史证据.md#minio-容量隔离准入)。

---

## 一、定位

Engine Plugin 是 ADDP 对外部数据系统和内部运行时的控制面入口。所有引擎实例由 System 统一登记，插件负责连接校验、连接测试、能力声明，以及目录、元数据、内容读写、查询和运行时等通用能力。

插件不承载业务模块私有逻辑：

- Meta 负责扫描任务和元数据落库。
- Manager 负责页面树、预览组合和缓存。
- Develop 负责编辑器、执行历史和交互体验。
- Inference 负责 Provider Connection、Model Deployment、Model Profile、推理凭据和统一 AI 推理数据面；System 只登记其 Runtime Engine Instance。
- Transfer 负责任务配置、planner、policy、transform、worker、checkpoint、日志、指标和写后 Meta 扫描触发；具体 engine-native 读写必须消费 `common/engine` provider，不在 Transfer 内恢复私有 Reader / Writer 插件体系。

---

## 二、基础接口

所有引擎必须实现 `EnginePlugin`：

```go
type EnginePlugin interface {
    Type() string
    DisplayName() string
    EngineOrigin() string
    DefaultPort() int
    RequiredFields() []string
    SensitiveFields() []string
    ValidateConnectionInfo(ConnectionInfo) error
    TestConnection(context.Context, ConnectionInfo) error
    Capabilities() EngineCapabilities
}
```

要求：

- `Type()` 必须稳定、小写、唯一，如 `postgresql`、`minio`、`neo4j`。
- `EngineOrigin()` 表达引擎来源，取值为 `general` 或 `extension`；它不是能力判断字段，上层功能判断必须基于 capabilities。
- `connection_info` 是所有引擎连接信息的统一事实源，保持 key-value map；字段 key 使用稳定英文机器名，不承载 i18n。
- 所有可由 System 注册的内置插件必须实现 `ConnectionSpecProvider.ConnectionSpec()`，返回 `engine.connection/v1`。字段顺序、控件类型、默认值、必填、敏感、身份、条件显示、选项和跨字段约束只能在该描述中声明一次；System API、共享前端表单、敏感字段处理和身份归一化必须消费该描述，不得维护 `engine_type` 列表或条件分支。 面向用户的连接详情只投影当前声明字段，不能返回已删除字段中的历史密文；显式编辑或连接测试覆盖配置时，先按当前描述投影原记录，再合并提交值并执行插件校验。未编辑的存量配置不批量改写，明确提交的非法字段不能被投影静默吞掉。
- 商业数据库插件若受官方驱动平台与再分发限制，可以把不含驱动的插件控制面代码编入 System，同时通过专用 build tag 只在获准平台加载官方驱动。此时无驱动进程只允许登记和展示，不得执行 `TestConnection` 或任何数据面 Provider；调用必须返回明确的执行边界错误，不能退化为 TCP 探活、CLI 代调或第三方驱动。
- `DefaultPort()`、`RequiredFields()`、`SensitiveFields()` 与 `ConnectionIdentityFields()` 是现有运行时接口方法；内置可注册插件的这些方法必须从 `ConnectionSpec()` 派生，不能重复保存常量或字段列表。`ValidateConnectionInfo()` 负责协议级及条件级校验，`TestConnection()` 负责真实只读连接验证。
- `ConnectionSpec` 中 `identity=true` 的非敏感字段决定当前连接地址去重键，不决定永久 `engine_id`。地址键以 JSON 对象的字段和值比较，不能用 JSON 文本顺序或空格判断变化；PostgreSQL JSONB 读取后的重排不构成搬迁。MongoDB 的地址键是服务端点 `host`、`port` 与认证主体 `user`、`auth_source`；`database` 只是可选的工作台初始数据库，不是身份或权限边界。其他数据库插件按自身协议声明端点字段；对象存储声明 `endpoint`；NFS 声明 `server`、`export_path`。
- `EngineTypeDescriptor.registration_group` 是必返的注册展示分组。插件可实现 `EngineRegistrationGroupProvider.RegistrationGroup() string` 声明不同于主引擎族的展示分组；未实现时由描述构造器使用 `capabilities.engine_family`。该字段只控制注册导航，不改变能力、Engine Catalog Model 或业务选择资格。Business Spark 声明 `compute`，其他现有通用存储插件使用各自主引擎族；前端只消费 `registration_group`，不得按类型特判或回退到旧分类来源。
- `GET /api/v1/system/engine-types` 返回当前编译进 System 且 `origin=general` 的描述数组，并投影 capabilities，以及插件真实声明的可选 Engine Catalog Model。该接口不返回连接值或凭据；新增国产或其他数据库后，注册入口必须由插件描述自动出现，不允许同步修改前端类型列表或表单分支。
- 有 `system.engine.update` 权限的用户确认同一实际引擎搬迁后，可在现有更新接口修改地址键字段并保留 `engine_id` 与已有引用；请求必须显式确认这一事实。System 校验连接配置、拒绝其他非删除实例占用的新地址，重置连接观测并发布更新事件。地址变化不自动证明源数据相同；要改接不同实际引擎必须新建实例并由各 owner 重绑。默认端口按插件语义归一化后比较。
- System 使用插件声明的地址键字段在 Tenant 与 `engine_type` 范围内对非删除实例强制唯一。相同地址重复注册返回现有非删除 Engine Instance；`deleted` 墓碑不占用地址。恢复墓碑须用户显式确认同一实际引擎，提交完整连接配置并检查地址冲突。名称、描述、密码、capabilities 和连接状态不参与地址键。
- `engine_id` 只由数据库 identity sequence 分配且永久不复用。删除完成后 System 保留 `deleted` 墓碑和非敏感连接字段，清除 `ConnectionSpec` 中 `sensitive=true` 的凭据；插件和上层调用方不得通过物理删除、重置 sequence 或按名称新建来改变这一语义。
- 自研且未编译进当前进程的 extension engine 使用标准 HTTP 运行时身份字段 `protocol + host + port`，不得通过任意非敏感字段猜测身份。
- `TestConnection()` 必须执行需要认证的最小只读真实操作，不能只做网络连通检查，也不得创建、更新、删除外部资源。
- `Capabilities()` 必须返回结构化 `engine.capabilities/v1` 能力模板。该方法不得连接具体实例，不做运行时探测，只表达插件和 Provider 实现的能力上限。
- Provider 存在稳定执行边界时必须通过类型化 `limits` 声明，由上层统一消费；MySQL-compatible、Oracle、Doris 与 ClickHouse `TableWritePreparer` 的 decimal 定义限制统一写入 `limits.table_write.decimal`，不得由 Transfer 等模块按 `engine_type` 维护数据库名单或重复常量。
- 需要按实例探测扩展、版本或函数可用性的插件，应额外实现 `InstanceCapabilitiesResolver`，由 System 在保存或刷新具体引擎记录时调用并生成落库能力声明。
- `InstanceCapabilitiesResolver` 只用于创建或变更连接、显式连接测试以及 System 就绪后的逐实例后台协调。模块启动和 readiness 不得调用实例能力解析；解析失败只影响当前 Engine Instance 或当前请求，不得终止 System、业务 Backend 或 Worker。

```go
type InstanceCapabilitiesResolver interface {
    ResolveCapabilities(context.Context, ConnectionInfo, EngineCapabilities) (EngineCapabilities, error)
}
```

`EngineOrigin()` 取值：

| 值 | 含义 |
| --- | --- |
| `general` | 用户熟悉的通用现成技术或主流引擎，如 PostgreSQL、MySQL、MinIO、Neo4j。 |
| `extension` | 按 ADDP 扩展规范实现的引擎或运行时，如 GeoPython Workflow、Math Workflow。 |

### 连接探测与实例版本

插件可实现 `ConnectionProbeProvider.ProbeConnection(context.Context, ConnectionInfo) (ConnectionProbeResult, error)`，在同一次真实只读连接验证中返回 `ServerVersion`。统一入口优先消费该接口；未提供实例版本的插件继续执行基础 `TestConnection`，不推断或伪造版本。实现该可选接口的插件，其 `TestConnection` 必须复用 `ProbeConnection`，不得维护第二条探测路径。

`ServerVersion` 是数据库或运行时原生返回的产品版本字符串，不是驱动版本、协议兼容版本、能力 schema 版本或平台聚合根修订号。瀚高使用 `SELECT version()` 的厂商产品版本，不使用其兼容 PostgreSQL 内核的 `server_version`。

System 把成功探测的非空结果保存为 Engine Instance 的只读 `server_version` 和 `server_version_checked_at`。二者由同一次连接观测、同一地址键条件原子更新，不改变 `version` 或 `updated_at`。连接失败、插件未提供版本或临时连接配置测试不覆盖最后一次成功事实；详情同时展示版本和探测时间，不能把最新失败检测时间当成版本探测时间。创建、编辑、恢复请求不接受这两个事实字段，能力声明和连接配置不承载它们。

Business Spark 的连接事实统一为 `host`、必填 `port`（表单默认7077）和必填 `web_ui_url`。前两者标识 Standalone Master 计算端点，Web UI 地址只用于原生集群状态检测，不参与实例永久身份。旧 `database`、`username`、`password`、`master_port` 与 Thrift 查询不再接受。连接检测同时要求配置的 RPC 端点可达、原生 `/json/` 返回合法公布 Master URI、`status=ALIVE`，且在线 Worker 数与明细一致且非零；不提交探针应用、不把检测当作真实计算成功。公布地址是服务端原生事实，Docker/NAT 下可以不同于显式登记的宿主端点，不自动改写连接、不从返回值推算端口或替换派发地址。首版仅支持未启用 RPC 认证的 Standalone 开发集群；Web UI 不接收账号、嵌入凭据或跳转，不跳过 TLS 校验。

### 内置插件加载入口

每个引擎插件仍在自己的包内通过 `init()` 注册，聚合包只负责按 `EngineOrigin()` 口径统一触发 blank import：

| 聚合包 | 覆盖范围 | 典型使用方 |
|---|---|---|
| `common/engine/plugins/builtin/general` | `EngineOrigin() == "general"` 的通用引擎 | Meta、Manager、Develop 等只需要通用数据引擎的进程 |
| `common/engine/plugins/builtin/extension` | `EngineOrigin() == "extension"` 的扩展运行时 | 需要工作流、Notebook、脚本运行时的进程 |
| `common/engine/plugins/builtin/all` | general + extension 全量内置插件 | 集成测试、诊断工具、需要完整注册表的进程 |

上层模块不应散落 blank import 具体引擎插件包。新增内置引擎插件时，应按插件自己的 `EngineOrigin()` 加入对应聚合包；功能开关和路由判断仍必须基于 `Capabilities()`，不能基于聚合包或 origin 推断能力。

实现 `addp.workflow/v1` 的 Workflow Runtime 不按 `engine_type` 建立重复内置插件。它们通过 System Engine Instance 注册 capabilities 和 Runtime endpoint，Common Engine 使用唯一的 `HTTPWorkflowRuntimeProvider` 适配协议。`common/engine/plugins/builtin/extension` 只加载确实具有非通用控制面或 Provider 语义的内置 Runtime Plugin，不作为工作流运行时类型白名单。

领域专用 Provider 可以保留，例如 SuperMap SDX+ for PostgreSQL table session Provider。此类 Provider 负责 ADDP 数据类型与领域协议之间的映射，但必须消费绑定 Runtime Engine Instance 的通用 `WorkflowRuntimeProvider`，不得再按固定 `engine_type` 获取一个编译期 Workflow Plugin。跨模块调用必须先按具体 Engine Instance 的 `extensions.spatial_workspaces[].bound_runtime_engine_id` 解析 Provider，再消费其 `EngineCatalogModelProvider`、`EngineCatalogFactsProvider` 和 table session 能力；不得按 `engine_type=postgresql` 直接进入 PostGIS SQL 路径。SuperMap SDX+ for PostgreSQL 的私有 geometry 只能在绑定 Runtime 内转换为 EWKB，`common/spatial`、Manager 和 Transfer 不解析其数据库 Blob。

### DSNProvider

数据库类 driver / 连接池确实需要 DSN 时，实现可选 `DSNProvider`：

```go
type DSNProvider interface {
    EnginePlugin
    BuildDSN(connInfo ConnectionInfo) (string, error)
}
```

规则：

- SQL、MongoDB、Neo4j 等需要底层 driver DSN 的插件可以实现 `DSNProvider`。
- MinIO、S3、NFS、Workflow、Script 不需要实现 `DSNProvider`。
- System 不依赖 `DSNProvider` 管理引擎连接。
- `BuildDSN()` 返回值不得持久化到 System，不得作为跨模块能力判断依据。
- 非数据库引擎不得返回 JSON 字符串冒充 connection string。

### 共享 SQL 连接池生命周期

PostgreSQL、MySQL 的 Engine Instance 通过驱动声明的连接表单保存 `pool_max_open_conns`、`pool_max_idle_conns`、`pool_max_idle_seconds`、`pool_max_lifetime_seconds`。四项是 `connection_info` 内的非敏感、非身份字段，整数范围依次为 1–1000、0–1000、0–86400、0–86400，空闲连接数不得超过最大打开连接数。缺省值依次为 10、5、0、3600。空闲数为 0 表示不保留空闲连接，两项时间为 0 时分别关闭对应时间限制。共享池在每个服务进程内按 Engine Instance 应用这些值。Develop 有界 SQL 与 Manager 有界预览纳入首批验收，独占流式导出、持续扫描会话与批量写入事务分别管理自己的连接生命周期。

接入已登记引擎的共享调用从可信 Engine Instance 传入 `version`。版本保护适用于所有共享池插件，与是否声明可配置池参数无关；未声明池参数的插件继续使用调用方提供的 `PoolConfig`，不因此增加连接表单字段。配置刷新复用 System 既有版本和引擎变更通知。同一进程观察到新版本后拒绝用旧版本创建或更换池，已有同配置的无版本借用只可复用相同的池。版本前进且有效配置相同则复用，配置变化按下述规则关闭和重建。已从旧池借出物理连接的操作按原事务完成，参数用于后续获取的池。连接池字段不参加引擎地址身份、数据项指纹和 DSN 构造。

通用有界 SQL 批读取从已经解析的 `EngineCatalogPath.EngineID` 和实际 Provider 类型传递查询的引擎身份，并保留调用上下文中绑定的配置版本，使已登记引擎复用对应共享池。未绑定 Engine Instance 的独立调用继续由执行层负责临时池的创建和关闭；这一规则不改变查询授权、SQL 事务方式或独占流式会话的生命周期。

已登记引擎的共享只读事务查询在借出连接前将 deadline 标记为获取连接超时，借出后标记为 SQL 执行超时；该分类依实际执行阶段，不依赖表单是否声明池参数或是否通过协议 Provider 委托执行。单表目录事实 SQL、内容 SELECT 或结果读取失败时，若请求 context 已结束，错误链同时保留 context 原因与原生驱动错误，不依赖驱动将取消错误包装为 context deadline。该归一化不作用于查询前授权和保护拒绝。源端会话预算仍由实际 Provider 的独立接口声明，不按方言推断。StarRocks 的单语句执行路线和独占会话保持原有契约。

MySQL 的有 deadline 共享只读连接在借出后读取原 max_execution_time，并按当前请求剩余毫秒设置不宽于原非零值的会话预算。事务内核验及 Catalog Facts 使用借出时预算，正式内容 SELECT 前刷新到当时剩余时间。它限定源端 SELECT 的单语句时间，不承诺整个多语句请求在源端同一时刻结束。客户端 context 继续约束整次请求。该机制由 MySQL Provider 声明，SQL Runtime、Catalog Facts 和有界表读取复用同一连接生命周期，其他插件不由 SQL 方言推断采用。

用户 SQL 的 MAX_EXECUTION_TIME 优化器提示不得放大有效预算，不能证明安全的预算相关 SET_VAR 提示拒绝执行；普通字符串和普通注释不作为提示。原生 3024 沿既有 sql_execution_timeout 诊断返回。事务和结果流结束后才恢复原会话值，恢复使用独立有界清理 context。恢复失败将该物理连接标为不可复用，并将错误返回调用方，不让污染的连接回池。无 deadline 的独占流式会话沿既有生命周期，本轮不增配置字段或源账号权限。

真实连接池回归纳入既有 Common PostgreSQL 和 MySQL T2 门禁。单独验证可使用 `make test-common-postgres COMMON_POSTGRES_TEST_ARGS='--test shared-sql-pool'` 和 `make test-common-mysql-data-protection COMMON_MYSQL_TEST_ARGS='--local-disposable --test shared-sql-pool'`，覆盖池饱和、配置切换、旧连接完成与释放、迟到版本拒绝。前者同时执行 HighGo 协议路径的两阶段超时与只读恢复；明确配置 `ADDP_TEST_HIGHGO_*` 后追加 `--highgo-native`，只对已启动的 HighGo V4.5／SM3／TLS 实例执行同组只读测试，不运行 PostgreSQL 或写入分组，不创建表或变更权限。

`common/engine/plugin` 唯一管理按 Engine Instance 复用的 GORM 连接池。仅当引擎 ID、类型、完整连接配置及 `PoolConfig` 都一致时复用；连接配置包含账号、密码与 TLS 参数，变化后不得回退到旧池。比较使用不对外暴露的确定性摘要，不保存或输出 DSN／凭据副本；调用方不得并发修改传入配置。`ConnMaxLifetime` 只由 `database/sql` 管理物理连接寿命，不作为整个池的空闲淘汰时间。

同一引擎的创建、更换和关闭串行执行，其他引擎可独立创建。创建失败不缓存失败结果，下次调用可以重试；更换失败不能返回旧配置的连接。`ClosePool` 真正关闭底层 `sql.DB` 并移除缓存，向调用方返回关闭错误；`CloseAllPools` 关闭边界之前已开始创建的池也须收回，不允许其在关闭完成后重新发布。关闭允许在途数据库操作按 `database/sql` 规则结束；已取得的旧池句柄不转移到新配置。关闭完成后的新请求可以重新创建池，保持现有调用接口与非永久停机语义。统计读取与最近访问时间更新必须并发安全。 配置比较发生在当前进程每次取池时；调用方须提供当前配置，此机制不代替 System 配置刷新或跨进程失效传播。

---

## 三、Provider 分层

本节中的 Catalog 一律指 **Engine Catalog / 引擎目录**。跨模块公共类型使用 `EngineCatalog*` 前缀；不带限定词的 `Catalog` 和 `CatalogEntry` 保留给企业资源目录。既有 `/engines/:id/catalog/...` 路由、`storage.catalog*` capability JSON 和 `catalog.path/v1` 版本值由 Engine 上下文唯一限定，第一阶段保留。

### EngineCatalogModelProvider

声明引擎目录层级和术语，不访问真实数据。

```go
type EngineCatalogModelProvider interface {
    EnginePlugin
    EngineCatalogModel() EngineCatalogModelSpec
}
```

`EngineCatalogLevelSpec.I18nKey` 是 UI 展示引擎原生术语的事实源。上层模块可以统一按 catalog model 消费目录与路径，但用户界面不应显示内部抽象名，而应使用该 key 翻译成 `Schema`、`数据库`、`Bucket`、`目录` 等原生术语。

示例层级：

| 引擎 | Engine Catalog Model |
| --- | --- |
| PostgreSQL | `server(root) -> schema -> table/view` |
| Oracle | `server(root) -> schema -> table/view/materialized_view` |
| MySQL / Doris / ClickHouse | `server(root) -> database -> table/view` |
| MongoDB | `server(root) -> database -> collection` |
| Neo4j | `server(root) -> database -> graph` |
| MinIO / S3 | `service(root) -> bucket -> prefix -> object` |
| NFS | `root -> directory -> file` |
| Kafka | `service(root) -> topic` |

`EngineCatalogModelSpec.RootTerm` 表达结构 root，`Levels` 只描述 root 下的业务层级，不包含 root。所有 catalog path 必须以显性 root segment 开始；`EngineCatalogPath.StringPath()` 与 ResourceLocator 业务路径会跳过该 root segment。

### EngineCatalogProvider

连接真实引擎，列出真实 catalog entry。

```go
type EngineCatalogProvider interface {
    EnginePlugin
    ListChildren(ctx context.Context, connInfo ConnectionInfo, parent EngineCatalogPath, opts ListOptions) ([]EngineCatalogEntry, error)
    ResolvePath(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath) (*EngineCatalogEntry, error)
}
```

公共调用方必须优先使用该统一入口，不再调用 `ListSchemas`、`ListTables`、`ListBuckets`、`ListCollections` 等旧上层接口。已确定 leaf 路径的处理见[精确叶子解析](#精确叶子解析)。

`ListChildren` 不接受 empty path 作为业务枚举入口。实时浏览需要展示根层时，由上层通过 `EngineCatalogRootEntry(model, engineID, engineName)` 返回结构 root；枚举第一层业务节点时必须调用 `ListChildren(rootPath)`。provider 收到 empty path 应视为调用错误。

`ListChildren` 只能返回当前连接身份按引擎原生权限可访问的 catalog entry，并必须在计算 branch 的 leaf 摘要前过滤系统命名空间和无权访问的命名空间。关系型引擎至少要求当前身份具有 schema `USAGE` 或等价的原生访问权限。协议兼容引擎的厂商系统命名空间由具体插件通过协议实现的参数化身份声明，上层模块不得按 `engine_type` 维护过滤分支或名单。

`EngineCatalogEntry.Role` 只允许 `branch` / `leaf`，表达 catalog 结构角色；`EngineCatalogEntry.Term` 表达引擎原生术语，例如 `schema`、`table`、`bucket`、`prefix`、`object`、`file`、`collection`、`graph`。Engine 层不得用 `item` 表达 ADDP data item，也不得用 `is_item` / `is_container` 这类布尔字段作为主路径。

#### 列表摘要与详情边界

`EngineCatalogEntry` 是实时列表和路径解析用的轻量 catalog 条目，`Entry` 表达“目录条目 / 列表项”，不是“入口”。它回答“当前位置下面有什么、结构上怎么走”，不回答完整详情。

稳定列表摘要必须使用显式字段：表格型 leaf 摘要进入 `Table *datatype.TableInfo`，branch 下直接 leaf 数量摘要进入 `LeafCount`，文件 / 对象列表事实进入 `Storage *EngineCatalogStorageFacts` 和 `UpdatedAt`。

`EngineCatalogEntry.Table` 只能承载 `Name`、`Kind`、`Comment`、`EstimatedRowCount`、`SizeBytes`、`UpdatedAt`、`Native` 等列表级表摘要；只有来源能保证低成本值就是精确值时才可填充 `RowCount`，不得用估算值填充。列表摘要不应填充 `Fields` / `PrimaryKey`。

`EngineCatalogEntry.Storage` 只能承载 `Path`、`ContentType`、`ETag`、`SizeBytes` 等列表级存储摘要，不应填充 `Name` / `Extension` 等详情或派生事实。

字段、主键、索引、graph schema、采样、完整 storage facts 等详情事实必须通过 [EngineCatalogFactsProvider](#enginecatalogfactsprovider) 返回。`EngineCatalogEntry` 不保留 `Attributes` 或 `Stats` 兜底口袋；Meta item attributes 和展示统计是扫描落库后的上层语义，不应回流为 engine listing 字段。

#### 精确叶子解析

表格型 Provider 的 `ResolvePath` 对明确的 table leaf 路径必须按命名空间和目标名称精确查询，只返回该目标的轻量摘要，不读取字段，也不得通过 `ListChildren`／`ListTables` 枚举父级后寻找目标。`DescribeEngineCatalogFacts` 使用相同的精确目标查找，再按选项读取该目标的详情；目标不存在或源账号不可见时返回 `not_found`，查询失败直接返回错误，禁止退回父级枚举。公共表格适配器的 `GetTable` 回调是必需能力，关系型插件必须实现带目标名称谓词的原生查询，并保留系统目录隐藏与源账号权限过滤。显式 branch 列表仍由 `ListTables` 承担。

MongoDB 精确 `collection` 叶子的 `ResolvePath` 使用带名称谓词的原生 `listCollections` 并确认原生类型为普通集合；返回轻量摘要和原路径，不读取文档样本、字段、索引或统计，不回退到父目录枚举。不存在、不可见或非普通集合不能成为独立读取 Grant 的目标；视图和时序集合不在当前独立授权范围。详情与采样仍由原有事实读取协议承担。

### EngineCatalogFactsProvider

描述 catalog entry 或 leaf 的字段、统计、索引、约束、分区、空间信息和原生属性。

```go
type EngineCatalogFactsProvider interface {
    EnginePlugin
    DescribeEngineCatalogFacts(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts EngineCatalogFactsOptions) (*EngineCatalogFacts, error)
}
```

动态 schema 数据库可额外实现 `DynamicSchemaSamplingProvider`，用于采样推断字段结构。该 provider 表达的是字段结构推断能力，不表示 catalog leaf 的 data type 是 `document`，也不承担 Manager 数据剖析。图数据库的整体结构事实必须通过 `EngineCatalogFactsProvider` 返回到 `EngineCatalogFacts.Graph`，不再另设 graph facts provider。

`EngineCatalogFacts` 是 Engine 侧 Engine Catalog entry 的统一事实详情结果。它回答“这个条目自身有哪些 Engine 直接知道的事实”，不同于 `EngineCatalogEntry` 的实时列表结构。

对于 table 型 leaf，必须优先填充 `Table *datatype.TableInfo`，字段、主键、行数、大小、更新时间、表类型、注释和表级 native 事实都随 `TableInfo` 传递；索引、命名约束和分区布局分别通过 `Indexes []IndexFacts`、`Constraints []ConstraintFacts`、`Partitioning *TablePartitioningFacts` 表达，不得塞入 `TableInfo.Native`。

对于 graph 型 leaf，必须优先填充 `Graph *datatype.GraphInfo`，节点结构、关系结构、连接模式、属性结构、节点数和关系数都随 `GraphInfo` 传递。

对于 file / object leaf，必须优先填充 `Storage *EngineCatalogStorageFacts` 表达名称、路径、大小、MIME、etag、扩展名等存储事实。

`EngineCatalogFacts` 不保留 `Stats` 兜底口袋；公共消费方需要 table 字段、graph facts 或完整 storage facts时，应使用 `EngineCatalogFactsTableInfo()` / `EngineCatalogFactsGraphInfo()` 或直接消费 `EngineCatalogFacts.Storage`；构造列表 entry 时应使用 `EngineCatalogEntryTableInfo()` / `EngineCatalogEntryStorageInfo()` 这类摘要 helper。

关系型详细事实使用受控公共结构：`IndexFacts` 只表达索引名、有序字段、唯一性和索引类型；`ConstraintFacts` 的 `constraint_type` 只允许 `primary_key`、`unique`、`foreign_key`，外键使用 `referenced_namespace`、`referenced_table`、`referenced_fields` 表达引用目标；`TablePartitioningFacts` 表达主分区/子分区策略、键字段和分区数，不保存供应商私有分区表达式。`TableInfo.PrimaryKey` 和 `FieldInfo.PrimaryKey` 是主键字段的通用投影，必须与 `primary_key` 约束事实一致。

`EngineCatalogFactsOptions.IncludeIndexes`、`IncludeConstraints`、`IncludePartitioning` 分别控制这三类详细事实读取。列表、路径解析和 basic scan 不得主动读取；deep scan 或明确的 item 详情刷新按能力声明显式请求。Provider 不得因为请求某类事实而执行 DDL、统计刷新或数据全表扫描。Meta 对这些选项的深度分派与图数据限制统一见[扫描消费规则](addp元数据扫描机制规范.md#facts-读取选项与扫描深度)。

PostgreSQL 与已认证的 HighGo V4.5 通过同一 PG catalog 回调读取关系事实。`ProtocolIdentity.CatalogFacts` 绑定拥有者插件的事实能力声明，未绑定的协议复用者不启用新增关系回调。索引字段只包含有序键列，不含 INCLUDE 列；表达式索引、部分索引和无效索引不进入当前可移植结构。主键、唯一约束和外键保留原生键列顺序，外键按位置对应引用列；命名主键事实与表级主键投影保持一致。分区事实只描述字段分区键与直属分区数；表达式分区键不补推字段，同层子分区定义不一致时不输出统一子分区策略。

`EngineCatalogFacts.Table.Fields` 必须满足统一字段类型契约：`FieldInfo.Type` 是已经映射完成的 ADDP 标准字段类型，`FieldInfo.NativeType` 是来源引擎的原生类型。Provider 必须显式选择自身的类型映射规则，不得把 `integer`、`numeric`、`String` 等原生类型交给公共 canonical parser 猜测，也不得依赖遍历全局 mapper 的无来源推断。无法映射时返回显式 `type=unknown`；`type` 为空是 Provider 契约错误。公共 normalizer 只负责规范化和校验，不得从 `native_type` 补推 `type`。

Decimal 字段使用 `FieldInfo.Precision` 表达总有效位数，使用 `FieldInfo.Scale` 表达小数位数；已声明的原生精度必须由 Provider 无损写入这两个字段。`Precision=0` 表示来源未声明有限精度，不得解释为某个默认精度。当目标引擎只支持有界 decimal 时，调用方必须提供显式 `Precision/Scale`；目标 Provider 必须按自身上限严格校验并按该字段事实生成目标原生类型，不得选择固定默认 decimal、截断小数或改写为浮点数。已有目标 decimal 列只有在原生 precision/scale 与请求字段完全一致时才兼容。

PostgreSQL 表写入准备对未声明精度的 decimal 使用无约束 `NUMERIC`，此时 `Scale` 必须为 0；显式字段使用 `NUMERIC(Precision,Scale)`，沿用 ADDP 的可移植 decimal 定义范围：`1 <= Precision <= 1000`、`0 <= Scale <= Precision`。字段定义必须在创建 schema 或表之前完成校验；新建表、补字段及 Upsert 共用同一实现。有约束和无约束目标列不能互相视为兼容，精度冲突不得自动改列或忽略。

`FieldInfo` 当前未单独表达时间类型的小数秒精度。目标 Provider 不得因此退化为原生零位小数秒并静默截断；在目标类型允许时必须选择该引擎可稳定支持的无损精度。MySQL table write、upsert 和 partitioned change apply 统一使用 `TIME(6)`、`DATETIME(6)`，已有低精度目标列不得被误判为兼容。

`EngineCatalogFacts` 不承载 `DocumentInfo`、`MediaInfo` 或 `ContainerInfo`。文档、图片、音视频、压缩包、Excel、SQLite / GeoPackage 等 encoded content 的标题、语言、页数、宽高、时长、编码、颜色空间、内部 child 列表、默认入口等信息，必须由 Meta / Manager / Transfer 等编排层先通过 StoreProvider 构造内容读取抽象，再交给 `common/format` 的 `DocumentInfoProvider`、`MediaInfoProvider`、`ContainerInfoProvider` 或对应 content reader 提取。Engine 只提供 catalog / storage 事实和内容访问能力，不读取内容后裁决 format 语义。

Kafka topic 使用 `EngineCatalogFacts.Topic *TopicFacts` 表达实时 topic 事实。第一版 `TopicFacts` 只允许 `PartitionCount`、`ReplicationFactor` 和按 partition 的 leader / replica / ISR / earliest offset / latest offset 诊断；不得读取消息样本推断 schema，也不得把 partition 投影为 catalog child。Topic facts 默认只用于实时诊断，在 Meta attributes 正式定义持久化结构前不得塞入 `Native` 或其他兜底 map。

`EngineCatalogFacts` 不定义 `FileInfo`。file、object、directory、bucket、prefix、root 等只表达 catalog / storage 形态，不是 data type 主事实；引擎插件不得返回 `DataTypeFile`、`FileInfo` 或 `type_info.file`。路径、名称、大小、MIME、etag、hash、修改时间等存储事实应放在 `EngineCatalogEntry` / `EngineCatalogFacts.Storage` / `EngineCatalogFacts.UpdatedAt` 标准字段中；内容语义无法识别时使用 `datatype.Unknown`。

对 tabular 引擎，`EngineCatalogProvider.ListChildren()` 和 `EngineCatalogFactsProvider.DescribeEngineCatalogFacts()` 必须围绕同一份 `datatype.TableInfo` 事实表达。表级通用事实进入 `Name`、`Kind`、`Comment`、`RowCount`、`EstimatedRowCount`、`SizeBytes`、`UpdatedAt`、`Fields` 等标准字段；`RowCount` 只表示精确值，`EstimatedRowCount` 只表示估算值，0 是有效精确值。来源原生但仍属表级的事实进入 `TableInfo.Native`，列表接口通过 `EngineCatalogEntry.Table.Native` 透出，详情接口通过 `EngineCatalogFacts.Table.Native` 透出。`EngineCatalogFacts` 不保留 `Attributes` 兜底口袋。不得在列表接口保留一套事实、详情接口丢失另一套事实。

Tabular provider 默认不执行高成本真实 row count。只有调用方显式传入 `EngineCatalogFactsOptions.IncludeStatistics=true` 或走专用计数入口时，才允许调用 `RowCount` callback；该 callback 必须返回精确值。列表和路径解析阶段只能使用元数据来源中已有的统计估算，并写入 `EstimatedRowCount`。PostgreSQL、MySQL/Doris、ClickHouse 这类能从 catalog / system table 获得统计估算的引擎不得把该值写入 `RowCount`。未知值保持为空，不得用 `0` 表示未知。

SQL catalog facts provider 的实现边界：

- Common Engine 的 provider 是对上层模块的稳定能力契约；SQL catalog facts helper 只是 provider 内部实现复用工具，不作为新的对外抽象层。
- `common/query` 中的 SQL 方言能力负责标识符引用、表名限定、分页、count/sample SQL 等；不得混入 catalog facts 探测逻辑。
- Engine Catalog facts helper 只在多个引擎共享同一类事实来源时抽取，例如 MySQL/Doris 共享 `information_schema`；PostgreSQL、ClickHouse 等差异较大的实现应保留在插件内，不做大一统 `SQLCatalogFactsDialect`。
- GORM 只作为连接池、driver 和 raw SQL 执行工具，不承担 ADDP 的 catalog path、catalog facts、系统库过滤、row count 策略等平台元数据语义。

SQL catalog facts provider 差异矩阵：

| 引擎 | namespace 术语 | catalog facts 来源 | 表类型映射 | 字段信息来源 | row count 策略 | 系统 namespace / leaf 过滤 | 当前复用边界 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| PostgreSQL | schema | `pg_namespace` + `information_schema.tables/columns` + `pg_class` + `pg_stat_user_tables` | `BASE TABLE` -> `table`，`VIEW` -> `view`，其他 `table_type` 转小写下划线 | `information_schema.columns`，主键来自约束表，注释来自 `col_description` | 列表使用 `pg_class.reltuples` 写入 `estimated_row_count`；显式统计执行 `COUNT(*)` 写入 `row_count`，不主动 `ANALYZE` | schema 枚举统一从 `pg_namespace` 读取并只保留当前身份具有 `USAGE` 的 schema；不能依赖部分协议引擎仅返回所属角色的 `information_schema.schemata`；过滤 `pg_catalog`、`information_schema`、`pg_toast`、`pg_temp_*`、`pg_toast_*`；当实例检测到 SuperMap `sdx_postgis` 或 `sdx_postgresql` 时过滤 `sm*` 系统 leaf | 暂留插件内；PostgreSQL 原生 catalog 语义较强，不与 MySQL/Doris 合并 |
| GaussDB（Kernel 507.0.T1 只读首版） | schema | 独立 `gaussdb` driver；共享 `pg_namespace` + 当前身份 USAGE 过滤及 `information_schema.tables/columns` 可见性 | `BASE TABLE` -> `table`，`VIEW` -> `view` | 共享普通字段映射；主键沿 `pg_constraint.conkey` 原生下标顺序，使用 SELECT 列中的 `generate_subscripts`，不依赖该内核未支持的 WITH ORDINALITY／相关 FROM SRF | 列表保留估算行数；显式统计执行 `COUNT(*)` | PostgreSQL 系统过滤加本插件对已准入内核内置 schema 的显式名单，不按供应商前缀隐藏业务 schema | 只转发已验证的非空间只读 Providers；不继承 PostgreSQL 能力，也不输出索引、完整约束或分区 enrichment；原生 A 模式空字符串存 NULL 的语义保持不变 |
| openGauss | schema | 复用已认证的 PostgreSQL wire protocol catalog 查询 | 与 PostgreSQL 兼容路径一致 | 普通表字段、主键、约束与索引 | 列表使用估算行数；显式统计执行 `COUNT(*)` | 只保留当前身份具有 `USAGE` 的 schema；在 PostgreSQL 系统 schema 之外，由 openGauss 插件向协议实现声明原生系统 schema：`blockchain`、`cstore`、`db4ai`、`dbe_perf`、`dbe_pldeveloper`、`dbe_sql_util`、`dbe_pldebugger`、`snapshot`、`sqladvisor`、`pkg_service`、`coverage` | 以独立 `engine_type=opengauss` 声明已认证的 catalog、facts、查询、有界水位读取和非空间普通表写入；只复用显式转发的 PostgreSQL 协议实现，不继承 PostGIS、CDC 或分区 change apply |
| KingbaseES（PG 模式） | schema | 复用已认证的 PostgreSQL wire protocol catalog 查询 | 与 PostgreSQL 兼容路径一致 | 普通表字段、主键、约束与索引 | 列表使用估算行数；显式统计执行 `COUNT(*)` | 只保留当前身份具有 `USAGE` 的 schema；在 PostgreSQL 系统 schema 之外过滤 `anon`、`dbms_job`、`dbms_scheduler`、`kdb_schedule`、`perf`、`pg_bitmapindex`、`src_restrict`、`sys_catalog`、`sys_hm`、`sysaudit`、`sysmac`、`xlog_record_read`，并过滤 `public` 下的 KingbaseES 内置统计 leaf `sys_stat_statements`、`sys_stat_statements_all`；过滤同时作用于枚举、leaf count 与直接路径解析 | 以独立 `engine_type=kingbase` 声明 V9R1C10 PG 模式已认证的 catalog、facts、查询、有界水位读取和非空间普通表写入；upsert 使用实测通过的 `ON CONFLICT(keys)`，不使用 openGauss `MERGE`，不继承 PostGIS、CDC、PostgreSQL 扩展或分区 change apply |
| Oracle | schema | `ALL_USERS`、`ALL_TAB_COLUMNS`、`ALL_OBJECTS`、`ALL_SECONDARY_OBJECTS`、`ALL_TAB_COLS`、`ALL_CONSTRAINTS`、`ALL_CONS_COLUMNS`、`ALL_INDEXES`、`ALL_IND_COLUMNS`、`ALL_PART_TABLES`、`ALL_PART_KEY_COLUMNS`、`ALL_SUBPART_KEY_COLUMNS`、`ALL_TAB_COMMENTS`、`ALL_COL_COMMENTS`、`ALL_TABLES`、`ALL_SDO_GEOM_METADATA`、`MDSYS.CS_SRS` | `TABLE` -> `table`、`VIEW` -> `view`、`MATERIALIZED VIEW` -> `materialized_view` | `ALL_TAB_COLS` 且只读取 `HIDDEN_COLUMN = 'NO'`，主键/唯一约束/外键来自约束视图，索引来自索引视图，分区策略与键来自分区视图，注释来自 comment 视图；`MDSYS.SDO_GEOMETRY` 映射为 geometry，空间元数据、SRID/CRS 与空间索引写入 `SpatialInfo` | 列表使用 `ALL_TABLES.NUM_ROWS` 写入 `estimated_row_count`；显式统计执行 `COUNT(*)`，不主动收集统计信息；空间 extent 不为获取元数据而执行全表扫描 | 按下文的数据字典列事实过滤 Oracle-maintained 与已知内置系统 schema，再计算 leaf count，并按 `ALL_SECONDARY_OBJECTS` 过滤 Domain Index 自动创建的内部辅助对象；Transfer-owned Oracle Spatial mirror 以精确 ownership comment 标记并同时从 schema leaf count 和表列表过滤，不依赖对象名称模式。普通业务连接保留当前用户自己的 schema，其他 schema 只有在当前连接实际可见且至少包含一个受支持 leaf 时才暴露，因此默认空的 `PDBADMIN`、空管理 schema 和无对象授权的用户不会进入 Catalog；不枚举 synonym 和 ArcGIS SDE 内部对象 | 暂留 Oracle 插件内；Oracle data dictionary、分页、NUMBER、LOB 和空间对象不得并入 PostgreSQL/MySQL helper。Transfer Oracle CDC 通过独立 `cdc_user/cdc_password/cdc_database_name` 和 LogMiner capture Provider 接入，不改变 Oracle 插件 Catalog/Store 边界；ArcGIS SDE 仍为后续独立 Provider |

System 对通用引擎的手动与周期连接检测使用同一只读调用路径和 10 秒预算；不允许周期检测另设更短预算，使同一连接在手动成功后因预算差异被判为离线。Provider 必须传递 Context，使握手和查询在取消或到期时释放本次连接；真实失败仍更新离线状态，执行授权仍核验当前引擎可用性。工作流 Runtime 的专用契约探测不受此普通连接探测路径替代。

HighGo V4.5 使用独立 `highgo` 插件和 SM3 驱动，通过 `ProtocolIdentity.DriverName` 复用 PostgreSQL 协议 Provider。该身份统一作用于连接检测、连接池和所有 SQL 会话；不得在认证失败后切换驱动。开放非空间目录、普通字段 Facts 和只读会话；写入通过非空间 TableWritePrepare、BatchWrite、COPY TableWriteSession 及可见普通表的 ResourceDeleteProvider 暴露，写入准备、编码与事务内覆盖复用 PostgreSQL Provider，空间定义在连接前拒绝，事务提交标记保留 `highgo.table_write_session` 身份；任意写 SQL 仍在连接前拒绝。普通表删除先读取精确叶子 Facts，仅接受 `kind=table` 且原生 `relkind=r`，并复用非空间检查，目录隐藏或不存在的叶子不执行 DROP，其他错误不吞掉；DROP 不使用 CASCADE、不删除 schema。Facts 开放索引、命名约束与字段分区布局，沿共享 PG catalog 读取；空间补充仍不执行，空间请求不阻止普通字段返回。连接默认值与源码来源见《数据引擎扩展指南》。

`supermap/sdx_postgresql` 的目录结构仍由 PostgreSQL Provider 枚举，但 `sdx` 业务表的详细 `EngineCatalogFacts` 必须由实例绑定的兼容 Workflow Runtime 通过 SDK 返回。私有 `SmGeometry bytea` 不得作为普通 bytes 字段进入 Meta；领域 Table Session Provider 对外统一返回虚拟 `SmGeometry` geometry 字段、EWKB 行编码、精确记录数和 SDK 空间事实。Meta 必须按实例 capability 中唯一的 `bound_runtime_engine_id` 解析 Runtime Descriptor，并校验所需 direct 算子后注入该 Provider；同一 PostgreSQL Engine 中的普通 PostgreSQL / PostGIS 表必须继续由 PostgreSQL Provider 处理，不能因为 Engine Instance 启用了 SDX+ for PostgreSQL 就整库切换到 Runtime Provider。`supermap/sdx_postgis` 的数据读写可以复用 PostgreSQL/PostGIS Provider，SuperMap 专用的注册、索引、bounds 和刷新操作由 Workspace Controller 负责。

Oracle 11g 的目录扫描与较新实例共用一个 Provider 和查询构造入口。每次列出模式前，只读查询 `ALL_TAB_COLUMNS` 中 owner 为 `SYS`、table_name 为 `ALL_USERS` 的 `ORACLE_MAINTAINED` 列事实；该列从 [Oracle 12.1.0.2](https://docs.oracle.com/database/121/REFRN/GUID-DDD25C8F-7EC9-46BC-ABEA-529C64FA09E2.htm) 才提供，不能无条件引用。字典明确存在该列时增加 `ORACLE_MAINTAINED = 'N'` 条件；不存在时仅使用插件维护的精确系统模式排除集合。两种情况都在聚合前排除已知系统模式，保留当前业务账号的空模式，以及原生权限可见且包含受支持对象的其他业务模式。11g 排除集合覆盖 Oracle 官方列出的管理与内部账号，包括 Enterprise Manager、Warehouse Builder、Expression Filter 和内置 APEX 账号；不按业务模式名称前缀猜测，不排除 `HR`、`SCOTT` 等示例业务模式。字典探测失败必须返回错误，不捕获 `ORA-00904` 后重发另一条查询，不根据客户端连接名称猜测版本。本项支持范围为普通目录与基础／深度技术元数据扫描，不据此扩大查询分页、写入或 CDC 的版本支持声明。

Oracle 插件的 `InstanceCapabilitiesResolver` 只读探测 ArcGIS SDE workspace 的正式核心注册表组合，并将事实写入 `extensions.spatial_workspaces`；它不枚举 SDE 内部对象、不读取 delta/state 数据，也不把该 workspace 注入普通 Oracle Catalog、Store 或 Oracle CDC Provider。后续 `ArcGIS SDE logical change source` 必须实现独立 Provider。

`SDELogicalChangeSourceProvider` 是由 `arcgis/sde` workspace fact 选择的 workspace-scoped 领域 adapter，不嵌入 `EnginePlugin`，也不要求底层 Oracle Engine 实现或声明 `storage.store.change_stream_read`。首个实现只允许 traditional versioning；branch versioning 必须明确返回 unsupported，不能读取 traditional adds/deletes delta table 冒充支持。Provider 通过 repository registry 发现 registration ID、版本模型、版本名、稳定非空 keys、字段和 geometry 字段，不得硬编码 `OBJECTID`、`SHAPE` 或业务 schema。

`OpenSDELogicalChangeSource()` 首次固定使用 `bootstrap_mode=initial`，必须在同一 Provider generation 内提供无空洞的初始业务行快照和后续已提交逻辑变化；resume 使用 `arcgis_sde_logical_position/v1`，其中 `values` 完全由 Provider 解释，调用方不得把 state ID、lineage 或 delta 表物理行号当成通用 offset。geodatabase compress 导致位置不再可恢复时必须返回 `ErrSDELogicalPositionExpired`，上层必须终止当前 generation，不得跳到当前 state。Provider 输出归一化 `upsert|delete`，delete 只携带稳定 key；行内 geometry 固定为 EWKB，SRID、geometry type 和 dimension 必须与 generation descriptor 冻结事实一致。

SDE Provider 不直接成为 Transfer continuous consumer。Transfer capture adapter 必须把 Provider 输出连同原生位置写入现有 generation-owned Infra Kafka topic；现有 `ChangeStreamReaderProvider`、Kafka offset、目标原子 apply ledger、runtime lease/fencing、retention 检查和 continuous worker 继续作为唯一传输主路径。SDE 原生位置属于 capture generation/provider checkpoint，不写入 `transfer.sync_states` 冒充 Kafka position。

具体 Engine Instance 的 workspace 选择统一通过 `common/engine/instanceprovider.SpatialWorkspace`；只有 `detected|enabled` 可进入领域 Provider 解析。`not_detected|permission_denied|unavailable` 必须保持不可选。`ArcGISSDEWorkspace` 只返回 readiness fact，不得把普通 Oracle Plugin 当作 SDE adapter，也不得因 adapter 尚未注册而回退到 Oracle redo CDC。
| MySQL | database | `information_schema.schemata/tables/columns/statistics/st_spatial_reference_systems` | `BASE TABLE` -> `table`，`VIEW` -> `view`，其他 `table_type` 转小写下划线 | `information_schema.columns`，主键来自 `column_key`，注释来自 `column_comment`；geometry 类型、SRID、nullable、CRS 和空间索引由 MySQL 插件自身补充为 `SpatialInfo` | 列表将 `information_schema.tables.table_rows` 写入 `estimated_row_count`；显式统计执行 `COUNT(*)` 写入 `row_count`；空间 extent 不通过全表聚合推断 | `information_schema`、`mysql`、`performance_schema`、`sys` | 普通表事实与 Doris 共享 `MySQLCompatibleCatalogFactsDialect`；MySQL 空间事实和行值编码保留在 MySQL 插件内；可启用表级 `Native.engine` |
| OceanBase（MySQL 模式） | database | `information_schema.schemata/tables/columns/statistics` | 同 MySQL 兼容逻辑 | `information_schema.columns`，主键来自 `column_key`，注释来自 `column_comment` | 列表将 `information_schema.tables.table_rows` 写入 `estimated_row_count`；显式统计执行 `COUNT(*)` 写入 `row_count` | `information_schema`、`mysql`、`oceanbase` | 与 MySQL/Doris 共享 `MySQLCompatibleCatalogFactsDialect`，与 MySQL 共享 MySQL 方言的 `QueryReadSet` / `QueryOutputLineage` 证明逻辑；MySQL 与 OceanBase 共享 MySQL-compatible `BoundedWatermarkReadProvider` 核心，OceanBase 仅开放非空间 InnoDB 基表；两者的非空间普通表还共享 `TableWritePreparer` / `TableWriteSessionProvider` / `ResourceDeleteProvider` / `TableUpsertProvider` 核心，OceanBase 开放安全建表、可空列增量演进、事务性分批 insert、精确目标表删除和按显式非空稳定键执行的事务性幂等 upsert；`engine_type` 仍固定为 `oceanbase`，不开放 Oracle 模式、空间或 CDC |
| TiDB | database | `information_schema.schemata/tables/columns/statistics` | 同 MySQL 兼容逻辑；表引擎元数据按官方兼容约定报告为 InnoDB | `information_schema.columns`，主键来自 `column_key`，注释来自 `column_comment` | 列表将 `information_schema.tables.table_rows` 写入 `estimated_row_count`；显式统计执行 `COUNT(*)` 写入 `row_count` | `INFORMATION_SCHEMA`、`INSPECTION_SCHEMA`、`METRICS_SCHEMA`、`PERFORMANCE_SCHEMA`、`mysql`、`sys` | 与 MySQL/OceanBase/Doris 共享 `MySQLCompatibleCatalogFactsDialect`，与 MySQL/OceanBase 共享 MySQL 方言的 `QueryReadSet` / `QueryOutputLineage`、非空间 `BoundedWatermarkReadProvider` 和普通表写入核心；共享 upsert 必须由插件显式声明冲突值引用语法，TiDB 8.5 固定使用官方支持的 `VALUES(column)`，不得套用 MySQL 8 的 insert row alias；`engine_type` 固定为 `tidb`，bounded watermark 只接受真实 TiDB T2 认证的 InnoDB 兼容基表，并在 TiDB Snapshot Isolation 事务中冻结上界；不声明 MySQL replication、TiCDC、分区变化应用或空间能力 |
| Doris | database | MySQL 兼容 `information_schema.schemata/tables/columns` | 同 MySQL 兼容逻辑 | 同 MySQL 兼容逻辑，注释能力按引擎实际返回 | 列表将 `information_schema.tables.table_rows` 写入 `estimated_row_count`；显式统计执行 `COUNT(*)` 写入 `row_count` | MySQL 系统库 + `__internal_schema` | 与 MySQL 共享 `MySQLCompatibleCatalogFactsDialect`；非空间表写入由 Doris Provider 独立实现建库建表、可空列演进、批次会话和删除，Decimal 必须显式声明并精确匹配 precision/scale；`Native.engine` 待确认 `information_schema.tables.engine` 稳定性后再启用 |
| ClickHouse | database | `system.databases`、`system.tables`、`system.columns` | `MaterializedView` -> `materialized_view`，`View`/其他包含 `View` 的 engine -> `view`，其他 -> `table` | `system.columns`，nullable 从类型字符串推断，`DEFAULT` / `MATERIALIZED` / `ALIAS` 映射到通用默认值和生成列字段，当前不表达主键 | 列表将 `system.tables.total_rows` 写入 `estimated_row_count`；显式统计执行 `COUNT(*)` 写入 `row_count` | `system`、`information_schema`、`INFORMATION_SCHEMA` | ClickHouse `system.*` 与非空间表写入语义独立；Provider 实现建库建表、可空列演进、批次会话和删除，Decimal 必须显式声明并精确匹配 precision/scale |

对 graph 引擎，`EngineCatalogProvider` 暴露 graph catalog leaf，label、relationship type 和 endpoint pattern 作为 `datatype.GraphInfo` 中的 schema / shape facts，而不是作为 graph data type 的主 catalog leaf 本体。Neo4j label / relationship 只作为 Manager 展示投影或查询筛选条件，不作为公共 catalog leaf。graph 公共事实应围绕 `GraphInfo.NodeShapes`、`GraphInfo.RelationshipShapes` 和 `GraphRelationshipPatternInfo` 表达，不得继续把 `from_labels[]` / `to_labels[]` 两个集合作为 relationship endpoint 主事实。

`EngineCatalogFactsProvider` / `GraphSampleProvider` 返回的是面向 ADDP 用户的业务图视图。Neo4j 插件、扩展或索引产生的内部节点和内部关系不得进入 graph schema、计数、样本、路径和上层算法投影；例如 Neo4j Spatial 的 `SpatialLayer` 节点以及 `RTREE_METADATA`、`RTREE_REFERENCE`、`RTREE_ROOT` 关系应由 provider 或 Graph 模块服务层过滤，不能要求 `common/datatype.GraphInfo` 携带具体引擎内部规则。

```go
type GraphSampleProvider interface {
    EnginePlugin
    SampleGraph(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts GraphSampleOptions) (*GraphData, error)
}
```

`GraphSampleOptions.Filter` 使用强类型过滤条件，不得在 provider 边界继续透传松散 map：

```go
const (
    GraphSampleKindNodeShape         = "node_shape"
    GraphSampleKindRelationshipShape = "relationship_shape"
)

type GraphSampleFilter struct {
    Kind             string
    Labels           []string
    RelationshipType string
    FromLabels       []string
    ToLabels         []string
}
```

`Labels`、`FromLabels`、`ToLabels` 是采样执行时使用的完整 label set。它们只属于 sample provider 的过滤参数，不是 `GraphInfo` 的独立 relationship endpoint 主事实；持久化结构事实仍必须使用 `GraphRelationshipPatternInfo` 表达 from/to 配对模式。

`GraphData` 是 graph sample / graph query 返回的运行时图形数据，由节点和关系组成。它不属于 `common/datatype`，也不得写入 `type_info.graph`。

### StoreProvider

键值数据集通过 `KeyValueReadableProvider.ListKeyValues(ctx, connInfo, path, opts)` 返回键摘要、数据库编号、next_cursor 和 complete；通过同一 Provider 的 `ReadKeyValue` 读取 `opts.Key` 指定的内容令牌，返回实时 KeyValueFacts、显式 UTF-8/Base64 字节值和有界原生条目。path 必须是 keyspace 数据集路径，Key/Cursor 属于内容选择，不形成目录层级。浏览每次执行一次 SCAN，MaxEntries 是 COUNT 提示，不能截断响应后丢弃多返回的键；允许空批次及重复键，无稳定页码、排序或快照保证。单批最多 1000 键、响应最多 1 MiB，原生解码前仍执行预算检查，超限明确失败。单键 truncated 表示样本不完整，不是导出游标。EngineCatalogFacts.keyspace 表达连接指定数据库的原生事实；原生值类型与 TTL 不落 Meta。Manager 唯一预览 API 使用 key_cursor 或 key_name 参数，二者互斥，page 必须为 1；内容请求仍绑定已扫描数据集及其保护门禁。

键浏览可通过 `KeyValueReadOptions.Prefix`（Manager query `key_prefix`）指定 UTF-8 字面前缀，最多 64 KiB；不裁剪空格，不将 `*`、`?`、方括号或反斜杠解释为用户通配符。Redis 插件转义这些字符后使用原生 SCAN MATCH，空前缀浏览全部可见键，ACL 与响应预算继续生效。`key_prefix` 可与 `key_cursor` 同用，与非空 `key_name` 互斥；前缀只筛选内容，不进入目录路径、数据集身份或持久元数据。切换或清空前缀必须从初始游标开始，后续批次保持同一前缀；空批次是否结束仍由 complete 决定。

键摘要同时包含原生值样本，复用 `KeyValuePreview` 的 `facts/value/entries/truncated` 契约，直接展示“值”列；不在前端逐键请求内容。Redis 列表中的 string 最多读取 256 字节，集合最多取 3 个原生条目，详情仍使用既有单键读取预算。字段、元素、score、stream ID 与有序重复字段对保留原生含义，UTF-8/Base64 编码保持显式；截断样本标明不完整。列表和详情复用同一原生读取实现、ACL 与 RESP 解码前预算，整个批次继续受 1 MiB 响应预算约束，超限明确失败，不静默丢弃键。读取过程中消失的键不返回，类型变化或命令权限不足明确失败；值样本不落 Meta。

表达 item 内容访问能力。Engine Catalog 回答“有什么”，Facts 回答“Engine 直接知道什么”，Store 回答“如何读写内容”。

```go
type StoreProvider interface {
    EnginePlugin
    StoreSemantics() StoreSemantics
}
```

常用扩展：

- `ContentReadableProvider.OpenContent()`：读取对象或文件内容。
- `ContentWritableProvider.CreateContent()`：写对象或文件内容。
  返回的 writer 可实现 `ContentWriteCommitter`，在同一次真实创建、写入和提交后给出中性 `ContentWriteEvidence`（精确 target、created/replaced、字节数及 committed）；证据只在成功 Close 后有效，不包含账号、Grant 或权限结论。NFS 首期提供该能力：新建使用原子 GUARDED 创建，并发撞名失败；已有目标保留原覆盖策略且标为 replaced，不能因删后重建变成 created。源读取/写入句柄只留在 Provider 内，不持久为授权身份。
- `NewFilePublicationProvider`：完整单文件的新建发布。`PrepareNewFile` 在同文件系统的受控私有目录写完并核对长度及 SHA-256，返回须由执行 owner 在发布前持久化的私有准备回执；`PublishNewFile` 仅向绑定的精确叶子无覆盖发布；`ResolveNewFile` 只核清原操作，绝不重新发布；`CleanupNewFile` 仅清理回执证明归属的暂存项，未知状态拒绝清理。结果区分 `not_published`、`published`、`unknown`，清理待办单独表达。只有已证明发布才附带 `created` 的 `ContentWriteEvidence`。准备回执中的原生句柄只作私有 I/O 恢复证据，不作目录、Grant 或权限身份。
  NFS 由连接配置 `publication_staging_path` 指定预先存在的相对私有目录（不参与引擎地址身份，无默认值）；必须为当前连接服务 UID 所有、权限 0700，且与目标父目录同一文件系统。目录及后代不进入普通 Catalog、Facts、内容读取、写入及删除。未配置、只读导出、跨文件系统、链接或无法核对私有目录均拒绝，不自动创建目录、不回退到直接流写最终文件。最终命名发布使用 NFSv3 LINK，不使用会覆盖的 RENAME。此能力只承诺完整文件的命名发布，不推导服务端断电持久性。
  Provider 不作 IAM 裁决。Develop 持久化原 execution/attempt、批准、目标及 operation 归属，并在 LINK 前取得 System 的原子核验放行；已放行的在途发布允许完成，撤权或取消阻止后续放行。未知结果只能核清原操作，不能重发业务写入。现有 vmware RPC Client 在明确 GARBAGE_ARGS 回复后至多重发一次同 XID／同载荷；传输和接收失败不重发。不得把一次 Provider LINK 调用宣传为严格一次线缆请求，也不为该能力引入第二套传输。
  `PublishNewFile` 显式消费 owner 在原子领取该次派发前的持久状态：只有 `not_published` 能领取，owner 必须先保存派发意图再进入 Provider；已可能派发的 `unknown` 输入直接拒绝新 LINK。原始派发收到明确 EEXIST 是确定拒绝，可只清自己的暂存，不是成功；原操作已未知时，事后目标缺失或身份不同不能推断历史未发布。
  准备阶段错误也不保证没有副作用。GUARDED CREATE 回复未知、创建后身份确认失败或清理失败，返回 `NewFilePreparationError` 并明确 `CleanupPending`；另行返回的私有准备数据尽可能保留原 request、暂存目录和已取得的原始句柄。owner 在调用 Prepare 前即须持久化原 operation；遇此错误记录“准备未知／待核清”，不签发发布成功、初始 Grant 或已清理结论，不按文件名猜所有权。未确认身份或未完整提交的准备回执不能进入 Publish。证据不足的残留保持报告，由可信核清或受控运维处理；独占测试夹具整体销毁不等于业务操作清理已确认。
- `RangeReadableProvider.OpenRange()`：按 byte range 读取对象或文件内容。
- `RangeWritableProvider.WriteRange()`：按 byte range / offset 写入内容。
- `BatchReadableProvider.ReadBatch()`：执行一次有界的固定 schema 批量读取；大表连续扫描优先使用 `TableReadSessionProvider`，动态 schema collection 使用 `RecordReadSessionProvider`，图数据使用 `GraphSampleProvider` / `GraphQueryProvider`。
- `TableReadSessionProvider.OpenTableReadSession()`：打开表读取会话，连续读取批次；适合 PostgreSQL cursor、JDBC cursor、Parquet row group reader 等避免 offset 翻页退化的实现。
- 实际读取来源证据使用既有读取会话的可选 `ReadSessionEvidence.ReadSet(ctx)`，值类型复用 `QueryReadSet`。它证明同一会话实际绑定的完整读取集合，而不是任务声明或另一次预查；不会成为第二条读取路线。Provider 在同一读取事务和实际游标约束下证明来源，处理解析至执行之间的 DDL 变化，返回深拷贝；证明不可用须返回 `ErrQueryReadSetUnresolved`，不得用目标表补齐。会话关闭后可保留这份不可变执行事实，但不能作为当前访问许可。PostgreSQL 实现仅覆盖可证明的、显式 schema 限定的普通基表及透明查询；视图、RLS、继承／分区、用户类型、函数、可见用户运算符、未证明的索引／访问方法及表达式不宣称来源完整。证据不可用不改变既有读取行为，但不能触发成果自动授权。
  NFS 的 `OpenContent` 在首次 I/O 前冻结规范 typed file target，仅在同一实际文件成功打开后，将来源集合绑定到原读取句柄；不按名称复查或另开读取器，`ReadSet` 每次返回深拷贝，关闭后仍保留。无法证明规范身份时返回 unresolved，内部字符串读取与 range 不附带此来源证明。该集合只证明会话来源闭包，不能由打开、Seek、ReadAt、EOF 或提前关闭推导消费成功、全文件摘要、当前许可或成果初始 Grant。确定性测试沿 `make test-common-nfs-unit`，同一实际读取器的原生证明沿既有 `make test-common-nfs-publication`。
- `RecordReadSessionProvider.OpenRecordReadSession()`：打开动态 schema 记录游标，连续返回原生 record map；适合 MongoDB cursor。collection 不得实现或复用表语义的 `TableReadSessionProvider`。
- `EncodedRecordReadSessionProvider.OpenEncodedRecordReadSession()`：按 Provider 声明的类型保真交换格式连续返回已编码 record 批次；适合 MongoDB Canonical Extended JSON Lines 原始记录导出。它不等于对象内容 `stream_read`，也不得被用于表格化转换。
- `SpatialFeatureReadProvider.ReadSpatialFeature()`：按一个精确 identity field 读取单个空间要素，统一返回 geometry EWKB、centroid EWKB、SRID 和空间事实。Manager 的要素定位与高亮只消费该 Provider，不得在 Handler 中拼接 PostGIS、MySQL 等原生空间 SQL；Provider 必须校验 geometry field 和 identity field 后再引用标识符。
- `BatchWritableProvider.WriteBatch()`：批量写入表或集合数据；图写入应由图模块或专用 graph provider 明确建模。
- `TableWriteSessionProvider.OpenTableWriteSession()`：打开表写入会话，连续写入批次；适合 PostgreSQL COPY、JDBC bulk load 等避免每批重复建立写入会话的实现。PostgreSQL 协议写会话的 `Replace=true` 在同一事务中先 DELETE 目标行再 COPY；Close 成功时提交替换，Abort、准备／编码／COPY 失败时回滚该会话中的删除与写入，空输入提交后为空表；提交失败不产生成功标记，不自动重试。COPY 收尾、语句关闭或事务提交发生错误时，会话须保留该错误；重复 `Close` 返回同一失败结果，保留底层错误链，不能因会话已关闭返回成功。该会话不删除表结构，保留 OID、索引与约束；Transfer 在会话外已完成的 DROP／Prepare 不属于此事务，不因此承诺整个 replace 原子回滚。
- `TableWritePreparer.PrepareTableWrite()`：执行表级写入前准备动作，例如 ensure database / schema、create table、校验目标表结构和安全 schema evolution。已存在且当前连接可使用的目标命名空间必须直接复用，仅在缺失且当前连接具备创建权限时创建；不得因重复执行命名空间创建语句而要求已有目标写入方额外持有数据库级 CREATE 权限。该能力不写入数据行，也不承载 Transfer 的 replace / append policy。
- `TableTargetPreparer.PrepareTableTarget()`：可选的表目标准备执行接口，消费同一字段定义及显式 `RecreateExisting` 操作，返回 `created / recreated / reused` 准备事实；零值或错误均不构成新建证明。Owner 决定是否重建，Provider 独占实际目标观察、删除与准备，不得在调用本接口前再独立删除。首期只有 PostgreSQL 实现：目录观察为不存在时跳过删除，使用严格 CREATE 原子竞争名称，撞名报错；已有目标按显式操作重建或复用。此事实不是数据提交、首次业务 DataItem 或 Grant 的证明，不新增物理授权身份；缺少该接口的引擎不生成准备事实，不能从旧 Prepare 成功补造。PG 的重建仍沿原有 DROP／Prepare 边界，不承诺全流程原子回滚。
- PG 新成果补证遵循[授权上下文规范 5.5.8](addp授权上下文规范.md#558-任务产出数据与初始使用权)：资格依据是同一次真实新建与写入成功提交，不要求原物理表持续存活到 System 签发，不跨库持锁或引入两阶段提交。准备状态与普通写会话提交标记本身不证明两阶段之间未被替换，补证须约束实际执行，不能从执行后目录补造；原生对象标识不进入 Grant，不改变逻辑 DataItem 的授权身份或原 replace／append 行为。
- `TableTargetPreparation.CreationWitness` 是 Provider 私有、仅限原执行内交接的标记，不序列化到普通输出或作为授权凭据；写会话通过 `TableWriteSessionOptions.TargetPreparation` 消费同一准备结果。PG 的严格 CREATE 在原建表提交前观察集群、启动、database／namespace／relation 与创建事务的有界标记，写会话在同一实际事务中取得表级 DDL 冲突锁并核对，写入结束、提交前再次核对精确路径与创建事实。首期要求任务期间不进行 schema 改名、迁移等结构运维，不增加父 schema 锁；最后检查与提交之间不承诺抵御任意外部 DDL 的原子性。只有准备为 `created`、两次核对一致且写入事务已成功提交时，`CreatedTableCommitEvidenceProvider.CreatedTableCommitted()` 才返回 true；未知、缺权、已观察到的目录变动、重启、标记不符、Abort 或提交错误均不能产生成功证据。不单独使用 OID／32位 xmin 作长期身份，不自动增加连接账号权限；可选观察失败通过 savepoint 隔离，不改变已有任务写入成败策略。Transfer 只传递 Provider 事实，不能从行数、准备状态或普通 CommitMarker 推导 true；执行成功后在有效租约下将该布尔事实与 ReadSet 一并冻结，机器回执只投影该事实，不持久化原生标记，也不因此签发 Grant。
- `TableWriteDefinitionChecker.CheckTableWriteDefinition()`：可选的纯定义检查接口，输入目标字段、空间声明、可选源字段／配置常量及可选既有目标结构快照；不接收连接、Context 或业务行，不访问引擎。Provider 唯一负责物理类型及兼容规则，返回逐字段 `supported / unsupported / unknown`、稳定代码和物理类型。源表示不明、采样结构及缺少原生类型不能构造通过证据。PostgreSQL 协议复用的 openGauss 与 KingbaseES 显式转发同一非空间定义检查，保留各自已有限制；不得因复用协议而把 geometry 或空间声明报告为支持。Owner 在删除／准备目标之前消费确定性 `unsupported`；真实 Prepare 复用同一检查，逐值编码及实时结构检查仍保留。无该接口只能报告未检查，不建立 Owner 引擎名单或类型映射。快照检查不证明当前数据库结构、DDL／写入权限、实例扩展或实际行值可执行，也不形成授权凭证。

纯定义检查只能编码可审查的配置常量。PostgreSQL 协议与 MySQL-compatible 核心复用同一有界纯值检查；在调用 JSON 编码或参数转换前，递归排除自定义 `json.Marshaler`、`encoding.TextMarshaler`、`driver.Valuer`、指针和不透明对象，包含嵌套容器及 map key。超过深度／节点预算或循环引用保留 `unknown`，不调用用户方法，也不跳过其他字段、源类型和既有目标约束检查。正常写入仍沿用原有值编码，不把预检的纯值边界施加到实际行。

MySQL 非空间表写入核心为 TiDB 和 OceanBase 提供同一 `TableWriteDefinitionChecker` 实现：复用真实建表的物理映射、decimal 上限及既有列兼容规则，并检查已知 JSON 常量。原生 `array` 没有受认证的写入编码，不得因默认 TEXT 映射而报告支持，也不得自动改成 JSON；在连接、DDL 和 Owner 删除目标之前拒绝。源 JSON 文档、字符串和数组的表示证据不足时保留 `unknown`；已有目标快照缺少原生类型或时间小数秒精度时同样保留 `unknown`。该核心不新增权限或接口契约。

MySQL 插件自身提供同一纯定义检查：非空间字段复用 MySQL-compatible 核心，空间字段复用自身物理映射、EWKB 编码和列兼容规则，混合表的数组／decimal／JSON 常量不得绕过检查。空间声明必须绑定真实 geometry 字段，维度和空间索引的已知约束在连接前检查；Prepare、session 与 upsert 复用同一检查。已有空间列按原生子类型比较，不把 POINT／POLYGON 因统一标准类型为 geometry 就判为兼容；目标结构快照没有独立列 SRID 事实，涉及 SRID 的兼容性保留 `unknown`，不得借目标声明补造事实。此扩展不改变已有 API、权限、共享 DTO 或 capabilities；实时 SRID／实例 SRS 可用性和逐值合法性仍在运行期核验。

Doris 提供同一 `TableWriteDefinitionChecker`，复用实际写入的物理映射、decimal 上限、列演进与 DUPLICATE KEY 规则；Prepare、session、batch 在连接或 DDL 前拒绝确定不支持的定义，Transfer 在 replace 删除前消费同一报告。当前 `json` 仍编码为 STRING，bytes 保留 UNHEX 绑定；原生 `array` 没有受认证的编码，明确拒绝，不自动变更为 JSON。按 Doris 2.1 的约束，FLOAT／DOUBLE 只作值列，不得选择为 DUPLICATE KEY；完整建表定义沿字段顺序选择首个可用 key，缺少 key 候选时拒绝；已有表的 INSERT 投影只复用字段约束，不要求投影再次包含 key。常量审查复用共享有界纯值检查，不调用自定义编码或 Valuer；源表示或既有原生类型／decimal 精度事实不足时保留 `unknown`。此扩展不新增接口、权限或 capability，也不证明实时结构、逐值转换或 replace 回滚。T1 由 Common／Transfer 模块门禁发现，真实定义、JSON 与 bytes 回归沿用 `make test-common-doris-decimal` 及已有 Release/T2 Job。

ClickHouse 提供同一纯定义检查接口，复用实际 String／Nullable(String)、decimal 与列演进规则。原生 `array` 和空间定义在连接、建库建表及 Transfer replace 删除前明确拒绝，不自动转换为 JSON；声明为 `json` 的容器继续由共享编码写入 String，bytes 保留原始二进制字符串。生成列沿用现有不参与写入与建表投影的语义；其余字段名称按 ClickHouse 大小写敏感规则检查重复，空投影拒绝。常量仅通过共享有界纯值检查后复用真实参数编码，不调用自定义编码或 Valuer；源表示、未知目标类型或既有原生类型／decimal 事实不足时保留 `unknown`。MergeTree 使用 `ORDER BY tuple()`，不套用 Doris 的 key 候选约束。T1 由 Common／Transfer 模块门禁发现，真实定义及 JSON／bytes 回归沿用 `make test-common-clickhouse-decimal` 和已有 Release/T2 Job；不新增接口、权限或 capability，也不证明实时执行或 replace 回滚。

ClickHouse 的二进制列以源库实时列定义为准。Provider 只识别 `system.columns.comment` 中单独一行的保留声明 `addp:type=bytes`，且原生类型必须为 `String` 或 `Nullable(String)`。Provider 去除机器声明行后保留业务注释，输出 `FieldInfo.Type=bytes`，原生类型不变。新建和新增列由 Provider 根据目标字段类型生成声明，写入准备和已有目标定义校验拒绝声明与目标类型不一致的既有列，不自动重标已有字段。已有外部列须由源库负责人核实后补声明并重扫。普通注释、列名、样本、Meta 快照及其他字符串别名均不提供二进制类型证明。

表页与连续读取绑定同一个真实目录表，核对实际结果的列身份与原生类型后，使用同一解码规则交付原始 `[]byte`，保留空字节与 SQL NULL 的区别。表页由 Provider 生成固定投影与单表来源，参数化条件和页位置不改变该绑定。自由 SQL 的别名、表达式及视图结果不得借源表列声明推断类型。声明和类型变更遵循既有实时结构校验及保护投影失配规则，类型声明不产生读取授权。

达梦的表格路径沿用原生目录中的 schema／table／column 名称，SQL 对标识符加双引号并保留大小写。表存在性、字段和约束查询绑定同一原表名，禁止自动转大写或以大小写折叠匹配其他对象；写入 schema 必须精确匹配当前认证 schema。只读目录使用原生 `ALL_*` 视图，按 owner、表和字段的精确大小写读取源账号可见事实，隐藏原生系统目录。唯一键字段按实际带引号名称比较。明确 table leaf 的 ResolvePath 只执行带表名谓词的单表摘要查询，不读取字段或枚举父目录，DescribeEngineCatalogFacts 再按需读取该目标的详情。字段定义仍保留已有的大小写折叠重复拒绝限制，不因此承诺同表大小写不同字段的支持。`make test-common-dameng` 的已有官方驱动入口覆盖大写／小写／混合大小写及含引号的合成表，验证再次准备、追加、目录事实、有界读取与按精确名称删除；固定官方介质已复现大小写同名对象并存时原生 MERGE 的列解析错误及服务端 signal 11 崩溃。Provider 在 PrepareTableUpsert 的 DDL 前及实际 UpsertBatch 的事务／MERGE 前，使用认证 schema 的只读目录查询检查大小写折叠后同名的其他 table／view；有冲突即以 `merge_target_name_conflict` 拒绝，不执行 MERGE、不改变 writer 或拼接业务值。无冲突目标继续使用同一参数化 MERGE，普通建表、INSERT 和精确读取不因此拒绝大小写同名表。纯定义 Checker 不接收连接和同级对象事实，不能证明该运行期约束；此检查也不锁定外部 DDL，不承诺消除并发改名／建表竞态。官方驱动门禁只验证冲突被提前拒绝及无冲突 MERGE，不再次执行已触发厂商崩溃的冲突 MERGE。

达梦提供同一纯定义检查接口，并由真实 Prepare 复用；CLOB／BLOB 不支持主键索引，因此 json／bytes 声明主键时拒绝；原生 `array`、空间定义、无效 decimal 和无效字段名在连接／DDL 前拒绝，Transfer 可在 replace 删除前消费同一报告。JSON 只证明既有 CLOB、bytes 只证明既有 BLOB；已知不兼容列或无法安装约束的列新增在任何 ALTER 前拒绝，原生类型、decimal 精度或字符串长度／时间精度事实不足时保留 `unknown`，不凭逻辑类型猜测物理兼容。常量经共享有界纯值检查后复用真实编码，不执行自定义回调；声明为 bytes 的 nil 字节切片按 SQL NULL 校验非空约束，空字节仍为非 NULL；主键即使标注 nullable 也按非空校验。字段保留已有不区分大小写的重复拒绝规则，既有列匹配则依据实际 SQL 的带引号名称，不以大小写折叠证明同一列。T1 由 Common／Transfer 模块门禁发现，真实回归沿用 owner 受控的 `make test-common-dameng`（官方 Linux ARM64 驱动与合成表），不新增接口、权限或 capability；Prepare DDL 与 replace 的数据事务边界保持原契约。

Oracle 提供同一纯 `TableWriteDefinitionChecker`，复用真实原生 JSON／BLOB、decimal、字段及空间定义规则；不支持的原生 array／time、无效声明和不可安装的已知约束在连接／DDL 前拒绝，Transfer 在 replace 删除前消费同一报告。配置常量先经过共享有界纯值审查，禁止执行自定义编码或 Valuer；源表示和既有物理事实不足时保留 `unknown`，不把字符串或原生数组自动解释为 JSON。列演进先检查全部既有列及待新增列，再执行 ALTER，避免后续确定性不兼容造成前序列已新增；这不保证 Oracle DDL 回滚、实时结构不变、并发 DDL 或后续权限／空间索引操作成功。T1 由 Common／Transfer 标准模块入口发现，真实回归接入已有 `make test-common-oracle-decimal` 和 Hosted Oracle T2 Job，不新增接口、权限、capability 或写入路线。DeleteResource 同时负责删除目标表及当前用户下同名的 Spatial 字段登记；表已不存在时仍清理残留登记，重复删除在两者均不存在时成功。删除前先读取原生列类型、MDSYS 域索引和登记入口的对象／同义词事实；仅当目录证明 USER_SDO_GEOM_METADATA 入口不存在且目标无对象列或相关索引时，才无需访问 Spatial 视图。登记入口存在时，无论表是否存在或是否仅有标量列，都先按精确表名检查登记，查询失败即停止；未知对象类型不得假定为非空间。存在表先 DROP，再按原表名绑定清理已确认的全部字段登记，不清理其他表。只读检查不证明后续 DELETE／DROP 权限，也不锁定并发 DDL；Oracle DDL 仍可能隐式提交，不承诺删除与元数据清理原子回滚或完整 replace 成功。非空间及元数据错误的回归接入同一 Oracle T2；ORACLE_SPATIAL=1 使用固定摘要的完整 Oracle 镜像验证原生 SDO_GEOMETRY、空间索引、删表残留登记、重复删除和清理范围，不以模拟元数据夹具冒充原生 Spatial 认证。

Transfer 的正式只读配置检查入口为 `POST /api/v1/transfer/task-config-checks`，首期只检查新建任务完整请求中的 bounded + snapshot、native table、replace/append 定义，不检查 upsert。入口要求当前 Tenant User 的 `transfer.task.create`、`meta.catalog.read`、`system.engine.read` 交集；委托使用精确 transfer audience 与唯一 `transfer.task.config.check` Scope，并再次检查同一三项当前 Tenant Permission，不扩大 Runtime Service 权限。只读取 System 已登记引擎事实和 Meta 已落库结构快照，不调用实时 Catalog Facts、采样、源查询、Prepare、任务保存或执行。报告版本固定为 `addp.transfer_task_config_check/v1`，绑定完整提交请求的规范 JSON SHA-256、Tenant、Principal 和本次完整结构事实摘要；结构摘要包含字段顺序、原生类型、元素类型、精度、默认表达式、空间信息、Meta 身份及扫描时刻，不能用 Security 的裁剪结构 hash 替代。`binding_hash` 绑定该完整报告，是内容摘要，不是签名、授权或可复用执行凭据。客户端不自报结构快照、摘要或主体，保存／运行仍由 Owner 独立校验；此首期不改变原创建／更新 API 的权限或自动执行预检。

预检中的原生目标能力必须按写入策略检查：append 检查已登记的普通表写入能力；replace 还必须同时满足 System 已登记的 `storage.store.delete`、当前插件的同一能力声明及 `ResourceDeleteProvider` 实现。已知缺少任一删除条件时返回 unsupported，诊断定位 `/config/target/policy/apply_mode`；事实缺失且无确定反证时保留 unknown。此检查只证明所需接口已声明并实现，不调用删除、不证明目标不存在、删除权限或 replace 副作用安全；源读取不要求删除能力。

报告的 `supported / unsupported / unknown` 只描述本次定义检查，字段问题包含稳定代码及配置路径；`checked`、`not_checked` 和 `runtime_checks_required` 明确覆盖与限制。`schema_coverage=sampled`、缺失结构、查询输出未证明、未实现 Checker／转换检查均为 `unknown`，不能用样本证明全部业务值可转换；快照时效与实时结构始终列为未检查并要求运行期重新验证。缺少 Meta item 只表示缺少快照，不能证明物理目标不存在；append 必须保留实时目标结构未检查。HTTP 200 表示报告生成成功（含 unsupported/unknown），400 表示非法请求，401/403 表示身份／权限失败，502 表示事实依赖调用或响应失败；网络／权限错误不得降格为 unknown。报告和响应不包含凭据、查询正文、默认值正文、样本或原始上游错误，并使用 `Cache-Control: no-store`。源读取 Grant、Security export、写权限和逐值合法性仍为运行期门禁，本预检不签发或冒充它们。
- `BoundedWatermarkReadProvider.OpenBoundedWatermarkRead()`：在引擎一致性读边界内冻结单字段或复合 watermark 上界，按稳定顺序读取 `(start, upper_bound]`。session 必须返回上界，并能从已读取行生成 provider 可解释的完整位置；普通 batch reader 不得被推断为具备该语义。
- `TableUpsertProvider.PrepareTableUpsert()` / `UpsertBatch()`：按显式稳定键准备目标并幂等应用 insert/update。Provider 必须校验键字段和唯一约束；普通 `BatchWritableProvider` 或 COPY session 不得被推断为 upsert。
- `ChangeStreamReaderProvider.OpenChangeStream()`：打开 partitioned change stream，按 provider position seek、poll 原始记录并支持受控 pause/resume/close。Kafka topic 不能伪装成 `BatchReadableProvider` 或 content `stream_read`。
- `PartitionedTableChangeApplyProvider.PreparePartitionedTableChangeApply()` / `ApplyPartitionedTableChanges()`：把单个 source partition 的已映射表变化与目标 apply position 在同一目标事务中提交。PostgreSQL 与 MySQL 当前真实实现 `upsert|delete|skip`；`skip` 只推进 ledger，不修改业务行。同一 key 在批内只保留最高 position 的最终数据操作，目标行变化和对应 Provider 的 apply ledger 必须原子提交。普通 `TableUpsertProvider`、Infra state CAS 或 runtime lease 均不得被推断为具备目标侧 monotonic apply 语义。

表格写入的值编码必须依据请求中已声明的 `FieldInfo.Type`，不能只完成建表类型映射后把容器原样交给数据库驱动。Table write session 固定使用打开时的字段类型；upsert 使用 `TableUpsertOptions.Fields`，不能由后续批次覆盖。批量写入使用 `BatchData.Fields`。

`json` 字段的统一输入契约为：Go 数组、对象、数字和布尔值编码为 JSON 文本；`nil`、nil `[]byte` 和 nil `json.RawMessage` 表达 SQL NULL，typed nil 数组／对象表达 JSON `null`，非 nil 空数组／对象表达 `[]`／`{}`。`string`、`[]byte` 和 `json.RawMessage` 表达已编码 JSON，必须是完整、合法 UTF-8 的 JSON 文档；非法 UTF-8 原始字节须在交给驱动前以 JSON 编码错误拒绝，不进行字符集猜测或替换，不能再次编码或先解码为浮点数；JSON 字符串标量必须带 JSON 引号。非法 JSON 或不可编码的 Go 值必须返回带字段定位的错误，不得用普通字符串格式化兜底。该契约不把普通文本、`bytes`、原生 `array` 或空间字段解释成 JSON；空间与二进制转换仍归引擎 Provider。

统一编码由 `common/engine/plugins/shared` 独占实现。PostgreSQL（含协议复用 Provider）、MySQL、TiDB、OceanBase、Oracle、Doris、ClickHouse 与达梦的表格写入使用该入口；Oracle 的 INSERT session 与分区变更 MERGE 共用此编码，编码后的 SQL NULL 仍须遵守字段非空约束。Doris 的 `json` 沿用现有 `STRING` 映射，ClickHouse 沿用 `String`／`Nullable(String)` 映射，不因此开放原生 JSON 列写入。ClickHouse 的 bytes 字节切片按原始二进制字符串绑定到 String 存储，避免驱动解释为 SQL 数组；nil、空字节与非 UTF-8 字节分别保留，不改变原生 array 或空间值的解释。两者的结构校验依据同一建表映射比较物理类型，不拿逻辑 `json` 与物理 `string` 直接比较；session 与批量 INSERT 在当前批次第一条 SQL 前完成全部值编码与校验。其 chunk 自动提交，`Abort` 不撤销此前提交的 chunk 或批次，数据库执行失败也不保证整批回滚。

表写入运行时错误通过 `plugin.TableWriteError` 保留底层错误链，受控码固定为 `json_invalid|array_invalid|bytes_invalid|table_write_failed`。可确定的值编码失败附带本次实际写入列的 1 起始序号及声明类型，不包含列名、样本或物理类型；SQL 驱动执行失败不能从错误正文猜列。PostgreSQL 的 COPY session、批量 COPY、INSERT 与 upsert，Doris／ClickHouse 的 session 与批量 INSERT，Oracle 的 INSERT session 与分区变更 MERGE，达梦的 INSERT session 与 MERGE、MySQL／TiDB／OceanBase 共用的非空间 INSERT session 与 upsert、MySQL 空间写入中的普通字段，以及 openGauss 的 MERGE 消费同一类型化路径。列序号按实际写入字段顺序计算，不使用可能因 NULL 常量而减少的绑定参数序号；达梦 MERGE 无批次字段顺序时使用其实际排序后的 SQL 列顺序，字段类型仍来自会话或 upsert 的冻结声明。原生驱动错误保留原始错误链，不附加无法确定的列定位；缺字段、非空和取消错误不伪装成 JSON 或 bytes 编码错误。该契约只表达错误事实，不证明 DDL 或数据回滚，不改变空间、bytes、原生数组或 JSON 编码语义。Owner 使用统一执行失败诊断 v3 投影这些事实，并独立记录实际进入目标副作用调用后的风险；不复用 SQL 源位置上下文来表达写入列。

Doris／ClickHouse 表写会话必须保留首次编码、执行或取消错误，随后拒绝继续写入，包括空批次；`Close` 及重复关闭必须返回失败，不得生成成功提交标记。关闭时 Context 已取消或连接关闭失败时，同样不得生成成功标记；仅无写入错误、关闭时未取消且连接成功关闭的会话才能发布标记。成功空会话的标记行数和批次数均为零；`Abort` 不发布成功标记。失败或无标记不证明零写入、整批回滚或 replace 前的目标恢复；此前自动提交的 chunk 和会话外 DDL 可能保留。此约束不新增 capability，也不声明写侧可恢复或 exactly-once。

openGauss 的 COPY／INSERT 复用 PostgreSQL 写入，独立原生 MERGE 也必须使用同一协议值编码；字段类型只来自 upsert options，不由批次声明补全或覆盖。JSON、原生一维 TEXT[] 与 BYTEA 沿用 PostgreSQL 的编码边界，整批参数编码及非空校验须在连接／事务写入之前完成；空间写入仍拒绝。

达梦的 INSERT session 与 MERGE upsert 共用该编码，沿用 CLOB 存储；按打开会话或 upsert options 的字段声明编码，在当前批次第一条写入 SQL 前完成全部行校验，编码后的 SQL NULL 仍遵守非空约束。原生 array 与空间类型继续拒绝，bytes 沿用 BLOB 驱动绑定。会话的 DELETE replace 与 INSERT 在同一事务中，Abort 撤销未提交数据；Prepare 的 DDL 不属于该事务。其他已有 Provider 必须按同一契约收敛，不能以仅接受预编码字符串作为最终实现。

PostgreSQL 原生 `array` 沿用 `TEXT[]` 物理映射，仅承诺一维字符串及 NULL 元素，不自动转换为 JSON。输入允许 Go 字符串切片／数组、只含字符串与 nil 的 `[]interface{}`，以及读取链路返回的 PostgreSQL 数组文本（`string`／`[]byte`）；数组文本必须先解析并校验，再绑定原文以保留 PostgreSQL 对未引用空白、转义和 NULL token 的原生语义，拒绝多维、显式维度／下界前缀和非法文本。nil 容器为 SQL NULL，非 nil 空容器为非 NULL 空数组；NULL 元素与字符串 `"NULL"`、空字符串分别保留。文本必须是合法 UTF-8 且不含 NUL。对象、嵌套容器、数字、布尔和其他元素不得隐式字符串化，错误须定位到字段及可确定的元素下标。`FieldInfo.ElementType` 允许省略或为 `string`；省略表示运行时逐值校验，不证明来源元素类型已知，明确的其他元素类型在 DDL 前拒绝。PG Catalog 声明的原生数组元素类型必须保留到现有 `FieldInfo.ElementType`，避免原生数组文本掩盖数字或对象元素；不能把带长度／精度修饰的数组误认为标量。已有目标列必须为 `text[]`，不能仅因都属于 `array` 就接受其他元素类型。需要保存对象数组完整结构时必须由配置明确选择 `json`，Provider 不替用户改类型。此边界不声明其他原生数组元素类型或维度支持。

动态记录读取的强类型契约为：

```go
type RecordReadSessionProvider interface {
    StoreProvider
    OpenRecordReadSession(
        ctx context.Context,
        connInfo ConnectionInfo,
        path EngineCatalogPath,
        opts RecordReadSessionOptions,
    ) (RecordReadSession, error)
}

type RecordReadSession interface {
    ReadBatch(ctx context.Context, limit int) (*RecordBatchData, error)
    Close(ctx context.Context) error
}

type RecordBatchData struct {
    Records []map[string]interface{} `json:"records"`
    Offset  int64                    `json:"offset,omitempty"`
}

type EncodedRecordReadSessionProvider interface {
    StoreProvider
    OpenEncodedRecordReadSession(
        ctx context.Context,
        connInfo ConnectionInfo,
        path EngineCatalogPath,
        opts EncodedRecordReadSessionOptions,
    ) (EncodedRecordReadSession, error)
}

type EncodedRecordReadSessionOptions struct {
    Format       string
    Hints        map[string]interface{}
    BeforeEncode EncodedRecordTransform
}

type EncodedRecordTransform func(document map[string]interface{}) error

type EncodedRecordReadSession interface {
    ReadBatch(ctx context.Context, limit int) (*EncodedRecordBatchData, error)
    Close(ctx context.Context) error
}

type EncodedRecordBatchData struct {
    Content []byte
    Records int64
    Offset  int64
}
```

`limit` 是调用方本批允许接收的最大记录数，Provider 不得返回更多记录。`Close()` 必须释放底层 cursor；调用方取消 context 后，正在进行的 `ReadBatch()` 必须尽快返回。`RecordBatchData` 不声明稳定字段列表，因为同一 cursor 生命周期内后续记录仍可出现新字段。跨 HTTP 的 Notebook transport 使用单个稳定 `document: JSON` Arrow 字段承载每条 record，SDK 解码后恢复为原生 `dict`；该 transport 表达不能反向把 collection 定义成 table。

`EncodedRecordBatchData.Content` 必须包含恰好 `Records` 条完整记录，并由所选格式定义记录边界；空批次固定使用 `Records=0` 且 `Content` 为空。Provider 必须直接从引擎原生值序列化，不能先经过预览友好类型转换。MongoDB `mongodb_extended_jsonl` 固定为 Canonical Extended JSON v2、UTF-8、每条文档一个紧凑 JSON 行且以换行结尾；该交换格式不是 `mongodump` BSON archive，不承诺物理备份语义。

`BeforeEncode` 是 Owner 在原生记录序列化前注入的可选逐记录转换。Provider 必须先把原生 document/object/array 容器投影为 `map[string]interface{}` / `[]interface{}`，同时保留 ObjectId、日期、Decimal128、Binary 等原生标量值；转换成功后才能编码，转换失败必须终止批次且不得写出该记录。该回调只承载当次执行行为，不进入 Engine capability、任务 JSON 或持久配置，Provider 不得读取 Security 业务事实。未提供回调时仍走同一个解码与编码主路径。

当前 bounded watermark 契约：

- `BoundedWatermarkReadOptions` 必须包含一个 watermark field、可为空的 tie breaker 列表和可选 committed start cursor。`tie_breaker=[]` 表示仅同步新增，watermark field 必须自身精确匹配非空 primary key 或 unique constraint；非空 `tie_breaker` 表示同步新增和更新，完整位置为 `(watermark, tie_breaker...)`，tie breaker 必须精确匹配非空 primary key 或非 partial unique constraint。两种模式都不得用可空、非唯一或不稳定字段构造游标。
- 当前 source Provider 由 PostgreSQL、MySQL、MySQL 模式 OceanBase、TiDB、openGauss 与 KingbaseES 实现：PostgreSQL/openGauss/KingbaseES 在 repeatable-read 只读事务中冻结上界，MySQL-compatible 引擎在 InnoDB repeatable-read 事务中冻结上界；所有游标字段不得为 NULL，OceanBase、TiDB、openGauss 与 KingbaseES 当前只开放非空间表。
- `WatermarkCursor.Values` 使用 canonical string 保存，具体列类型转换由 source Provider 解释。
- `TableUpsertProvider` 使用稳定 keys 和单批事务提交；重复应用同一批必须得到相同目标状态。PostgreSQL 使用显式 `ON CONFLICT(keys)`；openGauss 使用原生 `MERGE INTO`，配置 keys 只用于 `ON` 匹配且不得在 matched 分支中更新；MySQL-compatible 目标使用 InnoDB 和 `ON DUPLICATE KEY UPDATE`，并必须拒绝会绕过配置 keys 的其他唯一约束。TiDB／OceanBase 的共享 upsert 准备先判目标基础表是否存在，已有表沿用结构补齐及原生表类型、唯一键校验，目标缺失时才进入原有建库建表流程。
- Transfer 只在目标批次提交成功后推进 `transfer.sync_states`，Provider 不直接维护任务状态。

### ChangeStreamReaderProvider

Change stream 是无限、分区、有 committed position 的源能力，与对象内容流和 bounded table batch 不同：

```go
type ChangeStreamReaderProvider interface {
    StoreProvider
    OpenChangeStream(
        ctx context.Context,
        connInfo ConnectionInfo,
        topic EngineCatalogPath,
        opts ChangeStreamReadOptions,
    ) (ChangeStreamReader, error)
}

type ChangeStreamReader interface {
    Poll(ctx context.Context, maxRecords int) (*ChangeRecordBatch, error)
    PositionRanges(ctx context.Context) ([]ChangeStreamPositionRange, error)
    Assignments() []string
    Pause(ctx context.Context, partitions []string) error
    Resume(ctx context.Context, partitions []string) error
    Close(ctx context.Context) error
}
```

稳定数据结构语义：

- `ChangeRecord` 保存 topic、partition、原始 record offset、record timestamp、headers、key bytes、value bytes，以及消费该记录后应提交的 provider position。
- `ChangeRecordBatch.EndPositions` 按 partition 返回批次成功应用后可提交的位置；Transfer 不得根据记录数量自行计算 offset。
- `ChangeStreamPosition` 必须包含 `type`、`version`、`partition` 和 canonical string `values`。Kafka 第一版固定为 `type=kafka_offset`、`version=v1`、`values.next_offset`；`next_offset` 是下一条应消费的 offset，不是最后一条已处理 offset。
- `ChangeStreamReadOptions` 按 partition 传入 committed positions，并显式传入首次无状态 partition 的 `earliest|latest` 策略、poll timeout 和容量上限。Provider 不得静默使用客户端默认 offset reset。
- `ChangeStreamReader.PositionRanges()` 必须通过已打开的 reader/client 返回当前每分区 earliest/latest provider position；`latest` 表示分区末尾的下一位置。该方法用于 lag 与 retention 诊断，不得为每次采样新建第二个长期 consumer，也不得把 fetch position 当作 committed position。
- Kafka Provider 必须关闭 consumer auto commit。consumer group 只可用于 assignment/rebalance，不得覆盖 Transfer 传入的 committed positions。
- rebalance revoke 时 Provider 必须停止被撤销 partition 的新 poll，并让调用方完成或放弃未提交批次；Provider 不得在目标结果未知时自行提交 position。
- `Pause` / `Resume` 只控制 reader 拉取和背压，不改变任务 desired state、execution status 或同步主状态。

Provider 只返回原始 ChangeRecord，不负责 JSON、Debezium、Avro 或 Protobuf 解码。Transfer source adapter 负责把 record 解码、校验并归一化为内部 ChangeEvent；第一版 keyed JSON record 归一化为 `operation=upsert`。

`ChangeEvent`、transform 和 `ChangeApplyWriter` 属于 Transfer runtime，不是 Engine Catalog/Store Provider。Transfer 将已映射行、目标 key、`upsert|delete|skip` 操作、每条记录的 provider position 和单 partition 批次边界交给 `PartitionedTableChangeApplyProvider`；Provider 不解析 JSON、Kafka record、Debezium envelope 或 DLQ envelope，只负责目标数据库内的原子数据应用与位置账本。`skip` 不携带 row，只允许在 Transfer 已持久化对应 dead-letter 事实后使用；Provider 不负责验证 DLQ 存储。

第一版 PostgreSQL 契约：

- Transfer task 提供服务端生成且不可变的 `apply_identity` UUID；Provider 同时记录并校验 source identity、target identity、partition、position type/version。
- PostgreSQL Provider 在业务目标库的 `addp_transfer.apply_positions` 保存目标 apply ledger；MySQL Provider 在目标业务数据库的 `_addp_transfer_apply_positions` InnoDB 私有表保存 ledger。两者都不是 Infra PostgreSQL 的 `transfer.sync_states`，也不是用户业务表的隐藏 offset 列。
- 每次 apply 只接受一个 partition，batch 包含 start/end position，且每条变化携带消费后的 position。Kafka v1 只接受单调递增的 `kafka_offset/v1.next_offset`。
- Provider 在事务内锁定或创建 ledger 行；ledger 落后于 batch start 表示位置缺口，必须失败；ledger 位于 batch 内或之后表示重放，必须跳过已应用记录。
- 对过滤后的同 key 多条 upsert，Provider 保留 position 最大的最后一条，再调用目标表 upsert；目标数据与 ledger end position 在同一事务提交。
- `skip` 只推进 ledger，不写入、更新或删除业务行；同批数据操作与 skip 必须仍按 source position 单调处理。插件只有真实实现该事务语义后才可在 capability `operations` 中声明 `skip`。
- 旧 runtime 即使仍持有业务库连接，只要其 batch end position 不大于 ledger，就不得覆盖新状态。

`BatchReadOptions.Hints`、`TableReadSessionOptions.Hints` 和 `BatchData.Hints` 只用于同一次运行时读写链路中的控制提示，例如字段选择、空间字段输出编码、批大小或写入方法。Hints 不是 catalog facts，不得写入 `EngineCatalogFacts`，也不得作为 Meta item attributes 的兜底口袋。

有精确源授权要求的 MySQL 原生表读取使用 `GuardedTableReadSessionProvider`。Provider 先在同一只读事务中取得表的元数据锁，确认真实目标为同名的 InnoDB 基表，并以当前会话的原生表定义排除同名临时表遮蔽，再由回调核对 Provider 证明的唯一读取目标。字段查询、原生读取语句和读取会话使用同一事务。视图、临时表和自定义 SQL 不属于这个证明范围。未取得证明或回调拒绝时，不执行内容查询。

MySQL／HighGo 的 Manager 普通表预览（2026-11-14 用户确认）沿同一 `GuardedTableReadSessionProvider`，通过 `TableReadSessionOptions.Page` 传递服务端已校验范围编译出的分页条件与绑定值，不允许调用方提交自定义 SQL。Provider 在同一只读事务中锁定真实基表、证明实际 ReadSet、取得该次读取字段，并在内容读取前调用 Owner；Owner 复用当前 User 的 System 来源裁决和实时字段保护检查。分页、筛选、字段及读取证据绑定到该会话，不回退到未受控的 BatchRead。分页会话沿现有实例版本共享池和源端超时预算；关闭仅释放借用连接，不关闭共享池。MySQL 保留原生空间编码，仅接受 InnoDB 基表；HighGo 保留独立身份，只开放非空间普通表，以 ONLY 读取排除并发新增继承子表，拒绝视图、继承／分区、RLS、规则及未证明的类型或索引依赖。范围仅为本轮两引擎的实际读取绑定，不扩展持续节点或整引擎 Grant；Provider 不裁决人员权限，System 不以用户选择的表名替代实际读取事实。

GaussDB 普通表预览按同一受控表契约接入（2026-11-14 用户确认），限已准入的集中式 Kernel 507.0.T1 非空间普通表。复用协议适配层的事务、锁、ONLY 分页、游标及实例版本共享池；GaussDB 插件以编译期固定目录谓词核验 `pg_rlspolicy`／`reloptions` 行安全、`parttype` 分区、原生 btree／ubtree 索引依赖和 `pg_attrdef.adgencol` 生成列，不把缺少 PostgreSQL 列当作安全事实。该谓词不是请求、连接配置或 Hints，协议兼容不能自动继承 PostgreSQL 证明。主键成员按原生约束数组顺序读取，字段与分页保持同一锁定事务。读取前的来源与实时字段核验仍由 Manager 当前 User 承担，不新增权限或整引擎授权。StarRocks 此阶段只进行隔离技术准入，验证单次执行的原生来源绑定；目录预查、EXPLAIN 或 PREPARE 均不能自行替代受控会话证据，未通过前不声明该受控会话能力，也不接入 Manager 的受控会话入口；既有普通只读接入按原有证据边界认定。

PostGIS 通过同一契约证明普通表的原生 EWKB 读取。表锁保持到游标关闭，回调在游标打开前执行。首期只接受具有一个 PostGIS geometry 列的普通表，排除视图、继承、分区、行级安全策略、生成列、表达式／部分索引和未知类型的读取依赖。空间编码使用数据库实际安装的 PostGIS 扩展函数，保留源坐标。导出期间源 schema 和 PostGIS 扩展的迁移、重命名沿用原生读取的结构运维边界。

`WriteOptions.UserMetadata` 只表达对象 / 文件写入时需要传给底层存储的用户自定义 metadata，例如 S3 / MinIO user metadata。它不是 engine catalog facts，也不用于表格读写控制；表格读写控制必须使用 Hints 或强类型 options 字段。

对象存储和文件系统不得互相继承，不共享 Engine Catalog Model 或 Engine Catalog 拼装实现；二者最多共享内容流读写接口、MIME 推断、格式解析等底层 helper。

`OpenContent()`、`OpenRange()`、`CreateContent()` 等 store 能力接收的仍是**引擎自身 catalog model 下的 leaf `EngineCatalogPath`**，不是另起一套只为底层 IO 服务的“物理路径 DTO”。调用方不得自行伪造脱离 `EngineCatalogModelSpec` 的快捷路径；如果从物理路径、对象 key 或扫描候选重新定位 leaf，应使用 engine 公共层提供的路径构造规则，或直接复用 `EngineCatalogEntry.Path`。物理路径可作为 Meta node/item attribute 暴露给底层实现，但不能替代统一 catalog path 契约。

```go
type RangeReadableProvider interface {
    StoreProvider
    OpenRange(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts ReadOptions) (io.ReadCloser, error)
}

type RangeWritableProvider interface {
    StoreProvider
    WriteRange(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, offset int64, r io.Reader, opts WriteOptions) (int64, error)
}
```

说明：

- `range_read` / `range_write` 是 ADDP 能力层对称术语。
- 对文件系统，`range_write` 底层可由 `pwrite`、`WriteAt` 或 seek + write 实现。
- 对象存储通常支持 `range_read`，通常不支持 `range_write`。
- `atomic_rename`、`transactions`、`formats` 不作为 Store 顶层能力；如后续有真实调用方，再在具体 Provider 能力中设计。

### QueryRuntimeProvider

普通查询是计算能力，不等于表格型存储目录能力。普通查询返回 `QueryResult`，面向表格化、记录集或标量结果消费方，例如 Develop 查询编辑器、Manager 表格预览和查询服务。

查询结果的输出字段类型是 Provider 事实，不能用来源表结构、Go 值类型或首行数据猜测。`QueryResult.Fields` 与 `Columns` 同序，使用 `datatype.FieldInfo` 保存输出名称、原生类型、统一类型及可获知的 precision／scale；表达式和别名取实际结果列的数据库描述。共享 SQL Runtime 从同一 `sql.Rows.ColumnTypes()` 读取，由具体 Provider 注入已有原生类型映射函数；没有原生描述的结果显式为 unknown，不补造精度。Provider 的行值保持原生精确表示。

Develop 的默认保护结果是面向专业读取接口的观察 DTO：字段保护之后，按真实输出类型复制并编码 bigint／decimal，再将该 DTO 冻结到 execution metadata，避免通用 JSONMap 读回把整数变成浮点。用于临时原值授权的进程内缓存仍保留 Provider 原生结果和字段事实，当前授权重投影之后才构造同一精确 JSON 表示。HTTP 表示和内部读取／搬运行值不混用；字段抑制时同步移除对应输出字段事实，不泄漏被抑制列。

```go
type QueryRuntimeProvider interface {
    EnginePlugin
    QueryLanguages() []string
    GenerateSampleQuery(ctx context.Context, connInfo ConnectionInfo, opts SampleQueryOptions) (query string, language string)
    PrepareQuery(ctx context.Context, connInfo ConnectionInfo, req QueryRequest) (PreparedQuery, error)
}

type PreparedQuery interface {
    Analysis(ctx context.Context) (*QueryAnalysis, error)
    EngineReadScope(ctx context.Context) (*QueryEngineReadScope, error)
    ReadSet(ctx context.Context) (*QueryReadSet, error)
    OutputLineage(ctx context.Context) (*QueryOutputLineage, error)
    Execute(ctx context.Context) (*QueryResult, error)
}

type QueryAnalysis struct {
    Language       string
    SchemaCoverage string // complete | sampled | unknown
    Diagnostics    []QueryDiagnostic
}

type QueryDiagnostic struct {
    Code       string
    Severity   string // error | warning | info
    Phase      string // syntax | parameter | scope | schema | policy
    Parameters map[string]string
    Start      *int
    End        *int
}

type QueryReadSet struct {
    Paths []EngineCatalogPath
}

type QueryEngineReadScope struct {
    EngineIDs []uint // 完整上界；正整数、排序去重；非 nil 空范围表示证明不读取引擎数据
}

type QueryOutputLineage struct {
    Sources []QueryOutputSource
}

type QueryOutputSource struct {
    Path             EngineCatalogPath
    Fields           []datatype.FieldInfo
    IdentityOutput   bool
    OpaqueOutput     bool
    Bindings         []QueryOutputBinding
}

type QueryOutputBinding struct {
    SourcePath     []string
    OutputPath     []string
    Transformation string // direct | derived
}
```

`PreparedQuery` 是 Provider 从一次 `QueryRequest` 生成的不可变、一次性执行计划。Provider 必须在准备时绑定 Engine、语言、参数、`TargetPath`、只读属性和自身原生解析结果；门禁完成后不再接受新的查询文本、参数或目标路径。`Analysis()`、`ReadSet()`、`OutputLineage()`、`Execute()` 和连续读会话只能消费同一 PreparedQuery，不得重新构造 `QueryRequest`。

`OutputTransformPreparedQuery.BindOutputTransforms()` 是同一 SQL PreparedQuery 的一次性物理输出绑定，不接收新的业务查询。调用前必须取得原逻辑请求的完整读取集合及输出血缘；绑定只接受中性的直接结果列值操作，不接收 Security 策略、主体或授权。`SQLQueryOutputCompilerProvider.SQLQueryOutputCompiler()` 由实际 Provider 返回已认证的 `SQLQueryOutputCompiler`；未提供或返回 nil 时不生成 `OutputTransformPreparedQuery`，不得根据协议兼容或引擎名称猜测。输出绑定是同一 SQL 计划的可选 Provider 能力，普通执行与消费仍共享同一个一次性状态。编译器基于已冻结并绑定参数的原查询编译最终输出；业务筛选、连接、排序和分页语义保持不变。逻辑 ReadSet／OutputLineage 仍描述保护前的原请求，不得将物理转换伪称为原值直通。分析计算检查协议暂不与此绑定组合。首次绑定失败后计划禁止执行，重复绑定和执行后的绑定均拒绝；不保留退回原查询的路线。

原生 PostgreSQL／MySQL 的单表通配符接受一个普通基表上的独立 `SELECT *`／`SELECT 别名.*`，以及与同表直接字段、显式字段别名组成的混合投影。展开保持原始输出顺序，结果列名必须唯一；同一敏感源字段的全部输出别名分别绑定并执行同一保护规则，不得只保护原字段名。混合投影不包含计算表达式。Provider 按同一 PreparedQuery 已解析的输出血缘字段顺序展开，不能从 Owner 或 Meta 另取字段清单；编译器消费该血缘的深拷贝。执行前必须在同一只读事务内取得结构锁，并核对当前普通表身份、完整字段名称、顺序、原生类型、NULL 属性和精度；新增、删除、重命名或类型变化均拒绝，零行查询也不得跳过。还须用零行原生 `SELECT *` 核对实际列权限与可见列，MySQL 隐藏列等导致真实通配符与字段清单不一致时拒绝，不能因目录只显示部分字段而悄悄缩小查询。结构锁持续到普通执行或游标会话结束。校验只读取目录与零行结构，不额外执行业务查询；失败时禁止原查询重试。分页包装仅增加一层带明确别名的派生 SELECT，底层仍须是同一个普通基表；内外两层仅含直接字段、别名或可唯一展开的通配符，输出名称均须唯一。Provider 从已冻结基础字段和内层直接投影推导外层字段顺序，只在最外层执行内容保护，内层筛选、排序和分页保持原值语义；结构校验和锁仍绑定实际基表。多表／多层派生／CTE 中的通配符，以及重复结果列名或无法证明的混合投影不在认证范围。通配符的 SQL 操作仍与同次查询的共享 Go 保护协同，授权和历史保存规则不变。

普通 `Execute()` 必须在交付前消费同一编译结果的私有校验列；连续读取通过 `ConsumeSQLPreparedReadSession()` 消费同一计划，并在每批交付前调用该计划的 `FinalizeBatch()`，保留原生字段类型、精度、偏移及实际会话读取证据。内部标志与移除字段必须同步从 Rows／Columns／Fields 清除；校验失败不得返回部分批次。PostgreSQL 实际会话证据仅额外接受输出编译器所需、显式限定 pg_catalog 的字符串内置函数、参数 text 转换与内置操作符，并在同一事务内核对原生函数身份；用户函数、源字段转换及自定义类型仍不在证明范围。原有 `ConsumeSQLPreparedQuery()` 不消费已绑定输出转换的计划，防止原子写表等尚未接入校验协议的路径忽略内部输出。只有实现并验证了对应方言编译器的 Provider 才可成功绑定；协议兼容引擎不得自动继承未认证的重写能力。当前 PostgreSQL 首批接入受保护直接字段／别名的字符串前后掩码、字符串固定值及移除；未受保护且有显式结果名的原显示表达式保留不变，只有发生值转换的列才把别名／序号排序绑定回原输入表达式。只读非递归 SELECT CTE 可保留其原分页与筛选结构，不重写 CTE 内部；递归或写入 CTE 继续拒绝。保留显示表达式的认证先覆盖普通 Execute；游标仍按现有封闭原生函数语法证明实际会话读取集合，不能用准备阶段的读取集合补造会话证据。MySQL 方言沿用同一中立绑定和结果校验协议，首批只编译直接字段，单一普通表允许补全无歧义来源限定名，JOIN 输出须有显式来源限定。Service 使用的普通派生表包装可在每层 SELECT 均满足同一只读语法约束、且原输出血缘已证明直接字段时保留；只改最外层投影，不改内层筛选、排序或分页。MySQL 别名／序号排序绑定回原限定源字段；原问号参数与算法新增参数按最终物理语句重新排列，不能改变原绑定值的归属。尚未证明会话 SQL mode 下等价的文本字面量和复杂表达式拒绝，推荐使用已绑定参数；不以反斜杠转义假设改变查询语义。共享保护计划把可证明的值操作绑定到同一 PreparedQuery；SM3 与其他已验证、尚未下推的标量算法继续由共享 Go 结果保护执行，不向 Provider 传递策略或授权。不能安全编译已请求的原生操作时拒绝执行，禁止再次提交原 SQL。业务出口的真实运行覆盖须以各自门禁与 Online 证据为准。

查询保护使用当前 Projection v5 的可信归属与 Provider 范围事实进行排除，具体规则以[查询保护的引擎范围排除](addp数据安全与隐私保护实现规范.md#查询保护的引擎范围排除)为准。`PreparedQuery.EngineReadScope()` 返回 Provider 对同一不可变执行计划证明的完整引擎访问上界；未建立证明时返回 `ErrQueryEngineReadScopeUnresolved`，不是 nil 成功或空集合。共享计划缓存并深拷贝该事实，后续解析出的 ReadSet 不得超出已证明范围，执行后不能首次补造范围。该范围不是能力开关或调用方自报的 engine_id；没有可信范围保证时继续消费现有 ReadSet，不强迫每个引擎先实现完整资源解析才能表达已受约束的实例内执行。普通查询与 GraphQueryProvider 保持各自结果契约，范围事实与真实执行必须绑定；不为图查询重新引入一套 Owner 查询文本解析。

`QueryAnalysis` 是普通查询诊断的唯一事实源。Provider 必须按自身原生语言语法和已经绑定的参数生成稳定诊断；Owner 与浏览器不得再次用正则、关键字、通用 SQL 分词或样本字段集合实现 SQL、MQL、Cypher 语义诊断。诊断码和参数是 API 契约，用户可见文案由消费方国际化。

准备、读集解析及实际执行失败时，Provider 必须保留底层错误类型和原生 SQLSTATE，不得用字符串格式化丢弃错误链。PostgreSQL 原生解析器拒绝语法时使用 `QueryError(query_syntax_invalid)`；精确目录查询证实引用表不存在或当前连接不可见时使用 `QueryError(table_not_found)`，函数名无法解析时使用 `QueryError(function_not_found)`。读集仍返回 `ErrQueryReadSetUnresolved` 并阻止执行，同时保留具体 `QueryError`；不能为取得数据库报错绕过保护门禁。这些是失败边界的受控事实，不是额外的查询语义分析路线。 QueryError 可携带结构化对象和源位置；对象只从本次 SQL 的原生 AST 标识符提取，数据库错误只读取 typed SQLSTATE 与 Position，不解析 Message／Detail／Hint。内部上下文携带源查询摘要与字节偏移，用于精确转换；不可映射的改写必须移除位置。所有包装保留 typed error 到 Owner 持久化边界；未匹配或无原生位置时省略对象或位置，不猜测。

`QueryDefinitionChecker.CheckQueryDefinition(QueryDefinition)` 是可选的纯定义检查接口，与 PreparedQuery 的运行时分析职责分开：输入固定 `QueryRequest`、服务端已保存快照的 `SourcePath / Source / SchemaCoverage`，不接收连接或 Context；返回 `QueryDefinitionReport` 的部分 `Output`、`SchemaCoverage` 与逐项 `supported / unsupported / unknown` 稳定代码。不得执行 I/O、PrepareQuery、实时 Catalog、采样或查询；不形成 QueryReadSet、QueryOutputLineage 或授权证明，不增加执行入口或 capability 开关。Owner 必须绑定本次请求、快照身份、覆盖度和内容摘要，不能把查询前表结构当作查询输出。

MongoDB 首期只分析单集合、单个简单 `$project`（包含、排除、字段别名），复用既有纯 MQL 参数绑定、解析及投影分析。输出保持 sampled／unknown，不将未观察路径断言为缺失；复杂阶段／表达式返回 unknown，不生成推测输出。Transfer 即使源输出未知，仍检查显式目标类型、精度、可空性和已声明常量；未观察源不能变成确定 NULL／默认值，物理写入规则仍唯一归目标 TableWriteDefinitionChecker，unsupported 优先于 unknown。

`SchemaCoverage` 的含义固定如下：

- `complete`：Provider 已证明当前分析范围内的全部可见字段，允许返回“字段不存在”等 schema 结论；
- `sampled`：字段事实来自有限样本，只能提示覆盖不足或样本相关事实，禁止把未观察到字段判为不存在；
- `unknown`：没有足够 schema 事实，只返回语法、参数、作用域和策略等可证明诊断，不生成字段存在性结论。

Provider 不得为了提高提示数量把 `sampled` 或 `unknown` 提升为 `complete`。动态 schema 引擎默认是 `sampled` 或 `unknown`；关系参数编辑态只识别已声明的裸关系参数名而没有执行期 locator，覆盖度同样必须是 `unknown`。

现有表结果写入统一使用声明 `compute.query.table_result=true` 的 `TableResultProvider.PrepareTableResult()`。计划冻结只读来源查询、参数、同 Engine 目标和 append/overwrite 模式；`ReadSet()` 复用同一个 SQL PreparedQuery，Owner 对实际来源完成授权和保护门禁后只调用一次 `Execute()`，不得再次提交 SQL 或自行执行 INSERT。Provider 在一个事务中锁定来源结构与目标、重新验证读取集合、读取实时源/目标字段、执行 INSERT SELECT；overwrite 的删除和插入必须原子提交。目标不得同时出现在读取集合中。无法证明执行读取闭包的目标写入效果（用户触发器、规则、生成列、RLS、外键检查或级联、用户函数 CHECK/索引或自定义目标类型）拒绝执行。为避免隐式默认值引入未验证读取，写入必须覆盖目标全部列，且目标字段可见性须覆盖原生目录中的全部有效列。

原生目录差异由对应 Provider 提供固定目录表达式，共用同一事务和目标校验实现；禁止运行失败后尝试另一套目录 SQL。PostgreSQL/Kingbase 使用 `pg_class.relrowsecurity`、`pg_attribute.attgenerated`；openGauss 使用 `pg_class.reloptions` 中的 `enable_rowsecurity` 和 `pg_attrdef.adgencol`。Kingbase 原生内置类型和函数目录还包括 `sys_catalog`。

Provider 返回提交行数、实时字段结构和按实际目标列位置生成的完整字段映射。字段别名不决定写入位置；类型转换为 derived，无字段来源的值为 generated。无法证明完整字段映射时返回 unavailable，保留真实资源事实，禁止猜测。Provider 不构造 ResourceLocator、schema hash 或 execution facts；这些属于执行 Owner。原生 INSERT SELECT 无法应用读取后的脱敏，因此 Owner 必须对 ReadSet 中每个来源使用既有 unmanaged 门禁并保持至事务结束。

`QueryReadSet` 是 PreparedQuery 在查询执行前产生的中性读依赖事实，不是查询语句、查询结果或 Security 专用投影。Develop、Service、Transfer 等 Owner 在授权、血缘、审计或数据保护门禁需要精确 DataItem 身份时，只能消费当前 PreparedQuery 的 `ReadSet()`，不得在各 Owner 中重复解析 SQL、MQL 或 Cypher。

**查询来源授权的实际执行绑定（2026-11-18 已确认，首批待验收）。** Develop 的绑定针对用户 SQL 所引用的业务来源，包括可解析的间接依赖。源库管理员维护的索引及内部规划行为由源库负责；适配器使用普通只读源账号和原生执行。 完整 `ReadSet()` 只是来源事实，不是读取许可，也不能单独证明随后执行仍读取相同物理来源。Provider 须在首个业务内容读取前，将该集合绑定到实际使用的连接、事务和计划／游标；来源核验后不得另拿连接重新解析同名查询。原生锁、计划、事务隔离或受控语法由各 Provider 按实际引擎证明，不强制照搬一种数据库的锁协议，也不以一次 PREPARE 作为通用保证。

Provider 对视图、函数、外部表、临时对象遮蔽、继承／分区及同名对象替换，应证明完整间接读取并绑定执行，或在内容读取前返回明确不支持；不能用只读声明、AST 中的显式表名或当前目录快照代替完整证明。来源未知与经证明的空来源严格区分。权限拒绝发生在读取前；后续批次仍沿同一绑定会话，Owner 在下一批及交付前重核当前许可。失败关闭并释放原会话，不回退到无绑定 Execute，不自动重发。

- **OceanBase MySQL 模式。** 普通只读账号在同一事务核对 SQL 模式、默认库和每张实际业务基表，再按完整 ReadSet 核权、执行。DBA 将改名、同名重建及表与视图互换安排在相关工作台查询结束后。此范围以源库变更窗口维持对象身份，零行探测用于核对表，不承担元数据锁语义。
- **StarRocks 3.5.21。** Develop 原生只读查询只接受 `default_catalog` 内部普通表。在同一专用只读连接核对当前 Catalog、默认库、SQL 模式及完整 ReadSet，经 System 逐表核权后执行原生语句。对象身份依赖 DBA 将改名、同名重建和表视图互换与工作台查询错峰。此路径使用单语句只读边界。
- **Doris 2.1.0。** Develop 在同一连接核对 `internal` Catalog、默认库、SQL 模式及全部业务基表。Doris 目录以 `BASE TABLE` 和 `ENGINE=Doris` 标识内部 OLAP 表。通过 System 逐表核权后按单语句只读边界执行，表改名、同名重建和表视图互换安排在 DBA 变更窗口。
- **达梦 DM8。** 首批支持显式 `schema.table` 的本地普通表、普通投影、条件和 JOIN。执行用同一只读事务验证大小写敏感事实，以原生目录证明对象 ID 及表类型，逐表锁定并复核 ID 后裁决全部来源。执行中的限定名规范化为已锁定对象的带引号标识。视图、同义词、临时／外部／分布表、虚拟列及依赖未证语法在读前拒绝。源端目录探测和意向共享锁独立计量。`make test-common-dameng` 使用只获两表读取权限的一次性源账号核对单表、JOIN 和拒权路径，核查账号清理。

PostgreSQL 的普通表查询按实际业务表核权，支持带扩展类型列的直接投影和全列读取。Provider 在原生目录确认函数归属后，允许用 PostGIS 的 `ST_AsText(geometry)` 将预览字段转换为 WKT，也允许对同一几何值执行 `ST_SRID(ST_Transform(geometry, target_srid))`，并以既有独立 JOIN 来源核验和撤权检查约束实际读取。

PG 与 GaussDB 首批分别验证；协议适配器转发方法不传递原生绑定的准入结论。已有 `ReadSessionEvidence` 的执行事实、完整来源解析和可用于执行前阻断的绑定证明必须分别记证；查询结束后观察到来源不补造读取前授权。业务 Owner 消费 Provider 事实并调用 System 当前来源裁决，System 不解析 SQL，Meta 不签发许可，Security 继续独立处理受保护内容。详细规则见[授权上下文规范的逻辑资源目标与执行约束](addp授权上下文规范.md#554-逻辑资源目标与执行约束)。

`QueryOutputLineage` 是同一 PreparedQuery 在执行前产生的中性结果来源事实，也不是 Security 策略。它必须为 `QueryReadSet.Paths` 中每个 leaf 提供且只提供一个 `QueryOutputSource`，并携带 Provider 在当前连接目录中观察到的完整字段结构。`IdentityOutput=true` 表示该来源的字段以同一路径直接出现在结果记录中；`Bindings` 完整列出其余输出依赖，`direct` 表示值只发生路径或别名变化，`derived` 表示值经过表达式、聚合或其他不可逆变换；`OpaqueOutput=true` 表示 Provider 只能证明资源依赖，不能证明字段到结果的完整映射。三者共同表达当前查询的全部数据值输出，不包含只影响过滤、排序或行数的依赖。

`OutputLineage()` 必须遵守：

1. 只能在成功取得同一 PreparedQuery 的完整 `ReadSet()` 后解析；source path 必须与 ReadSet 精确一一对应，不得增加调用方提交的资源或遗漏 View、JOIN、`$lookup` 等间接依赖。
2. `Fields` 必须来自当前 Engine Catalog Provider 的实时结构事实，并足以使用 `TableSchemaSnapshotHash` 与保护投影比较；不得使用查询结果列名、Meta 缓存或调用方 DTO 伪造源结构。
3. `direct` binding 必须给出规范源字段路径和结果字段路径；别名属于 direct。只允许一种不改变非空原值的空值归一化继续视为 direct：MongoDB `$ifNull: ["$field", null]`。其他字段值参与表达式、拼接、函数、聚合、复合对象构造或不能证明为原值直传时，必须标记 `derived` 或把该 source 标记为 `OpaqueOutput`。
4. Provider 可以用空 bindings 表示当前 source 不向结果返回任何字段值，例如 `count(*)`；但只有在原生 AST / command 证明输出无字段值依赖时才能这样声明。
5. 无法证明完整输出来源时返回类型化 `ErrQueryOutputLineageUnresolved`，不得按结果列名猜测、把缺失 binding 当成安全或在 Owner 中再次解析查询文本。

PreparedQuery 的 `ReadSet()` 必须遵守：

1. 只接受 `Options.ReadOnly=true` 的查询，并使用与实际执行相同的语言、方言、命名空间解析规则和参数结构。
2. 返回该查询可能读取的全部 Engine Catalog leaf；路径必须使用 `catalog.path/v1`、带显式结构根和确定 `engine_id`，并按 canonical path 排序去重。
3. `QueryRequest.TargetPath` 只是查询目标和命名空间上下文，不能在存在 JOIN、subquery、CTE、`$unionWith`、外部表或类似间接引用时充当完整读取集合。
4. 不得使用 `common/query` 的顶层对象摘要、字符串匹配、调用方提交的 locator 列表或 Meta/Catalog 搜索结果冒充方言级完整解析。
5. CTE 名不进入结果；view、函数、动态标识符或外部表如果使 Provider 无法得到完整 leaf 闭包，必须返回类型化的 unresolved 错误，不得缩小读取集合继续执行。
6. 解析不读取业务数据，不产生 Meta item、ResourceLocator、DataItem 指纹、Security 分级或授权结论。Owner 可依据已知 Engine Catalog Model 将 leaf 转为现有 `engine_id + full_name` 指纹。

PostgreSQL Provider 的首个可信切片使用 PostgreSQL AST 和当前连接目录共同解析，而不是通用 SQL 分词：

- 未限定关系名必须按当前连接的 `search_path` 解析，CTE 名只在对应语法作用域内排除；
- 普通表、分区表和物化视图以其自身的 Engine Catalog leaf 进入集合；普通视图还必须递归纳入其绑定的底层关系 leaf；
- 普通标量、聚合和窗口函数必须按当前连接目录解析可见候选。只有每个可匹配候选都同时满足不是集合返回、不是 `SECURITY DEFINER`、波动性为 `IMMUTABLE|STABLE`，且属于以下任一可验证信任边界时，才能证明该调用不新增 Engine Catalog leaf：① `pg_catalog` 中由 PostgreSQL `internal` 语言实现的内置函数；② 函数 OID 通过 `pg_depend` 证明归属当前 Provider 明确信任的已安装扩展。PostgreSQL Provider 当前只信任 `postgis` 扩展成员，用于完成已声明的原生空间编码和筛选能力；信任依据是扩展成员身份而不是 schema 名、函数名或实现语言，不得维护函数名白名单。通过信任检查后仍必须递归检查参数、过滤和窗口表达式；
- `VOLATILE` 函数、表函数、集合返回函数、非可信扩展成员的用户或扩展 schema 函数，以及任何候选无法完整证明的调用必须 unresolved；函数重载、默认参数、variadic 和当前 `search_path` 必须纳入候选闭包，不能按同名某一个安全函数缩小判断；
- 普通视图继续按 `pg_rewrite/pg_depend` 展开绑定关系；视图依赖的非可信用户函数必须 unresolved。外部表、临时表、系统目录或其他无法证明为 Engine Catalog leaf 的来源同样 unresolved。

MySQL、MySQL 模式 OceanBase 及 TiDB Provider 的第一个可信 `QueryReadSet` 切片共享同一套 MySQL 兼容证明逻辑，只覆盖方言 AST 能完整解析、且当前连接目录确认所有引用都是真实基础表的只读 `SELECT`：

- 未限定表名必须使用当前连接的 `database` 解析，显式限定表名使用其 database；JOIN 和派生子查询中的全部基础表都必须进入集合；
- 每个引用必须通过 `information_schema.tables` 解析为唯一 InnoDB `BASE TABLE`。View、FEDERATED 等可引入额外数据源的存储引擎、临时表、系统 database、动态标识符或不存在的关系统一 unresolved，不在首个切片中展开视图依赖；
- 函数读取证明沿用共享 AST 解析器的封闭范围：只接受未限定且无窗口的 `count`、`sum`、`coalesce`、`date_format`、`date_add`、`truncate`、`char_length`、`substring`、`locate` 及其可证明参数；不增加函数许可。带 schema 限定、窗口、存储函数／UDF 或其他无法证明的调用统一 unresolved；变量赋值、写入／锁定、递归 CTE、未证明集合操作继续拒绝；
- `QueryOutputLineage` 必须完整记录同一可信切片中的值来源：普通表、JOIN、非递归 CTE 和带显式别名的派生子查询逐层传递列的全部来源；仅值直传产生 direct binding，表达式、聚合与按位置组合的 `UNION ALL` 产生 derived binding，并保留涉及的每个基础表字段。列经子查询／CTE 改名或再次计算不能清除已有 derived 标记；相同源字段去重而不同源字段分别保留。只有 AST 已证明不依赖字段值的常量、绑定参数、`count(*)` 等输出才能保留空 bindings，不能用未知来源的占位值代表这种证明。缺少别名的派生表、重复输出名、歧义或不存在的列统一 output-lineage unresolved；已证明完整 ReadSet、但标量子查询、DEFAULT 等值来源尚无法逐字段证明时，将全部读取 source 标记为 OpaqueOutput，禁止保留部分 bindings 或把未知声明成无字段依赖。受保护资源由既有门禁拒绝 opaque，不改变未纳管分析查询的执行契约。通配符仍限前述单普通基表及一层直接分页包装，不扩张到计算混合投影。过滤、连接条件、排序和分页的行选择依赖不冒充结果值来源；表达式自身的 CASE 条件和函数参数则属于值依赖。

查询 Provider 对外提供可读数据出口时，必须使用 `PrepareQuery()` 唯一主路。暂未能完整解析某种语言/方言的 PreparedQuery 必须在 `ReadSet()` 返回类型化 unresolved 错误，且 Provider 不得对受保护 Owner 声称已安装资源门禁；不保留独立 `ResolveQueryReadSet()`、再次提交查询或“仅用 `TargetPath`”的兼容路线。

首个 `QueryOutputLineage` 验证范围包括 PostgreSQL、MongoDB，以及 MySQL / MySQL 模式 OceanBase / TiDB 的直接列投影子集。PostgreSQL 按作用域组合普通表、非递归 CTE、带别名的派生表和 JOIN 的输出列，直接列、显式别名及可唯一展开的 `*` 产生 direct 绑定；表达式与按位置组合的 UNION 输出标记 derived，保留全部物理字段值来源。UNION 分支按列位置组合，分支内的匿名或重复推导列名不构成歧义；结果列名取首分支，在需要按名引用的 CTE/派生表边界仍校验唯一性。JOIN USING 的合并列遵守连接类型的取值语义，因合并可能包含隐式类型归一化而标记 derived；过滤（包括聚合 FILTER）、JOIN 条件、排序和 DISTINCT ON 的行选择依赖不进入值来源。视图本身可保留直接字段绑定，其未展开的底层值依赖仍标记 opaque。递归 CTE、标量子查询、窗口输出、有序集聚合、NATURAL JOIN、重复输出名、歧义或无法证明的字段输出统一标记 opaque，不猜测来源。MongoDB `find` 的原结构输出声明 identity，`distinct` 把指定源字段 direct 映射到 `value`，`count` 声明无字段值输出。MongoDB aggregate 只对按顺序完全由 `$match`、`$unwind`、`$project`、`$sort` 组成的透明管道产生输出血缘：`$project` 只接受字段保留、排除、直接别名和 `$ifNull: ["$field", null]`，`$unwind.includeArrayIndex` 作为数组结构派生值记录；任一其他阶段、表达式、复合对象、动态字段路径或无法从前序输出唯一回溯到源字段的引用必须返回 output-lineage unresolved。MySQL、MySQL 模式 OceanBase、TiDB 及共用该解析器的 StarRocks 按前述可信 ReadSet 和实时结构推导 direct／derived bindings；已有分析表达式的值来源必须保留，无法证明时明确拒绝。单普通基表的 wildcard 及其直接字段混合投影按前述契约展开，不支持其他 wildcard。此共享血缘修正不表示各兼容引擎已认证原生 SQL 输出重写；受保护 derived 输出继续由 Owner 既有保护映射拒绝，不继承直接字段的原值授权。未纳管 Tenant 不调用 `OutputLineage()`，不会承担结构读取或结果来源分析成本。

openGauss 与 KingbaseES 分别通过显式转发已认证的 PostgreSQL `PreparedQuery` 实现获得相同的 `QueryReadSet` 与 `QueryOutputLineage` 证明范围，但引擎身份与 catalog path 仍分别保持 `opengauss` 与 `kingbase`；这不得扩张为 PostGIS、CDC 或其他未声明能力。

生产搬运需要连续消费只读查询结果时使用 `QueryReadSessionProvider`，不能循环调用返回有界 `QueryResult` 的预览接口：

```go
type QueryReadSessionProvider interface {
    QueryRuntimeProvider
    OpenQueryReadSession(
        ctx context.Context,
        prepared PreparedQuery,
    ) (QueryReadSession, error)
}

type QueryReadSession interface {
    ReadBatch(ctx context.Context, limit int) (*BatchData, error)
    Close(ctx context.Context) error
}
```

查询读取会话只接受 `QueryOptions.ReadOnly=true`，`QueryOptions.Limit/Offset` 必须为零；每批大小由 `ReadBatch(limit)` 控制。Provider 不得追加隐式 `$limit`、SQL `LIMIT` 或在内存中收集完整结果。查询文本中由用户明确声明的业务 `limit` 仍属于查询语义。PostgreSQL 从同一 PreparedQuery 取出已绑定 SQL 与参数，使用数据库强制的 repeatable-read 只读事务和服务器游标返回批次；不得为打开会话重新绑定或重新准备 SQL。MongoDB 第一版只开放 `find` 和 `aggregate`；`aggregate` 可以使用 `$project`、`$unwind`、`$group`、`$unionWith` 等只读阶段把嵌套 BSON 整形成扁平行，但任何层级出现 `$out` 或 `$merge` 都必须拒绝。

MySQL 查询读取会话同样只消费一次 PreparedQuery，在数据库强制的 repeatable-read 只读事务内校验输出保护前置条件并打开单一流式结果集；不使用预览循环或追加分页，不在内存聚合完整结果。各批必须执行该 PreparedQuery 的输出 finalizer，保留 decimal／bigint 精度、SQL NULL 和二进制值，取消、失败或提前关闭须回收结果集、事务与连接。未提供事务内真实来源证明时，不声明 ReadSessionEvidence，不把预查 ReadSet 伪装为生产来源证据。

共享 SQL 有界查询结果与连续查询读取按实际输出列的 Provider 类型映射保留值表示：`bytes` 返回独立 `[]byte`，SQL NULL、非 NULL 空字节与非 UTF-8 字节分别保留，JSON 使用 Base64。文本、精确 numeric 和 JSON 字节仍按原文本表示返回，不根据字段名称、样本或驱动值猜测类型。达梦使用同一结果扫描器，并由原生输出元数据填充字段类型和精度。

**查询几何值**：已接入的 MySQL／PostGIS Provider 在原查询执行中，根据原生输出类型把几何归一为 EWKB `[]byte`，有界结果和连续读取使用相同解码器；MySQL 消费自身的 SRID 前缀与 WKB，PostGIS 通过实际连接目录核实扩展类型 OID 后解码，不从十六进制样本推断类型，不重写／重放业务查询。PostGIS 的 geometry／geography 原坐标、维度和逐值 SRID 保留；普通 BYTEA、原生 point 和文本结果不冒充 PostGIS 几何。共享 `QueryRowsForJSON` 在保护处理之后将 EWKB 投影为 `{wkt: string, srid: integer}`，保留完整精度与合法 EMPTY，SRID 0 表示原值未声明；NULL 仍为 null，已脱敏的字符串保持字符串，不恢复几何或生成额外摘要。保护快照克隆保留独立字节值，不将其提前降格为 Base64 字符串。未接入的 Provider 不因协议复用取得空间能力。表预览继续通过通用 `RowsForJSON` 保留自身已声明的空间编码，不隐式套用查询几何投影。

共享表格按 `fields[].type=geometry` 和规范几何对象展示类型／SRID 摘要，复用唯一详情弹窗查看与复制完整 WKT；不在前端解析原生二进制或读取额外源字段，不提供无坐标转换证明的地图显示。历史原生编码不回填，不保留前端兼容解码路线。

PostgreSQL 查询读取会话按实际结果列的数据库类型保留值表示：BYTEA（包括别名和返回 BYTEA 的表达式）必须返回独立的 `[]byte`，SQL NULL、非 NULL 空字节与非 UTF-8 字节不得混同；文本、精确 numeric 和 JSON 仍按原有表示返回，空间查询值遵循上述 EWKB 契约；不能把所有驱动字节切片一律转为字符串。字段映射仅声明目标类型，不能修复读取时已丢失的二进制语义。

PostgreSQL 表和查询读取均使用同一只读 repeatable-read 事务中的服务器游标。打开游标后以该事务目录事实核验 `ReadSessionEvidence`，而不是把 `PreparedQuery.ReadSet()` 的预查结果当作实际读取证据；原计划的预执行保护门禁仍然独立保留。证明失败通过事务内 savepoint 回收证明查询的失败，不污染已有游标或补造来源；查询读取仍消费原一次性 PreparedQuery，不重新绑定参数或提交另一份业务查询。

首期来源证明不接受显式排序算子（`ORDER BY ... USING`）或 `TABLESAMPLE`，因为它们可能执行额外的用户定义函数；不能仅凭表名清单认定来源完整。该限制仅收紧证明范围，不改变原查询的执行支持范围。

联邦查询运行时使用独立 Provider，不把多数据源连接塞入普通 `QueryRequest`：

```go
type FederatedQueryRuntimeProvider interface {
    EnginePlugin
    QueryLanguages() []string
    AnalyzeFederatedQuery(ctx context.Context, req FederatedQueryRequest) (*QueryAnalysis, error)
    ResolveSourceEngineIDs(query string, candidates []FederatedQuerySource) []uint
    ResolveObjectTableReferences(query string, candidates []FederatedQuerySource) []FederatedQueryObjectTableReference
    ExecuteFederatedQuery(
        ctx context.Context,
        runtimeConn ConnectionInfo,
        req FederatedQueryRequest,
    ) (*QueryResult, error)
}

type FederatedQueryRequest struct {
    TargetEngineID           uint
    ExecutionID              string
    ExecutionAuthorizationID string
    SourceEngineIDs          []uint
    ObjectTables             map[string]map[string]string
    Query                    string
    Language                 string
    Options                  QueryOptions
    CallerAccessToken        string
}
```

`QueryOptions.Args` 是驱动参数绑定值，Runtime 不得把它插值回 SQL 文本。产生带 `Args` 查询计划的调用方必须同时生成当前方言的位置占位符：PostgreSQL 使用 `$1/$2…`，Oracle 使用 `:1/:2…`，MySQL 等问号方言使用 `?`；占位符序号必须继续已有 `Args` 的长度，不得由 Provider 二次扫描或改写 SQL 补救。仓库内 SQL 计划生成器统一通过 `common/query.Dialect.Placeholder` 取得占位符。`QueryOptions.Describe=true` 表示只返回查询输出结构，不读取业务结果行；联邦 Runtime 必须在完成授权、挂载和对象表改写后使用引擎原生 describe 能力执行，不能通过实际扫描整份结果推断字段。`Describe` 不是独立查询路由，也不能绕过只读校验、Execution Authorization 或资源限制。

`QueryOptions.Parameters` 是普通查询的命名类型化参数值，仅当 `capabilities.compute.query.parameters` 对当前语言声明支持时允许非空。SQL Provider 把 `:name` 编译为方言占位符并写入 `Args` 后调用数据库驱动；Cypher Provider 把 Map 直接交给 Neo4j Driver；MongoDB Provider 先解析 JSON，再把仅包含 `{\"$param\":\"name\"}` 的值节点替换为原始类型值。Provider 必须校验查询引用和参数集合完全一致，禁止字符串插值、字面量格式化和动态标识符替换。

`QueryOptions.Spatial=true` 表示本次查询计划需要 Runtime 的空间类型或空间函数。DuckDB Runtime 必须在锁定该次独立会话配置前，从随 Runtime 打包的扩展目录显式加载 `spatial`；不得扫描 SQL 文本猜测空间依赖，也不得在请求处理阶段联网安装或自动加载扩展。调用方应根据已发布的空间元数据或明确的执行上下文设置该选项；用于检测任意联邦 SQL 输出结构或探测可执行样例时可以保守启用。

`runtimeConn` 只包含 Runtime Engine 的 `protocol/host/port`。`CallerAccessToken` 只用于当前同步服务间请求的 Bearer 认证，必须使用 `json:"-"`，不得进入请求体、任务定义、执行记录或日志。Runtime 使用自己的 Service Principal 消费 `ExecutionAuthorizationID`，不能要求调用方提供 Source Engine `connection_info`。

`FederatedQueryRuntimeProvider` 当前标准 HTTP 协议为 `addp.query-runtime/v1`：

- `GET /health`：运行时和离线扩展完整性检查。
- `POST /api/v1/queries`：同步执行一次只读联邦查询。

`TargetEngineID` 对应 JSON `target_engine_id`，只有委托内置 Runtime 执行的外部计算目标使用；它不能混入 `SourceEngineIDs`。目标自身即 Runtime 时省略该字段，DuckDB 必须拒绝非零外部计算目标。Develop 从同一能力路由解析执行受众并签发只读范围：真实 Source Engine 与计算目标分别校验，不把 Runtime ID 当作数据源，也不把目标集群连接放进 `runtimeConn` 或请求体。缺少执行受众不得回退为 DuckDB。

Spark 采用该协议时，HTTP 查询入口集成在现有内置 Spark Runtime，而不是 Business Spark 集群的 Thrift 端口。Develop 必须区分用户选择的集群执行目标和受信控制面解析的 Runtime 端点，并将两者绑定到本次 execution；Runtime 仅提交到该获授权集群。查询与工作流复用服务，不复用任务会话。Source Engine 身份、连接取用和凭据限制保持本节统一契约；具体集群适配尚须完成技术准入，不能以文档目标代替已实现声明。

Spark 首期关系联邦查询在独立 Driver 中使用固定版本 Catalyst 的未解析语法树校验，再执行同一 SQL；不能先调用 `SparkSession.sql` 再判断是否只读，因为该调用可能立即执行命令。只允许已验证的查询节点、纯内置表达式及本次授权 JDBC Catalog 的三段式表引用；CTE 和子查询递归检查，未知节点、函数、外部路径、临时视图、表值函数及所有命令均拒绝。每个 Driver 使用独立会话，执行前不继承工作流 Catalog、UDF 或扩展。该技术准入不等于查询 HTTP、工作台或运行授权链路已验收，未完成后者时仍不得开放查询能力。

Spark 3.5.0 查询 Driver 在原生 JDBC Catalog 上加载固定构建的标识符转义方言：PostgreSQL 名称内双引号、MySQL 名称内反引号均加倍转义；不改写物理名称、不建立替代 Catalog。查询专用SparkPlugin在Driver和Executor均安装同一方言，确保Worker实际拼接下推谓词时也正确转义；不修改Business Worker部署。查询 JVM 内以唯一的精确引用适配替换对应内置方言，不叠加 Spark AggregatedDialect；保留内置类型映射、读取前处理、表达式及排序/分页语义，仅修正标识符引用。MySQL 继续使用其原生 SQL Builder 处理空值排序，不向数据库发送通用 NULLS FIRST/LAST 语法。源码随 Runtime 提交，按固定 Spark JAR 输入构建 Java 11 字节码，开发准备、镜像构建及隔离 T2 负责构建；查询只验证输入／产物指纹并加载，缺失或过期直接拒绝，禁止请求内编译或下载代码。

Develop 在联邦查询入队前，将所选目标 ID、实际 Runtime ID、执行受众及独立的 Source Engine ID 集合冻结到 execution 私有快照。执行领取后只复核这些固定身份的当前有效性与能力，不按同名源或当前候选重新选取；缺失或不完整的快照直接拒绝，不兼容旧快照。计算目标可作为执行授权中的独立访问范围，但不得混入发送给 Runtime 的数据源集合。此规则同时适用于目标自身就是 Runtime 的 DuckDB 与委托内置 Runtime 的计算集群，不按引擎名称分支。

查询请求必须绑定唯一 execution。Runtime 按 Execution Authorization 逐个取得 Source Engine 连接，限制可挂载引擎、对象物理路径、内存、线程、临时目录、超时和最大返回行数。HTTP JSON 解码必须保留整数精度，参数只能通过数据库驱动绑定。HTTP 请求取消必须传递到 DuckDB 查询上下文；若未提供独立取消资源端点，`supports_cancel` 不得声明为 true。

查询结果沿同一 `columns/fields/rows` 契约传递；`fields` 必须来自本次原生输出 schema，与有序列名对应，空结果也不能省略类型，不从源字段或Go/Python值猜类型。Runtime 的 HTTP 边界按声明类型编码 bigint／decimal，消费方使用保留数值精度的JSON解码，并将同一字段事实贯穿保护、缓存和查询结果观察。DuckDB使用固定驱动提供的结果类型声明（含Decimal及嵌套STRUCT/LIST），Spark使用DataFrame schema；不能让联邦查询丢弃类型后回退为普通JSON number。当前未实现的原生输出类型明确拒绝，不伪装成字符串或无类型结果。

联邦样例使用目标声明的 `identifier_quotes.sql` 引用原始物理 schema/table 名称并转义引号；只有已定义的虚拟源别名、对象虚拟表别名执行共享清洗，不能把关系表原名中的空格、中文或标点改成下划线。共享词法引用发现只用于候选源绑定，跳过字符串和注释并拒绝歧义别名；它不能代替Runtime原生计划校验、执行授权或真实读取来源证明。

联邦对象表消费必须显式区分 Source Engine 与 Query Runtime。对象表由 Meta 的 `item.data_type=table`、`item.format`、`item.layout`、`storage.physical_path` 等标准事实确定，不能恢复 `lake_table` item type 或 `lake_mode`。当前 DuckDB 对象表仅开放 Parquet、single/whole；普通 object/file 的目录叶子身份不随表格内容语义改变。

Service 在唯一 `source_snapshot` 中冻结 `object_table` 描述符、`federated_source_engine_ids` 和 `federated_object_tables` 映射，执行时不按同名表重新绑定。关系表使用 Source `engine_id`，联邦 SQL 使用 `runtime_engine_id`，对象表显式保存两者；缺失标准事实须修复扫描后重新发布，不按字段为空或 SQL 文本猜路线。Develop 的查询任务用 `execution_config.engine_id` 绑定 Runtime，候选对象仍保留真实 Source Engine 身份。原生实现与离线扩展生命周期见 [DuckDB Runtime](../../engines/duckdb/README.md)。

查询语言差异由 `QueryRequest.Language` 与 `capabilities.compute.query.languages` 表达，不按数据库类别新增查询入口。`QueryRuntimeProvider` 是普通查询主路径，适用于 SQL、MQL、Cypher 表格结果、OpenSearch DSL、Mango Query 等能返回 `QueryResult` 的查询。

`GenerateSampleQuery()` 只负责把调用方通过 `SampleQueryOptions.Path` 传入的真实 Engine Catalog leaf 转换为该引擎语言的查询模板。调用方必须先通过实时 Engine Catalog 发现并确认该 leaf 当前有数据；联邦查询还必须使用当前用户派生的只读执行授权真实探测候选，不能把可能过期的 Meta 条目直接当作可执行样例。生成结果必须能够由该 Provider 自己的 `PrepareQuery()` 安全分析和执行；若 Provider 的字段血缘范围不支持 wildcard，模板必须按实时 Catalog fields 枚举直接列，不能返回随后会被同一 Provider 拒绝的 `SELECT *`。Provider 不得在缺少可查询 leaf、对象已失效、发现失败或连接失败时返回版本查询、`SELECT 1`、占位集合名或其他静态兜底。没有真实数据样例时必须让调用方得到明确的“样例不可用”错误。

`QueryRequest.TargetPath` 是普通查询的目标 Engine Catalog 路径。调用方在选择具体数据库、集合、图等资源后必须沿模板生成、验证、即时执行和任务重载链路传递同一目标路径；Provider 不得用连接信息中的默认数据库替代显式目标。MongoDB 的目录只返回当前认证主体通过原生 roles 获得授权的数据库和集合，ADDP 不另存一份可访问数据库列表。

当 `QueryRequest.Options.ReadOnly=true` 时，Provider 必须使用数据库只读事务、只读路由、只读命令白名单或其他等价的运行时约束执行查询。SQL Provider 必须通过 `ControlledReadOnlySQLProvider.ControlledReadOnlySQLBoundary()` 显式声明唯一边界：`database_transaction` 表示驱动或数据库能够建立真实只读事务，`validated_statement` 表示 Provider 先用共享 SQL 副作用分析拒绝非只读语句，再由自身普通执行路径运行已验证语句；需要冻结一致性快照的读取仍须建立普通一致性事务。调用方只消费该声明，不维护 `engine_type` 白名单；未知值必须 fail-closed。不得忽略 `ReadOnly` 后使用未经验证的普通高权限连接执行，无法建立可靠只读边界的 Provider 必须显式拒绝。

TiDB 8.5.8 的 MySQL 协议层会拒绝驱动为 `ReadOnly=true` 生成的事务语句，并提示 `READ ONLY` 只有 noop 实现；因此 TiDB 固定声明 `validated_statement`，普通查询必须先通过共享只读 SQL 校验，bounded watermark 只能在 Snapshot Isolation 事务中执行 Provider 内部生成的 `SELECT`。不得启用 `tidb_enable_noop_functions` 伪装数据库事务只读，也不得把 TiDB 回退为 MySQL 的 `database_transaction` 声明。

StarRocks 3.5.21 已确认采用 `validated_statement` 的单语句执行方式：专用 SELECT 账号、共享 SQL 副作用校验与服务端参数绑定共同限定只读入口，不建立显式事务、不通过客户端插值规避原生限制，不在执行失败后切换路线。共享执行实现应复用参数绑定、连接池、分页及原生结果扫描，只将执行方式与数据库事务入口分开；其他引擎的既有事务方式保持原有契约。它不声明跨语句／跨批一致性快照或 bounded watermark。StarRocks 专属字段映射按固定版本的已验证原生结果元数据修正 Decimal 精度，不根据采样值、源列或别名猜测表达式结果类型。正式插件仍须通过双架构准入和自身 Provider T2，平台链另验 T4。

`SQLQueryRuntimeProvider.ExecuteSQL()` 是 SQL 执行 helper 和 SQL dialect 适配层，当前仍可保留给 SQL 引擎和 batch read 适配使用；新增非 SQL 查询语言不得仿照它继续新增按数据库类别拆分的 provider。旧 `DocumentQueryRuntimeProvider` 已删除，不得恢复。

### SQL 文本筛选

可选 `TextPredicateSQLProvider.TextPredicateDialect()` 提供引擎拥有的 `TextPredicateDialect.Contains(valueSQL, substringSQL)`。输入只能是编译器产生的可信列表达式和绑定参数占位符，不接受用户 SQL；返回 nil 表示未实现。普通 SQL/table 结构化筛选与分析编译器复用各引擎唯一实现，上层不得按引擎名称分支。首期只有原生 PostgreSQL、MySQL 实现，协议复用插件不自动继承。

`contains` 只接受两个 string，按字面子串区分大小写和重音，不折叠空白、不做 Unicode 归一化；`%`、`_`、反斜线无通配符含义。任一输入 NULL 则结果 NULL；空子串匹配任意非 NULL 文本。Workbench 可选输入留空时不产生筛选条件。Service 通过现有 System Client SDK 动态解析执行引擎，只在 Provider 可用时声明 Consumer Descriptor 的 `contains`；SDK 失败必须报错，不沿用旧结论。能力变化纳入既有消费契约指纹。

### 数据库无关分析计算契约

> 状态：2026-09-22 目标设计已确认；Common 中立计划、开放编译接口、冻结包、内部结果协议和 SQL PreparedQuery 桥接已实现。PostgreSQL、MySQL 与 TiDB 已提供正式的 `AnalyticalCompilerProvider`，其中 MySQL/TiDB 的兼容 SQL 编译组件由 `common/engine/plugins/shared/analytical` 共享；Model 生成数据库无关计划包，Service 在预览和执行时按当前引擎编译为 `QueryRequest`，并继续复用既有 PreparedQuery、授权和数据保护链路。PG/MySQL/TiDB 已有共享编译一致性测试和真实数据库门禁；内置插件聚合包现在按注册表自动对所有非空分析编译器执行连接无关的一致性门禁，新增 Provider 不需要手工加入编译器测试名单。后续仍需按具体引擎补充来源诊断与真实数据库语义门禁；当前不再保留 `AnalyticalSQLProvider`、封闭 `AnalyticalDialect` 或 Model/Service SQL 拼接路径。

#### 所有权与依赖

分析计算采用唯一链路：owner 构建逻辑计划 → 通用校验与能力判断 → 当前引擎编译器 → QueryRequest → 既有 PreparedQuery → 授权和数据保护 → Execute。首批验证 PostgreSQL、MySQL 8、TiDB v8.5；新增数据库应只增加或扩展对应引擎实现、注册和测试，不修改已有 Model 指标逻辑、Service 指标执行逻辑或前端引擎名单。

- `common/query/plan` 定义中立计算结构，只依赖通用数据类型和纯值契约，不依赖 `engine/plugin`、`resourcetree`、owner、数据库驱动或 HTTP client。
- `common/engine/plugin` 定义编译请求、物理来源绑定及公开接口，可以依赖 `query/plan`；计划内不包含 `EngineCatalogPath`，以避免包循环。
- 各 `common/engine/plugins/<engine>` 拥有引擎实现。`common/query/sqlcompile` 只承载显式共享的 SQL 编译组件，不导入具体引擎，不维护引擎名称分支。MySQL 与 TiDB 的共同 SQL 方言和执行前校验流程由 `common/engine/plugins/shared/analytical` 唯一实现；各 Provider 注入目录模型、系统库规则、实例认证和字段事实加载器，不互相导入 Provider 包。TiDB 必须独立认证版本、会话与语义，不能因协议兼容自动继承分析能力。
- Model 拥有指标定义修订的引用、业务计算契约、关系解析和逻辑计划构建。Common 和引擎实现不接受指标 ID、`count_distinct`／`directional_overlap` 业务操作名或 Outdoor 专用字段。
- Service 拥有发布服务、消费权限、结构化请求校验、cursor 和结果输出；排序、筛选、分页转为通用结果请求，不对指标原生查询做字符串包装。Workbench 仍只消费 Service 契约。

TiDB 上层 T2 由既有 `make test-common-tidb` 同时运行 Common Provider、Model 共享指标金样和 Service 查询测试；Model/Service 的发布持久化仍由各自 PostgreSQL 门禁验证。上层测试与 Hosted T4 分开：T2 使用受控远程响应，T4 才覆盖真实 Gateway、IAM、Meta、Standard、Model 和 Service 的发布查询生命周期。

#### 指标能力扩展影响矩阵

新增指标能力必须先判断它属于业务组合、统一语义还是引擎事实，按下表确定修改范围。不能因为新增一个业务指标就让每个引擎重新实现完整指标逻辑，也不能把某个数据库的函数名直接提升为计划语义。

| 变化类型 | 首要修改位置 | 现有引擎是否通常需要修改 | 约束 |
| --- | --- | --- | --- |
| 由现有 `scan/filter/project/join/distinct/aggregate/date_buckets` 组合出的新指标 | Model 指标契约和逻辑计划构建 | 否 | 只增加业务语义，不增加数据库原语 |
| 计划已有节点的新组合或新结果请求 | Model、`common/query/plan` 的组合校验 | 否 | 结果请求必须继续保持数据库无关 |
| 新的统一表达式或计划节点 | `common/query/plan`、`common/query/sqlcompile`、Model | 仅在方言确实不同且无法复用已有原语时 | 先定义跨引擎语义、NULL/错误/精度规则和共享一致性用例 |
| 只有部分引擎能够兑现的原生能力 | 引擎独立方言与实例能力检查 | 只修改支持该能力的引擎 | 使用独立可选能力或明确拒绝，不能静默降级为近似语义 |
| 新增 SQL 引擎 | 新引擎 Provider、目录/类型映射、实例认证和 Provider 门禁 | 不修改 Model/Service 指标逻辑 | 必须消费既有计划和编译契约 |

基础编译器接口应保持小而稳定。新增能力不得仅为方便某个指标而扩大所有 Provider 的必选方言接口；能够由已有原语表达的能力应在共享编译器中降解，确实需要新原生事实时再增加独立的可选方言能力和对应 `SupportReport` 诊断。引擎不支持某个计划时必须在 Check/Compile 阶段明确拒绝，不能生成看似可执行但语义不同的 SQL。

新增计划节点或表达式时，必须同时补充：

1. `common/query/plan` 的结构、类型和求值语义；
2. `common/query/sqlcompile` 的共享编译逻辑；
3. 至少一组跨引擎语义一致性用例，覆盖 NULL、错误传播、精度和边界日期等受影响语义；
4. 每个已认证 Provider 的 `Check`/`Compile` 门禁，不能以单个引擎通过代替通用契约；
5. 不支持该能力的 Provider 的稳定拒绝诊断。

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

逻辑计划 schema 固定为 `addp.query_plan/v1`；首个语义配置固定为 `relational_analytics_v1`，仅面向同一引擎内的表格分析。此语义配置是可执行操作及结果语义的共同契约，不是模块开关。跨引擎联邦、写入、DDL、递归、任意 UDF、窗口计算和通用优化器不在首期范围；未来需要新语义时显式扩展契约，不能由某个引擎暗加节点。

核心结构采用 Go 类型化节点及明确的 JSON 标签联合，不使用 `map[string]any`、任意函数名、原生查询片段或接口地址扩展计划。下列名字为实现必须保持的概念职责；具体字段共享已有类型时不得另造重复 DTO。

| 结构 | 必须表达的内容 |
| --- | --- |
| `Plan` | `schema_version`、`semantic_profile`、节点集合、根节点、参数声明、输出契约及断言 |
| `Node` | 唯一节点 ID、确定操作标签和唯一对应的类型化载荷；输入只能引用当前计划节点 |
| `SourceID` / `ColumnID` | 计划内的数据源与列身份，不是 Model 表／字段 ID，不是原生标识符 |
| `Expr` | 列引用、参数引用、类型化常量、布尔／比较／算术／条件／日期表达式；无 native expression 扩展口 |
| `Parameter` | 唯一名称、类型、必填、允许值等；复用既有参数值和选项语义，实际请求值不进入冻结计划 |
| `OutputContract` | 唯一字段、数据类型、可空性、必要的精度及非空唯一稳定键；复用 `common/datatype`，稳定键由 owner 与通用校验共同约束 |
| `Assertion` | 违例关系节点和通用稳定错误码；`assert_empty` 表示违例关系必须为空。引擎负责执行，不自行定义检查范围 |

Common 基础契约的具体编码如下：

- 节点、来源和列使用计划内的确定名称；列引用由 `ColumnRef{Input, Name}` 表达。名称仅允许字母／下划线开头，后续为字母、数字和下划线，最长 128 字符；物理名称不受这个逻辑名称规则限制。
- 首期标量类型为 string、bool、int、bigint、decimal、date。`Literal{Type, Text, Null}` 以文本保存精确值，decimal 使用 DECIMAL(38,18)，不经过浮点数；参数 `Allowed` 仅存这些语义值，多语言展示标签留在 owner。
- 逻辑字段复用 `datatype.FieldInfo` 的 Name、Type、Nullable、Precision、Scale，其余原生／展示／表达式注解必须为空。`StableKey` 校验字段存在、无重复且非空；数据唯一性必须由 owner 保证，必要时构造违例断言，不能将结构校验误解为已经查询并证明源数据唯一。
- `plan.Decode` 拒绝未知或大小写别名字段、重复 JSON 键和多个 JSON 文档；`Validate` 同时约束程序构造的计划。当前资源上限为 512 节点、128 层关系深度、16384 表达式、128 层表达式深度和 1 MiB JSON；参数／断言各最多 128 个，参数允许值最多 100 个，常量关系最多 1024 行。还限制程序内结构遍历的工作量，拒绝循环 Go 值。`limit` 上限 100001 是编译资源上限，实际服务策略可以更严格。
- `CanonicalJSON` / `Fingerprint` 不修改输入；规范化数值、节点集合、断言集合和允许值集合，保留有语义的参数、输出列、常量行及排序键顺序。

节点集合为 `scan`、`filter`、`project`、`join`（inner/left/cross）、`distinct`、`aggregate`、`union_all`、`constant_rows`、`date_buckets`、`sort`、`limit`。`aggregate` 提供计数与通用 `sum_decimal`；求交、分母和补零由这些操作组合，不能设计指标专用节点。条件表达式包含明确的日期转换、月桶、整数／decimal 转换和精确文本比较语义。未知操作、重复节点、悬空引用、环、超预算计划和不成立的类型推导均拒绝。

统一语义：

- string 表达式 `contains(value, substring)` 与上述 SQL 文本筛选共用语义，返回可空 bool；ResultRequest 通过同一表达式包裹原计划根节点。

- DATE 只表示日历日期，不隐含时区转换；参数范围左闭右开。月份时间桶从覆盖范围的月初生成，结果中的月桶可以早于范围起点，源数据仍严格按输入区间过滤；现有指标最多 120 个相交月份。
- `date_buckets(start, end, max_months)` 沿用指标范围校验：结束日期必须晚于开始日期，空区间、反向区间或相交月份数超过节点上限均产生求值错误，不能返回空集或截断。`max_months` 必须在 1 至 120 之间；结束日期为月初时不包含该月。日期参数或表达式在节点内求值，错误检查独立于下游过滤／分页。SQL 实现使用有界月份偏移关系；未采用的偏移必须在原生日期运算前屏蔽，不能因生成额外月份而越过 9999 年。
- `date` 与既有 DATE 常量契约一致：仅接受公历 0001-01-01 至 9999-12-31；文本必须严格为 ASCII `YYYY-MM-DD`，不能自动去空白、补零、截去时间或修正不存在的日期。NULL 传播，格式错误、无效闰日或范围外日期产生求值错误。原生日期 CAST 前须完成格式和日历合法性检查，不能依赖数据库宽松解析或警告。
- `month_start` 返回同年同月的第一天，保留日历日期语义，不隐含时区转换；输入日期错误不能变成有效月初。`add_months(date, months)` 接受整数月份偏移：尽量保留原日号，目标月不存在该日时取目标月最后一天，不保持“原日期是月末”的身份。负数表示向前移动，零保持原日期；例如 2026-01-31 加 1 月得到 2026-02-28，2026-02-28 加 1 月得到 2026-03-28。每次调用只基于其输入日期，因此连续两次加 1 月不保证等于一次加 2 月。结果必须仍在 0001-01-01 至 9999-12-31；月份范围检查须在原生偏移运算前执行，避免整数或原生日期溢出。普通 NULL 传播，但不能隐藏已求值的子表达式错误。
- 普通比较遇 NULL 得到 unknown，filter 只保留 true；`is_null` 显式判断 NULL，普通算术传播 NULL。count_rows 统计所有输入行，count_value 只计非 NULL 值；`sum_decimal` 只接受 DECIMAL(38,18) 表达式，忽略 NULL，空输入或全 NULL 结果为 NULL，非空和必须仍落入 DECIMAL(38,18) 范围，越界作为独立求值错误，不能靠原生窄化截断。distinct 将相同键中的 NULL 合并，group 将 NULL 键归为同组；去重后再 count_rows 不能被擅自替换为忽略 NULL 的 COUNT(DISTINCT)。当前指标若要求排除 NULL，应由 Model 显式构建过滤／断言。补零必须显式由连接与条件表达式表达。
- `filter` 的输出类型可收窄显式非空检查：谓词为 `not(is_null(column))`，或其位于 `and` 的合取项时，该输入列在输出中为非空。推导只作用于此过滤节点，不改写来源字段，不穿透 `or` 或其他表达式；独立质量断言仍须完整执行。
- 文本身份和集合成员精确比较，大小写与尾空格有意义；不支持此语义的来源类型或数据库条件应返回不支持，不能静默 lower/trim。sort 必须显式指定每个键的方向和 NULL 位置；文本排序使用同一确定的 UTF-8 二进制顺序，不能依赖实例默认排序规则。
- `text(value)` 沿用 Plan Literal 的规范化值表示，不承担展示格式化：string 原样保留（包括空文本、大小写和尾空格）；int/bigint 为完整十进制，无正号或多余前导零；decimal 使用普通十进制，去除小数末尾零及多余小数点，零统一为 `0`，不使用科学计数法或千位分隔；bool 为小写 `true` / `false`；DATE 为十位 `YYYY-MM-DD`。NULL 保持 NULL，已有求值错误不能被转换隐藏。数字转换不得经过浮点中转，日期格式不得依赖会话 DateStyle 或时区；展示精度／本地化应由展示层另行处理。
- `integer` 是无损转换到有符号 64 位整数：int/bigint 保持原值，decimal 只有小数部分全为零且落在 [-9223372036854775808, 9223372036854775807] 内才能转换；NULL 仍为 NULL。`2.0 → 2` 合法，`2.7`、`-2.7` 和越界值必须拒绝。首期不隐含截断或四舍五入，也不新增尚无业务需求的取整模式；未来有损取整必须由业务显式表达，不能由引擎默认 CAST 行为决定。
- 整数转换的检查发生在原生 CAST 之前。SQL 编译组件返回安全值表达式和独立违例条件；非法值的内部占位 NULL 不能被当成成功结果，编译器必须把违例条件接入同一查询的检查分支，并保留其求值范围。NULL 输入本身不是违例，已有上游违例不得因转换变成 NULL 而消失。不能只检查最终输出值，因为数据库可能已在 CAST 时改变原值。
- `case(condition, then, else)` 总是求值条件，只有条件为 true 才求值 then；false 或 NULL 求值 else。`coalesce` 从左到右求值，到第一个非 NULL 值停止。求值错误必须按这些范围组合：未选分支的错误不生效，已求值参数的错误不能被后续备选值或外层过滤消除；计算失败的内部占位 NULL 不属于可补值的业务 NULL。编译器只在完整表达式的求值范围内汇总违例，不能把未加分支条件的内部错误独立挂到节点检查上。
- 比例采用 DECIMAL(38,18)，除法明确采用至少该精度的十进制运算并以确定的舍入规则规范化输出；首期选定最终 18 位小数、最近值舍入且中点远离零。禁止经过 float64 中转；展示舍入与计算分离。溢出必须报错。
- 四则运算在每个逻辑表达式节点规范化结果：两个整数的加减乘返回有符号 bigint；含 decimal 的加减乘及所有除法返回 DECIMAL(38,18)。小数乘除按最近值、中点远离零舍入到 18 位后检查目标范围。整数加减乘不得先发生原生 bigint 溢出；有效非 NULL 操作数除以零必须报错，普通 NULL 传播仍适用（包括 NULL / 0），已有子表达式错误不能被 NULL 传播隐藏。
- 原生算术组件必须使用精确十进制中间值，不能依赖会话默认除法精度。有限精度实现可使用放大后的整数、拆分乘积和精确余数校正；余数决定最终舍入，近似商只能作为候选值。工作精度上限属于原生编译策略，不进入 Plan 或指标模块；不满足该策略要求的引擎应使用自己的已认证实现或明确拒绝。
- 约束检查与结果计算必须处于同一可靠的一致性视图。分页、投影和结果过滤不得裁剪或跳过原计划断言。首期原生编译产物只允许一条只读查询；无法在该边界兑现约束的实现明确拒绝，不通过多次独立查询拼出结果。
- 参数只作为值绑定，源路径、字段名与操作不得由用户字符串参数提供。实际值在既有 Query Provider 内只绑定一次。

#### 契约二：编译接口与物理来源

`common/engine/plugin/analytical.go` 定义以下接口；不绑定 SQL 方言名称，也不要求上层持有具体实现结构体：

```go
type AnalyticalCompilerProvider interface {
    QueryRuntimeProvider
    AnalyticalCompiler() AnalyticalCompiler
}

type AnalyticalCompiler interface {
    Identity() CompilerIdentity
    Check(CompileRequest) (SupportReport, error)
    Compile(CompileRequest) (CompiledQuery, error)
}
```

`CompileRequest` 包含 Plan、完整 SourceBindings 和无凭据的实例能力条件。`SourceBinding` 将 SourceID 映射到当前 engine_id 的完整 `EngineCatalogPath` leaf 与列路径／类型；Catalog root、层级和原生名称通过引擎目录模型验证，不能限制为一层 namespace 加表名，也不能回退到连接默认数据库。它不包含凭据、数据行或任意 SQL。首期每个 binding 的 engine_id 必须与计划包目标相同。

具体绑定复用 `ColumnBinding{Column, Field datatype.FieldInfo}`：Column 是计划列身份，Field.Path 是来源内部完整列路径且最后一段等于 Field.Name；同时保留 Type、NativeType、Nullable 和必要的长度／精度事实，禁止混入描述、默认表达式和业务身份。Common 检查来源／列完整对应、同引擎、显式 root 和非空路径；目录是否为合法 leaf、原生类型是否兑现语义，仍由当前引擎 Check/Compile 按目录模型验证，不能把通用结构检查当作原生认证。

物理扫描通过编译器内部的 ScanDialect 接入关系 DAG：Common 校验完整 CompileRequest 并按逻辑字段顺序匹配 SourceBinding，原生实现负责引用完整目录路径、验证原生字段类型并产生安全列值与违例条件。SQL 引用仅来自已校验绑定与编译器生成的别名，不接受 owner SQL。所有节点的逻辑列名也须符合当前引擎的标识符长度与名称唯一性限制，不能依赖数据库截断或忽略大小写来消歧。

首批原生类型采用明确子集：PG 的 smallint/integer、bigint、boolean、text/character varying、受限 numeric 和 date；MySQL 的有符号整数、tinyint(1) 布尔、varchar/各 text、受限 decimal 和 date。Decimal 的声明整数位不得超过 20、小数位不得超过 18，绑定精度必须与原生声明一致；无精度 numeric、浮点、定长 CHAR、unsigned、binary、timestamp、数组、JSON 和自定义类型暂不支持。tinyint(1) 仅允许 0/1/NULL，不将任意非零数当 true；日期范围与公历合法性、PG numeric NaN 等数据违例通过扫描节点的 EvaluationCheck 拦截，不能被后续过滤或聚合隐藏。MySQL 文本显式转换为 utf8mb4；PG 文本实现以 UTF-8 数据库为认证前提，正式实例能力注册时必须验证该前提。类型检查只证明当前提供的绑定事实符合编译条件，不替代执行前来源漂移核验、权限与数据保护；生产能力仍须独立完成实例认证后才可启用。

原生 `analytical_instance.go` 提供同一连接／事务上的实例条件认证，复用 `query/sqlcompile/instance_probe.go` 的固定只读语义探测；首批限制与错误分类见能力声明规范 4.1.1。该认证原语由原生事务前置校验与 InstanceCapabilitiesResolver 共用；静态模板不声明支持，实例刷新通过认证后才投影 analytical 能力。

分析 SQL 的执行前置校验归原生 `AnalyticalSQLExecutionValidator`，复用既有 SQL PreparedQuery / ExecuteSQLWithConnectionPool，不增加执行入口。CompiledQuery 保存不可变 SourceBindings，执行桥接仅在已校验编译请求中写入私有标记；共享执行层使用显式 READ COMMITTED 只读事务，在执行数据查询前调用原生校验。结构锁持续至事务结束；业务结果与 EvaluationCheck／Assertion 仍在同一条查询的快照内计算。

PG 通过 ACCESS SHARE 锁防止表结构变更，首期只接受无继承／分区、无 RLS 的普通 heap 表；MySQL 通过零行 SELECT 获得事务内 metadata lock，只接受 InnoDB BASE TABLE。按确定顺序锁定全部来源后，认证当前实例并复用原生列目录读取，比对绑定字段名称／路径／类型／NativeType／nullable／精度；绑定字段被删除或改变返回 ErrAnalyticalPlanChanged，不能自动换用新结构。未参与绑定的新增字段不影响计划。视图、外部表及尚未验证的来源结构返回不支持；目录读取和权限错误保留错误。正式编译器与实例能力解析复用该执行边界；Model/Service 仍须整体切换中立计划并删除旧路径。

`AnalyticalInstance` 只向编译请求传递 EngineID 和已经收敛的 `AnalyticalCapability`，不传递连接信息或实例配置自由字典。定义该类型不等于已在 System 的能力响应中启用它；生产能力投影须与编译实现及真实数据库认证一起接入。

`CompilerIdentity` 由实现 ID 和编译实现版本组成，不是运行时 Provider 指针；现有唯一插件注册表通过当前引擎返回接口。Check 不执行数据面查询，区分 `supported=false` 的已知能力限制与校验／内部错误，返回稳定 code、可选的 node_id、operation、source_id 和 column_id，禁止将原生 SQL、物理路径或凭据放入诊断。`source_id`、`column_id` 只引用计划内的逻辑身份；有列身份时必须同时有来源身份。Compile 必须自行再次校验请求，不依赖调用方已调用 Check。关系型共享编译器在能够确定时返回 `unsupported_plan_node` 及被拒绝节点的操作名；节点输出字段的引擎标识符约束也在确定的节点遍历中校验并归因到该节点，不得因 map 遍历顺序产生不同诊断。扫描拒绝应进一步区分 `unsupported_source_path`、`unsupported_source_column` 与 `unsupported_source_field_type`，并指出扫描节点及可确定的来源／列。无法归因到单个节点时才返回请求级诊断。

`CompiledQuery` 由通用执行层消费，包含可转换为既有 QueryRequest 的原生语言与查询模板、预期输出契约、编译器身份和确定性指纹。它是运行时派生物，不替代 Model 业务定义、不授予执行权限、不接受调用方改写。编译器是无连接、无请求值、确定性的实现；类型和错误规范化由实际 Query Provider 按预期输出契约完成。不得为分析查询新建第二个 Execute 接口或绕开 PreparedQuery 状态机。

首期编译结果统一采用内部检查记录协议，由 Query Provider 消费，owner 不解析：

- `AnalyticalResultLayout` 从规范化计划确定控制列名，避开业务输出列；结果列顺序为原输出字段加控制列。控制值 `data` 表示业务行，`complete` 表示完整查询结果结束标记，每个断言还必须恰好返回一条 `ok:<index>` 或 `fail:<index>`（index 为按 code、violation 排序后的 1 起始断言序号，允许多个检查共用错误码） 记录。控制记录的业务字段全部为 NULL。即使没有业务行也必须返回完整标记和所有断言记录；缺失、重复、未知记录或不匹配的列结构均报错，不返回部分结果。
- 原生表达式的求值失败通过编译产物内的 `EvaluationCheck{Node, Code}` 表达，绑定已有计划节点；它是编译器从运算语义派生的检查，不写入 owner 的业务断言或冻结 Plan。检查按 node、code 排序，生成独立的 `eval_ok:<index>`／`eval_fail:<index>` 记录，纳入编译产物指纹，必须完整且唯一。执行层先消费全部检查，再规范化业务值；求值失败返回稳定节点和错误码，不将内部 NULL 占位当成合法结果。表达式的错误条件须保留其逻辑求值范围，后续过滤或分页不能掩盖已经求值的错误。
- 原生编译器负责在同一条只读查询中组合结果根和断言分支；排序、过滤与 limit 仅作用于业务根。不能把检查仅附着于业务行，也不能通过多条查询补查。该协议证明记录完整性；断言 SQL 的正确性及一致性仍必须经真实数据库认证。
- `CompiledQuery.QueryRequest` 只接收声明过的类型化参数和超时，生成绑定编译产物的不可变内部上下文。SQL Prepare 校验模板、语言、目标引擎和编译器身份没有改变，禁止外层 Limit/Offset、Describe、Spatial 和调用方位置参数；值在既有绑定处转换一次。分析查询暂不开放流式消费，避免检查未结束前输出业务行。
- 既有 SQL PreparedQuery 在 Execute 返回前消费全部检查记录并按逻辑输出类型规范化结果；保留原生 Provider 的完整读取集合。内部控制列上的输出血缘转为无业务输出路径的 derived 依赖，不能移除其源或伪造直接映射。整数保持整数，decimal 保持精确十进制文本，DATE 保持日历日期，拒绝浮点中转、超精度值和违反非空契约的结果。

`common/query/sqlcompile/result.go` 已提供结果根与断言关系的统一组合组件，使用 `ResultDialect` 注入类型化 NULL 和排序语法；`relations.go` 已实现关系 DAG 渲染与求值范围检查，`scan` 通过原生 ScanDialect 接入完整绑定，`date_buckets` 通过有界月份偏移与独立范围检查生成相交月份；原生来源认证已接入执行事务；PG/MySQL 正式 AnalyticalCompilerProvider 通过共享 RelationalCompiler 组合原生组件，各自维护编译器 Identity，真实门禁直接使用正式 Provider，原 RelationalFixtureCompiler 与测试 Provider 包装已删除。该组件及普通单元测试由 Common `./...` 自动发现，PostgreSQL 真实结果验证纳入既有 `make test-common-postgres` 与 T2 作业。

关系 DAG 编译按依赖顺序生成确定命名的关系，不依赖输入节点数组顺序；共享输入只定义一次。投影与过滤的求值检查覆盖该节点的输入关系，聚合检查覆盖分组前输入，连接条件检查覆盖左右输入的候选配对；后续过滤或限行不能移除这些检查。分支内部的 CASE/COALESCE 仍决定表达式的实际求值范围。检查按实际求值节点定位，不假定某个固定节点名。

排序在过滤与限行后保留；投影仅在完整保留排序列的直接映射时传播排序，若无法保留则明确返回不支持，不能静默丢弃显式排序；连接／聚合／合并／去重不继承输入顺序。SQL 编译器对缺少可继承显式排序的 limit 明确返回不支持，不依赖数据库物理行序选择结果；需要确定分页时，调用方必须提供包含稳定键的完整排序。分组与去重对文本使用精确比较键，输出仍为原逻辑文本类型，不能依赖默认排序规则或将二进制中间键暴露为业务字段。尚未实现的节点明确拒绝，不回退到固定测试计划或拼接原生片段。

通用表达式编译入口 `sqlcompile.CompileExpression` 先调用 `plan.AnalyzeExpression` 校验形状、作用域、参数声明与类型；后者与完整 Plan 校验复用同一语义实现。原生表达式作用域只保存逻辑列到已绑定关系别名／列名的映射，标识符由引擎引用，不接受 SQL 片段。类型化参数保留命名占位符，常量使用引擎的安全编码；文字比较必须明确采用精确语义，不能继承实例默认排序规则。布尔 AND/OR、比较与一元判断保留操作数已求值的错误，条件求值范围只由 CASE/COALESCE 表达。尚未实现的合法运算返回不支持，不能回退或原样拼接操作名。

公共 SQL 组件按通用计划操作分派；引擎差异通过接口组合、渲染策略或对应编译器覆盖提供。不得以可注入 raw SQL 节点绕过中立计划，也不得新增中央 `engine_type` switch 来启用后续引擎。仅改几个函数名不足以认证引擎，必须验证路径、NULL、日期、精度、读取集合、输出血缘和一致性。

#### 契约三：发布计划包与执行

通用计划包 schema 固定为 `addp.analytical_plan/v1`，由 `AnalyticalPlanPackage` 表达并包含 Plan、SourceBindings、目标 engine_id、CompilerIdentity 及 package_hash。计划输出契约只在 Plan 内有一份事实；前端和 Service DTO 需要的参数／输出摘要只能从中投影。Model 在 owner 外壳中保存实现身份、实现修订、定义修订和 owner dependency_hash，不能把这些指标身份下沉到 Common 计划。

发布冻结中立计划包；原生查询由精确版本编译器从计划包派生，不把冻结 SQL 作为指标计算的第二份事实。`package_hash` 覆盖 schema、语义配置、规范化计划、来源绑定、目标和编译器身份。节点／来源 ID 必须确定性生成；对象键与无语义集合按规范排序，参数、输出、排序键等有语义顺序的数组保留顺序；日期、十进制和类型化常量使用无精度损失的规范表示。描述、显示名称、时间戳和实际参数值不进入计算指纹；owner 独立维护它们的展示或消费契约版本。参数允许值等执行约束必须入 hash，不能作为纯展示文字排除。

Common 的 `NewAnalyticalPlanPackage` 在通用校验和编译器 Check 通过后深拷贝并规范化计划包。`package_hash` 的计算方式为：将该字段置为空字符串，对规范化包的 JSON 编码计算 SHA-256，输出小写十六进制；该字段不是签名或授权凭据。`Verify` 检查 hash、目标实例及精确编译器身份，再检查当前实例能力。`CompiledQuery` 的内容通过只读访问方法提供，输出字段返回副本；它仍不能替代实际 Provider 的 ReadSet、OutputLineage 或执行授权。

源定义、字段类型、列路径、关联、语义配置或编译实现变化必须拒绝原发布依赖。不同进程必须校验冻结的 CompilerIdentity 与本地可用实现完全相符；不能自动替换为“最新可用编译器”，不为旧编译版本保留旁路实现。变更通过保存新草稿、发布新实现修订、显式服务重绑和应用新修订完成；更新显示文字是否影响消费契约仍遵守 owner 既有规则。

执行顺序固定如下：

1. owner 校验租户、用户权限、服务与实现的精确发布状态，并获取 System 当前实例状态与能力；远程校验在本地行锁之前完成，本地引用与版本在事务内复核。
2. 通用层校验冻结包、hash、编译器身份和实例能力。已有引用失效或实例不可用时拒绝，不自动换引擎。
3. Service 只把已验证的结果字段选择、类型化过滤、稳定排序及 keyset 边界转换为通用 ResultRequest；Common 以结果过滤、keyset 边界、稳定排序、limit+1 和输出投影的确定顺序包装根节点，内部保留生成 cursor 所需的稳定键，原始计划与断言保持不变。结果过滤和 keyset 字面值同样使用声明的运行时参数引用，不注入查询文本，不写入冻结计划包。
4. ResultRequest 使用既有 cursor/keyset 语义和 `limit + 1`，不恢复 offset/page。cursor 的加密、版本绑定与审计仍由 Service 负责，编译器不解析 token、不见令牌密钥。任何结果操作不被支持时明确拒绝，禁止拉回全量数据在 Service 中排序或分页。
5. 引擎编译器编译有效计划，公共桥接生成 QueryRequest；一次性 PreparedQuery 冻结原生请求、参数和 Provider 解析结果。执行期完整 ReadSet／OutputLineage 仍由实际 Provider 证明，不能把 SourceBindings 当作已授权读取集合。
6. 既有授权及数据保护门禁通过后才能 Execute；结果按类型契约规范化后继续走既有保护与协议输出。聚合来源受保护且无法证明允许输出时仍拒绝。

`query/plan.ResultRequest` 仅包含输出字段选择、类型化结果过滤、排序、已解码的 keyset 边界和行数上限。`ApplyResultRequest` 深拷贝原计划，保留原节点和断言，生成独立的结果节点；稳定键自动补入排序及隐藏输出。沿用 Service 的首期约束：排序字段必须为非空标量，cursor 值与完整有效排序逐一对应。过滤支持标量比较、IN、NULL 判断与有界布尔组合；模式匹配及空间运算未纳入当前中立配置，明确拒绝。过滤和 cursor 字面值转换为不与原参数冲突的新增参数，返回独立绑定值，不进入冻结计划包或原生 SQL 模板。

新增分析能力沿现有公开 API 返回错误：非法结构或明确不支持的计划使用 400 与稳定领域码；发布、依赖或编译版本变化使用 409；依赖服务不可用使用 503。其他认证、授权和资源错误沿现有 API 规范，不把“引擎不支持”伪装为空数据成功。数据断言失败使用既有执行失败分类并携带通用断言码，不返回部分指标结果。

#### 版本、扩展与验证边界

Plan schema、语义配置、CompilerIdentity、Model 修订和 Service 消费版本具有不同职责，不能合并成单个递增数字。新增引擎只实现既有契约时不升级 Plan schema，也不改 owner；新增业务计算语义才扩展 Plan 与 owner 构建逻辑。契约版本只用于明确匹配与失败，不作为保留旧技术路线的理由。

新增引擎必须通过共享语义用例与真实数据库门禁后才声明能力。第三方言测试实现只用于证明公开接口、目录层级和物理语法可替换，不进入生产注册或 capabilities。替换必须删除封闭 AnalyticalDialect、ResolveAnalyticalSQLDialect、Model 指标 SQL 拼接和 Service 指标 SQL 包装；普通用户 SQL 查询来源继续使用既有查询能力，不属于被删除的指标旧路线。

### GraphQueryProvider

图查询不属于普通查询的一个返回格式变体。图查询使用独立 `GraphQueryProvider`，返回 `GraphQueryResult`，面向 Graph 模块、图可视化和图算法等需要节点 / 关系结构的调用方。Neo4j 可同时实现 `QueryRuntimeProvider` 和 `GraphQueryProvider`：前者用于普通 Cypher 表格结果和 Manager 预览兜底，后者用于图结构结果。图结构摘要由 `EngineCatalogFactsProvider` 的 `EngineCatalogFacts.Graph` 提供，图样本由 `GraphSampleProvider` 或 `GraphQueryProvider` 提供。

```go
type GraphQueryProvider interface {
    EnginePlugin
    ExecuteGraphQuery(ctx context.Context, connInfo ConnectionInfo, cypher string, opts QueryOptions) (*GraphQueryResult, error)
}
```

GORM、database/sql、Mongo driver、Neo4j driver、S3 client 都是实现 helper，不是领域主接口。

### Runtime Provider

工作流、脚本和 AI 推理运行时使用独立 provider：

- `WorkflowRuntimeProvider`：工作流端点、算子描述发现、工作流执行。`ListOperators()` 返回 `OperatorDescriptor`，其中参数和输出端口分别使用 `ParameterDescriptor` / `OutputPortDescriptor`；这些结构只描述运行时算子接口，不是 Meta 模块元数据。
- `ScriptRuntimeProvider`：Notebook/脚本受控运行端点。`ScriptSession.Info` 返回运行描述信息，例如 mode、language；它不是 catalog facts，也不是调用方 hints。
- `ScriptRuntimeProvider` 在 `compute.script.interactive=true` 时还必须提供标准交互会话控制面。控制面负责创建、关闭有明确 TTL 的隔离会话；它返回的是服务间代理目标，不是浏览器可直接访问的共享 Lab URL。
- `InferenceRuntimeProvider`：统一 AI 推理数据面，只提供 `chat`、`embedding`、`rerank` 标准操作；Provider Connection、Model Deployment、Model Profile、凭据和厂商协议适配归 Inference owner，不进入 Engine Plugin 或 System。

`ScriptRuntimeProvider` 的上层消费必须先从 System 获取目标 Engine Instance 的 Runtime Descriptor，再以该 Descriptor 构造的非敏感连接信息调用 `OpenSession()`。Develop Notebook 任务使用 `execution_config.engine_id` 保存实例绑定；上传、Kernel 发现和执行都使用同一个绑定实例，不接受执行时临时覆盖。

```go
type ScriptRuntimeProvider interface {
    EnginePlugin
    RuntimeEndpoint(ctx context.Context, connInfo ConnectionInfo) (string, error)
    OpenSession(ctx context.Context, connInfo ConnectionInfo, req ScriptSessionRequest) (*ScriptSession, error)
}

type InferenceRuntimeProvider interface {
    EnginePlugin
    ResolveProfile(ctx context.Context, connInfo ConnectionInfo, req inference.ResolveProfileRequest) (*inference.ResolveProfileResponse, error)
    Chat(ctx context.Context, connInfo ConnectionInfo, req inference.ChatRequest) (*inference.ChatResponse, error)
    Embed(ctx context.Context, connInfo ConnectionInfo, req inference.EmbeddingRequest) (*inference.EmbeddingResponse, error)
    Rerank(ctx context.Context, connInfo ConnectionInfo, req inference.RerankRequest) (*inference.RerankResponse, error)
}
```

`ScriptSession.Endpoint` 是受控运行 API 的服务端调用地址，不是返回给浏览器的共享交互入口。调用方必须使用自身租户 Service Access Token 调用该端点。引擎健康检查由 System 负责；消费模块不得再维护固定运行时 URL 或专用健康代理。

Provider 会话、交互 Session 与排队执行资格分别判断。当前 Jupyter 的 `OpenSession()` 只返回 Runtime endpoint，不创建交互 Session，也不签发排队运行授权；绑定、重绑与历史快照约束见[Notebook 绑定边界](../concepts/addp引擎体系图.md#develop-notebook-引擎绑定边界)。

一次性 Notebook（`script`）当前仍拒绝排队派发；执行错误、待接入的运行授权及失联边界统一见[任务契约](tasks/模块任务契约.md#develop-执行监督与授权)，不能由 `OpenSession()` 成功或接口存在推定派发已开放。

`InferenceRuntimeProvider` 的调用方必须先从 System Runtime Descriptor 精确解析唯一 active 且声明 `compute.inference.supported=true` 的 Runtime，再使用调用方自身 Tenant Service Access Token 调用 `addp.inference/v1`。调用方不得维护 `INFERENCE_URL`、按默认端口拼接地址或在多个候选中自动选择。第一版只允许一个平台内置 Inference Runtime；多实例能力必须在引入显式绑定后整体切换。

协议、资源授权与凭据规则以 [AI 推理契约](<addp AI推理接口规范.md>)为准；场景分工见[调用方边界](<addp AI推理接口规范.md#七调用方边界>)，验收按[验证要求](<addp AI推理接口规范.md#九验证要求>)逐项记录，受控上游测试不代替真实厂商调用。

交互会话标准控制面为 `POST /api/interactive-sessions` 和 `DELETE /api/interactive-sessions/{session_id}`。请求/响应使用 `InteractiveScriptSessionRequest` 和 `InteractiveScriptSession` 强类型契约。会话必须绑定 `tenant_id`、owner task、发起 User、kernel、外部代理 base path 和到期时间。

Runtime 只接受调用模块的 Tenant Service Access Token 创建或关闭会话；会话端点只能由 owner 模块反向代理消费。浏览器不得获得 Runtime host、端口、Jupyter token 或 Service Access Token。

Runtime 必须在正常关闭和 TTL 清理时保存 Notebook 并终止 kernel/process；owner 模块重启后，已有浏览器会话必须失效，不能恢复成无主共享会话。

交互 Session 不进入上述执行队列；Session 授权与逐次只读数据访问的 Execution Authorization 分工、撤销和到期规则统一见[会话授权规范](addp授权上下文规范.md#53-notebook-会话授权)。Runtime 的独有行为、确定性覆盖与未完成项见 [Jupyter 说明](../../engines/jupyter/README.md#4-交互会话控制面)及[验证边界](../../engines/jupyter/README.md#验证)；本节接口契约和局部门禁不代表真实队列派发、撤权闭环或跨模块 Notebook T4 已通过。

---

## 四、接口组合

Workflow Runtime 的直接存储接入由 `compute.workflow.storage_access.read_engine_types / write_engine_types` 统一声明，详见引擎能力声明规范。System 保存实例声明并通过 Runtime Descriptor 投影；Develop 不在算子适配器中重复维护名单。受控 access-plan 路径保持 Provider 能力校验，未声明直接接入不表示支持任意存储。

| 引擎 | 推荐接口组合 |
| --- | --- |
| PostgreSQL | 通用 tabular 组合 + `QueryReadSessionProvider` + `BoundedWatermarkReadProvider` + `TableUpsertProvider` + `PartitionedTableChangeApplyProvider` |
| MySQL | 通用 tabular 组合 + `BoundedWatermarkReadProvider` + `TableUpsertProvider` + `PartitionedTableChangeApplyProvider` |
| OceanBase（MySQL 模式） | 非空间通用 tabular 组合 + `BoundedWatermarkReadProvider` + `TableUpsertProvider` |
| openGauss | 非空间通用 tabular 组合 + `QueryReadSessionProvider` + `BoundedWatermarkReadProvider` + `TableUpsertProvider` |
| TiDB | 非空间通用 tabular 组合 + `AnalyticalCompilerProvider` + `AnalyticalSQLExecutionValidator` + `BoundedWatermarkReadProvider` + `TableUpsertProvider` |
| Oracle | 通用 tabular 组合 + `SpatialFeatureReadProvider` + `PartitionedTableChangeApplyProvider`；普通 Store 不声明 CDC |
| Doris / ClickHouse | 非空间通用 tabular 组合；不声明 `BoundedWatermarkReadProvider`、`TableUpsertProvider` 或 CDC |
| Business Spark | `EnginePlugin` + `ConnectionSpecProvider`；Standalone 计算目标，无 Storage／Catalog／Table Session；FederatedQueryRuntimeProvider 委托内置 Runtime；不恢复 Thrift 查询 Provider |
| Redis | `EnginePlugin` + `ConnectionSpecProvider` + Catalog Model/Catalog/Facts + `KeyValueReadableProvider`；`key_value` 存储族，模型为 `server -> keyspace`，不实现表、记录集合或 Query Provider。认证后的 HELLO 必须报告 standalone 模式，再执行 SELECT 与 DBSIZE。 |
| MongoDB | `EnginePlugin` + `EngineCatalogModelProvider` + `EngineCatalogProvider` + `EngineCatalogFactsProvider` + `DynamicSchemaSamplingProvider` + `RecordReadSessionProvider` + `EncodedRecordReadSessionProvider` + `QueryRuntimeProvider` + `QueryReadSessionProvider` |
| Neo4j | `EnginePlugin` + `EngineCatalogModelProvider` + `EngineCatalogProvider` + `EngineCatalogFactsProvider` + `GraphSampleProvider` + `QueryRuntimeProvider` + `GraphQueryProvider` |
| MinIO / S3 | `EnginePlugin` + `EngineCatalogModelProvider` + `EngineCatalogProvider` + `EngineCatalogFactsProvider` + `ContentReadableProvider` + `RangeReadableProvider` + `ContentWritableProvider` + `ResourceDeleteProvider` |
| NFS | `EnginePlugin` + `EngineCatalogModelProvider` + `EngineCatalogProvider` + `EngineCatalogFactsProvider` + `ContentReadableProvider` + `RangeReadableProvider` + `ContentWritableProvider` + `ResourceDeleteProvider` |
| Kafka | `EnginePlugin` + `EngineCatalogModelProvider` + `EngineCatalogProvider` + `EngineCatalogFactsProvider` + `ChangeStreamReaderProvider` |
| 任意 `addp.workflow/v1` Runtime | System Engine Instance + Common 通用 `HTTPWorkflowRuntimeProvider`；不按 Runtime `engine_type` 编译独立插件 |
| DuckDB | `EnginePlugin` + `FederatedQueryRuntimeProvider` |
| Jupyter | `EnginePlugin` + `ScriptRuntimeProvider`，并声明 `compute.script.interactive=true` |
| ADDP Inference Runtime | `EnginePlugin` + `InferenceRuntimeProvider`，并声明 `compute.inference.supported=true` |

---

## 五、上层消费规则

- System：通过 `EnginePlugin` 做注册、连接测试、连接信息校验和能力声明刷新；通过 `EngineCatalogProvider.ListChildren()` 对外提供实时 catalog 浏览控制面 API：`POST /api/v1/system/engines/:id/catalog/children`。System 必须先完成自身 Infra 初始化并进入就绪状态，再异步逐实例巡检；零个 Engine Instance 或任一实例离线不得影响 System 启动。
- Meta：使用 `EngineCatalogProvider` 扫描目录并落库，使用 `EngineCatalogFactsProvider` / `DynamicSchemaSamplingProvider` 获取 catalog leaf facts；扫描编排必须先读取 `EngineCatalogModelSpec`，再结合 provider 组合选择 catalog scan strategy。`engine_family` 只能作为粗分类或展示字段，不能单独决定 namespace 术语、leaf 术语、扫描层级和内容读取方式。公开 API 应聚焦扫描后元数据快照，不再新增实时浏览公共接口。
- Meta 扫描 API 和任务参数中的路径型目标统一命名为 `catalog_paths`。它表示引擎 catalog model 下的路径。
- Manager：使用 Meta 树构建探查树；预览由 Manager 自身 preview provider / composer 组合完成。结构化数据优先消费 `BatchReadableProvider` 或只读 sample query；graph 预览优先消费 `type_info.graph` / `EngineCatalogFactsProvider` 得到 schema 视图，并通过 `GraphSampleProvider` 或 `GraphQueryProvider` 获取轻量子图样本；对象/文件优先消费 `ContentReadableProvider` 并结合格式解析。
- Develop：使用 `QueryRuntimeProvider`、`WorkflowRuntimeProvider`、`ScriptRuntimeProvider`；Notebook 绑定、会话、当前派发限制与验证范围统一见 [Runtime Provider](#runtime-provider)；Notebook Native Engine Facade 只在 `common-python` 把原生方法编译为 `EngineCatalogProvider.ListChildren` / `EngineCatalogFactsProvider.DescribeEngineCatalogFacts`，不得反向新增 PostgreSQL、MongoDB、MinIO 等专用后端接口；图结构展示入口使用 `EngineCatalogFactsProvider` / `GraphQueryProvider`。
- Agent、Copilot、Manager：统一消费 `InferenceRuntimeProvider`，端点发现、认证与验证要求见 [Runtime Provider](#runtime-provider)；业务场景绑定仍归各 owner，不能把 Runtime 端点、厂商协议或凭据保存到调用方配置。
- Service：发布普通查询服务时使用 query runtime 和 Meta item/spatial 元数据；图查询服务使用 `GraphQueryProvider`。图查询服务的易用向导应消费 graph item 的 `type_info.graph.node_shapes`，不得再从 Meta 树读取 Neo4j label item。
- Transfer：使用 source / target endpoint 生成执行计划。snapshot native table 读写消费 `TableReadSessionProvider`、`BatchReadableProvider`、`TableWritePreparer`、`TableWriteSessionProvider`、`BatchWritableProvider`；动态 schema collection 原始记录导出消费 `EncodedRecordReadSessionProvider`，不得先经过预览 record map 或 table pipeline；只读原生查询 source 消费 `QueryReadSessionProvider`，不得使用有界 `QueryRuntimeProvider` 预览结果冒充全量；watermark bounded incremental 必须消费 `BoundedWatermarkReadProvider` 和幂等 `TableUpsertProvider`；encoded file/object 读写先通过 engine content provider 和 `common/engine/contentadapter` 构造 `common/contentio` 抽象，再交给 `common/format` provider。高吞吐数据搬运优先消费 batch / session / content stream 能力。
- Transfer continuous runtime：业务 Kafka source 必须消费 `ChangeStreamReaderProvider`，由 Transfer adapter 生成 ChangeEvent 并通过 ChangeApplyWriter 组合目标 Provider。目标必须声明原子、单调且覆盖所需 operation 的 `PartitionedTableChangeApplyProvider`；当前 PostgreSQL 与 MySQL 实现该 Provider。Infra Kafka 连接来自 ADDP infra 配置，不注册 System Engine，但复用同一 Kafka reader/client 底层实现。

所有上层模块 Backend 与附属 Worker 都必须支持零 Engine Instance 启动。具体请求或 execution 引用的实例不存在、不可用或能力不匹配时，只失败该请求或 execution；Worker 不得退出，Backend readiness 不得降级。模块自身必需 Infra 不属于 Engine Instance，仍按各模块部署契约管理。

面向用户新建绑定或发起功能选择的业务接口，必须返回已在 System 注册、`lifecycle_state=active` 且匹配目标 capability 的 Engine 选择项，并携带 `connection_status`。选择器不得隐藏离线、未知或检测中的相关实例，而应展示并禁选；只有 `connection_status=online` 的选择项才可建立新绑定或发起使用。System 引擎管理清单继续展示全部可见实例；已有任务或配置的旧绑定必须保留展示并标记不可用，不得静默清空或自动替换。候选状态不能替代执行期按具体 Engine Instance 重新校验。

### Engine Catalog 错误契约

`EngineCatalogProvider` 和 `EngineCatalogFactsProvider` 必须通过 `common/engine/plugin` 的类型化 `EngineCatalogError` 表达调用方需要稳定判断的失败类别；System、Develop 和 Python SDK 不得解析 driver 或 Provider 错误文本。统一类别为：

| 类别 | 语义 | HTTP 映射 |
| --- | --- | --- |
| `invalid_path` | `EngineCatalogPath` 版本、Engine ID、层级或 segment 不合法 | 400 |
| `not_found` | 已确认的 Engine 原生 branch / leaf 不存在 | 404 |
| `unsupported` | 当前 capabilities、Engine Catalog Model 或 Provider 不支持请求操作 | 422 |
| `unavailable` | Engine 连接暂时不可建立或当前不可服务 | 503 |

`context.DeadlineExceeded` / `context.Canceled` 保留标准 Go 因果链，由最外层按端到端 deadline 映射为 504 或客户端取消；未知错误统一保留为 Provider failure，不得猜测成 not found 或 unavailable。各插件必须在能够理解原生 driver 语义的边界完成类型化包装，并保留 `errors.Is` / `errors.As` 因果链；用户响应不得暴露 DSN、凭据、host、driver 原始错误或查询文本。

---

## 六、禁止事项

- 不得在上层模块直接依赖旧 `ListXXX` 接口。
- 不得因为 Notebook Facade 使用 `schemas()`、`tables()`、`collections()` 等原生方法，就把同名方法加入 Engine Plugin、System 或 Develop 公共契约。
- 不得把所有目录层级统一硬编码为 schema/table。
- 不得把 Kafka topic / partition 伪装为 table batch、对象内容流或固定 partition ResourceLocator。
- 不得把对象存储当作 POSIX 文件系统建模。
- 不得让插件返回 JSON 字符串形式的 capabilities。
- 不得让非 DSN 引擎返回 JSON 字符串冒充 connection string。
- 不得在 capabilities 中保存任务级运行参数。
- 不得在 `EngineCatalogProvider` / `EngineCatalogFactsProvider` 中执行写入、DDL、统计刷新等有外部副作用的操作；连接测试也必须保持只读。
- 不得按 Provider 或 driver 错误字符串推断 Engine Catalog HTTP 状态码、`error_code` 或 SDK 异常类型。

## 文档记录集合的统一读取与 Elasticsearch 首版

MongoDB collection 与 Elasticsearch index 均通过 `RecordReadSessionProvider` 提供记录读取；Manager 的文档集合预览按结构化 EngineCatalogPath 打开会话、有限读取并关闭，不拼接 MQL/Query DSL，不改写引擎连接信息。协议解析、原生游标与数据转换由插件拥有。

Elasticsearch 独立插件使用 `service -> index` Catalog Model、Catalog/Facts、RecordReadSession 和 QueryRuntimeProvider。Mapping 字段写入 TableInfo，Native 保留紧凑映射事实；QueryAnalysis 的结构覆盖保持 unknown，不能把 Mapping 等同于完整 `_source` schema。查询语言为 `es_dsl`，首版固定一个具体索引与受控的只读 JSON 查询子集：match_all、term、字面量数组 terms、range、exists、match、bool；支持有限排序与 `_source` 字段选择。脚本、terms lookup、跨索引、聚合、用户提供 PIT/游标及未知节点明确拒绝。

PreparedQuery 冻结同一请求，提供读取集合、输出血缘及一次性执行；PIT 与 search_after 由 Provider 持有并在结束、失败或取消时关闭。返回超时、分片失败及未完成读取不能伪装成完整成功。原生数值使用保留精度的 JSON 解析，缺失字段不填成 null。

Meta 的 direct-leaf 扫描按 Catalog/Facts capability 读取声明的字段事实并落库；没有字段事实能力的直接叶子继续只记录目录。不得按 Elasticsearch 类型增加扫描分支。

ES 文档解码使用 `UseNumber`。超出 JavaScript 安全整数范围的整数在记录输出中使用十进制字符串，避免查询结果持久化和浏览器解析造成精度损失；Mapping 中仍保留其原生数值类型。JSON 查询格式化必须保留原始数值词法。

ES PIT 打开前后核对具体索引的原生 `index.uuid`，并核对每条命中的 `_index`，防止索引在解析与读取之间被删除、替换为别名后读取其他索引。原生 UUID 仅作为读取一致性检查，不改变 ADDP 的路径身份和指纹算法。

Mapping 不声明 `_source` 字段的单值/数组基数，`nested` 也不直接视为完整数组结构证明。首版字段保护复用现有结构指纹校验；不能由 Mapping 证明的数组组件、未映射字段及运行时结构不匹配继续按既有保护门禁拒绝，不能借采样或猜测绕过。

`PreparedGraphQueryProvider.PrepareGraphQuery` 返回 `PreparedGraphQuery`，共享 `QueryReadPlan` 的 Analysis / EngineReadScope / ReadSet，并由一次性的 `ExecuteGraph` 返回原有 GraphQueryResult。Develop 正式图查询和共享只读图桥接只执行该计划；原有一般 GraphQueryProvider 保留给已授权图原生操作，不能成为查询工作台的保护旁路。Neo4j 支持范围为 openCypher 9 中可证明的本地只读子集，未覆盖语法返回 `local_read_unsupported`，不以字符串黑名单补充解析。


### FalkorDB 业务图查询

FalkorDB 插件声明 `engine_family=graph`、原生 `server -> graph` Catalog、Catalog/Facts、Cypher QueryRuntime、GraphSample、GraphQuery 与 PreparedGraphQuery 能力。普通查询和图查询分别保持现有结果契约，均冻结查询、参数、连接和显式目标图。Develop 沿已有 preflight/execution/GraphResultView 路径消费，不增加 FalkorDB 私有查询 API。

openCypher 9 的语法分析在 Common 共用实现，Neo4j 继续用本引擎的物理数据库及内置函数事实验证。FalkorDB 通过单端点 standalone、固定 Redis database、显式 graph key、已审查的本地内置函数集合和 GRAPH.RO_QUERY 建立实例内只读范围。过程、UDF、外部数据导入、额外语句及未覆盖语法拒绝，不能仅凭只读命令声明范围完整。参数使用协议的 CYPHER 参数头编码，保持类型并严格校验名称和值，不替换查询里的参数引用。

首期查询只声明读取。共享门禁使用当前 Projection v5，依同一 PreparedGraphQuery 的 EngineReadScope/ReadSet 判断保护；同步未完成、证明未知或命中不具备图字段保护的纳管目标时拒绝，不恢复租户级一刀切或按引擎类型跳过保护。


### 知识图谱目标与原生操作

Graph 实例统一绑定 `engine_id + catalog_path`，路径必须是 Provider 验证存在的业务 graph leaf；不再使用 database 字段或修改 Engine 连接的目标数据库。Common `PropertyGraphProvider` 提供显式路径的可信领域查询、ID/度数表达式、全文索引同步与搜索、原生唯一约束；Graph 组合本体与领域过滤。Develop 用户查询继续使用 PreparedGraphQuery，不能复用领域写入入口绕过保护。

创建图谱时必须选择 `index_management=managed|external`，创建后不可隐式切换。managed 目标由 Graph 根据本体维护全文索引；Neo4j 仅维护该实例命名前缀，FalkorDB 的 label 共享索引按本体的字段并集合并和重建，移除不再使用的 label 全文索引。external 目标任何全文索引均不可自动创建、追加、删除或重建；预检全部本体搜索定义后，只复用字段完全匹配的原生索引，缺失或冲突明确返回错误。多个实体类型映射同一 FalkorDB label 时，以字段并集维护物理索引，每个搜索定义仍限定自己的字段。索引变更不删除业务节点、关系或属性。相同租户和 Engine 中的同一目标 graph 只能绑定一个知识图谱，避免不同本体争夺共享索引。

Neo4j managed 搜索定义若首标签和属性集合相同，应在当前 Graph 命名前缀内复用同一个物理全文索引，并分别保留完整标签条件；不能因 `CREATE FULLTEXT INDEX IF NOT EXISTS` 未报错就认定每个请求名称都已创建。不同属性集合不可合并，其他前缀索引不进入清理范围。

全文搜索使用原生索引，不能降级为属性 contains 扫描。跨定义合并按节点 ID 去重、取最高分后稳定分页；匹配集合超过 10000 时明确要求收窄查询，不返回伪造总数。FalkorDB 的 GDS、Spatial 和未经验证的高级算法不开放；基于原生 Cypher 验证的基础算法按实际支持能力声明。创建、搜索、构建和浏览的错误必须保留原因，不能以空结果伪装成功。

业务图内部节点/关系排除由 PropertyGraphProvider 的原生视图声明：Neo4j Spatial 内部标签和关系仅在 Neo4j 排除，不能把这些名称变为全局保留词；FalkorDB 中的同名业务数据保持可见。Graph 的结果映射不再重复维护 Neo4j 专属名单。

### 图目标身份与只读恢复证据

2026-11-01 已确认首期只读分期契约，尚不表示 Provider 实现或真实恢复验收通过。原生图目标身份、准确操作的确定结果、原运行体及在途调用已停止是三个独立事实，不能互代。Common 提供窄 Provider 原生观察能力；Graph 保存本领域首次身份绑定、操作事实与证据，独占当前用户权限、准入、reconcile／reopen 的裁决。System／Monitor 不跨读 Graph 私表，Provider 不裁定公共 execution 终态或 Graph 生命周期。

Provider 输入必须绑定当前受信连接与完整 EngineCatalogPath；只返回原生身份种类、原生标识／可证明的代际事实、实际产品版本与观察依据，不包含连接秘密、任意 SQL、跨图内容或调用方自报的“原身份”。缺失、冲突、权限不足、超出已验证版本／部署形态或尚不支持时明确拒绝，不按名称、路径、schema version、内容摘要、server run ID 或自建 UUID 回退。连接地址或 Engine version 相同不构成原图物理代际证明；备份／克隆／迁移边界未证实前不得声称这些情形可恢复。

首期只使用现有连接资格进行有界只读核验，不新增原生管理账号、业务图控制节点或操作回执账本。Neo4j 的 scoped `db.info()` 仅为固定版本／edition 待验的候选原生事实；不能由最新 Enterprise 管理命令推定本仓库 Community 镜像均支持。FalkorDB 当前尚无经验证的图代际证据，`GRAPH.LIST`／`GRAPH.INFO`／查询 schema version 不能替代，继续不声明正向恢复能力。两引擎沿同一窄契约表达支持或明确不支持，不维护名称回退或兼容路线。

固定Neo4j Community 5.26.24的独占原生T2已取得不足反例：原卷销毁后的同地址新卷，装载旧数据库归档仍返回相同db.info id／name／creationDate；含其内置system存储的整卷克隆还保留dbms.info实例ID与该版本实际暴露的databaseID，而归档后新增数据已经消失。因此这组事实不构成严格原物理目标证明，不能标记为恢复支持、补造可信历史绑定或据此开放reopen。此处system为Neo4j自身系统存储，不是ADDP System。普通角色的细粒度授权、其它版本／部署形态及额外原生能力不由该夹具推定；具体证据层级与后续讨论见[专题§8.41—8.42](../next/ADDP任务执行管理统一收口专题.md#841-固定neo4j原生身份反例t2)。

若后续实现受控原生变更证据，准确一次派发必须在驱动层成立；Neo4j 当前 `ExecuteQuery` 的瞬时故障重试须在该变更入口替换为不自动重发的唯一执行方式，FalkorDB 已有 `MaxRetries=-1` 保持。只读观察不重放原写入；没有回执不等于回滚，当前无活动事务／排队查询也不构成历史结果证明。数据写入、异步索引／约束和 Copilot 抽取分别核清，不能用一种成功回执覆盖其他种类。需要业务图原子回执或原生围栏的通用 unknown 恢复另案确认。

Graph 不得在 reopen 时才用当前目标观察补造历史原绑定；缺少可信原绑定的既有图继续拒绝 reopen。后续声明支持的可恢复变更必须能在同一原生执行边界核验原绑定，防止只读检查后换目标；尚未证明这一条件时保持失败关闭。当前正常领域写入和只读查询继续遵守既有准入与授权，本分期契约不自行扩大数据写入范围。实现前须完成版本、同名重建、恢复／复制、权限不足和原生并发替换反例，能力声明以实际门禁为准。

### 联邦查询准备与保护读取计划

支持执行前读取证明的 Federated Provider 通过可选 `PreparedFederatedQueryProvider` 返回一次性已准备查询，提供共享 `QueryReadPlan`、各来源的真实 Catalog Model、Execute 和 Close。Facts 来自受控 Runtime 的同一执行会话，不由 Develop 解析SQL或从源选择列表推断。其他尚不能证明完整读取的 Runtime 继续未知范围拒绝；Spark 只使用准备—保护—执行这一条主路径。首期命中纳管 DataItem 仍拒绝，不声明字段脱敏或跨请求结果缓存能力。
