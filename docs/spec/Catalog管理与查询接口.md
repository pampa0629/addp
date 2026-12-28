# Catalog 管理与查询接口

[返回企业资源目录实现规范](addp企业资源目录实现规范.md#六catalog-api-契约)

## 六、Catalog API 契约

公开接口统一前缀 `/api/v1/catalog`。所有错误走 Catalog i18n，Swagger 使用中英文注解并声明 `x-addp-auth-mode` 和精确 Permission。接口只操作当前 Tenant 可见事实，名称解析失败不得用裸 ID 或旧缓存补齐。

| 方法 | 路径 | 作用 |
| --- | --- | --- |
| GET | `/entries`、`/entries/facets` | 权限感知分页、分面和可见引用 |
| GET | `/domains`、`/domains/:id/overview`、`/domain_standard_references` | Domain 树、总览和标准引用 |
| POST | `/entries/resolve-sources` | 按稳定来源身份批量解析 |
| POST | `/entries/batch_governance` | 显式选择条目后原子分配主域/责任部门 |
| GET | `/reference-candidates` | 语义/责任关联候选 |
| GET/POST | `/entries/:id/sharing_*` | 接收方、边界、决定、历史和办理 |
| GET/PUT | `/entries/:id`、`/governance`、`/responsibilities` | 编目聚合、治理和责任移交 |
| GET/POST/PUT/DELETE | `/standard-mappings*` | 标准映射候选、修订、批准、驳回和撤回 |
| POST | `/entries/:id/rebind-source` | 显式重绑来源 |
| GET | `/entries/:id/history`、`/governance/tasks`、`/governance/coverage` | 审计和治理队列/覆盖率 |
| GET/PUT | `/me/entries`、`/me/entries/:id/marks` | 个人目录、收藏和关注 |
| GET/POST/PUT/DELETE | `/me/project-groups`、`/collections*` | Project Group 集合 |
| POST | `/runtime/sharing-fulfillments/{request_id}/basis` | System 按原请求核验办理依据 |
| POST | `/runtime/references/resolve` | Asset 精确校验可组合/可发布状态 |

不存在用户创建或删除 DataItem CatalogEntry 的 API。条目只由来源变化产生，删除以 `missing`、`deprecated` 或 `merged` 表达。写入必须携带正整数 `version`，冲突返回 `409 catalog_entry_version_conflict`，不自动重试。继任不合规返回 `409 catalog_recommended_successor_invalid`。

### 批量分配路由

`POST /entries/batch_governance` 需要 `catalog.inventory.read` 与 `catalog.entry.update`。请求显式列出 1–200 个互异 `{id,version}`、单一 operation 和稳定 owner `reference_id`，不接受筛选全选或裸 ID。事务按 UUID 排序锁全部条目，跨 Tenant、非 active、版本冲突、目标不可引用和不支持的 Model/Standard 类型均使整批回滚。每条升版本并写独立审计，冲突保留输入，刷新后必须显式确认。[缺口入口与口径](Catalog来源同步与影响分析.md#512-治理覆盖率动态聚合)

### 目录列表与分面路由

`GET /entries` 返回 `{data,total,page,page_size,total_pages}`，`inventory` 视图需 `catalog.inventory.read`。排序和筛选参数使用白名单。分面沿当前 Tenant、视图、可见性和盘点资格计算，主域、责任部门、类型和引擎逐层收窄。空父域不补分面，子域保留完整路径；稳定 ID 只用于提交和 URL 恢复，正式交互使用名称选择器。

#### 动态名称解析与失败边界

名称解析沿[Owner 共用读取规则](Catalog来源同步与影响分析.md#53-其他-owner-读取契约)并按当前功能权限执行。

| 位置 | 失败语义 |
| --- | --- |
| `/entries/facets` | 仅该分面标记 unavailable，其余列表正常返回 |
| `/reference-candidates` | 返回 `503 catalog_reference_validation_unavailable` |

候选失败不开放手填 ID，也不影响已保存关联和模块 Ready。

#### 分面与导航

Domain、Department、Entry Type 使用可键盘操作的名称/数量选项，过多选项在各自区域滚动。`domain_path` 只用于本次层级显示，数量只统计当前可见条目实际引用的稳定 ID。待归类/待分配部门入口及进入退出规则见[治理缺口入口](addp企业资源目录实现规范.md#治理缺口入口)。

### 编目候选路由

`GET /reference-candidates` 需 `catalog.entry.update`，`reference_type` 为 `domain|glossary|element|department|user`，分页最多 50。只返回本 Tenant 可新建关联的对象，业务域附完整 `domain_path`。Standard/System 候选读取沿 Owner 规则，候选名称失败不回写或补裸 ID。推荐继任和治理筛选使用 Catalog 自有权限感知搜索，历史关联可展示 `observed_snapshot`，fingerprint/Meta ID 只作溯源。

### 专业来源与动态展示

#### 来源快照与引擎显示

来源快照只作观察，当前事实由 Owner 读取。Meta 负责原名、类型和 `full_name`，企业名称不能替代物理名。System 动态返回引擎名称、类型和生命周期，失败只影响当次显示，不回写或以裸 ID 补名。

#### 专业读取与页面入口

专业事实按当前 User 读取。业务域沿 Standard 层级展示，指标分类和单位分别校验对应 Permission。详情、固定修订和专业入口共用 `allowsConsoleRoute`，跳转前重新核身份和权限，未登记入口关闭。

### 共享确认与接收方显示

接收方名称、编码、失败和当前账号标识沿[接收方名称解析](Catalog业务语义与责任.md#接收方名称解析)。确认、候选、共享历史和本人办理历史分别判权，不能用一个列表结果代替其他入口。

### 责任治理队列路由

`GET /governance/tasks` 默认返回 open 任务，支持 status、entry_id、page、page_size，显示任务、当前条目名和版本。名称搜索按盘点资格切视图，提交只带所选 entry_id，跳转到条目编目页。

### 个人目录与集合路由

`GET /me/entries` 必须显式 `relation=responsible|favorite|following`，使用标准分页。marks 目标不可见统一 404。Project Group 和集合沿[成员与权限规则](Catalog业务语义与责任.md#34-project-group-目录集合)，创建/更新/删除均核当前成员关系和集合 `version`，更新提交完整条目集合，冲突返回 409。

### 6.1 Asset 精确引用解析

`POST /runtime/references/resolve` 接受 1–200 个规范 CatalogEntry UUID，不接受 Tenant ID，并核 `addp-asset` Service Client 与 `catalog.reference.read`。返回按请求顺序给出：

- `found`：UUID 属于当前 Tenant，跨 Tenant 和不存在统一 `false`；
- `selectable`：条目 active、治理非 deprecated、来源 active；
- `publishable`：在 selectable 基础上治理为 curated 或 certified；
- 当前条目状态、治理状态、来源状态、展示名和聚合版本。

Asset 创建/编辑重核全部 selectable，发布重核全部 publishable。历史快照不替代实时校验，失联只阻断写操作，不改变 Asset Ready。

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
