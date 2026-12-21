# ADDP 部署和开发步骤

本文是基础设施、源码开发、本地产品容器和生产部署的操作总入口。新增模块沿[新模块指南](../spec/addp新模块开发指南.md#阅读导航)和[开发与容器部署专题](../../scripts/docs/开发与容器部署.md)执行，本文只保留入口、顺序和边界。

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

源码开发和生产使用相同的数据库准备顺序。每套部署选择一个平台数据库。部署阶段用平台部署账号依次执行 System 的 `prepare-database system` 和 `prepare-database common`，System 就绪后，根发布入口按实际选中的服务准备数据库。Go 模块执行 `prepare-database`，例如 Orchestrator 在源码部署中执行 `.dev-bins/addp-orchestrator prepare-database`。Python 模块在对应环境执行 `python -m prepare_database`。生产 Compose 和开发脚本共用[模块安装命令登记](../../scripts/infra/platform-database.sh)。部署凭据只交付给安装进程。MySQL 安装命令若返回 3，由 DBA 审阅并执行输出的 SQL，再次执行安装核验。

普通启动和重启从根 `.env` 或进程环境读取 `ADDP_DATABASE_RUNTIME_USER`、`ADDP_DATABASE_RUNTIME_PASSWORD`。使用预先创建的平台运行账号。已有开发 PG 升级前，先盘点本次部署所含模块 schema 的所有者、运行角色和已安装的版本。System 记录在 `system.schema_migrations`，Common 和已接入统一安装的其他模块分别记录在各自的 `startup_schema_revision`。首次安装时，部署账号向运行账号交付所需的表、序列及后续对象权限。日常执行 `bash scripts/dev/start.sh` 或 `bash scripts/dev/restart.sh -system` 即可。入口核对本工作区的容器归属、实际端口和库名，在启动各服务之前调用模块准备命令。已启动的服务沿用原进程。System 遇到历史摘要缺失时报告迁移版本并停止；核验历史后，由部署人员用 `prepare-database system` 恢复缺失记录。部署账号与运行账号的权限以[部署环境与密钥规范](../spec/configuration/部署环境与密钥.md)为准。

```bash
bash scripts/dev/start.sh
bash scripts/dev/restart.sh -system
```

启停受工作区生命周期锁保护。全量/局部选择、Swagger 预检、停止失败、进程归属和实际端口见[启动脚本使用指南](../../scripts/docs/启动脚本使用指南.md#选择操作)及[生命周期规范](../spec/addp开发服务生命周期与构建身份规范.md#一生命周期互斥)。实际端口以启动输出和 `.dev-state/ports.env` 为准，不从 `.env` 猜测。

核心 Infra 健康时，应用启动和重启直接复用现有容器，不构建 Infra 镜像、不执行 Compose 更新。日志或指标关闭不会触发 Infra 启动；所选观测能力异常会单独提示并返回非零，业务启动继续，需要修复设施时显式运行 `bash scripts/infra/up.sh`。

<a id="startup-source-recovery"></a>

开发启动的采集恢复与监控摘要遵循[运行观测规范的统一部署分组](../spec/addp平台运行观测规范.md#采集来源统一部署分组2026-11-04)。

- **本地全量启动或重启**。使用无参数或 `-all` 的 `start.sh`／`restart.sh` 时，启动脚本在刷新部署事实前显式选择 host、infra、business 三个作用域，按[统一采集入口](../../scripts/infra/metrics-sources.py)的来源登记逐项核验，只恢复已启用且通过原安装校验的来源。健康来源保持原状。首次安装、迁移、账号或配置变更由部署者显式应用。[指标中心与来源](../../scripts/infra/docs/指标中心与来源.md)
- **局部模块启动或重启**。单模块、多模块选择和 Hosted 精确进程入口均跳过这项跨来源恢复与末尾监控摘要。
- **显式主机恢复**。只需恢复既有主机来源时，由部署者在仓库根目录运行 `./scripts/infra/host-metrics.sh recover`。安装证明必须有效，且只能启动完全匹配证明的既有停止容器。证明失效或组件缺失时须显式重新应用。仅选择 Infra／Business 的引擎恢复不处理主机。

恢复阶段正常只输出一行计数，失败时仅展开失败项及原因。全量启动末尾的只读摘要报告指标中心、控制入口，并逐来源合并本次恢复结果、当前运行状态与镜像可用性；恢复回执只保存在当次进程内存中，并单列本次启动中未通过的观测步骤。恢复或检查异常保留非零退出结果，业务仍继续启动。原采集镜像不可用或 Redis／MinIO 缺少当前私有卷工具声明时，即使容器正在运行也计为异常。状态检查不替代账号、配置与完整恢复核验；本次未通过的观测步骤仍按原输出处理。[启动观测失败排查](../../scripts/infra/docs/指标中心与来源.md#startup-observation-stage-failures)

历史本机全量启动复验核对了当轮末尾摘要的七类来源状态与失败提示。实际采样、主机关联和有效指标须在 Monitor 核对，隔离门禁与本机实操按各轮记录判定。[本机启动摘要复验](../spec/testing/evidence/Monitor采集来源与引擎指标历史证据.md#主机恢复的空dns表示差异误拒绝2026-11-05) · [采集恢复历史证据](../spec/testing/evidence/Monitor采集来源与引擎指标历史证据.md#source-lifecycle-history)

模块依赖清单和 Asset 等例外统一见[模块选择启动指南](../../scripts/docs/模块选择启动指南.md#如何合并依赖)。普通模块选择保留 System Backend、Gateway 和 Console；Meta 和其他业务依赖按选择结果合并，不统一拉起全部模块前端。Engine Runtime 需[显式选择](../../scripts/docs/模块选择启动指南.md#显式选择-runtime-联调)，无参数全量启动和 Manager 自有 Raster Mosaic 的规则也见该节。

开发模式优先使用原生依赖，SuperMap 受 SDK 平台限制。产品部署保留容器方式。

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

跨 Registry 推送与打包的先后顺序见[构建流程][doc1]，打包参数与产物见[部署包专题](../../scripts/build/README.md#packagesh)；上传故障从[镜像推送排查](addp常见故障排查.md#按现象查找)进入，不把包生成成功当作镜像已送达。

代码交付前默认使用统一影响分析入口，不要等推送后的 CI 通知才补测试或构建适配：

```bash
# 当前工作区：包含已跟踪和未跟踪改动
make test-changed

# 一段已提交变更
make test-changed BASE_REF=<ref>

# 明确验证单个 owner 的 T0-T3 门禁
make test-module MODULE=<模块>
```

构建、推送、发布包和镜像来源见[构建打包与推送][doc1]。生成包不代表镜像已送达、服务已启动或业务已验收。

### 第四步: 本地 Docker Compose 模式

#### 独占 Linux 单体站点

独占站点按专用步骤检查安装、升级和恢复条件。

<a id="首次安装"></a><a id="初始化管理员并验证登录"></a><a id="脚本安装和增装组件"></a><a id="日常启停与健康检查"></a><a id="导出脱敏诊断包"></a><a id="常见故障"></a><a id="同版本切换与异常处理"></a><a id="升级已有单体站点"></a><a id="恢复未完成的单体升级"></a><a id="按需安装独立运行时和-business"></a>[Linux单体站点安装与升级](Linux单体站点安装与升级.md)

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

构建机从固定源码打包，目标机接收发布包、镜像和独立站点配置：

```bash
bash scripts/prod/deploy.sh v1.0.0 --skip-deploy
bash scripts/build/package.sh --mode images
```

生产安装、五项数据库选型、Infra Compose、IAM 初始化、主机采集和健康检查见[Prod README](../../scripts/prod/README.md#启动流程)。容器状态、回环 HTTP、公开 HTTPS 和业务就绪分别判断，公开 origin、Nginx 监听范围和 HTTPS 反向代理见[配置规范](../spec/configuration/环境变量参考.md#根目录-env)与[端口规范](../spec/addp端口分配.md)。生产业务验收必须从真实公开入口执行，容器健康不能代替业务通过。

### 构建和部署

脚本目录和参数从[脚本总入口](../../scripts/README.md#目录入口)进入，发布包、镜像推送、Swarm 缺口和恢复边界分别见[构建打包与推送][doc1]和[生产指南](../../scripts/prod/README.md#swarm)。

### Backend 与 Worker 启动顺序

Backend/Worker 迁移职责、停止领取、Swagger 预检、schema 版本和并行启动见[生命周期规范](../spec/addp开发服务生命周期与构建身份规范.md#模块迁移与-worker-启动顺序)。迁移前先停止受影响 Worker 和在途任务，禁止旧 Worker 与新 schema 混跑。

## 模块实例运行日志部署

模块正文日志、设施初始化、启停、状态、备份和验证入口统一见[Infra 运行日志专题](../../scripts/infra/docs/运行日志.md#模块实例运行日志)。System 管理员按实例查看日志，权限迁移可能使旧会话失效，需重新登录。Docker 和原生开发都写受控节点目录，不通过 Docker Socket 或远端任意路径读取正文。默认集中日志保留 7 天，节点源最长 48 小时并受磁盘额度限制。日志可能丢失，不承诺零丢失归档或自动备份。

[doc1]: ../../scripts/docs/构建打包与推送.md#完整构建流程
