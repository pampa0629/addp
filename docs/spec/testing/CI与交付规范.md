# ADDP CI 与交付规范

[返回测试与验收总入口](../addp测试与验收规范.md)

## 适用范围与判定原则

本规范只描述 CI 编排、变更选路、作业登记、预算、证据复用和交付门禁。业务断言、数据库夹具、启停与清理由对应测试入口维护。文档、确定性本地检查、CI、T2/T4/T5 和产品发布分别认定，任一层的通过不能代替另一层。

选路以实际消费者和直接读取关系为准。`selected:false` 表示已完成选择并明确不适用。选择失败、结果缺失、状态未知、取消、排队未运行和仅有聚合摘要都不能算通过。没有可靠比较基线时恢复完整范围。

同一提交、同一环境、同一命令和同一源码树的成功证据可以复用一次。复用必须保留来源作业、提交、双亲、Runner、工具链、步骤和摘要。取证不完整、命令不同、环境不同或中间有失败时继续运行原门禁。

## CI 编排与登记

### 发布、路径选择与调度

Platform CI 接收 PR、主线推送、定时和手工事件。Release/T2、Online T4、发布认证、容量验收和 Hosted 场景沿各自入口运行。PR 合成提交以第一父提交为比较基线，主线推送比较事件提供的前后提交，有效基线定时任务按累计差异选择。缺失双亲、Git 失败或差异无法解析时阻断选路。

统一选路流程如下。

1. 读取完整 Git 差异，并保留重命名前后的路径。
2. 解析登记文件、Make 目标、工作流消费者和直接导入关系。
3. 先生成模块、镜像、Runtime、Go workspace、前端和 Release/T2 的选择结果，再申请 Runner。
4. 选择成功后只展开命中的矩阵。选择失败或输出缺失时阻断上游作业。
5. 记录命中的输入、跳过原因、命令、终态、清理结果和证据链接。

| 变更类型 | 最小范围 | 仍需保留的边界 |
| --- | --- | --- |
| 纯文档 | Git 空白、仓库相对链接、Markdown 锚点和 Actions 证据链接 | 未登记规范、技术栈、格式能力或与代码混合时回到原门禁 |
| 模块后端 | 对应 Go workspace、Owner、迁移和实际数据库门禁 | 共享 Common、权限、API、签名、路由和响应契约按消费者扩散 |
| 前端或共享前端 | 真实消费者的前端登记、构建和浏览器入口 | 共享组件、翻译、路由和夹具变更按所有实际消费者扩散 |
| CI／Make／登记 | 直接登记测试、选择器、构建和工作流门禁 | 公共配置、命令分派、未知依赖或混合业务输入保留完整范围 |
| Online／Runtime | 实际 Make 子目标、夹具和分派器读取关系 | Hosted、T4 和产品服务必须沿各自正式入口，不由 T0/T1 代替 |
| 镜像 | Dockerfile、专用 ignore、构建上下文和实际打包目录 | 版本、基础镜像、公共准备或镜像输出变化触发完整镜像组 |

`make test-changed` 与 Platform consistency 共用文档范围判定。`docs/plan/`、`docs/spec/testing/scenarios/`、`docs/spec/testing/evidence/` 和已登记的根或一级目录 `CLAUDE.md` 只触发文档检查。`docs/books/` 另按书稿入口验收。未登记 Markdown 沿实际消费者选路，不能仅按目录跳过。

常见独立入口的边界如下。

- `make test-platform-preflight` 只核 Python 登记、发布事务、构建登记和影响选择。完整范围在预检成功后再准备 Go、Node、Swagger 和前端依赖，运行 `make test-platform-checks`。
- `make test-platform` 先执行预检，再按同一顺序执行完整检查。预检失败时完整检查未运行，结果必须分开记录。
- `make test-build-registration` 只验证构建登记和镜像选择器。它不因自身变化扩展 System、Develop、Transfer 或全仓前端。
- `make test-frontend-ci-registration` 先生成受影响模块矩阵，再由各模块原有 Make 入口执行。空矩阵是明确跳过，登记失败会阻断矩阵。
- `make test-execution-online-ci-runner` 只覆盖确定性 Graph/Cleanup、准入、报告、恢复和登记。它不启动产品服务、数据库或 T4。直接读取、导入或执行观察器的文件仍需进入该作业。
- `compose-public-origin` 的命令声明不等于 Hosted 观察器已执行。公开入口、保护部署和真实业务验收仍沿正式 T4 入口。

