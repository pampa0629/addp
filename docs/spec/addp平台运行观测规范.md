# ADDP 平台运行观测规范

[返回 Monitor 与运行观测配置](configuration/Monitor与运行观测.md) · [返回主机与采集发现](observability/主机与采集发现.md) · [返回运行指标查询](运行指标与资源查询.md)

本文规定平台指标、日志、Trace、主机来源、权限、告警、展示和验收边界。来源、部署恢复和专业数据库采集沿对应专题，不在本页重复。

## 1. 事实与职责

Prometheus 负责 pull 时序，Loki 负责受控日志正文，Tempo/Alloy 负责 Trace。Monitor 负责规则、事件、查询预算、授权投影和通知，Owner 负责本模块配置、事件和审计，Infra 负责来源、凭据、证书、卷和清理。观测故障不改变业务 Ready、租约、路由或执行事实。

指标、日志、Trace、告警、通知和审计是不同事实。未采样、缺样、stale、unsupported、采集失败和真实零分别表达，不能用页面空值或旧样本补零。

## 2. 部署与配置

`ADDP_OBSERVABILITY_METRICS_ENABLED`、`...LOGS_ENABLED`、`...TRACES_ENABLED`、`ADDP_NODE_METRICS_ENABLED` 和 `ADDP_PROCESS_METRICS_DEPLOYMENTS` 由部署者显式选择。主机、Infra、Business 来源共用 `addp-metrics-sources` 项目但网络、凭据、服务名、bucket/prefix、卷和 Owner 独立。Node exporter、PostgreSQL exporter、Prometheus、Alloy/Loki/Tempo 和日志接收器必须核实际地址、证书和权限。

开发原生进程、产品容器和 Docker Desktop VM 分开取证。容器状态、回环 HTTP、公开 HTTPS、业务就绪和观测就绪分层。禁止 Docker Socket、宿主特权、默认生产监听、自动端口避让和把 VM 指标冒充宿主机指标。

## 3. 数据路径与查询

指标只走 pull，原始时序留 Prometheus；日志走受控目录→Alloy→Loki→System 授权；Trace 走 Common SDK→Alloy→Tempo。Monitor 不直接读宿主文件、不代理私有 Owner 日志、不公开 Loki tenant header 作为用户授权。

查询必须绑定当前 User/Tenant/Permission、来源、窗口、预算和稳定 cursor。分页、刷新、筛选、窗口比较和空/失败状态不能覆盖新上下文。趋势和总览不证明完整历史或业务成功。

## 4. 告警与通知

规则按部署预期、首次运行确认、稳定指标、窗口、新鲜度、服务组、实例和恢复样本评估。失联、CPU/RSS、磁盘容量、采集失败和 CDC 风险使用不同稳定码。恢复必须由新样本确认，不能靠页面刷新或旧成功清除。

通知使用事务 outbox、幂等键、有界退避和脱敏内容。Webhook/邮件/企业微信、确认/抑制、人工重投和删除审计独立验收。Token、URL、SQL、原始 payload、私有路径和未经确认根因不得进入通知。

## 5. 留存与故障

30 天事件清理、180 天概览保留、只读评估和物理删除分别取证。日志/Trace 发送失败、Prometheus 故障、单来源故障和 Monitor 依赖故障只影响对应观测，不伪造历史回填。可选观测启动失败允许业务继续，但必须有非零结果、首因和恢复入口。

## 6. 分层验收

T0/T1 证明配置、权限、预算、未知/恢复和结构；T2 证明真实来源、mTLS、Prometheus/Redis/MinIO/PG 采样、清理；T3 证明页面、URL、刷新、迟到响应和脱敏；T4 证明正式身份与真实 SDK/exporter/页面；T5 证明生产安装、OS 权限、容量和升级。一个层级不能补推另一个层级。

最低证据包括固定源码/镜像、实际来源/Job、权限、证书、首败、清理和未覆盖项。Hosted、Safari、生产 HA、公开证书链、跨节点恢复和审计接通未执行时保持未覆盖。


## 兼容旧链接

以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。

