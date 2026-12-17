# ADDP 企业资源目录实现规范

版本：v1.15-draft
更新日期：2026-10-22

本文定义 Catalog 模块的身份、数据、变化、API、权限、搜索和运行契约。概念边界见 [企业资源目录体系图](../concepts/addp企业资源目录体系图.md)。

> 共享办理沿[授权上下文规范 5.5.5](addp授权上下文规范.md#555-直接授权业务批准与明确交接)。旧许可退出及验证见[System 直接授权简化](../../system/docs/IAM数据模型与迁移规范.md#直接授权简化2026-10-31)。历史页面、许可及开发记录仅证明其固定版本。

## 一、适用范围与原则

自动建档来源为 Meta DataItem、Model Entity／LogicalTable、Standard 五类对象、Service QueryService、Develop 可复用成果和 Workbench 已首发应用。Standard Domain、Glossary Term、Element 也可作语义引用。Quality 只供动态摘要。当前无统一 Workspace 或 workspace_id。

Catalog 管目录身份、责任、关联与可见性。专业事实留 Owner，仅存[最小观察摘要](#22-sourcebinding)，使用公开 API，不跨 Schema 建外键或查询。

业务依赖的启动边界见[运行与基础设施](#十运行配置与基础设施)。Meta 沿[唯一变化源](#51-唯一传输路线)至少一次投递。[旧 Asset 发现迁移](#十一数据库迁移与旧路线删除)。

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

`recommended_successor_entry_id` 为弃用治理建议，保留旧详情和审计，不自动跳转或转移来源。归并身份使用 merged_into_entry_id。[推荐继任](#35-推荐继任关系)。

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

`observed_snapshot` 随 source_version 与 observed_at 保存最后观察，仅供列表、搜索及失效解释。来源缺失或不可达时保留观察时间。当前专业详情按[联邦读取](#53-其他-owner-读取契约)，快照不可恢复专业内容。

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

### 3.1 Standard 语义关联

语义定义始终由 Standard 拥有。Catalog 只保存软引用、关系角色、验证版本和审计：

| 关联 | 第一阶段基数 |
| --- | --- |
| CatalogEntry → Domain | 最多一个 `primary`，允许零到多个 `secondary` |
| CatalogEntry → Glossary Term | 多对多 |
| CatalogComponent → ElementRevision（StandardMapping） | 每个组件最多一个当前已审核映射；候选可有多条，审核时必须收敛 |

curated 及以上须有效主域。Standard 五类对象为 `scope_type=platform|tenant_common` 且无 Owner domain_id 时例外，不计待归类。Meta 主域归 Catalog，Model／Standard 取 Owner 当前主域，不能人工补写。Catalog 自有域、术语和映射须向 Standard 查同 Tenant 及可引用性，名称仅作搜索投影。

#### StandardMapping 候选与审核

StandardMapping 是独立、可审核、可并发编辑的关系事实，不是 CatalogEntry 聚合中的无身份数组项。至少保存 `id + tenant_id + catalog_entry_id + component_id + element_id + element_revision_id + source + confidence + evidence + review_status + version`：

- 新候选须选属于该 element_id 的已发布 element_revision_id，正式引用不随当前修订漂移。旧缺修订的 proposed 候选必须人工补选验证后才能审核，补选前不计覆盖率或数据字典。
- `source` 区分人工与 Copilot 建议；Copilot 只能创建 `proposed` 候选，不能直接写入 `approved`。
- `review_status` 固定为 `proposed|approved|rejected|withdrawn`。只有 `approved` 计入治理覆盖率并进入数据字典。Quality 检查方案独立配置，不以该映射为执行前置。
- 同一组件在任一时点最多一个 `approved` 映射。批准新候选时必须在同一事务撤回旧映射并推进双方版本，不能依赖先查后写。
- `evidence` 保存推荐依据和来源定位；置信度只辅助审核，不代替审核结论。
- CatalogEntry 为 `certified` 时禁止直接创建、编辑、批准、拒绝或撤回映射；必须先走既有撤销认证动作。

操作资格见[权限与审计](#八权限与审计)，已审核映射的字典组合与时态解释见[查询与修订解释](#查询与修订解释)。

#### StandardMapping 展示与精确读取

- `POST /api/v1/standard/runtime/element-revisions/resolve-exact` 按[批量解析](#53-其他-owner-读取契约)最多读 200 个互异修订，按序返回 revision_id、found、snapshot。published／withdrawn 的历史修订可读，从未发布同 found=false。创建或补选仍核 element_id 及当时 published。Model 的 element_id＋as_of 沿[修订解释](#查询与修订解释)。

Catalog 保留映射身份、审核及冻结 revision ID，名称、编码和修订号向 Standard 批量取，不落库或索引。旧缺修订标待补选，依赖失联只损摘要，不由 ID 拼 R 编号或换成当前修订。

#### 旧映射迁移

迁移将无法证明已采用修订的 `component_element_associations` 转为 `source=legacy`、`element_revision_id=null` 的 proposed 候选，保留 Element 身份与原观察证据。迁移事务删除旧表及整聚合替换路径；补选沿[候选审核](#standardmapping-候选与审核)。

#### 专业关系归属

Model 维护 Entity／LogicalTable 的 domain_id、属性或字段冻结的 element_revision_id、MetricImplementation 及参与审批、设计和物化的关系。Catalog 动态展示并标注“Model 声明的专业关系”，主域按[Standard 语义关联](#31-standard-语义关联)取值；修改只经 Model 写入口。

Standard 拥有五类标准的定义、口径、专业状态、主域、分类、单位与依赖；Model MetricImplementation 拥有粒度、来源、连接、过滤和表达式。专业修改经对应 Owner 写入口，主域的归属规则见[Standard 语义关联](#31-standard-语义关联)。

### 3.2 责任关系

`catalog.responsibilities` 只引用 System 主体和组织身份，不复制成员关系：

| 角色 | 主体 | 基数与要求 |
| --- | --- | --- |
| `accountable_department` | Department | 每个条目最多一个；`curated` 及以上必填 |
| `business_owner` | User | 每个条目最多一个；`curated` 及以上必填 |
| `data_steward` | User | 零到多个；`curated` 及以上至少一个 |
| `technical_owner` | User | 零到多个，可选 |

Project Group 用于协作集合、草稿、评审和治理任务。长期条目责任用上表主体，其失效触发移交，保留条目。组织生命周期归 [System IAM](../../system/docs/IAM数据模型与迁移规范.md)。

Catalog 按 Tenant 对账 active／needs_transfer 责任，按[System 精确批量解析](#53-其他-owner-读取契约)取得每批至多 200 个主体。在本地事务中执行以下规则。

1. active 主体不存在或不可引用时，置 needs_transfer、开一条 responsibility_transfer，推进条目版本并写审计和搜索任务。
2. 重复对账沿同一 open 任务，不重复变更版本或审计。
3. 原主体恢复可引用时，责任恢复 active，任务以 reference_restored 结案并推进版本。
4. [完整替换责任](#41-治理状态转换)移除失效关系时，同一事务以 `responsibility_replaced` 解决对应任务。没有独立忽略或手工关单入口。

审计逐项显示角色、主体、前后状态和原因。同角色异主体分别显示，原事件可展开，当前名称不覆盖历史。

#### 责任治理队列

队列只处理已关联 Department 或 User 失效产生的 `responsibility_transfer`。未编目、缺主域或责任通过资源盘点下钻处理。

`catalog.governance_tasks` 保留条目、类型、角色、主体、原因、observed_snapshot、open/resolved、发生及解决时间和方式。同 Tenant／条目／角色／主体最多一条 open，无跨 Schema FK 或 System 反向投影。主体用快照，条目名动态解析，未知方式标未知。

队列要求 `catalog.entry.read` 与 `catalog.entry.update`。列表、计数、精确筛选沿条目当前可见性。有 `catalog.inventory.read` 的租户治理人员可发现责任部门已失效的条目，无需原部门成员关系。筛选与入口见[责任治理队列路由](#责任治理队列路由)。

修复提交完整责任及版本，认证／弃用门禁见[治理状态转换](#41-治理状态转换)。最后一个有效 tenant.administrator 受 IAM 保护，其显式读取、盘点、维护与认证权限可用于修复。修复不派生责任、源读取或共享批准权。

#### 3.2.1 责任与实际数据授权

- 职责与边界：[授权职责与直接授权](#授权职责与直接授权)、[责任历史与来源身份](#责任历史与来源身份)。
- 批准与办理：[业务确认与不可变决定](#业务确认与不可变决定)、[接收方选择与办理候选](#接收方选择与办理候选)、[准备绑定与可信依据](#准备绑定与可信依据)、[受理分界与办理窗口](#受理分界与办理窗口)。
- 恢复与记录：[受理核清与自动续办](#受理核清与自动续办)、[本人办理历史](#本人办理历史)、[共享历史与签发结果](#共享历史与签发结果)。
- 页面与名称：[业务授权工作区](#业务授权工作区)、[接收方名称解析](#接收方名称解析)。

##### 授权职责与直接授权

负责人确认用途，数据管理员协助界定范围与编目，技术维护者核可执行性。实际访问独立核功能及资源授权。

- 共享确认与办理分别查 Permission。编目、责任、管理员或委派身份不自动取得资格，`catalog.entry.update` 与 `system.engine_access_delegation.create/read/revoke` 不替代。自用、同人办理、临时接入及移交见[授权上下文 5.5](addp授权上下文规范.md#55-目录责任业务授权决定与源数据授权)。
- Catalog 保存责任与确认，System 独占 Grant、管理范围及访问裁决。直接授权无需 Catalog 在线或旧许可配置。故障保留已有 Grant 且不转换当前办理。[直接授权与业务批准](addp授权上下文规范.md#555-直接授权业务批准与明确交接)。
- 首次办理查当前依据。受理后沿[原绑定和原窗口](#受理分界与办理窗口)同参续办，通信未知只按[核清协议](#受理核清与自动续办)处理。

##### 责任历史与来源身份

首次明确保存经 System 核验的有效 business_owner 即建立责任，无需 curated。内部 `business_responsibility_established` 为 false（已知从未建立）、true（曾建立）或 NULL（旧证据不足），不入用户请求、API、索引或专业投影。单独部门、域或其他责任不足。

新条目写 false，替换责任保存有效负责人时同事务置 true 并审计完整输入。移交、重绑、来源变更、撤销编目、认证及弃用均保留。禁 true 回退及 NULL／false 互转。可重入迁移仅凭当前业务负责人、已编目事实／审计或明确责任角色回填 true，无审计或计数不补 false。迁移不补造人、时间、Grant，也不推进业务版本或索引。

条目历史不能证明某个 EngineCatalogPath 从未建立责任。旧绑定与重绑、当前主体及精确目标、责任变化与规则写入的并发顺序仍须分别核验。

观察的 Engine／Item ID 须无损解析，浮点仅收有限、安全范围的整数。非法保持未解析，不改来源、调 Owner 或推断责任历史。合法 ID 仍须核完整路径与权限。

##### 业务确认与不可变决定

负责人可确认普通查看或读取，含本人及本人当前项目组。期限显式选 `at_time`（未来绝对时间，无统一天数上限）或 `until_revoked`（日期省略／null，响应 null），按 UTC 微秒截断。长期仍核身份、成员、功能、撤销和 Security。委派、临时接入、原值、写入及 DDL 不沿此入口。

**来源。** 仅 Meta 已扫描原生 table，按指纹用 addp-catalog Tenant Service 和 `common/client.MetaClient.ReadAuthorizationFacts` 取 complete 边界与原名完整路径。按 System 描述核 active Engine 和目录模型，不读源库或用显示字段推断。metadata_read 限 PG。[授权资源描述](addp元数据扫描机制规范.md#授权资源描述契约)。

**确认。** `POST /entries/:id/sharing_decisions` 要当前 Tenant 负责人、`catalog.entry.read` 和 `catalog.sharing_decision.create`，条目及来源 active、未弃用，无需 curated。提交 decision_id UUID、version、`action=metadata_read|read`、user／project_group 与字符串 ID、期限、用途及 expected_boundary_hash。服务端确认主体、时间、精确路径及权限。动作缺失或非法即拒绝。

**提交与恢复。** `GET /entries/:id/sharing_boundary` 只读。POST 锁外取事实，按条目→来源→责任加锁重核版本与摘要。决定、审计及版本原子写入，冻结指纹、边界、路径、绑定及版本、责任 ID、原 Principal／Membership／授权版本、动作、接收方、用途及期限，不存 Token 或 Role。同编号、原人及同参只回原记录，异参冲突。

按[共享历史](#共享历史与签发结果)读取，跨 Tenant、不可见或缺失为 404。决定本身不冻结责任、不记待核清、受理或 Grant。执行侧另验。

决定与受理共用 common/authorization 的期限规范化和比对，存量限时仅补 at_time。迁移在排他表锁和同一事务内调整并恢复不可变触发器，保留原日期、身份和审计。

##### 接收方选择与办理候选

| 入口 | 当前资格及可见内容 |
| --- | --- |
| `GET /entries/:id/sharing_recipient_candidates` | 沿[确认资格](#业务确认与不可变决定)。只取同 Tenant 有效 user\|project_group，含本人未加入的组，按 search、page、page_size 分页（最多 50）。System 返回类型、字符串 ID、名称、编码和状态，无成员或角色。 |
| `GET /entries/:id/sharing_decision_candidates` | 当前 Tenant User 须有可见条目、`catalog.entry.read`、`system.engine_access_fulfillment.create` 和引擎管理范围。用原 User Token 调 System `GET /engines/:id/access_handling_scope` 核资格和版本。仅分页列现来源、原责任仍有效的批准，返回冻结 target、item_fingerprint、boundary_hash，排除完整用途及编辑能力。 |

两种候选均锁外读取，响应前核可见性、权限期限、来源与原责任。办理候选另核绑定版本及决定期限，换源、弃用、失效或同账号重新接任均排除旧决定。失败关闭。候选不冻结或登记待核清，通用候选及本人组列表不可替代，也不开放手填。

**已有 Grant。** 另有 `system.engine_access_grant.read` 才能从 `GET /engines/:id/access_grants/history` 观察同原目标、指纹、决定动作和直接接收方的 active Grant。命中显示期限并阻止新办，完整未命中显示待办理，无权／失败／分页不全显示待核查。组织展开、边界匹配与当前访问不由此证明。切换依据清结果，同参恢复不受预查阻挡，最终防重归 System。

**已有批准。** 按当前资格及原责任筛选，再按精确项、边界、接收方、动作、期限模式和截止分组，每组取最新后计数分页。接收方候选仅投影本页及当前 Meta 边界的批准编号。等价决定复用原编号，异号冲突在条目锁内核来源版本、责任 ID 与原 Membership，保留原用途。退租重入不恢复旧资格。

##### 准备绑定与可信依据

**依据。** 接收方、动作与期限取持久决定。按条目→来源→原责任加锁核 Tenant、绑定版本、active 关系 ID、原确认账号及数据库时钟。聚合版本不得倒退，名称和说明不改变依据。

**精确目标。** Catalog 准备／绑定与 System 受理、关闭、直接签发共用 `common/authorization.EncodeSharingTarget`。有显式根的 leaf，正 Engine ID 无损 int64，最多 64 段（含根）、JSON ≤16 KiB。保留原名、大小写、空白及分隔符，拒绝非法 UTF-8 与越界。编码只证值形态，身份和授权独立。

**登记。** `POST /entries/:id/sharing_fulfillments` 仅收请求与决定编号，办理权限沿[办理候选](#接收方选择与办理候选)。锁外取用户、机器与远端事实，锁内按数据库时钟核权限、可见性及原决定。提交不可变绑定后才调 System `/runtime/engine-access-fulfillments/:request_id/accept`，结果未知保持 pending 并保护依据。

**待核清。** 同 Tenant／条目的登记、核清与依据变动串行，保护实际角色／主体与原来源，含后台对账。可改名称和说明。Catalog 只存原绑定及两个进度标记，写入见[核清与续办](#受理核清与自动续办)。同参恢复核 Tenant、条目、决定、路径、服务及原人，保留创建时刻。受理状态、时刻和截止归 System。

**反查。** `POST /runtime/sharing-fulfillments/:request_id/basis` 仅持 `catalog.sharing_fulfillment.read` 的 addp-system Tenant Service 锁外调用。Catalog 锁内核已提交且待核清的原绑定与确认身份，不返用途。System 另核 IAM、管理范围、权限与接收方。缺机器凭据只阻断新受理。[核清与续办](#受理核清与自动续办)。

##### 本人办理历史

本人列表及 `GET /entries/:id/sharing_fulfillments/:request_id` 核 Tenant User、条目可见及办理权限，按原引擎的当前管理范围过滤后计数分页。当前授权版本可变，换源、弃用或过窗仍按现资格查原请求。

返回原编号、决定、目标、接收方、动作、期限和创建时间。System 结果与只读复核见[共享历史](#共享历史与签发结果)，名称失败按[标签解析](#接收方名称解析)降级，不披露机器身份、原授权版本或用途。

恢复只能显式提交原请求和决定编号，GET 沿[共享历史](#共享历史与签发结果)只读。

##### 受理分界与办理窗口

责任移交或失效后旧负责人不得新确认。新负责人复核既有共享，需收回时由有资格者撤销。治理任务、条目可见性和 needs_transfer 均不授源访问；禁止在同一请求中自设责任取得批准资格。

以 **System 持久受理事务提交** 为分界。移交、弃用或重绑在先须重新取得有效依据，受理在先仅原编号原参续办。Catalog 查原责任与决定，System 查 IAM 及目标。未知核原回执，已受理只证明进入签发。

自动签发限原受理数据库时间起 **5 分钟**，与绝对到期取早，长期批准同样适用。重试不刷新、不限制人员操作。过窗未签须重新取得依据及受理。已签丢响应只取原结果。弃用阻断新确认／受理而不撤已有 Grant，撤销弃用不复活旧依据。[规则生命周期](addp授权上下文规范.md#553-责任变化与访问规则生命周期)。

##### 受理核清与自动续办

1. **核清受理。** 锁外查原请求，仅 System 明确未找到才同参关闭。关闭也可返回先提交的受理。超时、拒绝、冲突及数据库错误继续保护。核请求号、Tenant 和完整绑定后凭 accepted／closed 按条目→记录加锁，一次写数据库时间 resolved_at，解除依据保护。无需原责任、账号或期限仍有效，不复制 System 时刻。
2. **续签。** accepted 先查原签发史，明确未签才同参签发。closed、已有签发或明确过窗时一次记录 `fulfillment_checks.grant_reconciled_at`，不得早于 resolved_at。其他失败与旧 NULL 仍待办。标记只用于调度。
3. **调度。** `common/client.SystemFulfillmentClient` 用固定 addp-catalog Tenant Service。按来源同步间隔遍历已发现 Tenant，满一分钟的未结束请求按时间与编号 keyset 每批 100，单项限 30 秒。失败后延且不中断后批。不按年龄关闭、删除、重建受理、续期或门控 Ready。

HTTP／数据库用例只验证本层；真实 OAuth 双服务 Online T4 和执行侧读取须分别验收。

##### 共享历史与签发结果

`GET /entries/:id/sharing_decisions` 与详情限当前 Tenant User、条目可见、`catalog.entry.read` 和 `catalog.sharing_decision.create`。原确认人可读本人历史；当前有效负责人可复核该条目全部历史，无须原办理人的功能权限或引擎委派。编目或组织成员关系不替代。先过滤资格再稳定分页，换源或原确认到期不剔除历史。

`GET /entries/:id/sharing_decisions/:decision_id/fulfillments` 沿原决定读取资格分页。它与[本人历史](#本人办理历史)都按不可变绑定锁外取 System 的 state／recorded_at／deadline／granted_at／unissued_reason，返回前复核条目权限及绑定。前者另核责任，后者核原引擎管理范围及权限期限。依赖或绑定错误为 503。

| 回执或字段 | 解释 |
| --- | --- |
| `pending` | 仅当 System 明确未找到受理结果。依赖或绑定失败须报错。 |
| `accepted/closed` | 记录原请求已受理／关闭。`granted_at` 可空，非空只记录历史签发；当前访问须独立核源权限、资格、撤销与安全条件。 |
| `unissued_reason` | 动态透传 `relation_exists/window_expired/closed`，与已签发历史互斥。已有有效关系时后台暂缓重复签发；窗口结束后按核清标记终结，刷新不能续期。 |

历史 GET 只组合事实，不关闭、核清、续期或续签，不写审计、Grant、状态或名称副本。Catalog 时间标记不作签发判断。[工作区](#业务授权工作区)。

##### 业务授权工作区

“业务授权”Tab 分三块。“前往引擎授权”进入 System 管理 Grant 及撤销。负责人、办理人和接收方独立核资格，可同人或不同人。

| 区域 | 操作与结果 |
| --- | --- |
| 批准数据使用 | 当前负责人凭批准权限选择接收方、期限、用途。提交前固定编号和参数并同步公开 URL，成功后进入只读详情，并提供“下一步：办理访问授权”。 |
| 办理访问授权 | 分页选择仍在候选中的批准，核接收方、边界及期限后按原 request_id／decision_id 提交并同步 URL。失败显式反馈，不依赖旧许可初始化或手填技术值。 |
| 批准与办理记录 | 默认区域，在“业务批准记录／我的办理记录”间切换单一列表；详情按各自读取资格，只读刷新。 |

进度分别显示批准、受理、签发。仅有批准先看条件及已有 Grant。默认显示该批准首页的最新办理，翻页只浏览。请求与批准不匹配须提示，无匹配或依赖失败保持未知。无办理权限者只读获准历史。

换批准清旧办理及 URL 请求号。未知时锁定原号和参数，显式同参恢复。重复点击用原号，重载只 GET。

##### 接收方名称解析

按精确 recipient_type＋recipient_id 动态取名、编码和状态，返回前重核权限及可见性。

- **创建响应与历史。** `recipient_name`、`recipient_code`、`recipient_label_status=resolved|not_found|unavailable` 分别表达当前名称事实；解析失败保留记录。
- **办理候选。** 仅解析本页，状态为 resolved／not_found；System 不可达则请求失败。新只读快照复核分页、权限期限及决定依据，分页变化返回冲突。

名称和编码只作显示，不落库或改变授权参数，不披露成员／Role。缺名不用裸 ID 或旧快照填充。“当前账号”按 User Principal 精确匹配，项目组同号不匹配。

### 3.3 个人目录视图、收藏与关注

个人标记存于 `catalog.entry_marks`，唯一键为 tenant_id、user_id、catalog_entry_id、mark_type。favorite 用于回看，following 表示订阅意图。

标记独立，不改条目版本、治理、排序、可见性或授权。关注只记录意图，条目不可见时保留但隐藏。

“我的目录”仅含 responsible、favorite、following。责任视图取 Catalog 责任，其余取个人标记。治理队列沿 `/governance/tasks`，最近访问归 Console；独立草稿模型待定。

个人标记只允许 `principal.type=user` 操作，并复用 `catalog.entry.read`；Service Principal 不得建立个人标记。写入使用完整目标集合 `{favorite, following}` 原子替换当前 User 在该条目上的标记，不接受客户端提交 User ID 或 Tenant ID。路由参数与不可见目标响应见[个人目录与集合路由](#个人目录与集合路由)。

### 3.4 Project Group 目录集合

`catalog.collections` 保存 UUID、Tenant、project_group_id、名称、说明、正整数 version、创建人与时间；`catalog.collection_entries` 保存条目和加入人。同组集合名称唯一，集合内条目唯一，外键限 Catalog 自身。

成员加入集合不会改变条目版本、治理或责任，不扩大目录或源数据可见性；列出集合内容时仍按条目本身判权。

集合读取要求 `catalog.entry.read`＋`catalog.collection.read`，写入另需 `catalog.collection.update`。以当前 AuthContext 核目标组成员，条目另验同 Tenant 及可见性。[权限与审计](#八权限与审计)。

项目组关闭后有效 AuthContext 移除该组，集合不可读写但保留历史。组织及成员事实归 System；移除角色的组织 Scope 不变更组织层级、成员、源 Grant 或已有批准。

集合写入按自身 version 并发控制、写 Catalog 审计。成员一次提交完整 CatalogEntry UUID 集合，具体正文及项目组摘要见[个人目录与集合路由](#个人目录与集合路由)。

### 3.5 推荐继任关系

弃用的 active 条目最多推荐一个**其他**同 Tenant 条目，同一目标可被多条弃用记录推荐。选择时目标须为 active、来源有效且已 curated 或 certified。仅查 Catalog 本地；目标后来来源缺失或弃用，仍保留历史关系并展示当前状态。

`recommended_successor_entry_id` 仅随治理命令 `PUT /entries/:id/governance` 写入，使用条目 version，持有弃用操作所需权限才可设置、变更或清除。通用编目不能写该字段。它是 Catalog 唯一自有的跨条目业务关系；依赖、产出、服务与血缘归专业 Owner，术语同义、首选和替代归 Standard，无通用 related 编辑入口。

## 四、状态与可见性

### 4.1 治理状态转换

允许的单一路线：

```text
discovered ⇄ curated ⇄ certified
               ⇅           ↓
           deprecated ←────┘
```

- discovered→curated 要业务名称、说明，及[适用主域](#31-standard-语义关联)、责任部门、负责人和至少一名数据管理员。
- curated→discovered 原子撤销编目，清 Catalog 自有名称、说明、域、术语、责任与继任，恢复 inventory。保留身份、来源、专业事实、独立映射与审计。
- `curated → certified` 确认当前聚合版本和已审核映射集合，要求独立认证权限和审计，禁止同时编辑编目、映射或可见性。
- `certified → curated` 要认证权限和原因，只撤销认证。之后可走普通编目更新，再重新认证。
- `curated|certified → deprecated` 要弃用权限和原因，只更新状态及可选推荐继任项。
- `deprecated → deprecated` 可维护推荐继任或经独立责任子资源移交，其他编目及来源事实冻结。治理写入须弃用权限；移交须读取与编目维护权限。

- `deprecated → curated` 要读取、编目维护、弃用权限、原因与当前版本。清除当前推荐继任项，审计保留旧关系；其余编目事实保留。源访问、源对象、资产发布和认证各按自身恢复规则。

弃用条目的移交提交 version、reason、完整 responsibilities。按 System 当前事实核[责任基数](#32-责任关系)，锁 active 条目后替换、升版本、终结旧任务并写 `catalog.entry.responsibilities_transferred` 和索引任务，无需 Standard。换部门时提示发现范围变化。

普通编目 `PUT /entries/:id` 只维护 discovered／curated 的完整聚合或撤销编目。认证、撤销认证、弃用、撤销弃用及维护弃用信息统一用 `PUT /entries/:id/governance`，提交 version、目标 governance_status、转换所需的 reason 和可选 recommended_successor_entry_id。

治理事务锁条目核状态、版本后更新字段、升版本，并分别写 `catalog.entry.certified`、`catalog.entry.certification_withdrawn`、`catalog.entry.deprecated`、`catalog.entry.deprecation_withdrawn` 或 `catalog.entry.deprecation_updated`。不替换关联或重新远查关联事实。治理及移交均核当前可见性与权限。

### 4.2 目录可见性

`visibility` 与治理状态分离：

- `inventory`：只对具有企业资源盘点权限的治理/技术人员可发现；自动建档默认值；
- `department`：责任部门有效成员和具有盘点权限的人员可发现；
- `tenant`：Tenant 内具有目录读取权限的人员可发现。

`discovered` 只能使用 `inventory`。`curated` 可以选择三种可见性；`certified` 必须为 `department` 或 `tenant`。目录可见不授予底层内容读取、预览、下载、查询或资产使用权。

### 4.3 目录视图

同一套条目提供两个互斥视图。

- `governance`：默认视图，只包含 `curated|certified|deprecated` 条目；调用者拥有 `catalog.inventory.read` 不改变该默认值。
- `inventory`：企业资源盘点视图，包含 `discovered|curated|certified|deprecated` 条目，必须同时具有 `catalog.entry.read` 和 `catalog.inventory.read`。

Console“企业资源目录”下的“资源浏览”提供“已编目资源／资源盘点”。页面操作按[治理状态转换](#41-治理状态转换)及权限开放。discovered 可开始编目，弃用移交只编辑责任。

DataItem 自动建档进 inventory，编目后沿同一事实与索引进入 governance。

资源浏览的主域、部门、类型为可分别清除的 URL 筛选。域定义和层级取 Standard；可搜索选项数量沿[分面与导航](#分面与导航)，列表总数另计名称和高级筛选。

`GET /domains` 持 catalog.entry.read，由 addp-catalog Tenant Service 取 Standard 当前域树（ID、名、编码、定义、父级及层级），含零资源域且不缓存。失联仅关闭定义及全量候选，列表与已引用域分面继续。专业读取另核 standard.domain.read。

普通列表常显名称搜索，来源状态、治理状态、可见性和来源引擎默认折叠。详情优先展示概览与编目，来源身份、owner 事实、联邦读模型、关系与审计分入“专业事实”和“关系与历史”。编辑模式仅展示完整编目表单。

#### 治理缺口入口

两个虚拟入口仅在有盘点权限的资源盘点视图出现，复用 `GET /entries`。

| 入口 | 唯一缺口查询 | 进入时的筛选处理 | 事实边界 |
| --- | --- | --- | --- |
| 业务域导航：待归类 | `view=inventory&coverage_dimension=primary_domain&coverage_state=missing` | 清除名称搜索、已选业务域、责任部门和资源类型 | 不是 Standard Domain，没有稳定 Domain ID，不进入 `/entries/facets` 的 Domain 候选 |
| 责任部门导航：待分配部门 | `view=inventory&coverage_dimension=accountable_department&coverage_state=missing` | 保留已选 primary Domain，清除名称搜索、责任部门和下游 Entry Type | 不是 System Department，不进入 Department 分面候选，不用复合责任完整度代替部门缺失 |

缺口视图隐藏普通导航。退出时清除 `coverage_dimension` 和 `coverage_state`，回到第一页；选择普通域、部门或类型也须清除缺口状态。计数、适用分母及搜索限制见[治理覆盖率动态聚合](#512-治理覆盖率动态聚合)。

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

专业详情沿[当前 User 读取](#53-其他-owner-读取契约)，分开显示未载、无权、不可用及零结果。Quality 用精确 owner_domain_id 查规则、检查方案、open Issue，取各既有列表 page_size=1 的 total，不复制清单／统计。编辑、审批、执行和办理跳对应 Owner，保留域及问题状态。

Standard 定义、主域、修订及发布归 Owner。创建人、发布人与专业状态不派生目录责任或认证。观察摘要含 definition_complete，正文动态取，文档描述可选。[术语、主域和落标分母](#512-治理覆盖率动态聚合)。

清除旧指标人工名称／说明前，完整原值、版本及绑定入一次性 catalog.audit_events，和清除、升版本及重建索引任务同事务。缺身份或冲突先核清，不截断、转存 Standard 或旁路。

## 五、Meta DataItem 可恢复变化契约

### 5.1 唯一传输路线

Meta 在 DataItem 新增、摘要更新或失效事务内追加 `meta.data_item_changes`。以下 feed 使用本 Tenant 的 addp-catalog Service Token。

```http
GET /api/v1/meta/data-items/changes?after_cursor={opaque}&limit=200
```

空 `after_cursor` 表示从该 Tenant 的变化历史起点读取。`limit` 默认 200、最大 500。响应：

```json
{
  "schema_version": "meta.data_item_changes/v1",
  "changes": [
    {
      "change_id": "opaque-id",
      "operation": "upsert",
      "source_identity": "sha256-fingerprint",
      "source_version": "00000000000000000042",
      "observed_at": "2026-08-26T10:00:00Z",
      "snapshot": {
        "name": "orders",
        "item_type": "table",
        "engine_id": 12,
        "item_id": 34,
        "scanned_depth": "deep"
      }
    }
  ],
  "next_cursor": "opaque-cursor",
  "has_more": false
}
```

变化仅 `upsert|missing`，身份取 DataItem fingerprint，行 ID、路径和扫描 execution ID 仅作技术事实。

change_id 与 cursor 原样保存回传，source_version 为 20 位零填充十进制字符串，只比较等值与顺序。

物理 ID 只标识变化。六个来源各自在业务事务中按租户和变化流更新计数行，持锁至事务结束，用同一行产生的 feed_seq 作为分页进度和 source_version。共享检查点的资源类型共用一个序号空间。历史记录沿用原 ID 的数值，升级时暂停写入及拉取，按租户初始化已提交的最大序号，不重排历史。精确引用的摘要与变化版本须从同一读快照获取。计数更新和日志写入随业务一起回滚，不跨模块持锁。

日志暂无时间保留窗口，首次迁移原子回填 upsert，新库通过同一 feed 重建。

PostgreSQL／MySQL 的 `meta_item` 行级 trigger 是唯一捕获点。Repository、批量 SQL、软删、恢复和硬删均同事务自动追加最小当前行快照；不远查 System 或增加应用层 append、回调或双写。

### 5.2 幂等消费与检查点

`catalog.source_checkpoints` 按 {tenant_id, source_module, feed_name} 唯一。各已接入 feed 的单批事务依序：

1. 按 `source_version` 忽略重复或倒序变化；
2. 幂等创建或更新 CatalogEntry、SourceBinding 和组件；
3. 写入 Catalog 自身投影任务；
4. 推进 checkpoint。

失败不推进，从原 cursor 续拉。依赖失败单独记同步滞后，不影响 Ready。

锁序为 checkpoint→按 UUID 升序锁本批条目→按 UUID 升序锁当前 SourceBinding。绑定移至未锁条目则整批回滚重试。编目、治理、责任及重绑沿聚合顺序，不反取 checkpoint。锁内不跨 Owner 调用，不覆盖弃用及责任历史。

管理员可重置 checkpoint 到历史起点，沿同一 feed 和幂等处理器对账。

后台同步以 `addp-catalog` Platform Service Access Token 调 `GET /api/v1/system/runtime/tenants` 发现已初始化的 active Tenant。须同时具备 Platform Service Context 和 `platform.tenant.read`；面向平台用户的 `/api/v1/system/platform/tenants` 不接受服务令牌。System 不可达时延后重试，不阻止 Catalog 启动。

### 5.3 其他 owner 读取契约

跨 Owner 读取按用途选择身份。**机器摘要**只供精确显示、写入校验及对账。**专业详情与关系**由当前 User 调 Owner 的权限入口，按无权、缺失和依赖故障分别展示，不改用机器身份代查或复制到索引。字典、域树及 Quality 最小投影等专用机器调用按各节明确边界。

以下精确引用每批最多 200 个。

- Meta：按 fingerprint 批量解析当前 DataItem 摘要；
- Standard：按 `{object_type, id}` 批量解析 Domain、Glossary、Element 的存在性、状态、版本和显示摘要；
- System：按 `{subject_type, id}` 批量解析 Department、User、Project Group 的存在性、状态和显示摘要。`user.id` 使用全局稳定 User ID，不保存 Tenant Membership ID；只有该 User 的 Principal 和当前 Tenant Membership 均有效时才允许建立新责任关系。Project Group 只用于目录集合协作范围的当前名称解析，不进入责任候选。

请求仅含精确 ID，Tenant 由 Bearer 派生，核 addp-catalog Client 与 Owner Permission。按序返回 found、referenceable、状态、版本及最小摘要。跨 Tenant／不存在为 found=false，存在但不可新关联为 referenceable=false，仍可展示或移交。专业来源的实时摘要解析沿同一身份、精确匹配及隔离规则，专用响应见各小节。变化只走 feed。

### 5.4 Model 专业资源变化与动态引用

已持久化的 Entity／LogicalTable 分别建立 business_entity／logical_model 条目，含 draft。初始目录为 discovered＋inventory，专业审批独立。

Model 在聚合根创建、版本推进或删除的同一事务由 PostgreSQL trigger 追加 `model.catalog_resource_changes`。属性写入推进 Entity 版本；逻辑字段、关系、层级和指标实现推进 LogicalTable 版本，变更由根事件捕获。

| `addp-catalog` Tenant Service Access Token + `model.catalog.read` | 契约 |
| --- | --- |
| `GET /api/v1/model/catalog-resources/changes?after_cursor={opaque}&limit=200` | `model.catalog_resource_changes/v1`，entity\|logical_table、十进制 source_identity、20 位 source_version、observed_at、snapshot 与 upsert\|missing。首迁全量回填，暂无保留窗口，沿[检查点事务](#52-幂等消费与检查点)。 |
| `POST /api/v1/model/runtime/catalog-references/resolve` | 1–200 个精确 source_type＋source_identity，按序返回 found、status、version、摘要及详情路径。按[机器摘要规则](#53-其他-owner-读取契约)隔离，不收 Tenant ID、User Token、Internal API Key 或 Tenant Header。 |

最后快照只作列表与失效解释，完整 Model 详情和关系实时读。Model 失联时动态部分不可用、同步延后，目录编辑和 Ready 独立。

### 5.5 Standard 五类专业资源变化与动态引用

持久化 Glossary／Element／CodeSet／Document／MetricDefinition 分别建 glossary／element／code_set／standard_document／metric，含草稿。文档来源类型 document，Meta 文件身份独立。修订、码项、文件与提炼候选不另建档。

`GET /api/v1/standard/catalog-resources/changes` 拉 `standard.catalog_resource_changes/v1`。身份及影响摘要的修订／子项由 Owner 同事务捕获。补发存量、保留原指标绑定及 checkpoint，租户内变化序号单调。[幂等消费](#52-幂等消费与检查点)。

`POST /api/v1/standard/runtime/catalog-references/resolve` 使用 addp-catalog／standard.catalog.read，按[共用约束](#53-其他-owner-读取契约)解析 1–200 个类型与身份，返回最小摘要和路径。语义关联仍用 /references/resolve，完整定义、修订、下载或关系用当前 User。

发布与生效独立。摘要取当前生效修订，无则取最高并标未生效。冻结引用仍取原修订。实时读按请求时点解释，索引保留观察时点。definition_complete 按各类型规则，撤回不自动弃用，删除只使来源 missing。

### 5.6 Service QueryService 专业资源变化与动态引用

QueryService 创建即凭正式快照、稳定 ID 和 Consumer Descriptor 建 data_service。active／inactive／error 沿同一身份，仅物理删除发 missing。GraphQueryService、TileService、RegisteredService 待稳定消费契约，不从管理 DTO 推断。

PG trigger 捕获 service.query_services，首次回填 `service.catalog_resource_changes`。以变化序号作版本，独立 `service/catalog_resource_changes` checkpoint。下列接口限 addp-catalog 与不可委派、不可定制的 service.catalog.read。

- `GET /api/v1/service/catalog-resources/changes?after_cursor={opaque}&limit=200` 拉取变化。
- `POST /api/v1/service/runtime/catalog-references/resolve` 按[共享规则](#53-其他-owner-读取契约)解析 query_service，返状态、版本、摘要及 `/service/published-services/{id}`。

Service 拥有发布及消费契约，不建 CatalogComponent。QueryService 无 Owner Domain，主辅域、Glossary 及目录治理归 Catalog。

### 5.7 Develop 可复用开发成果变化与动态引用

Develop 已持久化且可复用的 `dev_tasks.dev_type=query|workflow` 自动建立 development_artifact。active／inactive／archived 属专业状态；软删或物理删除产生 missing。

script／Notebook（交互会话、私有文件及当前空的闭合执行契约）不建档。即时查询、`common.task_executions`、历史、结果、Notebook Session、ToolApproval 亦不建档。

PG trigger 捕获 query／workflow 变化（含软、硬删除），首次回填 `develop.catalog_resource_changes`。变化序号作版本，独立 `develop/catalog_resource_changes` checkpoint。两入口限 addp-catalog 与不可委派、不可定制的 develop.catalog.read。

- `GET /api/v1/develop/catalog-resources/changes?after_cursor={opaque}&limit=200` 拉取变化。
- `POST /api/v1/develop/runtime/catalog-references/resolve` 只解有效 dev_task，返状态、版本、摘要及 `/develop/sql?action=edit&id={id}` 或 `/develop/workflow?action=edit&id={id}`。删除或 script 同 found=false，租户边界沿[共享规则](#53-其他-owner-读取契约)。

内容、参数、物化输入、Engine 绑定及执行归 Develop，不建 CatalogComponent。DevTask 无 Owner Domain，主辅域、Glossary 及目录治理归 Catalog。失联只影响动态详情和同步。

### 5.8 Quality 当前摘要动态关联

Quality 只为 meta/data_item 的 PostgreSQL table 提供实时摘要，不另建条目、保存或回写结果。

精确 engine_id、schema_name、table_name 从 Meta 变化取得，不拆 full_name、locator 或搜索文本。调用用 addp-catalog Tenant Service 和 quality.catalog.read。

```http
POST /api/v1/quality/runtime/catalog-summaries/resolve
```

返回 configured、最近执行、关联方案通过率、open Issue 数及详情路径。未配置为 not_configured，失联为 unavailable，不回填旧评分。仅详情，不能过滤或排序。

### 5.9 Meta 数据血缘的用户上下文联邦视图

Meta 拥有血缘节点、边、时态与投影，前端按[当前 User 专业读取](#53-其他-owner-读取契约)直调。

只开放 active 条目、当前 active 的 meta/data_item 来源且观察摘要有规范正整数 item_id。路径为：

```http
GET /api/v1/meta/lineage/graph?subject_kind=data_item&item_id={item_id}&direction=both&depth=2&limit=100
```

默认两层，改变层数以同一入口重新查询。

Meta 核 meta.lineage.read、Tenant 和资源可见性。前端复用 common-frontend/graph 的 LineageViewer、DTO 和双语词条，使用已证 item_id，不拆 locator 或 full_name。

血缘独立请求，未授权、缺失或不可达仅影响其卡片。G6 按需载入。

Meta 血缘与 Model／Standard 专业关系分别保留 Owner 权限与证据。Catalog 人工跨条目关系限[推荐继任](#35-推荐继任关系)。[专业关系查询](#510-model--standard-专业关系查询契约)。

### 5.10 Model / Standard 专业关系查询契约

进入企业目录的专业来源由 owner 提供一跳专业关系图，第一批只覆盖 Model Entity、Model LogicalTable 和 Standard Metric：

```http
GET /api/v1/model/entities/{id}/relations?limit=100
GET /api/v1/model/logical-tables/{id}/relations?limit=100
GET /api/v1/standard/metrics/{id}/relations?limit=100
```

limit 默认 100、最大 200。 `addp.professional_relations/v1` 返回 subject、nodes、edges、truncated。节点由 {owner_module,resource_type,resource_id} 标识，边保留 namespaced relation_kind、原方向及可证名称、字段端点、权重、说明或备注。同端点的不同 Owner 边不得合并。

- Model Entity：`model.entity.one_to_one|one_to_many|many_to_many`；
- Model LogicalTable：`model.logical_table.entity`、`model.logical_table.fk|join`、`model.logical_table.supports_metric`；
- Standard Metric：`standard.metric.base_metric`、`standard.metric.dependency`。

数据元、术语、码值集和标准文档已进入目录，专业关系节点可按精确来源身份解析到当前可见条目；Domain、分类和单位继续作为专业上下文。域级采用读取不改变一跳图的证据所有权。

由[当前 User](#53-其他-owner-读取契约)直调，按 Model Entity／EntityRelation／LogicalModel 或 Standard Metric 的权限裁决。

### 5.11 联邦影响分析与来源身份解析

详情按 Owner 分区展示影响关系，保留各自的关系语义与证据。

- [Meta 血缘](#59-meta-数据血缘的用户上下文联邦视图)保留方向、深度及时间证据。
- [Model／Standard 专业关系](#510-model--standard-专业关系查询契约)保留 namespaced relation_kind。
- [推荐继任](#35-推荐继任关系)取 CatalogEntry 聚合。
- Quality 摘要、Domain、责任等没有明确影响边语义的事实不得为凑图而伪造关系。

前端把 {owner_module,resource_type,resource_id} 映为 {source_module,source_type,source_identity}，`POST /entries/resolve-sources` 每批 ≤200。仅查当前绑定及可见条目，需 catalog.entry.read，盘点另需 catalog.inventory.read。不存在、跨 Tenant 或不可见为 found=false，不按名匹配。

按[专业读取](#53-其他-owner-读取契约)独立显示各分区结果，关系与响应不写库或索引。

### 5.12 治理覆盖率动态聚合

`GET /governance/coverage` 要求 `catalog.entry.read` 和 `catalog.inventory.read`。直接读取本 Tenant 盘点视图中 `entry_status=active` 的权威事实，返回治理状态分布及七个维度；不另建表、缓存或同步任务。

每维返回 `covered`、`applicable`、`not_covered`、`not_applicable` 和 `coverage_rate`。百分比为 `covered / applicable * 100`，分母为零时返回 0。

| 维度 | 适用分母 | 覆盖判定 |
| --- | --- | --- |
| `business_definition` | 全部 active 条目 | Standard 五类使用 owner 最后观察的 definition_complete，其余业务名称和业务说明均非空 |
| `primary_domain` | 除 `scope_type=platform\|tenant_common` 且无 owner `domain_id` 的 Standard 五类标准稳定身份外的 active 条目 | Catalog 自有 primary Domain 存在，或 Model / Standard 最近一次最小观察摘要具有 owner `domain_id`；公共标准记为不适用，不进入“待归类”缺口 |
| `accountable_department` | 全部 active 条目 | 至少存在一个 active 责任部门 |
| `business_owner` | 全部 active 条目 | 至少存在一个 active 业务责任人 |
| `data_steward` | 全部 active 条目 | 至少存在一个 active 数据管理员 |
| `glossary` | 除 Standard 五类来源外的 active 条目 | 至少关联一个 Catalog 自有 Glossary Term |
| `component_standard_mapping` | 至少有一个 active CatalogComponent 的条目 | 该条目的全部 active CatalogComponent 都有一个已审核 StandardMapping |

三项责任分别计数；进入 `curated` 必须三项齐备，无需 Glossary。覆盖率只衡量目录治理完整度，不证明底层质量、内容授权、专业模型完整度或资产发布资格。

- 点击治理状态数量，进入 `view=inventory&governance_status=<该状态>`；`discovered` 条目走单项编目。
- 缺口用 `GET /entries` 的 `view=inventory&coverage_dimension=<维度>&coverage_state=missing`。维度、状态须成对，其他视图或状态为 400。列表复用同一适用分母与判定，total 叠加可见性及其他结构化筛选。禁止同时用 Meilisearch 名称搜索。[筛选进出规则](#治理缺口入口)。
- 主业务域、责任部门可进入[批量分配](#批量分配路由)；业务定义、人员责任和术语按条目状态编目，组件映射走数据项审核。下钻不生成治理任务或搜索投影字段。

### 5.13 Workbench Data Application 专业资源变化与动态引用

仅首次发布不可变 Application Revision 时为稳定 Data Application 聚合建档。私有未发布草稿不进入盘点；重新发布推进同一观察版本，下线只改专业状态为 offline，均保留来源 active 及 Catalog 治理状态。

PG trigger 在首发、重发、下线事务写 `workbench.catalog_resource_changes`，草稿不改 current_revision_number／publication_status 时无变化。仅回填已发布过的应用，变化序号作版本，独立 `workbench/catalog_resource_changes` checkpoint。

```http
GET /api/v1/workbench/catalog-resources/changes?after_cursor={opaque}&limit=200
```

Schema 为 `workbench.catalog_resource_changes/v1`，source_type=data_application，身份为规范小写 UUID。已产生 Revision 的应用禁止物理删除，当前仅 upsert。彻底删除须先定义 Catalog、Asset、Grant 和审计的回收。

当前摘要走以下精确批量入口。

```http
POST /api/v1/workbench/runtime/catalog-references/resolve
```

收 1–200 个 `{source_type=data_application, source_identity=<uuid>}`，按序返回 found、published／offline、最新摘要版本、当前 Revision Number、摘要及 `/data-apps/{application_id}`。未首发同 found=false。两接口限 addp-catalog 与不可委派、不可定制的 workbench.catalog.read。租户隔离沿[共用规则](#53-其他-owner-读取契约)。

草稿、组件、布局、参数及 Revision 快照与哈希归 Workbench。运行另核 workbench.data_application.execute 与 Owner Grant／Policy，组件取数由 Service 裁决。

按[Asset 解析](#61-asset-精确引用解析)取唯一当前来源，不存绑定副本。application 资产只收一个 primary，须 data_application 条目及 workbench/data_application 规范小写 UUID 来源，不按名称、运行路径或自报 URL 定目标。

### 5.14 数据字典联邦读模型

数据字典组合当前物理字段与指定时点的标准解释，仅限当前 active 的 meta/data_item 来源且具有规范正整数 item_id。无独立持久化实体。

篇内导航：[查询与修订解释](#查询与修订解释)、[同步导出与不可变快照](#同步导出与不可变快照)、[依赖失败与适用范围](#依赖失败与适用范围)、[数据字典验证导航](#数据字典验证导航)。

#### 查询与修订解释

Catalog 提供唯一查询路径：

```http
GET /api/v1/catalog/entries/{id}/data-dictionary?as_of={RFC3339}
```

- as_of 可选，省略固定本次 UTC 时点，显式值须为带时区 RFC3339。
- 核目录可见后，Catalog 以 addp-catalog 调 `GET /api/v1/meta/items/{item_id}/fields?include_details=true` 取当前物理字段，目标从精确身份解析，不从路径或快照推断。
- 仅组合已审核映射的 element_revision_id 及固定码值集，通过[精确修订批量读取](#standardmapping-展示与精确读取)解析。
- as_of 只解释固定修订生效性，Model 按时点选择修订另循自身契约。
- 响应按 Meta 字段顺序返回物理名称、原生类型、通用类型、可空、主键、默认表达式、注释等物理事实，并可选组合数据元编码、名称、定义、数据类型、格式、值域、安全等级、生效区间及码项。未关联 Element 的物理字段仍必须返回，其标准解释为 `null`。
- 物理结构始终取当前 Meta，无历史物理快照。

#### 同步导出与不可变快照

数据字典导出使用唯一同步路径：

```http
GET /api/v1/catalog/entries/{id}/data-dictionary/export?as_of={RFC3339}
```

导出沿[查询资格及 as_of](#查询与修订解释)实时重组，无客户端自报快照。
UTF-8 JSON 附件为 `catalog.data_dictionary/v1`，generated_at 是物理捕获时点，as_of 是标准解释时点。
以 `Content-Disposition: attachment` 及字节 SHA-256 强 ETag 交付不可变快照，Catalog 不存文件、任务或可重放副本。
同步导出限单个 DataItem 的有界字段集；批量、托管、审批和外部分发须另定 Asset 发布及保留策略。

#### 依赖失败与适用范围

- Meta 或 Standard 不可达时返回 `503 catalog_data_dictionary_dependency_unavailable`，仅影响本次字典查询，不影响 Catalog 详情、Alive 或 Ready。条目来源不适用时返回 `409 catalog_data_dictionary_not_applicable`，不返回空数据伪装成功。

#### 数据字典验证导航

Go T1 用 `make test-module MODULE=catalog GO_ONLY=1`，前端用 `make test-catalog-frontend`。验证范围见下列断言，运行结论以实际记录为准。[标准入口](addp测试与验收规范.md#三标准入口)。

- [服务层组合测试](../../catalog/backend/internal/service/data_dictionary_test.go)：受控 Meta／Standard 解析器验证当前字段顺序、仅组合已审核的固定修订、未映射字段保留、`as_of` 不换修订及生效区间解释，并含不适用来源和 Meta 依赖失败用例；这些夹具不证明真实 owner 调用或 PostgreSQL 行为。
- [错误映射与导出编码测试](../../catalog/backend/internal/api/handler_test.go)：验证上述 409／503 稳定码、JSON 附件字节及 SHA-256 ETag、生成时点文件名、同一快照编码稳定和缺失快照身份的拒绝；编码单测不证明完整 HTTP 响应头、代理传输或客户端下载完整性。
- 前端的 [API 路径测试](../../catalog/frontend/tests/catalogApiPath.test.js)核对查询参数、导出路径与 Blob 响应模式；[导出辅助测试](../../catalog/frontend/tests/dataDictionaryExport.test.js)核对生成时点文件名及 Blob 错误还原，不证明真实浏览器下载。

真实链路单独核目录可见性、Meta 当前字段、Standard 冻结修订、依赖失败、附件响应头、完整字节和 ETag。只有专属固定证据才认定查询、下载或 T4，发布／共享场景及空字段夹具各循原范围。

## 六、Catalog API 契约

所有用户可见错误使用 Catalog i18n；Swagger 使用中文在前、英文在后的双语注解，并为每个公开 Operation 声明 `x-addp-auth-mode` 和精确 Permission。

Catalog 业务 API 共用 `/api/v1/catalog` 前缀。

| Method | Path | 语义 |
| --- | --- | --- |
| GET | `/entries` | 权限感知的分页搜索与分面筛选 |
| GET | `/entries/facets` | 返回当前目录视图可见条目中出现的 Domain、Department 和 Engine Instance 候选引用 |
| GET | `/domains` | 读取当前 Tenant 的 Standard Domain 候选树（含零资源域） |
| GET | `/domains/:id/overview` | [精确域总览](#44-业务域总览与资源浏览) |
| GET | `/domain_standard_references` | [本域使用的标准](#44-业务域总览与资源浏览)中的 Catalog 引用 |
| POST | `/entries/resolve-sources` | 按[稳定来源身份](#511-联邦影响分析与来源身份解析)批量解析可见条目 |
| POST | `/entries/batch_governance` | 对显式选择的 CatalogEntry 原子批量分配主业务域或责任部门 |
| GET | `/reference-candidates` | 按名称分页查询当前可建立语义或责任关联的 owner 候选 |
| GET | `/entries/:id/sharing_recipient_candidates` | 当前业务负责人按[本条目资格](#接收方选择与办理候选)选择同 Tenant 的有效账号或项目组最小显示摘要 |
| GET | `/entries/:id/sharing_boundary` | [批准前只读核验当前共享边界](#业务确认与不可变决定) |
| POST | `/entries/:id/sharing_decisions` | 按显式动作保存[不可变业务决定](#业务确认与不可变决定) |
| GET | `/entries/:id/sharing_decisions` | 分页读[可见共享历史](#共享历史与签发结果) |
| GET | `/entries/:id/sharing_decisions/:decision_id` | 在[上述复核资格](#共享历史与签发结果)内读取原决定，不重新确认 |
| GET | `/entries/:id/sharing_decisions/:decision_id/fulfillments` | 动态只读查询[原办理及签发历史](#共享历史与签发结果)，不表达当前访问 Allow |
| GET | `/entries/:id/sharing_decision_candidates` | 有源办理资格的当前 User 读取[仍有效的决定摘要](#接收方选择与办理候选)，精确解析其接收方名称 |
| POST | `/entries/:id/sharing_fulfillments` | 以持久决定[登记绑定并请求受理](#准备绑定与可信依据) |
| GET | `/entries/:id/sharing_fulfillments` | [本人原办理分页](#本人办理历史) |
| GET | `/entries/:id/sharing_fulfillments/:request_id` | [本人原办理详情](#本人办理历史) |
| GET | `/entries/:id` | 读取聚合详情、来源、语义和责任 |
| GET | `/entries/:id/data-dictionary` | [当前物理字段与冻结标准修订](#查询与修订解释) |
| GET | `/entries/:id/data-dictionary/export` | [同步下载字典 JSON 快照](#同步导出与不可变快照) |
| PUT | `/entries/:id` | [完整编目聚合写入或撤销编目](#41-治理状态转换)，仅 discovered\|curated |
| PUT | `/entries/:id/governance` | [治理状态及继任维护](#41-治理状态转换) |
| PUT | `/entries/:id/responsibilities` | [弃用条目的责任移交](#41-治理状态转换) |
| GET/POST | `/standard-mappings` | 分页读取或创建[字段/组件标准映射候选](#standardmapping-候选与审核)；创建必须携带确定数据元修订和来源证据 |
| GET | `/standard-mappings/revision-options` | Catalog 使用运行身份动态返回所选数据元[可用的已发布修订](#standardmapping-展示与精确读取)，供候选映射下拉选择；不复制 Standard 修订事实 |
| GET/PUT/DELETE | `/standard-mappings/:id` | 读取、完整更新或删除仍为 `proposed` 的映射，写操作使用[映射自身 `version`](#standardmapping-候选与审核) |
| POST | `/standard-mappings/:id/approve` | [原子批准候选及撤回旧映射](#standardmapping-候选与审核) |
| POST | `/standard-mappings/:id/reject` | [驳回候选](#standardmapping-候选与审核)并记录审核意见 |
| POST | `/standard-mappings/:id/withdraw` | [撤回当前 approved 映射](#standardmapping-候选与审核)并记录原因 |
| POST | `/entries/:id/rebind-source` | 显式把新 DataItem 来源重绑到既有条目 |
| GET | `/entries/:id/history` | 读取该条目的治理和重绑审计 |
| GET | `/governance/tasks` | 分页读取责任失效治理队列；默认只返回 open 任务 |
| GET | `/governance/coverage` | 动态聚合资源盘点范围内 Catalog 自有治理覆盖率 |
| GET | `/me/entries` | 按当前 User 的责任、收藏或关注关系分页读取“我的目录” |
| GET | `/me/entries/:id/marks` | 读取当前 User 对条目的收藏与关注状态 |
| PUT | `/me/entries/:id/marks` | 原子替换当前 User 对条目的收藏与关注状态 |
| GET | `/me/project-groups` | 动态返回当前 User 可读取或维护目录集合的 Project Group 显示摘要与成员角色 |
| GET | `/collections` | 分页读取当前 User 可参与的 Project Group 目录集合 |
| POST | `/collections` | 在当前有效成员关系覆盖的 Project Group 内创建目录集合 |
| GET | `/collections/:id` | 读取集合及当前仍可见的目录条目 |
| PUT | `/collections/:id` | 使用集合 `version` 原子更新名称、说明和完整条目集合 |
| DELETE | `/collections/:id` | 使用集合 `version` 删除集合聚合 |
| POST | `/runtime/sharing-fulfillments/:request_id/basis` | [System 按原请求核验办理依据](#准备绑定与可信依据) |
| POST | `/runtime/references/resolve` | Asset 按 CatalogEntry UUID 精确批量校验可组合与可发布状态 |

不存在用户手工创建或删除 DataItem CatalogEntry 的 API。创建只来自变化源，删除以来源 `missing`、治理 `deprecated` 或条目 `merged` 表达。

[编目与治理](#41-治理状态转换)均需正整数 version，成功返回完整资源。继任字段只由治理子资源接收规范 UUID 或 null。版本冲突为 `409 catalog_entry_version_conflict`，不自动重试。继任不合规为 `409 catalog_recommended_successor_invalid`。

### 批量分配路由

`POST /entries/batch_governance` 要 catalog.inventory.read 与 catalog.entry.update，每次只分配主域或责任部门。[缺口入口与口径](#512-治理覆盖率动态聚合)。

1. 请求显式列出 1–200 个互异的 `{id, version}`、一个 `operation=assign_primary_domain|assign_accountable_department` 和 owner 稳定 `reference_id`。不接受筛选条件、查询全选或手填裸 ID。
2. 锁外由 Owner 精确核目标，事务内按 UUID 排序锁全部条目。不存在、跨 Tenant、非 active、版本冲突或目标不可引用即整批回滚。批量主域遇 Model business_entity／logical_model 或 Standard 五类对象，返回 `409 catalog_batch_governance_unsupported_entry`。
3. 每条升版本、按共同 batch_id 写独立审计及搜索任务，原序返回 {id,version}。其他关系和状态保留，不建治理任务。只按逐条版本并发控制，冲突保留选择及输入，刷新后显式确认。

### 目录列表与分面路由

`GET /entries` 返回 `{data,total,page,page_size,total_pages}`。view 省略取 governance，inventory 额外要求 `catalog.inventory.read`，缺权限返回 403。排序用白名单。Swagger 逐项声明 search、entry_type、source_status、governance_status、visibility、primary_domain_id、accountable_department_id、source_engine_id、coverage_dimension 和 coverage_state 等参数。缺口参数互斥与 400 条件见[治理覆盖率动态聚合](#512-治理覆盖率动态聚合)。

#### 动态名称解析与失败边界

分面及候选的机器名称读取沿[Owner 共用规则](#53-其他-owner-读取契约)，各自先核当前功能权限，不复制候选或索引。失败不影响已存关联、普通列表及 Ready。

| 失败位置 | 响应 |
| --- | --- |
| `/entries/facets` 名称解析 | 仅该分面 unavailable，其余仍返回 |
| `/reference-candidates` 候选读取 | 当前请求返回 `503 catalog_reference_validation_unavailable` |

两者均不以裸 ID 补名，候选失败也不开放手填 ID。

#### 分面与导航

`GET /entries/facets` 沿列表的 Tenant、视图、可见性及盘点资格。主域计整个视图，责任部门再限 primary_domain_id，类型再限 accountable_department_id，引擎再限 entry_type。只对当前可见条目实际引用的 ID 计数与批量取名。[名称与失败](#动态名称解析与失败边界)。

Standard 精确解析的 domain_path 仅用于本次层级显示。无条目父域不补为分面，子域保留路径。域候选、导航和编辑共用 BusinessDomainSelect，每层缩进 16px，搜索或父缺失显示全路径，选框显示名称。

前端以可键盘操作的名称与数量选项呈现 Domain、Department 和 Entry Type 导航；Domain 或 Department 数量过多时在各自区域内部滚动，不把全量 DataItem 改造成节点树。Engine Instance 继续使用可搜索选择器。所有稳定 ID 只用于提交和恢复 URL；裸 ID 输入框与列表中的裸 Engine ID 列都不是正式交互路径。

“待归类／待分配部门”的虚拟入口、进入与退出筛选统一见[治理缺口入口](#治理缺口入口)；缺口参数及拒绝条件沿[治理覆盖率动态聚合](#512-治理覆盖率动态聚合)执行。

### 编目候选路由

编目候选统一走 `GET /reference-candidates`，要求 `catalog.entry.update`。必填 `reference_type=domain|glossary|element|department|user`，可按 search 搜索，page／page_size 分页，每页最多 50。仅列本 Tenant 可新建关联的对象；标准分页中返回字符串 id、name、可选 code 和当前 status。业务域另带根至当前域的名称数组 domain_path。

Catalog 调 Standard `GET /api/v1/standard/references/candidates` 或 System `GET /api/v1/system/runtime/catalog-references/candidates`，按[共用身份及失败规则](#动态名称解析与失败边界)。名称或编码搜索，域可按路径、父先于子分页且保留完整 domain_path。

推荐继任和治理任务筛选使用 Catalog 自有 `/entries` 的权限感知名称搜索。编辑既有关联可展示 observed_snapshot，注明“最近确认”；fingerprint、Meta Item ID 仅作技术溯源。

### 专业来源与动态展示

#### 来源快照与引擎显示

[来源快照](#22-sourcebinding)只作观察。[Owner 读取](#53-其他-owner-读取契约)取当前事实。Meta 显示原名、类型及 full_name，企业名称不代替物理名。稳定 ID 只作溯源，指纹缩略并可悬停读全。

System 动态返回引擎名称、类型、生命周期及 current／missing／unavailable。详情的 source_engine 用 Meta engine_id，source_resolution.engine_references 用专业摘要的 engine_id／runtime_engine_id 并原键返回。失败仅影响本次名称，不回写或裸 ID 补名。

#### 专业读取与页面入口

完整专业事实按[当前 User 读取](#53-其他-owner-读取契约)。业务域沿 Standard 层级名称，指标分类／计量单位分别用 standard.metric.read／standard.unit.read，失败标不可用。有对象读取权的摘要仍独立展示，跳转资格另核。

专业源、详情及固定修订链接共用 allowsConsoleRoute，核目标路由、现身份及完整入口权限，变更即刷新。跳转前再核，未登记关闭入口。

### 共享确认与接收方显示

接收方名称、编码、失败及当前账号标识统一见[接收方名称解析](#接收方名称解析)。

各入口仍独立判权。[确认创建](#业务确认与不可变决定) · [候选](#接收方选择与办理候选) · [共享历史](#共享历史与签发结果) · [本人办理历史](#本人办理历史)。

### 责任治理队列路由

Console／Catalog 责任队列用 `GET /governance/tasks`，支持默认 open 的 status、entry_id、page、page_size，返任务、现条目名和版本。名称搜索按盘点资格切视图，仅提交所选 entry_id。任务跳条目编目页。[队列读写资格](#责任治理队列)。

### 个人目录与集合路由

个人目录和 marks 的主体、权限及可见性沿[个人目录规则](#33-个人目录视图收藏与关注)。`GET /me/entries` 必须显式提交 `relation=responsible|favorite|following`，只接受 `page` 和 `page_size`，使用标准目录分页结构；marks 目标条目不可见时统一返回 `404`。

集合准入沿[成员与权限规则](#34-project-group-目录集合)。更新提交 version、name、description 及完整 entry_ids；创建提交当前有效成员所在的 project_group_id 和同样业务字段。删除仅提交 version，冲突返回 409。

`GET /me/project-groups` 按[有效成员资格](#34-project-group-目录集合)取本人组，Catalog 调 System `POST /api/v1/system/runtime/catalog-references/resolve`。返成员角色、名称、编码、状态、can_read／can_update，名称不入凭据、库或索引。失联为 `503 catalog_reference_validation_unavailable`，集合及 Ready 独立，不用 ID 补名。

### 6.1 Asset 精确引用解析

`POST /runtime/references/resolve` 只接受 1 到 200 个规范 CatalogEntry UUID，不接受 Tenant ID，并必须同时校验 `addp-asset` Service Client 与 `catalog.reference.read` Permission。响应按请求顺序返回：

- `found`：该 UUID 属于当前 Tenant；跨 Tenant 与不存在统一返回 `false`；
- `selectable`：条目为 `active`、治理状态非 `deprecated`，且当前来源为 `active`；
- `publishable`：在 `selectable` 基础上，治理状态必须为 `curated` 或 `certified`；
- 条目状态、治理状态、来源状态、展示名和当前聚合版本。

创建或编辑 Asset 组件核全部 selectable；单条或批量发布在同一请求重新核全部 publishable。历史快照不替代实时校验；失联只阻断相应写操作，独立于 Asset Ready。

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

- `catalog.entry.read` 是读取目录条目列表和详情的基础权限；其他专业路由按其登记分别检查。
- `catalog.inventory.read`：在 `catalog.entry.read` 基础上额外查看自动盘点和 `inventory` 条目；不能单独授权读取接口；
- `catalog.entry.update`：编目和普通关系维护；
- `catalog.standard_mapping.review` 审核、驳回或撤回组件映射；候选维护用 entry.update，条目认证用 entry.certify。提交与审核可同人，逐次独立审计；Copilot 服务身份无审核权限。[映射审核](#standardmapping-候选与审核)
- `catalog.entry.certify`：推进到 `certified`；
- `catalog.entry.deprecate`：弃用、撤销弃用及维护推荐继任项，均同时要求读取与编目维护权限；
- `catalog.source.rebind`：显式来源重绑；
- `catalog.audit.read` 读取目录审计。
- `catalog.sharing_decision.create` 配合条目读取权限用于[共享确认](#业务确认与不可变决定)；人员办理另需 System 的 `system.engine_access_fulfillment.create` 和有效管理委派。
- `catalog.sharing_fulfillment.read` 限固定 `addp-system` 服务身份[反查已登记的办理依据](#准备绑定与可信依据)，不授权人员浏览候选。
- `catalog.reference.read`：由 `addp-asset` 精确批量解析可组合和可发布状态；不授权用户列表或盘点视图。
- `catalog.collection.read`：目录集合读取功能 Permission；实际准入见[集合访问规则](#34-project-group-目录集合)；
- `catalog.collection.update`：目录集合创建、更新和删除功能 Permission；权限组合与成员边界见[集合访问规则](#34-project-group-目录集合)。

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

Elasticsearch 与 Meilisearch 共用文档、过滤与数据库复核，前者由 Common 提供连接，Catalog 拥有映射。真实双引擎入口 `make test-common-elasticsearch COMMON_ELASTICSEARCH_TEST_ARGS="--test platform-catalog"` 覆盖 Tenant／部门、状态、更新、删除与分页，分词和排序可不同。生产仍用 Meilisearch。

Meta 技术树索引、Manager 内容索引、Catalog 企业元数据索引和 Asset 已发布资产索引必须物理或逻辑隔离，不能继续复用 `asset` 文档模型。

Manager 管技术内容全文与向量及索引生命周期，Meta 只经正式 Tenant Runtime API 投递。Manager 失联不影响扫描持久事实，记 index_failed。[投影构建与完成判定](addp元数据扫描机制规范.md#dataitem-技术元数据搜索投影)。

以下是 Meta 投递及删除入口，均核 addp-meta Tenant Service、manager.content_index.update 与可信 Tenant。

- `POST /api/v1/manager/runtime/content-documents/batch_update` 幂等提交 1–100 项，文档身份为唯一 DataItem fingerprint，整批外部成功才 204。
- `DELETE /api/v1/manager/runtime/content-documents?engine_id={engine_id}` 删除本 Tenant 指定引擎的投影，可按 `data_item_type`、`schema`、`bucket`、`path_prefix` 收窄到 Meta 扫描范围。

节点缺失走同一 DELETE，传 engine_id、重复 document_id 与 UUID operation_id。登记事务绑定 Tenant、引擎和精确指纹，记录最近删除。同参取原回执，换范围拒绝，外部确认才 204，未知核清原操作。

指纹有删除史时写入带最近 after_delete_operation_id，否则留空。登记核绑定及删除终态，迟到旧写拒绝。恢复提交当前快照，沿字段归属和正文保护。

Manager 搜索按既有 System 授权观察核对 Meta 当前操作 ID 与候选快照。对象恢复而旧索引未清时，目录可显示技术事实，搜索仍排除旧文档。

Manager 内容索引固定使用独立配置 `MANAGER_SEARCH_CONTENT_INDEX`，不得继续读取 `MEILISEARCH_ASSET_INDEX`。内容检索返回 `document_id`、`data_item_type` 和 Locator 等技术资源字段，不暴露 `asset_id` / `asset_type` 旧词族。

## 十、运行、配置与基础设施

- 模块目录：`catalog/`；数据库 Schema：`catalog`；
- Backend 开发与容器端口：`8192`；Frontend 开发端口：`5189`；Frontend 容器端口：`8120`；
- BasePath：`/api/v1/catalog`；Console 模块前缀：`/catalog`；
- 必需 Infra：Catalog PostgreSQL Schema；第一阶段企业搜索启用后 Meilisearch 也属于本模块必需 Infra；
- System URL 和 `CATALOG_SERVICE_CLIENT_SECRET` 来自根环境配置；Meta / Standard URL 是运行时软依赖配置，不参与 Ready；
- 进程使用 `/health/live` 和 `/health/ready`，自身必需 Infra 正常后 Ready，另行上报 System 注册状态；
- Meta、Standard、Manager、Asset 不可达不得出现在 Ready 必需检查中。

System 唯一供应内置 addp-catalog Tenant Runtime Service Principal／OAuth Client。拒绝内部 API Key 及自报 Tenant Header。

## 十一、数据库迁移与旧路线删除

新增 Schema 和表必须通过 Catalog 自身迁移创建；`scripts/infra/init-postgresql.sql` 只登记 Schema 与注释。跨模块引用均为带 Tenant 的软引用，不建立跨 Schema FK。

阶段性迁移顺序固定为：

1. Meta 建立 DataItem 变化日志并回填现有 DataItem；
2. Catalog 从变化历史自动建档并验证一源一条目；
3. Manager 增加 Catalog 摘要与跳转；
4. Asset 切换为 `AssetComponent.catalog_entry_id` 多对象组合；
5. 删除 Asset 跨 Meta / Standard / Service / Develop 自动发现；
6. 删除 Meta `assets/discoverable`、`AssetRecord` 词族和企业目录含义的旧索引；
7. 删除 `{source_module, source_reference}` 资产来源主路径和所有 fallback。

`asset.asset_components` 用 CatalogEntry UUID 软引用，role 仅 primary／supporting，sort_order 稳定。每 Asset 恰有一个 primary、至少一个组件，同一条目不能重复。创建与编辑原子替换完整聚合。

迁移保留 Asset 主记录、申请、授权、评价和目录归属。移除旧 `{source_module, source_reference}` 前将 published 原子置 offline，草稿和下架记录保留。管理者显式选 CatalogEntry 并通过发布校验后再上架；不按旧来源回填或保留兼容读。

每一步都必须在同一变更中同步 API、Swagger、前后端调用方、根 Makefile、CI 注册和文档，不能保留双轨等待“以后迁移”。

## 十二、最小验收

本节定义最低判据。入口见[测试与验收规范](addp测试与验收规范.md#三标准入口)，固定源码、失败与未覆盖项见[Catalog 验证导航](../../catalog/CLAUDE.md#验证导航)。页面、接口及完整链路分别认定。

实现前必须登记 Catalog 到模块自动发现、Gateway、Console、开发脚本、Docker Compose、Swagger、授权 Manifest、根 Makefile 和 GitHub Actions。最小验收至少覆盖：

- 相同变化重复消费只产生一个 CatalogEntry；
- checkpoint 与业务写入原子提交，失败不越过变化；
- Catalog 在 Meta / Standard 不可达时仍可启动并 Ready，依赖操作明确失败并可恢复；
- `discovered` 默认不可被普通目录读者发现；
- 版本冲突无任何业务或投影副作用；
- 重绑保留历史、临时条目变为 `merged`，不产生两个规范身份；
- 跨 Tenant fingerprint、Standard ID、Department ID 和 User ID 均不可探测；
- 搜索索引可从 PostgreSQL 重建，索引不可用不改变权威事实；
- Swagger 路由覆盖和授权覆盖报告通过；
- 旧发现、旧索引和旧来源字段删除后不存在兼容路由、字段或 fallback query。

真实 T4 `enterprise-catalog-publishing` 见[发布、生命周期与共享受理](testing/scenarios/授权与共享.md#发布生命周期与共享受理)。用同一专用 User 在 Console 核双视图、覆盖率、详情和名称，沿精确来源核重扫幂等、建档编目、弃用移交、撤销及 Asset 组合发布至 Portal。

退出只通过正式 API 删除临时 draft／offline Asset 和临时资产目录，published 须先下架。核临时资源零残留并回读永久夹具完整编目。
