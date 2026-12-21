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

固定 Redis HTTP 夹具、Notebook 存储编排及其 Go 探针、Online 全量登记由 Platform consistency 的 `make test-online-runner` 执行一次。它们的源码、测试和构建输入仍走 PR／push 的完整平台检查，定时和手工运行也执行。独立 Execution online 作业继续检查 Graph/Cleanup 与相关观察器和分发，使用同一 Make 入口与 10 分钟预算。在有比较基线的 PR、主线推送和定时检查中，`manager/docs/` 下的 Markdown 仅在该入口或其依赖实际读取时触发此作业。其他变更文件独立判断。两个作业分别报告实际结论。任一受影响作业失败或取消时，沿该作业继续核验。

Platform consistency 在 PR 合并引用上先检出合成提交和双亲（深度 2），按实际第一父提交比较。缺少双亲时选路失败。文档、镜像专用和其他专项保留浅检出。其余事件和引用仍检出完整历史，独立构建选路作业继续保留累计基线。

完整平台检查中的格式文档校验用 `GOWORK=off` 编译 Common 并读取格式规范。仅在 PR 或推送有有效差异，且只涉及 CI 与测试脚本、计划或测试规范、模块后端 Go 文件、经登记核对的 Platform 历史对象准备时，才省略这一项。Common、格式规范、Makefile、Go 环境、未知路径、定时及手动全量检查保留校验。单独的外部格式专项和本地默认入口不变。

完整 Platform consistency 通过 `make test-platform-checks` 首先执行 `make test-common-frontend`，使用根 Node 版本，失败即终止该作业。本地可用同一入口单独验证共享前端契约。纯文档快检按已有选路执行。PR、主线推送和有基线的定时检查复用文档 T0 与书稿的纯变更判定，命中时不分配 Frontend CI registration Runner，原文档或书稿门禁照常执行。混入前端或 CI 输入时仍校验前端登记。System Cleanup PG实际消费Hosted唯一观察器，须经 `ADDP_T2_INPUT_FILES` 登记观察器／支持／机器契约；改名同步真消费者，无旧别名。

PR 自动触发并选中前端登记时，登记按 PR 分组，前端矩阵按 PR 和模块分组。同组新作业到达时取消旧作业。新矩阵未选中的模块不会触发替换。手工重跑、主线推送、定时和手工派发按运行 ID 隔离，其他门禁保留各轮结果。

`Frontend CI registration` 在同一 Runner 上按已有共享影响选择生成前端矩阵，并记录本轮选中及跳过的模块。矩阵仅为选中的模块申请 Runner。模块来自 Git 跟踪的前端包，浏览器需求来自已有 `test:e2e` 声明。空选择跳过矩阵，登记或选路失败、取消时保留上游终态，矩阵随依赖阻断。选中作业沿原 Make 入口、浏览器证据和时限执行。

`main` 单次合并推送时，在路径选中后、展开矩阵前，Asset、Catalog、Graph、Meta、Service 的无浏览器前端测试与构建，以及 Agent、Console、Develop、Inference、Manager、Orchestrator、Quality、System 的独立浏览器门禁可沿用同仓 PR 的成功结果。浏览器门禁还须核实 Chromium 安装步骤与命令、模块对应的浏览器入口和参数、唯一一组 Playwright 的实际执行数与全部通过数一致，以及构建命令。Develop 使用指定配置，Orchestrator 沿用路由门禁的排除条件，其余模块的完整门禁不带筛选参数。核对最新一轮实际 Runner、准备与测试步骤、锁定安装、Node 主版本、Make 目标和成功摘要，并验证实际检出提交与主线合并提交的双亲及源码树一致，覆盖工作流、构建入口和依赖锁文件。摘要逐项列出来源作业。前端与 Release 实库共用的 PR 作业日志下载只跟随 HTTPS 跳转，跨主机不转发令牌。下载失败只报告作业编号、阶段、状态码或错误类别，不输出令牌、签名地址和响应内容。缺证据的模块照常执行，其他浏览器、PR、定时和手工验证沿用原规则。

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
- GeoPython 仅在同树 PR 的同一作业明确选择完整范围、依次通过 NetCDF 原生组合和无筛选参数的完整 GDAL 回归时复用。核对 Python 版本、GDAL 与 Arrow 两种加载顺序及版本、两条 Make 命令各自的 pytest 通过结果。曲率、直方图专项和证据不完整的作业不抵扣主线验证。
- Common Python、Agent 离线评估和 Copilot 后端按作业分别复用，核对实际 CPython 主次版本和完整测试命令。Common Python 要求 pytest 成功汇总，允许现有可选依赖的一项跳过。Agent 要求干净检出、报告版本与实际检出提交一致，场景契约、评估与持久化、Common Python 均通过。Copilot 要求 PostgreSQL 15 容器启动、健康和清理成功，连接指向独占测试库且 pytest 无跳过。缺证时只保留对应的已选作业，不影响前端、实库选路和定时验证。
- System、Develop、Transfer 的 Go T1 按模块独立复用，核对各自 go.mod 指定的工具链、Node 主版本、完整模块命令及实际通过的包。Connect CDC 单独核对 Go、Temurin 17、完整管理门禁及成功摘要，要求实测停采、越权恢复拒绝、原位点恢复和丢失位点拒绝。任一项缺证时保留该项原选路。
- 镜像复用要求已有主线基线，累计清单未扣除在途服务。优先核对当前 PR 完整计划与累计清单。若仅覆盖本次变更，可再核对紧邻的上一次主线合并。前一份完整计划须覆盖当时的累计清单，后一份须覆盖两次合并之间的全部受影响服务，重叠服务以后者为准。两份并集须恰好等于本次累计清单。涉及构建公共输入、工具链或镜像验证定义变化，或任一证据不全时，不合并复用。每份分别核对检出树、有序双亲、完整计划摘要、实际有序清单、Node 主版本、Go 版本、编译、临时仓库、镜像验证及适用的 Jupyter 隔离。复用仅免去本次构建，不推进主线镜像基线。定时和手工验证规则不变。

