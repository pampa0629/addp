# Business Database

## RustFS Business 部署

RustFS 使用官方 `rustfs/rustfs:1.0.5` 多架构镜像及固定 OCI 摘要，作为独立 `rustfs` profile，不进入默认启动和 `-all`。单节点单磁盘用于本地业务对象存储实验；数据保存在独立 `rustfs_data` 卷，停止和重建保留数据。容器沿用官方非 root 用户及启动入口，不替换现有 Business MinIO 或 Infra 对象存储。

在 `business/.env` 填写独立的 `RUSTFS_ACCESS_KEY` 和 `RUSTFS_SECRET_KEY`（至少 12 字符），禁止使用官方公开默认凭据。`RUSTFS_API_PORT=9004` 与 `RUSTFS_CONSOLE_PORT=9005` 只绑定 `127.0.0.1`，可显式修改；端口冲突直接失败，不漂移。首次使用可以从 `.env.example` 复制配置，已有文件只补 RustFS 参数，不覆盖其他引擎配置。

```bash
bash business/scripts/start.sh -rustfs
bash business/scripts/stop.sh -rustfs
bash business/scripts/restart.sh -rustfs
```

默认 S3 API 为 `http://127.0.0.1:9004`，Console 为 `http://127.0.0.1:9005`；同一 Business 网络内使用 `business-rustfs:9000`。启动同时等待 API 与 Console 原生健康检查。Business 不调用 System API、不登记 Engine；System 使用独立 `engine_type=rustfs` 登记，填写实际 endpoint、Access Key／Secret Key 和 `use_ssl=false`；普通用户仍须获得所需平台功能权限及数据授权。Meta 和 Manager 通过通用对象 Provider 扫描和预览，不调用 RustFS 管理接口。普通身份的真实服务页面 T4 与模块 T2 分别认定。

配置和启停反例由 `make test-business-config` 验证；`make test-common-rustfs` 在独占临时 Compose project、随机回环端口和数据卷中验证认证、对象读写及容器重建后的持久化，退出核对零残留。Platform CI 覆盖配置检查，T2 workflow 覆盖真实对象存储验证。

