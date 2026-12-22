# ADDP 企业资源目录体系图

本文定义 ADDP 企业资源目录（Enterprise Catalog）的概念边界、事实所有权和用户视图。实现约束见 [企业资源目录实现规范](../spec/addp企业资源目录实现规范.md)。

## 一、为什么需要独立 Catalog

Meta 能回答“技术上扫描到了什么”，Standard 能回答“企业语义是什么”，Asset 能回答“哪些治理成果已经发布”。三者之间仍缺少一个稳定的企业资源身份和关联层，用来回答：

- 企业当前有哪些资源；
- 这些资源在业务上叫什么、是什么意思；
- 由哪个部门和哪些人员负责；
- 资源与业务域、术语、数据元之间如何关联；
- 来源消失、迁移或重命名后，既有治理历史如何延续；
- 哪些资源仍待治理，哪些已经可以被组合为资产。

ADDP 因此设置独立 `Catalog` 模块。Catalog 不接管专业模块 CRUD，也不把技术资源树改造成业务目录树。

## 二、核心对象

```mermaid
erDiagram
    CATALOG_ENTRY ||--o{ SOURCE_BINDING : "代表来源及历史"
    CATALOG_ENTRY ||--o{ CATALOG_COMPONENT : "包含字段或组件"
    CATALOG_ENTRY ||--o{ SEMANTIC_ASSOCIATION : "应用业务语义"
    CATALOG_ENTRY ||--o{ RESPONSIBILITY : "分配责任"
    CATALOG_ENTRY o|--o{ CATALOG_ENTRY : "推荐继任"
    CATALOG_ENTRY ||--o{ ASSET_COMPONENT : "被资产组合"

    CATALOG_ENTRY {
      uuid id PK
      uint tenant_id
      string entry_type
      string entry_status
      string governance_status
      string visibility
      bigint version
    }
    SOURCE_BINDING {
      uuid id PK
      string source_module
      string source_type
      string source_identity
      string source_status
      string source_version
    }
    CATALOG_COMPONENT {
      uuid id PK
      string component_key
      string component_status
    }
```

- `CatalogEntry` 是企业资源目录稳定身份。它独立于当前物理路径、工作区和资产发布状态。
- `SourceBinding` 是 CatalogEntry 与专业资源之间的权威绑定及历史。关联只保存在 Catalog。
- `CatalogComponent` 是字段或内部组件级从属对象，默认不成为顶级企业目录条目。
- `StandardMapping` 是 CatalogComponent 到确定数据元修订的可审核关系事实，记录来源、置信度、证据、审核状态和并发版本；AI 只能生成候选，审核通过后才进入企业落标覆盖率和数据字典；Quality 方案不是该审核流程的下游必经步骤。
- 条目级业务语义关联、责任关系、治理状态和推荐继任关系以 CatalogEntry 为锚点；字段级落标关系以 CatalogComponent 为目标，不提升为顶级 CatalogEntry。

Catalog 不提供任意 `CatalogRelation` 或可配置关系类型。当前唯一由 Catalog 拥有的跨条目关系是弃用条目指向一个推荐继任项：它表达“两个不同企业身份之间的治理迁移建议”，不表达数据血缘、专业依赖、同义词或同一身份合并。

Meta DataItem fingerprint 是技术资源的定位身份；`CatalogEntry.id` 是企业目录身份。二者不能互相替代，也都不是数据访问授权。源数据规则针对 Tenant 内由 Engine 与完整 EngineCatalogPath 确定的逻辑资源，不跟踪源端每次物理创建；外部同名重建保持逻辑目标，访问仍核验当前有效规则。

## 三、模块事实所有权

