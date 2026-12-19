# ADDP 任务执行管理统一收口专题

更新时间：2026-11-23

公共执行、Graph 基础持久运行、十个 Cleanup Owner 与安全读取已接线。Manager、Transfer 各三项原生清理有固定 Hosted 证据，Transfer 后继 Kafka／CDC 套件也已通过。[按固定版本查验](#八关键证据与未决方案)

- **待补实测**。最近执行三状态导航、正式用户阶段追踪、Manager 迟到写入和几何差集执行日志均有前置证据，仍缺各自的实际验收结果。按[待补验收](#待补验收)查阅。
- **需先评审或暂缓**。Graph 新建图与目标关闭的准入、Provider 信任边界和旧协议切换须先确认。Graph 高级恢复、Transfer 硬终止后的生产核清及历史／closed Tenant 治理维持暂缓。[评审与暂缓事项](#待评审与暂缓事项)
- [剩余事项与关闭条件](#准确剩余清单与推进顺序) · [真实导航与日志验收](#九最近执行与同次回跳的真实验收补充runner-与相关-linux-已完成单次实跑在导航前失败)

## 一、范围与正式契约

本专题处理 execution 创建后的领取、运行、续租、恢复、终结和安全投影，含一次性与运维执行。触发、Cron、DAG 和 Owner scheduler 迁移归[调度与任务编排统一改造专题](ADDP调度与任务编排统一改造专题.md)。

- [任务体系规范](../spec/addp任务体系规范.md) · [术语表](../concepts/addp术语表.md) · [执行记录与租约](../spec/tasks/执行记录与租约.md) · [模块任务契约](../spec/tasks/模块任务契约.md) · [执行监控](../spec/tasks/执行监控.md)
- [Cleanup 体系规范](../spec/addp-cleanup体系规范.md) · [Transfer 同步执行](../spec/tasks/Transfer同步执行.md) · [引擎插件接口规范](../spec/addp引擎插件接口规范.md)
- [测试与验收规范](../spec/addp测试与验收规范.md) · [Owner 补充门禁](../spec/testing/Owner补充门禁.md) · [CI 与交付规范](../spec/testing/CI与交付规范.md)

## 二、统一职责与生命周期

Common 维护公共状态、时间、attempt、租约及受控写入。Owner 冻结输入，裁定权限、结果、外部效果和安全恢复。System 协调 Cleanup 和目的限定执行授权。Monitor 按当前 Owner 裁决读取安全投影，GET 无状态推进。[公共时间、领取和恢复](../spec/tasks/执行记录与租约.md#bounded-execution-领取租约和恢复契约)

恢复 pending 保留 UUID／created_at，清空原 attempt 的时间与租约，按契约重签派生授权。重新领取才写新开始时间与 attempt，人工重试创建新 execution。Owner 同事务提交 PG 效果、公共终态与必要回执。外部效果独立登记，失权旧执行禁止写回，未知效果禁止自动重发。Transfer continuous 继续使用自身 position、runtime lease 与 fencing，通过受控适配更新公共事实。

## 三、Graph 已实施路径与恢复边界

Graph Backend 内嵌有界监督器，沿 Common 持久队列。锁外调用原生引擎。运行前复核冻结输入、目标和当前权限，失联默认失败，取消以准确 attempt 的持久意图与实际收敛认定。[入队与冻结输入](../spec/tasks/模块任务契约.md#graph-持久入队与冻结输入) · [取消、失联与待核清](../spec/tasks/模块任务契约.md#graph-取消失联与待核清) · [事务与锁顺序](../spec/tasks/模块任务契约.md#graph-事务与锁顺序) · [Cleanup 准入](../spec/tasks/模块任务契约.md#graph-与-cleanup-准入)

当前 reconcile 只消费完整 known 操作。可信原生绑定、恢复证据 Provider 与正向 reopen 暂缓，缺证据保持 409。System 永久登记身份只证明登记。FalkorDB 4.20.6 仍缺代际及回执证明，Neo4j 当前自动重试入口与未来受控原生操作的区别见[正式恢复契约](../spec/tasks/模块任务契约.md#graph-原生身份与恢复证据)。[Neo4j T2 反例](#841-固定neo4j原生身份反例t2) · [正向恢复待决项](#842-正向恢复的新边界待讨论)

## 四、Cleanup 已实施路径与外部效果

### 4.1 单一持久队列及父子结论

System 原事务冻结请求、主体、范围、确认、截止及参与 Owner，预建父子 pending。唯一队列为 `common.task_executions`，Owner 领取子执行并提交合法结果。父关闭只封准入，原截止冻结结论，恢复只重读持久事实。当前 lease 内真实迟到结果可保存，父终态保持，失权及 unknown 继续隔离。旧 Redis Stream、watcher 和 GET 写状态路线已移除。[持久队列与完成回执](../spec/addp-cleanup体系规范.md#持久队列与完成回执)

### 4.2 已确认的授权与安全读取

通用 Cleanup 要当前 `system.cleanup.execute`，Engine 删除派生要当前 `system.engine.delete`。Owner runtime 按持久 cause 及准确父子、attempt 和 lease 复核原用户权限。范围限 active Tenant 可信来源，closed Tenant 暂缓。[Cleanup 执行授权](../spec/addp-cleanup体系规范.md#cleanup执行授权)

公共读取逐项裁决父子权限，协调关闭只按持久证据投影。专业结果由 Owner 按现有窄权限、第一方 Tenant User 和精确范围提供，System 浏览器经 Gateway 按需读取。身份切换、失败和迟到响应清旧值。请求、回执和专业结果有独立留存边界，研发旧记录清理许可限原范围。[安全展示](../spec/addp-cleanup体系规范.md#协调关闭与模块未开始的安全展示) · [专业结果读取](../spec/addp-cleanup体系规范.md#owner-专业结果读取)

### 4.3 Owner 外部效果与删除语义

通用 Cleanup 十 Owner 与 Engine 删除七 Owner 按持久 cause 冻结。[职责边界](../spec/addp-cleanup体系规范.md#三职责边界)

| 领域 | 本专题保留的实施结论 |
| --- | --- |
| Meta／Manager | Meta 处理本域 PG，Manager 独立清理自身索引。手动 execute 须同次 scan 与确认显式配对，Meta-only 返回 409／`cleanup_manager_scope_required`。 |
| Manager | GLB 保留 Cleaned 输入审计及 execution → Task → 产物锁序。对象／索引 hold 持久绑定准确目标与 attempt，未知效果或结果事务失败时保留隔离，禁止重发。 |
| Transfer | Engine 删除停实际 invocation 并清自有 Capture，保留并禁用任务、保留 DLQ 和业务行。显式 task DELETE 独立处理 DLQ。新 producer 遇未决隔离返回 409／`transfer_cleanup_unresolved`，外部清理失败仍为 503。 |

`transfer.capture_cleanup` 仅允许对应 Backend runtime 以当前父子绑定、attempt／lease 和原用户 Engine 删除权限访问准确 deleting Engine 的连接。凭据仅当次内存使用，普通连接仍核 active／online。[Transfer 执行契约](../spec/tasks/Transfer同步执行.md) · [用途门禁](#81-已完成的实现与确定性门禁) · [真实删除证据](#82-已取得的真实运行证据)

## 五、验收入口与证据口径

### 5.1 标准入口

- **PG 与原生。** Common：`make test-common-postgres`。Graph：同入口加 `COMMON_POSTGRES_TEST_ARGS="--test graph"`，原生分别走 `make test-common-falkordb-unit`、`make test-common-falkordb`、`make test-common-neo4j`。System：`make test-system-cleanup`、`make test-system-iam-postgres`。其他 Owner 沿现有 PostgreSQL 和 `make test-module MODULE=<owner>`。
- **确定性与 Hosted。** 沿 `make test-execution-online-ci-runner`、`make test-graph-online-runner`、`make test-cleanup-native-online-runner`、`make test-t2-ci-registration`。真实入口为 `make test-online ONLINE_SUITE=<suite>`，实际运行须单独确认。

固定源码的分项执行、聚合及真实覆盖分别认定。queued、skipped、cancelled 和未运行均无通过结论。历史聚合失败保留。[Owner 矩阵](../spec/testing/Owner补充门禁.md#graphcleanup-执行管理最小验证矩阵) · [CI 与交付](../spec/testing/CI与交付规范.md)

### 5.2 专项身份、故障与退出

`cleanup-native-effects` 每轮显式选择一个 case，断言以 `scripts/test/execution-online-contract.json` 为准。三名普通 User 分离，Engine User 按四项生命周期权限与两项专业结果读取权限组合。Manager 源准备走正式授权，Transfer 此批只验当前任务权限下的读取，源 Grant／Deny、撤权及运行中收权未覆盖。

故障限当轮精确目标，独立原生探针核验效果，回包丢失须证明真实发送、上游响应及零重发。退出恢复控制与 barrier、清理自有对象，业务失败、清理和零残留分别记录。[原生 Cleanup 的身份、诊断与退出规则](../spec/testing/T4-Online验收规范.md#原生-cleanup-的独立有限验收)

## 六、剩余工作与共享环境

本节只保留当前结论、验收缺口和下一步。逐轮命令、完整日志及已关闭的中间问题归档在对应[验收证据索引](../spec/testing/验收证据索引.md)和 Owner 专题中，不在本专题重复维护。

### 对账口径与已落地项

公共执行、Graph 基础事务、System 协调、安全投影、Manager／Transfer 原生清理和 Transfer CDC 已有固定版本证据。通过只代表对应源码、环境和场景，不能外推到 Hosted 业务验收。核心限制如下。

| 范围 | 当前结论 | 仍未覆盖 |
| --- | --- | --- |
| Common／Graph／System | 公共队列、锁序、父子回执、恢复准入、关闭回滚和安全读取已通过固定 PG／Go 门禁。 | 跨类锁、真实丢回包、新图提交围栏及正向 reopen。 |
| Manager | GLB、对象和索引清理已有 Hosted 结果，迟到写入只有 runner 证据。 | 真实 Hosted late-writer。 |
| Transfer | Engine、Capture、DLQ 和 CDC 审批已有 Hosted 结果，业务行与 DLQ 保留边界已确认。 | 硬终止后的生产核清、源撤权和完整 Owner 物理矩阵。 |
| Graph／Cleanup 业务故障 | 已有确定性 runner 与原生 T2。 | 完整 Hosted 故障矩阵和跨 Owner 离线恢复。 |
| 阶段追踪与执行日志 | 安全 DTO、前端状态和受控浏览器门禁已通过。 | 正式 Tenant User → Gateway → Owner → Tempo 的完整链路。 |

固定源码和 Job 仍以[Owner 矩阵](../spec/testing/Owner补充门禁.md#graphcleanup-执行管理最小验证矩阵)、[CI 与交付规范](../spec/testing/CI与交付规范.md)及各历史证据专题为准。queued、skipped、cancelled、未运行和证据不完整均不计为通过。

### 本次新增关闭的记录缺口

原 scan 基线、Graph 输入冻结、最近执行导航的确定性门禁、共享前端登记以及 Transfer CDC 审批精度已经关闭。每项的固定源码、实际 Job、首败和范围见对应历史证据专题，本文只保留“已关闭但不能外推”的结论。

### 准确剩余清单与推进顺序

#### 待补验收

| 事项 | 关闭条件 |
| --- | --- |
| 真实三状态导航 | 同一真实 Tenant User 实测 pending、running、success／failed、Monitor 回跳、权限撤回和清理。 |
| 正式用户阶段追踪 | 复验 A1–A7，取得正式 API、Tempo、Console 和清理回执。 |
| Graph PG 与 Cleanup 消费者 | 补跨类锁、外键锁、父撤权、非法计数、双语展示和真实双连接顺序。 |
| Manager 迟到写入 | Hosted 核准确 attempt、迟到失败、父 timeout、hold、409 和零残留。 |
| Graph／Cleanup Hosted 故障 | 逐 profile 证明平台上下文、审计、父子树、外部效果和恢复。 |
| 几何差集执行日志 | Hosted 核本人读取、五次终态、刷新回跳、预算、撤权和清理。 |

#### 待评审与暂缓事项

Graph 可信原生绑定、恢复证据 Provider、正向 reopen、Transfer 硬终止后的生产删除、历史／closed Tenant 治理和旧协议切换继续暂缓。任何新增原生效果、运行体停止、恢复证据或权限范围都必须先确认正式契约和可信来源。

共享环境顺序固定为只读清单、确认窗口与范围、停止旧受理和运行体、清零活动与 unknown、按归属清理、标准启动、核新旧路径退出。测试库只使用 `addp_test` 和 `addp_iam_test`。

### 本轮 PG 增补验证

Common、System 和 Graph 的锁序、父子准入、审核竞争、输入冻结、Cleanup 竞争和终态回滚已在固定版本的真实 PG 门禁中通过。结果只覆盖受控夹具和准确对象。Graph 高级恢复、真实业务图、对象存储、跨进程和 Hosted 业务链路仍未覆盖。[Graph 任务契约](../spec/tasks/模块任务契约.md) · [Owner 矩阵](../spec/testing/Owner补充门禁.md#graphcleanup-执行管理最小验证矩阵)

<a id="graph-基础-pg-增补验证"></a>
<a id="graph-g8-输入冻结验证"></a>
<a id="graph-scan-后候选漂移核查与已确认方案"></a>
<a id="commongraph-原-scan-基线修复实施验证"></a>
<a id="graph-审核与-cleanup-竞争-pg-增补验证"></a>
<a id="graph-同项审核竞争-pg-增补验证"></a>
<a id="graph-入队与-cleanup-竞争-pg-增补验证"></a>
<a id="graph-任务材料删除与-cleanup-竞争-pg-增补验证"></a>
<a id="graph-图配置删除与-cleanup-竞争-pg-增补验证"></a>
<a id="graph-cleanup-已领取子执行与父关闭-pg-增补验证"></a>
<a id="graph-cleanup-最终子终态更新回滚-pg-增补验证"></a>

## 七、确认范围与协作分工

按正式契约 → Common → Graph → Cleanup 推进。主责维护契约、Owner 实现与专项证据，CI 维护门禁、选路和登记。新 Hosted、共享环境切换及权限、概念或模块边界变化须单独确认，其他事项沿本页剩余清单推进。

## 八、关键证据与未决方案

### 8.1 已完成的实现与确定性门禁

恢复 pending 清空 `started_at`、十 Owner 接线、Manager 代理与两阶段读取、Transfer 窄连接、Kafka 精确缺失、权限目录和安全快照均已有固定版本门禁。完整源码、Job 和跳过项见[验收证据索引](../spec/testing/验收证据索引.md)及[CI 与交付规范](../spec/testing/CI与交付规范.md)。

### 8.2 已取得的真实运行证据

Quality bounded recovery、Transfer DLQ unknown、Engine 清理基线、Capture unknown 和 CDC 两条 Kafka 路径已有 Hosted 证据。共同结论是恢复使用新 attempt，业务行与必要 DLQ 保留，unknown 阻断重发或删除，清理按准确对象和归属执行。证据范围不包含 Graph 正向 reopen、Manager late-writer 或完整 Cleanup 矩阵。

### 8.3 过程记录合并：已修正问题与仍未知的历史原因

已归并的首败只保留影响结论的内容。Capture 首轮错误使用可调度 seed，已改为 `prepare_task` 的禁用调度；DLQ／Engine 早期未完成轮次后来未复现，根因仍未知。后续验证不得把历史 workaround 或聚合结果当作业务通过。

### 8.41 固定 Neo4j 原生身份反例 T2

Neo4j 5.26.24 固定连接和同卷重启可读，错密码可拒绝。同名新卷为空，复制数据库归档或克隆原生 system 存储可能复现相同 ID，因此 `db.info`、`databaseID`、地址和登记 ID 均不能证明原物理代际。Linux 复验九阶段通过且零残留，缺 initial-password 的启动失败保留为首败。可信绑定、正向 reopen、写入与停止证明仍未实现。[Neo4j 恢复证据](../spec/tasks/模块任务契约.md#graph-原生身份与恢复证据)

### 8.42 正向恢复的新边界（待讨论）

同一引擎搬迁或恢复原登记对象沿原 `engine_id`，接入不同实际引擎必须显式重绑，历史 execution 快照不变。地址、名称、配置 version、登记 ID 和已测原生 ID 都不足以证明物理代际。可信 Provider 必须独立于数据副本，能证明存储替换、运行体停止和业务效果，且回执与公共终态原子提交。当前禁止自动重放，先确认概念、职责和正式契约。

<a id="841-固定neo4j原生身份反例t2"></a>
<a id="842-正向恢复的新边界待讨论"></a>

### 8.43 Manager 原生成功基线准备

Manager 原生成功、对象效果未知、索引效果未知三类 case 已有 Hosted 证据。成功基线证明对象／索引出现和 Engine 删除后的消失，unknown 轮次证明 hold、409、拒重发和源字节保留。缺口只剩迟到写入的真实 Hosted 与个别外部回执，公共准入、授权、扫描、清理顺序沿 [T4 原生 Cleanup 契约](../spec/testing/T4-Online验收规范.md#原生-cleanup-的独立有限验收)。

<a id="原生成功manager-success"></a>
<a id="对象效果未知manager-object-unknown"></a>
<a id="索引效果未知manager-index-unknown"></a>

### 8.44 Manager 迟到写入验收准备

`manager-late-writer` 的 runner 已通过 408 项和 12 类反例。Hosted 尚未运行。正式验收必须证明旧 attempt 在租约失效后失败、父项按原截止进入 timeout、hold 与 409 保持、源字节不变并零残留。禁止用 runner 或受控回调替代 Hosted。

### 8.45 Transfer CDC 审批精度与 Kafka 旧会话（后继 19 项已通过；额外核清待讨论）

固定 `d12e8279b3dacb87f9fc196aa3f2ddb79598e0dd` 的 19 项 Hosted 通过，覆盖 CDC 审批、Basic／Deep 串接和两条 Kafka 路径，外层零残留。正常退出可删除准确 DLQ，硬终止因旧 invocation 缺可信 `Run` 停止证明而返回 503，禁止重发和删除。未来若开放硬终止后的删除，必须先证明运行单元代次、进程退出、DLQ 在途排空或被围栏拒绝，并保存准确核清事实。

## 九、最近执行与同次回跳的真实验收补充（runner 与相关 Linux 已完成，单次实跑在导航前失败）

<a id="843-manager-原生成功基线准备"></a>
<a id="844-manager-迟到写入验收准备"></a>
<a id="845-transfer-cdc-审批精度与-kafka-旧会话后继-19-项已通过-额外核清待讨论"></a>
<a id="94-每个状态的导航与断言"></a>
<a id="95-时间调用安全报告与清理"></a>
<a id="97-本轮实施与证据边界"></a>
<a id="98912-本机隔离实跑与后续诊断"></a>
<a id="913-采样链路只读对账与最小方案开发本机及相关linux已通过"></a>
<a id="915-执行日志真实验收补充方案与实现"></a>

### 9.1–9.7 真实导航契约与已验证范围

阶段追踪和最近执行导航已接入 runner、Console、Monitor、Develop 与安全 DTO 门禁。保留 A1–A7、同 UUID 回跳、pending 清空 `started_at`、running 写新 attempt、自然缺样与权限撤回规则。受控浏览器和 Linux 门禁通过，正式 Tenant User → Gateway → Owner → Tempo → Console 真实链路仍未完成。

<a id="tenant-stage-chain-acceptance"></a>

真实验收必须使用固定源码、正式用户、准确 Tenant、真实登录和精确权限。样本、调用预算、清理和安全输出沿[租户执行阶段追踪](../spec/tasks/执行监控.md#租户执行阶段追踪)与[追踪与日志关联](../spec/observability/追踪与日志关联.md#租户阶段与浏览器首败)。未知受理、错码、错绑、超预算或未执行不计自然缺样或通过。

### 9.8～9.12 本机隔离实跑与后续诊断

三次独立固定检出均在正式业务导航前停止。代表性首败依次为 HTTP 503／样本未知、产品镜像 APT 退出 100、资源采样四秒截止。前两轮未进入业务，第三轮未进入 APT；三轮外层零残留，但正式删除、注销拒绝和业务样本回执不完整，causal-link、三状态导航和同次回跳未验。修订后的请求诊断与 APT 前序取证门禁已通过，不能替代真实窗口。

<a id="98-单次本机隔离实跑成功样本前置-http-5032026-11-15"></a>
<a id="910-携带诊断的单次实跑首个产品镜像-apt-失败2026-11-15"></a>
<a id="912-携带-apt-诊断的单次实跑编译阶段资源采样截止2026-11-16"></a>
<a id="99-成功样本前置请求的安全诊断"></a>
<a id="911-同次-apt-前序错误的有界安全取证"></a>

### 9.13 采样链路只读对账与最小方案

固定 4 秒绝对截止、归属绑定、非原子清单、回收后再测量和失败清理边界已通过确定性门禁。对账只能定位到命令等待区间，不能归因到 CLI、daemon、存储或宿主调度。真实隔离窗口仍待确认，先核完整采样、取消清理，再处理 APT、HTTP 503、causal-link 和三状态导航。

### 9.14 工作流结构化执行日志

Runtime、GeoPython 和离线入口共用结构化日志契约。页面区分未读、加载、有记录、空和失败，身份切换清空旧值。有效租约终态可写入，硬终止缺回执按缺失。实时流、未产生日志 Runtime、Query／Notebook 仍未覆盖。固定 Go、PG、前端和 Python 门禁已有结果，但 Platform 聚合曾因无关来源漂移失败，不能计为完整业务验收。

### 9.15 执行日志真实验收补充方案与实现

`vector-topology-persistence` 仅对 `geometry-difference` 五次既有执行补日志只读验收。成功须有同 UUID 的九行混合几何日志，四类失败须各有固定阶段和唯一 ERROR，页面刷新保持 UUID 与回跳，清理分别核源、成果、扫描、血缘、会话和部署。runner、夹具和受控页面已验，真实 GeoPython 回执、本人读取、撤权和 Hosted 清理仍待确认。
