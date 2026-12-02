# Monitor 告警与规则：验收结论与待办

[返回 Monitor 证据入口](Monitor历史证据.md) · [返回验收证据索引](../验收证据索引.md)

告警结果按实际源码、运行和覆盖范围认定。关键首败、未定原因及待验范围随主题记录。

现行规则见[平台告警与通知](../../addp平台运行观测规范.md#七平台告警与通知)及[Transfer 告警契约](../../tasks/Transfer同步执行.md#通用执行告警规则与统一评估)；本页不重复维护权限、阈值及接口规则。

[检索与列表](#alert-evidence-name) · [服务组失联](#alert-evidence-availability) · [文件系统容量](#alert-evidence-filesystem) · [CPU／RSS](#alert-evidence-process) · [CDC 风险与性能](#alert-evidence-cdc) · [待办](#alert-evidence-todos)

<a id="alert-evidence-name"></a>
<a id="alert-evidence-navigation"></a>

<!-- 保留仍有引用的旧入口。 -->
<a id="平台告警自动筛选与字段提示2026-10-29"></a>

## 检索、排序与页面

**结论**：告警名称、当前主机名称、级别和首次发现时间可以组合筛选，计数／分页前在服务端取交集；严重且未恢复的事件优先。告警名取首次触发证据，主机名取当前授权的主机事实，两者不能混用。自动筛选、未提交输入取消、Console URL 提交完成后的刷新恢复已有受控测试。

| 代表性证据 | 已验证范围 |
| --- | --- |
| `a6048b9e71b0689893a3cf90db5a0ef4822d8866`；[名称查询 PG Job 120933711310](https://github.com/pampa0629/addp/actions/runs/40110942812/job/120933711310) | 真实 PostgreSQL 名称查询、三评估器首次名称冻结、改名／删除后历史不回填通过；不代表真实指标触发或页面验收。 |
| `a2928b9a76a749f0ca5002754c2bc12d118e31fe`；[Monitor Job 120975073843](https://github.com/pampa0629/addp/actions/runs/40128534338/job/120975073843) | 名称检索的完整 Monitor 前端门禁通过。 |
| `994db320ae7147cb0e566db4960eb256306cc9e1`；[Monitor Job 121040604365](https://github.com/pampa0629/addp/actions/runs/40150409107/job/121040604365) | 当前主机名称、分页与导航恢复的完整前端门禁通过。 |
| `226d1ad73564b9e681b9f0153f294132b92c2d3d`；[Console Job 123746756104](https://github.com/pampa0629/addp/actions/runs/40959069552/job/123746756104) | 219 单元、270 受控浏览器及构建通过，包含 API 先返回但公开 URL 尚未提交时的刷新隔离；请求结束不能代替导航提交完成。 |

**实际页面边界**：个人 Safari 验过已有日志告警的名称／时间组合、排除与清除恢复、普通组跨页排序及前台自动筛选。样本没有严重未恢复事件或主机资源告警，不能据此宣称严重置顶、正向主机名命中、同时间 ID 排序或全部权限组合已实操；这些相应断言以 SQL／受控页面证据认定。

<a id="alert-evidence-availability"></a>

<!-- 保留仍有引用的旧入口。 -->
<a id="2026-10-25-服务组失联规则与持久确认"></a><a id="重启后的个人环境只读核对2026-10-25"></a><a id="safari服务失联规则保存复验2026-10-26"></a><a id="服务失联hosted专项准备与本地runner验证2026-10-26"></a>

## 服务组失联

**结论**：受控组事实与真实 PostgreSQL 已验证首次在线确认、连续全组失联打开、在线恢复同事件、未知保持、冻结条件、显式订阅和 outbox 去重；本地完整前端及构建通过。实际资格依赖部署预期和首次运行确认，不由历史登记推断。现行规则见[服务组失联规范](../../addp平台运行观测规范.md#711-服务组失联规则)。

**未完成**：个人 Safari 只验规则保存、启用、持久重读和在线评估，历史实操结束留有一条启用临时规则，未记录后续删除。Hosted `service-availability` 只有本地 runner 准备证据，没有真实 Linux 租约失联／恢复、通知实收及退出清理通过证据。

<a id="alert-evidence-filesystem"></a>

<!-- 保留仍有引用的旧入口。 -->
<a id="文件系统容量告警首期2026-10-27"></a><a id="主机挂载行创建容量告警入口2026-10-27"></a><a id="主机挂载行查看已有容量规则入口2026-10-27"></a><a id="挂载缺样断言修复的完整ci闭环2026-10-28"></a><a id="文件系统容量告警受控源实链t2复验2026-10-28"></a><a id="挂载规则入口的个人safari前置核对2026-10-27"></a>

## 文件系统容量

**结论**：精确挂载身份的规则、缺样不恢复、冻结证据及挂载行创建／只读查看入口已有 PG／受控页面验证。唯一表单拥有写入；查看已有规则不要求当前容量样本或创建权限。规则正文见[容量规范](../../addp平台运行观测规范.md#文件系统容量规则)。

**代表性证据**：固定基底 `41024f0800a646ee613f53f518673de2c494527e` 叠加两脚本的 `--case=filesystem-alerts` 本地 T2 通过。受控 Linux 高／低容量经真实 Prometheus、Monitor、独占 PostgreSQL 和签名 HTTP，完成打开、缺样保持及原事件恢复；2 次通知送达、3 次 HTTP，退出资源清零。前端后继 `7ebf98370ebc965e09cb5744983dbf8ee7fbbbce` 的[Job 122257072557](https://github.com/pampa0629/addp/actions/runs/40523616999/job/122257072557)通过 130 单元／488 浏览器及构建。

**限制**：上述是受控容量源，不是真实主机磁盘压力。个人 Desktop 未提供文件系统挂载行，实际挂载入口、原生 Collector、正式身份 Hosted 和生产 T5 未由这些证据覆盖。

<a id="alert-evidence-process"></a>

<!-- 保留仍有引用的旧入口。 -->
<a id="服务实例-cpurss-告警原生-linux-固定版本复核2026-10-23"></a>

## 服务实例 CPU／RSS

**结论与证据**：固定 `dfa4ad16105d0421af13e55f3e4099acdd6751a2` 的 [Linux T2 Job 120318541196](https://github.com/pampa0629/addp/actions/runs/39908130012/job/120318541196)通过真实 SDK／Prometheus／PostgreSQL 告警链路。受限 CPU／内存负载下两个事件打开，释放后原事件恢复；四条 opened／resolved 成功投递，每条首次 503 后重试，签名身份和正文一致；其他进程继续采集，规则及设施清零。CPU 保持完整一分钟历史，不用不足持续窗口的样本向上取整。现行行为见[实例规则](../../addp平台运行观测规范.md#服务实例-cpu-与-rss-超限规则)。

**限制**：System 身份仍是 T2 夹具，不代表正式密码／MFA 页面 T4、容量或 T5。个人 Safari 仅确认弹窗及真实实例候选可见，未保存／启用规则或验证真实告警；早期窗口显示异常未取得稳定根因。

<a id="alert-evidence-cdc"></a>

<!-- 保留仍有引用的旧入口。 -->
<a id="可选积压告警与后继-cdc-完整-hosted-通过2026-11-15"></a><a id="cdc-性能后继风险重建与-scheduled-完整-hosted-通过2026-11-14"></a>

## CDC：不可恢复风险、捕获失败与持续性能

**已验结论**：PostgreSQL 同一隔离套件已完成源槽缺失／缓冲恢复范围丢失、捕获持续失败，以及消费停滞、捕获延迟、可选积压阈值的实际故障闭环。已解决的权限发布、健康事实落库、探测握手截止时间和控制／观测写入冲突不再逐轮记账；行为由[风险契约](../../tasks/Transfer同步执行.md#cdc-任务不可恢复风险告警2026-11-13-已确认)、[捕获失败](../../tasks/Transfer同步执行.md#cdc-捕获持续失败告警2026-11-14-已确认)及[性能规则](../../tasks/Transfer同步执行.md#cdc-任务持续性能告警2026-11-14-已确认)维护。

**关键证据**：固定 `6681876925f19a275099519c12b4e9832ceb7121` 的 [Hosted 43610830710／Job 132495296433](https://github.com/pampa0629/addp/actions/runs/43610830710/job/132495296433)实际 gate、suite 和外层均通过，23 项检查、7 份真实 Console 回执完成；归档 `14122462773` 已核对下载摘要及 ZIP CRC。

- **阈值与身份**：只为当轮任务／generation 配置可选积压阈值 256，实际积压窗口约 314 秒，满足 300 秒；两条默认性能告警也以真实推进样本满足 180 秒。捕获失败实测超过 60 秒；不能用目标消费暂停冒充捕获失败。
- **暂停、缺样与恢复**：正式 Pause／Resume 保持当前 generation，暂停消费类评估并清空待定窗口，捕获类独立评估；新鲜缺样后 32 秒内 16 次检查保持原已确认事件和最后观测时间。恢复后积压严格低于半阈值持续约 75 秒，原三条性能事件关闭，未新建事件替代恢复。
- **通知与业务结果**：性能 6 条、捕获失败 2 条、不可恢复风险 4 条，共 12 条唯一签名 Webhook 实收、HTTP 202，与正式 delivered 审计匹配。不可恢复风险经正式 Stop 结束，随后新任务／新目标完整快照重建；不能理解为丢失数据自动恢复。三字段精确物理行集、后继 scheduled basic→deep、父执行／原发起人读取和对等用户拒绝通过。
- **清理**：故障与领域清理通过，规则、临时源记录、锁、CPU、Connector 配置和 Webhook 清理／恢复，任务正式删除并读回不存在，owned 槽及 publication 清理，`uncertain_mutation=false`。原硬退出 Kafka 任务按场景留给部署销毁，领域预期保留 1 项；外层最终零残留，不能写成领域零项。个人任务和原逻辑槽未操作。

**仍有效的证据边界**：真实捕获故障覆盖 Connector PAUSED，Task FAILED、连接失败、59 秒不触发等变体来自确定性测试；7 份 Hosted 页面回执验证任务指标，不等于告警 UI 全部交互已做正式实操。其他源类型、其他通知渠道、HA 和生产 T5 不随该版本升级为已验收。

### 触发前暂停与评估器重建

固定 `cfb49acf10fe80134b01f6d904765a8a5a53139e` 的 [Monitor PG15 Job 132657334331](https://github.com/pampa0629/addp/actions/runs/43662027612/job/132657334331)实际通过 `TestIntegrationPostgresCDCPerformanceRules`；[Go workspace Job 132653230261](https://github.com/pampa0629/addp/actions/runs/43662027629/job/132653230261)的 Monitor 包通过。真实 PG 中验证触发前暂停清空窗口、无事件／通知、重建评估器后重新累计完整窗口。专项入口为 `make test-monitor-postgres MONITOR_POSTGRES_TEST_ARGS=--case=cdc-performance`，默认完整 PG 范围未缩小；当批完整入口的 HTTP CAS 失败不由定向成功抵消。

该固定源码的评估器重建只认受控 Owner 事实的 T2；触发前正式 Pause／Resume 由[后续新源码 Hosted](#cdc-pretrigger-pause-hosted-20261115)单独补证，[暂停清窗后重建的完整 Hosted](#cdc-evaluator-rebuild-hosted-20261117)再按其固定源码另认定，不追认旧轮。后续[七天历史 Hosted](Monitor执行监控与留存历史证据.md#七天-cdc-任务历史的真实-hosted-断言通过2026-11-15)另认定，不代替此场景。

### 触发前暂停的实故障 T4 准备（2026-11-15）

冻结基线 `3f812eb686a76e9188943a27189c909aa8aaaa06` 叠加本批变更。Runner 145 项通过，覆盖实际 pending、Pause 后 16 秒空窗、同 generation 新 execution 及 Resume 后完整 180／300 秒重计。本阶段未重建 Monitor、未运行 Hosted。额外登记门禁在 Common PG 替身 15 秒超时，后续登记比较未执行。

### 新增触发前暂停首次 Hosted 失败及参照点修订（2026-11-15）

固定 `501943a075bd328d7033ee82f384fd08d90d1120`，首败在 `performance_pending`。消费停滞／积压已有约 90／45 秒 pending，三条规则均无事件或投递。夹具误要求锁前 committed=10 与真实 pending 的 11 恒等，最后一次 buffer 未保存，唯一原因未定。修订保存安全 buffer，保留新鲜 available、积压 >256、目标锁、至少 30 秒真实 pending 及零生命周期。未执行 Pause、恢复累计及最终原生 verify-clean，领域清理与 Infra 零残留，`uncertain_mutation=false`。 [Hosted 43703210703／Job 132778634342](https://github.com/pampa0629/addp/actions/runs/43703210703/job/132778634342) · Artifact `14157603649`

<a id="cdc-pretrigger-pause-hosted-20261115"></a>

### 触发前暂停及恢复完整窗口的实故障 T4 通过（2026-11-15）

固定 `ef3c407b43486a1bd38565e223b822d805083516`，26 项与 8 份 Console 回执通过。Pause 前消费停滞／积压 pending 为 61.300／45.999 秒，Pause 后 16 秒空窗、无生命周期。Resume 后同 generation 1、新 execution 和 trigger_since，178.094／298.604 秒仍无事件或投递，200.003／320.003 秒打开。捕获延迟独立评估，本轮未重建 Monitor。12 条签名通知、正式任务删除、原生 verify-clean 与 Infra 零残留通过，`uncertain_mutation=false`。硬退出 Kafka 任务由部署销毁。 [Hosted 43705792261／Job 132786461188](https://github.com/pampa0629/addp/actions/runs/43705792261/job/132786461188) · [Platform Job 132786240249](https://github.com/pampa0629/addp/actions/runs/43705720875/job/132786240249) · Artifact `14159537304`

### 暂停清窗后评估器重建的实故障 T4 准备（2026-11-16）

冻结基线 `c34bc696c8f67fc2ea37e7445cf1e99d6a5f3956` 叠加本批变更。Runner 150 项验证替身断言，首轮工作区 `verify-cdc-altered` 45 秒超时，原因未定，Go 未执行。新增实际验收条件为 pidfd 确认退出、异 PID 同二进制、新 `reset_at` 晚于启动、原 execution／generation、空窗及零生命周期。停机时间不补算有效样本。

### 评估器重建首轮 Hosted 失败与等待边界修订（2026-11-16）

固定 `913a14fad283fb8cc2ca8b6ce4f43b5507e780ce`，已重建 Monitor 并验证空窗和零事件。Resume 后同 generation、新 execution。首败为 `performance_trigger` 等待 450 秒，积压窗口重置后只到 285.100 秒，未满 300 秒。Owner 持续 available，采样读取超过前份有效期约 0.394 秒，只是可能原因。修订等待 600 秒、场景／派发 1650／1700 秒，样本有效期与业务阈值保留，修订 Runner 151 项通过。完整恢复、投递与后继业务、最终 verify-clean 未执行。领域清理通过，设施零残留，`uncertain_mutation=false`。 [Hosted 43843679319／Job 133218391405](https://github.com/pampa0629/addp/actions/runs/43843679319/job/133218391405) · [Platform Job 133217624659](https://github.com/pampa0629/addp/actions/runs/43843456806/job/133217624659) · Artifact `14216306323`

### 修订轮 Resume 提前撤销及单次等待修订（2026-11-16）

固定 `1084e1562548f5e5aee6487d4e67783223b18dd2`，Monitor 重建与暂停空窗已验，首败为 `performance_pretrigger_resume`。验收 HTTP 10 秒先取消，Gateway 502／Transfer 500 为随后日志，实际业务结果未知，`uncertain_mutation=true` 且无重发。修订限性能段两次 Resume 各单请求、等 60 秒，原预算与阈值保留，Runner 152 项通过。未进入 600 秒窗口，后续通知、恢复与最终 verify-clean 未执行。领域清理与设施零残留通过。 [Hosted 43881581512／Job 133348563840](https://github.com/pampa0629/addp/actions/runs/43881581512/job/133348563840) · [Platform Job 133346940845](https://github.com/pampa0629/addp/actions/runs/43881111817/job/133346940845) · Artifact `14234520613`

<a id="cdc-evaluator-rebuild-hosted-20261117"></a>

### 暂停清窗后评估器重建的完整实故障 T4 通过（2026-11-17 记录）

固定 `7e583307e44e7451d388c3622f5edc3d4588ae56`，27 项与 8 份 Console 回执通过。pidfd 证实旧 Monitor 退出，异 PID 同二进制。新评估晚于启动，原 execution／generation、16 秒空窗和零生命周期保持。Resume 后同 generation 1、新 execution 与 trigger_since，消费停滞／可选积压在 165.000／285.698 秒仍无事件，在 184.717／304.717 秒打开。此轮未发生新窗口重置。

继续验证缺样保持、原事件恢复、后继任务、scheduled basic→deep、19 份分钟历史与图表及 12 条 HMAC 实收／202／delivered。四正式任务删除、槽与 publication verify-clean、设施零残留通过，`uncertain_mutation=false`。硬退出 Kafka 任务仅由部署销毁。 [Hosted 43895444567／Job 133397650216](https://github.com/pampa0629/addp/actions/runs/43895444567/job/133397650216) · [Platform consistency Job 133396660611](https://github.com/pampa0629/addp/actions/runs/43895176021/job/133396660611) · Artifact `14242081152`

### 租户告警页面实故障闭环准备（2026-11-17）

冻结 `252942fc223e1fe865cdb3623fd7988d51c21fad` 叠加本批变更，Runner 154 项通过，覆盖真实身份、任务／代次／事件绑定、三阶段回执及失败清理。页面各确认一次，回执缺失保留未知结果、不重发。普通 Console T3 排除 `e2e/online`，准备阶段未执行实际页面 T4。

### 租户告警页面首轮 Hosted 失败与客户端生命周期修订（2026-11-17）

固定 `0531f97a0ecfe95536274e5ffe8d919a7ab6b7e2`，三条性能告警打开与 3 条 opened 签名实收。浏览器首败 `cdc_alert_open_rows`，登录客户端已释放且 `alertAPI` 未赋值，无确认 POST，缺样和关闭页面未执行。修订延长三阶段客户端生命周期，实际闭包的回归及 Runner 155 项通过。领域清理与 Infra 零残留通过，原 `uncertain_mutation=true` 保留，最终 verify-clean 未执行。 [Hosted 43992449101／Job 133736209624](https://github.com/pampa0629/addp/actions/runs/43992449101/job/133736209624) · [Platform Job 133736064214](https://github.com/pampa0629/addp/actions/runs/43992409449/job/133736064214) · Artifact `14289647480`

### 修订轮缺样通知列表范围失败及投递定位修订（2026-11-17）

固定 `1a5d2e5696f05bb7e67b0f7338f7fe3c2d2a31bc`，三条打开页面、各一次确认 POST 200、缺样状态及最后观测保持通过。首败为 `cdc_alert_notification_filter`。同目标可有其他执行投递，旧断言误核全表计数，但报告未保存实际行数和子断言，唯一原因未定。修订按签名绑定的 delivery UUID 分页定位，API 仍严格核本任务只有 opened、零 resolved，Runner 156 项通过。恢复页面、后续业务和最终 verify-clean 未执行。领域清理和设施零残留通过，`uncertain_mutation=false`。 [Hosted 44002520914／Job 133769826122](https://github.com/pampa0629/addp/actions/runs/44002520914/job/133769826122) · [Platform Job 133769550913](https://github.com/pampa0629/addp/actions/runs/44002439912/job/133769550913) · Artifact `14293873081`

<a id="alert-evidence-todos"></a>

<a id="cdc-tenant-alert-ui-hosted-20261117"></a>

### 三条性能告警的租户页面实故障闭环通过（2026-11-17）

固定 `b8593c1e706e78e23668649eb9595021d32a3e3a`，28 项、11 份真实 Console 回执、12 条唯一签名实收／202／delivered 通过。User 55／Tenant 2、任务 3／generation 1。三条性能 incident 在页面各确认一次并读回 acknowledged，三个实际 POST 200，另有捕获与风险的 API 确认。缺样时保持同一事件、unknown 及 LastObservedAt，无 resolved 投递。恢复关闭原事件，页面分页定位六个精确 opened／resolved UUID，与 API 和签名对照，无敏感原文归档。此轮捕获和风险只完成 API 闭环。

暂停／重建／完整窗口、后继重建、scheduled basic→deep／读取隔离、历史图表与原生 verify-clean 通过，四正式任务删除，硬退出 Kafka 任务由部署销毁，设施零残留。个人任务与槽只读前后相同。 [Hosted 44007380675／Job 133785893483](https://github.com/pampa0629/addp/actions/runs/44007380675/job/133785893483) · [Platform Job 133785625920](https://github.com/pampa0629/addp/actions/runs/44007302602/job/133785625920) 实跑 Runner 156 项 · Artifact `14295904734`

### 捕获失败与恢复能力丢失的租户页面验收准备（2026-11-17）

冻结 `3ad3fead614e20627167428acb7a67a1840ac213` 叠加本批变更，Runner 158 项通过。新增捕获失败、源端和消息恢复能力丢失的六个页面阶段，验证单次确认、回执绑定与失败后原生清理。捕获与风险缺样以实际观测取证，未新增性能专用的 evaluation_state。准备阶段未运行实际页面 T4。

<a id="cdc-risk-alert-ui-hosted-20261117"></a>

### 捕获失败与两类恢复能力丢失的租户页面 Hosted 通过（2026-11-17）

固定 `755d24f325355acd511be8ea88aa8cfa4cc9ab8b`，30 项、17 份真实 Console 回执及六类事件的 12 条唯一签名实收／202／delivered 通过。

- **捕获失败**。Connector 暂停超过 60 秒，warning incident 62 由页面确认一次。Connect 缺样时 acknowledged、LastObservedAt 及零恢复通知保持，健康恢复后关闭原 incident。
- **源端及消息恢复能力丢失**。专用槽删除与主题 trim 分别触发 critical 65／64。页面各确认一次。独占源库与 Redpanda 同时缺样时，原事件和最后有效观测保持、无恢复通知。采样恢复后仍存在原风险，正式确认 Stop 后关闭，新任务健康不证明旧位点可恢复。
- **共同结果**。三组九个阶段按租户、task／generation、incident 和签名投递 UUID 对照正式 API，六次实际 acknowledge POST 均为 200，无 Runner 重复确认。缺样以任务 API 与 LastObservedAt 取证。四正式任务删除、故障恢复、原生 verify-clean 与外层零残留通过，`uncertain_mutation=false`。硬退出 Kafka 任务由部署销毁，个人任务和槽前后只读一致。其他 Provider、共享组件规则、七天自然留存和生产 T5 未随同验收。 [Hosted 44033277901／Job 133870034806](https://github.com/pampa0629/addp/actions/runs/44033277901/job/133870034806) · [Platform Job 133869832508](https://github.com/pampa0629/addp/actions/runs/44033218323/job/133869832508) 实跑 Runner 158 项 · Artifact `14308061493`

## 后续待办

1. 补服务组失联的真实租约故障／恢复、正式页面、签名通知和清理；历史临时规则的后续处置无记录，不能假定已删除。
2. 补真实主机容量源／挂载行的实际验收；现有受控容量 T2 和前端通过各守原范围。
3. CDC 暂停／恢复完整窗口、评估器重建及六类任务告警页面闭环已有上述 PostgreSQL 实故障 T4；其他源类型、共享组件持续规则、七天自然留存与容量仍须独立取证，不重复已完成范围。