```mermaid
flowchart LR
    System["System / IAM\nTenant、组织、主体、AuthContext"]
    Meta["Meta\nDataItem、技术元数据、变化游标"]
    Standard["Standard\nDomain、Glossary、Element 等定义"]
    Security["Security\n安全分类分级、Finding、Assessment、Policy"]
    Workbench["Workbench\n已发布 Data Application"]
    Catalog["Catalog\n企业目录身份、来源绑定、语义关联、StandardMapping、责任、搜索"]
    Manager["Manager\n技术资源树、预览、剖析、内容检索"]
    Asset["Asset\n资产组合、发布、授权、运营"]
    Portal["Portal\n已发布资产消费"]

    System -->|"身份与组织公开契约"| Catalog
    Meta -->|"DataItem 变化与读取契约"| Catalog
    Standard -->|"语义对象读取契约"| Catalog
    Security -.->|"当前用户权限下的安全专业事实"| Catalog
    Workbench -->|"已发布应用变化与读取契约"| Catalog
    Catalog -.->|"业务摘要与导航"| Manager
    Catalog -->|"可选择的目录对象"| Asset
    Asset -->|"已发布资产"| Portal
    Meta -->|"ResourceLocator 与技术事实"| Manager
```

箭头表示事实消费方向，不表示数据库外键或启动顺序。除 System 和自身必需 Infra 外，Catalog 不把任何业务模块可达性作为启动或 Ready 条件；其他模块也不得把 Catalog 作为自身启动或 Ready 条件。

事实边界固定为：

| Owner | 权威事实 |
| --- | --- |
| Meta | DataItem fingerprint、路径、结构、格式、扫描与技术元数据 |
| Standard | 业务域、术语、数据元、指标和码值等业务语义定义 |
| Security | 敏感数据类型、安全分类分级、敏感发现、资源安全评估、保护策略和 Owner-specific 保护投影 |
| Workbench | Data Application 草稿、Component、布局、参数绑定、不可变 Revision、发布状态和运行入口 |
| Catalog | CatalogEntry、来源绑定、具体资源的语义关联、字段/组件到确定标准修订的 StandardMapping、责任、治理状态和目录可见性 |
| Manager | 预览、剖析、快显、内容读取和内容检索 |
| Asset | 资产身份与版本、CatalogEntry 组合、AssetCategory 多级资产目录、发布、申请、授权、评价和运营 |
| System / IAM | Tenant、Department、Project Group、User、成员关系和 AuthContext |

Catalog 可以保存专业资源的最小“已观察摘要”用于列表、搜索和离线展示，但该摘要是可重建投影，不是专业事实源。Meta 和 Standard 不保存 `catalog_entry_id` 反向投影。

Catalog 的语义关联与治理能力是平台语义体系的一部分，不等同于完整语义层或指标执行平台。Standard 定义可复用语义和指标，Model 维护业务与逻辑模型，Meta 提供物理事实，Catalog 维护资源应用关系；统一语义查询、计划编译与指标执行必须形成各自明确的消费契约，不能由目录搜索、同域共现或已有固定 SQL 推断。跨模块查询能力应从真实用例推进，不为补齐概念预建独立 Semantic Runtime。

Security 与 Catalog 是 Meta 事实的并行消费者，不构成先后流程：Catalog 消费全量可恢复变化建立企业目录身份，Security 只精确读取显式纳管目标的必要事实。Security 事实直接绑定 owner 稳定专业资源引用；Catalog 建档后通过 SourceBinding 联邦展示，不要求 Security 将事实迁移或改绑到 CatalogEntry ID。Catalog 不存在不得阻止 Manager 等 Owner 执行已生效的保护投影。

## 四、自动建档与生命周期

所有被 Meta 正式识别并持久化的 DataItem 都自动获得一个最小 CatalogEntry。自动建档只代表企业资源盘点中存在该身份，不代表已经完成业务编目、获得内容访问权或形成资产。

Workbench Data Application 只有在首次发布不可变 Revision 后才自动获得 CatalogEntry；私人未发布草稿不进入企业资源盘点。CatalogEntry 标识应用聚合根而不是单个 Revision，重新发布和下线沿用同一企业身份。

