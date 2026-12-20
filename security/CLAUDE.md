# Security 模块说明

Security 是 ADDP 数据安全控制面，唯一拥有敏感数据类型、安全分类、安全等级、检测器、发现、资源安全评估、保护基线、策略、原值访问申请、临时原值授权和保护投影。DetectorCapability 是平台代码提供的只读可信能力，Detector 是 Tenant 把能力绑定到 SensitiveDataType 的版本化启用配置；发现不得通过敏感类型代码或名称猜测绑定。当前已经实现基础定义、显式保护纳管、Owner 投影变化流、acknowledgement 激活/释放屏障，以及手机号元数据/文档、邮箱、身份证件号码和银行卡号元数据检测、无原值 Finding、一次性 Finding review、不可变 Assessment/ProtectionPolicy revision、唯一投影编译、显式重新发现和资源级有效期设置。Manager、Develop、Service 已具备自身字段级动作投影，Transfer bounded snapshot 的独立 `export` 动作与 PostgreSQL、MongoDB 原始记录执行器已完成。当前用户从 Manager 或 Develop 复用共享交互发起 ProtectionAccessRequest，显式选择 Manager 预览、Develop 查询或两者；另一名有审批权限的用户一次审批，原子形成各精确出口的 ProtectionExemption。授权仍按用户、按字段、最长 30 天，已有 Manager 授权不扩大。Projection v5 始终保留默认保护决策并携带主体级限时 `allow`，Owner 到期、撤销、Assessment 修订变化或主体不匹配时本地自动回落。用途约束和其他主体类型属于后续阶段。

