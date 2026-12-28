# Asset 通用内核与 Service Provider 首期边界

**状态为已确认首期实施边界。** 本文记录 Asset 长期改造的设计基线和本批次首期落地范围，后续扩展仍需按公共契约和权限边界单独评审。目标是先用一个独立、真实可消费的资源类型验证 Asset 的通用内核，再决定是否把契约提升为跨模块正式规范。

## 1. 设计目标

Asset 负责面向消费的产品组合和运营事实，资源所属模块负责资源本身的解析、运行和最终访问裁决。Workbench、Catalog 和 Service 都是可选的资源提供方。Asset 在没有 Workbench 或 Catalog 时，仍能创建、发布、申请、审批和追踪一个由 Service 提供的产品。

首期只验证一条窄而完整的路径：

```text
Asset 产品发布
  → Service Query Service 资源解析与发布校验
  → 用户申请一个 query offering
  → Asset 审批并请求 Service 成员调用权
  → Service runtime 按当前身份、期限和撤销状态裁决
```

首期不承诺下载、导出、应用调用方、多个资源组合、Catalog 强制引用或跨服务部分成功。

## 2. Asset 与 Provider 的边界

Asset 不读取 Service 的内部表，也不复制查询配置、凭据或完整权限表。Asset 只保存发布和授权所需的最小引用事实。

| 事实 | Asset | 资源 Provider |
| --- | --- | --- |
| 产品名称、说明、运营状态 | 保存 | 可提供展示材料 |
| 发布版本及 offering | 保存 | 校验是否可消费 |
| 资源身份与契约摘要 | 保存引用 | 解释并返回规范描述 |
| 用户申请、审批、期限 | 保存 | 不代替审批 |
| 资源授权写入与撤销 | 记录请求和回执 | 执行写入、撤销和幂等 |
| 实际访问 | 不裁决 | Service runtime 结合 System 身份和资源状态裁决 |
| Catalog 条目 | 可选引用 | 不作为发布前提 |

Asset 内部可以先使用一个受控的 Provider 适配器接口。只有出现第二个真实 Provider 并验证相同语义后，才把交换对象提升为跨模块公共 API，避免先设计一个没有消费者的万能协议。

## 3. 类型化的资源引用

当前 `AssetComponent` 只保存 `catalog_entry_id`，不能表达没有 Catalog 的资源，也不能记录发布时的服务契约。建议在新发布层使用类型化引用，暂不把它写成无约束字符串。

```json
{
  "provider_module": "service",
  "resource_type": "query_service",
  "resource_identity": "53",
  "resource_version": "7",
  "contract_fingerprint": "sha256:...",
  "catalog_entry_id": null
}
```

其中：

- `provider_module` 和 `resource_type` 决定由哪个 Provider 解释引用。
- `resource_identity` 是 Provider 的稳定资源 ID，不使用名称作为身份。
- `resource_version` 记录 Provider 解析时观察到的资源修订。它不是 Asset 的发布版本，也不是权限版本。
- `contract_fingerprint` 是发布和运行时核验的契约摘要。它必须覆盖 offering 的操作、输入和输出边界。
- `catalog_entry_id` 只是可选发现和治理引用，缺失时不影响 Service 产品发布。

当前 Service 的 `QueryService.Version` 是编辑并发版本，不能单独证明不可变历史。首期必须同时保存契约指纹，并在首次发布、审批、履约和实际打开前核验当前 Service 描述仍符合该指纹。契约发生不兼容变化时，旧 offering 进入漂移阻断，不能静默指向新查询结果。

长期若要保证旧权益在服务升级后继续使用，Service 需要提供不可变的 consumer revision，或提供能够按 revision 运行的快照能力。Asset 不应自行复制 Service 的 SQL、字段和运行配置来补造这一能力。

## 4. 首期 Service offering

首期只定义一个 offering：

| 字段 | 建议值 |
| --- | --- |
| `offering_key` | `query` |
| `resource_type` | `query_service` |
| 允许操作 | 结构化查询 |
| 传输协议 | 复用 Service consumer descriptor 的 REST query |
| 授权主体 | 当前租户成员 |
| 使用方式 | 在线查询 |
| 期限 | 必须有明确 `expires_at` |
| 下载和导出 | 首期关闭 |
| OGC Features | 另设 offering，首期不混入 `query` |

