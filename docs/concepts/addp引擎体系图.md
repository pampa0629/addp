# ADDP 引擎体系图

本图说明引擎概念与调用链。实现见[插件接口](../spec/addp引擎插件接口规范.md)、[能力声明](../spec/addp引擎能力声明规范.md)和[路径语义](../spec/addp存储引擎路径体系规范.md)。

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

### Doris 只读副本登记

原库与副本均为独立的 Doris 实例。System 在注册原库或编辑已有原库时可同时登记新副本，或选择未绑定的已登记只读副本。一次事务只关联一项，后续可追加。由副本记录原库永久 ID。不可将普通实例直接改为副本，不允许级联、跨租户、同一连接或改绑。单独登记的副本可以暂不关联。关联管理要求租户数据授权管理权限以及相应引擎的创建或编辑权限。

只读角色随实例保留，停用、恢复、连接编辑和能力刷新不改变角色。副本不作为普通执行目标，不分发给业务模块直接连接。登记使用单独的只读账号，部署方仍须单独验证物理身份、封存和实际权限。关联不复制数据、不签发授权、不批准 Trino 来源。原库失效时不可据此关系读取副本。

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

按模块核对调用方向、运行时与数据源绑定。

<a id="spark-集群与内置运行时边界"></a><a id="duckdb-联邦查询-runtime-边界"></a><a id="develop-notebook-引擎绑定边界"></a><a id="notebook-原生引擎门面"></a><a id="原生表达与-sdk-注册状态"></a><a id="单对象导航与路径来源"></a><a id="列表摘要与详情事实"></a><a id="目录新鲜度与调用期限"></a><a id="读取契约与授权"></a><a id="失败语义"></a>[引擎模块消费关系](引擎模块消费关系.md)

## 五、当前支持的引擎

下表按能力分族。注册弹窗按 `registration_group` 展示，`tabular` 对应“关系型数据库”，Business Spark 归“计算引擎”（`compute`），只负责计算。Spark Runtime 的查询与工作流共用内置服务。旧表目录声明按前述迁移约束移除。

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
