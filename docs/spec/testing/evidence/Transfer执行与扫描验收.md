# Transfer执行与扫描验收

固定版本的失败、复验与清理只覆盖各节列出的环境和场景。当前规则及标准验证入口见[专题对照表](../../../../transfer/CLAUDE.md#专项约束与分版本证据)。

## CDC 任务源端指标个人环境联验（2026-11-12）

`c65f9e304`，个人开发环境，Tenant 1／User 31 经正式 API 创建任务 60 `cdc_monitor_acceptance_20261111`，Business PostgreSQL 引擎 2 专用表。仅核 API 与数据库、精确 Connector 的 Jolokia（`127.0.0.1:18778`），未验隔离 T4、Hosted 或浏览器。

- 首次快照无流事件时 `MilliSecondsBehindSource=-1` 显示 null。首个同值更新后 414 ms 对应 0.414 s，暂停／恢复时 399 ms 对应 0.399 s。公开摘要不含私有资源名。
- committed／latest 从 7/7 到 Pause 后 7/14（5 增、1 改、1 删，Connect／Task RUNNING，目标不变），Resume 新执行后 14/14，独立复采积压仍零、目标一致。执行 `98f7c990-1487-4fa6-b13b-22c986b30eba` → `4f23f165-3aa8-4ca6-9e2f-21e09fafd7f8`。
- 槽活跃、样本新鲜，`wal_status/risk_state=reserved`。WAL 距离 43400／44480／46136 B 和余量 10750289752／10750288672／10750287016 B 与系统目录一致。距离不表示目标积压，未制造丢失、满盘或改阈值。
- Stop／Delete 清自有槽、publication、Connector、表和 ledger，capture／sync state／runtime lease 归零，任务软删留审计。原槽 `addp_cdc_t1_task58_g1`、`addp_cdc_t1_task46_g1` 事实不变。原件 `/tmp/addp-cdc-source-live-20261112T101339Z/{report.json,timeline.jsonl,assessment.json}`。[Platform CI](https://github.com/pampa0629/addp/actions/runs/43189192391) 通过，[Release/T2](https://github.com/pampa0629/addp/actions/runs/43189192514) 的 Transfer PG 通过，整轮因 Redis 固定来源失败。

## continuous 过程事件与浏览器验收

写入、围栏及留存见[过程事件契约](../../tasks/执行监控.md#通用执行读取与过程事件)和[continuous 生命周期](../../../../transfer/docs/transfer-任务语义与同步模式.md#64-生命周期)。Common 不读 Transfer 私表，响应不含 `owner_instance_id`。[transfer-continuous-events](../scenarios/Continuous与CDC验收.md#transfer-continuous-events) 规定隔离环境、业务夹具、时间线刷新、撤权清屏与重登拒绝，归档只留闭合报告及安全截图。[标准门禁](../../../../transfer/README.md#常规模块与专项门禁) · [测试规范](../../addp测试与验收规范.md#三标准入口)。

**任务级 CDC 指标**

- [首轮 Hosted 回执](Monitor执行监控与留存历史证据.md#2026-11-12-任务级-cdc-指标-hosted-首轮)停在 Kafka 强退拒删，未执行新增断言。领域清理失败，外层部署销毁、Infra 零残留。
- [第二轮固定版本复验](Monitor执行监控与留存历史证据.md#2026-11-12-任务级-cdc-指标-hosted-复验)通过槽／WAL／定向延迟、暂停恢复、停止清空及两层清理，整套在 bounded 定时写后扫描反馈处失败。
- [第三轮固定版本闭环](Monitor执行监控与留存历史证据.md#2026-11-13-basic-与-deep-串接及-cdc-hosted-闭环) `d12e8279b` 通过 19 项，含 basic 后独立 deep、字段、精确范围与读取隔离、任务级指标与暂停恢复、删后授权历史、退出零残留。指标按 API 与原生值对照。四份浏览器回执只覆盖原执行页，不含新卡片或初始 Grant 签发。

**持续写入**　[持续写入两轮 Hosted 结果](Monitor执行监控与留存历史证据.md#持续写入期间续页与刷新首次-hosted2026-11-07)分别停在整引擎扫描、目录基线读取，未建 Kafka 任务。追加提交后原游标拼接对照 Monitor／Owner 全序、自动续页与手动刷新、失联诊断和唯一终态均未验。[固定版本租户日志终审](Monitor执行监控与留存历史证据.md#2026-10-23-固定版本租户日志终审)只证明两页四事件和撤权拒旧游标。

**过程事件基线**　`a35e96a9116c8ac95fac7f08ae51773c4ffbaf15` 的 [Hosted T4 38269328262](https://github.com/pampa0629/addp/actions/runs/38269328262) 通过 9 组。覆盖 Meta 扫描、Kafka 提交与事件、同租户权限及跨租户隔离、Worker SIGKILL 后租约到期／新 UUID／位点恢复、暂停恢复、坏记录、Owner 不可用、IAM 撤权后旧令牌与新 Monitor-only、PG CDC 快照及增删改与停止、删除后历史。Transfer 与 Monitor 均报 `missing_source_key`，仅存稳定码和安全 Message，不存 Cause、包装原文或业务样本。5 服务同版，2 定义已清，容器／网络／卷零残留，30 份归档未见私有文件及所查凭据。未验浏览器、180 天概览删除或坏记录策略变化。

- 本地 2026-10-12 模块、全仓 Go、Common／Monitor PG 与夹具通过（前端 130 单元／16 浏览器及构建）。PG 核 claim、进展／终态、身份错配、过期和锁等待后拒写／拒续、事务回滚、并发日预算、暂停过期、恢复新执行及唯一终态、保留与测试清理。`make test-changed` 缺隔离 MySQL／OceanBase 连接，Common 两库和 Model MySQL T2 未跑。
- 固定提交的 `make test-transfer-continuous-online-runner` 26 项及 System 夹具、后端、PG 七类错误投影、全仓 Go 通过。模块聚合因 `test_disabled_metrics_never_stop_foreign_container` 10 秒超时失败。CI 全仓 Go、Transfer 前端与[Transfer PostgreSQL 15 门禁](https://github.com/pampa0629/addp/actions/runs/38269048728)通过。[Platform CI 38269048586](https://github.com/pampa0629/addp/actions/runs/38269048586) 因 ES/HDFS owner 登记不全及删除 `verify_online_product_runtime` 未被拒绝失败（3 errors、1 failure）。

## 专业执行读取与响应收敛

`ChangeStreamPosition.Values` 的 `values.next_offset` 只用十进制字符串，见[ChangeStreamReaderProvider 契约](../../addp引擎插件接口规范.md#changestreamreaderprovider)。Monitor 权限不扩大[专业响应契约](../../tasks/执行监控.md#transfer-专业执行读取与响应)，创建、委托创建及预检不变。[过程事件专题](#continuous-过程事件与浏览器验收) · [标准门禁](../../../../transfer/README.md#常规模块与专项门禁)（T2 登记 `scripts/test/transfer-postgres-gate.sh`） · [API 维护规则](../../../../transfer/CLAUDE.md#配置provider-与-api-维护)。

- `c1f993b1fa7c5d5e403e463c371c46b2adf4ae80` 收敛响应，`301e421e64a8227ad39cb6705104163cc3e27198` 补位点 0、普通值、int64 上限及真实 PG 详情。后端、PG、前端 130／16 及构建、Swagger 35 路由、执行夹具与 ETL runner 37 项通过。模块首败为 Ontology 冻结来源与 handler、Agent／Skill 不一致，Owner 同步后模块 T0–T3 及 `make test-online-runner` 通过。
- [38139520110](https://github.com/pampa0629/addp/actions/runs/38139520110) `25ec6e336574de8d99956eeb6aae290a93297c51` 核安全父引用。[38186991049](https://github.com/pampa0629/addp/actions/runs/38186991049) `301e421e64a8227ad39cb6705104163cc3e27198` 加验根字段、metadata、冻结结构及字段映射白名单、嵌套字段、CTE／JOIN／UNION、500 字段宽表、continuous 快照与位点。55 份归档无凭据文件或原始 JWT Bearer。
- 两轮各核 8 服务同版、三轮 Orchestrator 父子、结构演进、MongoDB／关系型血缘与浏览器图，均删 11 个临时资源，Infra 零残留。彼时事件仅支持 bounded lease。跨用户、跨租户、删后历史、撤权及机器隔离仅有 HTTP／PG 回归。

## SQL ETL 与 bounded 写后扫描

[SQL ETL／字段血缘验收](../scenarios/TransferSQL与血缘验收.md#字段级血缘验收)按[Orchestrator 专业响应](../../tasks/执行监控.md#orchestrator-专业执行读取与响应)取子 UUID，不向父索取 `tenant_id`、配置或 outputs。Transfer／Develop 各读专业事实，Monitor 核关联。`make test-transfer-online-runner` 的[ETL 回归](../../../../scripts/test/transfer-relational-sql-etl-online_test.py)归 Online／Platform 聚合。

两套 suite 按[生产来源契约](../../tasks/生产来源与产物扫描.md#生产执行与后台扫描的来源)与[写后扫描配置](../../../../transfer/docs/transfer-基本概念及配置说明.md#十一写后-meta-扫描)走 Meta 正式只读接口。[Online API 边界辅助](../../../../scripts/utils/online-api.py)要求秒级 DTO 跨过基线刻度再触发。兄弟项身份、统计、扫描时间与深度，schema 至 root 的扫描状态、时间与深度均不变，父子树统计可随新建变化。continuous 另见[首次扫描与审批归属](#continuous-精确扫描与审批归属)。

`dcd74b58c` 的 [Hosted T4 38884014630](https://github.com/pampa0629/addp/actions/runs/38884014630) 通过。`field_lineage.precise_scan_scope` 核三次 bounded 原生表写后范围，Worker 12 次均提交完整表 locator，无父级 `catalog_paths`。8 服务同版，浏览器与血缘通过，11 资源已删，应用清理通过，Infra 零残留。

## bounded 失败诊断与配置预检

`c322167b8` 的 [Hosted T4 38219829612](https://github.com/pampa0629/addp/actions/runs/38219829612) 验 MongoDB 正常保护及 Security 不可达时的查询搬运，不可证明派生血缘报 `query_output_lineage_unresolved`，零写入、目标保持空。后端、PG、Swagger 35 路由、隔离前端单元／20 浏览器及构建、Platform CI 33 项通过。共享模块聚合因四个翻译键用例失败。

2026-10-15 配置预检无固定 SHA，规则见[目标能力与写入策略](../../../../transfer/docs/transfer-基本概念及配置说明.md#目标能力与写入策略)及[快照覆盖与未检查项](../../../../transfer/docs/transfer-基本概念及配置说明.md#快照覆盖与未检查项)。

后端全量含新增 11 场景、PG 11、前端 130／20 及构建、Swagger 35 路由、来源审查与 Ontology Go T1 通过。模块聚合中 GDAL 夹具 `test_failed_sync_removes_record_and_recovers/FAIL_CHECK`、`test_launch_owns_listener_and_cleans_up_failure` 均超时 20 秒（组内 70 项）。

本机 Console 任务 13 原 append 为 supported，草稿 replace 为 unsupported，在 `/config/target/policy/apply_mode` 报 `registered_native_access_not_supported`。取消后未保存或执行，Manager 44575 仍三行七字段。非 T4。

## 角色资格到期与导出拒绝证据

[Transfer 资格自然到期与旧文件](../../../../scripts/docs/Online数据保护.md#transfer-资格自然到期与旧文件)仅有 Runner T0／T1，未验真实 HTTP、Hosted 或浏览器。

- **v30**　期限内任务与 CSV 全遮盖，保持会话、功能权、Policy 与投影自然到期。启动、改名、直接核验均拒 `409/transfer_protection_roles_unavailable`，无新增执行或目标变化。旧文件／会话及再导出经 Develop 合并报 `409/query_protection_choice_invalid`。显式清除选择后默认任务和新 CSV 恢复，旧特殊文件仍拒。成功不撤销、重登或续期，失败／中断先删任务再清有效资格，保留他人审计。`make test-security-online-runner` 38／55／30／274 项、Go 和登记通过。
- **v31**　Common BFF 保留两类 409，Develop 创建、状态、文件按资格和方式分别映射 `query_protection_roles_unavailable`、`query_protection_choice_invalid`。未知码和异常不得报方式失效。Transfer 原裁决与码不变。自然到期按角色精确码核验，Runner 通过。

## continuous 精确扫描与审批归属

[transfer-continuous-events 场景](../scenarios/Continuous与CDC验收.md#transfer-continuous-events)按[写后扫描触发规则](../../../../transfer/CLAUDE.md#写后扫描触发与范围)启 `auto_scan_metadata`，冻结独立兄弟表与祖先基线，按[精确扫描方法](#sql-etl-与-bounded-写后扫描)核范围。以下三轮成功记录各核 5 服务同版，目标从不存在到 deep，Worker 仅 Kafka 建表与 PG CDC snapshot COMPLETED 后各提交一个 typed table target。恢复、暂停恢复和普通事件不重复扫描。均过三阶段浏览器检查，删 2 定义，部署零残留。

- **就绪首败**　[Hosted 38902870557](https://github.com/pampa0629/addp/actions/runs/38902870557) 把临时 Unix socket 误判为就绪，建表报 `database system is shutting down`，扫描未执行，清理通过、Infra 零残留。改为查最终 TCP 服务的 `continuous_fixture`，超时须在建表和启动 Kafka 前失败并清理。Runner 34 项与 System Go 夹具通过。
- **初扫**　[Hosted T4 38904000444](https://github.com/pampa0629/addp/actions/runs/38904000444) `1c40fe0351cb262bf4dae5e306e65b89f74cf517` 通过 10 组、4 个执行的 `precise_scan_scope` 及 live／recovery／revocation，未验审批补扫。
- **同人审批**　[Hosted 38921609397](https://github.com/pampa0629/addp/actions/runs/38921609397) `9c288cb65de32a8899fe28491c124787e791bb08` 通过 11 项、5 执行。additive 审批独立提交第三次扫描 `0adc7cde-44ba-4b33-8c84-a0809236c2e7`，不绑定父执行。原 DataItem 4（`addp://engine/1/path/public/continuous_cdc_target?type=table`）从 `id,label` 增 `scan_extra`。异人隔离此轮仅 HTTP／PG 覆盖。
- **异人审批**　[Hosted 38927137086](https://github.com/pampa0629/addp/actions/runs/38927137086) `56edd478c1a1d02a455d8432236ef9034251e5f1` 通过 12 项、5 执行。同租户不同 Membership 普通 User 33、36 均具 `meta.scan_task.read`，peer 只增该读权与 `transfer.task.update`，未增执行、引擎管理或管理员权限。真实 API 证 33 仅可读自有源扫描，36 仅可读自有无父补扫 `55805433-e09e-4f04-abc6-80091e8b73a0`，互读 404，CDC 仍归 33。

两次审批均核重复同参仍为 attempt 1、原归属与扫描 UUID，原消费人新建 resume 执行不补扫。新增列及完整提交行由独立物理检查核实。

同人版通过 Go 22 模块、Common／Meta／Transfer PG、Ontology PG／独占 FalkorDB、来源审查、Meta／Transfer Swagger、Runner 36 项与 System Go 夹具。`make test-platform` 两败分别为 Falkor 启动等待 5 秒、快速 Worker 标记等待，首轮生命周期与独立 Falkor 9 项通过不抵消失败。异人版 5 文件与源码一致，Runner 37 项、System Go 和 Online CI 登记通过。

## bounded 定时授权验收

主体、摘要、触发与领取复核、暂停清除及旧定义拒绝见[Transfer 定时任务授权](../../tasks/任务定义与授权.md#transfer-定时任务授权)。恢复只改未来计划和授权，不改在途执行。扫描见[生产来源契约](../../tasks/生产来源与产物扫描.md#生产执行与后台扫描的来源)。

`5593d42ae`、`f277fa894` 接入 System Task Authorization Subject，来源 revision 27（`c05431787`）。User／Service 主体请求拒重定向，失效用户凭据 401。System 000216 仅认严格 owner/type 对，并向 Transfer Runtime 增授既有主体解析权。

[Hosted 38987715068](https://github.com/pampa0629/addp/actions/runs/38987715068) `c0543178726054fa4245e566cadff13bf46385e0` 通过 5 服务同版、13 项、6 执行、4 次精确扫描。Cron 父 `d2a77c47-c63e-4660-83a5-a51ea59a928b` 与直接子扫描 `835fbbf7-acfd-4713-8a2f-68d9446b90ba` 同归 User 33，peer 可读父、读子 404。写两行，只增 `addp://engine/1/path/public/continuous_scheduled_target?type=table`（DataItem 5，id／label）。Kafka／CDC、兄弟与祖先扫描事实不变。双人审批、初扫与三阶段浏览器通过，3 定义删除，suite／Infra 零残留，37 归档未检出所查凭据或行哨兵。

Go 22 模块、Common／Transfer／Meta／Orchestrator T1、IAM PG 7 包、Transfer／Meta PG、Ontology PG／独占 FalkorDB、来源与授权清单、三模块 Swagger、6 个重定向反例、在途恢复及 IAM 入口 16 项通过。`86b4e726f` 仅改失败清理（先暂停未来触发再等执行结束），41 项 Runner 与 System Go 通过，55 个运行时／契约文件同 Hosted。`1c7301253` 聚合 T0、后端 T1、前端 130 单元通过，浏览器 22/24，MongoDB query 恢复两败，构建与后续 T2 未跑。独立后端 T2 通过。本轮未重启，更新 Common 后须全量重启，旧定义经保存／恢复重授权。

## 创建落点与历史栈验证

创建后按读取权限落点，编辑、取消与列表助手规则见[前端公开路由](../../../../transfer/CLAUDE.md#前端公开路由)。`9fe8d9cac00f782db53c70e7c352abe75197c2c0` 修复创建后误回列表，[受控导航回归](../../../../transfer/frontend/e2e/task-navigation.spec.js)与[提交级门禁](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/transfer/CLAUDE.md#L414-L429)不覆盖真实账号。

### 日常 Console 路由复验（2026-11-02）

| 分支 | 实际结果与适用范围 |
| --- | --- |
| 可读 User | 任务 17 返回 201，Console 与单 iframe 同 ID，`/transfer/tasks/17/detail` 无整页重载，刷新保持，后退列表、前进详情。Owner 核 disabled／idle、零执行。仅此账号。 |
| 仅创建 User | Safari 无痕仅 `transfer.task.create` 与 `meta.catalog.read`。任务 51 返回 201，提示成功、重置 Step 1、下一步禁用。Console `/transfer/tasks/create` 与 iframe `/module-ui/transfer/tasks/create` 刷新仍空，后退首页、前进创建页。Owner 核唯一、idle／手动、零执行。 |
| 未观察落点 | 任务 18 已 201，锁屏未见成功页，Owner 仅核唯一、idle／手动、零执行。任务 51 独立复验，未重建 18。 |

[现场网络记录、授权到期与观察限制](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/transfer/CLAUDE.md#L432-L443)

### 创建提示文案修正与证据（2026-11-02）

任务 51 曾向无执行权的仅创建账号提示立即执行，实际无执行记录。修复后中文 Console 验证有执行权新建、仅创建无 Cron 两分支。Safari 仅创建分支无网络拦截，英文、编辑及 Cron 仅有自动化证据。

复验后已撤销临时角色并结束租户访问。任务 52、53 及前者的一次执行和 3 条 PG 写入保留审阅，未查 MySQL 物理表，不认定零残留。任务 17、18、51 仅反映修复前页面。

前端文件匹配 `90fbcfc16bac188ebfc72f6b1629c9940d7ae8d8`，后端 Ready 为 `39059d2ed2d711b992947c1debee6872a0d60578`。不认定同版 Hosted T4。2026-10-12 本地 `make test-module MODULE=transfer` 聚合因来源审查漂移在 T0 失败，定向 Job 单独判定。[各 Job、现场回执及缺口](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/transfer/CLAUDE.md#L446-L476)

### 编辑保真修复与定向 CI（2026-11-04 补录）

`54e47bbdb4575870832f75ca3d69adcf082ca78b` 修复扫描开关与批大小归属，九项反例由失败转通过。受控编辑走 GET、`loadFromTask` 和 Meta 回填，仅跳向导步骤，UI 改批大小并确认一次 PUT。MQL、16 项 JSON 映射、disabled／schedule／扫描开关不变，未启动、审批或扫描。CI 登记 27 项／21 前端通过。

同源本地与 push attempt 1 [Transfer frontend Job 125935242969](https://github.com/pampa0629/addp/actions/runs/41641312473/job/125935242969) 均通过 `make test-transfer-frontend`（130 单元、69 浏览器及构建）。原始日志 88335 字节，SHA-256 `228583df008110f506c0372801ec37bb354df6f13267fb8b296e9047a3e7590a`，留于 `/tmp/addp-transfer-edit-fidelity-20261103/`。仅定向 T1／受控 T3，不证明父 Platform 整轮或 Task55 实操。

### Task55 后续本机现场验收（2026-11-04）

Task 55 批大小由 1000 改为 500 后，Session 58 的旧审批返回 409／`approval_request_mismatch`，仍 pending、未消费、零新增执行。四个 409 只保留三份正文，不推断点击或重试。Session 56 缺原始决定正文。

原 Owner 另行批准 Session 59 后仅消费一次，执行 `dcc73e0c-2486-45ef-9712-e1f81d5b4295` 成功，四批 500 加尾批 188，读写各 2188。Agent 读取与 PG 一致。任务页重载事件截断，详情事件完整。[本机回执记录](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/transfer/CLAUDE.md#L485-L490)不证明逐字段相等、同版 Hosted 或全链路通过。
