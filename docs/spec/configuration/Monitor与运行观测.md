# ADDP 配置：Monitor与运行观测

[返回配置规范](../addp配置介绍.md)

## 平台观测配置边界

指标、集中日志和追踪的部署选择、中心设施端点及进程启动输入属于部署配置，专用凭据属于 Secret。Monitor 拥有监测目标、阈值、采样/查询策略及其他普通运行配置；System 只维护节点和已有模块/实例/引擎身份，不代存观测策略。

标准生命周期只为已选能力准备并校验组合配置。未选不要求专用 Secret、不远送。配置不全与运行不可用分报，均不阻断业务或 Monitor 整体 Ready。禁止环境变量覆盖持久化策略或另设存储、采集回退路径。[部署、状态与验收](../addp平台运行观测规范.md)

Go 自身进程采集由唯一启动输入 `ADDP_PROCESS_METRICS_DEPLOYMENTS` 选择。空值表示未选择；非空值是最多 1000 项、256 KiB 的严格 JSON 数组，每项包含 `module_name`、`role`、明确本机 IP:端口 `listen`、同时对 Monitor 和中心可达的 HTTPS `/metrics` 地址 `endpoint`、仓库外绝对证书目录 `tls_dir`。同一模块/role 只能出现一次，各监听地址和采集端点不得重复。每个进程只消费匹配自身正式登记模块/role 的一项；不同部署或副本由部署方注入各自值。不能从业务 URL 拼接采集地址，不自动寻找端口，也不新增每模块默认端口表。

仅当同一部署对象显式设置 `cgroup_v2: true` 时，SDK 才读取当前进程所属 cgroup v2 的固定 CPU／内存用量及内核身份；省略或 false 时不读取组统计。选择是部署采集输入，不是容器关联或限额证明，不增加浏览器开关，不默认作用于原生开发进程。非 Linux、来源不可读或边界变化时不发布组样本，原进程 CPU／RSS／时长保持独立；不把不可用生成有效零值。

标准容器入口在可选 Metrics 部署预检通过时，使用 `scripts/prod/generate-process-metrics-platform.py` 将现有 `ADDP_PROCESS_METRICS_DEPLOYMENTS` 数组按标准 Go module／role 精确投射到对应容器，服务器证书目录只读挂载；不设置资源额度、host PID/cgroup 命名空间或 Docker socket。未选择的容器不注入 SDK 输入，不支持或无效配置不阻断业务启动。System 只读挂载既有 `ADDP_DEPLOYMENT_DISCOVERY_DIR`；同一部署观察进程在其部署身份可读宿主 proc 命名空间及完整 cgroup v2 层级时发布容器证明；权限不足即不可核验，不提升应用权限，Mac Docker Desktop 不具备宿主完整层级证明时不发布有效配额。原生开发计划不迁移为容器配置。

标准开发入口使用唯一 `ADDP_DEV_PROCESS_METRICS_PLAN` 编排上述输入，开发根 `.env` 不直接填写 `ADDP_PROCESS_METRICS_DEPLOYMENTS`。计划为空表示未选择，非空为最多 1000 个启动单元、256 KiB 的严格 JSON 对象；键是具体启动单元名称，每个值包含上述五项必需字符串字段，并可显式选择下述 `cgroup_v2` 布尔值。启动单元沿标准生命周期名称，例如 `quality-worker-1`、`quality-worker-2`、`meta-worker-1`、`meta-worker-2`、`transfer-bounded-worker-1`、`transfer-bounded-worker-2`、`transfer-continuous-worker-1`、`transfer-continuous-worker-2`；两类 Transfer Worker 的正式 role 仍均为 worker。不同启动单元可有相同 module/role，监听地址、采集端点和证书目录须各自独立。完整计划拒绝重复键、未知字段、必需字符串字段的非字符串或空值、非布尔 `cgroup_v2` 以及重复来源；启动时校验选中项与正式 module/role 一致。SDK 继续拥有端点、IP、端口及 TLS 的完整校验，不复制到启动编排层。