<a id="31-身份与事实来源"></a>
<a id="32-模块职责"></a>
<a id="33-平台与租户权限"></a>
<a id="41-主机与服务绑定"></a>
<a id="42-管理员确认的部署清单接入"></a>
<a id="43-采集目标与认证发现"></a>
<a id="44-平台引擎部署登记"></a>
<a id="45-部署侧自动发现来源"></a>
<a id="46-postgresql-数据库侧汇总读取边界"></a>
<a id="47-postgresql-受保护的固定指标来源"></a>
<a id="48-服务部署预期与分组租约观测"></a>
<a id="51-唯一数据路径"></a>
<a id="52-部署与运行环境"></a>
<a id="53-故障与状态"></a>
<a id="61-固定指标目录"></a>
<a id="62-资源查询与预算"></a>
<a id="63-趋势时段比较与总览"></a>
<a id="64-http-接口质量分阶段接入"></a>
<a id="65-分布式追踪与日志关联"></a>
<a id="65-分布式追踪与日志关联二期第一批"></a>
<a id="71-领域入口与权限"></a>
<a id="711-服务组失联规则"></a>
<a id="72-主机-cpu-与内存规则"></a>
<a id="73-历史订阅与通知"></a>
<a id="91-标准门禁"></a>
<a id="92-hosted-身份与操作范围"></a>
<a id="asgi-计量来源与权限"></a>
<a id="cdc-基础设施组件的自动发现"></a>
<a id="go-进程组与稳定读取"></a>
<a id="http-5xx-样本联动"></a>
<a id="http-compile-checkpoints-local"></a>
<a id="httptrace-共用资源与构建守卫"></a>
<a id="linux-功能实链与请求预算"></a>
<a id="manager-本机接入与证据"></a>
<a id="minio-专业观测首期边界2026-11-02-已确认"></a>
<a id="monitor-backend-多副本"></a>
<a id="postgresql-source-pair-discovery"></a>
<a id="python-全量-http-质量已确认接入边界"></a>
<a id="python-同步-http-追踪接入第二批"></a>
<a id="python-来源准备与清理交接"></a>
<a id="redis-专业观测首期边界2026-11-01-确认分阶段实施"></a>
<a id="trace-交互验证与证据"></a>
<a id="trace-查询与页面交互"></a>
<a id="trace-筛选与时间窗口"></a>
<a id="trace-详情摘要与时间线"></a>
<a id="volume-checkpoint-follow-acceptance"></a>
<a id="一适用范围"></a>
<a id="七平台告警与通知"></a>
<a id="三对象与模块边界"></a>
<a id="业务页面与注销断言"></a>
<a id="主机列表行内明细与即时展示"></a>
<a id="主机采集来源的显式安全恢复"></a>
<a id="九验证与交付"></a>
<a id="二交付边界"></a>
<a id="五技术路线与故障隔离"></a>
<a id="产品构建分类与增量观测"></a>
<a id="停源实例的-http-历史趋势"></a>
<a id="入口四身份与执行链"></a>
<a id="入口身份与部署范围"></a>
<a id="公共-mtls-前置复验已确认收窄边界"></a>
<a id="六指标查询与展示口径"></a>
<a id="共同预算与-http-保留口径"></a>
<a id="凭据与产品准备"></a>
<a id="十相关文档"></a>
<a id="卷检查点与清理后取证"></a>
<a id="启动交接与失败取证"></a>
<a id="四主机接入与采集发现"></a>
<a id="已安装引擎采集来源的统一恢复"></a>
<a id="平台事件列表"></a>
<a id="平台规则与事件的共同约束"></a>
<a id="开发-backend-启动失败"></a>
<a id="当前页调用链样本检查"></a>
<a id="执行短阶段与-trace-link第三批"></a>
<a id="文件系统容量规则"></a>
<a id="旧来源退役边界"></a>
<a id="服务列表与主机关联"></a>
<a id="服务实例-cpu-与-rss-超限规则"></a>
<a id="正式-python-后端与接口质量页面的本机隔离验收"></a>
<a id="正式身份的本机隔离闭环"></a>
<a id="瀚高口令到期预警"></a>
<a id="目录失败的安全取证"></a>
<a id="相邻时段比较"></a>
<a id="磁盘与卷容量"></a>
<a id="私有证书与离线验证"></a>
<a id="租户阶段与浏览器首败"></a>
<a id="精确-trace-定位与日志入口"></a>
<a id="编译检查点与随行采集"></a>
<a id="编译阶段回执与调用归属"></a>
<a id="资源总览与验收入口"></a>
<a id="趋势组合视口与历史范围"></a>
<a id="跨层归属与独立诊断预算"></a>
<a id="采样命令时序与清单读取"></a>
<a id="采样定义与-trace-读取授权"></a>
<a id="采集来源统一部署分组2026-11-04"></a>
<a id="采集项目与来源隔离"></a>
<a id="隔离容量基线"></a>
<a id="页面导航筛选与刷新"></a>
<a id="页面路由与门禁归属"></a>
<a id="验证范围与证据"></a>
