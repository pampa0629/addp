# ADDP 企业资源目录实现规范

版本：v1.15-draft
更新日期：2026-10-22

本文定义 Catalog 模块的身份、数据、变化、API、权限、搜索和运行契约。概念边界见 [企业资源目录体系图](../concepts/addp企业资源目录体系图.md)。

> 共享办理沿[授权上下文规范 5.5.5](addp授权上下文规范.md#555-直接授权业务批准与明确交接)。旧许可退出及验证见[System 直接授权简化](../../system/docs/IAM数据模型与迁移规范.md#直接授权简化2026-10-31)。历史页面、许可及开发记录仅证明其固定版本。

## 一、适用范围与原则

自动建档来源为 Meta DataItem、Model Entity／LogicalTable、Standard 五类对象、Service QueryService、Develop 可复用成果和 Workbench 已首发应用。Standard Domain、Glossary Term、Element 也可作语义引用。Quality 只供动态摘要。当前无统一 Workspace 或 workspace_id。

Catalog 管目录身份、责任、关联与可见性。专业事实留 Owner，仅存[最小观察摘要](#22-sourcebinding)，使用公开 API，不跨 Schema 建外键或查询。

业务依赖的启动边界见[运行与基础设施](#十运行配置与基础设施)。Meta 沿[唯一变化源](Catalog来源同步与影响分析.md#51-唯一传输路线)至少一次投递。[旧 Asset 发现迁移](#十一数据库迁移与旧路线删除)。

## 二、身份与聚合边界

### 2.1 CatalogEntry

`CatalogEntry` 是可独立读取和编辑的聚合根，公开 ID 使用 UUID，创建后永久不复用。数据库表 `catalog.entries` 至少包含：

| 字段 | 约束 | 语义 |
| --- | --- | --- |
| `id` | UUID PK | 企业目录稳定身份 |
| `tenant_id` | 非空、索引 | Tenant 隔离事实，不接受调用方提交 |
| `entry_type` | `data_item` / `business_entity` / `logical_model` / `metric` / `data_service` / `development_artifact` / `data_application` / `glossary` / `element` / `code_set` / `standard_document` | 企业目录对象类型 |
| `entry_status` | `active` / `merged` | 目录记录是否仍为规范身份 |
| `merged_into_entry_id` | nullable UUID | `merged` 墓碑指向的规范条目 |
| `recommended_successor_entry_id` | nullable UUID | 弃用条目可选指向的推荐继任 CatalogEntry |
| `business_name` | nullable | Catalog 拥有的业务名称；空时展示来源投影名 |
| `business_description` | nullable text | 业务说明 |
| `governance_status` | 四值枚举 | `discovered` / `curated` / `certified` / `deprecated` |
| `visibility` | 三值枚举 | `inventory` / `department` / `tenant` |
| `version` | 非空 BIGINT，从 1 开始 | 聚合根乐观并发版本 |
| `created_at` / `updated_at` | UTC | 审计时间 |

merged 仅保留墓碑及 `merged_into_entry_id`。调用方解析到规范条目，不能重新编目、认证或供新资产选择。已有业务关系、审计或外部引用的条目禁止物理删除。

`recommended_successor_entry_id` 为弃用治理建议，保留旧详情和审计，不自动跳转或转移来源。归并身份使用 merged_into_entry_id。[推荐继任](Catalog业务语义与责任.md#35-推荐继任关系)。

### 2.2 SourceBinding

`catalog.source_bindings` 保存来源绑定及历史：

| 字段 | 约束 |
| --- | --- |
| `id` | UUID PK |
| `tenant_id` / `catalog_entry_id` | 非空；只引用 Catalog 自身表 |
| `source_module` | `meta` / `model` / `standard` / `service` / `develop` / `workbench`；后续由规范显式扩展 |
| `source_type` | `data_item` / `entity` / `logical_table` / `metric` / `query_service` / `dev_task` / `data_application` / `glossary` / `element` / `code_set` / `document` |
| `source_identity` | Meta DataItem fingerprint，Model / Standard / Service / Develop 公开正整数 ID 的规范十进制字符串，或 Workbench Data Application 规范小写 UUID |
| `source_status` | `active` / `missing` |
| `source_version` | owner 变化源给出的可排序单调版本字符串 |
| `bound_at` / `missing_at` | UTC |
| `replaced_binding_id` | nullable UUID，自身历史关联 |
| `missing_reason` | nullable 稳定枚举 |
| `observed_snapshot` | JSONB，最小可重建专业摘要 |
| `observed_at` | UTC |

数据库必须保证：
- 同 Tenant 的 `{source_module, source_type, source_identity}` 可有多条历史绑定，最多一条当前有效；每个 `active` CatalogEntry 最多一个当前 `active` SourceBinding。

`observed_snapshot` 随 source_version 与 observed_at 保存最后观察，仅供列表、搜索及失效解释。来源缺失或不可达时保留观察时间。当前专业详情按[联邦读取][doc1]，快照不可恢复专业内容。

| 来源 | 最小观察字段 |
| --- | --- |
| Meta | 名称、类型、引擎 ID、Meta Item ID、结构摘要、扫描深度和必要展示字段 |
| Model | 名称、编码、对象种类、专业生命周期、逻辑模型角色、分层和必要的 owner 引用 ID |
| Standard 五类 | 名称、编码、类型、展示修订 ID／号／状态、当前生效标记、定义完整标记、适用范围、生命周期及必要的 Domain、Category、Unit ID |
| Service QueryService | 标题、服务名、状态、配置类型、访问模式与必要 Engine ID |
| Develop DevTask | 名称、说明、开发类型、专业状态与必要 Engine ID |
| Workbench Data Application | 当前发布 Revision 的名称、说明、发布状态、Revision Number 和规范运行路径 |

完整 attributes、实体属性与逻辑字段、指标定义／公式／派生配置、SQL、协议与输出契约、Consumer Descriptor、Develop `content`、DAG、参数、执行与物化配置、应用组件／布局／参数绑定／Revision 快照、专业关系及内容数据留在 owner。

### 2.3 CatalogComponent

`catalog.components` 是 CatalogEntry 聚合内的字段或组件：

- `id` 使用 UUID；
- `component_key` 在条目内唯一，第一阶段来自 Meta 结构字段的规范名称；
- `component_status` 使用 `active` / `missing`；
- 组件没有独立 `version`，所有变更使用 CatalogEntry `version`；
- 字段重命名不做模糊跟随；需要保留语义历史时使用显式组件重绑；
- 没有结构字段的 DataItem 不强制创建组件。

组件不是顶级 CatalogEntry，不进入 Asset 选源主列表。

## 三、业务语义与责任模型

按概念、责任关系和成员身份核定操作。个人目录与项目组集合分别管理。

<a id="31-standard-语义关联"></a><a id="standardmapping-候选与审核"></a><a id="standardmapping-展示与精确读取"></a><a id="旧映射迁移"></a><a id="专业关系归属"></a><a id="32-责任关系"></a><a id="责任治理队列"></a><a id="321-责任与实际数据授权"></a><a id="授权职责与直接授权"></a><a id="责任历史与来源身份"></a><a id="业务确认与不可变决定"></a><a id="接收方选择与办理候选"></a><a id="准备绑定与可信依据"></a><a id="本人办理历史"></a><a id="受理分界与办理窗口"></a><a id="受理核清与自动续办"></a><a id="共享历史与签发结果"></a><a id="业务授权工作区"></a><a id="接收方名称解析"></a><a id="33-个人目录视图收藏与关注"></a><a id="34-project-group-目录集合"></a><a id="35-推荐继任关系"></a>[Catalog业务语义与责任](Catalog业务语义与责任.md)

## 四、状态与可见性

### 4.1 治理状态转换

转换前核当前可见性、版本和[操作权限](#八权限与审计)。仅允许下列转换。

| 转换 | 条件和影响 |
| --- | --- |
| discovered → curated | 填业务名称、说明、[适用主域](Catalog业务语义与责任.md#31-standard-语义关联)、责任部门、负责人及至少一名数据管理员 |
| curated → discovered | 原子撤销编目，清自有名称、说明、域、术语、责任与继任，恢复 inventory。保留身份、来源、专业事实、独立映射和审计 |
| curated → certified | 独立认证并审计当前聚合版本和已审核映射集合，不得同改编目、映射或可见性 |
| certified → curated | 说明原因，仅撤认证，方可普通编目后重新认证 |
| curated 或 certified → deprecated | 说明原因，仅改状态和可选推荐继任 |
| deprecated → deprecated | 仅维护推荐继任或经独立责任子资源移交。移交需读取和编目维护权限 |
| deprecated → curated | 说明原因，清推荐继任并留旧关系审计，保留其余编目事实。源访问、源对象、资产发布和认证分别恢复 |

弃用条目的移交提交 version、reason、完整 responsibilities。按 System 当前事实核[责任基数](Catalog业务语义与责任.md#32-责任关系)，锁 active 条目后替换、升版本、终结旧任务并写 `catalog.entry.responsibilities_transferred` 和索引任务，无需 Standard。换部门时提示发现范围变化。

普通编目 `PUT /entries/:id` 只维护 discovered／curated 的完整聚合或撤销编目。认证、撤销认证、弃用、撤销弃用及维护弃用信息统一用 `PUT /entries/:id/governance`，提交 version、目标 governance_status、转换所需的 reason 和可选 recommended_successor_entry_id。

治理事务锁条目核状态、版本后更新字段、升版本，并分别写 `catalog.entry.certified`、`catalog.entry.certification_withdrawn`、`catalog.entry.deprecated`、`catalog.entry.deprecation_withdrawn` 或 `catalog.entry.deprecation_updated`。不替换关联或重新远查关联事实。

### 4.2 目录可见性

`visibility` 与治理状态分离：

- `inventory`：只对具有企业资源盘点权限的治理/技术人员可发现；自动建档默认值；
- `department`：责任部门有效成员和具有盘点权限的人员可发现；
- `tenant`：Tenant 内具有目录读取权限的人员可发现。

`discovered` 只能使用 `inventory`。`curated` 可以选择三种可见性；`certified` 必须为 `department` 或 `tenant`。目录可见不授予底层内容读取、预览、下载、查询或资产使用权。

### 4.3 目录视图

Console“企业资源目录 → 资源浏览”按[治理状态转换](#41-治理状态转换)及权限开放操作。两视图共用事实与索引，DataItem 自动建档后可在盘点开始编目，弃用移交仅编辑责任。

- 已编目资源 `governance` 默认只含 curated、certified、deprecated，盘点权限不改变默认值。
- 资源盘点 `inventory` 另含 discovered，须同时有 `catalog.entry.read` 和 `catalog.inventory.read`。

资源浏览的主域、部门、类型为可分别清除的 URL 筛选。域定义和层级取 Standard；可搜索选项数量沿[分面与导航](Catalog管理与查询接口.md#分面与导航)，列表总数另计名称和高级筛选。

`GET /domains` 持 catalog.entry.read，由 addp-catalog Tenant Service 取 Standard 当前域树（ID、名、编码、定义、父级及层级），含零资源域且不缓存。失联仅关闭定义及全量候选，列表与已引用域分面继续。专业读取另核 standard.domain.read。

普通列表常显名称搜索，来源状态、治理状态、可见性和来源引擎默认折叠。详情优先展示概览与编目，来源身份、owner 事实、联邦读模型、关系与审计分入“专业事实”和“关系与历史”。编辑模式仅展示完整编目表单。

#### 治理缺口入口

两个虚拟入口仅在有盘点权限的资源盘点视图出现，复用 `GET /entries`。

| 入口 | 唯一缺口查询 | 进入时的筛选处理 | 事实边界 |
| --- | --- | --- | --- |
| 业务域导航：待归类 | `view=inventory&coverage_dimension=primary_domain&coverage_state=missing` | 清除名称搜索、已选业务域、责任部门和资源类型 | 不是 Standard Domain，没有稳定 Domain ID，不进入 `/entries/facets` 的 Domain 候选 |
| 责任部门导航：待分配部门 | `view=inventory&coverage_dimension=accountable_department&coverage_state=missing` | 保留已选 primary Domain，清除名称搜索、责任部门和下游 Entry Type | 不是 System Department，不进入 Department 分面候选，不用复合责任完整度代替部门缺失 |

缺口视图隐藏普通导航。退出时清除 `coverage_dimension` 和 `coverage_state`，回到第一页；选择普通域、部门或类型也须清除缺口状态。计数、适用分母及搜索限制见[治理覆盖率动态聚合][doc2]。

### 4.4 业务域总览与资源浏览

资源浏览 `/entries` 在同页展示域定义、分面及权威列表。域总览 `/domains?domain_id=<id>&view=governance|inventory` 复用 Standard 域选择，默认 governance，inventory 须有盘点权限。精确域不含子域，零资源域可选。

`GET /domains/:id/overview?view=` 返回类型、状态分布与有权查看的域级覆盖率。下钻、`GET /governance/coverage` 和缺口共用精确 primary_domain_id、视图及可见性。公共标准无域时不进域内计数或待归类。

“本域使用的标准”只收录明确的一跳引用，按事实 owner 分页，不跨来源合计或递归推导。

| 事实来源 | 读取入口 | 纳入范围 |
| --- | --- | --- |
| Catalog | `GET /domain_standard_references?domain_id=&view=&page=&page_size=` | 当前视图可见主域条目的术语和已审核 StandardMapping |
| Model | `GET /entities\|logical-tables\|metric-implementations/standard_references?domain_id=&page=&page_size=` | 实体属性、逻辑字段和指标实现的显式标准引用，区分草稿和冻结修订 |
| Standard | `GET /glossaries\|elements\|metrics/standard_references?domain_id=&page=&page_size=` | 生效修订（无则最高修订）的术语→数据元、数据元→码值集、指标→指标依赖。排除已删除的指标数据元映射；文档来源只作定义依据。 |

各来源按目标去重，保留使用方、位置、修订和证据 Owner，每目标最多 100 个位置，超出记 evidence_truncated。保留内／外域、公共及未确认目标，分页后不再过滤。归属按当前可见性解析，引用不改变资源计数。零结果不分页，单页不显示多余页码。

专业详情沿[当前 User 读取][doc1]，分开显示未载、无权、不可用及零结果。Quality 用精确 owner_domain_id 查规则、检查方案、open Issue，取各既有列表 page_size=1 的 total，不复制清单／统计。编辑、审批、执行和办理跳对应 Owner，保留域及问题状态。

Standard 定义、主域、修订及发布归 Owner。创建人、发布人与专业状态不派生目录责任或认证。观察摘要含 definition_complete，正文动态取，文档描述可选。[术语、主域和落标分母][doc2]。

清除旧指标人工名称／说明前，完整原值、版本及绑定入一次性 catalog.audit_events，和清除、升版本及重建索引任务同事务。缺身份或冲突先核清，不截断、转存 Standard 或旁路。

## 五、Meta DataItem 可恢复变化契约

从 Meta 的投递和检查点开始，再按专业 Owner 核对来源投影与依赖。

<a id="51-唯一传输路线"></a><a id="52-幂等消费与检查点"></a><a id="53-其他-owner-读取契约"></a><a id="54-model-专业资源变化与动态引用"></a><a id="55-standard-五类专业资源变化与动态引用"></a><a id="56-service-queryservice-专业资源变化与动态引用"></a><a id="57-develop-可复用开发成果变化与动态引用"></a><a id="58-quality-当前摘要动态关联"></a><a id="59-meta-数据血缘的用户上下文联邦视图"></a><a id="510-model--standard-专业关系查询契约"></a><a id="511-联邦影响分析与来源身份解析"></a><a id="512-治理覆盖率动态聚合"></a><a id="513-workbench-data-application-专业资源变化与动态引用"></a><a id="514-数据字典联邦读模型"></a><a id="查询与修订解释"></a><a id="同步导出与不可变快照"></a><a id="依赖失败与适用范围"></a><a id="数据字典验证导航"></a>[Catalog来源同步与影响分析](Catalog来源同步与影响分析.md)

## 六、Catalog API 契约

按列表、候选、共享确认、治理和个人集合核对路由。

<a id="批量分配路由"></a><a id="目录列表与分面路由"></a><a id="动态名称解析与失败边界"></a><a id="分面与导航"></a><a id="编目候选路由"></a><a id="专业来源与动态展示"></a><a id="来源快照与引擎显示"></a><a id="专业读取与页面入口"></a><a id="共享确认与接收方显示"></a><a id="责任治理队列路由"></a><a id="个人目录与集合路由"></a><a id="61-asset-精确引用解析"></a>[Catalog管理与查询接口](Catalog管理与查询接口.md)

## 七、显式来源重绑状态机

`POST /entries/:id/rebind-source` 第一阶段只接受：

- 目标为一个 `active` CatalogEntry，且其当前绑定已经 `missing`；
- 新 fingerprint 当前绑定到另一个 `active + discovered + inventory` 临时 CatalogEntry；
- 临时条目没有人工业务说明、语义、责任或认证历史；
- 请求同时携带目标条目和临时条目的当前 `version`、重绑原因和人工证据。

事务内固定执行：

1. 锁定两个 CatalogEntry 和相关 SourceBinding；
2. 重新验证版本与前置条件；
3. 把新 active SourceBinding 转移到原 CatalogEntry；
4. 保留原 missing binding 历史并建立替换关系；
5. 把临时 CatalogEntry 标记为 `merged` 并指向原条目；
6. 递增两个聚合版本，写入不可变审计和搜索投影任务。

临时来源条目已编目、认证、弃用或具人工业务事实时返回 409。严禁按名称、字段、路径或结构相似度自动重绑。

## 八、权限与审计

权限以 [Catalog Manifest](../../catalog/authorization/permissions.yaml) 为准。Tenant Role 授功能，条目可见性、实际责任、组成员、接收方及源 Grant 各自核验。

- `catalog.entry.read` 读列表及详情，专业接口另核登记权限。
- `catalog.inventory.read` 在基础读取之上开放[盘点视图](#43-目录视图)和 inventory 可见条目，单独持有无效。
- `catalog.entry.update`：编目和普通关系维护；
- `catalog.standard_mapping.review` 审核、驳回或撤回组件映射；候选维护用 entry.update，条目认证用 entry.certify。提交与审核可同人，逐次独立审计；Copilot 服务身份无审核权限。[映射审核](Catalog业务语义与责任.md#standardmapping-候选与审核)
- `catalog.entry.certify` 认证与撤销认证。
- `catalog.entry.deprecate` 弃用、撤销弃用及维护推荐继任，同时需读取与编目维护权限。
- `catalog.source.rebind`：显式来源重绑；
- `catalog.audit.read` 读取目录审计。
- `catalog.sharing_decision.create` 配合条目读取权限用于[共享确认](Catalog业务语义与责任.md#业务确认与不可变决定)；人员办理另需 System 的 `system.engine_access_fulfillment.create` 和有效管理委派。
- `catalog.sharing_fulfillment.read` 限固定 `addp-system` 服务身份[反查已登记的办理依据](Catalog业务语义与责任.md#准备绑定与可信依据)，不授权人员浏览候选。
- `catalog.reference.read`：由 `addp-asset` 精确批量解析可组合和可发布状态；不授权用户列表或盘点视图。
- `catalog.collection.read` 读集合，`catalog.collection.update` 创建、更新或删除集合。组合权限及成员要求见[集合访问规则][doc3]。

Tenant、User、成员及 Permission 取可信 AuthContext。目录写入、状态、移交、关联及重绑写本域不可变审计，公共中间件只送 System 平台摘要。

## 九、搜索投影

PostgreSQL `catalog` Schema 是权威事实源。Meilisearch 索引固定使用 Catalog 专属文档语义和名称 `catalog_entries`，至少包含：

- CatalogEntry ID、业务名称与说明；
- 来源投影名称、类型、引擎和路径摘要；
- primary / secondary Domain、Glossary Term 和 Element 摘要；
- 责任部门与责任人摘要；
- 来源、治理、条目和可见性状态；
- Catalog 自己拥有的可见性过滤 token。

Catalog 事务登记索引任务，外部失败保留权威写入并后台重试，管理员可从 PG 全量重建。命中后仍核数据库可见性。

`GET /entries` 带 `search` 时，搜索引擎按相关性分批返回可检索范围内的候选 ID。Catalog 在同一数据库只读快照中复核当前租户、可见性、视图、当前来源及结构化筛选，按首次命中顺序去重后计算 `total`、`total_pages` 并分页。候选批次读取失败时返回搜索不可用。索引尚未收录的条目需等待投影更新，Meilisearch 的可检索范围受索引 `maxTotalHits` 限制。

Elasticsearch 与 Meilisearch 共用文档、过滤与数据库复核，前者由 Common 提供连接，Catalog 拥有映射。真实双引擎入口 `make test-common-elasticsearch COMMON_ELASTICSEARCH_TEST_ARGS="--test platform-catalog"` 覆盖 Tenant／部门、状态、更新、删除与分页，分词和排序可不同。生产仍用 Meilisearch。

**存量核查**　在获准的运行环境中，用 Catalog 后端可执行文件执行 `audit-search <tenant-id>`，一次只核查一个正整数租户 ID。Elasticsearch 沿用 Catalog 运行账号。Meilisearch 必须由部署方按次签发索引精确限定、仅含 `documents.get`、具有短期有效期的专用 Key，并将 Key 写入权限为 0600 的临时文件，通过 `ADDP_MEILISEARCH_CATALOG_AUDIT_KEY_FILE` 提供给该进程。命令拒绝常驻运行 Key、直接 Key 环境变量和不安全文件，只查询已有索引，不初始化索引、不更新设置、不启动后台任务、不回填。该命令覆盖盘点条目，限运维核查，不作为用户检索入口。

先按租户读取索引文档，再在数据库只读快照内按投影规则组装未合并条目，每批 200 条。内存保存索引文档的 ID 和摘要，以及有未完成搜索任务的条目 ID。成功时标准输出为一份 JSON，退出码 0 表示核查完成。用 `expected`、`indexed` 对照两侧总数，逐类读取 `count` 和最多 10 个 `sample_ids`。

| 差异 | 判定 |
| --- | --- |
| `missing` | 数据库应投影的条目在该租户索引中缺失 |
| `stale` | 同 ID 的投影字段不同，包括仅责任名称变化的情况 |
| `extra` | 索引有文档，当前租户没有对应的应投影条目，含已合并条目残留 |

索引与数据库不共享快照。并发写入可能造成暂时差异。`outstanding_tasks` 统计该租户待执行和处理中的搜索任务总数。每类差异的 `with_outstanding_task` 统计其中已有这两类任务的条目数，同一条目多个任务只计一次。例如 10 条过期、8 条有任务，可先排查其余 2 条。任务存在不能证明差异一定会消失，仍须在投影追平、写入稳定后复核。不能凭单次结果删除文档。

Meilisearch 对账使用 `documents/fetch`，每页固定 200 条，强制加入 `tenant_id = <tenant-id>` 过滤，仅取目录投影字段并按 `id` 排序。命令按响应中的实际 `total` 和 `offset` 推进，校验页位置、页界限、总数稳定、租户一致、ID 严格递增且不重复，结束后再复核总数。该接口不受用户搜索的 `maxTotalHits` 窗口限制，也不改变用户检索的分页行为。

索引不可读、读取不完整、发现数量变化、ID 重复或租户不符时，命令以非零状态退出，不输出差异报告。核查不覆盖缺少租户标记的文档、分词和排序。

Meta 技术树索引、Manager 内容索引、Catalog 企业元数据索引和 Asset 已发布资产索引必须物理或逻辑隔离，不能继续复用 `asset` 文档模型。

Manager 管技术内容全文与向量及索引生命周期，Meta 只经正式 Tenant Runtime API 投递。Manager 失联不影响扫描持久事实，记 index_failed。[投影构建与完成判定](扫描深度与授权事实.md#dataitem-技术元数据搜索投影)。

以下是 Meta 投递及删除入口，均核 addp-meta Tenant Service、manager.content_index.update 与可信 Tenant。

- `POST /api/v1/manager/runtime/content-documents/batch_update` 幂等提交 1–100 项，文档身份为唯一 DataItem fingerprint，整批外部成功才 204。
- `DELETE /api/v1/manager/runtime/content-documents?engine_id={engine_id}` 删除本 Tenant 指定引擎的投影，可按 `data_item_type`、`schema`、`bucket`、`path_prefix` 收窄到 Meta 扫描范围。

节点缺失走同一 DELETE，传 engine_id、重复 document_id 与 UUID operation_id。登记事务绑定 Tenant、引擎和精确指纹，记录最近删除。同参取原回执，换范围拒绝，外部确认才 204，未知核清原操作。

指纹有删除史时写入带最近 after_delete_operation_id，否则留空。登记核绑定及删除终态，迟到旧写拒绝。恢复提交当前快照，沿字段归属和正文保护。

Manager 搜索按既有 System 授权观察核对 Meta 当前操作 ID 与候选快照。对象恢复而旧索引未清时，目录可显示技术事实，搜索仍排除旧文档。

Manager 内容索引固定使用独立配置 `MANAGER_SEARCH_CONTENT_INDEX`，不得继续读取 `MEILISEARCH_ASSET_INDEX`。内容检索返回 `document_id`、`data_item_type` 和 Locator 等技术资源字段，不暴露 `asset_id` / `asset_type` 旧词族。

## 十、运行、配置与基础设施

`catalog/` 使用 `catalog` Schema，Backend 开发和容器端口 `8192`，Frontend 开发 `5189`、容器 `8120`。API 前缀 `/api/v1/catalog`，Console 前缀 `/catalog`。

- `/health/live` 查进程，`/health/ready` 核自身 PostgreSQL Schema 和启用企业搜索后的 Meilisearch。System 注册另报，Meta、Standard、Manager、Asset 不参与 Ready。
- 根环境提供 System URL 和 `CATALOG_SERVICE_CLIENT_SECRET`。Meta／Standard URL 为运行时软依赖。仅 System 供应 `addp-catalog` Tenant Runtime Service Principal／OAuth Client，拒内部 API Key 和自报 Tenant Header。

## 十一、数据库迁移与旧路线删除

新增 Schema 和表必须通过 Catalog 自身迁移创建；`scripts/infra/init-postgresql.sql` 只登记 Schema 与注释。跨模块引用均为带 Tenant 的软引用，不建立跨 Schema FK。

迁移依次执行，每步同步 API、Swagger、调用方、根 Makefile、CI 和文档，不留双轨。

1. Meta 建变化日志并回填 DataItem。Catalog 从历史自动建档，验证一源一条目。
2. Manager 接入目录摘要与跳转，Asset 改用 `AssetComponent.catalog_entry_id` 多对象组合。
3. 先删 Asset 跨 Meta／Standard／Service／Develop 自动发现，再删 Meta `assets/discoverable`、`AssetRecord` 词族及企业目录旧索引，最后移除旧来源路径及所有回退。

`asset.asset_components` 用 CatalogEntry UUID 软引用，role 仅 primary／supporting，sort_order 稳定。每 Asset 恰有一个 primary、至少一个组件，同一条目不能重复。创建与编辑原子替换完整聚合。

迁移保留 Asset 主记录、申请、授权、评价和目录归属。移除旧 `{source_module, source_reference}` 前将 published 原子置 offline，草稿和下架记录保留。管理者显式选 CatalogEntry 并通过发布校验后再上架；不按旧来源回填或保留兼容读。

## 十二、最小验收

本节定义最低判据。入口见[测试与验收规范](addp测试与验收规范.md#三标准入口)，固定源码、失败与未覆盖项见[Catalog 验证导航](../../catalog/CLAUDE.md#验证导航)。页面、接口及完整链路分别认定。

须接入模块发现、Gateway、Console、开发脚本、Compose、Swagger、授权 Manifest、根 Makefile 和 Actions。

- **写入**　重复变化仅建一项，业务写与 checkpoint 同事务，失败不推进。版本冲突不改业务或投影。重绑保留历史，临时项转 `merged`，仅留一个规范条目。
- **隔离**　普通读者默认看不到 `discovered`。跨租户不得探测 fingerprint、Standard ID、Department ID 或 User ID。核对 Swagger 路由和授权覆盖报告。
- **依赖**　Meta／Standard 不可达仍能启动并 Ready，依赖操作明确失败、可恢复。搜索索引可从 PostgreSQL 重建，不可用时权限不变。旧发现、索引、来源字段退出后不留兼容路由、字段或回退查询。

真实 T4 `enterprise-catalog-publishing` 见[发布、生命周期与共享受理](testing/scenarios/授权与共享.md#发布生命周期与共享受理)。用同一专用 User 在 Console 核双视图、覆盖率、详情和名称，沿精确来源核重扫幂等、建档编目、弃用移交、撤销及 Asset 组合发布至 Portal。

退出只通过正式 API 删除临时 draft／offline Asset 和临时资产目录，published 须先下架。核临时资源零残留并回读永久夹具完整编目。

[doc1]: Catalog来源同步与影响分析.md#53-其他-owner-读取契约
[doc2]: Catalog来源同步与影响分析.md#512-治理覆盖率动态聚合
[doc3]: Catalog业务语义与责任.md#34-project-group-目录集合
