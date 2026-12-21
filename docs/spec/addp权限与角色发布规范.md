# ADDP 权限与角色发布规范

## 一、目标与边界

Permission 定义可用的产品能力，Role 组合 Permission，Role Assignment 在指定 Scope 内把角色赋给 Principal。本文规定 Platform／Tenant、内置角色与三员边界、动作词及生命周期、入口声明、Manifest 聚合、代码生成、SQL 迁移和发布门禁。

资源 Owner 最终裁决 Resource Grant、Policy、Explicit Deny、Asset 履约、可见性与行过滤。另见 [AuthContext](addp授权上下文规范.md) 和 [OAuth Scope](addp%20OAuth授权规范.md)。

## 二、唯一事实源

| 事实 | 唯一来源 |
| --- | --- |
| 模块 Permission | `<owner>/authorization/permissions.yaml` |
| 内置 Role 及其 Permission 集合 | `system/authorization/builtin_roles.yaml` |
| Manifest Schema 和聚合逻辑 | `common/authorization` |
| owner 本地 Permission 常量 | 聚合器根据 owner Manifest 生成的文件 |
| HTTP 授权声明 | 真实路由 Guard 与 Swagger/OpenAPI 扩展 |
| Tool 授权声明 | `common-python/addp_common/tools/manifest.json` |
| 运行时 Permission、Role 目录 | System IAM migration 写入的 PostgreSQL 表 |
| Tenant 自定义 Role | System IAM API 和 PostgreSQL 运行时事实 |

System 不维护第二份手写业务 Permission 总表。业务模块也不得在启动时动态注册 Permission，或在 Handler 中发明 Manifest 不存在的 Key。

