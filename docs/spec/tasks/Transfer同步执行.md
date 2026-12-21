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
| 独立 bounded Worker | 每槽每领一条 `pending` 都核本进程 Worker 资格。停领后其他合格 Worker 可接手。 | 原子取得 `attempt` 和 `lease_token`，提交后才执行。Scheduler 停触发不影响消费已有队列。 |
| Backend 内嵌 Scheduler | 每项发起事务前核本进程 Scheduler 资格，含已扫描、正核授权的候选。 | 授权、启用、到期及并发条件满足即同事务创建 `pending`、推进 `next_run_at`，无需在线 Worker。未发起或回滚保留原到期项，恢复沿原规则。 |

治理失联或撤权只停新工作。在业务授权、截止时间与执行租约内，原 attempt 可继续执行、续租、写进度及终态。失租即停，按[数据库时间、attempt 和 token](执行记录与租约.md#公共写入入口与权威时间)拒旧写。过期 running 记失败，仅按任务支持的规则显式重试，治理恢复不自动重放。

正常退出时中断或收敛在途执行，未能持有效租约提交终态的记录走过期恢复。退出信号不能直接写 `cancelled`，租约不保证回滚已提交的外部效果。[Transfer 后台工作资格试点验收](../testing/scenarios/部署与执行恢复.md#transfer-后台工作资格试点验收)。

## Transfer continuous sync v1 契约

一次 continuous execution 对应一个长期 runtime session，由独立 continuous Worker／supervisor 运行。`transfer-bounded-worker` 仅以 PostgreSQL claim 领取 bounded execution，不能循环代替 continuous。

### continuous 领取与会话交接

本地与 Compose 的 supervisor 在**每槽每次 `ClaimNext` 前**核本进程 System 注册，覆盖首次启动、用户恢复和自动恢复。企业试点待实施，拟在此核 `continuous_sync` 职责、确认期限与退出状态。已发领取以数据库提交定归属，后续 poll 属原会话。[控制面契约][doc5]。

| 事件 | 新会话与在途会话的处理 |
| --- | --- |
| 撤销资格或治理中断 | 明确撤销立即停领，失联沿用上次确认至截止，缓存重发或重连不延期。任务仍期望运行、租约和业务条件有效可继续 poll、提交目标事务和 checkpoint。仅失联不改 `desired_state`、不建 recovery、不计失败。 |
| SIGTERM 或正常退出 | 先停领，迟到确认不得重开。取消 runner、停 poll、完成或放弃在途批次，关闭源和目标后才确认实际停止。持有效租约释放 owner，旧执行记 `cancelled + stop_reason=worker_shutdown`，可恢复时同一事务创建唯一 pending recovery。 |
| 崩溃或失租 | 崩溃无实际停止确认。续租失败即停，失权后禁交 checkpoint 或终态。合格 Worker 的 `ClaimNext` 按数据库时间确认过期，将可恢复且仍期望运行的旧执行记失败并新建 `recovery_reason=lease_expired` 执行。全员停领时旧 running 可暂留，过期租约仍无效。 |

**交接位置。** 接替者用新 execution UUID 和递增 fencing token，沿原 `apply_identity` 从各分区已提交 `next_offset` 继续。先同事务提交业务行与目标账本，再凭当前 token 和 state version 以 CAS 推进 checkpoint。中断重读由账本防重、防倒写，越过源保留窗口报错。见[恢复窗口](Kafka连续消费与位点.md#显式起点与恢复窗口)和[目标提交与 Infra CAS](Kafka连续消费与位点.md#共享目标提交与-infra-cas)。

**恢复领取。** pending 创建与实际开跑分别取证，见[恢复条件](#恢复领取与排除条件)。PostgreSQL CDC 换代沿原 capture generation，遵循[捕获位点与消费位点](Transfer数据库CDC.md)及[不可逆停止规则][doc6]，不触发用户 Stop 清理。[continuous 治理与位点恢复试点](../testing/scenarios/Continuous与CDC验收.md#continuous-治理与位点恢复试点)。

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

continuous 任务定义独立保存 `desired_state=running|paused|stopped`，初始 `stopped`，不进 config JSON，不复用最近 execution 状态，bounded 不消费。实际 `status=idle|running|blocked`，不可安全恢复时的 `blocked` 不改用户期望，当前仅用于数据库 CDC schema drift。

#### 运行控制与执行身份

`start` 和显式 `resume` 原子设期望为 `running` 并创建新 `status=pending` 执行。显式恢复的 `retry_of_execution_id`、`metadata.recovered_from_execution_id` 均为空。`pause`、`stop` 分别设为 `paused`、`stopped`，按[真实停止](#continuous-的真实停止)收尾。同一任务已有合法 active session 不重建执行，已结束执行不得转回 running。

#### runtime lease 与业务位点

`transfer.runtime_leases` 每个 task 同时只允许一个有效租约，记录 owner instance、execution、截止时间、heartbeat 和 fencing token。业务位点归 `transfer.sync_states`，不取 execution heartbeat 或 Kafka group committed offset。同事务 claim、owner／lease／token 更新及分区 CAS 见[持久约束](../../../transfer/docs/数据库架构.md#运行租约字段与-fencing)。

#### 状态／租约的读取与验收边界

字段归属与 CDC 阻塞后的状态收敛见[任务状态与阻塞持久事实](../../../transfer/docs/数据库架构.md#任务状态与-cdc-阻塞收敛)，当前 User、逐动作 Permission 和读取范围见[任务表入口][doc7]及[专业读取契约][doc8]。持久状态与私有租约字段不自动成为公共响应或读取授权。

状态保存、owner／heartbeat 存在或 lease 过期，不证明 Worker 真正停止、目标位点已提交或故障恢复成功。停止与 Cleanup 的实际停止证明沿[停止验收](#停止与清理验收边界)，运行态与数据事实分别认定，证据入口见[Transfer 验收][doc1]。

### 任务级 Pause/Stop 与标准取消

阅读导航：[continuous 真实停止](#continuous-的真实停止)、[任务控制与标准取消范围](#任务级控制与标准取消范围)、[停止与清理验收](#停止与清理验收边界)。

#### continuous 的真实停止

用户 pause/stop 必须真实停止 poll、完成或放弃当前未提交批次、关闭 source/target session、释放 partition ownership 和 lease，再以 `cancelled` 结束当前 execution，并在 metadata 记录 `stop_reason=paused|stopped`。

#### 任务级控制与标准取消范围

任务 Stop 仅限 continuous。bounded Pause/Resume 只控后续调度，不中断 active execution。[任务定义控制入口][doc7]列当前 User、路由和逐动作 Permission。

在 [bounded 真实取消](../../plan/transfer后续能力清单.md#一bounded-同步)实现前，整个 `sync` 类型保持 `supports_cancel=false`，Manifest 的 `transfer.task.cancel` 仍 disabled，不注册 execution cancel/stop API。见[标准取消规划](../../plan/transfer后续能力清单.md#四continuous-运行时与观测)。

#### 停止与清理验收边界

数据库 CDC Stop 的服务端确认、不可逆终态和资源清理沿[CDC 停止契约][doc6]，不能混用普通业务 Kafka 的可恢复 committed-position 语义。任务删除／System Cleanup 的原 invocation 实际停止证明与未知外部效果处理沿[Transfer 清理职责](../addp-cleanup体系规范.md#transfer)和[正式 Owner 约束](../addp-cleanup体系规范.md#十五已确认决策)。

路由、capability、Permission 或 execution 状态的静态核对不证明真实 Worker 中断、目标事务回滚、session／lease 释放或资源清理通过；实际身份链路与停止、恢复须分别验收，操作与身份核对见[任务表验收边界](../../../transfer/docs/tables/tasks表.md#执行恢复与验收边界)，其他证据见[Transfer 验收][doc1]。

### continuous 自动恢复、退避与 circuit

阅读导航：[触发与执行身份](#恢复触发与执行身份)、[领取与排除条件](#恢复领取与排除条件)、[指数退避与 circuit](#指数退避与-circuit-状态)、[审计与部署配置](#恢复审计与部署配置)、[读取与实际验收](#恢复读取与实际验收边界)。

#### 恢复触发与执行身份

source poll、target apply、position commit 分别限时，正常总时长不触发 timeout。停机与失租按[会话交接](#continuous-领取与会话交接)处理，过期核对发现合法退出缺 recovery 时按同规则补建。

自动恢复创建新执行，继承 `trigger_type`，以[公共字段](执行记录与租约.md#执行记录规范) `retry_of_execution_id` 和审计 `metadata.recovered_from_execution_id` 指向同一前序 UUID，保留旧终态。

#### 恢复领取与排除条件

- 可恢复失败立即且只建一条 pending recovery，按部署配置持久化 `recovery_not_before`，不用内存 timer。进程合格、任务仍期望运行且满足准入、旧租约释放或过期、退避到期才可领取。治理重连不跳过退避或清除熔断。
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
