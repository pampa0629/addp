# ADDP 平台运行监控后续事项

本页维护能力状态、剩余工作和最小证据。正式规则归[平台运行观测规范](../spec/addp平台运行观测规范.md)，分轮过程归[Monitor 历史证据](../spec/testing/evidence/Monitor历史证据.md)，模块职责见[Monitor 架构](../../monitor/docs/Monitor模块架构说明.md)。

## 一、当前实现与剩余工作

| 主题 | 结论与待验 |
|---|---|
| 可选观测 | 日志、指标可独立启停，核心业务就绪与观测失败分离；生产安装、升级、容量和 T5 待验。 |
| 主机与来源 | System 负责主机和授权，Monitor 读取投影。单实例绑定已接通，多实例、原生宿主、宿主差异和批量运维待验。 |
| 主机资源 | 26 项固定指标和按需明细已接通，逐设备容量默认关闭。父 Job 取消、真实来源 T2 前置失败和部分挂载页面缺口见证据。 |
| 服务实例 | 租约、CPU/RSS、趋势和主机导航已接通。Meta/Quality/Transfer Worker 按实例身份读取，真实多 Worker、页面 T3 和 Hosted 待验。 |
| 总览与比较 | 单真实主机 Hosted 和受控多源证据已具备；多真实主机、正式进程身份、1h/24h 长窗和同比未开放。 |
| 告警 | Monitor 维护规则和投递，System 保留诊断。服务组失联、容量告警已有本地/受控证据，真实租约恢复、签名通知和正式页面待 Hosted。 |
| 专业指标 | PostgreSQL、Redis、MinIO 的来源与最小权限已定义，部分 T2/T3/T4 已验。全指标、正式身份页面、长时保留和生产 T5 待验。 |
| HTTP/Trace | 固定短窗口和部分链路已验。正式 Agent/Copilot 页面、Hosted、72h、异步 Python、SQL Span、长期删除待验。 |
| 暂缓 | 健康评分、热度和泄漏诊断先统一口径，再单独立项。 |

## 二、后续开发顺序

1. 补原生宿主、多进程和新引擎主机导航，按精确实例验证。
2. 依据正式运行环境边界接入专业来源、cAdvisor 和容器视图，先固定归属、配额和 OS 支持。
3. 为 Trace 补真实过期删除、合并增长、查询余量、Runner/T4 和未覆盖 Runtime 验收。
4. 生产 T5、SSH、初始化、防火墙、启停和扩容另立权限、计划与审计，不授主机 Shell。

## 三、CDC 任务与运行资源监控

Tenant 只跟踪 Transfer 任务、捕获代次和授权执行，Platform 跟踪 Connect/Debezium/Redpanda 运行段，Infra PostgreSQL 归引擎监控。已有最小证据为：Hosted 任务卡片三阶段积压 0→3→0、PostgreSQL 槽/WAL/延迟与恢复告警、schema 15 七天历史图表、重建/暂停恢复和三类风险告警。共享组件 Linux T2 已验证 WAL、任务故障、mTLS 拒绝和恢复，但长期留存、生产满载、MySQL binlog/GTID、Oracle SCN/保留、共享组件持续告警和 Platform 正式页面仍待验。

## 四、验收状态与证据入口

- 主机、挂载、Safari：[节点与主机资源历史证据](../spec/testing/evidence/Monitor节点与主机资源历史证据.md)
- 实例、Worker、发现失败：[实例与服务发现历史证据](../spec/testing/evidence/Monitor实例与服务发现历史证据.md)
- HTTP、Trace、Owner 读取、留存：[Monitor 历史证据](../spec/testing/evidence/Monitor历史证据.md)
- 引擎来源与权限：[采集来源与引擎指标历史证据](../spec/testing/evidence/Monitor采集来源与引擎指标历史证据.md)
- 告警触发与恢复：[告警与规则历史证据](../spec/testing/evidence/Monitor告警与规则历史证据.md)
- 跨主题结论：[综合验收历史证据](../spec/testing/evidence/Monitor综合验收历史证据.md)

固定版本失败、取消、跳过和未执行保持原记录，不将本地、CI、受控页面或 Hosted 证据互相替代。

## 五、服务承载清单接入边界

清单只绑定已证明的宿主和实例。原生 macOS、Desktop VM、Linux VM 分开声明，容器重建只能替换已授权来源，变更主机或扩大纳管需重新确认。租户关联、用量归属、集群和云服务尚未开放。

## 六、Business 引擎接入设计

主机、Infra、Business 共用 `addp-metrics-sources` 项目，网络、账号、凭据和卷按作用域隔离。旧来源退役须显式应用，日常恢复不能扩大范围。全量启动遇可选观测失败仍启动核心业务并以非零退出；局部启动、Hosted 和显式主机恢复按各自入口判定。

- MinIO：最小 ACL/mTLS，固定指标和合法缺项留空；双源 T2、受控页 T3、Safari 有记录，正式身份全指标和长趋势待验。
- Redis：两域单机 Redis 7，最小 ACL/mTLS 和固定指标；首轮正式身份采样超时及业务清理失败已保留，本地回归通过，页面和停采恢复待验。
- PostgreSQL：独立最小账号、固定汇总和配对来源；只恢复安装证明匹配的原容器，账号、证书、权限或容器漂移须重新应用。来源 T2 和正式身份 T4 的范围分别取证。
- 服务组失联：首期覆盖 Meta/Transfer/Quality Worker，Security 待接；未知、首次运行、计划停用和恢复沿正式告警规则，真实租约和签名通知待 Hosted。

## TCP 当前连接数

即时和趋势已接入，缺宿主 `netstat` 时留空。正式身份和来源 T4 仍待验，专项只读当次节点和标量。

## 服务实例配额与容器利用率（部署侧证明方式已确认）

CPU/RSS、容器用量和硬上界分开展示。原生开发没有容器配额分母，Go 并行度或软限制不能替代硬上界。共享组 T2 和受控页 T3 已验，独立 Linux 容器完整限制层级、正式身份页面和 Hosted 待验。

## 文件系统容量告警首期

行内读取受当前权限，创建要求有效挂载且默认关闭。受控源和真实 Prometheus/SQL/签名 HTTP 已核触发、缺样保留和恢复，真实 Collector、原生压力、正式身份和 Safari 挂载交互待验。

## 磁盘与卷容量首期

默认关闭，只展示逐设备 IEC 容量，映射卷与底层盘分开。Desktop VM T2 和 Console T3 已验，原生 Linux、Safari、正式 Hosted、长回归和旧端口清理缺口待验。

## 兼容旧链接

<a id="一当前实现与剩余工作"></a><a id="二后续开发顺序"></a><a id="三验收状态与剩余缺口"></a><a id="四验证与维护"></a><a id="五服务承载清单接入边界"></a><a id="六business-引擎接入设计"></a><a id="服务组失联的真实租约验收范围2026-10-26已确认"></a><a id="文件系统容量告警首期"></a><a id="磁盘与卷容量首期"></a>
