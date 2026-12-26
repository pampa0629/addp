# Monitor Trace 与日志历史证据

[返回 Monitor 历史证据](Monitor历史证据.md) · [返回验收证据索引](../验收证据索引.md)

本页按证据层级记录 Trace、日志、页面和容量结论。固定源码/快照、本机、受控页面、Linux T2、正式身份和 Hosted T4 分开认定，不能互相升级。现行规则见[追踪与日志关联](../../addp平台运行观测规范.md#65-分布式追踪与日志关联二期第一批)、[Python 同步 HTTP](../../addp平台运行观测规范.md#python-同步-http-追踪接入第二批)和[执行短阶段与 Link](../../addp平台运行观测规范.md#执行短阶段与-trace-link第三批)。

导航：[SDK 与执行关联](#trace-sdk-conclusions) · [容量基线](#http-追踪隔离容量基线本地) · [正式身份闭环](#正式身份本地窗口总览) · [Linux 证据](#trace-linux-a21ee1f8-20261108) · [本机页面](#trace-personal-safari-postfix-20261109) · [Manager 待办](#trace-manager-partial-conclusions)

<a id="trace-sdk-conclusions"></a>

## SDK、日志关联与执行短阶段

| 主题 | 长期结论 | 边界 |
| --- | --- | --- |
| Go 同步 HTTP | Server/Client、Gateway 外部上下文、内部传播和安全日志投影已有 T0–T3 与 Alloy→Tempo/Loki 证据，只有真实匹配 Span 形成调用边 | Trace ID 不代表授权或全量 QPS，日志正文另需 System 权限 |
| Python 同步 HTTP | Common SDK/ASGI/HTTPX 与 Go→Copilot→System 五 Span、两条匹配边通过；采集停止时业务仍 Ready，恢复后新链可查 | 不覆盖 Python 异步、真实模型、SQL/数据库 Span 或所有 Runtime |
| 执行短阶段与 Link | Orchestrator→Develop bounded 的入队、领取、派发、终态、因果引用和失败参与实例可查 | 不补造 HTTP 边、不递归拉取，未保留目标仅返回有界未找到，continuous 未覆盖 |

统一准备入口已修复依赖/OpenAPI 阻断；历史夹具失败不再重复列待办。Docker/Gateway/Swagger 间歇故障根因未确认，后续通过不能倒推根因已消失。

## HTTP 追踪隔离容量基线（本地）

2026-10-21 私有源码 `k0pjymvv/source` 的 capacity suite 完整通过，三 Go 进程、五 Span 链、120 秒尾采样、五分钟切块和 72 小时/20 GiB 配置有效。50/70 请求每秒两档约 600 秒均无漏发、传输错误或 Partial，完整 20 条查询分别 4.688s/1.970s，物理成本按较大值外推 10.9513 GiB。

该私有标识不是 Git SHA，外推不证明真实 72 小时留存、物理删除、HA 或生产 SLA；共享主机、五秒窗口余量和 Python 容量均未独立证明。早期超时/中止及一次清理遗漏保留，最终完整轮清理通过。

<a id="正式身份本地窗口总览"></a>
<a id="正式身份的本机执行-trace日志闭环2026-10-23"></a><a id="正式身份本地窗口的共同口径"></a>

## 正式身份本机闭环

第十窗口第二次尝试完成本机隔离的执行→Trace→日志→页面闭环，但 `formal_runner_t4=false`。第一次因容器详情守卫未进入业务，第二次源码 `47b02db01342a049c4fe01ae1f3ee15369b04863`、Run `addp-trace-local-4eb709c8ced44689a5dd7fdb2884ea58` 的 12 项后端和 6 项页面通过。正式密码/TOTP/IAM、普通执行用户、父子执行、16 条检查点、精确日志、404 Link、普通用户 403、旧 Token 401 和两次零残留清理均已核验。

早期窗口的卷采样超时、MinIO 冷构建触线和准备守卫失败不计业务通过。固定镜像复用仅完成确定性准备，实际二进制核验和正式身份闭环为 `not_run`。Hosted/T4、T5、continuous、Python 异步、SQL Span、长期留存仍未覆盖。

<a id="trace-linux-a21ee1f8-20261108"></a>

## Linux 关键证据

| 固定源码 | 证据与结论 |
| --- | --- |
| `c05c7048080af98d968a0e6e31437794bdb430b6` | [Trace T2](https://github.com/pampa0629/addp/actions/runs/39778225752/job/119877525491) 通过 Python 接入后的真实链，零残留；其他 workflow 失败不改本 Job |
| `673cf8eef7cb776de26a0b04c8dbdc86384becbf` | Platform consistency 通过；同 Run Python/Agent/Copilot 未选中，不算重测 |
| `a21ee1f8b16304b073e730a51cac8c7e2d799dcd` | [Trace T2](https://github.com/pampa0629/addp/actions/runs/42446113613/job/128625414188) 五 Span/两边、撤权、mTLS、停止恢复和 Link 通过，零残留。Node 前置使同提交 Platform 未执行 |

该 T2 真实等待 120 秒，观察样本不代表统计比例。helper Skip 不计业务通过，HTTP/Trace runner 不补 Platform、页面或长期留存结论。

<a id="trace-personal-safari-postfix-20261109"></a>

## 本机真实来源与页面结论

真实采集、mTLS 查询、Loki 关联和 Safari 管理员读取同一实例的 7 Span/3 匹配边已通过。旧 System 503 的 Fosite scope 误判已收敛到正式 scope，重启后页面复验通过。11 月 10/12 的 Trace 定位、详情、日志跳转、实例翻页和固定窗口通过，但样本有限、503 期间需重载、无保留 Span 时页面只能显示“暂无法确认”。这些结果不证明完整采集、所有 Console 入口或产品 T4。

| 固定源码 | 门禁结论 |
| --- | --- |
| `3833ce6f854069d90c71ccf620b8ed239cbcf2e2` | [Console Job](https://github.com/pampa0629/addp/actions/runs/42839828422/job/129911770284) 340 项浏览器/构建通过；此前取消作业不计 |
| `39f89cafebe8ea3897e92d629cf9bf5033aacd8b` | Console 348 项、Monitor 149 单元/804 浏览器通过，与真实 Safari 分开记账 |
| `f0a7df82f7dda6c952b0b7fe33d40b4384fef0da` | [Monitor Job](https://github.com/pampa0629/addp/actions/runs/43233404697/job/131234329424) 152 项 T1、823 项浏览器/构建通过，不代表 Hosted |

<a id="trace-manager-partial-conclusions"></a>

## Manager 部分通过与后续待办

Manager 预览由业务 User 发起，平台管理员只读取 Trace/日志。一次实际预览 HTTP 200/113ms，Trace `34f68d0025d2b21b07e1309dc0606bb7` 关联 1 条 Manager 完成日志和 3 条 System 授权/Engine 日志。另一 Engine 列表 Trace 五 Span、Gateway→Manager→System 关系和日志跳转通过，不能替代原预览 Span。

超过 120 秒无保留 Span 时，页面“暂无法确认”是有效缺口；5% 采样未命中只是可能原因，不能重试、提高采样或据此归因。当前缺口包括 Manager 原预览的保留 Span、Meta/SQL Span、Hosted/T4、其他 Runtime/continuous、完整竞态和长期留存。

下一步只在明确最小方案后补真实保留 Span 证据，不扩大采样或授权，不以本机/T2 结果升级 Hosted/T5。

<!-- 历史链接兼容锚点，详细流水已归并到上述结论。 -->
<a id="http-追踪二期第一批本地"></a><a id="http-追踪二期第二批python-本地"></a><a id="python-trace-接入后的开发依赖openapi-阻断修复"></a><a id="python-trace-与依赖修复的远端-ci-分项回执2026-10-23"></a><a id="执行短阶段与-trace-link二期第三批本地"></a><a id="正式身份本地第二窗口卷采样超时与-minio-构建触线2026-10-23"></a><a id="minio-产品镜像核验复用入口准备2026-10-23"></a><a id="正式身份本地第三窗口镜像核验守卫修复与部署配置拒绝2026-10-23"></a><a id="正式身份本地第四窗口依赖核验通过完整闭环未验收2026-10-24"></a><a id="正式身份本地第五窗口标准数据库初始化修正页面部署依赖仍阻断2026-10-24"></a><a id="正式身份本地第六窗口按需页面及正式登录通过执行闭环仍未验收2026-10-24"></a><a id="正式身份本地第七窗口准备守卫修正及iam权限冲突闭环未通过2026-10-24"></a><a id="正式身份本地第八窗口真实mfa与准备角色通过成功查询被保护链拒绝2026-10-24"></a><a id="正式身份本地第九窗口构建失败资源守卫停止与源码准入阻断2026-10-24"></a><a id="system依赖准入恢复与gateway单项构建复现2026-10-24"></a><a id="正式身份本地第十窗口执行trace日志与真实页面闭环通过2026-10-25"></a><a id="python-trace-certificate-fixture-20261102"></a><a id="2026-11-02-common-python-trace证书夹具修正本地及自然linux通过"></a><a id="2026-11-08-固定提交-a21ee1f8b-的自然-linux-trace-实链通过"></a><a id="trace-development-preparation-and-ui-20261108"></a><a id="2026-11-08-本机-trace-接入准备复用及-503-页面修正本地"></a><a id="trace-personal-materials-prepared-20261108"></a><a id="2026-11-08-本机实际-trace-部署材料准备通过尚未启用"></a><a id="trace-personal-activation-readonly-20261108"></a><a id="2026-11-08-本机-trace-启用前只读核对实际应用待确认"></a><a id="trace-personal-env-applied-await-user-start-20261108"></a><a id="2026-11-08-本机七项-trace-配置合并等待用户标准启用与重启"></a><a id="trace-personal-poststart-host-ports-missing-20261108"></a><a id="2026-11-08-用户标准启用重启后只读核验发现-trace-宿主端口缺失"></a><a id="trace-personal-infra-loopback-restart-fix-20261109"></a><a id="2026-11-09-trace-回环发布与开发重启预检修正"></a><a id="trace-personal-postfix-sample-20261109"></a><a id="2026-11-09-本机-trace-真实采集与集中日志关联通过授权页面待验"></a><a id="trace-personal-safari-fosite-scope-20261109"></a><a id="2026-11-09-safari-正式管理员页面通过准入system-调用链明细批次失败"></a><a id="trace-go-owned-scope-filter-20261109"></a><a id="2026-11-09-共享-go-追踪入口阻止第三方-span-混入"></a><a id="2026-11-09-重启后-safari-调用链列表详情及关联日志通过"></a><a id="2026-11-10-safari-调用链定位摘要与关联日志"></a><a id="2026-11-11-双摘要专项-console-后续自然-ci-补证"></a><a id="2026-11-12-当前页调用链样本状态本地确定性验证通过真实验收待确认"></a><a id="2026-11-12-当前页样本状态与实例翻页固定提交自然-ci-通过"></a><a id="2026-11-12-safari-当前页样本标识翻页与同窗实例查询通过"></a><a id="2026-11-12-行内查看调用链保留上方上下文"></a><a id="2026-11-12-详情保留上方内容固定提交自然-ci-补证"></a><a id="2026-11-12-manager-trace-追加准备分项确定性验证完成整入口重跑有前置失败"></a><a id="2026-11-12-manager-trace-追加准备固定提交自然-ci-补证"></a><a id="2026-11-12-manager-本机来源准备与单项配置合并完成待用户重启"></a><a id="2026-11-12-manager-重启后实际预览与-safari-关联核验部分通过"></a><a id="2026-11-12-未保留-trace-的实例日志入口确定性验证通过"></a><a id="2026-11-12-未保留-trace-的实例日志入口实际-safari-复验通过"></a><a id="2026-11-13-未保留-trace-的实例日志入口固定提交自然-linux-ci-补证"></a>
