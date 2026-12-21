# ADDP 任务执行管理统一收口专题

公共执行、Graph 基础持久运行、十个 Cleanup Owner 与安全读取已接线。Manager 和 Transfer 各三项原生清理、后续 Kafka／CDC 见[固定证据](执行恢复证据与未决方案.md#八关键证据与未决方案)。

- **待补实测**。最近执行三状态导航、正式用户阶段追踪、Manager 迟到写入和几何差集执行日志均有前置证据，仍缺各自的实际验收结果。按[待补验收](#待补验收)查阅。
- **需先评审或暂缓**。Graph 新建图与目标关闭的准入、Provider 信任边界和旧协议切换须先确认。Graph 高级恢复、Transfer 硬终止后的生产核清及历史／closed Tenant 治理维持暂缓。[评审与暂缓事项](#待评审与暂缓事项)
- [剩余事项与关闭条件](#准确剩余清单与推进顺序) · [真实导航与日志验收](#九最近执行与同次回跳的真实验收补充runner-与相关-linux-已完成单次实跑在导航前失败)

## 一、范围与正式契约

本专题处理 execution 创建后的领取、运行、续租、恢复、终结和安全投影，含一次性与运维执行。触发、Cron、DAG 和 Owner scheduler 迁移归[调度与任务编排统一改造专题](ADDP调度与任务编排统一改造专题.md)。

- [任务体系规范](../spec/addp任务体系规范.md) · [术语表](../concepts/addp术语表.md) · [执行记录与租约](../spec/tasks/执行记录与租约.md) · [模块任务契约](../spec/tasks/模块任务契约.md) · [执行监控](../spec/tasks/执行监控.md)
- [Cleanup 体系规范](../spec/addp-cleanup体系规范.md) · [Transfer 同步执行](../spec/tasks/Transfer同步执行.md) · [引擎插件接口规范](../spec/addp引擎插件接口规范.md)
- [测试与验收规范](../spec/addp测试与验收规范.md) · [Owner 补充门禁](../spec/testing/Owner补充门禁.md) · [CI 与交付规范][doc1]

## 二、统一职责与生命周期

Common 维护公共状态、时间、attempt、租约及受控写入。Owner 冻结输入，裁定权限、结果、外部效果和安全恢复。System 协调 Cleanup 和目的限定执行授权。Monitor 按当前 Owner 裁决读取安全投影，GET 无状态推进。[公共时间、领取和恢复](../spec/tasks/执行记录与租约.md#bounded-execution-领取租约和恢复契约)

恢复 pending 保留 UUID／created_at，清空原 attempt 的时间与租约，按契约重签派生授权。重新领取才写新开始时间与 attempt，人工重试创建新 execution。Owner 同事务提交 PG 效果、公共终态与必要回执。外部效果独立登记，失权旧执行禁止写回，未知效果禁止自动重发。Transfer continuous 继续使用自身 position、runtime lease 与 fencing，通过受控适配更新公共事实。

## 三、Graph 已实施路径与恢复边界

Graph Backend 内嵌有界监督器，沿 Common 持久队列。锁外调用原生引擎。运行前复核冻结输入、目标和当前权限，失联默认失败，取消以准确 attempt 的持久意图与实际收敛认定。[入队与冻结输入](../spec/tasks/模块任务契约.md#graph-持久入队与冻结输入) · [取消、失联与待核清](../spec/tasks/模块任务契约.md#graph-取消失联与待核清) · [事务与锁顺序](../spec/tasks/模块任务契约.md#graph-事务与锁顺序) · [Cleanup 准入](../spec/tasks/模块任务契约.md#graph-与-cleanup-准入)

当前 reconcile 只消费完整 known 操作。可信原生绑定、恢复证据 Provider 与正向 reopen 暂缓，缺证据保持 409。System 永久登记身份只证明登记。FalkorDB 4.20.6 仍缺代际及回执证明，Neo4j 当前自动重试入口与未来受控原生操作的区别见[正式恢复契约](../spec/tasks/模块任务契约.md#graph-原生身份与恢复证据)。[Neo4j T2 反例](执行恢复证据与未决方案.md#841-固定neo4j原生身份反例t2) · [正向恢复待决项](执行恢复证据与未决方案.md#842-正向恢复的新边界待讨论)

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

`transfer.capture_cleanup` 仅允许对应 Backend runtime 以当前父子绑定、attempt／lease 和原用户 Engine 删除权限访问准确 deleting Engine 的连接。凭据仅当次内存使用，普通连接仍核 active／online。[Transfer 执行契约](../spec/tasks/Transfer同步执行.md) · [用途门禁](执行恢复证据与未决方案.md#81-已完成的实现与确定性门禁) · [真实删除证据](执行恢复证据与未决方案.md#82-已取得的真实运行证据)

## 五、验收入口与证据口径

### 5.1 标准入口

- **PG 与原生。** Common：`make test-common-postgres`。Graph：同入口加 `COMMON_POSTGRES_TEST_ARGS="--test graph"`，原生分别走 `make test-common-falkordb-unit`、`make test-common-falkordb`、`make test-common-neo4j`。System：`make test-system-cleanup`、`make test-system-iam-postgres`。其他 Owner 沿现有 PostgreSQL 和 `make test-module MODULE=<owner>`。
- **确定性与 Hosted。** 沿 `make test-execution-online-ci-runner`、`make test-graph-online-runner`、`make test-cleanup-native-online-runner`、`make test-t2-ci-registration`。真实入口为 `make test-online ONLINE_SUITE=<suite>`，实际运行须单独确认。

固定源码的分项执行、聚合及真实覆盖分别认定。queued、skipped、cancelled 和未运行均无通过结论。历史聚合失败保留。[Owner 矩阵][doc2] · [CI 与交付][doc1]

### 5.2 专项身份、故障与退出

`cleanup-native-effects` 每轮显式选择一个 case，断言以 `scripts/test/execution-online-contract.json` 为准。三名普通 User 分离，Engine User 按四项生命周期权限与两项专业结果读取权限组合。Manager 源准备走正式授权，Transfer 此批只验当前任务权限下的读取，源 Grant／Deny、撤权及运行中收权未覆盖。

故障限当轮精确目标，独立原生探针核验效果，回包丢失须证明真实发送、上游响应及零重发。退出恢复控制与 barrier、清理自有对象，业务失败、清理和零残留分别记录。[原生 Cleanup 的身份、诊断与退出规则](../spec/testing/T4-Online验收规范.md#原生-cleanup-的独立有限验收)

## 六、剩余工作与共享环境

固定记录见[验收证据索引](../spec/testing/验收证据索引.md)。

### 对账口径与已落地项

仅按记录的源码、环境和场景认定通过。

| 范围 | 当前结论 | 仍未覆盖 |
| --- | --- | --- |
| Common／Graph／System | 公共队列、锁序、父子回执、恢复准入、关闭回滚和安全读取已通过固定 PG／Go 门禁。 | 跨类锁、真实丢回包、新图提交围栏及正向 reopen。 |
| Manager | GLB、对象和索引清理已有 Hosted 结果，迟到写入只有 runner 证据。 | 真实 Hosted late-writer。 |
| Transfer | Engine、Capture、DLQ 和 CDC 审批已有 Hosted 结果，业务行与 DLQ 保留边界已确认。 | 硬终止后的生产核清、源撤权和完整 Owner 物理矩阵。 |
| Graph／Cleanup 业务故障 | 已有确定性 runner 与原生 T2。 | 完整 Hosted 故障矩阵和跨 Owner 离线恢复。 |
| 阶段追踪与执行日志 | 安全 DTO、前端状态和受控浏览器门禁已通过。 | 正式 Tenant User → Gateway → Owner → Tempo 的完整链路。 |

固定源码和 Job 仍以[Owner 矩阵][doc2]、[CI 与交付规范][doc1]及各历史证据专题为准。queued、skipped、cancelled、未运行和证据不完整均不计为通过。

### 本次新增关闭的记录缺口

已补原 scan 基线、Graph 输入冻结、最近执行导航确定性门禁、共享前端登记和 CDC 审批精度。以各专题固定源码、Job、首败及覆盖范围为准。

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

Graph 输入、审核竞争与 Cleanup 回滚沿 PG 证据核对，正式用户阶段追踪另看真实窗口。

<a id="固定版本门禁与未验范围"></a><a id="graph-cleanup-准入竞争与终态回滚"></a><a id="graph-审核竞争"></a><a id="graph-输入冻结与原-scan-基线"></a>[执行事务与阶段追踪验证](执行事务与阶段追踪验证.md) · <a id="租户任务执行到阶段追踪已确认最小切片"></a>[租户任务执行到阶段追踪（已确认最小切片）](执行事务与阶段追踪验证.md#租户任务执行到阶段追踪已确认最小切片) · <a id="1-环境身份与权限"></a><a id="2-固定样本与真实路径"></a><a id="3-两类核心断言与页面验收"></a><a id="4-观察预算证据与清理"></a><a id="5-确认后的实施顺序"></a><a id="三次本机隔离实跑"></a><a id="凭据修订与-causal-link-取证"></a><a id="固定版本门禁"></a><a id="commongraph-原-scan-基线修复实施验证"></a><a id="graph-cleanup-已领取子执行与父关闭-pg-增补验证"></a><a id="graph-cleanup-最终子终态更新回滚-pg-增补验证"></a><a id="graph-g8-输入冻结验证"></a><a id="graph-scan-后候选漂移核查与已确认方案"></a><a id="graph-任务材料删除与-cleanup-竞争-pg-增补验证"></a><a id="graph-入队与-cleanup-竞争-pg-增补验证"></a><a id="graph-同项审核竞争-pg-增补验证"></a><a id="graph-图配置删除与-cleanup-竞争-pg-增补验证"></a><a id="graph-基础-pg-增补验证"></a><a id="graph-审核与-cleanup-竞争-pg-增补验证"></a><a id="tenant-stage-chain-acceptance"></a><a id="正式用户阶段追踪真实链路验收方案凭据fixture已修复本机真实链路待复验"></a>[正式用户阶段追踪真实链路验收方案（凭据fixture已修复；本机真实链路待复验）](执行事务与阶段追踪验证.md#正式用户阶段追踪真实链路验收方案凭据fixture已修复本机真实链路待复验)

## 七、确认范围与协作分工

按正式契约 → Common → Graph → Cleanup 推进。主责维护契约、Owner 实现与专项证据，CI 维护门禁、选路和登记。新 Hosted、共享环境切换及权限、概念或模块边界变化须单独确认，其他事项沿本页剩余清单推进。

## 八、关键证据与未决方案

按固定版本区分确定性门禁、真实运行和待决方案。

<a id="81-已完成的实现与确定性门禁"></a><a id="82-已取得的真实运行证据"></a><a id="83-过程记录合并已修正问题与仍未知的历史原因"></a><a id="841-固定neo4j原生身份反例t2"></a><a id="842-正向恢复的新边界待讨论"></a><a id="843-manager-原生成功基线准备"></a><a id="原生成功manager-success"></a><a id="对象效果未知manager-object-unknown"></a><a id="索引效果未知manager-index-unknown"></a><a id="844-manager-迟到写入验收准备"></a><a id="runner-验证结果"></a><a id="真实-hosted-待核验"></a><a id="运行范围与预算"></a><a id="845-transfer-cdc-审批精度与-kafka-旧会话后继-19-项已通过额外核清待讨论"></a>[执行恢复证据与未决方案](执行恢复证据与未决方案.md)

## 九、最近执行与同次回跳的真实验收补充（runner 与相关 Linux 已完成，单次实跑在导航前失败）

### 9.1 目标与既有覆盖

[Develop 专业详情导航](../spec/tasks/执行监控.md#develop-专业详情导航)规定最近受理、同 UUID 专业结果与回到原筛选／分页。Develop PG、`console/frontend/e2e/execution-result-navigation.spec.js` 与 `307de5e6b` 的 320 项 Linux 浏览器及构建已有分层证据。

原 `make test-monitor-traces-local` 在父子终态后按 UUID 直开 Monitor。任务行 → Develop 结果 → 同次回跳另需覆盖 pending／running／success，实际止点见 §9.8–9.12。

### 9.2 保持的身份、部署与证据边界

沿[四身份与原 11 项权限](执行事务与阶段追踪验证.md#1-环境身份与权限)和[固定产品链路](执行事务与阶段追踪验证.md#2-固定样本与真实路径)。业务 User 无配置、平台 Trace／日志或 `task.update` 权限，合成 Engine 由准备 User 操作。Develop 前端纳入构建、就绪和清理，限 0.025 CPU／32 MiB；含浏览器和采样共 7.825 CPU／10016 MiB。[固定源码与输入](#97-本轮实施与证据边界)

保留阶段追踪 A1–A7、两组四次执行、四次浏览器读取及原 causal-link 首败。仅观察真实调度，禁止停 Worker／Backend、改私表或伪造状态。

### 9.3 推荐样本：沿原单 Engine 额度产生真实排队

须从源码和部署证明单一 Develop Backend 沿默认 `develop.execution_policy`（Query 总并发 20、单 Engine 5）。业务 User 无 `develop.configuration.read/update`，不可授予、调配置或查私表。缺少准入证据即停，排队以实际状态认定。[执行策略](../spec/configuration/执行与模块策略.md#develop-配置字段与范围)

同一业务 User 和自有 PostgreSQL Engine 上创建 **6 个 query 定义，正式提交 7 次**：五个占位各一次、导航定义两次。连同原样本，整轮至多 8 个 Develop 定义、2 个编排定义、11 个 execution（2 父＋9 Develop）。未知受理即停，占位计入资源采样，不补交或增设候选。

固定合成 SQL 为 `SELECT 42 AS fixture_value FROM pg_catalog.pg_sleep(20)`，上限一行、超时 30 秒。查询无业务表读取、建表或写入，沿用执行结束后的有界结果保存。已有 Develop preflight／Provider 确定性覆盖，真实运行仍须正式预检与授权。拒绝即保留首败，禁止换 SQL、加权限或临时修样本。

| 次序 | 真实状态与断言 |
| --- | --- |
| 1 | 导航定义首次提交至 success，记录旧 UUID 与实际受理顺序，保持定义与冻结输入。 |
| 2 | 分别提交五个占位并按准确 UUID 核实全部 running，随即再次提交导航定义。产品实际返回目标 pending，`last_execution_id` 等于此次 202 的 UUID。 |
| 3 | pending 时完成导航与回跳。目标 `started_at` 为空、attempt=0，无有效运行租约或已完成结果。 |
| 4 | 占位自然结束，目标由产品实际 claim。同一 UUID 进入 running，写入本次开始时间、attempt=1，再走完整导航。 |
| 5 | 同一 UUID 自然 success，结果恰为一行 42，完成第三次导航。五个占位也逐一核实终态。 |

### 9.4 每个状态的导航与断言

原平台与阶段浏览器步骤先通过。只在预算足够时用同一真实 Tenant User 经 Console iframe 点击。pending／running 入口和回跳均须实测同一状态，提前变化记 `state_window_lost`，该状态未覆盖且本轮失败，禁止续窗或补交。

| 编号 | 断言 |
| --- | --- |
| N1 最近受理 | 在 `/develop/tasks` 点准确任务行，路由、Monitor 与 Owner 均绑定本次受理 UUID、定义／类型／Tenant。模块级列表独立。 |
| N2 同次通用详情 | 同 UUID 真实 iframe，按 Owner 投影对账状态、创建／开始时间和 attempt。 |
| N3 结果页直达 | `/develop/executions/{同一UUID}` 的 `return_to` 为原 Monitor URL。输入和日志同次，非终态无旧结果，success 仅一行 42。 |
| N4 顶部标签与刷新 | 结果／日志／输入在内容上方，切换和刷新保持 UUID、tab、`return_to` 及选中项。截图／trace／video 保持关闭。 |
| N5 同次回跳 | 返回原 Monitor URL 的同 UUID，核 `module=develop`、`task_type=query`、准确 `source_task_id`、`page=1`／`page_size=20` 和页面筛选／分页。第 3 页沿 T3。 |
| N6 历史与读取边界 | 前进／后退保持同次详情与结果页，旧成功独立可读且事实不变，范围限本轮自有定义和执行。 |
| N7 零额外命令 | 页面只读导航，`trace-stages` 请求数保持。 |
| N8 分层清理 | 按[退出判定](#95-时间调用安全报告与清理)核终态、正式删除／404、注销及外层清理。Query 无可复用取消 HTTP，失败时在原截止内等自然终态。 |

三轮实跑均未到达导航。拒绝、迟到响应、跨 Tenant、父子独立授权、四主题和物理代际按各自证据认定。

### 9.5 时间、调用、安全报告与清理

沿第六节[整轮预算和清理](执行事务与阶段追踪验证.md#4-观察预算证据与清理)，导航独立计数，原缺样候选与尾采样窗口保持。

| 范围 | 上限与判定 |
| --- | --- |
| 时间 | 浏览器 240 秒／容器 300 秒；导航 120 秒，准入另留至少 10 秒注销／首败落盘。pending／running 各 15 秒、控制各 5 秒，均取最早截止。 |
| 调用 | 六定义、七提交。串行精确 GET 最多 45 次、间隔至少 2 秒；三状态对照读取合计至多 12 次，均计导航窗口。页面自然读取按实际计数。[状态判据](#94-每个状态的导航与断言) |
| 取证 | 0600 首败记录 fsync，只留固定阶段、状态、绑定、断言、调用计数和封闭错误。导航失败与自然缺样分列。 |

私有 `navigation-ownership.json` 限 4 KiB／0600，保存 Tenant／User／Engine、六定义／七提交的序号、意图摘要及已确认 ID／未知标记，浏览器和宿主共用 0–45 读取计数。提交前原子写并 fsync，回执后登记 ID。未知受理保留缺口，禁止补交。退出核七执行终态、原 User 用 `task.delete` 删六定义并读回 404、四身份旧会话拒绝及 Engine 清理。领域失败、外层零残留分列，安全汇总后销毁台账。

### 9.6 确认后的实施与验收顺序

宿主、业务与浏览器共用一套控制器和私有输入。`execution-trace-local.spec.js` 复用受控 T3 断言；SQL 须通过 preflight／Provider，台账与首败按[§9.5](#95-时间调用安全报告与清理)核验。

`OWN_INPUTS` 含页面、共享导航、Console iframe、夹具和依赖。复用 Trace runner、Console 与 Develop 前端标准入口，Execution 先做语法预检，限 10 分钟。三次单次授权已使用，新窗口须另确认固定源码、输入、身份、样本、预算及资源归属。

### 9.7 本轮实施与证据边界

**本机。** 导航与台账、Trace runner、凭据与安全诊断、SQL Provider 预检、Develop Go 和登记均通过。Console 首次清理 PID 失败，浏览器夹具曾启动超时。将结果夹具从数组修正为行对象后，保留“一行 42”断言，六项受控 T3 通过。Develop 全量 319／320，首败为 `graph-fit-view`。Execution 聚合的 Cleanup 模拟超时及输出时序失败仍保留。

**Linux。** 实施版 `e145319cd60f6b3cf6c7b90c45e5431d64ab9570` 的 [Develop 前端](https://github.com/pampa0629/addp/actions/runs/43606622821/job/132482540496) 通过 320 项浏览器检查及构建。补漏版 `fd0fcad58bf5491d7bd379db55b08724456f1d1a` 核对 65 项输入，[Execution runner](https://github.com/pampa0629/addp/actions/runs/43607149926/job/132484137532)、[Console](https://github.com/pampa0629/addp/actions/runs/43607149926/job/132484137363)、[共享前端](https://github.com/pampa0629/addp/actions/runs/43607149926/job/132484137352)和[前端登记](https://github.com/pampa0629/addp/actions/runs/43607149926/job/132484137384)通过。Console 285 项单元及 367 项浏览器覆盖冻结输入、标签、刷新与回跳。该版 Develop Job `132484137460` 按路径跳过，前端输入与实施版相同。

真实业务导航仍待验。三次本机实跑的止点和清理见[下节](#98912-本机隔离实跑与后续诊断)。[输入摘要及分项门禁](https://github.com/pampa0629/addp/blob/a552b2136ddd0781f113e6d4126770b717327d7c/docs/next/ADDP%E4%BB%BB%E5%8A%A1%E6%89%A7%E8%A1%8C%E7%AE%A1%E7%90%86%E7%BB%9F%E4%B8%80%E6%94%B6%E5%8F%A3%E4%B8%93%E9%A2%98.md#97-本轮实施与证据边界)

### 9.8～9.12 本机隔离实跑与后续诊断

三个获准窗口均用独立干净的固定检出，各运行一次 `make test-monitor-traces-local`。每轮 65 项输入与清单一致，16 步凭据准备完成，Make 退出 2、总报告为 `failed`。三轮均未启动浏览器，causal-link、三状态导航与同次回跳，以及新增六定义／七提交均未复验。

| 固定源码与 Run | 首败、进度与归因限制 |
| --- | --- |
| <a id="98-单次本机隔离实跑成功样本前置-http-5032026-11-15"></a>§9.8 · 2026-11-15 · `fd0fcad58bf5491d7bd379db55b08724456f1d1a` · `addp-trace-local-abbd8cb08e774e949d3c9e747d152fe6` | 二进制、11 个产品镜像、六个 Backend 源码身份、11 个 Nginx URI／query 用例、四个正式身份及 AuthContext、11 项业务权限、准备身份 MFA／旧令牌拒绝和合成 Engine 注册已验。首组 `bounded_query_success` 返回 503／`unknown`，未取得样本终态。原响应未归档，无法定位失败调用在 Develop 定义创建、编排创建／提交还是 Owner 状态读取，根因未知。 |
| <a id="910-携带诊断的单次实跑首个产品镜像-apt-失败2026-11-15"></a>§9.10 · 2026-11-15 · `f4f8d0fb1a123b06d98029f290386f948ab5794e` · `addp-trace-local-1215186d58704e9fbfa85d5d3c4c36ad` | 独占依赖就绪、原生编译及缓存回收完成。首个镜像以 `product_image_system_backend`／`command_failed_2` 停止。BuildKit 定位到 `system/backend/Dockerfile.prebuilt:3` 的 APT 步骤，记录 `index_download`、`signature/download`、`unsigned_repository`，RUN 退出 100。缺 HTTP 状态与确切端点，原始构建输出已随退出清理，深层根因未知。未部署产品、登录或执行样本，503 与新增请求诊断未复验。 |
| <a id="912-携带-apt-诊断的单次实跑编译阶段资源采样截止2026-11-16"></a>§9.12 · 2026-11-16 · `2b3489cbada164b62433a3f6722468e99a9a037a` · `addp-trace-local-cadddb1d55804d6fad103f0f0db3e46f` | 独占依赖就绪。首败 `product_compile/resource_sample_deadline_exceeded`，样本耗时 4.004501 秒，截止 4 秒。`measure_private_bindings` 开始前已耗 3.902259 秒，余 0.097741 秒，输出未完整读取。该位置耗尽预算，CLI、daemon、存储与调度各自耗时仍未知。编译未过，未进入 APT 及新增分类器、正式登录与业务样本。归因对账见 §9.13。 |

HTTP 503、APT 失败和采样超时三轮分别取得 313、111、40 个完整样本。前两轮资源守卫未触发，第三轮失败样本缺私有目录测量。硬限只代表配置额度。[原始峰值与测量范围](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/docs/plan/ADDP%E4%BB%BB%E5%8A%A1%E6%89%A7%E8%A1%8C%E7%AE%A1%E7%90%86%E7%BB%9F%E4%B8%80%E6%94%B6%E5%8F%A3%E4%B8%93%E9%A2%98.md#L532-L539)

**清理与证据边界。** 三轮均独立复核外层零残留，涵盖当轮容器、网络、卷、builder 及状态卷、产品镜像标签和运行目录。仅首轮记录 `formal_definitions_deleted=true` 与 `logout_old_session_denied=true`，实际删除数缺失。后两轮未进入业务，总报告缺输入表，65 项输入由独立清单核对。

#### 两项诊断修订及门禁

两次修订各通过本机 `make test-monitor-traces-local-runner` 与对应 Linux 门禁，共同通过导航 16 项、登记 28＋158 项及 Go 夹具。原请求、预算和首败保持。后继实跑均提前停止，503 与 APT 根因仍待真实复验。

- <a id="99-成功样本前置请求的安全诊断"></a>**§9.9 请求诊断，`f4f8d0fb1`。** `bounded_query_failure` 区分 success／failure 样本、七个固定操作与五类封闭错误，可附状态码和规范错误码。首败在清理前写入安全报告，排除 URL、正文、异常原文和凭据。首次无 Git 索引副本登记失败，隔离检出复验通过。专项 240 项，含五项新增。[Linux Job 132689047896](https://github.com/pampa0629/addp/actions/runs/43673678196/job/132689047896)
- <a id="911-同次-apt-前序错误的有界安全取证"></a>**§9.11 APT 前序取证，`2b3489cba`。** 唯一 `public_build` 分类器只读同次失败步骤，上限 16 条、七类封闭事件，仅记类型和明确 HTTP 状态。未知归 `unclassified`，超条数或字节整组标为 `over_budget` 并清空。顺序仅为观察次序，原退出码、首败与摘要保持。专项 245 项，其中 APT 30 项，含五项新增。[Linux Job 132777599087](https://github.com/pampa0629/addp/actions/runs/43702872685/job/132777599087)

### 9.13 采样链路只读对账与最小方案（开发、本机及相关Linux已通过）

**对账结论。** 采样、命令、归属、测量和清理函数的 AST 与 §9.12 固定源码 `2b3489cba` 一致。失败样本中，五次命令的观察等待合计 3.916536 秒，占 4.004501 秒的约 97.8%。仅两项清单有 `owned_list_commands` 回执，inspect 和测量只有本机时序。耗时只能定位到命令等待区间，CLI、daemon、存储和宿主调度各自耗时仍未知。按原串行耗时估计，清单最多重叠约 0.248 秒，实际收益和稳定性待验证。

**实施边界。** Trace 与 HTTP 的共享 Lifecycle 仅并行当轮容器和卷清单，各读一次，共用采样锁和单调 4 秒绝对截止，仍受原工作阶段截止约束。清单是同轮非原子观察。归属绑定、回收后再测量、失败取证和取消清理统一见[采样命令时序与清单读取](../spec/observability/追踪与日志关联.md#采样命令时序与清单读取)。取消单列耗时，成功截止仍为 4 秒。未确认子进程或守卫停止时保留私有目录，记录清理失败。

**确定性门禁。** 四项新增清单回归及 HTTP 继承用例覆盖两种模式、请求数与对象、独立计时、失败／取消和目录删除顺序。Trace／HTTP 生命周期直跑 253 项通过。`make test-monitor-traces-local-runner` 通过 Python 249 项、导航 16 项、登记 28＋158 项和 Go 夹具。`make test-monitor-http-local-runner` 通过 Python 54 项、Node 7 项、语法和身份夹具。

固定源码 `12d0302210fd77ae0e31e52bd81890ea8ecd9abb` 的 [Execution Job 133899719655](https://github.com/pampa0629/addp/actions/runs/44042355903/job/133899719655) 实际选中并通过，四项新增用例有逐项记录。[Platform Job 133899719601](https://github.com/pampa0629/addp/actions/runs/44042355903/job/133899719601) 的引用范围限已通过的 HTTP 生命周期门禁。新增继承用例在 54 项枚举内，日志只记录聚合结果。65 项输入及 HTTP 测试文件与发布稿一致。

**真实窗口待验。** 隔离运行仍须单独确认。先核完整采样及取消清理，再按实际到达阶段核 APT／HTTP 503、causal-link 和三状态导航。

### 9.14 工作流结构化执行日志

Runtime、GeoPython 和离线入口共用结构化日志契约。页面区分未读、加载、有记录、空和失败，身份切换清空旧值。有效租约终态可写入，硬终止缺回执按缺失。实时流、未产生日志 Runtime、Query／Notebook 仍未覆盖。固定 Go、PG、前端和 Python 门禁已有结果，但 Platform 聚合曾因无关来源漂移失败，不能计为完整业务验收。

### 9.15 执行日志真实验收补充方案与实现

`vector-topology-persistence` 仅对 `geometry-difference` 五次既有执行补日志只读验收。成功须有同 UUID 的九行混合几何日志，四类失败须各有固定阶段和唯一 ERROR，页面刷新保持 UUID 与回跳，清理分别核源、成果、扫描、血缘、会话和部署。runner、夹具和受控页面已验，真实 GeoPython 回执、本人读取、撤权和 Hosted 清理仍待确认。

[doc1]: ../spec/testing/CI与交付规范.md
[doc2]: ../spec/testing/Owner补充门禁.md#graphcleanup-执行管理最小验证矩阵
