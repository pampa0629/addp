# ADDP 元数据扫描机制规范

术语以[ADDP 术语表](../concepts/addp术语表.md)、[元数据体系图](../concepts/addp元数据体系图.md)和[任务体系规范](addp任务体系规范.md)为准。格式解析、授权签发和预览由各 Owner 规范负责。

## 1. 核心维度与目标

Meta 扫描只使用四个维度：`trigger_type=manual|scheduled`、`scan_depth=basic|deep`、`scanned_depth=none|basic|deep`、`force=true|false`。`source` 记录可信触发模块，目标统一为 engine、node、item 或完整 locator；不另存 `target_type`。路径和组成引用先解析为 `ScanScope`。

| 目标 | 事实 | 结果边界 |
| --- | --- | --- |
| engine/node | 目录、节点关系和低成本变化 | 不等于内容授权或 deep 完成 |
| item | 单文件、完整 refs 或 whole scope | layout、组成和版本必须一致 |
| ref group | primary、refs、role、required | 只描述完整组成，不由调用方猜格式 |

`catalog_paths` 用 EngineCatalogModelSpec 解释 bucket/prefix/object 或 root/directory/file。`ref_groups` 只接受完整组成；Shapefile、TIFF sidecar 等必须列出全部 required refs。缺失、附加范围、路径冲突或无法核验的来源拒绝。

## 2. ScanTask 与 Execution

`ScanTask` 是未来计划，存于 `meta.scan_tasks`；`TaskExecution` 是一次实际运行，存于 `common.task_executions`。不另建 `scan_task_runs`。任务保存 tenant、engine、结构化 scope、depth、force、enabled、Cron、next_run_at、owner_module/ref 和最近执行摘要。执行保存范围、来源、进度、结果、失败样本和 `source_task_id`。

保存任务不等于立即扫描。新任务默认停用且 Cron 为空；立即执行以 `manual` 创建一次 execution。System 负责引擎身份和生命周期，不因引擎管理权自动授予扫描或数据读取权。关闭定时保留定义和历史，设 `enabled=false` 并清空下次时间；恢复需重新核验权限并显式取消在途执行。

## 3. 选择、授权与调度

生产补扫、人员发起和模块产物扫描使用各自授权入口。创建前必须冻结主体、租户、引擎、范围、depth、force 和来源。Worker 领取时再次核验租约和当前授权。仅 Meta 自己发起且尚未进入扫描的过期 PostgreSQL 基础扫描可在匹配 attempt、无取消且未超上限时原单重新排队，重新 claim 使用新租约；已进入扫描或事实不清的执行必须显式重试。

同 Tenant、Engine、稳定范围只允许一个启用的独立 basic 定时计划。更具体的 node/path 计划在启用时从父计划排除，停用后恢复继承。首期集中计划只开放 PostgreSQL 整引擎，跨深度协调仍受此边界约束。

定时必须采用 DB-driven due claim：`next_run_at <= now()`、事务 claim、`planned_run_at`、唯一 `task_id + planned_run_at`，多实例用行锁或唯一 fire key。Meta 重启只补最近一次 due run，不自动补齐全部历史时间点。

## 4. 去重锁与失败聚合

去重锁按 item、catalog_paths、ref_groups、最后 engine 生成，锁 owner 为 execution。创建失败或回滚立即释放，异常锁按既有 TTL 到期。不同范围不能共用一把锁，Worker 启动不清理其他进程的锁。冲突返回 409 `scan_scope_active`，不创建 execution、不改原锁。

任一请求目标的枚举、读取、解析或持久化失败，当前 execution 为 `failed`，独立目标可继续，已落库事实保留。`failed_target_samples` 最多 20 个，只有安全 target 和 message。批量提交按引擎独立记录 `submission_failures`，不能用一项失败终止其余项。deep 不支持或未取得锁只按明确跳过记录，不伪造成成功。

## 5. 编排事实与扫描深度

Meta 依据 `EngineCatalogModelSpec`、已实现 Provider 组合和自己的 scan strategy 选择 direct-leaf、branch/leaf、object catalog 或 file catalog，不按 `engine_family` 写特例。Kafka 第一版只登记 topic identity 和基础属性，不读消息、不创建 partition item。对象和文件 catalog 可以共用目录主链，但保留各自模型术语。

`scanned_depth` 是唯一已完成深度，`scan_status` 独立表示 pending/running/completed/failed，`scanned_at` 只在成功时更新。失败不提升节点或祖先深度，兄弟独立。空目录也必须收尾。一次性迁移可清理旧 running/failed 与错误开始时间，但保留状态、已完成深度和内容事实。

`force=false` 按目标不存在、显式 force、深度不足、源时间较新或大小变化判断是否扫描，否则跳过。`force=true` 重建本次深度。对象优先 last_modified/data_updated，数据库优先 last_modified，其次 row_count/size；没有低成本事实且已达深度时默认跳过。

## 6. 目标与产物扫描

