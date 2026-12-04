# ADDP 平台运行观测规范

本规范定义平台观测的身份、权限、查询和告警。概念见[监控与执行体系图](../concepts/addp监控与执行体系图.md)，实现状态和验收缺口见[后续专题](../plan/ADDP平台运行监控与可观测性设计.md)。

| 主题 | 权威正文 |
| --- | --- |
| 主机与采集发现 | [主机与模块绑定、纳管接入、采集发现、引擎部署及 PostgreSQL／Redis／MinIO 专业来源](observability/主机与采集发现.md) |
| HTTP 接口质量 | [全量 HTTP 指标、查询与规则、Python 来源、停源历史和正式产品本机验收](observability/HTTP接口质量.md) |
| 追踪与日志关联 | [SDK 传播、采样与容量、读取授权、查询交互、执行短阶段／Link 和正式身份本机闭环](observability/追踪与日志关联.md) |

## 一、适用范围

适用于平台主机、当前模块运行实例、受限资源查询和平台告警。租户任务执行、日志正文与引擎业务数据仍由各自 owner 维护。

## 二、交付边界

现有交付含主机台账、采集发现、基础资源、进程 CPU／RSS／时长、趋势与总览、主机 CPU／内存规则。引擎专业观测、容器配额、追踪及生产规模按后续专题和实际收据逐项认定。

## 三、对象与模块边界

### 3.1 身份与事实来源

| 对象 | 唯一事实来源 | 约束 |
| --- | --- | --- |
| 纳管主机 | System `node_id` | System 分配 UUID；物理主机与虚拟机均可纳管，容器不是主机 |
| 模块与运行实例 | System 模块登记、实例身份和租约 | UP/DOWN 来自租约，不由采集成功或 CPU 值决定 |
| 业务引擎 | System 引擎登记 | `engine_id` 与主机身份不同；远端、云端、集群引擎不按连接数推算节点数 |
| 容器 | 运行环境的容器身份及配额 | 与进程关联必须有明确证据，不能按名称或资源量猜测 |
| 任务执行 | 既有执行 Owner 与共享执行协议 | 执行身份、槽位和结果不转移到遥测存储 |
| 采集目标 | Monitor 配置身份及版本 | 引用已有主体，不重复创建主体或实例租约 |

IP、DNS、主机名、服务 URL 和 `registered_host` 均不是稳定主机身份。ResourceLocator 继续表示引擎业务数据位置，不加入主机节点语义。

部署关联与调用关联分开：前者记录声明来源及有效时间，后者来自明确配置或 Trace 观测窗口。拓扑染色不能作为已经确认根因的证据。

### 3.2 模块职责

| Owner | 职责 |
| --- | --- |
| System | 主机、模块、实例及引擎身份，当前用户对象授权，IAM 与统一审计；日志正文授权读取 |
| Monitor | 采集配置、发现投影、资源查询与预算、规则、平台事件和通知、监控页面 |
| Common / Common-Python | 共享采样 SDK、DTO、身份声明与服务客户端；不成为第二个事实 Owner |
| Infra | Prometheus、Alloy、Loki 等中心组件及节点来源的部署、传输保护、Secret 与物理资源预算 |
| Console | 统一入口、上下文和 iframe 导航；前端隐藏不替代服务端授权 |

Monitor 不直接查询 System 私有表，不直接读取主机文件，不复制 System 的实例运行状态。业务请求和执行事实不依赖观测设施才可写入或读取。

### 3.3 平台与租户权限

主机、平台实例资源、总览和平台告警限 Platform Context。平台系统管理员的管理权由 Owner manifest、内置角色和正式迁移显式发布。安全管理员、审计管理员不据此取得资源管理或日志正文权；平台角色不自动读取租户 SQL、参数或执行结果。租户执行监控和告警沿独立授权，租户引擎专业观测须另定契约。

- **用户。** 转发已验证的当前 User Token，由 System 裁决对象访问。资源、告警事件、规则、通知和日志正文各自授权；切换身份或 Context 清数据、凭据草稿，作废旧响应。
- **后台。** `addp-monitor` 用 Platform Service 只读调用 `/runtime/observability-identities`。节点、实例及 `engine_deployments`（无对象为 `[]`）共用可重复读事务和五秒／四 MiB 预算，超量或控制面异常整份拒绝。当前部署数组限 1,000 项已启用且承载主机有效的 PostgreSQL 部署，只含 deployment_id、version、scope、engine_type、node_id 与 `source_key={docker_engine_id,project,service}`。Infra／Business 项目为 `addp-infra`／`business`，服务名 `postgres`。排除名称、地址、端口、连接、凭据、租户引擎及运行状态。后台投影只证明身份。
- **采集。** `addp-prometheus` 只获 `monitor.metrics_discovery.read`，不访问业务 API。采集 mTLS、发现、日志上报、资源查询的身份和证书分开管理，不存长期管理员 Token 或复用业务库凭据。

## 四、主机接入与采集发现

主机、来源发现、数据库侧权限及服务组预期见[主机与采集发现](observability/主机与采集发现.md)。

