# Transfer 后续能力清单

本页只保留未完成能力、阻塞条件和验收入口。已实现内容回写[现行任务语义与支持矩阵](../../transfer/docs/transfer-任务语义与同步模式.md)后从本页移除。

## Bounded 同步

| 能力 | 当前边界与开放条件 |
| --- | --- |
| Manifest incremental | 需冻结 fingerprint/etag/mtime/版本清单、删除/重命名、上界和目标幂等。 |
| Watermark 副本/lookback | 需证明复制延迟、回拨窗口、重复吸收、冻结上界和提交 CAS。 |
| Snapshot checkpoint resume | 当前重试从头执行，需 Provider marker、replace 暂存、原子切换和目标幂等。 |
| Bounded execution cancel | Pause/Resume 只控制未来调度。需 Worker 中断、未提交事务回滚、资源释放和一致终态。[取消契约](../spec/tasks/Transfer同步执行.md#任务级控制与标准取消范围) |
| 源分区并行 | 当前一次 claim 领取整个 execution。需稳定分区、共同上界、覆盖、失败重试、最终提交和限流。 |
| MySQL 空间 watermark | 需确认 SRID、空间 schema/row 和目标 Provider 矩阵。 |

## 业务 Kafka

当前 source 读取 JSON value 的显式 key，不支持原生 record key、无 key append、Schema Registry、Avro/Protobuf 或 Kafka target。开放前需冻结 key 编码、schema version、partition/事务确认、幂等、目标 Owner 和失败审计。

Replay 只允许独立 bounded execution、execution-scoped apply identity 和隔离目标，不能改变主 runtime、位点、lease 或恢复 circuit。原 topic 是唯一来源，DLQ payload/权限/availability 见[Kafka 与 DLQ 契约](../spec/tasks/Transfer-Kafka与DLQ.md)和[公开查询边界](../../transfer/docs/数据库架构.md#dlq-公开查询与来源隔离)。

## 数据库 CDC

| 能力 | 当前状态 |
| --- | --- |
| CDC replay/DLQ | 未开放。需历史范围、generation/retention、独立 apply identity、隔离目标、原 envelope 审计和位点规则。 |
| Truncate | `op=t` 为协议错误，拒清空和推进 offset。 |
| 自动 DDL | 仅部分 nullable 非主键、非 geometry 加列可人工审批。Oracle drift 需 Stop 后建新任务/目标。 |
| 多表/无主键 | 当前单源表→新目标表，稳定非空主键且捕获期不变。扩展需定义表身份、路由、每表修订和重复应用。 |
| 类型矩阵 | 未声明/不兼容类型拒绝。新增组合需 wire schema、精度/时区、空间维度、目标映射和 E2E。 |
| Oracle CDC 高级能力 | 限单实例 CDB/PDB 单表。RAC、LOB、长事务策略和归档日志治理待评估。 |
| ArcGIS SDE | 需独立 Provider、许可、版本/delta/空间/事务/权限验收。[SDE 设计](ArcGIS%20SDE支持设计.md) |

CDC 捕获、漂移、审批和恢复沿[数据库 CDC 契约](../spec/tasks/Transfer数据库CDC.md)与[任务语义](../../transfer/docs/transfer-任务语义与同步模式.md)。

### CDC Worker 目标连接

目标连接按任务、Tenant、当前 execution、租约、批准修订、目标表和 Engine 版本动态签发。Worker 在写入事务外向 System 申请，使用数据库时钟核验租约和逐表批准。无租约、批准过期/撤销、绑定或版本变化时不返回凭据、不建目标连接、不推进位点。响应禁缓存、不入日志。首次领取、恢复、旧领取接管、错表/错版本和无批准拒绝须分别验收。

## Continuous 与观测

| 能力 | 开放条件 |
| --- | --- |
| 标准 execution cancel | bounded 真实取消完成后再定义 endpoint、Owner、终态及与 Pause/Stop 的分工。 |
| 单任务跨实例 partition | 需 partition lease、全局 fencing、rebalance、状态聚合和提交位置证明。Kafka 分区数不等于 Transfer 归属。 |
| 低频 Meta 统计刷新 | 需明确新鲜度、成本、去重和调度 Owner，和首次扫描/审批补扫分开。 |
| 手工 scan 关联回执 | 需 correlation、完成事件、幂等和 Monitor 恢复判据，当前完成不能自动回写原 request。 |
| Flink Runtime | 只有事件时间、状态或现有 Runtime 瓶颈有证据后评估。 |

## 通用目标与执行增强

`row_filter/predicate` 只在已声明 bounded query source 能力中使用，encoded/raw copy/continuous/CDC 各自准入。Doris/ClickHouse 当前沿批量 INSERT，Stream Load、自定义排序/分区键、可恢复增量和空间写侧待评估。Raw copy 已有 bounded snapshot 字节流，剩余端到端样例、真实页面和完整展示待补；当前不提供断点续传或原子替换。

## 验收范围与证据

新能力必须保留固定源码、实际 Run/Job、首败、清理、未覆盖项，并区分 Native、CI、T2/T3、Hosted 和产品验收。Watermark 需核上界、稳定排序、幂等与 fencing；Kafka replay 需核独立 execution 和来源隔离；CDC 逐源/目标核 insert/update/delete、精度/时区/空间；取消/分区核中断、回滚、lease/fencing 和聚合；Meta 刷新核精确目标、提交/完成和关联回执；Doris/ClickHouse 核数据库权限和目标回读；Raw copy 核源读、目标写删、完整性和失败状态。

## 兼容旧链接

<!-- 目录迁移后保留的历史片段名，正文以现行章节为准。 -->
<a id="一bounded-同步"></a>
<a id="二业务-kafka"></a>
<a id="三数据库-cdc"></a>
<a id="四continuous-运行时与观测"></a>
<a id="五通用目标与执行增强"></a>
<a id="六验收范围与证据"></a>