特殊范围按真实消费者合并到同一选择规则，避免重复维护案例清单。各专用门禁的长期边界如下。

| 专用范围 | 直接消费和保留的边界 |
| --- | --- |
| Transfer CDC、GeoPython 栅格、Spark/HDFS、Iceberg | 分别读取自己的 Make 入口、脚本、夹具和权限清单。GeoPython 仍保留 GDAL 原生回归，Spark/HDFS 仍保留分布式消费和对象存储发布，Iceberg 仍保留专属申请人与审核人清单。 |
| 搜索与图引擎 | Catalog、Manager 搜索、Neo4j、FalkorDB 按各自登记的插件、协议和服务夹具选择，不因同一聚合摘要合并业务结论。 |
| 数据库与对象存储 | PostgreSQL、MySQL、OceanBase、TiDB、MongoDB、MinIO、RustFS 各自保留版本、Compose、凭据、卷和清理约束。RustFS 还覆盖原生 Provider、持久化、Notebook 和实际后端消费链。 |
| Kafka、ClickHouse、Oracle | 只由各自 Provider、Transfer 或 CDC 登记的输入触发。公共协议、依赖锁、Broker 或原生来源配置变化时保留真实门禁。 |
| NFS | `make test-common-nfs-unit` 是确定性检查，`make test-common-nfs-publication` 是独占 Hosted Linux amd64 原生 export T2。`ADDP_T2_HOSTED_ONLY`、`ADDP_T2_NATIVE_LIFECYCLE` 和 `ADDP_T2_INPUT_FILES` 必须与真实生命周期源码一致，NFS T2 不冒充 Docker 或 T4。 |
| Monitor 与 System Cleanup | Monitor 的 Redis、PostgreSQL、MinIO 和主机采集按各自输入选择。System Cleanup 的观察器、支持文件和机器契约必须通过 `ADDP_T2_INPUT_FILES` 登记，改名同步真实消费者。 |

权限、迁移、公共契约、API、签名、进度、诊断、共享代码和无法确认范围的改动保留直接门禁。纯翻译键只有在新增普通字段且所有实际消费者可静态确认时才使用文档或对应前端范围。

### 独立作业与构建登记

独立 Job 没有聚合依赖。登记必须同时给出实际入口、输入、环境、预算、命令和摘要字段。路径门禁核 `selected`、命令和终态。独立成功、聚合提前失败、文档跳过、取消和未运行分别记录。

| 作业或入口 | 最小验证边界 |
| --- | --- |
| `System Go CI runner`、`Transfer Go CI runner` | Ubuntu 24.04，20 分钟。分别使用模块 `go.mod`、Common 和标准入口。只证明 Go T1，不启动数据库、个人服务或 T4。 |
| `Frontend CI registration` | Ubuntu 24.04，10 分钟。先登记和选矩阵，再按模块 Make 入口执行。 |
| `Execution online CI runner` | 10 分钟。只证明确定性 Online 编排和登记，跳过必须输出 `selected:false`。 |
| `make test-platform-preflight` | Git、Bash、Make、Python。核登记、选择、发布事务和构建登记，不准备业务依赖。 |
| `make test-platform-checks` | 在预检成功后运行完整平台检查。包括共享前端、Go、Swagger、登记、构建和实际已选夹具。 |
| `make test-workflow-security` | 固定 zizmor 1.28.0，只扫描 `.github/workflows/release-and-t2-gates.yml`，禁止在线审计、自定义配置和忽略项。安装、收集、扫描失败都阻断。 |
| `make build-images` | 唯一产品镜像调度入口，最多两路。基础镜像预热、并发上限、失败汇总、日志隔离、中断进程和临时目录清理由入口负责。 |

平台来源和历史对象只作为完整检查的备用目录。取证必须保留当前文件与历史来源的哈希、锚点、算法对照和权限边界。来源缺失时告警并恢复完整历史，恢复失败停止检查。新增历史读取必须同步登记来源并用浅检出回放。

