# ADDP 元数据扫描机制规范

术语以 [ADDP 术语表](../concepts/addp术语表.md)、[ADDP 元数据体系图](../concepts/addp元数据体系图.md) 和 [ADDP 任务体系规范][doc2] 为准。

## 本文边界

本文约定扫描目标（engine、node、item）、选择范围与组成、ScanTask 调度和执行、手动与定时默认值、`force` 覆盖和低成本跳过、完成深度、节点统计与展开。预览 UI、格式解析、授权签发与裁决由各 Owner 负责。

data item 识别规则见 [ADDP 数据项探测器规范](addp数据项探测器规范.md)，attributes 写入规则见 [ADDP 元数据 attributes 规范](addp元数据attributes规范.md)，格式与数据类型能力边界见 [ADDP 数据类型与格式能力规范](addp数据类型与格式能力规范.md)。全平台任务定义、执行记录、TaskProvider、Orchestrator 和 Monitor 的通用约束见 [ADDP 任务体系规范][doc2]。

## 核心维度

Meta 扫描只保留四个核心维度：

| 维度 | 字段 | 取值 | 说明 |
|---|---|---|---|
| 触发方式 | `trigger_type` | `manual` / `scheduled` | 只区分手动和定时。System 立即扫描、Manager 刷新、Meta 前端手动扫描都属于 `manual`。 |
| 请求深度 | `scan_depth` | `basic` / `deep` | 本次扫描要达到的深度。 |
| 已扫深度 | `scanned_depth` | `none` / `basic` / `deep` | 当前 node / item 已经达到的扫描深度。 |
| 是否强制 | `force` | `true` / `false` | 是否不管已有元数据和时间戳都重新扫描。 |

执行的 `source` 只记录触发模块（如 meta、manager、system、transfer、asset、orchestrator、develop、graph），供审计和排查；定时由 `trigger_type=scheduled` 表达。身份目标为 engine、node、item。路径和内容引用组是[选择器][doc1]，统一解析为 ScanScope；locator 已表达目标，无需 `target_type`。

## ScanSelector 与 ScanScope

建立任务前核对选择范围、操作身份和冻结事实。生产补扫与人员发起使用各自的授权入口。

<a id="manager-授权范围刷新"></a><a id="nfs-断连后的显式重新执行2026-11-14-已确认边界"></a><a id="集中采集权限与两种范围语义"></a><a id="集中采集实现与验证边界"></a><a id="冻结扫描计划事实契约"></a><a id="计划事实的访问身份与读取"></a><a id="计划事实响应与范围"></a><a id="计划冻结版本与摘要"></a><a id="计划执行与任务一致性"></a><a id="已提交成果的冻结与新项证明"></a><a id="计划事实与授权裁决"></a><a id="计划事实验证与验收边界"></a><a id="对象目录归属不变量"></a>[扫描选择与冻结计划](扫描选择与冻结计划.md)

## ScanTask 与 Execution 边界