同一个 Query Service 的 OGC Features、导出或下载具有不同的输出和风险边界。它们不能因为共享一个 Service ID 就自动获得相同授权。以后每种操作都应有独立 offering 和独立能力声明。

## 5. Provider 适配器的最小契约

下面是 Asset 内部首期适配器的语义草案，不是已经批准的 HTTP API。调用必须带租户、Asset 授权编号和幂等键，Provider 不能从资源 ID 猜测租户或主体。

### 5.1 解析与发布校验

`Resolve` 返回资源的规范描述，包括资源状态、资源修订、可用 offering、契约指纹和当前租户归属。

`ValidateOffering` 在发布和审批前分别执行，至少核对：

1. 资源属于当前租户，资源身份和类型匹配。
2. Service 处于可消费状态，consumer descriptor 能够正常生成。
3. `query` 操作存在，输入、输出、分页和格式边界完整。
4. 发布保存的契约指纹与当前描述一致。
5. Provider 具备期限和撤销能力，不能只返回一个“写入成功”而无法回收。

资源不可达、状态不明、契约漂移和能力缺失应分别返回可审计的失败原因。Asset 不能把超时推断为授权成功。

### 5.2 履约

`Grant` 的请求至少包含：

- Asset 租户和不可变授权编号
- offering 标识和资源引用
- `subject_principal_id` 与 `subject_membership_id`
- `valid_from` 与有限的 `expires_at`
- 发布时保存的 `contract_fingerprint`
- 资源方可审计的来源模块和原因
- 稳定幂等键

Provider 返回自己的 `grant_id`、实际生效状态、观察时间、实际期限和核验到的目标指纹。Asset 只有收到明确的生效回执才能把授权标记为有效。响应不明时保留“待核清”，禁止换新编号重发。

### 5.3 撤销

`Revoke` 使用 Provider 返回的 `grant_id` 和原始授权编号双重定位，带独立幂等键和撤销原因。资源当前下架、编辑或 Catalog 不可用，都不能改变已保存的撤销目标。

撤销结果至少区分：

- 已确认撤销
- 已提交但等待资源方确认
- 找不到原授权，需要人工核对
- 拒绝撤销或资源方不可达

Asset 不能把网络超时或找不到当前服务记录当作已撤销。

## 6. 主体与期限建议

### 主体

Service 现有调用权以 `tenant membership ID` 为主体，Asset 申请使用当前用户身份。因此建议：

- 资源授权的规范主体使用 `subject_membership_id`。
- 同时保存 `subject_principal_id` 作为审计快照和租户成员核对依据。
- 提交申请时冻结申请人的主体成员身份。
- 审批和履约前重新确认该成员仍属于同一租户且状态有效。成员变更不自动把旧申请转给新成员。
- 用户 ID 只用于申请人、审批人和审计，不直接替代 Service 的成员调用权主体。

如果未来一个用户在同一租户存在多个可选成员身份，应让申请明确选择成员身份，并在提交时锁定。首期可以沿用当前认证上下文的唯一租户成员，不新增选择页面。

### 期限

Asset 的 `expires_at` 必须进入 Service Provider 的授权事实，不能只存在 Asset 数据库。Service runtime 在每次查询时核对 `revoked_at IS NULL`、当前时间早于 `expires_at`、租户和成员身份一致，再叠加现有功能权限和资源保护策略。

现有 `query_access_rules` 只有撤销时间，没有来源和期限字段。建议由 Service 自己扩展其授权事实，至少增加：

- `expires_at`
- `source_module` 与 `source_authorization_id`
- Provider 生成的稳定 `grant_id` 或等价审计标识

Asset 不应直接写这张表。期限字段的新增和 runtime 语义属于 Service 公共契约，需单独确认后实施。首期先要求有限期限，暂不支持“永久有效直到撤销”，避免没有过期回收证据的长期权益。