标准入口在真正创建每个 Go 子进程时，将选中项派生为单项 SDK 数组；未选择时显式注入空字符串。SDK 的根环境补齐不得覆盖该值。旧根 SDK 输入非空与新计划冲突、计划结构错误或选中身份不符时，只关闭本次可选采集并输出封闭诊断码，业务照常启动；不读取旧输入作为 fallback，不自动换端口。产品容器及其他部署系统继续直接注入各自进程的 SDK 输入，不消费开发计划。开发计划不自动增加副本；Quality 的单、双 Worker 由 `ADDP_DEV_QUALITY_WORKER_REPLICAS` 选择，Meta 的单、双 Worker 由 `ADDP_DEV_META_WORKER_REPLICAS` 选择，Transfer 两类分别由 `ADDP_DEV_TRANSFER_BOUNDED_WORKER_REPLICAS`、`ADDP_DEV_TRANSFER_CONTINUOUS_WORKER_REPLICAS` 选择，均默认 1、只接受 1 或 2；持续同步双副本拒绝固定 `TRANSFER_CONTINUOUS_WORKER_INSTANCE_ID`。其他同类型多副本也必须先由标准生命周期明确支持，再分别声明启动单元，由部署入口向各进程注入独立值，运行实例 ID 仍在每次启动时自动生成。标准 Hosted 开发部署同样使用该计划，不保留第二种开发启动路线。

证书目录仅含部署提供的 `ca.crt/server.crt/server.key`，来源使用独立采集客户端 CA 做 mTLS；来源证书 SAN 必须覆盖声明地址及准入后固定的实际采集 IP，使用 DNS 声明时同时覆盖该 DNS 名称，不以 server_name 覆盖校验。SDK 启动校验声明地址，Monitor 与中心按唯一固定 IP 校验。平台不签发证书、不放宽 TLS、不复用中心健康身份。只有配置和端点实际启动成功才随当前进程登记发布私有采集声明；关闭、配置失败、证书错误或监听冲突只记录封闭诊断码，不阻塞业务登记或 Ready。此输入不是 System 普通配置或 Monitor 采集策略，改变它须重启对应进程生成新实例身份。System 普通实例 DTO 不公开端点或证书位置。

macOS 本地 Docker Desktop 的唯一宿主通道输入为 `ADDP_METRICS_DESKTOP_LOOPBACK_PORTS`，空值关闭转换，非空为最多 96 个不重复的规范非零端口，以逗号分隔且不含空项或空格。该输入只改变同一 HTTP SD Job 中已发现来源的传输地址：先保留原 `instance`，将列表内 `127.0.0.1:端口` 精确转换为同端口 `host.docker.internal`；其他地址与端口不转换。它不授权来源、不部署来源、不扩大采集预算、不覆盖 Monitor 的 CIDR/端口准入策略。来源服务器证书同时覆盖回环 IP 与宿主通道 DNS；不覆盖 TLS server_name。配置变更须由标准指标入口重新应用中心。原单端口输入已删除，不保留兼容读取。

Python Agent/Copilot 的单进程 backend 复用同一开发计划、SDK 五字段输入及产品只读证书投射；不新增 Python 专用端口表或第二个开关。发布 HTTP 指标、身份、启动时间，以及本进程的累计 CPU 秒数与当前 RSS 字节数。选择 `cgroup_v2=true` 时拒绝当次可选来源。来源成功绑定后才随同一正式注册发布 `process_metrics`；当前实例声明不可变，未选择或源准备失败不发布，运行中源不可用沿 scrape 失败表达。指标与 Trace 开关独立，业务 Ready 不依赖来源；其资源及全量语义见运行观测规范 6.4。

## 告警评估与通知策略

Monitor 按当前配置周期评估每个任务最新根 execution 的公共 metadata，普通运行信号来自 pending/running，schema blocked 信号只来自该最新 execution 的 failed + schema_change.status=pending。更新的根执行取代旧信号，不回扫历史 pending 记录；具体口径见[Transfer 同步执行规范](../tasks/Transfer同步执行.md)。该配置不进入任务 JSON；Monitor 不因此读取 Transfer 私有表或业务 Kafka。

Monitor 的告警评估和 Webhook/邮件投递策略属于 Monitor-owned `platform_only` 普通运行配置，统一由配置管理入口 `monitor.configuration` 的运行策略分组维护。`/settings/runtime-policy` 读取和保存 Monitor 持久化配置，按版本执行并发校验；保存后按 `restart_required` 生效，Monitor Backend 在下次启动时加载配置，再创建 evaluator 和 dispatcher。配置读取或校验失败应明确报错，不回退环境变量。

