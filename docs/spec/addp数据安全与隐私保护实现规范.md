# ADDP 数据安全与隐私保护实现规范

版本：v1.0

更新日期：2026-10-09

本规范定义 ADDP `Security` 模块的唯一实现主线。概念解释见 [ADDP 数据安全与隐私保护体系图](../concepts/addp数据安全与隐私保护体系图.md)。

控制面从[纳管状态机](#五纳管状态机与激活屏障)和[字段策略](#71-protectionpolicy-首期语义)查起。消费端依次查[投影格式](#八protection-projection-v5)、[同步与回执](#九投影变化流与-owner-确认)、[本地执行](#十owner-本地执行契约)。[测试与验收](#十六测试与验收)区分规则检查、安装确认与实际出口验证。

## 一、适用范围与强制原则

Security 拥有分类分级、发现、评估、纳管、策略与投影。Standard 和 Catalog 不复制可编辑事实。Catalog 与 Security 可独立消费 Meta 的稳定专业引用，未建档不阻断。

Owner 在服务端按实际目标、结构、源权限与本地投影保护数据，准入和拒绝见[共用执行规则](#请求准入与实际输出)。原值仅从[实际出口按人、字段和期限申请](#72-protectionaccessrequest-与-protectionexemption)。管理和申请限 Tenant Scope，功能资格取显式 Tenant Role Assignment，部门／项目组归资源策略。[角色与 Permission](#十二permission认证与-swagger)。

## 二、模块、运行角色与基础设施

| 项目 | 固定值 |
| --- | --- |
| 模块名 | `security` |
| 中文名 | 数据安全 |
| Backend 开发/生产端口 | `8194` |
| Frontend 开发端口 | `5191` |
| Frontend Docker 端口 | `8122` |
| API BasePath | `/api/v1/security` |
| PostgreSQL Schema | `security` |
| OAuth Client / Service Principal | `addp-security` |
| Backend 角色 | 管理 API、策略编译、投影变化流和激活协调 |
| Worker 角色 | 有界敏感发现 execution，无独立 HTTP 端口 |

Backend／Worker 可在零 Engine Instance 启动。Ready 只依赖自身 PostgreSQL 和必需 Infra。System 注册状态见 HTTP 诊断，Worker 仍核领取资格。外模块失联只阻断对应操作或同步。

Worker 以 ad-hoc bounded execution 执行 `sensitive_data_discovery`，`source_task_id` 为触发的 ProtectionEnrollment ID。可调度任务定义、TaskProvider 与编排参见[后续范围](#十七后续范围)。

## 三、类型化专业资源引用

Security 中所有 Finding、Assessment、Enrollment 和 Policy 必须使用同一类型化目标值对象：

```json
{
  "owner_module": "meta",
  "resource_type": "data_item",
  "resource_identity": "<item-fingerprint>",
  "component_key": "userInfo.phone"
}
```

`owner_module` 为稳定小写模块名，`resource_type` 与 `resource_identity` 取 Owner 公开的类型和规范身份。`component_key` 可空，非空时由 Owner 字段契约提供。Tenant 取可信 AuthContext 或 Service Token Context。引用无 CatalogEntry ID、ResourceLocator、URL、物理表名或自报 Tenant。

创建仅收标准 DataItem locator。Security 使用现有 `meta.security_facts.read` 机器权限，向 Meta 核实同租户选定的 engine_id、item_id、叶子类型和完整路径。Meta 仅返回该项的规范身份；不存在、路径不匹配或 Meta 不可用时无法创建登记。按 Meta 返回的 engine_id + full_name 核对 fingerprint，保存 `{meta, data_item, fingerprint}`。Enrollment 绑定整个 DataItem，不保存原 locator 或 component_key。组件由 Detector 发现或从服务端核实的字段选择。冻结 engine_id、item_type、full_name 供展示、审计与 v5 归属核验，不作资源存在、现行结构或权限证明。

Assessment 另冻源版本或结构指纹、观测时刻及快照 Hash。两类快照都排除完整 Meta attributes 和样本。资源消失或换版保留历史，Policy 待复核，Owner 按已同步的严格规则处理，失配时按[共用准入](#请求准入与实际输出)拒绝，不按名、路径相似性或 Catalog 来源改绑。

## 四、Security 业务对象

| 对象 | 作用 | 并发/修订约束 |
| --- | --- | --- |
| SensitiveDataType | 定义敏感数据类型、所属安全分类和自动发现后的初始安全等级 | 可变聚合根，使用 `version`；不保存识别阈值 |
| SecurityClassification | 定义安全类别 | 可变聚合根，使用 `version` |
| SecurityGrade | 定义等级、顺序和最低控制强度 | 可变聚合根，使用 `version` |
| DetectorCapability | 由平台可信代码定义结构/内容识别算法、证据来源、适用资源类型、实现方法、隐私边界、已知局限和能力版本 | 平台级只读注册表；能力键在一个平台版本内不可变 |
| Detector | 将一个平台内置 DetectorCapability 绑定到一个 SensitiveDataType，并控制是否参与发现及自动采用置信度 | Tenant 可变聚合根，使用 `version`；不保存或执行租户提交的代码、SQL、脚本或任意正则 |
| ProtectionBaseline | 定义 SensitiveDataType + SecurityGrade + action 的最低保护意图 | 可变聚合根，发布修订不可变 |
| ProtectionEnrollment | 把一个专业资源显式纳入 Security 生命周期 | 可变聚合根，使用 `version` |
| SensitiveFinding | 保存自动发现候选、置信度和非原值证据 | 不可变观测记录；复核结果单独保存；查询必须提供完整规则解释 |
| ResourceSecurityAssessment | 保存正式分类、等级、敏感类型、依据和 dependency snapshot | 可变聚合根；Finding 复核、人工指定、调整或撤销均产生不可变修订 |
| ProtectionPolicy | 针对 Assessment、消费 Owner 和动作显式收紧 ProtectionBaseline | 可变聚合根，每次创建、更新或撤销产生不可变修订 |
| ProtectionAccessRequest | 保存用户从实际数据出口提交的限时原值访问申请及审批结论 | 申请主体只取可信 AuthContext；申请人与审批人必须不同；审批结论不可反转 |
| ProtectionExemption | 保存审批后形成的按用户、字段、出口临时原值授权 | 可变聚合根，每次批准新申请或提前撤销产生不可变修订；Assessment 修订变化时失效 |
| ProtectionProjection | 面向单一消费 Owner 的可执行投影 | 编译产物，不可编辑，可从 Security 事实重建 |

版本及冲突见[管理 API](#十一security-api-契约)。创建 SensitiveDataType 时，以 `security.sensitive_data_type.create` 在同一事务写入初始等级的完整有效 ProtectionBaseline，任一校验或写入失败即整体回滚。其他等级的基线在类型的“默认保护”工作区按独立权限维护。

## 五、纳管状态机与激活屏障

`ProtectionEnrollment.state` 只允许：

```text
activating -> enrolling -> active -> releasing -> released
```

| 状态 | Security 行为 | Owner 行为 |
| --- | --- | --- |
| `activating` | 向必要 Owner 发布最小 `enrolling` 门禁，UI/API 标记“保护未生效” | 安装门禁前仍走原路径 |
| `enrolling` | 初始门禁确认齐全，可发现并编译 | 资源级 deny |
| `active` | 全部必要 Owner 持久安装并确认当前修订 | 按[本地执行契约](#十owner-本地执行契约)裁决 |
| `releasing` | 发布显式 release，等待必要 Owner 确认 | 安装 release 前继续执行最后有效保护 |
| `released` | 保留历史和审计 | 纳管索引已随 release 原子移除 |

创建返回 `201/activating`。固定 Owner 契约统一派生门禁、动作、编译、传播、feed、回执和升级。Manager、Develop、Service、Transfer、Graph 都须确认各阶段本次发布序号，旧回执不得推进。前四方提供[可编辑字段动作](#71-protectionpolicy-首期语义)，Graph 仅提供[资源级 graph_read](#查询保护的引擎范围排除)。Manager preview 和 Develop query 支持[原值审批](#72-protectionaccessrequest-与-protectionexemption)。新增 Owner 同步更新执行及一致性门禁。[投影变化流与回执](#九投影变化流与-owner-确认)。

Tenant User 创建或重新纳管需 `security.enrollment.create`，退出需 `security.enrollment.update`。回执由[固定 Owner 服务身份](#十二permission认证与-swagger)提交。

- **重新纳管。** 同事务锁定原 `released` 记录并核正整数 `version`，沿原冻结目标和快照创建新 `activating` 及初始门禁，递增原版本，保留退出历史。响应含 `source_enrollment_version` 和新 `enrollment`。界面展示冻结目标与旧退出记录，成功后更新原版本并打开新记录。已有活动记录返回 `409/protection_enrollment_already_active`，界面转到活动记录。
- **退出。** 提交 `version`、必填原因及 `basis=manual|no_supported_findings`，冻结 `release_basis`、`release_requested_by`、`release_requested_at` 和 `release_source_snapshot_hash`。零命中须在同一事务确认最近发现成功、当前快照无 Finding、无 pending／running 发现。证据不足返回 `409/no_supported_findings_release_unavailable`，关闭该动作并刷新，不切换 manual。
- **版本冲突。** 保留意图与输入，禁旧提交。用户显式加载最新 `GET /protection-enrollments/{id}` 后，重新纳管仍须原记录为 released。退出遇 releasing／released 则关闭，否则重填原因再确认。

安装回执与真实读取各自取证。[测试与验收](#十六测试与验收) · [Graph 保护场景](testing/scenarios/数据保护.md#graph-protection)。

<a id="受保护资源治理与银行卡号元数据识别"></a>

### 受保护资源筛选与同步状态

先按 Tenant、生命周期、`resource_name`（full_name 字面子串，忽略大小写，最多 200 字符）、正整数 engine_id 和 state 筛选再分页，无需查询 Meta 或源。[银行卡号识别](#六敏感发现执行)。

每 Owner 返回 `projection_state`、当前修订的 `acknowledged`、去重排序的 `rules[{action,effect}]`，无旧 effects 汇总。同步状态区分等待、字段／基础保护已同步和已解除，只证明安装与回执。独立展示 `valid_from`、`expires_at` 和同一服务端时点的 `validity=not_yet_valid|valid|expired|released`。到期不改纳管、回执或历史。

### 资源保护有效期

`protection_expires_at` 由全体[必要 Owner](#五纳管状态机与激活屏障)共用。创建／重新纳管默认长期。`validity_mode=permanent|until` 中 permanent 的截止为空或省略，until 须为未来。响应含模式及可空截止。

`PUT /protection-enrollments/{id}/validity` 核 `security.enrollment.update`、Tenant、version 和模式，拒绝 releasing／released。改期、审计、投影及 feed 同事务。有发现用编译器，无则重发保守门禁。改期、原值申请／审批及重编译共用 Enrollment 行锁，事务内重读期限。重新发现或改策略不延期。

v5 必须含 `expires_at` 并计入 checksum，null 表长期，否则为非零且晚于 valid_from 的日期。旧协议、缺字段或非法日期拒绝。旧期限首次回填取该 Tenant 和 Enrollment 全部当前投影的最早有限截止，缺证或任一不可核验则迁移失败。中央转换与消费重放保留原修订日期，合法过期历史可安装并推进 cursor。[统一投影存储与回执](#九投影变化流与-owner-确认)。

到期仍纳管，可治理并编译为 enrolling deny。显式延至未来或改长期经 feed 恢复。界面默认长期，提示到期拒读和服务端七天内到期，期限与同步独立，冲突保留输入且不重试。无自动续期或提醒调度。

[临时原值授权](#72-protectionaccessrequest-与-protectionexemption)的请求及批准均受资源期限与 30 天上限约束。Manager 目标的 `protection_expires_at` 长期省略，初值及上限取较早者。改期不改历史，以 `authorized_until` 显示实际截止。交付遵循[共用期限规则](#请求准入与实际输出)。

**证据范围。** 存量期限回填的 SQLite／PG 回归限当时四个字段出口，核最早期限及原修订与位置。四出口有指定时点回归及 v13 Hosted 的短窗口自然到期、拒绝与恢复。365 天为编译器验证。图场景另核五方回执、Graph 读与纳管拒绝，Graph 自然到期待验。[有效期历史](../../security/CLAUDE.md#资源筛选银行卡识别与有效期) · [Graph 场景](testing/scenarios/数据保护.md#graph-protection)。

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
- **最近成功摘要。** `status=not_completed|completed` 与 `finding_count`、`pending_review_count`、`reviewed_count` 取 Finding 及初审聚合。零命中仍 enrolling deny，无空 Assessment 或 allow，退出走[零命中确认](#五纳管状态机与激活屏障)。
- **显式重新发现。** 核 Enrollment version，只在 enrolling／active 可提交。已有 pending／running 返回 `409 protection_discovery_execution_in_progress`，关闭确认并刷新；成功返回 `enrollment_version`。版本冲突保留意图，显式重读后再提交。

**质量摘要。** 识别质量摘要必须直接聚合现有事实，不新增统计表或异步双写。`current_finding_count` 与 `awaiting_review_count` 只取状态非 `released` Enrollment 的 `latest_discovery_execution_id + latest_source_snapshot_hash`；人工复核质量样本按 `{enrollment_id, component_key, detector_version}` 只取最新 review，分别统计 `confirm|adjust|reject`。确认属于敏感数据的比率为 `(confirm + adjust) / reviewed_sample_count`，分母为零时返回 `null`，不得显示伪造的 `0%`。
来源为 `manual` 的 Assessment 当前修订分别统计 `sensitive` 与 `not_sensitive`，只表达当前人工补充及已撤销数量。该数据可以按 SensitiveDataType 过滤，但不得分摊到 Detector、宣称为已证明漏检或据此自动修改检测配置。

`GET /api/v1/meta/runtime/data-items/{fingerprint}/security-facts` 限 `addp-security` Tenant Service 与不可委派、不可租户定制的 `meta.security_facts.read`。只按原 fingerprint 单项读取 `addp.data_item_security_facts/v1`：身份、item 类型、字段路径／名／注释／类型、观察时间及 Common `TableSchemaSnapshotHash`。无字段文档的 source_snapshot_hash 为空。不接受自报 Tenant，不列举／订阅或返回原值、正文、预览、连接及全 attributes。

### 文档正文受控样本

仅显式 Enrollment 的 Security Worker 可按精确 fingerprint 调用 Meta runtime sample，沿用发现执行的授权绑定。Meta 以 Owner 身份临时打开源文档，按固定上限抽取正文，禁止回读 `plain_text_preview`。

文本只留有界内存，不写 Meta attributes 或 Assessment。文档证据限组件、规则、命中数和由规范化文本＋truncated 生成的哈希。仅此哈希用于文档 active 投影。[Manager 文档全文索引](#manager-文档全文索引)。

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

各 Owner 可分别安装 active，未适配的形态仍拒绝。整体生效见[五方屏障](#五纳管状态机与激活屏障)，具体输出见[本地执行](#十owner-本地执行契约)。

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

默认按[基线与策略](#71-protectionpolicy-首期语义)保护。角色选项与默认共用修订和编译器，候选按有效 Tenant Role Assignment 的 Role Key 取并集。只允许满足字段类型、Assessment、基线及异常值限制的内置 mask，不能绕过 suppress／deny 或消费原值豁免。无选择不查角色，不从角色名、顺序、客户端列表、管理员或创建者身份推导。

`role_options` 提交完整集合，每字段最多 32 项。每项 id/name/role_keys/decision，名称 1–100 字符，每项最多 32 个去重排序的 Role Key。仅复用当前修订存在的 ID，新项空 ID 分配 UUID，移除后不复活，撤销仅留历史。v5 只在四个字段出口发布符合条件的项，含 policy_id/policy_revision/assessment_revision/options。

保存和执行须核精确源字段、Tenant、动作及 `{policy_id, policy_revision, assessment_revision, option_id}`，核当前可信角色及期限。别名、副本必证血缘。选项、角色或结构失效分别拒绝，不静默回落。Security 编译，Owner 核使用者及 execution／attempt／lease，Common 解析和执行。定时、委托、匿名及应用 AK/SK 暂未接入。[发起人的当前角色核验](addp授权上下文规范.md#执行发起人的当前角色核验)。

共享选择器展示默认、候选、已选及失效原因，不另加查询步骤、复制 IAM 或逐次远查 Security。

**Develop。** `content.protection_choices` 和 `content.export_protection_choices` 分属 query／export。每个明确 target＋component_key 至多一项，不收算法、参数、角色或原值效果。仅选中来源可候选，所有保存（含改名）均复核。同一 PreparedQuery 的 ReadSet／OutputLineage 必须消费全部选择。Notebook 等范围仍排除。

**Transfer。** `config.source.protection_choices` 只用于第一方 User 手动 bounded/snapshot/native table，含同计划查询源。候选和保存核精确 DataItem、本人角色及 export。改源、范围或模式不得丢旧选择，其他形态拒绝。

**Service。** `data_config.protection_choices` 只收 FieldRoleChoice，按管理／消费版本更新。支持精确 Meta 快照的原生单表、直接列／别名单表 SQL、同库两个 PG 普通表显式 JOIN ON。双表须证完整读集、血缘和唯一输出，同名按 DataItem 区分。视图、CTE、集合、通配符、计算及其他多源不接受。仅版本与 `status=inactive` 的纯停用可保留旧选择。启用、编辑及 REST／CSV／GeoJSON／Features 仍核本人。[service_execute](#103-service-service_execute-动作)。

**执行与下载。** 手动角色 Transfer 和 Develop 全量导出由当前 User 为精确 UUID 签 `audience=transfer` EA，绑定实际读写效果，要求 `system.execution_authorization.create`、`transfer.task.execute` 及各自效果资格。导出先核选择，EA 入请求摘要，共享会话来源保存原 Actor，Worker 按原 execution／attempt／lease 逐批核角色与投影。`PrepareTableProtection` 复用查询选项解析，未纳管、字段缺失、动作错配、资格到期或换版即拒绝。

Develop 同步 BFF 转发 User Bearer。Get/Open 复核本人，只另存 locator 与选项。角色 Blob 下载须可信 User Bearer 与完整角色事实，拒绝 Resource Ticket、URL 令牌。查询、导出、历史独立裁决。

**暂存交付。** 默认及角色出口均在 Transfer 私有 execution metadata 持 checkpoint 锁绑定完整 DataItem／同计划 ReadSet（含未纳管项）、export 投影、修订及期限。源未知、未就绪或缺记录拒绝。相关 upsert／release 在安装事务永久失效该记录，自然到期离线仍拒，无关 Tenant、目标、Owner 不受影响。记录不授源权限、角色或原值权限。

Manager／Develop 经限定来源的 Transfer result 复核状态与下载，包含已缓存 success。缺记录或记录失效返回 `409 export_protection_changed`，其他原因按原分类，包括 Blob 的 JSON 错误。保留原成功审计，按暂存规则清旧文件；重新导出另建执行，已送字节不可收回。

Develop 完整当次工作流表格的正式 CSV 导出沿[专业表格受控导出](workflow/Develop资源与执行.md#工作流专业表格受控导出)执行：Transfer 使用已绑定的完整来源身份记录自己的 export 保护事实，任一来源已受保护时整表拒绝，不按计算结果列名猜测字段血缘或借用 Develop query 投影。创建和交付均需原用户的当前来源读取权；文件交付不超过原专业明细截止，暂存成功不延长可访问期限。

`common/api` 在 Manager 预览 JSON、Service 结构化 JSON／CSV／GeoJSON（含续页）、Manager／Develop 导出会话创建、状态及文件下载 Handler 写响应前统一设 `Cache-Control: no-store`。含成功、参数错误、不存在、资格或选项失效；保留原状态码与身份检查。Gateway／认证中间件提前返回、专用瓦片／派生缓存及已下载副本不在此范围。

同一次 SQL 对选中字段推迟变换，由同一中间值生成所选掩码和默认历史。其他字段走原 SQL／Go。不重跑、二次脱敏或借原值授权。仅有界缓存保存已选脱敏值及引用，其他字段按[当次原值规则](#102-develop-当次原值结果与脱敏历史)复核。

表单用 System `GET /tenant/roles`、`iam.tenant_role.read` 和共享角色名称解析。缺权或失败保留原配置且禁新增，提示原因，不收自由角色键。

历史 Policy 空选项列表示无选项，中央保留发布序号。[消费迁移](#九投影变化流与-owner-确认)。`make test-common-postgres COMMON_POSTGRES_TEST_ARGS="--test projection-store"` 核同构、迁移、租户边界及拒绝，完整 PG 门禁仍须跑。各出口分别核角色并集、默认独立、无隐式资格、租户、期限、保存、撤权、换版、别名／副本、交付和历史。协议、Swagger、Go、前端及正式 HTTP／浏览器 T4 分层取证。

用途约束和双人复核仍属于后续范围，不得借 ProtectionPolicy 或 ProtectionExemption API 伪装实现。

### 7.2 ProtectionAccessRequest 与 ProtectionExemption

当前用户从实际出口申请，由 Security 异人审批形成 Exemption。绑定键为：

```text
tenant + assessment_id + consumer_owner + action + subject_type + subject_id
```

1. **申请及防重。** 主体取可信 AuthContext，须为本人及当前 sensitive 修订。`scopes` 限 manager/preview、develop/query 或两者，旧记录迁为原出口单元素集合。字段及定义取修订，无自报身份或路径。事务先固化过期 pending，同人同字段最多一个 pending，当前有效授权阻止重申，重复或未知出口整单拒绝。expired／rejected 停轮询，可重申。
2. **审批与发布。** 异人审批，必填依据，批准截止取申请截止、资源期限和 30 天上限的最早值。全部 scopes 同事务创建／重新激活唯一 Exemption、追加修订并发布。冻结 source_request_id、assessment_revision、主体、expires_at、依据、审批人与状态，驳回不发。执行按[本地保护](#请求准入与实际输出)复核，授权失效只回落默认。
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

## 八、Protection Projection v5

稳定 Schema 名称为 `addp.protection_projection/v5`。示例：

```json
{
  "schema_version": "addp.protection_projection/v5",
  "projection_id": "34bd62a9-b8a1-476e-80aa-80350d13cf87",
  "revision": "00000000000000000017",
  "consumer_owner": "manager",
  "state": "active",
  "target": {"owner_module": "meta", "resource_type": "data_item", "resource_identity": "<item-fingerprint>"},
  "target_engine_id": 13,
  "source_snapshot_hash": "sha256:<hex>",
  "rules": [
    {
      "action": "preview",
      "component": {"key": "userInfo.phone", "path": [{"name": "userInfo", "container": "object"}, {"name": "phone", "container": "scalar"}], "value_type": "string", "schema_fingerprint": "sha256:<hex>"},
      "decision": {"effect": "mask", "algorithm": "addp.mask.keep_prefix_suffix/v2", "parameters": {"prefix_runes": 3, "suffix_runes": 4, "mask_rune": "*"}, "invalid_value_effect": "suppress"},
      "authorizations": [{"subject": {"type": "user", "id": "41"}, "effect": "allow", "valid_from": "2026-08-31T12:00:00Z", "valid_until": "2026-08-31T14:00:00Z"}]
    },
    {
      "action": "profile",
      "component": {"key": "userInfo.phone", "path": [{"name": "userInfo", "container": "object"}, {"name": "phone", "container": "scalar"}], "value_type": "string", "schema_fingerprint": "sha256:<hex>"},
      "decision": {"effect": "suppress", "invalid_value_effect": "suppress"}
    }
  ],
  "valid_from": "2026-08-31T12:00:00Z",
  "expires_at": "2026-09-01T12:00:00Z",
  "checksum": "sha256:<canonical-json-hash>"
}

```

| 字段 | 契约 |
| --- | --- |
| `projection_id`、`revision`、`consumer_owner` | consumer + target 对应稳定 ID，修订用 20 位零填充十进制字符串比较。固定 Owner 与 feed 身份见[纳管](#五纳管状态机与激活屏障)。 |
| `state=enrolling` | 资源级 deny。source_snapshot_hash 与 rules 为空，过期仍保留纳管。 |
| `state=active` | 具备 `sha256:` 来源快照和至少一条可执行规则；严格校验 Schema、修订、checksum、期限、目标和结构。仅 feed 的 `operation=release` 解除。 |
| `rules[].action` | 按 Owner 及动作编译。profile、search_index 是不同派生动作；service_publish、ai_context 等缺执行器即拒绝。 |
| `component.path` | 由 object、array、scalar 组成，按层遍历，含嵌套数组。 |
| `decision.effect` | 默认仅 mask、suppress、deny；算法取 Common 注册表，异常值不得放宽。首期手机号用 suppress。无 filter 或假名化。 |
| `authorizations` | 仅 `effect=allow`、`subject.type=user`、正整数十进制 ID，同规则主体唯一，授权区间在投影期限内，仅可信当前主体可命中。[角色方式](#711-默认方式与角色可选方式)独立。 |

历史日期与安装见[有效期](#资源保护有效期)，实际交付见[本地执行](#十owner-本地执行契约)。

结构化表的快照与组件指纹统一由 `common/dataprotection` 以规范 JSON 的 SHA-256 生成，形式为 `sha256:<lowercase-hex>`。

- `source_snapshot_hash` 使用 `addp.table_schema_snapshot/v1`，含按路径排序的全部字段。通用字段包含 `path`、标准 `type`、`element_type`、`nullable`，排除注释、原生类型、样本、统计和显示顺序。
- `component.schema_fingerprint` 使用 `addp.table_component_schema/v1`，包含记录根至目标 scalar 的每级字段结构。普通字段缺 FieldInfo.path 用单段 FieldInfo.name，动态字段用 Meta 完整路径。
- Iceberg 表在两项摘要中都纳入字段的 `iceberg.table_uuid` 和 `iceberg.field_id`。名称、结构及身份必须同时匹配。列重排或仅追加数据不改变摘要。其他格式的摘要输入不变。
- Meta 深扫从 Catalog 当前 schema 提取身份。Manager 对纳管表先核 Meta 事实，交付每页前再核 DuckDB 按该页固定元数据文件解析的字段。缺少身份、同名换列、换表或字段与投影不符时拒绝交付。存量缺证项须重新深扫、发现和复核，禁止按同名继承原值例外。字段已有临时保护且尚未复核时，身份变化不得通过重发现自动替换原规则。发现执行记录 `iceberg_previous_finding_review_required`，保留原投影和待审 Finding。管理员先复核原 Finding，再重新发现并复核新字段。新正式修订不继承原修订的临时原值授权。
- 路径重复／缺失、容器或目标类型不匹配均为结构冲突。读取前核当前 Meta 结构，序列化前按同一路径执行，不按名猜测或退回明文。

值对象、checksum、遍历与算法见[共享包](#十三共享包边界)。

## 九、投影变化流与 Owner 确认

Security 在发布修订的同一事务追加各 Owner 的不可变变化。固定 Tenant Service 拉取本域：

```http
GET /api/v1/security/runtime/protection-projections/changes?after_cursor={opaque}&limit=200
Authorization: Bearer <owner-service-access-token>
```

响应：

```json
{
  "schema_version": "security.protection_projection_changes/v1",
  "changes": [
    {
      "change_id": "opaque-change-id",
      "operation": "upsert",
      "projection": {}
    }
  ],
  "next_cursor": "opaque-cursor",
  "has_more": false
}
```

空 after_cursor 从本 Tenant／Owner 历史起点读取，暂无保留窗口。limit 默认 200、最大 500。cursor 与 change_id 原样回传。只有 upsert／release，release 带 target、projection_id 与 release revision。相同修订仅完整 JSON 等价时幂等（忽略空白／键序）。

### 批次安装与后置回执

| 时点 | 必须完成 | 失败处理 |
| --- | --- | --- |
| 本地事务，`ProjectionChangeBarrier` | 校验整批，更新投影及纳管索引，处理库内派生结果、登记外部待清理、保存 next_cursor。 | 失败整体回滚，无游标推进或回执。 |
| 提交后，`AcknowledgementBarrier` | 等旧读取结束并核实外部派生结果（如 Service 瓦片）收敛。Manager 索引可按[隔离回执](#外部索引任务恢复与清理回执)。外部调用均在数据库事务外。 | 保留已安装投影及 cursor，新请求即用。按同 cursor 续办，成功前不确认。 |

每 Owner 单同步进程推进并确认。Backend 与 Worker 共用本域持久投影和 checkpoint。执行前内存 cursor 失配即原子重载。重启开放前重放派生清理，覆盖旧版已确认但未执行的新规则。

### 存储、升级与首次同步

`common/dataprotection/projectionstore` 独占 `protection_projection_entries`、`protection_projection_checkpoints` 及迁移。Owner 仅传 schema、consumer 和屏障，新增 Owner 核真实 PG 同构。无包外重复 DDL 或私有列。

事务先持 schema 迁移锁，再精确查 pg_catalog.pg_namespace，缺失才建。不能用锁前观察或单靠 CREATE SCHEMA IF NOT EXISTS；取证多连接竞争，失败不吞、不重试。按序登记迁移，加载前核列、类型、可空、默认、主键、索引，未知或失配时不 Ready。

存储版本独立于业务协议。中央和本地共用转换器升级结构及算法，重算 checksum，运行只接 v5。中央以 Enrollment 冻结引擎归属升级 v1–v4 当前投影及历史，缺可信前像或指纹不符即失败。保留日期、ID、revision、sequence、cursor 和纳管身份，旧租户级 allow 只迁成保护性 fallback。

`004_projection_engine_scope_v4` 事务清旧投影及 checkpoint，新增默认 false 的 initialized。`005_projection_role_options_v5` 清投影及完整 checkpoint 后重建初始化事实，Transfer 外层 schema 版本递增。正常重启接续持久 checkpoint。

首次同步逐页提交，末批 `has_more=false` 同事务更新 initialized、投影、cursor，内存按同版本切换。空 feed 可完成初始化，非空 cursor 须过后置屏障才确认。保护引擎索引与持久投影、checkpoint 同版切换，enrolling、过期及校验失败仍计入，release 仅移本目标。空表、空 cursor 不能代替 initialized，既有中央回执是下界。

**Manager 在途读取。** HTTP（含流与索引）及 bounded execution 在查投影前登记、刷新持久 cursor，覆盖采样、保护、序列化、复制与落库。仅在租户投影尚未初始化时，先释放本次登记，最多等待 3 秒由后台同步该租户，再重新登记并校验持久检查点。超时或校验失败仍拒绝读取。回执须等全副本在途读取及有效 lease 的 running。失联或过期不清登记，释放失败由原进程重试，遗留须现场确认实例终止再按原身份解除。回执不代源权限、EA 或租约。[Manager 事务](../../manager/docs/数据库架构.md#schema-收敛方式)。

**数据库派生结果。** 持 checkpoint 锁绑定 cursor 与保护事实，采样时释放，提交重取并核版本及期限，与结果同事务。换版拒绝旧结果，不自动重跑。Common 管锁与版本，Owner 管结果；版本只证明投影。

<a id="外部索引任务恢复与清理回执"></a>

Manager 的投递 UUID 在外部写入前固定。Meilisearch 通过下述原生任务历史核验。Elasticsearch 在指定索引保存仅创建一次的投递记录，同次文档修改写入操作标记。按原索引、租户、部署代次、操作范围及完整成员逐项只读核验；能搜索到全部预期标记后才能确认。响应丢失和部分成功时沿用同一隔离与恢复规则。[两种检索适配器的回执](../../manager/docs/数据库架构.md)

- **投递与核清。** 发送前持久化 `task_correlation=投递 UUID`，SDK 用 customMetadata。端点不支持则隔离。仅存收敛元数据及回执，以原 UID 核终态。结果未知时自动恢复只读查有界历史（最多 10,000 条且有超时），标记、端点、索引、操作均唯一匹配才 CAS 保存原 UID 与完整入队时刻。已有完整回执沿原依据。缺页、历史删除、零／多匹配、冲突或无编号留未决，不重发或补标记。限本 Owner／Tenant。
- **超量历史的人工核对。** 已隔离的 Meilisearch 出口可经 [Manager 部署维护命令](../../manager/docs/数据库架构.md) 按租户和原投递 UUID 核对单笔 `unknown` 写入。限时 5 分钟，最多 100 万条，单页至多 1,000 条。必须覆盖从最新任务到 UID 0 的连续历史，起止总量和最新 UID 一致。仅在原任务唯一匹配并单独复读为成功时，锁内复核部署代次、端点、隔离和清理占用，按原条件更新回执至 `submitted`。终态和开放仍由后台核验。超限、缺号、身份变化或无法证明时保持隔离。
- **批量与清理。** checkpoint 事务登记批、成员指纹、共享标记和清理，核在途重叠。任一成员失效整批不发。提交后等待旧批终态再清，先核已提交／未决再领未发送。入队、超时、取消、租约结束或 HTTP 释放不证明终止。分页留阻塞项，超时保留证据及隔离。
- **隔离回执。** 旧内容未收敛不可见。显式停索引停止查询和投递，保留待办，其他功能继续，临时失联按故障。证明出口隔离及旧读结束可确认保护，物理清理另记。重开前核清旧操作；部署确认目标与代次，副本只读加入，同目标沿原代次，每次搜索／投递均核，旧代次不复活。HA 与故障范围见[索引专题](../plan/ADDP企业资源目录能力专题.md#33-搜索覆盖与故障恢复)。

**Develop 在途读取。** Gate 计本进程活动读，Notebook 看会话活动执行。Supervisor 用 running 且有效 lease，无租约本地执行用 running 且有效 EA。pending 按新 cursor 启动，已过期 running 不阻断。不改历史解锁。

```http
POST /api/v1/security/runtime/protection-projection-acknowledgements
Authorization: Bearer <owner-service-access-token>
Content-Type: application/json

{
  "applied_cursor": "opaque-cursor"
}
```

Tenant 与固定 OAuth Client 取 AuthContext，无自报 tenant_id、consumer_owner 或清单。同 Owner 回执单调幂等，倒退或非签发 cursor 为 `409 protection_projection_cursor_conflict`。

Security 只按[纳管状态机](#五纳管状态机与激活屏障)推进生命周期，消费方从唯一 feed 拉取变化。

## 十、Owner 本地执行契约

### 请求准入与实际输出

1. **准入。** 核本 Tenant 首轮同步及当前本地索引，以服务端验证的 ResourceLocator、DataItem fingerprint 或冻结发布快照定位。已证明未纳管才走原出口，无逐字段遍历、远查策略或额外保护审计。
2. **查询证明。** 同一不可变 `QueryRuntimeProvider.PrepareQuery()` 计划按[范围规则](#查询保护的引擎范围排除)决定是否读取完整 QueryReadSet，命中才查 OutputLineage。按目录模型由 engine_id + full_name 算 fingerprint，TargetPath、默认库、顶层对象或 Owner 重析 SQL 不作证明。只读、来源及血缘归[Provider](addp引擎插件接口规范.md#读取集合与输出血缘)，验收与受保护输出分计。
3. **动作与交付。** enrolling、缺投影、无效、过期或结构失配拒绝，纳管标记保留。Security 离线仍用本地投影。active 核动作、可信主体和结构，准入及每次交付重核全部绑定期限，含空结果结构、Transfer 批次和编码前记录。先保护，再写 metadata、变换字段、交付 HTTP／Kernel 或编码。

以每个 source 的实时 Fields 校验 source_snapshot_hash 和 schema_fingerprint。Develop、Service、Transfer 分别用 query、service_execute、export。identity 沿源路径，direct 沿已证明的输出路径；敏感 derived／opaque、缺动作、结构漂移或血缘不全即拒绝。MySQL 系保留全部值依赖。只有已证明无字段值输出依赖才可空 bindings，例如仅用于筛选、JOIN、排序或分页的来源，以及经证明的常量、count(*)。

`projectionstore.PrepareQueryProtection` 用 Owner 核实的同一 SubjectReference 生成字段说明及输出。无可信人员用空主体走默认。主体不符、过期、撤销或评估换版均回落默认。临时授权只解除对应变换，功能、源权限和其他出口独立。[原值授权](#72-protectionaccessrequest-与-protectionexemption)。

Develop 用同一有界 PreparedQuery 验证模板真实可读，仅返 Provider 原模板，不另发查询，不借 BeginCatalogPath 绕过。Service 表模式按冻结契约投影直接字段，由结构化计划收窄。

| Provider | 保护输出边界 |
| --- | --- |
| MongoDB | 读集含主集合及 `$lookup`、`$graphLookup`、嵌套 `$unionWith`。字段保护只支持 find、count、distinct 或透明的 `$match/$unwind/$project/$sort` 管道，允许直接别名、保留／排除与 `$ifNull: ["$field", null]`。 |
| PostgreSQL | 直接列、显式别名及单源通配符。原生读集纳入普通视图底层关系与已证函数依赖，敏感派生值或视图底层敏感值拒绝。 |
| MySQL | 已证 InnoDB 基表的直接列／别名，含 JOIN 与具名派生查询。通配符限普通单基表，表达式、聚合或多来源输出未证即拒绝。样例枚举实时字段。 |

SQL 下推只变换最终输出，筛选、JOIN、分组、排序、分页按源值。共享层根据本次血缘、动作、主体与时间生成中立值操作，已认证编译器在原 PreparedQuery 绑定，失败即拒绝。SM3、未下推类型和非 SQL 走 Go 并重核期限。下推按方言、实库等价与真实出口分别取证，遮盖结果本身不证明下推。

**PostgreSQL 分组。** 单普通表按直接列（源字段名或序号）分组，支持直接列／别名及有别名的 `count(*)`。改写前把序号绑定原列，按源值分组和排序，脱敏同值的组仍分别保留。异名输出别名、HAVING、分组集合、DISTINCT、窗口、JOIN 或其他聚合表达式暂未纳入。沿同一 PreparedQuery 证明 ReadSet、内置函数与输出血缘；敏感派生值按 derived 拒绝。

**通配符。** PG／MySQL 仅认证普通单基表的 `*`、`别名.*` 及与直接列／别名混合。输出唯一且每个敏感副本都保护。事务内锁和血缘核完整结构。一层别名分页须内外同表直接列，只改最外输出。不扩展到多层派生、JOIN、CTE 或计算。

通用执行规则：

- `mask` 只改变当前输出，不回写数据源、Meta 或 Catalog；
- `suppress` 不返回原值，结构化输出的缺失语义必须由对应 Owner 协议固定，不得用原值兜底；
- 处理完成的结果、日志、错误、搜索文档、前端状态和 AI 上下文都不得包含该决策下的原值；
- 审计只记录 Principal、Tenant、动作、目标、策略/投影版本、效果、结果和稳定原因码。

Manager 的 `downloads/file`、`storage-stream` 和 `storage-assets` 为原始字节出口，命中 enrolling／active 即拒绝。preview 不适用。`storage-stream` 同时要求含 item_id 的 DataItem locator 与叶子 storage_ref，按 ID 回查 Tenant、Engine、类型和路径。single 只读主内容、multi 只读 item.refs 成员、whole 只读 scope 内子内容。自报 fingerprint 或仅 engine_id + storage_ref 不足。

`/storage-assets/{engine_id}/items/{item_id}/{storage_ref}` 使 manifest 相对路径沿用同一 item，逐次按 ID 核叶子归属，不依赖 query。

### 查询保护的引擎范围排除

**Graph。** 浏览、搜索、展开、路径、Schema、分析、知识服务（含公开入口）及返回原生身份或空间映射的写操作，均由 `graph_read` 守卫。Neo4j／FalkorDB Provider 证明完整业务 graph leaf，`RequireCatalogPathUnmanaged` 要求该叶子已同步且未纳管，System 独立判源权限。此证明不能用于任意 Cypher 或 Develop 查询。Graph 无字段 Policy、属性脱敏及原值豁免。迁移为未退出目标补投影，releasing 补 release，不复活历史。首次同步、旧读终止与续拉见[五方屏障](#五纳管状态机与激活屏障)及[批次回执](#批次安装与后置回执)。

**范围证明。** v5 `target_engine_id` 取 System 永久 Engine ID，按[冻结目标](#三类型化专业资源引用)验证归属，参与修订、存储及 checksum，非引擎资源无需绑定。Provider／Runtime 证明同次读取的全部 Engine（含联邦），外部表、导入、过程、用户函数、复合库或动态来源未证则 unknown。当前连接、路由、locator、词法及自报 ID 都不足。Common 统一执行：

1. 进入[共用准入](#请求准入与实际输出)的读取屏障。首次同步与保护索引见[同步与回执](#九投影变化流与-owner-确认)。
2. 只有两侧范围可信且不相交时跳过 Security 的 ReadSet／OutputLineage，功能、来源、只读、资源限制照查。
3. 相交或未知时核同计划完整 ReadSet，命中再查输出血缘与字段规则，证明不足拒绝。实际 I/O 用原查询、参数、连接、身份及 Runtime 配置。图结果走独立 GraphQueryProvider。

**Spark。** 原 Driver 用 Catalyst 证明范围及表读集，Develop 在屏障内核源 Catalog Model 和权限，同 Driver、同计划执行，首期限未纳管。Runtime（8098）的 `POST /api/v1/queries`、`POST /api/v1/queries/{query_id}/execute`、`DELETE /api/v1/queries/{query_id}` 绑定 Tenant Develop 服务、execution／EA、SQL、参数与连接快照。准备及等待共限 120 秒／2 并发；拒绝、逾期及结束回收 Driver，取数前后复核。只接受普通 PG heap（无继承／分区／RLS、内置类型）和 MySQL InnoDB，持原生元数据锁至结束。PG 用 FROM ONLY、固定 `currentSchema=pg_catalog` 与限定名称，其他源保持未知。[联邦准备契约](addp引擎插件接口规范.md#联邦查询准备与保护读取计划)。

**Neo4j 本地只读。** 同一 PreparedQuery／PreparedGraphQuery 绑定语句、参数和连接。Common 用 github.com/cloudprivacylabs/opencypher v1.0.0 的 openCypher 9 ANTLR 树，SHOW DATABASES 验 standard 物理库，SHOW FUNCTIONS 验 isBuiltIn。别名、复合库、过程、LOAD CSV、多语句、自定义函数或未知扩展返回双语 local_read_unsupported。可用 $row_limit 避开保留字。只证实例范围，同引擎存在保护而图来源未证即拒绝。

2026-10-17 固定 neo4j:5-community 的 EXPLAIN 将 MATCH 和远程 LOAD CSV 均标 READ_ONLY。只观察分类，两条均未执行。AccessMode 与读副本只管路由。[驱动事务文档](https://neo4j.com/docs/go-manual/current/transactions/)。

**验收。** 见[同步、在途与生命周期](#十六测试与验收)，覆盖不相交、同引擎未纳管、命中、未知／外部／联邦、换绑和跨 Tenant。除[通用入口](#十六测试与验收)外，执行 `make test-module MODULE=common GO_ONLY=1`、`make test-common-postgres`、`make test-security-postgres`、`make test-develop-postgres`，核 CI 自动发现与 Hosted 登记。

`make test-common-neo4j` 沿 test-integration 和 Release/T2 common-neo4j 登记。独占 Compose、固定镜像摘要、随机凭据、回环端口，核范围排除、同引擎拒绝、图／表、有界不可变计划、外部源拒绝及零容器／卷／网络残留。模板、正式图查询分验。个人 Console 由用户按标准生命周期重启 Common 消费模块。Hosted 实际部署 Security 并核网络，发消费身份前以 System `--wait-protection-owners` 只读查各 Owner 持久 initialized，不能以全局 Ready 代替或改投影、checkpoint、增权、重试业务拒绝。Hosted 核纳管拒绝和另一实例未纳管，同引擎其他图放行、属性脱敏未覆盖。[Graph 场景](testing/scenarios/数据保护.md#graph-protection)。

### 10.1 Manager `profile` 动作

profile 从同组件 preview 派生：deny→deny，mask／suppress→suppress。无独立 allow、mask 或算法，配置页只编辑 preview 并展示剖析推导结果。

写读共用幂等移除器。落库前 suppress 移除敏感组件、全部祖先容器及 Top N、min/max、分布、基数、空值、类型等相关全局观察，field_count 只计可见字段。读取核源权限、投影、完整 Meta 路径、类型与指纹。已移除字段缺席正常，未知规则或路径失配拒绝。拒绝时停轮询、清旧结果、标不可读，保留执行状态。

纳管只准 kind=all，kind=condition 待条件值保护。upsert、换版、release 均在[安装事务](#批次安装与后置回执)清历史统计及配置中的条件原值，退出后须重新剖析。

### 10.2 Develop 当次原值结果与脱敏历史

历史只保存默认保护，迁移单向移除 protected_query_history，留默认结果、状态与审计。当次主体取 EA，原值不落数据库、metadata、事件、日志或导出配置。

`GET /executions/{execution_id}/result` 只从同 Backend 内存向原真实 User 交付。核成员、授权版本和功能，拒绝 Service／Agent TaskProvider。逐次以当前投影、主体、冻结血缘与默认语义重判。授权到期或撤销删原值及捕获标记、回落默认；结构或默认语义变化拒绝旧结果。缓存按序列化计限 128 份、64 MiB、单份 8 MiB，最多五分钟且受投影和授权较早截止约束。响应 no-store。超限不暂存，重启、跨实例未命中或淘汰仅返默认，重新授权或再查原值须重查。列表、历史、Monitor、TaskProvider、导出各走默认。

Iceberg 联邦查询在纳管前保存的默认预览可能包含原值。执行列表省略该预览。本人读取历史详情或当次结果时，Develop 按执行时冻结的来源引擎版本、完整目录路径和表 UUID 核对 System 与 Meta 的当前事实，复用 System 的 Develop 结果来源读取检查，按当前普通用户核验 read Grant，并要求 Security 当前投影允许读取未纳管表。表已纳管、权限不足、身份不符或无法核验时，历史详情保留执行状态并省略 `metadata.result`，当次成功执行的 `/result` 返回 403 `data_protection_required`。不改写执行记录，不重新查询或申请存储凭据。

Iceberg 联邦查询允许单表 `SELECT *` 或直接选择带引号的顶层字段，可用 `AS` 指定带引号的别名，可附带 `LIMIT`。DuckDB 用双引号，Spark 用反引号。字段必须唯一，输出名不能冲突。表达式、过滤、排序、连接、偏移、多表及未按要求引用的字段或别名在准备阶段返回 422 `iceberg_query_unsupported`，不申请存储租约。纳管表仍整表拒绝 Develop 查询，包括使用别名或已有个人原值例外的查询。

显式选择按原生 ID、表 UUID、类型和可空性冻结。执行和结果回读必须匹配原语句的字段顺序、别名和显式选择标志。旧记录若缺少标志却使用选列语句，拒绝交付。字段同 ID 改名且旧名未被复用时，重新按 Meta 当前名称定位，保持原查询输出名。删除、同名重建、交换名称或结构不匹配均拒绝。

**Iceberg 读取委托。** Meta 在授权事实中附带 `iceberg_field_digest`，按列序对表 UUID、原生字段 ID、名称、标准类型和可空性计算摘要，独立于 Grant 的边界哈希。仅基础扫描、缺少字段身份或无法证明完整结构时，仍能核对表级授权边界，内容读取须先补齐深扫事实。

Manager 和 Develop 在各自的 Security 读取屏障内提交冻结的 `field_selection`、DataItem 指纹和保护状态。Develop 联邦读取仅允许已核实未纳管的来源。Manager 纳管预览在本地核验全部预览规则后提交共同的保护结构摘要和最早到期时间。System 信任经过服务身份认证的 Owner 对当前纳管状态的判断，在签发和一次性兑换时按同一租户、完整路径、当前 Grant 和 Meta 有序摘要核对源结构。仅 Develop 显式选列时附带完整的 `source_fields` 供 System 验证选择是源结构的子集，运行时只收到获准的有序字段。未声明支持选列的运行时无法兑换显式选列引用。纳管时还用原生字段身份重算 Security 结构摘要，并限制委托期限。保护规则、个人原值例外和脱敏执行均留在 Owner。System 不订阅 Security 规则流，读取请求不回调 Security。

Manager 的翻页游标固定有序字段摘要和首次快照。System 交付存储凭据前核对同一次 Polaris 响应中的当前结构。若 Meta 仍是旧结构，此时可能已向 Catalog 请求租约，运行时不会收到失配的凭据。读取中的改名、列重排、同名换 ID、类型或可空性变化均需重新冻结。保护结构摘要仍不区分列序，受保护字段身份或路径变化仍须按既有流程复核。

工作台按截止清原值并周期复核撤权，迟到响应不能恢复。历史不自动重查，重查不保证原快照，已发数据不可追回。清空、切换或退出时作废旧预检、确认、创建、结果、授权及导出观察，清对话框和等待。接收及保存 Blob 前检查取消，迟到响应不得更新页面、通知或轮询。后台沿历史读取及执行中的换引擎限制。

Develop 数据库连接继续使用 Common ORM 值过滤器：保留参数化 SQL 结构、耗时、行数与级别，不展开绑定值或驱动回显；错误链、事务和实际绑定值保持不变。旧运行日志与备份副本清理不属于本次产品开发范围。

### 10.3 Service `service_execute` 动作

REST Query／OGC Features 共用结构化内核的 `service_execute`。沿[共用准入](#请求准入与实际输出)先保护，再格式化及审计，suppress 同步移除值和字段事实。

**排序与令牌。** 按完整有效排序字段核血缘及规则，仅将排序字段推迟到 Go 变换。用原排序值生成随机 nonce 的 AEAD 不透明 cursor／feature ID，再保护、去除隐藏排序字段并格式化。其他字段可下推，拒绝旧明文签名令牌。CSV 和 GeoJSON 同样在保护后生成。

缺完整 PreparedQuery 读集或血缘的联邦、图查询，以及缺独立执行器的查询辅助、样例、瓦片或 `service_publish` 仍按资源级拒绝，不套用其他出口策略。

用户选择范围见[可选方式](#711-默认方式与角色可选方式)，候选、配置及准备见[Service 查询发布规范](../../service/docs/architecture/查询发布与执行.md#登录用户的角色脱敏选择)。发布快照只存输出契约，别名、候选和选项不构成源授权或新血缘。Go、PG、前端、Swagger 与正式登录 T4 分验。

预览绑定当前定义与最新请求，启动新请求清表及续页，失败显示原因。定义变化或停用作废请求，迟到响应不得改结果、错误、游标、通知或 loading。

### 10.4 Transfer `export` 动作

`export` 表达受保护数据离开源 DataItem，Transfer 任务类型仍为 `sync`。字段级保护只开放 bounded＋snapshot，须在映射、转换、空间处理和写出前按[共用准入](#请求准入与实际输出)执行。诊断及血缘不留原值。

| 路径 | 独立保护位置 |
| --- | --- |
| Native TablePipeline | 以服务端精确 ResourceLocator 和实时表结构核投影，在统一 `BatchData` 上保护，不按 engine_type 分支。 |
| 查询导出 | 消费同计划 ReadSet／OutputLineage。已验证可证明的 PG 查询及透明 MongoDB `$match/$unwind/$project/$sort` 管道；表达式沿 Provider 契约。 |
| MongoDB collection → `mongodb_extended_jsonl` | 核精确集合及当前 Meta 结构，保留 BSON 标量类型完成保护后再编码 Canonical Extended JSON，不反解析成品或借预览值。 |

未认证查询、raw copy、水位增量、Kafka 有界回放、连续／CDC 与其他编码源维持资源级拒绝，待字段、结构及屏障验证。

### 10.5 保护配置的展示与资源定位

字段详情分别展示当前投影方式及同步、检测／治理依据。默认基线与各出口 Policy 分行。展开参数与异常处理。Finding explanation 提供实际投影，只有配置则只展示配置。缺算法标不可用，不推断已应用或可读原值。

Manager“查看/配置”携标准 locator 进入既有 Security 页面。当前 User 先读 Meta item，再用纳管分页按精确身份查找。存在就打开原详情，明确不存在且有创建权限才打开纳管窗。不发送 action=enroll，不把错误或迟到响应当作无记录，不自动创建。读取按 security.enrollment.read 和 Meta 目录权限。

### Manager 内容检索与派生清理

索引写入显式区分 `technical_metadata` 与 `extracted_content`。前者只收 DataItem 身份、名称、路径、类型、字段结构及规模等 Meta 技术事实，无业务行、字段值、文件正文、预览或派生内容，不消费 search_index。表／集合只写技术事实。后者包含正文、预览及派生标题、作者、关键词、Metadata，走独立 search_index，按[共用准入](#请求准入与实际输出)核有效规则和执行器。禁止按 data_item_type 或空字段推断，也不回退原文。[文档正文受控样本](#文档正文受控样本) · [Manager 文档全文索引](#manager-文档全文索引)。

投影安装、换版、release 与启动重放均在 checkpoint 事务登记 purge，后置收敛旧全文和迟到写，沿[外部索引规则](#外部索引任务恢复与清理回执)核终态。核 Tenant／文档身份后，用白名单强类型技术事实完整替换，删除正文、派生值及旧字段。无技术快照只留合法身份，无文档不造占位，身份缺损继续隔离。不回读业务值或留副本。

purge 前只读失败可重排，已提交只按原回执。资源删除独立 delete，不改旧操作类型。`make test-manager-postgres` 的真实 PG／Meili 核技术与正文共存、未知字段、重启、缺失、原子认领和回执。T1 另核迟到写、丢回执、重排，真实 Online／HA 独立取证。

### Manager 文档全文索引

Manager 对 `extracted_content` 重算[正文快照哈希](#文档正文受控样本)，与本地投影一致后才执行 `search_index`。虚拟标量 `$document.text` 独立于引擎字段路径，保护整份全文索引载荷。执行器必须覆盖正文、预览、标题、作者、关键词、标签、描述及 Metadata 中的所有字符串，包括高亮所用内容与派生属性。

## 十一、Security API 契约

管理 API 核可信 User、Tenant、精确 Permission 及当前版本。路径及其专用约束如下。

| 方法 | 路径 | 作用 |
| --- | --- | --- |
| `GET/POST` | `/sensitive-data-types` | 列表/创建敏感数据类型；POST 必须携带 `default_protection`，并原子创建该类型初始等级的有效 ProtectionBaseline |
| `GET/PUT/DELETE` | `/sensitive-data-types/{id}` | 详情/完整更新/删除 |
| `GET` | `/definition-profiles` | 查询平台随版本提供的只读推荐定义方案 |
| `POST` | `/definition-profile-applications` | 显式、幂等地按稳定编码补齐当前 Tenant 缺失的推荐分类和等级；不覆盖已有同编码定义 |
| `GET/POST` | `/classifications` | 安全分类管理 |
| `GET/PUT/DELETE` | `/classifications/{id}` | 分类详情/完整更新/删除 |
| `GET/POST` | `/grades` | 安全等级管理 |
| `GET/PUT/DELETE` | `/grades/{id}` | 等级详情/完整更新/删除 |
| `GET/POST` | `/detectors` | 检测器管理 |
| `GET/PUT/DELETE` | `/detectors/{id}` | 检测器详情/完整更新/删除 |
| `GET` | `/detector-capabilities` | 查询当前平台版本内置的只读识别能力注册表 |
| `GET/POST` | `/protection-baselines` | 敏感数据定义内部的默认保护列表/补充其他等级规则；不对应独立产品页面 |
| `GET/PUT/DELETE` | `/protection-baselines/{id}` | 基线详情/完整更新/删除；删除 body 必须携带 `version`，写入与受影响投影重编译保持原子；当前初始等级基线不得停用、改绑或单独删除 |
| `GET/POST` | `/protection-enrollments` | 纳管列表/创建；GET 使用 `scope=current|released|all` 服务端分页筛选，默认 `current`；`released` 按退出完成时间倒序 |
| `GET` | `/protection-enrollments/{id}` | 纳管详情与激活进度 |
| `POST` | `/protection-enrollments/{id}/re-enrollments` | 携带已退出记录的 `version` 创建新的 ProtectionEnrollment；旧记录保持只读，目标已有未退出记录时冲突 |
| `POST` | `/protection-enrollments/{id}/releases` | 显式退出纳管，body 必须携带 `version` 和原因 |
| `POST` | `/protection-enrollments/{id}/discovery-executions` | 携带 `version` 显式创建一次有界重新发现执行并返回递增后的 `enrollment_version`；版本冲突与已有 pending/running 执行分别返回稳定 409 错误码 |
| `GET` | `/findings` | 敏感发现分页查询；支持按 Enrollment、来源快照、当前快照、复核状态、敏感类型和识别能力版本筛选，并返回目标资源快照、可选初审记录及后端组装的只读保护解释链 |
| `GET` | `/findings/{id}` | 不含原值的证据详情、可选初审记录及后端组装的只读保护解释链 |
| `POST` | `/findings/{id}/reviews` | 确认、调整或驳回 Finding |
| `GET` | `/discovery-quality` | 即时聚合识别质量摘要；可按 `sensitive_data_type_id` 过滤，使用 `security.finding.read`，不持久化第二份统计事实 |
| `GET` | `/protection-enrollments/{id}/components` | 实时读取并只返回尚未形成正式 Assessment、可人工指定的 Meta 当前组件，不返回业务值 |
| `GET/POST` | `/assessments` | 正式资源安全评估列表/从 Meta 当前组件人工创建正式评估；列表支持按 Enrollment 精确过滤 |
| `GET` | `/assessments/{id}` | 评估详情和修订历史 |
| `POST` | `/assessments/{id}/revisions` | 在同一评估聚合上形成新的正式修订 |
| `DELETE` | `/assessments/{id}` | 携带 `version` 和原因，追加 `not_sensitive` 修订以撤销当前正式结论，不删除历史 |
| `GET/POST` | `/protection-policies` | 保护策略列表/创建；列表可按 `enrollment_id` 精确筛选，创建产生首个不可变修订 |
| `GET/PUT/DELETE` | `/protection-policies/{id}` | 策略详情/完整更新/撤销；更新和撤销均携带 `version` 并追加不可变修订 |
| `GET` | `/protection-access-request-targets` | Manager 预览或 Develop 查询按 DataItem fingerprint 和明确出口查询当前用户可申请的字段、最近申请的有效状态和有效临时授权；自动发现但尚未形成正式 Assessment 的字段只返回不可申请原因 |
| `GET/POST` | `/protection-access-requests` | 当前用户分页查询自己的申请/从共享申请交互提交明确 scopes 集合的按用户原值访问申请 |
| `GET` | `/protection-access-requests/review-queue` | 必填 scope=pending 或 history。按申请人、资源／字段、时间过滤。history 另可按处理结果和授权状态筛选。过期不进 pending，本人不可自审。历史和 authorizations[] 见[审批与授权历史](#72-protectionaccessrequest-与-protectionexemption)。 |
| `GET` | `/protection-access-requests/{id}` | 审批人员按当前租户读取一条申请的最新状态与可审批性，用于版本冲突后的显式重新加载 |
| `POST` | `/protection-access-requests/{id}/decisions` | 另一名审批人员批准或驳回申请；批准期限不得超过用户申请期限和 30 天上限 |
| `GET` | `/protection-exemptions` | 治理人员分页查询审批后形成的临时原值授权 |
| `GET` | `/protection-exemptions/{id}` | 查询临时原值授权及不可变修订历史 |
| `DELETE` | `/protection-exemptions/{id}` | 携带 `version` 与原因提前撤销临时原值授权并原子重编译投影 |
| `GET` | `/protection-projections` | 面向治理人员的投影状态和 Owner 确认进度，不返回原值 |

管理列表用 `{data,total,page,page_size,total_pages}`，page_size≤100。创建 201，更新返新资源。写入用具体 snake_case DTO，资源及摘要的 `version`、人工评估 `enrollment_version` 均为 JSON 正整数、数据库 BIGINT，与 ID 或语义版本分开。冲突为 `409 resource_version_conflict`，无旧字段或 query 旁路。Exemption 只由审批产生，无直接新建、续期或重启用。

Runtime 身份见[认证规则](#十二permission认证与-swagger)。Catalog 页面以当前 User Bearer 直读 Security 权限感知摘要，Backend 不代理或复制。联邦摘要随首个实际展示交付。

## 十二、Permission、认证与 Swagger

Security 是以下 Permission 词族的唯一 owner：

```text
security.sensitive_data_type.*
security.classification.*
security.grade.*
security.detector.*
security.protection_baseline.*
security.enrollment.*
security.finding.read
security.finding.update
security.assessment.create
security.assessment.read
security.assessment.update
security.policy.read
security.policy.create
security.policy.update
security.policy.delete
security.protection_access_request.create
security.protection_access_request.read
security.protection_access_request.update
security.protection_exemption.read
security.protection_exemption.delete
security.protection_projection.read
security.protection_projection.update
security.audit.read
```

精确项归 `security/authorization/permissions.yaml`，均限 Tenant。治理用 tenant.security_manager，原值申请用 tenant.protected_data_requester 或同权限租户角色。Runtime 只授固定 Owner Service，update 仅推进自身单调 checkpoint。

管理 API 只认 canonical Bearer Tenant AuthContext，不收 Internal API Key、X-Tenant-ID、自报身份或 Cookie。Runtime Tenant 与 OAuth Client 由各 Owner 的 Tenant Service Token 派生：addp-manager、addp-transfer、addp-develop、addp-service、addp-graph。[五方屏障](#五纳管状态机与激活屏障)。

所有公开 API 必须使用中英双语 Swagger 注解，声明 `x-addp-auth-mode`、`x-addp-required-permissions`、完整请求/响应 DTO 与 `400|401|403|404|409|500|503` 中实际可能状态。Runtime 调用方必须依据 HTTP 状态和稳定 `error_code` 分支，不解析本地化 `error` 文案。实施后必须通过：

```bash
bash scripts/swagger/gen-swagger.sh security
bash scripts/swagger/check-route-coverage.sh security
cd common && go run ./authorization/cmd/manifest --coverage-report --repository-root ..
```

## 十三、共享包边界

| 路径 | 唯一职责 |
| --- | --- |
| `common/secretcipher` | 敏感配置值 AES-256-GCM 加解密；由现有 `common/security` 直接重命名，不保留转发包 |
| `common/dataprotection` | ProtectionProjection 值对象、严格校验、checksum、路径遍历和确定性保护算法 |
| `common/client/security.go` | Security Bearer-only Client、变化流和 acknowledgement 调用；不实现业务决策 |

`common/dataprotection` 唯一提供结构化脱敏算法目录、参数校验、类型匹配和执行。平台内置目录通过 Security `GET /protection-algorithms` 只读发布，沿用 `security.protection_baseline.read`，不增加租户可执行代码或第二套算法事实。

| 算法 | 输入与输出 | 参数 |
| --- | --- | --- |
| `addp.mask.keep_prefix_suffix/v2` | UTF-8 字符串 → 字符串 | `prefix_runes`、`suffix_runes`、`mask_rune` |
| `addp.mask.constant/v1` | string、int、bigint、float、double、bool → 同类型固定值 | `value`；字符串值限制 4096 字节，数值必须有限 |
| `addp.mask.sm3/v1` | UTF-8 字符串 → 64 位小写十六进制字符串 | 空对象；精确对原字符串 UTF-8 字节执行普通 SM3，不 trim、大小写转换、加盐或加密 |

算法用于动态输出与 Transfer 有界导出。null 原样保留；类型、参数、长度或 UTF-8 不合法时抑制或拒绝。普通 SM3 摘要仍可能被枚举匹配。

携带 geometry 字段的表沿属性保护链，几何字段只准 suppress 或 deny，按字段事实识别几何。容器 child、坐标扰动与瓦片脱敏尚未纳入。

基线与创建敏感类型使用 `parameters`、`allowed_algorithms`。启动迁移统一存量基线与 mask Policy 并删除旧 `keep_prefix/keep_suffix`。四个字段策略出口共用基线许可及异常值收紧规则；特殊派生规则见[剖析](#101-manager-profile-动作)和[全文索引](#manager-文档全文索引)。

`addp.mask.keep_prefix_suffix/v2` 只收非负整数 prefix_runes/suffix_runes 与单个 Unicode rune 的 mask_rune。UTF-8 输入须多于前后保留 rune 总数，逐个隐藏 rune 替换；类型、编码或长度错误执行 `invalid_value_effect`。算法无需手机号等格式，格式校验归检测规则。

`addp.mask.phone_occurrences/v1` 仅用于文档正文中精确 11 位 ASCII 数字片段，按 `exact_runes`、`character_class` 和固定 `replacement` 执行。结构化字符串的 keep_prefix_suffix/v1 由中央当前投影、历史变化、基线和本地存储一次性迁为 v2 并重算 checksum，运行只接 v2。

## 十四、Outdoor 手机号首个纵向切片

早期场景为 `Outdoor.Persons` 的 Manager 预览。Meta 按[类型化引用](#三类型化专业资源引用)扫描 fingerprint 和 `userInfo.phone`，Catalog 建档不参与激活。当时四个 Owner 安装初始门禁，Worker 用字段事实和必要受控样本生成 Finding。有效基线先编译临时 mask，正式确认后用 Assessment 修订。Manager 安装 active，在 Provider 后、HTTP 序列化前递归保护，其他三个旧 Owner 仍 enrolling deny，整体未 active。现行以含 Graph 的[五方屏障](#五纳管状态机与激活屏障)为准。

预览断言为 `13661384499` → `136****4499`，非 11 位 ASCII 数字候选 suppress。内部 MongoDB PreviewProvider／PreviewResolver 可读原始样本，原值不得进入公开响应、索引、剖析样例、日志、错误或 AI 上下文。服务端核 Locator，实际输出及剖析见[共用准入](#请求准入与实际输出)与[剖析](#101-manager-profile-动作)。

## 十五、迁移与旧路径删除

Standard 的 Classification、GradingLevel 和 Element Revision 的 `classification_id/security_level` 已退役，相关 API、Permission、Swagger、UI 与 Catalog／数据字典引用一并迁出。Security 拥有新的 SecurityClassification、SecurityGrade 和 ProtectionBaseline，开发测试重新创建治理事实，不转换旧 ID。原 `common/security` 的凭据加密由 `common/secretcipher` 承接，调用方迁移到唯一入口。

## 十六、测试与验收

Backend、Worker、Frontend、PG、Swagger、镜像按改动范围登记 Makefile、平台门禁与 workflow 路径。以下为最低判据，实际结果按固定运行证据认定。

[Online 数据保护场景](testing/scenarios/数据保护.md)维护正式身份及运行覆盖。

1. **生命周期及同步。** 未纳管走原出口、未初始化拒绝、初始门禁未齐停在 activating、enrolling 拒读。安装失败回滚，后置失败保留进度且不回执，重启接续 checkpoint。在途、过期、多资源、跨 Tenant 和最后一项 release 分验，release 为唯一解除方式，核全部必要 Owner 本次序号。[纳管状态机](#五纳管状态机与激活屏障) · [本地执行](#请求准入与实际输出)。
2. **实际出口。** Catalog 未建档仍验证 Manager 嵌套 object／array 的 `136****4499` 和无效非空值 suppress。缺投影、损坏、结构失配均拒绝。原值、样本、Token、凭据及请求正文不得进入日志、错误、Finding、execution metadata 或审计。
3. **治理与重新发现。** 核基线收紧、不可变修订、撤销回落；旧／新绑定、无关目标不编译与事务回滚。初始等级只影响未复核候选，Detector 阈值触发有界重新发现，正式 Assessment 不漂移。显式重发遇 pending／running 拒绝，结构 Hash 变化时仅匹配的 Assessment 续用，冲突继续保守保护。[定义传播](#73-保护定义变化的影响传播)。
4. **原值申请。** Manager 以当前投影展示字段，自动发现未复核提示“需先完成复核”。核本人、异人审批、所选出口原子签发与其他出口隔离。离线到期／撤权／评估换版回落默认，主体、结构、血缘及源权限仍须核，无直接创建、续期或管理员绕过。[原值审批](#72-protectionaccessrequest-与-protectionexemption)。
5. **API 与迁移。** 核版本、Tenant、Permission、Runtime 固定 Client Guard、Swagger、IAM。清理 Standard 旧治理入口及 `common/security` import 的检查覆盖代码、Swagger、i18n、测试和文档。
6. **真实运行。** `security-mysql-owner-protection` T4 经 Gateway 核同一命令创建唯一有效初始基线、非法配置整体回滚和探针清理。Manager、Develop、Service、Transfer 分列安装及实际执行。Graph 场景单独取证。

代码实施后的标准本地入口至少为：

```bash
make test-module MODULE=security
make test-platform
make test-changed
```

## 十七、后续范围

当前接入及验收按各专项。待办如下。

- 用途约束、角色／组织／服务主体直接原值授权和额外双人复核。
- 行过滤和单元格级任意策略 DSL；
- 可逆令牌化、假名化、静态脱敏产物和匿名化评估；
- [受控文本样本](#文档正文受控样本)以外的文档发现，以及图像、人脸、车牌、媒体和图数据敏感发现；
- 自动定时发现任务、TaskProvider 和 Orchestrator 编排；
- 把 Security 摘要写入 Catalog 搜索投影。
