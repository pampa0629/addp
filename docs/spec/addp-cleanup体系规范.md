# ADDP Cleanup（资源回收）体系规范

本文规定系统级资源回收的归属、执行协议和验收边界。System 通过[持久队列与完成回执](#持久队列与完成回执)协调；Graph 构建的取消和核清遵循[Graph 构建契约](tasks/模块任务契约.md#graph-构建任务)。

| 阅读目的 | 正文入口 |
| --- | --- |
| 核对 Owner 归属 | [职责边界](#三职责边界) |
| 确定参与范围与执行条件 | [请求语义](#五请求语义)、[executor 参与范围](#executor-参与范围)、[scan 与 execute](#六scan-与-execute)、[清理模式](#七清理模式) |
| 区分结果、状态与界面 | [结果模型](#八结果模型)、[状态判定](#状态与通过判定)、[System 页面与 API](#system-页面与任务-api)、[Monitor](#1-monitor) |
| 核对删除及历史保留 | [Engine 删除工作流](#engine-删除工作流)、[审计](#2-审计)、[协调状态与历史保留](#3-协调状态与历史保留) |
| 确认验收与进展 | [运行态验收](#十三运行态验收)、[迁移状态](#十四迁移状态)、[已确认决策](#十五已确认决策) |

## 一、定位

Cleanup 处理 Engine、Tenant、数据项或来源变化后留下的事实、产物、任务绑定和缓存。System 冻结影响与确认，Owner 决定并报告本域的删除、跳过或失败。对象、状态和物理效果按[职责边界](#三职责边界)及[清理模式](#七清理模式)处理。

Model LogicalTable 的正式物化目标走独立退役命令：精确确认当前设计目标、验证 Model ownership marker、锁当前逻辑表版本、非级联删除。命令不接任意 SQL、不登记 TaskProvider，也不由 Engine 或 Tenant Cleanup 代办。[与任务体系的关系](#十一与任务体系的关系)。

## 二、核心术语

| 术语 | 定义 |
| --- | --- |
| cleanup coordinator | System 受理、预建父子请求，汇总回执及审计。 |
| cleanup executor | Owner 的执行方，评估、回收并报告本域资源。 |
| owner module | 资源、状态或产物的拥有模块。cleanup 责任跟随 owner module，不跟随触发事件来源。 |
| cleanup request | System 持久受理的中性身份、范围、动作及确认，字段见[请求语义](#五请求语义)。 |
| cleanup result | Owner 保存的执行结果，包含标准状态与专业统计。 |
| logical cleanup | 逻辑清理。把事实、产物状态或任务定义从活跃路径移除，或标记为 `deleted`、`missing_source`、`outdated`、`disabled` 等。 |
| physical cleanup | 物理清理。删除实际存储资源，例如对象存储 key、PG 派生对象、向量行、缓存 key、临时文件。 |
| artifact state | 派生产物当前状态对象，例如瓦片缓存结果、embedding result、矢量物化视图结果。不是执行记录。 |
| physical artifact | 可删除的物理资源，例如对象存储 key、PG 派生对象、向量行、缓存 key。 |
| lifecycle event | 中性的生命周期事件，例如 engine deleted、tenant deleted、item deleted。各模块独立消费并处理 owner 范围内资源。 |

## 三、职责边界

### 1. System

System 提供 Console／Admin UI，核操作者及 Tenant，按[持久协议](#持久队列与完成回执)冻结请求、协调并展示安全回执，按[审计](#2-审计)记录。GET 只读。

### 2. common

Common 提供闭合请求／回执、模块和状态枚举及可组合进 Owner 事务的 execution／lease 原语。

### 3. Meta

Meta 治理 `meta.meta_node`、`meta.meta_item`、本域 PG 投影、扫描任务、锁及执行残留。无效 Engine 指已删除、已禁用或 active 但失去 storage。scan 取事实引用与任务绑定并集，涵盖只剩任务的目标；不因 `owner_module`／`owner_ref` 排除强绑定用户或自动任务。派生预览、瓦片、向量、索引及其物理路径归 Manager，System 审计独立保留。

### 4. Manager

Manager 治理本域派生产物及缓存，包括：

- `manager.preview_state`、`manager.vector_materialized_view` 及自身登记的 3857 优化目标。
- `manager.vector_tile_cache`、关联任务及 `manager.task_resource_bindings`、`storage_ref` 对象和 manifest、运行时瓦片缓存。
- `manager.embeddings`、`manager.embedding_tasks`、向量化结果及已登记的 COG、3D Tiles、GLB、KSplat、COPC、PPTX/PDF 等快显。预览缓存、缩略图及抽取缓存亦归 Manager。
- `manager.task_definitions` 中 Manager TaskProvider 的全部类型。注册表与 TaskProvider 一一对应，新增漏登记由一致性门禁阻断。

**搜索索引。** Manager 独占失效 Engine 搜索投影，含 Meta 已无记录的残留。scan 核完整 Tenant 索引身份及出口代次，截页、未决写入、失联或生命周期不明阻断。execute 比[原 scan 基线](#owner-原-scan-基线与严格影响比对)，复核[原用户效果授权](#cleanup执行授权)；未知效果不重发。

引擎只查脱敏 `GET /api/v1/system/runtime/engine-descriptors/{id}`，凭固定 Tenant Token 和 `system.engine_descriptor.read` 核 System 可见性及返回 ID。只有精确 GET 404 证明缺失。列表遗漏、403、409 及故障均不足，未知能力阻断，deleting／deleted 不给连接。来源核验记 `manager_cleanup_engine_facts`，库存及代次记 `manager_cleanup_inventory`，两者不授予效果。

手动 execute 引用的 scan 含 Meta 时须显式含 Manager，缺失返回 `409/cleanup_manager_scope_required`，须重新评估 Meta＋Manager。Meta-only scan 仍可用；Engine 删除用完整必选集合。配对后仍核 Manager 候选与效果。

**任务绑定。** 查 source 和 target 任一失效的 Engine、ResourceLocator、item ID 或 fingerprint，手动 scan 含已启用和已禁用孤儿。逻辑清理禁用并记 `binding_status=missing`、`binding_issue`；非生命周期手动物理清理可删同批定义。Engine 两种模式均保留定义、禁用并记 `missing_engine`，允许显式重绑或删除。来源状态不写 `last_execution_status`，原最近执行摘要保留。

瓦片删除只按 `manager.vector_tile_cache.storage_ref` 定位单个 PMTiles 对象。禁止从 Meta attributes 或固定 MinIO prefix 推测位置。源数据、源业务表及原有索引、Meta facts、System 引擎配置、自动识别的外部 3857 视图／表／索引均排除。

**效果与围栏。** 原 scan 绑定 Tenant、User、索引身份与候选摘要，execute 拒绝目标、版本或出口漂移。任务按规范 bindings，Embedding 按自身配置。索引操作绑定准确 C／attempt、物理索引、代次及 Tenant＋Engine。投递未知、重启、失租或终态回滚均保留 hold；普通维护队列不能派发 Cleanup。PG 投影只用远程准备／入队前观察的代际。清理、代际推进、结果与回执同事务。准确目标先登记、锁外调用，未核清保持隔离。

快照和目标按原始 JSON 字节存文本列，摘要绑定 execution／attempt／lease。PG 查询表达式可转换，持久快照不重排。生成已成功或未知结束后，原凭据仍有效也禁止再写。

**生成占用。** 授权准备被拒且无 attempt、lease、已绑定 EA 或写操作时，与失败同事务释放准确占用，保留用户来源。新人工领取只可在 Task 锁内收敛该占用，不重放旧执行。已领取、已绑定或有操作／证据不足时继续用未知写入围栏。

**GLB。** `Released=true`、`Watch=false`、`Cleaned=true` 仅作审计。逐项核 Tenant／execution／attempt／对象，且无 pending、garbage 或 input_cleanup_pending，才排除未完工作。原执行→Task→产物加锁，末尾重核 lease；无执行的后台清理只按产物→目标控制。远端调用锁外。验证合法清单删除、未结束／Watch／unknown 拒绝及同任务真实 PG 竞争无 40P01。

### 5. Transfer 和其他模块

各模块只治理本域资源。下列 Tenant 条款描述领域策略；当前准入见[Cleanup执行授权](#cleanup执行授权)。普通 scan 不把整个租户的业务定义或状态列作孤儿。

#### Transfer

Engine 删除按已确认范围扫描引用该 Engine 的 `transfer.transfer_tasks`（source／target endpoint locator）。两种模式都保留定义，成功事务才禁用、清下次调度并恢复 idle。未知效果保留原开关，既有停止意图和围栏继续阻断 producer，不写成功回执。`enabled` 只管调度，无调度 continuous 初始为 false，手动启动不改变它。无可信原用户的独立 `engine.deleted` 不执行；历史／closed Tenant 阻断。直接删任务走独立当前用户授权，普通 scan 不枚举全部任务。

**捕获资源。** 按 `task_id + capture_generation` 精确治理已登记的 ADDP-created connector、slot、publication、Infra Kafka CDC topic 与 group。slot／publication 还须原生身份完全匹配，不按任务名、topic prefix 或库名猜。共享 Connect config／offset／status topic、broker 数据和 ACL 基础配置归 Infra。Cleanup 不删目标业务表／行／文件／对象、`addp_transfer.apply_positions`、公共执行历史及 System 审计；其他 Owner 登记的产物由该 Owner 处理。

**Kafka 缺失证明。** 删除响应须匹配原非空 group，缺失只认 `GROUP_ID_NOT_FOUND`，或完整 DescribeGroups 的 `State=Dead` 且 protocol type／protocol／members 均空。漏项、错对象、权限、传输错误或其他状态不成立。观察最长 10 秒并受授权／租约更早截止，只用于合法删除响应之后，不重发、不用列表、不能核清 unknown 或证明旧运行体停止。[固定 Redpanda 缺失描述](https://github.com/redpanda-data/redpanda/blob/v24.3.18/src/v/kafka/protocol/describe_groups.h)。

**停止与收口。** continuous claim 保存 invocation，原 Run 返回才证明停止。超时、取消、失租或离线均不足，迟到证明只追加原事实。CDC stop 与 Cleanup 共用 task／generation／资源版本／目标的准确操作登记，只依原明确回执核清，unknown 不重发，收口不自动开 producer。未决操作及 pending／running bounded 均阻断；围栏导致启动／恢复失败为 `409/transfer_cleanup_unresolved`，直接任务删除的外部失败为 503。任务状态、专业结果和回执同事务。[执行与连接授权](#cleanup执行授权)。

#### Service

Engine 范围内检查直接绑定的 `service.query_services`、`service.graph_query_services` 及 `service.tile_service_layers.layer_config.source.engine_id` 命中的动态图层。两种模式均保留定义，服务置为 `inactive` 并记录 `missing_source`，动态图层禁用，供显式重绑或删除。

Tenant 范围包含 query／graph／tile service 及 tile layer；逻辑清理沿上述状态规则，只有 Tenant 物理清理可删本域定义和图层状态。排除外部 registered services、端点、MinIO 静态瓦片、缓存对象和业务源数据。

#### Quality

扫描本租户或绑定目标 Engine 的 `quality.rule_applications`、`quality.check_tasks`、`quality.issues`。逻辑清理及任一 Engine 清理模式均禁用规则应用、保留检查任务以供重绑、把 open 工单置为 ignored。检查任务通过目标 Engine 生命周期退出可执行路径，不写伪调度开关。

scan 与 execute 以 `common.task_executions` 的 `pending|running` 判定活动执行。逻辑清理须在同一事务锁定命中 CheckTask、确认无活动执行，再禁用规则应用并忽略工单。只有 Tenant 物理清理可在单事务内删除问题、检查任务和规则应用。任一写入失败或运行状态变化均整笔回滚。源表、源数据、Standard 数据元／规则定义、公共执行历史均保留。

#### Develop

`engine.deleting` 扫描 `develop.dev_tasks` 的运行时绑定及资源引用，只报告 `rebindable`。显式重绑事务改写同旧 Engine 的 ResourceLocator，保留 path／type、清旧 `node_id/item_id`；Develop 按 `storage.catalog_model` 核 Tenant、生命周期和兼容性。Engine 退出不归档、禁用或删除定义。

Tenant 生命周期逻辑清理将本域任务置为 `archived`、停调度并清下次调度；只有 Tenant 物理模式可删任务定义，保留 `common.task_executions`。Notebook、Jupyter 环境、工作流输出／中间文件和源业务数据的常规删除须用户显式发起。

#### Graph

Engine 影响包含绑定的 `graph.knowledge_graphs` 及其 `graph.build_tasks`、`graph.build_materials`、`graph.review_items`。两种模式只归档命中图谱，本体、材料及审核保留重绑或显式删除。Tenant 还纳入本体、实体／关系类型及本体版本，按父范围归档，子状态不单改；仅 Tenant 物理模式按先子后父删除本域 PG。首期保留 Neo4j 数据、MinIO 材料和执行历史，物理产物须先登记归属。

按[Graph 执行契约](tasks/模块任务契约.md#graph-与-cleanup-准入)关闭精确准入，再锁外取消并核清。活动执行、在途审核或未知外部效果均阻断。状态摘要、失租、进程退出、TTL 不证明停止。超时保存关闭与证据，核清后另行显式 execute。[Graph 锁序及实际停机](tasks/模块任务契约.md#graph-事务与锁顺序)。

#### Asset

- `tenant.deleted` 时，扫描该租户下 Asset-owned 类型定义、类型字段、目录、资产、资产组件、资产扩展字段、申请、授权和评价。
- `logical_cleanup` 将命中的资产下架并撤销仍然有效的授权；CatalogEntry 来源状态由 Catalog 独立治理。
- `physical_cleanup` 删除 Asset-owned PostgreSQL 状态记录，删除顺序必须先消费状态和子状态，再删除资产、目录和类型定义。
- `engine.deleted` 第一阶段不扫描 Asset 状态；Catalog 根据来源变化将对应 CatalogEntry 标记为不可选，Asset 在下一次编辑或发布时通过精确解析拒绝失效组件。
- Asset 不删其他 Owner 的资源、已发布端点或未登记为 Asset-owned 的索引文档。

#### Model

- `tenant.deleted` 时，扫描该租户下 Model-owned 数仓分层、实体、实体属性、实体关系、逻辑表、逻辑字段、表关系、维度层级和指标实现。
- `logical_cleanup` 将命中的实体和逻辑表降为 `draft`，使其离开已审批 / 已物化语义；字段、关系、维度层级、指标实现和分层不单独改写状态。
- `physical_cleanup` 删除 Model-owned PostgreSQL 状态记录，删除顺序必须先指标实现、维度层级、关系和字段，再删除逻辑表、实体和分层。
- `engine.deleted` 第一阶段不扫描 Model 状态；Model 不解析 `materialization` 中的物理目标或引擎私有引用。
- Model cleanup 不删除 Standard 数据元、指标定义或业务域，不删除已物化的外部物理表；这些物理产物只有在后续被明确登记为 Model-owned artifact state 后，才进入对应 owner executor。

#### Standard

- `tenant.deleted` 时，扫描该租户下 Standard-owned 业务域、术语、数据元、码值集、单位、指标定义、标准文档及其修订和关联状态；维度层级属于 Model，安全分类分级属于 Security。
- `logical_cleanup` 将有状态的术语、数据元和指标置为 `deprecated`；标准文档文件不因逻辑清理删除。
- `physical_cleanup` 在租户删除范围内删除 Standard-owned PostgreSQL 状态记录，并删除 `standard.document_revisions.file_key` 明确登记的文档对象。删除使用启动时绑定的 `standard` 逻辑区域。
- 单个标准文档由用户显式删除时，可以同步删除 PG 状态和 `file_key` 指向的 MinIO 文件。
- `engine.deleted` 不扫描 Standard 状态；标准治理材料和文档不受 engine 生命周期影响。
- Standard cleanup 不删除引用它的 Model、Quality、Asset 等模块状态；跨模块引用残留由引用方 owner executor 自己治理。

#### Security

Security 实施时必须同步接入资源回收执行方，只治理 Security-owned 控制面状态：

- `tenant.deleted` 时，扫描该租户下的 ProtectionEnrollment、SensitiveFinding、ResourceSecurityAssessment、ProtectionPolicy、ProtectionProjection、投影应用回执和 Security 领域审计状态。
- `logical_cleanup` 先终止纳管和投影发布，并向参与 Owner 发布显式 `release`；Owner 完成回执前不得把投影缺失解释为“未纳管”。
- `physical_cleanup` 只删除 Security-owned PostgreSQL 状态；不删除 Meta DataItem、CatalogEntry、Standard 对象、Owner 资源或源业务数据。
- `engine.deleted` 或 `item.deleted` 对已纳管目标先生成保守失效投影并阻止新的敏感发现 execution；不按名称、路径或结构相似度把旧评估自动迁移到新来源。

## 四、架构模型

```mermaid
flowchart TD
    Console[Console / Admin UI] --> System[System cleanup coordinator]
    System --> Request[同事务持久请求与父子 pending]

    Request --> Meta[Meta 资源回收执行方]
    Request --> Manager[Manager 资源回收执行方]
    Request --> Transfer[Transfer 资源回收执行方]
    Request --> Other[Other module 资源回收执行方]

    Meta --> MetaOwned[Meta-owned facts / indexes]
    Manager --> ManagerOwned[Manager-owned artifact state / physical artifacts]
    Transfer --> TransferOwned[Transfer-owned artifacts]
    Other --> OtherOwned[Module-owned resources]

    Meta --> Result[子 execution 中的标准完成回执]
    Manager --> Result
    Transfer --> Result
    Other --> Result
    Result --> System
```

## 五、请求语义

System 冻结的中性请求包含以下字段。

| 字段 | 说明 |
| --- | --- |
| `task_id` | 本次 cleanup 任务 ID。 |
| `action` | `scan` 或 `execute`。 |
| `tenant_id` | 租户范围；全局清理使用显式全局语义，不能误用租户 0 作为兜底。 |
| `expected_modules` | 本次期望响应的 executor 模块列表。 |
| `based_on_scan` | execute 基于的 scan task ID。 |
| `cleanup_mode` | `logical_cleanup` 或 `physical_cleanup`；scan 可为空。 |
| `trigger_type` | `manual`、`scheduled` 或 `event`。 |
| `cause_event` | 自动触发时的生命周期事件摘要，例如 `engine.deleted`。 |
| `requested_by` | 发起用户。 |
| `requested_at` | 发起时间。 |
| `context` | 可选中性上下文，例如 engine / item / tenant lifecycle 目标。 |

请求排除模块表名与私有字段、bucket／prefix／tile cache key、删除 SQL 及 executor 内部策略开关。

### 持久队列与完成回执

Common、System 和十个 Owner 共用 `common.task_executions` 的状态与 lease。[固定源码、T1／PG 与缺口](../plan/ADDP任务执行管理统一收口专题.md#六剩余工作与共享环境)。

| 事实 | 归属与提交边界 |
| --- | --- |
| 请求及父子意图 | System 同受理事务冻请求 ID、Tenant、actor、action／mode、scope、cause、based_on_scan、参与者及确认摘要。预建一个父 pending，每 Owner 一个绑定 `parent_execution_id`、`source=system` 的子 pending。 |
| 去重 | 同父／同模块至多一子。scan 与 execute 各有父。重复事件按来源操作身份取原请求，同受理 ID 异意图拒绝，不合并不同的合法用户动作。 |
| 领取及外部操作 | 按[父子锁序](#父关闭与子领取协议)与[效果授权](#cleanup执行授权)。Owner 处理未领取、失联或未知。开始后按原 attempt 失败或核清，不自动重放；只读 scan 的恢复亦须独立证明。Graph 见[职责核对](#commonsystemgraph职责核对)。 |
| 结果及协调 | 对应 Owner 持当前 lease 随子终态冻结 `metadata.cleanup_receipt`，私有结果走[Owner 专业读取](#owner-专业结果读取)。System 按当前父 lease 汇总并审计。重复受理和父恢复沿原子项、原 deadline；缺或迟到回执见[状态判定](#状态与通过判定)。 |
| 显式重试 | 新父子执行关联前驱，重核确认和核清；原 Engine 删除流程不自动恢复。 |

`addp.cleanup-request/v1`、`addp.cleanup-receipt/v1` 各 ≤16 KiB，计数为 0–10^12 整数。模块按十个登记 Owner 排序去重。context 仅适用的 `engine_id`、`tenant_id`、`external_artifact_policy`。规范 JSON SHA-256 排除确认原文、凭据和专业正文。deadline 最晚受理后 24 小时，现行 scan／execute 分别 30 秒／5 分钟。

回执绑定版本、请求与确认摘要、子 execution、Tenant、module、parent_execution_id、attempt、action／mode、结果、安全原因、summary 和 impact；写入及汇总都核类型、身份、上限和摘要，保留 Common 观测 namespace。缺回执只记已知事实及缺项。

Common 管各 Owner 的 `cleanup_results` 和禁止更新触发器。MySQL 部署在所选 Owner 库准备并核触发器，binlog 受限沿部署入口的 DBA 清单。持久队列替代 Redis `cleanup.request` Stream、hash、watcher 和 GET 写状态，不派生定时发现或后台删除。

### 父关闭与子领取协议

本协议限 System 预建的 `cleanup → cleanup_executor`，与普通父子或 Graph `kg_build` 隔离。另见[安全展示](#协调关闭与模块未开始的安全展示)及[Owner 验证矩阵](testing/Owner补充门禁.md#graphcleanup-执行管理最小验证矩阵)。

#### 准入事实与时刻

P 为 `module=system + task_type=cleanup + source=system`，C 为 `module=当前Owner + task_type=cleanup_executor + source=system`，均 bounded。核冻结请求、Tenant、`parent_execution_id` 和参与模块。绝对 deadline 只限协调及新领取，子 lease 与外部停止独立。

| 锁后父事实 | 未领取 C | 已合法领取 C |
| --- | --- | --- |
| running、协调 lease 有效、严格早于截止且绑定完整 | 继续核 C 和 Owner 条件，齐备才领取 | 沿自身 lease、授权和领域条件 |
| pending，或非终态且协调 lease 缺失／过期，未到截止 | 暂缓，保留原 C | 不撤销所有权，父由 System 恢复汇总 |
| 父终态或已到截止 | 永久关闭新领取，Owner 可按未领取规则终结 | 沿合法 lease 核清及收尾 |
| 缺父、绑定不符或非法 deadline | 失败关闭，报完整性错误，不改绑定或用未领取拒绝原语 | 沿原 Owner 规则，不据坏绑定授权 |

领取提交后才启动。只有有效父 lease 可提交父 timeout。恢复不延期或重开；新动作重新受理并核原效果。

#### 锁顺序与提交规则

候选先读并固定身份。短 PG 事务按下表锁，P 只串行化领取与关闭。锁忙可跳过，不证明关闭、失败或空队列。

| 操作 | 锁序及原子提交 |
| --- | --- |
| System 父 claim／heartbeat／恢复 | P；保留请求、子集合及期限，不重发删除。 |
| Owner 首次 claim | P → C → 必需领域锁；按准入和[从未运行证明](#未领取子项的终结规则)核验，写 running、attempt、started_at、lease 与适用摘要。 |
| System 关闭／截止 | P；当前父 lease 只读完整公共子快照，固化结论、缺项、时刻及审计。无 C 写锁、私表或锁内 HTTP。 |
| Owner 拒绝未领取 | P → C；永久关闭且从未运行时按[条件规则](#未领取子项的终结规则)提交。 |
| 已领取的 heartbeat／结果／失联 | C → 必需领域锁；以本 attempt／lease 收尾，业务可原子效果、终态及回执同时提交。过期后按条件失败或核清，不回 pending 或反锁 P。 |

Common `ClaimCleanupChild` 只用 P→C 下的 `ClaimPending`／`RejectUnstarted`，禁 `ClaimNext` 先锁 C。跨父稳定排序，每事务只取同一对。齐锁后用数据库墙钟复核，最终条件更新到提交无外调；失败、超时、死锁一律回滚不派发。竞争验实际 SQL、关联及外键隐式锁。

#### 未领取子项的终结规则

Owner 在启动与监督时处理本域 C，离线可保留 pending。未领取例外只适用新协议预建、绑定不变、提交后才启动且无运行／操作证据的 C。旧 Redis、空字段或失联不足；pending0 已有效果属完整性异常。

| C 的事实 | 处理 |
| --- | --- |
| pending、attempt=0，started_at／completed_at／execution_time_ms 和 lease 均空，无运行体、操作、回执或效果，P 永久关闭 | 仅 Owner 条件提交 failed 及权威拒绝 completed_at，attempt／progress 保持 0，启动、耗时和 lease 留空。安全 error_details 区分父终态与截止。 |
| 从未运行，P 仅暂时缺协调 lease 且未到截止 | 等原父恢复或原截止，不改 C、身份或期限。 |
| 曾运行／恢复排队、attempt>0、有 lease 残留或操作事实，或证据不足 | 沿实际所有权及核清处理，不标为未开始。 |
| C 已终态或并发改变 | 不覆盖结果；重复拒绝只读，条件竞争失败不执行业务。 |

拒绝同事务保存安全原因与真实终态，保留冻结身份和观测 namespace。无 attempt、回执、影响摘要或停止证明，不推进 Engine 为 deleted，禁 `UpdateFields` 绕过。[安全展示](#协调关闭与模块未开始的安全展示)。

#### Common／System／Graph职责核对

Common 维护[公共锁序与围栏](#锁顺序与提交规则)，System 冻结请求并从公共子事实汇总，不进入 Graph 私表。

Graph 领取需领域锁时走 P→C→G→T/B，之后只走 C→G→T/B。先短事务关准入，锁外真实取消及核清；最终用当前 lease 原子提交 PG 清理、回执与终态，失败整笔回滚，不反锁构建 execution。未领取拒绝只改 C，领域准入和停止证据仍归 Graph。

### Cleanup执行授权

只接受 active Tenant 的可信 User。手动执行用当前 `system.cleanup.execute`，确认 Engine 删除的派生执行用当前 `system.engine.delete`，用途互斥。closed Tenant、`tenant.deleted`、缺可信 User 或权限均阻断，不复活 Membership 或借 PlatformToken。[持久绑定](#持久队列与完成回执)。

十个 Owner 用登记的 Tenant Runtime Client 和 `system.cleanup_authorization.execute`。System 复核原 User、Tenant、Membership、授权版本、用途、请求／确认摘要、P/C、Owner、action／mode、scope、attempt 和 lease。拒绝与依赖故障分列，均不派发。受理事务在子 EA 冻结 `cleanup_scope`、`audience=cleanup`、请求及父 UUID、完整 digest 与 Owner，最多一小时，冻结后不可改，恢复不延期；与 engine access、Ontology internal task、Manager source scope 互斥。无 User Bearer 持久化，不扩大原引擎六项权限或角色，连接另授权。

`POST /api/v1/system/execution-authorizations/{id}/cleanup-accesses` 分两阶段。两者 HTTP 限 5 秒、16 KiB，拒绝重定向、未知字段、多 JSON 值和绑定不符，响应仅绑定、阶段、attempt 与期限。

| 阶段 | 条件 |
| --- | --- |
| `stage=claim` | deadline 前的 pending／attempt0，无 token；HTTP 在 P→C 事务外，领取仍按公共锁序。 |
| `stage=effect` | 每次效果前核 running C 的当前 attempt／lease token，截止取 EA、用户／服务资格和 lease 最早值。领域提交仍核 C 围栏。 |

`common/cleanup.Run.PrepareExternal` 锁外复核原 User，短事务绑定准确 Owner 操作及 C 并封重发。提交后在本次截止内锁外调用；超时、取消、失权均不作停止证明，保留围栏和操作证据。最终用当前 lease 的独立 `Effect` 事务提交。

**Transfer 捕获连接。** `POST /api/v1/system/execution-authorizations/{id}/cleanup-engine-connection` 只接受同 Tenant `addp-transfer` 的 effect，按既有机器权限及 `execution_id`、`attempt`、`lease_token`、`scope`、字符串 `engine_id` 核验。System 在短事务按 P→C→Engine 锁：冻结用途须为 execute／physical_cleanup／engine.deleting／policy=delete，原 User 仍有权限，精确 Engine 仍 deleting，P running 且未到截止，P/C lease 与 C attempt 均有效。调用方不持 C 锁跨 HTTP。

响应含 `authorization_id`、`execution_id`、`tenant_id`、`attempt`、`scope`、`purpose=transfer.capture_cleanup`、`engine_id`、`expires_at` 和最小 Engine 连接（ID、Tenant、类型、生命周期、能力、连接），无 lease token。有效期取 EA、双方资格、P/C lease 与 deadline 最早值。事务内解密，锁后及返回前核墙钟及权限。仅当次内存用；审计只存用途与中性绑定，不进 metadata、回执、日志或证据，沿公共 HTTP 边界。普通连接仍拒绝 deleting／deleted。

Transfer 取连接后重核 C 与有效窗，在双截止内核登记 generation 的 Engine／locator／database／连接指纹和完整计划，才删 connector。逐步走 PrepareExternal 和原操作围栏，不回退普通连接，unknown 不重发。其他 active 源和直接任务删除用各自用途。

**安全失败阶段。** Common 在 C 当前 lease 只写闭集 `failed/terminal` 和既有 step，不延租、授权、终结或生成回执。Manager 沿原闭集；Transfer 包括 `transfer_cleanup_plan`、`transfer_cleanup_stop`、`transfer_cleanup_capture_plan`、`transfer_cleanup_capture_connector`、`transfer_cleanup_capture_source`、`transfer_cleanup_capture_group`、`transfer_cleanup_capture_topic`、`transfer_cleanup_capture_acl`、`transfer_cleanup_capture_history_topic`、`transfer_cleanup_capture_history_acl`、`transfer_cleanup_dlq`、`transfer_cleanup_commit`。仅原 User 可读、父子完整绑定且单一失败 step 一致时投影，无原始错误或产物身份。七项正式断言、成功报告和新 Hosted 单独确认沿[验收](#十三运行态验收)。

### executor 参与范围

`expected_modules` 是当次必须响应的模块集合，不是在线实例数量，也不由 System 或 UI 硬编码。三类选择规则如下：

| 请求 | 集合来源 | 范围与失败边界 |
| --- | --- | --- |
| 通用 scan，未指定 scope | 从当前启用且有有效租约、可路由 Backend 的模块中，选择声明 `cleanup_executor.enabled=true` 的在线 Backend executor。 | 等待当次发现的集合；未发现任何 executor 时拒绝创建，不将空集合当作“全平台无待回收对象”。 |
| 通用 scan，显式指定 scope | 在上述可用集合内规范化模块名并去重。 | 只等待所选模块；未注册、未启用或当前不在可用集合中的模块会被拒绝，不因显式指定而纳入离线模块。成功只证明该范围，不代表全平台覆盖。 |
| Engine 删除预评估与权威复扫 | 从完整模块注册信息中，按实例 `metadata.capabilities.cleanup_executor.enabled=true` 与 `causes[]` 包含 `engine.deleting` 形成必选集合；不先过滤掉 down 实例。 | 不允许用 scope 缩小集合。每个必选模块都须有模块启用、状态为 up 且租约有效的 Backend executor；任一不可用或未发现支持者时拒绝创建评估，不退化为通用 scan 的在线子集。 |

`module_definitions` 记录安装及启用，心跳只提供运行状态及声明。严格评估依赖已登记实例的 cause；无声明的 Owner 不参与，不能据此证明无相关资源或全部覆盖。参与集合存 task、execution 和事件，execute 沿原 scan，范围外忽略且不得代答。

专项覆盖离线、失租、空集合、scope 拒绝、结果完整和复扫变化。通用及严格评估分验。[状态判据](#状态与通过判定) · [复扫](#engine-删除工作流) · [运行验收](#十三运行态验收)。

### Engine 删除影响模型

Engine 删除 scan 除可回收对象外，还必须报告不会被自动删除、但会因 Engine 退出而受影响的 owner 资源。公共结果只保存稳定的跨模块分类，模块私有表、字段和判断逻辑仍留在 executor 内部。

| 分类 | 语义 | 删除处理 |
| --- | --- | --- |
| `rebindable` | 用户创建且可显式更换 Engine 的任务、服务或配置。 | 保留原绑定；未重绑定时后续执行不可用，由 owner 提供显式重绑定入口。 |
| `will_disable` | 强绑定目标 Engine、删除后必须退出活跃路径的配置。 | 禁用或标记 `missing_engine`，不得因 Engine 删除物理删除定义。 |
| `will_delete` | Meta 快照、缓存、受管派生产物等可回收 owner 状态。 | 按 owner 策略物理回收。 |
| `running` | 当前仍在使用目标 Engine 的执行。 | 硬阻断删除，必须先等待结束或由 owner 显式取消。 |
| `external_artifact` | 位于外部 Engine 内且由 ADDP owner 明确登记的产物。 | 删除失败时硬阻断；显式放弃须满足[Engine 删除工作流](#engine-删除工作流)的权限与确认要求。 |

每个 executor 必须返回各分类数量和 `impact_digest`。Digest 由 owner 使用稳定资源 ID 和 disposition 计算，System 只比较摘要，不解释模块私有资源。模块可返回安全的 `management_path` 供 Console 跳转到 owner 页面处理依赖。

## 六、scan 与 execute

| 触发 | 范围 |
| --- | --- |
| `manual` | 当前 Tenant User 发起，scan／execute 需 `system.cleanup.execute`，读任务及历史另需 `system.cleanup.read`。Tenant 取 AuthContext，确认或管理员称谓不授权。Platform 不能发起租户回收；全局回收另定 Scope、Permission 和审计。[授权上下文](addp授权上下文规范.md#五权限计算) |
| `event` | 默认只读评估或低风险状态标记；记录 cause_event，执行须满足[效果授权](#cleanup执行授权)。 |
| `scheduled` | 用于残留及漂移审计，持久协议不创建定时消费者。自动物理回收仅限确定性缓存、超保留期或明确授权低风险资源；其他删除须用户确认。 |

`scan` 报候选、风险及预计空间，无删除、状态标记和缓存失效。Owner 管诊断缓存过期。`POST /api/v1/system/admin/cleanup/execute` 只引用同 Tenant 成功的普通手工 scan，按 `based_on_scan` 冻结范围及参与者并另建执行。幂等见[任务 API](#system-页面与任务-api)。

execute 要 `confirmed=true`；`physical_cleanup` 或 `risk_level=high` 另提交 `CONFIRM`。手动物理须选 `external_artifact_policy=delete|abandon`，逻辑模式拒绝该字段。delete 处理已登记产物；abandon 仅用于不可访问的外部产物，记 `abandoned_external`，对象可能仍在。System 将策略随新请求、父子输入及审计保存，保留原 scan，审计不保存确认原文。

### Owner 原 scan 基线与严格影响比对

Common 只读解析 `based_on_scan` 的本 Owner 合法成功回执，核同 Tenant、Owner、模块集合、cause、Engine／Tenant context、P/C 绑定和摘要，以及成功父子与本 attempt 的类型化回执。缺失、重复、不符或伪造拒绝，不锁原 P/C、不代原用户授权或总摘要确认。System 比总摘要，Owner 比原模块摘要。同 Tenant 可引用另一合法用户的普通 scan，两请求各核 actor、权限和用途。

Graph 在关准入、取消前的 C→G 事务及最终静止与候选核验事务分别重算。候选增减或分类变化都拒绝，数量下降、图 ID 相同或总摘要格式合法均不足。首次失败不关准入／取消；末次 `scope_changed` 保留已提交关闭、停机和外部效果及历史，不归档或写成功回执。缺原 scan 不补扫，失败不复活准入。其他 Owner 及 Graph 新建提交围栏各自取证；deleting 见[删除工作流](#engine-删除工作流)。

## 七、清理模式

cleanup 使用平台级 `cleanup_mode`，不使用数据库语境的 `soft_delete` / `hard_delete` 作为跨模块语言。

| 模式 | 语义 | 典型处理 |
| --- | --- | --- |
| `logical_cleanup` | 逻辑清理。让对象离开活跃路径，但保留必要状态和摘要。 | Meta soft delete；Manager artifact state 标记 `deleted`、`missing_source` 或 `outdated`；任务定义禁用并在独立绑定状态中记录原因。 |
| `physical_cleanup` | 物理清理。删除实际资源。 | 删除对象存储 key、PG 派生对象、向量行、Redis key、缓存文件。 |

- Meta 逻辑清理可用 GORM soft delete 或等价状态。物理仅限已逻辑删除且无血缘引用的 item。`lineage_item_relations`、`lineage_service_dependencies`、不可变 `lineage_observations` 的引用项保留并计 `skipped_items`。全部 item 可删才删 node；三类保留期／Cleanup 共用候选规则，不靠外键报错。
- Manager 有审计价值的 artifact state 先逻辑标记，再按策略回收。纯缓存可直接清，但要留执行／审计摘要。System 审计仅保留或归档。不支持的模式须返回 `skipped` 和原因。

## 八、结果模型

Owner 结果含 module、status、action、tenant_id、task_id、cleanup_mode、trigger_type、timestamp 和标准 summary。System 只按[标准回执](#持久队列与完成回执)汇总。statistics、details、errors 归 [Owner](#owner-专业结果读取)，例如 deleted_tile_cache、deleted_embeddings、skipped_external_targets。[任务 API](#system-页面与任务-api) · [Monitor](#1-monitor)。

标准摘要的计数口径如下。

| 字段 | 说明 |
| --- | --- |
| `scanned_items` | scan 候选数，页面优先显示“发现项”。 |
| `affected_records` | execute 实际改变的状态记录数；scan 中的 0 不表示没有候选。 |
| `deleted_physical_artifacts` | 删除的物理产物数量。 |
| `freed_bytes` | 标准 scan 回执此项须为 0；Manager 可在 Owner 专业统计中报告已登记候选的预计空间。execute 回执只计本次实际释放且大小可核实的字节。 |
| `marked_missing_source` | 标记源缺失的产物数量。 |
| `marked_outdated` | 标记过期的产物数量。 |
| `disabled_task_definitions` | execute 实际禁用的任务定义数。 |
| `deleted_task_definitions` | execute 实际物理删除的任务定义数，不计入 `deleted_physical_artifacts`。 |
| `skipped_items` | 跳过数量。 |
| `error_count` | 错误数量。 |
| `risk_level` | `low`、`medium`、`high`。 |

页面分别展示已禁用和已删除的任务定义数。scan 的候选数不能填入上述 execute 计数。

### 状态与通过判定

公共父、子 execution 均使用真实状态 `pending`、`running`、`success`、`failed`、`timeout`、`cancelled`，不再保留协调层的 completed／completed_with_errors 别名。模块回执结果仍与 execution 状态分层：

| 模块回执结果 | 子 execution 状态 | 父协调处理 |
| --- | --- | --- |
| `success` | `success` | 收到合法回执；没有其他失败或缺项时父可成功。 |
| `skipped` | `success` | 回执已结束，但跳过不证明实际删除；严格 Engine 删除评估拒绝。 |
| `failed` / `partial_success` | `failed` | 所有必需回执齐全时父 failed。 |
| `timeout` | `timeout` | 已有真实超时回执；回执齐全时父 failed。 |
| 无合法回执 | 保留子真实状态 | 原截止到达时父 timeout，冻结缺项；不得推进 Engine 为 deleted。 |

父锁内冻结截止快照。迟到结果仅在 C 仍有合法 lease 且未终态时提交、单列展示，父结论不改；失权后只走原 Owner 停止取证及核清。父进度 100 仅表示协调收尾，零错误、跳过或空授权范围不证明完整通过。

严格删除须所有必选模块实际成功、非空影响摘要且无运行任务；缺失、失败、跳过、部分成功或超时均阻断。[参与范围](#executor-参与范围) · [删除确认与复扫](#engine-删除工作流) · [普通 scan 来源](#六scan-与-execute)。

### System 页面与任务 API

以下接口读取或创建持久请求。

- scan、execute 与 Engine deletion-assessments POST 都需客户端 UUID `request_id`。同用户同 ID 同意图复用 P/C 与 deadline，异意图拒绝。Engine 确认后的复扫及执行按已提交的服务端工作流身份派生。
- `GET /api/v1/system/admin/cleanup/tasks/:task_id` 核当前入口凭据、`system.cleanup.read` 和 Tenant，无仅创建者可读父的限制。返回 task_id、action、真实 status、闭合冻结 `task`、`observed_at`。`started_at`／`completed_at` 无事实时为 null。`cutoff_at` 与可选 `summary` 取父截止快照中可读的合法回执；无回执省略摘要，迟到另列。GET 无写入。
- `module_executions` 按[独立授权](#读取与裁决边界)返回安全 Observation、可选 cleanup_admission 和合法 receipt。专业结果向 Owner 按需读取，共享前端按[失效规则](#界面失效与职责)处理。无任意 context、原始 JSON／错误、SQL 或供应商正文。Monitor 跳转独立判权。
- `GET /api/v1/system/admin/cleanup/history` 分页返回本 Tenant 持久父请求的 tasks、total、page、page_size（默认 1／20，最大 100）。可用单一规范 UUID `parent_execution_id` 精确筛选，按租户与父执行唯一索引，缺失或跨租户返回空页。无子结果、私有统计、limit、Redis TTL 或最近 100 项逻辑。

### Owner 专业结果读取

十个 Owner 提供 `GET /api/v1/{owner}/cleanup-executions/{execution_id}/result`。经 Gateway 的第一方 unrestricted Tenant User 须同租户、能读该子项、具备本人一次性执行归属和独立 `<owner>.cleanup_result.read`。权限不默认分配，System 后台或 Graph 构建权限不能代读。

结果绑定 C、Tenant、attempt 和请求 digest，与可原子效果、回执及终态同事务。响应只给闭合有界统计及稳定错误类别／计数，无结果明示未就绪。未开放逐对象 details 或分页；SQL、路径、凭据、原始错误和专业正文不进入公共投影。Owner 定字段，共享前端处理代际和错误。[保留边界](#3-协调状态与历史保留)。

### 协调关闭与模块未开始的安全展示

本节只展示新持久协议的已授权公共事实。字段与证据见下文，专业正文经[Owner](#owner-专业结果读取)，接线及验证范围见[迁移状态](#十四迁移状态)。

#### 读取与裁决边界

[System 父详情](#system-页面与任务-api)沿原 `UserAccessCredential`，[Monitor](#1-monitor)另需第一方 Tenant User 和 `monitor.execution.read`。仅第一方 unrestricted Tenant User 用原身份取得子 Owner 范围；协议不适用时省略 `module_executions`，合法空范围返回 `[]`。

[Graph Owner 裁决](../../graph/backend/internal/api/execution_read_scope.go)对 `kg_build` 要 `graph.build_task.read`，对 `cleanup_executor` 要 `system.cleanup.read`，仍核可信主体、历史或本人一次性执行。概览权限不授图数据、材料、审核、操作证据或专业诊断。

| 裁决 | 可见事实 |
| --- | --- |
| P/C 均可读且绑定完整 | 分列父协调和子真实状态，按证据生成联合说明。 |
| 仅 P 可读 | 只有父结论及可读的冻结参与范围，无子占位、计数、标签或结果。 |
| 仅 C 可读 | 只读该子概览；已证 Owner 拒绝可给子说明，无父状态、截止、原因或存在性。 |
| 必需 Owner 故障、超时或裁决非法 | 整次 `503 execution_owner_unavailable`，无部分、缓存或假空。 |
| 新协议、绑定或从未运行证明不全 | 只展示真正可读的公共状态，省略相应说明，必要时记服务侧完整性诊断，无空日志、零计数或旧记录推断。 |

按[执行读取总预算 5 秒、并发最多 4](tasks/执行监控.md#通用执行读取与过程事件)取范围，不跨请求缓存。

#### 同一次读取的处理顺序

1. 校验凭据、Tenant、Permission 和父归属，从公共身份发现所需 Owner。
2. 事务外用同一 User 取各 Owner 范围，核 module、Tenant、principal 及闭合 grant。[授权边界](#读取与裁决边界)。
3. 短只读事务取同一快照的 P/C、冻结绑定和数据库观察时刻。若出现未经裁决的新 Owner，整次失败。
4. 先过滤不可读项，不返回未授权候选、数量及失败细节；再校验子绑定、未运行／拒绝证明与父关闭依据，交 Common 纯投影。证据不足省略说明，非法响应清视图。只使用本次裁决，不混算截止与可读子计数。

#### 唯一安全投影

Common 只接收本次授权的类型化快照。System `module_executions` 与 Monitor `ExecutionObservation` 共用 `cleanup_admission`。

| `cleanup_admission`字段 | 闭合规则 |
| --- | --- |
| `schema` | 固定 `addp.cleanup-admission-view/v1`；未知版本不解析，不提供旧格式兼容分支 |
| `state` | 仅 `closed_unclaimed`、`closed_rejected`、`rejected_unstarted`；是说明码，不是execution状态，不进入状态筛选／状态统计枚举 |
| `basis` | 仅联合状态必需，取 `parent_terminal`或 `deadline_reached`；P已终态优先取前者，后者仅允许已提交未领取拒绝的C使用。表示当前可核验依据，不冒充原始拒绝原因；仅C可读的 `rejected_unstarted` 必须省略此字段 |
| `observed_at` | 本次只读快照的数据库观察时刻，UTC RFC3339Nano；不是关闭时间、拒绝时间、精确提交时刻、权限有效期或未来执行许可 |

仅接收上述四个闭合字段及下表组合。身份沿安全概览，不开放附加文本、URL／路径、私有 context、模块清单、回执、摘要、运行体或授权引用。非法对象清详情及标签。

| 说明码 | 必需事实 | 固定展示含义 |
| --- | --- | --- |
| `closed_unclaimed` | 本次P/C均可读；合法新协议绑定；P已有按P锁协议提交的终态；同一快照C仍pending、attempt0且具备正式契约的从未运行证明 | “协调已关闭，模块未开始”；补充“本次读取未见Owner拒绝记录；不会再领取本次执行” |
| `closed_rejected` | 本次P/C均可读且P已终态或固定deadline已到；C为Owner已原子提交的未领取failed拒绝，attempt0／无开始及运行耗时，固定安全原因及其绑定合法 | “协调已关闭，模块未开始”；补充“Owner已拒绝，执行未开始” |
| `rejected_unstarted` | C可读，P不可读；C自身足以证明Owner已原子提交未领取拒绝 | 只显示“执行未开始，准入已拒绝”，不显示父关闭依据 |

投影只读公共 P/C、冻结请求与 deadline。旧记录、失租、未决操作、曾运行或截断的树都不证明未开始。**仅看到 deadline 与 pending 不能生成 `closed_unclaimed`**：MVCC 可能尚未看到持 P 锁的合法领取。须有 P 锁内提交的终态，或 P→C 已提交拒绝（`closed_rejected`）。缺证只显示真实状态，新领取仍受原截止约束。

#### 观察变化与Graph领域含义

每次读取重新授权并整体替换旧快照。pending 后若提交合法未领取拒绝，改显示 `closed_rejected`，C 的 completed_at 只表示拒绝时刻，父结论保留。已领取 C 的有效迟到结果按[状态判定](#状态与通过判定)单列。

父授权失效即清联合说明。只有独立合法的 C 读取可给 `rejected_unstarted`；原父详情／父树 404 清整页，不自动补查子。被过滤、证据不足或身份变化也清旧说明。后续若观测同一 C 曾运行、有 attempt 或有效果，展示真实状态并交 Owner 查完整性，GET 不修复、不重试。

Graph 的 C 未开始只说明这次子执行，G 的关闭、构建、审核、旧数据和未决效果仍由 Graph 裁决。

#### 界面、失效与职责

保留 pending／failed 及原状态计数，旁列双语共享说明。未领取无启动时刻或耗时，不填 0 秒、100% 或倒计时。pending 数量不代表可派发量。父 timeout 与子拒绝时刻分列。

标签无写操作。切 Tenant、User、执行或代际时清旧结果并作废迟到响应；401／403／404 或 Owner 裁决 503 按[诊断页失效规则](tasks/执行监控.md#执行诊断页面与授权失效)清详情、停刷新，不自动补读。System、Monitor、Common、共享前端及双语 Swagger 同步。[最小验证矩阵](testing/Owner补充门禁.md#c5协调关闭安全展示子矩阵)区分受控页面、真实 Gateway 和 Hosted。

## 九、监控与审计

cleanup 必须同时进入 Monitor 和审计体系。

### 1. Monitor

Monitor 只读授权后的标准执行事实，绑定见[持久协议](#持久队列与完成回执)。历史任意 cleanup_result metadata 不能当回执。`execution_config` 供协调和审计。第一方 Tenant User 需 `monitor.execution.read` 和独立 Owner 裁决，System 父／Meta 子的 `GET /execution-read-scope` 各核 `system.cleanup.read`。Monitor 不复制权限映射。[父子读取边界](#读取与裁决边界)。

[执行监控规范](tasks/执行监控.md#租户执行诊断)定义安全 DTO、分页及截断，冻结配置、原始 metadata、私有诊断和业务数据不进入通用投影。通用列表无 action／cleanup_mode 筛选，通用投影无 cleanup_summary、cleanup_status、cleanup_result 或 summary。父子树与安全错误按[运行态验收](#十三运行态验收)，领域计数走[Cleanup API](#system-页面与任务-api)。

### 2. 审计

System 审计保存操作者、确认、范围及结论；Monitor 展示授权执行事实。

| 事件 | 触发时机 | 关键字段 |
| --- | --- | --- |
| `cleanup.scan.created` | scan 请求创建。 | actor、tenant、expected_modules、trigger_type、cause_event、context。 |
| `cleanup.execute.created` | execute 请求创建。 | actor、tenant、based_on_scan、cleanup_mode、expected_modules、context。 |
| `cleanup.execute.confirmed` | execute 的显式确认校验通过；规则见[scan 与 execute](#六scan-与-execute)。 | actor、based_on_scan、risk_level、cleanup_mode、external_artifact_policy、确认时间、是否提供确认文本、影响摘要。 |
| `cleanup.completed` | cleanup 父 execution 完成。 | task_id、execution_id、status、summary。 |
| `cleanup.failed` | cleanup 父 execution 失败或部分失败。 | task_id、execution_id、failed_modules、errors。 |

手动 actor 为当前 User；事件或定时审计 actor 为 system，另记 cause_event 或 schedule。该审计归因不替代[执行授权](#cleanup执行授权)的可信源 User。[历史保留](#3-协调状态与历史保留)。

### 3. 协调状态与历史保留

详情和历史取持久请求、父截止快照、execution 及 Owner 结果。请求、回执、专业结果及待核清事实首期不自动物理删，保留身份及证据引用；概览 180 天评估、事件和审计各循其规范。TTL、终态或删记录均不证明已停止。

获准的一次性旧记录清理先验精确引用、活动运行体、Redis 和外部未决效果。旧记录不导入、不触发重试，新旧消费者不并行。[实际迁移状态](#十四迁移状态)。

## 十、生命周期事件

事件只带中性身份和上下文。一般事件可触发 scan 或幂等失效并留日志；需风险评估、确认或跨模块审计时走持久 Cleanup，高风险删除须显式确认。

| 事件 | 发布方 | 处理 |
| --- | --- | --- |
| engine deleting／disabled | System | disabled 退出正常消费；删除沿下节。保留用户定义，可重绑或禁用；登记的派生产物按 Owner 回收。 |
| tenant deleted | System | 按历史 `tenant_id` 归属、协调和审计，领域范围见[各 Owner](#三职责边界)。closed Tenant 或无可信 User 时按[执行授权](#cleanup执行授权)阻断。 |
| item deleted | Meta 或 item owner | 有审计价值的 artifact state 置 `missing_source` 并从活跃查询隐藏，纯缓存按策略清理。 |
| source facts changed | Meta | 比 source_version，将受影响状态记 `outdated`，查询及执行惰性复核。 |
| config version changed | 配置 owner | 按产物类型比 config_version，标记或扫描，不因来源或配置变化直接物理删除。 |

### Engine 删除工作流

Manager 将 active Engine 即将失效的索引纳入精确删除 scan，限 `cause_event=engine.deleting` 且上下文匹配。普通 scan 不扩大至 active 存储 Engine，active execute 拒绝。deleting 后复扫同一库存须得到同摘要；变化或证据不全阻断。

Engine 删除必须遵循单一的两阶段顺序：

```text
active / disabled
→ 只读影响评估 scan（Engine 仍保持原生命周期）
→ 用户确认评估结果
→ deleting（冻结新绑定和新执行，但保留连接和凭据）
→ 权威复扫并比较 impact digest
→ cleanup execute
→ cleanup 全部成功
→ 转为 deleted 墓碑、清除敏感连接信息并发布 engine.deleted
```

1. **预评估与确认。** scan 只读且有有效期，绑定 Tenant、Engine 和[严格参与范围](#executor-参与范围)。确认须当前 `system.engine.delete`、版本与引擎名称，[删除入口](../../system/docs/tables/engines表.md#删除引擎)规定细则，通用 `CONFIRM` 不能替代。
2. **冻结与复扫。** 原子置 deleting，Owner 新建、改绑、更新及执行重核 active。权威 scan 和 execute 都用冻结的 `context.engine_id`，按即将失效处理。动作须符合[严格回执判据](#状态与通过判定)。新增影响、摘要变更或必选模块不可用即暂停。
3. **失效与续办。** 失败保留 deleting、连接、原 scan／execute ID 及错误。启动只续有 scan ID 的流程；有 execute ID 就跟原任务。失败、部分或超时不重跑，无 scan 不补建，通用 execute 不接替。重复 DELETE 409，独立重试入口仍缺。[引擎删除说明](../../system/docs/tables/engines表.md#删除引擎)。
4. **外部产物放弃。** 仅外部引擎不可达且有登记产物时，当前有 `system.engine.delete` 的 Tenant User 可在原确认选 `external_artifact_policy=abandon`。Owner 记录 abandoned_external、外部 schema/object、最后错误、时刻及操作者，退出自动候选，物理对象仍可能在，由 DBA／外部管理员处理。System 只传中性 context。
5. **墓碑、恢复与重绑。** 保留永久 ID、Tenant、类型及地址键，deleted 不占地址。新实例按当前地址冲突规则登记新 ID；同一引擎显式恢复原 ID，核权限、版本与连接，换址须确认，冲突 409。Owner 原子重绑并审计，System 不猜名称或映射 ID。恢复不激活旧配置或授数据权，执行仍核生命周期、连通性、能力、授权及 Owner 状态。[身份契约](../concepts/addp引擎体系图.md#engine-instance-身份与生命周期) · [地址规范化](addp引擎插件接口规范.md#二基础接口)。

### Standard 被引用资源删除工作流

Domain、Element、Metric 由 Standard 直接协调 Model 引用屏障，不走 System Cleanup。DimensionHierarchy 属 Model 本地聚合。

```text
active
→ deleting
→ Model 冻结引用屏障并权威扫描
→ 有引用：Standard 恢复 active，Model 恢复 open，返回 409
→ 无引用：Standard 硬删除，Model 屏障终止为 deleted
```

新增引用与冻结同锁 `(tenant_id, resource_type, resource_id)`。冻结前已提交引用进入权威复扫，冻结后拒绝。只允许用户先解引用，无级联清理。不能用一次 HTTP 查询、等待、跨 Schema 外键或 Standard 读 Model 私表替代。

## 十一、与任务体系的关系

scan 和 execute 分别写入 `common.task_executions`，execute 通过 `based_on_scan` 与冻结执行输入关联 scan，供监控、审计与排障。Cleanup 只作为系统运维执行；不登记 TaskProvider capability，不出现在 Orchestrator 任务选择或编排中。

## 十二、禁止规则

- 私表、物理产物由本域拥有者处理，按登记状态、`storage_ref` 或 Owner repository 定位。Common 不定义各域表、bucket、prefix 或产物类型。
- 保持[只读评估与显式确认](#六scan-与-execute)，真实失败不得写成清理完成。
- 只走[持久队列](#持久队列与完成回执)，运维 execution 与 System 审计均保留。

## 十三、运行态验收

按[Owner 门禁](testing/Owner补充门禁.md#graphcleanup-执行管理最小验证矩阵)和[标准测试入口](addp测试与验收规范.md#三标准入口)确认固定源码、实际覆盖、失败与清理。新 Hosted 单独确认身份、预算及退出，未执行、失败和跳过分列。

`cleanup-execution` 已登记十 Owner 的 scan／execute 逻辑回执矩阵、他人拒绝、GET 零写和浏览器取证，也保留 Meta-only scan 与 execute 配对拒绝。完整真实 Hosted 结果仍见[迁移状态](#十四迁移状态)，原生效果走独立场景。下表是待补齐的基础链路，其中的 scan 断言不覆盖完整 execute、全 Owner 实际效果或 Engine／Tenant 删除。[T4 隔离规范](testing/T4-Online验收规范.md) · [Graph 与 Cleanup 专项](testing/T4-Online验收规范.md#graph-与-cleanup-执行生命周期专项)。

**准入。** 按[T4 专用环境](testing/T4-Online验收规范.md#专用环境)隔离 Gateway、System、Meta、Monitor 及依赖，核构建身份、`/health/live`、`/health/ready` 及实际拓扑。Tenant、Run ID、凭据、证据目录、数据库和锁走标准入口。平台拒绝只用合法夹具，缺条件记录未覆盖或环境失败。[拓扑与身份](testing/T4-Online验收规范.md#开关身份与拓扑预检) · [数据与清理](testing/T4-Online验收规范.md#数据超时与清理)。

| 断言 | 入口及通过判据 |
| --- | --- |
| 身份拒绝 | `POST /api/v1/system/admin/cleanup/scan` 对 Platform 返回 403，核 `Accept-Language: zh-cn` 和 `en`。另核缺权限及跨 Tenant 读取，Tenant 只取 AuthContext。 |
| Meta scan | 持 `system.cleanup.execute` 的 User 提交 `{"request_id":"<本次受理 UUID>","scope":["meta"]}`。持 `system.cleanup.read` 有界轮询 `GET /api/v1/system/admin/cleanup/tasks/{task_id}`，核父 success、真实 Meta 子与合法回执、`task.execution_id`、`task.expected_modules=["meta"]`、请求和父子绑定。部分或混合结果按[状态判定](#状态与通过判定)。 |
| 专业结果 | 当前 User 另有 `meta.cleanup_result.read` 时走 Owner GET 核计数。缺专业权限须拒专业读取，已获准的公共读取仍可用。 |
| 审计 | 以 `audit.tenant_event.read` 查 `GET /api/v1/system/tenant/audit/events?entity_type=cleanup_task&entity_id={task_id}`，核 `cleanup.scan.created` 及与终态对应的 `cleanup.completed`／`cleanup.failed`。缺权限或证据单列。 |
| Monitor 树 | 以 `monitor.execution.read` 和[独立 Owner 裁决](tasks/执行监控.md#租户执行诊断)查 `GET /api/v1/monitor/executions/by-execution-id/{execution_id}/tree`。分别核 System cleanup 父、Meta cleanup_executor 子的身份及范围。 |

权限失败或业务冲突不自动重试，所有退出均按 Owner 核零残留。历史保留或随独占部署销毁，不直接删除历史凑零。按[T4 报告](testing/T4-Online验收规范.md#报告)绑定源码、Run ID、身份、断言、失败与清理，无 Token、Secret 或敏感响应；清理失败仍判失败。HTTP 200、页面显示、夹具登记或部署销毁只证明各自事实。

Engine 重试与启动续办另核原任务、首败、Owner 结果及最终墓碑，独立重试入口仍缺。重新登记、墓碑恢复与重绑按[标准入口](addp测试与验收规范.md#三标准入口)分别查永久 ID、地址冲突、权限、版本、确认、事务、审计及实际运行，数据库约束与跨模块效果分验。

已登记 suite 的标准命令形式：

```bash
: "${ONLINE_SUITE:?须选择已登记且实际覆盖上述断言的 suite}"
make test-online ONLINE_SUITE="$ONLINE_SUITE"
```

## 十四、迁移状态

以下仅说明接线及已取得证据，固定源码、实际 Job、首败和未验项见[执行管理专题](../plan/ADDP任务执行管理统一收口专题.md)。历史 Tenant 生产准入仍阻断，[领域规则](#三职责边界)保留。

| 范围 | 当前证据及缺口 |
| --- | --- |
| 持久执行、授权与 System 协调 | 十 Owner 接线，Common／System Cleanup／IAM 有固定 T1／PG。子矩阵与整套切换仍待验。 |
| Graph | 持久取消、准入、待核清和 Cleanup 三阶段已接，Common／Graph PG 有证据。受控故障 runner 已登记，无完整 Hosted 通过；Provider 缺证仍阻断，高级恢复暂缓。 |
| Meta | 公共 runner 取代旧 Redis 及隐式索引清理。Go／PG 核精确 Engine、原用户撤权与回滚。 |
| Manager、Transfer | T1／PG 覆盖末端事务、unknown 不重发及迟到阻断。Manager 成功、对象 unknown、索引 unknown 及 Transfer 三个原生 case 各有 Hosted；Manager 迟到 writer 仅 Runner 准备。 |
| Asset、Develop、Model、Quality、Service、Standard | 公共 runner 与私有结果已接，旧 Redis 消费已移除；全 Owner 物理效果未验。 |
| 公共与专业读取 | 十 Owner 窄 GET、独立权限与 Swagger 已接。Manager／Transfer 部分原生 case 已验专业读取。System／Monitor 共享展示有单元和 Monitor PG 证据，受控浏览器仅部分，完整 Gateway／消费矩阵待补。 |
| 旧记录 | 原获准的一次性清理仅做部分只读盘点，尚未删除。实际运行体、Redis 和外部未决效果待核。 |

## 十五、已确认决策

- [来源失效及配置变化](#十生命周期事件)、[Engine 影响](#engine-删除影响模型)和[删除流程](#engine-删除工作流)维护保留、禁用、物理清理及[重新登记与恢复](../concepts/addp引擎体系图.md#engine-instance-身份与生命周期)。
- [各 Owner](#三职责边界)中可直查 [Standard 文档](#standard)、[Manager 索引与 GLB](#4-manager)、[Transfer Capture](#transfer)。[执行授权](#cleanup执行授权)维护 Tenant 准入、原用户与远端效果。
- [队列与回执](#持久队列与完成回执)、[审计](#2-审计)记录受理到收尾。重开执行、历史 Tenant 治理和新 Hosted 各须单独确认。
