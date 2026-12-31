# Monitor 综合验收历史证据

[返回 Monitor 历史证据](Monitor历史证据.md) · [返回验收证据索引](../验收证据索引.md)

本页按本机、实源 T2、受控 T3 和正式 Hosted 分层保留跨主题结论、代表性证据、失败和未覆盖项。早期逐轮轮询与已闭环准备不再重复。

[业务覆盖](#跨主题业务覆盖) · [实源 T2](#metrics-分组的实源-t2) · [前端门禁](#前端门禁与超时结论) · [Monitor → Manager GLB 页面验收](#monitor-manager-glb-页面验收-2026-12-30) · [构建与隔离](#构建与隔离工具) · [后续待办](#后续待办)

<a id="节点实例与资源告警"></a>\n<a id="平台资源与主机接入专项"></a>\n<a id="desktop-七采集器"></a>\n<a id="时段比较与资源告警"></a>\n<a id="metrics-原生-ci-预算与互补分组"></a>\n<a id="原单-job-的取消与分组验证"></a>\n<a id="固定版本的-linux-三分组终态"></a>\n<a id="当时的取消跳过与验收边界"></a>\n<a id="最新-linux-metrics-三分组人工复核"></a>\n<a id="linux-metrics-后续输入复核f09c1ecf9"></a>\n<a id="五项列表热力面板与服务环比的-linux-前端复核2026-10-24"></a>\n<a id="monitor-前端整套门禁超时复核2026-11-010e69a25b1"></a>\n<a id="后续本机浏览器三项失败的独立诊断2026-11-02"></a>\n<a id="monitor-40-分钟门禁的无关页面预载修正2026-11-15"></a>\n<a id="固定修复-b14bd9e39-的自然-linux-完整门禁"></a>\n<a id="redis-必填认证与-minio-隔离构建闭包修复2026-11-01"></a>\n<a id="92dcfe06f-的-minio-linux-实际构建回传"></a>\n<a id="独立引擎-cli-临时树依赖闭包修复2026-11-01"></a>\n<a id="分项与未通过范围"></a>

## 跨主题业务覆盖

节点自然刷新固定源码 1ce34d770、Run 37566181124 覆盖正式页面 15 秒刷新、服务端时间、URL 保持及关闭/恢复。资源总览与 TOP5 固定源码 93b89ab33、Run 38588001065 覆盖单真实主机 Hosted T4 的聚合、预算、导航、来源和清理。相邻时段完整分支 74adc2d45 采集 CPU/内存各 41 点，三次五分钟比较、独立重算和页面恢复通过，不能外推长窗口或同比。

资源告警固定源码 8111363d2 和 53be389c5 的压力与受限 CPU 证据覆盖真实压力、缺样保持、同事件恢复、签名通知和 503 重试。硬配额不是生产满载或自动扩容证明。七采集器 Desktop 证据属于 Docker Desktop Linux VM，不能代替原生 macOS 或物理宿主。

Owner 逐请求重认证、历史/本人一次性执行、撤权、父子隔离和 503 恢复的 T1/T2 结果不能代替 System/Gateway/Owner 全权限矩阵 T4。实例故障、CPU 缺窗口、导航 Test ended 和本机停顿的历史根因未确证，成功复验不改判。

## Metrics 分组的实源 T2

原单 Job 约 20 分钟预算不足，未完成总览和资源告警。后续按 postgres-source、http-quality、host-resources 分组，各自独立环境并清理，汇总只接受所选组全部实际成功。跳过、排队或单组成功不算整套通过。固定源码 f09c1ecf962b7184f71a0b92f489f2a7f1fada30 的 Run 39750726710 是最小完整证据，HTTP、PostgreSQL、主机和稳定汇总四个 Job 均通过，容器、网络、卷和临时文件零残留。该证据与正式页面、留存、容量和 T5 分开认定。

真实来源身份和指标结论见[采集来源与引擎指标](Monitor采集来源与引擎指标历史证据.md)。

## 前端门禁与超时结论

- 9bf8dddcbe8a589b0c7a85af6ded4bb44485a87e 的 Run 39960204230 通过列表、热力、服务环比及 411 浏览器项，属于受控 T1/T3。
- 0e69a25b17e18fbb9a6a0b29b88c0827eb50d714 的 Run 41304702173 在 30 分钟预算内未完成终态，构建未执行，不能据末项启动归因。
- 9cf429c4a9a0ffc84f06e5971bed254c7e935faa 的 Run 43677094511 通过 865 浏览器项，但构建阶段导致整 Job 40 分钟取消，整门禁仍失败。确定性诊断只修正执行列表静态加载，不能把耗时波动归为单一原因。
- b14bd9e39cee37c3d19eb41cb655c8b84539a17d 的 Run 43687777574 在自然 push 中通过 156 单元、865 浏览器、构建和清理，耗时 31 分 06 秒。条件跳过不计验证，不外推当前 HEAD、业务 T4 或长期耗时保证。

稳定唤醒后的三项定向通过和 Linux Job 125102562739 独立认定，不能改判原本机失败。热力实源、完整 Safari、长期窗口和真实权限矩阵仍缺证据。

<a id="monitor-manager-glb-页面验收-2026-12-30"></a>

## Monitor → Manager GLB 页面验收（2026-12-30）

本次页面验收使用本机已登录浏览器，未重跑任务、未重启服务、未触发 Hosted。执行记录为 `b95f82ac-8ede-475a-ba53-2cfea1c9f7fc`，任务为“九龙塘 09 生成示意立面”，成功输出为 `exports/kowloon-20261217/09-facade-20261229-exec1.glb`。

- Monitor 执行详情中的输出卡片显示“在数据探查中查看”。点击后跳转到 Manager 数据探查，初始 locator 为 `addp://engine/14/path/exports/kowloon-20261217/09-facade-20261229-exec1.glb?type=file`。
- Manager 通过 Meta 按引擎和目录路径回填 `item_id=49910`，地址栏随后带上 `item_id=49910`，资源树定位到该 GLB。
- Manager 预览成功加载 `GLB 文件`，类型为 `mesh_scene`，顶点数 `2,426`，三角形数 `398`，页面存在一个预览 canvas。资源治理状态显示“已发现”和“来源有效”。
- 成功加载时观测到以下请求均返回 200，包括 `meta/items/by-catalog-path`、`meta/resource-tree`、`manager/preview-state`、`manager/preview`、`manager/resource-actions`、`catalog/entries` 和带 locator、`item_id`、`storage_ref` 的 `manager/storage-stream`。GLB 相关 blob 请求也返回 200。
- 确定性门禁由 [`monitor-manager-glb-output.spec.js`](../../../monitor/frontend/e2e/monitor-manager-glb-output.spec.js) 覆盖列表行与 UUID 详情一致性、输出按钮、路径 locator、Meta 身份回填和 Manager 预览断言。GLB 断言要求预览状态节点消失，并同时确认 `mesh_scene`、顶点数和三角形数，避免只看到 canvas 就把仍在加载或失败的页面判为成功。
- 该 UUID 已固定为部署后只读 smoke fixture。门禁使用原执行 UUID、GLB 输出路径和 `item_id=49910`，不创建执行、不修改数据。fixture 变化由受影响模块选择器选入 Monitor 前端 CI，并联动 Console 的 Monitor 导航消费者。

首次从 Monitor 导航到 Manager 的短暂观察窗口出现“预览服务暂时不可用”，开发者日志同时记录了加载资源动作能力、预览、节点数据和预览设置的 Axios 错误。随后刷新同一 Manager 地址，Meta 回填和预览请求全部成功，页面无错误或警告，GLB 正常渲染。现有证据支持首次加载存在前端异步竞态或过早观察窗口，尚不足以判定后端预览服务故障。当前运行环境没有可关联到这次 UUID 的 Manager 日志流，旧的本地日志文件也早于本次运行，根因仍待下一次可复现时取证。

本条证据只覆盖本机登录态、该执行 UUID 和该 GLB 输出。它确认了 Monitor 输出入口、locator 传递、Meta `item_id` 回填和 Manager GLB 预览链路，不能外推到其他格式、其他账号或 Hosted 环境。

## 构建与隔离工具

MinIO 原首败 4803bb7221f4dc505aea8dba8b097469c47ecc0a 是 Compose 插值缺 REDIS_PASSWORD，不是 builder 编译失败。修复后的源码 92dcfe06fdfbaf98884946b76b06aa476472bc5f 在 Run 41311505167 完成实际 Linux 构建、镜像身份、暖构建和缓存保存，但 cache_hit=false，不能推断新 Runner 缓存恢复或 Hosted 业务通过。

同源码 Platform Job 因临时树缺 private-state.py/deployment-docker.py 失败，修复 7347b36c808358abc3665419a1b872a0dc8cfafb 后本地标准 runner 通过 162 项和 System 身份夹具。该修复不改判旧 Platform，也没有后继 Linux/Hosted 闭环。

## 后续待办

1. 补真实多主机 TOP5、Owner 撤权、全平台容量、原生宿主/物理身份和 T5。
2. 补热力实源页面、服务进程长窗、Safari 未覆盖动作、自然留存和故障恢复。
3. 保留早期 mTLS 超时、backend unavailable、实例故障、CPU 缺窗口、导航竞态和无 trace 停顿的未定根因，按再次真实触发取证，不为历史记录重跑 CI。
4. 查询后续 Runner 缓存和 CLI 夹具 Linux/Hosted 回执，再决定是否补验。
