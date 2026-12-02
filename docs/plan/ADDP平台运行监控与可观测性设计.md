# ADDP 平台运行监控后续事项

本页集中维护能力状态与待办。正式契约归[平台运行观测规范](../spec/addp平台运行观测规范.md)，分轮结果归[历史证据](#三验收状态与剩余缺口)。[模块契约](../../monitor/CLAUDE.md) · [模块架构](../../monitor/docs/Monitor模块架构说明.md) · [开发顺序](#二后续开发顺序)

## 一、当前实现与剩余工作

| 能力 | 当前范围与待验项 |
| --- | --- |
| 可选观测基础设施 | 日志、指标独立启停，故障与业务就绪分开。生产安装、升级和容量 T5 待验。[综合证据][monitor-summary] |
| 主机与来源 | System 核宿主与授权，Monitor 读采集结果。单实例绑定、宿主差异及多实例待验见[服务承载清单](#五服务承载清单接入边界)。批量运维未开放。 |
| 主机资源与趋势 | 26 项固定指标及按需明细已接通。设备展开的父 Job 取消、实源 T2 前置失败及挂载页面缺口以证据为准。[目录][monitor-catalog] · [展示][monitor-presentation] · [节点证据][monitor-host] |
| 磁盘与卷容量 | 即时逐设备容量已接入，默认关闭。[可见范围与待验环境](#磁盘与卷容量首期) |
| 服务状态与资源 | 租约、CPU／RSS、趋势与主机导航已接入。Meta／Quality／Transfer Worker 各用实例身份，Transfer continuous 与 bounded 分开。真实多 Worker 本机、页面 T3 与待验 Hosted 分列。[实例证据][monitor-instance] |
| 总览与时段比较 | TOP5／覆盖率有单真实主机 Hosted 和受控多源证据。多真实主机、进程正式身份、1 小时／24 小时真实长窗待验，同比未开放。[综合证据][monitor-summary] · [进程比较](../spec/testing/evidence/Monitor实例与服务发现历史证据.md#服务进程-cpurss-相邻时段比较本地) |
| 平台告警 | Monitor 管规则与投递，System 保留日志诊断。主机实压限单台 VM 和测试阈值。[服务组失联](#服务组失联的真实租约验收范围2026-10-26已确认) · [容量告警](#文件系统容量告警首期) · [正式规则](../spec/addp平台运行观测规范.md#七平台告警与通知) |
| 专业指标与配额 | 按[引擎来源和验收范围](#六business-引擎接入设计)查 PostgreSQL、Redis、MinIO；实例硬配额另查[部署侧证明](#已确定部署侧提供容器关联与完整限制层级)。 |
| HTTP 接口质量 | 固定窗口、慢接口和告警已接入，正式 Agent／Copilot 页面、Hosted、容量和长时保留待验。Tenant 数据服务质量归 Service。[HTTP 证据][monitor-http] |
| Trace 与日志 | Go／Agent／Copilot 同步 HTTP 与指定短阶段已接入，第十本机窗口通过，未保留 Link 目标仍为 404。正式 Runner／Hosted、真实 72 小时、其他 Runtime、continuous、Python 异步及 SQL Span 待验。[Trace 证据][monitor-trace] |
| 暂缓 | 健康评分、热度和泄漏诊断先定口径；受控运维须另验授权与审计。 |

[告警入口与筛选](../spec/addp平台运行观测规范.md#71-领域入口与权限)及[平台展示规范][monitor-presentation]统一维护操作。个人页面及受控请求状态分别认定。

## 二、后续开发顺序

1. **主机与实例。** 补原生宿主、多进程及新引擎主机导航，按真实宿主与精确实例验证。
2. **专业观测。** 按[运行环境边界](../spec/addp平台运行观测规范.md#52-部署与运行环境)补引擎、cAdvisor 与容器视图，先定归属、配额及 OS 支持。[引擎证据][monitor-engine]
3. **Trace。** 原三 Go HTTP 链短测只支持 20 GiB／72 小时外推。真实过期删除、合并增长及查询余量另定窗口，同步补正式 Runner T4 和未覆盖 Runtime。短阶段的持久关联和慢请求采样按正式契约验。[Trace 证据][monitor-trace]
4. **发布与运维。** 生产 T5 另验。SSH、初始化、防火墙、启停和扩容另定权限、计划与审计；ADDP 持目标和授权，由既有执行设施实施。主机登记和租户任务均不授 Shell 能力。

### CDC 任务与运行资源监控

Tenant 跟踪 Transfer 任务、捕获代次及授权执行，Platform 跟踪 Connect／Debezium、Redpanda 当前运行段。Infra PostgreSQL 通用资源归引擎监控。[组件发现](../spec/observability/主机与采集发现.md#cdc-基础设施组件的自动发现) · [Transfer CDC 契约](../spec/tasks/Transfer数据库CDC.md)

| 已验与待验 | 最小证据 |
| --- | --- |
| 任务页面 | `88416bf8a` [Hosted 43357940010](https://github.com/pampa0629/addp/actions/runs/43357940010) 三阶段真实页面，积压 0→3→0。[原链路](../spec/testing/evidence/Monitor执行监控与留存历史证据.md#2026-11-13-basic-与-deep-串接及-cdc-hosted-闭环) · [页面与清理](../spec/testing/evidence/Monitor执行监控与留存历史证据.md#2026-11-13-cdc-任务卡片的-hosted-三阶段断言) |
| PostgreSQL 告警 | `668187692` [Hosted 43610830710](https://github.com/pampa0629/addp/actions/runs/43610830710) 验源槽／缓冲范围、捕获失败、消费停滞、活动延迟和可选积压。[分项证据](../spec/testing/evidence/Monitor告警与规则历史证据.md#可选积压告警与后继-cdc-完整-hosted-通过2026-11-15) |
| 七天历史 | schema 15 已启用，本机 task61 核六个分钟点。`c63888fba` [Hosted 43668756347](../spec/testing/evidence/Monitor执行监控与留存历史证据.md#七天-cdc-任务历史的真实-hosted-断言通过2026-11-15)验分钟记录，`419548d39` [Hosted 43675672486](../spec/testing/evidence/Monitor执行监控与留存历史证据.md#cdc-历史图表同轮实故障-hosted-通过2026-11-15)验图表、缺样与 API 一致。个人 Chrome、自然留存及容量待验。[历史契约](../spec/tasks/Transfer数据库CDC.md#cdc-任务指标历史2026-11-15-已确认) |
| 重建与页面告警 | `7e583307e` [Hosted 43895444567](../spec/testing/evidence/Monitor告警与规则历史证据.md#cdc-evaluator-rebuild-hosted-20261117) 核重建／暂停及恢复新窗口；`b8593c1e7` [Hosted 44007380675](../spec/testing/evidence/Monitor告警与规则历史证据.md#cdc-tenant-alert-ui-hosted-20261117) 核三条性能规则；`755d24f32` [Hosted 44033277901](../spec/testing/evidence/Monitor告警与规则历史证据.md#cdc-risk-alert-ui-hosted-20261117) 核三类风险。失败、通知和清理各循原记录。 |
| 专业覆盖缺口 | MySQL binlog／GTID、Oracle SCN／保留、共享组件持续告警、长期容量和 T5 另验。 |

**共享组件。** `bbf3e453c` 的 Linux T2 验证 WAL 与 Task 故障、mTLS 拒绝、503 恢复及来源增减。临时目录权限修复后 126 个场景通过。36 个目标可采，第 37 个被拒。每档约 80 秒，长期留存、生产满载和正式 Platform 页面待验。[隔离验证](../../scripts/infra/docs/指标中心与来源.md#cdc-隔离验证)

**个人环境与 CI。** 2026-11-11 两次读取到 36 个新鲜目标，即时和趋势返回 200。当次 Connector、Task 和消费组分区均为零，积压与延迟留空。页面连接超时，视觉未验。`5660f9df2` 前端和 `2e1d54946` System 的 unavailable 投影分别通过；早期 Console、Infra、System 断言失败及 Platform／配置 ps 超时保留。[采样数值与原始回执](https://github.com/pampa0629/addp/blob/a552b2136ddd0781f113e6d4126770b717327d7c/docs/next/ADDP%E5%B9%B3%E5%8F%B0%E8%BF%90%E8%A1%8C%E7%9B%91%E6%8E%A7%E4%B8%8E%E5%8F%AF%E8%A7%82%E6%B5%8B%E6%80%A7%E8%AE%BE%E8%AE%A1.md#cdc-任务与运行资源监控)

字段参考 [Redpanda 指标](https://docs.redpanda.com/streaming/24.3/reference/public-metrics-reference/) · [Kafka Connect](https://kafka.apache.org/38/operations/monitoring/#connect_monitoring) · [Debezium PostgreSQL](https://debezium.io/documentation/reference/connectors/postgresql.html#postgresql-monitoring) · [Redpanda 积压](https://docs.redpanda.com/streaming/24.3/manage/monitoring/#consumer-group-lag)。

## 三、验收状态与剩余缺口

按实际运行的版本和层级查阅证据。缺口见[当前能力表](#一当前实现与剩余工作)。

- 主机与服务：[节点、挂载与 Safari][monitor-host] · [实例绑定、Worker 与发现失败][monitor-instance] · [告警触发与恢复][monitor-alert]
- 请求与任务：[HTTP 来源与清理][monitor-http] · [Trace、Link 与第十本机窗口][monitor-trace] · [Owner 读取、分页与留存][monitor-execution]
- 部署与来源：[引擎接入与来源权限][monitor-engine] · [Docker／Compose 前置失败][monitor-diagnostics] · [跨主题验收][monitor-summary] · [原记录入口](../spec/testing/evidence/Monitor历史证据.md#原记录入口)

## 四、验证与维护

按[正式门禁与 Hosted 边界](../spec/addp平台运行观测规范.md#九验证与交付)核实际覆盖。新增运行另行确认，文档更新仅做静态核对。

## 五、服务承载清单接入边界

清单只绑定实际宿主的新进程，原生 macOS 与 Desktop VM 分别声明，旧实例绑定保持。Linux VM 单个新 Monitor 已验；原生宿主与多进程仍待验。[正式规范][monitor-admission] · [首败与实测](../spec/testing/evidence/Monitor实例与服务发现历史证据.md#清单接入与实例绑定)

## 六、Business 引擎接入设计

主机、Infra、Business 共用 `addp-metrics-sources`，账号、网络和卷分域隔离。旧来源退役须显式应用；日常恢复沿现有安装。全量开发启动遇观测失败仍启动业务并以非零退出，局部启动与 Hosted 按各自范围。Linux T2、个人 Desktop 四来源／Safari 和启动集成各有证据，个人全量启动仍待部署者应用。[分组契约](../spec/observability/主机与采集发现.md#采集来源统一部署分组2026-11-04) · [分组与启动证据](../spec/testing/evidence/Monitor采集来源与引擎指标历史证据.md#统一采集主机恢复与部署分组)

| 来源与操作 | 已确认的边界、证据与待办 |
| --- | --- |
| <a id="已确认的自带部署自动接入方向"></a>自带部署登记 | Platform 登记实际部署，System 裁决主机及有效时间，Monitor 消费授权投影。当前显式绑定一台纳管主机。容器重建只换来源，变更主机或扩大纳管须确认。一个部署可能承载多个租户 Engine，租户关联、用量归属、集群和云服务仍待开放。已登记的引擎种类见下列契约。`b3dcae5a3` T4 限单容器 PostgreSQL。[登记与发现](../spec/observability/主机与采集发现.md#44-平台引擎部署登记) · [自动接入 T4](../spec/testing/evidence/Monitor采集来源与引擎指标历史证据.md#infra与business-postgresql-自动接入) · [正式场景](../spec/testing/scenarios/平台观测与语义生命周期.md#自管引擎部署的自动接入) |
| <a id="minio-专业监控首期2026-11-02-已确认分阶段实施"></a>MinIO | Infra、Business 各用 `admin:Prometheus`，17 项固定查询只展示有效样本。双源 T2、关联 PG、受控确认页 T3 和个人 Safari 有记录；全指标、正式身份页面及七天趋势待验。[权限与指标](../spec/observability/主机与采集发现.md#minio-专业观测首期边界2026-11-02-已确认) · [历史证据](../spec/testing/evidence/Monitor采集来源与引擎指标历史证据.md#minio-source-history) |
| <a id="redis-专业指标实施状态"></a>Redis 来源 | 两域单机 Redis 7 沿最小 ACL、mTLS 读取 22 项固定指标。合法缺项留空，当前样本与历史趋势各自取证。[契约](../spec/observability/主机与采集发现.md#redis-专业观测首期边界2026-11-01-确认分阶段实施) · [实源与页面](../spec/testing/evidence/Monitor采集来源与引擎指标历史证据.md#redis-source-history) |
| <a id="redis-正式全链路验收2026-11-01-已确认本地验证"></a>Redis 正式身份 | `redis-engine-admission` 首轮采样超时，业务清理失败，外层零残留。修复后本地回归通过，正式页面、Business 停采恢复与 Infra 持续采集仍待复验。[场景](../spec/testing/scenarios/平台观测与语义生命周期.md#redis-自管接入专业观测与页面) · [首败与修复](../spec/testing/evidence/Monitor采集来源与引擎指标历史证据.md#redis-hosted-首轮失败与验收脚本修复2026-11-07) |
| <a id="postgresql-专业指标实施状态"></a>PostgreSQL 来源 | 两域使用独立最小账号、数据库侧固定汇总及配对来源；部署者应用后核实际采样。[数据库侧授权](../spec/observability/主机与采集发现.md#46-postgresql-数据库侧汇总读取边界) · [配对来源](../spec/observability/主机与采集发现.md#47-postgresql-受保护的固定指标来源) |
| <a id="后续自动接入的最小身份投影已确认"></a>身份与查询 | 分别核后台身份、管理写权限与当前 User 查询权限，普通 DTO 隐去私有端点。[身份与权限](../spec/addp平台运行观测规范.md#三对象与模块边界) · [部署侧发现](../spec/observability/主机与采集发现.md#45-部署侧自动发现来源) |
| <a id="postgresql-专业发现查询与展示方案"></a>PostgreSQL 查询 | `b08f2331d` 正式 T4 与 `5d91fa31c` Linux 来源 T2 各限当轮。趋势限当前容器运行段；跨段保留与拼接待定，后加主机导航、自然七天留存与生产 T5 待验。[正式场景](../spec/testing/scenarios/平台观测与语义生命周期.md#postgresql-专业观测与页面) · [专业 T4](../spec/testing/evidence/Monitor采集来源与引擎指标历史证据.md#postgresql-专业观测正式-hosted-验收) · [来源 T2](../spec/testing/evidence/Monitor采集来源与引擎指标历史证据.md#postgresql-专业来源固定版本-linux-t2-复核2026-10-24) |
| <a id="postgresql-来源恢复首期范围已确认"></a>PostgreSQL 恢复 | 只恢复安装证明匹配的原容器。账号、权限、证书或容器漂移须显式重新应用。独占双域已验；Desktop 曾挂载失败，Lima／本机复验未确认共享目录根因或无人值守恢复。[恢复契约](../spec/observability/主机与采集发现.md#47-postgresql-受保护的固定指标来源) · [恢复证据](../spec/testing/evidence/Monitor采集来源与引擎指标历史证据.md#完整开发启动的-postgresql-来源恢复2026-11-01) · [目录取证](../spec/testing/evidence/Monitor采集来源与引擎指标历史证据.md#pg-directory-history) |

## TCP 当前连接数

即时与趋势已接入，受限 Desktop 缺宿主 netstat 时留空。已验本地 T2 和受控页面；正式身份与来源 T4 仍待验，专项限当次节点只读和十项标量。[固定目录][monitor-catalog] · [本地证据](../spec/testing/evidence/Monitor节点与主机资源历史证据.md#主机-tcp-当前连接数本地) · [节点身份例外](../spec/testing/scenarios/平台观测与语义生命周期.md#节点控制面的隔离身份例外)

## 服务实例配额与容器利用率（部署侧证明方式已确认）

首期限一实例一独立 Linux 容器，进程 CPU／RSS、容器用量与硬上界分别展示。开发使用原生进程，macOS 缺容器配额分母。Go 并行度和软内存限制也不能充当容器硬上界。[指标目录][monitor-catalog] · [读取与预算](../spec/addp平台运行观测规范.md#62-资源查询与预算)

### 已确定：部署侧提供容器关联与完整限制层级

部署侧有期限的只读证明须覆盖完整祖先限制；共享容器、父级不可见或权限不足时无法确认硬上界。System 绑定精确当前实例，Monitor 按当前 User 读取并复核，私有证明仅在服务侧流转。共享组 T2 和受控页面 T3 已验；独立 Linux 容器完整限制层级、正式身份查询和页面、Hosted 待验。[实例证据][monitor-instance]

## 服务同用途副本失联告警：已确认目标与部署事实来源

首期覆盖 Meta／Transfer／Quality 正式 Worker，Security Worker 待接。首次运行确认、未知状态、计划停用及恢复沿 [7.1.1](../spec/addp平台运行观测规范.md#711-服务组失联规则)；停止前发布失败阻止停止，启动声明失败按可选观测隔离。[部署预期](../spec/observability/主机与采集发现.md#48-服务部署预期与分组租约观测) · [启停屏障证据](../spec/testing/evidence/Monitor实例与服务发现历史证据.md#2026-10-25-标准启停接通服务组预期与停止前发布屏障)

个人 Safari 只验保存、持久重读及在线评估；当次临时规则仍启用，早期显示差异根因未定。[告警证据](../spec/testing/evidence/Monitor告警与规则历史证据.md#服务组失联)

### 服务组失联的真实租约验收范围（2026-10-26已确认）

`platform-node-metrics / service-availability` 仅隔离 Meta 同类双 Worker，保留 1800 秒场景／60 分钟 Job 预算。本地 runner 已验。真实租约失联和恢复、正式页面、签名通知与退出零残留仍待 Hosted。[场景](../spec/testing/scenarios/平台观测与语义生命周期.md#服务组失联恢复与通知) · [准备证据](../spec/testing/evidence/Monitor告警与规则历史证据.md#服务失联hosted专项准备与本地runner验证2026-10-26)

### 首次启动失败可见（首期范围已确认）

标准开发启动的 Go Backend 构建失败、退出及就绪超时可按本次尝试展示，即使没有运行实例。启动失败阻断后续 Runtime、Gateway 与前端；未执行、中断和生产 Compose 各按[启动失败契约](../spec/observability/主机与采集发现.md#开发-backend-启动失败)认定。已有 PG T2、受控拒权、隔离 Standard 构建失败与 Catalog 退出／超时证据；新版 `standard-startup` 的真实 Hosted 未执行。[分层证据](../spec/testing/evidence/Monitor实例与服务发现历史证据.md#backend-启动失败与就绪屏障) · [正式场景](../spec/testing/scenarios/平台观测与语义生命周期.md#standard-开发-backend-启动失败与重试恢复)

## 文件系统容量告警首期

行内查看沿当前读取权限，创建须有效挂载且默认停用，取消、明确拒绝或换身份清除草稿。[正式规则](../spec/addp平台运行观测规范.md#文件系统容量规则)

固定 `7ebf98370` 复验受控前端缺样断言，原失败保留。实链 T2 用受控源及真实 Prometheus／SQL／签名 HTTP 核触发、缺样保留和同事件恢复；真实 Collector、原生压力、正式身份及 Safari 真实挂载交互待验。[告警证据](../spec/testing/evidence/Monitor告警与规则历史证据.md#文件系统容量)

## 磁盘与卷容量首期

默认关闭，仅展示即时逐设备 IEC 容量；映射卷与底层盘分别展示，整机／集群总量、使用率、趋势和告警未纳入。原生 Linux 取受控宿主，Desktop 限归属已证的 VM；只读来源、原子帧与超限拒绝沿[正式规则](../spec/addp平台运行观测规范.md#磁盘与卷容量)。

Desktop VM 来源 T2 和 Console 受控 T3 已验，专项 25 场景及独立构建通过。旧 Console 完整门禁的端口清理失败仍未关闭。原生 Linux、Safari、正式身份 Hosted 与 Monitor 长回归待验；正式窗口只读当次节点及同一 Console 页，须独立 Prometheus 与零残留，不造盘、挂卸载或加压。[容量证据](../spec/testing/evidence/Monitor节点与主机资源历史证据.md#容量状态)

[monitor-admission]: ../spec/observability/主机与采集发现.md#42-管理员确认的部署清单接入
[monitor-catalog]: ../spec/addp平台运行观测规范.md#61-固定指标目录
[monitor-presentation]: ../spec/addp平台运行观测规范.md#63-趋势时段比较与总览

[monitor-summary]: ../spec/testing/evidence/Monitor综合验收历史证据.md
[monitor-host]: ../spec/testing/evidence/Monitor节点与主机资源历史证据.md
[monitor-instance]: ../spec/testing/evidence/Monitor实例与服务发现历史证据.md
[monitor-alert]: ../spec/testing/evidence/Monitor告警与规则历史证据.md
[monitor-trace]: ../spec/testing/evidence/MonitorTrace与日志历史证据.md
[monitor-http]: ../spec/testing/evidence/MonitorHTTP质量与采样历史证据.md
[monitor-engine]: ../spec/testing/evidence/Monitor采集来源与引擎指标历史证据.md
[monitor-execution]: ../spec/testing/evidence/Monitor执行监控与留存历史证据.md
[monitor-diagnostics]: ../spec/testing/evidence/Monitor部署与前置诊断历史证据.md
