# Knowledge 源数据读取权限申请契约

## 背景

Knowledge 可以依据 Meta 目录权限知道一个文档的安全身份，但这不等于当前账号拥有原件读取权。关联、刷新、预览和引用回看都必须把当前用户令牌交给持有 Business 原件读取能力的 System/Manager 适配器复核，不能由 Knowledge 保存存储凭据或复制一套授权审批表。

当前已实现的边界如下。

- 没有 `meta.catalog.read` 时，Knowledge 不展示资源树，后端文档列表也拒绝访问。
- Meta 可见但原件读取被拒绝时，SourceReader 返回稳定错误码 `source_authorization_required`，Knowledge 不重试其他存储引擎、不降级读取，也不建立索引。
- 预览、关联、刷新、检索引用交付均沿同一源读取边界复核。

## 待由 System 提供的公共申请接口

Knowledge 前端需要一个由 System/IAM 持有的申请契约，而不是在 Knowledge 数据库中新增审批实体。

### 查询

`GET /api/v1/system/source-read-requests?engine_id={engine}&item_id={item}`

返回当前租户成员对精确 DataItem 的最新申请状态。响应至少包括：

| 字段 | 语义 |
| --- | --- |
| `request_id` | 申请身份 |
| `engine_id`、`item_id` | DataItem 精确身份 |
| `action` | 固定为 `read` |
| `status` | `not_requested`、`pending`、`approved`、`rejected`、`withdrawn`、`expired` |
| `requested_by` | 申请成员身份 |
| `decided_at`、`expires_at` | 审批和有效期事实 |

### 提交和撤回

`POST /api/v1/system/source-read-requests`

请求只包含 `engine_id`、`item_id`、`action=read` 和可选说明。System 必须按当前 AuthContext、租户、DataItem 指纹和既有授权状态复核，重复申请应幂等返回现有 pending 或 approved 记录。

`DELETE /api/v1/system/source-read-requests/{request_id}`

仅允许申请人撤回仍处于 `pending` 的申请。审批、签发和撤权继续由 System/IAM 既有授权流程负责。

## Knowledge 集成要求

在 System 契约落地前，Knowledge 只显示“当前账号没有原件读取权限，请向数据授权管理员申请”，不伪造提交按钮，也不把 Security 脱敏申请组件当作源读取申请。契约落地后，Knowledge 只负责调用 System 接口、展示状态和刷新结果，不能决定审批结果或直接签发 `read` Grant。

申请成功也不代表索引已经建立。用户仍须重新执行关联或刷新，关联路径要再次复核 Meta、System 和 Security 当前状态。
