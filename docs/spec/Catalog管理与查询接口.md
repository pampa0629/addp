# Catalog 管理与查询接口

[返回企业资源目录实现规范](addp企业资源目录实现规范.md#六catalog-api-契约)

## 六、Catalog API 契约

所有用户可见错误使用 Catalog i18n；Swagger 使用中文在前、英文在后的双语注解，并为每个公开 Operation 声明 `x-addp-auth-mode` 和精确 Permission。

Catalog 业务 API 共用 `/api/v1/catalog` 前缀。

| Method | Path | 语义 |
| --- | --- | --- |
| GET | `/entries` | 权限感知的分页搜索与分面筛选 |
| GET | `/entries/facets` | 返回当前目录视图可见条目中出现的 Domain、Department 和 Engine Instance 候选引用 |
| GET | `/domains` | 读取当前 Tenant 的 Standard Domain 候选树（含零资源域） |
| GET | `/domains/:id/overview` | [精确域总览][doc9] |
| GET | `/domain_standard_references` | [本域使用的标准][doc9]中的 Catalog 引用 |
| POST | `/entries/resolve-sources` | 按[稳定来源身份](Catalog来源同步与影响分析.md#511-联邦影响分析与来源身份解析)批量解析可见条目 |
| POST | `/entries/batch_governance` | 对显式选择的 CatalogEntry 原子批量分配主业务域或责任部门 |
| GET | `/reference-candidates` | 按名称分页查询当前可建立语义或责任关联的 owner 候选 |
| GET | `/entries/:id/sharing_recipient_candidates` | 当前业务负责人按[本条目资格][doc4]选择同 Tenant 的有效账号或项目组最小显示摘要 |
| GET | `/entries/:id/sharing_boundary` | [批准前只读核验当前共享边界][doc5] |
| POST | `/entries/:id/sharing_decisions` | 按显式动作保存[不可变业务决定][doc5] |
| GET | `/entries/:id/sharing_decisions` | 分页读[可见共享历史][doc2] |
| GET | `/entries/:id/sharing_decisions/:decision_id` | 在[上述复核资格][doc2]内读取原决定，不重新确认 |
| GET | `/entries/:id/sharing_decisions/:decision_id/fulfillments` | 动态只读查询[原办理及签发历史][doc2]，不表达当前访问 Allow |
| GET | `/entries/:id/sharing_decision_candidates` | 有源办理资格的当前 User 读取[仍有效的决定摘要][doc4]，精确解析其接收方名称 |
| POST | `/entries/:id/sharing_fulfillments` | 以持久决定[登记绑定并请求受理][doc10] |
| GET | `/entries/:id/sharing_fulfillments` | [本人原办理分页][doc6] |
| GET | `/entries/:id/sharing_fulfillments/:request_id` | [本人原办理详情][doc6] |
| GET | `/entries/:id` | 读取聚合详情、来源、语义和责任 |
| GET | `/entries/:id/data-dictionary` | [当前物理字段与冻结标准修订](Catalog来源同步与影响分析.md#查询与修订解释) |
| GET | `/entries/:id/data-dictionary/export` | [同步下载字典 JSON 快照](Catalog来源同步与影响分析.md#同步导出与不可变快照) |
| PUT | `/entries/:id` | [完整编目聚合写入或撤销编目][doc3]，仅 discovered\|curated |
| PUT | `/entries/:id/governance` | [治理状态及继任维护][doc3] |
| PUT | `/entries/:id/responsibilities` | [弃用条目的责任移交][doc3] |
| GET/POST | `/standard-mappings` | 分页读取或创建[字段/组件标准映射候选][doc1]；创建必须携带确定数据元修订和来源证据 |
| GET | `/standard-mappings/revision-options` | Catalog 使用运行身份动态返回所选数据元[可用的已发布修订](Catalog业务语义与责任.md#standardmapping-展示与精确读取)，供候选映射下拉选择；不复制 Standard 修订事实 |
| GET/PUT/DELETE | `/standard-mappings/:id` | 读取、完整更新或删除仍为 `proposed` 的映射，写操作使用[映射自身 `version`][doc1] |
| POST | `/standard-mappings/:id/approve` | [原子批准候选及撤回旧映射][doc1] |
| POST | `/standard-mappings/:id/reject` | [驳回候选][doc1]并记录审核意见 |
| POST | `/standard-mappings/:id/withdraw` | [撤回当前 approved 映射][doc1]并记录原因 |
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
| POST | `/runtime/sharing-fulfillments/:request_id/basis` | [System 按原请求核验办理依据][doc10] |
| POST | `/runtime/references/resolve` | Asset 按 CatalogEntry UUID 精确批量校验可组合与可发布状态 |

不存在用户手工创建或删除 DataItem CatalogEntry 的 API。创建只来自变化源，删除以来源 `missing`、治理 `deprecated` 或条目 `merged` 表达。

[编目与治理][doc3]均需正整数 version，成功返回完整资源。继任字段只由治理子资源接收规范 UUID 或 null。版本冲突为 `409 catalog_entry_version_conflict`，不自动重试。继任不合规为 `409 catalog_recommended_successor_invalid`。

### 批量分配路由

`POST /entries/batch_governance` 要 catalog.inventory.read 与 catalog.entry.update，每次只分配主域或责任部门。[缺口入口与口径][doc7]。

1. 请求显式列出 1–200 个互异的 `{id, version}`、一个 `operation=assign_primary_domain|assign_accountable_department` 和 owner 稳定 `reference_id`。不接受筛选条件、查询全选或手填裸 ID。
2. 锁外由 Owner 精确核目标，事务内按 UUID 排序锁全部条目。不存在、跨 Tenant、非 active、版本冲突或目标不可引用即整批回滚。批量主域遇 Model business_entity／logical_model 或 Standard 五类对象，返回 `409 catalog_batch_governance_unsupported_entry`。
3. 每条升版本、按共同 batch_id 写独立审计及搜索任务，原序返回 {id,version}。其他关系和状态保留，不建治理任务。只按逐条版本并发控制，冲突保留选择及输入，刷新后显式确认。

### 目录列表与分面路由

`GET /entries` 返回 `{data,total,page,page_size,total_pages}`。view 省略取 governance，inventory 额外要求 `catalog.inventory.read`，缺权限返回 403。排序用白名单。Swagger 逐项声明 search、entry_type、source_status、governance_status、visibility、primary_domain_id、accountable_department_id、source_engine_id、coverage_dimension 和 coverage_state 等参数。缺口参数互斥与 400 条件见[治理覆盖率动态聚合][doc7]。

#### 动态名称解析与失败边界

分面及候选的机器名称读取沿[Owner 共用规则][doc8]，各自先核当前功能权限，不复制候选或索引。失败不影响已存关联、普通列表及 Ready。

| 失败位置 | 响应 |
| --- | --- |
| `/entries/facets` 名称解析 | 仅该分面 unavailable，其余仍返回 |
| `/reference-candidates` 候选读取 | 当前请求返回 `503 catalog_reference_validation_unavailable` |

两者均不以裸 ID 补名，候选失败也不开放手填 ID。

#### 分面与导航

`GET /entries/facets` 沿列表的 Tenant、视图、可见性及盘点资格。主域计整个视图，责任部门再限 primary_domain_id，类型再限 accountable_department_id，引擎再限 entry_type。只对当前可见条目实际引用的 ID 计数与批量取名。[名称与失败](#动态名称解析与失败边界)。

Standard 精确解析的 domain_path 仅用于本次层级显示。无条目父域不补为分面，子域保留路径。域候选、导航和编辑共用 BusinessDomainSelect，每层缩进 16px，搜索或父缺失显示全路径，选框显示名称。

前端以可键盘操作的名称与数量选项呈现 Domain、Department 和 Entry Type 导航；Domain 或 Department 数量过多时在各自区域内部滚动，不把全量 DataItem 改造成节点树。Engine Instance 继续使用可搜索选择器。所有稳定 ID 只用于提交和恢复 URL；裸 ID 输入框与列表中的裸 Engine ID 列都不是正式交互路径。

“待归类／待分配部门”的虚拟入口、进入与退出筛选统一见[治理缺口入口](addp企业资源目录实现规范.md#治理缺口入口)；缺口参数及拒绝条件沿[治理覆盖率动态聚合][doc7]执行。

### 编目候选路由

编目候选统一走 `GET /reference-candidates`，要求 `catalog.entry.update`。必填 `reference_type=domain|glossary|element|department|user`，可按 search 搜索，page／page_size 分页，每页最多 50。仅列本 Tenant 可新建关联的对象；标准分页中返回字符串 id、name、可选 code 和当前 status。业务域另带根至当前域的名称数组 domain_path。

Catalog 调 Standard `GET /api/v1/standard/references/candidates` 或 System `GET /api/v1/system/runtime/catalog-references/candidates`，按[共用身份及失败规则](#动态名称解析与失败边界)。名称或编码搜索，域可按路径、父先于子分页且保留完整 domain_path。

推荐继任和治理任务筛选使用 Catalog 自有 `/entries` 的权限感知名称搜索。编辑既有关联可展示 observed_snapshot，注明“最近确认”；fingerprint、Meta Item ID 仅作技术溯源。

### 专业来源与动态展示

#### 来源快照与引擎显示

[来源快照](addp企业资源目录实现规范.md#22-sourcebinding)只作观察。[Owner 读取][doc8]取当前事实。Meta 显示原名、类型及 full_name，企业名称不代替物理名。稳定 ID 只作溯源，指纹缩略并可悬停读全。

System 动态返回引擎名称、类型、生命周期及 current／missing／unavailable。详情的 source_engine 用 Meta engine_id，source_resolution.engine_references 用专业摘要的 engine_id／runtime_engine_id 并原键返回。失败仅影响本次名称，不回写或裸 ID 补名。

#### 专业读取与页面入口

完整专业事实按[当前 User 读取][doc8]。业务域沿 Standard 层级名称，指标分类／计量单位分别用 standard.metric.read／standard.unit.read，失败标不可用。有对象读取权的摘要仍独立展示，跳转资格另核。

专业源、详情及固定修订链接共用 allowsConsoleRoute，核目标路由、现身份及完整入口权限，变更即刷新。跳转前再核，未登记关闭入口。

### 共享确认与接收方显示

接收方名称、编码、失败及当前账号标识统一见[接收方名称解析](Catalog业务语义与责任.md#接收方名称解析)。

各入口仍独立判权。[确认创建][doc5] · [候选][doc4] · [共享历史][doc2] · [本人办理历史][doc6]。

### 责任治理队列路由

Console／Catalog 责任队列用 `GET /governance/tasks`，支持默认 open 的 status、entry_id、page、page_size，返任务、现条目名和版本。名称搜索按盘点资格切视图，仅提交所选 entry_id。任务跳条目编目页。[队列读写资格](Catalog业务语义与责任.md#责任治理队列)。

### 个人目录与集合路由

个人目录和 marks 的主体、权限及可见性沿[个人目录规则](Catalog业务语义与责任.md#33-个人目录视图收藏与关注)。`GET /me/entries` 必须显式提交 `relation=responsible|favorite|following`，只接受 `page` 和 `page_size`，使用标准目录分页结构；marks 目标条目不可见时统一返回 `404`。

集合准入沿[成员与权限规则][doc11]。更新提交 version、name、description 及完整 entry_ids；创建提交当前有效成员所在的 project_group_id 和同样业务字段。删除仅提交 version，冲突返回 409。

`GET /me/project-groups` 按[有效成员资格][doc11]取本人组，Catalog 调 System `POST /api/v1/system/runtime/catalog-references/resolve`。返成员角色、名称、编码、状态、can_read／can_update，名称不入凭据、库或索引。失联为 `503 catalog_reference_validation_unavailable`，集合及 Ready 独立，不用 ID 补名。

### 6.1 Asset 精确引用解析

`POST /runtime/references/resolve` 只接受 1 到 200 个规范 CatalogEntry UUID，不接受 Tenant ID，并必须同时校验 `addp-asset` Service Client 与 `catalog.reference.read` Permission。响应按请求顺序返回：

- `found`：该 UUID 属于当前 Tenant；跨 Tenant 与不存在统一返回 `false`；
- `selectable`：条目为 `active`、治理状态非 `deprecated`，且当前来源为 `active`；
- `publishable`：在 `selectable` 基础上，治理状态必须为 `curated` 或 `certified`；
- 条目状态、治理状态、来源状态、展示名和当前聚合版本。

创建或编辑 Asset 组件核全部 selectable；单条或批量发布在同一请求重新核全部 publishable。历史快照不替代实时校验；失联只阻断相应写操作，独立于 Asset Ready。

[doc1]: Catalog业务语义与责任.md#standardmapping-候选与审核
[doc2]: Catalog业务语义与责任.md#共享历史与签发结果
[doc3]: addp企业资源目录实现规范.md#41-治理状态转换
[doc4]: Catalog业务语义与责任.md#接收方选择与办理候选
[doc5]: Catalog业务语义与责任.md#业务确认与不可变决定
[doc6]: Catalog业务语义与责任.md#本人办理历史
[doc7]: Catalog来源同步与影响分析.md#512-治理覆盖率动态聚合
[doc8]: Catalog来源同步与影响分析.md#53-其他-owner-读取契约
[doc9]: addp企业资源目录实现规范.md#44-业务域总览与资源浏览
[doc10]: Catalog业务语义与责任.md#准备绑定与可信依据
[doc11]: Catalog业务语义与责任.md#34-project-group-目录集合