运行策略的定义默认值如下，表中时间单位为秒；这些字段不能写入根 `.env`、任务 JSON 或普通用户请求：

| 策略 | 字段 | 定义默认值 |
| --- | --- | --- |
| 告警评估周期 | `alert_evaluation_interval_seconds` | 15 |
| Webhook / 邮件轮询周期 | `webhook_dispatch_interval_seconds` / `email_dispatch_interval_seconds` | 均为 2 |
| Webhook HTTP / 邮件 SMTP 超时 | `webhook_http_timeout_seconds` / `email_smtp_timeout_seconds` | 10 / 15 |
| Webhook / 邮件领取租约 | `webhook_lease_duration_seconds` / `email_lease_duration_seconds` | 均为 30 |
| Webhook / 邮件最大投递次数 | `webhook_max_attempts` / `email_max_attempts` | 均为 8 |
| Webhook / 邮件初始退避 | `webhook_retry_initial_backoff_seconds` / `email_retry_initial_backoff_seconds` | 均为 5 |
| Webhook / 邮件最大退避 | `webhook_retry_max_backoff_seconds` / `email_retry_max_backoff_seconds` | 均为 300 |

评估和轮询周期、超时、最大尝试次数及退避时间必须为正；领取租约必须大于对应投递超时，初始退避不得大于最大退避。默认值属于 owner 的配置定义，不是可与持久化值并行修改的另一份配置。

Webhook 私网访问开关和 Console 外部地址仍属于部署安全边界：

```bash
# 默认 false：只允许 HTTPS 公网目标；本地或受管内网联调时才显式开启。
MONITOR_WEBHOOK_ALLOW_PRIVATE_NETWORKS=false
```

`MONITOR_WEBHOOK_ALLOW_PRIVATE_NETWORKS` 只能由部署者设置，API 不提供绕过开关；关闭时拒绝 HTTP、环回、私网、链路本地和云 metadata 目标。通知链接使用部署输入 `MONITOR_CONSOLE_BASE_URL`：本地开发由 `scripts/dev/ports.sh` 注入 Console 实际地址，产品 Compose 从 `ADDP_PUBLIC_ORIGIN` 派生统一入口。Webhook destination 的 HMAC secret 使用平台统一 `ENCRYPTION_KEY` 做 AES-256-GCM 加密，不新增 Monitor 私有加密密钥。

SMTP Relay 作为 Monitor-owned 平台强类型资源，由同一配置入口的 SMTP Relay 分组通过 `/settings/smtp-relay` 管理。地址、端口、TLS 模式、发件身份和用户名是普通资源字段；密码只能通过独立 `/settings/smtp-relay/credential` 接口写入或删除，使用平台 `ENCRYPTION_KEY` 加密保存，读取接口的 `credential` 仅返回 `configured/version`。资源版本与凭据版本分别管理，均在下次 Monitor Backend 启动时加载。

Console 的 SMTP 投递页签在读取配置成功后展示表单，只有具有 `monitor.configuration.update` 的会话可以编辑普通字段、输入新密码并保存。读取失败后隐藏表单，用户可重新读取。

邮件只允许 `starttls|tls`，不支持明文或机会式降级，也不根据端口猜测 TLS 模式。SMTP 未配置或 Relay 未启用时邮件 dispatcher 不启动，既有 `pending` outbox 会在补齐配置并重启后继续投递。启用时必须具有合法地址、端口和发件身份；配置用户名时必须同时具有密码凭据。SMTP 密码不进入 System Engine、任务 JSON、租户 API 或投递审计。

## 模块服务运行日志配置

`ADDP_OBSERVABILITY_LOGS_ENABLED` 默认 `true`，仅接受 `true/false`。关闭后标准 Infra 不再为日志创建 Loki、Alloy、查询代理、观察器或存储初始化容器，核实工作区后停止已部署日志组件并留卷。日志凭据不进核心校验。System 停用观察器 Client 并撤权，Monitor 暂停新观测和链路评估。保留告警与投递历史，关闭不产生恢复事件。新生命周期重置连续异常／恢复计数，须重新积足样本。无效值只影响本能力，配置随组件及 System／Monitor 生命周期生效。

