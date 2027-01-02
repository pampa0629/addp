# Port Allocation (ADDP)

[模块、Runtime 和基础设施端口表](#端口分配) · [Business](#business-业务库) · [实际映射核验](#快速校验) · [部署入口](#前端-docker-端口规则)。开发值为首选，容器内端口固定。

## System (ADDP 基础设施)

核心设施的首选与内部端口见[端口分配](#端口分配)。

`docker-compose.infra.yml` 管理 PostgreSQL、Redis、FalkorDB、MinIO、Meilisearch、Kafka 与 Connect。本地 `scripts/infra/up.sh` 保持本工作区运行容器的映射，首次按根 `.env` 选宿主端口，占用则另选并报告。开发进程从 Compose 实际映射构造地址，容器间用服务名和内部端口。须核 Compose 归属及健康，不能复用其他监听者。

新会话或门禁先用 `bash scripts/infra/status.sh` 核映射。实际 Infra 宿主映射会由标准端口入口持久化到 `.dev-state/ports.env`，不回写 `.env`；开发进程和诊断脚本必须优先使用该实际状态。本地测试 DSN 须显式使用已核 PG 端口和允许的测试库，禁回退至 `15432`。CI 独占 PostgreSQL Service 另取显式端口。

`INFRA_BIND_HOST` 只控制宿主发布，生产示例默认 `127.0.0.1`，生产安全预检拒绝将 PostgreSQL、Redis、对象存储、搜索和消息队列绑定到非回环地址。开发环境如需其他主机访问，须显式按环境配置并确认防火墙范围。FalkorDB 始终仅回环。

生产 `scripts/prod/start.sh` 会对实际合并后的 Compose 配置执行端口预检。平台只有 Nginx 可以发布宿主端口，Nginx 的 `8046` 服务调用端口必须仅绑定回环地址，公网 `ADDP_PUBLIC_ORIGIN` 必须使用 HTTPS。预检失败会在创建容器前终止启动。

Business MinIO 独用 `MINIO_BIND_HOST`，默认也为 `0.0.0.0`。仅回环须显式设定并核对实际绑定。[Compose 单入口](testing/scenarios/部署与执行恢复.md#compose-public-origin)核两端口配置与容器 `HostIp`，不代表其他 Hosted 或个人环境。

生产及 `addp-online` 专用 Runner 使用显式端口，冲突失败。本机检查后若被抢占，报告实际绑定失败，禁止连接占用者。

开发生命周期判定 Runtime 端口归属时必须核对 Compose 标签和工作区。bridge 模式核对 Docker 发布端口；Hosted 宿主网络模式核对实际网络模式、回环监听配置、容器声明端口，以及监听进程是否为容器主进程或其子进程。Hosted Runner 通过 `sudo -n lsof` 读取不同容器 UID 的监听进程；查询失败不能认定归属。不得因容器存在或端口已监听就认定归属，后续模块启动也不得把本轮宿主网络 Runtime 误判为外部服务。

`addp-infra`、`business`、`addp-platform` 和 `addp-runtimes` 分管基础设施、业务引擎、平台应用与计算／Notebook／可选服务。平台不按模块分项目，Runtime 独立启停，不作模块启动依赖。根 `docker-compose.yml` 与 `docker-compose.runtimes.yml` 通过 Infra 的 `addp-network` 通信。项目不决定注册或 Engine 身份，见[Infra 部署与项目隔离](../../scripts/infra/docs/部署与项目隔离.md#docker-compose-项目)。

主机、Infra、Business 在 `addp-metrics-sources` 内按作用域和类型选择。来源与数据库分别核生命周期，账号、证书、卷、网络及清理见[采集项目与来源隔离](observability/主机与采集发现.md#采集项目与来源隔离)。容器状态不证明采样或业务可用。

根 Nginx 转发页面与 `/api/`，Gateway 按 System 的 Backend 实例发现路由。Frontend 不登记，宿主映射见[部署入口](#前端-docker-端口规则)。

本地 Gateway、Backend、Frontend 与工作流 Runtime 见[开发端口解析](#端口分配规则)。

Document、PointCloud、GeoPython 原生开发按 PID 和回环监听核归属，经回环访问 System 与对象存储，不改写 Docker host gateway。Hosted Manager 前两者也为原生进程，GeoPython 产品容器用宿主网络和回环。回环访问不证明 MinIO 仅回环发布，源数据与平台产物仍分域。`addp-runtimes` 产品部署用服务名与内部端口。SuperMap 不自注册，按可达地址登记。

Spark Workflow 本地开发使用原生进程，HTTP 以 `WORKFLOW_BIND_HOST=127.0.0.1` 监听实际 `SPARK_WORKFLOW_PORT`；端口归属通过 `.dev-pids/spark-workflow-engine.pid` 与实际监听进程核对。Driver RPC 和 BlockManager 动态端口在宿主机原生监听。macOS 以 `host.docker.internal` 公布 Driver 地址，并在本机 `/etc/hosts` 配置该名为 `127.0.0.1`；Docker Worker 使用内置宿主网关解析。无需 Docker Desktop host networking。Hosted 产品验收独立使用容器宿主网络，不由开发入口启动 Spark 镜像。

Spark 联邦查询复用 Runtime HTTP 与生命周期，不增 `spark-query` 或端口。Business 集群登记 Standalone Master 计算端点，不能用 Runtime HTTP 替代。日常不启 Thrift 11000、不建固定 SQL 视图。端口可达不证明查询可用。

仅 `make local-ci` 期间，`scripts/test/docker-compose.local-macos-ci.yml` 以固定 digest 启 MySQL 8（`13306`）和 OceanBase CE 4.4.2 LTS（`12881`）。只绑回环、无卷，在确定性门禁和编译前核健康，统一退出删除。

可选 Prometheus 中心宿主首选 `19090`，固定只发布回环，容器内 `9090`，通过 `https://prometheus:9090` 访问并强制 mTLS。只有 `ADDP_OBSERVABILITY_METRICS_ENABLED=true` 时解析该端口；本地沿用当前工作区实际映射或首次避让，Hosted 显式端口冲突失败。中心 Ready 与业务资源目标覆盖分别报告。

独立 Linux node_exporter 使用 host 网络；`ADDP_NODE_METRICS_LISTEN` 必须由节点部署方明确给出本机 IP:端口，无默认生产监听和自动避让，冲突时失败。其地址必须同时落入 Monitor 明确配置的 CIDR/端口允许集合，服务器证书包含发现使用的 IP SAN；部署入口不自动放行防火墙。T2 仅在独占 bridge 中使用容器 `9100`，映射随机回环端口，不与生产监听形成第二套端口事实。

PostgreSQL 固定指标来源的 SQL Exporter 仅监听来源网络命名空间的 `127.0.0.1:9399`，受控 mTLS 入口使用同命名空间 `9443`；两者由 `scripts/infra/postgres-metrics.yml` 组织。可选生命周期要求 `ADDP_POSTGRES_METRICS_LISTEN` 显式指定本机 IP 与非零宿主端口，不设默认或冲突避让；T2 使用当次临时回环端口。采集地址为此端口的 HTTPS `/metrics`，不能将私有 HTTP 端口直接作为采集端点。Docker Desktop 回环发布沿既有唯一宿主通道声明，不修改 TLS 名称或主机归属。

## Business (业务库)

FTP 独立 `-ftp` profile（不加入 `-all`）保留控制端口 `127.0.0.1:2121` 和被动端口 `127.0.0.1:50000–50009`。端口冲突明确失败；被动数据端口的容器值与宿主值必须一致，不通过随机外部映射破坏协议。使用被动模式，客户端以控制连接对端为数据连接地址，不依赖笔记本局域网 IP。隔离 T2 使用独占资源与单独分配且内外一致的被动端口范围，不占用个人服务端口。

本机 Docker Desktop 的 Doris all-in-one 使用 FE MySQL `9030`、FE HTTP `8030`，以及 BE HTTP `8040`、heartbeat `9050`、RPC `9060`、brpc `8060`；全部仅绑定 `127.0.0.1`。FE 两个宿主端口继续由 `DORIS_FE_PORT`、`DORIS_FE_HTTP_PORT` 显式配置，BE 四个端口必须与容器内部一致，冲突失败，不自动漂移。BE 对外公布稳定主机名 `host.docker.internal`；宿主机须将其解析为 `127.0.0.1`，仅 Doris 容器将该名解析到自身的 `127.0.0.1`，满足 BE 本机地址校验；其他 Docker 容器使用 Docker Desktop 的宿主网关解析。已有单 BE 从回环地址通过原生 `MODIFY BACKEND ... HOSTNAME` 迁移，保留 Backend ID 和数据卷，不删除后重新登记。启动及健康检查必须确认 FE 可查询、唯一 BE 的公布地址正确且 Alive；仅 FE 端口可连接不代表写入就绪。其他 Doris 部署由部署方提供 Driver、Executor 和 FE 均可达的地址与端口。

HDFS Simple 本机 Docker Desktop 实验实例通过 `business/scripts/start.sh -hdfs` 启动：NameNode WebHDFS 首选 `9870`，原生 RPC 首选 `8020`；DataNode 数据传输 `9866` 和 HTTP `9864`。四个宿主端口均只绑定 `127.0.0.1`；DataNode 公布稳定主机名 `host.docker.internal`，宿主机须配置 `127.0.0.1 host.docker.internal`，容器使用 Docker Desktop 内置解析。启动入口先验证本机映射，不检测或保存笔记本局域网 IP。DataNode 两个端口在容器内外必须一致，不能仅发布 NameNode。四个端口由 `business/.env` 显式配置，冲突失败。System 登记 `webhdfs_endpoint=http://127.0.0.1:<实际 Web 端口>`、`rpc_uri=hdfs://host.docker.internal:<实际 RPC 端口>`、`root_path=/addp`、`authentication=simple`、`user=addp_business_reader`，换网无需修改连接。其他部署由部署方提供实际可达地址；T2 的独占集群没有宿主端口，Go 测试与 Spark Driver 在同一门禁网络内运行，不复用个人 Business 集群。

**常规映射**　以 `business/docker-compose.yml` 为准，下列为宿主首选。其他数据库的容器端口、模式和注册限制见[端口分配](#端口分配)。

| 服务 | 宿主变量与首选值 | 专有限制 |
| --- | --- | --- |
| PostgreSQL | `BUSINESS_POSTGRES_PORT=5433`、`SUPERMAP_POSTGRESQL_PORT=5434` | [SDX+ 隔离](#reserved-policy保留规则) |
| MinIO | `BUSINESS_MINIO_API_PORT=9002`、`BUSINESS_MINIO_CONSOLE_PORT=9003` | 与 System 分开 |
| Redis | 6380 | 独立实例，容器 6379，仅 DB 0 |
| RustFS | `RUSTFS_API_PORT=9004`、`RUSTFS_CONSOLE_PORT=9005` | 容器 9000、9001，仅回环 |
| Neo4j | `NEO4J_HTTP_PORT=7474`、`NEO4J_BOLT_PORT=7687` | Browser、Bolt |
| Spark Master | `SPARK_MASTER_PORT=7077`、`SPARK_MASTER_UI=18088` | 计算、管理 |
| Polaris | `POLARIS_PORT=18181` | 可选 Iceberg REST Catalog，容器 8181，回环 |
| TiDB | `TIDB_PORT=4000` | SQL |
| Elasticsearch | 9200 | 仅回环，容器 9200，T2 用 Docker 独占随机回环端口 |
| 瀚高 V4.5 | `HIGHGO_PORT=5866` | 容器 5866，独立 `highgo`，仅回环 |

- StarRocks（独立 profile；运行验收范围见 Business README）：SQL `9031:9030`、FE HTTP `8031:8030`、BE HTTP `8041:8040`，独立 `starrocks` profile，仅绑定 `127.0.0.1`，不进入 `-all`。
- Trino（独立 `-trino`，不进入 `-all`）：协调器容器 HTTPS 端口为 `8443`，宿主端口取自部署批准文件 `coordinator.json` 的本机 HTTPS endpoint，仅绑定 `127.0.0.1`。必须显式指定端口，冲突直接失败。容器内 HTTP 端口用于单节点发现。

常规首选值配在 `business/.env`。KingbaseES 与 DM8 技术夹具只在调用独立 profile 时从当前 shell 取表列变量，不入该文件。

`business/scripts/start.sh` 经 `business/scripts/ports.sh` 对 PostgreSQL、MySQL、MinIO、Elasticsearch 和 Redis 首次避让监听冲突，成功后把 Compose 映射存入未纳管的 `business/.business-state/ports.env`。本工作区运行容器以实际映射为准，后续沿用固定端口，冲突先释放。其余显式端口冲突失败，不漂移。

本机原生登记 `127.0.0.1` 与实际宿主端口。同网容器登记 `business-*` 服务名与内部端口。搬迁同一引擎先用标准入口启动，再由有权用户在 System 编辑页确认更新，保 `engine_id` 与引用。不同引擎须新建并显式迁移绑定。

Business 本地网络由启动脚本创建为显式网段的 Docker bridge，并保留为外部网络 `business_business-network`；普通服务继续通过 Docker 服务名互访，不登记容器 IP。OceanBase 单节点会把自身内网 IP 写入持久化集群数据，因此启动脚本从只读的 OBD 集群配置读取既有 IP，在容器启动前把该 IP 重新分配给 OceanBase；首次部署成功后也固定其实际 IP。网段记录在忽略版本控制的 `business/.business-state/network.env`。若旧网段不可恢复、地址不在网段内或已被其他容器占用，启动必须在接触 OceanBase 数据前失败，不重新初始化旧库，也不改写 System 的 `engine_id`。笔记本局域网 IP 变化不影响本机回环地址与 Docker 服务名。

OceanBase 的数据卷只保存持久数据与集群配置；`/root/ob/observer/run` 由容器 tmpfs 承载 PID 和 Unix socket 等运行时文件，容器重建时清空，避免旧 PID 阻止 Observer 启动。

## Reserved Policy（保留规则）

Ontology 的 API 走 Gateway `/api/v1/ontology`，前端经 Nginx `/ontology/`，Console 入口 `/ontology/ontologies`。见[端口表](#端口分配)与[独立浏览器端口](#确定性浏览器测试)。

- System 与 Business 不得互占 MinIO 首选端口，PostgreSQL 分开。首选值、首次避让与固定端口冲突分别见 [System](#system-addp-基础设施) 与 [Business](#business-业务库)。
- SuperMap SDX+ for PostgreSQL 专库禁装 PostGIS，不能与 5433 的 SDX+ for PostGIS 工作区共卷。
- 两套 Kafka 必须独立，仅 Business Kafka 可注册为 System Engine。

## 快速校验

从仓库根目录运行标准入口：

```bash
make ports-validate
```

当前实现为 [ports-validate.sh](../../scripts/utils/ports-validate.sh)，覆盖范围如下：

| 读取范围 | 实际行为 |
| --- | --- |
| Business PostgreSQL、MySQL、MinIO API／Console | 存在时加载 `business/.env`，未设变量沿用继承环境或脚本缺省值；读取 `business/.business-state/ports.env` 固定值，并查询指定容器的首个 TCP 宿主机映射。 |
| System／Infra | 先查询当前工作区指定容器的 `docker port` 实际映射并写入 `.dev-state/ports.env`，再供启动和诊断脚本复用；根 `.env` 仅提供容器首次创建时的首选值。这不是全量模块／Runtime 端口检查。 |
| 末尾容器列表 | `docker ps` 仅筛选名称含 `minio` 或 `postgres` 的记录；输出标题中的 Runtime 不表示已枚举全部 Runtime。 |

脚本明确标记策略不一致的条件只有两类：Business 固定值和实际映射均非空且不相等；或 Business MinIO API／Console 的首选值使用 `19000`、`19001`。这些条件最终使脚本非零退出，`make` 传播失败；其他读取或 Shell 执行错误也可能提前非零退出，不能一概解释为端口占用。

缺容器、无映射或部分 Docker 查询失败会归入 `actual=not running`／`(none)`，入口仍可能以零退出。`Policy OK` 只表示本次未标记上述违规，不证明 Docker 查询成功、宿主机端口无占用、Compose 归属、健康、引擎注册或业务就绪。

实际 Infra 状态用标准 `bash scripts/infra/status.sh` 核对；开发进程端口另取启动输出和 `.dev-state/ports.env`。公开入口、认证与业务结果仍按[部署与验收边界](#前端-docker-端口规则)独立验证。

## 使用建议

- Business 的准备与启动见 [Business 快速开始](../../business/README.md#快速开始)；ADDP Infra 与应用启动见[部署指南](../guide/addp部署和开发步骤.md#快速开始)。
- [Business 注册地址](#business-业务库)以调用方网络为准。`addp-network` 与 `business_business-network` 同机不保证互通。原生批量登记见 [register-business.sh 说明](../../scripts/utils/README.md#register-businesssh)。

System 连接测试只验证发起方在当时配置下的连接结果；其他 Owner／Runtime 的访问路径仍须按实际部署验证，不能替代[跨模块与发布验收](addp测试与验收规范.md#二测试分层)。

### 端口分配

**ADDP 系统服务**:

模块沿用[开发与部署规则](#端口分配规则)。Infra 独立映射，根 Compose 通过 Nginx 发布[两个入口](#前端-docker-端口规则)。

| 服务 | 开发首选端口 | 容器内端口 | 说明 |
| --- | --- | --- |
| Nginx Gateway | 80 | 80 | 统一入口 (推荐) |
| Console Frontend | 5170 | 80 | 经 Nginx 路径访问 |
| Gateway | 8000 | 8000 | API Gateway (后端路由) |
| Gateway 服务调用监听 | 8046 | 8046 | 开发用 `GATEWAY_PUBLISHED_PORT`，Compose 仅容器网络可达 |
| Nginx 服务调用入口 | — | 8046 | Compose 宿主机映射 `NGINX_PUBLISHED_PORT`，默认回环 8046 |

以下各模块 Backend 的开发首选与容器监听相同，有独立 Frontend 的模块前端容器统一监听 80，部署经 Nginx 路径访问。

| 模块 | Backend | Frontend 开发首选 | 职责 |
| --- | --- | --- |
| System | 8180 | 5173 | 认证、用户、日志 |
| Manager | 8081 | 5174 | 数据源、文件 |
| Meta | 8082 | 5175 | 元数据、血缘 |
| Transfer | 8083 | 5176 | 数据同步任务 |
| Orchestrator | 8084 | 5177 | 工作流编排 |
| Develop | 8185 | 5178 | 开发工具 |
| Service | 8086 | 5180 | 数据服务、OGC 标准服务 |
| Monitor | 8100 | 5179 | 执行监控、统计分析 |
| Standard | 8110 | 5181 | 数据标准管理（业务域、术语、数据元、码值集） |
| Model | 8181 | 5182 | 数据建模（业务实体、逻辑表、数仓分层） |
| Quality | 8182 | 5183 | 数据质量检查、评分（质量规则执行层） |
| Asset | 8183 | 5184 | 数据资产管理（编目、申请、授权） |
| Portal | 8184 | 5185 | 数据消费者门户 BFF |
| Copilot | 8087 | — | AI 助手 (查询/工作流/Notebook 生成) |
| Agent | 8190 | 5186 | Agent AI 对话助手后端 |
| Graph | 8186 | 5187 | 知识图谱本体建模、图谱管理 |
| Inference | 8191 | 5188 | 统一 AI 推理控制面与数据面 |
| Catalog | 8192 | 5189 | 企业资源目录身份、业务语义关联、责任和搜索 |
| Workbench | 8193 | 5190 | 已发布服务消费、动态查询和数据应用创作 |
| Security | 8194 | 5191 | 数据安全分类分级、敏感发现、资源评估、保护策略和投影 |
| Ontology | 8195 | 5192 | 原生领域本体、修订与投影运行时 |
| Knowledge | 8196 | 5193 | 知识库管理及文档检索 |
| OneMap | — | 5194 | 一张图空间数据消费应用 |

| Runtime 或设施 | 开发首选端口 | 容器内端口 | 说明 |
| --- | --- | --- | --- |
| Math Workflow Engine  | 8089     | 8089        | 数学计算工作流参考实现（手动注册） |
| Jupyter API Server    | 8097     | 8097        | Jupyter 执行引擎 API       |
| Spark Workflow Engine | 8098     | 8098        | Spark 分布式工作流引擎     |
| GeoPython Workflow     | 8099     | 8099        | 空间计算引擎 (Python)      |
| Model3D Workflow Engine    | 8101     | 8101        | 三维模型转换工作流引擎     |
| PointCloud Workflow Engine | 8102     | 8102        | 点云处理工作流引擎         |
| SuperMap Workflow Engine   | 8103     | 8103        | 超图 iObjects C++ 空间计算工作流引擎 |
| DuckDB Query Runtime       | 8104     | 8104        | 联邦只读查询计算引擎       |
| Document Workflow Engine   | 8105     | 8105        | 文档转换工作流引擎         |
| AI Workflow Engine         | 8106     | —           | 可选原生宿主，开发启停使用 AI_WORKFLOW_PORT，独立部署使用 PORT |
| Raster Mosaic Runtime     | 8291     | 8291        | Manager 栅格镶嵌渲染；容器值为镜像声明 |
| PostgreSQL (System)   | 15432    | 5432 | ADDP 系统元数据            |
| Redis                 | 16379    | 6379 | 缓存、事件和分布式锁       |
| FalkorDB              | 16479    | 6379        | Ontology Infra，仅绑定回环，不注册为业务 Engine |
| Business FalkorDB     | 6381     | 6379        | 独立业务图副本，仅绑定回环；由 System Engine 登记 |
| MinIO System API      | 19000    | 9000 | 系统文件存储               |
| MinIO System Console  | 19001    | 9001 | 系统 MinIO Web UI          |
| Meilisearch           | 17700    | 7700 | 全文检索引擎               |
| Infra Kafka           | 19092    | 9092        | 内部 CDC 总线；不注册为 System Engine |
| Kafka Connect REST    | 18083    | 8083        | Transfer capture supervisor 内部控制面，宿主机只绑定回环，不经 Gateway 暴露 |
| Kafka Connect Jolokia | 18778 | 8778 | 任务级只读捕获指标，仅绑定回环；实际映射沿标准 Infra 查询，不经 Gateway |
| Business Kafka | `BUSINESS_KAFKA_PORT=29092` | 9092 | 业务 Topic；以 `engine_type=kafka` 注册为 System Engine |
| Business Oracle | 15210 | 1521 | Oracle Free（`FREEPDB1`）普通表与 Oracle Spatial 测试源；以 `engine_type=oracle` 注册为 System Engine |
| Business OceanBase | `OCEANBASE_PORT=2881` | 2881 | OceanBase CE MySQL 模式测试源；以 `engine_type=oceanbase` 注册为 System Engine |
| Business openGauss | `OPENGAUSS_PORT=5435` | 5432 | openGauss 6.0.6 PG 兼容模式测试源；以 `engine_type=opengauss` 注册为 System Engine |
| Business GaussDB | `GAUSSDB_PORT=5437` | 5432 | 官方开发者版10.0独立 `gaussdb` profile，仅回环、持久卷、不入 `-all`；正式插件和平台接入另行验收 |
| Business KingbaseES | `KINGBASE_PORT=5436` | 54321 | KingbaseES V9R1C10 PG 模式 owner-managed disposable 测试源；以 `engine_type=kingbase` 注册为 System Engine |
| Business 达梦 DM8 | `DAMENG_PORT=5236` | 5236 | ARM64 官方介质 disposable 数据库；以 `engine_type=dameng` 注册为 System Engine |

## 端口分配规则

[标准开发端口解析](../../scripts/dev/ports.sh)按[端口分配](#端口分配)和根 `.env` 取首选。Infra 就绪后 `scripts/dev/start.sh` 检查监听，本工作区在运行服务沿用原端口，其他占用则避让。结果注入进程、Gateway URL、Console 代理、iframe、CORS 和 Vite HMR，以启动输出和未纳管的 `.dev-state/ports.env` 为准，不回写根配置。Infra 容器的实际映射同样写入该状态文件，避免已有容器仍使用动态宿主端口时回退到根 `.env` 的首选值。全量启动或局部换载时，开发端口解析只替换开发清单内的键，保留 Infra 已写入的核心及可选观测端口，整份文件原子更新。

### 后端端口规则

Gateway、Backend 与引擎／Runtime 均按上述规则核实际监听。

模块与 Runtime 的启停范围、Math 手动注册和 Manager 附属 Raster Mosaic 的归属见[模块选择与 Runtime 联调](../../scripts/docs/模块选择启动指南.md#显式选择-runtime-联调)；容器内固定端口、宿主机映射及公开入口见[部署端口规则](#前端-docker-端口规则)。端口声明不代表进程已启动、引擎已注册或业务验收通过。

### 前端开发端口规则

Console 与各模块 Frontend 按[开发规则](#端口分配规则)取值。页面路径见[公开路由规范](addp前端路由与可恢复状态规范.md#二公开路由事实源)，部署另按[前端 Docker 端口规则](#前端-docker-端口规则)。

### 前端 Docker 端口规则

容器内部端口以[端口分配](#端口分配)和各镜像配置为准；宿主机发布与公开访问入口按部署方式区分：

| 部署方式 | 宿主机端口 | 公开访问入口 |
| --- | --- | --- |
| 根 `docker-compose.yml`（`addp-platform`） | 仅 Nginx 发布平台 `${NGINX_BIND_HOST:-0.0.0.0}:${NGINX_PORT:-80}:80` 和服务调用 `${NGINX_PUBLISHED_BIND_HOST:-127.0.0.1}:${NGINX_PUBLISHED_PORT:-8046}:8046`。Console、模块前后端、Gateway、内置 Runtime 不另发布。 | Console、模块页面与平台 API 使用 `ADDP_PUBLIC_ORIGIN`，已发布服务协议与注册服务代理使用 `ADDP_PUBLISHED_SERVICE_ORIGIN`。 |
| 模块单独部署 | 宿主机映射由该部署显式配置，不能从开发首选端口或镜像内部监听端口推断。 | 使用该部署实际可达的 origin 与正式模块路径；standalone 模式不意味着根 Compose 会另外发布模块端口。 |

部署端口冲突必须失败，不沿用[前端开发端口](#前端开发端口规则)的避让策略。

监听范围不决定公开 origin。平台默认 `http://localhost:${NGINX_PORT:-80}`，System 的 `PUBLIC_API_URL`、`CONSOLE_URL` 和 Monitor 告警链接均取平台 origin。域名、HTTPS 或上级反向代理须显式设用户实际访问的 `ADDP_PUBLIC_ORIGIN`。Console、iframe 与 standalone 同源及路径见[公开路由规范](addp前端路由与可恢复状态规范.md#二公开路由事实源)。映射不证明公开入口可用。

## Standard 和 Model 模块配置要求

两模块开发端口不能冲突，Vite 未获变量时用[表内首选](#端口分配)。Gateway 须配置路由。根 Compose 不单独发布模块前后端，见[部署方式与公开入口](#前端-docker-端口规则)。

### Standard 模块（数据标准管理）

`STANDARD_BACKEND_PORT`（[Backend](../../standard/backend/internal/config/config.go)）与 `STANDARD_FE_PORT`（[Vite](../../standard/frontend/vite.config.js)），部署见[根 Compose](../../docker-compose.yml)。

### Model 模块（数据建模）

`MODEL_BACKEND_PORT`（[Backend](../../model/backend/internal/config/config.go)）与 `MODEL_FE_PORT`（[Vite](../../model/frontend/vite.config.js)），部署见[根 Compose](../../docker-compose.yml)。

## 运行日志基础设施

日志查询代理内部端口 3100、本地宿主首选 13100（`LOKI_PORT`）；Alloy 内部和宿主首选 12345（`ALLOY_PORT`）。两者宿主机仅绑定回环地址，真实映射由标准 Infra 入口解析。Loki 存储端点只位于专用内部网络，不映射宿主端口。

## 内部回调与指标监听

Develop 的 Trino 协调器回调使用进程内的可选 HTTPS 监听。部署者用 `DEVELOP_TRINO_CALLBACK_LISTEN` 指定内部 IP 与端口，默认关闭，无固定端口或冲突避让。`DEVELOP_TRINO_CALLBACK_TLS_DIR` 指向部署证书目录，含 server.crt、server.key、client-ca.crt。监听仅接受 `POST /v1/trino/allow/{deployment_sha256}`。Business 镜像在启动时把经过核验的来源清单摘要追加到回调基址；Develop 验证专用 CA、协调器证书指纹及本次执行的部署摘要。该监听通过内部网络访问。

Gateway 指标控制面 mTLS 入口通过 `GATEWAY_METRICS_CONTROL_LISTEN` 显式指定 IP:端口，不设置默认端口、不自动避让。本机使用回环监听，Kubernetes 使用内部 Service 与网络策略管理可达性；名称和 TLS 目录由部署输入提供。Docker Desktop 来源采用明确 Mac 发布 IP:端口，仍要求 Monitor 和中心同时可达，不自动选择端口。稳定本地访问使用显式回环发布端口和 ADDP_METRICS_DESKTOP_LOOPBACK_PORTS 的同端口宿主通道转换：最多 64 个不重复规范端口，以逗号分隔，不含空项或空格；只转换列表内的精确回环端点。Go 来源显式追加各自采集端口，不自动分配端口或建立第二个目标。

Go 自身进程指标监听端口由 `ADDP_PROCESS_METRICS_DEPLOYMENTS` 为每个模块/role 显式声明；不占用业务 HTTP 端口、不经 Gateway 暴露、没有隐式默认或冲突避让。监听只接受具体本机 IP 与非零端口；部署负责 Monitor/中心可达性和来源证书 SAN。容器内部和宿主发布地址分别由该部署明确决定，不按节点关系推断。

## 本机 SuperMap iServer

本机 iServer 属于 `addp-runtimes` 的可选服务。其管理与上游服务使用容器内 `8090`，通过本机 Compose 覆盖配置绑定至宿主回环 `127.0.0.1:${ISERVER_PORT:-18091}`，供原生开发的 Service 访问。地图调用者使用已发布服务网关的 WMS 地址。[本机端口配置](../../scripts/dev/docker-compose.iserver.yml)

## 本机 GeoServer

GeoServer 是 `addp-runtimes` 的可选服务，容器内端口为 `8080`。本机使用 Compose 覆盖配置绑定至宿主回环 `127.0.0.1:${GEOSERVER_PORT:-18092}`。该端口供引擎管理与 Service 后端访问，地图调用者使用统一网关的 WMS 地址。[本机端口配置](../../scripts/dev/docker-compose.geoserver.yml)

受管 MapServer 是 `addp-runtimes` 的可选服务，容器内端口为 `8080`。本机覆盖配置仅绑定 `127.0.0.1:${ADDP_MAPSERVER_PORT:-18093}`，供 System 连接探测与 Service 访问。地图调用者使用统一网关的 WMS 地址。[本机端口配置](../../scripts/dev/docker-compose.mapserver.yml)

## 确定性浏览器测试

T3 Vite 夹具不占用模块开发端口，也不使用固定的 41xx 端口表。共享浏览器启动器为每轮申请临时回环端口并持有端口租约，统一注入 Console 代理、模块重定向和测试地址；实际绑定冲突直接失败，不复用占用者。退出后释放当轮租约与运行资源。Online T4 的显式部署端口保持其独立约束。

## 可选 HTTP 追踪端口

显式选择追踪时，Infra 将共享 Alloy 的 OTLP HTTPS `4318` 发布到回环首选 `TRACE_OTLP_PORT=14318`，只读 mTLS 查询代理 `8443` 发布到回环首选 `TRACE_QUERY_PORT=14320`。实际本地映射由标准 Infra 端口解析/归属校验决定；未选追踪时不占用这两个端口，不因遗留值要求证书或 Secret。Tempo 的 HTTP `3200` 与 OTLP `4318` 仅在私有 trace-backend 网络，不另发布宿主机端口。生产跨节点接入需部署者明确端点、证书及网络约束，本批不宣称跨节点或 HA 已验。

## 双 Spark 集群临时端口

`hdfs-spark-consumer-flow` 手工 Hosted T4 只在独占 Linux Runner 临时建立双 Spark 集群：A 的 Master RPC／Master UI／Worker UI 为回环 `7077/18080/18081`，B 为回环 `7078/18082/18084`。第二套端口不属于日常 Business 或 ADDP 服务，不使用已分配给 Kafka Connect 的 `18083`；启动前全部检查冲突，退出销毁本轮两套容器及数据。
