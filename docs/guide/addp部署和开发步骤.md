# ADDP 部署和开发步骤

本文介绍基础设施、开发、构建和部署的标准入口。新增模块的目录、配置、生命周期和前端接入统一见[新模块指南的阅读导航](../spec/addp新模块开发指南.md#阅读导航)，交付前按其[检查清单](../spec/addp新模块开发指南.md#检查清单)核对。

源码开发、本地产品容器与生产脚本的选择及停止范围见[开发与容器部署专题](../../scripts/docs/开发与容器部署.md)。

## 快速开始

### 前提条件

**需要 Docker 环境**: ADDP 平台需要安装 Docker 和 Docker Compose v2。

- 安装 Docker Desktop: https://www.docker.com/products/docker-desktop
- 验证安装: `docker --version` 和 `docker compose version`

### Node 工具链准备与诊断

新机器在启动 Infra 或应用服务前，先准备源码开发工具：Git、Make、Python 3、沿[common/go.mod](../../common/go.mod) `go` 指令的 Go 工具链，以及上文的 Docker / Docker Compose。具体 Python、GDAL、JDK 等 Runtime 依赖按所选模块指南准备，Node 检查不会验证这些依赖。

Node 的稳定主版本只读取根 [`.node-version`](../../.node-version)。先在仓库根执行 `cat .node-version`，再从 [Node.js 官方下载页](https://nodejs.org/en/download)或操作系统包管理器安装该主版本的稳定发行版及随附 npm；不要直接采用下载页默认的其他主版本。安装方式由机器管理者选择，项目不要求安装或初始化特定版本管理器。

安装后，在**将要运行 ADDP 命令的同一环境**执行：

```bash
make dev-doctor
```

该入口调用 `scripts/dev/doctor.sh`，复用唯一的 Node 校验，并报告版本要求、当前实际解析的 Node/npm 路径及版本。版本不符、解释器或 npm 缺失、版本命令失败都会返回非零；不会读取 `.env`、安装依赖、修改锁文件或 Shell 配置，也不会连接、启动或停止服务。Node 校验失败时不运行 npm。预检通过仅表示 Node/npm 可用，不能视为完整开发环境验收。

多版本机器须明确选择当前命令使用的安装。仅安装正确版本，并不保证 PATH 会优先找到它；安装目录名称也不能证明实际版本。如果不改全局 Shell 配置，可对单条命令指定已验证的 Node `bin` 目录。将下面占位目录替换为本机实际目录：

```bash
env PATH="/实际的Node安装目录/bin:$PATH" make dev-doctor
env PATH="/实际的Node安装目录/bin:$PATH" bash scripts/dev/start.sh -system
```

前缀只作用于该命令及其子进程。后续测试、构建和重启也须在同一正确的运行环境中执行；预检不会替下一条命令保存或切换版本。只保留一个版本的机器，可让默认 `node` 和 `npm` 直接解析到声明版本，无需配置版本管理器。

环境准备完成后再配置根 `.env` 并启动 Infra；首次建议用 `-system` 验证最小开发入口，再按模块指南补齐其他 Runtime。应用启动/重启仍在启停副作用前执行同一 Node 校验，失败不会静默安装或切换 Node。容器部署只运行预构建镜像时不要求宿主 Node；从源码构建镜像的入口仍需通过 Node 校验。

### 第一步: 启动基础设施 (必须首先执行)

**重要**: 必须先启动基础设施服务 (PostgreSQL、Redis、FalkorDB、MinIO、Meilisearch 等)。FalkorDB 是 Ontology 的私有 Infra，已有环境须在根 `.env` 配置独立的 `INFRA_FALKORDB_PASSWORD`。

如需通过平台配置管理查看或修改 Infra PostgreSQL 和 Redis 的运行参数，请按[基础设施运行配置接入](../spec/configuration/部署环境与密钥.md#基础设施运行配置接入)准备专用凭据、完成 PostgreSQL 授权，并在首次接入时应用 Infra 和 System 的启动配置。

**旧搜索卷升级例外**：源码现固定 Meilisearch `1.54.3`；已有 `1.7.6` 数据卷不能通过下面的普通启动命令直接升级。应先完成 dump、独立新卷导入与回滚验证；Infra 备份默认不包含 Meilisearch，仅显式提供已成功导出的 dump 与任务 UID 时校验收录，不自动导出。标准入口与隔离演练见 [Infra 备份说明](../../scripts/infra/docs/备份恢复与搜索迁移.md#本地-infra-备份与隔离恢复演练)。操作边界见[旧 Meilisearch 卷迁移与回滚](../../scripts/infra/docs/备份恢复与搜索迁移.md#旧-meilisearch-卷迁移与回滚)，未经确认不得启停旧实例或切换卷。新建无历史数据的环境不受此例外影响。

```bash
# 从项目根目录
bash scripts/infra/up.sh
```

核心容器、端口选择、Schema 与桶初始化、Redpanda 一次性初始化及探针范围见 [Infra up.sh](../../scripts/infra/docs/生命周期脚本.md#upsh)。Meta 的表和约束在部署准备阶段建立，各 Owner 自行初始化业务索引。Redis 初始化脚本是独立检查入口，标准启动检查 Redis 健康。应用权限、业务结果和可选观测分别按各自入口验收。

检查基础设施状态：

```bash
bash scripts/infra/status.sh
```

### 第二步: 开发模式 (推荐用于开发)

源码开发和生产使用相同的数据库准备顺序。每套部署选择一个平台数据库。部署阶段用平台部署账号依次执行 System 的 `prepare-database system` 和 `prepare-database common`，System 就绪后，根发布入口按实际选中的服务准备数据库。Go 模块执行 `prepare-database`，例如 Orchestrator 在源码部署中执行 `.dev-bins/addp-orchestrator prepare-database`。Python 模块在对应环境执行 `python -m prepare_database`。生产 Compose 和开发脚本共用[模块安装命令登记](../../scripts/infra/platform-database.sh)。部署凭据只交付给安装进程。MySQL 安装命令若返回 3，由 DBA 审阅并执行输出的 SQL，再次执行安装核验。

普通启动和重启从根 `.env` 或进程环境读取 `ADDP_DATABASE_RUNTIME_USER`、`ADDP_DATABASE_RUNTIME_PASSWORD`。使用预先创建的平台运行账号。已有开发 PG 升级前，先盘点本次部署所含模块 schema 的所有者、运行角色和已安装的版本。System 记录在 `system.schema_migrations`，Common 和已接入统一安装的其他模块分别记录在各自的 `startup_schema_revision`。首次安装时，部署账号向运行账号交付所需的表、序列及后续对象权限。日常执行 `bash scripts/dev/start.sh` 或 `bash scripts/dev/restart.sh -system` 即可。入口核对本工作区的容器归属、实际端口和库名，在启动各服务之前调用模块准备命令。已启动的服务沿用原进程。System 遇到历史摘要缺失时报告迁移版本并停止；核验历史后，由部署人员用 `prepare-database system` 恢复缺失记录。部署账号与运行账号的权限以[部署环境与密钥规范](../spec/configuration/部署环境与密钥.md)为准。

**按正确顺序启动所有服务**,使用自动化开发脚本:

```bash
# 从项目根目录
bash scripts/dev/start.sh
```

开发启停由工作区级生命周期锁保护。锁冲突、`keepalive.sh` 持锁与退出清理范围、停止归属统一见[停止与进程归属](../../scripts/docs/启动脚本使用指南.md#停止与进程归属)，完整契约见[生命周期规范](../spec/addp开发服务生命周期与构建身份规范.md#一生命周期互斥)。

开发生命周期安装 Node 依赖时以 `package-lock.json` 为不可变构建输入，并统一执行 `npm ci`；缺少锁文件时直接失败，锁文件生成只属于显式的依赖维护流程。因此本地启动和 Hosted Online 门禁不会在安装依赖时改写已跟踪的锁文件或污染构建身份。

需要启动的前端先完成依赖安装，再创建开发服务进程；安装失败直接结束启动。前端 HTTP 就绪检查的 60 秒等待从依赖准备完成后开始，避免冷启动的 `npm ci` 消耗服务就绪时间。已运行的前端沿用现有进程，不重新安装依赖。

启动脚本按 Compose 项目、服务名和容器健康状态检查 Infra；其他服务即使占用 ADDP 的首选端口，也不能被当作 ADDP Infra。实际宿主机映射由 Compose 查询并注入开发进程。Backend 仍须通过 `/health/ready`：Ontology 验证 PostgreSQL 和 FalkorDB 图能力，另行报告 System 注册状态。

开发启动还会检查 Gateway、模块 Backend/Frontend 和工作流 Runtime 的首选端口。发生冲突时，启动输出会显示替代端口，实际地址以输出和 `.dev-state/ports.env` 为准；Console 的代理、iframe、API 文档和各前端 Gateway 代理同步使用该结果。

全量、单模块和多模块的启动、重启、停止命令统一见[启停操作速查](../../scripts/docs/启动脚本使用指南.md#选择操作)；复用运行中依赖、Swagger 预检与停止失败后的处理见[启动与重启边界](../../scripts/docs/启动脚本使用指南.md#启动与重启边界)。

核心 Infra 健康时，应用启动和重启直接复用现有容器，不构建 Infra 镜像、不执行 Compose 更新。日志或指标关闭不会触发 Infra 启动；所选观测能力异常会单独提示并返回非零，业务启动继续，需要修复设施时显式运行 `bash scripts/infra/up.sh`。

<a id="startup-source-recovery"></a>

开发启动的采集恢复与监控摘要遵循[运行观测规范的统一部署分组](../spec/addp平台运行观测规范.md#采集来源统一部署分组2026-11-04)。

- **本地全量启动或重启**。使用无参数或 `-all` 的 `start.sh`／`restart.sh` 时，启动脚本在刷新部署事实前显式选择 host、infra、business 三个作用域，按[统一采集入口](../../scripts/infra/metrics-sources.py)的来源登记逐项核验，只恢复已启用且通过原安装校验的来源。健康来源保持原状。首次安装、迁移、账号或配置变更由部署者显式应用。[指标中心与来源](../../scripts/infra/docs/指标中心与来源.md)
- **局部模块启动或重启**。单模块、多模块选择和 Hosted 精确进程入口均跳过这项跨来源恢复与末尾监控摘要。
- **显式主机恢复**。只需恢复既有主机来源时，由部署者在仓库根目录运行 `./scripts/infra/host-metrics.sh recover`。安装证明必须有效，且只能启动完全匹配证明的既有停止容器。证明失效或组件缺失时须显式重新应用。仅选择 Infra／Business 的引擎恢复不处理主机。

恢复阶段正常只输出一行计数，失败时仅展开失败项及原因。全量启动末尾的只读摘要报告指标中心、控制入口，并逐来源合并本次恢复结果、当前运行状态与镜像可用性；恢复回执只保存在当次进程内存中，并单列本次启动中未通过的观测步骤。恢复或检查异常保留非零退出结果，业务仍继续启动。原采集镜像不可用或 Redis／MinIO 缺少当前私有卷工具声明时，即使容器正在运行也计为异常。状态检查不替代账号、配置与完整恢复核验；本次未通过的观测步骤仍按原输出处理。[启动观测失败排查](../../scripts/infra/docs/指标中心与来源.md#startup-observation-stage-failures)

历史本机全量启动复验核对了当轮末尾摘要的七类来源状态与失败提示。实际采样、主机关联和有效指标须在 Monitor 核对，隔离门禁与本机实操按各轮记录判定。[本机启动摘要复验](../spec/testing/evidence/Monitor采集来源与引擎指标历史证据.md#主机恢复的空dns表示差异误拒绝2026-11-05) · [采集恢复历史证据](../spec/testing/evidence/Monitor采集来源与引擎指标历史证据.md#source-lifecycle-history)

模块依赖清单和 Asset 等例外统一见[模块选择启动指南](../../scripts/docs/模块选择启动指南.md#如何合并依赖)。普通模块选择保留 System Backend、Gateway 和 Console；Meta 和其他业务依赖按选择结果合并，不统一拉起全部模块前端。Engine Runtime 需[显式选择](../../scripts/docs/模块选择启动指南.md#显式选择-runtime-联调)，无参数全量启动和 Manager 自有 Raster Mosaic 的规则也见该节。

SuperMap Workflow Engine 开发与产品部署均使用与 SDK 平台匹配的 Docker 环境；SDK 母版、两层镜像、构建指纹和运行参数统一见[SuperMap README](../../engines/supermap-workflow/README.md#本地依赖与两层镜像)。首次安装或更新许可时须准备或重建基础镜像，许可限制见[许可边界](../../engines/supermap-workflow/README.md#许可边界)；日常启动和重启使用：

```bash
bash scripts/dev/start.sh -supermap-workflow
bash scripts/dev/restart.sh -supermap-workflow
```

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

`make build` 与 `make build-images` 是平台唯一标准构建入口，分别薄调用 `scripts/build/compile.sh` 与 `scripts/build/build-images.sh`。`make build BUILD_ARGS="--arch amd64 --services system-backend,gateway"` 可精确构建指定服务；Go 产物按实际依赖指纹判断缓存并写入构建身份，供 Online 预检核对。

单体后端使用显式目标 `make build BUILD_ARGS="--services monolith"`，在相同架构的 Linux 环境中执行 `make package-monolith` 生成后端离线包。需要首次安装或同版本回切时，执行 `make package-monolith-release` 生成含核心站点、Python/Jupyter/Business 扩展和统一管理入口的正式发行包。`make package-monolith-site` 仍保留为核心站点包入口，适合需要自行组合扩展的高级部署。默认微服务发布清单不包含单体。

在独占的空 Docker 环境中安装时，核对站点包校验值后，在空目录用 `tar -xpf <站点包路径>` 保留归档权限。严格的 `umask 077` 会让普通解压后的 PostgreSQL 挂载配置仅解压用户可读，导致数据库初始化失败。验收时用获授权的账号预览已扫描的数据库表，核对 `preview_type=table` 和实际行内容。插件未加载时也可能返回 HTTP 200。

跨 Registry 推送与打包的先后顺序见[构建流程](../../scripts/docs/构建打包与推送.md#完整构建流程)，打包参数与产物见[部署包专题](../../scripts/build/README.md#packagesh)；上传故障从[镜像推送排查](addp常见故障排查.md#按现象查找)进入，不把包生成成功当作镜像已送达。

代码交付前默认使用统一影响分析入口，不要等推送后的 CI 通知才补测试或构建适配：

```bash
# 当前工作区：包含已跟踪和未跟踪改动
make test-changed

# 一段已提交变更
make test-changed BASE_REF=<ref>

# 明确验证单个 owner 的 T0-T3 门禁
make test-module MODULE=<模块>
```

共享 Go、前端和 Python 代码会根据仓库内真实依赖扩散到消费者。`make test-platform` 校验构建与测试登记完整性；新增模块的脚本、构建、测试及 CI 接入按[新模块指南](../spec/addp新模块开发指南.md#后端接入步骤)在同一次变更中完成。Platform CI 在面向 `main` 的 PR、主线推送和每日定时任务中使用独立 Runner 复验；本地 `start.sh`、`restart.sh`、`git commit` 均不会触发 CI。

GeoPython、Spark、Model3D、PointCloud 和 Document Workflow 在开发模式下使用原生进程，便于调试和快速迭代；产品部署保留正式容器镜像。各引擎的平台支持和依赖要求见下文及模块 README。

GeoPython Workflow 开发需要原生 Python 3.12、GDAL、MDBTools 和 unixODBC。依赖准备与产品镜像入口见 [GeoPython 运行说明](../../engines/geopython-workflow/docs/geopython-workflow容器管理指南.md)。需要重启时，由用户执行 `./scripts/dev/restart.sh -geopython-workflow`；开发入口仅管理原生进程，拒绝接管外部监听者。

Raster Mosaic Runtime 归 Manager 管理，随普通 Manager 启停入口运行；开发使用原生进程，不以 Docker 镜像兜底。环境隔离、GDAL 准备和依赖同步规则统一见[生命周期规范](../spec/addp开发服务生命周期与构建身份规范.md#三运行时依赖构建输入)。需要更新依赖时，由用户执行 `./scripts/dev/restart.sh -manager`，先停止所属 Runtime 再准备；运行中或端口被占用时不得改写环境。

Spark Workflow 的依赖准备、原生启动与产品镜像入口统一见 [Spark README](../../engines/spark-workflow/README.md#配置与启动)。macOS 需在 `/etc/hosts` 配置 `127.0.0.1 host.docker.internal`，Docker Worker 保留内置解析，确保 Driver 与 Worker 都能访问相同的数据端点和 Driver 动态端口。该方式无需启用 Docker Desktop host networking。修改源码后，由用户执行 `./scripts/dev/restart.sh -spark-workflow`；完整重启时序与失败处理见[生命周期规范](../spec/addp开发服务生命周期与构建身份规范.md#一生命周期互斥)。

Model3D Workflow 的原生开发、产品镜像构建与挂载配置统一见 [Model3D README](../../engines/model3d-workflow/README.md)。容器部署时，NFS/localfs 数据根必须挂载到 Runtime，且 Manager 传给 operator 的本地路径在容器内仍可访问。

Manager 的 GLB 快显 artifact 统一使用 ADDP infra MinIO 配置，不另设 `model3d_workflow` 专用 endpoint。Compose 部署时，Manager 与 Runtime 同在 Compose 网络内，统一访问 `minio:9000`；macOS 原生开发时，两者统一访问实际 Infra MinIO 宿主机端口。

PointCloud Workflow 的依赖准备、原生启动与产品镜像入口统一见 [PointCloud README](../../engines/pointcloud-workflow/README.md)。开发服务使用独立 Conda 前缀，PDAL、GDAL、PROJ、E57 原生库与资源目录属于该环境，不继承 Homebrew 或 Conda base 的资源、插件路径；运行中只校验环境，不修改依赖。

原生开发直接读取宿主机 NFS 路径；COPC 先写入 `POINTCLOUD_WORK_HOST_PATH` 指定的受控工作目录（默认 `data/pointcloud-work`），再按 access plan 发布到目标存储，目录须有足够磁盘空间。需要更新依赖时，由用户执行 `./scripts/dev/restart.sh -pointcloud-workflow`，先停止所选 Runtime 再准备；准备失败不启动。

Document Workflow 的依赖准备、原生启动与产品容器说明统一见 [Document Workflow README](../../engines/document-workflow/README.md#启动)。开发态只处理可信文件，以非 root 开发用户运行；独立 venv、LibreOffice profile 和临时目录不提供文件系统沙箱。产品 Compose 保留正式容器镜像及非 root、只读根文件系统和能力限制。需重启时，由用户执行 `./scripts/dev/restart.sh -document-workflow`；检测到同名 `document-workflow-engine` 容器或外部监听者时，开发入口拒绝启动。

点云 COPC artifact 统一使用 ADDP infra MinIO 配置。原生开发直接访问 access plan 中的宿主机实际端点；产品 Compose 使用其 Docker 网络端点。

Develop 向 NFS 输出 UDBX 时，仍在执行期向 Runtime 传入所选 NFS 引擎连接事实和相对输出路径，不预设 SuperMap 专用挂载目录；NFS 依赖及 Linux mount、`SYS_ADMIN` 等容器挂载权限统一按[SuperMap README](../../engines/supermap-workflow/README.md#本地依赖与两层镜像)配置。

### 第四步: 本地 Docker Compose 模式

#### 独占 Linux 单体站点

制包机和安装机使用同架构的 Linux（AMD64 或 ARM64）和各自独占的本机 Docker 引擎。制包机使用支持 `docker image inspect --platform` 和 `docker image save --platform` 的 Docker，已在 29.5.2 使用。指定 `DOCKER_HOST` 并取消 `DOCKER_CONTEXT`。从干净的 Git 工作树制包，在构建镜像前统一设置 `REGISTRY` 和固定的 `IMAGE_TAG`。单体制包默认使用 Git 短提交号，正式发行拒绝 `latest`。例如用以下设置准备同一提交的微服务、前端、Worker、基础设施、下表中的可选组件和三个独立扩展的本地镜像。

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
- `cdc` 增加单节点 Redpanda 和 Kafka Connect。初次启用时执行一次 Redpanda 初始化。只提供站点内的消息和连接器基础设施，不自动接入外部源库或创建同步任务。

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

本入口用于同架构的离线发行包。默认要求部署模板与基础设施一致，支持下述两种已核对的模板变化。制包方先核对迁移路径和兼容性，再用 `UPGRADE_FROM="v1.2.2" make package-monolith-release` 声明支持的来源。可用空格分隔多个 Git 引用。制包时逐一核实是当前提交的严格祖先，将完整提交号写入 `RELEASE.json` 的 `upgrade_from`。留空时只允许新装。提交关系不能证明数据库可降级。其他服务拓扑、基础设施镜像或已有扩展配置变更仍需单独适配。

**从 `76b9bc601` 的默认 MinIO 站点升级。** 仅当新版声明支持该来源且两侧部署模板符合已核对的版本时，升级会移除 System 与单体容器中的日志观察器凭据，保持独立 AI Workflow 禁用，并为已安装的 Inference 补充 Develop 地址。原站点的密码、管理员模式和组件选择保持不变。自定义存储绑定需单独适配。

停机前确认平台 MinIO 没有名为 `inference` 的桶。只读预检不启动存储。完成冷备后，升级程序启动本站点基础设施并在迁移前创建专用私有桶。若发现同名桶，升级中止，不接管已有桶。按下文恢复，核实原桶归属后再安排升级。

**Manager 独立 Redis 合入平台 Redis。** 对于使用标准临时缓存的旧站点，仍使用下方统一升级命令。预检核对新旧部署模板、停稳的独立容器与实际挂载、平台卷及独立凭据。请保留旧容器，使用 `stop` 停机。若模板未经适配、旧服务挂有持久卷或两套密码相同，预检会拒绝切换。不要通过删除旧配置或容器绕开检查。

升级沿用平台 Redis 数据卷，重建平台 Redis 容器，保留 `manager_search` 专用账号、原独立密码及 `manager:search:*` 键范围。单体和本站点的微服务都使用平台 Redis 地址。旧实例只存放五分钟内的混合搜索续查进度，停机即失效，用户需重新发起检索。个人搜索历史保存在 Manager 数据库中。升级失败后按下文恢复，旧站点启动时会重新创建独立临时缓存。恢复后同样需要重新检索。

以下示例假设现有目录名为 `site`，请将 `release` 设为新版解包目录名。使用原部署用户、原独占 Docker 引擎和可信的新版发行包，按上文校验外层摘要并在 `site` 同级解包，避免覆盖旧文件。安排维护窗口，停止接收任务、等在途任务完成并关闭 Notebook 会话。按各扩展自己的流程备份数据，只停止已安装的扩展。

```bash
cd site
./addp extension jupyter stop
./addp extension geopython stop
./addp extension business stop
./addp stop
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

升级沿用原绝对路径和站点状态，新解包目录移到 `site`，旧版文件及自放在旧目录中的其他文件移到备份的 `release/`。沿用原数据库与 IAM，执行模块迁移和声明发布后以单体形态启动。无需重新初始化管理员。核对原账号、租户、业务记录和组件选择，按需用 `./addp extension <名称> start` 启动已安装的扩展。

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

恢复会移除已停止的本站点平台容器，用升级前冷备**覆盖全部平台卷**并逐卷比对，恢复原程序、配置、IAM 状态及组件选择。独立扩展的数据卷保持原状，需要核对扩展与平台的数据一致性。恢复后站点保持停止。原备份仍在，失败版本及其配置位于同级私有目录 `site.failed-*/release`。该目录不含失败时的平台数据卷副本。切换目录后务必重新进入原站点绝对路径，原终端可能仍在移动后的目录中。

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

本地和生产容器部署使用 `addp-infra`、`addp-platform`、`addp-runtimes` 三个 ADDP Compose project；业务数据引擎保留独立 `business` project。平台模块共用 `addp-platform` 生命周期，计算和 Notebook Runtime 由 `docker-compose.runtimes.yml` 独立启动，并与平台和 Infra 通过外部 `addp-network` 互访。SuperMap iServer 和 GeoServer 属于 `addp-runtimes` 的可选服务，分别显式启动和登记。本机通过各自回环端点接入 Service，平台启动不依赖这些容器。Docker Desktop 中看到的 project 分组不等于 System 模块或引擎注册表。

启停前核对容器的 Compose project 与工作区归属；固定 `container_name` 不能由多个 project 同时占用。平台与 Runtime 的标准停止入口保留数据卷，不删除 `addp-infra` 或 `business` 的数据卷；Infra 卷删除边界见[部署与项目隔离](../../scripts/infra/docs/部署与项目隔离.md#数据持久化)。

源码开发、本地 Compose 和生产 Compose 三个启动入口均先等待 System 就绪，再使用所选模块制品发布声明。企业单模块升级可以独立使用同一发布接口。凭据准备与版本冲突处理见[模块声明发布契约](../spec/api/健康与平台控制面.md#第二阶段模块声明发布契约)。

源码开发模式中的容器化 Runtime 仍由 `scripts/dev/` 启停，其项目标签用于 Docker Desktop 分组，不以生产 Compose 命令接管。

```bash
# 通过 Docker Compose 启动完整平台
bash scripts/local/start.sh

# 检查状态
bash scripts/local/status.sh

# 停止平台服务与内置 Runtime（保留 Infra 和数据卷）
bash scripts/local/stop.sh
```

#### GeoServer 私有 PostGIS 图层的 REST 规则

同一 GeoServer 可以承载多张 ADDP 地图。部署时先在 System 登记 GeoServer 和所绑定的 PostgreSQL 引擎。数据源管理员使用自己的 PostgreSQL 连接配置，在源数据库执行一次接入命令。命令生成该存储专用的随机账号、密码和授权配置文件。

```sh
PGSERVICE=business-owner python3 service/backend/internal/postgis/setup_delegation.py \
  --engine-id "$GEOSERVER_ENGINE_ID" --source-engine-id "$SOURCE_ENGINE_ID" \
  --reader "$STORE_READER" --schema "$SOURCE_SCHEMA" --output "$PRIVATE_CONFIG_FILE"
```

ADDP 引擎管理员在该 GeoServer 的编辑窗口导入授权配置并保存。文件由安装程序以仅当前操作系统用户可读写的权限生成，保存后应通过部署方的凭据管理方式处理。发布页只显示自动只读授权状态。已有读权的发布可直接复用。完整的引擎登记与发布条件见 [Service 架构说明](../../service/docs/service核心概念和架构设计.md)。

安装账号需要能创建受限数据库登录角色，以及为该 schema 中的业务表授予读取权。函数绑定 schema 和存储只读账号，调用方不能改变授权目标。不同存储的委托使用不同 LOGIN。工作区预设私有读取规则，覆盖以后创建的图层。工作区内为 ADDP 保留 `addp-wms-` 名称前缀。专用账号仅可更新该存储此前缀下的要素类型。

在 GeoServer 数据目录的 `security/rest.properties` 中，把精确路径规则放在会匹配这些路径的通配规则之前。下面以一个存储为例，按部署替换工作区、存储和专用角色。[GeoServer REST 安全配置](https://docs.geoserver.org/stable/en/user/security/rest/)

```properties
/rest/workspaces/example_workspace/datastores/example_store.json;GET=ADDP_WMS_READER,ROLE_ADMINISTRATOR
/rest/workspaces/example_workspace/datastores/example_store/featuretypes/*.json;GET=ADDP_WMS_READER,ROLE_ADMINISTRATOR
/rest/workspaces/example_workspace/datastores/example_store/featuretypes;POST=ADDP_WMS_READER,ROLE_ADMINISTRATOR
/rest/workspaces/example_workspace/datastores/example_store/featuretypes/addp-wms-*.json;PUT=ADDP_WMS_READER,ROLE_ADMINISTRATOR
/**;GET,HEAD,OPTIONS=ROLE_ADMINISTRATOR
/**;POST,DELETE,PUT=ROLE_ADMINISTRATOR
```

#### 受管 MapServer

部署管理员一次接入后，发布人从 ADDP 地图服务页选表并发布。Service 自动落实目标表读权、生成 Mapfile 并验证出图。发布、停用、恢复和自测均在 ADDP 完成。

1. 准备专用目录 `ADDP_MAPSERVER_MAPS_DIR`。给 Service 写入权限，给 MapServer 容器内 `www-data` 读取和遍历权限。目录仅用于 ADDP 生成的地图配置，并随部署保留。
2. 配置专用 PostgreSQL 渲染账号，先仅给目标数据库连接权，不预先授予业务表权限。通过 `ADDP_MAPSERVER_PGPASS_FILE` 注入 libpq 密码文件，使用精确主机、端口、数据库和渲染账号。通过 `ADDP_MAPSERVER_TOKEN_FILE` 注入独立随机令牌，例如使用 `openssl rand -hex 32` 后由部署密钥管理保存。两个输入文件均由部署管理员管理，容器以只读方式挂载。
3. 在生产 Compose 发布环境导出 `ADDP_MAPSERVER_ENABLED=true`、上述三个路径和相应镜像配置，沿用标准发布准备及 `scripts/prod/start.sh`。生产使用 Runtime 内网地址 `http://mapserver:8080`。本机源码开发先以标准 `make build-images IMAGE_BUILD_ARGS='--services mapserver'` 准备镜像，再执行下方命令。原生 Service 从环境读取同一个 `ADDP_MAPSERVER_MAPS_DIR`。数据库在同机宿主回环监听时，原生开发配置 `ADDP_MAPSERVER_LOOPBACK_HOST=host.docker.internal`，libpq 密码文件使用容器实际访问的主机名。
4. 在 System 的引擎管理中添加 `MapServer` 服务引擎，填写私有端点、令牌、已登记的 PostgreSQL 数据引擎 ID 和渲染账号。本机端点默认 `http://127.0.0.1:18093`。用本页 GeoServer 同一条 PostGIS 委托安装命令，将 `--engine-id` 换成此 MapServer 的引擎 ID，`--reader` 使用专用渲染账号。管理员在引擎编辑页导入并保存生成的授权文件。此时发布页可显示自动只读授权就绪。

```bash
docker compose -f docker-compose.runtimes.yml -f scripts/dev/docker-compose.mapserver.yml \
  up -d --no-deps --wait mapserver
```

首期发布普通 PostGIS 点、线或面空间表，依赖已扫描的几何字段、EPSG、范围及单列整数主键。发布后的调用入口仍为 ADDP 的 `/wms/{serviceName}`。内部 Runtime 端口仅用于平台后台，Mapfile 和密码文件独立维护。[MapServer PostGIS 说明](https://mapserver.github.io/input/vector/postgis.html)

本地 GeoServer 2.28.2 用 REST ACL API 新增规则后，实测通配规则被排到了精确规则前面，原来可读的图层元数据也返回了 `403`。保存后检查持久卷中的实际顺序，并复验原图层和新增图层。需要从磁盘重新加载时，可使用 GeoServer 的 [配置重载接口](https://docs.geoserver.org/stable/en/user/rest/api/reload/)。

1. 用专用账号读取存储和两个要素类型的精确 REST 地址，确认均返回 `200`。验证要素类型列表仍按管理员规则限制访问。
2. 为每张图层选定一组 `GetMap` 参数，确认专用账号返回 `200 image/png`。匿名请求应被拒绝，GeoServer 也可能以 HTTP `200` 返回 `LayerNotDefined` 异常 XML。
3. 在 ADDP 发布两条 WMS，轮流停用和恢复。每次验证使用各自固定的地址和 `GetMap` 参数，确认停用时返回 `503`、另一条继续返回 `200 image/png`，恢复后原地址再次出图。

### 第五步: 生产模式

独立的 System、Meta、Gateway 部署初次发布时指定平台数据库产品。后续启动和发布可从同一 Compose 项目、同一网络的已有 System 容器读回选型，已停止的容器也可识别。配置与现有实例冲突时，入口会在准备数据库前报错；清空应用容器后，使用站点配置中的选型。仅制作镜像包时仍由发布配置决定目标。

在构建机从固定源码准备发布并打包。项目配置和密钥单独交付：

```bash
bash scripts/prod/deploy.sh v1.0.0 --skip-deploy
bash scripts/build/package.sh --mode images
```

目标机接收发布包和独立站点配置，按包内 README 校验文件、导入镜像并配置站点。五项选型和新装、升级、普通启动所用命令见[Infra 交付核对](../../scripts/prod/README.md#全量-compose-的-infra-交付核对)。首次登录前用包内 IAM CLI 按[站点管理员模式](addp%20IAM三员初始化操作指南.md)初始化。可访问内网 Registry 的部署也可使用 [Registry 模式](../../scripts/build/README.md#两种部署模式)。服务启动顺序见 Prod README 的[启动流程](../../scripts/prod/README.md#启动流程)。

需要监控生产主机时，按[主机采集](../../scripts/prod/README.md#主机采集)在每台纳管主机独立安装、接入并核对实际样本。

容器状态、Nginx 回环 HTTP 探测及失败/覆盖边界统一见[健康检查正文](../../scripts/prod/README.md#health-checksh)，排查见[健康检查失败](../../scripts/prod/README.md#问题-3-健康检查失败)。公开 HTTPS、认证与业务数据结果须从实际消费入口独立验收；标准门禁见[测试与验收规范](../spec/addp测试与验收规范.md)。

**访问地址**：公开 origin 和根 `.env` 配置见[配置规范的环境变量参考](../spec/configuration/环境变量参考.md#根目录-env)；默认访问地址、Nginx 端口及监听范围见[端口规范](../spec/addp端口分配.md)。Console、模块前端和管理 API 经 Nginx 平台入口访问。已发布服务使用独立的 `ADDP_PUBLISHED_SERVICE_ORIGIN`，由 `NGINX_PUBLISHED_BIND_HOST` 与 `NGINX_PUBLISHED_PORT` 控制映射，容器内仍使用稳定服务名和端口，不额外发布应用模块宿主机端口。域名、HTTPS 或上级反向代理部署须将 `ADDP_PUBLIC_ORIGIN` 设为用户实际访问的 origin；`NGINX_BIND_HOST` 单独控制宿主机监听范围，隔离验收限制为 `127.0.0.1`。

### 构建和部署

各模式的主要执行命令见上文；目录职责、脚本参数与专题入口统一从[脚本总入口](../../scripts/README.md#目录入口)查阅，平台编排命令见[根 Makefile](../../Makefile)。

现存 Swarm 脚本的部署缺口与操作范围见[生产指南](../../scripts/prod/README.md#swarm)。

### Backend 与 Worker 启动顺序

Backend 与 Worker 的迁移职责、就绪依赖和并行启动规则统一见[生命周期规范](../spec/addp开发服务生命周期与构建身份规范.md#模块迁移与-worker-启动顺序)。结构升级前，必须先停止相关 Worker 领取任务并结束在途任务，再执行迁移和恢复；禁止旧 Worker 与新 schema 混跑。

## 模块实例运行日志部署

应用通过标准生命周期入口接入运行日志；设施组件、初始化、启停、状态检查、备份范围和验证入口统一见 [Infra 运行日志专题](../../scripts/infra/docs/运行日志.md#模块实例运行日志)。

System 平台系统管理员可在“模块管理 → 服务实例 → 查看日志”按实例查看。权限迁移会失效受影响管理员的旧授权会话，需要重新登录。应用重启不删除日志 Infra；Docker 和本机开发都写受控节点源目录，不通过 Docker Socket 或远端任意路径读取日志。普通 `docker logs` 主要用于容器入口和日志设施自身错误，模块正文以本入口为准。

集中日志默认保留 7 天；节点源默认最长保留 48 小时，并受磁盘额度限制。日志可能丢失，不承诺零丢失归档或自动备份；限额、清理与已知缺口见[运行日志规范](../spec/addp模块服务运行日志规范.md#三设施容量与可靠性)。