本地接收与清理继续，容量、时长、目录权限不变。先核核心 Infra，再预检和启动日志。Compose 会校验未选 Profile，核心阶段用无分配日志端口占位，日志阶段解析实际映射。日志失败使整体返回非零，开发和生产入口仍按核心状态启动业务并报告部分失败。关闭时 System 正文查询返回 `503`，不读宿主文件；Monitor 上报返回 `409`，配置无效返回 `503`。

`ADDP_PROCESS_INSTANCE_ID` 由标准启动入口生成，不写入 .env；`ADDP_RUNTIME_LOG_ROOT` 指向节点受控日志根目录。日志按实例分段，应用统一 JSON 输出。`ADDP_RUNTIME_LOG_SEGMENT_BYTES`、`ADDP_RUNTIME_LOG_INSTANCE_BYTES`、`ADDP_RUNTIME_LOG_NODE_BYTES` 和 `ADDP_RUNTIME_LOG_SOURCE_HOURS` 分别控制段、实例、节点限额与最长源保留期；额度优先于时长。技术探针 `runtime-probe` 的已关闭源段按最后写入时间保留最多一小时（不超过源保留配置），持续探针接收器按小时轮转；业务源仍使用配置时长。`LOKI_URL` 是 System 服务端受控查询地址，空值表示未接入；`LOKI_RETENTION_HOURS` 默认 168，须与 Loki Compactor 配置一致。日志存储和源文件不是零丢失归档，不以 positions 证明远端收妥。完整契约见 [模块服务运行日志规范](../addp模块服务运行日志规范.md)。

### 平台日志链路观测与通知

日志凭据初始化统一使用 `scripts/utils/observability-env.sh`。启用集中日志时，开发启动将缺失的日志秘密写入根 `.env`；Online 启动必须提供仓库外绝对路径 `ADDP_ONLINE_ENV_FILE`，且该文件不能位于 Artifact 目录。Hosted 在已准入的 owner-only 秘密目录内创建 `runtime.env`，在 Infra 启动前生成并导出凭据，退出时销毁；不生成根 `.env`，不放宽个人环境数据卷删除保护。已配置的秘密不轮换，无新增配置时不改写文件。

`ADDP_RUNTIME_LOG_OWNER` 是日志观察器与清理器的数值 `UID:GID`。标准宿主启动使用调用用户身份并提前创建 `logs` 和源目录；直接容器部署未覆盖时使用 `0:0`，覆盖值须与受控源目录所有者一致。root 业务容器中的独立日志接收器使用源目录所有者身份写入，业务进程身份保持原样；目录 `0700`、文件 `0600` 不放宽，也不自动修改既有目录所有权。

节点观察器与本节点的应用接收器使用相同的 `ADDP_HOST_NODE_NAME`。部署方为每个观察器分配单独的 `LOG_OBSERVER_SERVICE_CLIENT_SECRET`，通过 System 部署命令 `provision-log-observer <node>` 从标准输入传入含 `secret` 的 JSON，签发 `addp-log-observer-<node>` 身份。System 和 Monitor 按同一份逗号分隔的 `ADDP_LOG_OBSERVER_NODES` 清单核对已认证的服务身份。K3s 中该清单在同一服务的所有副本上一致。每个观察器只接收本节点的秘密，通过 System 确认本轮技术标记。Loki 全站读取凭据由中心查询端持有。

`LOG_OBSERVER_SYSTEM_URL` / `LOG_OBSERVER_MONITOR_URL` 是 Infra 到控制面的受控地址，默认 `http://host.docker.internal:8180` / `http://host.docker.internal:8100`；使用非默认端口或容器部署时必须按实际地址设置。观测器每 30 秒采样，探针最多 20 秒，上报最多尝试两次，不上传日志正文。监测阈值通过 Monitor 平台规则 API 统一管理。

通知目标由平台管理员在 Monitor 唯一“平台告警”页面配置，System 日志链路页仅提供诊断和上下文跳转，Webhook 签名凭据与目标字段分开写入、加密保存；企业微信 `wecom` 目标的完整机器人地址仅通过凭据接口写入，key 使用现有 ENCRYPTION_KEY 加密，普通目标和投递读取不回显 key。邮件复用 Monitor-owned SMTP Relay。未配置目标或 SMTP 时明确显示未配置状态，不计为已通知。通知采用事务 outbox 和至少一次投递，通用 Webhook 接收方可按投递 ID 去重；企业微信群消息保留投递 ID，但可能重复或乱序，不提供接收方自动去重保证。失败达到尝试上限后保留最终失败记录。