## 7. 幂等和状态映射

Asset 授权编号是跨模块业务主键。Provider 侧建议使用如下唯一语义：

```text
(tenant_id, source_module, source_authorization_id, offering_key, subject_membership_id)
```

同一键重试且请求内容相同，必须返回同一 Provider grant。相同键但资源、主体、期限或契约指纹不同，必须返回冲突。撤销重试沿用原 grant，不重新创建授权。

Asset 与 Provider 的状态不能用一个布尔值互相覆盖。至少保留：

| Asset 状态 | 含义 |
| --- | --- |
| `approved_pending_fulfillment` | Asset 已批准，尚未得到资源方生效回执 |
| `active` | Provider 明确确认已生效，且当前期限未到 |
| `revocation_pending` | 已请求撤销，资源方尚未确认 |
| `revoked` | Provider 明确确认撤销 |
| `expired` | 期限已到，运行时不得继续使用。后台回收仍可待核 |
| `blocked_drift` | 当前资源契约与发布指纹不一致，禁止新增履约或使用 |
| `reconciliation_required` | 回执或目标不明，需要按原编号核查 |

这些状态用于记录事实和待办，不替代 Service runtime 的最终访问判断。

## 8. Asset 需要新增的内核事实

在确认公共语义后，Asset 内建议新增以下事实层，逐步替代当前组件和申请直接绑定当前资产的做法：

1. `asset_releases`。保存不可变的产品发布事实，包含发布时的文案、组件角色、可申请动作、责任人和状态。
2. `asset_offerings`。保存某个 release 可消费的 offering、类型化资源引用、契约指纹和期限规则。
3. 申请绑定 `release_id` 与 `offering_id`，并保存申请时的内容摘要和主体快照。
4. 授权绑定申请、release、offering，并保存批准范围、期限、Provider grant、履约回执和撤销状态。
5. 当前 `AssetComponent` 可以作为编辑草稿结构保留，不能继续作为已发布内容和历史授权的唯一事实。

首期不需要先设计多资源组合。一个 release 一个 offering 的单资源路径足以验证版本、主体、期限、幂等、漂移和撤销。

## 9. 验证顺序

设计确认后建议按以下顺序实施：

1. 先在 Asset 内用内存 Provider 走通 release、申请、审批、回执、撤销和重复重试，证明通用内核不依赖 Workbench 或 Catalog。
2. 用 Service Provider 的隔离适配器接入真实 Query Service consumer descriptor，验证租户、成员主体、契约指纹和资源状态。
3. 在 Service 自己的测试中验证期限字段、来源标识、重复 Grant、撤销和 runtime 过期拒绝。此步骤必须先确认 Service 公共 API 与权限模型。
4. 仅在上述路径通过后再决定是否开放 Catalog 可选引用、Workbench 应用 offering 或第二种资源类型。

## 10. 已确认的公共语义与后续边界

本批次按以下取舍实施。它们约束首期 Service Provider 接入，后续扩展不得直接放宽：

| 事项 | 建议 | 影响 |
| --- | --- | --- |
| 首期主体 | 以租户成员为授权主体，同时保留用户审计快照 | 与现有 Service 调用权一致，不把用户 ID 硬塞进成员授权 |
| 首期期限 | 必须有限 `expires_at` | 需要 Service 增加期限并在 runtime 强制判断 |
| 首期 offering | 只开放 REST structured query | 先验证一个真实消费闭环，下载、导出和 OGC 另行定义 |
| 服务契约变化 | 指纹漂移即阻断，重新发布后才恢复 | 当前 Service 没有不可变 revision 时，不能承诺旧版本继续运行 |
| 应用调用方 | 首期关闭 | 避免把 Workbench 的 owner grant 误当作用户成员调用权 |
| Catalog | 只做可选引用 | Asset 在 Catalog 不可用时仍可发布 Service 产品 |

其中 Service 增加期限、来源事实并让 runtime 强制执行已随本批次实现。不可变 consumer revision、第二种 Provider、多资源组合、下载导出和应用调用方仍保留在后续方案中，不在本批次展开。
