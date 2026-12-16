# ADDP 权限与角色发布规范

更新日期：2026-09-26

状态：正式规范。本文定义 Permission、Role、Role Assignment、Scope、模块 Manifest、发布期聚合和路由授权声明的唯一规则。

## 一、目标与边界

Permission 回答“Principal 是否允许使用一类产品能力”，Role 是 Permission 的命名组合，Role Assignment 把 Role 赋予 Principal 并限定 Scope。三者都不代替资源 owner 的最终资源访问判断。

本文定义：

- Permission 和内置 Role 的事实归属；
- Permission Key、动作词和生命周期规则；
- Platform、Tenant Scope；
- HTTP、Tool 和其他入口的授权声明；
- Manifest 聚合、代码生成、SQL migration 和发布门禁；
- 平台三员、Tenant 管理角色、业务角色与 Runtime Role 的稳定边界。

本文不定义：

- AuthContext JSON 结构，见 `docs/spec/addp授权上下文规范.md`；
- owner Resource Grant、Policy、Explicit Deny 和 Asset 履约；
- OAuth Scope 的协议细节，见 `docs/spec/addp OAuth授权规范.md`；
- 单个业务资源的可见性和行级过滤算法。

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

Role 只组合现有 Permission，不产生新 Permission，也不表达资源实例 ACL。

内置 Role 分为：

- Platform User Role：平台系统管理员、安全管理员、审计管理员等实名用户角色；
- Platform Runtime Role：平台控制面 Service Principal 的最小机器角色；
- Tenant Management Role：Tenant Administrator、Infrastructure Administrator、Auditor 等租户治理角色；
- Tenant Business Role：数据工程、治理、资产、服务、图谱、AI 等产品能力组合；
- Tenant Runtime Role：模块在单个 Tenant 中运行所需的 Service Principal 角色。

平台三员 Role 只允许 User Principal，必须互斥，不存在全权合并角色。Runtime Role 只允许 Service Principal，不得授予 User。具体 `allowed_principal_types`、`allowed_scope_types` 和 Permission 集合以 `system/authorization/builtin_roles.yaml` 为准。

Spark 的平台身份 `addp-spark` 登记内置 Spark 工作流引擎。租户角色 `tenant.spark_runtime` 使用面向 Spark 的执行授权完成联邦查询；工作流集群由 Develop 通过面向 Develop 的本次执行授权取得地址并派发。该租户角色无需 `system.engine.read`，通用引擎详情应返回 403。

Quality 的租户机器角色通过 `system.engine_descriptor.read` 读取本租户引擎描述列表和单项描述。方案校验只消费单项描述；通用引擎管理详情应对该角色返回 403。目录结构核验和正式检查分别沿用既有目录权限和执行授权。