Permission owner 与入口服务归属分别核验。Ontology 已有自有 HTTP 服务，其修订发布入口及权限见[本体管理契约](addp本体定义与发布规范.md#四管理入口与建模页面)，HTTP 覆盖读取 `ontology/backend/docs/swagger.json`。System 执行授权接口仍独立声明其实际消费的 `ontology.revision.publish` 条件权限；该声明不能替代 Ontology 自身入口的覆盖，也不豁免未引用权限检查。不生成占位 Swagger 或保留旧托管登记。

文档中的 Role 和 Permission 例子只解释规则，不是精确目录。精确目录必须读取上述 Manifest，避免文档快照与发布产物漂移。

## 三、Permission Manifest

每个具有公开能力的 owner 模块必须维护一个 Manifest：

```yaml
schema_version: addp.permission_manifest/v1
owner_module: manager
manifest_version: 1
permissions:
  - key: manager.data_item.read
    name_i18n_key: permissions.manager.data_item.read.name
    description_i18n_key: permissions.manager.data_item.read.description
    risk_level: low
    allowed_role_types: [tenant_builtin, tenant_custom]
    status: active
```

强制规则：

1. `owner_module` 必须等于稳定模块名；
2. `manifest_version` 为递增正整数，内容变化时必须递增；
3. Permission Key 在全平台唯一，发布后不得改名复用；
4. 删除能力时把 Permission 置为 `disabled`，并通过向前 migration 收缩目录和 Role；
5. 名称和描述使用 i18n key，不在 Manifest 中保存单语展示文案；
6. Manifest 不包含数据库 ID、路由路径、用户或租户实例数据。

## 四、Permission 命名

Permission Key 固定为：

```text
<owner>.<resource>.<action>
```

三段都使用小写 snake_case。禁止通配符、角色名、租户 ID、资源实例 ID、URL 或 UI 页面名。

常用动作：

| 动作 | 语义 |
| --- | --- |
| `read` | 查看资源或目录 |
| `create` | 创建资源 |
| `update` | 修改资源 |
| `delete` | 删除资源 |
| `execute` | 执行查询、任务、工作流或计算 |
| `cancel` | 取消执行 |
| `reconcile` | 由资源 Owner 根据持久证据核清外部操作；不授予强制放行、重跑或换目标权限 |
| `approve` / `reject` | 作出业务审批决定 |
| `revoke` | 撤销授权、邀请或凭据 |
| `release` | 解除显式拒绝，仅移除指定禁止依据，不创建或恢复授权 |
| `publish` / `offline` | 发布或下线业务对象 |
| `export` | 导出数据或审计结果 |
| `initialize` | 为既有对象建立一次性初始管理关系 |
| `restore` / `suspend` / `close` | 恢复、暂停或终止生命周期 |

同一语义不得同时使用 `manage`、`operate`、`admin` 等宽泛动作绕过精确声明。确实存在独立聚合能力时，必须先明确资源和风险边界。

## 五、Role

按角色组合、主体和作用域核对实际赋权。

<a id="元数据查看与-pg-basic-集中采集的权限边界2026-11-01目标已确认"></a>[角色与作用域分配](角色与作用域分配.md) · <a id="六role-assignment-与-scope"></a>[六、Role Assignment 与 Scope](角色与作用域分配.md#六role-assignment-与-scope)

## 七、租户阶段的部分授权账号

业务资源以当前 Tenant 为隔离边界，租户内共享与对象操作范围遵循各资源 owner 的现有规范。功能 Permission 与资源授权分别核验；不再预留 Department、Project Group 角色范围或资源作用域绑定。组织目录、部门层级及全部成员关系继续维护，不由角色改造删除、重建或改写。

Console 和业务前端只从当前 AuthContext 的有效 Assignment 判断候选功能权限，不根据角色名或组织名称推断权限。导航、首页卡片、搜索、最近访问、直接地址和浏览器历史应使用一致的页面入口条件；无权进入时显示无权限状态，不加载业务 iframe 或发起该页面的业务请求。没有可访问页面的模块不显示空入口。页面内创建、更新、执行、删除等操作分别按对应 Permission 展示，功能 Permission 之间不隐式包含。前端判断仅改善体验，最终由 API owner 对每个请求授权。

Role Assignment 到期后，共享 AuthStore 按登录认证规范自动更新候选权限并重新读取 AuthContext。已打开页面失去准入权限时必须移除业务 iframe 并显示无权限状态；其他有效角色提供的页面继续可用，已打开且仍有准入权限的业务 iframe 不因此次权限更新重新加载，登录状态保留。

Console 中具有模块导航的模块根地址与模块 standalone 根路径均在 AuthContext 加载后，按该模块明确的页面顺序进入第一个符合上述 Console 页面准入条件的地址；没有可访问页面时进入无权限页。登录后返回根路径也使用同一选择，不固定跳转某个需要额外权限的页面；显式业务 URL 仍按自身准入条件判断，不改写为根路径的默认页面。

Console 配置管理总入口只对至少可读取一个当前上下文配置页面的账号显示；`/configuration/{owner}` 直达地址按该 owner 的配置读取 Permission 与声明的 Platform/Tenant 范围单独校验，不能沿用总入口的任一权限条件。Agent 和 Copilot 的推理绑定页首屏还读取 Inference Profile 管理列表，因此分别同时要求对应 owner 的配置读取 Permission 与 `inference.profile.read`。Inference 自有管理页在 Platform 和 Tenant Context 都按 Provider、Deployment、Profile 三项读取 Permission 准入。System 的入口目录仍按声明过滤，但 Console 不展示缺少页面依赖权限的条目；具体配置 API 继续由 owner 最终授权。

Agent 聊天页以 `agent.session.read` 读取当前 Tenant 的本人会话；已有会话发送消息只需 `agent.run.create` 和 `agent.run.execute`，首次新建会话还需 `agent.session.create`。`agent.run.read` 只用于运行详情与事件回放，不能成为正常发送的隐含前提。Agent 的会话列表、详情、删除、消息读取及对话执行均以当前 User 和 Tenant 同时限定资源；其他 Tenant 的会话按不存在返回 404。

Graph 从现有图谱推导 Schema 的预览以 `graph.graph.read` 读取图谱；预览若传入 `ontology_id` 比对目标本体，还需 `graph.ontology.read`。将推导结果写入本体时，必须同时具备源图谱的 `graph.graph.read` 与目标本体的 `graph.ontology.update`，并由 Graph 校验两者同属当前 Tenant。该写入不以 `graph.graph.update` 代替本体修改权限。Graph 前端的应用入口还须有 `graph.ontology.read`，用于读取目标本体选择目录；缺少任一入口依赖时不打开会请求受保护目录的对话框。

Graph 从 Neo4j 引擎直接推导本体时，选择器只调用 System 的 `system.engine_catalog.read` 窄目录投影；Graph 不再提供返回完整引擎对象的代理列表。推导预览同时要求 `graph.ontology.read` 与 `system.engine_catalog.read`，应用到本体同时要求 `graph.ontology.update` 与 `system.engine_catalog.read`。当前 Tenant 的引擎身份仍由 Graph 通过 System 校验，目录权限不能替代本体权限。

Monitor 仪表盘以 `monitor.statistics.read` 准入；仅持有该权限时展示统计、趋势和运行指标，不请求或展示需要 `monitor.health.read` 的健康信息，也不请求或展示需要 `monitor.execution.read` 的最近执行记录。执行记录页以 `monitor.execution.read` 准入，其任务提供者目录只返回显示名称、模块名和任务能力等页面必需字段，不能附带 Backend 地址、实例身份或健康探测结果。该目录接口使用执行记录读取权限；健康探测接口继续使用 `monitor.health.read`。

业务页面首屏必需的跨模块目录权限必须列入同一页面的 all-of 准入条件。Manager 的数据浏览、检索及任务页面读取数据项引擎选择项时需有 `manager.data_item.read`；Model 的领域、分层或指标引用页面依其实际读取分别要求 `standard.domain.read`、`model.dw_layer.read`、`standard.metric.read`、`model.logical_model.read`；Develop 的 SQL 和工作流编辑器读取 Meta 引擎目录时需有 `meta.catalog.read`。只有实际无需该引用的页面才能独立准入，不能先进入页面再以 403 响应掩盖缺失依赖。

Standard 的术语表、数据元、码表和文档页读取领域目录时需有 `standard.domain.read`，指标页另需 `standard.unit.read`。Security 的敏感定义页需要分级目录读取权限，防护纳管页需要 `meta.catalog.read`。Asset 管理侧申请页需要 `asset.management.read`；Catalog 治理覆盖、治理任务及集合页依照其 API 契约还需要 `catalog.entry.read`。Manager 向量化任务页展示模型名称只使用 Inference 的 `inference.model_label.read` 窄投影，不要求模型管理列表权限；平台侧 Manager 推理绑定设置页确实使用模型管理列表，因此需要 `inference.profile.read` 和 `inference.deployment.read`。

已认证账号缺少功能 Permission 时 API 返回 403，认证失效返回 401；跨 Tenant 或按 owner 策略隐藏存在性的资源详情返回 404。有列表 Permission 但结果为空时返回空集合，不解释为无权。权限或 Tenant Context 更新后必须重新计算入口和操作并清除旧租户资源视图。角色模板应显式包含页面实际依赖的跨模块 Permission，不得通过增加无关的读取权限或服务身份代理来消除前端 403。

Service 管理端的查询服务、图查询服务、注册服务、瓦片服务与图层均以当前 Tenant 为资源边界。按 ID 读取、修改、删除或运行管理操作时，owner 必须在查询和写入条件中同时约束 Tenant；图层路径中的 `serviceId` 还必须与图层实际所属服务一致。跨 Tenant 的 ID 和不匹配的父子 ID 均按不存在返回 404，不得因拥有同一功能 Permission 而访问其他 Tenant 的服务。

Asset 消费面的评价写入按首次创建和修改已有评价分别授权：创建只要求 `asset.rating.create`，修改只要求 `asset.rating.update`，二者都必须由 Asset 在写入时确认当前 User 对该已上架资产仍有有效授权。重复创建不能变成更新，修改不存在的本人评价不能变成创建；Portal 仅转发当前 User 身份和对应操作。评价读取权限独立，不能作为写入的隐含前提；有读取权限时，评价列表应单独投影本人评价，不得用当前分页是否包含本人评价来判断创建或修改动作。只有修改权限的账号可以读取本人评价的窄投影以填写编辑表单，但不得因此读取公开评价列表。Portal 不得把 `asset.application.read` 或 `asset.authorization.read` 作为评价操作的隐含前提；拥有申请状态读取权限时可据此隐藏无有效授权的操作，无法读取状态时仅按评价功能权限展示候选操作，由 Asset 在写入时最终拒绝无有效授权的请求。

通用功能 Permission 判断在 Tenant Context 只接受绑定当前 Tenant 的 Tenant Scope，在 Platform Context 只接受 Platform Scope。AuthContext、Permission Manifest、Role Manifest 及数据库角色范围均只允许这两类；组织事实仍独立投影在 organization。旧组织范围 Assignment 前向退役时，逐份保留完整授权事实到不可变审计，移出角色分配存储并使受影响会话失效，绝不转换成 Tenant Assignment。仅声明组织范围、不能在 Tenant 使用的自定义角色停用；已有 Tenant Scope 角色只收敛范围，不能扩张 Permission。部门、项目组、成员关系及数据 Grant 不得改变。

引擎管理读取与业务页面的目录浏览分开授权。`system.engine.read` 只用于 System 引擎管理接口及其脱敏管理详情；可定制的业务 Permission `system.engine_catalog.read` 允许读取当前 Tenant 可见、声明 `storage.catalog.supported=true`、`storage.catalog.real_time=true` 且具备 `storage.catalog_model` 的引擎目录选择投影（仅 ID、名称、类型、来源、生命周期、连接状态及标准能力声明），以及该引擎的实时目录子节点与结构事实。目录能力以声明为准，不按 `engine_type` 或 `engine_family` 推断；`spark_workflow` 等只提供计算能力的运行时不进入目录选择投影，实际 Spark 通用资源可依其目录能力进入。目录选择投影不得返回连接地址、凭据、管理状态或内部身份字段。对不具备实时目录能力的引擎直接请求目录子节点或结构事实，System 返回 422 与稳定的 `engine_catalog_operation_unsupported` 错误码。Quality、Graph、Service 等业务选择器必须使用该投影，不得为选择引擎而请求管理列表。页面入口只要求页面初次加载必需的 Permission；创建等操作依赖目录时，操作入口再要求 `system.engine_catalog.read`。System 继续按当前 Tenant 校验每个目录请求中的引擎 ID，权限本身不扩大引擎可见范围；角色本身不扩大引擎或数据可见范围。

## 八、HTTP 与 Tool 授权声明

每个公开 OpenAPI Operation 必须声明 `x-addp-auth-mode`：

```text
public | authenticated | self | permission | delegated_tool | resource_ticket | internal
```

规则：

1. `permission`、`delegated_tool`、`resource_ticket` 必须声明非空 `x-addp-required-permissions`；
2. 多个 required Permission 按 all-of 处理；
3. 条件追加 Permission 只能使用 `x-addp-conditional-permissions`，服务端无法分类时默认拒绝；
4. OpenAPI 声明、路由 Guard 和生成常量必须引用同一个 Permission Key；
5. Tool 必须声明 owner、audience、Scope、Permission 和风险等级；
6. Gateway 不能按 URL 前缀推导 Permission，也不能代替 owner 的最终校验。

Swagger/OpenAPI 的具体注解方式见 `docs/spec/addp-Swagger集成指南.md`。

## 九、发布期聚合

`common/authorization/cmd/manifest` 是唯一聚合器。它读取所有 owner Manifest、System 内置 Role Manifest、OpenAPI 和 Tool Manifest，执行：

- Schema、版本、命名空间和唯一性校验；
- Role 引用、Principal 类型和 Scope 类型校验；
- owner 本地 Permission 常量生成与一致性校验；
- Tool Catalog 生成与一致性校验；
- 确定性 Permission/Role Catalog 和 SQL seed 校验；
- OpenAPI Operation 与 Tool 授权覆盖报告。

### 生产 owner 登记与机器权限一致性

持久业务 DataItem 的生产 owner 继续按统一产出办理规则接入。System、Meta Backend 与 Meta Worker 只从 `common/client.NewProductionRegistry` 装配同一生产者目录；该工厂绑定既有固定 Service Client、成果回执 reader、回执 Permission Key 和执行 Permission Key。禁止在消费者中复制 owner 清单或另行构造生产者目录。Common 只共享协议装配，不复制各模块 Permission 定义、System Role 模板或业务授权事实，不读取请求自报的 owner 资格、回调地址或用户 Token。

`make test-production-owner-registration` 是生产者接入的唯一标准检测入口，覆盖 Common 生产协议／共享 client／授权聚合器、System 装配及 Meta Backend／Worker 相关 Go T1，并执行聚合器的 `--check-production-owners`；`make test-authorization` 复用这一入口。其检查包括：逐项核对实际生产者目录与 active `*.production_receipt.read` Manifest 双向一致，回执权限仅 Tenant Scope、不可委托、不可租户定制，且只由既有 `tenant.system_runtime` 和 `tenant.meta_runtime` 的租户内置服务角色持有；两者均不得漏配。生产者执行权限须属于原 owner 且在 Tenant Scope 有效。门禁同时核对 System／Meta 的共享工厂接线及唯一目录装配所有权，拒绝旁路目录。共享 client 的受控 HTTP 回归核验固定回执路由、同租户机器凭据和原 execution／result 绑定。

独立的 `Production owner registration` CI Job 按生产协议、owner Manifest、Backend、Makefile 和 workflow 路径选择，直接调用同一标准入口，不依赖 Platform／Go workspace 聚合 Job 的结果。聚合器须验证此 Job 存在、无上游依赖且未被整 Job 关闭，实际 Run 步骤受原路径选择控制；不得只把接入检查放到其他领域检查之后。原聚合门禁仍保留，独立通过不把聚合失败或尚未运行项目改记为通过。

新增生产 owner 在这一处完成正式装配，并同步其 owner Manifest、System 机器角色、回执服务和回归；同 owner 新增算子或任务不再次登记、不逐算子增加机器权限。门禁只检查已声明生产能力的接线完整性，不自动发现任意业务写入、不自动授予权限，也不代表该 owner 的所有写入入口或定时执行已经接通。初始 Grant、限定 basic 识别、实际来源／版本冻结及原成果后台续办仍消费同一协议；本登记不改变数据授权范围、任务主体、业务保存准入或真实验收边界。

聚合器不在模块启动时写数据库。初始目录和后续变化都必须进入 System 向前 SQL migration；已发布 migration 不得重写。

Permission 收缩、Role 权限移除或主体授权变化必须同步推进受影响 Principal 的授权版本，并按安全语义撤销 Token Family，不能等待 Access Token 自然过期。

## 十、模块生命周期

模块暂时不可用不等于 Permission 删除。服务启停不修改 IAM 目录。

模块永久下线时必须：

1. 将对应 Permission 置为 `disabled` 并递增 Manifest 版本；
2. 从内置 Role 移除对应 Permission 并递增 Role Manifest 版本；
3. 生成新的向前 System migration；
4. 清理或拒绝引用已禁用 Permission 的 Tenant 自定义 Role；
5. 推进授权版本、撤销受影响 Token，并同步删除路由、Swagger、Tool 和前端入口。

不保留旧 Permission 别名、旧路由或双目录查询。

## 十一、验证

最小发布门：

```bash
make test-authorization
```

该命令必须同时通过 Manifest/聚合器测试、owner 常量、Tool Catalog、SQL seed、授权覆盖和 Swagger 路由覆盖。报告中的 Operation 或 Tool 数量是当前代码生成结果，不写入本规范作为固定基线。

涉及 IAM PostgreSQL 目录 migration 时还必须使用专用一次性数据库：

```bash
ADDP_SYSTEM_POSTGRES_TEST_DSN='postgres://.../addp_iam_test?...' make test-system-iam-postgres
```

不得对开发库或生产库运行会重建 Schema 的发布门。

### 数据项身份清单机器权限（2026-10-28）

`meta.data_item_identity.read` 由 Meta 发布，低风险、不可自定义、不可委托，仅默认授予 `tenant.system_runtime`。其运行接口另限定 `addp-system` Tenant Service；只允许读取租户与引擎内的最小 DataItem 身份清单。该独立能力不扩大人员权限，不代替数据读取许可，也不扩大原精确 `meta.authorization_facts.read` 的调用者范围。

### Develop 冻结执行事实机器权限（2026-11-13）

既有 `develop.file_execution.read` 仅向 `tenant.system_runtime` 发布，角色只允许 `service_principal`，接口另限定当前同租户 `addp-system` Client。新前向迁移为既有角色增加这一项 Permission，不修改已应用的 000274 定义迁移，不新建角色分配，不给人员角色、其他 Runtime、Platform Scope 或数据资源增权。新租户沿原运行角色初始化取得同一能力，无需逐租户补权限。现有 Role Permission 触发器推进受影响机器主体授权版本，迁移撤销旧 Token Family；不手工重复增加授权版本，不修改普通用户版本／会话。

验证必须同时覆盖从已应用版本向前升级、空库迁移、重复执行不重复发布、新租户角色初始化、原普通用户／Grant 不变及旧机器凭据失效。使用真实 OAuth client_credentials 与 AuthContext、共享固定 Client／Permission Guard 验证 System 事实读取资格；伪造含 Permission 的 AuthContext 只能证明路由组件，不能证明目录发布完整。Owner 事实、来源 read Grant、计算及真实 T4 分别验证，标准门禁不等于业务验收。

### Workflow 私有文件机器入口（2026-11-13）

System 发布既有协议要求的 `system.workflow_private_files.execute`，Tenant、低风险、不可定制、不可委托，仅授予固定 `tenant.develop_runtime`（只允许 `service_principal`）。这是原 EA 约束下的 Runtime 私有文件交换及执行入口资格，不授予业务源读取、目标创建或任意算子效果；实际源 Grant、原 EA/Scope、租约、期限及单次发布批准继续独立核验。Runtime 仍逐次要求当前同 Tenant、固定 `addp-develop` Client 和原私有执行创建主体，拒绝 User、委托及其他服务，不缓存旧 Allow。

新前向迁移 000293 只定义该 Permission 并绑定既有运行角色，不增加角色分配、人员权限或资源 Grant，不修改已应用迁移。原 Role Permission 触发器推进受影响机器主体授权版本，并撤其旧 Token Family；新租户沿原初始化取得同一角色资格。升级/空库/重复执行及旧机器凭据失效由标准 System IAM PostgreSQL 门禁覆盖。真实 OAuth 与 AuthContext 必须连接到实际 GeoPython PrivateFileAPI 守卫验证，手工注入权限的单测不能证明发布接线。

私有文件机器权限的实际消费者覆盖读取已有 `engines/geopython-workflow/private_files_openapi.json`，其七个私有模式操作与 System Permission 目录一起核验；不是 System 代理路由、占位 Swagger 或未引用权限豁免。Runtime 组件测试同时核对真实路由、该 OpenAPI 及当前守卫。