Manager Hosted Infra MinIO 缓存只接受精确命中。缓存键绑定 Linux amd64、缓存脚本、解析后的 MinIO 镜像、Compose 构建定义、Dockerfile、专用 ignore 文件以及被放行源码的 Git 跟踪文件和执行权限。新 Runner 必须热验 Compose 构建、Dockerfile RUN 和 Server/mc 二进制摘要。缺热验、归档损坏或构建失败均阻断，部署前删除转移归档。

### 作业预算与聚合复用

Platform CI 与 Release/T2 gates 常规夜间任务均在北京时间 01:17 从 `main` 触发，Online T4 在北京时间 00:07 独立调度。每个工作流以实际 `head_sha` 和步骤为准。失败或取消的定时轮次不推进成功基线，没有基线时恢复全量。发布、手工、必需状态、完整平台、镜像和 Hosted 不使用局部成功替代完整入口。

<a id="frontend-deterministic-job-budget"></a>

`frontend-deterministic` 预算包含准备、测试、构建和清理。预算与并行边界如下。

| 门禁 | 总预算 | 并行边界 |
| --- | ---: | --- |
| System `make test-system-frontend` | 20 分钟 | 两个 Worker，文件内顺序保持不变 |
| Monitor `make test-monitor-frontend` | 40 分钟 | 单 Worker |
| Console `make test-console-frontend` | 30 分钟 | 两个 Worker，`fullyParallel:false` |
| GeoPython `make test-geopython-workflow` | 60 分钟 | 四个隔离 pytest Worker，独立临时目录和端口 |
| Platform consistency | 60 分钟 | 包含冷 Swagger、完整门禁和清理 |

禁止删例、放宽期限或增加重试。Monitor、Console 的历史超时和取消只作为失败证据保留，不改变当前预算。历史代表性取消记录为 `40254270886`、`40254922673`、`40255039253`，它们不能被重解释为通过。

聚合只能复用同一 Make 依赖图中的公共目标。公共目标在同一进程执行一次，独立 Owner 仍必须可单独到达。不得跨运行缓存、按环境跳过、拼接多轮结果或用 `.PHONY`、`.NOTPARALLEL` 伪造执行依赖。登记负例只有在有效基线和真实依赖边均核对后才能移除。

主线单次合并推送复用 PR 证据时，要求同仓、同树、同双亲、同 Ubuntu 环境、同工具链、同命令和同一完整步骤成功。镜像复用还要核对累计清单、构建输入、Node/Go 版本、临时仓库和适用的 Jupyter 隔离。前端矩阵按模块逐项核对浏览器安装、构建、测试数量和成功摘要。任何证据缺失、重试不完整、提交树不一致或命令不同都回到原门禁。

### 按作业输入选路

选择器输出必须包含 `workflow`、`event`、`workflow_sha`、`run`、`attempt`、`job`、`gate`、`selected`、`job_status`、`gate_outcome` 和 `failure_stage`。未知值使用 JSON `null`。最终状态、步骤时间和无摘要取消从 Actions API 读取，T4 产品 SHA 从场景报告读取。日志不能输出令牌、签名地址或响应正文。

| 消费者 | 选择依据 | 不能被替代的门禁 |
| --- | --- | --- |
| Go workspace／T1 | 跟踪的 Go 模块、`go.mod`、Common、直接读取夹具 | 实库、T2、T4 仍独立选路 |
| 前端与浏览器 | 共享包、模块页面、翻译、夹具和 `test:e2e` 声明 | 浏览器门禁和构建分别取证 |
| Execution Online | Make 子目标、脚本导入、观察器和夹具 | 真实产品、数据库和 Hosted T4 |
| Release/T2 | `ADDP_T2_INPUT_FILES`、服务、Compose、迁移和门禁脚本 | Hosted-only、owner-managed 和发布认证按声明隔离 |
| 产品镜像 | Dockerfile、ignore、上下文、基础镜像和输出 | 镜像成功不证明业务或发布认证 |
| 格式与栅格 | 实际读取的格式规范、算子、GDAL 夹具和原生来源 | 独立格式、GDAL、Hosted 和页面验收分别记录 |
| Monitor／搜索／存储 | 各自登记的脚本、来源、Compose 和模块依赖 | 采集、页面、真实来源和权限验收不合并 |