[模块边界](#边界) · [运行角色](#运行角色) · [启动迁移](#数据库启动所有权) · [缓存与角色验收](#缓存角色资格与文件交付验收) · [早期保护验收](../docs/spec/testing/evidence/Security保护策略与交付验收.md#早期保护验收结论与缺口)

## 边界

- 不拥有用户、角色、登录认证或资源授权；这些事实属于 System/IAM 和资源 Owner。
- 当前所有 active Security Permission 只允许 `tenant` Scope；管理 API 只消费 Tenant Context，不把 Department 或 Project Group Assignment 当作资源过滤。租户治理使用 `tenant.security_manager`，原值申请使用 `tenant.protected_data_requester` 或等价的 Tenant-only 自定义 Role。未来开放组织级授权前必须先在规范中建立可信的资源归属、Scope Binding、显式 Deny 与 owner 最终策略校验契约。
- 不复制 Meta DataItem、CatalogEntry 或 CatalogComponent，不以 Catalog 建档作为安全事实成立的前置条件；Enrollment 只冻结 Engine ID、item type 与 full_name 的最小保护目标快照用于展示和审计，不保存 attributes 或字段事实。
- 不代理数据预览、查询、导出或服务流量；Owner 使用 `common/dataprotection` 在自身服务端执行保护投影。
- `common/secretcipher` 只负责静态敏感配置值加解密，不是 Security 业务模块的一部分。
- 未纳管资源不进入检测、投影或保护路径，不产生额外远程调用和安全审计负担。
- [Owner 契约](backend/internal/service/protection_owner_contract.go)统一定义四个字段级策略出口 `manager/preview`、`develop/query`、`service/service_execute`、`transfer/export`，以及包含 Graph 的五个必要 Owner。创建与重新纳管、全量重编译、变化流校验和历史投影升级均从该契约派生。Graph 消费 `graph_read` 保守拒绝投影，也须确认当前门禁和 release。运行时以固定 Tenant Service Access Token 绑定当前 Tenant 与 Owner。原值申请只可显式选择 `manager/preview`、`develop/query`。[纳管状态与回执边界](../docs/spec/addp数据安全与隐私保护实现规范.md#五纳管状态机与激活屏障)

保护投影自身到期与用户临时原值授权到期分别验证：投影到期必须拒绝相关输出，授权到期仅回落默认保护。Common 查询／原生表的实际输出保护器及 Manager 普通预览响应必须重新校验本次读取绑定投影的有效期，空结果也不能输出过期字段结构。四个字段级数据出口的指定时点回归由 Go T1 和 `make test-common-postgres` 覆盖，Transfer 真实目标零新增写入由既有 `make test-transfer-postgres` 覆盖；历史协议夹具保留 365 天有效期，沿正式变化流安装，不改变产品有效期或本地系统时钟。同一回归还覆盖更高修订替换到期投影：旧读取继续拒绝，其他存储实例刷新持久 cursor 后的新读取执行新保护决策，重新打开存储后保持修订、纳管状态与保护输出；不增加自动续期路径。这些证据属于 T1/T2，不代替长周期到期 T4。

## 运行角色

敏感数据发现的过程事件复用 `common.execution_events`：实际 claim 与 `started` 同事务，成功时与 Finding、Enrollment 当前来源和保护投影一起提交 `completed`，既有失败及租约重试耗尽分别提交唯一 `failed`。错配或过期 lease 不得追加，事件写入失败回滚对应事务。仍按现有 `max_attempts` 恢复：回到 pending 时不伪造 execution 终态事件，新 attempt 实际 claim 后记录自己的 started。心跳不产生事件；本切片不新增百分比或 Runtime 步骤，不保存字段、样本、Detector 配置、专业结果或授权信息。读取复用已有 Owner 读取裁决，30 天事件维护不改变专业证据、执行概览或审计生命周期。验证沿 `make test-module MODULE=security GO_ONLY=1` 和 `make test-security-postgres`；新增 `TestDiscoveryExecutionEventsAgainstPostgres` 纳入后者既有服务测试筛选，既有 Go／Security PostgreSQL CI 自动覆盖。确定性测试不能代替真实 Gateway／Worker／Monitor T4。

- Backend：端口 `8194`，API 前缀 `/api/v1/security`，维护控制面事实。
- Worker：独立运行角色；通过 `common.task_executions` 领取 `security/sensitive_data_discovery` 有界执行，使用 `addp-security` Tenant Service Access Token 精确读取 Meta 技术事实，并且只对已显式纳管的文档按 fingerprint 读取临时受控正文样本；通用租约过期后按 `max_attempts` 重试或失败收口，不运行定时调度或 TaskProvider。[正文取样的授权与验收边界](../docs/spec/testing/evidence/数据保护与执行血缘历史证据.md#文档正文取样的授权与验收)
- Frontend：端口 `5191`，通过 Console iframe 集成；产品入口固定收敛为“分类分级体系”“敏感数据定义”“受保护资源”。`/classification-grading` 以可恢复 `tab` 组织低频维护的 SecurityClassification 和 SecurityGrade；`/sensitive-data-definitions` 以 SensitiveDataType 为主视图，把 Detector 作为“识别方式”、把 ProtectionBaseline 作为“默认保护”收进对应敏感类型，不再保留 `/protection-baselines` 产品路由；“受保护资源”统一承载 Assessment 调整、按需读取的不可变修订历史与只能收紧的 ProtectionPolicy 编辑，并把 acknowledgement 表述为保护规则“待同步/已同步”，不使用“待安装/已安装”或“已生效”，也不能表述成某个具体请求或该 Owner 所有数据形态均已执行成功。旧的实体级分类、等级、敏感类型和独立保护基线页面路径不恢复，也不保留兼容入口。

独立前端根路径在 AuthContext 加载后，按 Console 菜单顺序 `/classification-grading`、`/sensitive-data-definitions`、`/protection-enrollments` 选择第一个符合页面准入条件的地址；没有可访问页面时进入 `/forbidden`。登录后的默认返回地址为根路径，显式业务地址仍按自身权限判断。

Manager 原值申请目标的 `projection_acknowledged` 复用现有 Owner 回执，表示当前资源投影已同步；不改变 `approved` 审批结论或当前主体授权语义。申请目标从同一只读一致性快照读取投影、审批、Assessment、授权和回执。页面在已批准但待同步时继续轮询，确认后刷新预览；数据面仍仅消费本地投影。

临时授权列表、详情和撤销响应直接返回由同租户绑定 Assessment 派生的 `component_key`。授权卡片仅消费该字段，不依赖可选 Assessment 列表；持有授权读取权限的审批用户无需取得 Assessment 读取权限即可识别授权字段。组件键只存在于响应 DTO，不新增持久事实或权限。

## 数据库

Security 的领域事实存于 PostgreSQL `security` schema。下表名称均以 `security.` 为前缀，与 [领域模型](backend/internal/models/definitions.go)和 [Backend 迁移入口](backend/internal/repository/schema.go)对应。发现执行与过程事件使用共享执行表；Owner 本地投影和 cursor 由各自 schema 内的共享投影存储维护。启动职责见[数据库启动所有权](#数据库启动所有权)。

| 持久事实 | 数据表 |
| --- | --- |
| 定义与默认保护 | `security_classifications`、`security_grades`、`sensitive_data_types`、`detectors`、`protection_baselines` |
| 纳管与投影交付 | `protection_enrollments`、`protection_projections`、`protection_projection_changes`、`protection_projection_acknowledgements` |
| 发现、复核与正式评估 | `sensitive_findings`、`sensitive_finding_reviews`、`resource_security_assessments`、`resource_security_assessment_revisions` |
| 字段策略 | `protection_policies`、`protection_policy_revisions` |
| 原值申请与授权 | `protection_access_requests`、`protection_exemptions`、`protection_exemption_revisions` |

### 纳管、发现与复核

- PostgreSQL 部分唯一索引限制同租户、同完整目标最多一条未 `released` 的纳管。重新纳入时锁定已退出来源并在同事务推进其版本、创建新的 `activating` 记录和初始门禁；旧退出状态与审计保留。带版本的零命中退出必须在同一事务复核最近发现成功、当前快照零 Finding 且没有在途执行。[纳管状态机与退出规则](../docs/spec/addp数据安全与隐私保护实现规范.md#五纳管状态机与激活屏障)
- 初始门禁确认与首次发现入队同事务。同一纳管最多一个 `pending`／`running` 发现；成功提交当前来源快照、Finding 与重编译投影，保留资源截止时间。Finding 以实际发现执行、组件、检测器版本及来源快照区分观测，持久化证据不含业务原值。检测器绑定、适用类型、图层属性和文档正文的边界以正式规则为准。[敏感发现执行](../docs/spec/addp数据安全与隐私保护实现规范.md#六敏感发现执行)
- 当前快照的 Finding 计数、待复核聚合、只读 `explanation` 与识别质量摘要由已有事实生成，复核队列、解释链和统计均无独立表。说明中的 Assessment 关联须匹配当前组件结构。误报保留不可变初审，正式结论调整在既有 Assessment 上追加修订；人工指定只取尚无正式 Assessment 的可信当前组件。[Finding、Assessment 与解释投影](../docs/spec/addp数据安全与隐私保护实现规范.md#七findingassessment-与唯一策略编译器)

### 定义、策略与授权事务

- 新 SensitiveDataType 与其初始等级的有效 ProtectionBaseline 原子创建。定义变更用 Security 自有事实精确定位依赖，将受影响投影与定义写入同事务提交。Assessment 修订冻结当时的类型、分类和等级，展示变更不制造新投影。字段策略按 Assessment 和精确出口追加不可变修订，与对应 Owner 的新投影同事务；`manager/profile` 仍由编译器派生。[保护定义影响](../docs/spec/addp数据安全与隐私保护实现规范.md#73-保护定义变化的影响传播) · [字段策略](../docs/spec/addp数据安全与隐私保护实现规范.md#71-protectionpolicy-首期语义) · [剖析派生规则](../docs/spec/addp数据安全与隐私保护实现规范.md#101-manager-profile-动作)
- 同租户、Assessment 与主体的持久 `pending` 申请受部分唯一索引约束。待审批和历史读取按服务端时间认定有效申请状态，再按当前各出口授权状态筛选和分页。本人不可自审。审批结论、所有所选出口的授权修订和 Projection v5 更新同事务，当前授权与原批准结论分别呈现。申请人及审批人的 Principal ID 是审计身份，显示名在动作发生时经 System 可信租户用户引用固化，Backend 启动补齐缺失快照；审批读取使用已存快照。[申请、审批与授权](../docs/spec/addp数据安全与隐私保护实现规范.md#72-protectionaccessrequest-与-protectionexemption)

### 投影与回执

Security 写入当前投影修订时，同事务追加该 Owner 的变化记录。消费只使用固定 Tenant Service Access Token，确认本地持久安装后的 cursor。激活及退出以 [Owner 契约](backend/internal/service/protection_owner_contract.go)中的全部必要 Owner 为准，含 Graph 的独立屏障。旧回执无法确认新修订，重复确认不推进 Enrollment 版本或重复入队。SQLite T1 和 `make test-security-postgres` 的生命周期回归验证该屏障，真实 Owner、Gateway 或浏览器链路按独立 Online 验收认定。[变化流及回执](../docs/spec/addp数据安全与隐私保护实现规范.md#九投影变化流与-owner-确认) · [Graph 引擎范围与保护](../docs/spec/addp数据安全与隐私保护实现规范.md#查询保护的引擎范围排除)

Standard 旧分类分级 ID 和数据不迁移、不映射，既有兼容入口已移除。[迁移与旧路径删除](../docs/spec/addp数据安全与隐私保护实现规范.md#十五迁移与旧路径删除)

## 前端验证与失败取证

### 标准门禁与失败产物

`make test-security-frontend` 依次运行确定性测试、Playwright 回归和构建。浏览器零重试，失败保留截图和 `trace.zip`。当轮结果独立保存到系统临时目录的 `addp-security-playwright-results-*`（CI 的 `TMPDIR=RUNNER_TEMP`），成功退出删除当轮目录，后续运行不覆盖此前失败产物。Platform CI 的 Security 前端失败产物为 `security-browser-failure-<run_id>-<run_attempt>`，保留 14 天。解压后在 `security/frontend` 运行 `npx playwright show-trace <trace.zip绝对路径>`，核对操作时序、DOM、网络和控制台。偶发故障的结论以首次失败取证和修复后的针对性回归为准。

### 表单会话与保存

- 新会话打开或用户显式加载最新基线时清除旧校验。默认保护编辑取消、Esc 或遮罩退出时恢复原值、清除校验并保留父抽屉；Esc／遮罩关闭后在 `closed` 恢复触发按钮的焦点。打开动画结束时，`opened` 只负责聚焦，并保留动画期间产生的必填提示。定向回归在 `security/frontend` 使用 `npm run test:e2e -- --grep 'default protection editor'`，标准前端门禁也覆盖。
- 候选复核由 `useProtectionFindingReview.prepare` 统一开启新会话，覆盖首次打开、重开和成功后复核下一项。关闭或销毁后忽略待执行的界面初始化。`FindingReviewForm` 的清校验与聚焦分开，挂载和 `opened` 只负责聚焦，测试实际覆盖动画前提交与动画后提示保留。
- 从校验到写入和刷新结束使用同一 `saving` 状态，期间禁止重复提交、编辑及关闭弹窗。写入失败解除限制，保留草稿，等待用户重试。提示只展示标准错误体非空字符串 `error` 的普通文本；网络错误或无有效原因时使用 `security.common.failed`。诊断 `detail` 和 Axios 通用错误不向表单回显。

### 刷新、版本冲突与展示快照

- 创建或更新成功先采用完整写入响应与新 `version`，删除成功移除对应本地规则，刷新完成后再关闭弹窗。写入成功但读取刷新失败，应持久提示“变更已保存”并提供只读重试，刷新前禁止基于旧列表编辑。初次加载失败保留错误状态。
- `resource_version_conflict` 保留草稿并阻止按旧版本重提，只有用户显式放弃输入并成功加载最新版才更新编辑基线。加载失败保留草稿，卸载后忽略迟到响应。
- 默认保护工作区以敏感类型为范围发布最新展示快照，供父页面更新摘要。写入响应、显式冲突重载及列表读取成功均更新快照，父页面直接消费快照。

### 验收入口

`make test-security-postgres` 的默认保护 HTTP 回归使用真实 Handler、Service 与标准测试库事务，覆盖初始规则原子创建、非法规则无残留、完整写响应与版本递增、更新／删除冲突、显式重读后的再写、初始规则删除限制及租户隔离。回归结束回滚，身份是测试夹具。重新纳管审计按 PostgreSQL 实际落库的微秒精度，以操作前读回时间精确对照，防止放宽误差后漏检退出审计变更。现有 `security-postgres` CI Job 调用同一入口。

真实跨模块入口见[控制面不可达场景](../docs/spec/testing/scenarios/数据保护.md#security-控制面实际不可达)、[重新发现与安装回执](../docs/spec/testing/scenarios/数据保护.md#重新发现与安装回执)。固定结果分别见[四出口停机 v9](../docs/spec/testing/evidence/数据保护与执行血缘历史证据.md#四出口实际停机--t4-v9)、[四出口重新发现 v10](../docs/spec/testing/evidence/数据保护与执行血缘历史证据.md#四出口重新发现--t4-v10)与[双用户限时原值](../docs/spec/testing/evidence/数据保护与执行血缘历史证据.md#双用户限时原值与控制面不可达)。MongoDB 搬运沿[实际场景及早期证据](../docs/spec/testing/scenarios/数据保护.md#security-场景最小历史证据)，稳定错误、完成事务及安全 DTO 见[Transfer bounded 失败诊断](../transfer/CLAUDE.md#bounded-失败诊断)。

## 必读规范

- `docs/concepts/addp数据安全与隐私保护体系图.md`
- `docs/spec/addp数据安全与隐私保护实现规范.md`
- `docs/spec/addp-API设计规范.md`
- `docs/spec/addp-Swagger集成指南.md`

普通账号资源组合筛选 T4 复用现有 Console 登录与 `security-mysql-owner-protection` 浏览器流程：使用同一普通 User 的正式 AuthContext，逐项核对名称、引擎、生命周期状态及列表范围的请求参数、返回成员、分页总数和实际表格。覆盖正确组合、错误引擎、保护中与已停止保护状态的空交集、百分号字面匹配、范围切换及重置恢复；当前四出口回执、有效期和页面截止时间同时核对。筛选阶段仅允许 Security GET，不创建或修改纳管、策略、授权和角色。跨模块整页导航后，验收 API 必须从本次浏览器成功业务响应的 Authorization 绑定当前会话，并重新核对同一 User、Tenant 和完整权限集合；禁止继续使用导航前捕获的旧令牌，也不回退准备身份。新增三张筛选截图，浏览器报告升级为 v4、场景报告升级为 v12，严格校验新增字段；既有客户检索、预览、CSV、Monitor、银行卡和停机回归保持完整；沿现有前端、Online runner 及 Hosted 入口发现，1200 秒总预算不变。普通账号组合筛选 T4 结论须以完整报告及截图的独立核对为依据，真实结果见下文记录。

## 数据库启动所有权

本模块 schema 迁移仅由 Backend 执行，Worker 只读校验成功提交的 schema 版本。Backend 多实例通过模块级数据库锁协调。开发脚本和 Compose 在所属 Backend 就绪后启动 Worker。结构或启动迁移变化须递增模块 `SchemaVersion`。共享规则见[开发服务生命周期与构建身份规范](../docs/spec/addp开发服务生命周期与构建身份规范.md)。

结构化投影启动补齐只处理 `enrolling` 和 `active`，先锁定并核验 Enrollment 生命周期，再解析 Owner 投影。已解除的投影保留作审计，升级时不得为已解除资源补建 Graph 投影或恢复保护。既有期限回填取原 Owner 最早截止时间，保留各投影原日期、修订与 feed 位置，重复运行不延期、不改变资源版本。旧协议转换、重放和初始化以[现行 Projection v5 契约](../docs/spec/addp数据安全与隐私保护实现规范.md#八protection-projection-v5)为准。期限回填由 SQLite 与 `make test-security-postgres` 覆盖，启动补齐另有 Security Go 与 PostgreSQL 生命周期回归。

## 缓存、角色资格与文件交付验收

端点响应以[安全实现规范](../docs/spec/addp数据安全与隐私保护实现规范.md#711-默认方式与角色可选方式)为准。Manager 预览、Service 结构化查询以及 Manager／Develop 用户导出创建、状态和文件在业务 Handler 内返回单一 `Cache-Control: no-store`，涵盖成功和业务拒绝。Gateway 或认证中间件在 Handler 前拦截的响应，以及瓦片、普通文件、派生缓存，分别按各自契约认定。

<a id="service-sql-补充记录与-graph-消费者"></a>

## Service 与 Graph 消费边界

Service 的角色选择与首败见[SQL 资格生命周期](../docs/spec/testing/evidence/Security保护策略与交付验收.md#sql-资格生命周期-hosted-的首败)。

### Graph 投影消费边界

固定 `addp-graph` 只消费 `graph` 投影和确认 cursor，纳入安装及解除屏障。启动事务补齐未 released 资源和 releasing 的解除变化。Graph 领域读取复用 Common 对显式 graph leaf 的门禁，命中纳管则拒绝。Graph 不提供属性脱敏、Policy 或原值豁免，源数据授权归 System。消费者集合以 `protection_owner_contract.go` 为准。验证沿 Graph／Security／System Go、Security PostgreSQL、System migration 与 Common Neo4j／FalkorDB 门禁。Graph 的实际验收由独立场景认定。[Owner 确认规则](../docs/spec/addp数据安全与隐私保护实现规范.md#九投影变化流与-owner-确认) · [Graph 保护场景](../docs/spec/testing/scenarios/数据保护.md#graph-protection)

## 执行身份约束的角色事实接口（2026-10-22）

用户确认默认保护不随角色叠加改变，角色仅增加可选方式资格后，已补齐异步执行所需的 System/Common 前置接口：`POST /api/v1/system/execution-authorizations/{id}/subject-roles`。仅同 Tenant 的 Develop/Transfer Owner 可按真实 running execution、授权 ID、attempt 和 lease 核验真实 User 发起人的当前角色；Develop→DuckDB 仍由 Develop 读取，Runtime、其他 Owner、错误 Tenant/主体/成员/版本、失效授权或租约拒绝。Orchestrator 子执行核对父来源；响应只含绑定引用、有效角色键并集、观察时间和上界期限，不返回权限清单、连接或登录 Token，不写业务配置或历史。无功能 Permission 的角色仍参与资格集合；新角色触发 IAM 版本变化时旧执行授权仍拒绝，重新建立当前授权后才读取新集合。原始数据读取与原值审批规则不变，不以本接口授予新的数据效果。

规范见 `docs/spec/addp授权上下文规范.md`“执行发起人的当前角色核验”和数据安全实现规范 7.1.1。实现为 System `execution_subject_roles.go`、API adapter 与 Common `system_execution_subject_roles.go`；沿用现有执行授权权限，无新增迁移、角色权限分配或通用角色枚举 API。角色选项控制面、投影编译、保存查询/服务/传输的选择引用与四出口执行/界面尚未接入；本项不能记为角色脱敏功能完成。

## 2026-10-22 角色可选方式控制面与 Projection v5

### 选项发布与当前资格

- **Security 控制面。** `role_options` 与默认效果同属一个 ProtectionPolicy 不可变修订。新选项由 Security 分配 UUID，更新只能复用当前修订的选项身份。撤销保留审计，发布侧移除失效选项。多个当前有效角色提供可用选项的并集。无显式选择时使用默认策略，选项限定为基线许可且类型匹配的内置掩码，不能绕过 `suppress`／`deny`。选项不授予原值访问。投影引用绑定策略、策略修订、评估修订和选项身份，失效时明确拒绝。[默认方式与角色可选方式](../docs/spec/addp数据安全与隐私保护实现规范.md#711-默认方式与角色可选方式)
- **资格来源。** 同步操作以当前第一方 Tenant User 自查获知完整有效 Role Key，包括无功能 Permission 的业务角色。后台执行由所属 Owner 按本次 EA、execution、attempt 和 lease 核验发起人；Worker、Runtime、创建人和发布人的角色均不可代替。角色事实只用于当前选择，不扩大源许可、原值授权或执行效果。[本人自查](../docs/spec/addp授权上下文规范.md#本人当前角色自查) · [执行发起人核验](../docs/spec/addp授权上下文规范.md#执行发起人的当前角色核验)
- **控制面界面。** 角色候选来自现有租户角色目录，沿用 `iam.tenant_role.read`，只显示可分配给 User 的角色。缺权限或目录失败时可保留或显式移除既有选项，禁止新增或以空目录覆盖配置。修订历史保留选项身份和参数，版本冲突沿原显式重新加载。内置角色译名由共享前端维护，自定义名称保持输入。

### v5 迁移与就绪

运行时只接受 `addp.protection_projection/v5`。Security 从可信 Enrollment 前像迁移中央投影与历史变化，保留发布序号。消费端由 `005_projection_role_options_v5` 清除旧缓存及完整 checkpoint，再完成重放。最初只清 cursor 会留下 `initialized=true` 并提前就绪，修复后通过 SQLite 与真实 PostgreSQL 回归。该次 Security 和 Transfer 启动 schema 均升至 6，确保已运行旧 schema 的 Transfer 也执行共享迁移；这是迁移发生时的版本。回放期间的拒绝及完整确认见[Projection v5](../docs/spec/addp数据安全与隐私保护实现规范.md#八protection-projection-v5)与[Owner 确认](../docs/spec/addp数据安全与隐私保护实现规范.md#九投影变化流与-owner-确认)。

### Develop 保存、执行与历史

候选限当前用户显式选择的来源。查询保存精确字段和选项修订，保存（含仅改名称）、后台执行及当次交付均核验当前资格和已证明来源，过期、撤销、修订变化或选择未消费均明确拒绝。所选实时输出与默认历史由同一次 PreparedQuery 分别形成；有界暂存逐字段剥离失效原值，CAS 与分版计时防止旧观察恢复原值或延长留存。独立导出按自身选择和交付规则执行。各 Owner 的具体支持范围及限制见[正式角色方式契约](../docs/spec/addp数据安全与隐私保护实现规范.md#711-默认方式与角色可选方式)与[Develop 角色选择及独立导出](../develop/CLAUDE.md#角色选择与独立导出)。

### 前端请求归属与交付

Service 新拒绝必须清旧行，迟到成功或失败不能覆盖提示。Manager 预览与全量导出按资源和子项隔离，Develop 切换任务或原值到期应清理旧内容，取消前端观测不证明后端终止。Transfer 角色候选按来源请求序号隔离。

[前端门禁与实际 Job](../docs/spec/testing/evidence/数据保护与执行血缘历史证据.md#导出在途归属的前端门禁)覆盖 `8a0682d92`、`f92420a13` 和 `0d1da0e2f` 对应范围。Transfer Job 131661059381 通过，整体 Run 未成功。受控页面不补足真实在途撤权。[各模块反例与修复](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/security/CLAUDE.md#L569-L609)

## 分版本验证索引

当前约束见[必读规范](#必读规范)。按下列主题查看固定版本的实测范围、首败、复验与清理。

<a id="缓存角色资格与文件交付"></a>[缓存、角色资格与文件交付](../docs/spec/testing/evidence/Security保护策略与交付验收.md#缓存角色资格与文件交付)

- <a id="缓存响应的本机核验"></a>[缓存响应的本机核验](../docs/spec/testing/evidence/Security保护策略与交付验收.md#缓存响应的本机核验)
- <a id="方式撤销资格撤销与自然到期"></a>[方式撤销、资格撤销与自然到期](../docs/spec/testing/evidence/Security保护策略与交付验收.md#方式撤销资格撤销与自然到期)
- <a id="导出错误提示与旧文件的实际边界"></a>[导出错误提示与旧文件的实际边界](../docs/spec/testing/evidence/Security保护策略与交付验收.md#导出错误提示与旧文件的实际边界)

<a id="service-sql-与资格生命周期"></a>[Service SQL 与资格生命周期](../docs/spec/testing/evidence/Security保护策略与交付验收.md#service-sql-与资格生命周期)

- <a id="service-sql-角色方式与本机证据"></a>[Service SQL 角色方式与本机证据](../docs/spec/testing/evidence/Security保护策略与交付验收.md#service-sql-角色方式与本机证据)
- <a id="sql-资格生命周期-hosted-的首败"></a>[SQL 资格生命周期 Hosted 的首败](../docs/spec/testing/evidence/Security保护策略与交付验收.md#sql-资格生命周期-hosted-的首败)

<a id="早期保护验收结论与缺口"></a>[早期保护验收结论与缺口](../docs/spec/testing/evidence/Security保护策略与交付验收.md#早期保护验收结论与缺口)

- <a id="资源筛选银行卡识别与有效期"></a>[资源筛选、银行卡识别与有效期](../docs/spec/testing/evidence/Security保护策略与交付验收.md#资源筛选银行卡识别与有效期)
- <a id="原值访问与-develop-历史"></a>[原值访问与 Develop 历史](../docs/spec/testing/evidence/Security保护策略与交付验收.md#原值访问与-develop-历史)
- <a id="字段策略拒绝阶段与页面证据"></a>[字段策略、拒绝阶段与页面证据](../docs/spec/testing/evidence/Security保护策略与交付验收.md#字段策略拒绝阶段与页面证据)
- <a id="sql-输出保护与派生血缘"></a>[SQL 输出保护与派生血缘](../docs/spec/testing/evidence/Security保护策略与交付验收.md#sql-输出保护与派生血缘)
- <a id="四出口逐原因矩阵与结构漂移"></a>[四出口逐原因矩阵与结构漂移](../docs/spec/testing/evidence/Security保护策略与交付验收.md#四出口逐原因矩阵与结构漂移)

<a id="角色事实与可选方式的验证"></a>[角色事实与可选方式的验证](../docs/spec/testing/evidence/Security保护策略与交付验收.md#角色事实与可选方式的验证)

- <a id="实际验收与未覆盖项"></a>[实际验收与未覆盖项](../docs/spec/testing/evidence/Security保护策略与交付验收.md#实际验收与未覆盖项)
- <a id="同期独立集成验收"></a>[同期独立集成验收](../docs/spec/testing/evidence/Security保护策略与交付验收.md#同期独立集成验收)
- <a id="transfer-角色选择接入前的原生字段保护基础2026-10-23"></a>[Transfer 角色选择接入前的原生字段保护基础（2026-10-23）](../docs/spec/testing/evidence/Security保护策略与交付验收.md#transfer-角色选择接入前的原生字段保护基础2026-10-23)
- <a id="transfer-角色选择与-develop-全量导出接入2026-10-23"></a>[Transfer 角色选择与 Develop 全量导出接入（2026-10-23）](../docs/spec/testing/evidence/Security保护策略与交付验收.md#transfer-角色选择与-develop-全量导出接入2026-10-23)
- <a id="同租户会话隔离"></a><a id="本机真实-csv-与撤销交付"></a><a id="独立原生-transfer-与目标建表"></a><a id="mysql-查询全量导出与能力提示2026-10-23"></a>[MySQL 查询全量导出与能力提示（2026-10-23）](../docs/spec/testing/evidence/Security保护策略与交付验收.md#mysql-查询全量导出与能力提示2026-10-23)

<a id="导出文件保护变更失效2026-10-27"></a>[导出文件保护变更失效（2026-10-27）](../docs/spec/testing/evidence/Security保护策略与交付验收.md#导出文件保护变更失效2026-10-27)

- <a id="默认导出失效矩阵接入隔离套件2026-10-28"></a><a id="默认导出保护变更的本地实际-csv-收口2026-10-28"></a>[默认导出保护变更的本地实际 CSV 收口（2026-10-28）](../docs/spec/testing/evidence/Security保护策略与交付验收.md#默认导出保护变更的本地实际-csv-收口2026-10-28)
- <a id="保护算法摘要与已有资源定位2026-10-28"></a>[保护算法摘要与已有资源定位（2026-10-28）](../docs/spec/testing/evidence/Security保护策略与交付验收.md#保护算法摘要与已有资源定位2026-10-28)
- <a id="字段保护方式分层展示2026-11-02"></a>[字段保护方式分层展示（2026-11-02）](../docs/spec/testing/evidence/Security保护策略与交付验收.md#字段保护方式分层展示2026-11-02)
- <a id="transfer-postgresql-两表-join-脱敏落盘2026-11-06"></a>[Transfer PostgreSQL 两表 JOIN 脱敏落盘（2026-11-06）](../docs/spec/testing/evidence/Security保护策略与交付验收.md#transfer-postgresql-两表-join-脱敏落盘2026-11-06)
- <a id="hosted-三项精确读取权临时前提2026-11-07"></a><a id="v44-develop-查询几何契约夹具修正2026-11-08"></a><a id="v44-hosted-前置元数据可见性阻塞2026-11-07"></a><a id="v44-metadata-only-与字段检索断言冲突2026-11-07"></a><a id="v44-sql角色服务空参数数组修正2026-11-08"></a><a id="v44-三项元数据查看许可夹具适配2026-11-07"></a><a id="v44-业务报告与清理令牌到期2026-11-08"></a><a id="v44-六项许可实测与未就绪探针扫描前提2026-11-07"></a><a id="v44-精确3afbae复验总超时2026-11-08预算方案待确认"></a><a id="v44-重启构建身份与-swagger-工具版本2026-11-08"></a><a id="v44-预算与安全阶段诊断2026-11-08"></a><a id="v44-完整-hosted-验收与清理闭环2026-11-08"></a>[v44 完整 Hosted 验收与清理闭环（2026-11-08）](../docs/spec/testing/evidence/Security保护策略与交付验收.md#v44-完整-hosted-验收与清理闭环2026-11-08)
- <a id="service-7-本地输出与停用收尾2026-11-08"></a><a id="service-五类已有-http-拒绝的文案断言2026-11-08"></a><a id="service-具体保护原因的解释接入2026-11-08"></a>[Service 具体保护原因的解释接入（2026-11-08）](../docs/spec/testing/evidence/Security保护策略与交付验收.md#service-具体保护原因的解释接入2026-11-08)
- <a id="service-五类具体原因与建议的-hosted-闭环2026-11-08"></a><a id="service-提示修复的-v44v9-hosted-闭环2026-11-08"></a>[Service 提示修复的 v44/v9 Hosted 闭环（2026-11-08）](../docs/spec/testing/evidence/Security保护策略与交付验收.md#service-提示修复的-v44v9-hosted-闭环2026-11-08)
- <a id="service-中文到期页面的隔离验收接入2026-11-08尚待-hosted"></a><a id="v10-第三轮浏览器语言头失败2026-11-09"></a><a id="v10-第二轮准备失败与源许可观察消费者修正2026-11-09"></a><a id="v10-语言头修复后的-hosted-构建中断2026-11-10"></a><a id="v10-首轮准备失败与检索续查消费者修正2026-11-09"></a><a id="检索续查修复的自然-ci-证据2026-11-09"></a><a id="v44v10-中英文保护到期和恢复-hosted-验收2026-11-10"></a>[v44/v10 中英文保护到期和恢复 Hosted 验收（2026-11-10）](../docs/spec/testing/evidence/Security保护策略与交付验收.md#v44v10-中英文保护到期和恢复-hosted-验收2026-11-10)
- <a id="postgresql-单表分组输出重写2026-11-11"></a>[PostgreSQL 单表分组输出重写（2026-11-11）](../docs/spec/testing/evidence/Security保护策略与交付验收.md#postgresql-单表分组输出重写2026-11-11)
- <a id="postgresql-分组查询本地-develop导出验收2026-11-11"></a>[PostgreSQL 分组查询本地 Develop／导出验收（2026-11-11）](../docs/spec/testing/evidence/Security保护策略与交付验收.md#postgresql-分组查询本地-develop导出验收2026-11-11)
- <a id="postgresql-分组-sql-本地-service-发布与分页验收2026-11-11"></a>[PostgreSQL 分组 SQL 本地 Service 发布与分页验收（2026-11-11）](../docs/spec/testing/evidence/Security保护策略与交付验收.md#postgresql-分组-sql-本地-service-发布与分页验收2026-11-11)
- <a id="transfer-分组任务本地准备期-meta-可见性阻塞2026-11-11"></a>[Transfer 分组任务本地准备期 Meta 可见性阻塞（2026-11-11）](../docs/spec/testing/evidence/Security保护策略与交付验收.md#transfer-分组任务本地准备期-meta-可见性阻塞2026-11-11)
- <a id="postgresql-分组-transfer-独立任务本地验收2026-11-11"></a>[PostgreSQL 分组 Transfer 独立任务本地验收（2026-11-11）](../docs/spec/testing/evidence/Security保护策略与交付验收.md#postgresql-分组-transfer-独立任务本地验收2026-11-11)
- <a id="2664-精确候选的-linux-platform-自然门禁2026-11-12非-hosted"></a><a id="v45-postgresql-分组三出口隔离接入2026-11-11hosted-未运行"></a><a id="v45-分组首失败与-v46-当次历史消费者修正2026-11-11"></a><a id="v45-完整标准门禁补证2026-11-11t4-待回传"></a><a id="v46-分组-transfer-主动恢复的-put-前提缺口2026-11-12"></a><a id="v46-分组所选-transfer-的签发前提缺口2026-11-12hosted-首失败保留"></a><a id="v46-唯一复验的外部-dns-准备失败2026-11-12-审计"></a><a id="v46-精确修复候选-linux-标准门禁2026-11-11非-hosted"></a><a id="v46v10-分组与角色保护-hosted-闭环2026-11-13"></a>[v46/v10 分组与角色保护 Hosted 闭环（2026-11-13）](../docs/spec/testing/evidence/Security保护策略与交付验收.md#v46v10-分组与角色保护-hosted-闭环2026-11-13)
- <a id="8a068-自然前端门禁闭环2026-11-13"></a><a id="develop-导出切换与共享取消交付修正2026-11-12"></a><a id="develop-查询切换的旧提交归属修正2026-11-12"></a><a id="f924-manager-自然前端证据2026-11-13"></a><a id="manager-全量导出归属修正2026-11-13"></a><a id="manager-预览归属核对与-develop-原值截止修正2026-11-12"></a><a id="owner-投影存储修正的-linux-完整-postgresql-自然门禁2026-11-12"></a><a id="service-保护拒绝后旧响应回流修正2026-11-12独立t1t3"></a><a id="transfer-角色候选来源归属核查2026-11-13"></a><a id="owner-投影存储首次并发初始化的目录读取修正2026-11-12t2"></a>[Owner 投影存储首次并发初始化的目录读取修正（2026-11-12，T2）](../docs/spec/testing/evidence/Security保护策略与交付验收.md#owner-投影存储首次并发初始化的目录读取修正2026-11-12t2)
