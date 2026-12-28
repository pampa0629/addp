# ADDP 部署和开发步骤

本文只保留开发、构建、Compose、生产和恢复入口。详细生命周期、端口、采集和健康检查分别引用现行专题，避免在此复制脚本实现。

## 快速开始

### 前提条件

准备 Git、Go、Node、Docker/Compose、Python 和受控凭据。实际端口以 `scripts/infra/status.sh` 和 `.dev-state/ports.env` 为准，禁止用 `.env` 猜运行端口。

### Node 工具链准备与诊断

前端依赖使用仓库锁定版本和标准安装入口。先执行 `make dev-doctor` 检查 Node/npm 路径和版本，再按标准入口准备依赖。安装失败保留命令、版本、首个错误和工作区状态，不把缓存命中或构建成功当作页面验收。

### 第一步: 启动基础设施 (必须首先执行)

```bash
bash scripts/infra/status.sh
bash scripts/infra/up.sh
bash scripts/infra/status.sh
```

先核对 PostgreSQL、Redis、MinIO、Kafka、FalkorDB 和可选观测项。核心设施健康不等于业务或采集就绪，失败按[指标中心与来源](../../scripts/infra/docs/指标中心与来源.md)排查。

### 第二步: 开发模式 (推荐用于开发)

开发模式使用原生依赖和标准生命周期脚本，提高迭代效率。GeoPython、PointCloud、Document、Model3D、Spark 等按各自 README 准备原生依赖，产品部署仍保留容器验收。

```bash
bash scripts/dev/start.sh -all
bash scripts/dev/status.sh
bash scripts/dev/stop.sh -all
```

#### 开发启动与采集恢复

全量启动会按部署范围准备可选采集来源。局部启动只恢复显式选择的模块，Hosted 环境精确核验目标进程。采集来源恢复失败不代表业务容器失败，按只读排查和显式恢复入口处理。

#### 工作流与运行时依赖

Runtime 依赖由对应引擎 README 和[开发服务生命周期](../spec/addp开发服务生命周期与构建身份规范.md)统一定义。启动只检查依赖、版本和健康，真实转换、查询或 PDF 验收必须走标准业务入口。

### 第三步: 构建模式 (用于 Docker 镜像构建)

```bash
make build-go
make build-images
make test-changed BASE_REF=origin/main
```

只构建点云或其他专用镜像时使用已登记 Make 入口，不能手工复制 Dockerfile 逻辑。生成部署包前核对镜像 digest、架构、配置和敏感字段。

### 第四步: 本地 Docker Compose 模式

#### 独占 Linux 单体站点

Compose 项目、网络、数据卷、采集来源和业务容器归属必须明确。业务启动只管理业务项目，采集来源使用共享 `addp-metrics-sources` 项目并保持网络、凭据和作用域隔离。

<!-- standalone-manual -->

#### 首次安装

确认 Docker 引擎、端口、卷和版本后执行 `./addp wizard`，由向导选择安装模式和组件。按正式部署配置创建卷、Secret、数据库和对象存储，执行 `prepare-database`/迁移，再启动 Backend、Worker、Gateway、前端和模块。迁移失败保留已落库变更和恢复入口，不直接删除卷。

#### 初始化管理员并验证登录

使用受控命令初始化管理员和租户，详见 [IAM 初始化指南](addp%20IAM三员初始化操作指南.md)，例如 `./addp iam-apply --manifest /secure/admin.json`，随后通过实际 Console/Gateway 登录核对认证、租户、权限和公开入口。登录成功不代表业务模块全部就绪。

#### 脚本安装和增装组件

只通过标准脚本安装和启停组件，先检查依赖、配置、项目归属、卷和端口，再执行变更。增装组件不应改写已运行项目的未授权配置。

#### 日常启停与健康检查

`up.sh`、`status.sh`、`down.sh` 的完整语义按生命周期脚本执行。状态读取、健康探测和日志投递探针分别核对。`down.sh` 只停止当前项目，删卷必须显式确认。

#### 独立离线管理包

离线包固定版本、镜像 digest、配置、证书信任根和恢复脚本。恢复禁止临时拉取镜像，验证完成后保留运行目录和清理回执。

#### 按租户诊断 CDC

