# Cleanup 请求与授权

[返回-cleanup体系规范](addp-cleanup体系规范.md#五请求语义)

## 五、请求语义

System 冻结的中性请求包含以下字段。

| 字段 | 说明 |
| --- | --- |
| `task_id` | 本次 cleanup 任务 ID。 |
| `action` | `scan` 或 `execute`。 |
| `tenant_id` | 租户范围；全局清理使用显式全局语义，不能误用租户 0 作为兜底。 |
| `expected_modules` | 本次期望响应的 executor 模块列表。 |
| `based_on_scan` | execute 基于的 scan task ID。 |
| `cleanup_mode` | `logical_cleanup` 或 `physical_cleanup`；scan 可为空。 |
| `trigger_type` | `manual`、`scheduled` 或 `event`。 |
| `cause_event` | 自动触发时的生命周期事件摘要，例如 `engine.deleted`。 |
| `requested_by` | 发起用户。 |
| `requested_at` | 发起时间。 |
| `context` | 可选中性上下文，例如 engine / item / tenant lifecycle 目标。 |

请求排除模块表名与私有字段、bucket／prefix／tile cache key、删除 SQL 及 executor 内部策略开关。

### 持久队列与完成回执

Common、System 和十个 Owner 共用 `common.task_executions` 的状态与 lease。[固定源码、T1／PG 与缺口](../plan/ADDP任务执行管理统一收口专题.md#六剩余工作与共享环境)。

| 事实 | 归属与提交边界 |
| --- | --- |
| 请求及父子意图 | System 同受理事务冻请求 ID、Tenant、actor、action／mode、scope、cause、based_on_scan、参与者及确认摘要。预建一个父 pending，每 Owner 一个绑定 `parent_execution_id`、`source=system` 的子 pending。 |
| 去重 | 同父／同模块至多一子。scan 与 execute 各有父。重复事件按来源操作身份取原请求，同受理 ID 异意图拒绝，不合并不同的合法用户动作。 |
| 领取及外部操作 | 按[父子锁序](#父关闭与子领取协议)与[效果授权](#cleanup执行授权)。Owner 处理未领取、失联或未知。开始后按原 attempt 失败或核清，不自动重放；只读 scan 的恢复亦须独立证明。Graph 见[职责核对](#commonsystemgraph职责核对)。 |
| 结果及协调 | 对应 Owner 持当前 lease 随子终态冻结 `metadata.cleanup_receipt`，私有结果走[Owner 专业读取](addp-cleanup体系规范.md#owner-专业结果读取)。System 按当前父 lease 汇总并审计。重复受理和父恢复沿原子项、原 deadline；缺或迟到回执见[状态判定][doc1]。 |
| 显式重试 | 新父子执行关联前驱，重核确认和核清；原 Engine 删除流程不自动恢复。 |

`addp.cleanup-request/v1`、`addp.cleanup-receipt/v1` 各 ≤16 KiB，计数为 0–10^12 整数。模块按十个登记 Owner 排序去重。context 仅适用的 `engine_id`、`tenant_id`、`external_artifact_policy`。规范 JSON SHA-256 排除确认原文、凭据和专业正文。deadline 最晚受理后 24 小时，现行 scan／execute 分别 30 秒／5 分钟。

回执绑定版本、请求与确认摘要、子 execution、Tenant、module、parent_execution_id、attempt、action／mode、结果、安全原因、summary 和 impact；写入及汇总都核类型、身份、上限和摘要，保留 Common 观测 namespace。缺回执只记已知事实及缺项。

Common 管各 Owner 的 `cleanup_results` 和禁止更新触发器。MySQL 部署在所选 Owner 库准备并核触发器，binlog 受限沿部署入口的 DBA 清单。持久队列替代 Redis `cleanup.request` Stream、hash、watcher 和 GET 写状态，不派生定时发现或后台删除。

### 父关闭与子领取协议

本协议限 System 预建的 `cleanup → cleanup_executor`，与普通父子或 Graph `kg_build` 隔离。另见[安全展示][doc2]及[Owner 验证矩阵](testing/Owner补充门禁.md#graphcleanup-执行管理最小验证矩阵)。

#### 准入事实与时刻

P 为 `module=system + task_type=cleanup + source=system`，C 为 `module=当前Owner + task_type=cleanup_executor + source=system`，均 bounded。核冻结请求、Tenant、`parent_execution_id` 和参与模块。绝对 deadline 只限协调及新领取，子 lease 与外部停止独立。

| 锁后父事实 | 未领取 C | 已合法领取 C |
| --- | --- | --- |
| running、协调 lease 有效、严格早于截止且绑定完整 | 继续核 C 和 Owner 条件，齐备才领取 | 沿自身 lease、授权和领域条件 |
| pending，或非终态且协调 lease 缺失／过期，未到截止 | 暂缓，保留原 C | 不撤销所有权，父由 System 恢复汇总 |
| 父终态或已到截止 | 永久关闭新领取，Owner 可按未领取规则终结 | 沿合法 lease 核清及收尾 |
| 缺父、绑定不符或非法 deadline | 失败关闭，报完整性错误，不改绑定或用未领取拒绝原语 | 沿原 Owner 规则，不据坏绑定授权 |

领取提交后才启动。只有有效父 lease 可提交父 timeout。恢复不延期或重开；新动作重新受理并核原效果。

#### 锁顺序与提交规则

候选先读并固定身份。短 PG 事务按下表锁，P 只串行化领取与关闭。锁忙可跳过，不证明关闭、失败或空队列。

| 操作 | 锁序及原子提交 |
| --- | --- |
| System 父 claim／heartbeat／恢复 | P；保留请求、子集合及期限，不重发删除。 |
| Owner 首次 claim | P → C → 必需领域锁；按准入和[从未运行证明](#未领取子项的终结规则)核验，写 running、attempt、started_at、lease 与适用摘要。 |
| System 关闭／截止 | P；当前父 lease 只读完整公共子快照，固化结论、缺项、时刻及审计。无 C 写锁、私表或锁内 HTTP。 |
| Owner 拒绝未领取 | P → C；永久关闭且从未运行时按[条件规则](#未领取子项的终结规则)提交。 |
| 已领取的 heartbeat／结果／失联 | C → 必需领域锁；以本 attempt／lease 收尾，业务可原子效果、终态及回执同时提交。过期后按条件失败或核清，不回 pending 或反锁 P。 |

Common `ClaimCleanupChild` 只用 P→C 下的 `ClaimPending`／`RejectUnstarted`，禁 `ClaimNext` 先锁 C。跨父稳定排序，每事务只取同一对。齐锁后用数据库墙钟复核，最终条件更新到提交无外调；失败、超时、死锁一律回滚不派发。竞争验实际 SQL、关联及外键隐式锁。

#### 未领取子项的终结规则

Owner 在启动与监督时处理本域 C，离线可保留 pending。未领取例外只适用新协议预建、绑定不变、提交后才启动且无运行／操作证据的 C。旧 Redis、空字段或失联不足；pending0 已有效果属完整性异常。

| C 的事实 | 处理 |
| --- | --- |
| pending、attempt=0，started_at／completed_at／execution_time_ms 和 lease 均空，无运行体、操作、回执或效果，P 永久关闭 | 仅 Owner 条件提交 failed 及权威拒绝 completed_at，attempt／progress 保持 0，启动、耗时和 lease 留空。安全 error_details 区分父终态与截止。 |
| 从未运行，P 仅暂时缺协调 lease 且未到截止 | 等原父恢复或原截止，不改 C、身份或期限。 |
| 曾运行／恢复排队、attempt>0、有 lease 残留或操作事实，或证据不足 | 沿实际所有权及核清处理，不标为未开始。 |
| C 已终态或并发改变 | 不覆盖结果；重复拒绝只读，条件竞争失败不执行业务。 |

拒绝同事务保存安全原因与真实终态，保留冻结身份和观测 namespace。无 attempt、回执、影响摘要或停止证明，不推进 Engine 为 deleted，禁 `UpdateFields` 绕过。[安全展示][doc2]。

#### Common／System／Graph职责核对

Common 维护[公共锁序与围栏](#锁顺序与提交规则)，System 冻结请求并从公共子事实汇总，不进入 Graph 私表。

Graph 领取需领域锁时走 P→C→G→T/B，之后只走 C→G→T/B。先短事务关准入，锁外真实取消及核清；最终用当前 lease 原子提交 PG 清理、回执与终态，失败整笔回滚，不反锁构建 execution。未领取拒绝只改 C，领域准入和停止证据仍归 Graph。

### Cleanup执行授权

只接受 active Tenant 的可信 User。手动执行用当前 `system.cleanup.execute`，确认 Engine 删除的派生执行用当前 `system.engine.delete`，用途互斥。closed Tenant、`tenant.deleted`、缺可信 User 或权限均阻断，不复活 Membership 或借 PlatformToken。[持久绑定](#持久队列与完成回执)。

十个 Owner 用登记的 Tenant Runtime Client 和 `system.cleanup_authorization.execute`。System 复核原 User、Tenant、Membership、授权版本、用途、请求／确认摘要、P/C、Owner、action／mode、scope、attempt 和 lease。拒绝与依赖故障分列，均不派发。受理事务在子 EA 冻结 `cleanup_scope`、`audience=cleanup`、请求及父 UUID、完整 digest 与 Owner，最多一小时，冻结后不可改，恢复不延期；与 engine access、Ontology internal task、Manager source scope 互斥。无 User Bearer 持久化，不扩大原引擎六项权限或角色，连接另授权。

`POST /api/v1/system/execution-authorizations/{id}/cleanup-accesses` 分两阶段。两者 HTTP 限 5 秒、16 KiB，拒绝重定向、未知字段、多 JSON 值和绑定不符，响应仅绑定、阶段、attempt 与期限。

| 阶段 | 条件 |
| --- | --- |
| `stage=claim` | deadline 前的 pending／attempt0，无 token；HTTP 在 P→C 事务外，领取仍按公共锁序。 |
| `stage=effect` | 每次效果前核 running C 的当前 attempt／lease token，截止取 EA、用户／服务资格和 lease 最早值。领域提交仍核 C 围栏。 |

`common/cleanup.Run.PrepareExternal` 锁外复核原 User，短事务绑定准确 Owner 操作及 C 并封重发。提交后在本次截止内锁外调用；超时、取消、失权均不作停止证明，保留围栏和操作证据。最终用当前 lease 的独立 `Effect` 事务提交。

**Transfer 捕获连接。** `POST /api/v1/system/execution-authorizations/{id}/cleanup-engine-connection` 只接受同 Tenant `addp-transfer` 的 effect，按既有机器权限及 `execution_id`、`attempt`、`lease_token`、`scope`、字符串 `engine_id` 核验。System 在短事务按 P→C→Engine 锁：冻结用途须为 execute／physical_cleanup／engine.deleting／policy=delete，原 User 仍有权限，精确 Engine 仍 deleting，P running 且未到截止，P/C lease 与 C attempt 均有效。调用方不持 C 锁跨 HTTP。

响应含 `authorization_id`、`execution_id`、`tenant_id`、`attempt`、`scope`、`purpose=transfer.capture_cleanup`、`engine_id`、`expires_at` 和最小 Engine 连接（ID、Tenant、类型、生命周期、能力、连接），无 lease token。有效期取 EA、双方资格、P/C lease 与 deadline 最早值。事务内解密，锁后及返回前核墙钟及权限。仅当次内存用；审计只存用途与中性绑定，不进 metadata、回执、日志或证据，沿公共 HTTP 边界。普通连接仍拒绝 deleting／deleted。

Transfer 取连接后重核 C 与有效窗，在双截止内核登记 generation 的 Engine／locator／database／连接指纹和完整计划，才删 connector。逐步走 PrepareExternal 和原操作围栏，不回退普通连接，unknown 不重发。其他 active 源和直接任务删除用各自用途。

**安全失败阶段。** Common 在 C 当前 lease 只写闭集 `failed/terminal` 和既有 step，不延租、授权、终结或生成回执。Manager 沿原闭集；Transfer 包括 `transfer_cleanup_plan`、`transfer_cleanup_stop`、`transfer_cleanup_capture_plan`、`transfer_cleanup_capture_connector`、`transfer_cleanup_capture_source`、`transfer_cleanup_capture_group`、`transfer_cleanup_capture_topic`、`transfer_cleanup_capture_acl`、`transfer_cleanup_capture_history_topic`、`transfer_cleanup_capture_history_acl`、`transfer_cleanup_dlq`、`transfer_cleanup_commit`。仅原 User 可读、父子完整绑定且单一失败 step 一致时投影，无原始错误或产物身份。七项正式断言、成功报告和新 Hosted 单独确认沿[验收][doc3]。

### executor 参与范围

`expected_modules` 是当次必须响应的模块集合，不是在线实例数量，也不由 System 或 UI 硬编码。三类选择规则如下：

| 请求 | 集合来源 | 范围与失败边界 |
| --- | --- | --- |
| 通用 scan，未指定 scope | 从当前启用且有有效租约、可路由 Backend 的模块中，选择声明 `cleanup_executor.enabled=true` 的在线 Backend executor。 | 等待当次发现的集合；未发现任何 executor 时拒绝创建，不将空集合当作“全平台无待回收对象”。 |
| 通用 scan，显式指定 scope | 在上述可用集合内规范化模块名并去重。 | 只等待所选模块；未注册、未启用或当前不在可用集合中的模块会被拒绝，不因显式指定而纳入离线模块。成功只证明该范围，不代表全平台覆盖。 |
| Engine 删除预评估与权威复扫 | 从完整模块注册信息中，按实例 `metadata.capabilities.cleanup_executor.enabled=true` 与 `causes[]` 包含 `engine.deleting` 形成必选集合；不先过滤掉 down 实例。 | 不允许用 scope 缩小集合。每个必选模块都须有模块启用、状态为 up 且租约有效的 Backend executor；任一不可用或未发现支持者时拒绝创建评估，不退化为通用 scan 的在线子集。 |

`module_definitions` 记录安装及启用，心跳只提供运行状态及声明。严格评估依赖已登记实例的 cause；无声明的 Owner 不参与，不能据此证明无相关资源或全部覆盖。参与集合存 task、execution 和事件，execute 沿原 scan，范围外忽略且不得代答。

专项覆盖离线、失租、空集合、scope 拒绝、结果完整和复扫变化。通用及严格评估分验。[状态判据][doc1] · [复扫][doc4] · [运行验收][doc3]。

### Engine 删除影响模型

Engine 删除 scan 除可回收对象外，还必须报告不会被自动删除、但会因 Engine 退出而受影响的 owner 资源。公共结果只保存稳定的跨模块分类，模块私有表、字段和判断逻辑仍留在 executor 内部。

| 分类 | 语义 | 删除处理 |
| --- | --- | --- |
| `rebindable` | 用户创建且可显式更换 Engine 的任务、服务或配置。 | 保留原绑定；未重绑定时后续执行不可用，由 owner 提供显式重绑定入口。 |
| `will_disable` | 强绑定目标 Engine、删除后必须退出活跃路径的配置。 | 禁用或标记 `missing_engine`，不得因 Engine 删除物理删除定义。 |
| `will_delete` | Meta 快照、缓存、受管派生产物等可回收 owner 状态。 | 按 owner 策略物理回收。 |
| `running` | 当前仍在使用目标 Engine 的执行。 | 硬阻断删除，必须先等待结束或由 owner 显式取消。 |
| `external_artifact` | 位于外部 Engine 内且由 ADDP owner 明确登记的产物。 | 删除失败时硬阻断；显式放弃须满足[Engine 删除工作流][doc4]的权限与确认要求。 |

每个 executor 必须返回各分类数量和 `impact_digest`。Digest 由 owner 使用稳定资源 ID 和 disposition 计算，System 只比较摘要，不解释模块私有资源。模块可返回安全的 `management_path` 供 Console 跳转到 owner 页面处理依赖。

[doc1]: addp-cleanup体系规范.md#状态与通过判定
[doc2]: addp-cleanup体系规范.md#协调关闭与模块未开始的安全展示
[doc3]: addp-cleanup体系规范.md#十三运行态验收
[doc4]: addp-cleanup体系规范.md#engine-删除工作流
