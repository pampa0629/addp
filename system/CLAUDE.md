# System 模块说明

<a id="claudemd"></a>

| 任务 | 入口 |
| --- | --- |
| 排查身份和数据访问 | [租户隔离](#多租户架构) · [采集准入](#system-准入与采集) · [源规则与受理](#源规则与受理) · [引擎授权与委派](#引擎授权与委派) |
| 改接口、页面或迁移 | [项目结构](#项目结构) · [开发注意事项](#开发注意事项) · [数据库文档](#数据库文档) · [API 端点](#api-端点) · [前端公开路由](#前端公开路由) |
| 处理运行与观测 | [资源身份](#资源观测的身份投影) · [模块日志](#模块实例运行日志) · [审计](#日志中间件) · [运行与验证](#常用命令) |

## 项目概述

System 负责以下平台能力。
- 统一 IAM（全局 User、Tenant Membership、组织、角色、权限和平台三员分立）
- 日志管理（审计日志存储和查询、统计分析、导出）
- 引擎管理（通用引擎连接、扩展运行时注册与能力展示，含 Schema/表枚举）
- API 消费方（外部数据面 API 调用方登记、服务授权与 API 消费凭据管理）
- 资源回收管理（跨模块评估和执行资源回收）
- 模块注册与发现（供 Gateway 动态路由）
- [主机台账](../docs/spec/observability/主机与采集发现.md#41-主机与服务绑定)　`/platform/host_nodes` 创建、分页读取和版本更新限 Platform User 与 `platform.host_node.*`（默认平台系统管理员）。按真实 Client 核 `ADDP_HOST_NODE_ID`，首次绑定后不可改挂，拒绝或撤销不影响登记与租约。台账不含 SSH 或采集。
- [引擎部署](../docs/spec/observability/主机与采集发现.md#44-平台引擎部署登记)　`/platform/engine_deployments` 按独立平台权限登记 Infra／Business PostgreSQL、Redis、MinIO 来源及单主机承载，UUID 独立于租户 Engine。版本 CAS、数据库时间区间和审计同事务，不探测或授予数据权。前端支持发现、批量确认与最近来源。scope 从来源项目派生，计数分页前过滤，Monitor 据此分组。
- [自动发现](../docs/spec/observability/主机与采集发现.md#45-部署侧自动发现来源)　PG v2 专业端点、当前容器 ID 与启动时刻仅在已纳管且主机关联有效的私有投影提供，禁入浏览器 DTO、确认摘要或部署声明。后台身份不代用户核权。T2 用 `make test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS="--package repository --test engine-deployments"`，权限迁移用同入口 `--package migration`，门禁自动发现。

- TaskProvider 模块角色声明与动态发现（供 Orchestrator 查询调用）
- 数据存储在 PostgreSQL 数据库（system schema）

技术栈：
- **后端**: Go + Gin + GORM + PostgreSQL
- **前端**: Vue 3 + Vite + Pinia + Vue Router
- **部署**: Docker + Docker Compose

## System 准入与采集

Graph 保护投影 Runtime（000218）：只向既有 `tenant.graph_runtime` 发布 `security.protection_projection.read/update`，向 `platform.graph_runtime` 发布 `platform.tenant.read` 以发现待同步租户；不新增用户授权或 Role Assignment，不调整源数据访问授权。绑定变更沿现有 IAM 触发器推进服务主体授权版本。验证使用 `make test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS="--package migration --test graph-protection-runtime"`，完整迁移门禁与既有 System CI 自动发现。

PG basic 按[集中采集规范](../docs/spec/addp授权上下文规范.md#meta-集中采集权限与范围已确认)分开核人员五项操作和 Runtime `system.meta_collection.execute` 的冻结计划，不签 Grant。259 退役逐任务资格与角色绑定，保留通用审计与数据授权。[人员／机器入口、专项与固定版本](docs/IAM数据模型与迁移规范.md#meta-pg-basic-集中扫描)区分功能验证和负载。旧审批仅作[历史证据](../docs/spec/testing/evidence/数据保护与执行血缘历史证据.md#meta-采集资格验收导读)。

注册人管理范围、元数据可见性与内容读取独立。引擎注册只保存引擎事实，不自动建立扫描管理委派；后续 Meta 计划的 create／update／execute／cancel 仍逐项核对功能权限和有效引擎管理范围。PG basic 的证据不覆盖 deep、跨服务 T4。现行准入与撤销见[接入阶段与 Catalog 独立性](../docs/spec/addp授权上下文规范.md#552-接入阶段与-catalog-独立性)。

[数据授权办理员](authorization/builtin_roles.yaml) `tenant.source_data_authorizer` 含直接创建 Grant、Catalog 人工办理及必要候选读取。两入口分别核功能权限与当前引擎管理资格，Catalog 另核业务依据。角色不授予业务批准、机器执行或内容读取权，源 Deny [已退役](docs/IAM数据模型与迁移规范.md#源读取规则与退役迁移)。

> IAM 概念与平台契约以 `docs/concepts/addp账号与权限体系图.md`、`docs/spec/addp授权上下文规范.md`、`docs/spec/addp权限与角色发布规范.md` 和 `docs/spec/addp OAuth授权规范.md` 为准；System 数据与协议实现以 `system/docs/IAM数据模型与迁移规范.md` 和 `system/docs/OAuth与Fosite实现说明.md` 为准。当前实现已切换为 Principal、Tenant Membership、Role/Permission、Token Family 和 `addp.auth_context/v1`，不得恢复旧账号分级或平行认证路径。

Standard 平台计量目录：000212 将既有 `standard.unit.*` Permission 扩展至 Platform Scope，并只给 `platform.system_administrator` 增加平台目录读写权限；现有 Tenant 角色保留原权限。角色权限触发器推进授权版本，迁移撤销平台系统管理员的旧 Token Family。目录与译名仍归 Standard，System 不保存单位副本；精确回归入口为 `make test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS="--package migration --test standard-platform-units"`。

> Enterprise Catalog（企业资源目录）由独立 Catalog 模块拥有。System 只提供 Tenant、Department、Project Group、User、成员关系、AuthContext、模块注册和 `addp-catalog` 服务身份，不保存 CatalogEntry、业务语义关联、责任关系或企业目录搜索投影。

### 源规则与受理

System 引擎访问控制唯一维护源规则，Catalog 办理与直接办理共用[规则写入路径](../docs/spec/authorization/直接授权与业务交接.md)。IAM 不复制 Catalog 责任或接管业务 ACL。各 Owner 复核实际来源，Engine 级 read/write/ddl 不证明表级授权。PG 普通表、FTP IFC／3DS 精确组成等按[分入口验收范围](../docs/spec/addp授权上下文规范.md#九实施范围与验证)认定。

**核权诊断**　按[授权上下文规范](../docs/spec/addp授权上下文规范.md)保留现有权限、事务、响应及失败语义。`POST /engine-access/metadata-checks/` 下的诊断写入 `http.request.completed` 的 `diagnostics`，按请求 ID、路由与时间关联。只记非负整数次数和纳秒，不记关键词、路径、身份、引擎 ID、凭据、规则正文或逐项目标与裁决，不入响应。回归核采集器脱敏后类型。

| 入口／日志字段 | 计量范围 |
|---|---|
| [manager-search](../docs/spec/authorization/集合检索鉴权与续查.md#候选鉴权与续查) · `manager_search` | 计候选、已证整目录、引擎查询和规则项。计时含路由守卫、绑定、`pre_meta_auth_ns`、目录绑定、规则准备与观察、校验和写出。引擎查询分布于绑定和准备，`rule_recheck_auth_ns` 在观察内。仅固定检索请求安装同步局部观察器，无额外调用、重试或全局状态 |
| manager-object-preview · `manager_object_preview` | 读前、交付前分别核验。另计 `engine_action_ns`、`metadata_binding_ns` 及 `rule_observation_ns` |
| meta-lineage · `meta_lineage`、精确路径 · `meta_query` | 沿身份分段核权。规则观察包含最终复核和规则查询，`rule_sql_ns` 计往返与扫描，`rule_query_count` 计实际尝试 |
| 引擎导航 · `manager_navigation` | `initial_snapshot_ns`、`final_snapshot_ns` 各含事务、身份和 Grant 查询，无已证授权不取第二次快照。规则 SQL 按实际查询汇总，`node_resolve_ns` 和 `node_resolve_count` 单列，项绑定与事实按批累计 |

- 预览、血缘、路径和导航沿 `route_auth`、`pre_meta_auth`、`final_auth` 记录入口、Meta 前后核验。`iam_ns` 细分 `transaction_begin`、`session_snapshot`、`role_permissions` 等。后两段 `wall_ns` 含外层只读事务 `outer_transaction_begin_ns` 和 IAM。未达阶段省略，投影失败无 `iam_ns`。无有效裁决项仍核凭据，规则查询为零。
- 目录或事实绑定含 `meta_facts_ns`（System 去重、复核、归集及客户端）。仅成功调用累计 `meta_client_call_count` 和 `meta_client_http_ns`。检索的 `meta_client_total_ns` 从入参通过起，含 `meta_client_prepare_ns`、HTTP 至响应头、`meta_client_read_ns`、`meta_client_json_ns`、`meta_client_decode_ns`、`meta_client_validate_ns` 六段及关闭、控制流余量。
- 总量与子段不累加。HTTP 含取令牌、Trace 与传输，不能扣 Meta 路由时间推算纯网络。`request_audit_ns` 为业务后同步审计。关联 Token 签发时分清回传、调度及 SQL，墙钟不能推算数据库 CPU。

PG [任务产出初始授权](#引擎授权与委派)准备仅在只读快照核 Transfer 实际 ReadSet、源／目标版本、Meta 完整边界、当前 IAM、源规则和目标批准／办理／Grant 历史，不签发或冻结期限。未知来源、解除限制或空历史均不能证明首次新建，无跨库原对象保留要求。`make test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS="--package engineaccess --test production-sources"` 复用默认发现，各用例独立预算，不延长资格。

[剖析结果读取](#认证)与[后台采样](../manager/docs/数据剖析规范.md#当前授权切换边界)分开。`iam.ManagerProfileAuthorizationService` 与 `engineaccess.VerifyExecutionSourceRead` 同事务核验，范围和值校验归 `common/execution`。000192 为 Execution Authorization 增不可变 `source_read_scope`，机器消费权仅补给内置 Manager Runtime。

- `POST /auth/execution-authorizations/manager-profiles` 仅收 execution UUID／有效期。普通 API User 须具两项 Manager 权限，精确绑定 pending、单引擎只读 `data-profile-config/v6`、全配置摘要与完整 ReadSet。
- `POST /execution-authorizations/:id/manager-profile-accesses` 核 `addp-manager` Tenant Service、running claim、真实租约、发起人权限与全部源规则，审计后再查到期。仅返回不可缓存的观察时刻，无连接或访问租约。不自动重试、跟随重定向或借 engine-accesses、Notebook、服务定义绕过。

> 正式受理归属：Catalog 管业务批准及当前责任核验，System 保存最小不可变正式受理回执，并沿唯一源 Grant 路径签发。新受理不读取直接授权许可，也不消费旧模式或批准要求版本；回执与同请求关闭、签发沿既有事务边界排序。原 5 分钟办理窗口不因重试刷新，责任变化前已受理的同次、同参办理可按原规则继续。PG 业务签发与读取在旧许可模型的固定 `c8977cecb` T4 中已验证（不代表 2026-10-31 简化后的版本），见验收索引；不推广到其他引擎或消费入口。

> 内部核清读取：`engineaccess.Repository.readFulfillment` 使用独立只读事务，与仲裁共用完整请求绑定匹配，不取仲裁锁；未找到不等于关闭，退出或过期不改写原回执。拒绝在受理写事务中暴露自身未提交结果。该仓储不替代可信跨模块核清接口、当前资格判断或实际 Grant 消费。

> 内部目标管理底线：首次受理在 IAM 身份锁之后、请求／目标锁之前，以共享行锁读取本租户目标引擎及原操作账号 Membership 的有效管理委派，业务核验后再次按数据库墙钟检查。不同目标可并行，提交前的引擎状态变更和委派撤销须等待；失效资格不能产生新回执，但不阻断关闭或历史核清。管理委派不授予内容读取，不代替独立办理 Permission、可信业务决定或 Grant 写入时的当前核验，正式 Runtime 首次受理已消费这些核验，但不写入 Grant。

人类办理范围观察（2026-10-02）：`GET /engines/:id/access_handling_scope` 使用当前 Tenant User 身份、独立 `system.engine_access_fulfillment.create` 与有效引擎管理委派；按身份→引擎／委派共享锁核验当前 IAM、Token 及到期，等待后按数据库墙钟复核。000178 只登记该 Tenant Scope、高风险、不可委托、可租户定制的权限，不默认授予角色，不新增 Assignment 或 Grant。观察可供 Catalog 的人类候选摘要读取，不是可复用凭据，不授予确认或内容访问，不依赖 Catalog 在线，也不是首次受理接口。

> 内部操作来源底线：完整请求不可变绑定 User Principal、Tenant Membership 和授权版本；首次受理按身份 → 请求 → 目标顺序，在 IAM 共享行锁下核验当前身份、成员关系、租户及成员到期时间，业务核验后再查数据库墙钟。共享锁与审计外键引用兼容，不阻塞不同目标的独立读取核验；现有管理委派写入仍保留原写锁。关闭与只读历史核清不要求原操作人仍有效，不由历史结果恢复新办理资格。身份引用本身并非可信来源证明；正式受理另通过 `addp-system` 反查 Catalog 已提交待核清事实，并独立核验办理 Permission、管理委派及当前确认人 IAM；签发仅消费已提交受理回执，不接受浏览器自报批准。

> 普通只读共享有效期：每次显式选择 `at_time`（未来绝对到期时间）或 `until_revoked`（无到期日期，直至撤销）；遗漏模式或矛盾参数拒绝，模式与日期均绑定不可变请求。自动办理窗口仍为原受理时间起 5 分钟；限时共享另受授权到期时间截断，长期有效不延长办理窗口。000172 在排他锁与同一事务内将历史有限期回执无损标为 `at_time`、补齐绑定并恢复不可变触发器，不创建 Grant 或改变历史时间。临时接入、管理委派和敏感操作规则不变。

`GET /api/v1/system/engines/:id/data-items/:fingerprint/authorization-facts` 只读。前后核 User 的 `system.engine_access_grant.read`、管理资格和引擎。事务外用 `addp-system` Tenant Service 取 [Meta 授权事实](../docs/spec/扫描深度与授权事实.md#授权资源描述契约)，单查一个指纹，元数据可见性每批最多 64 项，逐项绑定身份和边界，依赖失败整批拒绝。000205 只给 `tenant.system_runtime` 增 `meta.authorization_facts.read`。缺 `SYSTEM_SERVICE_CLIENT_SECRET` 或依赖故障返回 503，不影响 Ready。

000207 仅清已批准丢弃的旧源授权测试事实，保留 IAM、角色、委派与审计。签发核预期摘要和真实边界，历史恢复不重批或续期。PG schema 普通表 single 的证据不能外推 MySQL 单表、MongoDB 单集合或其他消费方。

`POST /runtime/engine-access-fulfillments/:request_id/accept` 仅限 `addp-catalog` Tenant Service 和对应 `.execute`。锁外由 `addp-system` OAuth 反查 Catalog 待核清依据（000180 最小读取权），锁内按 IAM 顺序核原办理人、确认人、接收方、权限、委派和业务依据，结果与审计原子提交。缺上述密钥阻断新受理，历史恢复和关闭仍可用。移除配置停 Client、撤 Token Family，不借用凭据。回执不授读权，PG 真实签发与读取另验 `pg-source-authorization`。

`system.engine_access_grants` 是唯一不可变 Grant 存储。`approval_mode` 记 `catalog/independent/task_production` 来源，不可按项切换。Catalog 从 accepted 回执核原窗口。直接签发由当前 User 经 `POST /api/v1/system/engines/:id/access_grants` 核创建权、引擎管理资格、有效接收方与完整 Meta 边界，审计同事务。原编号同参只恢复历史，不续期或复活，新编号不得重复发放有效关系。查阅和撤销见[引擎管理](#引擎管理需认证)。

直接授权按 Grant 创建权与当前引擎管理范围核验，保留 Catalog 业务批准。PG 支持混选精确 DataItem 与持续节点，递归逐节点指定，有重叠须提示。展开不隐式勾选，选择节点不枚举叶子。其他引擎沿原快照选择。精确身份与事实接口只用于选定目标和复核，不恢复逐项许可。

调整运行时角色权限时，除前向迁移专用回归外，还必须验证全新数据库启动的精确权限闭包和真实 OAuth AuthContext；不得仅以新迁移专用用例代替 bootstrap 断言。标准入口为 `make test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS="--package migration"` 与 `--package api --test oauth-client-credentials`；现有自然 System IAM CI 同时覆盖，无新门禁入口。

内部业务确认资格（2026-10-02）：首次受理还须从 owner 业务决定获取原确认人的身份引用，与办理人及接收账号共同去重升序共享锁定。确认人的历史授权版本只作审计，实时核验原 Tenant Membership、当前身份及 `catalog.entry.read`／`catalog.sharing_decision.create` 的有效 Tenant Scope 授权；原办理人仍严格匹配请求版本。权限和成员自然到期在业务核验后按数据库墙钟复核。历史核清及未受理关闭不重新要求确认资格；内部入参不构成可信 owner 证明；正式 Runtime 受理在数据库锁外通过独立 `addp-system` Tenant Service OAuth 反查 Catalog 原责任依据，事务内核验独立办理 Permission。后续签发接口只消费本域已经受理的精确请求，不提供新的独立批准入口。

2026-11-03 跨引擎精确 DataItem 元数据授权复用同一源 Grant 表和当前 User 裁决。迁移 000267 增加互斥的 `metadata_target` JSONB，只允许独立 `metadata_read`；Common 内容绑定、执行授权与 `read` 签发拒绝该表示。Meta 完整持久父链及已声明引擎目录模型共同证明目标；不读取源内容，不扩大 Catalog 业务办理或非 PG 节点范围。新增授权页面沿共享身份树与事实观察，元数据专用目标禁止选择内容读取；列表、当前规则与撤销共用同一来源链。

元数据可见性批次在一次请求内仅复用同一引擎已登记目录模型的技术读取，每个 typed target 仍独立证明并进入当前源规则观察；不跨请求保留模型、绑定或许可，下一请求重读当前引擎事实。

### 引擎授权与委派

2026-10-08：000198 将现有委派管理员模板完善为“引擎授权管理员”，显式组合初始化、Grant 创建／读取／撤销和候选读取权限。当前租户有效的 `system.engine_access_delegation.create` 表达管理员管理范围，管理员无需委托自己；具体功能仍逐项核验，不能仅凭角色名称放行。角色扩展不创建委托或读取 Grant；已分配账号的授权版本推进、旧会话撤销，需重新登录。000199 仅保存不可变初始化意图，不改变历史授权事实。

引擎列表的“授权”操作与“详情”并列，无存储能力时禁用授权。独立授权窗口按功能权限提供“数据授权”和“委托授权”分区，详情不再混入授权操作。数据授权保留新增／当前／全部记录分区；新增使用共享 DataItem 搜索和资源树，支持多选及节点批量选择，默认仅当前节点直接子项，显式递归才包括更深层的当前数据项；选中后逐项查询 Meta 边界。schema/node 只展开本次已有普通表，最多 200 项，不包括未来表或视图；任一选中项身份或边界未知、读取失败，批次不能静默跳过它提交。引擎管理委托和内容 Grant 各自独立，不互相授予。

引擎授权窗口的 `tab=delegations`（委托授权）提供管理委派分页查询、创建和撤销，分别要求 `system.engine_access_delegation.read/create/revoke`；进入引擎详情或授权窗口仍需 `system.engine.read`。接收账号复用 `TenantMemberSelect` 和有权读取的有效 Tenant Membership 候选，不手填 ID；创建要求显式未来到期时间及原因，不自动分配角色或数据读取权。管理委派变更会撤销接收账号的旧会话；撤销管理委派不撤销既有源数据 Grant。无权限的 Tab 规范化为基础信息，草稿不写入 URL 或浏览器存储。

委托授权使用互斥的“新增委托／已有委托”视图，有读取权限时默认展示已有记录及其有效、到期、撤销状态，不与新增表单混排；只在进入新增视图时查询账号候选。切换视图不写委托，取消清空草稿，创建成功后回到第一页已有记录；无读取权限的创建者保留在新增视图，不因创建成功获得查询权。失败保留输入，不自动重试；提交或撤销期间锁定视图切换。

引擎授权委派管理员内置角色只包含委派读取／创建／撤销、`system.engine.read` 与 `iam.tenant_membership.read`，仅允许 Tenant Scope 的 User；通过正常 IAM 角色分配显式授予，不回填已有账号、不改写其他管理员角色。角色本身不授予数据访问，也不自动生成委派。

Develop 精确 GeoPackage 保存用途同时核发起人的既有 `develop.data_write.execute`；签发、准入及发布前复核，并将其期限纳入原业务截止，原单次目标批准不替代功能权限。Meta basic 身份／逻辑组成足以办理源与成果授权，deep 的内部完整性结果不参与 Grant 判定。验证沿 System Go T1、`make test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS="--package iam --test develop-file-authorization"`；真实跨模块另行确认。

**[任务产出初始授权](../docs/spec/authorization/上传与任务产出初始授权.md#558-任务产出数据与初始使用权)**　沿源 Grant 表读取、撤销，来源 `task_production`。

- 迁移 000225 将不可委派、不可自定义的 `system.engine_access_initial_grant.execute` 仅授予 `tenant.transfer_runtime`。已注册 Owner 的 Tenant Service 用 `GET/POST /runtime/initial_production_grants/:producer_owner/:execution_id/:result_id`，无请求体，不自报身份或目标。当前登记 Transfer 原生、Develop 私有文件回执适配器。
- System 以自身 client 复核 Transfer v5 已提交产出（冻结实际源与目标引擎版本，不要求父任务成功）、完整实际 ReadSet、Meta 新项识别及当前 DataItem 边界。锁内复核当前人类来源、执行权限、源 Grant、期限及目标全部授权历史。成功与唯一 Grant、审计原子提交，拒绝仅存不可变终态，临时依赖故障安全返回 503 不落终态。人和机器分别留痕，不虚构人工审批。
- 迁移 000286 按租户、Owner、原执行和独立成果唯一约束终态与 Grant。历史 Transfer 单成果按执行 UUID 映射，保留签发与拒绝。回查不依赖 Meta 或原人资格，重放不续期、不恢复已撤权。
- Transfer 续办、Meta 限定基础补扫已有 T1／PostgreSQL T2。[验收证据索引](../docs/spec/testing/验收证据索引.md)中 PG 普通表新建 Hosted T4 覆盖唯一签发、Manager 读取及源与成果分别撤权，未证实 Develop 文件、其他引擎、multi／whole 或新版跨模块链路。通用成果键与 v5 回执核 `make test-module MODULE=common GO_ONLY=1`、`make test-module MODULE=system GO_ONLY=1`、`make test-transfer-postgres`、`make test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS="--package migration --test production-results"` 和 `--package engineaccess --test production-sources`。

000288 的 Develop 最小回执读取权只授予 System／Meta Runtime；000289 让 Develop Runtime 进入唯一初始签发入口，NFS 文件完整组成沿同一 `task_production` Grant、读取和撤销链。实际来源版本与 ReadSet 同次冻结，签发逐项比对；后台核清历史不依赖 Meta 在线，不重算、重发发布或换号。规范与真实验收边界见[统一授权规范](../docs/spec/addp授权上下文规范.md#558-任务产出数据与初始使用权)。

[任务授权主体](../docs/spec/tasks/任务定义与授权.md#transfer-定时任务授权)只经 `POST /auth/task-authorization-subjects` 签发。事务重核 User、Membership、Tenant、授权版本、`system.execution_authorization.create` 和对应执行权。000216 仅放开`orchestrator/orchestration → addp-orchestrator` 和 `transfer/sync → addp-transfer`，向 `tenant.transfer_runtime` 增授不可委派的 `system.task_authorization.execute`，不授普通用户或建 Assignment。resolve 拒绝记安全审计。主体无 Token 和数据读权，Transfer 自管摘要及领取，不跨读私表。回归沿模块门禁与 `AgainstPostgres`。

[本人角色自查](../docs/spec/addp授权上下文规范.md#本人当前角色自查)与[异步执行核验](../docs/spec/addp授权上下文规范.md#执行发起人的当前角色核验)共用有效 Assignment 查询，含纯业务角色，不扩 AuthContext。`GET /api/v1/system/auth/subject-roles` 只接当前第一方 Tenant User Bearer，身份锁后与读后复核身份、版本及数据库时间。Common 核对主体、租户、成员与版本，禁缓存、重定向、隐藏重试或退回 Service。后者仍绑 execution／attempt／lease。IAM PostgreSQL `execution-subject-roles` 另验到期、登出和非本人拒绝。

### 安装与隔离验收夹具

MySQL 的 System 安装入口同时准备租户邀请的待处理邮箱唯一约束、终态不可变和历史保留约束。邀请到期与逐条审计由 System 在同一事务内完成，部署账号和运行账号沿用平台约定。用户自行绑定 TOTP 时，PG 和 MySQL 均保存加密登记、校验原会话，并在一次性消费登记后将会话替换为相同租户的 AAL2 会话。

MySQL 的 System 安装入口准备通用执行授权及引擎访问明细，并核验独立版本 `system_execution_authorization`。System 在同一事务内写入授权、引擎明细并封存、追加签发审计。执行进程消费时重新检查原主体、当前权限、有效期和撤销状态。编排子任务的签发和消费均用数据库语句时间核对当前租约，MySQL 比较保留微秒精度。绑定 Manager 源读取、Develop 文件、Notebook、专业清理或 Ontology 内部任务的专用授权仍需各自的 MySQL 守卫。实库门禁沿用 `make test-common-mysql-data-protection COMMON_MYSQL_TEST_ARGS='--local-disposable --test platform-system-install'`。

平台节点指标 Hosted T4 的 `cmd/online-test-fixture --suite platform-node-metrics` 使用正式三员 Bootstrap，独立准备临时系统/安全管理员登录及 TOTP 凭据，不直接签发平台 User Token。两个不同的非默认 Tenant User 仅授予 `monitor.execution.read`，用于验证平台入口越权拒绝。凭据只写入 owner-only 临时文件，身份随当次 Hosted Infra 销毁；真实登录/MFA、节点/目标管理与独立 Prometheus 发现身份由同名 T4 suite 验证，身份数据库回归纳入既有 Online fixture PostgreSQL 门禁。

Hosted Security T4 的一次性 IAM 夹具复用 `backend/cmd/online-test-fixture` 正式 IAM Service 路径；验收 User、引擎登记 User 与治理初始化 User 分别授权。Security 分类、等级和检测绑定的创建权限仅授予准备用户，不进入四出口验收身份；凭据由 Hosted 生命周期在业务验收前移除，完整身份随当次 Infra 销毁。

2026-11-08：用户确认仅 `security-mysql-owner-protection` 复用 `cmd/online-test-fixture` 已有的4小时Access／RefreshFamily长场景配置，以覆盖40分钟业务预算与清理。原30分钟准备令牌在Run42438722028清理时token_expired，六Grant撤销未闭环；产品默认、其他suite、权限及90秒资格到期不变，不新增刷新路线。新增回归沿 `make test-security-online-runner` 的 `TestSecurityFixture` 选择自动覆盖；实际新版清理仍待Hosted。完整失败与修复证据统一见 [Security记录](../security/CLAUDE.md#v44-业务报告与清理令牌到期2026-11-08)。

`cmd/online-test-fixture` 支持 Redis 的 `redis-consumer-flow` Hosted T4 身份准备：非默认 Tenant 的普通用户仅授予 `system.engine_catalog.read`、Meta 目录/扫描和 Manager 阅读权限，输出浏览器登录凭据到 owner-only Secret 文件；独立 Engine provisioner 经正式 API 登记后由生命周期移除其凭据，不把基础设施管理权限加入消费用户。

ES Hosted T4 的 System-owned `cmd/online-test-fixture --suite elasticsearch-consumer-flow` 仅建立非默认 Tenant、最小权限消费 User 和独立 Engine Provisioner。消费 User 读取 System 目录而不读取 Engine 控制面；身份和登录凭据仅写入 owner-only 临时目录。引擎由正式 API 登记，所有身份随 Hosted 平台库销毁。

## 多租户架构

### 统一身份与上下文

- User 是全局自然人身份，Local Account 和 External Identity 是登录凭据或身份绑定；
- 一个 User 可拥有多个 Tenant Membership，但一个 Tenant Context 只绑定一个 Membership；
- Platform Context 与 Tenant Context 互斥，平台角色不自动获得租户业务数据权限；
- 正规模式将平台最高管理职责拆分为系统管理员、安全管理员和审计管理员；三员 Role Assignment 两两互斥，职责与日常写权限分离；管理员治理按目标岗位矩阵申请／复核，审计员只有限复核系统／安全管理员请求，不获得普通账号写权限；
- 所有管理和业务操作使用 AuthContext 中的 Role Assignment 与 Permission，不根据账号名或身份类别放行。解析耗时、内部诊断字段与安全边界见 [AuthContext 解析诊断](docs/IAM数据模型与迁移规范.md#authcontext-解析诊断)，Hosted 观察与性能测量方法见该节的场景导航。
- 平台安全管理员创建普通 User 和凭据；平台系统管理员创建/初始化 Tenant 时必须指定该 User 为首位 `tenant.administrator`。Tenant、首个 Membership、首个 Assignment 和审计同事务，平台三员不得成为首位 Tenant Administrator。

### 数据隔离

**租户级隔离**: 所有功能和数据按租户隔离，包括：
- 存储引擎连接配置
- 审计日志记录
- 数据管理（Manager模块）
- 元数据信息（Meta模块）
- 数据传输任务（Transfer模块）

**隔离实现**:
- Tenant Context 的 Tenant 和 Membership 由 AuthContext 提供，客户端不得自报；
- 引擎、日志等业务事实关联 Tenant ID；
- API 先执行 Context 与 Permission Guard，再由 owner 查询和资源策略完成最终隔离。

## 平台模块运行日志

System 管[单实例正文](#模块实例运行日志)与来源诊断，权限独立。日志链路页只看健康、策略与活动事件数，带来源跳到 Monitor `/platform-alerts` 处理告警、确认、抑制和通知，不推断租户执行。

| 迁移 | System 负责的边界 |
|---|---|
| 000204 | Common SDK 实际启动后才随注册发布不可变私有 `process_metrics`。普通 DTO 仅 `process_metrics_declared`。`platform.module.read` 下列表最多精确筛 100 个 `ids`。后台可投影有效未绑进程，主机失效只移除关系。Monitor 另核用户实例读取权 |
| 000209 | 仅向已有平台系统管理员发布 `monitor.platform_alert.read/update` 和 `monitor.platform_alert_notification.read/update`，限非委托 Platform User，停用旧日志通知键，不改租户授权 |
| 000211 | 同一管理员范围发布 `monitor.platform_resource_rule.read/create/update/delete`。变更角色推进授权版本并撤销旧刷新族。创建／修改仍由当前用户核主机 |

投递列表对照当前目标名称、版本与告警状态，保留原事件类别、主体、类型、时间。最终失败须兼有通知读写权，按[手动重投](../docs/spec/addp模块服务运行日志规范.md#74-手动重投)核原订阅和版本。成功仅代表重新入队，冲突保留错误并提示刷新。累计、本轮与人工重投分列，领取次数不代表实发次数。

## 模块实例运行日志

“模块管理 → 服务实例”对已登记 UP／DOWN 实例开放日志抽屉。`platform.module_log.read` 默认只给平台系统管理员，租户、Runtime、仅有模块读取权者均不可读。

- `GET /api/v1/system/platform/modules/{module_name}/instances/{instance_id}/logs` 按[授权与筛选](../docs/spec/addp模块服务运行日志规范.md#51-api-与授权)校验 `from/to/level/keyword/limit/cursor`，走受控 Loki 代理，拒收文件路径、LogQL 和远端地址。遵守[批量限额](../docs/spec/addp模块服务运行日志规范.md#32-默认限额)与[游标完整性](../docs/spec/addp模块服务运行日志规范.md#52-游标与边界完整性)，同时间戳饱和返回 422。末页不证明完整，迟到日志刷新补查。
- [历史浏览](../docs/spec/addp模块服务运行日志规范.md#53-页面状态与交互)暂停跟随，翻页失败保留当前批，改筛选清旧值。`common/cmd/runtime-log` 在开发和容器启动时生成进程身份，重启换新身份，旧 DOWN 在集中保留期内仍可查。Alloy／Loki／MinIO 负责正文，不写 IAM 审计。

验证 `make test-module MODULE=system`（显式注入允许的 IAM 测试 DSN）、`make test-system-runtime-log`。见[模块服务运行日志规范](../docs/spec/addp模块服务运行日志规范.md)和[Infra 指南](../scripts/infra/README.md)。

### 未登记实例的运行日志

System 独占 `module_log_sources`，按[可信来源目录](../docs/spec/addp模块服务运行日志规范.md#四可信来源目录)接收绑定节点 `addp-log-observer` 的有界上报（`system.module_log_source.create`）。Monitor 健康列表不代存。`GET /platform/module-log-sources` 排除已关联登记，目录与正文均核 `platform.module_log.read`。按登记或保留来源核可信节点并绑定游标。未登记不判 DOWN 或启动失败，采集时间不作业务启动时间。重复扫描不续期。IAM CI 沿 `scripts/test/system-iam-postgres-gate.sh --package repository` 验证。

## 资源观测的身份投影

平台实例列表 `GET /platform/module-instances` 可按 `process_metrics_declared` 查询正式进程采集声明是否存在。只接受单个规范 `true` 或 `false`，省略不限制；空值、重复及其他值返回 400。与模块、角色、有效在线状态、ID 等条件取交集，在计数与分页之前执行；声明存在不表示采集成功。仍使用原 Platform User 与 `platform.module.read`，不向普通 DTO 暴露来源端点，不更改登记、租约或后台发现。现有 System PostgreSQL repository 门禁覆盖筛选、计数、分页及离线交集。

- `GET /api/v1/system/runtime/observability-identities` 只允许固定 `addp-monitor` 的非委托 Platform Service Access Token 与 `system.observability_identity.read`，不允许 User、Gateway、日志观测器或 Tenant Context。该 Permission 只授予 `platform.monitor_runtime`。
- 同一私有响应的 `service_groups` 子域只增加标准部署入口声明的模块／Backend或Worker角色／用途、预期副本数、运行意图、变更时间和正式租约计数；不返回实例Metadata、端点、凭据或租户内容。System 使用既有受管发现目录只读核验 `service-expectations.json`，前后重读拒绝来源变化；缺失、非法、用途不明及超量仅使该子域不可判定，不把零在线解释为告警或恢复。协议、预算和状态见《addp平台运行观测规范》4.8；不增加身份、权限或普通用户DTO。
- 只读可重复读事务返回启用节点的 UUID/版本与有效节点绑定、启用模块、UP 且未过期的 Backend/Worker/Scheduler/Ingress 实例身份和租约时间；另含启用且有效主机绑定的平台引擎部署 UUID/版本、Infra/Business 作用域、PostgreSQL／Redis／MinIO引擎类型及 Docker 引擎／项目／服务来源键，不含名称、地址、端口、业务 URL、Metadata、Engine Connection、租户引擎或凭据。不持久化新副本，不续租，不参与业务 Ready。
- 节点上限 1,000、带节点声明的当前候选实例上限 10,000、启用引擎部署候选上限 1,000、响应上限 4 MiB、总超时 5 秒。超限/控制面失败返回 503，超时 504；无成功空快照兜底或截断。真实空数组为 200，所有投影响应禁止缓存。Common 的唯一服务 Client 校验完整性、时间、重复身份、节点引用与响应体预算。

部署容器证明沿相同受管文件目录只读消费，不调用 Docker。迁移 000240 只扩展进程声明的严格 JSONB CHECK，允许选中的真实 cgroup 内核身份；不变更不可变触发器、既有数据或 IAM。当前实例的不可变声明附带真实 cgroup 内核身份；仅与标准单应用容器的完整层级证明、module／role、启动边界及有效租约精确匹配时，向既有 Monitor 后台投影增加私有 ContainerProof。重复证明、共享边界、缺失／过期／不可读证明均不关联，不推断承载主机、不进入浏览器实例 DTO，也不新增权限。证明字段与时限见平台运行观测规范 6.1；System T1／既有进程登记 PostgreSQL 门禁覆盖。

平台指标发现身份（2026-10-05）：迁移 000191 发布独立 `addp-prometheus` Platform Service Principal，唯一权限 `monitor.metrics_discovery.read`，没有 Tenant Runtime 绑定。`PROMETHEUS_SERVICE_CLIENT_SECRET` 可选且不可与业务/日志观测凭据复用；指标选择关闭或凭据非法时只禁用该 Client，授权版本和旧 Token Family 随凭据关闭撤销，不阻断业务必需客户端。节点监测目标 CRUD 权限仅默认授予平台系统管理员，身份事实仍由 System 当前节点接口与观测投影各自裁决。精确 IAM/OAuth 回归通过既有 `test-system-iam-postgres` 选择，完整 CI 自动发现新增测试，设计见平台运行监控文档第 3.3、4.3 节；生产采集与 Prometheus 接线另行验收。

按[登记](../docs/spec/observability/主机与采集发现.md#44-平台引擎部署登记)及[发现](../docs/spec/observability/主机与采集发现.md#45-部署侧自动发现来源)核单容器。000261／000262 仅扩类型及清单约束，保留权限、角色与声明历史。v2 私有 `postgresql_metrics`、`redis_metrics`、`minio_metrics` 统一核当前容器 ID、启动时刻及来源键，仅投影给原 Monitor 身份。浏览器不见端点，来源失效不改已确认部署。

`engine_type=postgresql|redis|minio` 在计数分页前精确过滤。Monitor 依 System 当前用户裁决类型选固定目录，不跨类型。MinIO 已接 HTTP SD、17 项专业查询与分组页，沿用管理列表跳转。本地专项、真实来源页面和正式身份全链路分别验收。

## 平台本体机器发布核验

- `POST /api/v1/system/runtime/platform-definition-publication-checks` 复用 IAM 认证、Service 凭据、Platform、固定 `addp-ontology` Client 和 `ontology.platform_definition.publish` 守卫；Permission 由 Ontology Manifest 拥有，迁移 `000201` 仅扩展 `platform.ontology_runtime`，不扩张管理员或 Tenant Role。
- 请求只包含 `capability`、正数 BIGINT 字符串 `revision` 和小写 SHA-256 `digest`，正文最大 2 KiB；拒绝 query、未知字段、重复键、大小写别名、Tenant/主体/定义载荷。成功只返回同一绑定及当前机器主体/授权版本，禁止缓存，不签发票据或执行凭据，不记录定义副本，不表示发布或激活成功。
- 生产发布器仍需在各阶段重新核验并完成 Ontology 的内容、并发与激活检查；本切片未装配自动发布器。Common SDK 与 Ontology Authorizer 的 T1 由既有 Go 门禁发现，真实前向迁移与角色范围回归由 `system-iam-postgres-gate.sh --package migration` 自动发现，不新增 CI 路径。

## 常用命令

前端单测、浏览器 E2E 与生产构建用 `make test-system-frontend`。仅改前端沿用热更新。后端换载遵循[重启授权与生命周期](../AGENTS.md#环境数据与操作授权)，获准后 System 用 `./scripts/dev/restart.sh -system`，共享 Common 需换载时用 `./scripts/dev/restart.sh -all`。

System 前端 HMR 复用实际 HTTP 监听端口。浏览器测试经共享启动器分配当轮独立回环端口和结果目录，地址统一由 `browserTestOrigin('system')` 获取；设置 `ADDP_E2E=1` 并使用共享 `withFrontendTestIsolation` 关闭 HMR，将依赖缓存与 PID 记录隔离到当轮临时运行目录，退出时清理。不得占用开发端口、复用开发服务或覆盖开发缓存。

实例登记地址的展示直接复用 `common-frontend/basic/src/utils/moduleRuntimeEndpoint.mjs` 的唯一 `getRegisteredEndpoint`；旧私有解析器已移除，与 Monitor 服务监控保持同一契约。共享端点单测归 `make test-common-frontend`，System 只验证组合与自身运行时长口径，既有 System/Console 前端门禁覆盖引用及页面，不新增 API 或依赖。

部署清单统一由 Console 中 `/system/host-admission` 接入，独立模块先进入 Console 后接受文件；仅 Platform User、非委托、既有主机读取/创建权限。v2 清单可省略采集，选择已有主机必须当前读取并核对启用、类型与允许服务，不能覆盖原配置；新建结果冻结并 replace 保存稳定 `node_id`，部署参数只供实际宿主上的新进程使用。需采集时沿共享一次性内存导航草稿到 Monitor，来源不进 URL 或浏览器存储；System 不保存 Monitor 配置。旧 Monitor 导入编排删除；共享、System、Monitor、Console 和 Infra 生命周期及原 Hosted 专项同批验证，实际新流程 T4 未通过前保留缺口。

## 项目结构

### 后端架构（Go）

[启动入口](backend/cmd/server/main.go)装配服务。[路由与 Handler](backend/internal/api/router.go)负责 HTTP 参数和响应，[Service](backend/internal/service/) 处理业务与事务，[Repository](backend/internal/repository/) 访问数据，[Models](backend/internal/models/) 定义映射。身份与上下文从 [IAM](backend/internal/iam/) 追踪，源数据授权查 [engineaccess](backend/internal/engineaccess/)，启动顺序查[迁移实现](backend/internal/migration/)。

### 前端架构（Vue 3）

从[路由](frontend/src/router/index.js)定位[页面](frontend/src/views/)和[请求封装](frontend/src/api/)。IAM 应用接入由 [IAMCategoryPage](frontend/src/views/IAMCategoryPage.vue) 组合 API 消费方和 OAuth。页面复用[组件](frontend/src/components/)和[组合函数](frontend/src/composables/)，Pinia 状态在 [store](frontend/src/store/)。

## 数据库文档

### 架构说明

表关系、数据流与设计取舍查[数据库架构](docs/数据库架构.md)。字段、索引、约束、接口、授权与加密细节查[单表文档](#单表文档)。平台归档见[审计归档专题导航](#审计归档专题导航)。

### 数据库表概览

| 表名 | Schema | 说明 |
|------|--------|------|
| principals / users / local_accounts | system | 授权主体、自然人资料与本地登录凭据 |
| tenants | system | 租户表，多租户隔离 |
| audit_logs | system | 审计日志表 |
| engines | system | 引擎配置表，含加密连接信息 |
| api_consumers | system | Tenant 数据面 API 消费方 |
| api_consumer_service_grants | system | 消费方可访问的精确服务引用 |
| api_consumer_credentials | system | API 消费凭据（仅保存 SHA256 hash） |
| oauth_authorization_requests | system | 浏览器授权前的短期已校验请求、取消凭据 Hash 和一次性状态 |
| iam_recovery_attempts | system | 离线管理员凭据恢复尝试，仅保存一次性 Secret Hash 与终态事实 |
| administrator_credential_recoveries | system | 特权请求的线上一次性凭据登记，保存 Proof Hash、短期加密 TOTP、失败次数和消费事实 |
| refresh_token_families | system | 浏览器和 OAuth Refresh Token Family |
| refresh_tokens | system | 轮换 Refresh Token Hash |
| access_tokens | system | 短期 User Access Token Hash |
| delegated_access_tokens | system | Agent Tool 短期受委托访问令牌 Hash 与审计绑定 |
| notebook_session_authorizations | system | Notebook Session 绑定的用户派生短期只读 Engine Catalog 授权事实 |
| resource_access_tickets | system | Owner Path 浏览器资源票据 Hash |
| iam_security_policy | system | System IAM 平台安全策略及已应用版本 |
| module_definitions | system | 持久模块身份、路由、管理员启用状态和配置入口声明 |
| module_runtime_instances | system | Backend、Worker、Scheduler 进程实例及短期租约 |
| module_definitions.task_provider | system | 模块 TaskProvider 能力声明，供 Orchestrator 与 Monitor 动态解析 |

### 单表文档

详细的表结构和 API 说明文档:

- [users表](docs/tables/users表.md) - 用户表,认证和权限管理
- [tenants表](docs/tables/tenants表.md) - 租户表,多租户隔离
- [audit_logs表](docs/tables/audit_logs表.md) - 审计日志表,操作审计和追溯
- [engines表](docs/tables/engines表.md) - 引擎配置表,引擎连接管理
- [resource_access_tickets表](docs/tables/resource_access_tickets表.md) - 浏览器原生资源访问票据
- [delegated_access_tokens表](docs/tables/delegated_access_tokens表.md) - Agent Tool 短期受委托访问令牌
- [notebook_session_authorizations表](docs/tables/notebook_session_authorizations表.md) - Notebook Session 会话授权事实
- [iam_security_policy表](docs/tables/iam_security_policy表.md) - IAM 平台安全策略与重启生效版本

**重要**:修改表结构或 API 时,必须同步更新对应的单表文档。

### 审计归档专题导航

事务审计与对象归档分别验收，完整契约统一见[平台审计归档部署契约](docs/tables/audit_logs表.md#八平台审计归档部署契约)。

- **权限与受控操作**：[在线查询授权](docs/tables/audit_logs表.md#六查询授权)、[三员权限与保留](docs/tables/audit_logs表.md#81-权限与保留)、[构建及私有配置](docs/tables/audit_logs表.md#86-构建与受控操作入口)。归档原始凭据不发放给 Tenant；正文至少保护 365 天，根与封段检查点自存储创建起至少保护 20 个 UTC 日历年，期限与 COMPLIANCE 要求按专题核验。
- **协议与故障边界**：[基线、提交与故障](docs/tables/audit_logs表.md#82-基线提交与故障)、[v2 流式核验与只读 plan](docs/tables/audit_logs表.md#84-分段流式核验与只读到期计划已确认)。plan 不授权删除，实际清理、双人批准和回执尚未实现。
- **验证与独立接收端**：[验收与实际边界](docs/tables/audit_logs表.md#83-验收与实际边界)、[B 的限定协议](docs/tables/audit_logs表.md#85-独立日志接收端-b-的限定协议非首期部署要求)。B 不是平台桶部署前提，也不随开发环境启动。隔离 T2 通过不证明真实 Infra 已部署、生产 WORM、最高管理员物理防篡改或全量访问日志；历史失败与后继通过分别保留。

## 核心功能实现

### 认证流程

`POST /api/v1/system/login` 校验凭据后按[认证主路径](../docs/spec/addp登录认证的统一要求.md#一认证事实与唯一主路径)建立 Family。[浏览器凭据](../docs/spec/addp登录认证的统一要求.md#二浏览器令牌存储)分流，普通 API 用 AuthSession 内存中的 opaque Bearer，原生资源用 Owner Path Ticket Cookie，Refresh 和 Ticket 均为 HttpOnly。`/auth/context` 回查用户和租户，Owner 另核资源权限。`POST /api/v1/system/refresh` 轮换，退出或重用 Refresh Token 撤销整族。

### 数据库设计

**身份与成员关系表**:
- `system.principals` 保存主体类型、状态和授权版本；
- `system.users` 保存自然人资料，不保存登录凭据和 Tenant 归属；
- `system.local_accounts` 保存本地用户名与不可逆密码 Hash；
- `system.tenant_memberships` 保存主体进入 Tenant 的有效关系；
- `system.roles`、`system.role_permissions`、`system.role_assignments` 保存 RBAC 事实。

**system.tenants 表**:
- 租户信息
- 字段: `id`, `code`, `name`, `description`, `status`, `created_at`, `updated_at`

**system.audit_logs 表**:
- IAM、OAuth 和通用操作审计的唯一追加式事实表
- 当前字段使用 `principal_id`, `principal_type`, `context_type`, `tenant_id`, `event_name`, `result`, `risk_level`, `details`, `created_at` 等
- 身份、授权、Token 撤销和 OAuth 状态转换必须与权威事实同事务写入；普通运行时路径不得 UPDATE / DELETE / TRUNCATE

**system.engines 表**:
- 存储各类引擎连接信息 (数据库、对象存储等)
- 字段: `id`, `name`, `engine_type`, `connection_info`, `tenant_id`, `created_by`, `lifecycle_state` 及删除工作流状态
- `version` 只表示 Engine Instance 聚合根的管理员编辑基线；后台连接观测更新 `connection_status`、`last_check_at`、`check_message`，插件成功返回原生产品版本时同次更新只读 `server_version` 与独立 `server_version_checked_at`；失败或未提供版本时保留最后一次成功事实。这些观测不得递增 `version` 或修改 `updated_at`
- `connection_info` 为 JSONB 类型，灵活存储不同类型的连接配置
- 连接敏感字段的声明、存储与返回规则见[引擎连接安全](docs/tables/engines表.md#71-敏感字段加密)。

**system.api_consumers / system.api_consumer_service_grants / system.api_consumer_credentials**:
- API Consumer 只表达外部系统对已发布数据面 API 的机器调用，不生成 Principal 或 AuthContext；
- Service Grant 使用 `(service_type, service_id)` 精确引用 owner 服务，支持 `query` 和 `map`，由 Service 按单个服务核验管理范围后维护；
- Credential 以 `addp_api_` 开头，System 只保存 SHA256 hash，明文仅在创建时返回一次；
- Gateway 只在正式数据面入口识别该凭据，`/api/v1/*` 控制面必须显式拒绝；Service owner 再按 Tenant 与精确服务引用完成最终授权。

**system.module_definitions / system.module_runtime_instances 表**:
- `module_definitions` 按稳定 `module_name` 保存持久定义和管理员 `enabled` 状态，进程离线不删除定义
- Catalog 可由 Platform User 通过 `POST /api/v1/system/platform/modules` 显式登记部署意图（`module_name=catalog`、必填布尔 `enabled`），复用 `platform.module.update`。首次创建不带版本，已有定义返回 409，修改仍使用原带版本 PUT；不创建 Runtime 实例、租约或伪造可用状态。未登记不能等同未启用，注册和重注册不覆盖管理员意图。数据项直接授权默认值的接入及实施状态见《授权上下文规范》5.5.5。
- `module_definitions.version` 是聚合根乐观并发版本；心跳不得递增它，幂等重复注册保持版本不变，只有 owner 模块级声明实际变化时才原子递增且不得覆盖管理员 `enabled`
- System Backend 自身注册生命周期使用进程信号 Context，退出前完成实例注销、等待心跳与清理任务结束；开发停止顺序为其他模块和 Runtime 先退出、System 最后退出，正常注销记录 `graceful`，未完成注销的强制终止或失联实例仍按租约超时判断。
- `module_runtime_instances` 按 `(module_definition_id, instance_id)` 保存进程角色、端点、运行环境主机名 `runtime_hostname`、部署注入的宿主节点名 `host_node_name`、宿主节点 IP 集合 `host_node_ips`、元数据、心跳和租约
- 成功且未跨过租约边界的普通心跳只更新 `last_heartbeat`、`lease_expires_at` 和状态，作为运行统计事实，不逐条生成 `http.request.completed` 安全审计。过期或离线实例恢复、心跳失败、鉴权失败、注册／重注册／注销仍保留审计，历史记录不清理。恢复判断与续租更新在同一数据库锁内完成。
- 心跳只续租实例；只有 `enabled + backend + up + lease valid` 的实例可供 Gateway 路由
- `configuration_management` 只保存版本化配置管理入口声明（owner、scope、前端路由和读写 Permission），不保存模块配置键、配置值或 Secret

**TaskProvider 模块角色**:
- Provider 声明保存在 `system.module_definitions.task_provider`，不建立独立注册实体或独立启用状态
- Provider ID 复用模块定义 ID，重复相同声明保持模块版本不变；声明变化递增模块定义版本
- 有效端点池只在读取时从当前 Backend 租约解析，不写入模块定义；模块离线时声明保留但 `available=false`，System 不固定选择单个 Backend

### 日志中间件

`LoggerMiddleware` 在请求处理后尝试写入操作审计；它不覆盖全部 HTTP 访问，也不保存模块服务正文日志。

- **记录范围**：排除路径含 `/internal/` 的请求；其余非 GET 请求纳入审计，普通 GET 跳过，仅匹配模块实例正文接口的 GET 额外记录读取事件。OAuth 安全路径已标记审计落库时不重复写入，不以通用请求审计替代领域事件。
- **字段与脱敏**：通用事件为 `http.request.completed`，记录方法、路径、HTTP 结果、Request ID、客户端 IP、User-Agent 及可解析的主体／Context／Tenant 元数据，普通事件的 `details` 仅含 `duration_ms`。OAuth 事件另按专用白名单构造，不保存整段请求体或原始 query；允许字段与敏感材料禁存规则统一见[审计表契约](docs/tables/audit_logs表.md#四脱敏白名单)。
- **运行日志读取**：特定正文 GET 写入 `platform.module_log.read`，关联实例及 HTTP 结果，`details` 只额外包含 `module_name` 和解析成功的 UTC `from/to`；不保存关键字或日志正文。接口匹配、正文权限与分页规则见[运行日志 API 与授权](../docs/spec/addp模块服务运行日志规范.md#51-api-与授权)，审计查询权限不能替代正文读取权限。
- **失败与验收**：Writer 未配置时不写入；写入失败仅记录应用日志，不回滚已结束请求。领域安全事件的同事务要求见[写入与事务](docs/tables/audit_logs表.md#三写入与事务)。HTTP 成功或源码核对不证明审计已落库；实际记录范围、OAuth 去重、敏感字段缺失、读取授权与写入失败须分别验证。

### 安全机制

**登录限流**: 15 分钟内最多 5 次尝试（基于 Redis 的 Rate Limit 中间件）

**CORS 白名单**: 仅允许 `cfg.AllowedOrigins` 中的 origin，拒绝其他跨域请求

## 开发注意事项

1. **添加新的 API 端点**:
   - 分层职责、DTO 与共享能力遵循[API 实施规范](../docs/spec/api/文档与实施.md#后端实现分层与共享能力)，具体步骤见[新接口开发](../docs/spec/api/文档与实施.md#新接口开发)。
   - System API 组在[路由入口](backend/internal/api/router.go)声明，前缀为 `/api/v1/system`；契约同步、生成与覆盖检查统一遵循[Swagger 强制同步要求](../docs/spec/addp-Swagger集成指南.md#强制同步要求)。

2. **数据库迁移**:
   - 按[System 迁移 Runner](docs/IAM数据模型与迁移规范.md#十system-统一迁移-runner)先执行 IAM 和依赖的基础表（含 `system.engines`）版本化 SQL，成功后才允许 GORM 初始化其余未迁业务表。失败禁用表存在性或默认数据兜底。
   - 版本超前、checksum、dirty 见[数据库迁移故障排查](../docs/guide/troubleshooting/数据库迁移.md#system-backend-因数据库迁移版本超前而启动超时)，75、113、130、240 号的准入与可改范围见[定向恢复清单](docs/IAM数据模型与迁移规范.md#定向恢复)。实际开发库仅用户本人或当次明确获授权者按[共同操作与验收边界](../docs/guide/troubleshooting/数据库迁移.md#定向恢复的共同操作)操作。只读核查、构建或隔离测试不证明恢复，恢复也不证明升级及业务可用。

3. **前端添加新页面**:
   - 页面、布局、Console iframe 与共享认证遵循[页面接入规范](../docs/spec/addp新模块开发指南.md#添加前端页面)。System 页面位于 `frontend/src/views/`，API 封装位于 `frontend/src/api/`；受保护页面沿用[现有路由与权限守卫](frontend/src/router/index.js)。
   - API 复用[模块 Client](frontend/src/api/client.js)：共享 `baseURL` 为 `/api/v1`，System API 调用参数使用 `/system/...`，最终路径为 `/api/v1/system/...`；拼接规则见[前后端连接说明](../docs/spec/addp新模块开发指南.md#开发中的前端-后端连接)。

4. **端口配置**:
   - 开发首选端口与容器内端口以[端口规范](../docs/spec/addp端口分配.md#端口分配)为准；开发实际端口取标准启动输出及 `.dev-state/ports.env`，不从固定示例推断。
   - 浏览器入口遵循[公开路由规范](../docs/spec/addp前端路由与可恢复状态规范.md#二公开路由事实源)：Console 使用 `/system/...`，模块 iframe 与 standalone 使用同 origin 的 `/module-ui/system/...`；模块开发监听端口用于内部服务，直接访问会跳转到正式入口。
   - 根 Compose 部署仅发布 Nginx 统一入口，System 前后端使用容器网络与固定内部端口；部署端口冲突时失败，不按开发模式自动避让。公开 origin 按[部署配置](../docs/spec/configuration/环境变量参考.md#端口分配)设置 `ADDP_PUBLIC_ORIGIN`；域名、HTTPS 或上级反向代理须使用用户实际访问的 origin。模块单独部署仍按对应部署配置确定入口。

## 安全机制

### 密码安全

- `system.local_accounts.password_hash` 用 bcrypt（自动盐，cost 10），`CheckPassword(plaintext, hash)` 比对。
- `system.engines.connection_info` 按[引擎连接安全](docs/tables/engines表.md#71-敏感字段加密)处理 AES-256-GCM、占位符、加载密钥与分路径返回。`SensitiveFields()` 只从插件 `ConnectionSpec` 的 `sensitive=true` 派生，另验落库与接口。
- `system.api_consumer_credentials` 仅存 SHA256，创建时一次返回明文。只用于已发布数据面。`GET /api/v1/system/runtime/api-consumer-credentials/validate` 限持 `iam.api_consumer_runtime.read` 的 Gateway／Service Platform Service Principal。

### 访问控制

访问控制由 AuthContext 的当前 Context、Token Scope、Role Permission 与 owner 资源策略共同决定。平台三员和 Tenant 内置 Role 的精确 Permission 集合以 `system/authorization/builtin_roles.yaml` 为唯一发布源，API 路由必须使用精确 Permission Guard，不允许角色名判断或隐式继承。

## API 端点

> 所有公开和服务身份 API 均以 `/api/v1/system` 为前缀并使用 Bearer Token。Tenant Runtime 通过 `tenant_id` 换取 Tenant Service Access Token，平台控制面通过 `context_type=platform` 换取 Platform Service Access Token。

### 认证
- `POST /api/v1/system/login` - 用户登录
- `POST /api/v1/system/auth/mfa-verifications` - TOTP 验证
- `POST /api/v1/system/auth/context-selections` - 登录时选择上下文
- `POST /api/v1/system/refresh` - Token 刷新
- `POST /api/v1/system/logout` - 撤销当前 Browser Token Family

**同步源规则观察**　按[读取裁决与查询绑定](../docs/spec/authorization/读取裁决与查询绑定.md#554-逻辑资源目标与执行约束)核当前 Tenant、主体、成员、授权版本、功能和完整来源。普通 User 的私有路径在自有只读 Repeatable Read 事务内用 `ResolveUserAccessToken` 解析凭据，`engineaccess` 同一 SQL 快照查 Grant，结束前以数据库墙钟复核到期。拒绝自报身份、外部 AuthContext、失效主体、停用引擎或缺项，不记录、保存或返回凭据。

- `POST /engine-access/read-observations/current-source` 由 System 自取 Meta 事实。普通 User Bearer 或仅限 `audience=manager`、唯一 `data.preview` Scope 的委托凭据，核 `manager.data_item.read`、Client 或 Tool 边界及 1–200 个目标。委托独立核验，不扩展其他 API。
- PG 普通表由 `addp-manager` 以同租户服务身份和 `system.manager_pg_read_check.execute` 交接原用户凭据与完整事实。`POST /engine-access/read-checks/manager-pg-preview` 允许上述预览委托。`POST /engine-access/read-checks/manager-pg-profile-result` 只收原普通第一方／OAuth API User，历史 ReadSet 缺失由 Manager 拒读，不以当前视图补造。
- 未覆盖返回 403，不公开主体及逐项规则。成功只返回禁止缓存的 `observed_at`，无执行权。调用方仍负责真实 PreparedQuery、完整 ReadSet、Security 和交付复核。

### 授权上下文（需认证）
- `GET /api/v1/system/auth/context` - 验证当前访问令牌，回查用户和租户状态，返回权威 AuthContext

`/auth/context` 是 Go/Python 业务模块消费用户身份的唯一接口。`/users/me` 只返回用户资料，不用于 Token 验证。

### 当前用户（需认证）
- `GET /api/v1/system/users/me` - 获取当前用户信息
- `PUT /api/v1/system/users/me/password` - 修改当前用户密码

### Platform 管理（Platform Context + 精确 Permission）
- `/api/v1/system/platform/tenants` - Tenant 查询、创建、更新、暂停、恢复和关闭；
- `/api/v1/system/platform/users` - 全局 User 查询、创建、更新、暂停和重新激活；
- `/api/v1/system/platform/administrator_changes` - 平台身份变更申请、复核和监督；
- `/api/v1/system/platform/audit/events` - 平台审计查询、汇总、趋势和导出。
- `/api/v1/system/platform/modules` - 模块定义、有界当前运行实例投影和带版本的启用状态管理；不得携带全部实例历史。
- `/api/v1/system/platform/module-instances` - 跨模块运行实例记录的唯一只读分页查询，支持模块名、登记主机、节点、role、当前有效 status、`stop_reason=graceful|lease_expired` 与时间范围组合过滤。`time_basis=registered|offline` 选择登记时间或离线判定时间（默认登记），统一使用 `time_from` / `time_to`，范围下界含、上界不含，按选定时间倒序及 ID 倒序稳定分页；旧的登记时间专属 query 删除。原因筛选与其他条件取交集，不自动修改状态或时间依据；离线时间及原因查询仅展示仍保留离线观测的实例，包括尚未被扫描落库的租约过期实例；恢复后退出结果，不代表完整的历史离线事件或历史可用率。

### Tenant IAM 管理（Tenant Context + 精确 Permission）
- `/api/v1/system/tenant/memberships` - 当前 Tenant Membership 查询、有效期和生命周期；
- `/api/v1/system/tenant/invitations` - 当前 Tenant 邀请查询、创建与撤销；
- `/api/v1/system/tenant/audit/events` - 当前 Tenant 审计查询、汇总、趋势和导出。

### 引擎管理（需认证）
- `POST /api/v1/system/engines` - 创建引擎（自动关联当前用户租户）
- `GET /api/v1/system/engines` - 获取当前 Tenant 的完整过滤后引擎数组；System 管理页面固定读取全部生命周期的可见引擎（包含内置），在前端筛选后分页，不随勾选条件查询后台。
- `GET /api/v1/system/engine-types` - 获取插件声明的可注册引擎类型、连接表单、能力和 Catalog Model
- `GET /api/v1/system/engines/:id` - 获取指定引擎
- `PUT /api/v1/system/engines/:id` - 更新引擎（敏感字段自动重新加密）
- `DELETE /api/v1/system/engines/:id` - 删除引擎
- `POST /api/v1/system/engines/:id/test` - 测试已有引擎连接
- `POST /api/v1/system/engines/test-connection` - 创建前测试连接
- `POST /api/v1/system/engines/:id/catalog/children` - 统一列出实时 Engine Catalog 子节点，支持数据库、对象存储、文件系统和图数据库等多层目录发现；路由中的 `catalog` 已由 Engine 上下文限定
- `POST /api/v1/system/engines/:id/catalog/facts` - 按结构化 EngineCatalogPath 读取单个叶子的实时结构事实；列表省略的字段等详情从这里按需读取
- `POST /api/v1/system/engines/:id/access_grants` - 独立批准普通表的正式只读授予，要求创建权限和管理资格，明确接收主体、期限与原因；已有有效关系拒绝重复签发，不依赖 Catalog。
- `GET /api/v1/system/engines/:id/access_grants` - 按精确目标、接收方和动作聚合当前有效授权，合并存量重复并展示数量；不代表最终读取裁决。
- `GET /api/v1/system/engines/:id/access_grants/history` - 使用同一读取权限查看所有签发、到期与撤销历史，不提供历史单份撤销入口。
- `POST /api/v1/system/engines/:id/access_grants/:request_id/revoke` - 当前 Tenant User 的独立撤销 Permission 与管理资格共同核验，定位并原子收回整条关系的全部有效 Grant；停用引擎仍可撤销，不依赖 Catalog 在线，不收回其他个人／组织关系。原因必填，编号集合、历史及审计同事务追加，同参重试仅恢复原结果，不影响后来重新授予。
- 源 Deny 及解除入口已由 [000266 退役](docs/IAM数据模型与迁移规范.md#源读取规则与退役迁移)。`system.engine_access_deny.create` 和 `system.engine_access_deny.release` 仅在 [Manifest](authorization/permissions.yaml) 留禁用记录。按具体 Grant 来源撤销，另查当前有效覆盖。

`GET /engines` 对 User 和 Service Principal 都返回脱敏列表。`GET /engines/:id` 对 User 返回脱敏连接信息；具有 `system.engine.read` 的 Tenant Service Principal 返回同 Tenant 的解密连接信息，跨 Tenant 返回 403。

**原生实例概况**　按[能力声明规范](../docs/spec/addp引擎能力声明规范.md#原生实例概况)的 `capabilities.instance_overview` 开 Tab。仅打开或主动刷新调用 `GET /engines/:id/overview`。当前租户凭据与 `system.engine.read`，只用已保存连接，源端限 5 秒。不查 Monitor 或内容，不存指标、不自动重试或轮询。失败清旧值，离页、身份或配置变化丢弃迟到响应。权限不足不改在线状态，连接检测与启动刷新不增加统计命令。

响应绑定引擎、配置版本和完成时间。整数字符串精确显示，区分单位、范围、累计／当前／即时速率、缺统计与失权。PG 当前库空间、连接与累计事务，Redis 逻辑库键数和可选服务 INFO，MinIO 账号桶数均不表示 DataItem 授权范围。

**验证**　`make test-module MODULE=system GO_ONLY=1`、System Swagger 生成／覆盖、`make test-common-postgres COMMON_POSTGRES_TEST_ARGS='--test instance-overview'`（核端口与允许库）、`make test-common-redis`（独占临时服务和 ACL，随门禁清理）、`make test-system-frontend SYSTEM_FRONTEND_BROWSER_ARGS='engine-instance-overview.e2e.js engine-configuration-note.e2e.js'`。PG all 和对应 CI 自动发现。MinIO 仅 SDK 与签名 HTTP 夹具，未验真实服务 T2、个人账号或 Hosted T4。Common 本机换载另按全量重启授权执行。

**配置说明**　通用引擎按当前语言重新读取同租户已保存详情（`system.engine.read`），用 `saveBlobDownload` 导出 Markdown。按同类 `ConnectionSpec` 顺序仅列已声明且非敏感的已存标量。注明基本信息、配置版本、版本探测时间和能力来源，声明不证明连通或认证。排除推测默认值、自由对象、原错、扫描配置及授权。无字段描述或扩展 Runtime 不开放。不探测、读业务、增接口、权限、任务或副本。`make test-system-frontend` 的单元、双语与浏览器保存限 T1／T3。

**扩展停用**　含内置，仅用 `system.engine.update` 交观察到的 `version` 和 `lifecycle_state=disabled`。不改登记字段或停进程。冲突或结果不明保留确认框，禁自动重试或补版本，须重读再确认。等旧轮询结束，列表和详情均回读停用才提示成功，管理范围以后端为准。

**列表**　完整可见清单本地筛选，名称去两端空白、忽略大小写作包含匹配。`capabilities.storage/compute/serving` 按存在性可多选，另选通用／扩展、注册／内置、启用／停用／清理中／已删除。维度内并、维度间交，空选无结果。默认仅排除已删除。首读、刷新、轮询与操作成功后均重读全表并保留条件。改筛选回首页，刷新按结果总数修正页码。后台过滤仍供其他调用者。

### Service Runtime（Service Access Token + 精确 Permission）
服务间统一 Bearer。模块名须匹配 `addp-<module>` OAuth Client，Principal、Context、Tenant 仅从 AuthContext 取。下表相对 `/api/v1/system`。

| 服务身份 | 路径与权限范围 |
|---|---|
| Platform | `POST /runtime/modules` 注册自身，`POST /runtime/modules/heartbeat` 更新自身心跳。`GET /runtime/task-providers` 查声明及动态可用性 |
| Gateway Platform | `GET /runtime/modules` 查注册表，`GET /runtime/modules/:module_name` 查详情 |
| Workflow Runtime Platform | `POST /runtime/engines` 注册自身内置 Runtime |
| Gateway 或 Service 模块的 Platform 身份 | `GET /runtime/api-consumer-credentials/validate` 核消费方凭据 Hash |
| Tenant | `GET /runtime/engine-descriptors`、`GET /runtime/engine-descriptors/:id` 只读本租户可见的脱敏描述。`POST /tenant/audit/events` 只追加本租户审计 |

描述不含 `connection_info`。仅工作流、脚本 Runtime 可投影非敏感 `protocol/host/port`。数据引擎连接须经执行授权或已授权详情。

### API 消费方（Tenant User + 精确 Permission）
- `POST /api/v1/system/tenant/api-consumers` - 创建 API 消费方，应用调用权在对应服务详情管理
- `GET /api/v1/system/tenant/api-consumers` - 获取当前 Tenant 的 API 消费方列表
- `GET /api/v1/system/tenant/api-consumers/:id` - 获取 API 消费方详情
- `PUT /api/v1/system/tenant/api-consumers/:id` - 更新名称、说明、服务授权和速率限制
- `DELETE /api/v1/system/tenant/api-consumers/:id` - 删除 API 消费方并使全部凭据失效
- `POST /api/v1/system/tenant/api-consumers/:id/credentials` - 生成 API 消费凭据
- `GET /api/v1/system/tenant/api-consumers/:id/credentials` - 列出凭据元数据
- `DELETE /api/v1/system/tenant/api-consumers/:id/credentials/:credential_id` - 撤销凭据

API 消费方不是 Principal，不能分配 Role。首期只绑定 Service Consumer Catalog 中的 Query Service；Gateway 只在 `/api/query/:serviceName/query` 数据面路由接受 `X-API-Key`，`/api/v1/*` 控制面必须显式拒绝该 Header。Service owner 根据当前 Query Service 的 Tenant、ID、状态和发布状态执行最终授权。

### 资源回收（Tenant User + 精确 Permission）

入口要求 User 凭据与 AuthContext 中的当前 Tenant，权限和任务租户归属由后端校验，不按“管理员”称谓放行。

- `POST /api/v1/system/admin/cleanup/scan` - 创建评估任务，需 `system.cleanup.execute`
- `GET /api/v1/system/admin/cleanup/tasks/:task_id` - 查询本租户任务状态，需 `system.cleanup.read`
- `POST /api/v1/system/admin/cleanup/execute` - 创建执行任务，需 `system.cleanup.execute`
- `GET /api/v1/system/admin/cleanup/history` - 查询本租户临时任务历史，需 `system.cleanup.read`

execute 必须引用本租户已 `completed` 的 scan 并提交 `confirmed=true`；高风险或物理回收另需确认文本 `CONFIRM`，物理回收须显式选择 `external_artifact_policy=delete|abandon`，逻辑回收不接受该策略。参数与确认规则统一见[scan 与 execute](../docs/spec/addp-cleanup体系规范.md#六scan-与-execute)；确认字段不授予权限。

能力范围见[executor 参与范围](../docs/spec/Cleanup请求与授权.md#executor-参与范围)、[结果与状态](../docs/spec/addp-cleanup体系规范.md#八结果模型)及[System 页面与 API](../docs/spec/addp-cleanup体系规范.md#system-页面与任务-api)。[Monitor](../docs/spec/addp-cleanup体系规范.md#1-monitor)独立执行 Owner 读取裁决与安全投影；引擎删除须走[专用工作流](../docs/spec/addp-cleanup体系规范.md#engine-删除工作流)，不能用通用 execute 替代。

Cleanup“协调已关闭、模块未开始”的[安全展示细则](../docs/spec/addp-cleanup体系规范.md#协调关闭与模块未开始的安全展示)已获用户确认，牵头负责实施和验证。System沿原父详情入口核验本请求权限与Tenant，同一User取得子Owner范围后读取公共一致快照；不持事务等待HTTP、不代授子权限、不查Graph私表、不将未响应模块填成timeout／零结果。现有 `GetTaskStatus` 仍会重算并调用状态更新，尚不符合目标纯GET契约，不能因文档存在认定已迁移。新读取顺序、空集合／省略区别及视图失效要求以正式契约为准，本轮需完成实际改造与相关门禁，新的Hosted另行确认。

验证要求与未覆盖项统一见[运行态验收](../docs/spec/addp-cleanup体系规范.md#十三运行态验收)：完整 Cleanup suite 尚未接入，接口存在、任务终态或页面可展示均不代表完整验收通过；未运行、失败或跳过不计为通过。

### 前端公开路由

- 平台主机管理唯一使用 `/host-nodes` 和 `/host-nodes/:node_id`，仅 Platform User、`platform.host_node.read`；创建与更新另需对应权限。检索和分页使用 `search/node_kind/enabled/page/page_size`，类型为 physical/virtual，纳管状态为 true/false，全部时省略；默认第 1 页、每页 20 条省略，共享导航桥同步 Console。类型、状态及名称/地址在服务端计数与分页前组合筛选；筛选变化回第一页，详情返回保留条件，重置保留每页数量。详情新读取版本后完整提交，409 保留草稿，不自动重试；实例节点展示共用 `ModuleInstanceNode`，只对当前有效绑定提供节点详情入口。纳管状态不表示主机电源状态，具体实现与验证见平台运行监控设计第 2、4 节。
- 主机台账列表的计数与页数据来自同一只读可重复读事务，供 Monitor 在现有分页上限内识别完整当前 User 授权集合；不增加权限或后台身份投影。超出完整范围或资源预算时由 Monitor 整份拒绝，不把单页称作平台 TOP5。System repository PostgreSQL 门禁覆盖计数后并发插入不会混入同页。
- 主机管理在当前 User 同时拥有监测目标读取/创建权时，提供“从部署清单接入”导航到 Monitor 原新建页。System 继续唯一创建主机身份；导入、预览和跨 owner 保存由该页面组合既有公开 API，不新增 System 导入接口、存储或后台身份。新建主机仍另需 `platform.host_node.create`，详情见平台运行监控设计 4.2 节。
- IAM 左侧导航按业务大类固定为 `/iam/organization`、`/iam/accounts`、`/iam/roles`、`/iam/application-access`、`/iam/security` 五个页面；具体管理对象使用页内稳定 `tab`，默认 Tab 省略，无权限或无效 Tab 规范化为该分类下的首个可用值。
- `/iam/organization` 承载租户、部门和项目组；`/iam/accounts` 承载用户账号、用户邀请和平台身份变更；`/iam/roles` 承载角色定义和用户账号角色分配；`/iam/application-access` 分别承载 API 消费方、外部 OAuth 应用、租户服务账号和平台运行账号，其中平台运行账号只读、租户服务账号可管理且 Service Principal 角色入口只存在于此；`/iam/security` 承载 IAM 平台安全策略以及当前 Context 审计。当前 User 由右上角“个人中心”进入唯一 `/account` 页面，分类查看基本信息、当前租户下本人组织归属与账号安全，不属于任一 IAM 管理页 Tab；`GET /users/me/organization` 是只读自服务，不要求组织管理权限，不枚举他人或跨租户组织。
- 引擎对象唯一使用 `/engines/:id`；详情稳定子视图使用 `tab=connection|capabilities`，默认基础信息省略；独立授权窗口使用 `tab=data-authorization|delegations`，按对应权限显示数据授权或委托授权。通过同一对象路由的稳定子视图区分页面职责，不新增同一功能的双轨路由；刷新、关闭和无权限规范化继续使用共享导航桥。
- 审计入口唯一使用 `/iam/security?tab=audit`，审计范围由当前 Platform 或 Tenant Context 决定，并支持 `module_name`、`principal_id`、`principal_type`、`entity_type`、`entity_id` 稳定筛选；资源回收不再跳转不存在的 `Logs` route。
- 模块管理唯一使用 `/modules`；页面只对持有 `platform.module.read` 的 Platform User 显示，启停还要求 `platform.module.update`。
- `tab=instances` 复用[实例筛选与 URL 契约](../docs/spec/addp前端路由与可恢复状态规范.md#system-与-monitor-实例筛选)，仅提交态经导航桥 replace。时间依据立即查询并保留其余条件、回首页。共享 `RuntimeInstanceTimeFilter`／`runtimeInstanceTime` 处理 UTC、逐请求边界和日志共用预设。概览、实例和日志统一用 `RuntimeInstanceStopReasonSelect`／`runtimeInstanceStopReason` 的枚举与译名。System 验 standalone，Console 用真实 System 页面验 iframe 同步和刷新。
- 使用离线判定时间查询时，列表将离线判定时间紧接运行状态展示，便于同时查看状态与故障时间；使用登记时间查询时仍可在实例诊断中查看离线判定时间。
- 服务实例页沿用模块概览的 10 秒刷新间隔，重新读取当前已应用的组合条件与分页，更新心跳、租约及运行时长；后台刷新不显示整表加载遮罩。有请求进行中、文本防抖未结束、自定义时间范围不完整或浏览器页面隐藏时跳过后台刷新，旧响应不得覆盖新查询；离开服务实例页停止该页轮询。该行为由既有 `make test-system-frontend` 和 System 前端 CI Job 的浏览器回归覆盖。
- 服务实例列表显示当前查询最后一次成功获取数据的本地时间，包括成功返回空列表的情况；该时间只表示列表获取时间，不代表实例心跳时间。刷新失败立即提示数据已过期；两个刷新周期（20 秒）没有成功更新时同样提示，保留同一查询的上次结果供查看。重试完成前保留失败及过期提示，只有当前查询成功响应才清除。切换筛选或分页、重置及未完成自定义时间范围时清除上一查询的结果和获取时间；旧响应不得更新获取时间。页面恢复可见时立即检查数据时效并尝试刷新。获取时间和过期状态不写入 URL。
- 同一实例的租约过期及恢复由确定性浏览器用例连续验证：全部状态列表自动从 UP 更新为 DOWN；已离线实例不出现在 UP 筛选中，恢复实例自动退出 DOWN 筛选；组合条件与 URL 保持不变。租约超时只说明失联，离线时不推断进程持续运行时长；相同进程续租恢复后继续按原启动时间计算。真实 System/Gateway 注册和恢复链路另由隔离部署中的 T4 `module-registry-recovery` 验证，不以受控 API 夹具替代。

`engineaccess.ResolveFulfillmentGrant` 经 `resolveAcceptedGrant` 按完整原绑定和当前 Runtime 资格找回已提交历史。与受理共用独立只读事务，不读调用方未提交记录、不取仲裁锁。先结束读取再验资格，新签发仍在写事务重核查重。未找到仅返 `found=false`，不表示关闭或许可。找到只返原编号与签发时刻。

**授权工作区**　父级唯一状态控制常显的新增、当前（默认）与全部记录。未完批次保留原命令和逐表结果，禁止切换。取消清草稿返回列表，不写入。成功定位接收方，单表另定位表。

- 绑定稳定编号。当前租户 IAM 按独立读取权解析 `TenantMemberIdentity` 或组织名称和编码。历史含停用对象，新增只收有效候选。缺权、失败、查无时提示并保留类型、编号和记录。撤销摘要复用展示，身份、租户、权限或引擎变化清旧名称。
- [当前与历史 GET](#引擎管理需认证) 共用 `recipient_type`、`recipient_id` 和互斥表条件。`table_search` 为字面子串，`catalog_path` 为当前引擎完整规范叶子 EngineCatalogPath JSON（≤4096 字节），按 jsonb 精确匹配。非法、重复或未知参数返回 400，账号不存在或跨租户返回 404。先筛再展开、计数和分页。
- 当前选用户才展开本人、有效部门和项目组来源，列规则状态、批准来源、合并期限及各接收方期限和数量。inspection 与读取共用快照、时刻和 SQL 谓词，禁止缓存，不查源库或授予访问。无结果仅指无匹配来源。仅撤具体来源，保留其他关系。
- 历史仅匹配直接接收方，可选 `state=active|revoked|expired`，缺省全部，当前接口拒绝此参数。按数据库墙钟判定，撤销优先。切换保留条件与历史状态。
- 单搜索框内嵌 ResourceTreePicker，复用 System Engine Catalog。引擎可用且具 `engine_catalog.read` 才开放树，文字查询独立于树、Meta 与企业 Catalog。选择立即精确查询，编辑转模糊且防抖 300 ms，清空查全部。条件、身份与引擎变化隔离迟到响应。
- 现有门禁分验 T1 查询契约、T2 PostgreSQL 成员关系／来源撤销／分页、T3 自动筛选与展开。