Execution online 在主线单次合并推送命中后，申请 Runner 前核对同仓最新 Platform PR 的实际检出、代码树、双亲、比较基线、Ubuntu 环境、Node 主版本、Go 工具链和所有准备、执行及摘要步骤。主线按原始差异重新计算本次完整的 Make 命令。仅当 PR 实跑成功且唯一记录的命令与本次命令逐项同序一致时复用整项作业，并记录来源链接。专项不得替代全量或其他专项，不能拼接多次结果。证据不全、命令不同及定时任务仍按原规则执行。该规则不缓存 Make 子目标或 Hosted 结果。

等高线夹具和 Hosted 模拟测试从栅格、矢量拓扑两个入口提取到共享依赖时，只有逐字还原原命令及其余 Makefile 后才按两个测试入口选路。Release 检查工作流中所有 Make 入口的依赖，Common Python、Agent 离线评测和 Copilot 分别检查自身目标的依赖。未引用这些目标的作业不因这次提取启动。显式登记的输入、混合变更中的其他文件和无法识别的命令仍按原规则验证。

Online聚合只沿Make依赖图串行复用分发／选择／栅格血缘观察／等高线夹具与 Hosted 模拟测试／登记，同进程共享目标执行一次、独立Owner仍完整可达；禁跨运行结果缓存、环境分支跳过或重复实现。登记负例先验有效基线再移除普通依赖边，`.PHONY`／`.NOTPARALLEL` 不是执行依赖；原JavaScript语法预检仍为首个串行依赖，保持失败阶段。独立Job／聚合各按原期限与重试语义。Online 登记在同一进程内按完整源码内容复用 Make 依赖和 Python 引用候选解析。每次校验重新读取文件内容和工作树清单，并按所属文件位置解析候选，保留变更后重新校验的能力。

GeoPython使用现有公开 `ubuntu-24.04` 四CPU Runner（[规格](https://docs.github.com/en/actions/reference/runners/github-hosted-runners)），不升规格或预算。完整pytest收集集合与串行相同、每例执行一次，NetCDF前置子集仍独立；pytest-xdist只为测试依赖，Worker独立临时目录／动态端口，无共享可变文件或产品服务。`--max-worker-restart=0` 禁崩溃重启，失败／不完整均阻断，不放宽资源／像元／耗时／清理；产品Gunicorn仍单Worker，本地优化与Linux完整Job证据分开。

### 按作业输入选路

按实际消费者选择 Job，分别核对工作流登记、macOS 和 OceanBase 预算。

<a id="workflow-的职责与变更闭包"></a><a id="辅助-macos-定时巡检"></a><a id="oceanbase-平台库候选三节点实库门禁"></a>[CI作业选择与专项预算](CI作业选择与专项预算.md)

## 交付与完成标准

实施前核对 T0–T5、Owner、数据身份及 CI 登记。交付前跑 `make test-changed`，已提交区间用 `make test-changed BASE_REF=<ref>`，指定 Owner 用 `make test-module MODULE=<module>`。环境受限列未验项、原因和对应 CI。

标准入口唯一，移除旧变量与旁路，同步本地、CI、登记和文档。不得借用旧进程或错误环境。产物限系统临时目录或 CI Artifact，仓库零残留。

### 本机 OceanBase 三节点备用验收

ARM64 macOS 主机可用独立 Lima Linux VM 执行三节点验收。创建时分配 8 vCPU、48 GiB 内存和 80 GiB 磁盘，关闭主机目录挂载。准备端将 `ADDP_OCEANBASE_VM_PRODUCT_DIR` 指向同一干净提交的 Linux ARM64 发布目录，运行 `bash scripts/test/platform-oceanbase-local-vm-package.sh <新包目录>`。打包前核对 System、Gateway、Manager、Meta、Meta Worker、Security 的目标平台和提交，离线引导工具从该提交单独构建。包内包含源码快照、清单、镜像、产品及五个集群测试程序。仅 `meta-scan` 专项另需 Meta 的 `service.test`。

运行端指定 `ADDP_OCEANBASE_VM_PACKAGE` 和尚不存在的 `ADDP_OCEANBASE_VM_EVIDENCE`，执行 `bash scripts/test/platform-oceanbase-local-vm.sh`。入口校验 SHA256SUMS、ARM64 镜像和测试程序，使用包内源码根目录和清单的提交执行 `manager-search`。只归档本轮集群证据并检查容器、网络和卷残留，仅停止本轮启动的 VM。每轮解包到 VM 新目录，退出时删除本轮输入。

Model3D 使用配套的 ARM64 zlib 转换器与工作流镜像。无网络转换器先独立转换固定 OSGB，校验预期 SHA-256。业务对象和平台成果使用不同的临时 RustFS 实例。普通租户用户经 Gateway 触发 GLB 生成，核对 Meta 和 Manager 领取及完成事件、OceanBase 结果行、运行时执行记录、血缘及 Gateway 分段与完整下载。独立读取 Manager 桶中对应的对象，要求字节与下载内容一致且摘要等于独立转换结果。删除任务和成果后核对内容不可访问、对象缺失和资源零残留。报告为集群归档内的 `manager-model3d.json`，单独导入镜像不计通过。

平台一致性执行 `make test-platform-oceanbase-cluster-runner test-platform-oceanbase-local-vm-runner`，用替身验证编译与预编译两条入口的程序清单、退出码、取证和清理。三节点业务仍需独立实跑。
