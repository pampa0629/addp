# Monitor 综合验收历史证据

[返回 Monitor 历史证据](Monitor历史证据.md) · [返回验收证据索引](../验收证据索引.md)

本机、实源 T2、受控 T3 和正式 Hosted 按对应源码、身份及范围认定，未解决失败和缺口随主题记录。

[业务覆盖](#跨主题业务覆盖) · [实源 T2](#metrics-分组的实源-t2) · [前端门禁](#前端门禁与超时结论) · [构建与隔离](#构建与隔离工具) · [后续待办](#后续待办)

<a id="节点实例与资源告警"></a>
<a id="平台资源与主机接入专项"></a>
<a id="desktop-七采集器"></a>
<a id="时段比较与资源告警"></a>

## 跨主题业务覆盖

| 代表性证据 | 结论与限制 |
| --- | --- |
| 节点自然刷新：`1ce34d770`；[37566181124](https://github.com/pampa0629/addp/actions/runs/37566181124) | Hosted T4 核对正式页面自然 15 秒刷新、服务端时间推进、URL 保持与关闭／恢复；隐藏、慢请求和撤权另由受控 T3 覆盖。各项 CPU、内存、文件系统、磁盘及网络的来源与页面边界见[节点与主机资源专题](Monitor节点与主机资源历史证据.md)，不把旧目录数量当当前能力清单。 |
| 资源总览与 TOP5：`93b89ab33`；[38588001065](https://github.com/pampa0629/addp/actions/runs/38588001065) | 单真实主机 Hosted T4 验过聚合、预算、导航／刷新、中心／来源／控制面故障恢复及清理。六个受控 mTLS 来源的 Prometheus T2 另验多来源聚合、排序、缺样／有效零／停用和预算拒绝；**不是六真实主机 T4**。 |
| 主机相邻时段比较：`68d7cbd03`；[缺样分支](https://github.com/pampa0629/addp/actions/runs/38983748074)；`74adc2d45`；[完整分支](https://github.com/pampa0629/addp/actions/runs/39082438625) | 前者三次比较均不完整，后者 CPU／内存各自然采集 41 点、三次 5 分钟比较完整，独立重算及页面恢复通过；两轮均记录退出零残留。不外推长窗、进程比较或同比。 |
| 资源告警：`8111363d2`；[内存压力](https://github.com/pampa0629/addp/actions/runs/39016166744)；`53be389c5`；[受限 CPU](https://github.com/pampa0629/addp/actions/runs/39082008910) | Hosted 正式身份／Gateway 下真实压力触发、缺样保持、同事件恢复、签名通知及 503 自动重试通过，身份隔离与退出清理通过；受限 CPU 使用硬配额，不是生产满载或自动扩容证明。其他告警的当前缺口沿[告警专题](Monitor告警与规则历史证据.md)。 |

**Desktop 与个人页面**：磁盘实现 `4acd466e796921806eda092015149e462fb16e53` 的七采集器在个人应用后有真实 mTLS 新鲜样本，独占 Metrics／PostgreSQL T2 核对源端事实和退出零残留；这是 Docker Desktop Linux VM，不能充当原生 macOS 或物理宿主。早期 Safari 在会话过期后没有完成新版磁盘页；后续真实覆盖统一见[Safari 实操](Monitor节点与主机资源历史证据.md#node-evidence-safari)，不再重复维护过时“待登录”状态。

**权限与故障范围**：Owner 逐请求重认证、历史／本人一次性执行、撤权、父子隔离和 503 恢复的受控 HTTP T1，以及受控 System 身份的资源告警实源 T2，均不能代替正式 System／Gateway／Owner 的全权限矩阵 T4。历史实例故障断言、System CPU 缺窗口及导航 `Test ended` 后续未复现，根因未确证；成功复验不等于这些问题已修复。实例现行证据归[实例与服务发现](Monitor实例与服务发现历史证据.md)，执行授权链路归[执行监控与留存](Monitor执行监控与留存历史证据.md)。

<a id="metrics-原生-ci-预算与互补分组"></a>
<a id="原单-job-的取消与分组验证"></a>
<a id="固定版本的-linux-三分组终态"></a>
<a id="当时的取消跳过与验收边界"></a>
<a id="最新-linux-metrics-三分组人工复核"></a>
<a id="linux-metrics-后续输入复核f09c1ecf9"></a>

## Metrics 分组的实源 T2

**结论**：原整套单 Job 约 20 分钟预算不足，未完成总览与资源告警；代表性取消为 [dc36584／Job119303604167](https://github.com/pampa0629/addp/actions/runs/39623631812/job/119303604167)。归档随后沿同一标准 `make test-monitor-metrics` 分为 `postgres-source`、`http-quality`、`host-resources`，各自独立环境并清理，稳定汇总要求所选组全部实际成功；跳过、排队或单组成功均不算整套通过。现行编排与门禁以[CI 与交付规范](../CI与交付规范.md#ci-编排与登记)及标准入口为准，不用历史分组表替代当前登记。

**最小完整证据**：固定 `f09c1ecf962b7184f71a0b92f489f2a7f1fada30` 的 [39750726710](https://github.com/pampa0629/addp/actions/runs/39750726710)，attempt 1，三个实源生命周期步骤和汇总均实际通过：

| 分组／Job | 实际覆盖 |
| --- | --- |
| [HTTP／119734076006](https://github.com/pampa0629/addp/actions/runs/39750726710/job/119734076006) | 真实 Linux 三 SDK 进程、双 Worker 隔离、停源清空与告警通知／恢复。 |
| [PostgreSQL／119734076020](https://github.com/pampa0629/addp/actions/runs/39750726710/job/119734076020) | 专业指标、真实来源认证、准入与安装／停用／恢复。 |
| [主机／119734075933](https://github.com/pampa0629/addp/actions/runs/39750726710/job/119734075933) | 受限来源、恢复新样本、SIGKILL／WAL、六来源 TOP5 与资源告警。 |
| [稳定汇总／119755672239](https://github.com/pampa0629/addp/actions/runs/39750726710/job/119755672239) | 上述所选组全部执行成功，各组容器、网络、卷及临时文件零残留。 |

归档 Linux T2 与正式页面、留存、容量和 T5 分列。真实来源接入见[采集来源与引擎指标](Monitor采集来源与引擎指标历史证据.md)。

<a id="五项列表热力面板与服务环比的-linux-前端复核2026-10-24"></a>
<a id="monitor-前端整套门禁超时复核2026-11-010e69a25b1"></a>
<a id="后续本机浏览器三项失败的独立诊断2026-11-02"></a>
<a id="monitor-40-分钟门禁的无关页面预载修正2026-11-15"></a>
<a id="固定修复-b14bd9e39-的自然-linux-完整门禁"></a>

## 前端门禁与超时结论

| 代表性证据 | 结论与限制 |
| --- | --- |
| 列表、热力与服务环比：`9bf8dddcbe8a589b0c7a85af6ded4bb44485a87e`；[39960204230／Job120436001184](https://github.com/pampa0629/addp/actions/runs/39960204230/job/120436001184) | 112 单元、411 浏览器及构建通过，包含 20 台受控主机五项批量摘要、热力面板与服务进程比较。异步环比断言修正已有完整回归，旧失败／取消不改判；仅受控 T1／T3，不是实源热力或正式身份长窗。 |
| 旧 30 分钟超时：`0e69a25b17e18fbb9a6a0b29b88c0827eb50d714`；[41304702173／Job124842615491](https://github.com/pampa0629/addp/actions/runs/41304702173/job/124842615491) | 131 单元通过，浏览器 561 项只记录前 560 项启动，无终态汇总，构建未执行；整 Job 因预算取消。日志未定位用例挂死，不能据末项启动记录归因产品回归。 |
| 40 分钟超时：`9cf429c4a9a0ffc84f06e5971bed254c7e935faa`；[43677094511／Job132699526760](https://github.com/pampa0629/addp/actions/runs/43677094511/job/132699526760) | 865 浏览器全部通过，构建启动后因整 Job 40 分钟取消，整门禁仍失败。确定性诊断证实执行列表静态加载无关页面；路由按需加载修正保留路径、认证、用例、时限、并发与重试规则。没有将全部耗时波动归为同一原因。 |
| 修复后完整 Linux 门禁：`b14bd9e39cee37c3d19eb41cb655c8b84539a17d`；[43687777574／Job132731768973](https://github.com/pampa0629/addp/actions/runs/43687777574/job/132731768973) | 自然 push、attempt 1，156 单元、单 Worker 865 浏览器、构建及标准退出清理均通过，整 Job 31 分 06 秒，在原 40 分钟内完成。条件跳过的 Console 准备／失败上传不算验证；只认此 Monitor Job，不外推父 workflow、当前 HEAD、业务 T4 或长期耗时保证。 |

**本机与步骤通过的边界**：原本机 589／592 浏览器失败、构建未执行；稳定唤醒后的三项定向通过与固定 `3f281d49c7c3533a347db4a270d090cabfd63301` 的 [41391135443／Job125102562739](https://github.com/pampa0629/addp/actions/runs/41391135443/job/125102562739)完整 Linux 通过独立认定。原本机失败缺 trace，休眠干扰已观测但具体停顿点不能还原，详见[休眠与清理证据](Monitor部署与前置诊断历史证据.md#本机-monitor-浏览器超时与系统休眠诊断2026-11-02)。另有[前端步骤通过而整 Job 取消](Monitor采集来源与引擎指标历史证据.md#linux-完整前端产品步骤回传2026-11-022cd45ec2)，不混为整门禁通过。预算规则见[前端门禁预算](../CI与交付规范.md#frontend-deterministic-job-budget)。

<a id="redis-必填认证与-minio-隔离构建闭包修复2026-11-01"></a>
<a id="92dcfe06f-的-minio-linux-实际构建回传"></a>
<a id="独立引擎-cli-临时树依赖闭包修复2026-11-01"></a>

## 构建与隔离工具

- **MinIO 构建闭包已修复**：原 `4803bb7221f4dc505aea8dba8b097469c47ecc0a` 的 [41298861954／Job124825429970](https://github.com/pampa0629/addp/actions/runs/41298861954/job/124825429970)在正式 Compose 插值时缺 `REDIS_PASSWORD`，并非 builder 编译失败。修复为 Compose 子进程独立随机解析值，隔离继承部署密码，保留正式必填认证并补齐镜像登记。固定 `92dcfe06fdfbaf98884946b76b06aa476472bc5f` 的 [41311505167／Job124862692691](https://github.com/pampa0629/addp/actions/runs/41311505167/job/124862692691)实际 Linux 构建、离线二进制／镜像身份、同 Runner 暖构建及缓存保存通过；当次 `cache_hit=false`，不补证新 Runner 缓存恢复或业务 Hosted。
- **CLI 夹具只记录本地修复**：同一 `92dcfe06f` 的 [Platform Job124862693255](https://github.com/pampa0629/addp/actions/runs/41311505152/job/124862693255)因临时树漏复制 `private-state.py`／`deployment-docker.py` 两项失败。修复 `7347b36c808358abc3665419a1b872a0dc8cfafb` 补齐真实依赖；标准 runner 在 OpenSSL 3.6.4 环境通过 162 项及 System 身份 Go 夹具，模拟资源清零。原 LibreSSL 缺 `-addext` 的环境错误不计通过；本地修复不改判旧 Platform；本项原记录未提供后继 Linux／真实 Hosted 的闭环证据。

<a id="分项与未通过范围"></a>

## 后续待办

1. **补实际拓扑和权限覆盖**：真实多主机 TOP5、独立 Owner 撤权、全平台容量、原生宿主／物理身份和生产 T5 仍须独立证据。正式权限与指标契约归[运行观测规范](../../addp平台运行观测规范.md)，不能从单主机 T4、受控多来源 T2 或局部清理外推。
2. **按专题补真实交互与长窗**：热力实源正式页面、服务进程比较长窗、Safari 未覆盖动作、自然留存与故障恢复沿[节点专题待办](Monitor节点与主机资源历史证据.md#后续待办)及[实例专题](Monitor实例与服务发现历史证据.md)核对，删除已由后续实操解决的早期等待状态。
3. **保留未定根因**：早期 mTLS 超时、约 3 秒 `backend unavailable`、实例故障断言／CPU 缺窗口／导航竞态，以及无 trace 的本机停顿仍缺完整因果证据。后续成功仅说明所列输入通过，不能倒填旧失败或保证长期稳定；按再次真实触发的范围取证，不为历史记录重跑 CI。
4. **构建工具的后续证明单独核对**：新 Runner 缓存恢复与 CLI 夹具修复后的 Linux／Hosted 回执不在上述最小证据内；先查后续专题与既有回执，再决定是否仍需补验。文档整理不新增验收通过；正式入口、固定源码、实际步骤与清理必须齐备。