官方来源：[1.0.5 发布](https://github.com/rustfs/rustfs/releases/tag/1.0.5)、[Docker 部署](https://docs.rustfs.com/en/installation/container/docker)。镜像包含 Linux ARM64／amd64，不代表两种架构均已完成平台验收。

## Business 存储引擎的数据授权接入顺序

按 [Business 部署](docker-compose.yml) 的独立存储实例统计。SuperMap SDX+ 与普通 PostgreSQL 分列，Polaris 按 Iceberg REST Catalog 计一项。Kafka 的 Redpanda 实例、HDFS 与 TiDB 的多个进程各计一项。Spark、Trino、DuckDB 属于消费入口。

截至 2026-12-22，26 项中有 23 项接入内容读取的精确 DataItem 和递归根授权，其中 20 项还有可授权的中间节点。依据为 [DataItem 边界](../common/dataitem/authorizationfacts/facts.go)、[节点模型](../common/dataitem/authorizationfacts/node_identity.go)和 [System 节点回归](../system/backend/internal/engineaccess/node_grant_postgres_test.go)。这里只统计 `read`。元数据可见、字段脱敏、新建权限都不能证明具备内容读取权。

前三个授权列表示可裁决范围。整引擎仅覆盖已登记、能证明当前身份且允许继承的项，包括后来新增的项。“无此层”表示根下直接挂 DataItem。撤权和到期两列记录已有消费证据的授权层级，“根”指整引擎，“待核”指尚无可确认的对应结果。每项仅计所列版本、格式和入口，代码用例与本机验证单列。历史作业不证明后续改动已通过。

| 存储 | 精确 DataItem | 中间节点 | 整引擎 | 撤权后拒读 | 自然到期拒读 | 消费验证及缺口 |
| --- | --- | --- | --- | --- | --- | --- |
| PostgreSQL | 普通表 | schema | 支持 | 单项、根 | 根 | [普通用户 Hosted](https://github.com/pampa0629/addp/actions/runs/43585448120/job/132418853964) 84 项及两段浏览器检查通过，含根授权新增、撤根保留独立项、自然到期。[Transfer 撤权](https://github.com/pampa0629/addp/actions/runs/47665176674/job/146131412550)另验 |
| SuperMap SDX+ for PostgreSQL | 矢量、网络主项 | schema | 支持 | 本机通过 | 本机通过 | 本机持证隔离 `5d83215bc`，Manager 预览弧段及专属结点、新增点线、跨 schema、撤权和到期均通过。专属结点不单独授权，独立业务表另外核权 |
| GaussDB | 普通表 | schema | 支持 | 节点 | 待核 | [Manager 和 Develop 实测](https://github.com/pampa0629/addp/actions/runs/46351546060/job/141626015565)，节点新表、越界 JOIN、撤权为 1／0／0。根到期待核 |
| HighGo | 普通表 | schema | 支持 | 单项 | 待核 | [Develop 逐表](https://github.com/pampa0629/addp/actions/runs/46159748007/job/141024213010) 1／0／0 通过，待补跨服务节点和根生命周期 |
| openGauss | 普通表 | schema | 支持 | 节点 | 根 | [Develop 节点及根](https://github.com/pampa0629/addp/actions/runs/46808831455/job/143213594615) 8 个执行 ID，含已有、新增、越界、撤权、到期，精确项回归通过 |
| Oracle | 普通表 | schema | 支持 | 节点 | 根 | [Develop 完整验收](https://github.com/pampa0629/addp/actions/runs/47047240122/job/144049980075) 12 个执行 ID，含 MDSYS 转换、schema 和根授权，撤权及到期通过 |
| 达梦 DM8 | 普通表 | schema | 支持 | 单项、节点（本机） | 根（本机） | [本机 ARM64 Docker](../docs/spec/testing/scenarios/关系型引擎消费验收.md) 11 次 Develop 执行通过，持证 Runner 正式验收待办 |
| MySQL | 普通表 | database | 支持 | 节点 | 待核 | [Develop 节点实测](https://github.com/pampa0629/addp/actions/runs/45680884129/job/139440812977) 1／1／0／0／0。根新增库和到期待核 |
| TiDB | 普通表 | database | 支持 | 节点 | 待核 | [Develop 节点及 Transfer 复验](https://github.com/pampa0629/addp/actions/runs/45916232864/job/140236018873)通过，保留[原 Transfer 首败](https://github.com/pampa0629/addp/actions/runs/45855009510/job/140030982570)。根到期待核 |
| OceanBase | MySQL 模式普通表 | database | 支持 | 节点 | 待核 | [节点五项和 5／2／0 消费](https://github.com/pampa0629/addp/actions/runs/45985596821/job/140460286309)通过。根到期待核 |
| StarRocks | default_catalog 内部普通表 | database | 支持 | 节点 | 根 | [Develop 节点及根](https://github.com/pampa0629/addp/actions/runs/46827923511/job/143277532136) 8 个执行 ID，4 次获权各 1 次业务读取，4 次拒绝均为 0 |
| Doris | internal 内部普通表 | database | 支持 | 单项、节点 | 根 | [Develop 逐表、节点及根](https://github.com/pampa0629/addp/actions/runs/46849778011/job/143351225543) 11 个执行 ID，含撤权和到期，源端审计通过 |
| ClickHouse | 本地普通 MergeTree | database | 支持 | 单项、节点 | 根 | [Develop 逐表、节点及根](https://github.com/pampa0629/addp/actions/runs/46912836814/job/143572656568) 11 个执行 ID，5 次获权各 1 次业务读取，6 次拒绝均为 0 |
| MongoDB | collection | database | 支持 | 待核 | 待核 | [Transfer 精确集合及 Manager 预览用例](../scripts/test/transfer-relational-sql-etl-online.py)，已补节点新增、跨库同名隔离、撤权和根到期用例，待 Hosted |
| NFS | 已接入格式的文件或整项 | 目录 | 支持 | 单项、根 | 根 | [Manager 根授权](https://github.com/pampa0629/addp/actions/runs/43653084890/job/132625614596)含新增 FileGDB、撤根保留独立项、到期拒读。KML、KMZ、NetCDF、HTML [限单项读取](../common/dataitem/authorizationfacts/file_composition.go)，[ENVI 首败](https://github.com/pampa0629/addp/actions/runs/51212493969/job/158182390761)停于 MinIO 目录准备 403，未验 NFS 目录与 HTML 对照 |
| FTP | CSV、JSON、Parquet、模型等 | 目录 | 支持 | 单项、节点、根 | 节点、根 | [Manager 目录下载](https://github.com/pampa0629/addp/actions/runs/45536401041/job/138943956037) 8 种模型及[新增 GLB](https://github.com/pampa0629/addp/actions/runs/45530754236/job/138925166036)撤权后零传输。[表文件](https://github.com/pampa0629/addp/actions/runs/51030147702/job/157551813284)三格式预览、下载、新增 JSON、撤根保留独立 CSV 通过。[直属与递归复验](https://github.com/pampa0629/addp/actions/runs/51212486039/job/158182372552)含同名前缀隔离及失权零传输。保留[表根识别首败](https://github.com/pampa0629/addp/actions/runs/50988989000/job/157414771392) |
| MinIO | 已核定对象、整项 Parquet | bucket、prefix | 支持 | 单项、节点、根 | 节点、根 | [Manager 与授权页面](https://github.com/pampa0629/addp/actions/runs/43699538246/job/132767438552)前缀、桶、根及新增桶 ZIP 下载通过，撤根保留独立项。[Parquet 整表](https://github.com/pampa0629/addp/actions/runs/51046333569/job/157606977612)追加分片可读，邻项需另授，撤权后原分页 403 |
| RustFS | 已核定对象及组成 | bucket、prefix | 支持 | 前缀 | 根 | [Manager 原件实读](https://github.com/pampa0629/addp/actions/runs/51212454595/job/158182253113)覆盖前缀新增、兄弟隔离、新桶和失权零回源。后续 Transfer 目标写入核验 403，整场失败。[RustFS 支撑的 Iceberg](https://github.com/pampa0629/addp/actions/runs/48702865084/job/149706566817)逻辑表撤权通过，不能计作对象授权 |
| HDFS | CSV、JSON、Parquet 单文件 | 目录 | 支持 | 单项、节点 | 根 | [Manager 和 Spark 实测](https://github.com/pampa0629/addp/actions/runs/49762888625/job/153301982687)含成果预览、撤权及清理。[目录与根](https://github.com/pampa0629/addp/actions/runs/51030158535/job/157551863627)直属、递归新增、整引擎读已有文件，3 次计算成功、7 次调度前拒绝。[根签发后新增](https://github.com/pampa0629/addp/actions/runs/51212462189/job/158182284772)含新目录和文件，4 次计算成功、8 次调度前拒绝，当前授权清零 |
| Polaris / Iceberg REST | 逻辑表 UUID | namespace 直属或递归 | 支持 | 单项、节点 | 根 | [Manager、DuckDB、Spark 实测](https://github.com/pampa0629/addp/actions/runs/49456014305/job/152241108900)含撤权、到期、底层对象隔离和清理。[导航与原游标复验](https://github.com/pampa0629/addp/actions/runs/50084659731/job/154414362583)覆盖直属、递归、新表及根到期 |
| Elasticsearch | 普通索引 | 无此层 | 支持 | 根 | 根 | [Manager、Develop、Spark 实测](https://github.com/pampa0629/addp/actions/runs/50082773934/job/154407756660)。Manager 与 Develop 核已有及新增索引、撤权和到期，排除隐藏、系统索引和别名 |
| Redis | 连接指定逻辑库的唯一 keyspace | 无此层 | 支持 | 单项 | 待核 | [Manager 实测](https://github.com/pampa0629/addp/actions/runs/50576407542/job/156059677381) 9 个样本，撤权后列表、游标、详情拒读及元数据隐藏。整引擎新增键、撤权和到期用例待 Hosted |
| KingbaseES | 未确认 | 未接入 | 未接入 | — | — | 待持证 Linux x86_64 实库先验普通表与 JOIN，不能从 PG 协议推定 |
| Neo4j | graph 仅元数据边界 | database 未接入 | 未接入 | — | — | 图样本和查询的来源集合待核 |
| FalkorDB | graph 仅元数据边界 | 无此层 | 未接入 | — | — | 待核独立业务图的样本和查询，不引用 Infra 图服务结果 |
| Kafka | 业务 topic | 无此层 | 支持 | 单项 | 根 | [Manager 与 Transfer 实测](https://github.com/pampa0629/addp/actions/runs/50576490442/job/156059937229)含新增 topic、消息预览、持续消费、断点回放和失权后拒绝恢复 |

文件与对象优先补验以下边界。先查固定版本的作业和工件，复用相同输入的有效证据。

1. [FTP](../docs/spec/testing/scenarios/文件来源与模型消费验收.md) 对照直属、递归和同名前缀的兄弟目录。[HDFS](../docs/spec/testing/scenarios/Spark与HDFS消费验收.md) 在签发整引擎授权后另建目录和文件。[RustFS](../docs/spec/testing/scenarios/TransferSQL与血缘验收.md) 验新增桶与到期后的源端读取。三项源读取均有同版证据，RustFS 仍需验证 Transfer 写入和成果访问。
2. [NFS](../docs/spec/testing/scenarios/Manager文件与预览.md) 补 ENVI 目录继承、自然到期和同目录 HTML 限单项读取对照，待修复准备阶段后复验。MinIO 已核多分片 Parquet 整表，不能推定成员可单独读取或 RustFS 同样通过。历史 [NFS、MinIO 消费记录](../docs/spec/testing/evidence/数据保护与执行血缘历史证据.md)按原场景保留。
3. 核对 MongoDB 和 Redis 的新增 Hosted 断言，再补 HighGo，再核 GaussDB、MySQL、TiDB、OceanBase 根授权的新增和到期。[逐表及节点用例](../scripts/test/readonly-sql-consumer-flow-online.py)与[数据库节点五项](../scripts/test/database-node-read-online.py)分别计证。五项依次为已有表、新增表、库外同名表、无权 JOIN、撤权重跑。KingbaseES 需持证环境，图引擎先确认[元数据边界](../common/dataitem/authorizationfacts/metadata_boundary.go)与实际内容读取范围。

[节点签发与持续读取](../docs/spec/authorization/直接授权与业务交接.md)复用插件模型。Business MySQL、TiDB、OceanBase（MySQL 模式）、StarRocks、Doris 和 ClickHouse 的 database 节点使用 Catalog 的 `term=database, kind=namespace`。平台库只保存与校验路径形态，System 在签发前按引擎插件目录模型和 Meta 节点事实核对。接入验收应在两个 database 建同名普通表，仅给其中一个 database 授权，并在授权后新建一张表。分别核对可读、同名表拒绝和撤权；整引擎授权另用递归根节点验收。

Develop 原生 SQL 优先核对各表的来源授权。MySQL、TiDB、OceanBase 的固定零行探测与业务读取分别记录，PG 协议读取还需观察承载用户查询的游标。余下原生入口按能力推进：HighGo 和 openGauss 通过 PG 协议的原生只读事务接入逐表核权，KingbaseES 可复用 PG 查询准备；StarRocks 与 Doris 通过受控只读连接逐表核权。OceanBase 工作台在普通只读事务逐表核权，源库 DBA 将改名、同名重建和表视图互换与查询错峰；跨服务验收核对每次执行的源端业务读取。Oracle 在只读事务中核对普通关系表和已验证的 MDSYS 空间查询来源。达梦原生普通表、schema 和递归根的 [ARM64 Docker 本机隔离跨服务技术验收](../docs/spec/testing/scenarios/关系型引擎消费验收.md)已通过，正式验收仍走持证 Runner。ClickHouse 通过受控只读连接逐表核对本地普通 MergeTree，沿同一 DataItem Grant 链路执行；SuperMap SDX+ 的 PostgreSQL 原生 SQL 与 SDX SDK 读取分别验收。统一口径见[授权上下文规范](../docs/spec/addp授权上下文规范.md)。

## 部署来源清单

Infra 生命周期管理独立发现进程，Business 和开发启动幂等确保其存在；进程每轮完成后间隔 30 秒刷新当前工作区的部署发现快照，Infra 与 Business 分别保存，发现失败不阻断服务。唯一读取实现为 `scripts/utils/deployment-inventory.py`；目录配置、权限及失败语义见[部署环境与密钥](../docs/spec/configuration/部署环境与密钥.md)。

管理员在 System 的引擎纳管页面选择已发现的服务并确认承载主机。Infra 和 Business 的单容器 PostgreSQL、Redis、MinIO 均支持登记和专业采集；未适配的组件显示发现事实和原因。Docker Desktop 的容器归属 Linux VM，macOS 原生 NFS 归属宿主机。登记与租户业务访问分别授权。各类引擎的页面入口、实际采样和候选项见[监控覆盖核对](../docs/spec/testing/evidence/Monitor采集来源与引擎指标历史证据.md#engine-coverage-20261120)。

发现只读当前工作区 Compose 的本地 Unix Socket Context，拒绝远程端点及环境覆盖，不读取容器环境、业务表或凭据，也不启动或重启服务。确定性校验使用 `make test-deployment-discovery`，完整 Business 校验使用 `make test-business-config`，均由现有 Platform CI 覆盖。

## Trino 484 普通表只读连接器

Trino 当前接受 PostgreSQL、MySQL、ClickHouse 和 StarRocks 来源。Doris 2.1.0 可在 Develop 中直连，但[同名换表实验](../docs/spec/testing/evidence/引擎与空间计算历史证据.md#doris-210-同名换表实验)中，读锁和分片限制都未能阻止读取替换视图。请勿将 Doris 登记为 MySQL 或 StarRocks 来接入 Trino。

独立 `-trino` profile 由标准 Business 入口构建并启停。构建使用同一份固定摘要的双架构 Trino 镜像及其 JDK，替换 PostgreSQL 插件里的命名表读取方法。Java 文件基于上游 [484 原始实现](https://github.com/trinodb/trino/blob/484/plugin/trino-postgresql/src/main/java/io/trino/plugin/postgresql/CollationAwareQueryBuilder.java)，保留其许可证，源文件原始 SHA-256 为 `0535cf91a9756dde53b4d11103e41e1c7b54351c8e4fd2739d66198da7a4294a`。明细、聚合及联查统一使用 `FROM ONLY`，结果限 PostgreSQL 普通表自身的行。部署者须单独配置只读账号、静态 catalog、协调器 TLS 和 Develop 回调；当前验收范围见[引擎证据](../docs/spec/testing/evidence/引擎与空间计算历史证据.md)。同一 Dockerfile 由双架构隔离验收构建并取证。 PostgreSQL 和 MySQL 共用的 JDBC 读取组件会在实际读取连接中核验普通表并保持源端事务。取消联查也会尝试取消该连接上正在等锁的语句。部署关闭聚合、连接及 Top N 下推，Trino 直接完成相应计算。

空间查询直接使用字段名。PostgreSQL 的 PostGIS geometry 沿用原生映射，MySQL 的空间列由同一镜像中的 MySQL 连接器按 JDBC 类型映射为 Trino `Geometry`。读取时将 MySQL 的小端 SRID 和 WKB 组装为与 PostGIS 相同的 EWKB 输入，普通二进制列仍为 `varbinary`。例如同一投影坐标系内可使用 `ST_Intersects(r.geom, f.geometry)`。函数按平面坐标计算，联查前须确认坐标系与单位一致，连接器不重投影。原先手写的 MySQL 空间列 `substr` 和 WKB 解码应移除。

在仓库外准备配置目录并将目录权限设为 `0700`，在 `business/.env` 设置绝对路径 `TRINO_CONFIG_DIR`。目录包含 `coordinator.json`、`sources.json`、`catalog/`、`config.properties`、`access-control.properties`、`readonly.properties`、`coordinator.p12` 和 `client-ca.crt`。容器以 Trino 用户读取这些只读挂载，目录内直接挂载的文件须可由该用户读取。协调器配置使用容器 HTTPS `8443`，证书库路径为 `/proof/coordinator.p12`。OPA 使用可从容器访问的 Develop HTTPS 回调基址 `/v1/trino/allow`，配置 `addp_phase` 凭据转发、同一证书库及 `/proof/client-ca.crt`。Linux 容器使用宿主端点时可使用部署方为回调配置的宿主网关地址，证书须覆盖该地址。

`coordinator.json` 中 endpoint 填 `https://127.0.0.1:<端口>` 或 `https://localhost:<端口>`，证书须覆盖所填主机。此端口为唯一宿主映射，冲突时提示失败。配置路径和端口通过以下入口核对及使用：

```bash
bash business/scripts/trino.sh check
bash business/scripts/start.sh -trino
bash business/scripts/trino.sh status
bash business/scripts/stop.sh -trino
bash business/scripts/restart.sh -trino
```

启动轮询 `/v1/info`，通过 CA、主机名、叶证书指纹、484 版本、协调器角色和启动状态核对才报就绪。重启复用相同的端点、证书和来源清单。System 的登记和 Develop 的批准仍由平台管理员和部署方办理。

启动时将来源清单只读挂载到 `/etc/addp-trino/sources.json`，Develop 使用同一份清单。每项记录对应 System 引擎登记，以及部署方核准的 JDBC 主机和账号。

在「系统管理 → 引擎管理 → Trino 引擎详情 → 联邦数据源」查看当前账号可见且与批准匹配的 **SQL 目录名**。部署方在 `TRINO_CONFIG_DIR/sources.json` 的 `catalog` 字段指定该名称，启动时加载 `TRINO_CONFIG_DIR/catalog/<目录名>.properties`。例如 `catalog` 填 `pg_source` 时，SQL 写作 `pg_source.public.orders`，配置文件名为 `pg_source.properties`。系统不会从引擎名称或类型推导目录名，引擎编辑页也不提供改名入口。目录名在同一份清单内须唯一，以小写英文字母开头，后续可用小写英文字母、数字和下划线。改名时须同步配置文件名和 Develop 批准清单，并更新引用旧目录名的 SQL。

`version` 填来源详情的 `connection_version`，协调器批准目录使用 Trino 自身的 `connection_version`。以下示例复用宿主机已登记的 PostgreSQL：

```json
[{"catalog":"orders_pg","engine_id":11,"version":2,"engine_type":"postgresql","host":"localhost","port":5433,"database":"business","user":"business","jdbc_host":"host.docker.internal","jdbc_user":"trino_reader"}]
```

对应的 `/etc/trino/catalog/orders_pg.properties` 使用 `jdbc:postgresql://host.docker.internal:5433/business`、`connection-user=trino_reader` 和专用账号的密码。密码只放在 catalog 配置中。为专用账号仅授予所需普通表的 SELECT（PostgreSQL 还需对应 schema 的 USAGE）。若登记用 `localhost` 或 `127.0.0.1`，部署方须先核对 Docker 宿主别名连到原宿主端口及同一实例，再填写 `host.docker.internal`；其他登记地址直接复用。`jdbc_host` 和 `jdbc_user` 均为必填，登记的 ID、版本、地址和账号继续供 System 核对授权。

**ClickHouse 只接入满足[联邦读取条件](../docs/spec/providers/查询运行与联邦执行.md#联邦查询准备与保护读取计划)的专用实例。** 保留 System 登记的原生端口 `port`，通过该端口执行 `SELECT serverUUID()`，将结果写入该项的 `server_uuid`。另填不同的 HTTP 端口 `jdbc_port`。例如 `jdbc_port` 为 8123，目录配置使用 `connector.name=clickhouse` 和 `connection-url=jdbc:clickhouse://clickhouse:8123/default`。主机和数据库与清单一致，主机只用小写字母、数字、点和短横线，库名使用小写字母、数字和下划线且不能以数字开头。镜像启动和 Worker 读取时均通过 JDBC 核对实例 UUID。

**StarRocks 只接入启用 FE TLS 的专用只读实例。** StarRocks 使用 MySQL 协议，来源清单中的 `engine_type` 仍填 `starrocks`，原生 `port` 填 FE 的 MySQL 端口（通常为 9030），目录配置使用 `connector.name=mysql` 和 `jdbc:mysql://<主机>:<端口>?sslMode=VERIFY_IDENTITY&trustCertificateKeyStoreUrl=file:/etc/trino/catalog/<catalog>.p12&trustCertificateKeyStorePassword=`。地址不带数据库路径，连接后按清单的 `database` 选库。清单另填 FE 叶证书 DER SHA-256 `server_certificate_sha256`，目录中放与 `catalog` 同名的 PKCS#12 信任库 `<catalog>.p12`，使用空密码并只包含批准的 FE 证书。JDBC URL 固定 `sslMode=VERIFY_IDENTITY`、该信任库路径和空密码。启动器先校验证书主机名及指纹，再用同一 URL 核对数据库和只读账号；表 ID、分片 ID 不作为实例身份。替换同名 StarRocks 实例或证书后，启动在任何业务表读取前失败。普通账号无法读取 `SHOW FRONTENDS` 时，不得用集群管理权限绕过这项校验。

仅支持由英文字母、数字、下划线组成且首字符非数字的库表名。按[联邦读取约束](../docs/spec/providers/查询运行与联邦执行.md#联邦查询准备与保护读取计划)核对专用账号、普通表和分片。不要为通过检查扩大已有权限。新增表和分片变化须核实后重启 Trino。Docker Desktop 可用支持 `pkcs12 -jdktrust` 的 OpenSSL 运行 `python3 -m scripts.test.trino-starrocks`，在临时实例验证 FE 强制 TLS、换表拒绝、撤权恢复和视图权限拒绝，结束时自动清理。

为 `jdbc_user` 固定 `readonly=1`，仅授予所需业务表和 `system` 库中 `tables`、`databases`、`columns`、`user_directories`、`grants`、`row_policies` 的 SELECT，须能完整核对全实例授权。服务期间禁止热更配置、切换实例或执行集群 DDL。普通可改表的 Business ClickHouse 保持原状，不能直接作为此类来源。

镜像启动时逐项核对连接器、JDBC 主机、显式端口和专用账号。PostgreSQL 还核对 JDBC 地址中的数据库。MySQL 的 JDBC 地址连接服务，镜像以原登记库名选择数据库，Develop 在每次表读取回调中核对数据库名。实际登录得到的数据库须与登记一致，账号须与 `jdbc_user` 一致。核对成功的 catalog 配置复制到容器私有的内存目录，协调器从该目录加载，并在回调地址中携带清单摘要。名称、描述、能力刷新和连接池策略不影响来源批准。迁移时连接版本初始化为当时的登记版本，既有过期批准须重新核对。来源连接版本变化后，System 拒绝旧版本的查询授权观察，部署者应按当前登记更新清单并重新部署。只改 JDBC 目的地并保留原清单时，镜像拒绝启动。

Develop 部署方在 `DEVELOP_TRINO_CALLBACK_TLS_DIR/coordinators/<租户ID>/<Trino引擎ID>/<连接版本>/` 下放置只读的 `sources.json` 和 `coordinator.json`。前者与对应 Business 镜像挂载的来源清单逐字节一致。后者记录 HTTPS 端点和协调器叶证书的 DER SHA-256，例如 `{"endpoint":"https://trino.internal:8443","certificate_sha256":"<64位十六进制指纹>"}`。部署者可用 `openssl x509 -in coordinator.crt -outform DER | openssl dgst -sha256` 计算指纹。Develop 使用回调目录中的 `client-ca.crt` 验证证书链，同时校验叶证书指纹。协调器连接变更或恢复登记后须由部署方重新批准。仅刷新能力、改名或改描述无需重批。普通引擎编辑者只能修改平台登记。

**从登记版本目录升级。** 切换前核对 Trino 详情中的 `version` 和 `connection_version`。两者不同时，部署方须核对连接版本目录中的端点、叶证书和来源清单与当前批准一致。若该目录缺失或内容过期，先按当前连接核实并部署批准文件，再运行下方预检。系统不会复制、覆盖或回退查找其他版本的批准。

同一 CA 下更换协调器叶证书时，由部署方更新 Business 的 `coordinator.p12` 和本地 `coordinator.json` 指纹，再用标准入口重启。待新证书就绪后，部署方在 Develop 原连接版本的目录原子替换 `coordinator.json`，保留端点和来源清单。旧批准仍在时，新查询会在提交阶段被拒绝。批准更新后，新提交自动读取新指纹，无需重启 Develop 或重新登记引擎。

在 System 的通用计算引擎中选择 Trino，填写协调器的 HTTPS 主机和端口。部署方可在 ADDP 根目录的 `.env` 中设置 `SYSTEM_TRINO_PROBE_CA_FILE`，使用 System 可读的 PEM CA 文件（本机使用绝对路径，例如私有目录内的 `client-ca.crt`）。System 启动时加载该文件，仅用于 Trino 手动和周期探测。文件不可读或不包含可加载的证书时阻止 System 启动。留空使用系统 CA 信任库。登记成功后，由部署者按返回的引擎 ID 和连接版本放置批准文件，Develop 查询工作台随后展示该目标。左侧来源目录仅列批准清单内、连接版本仍匹配且当前用户有权查看的来源。

工作台提示“Trino 来源登记已更新”时，部署方可按查询执行 ID 在 System 日志中查找 `Trino source binding is stale`。日志记录 `source_engine_id`、`catalog`、`approved_version` 和 `current_version`。核对来源登记和实际 JDBC 连接后再更新 Business 和 Develop 使用的同一份来源清单。使用标准入口重启使用该清单的 Trino 节点，再提交查询。当前表授权仍按原数据项生效。

### 已登记 Trino 的部署验收

1. **确认来源预检通过。** 在仓库根目录使用装有 ADDP CLI 的 Python 环境，登录具有 `system.engine.read` 的当前租户账号，并使用本机已构建的 Business Trino 镜像。将示例里的引擎 ID 改为实际登记 ID，`--approval-root` 填 Develop 的 `DEVELOP_TRINO_CALLBACK_TLS_DIR` 所指的目录，`ADDP_BASE_URL` 沿用 CLI 的 Gateway 设置。

   ```bash
   bash business/scripts/trino.sh check --engine-id 42 --approval-root /path/to/develop-trino-approval
   ```

   预检通过 System 接口读取登记，核对两侧的协调器批准及来源清单是否逐字节一致，再在无网络的临时容器中检查 JDBC 配置。版本过期会报告 catalog、来源引擎 ID、批准版本和当前版本。若登记地址、数据库或账号变化，先核实实际来源，再由部署方确认批准。省略参数时只检查 Business 本地文件、协调器地址和 CA。

2. **确认 Trino 服务就绪。** 用上文的标准 `start.sh -trino` 或 `restart.sh -trino`，等脚本输出 `Business Trino 484 已就绪`。启动时会实际核验 JDBC 登录和源端身份，并检查协调器的 HTTPS `/v1/info`。
3. **确认 System 显示在线。** 打开「系统管理 → 引擎管理」，在同一条 Trino 登记上确认重启后的探测结果为「正常」（`online`）。可以等待下一轮周期探测。有引擎测试权限时，也可以使用该登记行的「测试」触发连接探测。
4. **在 Develop 做两表联查。** 在查询工作台选择这条 Trino 登记，确认来源目录中能看到已批准的 PostgreSQL 和 MySQL catalog。使用原有读取权限，各选一张已授权的普通表，按目录显示的 catalog 名执行只读联查，核对实际行数和结果。

   已准备本机两张样例表时，可用下列查询核对 3 行结果和 `301.25` 的金额合计。

   ```sql
   SELECT o.id AS order_id, c.customer_name, o.amount
   FROM pg_source.public.addp_trino_sample_orders AS o
   JOIN mysql_source.business.addp_trino_sample_customers AS c ON c.id = o.customer_id
   ORDER BY o.id;
   ```

### 刚重启时 Develop 来源目录返回 503

Trino 脚本报就绪后，到 System 确认引擎在线之前，Develop 打开来源目录时可能短暂返回 HTTP `503`（`authorization_unavailable`）。先查同一条 Trino 登记的连接检测时间和结果。

- **最近一次检测早于本次启动。** 等下一轮周期探测，或在 System 点击「测试」。确认最新结果为「正常」后，再重新加载 Develop 来源目录并做联查。
- **本次启动后的探测仍失败。** 查看 System 的连接检测详情，核对登记的 HTTPS 地址、CA 和协调器证书。
- **本次启动后的探测已成功，来源目录仍返回 `503`。** 保留失败请求 ID，结合 Develop 和 System 日志检查当前 Trino 连接版本对应的批准文件与来源可见性核验。

若来源目录已打开、执行查询时才失败，使用查询执行 ID 排查该次联查的授权和回调。工作台明确提示“Trino 来源登记已更新”时，按上文的来源版本过期流程处理。

页面验收使用 `Online T4 / trino-consumer-flow`，指定完整的源码提交，由所选分支包含该提交。隔离环境经标准脚本启动及重启协调器，核对 System 登记版本和 Develop 批准保持一致。普通用户在 Console 生成模板并执行 PostgreSQL、MySQL 双源联查。隔离场景轮换同一 CA 签发的协调器叶证书，核对旧批准拒绝、新批准恢复。另核对描述变更保留原批准，再轮换隔离 PostgreSQL 登记账号的密码，核对旧来源绑定时页面提示和源端零读取，以及批准新版本后的两表联查恢复。最后撤销其中一个测试来源，复验目录与查询拒绝，并清理临时授权和容器。

Hosted 场景由隔离夹具用同一 Business 镜像启动一个独立 Worker，协调器关闭本地任务调度。Worker 只在夹具内部网络发现协调器，使用同一只读来源清单，回调证书私钥只挂载在协调器。验收按两库原生 SQL 日志的连接地址核对实际读取位置。停止 Worker 后，夹具在协调器容器内通过本地 JMX 核对活跃 Worker 数已从 1 降至 0，再从工作台提交同一联查，核对返回 503、提示无可用 Worker 且两库内容读取均为零。夹具将协调器的原生 Worker 等待预算设为 8 秒，页面需在 25 秒内显示失败。重启同一 Worker 并确认协调器的活跃 Worker 数恢复为 1 后，沿用同一登记、批准和表授权验证恢复。Business `-trino` 标准入口管理协调器；Hosted 夹具负责这个额外 Worker 的起停与清理。

### Doris 只读副本隔离实验

在仓库根目录执行 `python3 -m scripts.test.trino-doris`。需支持 `pkcs12 -jdktrust` 的 OpenSSL（实测 3.6.4），预先缓存脚本固定的 Doris 2.1.0 和 Trino 484 镜像，给两容器预留合计 10 GiB 内存和 7 个 CPU。实验使用独立内部网络，不发布端口。Worker 仅在临时目录编译，读取合成数据。退出时销毁临时实例，不能将封存步骤用于共享库。

- TLS 使用一次性 CA 和带主机名的 FE 证书。JDBC 启用 `VERIFY_IDENTITY`，分别验证正确 CA 连接成功、同名错误 CA 验证失败。FE 开启 SSL 后仍接受明文客户端。
- 维护阶段在 Worker 实读前撤销源端单表权限，验证拒绝和恢复。停止 Worker 后交换同名分区的两张表，核对旧分区 ID 被拒绝。再次停读后换成同名视图，核对视图被拒绝。
- 封存阶段核对账号、授权与会话，轮换并丢弃临时实例管理凭据。在核表与读取之间验证原管理登录和读账号的结构变更均被拒绝，核对批准的普通表返回预期值。

默认实验只覆盖单 FE、单分区、无其他管理入口的一次性实例。FE 名称、集群 ID 和分区 ID 用于比对测试对象。正式接入仍需验证实际部署中的证书和实例绑定、管理隔离及平台授权回调。现有 Business Doris 保持直连。

[多分区与切换实验](../docs/spec/testing/evidence/引擎与空间计算历史证据.md#doris-封存副本切换与分批读取)用 `python3 -m scripts.test.trino-doris --snapshots`。运行前为两个独立 Doris 和一个 Trino 合计预留 7 个 CPU、至少 11 GiB 可用内存。两个副本分别装入同一组 1,048,576 个连续 ID 和 64 字节定长内容，版本标记不同。每个副本独立签发证书、核对身份并封存。Worker 比对所有普通分区的 ID 集合和状态。每轮按八个区间核对行数、ID 去重计数与求和、内容长度、最小和最大版本。

- 每个副本先预热一次，再交替扫描三轮。输出的 `first_ms` 和 `scan_ms` 从 Worker 开始校验来源计到首个及最后一个数据页，包含调度等待。`wall_ms` 包含客户端、查询计划、聚合和取回八行摘要。页数指 Worker 产生的非空 Trino 页，不能据此推断 JDBC 网络往返次数或驱动峰值内存。
- 实验进程以原子替换本地文件选择目录，每条查询只解析一次。先验证分区批准不完整时旧版仍可读，再让在途旧查询与新版查询重叠。最后强制停止临时新版，要求 5 秒内返回 JDBC 错误且无数据，显式切回旧版后另发查询。实验目录关闭 JDBC 自动重连，单次建连超时设为 1 秒。该值不限制扫描时间。

[千万行与副本更新实验](../docs/spec/testing/evidence/引擎与空间计算历史证据.md#doris-故障反馈与千万行副本)用 `python3 -m scripts.test.trino-doris --scale`。需容器可读 cgroup v2 的 `memory.peak`，建议预留 10 GiB 可用内存、5 个 CPU、至少 2 GiB 临时文件空间及 Docker 数据空间。源实例和两版副本依次启动，同一时刻最多一个 Doris 和一个 Trino。

- 在隔离 Doris 上写入 1,048,576 行，导出第一版。继续扩表，删除、更新并插入指定行，导出 10,485,760 行。每次导出都暂停写入，按主键范围每批 262,144 行。TSV 只适用于本实验的非空整数和定长文本。
- 每版在空实例上用本机 BE 的 Stream Load 严格装载，核对每批实收行数及零过滤，封存后经 Trino 逐行核对版本和内容，再测三次覆盖全部行的聚合。每轮按主键顺序发起最多五条查询，每批上限 2,097,152 行。按 Doris FE 审计核对每批扫描行数、返回行数和查询内存峰值。
- 记录容器累计内存峰值及校验和热测期间每 250 毫秒采样的匿名内存。最后从千万行副本读取一批明细，收到首批结果即取消，检查来源会话释放及再次读取。

两种实验均不修改 ADDP 的来源绑定。切换实验覆盖在途请求，规模实验覆盖停写全量重建。未验证在线增量同步或多发布者并发。

[宽表与持续写入实验](../docs/spec/testing/evidence/引擎与空间计算历史证据.md#doris-宽表并发与持续写入实验)沿用上述临时镜像和证书。两种模式串行运行。

- `python3 -m scripts.test.trino-doris --wide` 资源要求同规模实验。每条 Trino 查询按 ID 读取 2,048 行、37 列，核对 16 KiB 和 256 KiB 文本、JSON、可空小数、时间及 32 个文本列。1、2、4、8 并发各测三轮，输出整轮耗时、单请求耗时、Worker 读取重叠数、Doris 审计和内存采样。每条读取范围固定，8 并发正文和文本校验列合计 318 MiB。此结果不代表可以开放任意行宽或无上限扫描。
- `python3 -m scripts.test.trino-doris --live` 预留至少 11 GiB 可用内存、9 个 CPU。一个临时 Doris 持续整表更新，两个临时 Doris 分别装载并封存单次查询得到的版本。拒绝混合或缺行版本，验证切换时的在途请求、强停新版和显式回退。实验使用单表合成版本标记和进程内的目录选择，不提供线上发布服务。

## StarRocks Business 部署

独立 `-starrocks` profile，不进入 `-all`。使用 Compose 唯一固定的官方 3.5.21 ARM64／amd64 镜像，保留原生单机 FE／BE 和 director；SQL、FE HTTP、BE HTTP 仅绑定回环9031、8031、8041，端口可显式配置，冲突直接失败。`starrocks_fe_data` 与 `starrocks_be_data` 持久卷、固定 hostname 保证重建时不丢失引擎身份。Business 不登记 System 引擎。

启用 FE 强制 TLS 时，将私钥及证书链打包为 `ssl_keystore.p12`，同一私有目录放置 `password` 文件（密钥和库使用同一口令，24 至 128 位字母、数字、下划线或短横线）。在 `business/.env` 设置 `STARROCKS_FE_TLS_DIR` 为该目录的绝对路径。标准启动脚本以只读方式挂载。

在 ADDP 根目录 `.env` 设置 `SYSTEM_STARROCKS_PROBE_CA_FILE` 为受信任 PEM 文件的绝对路径。System 探测和授权核验、Develop 原生查询、Meta 扫描、Manager 预览、Transfer 批量读取共用这个部署配置。各进程的 StarRocks 原生插件对全部登记的 FE 校验证书链和主机名，失败时禁止回退明文。留空时沿用明文连接。容器化部署须向各服务和 Worker 显式注入该变量并只读挂载 PEM，客户端无需 FE 私钥。System 启动时加载，其他进程首次使用时加载，变更后需换载相应进程。

先核实各客户端都能使用 TLS，再执行 `bash business/scripts/restart.sh -starrocks` 启用强制 TLS，核对明文拒绝和 TLS 查询。Trino JDBC 独立使用部署批准、证书指纹和信任库。

在 `business/.env` 分别填写至少12字符且不同的 `STARROCKS_PASSWORD`（原生 root）和 `STARROCKS_APP_PASSWORD`，普通账号 `STARROCKS_USER` 默认 `business_reader`。通过 `bash business/scripts/start.sh -starrocks` 启动，`stop.sh -starrocks` 停止，`restart.sh -starrocks` 重建应用配置但保留卷。初始化先启动官方 FE，设置首次管理员密码，再启用使用该密码的官方 director 注册 BE，避免空密码与原生初始化检查竞态；不替换 FE／BE 运行实现。

首次空卷创建 `business.source` 的有序复合主键、bigint、Decimal(38,18)、中文、NULL／空串和尾随空格样例，并授予普通账号该库表的 SELECT。启动只补缺失样例，不覆盖已有行、不自动轮换密码；原生数据存在但没有 ADDP 管理员标记时拒绝初始化，密码错误时拒绝就绪，不删除卷。平台登记使用普通账号。

`starrocks/init.sql` 还在同一 `business` 库创建三张业务示范表：`customers`（5个湖南城市客户）、`products`（6项物联网设备／空间数据／分析服务）、`orders`（10笔订单）。可用于目录扫描、中文预览、日期／布尔／Decimal 类型查看、按城市／商品分类／订单状态聚合及三表关联；10笔订单金额合计39179.40，包含已取消和待付款订单，不能当作已实现收入。客户邮箱使用保留的 `.invalid` 示例域名。全部样例按固定主键执行 `WHERE NOT EXISTS`，已有记录和用户修改保留，缺失样例下次标准启动时补齐；普通 reader 沿现有 `business` 库 SELECT 授权可读取。对已运行实例，需要用户执行 `bash business/scripts/restart.sh -starrocks` 后重新扫描；不需要重启 ADDP。

示例查询：

```sql
SELECT c.city, COUNT(*) AS order_count, SUM(o.order_amount) AS order_total
FROM business.orders o
JOIN business.customers c ON o.customer_id = c.customer_id
JOIN business.products p ON o.product_id = p.product_id
WHERE o.status = '已完成'
GROUP BY c.city
ORDER BY order_total DESC;
```

**只读证据**　两组 Linux 双架构实库均无跳过、零残留。两轮 Hosted 均核六服务同提交、独立登记、十权限普通用户及应用清理，Infra／Business 零残留。现行授权矩阵见[验收场景](../docs/spec/testing/scenarios/关系型引擎消费验收.md#starrocks-consumer-flow)，不从早期结果推定新增断言通过。

| 范围 | 结论 |
|---|---|
| 样例 [Linux amd64 Job118415804534](https://github.com/pampa0629/addp/actions/runs/39357512438/job/118415804534)、[Linux ARM64 Job118415804566](https://github.com/pampa0629/addp/actions/runs/39357512438/job/118415804566) · `1b9b5673b1ec73e92f734c1dc1e5dfbd910d5d00` | 两项 Provider、五项原生测试通过。5／6／10 行，三表关联、金额、日期、布尔、空值及缺失商品补齐正确，重建保留 Backend ID 和用户变更。新样例未重跑普通用户 T4。 |
| 插件 [39270948341 / ARM64 Job 118122783775](https://github.com/pampa0629/addp/actions/runs/39270948341/job/118122783775)、[amd64 Job 118122783767](https://github.com/pampa0629/addp/actions/runs/39270948341/job/118122783767) · `22fce34b3b774ef32b148268df09c8a37cbda66c` | `3.5.21-85fccf8` 实库验五项原生协议、七组 Decimal、两项 Provider，覆盖 reader 拒写、bigint 精度和重建持久化。 |
| 同版 [Hosted T4 39271441409 / Job 118124504710](https://github.com/pampa0629/addp/actions/runs/39271441409/job/118124504710) | Meta 扫描、Manager API／Console 预览和属性、Develop 全表与文本／整数参数查询通过。bigint、Decimal(38,18) 保精确字符串，中文、尾空格、NULL／空串及参数原值不变。 |
| 默认值 [Hosted 复验39283946474 / Job118164522204](https://github.com/pampa0629/addp/actions/runs/39283946474/job/118164522204) · `1280b746f42e17c3b2a2a6d3583259abba11e443` | `bfe5dd48b` 修复参数面板跟踪。勾选文本／整数默认值后预检和执行同值同型，全表／参数返回 2／1 行，空串、0、false 与未设有别。 |

本机 macOS ARM64 管理员在 Engine 32 核 `source` 有序主键及参数回显，客户／订单／商品（44685–44687）5／10／6 行，关联 10 行合计 39179.40。此前 Docker 构建中断，夹具已核零残留。以上不覆盖 Transfer 写入、Spark、外部 Catalog、视图、跨批快照或分布式部署。

## GaussDB Business 部署

采用固定官方混合云开发者版 V2.0-10.0.0 Ubuntu 22.04 ARM64／amd64 介质，构建 ADDP 本地镜像；不是厂商预制镜像，也不对外发布。仅限开发者版声明允许的学习、适配及测试。介质 URL、内外层哈希与基础镜像固定事实复用 `scripts/lib/gaussdb-official-media.sh`，不替换为 openGauss。

在 `business/.env` 设置不同的 `GAUSSDB_PASSWORD`（管理员 omm）、`GAUSSDB_APP_PASSWORD`（普通账号），密码8至32字符且符合原生复杂度策略。`GAUSSDB_USER` 默认 `business`，SQL 默认 `127.0.0.1:5437`，可显式配置 `GAUSSDB_PORT`，冲突失败。由用户执行：

```bash
bash business/scripts/start.sh -gaussdb
bash business/scripts/stop.sh -gaussdb
bash business/scripts/restart.sh -gaussdb
```

`-gaussdb` 必须独立使用，不进入 `-all`。首次下载校验介质后构建本机架构镜像，首次空卷创建 `business` 数据库及 `addp_business` 下探针、客户、商品、订单和明细；样例事务仅补缺失主键，不覆盖用户修改。初始化脚本退出后，由普通业务账号另建连接，只读核对五张表中的基础样例主键全部存在，再写完成标记；表缺失、样例不全或查询失败均不写标记，不把客户端空跑当作初始化成功。`gaussdb_data` 卷在停止及重启后保留；已有数据库缺少完成标记、版本／账号不匹配或密码错误时拒绝启动，不重新格式化，不自动轮换密码。管理密码变更须先通过原生数据库维护完成，再同步配置。Business 不登记 System 引擎。

构建上下文中的 `Dockerfile`、`entrypoint.sh` 和 `init.sql` 不含凭据，由唯一构建入口显式设置为0644；镜像内入口另设为可执行。不能依赖调用终端的 umask：本机启动脚本使用077时，原先复制出的 `init.sql` 为0600，Docker 保留该权限，导致普通运行用户 `omm` 报 `cat: /addp/gaussdb/init.sql: Permission denied`。此错误会保留缺少完成标记的不完整卷；修复镜像权限后仍须先核对数据并获得用户许可才能清理重建，启动脚本不会自动删除或接续初始化。`make test-business-config` 覆盖077下的上下文权限，`umask 077; make test-common-gaussdb` 复验实际初始化和 Provider 读取。

原生 `gsql` 的凭据通道固定采用[厂商文档](https://support.huaweicloud.com/centralized-ref-v10-gaussdb/gaussdb-38-0862.html)的 `-2`：密码走标准输入管道，SQL 由独立文件描述符交给 `-f /dev/fd/3`，不生成临时凭据文件、不把密码放入参数。SQL 在私有 `/data/run` 中写入0600临时常规文件，打开只读描述符后立即删除路径，再启动客户端，使 `-f` 接收可定位的完整脚本；函数在子 shell 中关闭描述符，异常退出也清理临时路径。固定介质的客户端不能套用 PostgreSQL `psql` 的 `-w`、`PGPASSFILE` 或 `PGPASSWORD` 登录方式；介质中 `libpq` 出现某个环境变量字符串，不能证明 `gsql` 会使用它。连接失败保留原生诊断，认证与密码策略不降低。

TCP 自动化查询使用原生 `-o /dev/fd/4` 独立结果通道，调用方只接收查询数据，客户端普通运行信息不进入结果；SQL、密码和结果分别走独立描述符。固定客户端的 `-f` 模式即使带 `-q -At` 也仍会打印 `total time: … ms`，因此不能用安静模式保证健康检查的精确比较，也不通过过滤文本修补。Release 归档保留每次健康检查的退出码和诊断并脱敏；初始化阶段的临时内核不计为最终就绪。

Schema 使用[该版本通用 SQL 参考](https://support.huaweicloud.com/intl/en-us/centralized-ref-v10-gaussdb/gaussdb-38-0274.html)支持的普通 `CREATE SCHEMA`，只在首次初始化执行；已完成卷直接复用。`CREATE TABLE IF NOT EXISTS`、索引和缺失样例的幂等维护仍在同一条初始化路径，不切换数据库模式来接受其他方言。

构建／初始化由 `business/gaussdb/` 唯一维护，既有 `make test-release RELEASE_SUITE=gaussdb-official-media` 双架构门禁复用它，新增独占数据卷、删除并重建容器后用户数据及样例修改保留的检查；所有退出路径核对容器、网络、卷、镜像零残留。确定性验证为 `make test-business-config` 和 `make test-release-runner`。

**GaussDB 核验**　[现行只读场景](../docs/spec/testing/scenarios/关系型引擎消费验收.md#gaussdb-consumer-flow)另验授权范围，不覆盖写入、空间、CDC 或 Spark。

- [原生验收39090295754](https://github.com/pampa0629/addp/actions/runs/39090295754) `454b71ec7f94310a29c4d06664cd21697a4e16a3`　Linux 双架构以 `-f` 常规文件初始化五表，重建保卷、修改值和新增行。管道曾退出成功但无表。四平台编译、驱动共存、精确数值、只读事务和取消恢复通过，零残留。
- [Linux 双架构 T2 39127525840](https://github.com/pampa0629/addp/actions/runs/39127525840) `4ce23d780b06d7f715ed8e7e754d70ac0ca66eb7`　ARM64 `117684461819`、amd64 `117684461837` 实库无跳过、零残留。macOS ARM64 另验 SELECT-only 目录、原生主键顺序和读取取消。开发管理员在 Engine 31 深扫 5 项 28 字段，Manager 五表 1/3/4/3/3 行。
- `39127556160` 暴露 Meta 用字段顺序覆盖主键。[Hosted T4 39132521164](https://github.com/pampa0629/addp/actions/runs/39132521164) `b77649f3dd430d963bbf0dcbf81b1f765a4dabbc` 修正深扫及刷新，但部署缺 Security 和 Manager 保护投影，预览 403。保留同版预检和 `--wait-protection-owners manager`，禁止补权绕过。
- [Hosted T4 39136787617](https://github.com/pampa0629/addp/actions/runs/39136787617) `d38b7b4e2492f8ff8993b06d4ced118276807803`　五服务同构建，API／Console 同一普通用户仅六项权限。唯一获准表深扫与 Meta 回读 4 字段 2 行，保留 `name,id` 主键序。预览及属性 JSON 验 `9007199254740993`、Decimal(38,18)、中文、尾空格与 NULL。两图归档，应用与凭据清理通过，Business／Infra 零残留。

## 概述

Business 独立于系统库，提供业务数据和计算实例。[端口规范](../docs/spec/addp端口分配.md#business-业务库)列首选映射，实际连接看启动输出与容器映射。以下从 `business/` 操作。

| 用途 | 入口与限制 |
|---|---|
| 关系与空间 | PostgreSQL 带 PostGIS。SuperMap SDX+ 用独立 PostgreSQL，不装 PostGIS。Oracle Free 23ai 用 `FREEPDB1`（首选 15210），只用保留 Spatial／Locator 的常规镜像。MySQL 8.0 支持 Spatial 与 CDC。 |
| 分布式 SQL | Apache 2.0 的 OceanBase CE 4.4.2 LTS（MySQL 模式，2881）与 TiDB 8.5.8（4000，官方 PD／TiKV／TiDB 镜像锁定 OCI digest，禁覆盖）。 |
| 专用介质 | openGauss 6.0.6 LTS（Apache 2.0）、KingbaseES PG 模式、达梦 DM8 的平台、授权和测试限制见[CPU 架构](#cpu-架构自适应)。 |
| 存储与计算 | MinIO、ClickHouse（9000／8123）、MongoDB（27017）、Redpanda（Kafka 29092）。Spark 日常只启 Master／Worker，无 Thrift 和固定视图。 |

Business 的 Doris all-in-one 服务是固定单 FE、单 BE 的本地开发拓扑，FE 因此固定使用 `force_olap_table_replication_num=1`。生产 Doris 集群不复用该单节点配置，应按实际 BE 数量和容灾策略设置副本数。

Doris 的 BE 公布稳定主机名 `host.docker.internal`，宿主机须配置 `127.0.0.1 host.docker.internal`，仅 Doris 容器将该名称解析到自身回环地址，其他容器使用 Docker Desktop 宿主网关解析；笔记本换网不修改引擎地址。FE 的 MySQL/HTTP 端口继续由 `DORIS_FE_PORT`/`DORIS_FE_HTTP_PORT` 指定，BE 四个端口固定内外一致，不能自动改选。`doris/init.sh` 复用官方启停入口，已有单 BE 通过 `MODIFY BACKEND ... HOSTNAME` 原地迁移，保留 Backend ID、已有表与数据卷；不使用 DROP/ADD 重建已有节点。健康检查必须确认 FE 可查询、唯一 BE 的地址正确且 Alive。应用部署调整由用户执行 `bash business/scripts/restart.sh -doris`；普通 `start` 不接管已运行的旧配置容器。

首次初始化通过 FE 自身提供的 [PROC 节点目录](https://doris.apache.org/docs/2.1/sql-manual/sql-statements/system-info-and-help/SHOW-PROC/) 读取 Backend 登记事实，不能在注册 BE 前依赖需要可用 BE 执行的元数据查询。MySQL 批处理客户端在空结果时不输出表头；以查询退出状态区分失败与空目录，只有查询成功且目录为空时才首次登记 BE。独占 Hosted Spark 表发布门禁验证新库初始化、重复登记保留 Backend ID 和连接器写入；历史 IP 地址迁移与反例由 `make test-business-config` 的确定性夹具覆盖。本机已有 Backend 10004 的迁移另已完成真实重启验证，不把它计为 Hosted 迁移覆盖。

**关键特性**：
- ✅ 独立部署，无依赖
- ✅ CPU 架构自适应（ARM64/AMD64）
- ✅ PostGIS 空间数据支持
- ✅ MySQL 全二维几何族、SRID 与空间索引测试数据
- ✅ Oracle `MDSYS.SDO_GEOMETRY`、完整二维几何族、SRID、空间索引与 EWKB 读取测试数据
- ✅ Oracle ARCHIVELOG、LogMiner 专用 common user、普通表与 Oracle Spatial CDC readiness
- ✅ 幂等启动脚本
- ✅ 模块化启动（按需启动服务）
- ✅ Business Kafka 与 ADDP Infra Kafka 物理隔离

## 瀚高 V4.5 本地业务库

瀚高使用已确认的社区镜像 `qiuchenjun/hgdb-see:4.5.10.3`，固定 OCI 摘要 `sha256:e4dd0ac4877c3a8818ec4cef68108be8d54c410782a6248a01257ea66dd49725`，不是官方镜像。默认匹配 Docker Server 架构。Linux ARM64 已完成本机原生验证；Linux x86_64 已通过 GitHub Hosted [HighGo T4 验收](https://github.com/pampa0629/addp/actions/runs/38884152132)，覆盖普通业务账号与 TLS、四表目录和关系元数据、Console 预览及两轮 PG → HighGo 覆盖同步，并核实一次性容器与匿名卷零残留。完整事实与范围见 [数据引擎扩展指南](../docs/spec/addp数据引擎扩展指南.md)。

`highgo` 为独立 Compose profile，不进入 `start.sh -all`。标准入口 `bash business/scripts/start.sh -highgo` 从 Business `.env` 读取 `HIGHGO_PASSWORD`、`HIGHGO_USER`、`HIGHGO_APP_PASSWORD` 和 `HIGHGO_PORT`，只管理 `business-highgo`，不调用 System API。数据库固定为原生 `highgo`，业务样例在 `addp_business` schema；以独立 `engine_type=highgo` 登记，不改登记为 PostgreSQL。

初始化复用固定镜像的服务启动流程，由仓库入口替换硬编码三权密码的初始化函数；三个管理角色的初始密码直接来自 `HIGHGO_PASSWORD`。仓库只挂载自己的幂等样例 SQL，不执行镜像的 `10_setup.sh`，因此不降低口令策略、关闭审计、创建高权限额外账号或用 SQL 字符串拼接密码。保留 SM3，TCP 仅接受 TLS；仅发布 `127.0.0.1:${HIGHGO_PORT:-5866}`，数据保存在独立 `highgo_data` 卷。此本地开发路线不代表生产许可或完整瀚高能力认证。

```bash
# 在 business/.env 中设置独立的 HIGHGO_PASSWORD 和 HIGHGO_APP_PASSWORD，端口默认 5866。
bash business/scripts/start.sh -highgo
bash business/scripts/highgo.sh status
bash business/scripts/stop.sh -highgo
# 如需重启，由用户执行：
bash business/scripts/restart.sh -highgo
```

三权管理员密码 `HIGHGO_PASSWORD` 只在建卷时写入，已有卷不自动轮换。首次建卷和每次标准启动由 `highgo/init/01-business.sh` 初始化普通 `HIGHGO_USER`（默认 `business`）、schema 和样例。账号带管理属性或已有角色成员关系即拒绝。业务账号持有样例，旧 SYSDBA 探针只改属主。

- `HIGHGO_APP_PASSWORD` 与管理密码独立。可登录则不改，配置变化由 `syssso` 轮换。创建与轮换均经 stdin 绑定原生 `psql` 变量并正确引用标识符与字面量，口令不进参数、临时文件或诊断。
- `HIGHGO_APP_VALID_UNTIL` 留空保留原生有效期，仅经明确确认才可为业务账号设 `infinity`，不改全局策略。容器归属冲突、端口被占或 SQL 健康失败即报错，停止容器保留卷。

业务样例由普通账号在 `addp_business` 中持有：探针 `addp_engine_probe` 1 行、客户 `customers` 3 行、商品 `products` 3 行、订单 `orders` 3 行、订单明细 `order_items` 4 行。字段与 Kingbase 普通关系样例一致，编号使用 `HG-` 前缀；保留主键、业务唯一键、三条外键及订单客户／更新时间索引，订单合计与明细合计均为 `6795.50`。整个样例 SQL 在一个事务中执行；重复初始化按固定主键更新这些受管理样例，保留额外记录，不删除或重建表。样例仍由唯一 `highgo/init/01-business.sh` 执行，首次建卷与已有卷共用此路径。

`make test-business-config` 覆盖 profile 隔离、固定镜像、回环端口、独立数据卷及初始化回归，已纳入 `make test-platform` 和现有 Platform CI。确定性回归验证三行密码文件、失败清理、拒绝空值／换行口令、SM3/TLS HBA 及数据卷复用；不等同于原生数据库运行验收。用户启动后需核验版本、TLS、样例及业务密码登录。System 使用同一数据库身份登记；已有 Engine 只更新业务账号凭据。

**本机特例**　Engine 29（HighGo 4.5 aarch64，20250227）以普通 `business` 持有 schema 和探针，SM3／TLS 1.3 登录通过。仅旧卷 `business`、`sysdba`、`syssso`、`syssao` 的 `rolvaliduntil=infinity`，新卷沿默认策略。管理口令只存忽略的 `0600 business/.env`。JSONB 地址忽略键序和空白，端口变更仍须确认。

- `SYSDBA` 对 `public.hg_t_audit_log` 有 SELECT ACL 仍不能 COUNT。插件过滤该项、未预加载的 `pg_stat_statements` 与 `pg_buffercache`，不删对象、扩权或关闭审计。
- Engine 29 深扫五项，Manager 对照原生 11 个具名约束与 10 个索引，含三条外键、`updated_at,id` 顺序和 `order_id,product_id` 唯一键。普通表不生成分区事实，RANGE／LIST／HASH 与子分区仅原生验证。
- PG Engine 2 → HighGo 有界快照。任务 13 首次 replace（`86e59858-424d-41cb-a6e6-59c6cad34f66`）预检误报支持，缺 ResourceDeleteProvider，读写前失败，执行详情未显示已记录错误，待观测 Owner 核对。append（44575）保留验收表 `addp_business.orders_from_pg_20261015_ac48d5`，重跑会追加，不能当幂等刷新。任务 14 声明删除能力后 replace（44581）替换哨兵行。两次成功均为 3 行 7 字段、金额合计 `6795.50`，与原生逐值一致。未验 upsert、增量或 CDC。

`scripts/test/common-postgres-gate.sh --test highgo-write --highgo-native` 验证建表、COPY／INSERT、精确类型、Abort 与回滚，随机 schema 零残留。`make test-highgo-online-runner` 只验编排。手工 `make test-online ONLINE_SUITE=highgo-consumer-flow` 的身份、范围、覆盖写入和清理见[瀚高消费验收](../docs/spec/testing/scenarios/关系型引擎消费验收.md#highgo-consumer-flow)，本机结果不计 Hosted。

## 快速开始

### 容器重启策略

Business 的常驻服务通常使用 `restart: unless-stopped`。Docker 重启时恢复此前运行的容器。用 `stop.sh` 显式停止后，按需执行相应的 `start.sh` 命令重新启用。修改 Compose 后，已有容器在下一次由标准入口重建时采用新策略。Docker 自动恢复沿用原容器配置，服务就绪以健康检查和实际读取为准。

| 服务 | 策略与依据 |
| --- | --- |
| Polaris 和专用 PostgreSQL、StarRocks、GaussDB | `unless-stopped`。首次部署使用独立 profile，后续沿用持久卷。StarRocks 和 GaussDB 的容器入口会校验已有卷的初始化标记及账号。 |
| Polaris Bootstrap、HDFS 样例初始化 | `no`。一次性任务，成功后退出。 |
| Trino、瀚高 | `no`。Trino 在宿主启动脚本中检查部署批准地址、配置和证书。瀚高对已有卷的普通账号权限校验及样例初始化也由宿主脚本执行。 |
| 金仓、达梦 | `no`。无持久卷的临时测试实例，由各自脚本创建、初始化和清理。 |

### 默认启动（PostgreSQL + MinIO）

```bash
# 1. 配置环境变量
test -f .env || cp .env.example .env
# 编辑 .env 修改密码

# 2. 启动服务
bash scripts/start.sh

# 3. 验证服务
docker compose ps
```

### 按需启动特定服务

```bash
# 启动所有服务
bash scripts/start.sh -all

# 只启动 ClickHouse
bash scripts/start.sh -clickhouse

# 只启动 SuperMap SDX+ for PostgreSQL 专用实例
bash scripts/start.sh -supermap-postgresql

# 只启动 MongoDB
bash scripts/start.sh -mongodb

# 只启动 MySQL，并幂等初始化专用 CDC 用户
bash scripts/start.sh -mysql

# 只启动 OceanBase CE，并幂等初始化可查询样例
bash scripts/start.sh -oceanbase

# 只启动 TiDB 三组件，并幂等初始化可查询样例
bash scripts/start.sh -tidb

# 只启动 openGauss，并幂等初始化可查询样例
bash scripts/start.sh -opengauss

# 启动 License 受控的 disposable KingbaseES 样例；必须独立使用且不进入 start.sh -all
bash scripts/start.sh -kingbase

# 在 ARM64 Docker 中启动 DM8 官方介质技术夹具；必须独立使用且不进入 start.sh -all
bash scripts/start.sh -dameng

# 只启动 Oracle，并幂等初始化普通表与 Spatial 样例
bash scripts/start.sh -oracle

# 只启动业务 Redpanda，并幂等初始化只读 Engine 账号
bash scripts/start.sh -redpanda

# 启动 ClickHouse + MongoDB
bash scripts/start.sh -clickhouse -mongodb

# 启动 PostgreSQL + MinIO + ClickHouse
bash scripts/start.sh -postgres -minio -clickhouse
```

本地启动 PostgreSQL、MySQL、MinIO 时，脚本会检查首选宿主机端口；首次冲突时自动选择空闲端口，并把成功启动的实际映射写入忽略版本控制的 `.business-state/ports.env`。后续重启沿用该端口，避免已登记的 Engine Instance 身份漂移；固定端口再次被占用时启动会明确失败。容器内部端口保持不变。本机开发注册引擎时使用 `127.0.0.1:实际宿主机端口`，同一 Docker 网络中的服务使用 `business-*` 服务名与固定内部端口。

Business bridge 网络由标准启动脚本创建并保留，网段记录在 `.business-state/network.env`。OceanBase 单节点的旧数据依赖首次部署时的容器内网 IP；标准启动脚本只读其 OBD 配置，并在重建容器前恢复同一地址。地址冲突或网段丢失时会拒绝启动，不迁移或重建旧数据；其他引擎仍使用服务名，不依赖容器 IP。

OceanBase 的 `observer/run` 使用 tmpfs 保存 PID 与 socket；它们不进入持久数据卷，容器重建不会误用上次进程的 PID。

`-nfs` 使用 macOS 系统 NFS。已有正确导出且服务正在运行时可直接复用；首次配置仍需使用 `sudo bash scripts/start.sh -nfs`。

## 目录结构

从 [Compose 配置](docker-compose.yml)、[环境模板](.env.example)和[管理脚本](scripts/)查实际部署。各引擎子目录维护自己的镜像、初始化及样例，OceanBase、TiDB、openGauss、Kingbase 和 DM8 的 `init.sql` 幂等准备探针与普通表。DM8 的 `Containerfile`、`install.xml` 和 `startup.sh` 负责 ARM64 安装及前台启动。

[脚本说明](#脚本说明)区分常驻实例、独占门禁和 Online 夹具。栅格 `online-raster-minio-fixture.py` 另负责隔离 MinIO、发布后清理故障代理及原生像元和 COG 校验。

## 架构说明

### 与 ADDP 系统库的区别

系统库保存账号、资源配置、任务定义等平台事实。Business 保存业务表、文件及独立测试数据。核对 Compose 项目、网络、实例和卷归属后再操作，不按端口猜测归属。各服务默认值见[概述](#概述)和 [Compose 配置](docker-compose.yml)。

### CPU 架构自适应

启动脚本按架构选 PostGIS 15／3.4，ARM64 用 `imresamu/postgis-arm64:15-3.4`，AMD64 用 `postgis/postgis:15-3.4`。以下专用引擎不使用第三方替代镜像。

- **openGauss**　`scripts/lib/opengauss-official-media.sh` 固定 6.0.6 双架构官方 tar 地址及 SHA-256。Business／T2 只认发布认证的 Linux x86_64，加载 `opengauss:6.0.6`。MOT 要求有效 NUMA，macOS Docker Desktop 两种架构均会启动失败。本机巡检不启动，实库结果只认 Linux Job。
- **KingbaseES**　`scripts/lib/kingbase-official-media.sh` 固定 V9R1C10 `V009R001C010B0004` 双架构官方 tar、MD5 和 ADDP SHA-256，按宿主 CPU 加载为中性镜像。独立无卷 profile 由 `scripts/kingbase.sh` 依次 create、注入 License、start。介质及 License 不进仓库、Compose、日志或归档。macOS ARM64 仅功能评估，90 天试用不作可重复门禁。正式 T5／T2／T4 仅 owner-managed Linux x86_64 正规授权，GitHub Hosted 不承担。

达梦 DM8 只使用 `dm8_20260708_HWarm920_kylin10_sp1_64.zip`，外层 ZIP SHA-256 为 `d6871147cd4a04e1595d9dedf9d05245c55b17bff2ae738dded37fe568df9824`，内层 ISO SHA-256 为 `2a8a4844527e901718a88b4c747d7fd44460bcb2a862956bba98146760b8423e`，同介质官方 Go 驱动 ZIP SHA-256 为 `96516ecd7c9ec3c405109b81135f2c9d87ed0631632e99cd2de0e06f03b1392e`。`bash scripts/start.sh -dameng` 仅接受 Docker Server `linux/arm64`，在本机从官方介质构建 `addp/dameng:dm8-20260708-arm64` 并启动无卷 `dameng` profile；不会上传、归档或重分发介质、驱动与镜像。该介质面向鲲鹏 920/麒麟 10 SP1，本机 Ubuntu ARM64 容器只属于非认证 ABI 技术验证；内置试用授权固定于 2027-07-07 到期，不能作为长期门禁或通过重建重置。System 可在 macOS 开发模式登记 `engine_type=dameng`，但宿主进程不执行连接测试；真实 Provider T2/T4 从运行中的 Business 镜像提取并校验官方驱动后，在 Linux ARM64 Docker 内执行。

## 脚本说明

### scripts/start.sh - 启动服务

```bash
bash scripts/start.sh
```

**功能**：检查配置、检测架构、启动服务、验证健康状态、安装 PostGIS
**特性**：幂等执行（可重复运行）

`-supermap-postgresql` 启动的 `business-supermap-postgresql` 使用独立 volume 和原生 PostgreSQL 15 镜像。启动脚本会拒绝已安装 PostGIS 的实例；SuperMap `sm*` 系统表只能在 System 中通过 `SuperMap SDX+ for PostgreSQL` 高危启用入口，由 `supermap_workflow` 的 SDK 算子创建。

启用 MySQL 时，脚本还会在数据库 ready 后执行 `mysql/init-cdc.sh`。该脚本每次都创建或更新 `${MYSQL_CDC_USER:-addp_cdc}@%`，并将权限收敛为 Debezium 所需的最小权限集，因此已有数据卷也会生效。连接 MySQL CDC Engine 时使用 `.env` 中的 `MYSQL_CDC_USER` 和 `MYSQL_CDC_PASSWORD`，不要使用 root。

`bash scripts/start.sh -oceanbase` 启动官方 OceanBase CE 固定 LTS 镜像，并通过纯 SQL 脚本幂等初始化 `${OCEANBASE_DATABASE:-business}`。样例包含连接探针表，以及与 MySQL 普通业务样例对齐的 `customers`、`products`、`orders`、`order_items` 四张关联表，覆盖主外键、唯一约束、索引、Decimal、JSON、布尔和微秒时间字段；当前支持非空间 InnoDB 基表的 bounded watermark 一致性读取、安全建表、可空列增量演进、事务性分批 insert、覆盖策略所需的精确目标表删除，以及按显式非空稳定键执行的事务性幂等 upsert。该容器不初始化或声明空间、CDC 或 Oracle 模式能力，是 `MODE=mini` 的单机测试形态，建议预留至少 2 CPU / 8 GB 内存，不用于生产部署。System 中必须注册为 `engine_type=oceanbase`，容器内连接地址为 `business-oceanbase:2881`，默认账号为 `root@test`；不要登记为 MySQL。

OceanBase Provider 的唯一 T2 入口是仓库根 `make test-common-oceanbase`。对当前 Business 容器验证时，显式传入 `ADDP_TEST_OCEANBASE_HOST`、`ADDP_TEST_OCEANBASE_PORT`、`ADDP_TEST_OCEANBASE_USER` 和 `ADDP_TEST_OCEANBASE_PASSWORD`；门禁固定使用名称含 `disposable` 的专用 database，覆盖连接、实时目录、字段与统计 Facts、BatchRead、可执行查询样例、命名参数、受控只读事务，以及非空间普通表的 bounded watermark resume 和 prepare/session/delete/upsert 写入契约。测试生命周期创建并删除该 database，各用例只清理自己拥有的 gate 表，不读取或修改上述固定业务样例。

`bash scripts/start.sh -tidb` 启动 PingCAP 官方 TiDB 8.5.8 三组件，并幂等初始化 `${TIDB_DATABASE:-business}`。样例包含连接探针及 `customers`、`orders` 普通关系表；System 中必须注册为 `engine_type=tidb`，宿主机连接 `localhost:${TIDB_PORT:-4000}`，容器网络连接 `business-tidb:4000`，默认账号 `root`、空密码。镜像在 Compose 中直接固定版本和 digest，不接受环境变量覆盖。首版只开放经真实 T2 验证的非空间目录、查询、bounded watermark 和普通表写入能力，不声明 MySQL replication、TiCDC、空间或分区变化应用。

TiDB Provider 的唯一 T2 入口是仓库根 `make test-common-tidb`。门禁拥有独立的无卷三组件 Compose project，创建并删除名称含 `disposable` 的 database，覆盖真实目录/Facts、参数查询、BatchRead、Snapshot Isolation 下的 bounded watermark resume，以及 prepare/session/delete/upsert；成功、失败和中断均执行 `down --volumes --remove-orphans` 并验证容器零残留。同一 owner 脚本可在 Linux x86_64 GitHub Hosted 和 macOS Docker Desktop 执行。

`bash scripts/start.sh -opengauss` 启动官方 openGauss 6.0.6 LTS 介质并幂等初始化 `${OPENGAUSS_DATABASE:-business}`。样例与 MySQL/OceanBase 的普通业务域一致，包含 `customers`、`products`、`orders`、`order_items` 和连接探针，覆盖主外键、唯一约束、复合索引、Decimal、Boolean 与时间字段。System 中必须注册为 `engine_type=opengauss`；宿主机连接 `localhost:${OPENGAUSS_PORT:-5435}`，容器网络连接 `business-opengauss:5432`，固定账号 `gaussdb`。不得登记为 PostgreSQL，也不得据 PG 兼容性宣称 PostGIS、CDC 或 PostgreSQL 扩展能力。

`bash scripts/start.sh -kingbase` 在 owner-managed Linux x86_64 主机启动 `kingbase` Compose profile 下的无卷 KingbaseES PG 模式容器，并反复执行 `business/kingbase/init.sql` 收敛探针、`customers`、`products`、`orders` 与 `order_items` 样例。调用前必须从 owner-only 当前 shell 注入 `KINGBASE_PASSWORD`、`ADDP_KINGBASE_LICENSE_FILE` 与 `ADDP_KINGBASE_LICENSE_SHA256`；可选覆盖 `KINGBASE_DATABASE`、`KINGBASE_USER` 与 `KINGBASE_PORT`。该选项必须独立使用，且不属于 `-all`。System 中必须注册为 `engine_type=kingbase`，宿主机连接 `127.0.0.1:${KINGBASE_PORT:-5436}`。停止和重启分别使用 `bash scripts/stop.sh -kingbase`、`bash scripts/restart.sh -kingbase`；状态检查使用 `bash scripts/kingbase.sh status`。停止会删除本轮容器并验证零残留。

`bash scripts/start.sh -dameng` 在 ARM64 Docker Server 上构建并启动 DM8 官方介质数据库，反复执行 `business/dameng/init.sql` 收敛 `ADDP_ENGINE_PROBE` 与 `ADDP_RELATIONAL_SAMPLE`。宿主机连接为 `127.0.0.1:${DAMENG_PORT:-5236}`，固定 disposable 测试用户由脚本创建；System 以 `engine_type=dameng` 登记该端点。停止使用 `bash scripts/stop.sh -dameng`，状态检查使用 `bash scripts/dameng.sh status`；停止会删除本轮容器并验证零残留，本地镜像与官方介质缓存由显式清理或 T5 owner 门禁回收。

### scripts/online-workbench-mysql-fixture.sh - Workbench T4 MySQL Fixture

以下 Workbench、OceanBase、Security/Transfer 夹具只供 `ADDP_ONLINE_HOST=1` 的 macOS 专用 Runner，不读写 `business/.env`，禁止个人环境调用。TiDB 和 MinIO 按各自场景选 Runner。

Workbench 仅接收仓库外 `ADDP_ONLINE_WORKBENCH_MYSQL_*`，只重建 `business/mysql` 所属 `business-mysql` 的确定性数据。预置引擎账号仅授 SELECT。

```bash
bash scripts/online-workbench-mysql-fixture.sh start
bash scripts/online-workbench-mysql-fixture.sh status
bash scripts/online-workbench-mysql-fixture.sh stop
```

### scripts/online-oceanbase-consumer-fixture.sh - OceanBase 消费链路 T4 Fixture

仅接收仓库外 `ADDP_ONLINE_OCEANBASE_*`。`business/oceanbase` 使用 `oceanbase/oceanbase-ce:4.4.2-lts`。start 将 `addp_online_consumer_source` 恢复到 5 行 watermark 基线并清空同构目标，advance 改 1 行增 1 行，stop 在移除前恢复基线，含失败和中断。预置 `engine_type=oceanbase` 须指向同一端点，夹具不管理引擎登记。T4 由 Meta 定位目标，Manager、Develop、Service 比较 Transfer 结果。

```bash
bash scripts/online-oceanbase-consumer-fixture.sh start
bash scripts/online-oceanbase-consumer-fixture.sh advance
bash scripts/online-oceanbase-consumer-fixture.sh status
bash scripts/online-oceanbase-consumer-fixture.sh stop
```

### scripts/online-tidb-consumer-fixture.sh - TiDB 消费链路 T4 Fixture

GitHub Hosted Linux 隔离套件复用 T2 的固定镜像和无卷 PD/TiKV/TiDB 拓扑。夹具生成当轮引擎描述，初始化 5 行源表和空目标表，推进两行 watermark；节点授权的已有表、新增表和跨库对照使用独立数据库。停止后检查容器、网络和卷零残留。

```bash
bash scripts/online-tidb-consumer-fixture.sh start
bash scripts/online-tidb-consumer-fixture.sh advance
bash scripts/online-tidb-consumer-fixture.sh status
bash scripts/online-tidb-consumer-fixture.sh stop
```

### scripts/online-manager-minio-fixture.sh - Manager 内部产物血缘 T4 Fixture

仅 `ADDP_ONLINE_HOST=1`，内部产物用 Hosted Linux x86_64，混合检索用 macOS 专用 Runner。脚本只接收仓库外 `ADDP_ONLINE_MANAGER_MINIO_*`，不碰 `business/.env` 或 Infra MinIO。个人环境禁用。Hosted 无需本机 NFS 或永久引擎，退出销毁独立 `business/minio` 容器、网络及卷。

Python 标准库在临时目录生成 LAS 1.2 三点 EPSG:3857，另发布仓库三页 PPTX。仅混合检索发布专用 JPG。模型路径为固定夹具协议，Business 不安装解析器或生成解析元数据。[文件与预览验收](../docs/spec/testing/scenarios/Manager文件与预览.md)另核消费结果。

- DAE／3DS 本地生成 `model3d/dae/model.dae` 和 `model3d/3ds/model.3ds`，各含带 UV 的 1×2 三角形，引用同目录 `texture.png`，DAE 用厘米。
- `business/fixtures/manager/addp_online_model_fixture.*` 中 IFC 为 Model3D 预检的 IFC4 米制立方体。单体 OSGB 由 `docker/converter/tests/osgb_compression_smoke.cpp` 的 `generate ... dxt5` 生成，zlib、8×8 红色 DXT5 贴图和带 UV 三角形，无第三方数据或开发容器。
- `addp_online_model_fixture.skp` 用 OpenSKP 1.3.0 `create()`，三角形英寸坐标 (0,0,0)、(1,0,0)、(0,2,0)，双面同一内嵌 4×4 彩色 PNG。两实例共享网格，第二个沿 X 移 2 英寸。复制到 `model3d/skp/model.skp`，GLB 米制尺寸 [0.0762,0,0.0508]，贴图 SHA-256 `3168c3aa8cd3338d29b9ca74ee6794a2290b69d4da04d0869788187cb6ac4cf3`。
- `addp_online_model_fixture.max` 为 Stanislas Dolcini（StanleySweet）分享的未修改 0 A.D. 马模型，[CC-BY-SA-3.0](https://creativecommons.org/licenses/by-sa/3.0/legalcode)，来自 [io_scene_max issue 1](https://github.com/nrgsille76/io_scene_max/issues/1) 的 [horses.zip](https://github.com/user-attachments/files/15525512/horses.zip)。SHA-256 `916714595bf7a2953264b8afaafe339fa60bdb4944b4664f6802ccb288190653`。`addp_online_max_texture.png` 是 ADDP 自建红色 4×4 PNG，复制为 `max/texture.png` 并显式映射源 bitmap。未验原贴图、动画或骨架保真。
- `addp_online_model_fixture.fbx` 原件 `engines/model3d-workflow/tests/fixtures/mesh/static-two-triangles.fbx` 含两个静态网格，Binary 7400，13740 字节，SHA-256 `7d585849dadf512d973a0262bd1ef9bc6e1d105b15596e99b50cdb864d06ef30`。格式侧固定几何与材质基准，消费层不修补或重导出。旧 Assimp box 缺颜色索引，不能作严格正例。

```bash
bash scripts/online-manager-minio-fixture.sh start
bash scripts/online-manager-minio-fixture.sh status
bash scripts/online-manager-minio-fixture.sh stop
```

### scripts/online-security-transfer-fixture.sh - Security/Transfer T4 Fixture

复用 PostgreSQL Online Fixture 准备固定目标表，独立 `business-mongodb` 幂等建立 3 条合成文档与只读账号。预置 MongoDB 引擎只能用只读账号，root 仅供夹具生命周期使用。

```bash
bash scripts/online-security-transfer-fixture.sh start
bash scripts/online-security-transfer-fixture.sh status
bash scripts/online-security-transfer-fixture.sh stop
```

**Hosted 独占夹具**　以下场景由 GitHub Hosted Ubuntu x86_64 手动部署，复用 `make test-online`，退出销毁当次资源。

- [Manager 内部产物](../docs/spec/testing/scenarios/Manager文件与预览.md#manager-internal-artifact-lineage)由 `scripts/test/online-hosted-manager-gate.sh` 建最小权限身份、Business MinIO 和真实 Runtime。
- [Transfer SQL ETL 与血缘](../docs/spec/testing/scenarios/TransferSQL与血缘验收.md#transfer-relational-sql-etl)由 `scripts/test/online-hosted-transfer-gate.sh` 编排。`scripts/online-transfer-relational-sql-etl-fixture.sh` 创建 tmpfs PostgreSQL、五行源表和仅读源／建目标的账号，owner-only 描述交 System 登记。核物理结果和零残留，不接管本地实例或读 `business/.env`。

### mysql/test-data.sh - MySQL Spatial 测试数据

```bash
bash scripts/start.sh -mysql
bash mysql/test-data.sh
```

该脚本幂等重建普通业务表，以及 `POINT`、`LINESTRING`、`POLYGON`、`MULTIPOINT`、`MULTILINESTRING`、`MULTIPOLYGON`、`GEOMETRYCOLLECTION`、通用 `GEOMETRY`、多几何列和 3857 样例，并校验几何有效性与空间索引。测试数据只允许显式执行，不挂接 `scripts/start.sh -mysql`，避免启动业务数据库时破坏已有数据。

### Oracle Spatial 测试源

Oracle 必须使用常规镜像 `gvenzl/oracle-free:23`。官方 `-slim` 镜像会卸载 Oracle Spatial 和 Oracle Locator，不能通过用户授权或普通初始化 SQL 恢复。

`bash scripts/start.sh -oracle` 在 CDC 准备完成后执行一次样例初始化。按主键补齐缺失样例并保留已有行的业务值，覆盖普通表、`CUSTOMER_LOCATIONS` 点要素表和 `SPATIAL_FEATURES` 综合空间表，并验证：

- `MDSYS.SDO_GEOMETRY` 可用；
- `Point`、`LineString`、`Polygon`、`MultiPoint`、`MultiLineString`、`MultiPolygon` 和 `GeometryCollection` 均可转换为标准 WKB；三维 `SDO_GEOMETRY` 由 Oracle `TO_GEOJSON` 保留 Z 后再由 Transfer 归一化为 EWKB；
- `USER_SDO_GEOM_METADATA` 中存在 SRID 4326 元数据；
- 两张空间表均具有 Oracle Domain Spatial Index。

已有 `business_oracle_data` 如果由 `-slim` 镜像创建，推荐重建该 Business Oracle volume，避免在已裁剪的数据库字典上手工补装组件。该操作会删除现有 Business Oracle 数据，执行前必须确认其中没有需保留的数据：

```bash
docker compose -f business/docker-compose.yml stop oracle
docker compose -f business/docker-compose.yml rm -f oracle
docker volume rm business_oracle_data
cd business && bash scripts/start.sh -oracle
```

### Oracle CDC 测试源

`bash scripts/start.sh -oracle` 会在数据库 ready 后执行 `oracle/init-cdc.sh`，幂等启用 `ARCHIVELOG`、force logging、minimal supplemental logging，并创建 `${ORACLE_CDC_USER:-C##ADDP_CDC}` LogMiner 专用 common user。`CUSTOMERS`、`CUSTOMER_LOCATIONS` 和 `SPATIAL_FEATURES` 由 `init.sql` 幂等启用 `SUPPLEMENTAL LOG DATA (ALL) COLUMNS`，分别作为普通字段、单一 Point 和混合二维几何族 CDC 样例。Oracle Engine 使用 schema owner 的 business 主账号做 Catalog/读取，并供 Transfer 创建 generation-owned Spatial WKB/GeoJSON 镜像表、行级触发器和 DDL guard；XYZ 场景使用 GeoJSON CLOB 保留 Z，Transfer 最终仍输出 EWKB。System 的 `connection_info` 另存 `cdc_database_name`、`cdc_user` 和加密的 `cdc_password`，LogMiner 不复用业务账号或 SYS。

启用 Redpanda 时，脚本会创建或轮换 `${BUSINESS_KAFKA_READER_USERNAME:-addp_transfer}` 的 SCRAM-SHA-256 密码，并只授予读取 Topic、消费组和描述集群所需权限。System 中统一注册为 `engine_type=kafka`，连接 `localhost:${BUSINESS_KAFKA_PORT:-29092}`；不要注册 `addp-redpanda` 的 Infra Kafka 地址。

### scripts/stop.sh - 停止服务

```bash
bash scripts/stop.sh
```

停止所有业务库服务。

### scripts/restart.sh - 重启服务

```bash
bash scripts/restart.sh
```

检测架构、清理旧镜像、重启服务（幂等）。

### Spark 计算集群

`bash scripts/start.sh -spark` 启动 Standalone Master 和默认 Worker；标准入口检查 Master 的原生集群状态和在线 Worker，超时返回失败。集群本身不提供 ADDP 存储目录，不创建示例表／视图，也不开放 Thrift 11000端口。真实业务数据继续由 PostgreSQL、MySQL、HDFS 等源引擎保存，Spark 通过运行时执行计算。已有 System 连接与任务不由 Business 脚本自动改写；登记迁移和查询接口的实际完成范围见 [Spark 用户手册](../engines/spark-workflow/docs/spark-user-guide.md)。

## 常用操作

### 查看日志

在 `business/` 运行 `docker compose logs -f postgres`。替换为实际服务名，如 `supermap-postgresql`、`minio`、`clickhouse`、`mongodb`、`oceanbase`、`tidb`、`business-redpanda`、`doris-fe` 或 `spark-master`。

### 数据备份

PostgreSQL 默认账号与库名的逻辑备份示例。先核容器、账号、目标库和私有输出路径。命令成功后仍须隔离试恢复。MySQL、RustFS 见[业务数据备份](../scripts/infra/docs/备份恢复与搜索迁移.md#mysql-与-rustfs-的业务数据备份)。

```bash
docker exec business-postgres pg_dump -U business business > backup.sql
```

### PostGIS 验证

```bash
docker exec business-postgres psql -U business -d business -c "SELECT PostGIS_Version();"
```

## 生产部署

### 1. 部署到服务器

按[部署指南](../docs/guide/addp部署和开发步骤.md#第五步-生产模式)准备与当前版本配套的脚本和配置。保留仓库相对路径及所选引擎依赖，进入目标机 `business/` 按[快速开始](#快速开始)配置并单独启用获准服务。专用测试镜像及临时许可不作生产部署依据。

### 2. 安全加固（必须！）

按引擎口令规则替换默认凭据，仅允许获准的 ADDP 访问。定期备份并演练恢复，监控卷容量。镜像按各引擎版本、摘要及许可约束更新，使用标准脚本限定重启范围，复核实际连接与读写权限。

## 故障排查

### 端口冲突

```bash
lsof -nP -i :5433           # 查看占用
# 修改 .env 中的 POSTGRES_PORT
```

### 架构不匹配

先按[CPU 架构](#cpu-架构自适应)核 Docker Server、镜像及介质。修正后按原选择运行 `bash scripts/restart.sh` 和相应选项。重启不能补齐 NUMA、许可或驱动。

### 数据恢复

保留原卷，先用[逻辑备份](#数据备份)在独立、可丢弃且已核对的空目标库恢复。将下面占位值替换为恢复环境的实际值。遇错停止，核结构、数据、约束、权限与业务读取后再安排切换。删卷重建会破坏原数据。

```bash
docker exec -i "$RESTORE_CONTAINER" psql -X -v ON_ERROR_STOP=1 -U "$RESTORE_USER" -d "$RESTORE_DB" < backup.sql
```

## 技术细节

`business-network` 使用 bridge。常驻服务按 Compose 配置持久化，临时容器例外见[重启策略](#容器重启策略)。镜像与架构以部署清单为准。MongoDB 7.0、Doris all-in-one 2.1.0、Spark 3.5.0。ClickHouse 使用 `clickhouse/clickhouse-server:latest`，须记录实际版本。MinIO `RELEASE.2025-10-15T17-29-55Z` 由 `scripts/infra/Dockerfile.minio` 从固定源码构建，含 `mc`。

## 常见问题

- **需要空间查询？** PostgreSQL 的 PostGIS 支持 Shapefile、GeoJSON 导入后的空间数据存储与查询。SDX+ 实例独立。
- **可以使用云服务？** RDS、S3、OSS 等须按实际插件能力、身份与网络逐项验收。
- **可以重复执行？** 以各脚本声明为准。补缺初始化、重建独占夹具及凭据轮换的副作用不同。

## Elasticsearch

普通索引可按单个 DataItem 或递归服务根授权。读取要求扫描登记表型索引事实，跨服务验收以实际运行记录为准。

通过 `bash business/scripts/start.sh -elasticsearch` 按需启动官方 Elasticsearch 9.5.4 单节点，支持 ARM64 和 AMD64。停止和重启使用同目录 `stop.sh -elasticsearch`、`restart.sh -elasticsearch`，数据卷保留。镜像固定 manifest digest，内存上限 2 GiB。宿主机只开放回环 HTTP，启用 Basic 认证；远程环境使用 HTTPS，插件允许提供 PEM CA，验证服务器证书。

配置位于 `business/.env` 的 `ELASTICSEARCH_PORT`、`ELASTICSEARCH_PASSWORD`、`ELASTICSEARCH_READER_USER`、`ELASTICSEARCH_READER_PASSWORD`；实际端口查看 `business/.business-state/ports.env`。初始化使用管理员，仅创建/更新固定 ID 的样例记录，不删除已有索引；创建 `addp_orders.v1` 和空索引 `addp_empty.v1`，内容包括对象、nested、multi-field、数组、null、缺失字段和超出安全整数范围的 long。注册 ADDP 引擎时使用只读用户，该角色仅有 `addp_*` 的 `read` 与 `view_index_metadata`，以及 Spark 官方连接器版本与健康检查需要的 `cluster:monitor/main`、`cluster:monitor/health` 两项集群动作；没有写入、节点发现及集群配置权限。

本机标准 `scripts/utils/register-business.sh` 在 ES 容器运行时会读取实际端口并注册只读接入。System 新增 `elasticsearch` 引擎填写 `endpoint`、`user`、`password`，按需填写 `tls_ca_cert`。目录仅展示普通、打开、非隐藏的具体索引；Meta 获取 Mapping；Manager 读取文档；Develop 在选定索引后使用 `es_dsl`。首版不提供聚合、脚本、别名、数据流、跨索引查询或 Transfer 写入/同步。

Spark Workflow 的 `load` 通过具体索引 locator 读取，Spark 计算集群独立选择。公开 `array_fields=["tags"]` 声明普通数组字段，nested 自动映射为对象数组；源连接与索引名在执行时派生。首版固定官方 ES Spark 9.5.4 连接器，仅 HTTP Basic 开发实验接入，HTTPS 明确拒绝；不支持别名、data stream、隐藏索引、DSL、写回、流式或全 DAG 统一 PIT。JSON 摘要中超出 JavaScript 安全整数范围的 bigint 使用十进制字符串，计算内部保留原类型。

验证入口：`make test-business-config`、`make test-common-elasticsearch-unit`、`make test-common-elasticsearch`。后者创建独占容器、认证用户及样例索引，验证 Common、Manager、Meta 及真实 Spark Worker 的多分片读取、空索引、数组声明和大整数后删除容器、卷和网络，不使用现有 Business 实例。

手工 `make test-online ONLINE_SUITE=elasticsearch-consumer-flow` 由 `online-hosted-elasticsearch-gate.sh` 使用 Hosted Ubuntu 独占环境。独立登记，普通用户同一身份核 Console 与 API。临时增建普通、隐藏索引及别名，核系统索引、实时目录、Meta 与 System 裁决。撤权拒读且当前授权归零后才签下一笔整引擎读取权验自然到期。所有退出路径销毁本轮业务容器、Infra 和凭据。

[ES T4 37954898673](https://github.com/pampa0629/addp/actions/runs/37954898673) `ddaa982600608c94db56e04ac5ed130765cd77c1` 仅证明 HTTP Basic 只读。Meta 重扫、Manager 25 条文档与空索引、Develop DSL 及 ES → Spark 四节点工作流通过。产品镜像 ID、`python api_server.py` 及八次 Runtime 状态一致，独立 Master／Worker 完成 14 项任务，25 行合计 562.5，`9007199254740993` 保留字符串。五图归档，清理通过、Infra 零残留。未验 Spark HTTPS，新增授权断言另核。

## Business Redis

`bash business/scripts/start.sh -redis` 按需启动 Redis 7.2.13 单机；停止和重启使用 `stop.sh -redis`、`restart.sh -redis`，保留独立 `redis_data` 卷。镜像统一使用 Docker 官方发布的 ECR Public 多架构镜像并固定 OCI digest，支持 AMD64 和 ARM64，不复用 Infra Redis 容器、账号或数据。Business 首选回环端口为 `6380`，首次启动解析空闲端口，后续沿用 `business/.business-state/ports.env` 中的实际映射。

配置项为 `BUSINESS_REDIS_PORT`、`BUSINESS_REDIS_ADMIN_PASSWORD`、`BUSINESS_REDIS_READER_PASSWORD`，避免与 Infra `REDIS_*` 混淆。关闭匿名 default 用户，管理员为 `addp_business_admin`，只读用户为 `addp_business_reader`；角色使用显式命令白名单。该实例只开放 DB 0，读取账号可读取实例内全部业务 key，但不能执行写入、脚本、CONFIG、ACL 或 FLUSHALL。ACL 文件在容器 tmpfs 中由密码哈希生成；数据使用 AOF 持久化。

Business Redis 已健康但首次采集安装被拒时，核对 `business/.env` 中显式配置的 `BUSINESS_REDIS_ADMIN_PASSWORD` 与当前容器的管理员配置是否一致。[采集安装被拒的排查步骤](../scripts/infra/docs/指标中心与来源.md#business-redis-source-deployment-check)

启动后仅补齐缺失的 `addp:sample:*` 固定样例，包含 string、大整数计数、hash、list、set、zset、stream、TTL 和带非 UTF-8 字节的 key/value。重复初始化不重复追加 list/stream、不重置仍存在的 TTL、不删除或覆盖既有 key；样例出现不符的原生类型时先整体拒绝初始化。初始化脚本只能由管理员执行，不属于读取账号的查询能力。

System 按 ConnectionSpec 配 ACL、数据库和 TLS，注册脚本用实际端口和只读账号登记库 0。检测仅 SELECT、DBSIZE，不读写业务 key。Meta 按 `server → keyspace` 登记一个 `data_type=key_value` 数据集。Manager 有限预览用 `k:` 加无填充 Base64URL，实时读类型、长度和 TTL。SCAN 有预算且弱一致，COUNT 不保证条数，失败保留目录。不支持 Develop 查询、写入、迁移或 Cluster／Sentinel。

| 验证入口 | 范围 |
|---|---|
| `make test-business-config`、`make test-business-redis` | 配置与独占 Compose 实库分验。随机回环端口和密码，核认证、只读、原生类型与字节、初始化幂等、重启持久化，容器／卷／网络零残留。 |
| `make test-common-redis-unit`、`make test-common-redis` | 后者复用独占夹具，核 ACL、选库、拒绝、System 密码加密／脱敏及在线状态、扫描与原生预览。 |
| [Redis 消费](../scripts/docs/Online引擎与消费.md#redis-消费) | `make test-online ONLINE_SUITE=redis-consumer-flow` 手动 Hosted。扫描后先签精确 keyspace 读，移除两种办理凭据，页面验收后按原请求撤权。再独立核整引擎新增键、撤权与自然到期，见[键值门禁](../docs/spec/testing/Owner补充门禁.md#redis-键值数据集门禁)。所有退出路径回收本轮业务、Infra 和凭据。`make test-online-runner` 只验脚本。 |
| [运行 37169297656](https://github.com/pampa0629/addp/actions/runs/37169297656) · `7398d24d743b96316a338dce4a4b39675b979d7b` | 同租户普通用户在同一引擎重扫、预览九项，共十张 Console 图，仅证当版消费。 |
| [Redis 平台采集 Hosted T4 场景](../docs/spec/testing/scenarios/平台观测与语义生命周期.md#redis-自管接入专业观测与页面) | `platform-node-metrics` 选 `node_metrics_case=redis-engine-admission`，采样、专业页面和清理按独立回执认定。 |

## HDFS Simple 实验环境

[手动 Hosted 消费验收](../docs/spec/testing/scenarios/Spark与HDFS消费验收.md#hdfs-spark-consumer-flow)统一定义身份、页面与回读。业务侧复用 Worker T2 固定镜像和 Doris 唯一初始化，按 Run 独占库。`online-spark-table-oracle.py` 仅读原生五行、类型、表身份、DDL 与暂存状态。Develop 首建并自动扫描后才由准备者精确授权并撤出凭据。退出先验目标删除、零暂存，再销毁容器与卷。

Console 重扫须操作范围和深度确认框，核 POST 仅含 samples、基础扫描和强制识别。六个 bigint 汇总列在 Manager 按十进制字符串核验，Runtime 与复用按原生整数核验，不转换响应。

**扩展证据**　[运行 39067187419](https://github.com/pampa0629/addp/actions/runs/39067187419)（`f82b1f8904dc21bc6b17396073950f93bf2ca316`）核六服务与 Runtime 同源、独立租户普通用户重扫及四源预览（含中文、空格、百分号路径）。每源 20 行、金额 2100，JSON basic 未覆盖 deep 表格语义。PostgreSQL、两份 MinIO whole Parquet、MySQL／Doris 首建与覆盖、自动扫描、保表身份及 DDL、Spark 复用通过，五行含 bigint、Decimal(38,18)、null、空串与尾空格。20 张 Console 截图及浏览器回执，双库删表、零暂存，夹具、Runtime、Infra 清理通过。限 Simple／Standalone，未验故障注入。

该 Hosted 夹具使用 Linux host 网络，必须显式将 Doris 容器主机名 `doris` 映射到 `127.0.0.1`；只设置 `--hostname` 不会建立地址解析。FE 启用 FQDN 模式后会解析自身主机名，映射缺失时因 `UnknownHostException` 退出，而 BE 仍可能运行并等待心跳。因此就绪核验继续要求 FE 可查询且唯一 BE 为 Alive；失败归档保留 FE 启动初段、日志文件和主机名解析结果，不能通过延长等待或仅检查容器存活掩盖启动失败。

五行边界样例的物理列类型与生产建表映射一致：MySQL 为 `BIGINT / LONGTEXT / DECIMAL(38,18)`，Doris 为 `BIGINT / VARCHAR(65533) / DECIMAL(38,18)`。核验须精确匹配类型、符号、字符串容量及数值精度，不能把 Doris 的原生 VARCHAR 错当 STRING，也不接受任意字符串类型替代。物理核验子进程只将 JSON 回执写入 stdout，错误诊断保留在 stderr；凭据继续留在容器环境，不进入命令参数或归档。

该场景的隔离部署同时启动 Security，并将其纳入同提交服务预检；System 身份夹具在导出消费凭据前，通过既有 `--wait-protection-owners develop,manager` 核验新租户的持久保护投影已完成初始化。服务监听就绪不替代租户投影就绪；缺少 Security 或初始化失败须在业务验收前退出并清理，不增加消费用户权限，也不绕过 Manager／Develop 的保护门禁。

在仓库根运行 `bash business/scripts/start.sh -hdfs`，启动固定官方 Hadoop 3.5.0 NameNode 与 DataNode，并使用固定 Spark 3.5.0 容器幂等生成样例。数据保留在两个独立 volume；`stop.sh -hdfs`、`restart.sh -hdfs` 沿用同一标准生命周期，不重新格式化已有 NameNode。初始化只更新 `/addp/samples/orders.csv`、`orders.json`、`orders.parquet` 和根文件 `/addp/订单 100%.csv`；每份 20 条订单，金额总和 2100，其他业务文件不变。

本机 Docker Desktop 部署的 WebHDFS 首选端口 9870，原生 RPC 首选 8020；DataNode 数据端口 9866 与 HTTP 端口 9864 在容器内外保持一致。四个宿主端口均只绑定 `127.0.0.1`，DataNode 广播稳定主机名 `host.docker.internal`。宿主机需在 `/etc/hosts` 配置 `127.0.0.1 host.docker.internal`，容器继续使用 Docker Desktop 内置解析；标准入口在启动前验证宿主机映射。宿主机 Go 服务、Spark Driver 和容器 Worker 使用同一主机名访问 RPC 与 DataNode，换 Wi-Fi、VPN 或局域网 IP 后无需重绑端口或修改 System 连接。删除 `HDFS_SHARED_HOST` 和自动检测局域网 IP 的旧逻辑；四个端口冲突直接失败。其他部署由部署方提供实际可达的地址，不复用此本机部署的地址假设。

System 中选择独立 `hdfs` 引擎：填写启动输出的 `webhdfs_endpoint` 和 `rpc_uri`，`root_path=/addp`、`authentication=simple`、`user=addp_business_reader`。根目录不进入 locator；例如 `samples/orders.parquet` 保持 `type=file`。Spark 计算集群单独选择，源文件通过已授权 locator 在执行时派生原生 HDFS URI；任务不保存连接参数。Spark Workflow 部署设置 `HADOOP_USER_NAME=addp_business_reader`，Worker 使用同一应用用户；身份不符或 HDFS 保存请求会被拒绝。Simple 是开发实验的主体声明，首版不提供 Kerberos、HA、YARN、MapReduce 或 HDFS 写回。

**验证层级**

- `make test-common-hdfs-unit`、`make test-spark-workflow` 和 `make test-hdfs-online-runner` 只核契约与编排。`make test-common-hdfs` 用独占无宿主端口集群核 WebHDFS、格式、样例幂等、真实 Worker 三格式聚合、PostgreSQL 普通及空间结果事务保存、结构权限保留、失败回滚、行数回读和容器、卷、网络零残留。
- T4 的 `scripts/online-hdfs-spark-fixture.sh` 只在干净 Linux x86_64 上管理当次 host 网络 Hadoop、Spark、PostgreSQL 和 MinIO。Master／Worker 同一官方 digest。owner-only 描述交 System 登记，PostgreSQL 密钥与 seed SQL 仅存临时 secret 目录。独立准备 User 经正式批准只授 `results.hdfs_totals` 精确读取，核授权前拒绝、授权后通过。消费 User 无签发或委派权，写入不授读取。真实验收另核保存、扫描、血缘、预览及下游读取。

**Simple 只读基线**　两次均由同租户普通用户扫描、预览四文件，CSV／JSON／Parquet 各 20 行、金额 2100，Standalone Worker 完成 37 个任务，各有六张 Console 截图。

- 开发入口 [运行 37217772982](https://github.com/pampa0629/addp/actions/runs/37217772982)（`11bbacfd577cb568f22c47a0a9fe1a39fd3a70bc`）核 Develop 工作流详情，应用、业务及 Infra 零残留。
- 产品入口 [HDFS T4 37954899129](https://github.com/pampa0629/addp/actions/runs/37954899129)（`ddaa982600608c94db56e04ac5ed130765cd77c1`）核镜像 ID、`python api_server.py`、自动登记、八节点流程和连续八次状态一致。Business、Runtime、临时仓库按归属清理，Infra 零残留。

MinIO Parquet 成果沿用上述同一 T2/T4 入口。T2 另有两个独占 MinIO endpoint，验证同名 bucket 不串用连接、空成果读取、Magic Committer 提交、pending 记录中 upload ID 的精确取消及兄弟上传保留、记录缺失／损坏时保留证据；T4 在 System 正式登记当次 MinIO，连续两次发布到独立目录，核对 `table/parquet/whole`、自动扫描、精确血缘、Manager 预览和下游 Spark 读取，并复查第一份成果保持不变。MinIO 凭据不归档，不使用 Infra 的数据或凭据。此处描述验收契约，实际通过记录须对应当前提交的运行证据。

## Business FalkorDB

独立业务图实例使用固定 FalkorDB 4.20.6 镜像摘要、独立持久卷和随机凭据。先在 `business/.env` 配置 `BUSINESS_FALKORDB_PASSWORD`，然后运行 `bash scripts/start.sh -falkordb`；首选端口 `6381`，实际映射以标准启动输出为准。`stop.sh -falkordb` 停止容器并保留数据卷，`restart.sh -falkordb` 复用原数据和端口；属于 `-all`。System 以 `falkordb` 类型登记业务地址、用户 `default`、密码和 Redis DB `0`，不能登记 Ontology 私有端点。

应用户明确要求，可在首次启动前将 Infra RDB 的一次性快照恢复到空业务卷，以便 Graph 浏览内部图结构。该操作不是日常初始化或持续同步，不覆盖已有业务数据，不修改或共用源卷。快照和临时凭据放仓库外私有目录并在校验后清理。Graph 从副本推导本体并绑定具体 graph key，需要全文搜索时选择“由 Graph 维护”，只在业务副本创建索引。配置验证为 `make test-business-config`；Graph / Develop 通用引擎实库门禁沿用 `make test-common-falkordb`。本机副本体验不计为隔离环境 T4。

### 工作关系对照样例（本机）

仅本机私有样例，非自动种子、持续同步或普通用户 T4。Neo4j `neo4j / graph` 与 FalkorDB `work_relationships` 共用“工作关系示例”本体。显示 `name`，城市以 `name` 唯一，其余以 `id` 唯一。原生目录分别为 `server → database → graph`、`server → graph`。统一图叶子图标，按名称筛选。

- 一次性复制业务子图，排除 Spatial 图层及 R-tree。人员 820、公司 90、项目 108、技术 67、城市 11，共 1,096 节点和 4,379 条有向关系。核全标签、属性、端点方向和重复数，关系含 WORKS_AT、KNOWS、SKILLED_IN、PARTICIPATES_IN、INVESTED_IN、USES_TECH、LOCATED_IN。
- 已按引用清退 66 个旧副本，保留两张 r27 绑定图和工作图，Meta 身份／指纹稳定，Catalog 旧来源为 missing。Infra 与 Neo4j 未改。`~/addp-backups/business-falkordb-cleanup-20261020T034913Z` 留 RDB、逐图备份、引用及摘要。RDB 完整性通过，`make test-common-falkordb` 隔离实例恢复 69 图，三张保留图逻辑内容与索引一致，实例已清理。

## FTP／显式 FTPS Business 部署

独立启动 `bash business/scripts/start.sh -ftp`，停止／重启分别使用同目录 `stop.sh -ftp`、`restart.sh -ftp`；不进入 `-all`。官方 SFTPGo v2.7.6 的固定多架构摘要由 Compose 唯一持有，使用只读 FTP 账号，SFTP、HTTP 管理和 WebDAV 入口均关闭。

先在本机 `business/.env` 设置 `FTP_USER=business_reader`、至少12字符的 `FTP_PASSWORD`，默认 `FTP_SECURITY=explicit_tls`。需要明文协议时必须显式设置为 `plain`；默认不会因 TLS 失败而降级。控制端口 `127.0.0.1:2121`、被动端口 `127.0.0.1:50000–50009` 内外一致，冲突直接失败。证书和私钥位于忽略版本控制的 `.business-state/ftp/config/`，外层目录0700；容器仅挂载内层只读目录。脚本保留既有证书，默认本机证书覆盖 localhost／127.0.0.1；客户端须信任 `server.crt`，不能关闭校验。

宿主机 `business/ftp/data/` 直接只读挂载到 `/srv/sftpgo/data/`，也是账号虚拟 `/`；例如宿主机 `data/examples/` 对应 Manager 的 `/examples/`。账号数据库单独保留在 `ftp_state` 卷，文件不再复制到另一个数据卷。`ftp/seed.py` 在宿主机 `data/examples/` 只补缺失的客户 CSV、订单 JSON、客户 Parquet，各3行，已有普通文件不覆盖；Git 忽略整个 data。向 data 内新增目录或文件后无需重启 FTP，Meta 扫描对应范围即可发现；其同级目录不属于共享根。Linux 下目录和文件需允许服务运行 UID 读取（常用目录0755、文件0644），初始化器不会递归更改用户文件权限。旧文件卷由人工一次性备份核对后迁移，保留文件内容和原修改时间，避免使既有读取索引失效；标准启动不自动合并旧卷或旧种子目录。

唯一 `ftp/entrypoint.sh` 只检查可读根目录和账号状态后启动服务。账号变化或未受管理的既有数据库拒绝隐式初始化；启动不会轮换密码或删除数据。后续平台登记使用独立 `engine_type=ftp`、本机回环地址与只读账号；根固定为账号虚拟 `/`，不提供客户端 `root_path`；需要子目录隔离时由服务端配置独立账号与根目录，与 NFS 导出根的模型对齐。只拒绝 MLST 明确公布的链接／未知类型，不承诺识别服务端已解引用的链接。只读 `ftp` 插件现已加入 builtin；普通 User Hosted 页面验收使用独占夹具，个人环境登记须单独验收。Business 不调用 System API。

协议准入与持久化使用 `make test-common-ftp` 的独占资源，不连接个人部署。初次创建与同卷重建统一等待真实 FTP `220` 欢迎响应，随后一次性严格核验 TLS、认证与目录；不能将容器 `Running` 当作服务就绪。启动阶段报告可公开，原始服务日志和外部命令 stderr 仅保存在私有临时目录，失败仍清理当次容器与卷；正式插件和跨模块页面支持以数据引擎扩展指南中的实际验收状态为准，不能从镜像已启动推导平台功能已经通过。

## Apache Polaris（Iceberg REST Catalog）

默认启动和 `-all` 都不选择 Polaris。首次请先启动 Business MinIO，再单独启动 Polaris。后续由 Docker 按[容器重启策略](#容器重启策略)恢复已运行的服务。

独立 profile 使用 Apache Polaris 1.9.1，数据库容器仅在 Business 网络中提供 Polaris 元数据持久化。仓库数据使用 Business MinIO 的专用 bucket/prefix，Catalog 和计算端必须能够到达同一个对象存储。先准备该范围的专用存储账号，在 Business 环境文件中配置 `POLARIS_STORAGE_ACCESS_KEY` 与 `POLARIS_STORAGE_SECRET_KEY`，另设 `POLARIS_DB_PASSWORD`、`POLARIS_BOOTSTRAP_SECRET`。通过 `bash business/scripts/start.sh -polaris` 启动目录服务，默认回环端口 18181。使用 `bash business/scripts/stop.sh -polaris` 停止服务并保留卷。首次引导的 root 仅用于 Catalog 管理，System 登记时使用有读取权限的独立 principal。

Polaris 数据库固定使用 PostgreSQL 15.20 的多架构镜像索引，Compose 按宿主机选择 ARM64 或 AMD64。已在异架构镜像下初始化的数据库，先将逻辑备份恢复到目标架构的新卷，确认原 Catalog、表 UUID 和数据可读，再在 `business/.env` 设置 `POLARIS_DATA_VOLUME` 为该卷名并切换。留空使用 Compose 项目的默认卷 `business_polaris_data`。在确认回退需求解除前保留原卷。[PostgreSQL 跨架构备份恢复](https://www.postgresql.org/docs/15/backup-dump.html)

服务启动后，管理员使用 Polaris Management API 创建 INTERNAL Catalog，配置 S3 endpoint、path-style 和 warehouse 的默认及允许位置，并授予只读 principal 对应的 catalog role。管理 API 在 `/api/management/v1`；System 使用 REST 地址 `/api/catalog` 和该 Catalog 名称作为 warehouse。创建 Catalog 的[官方示例](https://polaris.apache.org/guides/rest-api/)。
