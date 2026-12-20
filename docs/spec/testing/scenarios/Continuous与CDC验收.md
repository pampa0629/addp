# ADDP Online 场景：Continuous 与 CDC 验收

[返回同步与引擎消费](同步与引擎消费.md) · [T4 准入与报告](../T4-Online验收规范.md)

## transfer-continuous-events

### Kafka 业务主题授权

单次选择 `native_case=kafka-topic-grants`，使用独占 Business Redpanda（Kafka 协议）和 PostgreSQL。独立准备人通过 Meta 深扫、System 签发和撤销。普通用户用同一会话访问 Manager 预览 API、Transfer 持续任务和有界回放。该场景不涉及 Infra Broker 矩阵或浏览器渲染。

1. 精确授予 `continuous_events` 读取权，核对消息值、分区与偏移、目标行、目标账本和平台断点。回放到独立新表，主任务仍运行且断点不变。
2. 撤权后写入第二条消息。原执行须以 `transfer_topic_read_denied` 失败，任务暂停，预览、启动、恢复及回放均拒绝，无新增执行，断点和目标行不变。
3. 只授一笔限时整引擎读取权，再建 `future.events` 并深扫。两个主题均可预览。原任务从原断点恢复，只消费第二条，并另表回放两条。等待自然到期，第三条到达后重复拒读与冻结核验，撤销请求须返回已过期。
4. 核对当前授权归零、任务删除、断点和死信索引清理，销毁独占部署。场景报告只记结果、身份、执行和授权标识，不记录消息正文。

### 部署、身份与事件闭环

手工 Hosted Linux x86_64 独占部署，Kafka 与 logical WAL PostgreSQL 源／目标归 Business，禁用 Infra Kafka。System IAM helper 建 User／Role／Session，普通 User 经 Gateway 控制、正式 Worker 执行，独立物理回读核 snapshot／upsert／delete。仅强退当轮 Worker PID，按标准入口恢复，禁故障参数、额外 Supervisor 及授权替身。

| 场景 | 核对要点 |
| --- | --- |
| 事件与授权 | Transfer／Monitor 核 started、累计提交、唯一终态与恢复链。撤前各读至少两页、留首游标。撤后旧 Token 401，原 Monitor-only User 重登仍拒旧游标，两端空／总数 0。同 Tenant 缺 Owner 权及跨 Tenant 同样空／0，Owner 不可用时失败关闭。 |
| 持续写入续页 | Kafka 每页 2 条，读首页后追加，等目标及 Owner 证提交才沿原游标续读，拼接须等于追加后两端全读。Console 核自动续页、手刷、顺序及数量，再使当轮 Worker 失联，核原执行故障与唯一终态。 |

