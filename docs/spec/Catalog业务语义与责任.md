# Catalog 业务语义与责任

[返回企业资源目录实现规范](addp企业资源目录实现规范.md#三业务语义与责任模型)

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

操作资格见[权限与审计][doc2]，已审核映射的字典组合与时态解释见[查询与修订解释][doc3]。

#### StandardMapping 展示与精确读取

- `POST /api/v1/standard/runtime/element-revisions/resolve-exact` 按[批量解析][doc1]最多读 200 个互异修订，按序返回 revision_id、found、snapshot。published／withdrawn 的历史修订可读，从未发布同 found=false。创建或补选仍核 element_id 及当时 published。Model 的 element_id＋as_of 沿[修订解释][doc3]。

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

Catalog 按 Tenant 对账 active／needs_transfer 责任，按[System 精确批量解析][doc1]取得每批至多 200 个主体。写回时锁定条目和责任，逐条核对主体、角色、责任状态和核验时间。若在查询期间责任已被替换或重新核验，丢弃该条旧结果，后续周期再核对。对仍匹配的责任，在同一事务内执行以下规则。

1. active 主体不存在或不可引用时，置 needs_transfer、开一条 responsibility_transfer，推进条目版本并写审计和搜索任务。
2. 重复对账沿同一 open 任务，不重复变更版本或审计。
3. 原主体恢复可引用时，责任恢复 active，任务以 reference_restored 结案并推进版本。
4. [完整替换责任][doc4]移除失效关系时，同一事务以 `responsibility_replaced` 解决对应任务。没有独立忽略或手工关单入口。

仅责任主体名称变化时，更新快照并登记搜索任务，保留条目版本，不新增责任状态变更审计。索引写入完成时复核责任名称，旧名称晚写入时重新排队刷新。

审计逐项显示角色、主体、前后状态和原因。同角色异主体分别显示，原事件可展开，当前名称不覆盖历史。

#### 责任治理队列

队列只处理已关联 Department 或 User 失效产生的 `responsibility_transfer`。未编目、缺主域或责任通过资源盘点下钻处理。

`catalog.governance_tasks` 保留条目、类型、角色、主体、原因、observed_snapshot、open/resolved、发生及解决时间和方式。同 Tenant／条目／角色／主体最多一条 open，无跨 Schema FK 或 System 反向投影。主体用快照，条目名动态解析，未知方式标未知。

队列要求 `catalog.entry.read` 与 `catalog.entry.update`。列表、计数、精确筛选沿条目当前可见性。有 `catalog.inventory.read` 的租户治理人员可发现责任部门已失效的条目，无需原部门成员关系。筛选与入口见[责任治理队列路由](Catalog管理与查询接口.md#责任治理队列路由)。

修复提交完整责任及版本，认证／弃用门禁见[治理状态转换][doc4]。最后一个有效 tenant.administrator 受 IAM 保护，其显式读取、盘点、维护与认证权限可用于修复。修复不派生责任、源读取或共享批准权。

#### 3.2.1 责任与实际数据授权

本节只规定 Catalog 的批准、办理和历史投影。实际 Grant、管理范围与访问裁决归 System，Owner 事实按[其他 owner 读取契约][doc1]动态读取。

篇内入口：

- 职责与来源：[授权职责与直接授权](#授权职责与直接授权)、[责任历史与来源身份](#责任历史与来源身份)。
- 批准与办理：[业务确认与不可变决定](#业务确认与不可变决定)、[接收方选择与办理候选](#接收方选择与办理候选)、[准备绑定与可信依据](#准备绑定与可信依据)、[受理分界与办理窗口](#受理分界与办理窗口)。
- 恢复与记录：[受理核清与自动续办](#受理核清与自动续办)、[本人办理历史](#本人办理历史)、[共享历史与签发结果](#共享历史与签发结果)。
- 页面与名称：[业务授权工作区](#业务授权工作区)、[接收方名称解析](#接收方名称解析)。

##### 授权职责与直接授权

负责人确认用途，数据管理员界定范围与编目，技术维护者核可执行性。实际访问仍须独立核功能权限和资源授权。共享确认、办理和撤销分别检查 Permission，编目、责任、管理员或委派身份不自动取得资格。Catalog 只保存责任与业务决定，System 独占 Grant、管理范围及访问裁决。故障保留已有 Grant，不把当前办理转换为新授权。首次办理查当前依据，受理后仅沿原绑定、原窗口同参续办。完整分工见[授权上下文 5.5](addp授权上下文规范.md#55-目录责任业务授权决定与源数据授权)与[直接授权和业务批准](addp授权上下文规范.md#555-直接授权业务批准与明确交接)。

##### 责任历史与来源身份

首次由 System 核验的有效 `business_owner` 即建立责任，不要求 `curated`。内部事实 `business_responsibility_established` 只允许 `false|true|NULL`，不得出现在用户请求、API、索引或专业投影。新条目写 `false`，保存有效负责人时同事务置 `true` 并审计完整输入，禁止 `true` 回退及 `NULL/false` 互转。迁移只能依据当前负责人、编目事实、审计或明确责任角色回填 `true`，不得补造人、时间、Grant、业务版本或索引。

条目历史不证明某 EngineCatalogPath 从未建立责任。旧绑定、重绑、当前主体、精确目标及并发顺序分别核验。Engine／Item ID 必须无损解析，非法或越界保持未解析，不改来源、Owner 或责任历史，合法 ID 仍核完整路径与权限。

##### 业务确认与不可变决定

负责人可确认普通查看或读取，包含本人及当前项目组。期限用 `at_time` 或 `until_revoked` 明确表达，按 UTC 微秒截断。委派、临时接入、原值、写入及 DDL 不走此入口，访问仍核身份、成员、功能、撤销和 Security。

来源仅限 Meta 已扫描的原生 table，由 addp-catalog Tenant Service 调 `common/client.MetaClient.ReadAuthorizationFacts` 获取完整边界和原名路径，并按 System 描述核 active Engine 与目录模型，不读源库或用显示字段推断。`metadata_read` 仅限 PG，事实格式沿[授权资源描述契约](addp元数据扫描机制规范.md#授权资源描述契约)。

`POST /entries/:id/sharing_decisions` 要当前 Tenant 负责人、`catalog.entry.read` 与 `catalog.sharing_decision.create`，条目和来源须 active 且未弃用。请求显式提交 decision_id、version、动作、接收方、期限、用途和 `expected_boundary_hash`，服务端核主体、时间、精确路径与权限，非法动作拒绝。

POST 锁外取事实，按条目→来源→责任加锁重核版本与摘要。决定、审计及版本原子写入，冻结指纹、边界、路径、绑定、责任和原 Principal／Membership／授权版本，不存 Token 或 Role。同编号、原人、同参只回原记录，异参冲突。决定不冻结责任、不登记待核清或 Grant，执行侧另验。

##### 接收方选择与办理候选

| 入口 | 当前资格及可见内容 |
| --- | --- |
| `GET /entries/:id/sharing_recipient_candidates` | 沿确认资格读取同 Tenant 有效 user／project_group，分页最多 50，返回类型、字符串 ID、名称、编码和状态，不返回成员或角色。 |
| `GET /entries/:id/sharing_decision_candidates` | 需条目读取、System 办理权限和引擎管理范围。沿原 User Token 调 System `GET /engines/:id/access_handling_scope` 核管理范围和版本，只列当前来源、责任有效的批准，返回冻结 target、fingerprint、boundary_hash，不返回用途或编辑能力。 |

两类候选锁外读取，响应前重核可见性、权限期限、来源和责任。办理候选另核绑定版本与决定期限，换源、弃用、失效或同账号重新接任均排除旧决定。候选不冻结或登记待核清，也不开放手填。

已有 Grant 只有具备 `system.engine_access_grant.read` 才可观察同目标的 active Grant。命中显示期限并阻止新办，完整未命中显示待办理，无权、失败或分页不全显示待核查。边界匹配和当前访问仍由 System 证明，防重归 System。

已有批准按当前资格、原责任、精确项、边界、接收方、动作和期限模式分组，每组取最新后计数分页。等价决定复用原编号，异号冲突在条目锁内核来源版本、责任 ID 与 Membership。退租重入不恢复旧资格。

##### 准备绑定与可信依据

接收方、动作和期限取持久决定。按条目→来源→原责任加锁核 Tenant、绑定版本、active 关系、原确认账号和数据库时钟，聚合版本不得倒退。

Catalog 准备、System 受理、关闭和直接签发共用 `common/authorization.EncodeSharingTarget`。目标必须有显式根，Engine ID 为无损正 int64，最多 64 段且 JSON ≤16 KiB，保留原名、大小写、空白和分隔符，拒绝非法 UTF-8 与越界。编码只证明值形态，身份与授权另核。

`POST /entries/:id/sharing_fulfillments` 只收请求和决定编号。锁外取用户、机器和远端事实，锁内按数据库时钟核权限、可见性及原决定，先提交不可变绑定再调 System `/runtime/engine-access-fulfillments/:request_id/accept`。结果未知保持 `pending` 并保护依据。

同 Tenant／条目的登记、核清和依据变动串行，保护实际角色、主体与原来源。Catalog 只存原绑定和两个进度标记，受理状态、时刻和截止归 System。`POST /runtime/sharing-fulfillments/:request_id/basis` 仅允许具 `catalog.sharing_fulfillment.read` 的 addp-system Tenant Service 锁外调用，Catalog 锁内核已提交绑定和确认身份，System 另核 IAM、管理范围、权限和接收方。缺机器凭据只阻断新受理。

##### 本人办理历史

列表和详情核 Tenant User、条目可见、办理权限及原引擎当前管理范围。返回原编号、决定、目标、接收方、动作、期限和创建时间，不披露机器身份、授权版本或用途。名称失败按[接收方名称解析](#接收方名称解析)降级，跨源、弃用或过窗仍按当前资格读取原请求。恢复只允许显式提交原请求和决定编号，GET 只读。

##### 受理分界与办理窗口

责任移交或失效后旧负责人不得新确认。治理任务、可见性和 `needs_transfer` 均不授源访问，也不能在同一请求中自设责任取得批准资格。以 System 持久受理事务提交为分界，受理前移交、弃用或重绑须重新取得依据，受理后仅原编号原参续办。未知只核原回执，已受理只证明进入签发。

自动签发限受理事务时间起 5 分钟，并与绝对到期取早。重试不刷新窗口。过窗未签必须重新取得依据及受理，已签丢响应只取原结果。弃用阻断新确认与受理，不撤已有 Grant，撤销弃用不复活旧依据。[规则生命周期](addp授权上下文规范.md#553-责任变化与访问规则生命周期)。

##### 受理核清与自动续办

1. 锁外查原请求，仅 System 明确未找到才同参关闭。超时、拒绝、冲突和数据库错误继续保护。核完整绑定后按条目→记录加锁，一次写 `resolved_at`。
2. `accepted` 先查原签发史，明确未签才同参签发。`closed`、已有签发或明确过窗时一次写 `fulfillment_checks.grant_reconciled_at`，不得早于 `resolved_at`，其他失败与旧 NULL 仍待办。
3. `SystemFulfillmentClient` 使用固定 addp-catalog Tenant Service。每分钟处理满一分钟的未结束请求，按时间和编号 keyset 每批 100，单项 30 秒，失败后延且不中断后批。不按年龄关闭、删除、重建受理、续期或门控 Ready。

HTTP／数据库用例只证明 Catalog 层，真实 OAuth 双服务 Online T4 和执行侧读取另行验收。

##### 共享历史与签发结果

`GET /entries/:id/sharing_decisions` 及详情限当前 Tenant User、条目可见、`catalog.entry.read` 和 `catalog.sharing_decision.create`。原确认人可读本人历史，当前有效负责人可复核条目全部历史。分页先过滤资格，换源或原确认到期不剔除历史。

`GET /entries/:id/sharing_decisions/:decision_id/fulfillments` 和本人办理历史均按不可变绑定锁外取 System 的 state、时间、期限、签发和 `unissued_reason`，返回前复核条目权限及绑定。依赖或绑定错误为 503。

| 回执或字段 | 解释 |
| --- | --- |
| `pending` | 仅 System 明确未找到受理结果，依赖或绑定失败须报错。 |
| `accepted/closed` | 记录原请求状态，`granted_at` 只证明历史签发，当前访问仍独立核源权限、资格、撤销和安全条件。 |
| `unissued_reason` | 动态透传 `relation_exists/window_expired/closed`，与已签发历史互斥，刷新不能续期。 |

历史 GET 只组合事实，不关闭、核清、续期、续签或写审计、Grant、状态和名称副本。Catalog 时间标记不作签发判断。

##### 业务授权工作区

“业务授权”Tab 分为批准、办理、记录三块。“前往引擎授权”进入 System Grant 管理。负责人、办理人和接收方独立核资格，可同人或不同人。

| 区域 | 操作与结果 |
| --- | --- |
| 批准数据使用 | 当前负责人选择接收方、期限和用途，提交后固定编号并进入只读详情。 |
| 办理访问授权 | 分页选择仍有效的批准，核接收方、边界和期限后按原 request_id／decision_id 提交。 |
| 批准与办理记录 | 在“业务批准记录／我的办理记录”间切换，各按读取资格只读刷新。 |

进度区分批准、受理和签发。无匹配或依赖失败保持未知，换批准清旧办理及 URL 请求号，未知时锁定原号和参数并显式同参恢复；重载只 GET。

##### 接收方名称解析

按精确 `recipient_type＋recipient_id` 动态取名、编码和状态，返回前重核权限与可见性。创建响应和历史用 `resolved|not_found|unavailable` 表达名称事实，解析失败仍保留记录；办理候选只解析当前页，System 不可达则请求失败。名称和编码只作显示，不落库、不改变授权参数，也不以裸 ID 或旧快照补名。“当前账号”按 User Principal 精确匹配，项目组同号不匹配。

### 3.3 个人目录视图、收藏与关注

个人标记存于 `catalog.entry_marks`，唯一键为 tenant_id、user_id、catalog_entry_id、mark_type。favorite 用于回看，following 表示订阅意图。

标记独立，不改条目版本、治理、排序、可见性或授权。关注只记录意图，条目不可见时保留但隐藏。

“我的目录”仅含 responsible、favorite、following。责任视图取 Catalog 责任，其余取个人标记。治理队列沿 `/governance/tasks`，最近访问归 Console；独立草稿模型待定。

个人标记只允许 `principal.type=user` 操作，并复用 `catalog.entry.read`；Service Principal 不得建立个人标记。写入使用完整目标集合 `{favorite, following}` 原子替换当前 User 在该条目上的标记，不接受客户端提交 User ID 或 Tenant ID。路由参数与不可见目标响应见[个人目录与集合路由][doc5]。

### 3.4 Project Group 目录集合

`catalog.collections` 保存 UUID、Tenant、project_group_id、名称、说明、正整数 version、创建人与时间；`catalog.collection_entries` 保存条目和加入人。同组集合名称唯一，集合内条目唯一，外键限 Catalog 自身。

成员加入集合不会改变条目版本、治理或责任，不扩大目录或源数据可见性；列出集合内容时仍按条目本身判权。

集合读取要求 `catalog.entry.read`＋`catalog.collection.read`，写入另需 `catalog.collection.update`。以当前 AuthContext 核目标组成员，条目另验同 Tenant 及可见性。[权限与审计][doc2]。

项目组关闭后有效 AuthContext 移除该组，集合不可读写但保留历史。组织及成员事实归 System；移除角色的组织 Scope 不变更组织层级、成员、源 Grant 或已有批准。

集合写入按自身 version 并发控制、写 Catalog 审计。成员一次提交完整 CatalogEntry UUID 集合，具体正文及项目组摘要见[个人目录与集合路由][doc5]。

### 3.5 推荐继任关系

弃用的 active 条目最多推荐一个**其他**同 Tenant 条目，同一目标可被多条弃用记录推荐。选择时目标须为 active、来源有效且已 curated 或 certified。仅查 Catalog 本地；目标后来来源缺失或弃用，仍保留历史关系并展示当前状态。

`recommended_successor_entry_id` 仅随治理命令 `PUT /entries/:id/governance` 写入，使用条目 version，持有弃用操作所需权限才可设置、变更或清除。通用编目不能写该字段。它是 Catalog 唯一自有的跨条目业务关系；依赖、产出、服务与血缘归专业 Owner，术语同义、首选和替代归 Standard，无通用 related 编辑入口。

[doc1]: Catalog来源同步与影响分析.md#53-其他-owner-读取契约
[doc2]: addp企业资源目录实现规范.md#八权限与审计
[doc3]: Catalog来源同步与影响分析.md#查询与修订解释
[doc4]: addp企业资源目录实现规范.md#41-治理状态转换
[doc5]: Catalog管理与查询接口.md#个人目录与集合路由
