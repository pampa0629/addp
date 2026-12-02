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

### 对账口径与已落地项

2026-11-14 自 `4741647a9` 对账固定证据，`31a653f76`／`839a4d6c0` 为 11-08 基线。G1—G9、C1—C6、V1、C2a—C2j、C5a—C5m 按[Owner 矩阵](../spec/testing/Owner补充门禁.md#graphcleanup-执行管理最小验证矩阵)分层。归档时五个官方 Job 的源码与终态已核，覆盖限原版本。

| 已落地项 | 证据与限制 |
| --- | --- |
| Common／Graph 执行、锁序与回执 | `839a4d6c0` [Common PG](https://github.com/pampa0629/addp/actions/runs/42446889335/job/128628596647)，七个新增子项、Graph 运行与结果原子提交通过。跨类锁和真实丢回包待验，正向 reopen 尚未实施。 |
| System 协调和只读结果 | `839a4d6c0` [System Cleanup PG](https://github.com/pampa0629/addp/actions/runs/42446889335/job/128628596160) 通过 8 项、零跳过，含恢复准入、关闭回滚与安全序列化。 |
| 安全展示与专业结果 | System／Monitor 与共享组件接线。 `66d0321de` [Monitor PG](https://github.com/pampa0629/addp/actions/runs/40880761833/job/123475011425) 含 `CleanupObservationSnapshot`，零跳过。消费者 T3／服务 T4 矩阵仍有缺口。 |
| System 永久登记 | 创建／恢复已定位，恢复沿原 ID，新登记取新 ID。迁移、跨 Owner 重绑与实际物理代际另验。 |
| Manager 原生清理及迟到写入 | [三项 Hosted](#843-manager-原生成功基线准备) 通过。迟到写入的 `9cd0b267d` [Linux runner](https://github.com/pampa0629/addp/actions/runs/42397885129/job/128479082973) 通过 408 项，[真实专项](#844-manager-迟到写入验收准备)待验。 |
| Transfer 原生清理 | [三轮 Hosted](#82-已取得的真实运行证据)；源撤权及全 Owner 物理清理未覆盖。 |
| Graph／Cleanup 受控故障 | 已登记提取、十 Owner 逻辑结果、故障、截止、撤权／分页／迟到响应 runner，尚无完整 Hosted 结果。 |
| Neo4j [独占原生 T2](#841-固定neo4j原生身份反例t2) | `9cc552de2` [Linux T2](https://github.com/pampa0629/addp/actions/runs/42216557525/job/127891879034) 九阶段通过、零跳过及零残留。高级恢复未实现。 |

### 本次新增关闭的记录缺口

| 已关闭项 | 固定源码、实际 Job 与关闭判据 |
| --- | --- |
| Common／Graph 原 scan 基线 | `c05f2292c` 的 [Common PG](https://github.com/pampa0629/addp/actions/runs/43351341944/job/131643546461) 与 Go workspace 通过，关闭原 scan 的固定源码 Linux 核验。新图创建提交窗口及其他锁排列仍待验。[PG 断言与 Go 作业](#固定版本门禁与未验范围) |
| 最近执行直达、Monitor／Develop 分工及同次回跳 | `9cb8b4e8c` 的三模块前端、Develop PG 与 Execution runner 分项通过。标签位置由 `307de5e6b` 的 [Develop 前端 Job](https://github.com/pampa0629/addp/actions/runs/43590178112/job/132433054640)补证，实际选中并通过 320 项浏览器测试及构建。关闭实现与受控 T1–T3 缺口，正式用户排队中／运行中的完整导航待验。[导航分层证据](../spec/testing/evidence/Monitor执行监控与留存历史证据.md#统计与同次执行导航) |
| 共享前端与前端 CI 登记 | `2d5e63d43` 的两个独立 Job 均实际选中，通过[共享前端 379 项](https://github.com/pampa0629/addp/actions/runs/43586730624/job/132422749269)及[登记 34 项／21 前端](https://github.com/pampa0629/addp/actions/runs/43586730624/job/132422749381)。关闭两项 Linux 证据缺口，原平台聚合仍为失败。 |
| Transfer CDC 审批精度与两条 Kafka 路径 | `b3d1b86c1` 的真实 PG／Go T1 通过，`d12e8279b` 的 [Hosted 19 项](https://github.com/pampa0629/addp/actions/runs/43253234380/job/131304474365)通过且外层零残留，关闭审批与两条 Kafka 路径的真实验收缺口。硬终止缺退出证明时仍拒删。[固定版本与分轮边界](../spec/testing/evidence/Monitor执行监控与留存历史证据.md#2026-11-13-basic-与-deep-串接及-cdc-hosted-闭环) |

**归档时的文档验证。** 9 个本地链接／锚点及 `git diff --check` 通过。三份文档的隔离副本执行 `make test-changed`，识别 0 个业务模块并进入 `make test-platform`。首轮因缺历史 Git 对象卡在来源校验，补齐只读历史后该前置通过。后继聚合因 `metrics-http-budget_test.py::test_native_timeout_reaps_owned_group_without_completing_the_stage` 缺临时 PID 文件失败（169 项中 1 个 error），**整项未通过**。未安装／未选择的 PostgreSQL 指标恢复无通过证据。范围外 Security 依赖、SQL pool 和指标夹具失败分别沿原门禁结果记录。

### 准确剩余清单与推进顺序

缺专用用例先列为覆盖缺口。Common／System P1a 已按[固定 PG 证据](#本轮-pg-增补验证)关闭。下表沿用原清单编号，编号相同的跨表事项须先满足评审条件。

#### 待补验收

| 事项 | 已有范围与关闭条件 |
| --- | --- |
| 1 真实三状态导航 | Runner、受控页面及相关 Linux 已有证据，隔离实跑尚未到达导航。另行确认窗口，沿原请求、候选、权限及 4 秒采样预算，实测最近执行到 Monitor、Develop 和同次回跳。[分层证据](#97-本轮实施与证据边界) · [实跑首败](#98912-本机隔离实跑与后续诊断) · [采样修订](#913-采样链路只读对账与最小方案开发本机及相关linux已通过) |
| 2 正式用户阶段追踪 | causal-link 首败的具体失败点与根因仍未明，后续未到达。另行确认复验窗口，保留原两组样本、四身份、11 项权限、预算及正式清理断言，按本轮首败取证。[阶段追踪验收](#正式用户阶段追踪真实链路验收方案凭据fixture已修复本机真实链路待复验) |
| 3 Graph PG | 补 C2j／C3 跨类与外键锁的真实双连接两序与回滚。C4 新建图从探测到插入的窗口及终态竞争，先完成下表的同目标关闭准入评审，再取真实 PG 证据。 |
| 4 Cleanup 消费者与读取 PG | [C5g／h／k／l](../spec/testing/Owner补充门禁.md#graphcleanup-执行管理最小验证矩阵) 补父撤权 404 且零补查子、closed pending 后合法拒绝／running 矛盾的整体替换、空／省略／非法／隐藏计数与双语展示。C5e 未提交 claim 跨截止、C5j HTTP 裁决后新增未裁决 Owner，须专用真实 PG。 |
| 5 Manager 迟到写入 | 本地与 Linux runner 各通过 408 项。单独确认[真实 Hosted](#844-manager-迟到写入验收准备)，沿原 11 项、权限和预算核准确目标、控制恢复及零残留。 |
| 6 Graph／Cleanup 真实故障 | 在已登记 profile 按固定源码补 Hosted，分别核平台上下文、审计、父子树及跨 Owner 离线恢复。G6 仍缺原生丢回包、两引擎外部效果和停止的实际证明。涉及新的 Provider 信任边界时先评审。 |
| 7 Quality 后继证据 | `1471f8fc8` [bounded-recovery Hosted](https://github.com/pampa0629/addp/actions/runs/40653912002) 已通过。Worker／启动及 Common 输入后来有变，按固定输入核后继 T0／T2 的恢复资格、租约和旧写拒绝。真实重跑单独确认。 |
| 几何差集执行日志 | 已有 runner、夹具与受控页面证据。另行确认 Hosted 后沿原五次执行验真实 GeoPython 回执、本人读取、刷新回跳、预算与撤权清理。[执行日志专项](#915-执行日志真实验收补充方案与实现) |

#### 待评审与暂缓事项

| 事项 | 决策或复核边界 |
| --- | --- |
| 3 Graph 写入与关闭的准入 | 先确认 C4 新建图与同目标关闭交错时的准入。目标重绑、`deleting` 显式重评估／确认和可能的跨模块提交权威单独讨论。 |
| 6 Provider 信任边界 | 若需引入新的原生效果、运行体停止或恢复证据来源，先确认其权威与验证范围。[正向恢复边界](#842-正向恢复的新边界待讨论) |
| 8 旧协议切换 | 标准入口尚未定位。先刷新只读清单、引用与未决事实，再确认绑定清单摘要的单一入口、窗口及操作范围。 |
| 已暂缓 | Graph 可信原生绑定、恢复证据 Provider 与正向 reopen，Transfer 硬终止生产核清，以及历史／closed Tenant 治理。实施另行授权，物理代际、效果及停止分别取证。[Graph](#842-正向恢复的新边界待讨论) · [Transfer](#845-transfer-cdc-审批精度与-kafka-旧会话后继-19-项已通过额外核清待讨论) |

**共享环境顺序。** 只读清单 → 确认入口／范围／窗口 → 用户停止旧受理和运行体 → 活动与 unknown 均清零后按清单清理 → 用户标准启动 → 核新协议及旧路径退出。历史“9 父＋63 子／11 个 Redis 键”仅作历史对照，测试库限标准两库。

### 本轮 PG 增补验证

Common 父子准入及 System 协调沿 [Owner 矩阵](../spec/testing/Owner补充门禁.md#graphcleanup-执行管理最小验证矩阵)，本地串行使用 Infra 实际映射的 `addp_test`，入口为 `make test-common-postgres COMMON_POSTGRES_TEST_ARGS="--test execution-lifecycle"`、`make test-system-cleanup` 和 T2 登记检查。

| 固定源码 | 独有断言与实际结果 |
| --- | --- |
| 2026-11-08 · `839a4d6c0178fbb02d7c2620ff06ec815b337a0c` | Common 核多领取者、父子提交顺序、并发／重复拒绝、prepare 失败、claim 与拒绝外层回滚及原生写失败。System 实测 ParentRecoveryAdmission、ClosureRollback 和 AdmissionRace 的 PG 阻塞。公共生命周期与专业结果原子提交，System 8 个主用例，两组零跳过。本地及 [Common PG](https://github.com/pampa0629/addp/actions/runs/42446889335/job/128628596647)、[System Cleanup PG](https://github.com/pampa0629/addp/actions/runs/42446889335/job/128628596160)、[System Go T1](https://github.com/pampa0629/addp/actions/runs/42446889319/job/128627595778) 通过。 |
| 2026-11-09 · `21555a8ad` | Common 核 P／C／Owner 锁跨截止或失租的六种交错、父活跃与关闭时的 11 种非法绑定、失租恢复及七种残留字段。截止后提交未启动拒绝，临时失租保留子记录。System 核父／子摘要漂移或缺预期子使只读快照及协调失败，业务事实与审计保留，父领取回滚。Common 36 个矩阵末级用例，System 9 个主用例含三项绑定反例，均零跳过。本地及 [Common PG](https://github.com/pampa0629/addp/actions/runs/42550397199/job/128944704717)、[System Cleanup PG](https://github.com/pampa0629/addp/actions/runs/42550397199/job/128944704053)、[System Go](https://github.com/pampa0629/addp/actions/runs/42550397212/job/128944443300) 通过。 |

Common 首轮只认直接阻塞者导致超时，改核真实阻塞链。System 首轮误比较 `observed_at`，改核持久事实。两批本地登记均通过 85＋9 项。第一批 [Platform](https://github.com/pampa0629/addp/actions/runs/42446889319/job/128627595947) 停在 SQL 连接池 Node 预检，`76ed462fa` 修正后由 `7c92e7c84` 的 [Platform](https://github.com/pampa0629/addp/actions/runs/42508155900/job/128815197630) 完整执行 85＋9 项。第二批 [Platform](https://github.com/pampa0629/addp/actions/runs/42550397212/job/128944443256) 停在 Transfer 来源漂移，登记只按本地结果认定。

<a id="graph-基础-pg-增补验证"></a>

**Graph 基础事务。** G2 首轮公共执行、任务摘要和控制记录虽已回滚，`ClaimBuild` 仍返回未提交对象。修复后错误分支不返回租约或任务，移除注入触发器，同一 pending 以 attempt=1 领取并保存开始时间。G3 用真实阻塞确认取消等待，成功先提交时取消返回原终态，进度、计数、摘要及取消控制均保持。

#### Graph 输入冻结与原 scan 基线

<a id="graph-g8-输入冻结验证"></a>

**G8。** 六项实库断言覆盖元数据／CatalogPath 冲突零入队、私有冻结漂移 attempt=0 拒绝、正常编辑仍沿原输入、材料同长换字节、Engine 登记漂移与活动材料拒绝。首轮无图写入分支漏核 Engine 并调用 Copilot，修复后统一在外部读取前复核。材料读取、登记、Copilot 为受控输入。

<a id="graph-scan-后候选漂移核查与已确认方案"></a>

**原 scan 反例。** `4fce73e77` 的 Graph 只核阶段间图 ID，复扫后新增任务仍错误归档。撤回探针后原 10 个主用例及已有子组通过，限基线。[严格影响比对](../spec/addp-cleanup体系规范.md#owner-原-scan-基线与严格影响比对)

<a id="commongraph-原-scan-基线修复实施验证"></a>

**修复。** 规范 `8a41cf52b` 先行。Graph 通过 `ReadCleanupScanReceipt` 只读自身准确模块摘要，System 负责总摘要、全 Owner 与确认。C→G 关闭前和归档事务末尾均比对，变化分别提交 `scope_changed` 或回滚归档及成功回执，已提交关闭、业务事实与历史保持。Runtime 验新增／减少／等量替换、缺 scan、空范围、关闭后新建及末尾 PG 注入。其他 Owner、新图提交围栏、跨类锁与外键仍待验，deleting 显式重评估待设计。

#### Graph 审核竞争

<a id="graph-审核与-cleanup-竞争-pg-增补验证"></a>

**审核与关闭六种交错。** G 排他关闭先提交则拒审核，关闭回滚时审核仍可受理。审核先以 G 共享锁登记，关闭可提交，在途／unknown 或缺审核回执阻清理。专业结果失败只回滚归档和回执。首轮 GORM 参数复用导致屏障失败，同事务新查询 Session 修复后通过。

<a id="graph-同项审核竞争-pg-增补验证"></a>

**同项九种组合。** 批准、拒绝、修改两两竞争，失败者经真实 Service 等锁后重判，零字段／时间戳写入和零外部访问。只保存胜方 command／actor；批准或修改各一条已知操作，拒绝为零。错绑定、终态重复及过期登记均拒绝，其他原事实保持。

#### Graph Cleanup 准入、竞争与终态回滚

真实 PG 用 `pg_blocking_pids` 固定交错，走生产仓储及三阶段 Runtime。只清本轮夹具，原生效果受控。Neo4j／FalkorDB、MinIO、System 私有截止审计、IAM 与跨进程另验。

| 用例 | 独有结论 |
| --- | --- |
| <a id="graph-入队与-cleanup-竞争-pg-增补验证"></a>入队／重跑 4 项 | 首轮旧可重复读快照导致两种入队错误通过。改 `FOR SHARE`，目标变化触发 `40001` 回滚，不重试。关闭先提交零入队；入队先提交只取消准确新执行，attempt=0、无开始／租约／操作，保冻结证据。 |
| <a id="graph-任务材料删除与-cleanup-竞争-pg-增补验证"></a>任务／材料删除 8 项 | 关闭先提交拒删，删除先提交只影响准确对象。删除语句失败恢复原行和时间，回执失败保已提交删除。严格原 scan 下范围缩小也拒旧确认。 |
| <a id="graph-图配置删除与-cleanup-竞争-pg-增补验证"></a>图配置删除 8 项 | 剩零图或同 Engine 仍有图均覆盖四种交错。关闭后依次核 CAS 与准入。图删除失败恢复图及子记录，末尾回执失败仅回滚本轮归档及回执。 |
| <a id="graph-cleanup-已领取子执行与父关闭-pg-增补验证"></a>已领取子与父关闭 4 项 | 子 claim 等 G，以 `55P03` 证明持 C，父按数据库墙钟独立 timeout。释放 G 后子按原 lease 收尾，P 与原 attempt 事实不变，结果失败回滚归档和回执。4 秒为夹具，场景 12 秒。 |
| <a id="graph-cleanup-最终子终态更新回滚-pg-增补验证"></a>子终态回滚 2 项 | 父 running／timeout，子 claim 和关闭已提交。最终 UPDATE 注入 `P0001`，归档、专业结果、公共回执一起回滚，原 attempt 独立 failed。首轮 GORM NULL 回读误留 `LeaseExpiresAt`，改空结构体核已提交快照。 |

#### 固定版本门禁与未验范围

Graph 本地使用 `make test-module MODULE=graph GO_ONLY=1` 及 `make test-common-postgres COMMON_POSTGRES_TEST_ARGS="--test graph"`，由既有 `BuildInputRuntime` 和 `CleanupRuntime` 必需 PASS 入口覆盖。基础批九个 Graph 主用例，G8 后十个，各批新增及已登记前序子组均通过、零跳过。G8 六项记本地结果。下表为实际运行的 Linux 证据。

| 固定源码及项 | 已通过的 Job |
| --- | --- |
| `cc0de098b` · 基础事务 | [Common PG 128958459086](https://github.com/pampa0629/addp/actions/runs/42554724259/job/128958459086)、[Execution runner 128957781489](https://github.com/pampa0629/addp/actions/runs/42554724132/job/128957781489)（414 项）。 |
| `1ff28df73c8985b104a2b2888f34153bdf9323c3` · 审核与关闭 6 项 | [Go 130997042017](https://github.com/pampa0629/addp/actions/runs/43162604533/job/130997042017)、[PG 131000500767](https://github.com/pampa0629/addp/actions/runs/43162604574/job/131000500767)。 |
| `b66672161a8204eed1bf5e01235733008bb21c7d` · 同项审核 9 项 | [Go 131060229760](https://github.com/pampa0629/addp/actions/runs/43182072933/job/131060229760)、[PG 131060542355](https://github.com/pampa0629/addp/actions/runs/43182072938/job/131060542355)。 |
| `01cdea4fc4d649bcaa70fb18d11f4ce0fbb6fbe9` · 入队 4 项 | [Go 131079841459](https://github.com/pampa0629/addp/actions/runs/43187972475/job/131079841459)、[PG 131080229635](https://github.com/pampa0629/addp/actions/runs/43187972310/job/131080229635)。 |
| `cab93eb9459f6a93ef1c35ed9351d45846ef21a4` · 任务／材料删除 8 项 | [Go 131116961476](https://github.com/pampa0629/addp/actions/runs/43198933395/job/131116961476)、[PG 131117339862](https://github.com/pampa0629/addp/actions/runs/43198933411/job/131117339862)。 |
| `54e93321ad424604c0132cf97da1bedc6c342cd0` · 图配置删除 8 项 | [Go 131126328636](https://github.com/pampa0629/addp/actions/runs/43201655069/job/131126328636)、[PG 131126972608](https://github.com/pampa0629/addp/actions/runs/43201654477/job/131126972608)。 |
| `a46d5adf297175268f730b5919984d98aee9e098` · 已领取子与父关闭 4 项 | [Go 131136411182](https://github.com/pampa0629/addp/actions/runs/43204588316/job/131136411182)、[PG 131152181228](https://github.com/pampa0629/addp/actions/runs/43204588232/job/131152181228)。 |
| `c0f1f785281cff5c58fd719e09a4fee586e9a8fa` · 子最终终态回滚 2 项 | [Go 131221609597](https://github.com/pampa0629/addp/actions/runs/43229751083/job/131221609597)、[PG 131259464039](https://github.com/pampa0629/addp/actions/runs/43229751019/job/131259464039)。 |
| `c05f2292cb361674d38d1898870431caee8f12a9` · 原 scan 基线修复 | [Go 131642870339](https://github.com/pampa0629/addp/actions/runs/43351341678/job/131642870339)、[完整 Common PG 131643546461](https://github.com/pampa0629/addp/actions/runs/43351341944/job/131643546461)。Common 基线 14 项，Graph 10 个主用例、原 6／9／4／8／8／4／2 项及新增 6／2 项均实际通过，零跳过。 |

G8、审核与关闭、入队批次的登记 85＋9 项通过。任务／材料删除至父关闭之间的批次沿相同登记输入，未重复执行登记。子终态回滚批次的登记首阶段 85 项中有 8 项因 HighGo SharedSQLPool 的既有新必需项与旧夹具不符而失败，后续未执行。原 scan 修复批次本地 Common／Graph Go、两组 PG 及登记 86＋9 项通过。以上证据限真实 PG 事务与受控外部效果，Graph 高级恢复、真实业务图／对象存储和 Hosted 另行验收。

### 租户任务执行到阶段追踪（已确认最小切片）

2026-11-13 确认首期从 Monitor 已授权执行详情显式打开“阶段追踪”，先接 Orchestrator orchestration 与 Develop bounded query。Manager 同步 preview 无 execution，沿原同步路径。Tenant User 读取须同时满足 `monitor.execution.read` 和当前 Owner 裁决，平台 Trace／运行日志权限独立。接口、撤权与迟到响应处理、两槽六字段匹配、安全 DTO 和单次 5 秒总预算统一见[租户执行阶段追踪](../spec/tasks/执行监控.md#租户执行阶段追踪)。首期只投影已授权的 enqueue／latest 精确阶段，其他 Owner 尚未接入，子执行须独立核权。

**实现边界。** Monitor 管租户 API、Owner 授权与详情失效；tracequery 负责精确匹配、安全投影和 TraceService 共享预算。沿现有 SDK、采集和标准门禁。

**分层断言。** T1 核当前授权、错绑／旧 attempt、两槽缺样及共享预算；PG T2 核权威记录、父子过滤和只读投影；Monitor／Console T3 核可恢复地址、按需加载、四主题／窄屏及失效时清旧响应。

**固定实现与本机结果（2026-11-13）。** 正式契约 `06dd954ee`、阶段安全投影 `041900c98`、单 Owner 授权与 PG `d5bb0011a`、按需详情与失效清空 `d6e97ea23` 已提交。Common／Monitor Go T1、Monitor PG T2（含 `TestIntegrationPostgresExecutionTraceOwnerRead`）、授权清单与 Swagger 覆盖通过。Monitor 前端 152 项单元、839 项受控浏览器与构建通过，新增 16 项核双语、四主题／窄屏、缺样与失败、零值、撤权及迟到响应。Go 与前端使用归属文件的隔离快照，真实 PG 走共享工作区标准入口。

| 固定版本与 Linux Job | 实际结果 |
| --- | --- |
| `d5bb0011a` 后端 | [Linux Go](https://github.com/pampa0629/addp/actions/runs/43362081153/job/131677702093) 与 [Monitor PG](https://github.com/pampa0629/addp/actions/runs/43362081159/job/131679194427) 通过，PG 日志确认新增真实用例实际执行并通过。 |
| `d5bb0011a` 平台聚合 | [平台一致性总作业](https://github.com/pampa0629/addp/actions/runs/43362081153/job/131677702161)止于既有 StarRocks Hosted runner 的 2 失败／1 错误，整项未通过。 |
| `d6e97ea23` 前端首轮 | [Monitor Linux 前端](https://github.com/pampa0629/addp/actions/runs/43364564823/job/131685812363)失败。152 项单元通过，842 项浏览器中 841 通过、1 失败，构建未执行。唯一失败为 `e2e/cdc-resources.spec.js:57` 切换 denied 后缺 `cdc-error`。原日志确认阶段追踪 16 项均执行且无失败。 |
| `665f16796` 前端后继 | CDC 领域修正测试与夹具，保留 `d6e97ea23` 的阶段组件、详情接线和 API 源码。[自然触发的 Monitor Linux 前端](https://github.com/pampa0629/addp/actions/runs/43387788680/job/131760256011)实际选中，152 项单元、842 项浏览器（含阶段追踪 16 项）及 Vite 构建通过，完整 Linux 前端门禁缺口关闭。 |

**待验。** 正式 Tenant User → Gateway → Owner → Tempo 仍缺完整证据，完整跨服务 Trace 另需执行归属证明。[真实链路验收方案](#tenant-stage-chain-acceptance)

<a id="tenant-stage-chain-acceptance"></a>

### 正式用户阶段追踪真实链路验收方案（凭据fixture已修复；本机真实链路待复验）

当前入口 `make test-monitor-traces-local` 已接入租户阶段和浏览器断言。2026-11-14 获准窗口已使用，失败和清理见下文，后续真实运行另行确认。[正式身份本机隔离闭环](../spec/observability/追踪与日志关联.md#正式身份的本机隔离闭环)

#### 1. 环境、身份与权限

固定已提交源码、仓库外私有副本和独占部署，`addp_online`／`trace_fixture` 限本轮容器；归属、端口、构建或运行身份错配即停。`formal_runner_t4=false, hosted=false, capacity=false`。[入口、四身份与执行链](../spec/observability/追踪与日志关联.md#入口四身份与执行链) · [凭据与产品准备](../spec/observability/追踪与日志关联.md#凭据与产品准备)

业务 User 走真实登录和准确 Tenant，核 `first_party_access_token`／`unrestricted`、User 与原 11 项权限。权限为 `orchestrator.workflow.create/read/delete/execute`、`develop.task.create/read/delete/execute`、`develop.data_read.execute`、`monitor.execution.read`、`system.execution_authorization.create`。准备 User 经 TOTP／AAL2／step-up 用原准备角色；平台诊断与平台安全负例使用独立会话。真实撤权、跨 Tenant、父可读子不可读另验。

#### 2. 固定样本与真实路径

两组各用一个禁用定时的编排与一个 Develop query 定义。手动各提交一次，合成 PostgreSQL 只读 `SELECT 1 AS fixture_value` 或 `SELECT 1 / 0 AS fixture_value`，共两个父、两个子。核实际终态、父子绑定和零额外 attempt，禁止补建、回填关联、注入或重跑。

经 Nginx → Gateway → Monitor，以 execution UUID 读阶段，同步裁决准确 Owner，再经 mTLS 代理读真实 Tempo。业务 User 打开父／子详情。同一 `request_id` 核 Gateway、Monitor、业务身份与唯一 Owner，树的读取另计；平台诊断独立核检查点和 Tempo，不依赖 HTTP 留样，也不证明完整瀑布。[租户执行阶段追踪](../spec/tasks/执行监控.md#租户执行阶段追踪) · [租户阶段与浏览器首败](../spec/observability/追踪与日志关联.md#租户阶段与浏览器首败)

#### 3. 两类核心断言与页面验收

| 编号 | 本轮通过条件 |
| --- | --- |
| A1 正式业务身份 | 同一真实业务会话分别通过两 Owner 当前读取裁决，阶段接口为 `200`、`Cache-Control: no-store`，平台 Trace／日志仍拒绝。 |
| A2 真实样本闭环 | 两组父子身份、绑定与 success／failed 终态均匹配正式 Owner，检查点为本轮真实产生。 |
| A3 可读阶段 | 失败父／子 latest 各为 `available`，按正确 Owner、实例及私有引用六字段匹配精确 Tempo 根 Span，再逐项比较 phase、attempt、outcome、起止和毫秒耗时。`terminal/failed/1` 须从本轮事实取证。 |
| A4 自然缺样 | 各 Owner 只查预定的两个 enqueue 候选（失败优先、成功其次）。真实检查点须有 `attempt=0`，末轮租户槽仍为 `not_found`，平台精确查询为 404／`trace_not_found`。缺样槽只给槽位与状态，保留同 execution 的可读 latest、执行详情及过程事件。未命中不推断采样丢弃或过期。 |
| A5 安全输出 | 核固定两槽、白名单和零值保留。无技术引用、关联拓扑、配置、SQL、凭据或日志正文，业务 User 仅用租户接口取证。 |
| A6 真实 Console | 详情初开无阶段请求，显式打开才查。失败父／子及已确认缺样候选各核一次展示；任务状态和总耗时保持，收起、关闭或切换时清空。边界为测试 240 秒／容器 300 秒，四主题、撤权与迟到竞态沿独立 T3。 |
| A7 清理 | 按 §4 分别报告正式删除、旧会话拒绝和外层零残留。 |

`not_recorded`、`outside_window`、错码／错绑、503／504／422／429 或超预算均不得计为自然缺样。新鲜样本无关联判前置失败。两候选均可读则该 Owner 的 A4 未覆盖，本轮不能判全通过。保留既有采样，禁止改历史、伪造缺样、补业务样本或自动续窗。

#### 4. 观察预算、证据与清理

两组终态后先等 125 秒，再共用 90 秒。最多六轮、间隔至少 15 秒，共至多 14 次 API 及四次浏览器按需打开。每次 5 秒包含 Owner 裁决，遇上游错误即停。[各候选读取顺序与预算](../spec/observability/追踪与日志关联.md#租户阶段与浏览器首败)

整轮 60 分钟，8 CPU／12 GiB、4 GiB 占用停止线、完整采样四秒、最长开始间隔五秒。准入失败、预算不足即停并清理。[共用资源与构建守卫](../spec/observability/HTTP接口质量.md#httptrace-共用资源与构建守卫)

业务 User 删准确编排／query 定义并读回 404，四身份登出后核旧会话拒绝。外层按归属清理并另报零残留，Engine 产品删除与历史清理未纳入。仓库外 0600 报告只留固定源码／输入、身份核验、断言、安全错误及时间和清理摘要。技术引用与响应限当轮私有核对。

#### 5. 确认后的实施顺序

入口已接 `monitor-traces-local-gate.py`、`monitor-traces-local-online.py` 和 Console，登记输入指纹及 Execution 路径。浏览器分别使用平台／租户自己的登录和私有输入。验收按 A1–A7 及上述预算执行，真实隔离窗口须另行确认。

##### 三次本机隔离实跑

2026-11-14 三轮各核固定源码与输入后，仅调用一次 `make test-monitor-traces-local`。首轮从 Git 复算 39 项，后两轮各与对应 CI 的 40 项输入逐字节一致。输入预检独立记录，提前停止时按实际收到的回执认定覆盖。

| 固定源码与 Run | 首败与实际覆盖 |
| --- | --- |
| `148f444fd87a1dcc4925648eb8fbeeb935b7384e` · `addp-trace-local-505a25574c6e4999b5f5ea22fc28f538` | `isolated_deployment_credentials / command_failed_1`，`trace-deployment-fixture.py` 退出 1、Make 退出 2。仅留输出摘要与 traceback 标记，缺异常类型和步骤。OpenSSL 默认配置仅为候选，首轮根因未知。 |
| `8be7ef2c20de434c86454b4e60b6fc7cfa39b4de` · `addp-trace-local-c5250c3e909f4b2e9e71359dc07f4666` | 专项输入同 `4b4c39757`，仍在 `isolated_deployment_credentials / command_failed_1` 停止，Make 退出 2。回执仅完成 `prepare`，首条自签 CA 调用报 `ca_server/openssl_command_failed`。缺 OpenSSL 子进程退出码与 stderr。 |
| `37ca500918eef11fc63ce28a0b92b6dacb28d17e` · `addp-trace-local-bee89889f95b41f790cf6273075206a3` | 私有配置和密钥标识的专项输入同 `edd6c31ca`。凭据与部署准备完成，产出 7 个 ARM64 二进制、10 个镜像，身份夹具退出 0。固定控制流显示已越过前置 API 并进入 Console，缺逐项 API 与采样回执。浏览器首败 `causal-link`，仅确认平台密码／MFA 和保留的失败终态可见，点击至页面断言之间的失败点未知。容器退出 1、`OOMKilled=false`，Make 退出码与总回执缺失。 |

**正式清理回执。** 前两轮停在凭据阶段，构建、依赖就绪、正式身份、业务、阶段与 Console 均未进入，`resource_samples=[]`，A1～A6 未执行，A7 只核外层。第三轮的定义 DELETE／404 与四会话注销均缺回执，正式清理未获证实。

**外层清理。** 三轮均独立核实零残留。前两轮报告记录 `zero_owned_resources=true`。第三轮等待中断后按原 Lifecycle 恢复清理，首次通配漏计十个镜像标签，按当轮精确仓库前缀补清后，容器、网络、卷、builder、镜像标签及私有目录均已清零。恢复记录与原首败分存，第三轮仍缺原报告。

##### 凭据修订与 causal-link 取证

- **凭据。** 16 步封闭回执上限 2048 字节，异常回执保留原命令首败。六项确定性回归覆盖故障、脱敏和归属，首次 macOS 路径别名未注入，改规范路径后通过。[凭据与产品准备](../spec/observability/追踪与日志关联.md#凭据与产品准备)
- **第二轮归因。** PATH 命中 OpenSSL 4.1.0，默认 `/opt/homebrew/etc/openssl@4/openssl.cnf` 缺失，原命令及窄环境未显式配置，结合 `ca_server` 首败定位为宿主默认配置依赖。第二轮 stderr 缺失，首轮根因仍未知。[req.c](https://github.com/openssl/openssl/blob/openssl-4.1.0/apps/req.c#L532) · [配置加载](https://github.com/openssl/openssl/blob/openssl-4.1.0/apps/lib/apps.c#L339)
- **修订。** 0600 私有配置显式绑定 `OPENSSL_CONF`，六次 req 另传 `-config`。仅补配置时九次生成完成，离线验证因同名 CA／叶缺 SKID／AKID 报 error 18，223／224。补 CA `authorityKeyIdentifier=keyid:always`、叶 `keyid,issuer`，两者用 `subjectKeyIdentifier=hash`，覆盖本机 4.1.0 和 Linux 3.0.13。保原 RSA 2048、一天期限、CN／SAN／EKU；22 条离线命令核 16 步、三信任链及错误 CA／用途／名称拒绝，退出清理。[req](https://docs.openssl.org/4.1/man1/openssl-req/#history) · [x509](https://docs.openssl.org/4.1/man1/openssl-x509/#history)
- **浏览器首败。** 两个原响应 Promise 原位观察，维持原请求及 240／300 秒预算。外部 0600 文件首败即 fsync，限 2048 字节。空文件仅表示无回执，提前硬终止仍可能缺证。18 个失败子步骤、原 200／404、脱敏与退出保全有定向断言。[浏览器首败契约](../spec/observability/追踪与日志关联.md#租户阶段与浏览器首败)

##### 固定版本门禁

| 固定版本 | 直接证据与缺口 |
| --- | --- |
| `0af7dd7cd` 入口 | [Execution runner](https://github.com/pampa0629/addp/actions/runs/43425265125/job/131885017413)与 [Console](https://github.com/pampa0629/addp/actions/runs/43425265125/job/131885017678)通过。首轮本机 Console 回收 devPorts 失败，后继完整入口通过，偶发根因未知。 |
| `4b4c39757` 凭据诊断 | [Trace T2](https://github.com/pampa0629/addp/actions/runs/43536539623/job/132270120130)完成 16 步凭据准备与真实 Pipeline，独占资源零残留；本地 Infra 未选择真实 PostgreSQL 指标恢复。 |
| `edd6c31ca` 私有配置 | [Linux Platform](https://github.com/pampa0629/addp/actions/runs/43546730624/job/132299691394)核 OpenSSL 3.0.13 的九次生成、三项拒绝和清理，[Trace T2](https://github.com/pampa0629/addp/actions/runs/43546730635/job/132304967523)完成独占链路。 |
| `25a62c07c` causal-link 首败落盘 | [Console](https://github.com/pampa0629/addp/actions/runs/43564942822/job/132356611715) 的专项 30 项及构建通过，[Execution](https://github.com/pampa0629/addp/actions/runs/43564942822/job/132356611551) 447 项通过。本机初轮夹具失败、超时保留。[Platform](https://github.com/pampa0629/addp/actions/runs/43564942822/job/132356611678)完成 Trace 227 项，随后指标来源夹具参数不符产生四项错误，聚合失败。 |

各版的完整源码、独立 Job 与受控浏览器计数见[分项原记录](https://github.com/pampa0629/addp/blob/a552b2136ddd0781f113e6d4126770b717327d7c/docs/next/ADDP任务执行管理统一收口专题.md#正式用户阶段追踪真实链路验收方案凭据fixture已修复本机真实链路待复验)。

正式 Tenant User → Gateway → Owner → Tempo → Console、causal-link 首败、正式 API 清理与资源守卫仍待单独确认的本机隔离复验。

## 七、确认范围与协作分工

已确认按正式契约 → Common → Graph → Cleanup 推进。主责负责契约、Owner 整合和专项证据，CI 负责人负责 Make／workflow／选择与登记，功能清单维护方依据实际分层结果核进度。各会话只提交归属改动。

新 Hosted、共享环境切换及权限、概念或模块边界变化须单独确认。其余按[剩余清单](#准确剩余清单与推进顺序)推进，专题关闭条件以正式契约和实际验收为准。

## 八、关键证据与未决方案

### 8.1 已完成的实现与确定性门禁

Manager 初始化、代理、两阶段读取各通过 31 项 PG 门禁。真实运行见 §8.2。

| 范围 | 固定源码与作业 | 结果 |
| --- | --- | --- |
| 恢复时间 | `cc293ab89547744a646ae7c9eae531eb7d83b594`；[Platform](https://github.com/pampa0629/addp/actions/runs/40645503241)、[Release/T2](https://github.com/pampa0629/addp/actions/runs/40645503267) | 7 项 CI 通过，恢复 pending 清空 started_at |
| 首期接线 | `138ef83ba657f5554576aed9594e17f88949336a`；[Owner／Common／System Cleanup T2](https://github.com/pampa0629/addp/actions/runs/40877071516) | 提交十 Owner、持久隔离、迟到写入阻断与专业结果。IAM／Monitor 当轮失败，后续分别修正 |
| IAM／Monitor 修正 | `af28a3fc750287d20ee9620ce2e0088b033b4db1` [完整 IAM PG](https://github.com/pampa0629/addp/actions/runs/40885300963/job/123487644831)；[Monitor PG](https://github.com/pampa0629/addp/actions/runs/40880761833/job/123475011425) | 通过权限目录、迁移及 Cleanup 只读快照核验。真实故障未覆盖 |
| Manager GLB | `0fc6299d8150ec5e5cf3ae4cd72657cd759ea969` [Manager PG](https://github.com/pampa0629/addp/actions/runs/40889932763/job/123503994261) | 新增审计／竞争／锁序 9 项通过，外部删除用受控回调 |
| Engine 删除用途分离 | `1abab579ce140636aafd6fca4a4aac832db1dd84` [IAM PG](https://github.com/pampa0629/addp/actions/runs/41217708095/job/124593738613)、[Cleanup PG](https://github.com/pampa0629/addp/actions/runs/41217708095/job/124593738618) | 六权限身份、两用途隔离、当前权限到期和真实评估受理实际通过 |
| Manager 初始化 | `9c64c571541bf086556d9b5f03c0778689c46633` [Manager PG](https://github.com/pampa0629/addp/actions/runs/41317682955/job/124881638812)；`1d15c0b44a9314783ab3efaeecd59009ade818b7` [夹具复验](https://github.com/pampa0629/addp/actions/runs/41319301973/job/124885911941) | 生产全量初始化 PostgreSQL 15.19／PostGIS 3.7.0／pgvector 0.8.0，零残留。Linux 夹具复验通过 |
| Manager 代理 | `9591622eaf1e391f5f2d755ce1028797ec7d1eed` [Runner](https://github.com/pampa0629/addp/actions/runs/41331263958/job/124921686220)、[Manager PG](https://github.com/pampa0629/addp/actions/runs/41331263940/job/124921864453) | 真实 SDK chunked 请求体修复前失败、修复后通过。runner 102＋168 通过 |
| Manager 两阶段读取／摘要 | `2f83f41b85167aa001b676ed4e9f53e56161141e` [Manager PG](https://github.com/pampa0629/addp/actions/runs/41396663330/job/125119851418)、[Runner](https://github.com/pampa0629/addp/actions/runs/41396663333/job/125119346932) | runner 114＋169 通过。System 输入未变，复用 `3f281d49c` 独立门禁 |
| Transfer 窄连接用途 | `8ceefc5b0300dfb2fbdff0244bb90e07bbec0cef`；[独立 Go／runner](https://github.com/pampa0629/addp/actions/runs/41427877937)、[PG](https://github.com/pampa0629/addp/actions/runs/41427877912) | System／Transfer Go、Execution115＋171、Common67／Transfer19／Manager31／Cleanup6／IAM177 顶层 PG 全过，无失败或跳过。聚合失败 |
| Kafka group 精确缺失 | `c63ce20610ba5c5aec8983a4610036131814c485` [Transfer Go](https://github.com/pampa0629/addp/actions/runs/41465288530/job/125344420897)、[runner](https://github.com/pampa0629/addp/actions/runs/41465288530/job/125344421494)、[Transfer PG](https://github.com/pampa0629/addp/actions/runs/41465288396/job/125344986466) | Go、runner 115＋173、PG 19 项通过。精确无矛盾的 Dead 缺失描述可判 absent，错身份拒绝 |

### 8.2 已取得的真实运行证据

| 场景 | 固定源码与实际 Job | 已验结果 |
| --- | --- | --- |
| Quality bounded recovery | `1471f8fc80208f7b6d4c1e841cf030fc5d0bfd80`；[Hosted 40653912002](https://github.com/pampa0629/addp/actions/runs/40653912002) | 崩溃补回、暂停后租约实际过期、attempt 2 写入新时间、拒绝旧 heartbeat。投影与清理通过 |
| Transfer DLQ unknown | `046b7e973ad2b77f5ad7debd958c45dc2f95bae0`；[Job124524382801](https://github.com/pampa0629/addp/actions/runs/41196761622/job/124524382801) | 2026-10-31 **7/7**：真实 DLQ 显式删除已发送，回包丢失后未重发。原生 topic 消失，任务与索引保留，新 producer 返回 409 |
| Transfer Engine 清理基线 | `01b8d23f5e3d565385247c2713709fb237acb3d2`；[Job125357128912](https://github.com/pampa0629/addp/actions/runs/41468942958/job/125357128912) | 2026-11-02 **7/7**：真实 invocation 停止、原生 Capture 消失。Engine 清理保留任务与 DLQ，专业结果与回执一致；显式 task DELETE 移除 DLQ |
| Transfer Capture unknown | `5878c3ae2d799d2899dd4c6b21276fb37de64501`；[Job125440763556](https://github.com/pampa0629/addp/actions/runs/41493050232/job/125440763556) | 2026-11-03 **8/8**：真实 Capture 停止、connector 消失。删除回包丢失后保留 unknown hold，Engine 仍为 deleting，新 producer 被拒绝 |

**Transfer 三轮共同结果。** 各轮独立核对十四服务同 SHA、干净检出、原普通身份与权限、逐项断言及控制恢复。业务行保留，退出清理后 Infra 零残留，成功报告无失败诊断。

**范围。** 各条结果限表中源码与场景。Transfer 三轮未覆盖 Graph 原生写图、positive reopen、Manager native late writer 和完整 Cleanup 矩阵。首轮失败见[历史失败与修正](#83-过程记录合并已修正问题与仍未知的历史原因)。

### 8.3 过程记录合并：已修正问题与仍未知的历史原因

身份、权限、ready、探针与失败安全诊断统一见[授权与安全读取](#42-已确认的授权与安全读取)和[T4 原生 Cleanup](../spec/testing/T4-Online验收规范.md#原生-cleanup-的独立有限验收)。Manager 代理、索引摘要及 Transfer 清理连接和 Kafka 缺失判定见[确定性门禁](#81-已完成的实现与确定性门禁)。

**Capture 0/8。** 首轮误用 PG seed 的 `enabled=true`，修正为 `prepare_task` 的 `enabled=false`／无调度，产品语义保持。`5878c3ae2` runner 115＋173 与 Hosted 8/8 分别通过。[首轮](https://github.com/pampa0629/addp/actions/runs/41482506517/job/125404236001) · [后继](#82-已取得的真实运行证据)

DLQ 前五轮未完成七项，第五轮未观察到 running。Engine 前十二轮 0/7，第八轮初始目标行不匹配。后继未复现，现场根因仍未知。[库存作业](https://github.com/pampa0629/addp/actions/runs/41326379080/job/124907076861) · [validation 作业](https://github.com/pampa0629/addp/actions/runs/41379980834/job/125068442244) · [Transfer group 作业](https://github.com/pampa0629/addp/actions/runs/41458076890/job/125319788652)

### 8.41 固定Neo4j原生身份反例T2

Neo4j Community **5.26.24**，独占 Compose 以 `make test-common-neo4j` 跑九阶段。保持镜像、回环地址、库名和连接身份，只动当轮卷。重启同卷身份稳定，同名新卷为空。加载旧数据库归档可复制 `db.info` 的 id／name／creationDate，实例 ID 仍可区分；整卷克隆含原生 system 存储时，连 `dbms.info` 实例 ID 和 `databaseID` 都相同，而归档后数据已回退。**这些 ID 无法证明原物理代际。**

固定连接可读及错密码拒绝已验；普通角色、其他版本／部署未覆盖。可信绑定、正向 reopen、写入与停止证明见[正向恢复边界](#842-正向恢复的新边界待讨论)。实现 `3527dccc508deeadab26214ab4ebfd10dca3d568`，登记 `eccf94b5016b29a0d6d14b4b9592be0a3234f6c7` 沿原 Make 纳入六项 T1。

| 环境 | 结果 |
| --- | --- |
| Darwin／arm64 | 首轮 `port=0` 重启换端口而拒绝，零残留。修正为基线前固定端口，六项 T1、原 Common／Graph 与九阶段通过、零跳过及零残留。FalkorDB T1 和 T2 登记 78＋9 项通过。 |
| Linux 11-03 | `42ae2bc5996b389fceea940f3ed3825457744bc7` 含实现提交，十文件及 Make 输入核同。push／attempt 1 实际通过六项 T1、原 Common／Graph 与九阶段，零跳过及零残留。[Job125579406480](https://github.com/pampa0629/addp/actions/runs/41529522013/job/125579406480) |
| Linux 启动失败 | `19e05289c` 缺 initial-password，exit 64，九阶段未运行。[Job125628721437](https://github.com/pampa0629/addp/actions/runs/41548048797/job/125628721437) |
| Linux 11-06 | `9cc552de2` 含前轮源码，夹具修正后九阶段通过、零跳过及零残留。[Job127891879034](https://github.com/pampa0629/addp/actions/runs/42216557525/job/127891879034) |

### 8.42 正向恢复的新边界（待讨论）

**已确认（2026-11-03）。** 近期沿用 System 的永久登记身份，高级恢复暂缓。恢复证据 Provider、可信原生绑定及正向 reopen 尚未实施，现有执行管理、未决效果与失败关闭规则保持。

同一引擎搬迁或恢复原登记对象沿原 `engine_id`，改接不同实际引擎由 Owner 在新登记上显式重绑，历史 execution 快照保持。ID 分配、墓碑与地址校验统一见 [Engine Instance 身份与生命周期](../concepts/addp引擎体系图.md#engine-instance-身份与生命周期)及 [System engines 表](../../system/docs/tables/engines表.md)。

Graph 仍校验准确 Tenant／Graph、`engine_id`、完整 `catalog_path` 及原 version／attempt／lease。地址或名称相同无法证明原物理代际，原地重建、旧副本恢复、写入结果与旧运行体停止须各自取证。效果未知继续隔离，登记 ID、超时、删记录或人工确认均不足以放行。[Graph 原生身份与恢复证据](../spec/tasks/模块任务契约.md#graph-原生身份与恢复证据) · [Neo4j T2 反例](#841-固定neo4j原生身份反例t2)

| 尚未获准实施的方向 | 待决条件 |
| --- | --- |
| 严格原物理代际 | 可信来源须独立于数据副本，可控制或观察存储替换与恢复，并在写入边界核验。登记 ID、配置 version 和已测 Neo4j ID 均不足以证明原代际。操作结果与旧调用终结另行取证。 |
| 受管逻辑世代 | 先界定受管图、写入与恢复范围。世代事实置于业务图备份之外，原生围栏、准确回执与业务效果原子提交，核清后显式开放。须处理控制面回退、外部旁路、内部元数据可见性、回执保留和 Cleanup。单加 UUID 或控制节点不足。 |

两案均保留旧公共终态，禁止自动重放。索引／约束、空间操作和 Copilot 的效果与停止事实分别核验。先确认概念、职责与正式契约，再实施并验收。当前范围维持原权限、业务图元数据、存储生命周期权威和生产接口边界。

### 8.43 Manager 原生成功基线准备

三类 case 分别在独占 Hosted 部署中通过：[原生成功](#原生成功manager-success) 9 项、[对象效果未知](#对象效果未知manager-object-unknown) 11 项、[索引效果未知](#索引效果未知manager-index-unknown) 11 项。沿用三名业务 User、独立源授权办理员和精确权限。各轮总预算 120 分钟、业务预算 900 秒，保护投影、扫描与 MinIO 就绪共用 180 秒。通过的三轮均确认控制恢复、显式清理及零残留。准入、物理核验和退出顺序见 [T4 原生 Cleanup 契约](../spec/testing/T4-Online验收规范.md#原生-cleanup-的独立有限验收)。

#### 原生成功（manager-success）

**通过。** `9f1f68d5` 第八轮核原生对象与索引首扫后存在、Engine 删除终态后消失，专业回执一致，源字节与清理审计保持。16 个镜像、Model3D smoke、14 服务准入和五件归档已核。[第八轮 Hosted](https://github.com/pampa0629/addp/actions/runs/42109764720/job/127533929017)

| 前轮 | 首败 |
| --- | --- |
| [首轮](https://github.com/pampa0629/addp/actions/runs/41586728539/job/125753855807)、[第三轮](https://github.com/pampa0629/addp/actions/runs/41736284282/job/126266219326) | 构建超时取消。 |
| [第二轮](https://github.com/pampa0629/addp/actions/runs/41639055422/job/125927590186) | ZIP 解码失败。 |
| [第四轮](https://github.com/pampa0629/addp/actions/runs/41791842460/job/126446790438) | GLB 已生成并下载，库存引用解析失败。 |
| [第五轮](https://github.com/pampa0629/addp/actions/runs/41833476102/job/126586309842) | 模型准备 403，缺具体请求与码，次轮未复现。 |
| [第六轮](https://github.com/pampa0629/addp/actions/runs/41999442501/job/127150683595) | 库存检查失败，探针未记录。 |
| [第七轮](https://github.com/pampa0629/addp/actions/runs/42039158037/job/127285084068) | 引用／对象探针通过，索引未出现，缺投递回执，根因未知。 |

- `a641b1b6e` 精确源 Grant、Meta 身份和二进制下载，Linux 198＋182 项通过。[来源](https://github.com/pampa0629/addp/actions/runs/41677128582/job/126241760694) · `277c8f6c5` 私有 `storage_ref` 四字段及 `object_ref`，核桶、Tenant 与名称字面值，本地／Linux 各 200＋189 项通过。[私有引用](https://github.com/pampa0629/addp/actions/runs/41815464385/job/126524957842)
- 本地与 Linux 均通过的三项修订为 `3eae16d39` 模型准备 201＋190（Linux 实际选中）、`8b03c91c` 库存首败 401、`241ac08e` 同一 User 等保护投影再首扫 403。[模型准备](https://github.com/pampa0629/addp/actions/runs/41852005816/job/126650489413) · [库存](https://github.com/pampa0629/addp/actions/runs/42014953009/job/127203046053) · [首扫时序](https://github.com/pampa0629/addp/actions/runs/42054235504/job/127338131663)
- `f5bd7b905` 保留 `--jobs 1` 实时日志和固定退出；vcpkg 仅构建 Release。Linux amd64 Converter／Runtime 与 smoke 通过，arm64 和冷构建时长未验。[Product build](https://github.com/pampa0629/addp/actions/runs/41758545081/job/126340402757)

#### 对象效果未知（manager-object-unknown）

首两轮共通 5/11，GLB、库存、受理及对象消失已验。各轮差异如下。

| 固定源码 | Hosted 结果 |
| --- | --- |
| `2515e673` | 拒绝步骤返回 500，准确请求未归档。[首轮](https://github.com/pampa0629/addp/actions/runs/42138271441/job/127631855385) |
| `e52be373` | 持久隔离、Engine 读取及重复删除 409 已越过，首败 `manager_new_generation_refusal` 500，后续隔离和源字节未验。[第二轮](https://github.com/pampa0629/addp/actions/runs/42188743649/job/127795258412) |
| `c105b4ba` | 11/11。对象变更后丢回包，hold 保留、Engine deleting，重复删除 409 且未重发，新生成被拒，源字节未变。快显精确 409／错误码由回归覆盖。[第三轮](https://github.com/pampa0629/addp/actions/runs/42240606344/job/127969596209) |

快显保留 System 409，在建任务前拒绝；`1f24cf9b` 本地与 Linux 通过，含 97 路由和 runner 403 项。Mosaic 的提前 Meta 读取曾把 404 包成 500，改为先 Engine 再 Meta，保留安全 409。Engine 读取、重复删除与新生成分阶段取证。[Go](https://github.com/pampa0629/addp/actions/runs/42153149805/job/127680944498) · [Platform](https://github.com/pampa0629/addp/actions/runs/42153149805/job/127680944701) · [Runner](https://github.com/pampa0629/addp/actions/runs/42153149805/job/127680944784)

#### 索引效果未知（manager-index-unknown）

| 固定源码 | Hosted 结果 |
| --- | --- |
| `f85842e7` | 5/11，GLB／库存、受理及对象消失已验。首败 `engine_tombstone_read` 缺现场值，无法区分代理、隔离或索引探针。[首轮](https://github.com/pampa0629/addp/actions/runs/42320210994/job/128242675201) |
| `69ecb66c` | 5/11，首败 `manager_unknown_index_hold`。代理精确绑定、一次转发、已有上游响应，目标一条、unknown 为零。Manager 止于 `manager_cleanup_index_effect`，Transfer 成功，Engine deleting，恢复后投递状态缺失。[诊断轮](https://github.com/pampa0629/addp/actions/runs/42364486834/job/128379566458) |
| `ba3406a40` | 11/11，对象及索引物理清除，一次转发后丢回包。hold 保留、Engine deleting，拒重复删除与新生成，源字节未变。五件归档及 14 服务同源码／实例已核，仅一次触发、attempt=1。[复验](https://github.com/pampa0629/addp/actions/runs/42375229408/job/128411336585) |

`baa0965d4` 核允许关联回执推进原投递，Cleanup 和 hold 仍未决。严格保留目标、execution／attempt、代次、prepared 操作、唯一删除投递及隔离出口的比对，仅去掉瞬时 unknown 数。原 11 项及权限预算保持。本地 T1／PG 与 runner 406 项、Linux PG 与 runner 406 项通过。Go workspace 中 Manager 15 个测试包通过、9 包无测试，聚合因 Ontology 的 Transfer 来源校验失败；Platform 止于 SQL pool Node 前置。[Runner](https://github.com/pampa0629/addp/actions/runs/42371923824/job/128401640079) · [Manager PG](https://github.com/pampa0629/addp/actions/runs/42371923680/job/128401773028) · [Go](https://github.com/pampa0629/addp/actions/runs/42371923824/job/128401640127) · [Platform](https://github.com/pampa0629/addp/actions/runs/42371923824/job/128401640129)

旧 Runtime 迟到写入见 [§8.44](#844-manager-迟到写入验收准备)，真实 Hosted 待验。Graph 高级恢复暂缓。

### 8.44 Manager 迟到写入验收准备

`manager-late-writer` 已登记。真实 Hosted 未运行，须单独确认。

#### Runner 验证结果

首轮复现父状态误判。修正后，以同一次公开 GET 核对请求、Engine、原用户、scan、Owner 集合及父子 execution。Manager 子项须为 attempt=1、已开始且 `failed`，唯一失败阶段为 `manager_cleanup_plan`，无清理回执。父项须在原 30 秒协调截止后为 `timeout`。错请求、其他 Owner 或授权失败均不计入，诊断沿同次 GET 的安全投影。

本地 `make test-execution-online-ci-runner` 与 `9cd0b267d` 的 [Linux Execution runner](https://github.com/pampa0629/addp/actions/runs/42397885129/job/128479082973) 各通过 408 项，含 12 类新增反例。Linux 命中既有 scripts 路径，登记校验通过。同提交[平台门禁](https://github.com/pampa0629/addp/actions/runs/42397885129/job/128479082998) 止于范围外 SQL pool Node 前置检查，整项未通过。

#### 真实 Hosted 待核验

暂扣本轮准确 pending GLB 的真实上传。旧 attempt=1 在租约实际失效后须失败，随后对同一 Engine 发起只读删除评估。释放同一上传后，独立核对原生对象实际出现、旧终态与 pending 审计保持、公开结果未发布、新生成返回 409、源字节不变。

#### 运行范围与预算

按 [T4 原生 Cleanup 规范](../spec/testing/T4-Online验收规范.md#原生-cleanup-的独立有限验收) 的晚写专项执行。沿用三名业务 User、独立源授权办理员和 11 项目标。仅暂停本轮 Model3D、终止并补回准确的 Manager 容器，保留原镜像与容器身份。Engine 禁止 DELETE，诊断限授权可见 Owner。Graph 高级恢复暂缓。

部署 120 分钟、业务 900 秒、上传 barrier 180 秒、旧租约收敛 90 秒，其他条件沿用规范。barrier 到期即失败退出，禁止续期与重发。退出恢复暂停实例、释放 barrier 并核对清理零残留。

### 8.45 Transfer CDC 审批精度与 Kafka 旧会话（后继 19 项已通过；额外核清待讨论）

**当前验收结论。** 固定 `d12e8279b3dacb87f9fc196aa3f2ddb79598e0dd` 于 2026-11-13 通过 19 项，覆盖 CDC 审批、basic／deep 串接及两条 Kafka 路径。外层清理零残留。[Run 43253234380／Job 131304474365](https://github.com/pampa0629/addp/actions/runs/43253234380/job/131304474365) · [后继证据](../spec/testing/evidence/Monitor执行监控与留存历史证据.md#2026-11-13-basic-与-deep-串接及-cdc-hosted-闭环)

| Kafka 路径 | 该轮实际结果 |
| --- | --- |
| 正常退出 | 独立自有任务取得 invocation 停止回执，正式删除成功，精确 DLQ 资源缺失，授权历史仍可读。 |
| 硬终止 | 新 Worker 恢复并产生唯一终态。旧 invocation 缺退出确认，正式删除返回 503，外部 DLQ 删除零登记、零派发。任务按场景保留至独占部署销毁，领域残留 1 符合预期。 |

**前轮首败与修正。** 11 月 10 日轮的 Kafka 持续写入、故障恢复及旧游标／浏览器核验通过，整套止于 CDC 补扫 claim。旧路径以 `.299069081` 写来源，PostgreSQL 存后读回 `.299069000`，领取精确校验冲突。审批改用同一事务的 `UPDATE … RETURNING` 取得实际应用时间并写入来源。该轮也曾以 pidfd 确认旧 Worker 退出，原 invocation 仍缺 `Run` 返回证明，业务删除在登记外部操作前拒绝，领域清理失败，外层零残留。[固定源码 Hosted 证据](../spec/testing/evidence/Monitor执行监控与留存历史证据.md#2026-11-10-固定源码复验)

| 固定修订 | 本机与 Linux 门禁 |
| --- | --- |
| `b3d1b86c1` | `make test-transfer-postgres` 本机与 Linux 各 21 个主用例、零跳过，覆盖精度、审批回滚、claim、完成及安全投影。Linux Transfer Go T1 实际通过。[Linux PostgreSQL](https://github.com/pampa0629/addp/actions/runs/42820637708/job/129855701128) · [Linux Go T1](https://github.com/pampa0629/addp/actions/runs/42820637751/job/129844991841) |
| `e613a7381` | Kafka 两路径的 98 项 Python、语法及 Go 身份夹具仅有当时本机专项结果。Linux Online 登记与 Execution runner 通过，Platform 在运行日志／指标生命周期测试停止，未执行完整 Online 聚合。Transfer Go／PG 按路径跳过，CDC 生产代码沿用 `b3d1b86c1` 的证据。[Execution online runner](https://github.com/pampa0629/addp/actions/runs/42829768747/job/129876456020) · [Platform 登记与后续失败](https://github.com/pampa0629/addp/actions/runs/42829768747/job/129876456038) |

**现行拒删与待讨论核清。** 删除前须核历史 invocation 的原 `Run` 停止证明。租约失效仅允许恢复执行。若未来支持硬终止后删除，须由可信部署控制面证明原主机／运行单元代次与准确进程已退出，由 Transfer 按 Tenant、task、execution、owner 和 fencing token 绑定并单独保存核清事实。同时核准确 DLQ 在途写入已排空或被原生围栏拒绝、无未知外部效果，才可从原授权入口显式重提删除，沿原 task 锁、外部操作登记、隔离和目标不存在核验。错代际、失联、过期、错范围或证据不可用均阻断。System 心跳及 Hosted pidfd 观察不足以承担该信任边界，生产证据来源、权限及核清操作另议。[Transfer 停止与 Cleanup 约束](../spec/addp-cleanup体系规范.md#十五已确认决策)

## 九、最近执行与同次回跳的真实验收补充（runner 与相关 Linux 已完成，单次实跑在导航前失败）

### 9.1 目标与既有覆盖

[Develop 专业详情导航](../spec/tasks/执行监控.md#develop-专业详情导航)规定最近受理、同 UUID 专业结果与回到原筛选／分页。Develop PG、`console/frontend/e2e/execution-result-navigation.spec.js` 与 `307de5e6b` 的 320 项 Linux 浏览器及构建已有分层证据。

原 `make test-monitor-traces-local` 在父子终态后按 UUID 直开 Monitor。任务行 → Develop 结果 → 同次回跳另需覆盖 pending／running／success，实际止点见 §9.8–9.12。

### 9.2 保持的身份、部署与证据边界

沿[四身份与原 11 项权限](#1-环境身份与权限)和[固定产品链路](#2-固定样本与真实路径)。业务 User 无配置、平台 Trace／日志或 `task.update` 权限，合成 Engine 由准备 User 操作。Develop 前端纳入构建、就绪和清理，限 0.025 CPU／32 MiB；含浏览器和采样共 7.825 CPU／10016 MiB。[固定源码与输入](#97-本轮实施与证据边界)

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

沿第六节[整轮预算和清理](#4-观察预算证据与清理)，导航独立计数，原缺样候选与尾采样窗口保持。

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

| 窗口 | 完整样本 | CPU／内存硬限峰值 | 已计量占用峰值 |
| --- | ---: | --- | ---: |
| HTTP 503 | 313 | 7.825 CPU／10016 MiB | 3,637,534,720 字节 |
| APT 失败 | 111 | 7.45 CPU／8576 MiB | 3,642,957,824 字节 |
| 采样超时 | 40 | 7.45 CPU／8576 MiB | 1,290,924,032 字节 |

峰值仅取完整样本，硬限是配置额度。前两轮未触发资源守卫，第三轮失败样本的私有目录未完成测量。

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

普通 Runtime、GeoPython 私有子进程和离线入口共用记录函数，沿同次最终回执与有效租约终态事务保存，硬终止缺回执按缺失。[Runtime 日志契约](../spec/workflow/HTTP协议.md#结构化执行日志)

Develop Owner 按当前 Tenant、成员与授权版本读终态快照，页面区分未读、加载、有记录、空和失败，身份切换清旧值。script traceback 独立。实时流、未产生日志的 Runtime、Query／Notebook 未覆盖。[执行监控规范](../spec/tasks/执行监控.md#develop-执行日志读取)

历史执行 `14a6cf42-2ee6-4fbb-a592-4a92f18a1be0` 的 PG 只读证据为 Engine 6、`geopython_workflow`、私有台账存在、`metadata.result.logs` 缺失。未回填或重跑。本人 HTTP 及真实空状态页面仍待验。

| 固定源码与范围 | 实际覆盖 |
| --- | --- |
| 首批 `7a1432c5a` | Linux Go、Common Python、Develop PG／前端和七类 Runtime 分项成功，GeoPython 21,730 项。 |
| 页面 `8ea0c05f8` | 未读取状态修正，327 项前端及构建通过，两语种日志逐项有记录。[前端](https://github.com/pampa0629/addp/actions/runs/44054624602/job/133940678777) |
| 私有路径 `39e4aecb490e62803e0287cf4266d01e770296ee` | 327 项前端及构建；PG 15 的 `TestWorkflowDisplayLanguageAgainstPostgres` 7 场景与 `TestWorkflowCommittedEffectsAgainstPostgres` 4 场景通过，含有效租约终态保存与无效租约排除。[前端](https://github.com/pampa0629/addp/actions/runs/44057762922/job/133951402851) · [PG 15](https://github.com/pampa0629/addp/actions/runs/44057762932/job/133952365019) |
| 同版 Python／Runtime | Common Python 641 通过、1 跳过、64 subtests。Spark／Math／Document（含原生）／PointCloud／Model3D／SuperMap 成功终态，Model3D 8 跳过。GeoPython 21,730 与 NetCDF 109 通过、零跳过；全量未逐名登记新断言，本机私有回执、HTTP、离线定向 29 项通过。[Python](https://github.com/pampa0629/addp/actions/runs/44057762922/job/133951402928) · [GeoPython](https://github.com/pampa0629/addp/actions/runs/44057762922/job/133951402918) |
| 同版聚合 | Ontology 校验两份 Transfer 文档来源漂移，Go 与 Platform 聚合失败。Common 协议及 Develop API／仓储／服务包通过，Platform 后续未验。[Go](https://github.com/pampa0629/addp/actions/runs/44057762922/job/133951403056) · [Platform](https://github.com/pampa0629/addp/actions/runs/44057762922/job/133951403072) |
| 差集验收 `e36dfcd1eb6196baabb29dec1d07e7f2179d68f7` | 本机分发、登记、280 项与 System 夹具、Console 289 单元／7 定向浏览器、GeoPython 私有回执 12 项通过。Linux 280 项按组汇总，Console 289 单元／382 浏览器及构建通过，五次受控导航和 503 停止逐项记录，另核截止、首败及报告拒绝。[Platform](https://github.com/pampa0629/addp/actions/runs/44227721682/job/134544899325) · [Console](https://github.com/pampa0629/addp/actions/runs/44227721682/job/134544899222) |

本机 Common／Develop Go T1、Swagger 64 路由、workflow 118 项及定向前端另核协议、安全读取和失败清空。首批红测、夹具错误及三次 MinIO 初始化 10 秒超时按原记录区分。真实业务验收见下节。

### 9.15 执行日志真实验收补充方案与实现

`vector-topology-persistence` 仅给 `geometry-difference` 原五次执行补只读日志。独占非默认 Tenant 的原普通 User／AuthContext 和精确 11 项权限，独立准备者按原 14 项批准。沿临时入口、五份 NFS 夹具和准确 A／B，零新增定义；仅成功一次保存九行混合几何 `outputs/difference.gpkg`，四次失败只读。[原权限、物理成果、扫描与血缘](../spec/testing/scenarios/矢量拓扑持久化.md#几何差集独立普通用户验收)

| 断言 | 核验 |
| --- | --- |
| L1 成功 | 本人经 Gateway 对账同 UUID、闭合字段和 UTC。真实私有回执 10 条，开始、`load_a`／`load_b`／`PRIVATE_DIFFERENCE_NODE`／`save_result` 各两条进度、唯一 INFO 成功。 |
| L2 失败 | A 缺标识列、A 无效、B 非面、CRS 不同，各同 UUID 读 7 条，开始、两次 load 各两条、差集一条、唯一 ERROR 终态。零 save、成功事件及发布。 |
| L3 页面 | 原 User 从五个 Monitor 终态进结果日志，核中文、级别、节点与百分比。刷新保 UUID、logs、`return_to`，回同次 Monitor。其他语言、身份切换和迟到响应沿 §9.14。 |
| L4／L5 边界 | 历史无日志、503／`execution_logs_unavailable`、失败清空与迟到响应沿 Owner／受控证据。真实差集无注入 503。 |
| L6 清理 | 保源及成果，失败零文件、扫描和血缘。分别记录 Grant／批准、NFS／Runtime、凭据／会话及部署清理；业务 DELETE 另验。 |

宿主 5 GET／25 秒，页面挂载和刷新共 10 GET／60 秒，单次 5 秒，计入原 180 秒用例／240 秒宿主／600 秒业务／180 分钟 Job。日志只在私有内存对账，检查点与报告剔除 `metadata.result.logs`，只留安全断言与计数。

已验范围限 §9.14 的 runner、夹具和受控页面。真实 GeoPython 回执、本人读取、刷新回跳、预算与撤权清理待单独确认 Hosted。`line-network-normalize` 缺同一准备链，本机 Trace 与最近执行另行取证。
