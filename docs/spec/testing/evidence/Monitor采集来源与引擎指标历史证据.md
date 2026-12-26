# Monitor 采集来源与引擎指标历史证据

[返回 Monitor 历史证据](Monitor历史证据.md) · [返回验收证据索引](../验收证据索引.md)

本页只保留来源采集、身份、代表性证据和未完成范围。现行规则见[运行观测规范](../../addp平台运行观测规范.md)，部署命令见[指标中心与来源](../../../../scripts/infra/docs/指标中心与来源.md)。T1、真实实源 T2、受控页面 T3、Safari 和 Hosted 必须分开认定。

## 结论总览

- PostgreSQL、Redis、MinIO 的固定身份、权限隔离、来源发现和本机／T2 采样已有代表性证据。来源只读固定指标，不读取业务表、对象内容、SQL、凭据或任意 Redis key。
- 受控页面和个人 Safari 已覆盖部分导航、刷新、趋势和来源恢复。截图、页面可达或单次样本不代表完整交互、长期稳定性、原生宿主恢复或 Hosted 产品验收。
- Redis 正式 Hosted 页面、MinIO 正式 Hosted 通过、Business 停采恢复、Trace 隔离新 SHA、Linux 原生宿主恢复、长期留存和 T5 仍未完成。

<a id="pg-source-history"></a>
## PostgreSQL：身份、来源与共享目录

固定来源契约要求独立采集身份只读实例汇总及当前数据库容器段趋势，不读取业务表或 SQL，业务消耗不归算租户。代表性 Hosted 证据 `b08f2331dc6c76b520b958dc5a3d79c054f80900`（Job119512936927）覆盖密码/MFA、双域接入、查询趋势、停源恢复、清理和 Infra 零残留；同源码 T2 冷准备失败不能被 Hosted 结果改判。第二次同输入 Job120741235374 通过双域认证、失效清空、目录原子更新和退出清理，只计 Linux T2。

共享目录曾出现 Docker Desktop/VirtioFS 原子替换后容器可 stat 但读不到新内容的问题，根因与 TTL 尚未确定。现行策略保留 inode、原子替换，读不到即拒绝，不以重试或放宽认证绕过。最小复证是 `4d8a8cc2e3b391cdfe2cdc46707d131397b25dac` 的 Lima Linux ARM64 一次性验证，目录认证和清理通过，但不是修复提交身份，也不证明上游缺陷已根除。

<a id="redis-source-history"></a>
## Redis：最小 ACL、缺样与 Hosted 缺口

采集身份仅允许 HELLO/PING/固定 INFO，禁止业务键、脚本和管理命令。双 Redis 7.2.13 已有账号隔离、持久化、停用拒绝、mTLS、发现恢复和清理的本地/T2 证据。AOF 关闭时合法字段可留空，缺样不补零，比例不裁剪，缺项不推断历史失败。个人 Safari 已覆盖部分纳管、真实采样、值和五分钟趋势，未覆盖完整指标、缩放、故障注入和长期稳定性。

Redis Hosted 首轮固定 `42c06354af54aabaca893426c1ed1a9fe1794a44` 采样超时，缺逐指标响应和页面，业务清理失败；后继 `1e4c44d2e` 因隔离 Business Redis 启动退出，未进入登记、指标和浏览器，清理通过。两次均不能计正式 Hosted 通过。

<a id="minio-source-history"></a>
## MinIO：权限、缺项与页面范围

双域独立 `admin:Prometheus`、固定 v3/mTLS、S3/对象/管理访问拒绝、停用失效、保卷重建和清理已有 T2 证据。代表性固定源码 `dff267ed00aef78f009dcc54ac33fe62305c7aa0`（Job125206871137）覆盖 Linux 来源和退出清理，不含 Safari/Hosted；`2cd45ec2af6de07feed8e61d2df1d01962d8c0eb` 的受控前端步骤因期限取消，不能算整门禁。

