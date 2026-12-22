# ADDP CI 与交付规范

[返回测试与验收总入口](../addp测试与验收规范.md)

## 适用范围与判定原则

CI 按实际消费者和直接依赖选路。业务断言、数据库夹具、启停和清理由测试入口维护。文档、本地确定性检查、CI、T2/T4/T5 和产品发布分别认定。

`selected:false` 仅表示明确不适用。选路失败、输出缺失或状态未知时阻断，取消、排队、未执行及仅有聚合摘要均不算通过。无可靠比较基线时恢复完整范围。

## CI 编排与登记

### 发布、路径选择与调度

[Platform CI](../../../.github/workflows/platform-ci.yml) 接收目标为 `main` 的 PR、主线推送、定时和手工触发。按实际选中的 Job 认定覆盖范围。

新任务从专用工作树提 PR。仅[共享工作区发布](../../../AGENTS.md#共享工作区发布)所列情形使用单写锁和快进续办。`make test-platform` 包含 `make test-main-publication`，在隔离的临时 Git 仓库与远端验证显式续办、基线变化、命令失败及锁竞争。

Platform 和 Release/T2 保留每轮提交的选路和运行证据。仅 Platform 的前端登记和同模块前端矩阵可按下文的同一 PR 规则替换旧作业。工作流整体和其余路径门禁禁止并发分组，关闭运行中取消仍可能替换同组排队作业。专用 T4 保留原作业资源锁。

Push 按 `before...sha`。GitHub PR 验证合成树时，以本次合成提交的第一父提交为比较基线，按实际进入测试树的差异选路。显式给出分支提交及比较基线的本地回放仍使用两者的 merge-base。`changed-gate.py` 扩散共享依赖和 Owner 输入。文档未命中只跳过该轮，前序代码验收继续。`make test-platform` 的选择及登记回归覆盖连续相关提交、共享依赖、无关文档、重命名、错误基线和失败或取消。保留超时、清理、零残留及必需状态汇总。

[变更门禁](../../../scripts/test/changed-gate.py)和[模块选路](../../../scripts/ci/select-module-gate.py)基于完整差异（含重命名前后路径）、登记、Make 目标、工作流和直接导入关系，在申请 Runner 前选定范围。仅展开命中矩阵，记录输入、跳过原因、命令、终态、清理和证据链接。

| 变更 | 选择依据与最小验证 | 独立边界 |
| --- | --- | --- |
| 纯文档 | 见下文文档选路 | 按实际读取保留专项 |
| 后端 | 跟踪的 Go 模块、`go.mod`、Common、直接读取夹具决定 Go workspace、Owner、迁移与实库范围 | 权限、API、签名、路由和响应契约按消费者扩散，T2/T4 独立 |
| 前端 | 组件、页面、翻译、路由、夹具和 `test:e2e` 声明决定登记与矩阵 | 浏览器门禁和构建分别取证 |
| CI／Make／登记 | 直接登记测试、选择器、构建和工作流门禁 | 公共配置、命令分派、未知依赖或混合业务输入保留完整范围 |
| Execution Online／Runtime | Make 子目标、分派器、脚本导入、观察器和夹具 | T0/T1 不代替数据库、Hosted T4 或产品验收 |
| Release/T2 | `ADDP_T2_INPUT_FILES`、服务、Compose、迁移和门禁脚本 | Hosted-only、owner-managed 和发布认证按声明隔离 |
| 产品镜像 | Dockerfile、专用 ignore、构建上下文和打包目录 | 版本、基础镜像、公共准备或输出变化选完整镜像组。构建成功不证明业务或发布认证 |
| 格式与栅格 | 实际读取的格式规范、算子、GDAL 夹具和原生来源 | 格式、GDAL、Hosted 和页面分别取证 |
| Monitor／搜索／存储 | 各自登记的脚本、来源、Compose 和模块依赖 | 采集、页面、真实来源和权限分别验收 |

**文档选路**

`make test-changed` 与 Platform consistency 共用 `documentation_only`。文档 T0 检查 Git 空白、仓内相对链接、Markdown 锚点和 Actions 引用格式，不证明原作业通过。

工作流设计、栅格与矢量算子契约、资源目录、元数据、安全、观测等按具体路径登记。PR、主线推送和有基线的定时检查仅命中文档或书稿时，执行相应门禁，不申请前端登记 Runner。Execution 仍检查标准 Make 入口直接读取的规范。运行时、前端矩阵、Release 和累计镜像各按实际输入与基线选路。更新登记须验证选择器。

- 协作说明包括根 `AGENTS.md`、湖南和国能项目的 `AGENTS.md`、根及已登记的一级目录 `CLAUDE.md`（含 `scripts/CLAUDE.md`）。这些说明不因所在目录触发 Execution Online。
- 叙述性文档限 `docs/plan/`、`docs/spec/testing/scenarios/`、`docs/spec/testing/evidence/` 下的 Markdown。新增消费者须同步选路。
- [数据类型与格式能力规范](../addp数据类型与格式能力规范.md)已单独登记。`docs/spec/builtin-formats/` 下的内置格式与技术栈不享受该项快检。本篇 CI 规范仅与同目录的《CI作业选择与专项预算》一起改动时可纳入文档快检，须通过相对链接和锚点检查。手工及无比较基线的定时运行保留原门禁。

- `orchestrator/docs/参数化模板说明.md` 可单改或与 `docs/plan/` 方案同走文档 T0，不因目录触发 Orchestrator、Quality、前端登记或 Execution。保留 T2 登记、Execution 直接读取、实现及迁移检查。

- `business/README.md` 纯说明变更除文档 T0 外执行 `make test-business-readme`，也是 `test-business-config` 的前置。PR 与 main push 共用具体路径登记和运行时排除规则。

- `docs/guide/addp部署和开发步骤.md` 单改或与已登记的 `docs/` 纯 Markdown 同改时，PR、主线推送和本地额外执行 `make test-dev-environment`，核对先 `make dev-doctor` 再启动 Infra，并以单体发行包解包测试核对内嵌手册命令与链接。

`docs/books/` 沿书稿入口。未登记文件或混入实现、工作流、部署脚本和构建输入时按实际消费者执行原门禁。

| 专用范围 | 直接消费和保留的边界 |
| --- | --- |
| Transfer CDC、GeoPython 栅格、Spark/HDFS、Iceberg | 分别读取自己的 Make 入口、脚本、夹具和权限清单。GeoPython 仍保留 GDAL 原生回归，Spark/HDFS 仍保留分布式消费和对象存储发布，Iceberg 仍保留专属申请人与审核人清单。 |
| 搜索与图引擎 | Catalog、Manager 搜索、Neo4j、FalkorDB 按各自登记的插件、协议和服务夹具选择，不因同一聚合摘要合并业务结论。 |
| 数据库与对象存储 | PostgreSQL、MySQL、OceanBase、TiDB、MongoDB、MinIO、RustFS 各自保留版本、Compose、凭据、卷和清理约束。RustFS 还覆盖原生 Provider、持久化、Notebook 和实际后端消费链。 |
| Kafka、ClickHouse、Oracle | 只由各自 Provider、Transfer 或 CDC 登记的输入触发。公共协议、依赖锁、Broker 或原生来源配置变化时保留真实门禁。 |
| NFS | `make test-common-nfs-unit` 是确定性检查，`make test-common-nfs-publication` 是独占 Hosted Linux amd64 原生 export T2。`ADDP_T2_HOSTED_ONLY`、`ADDP_T2_NATIVE_LIFECYCLE` 和 `ADDP_T2_INPUT_FILES` 必须与真实生命周期源码一致，NFS T2 不冒充 Docker 或 T4。 |
| Monitor 与 System Cleanup | Monitor 的 Redis、PostgreSQL、MinIO 和主机采集按各自输入选择。System Cleanup 的观察器、支持文件和机器契约必须通过 `ADDP_T2_INPUT_FILES` 登记，改名同步真实消费者。 |

### 独立作业与构建登记

独立 Job 没有聚合依赖。登记必须同时给出实际入口、输入、环境、预算、命令和摘要字段。路径门禁核 `selected`、命令和终态。独立成功、聚合提前失败、文档跳过、取消和未运行分别记录。

| 作业或入口 | 最小验证边界 |
| --- | --- |
| `System Go CI runner`、`Transfer Go CI runner` | Ubuntu 24.04，20 分钟。分别使用模块 `go.mod`、Common 和标准入口。只证明 Go T1，不启动数据库、个人服务或 T4。 |
| `Frontend CI registration` | Ubuntu 24.04，10 分钟。先登记和选矩阵，再按模块 Make 入口执行。 |
| `Execution online CI runner` | 10 分钟。只证明确定性 Graph/Cleanup 编排、准入、报告、恢复和登记，跳过必须输出 `selected:false`。 |
| `make test-platform-preflight` | Git、Bash、Make、Python。核登记、选择、发布事务和构建登记，不准备业务依赖。 |
| `make test-platform-checks` | 预检成功后，先检查执行存储测试夹具和保护投影表的所有权，再运行共享前端、Go、Swagger、登记、构建和实际已选夹具。仅在该目标内移动这两项检查时，保留同行 CI 变更的 Online 范围。 |
| `make test-workflow-security` | 临时 venv 使用固定 zizmor 1.28.0（auditor／medium），退出清除环境，只扫描 `.github/workflows/release-and-t2-gates.yml`，禁止在线审计、自定义配置和忽略项。安装、收集、扫描失败都阻断。 |
| `make build-images` | 唯一产品镜像调度入口，最多两路。前端按锁文件安装，根 Node 版本变化选全部前端镜像。基础镜像预热、并发上限、失败汇总、日志隔离、中断进程和临时目录清理由入口负责。 |

平台来源和历史对象只作为完整检查的备用目录。取证必须保留当前文件与历史来源的哈希、锚点、算法对照和权限边界。来源缺失时告警并恢复完整历史，恢复失败停止检查。新增历史读取必须同步登记来源并用浅检出回放。

Manager Hosted Infra MinIO 缓存只接受精确命中。缓存键绑定 Linux amd64、缓存脚本、解析后的 MinIO 镜像、Compose 构建定义、Dockerfile、专用 ignore 文件以及被放行源码的 Git 跟踪文件和执行权限。新 Runner 必须热验 Compose 构建、Dockerfile RUN 和 Server/mc 二进制摘要。缺热验、归档损坏或构建失败均阻断，部署前删除转移归档。

Execution 的本地 Trace 测试只调用 Trace 登记校验时，Manager 登记函数中列出的 ORC、Avro、Feather 和分隔文本场景单测由 Platform 验证。直接读取这些文件、执行登记脚本、其他调用者导入登记脚本或 Trace 新增校验调用时，仍按实际依赖选中。TIFF 授权测试继续由 Execution 直接覆盖。

Execution 引用 Online 分派器时，`compose-public-origin` 的 Hosted 命令声明不代表执行该观察器。独立读取、导入或直接执行观察器仍触发 Execution。Platform 通过 `test-online-runner` 保留公开入口登记和 `test-protection-deployment-runner`，Hosted 场景沿原入口执行。

固定 Redis HTTP 夹具、Notebook 存储编排及其 Go 探针、Online 全量登记由 Platform consistency 的 `make test-online-runner` 执行一次。它们的源码、测试和构建输入仍走 PR／push 的完整平台检查，定时和手工运行也执行。独立 Execution online 作业继续检查 Graph/Cleanup 与相关观察器和分发，使用同一 Make 入口与 10 分钟预算。全量计划先检查语法，再在同一 Runner 内并行执行独立的本地 Trace 测试（含 Develop 导航只读校验）和其余检查。两路均须成功，原目标中的栅格权限父测试及末尾安全检查保留。专项计划或依赖关系无法确认时沿用单次 Make 调用。在有比较基线的 PR、主线推送和定时检查中，`manager/docs/` 下的 Markdown 仅在该入口或其依赖实际读取时触发此作业。其他变更文件独立判断。两个作业分别报告实际结论。任一受影响作业失败或取消时，沿该作业继续核验。

Platform consistency、Platform 构建与测试选路、Release/T2 选路在 PR 合并引用上只需先检出合成提交和双亲（深度 2），按实际第一父提交比较。缺少双亲时选路失败。文档、镜像专用和其他专项保留浅检出，完整平台检查按需补取历史来源。其余事件和引用仍检出完整历史，保留主线与定时任务的累计基线和成功证据核对。两组选路作业仅将首步从完整检出切到上述 PR 深度的变化视为下游输入等价，仍验证选路和工作流登记。检出版本、凭据配置、其他步骤与业务输入分别按原规则比较。

完整平台检查中的格式文档校验用 `GOWORK=off` 编译 Common 并读取格式规范。仅在 PR 或推送有有效差异，且只涉及 CI 与测试脚本、计划或测试规范、模块后端 Go 文件、经登记核对的 Platform 历史对象准备时，才省略这一项。Common、格式规范、Makefile、Go 环境、未知路径、定时及手动全量检查保留校验。单独的外部格式专项和本地默认入口不变。

完整 Platform consistency 的 `make test-platform-checks` 首先用根 Node 版本执行 `make test-common-frontend`，失败终止。该目标可在本地独立运行。混入前端或 CI 输入仍验前端登记。System Cleanup PG 用 `ADDP_T2_INPUT_FILES` 登记 Hosted 唯一观察器、支持文件和机器契约，改名同步消费者，不留别名。

Platform CI、Release/T2 直接使用 APT 及前端矩阵、System IAM 的 Workbench 浏览器通过 Playwright 安装 Chromium 依赖时，只读 Ubuntu Runner 自带的 `ubuntu.sources`，保留签名校验和完整依赖。更新或安装失败即退出，不执行下游测试。不得改系统源，安装后清理临时 APT 配置。

PR 自动触发并选中前端登记时，登记按 PR 分组，前端矩阵按 PR 和模块分组。同组新作业到达时取消旧作业。新矩阵未选中的模块不会触发替换。手工重跑、主线推送、定时和手工派发按运行 ID 隔离，其他门禁保留各轮结果。

`Frontend CI registration` 在同一 Runner 按共享影响和 Git 跟踪的前端包生成矩阵，记录命中与跳过。空选择跳过矩阵，登记或选路失败、取消则保留上游终态并阻断矩阵。仅改 Chromium 安装脚本或在原步骤切换该脚本时，按 `test:e2e` 选择浏览器模块，Release 保留 System IAM 的 Workbench 登录与适用审计。其他输入按直接依赖选择。安装条件、命令或共享编排变化沿原检查，保留 Make 入口、浏览器证据和时限。

`main` 单次合并推送时，在路径选中后、展开矩阵前，Asset、Catalog、Graph、Meta、Service 的无浏览器前端测试与构建，以及 Agent、Console、Develop、Inference、Manager、Monitor、Orchestrator、Quality、System 的独立浏览器门禁可沿用同仓 PR 的成功结果。浏览器门禁还须核实 Chromium 安装步骤与命令、模块对应的浏览器入口和参数、唯一一组 Playwright 的实际执行数与全部通过数一致，以及构建命令。Develop 使用指定配置，Orchestrator 沿用路由门禁的排除条件，其余模块的完整门禁不带筛选参数。核对最新一轮实际 Runner、准备与测试步骤、锁定安装、Node 主版本、Make 目标和成功摘要，并验证实际检出提交与主线合并提交的双亲及源码树一致，覆盖工作流、构建入口和依赖锁文件。摘要逐项列出来源作业。前端与 Release 实库共用的 PR 作业日志下载只跟随 HTTPS 跳转，跨主机不转发令牌。下载失败只报告作业编号、阶段、状态码或错误类别，不输出令牌、签名地址和响应内容。缺证据的模块照常执行，其他浏览器、PR、定时和手工验证沿用原规则。

主线正常合入单个合并提交时，复用以下三项均须核对同仓 PR 的最新轮次、实际检出树、有序双亲、成功的作业与步骤及其日志。保留原作业链接。证据缺失、取消、强推或范围不一致时执行本次检查。PR 必需状态、定时、手工和发布验证保持原规则。

- System IAM 核对固定 PostgreSQL 镜像、工具链、实库门禁、原生准备、只读复核、缺校验和拒绝、显式恢复和容器清理。
- MySQL 核对固定镜像、准备、清理和逐项 Make 命令。主线重算用例，与同一个 PR 作业实际通过的有序清单完全一致才复用。
- Platform consistency 等待已有的构建选路，仅当双方均为完整平台、比较基线一致、Online 和格式文档均未收窄，且预检、历史来源、环境准备、正文和汇总均通过时免申请 Runner。选路失败仍执行平台检查，保留上游失败状态。

主线复用前端和 Release 实库验证时，若同一次 PR 运行只重试部分作业，最新一轮中完成时间早于本轮作业创建时间的副本可追溯到紧邻的上一轮。两轮作业清单必须完整，同名作业各自唯一且成功，分支提交、Runner、执行起止时间、步骤和日志必须一致。核实原作业的轮次、摘要、检出树和有序双亲，记录原作业链接。多轮继承或取证不完整时执行对应门禁。

### 作业预算与聚合复用

北京时间 01:17，Platform CI 和 Release and T2 gates 分别在 `main` 自然触发，按各自 `github.sha` 执行。遇延迟或主线前进，逐 Run 核对 `head_sha` 和实际步骤。各工作流从最近成功的自然定时主线祖先累计差异，按 push 规则选路。失败、取消不推进基线，无成功基线则全量。

- Platform 运行平台一致性，按差异选前端、Go workspace、Execution online 和 Python Runtime。产品构建沿独立累计镜像基线。
- Release/T2 按差异选实库与 CLI。Online T4 于北京时间 00:07 独立调度。签名发布、官方介质认证、手工容量和 MySQL Hosted 走各自入口，MinIO 固定源构建缓存按 Infra 输入触发。

有成功定时基线时，先按累计差异选择，再对同一工作流、同一主线提交的最新 push 轮次逐项核实实际执行。只复用同仓库 main、同一 Ubuntu Runner 环境、真实检出和对应测试步骤均成功的作业。Go 全仓与 CDC JVM 分开核实，前端矩阵逐模块核对准备、适用的浏览器安装、测试构建及摘要。Release 仅复用独立输出、无矩阵、固定 Make 入口并完整执行的已登记实库。摘要保留来源链接。取证失败、步骤未执行、作业失败或取消时继续原验证，不以整轮结果替代单项证据。首次全量、手工、发布、两项必需状态、完整平台、镜像与 Hosted 保持原规则。

Monitor Trace、MinIO 观测和 Monitor 数据库入口不消费 CSV 插件实现与测试。CSV 仍走 Go、格式、导入导出及实际读取该插件的实库。Execution online 对 CSV 插件和 Release 选路维护文件按标准入口及夹具依赖判断，保留直接引用和混合改动。独立 Go T1 不因 Release 编排、T2 登记测试或仅改变其他选择逻辑而展开，实际 Go 选择入口和共享实现变化仍执行。

<a id="frontend-deterministic-job-budget"></a>

仅已选中的 Console 和 Manager 在各自一次性 Runner 上核对 Ubuntu 的 `mirror+file` 配置后，将 APT 镜像列表指向 Canonical 官方 `https://archive.ubuntu.com/ubuntu/`。保留套件、组件、签名密钥和完整的 `playwright install --with-deps chromium`，准备失败即阻断该作业。

前端登记作业保留完整 Git 历史供选路和证据核对。矩阵中的 `frontend-deterministic` 只检出待测提交（深度 1），保留完整工作目录，默认预算 20 分钟。

| 门禁 | 总预算／并行边界 |
| --- | --- |
| System `make test-system-frontend` | 20分钟，两个 Playwright Worker 按文件运行，同文件用例保持顺序。 |
| Monitor `make test-monitor-frontend` | 40分钟，单Worker。 |
| Console `make test-console-frontend` | 30分钟，两Worker按文件并行，`fullyParallel: false` 保文件内顺序。 |
| GeoPython `make test-geopython-workflow` | 60分钟，四隔离pytest Worker／worksteal，见下述约束。 |
| `Platform consistency`／`make test-platform` | 60分钟，含冷Swagger准备、完整门禁与退出清理。 |

总预算含准备、测试、构建和清理。Context／HTTP 夹具隔离，Vite 仅服务源码，端口、缓存与证据归标准入口。禁止删例、放宽期限或增重试。Monitor 20／30 分钟取消、Console 三次 20 分钟超时（`40254270886`、`40254922673`、`40255039253`）维持原判。

Common MySQL 对 StarRocks、Doris 的 `plugin.go` 和共享的 `mysql_compatible_query_read_session.go`、`mysql_compatible_query_read_set.go`，按基线与待测树的 Go 导入关系复核 Inference 安装、投影存储、清理结果、平台数据库四组。只有入口齐全且均不直接或间接导入引擎插件时，才排除这四个文件对上述组的触发。其余路径仍逐项取并集。Model 指标、数据保护、System 和插件自身实库门禁保留。缺有效基线、未知依赖或新增插件引用时保留原覆盖，读取错误中止选路。

Common MySQL 对 `common/dataprotection/projectionstore/` 直属 Go 实现核对基线和待测树中的导入关系。仅有已知消费者时，保留执行生命周期、Owner 投影存储、Manager 存储与搜索、数据保护四组验证，其他改动按原登记取并集。新增消费路径或无法确认范围时保留完整检查，读取失败中止选路。仅修改 MySQL 选择函数内部时，由选择器专项验证，公共函数、命令分派和新增调用仍参与影响判断。

模块或变更选择器与镜像选择器一同维护，且前端矩阵和平台范围判定未变时，执行完整选择器专项，含镜像选择测试。混入业务文件仍按原规则选择。

主线单次合并推送时，Platform consistency、Go、Connect CDC、Python、Runtime 和镜像选路共用一次 PR 作业查询。只复用同仓最新轮次中实际检出树、有序双亲与本次合并一致，且 Ubuntu 环境、门禁摘要、执行步骤及 Make 命令均核实成功的作业。强推、证据缺失或不一致时保留原验证。选路摘要记录实际复用来源。

- Go 全仓与 CDC JVM 分别核对成功步骤及 Go 版本。Runtime 复用 AI、Math、Model3D、Spark、SuperMap、Raster Mosaic、Document 和 PointCloud 的完整验证，后两项同时要求原生测试。Jupyter 独立作业保留原选路。
- GeoPython 仅在同树 PR 的同一作业明确选择完整范围、依次通过 NetCDF 原生组合和无筛选参数的完整 GDAL 回归时复用。核对 Python 版本、GDAL 与 Arrow 两种加载顺序及版本、两条 Make 命令各自的 pytest 通过结果。曲率、直方图、栅格夹具专项和证据不完整的作业不抵扣主线验证。
- Common Python、Agent 离线评估和 Copilot 后端按作业分别复用，核对实际 CPython 主次版本和完整测试命令。Common Python 要求 pytest 成功汇总，允许现有可选依赖的一项跳过。Agent 要求干净检出、报告版本与实际检出提交一致，场景契约、评估与持久化、Common Python 均通过。Copilot 要求 PostgreSQL 15 容器启动、健康和清理成功，连接指向独占测试库且 pytest 无跳过。缺证时只保留对应的已选作业，不影响前端、实库选路和定时验证。
- System、Develop、Transfer 的 Go T1 按模块独立复用，核对各自 go.mod 指定的工具链、Node 主版本、完整模块命令及实际通过的包。Connect CDC 单独核对 Go、Temurin 17、完整管理门禁及成功摘要，要求实测停采、越权恢复拒绝、原位点恢复和丢失位点拒绝。任一项缺证时保留该项原选路。
- 镜像复用要求已有主线基线，累计清单未扣除在途服务。优先核对当前 PR 完整计划与累计清单。若仅覆盖本次变更，可再核对紧邻的上一次主线合并。前一份完整计划须覆盖当时的累计清单，后一份须覆盖两次合并之间的全部受影响服务，重叠服务以后者为准。两份并集须恰好等于本次累计清单。涉及构建公共输入、工具链或镜像验证定义变化，或任一证据不全时，不合并复用。每份分别核对检出树、有序双亲、完整计划摘要、实际有序清单、Node 主版本、Go 版本、编译、临时仓库、镜像验证及适用的 Jupyter 隔离。复用仅免去本次构建，不推进主线镜像基线。定时和手工验证规则不变。
- 主线通常可跨过一次无镜像输入的合并，复核前一条 PR 的完整计划，或按上条规则复核前两条 PR 的完整计划。须核对第一父提交与推送起点、未过滤的 Git 差异和文件模式、前后累计清单完全同序且本次未选中新镜像。不向前复用其他作业，不推进镜像基线。只允许以下情形之一。
  - 新增或修改 `NARRATIVE_DOCUMENTATION` 下的普通 Markdown。
  - 仅修改前端登记及其测试，可附本规范。登记脚本须通过前端选择签名不变检查。
  - 镜像选择器只改 `platform_pr_coverage` 函数体，或模块选择器只改 `select_mysql_cases`、`scoped_selector_tree` 中一个或两个函数体。可附对应测试和本规范。函数签名、调用入口、累计基线、服务选择、公共取证与镜像验证逻辑须保持不变。
  - 单体部署仅修改 `monolith/deployment.py` 的 `runtime_transition` 函数体，可附构建登记测试和《addp部署和开发步骤》。部署与登记检查照常执行。

若上述合并的前一次合并也未选中镜像，且只涉及上述镜像选择器取证函数及允许的附属文件，可再向前核对一次。两次合并分别核验差异、文件模式、工作流输入与有序清单，只接受更早一条 PR 的单份完整成功计划。前序查询总数仍不超过两次。

Execution online 在主线单次合并推送命中后，申请 Runner 前核对同仓最新 Platform PR 的实际检出、代码树、双亲、比较基线、Ubuntu 环境、Node 主版本、Go 工具链和所有准备、执行及摘要步骤。主线按原始差异重新计算本次完整的 Make 命令。仅当 PR 实跑成功且唯一记录的命令与本次命令逐项同序一致时复用整项作业，并记录来源链接。专项不得替代全量或其他专项，不能拼接多次结果。证据不全、命令不同及定时任务仍按原规则执行。该规则不缓存 Make 子目标或 Hosted 结果。

等高线夹具和 Hosted 模拟测试从栅格、矢量拓扑两个入口提取到共享依赖时，只有逐字还原原命令及其余 Makefile 后才按两个测试入口选路。Release 检查工作流中所有 Make 入口的依赖，Common Python、Agent 离线评测和 Copilot 分别检查自身目标的依赖。未引用这些目标的作业不因这次提取启动。显式登记的输入、混合变更中的其他文件和无法识别的命令仍按原规则验证。

仅修改 `select_platform_scope` 内部的 Online 目标选择函数体时，PR 和主线推送执行选择器回归及消费端登记。函数签名、调用条件、参数或结果输出变化仍按完整平台检查处理。

完整 Platform 在 PR 和主线推送中，对以下三类独立改动执行 `test-online-core-runner`，配套文件须在选路登记范围内。

- Service 周期维护或注册服务。
- System 引擎授权与建表人来源。
- Develop 联邦查询、查询处理与预检仅执行上述核心入口的相关子目标。保留数据库和 HDFS 消费、授权、执行、调度及共享夹具，复用平台预检已经执行的变更选路测试。若同时改动共用的 `execution_handler.go`，追加运行时健康、矢量切片与拓扑、栅格工作流提交和分支血缘。单独改动执行入口仍走完整 Online。

保留授权、迁移、System 完整 Go 夹具、公开入口、分发与登记。完整和专项入口均通过 Security 依赖复用公开入口、指标与 Online 预检，独立调用完整入口仍执行选路回归。混合范围、删除、文件类型变化、无基线、定时和手工运行保留完整入口。共享 Go 夹具、引擎登记和栅格权限父测试在同一次 Make 调用内各执行一次，独立场景仍验证自身权限。

Online聚合只沿Make依赖图串行复用分发／选择／栅格血缘观察／等高线夹具与 Hosted 模拟测试／登记，同进程共享目标执行一次、独立Owner仍完整可达；禁跨运行结果缓存、环境分支跳过或重复实现。登记负例先验有效基线再移除普通依赖边，`.PHONY`／`.NOTPARALLEL` 不是执行依赖；原JavaScript语法预检仍为首个串行依赖，保持失败阶段。独立Job／聚合各按原期限与重试语义。Online 登记在同一进程内按完整源码内容复用 Make 依赖和 Python 引用候选解析。每次校验重新读取文件内容和工作树清单，并按所属文件位置解析候选，保留变更后重新校验的能力。

GeoPython使用现有公开 `ubuntu-24.04` 四CPU Runner（[规格](https://docs.github.com/en/actions/reference/runners/github-hosted-runners)），不升规格或预算。完整pytest收集集合与串行相同、每例执行一次，NetCDF前置子集仍独立；pytest-xdist只为测试依赖，Worker独立临时目录／动态端口，无共享可变文件或产品服务。`--max-worker-restart=0` 禁崩溃重启，失败／不完整均阻断，不放宽资源／像元／耗时／清理；产品Gunicorn仍单Worker，本地优化与Linux完整Job证据分开。

PR 或主线推送仅修改 GeoPython 栅格信息、裁剪、镶嵌、对齐、波段堆叠、选带或局部更新（`raster_update`）的函数体、已登记的分块及临时压缩辅助函数和配套用例时，Platform 在预检后验证栅格工作流和容量契约。共享辅助函数有多个调用者，独立 GeoPython 仍执行 NetCDF 和完整 GDAL 回归。公开签名、注册、共享夹具或其他文件变化不适用此专项。仅原地修改 `raster_compute.py` 及其测试文件中的一项或两项，且基线与待测树均无前端直接引用时，跳过独立前端登记。

PR 或主线推送仅修改已有的 `engines/geopython-workflow/test_online_raster_fixture.py` 时，Platform 保留预检与 Online 登记，GDAL 运行该文件及导入其夹具的 `test_raster_image_export.py`。Execution 按 Make 依赖运行实际读取者，无法确认时执行完整入口。前端无直接引用时免登记。GeoPython 根目录测试仅在确认 Dockerfile 未复制时排除镜像构建，累计范围内的运行时代码仍须构建。混合改动、增删、无有效基线、定时及手工触发保留原有平台与 GDAL 验证范围。

**栅格分类算法**　PR 或主线推送仅修改栅格小斑块筛除、连通斑块编号和边界清理的算法体、登记的分类辅助函数及配套用例时，Platform 在预检后用一次 Make 验证工作流、连通编号、普通与保护及面积筛除、单轮与双轮边界清理。保留完整 GDAL 回归。函数签名、注册、共享夹具或其他文件变化不适用此专项。

### 按作业输入选路

Job 输出一行 `ADDP_CI_GATE_RESULT ` JSON，记录 workflow、事件、workflow SHA、run、attempt、Job、gate。`selected` 为选择，`job_status` 为摘要当时状态，`gate_outcome` 为实际门禁，`failure_stage` 为已识别阶段。Platform consistency 与通用前端矩阵接入步骤及失败阶段，未知值为 JSON `null`。最终状态、步骤时间与无摘要取消查 Actions API；T4 产品 SHA 查场景报告。

通用输入与独立门禁见[变更选路表](#发布路径选择与调度)，以下仅列专项条件。

仅修改已有的 K3s Lima 观察脚本、对应单测或 `scripts/prod/k3s-release.md` 时，PR、主线推送和本地 `make test-changed` 保留空白、文档链接、Python 与构建登记，执行 `make test-k3s-release`。增删、改名、模式变化、混入其他文件或无有效基线时保留完整检查。

Workbench 顶层 `CLAUDE.md` 不因目录归属启动实库，显式登记和混合代码仍按实际输入验证。Catalog 两个搜索引擎的内部命中解码和候选批量常量不触发前端登记或前端矩阵。前端直接读取、响应契约和访问控制变化保留验证，Go、搜索实库、数据库和镜像独立选择。

PR、主线推送与本地 `make test-changed` 对仅修改已有模块选路单测、Manager PostgreSQL 模拟测试及已核对的 Online 独立测试文件按消费者取并集。文件与命令由 `scripts/test/platform_test_scope.py` 登记。保留空白、Python 登记、镜像脚本语法与构建登记。模块选路单测保留前端登记，Manager 保留模拟测试、T2 登记和独立实库选路。Online 共用一次登记与分发器测试，按改动执行 Elasticsearch、Meta 扫描、Orchestrator、OceanBase 或 TiDB 的原有确定性目标。仅改 Manager 的 ORC、Avro、Feather 或分隔文本场景单测时，保留 Manager 语法检查和原有四文件测试组。Avro 仅在同一故障测试内按编码器和编解码格式复用不可变源字节，每个场景独立生成元数据和任务并验证清理。成功场景、重复编码校验及真实运行保持独立。专项计划脚本与已登记的独立单测或 Manager NFS 模拟测试同改时，保留完整平台正文，Online 在控制脚本原有目标上追加对应模块的完整测试入口。Execution 作业命中这些 Online 测试时沿 Make 依赖保留所有消费者，无法覆盖全部输入时执行完整入口。文件增删、共享夹具、未知路径、混合业务改动、定时、手工及缺少基线时沿用原规则。专项失败直接阻断当前检查，不作为完整平台或 Hosted 验收证据。

- Platform 复用 Go 全仓与产品构建的选路作业，同时选择 System、Develop、Transfer 的 Go T1 和 Connect CDC 鉴权作业，随后并行运行选中的门禁。三个 Go 作业沿用各自的 Owner 和共享输入。Connect 实库门禁在 PR 和主线 push 中按相同路径检查 Connect 构建上下文、凭据准备、System 与 Transfer 后台、Common 和门禁自身输入。根 Makefile 的改动能定位到独立测试目标时，只按 `test-transfer-connect-management` 及其依赖判断该文件的影响。共享设置、无法定位的改动和其他直接输入仍触发实库验证。工作流输入诊断与执行失败诊断的四个专用源码及测试文件仍由 Go 工作区和模块门禁验证。只有工作流中的 Connect 作业和上游输入均未变时，才排除该工作流路径。仅改独立 Runtime、Go workspace 或平台检查分支时，Connect 仍核对差异读取和 PR 基线逻辑，混合改动继续按其余输入选择。主线 push 比较推送前后两端的完整差异，不只检查最后一次提交。推送前提交缺失、全零或不属于当前提交的祖先时保留完整 Connect 验证，差异解析失败须显式报错。定时和手工事件仍执行完整 Connect 验证。
- 前端矩阵和 Runtime 仅在根 Makefile 有变更时调用测试目标解析器。仅调整该解析器的函数体或其专用正则时，由选路测试验证。混合改动继续按实际文件和当前 Make 目标依赖选择，共享设置或无法确定影响范围的 Makefile 改动保留完整检查。
- Execution online、生产者登记、Common Python、Agent 和 Copilot 在同一 Platform 选路作业内按各自输入选择。Release/T2 工作流文件自身不触发 Common Python、Agent 离线评估和 Copilot 后端测试。各自的 Platform 步骤、共享准备和混合改动中的代码仍按依赖选路。Copilot 的 PostgreSQL service 随其作业选择。Runtime 作业分别使用共享选择步骤的独立输出。Spark 确定性测试读取 Spark Runtime 和 Common Python，SuperMap 协议测试读取自身 C++ 源码和无 SDK 的 SGM 准入测试输入。其他引擎的改动各走自身门禁。有基线的定时与 PR、推送共用输入规则，无基线和手工全量保留全部 Runtime。选择器失败或缺少合法布尔值时，上游作业失败。纯说明文档仍走文档 T0。

- Release/T2 的必需作业读取 `needs.selection.result` 核实选路成功。仅调整 IAM 作业的 PostgreSQL 服务时，保留 IAM 实库和工作流安全审计。仅修改该服务的容器选项时，可附本规范，Platform 检查文档、预检、选路、IAM、Release 和 T2 登记。镜像选择器及测试与已登记的 CI 控制文件一起变更时，完整平台内的 Online 按控制文件的直接依赖选择。其他作业按各自消费的选路输出与实际文件选择。共享选路、直接依赖或无法识别的引用变化仍保留相应验证。
- Release/T2 的后台选择排除前端专属路径。实际跨界消费沿 gate 的 `ADDP_T2_INPUT_FILES` 回接：System IAM 编译并验证 Workbench／Portal 浏览器登录和授权，Monitor Trace 使用 Console 取证夹具。RustFS 按原生 Provider、持久化、Notebook 和各后端消费入口验证。共享引擎审批初始化的行为由共享前端单测及授权浏览器门禁验证。混合变更对各路径分别判断，保留实际影响。
- Manager 本地浏览器测试与单个同目录 `*-support.js` 一起新增或修改时，若变更前后的引用均限于本次改动的本地测试，保留完整 Manager 前端与平台前端契约检查。Console、Online 或其他脚本有引用，文件删除、模式变化或引用不明时，保留原检查。
- Manager 读保护的内部登记模型、读取生命周期和 PostgreSQL 集成用例由后端与实库验证。前端直接读取这些输入、公开方法签名或响应契约变化时仍选 Manager 前端，混合改动逐项选路。
- 通用及专用前端作业仍选中共享前端源码的真实消费模块。前端作业不根据实库夹具登记扩散。Common 下的 Go 源码和测试按 Go 模块依赖选择后端验证。前端矩阵不沿 Go 依赖扩散，混合改动仍按其余输入选择。Develop 浏览器实际读取 Common TOML 翻译，用于核对受保护规则的拒绝提示。现有 Go workspace、产品构建和插件登记验证编译、装配与插件元数据。
- Apache Kafka 原实库门禁按部署、Kafka 和 Transfer DLQ 的登记输入选路。它只编译对应包及其依赖，其他插件包和通用插件组的变更由原 Go 与插件登记检查验证。公共 Go 协议、依赖锁及 Kafka 运行配置仍触发真实 Broker 门禁。Spark 两项原生门禁同样按已登记的 Doris、Spark 及对象存储插件依赖选择。
- 通用前端矩阵按共享翻译的实际消费者选择。两份 Common JSON 同时只新增同一批普通连接字段说明，且每个键由引擎描述符的 `LabelKey` 声明时，保留 System 动态连接表单、Agent 的模块登录夹具及引用这些键的前端。其余变更逐路径独立选择。删除或修改既有连接字段说明、单边新增、未登记或无法解析的差异仍走共享影响选择。Develop 浏览器继续核实已有导出保护文案，跳过仅新增其他引擎提示的 TOML 差异。生产镜像选择沿原入口，main 夜间与全量手工运行覆盖完整前端矩阵。
- PR 和有明确基线的推送中，若共享前端仅修改中英文相同的已有执行诊断原因或操作提示纯文本，可同时更新 `executionFailure.test.mjs`。前端矩阵保留变更前后直接引用诊断、结果组件或词典的模块及 Console，其他业务路径独立累加。共享测试仍由 `make test-common-frontend` 验证。新增共享调用、键集不一致、模板变化或范围不明时保留共享影响范围。定时与手工覆盖不变。
- Common 前端授权表仅新增一条普通字面量模块路由，且对应模块路由已登记时，选择 Console、该模块和引用该路由的其他前端。路由授权行为、既有条目、共同消费或混合输入的影响分别按实际差异选择。
- 共享前端引擎审批初始化按变更前后直接导出函数的引用解析前端消费者，并通过现有模块影响规则保留浏览器夹具的依赖。共享运行时代码新增消费、导出声明无法识别或源文件变动无法读取时，沿共享包影响选择。同行的其他前端、共享构建输入和产品镜像继续按现有规则分别选择。
- Raster Mosaic GDAL 在申请 Runner 前按 Manager 独立 Runtime、Manager 后端调用、GDAL 原生准备、Python 测试环境和门禁配置选择。单独的前端改动由前端门禁验证。全量手工和首次无基线时继续运行原 GDAL 测试。
- NFS 发布和 StarRocks 准入按各自的 Go 测试包、仓内依赖、夹具和门禁控制文件选择。新增其他引擎的纯翻译键由对应引擎验证。StarRocks 命中时在 amd64 和 arm64 上执行；夜间保留两类门禁，原手工准入和发布标签范围继续适用。
- 新增或扩大合并前门禁时，在对应登记或规范中说明实际输入、可检测故障、与既有验证的重叠及必须在合并前获得结果的原因。只需主线后置验证或显式全量验收的组合沿对应入口，不为说明文档或无消费的共享目录变更增加即时验证。
- 只涉及外部表格格式契约、读取器及对应说明的 PR，在 Platform consistency 的原前置检查后运行 `make test-format-documentation`。完整 Go 工作区、产品构建和受影响的实库门禁继续按原选择执行。涉及具体模块接入、权限、迁移、共享依赖或 CI 编排的混合改动执行完整平台一致性；主线 push、夜间及手工检查沿用现有范围。
- 权限、迁移、公共契约与核心业务保留直接验证，同一提交的等效验证只运行一次。夜间回归记录实际执行的提交及失败证据。
- 效率按 PR 就绪到相关门禁通过的排队与执行时间、Runner 实跑分钟、重复申请次数，以及通过到合入的时长评估。

`CLI product gate (macOS Keychain)` 和 `System IAM gate (PostgreSQL 15)` 分别以实际装包、PostgreSQL 作业提供必需状态。发布标签须等两项完整结果，CLI 另归档 wheel。仅非发布轮次明确不适用时可跳过。IAM、发布工作流或审计脚本命中 `make test-workflow-security` 时，失败阻断必需状态。

System IAM 仅将反复重建 Schema 的一次性 PostgreSQL 服务数据目录挂载到上限 2 GiB 的 `tmpfs`。崩溃恢复测试仍使用独立持久卷，核验持久化设置、重启后数据及卷身份。IAM 实库和原生数据库安装、校验和恢复均须在原 30 分钟内通过。

<a id="workflow-的职责与变更闭包"></a>[Workflow 变更闭包](CI作业选择与专项预算.md#workflow-的职责与变更闭包) · <a id="辅助-macos-定时巡检"></a>[macOS 巡检](CI作业选择与专项预算.md#辅助-macos-定时巡检) · <a id="oceanbase-平台库候选三节点实库门禁"></a>[OceanBase 三节点实库门禁](CI作业选择与专项预算.md#oceanbase-平台库候选三节点实库门禁)

## 交付与完成标准

实施前核对 T0–T5、Owner、数据身份及 CI 登记。交付前跑 `make test-changed`，已提交区间用 `make test-changed BASE_REF=<ref>`，指定 Owner 用 `make test-module MODULE=<module>`。环境受限列未验项、原因和对应 CI。

标准入口唯一，移除旧变量与旁路，同步本地、CI、登记和文档。不得借用旧进程或错误环境。产物限系统临时目录或 CI Artifact，仓库零残留。

### 本机 OceanBase 三节点备用验收

ARM64 macOS 主机可用独立 Lima Linux VM 执行三节点验收。创建时分配 8 vCPU、48 GiB 内存和 80 GiB 磁盘，关闭主机目录挂载。准备端将 `ADDP_OCEANBASE_VM_PRODUCT_DIR` 指向同一干净提交的 Linux ARM64 发布目录，运行 `bash scripts/test/platform-oceanbase-local-vm-package.sh <新包目录>`。打包前核对 System、Gateway、Manager、Meta、Meta Worker、Security 的目标平台和提交，离线引导工具从该提交单独构建。包内包含源码快照、清单、镜像、产品及八个集群测试程序，覆盖 Common、System、Manager 和 Meta。

运行前确保独占 VM 只有一个校时来源。曾在 guest 的 chrony 与 Lima 同时校时期间，观测到约每 10 秒回拨 280 毫秒，触发 OAuth 令牌家族的认证时间晚于创建时间约束。入口在镜像加载前连续观察 12 秒，发生回拨即停止并保留 `clock.txt`。入口不会更改系统时间或校时服务。此检查只证明采样窗口内的情况。若出现 3819 或跨节点读写异常，核对运行期间的时钟记录及数据库行版本，保留首个失败，禁止重放写入。

运行端指定 `ADDP_OCEANBASE_VM_PACKAGE` 和尚不存在的 `ADDP_OCEANBASE_VM_EVIDENCE`，执行 `bash scripts/test/platform-oceanbase-local-vm.sh`。入口校验 SHA256SUMS、ARM64 镜像和测试程序，使用包内源码根目录和清单的提交默认执行 `manager-search`。可用 `ADDP_TEST_OCEANBASE_SYSTEM_HTTP` 选择 `0`、`1`、`failover`、`odp-failover`、`meta-scan` 或 `meta-worker-failover`，仅 `1` 可配合 `ADDP_TEST_OCEANBASE_RESTORE=1` 做恢复演练。全量 owner 验收另需正式发布清单和镜像。只归档本轮集群证据并检查容器、网络和卷残留，仅停止本轮启动的 VM。每轮解包到 VM 新目录，退出时删除本轮输入。

Model3D 使用配套的 ARM64 zlib 转换器与工作流镜像。固定源码 `3a88c967b` 的 ARM64 发布候选为 `linux-arm64-zlib-20261219`，按打包脚本中的两个镜像摘要核对，保留旧标签和归档供回退。后续源码新增的算子需要在对应版本重新构建和验证。无网络转换器先独立转换固定 OSGB，校验预期 SHA-256。业务对象和平台成果使用不同的临时 RustFS 实例。普通租户用户经 Gateway 触发 GLB 生成，核对 Meta 和 Manager 领取及完成事件、OceanBase 结果行、运行时执行记录、血缘及 Gateway 分段与完整下载。独立读取 Manager 桶中对应的对象，要求字节与下载内容一致且摘要等于独立转换结果。删除任务和成果后核对内容不可访问、对象缺失和资源零残留。报告为集群归档内的 `manager-model3d.json`，单独导入镜像不计通过。

平台一致性执行 `make test-platform-oceanbase-cluster-runner test-platform-oceanbase-local-vm-runner`，用替身验证编译与预编译两条入口的程序清单、退出码、取证和清理。三节点业务仍需独立实跑。
