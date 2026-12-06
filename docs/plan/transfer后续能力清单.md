# Transfer 后续能力清单

状态为待评估，原清单日期为 2026-11-04。新增能力须先确认实际需求、Provider 归属和可核验的一致性边界。开放后回写正式文档并移出本页。

[现行任务语义与支持矩阵](../../transfer/docs/transfer-任务语义与同步模式.md) · [配置说明](../../transfer/docs/transfer-基本概念及配置说明.md) · [验收范围与证据](#六验收范围与证据)

## 一、Bounded 同步

[只读草稿构建](../../transfer/docs/transfer-基本概念及配置说明.md#只读草稿构建)已进入正式契约。平台发布及 Agent 运行待验范围见[Ontology 后续设计](ADDP%20Ontology最小设计契约.md)。

### 同步执行扩展

| 待评估能力 | 现有边界与实施前置 |
| --- | --- |
| Manifest incremental | 文件、对象或快照集合尚无 manifest 增量主状态。明确 fingerprint／etag／mtime／版本清单的身份语义、删除／重命名、冻结上界及目标幂等。 |
| Watermark 只读副本 | 当前依赖源主库一致性快照。副本须明确复制延迟、lookback、重复吸收与上界一致性。 |
| Watermark lookback | 当前单字段与复合游标均从 committed position 继续。回读迟到窗口须确定回拨边界、窗口大小、目标幂等及状态推进。 |
| MySQL watermark 空间字段 | 空间源字段未开放。须确认空间 schema／row、SRID 及目标 Provider 矩阵。 |
| Snapshot checkpoint resume | checkpoint 可观测，重试从头执行。恢复需 Provider marker、目标重复写入边界、replace 暂存和原子切换。 |
| Bounded execution cancel | bounded Pause／Resume 只控制未来调度。真正取消须实现 Worker 中断、未提交目标事务回滚、资源释放与一致终态。[任务控制与标准取消](../spec/tasks/Transfer同步执行.md#任务级控制与标准取消范围) · [Checkpoint 与 Replay](../../transfer/docs/transfer-任务语义与同步模式.md#五状态checkpoint-与-replay) |
| Bounded 源分区并行 | 当前 claim 领取整个 execution。须定义稳定分区、同一冻结上界、覆盖、失败重试、最终提交和限流。[Bounded 执行语义](../../transfer/docs/transfer-任务语义与同步模式.md#四bounded-执行语义) |

[Watermark 配置](../../transfer/docs/transfer-基本概念及配置说明.md#七watermark-bounded-incremental) · [正式同步执行契约](../spec/tasks/Transfer同步执行.md#transfer-同步执行契约) · [Bounded claim／lease](../spec/tasks/执行记录与租约.md#bounded-execution-领取租约和恢复契约)

## 二、业务 Kafka

| 待评估能力 | 现有边界与实施前置 |
| --- | --- |
| 原生 record key | 当前从 JSON value 显式字段取 key。须定义 key 编码、复合键、key／value 一致性及字段映射。 |
| 无 key append | 当前为 keyed upsert。须明确 at-least-once 重复处理、目标去重或接受重复时的审计。 |
| Schema Registry | 须确定 Registry 类型、认证、subject／version、兼容与缓存失效策略。 |
| Avro／Protobuf | 当前解码 JSON object。须区分编码与 envelope，并绑定逻辑类型、schema 版本和历史消息。 |
| Kafka target | 当前仅作为业务 source。目标接入须定义 writer、partition key、交付确认、幂等、事务与资源 Owner。 |
| Replay 扩展目标 | 当前只从原业务 topic 的显式 offset ranges 写不存在的新 PostgreSQL 隔离表。扩展目标须有 execution-scoped ledger、隔离保证与声明。 |

Replay 使用独立 bounded execution 和 execution-scoped apply identity。原 topic 是唯一来源，主位点、lease、apply identity 与主目标保持独立。Replay 可与主 runtime 并行，失败不改变主任务状态或触发恢复 circuit。Tenant／task 查询隔离和 payload 投影沿 DLQ 专题。[业务 Kafka 语义](../../transfer/docs/transfer-任务语义与同步模式.md#62-业务-kafka) · [Kafka 与 DLQ 正式契约](../spec/tasks/Transfer-Kafka与DLQ.md#transfer-业务-kafka-dlq-与-bounded-replay-v1-契约) · [公开查询与来源隔离](../../transfer/docs/数据库架构.md#dlq-公开查询与来源隔离) · [Availability 与验收](../../transfer/docs/数据库架构.md#availability-失败与验收边界)

## 三、数据库 CDC

| 待评估能力 | 现有边界与实施前置 |
| --- | --- |
| CDC replay／DLQ | 两项均未开放。Resume 只续已提交位置。Replay 须定义历史范围、generation／retention、独立 apply identity 和隔离目标。DLQ 须确定可跳过的错误、删除事件完整性、原始 envelope 审计及位点规则。现行 schema／protocol／source／target 错误仍按契约失败或阻塞。[生命周期](../../transfer/docs/transfer-任务语义与同步模式.md#64-生命周期) |
| Truncate | `op=t` 是协议错误，拒绝清空与推进 offset。扩展须确认清空权限、顺序、事务和不可逆确认。 |
| 自动 DDL | 当前仅 PostgreSQL／MySQL 阻塞消息的 nullable 非主键、非 geometry 加列可人工审批。Oracle 源 drift 须 Stop 后建新任务和目标。自动化须明确 record 的 schema 版本、目标 DDL 原子性、回滚及审批。[Schema 变化](../../transfer/docs/transfer-任务语义与同步模式.md#七schema-变化) · [审批恢复配置](../../transfer/docs/transfer-基本概念及配置说明.md#schema-drift-与审批恢复) |
| 多表／无主键 CDC | 捕获准入仍为单源表到新目标表、稳定非空且捕获期间不可改的主键。复合 key 与目标映射须完整。扩展分别解决表身份、路由、每表修订、部分失败和资源生命周期，以及事件身份、更新／删除定位与重复应用。 |
| 类型矩阵扩展 | 未声明或不兼容类型拒绝。新增组合须明确 wire schema、精度／时区、空间维度、目标映射和键，并做全生命周期 E2E。[源类型与空间捕获](../../transfer/docs/transfer-基本概念及配置说明.md#源类型与空间捕获) · [目标应用与位点](../../transfer/docs/transfer-基本概念及配置说明.md#cdc-目标应用与位点) |
| Oracle CDC 高级能力 | 当前限定单实例 CDB／PDB 单表，恢复窗口和事务压力已有只读观测。RAC、普通业务 LOB、长事务阈值／告警策略及归档日志自动治理待评估。[Oracle CDC 配置](../../transfer/docs/transfer-基本概念及配置说明.md#oracle-cdc) |
| [ArcGIS SDE 逻辑变化源](ArcGIS%20SDE支持设计.md) | 需独立 Provider 和真实许可环境验收，确认版本、delta、空间、事务与权限。普通表日志及 Oracle Engine 基础 `MDSYS.SDO_GEOMETRY` 读取各沿原契约。 |

捕获准入、协议拒绝及漂移阻塞沿[CDC 正式契约](../spec/tasks/Transfer数据库CDC.md#transfer-数据库-cdc-v1-契约postgresqlmysqloracle)和[数据库 CDC 语义](../../transfer/docs/transfer-任务语义与同步模式.md#63-数据库-cdc)。

### CDC 数据 Worker 的目标连接

已确认按任务发放目标连接。Transfer Backend 维护任务定义和逐表写批准。持续 Worker 使用独立机器身份向 System 申请已领取任务的目标连接。System 回查 Transfer 的当前执行和批准，按批准中的引擎版本及精确业务表选择连接。

- 申请绑定租户、任务、当前 execution 和该次领取产生的租约凭据。Transfer 从持久状态核验运行状态和租约截止，使用数据库时钟检查逐表批准，同时回查任务定义摘要、应用身份、目标表、批准修订和引擎版本。运行观测中的实例 ID 和 fencing token 可用于识别领取代次，租约凭据只在领取和凭据发放链路传递。
- System 只对持续 Worker 的专用权限开放发放入口。缺少租约、批准已经撤销或到期、任务绑定或引擎版本变化、事实无法确认时，返回拒绝或不可用。发放响应禁用缓存，响应内容不进入日志。目标库登记和结构变更审批身份由各自的进程保管。
- CDC 目标连接发放使用仅含专用权限的 Tenant Service 身份。现行持续 Worker 的业务 Kafka、运行注册和元数据扫描仍由原运行身份承载。专用凭据只交给 System 和持续 Worker。
- Worker 在目标写入事务之外取得连接，避免持有 Transfer 任务锁时经 System 回查同一任务。准备目标和每批应用仍按当前批准、引擎版本和 Provider 的目标表归属检查执行。批准失效时停止后续业务写入和未提交批次的位点推进。
- 验证依次覆盖授权契约与发布配置、System 和 Transfer 单元门禁、实库租约和批准复核。需复验首次领取、恢复及旧领取被接管，确认无批准、过期、撤销、错表或错引擎版本时无凭据响应、无目标连接和无位点推进。业务 Kafka 任务的来源和目标授权规则落实后，再统一删除持续 Worker 的通用引擎凭据读取权。

## 四、Continuous 运行时与观测

| 待评估能力 | 现有边界与实施前置 |
| --- | --- |
| 标准 execution cancel | `sync` 的 `supports_cancel=false` 约束整个类型。bounded 真实取消验收后再议标准 endpoint、API Owner、终态及与任务级 Pause／Stop 的分工。[用户运行控制](../../transfer/docs/transfer-任务语义与同步模式.md#用户运行控制) |
| 单任务跨实例 partition | 当前同一 task 的分区归一个 runtime Owner，Kafka 划分不足以证明 Transfer 的提交位置和租约归属。须明确 partition lease、全局 fencing、rebalance、状态聚合与吞吐。[Continuous 契约](../spec/tasks/Transfer同步执行.md#transfer-continuous-sync-v1-契约) · [运行时语义](../../transfer/docs/transfer-任务语义与同步模式.md#六continuous-运行时) |
| 低频 Meta 统计刷新 | 待确认新鲜度、扫描成本、去重及调度 Owner。目的是刷新 continuous 目标统计，现有 Meta 计划／手工扫描属独立能力。首次扫描和审批补扫按精确目标触发，普通 DML 无此触发。[Meta 能力](../../meta/CLAUDE.md#当前主线状态) · [扫描时机](../../transfer/docs/transfer-任务语义与同步模式.md#八meta-scan-时机) · [写后扫描](../../transfer/docs/transfer-基本概念及配置说明.md#十一写后-meta-扫描) |
| 手工 Meta scan 关联回执 | 审批补扫已有提交回执 UUID，手工扫描完成仍无法回写原 schema change request。须确认 correlation、完成事件、幂等及 Monitor 恢复判据。[公共观测与验收](../../transfer/docs/数据库架构.md#schema-change-公共观测与验收) |
| Flink runtime | 仅在事件时间、stream join、CEP、大规模状态或现有 Runtime 瓶颈有实际证据后评估。继续沿用现有任务与状态契约。 |

## 五、通用目标与执行增强

| 待评估能力 | 现有边界与实施前置 |
| --- | --- |
| `row_filter`／predicate | 待设计通用 transform。现有参数化过滤限 bounded native table query source 的已声明能力，Console 关系型单表支持一层 `all\|any`，MongoDB 基础构建器不生成筛选。encoded／raw copy／continuous／CDC 须各自准入。[查询配置](../../transfer/docs/transfer-基本概念及配置说明.md#23-bounded-query-source-与轻量-etl-构造) · [QueryRuntimeProvider](../spec/addp引擎插件接口规范.md#queryruntimeprovider) |
| Doris Stream Load | 当前 DUPLICATE KEY 明细表走 MySQL 协议批量 INSERT。Stream Load 需独立写入与失败证据。[原生目标写侧](../../transfer/docs/transfer-基本概念及配置说明.md#已接入的原生目标写侧) |
| ClickHouse 写侧 | 当前 MergeTree 批量 INSERT 固定 `ORDER BY tuple()`。自定义排序／分区键及原生批量接口待评估。[StoreProvider](../spec/addp引擎插件接口规范.md#storeprovider) |
| Raw copy 样例与展示 | 已有 bounded snapshot 字节流，限非表 encoded single content 和 `replace`。剩余项是端到端样例、真实页面与展示完善。[架构](../../transfer/docs/design.md) · [主路径](../../transfer/docs/design.md#六raw-copy-主路径) · [配置](../../transfer/docs/transfer-基本概念及配置说明.md#四raw-copy-支持范围) · [记录与字节进度](../../transfer/docs/design.md#八checkpoint-和重试) |

引擎特有能力由对应 Provider 承担。容器子表按[架构约束](../../transfer/docs/design.md#容器子表约束)与[读取布局](../../transfer/docs/transfer-基本概念及配置说明.md#读取布局与入口)选择，按具体格式和目标组合验收。

## 六、验收范围与证据

按[标准验证范围](../../transfer/docs/transfer-任务语义与同步模式.md#十一验证范围)运行。固定源码、实际 Job、失败、修复及未覆盖项以[模块验证原记录](../../transfer/CLAUDE.md#开发与验证)为准。未运行、失败、跳过或未覆盖均保留各自状态。

| 专题 | 增强项须单独核验 |
| --- | --- |
| Watermark | 单字段仅新增、复合游标新增／更新分别取证。核冻结上界、稳定排序、键映射、幂等与提交后 CAS／fencing。已有 resume／upsert 证据只覆盖其原场景，副本、lookback、replay、物理删除另验。 |
| Kafka DLQ／replay | 查询及 `payload_available=true` 各有独立断言。Replay 还须核原 topic、独立执行及隔离目标。 |
| CDC | 逐源／目标组合核 snapshot、insert、update、delete、精度／时区和空间维度。单表证据限单表，空间源捕获与目标写入分别取证。[Oracle 既有验收](../../transfer/docs/transfer-基本概念及配置说明.md#oracle-既有验证与验收边界) · [Oracle 专项入口与清理缺口](../../transfer/README.md#oracle-cdc-专项入口缺口) |
| 取消／分区 | 核真实中断、未提交事务回滚、资源／lease 释放与终态。bounded 分区核覆盖、冻结上界及提交。continuous 分区核归属、接管、旧 Owner fencing、rebalance 和聚合。多 Worker 或吞吐只证明其实际场景。[执行恢复与验收](../../transfer/docs/tables/tasks表.md#执行恢复与验收边界) |
| Meta 刷新／回执 | 分别核触发与精确目标、提交与完成、统计与关联回写。Meta 提交失败保留已写数据／schema。首次扫描与审批补扫分别核重试条件，手工完成尚无回写。提交失败不另建 Monitor incident，Resume、新 execution 或等待本身不足以认定恢复。[写后扫描与错误边界](../../transfer/docs/数据库架构.md#九写后-meta-扫描) · [审批补扫 claim](../../transfer/docs/数据库架构.md#审批补扫-claim-与失败边界) · [来源与精确目标](../spec/tasks/生产来源与产物扫描.md#生产执行与后台扫描的来源) |
| 查询与权限 | 分别核 capability、参数类型、同一 PreparedQuery 的 ReadSet、纳管源 `export` 及 OutputLineage 拒绝条件。目录可见、任务保存与获准执行分别记录。[任务与资源权限](../../transfer/docs/transfer-基本概念及配置说明.md#13-租户阶段的任务授权) · [导出保护](../spec/addp数据安全与隐私保护实现规范.md#104-transfer-export-动作) |
| Doris／ClickHouse 写侧 | 现有 INSERT 证据限 snapshot `replace/append`。upsert、可恢复增量、空间与 CDC 仍不在支持范围。分核执行权限及数据库写、建表、删除权限。失败须回读目标，Abort 只影响未提交范围。[能力声明](../spec/addp引擎能力声明规范.md#一基本原则) · [写入策略与失败](../../transfer/docs/transfer-基本概念及配置说明.md#六写入策略) |
| Raw copy | 核源读、目标写／删除权限、目标完整性及失败后状态。先删后写无原子替换保证，checkpoint 不支持断点续传。纳管源沿资源级失效关闭。[Planner](../../transfer/backend/internal/planner/raw_copy_test.go) · [内存 Provider](../../transfer/backend/internal/executor/raw_copy_test.go) · [模块门禁](../../transfer/README.md#常规模块与专项门禁)。 |
