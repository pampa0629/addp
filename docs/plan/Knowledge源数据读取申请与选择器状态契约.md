# Knowledge 源数据读取申请与选择器状态契约

## 1. 背景与边界

Knowledge 从 Meta 资源树选择业务文档时，需要区分三个事实。

1. `meta.catalog.read` 是查看目录和元数据的功能权限。缺少该权限时，Knowledge 不读取 Meta 资源树，也不展示资源名称、路径、fingerprint 或格式事实。
2. `manager.data_item.read`（以及 System 统一核验的当前源读取规则）决定当前用户能否读取原件。拥有目录读取权不代表拥有原件读取权。
3. 格式能被 Meta 识别不代表当前进程已经注册解析器，也不代表 Knowledge 可以建立可检索索引。只有 Meta canonical facts、Common 已注册 reader 和 Knowledge 解析契约同时满足时，文档才可选用。

Knowledge 不复制 Meta 的可见性判断、System 的 Grant 签发或 Common 的格式注册。Manager 可以提供预览入口，但 Knowledge 的基本工作路径只依赖 System、Meta、Common 和自身索引能力。

## 2. 选择器展示状态

资源树由 Common `ResourceTreePicker` 懒加载，Meta 负责返回当前账号可见的节点和数据项。Knowledge 只对可见数据项增加领域状态，不扩大 Meta 返回结果。

| 状态 | 前置事实 | 展示 | 可选 | 允许操作 |
| --- | --- | --- | --- | --- |
| `hidden` | 没有 `meta.catalog.read`，或 Meta 返回不可见 | 不展示 | 否 | 不发起树请求 |
| `metadata_only` | 有目录读取权，但当前源读取检查未通过 | 展示名称和格式，标记“没有原件读取权” | 否 | 可发起读取申请 |
| `request_pending` | 已提交相同源读取申请且仍待审批 | 展示待审批状态 | 否 | 查看申请状态，禁止重复提交 |
| `readable` | 当前源读取检查通过，格式能力完整 | 正常展示 | 是 | 预览、关联、刷新和检索 |
| `unsupported` | Meta facts 不完整，或 Common/Knowledge 没有可执行 reader | 不进入可选结果，可显示不可用原因 | 否 | 不读取原件，不提交索引 |
| `stale` | 源版本、Meta facts 或读取授权在操作前发生变化 | 立即撤销当前候选状态 | 否 | 重新检查后再操作 |

`metadata_only` 可以显示最小结构信息，但不能通过预览、关联、搜索或 citation 读取正文。所有实际读取前仍要由 System 按当前普通用户凭据复核。

## 3. 源读取申请公共契约（待 System 实现）

当前 System 已有以下能力，但语义不同，不能直接复用为普通用户申请接口。

- `POST /api/v1/system/engine-access/read-observations/current-source` 只做当前读取规则观察，且当前路由固定 Manager 受控凭据和 `manager.data_item.read`，不创建申请或 Grant。
- `POST /api/v1/system/engines/{id}/access_grants` 是有授权办理权限的账号显式签发 Grant，不是普通用户自助申请，Knowledge 不能代表用户调用它。
- Security 的 Protection Access Request 只处理保护/明文例外，不表示业务原件读取申请。

因此需要由 System 定义独立的、可被多个消费模块复用的源读取申请契约。建议路径和字段在 System 评审后固定，下面只给语义，不把候选路径当成已存在接口。

### 3.1 创建申请

由当前租户普通用户创建，Knowledge 只传业务意图和精确源身份，System 重新从 Meta 解析并核验边界。

```json
{
  "engine_id": 39,
  "item_id": 49855,
  "source_locator": "addp://engine/39/path/business/manual.pdf?type=object&item_id=49855",
  "library_id": "3",
  "purpose": "将文档纳入知识库并进行关键词检索",
  "reason": "业务手册需要供项目组检索",
  "requested_action": "read",
  "expiry_mode": "until_revoked"
}
```

