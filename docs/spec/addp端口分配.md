# Port Allocation (ADDP)

统一定义 ADDP 系统库与业务库的容器端口。下列 System 宿主机端口是本地开发首选值；容器内部端口保持固定。

## System (ADDP 基础设施)

- PostgreSQL: `15432`
- Redis: `16379`
- FalkorDB: `16479`（仅绑定 `127.0.0.1`；Ontology 私有 Infra，不注册为业务 Engine）
- MinIO API: `19000`
- MinIO Console: `19001`
- Meilisearch: `17700`
- Infra Kafka bootstrap: `19092`
- Kafka Connect REST: `18083`
- 辅助 macOS CI disposable MySQL: `13306`（仅 `make local-ci` 运行期间占用）
- 辅助 macOS CI disposable OceanBase: `12881`（仅 `make local-ci` 运行期间占用）

PostgreSQL、Redis、FalkorDB、MinIO、Meilisearch、Infra Kafka 和 Kafka Connect 由 `docker-compose.infra.yml` 管理。本地 `scripts/infra/up.sh` 优先使用根 `.env` 中的宿主机端口；若被其他进程占用，自动选取空闲端口，并在输出中报告。已经运行的本工作区容器保持现有映射，重启不随意换端口。开发进程从 Compose 查询实际映射，再构造数据库、缓存、存储、搜索和 Kafka 地址；容器间继续使用固定的服务名和内部端口。端口监听本身不能作为 ADDP 容器就绪或所有权的证据，必须核对 Compose 项目和健康状态。

新会话或本地门禁开始前运行 `bash scripts/infra/status.sh` 查询当前映射。运行事实保存在 Docker Compose 容器映射中，根 `.env` 只记录首选值，不写回动态结果，也不另建一份 Infra 端口状态文件。测试 DSN 必须显式指向核实后的 ADDP PostgreSQL 宿主机端口及允许的测试 database；本地门禁不得在未提供端口时自行回退到 `15432`。CI 独占 PostgreSQL Service 的显式端口不受本地端口改选影响。

Infra 宿主机绑定地址由根部署输入 `INFRA_BIND_HOST` 指定，Compose 和根环境示例的缺省为 `0.0.0.0`；Hosted Online 标准入口显式覆盖为 `127.0.0.1`。FalkorDB 始终只绑定回环。该地址只影响宿主机发布，不改变容器网络中的服务名或端口。

