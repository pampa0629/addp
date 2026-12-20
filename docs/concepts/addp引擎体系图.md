# ADDP 引擎体系图

本文档只描述 ADDP 引擎体系的概念关系和模块调用链。插件接口规范见 [../spec/addp引擎插件接口规范.md](../spec/addp引擎插件接口规范.md)，能力声明结构见 [../spec/addp引擎能力声明规范.md](../spec/addp引擎能力声明规范.md)，路径语义见 [../spec/addp存储引擎路径体系规范.md](../spec/addp存储引擎路径体系规范.md)。

---

## 一、核心概念

| 概念 | 含义 |
| --- | --- |
| Engine Instance | System 中的一条引擎实例，保存租户、名称、类型、连接配置、能力声明、生命周期和连通性观测；代表同一实际引擎，连接地址可随其搬迁而更新。 |
| Engine Plugin | `common/engine/plugins/<engine_type>` 下的内置引擎适配实现，负责非通用的连接、校验、测试和能力暴露；实现标准 Workflow Runtime 协议的外部运行时不要求编译期 Plugin。 |
| Official-driver Execution Boundary | 受限商业驱动从固定官方介质注入并真正执行连接、目录、查询与读写 Provider 的部署边界；控制面登记可以位于边界外，但不得把无法加载驱动的宿主进程标记为具备真实连接能力。 |
| Capability | 插件返回的结构化能力声明，版本为 `engine.capabilities/v1`。 |
| Engine Catalog | 引擎中的真实目录层级和事实读取抽象，如 schema/table、bucket/object、database/graph；跨模块类型统一使用 `EngineCatalog*`，不带限定词的 Catalog 保留给企业资源目录。 |
| Item | 可被描述、预览、读取或写入的叶子数据项。 |
| AI Workflow | [目标设计](../spec/workflow/智能计算工作流.md)中的专业识别工作流运行时，声明工作流能力，以模型档案消费推理能力。 |
| AI Inference Runtime | 对 ADDP 调用方提供统一 `addp.inference/v1` 数据面的计算 Runtime；Provider、模型和凭据是 Runtime 内部强类型资源。 |