常见窄选路可以减少重复 Runner，但必须满足两端路径均为普通文件、没有其他消费者、入口和命令未变。新增、删除、改名、共享夹具、公共配置、权限、迁移、API、签名或无法静态确认范围时恢复完整矩阵。选路脚本自身由其登记的预检和单测验证，业务文件仍由实际消费者验证。

构建与安全门禁中，`CLI product gate (macOS Keychain)` 和 `System IAM gate (PostgreSQL 15)` 是发布必需状态。正常选路明确不适用时才能在非发布轮次跳过。选路失败、缺失、取消、测试未执行或证据不足时不能报告成功。`make test-workflow-security` 命中 IAM、发布工作流或审计脚本时执行，失败阻断必需状态。

### Workflow 的职责与变更闭包

Workflow 负责触发、选路、Runner、工具链、独占 Service、标准入口、预算、并发和证据。业务 SQL、夹具、启停、清理和断言由 Make、Owner 或模块门禁负责。自动发现不重复建立手写清单，`make test-platform` 负责核登记。

一次变更涉及模块、门禁、依赖、构建或 suite 时必须闭合这条链路。

**Owner 断言与安全 → 根 Make → 发现／影响选择或 suite 登记 → workflow／报告 → 规范与模块文档**

| 层级 | 必须保持的契约 |
| --- | --- |
| T0 | 文档空白、链接、锚点和登记事实，纯文档不启动业务门禁 |
| T1 | 确定性单元、Go、Python、前端或 Online 编排，明确环境和命令 |
| T2 | 真实数据库、Provider、Compose、原生来源和独占资源，记录实际运行与清理 |
| T3 | 受控页面或浏览器证据，记录入口、身份、版本和覆盖范围 |
| T4 | Hosted 业务验收，必须使用正式身份、实际部署、真实权限和产品链路 |
| T5 | 发布、镜像、介质和认证，按发布入口和必需状态认定 |

永久排队、始终跳过、接开发环境的占位 workflow 不能交付。`ADDP_T2_SERVICES`、`ADDP_T2_OWNED_SERVICES`、`ADDP_T2_HOSTED_ONLY` 和 `ADDP_T2_OWNER_MANAGED` 必须同时登记根 Make、串行聚合、共享选路和带摘要 Job。Compose 项目、版本 tag/digest、卷、孤儿容器、PostgreSQL disposable 库名和清理归属必须一致。Hosted-only 和 owner-managed 不得被普通 workflow 或聚合入口越权调用。

前端登记、模块选择器、镜像选择器、Online 登记、构建登记和路径选择脚本的改动必须带对应预检与单测。只改独立选择分支且消费者和公共配置未变时可以缩小范围，混合改动、未知输入、命令分派或公共配置变化恢复完整检查。新增或扩大门禁时，在 PR 中写明实际输入、可捕获故障、与已有门禁的重叠和必须在合并前得到结果的原因。

### 辅助 macOS 定时巡检

`make local-ci` 只辅助复用 T0–T3，不能替代 required checks、T4 或 T5。巡检使用干净的独立 checkout，只 fetch/fast-forward，不 reset 或 clean。首轮跑完整确定性与已登记集成，后续以最近成功 SHA 调 `make test-changed`。每个新 SHA 都执行 `make build BUILD_ARGS=--force`，失败不推进基线。

| 范围 | 约束 |
| --- | --- |
| 参数 | `--full` 全量，`--no-fetch` 禁止 fetch/FF，`--check-only` 独立使用 |
| Infra | 只启停持久 `addp-infra`，不删卷、不全局 prune、不操作其他项目 |
| PostgreSQL | 仅 `addp_test` 和 `addp_iam_test`，集成测试串行 |
| MySQL | MySQL 8，无卷，`127.0.0.1:13306`，只在 `test-common-mysql-data-protection` 内生成连接 |
| OceanBase | 固定 CE 4.4.2 LTS digest，无卷，`127.0.0.1:12881`，清除继承环境变量，不读取根 `.env` |

日志、成功 SHA、锁和内部状态写入系统临时目录，不能进入仓库或泄露令牌和可复用凭据。

### OceanBase 平台库候选三节点实库门禁

