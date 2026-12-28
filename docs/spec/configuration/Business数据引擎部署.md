# ADDP 配置：Business数据引擎部署

[返回配置规范](../addp配置介绍.md)

Business 引擎只由 `business/scripts/start.sh` 的显式 profile 管理。`-all` 不自动启用专业引擎，开发可使用原生依赖，产品部署保留容器方式。端口、凭据、卷和 System 登记必须以实际启动结果为准，不能用默认值或局域网 IP 猜测。

## PostgreSQL 运行认证文件

标准 `start.sh -postgres` 在容器启动前把仓库模板复制到仓库外的受管目录，PostgreSQL 只读挂载该目录。`ADDP_POSTGRES_AUTH_STATE_DIR` 只能是绝对、私有状态根目录，未指定时使用工作区摘要目录；`ADDP_BUSINESS_POSTGRES_AUTH_DIR` 只由入口派生，不能写 `.env`。直接 Compose 缺少准备结果时拒绝挂载，不回退仓库模板；首次切换重建容器但保留数据卷，Monitor/Web 不得重启数据库。

模板版本更新只在运行文件未漂移时应用。未知 owner、链接、权限异常或中断拒绝覆盖。准备不安装采集角色、不保存密码、不重载数据库，也不等同专业采集已启用。`ADDP_POSTGRES_METRICS_ENABLED` 只在 `business/.env` 明确启用时启动独立采集，停止时先关闭来源与 Login。[平台运行观测规范 4.7](../observability/引擎专业采集来源.md#47-postgresql-受保护的固定指标来源)

## Business 数据引擎部署参数

### 选型与通用规则

Polaris、StarRocks、GaussDB、RustFS、OceanBase、TiDB、瀚高、openGauss、KingbaseES、Doris、DM8、Kafka/Redpanda、FTP 和 Spark 均使用独立 profile。每个 profile 只绑定自己的配置、凭据、网络和卷，停止或重建默认保留卷，不删除用户数据。业务容器不调用 System API，登记时使用独立 `engine_type` 和实际地址；协议兼容不能推导能力兼容。

| Profile | 关键边界 |
| --- | --- |
| `-rustfs` | 官方固定镜像、独占 `rustfs_data`、API/Console 健康后 Ready，回环端口，拒绝公开默认凭据 |
| `-mysql` | CDC 用户和 root 分离，ROW/FULL row image、非零 server id，账号权限按 Debezium 最小集合；不得登记 root |
| `-oceanbase` | 固定 4.4.2 LTS，单机测试形态不代表生产拓扑，使用 ODP/租户账号，旧网络地址冲突拒启，不以新 IP 初始化旧卷 |
| `-tidb` | 固定 8.5.8 三组件镜像和文件描述符上限，独立 `engine_type=tidb`，不声明 CDC/空间/分区能力 |
| `-highgo` | 独立镜像和业务账号，管理员与业务密码分开，默认安全策略、SM3/TLS 保留，不自动轮换已有卷 |
| `-gaussdb` | 官方混合云介质，空卷才初始化，完成标记/版本/账号不一致拒启，不删除或重建旧卷；开发者版限制另验 |
| `-starrocks` | 固定 FE/BE 镜像、管理员与只读账号分离、回环端口，新卷才设管理员密码，Ready 同时核 FE 认证、BE 心跳和磁盘 |
| `-opengauss` | 只在有 NUMA 的 Linux x86_64 使用官方介质，macOS 不启动，正式门禁固定 Linux；不得使用可变 tag |
| `-kingbase` | 独立 profile 和仓库外 License，校验固定 SHA，密码/License 不入仓库或日志，macOS 仅功能评估 |
| `-dameng` | 仅 Docker Server `linux/arm64`，校验官方 ZIP/ISO SHA，临时无卷测试，驱动只注入专用执行进程 |
| `-doris` | MySQL 与 HTTP 端口分别登记，FE/BE 实际可达，`host.docker.internal` 仅在宿主映射存在时使用，初始化入口唯一 |
| `-redpanda` | 与 Infra Kafka 完全隔离，独立 principal/ACL，禁自动建 topic，生产升级 SASL_SSL |
| `-ftp` | 固定 SFTPGo 版本、回环控制/被动端口、私有证书和持久状态卷，协议根固定为账号虚拟 `/` |

各 profile 的账号、端口和镜像摘要只从当前 shell/`business/.env` 注入。密码至少满足对应入口的长度要求，账号不复用 root，未知配置、冲突端口、公开默认凭据、无效 License、旧卷缺完成标记和网络无法恢复均拒绝启动。

### PostgreSQL、MySQL 和对象存储

Business PostgreSQL/ MySQL/MinIO 的首选端口首次冲突时可选空闲端口，成功后固定到 `.business-state/ports.env`。已登记 Engine Instance 不随重启改写物理端点；宿主进程登记实际发布端口，同 Compose 网络登记 `business-*` 服务名和容器端口。对象存储区域、访问密钥和卷由 Business 负责，不自动取得平台引擎插件或数据权限。

### OceanBase 部署边界

OceanBase 使用独占 MySQL 模式租户和 ODP 地址，生产拓扑、备份恢复和租户副本由站点负责，MySQL 容器备份不能替代。离线 bootstrap 凭据只在初始化注入并立即撤销。

### TiDB、瀚高与 GaussDB

TiDB、瀚高、GaussDB 以各自 `engine_type` 登记。瀚高管理员/业务账号、GaussDB 管理员/应用账号必须不同；GaussDB 只有空卷初始化，已有账号不自动改密。所有固定镜像、非商业限制、平台兼容和实库 T2/T4 范围按各自 README/验收证据认定。

### StarRocks、openGauss、KingbaseES 与 DM8

这些 profile 不进入 `-all`。StarRocks 的 FE/BE 健康、openGauss 的 Linux NUMA、Kingbase 的仓库外 License、DM8 的 Linux ARM64 官方介质是启动前置条件。失败时保留现场和首败，不改用第三方镜像、不把本机功能评估写成 Hosted 通过。

### Kafka、FTP 与 Doris

Business Kafka/Redpanda 不得使用 Infra endpoint、principal 或内部 topic。FTP 只提供受控文件来源，证书、账号、虚拟根和被动端口必须实际核验。Doris 的 JDBC/MySQL 端口和 HTTP 端口分开登记，Spark Driver/Executor 到 FE/BE 的可达性需独立验证，不把容器内部端口当宿主映射。

### Business Spark 计算集群

日常 `start.sh -spark` 只启动 Standalone Master/Worker，不启动 Thrift Server，不创建固定 SQL 视图或业务表。就绪同时要求 Master `/json/` 为 `ALIVE` 且至少一个 Worker 在线，不能以首页可达替代。System 登记实际 Master 端口和独立 `web_ui_url`，不登记 Thrift 或 Runtime HTTP 地址。Business 不访问 System API，不改写既有 Engine/Meta 数据，正式查询、授权、Runtime 和页面仍需独立验收。