System 必须重新核对以下事实，不能信任客户端自报值。

- 当前 User、tenant、membership 和有效功能权限。
- Meta item 的 tenant、engine、item、fingerprint、canonical format、data type、layout 和当前可见性。
- 申请人没有已生效的等价 read Grant，也没有待处理的同源同用途申请。
- 目标引擎允许该来源类型的 read 授权，申请范围不从精确 item 扩大到父目录或整引擎。
- `library_id` 仅作为业务用途和审计关联，不改变源授权范围，也不授予 Knowledge 服务身份读权。

成功只表示申请已登记，不返回源凭据、不直接签发 Grant。

### 3.2 状态查询

申请返回不可伪造的 `request_id` 和状态。建议状态为 `pending`、`approved`、`rejected`、`expired`、`cancelled`。`approved` 仍须在 Knowledge 每次实际读取前重新核验当前 Grant 和源版本，不能作为长期访问票据。

Knowledge 的轮询和页面刷新只读取当前用户有权查看的申请摘要，摘要不得返回其他用户的申请、审批意见中的敏感内容或引擎凭据。

### 3.3 审批与签发

System 负责把申请交给既有授权办理流程。审批人必须具备独立的 Grant 办理权限，不能由申请人自批。审批完成后由 System 原子写入 Grant 和审计事实，并将申请置为 `approved`。Knowledge 不接触签发凭据，也不写 `engine_access_grants`。

## 4. Knowledge 适配层

System 契约稳定后，Knowledge 增加一个内部 adapter，不在 Knowledge 中复制授权规则。

- `createReadRequest(item, purpose, reason)` 调用 System 创建申请。
- `getReadRequest(requestId)` 读取当前用户可见的状态。
- 选择器只使用 `request_pending` 和 `approved` 状态改变展示，不把状态当作读取许可。
- 预览、关联、刷新、检索和引用继续走现有 SourceReader/System source-stream，并在实际操作处复核。
- System unavailable、状态过期、Meta facts 漂移或申请身份不一致时 fail closed。

## 5. 与格式过滤的关系

选择器的可选条件不能从扩展名推断。必须同时满足：

1. Meta 返回 `item_type=object/file`、`data_type=document`、`layout=single` 和 canonical `format`。
2. Common 的格式注册表声明该 format 有可执行 `DocumentTextReader`，并且运行时已加载相应 plugin。
3. Knowledge 当前 parser/reader 能产生完整正文、稳定定位和可检索分块。
4. 当前用户通过 System 源读取检查，或者已经有待审批申请但不能选择。

缺少任一事实时，节点不能进入 Knowledge 关联候选。前端过滤只是体验优化，后端 `document_target`、SourceReader 和索引发布前仍需重复核验。

## 6. 分阶段实施

### 阶段一

- 保持没有 `meta.catalog.read` 时不请求、不显示资源。
- 让 `metadata_only` 节点显示明确的原件读取权限状态，禁止选择和预览。
- 把“申请读取权限”按钮接到未实现的 adapter 时必须显示不可用，不得假装提交成功；在 System 契约合入前不接内部 Grant API。
- 继续复用 Common `ResourceTreePicker`、`DocumentPreview`、Meta visibility 和 System source-stream。

### 阶段二

- System 合入源读取申请公共契约和审批/Grant 状态机。
- Knowledge 接入 adapter，补普通用户、待审批、拒绝、批准后撤权和重复申请测试。
- 申请状态变化后刷新候选，并在实际读取处复核。

### 阶段三

- 用合成 PDF、TXT、Markdown 和无读权限账号完成浏览器回归。
- 证明没有目录权限时无 Meta 请求，没有原件读取权时不读正文，批准后只在当前 Grant 有效期间可预览和索引。
- 记录本地测试、CI、主线、运行版本和浏览器验收，不把 HTTP 401/403 或 queued 检查当作通过。