| 条款导航 |
| --- |
| <a id="41-主机与服务绑定"></a>[4.1 主机与服务绑定](observability/主机与采集发现.md#41-主机与服务绑定) |
| <a id="42-管理员确认的部署清单接入"></a>[4.2 管理员确认的部署清单接入](observability/主机与采集发现.md#42-管理员确认的部署清单接入) |
| <a id="43-采集目标与认证发现"></a>[4.3 采集目标与认证发现](observability/主机与采集发现.md#43-采集目标与认证发现) |
| <a id="44-平台引擎部署登记"></a>[4.4 平台引擎部署登记](observability/主机与采集发现.md#44-平台引擎部署登记) |
| <a id="采集来源统一部署分组2026-11-04"></a>[采集来源统一部署分组（2026-11-04）](observability/主机与采集发现.md#采集来源统一部署分组2026-11-04) |
| <a id="采集项目与来源隔离"></a>[采集项目与来源隔离](observability/主机与采集发现.md#采集项目与来源隔离) |
| <a id="旧来源退役边界"></a>[旧来源退役边界](observability/主机与采集发现.md#旧来源退役边界) |
| <a id="45-部署侧自动发现来源"></a>[4.5 部署侧自动发现来源](observability/主机与采集发现.md#45-部署侧自动发现来源) |
| <a id="postgresql-source-pair-discovery"></a>[PostgreSQL 配对来源发现](observability/主机与采集发现.md#postgresql-source-pair-discovery) |
| <a id="cdc-基础设施组件的自动发现"></a>[CDC 基础设施组件的自动发现](observability/主机与采集发现.md#cdc-基础设施组件的自动发现) |
| <a id="46-postgresql-数据库侧汇总读取边界"></a>[4.6 PostgreSQL 数据库侧汇总读取边界](observability/主机与采集发现.md#46-postgresql-数据库侧汇总读取边界) |
| <a id="47-postgresql-受保护的固定指标来源"></a>[4.7 PostgreSQL 受保护的固定指标来源](observability/主机与采集发现.md#47-postgresql-受保护的固定指标来源) |
| <a id="redis-专业观测首期边界2026-11-01-确认分阶段实施"></a>[Redis 专业观测首期边界（2026-11-01 确认，分阶段实施）](observability/主机与采集发现.md#redis-专业观测首期边界2026-11-01-确认分阶段实施) |
| <a id="minio-专业观测首期边界2026-11-02-已确认"></a>[MinIO 专业观测首期边界（2026-11-02 已确认）](observability/主机与采集发现.md#minio-专业观测首期边界2026-11-02-已确认) |
| <a id="48-服务部署预期与分组租约观测"></a>[4.8 服务部署预期与分组租约观测](observability/主机与采集发现.md#48-服务部署预期与分组租约观测) |
| <a id="开发-backend-启动失败"></a>[开发 Backend 启动失败](observability/主机与采集发现.md#开发-backend-启动失败) |

## 五、技术路线与故障隔离

### 5.1 唯一数据路径

```mermaid
flowchart LR
    N[主机 node_exporter] --> P[Prometheus]
    S[自身进程 SDK] --> P
    D[Monitor 认证发现] --> P
    P --> M[Monitor 资源查询与评估]
    M --> C[Console 运行监控]
    F[受控实例日志] --> A[Alloy]
    A --> L[Loki]
    L --> Y[System 授权正文查询]
    T[Go Common Trace SDK] --> A
    A --> E[Tempo]
```

指标只走 pull，原始时序留 Prometheus。日志沿图示经 System 授权读取，不退回宿主文件。Trace 见 6.5，进程与容器采集见 [5.2](#52-部署与运行环境)。Monitor 管规则、事件、授权与通知，各 Owner 的 PostgreSQL 保存配置、事件、投递和审计。无独立 Alertmanager 告警 Owner 或强制 Grafana 入口。

### 5.2 部署与运行环境

中心组件和节点来源统一由标准 Infra 脚本组织，根 `.env.example` 为唯一部署模板。

| 输入 | 行为 |
| --- | --- |
| `ADDP_OBSERVABILITY_METRICS_ENABLED` | 默认 false，选择指标中心及明确来源；不自动为全部机器安装 exporter |
| `ADDP_OBSERVABILITY_LOGS_ENABLED` | 默认 true，可显式关闭现有集中日志组合 |
| `ADDP_OBSERVABILITY_TRACES_ENABLED` | 默认 false，显式选择 6.5 的 Go HTTP 追踪、Alloy 与 Tempo 路径 |
| `ADDP_NODE_METRICS_ENABLED` | 默认 false，单独选择本节点来源；中心开启不自动调用节点部署 |
| `ADDP_PROCESS_METRICS_DEPLOYMENTS` | 显式声明自身进程指标端点，SDK 成功启动后才随实例登记发布 |
| `ADDP_HOST_NODE_ID` | 单个进程的实际部署主机声明，可空，不为不同宿主注入同一个 ID |
| 各设施端点与 Secret 引用 | 所选能力独立预检；未选择的能力不要求其专用凭据 |

布尔值仅 true／false。所选设施各自预检，端点、证书、物理预算和保留随生命周期应用；Monitor 查询预算、规则及配置版本沿自身热生效规则。

`ADDP_NODE_METRICS_LISTEN` 指定受控本机 IP 与固定端口，无通配或自动避让。`ADDP_NODE_METRICS_TLS_DIR` 为仓库外绝对目录，仅挂 ca.crt、server.crt、server.key，不挂 CA 签发私钥或客户端私钥。node_exporter 用 exporter-toolkit mTLS，原始容器来源限节点专用固定路径。日志 Alloy 不得取得 Docker Socket、宿主特权或 Shell。

| 环境 | 当前支持与边界 |
| --- | --- |
| 原生 Linux 主机 | 内核 5.12+，host 网络／PID 和只读宿主挂载；按真实挂载、设备及网卡展示完整主机指标。 |
| Docker Desktop Linux VM | 单独登记为承载 Business／Infra 的 virtual 主机。仅启用 cpu、meminfo、loadavg、diskstats、stat、uname、time；关闭 filesystem、netdev、netstat。磁盘统计仅代表 VM 内核设备。 |
| 原生 macOS 服务 | 观察自身 Go 进程 CPU、当前 RSS 和时长，不绑定到 Desktop VM 冒充其进程 |
| 自身 cgroup 采样 | Linux Common SDK 显式选择 `cgroup_v2=true` 后已接入自身组原始量及内核身份；仅有组样本不证明独立容器或配额，见 [6.1](#61-固定指标目录) |
| 单实例资源组观测 | 已接通部署证明关联、System 投影及 Monitor 单实例即时查询／页面；利用率仍须完整、新鲜且匹配的限制层级证明，见 [6.1](#61-固定指标目录)、[6.2](#62-资源查询与预算) |
| cAdvisor 容器视图 | 已有受控来源准入内核；其标准节点部署与容器资源视图尚未交付 |

Desktop 来源以非 root 运行，独立 bridge／PID／挂载命名空间、只读根、cap_drop=ALL 和 no-new-privileges；禁止挂宿主根、设备或 Docker Socket。远程 Engine、非 Linux Engine 和未知环境拒绝接入。共享 cgroup 的 T2 只验证组采样，独立容器限制层级、正式身份配额页面须另验。[实例与服务发现证据](testing/evidence/Monitor实例与服务发现历史证据.md)

### 已安装引擎采集来源的统一恢复

全量本地开发启动／重启在刷新部署事实前显式选择 `host`、`infra`、`business`，只恢复所选作用域已启用来源。末尾分别报告本轮回执与只读状态。可选观测失败使命令非零，业务仍继续。局部模块和 Hosted 精确进程跳过两项。单独主机恢复见[显式安全恢复](#主机采集来源的显式安全恢复)，触发入口见[部署指南](../guide/addp部署和开发步骤.md#startup-source-recovery)。

根与 Business 配置分域读取。作用域及来源以[统一采集入口](../../scripts/infra/metrics-sources.py)和[产品来源登记](../../scripts/utils/metrics-project.py)为准。Meilisearch 等走各自部署契约。以下约束适用 Redis／MinIO：

| 操作 | 变更及失败边界 |
| --- | --- |
| `up`／`down` | `up` 在变更前核 TLS、引擎身份与按输入摘要绑定的精确镜像。只在镜像不存在时构建，不覆盖跨域同标签。准备失败保留原来源与账号，应用失败清本方来源并关闭本方账号。`down` 不需候选 TLS 或构建。 |
| `recover` | 按安装记录逐字段核原配置与凭据、逐字节比证书，并核原 Compose、数据库容器及私网地址和启动时刻、账号权限、受管镜像与私有卷。全部可证时，保留健康来源。仅同一数据库容器重启／变址或本方来源停止／丢失可重建来源。恢复不启动数据库、不读业务数据、不安装或轮换账号。 |
| 拒绝与清理 | 停用、未完成、凭据／权限变化、证书／端口漂移、陌生资源／卷或容器被替换均拒绝，由部署者显式应用。变更前后核库及账号，失败仅清本轮已重建的本方来源，保留账号和权限，清理缺口单报。 |
| `status` | 只读核容器归属、运行身份、精确镜像和私有卷工具声明。镜像或声明异常不可视为健康，账号、配置和卷内容由恢复入口核验。 |

私有卷检查限短时、无网络、非 root、有预算的只读挂载，禁止挂数据库卷、宿主目录或 Docker Socket，退出核回收。恢复细则见[Redis／MinIO 恢复与校验](../../scripts/infra/docs/指标中心与来源.md#redisminio-恢复与校验)。诊断记录首要失败与清理结果，已知阶段不能单独证明根因，未知先只读核对，不自动重试或披露私有细节。[启动失败只读排查](../../scripts/infra/docs/指标中心与来源.md#startup-observation-stage-failures)。

生命周期 T1 和独占来源 T2 核恢复范围、健康保持、漂移拒绝、账号及私有记录保留、零残留。实际采样仍经 Prometheus 与 Monitor 核验，个人环境与 Hosted 各按收据。

### 主机采集来源的显式安全恢复

部署者可运行 `python3 scripts/infra/metrics-sources.py recover --scope host --kind node`。省略 `--scope host` 的批量恢复跳过主机。来源共享 Compose 项目，仍按工作区及资源归属核验。[采集来源统一部署分组](observability/主机与采集发现.md#采集来源统一部署分组2026-11-04)

标准 `up` 成功后在仓库外保存工作区私有安装证明，含 Engine／内核、部署输入、模板和证书摘要、确切容器身份及安全配置、可选容量卷归属，不含私钥。与生命周期共用非阻塞锁，`down` 或失败的 `up` 使旧证明失效。

完整服务集与输入、镜像、安全配置须与证明相符，只启动本来停止且仍属原安装的容器。仅容量采样器停止就只恢复它。健康来源不动，缺失容器不重建，无镜像拉取或新增宿主挂载。缺证、停用或漂移拒绝接管，显式 `up` 同样不得绕过资源归属检查。[安装证明与比较规则](../../scripts/infra/docs/指标中心与来源.md#恢复与安装证明)。

操作前后重核，失败只停本轮启动的容器，保留既有容器、健康来源和容量卷。只展示固定原因码，未知及清理未确认分列，不显示私有日志、路径、标识或凭据。恢复按次执行，无守护、自启或定时任务。统一采集 T1、独占 T2 验证保持、恢复、拒绝及清理，最终须在 Monitor 核对应主机的新鲜 mTLS 样本。

### 5.3 故障与状态

| 场景 | 影响 |
| --- | --- |
| 指标未部署、配置不全或 Prometheus 故障 | 对应资源区域明确不可用；不改变业务 Ready、实例租约、路由、任务和结果读取 |
| 单个来源采集失败 | 仅该来源缺值/过期，其他来源继续；不能补零或恢复活动资源告警 |
| Loki 或日志发送故障 | 影响日志正文/链路状态；不改变资源和执行事实，不退回直接读文件 |
| Trace 未启用或故障 | 仅追踪不可用；部署声明、指标和日志不因此丢失 |
| Monitor 必需依赖故障 | Monitor 按自身依赖报告不可用，业务 Owner 仍独立写入和读取执行事实 |
| 设施恢复 | 无需重启业务进程，等待新样本；保留停采缺口，不伪造历史回填 |

配置意图、后端可用、来源状态和数据质量分别表达。数值状态为 `not_connected/valid/no_data/stale/unsupported`，控制查询可说明能力不可用，实际查询失败按未启用、缺配置、故障、超时、预算或并发错误返回，不算缺样。

发送队列有界，超时可丢弃并记证，不阻塞业务。生命周期分记必需服务和可选能力。停用限本工作区设施，保留卷。共用 Alloy 会关联日志／Trace 故障，共享磁盘耗尽可影响业务。生产存活另设外部探针。

## 六、指标、查询与展示口径

### 6.1 固定指标目录

唯一目录定义公式、单位及窗口，前端和规则复用，不接受任意 PromQL、标签搜索、脚本或调用者自选端点。

| 主机指标族 | 数量 | 口径 |
| --- | --- | --- |
| 标量概览 | 10 | CPU 逻辑核数、一分钟忙碌率、内存总量/可用量/使用率、1/5/15 分钟系统平均负载、运行时长、TCP 当前连接数 |
| 文件系统容量 | 5 | 总量、空闲、非特权可用、已用及使用率，保留精确挂载维度 |
| 文件系统 inode | 4 | 总量、空闲、已用及使用率，与字节容量分开 |
| 磁盘 | 5 | 读写吞吐、IO 忙碌时间占比、平均读写耗时，保留 device 维度 |
| 网络 | 2 | 网卡收发字节速率，保留 device 维度 |
| 磁盘与卷容量 | 1 | 仅即时的 `node.block.capacity_bytes`，保留 device／kind，不提供趋势或汇总 |

容量用 IEC，运行时长用天／小时／分钟。系统平均负载是可运行或不可中断等待任务的平均数，结合核数和其他指标解释。

`node.tcp.current_connections` 为瞬时 Gauge，单位 connections，取 `node_netstat_Tcp_CurrEstab`，按 RFC 4022 统计 ESTABLISHED＋CLOSE_WAIT，不含监听、TIME_WAIT 或累计建连次数。要求主机、来源与 instance 匹配，单条、非负、有限、JS 安全范围内整数，沿 60 秒新鲜度及原预算读即时／趋势。缺宿主网络命名空间（含受限 Desktop）、缺样或重复来源留空，不从容器或数据库连接推算。无独立连接告警、权限及控制面。

内存使用率取可用内存，缓存不直接判泄漏。文件系统用非特权可用容量，绑定挂载、内存和网络文件系统不计作物理容量合计。CPU／磁盘速率要求同次启动、同来源、完整一分钟窗口，无重置。磁盘忙碌率不等于饱和度；平均耗时含排队及处理，无完成请求留空，有完成请求且耗时实为零才显示零。设备与虚拟接口不简单累加，禁止插值、裁剪或替代缺项。默认优先展示活动设备，可展开其余。

PostgreSQL 固定目录按「资源与活动」12 项、「逻辑复制」3 项组织，列表只取四项，详情每次最多 12 项，即时／趋势共用接口。指标、代际和缺样见[固定指标来源](observability/主机与采集发现.md#47-postgresql-受保护的固定指标来源)。观察对象为数据库实例，连接数不能直接判健康，采集事务不算业务吞吐或租户用量。速率要求完整一分钟、至少四次有效样本、两端新鲜、无计数回退且同启动／统计代际；统计关闭时留空。Exporter HTTP 200／up=1 不证明 SQL 成功，SQL 失败清空当前值并留趋势断点。

进程目录独立：CPU 使用 `process.cpu.core_equivalents`，1 核表示消耗一个逻辑核的计算时间；内存为当前 `process.memory.resident_bytes`，时长从本次启动计算。无明确配额不生成配额利用率，不用宿主总内存计算进程使用率，也不用 Go 堆或峰值 RSS 替代当前 RSS。macOS 自身采样严格核对系统接口成功与返回长度，失败不生成有效零值。

Linux Common SDK 仅在显式 `cgroup_v2=true` 时经自身 mTLS 来源发布 `addp_cgroup_identity_info`、`addp_cgroup_cpu_usage_seconds_total`、`addp_cgroup_memory_current_bytes`。身份为规范字符串的 boot UUID、cgroup inode、PID namespace inode。只读 `/proc/self/cgroup`、`/proc/self/mountinfo`、自身 namespace、boot ID 与当前组固定文件，文件及字节预算有界。迁组或读取失败即清组指标，进程 CPU／RSS／时长不受影响。路径、凭据、原始错误不发布，私有组指标不直接进入用户目录、列表或告警。[单实例查询](#62-资源查询与预算)。

`cpu.stat` 取 `usage_usec`，点号键（如 `core_sched.force_idle_usec`）不使整组失效。仍核唯一有界键、每行两项、规范无符号整数，其他计数不累计。[Linux v6.11 内核实现](https://github.com/torvalds/linux/blob/v6.11/kernel/cgroup/rstat.c#L555)。

- **部署证明。** 仅可信本机 Linux Docker、当前工作区 `addp-platform`、标准 runtime-log 单应用发布 `addp.container-proofs/v1`。双读核完整容器 ID、启动、宿主 PID、实际完整 cgroup v2 限制层级，最长 90 秒。父级隐藏、不支持、读取失败或停采清证明。应用不获宿主 cgroup 或 Docker Socket，Docker 配置值不能代替真实层级。
- **关联与上界。** System 只给当前有效实例匹配唯一容器边界，核 module／role、三项启动内核身份及进程／容器启动时刻，不改主机关联、IAM、普通 DTO 或租约。层级 CPU burst 须为零。CPU 上界取 quota/period 与有效 cpuset，内存取有限 memory.max 最小值。上界不保证独享；启动／变化／超时重新累计稳定记录。
- **求值。** Monitor 先核当前 User 的实例读取权，返回前重读同一投影，限制、实例或租约变化即拒绝。CPU 要求证明覆盖完整一分钟及边界裕量，至少四有效样本、无重置、两端身份一致。内存用整组 memory.current，不能替换为 RSS。无有限上界、稳定记录或有效样本时留空并解释，不缓存旧额度或裁成 100%。共享 cgroup 组样本、部署关联、查询和正式配额页面分别取证。

### 磁盘与卷容量

按 2026-10-28 确认，只展示节点内核可见的已就绪非分区块设备及结构类型。排除分区、RAM、loop 和零容量对象。映射卷与底层设备分列，不相加。无物理总量、使用率、趋势或告警，文件系统沿原契约。

部署用 `ADDP_NODE_BLOCK_CAPACITY_ENABLED=true` 显式开启（默认关闭）。非特权采集器只读白名单 sysfs／proc 容量、设备号、分区及映射和启动身份。Desktop 须核同内核与设备号，仅为 VM 视图。无宿主根、Docker Socket、原始设备或业务文件访问，System 无新增实体或投影。

每 15 秒在 Textfile Collector 专用目录原子替换 `block-capacity.prom`，只准 `addp_block_capacity_` 前缀且拒绝非受管文件。帧含 success、supported、sample_time_seconds、boot_time_seconds、device_count、bytes（device／kind），无样本时间戳。失败不含容量，关闭不发布。sysfs size 按 512 字节扇区换算并核精确整数，最多扫描 4,096 项、100 个就绪设备，超限整帧失败，不截断。按 major driver 与 partition 属性过滤，类型仅 device、mapped、raid、unknown。

以源时间、原生 node_boot_time_seconds、抓取状态和完整帧判当前值，旧文件与消失设备不能靠重抓或 lookback 变新鲜。关闭、失败、过期、空集和不支持分列。沿现有 User、主机权、固定目录与预算，不直连 Docker 或远程命令。页面展示 IEC 和来源范围，隐藏 sysfs 路径、序列号及私有证明。

T0／T1、真实 Prometheus T2、页面 T3 分验。原生 T2 核同内核采集器、只读宿主元数据、受管程序、双端同一 tmpfs 与逐设备 sysfs 一致。页面共享 DOM 收据核完整设备、类型及 IEC，打开／刷新各一次并沿原时限。Hosted 临时管理员限当次容量、状态与同页读取，沿真实密码／MFA、独立 Prometheus 身份及清理，不造盘、挂卸载或加压。[节点证据](testing/evidence/Monitor节点与主机资源历史证据.md)。

### 6.2 资源查询与预算

资源读取限持有 `monitor.resource_observation.read` 的非委托 Platform User。按主体另核 System 读权，并核对当前来源、版本、启动边界和租约。PostgreSQL 专业查询还要求 `platform.engine_deployment.read`，结束时重核。后台身份投影不授予用户对象访问权。

| 接口（Monitor `/api/v1/monitor` 下） | 约束 |
| --- | --- |
| `/platform/resource_observations`、`/platform/resource_trends` | 显式 node_id、固定 metrics 白名单；趋势使用整秒 RFC3339 start/end，维度严格匹配 |
| `/platform/resource_summaries` | 显式 `node_ids` 和 `metrics`，当前授权节点的批量摘要；指标仅允许 CPU 核数／一分钟忙碌率、内存总量／使用率、运行时长、三档系统平均负载和 TCP 当前连接数九项的非空无重复子集，同一评估锚点，不逐行查询 |
| `/platform/process_resource_summaries` | 当前授权实例批量摘要。默认读取 CPU、RSS、运行时长。模块卡片使用 `view=cards` 仅读取 CPU 和 RSS，按实际查询的指标数计入预算；普通实例 DTO 仅公开采集声明布尔值 |
| `/platform/process_resource_totals` | 当前授权服务的一分钟 CPU、进程 RSS 和容器工作集，按模块、角色及指标返回有效覆盖 |
| `/platform/process_resource_trends` | 仅 instance_id/start/end，固定 CPU/RSS 两条序列；不读取已退出实例历史 |
| `/platform/container_resource_observations` | `instance_ids` 恰好一个当前实例；固定资源组 CPU 核消耗、memory.current 及两项硬上界利用率，不改变批量摘要目录；无有效证明时只读当前声明内核边界的绝对用量 |
| `/platform/engine_resource_observations` | 单部署即时观测，固定专业目录，每次最多十二指标 |
| `/platform/engine_resource_summaries` | 当前授权页部署的四项摘要，沿同一查询预算 |
| `/platform/engine_resource_trends` | 单部署固定专业目录，仅读当前数据库容器运行段 |
| `/platform/engine_runtime_observations` | Meilisearch 与 GeoPython 当前实例固定指标，趋势须绑定当前来源 UUID |
| `/platform/resource_overview` | 不接受 query/body，完整授权主机范围及 CPU/内存 TOP5 |
| `/platform/metrics_collection_health` | 不接受 query/body，固定采集目标、发现健康及留存空间摘要 |
| `/settings/resource-query-policy` | Monitor 普通平台配置，沿 `monitor.configuration.read/update`，版本 CAS 与审计 |

传输采用固定 `MONITOR_PROMETHEUS_URL` 和独立 CA/client cert/key 部署输入；浏览器不读取私有地址或凭据。查询响应标明身份、单位、预算版本、评估/采样时间、窗口和步长，按每条序列判断有效性；null 与 0 区别明确，缺值形成断点。

| 预算项 | 当前默认上限或初值 |
| --- | --- |
| scrape / 超时 / 发现 | 15 秒 / 5 秒 / 30 秒；首期固定，不提供无实际效果的采样编辑项 |
| 新鲜度 | 60 秒；速率及告警仍另须完整窗口 |
| 单请求 | 12 指标、100 序列、每序列 1,000 点、总计 20,000 点、最长 7 天 |
| 步长 | 至少 15 秒，随范围和预计序列规划；返回后再次核验，不静默截断 |
| 查询超时与并发 | 总期限 5 秒；单主体 2、单 Monitor 进程上游 8；超限快速拒绝，无无界等待 |
| TSDB 保留 | 7 天与 10 GiB 体积同时限制，可能提前淘汰；另预留 WAL/压缩空间 |
| 来源序列预留 | 每端点和中心自身各 20,000。Monitor 和 Prometheus 使用同一部署变量 `ADDP_METRICS_TARGET_LIMIT`，接受 1 至 96 的整数，缺省 12。总预留为（外部来源上限 + 1）× 20,000。选择 96 时对应 1,940,000。 |
| 组件预算 | Prometheus 1 CPU/2 GiB，node_exporter 0.25 CPU/256 MiB；节点入口 0.25 CPU/128 MiB |

来源准入按去重端点的预留配额原子校验，不能把当前少量序列或单端点 sample_limit 当作全局限额。查询预算可收紧并热生效，在途请求保持开始时版本；物理资源、卷与保留归 Infra。默认预算不是已证明的生产规模上限。

隔离容量门禁使用 `make test-monitor-metrics MONITOR_METRICS_TEST_ARGS=--case=target-budget`，独占 Prometheus、网络、卷与 mTLS 凭据。

| 配置 | 核验范围 |
| --- | --- |
| 标准预算 | 34 个基线目标含一台主机、六个引擎、五个 Worker、一个网关和其余后端。增加两个真实 CDC 来源及两个有界 HTTP 夹具到 38 个。第 39 个须整批拒绝，移除超额后恢复，满配下单个 CDC 来源故障不影响其他来源。记录抓取与新鲜样本、序列与写入量、查询耗时、内存和磁盘增长。 |
| 扩容候选 | 在同一命令前加 `ADDP_METRICS_T2_CAPACITY_SWEEP=1`，只调整当轮隔离 Job 与夹具，保留标准门禁。64／96／128 个目标实测约 3,769／6,107／8,446 样本每秒；以每样本两字节外推七天样本块约 4.25／6.88／9.51 GiB。仅前两档满足该轮 8 GiB 余量条件。查询保留平台计数和按模块 HTTP 分位趋势，跨平台原始直方图范围查询单列样本预算诊断。 |

受控 HTTP SD 只证传输与容量，System 身份、Monitor 准入、Meilisearch／GeoPython 发现和页面另验。上限发布须验证真实发现期限和资源余量，七天留存以部署实测为准。

开发启动、重启及渲染配置前均按进程计划、选中主机、Infra 与 Business 源合计预留，未运行也计入。超额显示分类数量与上限，重启在停止前退出，渲染保留旧配置。远端手工来源在实际发现时计入。

标签仅含必要身份与有限维度，无 TraceId、请求／执行／用户 ID、完整 URL、SQL 或 Token。HTTP route 和直方图见 [6.4](#64-http-接口质量分阶段接入)。

### 6.3 趋势、时段比较与总览

#### 页面导航、筛选与刷新

运行监控依次提供资源总览、主机监控、引擎监控、服务监控、HTTP 监控、调用链，入口沿 Console 权限。引擎监控沿 System 现有引擎部署进入，使用已登记部署和来源。[引擎监控跳转](../../common-frontend/docs/components/页面状态与导航.md#引擎监控跳转与请求隔离)

Infra 页显示 Meilisearch 待处理数、最老等待及保留失败数。GeoPython 显示有效 CPU 核数、内存上限、栅格运行／排队数及准入状态。均沿 6.2 固定接口和引擎部署读权，返回前复核部署或实例。同一 GeoPython 实例允许续租。趋势限当前容器或实例，独立来源身份；空清单、发现失败、来源不可用与有效零分别显示。不返回采集地址、容器 ID 或业务数据。

服务总量按后端（含调度、入口）、前端、Worker 及模块计算。非委托 Platform User 须有资源观测和 `platform.module.read`，前端另核节点读权。应采分母为可读模块的有效租约实例，按启动身份去重，独立于筛选分页。按同一时点汇总一分钟 CPU 核数、RSS（含 Vite，可含共享页），Compose 工作集另计。新目标版本重新积累窗口。分别报应采、有效及合计，零覆盖留空，暂停或缺部署观测为覆盖未知。结束重核模块、实例、节点及目标版本，变化即拒绝本轮。

总览通过 `/platform/metrics_collection_health` 按固定 Job 查询 Prometheus 自身样本，授权沿 6.2。展示目标预算、已发现数、最近成功／失败抓取数、最近五分钟发现失败、TSDB 块＋Head chunks＋WAL 体积及留存上限。发现与采样不同步时留缺样，主机可用磁盘另查。

- **筛选。** System 先应用已提交条件，再计数分页。即时／趋势接口不接列表筛选。有限选项及完整时段立即提交，时段不全就近提示；提交以 `replace` 回首页，关闭服务旧趋势，保留主机列视图及每页数、引擎刷新选择。相同 URL 仅恢复调度，刷新用已提交范围。[自动筛选](../../common-frontend/docs/components/页面状态与导航.md#自动筛选与已提交范围)。
- **刷新。** 默认 15 秒、最短 10 秒，URL 恢复间隔。同一身份、对象和已提交范围内保留数值、分页、行内明细、视口和比较，成功后原位替换。初始整块提示，刷新仅更新控件与 aria-busy。隐藏时停调度并取消读取，引擎页同时清观测。[可见页面刷新](../../common-frontend/docs/components/页面状态与导航.md#可见页面自动刷新)。
- **对象与失败。** 主机核 System 的 UUID、名称、版本和纳管状态，引擎核部署、类型及有效主机关联。事实、身份或查询范围改变，或已知停用／解绑，清对应旧观测及视口；主机清旧设备、挂载和比较。列表仅消费当前授权页的一份摘要。独立查询失败只清本组，服务摘要失败亦清趋势和容器证明，实例失效清容器值。401／403／404 停自动读并清失效内容，手工刷新重新取得授权范围。[迟到响应隔离](../../common-frontend/docs/components/页面状态与导航.md#请求取消与迟到响应隔离)。
- **说明。** FieldHelp 贴近筛选、指标、单位及限制，显示实际采样时刻、范围、缺样和读取错误。服务就近显示证明状态、核验时刻及硬上界，引擎在时段旁标当前容器段。图表标轴和单位，历史与比较显示实际可用范围。[共享基础控件](../../common-frontend/docs/components/基础控件与工具.md#表单组件)。

#### 主机列表、行内明细与即时展示

- **列表。** 共用 System 名称／地址、`node_kind=physical|virtual`、`enabled=true|false` 及 `HostNodeFilters`／`resolveHostNodeFilters`。省略条件查全部，启用只表示纳管意图。选择类型或状态一并提交名称草稿。重置保留每页数、列视图和刷新，未读或失败的 total 为未知。
- **列与预算。** 默认“核心资源”查 CPU 逻辑核数、一分钟忙碌率、内存总量／使用率、时长；`list_view=load-connections` 只查三档负载和 TCP 当前连接。默认省略该参数，切换及导航保留筛选、分页和刷新，重置保留视图。默认 20 台分别用 100 或 80 序列，空页不查。逐节点判权和查询前核「节点数 × 指标数」，超额整批拒绝、保留台账。总览及采集配置仍各查 CPU／内存两项，白名单见 [6.2](#62-资源查询与预算)。
- **行内明细。** 每页最多一台主机的一类，展开才查并复用详情组件。磁盘五项、网卡两项、文件系统容量五项和 inode 四项，后两组按完整 `device/mountpoint/fstype` 对齐，各自保留查询、采样时间、预算与失败。沿同来源、窗口及单次预算，无跨设备合计或拆批绕过。切换对象／类别、收起、离页、权限变化即取消；筛选、分页、视图变化或重载关闭展开，同页刷新可保留。明细 401／403／404 同时关闭展开并清列表观测。展开只驻页面，可按精确维度进趋势并返回列表上下文。
- **即时展示。** CPU 卡以同窗口有效值算 `100 - busy_percent`，仅用于显示，缺样为“—”。热力面板取现有授权的 CPU、内存及精确挂载使用率，文件系统为 `used/(used+available)`，保留采样时间。有效点用主题色、精确百分比和 0～100% 进度条，其余为中性占位及原因。颜色不判健康或告警；inode 和其他挂载不补缺值。[固定指标目录](#61-固定指标目录)。

#### 服务列表与主机关联

服务页默认合并 System 在线、已声明采集的实例，有主机权时含所选节点前端。模块名称排序，每页 20 张卡，仅查当前页 CPU／RSS。卡片分后端（含入口与调度）、前端和 Worker，同角色所有实例该项有效才求和，缺失显示「—」。点击进模块详情，返回恢复筛选及位置。详情按角色及副本列租约、采集、趋势，前端另列运行方式、入口、脚本及重启次数。实例条件、历史或覆盖筛选沿 System 实例分页，仅汇总匹配的当前页。历史沿列表状态及时段，在模块内独立分页。租约决定 UP／DOWN，采集状态另列。Worker 用途只读 `metadata.runtime_name`，未知只显示角色。

| 筛选 | Monitor 使用边界 |
| --- | --- |
| 模块 `module_name` | 使用 System 持久模块定义作可搜索单选，精确查询，选定或清空时提交，选项不受实例页或采集状态限制。 |
| 登记端点 `registered_host` | 仅匹配登记端点主机名或 IP，精确匹配，不含协议和端口。没有监听端点的 Worker 不补配宿主地址。登记地址与端口另列展示，无端点显示未登记。HTTP(S) 解析及 IPv6 展示沿共享实现。 |
| 承载 IP `node_ip` | 由 System 规范化 IPv4／IPv6 后与 `host_node_ips` 精确匹配。前端仅去单值首尾空白，无效值显示查询错误。未监听的 Worker 可用已声明 IP 匹配。IP 缺失不以其他地址补配，也不据此推断主机关联。 |
| 宿主或运行环境名 `node_name` | 与登记的 `host_node_name` 或 `runtime_hostname` 做大小写不敏感的精确匹配，不依赖监听端点，不用当前主机显示名称补配或推断 `node_id`。 |
| 时间 | 默认登记时间、全部时间，可选离线判定时间及共享时段目录，重置回默认。相对时段按每次请求的同一当前时刻重算，自定义起止固定在 URL。按 UTC 发送，下界含、上界不含。离线判定时间只查当前仍有离线观测的实例，恢复后退出。时间依据独立于在线状态，不改变实例趋势的启动边界。 |
| 原因 `stop_reason` | 默认全部原因，选择即提交。只读 System 当前离线观测，恢复后退出，租约超时仅表示失联。原因不自动切换状态或时间依据，也不从采样或本地时钟推断。 |

已提交条件与角色、状态和采集声明取交集，分页、刷新、趋势及主机回跳保留。重置恢复默认在线及采集范围，清筛选、页码、趋势，保留刷新。[登记端点](../../common-frontend/docs/components/页面状态与导航.md#模块实例登记端点) · [时间筛选](../../common-frontend/docs/components/页面状态与导航.md#运行实例时间筛选) · [离线原因](../../common-frontend/docs/components/页面状态与导航.md#服务实例离线原因)。

服务、引擎列表及引擎详情只认 System 有效 `node_id`。有主机读取权才对当前页去重、最多四并发查名称，以领域链接 `push` 保留回跳；无权或失败只显示 ID，独立于指标读取。服务未绑定和引擎失效分别显示，不用登记名或旧绑定，刷新失败及身份／页面变化清旧名称并作废迟到响应。

#### 趋势组合、视口与历史范围

趋势复用 ChartRenderer。图例只控制可见性，悬停沿原评估点与单位，全隐藏清提示。缩放只改内存视口，查询网格、样本明细和比较范围照旧。相同上下文的刷新、主题或语言切换可保留视口，身份、范围或读取异常时清除。URL 和配置不存视口。[图表状态保持](../../common-frontend/docs/components/预览与结果展示.md#图表展示属性与状态保持)。

| 页面 | 视口归属与读取边界 |
| --- | --- |
| 主机 | 绑定主机、指标组、设备维度、时段、历史锚点、比较模式与当前身份。同组内存指标及同设备方向切换保留视口。文件系统按完整挂载身份区分，容量、比例与 inode 切换重置。 |
| 服务 | 仅当前有权读取、租约有效且已声明采集的实例可打开趋势。起点裁剪到本次启动，CPU 仍需完整一分钟。重启产生独立实例，不能按服务名替换。CPU 与 RSS 各有独立视口，关联实例、已提交筛选和时段，关闭弹窗即清除。 |
| 引擎 | 视口绑定部署、指标、时段和身份，返回或重载清除。PostgreSQL 仅读当前容器运行段，趋势最多七天。采集器重启且数据库容器身份不变可延续，数据库进程重启或统计重置时速率按代际留空。容器重建不拼旧段，退出历史另定授权和保留。 |

主机详情凭据续期即清读数和可见缩放、取消请求，权限未明时暂停读取。只为本页已显示内容在内存暂存滚动、缩放与依据，无读数或凭据。账号、Platform Context、委托、完整权限、查询及 System 主机四项事实相同，且本轮资源和趋势全部有效重读后才恢复一次。事实变化、读取失败、授权恢复前再轮换、离页或重载均丢弃暂存。

多序列沿 [6.1](#61-固定指标目录) 和 [6.2](#62-资源查询与预算) 一次读取，指标与设备须匹配同一网格，错设备、缺序列或错网格拒整图。按有效值选显示单位，每条保留零与缺样；所选指标或方向决定采样明细。

| 主机趋势 | 专用展示与计算 |
| --- | --- |
| 运行时长 | 由完整已加载范围的最大有效时长选择秒／分钟／小时／天，换级点为 60／3,600／86,400 秒。轴与提示同单位并显示两位小数，全缺样时轴默认秒。缩放不重新选单位，API 保留秒，卡片和采样明细沿复合时长。 |
| 磁盘与网卡 | 同一磁盘读写画折线，同一网卡收发画并排柱，按完整一分钟平均字节速率展示。两方向使用同一 IEC 自适应速率轴、独立图例及末次评估值，磁盘轴标明“磁盘读写吞吐”和单位，网卡关闭密集常显标签。保留原时段、步长、全部返回点及每序列 1,000 点上限，不插值、求和、分桶或换算为流量总量和带宽利用率。 |
| 内存 | 总量、可用量、使用率同图，左轴为共用 IEC 容量单位，右轴为 0–100% 使用率。只换算容量单位，使用率独立消费，容量缺样不改写有效使用率。比较仅使用使用率，单图不能判定泄漏。 |

#### 相邻时段比较

主机 CPU 忙碌率／内存使用率和服务 CPU／RSS 支持 5 分钟、1 小时、24 小时环比。以结束锚点 T、时长 W 一次读两倍范围，本期 `(T-W,T]`，上期 `(T-2W,T-W]`。固定历史 end 不推进，七天保留曲线但不支持约十四天的比较。

逐指标核两期完整评估网格，用未舍入值算均值及本期减上期，有效零可参与。缺样、陈旧或裁剪显示不足及有效／预期点数，不用部分平均。评估网格不证明原始抓取完整或精确积分。

主机差值为百分点，展示绝对时间与评估间隔。服务要求两期都在本次实例启动后，CPU 预热点无效；CPU 差用核、RSS 差用 IEC，无增长百分比，图只画本期。模式由 URL 恢复，支持时段切换保留；换实例、关趋势、翻页、提交筛选及切七天清除。失败或撤权沿页面规则清旧比较。

#### 资源总览与验收入口

- **主机。** 一致快照取完整授权集合，含停用，独立于列表。System 单页上限 100，默认双指标限 100 序列即最多 50 台，超限整份 422。台账分纳管、已配置、采集中、待关注；待关注限已接入但失败、过期或未首采，启用未接入及停用另列。
- **TOP5。** CPU／内存分别列应覆盖、有效、缺失、过期和未接入。仅 valid（含零）参加，值降序、同值按 node_id 升序，展示绝对百分比并链接详情。整轮成功才原子发布，缺页或超预算不拼部分。跨主机容量、RSS、容器、共享挂载和引擎集群须另定去重及分母。
- **引擎与实例。** 按各自权限读取完整 System 首页面（至多 100，条数须等于 total）。引擎含 Infra／Business，按纳管、启用且绑定有效、有摘要、待采集展示，停用及绑定失效不进分母；服务只取在线，分未声明、声明无有效摘要、有有效摘要。至少一个 valid 点才算覆盖，目标 UP 只表示采集状态。各类至多一次批量摘要，由总览串行提交，失败及撤权独立，超预算保留台账并标覆盖未知。服务按模块链接缺口筛选，未知时只列台账可证的未声明项。

页面门禁为 `make test-monitor-frontend`，见 [9.1](#91-标准门禁)。实际采样、正式身份和 Safari 各按实测。[节点与主机](testing/evidence/Monitor节点与主机资源历史证据.md) · [实例与服务](testing/evidence/Monitor实例与服务发现历史证据.md) · [引擎页面](testing/evidence/Monitor采集来源与引擎指标历史证据.md#引擎页面导航刷新与缩放)。

### 6.4 HTTP 接口质量（分阶段接入）

全量 HTTP 指标、查询与规则、Python 来源、停源历史和正式产品本机验收，统一见[专题正文](observability/HTTP接口质量.md)。

| 条款导航 |
| --- |
| <a id="停源实例的-http-历史趋势"></a>[停源实例的 HTTP 历史趋势](observability/HTTP接口质量.md#停源实例的-http-历史趋势) |
| <a id="python-全量-http-质量已确认接入边界"></a>[Python 全量 HTTP 质量：已确认接入边界](observability/HTTP接口质量.md#python-全量-http-质量已确认接入边界) |
| <a id="asgi-计量来源与权限"></a>[ASGI 计量、来源与权限](observability/HTTP接口质量.md#asgi-计量来源与权限) |
| <a id="linux-功能实链与请求预算"></a>[Linux 功能实链与请求预算](observability/HTTP接口质量.md#linux-功能实链与请求预算) |
| <a id="编译阶段回执与调用归属"></a>[编译阶段回执与调用归属](observability/HTTP接口质量.md#编译阶段回执与调用归属) |
| <a id="go-进程组与稳定读取"></a>[Go 进程组与稳定读取](observability/HTTP接口质量.md#go-进程组与稳定读取) |
| <a id="目录失败的安全取证"></a>[目录失败的安全取证](observability/HTTP接口质量.md#目录失败的安全取证) |
| <a id="python-来源准备与清理交接"></a>[Python 来源准备与清理交接](observability/HTTP接口质量.md#python-来源准备与清理交接) |
| <a id="验证范围与证据"></a>[验证范围与证据](observability/HTTP接口质量.md#验证范围与证据) |
| <a id="正式-python-后端与接口质量页面的本机隔离验收"></a>[正式 Python 后端与接口质量页面的本机隔离验收](observability/HTTP接口质量.md#正式-python-后端与接口质量页面的本机隔离验收) |
| <a id="入口身份与部署范围"></a>[入口、身份与部署范围](observability/HTTP接口质量.md#入口身份与部署范围) |
| <a id="httptrace-共用资源与构建守卫"></a>[HTTP／Trace 共用资源与构建守卫](observability/HTTP接口质量.md#httptrace-共用资源与构建守卫) |
| <a id="启动交接与失败取证"></a>[启动交接与失败取证](observability/HTTP接口质量.md#启动交接与失败取证) |
| <a id="业务页面与注销断言"></a>[业务、页面与注销断言](observability/HTTP接口质量.md#业务页面与注销断言) |
| <a id="私有证书与离线验证"></a>[私有证书与离线验证](observability/HTTP接口质量.md#私有证书与离线验证) |
| <a id="公共-mtls-前置复验已确认收窄边界"></a>[公共 mTLS 前置复验：已确认收窄边界](observability/HTTP接口质量.md#公共-mtls-前置复验已确认收窄边界) |

<a id="65-分布式追踪与日志关联二期第一批"></a>
### 6.5 分布式追踪与日志关联

SDK 传播、采样与容量、读取授权、查询交互、执行短阶段／Link 和正式身份本机闭环，统一见[专题正文](observability/追踪与日志关联.md)。

| 条款导航 |
| --- |
| <a id="共同预算与-http-保留口径"></a>[共同预算与 HTTP 保留口径](observability/追踪与日志关联.md#共同预算与-http-保留口径) |
| <a id="manager-本机接入与证据"></a>[Manager 本机接入与证据](observability/追踪与日志关联.md#manager-本机接入与证据) |
| <a id="隔离容量基线"></a>[隔离容量基线](observability/追踪与日志关联.md#隔离容量基线) |
| <a id="采样定义与-trace-读取授权"></a>[采样定义与 Trace 读取授权](observability/追踪与日志关联.md#采样定义与-trace-读取授权) |
| <a id="trace-查询与页面交互"></a>[Trace 查询与页面交互](observability/追踪与日志关联.md#trace-查询与页面交互) |
| <a id="trace-筛选与时间窗口"></a>[Trace 筛选与时间窗口](observability/追踪与日志关联.md#trace-筛选与时间窗口) |
| <a id="当前页调用链样本检查"></a>[当前页调用链样本检查](observability/追踪与日志关联.md#当前页调用链样本检查) |
| <a id="http-5xx-样本联动"></a>[HTTP 5xx 样本联动](observability/追踪与日志关联.md#http-5xx-样本联动) |
| <a id="精确-trace-定位与日志入口"></a>[精确 Trace 定位与日志入口](observability/追踪与日志关联.md#精确-trace-定位与日志入口) |
| <a id="trace-详情摘要与时间线"></a>[Trace 详情摘要与时间线](observability/追踪与日志关联.md#trace-详情摘要与时间线) |
| <a id="trace-交互验证与证据"></a>[Trace 交互验证与证据](observability/追踪与日志关联.md#trace-交互验证与证据) |
| <a id="python-同步-http-追踪接入第二批"></a>[Python 同步 HTTP 追踪接入（第二批）](observability/追踪与日志关联.md#python-同步-http-追踪接入第二批) |
| <a id="执行短阶段与-trace-link第三批"></a>[执行短阶段与 Trace Link（第三批）](observability/追踪与日志关联.md#执行短阶段与-trace-link第三批) |
| <a id="正式身份的本机隔离闭环"></a>[正式身份的本机隔离闭环](observability/追踪与日志关联.md#正式身份的本机隔离闭环) |
| <a id="入口四身份与执行链"></a>[入口、四身份与执行链](observability/追踪与日志关联.md#入口四身份与执行链) |
| <a id="租户阶段与浏览器首败"></a>[租户阶段与浏览器首败](observability/追踪与日志关联.md#租户阶段与浏览器首败) |
| <a id="凭据与产品准备"></a>[凭据与产品准备](observability/追踪与日志关联.md#凭据与产品准备) |
| <a id="产品构建分类与增量观测"></a>[产品构建分类与增量观测](observability/追踪与日志关联.md#产品构建分类与增量观测) |
| <a id="卷检查点与清理后取证"></a>[卷检查点与清理后取证](observability/追踪与日志关联.md#卷检查点与清理后取证) |
| <a id="http-compile-checkpoints-local"></a>[Go 编译检查点入口](observability/追踪与日志关联.md#http-compile-checkpoints-local) |
| <a id="编译检查点与随行采集"></a>[编译检查点与随行采集](observability/追踪与日志关联.md#编译检查点与随行采集) |
| <a id="volume-checkpoint-follow-acceptance"></a>[卷检查点随行采集](observability/追踪与日志关联.md#volume-checkpoint-follow-acceptance) |
| <a id="采样命令时序与清单读取"></a>[采样命令时序与清单读取](observability/追踪与日志关联.md#采样命令时序与清单读取) |
| <a id="跨层归属与独立诊断预算"></a>[跨层归属与独立诊断预算](observability/追踪与日志关联.md#跨层归属与独立诊断预算) |
| <a id="页面路由与门禁归属"></a>[页面路由与门禁归属](observability/追踪与日志关联.md#页面路由与门禁归属) |

## 七、平台告警与通知

### Monitor Backend 多副本

所有就绪副本处理 HTTP、配置和节点上报。周期评估（租户告警、资源、HTTP、进程、服务可用性、日志过期）由同平台库的单一持会话锁副本执行，只有持锁连接可提交。断线屏蔽迟到写；接手沿持久状态按新评估周期重积连续证据，待命启动不清日志样本或改事件，各规则保留间隔。

通知沿共享 outbox 的原租约恢复，至少一次。站点分别核两个 HTTP 入口、接管、拒绝旧写者、通知领取和节点日志；数据库并发测试单记。

### 瀚高口令到期预警

站点可启用固定规则，观察一套受管瀚高部署的 `business` 和 `syssso`。现有数据库探针身份在瀚高容器内只读两项 `pg_roles.rolvaliduntil`，用独立的采样结果标明数据库读取时间。采集输出限于账号标签、有限到期时间和采样时刻。采样失败不影响业务就绪，监控组件不持有数据库口令。

站点部署流程为该固定来源提供 mTLS，仅接受现有 Prometheus 采集身份。专用抓取作业 `addp_highgo_password_expiry` 由站点固定到这一来源，不接受用户配置目标，普通可配置来源继续经过原认证发现。抓取步长不超过 30 秒，Monitor 只采信同一来源两分钟内的有效样本。重复、过期或缺样不判恢复。

显式启用 `MONITOR_HIGHGO_PASSWORD_EXPIRY_ENABLED=true` 后，Monitor 周期评估每个账号的到期时间。剩余不超过 48 小时为 warning，已到期保持同一事件。轮换后有效样本越过阈值时恢复。事件类别为 `credential_expiry`，主体为独立账号，不改变引擎健康、数据库口令策略或租约。事件记录采样与到期时间，告警查看、事件处理和订阅复用已有平台权限。通知须显式订阅该类别。

验收覆盖有限期限、阈值触发、已到期、缺样、重复采样、轮换后的恢复和通知事件。隔离使用合成样本触发，不改实际数据库时钟及口令策略。现网站点同时核验真实样本、业务探针及全部业务 Deployment。

### 7.1 领域、入口与权限

Monitor 的 `/platform-alerts` 管平台事件、规则、通知目标与投递，Tenant 执行告警独立。System 管日志健康、来源策略、正文及上下文跳转。事件读取／处理、通知读取／管理、规则读取／创建／修改／删除分别授权，首期限平台系统管理员。原日志四表原位归 `platform_alert_*`，共用一套管理和投递链。[历史与通知](#73-历史订阅与通知)。

日志观测器、主机、实例和服务组各用自身身份，不能用主机 UUID 替代日志观测器。事件为 open／acknowledged／resolved，通知为 opened／resolved。确认只表示接手，限时抑制只影响通知。

#### 平台事件列表

服务端先按已提交条件取交集，再计数、排序及分页。严重级别为 `critical` 且仍 `open/acknowledged` 的事件排在首组，确认或抑制不改变优先级。恢复后进入普通组。两组均按 `opened_at DESC,id DESC` 排序，页面消费接口原序，无额外排序或置顶参数。只接受声明的单值参数，未知、重复、非法编码或非法值返回 400，不能丢弃条件扩大结果。

| 条件 | 口径 |
| --- | --- |
| 类别／状态／级别 | `severity=critical\|warning` 精确匹配，空值不限。类别、状态、级别分别显示本地化的“全部”选项，沿默认未恢复、显式 `status=all` 才查所有状态的 URL 约定，已提交选项须与查询一致。 |
| `time_from/time_to` | 只按首次发现 `opened_at`，RFC3339 转 UTC 后年份限 1–9999。下界含、上界不含，可单给一侧，两侧为空不限，同时提交须开始早于结束。 |
| `search` | 只检索告警名称。去首尾空白，最多 100 个 Unicode 字符，大小写不敏感的字面包含匹配，`%`、`_` 和反斜线按普通字符。非法 UTF-8、控制字符、超长或重复均拒绝。空值不限，缺失名称不匹配非空检索。 |
| `host_name` | 同上限和匹配口径，只查当前 `display_name`。非空时以当前 User Bearer 及 `platform.host_node.read` 获取 System 完整有界主机集合，含停用，最多 100 台、五秒／四 MiB。无权、失败或超限即拒绝，不用首批或旧缓存。匹配 UUID 只用于 `resource/host_node` 事件，无匹配为空页。空值无额外读取，不从地址、登记名、运行名或其他主体推断关联。 |

主机、服务实例及 HTTP 规则的名称随首次打开在同一事务冻结到 `resource_evidence/http_evidence/process_evidence.rule_name`，改名、删除、确认、恢复或重投均不改历史。旧证据缺名返回空并显示“未记录名称”。日志名称取固定 signal 目录并按请求语言翻译及检索，规则自定义名称不翻译。列表 `name` 与检索共用同一事实，异常原因独立，名称不用于身份、去重、权限或订阅。

事件列表按已提交条件分页，文本防抖，枚举和确认后的时间即时提交，变更回首页。本地时间转 UTC；URL 时间非法须就近修正，清除时间只撤去该条件。分页、刷新、导航往返恢复已提交范围，手动刷新从 URL 恢复输入。页面不定时拉取；隐藏与回前台按共享计时规则处理。主机名仅适用于主机资源告警，无主机读权时禁编辑，已有 URL 条件仍须判权。说明复用 FieldHelp。[自动筛选](../../common-frontend/docs/components/页面状态与导航.md#自动筛选与已提交范围) · [请求隔离](../../common-frontend/docs/components/页面状态与导航.md#请求取消与迟到响应隔离) · [检索与页面证据](testing/evidence/Monitor告警与规则历史证据.md#alert-evidence-name)

#### 平台规则与事件的共同约束

本节适用服务组、主机及实例规则。HTTP 沿[专题](observability/HTTP接口质量.md)，共用平台协调器与事务 outbox。

- 新规则停用，启用单独操作。时长为 15–300 秒内 15 秒的倍数。合法编辑、启停、删除均走 CAS，评估不增配置版本。有活动事件时删除返回 409。停用、删除不改历史。
- 后台每 15 秒有界评估，不重叠。只以有效且推进的观测积累连续窗口。重复、未知、暂停中断窗口并保留活动事件，恢复有效后重积；恢复条件沿打开时冻结的事实，后续编辑只影响未来事件。
- 网络读取在事务外，提交前复核规则、时间、身份及适用的目标／来源／租约／策略／部署预期，旧结果丢弃。状态、事件和 outbox 同事务，竞争不重复打开。开启与恢复证据分存，未知、等待、暂停不发通知。[通知规则](#73-历史订阅与通知)。

### 7.1.1 服务组失联规则

服务组按部署 ID、模块、Backend／Worker 角色和用途定位，不绑定单副本。集合为 `/platform/service-availability-alert-rules`，候选为其 `/groups`。独立 `monitor.platform_service_availability_rule.read/create/update/delete` 仅授予既有平台系统管理员，另需 `platform.module.read`，候选与管理逐请求以当前 User 读取 System 模块投影。候选仅为可读模块的已声明组，无端点、租户或凭据。每组最多一条，全局 1,000 条，固定 warning，界面时长初始为触发 60 秒、恢复 30 秒。版本和活动事件沿共同约束。

评估只依 System。先在当前部署预期内观察有效在线副本，持久保存资格及组预期签名。首次未证显示“等待确认运行”，旧登记不授权；本组预期实质变化或重启用须重确认，其他组变化不影响资格。Monitor 重启保留资格并重新积累窗口，首次启动失败需另取部署事实。

有资格后，全副本失联达到触发时长才打开，有任一在线达到恢复时长才恢复。必须是新鲜 System 样本，不用调度时钟填补。重复、倒退、间隔超 16 秒、System 失败、超预算或用途未知中断；计划停用或模块停用暂停。资格及状态沿共同提交规则。

事件类别 `service_availability`、主体 `service_group`。打开时冻结组身份、规则名称、有效预期、时长和窗口证据。通知类别须显式订阅。[部署预期与租约事实](observability/主机与采集发现.md#48-服务部署预期与分组租约观测) · [服务组失联测试场景](testing/scenarios/平台观测与语义生命周期.md#服务组失联恢复与通知) · [规则与持久确认](testing/evidence/Monitor告警与规则历史证据.md#2026-10-25-服务组失联规则与持久确认) · [专项准备证据](testing/evidence/Monitor告警与规则历史证据.md#服务失联hosted专项准备与本地runner验证2026-10-26)

受控投影／时钟、页面和 runner 有独立证据。真实 Linux 租约失联及恢复、正式身份、签名通知实收与退出清理仍缺 Hosted 通过证据。

### 7.2 主机 CPU 与内存规则

唯一资源规则接口为 `/api/v1/monitor/platform/resource-alert-rules` 及 `/:id`，按既有资源规则权限加载页签。主体与指标固定，严重级别为 warning。主机从当前授权 System 列表选择，标量规则 `dimensions` 为空对象。按主机、指标和维度唯一，主机与挂载规则共享 1,000 条上限，不随登记或订阅创建。条件的四个参数显式提交，百分比有限且 `0 < recovery < trigger <= 100`，时长沿共同范围。主机详情、事件与对应时段趋势以同一主体和 URL 关联，无权时不附加数据。

| 指标 | 默认打开条件 | 默认恢复条件 |
| --- | --- | --- |
| CPU 一分钟忙碌率 | 严格超过 90%，持续 300 秒 | 严格低于 80%，持续 120 秒 |
| 内存使用率 | 严格超过 80%，持续 300 秒 | 严格低于 75%，持续 120 秒 |

每主机同次查询所需指标及 uptime，最多三项，使用 15 秒固定网格、最多 22 点，超预算拒绝本轮。规则、主机或目标版本、来源、启动、策略或采集生命周期变化时重建窗口。CPU 的整个窗口须在有效边界之后，原始样本时间持续推进，重复 lookback 点、插值和单个最新点不能证明持续。

评估为 risk／normal／unknown／paused。缺样、失效、预算、查询失败或暂停沿共同约束处理中断和活动事件。触发及恢复分别保存规则、主机、目标与策略版本、参数、原始样本首尾、样本数及最小／最大／最新值。

### 文件系统容量规则

与主机规则使用同一 API、Platform User、主机读取及资源规则权限。固定指标 `node.filesystem.used_percent` 按 `used/(used+available)` 对单个挂载求值，默认严格超过 85% 持续 300 秒打开 warning，严格低于 80% 持续 120 秒恢复。参数沿主机规则范围。`dimensions` 须精确包含 `device/mountpoint/fstype`，主机、指标和维度创建后固定。创建或重新启用须有该挂载当前有效容量观测，停用或编辑已有条件不依赖来源健康。来源无文件系统时显示不可用，Desktop 下不得用容器挂载代替 VM 事实。本规则不涵盖绝对容量、inode、耗尽预测或升级状态。

- **挂载行创建**。当前非委托 Platform User 同时具备资源观测、主机读取及资源规则读取／创建权限，且当前容量有效时显示。列表展开及主机详情使用同一 `ResourceAlertRuleEditor`，带入并固定主机和完整挂载，重读当前主机、预设与挂载。缺失、读取被拒或版本不一致时禁止保存，不替换挂载。填写名称并明确保存才创建停用规则，取消不写入，冲突保留输入。主机刷新返回 401／403／404 时关闭并清空草稿，草稿不进入 URL 或持久存储。
- **只读查看**。有规则读取权限的用户可从挂载行进入 `/platform-alerts?tab=rules`，独立于创建／修改权和实时采样。以主机、`metric_key` 及完整三项维度在计数和分页前精确取交集，包含启用和停用规则。无匹配显示空，非法／不完整筛选或读取失败显示错误。刷新与分页保留筛选，浏览器返回恢复主机页，离开规则页清除规则专属筛选。
- **样本与窗口**。精确读取使用率、总量、已用量、普通用户可用量和 uptime，逐次核对完整维度、同次采样及来源、主机、目标与策略版本。完整窗口与最新样本一致性分别核验，不用均值或重复 lookback 代替连续有效样本。总容量、启动、来源、规则或采集状态变化重建窗口。查询失败、重复、过期、超预算或挂载缺失为 unknown，停采为 paused。不同设备或类型不自动转绑，相同三元组也不证明未换盘。
- **证据与卸载**。存储由 `EnsureMonitorStore` 前向维护唯一的主机／指标／维度哈希约束。仍使用 `resource/host_node`，signal 由固定指标及完整维度哈希构成，标量 signal 保持原义。触发、恢复、趋势定位及通知使用保存的维度与同次容量事实，UI 就近显示完整挂载、IEC 容量及未知原因。永久卸载由管理员停用，未恢复事件保留，禁止删除活动规则或隐式结案。

`--case=filesystem-alerts` 专项使用受控挂载指标、真实 Prometheus／持久化及签名 HTTP，证据覆盖原事件打开、缺样保持、恢复与清理。原生主机磁盘压力、个人挂载入口、Hosted 和 T5 依各自实际证据认定。[容量告警历史证据](testing/evidence/Monitor告警与规则历史证据.md#alert-evidence-filesystem)

### 服务实例 CPU 与 RSS 超限规则

使用既有 `monitor.platform_resource_rule.read/create/update/delete` 和 `/api/v1/monitor/platform/process-resource-alert-rules` 及 `/{id}`。从当前授权 System 列表选择已声明采集的 backend、worker、scheduler 或 ingress。固定登记 ID、不可变运行实例身份、启动时刻及指标，不随重启或模块名称迁移。每实例／指标一条，集合最多 1,000 条。

仅支持一分钟 CPU 核数 `process.cpu.core_equivalents` 和 RSS 字节 `process.memory.resident_bytes`（表单 GiB）。阈值为有限正数且恢复低于触发，无统一业务默认。无配额不报使用率，RSS 不直接判泄漏。核 CPU 完整一分钟或 RSS 当前值，持续样本间隔不超 16 秒，启用、编辑、评估器重启、来源变化或缺样重积。写前核来源、租约、策略和版本，失联、退出及缺样按共同未知／暂停规则保留原事件，不另设退出结案。

事件为 `process_resource/module_instance`，证据仅含公开实例身份、指标、阈值及有界采样统计。通知协议为 `addp.platform-process-resource-alert/v1`，须显式订阅。固定版本 Linux T2 覆盖真实 SDK、负载解除后原事件恢复及签名重试，System 身份仍为夹具。正式密码／MFA 页面、容量和 T5 沿独立证据。[实例 CPU／RSS 历史证据](testing/evidence/Monitor告警与规则历史证据.md#alert-evidence-process)

### 7.3 历史、订阅与通知

原位迁移保留历史 ID、时间、投递身份、密文、历史载荷及尝试记录，不重发旧通知。旧目标只订日志，资源、服务组失联、实例资源及 HTTP 类别均须显式订阅。跨类别修改订阅、地址或凭据时须核验所有受影响类别的管理权。

日志与主机资源分别使用 `addp.platform-log-alert/v1` 和 `addp.platform-resource-alert/v1`。各类别沿同一事务 outbox 与 sender，Webhook、邮件和企业微信使用有界重试及人工失败重投，不跨协议回退。无订阅目标仍保存事件，投递失败不回滚，停采或删规则不取消已生成通知。至少一次投递不宣称网络恰好一次。验收只使用一次性受控接收端。[分层门禁](#91-标准门禁) · [告警与规则证据](testing/evidence/Monitor告警与规则历史证据.md)

## 九、验证与交付

### 9.1 标准门禁

新增入口、服务、权限或数据库依赖须同次接入门禁。Owner、依赖、入口和 CI 登记沿[测试与验收规范](addp测试与验收规范.md)。按实际影响验证，分别记录未执行、失败和跳过。

| 层级 | 主要验证内容 | 现有标准入口 |
| --- | --- | --- |
| T0 | 权限目录、Swagger、配置、生命周期、CI 与来源登记 | `make test-platform`、授权及 Swagger 标准检查 |
| T1 | 目录公式、身份、窗口、预算、未知/恢复及清单边界 | 对应 Owner Go/Python 测试，`make test-node-metrics-online-runner` |
| T2 | 真实采集与 mTLS、Prometheus 故障/恢复/保留，规则 CAS、事务与签名通知 | `make test-monitor-metrics`、`make test-monitor-postgres`、`make test-system-iam-postgres` |
| T3 | 权限、URL、缺样、刷新、部分完成、迟到响应、中英文和窄屏 | `make test-monitor-frontend`、`make test-system-frontend`、`make test-console-frontend` |
| T4 | 正式 System/Gateway/User/Service 身份和真实 SDK/exporter/页面闭环 | 已登记 `platform-node-metrics` Hosted suite |
| T5 | 生产安装/停用/升级、真实 OS 权限、资源预算与发布 | 对应 Release suite，不能以本地或 Hosted Linux 替代 |

工作区默认 `make test-changed`，单 Owner 使用 `make test-module MODULE=<owner>`；部署选择/清单导出使用 `make test-dev-lifecycle`。本地数据库先执行 `bash scripts/infra/status.sh` 核实实际映射，仅通过标准入口使用 `addp_test/addp_iam_test`，不接管个人 Infra、不另建数据库。

核心故障覆盖：未部署所有观测设施、仅部署部分、单来源故障、中心故障与恢复、配置/凭据错误、进程重启和地址变化、配额/窗口缺失、跨上下文越权、预算耗尽及退出零残留。生产 HA、规模和全平台容量必须另有证据，不能从设计默认值推断。

### 9.2 Hosted 身份与操作范围

正式入口为 [platform-node-metrics](testing/scenarios/平台观测与语义生命周期.md#platform-node-metrics)，按 `node_metrics_case` 选择 [Hosted workflow](../../.github/workflows/online-t4-gates.yml) 的用例。身份沿[节点控制面的隔离身份](testing/scenarios/平台观测与语义生命周期.md#节点控制面的隔离身份例外)。一次性 Hosted Linux 中经三员 Bootstrap 创建临时平台系统管理员，以真实密码／MFA 登录，浏览器校验后等自然 TOTP 周期，只登录一次，失败停。无个人身份、Token 注入、改时钟或拦截业务 API，Prometheus 用独立最小身份。

| 用途 | 获准操作与判据 |
| --- | --- |
| 默认回归 `regression` | 当轮主机与采集管理、26 项即时／趋势（含 TCP 当前连接）、预算 CAS 与热生效。服务摘要和 CPU／RSS 趋势只读当前实例，经真实 Console／Monitor iframe 核验。不读退出实例历史；单真实主机总览只证明该授权集合。 |
| `engine-admission` | Infra／Business PostgreSQL 可验证临时主机关联、来源发现、批量接入、管理版本冲突与退役；禁止读取租户连接或业务 SQL。[自管引擎部署的自动接入](testing/scenarios/平台观测与语义生命周期.md#自管引擎部署的自动接入) |
| `host-admission` | System 确认主机后，Monitor 正式拒绝采集配置，再对原主机重试。双 Owner 独立回读并退役。仅当轮新主机放行 Monitor；标准生命周期更换 Monitor 进程并注入清单 `ADDP_HOST_NODE_ID`。核验新旧实例、System 实例仍未绑定、停用时拒绝且进程资源和 Ready 正常、重新启用后同实例恢复，页面跳转／返回／刷新定位同一主机。禁止混用 macOS 与 Desktop VM 或修改个人部署、生产 IAM、已登记实例声明。[宿主绑定专项](testing/scenarios/平台观测与语义生命周期.md#清单接入后的真实进程宿主绑定) |
| `complete-comparison` | 最多等 720 秒自然采样，CPU、内存须分别覆盖连续十分钟网格；两项比较及刷新恢复三次均完整。缺样、坏网格、版本不符或超时即失败，不补样或降低完整度，不重复内存压力和故障注入。 |
| 资源告警与 `cpu-pressure` | 仅当轮规则、事件／投递、回环 HTTPS Webhook 与临时凭据。加压前依新鲜样本定标并发布阈值。内存上限为 2 GiB 与当前可用内存 25% 的较小值；CPU 上限为 1 核与整机 25% 的较小值，单次最多 300 秒，用固定镜像，启动前核对硬配额、启动后核对 cgroup v2 `cpu.max`。验打开、释放恢复和签名重试，缺样保持由内存场景验证。禁止事后调阈值、改历史、数据库或 exporter 内容；确认／抑制、人工重投、邮件和生产满载另验。[主机资源告警](testing/scenarios/平台观测与语义生命周期.md#主机资源告警) |

场景 1,800 秒，浏览器 240／300 秒，Job 60 分钟。告警完成后原子保存阶段证据，页面及各 Owner 读取分别判定。失败即撤本轮压力容器，保留容器内超时及 Hosted 销毁边界。退出经原 API 退役配置，释放压力和接收端，销毁临时身份、部署、卷及仓库外凭据并核零残留。历史留至隔离环境销毁。

## 十、相关文档

- [术语表](../concepts/addp术语表.md)、[模块架构](../concepts/addp模块架构图.md)、[监控与执行体系](../concepts/addp监控与执行体系图.md)
- [API 设计规范](addp-API设计规范.md)、[授权上下文规范](addp授权上下文规范.md)、[配置介绍](addp配置介绍.md)
- [测试与验收规范](addp测试与验收规范.md)、[技术栈规约](addp技术栈规约.md)
- [Monitor 模块说明](../../monitor/CLAUDE.md)、[System 模块说明](../../system/CLAUDE.md)、[Infra 部署与节点来源](../../scripts/infra/README.md)
- [模块服务运行日志规范](addp模块服务运行日志规范.md)
- [运行日志验收与后续事项](../plan/ADDP模块服务运行日志设计.md)

技术依据（组件行为参考，实际版本与部署条件以技术栈及 Infra 契约为准）：

- [Prometheus HTTP SD](https://prometheus.io/docs/prometheus/latest/http_sd/)、[配置](https://prometheus.io/docs/prometheus/latest/configuration/configuration/)、[存储](https://prometheus.io/docs/prometheus/latest/storage/)
- [node_exporter 容器部署](https://github.com/prometheus/node_exporter#docker)、[exporter-toolkit Web/TLS](https://github.com/prometheus/exporter-toolkit/blob/master/docs/web-configuration.md)
- [Linux 磁盘统计](https://www.kernel.org/doc/html/latest/admin-guide/iostats.html)、[OpenTelemetry 采样](https://opentelemetry.io/docs/concepts/sampling/)