CDC 诊断只读核对 capture、lease、fencing、健康和事务压力。身份、来源、权限和 payload 由 Transfer/CDC 专题定义，未知和部分失败不得显示为健康。

#### 导出脱敏诊断包

诊断包只包含允许的结构事实、版本、状态和有界日志，过滤凭据、token、原始 payload 和敏感内容。需要导出时执行 `./addp diagnose --bundle`，导出后按目录和保留规则清理。

#### 常见故障

优先确认工作区、生命周期锁、进程归属、项目归属、端口、版本、依赖和日志来源。健康但业务失败、业务健康但采集失败、容器运行但服务未就绪分别处理，避免用空结果掩盖来源失败。

#### 同版本切换与异常处理

同版本切换也须停止受影响服务、核对构建身份、重新启动并验证。异常时保留首败、日志和未清理资源，恢复使用新运行目录，不覆盖旧证据。

#### 升级已有单体站点

升级前做数据库、对象、索引和配置备份，核对来源和目标后执行迁移。先停止旧进程，再应用新依赖和启动。迁移按分阶段规则执行，已落库变更不可假装未发生。

#### 恢复未完成的单体升级

确认允许丢弃升级尝试期间新增的平台数据，使用正式恢复脚本和固定备份。恢复后核对 schema、版本、登录、租户、业务读写和清理，未完成项保留待办。

#### 按需安装独立运行时和 Business

独立 Runtime 使用独立项目、身份、端口和卷。开发模式可以原生运行，产品验收仍以容器镜像和实际公开入口为准。

#### 模式切换、升级与恢复

站点切换、写入复核、升级和恢复均使用正式入口，先保留备份和首败，再执行变更。

```bash
./addp microservices --check
./addp review-writes
./addp upgrade --site /path/to/site
./addp restore --backup /path/to/backup
```

<!-- /standalone-manual -->

#### 常规微服务部署

生产部署由 Compose/K3s/Helm 正式入口完成，模块选择、Gateway、Nginx、HTTPS、Secret、健康和滚动顺序遵循部署规范。不要在本文复制每个模块的依赖清单。

### 第五步: 生产模式

生产模式使用固定镜像、版本化配置、Secret 管理和公开 HTTPS。部署完成后分别核对容器状态、回环 HTTP、公开 HTTPS、Gateway 路由、业务就绪和实际业务验收。

### 构建和部署

构建阶段锁定源码、依赖和镜像 digest。部署阶段先准备数据库和迁移，再启动 System、Gateway、Backend、Worker、前端和引擎。局部部署必须声明依赖和停止范围。

### Backend 与 Worker 启动顺序

先启动基础设施和数据库，再启动 Backend，确认 Swagger/health 预检通过后启动 Worker。Worker 领取任务前必须核对租约、版本和身份。停止时先停 Worker，最后停 System/基础设施，失败边界见生命周期规范。

## 模块实例运行日志部署

运行日志由 Infra 统一部署和初始化。本文只保留权限、日志保留、敏感信息保护和排查入口。组件清单、卷、初始化和清理不在此复制，统一引用[运行观测规范](../spec/addp平台运行观测规范.md)和[指标中心与来源](../../scripts/infra/docs/指标中心与来源.md)。


<!-- 兼容旧导航锚点，正文已归入现行专题。 -->
<a id="geoserver-私有-postgis-图层的-rest-规则"></a>
<a id="startup-source-recovery"></a>
<a id="一段已提交变更"></a>
<a id="使用上一步实际打印的文件名查看内容"></a>
<a id="受管-mapserver"></a>
<a id="只构建点云转换运行时镜像内置-pdal"></a>
<a id="在新版目录中执行将地址租户-id-和拟执行任务的人员-principal-id-换成实际值"></a>
<a id="当前工作区包含已跟踪和未跟踪改动"></a>
<a id="明确验证单个-owner-的-t0-t3-门禁"></a>
<a id="构建-docker-镜像"></a>
<a id="核对来源目标端口组件和备份空间后执行"></a>
<a id="生成部署包如需要"></a>
<a id="确认允许丢弃升级尝试期间写入的平台数据再执行"></a>
<a id="编译-go-二进制文件"></a>