本机修证后双域实源值和趋势通过，但原生缺项仍按上游保留，不能切换 S3/v2 枚举补数。滚动、DOM 身份、逐帧无闪、全指标、七天和跨 Docker 停机恢复未证明。本页没有 MinIO 正式 Hosted 通过证据。

<a id="engine-ui-history"></a>
## 引擎页面与恢复

受控页面基线 `1e59fda800edf9ff1e8d33ddccb891d123b765f6` 覆盖主机导航、刷新、对象变化和迟到/撤权隔离的部分回归。真实 Safari 已验证 Business PostgreSQL 的同 UUID 导航、实际值、拖动、刷新和指标切换，以及 MinIO 的部分自动筛选和返回保留。错误标签页刷新、未完成请求、缓存差异、全部指标、完整时段和长期稳定性未覆盖。

统一采集分组、主机恢复、严格证书预检和个人恢复按现行运行观测规范执行。证书预检通过只表示材料和负例正确，不证明实际来源载入证书或已经有采样。主机 bridge 夹具不等于真实宿主 `/proc`、`/sys` 或原生挂载。Redis/MinIO 用户重新应用后才取得实际握手与页面证据，不能把工具镜像修复或一次 recover 等同业务重启恢复。

<a id="seven-sources-live-conclusions"></a>
## 七来源 Safari 联合核验

2026-11-08 个人环境主机加双域六引擎共七来源通过严格 mTLS、Prometheus 唯一目标 UP、来源身份和页面主体匹配。Safari 实际值、主机关联和选中曲线通过，收据为 `/tmp/addp-seven-sources-live-20261108.json`、`/tmp/addp-seven-sources-safari-20261108.json` 和 `/tmp/addp-seven-sources-crosscheck-20261108.json`。该次未列固定 SHA，不补成 Hosted 或产品验收。未覆盖原生全宿主、完整受控交互、全部指标、七天、缩放、故障恢复和长期稳定性。

<a id="minio-helper-label-conclusions"></a>
## MinIO 辅助容器标签故障

正式 `addp-minio` 健康，但 Trace 辅助容器继承 `addp-infra/minio` 标签，污染唯一发现，正确拒绝恢复。修复要求显式覆盖 project 和 `service=local-helper`，不放宽来源、账号或卷约束。确定性测试通过，但 `make test-monitor-traces-local-runner` 曾因全局登记非零未运行 System fixture Go；旧辅助容器清理后的恢复不归因于新代码。该项仍缺固定 SHA、实际 Job 和新隔离实跑。

<a id="source-evidence-todos"></a>
## 后续待办

1. 补 Redis 正式 Hosted 页面、双域停采恢复、对等存活和清理，补 MinIO Hosted 结论。
2. 为 Trace 标签修复补固定源码、实际 Job 和隔离实跑。
3. 继续定位 Docker Desktop 原子替换可见性、Safari hidden/缓存和早期超时根因。
4. 另验 Linux 原生宿主恢复、长期留存/删除、容量、其他集群和 T5。



