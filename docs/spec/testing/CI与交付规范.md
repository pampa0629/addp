# ADDP CI 与交付规范

[返回测试与验收总入口](../addp测试与验收规范.md)

## CI 编排与登记

### 发布、路径选择与调度

[Platform CI](../../../.github/workflows/platform-ci.yml) 接收目标为 `main` 的 PR、主线推送、定时和手工触发。按实际选中的 Job 认定覆盖范围。

新任务从专用工作树提 PR。仅[共享工作区发布](../../../AGENTS.md#共享工作区发布)所列情形使用单写锁和快进续办。`make test-platform` 包含 `make test-main-publication`，在隔离的临时 Git 仓库与远端验证显式续办、基线变化、命令失败及锁竞争。

Platform 和 Release/T2 保留每轮提交的选路和运行证据。仅 Platform 的前端登记和同模块前端矩阵可按下文的同一 PR 规则替换旧作业。工作流整体和其余路径门禁禁止并发分组，关闭运行中取消仍可能替换同组排队作业。专用 T4 保留原作业资源锁。

Push 按 `before...sha`。GitHub PR 验证合成树时，以本次合成提交的第一父提交为比较基线，按实际进入测试树的差异选路。显式给出分支提交及比较基线的本地回放仍使用两者的 merge-base。`changed-gate.py` 扩散共享依赖和 Owner 输入。文档未命中只跳过该轮，前序代码验收继续。`make test-platform` 的选择及登记回归覆盖连续相关提交、共享依赖、无关文档、重命名、错误基线和失败或取消。保留超时、清理、零残留及必需状态汇总。

仅变更 `affected_modules` 中独立的 `if release_selection` 分支时，Release/T2 和选路测试保留验证。Go、Connect、Runtime 和前端等未进入该分支的 Platform 入口仍按各自输入判定。条件变化、带有 `else` 的分支、共享逻辑和混合业务输入继续参与比较。

Platform 在已有的构建与测试选路中先核对完整差异。仅含 Common Go、模块内部仓储实现、私有服务方法及其测试的变更，可伴随 docs 下的 Markdown 说明，跳过前端登记和全部模块前端作业。已登记为前端不消费的私有存储目录，其 Go 文件新增和删除也跳过登记。编排服务仅在已核对的实现文件内收窄运行时启停、调度、续租、内部仓储上下文传递和队列推进时限的检查。新增的私有队列探测方法须只返回布尔状态与错误。Manager 有界任务监督器仅收窄领取循环实现和对应单测。Transfer 的 CDC 重放仅在改动限于 DataSessionRunner.Run 内部、相关导入与对应单测时跳过前端。签名、授权、进度和诊断变化仍检查前端。导出接口、路由、权限或响应契约变更仍保留验证。Quality 的编排引用由数据库门禁验证。其他仓储与服务按实际变更块判断，新增接口、返回字段、授权入口或不能确定范围时保留所属模块验证。混合改动按其余输入选择。前端登记作业按差异生成矩阵，所有模块前端（含 Model、Quality）统一在申请 Runner 前选择，保留各自的 Make 入口、浏览器夹具和运行预算。专用 Online T4 工作流、Transfer 内部 CDC 捕获实现，以及 Asset、Graph、Meta、Service 的后端仓储和 Model、Quality 的私有迁移代码由对应的后端与验收入口验证。实际改变前端、接口契约或共享前端输入时仍选择对应消费者。手工全量及无成功基线的首次夜间运行覆盖完整矩阵。

`make test-changed` 与 Platform consistency 共用文档范围选择。非空差异仅含根 `AGENTS.md`、`docs/projects/hunan-bigdata/AGENTS.md`、`docs/projects/guoneng/AGENTS.md`、根和已核实的一级目录 `CLAUDE.md`（含 `scripts/CLAUDE.md`）或 `docs/plan/`、`docs/spec/testing/scenarios/`、`docs/spec/testing/evidence/` 下的 Markdown 时，检查 Git 空白、改动文档中的仓库相对链接及 Markdown 锚点，以及本仓库 Actions 证据链接的格式。协作指导文档不因所在目录触发 Execution Online，正式入口直接读取的文件仍须验证。新增消费者时同步调整选路。证据链接检查在本地完成，已记录的运行结果仍以原始作业为准。技术栈、内置格式等由产品或测试消费的文档及手工／无比较基线的定时运行走原平台门禁。路径判定考虑重命名前后两端。

PR 或有比较基线的主线推送，其非空差异全部位于 `docs/books/` 时，Platform consistency 通过 `make test-changed` 执行书稿范围的 Git 空白检查。该目录只用于书稿和附属材料，新书、图表和专用工具纳入同一范围。差异涉及 `docs/books/数据治理100问/` 时，另执行该书现有的 `make test-book`，校验书稿、目录与专用工具。书稿范围跳过 Go workspace、全量平台检查和独立 Connect 作业。与目录外输入混合变更沿既有平台和 Owner 选路，原全量平台检查包含书稿校验。产品镜像的累计覆盖继续按实际构建输入选路，两个必需状态按真实适用性报告。

Go workspace tests 在申请 Runner 前使用平台范围选择。产品构建在申请 Runner 前选镜像，PR 基于合成提交差异，main push、定时及手工运行基于最近一次已验证镜像的 main 祖先提交。各触发方式共用镜像输入规则。未选中镜像时跳过产品构建。首次无有效基线时验证全部支持的登记镜像，随后只补累计变更。失败、取消、跳过的构建不能推进基线，原发布资格仍检查实际 Platform CI 结果。

main 镜像选路核对已在 Runner 上执行的同 workflow 主线祖先作业。先核对在途完整计划，将输入未变的重叠镜像留给对应作业。再按登记顺序计算本轮剩余清单的摘要。只有在途部分计划的成功标记与该清单完全匹配，且该清单的构建输入均未变时，才暂缓整份剩余清单。选路日志记录承接作业。失败、取消或证据不足时，下一轮按累计差异补验。部分计划成功仍保留原累计基线，后续自然运行依据确实完成的完整计划选择遗漏镜像。PR 继续按它自己的合成提交验证。

纯产品镜像 CI 变更先核对工作流非镜像部分是否等价。仅修改镜像选路、产品镜像作业或约定的选路接入和配套登记时，PR 与前序提交确为祖先的 main 推送共用镜像专项范围，只执行直接镜像验证、平台预检和工作流选择与登记。PR 比较合成提交与其基线，main 推送比较事件给出的前序提交与本次提交。镜像构建仍按各事件的实际输入和累计验证基线选路。镜像选择器本身由构建登记测试和实际选路步骤验证。它的源码不参与产品构建，单独改动不要求构建全部镜像。混合改动和主线尚未覆盖的输入逐项照常选择，无有效镜像基线时仍全量验证。混合输入、非镜像工作流变更、定时、手工和发布标签沿原范围选择。GitHub 必需状态通过原工作流按实际适用性报告。

Platform 工作流变更按镜像实际消费的配置选路。产品构建作业、工作流公共配置、选路作业的共享准备、镜像输出或其生成步骤发生变化时，验证全部受支持镜像。其余变更按同一差异中的镜像输入选路。根 Makefile 的平台普通测试命令，以及可归属到单一测试目标的命令和专用参数，按实际调用路径选择。当构建、登记、Registry 和 Jupyter 入口均独立时，仅给前端测试和 SQL 连接池 Playwright 清单命令加 Node 包装，不扩大镜像范围。Node 运行时本身仍触发前端镜像。其他目标声明、依赖、共享设置及无法确认归属的语法仍触发镜像验证。同一差异中的其他镜像输入继续独立选路。生产归属登记命令 `common/authorization/cmd/manifest/` 使用原命令门禁和 Go 覆盖。

Release 在选择普通模块和按路径触发的检查前，核对工作流实际调用的 Make 目标及其依赖。仅改可识别的平台检查、平台预检、Python 登记或栅格准备测试命令，且 Release 不调用这些目标时，移除共享的 Makefile 触发条件。直接登记 Makefile 的门禁及其他变更路径仍独立判断。Release 工作流同时改动、调用无法识别或共享设置变化时保留原检查。

根 Makefile 中的 `test-k3s-release`、`test-k3s-pilot` 和 `test-compose-release` 由 Platform consistency 执行。只有目标声明、平台调用和首条帮助或语法检查不变，且仅增删或调整后续直接调用的 Python 单测时，才从无关模块、实库与镜像的公共输入中排除本次 Makefile 改动。额外调用者、共享设置、目标依赖、未知命令或文件模式变化保留原检查。混合改动仍逐项选择其他输入。K3s Lima 监护脚本、发布说明及对应单测无需单独启动前端登记，Execution Online 按实际读取和导入判断。

产品镜像在按目录和共享依赖选择前，逐文件排除模块前端的 `tests/`、`e2e/`，共享前端包的 `tests/` 和 `common-python/tests/`。Common、Gateway、DuckDB 和有 `go.mod` 的模块后端仅排除 Go 编译不使用的 `*_test.go`。直接打包的 Manager 插件、Model3D 测试夹具及其他镜像输入仍按原范围验证。混合变更和主线累计差异保留全部生产输入，测试本身继续由对应测试门禁选择。

Infra MinIO、Infra PostgreSQL 和 Runtime Log 共用 `scripts/infra/` 下的部署目录。镜像选路按各自 Dockerfile、构建上下文过滤规则与实际打包的源码选择。运行时执行的初始化脚本通过直接调用的 Common Python 和对象存储验收覆盖。

普通 PR 按三层选择。触发条件和覆盖周期独立、输入范围明确的工作流可用 `on.pull_request.paths` 限定入口。承载必需状态的入口保留触发，在现有选择作业中按合成树差异、测试实际编译或读取的输入生成布尔值或矩阵。可选作业用 `jobs.<id>.if` 接收结果，矩阵只展开命中的模块或用例。步骤级 `if` 用于已选作业内部。调整选路时，用完整混合改动回放，并用真实依赖命中的正例验证覆盖。实际收益按 Runner 分配、排队和合并关键路径核对。

根 Makefile 中已登记的独立测试命令及其专用参数按实际调用目标选路。平台预检继续校验 Makefile 与门禁登记。共享变量、依赖声明及无法确定归属的语法沿原有覆盖。同一差异中其他文件逐项判断。该规则同时适用于 PR、主线推送和具备成功基线的定时选路。

Go workspace 按跟踪的 Go 模块及其测试输入选择。只改独立的 `--runtime-paths` 分支内部逻辑时，不启动全仓 Go 或 CDC JVM。入口条件、共享解析和测试直接引用的文件仍按原规则检查。仓库规范文档按内置格式测试实际读取的概念图、规范和专题目录以及 Go 测试引用的文件选择。CDC JVM 验证按实际 Java 与 Go 输入独立决定，在同一作业内按适用范围执行。Execution online 按其确定性 Make 入口、源码与夹具选择。GeoPython 的 `operators/raster_compute.py` 与 `test_raster_compute.py` 由 GDAL 作业实测。Execution 仅在其 Make 入口实际引用、执行脚本导入或同批还有其他相关输入时运行。只读夹具源码不沿其中的导入展开。镜像选择器和 Transfer 的 continuous 包 Go 文件按该入口的直接引用判断，构建登记、Transfer Go 和 CDC 验证独立选路。Manager 前端、System 浏览器用例和共享引擎授权表单初始化文件按该入口实际引用的脚本与夹具选择。前端测试、构建与 System IAM 门禁继续独立选路。仅归属某个 Online 浏览器验收的 spec 由其实际入口和平台 Online 登记验证。Kafka、ClickHouse 与 Oracle 的 Release/T2 作业按各自登记的运行输入、Make 入口和工作流配置选择。

CI 选路维护按 Platform 和 Release/T2 实际执行的入口验证。对比模块选择器时，仅启用相应开关的入口消费独立插件过滤分支及实库测试包清单。参数帮助文案和模块选路单测交平台预检，参数名、默认值和公共控制流仍参与比较。前端矩阵和普通模块选择不执行独立的 Go 作业登记命令，登记本身仍按实际输入验证。仅修改独立 Release 作业的工作流比较时，前端矩阵对照两版源码确认前端路径不受影响。Release/T2 比较两版源码时排除独立的 Platform Go、Runtime、前端选择分支和这些入口专用的辅助函数。只负责比较两个选路脚本的函数、比较范围的选择和仅移除模块选择器自身及其单测的过滤由标准平台预检验证。后端内部实现过滤函数、独立镜像和单体打包选路的维护由选路测试、构建登记和前端登记验证，前端矩阵只展开实际受影响的模块。选择器与业务文件一起变化时逐项判断。打包过滤后的路径与 Git 原始差异不一致且涉及选择器自身时，保留全量前端验证。Release 模块只比较直接输出、共用步骤和消费这些输出的作业。独立选择步骤和其他作业的布尔开关不展开无关模块。显式消费选路脚本的门禁仍执行。前端登记和 T2 登记单测不触发整个模块矩阵，显式登记的消费者仍执行，例如 Neo4j 对 T2 登记单测的验证。共享逻辑变化、无法比较或存在混合业务输入时继续按受影响范围执行。

Release/T2 只消费镜像选择器的范围判定和发布登记。只修改 Platform 构建计划分发或同树 PR 取证时，不扩展无关实库。显式登记镜像选择器的门禁仍保留。镜像服务登记、共享代码、入口条件发生变化或无法核实范围时，保留原验证。

构建登记和镜像选路的两个单测文件（`check-build-registration_test.py`、`select-image-services_test.py`）由平台预检的 `make test-build-registration` 执行，不扩大全仓模块、前端矩阵和三个 Go T1 的范围。Execution online 仍核对实际 Make 输入。混合改动逐项判断，构建脚本、选择器实现和显式登记输入保留各自验证。构建登记脚本 `scripts/ci/check-build-registration.py` 由平台预检执行。System、Develop、Transfer 的 Go T1 不消费镜像选择器源码。根 Makefile 仅变更可识别的独立测试命令时，按 `test-module` 和 `check-node-runtime` 的调用关系选择这三个作业，保留受影响的 Go 输入、共享配置和无法判断范围的验证。Release/T2 不因该脚本展开业务模块，仍验证显式登记该脚本的门禁和同一提交中的其他实际输入。

Platform 的独立 Go T1、Runtime、Go workspace（含 CDC JVM）、Execution online、Connect、Common Python、Agent 和 Copilot 比较两版工作流公共配置、共享准备、各自的选择输出和执行作业。只改前端矩阵或登记时，其他作业按其余输入选择。Common Python、Agent 和 Copilot 不因构建登记脚本、镜像选择器的 PR 证据查询或独立的 `--runtime-paths` 输出逻辑变化而启动，仍检查镜像范围开关、共享路径解析、自身作业及混合改动中的模块输入。工作流文件变化时，Runtime 选择器直接检查目标版本的所有工作流，拒绝调用人工入口 `make test-engines-supermap-sgm`。仅改无关作业不启动 SuperMap C++ 编译。SuperMap 作业、共享准备、选路输出或协议输入变化时仍执行完整协议测试。Go workspace 还核对 Production Owner 作业，独立的生产者登记继续检查工作流契约。前端登记及其单测、模块选择器单测和独立 PR 证据复用函数由相应的登记与预检验证，单独变化不展开三个 Go T1。Execution online 对这些文件仍检查实际 Make 输入。共享选择、作业依赖或公共配置无法确认等价时保留验证。

前端登记仍须验证工作流和矩阵契约。只改登记校验、把同一镜像专项判断移到上游且其余事件输入和执行步骤不变时，按实际业务差异展开矩阵。累计差异同时包含 Execution Online 等独立选择步骤调整时，核对两版前端范围和镜像专项输出、共享准备及登记依赖。无关输出变化不扩大矩阵，无法确认隔离时保留完整验证。模块发现、矩阵构造、测试命令、浏览器或共享准备变动仍验证相应前端。Runtime 选择器按引擎比较独立输入、附加 Make 目标和作业映射，GeoPython 夹具判断只影响 GeoPython。混合改动取各项影响的并集。共用执行循环、无法静态确认的输入或缺少可信基线时保留完整验证。

System、Develop、Transfer 的独立 Go T1 作业按各自 Go 模块、Common、执行配置和实际读取的夹具选择。System 角色词汇测试只读取双语目录中的 IAM actions 与 resources，按该部分的差异选择，目录缺失或无法解析时运行验证。Develop 的 Console 执行导航夹具及 Transfer 的在线写入失败夹具保留对应 Go 验证。有比较基线的 PR、主线推送和夜间运行共用选路。

Common 包自身的 Go 测试及独立的 `common/cmd/runtime-log` 和 `common/authorization/cmd/manifest` 命令由 Go workspace 和对应专项验证，不向 System、Develop、Transfer 的独立 Go T1 扩散。混合改动中的共享运行代码、模块依赖和各自的夹具仍参与选择。

仅修改《一体化平台建设思路》的 Markdown 源稿、HTML、DOCX、PPTX、七章完整思维导图和文档索引中的一项或多项时，按登记文件执行文档 T0，检查差异空白及改动的 Markdown 链接与锚点。导出文件的内容验收由写作流程负责。未登记附件及混合代码变更保持原选路。

工作流设计、栅格与矢量算子契约、资源目录、元数据、安全、观测等规范按 `documentation_only` 登记的具体路径选路。仅修改已登记的说明和叙述性文档时，执行文档 T0，在申请 Runner 前跳过前端登记。方案、场景和历史证据可随规范一起改，仍检查链接、锚点和 Actions 引用。Execution 仍核对标准 Make 入口直接读取的规范。混入实现、工作流或未登记规范时保留原选路，内置格式专题仍验证格式登记契约。更新文档范围须验证选择器本身，运行时、前端矩阵和 Release 继续按实际输入选择。

`orchestrator/docs/参数化模板说明.md` 与 `docs/plan/` 下的 Markdown 方案可单独或一起执行文档 T0。该说明不因目录归属启动 Orchestrator、Quality、前端登记或 Execution。T2 显式登记、Execution 直接读取、编排实现与迁移仍按实际输入验证。其他模块文档不由此豁免。

已核实只由文本检查消费的模块说明文件在 `changed-gate.py` 按具体路径登记。当前 `business/README.md` 在纯说明变更时执行空白、链接、锚点和 `make test-business-readme`，该 Make 目标也是 `test-business-config` 的前置条件。PR 与 main push 共用文档范围及运行时路径排除规则。混合改动继续按其他输入选择相应作业。未登记的 Markdown 沿原属主路径选路，累计镜像验证仍按自己的基线补齐。

单独修改 `docs/guide/addp部署和开发步骤.md` 时，PR、main 推送和本地 `make test-changed` 共用文档 T0，检查空白、链接、锚点和 Actions 证据引用，并执行 `make test-dev-environment` 验证指南先运行 `make dev-doctor` 再启动 Infra。指南与部署脚本一同改动时保留完整平台检查。其他指南沿原规则选路。

Release/T2 不按目录归属为 `security/CLAUDE.md` 和 `transfer/CLAUDE.md` 启动实库，显式登记的实际输入以及混合变更中的其他文件照常选择。仅增删目录归属过滤中已纳入文档快检的模块根 `CLAUDE.md` 字面量时，由选路测试验证该规则，避免因选择器自身变更启动所有模块的实库。直接登记选择器的门禁仍执行。未知路径、动态条件和共享选路逻辑变化仍参与完整比较。

`system/CLAUDE.md` 记录模块开发约定，进入同一说明范围的空白、相对链接和锚点检查。前端代码、IAM 源码和实际验收夹具继续独立选路。SuperMap SDX 表会话的两个 Go 文件由 Go workspace、SuperMap 协议门禁和原 PostgreSQL 作业验证。仅命中 SDX 时，PostgreSQL 作业执行已有的目录用例和实际通过断言；其他 Common 输入命中时执行原完整作业。通用模块路径或 T2 的 `common/` 目录声明不据此启动其他 Provider 和数据库。PR、主线推送与有基线的定时共用规则。

`common/CLAUDE.md` 和 `common/README.md` 只改说明时执行文档 T0。两份说明不触发前端登记，也不参与前端矩阵、Go、实库、Online 和产品镜像的依赖选择。混合变更逐路径保留其余输入，未登记的子目录说明和无基线的完整验证保持原规则。

Service 实库作业在 Release/T2 选路阶段按 Service 和 System 后端、Common 运行时 Go 输入、Go 工作区及 PostgreSQL／MySQL 安装和实库夹具申请 Runner。Release/T2 YAML 差异只计入 Service 作业、自身与共享选择配置及工作流公共配置的变化。Service PostgreSQL 启动 System 的 `cmd/server`，通配后端输入排除独立的 `system/backend/cmd/online-test-fixture/main.go`。显式登记及混合改动中的其他输入仍逐项判断。Service、Console 的纯前端改动沿现有前端门禁验证。全量手工和首次无定时基线时保留 Service 实库。

仅调整 `changed-gate.py` 中 `--runtime-paths` 的 Connect 专用分支时，保留 Connect 实库验证。Platform 在选择器专项内检查前端登记，不再单独申请前端登记、System／Develop／Transfer Go T1 和生产归属登记作业。入口条件、共享路径计算、其他输出或可能改变整个函数行为的修改不能按 Connect 专项排除。混合变更仍逐项检查其他输入。

Online 登记脚本及配套单测由 Platform 的 Online 登记验证，不单独触发 System、Develop、Transfer 的 Go T1。生产归属登记的 `production_owners.go` 和配套单测由独立 Production Owner 作业及 Go workspace 验证。这四个固定输入在按差异选择的前端矩阵和 Release/T2 运行时门禁中排除。同一差异中其他文件逐路径选择，Common 运行时授权代码、权限登记、服务和夹具仍按实际消费者验证。

Document、Jupyter、Math、Model3D、PointCloud、GeoPython 和 Raster Mosaic 的确定性和配套原生测试，在现有 Platform 选路作业中按各 Runtime 的源代码、共享 Python 包、测试夹具和实际准备脚本选择；选中后使用原 Make 入口和预算。手工和无增量基线的定时或推送覆盖全部七项。GeoPython 的共享夹具与本地影响选择共用登记，并覆盖 NetCDF 原生文件、GDAL 开发脚本及 `engines/docs` 契约。选路出错导致上游失败。界面可显示跳过的作业，这些作业不分配 Runner。引擎启动隔离校验脚本及其单测由 Platform consistency 和 Execution online 验证；同时修改业务代码时，业务门禁按其余输入选择。

MinIO 缓存工作流和其登记测试由专用的构建、复用作业及平台契约测试验证。引擎启动隔离检查器及其测试由平台的 `test-engine-startup-isolation` 验证。这些文件单独变更时，模块选路只考虑显式登记的消费方；同一 PR 的其他文件仍按各自影响范围选路。生产者登记按自身工作流、选路脚本与业务输入触发。

仅修改同树 PR 作业核验或 Actions 取证函数的内部实现时，Release/T2 由平台预检验证复用规则，不因此展开业务实库。显式登记、共享调用、参数签名或业务输入变化仍按原规则验证。缺少成功证据时，已选中的门禁照常执行。

Release/T2 在同一个选路作业中，对固定提交范围只准备一次模块登记、原始差异、选择器比较和变更的工作流解析结果。不同入口共用同一提交、同一路径的选择器源码，按各自消费范围独立比较。各模块步骤独立核对直接输入、适用选项和已有验证证据。临时文件只在本次运行的当前尝试中使用，引用存在但文件缺失、摘要或事件范围不符时选路失败。强制执行、无基线和非固定引用仍走原有独立判断。

Release/T2 的独立作业按实际消费的工作流配置选路。仅调整已有作业内容时，依据选择步骤、输出及其全部消费作业核对模块范围。共享选择配置、依赖关系或输出绑定变化时保留原有验证。共享工作流仅调整其他门禁的标准选择步骤、对应输出或独立作业时，已有门禁继续按该 PR 的其余文件判断。事件、权限、公共准备步骤、本门禁的选择或执行定义变化时保留验证。模块前端选择忽略 Release/T2 工作流和 T2 登记单测，混合改动仍按其余输入选择前端。T2 登记单测由 `make test-t2-ci-registration` 执行。

Release/T2 按模块选路时，若 Common 的改动仅涉及 `common/schema/` 直属的 `*_test.go`，保留 Common 自身、直接执行该包测试的门禁和显式登记的输入。仅通过 `go.mod` 依赖 Common 的业务模块不因此启动实库。混合变更仍独立判断其他路径，涉及 Common 生产代码或其他未分类输入时保留原依赖检查。

System IAM 实库按自身作业、选路输出及共享配置判断 Release/T2 工作流影响。其他实库独立的执行包登记、选择步骤和输出变化不单独启动 IAM。Common 与 System 内部 service 包的 Go 单测不参与 IAM 的依赖编译，由所属 Go 门禁验证。混合差异继续逐项判断，权限、迁移、登录、原生数据库准备和恢复的直接输入保留实测。选中后完整执行 PostgreSQL 及原生准备验证，原生准备在单次作业内分别编译 Manager 和 Security 的仓库测试程序，各阶段在独立进程中重新执行断言，退出时清理。

CLI 产品和 DuckDB 扫描器只在本作业、共享选择作业或工作流公共配置发生变化时，把 Release/T2 工作流变更计入各自的输入。单独修改 Service 的 PostgreSQL 或 PostGIS 测试配置仍验证 Service 实库。

Elasticsearch／Spark、Catalog 搜索和 Manager 搜索按门禁脚本登记的实际输入独立选择，共用一个作业。仅 Manager 服务包命中时，执行 `platform-manager` 的 Elasticsearch 交付与双引擎候选索引验证。仅 Catalog 输入命中时执行 `platform-catalog`。两个专项同时命中则分别执行，均不下载 Spark JAR。涉及搜索服务、共享插件、Asset、Manager 预览及共享模型和仓储、Meta 扫描、Spark 运行时或全量夹具时，只执行一次包含两项搜索验证的完整门禁。门禁自身编排和共享工作流配置仍参与选择。独立兄弟作业配置和仅供选路使用的通用代码变更由平台选路测试验证。PR、有比较基线的推送和定时运行使用同一组实库输入，全量手工和首次无定时基线保留整个门禁。

HDFS／Spark 实库同样使用独立选路输出。按 HDFS 插件和 WebHDFS 初始化、CSV／JSON／Parquet 读取、Spark 分布式执行、PostgreSQL／MinIO 发布、相关生产入口与独占夹具选择。PR、有比较基线的主线推送和定时运行共享这组输入。发布标签、手工全量和首次无定时基线运行原完整门禁。

TiDB 与 MongoDB 数据保护实库作业各自按登记输入选路。TiDB 验证插件、Model、Service、Meta、Transfer 及独占 Compose 和消费夹具。MongoDB 验证插件、Manager API 和 Transfer 导出保护。两者保留共享生产依赖，Go 测试文件只选各自实际编译的测试包。PR、主线推送和有基线的定时使用同一规则，发布标签、全量手工和无基线定时保留实跑。

FTP 双架构、Iceberg REST、Neo4j 和 FalkorDB 各用独立输出，根据门禁实际读取的插件、协议、客户端、Go 依赖、服务与验收夹具申请 Runner。业务模块的其他路径由其原有业务门禁验证。PR、主线推送及有基线的定时使用同一组输入；发布标签、全量手工和首次无定时基线保留原作业。FTP 专项仍双架构执行并分别归档证据。

Release/T2 按实际消费方处理模块内的专属输入。System Cleanup 的 PostgreSQL 作业用独立输出选择，读取原脚本登记的观察器和契约，保留 System 后端、迁移及 Common 共享输入的验证。仅改 Cleanup 登记的观察器不再触发整个 System 后端组。Manager 的 `manager/docs/` 下 Markdown 不触发 Manager 实库组；`business/trino/` 由 Trino 双架构验收覆盖，不触发整个 Business 组。Business Redis 和 Monitor Redis 按各自门禁登记的执行输入选择。Monitor MinIO 只读取自己的选路结果。三个门禁均保留 Business 启停、端口、Compose 和环境模板，单独修改栅格夹具不会触发这些作业。其他门禁显式登记的输入、混合改动中的其余文件照常参与选择。本地 `test-changed`、前端和 Online 入口保持原规则。

### 独立作业与构建登记

独立 Job 无聚合依赖。登记核实际入口、环境与摘要，路径门禁核 `selected`、命令及终态。独立成功、聚合提前失败和文档跳过分别认定。

| Platform CI Job／入口 | 环境、预算与选择 |
| --- | --- |
| `System Go CI runner`／`make test-module MODULE=system GO_ONLY=1`；`Transfer Go CI runner`／`make test-module MODULE=transfer GO_ONLY=1` | 各Ubuntu24.04／20分钟，按Owner、Common及标准入口依赖选择；Go取各backend/go.mod，Node取根 `.node-version`（根Make仍须校验），输入登记不绕过。不启动DB／个人服务／T4，不算完整模块；Go workspace聚合仍验证组合依赖。 |
| `Frontend CI registration`／`make test-frontend-ci-registration` | Ubuntu24.04／10分钟，Runner Python3。先按完整差异判断是否需要登记，再展开受影响模块矩阵。 |
| `Execution online CI runner`／`make test-execution-online-ci-runner` | 独立确定性Graph/Cleanup编排、准入／报告／恢复／登记T0/T1，不启动产品／DB／T4；输入闭包、push/PR及schedule/manual选择沿统一检查，跳过须 `selected:false`。 |

Execution 引用 Online 分派器时，`compose-public-origin` 的 Hosted 命令声明不代表执行该观察器。独立读取、导入或直接执行观察器仍触发 Execution。Platform 通过 `test-online-runner` 保留公开入口登记和 `test-protection-deployment-runner`，Hosted 场景沿原入口执行。

固定 Redis HTTP 夹具、Notebook 存储编排及其 Go 探针、Online 全量登记由 Platform consistency 的 `make test-online-runner` 执行一次。它们的源码、测试和构建输入仍走 PR／push 的完整平台检查，定时和手工运行也执行。独立 Execution online 作业继续检查 Graph/Cleanup 与相关观察器和分发，使用同一 Make 入口与 10 分钟预算。在有比较基线的 PR、主线推送和定时检查中，`manager/docs/` 下的 Markdown 仅在该入口或其依赖实际读取时触发此作业。其他变更文件独立判断。两个作业分别报告实际结论。任一受影响作业失败或取消时，沿该作业继续核验。

Platform consistency 在 PR 合并引用上先检出合成提交和双亲（深度 2），按实际第一父提交比较。缺少双亲时选路失败。文档、镜像专用和其他专项保留浅检出。其余事件和引用仍检出完整历史，独立构建选路作业继续保留累计基线。

运行 `make test-platform-checks` 的 PR 在预检后按平台来源清单、矢量拓扑对照版本和 Redis 身份夹具契约，在临时仓库批量获取指定提交及目录树。全量 Online 或直接、间接执行 `test-infra-object-online-runner` 时，另取对象存储 IAM 和双提供方夹具的两个固定版本。仅维护平台选路与共享身份检出或对象存储测试时，保留对象存储专项。确定性身份测试按固定版本的 `system/backend/`、`common/` 和各模块的 `authorization/` 目录稀疏检出，包含当前版本已删除的模块。所有来源按历史路径解析对象编号，仅补取检出中缺少的文件对象。

所有来源可读后只向完整检查提供备用对象目录。取证不全时告警并对同一提交恢复完整历史，恢复失败即停止。两种路径都必须由原检查读取指定版本，保留当前文件与历史来源的哈希、锚点、算法对照和权限边界断言。新增读取历史文件的检查应同步登记来源并用浅检出回放。

仅修改镜像选择器的平台取证或计划分发逻辑时，可同时改它的单测和本规范。预检须同时确认镜像专用范围和共享选路代码未变，执行当前 Python 与构建登记、镜像构建脚本语法、全部镜像选择测试及 Release、Python 和合成提交基线的消费测试。前端登记仍在同一作业执行。共享入口变化、无法比对或混入其他改动时不走此专项。

Platform consistency 对已识别的后端、前端、曲率夹具、栅格直方图、外部格式和指定 Go 测试专项，在 Git 空白检查后直接核对当前 Python 登记、镜像脚本语法和构建登记。构建登记脚本由平台预检验证，单改该脚本不启动 System、Develop、Transfer 的 Go T1。选择器专项按下述输入范围运行对应测试。发布事务和 Python、构建登记自身的模拟测试留给完整预检。完整范围和未知范围执行完整预检。本地完整入口不变。完整预检运行 `make test-platform-preflight`，仅用 Git、Bash、Make、Python 核 Python 作业登记、发布事务、构建登记和影响选择。PR 和主线推送若只修改 Common 的 client、execution、engine/plugin 或 System internal/api 包直属的 Go 测试文件，Git 空白检查和预检成功后结束本作业。Go workspace 与直接消费这些测试的实库作业仍独立选路。混合生产输入、脚本、登记或其他包时保留原检查。完整范围在预检成功后准备 Go、Node、Swagger 和前端依赖，再跑 `make test-platform-checks`。本地 `make test-platform` 先核 Node 主版本，再按同序各执行一次。前置失败摘要为 `preflight`，完整检查未运行。

PR 和主线推送仅修改 System 模块注册与轮询、引擎健康观测、心跳日志、Transfer 与 Common 的执行进度事件、Orchestrator 队列推进、Common SQL 连接池管理实现及其单测或 Gateway 模块发现与代理连接回收其中一组已登记的 Go 文件时，Platform consistency 在预检后核对 Engine Plugin 登记、执行测试夹具和保护投影表归属。System、Transfer、Orchestrator 另查对应模块 Swagger。System 可同时修改已登记的网关注册、日志说明和模块协作说明，并核对链接和锚点。文件范围以 `changed-gate.py` 的 `select_platform_scope` 为准。Go workspace、生产归属、IAM、审计和实库作业独立选路。跨组、混入其他输入或缺少比较基线时走完整平台检查。

仅改动 Spark 连接器依赖脚本 `engines/spark-workflow/spark_dependencies.py` 的 PR 和主线推送，Platform consistency 执行空白和直接登记预检。Spark Workflow、镜像与实库继续独立选路。Execution Online 仅在其 Make 入口读取或导入该脚本时因它启动。缺少基线时保留完整验证。

PR 和主线推送中，Iceberg 读表 Online 脚本及其测试、专属申请人和审核人的权限字面量清单，按 Iceberg 专项验证，可随附接入验收清单。GeoPython 仅改 `_focal_moments` 函数体、专用 `_focal_kernel_sum` 和同文件组的计算测试时，执行栅格血缘、邻域与加权统计准备测试，保留独立完整 GDAL 回归。两类合批取并集，在同一 Platform 作业内共用 Online 登记、分派和 System 夹具全包测试。身份绑定、公共函数、签名、文件增删或范围不明均保留完整检查。权限清单变化仍需直接核验相应角色，专项不代替 Hosted 验收。

PR 和主线推送仅改 GeoPython 的栅格直方图函数体及其专用分箱辅助函数时，可同时修改同一计算测试文件中的测试和栅格算子契约。Platform consistency 校验改动的文档、执行栅格工作流和容量入口的确定性测试。GDAL 执行完整的栅格计算与算子元数据测试文件，覆盖名称不含直方图的间接用例。公共签名、注册、共享函数、夹具、其他文件或无法判定的差异保留完整检查。

System 内部迁移的 `catalog_test.go` 和 `mysql_source_grant_catalog/*.sql` 在变更两端均未被前端直接引用时跳过前端登记及矩阵。保留 System Go、权限和迁移相关实库选路。PR 和主线推送仅改这些文件时，Execution Online 保留调用 Go 测试的子目标。完整栅格准备测试只执行一次，已覆盖的同命令子用例不重复执行。存在其他显式读取、缺少父测试或范围不明时执行完整入口。

完整的 `make test-execution-online-ci-runner` 通过栅格邻域准备目标执行一次 `RasterHostedSourcePreparation` 父测试，覆盖各套件的消费与准备权限断言。各专项目标保留脚本语法和 Python 测试，单独执行时仍按套件运行 Go 权限子测试。PR 和主线推送仅调整这些权限子测试的调用方式、保持用例名不变且聚合入口仍直接依赖父测试和所有变动目标时，Platform consistency 执行选路及登记检查，Execution 仍运行完整入口。可同时维护经核对的选路与 Online 登记文件。存在额外调用者、共享设置变动或无法识别的命令时，保留原有构建检查。

Execution Online 在 PR 和主线推送中按 Make 子目标核对依赖。仅维护构建登记脚本或路径选择脚本时由平台预检验证，Execution 子目标直接读取或导入这些文件时仍须执行。Online 登记脚本与配套选择器、单测及本规范一起维护时，Platform 保留登记验证，Execution 运行实际读取这些文件的子目标，包括 Trace。修改 Common 执行包及相关数据库测试辅助代码、包内测试和 MySQL／OceanBase 验证脚本时，保留 System 和 Develop 的 Go 夹具，完整栅格准备覆盖重复的同名子测试。出现额外显式读取、未识别的混合改动或缺少有效基线时保留完整入口。专项结果不作为完整入口的复用证据。

PR 和主线推送仅修改 DEM 平均、剖面、平面或切向曲率的 Online 夹具及对应 GeoPython 测试时，Platform consistency 在预检后一次调用对应的曲率 Make 目标，共用登记和分派检查。Execution Online 按 `test-execution-online-ci-runner` 各子目标的脚本读取和导入关系保留全部命中项。聚合目标自身读取变更、无法覆盖所有文件、混合改动或缺少基线时执行完整入口。GeoPython 复用同一份曲率范围，独立运行四类夹具、算法和元数据的原生回归（`-k curvature`）。仅在全部差异均属这组文件时省去 NetCDF 前置及完整回归。共享实现、混合输入、未知范围仍按完整路径执行。Console 的 `frontend/e2e/` 直属浏览器 spec 由前端门禁执行，Execution 保留 Make 依赖图直接读取的 spec 和共享辅助文件。Common schema 的 Go 测试文件按 Execution 实际读取关系选择，Go 与实库验证各自独立。

仅修改 `scripts/ci/select-module-gate.py` 中不影响前端输入的逻辑、`scripts/test/changed-gate.py` 中的文档判定、选择器专项判定或 Go workspace、Runtime 独立命令的函数体，`scripts/ci/check-online-ci-registration.py` 及这三个脚本的配套单测时，允许同时更新本规范。Platform consistency 统一承接前端登记，无需独立前端登记 Runner，内部按以下范围执行。

- 单独修改模块选路或变更范围的单测，预检只追加对应测试。两份单测一起改动时保留完整选择器预检。以上情况在预检后只跑前端登记。
- 前端登记改动经比较确认不影响矩阵选路时，保留镜像、模块、变更范围三组选路测试和完整前端登记。混入模块或变更范围选择器实现时，追加相应实现的登记与接线验证。工作流本身或 Online 登记同时变化时保留完整组合。
- 仅改 Online 登记或其单测，预检追加变更范围测试以覆盖曲率选择，随后保留 Online 登记和单测。
- 修改模块或变更范围选择器实现，可同时修改两者的测试。预检保留镜像、模块和变更范围测试。随后核对 Online、T2 真实登记，验证 Execution 选路、Release/T2 选路接线及平台作业启动条件。改到变更范围实现时，追加 Common 容量、System 清理和 Manager 实库归属测试，其中 System 清理测试已含完整 T2 登记校验，无需再次执行。
- 混入 Online 登记改动、缺少或无法识别专项标记时，保留完整选择器预检、Online 和 T2 登记测试及模块门禁测试。

PR 和主线推送已进入完整平台检查时，若差异仅涉及 Platform 工作流、变更选择脚本、构建登记、Online 登记及对应单测，可同时修改本规范，平台内部只执行相关 Online 检查。保留全量登记、分发器、Redis HTTP、Notebook 存储与 Runtime 健康检查。修改 Online 登记实现时，追加直接读取它的执行事件、Catalog、连接池、瀚高、栅格导出、Manager 和 Quality 用例。HTTP 和 Trace 由同一次 Make 调用的开发生命周期检查覆盖。混入其他文件、缺少比较基线、定时和手动完整检查均执行 `test-online-runner`。独立 Execution 作业按原规则选择。

Platform 工作流只调整 `platform-consistency` 中 `selector-gate` 的执行命令时，PR 和主线推送执行选择器专项的完整组合。可同时调整 `select_platform_scope` 内选择测试组的分支和配套单测。保留进入专项的条件、结果输出、前置检查、工作流公共配置与其他步骤的比较。单改前端登记的证据复用逻辑及其测试也由专项承接前端登记。专项中的前端登记失败会使平台检查失败。混入业务改动或无法确认范围时，按原规则验证。

Go workspace 和 Runtime 的选择函数须仅由各自的命令分支调用。平台专项仍核对函数签名、命令分派、共享逻辑和平台自身的范围判定。Go、CDC JVM、Runtime 和 Production Owner 各自独立选路。涉及前端选择行为、上述专项之外的工作流、构建入口、业务代码或无法核实差异时，保留原范围。主线定时无基线时执行完整验证。

选择器维护在预检中逐项回放十个 Runtime 的独立输入，核对输出键、布尔值和唯一命中，并验证共享输入与缺失基线的范围。仅调整选择器自身路径的过滤方式时，须能证明实际业务路径、公共循环及输出未变。未识别的过滤逻辑保留原样比较，逻辑有变化时执行完整 Runtime 验证。仅前端分支调用的工作流比较函数变更不触发普通 Python 模块，新增共享调用或混入业务输入时按实际影响验证。

`changed-gate.py` 仅改文档判定或选择器专项判定时，不因此启动 Go workspace、CDC JVM 和 Production Owner。仅修改独立的 `select_platform_scope` 或 `select_runtime_jobs` 函数体时，Go workspace 和 CDC JVM 不随之启动。平台仍检查对应选路，新增共享引用或改变命令分派时仍执行原有检查。Go 测试直接引用的文件仍按实际读取关系验证。仅改 Go 工作区或平台一致性选择函数的内部逻辑时，不因此启动 Runtime。独立的 `--runtime-paths` 分支内部调整不影响前端矩阵和 Runtime。保留对共享输入、命令分派及 Runtime 选择逻辑的校验，混合修改仍按各 Runtime 自身输入选路。

Go 工作区和 CDC JVM 独立执行的 Make 目标未变且不依赖前端时，单独为前端测试和 SQL 连接池的 Playwright 清单命令添加 Node 包装不触发这两项检查。开发环境的 doctor、Jupyter、Node 依赖、启动和 Element Plus 更新脚本仍核对两版 Go 测试的直接引用。共享 Make 设置、其他开发脚本和实际 Go 或 CDC 输入继续按各自范围检查。

单体镜像 `monolith/Dockerfile.prebuilt` 的权限及打包由构建登记与实际镜像验收覆盖。安装脚本 `monolith/deployment.py` 由构建登记测试直接加载。仅改这两个文件、构建登记单测或其配套说明时，不启动 Go 工作区或前端登记和矩阵。混合变更按其余路径独立选择，保留 Go 模块内测试数据与依赖清单。

PR 和主线推送若仅改动单体安装脚本或构建登记单测（`scripts/ci/check-build-registration_test.py`、`scripts/ci/select-image-services_test.py`），可同时修改 `docs/guide/addp部署和开发步骤.md`。Platform consistency 与本地共用 `make test-changed`，检查 Git 空白并执行一次 `make test-build-registration`，仅在指南也变化时加验文档链接、锚点、Actions 引用及 `make test-dev-environment`。此范围不准备 Go、Node、Swagger 和前端依赖。纯指南仍走文档检查，混入其他文件、缺少比较基线、手工及定时任务沿用原选路。其他作业独立选择。

新增独立的 `package-monolith-release` 入口时，若根 Makefile 仅在站点打包目标后增加该目标、对应的 `.PHONY` 和调用 `monolith/deployment.py release` 的命令，且原有入口未引用它，仍由上述构建登记和指南检查覆盖。可同时修改 `monolith/addp`、安装脚本、构建登记实现和单测、部署指南。模块选路保留显式登记的输入，其他业务作业不因这次打包登记启动。混入业务或编排文件时恢复原有模块选路。产品镜像独立比较构建输入，新增打包目标本身不改变微服务镜像，其他镜像输入照常选取。共享 Make 设置、已有目标、执行依赖或文件模式改变时保留原检查。

PR 和主线推送只涉及已核对的 Console、Manager、System、Develop 页面、组件、API 和本地前端用例，或 Manager 资源树状态、Basic 资源树、引擎审批、图片和文件预览组件、Map 的 GeoJSON 预览组件时，Platform consistency 在空白检查及平台预检后，只准备根版本 Node 并执行 `make test-common-frontend`。Manager 预览说明可随页面修改，中英文词条变动时加验 IMG 浏览器定位文案。独立前端登记、模块测试与构建、IAM 等直接门禁仍按完整差异选择。涉及其他平台消费者、工具链或后端的混合变更保留完整检查。没有比较基线时不启用该精简范围。

仅修改 `console/frontend/e2e/online/redis-consumer-flow.spec.js` 时，先核实变更前后均为普通文件、其他前端没有引用，且 Console 的常规 Playwright 配置仍排除 Online。PR 和主线推送在 Platform consistency 内验证 Online 登记、脚本语法、Redis 流程、Hosted 脚本的离线测试、夹具和分派器。该专项不启动 Hosted，也不能代替真实环境验收。PR、主线推送和有有效基线的定时任务可跳过独立前端登记及普通模块矩阵。新增、删除、混合变更或无法确认排除条件时保留原选路。

Console 挂载其他模块的页面并复用部分浏览器夹具。System 的根级 `e2e/*.e2e.js`、Manager 和 Develop 的根级 `e2e/*.spec.js` 或 `*.spec.mjs` 由所属模块验证。只有在基线和当前版本都查不到前端引用时，矩阵才从 Console 的输入中排除这些独立用例。共享夹具、页面、Online 目录和混合改动中的其他输入仍按原规则验证。

System 日志浏览器专项沿用 `make test-system-frontend`。PR、主线推送或有基线的定时差异只修改 `system/frontend/e2e/` 下的 `module-runtime-logs.e2e.js`、`module-log-sources.e2e.js`、`module-log-pipeline.e2e.js` 其中一份，且两端均为无其他前端引用的普通文件时，通过 `SYSTEM_FRONTEND_BROWSER_ARGS` 执行该文件全部用例，保留完整单元测试和构建。新增、删除、改名、混合变更、共享夹具及无有效范围时保留完整浏览器门禁。专项作业名带文件名，主线只复用同树、同文件、同命令的成功结果。定时验证不能把专项作业当作完整浏览器覆盖。

完整平台检查中的格式文档校验用 `GOWORK=off` 编译 Common 并读取格式规范。仅在 PR 或推送有有效差异，且只涉及 CI 与测试脚本、计划或测试规范、模块后端 Go 文件、经登记核对的 Platform 历史对象准备时，才省略这一项。Common、格式规范、Makefile、Go 环境、未知路径、定时及手动全量检查保留校验。单独的外部格式专项和本地默认入口不变。

主线普通合并推送可复用同树且双亲顺序一致的 PR 独立生产归属登记。必须核对成功步骤、摘要、Linux Go 版本、完整 `make test-production-owner-registration` 命令以及 Common、System、Meta 七个测试包的通过记录。选路日志给出原作业链接。强制检查、证据不完整及其他事件按原规则执行。完整平台授权检查仍独立验证生产归属。

完整 Platform consistency 通过 `make test-platform-checks` 首先执行 `make test-common-frontend`，使用根 Node 版本，失败即终止该作业。本地可用同一入口单独验证共享前端契约。纯文档快检按已有选路执行。PR、主线推送和有基线的定时检查复用文档 T0 与书稿的纯变更判定，命中时不分配 Frontend CI registration Runner，原文档或书稿门禁照常执行。混入前端或 CI 输入时仍校验前端登记。System Cleanup PG实际消费Hosted唯一观察器，须经 `ADDP_T2_INPUT_FILES` 登记观察器／支持／机器契约；改名同步真消费者，无旧别名。

镜像专项由 Platform consistency 执行 `make test-frontend-ci-registration` 并检查结果，独立前端登记作业在分配 Runner 前跳过，不展开模块矩阵。其他范围的前端矩阵直接使用原事件和基线。

PR 自动触发并选中前端登记时，登记按 PR 分组，前端矩阵按 PR 和模块分组。同组新作业到达时取消旧作业。新矩阵未选中的模块不会触发替换。手工重跑、主线推送、定时和手工派发按运行 ID 隔离，其他门禁保留各轮结果。

`Frontend CI registration` 在同一 Runner 上按已有共享影响选择生成前端矩阵，并记录本轮选中及跳过的模块。矩阵仅为选中的模块申请 Runner。模块来自 Git 跟踪的前端包，浏览器需求来自已有 `test:e2e` 声明。空选择跳过矩阵，登记或选路失败、取消时保留上游终态，矩阵随依赖阻断。选中作业沿原 Make 入口、浏览器证据和时限执行。

`main` 单次合并推送时，在路径选中后、展开矩阵前，Asset、Catalog、Graph、Meta、Service 的无浏览器前端测试与构建，以及 Agent、Console、Develop、Inference、Manager、Orchestrator、Quality、System 的独立浏览器门禁可沿用同仓 PR 的成功结果。浏览器门禁还须核实 Chromium 安装步骤与命令、模块对应的浏览器入口和参数、唯一一组 Playwright 的实际执行数与全部通过数一致，以及构建命令。Develop 使用指定配置，Orchestrator 沿用路由门禁的排除条件，其余模块的完整门禁不带筛选参数。核对最新一轮实际 Runner、准备与测试步骤、锁定安装、Node 主版本、Make 目标和成功摘要，并验证实际检出提交与主线合并提交的双亲及源码树一致，覆盖工作流、构建入口和依赖锁文件。摘要逐项列出来源作业。前端与 Release 实库共用的 PR 作业日志下载只跟随 HTTPS 跳转，跨主机不转发令牌。下载失败只报告作业编号、阶段、状态码或错误类别，不输出令牌、签名地址和响应内容。缺证据的模块照常执行，其他浏览器、PR、定时和手工验证沿用原规则。

主线复用前端和 Release 实库验证时，若同一次 PR 运行只重试部分作业，最新一轮中完成时间早于本轮作业创建时间的副本可追溯到紧邻的上一轮。两轮作业清单必须完整，同名作业各自唯一且成功，分支提交、Runner、执行起止时间、步骤和日志必须一致。核实原作业的轮次、摘要、检出树和有序双亲，记录原作业链接。多轮继承或取证不完整时执行对应门禁。

路径选择脚本 `scripts/ci/select-gate-by-paths.sh` 由登记该路径的 Shell 门禁直接验证，单独修改它不展开前端矩阵、三个模块 Go T1 和全模块实库。混合改动保留其他路径的影响范围。

Platform 工作流差异按消费者读取的上游输出、前端登记、矩阵作业及工作流公共设置比较。独立选择步骤的变化只影响消费其输出的作业。与 Go 共用步骤的 Connect 开关单独比较，保留 Connect 实库验证。共享准备、未知依赖和无法识别的命令按原范围验证。仅变更其他作业，或仅维护独立的 Runtime、Go 工作区、实库选择分支或结果复用逻辑时，前端继续按同一差异中的实际输入选路。Python 登记及通用选路测试由平台预检验证。前端登记仍执行实际选路和矩阵生成，复用取证和登记测试本身不展开业务矩阵。前端选路、公共编排、前端准备或消费者输入变化仍扩大到适用矩阵。PR、主线推送及有基线的定时沿同一规则。

共享资源树 `ResourceTreePicker.vue` 按组件、`ResourceTreeSelect` 与 `ExecutionParameterForm` 的直接和包装调用选择前端。基线和候选合树的消费者都参与，Console 保留真实 iframe 页面用例。发现其他共享层引用时使用共享前端范围。共享组件契约继续由 Platform 的 `make test-common-frontend` 验证；同一差异中的其他共享组件照常参与选路。组件说明单独修改时走文档检查。

Job 输出一行 `ADDP_CI_GATE_RESULT ` JSON，记录 workflow、事件、workflow SHA、run、attempt、Job、gate。`selected` 为选择，`job_status` 为摘要当时状态，`gate_outcome` 为实际门禁，`failure_stage` 为已识别阶段。Platform consistency 与通用前端矩阵接入步骤及失败阶段，未知值为 JSON `null`。最终状态、步骤时间与无摘要取消查 Actions API；T4 产品 SHA 查场景报告。

构建／安全门禁：

- 两项 GitHub 必需状态沿用 `CLI product gate (macOS Keychain)` 和 `System IAM gate (PostgreSQL 15)`，由实际装包验证和 PostgreSQL 验证作业直接提供。只有正常选路明确未选中的非发布轮次可跳过作业，独立手工专项沿原入口。选路失败、缺失、取消，或所需测试和证据步骤未成功时，必需检查不能成功。发布 tag 继续等待这两个作业的完整结果，CLI 作业实际归档 wheel。按路径的选路读取完整 Git 差异，Git 失败不产生未选中输出，重命名前后的路径一并参与选择。

- `make build-images` 唯一调度，最多两任务、基础镜像预热先行，单／双路同实现；前端仅锁文件安装、Node取根版本，版本变化须选全部前端镜像。Platform核并发上限／失败汇总／日志隔离／中断进程与目录清理，既有产品Job实际构建。
- `make test-workflow-security` 纳入本地 test-platform 和 Release/T2 选路。IAM 命中或发布工作流、审计脚本变更时执行，失败阻断必需检查。固定zizmor1.28.0，只扫 `.github/workflows/release-and-t2-gates.yml`，auditor／medium、禁在线审计／自定义配置／忽略。首次下载固定wheel，临时venv退出删除；安装／收集／扫描失败阻断，不依赖ADDP或DB。
- Manager Hosted Infra MinIO 缓存含编译层 inline 及最终镜像。缓存键绑定 Linux amd64、缓存脚本、Compose 解析出的 MinIO 镜像与构建定义、Dockerfile 和它专用的 ignore 文件。Docker 只接收该 ignore 文件放行的源码目录，缓存键依同一文件纳入这些目录里的 Git 跟踪文件及其执行权限。修改其他 Infra 服务、运行配置或文档沿用原键。独立缓存工作流按 MinIO 的 Dockerfile、专用 ignore 文件、放行的源码目录、Infra Compose 及缓存工具和工作流配置触发。只接受精确命中，先核归档摘要，再核镜像身份与架构。全新 Runner 必须实际运行 Compose 构建并确认 Dockerfile RUN 命中及 Server、mc 二进制摘要一致。缺必需热验、归档损坏或构建失败均阻断。部署前删除转移归档，缓存范围限公开固定源码构建层。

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

- Platform 复用 Go 全仓与产品构建的选路作业，同时选择 System、Develop、Transfer 的 Go T1 和 Connect CDC 鉴权作业，随后并行运行选中的门禁。三个 Go 作业沿用各自的 Owner 和共享输入。Connect 实库门禁在 PR 和主线 push 中按相同路径检查 Connect 构建上下文、凭据准备、System 与 Transfer 后台、Common 和门禁自身输入。根 Makefile 的改动能定位到独立测试目标时，只按 `test-transfer-connect-management` 及其依赖判断该文件的影响。共享设置、无法定位的改动和其他直接输入仍触发实库验证。工作流输入诊断与执行失败诊断的四个专用源码及测试文件仍由 Go 工作区和模块门禁验证。只有工作流中的 Connect 作业和上游输入均未变时，才排除该工作流路径。仅改独立 Runtime、Go workspace 或平台检查分支时，Connect 仍核对差异读取和 PR 基线逻辑，混合改动继续按其余输入选择。主线 push 比较推送前后两端的完整差异，不只检查最后一次提交。推送前提交缺失、全零或不属于当前提交的祖先时保留完整 Connect 验证，差异解析失败须显式报错。定时和手工事件仍执行完整 Connect 验证。
- 前端矩阵和 Runtime 仅在根 Makefile 有变更时调用测试目标解析器。仅调整该解析器的函数体或其专用正则时，由选路测试验证。混合改动继续按实际文件和当前 Make 目标依赖选择，共享设置或无法确定影响范围的 Makefile 改动保留完整检查。
- Execution online、生产者登记、Common Python、Agent 和 Copilot 在同一 Platform 选路作业内按各自输入选择。Copilot 的 PostgreSQL service 随其作业选择。Runtime 作业分别使用共享选择步骤的独立输出。Spark 确定性测试读取 Spark Runtime 和 Common Python，SuperMap 协议测试读取自身 C++ 源码和无 SDK 的 SGM 准入测试输入。其他引擎的改动各走自身门禁。有基线的定时与 PR、推送共用输入规则，无基线和手工全量保留全部 Runtime。选择器失败或缺少合法布尔值时，上游作业失败。纯说明文档仍走文档 T0。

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

### Workflow 的职责与变更闭包

Workflow 管触发、选择、Runner／工具链／独占 Service、标准调用、时限／并发、证据和 required check。业务 SQL、夹具、选择表达式、启停和清理留标准入口。自动发现不另建清单，`make test-platform` 核登记。

前端产品镜像登记测试按其读取的 `scripts/build/build-images.sh` 和 `scripts/build/push-images.sh` 选择消费者。发布清单与离线导出脚本 `scripts/prod/release-images.py` 由平台的 `make test-compose-release` 验证。Ontology 的部署实库门禁仍按已登记的发布输入触发。

模块、门禁、依赖、构建或suite变化须同次闭合：**Owner断言与安全→根Make→发现／影响选择或suite登记→workflow／报告→规范／模块或运行文档**。永久排队、接开发环境或始终Skip的占位workflow不能交付。

- T2：凡 `ADDP_T2_SERVICES` 声明（包括后续新增数据库），须同时根Make、`test-integration` 串行聚合、共享影响选择与带摘要Job；实际Service存在、版本tag及sha256固定，不按数据库种类分支登记。
- Spark 暂存发布与原生联邦 T2 按各自的 `ADDP_T2_INPUT_FILES`、执行工作流和 Make 目标选择。联邦门禁保留隔离 Compose、原生探针、权限和结果契约。纯文档断言迁入独立 Make 前置目标时，沿该目标及原调用方选路。手工全量及无成功基线的定时入口保留全量覆盖。实际消费前端的 RustFS 和 System IAM 沿各自登记选中。DuckDB 扫描器在 Release/T2 选路时同时核对引擎范围与扫描器的实际输入，两者命中后才申请 Runner。
- `main` 单次合并推送时，Release 选路作业一次查询同仓 PR 的最新运行，逐项复用独立实库验证。范围为 Spark 暂存发布与原生联邦、HDFS、Redis 键和核心缓存、TiDB、Neo4j、FalkorDB、Manager MongoDB、RustFS、Monitor Trace、openGauss、Doris 与 ClickHouse 定点数、OceanBase、Monitor Redis 数据源、NFS 完整文件发布、Business Redis 和 Monitor MinIO 观测。后三项还核对全部准备、摘要及适用的证据上传步骤。要求相同 Ubuntu 环境、同轮成功作业及摘要、实际检出提交的源码树与有序双亲一致，并核实工作流的全部执行步骤成功。RustFS 包含 Notebook 存储，Trace 包含 Python 准备与隔离生命周期。只对已按路径选中的作业记录来源并免去重复执行。缺少证据、取消或失败时执行原门禁。PR、定时、手工、发布标签和必需状态不使用这份 PR 证据。
- Common MySQL 与 RustFS 在分配 Runner 前按门禁登记、实际 Make 目标及自身和共享工作流配置选择。跨模块编译和夹具输入用门禁脚本内的 `ADDP_T2_EXECUTION_INPUT_FILES` 补充到该作业，不将它们重新归为整个 Common 模块的变更。MySQL 在同一次选路中生成 16 项测试的适用清单，非空才启动同一个作业，步骤按清单调用原 Make 入口。独占实例的 Compose 输入、System 和 Manager 编译输入、Model 指标和四个保护 Owner 分别归入实际消费步骤。MySQL 和 RustFS 只编译直接测试包的 `*_test.go`，不因依赖包的测试或 Common 独立命令触发。共享运行代码、模块依赖和门禁公共输入保留覆盖。RustFS 保留对象存储、持久化、导出、Notebook 和实际后端消费链。PR、主线推送和有基线的定时共用规则，首次无基线定时、手工全量和发布标签保留全量执行。
- Monitor 指标矩阵在分配 Runner 前生成。节点恢复和目录发布在 Go 编译前转入各自的 Python、Compose 与真实容器验证，按 `ADDP_T2_CASE_INPUT_FILES` 选择。其余九个用例按 Monitor 与门禁输入选择。Gateway 控制面只编译 `internal/metricscontrol` 及其依赖，登记 Gateway 的模块依赖文件、控制面和配置包，路由发现和代理连接改动由 Gateway 自身验证。Common 引擎和格式插件实现（`common/engine/plugins/`、`common/format/plugins/`）仅在门禁显式登记时触发指标用例，共享接口及其他输入仍按原规则选择。CDC 动态准入查询和 Gateway 指标控制面实际编译共享 Go 翻译。全量手工及首次无定时基线时选择全部 11 个用例。只有选择成功、明确未选中且矩阵已跳过时省去对应汇总 Runner，缺输出及选中矩阵异常仍阻断。
- Monitor 的 Redis 专用采集 T2 只按自身 Go 编译输入、Redis 和 Valkey 夹具、采集生命周期及工作流编排选路。Monitor 数据库与 MinIO 观测分别按自身登记输入和模块共享依赖选择，MinIO 仍保留 Business 触发。仅其他观测门禁的脚本或夹具变化不触发这两项。发布标签、手工全量及首次无定时基线保留真实采集检查。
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

全库验收使用同提交、同架构的 `full` 正式发布制品，固定 `ADDP_INFRA_DATABASE_PROVIDER=oceanbase`，在独占环境执行 `ADDP_TEST_OCEANBASE_SYSTEM_HTTP=all-owners make test-platform-oceanbase-cluster`。从 `dist/compose-release/manifest.json` 核对产品提交、选型与不可变镜像 ID。Common 和 System 先执行空库及中断续办，复用这两库，其他 20 库必须为空。按正式入口顺序经 ODP 调用 Go 和 Python 安装命令两次，Agent 和 Copilot 分别用仅有运行凭据的进程验证空库拒启、首次安装后写入、重复安装后读回。两轮均通过 ODP 用运行账号逐库确认版本非零、无 pending，建表须被拒绝（1142）。从三节点比对版本、列、索引、触发器和存储过程，前后无漂移。最后仅在独占 Agent 库复用原迁移摘要篡改与恢复测试，分别验证启动和安装拒绝错误历史。再沿 System/Gateway 实际 HTTP 验收。此模式不代表其余服务已启动，不替代模块业务或全量重启。固定制品需在验收前按正式发布流程准备；容器只使用隔离网络及本地已加载镜像。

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

运行端指定 `ADDP_OCEANBASE_VM_PACKAGE` 和尚不存在的 `ADDP_OCEANBASE_VM_EVIDENCE`，执行 `bash scripts/test/platform-oceanbase-local-vm.sh`。入口校验 SHA256SUMS、ARM64 镜像和测试程序，使用包内源码根目录和清单的提交默认执行 `manager-search`。可用 `ADDP_TEST_OCEANBASE_SYSTEM_HTTP` 选择 `0`、`1`、`failover`、`odp-failover`、`meta-scan` 或 `meta-worker-failover`，仅 `1` 可配合 `ADDP_TEST_OCEANBASE_RESTORE=1` 做恢复演练。全量 owner 验收另需正式发布清单和镜像。只归档本轮集群证据并检查容器、网络和卷残留，仅停止本轮启动的 VM。每轮解包到 VM 新目录，退出时删除本轮输入。

Model3D 使用配套的 ARM64 zlib 转换器与工作流镜像。固定源码 `3a88c967b` 的 ARM64 发布候选为 `linux-arm64-zlib-20261219`，按打包脚本中的两个镜像摘要核对，保留旧标签和归档供回退。后续源码新增的算子需要在对应版本重新构建和验证。无网络转换器先独立转换固定 OSGB，校验预期 SHA-256。业务对象和平台成果使用不同的临时 RustFS 实例。普通租户用户经 Gateway 触发 GLB 生成，核对 Meta 和 Manager 领取及完成事件、OceanBase 结果行、运行时执行记录、血缘及 Gateway 分段与完整下载。独立读取 Manager 桶中对应的对象，要求字节与下载内容一致且摘要等于独立转换结果。删除任务和成果后核对内容不可访问、对象缺失和资源零残留。报告为集群归档内的 `manager-model3d.json`，单独导入镜像不计通过。

平台一致性执行 `make test-platform-oceanbase-cluster-runner test-platform-oceanbase-local-vm-runner`，用替身验证编译与预编译两条入口的程序清单、退出码、取证和清理。三节点业务仍需独立实跑。
