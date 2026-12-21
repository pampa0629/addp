# Kafka 连续消费与位点

[返回 Transfer同步执行](Transfer同步执行.md#continuous-来源配置与目标提交)

## continuous 来源配置与目标提交

本节的业务 Kafka 来源、JSON 消息与 upsert 目标范围不替代[数据库 CDC 契约](Transfer数据库CDC.md#transfer-数据库-cdc-v1-契约postgresqlmysqloracle)。共享原子提交与 Infra CAS 规则不扩展已声明的目标支持矩阵。

- 输入与配置：[业务 Kafka 样例](#业务-kafka-配置样例)、[来源与协议](#业务-kafka-来源与消息协议)、[稳定键与分区](#稳定键与分区顺序)、[目标与映射](#业务-kafka-目标能力与显式映射)。
- 执行与恢复：[起点与窗口](#显式起点与恢复窗口)、[应用身份与分区账本](#目标应用身份与分区账本)、[共享提交与 CAS](#共享目标提交与-infra-cas)。
- 使用范围：[DLQ/replay 与 CDC](#dlq-replay-与-cdc-能力边界)、[配置与提交验收](#来源配置与目标提交验收边界)。

### 业务 Kafka 配置样例

业务 Kafka 第一版任务配置固定为以下单一路线：

```json
{
  "runtime": {"boundary": "continuous", "record_failure": {"mode": "block"}},
  "load": {
    "mode": "incremental",
    "change_detection": {"type": "kafka"}
  },
  "source": {
    "locator": "addp://engine/30/path/orders.events?type=topic",
    "representation": "native",
    "change_stream": {
      "envelope": "record",
      "encoding": "json",
      "key": {"source": "value", "fields": ["id"]},
      "start": {"mode": "committed", "initial": "earliest"},
      "poll_batch_size": 1000
    }
  },
  "target": {
    "parent_locator": "addp://engine/8/path/public?type=schema",
    "name": "orders",
    "data_type": "table",
    "representation": "native",
    "policy": {"apply_mode": "upsert", "keys": ["id"]}
  },
  "transforms": [
    {
      "type": "field_mapping",
      "version": "v1",
      "mode": "project",
      "fields": [
        {"source": "id", "target": "id", "target_type": "int", "nullable": false}
      ]
    }
  ]
}
```

### 业务 Kafka 来源与消息协议

- source 只支持用户在 System 注册的业务 Kafka Engine，locator 必须定位 `type=topic`；Infra Kafka 不进入公开任务配置。
- `envelope` 只允许 `record`，`encoding` 只允许 `json`，value 必须是 JSON object；tombstone、数组、标量、Avro、Protobuf、Schema Registry 和 Debezium envelope 均不支持。

### 稳定键与分区顺序

- 稳定 key 只允许从 JSON value 的显式非空字段提取；`key.source` 固定为 `value`，`key.fields` 非空。
- Kafka 原生 record key 第一版只保留为诊断事实，不参与目标身份推导。
- 同一业务 key 的事件必须由生产者稳定写入同一 partition。
- Transfer 保证 partition 内顺序，不承诺跨 partition 的同 key 全局顺序。

### 业务 Kafka 目标能力与显式映射

- 目标支持声明完整原子应用能力的 PostgreSQL/MySQL native table，并且必须使用 `apply_mode=upsert`、显式目标 keys 和 `PartitionedTableChangeApplyProvider`；普通 `TableUpsertProvider` 不能单独满足 continuous fencing。
- keyless append 和可能产生重复的普通 append 不进入第一版。
- Kafka JSON 没有可依赖的表 schema，任务必须通过显式 `field_mapping` 固定目标字段和类型；source key fields 映射后的目标字段必须与 `target.policy.keys` 一一对应且非空。
- 未知字段、缺失必填字段或不兼容 schema 变化必须阻塞 partition 并使当前 execution 失败，不得静默丢弃。

### 显式起点与恢复窗口

- `start.mode` 固定为 `committed`。
- 没有 committed state 的 partition 必须由任务显式选择 `initial=earliest|latest`；不得由 consumer 默认值或 auto commit 猜测。
- consumer auto commit 禁用。
- Kafka consumer group 只用于分区分配，不是 Transfer committed position 的事实源。
- resume 前必须验证 committed `next_offset` 仍位于 Kafka partition 的 `[earliest_offset, latest_offset]` 范围；低于 earliest 表示 retention 已破坏连续恢复条件，execution 必须明确失败，不得静默重置到 earliest 或 latest。
- 高于 latest 视为状态损坏，同样失败。

### 目标应用身份与分区账本

- 每个 continuous task 必须有服务端生成且不可修改的 `apply_identity` UUID，不写入 config。
- PostgreSQL Provider 在业务目标库维护 `addp_transfer.apply_positions`，MySQL Provider 在目标业务数据库维护 `_addp_transfer_apply_positions` InnoDB 私有表；两者都以 `apply_identity + source_identity + target_identity + partition` 校验应用主线，并把业务行 upsert 与目标 `next_offset` 在同一事务提交。
- Transfer 必须把 poll 结果按 partition 拆成顺序批次，每条已映射记录携带消费后 `next_offset`。
- Provider 锁定 ledger 行，拒绝位置缺口，跳过不大于已应用位置的重复记录；同一批剩余记录出现相同目标 key 时保留最高 `next_offset` 的最后状态，再执行一次原子 upsert。

### 共享目标提交与 Infra CAS

- Transfer 为每个 partition 在 `transfer.sync_states` 保存 `position.type=kafka_offset`、`position.version=v1` 和 `next_offset`。
- 目标批次成功提交后才允许用 runtime fencing token 和 state version 做 CAS 推进；worker 恢复时必须 seek 到 `next_offset`。
- 投递保证固定为 `at-least-once delivery + target monotonic apply`。
- 目标提交与 Infra position CAS 之间崩溃会重放，但目标 ledger 必须吸收重复批次，并阻止租约过期 worker 在新 worker 之后写回旧状态；不得宣称跨 Kafka、业务目标数据库和 Infra PostgreSQL 的分布式 exactly-once。

### DLQ replay 与 CDC 能力边界

- 业务 Kafka 已开放 `dead_letter` 和写入新隔离目标的 bounded replay，唯一契约见[Kafka 与 DLQ](Transfer-Kafka与DLQ.md#transfer-业务-kafka-dlq-与-bounded-replay-v1-契约)。
- 数据库 CDC、Kafka target、物理删除和 continuous append 仍不得借用业务 Kafka 的 DLQ/replay 路线绕过各自边界。

### 来源配置与目标提交验收边界

Topic 选择、尾部有界样本与用户确认映射的操作规则见[配置专题](../../../transfer/docs/transfer-基本概念及配置说明.md#业务-kafka-来源与映射)；样本建议不形成新的 Topic schema，也不扩大源读或目标写授权。各目标 ledger、CDC 原子应用与 Oracle 目标独有约束仍沿[CDC 数据面契约](Transfer数据库CDC.md#数据面与捕获约束)和[Oracle 目标契约](Transfer数据库CDC.md#oracle-目标应用约束)。

配置保存、读取样本或创建 pending execution 不证明目标提交、Infra CAS、重放吸收或失效 worker 拒绝已实际通过。源读、目标业务行与账本、committed position、故障恢复和清理须分别核对；证据入口见[Transfer 验收][doc1]。

## continuous 采样与健康诊断

- 位置与窗口：[分区位置与 lag](#分区位置与-lag-事实)、[恢复余量与 unknown](#恢复余量与未知时间估算)。
- 健康判定：[retention](#retention-健康判定与阈值)、[checkpoint 与真实提交时间](#checkpoint-健康与真实提交时间)。
- 读取与使用：[样本与 Capture 安全投影](#诊断样本与-capture-安全投影)、[观测验收边界](#采样诊断的读取与验收边界)。

### 分区位置与 lag 事实

- continuous worker 必须由 source Provider 读取每分区 `earliest_offset` 和 `latest_offset`，并以目标已成功应用且已提交的 `next_offset` 计算 `lag_records = latest_offset - next_offset`。
- consumer fetch position、预取位置或 Kafka consumer group committed offset 不得冒充 Transfer committed position。

### 恢复余量与未知时间估算

- retention 恢复余量以 `recovery_headroom_records = next_offset - earliest_offset` 表示。
- 时间余量只能在同一 worker session 内至少存在两次有效 source latest 样本时，按 `recovery_headroom_records / source_rate_records_per_second` 估算；冷启动、无已提交位置、样本时间非正或写入速率为零时必须返回未知，不得伪造为无限安全。

### retention 健康判定与阈值

- continuous retention health 只允许 `healthy|degraded|critical|unknown`。
- `next_offset < earliest_offset` 立即为 `critical`；有效时间余量不大于 critical 阈值时为 `critical`，不大于 degraded 阈值时为 `degraded`，其余为 `healthy`；不能完成判定时为 `unknown`。
- 第一版统一服务端默认阈值为 degraded `6h`、critical `1h`，并要求 critical 小于 degraded；阈值是 Transfer runtime 配置，不进入用户任务 JSON。

### checkpoint 健康与真实提交时间

- retention health 与 checkpoint health 是两个正交指标。
- retention health 回答“当前 committed position 是否仍在源保留窗口内，以及按当前写入速率还剩多少恢复时间”；checkpoint health 回答“存在 source lag 时，目标 committed position 是否长期未推进”。
- checkpoint health 只允许 `healthy|degraded|unknown`：lag 为 0 时为 `healthy`；lag 大于 0 且最近真实 position commit 距采样时间超过部署阈值时为 `degraded`；缺少真实 position commit 时间或无法计算时为 `unknown`。
- 不得用 execution `updated_at`、worker heartbeat、consumer fetch position 或 diagnostics 采样时间冒充 position commit 时间。

### 诊断样本与 Capture 安全投影

- 观测样本写入 `common.task_executions.metadata.continuous`，至少包含样本时间、总体 retention health、总体 checkpoint health，以及每分区 earliest/latest/committed/lag/headroom/source rate/retention horizon/checkpoint age/checkpoint health。
- Transfer 是采集和判定 owner；Monitor 只读取统一 execution metadata 并展示，不直连业务 Kafka，不读取或改写 `transfer.sync_states` 与 `transfer.runtime_leases`。
- 数据库 CDC 在同一次样本中额外写入唯一公共投影 `metadata.continuous.capture`，固定包含 capture `generation`，以及类型化、安全裁剪后的 `source_recovery` 和 `source_transactions`；尚无有效事实的字段省略。
- 该投影不得包含 connector/source 私有错误、连接信息、凭据、Provider 私有资源名或未声明字段。
- 非数据库 continuous execution 不得保留 `capture`。
- Monitor 只消费该公共投影，不得读取 `transfer.capture_resources` 或 Provider 私表补判。

### 采样诊断的读取与验收边界

`position_committed_at` 的持久事实与采样展示见[分区诊断说明](../../../transfer/docs/transfer-任务语义与同步模式.md#分区位置与-kafka-恢复窗口)，采样间隔、阈值和策略配置页面沿[运行配置](../../../transfer/docs/transfer-基本概念及配置说明.md#诊断与安全投影)。数据库捕获健康、源日志窗口和事务压力分别沿[CDC 观测契约](Transfer数据库CDC.md#捕获线程与源连接健康)及其相邻专题，不与 Kafka retention 或 checkpoint health 混用。

公共与专业响应的允许字段、身份与读取授权沿[专业读取规范](执行监控.md#transfer-专业执行读取与响应)，不能由原始 metadata、私有位置或诊断字段的持久化推定访问权。健康状态或时间余量估算不证明暂停后仍可恢复、实际位点已提交或目标数据正确；恢复前仍按[位置恢复边界](../../../transfer/docs/transfer-任务语义与同步模式.md#用户运行控制)核对，证据入口见[Transfer 验收][doc1]。

[doc1]: Transfer同步执行.md#transfer-验证与证据