`make test-platform-oceanbase-cluster` 使用现有固定 OceanBase CE 4.4.2 LTS 镜像，以 obshell 在同一 Docker 内部网络初始化三区三节点。每个 OBServer 配置 12 GiB 内存上限，每区分配一个 5 GiB 租户单元。各节点均一次性创建，客户端在对应节点内连接回环地址，不发布宿主端口。独占 MySQL 兼容租户验证表分区和全局唯一索引的实际副本、不同节点之间的读写、停止索引日志流主节点后的重新选主及跨节点读回。证据写入输出指定的私有临时目录，清理按本轮资源 ID 和标签核验。本门禁覆盖平台数据库候选能力，产品安装、模块迁移与真实业务流程沿各自入口验收。

默认切主场景在原索引 Leader 保持一笔 60 秒的未提交事务，包含更新和插入。对端先核实只见已提交值。停止 Leader 后，写客户端应异常退出，主表与全局索引都只能读到原值。先用默认会话预算在同一分区、同一全局索引写入未占用的新键，由另一节点确认。随后新主只提交一次复用原主键和唯一键的插入。为区分可读与可写，在独立测试连接给这笔写入 90 秒观察时间，覆盖原事务期限和清理时间。任何报错均失败，不重放。`inflight-timing.tsv` 记录停止、选主、读回、新键写入及跨节点确认、原键写入应答的单调时间，`inflight-write.tsv` 记录实际会话预算。默认会话参数保存在 `inflight-defaults.tsv`。该观察时间不影响应用配置。

Common 安装中断与续办分别从三个 OBServer 用运行身份检查版本及可见表。部署身份在第二个节点重复执行 `InitializeCommon`，按列定义、生成表达式和有序索引核对四张表的 `information_schema` 与 GORM Migrator 可读属性，并比较三节点结果。独立测试表通过 `MigrateMySQLVerified` 验升级，在新增列提交后中断、换节点续建复合唯一索引，再与直接建表比较。另在同版本移除测试索引，验证重新校验标记 pending、拒绝运行、修复后保留原行。这两版只属于测试表，不代表历史 Common 产品版本。原始结果见 `common-pending.log`、`common-ready.log` 和 `common-discovery.log`。Common Go T1 只以进程内目录数据验证 MySQL Migrator 读法和当前版本的漂移拒绝，不能代替多节点实测。

带 System 与 Gateway HTTP 链路的本机验收执行 `ADDP_TEST_OCEANBASE_SYSTEM_HTTP=1 make test-platform-oceanbase-cluster`。该阶段沿用中断续办后的三节点租户与标准构建入口。System、Gateway 和 Redis 仅在隔离网络运行。Gateway 使用独立运行账号和正式模块声明注册为 ingress。以独立短期数据库身份驱动正式 TTY 三员引导，删除该身份后经 Gateway 建立普通 User、租户和首任管理员。用同一 OAuth Token 经 Gateway 请求 `GET /api/v1/system/engine-types`，核对撤权前 200、提交后立即 401。同一用户重新签发的 OAuth Token 对该接口返回 403，其授权上下文仍返回 200。HTTP 证据记录响应状态、测试身份和授权版本，临时凭据随阶段清理。

HTTP 验收在撤权提交后，将 System 主体和 OAuth 设备授权表所在日志流切到另一副本。前后读回日志流 Leader 和两个应用的容器 ID、PID、启动时间及重启次数。切主后，经同一个 Gateway 用仍在原有效期内的令牌再次取得 401。再用同一用户重新走 OAuth 设备授权，核对新令牌的授权版本、已撤销权限和有效的首任管理员角色。随后继续原索引日志流停止主节点的独立验证。

故障切主执行 `ADDP_TEST_OCEANBASE_SYSTEM_HTTP=failover make test-platform-oceanbase-cluster`。应用持续连接同一存活 SQL 入口。如果 IAM Leader 初始位于该入口，先调整 Leader 并读回，待两个 Gateway 授权探针都就绪后，再停止承载 IAM Leader 的独占 OBServer，让剩余节点自动选主。两路探针目标间隔 500 ms，分别读取已撤权令牌和同一主体有效对照令牌的授权上下文。旧令牌获得成功或重定向响应时失败，超时与服务不可用另计。故障注入后，停止确认前发出的请求保留原记录。业务恢复取停止确认后第一组连续三次有效授权读取的首个响应，并同时要求旧令牌连续取得 401。使用宿主单调时钟报告发出停止命令、确认已停止、观察到新 Leader 与恢复读的相对时间。采样覆盖恢复后的重新发证和权限复核，应用身份与重启计数必须前后一致。此场景只停一个节点，并使用剩余节点执行原索引写入、读回及唯一约束检查。