## 兼容旧链接
以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。
<a id="11-月-20-日开发节点重启后的复验"></a>
<a id="business-minio-本机实际接入与-safari-复验2026-11-08"></a>
<a id="business-minio-本机采集配置与证书准备2026-11-08"></a>
<a id="business-postgresql-受管认证目录"></a>
<a id="business-postgresql-认证文件幂等发布与-desktop-挂载故障2026-10-30"></a>
<a id="business-redis-平台接入和-safari-复验2026-11-06"></a>
<a id="business-部署改名与专业趋势时间缩放2026-10-30"></a>
<a id="console-语言切换与窄屏提示的退出同步2026-10-31"></a>
<a id="docker-desktop-实际共享设置与普通文件对照2026-11-01"></a>
<a id="engine-coverage-20261120"></a>
<a id="infra-minio-修复应用后的真实页面截图2026-11-03"></a>
<a id="infra-minio-恢复的原镜像不可用诊断2026-11-04"></a>
<a id="infra-minio-恢复被隔离辅助容器标签干扰2026-11-14"></a>
<a id="infra-minio-重新应用后的-safari-真实页面与趋势交互2026-11-04"></a>
<a id="infra-redis-修证后来源应用与真实页面复验2026-11-08"></a>
<a id="infra-redis-关闭-aof-时的快照和-safari-复验2026-11-06"></a>
<a id="infra-redis-本机叶证书修正与应用交接2026-11-08"></a>
<a id="infrabusiness-与内置引擎覆盖核对2026-11-20"></a>
<a id="infra与business-postgresql-自动接入"></a>
<a id="linux-完整前端产品步骤回传2026-11-022cd45ec2"></a>
<a id="minio-专项-ci-回传2026-11-02dff267ed0"></a>
<a id="minio-原生计时基准差异导致整批误判2026-11-03"></a>
<a id="minio-固定-v3-指标与-mtls-来源2026-11-02"></a>
<a id="minio-固定查询与专业监控页面2026-11-02"></a>
<a id="minio-指标身份生命周期与隔离权限2026-11-02"></a>
<a id="minio-缺项的原生响应与采集映射对照2026-11-08"></a>
<a id="minio-自动发现与-system-精确来源关联2026-11-02"></a>
<a id="minio-账号采样与专业查询"></a>
<a id="minio权限缺样与分层证据"></a>
<a id="pg-directory-history"></a>
<a id="postgresql-专业发现查询与页面"></a>
<a id="postgresql-专业来源固定版本-linux-t2-复核2026-10-24"></a>
<a id="postgresql-专业观测正式-hosted-验收"></a>
<a id="postgresql-准入探针的构建与执行期限"></a>
<a id="postgresql-固定指标来源与引擎身份投影"></a>
<a id="postgresql-本机恢复与共享目录取证"></a>
<a id="postgresql-来源准入协议修复"></a>
<a id="postgresql-来源身份投影与正式验收"></a>
<a id="postgresql-测试数据库初始化就绪竞态2026-11-07"></a>
<a id="postgresql-私有来源投影-t1-的短数字碰撞修复2026-10-30"></a>
<a id="postgresql-采集来源统一严格证书校验与中文诊断2026-11-08"></a>
<a id="postgresql-采集账号安装与来源自动启停"></a>
<a id="postgresql-采集账号认证边界"></a>
<a id="postgresql共享目录取证与后续复验"></a>
<a id="postgresql来源身份与正式验收"></a>
<a id="redis-hosted-首轮失败与验收脚本修复2026-11-07"></a>
<a id="redis-hosted仍未完成"></a>
<a id="redis-专业指标查询与页面2026-11-01"></a>
<a id="redis-固定采集与最小-acl-基座2026-11-01"></a>
<a id="redis-无定义比率的就近说明2026-11-08"></a>
<a id="redis-来源状态与恢复的受控页面验收2026-11-02"></a>
<a id="redis-查询发布前的混合摘要与超限呈现复核2026-11-01"></a>
<a id="redis-正式全链路验收准备2026-11-01"></a>
<a id="redis-自动发现与-system-精确来源关联2026-11-01"></a>
<a id="redis-账号持久化与来源生命周期2026-11-01"></a>
<a id="redis-账号来源与专业查询"></a>
<a id="redisminio-同输入镜像复用与恢复实操2026-11-11"></a>
<a id="redisminio-已安装来源的无账号修改恢复2026-11-04"></a>
<a id="redisminio-来源严格证书预检2026-11-08"></a>
<a id="redisminio-私有卷工具改用采集镜像2026-11-12"></a>
<a id="redisminio-证书预检中文诊断2026-11-08"></a>
<a id="redis最小身份实源与页面"></a>
<a id="safari-刷新保持与指标切换重置复验2026-10-30"></a>
<a id="safari-原生拖动复验的独立进展2026-10-30"></a>
<a id="source-lifecycle-history"></a>
<a id="source-tls-conclusions"></a>
<a id="七项本机采集来源与真实-safari-联合核验2026-11-08"></a>
<a id="七项来源与-safari-联合核验2026-11-08"></a>
<a id="严格证书预检与实际载入分开"></a>
<a id="个人-desktop-统一分组应用与恢复复验2026-11-05"></a>
<a id="个人两库来源不可用的只读诊断2026-10-31"></a>
<a id="个人主机与-infra-redis-的真实指标及趋势复验2026-11-08"></a>
<a id="个人环境-business-postgresql-专业页面与趋势复验2026-10-30"></a>
<a id="个人环境-infra-postgresql-接通与跨模块入口修复2026-10-29"></a>
<a id="主机恢复失败原因的安全诊断2026-11-04"></a>
<a id="主机恢复的空dns表示差异误拒绝2026-11-05"></a>
<a id="主机恢复跨次设备号变化的判定修正2026-11-08"></a>
<a id="主机来源显式安全恢复2026-11-04"></a>
<a id="主机采集来源统一严格证书预检与恢复保护2026-11-08"></a>
<a id="全量开发启动的主机恢复与监控摘要2026-11-05"></a>
<a id="同进程等时与正反枚举顺序对照2026-11-01"></a>
<a id="后续待办与证据缺口"></a>
<a id="启动前序失败与末尾现况的提示归因2026-11-05"></a>
<a id="完整开发启动的-postgresql-来源恢复2026-11-01"></a>
<a id="已有文件名的替换缓存与目录枚举对照2026-11-01"></a>
<a id="引擎当前对象变化的原位刷新保护2026-11-02"></a>
<a id="引擎来源失败阶段的中文提示2026-11-04"></a>
<a id="引擎监控原位刷新2026-10-30"></a>
<a id="引擎监控就近提示2026-10-31"></a>
<a id="引擎监控的当前承载主机导航"></a>
<a id="引擎页面导航与刷新"></a>
<a id="引擎页面导航刷新与缩放"></a>
<a id="无数据库的共享目录最小复现与修复建议2026-11-01"></a>
<a id="最新-minio-发现故障辅助容器标签2026-11-14"></a>
<a id="本机-infra-minio-健康来源恢复实操2026-11-04"></a>
<a id="本机主机来源应用及健康恢复2026-11-04"></a>
<a id="本轮新增来源的验证记录"></a>
<a id="来源分区应用后的-safari-真实值恢复与人工导航复验2026-11-03"></a>
<a id="用户标准启动后的-business-实源接通"></a>
<a id="用户登录后的个人-safari-就近提示复验2026-10-31"></a>
<a id="用户重启后的个人-safari-复验2026-10-30"></a>
<a id="用户重新应用后的-infra-minio-采集恢复2026-11-04"></a>
<a id="用户重新应用后的两库来源与-safari-恢复复验2026-11-01"></a>
<a id="目录认证-hba-读取取证与夹具恢复版本修复2026-11-01"></a>
<a id="统一分组后的标准生命周期夹具修复2026-11-05"></a>
<a id="统一分组的固定版本实源结果与语法入口阻断2026-11-05"></a>
<a id="统一分组的独立仓库闭包与网络声明修复2026-11-05"></a>
<a id="统一采集主机恢复与部署分组"></a>
<a id="统一采集管理入口首版2026-11-03"></a>
<a id="菜单退出同步修复的-console-ci-结果2026-10-31"></a>
<a id="观测身份投影-postgresql-断言误报修复2026-10-23"></a>
<a id="设备号修复后的个人主机恢复复验2026-11-08"></a>
<a id="采集分组改名后的-postgresql-查询与来源复验2026-11-05"></a>
<a id="采集来源统一-compose-分组2026-11-05"></a>
