# ADDP CI 与交付规范

[返回测试与验收总入口](../addp测试与验收规范.md) · [触发与基线](#发布路径选择与调度) · [预算与复用](#作业预算与聚合复用) · [专项选路](#按作业输入选路) · [交付](#交付与完成标准)

## 适用范围与判定原则

Workflow 按实际消费者选作业，管理 Runner、工具链、预算与证据。Owner 通过标准 Make 入口管理业务断言、夹具、启停与清理。新增或调整门禁按[登记闭包](CI作业选择与专项预算.md#workflow-的职责与变更闭包)核对。

| 判定点 | 处理 |
| --- | --- |
| 能否确定影响范围 | 没有可靠基线或不能排除影响时保留完整检查。选路执行失败、缺输出、布尔值非法或上游状态未知时阻断。 |
| 是否需要运行 | 明确不适用才可按 `selected:false` 跳过。命中后若按规则复用，逐项列出实际成功作业的来源。取证不足就执行原门禁。 |
| 能否认定通过 | 核对实际步骤、终态、超时、清理与零残留证据。排队、取消、跳过、未执行和仅有聚合摘要均不计通过。文档检查、本地回归、CI、实库、浏览器、Hosted 与发布认证分别认定。 |

Job 输出一行 `ADDP_CI_GATE_RESULT ` 加 JSON，含 workflow、事件、workflow SHA、run、attempt、Job、gate。`selected` 记选择，`job_status` 记生成摘要时的状态，`gate_outcome` 记门禁结果，`failure_stage` 记已识别的失败阶段，未知值填 JSON `null`。Platform consistency 和通用前端矩阵按步骤定位失败。终态、步骤时间和无摘要取消查 Actions API，T4 产品 SHA 查场景报告。

## CI 编排与登记

### 发布、路径选择与调度

[Platform CI](../../../.github/workflows/platform-ci.yml) 与 [Release/T2](../../../.github/workflows/release-and-t2-gates.yml) 在申请业务 Runner 和展开矩阵前选路。[变更门禁](../../../scripts/test/changed-gate.py)与[模块选路](../../../scripts/ci/select-module-gate.py)按完整差异（含重命名前后路径）、共享依赖、Owner 登记、Make 目标、工作流和直接引用取并集。记录输入、跳过原因、命令和结果链接。

| 入口 | 比较与执行范围 |
| --- | --- |
| 目标为 `main` 的 PR | 合成提交与第一父提交比较，缺双亲则失败。本地显式指定分支提交和基线时取 merge-base。 |
| 主线 push | Platform 和 Release/T2 各自从最近成功的主线 push 祖先比较到当前头，覆盖被替换轮次仍存在的变化。产品镜像沿用独立累计计划。 |
| 自然定时 | 北京时间 01:17 两个工作流各以 `github.sha` 对比自身最近成功的定时主线祖先，按 push 规则累计选路。失败或取消不推进基线，首次全量。延迟时逐 Run 核对 `head_sha` 与实际步骤。 |
| 手工与专用入口 | 手工全量沿原范围。Online T4 北京时间 00:07 独立调度并保留资源锁。签名发布、官方介质认证、手工容量和 MySQL Hosted 各走专用入口。 |

**主线累计差异。** 每个工作流在选择作业中查一次本仓同工作流最近 100 条成功主线 push，从当前头的第一父链定位事件 `before`，从该点往前取最近的成功提交。原始 `before`、实际基线与来源 Run 分开记录。排队、失败、取消和当前轮次不推进基线。强推、初次推送、无法确认祖先或历史查询不可用时告警并全选。累计范围覆盖多次推送时，不能用末次 PR 的同树结果免除前序验证。连续失败会扩大下一次验证范围，需跟踪首败并修复。

**检出深度。** Platform consistency、Platform 构建与测试选路、Release/T2 选路仅在 PR 合并引用首步用深度 2，其余引用和事件取完整历史。两组选路仅把首步的这一深度调整视为下游等价，仍验选路和登记，版本、凭据及其他步骤照常比较。文档、镜像及专项可保留浅检出。完整平台检查缺历史来源时告警并补取，失败即停。备用目录仅供完整检查，保留当前与历史来源的哈希、锚点、算法和权限核对。新增读取须登记并以浅检出回放。

**排队与替换。** 自动 PR 的 Platform 与 Release/T2 工作流按 PR 分组，同一 PR 的新头会取消旧头的排队或运行轮次，GitHub 保留旧日志和取消状态，required checks 只按当前头核对。前端登记和矩阵仍按 PR 与模块分组，未选模块不触发替换。主线按工作流分组。Platform 保留正在执行的一轮和一个等待位，新的推送只替换等待中的轮次。等待轮次获得执行机会后，重新查找最近成功的主线祖先，累计被替换轮次仍存在的差异。上一轮失败时基线不前移。Release/T2 仍允许新推送取消旧主线轮次。标签推送、定时和手工派发按运行 ID 隔离。工作流取消时，FTP、NFS、StarRocks 和 Monitor 指标汇总作业响应取消，保留作业内的清理和证据上传。有效轮次中选中的指标用例未完成时，汇总仍须失败。

**快速反馈层。** `PR fast feedback` 只执行 Git 空白、构建登记、前端与 T2 登记、真实 Platform selector 的 dry-run 和受影响文本语法检查，并验证自身脚本。它有独立的同 PR 最新头替换、失败日志和 10 分钟启动窗口，不申请业务数据库、浏览器、镜像或外部介质 Runner。该检查在仓库保护规则显式加入前只作快速反馈，不能替代 Platform、Release/T2 或权限、迁移、公共契约和实际消费者门禁。深度工作流继续独立运行并保留失败、取消、跳过和未执行证据。将其加入 required checks 前，须先回放普通后端、前端、工作流、共享代码和未知范围 PR，确认快速检查可发现的故障边界与深度缺口。

同仓自动 PR 首轮在展开前端和 Monitor 指标矩阵前核对当前 PR 头。只有当前头是本轮头的后继，同一 PR、同一工作流已产生编号更大的首轮，且仍在排队或运行，旧轮才省去对应矩阵并记录新轮链接。新轮按完整差异重新选路。节点恢复、目录发布、前端登记、CLI 和 IAM 各自判断。分叉、查询失败、重跑或强制执行均保留原检查。

**合批复用。** 仅对从实际基线连续合入 2～5 个原头、检出树与承载头相同的自动 PR，试行复用 Service 非浏览器前端。只有一项合入改动涉及该前端，且原头与合树之间的差异全部可证明不影响测试和构建时才采用。核对工作流公共配置和矩阵作业、Service、Console、共享前端、依赖锁、Node 和 Make 入口。确认原 PR 唯一主线基线、检出树和双亲，核首轮成功、实际安装、完整测试无跳过、构建与摘要，记录原作业链接。证据不完整、未知路径或多项共同修改时照常执行。合批复用不向主线传递为同树实跑结果。

#### 文档选路

`make test-changed` 和 Platform consistency 共用 `documentation_only`。文档 T0 只查 Git 空白、相对链接、Markdown 锚点与 Actions 引用格式。PR、push 和有基线的定时轮次仅命中已登记文档或书稿时免前端登记 Runner。Execution 直接读取、Runtime、实库与累计镜像仍独立选路。

PR 和 push 的普通 Markdown 由 Platform 选路作业在首次检出时执行同一套文档 T0。仅在比较基线有效、范围为纯文档、检查与整个选路作业都成功时，才免去第二次排队和检出。书稿、部署指南、Business README 和带非 Markdown 附件的改动保留原入口。冻结来源、混合代码及不明范围沿各自门禁验证。选路失败时保留失败并运行 Platform consistency。

| 输入 | 范围与例外 |
| --- | --- |
| 指定文件 | 工作流设计、栅格与矢量算子、资源目录、元数据、安全、观测及[数据类型与格式能力规范](../addp数据类型与格式能力规范.md)按路径登记。内置格式 `docs/spec/builtin-formats/` 与技术栈不套用格式规范快检。**本篇须与《CI作业选择与专项预算》同改才可纳入快检**。 |
| 协作与叙述文档 | 根及湖南、国能项目 `AGENTS.md`，根及已登记一级目录 `CLAUDE.md`（含 scripts、Workbench）不按目录触发 Execution 或实库。叙述性 Markdown 限 `docs/plan/`、`docs/spec/testing/scenarios/`、`docs/spec/testing/evidence/`。`docs/books/` 走书稿入口。 |
| 模块说明 | `scripts/test/changed-gate.py` 逐文件识别已登记模块协作说明、专门规范和历史记录。整批均属已核实说明时，只移除目录推断的责任模块。保留原始差异供 Business 命令、Execution 的 Make 依赖、Go 夹具、显式 T2、Runtime 和产品镜像独立判断。混入代码或未知路径时保留原目录判断。命中冻结来源或缺少冻结清单时保留完整平台检查。 |
| GeoPython 算子目录 | 上述说明批次含 `engines/geopython-workflow/operators/README.md` 时，PR 和 push 在 GDAL 环境跑 `test_operator_metadata`，保留直接 COPY 的产品镜像。专项不作完整回归证据。混入算法、其他未核实输入或无法确定基线时保留原有完整回归。 |
| `orchestrator/docs/参数化模板说明.md` | 单改或与 `docs/plan/` 同改走 T0，不按目录触发 Orchestrator、Quality、前端登记或 Execution。保留 T2 登记和直接消费检查。 |
| `business/README.md` | 纯说明另跑 `make test-business-readme`，也是 `test-business-config` 的前置。PR 与 push 共用路径登记和 Runtime 排除规则。 |
| `docs/guide/addp部署和开发步骤.md` | 单改或只与已登记的 `docs/` Markdown 同改，PR、push 和本地另跑 `make test-dev-environment` 核实先 `make dev-doctor` 再启 Infra，并用单体解包测试核对内嵌手册命令和链接。 |

未登记、混入实现或迁移的改动按实际依赖选择。新增消费者要同步登记并验证选择器。

### 独立作业与构建登记

独立 Job 按各自选路结果并行。选路回归逐例隔离 Git 仓库。单例内可复用源码未变的选择器，源码变化后重新加载。前端比较按仓库、固定提交和消费者复用语法树摘要，分支引用每次重新解析。`make test-platform` 依次执行以下两步。

1. `make test-platform-preflight` 只需 Git、Bash、Make、Python。核 Python、选路与构建登记，覆盖连续相关提交、共享依赖、无关文档、重命名、错误基线和失败或取消。`make test-main-publication` 在临时 Git 仓库和远端验证显式续办、基线变化、命令失败与锁竞争。
2. 完整 `make test-platform-checks` 仅在同作业完整预检成功后复用变更选路回归。Online 与拓扑容量共用分发、引擎登记和 Go 夹具，独立入口保留各自依赖。正文先核执行存储测试夹具和保护投影表归属，再用根 Node 版本执行可独立运行的 `make test-common-frontend`，失败即停。随后核 Go、Swagger、登记、构建与已选夹具。仅在该目标内移动前两项检查时，保留同批 CI 改动所需的 Online 范围。[专项](#按作业输入选路)只证明实际执行的子集。

`make test-workflow-security` 在临时 venv 用固定 zizmor 1.28.0（auditor／medium）离线扫描 `.github/workflows/release-and-t2-gates.yml`，禁止自定义配置及忽略项。安装、收集或扫描失败均阻断，退出清除环境。

`make build-images` 是产品镜像唯一调度入口，最多两路。按 Dockerfile、专用 ignore、构建上下文和打包目录选服务。版本、基础镜像、公共准备或输出变化选完整镜像组。前端按锁安装，根 Node 版本变化选全部前端镜像。入口负责基础镜像预热、日志隔离、失败汇总、中断进程与临时目录清理。

新增单个前端 Dockerfile 且构建脚本只在服务数组内新增一条同模块登记时，由 Dockerfile 选中新镜像，其余输入照常叠加。要求基线唯一、文件模式符合约定、当前登记唯一且移除该行能逐字还原构建脚本。其他脚本改动仍全选。

新增独立 Python 后端单测时，移除该模块的固定 unittest 入口及其在 `.PHONY` 和 `test` 中各一次的登记后，根 Makefile 须与原文件逐字节一致。编译、镜像选择与构建、Node 检查、临时仓库及 Jupyter 隔离入口均须为独立直接命令，才可仅按其余变更选择镜像。模块测试和权限验证仍按实际输入执行。

Manager Hosted 的 Infra MinIO 缓存仅按 Infra 输入精确命中。键绑定 Linux amd64、缓存脚本、解析后的镜像、Compose 构建定义、Dockerfile、专用 ignore、放行源码的 Git 跟踪文件和执行权限。新 Runner 须热验 Compose 构建、Dockerfile RUN 及 Server/mc 二进制摘要。缺热验、归档损坏或构建失败均阻断，部署前删除转移归档。

<a id="frontend-deterministic-job-budget"></a>

### 作业预算与聚合复用

总预算含准备、测试、构建与清理。以下 Platform 作业运行于 `ubuntu-24.04`，其余作业按 workflow 登记。

| 作业 | 分钟 | 执行边界 |
| --- | ---: | --- |
| System、Develop、Transfer 各自的 Go CI runner | 20 | 按模块 `go.mod`、Common 及 Owner 输入跑 Go T1，不启动实库、个人服务或 T4。 |
| Connect CDC authorization、Production owner registration | 各 20 | 分别验证 Connect 授权与生产者登记，独立出结果。 |
| Execution online CI runner | 10 | Graph/Cleanup 编排、准入、报告、恢复和登记等确定性检查，未选须输出 `selected:false`。 |
| Frontend CI registration | 10 | 同一 Runner 用完整历史、Git 跟踪包和共享影响生成矩阵，列出命中与跳过。空矩阵跳过，登记或选路失败、取消则保留上游终态并阻断矩阵。 |
| `frontend-deterministic` | 默认 20 | 深度 1，完整工作目录。`make test-system-frontend` 两个 Playwright Worker 按文件并行，文件内顺序执行。 |
| `make test-console-frontend` | 30 | 两个 Worker 按文件并行，`fullyParallel: false`。 |
| `make test-monitor-frontend` | 40 | 单 Worker。 |
| `make test-geopython-workflow` | 60 | 四 CPU 公开 Runner（[规格](https://docs.github.com/en/actions/reference/runners/github-hosted-runners)），四个隔离的 pytest Worker，worksteal 调度。 |
| Platform consistency | 60 | 含冷 Swagger 准备、`make test-platform` 所选范围和退出清理。 |

- **浏览器**　隔离 Context 与 HTTP 夹具，Vite 仅服务源码，标准入口管理端口、缓存和证据。不得删例、放宽时限或增加重试。Monitor 20／30 分钟取消、Console 20 分钟超时（`40254270886`、`40254922673`、`40255039253`）保留原判。
- **系统依赖**　Platform、Release/T2 直接使用 APT 或经 Playwright 安装 Chromium（含 IAM 的 Workbench）时默认只读 Runner 的 `ubuntu.sources`。仅已选 Console、Develop、Manager 可在一次性 Runner 核对 `mirror+file` 后将镜像列表指向 `https://archive.ubuntu.com/ubuntu/`。保留套件、组件、密钥、签名校验和完整 `playwright install --with-deps chromium`。更新或安装失败即停，清理临时 APT 配置。
- **GeoPython**　NetCDF 前置子集独立执行。完整 pytest 与串行收集集合一致，每例一次。pytest-xdist 仅作测试依赖，独立临时目录与动态端口，不共享可变文件或产品服务。`--max-worker-restart=0`，失败或收集、执行不完整即阻断。资源、像元、耗时及清理要求不变。产品 Gunicorn 仍单 Worker，本地结果与 Linux 完整 Job 分列。

#### 主线复用 PR 证据

仅 `main` 非强推的单次合并，在选路命中后、展开矩阵或申请对应 Runner 前逐项核实。第一父须为推送起点，同仓 PR 最新轮实际检出树与有序双亲须和合并提交一致。核查工作流、依赖锁、构建入口、Ubuntu 环境、实际准备与执行步骤、命令、日志和成功摘要。Platform consistency、Go、Connect CDC、Python、Runtime 与镜像共用一次 PR 作业查询。摘要逐项链接来源，缺证只重做受影响项。

- System IAM 核对固定 PostgreSQL 镜像、工具链、实库门禁、原生准备、只读复核、缺校验和拒绝、显式恢复和容器清理。
- MySQL 核对固定镜像、准备、清理和逐项 Make 命令。主线重算用例，与同一个 PR 作业实际通过的有序清单完全一致才复用。
- Monitor 指标在 PR 和正常主线合并中，若剔除已隔离插件后仅 `common/client`、`common/dataitem/authorizationfacts` 包内的 Go 文件影响 Monitor，且未命中显式登记输入，只运行编译 `internal/service` 的 HTTP 质量、进程告警、主机资源、文件系统告警。连续提交和合批均按当前完整差异判断。其他指标输入、手动和定时仍按原范围执行。
- Monitor 主线按本次重算的四项或九项整体复用。每项核实 Go 版本、实际 Make 命令、场景参数和成功摘要，HTTP 还须有预算通过、输入未变、清理完成及报告上传证据。同一轮所需场景和汇总全部通过才跳过这组，缺项、取消、跨轮拼接或矩阵不明时按原选路执行。节点恢复和目录发布保留独立选路与实测。
- Common、Develop、Catalog、Asset、Quality、Transfer、Model、Standard、Monitor、Orchestrator、Service 的 PostgreSQL 完整作业须核实工具链、固定服务镜像、容器准备与清理。逐库核对 MySQL 和 PostgreSQL 安装命令、两次启动的结构摘要一致、安装断言及后续模块实测。Common 完整结果须含 Graph 双库安装及 SDX 用例，单独 SDX 不能覆盖完整作业。Asset 核迁移、授权履约、分类与并发发布，Quality 核历史保留、授权沿袭与 Orchestrator 方案引用，Transfer 核审批、导出保护、写前脱敏与读取隔离。只复用本轮完整成功作业，不拼接不同轮次或抵扣其他模块。
  - Service 另核 MySQL 消费目录、两库的目录和接管断言，以及 PostgreSQL 门禁脚本声明的全部用例，含执行保护、角色选择与消费契约迁移。只抵扣独立 Service PostgreSQL 作业。
  - Model、Standard、Monitor 另核前置 MySQL 业务用例，再分别核授权与物化、对象存储切换、完整监控与通知。Monitor 的 PostgreSQL 证据不能抵扣指标、Trace 或 Redis。Orchestrator 在 MySQL 安装步骤中核执行可靠性，在 PostgreSQL 核迁移、调度、进程异常退出和追踪事务。
- 搜索按实际命令和成功步骤区分完整与专项。逐项核对 Elasticsearch、Meilisearch、权限隔离及零残留。完整作业还须有 Asset 和分布式 Spark 结果，可覆盖已验证的 Catalog 和 Manager。专项只覆盖实际通过的模块。
- Platform consistency 等待已有的构建选路，仅当双方均为完整平台、比较基线一致、格式文档均未收窄，且预检、历史来源、环境准备、正文和汇总均通过时，才核对 Online 范围。PR 历史来源准备和正文的两份有序目标清单必须一致，与主线本次选路逐项相同才免申请 Runner。全量只匹配全量，缺记录、重复目标或顺序不同均执行本次检查。选路失败仍执行平台检查，保留上游失败状态。

| 可复用项 | 额外核验 |
| --- | --- |
| Go workspace、模块、生产者 | 核 Go 版本。System、Develop、Transfer 分别验 `go.mod` 工具链、Node 主版本、`make test-module MODULE=<module> GO_ONLY=1` 全量及通过包。`make test-production-owner-registration` 须匹配登记的全部包。 |
| Connect CDC | 独立于 Go 全仓，核 Go、Temurin 17 与 `make test-transfer-connect-management`，实测停采、越权恢复拒绝、原位点恢复和位点丢失拒绝。 |
| 前端 | 按模块验 Node 主版本、锁定安装、Make 测试及构建。Asset、Catalog、Graph、Meta、Service 无浏览器。Agent、Console、Develop、Inference、Manager、Model、Monitor、Ontology、Orchestrator、Portal、Quality、Security、Standard、System、Transfer、Workbench 还验 Chromium 安装、入口与参数，唯一一组 Playwright 实跑数须等于通过数。Develop 用指定配置，Orchestrator 保留路由排除，其余全量无筛选。 |
| Common Python、Agent、Copilot | 分验 CPython 主次版本与完整命令。Common pytest 仅允许既有可选依赖跳过一项。Agent 须干净检出、报告版本匹配提交，场景契约、评估、持久化与 Common Python 均通过。Copilot 须 PostgreSQL 15 容器启动、健康、清理成功，连接独占测试库，pytest 无跳过。 |
| Runtime | AI、Math、Model3D、Spark、SuperMap、Raster Mosaic、Document、PointCloud 各验完整作业，后两项另验原生测试。Jupyter 独立选路。 |
| GeoPython | 同一完整 Job 先过 NetCDF 原生组合再过无筛选 GDAL，核 Python 版本、GDAL 与 Arrow 两种加载顺序及版本、两条 Make 命令各自的 pytest 结果。曲率、直方图、栅格夹具、算子目录专项不抵扣。 |
| Execution online | 主线按原始差异重算完整 Make 命令，核比较基线、Node 主版本、Go 工具链与唯一实跑记录逐项同序。只复用整项，不拼接轮次、不以专项抵全量或其他专项，不缓存子目标或 Hosted 结果。 |
| 其他 Release 实库 | 限[已登记的独立实库和对应准备、上传步骤](CI作业选择与专项预算.md#workflow-的职责与变更闭包)。 |

**局部重跑的证据追溯。** 最新 attempt 中完成早于本轮作业创建的副本，只可追溯紧邻上一轮。两轮清单须完整，同名作业各自唯一且成功，分支提交、Runner、起止时间、步骤和日志一致。核原作业轮次、摘要、检出树和有序双亲，链接原 Job。不得多轮继承。下载日志仅跟随 HTTPS 跳转，跨主机移除令牌。失败只报作业编号、阶段、状态码或错误类别，不输出令牌、签名地址或响应内容。

#### 定时复用主线证据

有成功定时基线才可在累计选路后查同仓、同工作流、同一主线 SHA 的最新 push。须同一 Ubuntu 环境、真实检出和对应步骤成功，逐项链接来源。Go 全仓和 CDC JVM 分验，前端逐模块核准备、适用的浏览器安装、测试构建和摘要。Release 仅限独立输出、无矩阵、固定 Make 入口且完整执行的已登记实库。首次全量、手工、发布、两项必需状态、完整平台、Execution、镜像与 Hosted 不套用此规则。

#### 镜像累计计划

[镜像选路](../../../scripts/ci/select-image-services.py)仅在已有成功主线基线时复用。每份计划分别核检出树与有序双亲、完整计划摘要、实际有序清单、Node 主版本、Go 版本、编译、临时仓库、镜像验证及适用的 Jupyter 隔离。仅免本次构建，不推进基线。

若已扣除在途作业中输入未变的服务，仅当剩余清单与本次合并独立重算的变更清单同序相等时，才可使用本次同树 PR 的完整成功计划。禁止向前借用，保留在途作业未验证状态。失败或取消后按原基线重新选路。

定时镜像选路有成功定时基线和完整镜像基线时，若同仓、同工作流、同一主线提交的最新 push 仍在构建部分清单，可单独核对本次合并 PR 的完整增量。须按下文第 1 条核实两段范围和构建定义，且扣除该增量后有序清单的摘要恰好等于该 push 当前轮次唯一在途镜像作业的部分计划摘要。只复用 PR 已验证的增量，剩余项记为在途，不计成功，不推进镜像基线。任一条件缺失时保留原选路。

主线推送仅修改镜像选择器 `makefile_changes_outside_image_build` 函数体及可选的对应测试、本规范时，选路规则本身发生了变化。若本次无新增镜像输入且未扣除在途服务，只可向前核对紧邻合并的 PR。须按原始差异核实文件和模式，确认工作流构建输入不变，并按全部可构建服务的登记顺序核实该 PR 的完整成功计划及实际步骤。本次清单须为该完整清单的有序子序列。不得拼接多份计划或用新规则反推旧计划，缺证时执行本次清单。

其他未扣除在途服务的情况按以下顺序核验。

1. 优先用本次 PR 完整计划覆盖累计清单。若只覆盖本次变化，可查紧邻前次合并的 PR。前份须覆盖当时累计清单，后份须覆盖两合并间所有受影响服务，重叠以后份为准，并集须恰等本次累计清单。本次 PR 验证了完整独立增量，但前一份计划缺证时，若两段范围并集及构建定义已核对，只从累计清单中扣除本次增量。其余服务按原顺序构建，标为部分计划，不推进基线。公共构建输入、工具链或镜像验证定义变更时禁止组合。
2. 可跨过一次符合下表的无镜像合并，复核前一份或按上条组合两份计划。须核第一父与推送起点、未过滤 Git 差异、文件模式、工作流输入、无新镜像及前后累计清单同序。
3. 若再前一次也未选镜像且仅改镜像选择器 `platform_pr_coverage` 函数体及允许附件，逐次满足上述核验后仅可用更早一份完整成功计划。前序查询总计最多两次，其他作业不得向前借用。

| 可跨过的单类改动 | 限制 |
| --- | --- |
| 叙述文档 | 仅新增或修改 `NARRATIVE_DOCUMENTATION` 下的普通 Markdown。 |
| 前端登记及测试 | 可附本规范，须通过前端选择签名不变检查。 |
| 选择器取证 | 镜像 `platform_pr_coverage` 或模块 `select_mysql_cases`、`scoped_selector_tree` 的函数体，可附对应测试及本规范。比较时仅允许成套增删定时取证的 `active` 关键字形参、同名实参和 `image_delta` 末尾固定的 `deferred_job` 处理。其余签名、调用、累计基线、服务选择和镜像验证逻辑须不变。 |
| Release 专项取证 | 仅模块选择器内独立的 Monitor、双库与搜索取证及其已识别的专用分支，可附对应测试及本规范。共享读取器中只排除这些作业专用的矩阵过滤、跨轮拒绝和额外校验名单。公共成功条件、检出树与双亲、步骤、摘要、日志和轮次校验有变化时重新构建。 |
| 单体部署 | 仅 `monolith/deployment.py` 的 `runtime_transition` 函数体，可附构建登记测试及《addp部署和开发步骤》。保留部署与登记检查。 |

**栅格分类算法**　PR 或主线推送仅修改栅格小斑块筛除、连通斑块编号和边界清理的算法体、登记的分类辅助函数及配套用例时，Platform 在预检后用一次 Make 验证工作流、连通编号、普通与保护及面积筛除、单轮与双轮边界清理。保留完整 GDAL 回归。函数签名、注册、共享夹具或其他文件变化不适用此专项。

### 按作业输入选路

以下是[变更选路表](#发布路径选择与调度)的专项条件。缩小范围默认仅适用于基线可靠的 PR 和主线 push 中已登记文件的原地修改。独立输入取并集，限定“仅改”的专项遇混入、增删、改名、模式变化或依赖不明时恢复原范围。专项失败即阻断。定时、手工及本地入口按各自声明执行。


#### Platform 专项

| 独立输入 | 保留验证 |
| --- | --- |
| 外部表格格式契约、读取器及对应说明 | 仅 PR 可在预检后只跑 `make test-format-documentation`，Go 全仓、产品构建和实库另选。模块接入、权限、迁移、共享依赖或 CI 编排同改走完整平台。 |
| 完整平台中的格式校验 | 以 `GOWORK=off` 编译 Common 并读取规范。仅 CI 与测试脚本、计划或测试规范、模块后端 Go 文件和已登记的历史对象准备可省此项。Common 默认保留。仅 Redis 就绪实现、对应单测与两份健康及指标说明同改时，确认前后版本均无 Common 生产代码或 builtin 测试引用 modulelifecycle 才可省此项。格式规范、Makefile、Go 环境及本地保留。 |
| Knowledge 检索 | PR 和主线推送仅改 `Knowledge.search` 异步方法体，可附现有后端单测和接入计划。保留预检、文档检查与独立 Knowledge PostgreSQL 及撤权验证。签名、装饰器、其他方法或入口变化恢复完整平台。 |
| 选路维护 | 共享前端直属单测的精确分支由选择器专项和前端登记覆盖。Release 单独识别容量测试目标的登记变化，仍核 Make 调用关系，实库脚本、直接输入及未知目标照常选路。 |
| K3s Lima 观察脚本、单测或 `scripts/prod/k3s-release.md` | 含本地 `make test-changed`，查空白、文档链接、Python 与构建登记，跑 `make test-k3s-release`。 |
| [已登记独立单测](../../../scripts/test/platform_test_scope.py) | 含本地，保留空白、Python 登记、镜像脚本语法和构建登记。模块选路单测加前端登记，Manager PostgreSQL 加模拟测试、T2 登记及独立实库选路。Online 共用一次登记与分发器，按文件选 Elasticsearch、Meta 扫描、Orchestrator、OceanBase 或 TiDB 确定性目标。 |
| Manager ORC、Avro、Feather 或分隔文本场景单测 | 语法检查及四文件测试组。Avro 仅在同一故障测试内按编码器与 codec 复用不可变字节。元数据、任务和清理逐场景独立，成功、重复编码及真实运行独立。 |
| 选择器本身 | 模块或变更选择器与镜像选择器同改，前端矩阵与平台范围判定不变时跑完整选择器专项（含镜像）。仅改 `select_platform_scope` 内 Online 目标选择函数体跑选择器与消费端登记，签名、调用条件、参数或输出变化走完整平台。 |

模块选路回归在双核及以上用两个独立进程，每个进程完成一例再领取下一例。单核或指定用例仍串行。进程失败或执行总数不符均报错。

仅改模块或变更选择器及其测试（可附本规范）且进入完整平台时，Online 保留登记和分派验证。混入工作流、历史来源准备、业务或夹具变更时沿用对应目标或完整验证。镜像选择器及测试与已登记 CI 控制文件同改时，完整平台内的 Online 按控制文件的直接依赖选路。专项计划脚本与已登记独立单测或 Manager NFS 模拟测试同改时，保留完整平台，并在 Online 控制脚本目标上追加对应模块完整入口。Execution 沿 Make 保留所有实际消费者，不能覆盖全部输入时执行完整入口。

**文档选路维护。** 前端矩阵、Runtime、独立 Python 和 Release 模块选择共用变更脚本的文档归属判定。仅调整已核实的 Markdown 清单和对应目录归属时，由平台预检验证选路，保留平台正文、冻结来源和 Go 直接读取检查。实际业务路径和显式登记输入仍独立选中。非文档路径、未识别的过滤逻辑或新增共享调用保留原范围。固定提交可复用选择器源码，移动引用先解析到当前提交。

**Make 依赖。** 前端矩阵和 Runtime 仅在根 Makefile 改动时解析测试目标，单改解析器函数体或专用正则走选路测试。等高线夹具及 Hosted 模拟测试抽为共享依赖，须能逐字还原命令和其余 Makefile 才限于栅格、矢量拓扑两个入口。Release 查工作流全部 Make 入口，Common Python、Agent、Copilot 分查各自目标。共享设置、未知命令或范围不明保留完整检查。

新增单个前端测试入口时，只有移除该模块的固定 npm 命令块和 `test` 末尾新增的依赖后能逐字还原 Makefile，且其他入口不调用 `test`，才按新增目标选择消费者。模块 Go 仍检查分派前的公共逻辑，成功返回之后的 Release 矩阵处理不触发模块 Go。混合变更按各自输入叠加。

#### Execution 与 Online

| 归属 | 直接检查 |
| --- | --- |
| Platform `make test-online-runner` | 固定 Redis HTTP 夹具、Notebook 存储编排及 Go 探针、Online 全量登记各一次。源码、测试和构建输入走完整平台，定时与手工保留。公开入口登记和 `test-protection-deployment-runner` 归此处。 |
| Platform `test-online-core-runner` | 独立的 Service 周期维护或注册服务、System 引擎授权与建表人来源。配套文件须已登记，保留授权、迁移、System 完整 Go 夹具、公开入口、分发与登记。 |
| Develop 联邦查询、查询处理与预检 | 只选核心相关子目标，含数据库与 HDFS 消费、授权、执行、调度、共享夹具，复用平台预检的变更选路回归。同改 `execution_handler.go` 追加运行时健康、矢量切片与拓扑、栅格工作流提交和分支血缘。单改执行入口走完整 Online。 |
| 独立 Execution online | Graph/Cleanup、观察器和分发。全量先验语法，再在同一 Runner 并行跑本地 Trace（含 Develop 只读导航）及其余检查，两路均须成功，保留栅格权限父测试与末尾安全检查。专项或不确定能否并行时保持一次 Make 调用。 |

有基线的 PR、push、定时按实际读取判断 `manager/docs/`、CSV 插件与 Release 选路文件。Trace 仅读取自身登记时，Manager 四格式单测归 Platform，TIFF 授权仍归 Execution。直接读取、执行登记脚本、其他调用者导入或 Trace 新增校验时重新判定。分派器内 `compose-public-origin` 的 Hosted 声明不触发观察器，直接读取、导入或执行仍触发。两作业分别报告，Hosted 另验。

**同进程复用。** Online 聚合以 JavaScript 语法预检为首个串行依赖。分发、选择、登记、栅格血缘观察、等高线夹具与 Hosted 模拟、共享 Go 夹具、引擎登记、栅格权限父测试沿 Make 依赖图串行各一次。完整与专项通过 Security 依赖共享公开入口、指标与 Online 预检。独立完整入口仍跑选路回归，各 Owner 可独立执行并验证自身权限。禁止跨运行缓存、按环境跳过或重复实现，保留失败阶段、期限与重试语义。

登记负例先验有效基线再移除普通依赖边，`.PHONY`、`.NOTPARALLEL` 不计执行依赖。进程内仅按完整源码内容复用 Make 依赖和 Python 引用候选解析，每次重读文件与工作树清单，按所属文件位置解析候选。

#### Go 与 Runtime

Platform 构建与测试选路分别选择 Go 全仓、模块 T1、Connect、生产者登记、Execution、Python、各 Runtime 及产品构建。后端按跟踪模块、`go.mod`、Common 和夹具选路，权限、API、路由与响应变化须覆盖消费者。Release 编排、T2 登记测试或其他选择逻辑不单独展开 Go T1。仅改 Release/T2 工作流不触发 Common Python、Agent 离线评估或 Copilot 后端。保留各自 Platform 步骤及共享准备，Copilot 的 PostgreSQL service 随作业选择。

- **Connect CDC**　核构建上下文、凭据准备、System 与 Transfer 后台、Common 和门禁输入。可定位的 Makefile 改动仅查 `test-transfer-connect-management` 及依赖。工作流输入与执行失败诊断的四个专用源码及测试由 Go 全仓与模块验证。仅 Connect 作业与上游输入均未变才排除工作流路径，仍核差异读取和 PR 基线。push 比较完整两端，起点缺失、全零或非祖先，以及定时、手工均完整验证。差异解析失败报错。
- **Runtime**　有基线的定时沿用差异规则。Spark 查自身 Runtime 和 Common Python，SuperMap 查 C++ 与无 SDK 的 SGM 准入测试。Raster Mosaic GDAL 查 Manager 独立 Runtime、后端调用、原生准备、Python 环境与门禁配置，纯前端改动另验。
- **GeoPython 算子**　仅改栅格信息、裁剪、镶嵌、对齐、波段堆叠、选带、局部更新（`raster_update`）函数体、登记的分块与临时压缩辅助函数及配套用例时，Platform 预检后查栅格工作流与容量契约。独立 GeoPython 仍跑 NetCDF 与完整 GDAL。公开签名、注册或共享夹具变化不可缩小。仅改 `raster_compute.py` 或其测试（可同时改），前后树无前端直接引用才免前端登记。
- **D8 水文算法**　PR 和 push 仅改 D8 上下游流长、汇水分区或加权汇流的计算函数体及配套用例时，Platform 预检后查栅格工作流和对应 Online 契约。流长覆盖上下游两个方向，加权汇流保留来源权限子测试。共享拓扑排序、签名、夹具、混合改动及范围不明时保留完整平台。GeoPython GDAL 独立选路。
- **GeoPython 夹具**　仅改 `engines/geopython-workflow/test_online_raster_fixture.py` 时保留预检、Online 登记，GDAL 跑该文件及导入它的 `test_raster_image_export.py`。Execution 验 Make 实际读取者，无前端直接引用免登记。根目录测试须确认 Dockerfile 未复制才排除镜像，累计范围内运行时代码仍构建。

#### 前端

通用矩阵与专用作业按组件、页面、翻译、路由和浏览器夹具选模块，不沿 Go 依赖或实库登记扩散。浏览器和构建分别取证。以下条件无法核实时沿原共享影响选择。

| 输入 | 最小范围 |
| --- | --- |
| 仅改 Chromium 安装脚本或在原步骤切换脚本 | 按 `test:e2e` 选模块，Release 保留 IAM 的 Workbench 登录与适用审计。安装条件、命令和共享编排变化按原范围。 |
| Common 翻译 | 两份 JSON 只同步新增同一批普通连接说明且每键均为引擎描述符 `LabelKey`，保留 System 动态表单、Agent 模块登录夹具及引用方。单边新增、既有连接说明变化或未登记走共享选择。Develop 浏览器仍读取 Common TOML 核导出保护拒绝提示，可排除仅新增其他引擎提示。 |
| 执行诊断文案 | PR 或基线明确的 push 中，共享前端仅改中英文同一组既有原因或操作提示纯文本，可附 `executionFailure.test.mjs`。保留 Console、前后树直接引用诊断、结果组件或词典的模块及共享前端测试。新增共享调用、键集不一致或模板变化按共享影响选择，其他业务路径独立累加。 |
| 共享前端登记 | PR 和有明确基线的 push 中，模块端口表末尾连续新增一项且同步扩展 Console 来源端口上界、模块 Vite 配置一致时，保留 Console、新模块和直接引用方。双语只新增同一已登记平台运行角色的名称和说明时，保留 Console、System 和前后树角色读取方。新增路由支持同模块的字面量 anyOf。原有配置变化、未知共享调用或不成对时保留共享选择。IAM、迁移及其他改动独立选路。 |
| 共享前端单测 | 仅修改 basic、chart、map、graph 的 tests 直属普通 *.test.mjs 时，Platform 执行前端契约和完整 make test-common-frontend，矩阵保留前后树直接引用模块。新增、删除、模式变化、子目录夹具和混合改动不适用此快检。 |
| 前端登记取证 | 首次 PR 只读取证开关和矩阵展开前的已替代运行判断由登记与选择测试验证，仍按真实业务文件选模块。矩阵生成命令、作业权限和其他条件变化继续完整比较。 |
| 授权表与引擎审批 | 仅新增一条已登记的普通字面量模块路由，选 Console、该模块及其他引用方。审批初始化按前后树直接导出函数引用与浏览器依赖选路，新增共享运行时消费或解析不明走共享选择。授权行为和既有条目变化另核。 |
| System 日志单文件 | 仅改运行日志、日志管道或来源中一个已登记的普通测试文件，基线为共同祖先且 Console 无依赖时可按[矩阵登记](../../../scripts/ci/check-frontend-ci-registration.py)限定 Playwright 文件。单文件结果不能抵全量。 |
| Manager 浏览器测试 | 与同目录单个 `*-support.js` 一起新增或修改，前后引用均限本次本地测试时保留完整 Manager 前端与平台前端契约。Console、Online 等外部引用、删除或模式变化走原范围。 |
| 后端内部变更 | Manager 读保护登记模型、读取生命周期与 PostgreSQL 用例，Catalog 两个搜索引擎命中解码与候选批量常量，按后端、实库和搜索验证。前端直接读取、公开签名、响应契约或访问控制变化仍验前端。 |

#### Release 与实库

必需作业以 `needs.selection.result` 核实选路成功，其他作业按消费的输出和文件选择。`CLI product gate (macOS Keychain)` 实际装包，`System IAM gate (PostgreSQL 15)` 实跑数据库。发布标签等两项完整结果并归档 CLI wheel，仅非发布且明确不适用可跳过。IAM、发布工作流或审计脚本命中安全审计时，失败阻断必需状态。

- **独立审计**　接收器 PostgreSQL 测试、其 `testdata/start-audit-source.sh` 和 `audit_logs` 表说明保留 System 后端选路与审计实库。基线有效的 PR、push 和定时差异不因这三项单独启动 IAM、Cleanup、Common PG、Redis、MySQL、Service PG 或无引用的 System 前端。启动脚本仅供测试，不构成产品镜像输入。直接登记、混合业务输入和强制全量照常验证。
- **IAM**　仅改 IAM 的 PostgreSQL service 仍验 IAM 实库与工作流安全。若只改该容器选项（可附本规范），Platform 核文档、预检、选路、本地 CI、IAM、Release、T2 登记与安全审计。只有反复重建 Schema 的一次性服务可用上限 2 GiB 的 `tmpfs`。崩溃恢复须独立持久卷，核持久化设置、重启后数据和卷身份。IAM 与原生数据库安装、校验及恢复均受原 30 分钟限制。
- **跨模块**　按服务、Compose、迁移及门禁脚本选路，Hosted-only 与 Owner 自管按声明隔离。后台排除前端专属路径，跨界经 `ADDP_T2_INPUT_FILES` 回接。IAM 编译并验证 Workbench／Portal 登录授权，Monitor Trace 读取 Console 夹具。System Cleanup PG 登记 Hosted 唯一观察器、支持文件与机器契约，改名同步消费者。Trace、Monitor 数据库与 MinIO 观测不消费 CSV 插件实现和测试，CSV 保留 Go、格式、导入导出和实际实库消费者。
- **专项来源**　Transfer CDC、Spark/HDFS、Iceberg 分验各自脚本、夹具与权限清单，保留 Spark 分布式消费、对象存储发布及 Iceberg 申请人与审核人。Catalog／Manager 搜索、Neo4j、FalkorDB 各验插件、协议与服务。RustFS 覆盖原生 Provider、持久化、Notebook 和实际后端。数据库与存储各自保留版本、Compose、凭据、卷与清理要求。
- **引擎依赖**　Kafka 查部署、Kafka 与 Transfer DLQ，公共 Go 协议、锁及运行配置仍验真实 Broker。ClickHouse、Oracle 查各自 Provider、Transfer 或 CDC。Spark 两项原生门禁查 Doris、Spark 与对象存储插件。NFS 发布与 StarRocks 按测试包、依赖、夹具与控制文件选，夜间保留两者。StarRocks 命中跑 amd64 和 arm64。NFS 确定性与独占 Hosted 原生 export T2、翻译例外及其他实库登记见下方变更闭包。

**Common MySQL** 按基线和待测树的 Go 直接与间接导入关系判定。缺基线、入口不全、新增消费或范围不明保留原覆盖，读取失败中止。混合输入逐项取并集。仅修改 MySQL 选择函数内部走选择器专项，公共函数、分派及新增调用仍判影响。

| 改动 | 可缩小的范围 |
| --- | --- |
| StarRocks、Doris 的 `plugin.go` 及共享 `mysql_compatible_query_read_session.go`、`mysql_compatible_query_read_set.go` | Inference 安装、投影存储、清理结果、平台数据库四组均不导入引擎插件才可排除这四个文件对它们的触发。保留 Model 指标、数据保护、System 和插件实库。 |
| `common/dataprotection/projectionstore/` 直属 Go 实现 | 仅有已知消费者时保留执行生命周期、Owner 投影存储、Manager 存储与搜索、数据保护四组。 |

<a id="workflow-的职责与变更闭包"></a>[Workflow 变更闭包](CI作业选择与专项预算.md#workflow-的职责与变更闭包) · <a id="辅助-macos-定时巡检"></a>[macOS 巡检](CI作业选择与专项预算.md#辅助-macos-定时巡检) · <a id="oceanbase-平台库候选三节点实库门禁"></a>[OceanBase 三节点实库门禁](CI作业选择与专项预算.md#oceanbase-平台库候选三节点实库门禁)

## 交付与完成标准

1. 核 T0–T5、Owner、数据身份和 CI 登记，列入口、输入、环境、预算、命令及摘要字段。新增或扩大合并前门禁须说明能发现的故障、与已有验证的重叠和合并前必要性。权限、迁移、公共契约和核心业务保留直接验证，同提交等效检查只做一次。
2. 统一标准入口，移除旧变量和旁路，同步本地、CI、登记和文档。运行 `make test-changed`，已提交区间用 `make test-changed BASE_REF=<ref>`，指定 Owner 用 `make test-module MODULE=<module>`。不借旧进程或错误环境，产物只放系统临时目录或 CI Artifact，退出核零残留。
3. 新任务用专用工作树提 PR，仅[共享工作区发布](../../../AGENTS.md#共享工作区发布)所列情形走单写锁与快进续办。交付列实际提交、独立作业与聚合终态、首败、未验原因和后续入口，夜间回归同样留证。分别统计 PR 就绪至相关门禁通过的排队与执行时间、Runner 实跑分钟、重复申请次数和通过至合入的时长。

### 本机 OceanBase 三节点备用验收

仅限获准的 ARM64 macOS 独占 Lima Linux VM。集群业务判据见[三节点实库门禁](CI作业选择与专项预算.md#oceanbase-平台库候选三节点实库门禁)。

1. **准备**　8 vCPU、48 GiB 内存、80 GiB 磁盘，关闭主机目录挂载。`ADDP_OCEANBASE_VM_PRODUCT_DIR` 指向同一干净提交的 Linux ARM64 发布目录。核 System、Gateway、Manager、Meta、Meta Worker、Security 平台和提交，同版单建离线引导工具。`bash scripts/test/platform-oceanbase-local-vm-package.sh <新包目录>` 打包源码、清单、镜像、产品及 Common、System、Manager、Meta 的八个集群测试程序。
2. **校时**　只留一个校时来源。guest chrony 与 Lima 同时校时曾约每 10 秒回拨 280 毫秒，触发 OAuth 令牌家族认证时间晚于创建时间约束。入口加载镜像前观察 12 秒，回拨即停并留 `clock.txt`，不改时钟或服务。窗口通过不保证全程。遇 3819 或跨节点异常核运行时钟和数据库行版本，保留首败，不重放写入。
3. **执行**　指定 `ADDP_OCEANBASE_VM_PACKAGE` 与尚不存在的 `ADDP_OCEANBASE_VM_EVIDENCE`，运行 `bash scripts/test/platform-oceanbase-local-vm.sh`。校验 SHA256SUMS、ARM64 镜像和程序，使用包内源码与清单提交。`ADDP_TEST_OCEANBASE_SYSTEM_HTTP` 默认 `manager-search`，可选 `0`、`1`、`failover`、`odp-failover`、`meta-scan`、`meta-worker-failover`。仅 `1` 可配 `ADDP_TEST_OCEANBASE_RESTORE=1`。仅 `meta-scan` 可选 `ADDP_TEST_OCEANBASE_META_LAYOUT=baseline` 或 `grouped`，按[表组对照](CI作业选择与专项预算.md#oceanbase-平台库候选三节点实库门禁)核独占空库、`meta-layout.json` 的布局与产品提交。全量 Owner 另走正式清单和镜像入口。
4. **退出**　每轮解包到 VM 新目录，退出删除本轮输入，仅归档本轮集群证据，核容器、网络和卷残留。默认只停本轮启动的 VM，`ADDP_OCEANBASE_VM_KEEP=1` 保留 VM。

**Model3D** 使用配套 ARM64 zlib 转换器与工作流镜像。`3a88c967b` 候选 `linux-arm64-zlib-20261219` 按打包脚本核两份镜像摘要，留旧标签与归档供回退。新增算子须同版重建重验。断网独立转换固定 OSGB 并核预期 SHA-256。业务对象和平台成果分用两个临时 RustFS。普通租户用户经 Gateway 触发 GLB，核 Meta、Manager 领取与完成事件、OceanBase 结果行、运行时记录、血缘、Gateway 分段与完整下载。独立读 Manager 桶，字节须与下载一致，摘要须匹配独立转换。删除任务和成果后核内容不可访问、对象缺失与零残留，归档 `manager-model3d.json`。仅导入镜像不计通过。

`make test-platform-oceanbase-cluster-runner test-platform-oceanbase-local-vm-runner` 仅用替身核编译和预编译入口的程序清单、退出码、取证与清理。三节点业务须独立实跑。
