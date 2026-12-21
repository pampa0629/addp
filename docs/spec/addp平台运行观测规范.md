# ADDP 平台运行观测规范

本规范定义平台观测的身份、权限、查询和告警。概念见[监控与执行体系图][doc1]，实现状态和验收缺口见[后续专题](../plan/ADDP平台运行监控与可观测性设计.md)。

| 主题 | 权威正文 |
| --- | --- |
| 主机与采集发现 | [主机与模块绑定、纳管接入、采集发现、引擎部署及 PostgreSQL／Redis／MinIO 专业来源](observability/主机与采集发现.md) |
| HTTP 接口质量 | [全量 HTTP 指标、查询与规则、Python 来源、停源历史和正式产品本机验收](observability/HTTP接口质量.md) |
| 追踪与日志关联 | [SDK 传播、采样与容量、读取授权、查询交互、执行短阶段／Link 和正式身份本机闭环](observability/追踪与日志关联.md) |

## 一、适用范围

覆盖主机、当前模块实例、受限查询与平台告警。任务执行、日志正文和引擎数据归各自 Owner。

## 二、交付边界

主机台账、采集发现、资源、进程 CPU／RSS／时长、趋势总览及主机 CPU／内存规则已交付。引擎、配额、追踪和规模按实际收据认定。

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
| <a id="采集来源统一部署分组2026-11-04"></a>[采集来源统一部署分组（2026-11-04）][doc2] |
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
| 自身 cgroup 采样 | Linux Common SDK 显式选择 `cgroup_v2=true` 后已接入自身组原始量及内核身份；仅有组样本不证明独立容器或配额，见 [6.1][doc3] |
| 单实例资源组观测 | 已接通部署证明关联、System 投影及 Monitor 单实例即时查询／页面；利用率仍须完整、新鲜且匹配的限制层级证明，见 [6.1][doc3]、[6.2](运行指标与资源查询.md#62-资源查询与预算) |
| cAdvisor 容器视图 | 已有受控来源准入内核；其标准节点部署与容器资源视图尚未交付 |

Desktop 来源以非 root 运行，独立 bridge／PID／挂载命名空间、只读根、cap_drop=ALL 和 no-new-privileges；禁止挂宿主根、设备或 Docker Socket。远程 Engine、非 Linux Engine 和未知环境拒绝接入。共享 cgroup 的 T2 只验证组采样，独立容器限制层级、正式身份配额页面须另验。[实例与服务发现证据](testing/evidence/Monitor实例与服务发现历史证据.md)

### 已安装引擎采集来源的统一恢复

全量本地启动／重启在刷新部署事实前显式选择 `host`、`infra`、`business`，只恢复所选作用域且已启用的来源；局部模块和 Hosted 精确进程跳过恢复及末尾状态检查。可选观测失败使命令非零，业务继续运行，末尾分别报告操作回执和只读状态。根与 Business 分域读配置，Meilisearch 等沿各自部署契约。作用域与来源以[统一采集入口](../../scripts/infra/metrics-sources.py)、[产品来源登记](../../scripts/utils/metrics-project.py)和[部署指南](../guide/addp部署和开发步骤.md#startup-source-recovery)为准。

Redis／MinIO 按[恢复与校验](../../scripts/infra/docs/指标中心与来源.md#redisminio-恢复与校验)执行，主机另见[显式安全恢复](#主机采集来源的显式安全恢复)。

- `up` 先核 TLS、身份与精确镜像，缺镜像才构建，不覆盖跨域同标签。准备失败保留现场，应用失败清本方来源并关闭本方账号。`down` 不依赖新证书或构建。
- `recover` 核原安装、配置、凭据、权限、证书字节、端口、容器身份、私网地址、启动时刻和卷。仅同库容器重启／变址或本方来源停止／丢失可重建。保留健康来源，不启动数据库、不读业务数据、不安装或轮换账号。停用、证明不全、容器替换或其他漂移均拒绝，由部署者显式应用。前后重核库与账号，失败仅清本轮重建来源，保留账号和权限。
- `status` 只读核归属、运行身份、镜像和卷工具声明，异常不能报健康。账号、配置与卷内容由恢复核验。私有卷检查限本方短时、限额、无网络、非 root 只读挂载，禁挂数据库卷、宿主目录及 Docker Socket，退出核回收。

[启动失败只读排查](../../scripts/infra/docs/指标中心与来源.md#startup-observation-stage-failures)分列首败、未知原因与清理未确认。阶段不能证明根因，不自动重试，只公开固定原因码，不泄露私有日志、路径、标识或凭据。生命周期 T1 与独占来源 T2 核保持、恢复、拒绝及清理。Prometheus／Monitor 实际采样、个人环境与正式 Hosted 各自取证。

### 主机采集来源的显式安全恢复

部署者按次运行 `python3 scripts/infra/metrics-sources.py recover --scope host --kind node`。省略主机作用域的批量恢复跳过主机，不设守护、自启或定时任务。共享项目按[工作区与资源归属][doc2]核验，显式应用也不得越权。

与生命周期共用非阻塞锁。成功 `up` 在仓库外保存不含私钥的[安装证明](../../scripts/infra/docs/指标中心与来源.md#恢复与安装证明)，`down` 或 `up` 失败使其失效。核对完整服务集、身份、输入、镜像、证书、安全配置及容量卷，缺证、停用或漂移均拒绝。只启动原安装中已停止的容器，缺失不重建，不拉镜像或新增宿主挂载。前后重核，失败只停本轮启动项，保留既有容器和容量卷。最终在 Monitor 核对应主机的新鲜 mTLS 样本。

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

核对固定指标、容器证明、趋势和请求质量。未观测到的值不能当作零。

<a id="61-固定指标目录"></a><a id="磁盘与卷容量"></a><a id="62-资源查询与预算"></a><a id="63-趋势时段比较与总览"></a><a id="页面导航筛选与刷新"></a><a id="主机列表行内明细与即时展示"></a><a id="服务列表与主机关联"></a><a id="趋势组合视口与历史范围"></a><a id="相邻时段比较"></a><a id="资源总览与验收入口"></a><a id="64-http-接口质量分阶段接入"></a><a id="65-分布式追踪与日志关联"></a><a id="65-分布式追踪与日志关联二期第一批"></a><a id="asgi-计量来源与权限"></a><a id="go-进程组与稳定读取"></a><a id="http-5xx-样本联动"></a><a id="http-compile-checkpoints-local"></a><a id="httptrace-共用资源与构建守卫"></a><a id="linux-功能实链与请求预算"></a><a id="manager-本机接入与证据"></a><a id="python-全量-http-质量已确认接入边界"></a><a id="python-同步-http-追踪接入第二批"></a><a id="python-来源准备与清理交接"></a><a id="trace-交互验证与证据"></a><a id="trace-查询与页面交互"></a><a id="trace-筛选与时间窗口"></a><a id="trace-详情摘要与时间线"></a><a id="volume-checkpoint-follow-acceptance"></a><a id="业务页面与注销断言"></a><a id="产品构建分类与增量观测"></a><a id="停源实例的-http-历史趋势"></a><a id="入口四身份与执行链"></a><a id="入口身份与部署范围"></a><a id="公共-mtls-前置复验已确认收窄边界"></a><a id="共同预算与-http-保留口径"></a><a id="凭据与产品准备"></a><a id="卷检查点与清理后取证"></a><a id="启动交接与失败取证"></a><a id="当前页调用链样本检查"></a><a id="执行短阶段与-trace-link第三批"></a><a id="正式-python-后端与接口质量页面的本机隔离验收"></a><a id="正式身份的本机隔离闭环"></a><a id="目录失败的安全取证"></a><a id="私有证书与离线验证"></a><a id="租户阶段与浏览器首败"></a><a id="精确-trace-定位与日志入口"></a><a id="编译检查点与随行采集"></a><a id="编译阶段回执与调用归属"></a><a id="跨层归属与独立诊断预算"></a><a id="采样命令时序与清单读取"></a><a id="采样定义与-trace-读取授权"></a><a id="隔离容量基线"></a><a id="页面路由与门禁归属"></a><a id="验证范围与证据"></a>[运行指标与资源查询](运行指标与资源查询.md)

## 七、平台告警与通知

按规则核对部署预期、首次确认、失联与恢复。评估、持久化和通知分别验收。

<a id="monitor-backend-多副本"></a><a id="瀚高口令到期预警"></a><a id="71-领域入口与权限"></a><a id="平台事件列表"></a><a id="平台规则与事件的共同约束"></a><a id="711-服务组失联规则"></a><a id="72-主机-cpu-与内存规则"></a><a id="文件系统容量规则"></a><a id="服务实例-cpu-与-rss-超限规则"></a><a id="73-历史订阅与通知"></a>[平台告警与通知](平台告警与通知.md)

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

按[标准入口](addp测试与验收规范.md#三标准入口)选择工作区及 Owner 门禁。部署选择与清单导出用 `make test-dev-lifecycle`。本地先以 `bash scripts/infra/status.sh` 核映射，仅用 `addp_test`、`addp_iam_test`，不接管个人 Infra 或另建库。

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

- [术语表](../concepts/addp术语表.md)、[模块架构](../concepts/addp模块架构图.md)、[监控与执行体系][doc1]
- [API 设计规范](addp-API设计规范.md)、[授权上下文规范](addp授权上下文规范.md)、[配置介绍](addp配置介绍.md)
- [测试与验收规范](addp测试与验收规范.md)、[技术栈规约](addp技术栈规约.md)
- [Monitor 模块说明](../../monitor/CLAUDE.md)、[System 模块说明](../../system/CLAUDE.md)、[Infra 部署与节点来源](../../scripts/infra/README.md)
- [模块服务运行日志规范](addp模块服务运行日志规范.md)
- [运行日志验收与后续事项](../plan/ADDP模块服务运行日志设计.md)

技术依据（组件行为参考，实际版本与部署条件以技术栈及 Infra 契约为准）：

- [Prometheus HTTP SD](https://prometheus.io/docs/prometheus/latest/http_sd/)、[配置](https://prometheus.io/docs/prometheus/latest/configuration/configuration/)、[存储](https://prometheus.io/docs/prometheus/latest/storage/)
- [node_exporter 容器部署](https://github.com/prometheus/node_exporter#docker)、[exporter-toolkit Web/TLS](https://github.com/prometheus/exporter-toolkit/blob/master/docs/web-configuration.md)
- [Linux 磁盘统计](https://www.kernel.org/doc/html/latest/admin-guide/iostats.html)、[OpenTelemetry 采样](https://opentelemetry.io/docs/concepts/sampling/)

[doc1]: ../concepts/addp监控与执行体系图.md
[doc2]: observability/主机与采集发现.md#采集来源统一部署分组2026-11-04
[doc3]: 运行指标与资源查询.md#61-固定指标目录