- engine root 代表引擎范围，node_id 与 item_id 互斥。`item_id` 只刷新当前项及组成，不能自动扩大到父级或全引擎。
- single 读取 primary，multi 读取完整 `attributes.item.refs`，whole 读取整个 scope。目录物理路径不能替代 multi refs，也不能把容器内部 children 当独立 MetaItem。
- Transfer 写后、Kafka/CDC 首次扫描和结构审批补扫均由 Transfer 提交精确 leaf locator。审批补扫必须核审批主体、Common 快照、claim、父 execution 互斥和实际应用的唯一表 leaf，提交成功、claim 接管和扫描完成分别取证。
- Develop、Manager mosaic、Manager 瓦片等产物先证明 Owner 已持久化并形成成功收据，再以直接父 execution、lease、attempt、完整主体和精确内容引用提交 deep+force。缺少回读或父关联不能记成功。

## 7. 资源树与统计

`item_count`、`total_size_bytes` 由 Meta 查询层按当前 tenant/engine、parent_node_id 和未删除 item 聚合，包含节点自身但不把 multi refs、whole fragments、container children 重复计数。未知 size 忽略，零表示没有已知大小，不代表完整扫描。禁止逐入口加减、写回祖先或维护第二份缓存。

TreeNode 只投影真实 MetaNode/MetaItem 身份。Node 用 node_id，DataItem 用 item_id，DataItem 不返回 item_count。展开能力只来自已加载 children 或显式 has_children，不能从数量、对象数或容器 child_count 推断。`row_count` 只表示表记录数，容器内部数量留在 type_info.container。

## 8. Manager 与 API

Manager 浏览已登记事实，不因打开预览触发 deep。node 行内刷新为 basic+force，node 详情为一次覆盖范围的 deep，item 刷新为当前项一条 deep execution。成功后回读同一目标和祖先，选择变化不能覆盖执行范围。用户响应按当前权限裁剪，不能直接暴露存储地址、凭据、内部 locator 或未授权统计。

手动入口为 `POST /api/v1/meta/scan/run/manual`，请求至少提供一种目标选择器，`force` 默认 false，来源由可信入口确定。进度只公开固定安全投影：discovering、identifying、processing、finalizing，以及 files/items/bytes/ranges 的已知计数。当前执行、历史范围和索引清理是三个独立事实，清理 204 才算完成，503 仍为未决。

## 9. 验证与证据

最小验证覆盖 Basic→Deep→Basic、force、重复锁、源变化、权限撤销、失败聚合、Worker 接管、产物来源、树统计、旧状态迁移和清理。格式能力沿[内置格式规范](addp内置数据类型与文件格式规范.md)，授权沿[授权上下文规范](addp授权上下文规范.md)。Hosted 或真实业务未执行时保留未覆盖项。

<a id="本文边界"></a><a id="核心维度"></a><a id="scantask-与-execution-边界"></a><a id="worker-停止与接管"></a><a id="扫描执行的失败聚合"></a><a id="scantask-层级调度关系"></a><a id="定时调度保证"></a><a id="扫描去重锁"></a><a id="扫描编排依据"></a><a id="扫描目标字段"></a><a id="transfer-产物扫描"></a><a id="资源查询与树投影"></a><a id="节点统计的唯一事实来源"></a><a id="资源树投影的身份与展开边界"></a><a id="basic--deep-边界"></a><a id="scanned-depth"></a><a id="覆盖策略"></a><a id="是否需要扫描"></a><a id="扫描目标"></a><a id="已入库-item-的刷新输入"></a><a id="默认组合"></a><a id="manager-边界"></a><a id="api-约束"></a><a id="develop-产物自动扫描来源"></a>

[doc1]: 扫描选择与冻结计划.md#scanselector-与-scanscope
[doc2]: addp任务体系规范.md
[doc3]: 扫描选择与冻结计划.md#已提交成果的冻结与新项证明


<!-- 兼容旧链接：主题已归并到现行规范，保留旧锚点。 -->
<a id="basic-deep-边界"></a>
<a id="basic-扫描"></a>
<a id="dataitem-技术元数据搜索投影"></a>
<a id="deep-扫描"></a>
<a id="enginecatalogentry--enginecatalogfacts-消费规则"></a>
<a id="facts-读取选项与扫描深度"></a>
<a id="geopackage-单文件完整性观察"></a>
<a id="manager-授权范围刷新"></a>
<a id="nfs-断连后的显式重新执行2026-11-14-已确认边界"></a>
<a id="scanselector-与-scanscope"></a>
<a id="元数据身份与授权事实接口"></a>
<a id="冻结扫描计划事实契约"></a>
<a id="对象目录归属不变量"></a>
<a id="已提交成果的冻结与新项证明"></a>
<a id="技术投影的检索消费与覆盖边界"></a>
<a id="授权消费与基础事实刷新"></a>
<a id="授权资源描述契约"></a>
<a id="计划事实与授权裁决"></a>
<a id="计划事实响应与范围"></a>
<a id="计划事实的访问身份与读取"></a>
<a id="计划事实验证与验收边界"></a>
<a id="计划冻结版本与摘要"></a>
<a id="计划执行与任务一致性"></a>
<a id="集中采集实现与验证边界"></a>
<a id="集中采集权限与两种范围语义"></a>
