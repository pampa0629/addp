# ADDP Online 场景：Continuous 与 CDC 验收

[返回同步与引擎消费](同步与引擎消费.md) · [T4 准入与报告](../T4-Online验收规范.md)

本文只保留场景边界、已验证断言和缺口。Continuous/CDC 正式规则见 Transfer 契约，平台观测见[平台观测与语义生命周期](平台观测与语义生命周期.md)。

## transfer-continuous-events

### Kafka 业务主题授权

独占 Business Redpanda + PostgreSQL。准备人经 Meta 深扫、System 签发/撤销，普通用户用同一会话访问 Manager 预览、持续任务和 bounded replay。核消息值、分区、offset、目标行、ledger、checkpoint 和新表回放。

撤权后第二条消息必须使原 execution 以 `transfer_topic_read_denied` 失败，任务暂停，预览、启动、恢复和回放均拒绝，不新增 execution，断点和目标行保持。Infra Broker 矩阵和浏览器渲染不在本场景。

### 部署、身份与事件闭环

固定同版部署，任务配置由真实 User 保存，Worker 仅消费当前授权。核执行创建、事件顺序、暂停/恢复、撤权清理、跨租户 404、坏记录稳定码和零残留。Runner、CI、受控浏览器和 Hosted 分开认定。

### 持续 Worker 目标事务中的授权变化

事务内核目标、授权版本和 lease。提交前撤权、过期、目标变更或状态变化必须停止本批并回滚/留审计，不把部分提交记成功。Worker 接管只允许新 lease 与 fencing token，旧实例不能继续写。

### MySQL 目标与持续 Worker 凭据轮换

MySQL/Doris 目标仅在当前 Provider 和连接身份获准时使用。凭据轮换或来源变化让旧 execution 进入失败/等待，重新核验后才可创建新执行；不在任务内缓存长期凭据。

### CDC 指标、历史与页面

核 capture generation、slot/publication/Connector、topic、提交位点、WAL/lag、暂停恢复和任务级历史。WAL 距离不等同于业务积压，首次无流显示缺样/null。30 天事件删除、180 天概览评估和页面趋势是独立能力。

### 实故障告警与通知

捕获失败、消费停滞、活动延迟和可选积压分别出稳定规则和通知。失败、暂停、恢复和计划停用不混为同一状态，通知签名、重试和清理各自取证。

### 删除、扫描与清理

Stop/Delete 先停止领取和 Connector，再清自有 slot、publication、topic、ledger、capture/sync state 和 lease。任务软删留审计。自动扫描只按精确 typed table target 提交，不能整引擎或父路径扩大范围；已提交结果的 basic/deep 另按 Meta 规则。

### 固定版本结果与未覆盖项

固定版本已有 Kafka 主题授权、continuous bounded replay、暂停恢复、撤权拒绝、CDC 槽/WAL/延迟和部分 Hosted 页面证据。未覆盖或未闭环：Oracle SCN/保留、多实例跨节点 partition、长期容量、浏览器全链路、真实生产身份、统一平台持续告警和所有 CDC 类型矩阵。取消、失败、跳过和未执行均保留原状态。

### continuous 治理与位点恢复试点

恢复沿原任务、generation、slot、publication、Connector、topic 和已提交 `next_offset`。强退后旧 lease 到期才能接管，新的 Worker 使用递增 fencing token；暂停/停止/schema 阻塞保持原状态。不得以 LSN、Kafka group offset、重快照或新代次替代 Transfer 已提交位点。双领取、退避、circuit 和 recovery_not_before 需以真实 DB/事件数据面取证。

## 证据与标准入口

按 `make test-online ONLINE_SUITE=transfer-continuous-events`、Transfer/Meta/System PG 专项和正式 Hosted 入口分别核验。T1/T2 通过不替代 T4，受控页面不替代真实身份，固定版本证据仅证明其声明范围。

## 兼容旧链接

<a id="kafka-业务主题授权"></a><a id="部署身份与事件闭环"></a><a id="持续-worker-目标事务中的授权变化"></a><a id="mysql-目标与持续-worker-凭据轮换"></a><a id="cdc-指标历史与页面"></a><a id="实故障告警与通知"></a><a id="删除扫描与清理"></a><a id="固定版本结果与未覆盖项"></a><a id="continuous-治理与位点恢复试点"></a>
