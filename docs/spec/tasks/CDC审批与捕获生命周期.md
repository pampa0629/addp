# CDC 审批与捕获生命周期

[返回 Transfer数据库CDC](Transfer数据库CDC.md#schema-漂移审批与补扫)

## Schema 漂移、审批与补扫

- 审批准入：[阻塞与可恢复条件](#schema-漂移阻塞与可恢复条件)、[审批提交与实时源复核](#审批提交与实时源复核)。
- 事务与运行：[DDL 与 Infra 事务边界](#ddl-与-infra-事务边界)、[审批落库与显式恢复](#审批落库与显式恢复)、[补扫 claim 接管与失败](#审批补扫-claim-接管与失败)。
- 历史与验证：[request 幂等与历史](#审批-request-幂等与历史)、[不可恢复变化与未支持项](#不可恢复变化与未支持项)、[实际验收边界](#审批补扫验证与验收边界)。

### Schema 漂移阻塞与可恢复条件

- schema drift 默认严格阻塞。
- 字段缺失、主键变化、类型不兼容、geometry 空间事实变化或 envelope/source 结构变化必须在 execution metadata 保存 missing/unexpected/incompatible schema diff，并以 `schema_change_blocked` 结束 execution；任务原子进入 `status=blocked`，当前消息和 committed offset 均不得推进。
- PostgreSQL/MySQL 中唯一可在原 capture generation 内恢复的 schema change 是人工确认的 additive migration：当前阻塞消息只能包含新增字段，`missing_fields` 与 `incompatible_fields` 必须为空；新增字段必须仍存在于源表、允许 NULL、不是主键且不是 geometry。
- 服务端为该 task/generation/阻塞 execution 创建唯一 pending schema change request，并记录当前 Kafka partition/offset、schema diff 和 mapping revision。
- `GET /task-definitions/:id/schema-change` 是查询当前 request 与服务端复查建议的唯一入口；任务 JSON 不增加 `manual|additive` 策略开关。
- Oracle 第一期不开放 additive inspection/approval，任何 schema drift 均只能 Stop 后创建新任务和新目标表。

### 审批提交与实时源复核

- PostgreSQL/MySQL additive 审批必须通过唯一 `POST /task-definitions/:id/schema-change/approve`，显式覆盖 pending request 的全部新增源字段，并逐一提交新的 target 名、`target_type` 和 `nullable=true`。
- 服务端必须重新验证现有字段、主键和待新增字段的实时源事实，拒绝重名、覆盖既有 source/target、类型不匹配、非 nullable、geometry、缺失字段或不完整审批；普通 `PUT /task-definitions/:id` 继续禁止修改已有 capture generation 的 CDC config。

### DDL 与 Infra 事务边界

- PostgreSQL 加列审批复用目标 provider 的 schema evolution。MySQL 加列审批使用 Transfer API 专属数据库身份，在逐表写批准有效期内锁定具体业务表、复核登记物理身份并一次性执行 INSTANT 加列，复用 provider 的列定义与兼容性检查。数据库不能原地完成时审批失败，Worker 只能核验现有结构。
- Oracle target 虽实现同一 Provider 的 prepare/evolution 能力，但 Oracle source schema drift 第一期仍不开放 additive inspection/approval，不得因此新增审批分支。
- 外部 DDL 与 Infra 状态无法组成分布式事务，因此审批使用 Infra request/task 行锁串行执行；若目标 DDL 已提交但 Infra 事务回滚，重试必须先验证已存在目标列完全兼容，再完成同一 request，不能创建补偿列或第二条恢复路径。

### 审批落库与显式恢复

- 审批完成时在同一 Infra PostgreSQL 事务追加唯一 field mapping、递增 capture `schema_revision`、把 request 标记为 `applied`，并把 task 收敛为 `status=idle, desired_state=paused`。
- 服务端随后触发目标表 Meta deep scan；Meta scan 失败不得回滚已完成 DDL/mapping revision，但必须记录并返回可观测错误。
- 用户继续使用既有 Resume API 创建新 execution，从未推进的 committed offset 恢复；审批 API 不隐式启动 runtime。

### 审批补扫 claim 接管与失败

- Meta scan 触发固定使用 request 内的持久化 claim 状态机：`pending -> running(claim_token, lease_until, attempt+1) -> success|failed`。
- 只有 `pending` 或 claim 已过期的 `running` 可通过 CAS 取得新 UUID token；完成更新必须同时匹配 request、`running` 和 token，过期 claimant 的迟到结果不得覆盖新 claimant。
- 并发审批只能有一个 claimant 调用 Meta；进程在 claim 后崩溃时，由相同重复审批 POST 在 `TRANSFER_META_SCAN_CLAIM_TTL` 到期后接管，schema change GET 始终只读。
- 真实 Meta API 返回失败后状态固定为 `failed`，不得由重复审批自动循环重试；用户可在 Meta 使用既有手动扫描能力。
- claim TTL 是部署配置，不进入任务 JSON，并且必须大于 Meta client 的 HTTP 超时。

### 审批 request 幂等与历史

- request 只允许 `pending -> applied`，历史 request 是 generation 内 mapping revision 审计事实。
- 重复审批已 applied request 必须幂等返回同一结果；同一 generation 同时只能有一个 pending request。
- 下一次新增字段再次阻塞时创建下一 revision request。
- task physical cleanup 随 capture generation 级联删除这些私有 request；统一 execution 和 System audit 继续保存长期审计。

### 不可恢复变化与未支持项

- PostgreSQL/MySQL 的删除字段、类型变化、主键变化、非 nullable 新增、geometry 新增以及其他协议漂移，以及 Oracle 的任何 schema drift，均是当前 generation 的不可恢复终态，只能不可逆 Stop 后创建新任务和新目标表。
- 数据库 CDC 仍不支持 replay、DLQ、Schema Registry、Avro、Protobuf、truncate、历史补洞或全自动 DDL。

### 审批补扫验证与验收边界

- **接口与服务回归**。`make test-transfer-backend` 中的接口用例核对 CDC 阻塞时 Resume 和失败 execution 的 Retry 返回 `409 Conflict`。服务层用例覆盖同一阻塞状态下 Start、Resume 和 Retry 的拒绝。 [恢复资格与终态判定](#恢复资格与终态判定)
- **补扫契约与回归**。审批主体、精确目标、Common 来源快照与父执行互斥按来源契约核对。请求权限、显式 Resume、公共投影、Meta 读取隔离、过期 claim 与越界拒绝沿各自入口验证。 [结构审批补扫来源](生产来源与产物扫描.md#transfer-结构审批补扫来源) · [审批与恢复](../../../transfer/docs/数据库架构.md#审批与显式恢复) · [公共观测与验收](../../../transfer/docs/数据库架构.md#schema-change-公共观测与验收) · [Meta 专项验证入口](../../../meta/CLAUDE.md#专项验证入口)
- **真实链路与历史证据**。分别核对真实身份与源目标、审批 `applied`、Meta 提交 `success`、实际扫描完成、接管故障、显式 Resume 后新 execution 的目标提交及清理。单用户和双用户审批的结论按各轮实际回执认定，固定版本、失败、清理与未覆盖项分别保留。 [精确扫描与审批证据](../../../transfer/CLAUDE.md#continuous-精确扫描与审批归属)

## 捕获资源与生命周期

- 资源归属：[所有权与登记](#捕获资源所有权与登记)、[准备顺序](#捕获资源准备顺序)、[暂停与保留窗口](#暂停与保留窗口)。
- 观测职责：[线程与源连接健康](#捕获线程与源连接健康)、[源日志恢复窗口](#源日志恢复窗口)、[未提交事务压力](#源未提交事务压力)。
- 使用边界：[安全读取与验收](#捕获观测读取与验收边界)、[恢复与不可逆停止](#恢复与不可逆停止)、[停止确认与清理顺序](#停止确认与清理顺序)、[保留对象与清理验收](#保留对象与清理验收)。

### 捕获资源所有权与登记

- Kafka Connect 使用独立 distributed 集群。Transfer capture supervisor 是 connector 生命周期 owner；continuous worker 只消费 Infra Kafka，不在 Go 进程内嵌入 Debezium。
- connector、provider 专属资源、CDC data/schema-history topic 和 consumer group 由服务端按任务不可变的全局 `apply_identity` 与 generation 生成稳定内部名称，不接受用户自定义，也不进入 System Engine、Meta 资源树或公开任务 config。
   `transfer.capture_resources` 只保存 engine-neutral generation、connector/data topic/group、source identity 与 lifecycle 状态，并以 `source_type` 明确 provider。PostgreSQL slot/publication 只存在于一对一 `transfer.postgresql_capture_resources`；MySQL connector server id、schema-history topic name 和 ownership 只存在于一对一 `transfer.mysql_capture_resources`；Oracle schema-history topic name、Spatial 镜像表、行级触发器、DDL guard 名称及 ownership 只存在于一对一 `transfer.oracle_capture_resources`。provider 子事实必须与 generation 同事务创建并通过外键级联清理，不得在 generic 主表保留 provider 字段、兼容读取或伪资源占位。
- PostgreSQL publication 只包含任务源表；slot 和 publication 均由 ADDP 创建并拥有，不得复用或删除用户已有 replication slot/publication。
- PostgreSQL provider 初始 `slot_owned/publication_owned=false`，名称登记不等于已取得所有权。创建 Connector 前先只读检查同名槽及 publication；未取得本 generation 预留事实时，只要对象已存在就拒绝，包括同库／同表的陌生对象。两项检查均通过后，原子按 resource version 保存本 generation 的名称预留／所有权声明，再允许 Connector 创建；失败不取得声明，Stop 不删除未声明对象。已声明对象重入仍须核对槽的 database/plugin 及 publication 的精确单表范围；名称相同不能替代身份核验。未知外部结果沿已保存的声明处理，不为重试另造名称或采用陌生资源。
- 内部名字不依赖可复用的数据库数字 ID。PG/Kafka 名字使用完整 UUID 去除连字符及 base36 generation；Oracle Spatial 标识符在 30 字符限制内使用同一全局身份与 generation 的固定摘要。同一角色名字保持稳定，不同任务／generation 隔离。已有登记仍读取其唯一持久资源名，不增加旧命名的推导、查找或采用路径。
- MySQL 不创建或登记伪 slot/publication；每个 generation 使用唯一非零 connector server id。
- MySQL 和 Oracle generation 均拥有独立单分区 schema-history topic。
- Debezium 3.6 history record key 为空，因此该 topic 固定 `cleanup.policy=delete`、`retention.ms=-1`，由 Stop 显式删除，不能改成 compact 或依赖自动建 topic。
- Oracle 表级 `ALL COLUMN LOGGING` 是可被多个任务共享的 source readiness，不是 generation-owned 资源，Stop 不删除该配置。

Provider 子表字段、主键与级联关系见[Capture 资源登记][doc1]；Oracle generation-owned 对象的同名拒绝、身份核验和删除顺序见[停止确认与清理顺序](#停止确认与清理顺序)。

### 捕获资源准备顺序

首次 Start 通过租户引擎描述检查目标可用状态和能力，并用源连接实时核对源表。源端复核通过后，才取得与目标描述同版本的连接，检查目标表是否同名。同名、目标版本变化或目录检查失败时均在登记捕获代次前停止。

capture supervisor 先在同一事务登记 generation 与对应 provider 子事实，再显式创建数据 topic；MySQL/Oracle 还要创建并授权 schema-history topic，随后创建或更新 connector 并等待 connector/task 进入 `RUNNING`。

### 暂停与保留窗口

- `pause` 只停止目标应用 runtime，Debezium connector 继续捕获并把变化写入 Infra Kafka；正常 pause 的主要代价是 Kafka backlog、磁盘和 retention 窗口。connector、Kafka 或网络故障时，还必须按 provider 独立观测 PostgreSQL slot/WAL、MySQL binlog 保留或 Oracle redo/archive log 容量风险。
- pause 的无损恢复只在 connector 健康且 committed position 未被 Kafka retention 清除时成立，不是无限期保证。暂停期间必须继续观测 connector 状态、slot/WAL lag、topic 容量和 committed position 的 retention horizon。
- 暂停／恢复请求只执行控制动作和必要的只读 Connector／源端健康检查，不调用周期观测发布，也不通过控制请求写入健康／失败快照。后台 Capture 采样统一发布当前代次的周期观测，首次创建代次的准备与初始事实仍由 Start 完成。控制检查结束后重新读取当前 generation 及 cleaning／cleanup_failed／stopped 状态；期间仅观测版本推进不阻断控制，代次变化或已进入不可逆停止则拒绝。后台观测继续使用原 generation CAS，禁止跨终态写回，不新增自动重试、锁或版本字段。

### PostgreSQL 任务源端指标

Capture 后台按当前 generation 保存的 source identity、连接 fingerprint、PostgreSQL provider 槽／publication 及 ownership 关联读取，暂停期间继续采样。只读取任务实际源库的系统目录，不从 Infra／Business 部署选择推断来源，不扫描其他槽或业务行。公开 `capture.source_type` 与 `capture.postgresql_observation`，后者包含 status、sampled_at、expires_at、slot_active、wal_status、retained_wal_bytes、unacknowledged_wal_bytes、safe_wal_size_bytes、wal_keep_unlimited、risk_state。字节数使用精确十进制字符串，不公开槽名、LSN、数据库连接或原始错误。

查询同时核对槽的 logical／pgoutput／database 身份与本 generation 已声明的 publication 精确单表范围；槽缺失为 missing，归属／表范围不符为 identity_mismatch，读取失败为 unavailable，各自隐藏数值而不补零。retained WAL 为当前 WAL 到该槽 restart LSN 的距离；待确认 WAL 为当前 WAL 到 confirmed flush LSN 的距离，均为实例 WAL 地址距离，不是业务表变更字节、磁盘实际占用或事件延迟。safe_wal_size 为空不补零；max_slot_wal_keep_size=-1 时明确标记未设槽保留上限。

风险只按 PostgreSQL 15 原生 wal_status 表达 reserved／extended／unreserved／lost；缺失为 unknown。不新增统一容量阈值，不将 inactive 推断为日志丢失；unreserved 表示所需 WAL 不再保证保留，lost 表示槽已不可用。这与 Kafka 消息恢复窗口分开，不推断整条链路可恢复。事实口径见 [PostgreSQL replication slots](https://www.postgresql.org/docs/15/view-pg-replication-slots.html)。

`capture.delay_observation` 独立发布 PostgreSQL Debezium 当前 Connector 的 status、connected、delay_seconds、sampled_at、expires_at。Transfer 通过显式私有 Jolokia URL，精确读取当前持久 Connector（同其 topic.prefix）的 streaming MBean 四个白名单属性 Connected／MilliSecondsBehindSource／TotalNumberOfEventsSeen／MilliSecondsSinceLastEvent，不使用组件最大值，不读消息正文。-1 为尚无延迟样本，其他负值原样保留表示时钟偏差；此值为最近事件在源端发生到 Connector 处理的时间差，不是持续增长的空闲时长、复制确认时间或目标端到端延迟。event_count 使用精确十进制字符串，last_event_age_seconds 表示距最近处理事件时间；两者仅用于判别新事件、空闲和计数器重置，不读取 LastEvent 或消息正文。重复读取同一事件的高延迟不构成持续延迟。未发现 MBean 为 no_sample，失败为 unavailable；不回用旧数值，不自动重试。来源见 [Debezium PostgreSQL monitoring](https://debezium.io/documentation/reference/stable/connectors/postgresql.html#postgresql-monitoring)。

两份快照沿既有 generation CAS 持久化并通过原任务读取权限发布；在两次 Capture 采样间隔后过期。源 SQL 和 JMX 独立失败，单项缺样不隐藏另一项有效结果；终止／清理状态不再发布当前指标。MySQL／Oracle 返回空的 PostgreSQL 专属指标，不伪造同类能力。前后端、Swagger、Transfer Go／PostgreSQL T2、JMX 白名单及生命周期、Monitor CDC 浏览器门禁同次覆盖；真实部署与事件采样需应用配置后另核。

源端 SQL 观测的既有 SourceProbeTimeout 必须覆盖连接建立、PostgreSQL／TLS 握手和查询全过程。源端接受 TCP 但不响应时，也须在该预算内结束并发布当前 unavailable 快照，随后继续独立的 JMX 和缓冲采样；不能等待源端恢复后才写出已经过期的缺样，也不通过扩大有效期或验收等待来补偿连接阻塞。

### 任务消息缓冲持续观测

Transfer Capture 后台按现有 MonitorInterval 对当前可观测 generation 持续只读采样其单分区 data topic 的最早保留位置及末端位置，并读取本任务／source identity／partition 0 的同步主状态；不读取消息正文、不加入消费组、不提交 offset、不启动 execution。此观测独立于 Connector／源连接健康，即使捕获故障也继续核对已经缓冲的消息。暂停停止目标应用而不停止该观测。

最新快照保存在当前 capture resource 的 `buffer_observation`，沿正式任务详情／列表的 `capture.buffer_observation` 安全投影发布，权限沿用 `transfer.task.read`。只含 status、sampled_at、expires_at、earliest_offset、latest_offset、committed_offset、lag_offsets、recovery_state 和 initial_snapshot_completed，不输出 Topic、Group、Connector、连接或原始错误。数值使用十进制字符串，避免 JavaScript 精度丢失；lag_offsets 为 offset 距离，不等同业务行数或精确消息数。先读取 committed position，再读取消息末端，允许并发消费下保守高估本次积压，不宣称跨系统原子快照。initial_snapshot_completed 从同一次可信已提交位置的 initial_snapshot_completed 标记取得；该位置读取失败为 null。消息代理端点不可用时仍保留该次已核对的初始快照阶段，捕获活动和延迟不依赖消息缓冲查询成功。

`recovery_state=available` 表示提交位置位于保留范围；`lost` 表示恢复起点早于最早保留位置；没有已提交位置时，generation 自建空 topic 的初始起点为 0，最早位置为 0 时为 `not_started`，大于 0 时为 `lost`。采样失败或位置异常为 `unknown/status=unavailable`，以本次缺样替换旧值；不把未知解释为零或健康。当前终止／清理状态不发布运行观测；CAS 拒绝跨生命周期发布。快照在两次采样间隔后过期，Monitor 显示过期并隐藏数值。只判断恢复起点是否被保留，不估算剩余秒数，不推断目标已经完成或源日志仍可恢复。

任务持续观测只由 Transfer 拥有，Monitor 不读取私表或自行重算。已结束 execution 的诊断保持历史语义，页面独立展示“当前消息缓冲”与“最近执行进度”。新增字段由模块 schema 版本及现有 AutoMigrate 管理；旧 execution 诊断不迁移为任务快照，不保留双轨当前指标。验证沿 Transfer Go T1、标准 PostgreSQL T2、Monitor 前端 T1／CDC T3 和 Swagger 生成／覆盖门禁；真实暂停与恢复的事件联验单独认定。

### CDC 任务指标历史（2026-11-15 已确认）

Transfer 沿现有 Capture 后台采样，每个 UTC 分钟保存首次完成的一份安全历史，保留 7 天；不增加源端探针，不从控制请求采样，不回写已结束 execution，也不改变告警的当前观测及持续窗口。持久身份为 Tenant＋任务不可变 apply_identity＋generation＋分钟，任务数字 ID 仅用于当前定义的关联读取。只保存积压／位点、PostgreSQL WAL 字节及槽风险、捕获延迟与事件活动的白名单投影和各自 sampled_at／expires_at，以及当时的 desired_state；不保存内部 Connector、Topic、Group、槽名、连接或错误原文。各项采样独立，历史不宣称同一物理时刻的原子采样。

后台完成一轮后只读当前 generation 并写历史；终态／清理中的 generation 不新增历史，缺样或过期在趋势中明确呈现为空值，暂停任务继续记录捕获与积压。写历史失败只报告观测失败，不影响业务控制、当前事实或告警。后台每轮有界删除最多 1000 条已超过 7 天的历史，查询同时硬性过滤保留边界；无活跃任务时也清理。Stop／删除不复用旧样本，历史仅保留至到期；公开入口沿当前任务定义的原读取权限，定义不存在或不属当前 Tenant 返回 404，不因历史存在恢复已删除定义的读取资格。

唯一入口 `GET /task-definitions/{id}/cdc-metric-history?generation=<代次>&start=<RFC3339>&end=<RFC3339>`，沿 Tenant Context 和 `transfer.task.read`，不增加权限或机器读取。仅真实 continuous CDC 定义可读；generation 必须明确为正整数，窗口最长 7 天且不可查询未来，响应窗口归一到完整 UTC 分钟（当前未结束分钟不纳入）。返回 task_id、generation、start、end、step_seconds、queried_at 和 points。服务端自动选取整数分钟步长，最多 1000 点；每个区间选择最后一份真实历史，是区间末次采样而非均值／峰值。各指标独立按原样本有效期判定，以精确十进制字符串返回字节／offset 距离，延迟用秒；缺样或采样间隙输出 null，不前值填充或补零。长窗口的区间取样可能遗漏区间内尖峰，不能用于重新评估告警；告警仍消费原实时事实。不同 generation 不拼接。

Monitor 在任务链路复用共享 ChartRenderer 显示积压、捕获延迟及 WAL 保留趋势，窗口为近 1 小时／6 小时／24 小时／7 天；图形仅使用可安全表达的数值，精确整数超出 JavaScript 安全范围时显示断点并说明，不静默舍入。任务／Context／权限切换、隐藏和请求失败沿既有失效及取消机制清值。页面首次上线前没有历史，不追补旧 execution 或旧样本。

门禁沿 Transfer Go T1、标准 PostgreSQL T2、Swagger 生成及覆盖、Monitor 前端 T1／受控浏览器与构建；新增真实链路验收继续扩展原 transfer-continuous-events，不把受控页面、数据库测试或现有告警 Hosted 通过当作历史趋势的真实验收。

### 捕获线程与源连接健康

- capture generation 的 `running` 必须同时满足 Kafka Connect connector/task 为 `RUNNING`，以及使用该 connector 实际源数据库凭据执行的最小只读探针成功。
- `connector_status` 只表达 Kafka Connect 线程状态，`source_status` 只表达 CDC 数据源连通性，二者不得互相替代；任一失败或无法完成观测时 generation 必须为 `failed`。
- Oracle 必须探测独立 `cdc_user` 连接，不得用 schema-owner 业务连接或 System Engine 的普通连接状态代替 LogMiner 捕获连接。
- 探针使用当前 System Engine 连接配置前必须重新核对 generation 冻结的 source engine、provider、database 和 connection fingerprint；连接身份变化时明确失败，不得改用新端点继续旧 generation。

### 源日志恢复窗口

- `source_recovery` 是与上述连通状态、Infra Kafka retention 分离的 provider-neutral 恢复窗口观测，固定使用 `health=healthy|critical|unknown`。
- Oracle 由 Kafka Connect connector offset 中当前 `scn` 作为 capture position，并与 CDC 账号可见的当前 database incarnation 下 redo/archive 最早 `FIRST_CHANGE#` 比较：capture SCN 小于最早可用 SCN 时为 `critical`，仍在窗口内时为 `healthy`；offset、动态视图或时间事实不足时为 `unknown`，不得把 unknown 当作 source offline。
- Oracle 同时记录最早可用日志时间形成的事实窗口秒数和可选 FRA 使用率；未启用 FRA 时容量字段必须为空，不得伪造为 0%，也不得按 SCN 差值估算剩余时间。

### 源未提交事务压力

- `source_transactions` 是与 `source_recovery` 分离的 provider-neutral 未提交事务压力观测。
- Oracle 通过同一 CDC 账号查询 `V$TRANSACTION`，公开活跃事务数、最老事务起始 SCN、最老事务持续秒数和合计 Undo blocks/records；无活跃事务时计数与 Undo 用量为 0，最老事务字段为空。
- 平台不硬编码“长事务”时长或 Undo 阈值，也不据此改变 capture 状态；查询失败只使该观测不可用，不能覆盖已成功的 `source_recovery` 或把 source 判为 offline。

### 捕获观测读取与验收边界

`source_recovery` 与 `source_transactions` 两类观测均由 Transfer capture owner 持久化并通过任务摘要公开，Monitor 只能消费 owner 事实，不得直连 Oracle 或 Kafka Connect。

公共 execution 的安全字段与实时信号规则统一见[continuous 契约][doc2]；持久事实、字段显示与 Kafka 位置观测见[Transfer 诊断专题](../../../transfer/docs/transfer-任务语义与同步模式.md#65-诊断与恢复窗口)和[数据库架构][doc1]。连接健康、日志窗口与事务压力不能互相代替，也不能仅凭页面数值认定实际恢复、停止或完整运行链路通过；固定版本、失败与未覆盖项从[验证范围][doc3]定位，Oracle 的标准入口缺口另见[专项入口说明][doc4]。

### 恢复与不可逆停止

#### 恢复资格与终态判定

- `resume` 只允许从 paused 或可恢复失败状态创建新 execution，继续使用同一 capture generation、connector offset、topic 和 Transfer committed position。
- 持续 Worker 首次打开、显式恢复和自动接管时，在目标建表和快照补扫前核验本代次数据分区的实时保留范围。无提交记录时要求从 0 读取，有提交记录时要求从 Transfer 的 `next_offset` 读取。范围不可读、起点早于最早保留位置或超出末尾时，本次执行失败。分区分配与运行中拉取沿用同一规则，越界立即停止本次消费，禁止自动按时间、最早或最新位置跳转。保留原代次、目标账本及平台位点。监控快照只用于提示风险。
- 已领取的 Worker 遇到捕获失败或目标连接核验失败，未能打开读流时，仍核对本代次的恢复位置。仅对已创建 Topic 和 Connector、状态为运行中或失败的当前代次，在校验领取、任务与源身份后，使用消费侧连接只读查询分区 0 的实时范围，不加入消费组、不读取消息正文、不写目标。无法确认缺口时保留原启动错误。源端 WAL 状态和监控快照均不能代替这次核验。
- Worker 打开时读取实时保留范围，运行中收到越界错误时重新读取。只有当前分区所需位置严格早于最早保留位置时，才确认恢复位点丢失。短暂不可用、范围异常、位点超前或单独的越界错误均停止本次消费，沿用退避复核。普通业务 Kafka 不使用此阻断规则。
- 有效领取者在执行收尾事务中核对任务、当前代次和平台位点，将执行记为失败，释放租约，任务置为 `blocked`，持久保存 `cdc_buffer_loss`（代次、分区、所需位点、最早保留位点）。执行原因 `buffer_position_lost`，不排队自动恢复。Start、Resume、Pause 和失败执行 Retry 返回 409，错误码 `transfer_cdc_buffer_position_lost`。重新授权和结构审批均不能解除。永久停止请求保留阻断至捕获清理成功，清理失败时仍可重试停止。源端沿用既有捕获策略，不自动清理。管理员核对现场后显式永久 Stop，再以新任务、新目标表和逐表批准重建初始快照。
- PostgreSQL CDC 已有目标提交进度或已应用初始快照的代次，由 Transfer 捕获控制端读取本代次的提交事实，并通过现有 Connect `GET /connectors/{name}/offsets` 核验原 source partition 和可续读的 PostgreSQL LSN。已有进度的代次缺少可核验偏移、偏移属于其他 partition 或仍处于未完成快照时，恢复返回 `409 Conflict`，保留原代次、复制槽、topic 及位点。Connect 或提交事实暂时读不出时返回 `503 Service Unavailable`，可重新发起同一恢复请求。两类失败都须发生在 Connect 激活、配置变更、恢复或创建目标应用 execution 前。目标提交位点证明目标已应用的范围，不能替代 Connect 的源偏移。
- 尚无捕获代次的合法首次 Start 可以从空源偏移启动初始快照。已有捕获代次且尚无目标提交进度的中断初始化另按现有启动和恢复契约处理。目标已提交的代次不得因偏移缺失而按首次启动重新做快照。
- CDC 任务处于 `status=blocked` 时，Start 和 Resume 必须返回 `409 Conflict`。对该任务的失败 execution 调用 `POST /executions/:execution_id/retry` 同样返回 `409 Conflict`。结构变更阻断时，只有可审批的 pending additive schema change request 经专用 API 标记为 `applied` 后，任务才收敛为 `status=idle, desired_state=paused`，由用户显式 Resume。 [审批落库与显式恢复](#审批落库与显式恢复)
- `stop` 是数据库 CDC task 的不可逆终态：停止目标 runtime，停止并删除 connector，删除 ADDP-owned provider 专属资源、data/schema-history topic、consumer group 和 ACL，使原 capture generation 失效。已停止任务不得再次 start/resume；重新同步必须创建新任务和新目标表并重新 initial snapshot。
   `desired_state=stopped` 同时也是 continuous task definition 的初始值，因此不能单独作为数据库 CDC 已进入不可逆终态的判据。永久停止必须以 `transfer.capture_resources` 中当前 generation 的 `status=stopped` 为事实；尚无 capture generation 的新任务允许首次 start。`status=cleanup_failed` 表示不可逆 Stop 已开始但资源清理未完成，此时只允许重试 Stop 清理，不允许 start/resume。

#### 停止确认与清理顺序

- Stop API 必须由服务端要求显式不可逆确认，不能只依赖前端弹窗；沿用唯一 `POST /task-definitions/:id/stop` 路由，CDC task 请求体必须提交 `confirmed=true` 且 `confirmation_text` 与当前任务名称完全一致。Console 同时使用 danger 样式二次确认并要求输入任务名称，明确说明不能恢复、内部捕获资源会被删除且重新同步必须新建任务。普通业务 Kafka continuous stop 不要求该请求体，仍按其既有可恢复 committed-position 语义处理，不能混用 CDC 的终态提示。
- Stop 先等待 continuous runtime owner 释放或 lease 过期，再删除 connector，按 provider 清理 generation-owned 源端资源，最后删除 consumer group、数据 topic、MySQL/Oracle schema-history topic 及其 ACL。
- Oracle Spatial 镜像表、行级触发器和 DDL guard 则属于 generation-owned Provider 资源：创建时必须拒绝同名非 ADDP 对象，Stop 必须先删除 connector，再核对源连接、schema、源表和对象身份，随后删除 DDL guard、行级触发器和镜像表；任一步失败进入 `cleanup_failed`，不得遗留第二条清理路径。

Provider 资源只按登记的 ownership 与稳定源身份清理，source identity 必须完全匹配；连接事实变化后拒绝按旧登记清理，不按名称前缀或同名规则推断所有权。持久身份字段见[Capture 资源登记][doc1]。

#### 保留对象与清理验收

- stop 不删除目标业务表、目标行、目标 apply ledger、任务定义、execution 或清理审计。任务删除和 System cleanup 必须再次幂等清理残留 capture 资源，并保留统一 execution/审计事实。

pause/stop 的真实 poll、批次、session、partition ownership 与 lease 释放沿[continuous 生命周期][doc2]。任务删除／System Cleanup 的原用户授权、精确操作登记、未知外部结果不重发及实际停止证明沿[Transfer 清理职责](../addp-cleanup体系规范.md#transfer)和[正式 Owner 约束](../addp-cleanup体系规范.md#十五已确认决策)；lease 释放或过期不能替代原 invocation 的实际停止证明。

状态保存、Stop 请求成功或资源登记存在不作为清理通过证据。标准入口、固定版本、失败与修复、清理结果和未覆盖项见[验证范围][doc3]；Oracle 故障专项仍受[标准入口缺口与授权窗口][doc4]约束，未运行、失败、跳过或未覆盖项不计为通过。

[doc1]: ../../../transfer/docs/数据库架构.md#六cdc-capture-generation-与资源登记
[doc2]: Transfer同步执行.md#transfer-continuous-sync-v1-契约
[doc3]: ../../../transfer/docs/transfer-任务语义与同步模式.md#十一验证范围
[doc4]: ../../../transfer/README.md#oracle-cdc-专项入口缺口
