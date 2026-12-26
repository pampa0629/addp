# Port Allocation (ADDP)

[返回配置规范](addp配置介绍.md) · [返回部署与项目隔离](../scripts/infra/docs/部署与项目隔离.md) · [返回生命周期](addp开发服务生命周期与构建身份规范.md)

端口表的首选值只用于开发和配置示例。实际运行端口以 `bash scripts/infra/status.sh`、启动输出、`.dev-state/ports.env` 或对应 `.business-state/ports.env` 为准，公开访问地址以统一 Nginx/HTTPS 入口为准。

## 1. 端口事实

System/Infra、Business、Runtime 和模块前端分属不同 Compose/Owner。容器内端口固定，宿主端口可显式配置或按标准入口避让。冲突、归属不明、端口被其他进程占用或网络模式不符时失败，不能因容器存在或监听已建立就认定服务归属。

- Infra 核心服务：PostgreSQL `5432`、Redis `6379`、MinIO `9000/9001`、FalkorDB `6379`、Meilisearch `7700`、Kafka `9092`；宿主首选沿当前 `.env` 和状态输出。
- Gateway/Nginx：Gateway 开发首选 `8000`，Nginx 统一入口 `80/443`，服务调用入口按 `GATEWAY_PUBLISHED_PORT`/`NGINX_PUBLISHED_PORT` 显式配置。
- 主要模块 Backend：System `8180`、Manager `8081`、Meta `8082`、Transfer `8083`、Orchestrator `8084`、Develop `8185`、Service `8086`、Monitor `8100`、Standard `8110`、Model `8181`、Quality `8182`、Asset `8183`、Portal `8184`、Copilot `8087`、Graph `8186`、Catalog `8192`、Workbench `8193`、Security `8194`、Ontology `8195`、Knowledge `8196`。实际端口可由工作区状态覆盖。
- Runtime 首选：Math `8089`、Jupyter `8097`、Spark `8098`、GeoPython `8099`、Model3D `8101`、PointCloud `8102`、SuperMap `8103`、DuckDB `8104`、Document `8105`、AI `8106`、Raster Mosaic `8291`。
- Business 常用：PostgreSQL `5433`、MinIO `9002/9003`、Redis `6380`、Neo4j `7474/7687`、Spark Master `7077/18088`、TiDB `4000`。FTP、Doris、HDFS、Oracle、StarRocks、Trino 和 SuperMap 使用各自 profile 的显式端口。

前端开发端口只代表独立开发服务器。产品/根 Compose 前端容器通常监听 `80`，通过 Nginx 路径访问。模块单独部署和根 Compose 的入口不能混写，公开 HTTPS、反向代理、Host/origin 和认证需独立验收。

## 2. 归属与特殊约束

`addp-metrics-sources` 统一承载主机、Infra、Business 采集来源，但网络、凭据、服务名、bucket/prefix、卷和操作范围独立。FalkorDB 仅回环；可选 Prometheus、node_exporter、PostgreSQL exporter 和 Trace 监听必须显式指定地址/端口与证书。

Document、PointCloud、GeoPython、Spark 等开发模式使用原生进程并核 PID/回环监听，产品部署仍可使用容器。Spark Driver/Worker 地址必须从实际映射和网络模式核验，不能只凭 HTTP Runtime 端口可达。

## 3. 标准校验

```bash
make ports-validate
bash scripts/infra/status.sh
```

`ports-validate` 只检查登记的策略与实际 Docker 映射，不证明所有 Runtime、健康、注册、权限、业务就绪或公开入口。CI 使用独占 PostgreSQL/容器端口；本地测试只能使用标准允许的 `addp_test`/`addp_iam_test`。

## 4. 变更规则

同一引擎搬迁保持稳定 `engine_id`，由有权用户显式确认地址变化；新引擎必须新建实例。不要把 `host.docker.internal`、容器 IP、默认端口或笔记本局域网 IP 写成永久契约。端口、Compose 项目、网络、证书和公开入口变化需同步配置、部署和验收文档。


## 兼容旧链接

以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。

<a id="business-业务库"></a>
<a id="model-模块数据建模"></a>
<a id="reserved-policy保留规则"></a>
<a id="standard-和-model-模块配置要求"></a>
<a id="standard-模块数据标准管理"></a>
<a id="system-addp-基础设施"></a>
<a id="使用建议"></a>
<a id="内部回调与指标监听"></a>
<a id="前端-docker-端口规则"></a>
<a id="前端开发端口规则"></a>
<a id="双-spark-集群临时端口"></a>
<a id="可选-http-追踪端口"></a>
<a id="后端端口规则"></a>
<a id="快速校验"></a>
<a id="本机-geoserver"></a>
<a id="本机-supermap-iserver"></a>
<a id="确定性浏览器测试"></a>
<a id="端口分配"></a>
<a id="端口分配规则"></a>
<a id="运行日志基础设施"></a>