Business MinIO 的 API／Console 由其独立部署输入 `MINIO_BIND_HOST` 控制，Business Compose 和环境示例的缺省同为 `0.0.0.0`，不继承 `INFRA_BIND_HOST`。仅回环发布须由相应部署或隔离 Fixture 显式设置并核对实际绑定；例如 [Compose 单入口场景](testing/scenarios/部署与执行恢复.md#compose-public-origin)为 Business MinIO 指定回环地址，并核验两个端口的配置与容器 `HostIp`。该场景的声明和检查要求不代表所有 Hosted 场景均已覆盖，也不是个人当前环境的运行事实。

自动选端口只适用于本地基础设施宿主机映射。生产部署与 `addp-online` 专用 Runner 按其显式环境配置运行。Docker 最终绑定仍可能遇到检查后的并发抢占；启动失败时报告实际冲突，不连接占用该端口的其他服务。

开发生命周期判定 Runtime 端口归属时必须核对 Compose 标签和工作区。bridge 模式核对 Docker 发布端口；Hosted 宿主网络模式核对实际网络模式、回环监听配置、容器声明端口，以及监听进程是否为容器主进程或其子进程。Hosted Runner 通过 `sudo -n lsof` 读取不同容器 UID 的监听进程；查询失败不能认定归属。不得因容器存在或端口已监听就认定归属，后续模块启动也不得把本轮宿主网络 Runtime 误判为外部服务。

核心容器按生命周期分别组织：`addp-infra` 管理平台基础设施，`business` 管理独立业务数据引擎，`addp-platform` 管理 System、其他业务模块、Gateway、Console、模块 Frontend 和 Nginx，`addp-runtimes` 管理 ADDP 部署的计算、Notebook 和可选服务引擎运行时。业务模块不按单个模块拆 Compose project；Runtime 可独立启停，不作为业务模块的启动依赖。`addp-platform` 使用根 `docker-compose.yml`，`addp-runtimes` 使用根 `docker-compose.runtimes.yml`；平台与计算、Notebook 服务通过 Infra 声明的 `addp-network`，使用稳定服务名与固定容器端口通信。Compose project 用于容器生命周期与 Docker Desktop 分组，不改变 System 的模块注册或 Engine Instance 身份。项目归属及网络边界见[Infra 部署与项目隔离](../../scripts/infra/docs/部署与项目隔离.md#docker-compose-项目)。

主机、Infra 和 Business 的采集来源另由共享 `addp-metrics-sources` 项目组织，统一入口按作用域与类型选择来源；来源与被监控数据库的生命周期分别核验。分组不改变账号、证书、私有卷和网络归属，精确操作及清理边界统一见[采集项目与来源隔离](addp平台运行观测规范.md#采集项目与来源隔离)。项目或容器状态不代表实际采样和业务访问已验收。

`addp-platform` 通过 Nginx 分别发布平台入口 `${NGINX_BIND_HOST:-0.0.0.0}:${NGINX_PORT:-80}:80` 和服务调用入口 `${NGINX_PUBLISHED_BIND_HOST:-127.0.0.1}:${NGINX_PUBLISHED_PORT:-8046}:8046`；Console、模块 Frontend、Gateway、Backend 和内置 Runtime 不单独发布宿主机端口。Nginx 按路径转发前端与 `/api/`，Gateway 从 System 的 Backend 实例注册事实发现业务路由；Frontend 端口不注册到 System。宿主机入口端口由部署配置明确指定，冲突时启动失败，不在生产环境自动漂移。容器部署的对外 origin 由 `ADDP_PUBLIC_ORIGIN` 指定；未设置时按 `http://localhost:${NGINX_PORT:-80}` 构造，System 的 `PUBLIC_API_URL`、`CONSOLE_URL` 和 Monitor 的告警链接均使用此 origin。经域名、TLS 或上级反向代理发布时必须显式指定用户实际访问的 origin。模块 standalone 模式仍可单独部署，但不通过根 Compose 再发布一组固定的宿主机端口。

本地开发的 Gateway、各模块 Backend/Frontend 与工作流 Runtime 同样以本表开发端口为首选值。`scripts/dev/start.sh` 在 Infra 就绪后统一检查监听者；首选端口被其他服务占用时选取空闲端口，将最终端口注入模块进程、Gateway URL、Console 代理、iframe 地址、CORS 来源及 Vite HMR。运行中的本工作区服务沿用原端口；解析结果保存在忽略版本控制的 `.dev-state/ports.env`，仅作为本地运行状态，不改写根 `.env`。显式 `addp-online` Runner 仍使用配置端口并在冲突时失败。端口检查与监听之间仍可能出现并发抢占，实际绑定失败必须明确报错。

Document、PointCloud 和 GeoPython 原生开发直接监听回环地址和已分配端口，按 PID 与监听归属管理，通过宿主机回环访问 System 与对象存储，不改写为 Docker host gateway。Hosted Manager 的 Document 与 PointCloud 同样使用原生进程；GeoPython 的 Hosted 产品容器独立使用宿主网络和回环地址。两套 MinIO 的宿主绑定分别按上述部署输入与实际映射核对，不能由原生进程使用回环访问地址推断服务仅回环发布；源数据和平台内部产物的存储域保持独立。`addp-runtimes` Compose 产品部署继续使用 Docker 服务名和固定容器端口。SuperMap Runtime 不自注册，需要按相应部署模式的实际可达地址登记。

Spark Workflow 本地开发使用原生进程，HTTP 以 `WORKFLOW_BIND_HOST=127.0.0.1` 监听实际 `SPARK_WORKFLOW_PORT`；端口归属通过 `.dev-pids/spark-workflow-engine.pid` 与实际监听进程核对。Driver RPC 和 BlockManager 动态端口在宿主机原生监听。macOS 以 `host.docker.internal` 公布 Driver 地址，并在本机 `/etc/hosts` 配置该名为 `127.0.0.1`；Docker Worker 使用内置宿主网关解析。无需 Docker Desktop host networking。Hosted 产品验收独立使用容器宿主网络，不由开发入口启动 Spark 镜像。

已确认的 Spark 联邦查询扩展复用上述内置 Runtime HTTP 服务与标准生命周期，不新增 `spark-query` 服务或 HTTP 端口。用户登记的 Business Spark 集群使用 Standalone Master 计算端点（默认7077），不能用 Runtime HTTP 端口替换；日常 Business 部署不再启动或发布 Thrift 11000接口，也不再创建固定 SQL 视图。查询适配完成前不据此声明查询入口已可用。

`13306` 和 `12881` 由 `scripts/test/docker-compose.local-macos-ci.yml` 中的固定 digest MySQL 8 与 OceanBase CE 4.4.2 LTS 使用，不属于 System 或 Business 长期基础设施。两个服务都无数据卷，只绑定 `127.0.0.1`，在本地巡检的确定性门禁和编译开始前完成健康检查，并在巡检的统一退出清理中删除。

可选 Prometheus 中心宿主首选 `19090`，固定只发布回环，容器内 `9090`，通过 `https://prometheus:9090` 访问并强制 mTLS。只有 `ADDP_OBSERVABILITY_METRICS_ENABLED=true` 时解析该端口；本地沿用当前工作区实际映射或首次避让，Hosted 显式端口冲突失败。中心 Ready 与业务资源目标覆盖分别报告。

独立 Linux node_exporter 使用 host 网络；`ADDP_NODE_METRICS_LISTEN` 必须由节点部署方明确给出本机 IP:端口，无默认生产监听和自动避让，冲突时失败。其地址必须同时落入 Monitor 明确配置的 CIDR/端口允许集合，服务器证书包含发现使用的 IP SAN；部署入口不自动放行防火墙。T2 仅在独占 bridge 中使用容器 `9100`，映射随机回环端口，不与生产监听形成第二套端口事实。

PostgreSQL 固定指标来源的 SQL Exporter 仅监听来源网络命名空间的 `127.0.0.1:9399`，受控 mTLS 入口使用同命名空间 `9443`；两者由 `scripts/infra/postgres-metrics.yml` 组织。可选生命周期要求 `ADDP_POSTGRES_METRICS_LISTEN` 显式指定本机 IP 与非零宿主端口，不设默认或冲突避让；T2 使用当次临时回环端口。采集地址为此端口的 HTTPS `/metrics`，不能将私有 HTTP 端口直接作为采集端点。Docker Desktop 回环发布沿既有唯一宿主通道声明，不修改 TLS 名称或主机归属。

## Business (业务库)

FTP 独立 `-ftp` profile（不加入 `-all`）保留控制端口 `127.0.0.1:2121` 和被动端口 `127.0.0.1:50000–50009`。端口冲突明确失败；被动数据端口的容器值与宿主值必须一致，不通过随机外部映射破坏协议。使用被动模式，客户端以控制连接对端为数据连接地址，不依赖笔记本局域网 IP。隔离 T2 使用独占资源与单独分配且内外一致的被动端口范围，不占用个人服务端口。


本机 Docker Desktop 的 Doris all-in-one 使用 FE MySQL `9030`、FE HTTP `8030`，以及 BE HTTP `8040`、heartbeat `9050`、RPC `9060`、brpc `8060`；全部仅绑定 `127.0.0.1`。FE 两个宿主端口继续由 `DORIS_FE_PORT`、`DORIS_FE_HTTP_PORT` 显式配置，BE 四个端口必须与容器内部一致，冲突失败，不自动漂移。BE 对外公布稳定主机名 `host.docker.internal`；宿主机须将其解析为 `127.0.0.1`，仅 Doris 容器将该名解析到自身的 `127.0.0.1`，满足 BE 本机地址校验；其他 Docker 容器使用 Docker Desktop 的宿主网关解析。已有单 BE 从回环地址通过原生 `MODIFY BACKEND ... HOSTNAME` 迁移，保留 Backend ID 和数据卷，不删除后重新登记。启动及健康检查必须确认 FE 可查询、唯一 BE 的公布地址正确且 Alive；仅 FE 端口可连接不代表写入就绪。其他 Doris 部署由部署方提供 Driver、Executor 和 FE 均可达的地址与端口。

HDFS Simple 本机 Docker Desktop 实验实例通过 `business/scripts/start.sh -hdfs` 启动：NameNode WebHDFS 首选 `9870`，原生 RPC 首选 `8020`；DataNode 数据传输 `9866` 和 HTTP `9864`。四个宿主端口均只绑定 `127.0.0.1`；DataNode 公布稳定主机名 `host.docker.internal`，宿主机须配置 `127.0.0.1 host.docker.internal`，容器使用 Docker Desktop 内置解析。启动入口先验证本机映射，不检测或保存笔记本局域网 IP。DataNode 两个端口在容器内外必须一致，不能仅发布 NameNode。四个端口由 `business/.env` 显式配置，冲突失败。System 登记 `webhdfs_endpoint=http://127.0.0.1:<实际 Web 端口>`、`rpc_uri=hdfs://host.docker.internal:<实际 RPC 端口>`、`root_path=/addp`、`authentication=simple`、`user=addp_business_reader`，换网无需修改连接。其他部署由部署方提供实际可达地址；T2 的独占集群没有宿主端口，Go 测试与 Spark Driver 在同一门禁网络内运行，不复用个人 Business 集群。

- Redis: `6380`（容器端口 `6379`，独立 Business 实例，只开放 DB 0）
- PostgreSQL: `5433`
- Oracle Free: `15210`（容器端口 `1521`，service name `FREEPDB1`）
- SuperMap SDX+ for PostgreSQL 专用 PostgreSQL: `5434`
- MinIO API: `9002`
- MinIO Console: `9003`
- RustFS API: `9004`（容器 `9000`，仅回环，`RUSTFS_API_PORT` 显式配置，冲突失败）
- RustFS Console: `9005`（容器 `9001`，仅回环，`RUSTFS_CONSOLE_PORT` 显式配置，冲突失败）
- Neo4j Browser: `7474`
- Neo4j Bolt: `7687`
- Spark Master: `7077`
- Spark Master UI: `18088`
- Business Kafka bootstrap: `29092`
- OceanBase SQL: `2881`
- TiDB SQL: `4000`
- openGauss SQL: `5435`（容器端口 `5432`）
- StarRocks（独立 profile；运行验收范围见 Business README）：SQL `9031:9030`、FE HTTP `8031:8030`、BE HTTP `8041:8040`，独立 `starrocks` profile，仅绑定 `127.0.0.1`，不进入 `-all`。
- Trino（独立 `-trino`，不进入 `-all`）：协调器容器 HTTPS 端口为 `8443`，宿主端口取自部署批准文件 `coordinator.json` 的本机 HTTPS endpoint，仅绑定 `127.0.0.1`。必须显式指定端口，冲突直接失败。容器内 HTTP 端口用于单节点发现。
- GaussDB SQL: `5437`（容器端口 `5432`，独立 `gaussdb` profile，仅绑定 `127.0.0.1`，显式 `GAUSSDB_PORT`，冲突失败，不进入 `-all`）
- KingbaseES SQL: `5436`（容器端口 `54321`，仅 owner-managed disposable Business 样例）
- 瀚高 V4.5 SQL: `5866`（容器端口 `5866`，独立 `highgo` profile，仅绑定 `127.0.0.1`，配置归 Business `HIGHGO_PORT`）
- 达梦 DM8 SQL: `5236`（容器端口 `5236`，ARM64 官方介质 disposable 数据库，以 `engine_type=dameng` 登记）

来源：`business/docker-compose.yml`。常规 Business 服务可通过 `business/.env` 指定首选宿主机端口；KingbaseES 与 DM8 技术夹具不进入该文件，只分别接受调用独立 profile 时当前 shell 中的 `KINGBASE_PORT`、`DAMENG_PORT`。

本地 `business/scripts/start.sh` 对 Business PostgreSQL、MySQL、MinIO、Elasticsearch 和 Redis 的首次启动检查实际监听端口，首选值被占用时选择空闲宿主机端口。成功启动后把实际 Compose 映射保存到忽略版本控制的 `business/.business-state/ports.env`。再次启动和重启必须沿用该端口；已保存端口被其他服务占用时直接失败，不自动漂移已登记的 Engine Instance 物理端点。运行中的本工作区容器以实际 Compose 映射为准，容器内部端口始终不变。其他 Business 服务当前仍使用显式配置端口，冲突时不能视为已自动适配。

本机开发进程连接 Business Engine 时应登记 `127.0.0.1` 和该服务的实际宿主机端口；同一 Docker 网络内的 ADDP 进程应登记 `business-*` 服务名和固定内部端口。同一实际 Business Engine 搬迁到新宿主机端口时，有权限的用户在 System 引擎编辑页确认后更新地址，保留原 `engine_id` 和引用；不同实际引擎仍须创建新实例并显式迁移绑定。

Business 本地网络由启动脚本创建为显式网段的 Docker bridge，并保留为外部网络 `business_business-network`；普通服务继续通过 Docker 服务名互访，不登记容器 IP。OceanBase 单节点会把自身内网 IP 写入持久化集群数据，因此启动脚本从只读的 OBD 集群配置读取既有 IP，在容器启动前把该 IP 重新分配给 OceanBase；首次部署成功后也固定其实际 IP。网段记录在忽略版本控制的 `business/.business-state/network.env`。若旧网段不可恢复、地址不在网段内或已被其他容器占用，启动必须在接触 OceanBase 数据前失败，不重新初始化旧库，也不改写 System 的 `engine_id`。笔记本局域网 IP 变化不影响本机回环地址与 Docker 服务名。

OceanBase 的数据卷只保存持久数据与集群配置；`/root/ob/observer/run` 由容器 tmpfs 承载 PID 和 Unix socket 等运行时文件，容器重建时清空，避免旧 PID 阻止 Observer 启动。

```bash
BUSINESS_POSTGRES_PORT=5433
SUPERMAP_POSTGRESQL_PORT=5434
BUSINESS_MINIO_API_PORT=9002
BUSINESS_MINIO_CONSOLE_PORT=9003
NEO4J_HTTP_PORT=7474
NEO4J_BOLT_PORT=7687
SPARK_MASTER_PORT=7077
SPARK_MASTER_UI=18088
POLARIS_PORT=18181 # 可选 Business Iceberg REST Catalog，回环入口，容器端口 8181
BUSINESS_KAFKA_PORT=29092
OCEANBASE_PORT=2881
TIDB_PORT=4000
OPENGAUSS_PORT=5435
KINGBASE_PORT=5436
DAMENG_PORT=5236
```

## Reserved Policy（保留规则）

Ontology Backend 使用 `8195`（开发/容器内部一致），经 Gateway `/api/v1/ontology` 访问。Ontology Frontend 开发首选端口为 `5192`，根 Compose 内部监听 `80`，经 Nginx `/ontology/` 访问，不单独发布宿主机端口；Console 入口 `/ontology/ontologies`。确定性浏览器测试使用共享启动器分配的当轮独立回环端口，不复用开发服务。

- **System MinIO 首选 19000/19001**，Business 侧不得主动配置为这两个首选端口。
- **Business MinIO 首选 9002/9003**，System 侧不得占用这两个首选端口。
- System PostgreSQL 首选 15432；Business PostgreSQL 使用 5433。
- SuperMap SDX+ for PostgreSQL 专用实例使用 5434，且不得安装 PostGIS 或与 5433 的 SuperMap SDX+ for PostGIS 工作区共用数据卷。
- Infra Kafka 首选 19092；Business Kafka 使用 29092。两者必须是独立集群，Business Kafka 才能注册为 System Engine。

脚本约束：

- `scripts/infra/up.sh`：若首选端口被其他容器占用，选择空闲宿主机端口并报告；不得复用其他容器的服务。
- `business/scripts/start.sh`：Business MinIO 首选端口不得配置为 System MinIO 的 19000/19001；PostgreSQL、MySQL、MinIO 的首次端口冲突按上述本地规则解析，已持久化端口冲突则失败。

## 快速校验

从仓库根目录运行标准入口：

```bash
make ports-validate
```

当前实现为 [ports-validate.sh](../../scripts/utils/ports-validate.sh)，覆盖范围如下：

| 读取范围 | 实际行为 |
| --- | --- |
| Business PostgreSQL、MySQL、MinIO API／Console | 存在时加载 `business/.env`，未设变量沿用继承环境或脚本缺省值；读取 `business/.business-state/ports.env` 固定值，并查询指定容器的首个 TCP 宿主机映射。 |
| System／Infra | 展示脚本内置的参考首选值和指定容器的 `docker port` 查询结果；这不是全量模块／Runtime 端口检查，也不读取 `.dev-state/ports.env`。 |
| 末尾容器列表 | `docker ps` 仅筛选名称含 `minio` 或 `postgres` 的记录；输出标题中的 Runtime 不表示已枚举全部 Runtime。 |

脚本明确标记策略不一致的条件只有两类：Business 固定值和实际映射均非空且不相等；或 Business MinIO API／Console 的首选值使用 `19000`、`19001`。这些条件最终使脚本非零退出，`make` 传播失败；其他读取或 Shell 执行错误也可能提前非零退出，不能一概解释为端口占用。

缺容器、无映射或部分 Docker 查询失败会归入 `actual=not running`／`(none)`，入口仍可能以零退出。`Policy OK` 只表示本次未标记上述违规，不证明 Docker 查询成功、宿主机端口无占用、Compose 归属、健康、引擎注册或业务就绪。

实际 Infra 状态用标准 `bash scripts/infra/status.sh` 核对；开发进程端口另取启动输出和 `.dev-state/ports.env`。公开入口、认证与业务结果仍按[部署与验收边界](#前端-docker-端口规则)独立验证。

## 使用建议

- Business 的准备与启动见 [Business 快速开始](../../business/README.md#快速开始)；ADDP Infra 与应用启动见[部署指南](../guide/addp部署和开发步骤.md#快速开始)。
- 注册地址按 [Business 连接与端口规则](#business-业务库)选择，取决于实际发起连接的进程所在网络。根 Compose 使用 `addp-network`，Business 使用 `business_business-network`；只有连接方已具备对应网络可达性时才能使用 Business 容器服务名，同机运行不代表两套网络已互通。本机原生开发的批量注册入口见 [register-business.sh 说明](../../scripts/utils/README.md#register-businesssh)，容器部署应另按实际网络确认地址。
- 如遇 Business 已持久化端口被其他服务占用，先释放该端口；若同一实际引擎必须搬迁，先通过标准 Business 生命周期脚本启动，再由有权限的用户在 System 编辑页确认并更新其连接地址。

System 连接测试只验证发起方在当时配置下的连接结果；其他 Owner／Runtime 的访问路径仍须按实际部署验证，不能替代[跨模块与发布验收](addp测试与验收规范.md#二测试分层)。


### 端口分配

**ADDP 系统服务**:

开发端口是首选值，实际端口由开发启动脚本解析；容器内端口供 Docker 网络使用。根 Compose 通过 Nginx 发布[两个入口](#前端-docker-端口规则)，基础设施宿主机映射由 `docker-compose.infra.yml` 单独管理。

| 服务                  | 开发首选端口 | 容器内端口 | 说明                       |
| --------------------- | -------- | ----------- | -------------------------- |
| **Nginx Gateway**     | **80**   | **80**      | **统一入口 (推荐)**        |
| **Console Frontend**   | **5170** | 80 | **经 Nginx 路径访问** |
| Gateway               | 8000     | 8000        | API Gateway (后端路由)     |
| Gateway 服务调用监听       | 8046     | 8046        | 开发用 `GATEWAY_PUBLISHED_PORT`，Compose 仅容器网络可达 |
| Nginx 服务调用入口         | —        | 8046        | Compose 宿主机映射 `NGINX_PUBLISHED_PORT`，默认回环 8046 |
| System Backend        | 8180     | 8180        | 认证、用户、日志 |
| System Frontend       | 5173     | 80 | 经 Nginx 路径访问                   |
| Manager Backend       | 8081     | 8081        | 数据源、文件               |
| Manager Frontend      | 5174     | 80 | 经 Nginx 路径访问                   |
| Meta Backend          | 8082     | 8082        | 元数据、血缘               |
| Meta Frontend         | 5175     | 80 | 经 Nginx 路径访问                   |
| Transfer Backend      | 8083     | 8083        | 数据同步任务               |
| Transfer Frontend     | 5176     | 80 | 经 Nginx 路径访问                   |
| Orchestrator Backend  | 8084     | 8084        | 工作流编排                 |
| Orchestrator Frontend | 5177     | 80 | 经 Nginx 路径访问                   |
| Develop Backend       | 8185     | 8185        | 开发工具                   |
| Develop Frontend      | 5178     | 80 | 经 Nginx 路径访问                   |
| Service Backend       | 8086     | 8086        | 数据服务、OGC 标准服务     |
| Service Frontend      | 5180     | 80 | 经 Nginx 路径访问                   |
| Monitor Backend       | 8100     | 8100        | 执行监控、统计分析         |
| Monitor Frontend      | 5179     | 80 | 监控仪表盘                 |
| **Standard Backend**  | **8110** | **8110**    | **数据标准管理（业务域、术语、数据元、码值集）** |
| **Standard Frontend** | **5181** | 80 | **标准管理 UI**            |
| **Model Backend**     | **8181** | **8181**    | **数据建模（业务实体、逻辑表、数仓分层）** |
| **Model Frontend**    | **5182** | 80 | **建模 UI**                |
| **Quality Backend**   | **8182** | **8182**    | **数据质量检查、评分（质量规则执行层）** |
| **Quality Frontend**  | **5183** | 80 | **质量管理 UI**            |
| **Asset Backend**     | **8183** | **8183**    | **数据资产管理（编目、申请、授权）** |
| **Asset Frontend**    | **5184** | 80 | **资产管理 UI**            |
| **Portal Backend**    | **8184** | **8184**    | **数据消费者门户 BFF**      |
| **Portal Frontend**   | **5185** | 80 | **数据门户 UI**            |
| Copilot Backend       | 8087     | 8087        | AI 助手 (查询/工作流/Notebook 生成) |
| **Agent Backend**     | **8190** | **8190**    | **Agent AI 对话助手后端**  |
| **Agent Frontend**    | **5186** | 80 | **Agent 对话界面 UI**      |
| **Graph Backend**     | **8186** | **8186**    | **知识图谱本体建模、图谱管理** |
| **Graph Frontend**    | **5187** | 80 | **知识图谱 UI**            |
| **Inference Backend** | **8191** | **8191**    | **统一 AI 推理控制面与数据面** |
| **Inference Frontend** | **5188** | 80 | **Provider、模型和 Profile 管理 UI** |
| **Catalog Backend**   | **8192** | **8192**    | **企业资源目录身份、业务语义关联、责任和搜索** |
| **Catalog Frontend**  | **5189** | 80 | **企业资源目录管理 UI** |
| **Workbench Backend** | **8193** | **8193**    | **已发布服务消费、动态查询和数据应用创作** |
| **Workbench Frontend** | **5190** | 80 | **Workbench 创作端 UI** |
| **Security Backend** | **8194** | **8194**    | **数据安全分类分级、敏感发现、资源评估、保护策略和投影** |
| **Security Frontend** | **5191** | 80 | **数据安全与隐私保护 UI** |
| **Ontology Backend** | **8195** | **8195** | **原生领域本体、修订与投影运行时** |
| **Ontology Frontend** | **5192** | 80 | **领域本体建模与修订管理 UI** |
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
| Business Kafka        | 29092    | 9092        | 业务 Topic；以 `engine_type=kafka` 注册为 System Engine |
| Business Oracle       | 15210    | 1521        | Oracle Free 普通表与 Oracle Spatial 测试源；以 `engine_type=oracle` 注册为 System Engine |
| Business OceanBase    | 2881     | 2881        | OceanBase CE MySQL 模式测试源；以 `engine_type=oceanbase` 注册为 System Engine |
| Business openGauss    | 5435     | 5432        | openGauss 6.0.6 PG 兼容模式测试源；以 `engine_type=opengauss` 注册为 System Engine |
| Business GaussDB     | 5437     | 5432        | 官方开发者版10.0独立 `gaussdb` profile，回环绑定与持久卷；正式插件和平台接入另行验收 |
| Business KingbaseES   | 5436     | 54321       | KingbaseES V9R1C10 PG 模式 owner-managed disposable 测试源；以 `engine_type=kingbase` 注册为 System Engine |
| Business 达梦 DM8     | 5236     | 5236        | ARM64 官方介质 disposable 数据库；以 `engine_type=dameng` 注册为 System Engine |

## 端口分配规则

### 后端端口规则

Gateway、各模块 Backend 与引擎／Runtime 的开发首选端口统一见[端口分配](#端口分配)，变量及分配入口见[标准开发端口解析](../../scripts/dev/ports.sh)。实际监听端口以标准启动输出和 `.dev-state/ports.env` 为准，根 `.env` 只记录首选值。

模块与 Runtime 的启停范围、Math 手动注册和 Manager 附属 Raster Mosaic 的归属见[模块选择与 Runtime 联调](../../scripts/docs/模块选择启动指南.md#显式选择-runtime-联调)；容器内固定端口、宿主机映射及公开入口见[部署端口规则](#前端-docker-端口规则)。端口声明不代表进程已启动、引擎已注册或业务验收通过。

### 前端开发端口规则

Console 与各模块 Frontend 的开发首选端口统一见[端口分配](#端口分配)，变量及分配入口见[标准开发端口解析](../../scripts/dev/ports.sh)。实际监听端口以标准启动输出和 `.dev-state/ports.env` 为准。

公开页面与开发监听端口的分工见[公开路由规范](addp前端路由与可恢复状态规范.md#二公开路由事实源)；容器内部端口、宿主机映射及部署入口见[前端 Docker 端口规则](#前端-docker-端口规则)。

### 前端 Docker 端口规则

容器内部端口以[端口分配](#端口分配)和各镜像配置为准；宿主机发布与公开访问入口按部署方式区分：

| 部署方式 | 宿主机端口 | 公开访问入口 |
| --- | --- | --- |
| 根 `docker-compose.yml`（`addp-platform`） | 模块 Frontend 不单独发布端口，Nginx 通过 `NGINX_PORT`、`NGINX_PUBLISHED_PORT` 分别发布平台与服务调用入口；模块间使用容器网络与固定内部端口。 | Console、模块页面与平台 API 使用 `ADDP_PUBLIC_ORIGIN`，已发布服务协议与注册服务代理使用 `ADDP_PUBLISHED_SERVICE_ORIGIN`。 |
| 模块单独部署 | 宿主机映射由该部署显式配置，不能从开发首选端口或镜像内部监听端口推断。 | 使用该部署实际可达的 origin 与正式模块路径；standalone 模式不意味着根 Compose 会另外发布模块端口。 |

[前端开发端口](#前端开发端口规则)是本地开发首选值，实际值取标准启动输出与 `.dev-state/ports.env`；开发入口的端口避让不适用于生产部署，部署端口冲突应失败。

`NGINX_BIND_HOST` 决定根入口的监听范围，不代表公开 origin。通过域名、HTTPS 或上级反向代理访问根 Compose 部署时，必须显式设置用户实际访问的 `ADDP_PUBLIC_ORIGIN`。Console、iframe 与 standalone 的路径和同 origin 要求统一见[公开路由规范](addp前端路由与可恢复状态规范.md#二公开路由事实源)；配置端口映射不等于公开入口已验收。

## Standard 和 Model 模块配置要求

根 `.env` 保存开发首选值，由[标准端口解析入口](../../scripts/dev/ports.sh)协调分配；实际监听端口以启动输出和 `.dev-state/ports.env` 为准。前端 Vite 从表内变量读取端口，未注入时使用对应首选值。

根 `docker-compose.yml` 管理容器部署，内部端口以表内值与各镜像配置为准，与开发首选值独立；两模块的 Backend／Frontend 均不单独发布宿主机端口。根 Nginx 入口、模块单独部署、公开 origin 与监听范围统一见[部署方式与公开入口](#前端-docker-端口规则)。

### Standard 模块（数据标准管理）

**功能**：管理业务域、业务术语、数据元、码值集等数据标准。

| 进程 | 开发首选配置 | 容器内端口 |
| --- | --- | --- |
| Backend | `STANDARD_BACKEND_PORT=8110` | `8110` |
| Frontend | `STANDARD_FE_PORT=5181` | `80` |

配置入口：[Backend](../../standard/backend/internal/config/config.go)、[Vite](../../standard/frontend/vite.config.js)、[根 Compose](../../docker-compose.yml)。

### Model 模块（数据建模）

**功能**：管理业务实体、逻辑表、数仓分层等数据模型。

| 进程 | 开发首选配置 | 容器内端口 |
| --- | --- | --- |
| Backend | `MODEL_BACKEND_PORT=8181` | `8181` |
| Frontend | `MODEL_FE_PORT=5182` | `80` |

配置入口：[Backend](../../model/backend/internal/config/config.go)、[Vite](../../model/frontend/vite.config.js)、[根 Compose](../../docker-compose.yml)。

**注意事项**：

1. Standard 与 Model 的实际开发监听端口须互不冲突；首选值及容器内部端口的职责按上文区分。
2. Gateway 需要正确配置 Standard 和 Model 服务的路由映射。

## 运行日志基础设施

日志查询代理内部端口 3100、本地宿主首选 13100（`LOKI_PORT`）；Alloy 内部和宿主首选 12345（`ALLOY_PORT`）。两者宿主机仅绑定回环地址，真实映射由标准 Infra 入口解析。Loki 存储端点只位于专用内部网络，不映射宿主端口。

Elasticsearch Business 首选宿主机端口为 `9200`，仅绑定 `127.0.0.1`，实际端口由 `business/scripts/ports.sh` 解析并保存到 `business/.business-state/ports.env`。容器服务端口为 `9200`；T2 夹具使用 Docker 分配的独占回环端口。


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

`hdfs-spark-consumer-flow` 手工 Hosted T4 只在独占 Linux Runner 临时建立双 Spark 集群：A 的 Master RPC／Master UI／Worker UI 为回环 `7077/18080/18081`，B 为回环 `7078/18082/18084`。第二套端口不属于日常 Business 或 ADDP 服务，不使用已分配给 Kafka Connect 的 `18083`；启动前全部检查冲突，退出销毁本轮两套容器及数据。
