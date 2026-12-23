# ADDP 开发服务生命周期与构建身份规范

适用于 `scripts/dev/start.sh`、`restart.sh`、`stop.sh`、`keepalive.sh` 及所启 Go 服务、Python Runtime 和 Node 单元。专用 Runner 与 Hosted 共用启动器的隔离要求见[进程身份与运行日志](#进程身份与运行日志)。

## 一、生命周期互斥

每个工作区用 `.dev-state/lifecycle.lock` 串行执行生命周期操作。锁记录操作、参数、持有者 PID、开始时间和工作区路径。竞争失败立即显示持有者并退出，禁止等待、抢占或部分清理。PID 和端口核验不能代替锁。

- `start`、`stop`、`restart` 从读 PID 到停止、清理、编译、启动及写回 PID 全程持锁，操作结束即释放。`restart` 调用 `stop`、`start` 时不重新竞争，仅登记持有者及其后代可继承，普通环境变量不能绕过。
- `keepalive` 在整个托管期持锁，退出清理完成才释放，期间拒绝其他生命周期操作。

**停止顺序。** 全量重启只经 `stop.sh` 停服。Go、Python、登记 PID 和工作区残留监听者遵循同一顺序，禁止提前按进程名强杀 Python、Uvicorn 等进程。

1. 保持 System HTTP、鉴权和数据库可用，先让依赖其注册服务的进程注销并退出。Runtime 容器先限时 `docker stop` 再删除。
2. 最后停止 System Backend，最后卸载其 launchd 作业以防 KeepAlive 重启。两阶段分别给 5 秒优雅退出，超时才强制终止。未注销实例按租约超时观测，脚本不改注册记录。

`restart.sh` 无参数或 `-all` 为全量重启，指定一个或多个模块为局部重启；重复模块参数去重，`-all` 不得与模块参数混用。扩展服务沿用标准启停入口。

| 模式 | 执行时序 | Swagger 检查失败时 |
| --- | --- | --- |
| 全量 | `stop.sh` → Agent/Copilot/Knowledge 依赖准备 → 全部 Swagger 同步与覆盖检查 → `start.sh` | 服务已经停止，不进入后续启动。 |
| 局部 | 所选 Go 模块 Swagger 同步与覆盖检查（未选 Go 模块时跳过）→ `stop.sh -<模块名> ...` → 所选 Agent/Copilot/Knowledge 依赖准备及 OpenAPI 同步／覆盖检查 → `start.sh -<模块名> ...` | Go 预检失败保留现有服务；停止后的 Python 准备／OpenAPI 失败不启动所选服务。 |

除表中 Go 预检外，停服前只做不改变环境的参数、配置与归属检查。完整 Runtime prepare（安装依赖、创建环境、准备原生工具、验证真实转换）在停服后执行。停止失败即中止，准备失败返回非零，不启动失败服务、也不恢复旧进程。已启动的其他服务可能仍在运行。

局部重启只停启所选 Backend、Worker、Frontend 和显式 Runtime。核验工作区归属，前端连同子进程停止，残留检查限所选端口。不扩散到依赖，不动其他模块的 PID、前端缓存、Runtime 容器和 launchd 作业。停机可能影响 API 消费者，尤其是 System 和 Gateway。

`start.sh -<模块名> ...` 按依赖并集补缺，不更新运行中的进程。Go Backend 与 Worker 分别核验进程和端口，只为缺失者检查指纹、准备产物。编译结束后启动前重新核验。归属冲突、检查或构建失败均阻断启动。

应用启动入口只在核心 Infra 未就绪时调用 `scripts/infra/up.sh`。核心容器健康时必须复用，不因日志或指标能力关闭、配置预检失败、观测容器未就绪而构建镜像或执行 Compose 更新。所选观测能力异常时单独报告、继续启动业务并返回非零；设施修复和部署配置应用由显式 `scripts/infra/up.sh` 管理。

单独选择 Asset 时，启动清单为 Asset Backend/Frontend、System Backend、Gateway 和 Console，不包含 Meta Backend/Worker。Catalog 与 Workbench 为业务操作的运行时软依赖，不随 Asset 隐式启动。多模块选择取各自依赖并集；同时选择 Meta 或其他需要 Meta 的模块时，仍保留其 Meta Backend/Worker。前端启动和就绪输出只描述本次清单，不表示全平台前端被重启。

System 自身的注册、心跳和租约回收任务必须使用进程信号 Context；注册成功后，在退出时取消心跳、完成自身实例注销并等待任务结束，再关闭 HTTP 和数据库资源。取消与注册失败不能遗留后台注册任务。

**端口与归属。** 批次只查目标 TCP LISTEN，不把客户端连接算作监听。扫描失败即阻断。

- 停止时一次批查，按 PID 去重、复核身份，跳过已退出者，非 ADDP 进程只报告。
- Go 后端与前端各在批次入口取一次快照，阶段结束丢弃，不跨编译、安装或 Runtime 启动复用。命中占用须实时复查，单项启动实时查。受管进程核 PID，未受管监听者阻断启动。
- 仍以系统 bind 为准，前端禁止自动换端口。就绪后复核本次进程存活，其他进程响应 HTTP 200 也不能代验。

所选 Go Backend 均须通过各自的 `/health/ready` 检查，包括复用的运行进程。System 在依赖启动前等待，其余 Backend 并行等待并使用同一失败判定与结果发布。单独选择 Standard、Monitor、Model、Quality、Security、Asset、Portal 或 Graph 同样受此屏障约束。既有 Manager 专用 `--wait-live` 入口按其存活检查契约执行。

共用 Backend 就绪等待沿既有 `MAX_WAIT=60` 秒总预算执行，连接、响应等待与重试间隔均计入同一次截止。单次请求的连接与总时限不得超过剩余时间；Ontology 原有单请求 5 秒上限仍取更小值。截止后到达的成功响应不算就绪，不能因端口接受连接但不返回响应而无限等待；超时仍沿当前进程状态发布既有失败原因，不扩展失败类型。

Go 后端健康后，所选独立 Runtime、Copilot、Agent 和[已启用的 Knowledge 后端](../../knowledge/README.md#本机开发启动)各用独立子 shell 并行准备、启动和等待就绪，隔离工作目录及环境变量。安装锁与复用见[Python 依赖同步](#python-依赖同步)。父进程等全部结束，任一失败阻断 Gateway 和前端。成功摘要从 `.dev-pids` 取服务 PID 或容器标识，不能用启动任务 PID。

## 模块迁移与 Worker 启动顺序

Meta 的 PG 和 MySQL 均由部署身份在新装或升级时执行 `meta-server prepare-database`。Meta Backend 与 Worker 使用平台运行身份，只读核验 Meta 与 Common 的结构版本。其他尚未接入部署准备入口的模块由所属 Backend 独占迁移。Worker 初始化不执行平台 schema DDL，也不通过数据库连接器或存储构造函数隐式执行迁移。Worker 启动时只读验证模块及公共 schema 的版本；缺失或不匹配即明确失败，不注册为可领取任务的实例，不自动修复数据库。已初始化的数据库允许 Worker 独立重启和扩容。

PG 迁移入口使用 `common/schema` 的模块级事务 advisory lock 串行迁移，同一 schema 多实例同时启动只应用一次相同版本。`<schema>.startup_schema_revision` 记录成功提交的版本，迁移失败回滚结构和版本；旧程序不得覆盖较新的版本。模块持有自己的 `SchemaVersion`，任何数据库结构或初始化迁移变化必须同步递增；版本记录不代替已有模块 SQL 迁移目录，只作为该版本初始化完成的证明。SQLite 领域单测继续由测试夹具建立表，不作为正式启动路径。

Python Agent Backend 在自身事务中实现同一 PostgreSQL 协议（`addp.schema/agent` advisory lock 与 `agent.startup_schema_revision`），顺序执行 owner 的连续 SQL 文件；`agent.schema_migrations` 额外保存逐文件名和 SHA-256，拒绝历史修改或超前版本。迁移目录是结构唯一来源，不再运行 create_all/零散补列。无 Python Worker 时不预先增加 Worker 路径。

`common` 的执行记录及运行心跳由根发布入口使用平台部署账号统一准备，PG、MySQL 使用相同流程，领域实现仍归 `common/execution` 和 `common/runtimehealth`；业务 Backend、Worker 只校验公共 schema。连接数据库与执行迁移分离。

开发脚本和 Compose 按模块执行 `Backend /health/ready 成功 → 对应 Worker 启动`。各模块之间保持并行，不等待全平台 Backend 就绪才启动 Worker。开发脚本对同一 Backend 只执行一次就绪等待，使用共用的 60 秒总预算。选中 Worker 时，该等待同时决定所属 Worker 能否启动和本次后端就绪检查的结果。启动 Worker 前须确认 Backend 进程仍存活；Backend 失败不得启动其 Worker。Backend readiness 不依赖 Worker，避免循环依赖。Worker 运行后不因所属 Backend 的短暂不可用被强制停止；涉及结构升级时，必须先停止相关 Worker 领取任务并妥善结束在途任务，再迁移和恢复，禁止新旧 schema 程序混跑。

### 本机启动后的后台工作检查

本机 `start.sh` 和复用该入口的 `restart.sh` 在启动末尾对本次选择的业务 Backend 与独立 Worker 做一次检查，含复用进程。所有实例并行共享 5 秒观察窗口。Hosted、正式部署不参与。检查不托管进程，不触发任务，不替代原有就绪等待和进程存活检查。检查缺少证据时逐项告警，保留原启动退出规则。

- **业务 Backend** 在分配的本机端口读取一次 `/health/ready`，核对模块、角色、实例标识和本地注册状态。仅 `registered` 记为已注册。System 是注册服务端，不在此列。该快照不能证明定时调度、内嵌执行器和外部依赖已完成业务工作。
- **独立 Worker** 分别观察 Meta、Quality、Security 和 Transfer 单次、持续同步各副本。原生启动器向 Worker 注入单元名 `ADDP_DEV_WORKER_UNIT`。检查方按单元和 PID 在 `.dev-state` 新建本次私有目录。Worker 仅在原领取循环检查资格时按秒限频查看请求，记录本次是否观察到放行。检查方仅清理自己创建的记录，不采信历史目录。记录不能授予领取资格，实际领取仍按当前注册状态裁决。
- **异常核对** 仅观察到拒绝时查实例注册状态。未观察到检查时核对进程版本、空闲槽位、轮询间隔和 Worker 日志。观察到放行只证明窗口内检查曾通过。恢复验收仍需按职责核对旧工作收尾和独立新工作的业务结果，严禁为启动检查重放原任务。

保护投影存储的构造函数只打开并验证已存在的存储，迁移由 owner Backend 显式调用。Meta 外键由已有版本化 SQL 迁移拥有，不得在每次启动时重复追加约束。

## 二、原子构建

全量与局部重启按[重启时序](#一生命周期互斥)同步所选模块的 Swagger/OpenAPI，按[强制同步要求](addp-Swagger集成指南.md#强制同步要求)复用内容指纹。需生成的模块批量并行，全部结束才能编译。`docs.go` 属 Go 输入，同模块写入不得与指纹计算或编译并行。生成失败、覆盖不一致或无法检查均阻断编译和启动。

1. **判断复用。** `start.sh` 比较产物旁的 `.fingerprint` 与源码、共享依赖、`//go:embed` 资源、模块和工作区声明、工具链、平台及参数，不按 `.go` 时间判断。输入变化、记录缺失或格式升级须重建。保留 Go 缓存与旧二进制，禁止无条件删产物、`go clean -cache` 或批量 `touch`。
2. **原子发布。** 只编译到 `.dev-bins/.tmp/` 下本次专用文件。构建前后各算一次指纹，不同则丢弃并报错。一致且构建成功才在同一文件系统以 `mv` 原子替换 `.dev-bins/addp-*`。失败或退出清理临时文件，替换失败不得启动。
3. **重启进程。** 复用时保留 `build_id`、`built_at`，不重新链接。所有选定服务仍启动新进程并生成 `started_at`。

## 三、运行时依赖构建输入

### Python 依赖同步

Agent/Copilot/Knowledge Backend，以及 Model3D、Spark Workflow、GeoPython Workflow、PointCloud Workflow、Document Workflow 和 Manager Raster Mosaic 的宿主机 Python Runtime 每次启动和重启必须共用同一依赖同步函数，并遵循以下规则：

- **声明范围**：调用方显式传入需要 editable 安装的本地包目录，只有这些目录进入安装命令和输入指纹。Agent/Copilot 与前五个 Runtime 声明 `common-python`，Raster Mosaic 不声明该包。
- **安装互斥**：依赖安装通过 `.dev-state/python-dependencies.lock` 文件锁互斥，避免多个 editable 安装同时改写 `common-python` 构建元数据。锁由操作系统在安装命令退出时释放，锁文件保留，不通过删除锁文件解锁。该锁只协调内部依赖安装，不替代工作区生命周期锁；Docker 构建具有独立上下文，不参与宿主机 Python 安装锁。
- **指纹记录**：每个 venv 在 `.addp-dependency-fingerprint` 保存上次成功同步的输入与安装环境指纹。输入覆盖完整 `requirements.txt` 及其引用文件、显式声明的本地包构建声明与源码，排除本地包的虚拟环境、构建产物和缓存；环境覆盖 Python 解释器身份、已安装包版本、依赖元数据和 editable 来源。
- **复用与失效**：只有指纹相同且 `pip check` 通过时才跳过安装；已有虚拟环境或少量模块可导入不能单独作为复用依据。无记录、输入变化、包缺失、包版本或来源变化、依赖检查失败时，在安装锁内重新检查，仍失效时安装完整 requirements 及调用方显式声明的 editable 本地包，避免并发调用重复安装。
- **成功记录与失败处理**：仅在安装和 `pip check` 成功、输入在安装期间未变化后，原子写入新指纹。失败必须撤销本次同步记录并阻止启动。
- **启动准备**　Agent、Copilot 和 Knowledge 共用 Backend 准备函数。Knowledge 在全量或选中该模块的局部重启时，为 OpenAPI 导入同步 Python 3.12 环境及本地包 `common-python`。是否启动后端另由本机开发配置决定。重启按[时序表](#一生命周期互斥)在导入应用生成 OpenAPI 前同步依赖，随后 `start` 复用成功指纹。未选 Backend 不准备，普通 `start` 不改运行中 Backend 的环境。其他 Runtime 由 `start` 同步、预检导入和原生依赖。requirements 相对 editable 路径以对应 Runtime 目录解析。

### Runtime 补充约束

PointCloud Workflow 原生开发使用独立 Conda 前缀 `engines/pointcloud-workflow/venv`，固定 Python 3.12、PDAL core/E57 2.10.2，并将所有传递原生库留在该前缀。start/restart 共用唯一原生入口；原生包声明与真实加载、驱动及三点 COPC 转换共同作为准备门禁。运行中环境只读校验，不能就地更新依赖。HTTP 回环监听按原生 PID 和端口归属验证；stop 只管理原生进程，开发入口不构建镜像。Hosted Manager T4 同样使用原生入口；生产 Compose 使用产品镜像。开发入口拒绝非 Conda 前缀，不自动删除未知环境或接管外部监听者。

Document Workflow 原生开发只处理可信文件，以非 root 开发用户运行；venv、profile 和工作目录不是文件沙箱。Python 3.12 venv、官方 LibreOffice 26.8.0.3 和固定 Noto CJK 字体属于独立 Runtime；官方包与字体按 SHA-256 校验后安装到工作区私有目录，Fontconfig 不继承系统字体配置。start/restart 共用唯一准备入口，运行中只读校验。启动准备只检查依赖完整性、LibreOffice 版本和服务导入，不执行样例转换；实际中文 PPTX 转 PDF 由独立标准入口 `make test-document-native` 验证，并由 Platform CI 的 Document Workflow Job 调用。HTTP 只监听回环并核对原生 PID/监听归属及健康响应；stop 只管理原生进程。Hosted Manager 使用同一原生入口，跨模块真实转换仍由 Manager T4 验证；生产镜像继续执行非 root、只读文件系统与能力限制。开发入口检测到同名 `document-workflow-engine` 容器或外部监听者时拒绝启动。

Spark Workflow 本地开发统一使用宿主机 Python 3.11/3.12 虚拟环境和 OpenJDK 11，与 Business Spark Worker 保持 JVM 主版本一致。`start.sh -spark-workflow` 与 `restart.sh -spark-workflow` 共用唯一原生启动入口。全套与局部重启均先停止所选服务，再完成 Java、Python、依赖和共享地址验证；准备失败的服务不启动，入口返回非零。HTTP 仅绑定 `127.0.0.1`，就绪必须同时验证原生 PID、监听归属和 HTTP 健康检查；`stop.sh` 按原生 PID 停止服务。macOS 使用 `host.docker.internal` 公布 Driver 与回环数据端点，需要在本机 `/etc/hosts` 配置 `127.0.0.1 host.docker.internal`；Docker Worker 保留 Docker 内置解析。该方式不依赖 Docker Desktop host networking。生产 Compose 和 Hosted 产品验收使用独立容器入口，仍验证同一应用的镜像默认启动命令。

GeoPython Workflow 本地开发统一使用不继承系统包的 Python 3.12 虚拟环境与原生 GDAL，Python 绑定版本必须与 `gdal-config --version` 一致。PGeo 依赖 MDBTools 与 unixODBC，驱动配置限于 Runtime 自身。GDAL/PROJ 资源目录从原生依赖派生，仅注入该 Runtime；不得继承 Anaconda 的资源目录或插件目录。start/restart 共用原生入口，重启先停止所选服务，再完成依赖、PGeo/FileGDB/COG 驱动、坐标系和 HTTP 端口归属验证；准备失败的服务不启动，入口返回非零。原生开发与产品镜像统一使用单 Worker、四线程 Gunicorn，监听就绪后在同一 Worker 中异步注册。开发入口不构建镜像，栅格 Hosted T4 使用根产品构建入口及独立 Runtime 所有权。

Manager Raster Mosaic Runtime 属于 Manager，随 `stop.sh -manager` 停止、随普通 `start/restart -manager` 启动，独立进程验收入口不隐式启动它。本地开发统一使用 Python 3.12 独立虚拟环境，禁止继承系统 site-packages。停止后的准备阶段自动重建不符合该约束的环境；正在运行或端口被占用时不得改写环境。GDAL 来源选择、资源目录派生和失效绑定源码重建由 `scripts/dev/gdal-env.sh` 唯一实现，GeoPython 与 Raster Mosaic 共同调用；各自检查业务所需驱动，Raster Mosaic 仅要求 GTiff/COG、GDAL NumPy 数组和坐标系能力，不依赖 PGeo/MDBTools。不安装或追踪未声明的 `common-python`。原生 GDAL 加载、版本、数组绑定、驱动和坐标系检查每次执行。保留 Manager 主服务的既定启动策略：Raster Mosaic 准备失败明确报告并跳过该 Runtime，不将其计为就绪；启动后须核验 PID、监听归属和健康响应。

GDAL 绑定重建必须先准备 setuptools 与 wheel，并使用已同步的 Runtime NumPy 和 `--no-build-isolation` 从源码编译，禁止复用缓存 wheel；否则 GDAL 包可能安装成功但缺少 `_gdal_array`。编译工具安装和绑定重建均遵循[公共安装互斥规则](#python-依赖同步)，完成后重新检查数组绑定、版本和 pip 依赖。Linux CI 与原生开发共用此入口，不能另走直接 `pip install GDAL` 的准备路径。

### Node 依赖安装

Node 运行时统一沿根 `.node-version` 的稳定主版本，由 `scripts/utils/node-runtime.sh` 校验当前 PATH 中的实际解释器。`start.sh`、`restart.sh` 和 `keepalive.sh` 在生命周期锁、配置加载及任何启停副作用前检查；尤其重启不能先停止正在运行的服务再发现 Node 版本不符。停止入口不依赖 Node，仍可清理旧进程。依赖安装、前端测试、镜像构建及本地 CI 复用此校验，不各自维护版本比较逻辑。校验不会安装工具、切换版本或重启服务。

原生开发的 Node 版本检查、依赖安装、Vite 启动、JupyterLab 扩展构建和根 Makefile 的前端测试与构建均不需要机器身份。执行 Node 或 npm 前，启动器只在对应子进程中移除所有以 `_SERVICE_CLIENT_SECRET` 结尾的环境变量，匹配时忽略大小写。新模块无需补名单。父进程仍按[进程身份与运行日志](#进程身份与运行日志)分发业务凭据，前端保留端口、代理和构建参数。此约束仅覆盖标准入口的环境继承，手动运行 npm 和文件访问权限由操作者管理。

前端后台进程的标准输入接 `/dev/null`，日志各自落盘。继承 TTY 会让 Vite 启用 readline，启动器退出后后台进程组可能因 `read EIO` 退出。此约束独立于 Node 版本，禁止吞错或自动重载掩盖。

所有 Node 单元提交 `package-lock.json`，启停期间视为只读。缺锁文件在安装前失败，启动和重启仅由 `scripts/dev/node-dependencies.sh` 执行 `npm ci`。只有显式维护依赖才用 `npm install`，须一并审查和提交 `package.json` 与锁文件。Hosted Online 等干净构建要求安装前后仓库不变，禁止忽略、关闭检查或预检前还原来掩盖污染。

## 四、构建身份

所有由开发脚本构建的 Go 服务必须通过链接参数嵌入以下构建身份：

- `build_id`：本次构建的唯一标识；
- `git_commit`：构建时仓库 HEAD，无法取得时为 `unknown`；
- `source_fingerprint`：该服务构建输入的 SHA-256 指纹；
- `built_at`：UTC RFC3339 构建时间。

`source_fingerprint` 必须通过 Go 构建图覆盖当前目标使用的全部工作区源码、CGo/汇编文件、`//go:embed` 资源、模块依赖文件以及 `go.work/go.work.sum`。同时纳入实际 Go 版本、目标架构、CGo 开关及编译选项、实验开关、GOFLAGS 和目标构建参数。不得按少量文件扩展名猜测构建输入。第三方依赖内容由 `go.mod/go.sum` 锁定，仓库内的 `.gomodcache`、`.gopath` 和其他运行缓存不得进入指纹，否则同一源码会因缓存位置不同产生不同身份。脏工作区不能只使用 Git commit 作为运行版本身份。

### Python Backend 身份

Agent、Copilot 和 Knowledge 后端不生成可复用的编译产物。Knowledge 使用预置的私有库，由应用在登记前只读核验。标准 `start.sh` 在依赖同步和适用的数据库准备成功后，使用 `build-identity.sh` 为本次解释执行输入生成同名的四项身份，通过 `ADDP_BUILD_ID`、`ADDP_GIT_COMMIT`、`ADDP_SOURCE_FINGERPRINT`、`ADDP_BUILT_AT` 传给子进程；覆盖外部继承值，生成失败则不启动。已运行进程复用时不重新准备或改写身份。每次实际启动重新生成唯一 `build_id` 和 UTC RFC3339 `built_at`，`started_at` 仍由业务进程产生。

指纹覆盖模块 Backend 文件（包括提示词和迁移）、`common-python`、完整依赖声明及其引用文件、实际解释器和已安装包元数据；Agent 还覆盖平台 `skills/`。依赖与环境部分复用标准 Python 依赖指纹。启动身份生成器、依赖准备及进程启动器也进入输入。模块和 Skill 遍历排除测试、虚拟环境、缓存、构建产物、日志、`.env` 和包安装生成的元数据目录；共享包与依赖部分遵循既有依赖同步指纹；运行配置和密钥不作为源码归档或身份输出。输入按相对工作区路径排序并对内容计算 SHA-256，环境部分保留依赖同步所识别的解释器及安装位置，因此指纹用于辨认实际部署输入，不承诺跨部署位置相同。

共享 Python 健康响应沿用 `common-python/addp_common/module_lifecycle.py` 的唯一消费者。Hosted 使用同一标准启动链，不单独拼装身份，不以预期提交替换实际 HEAD，不放宽构建身份预检。

## 五、健康响应

Go HTTP Backend 的公开 `/health/live` 使用 `common/buildinfo`，Python Backend 使用上述共享 Python 消费者返回统一构建身份；`/health/ready` 复用同一身份并增加模块就绪事实。完整响应与状态码契约以 `addp-API设计规范.md` 为准。`/health/live` 至少包含：

```json
{
  "status": "live",
  "module": "model",
  "build_id": "20260813T152509Z-model-39417-21871",
  "git_commit": "a81f3c...",
  "source_fingerprint": "sha256:...",
  "built_at": "2026-08-13T07:25:09Z",
  "started_at": "2026-08-13T07:25:18Z"
}
```

`status` 和 `module` 必须存在。构建身份字段在非开发脚本构建场景下允许为 `unknown`，但字段不能缺失。模块不得维护另一套构建身份字段或改变统一字段语义；旧 `/health` 不保留。

健康检查不纳入 Swagger 公开业务路由覆盖，不要求认证，也不得返回密钥、环境变量或主机敏感信息。

## 六、验证要求

`make test-platform` 将 `make test-dev-lifecycle` 纳入 Platform CI。该入口在临时工作区运行确定性夹具，不接管开发服务。按下表对照正文检查成功、失败与隔离路径。

| 主题 | 必验差异 |
| --- | --- |
| [互斥与启停](#一生命周期互斥) | 竞争立即拒绝并显示持有者，嵌套重启继承锁。全量、单模块、多模块和各扩展服务分别验非法参数、依赖变化、预检、停止及准备失败的停止位置。未选模块、公共依赖及外部工作区的进程、HTTP、缓存和环境保持。 |
| 退出与就绪 | 覆盖 Worker、前端子进程、残留监听、Runtime、launchd 顺序及 System 的 `graceful`、心跳和清理退出。批次核扫描次数、IPv4/IPv6、重复及已退出监听、扫描失败、端口冲突和其他进程代答。核 Runtime 实际并发、子 shell 隔离与失败后等待。 |
| [构建](#二原子构建) | 失败保旧产物，输入中途变化拒发，重启保 Go 缓存和源码时间戳。Swagger 验同内容复用、源码／共享类型／本地 replace／工具／Go 环境／产物失效、校验中变化、失败不发布缓存及并发互斥。 |
| [依赖](#三运行时依赖构建输入) | Python 验首装、同输入跳过、声明／共享包／环境变化、失败撤销缓存、并发重查与失败后重新获锁，Model3D 启动与重启同入口。Node 验缺锁阻断、仅 `npm ci` 和锁文件不变。 |
| [构建身份](#四构建身份)与[健康](#五健康响应) | Python Backend 逐项改变源码、提示词、迁移、Skill、共享包与依赖环境，核覆盖继承值、生成失败阻断、运行中不重算、live/ready 同身份。Go 核 `/health/live` 的运行产物与 `/health/ready` 的真实就绪，`started_at` 只取进程启动时间。 |

## Meta、Transfer 与 Quality Worker 启动单元

原生开发部署分别选择下列 Worker 的副本数，均默认 `1`，只接受规范字符串 `1`、`2`。这些是部署输入，与单个 Worker 的任务并发数分开，不进入模块运行配置或 Monitor 管理 API。非法值在启动设施、构建及重启停机前拒绝。

| Worker | 副本配置 | 唯一启动单元 | 共用产物 |
| --- | --- | --- | --- |
| Quality | `ADDP_DEV_QUALITY_WORKER_REPLICAS` | `quality-worker-1`、`quality-worker-2` | `addp-quality-worker` |
| Meta | `ADDP_DEV_META_WORKER_REPLICAS` | `meta-worker-1`、`meta-worker-2` | `addp-meta-worker` |
| Transfer 单次同步 | `ADDP_DEV_TRANSFER_BOUNDED_WORKER_REPLICAS` | `transfer-bounded-worker-1`、`transfer-bounded-worker-2` | `addp-transfer-bounded-worker` |
| Transfer 持续同步 | `ADDP_DEV_TRANSFER_CONTINUOUS_WORKER_REPLICAS` | `transfer-continuous-worker-1`、`transfer-continuous-worker-2` | `addp-transfer-continuous-worker` |

单副本也使用编号单元；PID 按启动单元保存，不保留旧单 Worker PID 或指标计划别名。每个新进程沿正式日志启动器生成独立身份，同一进程重登记身份不变。每个单元只消费自己的指标端点与 TLS 目录；同机单元共享实际主机声明，不共享实例身份。标准启动只补缺失单元，已运行单元不被重启；存在运行中、未被新数量选择的 Worker 时拒绝缩容，部署方须显式停止或重启对应模块后再应用数量。PID 复用、其他工作区或其他程序不得被当成本单元已运行。

Transfer 持续同步双副本不允许同时设置固定 `TRANSFER_CONTINUOUS_WORKER_INSTANCE_ID`，必须在启动及重启停机前拒绝；沿已有入口为每个进程生成独立租约 Owner，单副本保留该显式配置。单次同步复用既有 claim，持续同步复用既有租约和 fencing；本次不改变任务并发度、租约语义或调度器。

Quality 复用既有 bounded claim、独立 Worker ID 与租约，不改变任务并发和业务执行协议。

模块级 `stop.sh -meta/-transfer/-quality`、`restart.sh -meta/-transfer/-quality` 覆盖所选模块全部编号单元，保持其他模块及公共依赖。Backend 先迁移并 Ready、Worker 仅校验 schema 的顺序不变。进程资源观测、System 登记与主机绑定沿既有协议，不新增权限或副本管理实体。首次切换前由部署方停止原服务，再按标准入口启动，不在线接管旧实例。生命周期夹具验证进程隔离，不代替真实登记、主机绑定或多 Worker 业务任务的 Hosted 验收。

## 进程身份与运行日志

原生开发、专用 Runner 和 GitHub Hosted 共用 `start.sh`，按启动单元、模块和角色分发 `*_SERVICE_CLIENT_SECRET`。Backend、Gateway 和 Worker 只继承本模块身份，System Backend 另保留初始化机器账号所需的凭据。持续 Worker 的专用身份只交给 System Backend 和持续 Worker。未知单元及未声明的机器凭据默认不分发。此处约束环境继承，文件读取权限仍由操作系统控制。

原生开发和专用 Runner（包括自管 Kingbase 入口）从工作区 `.dev-state/transfer-continuous-worker.key` 读取持续 Worker 专用凭据，不能用继承的环境变量替代。GitHub Hosted 使用当轮生成的专用凭据。只有 `ADDP_ONLINE_HOSTED=1` 选择当轮凭据来源。部署方式不改变机器身份的接收范围。

专用 Runner 在启动 Infra 和应用时保留部署配置。单独执行的业务夹具、浏览器安装与验收命令不继承机器凭据。

Online 验收按子进程的实际用途显式传递环境变量，统一入口见 [online_browser.py](../../scripts/test/online_browser.py)。

- 浏览器安装只接收运行路径、缓存、镜像、代理和证书等配置。安装失败沿原流程退出并清理。
- Playwright 测试进程只接收场景所需的账号、接口令牌和测试输入。普通登录场景不接收数据准备令牌。需要实际切换角色、撤权或变更测试库密码的场景，按步骤保留相应身份和必要的测试文件。Chromium 子进程只接收操作系统运行参数。
- 引擎恢复、Transfer 仅插入、Iceberg、SQL 连接池和 HighGo 超时场景的中途准备动作由 Runner 通过本轮私有 Unix 套接字受理，限场景所需的固定动作，退出时关闭。SQL 连接池和 HighGo 的 Playwright 进程不接收整套凭据目录或 Docker 连接配置。SQL 页面通过独立临时文件读取预期值和泄露检查摘要，仅 Hosted 表单操作另取初始、切换账号、轮换及预热所需密码。故障模拟密码留在 Runner。本机 MySQL 页面无需数据库明文密码。以上措施限制主动传递的输入，无法阻止同一操作系统用户访问其他已知路径。
- 专用 Runner 的 `ADDP_ONLINE_ENV_FILE` 和自管 Kingbase 的 `ADDP_KINGBASE_GATE_ENV_FILE` 须在仓库和产物目录之外，使用绝对路径，文件归运行用户所有、无链接且权限为 `0400` 或 `0600`。这类外部配置由提供者维护，验收结束后保留。Kingbase 每轮在 `RUNNER_TEMP` 下新建独立的 `addp-online-secret-*` 目录（`0700`）。退出清理前核对目录身份和权限，删除后确认路径不存在。发现替换时保留现场并报告清理失败。强制杀进程或断电时退出清理可能无法执行。

验收用户、令牌和测试数据源凭据只供验收流程使用。`start.sh`、`restart.sh` 每次读入配置后，以及直接调用进程启动适配器时，按同一规则移除 `ADDP_ONLINE_*`、`ADDP_TEST_*` 和模块的 `*_TEST_DSN` 等测试凭据。仅保留部署模式、验收标志、产物目录、PG 对照组和编排观察所需的控制项。重启交接保留两个路径，冷启动 Infra 单独接收 `ADDP_ONLINE_ENV_FILE`，模块声明发布单独接收 `ADDP_ONLINE_SECRET_DIR`。业务进程不继承这两个路径。上层验收进程的登录、数据准备和清理输入保持不变。

原生开发已导出根配置，启动器设置 `ADDP_DEV_ENV_READY=1`，Go 的 `LoadEnv` 仍设置项目根目录，但不再补读根配置。Online 入口禁止根 `.env`，不设置原生开发标记和本地 Worker 领取观察标记。

原生开发、专用 Runner 和 GitHub Hosted 的 Python Runtime 依赖安装、原生工具检查、应用预导入及重启时的 OpenAPI 生成与校验均不接收机器凭据。启动器仅在执行 GeoPython、Spark、Model3D、PointCloud 和 Document 服务时分别导出各自的 `*_WORKFLOW_SERVICE_CLIENT_SECRET`。Math 与 Manager 的 Raster Mosaic Runtime 不接收机器凭据。Agent 和 Copilot 在依赖准备完成后，分别由既有日志启动器传递自身的机器身份。GeoPython 主进程、应用 Worker 及 Spark 应用收到 `ADDP_DEV_ENV_READY=1` 后不再搜索或加载根 `.env`。

标准启动边界在执行模块进程前产生 `ADDP_PROCESS_INSTANCE_ID`，共享 Go/Python 入口消费同一身份，登记、健康及日志不得各自生成不同 ID。启动器建立受控日志通道后直接 exec 业务进程，业务 PID 和信号语义保持不变；独立接收器不进入模块登记。真正重启产生新身份，同进程重新登记保持身份。源日志按实例追加和分段，禁止固定模块文件截断或应用文件与 stdout 双写。日志接收器使用有界队列并记录丢弃，日志故障不得无限缓存或阻塞业务。

受控输出、接收器所有权、源轮转、技术探针及可靠性边界统一遵循[模块服务运行日志规范](addp模块服务运行日志规范.md)，部署入口遵循 [Infra 指南](../../scripts/infra/docs/运行日志.md#模块实例运行日志)。

Hosted 模块注册恢复验收可通过受 `ADDP_ONLINE_HOST=1` 限定的 `--exact-process -copilot` 单独启动正式 Copilot Backend。精准停止同时核对 Python 命令、受管 PID 与模块工作目录；构建身份由标准 Python Backend 启动链生成。正式场景与清理统一见[部署与执行恢复](testing/scenarios/部署与执行恢复.md#module-registry-recovery)。
