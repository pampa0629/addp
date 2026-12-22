# Graph 与Cleanup门禁

[返回 Owner 补充门禁](Owner补充门禁.md#graphcleanup-执行管理最小验证矩阵) · [C2 事务竞争](#c2父关闭子领取与未领取拒绝子矩阵) · [C5 安全展示](#c5协调关闭安全展示子矩阵) · [Neo4j 身份](#neo4j-原生身份反例)

## Graph/Cleanup 执行管理最小验证矩阵

G 为 Graph 围栏，E 为构建 execution，P／C 为 Cleanup 父／子，T/B 为 Graph 领域行。契约见[Graph 构建](../tasks/模块任务契约.md#graph-构建任务)、[公共 lease](../tasks/执行记录与租约.md#bounded-execution-领取租约和恢复契约)与[Cleanup 持久协议](../Cleanup请求与授权.md#持久队列与完成回执)。固定源码与运行结果见[执行管理专题][doc1]。

| 范围 | 标准入口 |
| --- | --- |
| Graph／System 模块 | `make test-module MODULE=graph`、`make test-module MODULE=system` |
| Common／Graph PG | `make test-common-postgres`；定向 `make test-common-postgres COMMON_POSTGRES_TEST_ARGS="--test graph"` 仅覆盖 Graph 组 |
| System Cleanup PG | `make test-system-cleanup`，必需主项实际 PASS，缺项、skip、错名、仅子项 PASS 或 IAM PG 通过均不计 |
| 原生效果 T2 | `make test-common-falkordb`、`make test-common-neo4j` |
| 安全读取与页面 | `make test-monitor-postgres` 及相关模块门禁，共享输入按消费者扩散 |
| 故障场景 | `make test-graph-online-runner` 验编排。正式 Hosted 单独授权，区分[执行生命周期](T4-Online验收规范.md#graph-与-cleanup-执行生命周期专项)与[原生 Cleanup 效果](T4-Online验收规范.md#原生-cleanup-的独立有限验收)。 |

PG 竞争须用真实双连接锁屏障及 backend PID，SQLite、SQL 字符串和 sleep 不计。Graph PG 须命中 repository 的 `^TestIntegrationPostgresGraph` 及 service 的 `^TestIntegrationPostgresGraph(BuildInputRuntime|CleanupRuntime)$`，两个 service 主用例均实际 PASS。新增包或用例核对选择范围。生命周期及 System Cleanup PG 另验 prepare 失败与外层 claim 回滚。

| 编号／主责 | 必验断言与覆盖 |
| --- | --- |
| G1 Graph | User／TaskProvider 仅创建唯一 pending，提交后可重新发现，claim 前无运行体／外部调用。创建和监督器已覆盖，真实退出／重启 T4 待验。 |
| G2 Common＋Graph | 双 Backend 仅一方 claim，attempt／token／started_at／摘要原子写入；三表回滚后仍可首次 claim。已有 PG。 |
| G3 Graph | attempt0 取消不造耗时；claim 先提交须持久受理并等真实停止；success 先提交保留结果／摘要／控制记录。两序与 success 优先已有 PG，曾运行或缺证不套 pending 例外。 |
| G4 Graph＋System | 跨 Backend 重复取消绑定 execution／attempt，换代、跨 Tenant 或无权拒绝。旧取消不影响新执行，服务身份不能补授权。受控已覆盖，真实身份变化 T4 待验。 |
| G5 Common＋Graph | 等 G／业务锁后失租，heartbeat、材料、审核、计数、事件及终态均拒绝，私有写入不得先提交。材料／审核／进度／终态已有 PG，锁排列未齐。 |
| G6 Graph＋Provider | 外部写入后回执丢失、取消超时或失联时，执行失败且效果待核清。拒绝伪造、错 attempt 或不完整停止证据，阻断重放、人工重跑和 Cleanup。已有受控窗口，原生丢回包未验。 |
| G7 Graph | 旧实例只追加绑定停止证据。TTL、清 lease、进程退出或布尔确认仍阻断，核清后无自动续跑。已知效果核清及拒绝已有 T1／PG。可信绑定与正向 reopen 仍缺独立 Permission、原目标和服务端证据。 |
| G8 Graph | 拒绝材料字节、冻结映射和目标漂移，活动材料禁改删，快照无秘密，正常编辑仍用冻结映射。等长字节／登记漂移已有 PG，System／Copilot 为受控覆盖，物理代际、原生效果与 Ontology 不可变发布另验。 |
| G9 Graph | 构建终态仍可审核，批准／拒绝／修改唯一裁决；关闭拒新审核，未知在途效果阻清理，已提交审核和图数据保留。两序、回滚及九种竞争已有 PG，原生故障待验。 |
| C1 System＋Common | 请求、父与全部 expected 子 pending 原子创建；同父同 Owner 唯一，来源事件去重，同 ID 异内容拒绝，同参独立动作各自执行。已有原子／幂等覆盖，旧 Stream 无 Redis 旁路。 |
| C2 System＋Common＋Owner | 父关闭与子领取按同一 P→C 串行化。见 [C2 子矩阵](#c2父关闭子领取与未领取拒绝子矩阵)。 |
| C3 Graph＋Common | G 先提交关闭再取消，入队、审核、删除、重绑共用围栏，缺控制行仍走围栏，持 G 不反锁 E。入队及任务／材料／图配置删除已有 PG，跨类锁排列与重绑待补。 |
| C4 Graph＋Common | 重核无活动／未决及原 scan 摘要，PG 领域变更、metadata 回执和子终态同事务；未停止不得伪造取消或删任务，已提交事实保留。Engine 仅归档，Tenant 物理清理限 PG，业务图、MinIO 及公共历史保留。父正常／截止下的收尾回滚已有 PG，新图围栏与最终竞争待补。 |
| C5 Common＋读取 Owner | 回执写入／消费均核 schema、Tenant、module、父子、action、attempt、digest。拒绝未知字段／类型／版本及越界值，终态不可追加，隔离秘密／专业正文并保留观测 namespace。公共投影已有，Monitor 字段范围沿原白名单。见 [C5 子矩阵](#c5协调关闭安全展示子矩阵)。 |
| C6 System＋Graph | 父截止缺项冻结 timeout，合法迟到只保留子事实，失权结果拒绝，GET 零写。另次 execute 成功不证明引擎已删除。恢复、迟到与只读已有覆盖，跨服务迟到／失权 T4 待验。 |
| V1 Graph＋System | 固定 SHA，两引擎分别验跨 Backend 取消、崩溃／暂停、外部在途、核清及新请求、Cleanup 阻断，并保留首败和清理。两受控套件已登记，原生丢回包、正向恢复及完整故障 T4 仍缺证。有效审核浏览器证据另认定，不新增定时。 |

**用例入口**。 [Common 父子原语](../../../common/execution/cleanup.go) · [锁交错 PG](../../../common/execution/cleanup_postgres_test.go) · [生命周期 PG](../../../common/execution/lifecycle_postgres_test.go) · [Graph 执行 PG](../../../graph/backend/internal/repository/execution_contract_postgres_test.go) · [Graph Cleanup 四模式](../../../graph/backend/internal/service/cleanup_runtime_test.go) · [Graph service PG](../../../graph/backend/internal/service/cleanup_runtime_postgres_test.go) · [System Cleanup PG](../../../system/backend/internal/service/cleanup_durable_postgres_test.go) · [Monitor 快照 PG](../../../monitor/backend/internal/service/cleanup_observation_postgres_test.go) · [共享前端反例](../../../common-frontend/basic/tests/cleanupObservation.test.mjs)

### C2父关闭／子领取与未领取拒绝子矩阵

锁后时间、提交竞争和回滚沿统一 PG 入口。详见[父子协议](../Cleanup请求与授权.md#父关闭与子领取协议)及[固定版本 PG 结果](../../plan/ADDP任务执行管理统一收口专题.md#本轮-pg-增补验证)。

| 编号 | 必验判据 |
| --- | --- |
| C2a | 父先关则拒 claim。子 failed／attempt0，无开始、耗时、lease 或外部调用。 |
| C2b | 子先 claim 只提交一次，按自身 lease 收尾，父关闭不撤销子权属。 |
| C2c | 父 pending／临时失租且未到截止，子保持原样。恢复只换父 attempt，冻结 deadline／子集合不变。 |
| C2d | P／C／Owner 锁后跨截止或失租须拒绝，零部分提交。跳过忙父不算关闭。 |
| C2e | 候选变化、两父或同 Owner 多实例仍锁原 P/C，禁止替换候选或反锁 P。 |
| C2f | Tenant／module／type／source／摘要不符、缺父或 deadline 非法时，领取、拒绝更新与外部执行均为零。 |
| C2g | attempt>0 的恢复 pending、残留 lease／started_at／进度／回执或操作证据不足，不得走未领取拒绝。失联围栏失败待核清，不重放。 |
| C2h | 并发拒绝仅一次 failed，completed_at 和安全原因原子提交。失败回滚，重复保留原时间与观测；无清理回执、假零统计或 attempt1 事件。 |
| C2i | 离线恢复只拒本 Owner 未领取项。迟到保留父结论与快照，GET 零写，子详情独立裁决。 |
| C2j | Graph 首次 P→C→G→T/B；未领取只改 C，已领取沿 C→G→T/B 不回 P，最终清理不反锁 E。 |

已有 PG 覆盖，包括 C2b 的阻塞链／父 timeout／迟到回执、C2c 的时钟／旧父失权、C2d 的六种公共交错、C2e 的两父四领取者，以及 C2j 的父独立截止和子回滚。C2f 由 Common／System 覆盖。远端停止和外部核清（C2b／g）、Graph 领域锁（C2d）、跨 Owner 恢复 T4（C2i）、System 私有审计及外键／跨类锁（C2j）待补。

### C5协调关闭安全展示子矩阵

沿[安全展示契约](../addp-cleanup体系规范.md#协调关闭与模块未开始的安全展示)核同次授权、快照、DTO 及共享页面，T3 与正式身份／Gateway T4 分列。证据见[专题第六节][doc1]及[最近执行与回跳](../../plan/ADDP任务执行管理统一收口专题.md#91-目标与既有覆盖)。

| 编号 | 必验判据 | 覆盖与缺口 |
| --- | --- | --- |
| C5a | P/C 同快照可读，父终态已提交，子 pending／attempt0 且从未运行，才输出 `closed_unclaimed`。状态保持 pending，无耗时、回执、假零或写入。 | 一致快照已有。 |
| C5b | 已提交未领取拒绝，双可读为 `closed_rejected`，仅 C 可读为 `rejected_unstarted` 且无 basis／父状态。子仍 failed／attempt0。 | 已有 PG。 |
| C5c | 仅父可读时，隐藏子无节点、占位、计数或标签；冻结参与范围单列。 | 隐藏计数／页面组合 T3。 |
| C5d | Owner 失败／超时／非法范围整份 503，清旧详情，无部分或缓存结果。合法零 grant 正常过滤。 | 503 页面及实故障 T4。 |
| C5e | 到 deadline 但持 P 的 claim 未提交，须等父关闭或子拒绝提交证明。GET 无更新锁或写入。 | 未提交的 claim 交错。 |
| C5f | 跨 Tenant、错 P/C、旧 Redis 来源、缺证、曾运行、父临时失租均无标签。非法 schema／字段／类型／组合拒绝，无 metadata／错误正文／路径／凭据。 | 完整反例组合。 |
| C5g | 撤权、401／403／404／Owner 503、身份或 execution 切换清投影并停刷新，迟到不复活、父结论保持。 | 跨凭据 T4、C5l 组合。 |
| C5h | 两消费者共用说明码、双语词条及组件，保留状态统计，无 100%、0 秒、领取倒计时或重试删除。父旧 timeout 与当前子事实分列。 | 双消费者全状态／按钮／计数。 |
| C5i | 合法父凭据不适用 Owner 协议时仅省略概览，区别于可读空集合；协议内故障失败，Monitor 第一方限制保留。 | 跨凭据页面。 |
| C5j | HTTP 结束后建一致快照，未裁决新 Owner 则整份失败，无部分结果或写入，HTTP 期间无 PG 事务／更新锁。 | 新增 Owner 反例未定位。 |
| C5k | 区分可读空集合、凭据不适用、缺证和非法对象，禁隐藏计数、“无回收影响”或跨请求拼证。 | “无影响”页面 T3。 |
| C5l | pending→拒绝整体替换；父 404 清空且不补查子，独立 C 请求只给子说明。running／attempt>0 清旧标签、报完整性异常，迟到不恢复，父结论保持。 | 组合 T3。 |
| C5m | 未领取拒绝不动 Graph 的 G、构建、审核或操作证据。标签仅证明该子未启动，无停止、核清、空图或 reopen 证明，不触发写入、扩权或私表读取。 | 四模式含 PG 已有，真实服务／页面 T4 待验。 |

已有读取过滤、零 grant 与 503 的 PG 反例、跨提交快照、输入拒绝、凭据与解析回归。撤权失效及双语界面目前仅有部分受控覆盖。

### Neo4j 原生身份反例

独占 T2 用固定摘要 Community 5.26.24，保持回环端口、库名和连接身份。只读核 `db.info`、`dbms.info`、`databaseID` 及恢复数据。标识相同仍可能发生物理代际或数据回退，须阻断正向绑定／reopen。缺字段记缺证，认证失败判失败，限当轮身份。[九阶段与固定证据](../../plan/执行恢复证据与未决方案.md#841-固定neo4j原生身份反例t2)

每组 Bolt 静默 1 秒、Docker 停止 10 秒、就绪 240 秒、CI 20 分钟。重启、归档装载、整卷复制及成功销毁均核同容器退出 0 且无 OOM，137 或不可读即失败。九阶段不跳过，清理前留脱敏诊断，成败均核零残留。

[doc1]: ../../plan/ADDP任务执行管理统一收口专题.md#六剩余工作与共享环境
