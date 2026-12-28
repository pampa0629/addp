# ADDP 技术栈规约

本文只维护平台技术基线、固定版本和运行边界。依赖检查使用 `make test-go-dependency-policy`、前端环境使用 `make dev-doctor`，启动与部署分别遵循[生命周期规范](addp开发服务生命周期与构建身份规范.md)、[配置规范](addp配置介绍.md)和[部署指南](../guide/addp部署和开发步骤.md)。

## 技术栈

- **运行时**: Node.js 版本以根 `.node-version` 为唯一事实源，使用 `make dev-doctor` 在启动、测试和构建前检查实际路径与版本。

### 后端

- Go 1.24.2、Gin、GORM、PostgreSQL 15，业务模块按 owner schema 隔离。
- Redis 7、MinIO/S3、Kafka 协议。部署选择 Redpanda v24.3.18 或 Apache Kafka 4.4.0。
- 有界执行使用 `common.task_executions` 的 claim/lease，Cron 只计算 owner scheduler 到期 execution。
- 指标来源固定为 node_exporter v1.12.1、SQL Exporter 0.24.11。模板、证书、digest 和部署范围见运行观测规范，当前专业来源未默认部署。Gateway 可选 mTLS 仅开放固定指标接口。
- Kafka Connect/Debezium 使用 `quay.io/debezium/connect:3.6.0.Final`，PostgreSQL Connector 3.6.0.Final。

### 运行时边界

- **GeoPython**：Python 3.12 独立环境，使用同源 GDAL/PROJ/pkg-config、unixODBC/MDBTools。GDAL 与 PyArrow 必须来自同一 Arrow 来源，准备指纹记录真实路径和内容身份。准入需在新进程真实加载 GDAL、PyArrow，完成文件写入/重读和含空值整型/布尔值验证。失败不启动 Runtime，不改正在使用的 venv。保留 PGeo 只读、OpenFileGDB 读写和 GTiff/COG 能力。
- **Manager 栅格镶嵌**：复用原生 GDAL 准备入口，独立 Python 3.12 环境，只验证 GTiff/COG、NumPy 数组和 EPSG，不引入 MDBTools/PyArrow。
- **Spark**：PySpark 3.5、OpenJDK 11、Sedona 1.5.3、GeoTools wrapper 1.5.3-28.2，JDBC 为 PostgreSQL 42.7.4、MySQL 8.4.0。Driver 与 Worker 使用同一 JVM 主版本，`SPARK_WORKFLOW_SHARED_HOST` 必须对 Driver 和 executor 可达。开发原生运行，产品使用 Debian Bookworm/Python 3.11/Temurin 11 JRE。只允许已登记 Master，不保留 local 回退或跨会话缓存。
- **Python HTTP/AI**：Trace 使用 `opentelemetry-*==1.45.1`，指标 `prometheus-client==0.26.0`，证书 `cryptography==50.0.2`。Agent/Copilot 使用 Python 3.12、DeerFlow 提交 `130a9ab9f035a8f319502f8d5e044ed05962b2aa`、langchain 1.4.3、langgraph 1.2.12、FastAPI 0.142.2；平台授权和副作用仍由 ADDP 负责。

## Go 依赖版本规范

