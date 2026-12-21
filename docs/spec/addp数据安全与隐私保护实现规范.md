# ADDP 数据安全与隐私保护实现规范

版本：v1.0

更新日期：2026-10-09

概念与角色见[数据安全与隐私保护体系图](../concepts/addp数据安全与隐私保护体系图.md)。

控制面从[纳管状态机][doc1]和[字段策略][doc7]查起。消费端依次查[投影格式](Security投影同步与出口执行.md#八protection-projection-v5)、[同步与回执][doc4]、[本地执行][doc5]。[测试与验收](#十六测试与验收)区分规则检查、安装确认与实际出口验证。

## 一、适用范围与强制原则

Security 拥有分类分级、发现、评估、纳管、策略与投影。Standard 和 Catalog 不复制可编辑事实。Catalog 与 Security 可独立消费 Meta 的稳定专业引用，未建档不阻断。

Owner 在服务端按实际目标、结构、源权限与本地投影保护数据，准入和拒绝见[共用执行规则][doc2]。原值仅从[实际出口按人、字段和期限申请][doc3]。管理和申请限 Tenant Scope，功能资格取显式 Tenant Role Assignment，部门／项目组归资源策略。[角色与 Permission][doc6]。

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

Assessment 另冻源版本或结构指纹、观测时刻及快照 Hash。两类快照都排除完整 Meta attributes 和样本。资源消失或换版保留历史，Policy 待复核，Owner 按已同步的严格规则处理，失配时按[共用准入][doc2]拒绝，不按名、路径相似性或 Catalog 来源改绑。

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
| `active` | 全部必要 Owner 持久安装并确认当前修订 | 按[本地执行契约][doc5]裁决 |
| `releasing` | 发布显式 release，等待必要 Owner 确认 | 安装 release 前继续执行最后有效保护 |
| `released` | 保留历史和审计 | 纳管索引已随 release 原子移除 |

创建返回 `201/activating`。固定 Owner 契约统一派生门禁、动作、编译、传播、feed、回执和升级。Manager、Develop、Service、Transfer、Graph 都须确认各阶段本次发布序号，旧回执不得推进。前四方提供[可编辑字段动作][doc7]，Graph 仅提供[资源级 graph_read](Security投影同步与出口执行.md#查询保护的引擎范围排除)。Manager preview 和 Develop query 支持[原值审批][doc3]。新增 Owner 同步更新执行及一致性门禁。[投影变化流与回执][doc4]。

Tenant User 创建或重新纳管需 `security.enrollment.create`，退出需 `security.enrollment.update`。回执由[固定 Owner 服务身份][doc6]提交。

- **重新纳管。** 同事务锁定原 `released` 记录并核正整数 `version`，沿原冻结目标和快照创建新 `activating` 及初始门禁，递增原版本，保留退出历史。响应含 `source_enrollment_version` 和新 `enrollment`。界面展示冻结目标与旧退出记录，成功后更新原版本并打开新记录。已有活动记录返回 `409/protection_enrollment_already_active`，界面转到活动记录。
- **退出。** 提交 `version`、必填原因及 `basis=manual|no_supported_findings`，冻结 `release_basis`、`release_requested_by`、`release_requested_at` 和 `release_source_snapshot_hash`。零命中须在同一事务确认最近发现成功、当前快照无 Finding、无 pending／running 发现。证据不足返回 `409/no_supported_findings_release_unavailable`，关闭该动作并刷新，不切换 manual。
- **版本冲突。** 保留意图与输入，禁旧提交。用户显式加载最新 `GET /protection-enrollments/{id}` 后，重新纳管仍须原记录为 released。退出遇 releasing／released 则关闭，否则重填原因再确认。

安装回执与真实读取各自取证。[测试与验收](#十六测试与验收) · [Graph 保护场景][doc8]。

<a id="受保护资源治理与银行卡号元数据识别"></a>

### 受保护资源筛选与同步状态

先按 Tenant、生命周期、`resource_name`（full_name 字面子串，忽略大小写，最多 200 字符）、正整数 engine_id 和 state 筛选再分页，无需查询 Meta 或源。[银行卡号识别](Security发现与策略治理.md#六敏感发现执行)。

每 Owner 返回 `projection_state`、当前修订的 `acknowledged`、去重排序的 `rules[{action,effect}]`，无旧 effects 汇总。同步状态区分等待、字段／基础保护已同步和已解除，只证明安装与回执。独立展示 `valid_from`、`expires_at` 和同一服务端时点的 `validity=not_yet_valid|valid|expired|released`。到期不改纳管、回执或历史。

### 资源保护有效期

`protection_expires_at` 由全体[必要 Owner][doc1]共用。创建／重新纳管默认长期。`validity_mode=permanent|until` 中 permanent 的截止为空或省略，until 须为未来。响应含模式及可空截止。

`PUT /protection-enrollments/{id}/validity` 核 `security.enrollment.update`、Tenant、version 和模式，拒绝 releasing／released。改期、审计、投影及 feed 同事务。有发现用编译器，无则重发保守门禁。改期、原值申请／审批及重编译共用 Enrollment 行锁，事务内重读期限。重新发现或改策略不延期。

v5 必须含 `expires_at` 并计入 checksum，null 表长期，否则为非零且晚于 valid_from 的日期。旧协议、缺字段或非法日期拒绝。旧期限首次回填取该 Tenant 和 Enrollment 全部当前投影的最早有限截止，缺证或任一不可核验则迁移失败。中央转换与消费重放保留原修订日期，合法过期历史可安装并推进 cursor。[统一投影存储与回执][doc4]。

到期仍纳管，可治理并编译为 enrolling deny。显式延至未来或改长期经 feed 恢复。界面默认长期，提示到期拒读和服务端七天内到期，期限与同步独立，冲突保留输入且不重试。无自动续期或提醒调度。

[临时原值授权][doc3]的请求及批准均受资源期限与 30 天上限约束。Manager 目标的 `protection_expires_at` 长期省略，初值及上限取较早者。改期不改历史，以 `authorized_until` 显示实际截止。交付遵循[共用期限规则][doc2]。

**证据范围。** 存量期限回填的 SQLite／PG 回归限当时四个字段出口，核最早期限及原修订与位置。四出口有指定时点回归及 v13 Hosted 的短窗口自然到期、拒绝与恢复。365 天为编译器验证。图场景另核五方回执、Graph 读与纳管拒绝，Graph 自然到期待验。[有效期历史](../../security/CLAUDE.md#资源筛选银行卡识别与有效期) · [Graph 场景][doc8]。

## 六、敏感发现执行

敏感发现产生待评估事实，字段策略与原值例外分别审批。

<a id="文档正文受控样本"></a>[Security发现与策略治理](Security发现与策略治理.md) · <a id="71-protectionpolicy-首期语义"></a><a id="711-默认方式与角色可选方式"></a><a id="72-protectionaccessrequest-与-protectionexemption"></a><a id="73-保护定义变化的影响传播"></a><a id="七findingassessment-与唯一策略编译器"></a>[七、Finding、Assessment 与唯一策略编译器](Security发现与策略治理.md#七findingassessment-与唯一策略编译器)

## 八、Protection Projection v5

区分投影安装回执与消费时的实际裁决。查询、预览和搬运各自核验读取范围及输出。

[Security投影同步与出口执行](Security投影同步与出口执行.md) · <a id="存储升级与首次同步"></a><a id="批次安装与后置回执"></a><a id="九投影变化流与-owner-确认"></a>[九、投影变化流与 Owner 确认][doc4] · <a id="请求准入与实际输出"></a><a id="查询保护的引擎范围排除"></a><a id="101-manager-profile-动作"></a><a id="102-develop-当次原值结果与脱敏历史"></a><a id="103-service-service_execute-动作"></a><a id="104-transfer-export-动作"></a><a id="105-保护配置的展示与资源定位"></a><a id="manager-内容检索与派生清理"></a><a id="manager-文档全文索引"></a><a id="外部索引任务恢复与清理回执"></a><a id="十owner-本地执行契约"></a>[十、Owner 本地执行][doc5]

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
| `GET` | `/protection-access-requests/review-queue` | 必填 scope=pending 或 history。按申请人、资源／字段、时间过滤。history 另可按处理结果和授权状态筛选。过期不进 pending，本人不可自审。历史和 authorizations[] 见[审批与授权历史][doc3]。 |
| `GET` | `/protection-access-requests/{id}` | 审批人员按当前租户读取一条申请的最新状态与可审批性，用于版本冲突后的显式重新加载 |
| `POST` | `/protection-access-requests/{id}/decisions` | 另一名审批人员批准或驳回申请；批准期限不得超过用户申请期限和 30 天上限 |
| `GET` | `/protection-exemptions` | 治理人员分页查询审批后形成的临时原值授权 |
| `GET` | `/protection-exemptions/{id}` | 查询临时原值授权及不可变修订历史 |
| `DELETE` | `/protection-exemptions/{id}` | 携带 `version` 与原因提前撤销临时原值授权并原子重编译投影 |
| `GET` | `/protection-projections` | 面向治理人员的投影状态和 Owner 确认进度，不返回原值 |

管理列表用 `{data,total,page,page_size,total_pages}`，page_size≤100。创建 201，更新返新资源。写入用具体 snake_case DTO，资源及摘要的 `version`、人工评估 `enrollment_version` 均为 JSON 正整数、数据库 BIGINT，与 ID 或语义版本分开。冲突为 `409 resource_version_conflict`，无旧字段或 query 旁路。Exemption 只由审批产生，无直接新建、续期或重启用。

Runtime 身份见[认证规则][doc6]。Catalog 页面以当前 User Bearer 直读 Security 权限感知摘要，Backend 不代理或复制。联邦摘要随首个实际展示交付。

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

管理 API 只认 canonical Bearer Tenant AuthContext，不收 Internal API Key、X-Tenant-ID、自报身份或 Cookie。Runtime Tenant 与 OAuth Client 由各 Owner 的 Tenant Service Token 派生：addp-manager、addp-transfer、addp-develop、addp-service、addp-graph。[五方屏障][doc1]。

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

基线与创建敏感类型使用 `parameters`、`allowed_algorithms`。启动迁移统一存量基线与 mask Policy 并删除旧 `keep_prefix/keep_suffix`。四个字段策略出口共用基线许可及异常值收紧规则；特殊派生规则见[剖析][doc9]和[全文索引](Security投影同步与出口执行.md#manager-文档全文索引)。

`addp.mask.keep_prefix_suffix/v2` 只收非负整数 prefix_runes/suffix_runes 与单个 Unicode rune 的 mask_rune。UTF-8 输入须多于前后保留 rune 总数，逐个隐藏 rune 替换；类型、编码或长度错误执行 `invalid_value_effect`。算法无需手机号等格式，格式校验归检测规则。

`addp.mask.phone_occurrences/v1` 仅用于文档正文中精确 11 位 ASCII 数字片段，按 `exact_runes`、`character_class` 和固定 `replacement` 执行。结构化字符串的 keep_prefix_suffix/v1 由中央当前投影、历史变化、基线和本地存储一次性迁为 v2 并重算 checksum，运行只接 v2。

## 十四、Outdoor 手机号首个纵向切片

早期场景为 `Outdoor.Persons` 的 Manager 预览。Meta 按[类型化引用](#三类型化专业资源引用)扫描 fingerprint 和 `userInfo.phone`，Catalog 建档不参与激活。当时四个 Owner 安装初始门禁，Worker 用字段事实和必要受控样本生成 Finding。有效基线先编译临时 mask，正式确认后用 Assessment 修订。Manager 安装 active，在 Provider 后、HTTP 序列化前递归保护，其他三个旧 Owner 仍 enrolling deny，整体未 active。现行以含 Graph 的[五方屏障][doc1]为准。

预览断言为 `13661384499` → `136****4499`，非 11 位 ASCII 数字候选 suppress。内部 MongoDB PreviewProvider／PreviewResolver 可读原始样本，原值不得进入公开响应、索引、剖析样例、日志、错误或 AI 上下文。服务端核 Locator，实际输出及剖析见[共用准入][doc2]与[剖析][doc9]。

## 十五、迁移与旧路径删除

Standard 的 Classification、GradingLevel 和 Element Revision 的 `classification_id/security_level` 已退役，相关 API、Permission、Swagger、UI 与 Catalog／数据字典引用一并迁出。Security 拥有新的 SecurityClassification、SecurityGrade 和 ProtectionBaseline，开发测试重新创建治理事实，不转换旧 ID。原 `common/security` 的凭据加密由 `common/secretcipher` 承接，调用方迁移到唯一入口。

## 十六、测试与验收

Backend、Worker、Frontend、PG、Swagger 和镜像按影响登记 Makefile、平台门禁与 workflow。[Online 数据保护场景](testing/scenarios/数据保护.md)列正式身份与覆盖范围。下列判据须以固定运行证据核实。

1. **生命周期及同步。** 未纳管走原出口、未初始化拒绝、初始门禁未齐停在 activating、enrolling 拒读。安装失败回滚，后置失败保留进度且不回执，重启接续 checkpoint。在途、过期、多资源、跨 Tenant 和最后一项 release 分验，release 为唯一解除方式，核全部必要 Owner 本次序号。[纳管状态机][doc1] · [本地执行][doc2]。
2. **实际出口。** Catalog 未建档仍验证 Manager 嵌套 object／array 的 `136****4499` 和无效非空值 suppress。缺投影、损坏、结构失配均拒绝。原值、样本、Token、凭据及请求正文不得进入日志、错误、Finding、execution metadata 或审计。
3. **治理与重新发现。** 核基线收紧、不可变修订、撤销回落；旧／新绑定、无关目标不编译与事务回滚。初始等级只影响未复核候选，Detector 阈值触发有界重新发现，正式 Assessment 不漂移。显式重发遇 pending／running 拒绝，结构 Hash 变化时仅匹配的 Assessment 续用，冲突继续保守保护。[定义传播](Security发现与策略治理.md#73-保护定义变化的影响传播)。
4. **原值申请。** Manager 以当前投影展示字段，自动发现未复核提示“需先完成复核”。核本人、异人审批、所选出口原子签发与其他出口隔离。离线到期／撤权／评估换版回落默认，主体、结构、血缘及源权限仍须核，无直接创建、续期或管理员绕过。[原值审批][doc3]。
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
- [受控文本样本](Security发现与策略治理.md#文档正文受控样本)以外的文档发现，以及图像、人脸、车牌、媒体和图数据敏感发现；
- 自动定时发现任务、TaskProvider 和 Orchestrator 编排；
- 把 Security 摘要写入 Catalog 搜索投影。

[doc1]: #五纳管状态机与激活屏障
[doc2]: Security投影同步与出口执行.md#请求准入与实际输出
[doc3]: Security发现与策略治理.md#72-protectionaccessrequest-与-protectionexemption
[doc4]: Security投影同步与出口执行.md#九投影变化流与-owner-确认
[doc5]: Security投影同步与出口执行.md#十owner-本地执行契约
[doc6]: #十二permission认证与-swagger
[doc7]: Security发现与策略治理.md#71-protectionpolicy-首期语义
[doc8]: testing/scenarios/数据保护.md#graph-protection
[doc9]: Security投影同步与出口执行.md#101-manager-profile-动作
