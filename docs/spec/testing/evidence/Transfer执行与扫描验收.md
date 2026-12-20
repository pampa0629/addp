# Transfer执行与扫描验收

固定版本的失败、复验与清理只覆盖各节列出的环境和场景。当前规则及标准验证入口见[专题对照表](../../../../transfer/CLAUDE.md#专项约束与分版本证据)。

## CDC 任务源端指标个人环境联验（2026-11-12）

实现提交 `c65f9e304`；用户在个人开发环境应用标准 Infra 配置并重启后，经已授权 Tenant User 31／Tenant 1 的正式 Transfer API 创建专用任务 60 `cdc_monitor_acceptance_20261111`，源／目标均为 Business PostgreSQL 引擎 2 下的专用表。Jolokia 实际映射 `127.0.0.1:18778`，Transfer 进程已加载该 URL，未修改用户环境或自行启停服务。首次快照后、尚无流式事件时，原生 `MilliSecondsBehindSource=-1`，公开延迟为 null；追加一条值不变的专用行更新产生首个 streaming 事件后，公开值 `0.414 s` 与该任务精确 Connector 的原生 `414 ms` 一致。

北京时间 `18:14:58`，任务缓冲 committed／latest 为 `7/7`、积压为 0；正式 Pause 后写入 5 条新增、1 条修改、1 条删除，`18:15:28` committed 保持 7、latest 增至 14、积压为 7，目标行未变化，Connect／Task 仍 RUNNING。正式 Resume 后创建新 execution，`18:15:43` committed／latest 为 `14/14`、积压为 0，后续独立新采样继续为 0，目标精确增删改结果一致。两次执行分别为 `98f7c990-1487-4fa6-b13b-22c986b30eba`、`4f23f165-3aa8-4ca6-9e2f-21e09fafd7f8`。

各阶段源端观测均新鲜且槽活跃，`wal_status/risk_state=reserved`；WAL 保留距离依次为 `43400/44480/46136 B`，安全余量依次为 `10750289752/10750288672/10750287016 B`，与任务自有槽的独立系统目录读取对应；暂停／恢复阶段捕获延迟均为 `0.399 s`，与定向 Jolokia 原生 `399 ms` 一致。WAL 距离不等于目标积压，未要求随 Resume 同步下降；未在个人库制造 WAL 丢失、填满磁盘或更改保留阈值。公开捕获摘要未暴露私有槽、publication、Connector、Topic 或 Group 名称。

正式 Stop／Delete 后，自有槽、publication、Connector、专用源／目标表和目标 ledger 均已删除；task 60 的 capture／sync state／runtime lease 为零，任务软删除，执行审计按现行规则保留。原有两个逻辑槽 `addp_cdc_t1_task58_g1`、`addp_cdc_t1_task46_g1` 的 plugin／database／active／restart／confirmed 事实与联验基线相同。原件为 `/tmp/addp-cdc-source-live-20261112T101339Z/{report.json,timeline.jsonl,assessment.json}`；本记录只证明个人环境正式任务 API 与独立数据库／Jolokia 对照，不计为隔离 T4、Hosted 或真实浏览器验收。固定实现的 [Platform CI](https://github.com/pampa0629/addp/actions/runs/43189192391) 通过；[Release/T2](https://github.com/pampa0629/addp/actions/runs/43189192514) 的 Transfer PostgreSQL Job 通过，整轮因另一 Redis 固定来源 Job 失败，不能记整轮通过，未扩展调查该独立失败。

## continuous 过程事件与浏览器验收

现行事件写入、Runtime lease／fencing 裁决、attempt、累计计数、预算、30 天清理与安全字段统一见[过程事件契约](../../tasks/执行监控.md#通用执行读取与过程事件)，恢复与停止沿[continuous 生命周期](../../../../transfer/docs/transfer-任务语义与同步模式.md#64-生命周期)。Common 不读取 Transfer 私表，专业响应不暴露内部 `owner_instance_id`；事件与 System 平台日志、操作审计的生命周期分开，不由下列历史结果扩展契约。

真实场景使用手工 Hosted suite [transfer-continuous-events](../scenarios/Continuous与CDC验收.md#transfer-continuous-events)，沿独占生命周期、System IAM 测试身份和正式 Gateway／Owner／Worker；Business 物理夹具独立核对业务 Kafka 与 PostgreSQL CDC 目标事实。连续执行浏览器验收复用该 suite 与 Console canonical 路由，在事件已提交后核对时间线、自动刷新新增计数、恢复来源与失败原因；Python 夹具沿既有 IAM 入口撤权，浏览器先确认已展示授权详情，再核对旧内容清空和重新登录后的 Monitor-only 拒绝。私有阶段控制文件与浏览器原始输出不归档，只归档闭合报告和安全截图。

同一隔离场景的任务级槽／WAL／定向 Jolokia 与暂停恢复检查沿[场景定义](../scenarios/Continuous与CDC验收.md#transfer-continuous-events)。新增源端与 Connect 原生读取只在既有 Hosted 边界内执行，公开回执不包含私有资源名；普通 runner 与新增断言的真实 T4 结果分别认定，不以个人环境任务 60 的联验替代新版 Hosted。 2026-11-12 [首轮 Hosted 回执](Monitor执行监控与留存历史证据.md#2026-11-12-任务级-cdc-指标-hosted-首轮)停在 Kafka 强退拒删验证，新增 CDC 指标断言未执行；领域任务清理失败，外层部署销毁及 Infra 零残留通过，三者分别认定。 [第二轮固定版本复验](Monitor执行监控与留存历史证据.md#2026-11-12-任务级-cdc-指标-hosted-复验)已通过任务级源端槽／WAL／定向延迟、暂停恢复及停止清空，领域清理与外层零残留通过；整套后续停在独立 bounded 定时任务的写后扫描反馈核对，不能记为整套 T4 通过。

2026-11-13 [第三轮固定版本闭环](Monitor执行监控与留存历史证据.md#2026-11-13-basic-与-deep-串接及-cdc-hosted-闭环)在 `d12e8279b` 完成整套 19 项 Hosted 检查：basic 成功后领取独立 deep、原字段与精确扫描／读取隔离要求、任务级槽／WAL／定向延迟及暂停恢复、删除后授权历史和退出零残留均通过。该 suite 的指标证据来自任务 API 与原生对照，四份真实浏览器回执仍只覆盖既有执行页面；不外推初始 Grant 签发或新 CDC 卡片浏览器验收。

持续写入验收在同一 Kafka 任务追加记录并确认目标提交后沿原游标续读，将拼接结果与 Monitor 和 Owner 从头读取的完整事件顺序对照。Console 核对自动续页和手动刷新后的顺序与行数，并在 Worker 失联后于同一页面核对原执行的失败诊断与唯一终态事件。已归档的两轮 Hosted 分别停在整引擎扫描和目录基线读取，均未创建 Kafka 任务，上述断言均未执行。旧版租户日志终审保留当次两页四条事件与撤权后旧游标拒绝的结果。[现行场景](../scenarios/Continuous与CDC验收.md#transfer-continuous-events) · [持续写入两轮 Hosted 结果](Monitor执行监控与留存历史证据.md#持续写入期间续页与刷新首次-hosted2026-11-07) · [固定版本租户日志终审](Monitor执行监控与留存历史证据.md#2026-10-23-固定版本租户日志终审)

确定性入口 `make test-transfer-continuous-online-runner` 与 `make test-online-runner`、ES module 语法校验和真实部署的 Chromium 准备均沿既有登记；Transfer T1／T2、前端及共享消费者扩散见[标准门禁](../../../../transfer/README.md#常规模块与专项门禁)与[测试规范](../../addp测试与验收规范.md#三标准入口)。此处事件接入未新增 API、事件字段或基础设施；门禁与 API 通过不代替真实 Hosted 或浏览器验收，下列结果仅适用于各自固定版本。

2026-10-12 continuous 过程事件本地门禁通过：`make test-module MODULE=transfer` 完成平台 T0、后端 T1、前端 130 项单元／16 项浏览器及构建、PostgreSQL T2；`make test-go` 全仓 Go 消费者、`make test-common-postgres`、`make test-monitor-postgres` 和执行夹具门禁均通过。真实 PostgreSQL 覆盖 claim／进展／终态、错误码、错配 Tenant／模块／execution、过期及锁等待后的进展／终态／续租拒绝、事务回滚、并发每日预算、暂停过期收敛、恢复的新 execution 和唯一终态、清理保留概览与事件，并清除测试自有事实。`make test-changed` 因未配置隔离 MySQL／OceanBase 测试连接在环境预检退出，Common MySQL／OceanBase 与 Model MySQL 等聚合消费者 T2 未运行，不计为通过；由现有 Release and T2 gates 的 Hosted 门禁复验。真实 Kafka／CDC 认证及 continuous 事件 T4 本轮未运行，既有 T4 收据不覆盖本次事件接入；已同步现有 continuous 集成夹具的事件清理，未以编译通过代替真实数据面验收。

2026-10-12 在提交 `a35e96a9116c8ac95fac7f08ae51773c4ffbaf15` 的 [Hosted T4 38269328262](https://github.com/pampa0629/addp/actions/runs/38269328262) 通过 continuous 过程事件完整链路，共 9 组真实检查：正式 Meta 源扫描、Kafka 目标提交与过程事件、同租户 Owner 权限及跨租户隔离、真实 Worker SIGKILL 后的 lease expiry／新 UUID／位点恢复、暂停恢复与坏记录、Owner 不可用、正式 IAM 撤权后的旧令牌及新 Monitor-only 会话、PostgreSQL CDC snapshot／增删改／确认停止，以及删除任务定义后的授权历史读取。坏记录的 `missing_source_key` 同时在 Transfer 和 Monitor 安全响应中核对；Supervisor 保留既有 RecordDataError 稳定码与安全 Message，不持久化 Cause 或外层包装文本，过程事件不新增错误文本或业务样本。原 Worker PID 50020 由标准生命周期替换为 57334，5 个服务构建身份均匹配测试提交；2 个任务定义清理通过，授权历史在独占部署销毁前保留核验，Hosted 容器／网络／卷零残留。30 个归档文件未含身份、描述及私有运行文件，未检出 JWT、addp_at 令牌和所检查的夹具密码模式。当前提交的干净副本通过 `make test-transfer-continuous-online-runner`（26 项及 System 夹具 Go 测试）和 `make test-transfer-backend`；本地 `make test-transfer-postgres`、`make test-go` 通过，七类记录错误码的持久化和安全投影已由 PostgreSQL 回归验证。本轮 `make test-module MODULE=transfer` 在平台日志生命周期夹具 `test_disabled_metrics_never_stop_foreign_container` 的 10 秒超时处失败，不计为通过；同提交 CI 的全仓 Go 与 Transfer 前端通过；[Platform CI 38269048586](https://github.com/pampa0629/addp/actions/runs/38269048586) 的 Platform consistency 在公共 Hosted 登记回归失败：ES/HDFS 的 `scripts/utils/hosted-online.sh` owner contract 不完整，栅格删除 `verify_online_product_runtime` 片段的负向用例未触发预期拒绝（3 errors、1 failure），未改动其他会话仍在修改的登记文件。Release/T2 的 [Transfer PostgreSQL 15 门禁](https://github.com/pampa0629/addp/actions/runs/38269048728) 已通过；完整自动 workflow 未计为通过。本 T4 不包含真实浏览器验收、180 天概览清理或确定性坏记录的恢复策略变更，System 平台进程日志与审计未改动。

## 专业执行读取与响应收敛

连续位点使用 `ChangeStreamPosition.Values` 的十进制字符串 `values.next_offset`，不接受另一套数字表示，沿[ChangeStreamReaderProvider 契约](../../addp引擎插件接口规范.md#changestreamreaderprovider)。专业读取、用户／机器授权及安全 DTO 沿[专业响应契约](../../tasks/执行监控.md#transfer-专业执行读取与响应)，不由 Monitor 通用读取权扩大专业结果范围；创建、委托创建和配置预检约束不因响应收敛改变。continuous 事件接入另见[过程事件专题](#continuous-过程事件与浏览器验收)。

T1 HTTP 隔离／投影、T2 PostgreSQL 与前端回归沿[标准门禁](../../../../transfer/README.md#常规模块与专项门禁)；新增 T2 须登记到 `scripts/test/transfer-postgres-gate.sh`，Swagger 同步沿[API 维护规则](../../../../transfer/CLAUDE.md#配置provider-与-api-维护)。下列本地、CI 与 Hosted 结果分别认定，不代替当前版本重跑或完整身份矩阵验收。

2026-10-12 执行响应收敛已由 `c1f993b1fa7c5d5e403e463c371c46b2adf4ae80` 纳入 main；`task_handler.go` 的创建、委托创建及配置预检逻辑没有变化。位点字符串修正补充了 0、普通位点、int64 最大值和真实 PostgreSQL 详情读取回归；后端 `make test-transfer-backend`、`make test-transfer-postgres`、前端 `make test-transfer-frontend`（130 项单元、16 项浏览器及构建）、Swagger 35 个路由覆盖、执行夹具和 ETL runner 37 项均通过。模块聚合初次因 Ontology 来源冻结校验失败：handler 与来源清单引用的旧提交不一致，Agent/Skill 等来源亦有差异。Ontology owner 在共享工作区同步来源后，2026-10-12 本地完整 `make test-module MODULE=transfer`（Platform T0、Go T1、前端 T1/T3、PostgreSQL T2）及 `make test-online-runner` 均退出成功；本模块没有修改或放宽来源门禁。位点补修提交为 `301e421e64a8227ad39cb6705104163cc3e27198`。上述确定性验证不代替本轮专业读取契约的真实 T4。

2026-10-12 真实 Hosted T4 [38186991049](https://github.com/pampa0629/addp/actions/runs/38186991049) 在提交 `301e421e64a8227ad39cb6705104163cc3e27198` 通过：8 个服务构建身份一致，Transfer 专业响应的根字段、metadata、冻结结构与字段映射白名单均由真实读取断言核对；三轮 Orchestrator 父子执行、MongoDB 嵌套字段、关系型多源 CTE/JOIN/UNION、500 字段宽表及结构演进历史和浏览器图均通过。11 个临时资源全部删除，suite 残留为 0，基础设施清理零残留；55 个归档文件未发现凭据文件或原始 JWT Bearer。跨用户、跨租户、删除定义历史、撤权及机器入口隔离由上述 HTTP/PostgreSQL 回归验证，不能将本 T4 扩大表述为这些场景均经过真实双用户浏览器验收。该 T4 验证了 continuous 的诊断快照和位点读取；运行当时 continuous 过程事件尚未接入 `common.execution_events`；当时事件写入仅支持 bounded lease，本轮扩展由 Transfer 现有 Runtime lease/fencing 原子裁决 continuous 写入（见本节接入说明），不直接套用 bounded helper。

2026-10-11 真实 Hosted T4 [38139520110](https://github.com/pampa0629/addp/actions/runs/38139520110) 在提交 `25ec6e336574de8d99956eeb6aae290a93297c51` 通过：8 个服务构建身份一致，三轮 Orchestrator 父子执行及结构演进、MongoDB／关系型字段血缘和浏览器图均通过；11 个临时资源全部删除，基础设施清理零残留。此结果验证安全父执行引用适配，不代替后续 Transfer 专业接口权限收敛的验收。

## SQL ETL 与 bounded 写后扫描

现行场景见 [SQL ETL／字段血缘验收](../scenarios/TransferSQL与血缘验收.md#字段级血缘验收)；父步骤的身份与子 execution UUID 沿[Orchestrator 专业响应](../../tasks/执行监控.md#orchestrator-专业执行读取与响应)，不从父响应索取 `tenant_id`、配置或子任务 outputs。Transfer／Develop 子执行经各自 Owner 读取专业事实，Monitor 独立核对 Owner、任务和父子关联，不以父步骤复制结果证明三轮执行或结构演进。`make test-transfer-online-runner` 的[ETL 回归](../../../../scripts/test/transfer-relational-sql-etl-online_test.py)沿既有 `make test-online-runner`、Platform T0／CI 聚合；确定性入口与真实 Hosted T4 分别认定。

精确扫描的来源与目标沿[生产来源契约](../../tasks/生产来源与产物扫描.md#生产执行与后台扫描的来源)和[写后扫描配置](../../../../transfer/docs/transfer-基本概念及配置说明.md#十一写后-meta-扫描)。两套 Transfer suite 均须经 Meta 正式只读接口核对兄弟项身份、扫描时间／深度和数据统计不变，schema 到 root 的扫描状态、时间和深度不变；父节点当前子树统计可随新目标创建变化。秒精度 DTO 的基线须跨过已观察时间刻度后再触发，不能让同秒截断掩盖扩大扫描；共享检查见[Online API 边界辅助](../../../../scripts/utils/online-api.py)。bounded 场景核对三次原生表写入，结果为 `field_lineage.precise_scan_scope`；continuous 的阶段与独立证据见[首次扫描与审批归属](#continuous-精确扫描与审批归属)，不互相替代验收。

2026-10-16，提交 `dcd74b58c` 的 [Hosted T4 38884014630](https://github.com/pampa0629/addp/actions/runs/38884014630) 已通过并下载报告独立核对：`field_lineage.precise_scan_scope` 验证三次原生表写入后，源表这一兄弟项及 schema／root 两级祖先的扫描事实和状态均不变；实际 Worker 日志的 12 次自动扫描全部提交完整表 locator，无父范围 `catalog_paths`。8 个服务构建提交一致，11 个领域资源全部删除，应用清理 passed、Infra zero_residuals；既有浏览器与血缘场景通过。此 T4 证明 bounded 原生表写后范围，continuous 初始化及结构变更补扫仍以现有 HTTP／Go 回归为依据，未扩大表述为已完成真实 CDC 扫描验收。

## bounded 失败诊断与配置预检

bounded 安全诊断链路已在 `c322167b8` 的 [Hosted T4 38219829612](https://github.com/pampa0629/addp/actions/runs/38219829612) 经真实 MongoDB 血缘拒绝验证，既有正常保护和 Security 不可达期间的查询搬运均通过；不可证明派生查询返回稳定 `query_output_lineage_unresolved` code，零写入且目标前后为空。`make test-transfer-backend`、`make test-transfer-postgres`、Swagger 35 路由覆盖及隔离已提交前端的单元／20 项浏览器／构建验证通过，同提交 Platform CI 33 项通过。共享工作区模块聚合曾因另一轮前端迁移的四个翻译键用例失败，未计为通过；不将工作区未完成的迁移纳入本次交付。

2026-10-15 原生快照配置预检修正了按写入策略核验目标能力的逻辑；现行要求统一见[目标能力与写入策略](../../../../transfer/docs/transfer-基本概念及配置说明.md#目标能力与写入策略)及[快照覆盖与未检查项](../../../../transfer/docs/transfer-基本概念及配置说明.md#快照覆盖与未检查项)。本条未注明固定源码 SHA，以下仅保留当时门禁与本机复验结果。

沿既有 `make test-transfer-backend` 验证新增 11 场景及全部后端用例通过；`make test-transfer-postgres` 的 11 项真实集成、`make test-transfer-frontend` 的 130 项测试／20 项浏览器／构建、Swagger 35 路由覆盖和平台来源审查均通过，Ontology Go T1 通过。完整 `make test-module MODULE=transfer` 在共享 GDAL 生命周期的 `test_failed_sync_removes_record_and_recovers/FAIL_CHECK` 和 `test_launch_owns_listener_and_cleans_up_failure` 两项 20 秒超时处失败（本组 70 项），不得计完整模块通过；未修改该共享测试或阈值。未新增测试入口、依赖或 CI 路线，原 Transfer／Platform CI 自动发现覆盖本修复。

用户按标准入口重启 Transfer 后，已通过真实 Console 复验：任务 13 原 append 配置返回 supported；仅在未保存草稿改为 replace 后返回 unsupported，诊断为 `registered_native_access_not_supported`，位置 `/config/target/policy/apply_mode`。取消编辑后未更新或重新执行任务，Manager 数据项 44575 的目标预览仍为三行七字段；本轮预检修复的本机运行复验完成，不计为隔离 T4 或完整模块门禁通过。

## 角色资格到期与导出拒绝证据

以下按 v30／v31 保留各自的错误映射、确定性验证和未覆盖范围。

2026-10-25，既有隔离 suite 领域 v30 增加角色资格自然到期专项：期限内独立任务输出和经 Develop/Transfer 生成的实际 CSV 均全遮盖；同一登录会话自然到期后任务启动、名称更新及直接选择核验409/transfer_protection_roles_unavailable，任务不新增执行且目标保持；旧文件/会话与再次导出经现有 Develop BFF 为409/query_protection_choice_invalid，不把合并提示声称为已细分。显式清除选择后默认任务/新CSV恢复，旧特殊文件仍拒绝。主功能权限、Policy与投影保持，成功不撤销/重登/续期；失败/中断先删任务再清理仍有效资格，精确保留其他用户审计。新增场景及凭据隔离沿[Transfer 资格自然到期与旧文件](../../../../scripts/docs/Online数据保护.md#transfer-资格自然到期与旧文件)；`make test-security-online-runner` 的38/55/30/274项Python、相关Go及登记通过（T0/T1），真实HTTP/Hosted未运行，不新增浏览器通过声明。本轮未变更产品API、授权规则或服务生命周期。

2026-10-25，Common Transfer BFF现已严格保留资格/方式两类已声明409，Develop导出创建、状态及文件分别映射query_protection_roles_unavailable和query_protection_choice_invalid，源Transfer自己的错误码和裁决保持。未知码或异常响应不再伪报方式失效。隔离领域v31已将自然到期的导出断言改为角色精确码，Runner T0/T1通过；新真实Hosted T4未运行。原因映射及 v30／v31 验收差异见[Transfer 资格自然到期与旧文件](../../../../scripts/docs/Online数据保护.md#transfer-资格自然到期与旧文件)；v30合并提示仅是历史事实。

## continuous 精确扫描与审批归属

continuous 精确扫描沿现有 [transfer-continuous-events 场景](../scenarios/Continuous与CDC验收.md#transfer-continuous-events)与[写后扫描触发规则](../../../../transfer/CLAUDE.md#写后扫描触发与范围)：启用 `auto_scan_metadata`，先正式扫描独立兄弟表、冻结 schema／root 基线，再分别观察 Kafka 建表和 CDC snapshot COMPLETED 后的首次扫描。目标须从基线不存在收敛到 deep 字段事实，恢复、普通事件及再次 resume 不重复首次扫描；各阶段的兄弟项、祖先与时间基线核对沿[精确扫描方法](#sql-etl-与-bounded-写后扫描)。结构审批补扫另核对真实变更、审批和恢复，不与首次扫描合并认定。标准回归为 `make test-transfer-continuous-online-runner`，共享检查同时由 `make test-transfer-online-runner` 覆盖；真实运行结果按下列固定版本收据分别认定，runner 通过不计为 T4。

continuous Hosted 物理源准备以最终 TCP 服务成功查询 `continuous_fixture` 为就绪条件，不使用会命中 PostgreSQL 镜像临时初始化服务的 Unix socket `pg_isready`。有界等待耗尽必须在建源表及启动业务 Kafka 前失败，Hosted 退出路径继续清除当次资源。临时服务误判和耗尽拒绝由 `make test-transfer-continuous-online-runner` 中既有夹具回归覆盖，无新增入口或数据库。

2026-10-16，提交 `1c40fe0351cb262bf4dae5e306e65b89f74cf517` 的 [Hosted T4 38904000444](https://github.com/pampa0629/addp/actions/runs/38904000444) 已通过，并下载归档独立核对。`precise_scan_scope` 证明 Kafka 建表与 PostgreSQL CDC snapshot COMPLETED 后各完成一次 deep 目标扫描，兄弟项及 schema／root 两级祖先扫描事实不变；实际 Worker 日志恰有两次提交，均为完整目标表 `targets`，恢复、暂停恢复和普通事件未重复扫描。5 个服务构建提交一致，10 组检查、4 个执行 UUID 和 live／recovery／revocation 三组自动浏览器检查通过；2 个任务定义清理 passed，Hosted 容器／网络／卷 zero_residuals。此收据只覆盖 continuous 首次扫描，结构审批补扫归属仍按已确认范围另行处理。

首轮 [Hosted 38902870557](https://github.com/pampa0629/addp/actions/runs/38902870557) 在业务源初始化时误判 PostgreSQL 临时 Unix socket 服务就绪，建表报 `database system is shutting down`，尚未执行扫描场景；退出清理 passed、Infra zero_residuals。修复为最终 TCP 服务查询指定数据库后，`make test-transfer-continuous-online-runner` 的 34 项回归及 System 夹具 Go 测试通过，上述重跑完成真实验收；未放宽就绪条件或扫描范围断言。

2026-10-16 结构审批补扫 [Hosted 38921609397](https://github.com/pampa0629/addp/actions/runs/38921609397) 在提交 `9c288cb65de32a8899fe28491c124787e791bb08` 通过，5 个服务构建身份与提交一致，11 项检查、5 个不同 Transfer execution 和 3 个浏览器阶段均通过。三次扫描分别为 Kafka 首次 prepare、CDC 快照完成、CDC additive 审批；原 CDC 目标 DataItem 4 从 `id,label` 更新为 `id,label,scan_extra`，补扫 UUID 为 `0adc7cde-44ba-4b33-8c84-a0809236c2e7`，目标仍为 `addp://engine/1/path/public/continuous_cdc_target?type=table`。同级表及两个上级节点不变；真实目标新增列及提交后的完整行集合由独立 Business fixture 验证。重复审批保留 attempt 1 和同一扫描 UUID，resume 新建执行且不再扫描。2 个定义经正式 API 删除，suite 残留 0，Infra 清理 `zero_residuals`。Worker 日志仅有两次首次扫描提交，均为单表 typed targets；第三次审批扫描由审批路径独立提交，不伪造父 execution。

本轮 `make test-go` 的 22 个模块、Common／Meta／Transfer PostgreSQL、Ontology PostgreSQL／独占 FalkorDB、平台来源审查、Meta／Transfer Swagger 生成及路由覆盖、`make test-transfer-continuous-online-runner` 的 36 项回归与 System fixture Go 检查通过；现有标准入口和 CI 自动发现覆盖，无新增 Job 或数据库。不同审批人与原启动人的读取隔离由 HTTP／真实 PostgreSQL 回归覆盖，本次 Hosted 使用同一消费用户，不扩大表述为真实双用户验收。完整 `make test-platform` 两次未通过：首次在 Falkor 夹具 5 秒等待启动处失败，重跑在 dev lifecycle 的快速 Worker 标记等待处失败；同输入的 dev lifecycle 已在首次聚合通过，Falkor 夹具 9 项及真实 PG/Falkor 标准门禁独立通过，但不能计为完整聚合通过，未修改这些夹具或放宽时限。

continuous 双用户审批验收沿用现有 Hosted suite 和同租户 peer：只为该隔离身份增加 `transfer.task.update` 与 `meta.scan_task.read`，不增加执行、引擎管理或管理员权限。由 peer 审批原消费 User 启动的 CDC 结构变更；Meta 补扫须归 peer、无父执行，原消费 User 不能读取该扫描，peer 不能读取原消费 User 的正式源扫描，历史 CDC 发起人保持不变。原消费 User 重复审批不得接管补扫归属，随后由原消费 User 恢复同步，继续验证单表范围、物理提交及零残留。生产权限及 API 不变，沿用 `make test-transfer-continuous-online-runner` 与同一 Hosted workflow，现有 System fixture Go、runner 与 CI 自动发现覆盖，无新增数据库、入口或 Job；真实运行结果另记收据。

2026-10-17 双用户结构审批 [Hosted 38927137086](https://github.com/pampa0629/addp/actions/runs/38927137086) 在提交 `56edd478c1a1d02a455d8432236ef9034251e5f1` 通过，归档已独立核对。发起人 Principal 33 与审批人 Principal 36 属于同 Tenant、不同 Membership，均为普通 User 且持有 `meta.scan_task.read`；33 可读自己的正式源扫描而 36 返回 404，审批补扫 `55805433-e09e-4f04-abc6-80091e8b73a0` 则由 36 读取成功、33 返回 404。补扫发起人为 36、无父 execution，原 CDC 发起人 33 不变；33 再次提交同参审批仍保留 attempt 1、同一补扫 UUID 和 36 的归属。随后由 33 新建 resume execution，真实新增列与提交后的完整行集合通过独立物理检查，恢复后没有额外扫描。

本轮 5 个服务构建身份与提交一致，12 项检查、5 个 Transfer execution、Kafka／CDC 初扫及审批补扫三次单表范围检查通过；兄弟项及 schema／root 两级祖先不变。Worker 日志恰有两次首次扫描提交，均为单个 typed table target。新增双用户归属场景经真实 API 验证，原 live／recovery／revocation 三组自动浏览器检查继续通过；2 个任务定义删除成功，suite 残留 0，Infra `zero_residuals`。干净源码快照中的 `make test-transfer-continuous-online-runner` 37 项回归、System fixture Go 测试和 Online CI 登记检查通过，5 个改动文件与实际测试提交逐一一致。生产权限及 API 未改，现有入口和 Hosted workflow 直接承接本轮用例。

## bounded 定时授权验收

现行主体绑定、完整定义摘要、触发／领取重核、暂停清除与旧定义拒绝规则统一见[Transfer 定时任务授权](../../tasks/任务定义与授权.md#transfer-定时任务授权)。恢复仅更新未来计划和授权，不改已有 pending／running execution；扫描来源另沿[生产来源契约](../../tasks/生产来源与产物扫描.md#生产执行与后台扫描的来源)。以下按固定版本分别认定门禁与真实 Cron／扫描结果，不推定当前 HEAD 已重跑。

2026-10-17 自有 bounded 定时授权闭环已由 `5593d42ae`、`f277fa894` 接入现有 System Task Authorization Subject；来源冻结为 revision 27（`c05431787`）。任务主体的 User／Service 请求拒绝重定向，失效 User 凭据保持 401；没有新增授权实体、API 路线或测试数据库。System 000216 只支持严格 owner/type 二元组，并向 Transfer Runtime 增授既有主体解析 Permission。

[Hosted 38987715068](https://github.com/pampa0629/addp/actions/runs/38987715068) 在运行时代码提交 `c0543178726054fa4245e566cadff13bf46385e0` 真实通过，独立核验了 5 个服务构建身份、13 项检查、6 个不同 Transfer UUID 与 4 次精确目标扫描。定时 execution `d2a77c47-c63e-4660-83a5-a51ea59a928b` 由真实 Cron 触发，发起人为当前授权 User 33；Meta 扫描 `835fbbf7-acfd-4713-8a2f-68d9446b90ba` 继承同一 User 和这个直接父执行。拥有读取权限的 peer 可读父执行，对该一次性子扫描仍返回 404。实际写入两行，扫描只新增 `addp://engine/1/path/public/continuous_scheduled_target?type=table`（DataItem 5，id／label 两字段）；原 Kafka／CDC 目标、兄弟项和 schema／root 两级祖先扫描事实不变。此前双用户审批、初次扫描与 live／recovery／revocation 三组浏览器验证继续通过，3 个定义删除成功，suite 残留 0、Infra `zero_residuals`。37 个归档文件未检出凭据前缀、Service Secret 赋值或业务行哨兵。

最终 `make test-go` 22 个模块、Common Go T1、Transfer／Meta／Orchestrator Go T1、完整 System IAM PostgreSQL 7 个 package、Transfer／Meta PostgreSQL、Ontology PostgreSQL／独占 FalkorDB、来源审查、授权清单和 System／Transfer／Orchestrator Swagger 覆盖均通过。6 个重定向反例及 active execution 期间恢复调度完成红绿验证；IAM 门禁入口 16 项测试通过。后续 `86b4e726f` 仅修正验收失败清理：定时场景先暂停未来触发再等待当前执行结束，41 项 runner 测试与 System fixture Go 通过，55 个运行时／契约文件与该 Hosted 源码一致。现有标准入口和 CI 登记覆盖，无新增 Job。清洁快照 `1c7301253` 的完整 `make test-module MODULE=transfer` 未通过：平台 T0、后端 T1 和前端 130 项单元通过，但 MongoDB query 恢复配置的两项浏览器断言失败（24 项中 22 项通过）；前端构建及聚合后续 T2 未执行，独立后端 T2 已通过，不计完整模块聚合通过，未修改这些前端实现或测试。个人开发服务本轮未重启；更新 Common 后由用户按标准入口重启全部模块，旧定时定义须通过现有保存／恢复入口重新授权。

## 创建落点与历史栈验证

创建后按读取权限落点，编辑、取消与列表助手规则见[前端公开路由](../../../../transfer/CLAUDE.md#前端公开路由)。`9fe8d9cac00f782db53c70e7c352abe75197c2c0` 修复创建后误回列表，[受控导航回归](../../../../transfer/frontend/e2e/task-navigation.spec.js)与[提交级门禁](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/transfer/CLAUDE.md#L414-L429)不覆盖真实账号。

### 日常 Console 路由复验（2026-11-02）

| 分支 | 实际结果与适用范围 |
| --- | --- |
| 可读 User | 任务 `17` 创建返回 201，响应 ID 与 Console／iframe 详情一致；落在 `/transfer/tasks/17/detail`，刷新保持同一详情，后退回列表、前进恢复同一详情；单 iframe、创建时无整页重载。最终 Owner 响应显示 disabled／idle、执行总数为 0。仅证明该真实账号分支，不替代受控 T3 的其他权限组合。 |
| 仅创建 User | 用户本人在独立 Safari 无痕会话登录，仅有 `transfer.task.create` 与 `meta.catalog.read`。独立复验任务 `51` 于当日 `15:32:46 +08:00` 创建，POST 返回 201；页面显示“任务创建成功”，向导重置为空白 Step 1、下一步禁用。Console 保持 `/transfer/tasks/create`，iframe 为 `/module-ui/transfer/tasks/create`；刷新后仍为空白创建页，一次后退到原首页 `/`、一次前进恢复创建页，未落到列表或详情。Owner 页面核对同名任务仅一条，状态 idle／手动执行、执行记录为空。 |
| 原任务的观察限制 | 任务 `18` 在当日 `12:15:31 +08:00` 已创建并返回 201，但原 Safari 会话锁屏后未观察成功落点，不能补记该次 UI 通过。服务恢复后 Owner 确认任务名唯一、idle／手动执行且执行记录为空；完整路由复验使用独立任务 `51`，没有重复创建任务 `18`。 |

[现场网络记录、授权到期与观察限制](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/transfer/CLAUDE.md#L432-L443)

### 创建提示文案修正与证据（2026-11-02）

任务 51 曾向无执行权的仅创建账号提示立即执行，实际无执行记录。修复后中文 Console 验证有执行权新建、仅创建无 Cron 两分支。Safari 仅创建分支无网络拦截，英文、编辑及 Cron 仅有自动化证据。

复验后已撤销临时角色并结束租户访问。任务 52、53 及前者的一次执行和 3 条 PG 写入保留审阅，未查 MySQL 物理表，不认定零残留。任务 17、18、51 仅反映修复前页面。

前端文件匹配 `90fbcfc16bac188ebfc72f6b1629c9940d7ae8d8`，后端 Ready 为 `39059d2ed2d711b992947c1debee6872a0d60578`。不认定同版 Hosted T4。本地模块聚合因来源审查漂移在 T0 失败，定向 Job 单独判定。[各 Job、现场回执及缺口](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/transfer/CLAUDE.md#L446-L476)

### 编辑保真修复与定向 CI（2026-11-04 补录）

修复提交 `54e47bbdb4575870832f75ca3d69adcf082ca78b` 保留编辑任务已有扫描开关和批大小字段归属，行为约定见[前端公开路由](../../../../transfer/CLAUDE.md#前端公开路由)。原源码九项反例失败、修复后九项通过；本地 `make test-transfer-frontend` 的 130 项单元、69 项浏览器和构建，以及前端 CI 登记 27 项／21 个前端通过。受控回归使用正式编辑路由 GET、`loadFromTask` 和 Meta 回填，仅跳转向导步骤后由 UI 修改批大小，经正式确认调用一次 PUT；完整载荷核对 MQL、16 项 JSON 映射、disabled／schedule／扫描开关等不变，且无启动、审批或扫描请求，不是直接 API 保存。

同一源码的 push attempt 1 [Transfer frontend Job 125935242969](https://github.com/pampa0629/addp/actions/runs/41641312473/job/125935242969) 已实际选中并执行 `make test-transfer-frontend`：130 项单元（130 通过、零失败）、单 Worker 的 69 项浏览器及构建 6.64 秒全部通过，结束于北京时间 2026-11-03 23:25:30。补录核对官方 Job／Run 身份和原始日志，88335 字节日志 SHA-256 为 `228583df008110f506c0372801ec37bb354df6f13267fb8b296e9047a3e7590a`；证据位于 `/tmp/addp-transfer-edit-fidelity-20261103/`，`evidence.json`／`ci-frontend.log`／`sha256.json` 保存结果及摘要，原排队观察保留在 `evidence-queued-checkpoint.json`，不改写旧时间点事实。本次只补证据与文档，没有重跑、另派或操作真实 Task55、审批、执行、扫描及开发服务；不以该定向 T1／受控 T3 结果认定父 Platform 整轮或 Task55 真实配置漂移验收通过，后续 Task55 本机现场结果单列如下，不回写本次定向 CI 的原范围。

### Task55 后续本机现场验收（2026-11-04）

Task 55 批大小由 1000 改为 500 后，Session 58 的旧审批返回 409／`approval_request_mismatch`，仍 pending、未消费、零新增执行。四个 409 只保留三份正文，不推断点击或重试。Session 56 缺原始决定正文。

原 Owner 另行批准 Session 59 后仅消费一次，执行 `dcc73e0c-2486-45ef-9712-e1f81d5b4295` 成功，四批 500 加尾批 188，读写各 2188。Agent 读取与 PG 一致。任务页重载事件截断，详情事件完整。[本机回执记录](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/transfer/CLAUDE.md#L485-L490)不证明逐字段相等、同版 Hosted 或全链路通过。