反引号包裹的 `module@version` 是依赖策略检查器事实源，同一 module 只能有一个目标版本。依赖变更按[添加新依赖流程](../../scripts/dev/README.md#添加新依赖)执行，所有消费者需同步验证。

| 领域 | 固定版本或边界 |
|---|---|
| Web/ORM/DB | `gin@v1.11.0`、`gorm@v1.31.2`、`driver/postgres@v1.6.0`、`lib/pq@v1.10.9`、`pgx/v5@v5.7.2` |
| 认证/密码 | opaque Token 只保存 SHA-256，`x/crypto@v0.47.0`，Common 保护器 `gmsm@v0.34.1` |
| SQL/驱动 | DuckDB `duckdb-go/v2@v2.5.6` 仅在 `engines/duckdb`；MySQL `go-sql-driver/mysql@v1.9.3`；MySQL AST `vitess@v0.0.0-20250512224608-8fb9c6ea092c`。Develop/Service 不直接链接 DuckDB。 |
| 缓存/对象 | `go-redis/v9@v9.17.2`、`minio-go/v7@v7.0.97`、AWS SDK `v1.45.0` |
| 搜索 | `meilisearch-go@v0.36.3`，服务 `getmeili/meilisearch:v1.54.3`，关闭 SDK 自动重试 |
| 空间 | `go-geom@v1.6.1`、`go-shp@v0.1.1`、GeoPython `pyproj==3.7.2`，`PROJ_NETWORK=OFF` |
| 文档/Excel/调度 | `excelize/v2@v2.10.0`、`goavro/v2@v2.15.0`、`google/uuid@v1.6.0`、`godotenv@v1.5.1`、`cron/v3@v3.0.1` |
| API/指标 | `swag@v1.16.6`、`gin-swagger@v1.6.1`、`swaggo/files@v1.0.1`、Prometheus `client_golang@v1.23.2`、procfs `v0.16.1`、purego `v0.9.0` |
| 模块特定 | Ontology `cel-go@v0.32.0`；Meta CORS `gin-contrib/cors@v1.5.0`；Manager SQLite `gorm.io/driver/sqlite@v1.6.0`；Develop MySQL GORM `v1.6.0`；Transfer test `testify@v1.11.1`。 |

DuckDB 外部访问必须先完成授权挂载和白名单配置，再关闭外部访问；PostgreSQL 扫描限定本次核权的具名关系，撤权后重跑须复验。MySQL/Doris 统一使用 v1.9.3，不回退 v1.8.x。Meilisearch/pgvector 的检索安全边界见[集合检索鉴权与续查](authorization/集合检索鉴权与续查.md)。

## Python HTTP 追踪依赖

共享 `pyproject/uv.lock` 固定 OTLP、Prometheus 和证书依赖。显式 SDK 只服务已声明 Trace 规范，不启用全局自动 instrument，也不因依赖存在宣称所有 Python 服务已接入。新环境必须完整解析、安装并通过 `pip check`。

## Python AI 执行依赖

Agent/Copilot 只作为进程内 SDK 使用，固定源码提交和版本见上文。不要新增 DeerFlow 服务或框架数据库；平台授权、业务副作用、交互和检查点仍归 ADDP。

## 前端技术栈

根 `.node-version` 是 Node 主版本唯一事实源。`scripts/utils/node-runtime.sh` 只读并校验实际 Node/npm，不自动安装、切换或修改 PATH。开发启动、依赖安装、测试和构建在校验通过后执行，产品镜像读取同一版本并使用 `npm ci`。前端统一 Vue 3.5.13、Vue Router 4.5.0、Vite 6.0.5、Element Plus 2.8.8、Pinia 2.3.0、Axios 1.7.9；地图使用 OpenLayers 10.7.0，Giro3D 1.0.1，ECharts 5.5.1，Develop 使用 Monaco 0.45.0 与 sql-formatter 15.4.7。

所有模块共享单一 Vue 实例，`common-frontend` 只作 peer dependency，不保留独立 `node_modules`；模块 `package.json` 用 `overrides` 锁定 Vue，构建使用锁文件，禁止 `npm install` 绕过 `npm ci`。Element Plus 使用 `text`/`link` 新 API。

## Business Redis 运行基线

业务 Redis 固定 `public.ecr.aws/docker/library/redis:7.2.13@sha256:37aa82f9fdff30517603b2e2c5376b34b106d353c2b508262260d3bb0d2c21ba`，首期只支持单端点 ACL、逻辑库选择和 TLS，不声明 Cluster、Sentinel 或 key 级访问。Infra Redis 不在此变更范围。

## Elasticsearch 接入依赖

客户端 `go-elasticsearch/v9@v9.3.0`，服务镜像 `elasticsearch:9.5.4@sha256:82ac14f43fe701992e601f4cc81e1c0d7dbc5a2576d8cd736006452925df4026`，首期只认证该服务端和客户端组合。Model3D Runtime 使用 `Pillow==12.3.0` 校验 GLB 图像编码和解码。

### Neo4j 查询范围证明

使用 `opencypher@v1.0.0` parser 提交 `b4c3894568190456f8144fbc4b622e1eb4a78163` 和固定 ANTLR Go runtime。只消费语法树，不集成解释器；升级必须同时运行真实图门禁与拒绝边界回归。

### FalkorDB 业务图引擎

首期固定 `falkordb:v4.20.6@sha256:217bc520be076ce9e85b0ba426b2379ccbaebd17f2fe6e174288bd1b36d486bb`、客户端 `falkordb-go/v2@v2.1.0`，使用 go-redis RESP2。请求 context 绑定后台 I/O，取消关闭独占连接，不自动重试。只认证原生 module version 42006；T2 采用 disposable 实例并销毁。

## ORC 原生只读依赖

GeoPython 固定 `pyorc==0.12.0`。开发、镜像和原生测试使用同版本，并验证 ORC 与 GDAL/Arrow 共存；不得为 ORC 替换既有同源 PyArrow，许可证随分发保留。

## 兼容旧链接

<a id="技术栈"></a><a id="后端"></a><a id="go-依赖版本规范"></a><a id="python-http-追踪依赖"></a><a id="python-ai-执行依赖"></a><a id="前端技术栈"></a><a id="前端依赖版本规范"></a><a id="business-redis-运行基线"></a><a id="elasticsearch-接入依赖"></a><a id="neo4j-查询范围证明"></a><a id="falkordb-业务图引擎"></a><a id="orc-原生只读依赖"></a>

## 兼容旧链接

<!-- 目录迁移后保留的历史片段名，正文以现行章节为准。 -->
<a id="地图与可视化"></a>
