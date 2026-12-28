# ADDP Transfer-Kafka 与 DLQ 规范

[返回任务体系规范](../addp任务体系规范.md) · [同步执行](Transfer同步执行.md) · [数据库 CDC](Transfer数据库CDC.md)

本文维护业务 Kafka DLQ、bounded replay 和 Kafka／Connect 部署的唯一公开契约。实现、API 和验收均按以下边界执行。

## 一、DLQ 契约

`record_failure.mode` 必须显式为 `block|dead_letter`。业务 Kafka 新建和更新任务必须发送该字段，Console 默认发送 `block`；数据库 CDC 固定 `block`，不能通过 DLQ 绕过 schema、source 或 protocol 漂移。

只有业务 Kafka record 在 JSON 解码、字段缺失、key 提取或类型转换阶段的确定性数据错误可进入 DLQ。source open/poll、目标 prepare/apply、锁与连接、lease/fencing、retention、Kafka／PostgreSQL 基础设施错误必须阻塞。

### 身份、payload 与控制索引

dead-letter identity 固定由 `apply_identity + source_identity + partition + record_offset` 计算，重复源记录得到同一 identity。Transfer-owned topic 为 `__addp_dlq.<tenant_id>.<task_id>`，业务和 Connect principal 无权访问。envelope 为 `transfer.dead_letter/v1`，保存源 topic／partition／offset、时间、原 key/value/headers 的无损编码、稳定错误分类和 detected_at。大 payload 只在 Infra Kafka 保存，`transfer.dead_letters` 只保存安全控制索引和 reference。

### 提交顺序与恢复

顺序固定为：幂等写 payload → 幂等写控制索引 → 目标 ledger 以 `operation=skip` 原子推进 → `sync_states` 以 fencing + version CAS 推进。任一步失败不得提交后续 position。`skip` 不写业务行，只审计跳过的源位置。目标 ledger 已推进而 state CAS 失败时，重试复用同一 identity，由单调 ledger 吸收重复。

### 留存、查询与 availability

pause/stop 保留 topic 和控制索引。物理删除由 task-owned cleanup 处理，retention 到期只删除 payload，索引必须显示 `payload_available=false`，不能伪装可 replay。唯一查询入口为 `GET /task-definitions/:id/dead-letters` 及 `/:identity`，先核租户与 task ownership，再按 `tenant_id + task_id` 查询。分页稳定排序，过滤限 partition、error category/code 和 availability，最大 page size 100。公开 DTO 不包含 payload topic/offset、原始 key/value/headers、apply identity 或内部租户字段。

availability 由 continuous worker 内独立低频 reconciler 以 identity 游标核对精确 topic/partition/offset。只有 key 和 schema 完全匹配才确认可用，瞬时认证、网络、超时不能标记不可用。CAS 更新只改 availability 和技术时间，不改首末观测、错误、execution 或 source 审计；不解析或记录原始 payload。

## 二、任务清理与 bounded replay

删除前必须把 `desired_state` 设为 `stopped`，取消未领取 pending，等待 active owner 释放 lease 或到期。超时停止后续清理。连续任务清理先删除确定性 DLQ topic，再在单一 Infra 事务删除 `dead_letters`、`sync_states`、`runtime_leases`、`capture_resources` 和任务私有状态。外部资源失败保留任务与索引，不能制造孤儿 topic；未知 topic 视为已删除后继续。目标业务表、业务 ledger 和公共 execution 历史不随任务删除。bounded 运行中返回 409，不能改数据库状态伪取消。

Replay 不是新 task type，唯一入口为 `POST /task-definitions/:id/replay`。只接受业务 Kafka record/json 的显式 per-partition `[start,end)` ranges，提交前核 retention；DLQ 不是 source。Replay 是独立 bounded execution，使用独立 apply identity、ledger 和新建 PostgreSQL target，不读写主 task state、lease、position 或 target。失败不改变主任务，不编辑 payload、不切换主 target；最终状态记录 ranges、retention 快照、target identity、位置和统计。

## 三、Kafka 与 Connect 部署基线

由 `ADDP_INFRA_MESSAGE_PROVIDER` 选择 Redpanda 或 Apache Kafka，现有卷沿用原选型。开发单 broker／单 Connect、replication factor 1，生产参考三 broker／至少两 Connect、replication factor 3、`acks=all`。Connect 内部 topic 固定为 configs 1、offsets 25、status 5 partitions，使用 compact。容器内部地址为 `platform-broker:29092`，本机使用实际映射端口。

Transfer 管理 CDC topic、Connect 配置、DLQ、consumer identity、目标 ledger 和 checkpoint；平台 Kafka 连接与认证由 Common 管理。业务 Kafka 引擎仍由 System 登记，任务和平台库不保存平台发行版。Capture 资源、复制槽、publication、consumer group、ACL 和 topic 的生命周期与任务清理一致。

固定 Kafka／Redpanda 归档已验证 bounded／continuous 的接管、正常停止、源位点和目标 ledger 一致、清理零残留。强制退出未获退出确认时 Stop 返回失败并保留任务；不能把替代 Worker 已接管写成旧执行已正常退出。

## 兼容旧链接
历史章节已归并到现行主题，以下锚点用于旧链接定位。
<a id="addp-transfer-kafka与dlq规范"></a><a id="transfer-业务-kafka-dlq-与-bounded-replay-v1-契约"></a><a id="记录失败策略"></a><a id="dlq-错误准入"></a><a id="dlq-身份payload-与控制索引"></a><a id="dlq-提交顺序与崩溃恢复"></a><a id="dlq-留存与命名空间"></a><a id="dlq-公开查询与安全投影"></a><a id="dlq-payload-availability-治理"></a><a id="任务资源清理范围与失败保留"></a><a id="清理前停止与最终事务"></a><a id="bounded-replay-请求与来源"></a><a id="bounded-replay-执行与目标隔离"></a><a id="kafka-与-kafka-connect-部署基线"></a><a id="发行版拓扑与内部-topic"></a><a id="cdc-留存与容量"></a><a id="身份网络与资源归属"></a><a id="postgresql-connector-与-capture-清理"></a>