归档只留身份、分页、计数、游标与拒读结果。Meta 1000／1201 截断、30 天清理、180 天概览、其他 Owner 与 Kafka HA 另验。[执行监控专项](../../tasks/执行监控.md#大量事件分页与截断真实入口验收)

### 持续 Worker 目标事务中的授权变化

`transfer-continuous-events` 的 `cdc-target-inflight` 使用与 `mysql-target` 相同的独占部署。PostgreSQL 与 MySQL 各有一个 CDC 任务，读取同一张源表。在当轮目标位点表更新后、提交前，测试触发器访问单独的锁定行。须从两个数据库各自观察到锁等待，才允许判断在途写入结果。

- 两库等待期间，先从平台库核对两项原执行均以原 fencing token 完成新心跳和续租，再禁用专用客户端。两个原执行的停止原因均须为 `cdc_worker_authorization_denied`。租约过期回收或授权期限耗尽不能证明收到了明确拒绝。
- 专用客户端禁用以 System 提交禁用为界。逐表批准自然到期以平台库到期时刻为界。须在仍持有测试锁时收到原执行停止回执，释放锁后用独立连接取得业务行和位点行的锁，核对行值、位点和触发器计数均未提交，平台位点保持。恢复资格后，新执行沿用原任务、捕获代次和绑定，从原位置准确补写一次。
- 管理员主动撤销逐表批准时，撤销事务与已获批的写入串行。验证已获批的当前批次可先完成，撤销生效后新增的事件不能落库，重新批准方可续传。发起撤销请求的时刻不能当作撤销生效时间。
- 该场景覆盖提交前的等待。数据库已收到 COMMIT 时，仍按实际提交结果和目标位点判定。客户端返回不能单独证明数据库已释放所有锁。

### MySQL 目标与持续 Worker 凭据轮换

同一 `mysql-target` 独占部署在快照完成、业务目标和平台位点追平 Kafka 后，正常关闭当轮持续 Worker。用当轮临时密钥取得专用身份并验证 Token，换用新随机密钥重建 System。原密钥换取令牌、原 Token 在自然到期前读取身份均须返回 401，新密钥须解析为原租户的同一机器主体。凭据只在本次部署内使用，报告不留凭据或连接信息。

Worker 离线期间在 PostgreSQL 更新、删除和新增各一行，核对 Kafka 原分区的三条连续事件，MySQL 行与两端位点保持。仅用新密钥重建持续 Worker，核对原任务自动接管、新执行与新租约、专用身份成功领取目标连接，原代次、复制槽、topic、消费组、应用身份和逐表批准保持。原位点准确前进三条，业务表身份与行一致。继续原有撤权、结构审批和到期验收前，须从当轮 Connect 读到本代次已完成快照的持久化源位点。显式恢复前复核原分区及 LSN 未丢失或回退。目标端已追平不能替代源位点。

同一独占场景另在 Worker 运行中通过 System 凭据管理逻辑禁用当轮专用客户端。保持 System 与持续 Worker 进程不变，核验原执行因身份拒绝停止、释放租约，禁用期间新增的源事件进入原分区而目标行和两端位点保持。恢复有效凭据后核对新执行重新领取目标连接、原代次续传及真实业务行。心跳阻塞和在途写入取消另由 Transfer 确定性测试覆盖。

同一部署只在持续 Worker 到 System 的链路注入断连。先记录一次成功续租的数据库心跳和截止时间，核对 10 秒心跳、最长 30 秒有效期。只断开身份核验请求，观察两个不同心跳均未取得响应。其间须有一条真实源更新在原执行、原租约内写入 MySQL，且心跳和租约截止均未前移。保留其余查询，防止其他接口失败让任务提前退出。

以数据库时钟到达原截止时间为界，再提交一条源更新，核对原执行已停止、原租约失效。停止回执允许清理耗时，不延长写入或续租资格。阻断该 Worker 到 System 的全部请求，观察重新领取时仍无法通过核验，Kafka 已收到更新而目标行、平台及目标位点保持。仅恢复通信，不重启进程、不改凭据、不手工启动任务。须有新执行以更高 fencing token 领取目标连接，沿原任务、代次、复制槽、topic、消费组和应用身份从原位点准确补写一条，核对业务行及两端位点。

### CDC 指标、历史与页面

快照绑定任务、generation、当前 execution 及原生事实。仅公开安全类型化字段与布尔断言，对象名、LSN、Jolokia、SQL 留在进程内。[字段与缺样契约](../../tasks/Transfer数据库CDC.md#捕获资源与生命周期)

| 场景 | 断言 |
| --- | --- |
| Pause／Resume | 先取新鲜槽、WAL、延迟及缓冲样本。暂停期间源增删改三条，committed、目标行集和槽活跃状态保持，latest／积压位置差增 3。Resume 更换 execution、沿用 generation，准确应用变更并取得两次新鲜零积压样本。按 execution 独立累计。 |
| 原生源 | 只读核自有槽、publication、Connector，以及 Business 的 logical／pgoutput／库、单表 publication、WAL 距离和安全余量。Host Gate 固定 Connect 完整 ID、项目和服务，仅对照本任务 streaming MBean Connected／MilliSecondsBehindSource 与 API。-1 为空，其余负值保留，真实变化须为数值。WAL 与目标积压独立判断，禁造磁盘压力或 lost，Stop 清当前观测。 |
| 当前指标页 | 同 User 打开 `/monitor/cdc-resources?view=tasks&task_id=<本轮任务>`，`cdc_initial`／`cdc_growth`／`cdc_resumed` 均对照 API 与原生事实。Pause 读当期 `buffer_observation`，恢复在当前 execution 核同一消息末端及零积压。页面失败即停后续并清理。 |
| 七天 API／图表 | `cdc-metric-history` 核同代次整分钟、白名单、采样时间、WAL 及延迟。`cdc_history` 逐点对照 API 与真实 ECharts／Canvas，核故障前 >256、故障后已完成分钟 null、恢复有效 0、`connectNulls=false` 及悬浮。创建前空档不代故障断点。仅留核验后局部截图，禁调试接口或模拟响应。 |

原生 T2 核事件计数推进及 LastEvent 拒绝，页面核快照完成、计数和年龄。历史留至隔离部署销毁，删任务后无定义读取权。

### 实故障告警与通知

限本轮 Hosted 且归属已证的 Tenant／task／generation／容器。User 仅增告警读／确认、Webhook 目标 CRUD 与投递读。[捕获失败](../../tasks/Transfer同步执行.md#cdc-捕获持续失败告警2026-11-14-已确认) · [不可恢复风险](../../tasks/Transfer同步执行.md#cdc-任务不可恢复风险告警2026-11-13-已确认) · [性能规则](../../tasks/Transfer同步执行.md#cdc-任务持续性能告警2026-11-14-已确认) · [Webhook](../../tasks/Transfer同步执行.md#租户告警通知与渠道投递)

| 场景 | 必须证明 |
| --- | --- |
| 捕获失败 | 正式暂停目标，再暂停当轮 Connector。新鲜失败满 60 秒开 warning。确认后 Connect 缺样冻结确认与 LastObservedAt、零恢复通知。解除暂停仍失败时正式恢复 Connector，新鲜 healthy 关闭原事件，核 opened／resolved 实收及审计。退出解故障，目标仍暂停。 |
| 两类恢复丢失 | 源增事件后按 generation trim 主题，使 committed 早于最早恢复点。另删本 Connector，核槽不活跃、publication 单表后删槽。两个 critical 各开一次。PG 缺样冻结确认及时间、零恢复，采样恢复后风险仍在。Stop 不可逆，关闭旧代次后用新任务／目标核真实源三字段完整 snapshot 和正常观测，遗失事件不自动找回。 |
| 性能触发 | 自有目标事务锁阻提交。Connect CFS quota3000／period100000（0.03CPU），≤60000 条、label 7000 字节、批次 1000，Connector max.batch.size=64／max.queue.size=128。分别用新鲜样本证有消息且停提交 180 秒、计数推进且延迟 >60 秒满 180 秒、offset 距离 >256 满 300 秒。按位点差判定，禁 Pause、假时钟或 JMX 代实停滞。 |
| 已开事件 | 确认后 Pause 32 秒，两消费规则暂停，事件与 LastObservedAt 保持、零关闭，捕获继续。Resume 新 execution。暂停 Connect 和代理，分别取新鲜 unavailable，三规则 unknown，原事件保持，有效期可异步。解故障、解锁及还原配置／CPU 后核消费积压 0、延迟 ≤30 秒满 60 秒、积压 <128 满 60 秒，关闭原事件。 |
| 触发前 Pause | 真实 pending 至少 30 秒且未达触发阈值，零 incident／生命周期／投递。Pause 后两消费规则 inactive，清 trigger_since／recovery_since，捕获保持。Resume 从请求后重计，须实证 180／300 秒临界前零事件及投递，满窗才打开。 |
| 暂停中重建 | 仅终止当轮 Monitor，pidfd 证退出。`scripts/dev/start.sh -monitor` 起新 PID，同二进制摘要、无验收 Token，保持暂停及 execution／generation。重建后 `reset_at` 更新、窗口与通知为空，Resume 重计完整窗口。停机不入窗，重建不得清有效窗口。两次 Resume 各一次，HTTP 60 秒、未知不重发。收敛上限 600 秒，缺样重置重计。 |

自有 Infra PG 用**同一只读 SQL 快照**按代次、规则及目的地核窗口和零计数，对照 User API 与签名端。场景／派发 1650／1700 秒。清源后取新鲜零积压，按主键最多读三行，核原两行三字段的值及 psql 空值语义，只返布尔。后继风险绑 Pause 后 `last_execution_id`。自动恢复须保持旧执行 failed，新 `recovered_from_execution_id` 指旧且同 task／generation。

六类事件在 open／unknown／resolved 核普通身份、代次、原 incident、时间及正式 API。仅在真实 Console 确认一次，未知不重发。通知页按实收 delivery UUID 分页定位。捕获／风险无性能 evaluation_state，以新鲜缺样及 LastObservedAt 冻结取证。风险阶段同时暂停独占源库与 Redpanda，取双来源缺样。

私网 Webhook 限本轮，接收端随机回环口。六类开／关共 12 条，逐一核 HMAC、事件、投递 UUID、202 和 delivered。正式删 Webhook 目标，核不存在再关接收端。

### 删除、扫描与清理

| 对象 | 不可省略的后置条件 |
| --- | --- |
| 硬退出 Kafka 任务 | 只读 PG 证旧 invocation 未确认退出和无删除登记。仅一次 Gateway DELETE，HTTP 60 秒覆盖 45 秒 stop。核 502／503、任务仍可读、会话及外部操作登记保持。分阶段记 transport_timeout／transport_unavailable／invalid_response／contract_failed 和已收状态。仅由外层销毁任务。 |
| 正常退出 Kafka 任务 | 新任务及独立目标，真实 Worker 写 DLQ，正式 Stop 证退出。DELETE 200、回读 404、精确 Infra DLQ 缺失，授权历史可读。会话、Kafka、围栏只读取证。 |
| bounded 定时子扫描 | 自动 deep 核精确字段及物理行。`metadata_scan.basic_execution_id`、deep 与生产 UUID 两两不同，两扫成功并继承人类来源和直接父，另一 User 均拒读。关扫描、只 basic 或仅收 deep 回执均失败。 |

专业 `initial_authorization` 只含状态与受控 code，通用 Monitor DTO 省略。除预期拒删任务外，终态后正式删／404。分记首败、领域清理失败、预期保留和外层清零。

收尾恢复规则、源记录、锁、Connector 配置、CPU 与暂停状态。quota=-1 后读回 `cpu.max`，禁用无更新的 `--cpus 0` 代恢复。核任务、槽、publication、Webhook、应用、Business、Infra 及凭据清理。凭据限私有 stdin。归档排除配置、业务原值、原始 checkpoint、内部租约、完整响应、Webhook 正文／整页目标地址和登录输出。确定性入口 `make test-transfer-continuous-online-runner`。

### 固定版本结果与未覆盖项

| 固定源码／证据 | 独立范围 |
| --- | --- |
| `a8b16b395`，[持续写入](../evidence/Monitor执行监控与留存历史证据.md#2026-11-10-固定源码复验) | 原游标续页、刷新、唯一终态及替代 Worker 恢复已验。同轮 CDC 审批 scan claim 与 Kafka 业务清理失败，外层零残留，前两轮停在准备。 |
| `668187692`，[可选积压](../evidence/Monitor告警与规则历史证据.md#可选积压告警与后继-cdc-完整-hosted-通过2026-11-15)／[完整风险与 scheduled](../evidence/Monitor告警与规则历史证据.md#cdc-性能后继风险重建与-scheduled-完整-hosted-通过2026-11-14) | 23 项，默认／可选性能、捕获、丢失风险、恢复重建和 scheduled。后继 UI 见对应轮次。 |
| `c63888fba`，[43668756347](../evidence/Monitor执行监控与留存历史证据.md#七天-cdc-任务历史的真实-hosted-断言通过2026-11-15) | 19 份历史，峰 41744→0、WAL、延迟及清理。图表由下一轮验证。 |
| `419548d39`，[43675672486](../evidence/Monitor执行监控与留存历史证据.md#cdc-历史图表同轮实故障-hosted-通过2026-11-15) | 25 项／8 浏览器，真实故障分钟 null 及恢复 0 图表。 |
| `ef3c407b4`，[43705792261](../evidence/Monitor告警与规则历史证据.md#cdc-pretrigger-pause-hosted-20261115) | 26 项，触发前 Pause／完整 180／300 秒；未重建 Monitor。 |
| `7e583307e`，[43895444567](../evidence/Monitor告警与规则历史证据.md#cdc-evaluator-rebuild-hosted-20261117) | 27 项，暂停清窗跨重建、临界前零事件／全窗口后打开，前两败另保留。 |
| `b8593c1e706e78e23668649eb9595021d32a3e3a`，[44007380675](../evidence/Monitor告警与规则历史证据.md#cdc-tenant-alert-ui-hosted-20261117) | 28 项／11 份浏览器证据，覆盖三性能告警 UI。前两轮失败见证据。 |
| `755d24f32`，[44033277901](../evidence/Monitor告警与规则历史证据.md#cdc-risk-alert-ui-hosted-20261117) | 后继 30 项／17 浏览器／12 签名及清理通过，含捕获／两丢失 UI、新鲜双来源缺样、个人任务／槽前后只读不变。 |

其他 Provider、七天自然留存、容量、T5 和治理试点待验。各轮 Job、首败及清理结果见上表，确定性 Runner、受控页面和真实 Hosted 分记。

### continuous 治理与位点恢复试点

第一阶段待实施，限业务 Kafka→PG。各提交窗口独立中断并接管，按分区核中断前已提交位点、目标全行与 ledger、Infra checkpoint 和接替者首读。[领取与交接契约](../../tasks/Transfer同步执行.md#continuous-领取与会话交接)

| 中断窗口 | 起点及通过条件 |
| --- | --- |
| 目标事务提交前 | 批首 `next_offset`；业务／ledger 回滚且 checkpoint 留批首，真实重读后均到批末。 |
| 目标已提交、Infra CAS 未成 | 同批首；目标／ledger 已到末、checkpoint 未动。重读由 ledger 吸收，零重复写，再 CAS。 |
| CAS 已成 | 批末后 `next_offset` 的下一条可区分消息。拒旧 token 迟到 CAS，旧批不覆盖新结果。 |

- **失联与停领。** A 在途且有空槽、B 有资格。分别断治理→System、System→Worker。到期 B pending，A 沿原 execution／lease 提交，重连须新确认才领 B。两次 `ClaimNext` 间撤资格，核首笔 DB 结果、次笔未发。
- **交接与退避。** 正常退出关 runner，`worker_shutdown` 不增失败数。强退无停止确认，旧 lease 到期才可接管。两合格 Worker 只得一新会话，核 recovered UUID、递增 token、desired_state 保持。失败／租约到期按退避、上限及 circuit。治理失联保持 pending recovery、失败数和 `recovery_not_before`，合格领取才 half_open，成功提交 position 重置失败并留审计。Pause／Stop／schema 阻塞保持。
- **第二阶段 PG CDC。** 交接时源仍可变更及捕获，新 execution 沿用快照后的 generation／slot／publication／Connector／topic。按 Transfer 已提交 `next_offset` 接管，核全行、ledger、checkpoint 连续。禁重快照、重代次、CDC Stop 或以 LSN、Connect offset、Kafka group offset 代目标位点。
- **证据分层。** 本地／Compose 用原入口、无企业凭据，核注册、停领及重注册。截止及双领取用可控时钟，三个提交窗及 CDC 交接须实数据面取证。
