# ADDP 部署和开发步骤

本文是基础设施、源码开发、本地产品容器和生产部署的操作总入口。新增模块沿[新模块指南](../spec/addp新模块开发指南.md#阅读导航)和[开发与容器部署专题](../../scripts/docs/开发与容器部署.md)执行，本文只保留入口、顺序和边界。

## 快速开始

### 前提条件

源码开发需要 Docker/Compose v2、Git、Make、Python 3、根 `common/go.mod` 声明的 Go，以及按所选模块准备的 Python/GDAL/JDK 等依赖。产品容器只要求宿主具备 Docker。Docker Desktop 安装见[官方页面](https://www.docker.com/products/docker-desktop)。

### Node 工具链准备与诊断

根 `.node-version` 是唯一 Node 主版本来源。安装对应稳定版后，在将要运行 ADDP 命令的同一环境执行：

```bash
make dev-doctor
```

该检查只报告实际 Node/npm 路径和版本，不安装依赖、不改锁文件、不启动服务。多版本机器可对单条命令指定已核验的 `PATH`，后续测试、构建和重启仍须在同一环境执行。预检通过不代表完整开发环境已验收。

### 第一步: 启动基础设施 (必须首先执行)

先启动 PostgreSQL、Redis、FalkorDB、MinIO、Meilisearch 等 Infra。FalkorDB 为 Ontology 私有 Infra，已有环境需配置独立 `INFRA_FALKORDB_PASSWORD`。平台数据库和 Redis 的配置管理按[部署环境与密钥](../spec/configuration/部署环境与密钥.md#基础设施运行配置接入)执行。

```bash
bash scripts/infra/up.sh
bash scripts/infra/status.sh
```

核心容器、端口、Schema、桶、Redpanda 初始化和探针边界见[生命周期脚本](../../scripts/infra/docs/生命周期脚本.md#upsh)。旧 Meilisearch 1.7.6 卷不能用普通启动直接升级，必须先按[搜索迁移与回滚](../../scripts/infra/docs/备份恢复与搜索迁移.md#旧-meilisearch-卷迁移与回滚)完成 dump、新卷和回滚验证。新环境不受此例外影响。

### 第二步: 开发模式 (推荐用于开发)

源码和生产使用相同的数据库准备顺序。部署账号按实际选中模块执行 `prepare-database system`、`prepare-database common` 及各模块登记的准备命令，运行账号只接收已安装对象权限。System、Common 和各模块的 schema 版本记录按[部署环境与密钥](../spec/configuration/部署环境与密钥.md)核对。准备失败、历史摘要缺失或权限不完整时停止启动，由部署者修复，不靠运行账号补权限。

```bash
bash scripts/dev/start.sh
bash scripts/dev/restart.sh -system
```

启停受工作区生命周期锁保护。全量/局部选择、Swagger 预检、停止失败、进程归属和实际端口见[启动脚本使用指南](../../scripts/docs/启动脚本使用指南.md#选择操作)及[生命周期规范](../spec/addp开发服务生命周期与构建身份规范.md#一生命周期互斥)。实际端口以启动输出和 `.dev-state/ports.env` 为准，不从 `.env` 猜测。

启动脚本只复用归属明确的 Infra 容器，不构建或更新核心设施。业务服务、Gateway、Frontend 和 Runtime 逐项就绪检查。观测来源恢复仅在全量启动/重启发生，局部模块和 Hosted 精确进程不做跨来源恢复。显式主机恢复使用：

```bash
./scripts/infra/host-metrics.sh recover
```

采集恢复、来源凭据、失败退出和只读摘要见[指标中心与来源](../../scripts/infra/docs/指标中心与来源.md)和[运行观测规范](../spec/addp平台运行观测规范.md#采集来源统一部署分组2026-11-04)。业务健康与可选观测就绪分别判断。

开发模式的工作流 Runtime 使用原生依赖，产品部署仍使用正式容器。主要独有边界如下：

- GeoPython 使用原生 Python/GDAL/MDBTools/unixODBC，容器部署按[GeoPython 指南](../../engines/geopython-workflow/docs/geopython-workflow容器管理指南.md)执行。
- Spark 使用原生 JDK 和 Driver/Worker 可达配置，产品镜像见[Spark README](../../engines/spark-workflow/README.md#配置与启动)。
- Model3D 保持原生 macOS 开发和 Linux 产品容器，NFS/localfs 根必须在 Runtime 内可达，私有工具包和 MinIO 约束见[Model3D README](../../engines/model3d-workflow/README.md)。
- PointCloud 使用隔离 Conda 前缀、PDAL/GDAL/PROJ/E57 原生库和 `POINTCLOUD_WORK_HOST_PATH` COPC 工作目录。产品部署见[PointCloud README](../../engines/pointcloud-workflow/README.md)。
- Document 使用独立 venv、LibreOffice profile 和可信文件的原生开发环境；产品 Compose 保留非 root、只读根文件系统和能力限制，见[Document Workflow README](../../engines/document-workflow/README.md#启动)。
- Raster Mosaic Runtime 归 Manager 所有，随 Manager 受控启停，不用 Docker 镜像替代原生开发依赖。
- SuperMap 开发和产品均使用与 SDK 平台匹配的容器、许可和 NFS 权限，见[SuperMap README](../../engines/supermap-workflow/README.md#本地依赖与两层镜像)。

依赖变更先停止受影响 Runtime，再更新锁文件/环境并重启。不得接管外部同名监听者、运行中改写环境或用产品容器代替开发调试边界。

### 第三步: 构建模式 (用于 Docker 镜像构建)

```bash
make build
make build-images
make build-images IMAGE_BUILD_ARGS="--services pointcloud-workflow-engine --force"
bash scripts/build/package.sh
```

`make build` 和 `make build-images` 是标准构建入口，构建身份按依赖指纹和实际提交记录。增量影响验证使用：

```bash
make test-changed
make test-changed BASE_REF=<ref>
make test-module MODULE=<模块>
```

构建、推送、发布包和镜像来源见[构建打包与推送](../../scripts/docs/构建打包与推送.md#完整构建流程)。生成包不代表镜像已送达、服务已启动或业务已验收。

### 第四步: 本地 Docker Compose 模式

#### 独占 Linux 单体站点

制包机和安装机须同架构、使用独占 Docker 引擎。生产发行包固定 `REGISTRY`、`IMAGE_TAG`，生成包和 SHA256 后在空目录安装。已有站点不能为了满足前置条件删除容器或卷。

```bash
export REGISTRY=localhost:5001 IMAGE_TAG="$(git rev-parse --short HEAD)"
make build BUILD_ARGS="--services monolith"
make build-iam-bootstrap GOOS=linux
make package-monolith-release
```

发行包包含 `RELEASE.json`、整包校验和镜像归属。安装前执行：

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

`preflight` 只读核对引擎独占、架构、归档、权限、端口和空间，不导入镜像或创建站点。向导确认前会再次预检。管理员初始化按[三员初始化指南](addp%20IAM三员初始化操作指南.md)执行：

```bash
./addp iam-prepare
./addp iam-apply --manifest /secure/admin.json
```

标准模式使用三员，简单模式使用一个 `platform.simple_administrator`。已有管理员不得重复初始化。默认回环端口为 18543，实际端口以安装输出为准。

#### 脚本安装和增装组件

```bash
python3 monolith/deployment.py install --port 18543 --profile basic
python3 monolith/deployment.py install --port 18543 --profile standard
python3 monolith/deployment.py install --port 18543 --profile custom --components raster cdc
```

增装前备份站点和数据卷，站点停止后执行。增装不移除组件、不自动回滚已写入的数据卷或数据库变更：

```bash
python3 monolith/deployment.py stop
python3 monolith/deployment.py add ai cdc
python3 monolith/deployment.py monolith
python3 monolith/deployment.py status
```

#### 日常启停与健康检查

每次新终端重新核对 Docker 套接字和站点目录。`start`/`microservices` 只启动对应形态，`stop` 停止站点项目但保留数据卷。`diagnose` 只读检查站点归属、容器、镜像、探针、资源和回环 `/health/ready`，不读取凭据、日志正文或业务数据，也不证明 IAM 或外部数据链路可用。

```bash
./addp status
./addp diagnose
./addp diagnose --json
./addp diagnose --bundle
./addp stop
./addp start
./addp microservices
```

诊断包本地生成、部署用户可读、不上传。资源、网络、端口、探针和 `upgrade_pending` 失败时保留现场，不删除锁、卷或状态目录。停止、切换和升级必须在维护窗口执行，先暂停任务并等待在途任务结束。

#### 同版本切换与异常处理

1. 先运行 `./addp microservices --check` 或 `./addp monolith --check`，核对站点归属、清单、挂载、镜像和当前形态。
2. 预检通过后再执行对应命令，复核目标模式、Gateway、回环入口和实际业务。
3. 混合模式、部分启动或切换中断时保持停机，使用 `diagnose/status` 排查，不自动重切换、不删卷、不恢复数据库。

#### 升级已有单体站点

升级只接受 `RELEASE.json` 明确声明的同架构来源。维护窗口内停止任务和独立扩展，完成冷备后使用新版发行包：

```bash
cd site
./addp extension jupyter stop
./addp extension geopython stop
./addp extension business stop
./addp stop
cd "../$release"
./addp version --verify
./addp upgrade --site ../site --check
./addp upgrade --site ../site
cd ../site
./addp version --verify
./addp diagnose
```

`--check` 不启动服务、不导入镜像，只核对来源、归属、卷、端口、空间和迁移条件。执行时保留同级 `site.backup-*` 冷备、校验清单和敏感数据权限。升级执行迁移并以单体形态启动，需复核原账号、租户、业务数据和组件选择。自定义存储、拓扑变化和未声明来源不自动兼容。

#### 恢复未完成的单体升级

发现 `state/upgrade-pending` 或升级中断时保持停机，不用旧程序直接连接已迁移数据库。确认所有容器和任务停稳、备份归属正确、旧镜像和卷未被覆盖后执行：

```bash
site=/srv/addp/site
backup=/srv/addp/site.backup-xxxxxxxx
cd "$site"
./addp restore --backup "$backup" --check
./addp restore --backup "$backup"
./addp start
./addp diagnose
```

恢复会以升级前冷备覆盖平台卷、恢复旧程序和 IAM 状态，扩展卷另行核对。失败时保留现场、备份和失败标记，不换用其他站点备份、不直接删除状态。恢复成功后重新登录核对租户和业务数据，再按需启动扩展。

#### 按需安装独立运行时和 Business

`geopython`、`jupyter`、`business` 使用独立 Compose 项目、容器、卷和凭据，不由站点启停入口接管。完整发行包包含扩展，独立制包入口为：

```bash
python3 monolith/deployment.py package --extension geopython
python3 monolith/deployment.py package --extension jupyter
python3 monolith/deployment.py package --extension business
```

安装和管理：

```bash
python3 monolith/deployment.py extension geopython install
python3 monolith/deployment.py extension jupyter install
python3 monolith/deployment.py extension business install
python3 monolith/deployment.py extension jupyter status
python3 monolith/deployment.py extension jupyter stop
python3 monolith/deployment.py extension jupyter start
```

GeoPython、Jupyter、Business 的服务注册、业务账号、MinIO 桶权限和独立备份按各模块 README 及[授权与共享规范](../spec/authorization/数据项与组成授权.md)执行。安装器不代建平台授权、不导入示例数据。停止保留数据卷，恢复前核对项目归属和凭据。

#### 常规微服务部署

本地和生产容器使用 `addp-infra`、`addp-platform`、`addp-runtimes` 三个 ADDP Compose project，Business 保持独立 `business` project。平台模块共用 `addp-platform`，Runtime 由 `docker-compose.runtimes.yml` 管理；Compose project、实际网络、容器名和数据卷归属必须分别核对。

```bash
bash scripts/local/start.sh
bash scripts/local/status.sh
bash scripts/local/stop.sh
```

停止默认保留 Infra、Business 和数据卷。GeoServer、MapServer 的数据源委托、专用角色、REST ACL、Mapfile、密码文件、`/wms/{serviceName}` 和容器内端点分别按[Service 架构](../../service/docs/service核心概念和架构设计.md)及各 Runtime README 配置；ACL 通配规则不得覆盖精确规则。内部 Runtime 端口不作为公开入口，业务页面和 Service 入口须独立验收。

### 第五步: 生产模式

构建机从固定源码打包，目标机接收发布包、镜像和独立站点配置：

```bash
bash scripts/prod/deploy.sh v1.0.0 --skip-deploy
bash scripts/build/package.sh --mode images
```

生产安装、五项数据库选型、Infra Compose、IAM 初始化、主机采集和健康检查见[Prod README](../../scripts/prod/README.md#启动流程)。容器状态、回环 HTTP、公开 HTTPS 和业务就绪分别判断，公开 origin、Nginx 监听范围和 HTTPS 反向代理见[配置规范](../spec/configuration/环境变量参考.md#根目录-env)与[端口规范](../spec/addp端口分配.md)。生产业务验收必须从真实公开入口执行，容器健康不能代替业务通过。

### 构建和部署

脚本目录和参数从[脚本总入口](../../scripts/README.md#目录入口)进入，发布包、镜像推送、Swarm 缺口和恢复边界分别见[构建打包与推送](../../scripts/docs/构建打包与推送.md#完整构建流程)和[生产指南](../../scripts/prod/README.md#swarm)。

### Backend 与 Worker 启动顺序

Backend/Worker 迁移职责、停止领取、Swagger 预检、schema 版本和并行启动见[生命周期规范](../spec/addp开发服务生命周期与构建身份规范.md#模块迁移与-worker-启动顺序)。迁移前先停止受影响 Worker 和在途任务，禁止旧 Worker 与新 schema 混跑。

## 模块实例运行日志部署

模块正文日志、设施初始化、启停、状态、备份和验证入口统一见[Infra 运行日志专题](../../scripts/infra/docs/运行日志.md#模块实例运行日志)。System 管理员按实例查看日志，权限迁移可能使旧会话失效，需重新登录。Docker 和原生开发都写受控节点目录，不通过 Docker Socket 或远端任意路径读取正文。默认集中日志保留 7 天，节点源最长 48 小时并受磁盘额度限制。日志可能丢失，不承诺零丢失归档或自动备份。