Common 连接恢复在原生 MySQL `platform-execution` 与 OceanBase `common-ready.log` 中各核对领取、续租、完成三种操作的回滚与已提交两种结果。测试在最外层事务结束时注入相同的回执丢失错误，释放写连接，由另一连接读回执行、租约、授权引用和事件。OceanBase 读写连接分属两个 OBServer。System 的 `revocation_commit_recovery` 通过正式受控撤权过程验证三个节点的角色状态、主体授权版本和租户代次，以及重复撤权与最后管理员保护。此处注入发生在客户端事务边界，不证明实际网络中断或切主。

离线 Go 测试另核对 Quality 只读子任务接管后清除旧授权、保留身份血缘、拒绝旧租约且问题记录只写一次，Transfer 有界任务可能已有外部写入时只允许失败收敛，以及 IAM 授权版本变化对旧凭据快照的影响。离线夹具不代替实库过程、真实签发和 Gateway 验收。

同一集群在停止节点前先调用正式 Common 空库安装逻辑。在事件表 DDL 前触发可控中断，验证运行账号拒绝待安装版本，续办后核对完成版本、运行账号不能建表、事件接口省略计数时持久化空对象及显式 SQL NULL 拒绝。随后用 Common 运行账号直连三个不同的 OBServer，并发写入父执行、批量子执行和分批事件。各节点按执行 UUID 独立回读，逐条核对 GORM 回填的主键和父子关系，确认主动回滚的记录均不存在。主键只要求在各自表内唯一且与实存值一致，允许跳号。结果保存在 `common-id-backfill.log`。再使用仅限任务表的独立账号执行 `TestOceanBaseClaimSkipsLockedHead`。测试客户端从首节点网络命名空间直连两台 OBServer，分别持有队首锁和领取下一条待执行任务。`common-*.log` 和 `claim.log` 保存各阶段结果。

`ADDP_TEST_OCEANBASE_SYSTEM_HTTP=odp-failover make test-platform-oceanbase-cluster` 在隔离网络内启动固定镜像的 OceanBase Database Proxy。System、Gateway 和离线引导沿现有 MySQL 配置连接 ODP。独占代理分配 `proxy_id=1`，启用 `client_session_id_version=2` 并关闭 `enable_single_leader_node_routing`，以支持正式 Gateway 安装使用的会话命名锁。注入前从 OceanBase 会话视图核实待停止的 IAM Leader 确实承载 System 通过 ODP 建立的会话。停机后复核存活节点的代理会话、OAuth 授权结果、重新发证和三个进程的启动时间。此场景验证 ODP 所用的后端节点故障，ODP 进程停机和宿主故障另有验收范围。确定性编排测试沿平台一致性门禁执行，三节点故障注入由独占环境手工运行。

`ADDP_TEST_OCEANBASE_SYSTEM_HTTP=meta-scan make test-platform-oceanbase-cluster` 复用同一三节点集群和 ODP，执行正式 `meta prepare-database`，核对空库及四条 Meta 就绪修订。独立运行账号启动 Meta Backend 与单槽 Worker。租户用户通过正式 TOTP 登记和角色指派取得扫描及源管理权限，经 Gateway 登记隔离 PostgreSQL 源并提交一次 basic 扫描。源表短暂持锁期间核实 Common 中的 Worker 租约和 `started` 事件。放锁后核对唯一执行、终态、`completed` 事件、OceanBase 中的 Schema、表身份及 basic 深度，以及 System 经 Gateway 返回的同一 DataItem 授权事实。该入口要求相同产品提交构建三个 HTTP 服务及 Worker。原生 MySQL 对照沿现有 `platform-meta-scan` 门禁。