```mermaid
stateDiagram-v2
    [*] --> discovered: DataItem 首次进入变化源
    discovered --> curated: 补齐业务定义与基本责任
    curated --> certified: 治理确认
    certified --> curated: 撤销认证并保留编目事实
    certified --> deprecated: 不再推荐
    curated --> deprecated: 不再推荐

    state 来源状态 {
      [*] --> active
      active --> missing: 来源消失
      missing --> active: 显式重绑或来源恢复
    }
```

来源状态、治理状态、目录记录状态和资产发布状态相互独立：

- `source_status`：`active` / `missing`；
- `governance_status`：`discovered` / `curated` / `certified` / `deprecated`；
- `entry_status`：`active` / `merged`；
- 资产 `draft` / `published` / `offline` 状态只属于 Asset。

物理路径变化产生新的 fingerprint。平台不得通过名称或结构相似度自动猜测重命名；治理人员可以通过显式重绑把新来源接到原 CatalogEntry，并把临时 CatalogEntry 留作指向原身份的 `merged` 墓碑。

上述重绑维护企业目录身份与关联历史，不转移源数据授权。Catalog 编辑业务名称不修改来源表名，不提供来源表改名功能。源数据授权按 ADDP 中登记的逻辑资源处理：用户未在 ADDP 改变绑定或规则时，外部同名重建不自动改变原授权；不同路径或不同 Engine 的规则不自动跟随重绑。接入本身不授权修改源库，也不要求安装源端身份记录或触发器。具体访问仍须通过当前功能权限、有效资源规则及安全条件。

