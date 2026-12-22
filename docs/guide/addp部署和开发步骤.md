# ADDP 部署和开发步骤

基础设施、源码开发与容器部署按下列顺序操作。新增模块见[新模块指南](../spec/addp新模块开发指南.md#阅读导航) · [开发与容器部署专题](../../scripts/docs/开发与容器部署.md)。

## 快速开始

### 前提条件

源码开发需要 Docker/Compose v2、Git、Make、Python 3、根 `common/go.mod` 声明的 Go，以及按所选模块准备的 Python/GDAL/JDK 等依赖。容器部署的宿主工具与资源要求见对应模式。Docker Desktop 安装见[官方页面](https://www.docker.com/products/docker-desktop)。

### Node 工具链准备与诊断

按根 `.node-version` 安装对应主版本的稳定版，在运行 ADDP 的同一环境执行预检。

```bash
make dev-doctor
```

预检仅报告实际 Node/npm 路径和版本，不装依赖、不改锁文件、不启动服务。多版本机器可指定已核实的 `PATH`，测试、构建、重启均须沿用该环境。完整环境另验。

### 第一步: 启动基础设施 (必须首先执行)

先启动 PostgreSQL、Redis、FalkorDB、MinIO、Meilisearch 等 Infra。FalkorDB 为 Ontology 私有 Infra，已有环境需配置独立 `INFRA_FALKORDB_PASSWORD`。平台数据库和 Redis 的配置管理按[部署环境与密钥](../spec/configuration/部署环境与密钥.md#基础设施运行配置接入)执行。

```bash
bash scripts/infra/up.sh
bash scripts/infra/status.sh
```

核心容器、端口、Schema、桶、Redpanda 初始化和探针边界见[生命周期脚本](../../scripts/infra/docs/生命周期脚本.md#upsh)。旧 Meilisearch 1.7.6 卷不能用普通启动直接升级，必须先按[搜索迁移与回滚](../../scripts/infra/docs/备份恢复与搜索迁移.md#旧-meilisearch-卷迁移与回滚)完成 dump、新卷和回滚验证。新环境不受此例外影响。

### 第二步: 开发模式 (推荐用于开发)

**首次部署与升级。** 每套部署选一个平台库。开发和生产 Compose 共用[模块安装命令登记](../../scripts/infra/platform-database.sh)，部署凭据只交给安装进程。

1. 已有 PG 先核对本次模块的 schema 所有者、运行角色和版本。System 查 `system.schema_migrations`，Common 和已接入模块各查 `startup_schema_revision`。
2. 部署账号依次执行 System 的 `prepare-database system`、`prepare-database common`。System 就绪后根入口按所选模块执行 Go 的 `prepare-database`（如 `.dev-bins/addp-orchestrator prepare-database`）或对应 Python 环境的 `python -m prepare_database`。
3. 首装交付表、序列及后续对象权限。MySQL 退出码 3 时由 DBA 审阅并执行输出 SQL，再跑安装核验。System 缺历史摘要会报版本并停止，部署人员须核实历史后用 `prepare-database system` 恢复。

**日常启停。** 根 `.env` 或进程环境中的 `ADDP_DATABASE_RUNTIME_USER`、`ADDP_DATABASE_RUNTIME_PASSWORD` 对应预建运行账号，权限见[部署环境与密钥规范](../spec/configuration/部署环境与密钥.md)。入口核对工作区容器归属、端口和库名，启动前准备模块库，普通启动复用已运行服务。

```bash
bash scripts/dev/start.sh
bash scripts/dev/restart.sh -system
```

全量与局部选择见[启动脚本使用指南](../../scripts/docs/启动脚本使用指南.md#选择操作)，锁、进程归属、Swagger 预检和停服失败见[生命周期规范](../spec/addp开发服务生命周期与构建身份规范.md#一生命周期互斥)。端口看启动输出和 `.dev-state/ports.env`，不从 `.env` 猜测。

核心 Infra 健康即复用，不构建镜像或更新 Compose。关闭日志或指标不会触发 Infra 启动。所选观测异常时业务继续启动，入口返回非零。修复设施须显式执行 `bash scripts/infra/up.sh`。

<a id="startup-source-recovery"></a>

开发启动的采集恢复与监控摘要遵循[运行观测规范的统一部署分组](../spec/addp平台运行观测规范.md#采集来源统一部署分组2026-11-04)。

- **本地全量启动或重启**　`start.sh`／`restart.sh` 无参数或带 `-all` 时，刷新部署事实前按[统一采集入口](../../scripts/infra/metrics-sources.py)逐项核对 host、infra、business。只恢复已启用且符合原安装证明的来源，健康来源不动。首次安装、迁移、账号或配置变更由部署者[显式应用](../../scripts/infra/docs/指标中心与来源.md)。
- **局部模块启动或重启**。单模块、多模块选择和 Hosted 精确进程入口均跳过这项跨来源恢复与末尾监控摘要。
- **显式主机恢复**　部署者在仓库根运行 `./scripts/infra/host-metrics.sh recover`，只启动与有效证明完全匹配的既有停止容器。证明失效或组件缺失须重新应用。单独恢复 Infra／Business 不处理主机。

全量启动末尾只读汇总指标中心、控制入口、来源恢复计数与失败原因、运行状态及镜像，回执仅存本进程。镜像不可用或 Redis／MinIO 缺当前私有卷工具声明时，即使运行中也报异常。状态不能证明账号、配置或完整恢复有效，按[原输出排查](../../scripts/infra/docs/指标中心与来源.md#startup-observation-stage-failures)。

本机实操核对七类来源状态与失败提示。采样、主机关联与指标有效性另查 Monitor。隔离门禁与实操分列于[本机启动摘要复验](../spec/testing/evidence/Monitor采集来源与引擎指标历史证据.md#主机恢复的空dns表示差异误拒绝2026-11-05) · [采集恢复历史证据](../spec/testing/evidence/Monitor采集来源与引擎指标历史证据.md#source-lifecycle-history)。

普通选择保留 System Backend、Gateway、Console，按[模块选择启动指南](../../scripts/docs/模块选择启动指南.md#如何合并依赖)合并 Meta 等依赖与 Asset 例外，不拉起全部前端。Engine Runtime 的[显式选择](../../scripts/docs/模块选择启动指南.md#显式选择-runtime-联调)、全量启动和 Manager 自有 Raster Mosaic 见该节。

开发模式优先使用原生依赖，SuperMap 受 SDK 平台限制。产品部署保留容器方式。

- GeoPython 使用原生 Python/GDAL/MDBTools/unixODBC，容器部署按[GeoPython 指南](../../engines/geopython-workflow/docs/geopython-workflow容器管理指南.md)执行。
- Spark 使用原生 JDK 和 Driver/Worker 可达配置，产品镜像见[Spark README](../../engines/spark-workflow/README.md#配置与启动)。
- Model3D 保持原生 macOS 开发和 Linux 产品容器，NFS/localfs 根必须在 Runtime 内可达，私有工具包和 MinIO 约束见[Model3D README](../../engines/model3d-workflow/README.md)。
- PointCloud 使用隔离 Conda 前缀、PDAL/GDAL/PROJ/E57 原生库和 `POINTCLOUD_WORK_HOST_PATH` COPC 工作目录。产品部署见[PointCloud README](../../engines/pointcloud-workflow/README.md)。
- Document 使用独立 venv、LibreOffice profile 和可信文件的原生开发环境；产品 Compose 保留非 root、只读根文件系统和能力限制，见[Document Workflow README](../../engines/document-workflow/README.md#启动)。
- Raster Mosaic Runtime 归 Manager 所有，随 Manager 受控启停，不用 Docker 镜像替代原生开发依赖。
- SuperMap 开发和产品均使用与 SDK 平台匹配的容器、许可和 NFS 权限，见[SuperMap README](../../engines/supermap-workflow/README.md#本地依赖与两层镜像)。

改依赖先停受影响 Runtime，再更新锁文件与环境并重启。不得接管外部监听者或改写运行中环境。

### 第三步: 构建模式 (用于 Docker 镜像构建)

```bash
# 编译 Go 二进制文件
make build

# 构建 Docker 镜像
make build-images

# 只构建点云转换运行时镜像（内置 PDAL）
make build-images IMAGE_BUILD_ARGS="--services pointcloud-workflow-engine --force"

# 生成部署包（如需要）
bash scripts/build/package.sh
```

标准入口 `make build`、`make build-images` 分别调用 `scripts/build/compile.sh`、`scripts/build/build-images.sh`。按需指定 `make build BUILD_ARGS="--arch amd64 --services system-backend,gateway"`。Go 按依赖指纹复用产物，写入构建身份供 Online 预检。

默认微服务清单不含单体。单体后端须[显式构建](#独占-linux-单体站点)，同架构 Linux 上用 `make package-monolith` 生成后端包，`make package-monolith-site` 生成可自配扩展的核心站点包。首装或同版本回切用 `make package-monolith-release`，含核心、Python／Jupyter／Business 扩展和管理入口。

独占空 Docker 环境先验站点包，再在空目录用 `tar -xpf <站点包路径>` 保留权限。`umask 077` 下普通解压可能使 PostgreSQL 无法读取挂载配置。以获授权账号预览已扫描表，核 `preview_type=table` 和实际行。未加载插件也可能返回 HTTP 200。

跨 Registry 推送与打包顺序见[构建流程](../../scripts/docs/构建打包与推送.md#完整构建流程)，参数见[部署包专题](../../scripts/build/README.md#packagesh)，故障见[镜像推送排查](addp常见故障排查.md#按现象查找)。制包、送达、启动和业务验收分别核实。

交付前按改动范围选择门禁。

```bash
# 当前工作区：包含已跟踪和未跟踪改动
make test-changed

# 一段已提交变更
make test-changed BASE_REF=<ref>

# 明确验证单个 owner 的 T0-T3 门禁
make test-module MODULE=<模块>
```

### 第四步: 本地 Docker Compose 模式

#### 独占 Linux 单体站点

制包机与安装机须为同架构 Linux（AMD64 或 ARM64），各用独占本机 Docker。制包端支持 `docker image inspect --platform` 与 `docker image save --platform`（已用 29.5.2）。指定 `DOCKER_HOST`，取消 `DOCKER_CONTEXT`。从干净工作树统一设置 `REGISTRY` 和 `IMAGE_TAG`（默认 Git 短提交号，正式发行拒绝 `latest`），再准备同提交的微服务、前端、Worker、设施、可选组件和三个独立扩展镜像。

```bash
export REGISTRY=localhost:5001 IMAGE_TAG="$(git rev-parse --short HEAD)"
```

| 镜像 | Linux AMD64 默认值 | Linux ARM64 默认值 | 单体制包覆盖变量 |
| --- | --- | --- | --- |
| 平台 PostgreSQL | `${REGISTRY}/addp-infra-postgres:${IMAGE_TAG}` | `pampa0629/addp-postgres:15-arm64` | `POSTGRES_IMAGE` |
| Business PostGIS | `postgis/postgis:15-3.4` | `imresamu/postgis-arm64:15-3.4` | `BUSINESS_POSTGRES_IMAGE` |

AMD64 可用 `make build-images IMAGE_BUILD_ARGS="--verify --services infra-postgres,infra-minio"` 在制包机本地构建平台数据库和 MinIO。两个环境均使用 `addp-minio:RELEASE.2025-10-15T17-29-55Z`，使用上述构建结果时在独占引擎执行 `docker tag "$REGISTRY/addp-infra-minio:$IMAGE_TAG" addp-minio:RELEASE.2025-10-15T17-29-55Z`。准备好所有镜像后在仓库根目录执行以下命令。

```bash
make build BUILD_ARGS="--services monolith"
make build-iam-bootstrap GOOS=linux
make package-monolith-release
```

输出为 `dist/addp-standalone-<版本>-linux-<架构>.tar.gz` 和同名 `.sha256`。同版本同架构的已有输出不会被覆盖。下方手册同步写入离线包根目录的 `README.md`。

<!-- standalone-manual -->

#### 首次安装

准备与安装机架构一致的发行包和同名 `.sha256` 文件，先在空目录核对摘要。使用专用 Linux 主机、Python 3.11 或更高版本、Bash、OpenSSL、Docker 和 Compose v2 或更高版本。首次安装要求专用引擎没有容器和卷。不要清空已有引擎来满足条件。只安装所需扩展，以下示例预检了全部三种，若不需要请去掉 `--extensions` 及其参数。

下例使用 AMD64，请将发行包名称换成实际文件名。确认本地套接字属于专用空引擎后再设置环境变量。

```bash
release=addp-standalone-v1.2.3-linux-amd64
sha256sum -c "$release.tar.gz.sha256"
tar -xzpf "$release.tar.gz"
cd "$release"
./addp version --verify
unset DOCKER_CONTEXT
export DOCKER_HOST=unix:///var/run/docker.sock
./addp preflight --profile standard --port 18543 --extensions geopython jupyter business
./addp wizard
```

`preflight` 按计划选用与 `install` 一致的 `--profile`、`--components` 和端口，可省略 `--extensions`。默认检查标准安装和回环端口 18543。它检查引擎独占、系统和镜像架构、依赖、目录与配置权限、端口、所选归档及摘要，报告资源和磁盘余量。归档大小只供估算，需另留解压和数据空间。预检不导入镜像、不创建站点。向导确认和脚本安装会在首次导入前重做检查。

`RELEASE.json` 记录版本、制包仓库提交、UTC 制包时间、目标架构和扩展名称。安装前 `./addp version --json` 可离线查询，安装后还会核对站点与引擎归属、报告当前运行形态和发现的镜像差异。加 `--verify` 按 `RELEASE.SHA256SUMS` 校验整包，缺少未选扩展也会失败。服务健康度另用 `diagnose`。制包提交标识制包工作树，交付前仍须核对预构建镜像和二进制的来源。镜像 ID 分别见站点和各扩展的 `images.json`。整包校验覆盖所有文件，安装器沿用站点和各扩展各自的 `SHA256SUMS`，仅要求所选的镜像归档。核心站点的 `images-core.tar` 含回切镜像和统一 Web 镜像，其他组为 `images-ai.tar`、`images-raster.tar`、`images-cdc.tar`。只需要站点包时可单独执行 `make package-monolith-site`，自行配套所需扩展。

发行包内的 `./addp` 调用原有的 `monolith/deployment.py`。下文运行命令中的 `python3 monolith/deployment.py` 可换成 `./addp`，包括 `install` 和 `add`。`./addp start` 以单体方式启动，`./addp microservices` 在本站点内回切到同版本微服务。扩展仍独立启停。请在解包目录运行，管理员清单的相对路径也按该目录解析。

在交互终端执行 `./addp` 或 `./addp menu`，每次选择一项操作，输入 `q` 退出。未安装时可查版本、安装或从新包升级。已安装时可查版本、状态、诊断，启停站点、切换模式或管理扩展。失败升级在原站点提供恢复和停稳入口。升级、恢复和切换默认仅预检，选择继续后仍需确认。非交互环境无参数时显示帮助，脚本用原有子命令，直接执行子命令不会等待菜单确认。

| 安装方式 | 包含内容 | 单体正常运行时的常驻容器数 |
| --- | --- | --- |
| 基础 `basic` | Go 单体、Nginx、Security 服务与 Worker、Meta 和 Quality Worker、Transfer 两类 Worker，以及 PostgreSQL、Redis、MinIO、Meilisearch、FalkorDB | 13 |
| 标准 `standard`（默认） | 基础加 `ai` 和 `raster` | 17 |
| 自定义 `custom` | 基础加显式选择的一个或多个组件，不能重复 | 依选择增加 |

- `ai` 增加 Inference、Copilot 和 Agent 三个后端，沿用平台的数据库准备和模块声明发布流程。没有选择时，站点屏蔽 Agent 和 Inference 静态入口。模型部署和场景绑定仍由部署方完成。
- `raster` 增加栅格镶嵌服务。两种后端形态的 Manager 都通过站点内网使用该服务。
- `cdc` 增加单节点 Redpanda 和 Kafka Connect。初次启用时执行一次 Redpanda 初始化。单体站点新装或增装 CDC 时，Kafka Connect 使用 512 MiB 初始堆和 1 GiB 最大堆，给冷启动插件扫描留出空间。升级已有 CDC 站点只调整仍使用原默认值 `-Xms512m -Xmx512m` 的 Connect，自定义堆参数保持原值。只提供站点内的消息和连接器基础设施，不自动接入外部源库或创建同步任务。

在解包目录执行。先设定独占、无容器和数据卷的本地 Linux Docker 引擎的 `DOCKER_HOST=unix://...` 并取消 `DOCKER_CONTEXT`。安装方式与 `--platform-admin-mode standard|simple` 独立，租户管理员沿用原有授权。

在 Linux 站点本机使用交互终端执行 `python3 monolith/deployment.py wizard`。按提示选择基础、标准或自定义安装、独立扩展、管理员模式和回环端口。自定义组件用空格分隔，例如 `raster cdc`。三种安装方式都可另选 `geopython jupyter business`，直接回车跳过。选择 Business 时可输入 `postgres mysql minio` 的子集，回车安装三项。选择子集仍会导入完整 Business 镜像包，仅创建和启动所选服务。

向导展示站点计划、归档清单、引擎资源和站点目录所在文件系统的剩余空间。确认后先校验所选包的完整性、镜像架构和 Jupyter 前提，再导入镜像。站点启动后按序安装独立项目，之后引导 IAM 初始化。扩展失败会中止向导并保留已启动的项目和站点数据，按下文检查并完成剩余安装，随后使用 `iam-prepare` 和 `iam-apply`。确认前输入 `q` 或直接拒绝确认即可退出。端口占用、镜像缺失、校验不通过或引擎非空都会阻止安装。资源只展示，不设固定门槛。Docker 数据盘与站点目录可能位于不同分区，请另行确认镜像和数据卷所需空间。

#### 初始化管理员并验证登录

服务就绪后可输入已准备好的管理员清单文件路径，依次进入原有 `iam-prepare` 和 `iam-apply` 终端流程。按[初始化指南](addp%20IAM三员初始化操作指南.md)处理一次性密钥、密码和验证码。留空则稍后单独初始化，此时平台服务已经启动，尚未创建管理员。管理员初始化中断后按指南恢复，不重复安装。

首次初始化时，标准模式按指南准备三名管理员，简单模式只填一名 `platform.simple_administrator`。若向导中留空，在交互终端依次运行下列命令。清单路径请换成实际路径，密码、一次性密钥和验证码只能在受控终端交互输入。已有管理员的站点不要重复初始化。

```bash
./addp iam-prepare
./addp iam-apply --manifest /secure/admin.json
```

在安装机打开 `http://127.0.0.1:18543`（替换为实际端口），按管理员模式登录。创建或选择租户后，由单独的租户管理员登录，确认租户和日常管理范围。若仅能打开登录页，先核对初始化和账号所属范围，不要通过放宽权限排查。

#### 脚本安装和增装组件

跳过向导时以下三条任选一条。安装后按上节初始化，命令行默认使用标准三员。新站点选择简单模式时追加 `--platform-admin-mode simple`。

```bash
python3 monolith/deployment.py install --port 18543 --profile basic
python3 monolith/deployment.py install --port 18543 --profile standard
python3 monolith/deployment.py install --port 18543 --profile custom --components raster cdc
```

例如基础安装后需要 AI 和 CDC，补齐同一包的对应镜像归档，在维护窗口执行以下命令。增装完毕站点保持停止，按需启动单体或使用 `microservices` 在站点内回切。增装不重建站点和已有数据库角色，不支持移除组件。增装前备份站点状态和数据卷，失败时保留原站点清单，已写入的数据卷和数据库变更不会自动撤销。

```bash
python3 monolith/deployment.py stop
python3 monolith/deployment.py add ai cdc
python3 monolith/deployment.py monolith
python3 monolith/deployment.py status
```

#### 日常启停与健康检查

每次新开终端都要重新确认 Docker 套接字归属，按首次安装的示例设置环境并进入原站点目录。`./addp` 进入菜单，`./addp version` 查看版本和当前模式，`./addp status` 查看容器。记录当前模式后暂停新任务，待任务结束再用 `./addp stop` 停机。重新启动时单体用 `./addp start`，微服务用 `./addp microservices`。如果只想恢复微服务模式，不要运行 `start`。

在站点目录执行 `./addp diagnose` 查看基础诊断。加 `--json` 可将结构化结果输出到标准输出。诊断沿用站点引擎和网络归属检查，根据实际运行形态核对常驻容器、健康检查、镜像、重启和内存不足退出标记，并请求站点回环入口的 `/health/ready`。未配置容器探针的服务只能确认进程状态。停止、部分运行、两种形态冲突或入口未就绪时返回非零。诊断不启停容器，不采集日志正文、环境变量或凭据，不证明 IAM 已初始化或外部数据链路可用。

站点内的 Worker 和已选组件随站点启停，切换后端形态时保持运行，不新增宿主端口。站点仅提供隔离内网和回环 HTTP 入口。启动后检查服务就绪、Gateway 业务接口和所选组件的实际功能。计算引擎和 Business 按需独立安装。完整观测需另外配置专用证书和受控的 HTTPS 入口。

#### 按租户诊断 CDC

在安装了正式 `addp-common` 的可信管理终端进入解包目录。使用有 `transfer.task.read` 权限的租户用户，通过正式 CLI 登录目标站点，核对当前租户。地址使用 HTTPS 或本机回环 HTTP。

```bash
url=https://addp.example.org
addp --base-url "$url" auth login --device
./addp diagnose-cdc --base-url "$url" --tenant 2 --observe 20
```

命令只读当前租户可见的持续 CDC 任务。JSON 按任务 ID 分列捕获和消费状态。先看 `capture`，例如 `task_not_running` 表示 Connect 内部任务未运行，`source_offline` 表示探测源库离线。再看 `consumption`、已提交位点和积压量。暂停消费时捕获仍应健康，`position_lost` 表示位点已丢失，须按原任务恢复规则处理。

默认只查一次。指定 `--observe`（0 至 120 秒）时，如有运行中积压，再读取一次。仅比较同一代次、时间递增且有效期衔接的样本。`no_progress` 只表示本窗口内有积压而已提交位点未前进。缺样、过期、重复样本或代次变化时无法确认进度。命令不读消息正文、不操作连接器、不恢复消费。需复核或查询失败返回非零。空列表只表示当前可见范围内没有匹配任务。验证目标数据仍须核对实际业务记录。

#### 导出脱敏诊断包

已安装站点可从菜单选择“导出脱敏诊断包”，也可在站点目录执行下列命令。只在本地生成文件，不上传，不重启服务。需要查看服务状态时仍可单独运行 `./addp diagnose --json`。

```bash
./addp diagnose --bundle
# 使用上一步实际打印的文件名查看内容
gzip -dc addp-diagnose-xxxxxxxx.json.gz | python3 -m json.tool
```

文件仅部署用户可读，每次生成新文件。异常或停机时仍可导出，命令沿用诊断的非零退出码。先看是否提示“已生成”，再判断站点健康。若站点归属、网络、清单校验失败或目录不可写，先排查本机环境。请逐项核对内容，按需交给授权人员，用后按本地制度清理。

| 字段 | 排查方法 |
| --- | --- |
| `release`、`site.mode`、`site.components` | 核对版本、架构、制包提交、运行模式和已选组件。独立扩展只列已安装名称，运行状态另查。 |
| `site.bound`、`site.ready`、`site.services` | 先检查回环绑定和入口，再查异常容器、镜像是否相符、重启次数、退出码、内存不足标记和最近的探针结束时间与退出码。未配置探针时没有探针记录。 |
| `resources` | 查看引擎核数和内存、站点及 Docker 数据盘剩余字节。两个路径可能共用磁盘，余量不可相加。`usage` 是运行中平台容器的瞬时 CPU 和内存百分比，CPU 可超过 100%。`missing_usage` 列出未采到的服务，缺失不能按零计算。 |
| `upgrade_pending` | 为真时保持停机，按恢复章节处理本次升级。 |

诊断包不含日志正文、探针输出、容器 ID、环境变量、连接地址、业务数据或凭据。需要模块日志正文时使用平台授权查询。不要发送整个站点目录、备份、`state` 或 Docker 完整检查输出。

#### 常见故障

| 现象 | 下一步 |
| --- | --- |
| 预检提示挂载文件不可读 | 首次安装前确认归档摘要，在新的空目录用 `tar -xzpf` 保留权限重新解包。不要递归放宽权限或覆盖已有站点。 |
| 引擎或网络归属不符、站点正忙 | 核对原用户、原目录及专用套接字，等待在途操作结束。不要改写 `state/engine` 或删除锁文件。 |
| 端口占用、入口未就绪 | 新装可重新选端口。已有站点检查冲突进程及 Nginx、Gateway 就绪情况，保留现场，勿直接停止其他服务。 |
| 容器反复退出或磁盘不足 | 核对重启数、退出码、内存不足标记及两处空间。先处理资源问题，保留卷和冷备，不执行全局清理。 |
| 入口正常但业务失败 | 分别核对租户、授权、引擎登记、扩展状态和实际业务读写。探针通过不代表业务可用。 |

#### 同版本切换与异常处理

选择维护窗口并暂停新任务。操作人确认在途任务结束，切换期间入口会短暂不可用。预检不判断业务任务是否结束。独立扩展由各自的命令管理。

1. 在原站点目录执行 `./addp microservices --check` 或 `./addp monolith --check`。入口核对站点归属、清单、挂载、平台卷、编排、目标镜像和当前模式。已停止时检查回环端口可用性。预检失败不会停止原服务。
2. 去掉 `--check` 执行，或在菜单中选择对应模式。当前模式已健康时直接返回。执行完成后核对目标模式、容器、镜像、回环绑定及 Gateway 就绪，再用 `./addp diagnose` 和实际业务复核，确认后恢复任务提交。
3. 如果报告混合模式、部分启动、服务异常或切换中断，保持任务暂停。用 `./addp diagnose`、`./addp status` 和本地日志确认实际状态。排除故障后，如需重新启动，先执行 `./addp stop`，确认停稳后重新预检并启动原模式。程序不会自动再切换、删除卷或恢复数据库。若有升级未完成标记，按下文升级恢复流程处理。

#### 升级已有单体站点

本入口用于同架构的离线发行包。默认要求部署模板与基础设施一致，支持下述已核对的模板变化。制包方先核对迁移路径和兼容性，再用 `UPGRADE_FROM="v1.2.2" make package-monolith-release` 声明支持的来源。可用空格分隔多个 Git 引用。制包时逐一核实是当前提交的严格祖先，将完整提交号写入 `RELEASE.json` 的 `upgrade_from`。留空时只允许新装。提交关系不能证明数据库可降级。其他服务拓扑、基础设施镜像或已有扩展配置变更仍需单独适配。

**停机前核对 Transfer 目标写入授权。** 旧任务曾经成功，不代表升级后原执行人仍能写入。暂停任务定义变更，在能访问旧站点的可信管理终端上，使用已安装正式 `addp-common` 的 Python 环境。以下命令中的 `addp` 是正式 CLI，`./addp` 是新版离线发行包内的运维入口。核对者须有当前租户的 `transfer.task.read`、`system.engine_access_grant.read` 及相关引擎的管理资格。没有这些资格时交由有权人员复核，不自动授予权限。使用 CLI 已支持的系统凭据存储，无需给离线安装机加装依赖。

```bash
# 在新版目录中执行。将地址、租户 ID 和拟执行任务的人员 Principal ID 换成实际值
url=https://addp.example.org
addp --base-url "$url" auth login --device
./addp review-writes --base-url "$url" --tenant 2 --principal 62
```

按租户和实际拟执行人分别运行。只检查该人员对本租户各有界任务**保存的已有表目标**的写入动作，不把创建人当执行人。只用 GET 读取业务接口，不启动任务或变更授权。当前覆盖原生 PostgreSQL、MySQL 已有关系表的快照追加、替换及水位增量合并。替换须分别核对原表删除和父范围新建、装载。输出 JSON 含任务 ID、目标、所需动作及缺项。结果涉及租户业务信息，请限制访问。

- `missing` 表示已核实缺少列出的动作。由有权人员按实际需要在 System 数据授权中办理，重新核对后再恢复提交。
- `unknown` 表示无法核实，例如旧站不支持有效写入查询、目标尚未建表、核对者无权查看或执行计划不受支持。先核实实际目标、接收人和来源范围。旧站不支持查询时，升级后在恢复任务前重新核对。
- `covered` 只说明当前授权来源覆盖所列动作。命令遇到缺项、待核实或无法完成时返回非零。即使全部覆盖或列表为空，仍须单独检查编排覆盖参数、持续任务、源读取、功能权限与数据保护。实际执行时由 System 和 Worker 重新裁决。

停机后的 `upgrade --check` 只核对部署条件，不访问业务接口，不代表授权已通过。

**从 `487b686d9` 或 `15f4d8e5d` 的内置 PostgreSQL 站点升级。** `15f4d8e5d` 增加了外置数据库和 StarRocks 探测的可选设置，`209b3091c4` 仅更新了 StarRocks CA 的注释。除原有的 `487b686d9` 到 `15f4d8e5d` 路径外，这两个版本均可升级到采用上述新注释的模板，前提是目标发行包已声明对应来源。预检按方向核对模板的完整摘要，其他未经核准的差异即使只涉及注释也会被拒绝。升级保留原站点配置，不切换平台数据库，不叠加旧版 Inference 建桶步骤。

**从 `76b9bc601` 的默认 MinIO 站点升级。** 仅当新版声明支持该来源且两侧部署模板符合已核对的版本时，升级会移除 System 与单体容器中的日志观察器凭据，保持独立 AI Workflow 禁用，并为已安装的 Inference 补充 Develop 地址。原站点的密码、管理员模式和组件选择保持不变。自定义存储绑定需单独适配。

停机前确认平台 MinIO 没有名为 `inference` 的桶。只读预检不启动存储。完成冷备后，升级程序启动本站点基础设施并在迁移前创建专用私有桶。若发现同名桶，升级中止，不接管已有桶。按下文恢复，核实原桶归属后再安排升级。

**Manager 独立 Redis 合入平台 Redis。** 对于使用标准临时缓存的旧站点，仍使用下方统一升级命令。预检核对新旧部署模板、停稳的独立容器与实际挂载、平台卷及独立凭据。请保留旧容器，使用 `stop` 停机。若模板未经适配、旧服务挂有持久卷或两套密码相同，预检会拒绝切换。不要通过删除旧配置或容器绕开检查。

升级沿用平台 Redis 数据卷，重建平台 Redis 容器，保留 `manager_search` 专用账号、原独立密码及 `manager:search:*` 键范围。单体和本站点的微服务都使用平台 Redis 地址。旧实例只存放五分钟内的混合搜索续查进度，停机即失效，用户需重新发起检索。个人搜索历史保存在 Manager 数据库中。升级失败后按下文恢复，旧站点启动时会重新创建独立临时缓存。恢复后同样需要重新检索。

以下示例假设现有目录名为 `site`，请将 `release` 设为新版解包目录名。使用原部署用户、原独占 Docker 引擎和可信的新版发行包，按上文校验外层摘要并在 `site` 同级解包，避免覆盖旧文件。安排维护窗口，停止接收任务、等在途任务完成并关闭 Notebook 会话。按各扩展自己的流程备份数据，只停止已安装的扩展。使用 Business 作为 CDC 源库时，先暂停同步并确认写入已停稳，再停止站点，最后停止 Business。这样 Connect 退出时仍能访问源库和 Redpanda。

```bash
cd site
./addp extension jupyter stop
./addp extension geopython stop
./addp stop
./addp extension business stop
cd "../$release"
./addp version --verify
./addp upgrade --site ../site --check
# 核对来源、目标、端口、组件和备份空间后执行
./addp upgrade --site ../site
cd ../site
./addp version --verify
./addp diagnose
```

`--check` 要求引擎无运行容器，只读检查站点归属、发行清单、组件和扩展、挂载、平台卷、端口与空间，不导入镜像。空间估算不含所有解压和归档开销，请留余量。执行时重新检查，再导入镜像，在同级私有目录 `site.backup-*` 保存 `state.tar`、平台卷冷备 `volumes.tar` 和 `SHA256SUMS`。目录内含凭据和业务数据，须按敏感数据保护。可在备份目录用 `sha256sum -c SHA256SUMS` 校验。独立扩展的数据卷另行备份。

选择 CDC 时，平台冷备包含 Redpanda 数据及 Kafka Connect 的 `/kafka/config`、`/kafka/data`、`/kafka/logs`。新装和增装使用本站具名卷，旧站沿用原匿名卷。升级前保留已停止的原 Connect 容器，禁止执行 `down`、清理匿名卷或自行重建容器。预检核对站点、镜像、挂载及独占关系，备份清单同时校验 `connect.json` 记录的容器和卷对应关系。预检提示调整堆时，升级程序在冷备后重建 Connect，显式复用三个原卷，重新核对挂载并登记新容器 ID。其他站点保留原容器。若容器身份不符、卷缺失、被其他容器使用或挂载变化，停止操作并保留现场。这项恢复仅用于本机本次升级失败，不能用来迁移到空引擎。

升级沿用原绝对路径和站点状态，新解包目录移到 `site`，旧版文件及自放在旧目录中的其他文件移到备份的 `release/`。沿用原数据库与 IAM，执行模块迁移和声明发布后以单体形态启动。无需重新初始化管理员。核对原账号、租户、业务记录和组件选择，按需用 `./addp extension <名称> start` 启动已安装的扩展。

**使用 Business MySQL 作为 CDC 源时**，升级完成后先保持同步任务暂停。执行 `./addp extension business start`，确认业务库就绪，再检查 Transfer 的捕获状态。Connect 容器健康时，内部任务仍可能因启动早于 MySQL、无法解析源库地址而失败。先用 `diagnose-cdc` 复核捕获和位点。若已确认是该时序问题且捕获仍未恢复，在维护窗口内保持 Business 运行，停稳其他任务后依次执行 `./addp stop`、`./addp start --check`、`./addp start`。这会短暂中断整个平台。确认原捕获代次运行正常、消费位点未变后再恢复同步，核对积压变更和后续新增数据。不要删除连接器、清空卷或重置位点。

#### 恢复未完成的单体升级

升级中止后先保留现场和日志。若失败发生在备份阶段，旧站点尚未换版，不要覆盖数据卷。若已换版且 `state/upgrade-pending` 存在，普通启动会被拦截。使用支持恢复的新版升级程序生成的本次备份，保持原部署用户、原路径、独占引擎、原网络和旧镜像不变。确认全部容器和任务停稳，独立扩展保持停止。不要用同版本微服务切换代替恢复，也不要用旧程序直接连接已迁移的数据库。

在新的终端中进入原站点绝对路径，使用升级时的本地 Docker 套接字。以下按实际站点路径和升级打印的备份目录替换。预检只读，核对失败标记、备份及旧版文件摘要、站点和卷归属、组件、镜像和暂存空间。恢复需要在站点所在文件系统额外容纳一份旧版发行目录和解包后的状态，Docker 数据盘也要有足够空间写回原卷。

```bash
site=/srv/addp/site
backup=/srv/addp/site.backup-xxxxxxxx
cd "$site"
./addp restore --backup "$backup" --check
# 确认允许丢弃升级尝试期间写入的平台数据，再执行
./addp restore --backup "$backup"
cd "$site"
./addp start
./addp diagnose
```

如果升级已调整堆，恢复时先核对本次登记的 Connect 容器及挂载，再按旧配置重建并挂回原卷。其余情况保留原 Connect 容器。恢复程序移除其他已停止的本站点平台容器，用升级前冷备**覆盖全部平台卷**并逐卷比对，恢复原程序、配置、IAM 状态及组件选择。独立扩展的数据卷保持原状，需要核对扩展与平台的数据一致性。恢复后站点保持停止。原备份仍在，失败版本及其配置位于同级私有目录 `site.failed-*/release`。该目录不含失败时的平台数据卷副本。切换目录后务必重新进入原站点绝对路径，原终端可能仍在移动后的目录中。

恢复中途报错时保持停机，保留本次备份和失败标记，查明原因后重新预检。恢复成功后用原密码登录，检查租户、已有业务数据和组件，再按需逐项启动扩展。排除原升级故障后，把新版重新解包到同级空目录，重新执行升级预检及升级。恢复入口不接受其他站点的备份、历史备份或已成功升级的站点。

#### 按需安装独立运行时和 Business

核心站点之外，`geopython`、`jupyter` 和 `business` 各使用自己的 Compose 项目、容器和卷，只接入已安装站点的内网，无新增宿主端口。它们不计入站点常驻容器，站点 `stop`、`monolith`、`microservices` 不接管其启停。停平台前先结束正在使用平台服务的任务。平台停止时依赖 System、Develop 或平台存储的功能可能不可用。

完整发行包已包含三个扩展。单独制包时准备与站点同架构的镜像。沿用正式 Runtime 的 REGISTRY 和 IMAGE_TAG 及 Business Compose 的镜像引用，由制包人员在仓库根目录按需执行以下命令，使用独占 Docker 引擎的本地 Unix socket。使用完整包时跳过制包。

```bash
python3 monolith/deployment.py package --extension geopython
python3 monolith/deployment.py package --extension jupyter
python3 monolith/deployment.py package --extension business
```

将所需的 `dist/extensions/<名称>` 整目录复制到已解包站点的 `extensions/<名称>`。首次安装可用上面的向导统一选择。保持站点路径不变，在站点目录操作。下列安装命令相互独立，安装会启动所选项目，后续用同一名称管理。选中 MySQL 时会先等待它就绪，再启动其他已选业务存储。建议在业务空闲时段完成初始化。

```bash
python3 monolith/deployment.py extension geopython install
python3 monolith/deployment.py extension jupyter install
python3 monolith/deployment.py extension business install
python3 monolith/deployment.py extension jupyter status
python3 monolith/deployment.py extension jupyter stop
python3 monolith/deployment.py extension jupyter start
```

- GeoPython Workflow 通过 `geopython-workflow-engine:8099` 自注册到 System，服务健康与平台登记需要分别核对。
- Jupyter 使用 `jupyter-engine:8097`。在 System 按 Jupyter 引擎登记，授权后从 Develop 打开交互 Notebook。要求站点专用 Docker Engine 28 及以上，仅无网络的 launcher 挂载该引擎的管理套接字。先关闭交互会话再停止。安装不会开放共享 Lab 或改变一次性脚本派发规则。
- Business 基础环境包含 `business-postgres:5432`（PostGIS）、`business-mysql:3306` 和 `business-minio:9000`。用户名和独立随机初始化密码保存在仅部署用户可读的 `state/extensions/business/credentials.env`。由部署方按需准备最小权限业务账号，在 System 按实际租户登记连接并测试。MinIO 指定桶时需要检查桶是否存在。只读接入示例为对目标桶赋予 `s3:GetBucketLocation`、`s3:ListBucket`，对该桶的对象赋予 `s3:GetObject`。安装器不代建平台授权，不导入示例数据。单独备份业务卷和凭据，停止保留数据。
- 运行状态用各项目的 `status` 查询，核心 `diagnose` 只诊断平台。保留安装目录和站点网络，安装中断先检查原项目状态和数据卷，不删除状态后重新生成凭据。

首次接入可用以下步骤核对业务闭环。

1. 在 System 登记已选业务存储，使用业务账号测试连接。源表账号需要读取权限，写回新表时还需在指定目标 Schema 具有创建权限。
2. 在 Meta 集中采集时，同时核对操作人的扫描权限和目标引擎管理范围。只有扫描权限时，先由有权人员按引擎办理限时管理委派。管理委派不授予数据读取权。
3. 完成扫描后，按实际需要授权到具体数据项。用普通数据工程师账号在 Manager 预览，再从 Develop 查询相同记录。
4. 例如用投影坐标系下的矩形地块验证面积，在 Notebook 中用长宽计算预期值，使用 GeoPython 的 `load → get_area → save` 将计算结果写入新表。扫描并授权结果表后，按主键对照 Manager 预览、SQL 查询和目标库中的面积、几何及坐标系。

<!-- /standalone-manual -->

相关规范见[指标中心与来源](../../scripts/infra/docs/指标中心与来源.md)、[集合检索鉴权与续查](../spec/authorization/集合检索鉴权与续查.md)、[集中采集权限与范围](../spec/authorization/数据项与组成授权.md#meta-集中采集权限与范围已确认)。

#### 常规微服务部署

本地与生产 Compose 各按项目启停。GeoServer 和 MapServer 另核登记、配置与访问。

[微服务部署与地图服务](微服务部署与地图服务.md) · <a id="geoserver-私有-postgis-图层的-rest-规则"></a>[GeoServer 私有 PostGIS 图层的 REST 规则](微服务部署与地图服务.md#geoserver-私有-postgis-图层的-rest-规则) · <a id="受管-mapserver"></a>[受管 MapServer](微服务部署与地图服务.md#受管-mapserver)

### 第五步: 生产模式

构建机从固定源码打包，目标机接收发布包、镜像和独立站点配置：

```bash
bash scripts/prod/deploy.sh v1.0.0 --skip-deploy
bash scripts/build/package.sh --mode images
```

[Prod README](../../scripts/prod/README.md#启动流程)负责安装、五种平台库、Infra Compose、IAM 初始化、主机采集和健康检查。公开 origin、Nginx 监听与 HTTPS 反代见[配置规范](../spec/configuration/环境变量参考.md#根目录-env)和[端口规范](../spec/addp端口分配.md)。分别验容器、回环 HTTP、公开 HTTPS 和真实公开入口业务。

### 构建和部署

脚本目录和参数从[脚本总入口](../../scripts/README.md#目录入口)进入，发布包、镜像推送、Swarm 缺口和恢复边界分别见[构建打包与推送](../../scripts/docs/构建打包与推送.md#完整构建流程)和[生产指南](../../scripts/prod/README.md#swarm)。

### Backend 与 Worker 启动顺序

Backend/Worker 迁移职责、停止领取、Swagger 预检、schema 版本和并行启动见[生命周期规范](../spec/addp开发服务生命周期与构建身份规范.md#模块迁移与-worker-启动顺序)。迁移前先停止受影响 Worker 和在途任务，禁止旧 Worker 与新 schema 混跑。

## 模块实例运行日志部署

[Infra 运行日志专题](../../scripts/infra/docs/运行日志.md#模块实例运行日志)负责初始化、启停、状态、备份和验证。System 管理员按实例查正文，权限迁移后旧会话失效须重新登录。容器与原生开发都写受控节点目录，不经 Docker Socket 或任意远端路径读取。集中日志默认保留 7 天，节点源最多 48 小时且受磁盘配额限制，不保证零丢失或自动备份。
