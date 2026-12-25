# Knowledge 受控来源读取接口设计

## 目的

Knowledge 在没有 Manager 的部署中仍能读取经过当前用户授权的业务来源。System 提供唯一的受控读取边界，Knowledge 不直接连接业务存储，也不复制 Manager 的预览逻辑。

## 现状与缺口

System 已具备 `engineaccess.Service.PrepareExecutionSourceRead`、租户限定的 `EngineService.GetForConnection` 和统一插件 `ContentReadableProvider`。现有这些能力由 IAM 执行授权对象驱动，不能从 `locator` 和 `storage_ref` 直接推导授权。Meta 的 DataItem 身份与来源事实也通过独立客户端注入 System Runtime。当前尚未存在面向 Knowledge 的公共授权请求对象，因此直接复用 Manager 的 `storage-stream` handler 会绕过其 audience、权限和保护状态约束。

## 拟定调用链

1. Knowledge 以当前用户 Bearer 调用 `GET /api/v1/system/knowledge/source-stream`，携带 `locator` 和 `storage_ref`。请求只允许单个 DataItem 叶子。
2. System 解析 locator，要求 engine、path 和 `item_id` 完整，拒绝 Range、路径越界、空引用和多成员请求。
3. System 使用当前租户和用户身份向 Meta 查询该 DataItem 的来源 fingerprint、版本和完整组成。Meta 不返回正文。
4. System 将来源组成转换为 `ExecutionAuthorization`，audience 固定为 `knowledge`，调用 `PrepareExecutionSourceRead`。未配置 Meta 或授权事实不完整时直接拒绝。
5. System 在实际打开前重新核验租户、用户、授权版本、DataItem fingerprint 和 engine 生命周期。通过 `GetForConnection` 取得租户限定连接信息，经统一插件的 `ContentReadableProvider` 打开内容。
6. System 仅返回受限流，不返回连接凭据。响应设置 `Cache-Control: no-store`，保护状态不明或 Security 未提供证明时拒绝。

## 契约原则

- `storage_ref` 只能选择 Meta 已证明属于同一 DataItem 的叶子。
- Knowledge 不拥有业务存储凭据，不能绕过 System 直接访问对象存储或文件系统。
- Manager 缺席不影响该接口。Manager 存在时仍由其自有预览接口负责预览。
- Reader、Inference 和 Security 的增强能力由独立模块提供。缺失时保持传统知识库能力，保护状态不明时内容纳管保持拒绝。
- 接口实现前需要补充 Knowledge audience 的 `ExecutionAuthorization` 构造器和 Meta DataItem 来源查询客户端。当前没有这些公共契约，暂不注册返回成功的假接口。

## 最小测试矩阵

- 缺少 locator、storage_ref 或 item_id 返回 400。
- 非当前租户、无用户 Bearer、Meta 无法证明来源、保护状态不明返回 403。
- Range、越界 storage_ref、来源组成不完整返回 416 或 403，并且在拒绝前不调用插件 `OpenContent`。
- 当前用户授权版本变化或 engine 已删除时，打开前复核失败并返回 403。
- 仅在全部核验通过后调用 `ContentReadableProvider`，响应不缓存。
