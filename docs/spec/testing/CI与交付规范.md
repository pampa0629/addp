# ADDP CI 与交付规范

[返回测试与验收总入口](../addp测试与验收规范.md)

## 适用范围与判定原则

本规范只描述 CI 编排、变更选路、作业登记、预算、证据复用和交付门禁。业务断言、数据库夹具、启停与清理由对应测试入口维护。文档、确定性本地检查、CI、T2/T4/T5 和产品发布分别认定，任一层的通过不能代替另一层。

选路以实际消费者和直接读取关系为准。`selected:false` 表示已完成选择并明确不适用。选择失败、结果缺失、状态未知、取消、排队未运行和仅有聚合摘要都不能算通过。没有可靠比较基线时恢复完整范围。

## CI 编排与登记

### 发布、路径选择与调度

[Platform CI](../../../.github/workflows/platform-ci.yml) 接收目标为 `main` 的 PR、主线推送、定时和手工触发。按实际选中的 Job 认定覆盖范围。

新任务从专用工作树提 PR。仅[共享工作区发布](../../../AGENTS.md#共享工作区发布)所列情形使用单写锁和快进续办。`make test-platform` 包含 `make test-main-publication`，在隔离的临时 Git 仓库与远端验证显式续办、基线变化、命令失败及锁竞争。

Platform 和 Release/T2 保留每轮提交的选路和运行证据。仅 Platform 的前端登记和同模块前端矩阵可按下文的同一 PR 规则替换旧作业。工作流整体和其余路径门禁禁止并发分组，关闭运行中取消仍可能替换同组排队作业。专用 T4 保留原作业资源锁。

Push 按 `before...sha`。GitHub PR 验证合成树时，以本次合成提交的第一父提交为比较基线，按实际进入测试树的差异选路。显式给出分支提交及比较基线的本地回放仍使用两者的 merge-base。`changed-gate.py` 扩散共享依赖和 Owner 输入。文档未命中只跳过该轮，前序代码验收继续。`make test-platform` 的选择及登记回归覆盖连续相关提交、共享依赖、无关文档、重命名、错误基线和失败或取消。保留超时、清理、零残留及必需状态汇总。

具体输入见[变更门禁](../../../scripts/test/changed-gate.py)和[模块选路](../../../scripts/ci/select-module-gate.py)。

1. 读取完整 Git 差异，并保留重命名前后的路径。
2. 解析登记文件、Make 目标、工作流消费者和直接导入关系。
3. 先生成模块、镜像、Runtime、Go workspace、前端和 Release/T2 的选择结果，再申请 Runner。
4. 选择成功后只展开命中的矩阵。选择失败或输出缺失时阻断后续作业。
5. 记录命中的输入、跳过原因、命令、终态、清理结果和证据链接。

| 变更类型 | 最小范围 | 仍需保留的边界 |
| --- | --- | --- |
| 纯文档 | Git 空白、仓库相对链接、Markdown 锚点和 Actions 证据链接 | 未登记规范、内置格式专题、技术栈或混合代码沿原门禁 |
| 模块后端 | 对应 Go workspace、Owner、迁移和实际数据库门禁 | 共享 Common、权限、API、签名、路由和响应契约按消费者扩散 |
| 前端或共享前端 | 真实消费者的前端登记、构建和浏览器入口 | 共享组件、翻译、路由和夹具变更按所有实际消费者扩散 |
| CI／Make／登记 | 直接登记测试、选择器、构建和工作流门禁 | 公共配置、命令分派、未知依赖或混合业务输入保留完整范围 |
| Online／Runtime | 实际 Make 子目标、夹具和分派器读取关系 | Hosted、T4 和产品服务必须沿各自正式入口，不由 T0/T1 代替 |
| 镜像 | Dockerfile、专用 ignore、构建上下文和实际打包目录 | 版本、基础镜像、公共准备或镜像输出变化触发完整镜像组 |

**文档选路**

`make test-changed` 与 Platform consistency 共用 `documentation_only`。核对重命名前后路径，检查 Git 空白、仓内相对链接、Markdown 锚点和 Actions 引用格式。链接检查不证明原作业通过。

工作流设计、栅格与矢量算子契约、资源目录、元数据、安全、观测等规范按 `documentation_only` 登记的具体路径选路。仅修改已登记的说明和叙述性文档时，执行文档 T0，在申请 Runner 前跳过前端登记。方案、场景和历史证据可随规范一起改，仍检查链接、锚点和 Actions 引用。Execution 仍核对标准 Make 入口直接读取的规范。混入实现、工作流或未登记规范时保留原选路，内置格式专题仍验证格式登记契约。更新文档范围须验证选择器本身，运行时、前端矩阵和 Release 继续按实际输入选择。

- 协作说明包括根 `AGENTS.md`、湖南和国能项目的 `AGENTS.md`、根及已登记的一级目录 `CLAUDE.md`（含 `scripts/CLAUDE.md`）。这些说明不因所在目录触发 Execution Online。
- 叙述性文档限 `docs/plan/`、`docs/spec/testing/scenarios/`、`docs/spec/testing/evidence/` 下的 Markdown。新增消费者须同步选路。
- [数据类型与格式能力规范](../addp数据类型与格式能力规范.md)已单独登记。`docs/spec/builtin-formats/` 下的内置格式、技术栈及本篇 CI 规范均不享受该项快检。手工及无比较基线的定时运行保留原门禁。

`orchestrator/docs/参数化模板说明.md` 与 `docs/plan/` 下的 Markdown 方案可单独或一起执行文档 T0。该说明不因目录归属启动 Orchestrator、Quality、前端登记或 Execution。T2 显式登记、Execution 直接读取、编排实现与迁移仍按实际输入验证。其他模块文档不由此豁免。

已核实只由文本检查消费的模块说明文件在 `changed-gate.py` 按具体路径登记。当前 `business/README.md` 在纯说明变更时执行空白、链接、锚点和 `make test-business-readme`，该 Make 目标也是 `test-business-config` 的前置条件。PR 与 main push 共用文档范围及运行时路径排除规则。混合改动继续按其他输入选择相应作业。未登记的 Markdown 沿原属主路径选路，累计镜像验证仍按自己的基线补齐。

单独修改 `docs/guide/addp部署和开发步骤.md` 时，PR、main 推送和本地 `make test-changed` 共用文档 T0，检查空白、链接、锚点和 Actions 证据引用，并执行 `make test-dev-environment` 验证指南先运行 `make dev-doctor` 再启动 Infra。指南与部署脚本一同改动时保留完整平台检查。其他指南沿原规则选路。

`docs/books/` 另按书稿入口验收。未登记 Markdown 沿实际消费者选路，不能仅按目录跳过。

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
| `make test-platform-checks` | 在预检成功后运行完整平台检查。包括共享前端、Go、Swagger、登记、构建和实际已选夹具。 |
| `make test-workflow-security` | 临时 venv 使用固定 zizmor 1.28.0（auditor／medium），退出清除环境，只扫描 `.github/workflows/release-and-t2-gates.yml`，禁止在线审计、自定义配置和忽略项。安装、收集、扫描失败都阻断。 |
| `make build-images` | 唯一产品镜像调度入口，最多两路。前端按锁文件安装，根 Node 版本变化选全部前端镜像。基础镜像预热、并发上限、失败汇总、日志隔离、中断进程和临时目录清理由入口负责。 |

平台来源和历史对象只作为完整检查的备用目录。取证必须保留当前文件与历史来源的哈希、锚点、算法对照和权限边界。来源缺失时告警并恢复完整历史，恢复失败停止检查。新增历史读取必须同步登记来源并用浅检出回放。

Manager Hosted Infra MinIO 缓存只接受精确命中。缓存键绑定 Linux amd64、缓存脚本、解析后的 MinIO 镜像、Compose 构建定义、Dockerfile、专用 ignore 文件以及被放行源码的 Git 跟踪文件和执行权限。新 Runner 必须热验 Compose 构建、Dockerfile RUN 和 Server/mc 二进制摘要。缺热验、归档损坏或构建失败均阻断，部署前删除转移归档。

Execution 引用 Online 分派器时，`compose-public-origin` 的 Hosted 命令声明不代表执行该观察器。独立读取、导入或直接执行观察器仍触发 Execution。Platform 通过 `test-online-runner` 保留公开入口登记和 `test-protection-deployment-runner`，Hosted 场景沿原入口执行。

固定 Redis HTTP 夹具、Notebook 存储编排及其 Go 探针、Online 全量登记由 Platform consistency 的 `make test-online-runner` 执行一次。它们的源码、测试和构建输入仍走 PR／push 的完整平台检查，定时和手工运行也执行。独立 Execution online 作业继续检查 Graph/Cleanup 与相关观察器和分发，使用同一 Make 入口与 10 分钟预算。全量计划先检查语法，再在同一 Runner 内并行执行独立的本地 Trace 测试（含 Develop 导航只读校验）和其余检查。两路均须成功，原目标中的栅格权限父测试及末尾安全检查保留。专项计划或依赖关系无法确认时沿用单次 Make 调用。在有比较基线的 PR、主线推送和定时检查中，`manager/docs/` 下的 Markdown 仅在该入口或其依赖实际读取时触发此作业。其他变更文件独立判断。两个作业分别报告实际结论。任一受影响作业失败或取消时，沿该作业继续核验。

Platform consistency 在 PR 合并引用上先检出合成提交和双亲（深度 2），按实际第一父提交比较。缺少双亲时选路失败。文档、镜像专用和其他专项保留浅检出。其余事件和引用仍检出完整历史，独立构建选路作业继续保留累计基线。

完整平台检查中的格式文档校验用 `GOWORK=off` 编译 Common 并读取格式规范。仅在 PR 或推送有有效差异，且只涉及 CI 与测试脚本、计划或测试规范、模块后端 Go 文件、经登记核对的 Platform 历史对象准备时，才省略这一项。Common、格式规范、Makefile、Go 环境、未知路径、定时及手动全量检查保留校验。单独的外部格式专项和本地默认入口不变。

完整 Platform consistency 通过 `make test-platform-checks` 首先执行 `make test-common-frontend`，使用根 Node 版本，失败即终止该作业。本地可用同一入口单独验证共享前端契约。纯文档快检按已有选路执行。PR、主线推送和有基线的定时检查复用文档 T0 与书稿的纯变更判定，命中时不分配 Frontend CI registration Runner，原文档或书稿门禁照常执行。混入前端或 CI 输入时仍校验前端登记。System Cleanup PG实际消费Hosted唯一观察器，须经 `ADDP_T2_INPUT_FILES` 登记观察器／支持／机器契约；改名同步真消费者，无旧别名。

Platform CI 和 Release/T2 直接用 APT 安装原生依赖时，更新和安装都只读取 Runner 的 `ubuntu.sources`，不改系统源。保留包签名校验，索引更新或安装失败即退出，不执行依赖该步骤的测试。

前端矩阵和 System IAM 的 Workbench 浏览器在安装 Chromium 时，Playwright 的系统依赖仅使用 Ubuntu Runner 自带的 `ubuntu.sources`。保留签名校验、完整依赖和更新失败退出，安装结束即清理临时 APT 配置。

PR 自动触发并选中前端登记时，登记按 PR 分组，前端矩阵按 PR 和模块分组。同组新作业到达时取消旧作业。新矩阵未选中的模块不会触发替换。手工重跑、主线推送、定时和手工派发按运行 ID 隔离，其他门禁保留各轮结果。

`Frontend CI registration` 在同一 Runner 上按已有共享影响选择生成前端矩阵，并记录本轮选中及跳过的模块。矩阵仅为选中的模块申请 Runner。仅改 Chromium 安装脚本或在原安装步骤切换该脚本时，前端按 `test:e2e` 声明选中浏览器模块，Release 保留 System IAM 的 Workbench 登录验证和适用的工作流审计。其他作业仍按直接依赖及混合改动选择，安装条件、命令或共享编排变化沿用原检查。模块来自 Git 跟踪的前端包，浏览器需求来自已有 `test:e2e` 声明。空选择跳过矩阵，登记或选路失败、取消时保留上游终态，矩阵随依赖阻断。选中作业沿原 Make 入口、浏览器证据和时限执行。

`main` 单次合并推送时，在路径选中后、展开矩阵前，Asset、Catalog、Graph、Meta、Service 的无浏览器前端测试与构建，以及 Agent、Console、Develop、Inference、Manager、Monitor、Orchestrator、Quality、System 的独立浏览器门禁可沿用同仓 PR 的成功结果。浏览器门禁还须核实 Chromium 安装步骤与命令、模块对应的浏览器入口和参数、唯一一组 Playwright 的实际执行数与全部通过数一致，以及构建命令。Develop 使用指定配置，Orchestrator 沿用路由门禁的排除条件，其余模块的完整门禁不带筛选参数。核对最新一轮实际 Runner、准备与测试步骤、锁定安装、Node 主版本、Make 目标和成功摘要，并验证实际检出提交与主线合并提交的双亲及源码树一致，覆盖工作流、构建入口和依赖锁文件。摘要逐项列出来源作业。前端与 Release 实库共用的 PR 作业日志下载只跟随 HTTPS 跳转，跨主机不转发令牌。下载失败只报告作业编号、阶段、状态码或错误类别，不输出令牌、签名地址和响应内容。缺证据的模块照常执行，其他浏览器、PR、定时和手工验证沿用原规则。

主线复用前端和 Release 实库验证时，若同一次 PR 运行只重试部分作业，最新一轮中完成时间早于本轮作业创建时间的副本可追溯到紧邻的上一轮。两轮作业清单必须完整，同名作业各自唯一且成功，分支提交、Runner、执行起止时间、步骤和日志必须一致。核实原作业的轮次、摘要、检出树和有序双亲，记录原作业链接。多轮继承或取证不完整时执行对应门禁。

### 作业预算与聚合复用

常规夜间 CI 由 Platform CI 和 Release and T2 gates 各自于北京时间 01:17 从默认分支 `main` 自然触发。各作业使用本次事件的 `github.sha`，巡检以每个 Run 的 `head_sha` 和实际步骤为准。GitHub 可能延迟触发，各工作流之间如遇主线前进，分别记录各自的提交。Platform 定时运行平台一致性。前端、Go workspace、Execution online 和 Python Runtime 从最近一次成功的 Platform 自然定时主线祖先累计差异，按与 push 相同的输入选路。产品构建沿独立的累计镜像验证基线选路。Release/T2 定时从最近一次成功的同工作流自然定时主线祖先累计差异，按与 push 相同的门禁输入选择实库与 CLI。失败或取消的定时轮次不推进基线，无成功基线时运行全量以建立基线。Online T4 在北京时间 00:07 独立调度。签名发布、官方介质认证、手工容量和 MySQL Hosted 验收按各自原入口，MinIO 固定源构建缓存按 Infra 输入触发。

有成功定时基线时，先按累计差异选择，再对同一工作流、同一主线提交的最新 push 轮次逐项核实实际执行。只复用同仓库 main、同一 Ubuntu Runner 环境、真实检出和对应测试步骤均成功的作业。Go 全仓与 CDC JVM 分开核实，前端矩阵逐模块核对准备、适用的浏览器安装、测试构建及摘要。Release 仅复用独立输出、无矩阵、固定 Make 入口并完整执行的已登记实库。摘要保留来源链接。取证失败、步骤未执行、作业失败或取消时继续原验证，不以整轮结果替代单项证据。首次全量、手工、发布、两项必需状态、完整平台、镜像与 Hosted 保持原规则。

Monitor Trace、MinIO 观测和 Monitor 数据库入口不消费 CSV 插件实现与测试。CSV 仍走 Go、格式、导入导出及实际读取该插件的实库。Execution online 对 CSV 插件和 Release 选路维护文件按标准入口及夹具依赖判断，保留直接引用和混合改动。独立 Go T1 不因 Release 编排、T2 登记测试或仅改变其他选择逻辑而展开，实际 Go 选择入口和共享实现变化仍执行。

<a id="frontend-deterministic-job-budget"></a>

前端登记作业保留完整 Git 历史供选路和证据核对。矩阵中的 `frontend-deterministic` 只检出待测提交（深度 1），保留完整工作目录，默认预算 20 分钟。

| 门禁 | 总预算／并行边界 |
| --- | --- |
| System `make test-system-frontend` | 20分钟，两个 Playwright Worker 按文件运行，同文件用例保持顺序。 |
| Monitor `make test-monitor-frontend` | 40分钟，单Worker。 |
| Console `make test-console-frontend` | 30分钟，两Worker按文件并行，`fullyParallel: false` 保文件内顺序。 |
| GeoPython `make test-geopython-workflow` | 60分钟，四隔离pytest Worker／worksteal，见下述约束。 |
| `Platform consistency`／`make test-platform` | 60分钟，含冷Swagger准备、完整门禁与退出清理。 |

总预算含准备、测试、构建和清理。Context／HTTP 夹具隔离，Vite 仅服务源码，端口、缓存与证据归标准入口。禁止删例、放宽期限或增重试。Monitor 20／30 分钟取消、Console 三次 20 分钟超时（`40254270886`、`40254922673`、`40255039253`）维持原判。

模块或变更选择器与镜像选择器一同维护，且前端矩阵和平台范围判定未变时，执行完整选择器专项，含镜像选择测试。混入业务文件仍按原规则选择。

主线单次合并推送时，Go、Connect CDC、Python、Runtime 和镜像选路共用一次 PR 作业查询。只复用同仓最新轮次中实际检出树、有序双亲与本次合并一致，且 Ubuntu 环境、门禁摘要、执行步骤及 Make 命令均核实成功的作业。强推、证据缺失或不一致时保留原验证。选路摘要记录实际复用来源。

- Go 全仓与 CDC JVM 分别核对成功步骤及 Go 版本。Runtime 复用 AI、Math、Model3D、Spark、SuperMap、Raster Mosaic、Document 和 PointCloud 的完整验证，后两项同时要求原生测试。Jupyter 独立作业保留原选路。
- GeoPython 仅在同树 PR 的同一作业明确选择完整范围、依次通过 NetCDF 原生组合和无筛选参数的完整 GDAL 回归时复用。核对 Python 版本、GDAL 与 Arrow 两种加载顺序及版本、两条 Make 命令各自的 pytest 通过结果。曲率、直方图、栅格夹具专项和证据不完整的作业不抵扣主线验证。
- Common Python、Agent 离线评估和 Copilot 后端按作业分别复用，核对实际 CPython 主次版本和完整测试命令。Common Python 要求 pytest 成功汇总，允许现有可选依赖的一项跳过。Agent 要求干净检出、报告版本与实际检出提交一致，场景契约、评估与持久化、Common Python 均通过。Copilot 要求 PostgreSQL 15 容器启动、健康和清理成功，连接指向独占测试库且 pytest 无跳过。缺证时只保留对应的已选作业，不影响前端、实库选路和定时验证。
- System、Develop、Transfer 的 Go T1 按模块独立复用，核对各自 go.mod 指定的工具链、Node 主版本、完整模块命令及实际通过的包。Connect CDC 单独核对 Go、Temurin 17、完整管理门禁及成功摘要，要求实测停采、越权恢复拒绝、原位点恢复和丢失位点拒绝。任一项缺证时保留该项原选路。
- 镜像复用要求已有主线基线，累计清单未扣除在途服务。优先核对当前 PR 完整计划与累计清单。若仅覆盖本次变更，可再核对紧邻的上一次主线合并。前一份完整计划须覆盖当时的累计清单，后一份须覆盖两次合并之间的全部受影响服务，重叠服务以后者为准。两份并集须恰好等于本次累计清单。涉及构建公共输入、工具链或镜像验证定义变化，或任一证据不全时，不合并复用。每份分别核对检出树、有序双亲、完整计划摘要、实际有序清单、Node 主版本、Go 版本、编译、临时仓库、镜像验证及适用的 Jupyter 隔离。复用仅免去本次构建，不推进主线镜像基线。定时和手工验证规则不变。
- 主线再合入一次无镜像输入的变更时，可复核前一条 PR 的完整计划，或按上条规则复核前两条 PR 的完整计划。仅限新增或修改 `NARRATIVE_DOCUMENTATION` 下的普通 Markdown，或仅修改前端登记及其测试（可附本规范，登记脚本须通过前端选择签名不变检查）。须核对第一父提交与推送起点、未过滤的 Git 差异和文件模式、前后累计清单完全同序且本次未选中新镜像。最多跨过一次这样的合并，不向前复用其他作业，不推进镜像基线。

Execution online 在主线单次合并推送命中后，申请 Runner 前核对同仓最新 Platform PR 的实际检出、代码树、双亲、比较基线、Ubuntu 环境、Node 主版本、Go 工具链和所有准备、执行及摘要步骤。主线按原始差异重新计算本次完整的 Make 命令。仅当 PR 实跑成功且唯一记录的命令与本次命令逐项同序一致时复用整项作业，并记录来源链接。专项不得替代全量或其他专项，不能拼接多次结果。证据不全、命令不同及定时任务仍按原规则执行。该规则不缓存 Make 子目标或 Hosted 结果。

等高线夹具和 Hosted 模拟测试从栅格、矢量拓扑两个入口提取到共享依赖时，只有逐字还原原命令及其余 Makefile 后才按两个测试入口选路。Release 检查工作流中所有 Make 入口的依赖，Common Python、Agent 离线评测和 Copilot 分别检查自身目标的依赖。未引用这些目标的作业不因这次提取启动。显式登记的输入、混合变更中的其他文件和无法识别的命令仍按原规则验证。

Online聚合只沿Make依赖图串行复用分发／选择／栅格血缘观察／等高线夹具与 Hosted 模拟测试／登记，同进程共享目标执行一次、独立Owner仍完整可达；禁跨运行结果缓存、环境分支跳过或重复实现。登记负例先验有效基线再移除普通依赖边，`.PHONY`／`.NOTPARALLEL` 不是执行依赖；原JavaScript语法预检仍为首个串行依赖，保持失败阶段。独立Job／聚合各按原期限与重试语义。Online 登记在同一进程内按完整源码内容复用 Make 依赖和 Python 引用候选解析。每次校验重新读取文件内容和工作树清单，并按所属文件位置解析候选，保留变更后重新校验的能力。

GeoPython使用现有公开 `ubuntu-24.04` 四CPU Runner（[规格](https://docs.github.com/en/actions/reference/runners/github-hosted-runners)），不升规格或预算。完整pytest收集集合与串行相同、每例执行一次，NetCDF前置子集仍独立；pytest-xdist只为测试依赖，Worker独立临时目录／动态端口，无共享可变文件或产品服务。`--max-worker-restart=0` 禁崩溃重启，失败／不完整均阻断，不放宽资源／像元／耗时／清理；产品Gunicorn仍单Worker，本地优化与Linux完整Job证据分开。

PR 或主线推送仅修改已有的 `engines/geopython-workflow/test_online_raster_fixture.py` 时，Platform 保留预检与 Online 登记，GDAL 运行该文件及导入其夹具的 `test_raster_image_export.py`。Execution 按 Make 依赖运行实际读取者，无法确认时执行完整入口。前端无直接引用时免登记。GeoPython 根目录测试仅在确认 Dockerfile 未复制时排除镜像构建，累计范围内的运行时代码仍须构建。混合改动、增删、无有效基线、定时及手工触发保留原有平台与 GDAL 验证范围。

### 按作业输入选路

Job 输出一行 `ADDP_CI_GATE_RESULT ` JSON，记录 workflow、事件、workflow SHA、run、attempt、Job、gate。`selected` 为选择，`job_status` 为摘要当时状态，`gate_outcome` 为实际门禁，`failure_stage` 为已识别阶段。Platform consistency 与通用前端矩阵接入步骤及失败阶段，未知值为 JSON `null`。最终状态、步骤时间与无摘要取消查 Actions API；T4 产品 SHA 查场景报告。

| 消费者 | 选择依据 | 不能被替代的门禁 |
| --- | --- | --- |
| Go workspace／T1 | 跟踪的 Go 模块、`go.mod`、Common、直接读取夹具 | 实库、T2、T4 仍独立选路 |
| 前端与浏览器 | 共享包、模块页面、翻译、夹具和 `test:e2e` 声明 | 浏览器门禁和构建分别取证 |
| Execution Online | Make 子目标、脚本导入、观察器和夹具 | 真实产品、数据库和 Hosted T4 |
| Release/T2 | `ADDP_T2_INPUT_FILES`、服务、Compose、迁移和门禁脚本 | Hosted-only、owner-managed 和发布认证按声明隔离 |
| 产品镜像 | Dockerfile、ignore、上下文、基础镜像和输出 | 镜像成功不证明业务或发布认证 |
| 格式与栅格 | 实际读取的格式规范、算子、GDAL 夹具和原生来源 | 独立格式、GDAL、Hosted 和页面验收分别记录 |
| Monitor／搜索／存储 | 各自登记的脚本、来源、Compose 和模块依赖 | 采集、页面、真实来源和权限验收不合并 |

仅修改已有的 K3s Lima 观察脚本、对应单测或 `scripts/prod/k3s-release.md` 时，PR、主线推送和本地 `make test-changed` 保留空白、文档链接、Python 与构建登记，执行 `make test-k3s-release`。增删、改名、模式变化、混入其他文件或无有效基线时保留完整检查。

Workbench 顶层 `CLAUDE.md` 不因目录归属启动实库，显式登记和混合代码仍按实际输入验证。Catalog 两个搜索引擎的内部命中解码和候选批量常量不触发前端登记或前端矩阵。前端直接读取、响应契约和访问控制变化保留验证，Go、搜索实库、数据库和镜像独立选择。

PR、主线推送与本地 `make test-changed` 对仅修改已有模块选路单测、Manager PostgreSQL 模拟测试及已核对的 Online 独立测试文件按消费者取并集。文件与命令由 `scripts/test/platform_test_scope.py` 登记。保留空白、Python 登记、镜像脚本语法与构建登记。模块选路单测保留前端登记，Manager 保留模拟测试、T2 登记和独立实库选路。Online 共用一次登记与分发器测试，按改动执行 Elasticsearch、Meta 扫描、Orchestrator、OceanBase 或 TiDB 的原有确定性目标。Execution 作业命中这些 Online 测试时沿 Make 依赖保留所有消费者，无法覆盖全部输入时执行完整入口。文件增删、共享夹具、未知路径、混合业务改动、定时、手工及缺少基线时沿用原规则。专项失败直接阻断当前检查，不作为完整平台或 Hosted 验收证据。

- Platform 复用 Go 全仓与产品构建的选路作业，同时选择 System、Develop、Transfer 的 Go T1 和 Connect CDC 鉴权作业，随后并行运行选中的门禁。三个 Go 作业沿用各自的 Owner 和共享输入。Connect 实库门禁在 PR 和主线 push 中按相同路径检查 Connect 构建上下文、凭据准备、System 与 Transfer 后台、Common 和门禁自身输入。根 Makefile 的改动能定位到独立测试目标时，只按 `test-transfer-connect-management` 及其依赖判断该文件的影响。共享设置、无法定位的改动和其他直接输入仍触发实库验证。工作流输入诊断与执行失败诊断的四个专用源码及测试文件仍由 Go 工作区和模块门禁验证。只有工作流中的 Connect 作业和上游输入均未变时，才排除该工作流路径。仅改独立 Runtime、Go workspace 或平台检查分支时，Connect 仍核对差异读取和 PR 基线逻辑，混合改动继续按其余输入选择。主线 push 比较推送前后两端的完整差异，不只检查最后一次提交。推送前提交缺失、全零或不属于当前提交的祖先时保留完整 Connect 验证，差异解析失败须显式报错。定时和手工事件仍执行完整 Connect 验证。
- 前端矩阵和 Runtime 仅在根 Makefile 有变更时调用测试目标解析器。仅调整该解析器的函数体或其专用正则时，由选路测试验证。混合改动继续按实际文件和当前 Make 目标依赖选择，共享设置或无法确定影响范围的 Makefile 改动保留完整检查。
- Execution online、生产者登记、Common Python、Agent 和 Copilot 在同一 Platform 选路作业内按各自输入选择。Release/T2 工作流文件自身不触发 Common Python、Agent 离线评估和 Copilot 后端测试。各自的 Platform 步骤、共享准备和混合改动中的代码仍按依赖选路。Copilot 的 PostgreSQL service 随其作业选择。Runtime 作业分别使用共享选择步骤的独立输出。Spark 确定性测试读取 Spark Runtime 和 Common Python，SuperMap 协议测试读取自身 C++ 源码和无 SDK 的 SGM 准入测试输入。其他引擎的改动各走自身门禁。有基线的定时与 PR、推送共用输入规则，无基线和手工全量保留全部 Runtime。选择器失败或缺少合法布尔值时，上游作业失败。纯说明文档仍走文档 T0。

- Release/T2 的后台选择排除前端专属路径。实际跨界消费沿 gate 的 `ADDP_T2_INPUT_FILES` 回接：System IAM 编译并验证 Workbench／Portal 浏览器登录和授权，Monitor Trace 使用 Console 取证夹具。RustFS 按原生 Provider、持久化、Notebook 和各后端消费入口验证。共享引擎审批初始化的行为由共享前端单测及授权浏览器门禁验证。混合变更对各路径分别判断，保留实际影响。
- 通用及专用前端作业仍选中共享前端源码的真实消费模块。前端作业不根据实库夹具登记扩散。Common 下的 Go 源码和测试按 Go 模块依赖选择后端验证。前端矩阵不沿 Go 依赖扩散，混合改动仍按其余输入选择。Develop 浏览器实际读取 Common TOML 翻译，用于核对受保护规则的拒绝提示。现有 Go workspace、产品构建和插件登记验证编译、装配与插件元数据。
- Apache Kafka 原实库门禁按部署、Kafka 和 Transfer DLQ 的登记输入选路。它只编译对应包及其依赖，其他插件包和通用插件组的变更由原 Go 与插件登记检查验证。公共 Go 协议、依赖锁及 Kafka 运行配置仍触发真实 Broker 门禁。Spark 两项原生门禁同样按已登记的 Doris、Spark 及对象存储插件依赖选择。
- 通用前端矩阵按共享翻译的实际消费者选择。两份 Common JSON 同时只新增同一批普通连接字段说明，且每个键由引擎描述符的 `LabelKey` 声明时，保留 System 动态连接表单、Agent 的模块登录夹具及引用这些键的前端。其余变更逐路径独立选择。删除或修改既有消息、单边新增、未登记或无法解析的差异仍走共享影响选择。Develop 浏览器继续核实已有导出保护文案，跳过仅新增其他引擎提示的 TOML 差异。生产镜像选择沿原入口，main 夜间与全量手工运行覆盖完整前端矩阵。
- Common 前端授权表仅新增一条普通字面量模块路由，且对应模块路由已登记时，选择 Console、该模块和引用该路由的其他前端。路由授权行为、既有条目、共同消费或混合输入的影响分别按实际差异选择。
- 共享前端引擎审批初始化按变更前后直接导出函数的引用解析前端消费者，并通过现有模块影响规则保留浏览器夹具的依赖。共享运行时代码新增消费、导出声明无法识别或源文件变动无法读取时，沿共享包影响选择。同行的其他前端、共享构建输入和产品镜像继续按现有规则分别选择。
- Raster Mosaic GDAL 在申请 Runner 前按 Manager 独立 Runtime、Manager 后端调用、GDAL 原生准备、Python 测试环境和门禁配置选择。单独的前端改动由前端门禁验证。全量手工和首次无基线时继续运行原 GDAL 测试。
- NFS 发布和 StarRocks 准入按各自的 Go 测试包、仓内依赖、夹具和门禁控制文件选择。新增其他引擎的纯翻译键由对应引擎验证。StarRocks 命中时在 amd64 和 arm64 上执行；夜间保留两类门禁，原手工准入和发布标签范围继续适用。
- 新增或扩大合并前门禁时，在对应登记或规范中说明实际输入、可检测故障、与既有验证的重叠及必须在合并前获得结果的原因。只需主线后置验证或显式全量验收的组合沿对应入口，不为说明文档或无消费的共享目录变更增加即时验证。
- 只涉及外部表格格式契约、读取器及对应说明的 PR，在 Platform consistency 的原前置检查后运行 `make test-format-documentation`。完整 Go 工作区、产品构建和受影响的实库门禁继续按原选择执行。涉及具体模块接入、权限、迁移、共享依赖或 CI 编排的混合改动执行完整平台一致性；主线 push、夜间及手工检查沿用现有范围。
- 权限、迁移、公共契约与核心业务保留直接验证，同一提交的等效验证只运行一次。夜间回归记录实际执行的提交及失败证据。
- 在分配受影响作业的 Runner 前完成选路；选择失败或结果未知时阻断。用 PR 就绪到相关门禁通过的排队和执行时长、Runner 实跑分钟及重复申请次数、相关门禁通过到合入的时长评估效果。

构建与安全门禁中，`CLI product gate (macOS Keychain)` 和 `System IAM gate (PostgreSQL 15)` 由实际装包和 PostgreSQL 作业提供必需状态，发布标签等两项完整结果，CLI 另归档 wheel。正常选路明确不适用时才能在非发布轮次跳过。选路失败、缺失、取消、测试未执行或证据不足时不能报告成功。`make test-workflow-security` 命中 IAM、发布工作流或审计脚本时执行，失败阻断必需状态。

### Workflow 的职责与变更闭包

Workflow 负责触发、选路、Runner、工具链、独占 Service、标准入口、预算、并发和证据。业务 SQL、夹具、启停、清理和断言由 Make、Owner 或模块门禁负责。自动发现不重复建立手写清单，`make test-platform` 负责核登记。

一次变更涉及模块、门禁、依赖、构建或 suite 时必须闭合这条链路。

**Owner 断言与安全 → 根 Make → 发现／影响选择或 suite 登记 → workflow／报告 → 规范与模块文档**

| 层级 | 必须保持的契约 |
| --- | --- |
| T0 | 文档空白、链接、锚点和登记事实，仅已登记且无其他消费者的纯说明变更走快检 |
| T1 | 确定性单元、Go、Python、前端或 Online 编排，明确环境和命令 |
| T2 | 真实数据库、Provider、Compose、原生来源和独占资源，记录实际运行与清理 |
| T3 | 受控页面或浏览器证据，记录入口、身份、版本和覆盖范围 |
| T4 | 按场景规定的环境、正式身份、实际部署、真实权限和产品链路验收，单列 Hosted 范围 |
| T5 | 发布、镜像、介质和认证，按发布入口和必需状态认定 |

永久排队、始终跳过、接开发环境的占位 workflow 不能交付。

`ADDP_T2_SERVICES`、`ADDP_T2_OWNED_SERVICES`、`ADDP_T2_HOSTED_ONLY` 和 `ADDP_T2_OWNER_MANAGED` 按下述归属登记。Compose 项目、版本 tag/digest、卷、孤儿容器、PostgreSQL disposable 库名和清理归属必须一致。Hosted-only 和 owner-managed 不得被普通 workflow 或聚合入口越权调用。

前端产品镜像登记测试按其读取的 `scripts/build/build-images.sh` 和 `scripts/build/push-images.sh` 选择消费者。发布清单与离线导出脚本 `scripts/prod/release-images.py` 由平台的 `make test-compose-release` 验证。Ontology 的部署实库门禁仍按已登记的发布输入触发。

- T2：凡 `ADDP_T2_SERVICES` 声明（包括后续新增数据库），须同时根Make、`test-integration` 串行聚合、共享影响选择与带摘要Job；实际Service存在、版本tag及sha256固定，不按数据库种类分支登记。
- Spark 暂存发布与原生联邦 T2 按各自的 `ADDP_T2_INPUT_FILES`、执行工作流和 Make 目标选择。联邦门禁保留隔离 Compose、原生探针、权限和结果契约。纯文档断言迁入独立 Make 前置目标时，沿该目标及原调用方选路。手工全量及无成功基线的定时入口保留全量覆盖。实际消费前端的 RustFS 和 System IAM 沿各自登记选中。DuckDB 扫描器在 Release/T2 选路时同时核对引擎范围与扫描器的实际输入，两者命中后才申请 Runner。
- `main` 单次合并推送时，Release 选路作业一次查询同仓 PR 的最新运行，逐项复用独立实库验证。范围为 Spark 暂存发布与原生联邦、HDFS、Redis 键和核心缓存、TiDB、Neo4j、FalkorDB、Manager MongoDB、RustFS、Monitor Trace、openGauss、Doris 与 ClickHouse 定点数、OceanBase、Monitor Redis 数据源、NFS 完整文件发布、Business Redis 和 Monitor MinIO 观测。后三项还核对全部准备、摘要及适用的证据上传步骤。要求相同 Ubuntu 环境、同轮成功作业及摘要、实际检出提交的源码树与有序双亲一致，并核实工作流的全部执行步骤成功。RustFS 包含 Notebook 存储，Trace 包含 Python 准备与隔离生命周期。只对已按路径选中的作业记录来源并免去重复执行。缺少证据、取消或失败时执行原门禁。PR、定时、手工、发布标签和必需状态不使用这份 PR 证据。
- Common MySQL 与 RustFS 在分配 Runner 前按门禁登记、实际 Make 目标及自身和共享工作流配置选择。跨模块编译和夹具输入用门禁脚本内的 `ADDP_T2_EXECUTION_INPUT_FILES` 补充到该作业，不将它们重新归为整个 Common 模块的变更。MySQL 在同一次选路中生成 16 项测试的适用清单，非空才启动同一个作业，步骤按清单调用原 Make 入口。独占实例的 Compose 输入、System 和 Manager 编译输入、Model 指标和四个保护 Owner 分别归入实际消费步骤。MySQL 和 RustFS 只编译直接测试包的 `*_test.go`，不因依赖包的测试或 Common 独立命令触发。共享运行代码、模块依赖和门禁公共输入保留覆盖。RustFS 保留对象存储、持久化、导出、Notebook 和实际后端消费链。PR、主线推送和有基线的定时共用规则，首次无基线定时、手工全量和发布标签保留全量执行。
- Monitor 指标矩阵在分配 Runner 前生成。节点恢复和目录发布在 Go 编译前转入各自的 Python、Compose 与真实容器验证，按 `ADDP_T2_CASE_INPUT_FILES` 选择。其余九个用例按 Monitor 与门禁输入选择。Gateway 控制面只编译 `internal/metricscontrol` 及其依赖，登记 Gateway 的模块依赖文件、控制面和配置包，路由发现和代理连接改动由 Gateway 自身验证。Common 引擎和格式插件实现（`common/engine/plugins/`、`common/format/plugins/`）仅在门禁显式登记时触发指标用例，共享接口及其他输入仍按原规则选择。CDC 动态准入查询和 Gateway 指标控制面实际编译共享 Go 翻译。全量手工及首次无定时基线时选择全部 11 个用例。只有选择成功、明确未选中且矩阵已跳过时省去对应汇总 Runner，缺输出及选中矩阵异常仍阻断。
- Monitor 的 Redis 专用采集 T2 只按自身 Go 编译输入、Redis 和 Valkey 夹具、采集生命周期及工作流编排选路。Monitor 数据库与 MinIO 观测分别按自身登记输入和模块共享依赖选择，MinIO 仍保留 Business 触发。仅其他观测门禁的脚本或夹具变化不触发这两项。发布标签、手工全量及首次无定时基线保留真实采集检查。
- Common 和 Business 的单 Redis 夹具、Inference PostgreSQL 夹具在启动前按 Compose 固定来源和摘要仅拉取缺失镜像。仅拉取明确返回 `toomanyrequests: Rate exceeded` 或 `toomanyrequests: Data limit exceeded` 时保留首错，错开 5～14 秒再拉一次。其他错误或再次失败直接退出。启动禁用隐式拉取，初始化和业务断言不重试，沿用原清理和时限。
- Redis 原生键和核心缓存 T2 按各自的产品包、模块依赖、隔离服务及执行夹具选路。原生键在 Meta 仅测试 `internal/scanruntime`，用 `GOWORK=off go list -deps -test ./internal/scanruntime` 核对登记依赖。核心缓存仍验证 Meta 服务层的执行锁。Monitor 观测为业务和基础设施两个 Redis 实例准备同一固定摘要镜像，另取 Valkey，准备失败即停止。核心门禁先从登记的 Compose 文件准备本轮所需的摘要镜像，再分阶段创建隔离服务，启动时复用已准备镜像。仅验证切换时只准备切换阶段镜像。核心缓存使用固定提交的身份夹具及本仓配套补丁，当前分支的在线场景命令由其直接测试和 Hosted 验收覆盖。
- MySQL 聚合作业中的 System 启动与 Source Grant 子项分别按编译输入、隔离服务、迁移和实际验收脚本选路。命中任一子项时聚合作业可启动。Release/T2 手工全量、发布标签及首次无定时基线保留两项。
- OceanBase、Doris、openGauss 的原生 Provider 门禁按各自 Go 测试包的依赖、依赖锁和外部夹具选择，沿原入口验证真实数据库契约。OceanBase 的受保护读取测试通过 `dbbridge` 编译共享插件组。Doris 和 openGauss 沿各自包依赖验证，三者保留实际编译的共享 Go 翻译及全量手工覆盖。
- GaussDB 双架构只读 Provider 在创建 Runner 前检查 `test-common-gaussdb` 的 Go 测试依赖、官方介质和一次性夹具。业务模块或无关插件变更由各自门禁验证。选中后执行两种架构。
- 仅新增其他引擎的简单提示时，声明实际验证引擎的原生门禁及 Monitor 指标门禁可复用 Go workspace 的编译覆盖，跨组件实源组合由 Release/T2 全量入口执行。仅限 Common 两份现有 TOML 中新增 `engine.<引擎>.<消息>` 的普通字符串。修改或删除已有消息、添加认证或其他域的提示、无法读取或解析、以及涉及当前受测引擎的提示，仍沿当前轮门禁选择。混合改动的其他输入逐项判断。
- T2 登记的 Dockerfile 同时覆盖它同名的 `.dockerignore` 后缀文件。构建登记按 Docker 的优先级检查输入，优先使用 Dockerfile 专用规则。
- T5：声明 `workflow_job` 时，统一检查只经 `test-release` 分发、仓外证据及共享摘要，不按产品类型增加检查路线。
- NFS：`make test-common-nfs-unit` 为确定性，`make test-common-nfs-publication` 为独占Hosted Linux amd64原生export协议T2。`ADDP_T2_HOSTED_ONLY`／`ADDP_T2_NATIVE_LIFECYCLE` 必须声明，后者是 `ADDP_T2_INPUT_FILES` 中真生命周期源码；不冒充Docker、不进本地集成。Release/T2 按 NFS 门禁声明的输入选择，记录实跑、摘要和原证据且拒 Skip；准备未知保留业务残留报告，夹具最终销毁另记，不代授权或T4。

### 辅助 macOS 定时巡检

`make local-ci` 仅在日常macOS的独立巡检checkout复用已有T0–T3，辅助GitHub反馈，不替required checks、不跑T4/T5。依赖准备是编排，断言仍归根Make／Owner。

| 边界 | 必需行为 |
| --- | --- |
| 源码／基线 | 干净main，无tracked／untracked改动；只fetch／fast-forward，不reset/clean。首轮完整确定性＋已登记集成，之后以上次成功SHA为 `BASE_REF` 跑 `make test-changed`；每新SHA另 `make build BUILD_ARGS=--force` 验全部Linux二进制。失败不推进基线，下轮重试同提交。 |
| 范围／同步 | 默认同步origin/main＋增量；`--full` 全量、`--no-fetch` 不fetch/FF，可组合 `make local-ci LOCAL_CI_ARGS="--no-fetch --full"`；`--check-only` 独立且禁组合。日志与 `latest-summary.txt` 分列 `scope`／`remote_sync`，不将“不拉取”记作增量。 |
| 项目／PG | 只启停持久 `addp-infra`，不删其卷／全局prune／操作他项目；PG仅 `addp_test`／`addp_iam_test`、集成串行。巡检MySQL／OceanBase唯一项目 `addp-local-macos-ci`，成败中断均删除两服务。 |
| MySQL | 固定MySQL8、无卷、`127.0.0.1:13306`，确定性／编译前健康；外层只传本地作用域标记，连接只在 `test-common-mysql-data-protection` 内生成，不入根.env／传其他Owner或接Business／生产。 |
| OceanBase | 固定digest的CE4.4.2 LTS、无卷、`127.0.0.1:12881`，同样预先健康；先清继承 `ADDP_TEST_OCEANBASE_*`，不读根.env。`common-oceanbase-gate.sh` 仅按本地标记生 `addp_oceanbase_disposable` 参数，不接Business／生产。 |

日志／成功SHA／锁存Git内部状态目录，不入工作树或泄漏Token／可复用凭据。

### OceanBase 平台库候选三节点实库门禁

独立选型使用 `ADDP_INFRA_DATABASE_PROVIDER=oceanbase`。System、Gateway 和离线引导共用 MySQL 协议参数，服务端必须是 OceanBase。

离线先执行 `make test-platform-oceanbase-cluster-runner`。它检查编排、阶段顺序、凭据边界和缺失结果时的失败行为。Go 的 SQLite 双连接用例核对计数与分页的一致性，驱动测试用进程内连接核对取消、断连和会话初始化。上述结果不能证明分布式事务、实际执行计划或选主成功。

三节点组合验收按结果文件逐项核对，缺少要求的子例或只输出 SKIP 均不算通过。

- `common-ready.log` 中检查实际字符串比较和中文排序、JSON 类型和微秒精度、外键引用与并发删除的四种提交组合。四分区表按每批 256 行写入 8193 行，验证末批、回滚后空表、提交读回和排序分页。建表使用部署身份，运行身份只操作数据。
- `transaction-recovery.log` 分别核对事件和状态写入后回滚、提交前后丢失响应、死锁与锁等待超时。命名锁的持有者断连后必须确认接任者取得互斥权并且仅一条提交生效。ODP 故障窗口内另核对原连接池、锁交接及执行资源，保留切主后的首次读结果。
- `claim.log` 要求 `query_results` 通过，核对授权过滤后的聚合、关联、窗口排名、JSON 字符串、continuous 键缺失与 JSON null 的区别、按创建时间选取最新根及同时间戳翻页。保留队首、续页、过期恢复、授权计数和授权分页五条查询的实际执行计划。另在 `source-plans.log` 记录 1 项与 128 项资源的计划。检查索引列顺序，保留优化器选择，不固定小数据集的扫描方式。
- System 的 clean 和 resume 均核对注册目录查询及外键拒绝。clean 另核对身份生成列与摘要、并发创建、重复授权及事务回滚。Manager 大字段和整体替换由 `manager-search` 模式单独验证。

同一租户分开创建行存、列存和行列混存的四分区表，读回建表定义，在节点间执行相同写入、回滚和提交，校验精确小数聚合、排序分页及点查，随后只在本次独占租户执行一次 `ALTER SYSTEM MAJOR FREEZE`。要求新冻结版本高于写入后的基准、已完成版本追平且无错误。合并完成及故障选主后分别读回复核。该用例验证表定义和可见结果，不据此推断实际扫描路径或性能。

全库验收使用同提交、同架构的 `full` 正式发布制品，固定 `ADDP_INFRA_DATABASE_PROVIDER=oceanbase`，在独占环境执行 `ADDP_TEST_OCEANBASE_SYSTEM_HTTP=all-owners make test-platform-oceanbase-cluster`。从 `dist/compose-release/manifest.json` 核对产品提交、选型与不可变镜像 ID。Common 和 System 先执行空库及中断续办，复用这两库，其他 20 库必须为空。按正式入口顺序经 ODP 调用 Go 和 Python 安装命令两次，Agent 和 Copilot 分别用仅有运行凭据的进程验证空库拒启、首次安装后写入、重复安装后读回。两轮均通过 ODP 用运行账号逐库确认版本非零、无 pending，建表须被拒绝（1142）。从三节点比对版本、列、索引、触发器和存储过程，前后无漂移。仅在独占 Agent 库复用原迁移摘要篡改与恢复测试，分别验证启动和安装拒绝错误历史。随后对 11 个模块逐项执行已有的 14 个 TestInstalled 业务用例，使用 ODP 运行身份，拒绝缺失、跳过及失败。结果记入 domain-results.txt，预编译模式按用例名提供对应的 .test 文件。再沿 System/Gateway 实际 HTTP 验收。此模式不代表其余服务已启动，不替代模块业务或全量重启。固定制品需在验收前按正式发布流程准备；容器只使用隔离网络及本地已加载镜像。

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

**Meta 表组对照（可选，仅限独占空库）**。在上述 `meta-scan` 入口分别设置 `ADDP_TEST_OCEANBASE_META_LAYOUT=baseline` 和 `grouped`，使用同一提交、镜像和资源配额，分别从空集群开始。未设置时保留原流程。`baseline` 保留安装器默认布局，要求四张表的 Leader 分布在多个节点。`grouped` 仅由本轮夹具在正式安装完成后、启动 Meta 前把 `meta_item`、`authorization_basis_revisions`、`data_item_changes`、`catalog_feed_position` 加入一个 `SHARDING='NONE'` 表组。部署脚本和运行账号不变。盘点前检查四表和五个索引各有三区完整副本、唯一 Leader，实验组要求 Leader 同节点。盘点结束后比对前后两份布局，保留 tablet、日志流和节点，不能仅凭表组名推定位置。

每轮让一个写连接直连数据项 Leader，另一个直连其他节点，第三节点核对结果。按 `meta-layout.json` 对照最后一轮不同目录的租户行等待、首次更新至提交响应的耗时（两段相加），以及两个事务各两条 800 行 UPDATE 的 `RPC_COUNT`、耗时和重试数。以最后一轮造数的整批 INSERT 分隔早前的故意回滚与重做。审计缺失、事务或节点不匹配、布局变化均拒绝计入对照。审计不导出原始 SQL，统计不含每个目录最后的单行更新，不叠加触发器内层计数。比较前核对产品、SQL 标识、各节点负载和清理结果。分开报告本地及远端写入，不能用整轮时长或单次采样推断稳定收益。

`ADDP_TEST_OCEANBASE_SYSTEM_HTTP=meta-worker-failover make test-platform-oceanbase-cluster` 复用 Meta 扫描、ODP 和本轮独占业务源。两个单槽 Worker 使用正式 120 秒租约和 30 秒续租周期。先确认一个 Worker 领取、源查询等待，再在续租前停止 common.task_executions 的 Leader。单独记录选主、ODP 查询间断和数据库时钟下的租约变化。跨过初始到期点后必须仍由原实例、原尝试和原租约持有，放行后只允许一次完成。再由 Gateway 提交一次独立扫描验证恢复后的领取。比对两个执行的事件、终态、源查询次数及业务读回，禁止把观测中断当成租约到期。ODP、应用和两个 Worker 均须保持原进程。若原任务按期失效，只在确认单次领取、实际截止时间和明确的过期错误码后，继续独立核对新任务能否执行。新任务成功也必须保留原任务失败和整轮非零退出。

`ADDP_TEST_OCEANBASE_SYSTEM_HTTP=manager-search make test-platform-oceanbase-cluster` 在同一隔离场景正式准备 Manager 与 Security 空库并以各自运行账号启动。Meta 经 Gateway 提交一次 PostgreSQL 源扫描并将两张表投影到独占 Meilisearch 索引。另一名普通租户用户起初无法看到两张表，取得两笔精确读授权后实际翻页。撤销其中一笔授权后复用旧游标须返回 409，新查询只显示仍有授权的表，直接读取索引确认两条物理文档和原序号均保留。证据包含各模块数据库版本、固定制品、源扫描、索引内容、授权结果及隔离资源清理。System 在 OceanBase 的源授权迁移中使用字节相等校验路径节点类型，避免 JSON 字符串与存储过程局部变量的隐式排序规则冲突，并按 JSON 数组序号读取各段，确保授权指纹使用完整路径。旧触发器在新触发器装妥并核验后退役。

System 主体授权锁阶段只安装 `principals` 和主体锁相关 DDL。固定 Go Linux 构建镜像编译启用 CGO 的测试程序，程序从首节点直连三台 OBServer，仅使用本轮 `system` 库的读写账号。`system-iam-principal-locks.log` 保存 `TestOceanBasePrincipalAuthorizationLocks` 中通过正式仓储或数据库触发器执行的撤权验证，核对并行授权读、撤权等待、无关主体写入和提交后的版本。

主体锁通过后，门禁撤销该阶段的账号并重建本轮空 `system` 库。部署账号渲染并安装租户角色撤权所需的前置 DDL，录入独占夹具。`system-iam-tenant-revocation.log` 记录正式撤权 owner 的超权拒绝、降回只读后续办、跨节点撤权与回滚。门禁还要求 OAuth 读取与撤权、OAuth 陈旧授权快照拒绝、租户初始化与管理员保护、成员与主体生命周期四个子例分别通过。

正式数据库安装阶段使用同一 System 安装与版本核验实现，每种模式重新创建本轮空 `system` 库并使用独立的部署与运行账号。`system-installation-clean.log` 保存首装与重复准备。`system-installation-resume.log` 保存 IAM 修订提交因受控错误中断、运行账号拒绝待安装修订、OAuth 种子事务回滚以及续办与重复准备。两种模式核对完成修订及运行账号不能建表。System HTTP 启动和整站业务沿各自验收入口验证。

原生物理恢复是显式可选的独占三节点演练，见[备份恢复与搜索迁移](../../../scripts/infra/docs/备份恢复与搜索迁移.md#oceanbase-独占三节点原生恢复演练)。普通 PR 只验证编排、错误拒绝和归属清理。实库必须单列实际产品提交、制品、三节点证据和清理结果。

**全量部署停启对照。** 在已具备 OceanBase 独立选型的版本，使用同一干净 Git 检出、正式 `full` 发布清单、外置 ODP 和已授权的独占部署。首装后运行正式健康检查并等待 Worker 注册，再执行第一条取证命令。由部署操作者在获准的窗口执行 `scripts/prod/stop.sh`、不带部署和引导凭据的 `scripts/prod/start.sh` 及 `scripts/prod/health-check.sh`，就绪后执行第二条。两次使用同一绝对目录，首次必须不存在。

```bash
ADDP_TEST_OCEANBASE_RELEASE_PHASE=installed ADDP_TEST_OCEANBASE_EVIDENCE=/绝对路径/新证据目录 make test-platform-oceanbase-cluster
ADDP_TEST_OCEANBASE_RELEASE_PHASE=restarted ADDP_TEST_OCEANBASE_EVIDENCE=/绝对路径/新证据目录 make test-platform-oceanbase-cluster
```

这两个阶段只读取既有发布和容器，跳过集群创建与清理。核对镜像 ID、数据库进程的统一连接配置和运行身份，经 Agent 容器内正式 Common 客户端抽查 MySQL 模式、强读、READ COMMITTED、部署时区和 utf8mb4，核对 22 个逻辑库的已提交修订及列、索引摘要。按写入租约的会话时区判断到期，恰好到期即失效。要求独占部署的 5 个 Worker 与有效注册逐一对应，不允许其他主机的旧注册仍然有效。两份 JSON 只记录脱敏结果，重启后要求平台和 Runtime 容器、Worker 注册换代，发布清单、连接目标摘要和库结构保持不变。此处不验证外置集群物理身份或每个应用会话，不能替代正式健康检查。

`make test-platform-oceanbase-cluster-runner` 随平台一致性核对编排和失败时的归属清理。原 OceanBase Business 源端及 Hosted 消费门禁沿已有入口运行。

仅调整 OceanBase 集群和本机 VM 验收脚本、对应单测及配套 CI 说明时，Platform 通过构建登记步骤调用 `make test-changed`，执行空白与文档检查、Python 和构建登记、集群编排及已登记的 VM 单测。新增 VM 测试入口必须能还原为原 Makefile，其他共享改动按正常依赖选路。集群脚本变动保留 Common OceanBase Provider 实库检查。上述检查不能证明本机三节点或 Hosted 验收通过。平台预检范围不覆盖 Go、Runtime、前端和镜像各自的输入判断。

## 交付与完成标准

实施前识别受影响T0–T5及入口／CI闭包。交付前运行最小充分标准门禁：

```bash
make test-changed
```

指定 Owner 用 `make test-module MODULE=<module>`，已提交区间用 `make test-changed BASE_REF=<ref>`。环境受限列未验项、原因及对应既有 CI。

完成须同时满足：唯一标准入口且旧变量／旁路删除；Owner／层级／数据身份边界明确；本地／CI／登记／文档同步；真实执行、不借旧进程或错误环境；产物只在系统临时目录／CI Artifact，仓库无残留。

### 本机 OceanBase 三节点备用验收

ARM64 macOS 主机可用独立 Lima Linux VM 执行三节点验收。创建时分配 8 vCPU、48 GiB 内存和 80 GiB 磁盘，关闭主机目录挂载。准备端将 `ADDP_OCEANBASE_VM_PRODUCT_DIR` 指向同一干净提交的 Linux ARM64 发布目录，运行 `bash scripts/test/platform-oceanbase-local-vm-package.sh <新包目录>`。打包前核对 System、Gateway、Manager、Meta、Meta Worker、Security 的目标平台和提交，离线引导工具从该提交单独构建。包内包含源码快照、清单、镜像、产品及八个集群测试程序，覆盖 Common、System、Manager 和 Meta。

运行前确保独占 VM 只有一个校时来源。曾在 guest 的 chrony 与 Lima 同时校时期间，观测到约每 10 秒回拨 280 毫秒，触发 OAuth 令牌家族的认证时间晚于创建时间约束。入口在镜像加载前连续观察 12 秒，发生回拨即停止并保留 `clock.txt`。入口不会更改系统时间或校时服务。此检查只证明采样窗口内的情况。若出现 3819 或跨节点读写异常，核对运行期间的时钟记录及数据库行版本，保留首个失败，禁止重放写入。

运行端指定 `ADDP_OCEANBASE_VM_PACKAGE` 和尚不存在的 `ADDP_OCEANBASE_VM_EVIDENCE`，执行 `bash scripts/test/platform-oceanbase-local-vm.sh`。入口校验 SHA256SUMS、ARM64 镜像和测试程序，使用包内源码根目录和清单的提交默认执行 `manager-search`。可用 `ADDP_TEST_OCEANBASE_SYSTEM_HTTP` 选择 `0`、`1`、`failover`、`odp-failover`、`meta-scan` 或 `meta-worker-failover`，仅 `1` 可配合 `ADDP_TEST_OCEANBASE_RESTORE=1` 做恢复演练。全量 owner 验收另需正式发布清单和镜像。只归档本轮集群证据并检查容器、网络和卷残留，仅停止本轮启动的 VM。每轮解包到 VM 新目录，退出时删除本轮输入。

Model3D 使用配套的 ARM64 zlib 转换器与工作流镜像。固定源码 `3a88c967b` 的 ARM64 发布候选为 `linux-arm64-zlib-20261219`，按打包脚本中的两个镜像摘要核对，保留旧标签和归档供回退。后续源码新增的算子需要在对应版本重新构建和验证。无网络转换器先独立转换固定 OSGB，校验预期 SHA-256。业务对象和平台成果使用不同的临时 RustFS 实例。普通租户用户经 Gateway 触发 GLB 生成，核对 Meta 和 Manager 领取及完成事件、OceanBase 结果行、运行时执行记录、血缘及 Gateway 分段与完整下载。独立读取 Manager 桶中对应的对象，要求字节与下载内容一致且摘要等于独立转换结果。删除任务和成果后核对内容不可访问、对象缺失和资源零残留。报告为集群归档内的 `manager-model3d.json`，单独导入镜像不计通过。

平台一致性执行 `make test-platform-oceanbase-cluster-runner test-platform-oceanbase-local-vm-runner`，用替身验证编译与预编译两条入口的程序清单、退出码、取证和清理。三节点业务仍需独立实跑。
