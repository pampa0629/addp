# ADDP Transfer同步执行规范

[返回任务体系规范](../addp任务体系规范.md)

定义 Transfer sync 的正交配置维度、bounded / continuous 边界、状态推进与观测要求。数据库捕获见[CDC](Transfer数据库CDC.md)，业务 Kafka 的拒绝记录与重放见[Kafka 与 DLQ](Transfer-Kafka与DLQ.md)。

[Transfer 同步执行契约](#transfer-同步执行契约) · [bounded 领取与定时触发](#bounded-领取与定时触发) · [continuous 主契约](#transfer-continuous-sync-v1-契约) · [continuous 领取与会话交接](#continuous-领取与会话交接) · [来源配置与目标提交](Kafka连续消费与位点.md#continuous-来源配置与目标提交) · [采样与健康诊断][doc2] · [通用告警规则](连续同步告警与投递.md#通用执行告警规则与统一评估) · [通知与渠道投递][doc3] · [观测信号、告警与过程事件][doc4] · [进度观测与编排边界](#进度观测与编排边界) · [任务状态、执行身份与运行租约](#任务状态执行身份与运行租约) · [停止与标准取消](#任务级-pausestop-与标准取消) · [自动恢复契约](#continuous-自动恢复退避与-circuit) · [首次扫描契约](#continuous-首次扫描与-claim) · [验证与历史证据](#验证与历史证据入口)

### Business Kafka 源读取

普通用户启动、恢复或请求有界回放，须有 `transfer.task.execute` 和所选 topic 当前读取权。Worker 沿同租户持久执行复核冻结来源、发起人、成员关系、授权版本和运行租约。自动恢复继承原来源。服务身份与用户重新登录均不能代替 Grant，用户凭据不落库。CDC 的 Infra Kafka 路径不变。

打开流、每批拉取前后及交付前向 System 复核。撤权、到期或无法核实时停读并释放 Reader，未交付批次不推进断点。拒读则暂停，恢复前重验。核验暂不可用沿故障策略，每次重试重新核权。已提交目标和位置沿原幂等账本。Broker 请求无法追回，预取不保证交付。

## Transfer 同步执行契约

Transfer `sync` 的稳定语义由以下正交维度表达：

| 维度 | 字段 | 稳定取值 |
| --- | --- | --- |
| 执行边界 | `config.runtime.boundary` | `bounded` / `continuous` |
| 装载方式 | `config.load.mode` | `snapshot` / `incremental` |
| 变化识别 | `config.load.change_detection.type` | `watermark` / `manifest` / `kafka` / `cdc`（按已实现能力开放） |
| 目标应用 | `config.target.policy.apply_mode` | `replace` / `append` / `upsert` / `upsert_delete`（按目标 Provider 能力开放） |

约束：

1. `manual` / `scheduled` 仍只表示 execution 触发方式；`realtime`、`stream`、`micro-batch` 不得进入 `trigger_type` 或伪装成已实现的 Transfer 执行能力。
2. bounded execution 必须具有冻结上界；continuous execution 必须由专用长驻 runtime 承担，不能把无限循环塞入一次性队列任务。
3. watermark 增量必须使用稳定单字段或复合游标：`tie_breaker=[]` 的单字段游标只保证 insert，非空 tie breaker 的复合游标 `(watermark_field, tie_breaker...)` 保证 insert/update；读取区间统一为 `(committed_position, execution_upper_bound]`，两种模式都不支持物理删除，不得称为完整 CDC。
4. 增量 committed position 归 Transfer 私有同步状态，不能写入任务定义或用 execution checkpoint 代替。只有目标批次成功提交后才能通过 CAS/fencing 推进同步状态。
5. 同一增量任务默认只允许一个 active execution 推进主状态；任务 claim 与 pending execution 创建必须在同一数据库事务中完成。
6. resume 创建新 execution 并从 committed position 继续；replay 是独立执行参数且永不推进主状态。PostgreSQL/MySQL/OceanBase/TiDB/openGauss watermark 只支持 resume，不支持 replay，OceanBase/TiDB/openGauss 限非空间表。
7. TaskProvider capability 只能声明已真实实现并验证的边界；不具备真实 worker 中断、资源释放和一致落库能力时必须 `supports_cancel=false`，也不得保留只改数据库状态的伪取消入口。

## Bounded 领取与定时触发

本地和 Compose 的资格取自 System 注册状态。待实施的企业试点沿用下列 Transfer 事务与执行租约，资格来源和停领时刻按[控制面契约][doc5]判定。

| 职责 | 每笔新工作发起前 | 数据库提交的结果 |
| --- | --- | --- |
| 独立 bounded Worker | 每个执行槽在领取一条 `pending` 前检查本进程的 Worker 资格。停领后，队列中的任务可供其他有资格的 Worker 领取。 | Transfer 原子领取并取得本次 `attempt` 和 `lease_token`，事务成功后才开始执行。Scheduler 停触发期间，Worker 仍可消费已有的 `pending`。 |
| Backend 内嵌 Scheduler | 每个到期项在发起触发事务前检查所在进程的 Scheduler 资格，包括已扫描且正在核验授权的候选项。 | Transfer 按既有授权及任务启用、到期和并发条件，在同一事务创建 `pending` 并推进 `next_run_at`。即使所有 Worker 都已停领，调度事务仍可提交。未发起或回滚的触发保留原到期项，恢复后沿用原调度规则。 |

治理失联或资格撤销只关闭新工作入口。已领取的任务在其业务授权、截止时间和当前 execution 租约均允许时，可用原 attempt 继续执行、续租、写进度和终态。执行租约失效时，旧 Worker 停止推进，续租、进度和终态写入按数据库权威时间、当前 attempt 和 token 拒绝。Transfer 对过期的 bounded running execution 按现有策略收敛为失败，后续按任务支持的显式重试规则处理，不能因治理恢复自动重放。

正常退出时按 Transfer 的停机语义中断或收敛在途运行。只有持有效执行租约才可提交相应终态；未能合法提交的 running 记录走既有过期恢复。收到退出信号本身不能写入 `cancelled`，执行租约也不承诺外部已提交效果可回滚。数据库时钟和写入规则见[公共执行租约规范](执行记录与租约.md#公共写入入口与权威时间)。试点证据见 [Transfer 后台工作资格试点验收](../testing/scenarios/部署与执行恢复.md#transfer-后台工作资格试点验收)。

## Transfer continuous sync v1 契约

continuous execution 表示一次长期运行的 runtime session，不是把 bounded executor 放进无限循环。正式实现必须使用 Transfer 独立 continuous worker/supervisor；`transfer-bounded-worker` 只通过 PostgreSQL claim 承担 bounded execution。

### continuous 领取与会话交接

本地和 Compose 的 continuous supervisor 在**每次发起 `ClaimNext` 前**检查本进程的 System 注册状态，包括同一轮填充的每个空闲槽。首次启动、用户恢复和自动恢复均经此入口。待实施的企业试点沿用同一检查位置，按本进程的 `continuous_sync` 职责、确认截止时间和退出状态判定资格。已经发出的领取以数据库提交结果确定归属。已领取会话的下一次 poll 属于同一会话。资格来源与撤销规则见[控制面契约][doc5]。

| 事件 | 新会话与在途会话的处理 |
| --- | --- |
| 明确撤销领取资格，或治理链路中断 | 收到撤销即停止发起领取。单纯失联可用上次确认至截止时刻，到期即停领。缓存重发和重连不能延期。已领取会话在任务仍期望运行、运行租约有效且业务条件满足时，可继续 poll、提交目标事务和 checkpoint。仅治理失联不改变 `desired_state`、不创建 recovery，也不增加失败计数。 |
| 进程收到 SIGTERM 或正常退出 | 先关闭领取入口，迟到确认不能重开。取消各 runner，停止 poll，完成或放弃当前在途批次，等待源和目标会话关闭后才确认实际停止。仍持有效租约时释放 owner，以 `cancelled + worker_shutdown` 结束旧 execution。若任务仍可恢复，在收尾事务中产生唯一的 pending recovery，退出不增加连续失败次数。 |
| 进程崩溃或运行租约失效 | 崩溃不能产生实际停止确认。存活的 runner 续租失败时停止推进，失去所有权后不得提交 checkpoint 或终态。Transfer 按数据库时间确认旧租约过期后，对仍期望运行且可恢复的任务，将旧 execution 收敛为失败，按 `lease_expired` 创建恢复执行。过期核对由合格 Worker 的 `ClaimNext` 驱动；所有 Worker 都已停领时，数据库可暂留旧 running 记录，过期租约仍然无效。 |

**交接位置。** 每个 task 同时仅有一个有效 runtime lease，绑定 execution、owner、截止时刻及 fencing token。接替者取得新 execution UUID 和递增的 token，沿用原任务的 `apply_identity`，从每分区 `transfer.sync_states` 已提交的 `next_offset` 继续。业务行与目标应用账本先在同一目标事务中提交，成功后才允许凭当前 token 和 state version 做 CAS 推进 checkpoint。两次提交之间中断时，接替者重读，目标账本吸收已应用记录并防止旧批次倒写。超出源端保留窗口须明确报错。完整规则见[恢复窗口](Kafka连续消费与位点.md#显式起点与恢复窗口)和[目标提交与 Infra CAS](Kafka连续消费与位点.md#共享目标提交与-infra-cas)。

**恢复领取。** 创建 pending 与实际开跑分别取证。实际领取须同时满足当前进程资格有效、任务仍期望运行、旧租约已释放或过期、`recovery_not_before` 已到及既有任务准入条件。治理重连不能跳过退避或清除熔断。用户 Pause、Stop 和待处理的 schema 变更继续按原规则阻止自动恢复。PostgreSQL CDC 的进程换代沿用原 capture generation，遵循[捕获位点与消费位点](Transfer数据库CDC.md)及[不可逆停止规则][doc6]，不触发用户 Stop 的资源清理。正式验收见[continuous 治理与位点恢复试点](../testing/scenarios/Continuous与CDC验收.md#continuous-治理与位点恢复试点)。

### continuous 来源配置与目标提交

依次核对来源、目标提交、回放隔离和 lag 口径。

<a id="来源配置与目标提交验收边界"></a><a id="dlq-replay-与-cdc-能力边界"></a><a id="共享目标提交与-infra-cas"></a><a id="目标应用身份与分区账本"></a><a id="显式起点与恢复窗口"></a><a id="业务-kafka-目标能力与显式映射"></a><a id="稳定键与分区顺序"></a><a id="业务-kafka-来源与消息协议"></a><a id="业务-kafka-配置样例"></a>[Kafka连续消费与位点](Kafka连续消费与位点.md) · <a id="分区位置与-lag-事实"></a><a id="恢复余量与未知时间估算"></a><a id="retention-健康判定与阈值"></a><a id="checkpoint-健康与真实提交时间"></a><a id="诊断样本与-capture-安全投影"></a><a id="采样诊断的读取与验收边界"></a><a id="continuous-采样与健康诊断"></a>[continuous 采样与健康诊断][doc2]

### 通用执行告警规则与统一评估

运行告警与通知各有独立状态。

<a id="通用告警实际验收边界"></a><a id="超时与未开放停滞规则"></a><a id="evaluator-汇总与查询失败边界"></a><a id="规则生命周期与通知路由"></a><a id="continuous-专用评估与模式切换"></a><a id="通用失败规则与恢复判定"></a><a id="规则目标与最新根执行模式"></a><a id="通用告警公共事实与职责"></a>[连续同步告警与投递](连续同步告警与投递.md) · <a id="通知配置与实际送达验收"></a><a id="邮件测试重投删除与审计"></a><a id="smtp-部署与邮件投递状态"></a><a id="邮件租户目标与冻结投递内容"></a><a id="webhook-重投删除与审计"></a><a id="webhook-确认抑制与测试"></a><a id="webhook-租户目标与协议安全"></a><a id="通知生命周期与事务-outbox"></a><a id="租户告警通知与渠道投递"></a>[租户告警通知与渠道投递][doc3] · <a id="continuous-owner-实时观测信号"></a><a id="continuous-告警生命周期与最新根执行"></a><a id="cdc-任务不可恢复风险告警2026-11-13-已确认"></a><a id="cdc-捕获持续失败告警2026-11-14-已确认"></a><a id="cdc-任务持续性能告警2026-11-14-已确认"></a><a id="schema-change-公共事实投影"></a><a id="schema-blocked-告警恢复与停止竞态"></a><a id="扫描提交失败的告警限制"></a><a id="过程事件与告警事实边界"></a><a id="continuous-观测信号告警与过程事件分工"></a>[continuous 观测信号、告警与过程事件分工][doc4]

### 进度观测与编排边界

阅读导航：[进度与 Monitor 读取](#continuous-进度与-monitor-读取)、[Orchestrator 编排限制](#orchestrator-编排限制)。

#### continuous 进度与 Monitor 读取

- continuous execution 不使用 0 到 100 作为主要进度；Monitor 应展示 per-partition next offset、source latest offset、lag、吞吐、last event time、last committed time、checkpoint age/health、retry/rebalance、恢复 circuit 和 heartbeat。
- Monitor 只消费 owner 写入的统一 execution metadata；不得自行连接 Kafka 或 Transfer 私有表补算这些事实。

#### Orchestrator 编排限制

- Orchestrator v1 不编排 continuous Transfer task。
- Transfer 的 TaskProvider 任务发现不得把 continuous task 暴露为可选编排步骤，provider execute 入口也必须拒绝 `source=orchestrator` 触发 continuous task；长期服务型 Step 语义进入 Orchestrator v2 专题。

### 任务状态、执行身份与运行租约

阅读导航：[用户期望与实际状态](#用户期望与实际运行状态)、[运行控制与执行身份](#运行控制与执行身份)、[租约与业务位点](#runtime-lease-与业务位点)、[读取与验收边界](#状态租约的读取与验收边界)。

#### 用户期望与实际运行状态

- continuous task definition 必须保存独立活状态 `desired_state=running|paused|stopped`，初始值为 `stopped`。
- 该字段不进入 config JSON，也不复用最近 execution `status`；bounded task 不消费该字段。
- 任务实际状态继续使用 `status=idle|running|blocked`；`blocked` 表示系统发现不可安全恢复的条件，但不覆盖用户 `desired_state`。
- 当前只有数据库 CDC schema drift 使用 `blocked`。

#### 运行控制与执行身份

- `start` 原子设置 `desired_state=running` 并创建 `status=pending` 的 execution。`pause` 设置 `desired_state=paused`，`resume` 设置 `desired_state=running` 并创建新的 pending execution，`stop` 设置 `desired_state=stopped`。
- 同一 task 已有合法 active session 时不得重复创建 execution。
- 每次启动或自动恢复都创建新的 pending execution，一个 execution 对应一个 runtime session，结束后不得重新变回 running。显式 Resume 沿 Start 路径创建新执行，`retry_of_execution_id` 和 `metadata.recovered_from_execution_id` 均为空。

#### runtime lease 与业务位点

- runtime session 由 `transfer.runtime_leases` 保存 owner instance、execution、lease deadline、heartbeat 和 fencing token；lease 与 `transfer.sync_states` 的业务 position 分离。

租约字段、task 唯一约束、同事务 claim／owner／lease／token 更新和 partition state CAS 见[运行租约与 fencing 持久约束](../../../transfer/docs/数据库架构.md#运行租约字段与-fencing)，不以 execution heartbeat 或 Kafka group committed offset 代替 Transfer 已提交位置。

#### 状态／租约的读取与验收边界

字段归属与 CDC 阻塞后的状态收敛见[任务状态与阻塞持久事实](../../../transfer/docs/数据库架构.md#任务状态与-cdc-阻塞收敛)，当前 User、逐动作 Permission 和读取范围见[任务表入口][doc7]及[专业读取契约][doc8]。持久状态与私有租约字段不自动成为公共响应或读取授权。

状态保存、owner／heartbeat 存在或 lease 过期，不证明 Worker 真正停止、目标位点已提交或故障恢复成功。停止与 Cleanup 的实际停止证明沿[停止验收](#停止与清理验收边界)，运行态与数据事实分别认定，证据入口见[Transfer 验收][doc1]。

### 任务级 Pause/Stop 与标准取消

阅读导航：[continuous 真实停止](#continuous-的真实停止)、[任务控制与标准取消范围](#任务级控制与标准取消范围)、[停止与清理验收](#停止与清理验收边界)。

#### continuous 的真实停止

- 用户 pause/stop 必须真实停止 poll、完成或放弃当前未提交批次、关闭 source/target session、释放 partition ownership 和 lease，再以 `cancelled` 结束当前 execution，并在 metadata 记录 `stop_reason=paused|stopped`。
- resume 创建新 execution。

#### 任务级控制与标准取消范围

任务定义的 Stop 当前只用于 continuous runtime。bounded Pause/Resume 只控制未来调度，不中断 active execution，不能把任务控制当作 bounded execution 的真实取消；具体路由、当前 User 与逐动作 Permission 见[任务定义控制入口][doc7]。

- `supports_cancel` 是整个 `sync` task type 的 TaskProvider 能力，在 bounded execution 也具备真实取消前必须继续为 `false`，不得注册标准 execution cancel endpoint。

当前不提供 execution 级 cancel/stop API，`transfer.task.cancel` 在 Manifest 中仍为 disabled；已有任务级 Stop 不代表该 Permission 已启用或 TaskProvider 取消能力已开放。两类后续事项分别见[bounded 取消规划](../../plan/transfer后续能力清单.md#一bounded-同步)和[标准取消规划](../../plan/transfer后续能力清单.md#四continuous-运行时与观测)。

#### 停止与清理验收边界

数据库 CDC Stop 的服务端确认、不可逆终态和资源清理沿[CDC 停止契约][doc6]，不能混用普通业务 Kafka 的可恢复 committed-position 语义。任务删除／System Cleanup 的原 invocation 实际停止证明与未知外部效果处理沿[Transfer 清理职责](../addp-cleanup体系规范.md#transfer)和[正式 Owner 约束](../addp-cleanup体系规范.md#十五已确认决策)。

路由、capability、Permission 或 execution 状态的静态核对不证明真实 Worker 中断、目标事务回滚、session／lease 释放或资源清理通过；实际身份链路与停止、恢复须分别验收，操作与身份核对见[任务表验收边界](../../../transfer/docs/tables/tasks表.md#执行恢复与验收边界)，其他证据见[Transfer 验收][doc1]。

### continuous 自动恢复、退避与 circuit

阅读导航：[触发与执行身份](#恢复触发与执行身份)、[领取与排除条件](#恢复领取与排除条件)、[指数退避与 circuit](#指数退避与-circuit-状态)、[审计与部署配置](#恢复审计与部署配置)、[读取与实际验收](#恢复读取与实际验收边界)。

#### 恢复触发与执行身份

- 正常总运行时长不触发 timeout。
- source poll、target apply、position commit 分别使用操作超时。运行租约因未能续租而过期时，Transfer 按数据库中的过期事实收敛旧 execution，对仍期望运行且可恢复的任务创建新 execution。治理确认到期仅关闭新领取入口。
- Worker 正常退出并持有效租约收尾时，当前 execution 以 `cancelled + stop_reason=worker_shutdown` 结束。任务仍可恢复时由同一收尾事务创建 pending recovery，合格 Worker 随后领取。过期核对遇到尚缺 recovery 的合法退出记录时，沿同一恢复规则处理。
- lease 过期恢复同样创建新 execution，并记录 `recovery_reason=lease_expired`。自动恢复继承上一 execution 的 `trigger_type`，通过公共字段 `retry_of_execution_id` 关联上一 execution，Transfer 恢复审计另在 `metadata.recovered_from_execution_id` 记录同一 UUID。旧 execution 保持原终态。 [公共执行记录字段](执行记录与租约.md#执行记录规范)

#### 恢复领取与排除条件

- 可恢复失败必须立即创建唯一的 pending recovery execution，并通过 deployment-level `recovery_not_before` 控制领取时间；不得依赖 worker 内存 timer，也不得为同一次失败重复创建 execution。
- worker shutdown 不增加连续失败次数；普通 execution failure 和 lease expiry 增加连续失败次数。
- `schema_change_blocked`、`buffer_position_lost`、用户 Pause 和 Stop 不进入自动恢复。

#### 指数退避与 circuit 状态

- 自动恢复使用指数退避，达到最大连续失败次数后 circuit 进入 `open`，冷却到期后的 pending execution 被领取时转为 `half_open`。
- circuit open 是临时恢复治理状态，不复用任务 `status=blocked`；此时任务保持 `desired_state=running`、无合法 runtime lease，实际 `status=idle`。
- 任一目标 position 成功提交，或 session 连续稳定运行达到部署阈值后再发生失败，连续失败计数重置。

#### 恢复审计与部署配置

- recovery execution metadata 至少记录不可变的本次恢复审计 `recovery_reason`、`recovered_from_execution_id`、`recovery_attempt`、`recovery_not_before`、`recovery_backoff_seconds`，以及可变运行状态 `recovery_consecutive_failures`、`recovery_circuit_state=closed|open|half_open`。
- 成功提交 position 只重置连续失败计数和 circuit 状态，不得覆盖本次 recovery execution 的 attempt/backoff 审计。
- 退避初值、上限、最大连续失败次数、circuit 冷却时间和稳定运行阈值是 Transfer runtime 部署配置，不进入任务 JSON。

#### 恢复读取与实际验收边界

恢复读取已提交位置、lease 过期的 `stop_reason` 和领取时 fencing 递增等运行细节见[Transfer 生命周期](../../../transfer/docs/transfer-任务语义与同步模式.md#自动恢复与退避)；策略管理入口见[配置说明](../../../transfer/docs/transfer-基本概念及配置说明.md#自动恢复与运行策略)。部署参数保存、pending execution 创建、冷却到期或状态展示均不证明实际恢复成功。

持久字段与安全 DTO 的区别、User／模块结果／TaskProvider 的身份及读取范围见[执行记录表](../../../transfer/docs/tables/task_executions表.md#自动恢复字段与安全-dto)和[专业读取契约][doc8]，不得因恢复 metadata 存在而扩大响应或授权。证据入口见[Transfer 验收][doc1]；真实故障后的新执行、目标提交、恢复与清理结果分别核对。

### continuous 首次扫描与 claim

阅读导航：[触发与精确目标](#首次扫描触发与精确目标)、[CDC 快照提交条件](#cdc-快照完成与提交条件)、[claim 与失败接管](#首次扫描-claim-与失败接管)、[结构变更与非触发事件](#结构变更与非触发事件)、[来源与验收边界](#首次扫描来源与验收边界)。

#### 首次扫描触发与精确目标

- `auto_scan_metadata=true` 的 continuous task 不等待 execution 成功结束。
- 普通业务 Kafka task 在目标 Provider 首次成功建立目标结构后，按 task `apply_identity` 提交完整目标表 locator 的 `targets`，触发一次精确 Meta deep scan，不扫描所属 schema／database。

#### CDC 快照完成与提交条件

- 数据库 CDC task 的 connector 必须启用 Debezium `sink` notification，并把通知写入当前 generation-owned 单分区 CDC data topic；Transfer 只接受 connector name 与当前 generation 完全一致的 `aggregate_type=Initial Snapshot` 通知，所有合法初始快照通知都作为目标 `skip` 与 apply ledger、Transfer committed position 一起推进，只有 `type=COMPLETED` 所在 offset 成功提交后才触发首次扫描。
- 该顺序同时覆盖非空表与空表，不依赖首条数据事件、`source.snapshot=last` 或等待时间猜测。
- 初始快照完成事实独立于 `auto_scan_metadata`：当前 generation 的 `COMPLETED` offset 经目标提交与 Transfer 位点 CAS 成功后，`initial_snapshot_completed=true` 随该分区后续每次位点提交保留，跨 runtime session 继续使用。扫描开关只控制 Meta 扫描，不控制性能告警的初始化阶段；普通 DML、`SKIPPED` 和旧位置无标记都不能推定快照已完成。

通知编码、身份校验、`skip` 与 `COMPLETED/SKIPPED` 的协议区别见[CDC 事件契约](Transfer数据库CDC.md#事件编码与初始快照通知)。

#### 首次扫描 claim 与失败接管

- 首次扫描使用 task 私有持久化 claim：`running(claim_token, lease_until, attempt+1) -> success|failed`，worker 恢复或并发实例不得重复提交；已失败或过期 running claim 由后续 runtime session 接管。
- Meta 提交失败不得中断 CDC/Kafka 数据面，失败状态由后续 runtime session 重试或由用户手动刷新。
- claim TTL 统一使用[部署配置](../configuration/Kafka与Capture部署.md#meta-补扫-claim-租期) `TRANSFER_META_SCAN_CLAIM_TTL`，并且必须大于 Meta client 的 HTTP 超时。

这里是 task 级首次扫描 claim；request 级结构审批补扫的接管入口与失败终态另见[审批补扫 claim](Transfer数据库CDC.md#审批补扫-claim-接管与失败)，不得互换恢复规则。

#### 结构变更与非触发事件

- 目标 schema 经正式流程变化后另行触发 deep scan；普通 DML、单条事件和单个 batch 不触发 Meta scan。

#### 首次扫描来源与验收边界

后台扫描的精确目标、持久来源和父 execution 绑定以[生产来源契约](生产来源与产物扫描.md#生产执行与后台扫描的来源)为准。claim、提交状态或保存的 Meta execution UUID 不额外授予调用或读取权限；私有字段、安全投影、提交成功与实际扫描完成的区别见[任务表结果核对](../../../transfer/docs/tables/tasks表.md#首次扫描的提交与结果核对)。

Meta API 提交失败的反馈与仓储／fencing 错误的不同处理见[持久化与失败边界](../../../transfer/docs/数据库架构.md#九写后-meta-扫描)。提交成功或数据面继续运行不证明 Meta 执行完成或目标 attributes 正确，必须通过已授权的 Meta 入口核对对应执行与目标事实；证据入口见[Transfer 验收][doc1]。

### 验证与历史证据入口

测试分层与标准入口遵循[测试与验收规范](../addp测试与验收规范.md#三标准入口)。本节集中维护证据导航，各专题的权限、事务、停止、回滚、告警与送达条件仍在对应正文中分别认定。

#### Transfer 验证与证据

- 标准门禁、环境前提与 Oracle CDC 专项入口缺口：[README 启动与验证](../../../transfer/README.md#启动与验证)。
- 实际覆盖范围、完整身份／Worker／数据面链路与未覆盖项：[任务语义验证范围](../../../transfer/docs/transfer-任务语义与同步模式.md#十一验证范围)。
- 固定源码、运行尝试、有效证据、失败与修复、清理结果：[分版本证据索引](../../../transfer/CLAUDE.md#专项约束与分版本证据)。

#### Monitor 验证与证据

- 标准入口与模块验证边界：[Monitor 开发与验证](../../../monitor/CLAUDE.md#开发与验证)。
- 告警、通知、执行诊断、事件与留存的分版本通过／失败、清理及未覆盖项：[Monitor 历史证据](../../../monitor/CLAUDE.md#历史证据导航)。

证据仅适用于所列源码版本、运行尝试和实际场景；未运行、失败、跳过或未覆盖项不计为通过。契约、静态检查、配置保存、入队或局部成功不外推为完整认证、运行、数据提交、清理或外部通知验收通过。

[doc1]: #transfer-验证与证据
[doc2]: Kafka连续消费与位点.md#continuous-采样与健康诊断
[doc3]: 连续同步告警与投递.md#租户告警通知与渠道投递
[doc4]: 连续同步告警与投递.md#continuous-观测信号告警与过程事件分工
[doc5]: ../api/健康与平台控制面.md#transfer-后台工作资格试点
[doc6]: Transfer数据库CDC.md#恢复与不可逆停止
[doc7]: ../../../transfer/docs/tables/tasks表.md#用户任务定义与控制
[doc8]: 执行监控.md#transfer-专业执行读取与响应
