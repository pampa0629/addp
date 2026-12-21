# Security 发现与策略治理

[返回数据安全与隐私保护实现规范](addp数据安全与隐私保护实现规范.md#六敏感发现执行)

## 六、敏感发现执行

Detector 采用平台版本化只读 `DetectorCapability` 与 Tenant 显式绑定。能力展示适用类型、证据、方法、隐私及局限，新算法须补无原值的确定性证据。每 Tenant 每能力最多一份绑定本 Tenant SensitiveDataType 的 Detector，必填 `confidence_threshold`。仅启用且适用的绑定参与发现。

新建、改绑、启停或删除时，对本 Tenant enrolling／active 目标触发有界重新发现。pending 复用并读取已提交配置，命中任一 running 则写入 409。不全扫 Meta，不保存租户可执行表达式。

**字段元数据检测。** 只核表／集合的 string 字段。取结构路径末级，无路径则按 `__` 取物理名末级，去下划线、连字符、空格后转小写并精确匹配。`component_key` 保留真实物理键。仅产 Finding，不读业务值，保护由[唯一编译器](#七findingassessment-与唯一策略编译器)裁决。

| 能力 | 匹配与限制 |
| --- | --- |
| `addp.detector.phone_metadata/v2` | 平台内置手机号别名集合。 |
| `addp.detector.email_metadata/v1` | `email`、`emailaddress`、`邮箱`、`电子邮箱`；不校验邮箱格式。 |
| `addp.detector.identity_document_number_metadata/v1` | `idcard`、`idcardno`、`idcardnumber`、`identitycard`、`identitycardno`、`identitycardnumber`、`identitydocumentno`、`identitydocumentnumber`、`nationalid`、`nationalidno`、`nationalidnumber`、`身份证`、`身份证号`、`身份证号码`、`身份证件号`、`身份证件号码`。排除 `id`、`user_id`、普通 `certificate_no` 及附加业务后缀。通用 `addp.mask.keep_prefix_suffix/v2` 可按实际长度遮盖；不核验号码、地区码、出生日期、校验位或持有人。 |
| `addp.detector.bank_card_number_metadata/v1` | bankcard、bankcardno、bankcardnumber、creditcardno、creditcardnumber、银行卡、银行卡号、银行卡号码、信用卡号、信用卡号码。排除 account、bankaccount、card、cardid、普通编号及附加业务后缀；不核验业务号码、卡种或校验位。 |

**文档检测。** `addp.detector.phone_document/v1` 只在[受控正文文本](#文档正文受控样本)中寻找独立连续的 11 位 ASCII 数字。

- **身份与采样。** 显式纳管进入 `enrolling` 后可发现。Worker 用 `addp-security` Tenant Service Access Token 读取精确技术事实。优先结构元数据。缺证且原 User 有源读取权时，经 EA 绑定 execution、Tenant、目标、read 和期限读取有界样本，原值只留本次 Worker 内存。
- **证据与租约。** Finding 保存规则、置信度、样本数、格式符合数、检测器版本及不可逆摘要。字段检测另存语义末级名、规范名与命中别名。解释附能力及局限。租约过期未达 `max_attempts` 时原执行回 pending，达上限用无原值的稳定码结束。
- **最近成功摘要。** `status=not_completed|completed` 与 `finding_count`、`pending_review_count`、`reviewed_count` 取 Finding 及初审聚合。零命中仍 enrolling deny，无空 Assessment 或 allow，退出走[零命中确认][doc1]。
- **显式重新发现。** 核 Enrollment version，只在 enrolling／active 可提交。已有 pending／running 返回 `409 protection_discovery_execution_in_progress`，关闭确认并刷新；成功返回 `enrollment_version`。版本冲突保留意图，显式重读后再提交。

**质量摘要。** 识别质量摘要必须直接聚合现有事实，不新增统计表或异步双写。`current_finding_count` 与 `awaiting_review_count` 只取状态非 `released` Enrollment 的 `latest_discovery_execution_id + latest_source_snapshot_hash`；人工复核质量样本按 `{enrollment_id, component_key, detector_version}` 只取最新 review，分别统计 `confirm|adjust|reject`。确认属于敏感数据的比率为 `(confirm + adjust) / reviewed_sample_count`，分母为零时返回 `null`，不得显示伪造的 `0%`。
来源为 `manual` 的 Assessment 当前修订分别统计 `sensitive` 与 `not_sensitive`，只表达当前人工补充及已撤销数量。该数据可以按 SensitiveDataType 过滤，但不得分摊到 Detector、宣称为已证明漏检或据此自动修改检测配置。

`GET /api/v1/meta/runtime/data-items/{fingerprint}/security-facts` 限 `addp-security` Tenant Service 与不可委派、不可租户定制的 `meta.security_facts.read`。只按原 fingerprint 单项读取 `addp.data_item_security_facts/v1`：身份、item 类型、字段路径／名／注释／类型、观察时间及 Common `TableSchemaSnapshotHash`。无字段文档的 source_snapshot_hash 为空。不接受自报 Tenant，不列举／订阅或返回原值、正文、预览、连接及全 attributes。

### 文档正文受控样本

仅显式 Enrollment 的 Security Worker 可按精确 fingerprint 调用 Meta runtime sample，沿用发现执行的授权绑定。Meta 以 Owner 身份临时打开源文档，按固定上限抽取正文，禁止回读 `plain_text_preview`。

文本只留有界内存，不写 Meta attributes 或 Assessment。文档证据限组件、规则、命中数和由规范化文本＋truncated 生成的哈希。仅此哈希用于文档 active 投影。[Manager 文档全文索引](Security投影同步与出口执行.md#manager-文档全文索引)。

## 七、Finding、Assessment 与唯一策略编译器

- **候选。** Finding 由 `latest_discovery_execution_id` 与 `latest_source_snapshot_hash` 定位。配置可在同源快照上另起执行。当前 Detector 达阈值且有有效默认基线才编译临时保护；缺证保持 enrolling deny。Finding 不自动成为 Assessment。
- **查询与初审。** `GET /findings` 可按 enrollment_id、source_snapshot_hash、discovery_execution_id 精确查，分页附初审。`GET /findings?snapshot_scope=current&review_state=pending` 选未退出目标最近成功发现的未初审项，两项默认 all，另支持敏感类型及精确 detector_version。返回目标快照，无指纹或原值。每 Finding 只允许一次不可变初审，重复 409。reject 只记 review，confirm 继承类型与默认等级，adjust 显式选类型和等级，后二者在同一 `{tenant, enrollment, component_key}` Assessment 追加修订。
- **人工与正式修订。** Backend 走 Meta 精确事实，仅人工补充没有 Assessment 的组件。提交 component_key、Enrollment version、类型、等级和依据，重核 Tenant、组件与结构。聚合持当前 revision、version 和审计，修订冻结 `source_kind=finding|manual`、`conclusion=sensitive|not_sensitive`、可选 Finding／review、定义、依据、结构快照 Hash 及组件结构，排除样本。调整通过 `POST /assessments/{id}/revisions` 追加有效基线组合，撤销用 `DELETE /assessments/{id}` 追加 not_sensitive，重新认定仍用原聚合。两种写入均需版本和依据，无重复初审、人工重复指定或 PUT 覆盖。
- **详情与冲突。** 调整后刷新 Assessment、Policy 和同步。版本冲突保留输入，显式放弃后 `GET /assessments/{id}`；撤销遇已 not_sensitive 则关闭，否则清旧依据再确认。详情按需倒序展示修订、当前标记、来源、结论、冻结定义、依据、操作者和时间。列表不附完整历史，定义改名不回写历史。
- **编译。** 同一目标、组件、Owner、动作取临时与正式结论中更严格者。无有效结论时移除字段规则，最后一条移除则转 enrolling deny。

同批 Finding 的只读 `explanation` 沿编译器返回：

| 字段 | 口径 |
| --- | --- |
| `capability`、`automatic_adoption_threshold` | 原检测能力与当前 Tenant 阈值。置信度仍取不可变 Finding。 |
| `decision_state`、`governance_source` | automatic 须达阈值且基线有效，formal 须有 sensitive 修订。revoked 为当前 not_sensitive，superseded 为历史修订已替换。awaiting_review、detector_inactive、baseline_missing、rejected 解释缺规则原因，缺基线仍保留 detector_default／assessment 来源。 |
| `effective_*_id`、`baseline`、`assessment_id` | 取同一编译依据。结构匹配才返回正式 Assessment ID，含 revoked，无记录或冲突时省略。界面仅凭该 ID 继续治理。 |
| `outlets` | 组件当前已发布的 Owner 状态、确认、action／effect／algorithm，无字段规则时 rules 为空。 |

解释不持久化或改 checksum，不含原值、样本、连接或完整投影。

各 Owner 可分别安装 active，未适配的形态仍拒绝。整体生效见[五方屏障][doc1]，具体输出见[本地执行](Security投影同步与出口执行.md#十owner-本地执行契约)。

第一阶段保护效果严格度固定为：

```text
deny > suppress > mask > allow
```

默认只准 deny／suppress／mask。allow 仅表示审批的主体级临时授权不额外变换，Owner 源权限和功能仍独立。

### 7.1 ProtectionPolicy 首期语义

Policy 以 `tenant + assessment_id + consumer_owner + action` 唯一，只可收紧正式 Assessment 的基线。可编辑动作是 manager/preview、develop/query、service/service_execute、transfer/export。界面取 `GET /protection-policies` 的 supported_scopes。manager/profile 派生，正文与 graph_read 无独立字段 Policy。

仅可选 mask／suppress／deny，异常值同样不得放宽。算法与参数受基线许可，掩码、固定值和 SM3 不跨算法比较。前后掩码不得超基线上限，默认非掩码时不许可。基线收紧或移除许可导致旧 Policy 失配，执行新基线并保留历史。

聚合保存 version 与当前修订。创建、更新、`DELETE` 撤销均追加不可变修订，同事务只重编相关 Owner；撤销带版本和原因，状态 revoked。缺有效 Policy 继续按 Assessment 和基线保护。冲突保留效果与依据，显式放弃后重读 Policy、Assessment 和基线，更新重算选项，撤销遇失效关闭，否则重填依据。不自动合并或重试。

`GET /protection-policies/{id}` 按 `security.policy.read` 返回含已撤销修订的效果、参数、异常规则、动作、操作者、时间、依据。关页或切换目标丢弃迟到响应。

### 7.1.1 默认方式与角色可选方式

默认按[基线与策略](#71-protectionpolicy-首期语义)保护。角色选项与默认共用修订和编译器，候选取有效 Tenant Role Assignment 的 Role Key 并集。只允许满足字段类型、Assessment、基线和异常值限制的内置 mask，不绕过 suppress／deny，也不替代原值豁免。没有选择时不查询角色，不从角色名、顺序、客户端列表、管理员或创建者身份推导。

`role_options` 必须提交完整集合，每字段最多 32 项。每项含 `id/name/role_keys/decision`，名称 1–100 字符，Role Key 去重排序且最多 32 个。只能复用当前修订的 ID，新项空 ID 由服务端分配，移除后不复活。v5 仅向四个字段出口发布合格项，并带 `policy_id`、`policy_revision`、`assessment_revision` 和 option ID。

保存与执行同时核对精确源字段、Tenant、动作及 `{policy_id, policy_revision, assessment_revision, option_id}`，并重核当前可信角色与期限。别名、副本须有血缘证明。选项、角色或结构失效分别拒绝，不静默回落。Security 负责编译，Owner 负责使用者及 execution／attempt／lease，Common 负责解析和执行。定时、委托、匿名及应用 AK/SK 尚未接入。[发起人的当前角色核验](addp授权上下文规范.md#执行发起人的当前角色核验)

共享选择器只展示默认、候选、已选和失效原因，不增加查询步骤、复制 IAM 或逐次远查 Security。

| Owner | 可选方式的独有边界 |
| --- | --- |
| Develop | `content.protection_choices` 与 `content.export_protection_choices` 分属 query／export。每个 target＋component_key 至多一项，不收算法、参数、角色或原值效果。保存须复核来源，PreparedQuery 的 ReadSet／OutputLineage 必须消费全部选择，Notebook 排除。 |
| Transfer | `config.source.protection_choices` 仅用于第一方 User 的 bounded／snapshot／native table，含同计划查询源。候选和保存核精确 DataItem、本人角色及 export，改源、范围或模式不得丢旧选择，其他形态拒绝。 |
| Service | `data_config.protection_choices` 只收 FieldRoleChoice，按管理／消费版本更新。支持精确 Meta 快照的单表、直接列／别名单表 SQL 和同库两个 PG 普通表的显式 JOIN ON。双表须证完整读集、血缘和唯一输出，视图、CTE、集合、通配符、计算及其他多源拒绝。仅版本与 `status=inactive` 的纯停用可保留旧选择。启用、编辑和 REST／CSV／GeoJSON／Features 仍核本人。 |
| Graph | 只提供资源级 `graph_read`，不提供字段 Policy 或原值豁免。 |

手动角色 Transfer 和 Develop 的 bounded/snapshot 导出由当前 User 为精确 UUID 签 `audience=transfer` EA，要求 `system.execution_authorization.create`、`transfer.task.execute` 及效果资格。导出先核选择，EA 写入请求摘要，Worker 按原 execution／attempt／lease 逐批核角色和投影。未纳管、字段缺失、动作错配、资格到期或换版均拒绝。`PrepareTableProtection` 复用查询选项解析。

Develop BFF 转发 User Bearer，Get/Open 复核本人，只保存 locator 与选项。角色 Blob 下载须可信 User Bearer 和完整角色事实，拒绝 Resource Ticket、URL 令牌。查询、导出和历史分别裁决。

默认及角色出口在 Transfer 私有 execution metadata 中保存完整 DataItem／同计划 ReadSet、export 投影、修订和期限，并持 checkpoint 锁。源未知、未就绪或缺记录拒绝。安装事务中的 upsert／release 使旧记录失效，自然到期仍拒绝且不影响其他 Tenant、目标或 Owner。记录不授源权限、角色或原值权限。

Manager／Develop 通过受限 Transfer result 复核状态和下载。缺记录或失效返回 `409 export_protection_changed`，其他原因保持原错误分类。成功审计保留，旧文件按暂存规则清理，重新导出另建 execution，已发送字节不可收回。Develop 完整工作流表格导出必须使用已绑定来源身份，任一来源受保护即整表拒绝，不按结果列名猜血缘或借用 Develop query 投影。

Manager 预览 JSON、Service 结构化 JSON／CSV／GeoJSON、Manager／Develop 导出会话和文件下载在写响应前统一设置 `Cache-Control: no-store`，保留原状态码和身份检查。Gateway、认证中间件提前返回、专用瓦片／派生缓存及已下载副本不在本规则范围。

同一 SQL 的选中字段由同一中间值生成所选掩码和默认历史，不重跑、二次脱敏或借用原值授权。仅有界缓存保存已选脱敏值及引用，其他字段按[当次原值规则](Security投影同步与出口执行.md#102-develop-当次原值结果与脱敏历史)复核。表单通过 System `GET /tenant/roles` 和共享角色名称解析，缺权或失败保留原配置并禁止新增。

历史 Policy 空选项列表示无选项，中央保留发布序号。[消费迁移](Security投影同步与出口执行.md#九投影变化流与-owner-确认)。`make test-common-postgres COMMON_POSTGRES_TEST_ARGS="--test projection-store"` 核同构、迁移、租户边界及拒绝，完整 PG 门禁仍须运行。各出口分别核角色并集、默认独立、期限、保存、撤权、换版、别名／副本、交付和历史；协议、Swagger、Go、前端及正式 HTTP／浏览器 T4 分层取证。用途约束和双人复核仍属后续范围，不得借 ProtectionPolicy 或 ProtectionExemption API 伪装实现。

### 7.2 ProtectionAccessRequest 与 ProtectionExemption

当前用户从实际出口申请，由 Security 异人审批形成 Exemption。绑定键为：

```text
tenant + assessment_id + consumer_owner + action + subject_type + subject_id
```

1. **申请及防重。** 主体取可信 AuthContext，须为本人及当前 sensitive 修订。`scopes` 限 manager/preview、develop/query 或两者，旧记录迁为原出口单元素集合。字段及定义取修订，无自报身份或路径。事务先固化过期 pending，同人同字段最多一个 pending，当前有效授权阻止重申，重复或未知出口整单拒绝。expired／rejected 停轮询，可重申。
2. **审批与发布。** 异人审批，必填依据，批准截止取申请截止、资源期限和 30 天上限的最早值。全部 scopes 同事务创建／重新激活唯一 Exemption、追加修订并发布。冻结 source_request_id、assessment_revision、主体、expires_at、依据、审批人与状态，驳回不发。执行按[本地保护](Security投影同步与出口执行.md#请求准入与实际输出)复核，授权失效只回落默认。
3. **审批视图。** 状态为 `pending|approved|rejected|expired`。`scope=pending|history` 必填，服务端按 `requested_expires_at` 将过期未决项归入历史。历史含双方身份、申请截止、决策时间及依据，无决策的过期项无审批人或意见。身份 `{type,id,display_name}` 由 System 在申请和决策时冻结。仅批准带 authorizations[]，每出口含 consumer_owner、action、exemption_id、`authorization_state=active|expired|revoked|superseded` 及原截止。任一出口匹配后分页，申请只计一次。enrollment_id 导航详情和撤销。
4. **等待安装。** 单一快照核投影、申请、Assessment、授权和回执。`projection_acknowledged` 仅在 Tenant／Owner 序号覆盖当前发布时为真。Manager 从待审批／同步转已确认才自动刷新；到期或失效停等。实际交付仍查本地。
5. **冲突与撤销。** 撤销在正式详情提交依据。冲突保留动作与输入，禁旧提交，显式放弃后重读。撤销若最新 effective_state 非 active 则关闭；审批重读 `GET /protection-access-requests/{id}`，仍 pending 且有资格才可重填依据。否则关闭刷新，protection_access_request_expired 直接关闭。不自动合并或重试。

授权列表、详情及撤销返回同 Tenant Assessment 的 component_key。卡片只需 `security.protection_exemption.read`，不读取完整治理详情。

### 7.3 保护定义变化的影响传播

Security 按下表定位受影响 Enrollment 并调用唯一投影编译器。基线写入、变更及删除均与所需重编译同事务提交。

| 变化 | 受影响范围 | 编译行为 |
| --- | --- | --- |
| ProtectionBaseline 创建 | 新类型与等级已有 Finding 或正式 Assessment 的 Enrollment | 发布对应新投影 |
| 完整更新、启停或改绑基线 | 新旧绑定范围的并集 | 初始等级对应的基线不得停用或改绑 |
| 删除基线 | 删除前绑定范围 | 携带资源 `version`，初始等级对应的基线不得单独删除 |
| SensitiveDataType 自动发现初始等级更新 | 当前类型 Finding 所属 Enrollment | 更新前必须验证新组合已有有效 ProtectionBaseline；只重新计算候选 Finding，正式 Assessment revision 已冻结类型、分类和等级，不随定义静默改写 |
| Detector 自动采用置信度更新 | 当前 Tenant 的 `enrolling|active` Enrollment | 与 Detector 改绑、启停使用同一有界重新发现路径；新 execution 读取提交后的唯一当前绑定，不改写历史 Finding |
| SecurityClassification、SecurityGrade 名称、描述、层级、排序或风险顺序更新 | 无执行影响 | 不发布空转投影；治理展示读取定义新版本，历史 Assessment revision 仍保留原引用 |

只沿 Security 的 Finding、当前 Assessment 修订及 Enrollment 定位影响。每个 Enrollment 在同一写事务至多编译一次，依据最近成功发现的 `latest_discovery_execution_id` 和 `latest_source_snapshot_hash`；缺成功发现时不生成 active。

被 SensitiveFinding、SensitiveFindingReview 或 ResourceSecurityAssessmentRevision 引用的 SensitiveDataType、SecurityGrade、SecurityClassification 不允许删除。定义删除不得级联删除 Finding、review、Assessment、Policy、Projection 或历史修订。

[doc1]: addp数据安全与隐私保护实现规范.md#五纳管状态机与激活屏障
