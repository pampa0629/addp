# CI 作业选择与专项预算

<a id="按作业输入选路"></a>[返回 CI 与交付规范的作业选路](CI与交付规范.md#按作业输入选路)

## Workflow 的职责与变更闭包

Workflow 管触发、选路、Runner、工具链、独占 Service、标准入口、预算、并发和证据。Make 与各 Owner 管业务 SQL、夹具、启停、清理和断言。按[测试分层](../addp测试与验收规范.md#二测试分层)取证，区分确定性编排、真实来源与清理、受控页面、正式身份链路和发布认证。T3 记录入口、身份、版本和范围，T4 单列 Hosted。

模块、门禁、依赖、构建或 suite 有变时，沿 **Owner 断言与安全 → 根 Make → 发现／影响选择或 suite 登记 → workflow／报告 → 规范与模块文档** 逐项核对。`make test-platform` 核登记，不为自动发现项另建清单。永久排队、始终跳过或连接开发环境的占位 workflow 不可交付。

`ADDP_T2_SERVICES`、`ADDP_T2_OWNED_SERVICES`、`ADDP_T2_HOSTED_ONLY` 和 `ADDP_T2_OWNER_MANAGED` 按下述归属登记。Compose 项目、版本 tag/digest、卷、孤儿容器、PostgreSQL disposable 库名和清理归属必须一致。Hosted-only 和 owner-managed 不得被普通 workflow 或聚合入口越权调用。

前端产品镜像登记测试按其读取的 `scripts/build/build-images.sh` 和 `scripts/build/push-images.sh` 选择消费者。发布清单与离线导出脚本 `scripts/prod/release-images.py` 由平台的 `make test-compose-release` 验证。Ontology 的部署实库门禁仍按已登记的发布输入触发。

- T2：凡 `ADDP_T2_SERVICES` 声明（包括后续新增数据库），须同时根Make、`test-integration` 串行聚合、共享影响选择与带摘要Job；实际Service存在、版本tag及sha256固定，不按数据库种类分支登记。
- Spark 暂存发布与原生联邦 T2 按各自的 `ADDP_T2_INPUT_FILES`、执行工作流和 Make 目标选择。联邦门禁保留隔离 Compose、原生探针、权限和结果契约。纯文档断言迁入独立 Make 前置目标时，沿该目标及原调用方选路。手工全量及无成功基线的定时入口保留全量覆盖。实际消费前端的 RustFS 和 System IAM 沿各自登记选中。DuckDB 扫描器在 Release/T2 选路时同时核对引擎范围与扫描器的实际输入，两者命中后才申请 Runner。
- `main` 单次合并推送时，Release 选路作业一次查询同仓 PR 的最新运行，逐项复用独立实库验证。范围为 Spark 暂存发布与原生联邦、HDFS、Redis 键和核心缓存、TiDB、Neo4j、FalkorDB、Manager MongoDB、RustFS、Monitor Trace、openGauss、Doris 与 ClickHouse 定点数、OceanBase、Monitor Redis 数据源、NFS 完整文件发布、Business Redis 和 Monitor MinIO 观测。后三项还核对全部准备、摘要及适用的证据上传步骤。要求相同 Ubuntu 环境、同轮成功作业及摘要、实际检出提交的源码树与有序双亲一致，并核实工作流的全部执行步骤成功。RustFS 包含 Notebook 存储，Trace 包含 Python 准备与隔离生命周期。只对已按路径选中的作业记录来源并免去重复执行。缺少证据、取消或失败时执行原门禁。PR、定时、手工、发布标签和必需状态不使用这份 PR 证据。
- Common MySQL 与 RustFS 在分配 Runner 前按门禁登记、实际 Make 目标及自身和共享工作流配置选择。跨模块编译和夹具输入用门禁脚本内的 `ADDP_T2_EXECUTION_INPUT_FILES` 补充到该作业，不将它们重新归为整个 Common 模块的变更。MySQL 在同一次选路中生成 16 项测试的适用清单，非空才启动同一个作业，步骤按清单调用原 Make 入口。独占实例的 Compose 输入、System 和 Manager 编译输入、Model 指标和四个保护 Owner 分别归入实际消费步骤。MySQL 和 RustFS 只编译直接测试包的 `*_test.go`，不因依赖包的测试或 Common 独立命令触发。共享运行代码、模块依赖和门禁公共输入保留覆盖。RustFS 保留对象存储、持久化、导出、Notebook 和实际后端消费链。PR、主线推送和有基线的定时共用规则，首次无基线定时、手工全量和发布标签保留全量执行。
- Monitor 指标矩阵在分配 Runner 前生成。节点恢复和目录发布在 Go 编译前转入各自的 Python、Compose 与真实容器验证，按 `ADDP_T2_CASE_INPUT_FILES` 选择。其余九个用例按 Monitor 与门禁输入选择。Gateway 控制面只编译 `internal/metricscontrol` 及其依赖，登记 Gateway 的模块依赖文件、控制面和配置包，路由发现和代理连接改动由 Gateway 自身验证。Common 引擎和格式插件实现（`common/engine/plugins/`、`common/format/plugins/`）仅在门禁显式登记时触发指标用例，共享接口及其他输入仍按原规则选择。CDC 动态准入查询和 Gateway 指标控制面实际编译共享 Go 翻译。全量手工及首次无定时基线时选择全部 11 个用例。只有选择成功、明确未选中且矩阵已跳过时省去对应汇总 Runner，缺输出及选中矩阵异常仍阻断。
- Monitor 的 Redis 专用采集 T2 只按自身 Go 编译输入、Redis 和 Valkey 夹具、采集生命周期及工作流编排选路。Monitor 数据库与 MinIO 观测分别按自身登记输入和模块共享依赖选择，MinIO 仍保留 Business 触发。仅其他观测门禁的脚本或夹具变化不触发这两项。发布标签、手工全量及首次无定时基线保留真实采集检查。
- Common 和 Business 的单 Redis 夹具、核心缓存夹具及 Inference PostgreSQL 夹具在启动前按 Compose 固定来源和摘要仅拉取缺失镜像。仅拉取明确返回 `toomanyrequests: Rate exceeded` 或 `toomanyrequests: Data limit exceeded` 时保留首错，错开 5～14 秒再拉一次。其他错误或再次失败直接退出。启动禁用隐式拉取，初始化和业务断言不重试，沿用原清理和时限。
- Redis 原生键和核心缓存 T2 按各自的产品包、模块依赖、隔离服务及执行夹具选路。原生键在 Meta 仅测试 `internal/scanruntime`，用 `GOWORK=off go list -deps -test ./internal/scanruntime` 核对登记依赖。核心缓存仍验证 Meta 服务层的执行锁。Monitor 观测为业务和基础设施两个 Redis 实例准备同一固定摘要镜像，另取 Valkey，准备失败即停止。核心门禁按服务逐个准备登记的 Compose 摘要镜像，仅对明确限流的当前镜像退避一次，再分阶段创建隔离服务，启动时复用已准备镜像。仅验证切换时只准备切换阶段镜像。核心缓存使用固定提交的身份夹具及本仓配套补丁，当前分支的在线场景命令由其直接测试和 Hosted 验收覆盖。
- MySQL 聚合作业中的 System 启动与 Source Grant 子项分别按编译输入、隔离服务、迁移和实际验收脚本选路。命中任一子项时聚合作业可启动。Release/T2 手工全量、发布标签及首次无定时基线保留两项。
- OceanBase、Doris、openGauss 的原生 Provider 门禁按各自 Go 测试包的依赖、依赖锁和外部夹具选择，沿原入口验证真实数据库契约。OceanBase 的受保护读取测试通过 `dbbridge` 编译共享插件组。Doris 和 openGauss 沿各自包依赖验证，三者保留实际编译的共享 Go 翻译及全量手工覆盖。
- GaussDB 双架构只读 Provider 在创建 Runner 前检查 `test-common-gaussdb` 的 Go 测试依赖、官方介质和一次性夹具。业务模块或无关插件变更由各自门禁验证。选中后执行两种架构。
- 仅新增其他引擎的简单提示时，声明实际验证引擎的原生门禁及 Monitor 指标门禁可复用 Go workspace 的编译覆盖，跨组件实源组合由 Release/T2 全量入口执行。仅限 Common 两份现有 TOML 中新增 `engine.<引擎>.<消息>` 的普通字符串。修改或删除已有消息、添加认证或其他域的提示、无法读取或解析、以及涉及当前受测引擎的提示，仍沿当前轮门禁选择。混合改动的其他输入逐项判断。
- T2 登记的 Dockerfile 同时覆盖它同名的 `.dockerignore` 后缀文件。构建登记按 Docker 的优先级检查输入，优先使用 Dockerfile 专用规则。
- T5：声明 `workflow_job` 时，统一检查只经 `test-release` 分发、仓外证据及共享摘要，不按产品类型增加检查路线。
- NFS：`make test-common-nfs-unit` 为确定性，`make test-common-nfs-publication` 为独占Hosted Linux amd64原生export协议T2。`ADDP_T2_HOSTED_ONLY`／`ADDP_T2_NATIVE_LIFECYCLE` 必须声明，后者是 `ADDP_T2_INPUT_FILES` 中真生命周期源码；不冒充Docker、不进本地集成。Release/T2 按 NFS 门禁声明的输入选择，记录实跑、摘要和原证据且拒 Skip；准备未知保留业务残留报告，夹具最终销毁另记，不代授权或T4。

## 辅助 macOS 定时巡检

`make local-ci` 仅在日常macOS的独立巡检checkout复用已有T0–T3，辅助GitHub反馈，不替required checks、不跑T4/T5。依赖准备是编排，断言仍归根Make／Owner。

| 边界 | 必需行为 |
| --- | --- |
| 源码／基线 | 干净main，无tracked／untracked改动；只fetch／fast-forward，不reset/clean。首轮完整确定性＋已登记集成，之后以上次成功SHA为 `BASE_REF` 跑 `make test-changed`；每新SHA另 `make build BUILD_ARGS=--force` 验全部Linux二进制。失败不推进基线，下轮重试同提交。 |
| 范围／同步 | 默认同步origin/main＋增量；`--full` 全量、`--no-fetch` 不fetch/FF，可组合 `make local-ci LOCAL_CI_ARGS="--no-fetch --full"`；`--check-only` 独立且禁组合。日志与 `latest-summary.txt` 分列 `scope`／`remote_sync`，不将“不拉取”记作增量。 |
| 项目／PG | 只启停持久 `addp-infra`，不删其卷／全局prune／操作他项目；PG仅 `addp_test`／`addp_iam_test`、集成串行。巡检MySQL／OceanBase唯一项目 `addp-local-macos-ci`，成败中断均删除两服务。 |
| MySQL | 固定MySQL8、无卷、`127.0.0.1:13306`，确定性／编译前健康；外层只传本地作用域标记，连接只在 `test-common-mysql-data-protection` 内生成，不入根.env／传其他Owner或接Business／生产。 |
| OceanBase | 固定digest的CE4.4.2 LTS、无卷、`127.0.0.1:12881`，同样预先健康；先清继承 `ADDP_TEST_OCEANBASE_*`，不读根.env。`common-oceanbase-gate.sh` 仅按本地标记生 `addp_oceanbase_disposable` 参数，不接Business／生产。 |

日志／成功SHA／锁存Git内部状态目录，不入工作树或泄漏Token／可复用凭据。

## OceanBase 平台库候选三节点实库门禁

独立选型使用 `ADDP_INFRA_DATABASE_PROVIDER=oceanbase`。System、Gateway 和离线引导共用 MySQL 协议参数，服务端必须是 OceanBase。

离线先执行 `make test-platform-oceanbase-cluster-runner`。它检查编排、阶段顺序、凭据边界和缺失结果时的失败行为。Go 的 SQLite 双连接用例核对计数与分页的一致性，驱动测试用进程内连接核对取消、断连和会话初始化。上述结果不能证明分布式事务、实际执行计划或选主成功。

三节点组合验收按结果文件逐项核对，缺少要求的子例或只输出 SKIP 均不算通过。

- `common-ready.log` 中检查实际字符串比较和中文排序、JSON 类型和微秒精度、外键引用与并发删除的四种提交组合。四分区表按每批 256 行写入 8193 行，验证末批、回滚后空表、提交读回和排序分页。建表使用部署身份，运行身份只操作数据。
- `transaction-recovery.log` 分别核对事件和状态写入后回滚、提交前后丢失响应、死锁与锁等待超时。命名锁的持有者断连后必须确认接任者取得互斥权并且仅一条提交生效。ODP 故障窗口内另核对原连接池、锁交接及执行资源，保留切主后的首次读结果。
- `claim.log` 要求 `query_results` 通过，核对授权过滤后的聚合、关联、窗口排名、JSON 字符串、continuous 键缺失与 JSON null 的区别、按创建时间选取最新根及同时间戳翻页。保留队首、续页、过期恢复、授权计数和授权分页五条查询的实际执行计划。另在 `source-plans.log` 记录 1 项与 128 项资源的计划。检查索引列顺序，保留优化器选择，不固定小数据集的扫描方式。
- System 的 clean 和 resume 均核对注册目录查询及外键拒绝。clean 另核对身份生成列与摘要、并发创建、重复授权及事务回滚。Manager 大字段和整体替换由 `manager-search` 模式单独验证。

同一租户分开创建行存、列存和行列混存的四分区表，读回建表定义，在节点间执行相同写入、回滚和提交，校验精确小数聚合、排序分页及点查，随后只在本次独占租户执行一次 `ALTER SYSTEM MAJOR FREEZE`。要求新冻结版本高于写入后的基准、已完成版本追平且无错误。合并完成及故障选主后分别读回复核。该用例验证表定义和可见结果，不据此推断实际扫描路径或性能。

全库验收使用同提交、同架构的 `full` 正式发布制品，固定 `ADDP_INFRA_DATABASE_PROVIDER=oceanbase`，在独占环境执行 `ADDP_TEST_OCEANBASE_SYSTEM_HTTP=all-owners make test-platform-oceanbase-cluster`。从 `dist/compose-release/manifest.json` 核对产品提交、选型与不可变镜像 ID。Common 和 System 先执行空库及中断续办，复用这两库，其他 20 库必须为空。按正式入口顺序经 ODP 调用 Go 和 Python 安装命令两次，Agent 和 Copilot 分别用仅有运行凭据的进程验证空库拒启、首次安装后写入、重复安装后读回。两轮均通过 ODP 用运行账号逐库确认版本非零、无 pending，建表须被拒绝（1142）。从三节点比对版本、列、索引、触发器（含所属表、执行顺序和定义者）和存储过程，前后无漂移。仅在独占 Agent 库复用原迁移摘要篡改与恢复测试，分别验证启动和安装拒绝错误历史。随后对 11 个模块逐项执行已有的 15 个 `TestInstalled` 业务用例，使用 ODP 运行身份，拒绝缺失、跳过及失败。Service 分别核对服务目录和周期任务接管，`TestInstalledPeriodicTakeover` 要求两个实例能看到同一笔受保护读取，持锁连接断开后另一实例从已提交进度接管，旧写入者不能覆盖结果。结果记入 `domain-results.txt`，预编译模式按用例名提供对应的 `.test` 文件。再沿 System/Gateway 实际 HTTP 验收。此模式不代表其余服务已启动，不替代模块业务或全量重启。固定制品需在验收前按正式发布流程准备；容器只使用隔离网络及本地已加载镜像。

`make test-platform-oceanbase-cluster` 使用现有固定 OceanBase CE 4.4.2 LTS 镜像，以 obshell 在同一 Docker 内部网络初始化三区三节点。每个 OBServer 配置 12 GiB 内存上限，每区分配一个 5 GiB 租户单元。各节点均一次性创建，客户端在对应节点内连接回环地址，不发布宿主端口。独占 MySQL 兼容租户验证表分区和全局唯一索引的实际副本、不同节点之间的读写、停止索引日志流主节点后的重新选主及跨节点读回。证据写入输出指定的私有临时目录，清理按本轮资源 ID 和标签核验。本门禁覆盖平台数据库候选能力，产品安装、模块迁移与真实业务流程沿各自入口验收。

默认切主场景在原索引 Leader 保持一笔 60 秒的未提交事务，包含更新和插入。对端先核实只见已提交值。停止 Leader 后，写客户端应异常退出，主表与全局索引都只能读到原值。先用默认会话预算在同一分区、同一全局索引写入未占用的新键，由另一节点确认。随后新主只提交一次复用原主键和唯一键的插入。为区分可读与可写，在独立测试连接给这笔写入 90 秒观察时间，覆盖原事务期限和清理时间。任何报错均失败，不重放。`inflight-timing.tsv` 记录停止、选主、读回、新键写入及跨节点确认、原键写入应答的单调时间，`inflight-write.tsv` 记录实际会话预算。默认会话参数保存在 `inflight-defaults.tsv`。该观察时间不影响应用配置。

Common 安装中断与续办分别从三个 OBServer 用运行身份检查版本及可见表。部署身份在第二个节点重复执行 `InitializeCommon`，按列定义、生成表达式和有序索引核对四张表的 `information_schema` 与 GORM Migrator 可读属性，并比较三节点结果。独立测试表通过 `MigrateMySQLVerified` 验升级，在新增列提交后中断、换节点续建复合唯一索引，再与直接建表比较。另在同版本移除测试索引，验证重新校验标记 pending、拒绝运行、修复后保留原行。这两版只属于测试表，不代表历史 Common 产品版本。原始结果见 `common-pending.log`、`common-ready.log` 和 `common-discovery.log`。Common Go T1 只以进程内目录数据验证 MySQL Migrator 读法和当前版本的漂移拒绝，不能代替多节点实测。

带 System 与 Gateway HTTP 链路的本机验收执行 `ADDP_TEST_OCEANBASE_SYSTEM_HTTP=1 make test-platform-oceanbase-cluster`。该阶段沿用中断续办后的三节点租户与标准构建入口。System、Gateway 和 Redis 仅在隔离网络运行。Gateway 使用独立运行账号和正式模块声明注册为 ingress。以独立短期数据库身份驱动正式 TTY 三员引导，删除该身份后经 Gateway 建立普通 User、租户和首任管理员。用同一 OAuth Token 经 Gateway 请求 `GET /api/v1/system/engine-types`，核对撤权前 200、提交后立即 401。同一用户重新签发的 OAuth Token 对该接口返回 403，其授权上下文仍返回 200。HTTP 证据记录响应状态、测试身份和授权版本，临时凭据随阶段清理。

HTTP 验收在撤权提交后，将 System 主体和 OAuth 设备授权表所在日志流切到另一副本。前后读回日志流 Leader 和两个应用的容器 ID、PID、启动时间及重启次数。切主后，经同一个 Gateway 用仍在原有效期内的令牌再次取得 401。再用同一用户重新走 OAuth 设备授权，核对新令牌的授权版本、已撤销权限和有效的首任管理员角色。随后继续原索引日志流停止主节点的独立验证。

故障切主执行 `ADDP_TEST_OCEANBASE_SYSTEM_HTTP=failover make test-platform-oceanbase-cluster`。应用持续连接同一存活 SQL 入口。如果 IAM Leader 初始位于该入口，先调整 Leader 并读回，待两个 Gateway 授权探针都就绪后，再停止承载 IAM Leader 的独占 OBServer，让剩余节点自动选主。两路探针目标间隔 500 ms，分别读取已撤权令牌和同一主体有效对照令牌的授权上下文。旧令牌获得成功或重定向响应时失败，超时与服务不可用另计。故障注入后，停止确认前发出的请求保留原记录。业务恢复取停止确认后第一组连续三次有效授权读取的首个响应，并同时要求旧令牌连续取得 401。使用宿主单调时钟报告发出停止命令、确认已停止、观察到新 Leader 与恢复读的相对时间。采样覆盖恢复后的重新发证和权限复核，应用身份与重启计数必须前后一致。此场景只停一个节点，并使用剩余节点执行原索引写入、读回及唯一约束检查。

Common 连接恢复在原生 MySQL `platform-execution` 与 OceanBase `common-ready.log` 中各核对领取、续租、完成三种操作的回滚与已提交两种结果。测试在最外层事务结束时注入相同的回执丢失错误，释放写连接，由另一连接读回执行、租约、授权引用和事件。OceanBase 读写连接分属两个 OBServer。System 的 `revocation_commit_recovery` 通过正式受控撤权过程验证三个节点的角色状态、主体授权版本和租户代次，以及重复撤权与最后管理员保护。此处注入发生在客户端事务边界，不证明实际网络中断或切主。

离线 Go 测试另核对 Quality 只读子任务接管后清除旧授权、保留身份血缘、拒绝旧租约且问题记录只写一次，Transfer 有界任务可能已有外部写入时只允许失败收敛，以及 IAM 授权版本变化对旧凭据快照的影响。离线夹具不代替实库过程、真实签发和 Gateway 验收。

同一集群在停止节点前先调用正式 Common 空库安装逻辑。在事件表 DDL 前触发可控中断，验证运行账号拒绝待安装版本，续办后核对完成版本、运行账号不能建表、事件接口省略计数时持久化空对象及显式 SQL NULL 拒绝。随后用 Common 运行账号直连三个不同的 OBServer，并发写入父执行、批量子执行和分批事件。各节点按执行 UUID 独立回读，逐条核对 GORM 回填的主键和父子关系，确认主动回滚的记录均不存在。主键只要求在各自表内唯一且与实存值一致，允许跳号。结果保存在 `common-id-backfill.log`。再使用仅限任务表的独立账号执行 `TestOceanBaseClaimSkipsLockedHead`。测试客户端从首节点网络命名空间直连两台 OBServer，分别持有队首锁和领取下一条待执行任务。`common-*.log` 和 `claim.log` 保存各阶段结果。

Common 运行账号从两台 OBServer 分别读写。与原生 MySQL 的 `platform-execution` 共用 `read_consistency` 子例，要求实际通过。写事务内领取、事件及新增记录一起可见，回滚后均不生效。短只读快照内的分页、总数、统计和事件维持原视图。快照结束后重新读取已提交状态，默认读已提交事务内再次查询也要看到对端提交的进度。System 的租户角色撤销同时核对角色状态及主体授权版本，区分进行中的观察快照与提交后的新读取。离线 SQLite 双连接只验证仓储调用、事务传播及快照断言，实际隔离级别和跨节点可见性由独占实库确认。

`ADDP_TEST_OCEANBASE_SYSTEM_HTTP=odp-failover make test-platform-oceanbase-cluster` 在隔离网络内启动固定镜像的 OceanBase Database Proxy。System、Gateway 和离线引导沿现有 MySQL 配置连接 ODP。独占代理分配 `proxy_id=1`，启用 `client_session_id_version=2` 并关闭 `enable_single_leader_node_routing`，以支持正式 Gateway 安装使用的会话命名锁。注入前从 OceanBase 会话视图核实待停止的 IAM Leader 确实承载 System 通过 ODP 建立的会话。停机后复核存活节点的代理会话、OAuth 授权结果、重新发证和三个进程的启动时间。此场景验证 ODP 所用的后端节点故障，ODP 进程停机和宿主故障另有验收范围。确定性编排测试沿平台一致性门禁执行，三节点故障注入由独占环境手工运行。

Common 在三节点直连和原生 MySQL 的 `platform-execution` 中复用 `execution_resources` 子例。测试专用连接池限一个连接，未读完的结果集占用连接时，领取必须在池内等待至超时。释放后连续两组各八轮领取、续租、完成回滚、正式完成和旧租约拒绝。每轮只保留一对开始与完成事件，连接归还且组内会话编号稳定。离线 Go 测试用 SQLite 驱动计数核对语句、结果集和事务收支，并在两组之间模拟断连及短暂不可用。

`odp-failover` 另用 Common 运行账号在同一进程、同一池内跨越上述 IAM 切主。第一组完成后才允许注入故障，Gateway 恢复且新 Leader 复核通过后先读回第一组的最后一笔终态，再验证旧租约拒绝和第二组执行。两组之间允许换连接，阶段记录在 `http-odp-pool.log`。停机节点承载的是 System 会话，不能据此断定 Common 连接也曾中断。该测试不测服务端内存走势或长时间负载容量。

`ADDP_TEST_OCEANBASE_SYSTEM_HTTP=meta-scan make test-platform-oceanbase-cluster` 复用同一三节点集群和 ODP，执行正式 `meta prepare-database`，核对空库及四条 Meta 就绪修订。独立运行账号启动 Meta Backend 与单槽 Worker。租户用户通过正式 TOTP 登记和角色指派取得扫描及源管理权限，经 Gateway 登记隔离 PostgreSQL 源并提交一次 basic 扫描。源表短暂持锁期间核实 Common 中的 Worker 租约和 `started` 事件。放锁后核对唯一执行、终态、`completed` 事件、OceanBase 中的 Schema、表身份及 basic 深度，以及 System 经 Gateway 返回的同一 DataItem 授权事实。该入口要求相同产品提交构建三个 HTTP 服务及 Worker。原生 MySQL 对照沿现有 `platform-meta-scan` 门禁。

该扫描验收完成并停止本轮 Meta 进程后，`TestCatalogFeedConcurrentAppend/inventory` 用原运行身份直连三台 OBServer。同租户两个目录各有 1,601 项，每次清理共用一个事务，SQL 每批最多 800 项，Manager 每个删除操作仍最多 100 项。分别持有授权版本行、Catalog 序号行或整次未提交的清理，另一目录必须在对应租户行等待并超时。OceanBase 在暂存全部删除操作后，按授权版本、Catalog 序号的顺序显式锁行，要求在相应锁定读处返回 1205，此时尚未更新数据项。对盘点的批量锁定读及更新使用单条语句 30 秒预算，保留调用方截止时间及更短的测试锁等待。PostgreSQL 和原生 MySQL 通过首次数据项更新进入触发器，仍要求在该更新处超时。第三端核对回滚后版本、序号、缺失事件和索引删除记录均无残留。刻意反序取锁时只允许一笔事务因死锁回滚。两个并发调用重做失败范围时都须成功，每项仅产生一条缺失记录。另取两个目录，在首次获取租户锁前会合后并发提交，核对每个目录独占连续序号区间，两项计数均按实际变更数推进。`meta-inventory-locks.log` 记录显式锁定读耗时（仅 OceanBase）、首次更新耗时和首次更新返回至提交响应的耗时。这些客户端计时包含数据库执行和通信，不能据此直接得出引擎内部持锁时长或多 Worker 吞吐。PostgreSQL 与 MySQL 安装门禁在各自独占库对照同一用例。

**Meta 表组对照（可选，仅限独占空库）**。在上述 `meta-scan` 入口分别设置 `ADDP_TEST_OCEANBASE_META_LAYOUT=baseline` 和 `grouped`，使用同一提交、镜像和资源配额，分别从空集群开始。未设置时保留原流程。`baseline` 保留安装器默认布局，要求四张表的 Leader 分布在多个节点。`grouped` 仅由本轮夹具在正式安装完成后、启动 Meta 前把 `meta_item`、`authorization_basis_revisions`、`data_item_changes`、`catalog_feed_position` 加入一个 `SHARDING='NONE'` 表组。独占租户管理员在四表入组后调用一次 `DBMS_BALANCE.TRIGGER_PARTITION_BALANCE()`，避免依赖定时均衡。部署脚本和运行账号不变。盘点前检查四表和五个索引各有三区完整副本、唯一 Leader，实验组要求 Leader 同节点。盘点结束后比对前后两份布局，保留 tablet、日志流和节点，不能仅凭表组名推定位置。

每轮让一个写连接直连数据项 Leader，另一个直连其他节点，第三节点核对结果。按 `meta-layout.json` 对照最后一轮不同目录的租户行等待、首次更新至提交响应的耗时（两段相加），以及两个事务各两条 800 行 UPDATE 的 `RPC_COUNT`、耗时和重试数。以最后一轮造数的整批 INSERT 分隔早前的故意回滚与重做。审计缺失、事务或节点不匹配、布局变化均拒绝计入对照。审计不导出原始 SQL，统计不含每个目录最后的单行更新，不叠加触发器内层计数。比较前核对产品、SQL 标识、各节点负载和清理结果。分开报告本地及远端写入，不能用整轮时长或单次采样推断稳定收益。

`ADDP_TEST_OCEANBASE_SYSTEM_HTTP=meta-worker-failover make test-platform-oceanbase-cluster` 复用 Meta 扫描、ODP 和本轮独占业务源。两个单槽 Worker 使用正式 120 秒租约和 30 秒续租周期。先确认一个 Worker 领取、源查询等待，再在续租前停止 common.task_executions 的 Leader。单独记录选主、ODP 查询间断和数据库时钟下的租约变化。跨过初始到期点后必须仍由原实例、原尝试和原租约持有，放行后只允许一次完成。再由 Gateway 提交一次独立扫描验证恢复后的领取。比对两个执行的事件、终态、源查询次数及业务读回，禁止把观测中断当成租约到期。ODP、应用和两个 Worker 均须保持原进程。若原任务按期失效，只在确认单次领取、实际截止时间和明确的过期错误码后，继续独立核对新任务能否执行。新任务成功也必须保留原任务失败和整轮非零退出。

`ADDP_TEST_OCEANBASE_SYSTEM_HTTP=manager-search make test-platform-oceanbase-cluster` 在同一隔离场景正式准备 Manager 与 Security 空库并以各自运行账号启动。Meta 经 Gateway 提交一次 PostgreSQL 源扫描并将两张表投影到独占 Meilisearch 索引。另一名普通租户用户起初无法看到两张表，取得两笔精确读授权后实际翻页。撤销其中一笔授权后复用旧游标须返回 409，新查询只显示仍有授权的表，直接读取索引确认两条物理文档和原序号均保留。证据包含各模块数据库版本、固定制品、源扫描、索引内容、授权结果及隔离资源清理。System 在 OceanBase 的源授权迁移中使用字节相等校验路径节点类型，避免 JSON 字符串与存储过程局部变量的隐式排序规则冲突，并按 JSON 数组序号读取各段，确保授权指纹使用完整路径。旧触发器在新触发器装妥并核验后退役。

System 主体授权锁阶段只安装 `principals` 和主体锁相关 DDL。固定 Go Linux 构建镜像编译启用 CGO 的测试程序，程序从首节点直连三台 OBServer，仅使用本轮 `system` 库的读写账号。`system-iam-principal-locks.log` 保存 `TestOceanBasePrincipalAuthorizationLocks` 中通过正式仓储或数据库触发器执行的撤权验证，核对并行授权读、撤权等待、无关主体写入和提交后的版本。

主体锁通过后，门禁撤销该阶段的账号并重建本轮空 `system` 库。部署账号渲染并安装租户角色撤权所需的前置 DDL，录入独占夹具。`system-iam-tenant-revocation.log` 记录正式撤权 owner 的超权拒绝、降回只读后续办、跨节点撤权与回滚。门禁还要求 OAuth 读取与撤权、OAuth 陈旧授权快照拒绝、租户初始化与管理员保护、成员与主体生命周期四个子例分别通过。

正式数据库安装阶段使用同一 System 安装与版本核验实现，每种模式重新创建本轮空 `system` 库并使用独立的部署与运行账号。`system-installation-clean.log` 保存首装与重复准备。`system-installation-resume.log` 保存 IAM 修订提交因受控错误中断、运行账号拒绝待安装修订、OAuth 种子事务回滚以及续办与重复准备。续办时还在源授权修订提交前中断，要求运行账号因该修订未完成而拒绝启动，并从新旧动作约束共存的状态恢复。两种模式核对完成修订、旧约束退役、创建人来源与动作的完整复合唯一索引、写入审批权限未默认绑定角色及运行账号不能建表。System HTTP 启动和整站业务沿各自验收入口验证。

原生物理恢复是显式可选的独占三节点演练，见[备份恢复与搜索迁移](../../../scripts/infra/docs/备份恢复与搜索迁移.md#oceanbase-独占三节点原生恢复演练)。普通 PR 只验证编排、错误拒绝和归属清理。实库必须单列实际产品提交、制品、三节点证据和清理结果。

**全量部署停启对照。** 在已具备 OceanBase 独立选型的版本，使用同一干净 Git 检出、正式 `full` 发布清单、外置 ODP 和已授权的独占部署。首装后运行正式健康检查并等待 Worker 注册，再执行第一条取证命令。由部署操作者在获准的窗口执行 `scripts/prod/stop.sh`、不带部署和引导凭据的 `scripts/prod/start.sh` 及 `scripts/prod/health-check.sh`，就绪后执行第二条。两次使用同一绝对目录，首次必须不存在。

```bash
ADDP_TEST_OCEANBASE_RELEASE_PHASE=installed ADDP_TEST_OCEANBASE_EVIDENCE=/绝对路径/新证据目录 make test-platform-oceanbase-cluster
ADDP_TEST_OCEANBASE_RELEASE_PHASE=restarted ADDP_TEST_OCEANBASE_EVIDENCE=/绝对路径/新证据目录 make test-platform-oceanbase-cluster
```

这两个阶段只读取既有发布和容器，跳过集群创建与清理。核对镜像 ID、数据库进程的统一连接配置和运行身份，经 Agent 容器内正式 Common 客户端抽查 MySQL 模式、强读、READ COMMITTED、部署时区和 utf8mb4，核对 22 个逻辑库的已提交修订及列、索引摘要。按写入租约的会话时区判断到期，恰好到期即失效。要求独占部署的 5 个 Worker 与有效注册逐一对应，不允许其他主机的旧注册仍然有效。两份 JSON 只记录脱敏结果，重启后要求平台和 Runtime 容器、Worker 注册换代，发布清单、连接目标摘要和库结构保持不变。此处不验证外置集群物理身份或每个应用会话，不能替代正式健康检查。

`make test-platform-oceanbase-cluster-runner` 随平台一致性核对编排和失败时的归属清理。原 OceanBase Business 源端及 Hosted 消费门禁沿已有入口运行。

仅调整 OceanBase 集群和本机 VM 验收脚本、对应单测及配套 CI 说明时，Platform 通过构建登记步骤调用 `make test-changed`，执行空白与文档检查、Python 和构建登记、集群编排及已登记的 VM 单测。新增 VM 测试入口必须能还原为原 Makefile，其他共享改动按正常依赖选路。集群脚本变动保留 Common OceanBase Provider 实库检查。上述检查不能证明本机三节点或 Hosted 验收通过。平台预检范围不覆盖 Go、Runtime、前端和镜像各自的输入判断。
