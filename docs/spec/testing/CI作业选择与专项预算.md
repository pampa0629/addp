# CI 作业选择与专项预算

[返回 CI与交付规范](CI与交付规范.md#按作业输入选路)

## 按作业输入选路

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

PR、主线推送与本地 `make test-changed` 对仅修改已有模块选路单测、Manager PostgreSQL 模拟测试及已核对的 Online 独立测试文件按消费者取并集。文件与命令由 `scripts/test/platform_test_scope.py` 登记。保留空白、Python 登记、镜像脚本语法与构建登记。模块选路单测保留前端登记，Manager 保留模拟测试、T2 登记和独立实库选路。Online 共用一次登记与分发器测试，按改动执行 Elasticsearch、Meta 扫描、Orchestrator、OceanBase 或 TiDB 的原有确定性目标。Execution 作业命中这些 Online 测试时沿 Make 依赖保留所有消费者，无法覆盖全部输入时执行完整入口。文件增删、共享夹具、未知路径、混合业务改动、定时、手工及缺少基线时沿用原规则。专项失败直接阻断当前检查，不作为完整平台或 Hosted 验收证据。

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

构建与安全门禁中，`CLI product gate (macOS Keychain)` 和 `System IAM gate (PostgreSQL 15)` 由实际装包和 PostgreSQL 作业提供必需状态，发布标签等两项完整结果，CLI 另归档 wheel。正常选路明确不适用时才能在非发布轮次跳过。选路失败、缺失、取消、测试未执行或证据不足时不能报告成功。`make test-workflow-security` 命中 IAM、发布工作流或审计脚本时执行，失败阻断必需状态。

## Workflow 的职责与变更闭包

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

仅调整 OceanBase 集群和本机 VM 验收脚本、对应单测及配套 CI 说明时，Platform 通过构建登记步骤调用 `make test-changed`，执行空白与文档检查、Python 和构建登记、集群编排及已登记的 VM 单测。新增 VM 测试入口必须能还原为原 Makefile，其他共享改动按正常依赖选路。集群脚本变动保留 Common OceanBase Provider 实库检查。上述检查不能证明本机三节点或 Hosted 验收通过。平台预检范围不覆盖 Go、Runtime、前端和镜像各自的输入判断。