推荐继任表达弃用后的替代建议，同 Tenant 的旧条目与推荐项仍是两个企业身份；旧条目保留独立读取和历史，不自动跳转，不能按 `merged` 处理。目标资格、权限与维护规则见[推荐继任关系](../spec/Catalog业务语义与责任.md#35-推荐继任关系)。

认证确认同一 CatalogEntry 的当前聚合版本及已审核 StandardMapping；认证期间编目事实和映射写入冻结，修订必须经“撤销认证 → 编辑编目 → 重新认证”，不新增认证副本或企业身份。独立认证权限、原因、版本推进和领域审计见[治理状态转换](../spec/addp企业资源目录实现规范.md#41-治理状态转换)，映射冻结规则见[Standard 语义关联](../spec/Catalog业务语义与责任.md#31-standard-语义关联)。

已弃用条目仍可在当前读取与编目维护权限内仅移交责任，保持弃用及其他事实冻结；责任部门变化影响目录发现范围，不授予数据读取或共享批准权。撤销弃用另需弃用权限与原因，只回到 `curated`，清除当前推荐继任并保留审计，不恢复认证、源数据访问或资产发布。两项操作各自推进同一聚合版本，写入边界见[治理状态转换](../spec/addp企业资源目录实现规范.md#41-治理状态转换)。

## 五、组织、协作和 Workspace

Department 表达长期组织责任，Project Group 表达阶段性协作，User 表达具体责任人或参与者。它们影响责任、权限和视图，但都不决定 CatalogEntry 是否存在。

- CatalogEntry 不归属于 Workspace；
- `curated` 及以上条目必须有可移交的责任部门，不能只归个人；
- Department 或 User 变为不可引用时，Catalog 保留责任历史、标记待移交并形成治理队列；修复仍通过 CatalogEntry 完整责任聚合完成；
- Project Group 可以拥有目录集合、草稿、任务和临时协作范围；
- “我的目录”由当前 User 的责任、任务、收藏、关注和最近访问动态形成；
- 当前跨模块评估结论是不新增统一 Workspace 实体，不预建模块或 `workspace_id`。

“我的目录”当前由责任、收藏和关注动态形成；治理任务沿用责任治理队列，最近访问归 Console，Catalog 不复制 Console 的最近访问事实。个人标记和 Project Group 集合均不改变 CatalogEntry。集合访问取当前 Tenant 功能 Permission、有效项目组成员关系和条目可见性的交集，不使用组织范围角色分配，也不从成员关系取得功能或源数据读取权。个人关系见[个人目录视图](../spec/Catalog业务语义与责任.md#33-个人目录视图收藏与关注)，集合事实见[Project Group 目录集合](../spec/Catalog业务语义与责任.md#34-project-group-目录集合)；组织名称按[API 契约](../spec/addp企业资源目录实现规范.md#六catalog-api-契约)动态读取，不进入 Token 或 Catalog 副本。

只有当 Catalog、Develop、Model、Quality 等多个 owner 模块在同一端到端用例中确实需要共享同一稳定身份、成员边界、创建/关闭生命周期、工具或运行环境和跨模块产物集合，且 System Project Group 加模块自有聚合无法在不复制事实的前提下表达时，才重新评估独立 Workspace 能力。引擎插件中的 `SpatialWorkspace` 是 Engine Instance 技术能力事实，与企业协作 Workspace 无关。

## 六、目录视图与搜索

企业资源目录不是一棵单一树，采用“主业务域 + 分面筛选 + 关系导航”。Standard Domain 表达少量、稳定的治理责任边界；Department、来源系统、对象类型、责任、治理状态、质量和鲜活度等作为分面。Catalog 不为满足门户导航而扩张 Domain 层级，也不持久化一棵通用企业资源树。

| 搜索能力 | Owner | 目标 |
| --- | --- | --- |
| 技术资源树搜索 | Meta | 在引擎、node 和 DataItem 中按技术路径定位 |
| 企业元数据搜索 | Catalog | 按业务语义、责任、治理和关系发现企业资源 |
| 内容、全文、向量和空间检索 | Manager | 查找 DataItem 内容并进入预览或分析 |
| 已发布资产搜索 | Asset | 查找可申请、授权和运营的正式资产 |

这些能力可以共用 Meilisearch 基础设施，但必须使用不同索引、文档语义和权限过滤。搜索索引始终是可重建投影。

Catalog 提供三个权限感知视图：

1. 已编目资源：Catalog 的默认业务视图，查看允许发现的 `curated`、`certified` 和 `deprecated` 条目；即使调用者拥有盘点权限，也不因此默认混入 `discovered` 条目。“已编目”不表示均已认证或发布为资产。
2. 资源盘点：只对同时具有 `catalog.entry.read` 和 `catalog.inventory.read` 的治理、技术人员开放，查看允许发现的 `discovered` 及以上条目；自动建档的 DataItem 全量可查，但只在该视图中默认进入结果集。
3. 资产门户：消费者通过 Asset / Portal 的 AssetCategory 多级资产目录查看已发布资产，不直接浏览 Catalog 全量盘点。

目录引用使用稳定 ID，面向用户显示 owner 动态解析的名称，不把 ID 当作业务文案。Catalog 只计算当前可见条目所需的引用范围；名称、编码、类型与状态仍归 Standard / System，不复制 owner 全量事实。名称选择器和列表展示规则见[API 契约](../spec/addp企业资源目录实现规范.md#六catalog-api-契约)；owner 短时不可达不阻塞 Catalog 列表、启动或 Ready。

编目候选由 Catalog 唯一远程入口使用 `addp-catalog` 身份向事实 owner 搜索分页，候选不落库；推荐继任与治理任务筛选复用 CatalogEntry 搜索。失败必须明确显示不可用，不回退裸 ID 输入或 owner 全量副本。可选对象、Permission 和分页边界统一见[候选与展示契约](../spec/addp企业资源目录实现规范.md#六catalog-api-契约)，该机器身份不替代专业详情的当前 User 判权。

资源盘点仍使用 Catalog 的分面与分页列表，不在 Catalog 重建 Engine—Node—DataItem 技术资源树；技术路径树继续归 Meta / Manager。

治理覆盖率也是资源盘点的动态读模型：Catalog 直接聚合当前 CatalogEntry、语义关联、责任和组件已审核 StandardMapping，按适用对象计算分母，不保存第二份覆盖率投影。它回答“企业目录治理完成到什么程度”，不替代 Quality 数据质量评分，也不推断 owner 专业模型是否完整。

覆盖率下钻得到的目录治理缺口只是当前事实的查询结果，不自动形成待办。当前责任治理队列只处理既有关联的部门或人员失效所派生的责任移交任务，不是全部待治理资源的清单。

目录详情中的影响分析采用联邦组合：Meta 提供血缘，Model / Standard 提供专业关系，Catalog 提供推荐继任和来源绑定解析。前端始终使用当前 User Token 查询事实 owner；Catalog 只把 owner 节点的稳定来源身份解析到当前可见 CatalogEntry，便于继续目录导航。三类关系保留各自 owner、方向、类型和证据，不合并为无来源的通用边，也不在 Catalog 复制专业关系。

### 业务域总览与标准资源

业务术语、数据元、码值集、标准文档和指标均按 Standard 稳定身份进入企业资源盘点；各修订不另建条目。Standard 唯一维护专业定义，Catalog 保留目录责任和治理。资源浏览仅提供业务域上下文及同一权威目录列表；独立“业务域总览”复用目录计数与下钻，并按事实 owner 分组展示明确的一跳标准引用，保留本域目标并标明归属，使展示与 owner 分页一致。Quality 区仅展示本域负责的规则、方案、待处理问题三项权威数量和专业入口，不列具体对象；其规则、方案、问题及评分不成为 Catalog 事实。展示与权限口径见[业务域总览与资源浏览](../spec/addp企业资源目录实现规范.md#44-业务域总览与资源浏览)，来源身份与修订见[五类标准接入](../spec/Catalog来源同步与影响分析.md#55-standard-五类专业资源变化与动态引用)。

## 七、端到端主线

```mermaid
flowchart LR
    Scan["Meta 扫描并持久化 DataItem"] --> Change["Meta DataItem 可恢复变化源"]
    Change --> Ensure["Catalog 幂等建立 CatalogEntry"]
    Ensure --> Curate["业务编目、语义关联和责任确认"]
    Curate --> Compose["Asset 选择一个或多个 CatalogEntry"]
    Compose --> Publish["Asset 发布"]
    Publish --> Consume["Portal 申请与消费"]
```

AssetCategory 与 Catalog 的组织方式相互独立：Catalog 组织和治理 CatalogEntry，AssetCategory 只对已发布 Asset 提供面向消费者的多级导航。Asset 可以组合跨业务域的多个 CatalogEntry，因此其分类由发布人显式确认，不能照搬任一组成条目的 Domain 或企业目录视图。消费者选择任一 AssetCategory 时，目录浏览范围包含该节点及全部后代节点中的已发布 Asset；后台资产工作台的分类筛选仍表示资产的直接归属，不能把两种语义混为一条管理查询。

AssetCategory 的父子关系不是独立关联实体，而是目录节点聚合状态的一部分。调整目录位置必须与名称、说明、排序和并发版本作为一次完整更新；只能选择同 Tenant 的非自身、非后代节点作为新父目录，也可显式选择根目录。前端展示目录名称和层级，稳定 ID 只作为选项值传递。

这是一条唯一主路径。不得把业务元数据写回 Meta，不得让 Asset 绕过 Catalog 自动发现专业资源，也不得用 Manager 技术资源树替代企业目录。

## 八、相关文档

本图说明能力与职责，不代表当前版本已验收。最低覆盖见[最小验收要求](../spec/addp企业资源目录实现规范.md#十二最小验收)，方法和分版本证据见[Catalog 验证导航](../../catalog/CLAUDE.md#验证导航)；未运行、失败和未覆盖项分别认定。

- [ADDP 术语表](addp术语表.md)
- [ADDP 核心概念关系图](addp核心概念关系图.md)
- [ADDP 模块架构图](addp模块架构图.md)
- [企业资源目录实现规范](../spec/addp企业资源目录实现规范.md)
- [企业资源目录能力专题：剩余工作](../plan/ADDP企业资源目录能力专题.md)