## PostgreSQL 独立来源部署选择

Infra 根 `.env` 与 `business/.env` 分管本域 PostgreSQL 和[Redis](#redis-独立来源部署选择)，不互相继承。每个来源独立于其他来源和指标中心，开关默认 `false`，仅接受 `true/false`。启用须提供仓外 CA、服务器证书和私钥及显式本机私网或回环 IP:端口，无默认或自动避让。私有状态根可选，须在仓外，默认按用户和工作区隔离。

PG 用 `ADDP_POSTGRES_METRICS_ENABLED`、`ADDP_POSTGRES_METRICS_TLS_DIR`、`ADDP_POSTGRES_METRICS_LISTEN` 和 `ADDP_POSTGRES_METRICS_STATE_DIR`。首次随机密码只留私有文件，禁入环境、参数或发现结果。

[PG 账号与来源启停](../../../scripts/infra/docs/指标中心与来源.md#postgresql-采集账号与指标来源启停)随本域下一次生命周期生效。PG 就绪后安装固定函数、验证并重载认证，再启 Login 和来源。停止或停用先停来源、关本方 Login，保留历史与卷。未知会话或凭据丢失拒绝自动修复，不重启数据库。Business 首次切换认证目录由部署者安排标准重建。来源启动不证明发现、专业查询或页面就绪。

## Redis 独立来源部署选择

沿用[各域独立配置与启用条件](#postgresql-独立来源部署选择)。Redis 用 `ADDP_REDIS_METRICS_ENABLED`、`ADDP_REDIS_METRICS_TLS_DIR`、`ADDP_REDIS_METRICS_LISTEN`、`ADDP_REDIS_METRICS_STATE_DIR`。未安装且未启用时不连接 Redis、不要求专用证书。

证书须覆盖规范监听 IP，不自动生成信任。状态根使用绝对目录，默认在 `~/.local/state/addp/` 下。随机密码和归属记录按 `infra/business` 保存，目录 `0700`、文件 `0600`。丢凭据不接管或重置账号。

各自标准 Infra／Business 启停负责应用配置、验证账号归属、持久化原生 ACL 和部署独立 mTLS 来源；停用先停来源再 reset/off 清权，保留数据及私有状态。首次切换原生 ACL 启动由部署方沿标准入口重建 Redis 容器并保留数据卷。采集记录在 Redis 数据卷内更新，不依赖宿主共享目录的动态替换；来源只读挂载专属配置卷，不挂载 Redis 数据或管理员凭据。操作及当前发现缺口见[Redis 采集账号与指标来源启停](../../../scripts/infra/docs/指标中心与来源.md#redis-采集账号与指标来源启停)。

## 指标中心部署选择

`ADDP_OBSERVABILITY_METRICS_ENABLED` 缺省 `false`，只接受 `true/false`，不根据端口探测或证书是否存在推断部署意图。中心采用 `observability-metrics` Profile，与 `observability-logs` 独立；共享生命周期准备只由 `scripts/utils/observability-env.sh` 组织。选择、证书和启动配置随下一次标准 Infra 生命周期生效，不承诺热更新。缺失或故障只影响指标设施，不加入业务 Ready。

`PROMETHEUS_PORT` 首选 `19090`，宿主固定回环发布，开发实际映射由标准入口解析；`ADDP_METRICS_TLS_DIR` 是外部部署证书目录，不是用户可修改的 Monitor 普通配置。启用需要独立 CA、服务器和健康客户端证书；未启用不校验这些专用输入、不创建证书目录。具体文件、用途与容器可读要求见 [Infra 指标中心](../../../scripts/infra/docs/指标中心与来源.md#可选指标中心)。运行状态分别报告 Disabled、Unconfigured、Not deployed、Unavailable 或中心 Ready；当前自身采集与业务资源覆盖分别解释。

节点发现的控制面 origin 由 `PROMETHEUS_SYSTEM_URL/PROMETHEUS_MONITOR_URL` 显式部署，固定 HTTPS 和 API 路径；`ADDP_METRICS_DEPLOYMENT_DIR` 提供独立控制面 CA、来源 CA、采集客户端证书与 Prometheus OAuth Secret 文件。Secret 值精确匹配 System 的独立服务凭据，生成配置只引用文件路径。30 秒 HTTP SD 刷新及 15 秒采样由版本化模板维护。外部目标上限由 Monitor 和 Prometheus 共用的根环境变量 `ADDP_METRICS_TARGET_LIMIT` 指定，缺省 12，可设为 1 至 96。变更预算须重新应用指标中心并重启 Monitor。开发启动和重启在应用前核对本机采集计划。生成产物不能成为第二份可编辑配置。未选择指标不校验这些输入；已选择但输入缺失只使该可选能力启动失败。节点 exporter 和来源防护入口独立部署，不因选择中心而自动安装或取得宿主权限。

Infra CDC 来源分别由 `ADDP_REDPANDA_METRICS_*` 和 `ADDP_KAFKA_CONNECT_METRICS_*` 声明，`ENABLED` 缺省 false；选择后必须提供规范私有 `LISTEN` 和仓库外 `TLS_DIR`，可选 `STATE_DIR` 也须在仓库外。它们仅属于 Infra，使用统一采集管理入口，不创建数据引擎登记；恢复只复用既有安装，不根据组件已运行而自动安装。Connect 原生只读 JMX 由标准 Infra Compose 的策略挂载提供，来源入口不重启组件。详见 [CDC 来源操作与边界](../../../scripts/infra/docs/指标中心与来源.md#infra-cdc-来源)。

主机来源由独立 `ADDP_NODE_METRICS_ENABLED=false` 选择；`scripts/infra/node-metrics.py` 只消费显式导出的根模板部署键，不创建 `.env` 或凭据。选择后要求 `ADDP_NODE_METRICS_LISTEN` 的规范本机 IP:端口，以及仓库外三文件 `ADDP_NODE_METRICS_TLS_DIR`；不根据中心开关或容器探测推断是否采集。同一正式入口支持本机原生 Linux Docker，以及 macOS 上的本地 Docker Desktop Linux VM；后者只发布已验证的 CPU、内存、负载和启动时间等内核全局事实，不提供磁盘/网卡全局指标。仍拒绝远程 Engine 和未知环境；详细权限和证书轮换边界见 [独立 Linux 主机指标来源](../../../scripts/infra/docs/指标中心与来源.md#独立-linux-主机指标来源)。部署成功不替代 System 身份登记、Monitor 目标准入或生产覆盖验收。

Monitor 的可选资源查询使用 `MONITOR_PROMETHEUS_URL` 与独立 `MONITOR_PROMETHEUS_CA_FILE/CLIENT_CERT_FILE/CLIENT_KEY_FILE` 部署输入；不复用采集、节点准入或中心健康证书。缺配置只使资源 API 返回能力未配置，不影响原有 Ready。端点/证书随服务生命周期生效；查询预算是 Monitor 平台普通配置 `/settings/resource-query-policy`，版本/CAS 保存后对新请求立即生效，不通过环境变量配置或回退；在途请求保留开始时的预算版本。具体保护上限和指标目录见 [平台运行观测规范](../addp平台运行观测规范.md#62-资源查询与预算)。

macOS Docker Desktop 按[宿主通道配置](#平台观测配置边界)处理，不改变 mTLS 身份和信任根，禁通配监听、自动换端口或任意读取。中心变更走标准 Infra 生命周期，不隐式重启业务。来源或 Monitor 输入变更由用户按对应模块入口重启。

## Go HTTP 追踪部署

用 `ADDP_OBSERVABILITY_TRACES_ENABLED=true` 显式选择；默认关闭。`ADDP_TRACE_DEPLOYMENTS` 是严格 JSON 数组，每项仅含正式 `module_name`、`role`（backend/ingress）、HTTPS `/v1/traces` 的 `endpoint` 及仓库外绝对 `tls_dir`，每个 module/role 唯一。单个进程只消费自身项，未选择时不导出；不使用 OTEL_* 作为另一套配置。每个 TLS 目录仅含 `ca.crt/client.crt/client.key`，目录 owner-only、私钥 0600，部署者提供独立客户端证书，不复制到仓库、普通配置或浏览器。

中心 `ADDP_TRACE_DEPLOYMENT_DIR` 也是仓库外 owner-only 目录，部署者提供 `server.crt/server.key/source-ca.crt/query-ca.crt`；服务端证书 SAN 覆盖实际来源/查询访问地址，两套客户端 CA 分开。标准 Infra 入口从 Monitor 的 `internal/tracequery/policy.json` 生成共用 Alloy 与 Tempo 配置；日志启用时沿原管线合并，不能再启动第二个 Alloy。Tempo WAL 时间容差随等待加 180 秒生成，避免尾采样后原始历史窗口被排除。

Tempo 使用独立 `TEMPO_BUCKET/TEMPO_S3_ACCESS_KEY/TEMPO_S3_SECRET_KEY`，不得复用日志或 MinIO 根账号；初始化只管理该 bucket 的 20 GiB 配额及其最小账号。72 小时为按容量约束的保留配置，另预留约 5 GiB WAL/工作空间，不构成文件系统硬配额。Alloy/Tempo 资源、采样及预算计算见[正式规范 6.5](../addp平台运行观测规范.md#65-分布式追踪与日志关联二期第一批)。

Monitor 查询通过独立 `MONITOR_TEMPO_URL` HTTPS origin 和 `MONITOR_TRACE_TLS_DIR` 三文件客户端目录访问只读代理，不能复用来源证书。原生开发显式使用 Infra 实际回环映射；容器部署由唯一生产入口将 SDK 数组与私有目录投影为每服务独立只读挂载，查询目录仅挂 Monitor。改变部署输入由用户按标准生命周期重启相应进程；配置失败或中心故障不影响业务 Ready，接受导出不等于采样保留回执。

标准 Infra 由查询代理在 `addp-network` 承接宿主回环发布，并经内部 `trace-backend` 读取 Tempo。Tempo 仅连接内部网络，不发布宿主端口。查询与回环健康检查共用同一个通过 Docker DNS 动态解析的 Tempo 上游。Tempo 重建并更换地址后，原代理应自行恢复；恢复期间查询可暂时失败。Trace 部署及状态检查须核对当前工作区的 Tempo、查询代理与共享 Alloy、查询代理健康、Alloy 的 Trace 配置和实际 OTLP／查询端口映射。端口缺失报告 Trace 不可用，显式启用失败沿原日志生命周期继续保留日志能力。开发重启预检只读取核心 Infra 的实际映射；可选设施的状态由启动入口独立检查并提示，不能因 Trace 缺映射阻断开发服务。中心 Ready 只证明设施及端口就绪，真实采样与授权查询须另验。

`make test-monitor-traces` 只验当次隔离设施，不接管个人服务或覆盖 Hosted。

### 本机开发的 Trace 部署准备

本机准备仅供非生产环境。初建和追加均使用仓外私有目录（目录 0700、文件 0600，非秘密 Tempo 配置 0644），运行时来源和查询目录只含各自三文件。OpenSSL 用本次私有配置串行执行，单条最多 10 秒、整组 60 秒。禁访问网络或 Docker，不写个人根 `.env`、不建 MinIO 账号、不启停服务。生产由部署者供证，禁用开发 CA。

`prepare-development` 显式指定仓外绝对目录（父目录存在、目标不存在）、两个不同回环端口和正式 producer 模块／角色，不从个人配置或实例推断。生成仅覆盖 localhost／127.0.0.1 的 30 天开发材料，含独立 server、source、query CA、中心服务端及各 producer 和 Monitor 独立客户端证书。私钥与签发材料留在私有目录。禁覆盖、轮换或自动续期，失败只删除本次新建目录。

沿用同一渲染器合并 Alloy／Tempo，`deployment.env` 仅列既有 Trace 变量供审阅，不另作应用配置入口。S3 密钥仅在显式启用时由观测环境流程准备。经确认后可按下例准备材料。

```bash
mkdir -p "$HOME/.config/addp/observability"
python3 scripts/infra/generate-trace-config.py prepare-development \
  --directory "$HOME/.config/addp/observability/traces" \
  --otlp-port 14318 --query-port 14320 \
  --producer gateway:ingress --producer system:backend \
  --producer monitor:backend --producer agent:backend --producer copilot:backend
```

示例端口须与 Infra 实际分配及生成端点相符，禁绕过证书或降级 HTTP。经用户确认后保留其他配置，将所需变量合入根 `.env`，禁写 `source`。部署者执行 `bash scripts/infra/up.sh` 更新共享 Alloy，再由用户执行 `./scripts/dev/restart.sh -all`。既有日志接收、Trace 查询和实际采样分别验，渲染不证明送达。启用、重启及读取另行确认，不含 Hosted、容量或定时。

最小确定性门禁沿原 `make test-infra-runtime-log-lifecycle` 自动发现，覆盖命令参数／目录边界、现有材料不覆盖、失败清理、私有 OpenSSL 配置、证书用途／有效期、来源与查询信任隔离、SDK 四字段接线及未修改个人环境；不新增 Make 或 workflow 入口。

**追加来源**　同一生成器的 `prepare-development-producer --directory <原准备根目录> --producer <已确认来源>` 每次仅追加 `manager:backend` 或 `develop:backend` 一项。Develop 用于上报查询执行阶段，读取权限不变。

1. 只读自身准备的 `deployment.env` 和私有签发材料，核七项变量、来源唯一性、中心与来源目录归属、source CA 与中心信任根一致及有效期。目录或声明已存在、材料不可核验即拒绝。
2. 在本次私有目录用原 source CA、显式随机序列号签独立 clientAuth 证书，最长 30 天且不超过 CA 到期。保留 CA 及序列文件、已有证书、端点、渲染结果和策略。
3. 验证成功仅原子更新 `deployment.env` 的 `ADDP_TRACE_DEPLOYMENTS` 一行。失败删除当次来源与临时材料，保留原文件。禁输出私钥或原始 OpenSSL 错误。实际生成、合并与启用分别确认。

`make test-module MODULE=manager GO_ONLY=1` 核 `GET /api/v1/manager/preview` 从 Common Router 经 PreviewResolver 到 System／Meta 共享客户端的请求 Context、真实 HTTP 出站传播、父子 Span 与完成日志关联。Meta 未启用时仅证明 Manager Client Span。未修 `GET /manager/engines` 的 Background Context 断点，未增 Meta 来源、SQL Span 或权限。租户授权、数据预览与 Safari 实操另验。未采到或找不到慢请求记未完成，禁注入延迟、自动重试或提高采样。

## 节点设备容量扩展

`ADDP_NODE_BLOCK_CAPACITY_ENABLED=false` 为默认关闭的部署选项，仅在节点来源启用时校验。选择 true 后由 `scripts/infra/node-metrics.py` 统一准备只读采集及专属 Textfile 目录、启停和清理；不要求用户执行采样脚本或导入 JSON。协议、限额及 VM 边界沿[块设备容量规范](../addp平台运行观测规范.md#磁盘与卷容量)。开关变更由部署者沿标准节点入口应用，不影响其他观测或业务 Ready；不修改根环境文件或自动重启个人来源。

### Gateway 私有指标控制监听

`GATEWAY_METRICS_CONTROL_LISTEN` 为空时关闭；启用时显式设置 IP:端口、`GATEWAY_METRICS_CONTROL_SERVER_NAME` 和仓库外 `GATEWAY_METRICS_CONTROL_TLS_DIR`。目录提供服务器 `server.crt/server.key` 和仅信任 Prometheus 控制面身份的 `client-ca.crt`。本机监听回环地址，访问域名由部署指定并覆盖于服务器 SAN。Kubernetes 使用内部 Service DNS、可达的 Pod 监听及 Secret 投影，并由 NetworkPolicy 限制调用方。可选入口失败独立报告，不影响业务 HTTP；证书轮换沿标准进程重启生效。

Prometheus 使用显式布尔值 `ADDP_METRICS_CONTROL_MTLS_ENABLED=true`，部署目录增加 `control-client.crt/control-client.key`，同时用于 OAuth 和 HTTP SD 的 TLS 客户端认证，不复用来源或中心健康证书。控制面服务端信任根仍为 `control-ca.crt`，两个 `PROMETHEUS_*_URL` 均由部署提供并严格校验服务器名称。具体入口约束和迁移边界见 [Gateway 架构](../../../gateway/docs/gateway架构说明.md#私有指标控制入口)。

CDC 任务风险后台读取经现有 `GATEWAY_URL` 访问 Transfer 的固定机器端点，仅使用 `addp-monitor` 的 Platform Service Token；Gateway 不可用时相应任务风险保持未知，不影响 Monitor Ready 或其他规则评估。开发实际地址沿标准启动脚本，容器部署使用同一 Compose Gateway 地址。
