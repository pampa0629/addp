# ADDP 配置：Kafka与Capture部署

[返回配置规范](../addp配置介绍.md)

阅读导航：

| 阅读目的 | 正文入口 |
| --- | --- |
| Infra Kafka 归属与固定版本 | [配置范围](#infra-kafkakafka-connect-与-capture-supervisor-配置) |
| 内部组件环境变量与默认值 | [环境变量示例](#环境变量示例) |
| Retention、磁盘水位、生产副本与确认语义 | [留存、容量与副本](#留存容量与副本) |
| 分离凭据、共享 SASL 机制与任务配置边界 | [凭据与访问身份](#凭据与访问身份) |
| 开发网络、生产 TLS、HA listener 与初始化归属 | [开发与生产部署](#开发与生产部署) |
| 本地业务库地址与 Capture Supervisor 职责 | [回环地址与捕获管理](#回环地址与捕获管理) |
| 首次扫描、审批补扫、过期接管和 HTTP 超时边界 | [Meta 补扫 claim 租期](#meta-补扫-claim-租期) |
| DLQ、replay 与部署的正式约束 | [Kafka 与 DLQ 契约](../tasks/Transfer-Kafka与DLQ.md) |
| 标准门禁、固定版本证据、失败、清理与未覆盖项 | [验证与历史证据](../tasks/Transfer同步执行.md#验证与历史证据入口) |

## Infra Kafka、Kafka Connect 与 Capture Supervisor 配置

Infra Kafka 是 ADDP 部署资源，不进入 System Engine。正式实现固定为 Redpanda v24.3.18 + Debezium Connect 3.6.0.Final；开发环境为 1 broker/1 Connect，生产参考为 3 broker/至少 2 Connect worker。消费者通过 Kafka API 访问部署选定的消息流。Apache Kafka 是新装候选，待验证 Connect、主题和 ACL 初始化、持续消费断点恢复及死信重放后开放。本次选型仅涉及已有消息流，模块运行日志沿用 Alloy 和 Loki。

Apache Kafka 4.4.0 的协议验收入口为 `make test-common-apache-kafka`。门禁使用经 SHA-512 核对的 Apache 发行包，在独占环境的回环地址启动单个 KRaft broker，以独立的 Connect 和 Transfer 身份核对 CDC 写入、消费组断点续读、受限主题拒绝，以及 Transfer 死信写入、按偏移读回和删除后状态。隔离机须设置 `ADDP_KAFKA_T2_DISPOSABLE=1`，可用 `ADDP_KAFKA_T2_ARCHIVE` 指向已下载的同版本压缩包。部署选型开放前还需验收真实 Debezium Connect、源端变更以及端到端重放。

GitHub Actions 按发行包版本和 SHA-512 缓存官方压缩包。缓存未命中时，先下载并核验，再保存压缩包。运行门禁时再次核验压缩包，每次都在独占目录启动新的 broker。


### 环境变量示例

```bash
# 仅供 ADDP 内部组件使用；不写入用户任务 JSON。
INFRA_KAFKA_BOOTSTRAP_SERVERS=localhost:19092
INFRA_KAFKA_ADMIN_USERNAME=admin
INFRA_KAFKA_ADMIN_PASSWORD=change-in-production
INFRA_KAFKA_CDC_TOPIC_PREFIX=__addp_cdc.
INFRA_KAFKA_CDC_RETENTION=168h
INFRA_KAFKA_CDC_RETENTION_BYTES=
INFRA_KAFKA_CDC_REPLICATION_FACTOR=1
INFRA_KAFKA_INTERNAL_REPLICATION_FACTOR=1
INFRA_KAFKA_SECURITY_PROTOCOL=sasl_plaintext
INFRA_KAFKA_SASL_MECHANISM=scram-sha-256
INFRA_KAFKA_TLS_CA_CERT_FILE=
INFRA_KAFKA_TLS_INSECURE_SKIP_VERIFY=false
INFRA_KAFKA_DISK_DEGRADED_PERCENT=75
INFRA_KAFKA_DISK_CRITICAL_PERCENT=85

# 生产 HA profile 的单 broker 内存与额外宿主机 listener。
REDPANDA_HA_MEMORY=1G
REDPANDA_HA_KAFKA_2_PORT=19093
REDPANDA_HA_KAFKA_3_PORT=19094

KAFKA_CONNECT_URL=http://localhost:18083
KAFKA_CONNECT_JOLOKIA_PORT=18778
KAFKA_CONNECT_METRICS_URL=http://127.0.0.1:18778
KAFKA_CONNECT_USERNAME=
KAFKA_CONNECT_PASSWORD=
KAFKA_CONNECT_TIMEOUT=15s
KAFKA_CONNECT_LOOPBACK_HOST=host.docker.internal
KAFKA_CONNECT_BOOTSTRAP_SERVERS=redpanda:29092
KAFKA_CONNECT_KAFKA_USERNAME=connect
KAFKA_CONNECT_KAFKA_SECURITY_PROTOCOL=sasl_plaintext
KAFKA_CONNECT_KAFKA_TLS_CA_CERT_FILE=
KAFKA_CONNECT_GROUP_ID=addp-connect-cluster
KAFKA_CONNECT_CONFIG_TOPIC=__addp_connect_configs
KAFKA_CONNECT_OFFSET_TOPIC=__addp_connect_offsets
KAFKA_CONNECT_STATUS_TOPIC=__addp_connect_status

TRANSFER_CAPTURE_PROVISIONING_TIMEOUT=60s
TRANSFER_CAPTURE_STATUS_POLL_INTERVAL=1s
TRANSFER_CAPTURE_MONITOR_INTERVAL=15s
TRANSFER_CONTINUOUS_RUNTIME_STOP_TIMEOUT=45s
TRANSFER_CONTINUOUS_RUNTIME_STOP_POLL_INTERVAL=250ms
TRANSFER_META_SCAN_CLAIM_TTL=2m
```

### 留存、容量与副本

生产环境必须显式设置 `INFRA_KAFKA_CDC_RETENTION_BYTES`，并按峰值写入速率、7 天恢复窗口、副本因子和安全余量校验磁盘容量；time/bytes 任一边界先到都会删除旧 segment。开发状态脚本按 75%/85% 展示 degraded/critical 磁盘水位。生产耐久语义固定为 3 副本、producer `acks=all`、至少 2 broker 确认，由 RF=3 的 Raft majority 实现；Transfer 不读取或下发 `min.insync.replicas` topic 属性。`INFRA_KAFKA_INTERNAL_REPLICATION_FACTOR` 控制 Connect internal topics 的副本数，生产设为 3。

### 凭据与访问身份

Transfer 控制面读取 Broker 管理凭据、Connect 的 Broker 身份和 REST 管理凭据。生产 Compose 的 bounded 和 continuous Worker 只接收数据面所需的 Transfer Kafka 身份，Worker 启动配置不加载上述管理凭据。

凭据分别由 infra admin、Kafka Connect 和 Transfer consumer 使用，不复用业务 Kafka Engine 凭据。`INFRA_KAFKA_SASL_MECHANISM` 固定为部署级 `scram-sha-256`，由 Infra admin、Connect、Transfer continuous 和 DLQ 共同消费，禁止进入用户任务配置。

### Connect 管理权限

Transfer 控制面使用独立身份管理 Connector 配置、启动和恢复。运维使用独立身份查看 ADDP CDC Connector 的运行状态，必要时停止源采集。停止会释放采集任务的源库连接并保留位点和 Connector 配置，恢复仍由 Transfer 核验源授权后执行。运维状态只返回 Connector 和任务的状态，不包含配置、错误堆栈和数据库连接信息。Connect 节点之间的内部请求使用 Kafka Connect 的会话签名校验。权限扩展要求管理请求和 Connect 跨节点请求使用 HTTPS。

`make test-transfer-connect-management` 在独占双节点 Connect、Redpanda 和 PostgreSQL 验证 HTTPS、角色限制、停采和同槽恢复。标准 Compose 发布使用该镜像和独立凭据。现有部署在切换前须将旧 PostgreSQL Connector 停到 `STOPPED`，保留原槽和位点，通过 Transfer 显式恢复后安装带授权检查的连接配置。

标准 Compose 发布包固定发布包含权限扩展的 ADDP Connect 镜像。生产启动从部署私有目录加载 Connect 的 TLS 私钥、信任和账号文件，Transfer 控制面只挂载 Connect 的 CA 和自己的密码文件。运维通过宿主机回环 HTTPS 入口使用独立账号。部署重新启动时继续使用原证书和凭据。运维 CA 和身份文件位于部署私有目录 `.dev-state/connect-access/operator`。

### 开发与生产部署

正式单机开发 Compose 仅在本机和 Docker 网络使用 `SASL_PLAINTEXT/SCRAM-SHA-256`；生产 HA profile 必须使用 `SASL_SSL`，固定 `write.caching=false`、Connect producer `acks=all`、10 秒 scheduled rebalance delay，并使用 `19092/19093/19094` 三个本地 external listener。broker service/container/DNS 固定为 `redpanda`/`addp-redpanda`/`redpanda:29092`，一次性 `redpanda-init` 使用同一 Redpanda 镜像内置的 `rpk` 初始化 SCRAM 用户、Connect internal topics 和 ACL。选择 Redpanda 时只运行该产品的 broker 与初始化容器。拓扑参数与 Redpanda 原生健康观测只存在于部署/认证层。

### 回环地址与捕获管理

`KAFKA_CONNECT_LOOPBACK_HOST` 只用于 Connect 容器访问登记为 localhost/loopback 的开发业务库，不改写远程数据库主机。capture supervisor 已负责显式创建单分区 CDC topic、托管 connector、登记 generation/resource、监控状态和幂等 stop/cleanup。

### Meta 补扫 claim 租期

`TRANSFER_META_SCAN_CLAIM_TTL` 统一用于 continuous 首次目标扫描和 additive migration 后扫描的持久化 claim 租期；只用于进程崩溃后的过期接管，不是扫描结果超时，也不进入任务配置。该值必须大于 Meta client 固定的 60 秒 HTTP 超时，默认 2 分钟，为调用完成和 token fencing 留出余量。

### 任务级只读捕获延迟

标准 Infra 为现有 Connect Jolokia 白名单增加仅 `127.0.0.1` 绑定的宿主机发布端口 `KAFKA_CONNECT_JOLOKIA_PORT`（首选 18778，容器 8778）。沿统一端口解析／实际映射读取注入 `KAFKA_CONNECT_METRICS_URL`；容器 Transfer 固定使用同一私网服务 `http://kafka-connect:8778`。不继承 INFRA_BIND_HOST，不经 Gateway，不新增浏览器直连、任意 MBean 或写权限。未配置 URL 时任务延迟明确不可用，不借其他来源补值；URL 仅来自部署者配置，不来自任务 JSON。更新由标准 Infra 入口应用后重启 Transfer，保留原数据卷及既有来源。