Meta 工作区的 PG 整引擎 basic 任务显式保存 `scope.type=engine`，不冻结当前 schema 清单。新定义默认停定时且 Cron 为空，保存仅创建定义，随后使用该 ScanTask 的 trigger 入口或显式开启定时。人员操作按集中采集权限核验，流程无需逐任务提交 System 审批。Worker 拒绝不匹配的执行。[集中采集资格与取消](扫描选择与冻结计划.md#集中采集权限与两种范围语义) · [PG deep 与验收](addp授权上下文规范.md#九实施范围与验证)。

关闭定时的 Meta 自主管理任务仍可手动触发。Console 注册页的 engine-bound 任务按下文 PG／其他引擎的关闭规则处理。

Meta 扫描必须区分任务定义和执行记录：

| 对象 | 归属 | 含义 | 目标存储 |
|---|---|---|---|
| `ScanTask` | Meta | “未来应该按什么计划扫描什么范围”的定义态。 | `meta.scan_tasks` |
| `TaskExecution` | Common | “某一次扫描实际执行了什么、进度如何、结果如何”的运行态。 | `common.task_executions` |

执行历史只写 `common.task_executions`，不另建 `scan_task_runs`。有任务定义时 `source_task_id` 指向 `ScanTask.id`。公共表迁移将历史 schedule、api、orchestrator、retry 等触发值归入 manual／scheduled，无法追溯的来源按 module 回填。

ScanTask 保存以下定义与最近执行摘要：

| 用途 | 字段 |
| --- | --- |
| 范围与策略 | `tenant_id`、`engine_id`、结构化 `scope`、`scan_depth`、`force` |
| 调度 | `enabled`、`schedule`（Cron，空表示未配置）、`next_run_at` |
| 最近执行 | `last_run_at`、`last_execution_id`、`last_execution_status` |
| 绑定归属 | `owner_module` 是领域对象所属模块，如 system、meta；`owner_ref` 是该模块内的稳定引用，如 `engine:{engine_id}`。本次执行的触发模块另记 `source`。 |

**注册与定时策略。** System 保存引擎身份、连接、能力、租户和生命周期。引擎登记权限不包含扫描权限。仅能维护引擎时，页面提示另由具备对应权限和管理范围的人员采集，不读取、修改计划或触发扫描。编辑时读取计划失败也只保存引擎。

具备计划维护权限时，System iframe 经 `postMessage` 把策略交给 Console，由 Console 凭 engine_id 调用 Meta。编辑需要读取计划，维护需要更新权限，非 PG 关闭计划还需要删除权限。只有具备执行权限时才提供立即扫描，默认执行一次 basic，`trigger_type=manual`、`source=console`。Console 的整引擎扫描仍逐次核验当前人员资格和引擎管理范围。定时与立即扫描独立，新注册默认不开定时，PG 新定时计划使用 basic。

绑定任务以 `owner_module=system`、`owner_ref=engine:{engine_id}` 标识引擎。Meta 自身定时触发时，execution 的 module/source 均为 meta，task_type=scan，trigger_type=scheduled，source_task_id 指向 ScanTask.id。关闭 PG 定时保留配置和历史，设 `enabled=false` 并清空下次时间；无任务时不新建。恢复时重新核验当前权限与引擎管理范围，停止在途执行须显式取消。其他引擎沿原规则删除绑定任务。

新注册 PG 引擎向真实注册人的原租户成员关系建立持续有效、可撤销的初始管理范围；扫描功能不授予数据读取权。见[接入阶段与 Catalog 独立性](addp授权上下文规范.md#552-接入阶段与-catalog-独立性)。System 生命周期事件不携带扫描策略；Meta 可据此清缓存、维护 root、清理被删引擎的元数据与绑定任务，不向 System 回查 `scan_config`。

### 扫描执行的失败聚合

任一已请求 path、namespace、branch 或 item 的枚举、读取、解析或持久化失败，整次 execution 记 `failed`。其他独立目标可继续，已落库的 node、item 和 field 保留。公共状态沿用 pending／running／success／failed／timeout／cancelled。可选 deep facts 明确不受支持、重复扫描未取得去重锁，均按跳过处理。

失败时 `metadata` 仍记录 `catalog_nodes_scanned`、`items_scanned`、`fields_scanned` 和可用 extraction 计数。`error_details.failed_targets_count` 记录总数；`failed_target_samples` 最多 20 个，每项仅含安全的 target、message。

“一键补扫未扫描引擎”按引擎分别提交。提交失败写入 `submission_failures`（引擎 ID、名称、原因），继续其余引擎；`runs` 只含已提交项。页面逐项等待终态，查询或扫描失败均不能中止其他项，最终分别汇总成功、失败及各引擎的提交错误或失败样本。

## ScanTask 层级调度关系

调度属于 ScanTask。engine 级计划覆盖尚未启用独立调度的范围；node 或 `catalog_paths` 计划独立存在，同类采集职责下，更具体的启用计划从父计划中排除。删除或停用子计划后，该范围重新继承父计划。`enabled=false` 或空 schedule 均不表示排除父级调度；“既不单独调度也不继承”尚无显式语义。

同 Tenant、Engine、稳定范围只允许一个启用的独立 basic 定时计划，创建人、账号、部门或项目组不参与唯一性判定。不同深度按采集职责判断，deep 增强不能替代 basic 发现；父计划须能发现新增节点。首期集中计划只开放 PG 整引擎，节点独立采集及跨深度协调仍受此边界约束。

## 定时调度保证

Meta 定时调度目标上应使用 DB-driven due task claim，不应只依赖进程内 Cron 注册。

目标流程：

```mermaid
sequenceDiagram
    participant Tick as Meta Scheduler Tick
    participant Task as meta.scan_tasks
    participant Exec as common.task_executions
    participant Queue as Execution Queue
    participant Worker as Meta Worker

    Tick->>Task: select enabled tasks where next_run_at <= now
    Task-->>Tick: due tasks
    Tick->>Task: transaction claim planned run
    Tick->>Exec: create scheduled execution
    Tick->>Task: advance next_run_at
    Tick->>Queue: enqueue execution_id
    Worker->>Exec: update running / progress / result
    Worker->>Task: backfill last execution summary
```

调度保证：

1. Meta 重启后，必须能通过 `next_run_at <= now()` 找回应该触发的任务。
2. 多实例部署时，必须通过数据库行锁、唯一 fire key 或分布式锁避免同一个 planned run 重复创建 execution。
3. scheduled execution 应记录 `planned_run_at`，表示本次执行对应的计划触发时间。
4. 同一个 `task_id + planned_run_at` 只能创建一条有效 execution。
5. 默认只补最近一次 due run，避免 Meta 长时间停机后集中创建大量历史执行；如需补跑多个错过时间点，应另行定义补跑策略。

## 扫描去重锁

短时去重锁按精确范围生成，优先 item_id、catalog_paths 或 ref_groups，最后才用 engine，不让不同范围共用一把锁。

- 原子取锁，以 execution_id 为 owner，释放核 owner。创建失败或事务回滚立即释放，不等 TTL。
- namespace／branch／bucket 短锁可复用 primitive，独立于 execution 锁。
- 手动扫描或刷新冲突返回本地化 `409 scan_scope_active`，不创建 execution、释放原锁或改其状态。前端提示该范围正在扫描，保留进度。

## 扫描编排依据

Meta 的扫描编排必须分开回答三类问题：

| 问题 | 事实源 |
|---|---|
| 目录层级如何组织、各层叫什么、哪一层是 leaf | `EngineCatalogModelSpec` |
| 能否列目录、描述 Engine Catalog facts、采样字段、读取内容 | 已实现的 provider 组合 |
| Meta 需要怎样执行和落库 | Meta 自己的 scan strategy |

`engine_family` 只保留粗分类意义，不能单独决定扫描流程。Meta 可以因为执行语义不同而保留多种 strategy，例如：

- direct leaf 型：root 下只有一层业务 leaf，直接把 leaf 投影为 item，例如 Kafka 的 `service -> topic`。
- branch/leaf 型：动态 schema、图等先扫描 root 下业务 branch，再扫描 leaf。
- object catalog 型：对象存储按 bucket / prefix / object 模型扫描，可做复合对象聚合。
- file catalog 型：文件系统按 root / directory / file 模型扫描，可做复合文件聚合。

按 Engine Catalog model 与 Provider 真实差异选策略，新增引擎优先复用现有策略；engine_family 只作分类。

`direct_leaves` 的选择条件固定为：`EngineCatalogModelSpec.Levels` 只有一个业务层，且该层 `role=leaf`。Meta 通过 `EngineCatalogProvider.ListChildren(root)` 枚举 leaf，直接挂到结构 root 下；不得按 `engine_type` 写特例，也不得为 leaf 创建额外 branch node。Kafka 第一版按该策略扫描 topic，只落 item identity 和规范要求的基础 item attributes，不读取消息、不推断 schema、不创建 partition node/item。

对象存储 Engine Catalog 与文件系统 Engine Catalog 可以共用 Meta 内容目录扫描主链路，但不得抹平两者的 Engine Catalog model 术语：

- object catalog：`service -> bucket -> prefix? -> object`
- file catalog：`root -> directory? -> file`

object／file adapter 只处理路径、父节点计划、存储事实和 leaf 术语差异。清单、refs、detector、deep 增强、hash、抽取、索引和落库共享主链，single／multi／whole 只按识别结果及归属计划分派。

## 扫描目标字段

| 输入 | 使用时机 | 范围边界 |
| --- | --- | --- |
| `catalog_paths` | 从一个或多个引擎目录坐标开始枚举，如 `["bucket/path"]`。API、任务参数、前端与跨模块 client 共用此字段。 | 按该 Engine 的 `EngineCatalogModelSpec` 解释：S3／MinIO 为 bucket → prefix → object，NFS 为 root → directory → file。目录坐标不能用于声明同一数据项的组成。 |
| `ref_groups` | 已知本次产物完整组成。每组 `primary` 指定主 content，`refs[]` 列出所有可见成员及其 `path`、`role`、`required`。 | Meta 转成引擎 content ref 或 `plugin.EngineCatalogPath` 后交 detector。角色与必需性只描述组内约束，调用方不判数据项类型，也不额外提交父目录。 |

例如，Transfer 实际写出 Shapefile 三个文件时，主路径取 `bucket/path/roads.shp`，refs 显式列出 .shp（main）、.shx 和 .dbf（sidecar），三项均标记 required。单个已解析 file/object 叶子须保留其存储事实，见[ScanSelector 与 ScanScope][doc1]。

### Transfer 产物扫描

下表三类入口均使用 Meta 手动扫描接口，固定 `source=transfer`、`trigger_type=manual`、`scan_depth=deep`、`force=true`。Transfer 自身定时触发不改变子扫描的触发方式。另有成功产出回执的首次新项先走[精确 basic 识别][doc3]。

| 入口 | 可信来源与唯一目标 |
| --- | --- |
| bounded 写后（含自有定时） | 同租户 running sync、直接父 execution 和已持久化实际输出；原生表用完整 `type=table` locator，文件用本次输出的内容引用。 |
| Kafka／数据库 CDC 首次扫描 | Transfer 在有效 runtime lease 内完成并保存目标结构准备事实，提交该次执行的目标表 locator。Meta 不跨读 Transfer 私表。 |
| 结构审批补扫 | 只接受本次审批实际应用的唯一 table leaf。按[结构审批补扫来源](tasks/生产来源与产物扫描.md#transfer-结构审批补扫来源)核验审批主体、`schema_change_source`、Common 快照、claim 及与父 execution 的互斥。专业读取需 Meta Permission 和本次审批人的一次性执行归属。 |

目标父坐标为 schema／database 时须结合真实表名构造叶子，保留表名及命名空间中的点号。拒绝缺失引用、附加范围、不完整目标或无法核验的来源；Transfer 保存明确的失败反馈。验收须回读目标、兄弟项及祖先：只更新目标，建结构父链不算完成父扫描。claim 接管、提交成功和扫描完成各自取证。父执行与定时授权见[任务体系规范][doc2]。

## 资源查询与树投影

本节定义已登记元数据的聚合与身份投影，不以扫描深度决定结果可见性。返回用户前仍须按[元数据查看与数据读取](addp授权上下文规范.md#5511-元数据查看与数据读取)裁剪可见范围和统计字段，不能将底层聚合直接作为用户响应；机器事实入口沿各自契约。当前实现、未完成消费端和验收范围见[Meta 用户资源树可见性](../../meta/CLAUDE.md#用户资源树可见性)。

### 节点统计的唯一事实来源

- 节点 API 的 `item_count`、`total_size_bytes` 是 Meta 查询层的派生结果，不是 `meta_node` 存储字段，也不是上次扫描快照。所有树、详情、子节点和祖先链入口共用 repository 的批量子树聚合。
- 子树按当前 `parent_node_id` 关系确定，包含节点自身，限定相同 tenant、engine，并排除已删除节点及其不可达后代。只统计这些节点下未删除的 `meta_item`；每个逻辑 DataItem 计一次，multi/whole 的 content refs 和容器内部 children 不单独计数。
- `total_size_bytes` 汇总已登记 item 的 `size_bytes`，忽略未知值；没有已知大小时返回 0。这是已知大小合计，不声称大小信息完整，也不访问源引擎补全。
- 上传、覆盖、删除、归属修正只改变节点和 item 事实；查询自然反映最新已提交记录。不得逐入口加减计数、写回祖先统计或维护另一份统计缓存。API 保持现有字段和路由，不增加兼容字段。
目录聚合取当前已提交事实，范围扫描状态另按[Scanned Depth](#scanned-depth)。Manager 等 Meta 同步成功再回读；文件上传成功仍须等待登记。

### 资源树投影的身份与展开边界

- `TreeNode` 仅为统一展示结构。Common 分别将真实 MetaNode、MetaItem 直接投影为树分支和数据项，按真实父节点关系关联；禁止为 MetaItem 创建虚拟 MetaNode、偏移 ID 或通过 attributes 注入身份后再转换。
- Node 使用真实 `node_id`，DataItem 使用真实 `item_id`；locator 与响应身份必须一致，DataItem 不携带冒充自身身份的 `node_id`。whole DataItem 与同路径目录折叠展示时，保留 DataItem 身份，不暴露内部原生碎片。
- `item_count` 仅属于 Node 聚合。DataItem 的树、祖先链、搜索及扫描目录前端适配均不得返回或补造该字段，包括 0 或 1。用户可见性投影中，DataItem 对祖先计数贡献 1 仅是聚合算法内部值，不能写回叶子响应。
- 展开能力只来自已加载的直接 `children` 或查询层显式 `has_children` / 树字段 `hasChildren`；DataItem 是资源树叶子。不得从 `item_count`、记录数、存储对象数或容器内部结构数量推断展开能力，也不得保留数量兜底。
- 表记录数使用 `row_count`；容器内部结构数量使用 `type_info.container.child_count` / `resource_count`。容器内容不转换为独立 MetaItem 或资源树分支。

## Basic / Deep 边界

按 Basic／Deep 区分目录事实和内容增强，授权描述与技术投影分别消费。

<a id="enginecatalogentry--enginecatalogfacts-消费规则"></a><a id="facts-读取选项与扫描深度"></a><a id="basic-扫描"></a><a id="授权消费与基础事实刷新"></a><a id="授权资源描述契约"></a><a id="geopackage-单文件完整性观察"></a><a id="元数据身份与授权事实接口"></a><a id="deep-扫描"></a><a id="dataitem-技术元数据搜索投影"></a><a id="技术投影的检索消费与覆盖边界"></a>[扫描深度与授权事实](扫描深度与授权事实.md)

## Scanned Depth

上层只用 `scanned_depth` 判断已完成深度，`meta_item` 按项、`meta_node` 按范围记录。`scan_status` 单独表示 pending、running、completed 或 failed。

`scanned_at` 只在成功完成后更新，尚无成功时为空。失败、取消和执行起止写执行记录；无需按深度拆时间字段。

node 的状态属于最近一次覆盖该范围的执行。失败阻止本节点及同次覆盖的祖先成功或提升深度，兄弟范围独立。归属按完整路径，禁止用截断报告。空目录须收尾；单项／ref_groups 不更新父状态。

一次性迁移清空旧 running／failed node 混用开始时间的 `scanned_at`，保留状态、已完成深度和内容事实，后续成功重建时间。

成功后 item 按本次深度登记。同格式、同布局的 Basic 只合并目录事实，保留 deep 类型、深度与增强事实。重识别改变布局时按实际深度登记。single → multi 保留 primary 身份，whole 按根定身份。

## 覆盖策略

`force=false` 为默认值，按[是否需要扫描](#是否需要扫描)判断深度与新鲜度；`force=true` 重建本次深度对应的元数据。解析器升级或规范调整后的重建沿此入口，不增设 `refresh_policy`、`if_stale` 或 provider version 策略。

## 是否需要扫描

按顺序判断：目标不存在、显式 force、尚未达到所需深度（basic 时 none／空，deep 时非 deep）、源数据时间晚于最近成功的 `scanned_at`、或源大小变化，均须扫描；其余跳过。

| 来源 | 低成本变更依据 |
| --- | --- |
| 对象／文件 | 优先比较 catalog 的 `last_modified_at`／`data_updated_at`，缺时间可比较 size；ETag 可增强判断，无强依赖。 |
| 数据库 | 优先比较表 `last_modified`，否则用可得 row_count／size 辅助。没有低成本事实时，已有且已达深度的目标默认跳过，需重建可显式 force。 |

## 扫描目标

engine 从显性结构 root 开始；node 从选中的 `meta_node` 开始。root node 与 engine 范围相同，其 ResourceLocator 的 path 为空，保留 `type`、`node_id`，不能把展示名作路径。item 只刷新该数据项及其组成。

可直接提交 `engine_id`、`node_id`、`item_id`，也可通过 `targets` 提交完整 locator，如 `addp://engine/1/path/addp/shp/farmland.shp?type=object&item_id=100`。`type` 表示 catalog 术语，`node_id` 与 `item_id` 互斥，无需额外 `target_type`。路径与组成见[扫描目标字段](#扫描目标字段)，解析与拒绝规则见[ScanSelector 与 ScanScope][doc1]。

### 已入库 item 的刷新输入

CSV／TSV 单项仅在 `single + table + deep` 接受 `encoding`（utf-8、gbk、gb18030、utf-16le、utf-16be）与可选布尔 `has_header`。可分别提交；false 表示首条是数据。省略时单项和目录重扫复用已提交设置，无事实时表头默认 true。请求随 manual execution 冻结，Worker 用共享 reader，BOM 优先。解析并成功持久化后原子替换实际编码、`type_info.table.native.has_header`、结构和索引；失败保留旧摘要。Manager 刷新后回读同一事实，预览共用该事实。

选项／范围非法返回 `400/scan_delimited_options_invalid`；JSON 解码失败沿用 Meta `scan_request_invalid`／Manager `invalid_params`，不回显输入或原错误。

已入库 item 按下表还原输入，禁止枚举兄弟以改边界。统一扫描入口按本次深度执行，直接单项刷新申请 deep；已知文件 basic 复用已登记组成和唯一 processor，不重新探测、提取正文或计算 hash。边界重识别须扫描必要目录或提交完整 refs。

刷新输入规则：

| item layout | refresh 输入 |
|---|---|
| `single` | primary content。优先使用 `attributes.storage.physical_path`，没有时使用 `meta_item.full_name`。 |
| `multi` | 完整 related refs。必须使用 `attributes.item.refs` 中的所有 content path 作为 provider 读取输入；`meta_item.full_name` 只是 primary content，不能替代 refs 集合。 |
| `whole` | whole scope 根范围。优先使用 `attributes.storage.physical_path` 或 `meta_item.full_name`。 |

Meta deep 刷新、Manager item 刷新、Transfer 等模块的内容读取计划共用上表。item refresh 更新 attributes、字段、format info、access index 及横切能力；layout、refs 或 full_name 有误时，须显式从 node 重扫，由 detector 重识别身份。

目录 force 成功识别并提交后，按本节点已识别全名软删缺失直接项。同路径重新出现按原指纹恢复。[血缘失效与历史保留](addp数据血缘能力规范.md#33-当前投影的写入语义)。

递归 force 另按同租户、同引擎持久父子关系，事务内软删已消失、已变为文件或已忽略的子树节点及数据项。非递归仅对账直接项；目录重新出现时恢复原身份。

multi 的 `storage.physical_path` 即使指向目录，也不能替代完整 refs 或作为普通文件读取。

## 默认组合

以下为实际创建扫描执行的入口。浏览已登记资源的行为见[Manager 边界](#manager-边界)。

| 场景 | trigger_type | scan_depth | force |
|---|---|---|---|
| System 新建引擎后立即扫描 | `manual` | `basic` | `false` |
| System 定时扫描 | `scheduled` | `deep` | `false` |
| Meta 前端手动扫描 | `manual` | 用户选择，默认 `basic` | 用户选择；已扫描范围重新扫描默认 `true`，首次扫描默认 `false` |
| Meta 前端定时扫描 | `scheduled` | 用户选择，默认 `deep` | 默认 `false` |
| Manager node 行内刷新 | `manual` | `basic` | `true` |
| Manager node 详情深度扫描 | `manual` | `deep` | `true` |
| Manager item 刷新 | `manual` | `deep` | `true` |
| Transfer 写后、持续同步首次扫描、结构审批补扫 | `manual` | `deep` | `true` |
| 已提交成果的首次新项识别 | `manual` | `basic` | `true` |

扫描／重新扫描先显示引擎、精确目标、深度及 force。单项用共享选择器原样提交完整 `targets` locator，顶层／批量用 `catalog_paths`；不得扩大为父级。提交走同一 manual execution，不创建调度任务。

手动选择从实时 Engine Catalog 读取，包括尚未入库的目录或叶子。提交目标自身的类型化 locator，不伪造 Meta ID。浏览不触发读取内容、扫描或授权；解析和选取失败不回退到父级。

手动默认 basic。组成授权所需的完成条件见[元数据身份与授权事实接口](扫描深度与授权事实.md#元数据身份与授权事实接口)。

两类产物入口的来源、权限与完成判据分别见[Transfer 产物扫描](#transfer-产物扫描)与[已提交成果的冻结与新项证明][doc3]。

## Manager 边界

Manager 按已登记 `scanned_depth` 和格式对应的读取契约展示预览。只有 basic 元数据或缺少索引时，按格式展示可读材料或提示用户显式刷新；已索引源发生变化时须待刷新后重读。打开预览不发起 deep execution。Manager 不用 `attributes.capabilities.extraction.metadata_extracted`、`format_info`、`type_info` 或 `access_index` 的个别字段推断 deep 成功。可选事实是否支持或因成本跳过由 Meta 与 Provider 决定。

节点详情通过 `POST /api/v1/meta/scan/run/manual` 提交当前 node 的完整 locator，如 `addp://engine/1/path/public?type=schema&node_id=100`，来源为 `manager`。深度与强制选项见[默认组合](#默认组合)。只有 root 的结构范围等同整引擎，实际可读范围仍按[Manager 授权范围刷新](扫描选择与冻结计划.md#manager-授权范围刷新)核验。
行内与详情刷新共用等待流程：提交冲突与执行失败分开反馈，成功后回读本次目标节点及祖先。当前选择变化不改执行范围，回读不得覆盖新选择。[Manager 交互规范](../../manager/docs/数据预览与资源树实现规范.md)。

文件范围观测只公开固定 `ScanExecutionResponse.scan_progress`。阶段为 discovering、identifying、processing、finalizing，操作为 listing、identifying、enriching、hashing、extracting、saving、indexing，以及下述 cleaning_index。路径仅为引擎内相对路径，不含挂载、连接或 locator query。

范围内按 fingerprint 去重。非 whole 项归主文件实际父目录，祖先发现转交该目录；已认领组件不登记为 single。Force 回收只作用于当前范围。

旧组件在原持久化事务内按精确 ID 分批删。提交后用 `DELETE /api/v1/manager/runtime/content-documents`，固定 `engine_id`，重复 `document_id` 传 1–100 个指纹，不混用 schema、bucket、path_prefix 或 data_item_type。Manager 检查重复、空白、长度及控制字符，按原有投递确认外部终态。204 才算完成，503 保留未决，Meta 不自动重试。

`cleaning_index` 用 `index_cleanup_total`、`index_cleanup_completed`、`index_cleanup_failed` 统计指纹，应逐批检查取消并更新。完成须有成功回执；未确认批次不证明任务取消，也不改变数据项扫描结果。

- `files_discovered`、`directories_discovered` 为去噪后的物理条目数，目录含起点。枚举、组合与计数共用一次清单，`files_total_known` 在清单完整后置真。
- `items_planned` 为实际计划处理的逻辑项。仅识别完整且无清单／识别错误时 `items_total_known=true`。`items_completed = items_succeeded + items_failed`，未变化项算已处理；尚未处理不算成功。`metadata.items_scanned` 同样按逻辑项，例如 TIFF 单文件加 TIFF＋MSK 共三个文件、两个项。
- `current_bytes_read`／`current_bytes_total` 只描述当前文件指纹读取，切操作清零；读取中持续更新并检查取消。
- `current_range_bytes_read`／`current_ranges_read` 只计当前项属性提取的实际 Range 返回字节与有数据的流，每流计一次、重读按实际 I/O，空流、EOF、心跳不递增。切换操作或数据项归零，各次范围打开及读取前检查取消。
- `last_progress_at` 只随阶段、操作、清单、计数或字节推进，不随租约心跳。前端区分耗时与无新进展，后者不判失败。
- 总量未知用不定进度；已知时比例只按逻辑项，成功前不显示 100%。终态保留快照，回读独立显示收尾状态。
- 当前执行、历史范围状态和索引投递各用自己的事实。[Scanned Depth](#scanned-depth) · [技术投影交付](扫描深度与授权事实.md#dataitem-技术元数据搜索投影)。

| 用户操作 | 扫描与回读 |
| --- | --- |
| node 行内刷新 | 异步 basic 重新枚举授权范围，发现 node／item；不开文件或对象做内容增强。 |
| node 详情深度扫描 | 一次 deep 扫描覆盖获准的本节点及下级，补齐各 item；不逐项派发。 |
| item 刷新 | 仅为当前已知项创建一条 deep execution。前台等待成功后回读元数据及预览，无后端同步扫描入口。 |

目标按选中对象解释：engine root 对应引擎范围，schema／database／bucket／prefix／root／dir 对应 node，table／collection／graph／object／file 对应 item。不得默认扩大为全引擎。Meta 按[已入库 item 的刷新输入](#已入库-item-的刷新输入)还原 single、multi 或 whole；只读 Shapefile 主文件会丢失组件字段或空间信息。

正文提取、content hash 和 access index 由 Meta deep scan 与 Provider 生成。basic 或未变化跳过时也可从已登记事实提交无值技术投影。Manager 不旁读源内容补写局部 attributes；搜索索引仅经 Manager 正式内容接口写入。

## API 约束

一次性手动扫描使用 `POST /scan/run/manual` 创建 execution，再通过任务监控查询进度与结果。请求至少提供[一种目标选择器][doc1]，各目标的形状与组合约束见[扫描目标字段](#扫描目标字段)。例如按已知数据项显式重建：

```json
{"item_id": 100, "scan_depth": "deep", "force": true, "trigger_type": "manual", "source": "meta"}
```

`scan_depth` 只接受 basic／deep，`force` 默认 false；`trigger_type` 在新执行与公共表均限 manual／scheduled。来源模块由可信入口确定；普通入口省略时按入口填充，受保护的服务提交须提供可核验的生产来源。不保留 full／shallow 或同步执行路径。

### Develop 产物自动扫描来源
扫描提交仅登记 execution。产物先确认 Owner 已持久化并形成成功收据，再按精确范围等待扫描终态、回读目标及需要的父执行关联。失败或缺回读证明分别按生产方规则处理。[生产来源与产物扫描](tasks/生产来源与产物扫描.md)。

Develop 使用原手动入口提交持久成果与 `parent_execution_id`。Meta 核验专用 Develop 服务身份、同租户 running workflow 和精确产物，在创建事务中继承发起主体。仅扫描完整叶子与明确内容引用，不创建 ScanTask、不继承数据授权或放宽一次性执行读取。见[Develop 产物自动扫描的执行归属](tasks/生产来源与产物扫描.md#develop-产物自动扫描的执行归属)。

其他生产来源沿各自契约：

- [Manager 栅格 mosaic](tasks/生产来源与产物扫描.md#manager-栅格-mosaic-产物自动扫描的执行归属)只接受 addp-manager，在创建事务核对直接父 UUID、lease、完整主体和本 attempt 持久化的唯一 dataset 目录，执行 deep + force。收尾时在当前扫描 lease 事务核对本次精确目录形成的 `raster_mosaic + whole`、deep 及扫描时间不早于本次开始，再用 Meta 树转换器生成身份 locator；缺失则不记成功。仅 Manager 能按有效父执行与持久关联回读专用回执。用户专业读取另需 Meta Permission 和本人归属。
- Manager 矢量瓦片集沿[生产执行与后台扫描的来源](tasks/生产来源与产物扫描.md#生产执行与后台扫描的来源)，按 `source=manager`、直接父 UUID、当前 lease／attempt 与实际 PMTiles 路径核对精确内容引用，无 mosaic whole 回执。
- Transfer 写后、首次扫描和审批补扫的来源、claim、拒绝及回读要求集中在[Transfer 产物扫描](#transfer-产物扫描)。

[doc1]: 扫描选择与冻结计划.md#scanselector-与-scanscope
[doc2]: addp任务体系规范.md
[doc3]: 扫描选择与冻结计划.md#已提交成果的冻结与新项证明
