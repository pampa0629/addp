# Graph 构建与执行契约

[返回模块任务契约](模块任务契约.md#graph-构建任务) · [Cleanup 请求与授权](../Cleanup请求与授权.md) · [Owner 门禁矩阵](../testing/Owner补充门禁.md#graphcleanup-执行管理最小验证矩阵)

## Graph 构建任务

`graph.build_tasks` 保存 `kg_build` 定义，任务执行状态使用统一 execution 枚举，`graph.build_materials.status=completed` 只表示材料状态。Graph 构建走持久 pending、Backend 单槽监督器和 Common lease，不启动请求外 goroutine，也不新增独立 Worker。

入队时同事务冻结 Tenant、Graph、任务/触发主体、来源、父执行、当前授权、目标 Engine/版本/CatalogPath、index 管理、置信度、chunk/overlap、材料有序清单及字节 SHA-256、实体/关系/空间映射。快照不含 Token/Secret，不能只保存本体 ID、路径或数量。活动引用或待核清期间不得覆盖/删除材料。

Backend 使用一个构建槽，lease/heartbeat/poll 默认 120/20/1 秒，可由 `GRAPH_BUILD_*` 覆盖且必须为正整数并满足 heartbeat<lease。claim、任务摘要和 execution 关联同事务，提交后才启动外部处理。无合法 lease 不得创建运行体、调用外部系统或写结果。

## 取消、失联与待核清

取消意图绑定准确 execution、观察到的 attempt、请求人和时间，重复请求幂等。attempt 观察过期返回 409，调用方重新读取并显式提交当前身份，不能替用户改写目标。准入关闭绑定精确 Tenant/Graph 范围和 Cleanup execution，阻止新构建、重跑、材料变更、审核写图和重绑定。

| 当前事实 | 公共状态 | Graph 约束 |
| --- | --- | --- |
| 开放、无活动，提交构建 | pending | 冻结输入，started_at/耗时为空 |
| pending/attempt=0 取消 | cancelled | 同事务证明未创建运行体和外部效果 |
| 已 claim 后取消 | running→取消流程 | 不能走“从未启动”例外，等待在途效果收敛 |
| 运行体退出且效果已知 | cancelled | 停止证据和摘要同事务，已写图不宣称回滚 |
| lease 过期/失联 | failed | 结果不明时阻断重跑、审核和清理 |
| 已失败实例迟到报告 | 终态不变 | 只能追加绑定原实例的停止证据 |
| 终态已核清后人工重跑 | 新 pending | 重新校验权限、输入和前驱，不复用旧 execution |
| 正常终态后收到取消 | 原终态 | 不能把 success 改成 cancelled |

可能产生外部效果的图写入、Copilot/空间操作和独立审核都先登记操作身份，锁外调用，回执由当前 lease 或命令所有者保存。外部成功但回执丢失保持待核清，不把 MERGE 当成整次可重放证明。结果不确定时后续材料效果一并阻断，不能以进度归零掩盖已发生效果。材料失败使构建 failed，但保留已确认写图、错误和统计。

## 原生身份与恢复

首次可信原生身份与 Engine、version、完整 CatalogPath、index_management 一起保存为 Graph 私有事实。Common 只提供原生观察，不替 Graph 作准入裁决。reconcile/reopen 只接受当前 version，在短 G 锁事务冻结目标和操作摘要，锁外进行有界只读核验，再以同 version/目标 CAS 提交；并发变更、身份不明、未结束操作和不支持 Provider 均拒绝。

旧 attempt 晚到结果只追加证据，不改终态、补业务结果或自动重跑。Neo4j 需固定版本 T2 证明，FalkorDB 证据不足继续拒绝。整卷克隆可保留 db.info、dbms.info 和 databaseID，但不满足原物理代际约束。当前可信绑定和正向 reopen 仍未实现，不以地址、图名或一次空列表查询代替身份证明。

## 事务与锁顺序

E 为 execution，G 为 Tenant/Graph 准入控制行，T/B 为任务和业务行。G 只在短事务内持有，普通操作共享锁，关闭/最终清理排他锁；同类多行按稳定主键升序。

| 操作 | 顺序 | 关键边界 |
| --- | --- | --- |
| 入队/重跑 | G 共享→T→新 E | 检查准入、待核清和活动 execution，插入新 pending |
| claim | E→G 共享→T | Common claim、取消复核和摘要同事务，提交后启动 |
| 材料/进度 | E→G→T→B | lease、结果和计数同事务 |
| 终态/过期 | E→G→T→B | 状态、摘要和待核清同事务 |
| 取消请求 | E→G→T | 精确身份和意图，不等待停止 |
| 人工审核 | G→T→审核行 | 独立命令，不能借旧构建 lease |
| Cleanup 关闭 | Cleanup 子 E→G 排他 | 关闭精确范围后锁外取消/等待 |
| Cleanup 最终清理 | 子 E→G 排他→T/B | 重核全部不活动、无在途效果、摘要未漂移 |

外部调用、等待停止和人工核清不得持数据库锁。最终清理发现 pending/running 或待核清即退出事务，锁外继续停止。纯 heartbeat 只更新 E。禁止用等锁前时间、TTL、进程退出或布尔确认放行。

## Graph 与 Cleanup 准入

Graph execute 必须消费 Owner 原 scan 基线和严格影响比对。scan 只读报告，不关闭或取消；execute 取得子 lease 后先关闭精确范围并提交，再锁外取消/等待，最后重新加锁核验后清理。来源公共回执由 Common 只读核绑定，失败保留关闭与未决证据，不自动恢复。

父永久关闭下未领取子项只改公共子状态，不关闭 G、不取消 Graph；父临时失联只等待，不把子项终结。领域清理只删除 Graph-owned PG 状态，不删除业务图、MinIO 材料或公共 execution 历史。`reconcile` 要求 `graph.graph.reconcile`，`reopen` 同时要求 update 与 reconcile，均需当前 version、无活动执行和已核清效果，不接受 force、任意 SQL、上传日志或确认布尔值。无法证明物理目标时返回 409 `graph_physical_target_unverified`。高级恢复当前暂缓，新增 Provider/可信绑定/正向 reopen 需另行评审。
