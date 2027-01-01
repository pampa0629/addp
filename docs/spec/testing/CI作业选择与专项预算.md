# CI 作业选择与专项预算

<a id="按作业输入选路"></a>[返回 CI 与交付规范的作业选路](CI与交付规范.md#按作业输入选路) · [实库选路](#实库作业与输入) · [macOS 巡检](#辅助-macos-定时巡检) · [OceanBase 三节点](#oceanbase-平台库候选三节点实库门禁)

## Workflow 的职责与变更闭包

变更模块、依赖、门禁、构建或 suite 时，沿 **Owner 断言与安全 → 根 Make → 影响选择或 suite 登记 → workflow 与报告 → 规范和模块文档** 核对。`make test-platform` 验登记，自动发现项不另建清单。拒绝永久排队、始终跳过或连接开发环境的占位作业。

触发、Runner、工具链、预算、并发和证据见[CI 总则](CI与交付规范.md#适用范围与判定原则)。业务 SQL、夹具、启停与清理由 Owner 的 Make 入口负责。按[测试分层](../addp测试与验收规范.md#二测试分层)记录实际范围，T3 注明入口、身份和版本，T4 单列 Hosted。

| 登记对象 | 必查条件 |
| --- | --- |
| [T2 声明](T0-T3测试规范.md#t2) | `ADDP_T2_SERVICES` 贯通根 Make、`test-integration` 串行聚合、共享影响选择与带摘要 Job。核实际 Service、固定 tag 和 sha256，不按数据库类型另设分支。`ADDP_T2_OWNED_SERVICES` 核项目、卷、孤儿容器、临时 PostgreSQL 库名与清理归属。`ADDP_T2_HOSTED_ONLY` 与 `ADDP_T2_OWNER_MANAGED` 禁由普通 workflow 或聚合入口越权调用。 |
| 镜像 | `ADDP_T2_INPUT_FILES` 中的 Dockerfile 同时覆盖其专用 `.dockerignore`，按 Docker 优先级判定。前端镜像登记测试查 `scripts/build/build-images.sh` 和 `scripts/build/push-images.sh`。`make test-compose-release` 验发布清单与 `scripts/prod/release-images.py`。Ontology 部署实库仍跟踪发布输入。 |
| T5 | 声明 `workflow_job` 时统一检查只经 `test-release` 分发、证据在仓外且使用共享摘要。 |

### 实库作业与输入

通用基线、前后端跨界及 MySQL 导入关系按[Release 与实库](CI与交付规范.md#release-与实库)。PR、push 和有基线的定时按实际输入选路，首次无基线定时、手工全量和适用的发布标签保留完整覆盖。混合改动逐项累加。

| 作业 | 申请 Runner 前核对 |
| --- | --- |
| Common MySQL、RustFS | 查各自登记、Make、专用与共享工作流。`ADDP_T2_EXECUTION_INPUT_FILES` 仅补本作业跨模块编译和夹具。仅计直接测试包的 `*_test.go`，不扩散依赖包测试或 Common 独立命令。共享运行代码、模块依赖与门禁公共输入仍计。RustFS 保留对象存储、持久化、导出、Notebook 和后端消费。 |
| MySQL 子项 | 同次生成 16 项适用清单，非空才开一个 Job 逐项执行原 Make。独占 Compose、System、Manager、Model 指标和四个保护 Owner 按实际消费归项。System 启动与 Source Grant 分查编译、隔离服务、迁移和验收脚本。 |
| Spark、DuckDB | 暂存发布与原生联邦分查输入、workflow 和 Make。文档断言迁入前置目标后仍查原调用方。联邦保留隔离 Compose、原生探针、权限和结果。DuckDB 须同时命中引擎范围与扫描器输入。 |
| OceanBase、Doris、openGauss、GaussDB | 查 Go 测试包依赖、锁、实际编译的翻译和外部夹具。OceanBase 保护读取经 `dbbridge` 编译共享插件。GaussDB 只读 `test-common-gaussdb` 核官方介质与一次性夹具，命中跑双架构。 |
| NFS | `make test-common-nfs-unit` 仅确定性。`make test-common-nfs-publication` 为独占 Hosted Linux amd64 原生 export T2，声明 `ADDP_T2_HOSTED_ONLY`，`ADDP_T2_NATIVE_LIFECYCLE` 指向已登记的真实生命周期源码。禁入普通集成，拒 Skip，留实跑摘要和原证据。准备状态未知保留业务残留报告，夹具销毁另记，不证明授权或 T4。 |

**主线复用。** 按[同树取证](CI与交付规范.md#主线复用-pr-证据)一次查询，除总规范的 IAM、MySQL 外，独立实库覆盖 Spark 暂存发布与原生联邦、HDFS、Redis 键和核心缓存、TiDB、Neo4j、FalkorDB、Manager MongoDB、RustFS（含 Notebook）、Monitor Trace（含 Python 准备及隔离生命周期）、openGauss、Doris 与 ClickHouse 定点数、OceanBase、Monitor Redis 数据源、NFS 完整文件发布、Business Redis、Monitor MinIO 观测。后三项另验全部准备、摘要及适用的证据上传。仅抵扣本次主线命中的对应作业。

### Monitor 与缓存夹具

- **指标矩阵**　11 项中，节点恢复和目录发布在 Go 编译前转入 Python、Compose 与真实容器，按 `ADDP_T2_CASE_INPUT_FILES` 选。其余九项查 Monitor 和门禁输入。Gateway 只编译 `internal/metricscontrol` 及依赖，登记模块依赖文件、控制面与配置包，路由发现及代理连接归 Gateway。CDC 动态准入和 Gateway 控制面均消费共享 Go 翻译。`common/engine/plugins/`、`common/format/plugins/` 仅按显式登记触发，共享接口照常选择。手工全量或首次无定时基线时选全部 11 项。仅选路成功、明确未选且矩阵跳过才免汇总 Runner，缺输出或矩阵异常阻断。
- **采集**　Redis 查自身编译、Redis／Valkey 夹具、生命周期及工作流。数据库和 MinIO 分查登记与共享依赖，MinIO 保留 Business 触发。两个观测 Redis 实例共用固定摘要镜像，Valkey 另取，准备失败停止。
- **翻译例外**　声明受测引擎的原生和 Monitor 指标门禁，仅在 Common 两份现有 TOML 只新增其他引擎的 `engine.<引擎>.<消息>` 普通字符串时，可沿用 Go workspace 编译结果。跨组件实源由 Release/T2 全量验。涉及当前引擎、认证、其他域、修改删除或解析不明仍按原规则。
- **键与缓存**　分查产品包、模块依赖、服务与夹具。原生键在 Meta 只测 `internal/scanruntime`，用 `GOWORK=off go list -deps -test ./internal/scanruntime` 核依赖。核心缓存验 Meta 服务执行锁，使用固定提交的身份夹具与仓内补丁。当前分支 Online 命令另做直接测试和 Hosted 验收。
- **镜像准备**　Common、Business 单 Redis、核心缓存及 Inference PostgreSQL 按 Compose 固定来源和摘要只拉缺失镜像，启动禁隐式拉取。仅 `toomanyrequests: Rate exceeded` 或 `toomanyrequests: Data limit exceeded` 保留首错，错开 5～14 秒再拉取一次。Common 和 Business 的单服务 `redis`、核心缓存的 `redis-infra`、Monitor 观察夹具共用同一摘要的 `redis` 与 `redis-infra`、Inference 的 `postgres` 仅在末行明确限流时，利用这次机会改用 Docker Hub 官方 Redis 7.2.13 或 PostgreSQL 15。切换前后核对来源、版本和固定索引摘要，启动沿用准备成功的引用。Monitor 只拉一次 Redis 镜像，Valkey 单独准备，其他服务沿用各自原来源。其余错误或再失败即停，初始化和断言不重试，原时限与清理不变。核心缓存逐服务准备、分阶段创建，单验切换只准备该阶段。

## 辅助 macOS 定时巡检

`make local-ci` 只在独立干净的 macOS `main` 检出复用 T0–T3，不能抵扣 GitHub 必需检查，不执行 T4/T5。日志、成功 SHA 和锁存 Git 内部状态目录，不记录令牌或可复用凭据。

| 项目 | 约束 |
| --- | --- |
| 同步 | 拒绝已跟踪或未跟踪改动，只 fetch 并快进 `origin/main`，禁 reset、clean。默认增量。`--full` 和 `--no-fetch` 独立，可组合 `make local-ci LOCAL_CI_ARGS="--no-fetch --full"`。`--check-only` 单用。日志和 `latest-summary.txt` 分列 `scope`、`remote_sync`。 |
| 基线 | 首轮完整确定性和登记集成，此后以上次成功 SHA 为 `BASE_REF` 跑 `make test-changed`。每个新 SHA 另跑 `make build BUILD_ARGS=--force` 验 Linux 全部二进制。失败不推进，下轮重试同提交。 |
| 项目 | 持久设施只启停 `addp-infra`，禁删卷、全局 prune 或操作其他项目。PG 只用 `addp_test`、`addp_iam_test`，集成串行。 |
| 临时库 | `addp-local-macos-ci` 独占无卷 MySQL 8（`127.0.0.1:13306`）与固定摘要 OceanBase CE 4.4.2 LTS（`127.0.0.1:12881`），确定性及编译前须健康，成败或中断均删除两服务。外层只传本地标记，`test-common-mysql-data-protection` 内生成连接，`common-oceanbase-gate.sh` 清除继承的 `ADDP_TEST_OCEANBASE_*` 后生成 `addp_oceanbase_disposable` 参数。不经根 .env，不传其他 Owner，不接 Business 或生产。 |

## OceanBase 平台库候选三节点实库门禁

[安装与事务](#安装与事务) · [授权与切主](#授权与切主) · [扫描与表组](#扫描与表组) · [搜索与全库](#搜索与全库) · [全量停启](#全量停启) · [本机 VM](CI与交付规范.md#本机-oceanbase-三节点备用验收)

**执行入口。** 固定 `ADDP_INFRA_DATABASE_PROVIDER=oceanbase`。System、Gateway、离线引导共用 MySQL 协议参数，服务端须为 OceanBase。获准后在独占环境手工运行 `make test-platform-oceanbase-cluster`，下文按 `ADDP_TEST_OCEANBASE_SYSTEM_HTTP` 值选择模式，例如 `ADDP_TEST_OCEANBASE_SYSTEM_HTTP=meta-scan make test-platform-oceanbase-cluster`。Business 源端与 Hosted 消费另验。

**Common/Meta 自动门禁。** Common 执行领取、Meta 目录扫描或三节点编排输入发生变化时，Release/T2 选择器会选中 `common-oceanbase-cluster`。该门禁只接受带 `self-hosted`、`linux`、`oceanbase-3node` 标签的专用 Runner，连续启动两套独立三节点集群，分别用 401 和 1601 条目录数据运行 `TestCatalogFeedConcurrentAppend`，归档每个数据量的批次数、总耗时、锁顺序、完成结果和清理状态。普通 GitHub 托管 Runner 不具备现有三节点资源规格，不能作为替代环境。Runner 未注册时门禁保持待运行，不能把选择结果改成跳过或把单节点 Provider 结果冒充三节点结果。

- 固定 CE 4.4.2 LTS 镜像，obshell 在同一 Docker 内网初始化三区三节点，每 OBServer 限 12 GiB，每区一个 5 GiB 租户单元。节点一次性创建，客户端在节点内连回环，不发布宿主端口。独占 MySQL 兼容租户核分区、全局唯一索引副本与跨节点读写。证据存指定私有临时目录，按本轮 ID 与标签清理。缺子例或仅 SKIP 均不通过。
- 先跑 `make test-platform-oceanbase-cluster-runner` 验阶段顺序、凭据、缺结果拒绝及清理。仅集群／VM 脚本、单测和配套 CI 说明变化时，Platform 构建登记调用 `make test-changed` 核空白、文档、Python 与构建登记、集群编排及登记的 VM 测试。新增 VM 入口须能还原原 Makefile。集群脚本仍触发 Common Provider 实库，其他作业独立选路。
- 离线 Go 只验目录读取和漂移拒绝、SQLite 双连接分页与事务传播、驱动取消／断连／会话初始化及资源收支。Quality 接管清旧授权、留身份血缘、拒旧租约且问题只写一次，Transfer 有界任务可能已外写时只许失败收敛，IAM 版本变化影响旧快照。分布式事务、计划、选主、真实签发和 Gateway 均需另验。

### 安装与事务

部署身份建表，运行身份仅操作数据。停节点前完成以下核验，分阶段保留 `common-*.log` 和 `claim.log`。

| 证据 | 通过判据 |
| --- | --- |
| `common-pending.log`、`common-ready.log`、`common-discovery.log` | 空库在事件表 DDL 前中断，运行账号拒待安装版本。续办后核三节点完成版本、可见表及建表拒绝。第二节点重复 `InitializeCommon`，对照四表的 `information_schema` 与 GORM Migrator 列、生成表达式和有序索引。`MigrateMySQLVerified` 测试表新增列提交后中断，异节点续建复合唯一索引并与直建比较。同版移除索引须标 pending、拒运行，修复保原行。两个测试版本不代表产品历史版本。 |
| `common-ready.log` | 实测字符串比较、中文排序、JSON 类型、微秒精度、外键引用与并发删除四种提交组合。四分区表按每批 256 行写 8193 行，验末批、回滚空表、提交读回和排序分页。事件省略计数持久化空对象，拒显式 SQL NULL。 |
| `common-id-backfill.log` | 运行账号直连三节点并发写父执行、批量子执行与分批事件，各节点按 UUID 回读 GORM 主键及父子关系。表内唯一、值与实存一致，允许跳号，主动回滚无记录。 |
| `claim.log`、`source-plans.log` | `TestOceanBaseClaimSkipsLockedHead` 仅用任务表专户，从首节点网络空间直连两节点，一端锁队首，另一端领下一条。`query_results` 须通过，核授权过滤后的聚合、关联、窗口排名、JSON 字符串、continuous 缺键与 JSON null、按创建时间选最新根和同时间戳翻页。留队首、续页、过期恢复、授权计数与分页五份计划及 1／128 项资源计划。核索引列序，不固定优化器扫描方式。 |
| `transaction-recovery.log` | 事件与状态写后回滚、提交前后丢响应、死锁和锁等待超时。命名锁持有者断连后接任者取得互斥权且只生效一笔。ODP 故障另核原池、锁交接、执行资源及切主首次读。 |

**与原生 MySQL 对照。** 原生 MySQL 的 `platform-execution` 和 OceanBase 的 `common-ready.log` 均须有下列实测。OceanBase 用 Common 运行身份跨 OBServer 读写。

- 领取、续租、完成各测回滚与提交。外层事务结束时注入相同回执丢失，释放写连接，另一连接读执行、租约、授权引用和事件。客户端注入不证明网络中断或切主。
- `read_consistency` 验事务内领取、事件和新记录一并可见，回滚全无。短只读快照维持分页、总数、统计、事件原视图，结束后重读及默认读已提交事务内再查均见对端进度。System 撤销租户角色同样区分观察快照与提交后角色、主体版本。
- `execution_resources` 限单连接。结果集未读完时领取须等到池内超时。释放后跑两组各八轮领取、续租、完成回滚、正式完成与旧租约拒绝。每轮仅一对开始和完成事件，连接归还、组内会话编号稳定。离线只模拟组间断连和短暂不可用。

**表布局。** 同租户分别建行存、列存和行列混存四分区表。回读定义，跨节点执行相同写入、回滚、提交，核精确小数聚合、排序分页和点查。仅对独占租户执行一次 `ALTER SYSTEM MAJOR FREEZE`，新版本须高于写后基准、完成版本追平且无错。合并及故障选主后分别复核可见结果，不推断实际扫描路径或性能。

### 授权与切主

**System 先分阶段核库。** 主体锁后撤销阶段账号，各阶段和安装模式重建本轮空 `system` 库，部署与运行账号分离。

| 日志 | 独有断言 |
| --- | --- |
| `system-iam-principal-locks.log` | 仅安装 `principals` 及主体锁 DDL。固定 Linux Go 镜像启用 CGO，从首节点以本库读写账号直连三节点。`TestOceanBasePrincipalAuthorizationLocks` 经正式仓储或触发器核并行读、撤权等待、无关主体写与提交后版本。 |
| `system-iam-tenant-revocation.log` | 部署账号安装前置 DDL 和独占夹具。验正式撤权 Owner 超权拒绝、降只读后续办、跨节点撤权与回滚。OAuth 读与撤权、陈旧快照拒绝、租户初始化与管理员保护、成员与主体生命周期分别通过。`revocation_commit_recovery` 核三节点角色、主体版本、租户代次、重复撤权与最后管理员保护。 |
| `system-installation-upgrade.log`、`system-installation-iam-upgrade.log` | 在源码构建模式设置 `ADDP_TEST_OCEANBASE_IAM49_DIR` 指向干净的 `d2905fe0812dbcd83338799d4f8c55d21aaecc72` 检出。用旧版本创建两个租户，以新版本在 IAM 完成修订前中断。三个节点均须拒绝 49/51，Knowledge 和提示分割权限目录回滚。续办和重复安装后核 51/0、三项提示分割权限的精确角色绑定、原管理员、禁用且无密钥的客户端、两项运行授权、无默认库授权及直写拒绝。随后重新建库跑 clean 和 resume。 |
| `system-installation-clean.log` | 首装和重复准备，核身份生成列与摘要、并发创建、重复授权、事务回滚。 |
| `system-installation-resume.log` | IAM 提交中断后拒待安装、OAuth 种子事务回滚、续办并重复准备。源授权修订提交前中断须拒启，从新旧动作约束共存状态恢复。 |

clean 与 resume 共用正式安装及版本核验，查注册目录、外键拒绝、完成修订、旧约束退役、创建人来源与动作的完整复合唯一索引、写入审批权限未默认绑角色及运行账号不能建表。OceanBase 路径节点类型用字节相等避免排序规则冲突，按 JSON 数组序号读全路径计算授权指纹，先装验新触发器再退旧。

**HTTP 与故障模式。** 复用续办后的租户和标准构建，System、Gateway、Redis 在隔离网运行。Gateway 以独立运行账号和正式声明注册 ingress。短期数据库身份经正式 TTY 引导三员，删除该身份后经 Gateway 建普通 User、租户和首任管理员。留状态码、身份与授权版本，阶段结束清临时凭据。

- `1` 用同一 OAuth 令牌读 `GET /api/v1/system/engine-types`，撤权前 200，提交后立即 401。迁移主体与 OAuth 设备授权表日志流到另一副本，前后核 Leader 及两应用容器 ID、PID、启动时间和重启数。原有效期内旧令牌经同一 Gateway 仍 401。同用户重新设备授权，核新版本、已撤权限和首任管理员角色，原接口 403、授权上下文 200。再独立停索引主节点。
- `failover` 固定存活 SQL 入口，必要时先移走 IAM Leader 并回读。两路探针就绪再停 IAM Leader 所在 OBServer。每 500 ms 目标间隔读同主体已撤与有效令牌的授权上下文。旧令牌成功或重定向即失败，超时与不可用另计。留停止确认前发出的请求。确认后首次连续三次有效读且旧令牌连续 401，取首个有效响应为恢复点。宿主单调时间记录停止命令、停止确认、新 Leader 和恢复。覆盖重新发证与权限复核，应用身份和重启数不变。仅停一节点，余节点验索引写读及唯一约束。
- `odp-failover` 固定 ODP 镜像，System、Gateway、离线引导经 MySQL 配置接代理。`proxy_id=1`、`client_session_id_version=2`，关闭 `enable_single_leader_node_routing` 以支持 Gateway 会话命名锁。从会话视图核实待停 IAM Leader 承载 System 代理会话，停后核存活节点代理会话、OAuth、重新发证及三个进程启动时间。只验后端节点故障，未验代理或宿主停机。
- `http-odp-pool.log` 在同一 Common 进程和池内跑上述两组资源测试。首组完成才注入 IAM 故障，Gateway 恢复并确认新 Leader 后先读回首组末笔终态，再拒旧租约、执行次组。组间允许换连接，不能由 System 会话推断 Common 已断连，未测内存走势或长期容量。

**默认索引故障。** 原全局唯一索引 Leader 持有含更新与插入的 60 秒未提交事务，对端只见已提交值。停主后客户端异常退出，主表和全局索引只见原值。默认会话在同分区同索引写未占用键，跨节点确认。新主单次插入复用原主键与唯一键，独立连接观察 90 秒覆盖原事务与清理，不改应用配置，报错即败不重放。`inflight-timing.tsv` 留停止、选主、回读、新键写入与确认、原键应答的单调时间。`inflight-write.tsv` 与 `inflight-defaults.tsv` 分记实用及默认预算。

### 扫描与表组

`meta-scan` 用同版三项 HTTP 服务、Worker 和 ODP。正式 `meta prepare-database` 核空库和四条就绪修订。独立运行账号启动 Meta Backend 与单槽 Worker。租户用户经 TOTP 与角色指派获扫描、源管理权限，通过 Gateway 登记隔离 PostgreSQL 并提交一次 basic 扫描。短锁源表核 Common 租约与 `started`，放行后核唯一执行、终态、`completed`、Schema、表身份、深度和 System 经 Gateway 返回的同一 DataItem 授权事实。原生 MySQL 对照走 `platform-meta-scan`。

**盘点锁。** 完成扫描、停止本轮 Meta 后，`TestCatalogFeedConcurrentAppend/inventory` 用原运行身份直连三节点。同租户两目录默认各 1,601 项（`ADDP_TEST_CATALOG_FEED_SIZE` 可选 401、1601、3201），每次清理单事务，SQL 每批最多 800 项，Manager 单个删除操作最多 100 项。

1. 分别持授权版本行、Catalog 序号行或整笔未提交清理，另一目录须等对应租户行并超时。OceanBase 暂存全部删除后依次锁授权版本与序号，在相应锁定读返回 1205，尚未更新数据项。批量锁读和更新单语句 30 秒，保留调用方截止与更短测试锁等待。PostgreSQL、MySQL 独占安装门禁在首次更新进入触发器处超时。
2. 第三端核回滚无版本、序号、缺失事件和索引删除残留。反序取锁只许一笔死锁回滚。两并发调用重做失败范围均成功，每项只一条缺失记录。另两目录在首次租户锁前会合并发提交，各占连续序号段，两计数按实际变更推进。
3. `meta-inventory-locks.log` 记显式锁读（仅 OceanBase）、首次更新及首次更新返回至提交响应耗时。客户端计时含通信，不能代表内部持锁时间或多 Worker 吞吐。

**可选表组对照。** 仅在 `meta-scan` 用同提交、镜像及配额分别从独占空集群开始。`ADDP_TEST_OCEANBASE_META_LAYOUT` 未设沿原流程。

- `ADDP_TEST_OCEANBASE_META_LAYOUT=baseline`（`baseline` 组）保留默认布局，四表 Leader 须分布多节点。`grouped` 在正式安装后、Meta 启动前由夹具把 `meta_item`、`authorization_basis_revisions`、`data_item_changes`、`catalog_feed_position` 加入一个 `SHARDING='NONE'` 表组，独占租户管理员调用一次 `DBMS_BALANCE.TRIGGER_PARTITION_BALANCE()`。部署脚本及运行账号不变。核四表五索引三区完整副本、唯一 Leader，实验组须同节点。盘点前后留 tablet、日志流、节点，禁仅凭表组名推断。
- 一个写连接直连数据项 Leader，另一个连其他节点，第三节点复核。以末轮整批 INSERT 分隔早期回滚与重做。按写入节点分别核对单笔事务的全部更新批次，含尾批。`meta-layout.json` 对照末轮不同目录的租户行等待、首次更新至提交响应（两段相加）、两事务中 800 行整批 UPDATE 的 `RPC_COUNT`、耗时和重试。整批指标排除不足 800 行的尾批和触发器内层重复计数，不导出原始 SQL。缺审计、事务或节点不符、布局漂移即拒。核产品、SQL 标识、节点负载和清理，分报本地与远端，不以整轮或单样本推断稳定收益。

**`meta-worker-failover`。** 复用扫描和独占源，两个单槽 Worker，租约 120 秒、续租 30 秒。确认一个领取且源查询等待，在续租前停 `common.task_executions` Leader。分记选主、ODP 查询中断、数据库时钟下的租约。跨初始到期点须仍为原实例、尝试、租约，放行仅完成一次。经 Gateway 另交一次扫描，对照事件、终态、查询次数和业务读回。代理、应用及 Worker 保持原进程。观测中断不推定过期。原任务失效时仅确认单次领取、实际截止及明确过期码后才继续核新任务，后者成功仍保留原失败与整轮非零退出。

### 搜索与全库

`manager-search` 单验 Manager 大字段和整体替换。正式准备 Manager、Security 空库并以各自运行账号启动。经 Gateway 扫一次 PostgreSQL 源，两表投影至独占 Meilisearch。另一普通租户用户初始不可见，获两笔精确读授权后翻页。撤一笔后旧游标 409，新查询仅见仍获授权的表，直读索引两物理文档及原序号均在。留数据库版本、制品、扫描、索引、授权与隔离清理证据。

`ADDP_TEST_OCEANBASE_SYSTEM_HTTP=all-owners make test-platform-oceanbase-cluster` 要求同提交同架构的 `full` 正式制品。核 `dist/compose-release/manifest.json` 中提交、选型和不可变镜像 ID。只用隔离网和本地已加载镜像。

1. 复用空库安装与中断续办后的 Common、System，其他 20 库须空。按正式顺序经 ODP 执行 Go 和 Python 安装两轮。Agent、Copilot 各用仅持运行凭据的进程验空库拒启、首装写入、重复安装后读回。
2. 两轮均以运行身份经 ODP 核各库版本非零、无 pending、建表拒绝（1142）。三节点比版本、列、索引、触发器（表、顺序、定义者）及存储过程无漂移。仅独占 Agent 库篡改并恢复迁移摘要，启动与安装均须拒错误历史。
3. 11 模块的 15 个 `TestInstalled` 用例经 ODP 运行身份逐项执行，缺失、跳过或失败均拒，记 `domain-results.txt`。预编译按用例名提供 `.test`。Service 验目录与 `TestInstalledPeriodicTakeover`，两实例可见同笔受保护读取，持锁连接断开后另一实例从已提交进度接管，旧写入者不得覆盖。再验 System／Gateway HTTP，未证明其余服务已启动或整站重启。

### 全量停启

原生物理恢复是显式可选的独占三节点演练，见[备份恢复与搜索迁移](../../../scripts/infra/docs/备份恢复与搜索迁移.md#oceanbase-独占三节点原生恢复演练)。普通 PR 只验证编排、错误拒绝和归属清理。实库必须单列实际产品提交、制品、三节点证据和清理结果。

**全量部署停启对照。** 在已具备 OceanBase 独立选型的版本，使用同一干净 Git 检出、正式 `full` 发布清单、外置 ODP 和已授权的独占部署。首装后运行正式健康检查并等待 Worker 注册，再执行第一条取证命令。由部署操作者在获准的窗口执行 `scripts/prod/stop.sh`、不带部署和引导凭据的 `scripts/prod/start.sh` 及 `scripts/prod/health-check.sh`，就绪后执行第二条。两次使用同一绝对目录，首次必须不存在。

```bash
ADDP_TEST_OCEANBASE_RELEASE_PHASE=installed ADDP_TEST_OCEANBASE_EVIDENCE=/绝对路径/新证据目录 make test-platform-oceanbase-cluster
ADDP_TEST_OCEANBASE_RELEASE_PHASE=restarted ADDP_TEST_OCEANBASE_EVIDENCE=/绝对路径/新证据目录 make test-platform-oceanbase-cluster
```

这两个阶段只读取既有发布和容器，跳过集群创建与清理。核对镜像 ID、数据库进程的统一连接配置和运行身份，经 Agent 容器内正式 Common 客户端抽查 MySQL 模式、强读、READ COMMITTED、部署时区和 utf8mb4，核对 22 个逻辑库的已提交修订及列、索引摘要。按写入租约的会话时区判断到期，恰好到期即失效。要求独占部署的 5 个 Worker 与有效注册逐一对应，不允许其他主机的旧注册仍然有效。两份 JSON 只记录脱敏结果，重启后要求平台和 Runtime 容器、Worker 注册换代，发布清单、连接目标摘要和库结构保持不变。此处不验证外置集群物理身份或每个应用会话，不能替代正式健康检查。