该扫描验收完成并停止本轮 Meta 进程后，`TestCatalogFeedConcurrentAppend/inventory` 用原运行身份直连三台 OBServer。同租户两个目录各有 1,601 项，每次清理共用一个事务，SQL 每批最多 800 项，Manager 每个删除操作仍最多 100 项。分别持有授权版本行、Catalog 序号行或整次未提交的清理，另一目录必须在对应租户行等待并超时。OceanBase 在暂存全部删除操作后，按授权版本、Catalog 序号的顺序显式锁行，要求在相应锁定读处返回 1205，此时尚未更新数据项。对盘点的批量锁定读及更新使用单条语句 30 秒预算，保留调用方截止时间及更短的测试锁等待。PostgreSQL 和原生 MySQL 通过首次数据项更新进入触发器，仍要求在该更新处超时。第三端核对回滚后版本、序号、缺失事件和索引删除记录均无残留。刻意反序取锁时只允许一笔事务因死锁回滚。两个并发调用重做失败范围时都须成功，每项仅产生一条缺失记录。另取两个目录，在首次获取租户锁前会合后并发提交，核对每个目录独占连续序号区间，两项计数均按实际变更数推进。`meta-inventory-locks.log` 记录显式锁定读耗时（仅 OceanBase）、首次更新耗时和首次更新返回至提交响应的耗时。这些客户端计时包含数据库执行和通信，不能据此直接得出引擎内部持锁时长或多 Worker 吞吐。PostgreSQL 与 MySQL 安装门禁在各自独占库对照同一用例。

`ADDP_TEST_OCEANBASE_SYSTEM_HTTP=manager-search make test-platform-oceanbase-cluster` 在同一隔离场景正式准备 Manager 与 Security 空库并以各自运行账号启动。Meta 经 Gateway 提交一次 PostgreSQL 源扫描并将两张表投影到独占 Meilisearch 索引。另一名普通租户用户起初无法看到两张表，取得两笔精确读授权后实际翻页。撤销其中一笔授权后复用旧游标须返回 409，新查询只显示仍有授权的表，直接读取索引确认两条物理文档和原序号均保留。证据包含各模块数据库版本、固定制品、源扫描、索引内容、授权结果及隔离资源清理。System 在 OceanBase 的源授权迁移中使用字节相等校验路径节点类型，避免 JSON 字符串与存储过程局部变量的隐式排序规则冲突，并按 JSON 数组序号读取各段，确保授权指纹使用完整路径。旧触发器在新触发器装妥并核验后退役。

System 主体授权锁阶段只安装 `principals` 和主体锁相关 DDL。固定 Go Linux 构建镜像编译启用 CGO 的测试程序，程序从首节点直连三台 OBServer，仅使用本轮 `system` 库的读写账号。`system-iam-principal-locks.log` 保存 `TestOceanBasePrincipalAuthorizationLocks` 中通过正式仓储或数据库触发器执行的撤权验证，核对并行授权读、撤权等待、无关主体写入和提交后的版本。

主体锁通过后，门禁撤销该阶段的账号并重建本轮空 `system` 库。部署账号渲染并安装租户角色撤权所需的前置 DDL，录入独占夹具。`system-iam-tenant-revocation.log` 记录正式撤权 owner 的超权拒绝、降回只读后续办、跨节点撤权与回滚。门禁还要求 OAuth 读取与撤权、OAuth 陈旧授权快照拒绝、租户初始化与管理员保护、成员与主体生命周期四个子例分别通过。

正式数据库安装阶段使用同一 System 安装与版本核验实现，每种模式重新创建本轮空 `system` 库并使用独立的部署与运行账号。`system-installation-clean.log` 保存首装与重复准备。`system-installation-resume.log` 保存 IAM 修订提交因受控错误中断、运行账号拒绝待安装修订、OAuth 种子事务回滚以及续办与重复准备。两种模式核对完成修订及运行账号不能建表。System HTTP 启动和整站业务沿各自验收入口验证。

`make test-platform-oceanbase-cluster-runner` 随平台一致性核对编排和失败时的归属清理。原 OceanBase Business 源端及 Hosted 消费门禁沿已有入口运行。

## 交付与完成标准

实施前识别受影响T0–T5及入口／CI闭包。交付前运行最小充分标准门禁：

```bash
make test-changed
```

指定 Owner 用 `make test-module MODULE=<module>`，已提交区间用 `make test-changed BASE_REF=<ref>`。环境受限列未验项、原因及对应既有 CI。

完成须同时满足：唯一标准入口且旧变量／旁路删除；Owner／层级／数据身份边界明确；本地／CI／登记／文档同步；真实执行、不借旧进程或错误环境；产物只在系统临时目录／CI Artifact，仓库无残留。