`inference/`（[专题导航](../../inference/CLAUDE.md#专题导航)）是拥有 Provider Connection、Model Deployment、Model Profile、凭据和配置管理入口的业务 owner 模块，不是引擎插件目录。`common/engine/plugins/inference_runtime` 是 System 和调用方消费统一引擎契约的编译期插件，`system.engines` 中的 `inference_runtime` Engine Instance 只登记该模块数据面 Runtime 的确定端点。仓库目录、插件位置和 Engine Instance 登记是三个不同维度；不得因为 Runtime 被 System 登记就把整个 owner 模块移动到 `engines/`，也不得在 `engines/` 下复制第二套 Inference 控制面。

### Engine Instance 身份与生命周期

- `engine_id` 是同一实际引擎在平台中的永久身份，不是可重定向到任意其他引擎的连接槽位。同一引擎搬迁引起的 IP、端口等连接地址变化保留原 ID、元数据和任务引用。
- 可注册插件通过 `ConnectionSpec()` 统一声明连接字段；其中 `identity=true` 的字段构成当前连接地址去重键。PostgreSQL 一类数据库通常使用 `host + port + database`；MongoDB 使用 `host + port + user + auth_source`，其中 `database` 仅是可选初始数据库；对象存储通常使用 `endpoint`，NFS 使用 `server + export_path`。
- 具有 `system.engine.update` 权限的用户可在编辑页确认新地址仍指向同一实际引擎后更新这些字段。System 校验插件连接配置、拒绝占用其他非删除实例的地址，并把连通性观测重置为待检测；不能仅凭连接成功证明是同一份数据。改接不同实际引擎必须创建新实例，由 owner 显式迁移引用。
- `engine_id` 由数据库 identity sequence 单调分配，永久保留且不得回收、复用、手工指定或通过重置 sequence 重新分配。删除 Engine Instance 不释放其 ID。
- System 根据 `tenant scope + engine_type + ConnectionSpec identity fields` 规范化生成当前连接地址键。相同地址的重复注册是幂等操作：`active` 或 `disabled` 实例返回原 ID，不创建重复记录，也不绕过管理员禁用状态；`deleting` 实例拒绝注册。`deleted` 墓碑不占用地址，新登记获得新 ID；恢复墓碑时必须检查地址没有被其他非删除实例占用。名称相同不构成同一实例。
- 生命周期统一为 `active`、`disabled`、`deleting`、`deleted`。业务选择器展示已注册、`active` 且目标 capability 匹配的引擎；`connection_status` 不负责隐藏选择项，而是决定其是否可选。只有 `online` 实例可建立新绑定或发起使用，离线、未知或检测中的实例保留展示并明确禁选。删除前先在原生命周期执行只读影响评估；用户确认后才进入 `deleting`，冻结新绑定和新执行并保留连接配置供权威复扫和 cleanup 使用。参与模块不可用、存在运行任务或复扫影响变化时删除必须暂停；cleanup 完成后转为 `deleted` 墓碑，保留 ID、Tenant、类型、身份键和删除审计，移除敏感凭据并退出普通列表、选择器、Runtime Descriptor 和执行路径。System 不物理删除墓碑。
- 生命周期是平台管理意图，表示引擎实例是否被启用；连通性观测是 System 最近一次检测的运行事实，两者独立维护。连接观测更新 `connection_status`、`last_check_at` 和 `check_message`；插件成功返回原生产品版本时，同时更新只读实例事实 `server_version` 和 `server_version_checked_at`，失败或无版本结果保留最后一次成功事实。上述观测不得递增 Engine Instance 聚合根 `version`，也不得改变资源 `updated_at`；否则后台巡检会使用户编辑基线无效。`active + offline` 表示实例仍被启用但当前不是可用引擎候选，不表示生命周期已自动停用。System 引擎管理清单必须继续展示该实例，供用户查看失败原因、修改连接、重新测试或删除。
- 业务模块返回的新建任务、查询、工作流、Notebook、扫描、传输等引擎选择列表，应包含 `active + capability matched` 的注册选择项并返回 `connection_status`；只有 `active + online + capability matched` 的 Engine Instance 才是当前可执行候选。Backend 候选接口或共享选择层必须给出该判定，前端必须展示但禁用非 `online` 项；真正绑定或执行时 Backend 必须根据 System 当前事实再次校验，不得依赖前端状态。
- 已保存任务或配置引用的 Engine Instance 后续变为 offline、unknown、checking、disabled、deleting、deleted 或缺失时，owner 仍显示原绑定及其不可用原因，但禁止新执行；不得静默清空、自动改选或按名称匹配替代实例。
- Engine 删除不物理删除用户创建的任务、服务或治理配置；owner 模块将其保留为可重绑定状态，或禁用并标记 `missing_engine`。Meta 快照、缓存和明确登记的派生产物可由各 owner cleanup executor 物理回收。
- 恢复 `deleted` Engine Instance 必须由用户显式确认并提交完整连接配置，确认仍为同一实际引擎；System 检查地址未被其他非删除实例占用，使用新凭据重新生成能力，将生命周期置为 `active`、连通性置为 `unknown`，再异步检测。恢复沿用原 `engine_id`，因此仍引用该 ID 的旧任务和配置可在实例重新 `online` 后恢复可执行。若用户要绑定不同实际引擎，必须创建新 Engine Instance，再由 owner 校验能力并原子重绑。ResourceLocator 重绑定保留 path/type，清除旧 Meta `node_id/item_id`。
- 用户登记的 Engine Instance 归当前 Tenant，不归登记人。`created_by` 只记录审计来源，不能成为后续读取、写入、DDL 或执行授权依据。
- 物理表、文件或对象的访问规则归 System 引擎访问控制领域唯一维护，作为已确认、待实现的职责扩展；不是 System IAM 的全平台中央业务 ACL。访问模块执行同一源数据规则，专业业务对象的授权仍归各自 owner。接入主体、业务确认、授权办理及责任移交的目标规则见 [授权上下文规范 5.5](../spec/addp授权上下文规范.md#55-目录责任业务授权决定与源数据授权)。
- `tenant_id=NULL` 只允许平台共享的内置计算或服务引擎实例。共享实例按调用归属使用当前 Tenant 的授权；实例登记不授予源数据访问权。ADDP 原生服务引擎首期与 Service 同进程部署，由 System 登记实例身份。项目采购和自建的服务引擎按 Tenant 登记。共享原生服务引擎由 Service 的平台运行身份登记，全局启停归平台运维。租户可以查看并使用该实例，只能通过本租户的 Service 管理入口停用自己有管理权的服务；租户管理接口拒绝改写共享原生实例。
- `inference_runtime` Engine Instance 绑定一个确定的 Inference Runtime 服务端点，而不是一个在线厂商账号或模型端点。Provider Connection、Model Deployment 和 Model Profile 归 Inference owner，不进入 `system.engines`。

### 模块启动独立性

- 零个 Engine Instance 是平台合法状态。System 及各业务模块 Backend、Worker 的启动和 readiness 不得依赖任何 Engine Instance 存在、active 或在线，内置 Engine Runtime 也不例外。
- 模块自身必需的 Infra 不在此限制内。owner 数据库、队列、缓存、对象存储等 Infra 仍可作为模块启动或 readiness 的必要条件；Infra 不因此登记为 Engine Instance。
- System 只维护 Engine Instance 控制面事实。连接巡检与实例能力刷新在 System 就绪后按实例异步执行；单个实例失败不得终止 System、阻塞其他实例或清空最后一次成功的能力事实。
- Engine Runtime 在自身服务就绪后通过统一 Runtime 注册接口异步自注册，System 不代注册。注册失败只表示该 Runtime 尚不可被平台发现，不影响 System 或其他模块启动。
- 上层模块只在具体请求或 execution 需要引擎时解析绑定。实例缺失、disabled、deleting、offline、unknown、checking 或能力不匹配时，失败范围限定为当前请求或 execution，不得退出 Backend 或 Worker，也不得自动改选其他实例。可用候选过滤只是提前排除已知不可用实例，不能代替执行期再次校验。
- `dameng` 在 macOS 开发模式中允许 System 加载插件描述、保存 Engine Instance 和投影 capabilities，但官方 Go 驱动不进入 macOS 进程；因此宿主 System 不执行 DM8 连接检测，真实 TestConnection、Engine Catalog、查询、读取和写入统一由注入同版本官方驱动的 Linux ARM64 Docker 进程执行。不得以 TCP 探活、容器内 `disql` 代调或第三方驱动把宿主进程伪装为在线数据面。

### 实时 Engine Catalog、元数据快照和数据预览的边界

ADDP 中容易混淆的三个概念需要明确区分：

| 概念 | 回答的问题 | 归属模块 | 典型场景 |
| --- | --- | --- | --- |
| 实时 Engine Catalog | 真实引擎当前有什么？ | System | 扫描前选择 PostgreSQL schema、MinIO bucket/prefix、MongoDB collection、NFS 目录等。 |
| 元数据快照 | 平台已经扫描、记录、纳管了什么？ | Meta | 查询 `meta.meta_node`、`meta.meta_item`，展示已扫描资产树、字段、空间信息和扫描状态。 |
| 数据预览 | 用户要查看真实数据内容。 | Manager | 表格预览、对象/文件预览、空间瓦片和后端 preview provider 组合。 |

边界原则：

- System 负责引擎控制面、连通性检测和实时 Engine Catalog 发现，对外提供 `POST /api/v1/system/engines/:id/catalog/children`。路由中的 `catalog` 已由 `engines/:id` 限定，不表示企业 Catalog。连通性字段是最近一次检测缓存，不是长期持有的连接句柄。
- 实时 Engine Catalog 的物理可达上限是当前连接身份的引擎原生权限：MongoDB 按 roles 枚举数据库和集合，关系型引擎按 schema `USAGE` 或等价权限枚举命名空间。ADDP 授权只能在该上限内进一步收窄，不能扩大或覆盖引擎内部权限。当前 Tenant/Engine 级检查不等于目标表已授权；细粒度发现及内容访问仍按上述职责扩展实施，不能把连接可达直接解释为用户可见或可读。
- Meta 负责扫描任务、元数据落库、元数据快照查询和索引事件，不再提供新的实时浏览公共接口。
- Manager 负责数据管理体验和数据预览；展示已纳管资产时消费 Meta 快照，读取真实内容时走 Manager 后端预览能力。

---

## 二、全局架构

```mermaid
graph TB
    System["System<br/>引擎登记/加密/能力声明/连接状态"]
    Common["common/engine/plugin<br/>插件注册表与 provider"]
    Meta["Meta<br/>扫描 Engine Catalog 并落 meta_node/meta_item"]
    Manager["Manager<br/>探查树/预览/缓存"]
    Develop["Develop<br/>查询/工作流/Notebook"]
    Service["Service<br/>查询服务/空间服务发布"]

    System --> Common
    Meta --> System
    Manager --> System
    Develop --> System
    Service --> System

    Meta --> Common
    Manager --> Common
    Develop --> Common
    Service --> Common

    Meta --> MetaStore[("meta.meta_node/meta_item")]
    Manager --> MetaStore
```

---

## 三、Provider 关系

```mermaid
classDiagram
    class EnginePlugin {
        +Type()
        +DisplayName()
        +EngineOrigin()
        +ValidateConnectionInfo()
        +TestConnection()
        +Capabilities()
    }

    class DSNProvider {
        +BuildDSN()
    }

    class EngineCatalogModelProvider {
        +EngineCatalogModel()
    }

    class EngineCatalogProvider {
        +ListChildren()
        +ResolvePath()
    }

    class EngineCatalogFactsProvider {
        +DescribeEngineCatalogFacts()
    }

    class StoreProvider {
        +StoreSemantics()
    }

    class ContentReadableProvider {
        +OpenContent()
    }

    class ContentWritableProvider {
        +CreateContent()
    }

    class RangeReadableProvider {
        +OpenRange()
    }

    class RangeWritableProvider {
        +WriteRange()
    }

    class BatchReadableProvider {
        +ReadBatch()
    }

    class RecordReadSessionProvider {
        +OpenRecordReadSession()
    }

    class BatchWritableProvider {
        +WriteBatch()
    }

    class ChangeStreamReaderProvider {
        +OpenChangeStream()
        +PositionRanges()
    }

    class QueryRuntimeProvider {
        +QueryLanguages()
        +GenerateSampleQuery()
        +PrepareQuery()
    }

    class PreparedQuery {
        +Analysis()
        +ReadSet()
        +Execute()
    }

    class QueryReadSessionProvider {
        +OpenQueryReadSession()
    }

    class FederatedQueryRuntimeProvider {
        +QueryLanguages()
        +ExecuteFederatedQuery()
    }

    class WorkflowRuntimeProvider {
        +ListOperators()
        +ExecuteWorkflow()
    }

    class ScriptRuntimeProvider {
        +OpenSession()
    }

    EnginePlugin <|-- EngineCatalogModelProvider
    EnginePlugin <|-- EngineCatalogProvider
    EnginePlugin <|-- EngineCatalogFactsProvider
    EnginePlugin <|-- DSNProvider
    EnginePlugin <|-- StoreProvider
    StoreProvider <|-- ContentReadableProvider
    StoreProvider <|-- ContentWritableProvider
    StoreProvider <|-- RangeReadableProvider
    StoreProvider <|-- RangeWritableProvider
    StoreProvider <|-- BatchReadableProvider
    StoreProvider <|-- RecordReadSessionProvider
    StoreProvider <|-- BatchWritableProvider
    StoreProvider <|-- ChangeStreamReaderProvider
    EnginePlugin <|-- QueryRuntimeProvider
    QueryRuntimeProvider --> PreparedQuery
    QueryRuntimeProvider <|-- QueryReadSessionProvider
    EnginePlugin <|-- FederatedQueryRuntimeProvider
    EnginePlugin <|-- WorkflowRuntimeProvider
    EnginePlugin <|-- ScriptRuntimeProvider
```

---

## 四、模块消费关系

| 模块 | 消费方式 |
| --- | --- |
| System | 调用 `EnginePlugin` 做连接测试、连接信息校验和 capabilities 刷新；连接信息统一保存为 `connection_info` map。 |
| Meta | 调用 `EngineCatalogProvider` 和 `EngineCatalogFactsProvider` 扫描真实目录与 Engine Catalog leaf facts；先按 `EngineCatalogModelSpec` 理解目录层级，再结合 provider 组合选择扫描策略。 |
| Manager | 使用 Meta 树展示探查目录；预览结构化数据优先使用 preview / batch read，预览对象或文件优先使用 preview / content read。 |
| Develop | 根据 `capabilities.compute` 选择查询、工作流或 Notebook 引擎；普通查询只消费 `QueryRuntimeProvider.PrepareQuery()` 返回的 PreparedQuery，从同一计划取得读依赖并执行。 |
| Service | 使用 query runtime 和 Meta item/spatial 元数据发布数据服务；固定 SQL 的读依赖快照与真实执行统一来自 PreparedQuery。 |
| Transfer | bounded table/content 路径消费 batch/session/content Provider；只读原生查询结果搬运先准备 PreparedQuery，再由 `QueryReadSessionProvider` 从同一计划打开连续读会话；源引擎游标连续返回批次，不经过查询预览上限；continuous source 消费 `ChangeStreamReaderProvider`，从同一 reader 获取分区 earliest/latest position 用于 lag/retention 诊断，由 Transfer adapter 归一化 ChangeEvent 并组合目标 Provider。 |

Workflow Runtime 的发现以 System Engine Instance 和 Runtime Descriptor 为唯一控制面路径。Common 使用一个通用 HTTP `WorkflowRuntimeProvider` 消费所有声明 `compute.workflow.runtime_api=addp.workflow/v1` 的实例；GeoPython、Spark、Math、Model3D、PointCloud、SuperMap 和用户自研 Runtime 不分别维护重复协议插件。SuperMap SDX+ for PostgreSQL 等领域能力仍保留专用 table/session Provider，但 Provider 只依赖工作区绑定 Runtime ID、Runtime Descriptor 和必需 direct 算子，不依赖固定运行时 `engine_type`。

### Spark 集群与内置运行时边界

以下为已确认的统一方案；查询适配正在技术准入，不能据此认定当前插件或页面已完成迁移。

- Business Spark 是用户在 System 登记的实际计算集群（`engine_type=spark`），不是存储引擎。用户可登记多个集群，每次任务固定选择一个，并按现有权限使用。集群连接事实不能替换为 Runtime HTTP 地址，也不能用 Runtime ID 代替集群 ID。
- 平台复用现有 `engines/spark-workflow` 内置服务，增加 `addp.query-runtime/v1` 查询入口，同时保留 `addp.workflow/v1` 工作流入口。不新增 `spark-query` 服务、端口、Service Principal 或第二套 Spark 集群；用户不配置内部 Runtime 地址。查询和工作流分别创建自己的执行状态，不共用任务会话。
- Develop 查询工作台直接选择 Business Spark 集群；`execution_config.engine_id` 表达该执行目标。Develop 从受信控制面解析内置 Spark Runtime，冻结实际 Runtime 与集群的对应关系，再通过 Provider 派发。源树展示实际 Source Engine 的表，不展示 Spark 的合成目录。
- Develop 工作流先选择内置 Spark Workflow，再通过 `engine_specific.spark_cluster_id` 选择一个 Business Spark 集群。不同任务可以使用不同集群，不要求每个集群部署一个 Runtime。同一任务与一次 execution 的集群绑定不得由 Runtime 自行替换。
- 内置 Runtime 按每次查询／工作流执行创建独立 Driver；同一工作流内共享本次 SparkSession，执行之间不缓存或复用 SparkContext。集群连接由父 Runtime 从受信控制面取得，子进程不继承服务凭据；执行结束、失败或超时后回收。多集群支持须由真实双 Master／Worker 路由与清理证据确认。
- 集群与内置 Runtime 都不声明 `storage`。Meta、Manager、扫描和存储读取入口按能力校验，不增加 Spark 类型排除名单；原有 Spark 表目录、表读取 Provider 和日常启动的固定样例视图随正式迁移删除，不保留 Thrift 查询双路径。已有目录项和任务绑定先盘点，不静默删除或改绑。
- Runtime 用自身 Service Principal 消费本次 execution 的授权，取得所选集群及允许的 Source Engine 连接；实际 Runtime audience 不得固定成 DuckDB。集群 ID、Runtime ID、数据源 ID 分别核验，不能用其中一个扩大另外两个的权限。连接凭据不进入 SQL、任务、公开请求体或日志。
- 首版限定 PostgreSQL、MySQL 只读联邦查询。真实 Worker 跨源 JOIN、参数绑定、数值精度、命名冲突、未授权源拒绝、执行隔离、超时及清理分别完成准入后，才开放正式能力和页面验收；不同时声明对象数据源、写入或连续结果导出。

```mermaid
flowchart LR
    Q[查询工作台：选择 Business Spark 集群] --> D[Develop：冻结任务与执行授权]
    W[工作流：选择 Spark Workflow 与 Business Spark 集群] --> D
    D -->|查询接口或工作流接口| R[内置 Spark Runtime：同一后端服务]
    R -->|提交本次 Driver 作业| C[所选 Business Spark 集群]
    C --> S[获授权的真实存储数据源]
```

### DuckDB 联邦查询 Runtime 边界

DuckDB 是 `engines/duckdb` 提供的平台共享联邦查询 Runtime。System 保存一条 `engine_type=duckdb`、`tenant_id=NULL`、`is_builtin=true` 的 Runtime Engine Instance，其 `connection_info` 只保存 `protocol/host/port`，能力声明为 `compute.query.supported=true` 且 `compute.query.federation.supported=true`。

执行边界：

- DuckDB Runtime 通过 `FederatedQueryRuntimeProvider` 和 `addp.query-runtime/v1` 协议调用，不进入工作流算子发现。
- DuckDB 是平台共享能力引擎，不是 Tenant 注册的 Storage Engine，不声明 `storage` 能力，也不拥有可供 Meta 扫描或查询工作台导航的 Engine Catalog。
- 查询工作台选择 DuckDB 后，数据源资源树必须从当前 Tenant 的 Meta Engine 列表中按 `compute.query.federation.source_engine_types` 过滤 Source Engine，并加载这些 Source Engine 的 resource-tree；不得向 Meta 请求 DuckDB Runtime 的 resource-tree。
- Develop 查询任务使用 `execution_config.engine_id` 绑定 DuckDB Runtime；不再存在 `query_mode=duckdb`、虚拟 `engine_id=0` 或 Develop 私有查询模式。
- 数据源选择结果的 ResourceLocator 始终保留真实 Source Engine ID，联邦 SQL 的首段使用 Source Engine 名称的规范标识符；Runtime ID 只表达执行目标，不能覆盖 Source Engine 身份。
- 查询模板遵循同一边界：原生查询的所选资源必须属于执行引擎；声明联邦查询能力的执行目标则接受其支持范围内的 Source Engine 数据项。指定数据项时，以租户绑定的 Meta item 与完整祖先链核对身份并取得原始名称，按执行目标的引号规则生成唯一候选，再经过现有执行授权与数据保护验证；不得改写来源 Engine ID、信任调用方显示路径、枚举其他表替代所选项或用生成成功代替可执行性验证。未指定资源的联邦样例仍按当前目录选择候选。
- Service 查询服务使用 `runtime_engine_id` 绑定查询 Runtime；表和 SQL 引用的数据源继续通过 ResourceLocator、Source Engine ID 和依赖快照表达，不复用 Runtime Engine ID。
- Develop 和 Service 先解析本次 SQL 或已发布服务快照涉及的 Source Engine，为唯一 execution 签发 audience 为 `duckdb` 的只读 Execution Authorization，再调用 Runtime。
- DuckDB Runtime 使用 `addp-duckdb` Tenant Service Access Token 消费授权，逐个从 System 获取本次允许的明文连接；调用方不得把 User Token、长期凭据或 Source Engine 明文连接发送给 Runtime。
- 每次执行创建隔离 DuckDB 连接，只挂载授权内数据源和对象表白名单；执行结束销毁连接，不跨 execution 或 Tenant 复用 attachment。
- DuckDB、扩展二进制、挂载、SQL 重写和查询执行实现只存在于 `engines/duckdb`；Develop、Service 和 `common/` 不链接 DuckDB 原生运行库。

### Develop Notebook 引擎绑定边界

Notebook 是 Develop `script` 任务的当前交互形态。任务必须在 `execution_config.engine_id` 中绑定一个 System Engine Instance；该实例必须处于 `active` 状态，并声明 `compute.script.supported=true` 且 `compute.script.modes` 包含 `notebook`。

绑定与能力校验只确定 Runtime 目标。一次性 Notebook（`script`）当前仍拒绝排队派发，执行错误与待接入的运行授权统一见[任务契约](../spec/tasks/模块任务契约.md#develop-执行监督与授权)；Runtime 接口、排队任务与交互会话的范围对照见[引擎总入口](../../engines/README.md#脚本--notebook-运行时)。

- Develop 通过 System Runtime Descriptor 发现 Notebook 引擎，只消费非敏感的 `protocol/host/port` 端点投影。
- Develop 必须通过 `ScriptRuntimeProvider.OpenSession()` 打开运行会话，再使用返回的 endpoint 查询 Kernel 或提交执行；不得配置 `JUPYTER_URL`、按引擎类型拼接固定地址，或绕过 Provider 直接读取 `connection_info`。
- Notebook 上传时必须选择并保存 `engine_id`。Kernel 属于该引擎实例的运行时能力，只能在选定引擎后查询并保存到任务内容中。
- Notebook 执行只使用任务已绑定的引擎，不允许在执行请求中临时改绑。绑定实例缺失、失效或不再具备 Notebook 能力时，保存的任务仍保留，但执行必须明确拒绝。
- 用户可以在 Notebook 任务定义上显式更换引擎和 Kernel；Develop 必须先校验目标实例及 Kernel，再原子更新原任务的 `execution_config.engine_id` 和 `content.kernel`。该操作不复制任务、不迁移 Notebook 文件，也不自动猜测替代引擎。
- 任务重绑定只影响后续执行。每次执行创建时保存的 `execution_config` 是历史执行快照，不能因任务之后重绑定而被回写或改写。
- 引擎健康状态由 System 连接检查负责，Develop 不提供 Jupyter 专用健康代理 API。

当前 Jupyter 的 `OpenSession()` 只返回受控 Runtime endpoint，不创建交互 Session，也不签发排队运行授权；Provider 与交互控制面的分工见[接口规范](../spec/addp引擎插件接口规范.md#runtime-provider)。

交互 Session 不进入上述执行队列；Session 来源与每次数据读取的独立 Execution Authorization 统一见[会话授权规范](../spec/addp授权上下文规范.md#53-notebook-会话授权)。隔离进程、代理凭据与保存清理的 Runtime 约束见[Jupyter 会话说明](../../engines/jupyter/README.md#4-交互会话控制面)，本节及下文 Facade 的能力说明不等同于真实运行验收；未完成项、确定性覆盖与真实派发／撤权闭环按[验证边界](../../engines/jupyter/README.md#验证)分别记录。

### Notebook 原生引擎门面

Notebook 面向算法工程师提供 `Notebook Native Engine Facade`。Facade 只存在于 `common-python` 用户表达层；System、Develop 和 Engine Plugin 继续使用唯一 `EngineCatalogModelSpec`、`EngineCatalogPath`、`EngineCatalogEntry`、`EngineCatalogFacts`、`EngineCatalogProvider.ListChildren` 和 `EngineCatalogFactsProvider.DescribeEngineCatalogFacts` 契约。

```mermaid
flowchart LR
    User["Notebook 使用者<br/>原生目录 / 受控读取 / 原生查询"]
    Facade["common-python<br/>Native Engine Facade"]
    Develop["Develop<br/>Session Data Proxy"]
    System["System<br/>Notebook Session Authorization"]
    Provider["Engine Catalog / Table / Record / Graph / Content / ChangeStream Provider"]

    User --> Facade --> Develop --> System --> Provider
```

Facade 按精确 `engine_type` 选择显式注册的原生客户端，并用 Runtime Descriptor 中的 capabilities 与 `EngineCatalogModelSpec` 校验该客户端是否适配；不得只按 `engine_family` 猜测，不得为未知引擎回退到一个暴露内部 Engine Catalog 术语的通用客户端。`engines.list()` 只返回当前 Notebook Session Authorization 可访问、处于 `active` 且声明受支持 `EngineCatalogModelSpec` 的数据引擎；授权复核与列表生成必须在 System 的同一请求中完成。DuckDB 是联邦查询 Runtime，不拥有可导航的数据源 Engine Catalog，因此不进入 `engines.list()` 和 `engines.client()`。

资源实例与原生目录的操作示例统一见[SDK 发现与资源选择](../../common-python/README.md#发现与资源选择)；使用者显式确认实例和原生名称，不按列表顺序代选，也不把示例 Schema／表名当作平台默认值。

#### 原生表达与 SDK 注册状态

下表列主要原生方法与当前 SDK 注册状态，实际映射以[客户端注册表](../../common-python/addp_common/notebook/engines.py)为准。未注册行保留既有层级与方法约定，不表示当前可调用：

| Engine | SDK 注册状态 | Facade 原生层级 | 发现方法 | 读取方法 |
| --- | --- | --- | --- | --- |
| PostgreSQL、openGauss | 已注册 | schema -> table/view | `schemas()`、`tables(schema=...)` | table/view: `head()`、`scan()`、`to_pandas()`；engine: `sql()` |
| KingbaseES（`kingbase`）、GaussDB（`gaussdb`，只读首版） | 未注册 | schema -> table/view | `schemas()`、`tables(schema=...)` | table/view: `head()`、`scan()`、`to_pandas()`；engine: `sql()` |
| MySQL、Doris、ClickHouse | 已注册 | database -> table/view | `databases()`、`tables(database=...)` | table/view: `head()`、`scan()`、`to_pandas()`；engine: `sql()` |
| OceanBase（`oceanbase`）、TiDB（`tidb`） | 未注册 | database -> table/view | `databases()`、`tables(database=...)` | table/view: `head()`、`scan()`、`to_pandas()`；engine: `sql()` |
| MongoDB | 已注册 | database -> collection | `databases()`、`collections(database=...)` | collection: `head()`、`scan()`、`to_pandas()`；engine: `mql()` |
| Neo4j | 已注册 | database -> graph | `databases()`、`graphs(database=...)` | graph: `sample()`；engine: `cypher()` |
| MinIO、S3 | 已注册 | bucket -> prefix -> object | `buckets()`、`objects(bucket=..., prefix=...)` | object: `open()`、`read_range()` |
| NFS | 已注册 | directory -> file | `directories(path=...)`、`files(path=...)` | file: `open()`、`read_range()` |
| Kafka | 已注册 | service -> topic | `topics()` | topic: `stream(initial_position=..., positions=...)` |

SDK 注册与引擎 Provider 能力分别判断：引擎自身的能力与限制仍以[正式能力规范](../spec/addp引擎能力声明规范.md)为准；协议兼容或目录可见不代表已有 Facade，未注册类型不得改写为其他 `engine_type` 代用。已注册项仍须当前 Session 授权、精确目录模型及对应读取能力，注册本身不证明实例可用或真实链路已通过，[验证分工](../../develop/CLAUDE.md#notebook-验证分工)分别认定门禁与已验范围。

#### 单对象导航与路径来源

列表方法返回可继续导航的原生资源对象，而不是无结构 `dict`；对象公开 `name` 和所属原生父级，内部保留服务端返回的规范 `EngineCatalogPath`。`table()` 等单对象方法也必须通过实时列举结果解析并保存服务端路径，不能根据 schema、database、bucket 或名称自行拼接路径。名称不存在时返回明确错误，不能生成一个未经引擎确认的对象。

上述规则约束 SDK 按名称导航。表格型与 MongoDB Provider 已收到确定的 leaf 路径时，遵守正式规范的[精确叶子解析](../spec/addp引擎插件接口规范.md#精确叶子解析)；SDK 的目录列举策略不能作为 Provider 退回父级枚举的理由。

首次按名称直接访问尚未缓存的父级时，SDK 通过逐层 `ListChildren` 找到规范路径。Provider 的 `ResolvePath` 不等于 SDK 已提供独立的解析 HTTP API；当前不为减少一次往返新增这类入口，须先以真实 E2E 延迟度量决定是否扩展唯一 Engine Catalog 契约。

#### 列表摘要与详情事实

Facade 目录导航与路径解析消费 `EngineCatalogEntry` 的轻量摘要，字段范围统一见[列表摘要与详情边界](../spec/addp引擎插件接口规范.md#列表摘要与详情边界)。字段、几何列／CRS、统计等详情按[EngineCatalogFactsProvider](../spec/addp引擎插件接口规范.md#enginecatalogfactsprovider)的类型与选项契约取得；Facts 响应成功不表示所有可选事实都已请求或返回。

SDK 资源对象的私有 `_facts` 来自目录响应附带的摘要片段，不是公开详情接口，不能据此认定字段与空间事实已经核验。目录或 Facts 成功均不代替后续内容读取的独立授权，Notebook 的实际消费仍沿[Owner 数据访问](../../develop/CLAUDE.md#数据访问与-native-facade)；生成流程的事实复核见[Notebook Copilot](../../develop/CLAUDE.md#copilot-生成与插入)。

#### 目录新鲜度与调用期限

- Session 的签发、期限与撤销统一见[会话授权规范 5.3](../spec/addp授权上下文规范.md#53-notebook-会话授权)；每个 Facade 方法不得重新签发授权。
- Develop 到 System 的一次 Engine Catalog 请求必须同时完成授权校验和 `ListChildren`，不能先调用授权检查 API 再发第二次 Engine Catalog 请求。
- SDK 默认使用单一端到端 deadline，并把取消向 Develop、System 和 Provider 传播；多层调用不能在每一层重新开始完整超时。
- SDK 可以在当前 Python Engine Client 内缓存服务端已经返回的 root 和 branch `EngineCatalogPath`，减少 `tables(schema=...)` 等后续导航的重复列举；不得缓存 children 列表、EngineCatalogFacts、数据内容或失败响应。路径缓存命中不代表当前获权，目录请求仍须当次核验。

#### 读取契约与授权

数据读取沿用同一 Facade，但不使用 Session Authorization 直接访问数据。公共接口与数据模型集中在正式 Provider 规范：

| Facade 读取 | 权威正文 |
| --- | --- |
| 表／collection 的 `head()`、`scan()` | [StoreProvider](../spec/addp引擎插件接口规范.md#storeprovider)：表游标、动态记录游标的分工与 Notebook record transport |
| 图的 `sample()`、`cypher()` | [图样本](../spec/addp引擎插件接口规范.md#enginecatalogfactsprovider)、[GraphQueryProvider](../spec/addp引擎插件接口规范.md#graphqueryprovider)：图结果与普通表格查询的区别 |
| 对象／文件的 `open()`、`read_range()` | [StoreProvider 内容与 range 接口](../spec/addp引擎插件接口规范.md#storeprovider) |
| Topic 的 `stream()` | [ChangeStreamReaderProvider](../spec/addp引擎插件接口规范.md#changestreamreaderprovider)：原生位置、poll、背压与关闭 |

Notebook 消费这些契约时还须遵守：

- 每次查询或扫描由 Develop 生成独立 execution，并通过 Notebook Session Authorization 原子派生只读 Execution Authorization 与执行期 Engine Access；连接信息只在 Develop 受控 Runtime 内使用，不返回 Kernel。
- 通用受控代理的路径及禁止引擎专用旁路的要求统一见[Develop 数据访问](../../develop/CLAUDE.md#数据访问与-native-facade)；Facade 不越过当前 Kernel Session 直接调用 Provider。
- 表的 `head()` 显式限制 `max_rows`；`scan()` 通过服务端 Cursor 和 Arrow IPC 流返回扫描开始时的一致快照，不得使用 `LIMIT/OFFSET` 假装全量流。
- `open()` 返回可关闭的流，`read_range()` 必须显式给出非负 offset 和正 length。Kafka `stream()` 要求显式 `initial_position` 或 partition positions；迭代器关闭、Session 关闭、超时或授权失效都必须取消 poll 并关闭 reader。
- 完整 DataFrame 只能消费同一条 `scan()` 路径；大小估算、解码预算、类型化超限与不返回部分结果的规则统一见[SDK 读取与空间转换](../../common-python/README.md#读取与空间转换)，几何列和源 CRS 的输入前提也在该处维护。
- 长扫描的短租约复核、Session／Family 撤销与授权版本失效处理沿[会话授权规范 5.3](../spec/addp授权上下文规范.md#53-notebook-会话授权)。Notebook 当前不支持断点续读，连接中断后从新快照重新开始。
- `sql()`、`mql()` 和 `cypher()` 都必须显式给出返回上限和超时，Develop 按 Provider 原生语言执行只读请求；任意查询的无界流式读取需要独立 Query Cursor 契约，不得借用表或 collection 扫描接口。SQL 的独立目标与参数准备见[SDK 有界 SQL](../../common-python/README.md#有界-sql-与访问边界)。
- TB 级、需要容错或需要持久化中间结果的算法应转为 Managed Script、GeoPython Workflow 或 Spark Workflow，不在交互 Kernel 中强制全量入内存。

#### 失败语义

错误必须保持可区分且 fail-closed：空列表只表示引擎真实返回零个子项，权限失效、对象不存在、不支持、超时和 Provider 故障都不能降级为空列表或占位对象。Provider 的错误类别、Go 因果链与敏感信息保护统一见[Engine Catalog 错误契约](../spec/addp引擎插件接口规范.md#engine-catalog-错误契约)；下表保留 Notebook Engine Catalog API 的稳定 `error_code`、会话专用拒绝与 SDK 异常映射：

本表只描述当前 Kernel Session 的 `catalog/children` 目录错误；引擎发现 `engines.list()` 与业务数据读取的异常分别判断。SDK 不自动重试目录请求、不调度退避，也不自动重新打开 Session；目录分页产生的多次 HTTP 请求不是错误重试。末列描述调用者的显式处理，不允许原样循环重放参数、会话、权限、目标或能力错误。

当前目录错误出口只提供 `error`、`error_code`，未提供 `retry_after` 或 `Retry-After`，SDK 也不消费这些提示。平台的[HTTP 重试提示](../spec/api/AI-Agent友好性.md#agent-与-sdk-错误响应增加-error_type)是可选契约，不能由通用示例推定此接口已实现。

| HTTP | `error_code` | SDK 语义 | 调用者显式处理 |
| --- | --- | --- | --- |
| 400 | `engine_catalog_request_invalid` | 参数或路径无效 | 修正参数或路径 |
| 401 | `notebook_session_unavailable` | Kernel Capability 或 Session 已失效 | 重新打开 Session，不复用失效能力 |
| 403 | `notebook_engine_catalog_forbidden` | Notebook 会话授权、Membership 或 Permission 已失效 | 核清当前会话与权限，不绕过拒绝 |
| 404 | `engine_not_found` / `engine_catalog_entry_not_found` | Engine 或原生对象不存在 | 核实目标与当前可见范围 |
| 422 | `engine_catalog_operation_unsupported` | Engine capabilities / Engine Catalog Model 不支持该方法 | 核实当前能力与目录模型，不伪造支持 |
| 502 | `engine_catalog_control_plane_failed` | Develop 到 System 的服务认证、协议或响应异常 | 仅由调用者显式重试 |
| 502 | `engine_catalog_provider_failed` | Provider 返回未分类上游错误 | 仅由调用者显式重试 |
| 503 | `engine_unavailable` | Engine 当前不可用 | 可由调用者显式重试 |
| 504 | `engine_catalog_timeout` | 端到端 deadline 到期 | 可由调用者显式重试 |

---

## 五、当前支持的引擎

下表按能力模型归纳引擎族，不等同于注册弹窗的展示分类。注册界面按插件描述的 `registration_group` 分组：`tabular` 显示“关系型数据库”，Business Spark 显示在“计算引擎”（`compute`）中，只承担计算职责；Spark Runtime 的查询与工作流接口共用现有内置服务。旧表目录声明按上述迁移约束移除。

| 引擎族 | 引擎 |
| --- | --- |
| 表格型 | PostgreSQL、Oracle、MySQL、OceanBase、openGauss、KingbaseES、GaussDB（只读首版）、TiDB、Doris、ClickHouse |
| 动态 schema 记录集合型 | MongoDB |
| 图数据库 | Neo4j、FalkorDB |
| 对象存储 | MinIO、S3、RustFS |
| 文件系统 | NFS |
| 消息流 | Kafka（common 插件与 Transfer keyed JSON -> PostgreSQL/MySQL continuous v1 已实现，Console Wizard 已开放该单一路线） |
| 工作流运行时 | GeoPython Workflow / Spark Workflow、手动注册的 Math Workflow 参考实现、Model3D Workflow、PointCloud Workflow、SuperMap Workflow，及用户自研扩展工作流运行时 |
| 脚本/Notebook | Jupyter |
| AI 推理运行时 | ADDP Inference Runtime（统一承载在线厂商连接与内网模型服务） |

---

## 六、调用原则

- 模块启动、健康检查和 readiness 不查询或探测可选 Engine Instance；引擎存在性与可用性只在后台协调和具体业务调用阶段处理。模块自身必需 Infra 的健康状态仍按模块部署契约判定。
- 上层模块优先按 capabilities 判断可用性，不按 `engine_type` 硬编码功能入口。
- `engine_family` 只保留粗分类意义；涉及 Engine Catalog 层级、leaf 术语和 Meta 扫描编排时，统一以 `EngineCatalogModelSpec` 与 provider 组合为准。
- Meta 的扫描目标字段使用 `catalog_paths` 表达文件系统、对象存储等 Engine Catalog model 下的路径；该线上字段由 Engine 上下文限定并保留。
- 目录发现统一走 `EngineCatalogProvider.ListChildren`。
- Engine Catalog leaf facts 统一走 `EngineCatalogFactsProvider.DescribeEngineCatalogFacts`。
- 查询统一走对应 runtime provider。
- 旧 `ListSchemas/ListTables/ListColumns/ListBuckets/ListCollections` 只能作为插件内部 helper，不作为上层契约。
- 引擎能力只表达引擎自身 native 能力与 common/engine provider 能力；Transfer、Manager 预览等模块适配状态不进入 `engine.capabilities/v1`。
- 工作流算子发现和执行通过 `WorkflowRuntimeProvider`；算子列表、参数、端口等动态能力不写入 capabilities。
- 交互式 SQL、Workflow 和 Jupyter 的数据访问权限来自本次执行发起者；已发布查询服务的权限来自其冻结的数据源绑定和公开/私有访问策略。调用方必须创建绑定 execution 的短期 Execution Authorization，再由 Runtime Service Principal 消费；Runtime 身份、服务创建人和 Engine 创建人都不是业务授权来源。
- Runtime Service Principal 只负责机器认证、心跳、控制面注册和消费匹配 audience 的 Execution Authorization。除显式平台自动任务外，不授予通用 Tenant 数据权限或通用明文 Engine 读取权限。
- Develop、Agent、Copilot、Manager 等调用方发现可用 Runtime Engine Instance 时只读取 Engine Runtime Descriptor。Descriptor 只暴露实例身份、能力和工作流、脚本、联邦查询、AI 推理运行时的 `protocol/host/port`；数据引擎明文连接只能在消费 Execution Authorization 时按单个 Engine 即时取得。
- Jupyter 必须由 Develop 创建受控计算会话，不向 Notebook 注入长期明文 Engine 连接，不直接返回共享 Lab 作为数据访问主路径。Notebook 只能获得按 Execution Authorization 收窄的临时访问能力。
- Kafka topic 通过 `service -> topic` Engine Catalog 暴露；partition 只作为 ChangeStreamReader assignment、position 和 diagnostics，不进入资源树。
- 业务 Kafka 是 System Engine；Infra Kafka 来自 ADDP 部署配置，不注册 Engine Instance，但复用相同 Kafka client/reader 底层实现。
- HighGo V4.5 以独立 `highgo` 身份接入，固定第三方 SM3 驱动和 PostgreSQL 方言；开放非空间目录、只读能力和经隔离认证的建表准备／批量写入／COPY 事务会话；可见普通表删除与写会话事务内替换复用共享 PostgreSQL Provider，任意写 SQL、upsert、CDC 和空间能力仍不开放。驱动来源、验收边界和未开放范围见《数据引擎扩展指南》，不将接入阶段等同于完整产品认证。
- GaussDB 以独立 `gaussdb` 身份和固定纯 Go 驱动接入，首版只开放非空间目录、字段及有序主键 Facts、批次／会话读取和参数化只读 SQL；System 登记、Meta 扫描、Manager 预览按各自 T2／T4 实际结果认定。它只组合已验证的 PostgreSQL 协议方法，不继承写入、COPY、TableResult、watermark、空间、CDC 或关系 enrichment 能力。
- SQL metadata 复用只允许在事实来源和语义一致的引擎家族内发生，例如 MySQL、OceanBase MySQL 模式、TiDB 和 Doris 共享 `information_schema` helper；openGauss 与 KingbaseES 只在各自真实介质门禁已认证的范围内显式转发 PostgreSQL wire/catalog 实现，未认证的厂商方言、系统 schema 和扩展能力仍由独立插件拥有。共享协议或 SQL 方言不改变 `engine_type`；所有方言差异必须由 `SQLDialectProvider.SQLDialect()` 声明，上层不维护兼容引擎白名单。
- AI 调用统一走 `InferenceRuntimeProvider` 和 `addp.inference/v1`。调用方不得直连 OpenAI、DashScope、Ollama 或其他厂商协议，也不得读取厂商 API Key。
- 第一版只允许一个 active、平台内置且声明 `compute.inference.supported=true` 的 Inference Runtime Engine Instance。实例发现与选址拒绝规则统一见[推理技术路线](<../spec/addp AI推理接口规范.md#一目标与唯一技术路线>)，调用身份与 Provider 边界见[Runtime Provider](../spec/addp引擎插件接口规范.md#runtime-provider)。
- `compute.inference` 只声明 Runtime 支持的统一操作和输入模态，不保存动态 Provider、Deployment 或 Profile 列表；动态资源由 Inference 控制面查询。
- Inference Runtime Instance 按网络区域、安全域、GPU 集群、故障域或 SLA 拆分，不按厂商、账号或模型拆分。第一版一个 Model Profile 只绑定一个 Deployment，禁止隐藏 fallback。

Inference 接入和调用的实际覆盖按[验证要求](<../spec/addp AI推理接口规范.md#九验证要求>)与对应部署证据分别认定；受控上游测试不代替新代码部署后的真实厂商调用，未执行、失败或未覆盖项不计为通过。
