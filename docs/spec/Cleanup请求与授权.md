# Cleanup 请求与授权

[返回 cleanup 体系规范](addp-cleanup体系规范.md#五请求语义)

## 五、请求语义

System 受理的中性请求只包含以下事实，不暴露模块表名、私有字段、bucket/prefix、tile key、删除 SQL 或内部开关。

| 字段 | 约束 |
| --- | --- |
| `task_id`、`action` | `scan` 或 `execute`。 |
| `tenant_id`、`context` | 租户或显式全局范围，context 只允许适用的 engine/item/tenant 生命周期目标。 |
| `expected_modules` | 本次必须响应的 executor 集合。 |
| `based_on_scan`、`cleanup_mode` | execute 的 scan 来源，模式为 `logical_cleanup` 或 `physical_cleanup`。 |
| `trigger_type`、`cause_event` | `manual`、`scheduled` 或 `event` 及中性事件摘要。 |
| `requested_by`、`requested_at` | 发起用户和时间。 |

### 持久队列与完成回执

Common、System 与 Owner 共用 `common.task_executions` 的状态、attempt 和 lease。[固定源码、T1/PG 与缺口](../plan/ADDP任务执行管理统一收口专题.md#六剩余工作与共享环境)。System 在同一受理事务冻结父 pending、Tenant、actor、scope、cause、参与模块和确认摘要，为每个 Owner 建立一个 `parent_execution_id` 绑定的子 pending。父、模块和 action 组合去重，异意图拒绝，不能合并不同用户动作。

Owner 按[父关闭与子领取协议](#父关闭与子领取协议)领取。业务效果、结果回执和终态以当前 lease 原子提交，私有结果只经 [Owner 专业结果读取](addp-cleanup体系规范.md#owner-专业结果读取) 投影。缺回执只记录已知事实和缺项。显式重试新建父子执行并关联前驱，Engine 删除不会自动恢复原执行。

`addp.cleanup-request/v1` 与 `addp.cleanup-receipt/v1` 各不超过 16 KiB，deadline 最晚为受理后 24 小时，现行 scan/execute 上限分别 30 秒和 5 分钟。计数为 0–10^12 整数，规范 JSON 的 SHA-256 不含确认原文、凭据或专业正文。持久队列替代 Redis cleanup Stream/hash/watcher，禁止由队列推导定时删除。

### 父关闭与子领取协议

协议只适用于 System 预建的 `cleanup → cleanup_executor`，与普通父子执行和 Graph `kg_build` 隔离。P 为 System bounded cleanup，C 为 Owner bounded cleanup_executor。领取前核对请求、Tenant、父 ID、模块绑定和绝对 deadline。父 deadline 只约束协调和新领取，子 lease 与外部停止独立。

| 父事实 | 未领取 C | 已合法领取 C |
| --- | --- | --- |
| running、lease 有效且未到截止 | 复核 Owner 条件后领取 | 按自身 lease、授权和领域条件收尾 |
| pending 或协调 lease 缺失，未到截止 | 保留 C，等待恢复 | 不撤销所有权，由 System 恢复汇总 |
| 父终态或已到截止 | 永久关闭新领取 | 按原 lease 核清并收尾 |
| 父缺失、绑定不符或 deadline 非法 | 失败关闭并报完整性错误 | 不以坏绑定授权，沿 Owner 规则核清 |

领取事务按固定锁序执行。System 操作锁 P，Owner 首次 claim 锁 P→C→领域锁，Owner 结果锁 C→领域锁。关闭父时只读完整公共子快照，不锁私表、不锁内 HTTP。所有条件在提交前以数据库墙钟复核，失败、超时和死锁回滚。锁忙可跳过，不能解释为关闭或成功。

未领取拒绝只适用于预建、绑定不变、`attempt=0`、`started_at/completed_at/execution_time_ms/lease` 全空且无运行、操作、回执或效果证据的 C。该情况下 Owner 才能提交安全 `failed`/`completed_at`，保持 attempt/progress 为 0。曾运行、恢复排队、残留 lease、证据不足或并发变化时必须按实际所有权核清，不得标记为未开始。缺停止证明、影响摘要或回执时不得推进 Engine 为 deleted，禁止用 `UpdateFields` 绕过。

Common 维护公共锁序和围栏，System 冻结请求并汇总，Graph 只管理领域锁与效果。Graph 的典型顺序为 P→C→G→T/B，锁外完成真实取消，最终以当前 lease 原子提交清理、回执和终态。

### Cleanup执行授权

手动执行只接受 active Tenant 的可信 User，并使用当前 `system.cleanup.execute`。Engine 删除派生执行只使用 `system.engine.delete`，两种用途互斥。closed Tenant、`tenant.deleted`、缺 User 或缺权限均阻断，不能复活 Membership 或借 PlatformToken。

Owner 使用登记的 Tenant Runtime Client 和 `system.cleanup_authorization.execute`。System 冻结 User、Tenant、Membership、授权版本、用途、P/C、Owner、scope、attempt、lease、`audience=cleanup` 和 digest，最长一小时，恢复不延期。不得持久化 User Bearer，不扩大原引擎权限或角色。

`POST /api/v1/system/execution-authorizations/{id}/cleanup-accesses` 分 `claim` 与 `effect` 两阶段。请求体限 16 KiB，HTTP 限 5 秒，拒绝重定向、未知字段、重复 JSON 和绑定不符。

| 阶段 | 约束 |
| --- | --- |
| `claim` | deadline 前的 pending、attempt=0 且无 token；HTTP 在 P→C 事务外，领取仍走公共锁序。 |
| `effect` | 每次效果前核当前 C attempt/lease token，并取 EA、User/服务资格、P/C lease 和 deadline 的最早值。 |

`PrepareExternal` 锁外复核 User，短事务绑定准确 Owner 操作并封重发。提交后锁外调用，超时、取消或失权不构成停止证明。最终以当前 lease 的独立 `Effect` 事务提交。

#### Transfer 捕获连接

`POST /api/v1/system/execution-authorizations/{id}/cleanup-engine-connection` 只服务同 Tenant 的 `addp-transfer` effect。System 在 P→C→Engine 锁内核对 `execution_id`、attempt、lease、scope、字符串 `engine_id`、用途 `execute/physical_cleanup/engine.deleting/policy=delete`、原 User 权限、Engine 正处于 deleting 及 P/C lease。调用方不得持 C 锁跨 HTTP。

响应只含授权 ID、execution、Tenant、attempt、scope、用途、Engine ID、过期时间和最小连接信息，不含 lease token。连接仅在当次内存使用。Transfer 需重新核 C 与窗口，登记 generation、Engine、locator、database、连接指纹和完整计划后才能删除 connector。unknown 不重发，普通连接拒绝 deleting/deleted。

#### 安全失败阶段

Common 只在当前 lease 写入闭集 `failed/terminal` 和既有 step，不延租、扩权或生成伪回执。Manager 沿同一闭集。Transfer 失败阶段固定为 `transfer_cleanup_plan`、`transfer_cleanup_stop`、`transfer_cleanup_capture_*`、`transfer_cleanup_dlq` 和 `transfer_cleanup_commit` 等登记值。只有原 User 可读、父子完整绑定且单一失败阶段一致时才投影安全错误。七项正式断言和 Hosted 结果沿[验收](addp-cleanup体系规范.md#十三运行态验收)核对。

### executor 参与范围

`expected_modules` 不是在线实例数量，也不能由 UI 硬编码。

| 请求 | 参与集合 | 失败边界 |
| --- | --- | --- |
| 通用 scan，未指定 scope | 当前启用、有有效租约、可路由且声明 `cleanup_executor.enabled=true` 的 Backend executor。 | 无 executor 时拒绝创建，不把空集合当作全平台无对象。 |
| 通用 scan，显式 scope | 上述可用集合中的规范化模块名。 | 未注册、未启用或离线模块拒绝，成功只代表所选范围。 |
| Engine 删除预评估/复扫 | 依据完整登记实例的 capability 和 `causes[]`，不先过滤 down。 | 每个必选模块都须 up 且租约有效，缺一即拒绝，不退化为在线子集。 |

`module_definitions` 表示安装和启用，心跳只表示运行状态及声明。严格评估按实例 cause 形成集合，未声明 Owner 不参与，不能据此证明无资源或全平台覆盖。范围外结果不得代答。专项验收应覆盖离线、失租、空集合、scope 拒绝、结果完整和复扫变化，见[状态判据][doc1]、[复扫][doc4]和[运行验收][doc3]。

### Engine 删除影响模型

Engine 删除 scan 还要报告不会自动删除但会受影响的 Owner 资源。公共结果只保存跨模块稳定分类，私有字段和判断留在 executor。

| 分类 | 处理 |
| --- | --- |
| `rebindable` | 保留原绑定，未显式重绑时后续执行不可用。 |
| `will_disable` | 禁用或标为 `missing_engine`，不物理删除定义。 |
| `will_delete` | 按 Owner 策略物理回收。 |
| `running` | 硬阻断 Engine 删除，先等待或显式取消。 |
| `external_artifact` | 删除失败时阻断，放弃需额外权限与确认。 |

每个 executor 返回分类数量和 `impact_digest`。Digest 由 Owner 使用稳定资源 ID 和 disposition 计算，System 只比较摘要。可选 `management_path` 供 Console 跳转 Owner 页面。

[doc1]: addp-cleanup体系规范.md#状态与通过判定
[doc2]: addp-cleanup体系规范.md#协调关闭与模块未开始的安全展示
[doc3]: addp-cleanup体系规范.md#十三运行态验收
[doc4]: addp-cleanup体系规范.md#engine-删除工作流
