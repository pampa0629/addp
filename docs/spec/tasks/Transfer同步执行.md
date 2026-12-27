# ADDP Transfer 同步执行规范

[返回 Transfer 任务语义](../../../transfer/docs/transfer-任务语义与同步模式.md) · [返回 CDC 生命周期](CDC审批与捕获生命周期.md) · [返回执行监控](执行监控.md)

本文统一 bounded/continuous 同步、任务状态、租约、暂停/停止、恢复、首次扫描和告警边界。格式、Provider、DLQ 和目标 ledger 细节沿 Transfer 正式契约。

## 1. 任务与身份

任务绑定 Tenant、Owner、source/target、format/layout、权限、版本和执行策略。一次 execution/attempt 由 Worker claim，lease/fencing、started_at、checkpoint、事件和结果分别记录。用户调度授权、后台运行资格、暂停/停止和标准取消不是同一能力。

## 2. Bounded

bounded 任务在固定输入/上界下执行，claim 前核任务、来源、目标、版本和权限。恢复只使用有效 checkpoint/快照、同一任务版本和新 attempt；未知提交、目标状态不明、来源变化或权限失效拒绝恢复。增量、全量、raw copy 和 table/raw-copy 目标按现行配置契约。

## 3. Continuous

continuous 任务使用 partition、lease、fencing、业务位点、事件序号和提交顺序。交接时旧 worker 停止新写，新 worker 只能以新 attempt 接管。source/target 提交、DLQ、schema change、checkpoint 和 Monitor 事件独立持久化，旧 attempt 不能覆盖新状态。

暂停阻止新读取/提交但保留定义和事实；Stop 撤租约、停止 producer、冻结 claim 并等待当前提交边界。标准 execution cancel 负责一次运行，任务级 Pause/Stop 负责长期运行，bounded cancel 与 continuous 停止不混写。

## 4. 恢复、退避与首次扫描

自动恢复仅在资格、版本、授权、来源可达、租约和未处理事件满足时触发。指数退避和 circuit 只影响调度，不改审计事实。恢复使用新 attempt、清空本次 started_at、保留旧失败和审计。首次扫描绑定精确 source snapshot、目标、任务和 claim，扫描完成不等于提交完成，提交失败保留已落库变更。

Schema drift 进入审批阻塞，未审批不得写目标。补扫 claim 需版本/lease/fencing，父执行互斥，失败/撤权/来源变化稳定拒绝。DLQ/replay 是独立执行，不冒充业务 Kafka 重放。

## 5. 告警与观测

Monitor 读取安全事件和概览，Owner 私有诊断不公开。最新根执行成功可恢复旧严重告警，需新鲜健康事实和 recovery 事件。服务组失联、持续失败、性能、schema blocked、不可恢复变化和投递失败分别评估。30 天事件清理与 180 天概览留存分开取证。

## 6. 验收边界

最低证据包括固定源码/镜像、实际任务/attempt、租约/partition、审批/版本、目标提交、DLQ、首败、恢复、清理和未覆盖项。Hosted、Oracle CDC、高级空间类型、多表/无主键、跨实例 partition、崩溃恢复和真实生产 Kafka 未执行时保持未覆盖。


## 兼容旧链接

以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。

<a id="addp-transfer同步执行规范"></a>
<a id="bounded-领取与定时触发"></a>
<a id="business-kafka-源读取"></a>
<a id="cdc-任务不可恢复风险告警2026-11-13-已确认"></a>
<a id="cdc-任务持续性能告警2026-11-14-已确认"></a>
<a id="cdc-快照完成与提交条件"></a>
<a id="cdc-捕获持续失败告警2026-11-14-已确认"></a>
<a id="checkpoint-健康与真实提交时间"></a>
<a id="continuous-owner-实时观测信号"></a>
<a id="continuous-专用评估与模式切换"></a>
<a id="continuous-告警生命周期与最新根执行"></a>
<a id="continuous-来源配置与目标提交"></a>
<a id="continuous-的真实停止"></a>
<a id="continuous-自动恢复退避与-circuit"></a>
<a id="continuous-观测信号告警与过程事件分工"></a>
<a id="continuous-进度与-monitor-读取"></a>
<a id="continuous-采样与健康诊断"></a>
<a id="continuous-领取与会话交接"></a>
<a id="continuous-首次扫描与-claim"></a>
<a id="dlq-replay-与-cdc-能力边界"></a>
<a id="evaluator-汇总与查询失败边界"></a>
<a id="monitor-验证与证据"></a>
<a id="orchestrator-编排限制"></a>
<a id="retention-健康判定与阈值"></a>
<a id="runtime-lease-与业务位点"></a>
<a id="schema-blocked-告警恢复与停止竞态"></a>
<a id="schema-change-公共事实投影"></a>
<a id="smtp-部署与邮件投递状态"></a>
<a id="transfer-continuous-sync-v1-契约"></a>
<a id="transfer-同步执行契约"></a>
<a id="transfer-验证与证据"></a>
<a id="webhook-确认抑制与测试"></a>
<a id="webhook-租户目标与协议安全"></a>
<a id="webhook-重投删除与审计"></a>
<a id="业务-kafka-来源与消息协议"></a>
<a id="业务-kafka-目标能力与显式映射"></a>
<a id="业务-kafka-配置样例"></a>
<a id="任务状态执行身份与运行租约"></a>
<a id="任务级-pausestop-与标准取消"></a>
<a id="任务级控制与标准取消范围"></a>
<a id="停止与清理验收边界"></a>
<a id="共享目标提交与-infra-cas"></a>
<a id="分区位置与-lag-事实"></a>
<a id="恢复余量与未知时间估算"></a>
<a id="恢复审计与部署配置"></a>
<a id="恢复触发与执行身份"></a>
<a id="恢复读取与实际验收边界"></a>
<a id="恢复领取与排除条件"></a>
<a id="扫描提交失败的告警限制"></a>
<a id="指数退避与-circuit-状态"></a>
<a id="显式起点与恢复窗口"></a>
<a id="来源配置与目标提交验收边界"></a>
<a id="状态租约的读取与验收边界"></a>
<a id="用户期望与实际运行状态"></a>
<a id="目标应用身份与分区账本"></a>
<a id="租户告警通知与渠道投递"></a>
<a id="稳定键与分区顺序"></a>
<a id="结构变更与非触发事件"></a>
<a id="规则生命周期与通知路由"></a>
<a id="规则目标与最新根执行模式"></a>
<a id="诊断样本与-capture-安全投影"></a>
<a id="超时与未开放停滞规则"></a>
<a id="过程事件与告警事实边界"></a>
<a id="运行控制与执行身份"></a>
<a id="进度观测与编排边界"></a>
<a id="通用告警公共事实与职责"></a>
<a id="通用告警实际验收边界"></a>
<a id="通用失败规则与恢复判定"></a>
<a id="通用执行告警规则与统一评估"></a>
<a id="通知生命周期与事务-outbox"></a>
<a id="通知配置与实际送达验收"></a>
<a id="邮件测试重投删除与审计"></a>
<a id="邮件租户目标与冻结投递内容"></a>
<a id="采样诊断的读取与验收边界"></a>
<a id="首次扫描-claim-与失败接管"></a>
<a id="首次扫描来源与验收边界"></a>
<a id="首次扫描触发与精确目标"></a>
<a id="验证与历史证据入口"></a>