新增或调整内置 Role 的 `name_i18n_key`／`description_i18n_key` 时，须同步 System 后端语言包及 `common-frontend/basic/src/i18n/{zh-cn,en}.json` 中对应的名称和说明。前端展示沿[共享角色呈现契约](../../common-frontend/README.md#开发)，不得复制到 System 模块私有语言包，也不得增加平行角色清单或放宽从 Role Catalog 枚举消息键的完整性断言。发布验证使用 `make test-common-frontend` 与实际消费模块的标准前端门禁；System 的 `make test-system-frontend` 必须分别记录单测、完整浏览器和构建结果。

三员特权治理以目标角色确定申请／复核资格，不把有限复核等同于普通账号或权限的直接管理权：

| 目标角色 | 申请角色 | 复核角色 |
| --- | --- | --- |
| 平台系统管理员 | 平台安全管理员 | 平台审计管理员 |
| 平台安全管理员 | 平台系统管理员 | 平台审计管理员 |
| 平台审计管理员 | 平台安全管理员 | 平台系统管理员 |

所有动作复用 `privileged_change_requests` / `privileged_change_approvals`。公开入口统一为 `/platform/administrator_changes`，使用独立的 `iam.platform_administrator_change.read/create/approve/reject` Permission；旧身份变更和未启用角色变更 Permission 停用，不保留旧 API 路径。路由核验 Permission，System 在事务内核验当前角色资格和目标事实，两层均不可省略。

请求绑定目标、动作、治理角色、目标和申请人的授权版本以及涉及的原角色分配；有效期为 24 小时。请求返回正数 BIGINT 字符串 `version`，复核必须提交该版本。批准和执行在同一事务完成；凭据恢复批准只建立最长 15 分钟的一次性登记凭据，目标本人完成登记后才生效。申请或复核角色失效、目标状态／授权版本变化、请求过期、重复复核及非法状态转移必须拒绝，不能重新解释旧审批。申请人可按请求版本撤销待复核请求，以及尚未消费的已批准凭据恢复请求；撤销使恢复凭据立即失效，重新申请必须重新复核。过期或事实变化的请求在重新申请时审计撤销，不占用待办唯一性。

角色交接绑定原任人和接任人，在同一事务中完成授予和撤任；不能先撤掉最后一个岗位持有人再创建接任角色。独立撤任必须保留同岗位可用持有人。新增角色、交接和恢复均不允许目标或接任人参与申请／复核。身份暂停立即撤销旧会话；恢复不复活旧会话。普通账号生命周期接口不得再执行平台角色持有人的受控状态变更。

> 直接授权与业务批准的现行职责见[授权上下文规范 5.5.5](addp授权上下文规范.md#555-直接授权业务批准与明确交接)，不再配置逐 DataItem 的直接许可。迁移 000248 是旧许可机制的历史升级输入；000257 向前退役该机制，移除对应角色绑定并停用许可专用 Permission，不改写历史 SQL。清理范围、迁移与实际验收状态见[System IAM 的直接授权简化](../../system/docs/IAM数据模型与迁移规范.md#直接授权简化2026-10-31)，旧版本证据不代表当前版本已验收。

引擎授权管理员（`tenant.engine_access_delegation_administrator`）是专职 Tenant Management Role，只允许当前 Tenant Scope 的 User。它组合委托管理、只读 Grant 创建／历史读取／撤销及必要页面候选读取。当前租户有效的委托创建 Permission 表达管理员管理范围，管理员无需委托自己；每项操作仍独立核验功能 Permission。角色不授予数据内容读取、Catalog 业务批准或 Explicit Deny，不自动分配账号，不创建委托或 Grant。模板变更沿既有发布机制推进受影响主体授权版本并撤销旧会话。

数据授权办理员（`tenant.source_data_authorizer`）只允许 Tenant Scope 的 User，统一组合直接 Grant 创建与业务批准后办理，以及 Grant 历史读取／撤销、Catalog 条目读取和页面所需的引擎、账号／部门／项目组候选读取。直接办理使用 `system.engine_access_grant.create`；业务办理使用 `system.engine_access_fulfillment.create`，由 Catalog 验证有效业务批准，再由 System 受理和签发。两项 Permission 保持独立校验，由同一内置角色组合；精确集合以 `system/authorization/builtin_roles.yaml` 为准。

每项正式办理仍须具有当前租户授权管理员资格或目标引擎的有效管理委派。该角色不提供委派管理、业务共享确认、机器 execute、Explicit Deny 或数据内容读取／导出／写入，不自动创建委派或 Grant。角色扩展沿现有 IAM 发布机制推进已分配主体授权版本并撤销旧会话；不新增 Role Assignment，不扩张其他角色，不重写租户自定义角色及其历史。既有自定义角色仍按显式 Permission 集合判权，但产品完整办理职责只使用这个内置模板。具备角色分配权限的账号给自己分配该高风险角色须完成 MFA 增强认证，只有符合[登录认证规范](addp登录认证的统一要求.md)的 `simple` 租户管理员密码会话例外。自我分配仍须审计、使旧会话失效并核验管理范围。小团队可由同一管理员兼任委派管理和授权办理，另一个账号仅作为数据接收方，无需增加专职账号。

`iam.user_security_lock.create` 和 `iam.user_security_lock.release` 分别用于锁定和解锁，均为高风险、仅平台、不可委托、不可租户定制。仅授予 `platform.security_administrator`，明确排除简化模式管理员。路由与写事务分别校验权限，事务内复核第一方平台会话和实际岗位。

普通 User 的本地密码和 MFA Credential 重置分别使用 `iam.local_account.reset` 与 `iam.mfa_credential.reset`，只授予 Platform Security Administrator。两者都不得作用于任何有效 Platform Role 持有人；平台三员通过独立的双人批准凭据恢复流程重新登记，不能形成合格治理组合时使用离线凭据恢复；不能扩大普通用户重置 Permission 绕过三员治理。

首期 Break-glass 仅支持指定 Tenant 普通 User 的单个第一方 Web Token Family 撤销。`iam.emergency_session_revocation` 的创建／放弃／执行仅 Tenant Scope、不可委托，入口资格不默认组合进角色；读取允许 Platform 和 Tenant，Tenant 仅本人申请。批准／拒绝／撤销仅 Platform Scope、不可租户定制，只组合进系统和安全管理员；读取另授审计管理员，审计管理员不得批准、拒绝、撤销或执行。每次批准还在事务中核验具体平台岗位，两条批准必须分别来自系统及安全岗，不能只按 Permission 或两个账号判定完成。它不授予其他 IAM 管理权或业务数据读取权。

引擎生命周期操作员（`tenant.engine_lifecycle_operator`）只允许 Tenant Scope 的 User，精确组合 `system.engine.create`、`system.engine.read`、`system.engine.delete` 和 `system.cleanup.read`。模板不默认分配账号，不新增 Permission 或资源实例 ACL，不改变上述 Permission 的不可租户自定义边界；通用 Cleanup execute、Engine update／execute、源数据访问及授权管理仍不在角色中。原生 Cleanup 验收的临时 Engine User 显式组合该模板与两项可自定义的专业结果读取权限，最终并集保持原批准六项；角色分配、会话及审计继续走 System 正式主路径。

引擎管理只读（`tenant.engine_management_reader`）仅允许 Tenant Scope 的 User，精确包含 `system.engine.read`，可读取引擎管理脱敏详情。它不等同于业务目录读取 `system.engine_catalog.read`，不授予业务数据内容访问、引擎写入／执行或授权管理。模板不自动分配账号，不创建 Grant 或委托，保持该 Permission 不可租户自定义；需要时通过正式 Role Assignment 显式组合。Notebook 存储验收夹具将该角色与五项可定制权限组合，核对该夹具的六项 AuthContext 权限。普通用户创建交互会话及访问 PostgreSQL 的条件见[授权上下文规范 5.3](addp授权上下文规范.md#53-notebook-会话授权)。

Tenant 自定义 Role：

角色标识 `role_key` 使用两段式 `<namespace>.<name>`，精确格式为 `^[a-z][a-z0-9_]*\.[a-z][a-z0-9_]*$`；每段以小写英文字母开头，后续只允许小写英文字母、数字和下划线。创建时去除首尾空白，例如 `custom.ontology_manager`；`custom` 是示例命名空间，不是强制前缀。前端必须展示格式说明并在提交前校验；后端独立校验，不合规则返回 HTTP 400、稳定错误码 `role_key_invalid` 和对应语言的明确格式提示，不暴露内部错误详情。

1. 只能选择 `allowed_role_types` 包含 `tenant_custom` 的 active Permission；
2. 不能创建任意 Permission 字符串；
3. 不能包含平台管理、平台 Runtime 或 owner 内部 Grant Permission；
4. Role 更新必须递增受影响 Principal 的 `authorization_version`；
5. 删除前必须处理现有 Assignment，不允许静默留下悬空授权。

Tenant Role 管理界面展示 Permission 时，必须按“owner 模块 → 资源 → 动作”组织：

1. owner 模块读取 Manifest 的 `owner_module`，资源和动作读取 Permission Key 的稳定分段；
2. 资源名称与动作名称必须使用 System 前端国际化词条，完整 Permission Key 只作为技术参考，不作为主要名称；
3. System 只维护资源段和动作段的展示词汇，不复制 Permission 集合、风险等级、允许 Scope 或其他授权事实；
4. 发布门禁必须校验所有 `tenant_customizable=true` 的 active Permission 在 `zh-cn` 和 `en` 下都有资源名称，不允许运行时回退为 snake_case 技术标识。

### 元数据查看与 PG basic 集中采集的权限边界（2026-11-01，目标已确认）

元数据查看与数据读取是 System 的 DataItem 资源授权动作，不以新建一套人员 Role 代替。两类授权复用既有直接办理和 Catalog 业务办理功能权限及引擎管理范围；读取包含必要元数据查看，不自动签发第二条 Grant。元数据查看不包含样本、正文或内容统计；具体展示规则见[授权规范](addp授权上下文规范.md#5511-元数据查看与数据读取)。

PG basic 集中采集的配置与人员执行沿 Meta 对应操作 Permission 加 System 当前引擎管理范围，不要求个人 DataItem Grant，不新增逐任务批准角色。既有引擎管理资格／委派不自动附带 Meta 功能权限。定时任务归租户，不因创建人离职自动停止；人员失权后不能继续操作。固定 Meta Runtime 的机器权限与人类操作权限分开，不能以机器凭据接受任意任务或范围。

实施切换时，旧 `system.meta_collection_qualification.approve/read/revoke/execute` 模型必须按实际消费者同步退出 Manifest、角色组合、路由、Swagger、常量和页面，并通过向前迁移停用旧权限、处理受影响授权版本及会话，不为避开迁移重写历史 SQL。不自动给已有账号增加人员权限。机器执行的唯一新契约及消费者应与实现同时发布，不先发占位 Permission。当前实施、部署迁移和验收范围统一见[授权规范的实施范围与验证](addp授权上下文规范.md#九实施范围与验证)及[集中采集实现与验证边界](addp元数据扫描机制规范.md#集中采集实现与验证边界)；旧版与新规则的证据按各自固定版本认定。

## 六、Role Assignment 与 Scope

Role Assignment 绑定 Principal、Role、Scope、来源、有效期和生命周期状态。Scope 类型固定为：

- `platform`：只在 Platform Context 生效；
- `tenant`：只在指定 Tenant Context 生效；

Platform Context 只投影 Platform Assignment，不携带 Tenant、Department 或 Project Group。Tenant Context 只投影当前 Tenant 内的有效 Assignment。

租户功能授权统一为当前 Tenant 的账号—角色—Permission。部门、项目组、层级和账号成员关系完整保留；向组织授予数据读取权仍通过源数据 Grant，实际成员资格由访问时的权威组织事实核验。角色不授予数据内容访问，也不限定具体业务对象；owner 继续结合 Grant、Policy、责任或管理委派、Explicit Deny 和资源状态完成最终判断。

多个有效 Assignment 的 Allow Permission 可以合并；显式 Deny 属于 owner 资源策略，不编码为反向 Permission。OAuth Scope 只能进一步缩小候选 Permission，不能扩大 Role Assignment。

Role Assignment 的写入服务必须在持久化前校验目标 Principal 的类型是否包含在 Role 的 `allowed_principal_types` 中，不得把数据库约束错误作为正常业务校验路径。主体类型与 Role 不兼容时返回 `409 Conflict` 和稳定 `error_code=role_assignment_principal_type_not_allowed`。

租户管理端通过唯一的 `POST /api/v1/system/tenant/role_assignments` 创建 Role Assignment。请求使用显式 `role_ids` 列表，只表示把同一个 Membership 在同一 Scope、有效期和授权原因下分配给多个 Role。`role_ids` 必须包含 `1-50` 个无重复的十进制 Role ID；单角色分配也使用只含一个元素的列表，不接受旧 `role_id` 字段。服务必须在同一事务内按 Role ID 稳定顺序完成 Membership、Principal 类型、Scope、有效期、增强认证和重复分配校验，再写入全部 Assignment 及各自审计事实；任一角色失败时整批回滚，成功时返回全部新建 Assignment。

租户角色创建／更新不接收 `scope_types`；角色分配创建不接收 `scope_type`、`department_id` 或 `project_group_id`，当前 Tenant 和目标 Membership 由既有可信上下文与明确成员编号核验。角色分配查询不接受组织范围过滤。旧字段或 query 均返回 400，不静默忽略；角色与分配仍保留主体类型、有效期、增强认证、重复区间及审计约束。

管理界面的 Role 选择器必须使用 Membership 的 `principal_type` 和 Role 的 `allowed_principal_types` 进行结构化过滤，只展示对目标 Principal 可分配的 Role。不得根据 Role Key 后缀、展示名称或其他字符串约定识别 Runtime Role。

Role Assignment 的持久生命周期只使用 `active` / `revoked`；管理读取根据数据库时间派生 `scheduled` / `effective` / `expired` / `revoked` 当前状态，不把“尚未撤销”等同于“当前有效”。管理列表默认只查询 `effective` 当前授权，其他状态只能通过明确切换筛选查看。只有 `scheduled` 和 `effective` Assignment 可撤销；`expired` 是已经自然失效的历史事实，必须只读，撤销请求返回 `409 Conflict` 和稳定 `error_code=role_assignment_expired`。`revoked` Assignment 亦是不可删除、不可恢复的授权历史；需要恢复或续授权限时必须创建新的 Assignment，旧记录不得复用。

Role Assignment 必须直接保存授权生命周期所需事实：授予原因 `grant_reason`、授予人、授予时间，以及撤销后的 `revoked_reason`、撤销人和撤销时间。手工创建和撤销必须分别提供非空原因；System 必须在同一事务内写入 Assignment 与对应审计事件。Assignment 用于授权管理员读取当前及历史生命周期，`audit_logs` 用于不可变审计证据，不得要求拥有 Role Assignment 读取权限的管理员额外获得 Tenant 全量审计权限才能理解授权状态。

管理 API 必须提供当前 Tenant 内 Assignment 的独立详情读取。详情除目标 Principal、Role、Scope 和有效期外，还要解析授予人与撤销人的当前可读身份，并为已撤销记录派生同一 Principal、Role、Scope 下的当前有效 Assignment ID；该 ID 只表示“同范围当前重新授权”，不得持久化为替代关系。跨 Tenant ID 与不存在统一返回 `404 Not Found`。

Role 选择器必须把兼容 Role 分为“可分配角色”和“已分配角色”两组；同一 Membership、同一 Scope 下已有 `effective` Assignment 的 Role 保留可见但禁止重复选择，只有历史 `revoked` 或 `expired` Assignment 时不得阻止重新分配。同一 Principal、Role 和 Scope 的多条 `active` Assignment 以授权有效区间判定重复：有效区间不得重叠，已结束区间不得占用当前或未来授权位置。

Tenant 管理界面按账号类别提供唯一授权入口：“角色管理 > 角色分配”只查询和选择 User Membership；Tenant-owned Service Account 的角色只从“账号管理 > 租户服务账号”管理；Platform-owned Runtime Service Principal 的角色只从“账号管理 > 平台运行账号”查看。两个入口继续复用相同的 Role Assignment API、校验和审计事实，但不得混排数据或共用可变更操作。System 初始化和维护 Platform-owned Runtime Service Principal 的角色。Tenant Role Assignment 的创建与撤销入口以目标服务账号的持久归属为准；对平台拥有的账号返回 `403 Forbidden`，包括临时追加角色及撤销既有人工分配。租户管理员可读取其当前分配与历史；Tenant-owned Service Account 只可选择 `allowed_principal_types` 包含 `service_principal` 的 Role。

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
