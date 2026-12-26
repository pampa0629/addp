# ADDP 数据安全与隐私保护实现规范

版本：v1.0 · [返回安全概念图](../concepts/addp数据安全与隐私保护体系图.md) · [返回授权上下文](addp授权上下文规范.md) · [返回投影同步](Security投影同步与出口执行.md)

本文是 Security 的正式实现契约。Standard/Catalog 不复制 Security 可编辑事实，Owner 在实际消费出口按本规范裁决。

## 1. 领域边界与身份

Security 负责分类分级、敏感发现、评估、纳管、ProtectionBaseline/Policy、AccessRequest/Exemption 和 Projection。所有对象绑定 Tenant、可信 AuthContext、Owner DataItem locator、engine_id、item_id、full_name、fingerprint 和可选 component_key。禁止保存 URL、物理表名、原始 locator、业务值或自报 Tenant。

Meta 负责核实 DataItem 身份、组成和字段事实，Security 不重新识别格式。Assessment 冻结源版本/结构指纹和快照 hash。资源消失、结构变化、Owner 不可达或授权失效时保留历史并拒绝自动改绑。

Security Backend/Worker 使用稳定服务身份和最小 Permission。Worker 只执行有界 `sensitive_data_discovery`，`source_task_id` 绑定 ProtectionEnrollment。零 Engine Instance 不阻断自身 Ready，但不代表发现/消费能力已就绪。

## 2. 业务对象与并发

`SensitiveDataType`、`SecurityClassification`、`SecurityGrade`、`Detector`、`ProtectionEnrollment`、`ResourceSecurityAssessment`、`ProtectionPolicy`、`ProtectionAccessRequest`、`ProtectionExemption` 使用服务端 `version`/不可变 revision。`DetectorCapability` 是平台只读注册表，租户不能提交代码、SQL、脚本或任意正则。Finding 是不可变观测，复核另建 Assessment 修订。Projection 是可重建编译产物，不可编辑。

创建敏感类型时，默认等级和完整 ProtectionBaseline 在同一事务原子写入。更新、撤销、重绑、期限和审批都做版本 CAS，冲突返回稳定 409，禁止旧请求自动重试。

## 3. 纳管状态机与激活屏障

```text
activating -> enrolling -> active -> releasing -> released
```

创建返回 `201/activating`。Manager、Develop、Service、Transfer、Graph 按固定 Owner 契约安装并确认当前修订，旧回执无效。四个字段级策略出口和 Graph 资源级保护分开，Graph 不等同于四出口字段策略。原值审批只允许 Manager preview 和 Develop query 的明确出口。

重新纳管锁定 `released` 记录、核 version、冻结目标/快照、创建新 `activating`，保留退出历史。已有活动记录返回 `protection_enrollment_already_active`。退出需 `version`、原因和 `basis`，零命中只有在最近发现成功、当前快照无 Finding 且无 pending/running 发现时才能走 `no_supported_findings`。`releasing/released` 再次退出不自动重放。

期限使用 `permanent|until`，计入 v5 checksum、投影和回执。到期仍保留纳管和历史，只把消费裁决置为拒读；显式延长或改长期需权限、版本和重编译。无自动续期。

## 4. 发现、评估与投影

发现只产生候选、置信度和非原值证据。人工确认、调整、驳回形成不可变 Assessment revision。Policy 只能在 Assessment、Owner、动作和有效期范围内收紧 Baseline。Projection 只面向单一消费 Owner，安装回执不等于消费时已授权，消费仍核当前用户、字段、出口、期限和版本。

撤权、到期、来源漂移、Owner 回执失败和投影落后均以稳定状态/错误表示，不能用空列表或页面隐藏伪装成功。Graph 激活/退出是纳管屏障的一部分，不能借清理删除历史审计。

## 5. 管理 API 组

正式路径统一为 `/api/v1/security`，核心资源包括：

- `/sensitive-data-types`、`/classifications`、`/grades`、`/detectors`、`/protection-baselines`；
- `/protection-enrollments` 及 `/re-enrollments`、`/releases`、`/discovery-executions`；
- `/findings`、`/reviews`、`/assessments`、`/revisions`；
- `/protection-policies`、`/protection-access-request-targets`、`/protection-access-requests`、`/decisions`；
- `/protection-exemptions`、`/protection-projections`、`/discovery-quality`、`/components`。

列表统一分页 `{data,total,page,page_size,total_pages}`，page_size≤100。写入使用显式 snake_case DTO、正整数 version/revision 和稳定错误码。Exemption 只能由审批产生，禁止直接新建、续期或静默恢复。Swagger、Permission Manifest、错误文案和前端路径必须与此处同步。

## 6. 权限与安全边界

Security 是 `security.sensitive_data_type.*`、`classification.*`、`grade.*`、`detector.*`、`protection_baseline.*`、`enrollment.*`、`finding.*`、`assessment.*`、`policy.*`、`protection_access_request.*`、`protection_exemption.*` 和 `protection_projection.*` 的唯一 Owner。管理 API 只接受 User Bearer + 当前 Tenant，Owner 服务身份只用于安装/回执。

日志、DTO、审计和通知不得包含 Token、原值、SQL、连接、路径、原始 payload 或私有异常。浏览器、Catalog 或 Service 只能读取当前用户安全投影，不能代理 Security 内部写接口。

## 7. 验收与后续范围

最低验收覆盖纳管/退出/重新纳管、版本冲突、四出口字段保护、Graph 屏障、默认脱敏、原值审批、撤权/到期、Owner 回执、敏感信息保护和清理。CI/T2/页面通过不替代真实出口 Hosted。外部 IdP、完整静态加密、长周期投影、复杂聚合、角色调度身份和真实生产证书等未覆盖项沿证据专题维护。


## 兼容旧链接

以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。

<a id="101-manager-profile-动作"></a>
<a id="102-develop-当次原值结果与脱敏历史"></a>
<a id="103-service-service_execute-动作"></a>
<a id="104-transfer-export-动作"></a>
<a id="105-保护配置的展示与资源定位"></a>
<a id="71-protectionpolicy-首期语义"></a>
<a id="711-默认方式与角色可选方式"></a>
<a id="72-protectionaccessrequest-与-protectionexemption"></a>
<a id="73-保护定义变化的影响传播"></a>
<a id="manager-内容检索与派生清理"></a>
<a id="manager-文档全文索引"></a>
<a id="一适用范围与强制原则"></a>
<a id="七findingassessment-与唯一策略编译器"></a>
<a id="三类型化专业资源引用"></a>
<a id="九投影变化流与-owner-确认"></a>
<a id="二模块运行角色与基础设施"></a>
<a id="五纳管状态机与激活屏障"></a>
<a id="八protection-projection-v5"></a>
<a id="六敏感发现执行"></a>
<a id="十owner-本地执行契约"></a>
<a id="十一security-api-契约"></a>
<a id="十七后续范围"></a>
<a id="十三共享包边界"></a>
<a id="十二permission认证与-swagger"></a>
<a id="十五迁移与旧路径删除"></a>
<a id="十六测试与验收"></a>
<a id="十四outdoor-手机号首个纵向切片"></a>
<a id="受保护资源治理与银行卡号元数据识别"></a>
<a id="受保护资源筛选与同步状态"></a>
<a id="四security-业务对象"></a>
<a id="外部索引任务恢复与清理回执"></a>
<a id="存储升级与首次同步"></a>
<a id="批次安装与后置回执"></a>
<a id="文档正文受控样本"></a>
<a id="查询保护的引擎范围排除"></a>
<a id="请求准入与实际输出"></a>
<a id="资源保护有效期"></a>
