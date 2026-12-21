# ADDP Cleanup（资源回收）体系规范

本文定义 Cleanup 的所有权、持久请求、执行授权、状态投影、删除工作流和验收边界。System 只协调请求与审计，Owner 才能决定并执行本域清理。Cleanup 不登记为 TaskProvider，不进入 Orchestrator 业务任务选择。

| 目的 | 入口 |
| --- | --- |
| Owner 归属 | [三、职责边界](#三职责边界) |
| 请求与领取 | [五、请求语义](Cleanup请求与授权.md#五请求语义)、[父关闭与子领取协议](Cleanup请求与授权.md#父关闭与子领取协议) |
| 结果与安全展示 | [八、结果模型](#八结果模型)、[协调关闭与模块未开始的安全展示](#协调关闭与模块未开始的安全展示) |
| 删除与历史 | [Engine 删除工作流](#engine-删除工作流)、[审计](#2-审计)、[协调状态与历史保留](#3-协调状态与历史保留) |
| 验收 | [十三、运行态验收](#十三运行态验收)、[十四、迁移状态](#十四迁移状态) |

## 一、定位

Cleanup 处理 Engine、Tenant、DataItem、来源变化后留下的事实、产物、任务绑定、缓存和外部资源。System 冻结影响与确认，Owner 只处理自己拥有的资源，逻辑清理与物理清理分开。Model LogicalTable 物化目标走独立退役命令，必须确认 ownership marker、锁逻辑表版本并执行非级联删除。

## 二、核心术语

| 术语 | 定义 |
| --- | --- |
| coordinator | System 受理请求、预建父子执行、汇总回执并审计。 |
| executor | Owner 的执行方，评估、回收和报告本域资源。 |
| logical cleanup | 从活跃路径移除或标记 `deleted`、`missing_source`、`outdated`、`disabled`。 |
| physical cleanup | 删除对象 key、PG 派生对象、向量行、缓存 key、临时文件等物理资源。 |
| artifact state | 派生产物的持久状态对象，不等同于 execution。 |
| physical artifact | 可删除的真实对象、派生表、缓存或临时资源。 |
| lifecycle event | `engine.deleted`、`tenant.deleted`、`item.deleted` 等中性事件。 |

## 三、职责边界

### 1. System

System 提供 Console／Admin UI，核操作者及 Tenant，按[持久协议](Cleanup请求与授权.md#持久队列与完成回执)冻结请求、协调并展示安全回执，按[审计](#2-审计)记录。GET 只读。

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

**搜索索引。** Manager 独占失效 Engine 搜索投影，含 Meta 已无记录的残留。scan 核完整 Tenant 索引身份及出口代次，截页、未决写入、失联或生命周期不明阻断。execute 比[原 scan 基线](#owner-原-scan-基线与严格影响比对)，复核[原用户效果授权][doc1]；未知效果不重发。

引擎只查脱敏 `GET /api/v1/system/runtime/engine-descriptors/{id}`，凭固定 Tenant Token 和 `system.engine_descriptor.read` 核 System 可见性及返回 ID。只有精确 GET 404 证明缺失。列表遗漏、403、409 及故障均不足，未知能力阻断，deleting／deleted 不给连接。来源核验记 `manager_cleanup_engine_facts`，库存及代次记 `manager_cleanup_inventory`，两者不授予效果。

手动 execute 引用的 scan 含 Meta 时须显式含 Manager，缺失返回 `409/cleanup_manager_scope_required`，须重新评估 Meta＋Manager。Meta-only scan 仍可用；Engine 删除用完整必选集合。配对后仍核 Manager 候选与效果。

**任务绑定。** 查 source 和 target 任一失效的 Engine、ResourceLocator、item ID 或 fingerprint，手动 scan 含已启用和已禁用孤儿。逻辑清理禁用并记 `binding_status=missing`、`binding_issue`；非生命周期手动物理清理可删同批定义。Engine 两种模式均保留定义、禁用并记 `missing_engine`，允许显式重绑或删除。来源状态不写 `last_execution_status`，原最近执行摘要保留。

瓦片删除只按 `manager.vector_tile_cache.storage_ref` 定位单个 PMTiles 对象。禁止从 Meta attributes 或固定 MinIO prefix 推测位置。源数据、源业务表及原有索引、Meta facts、System 引擎配置、自动识别的外部 3857 视图／表／索引均排除。

**效果与围栏。** 原 scan 绑定 Tenant、User、索引身份与候选摘要，execute 拒绝目标、版本或出口漂移。任务按规范 bindings，Embedding 按自身配置。索引操作绑定准确 C／attempt、物理索引、代次及 Tenant＋Engine。投递未知、重启、失租或终态回滚均保留 hold；普通维护队列不能派发 Cleanup。PG 投影只用远程准备／入队前观察的代际。清理、代际推进、结果与回执同事务。准确目标先登记、锁外调用，未核清保持隔离。

快照和目标按原始 JSON 字节存文本列，摘要绑定 execution／attempt／lease。PG 查询表达式可转换，持久快照不重排。生成已成功或未知结束后，原凭据仍有效也禁止再写。

**生成占用。** 授权准备被拒且无 attempt、lease、已绑定 EA 或写操作时，与失败同事务释放准确占用，保留用户来源。新人工领取只可在 Task 锁内收敛该占用，不重放旧执行。已领取、已绑定或有操作／证据不足时继续用未知写入围栏。

**GLB。** `Released=true`、`Watch=false`、`Cleaned=true` 仅作审计。逐项核 Tenant／execution／attempt／对象，且无 pending、garbage 或 input_cleanup_pending，才排除未完工作。原执行→Task→产物加锁，末尾重核 lease；无执行的后台清理只按产物→目标控制。远端调用锁外。验证合法清单删除、未结束／Watch／unknown 拒绝及同任务真实 PG 竞争无 40P01。

### 5. Transfer 和其他模块

各模块只治理本域资源。下列 Tenant 条款描述领域策略；当前准入见[Cleanup执行授权][doc1]。普通 scan 不把整个租户的业务定义或状态列作孤儿。

#### Transfer

Engine 删除按已确认范围扫描引用该 Engine 的 `transfer.transfer_tasks`（source／target endpoint locator）。两种模式都保留定义，成功事务才禁用、清下次调度并恢复 idle。未知效果保留原开关，既有停止意图和围栏继续阻断 producer，不写成功回执。`enabled` 只管调度，无调度 continuous 初始为 false，手动启动不改变它。无可信原用户的独立 `engine.deleted` 不执行；历史／closed Tenant 阻断。直接删任务走独立当前用户授权，普通 scan 不枚举全部任务。

**捕获资源。** 按 `task_id + capture_generation` 精确治理已登记的 ADDP-created connector、slot、publication、Infra Kafka CDC topic 与 group。slot／publication 还须原生身份完全匹配，不按任务名、topic prefix 或库名猜。共享 Connect config／offset／status topic、broker 数据和 ACL 基础配置归 Infra。Cleanup 不删目标业务表／行／文件／对象、`addp_transfer.apply_positions`、公共执行历史及 System 审计；其他 Owner 登记的产物由该 Owner 处理。

**Kafka 缺失证明。** 删除响应须匹配原非空 group，缺失只认 `GROUP_ID_NOT_FOUND`，或完整 DescribeGroups 的 `State=Dead` 且 protocol type／protocol／members 均空。漏项、错对象、权限、传输错误或其他状态不成立。观察最长 10 秒并受授权／租约更早截止，只用于合法删除响应之后，不重发、不用列表、不能核清 unknown 或证明旧运行体停止。[固定 Redpanda 缺失描述](https://github.com/redpanda-data/redpanda/blob/v24.3.18/src/v/kafka/protocol/describe_groups.h)。

**停止与收口。** continuous claim 保存 invocation，原 Run 返回才证明停止。超时、取消、失租或离线均不足，迟到证明只追加原事实。CDC stop 与 Cleanup 共用 task／generation／资源版本／目标的准确操作登记，只依原明确回执核清，unknown 不重发，收口不自动开 producer。未决操作及 pending／running bounded 均阻断；围栏导致启动／恢复失败为 `409/transfer_cleanup_unresolved`，直接任务删除的外部失败为 503。任务状态、专业结果和回执同事务。[执行与连接授权][doc1]。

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
  UI[Console / Admin UI] --> S[System coordinator]
  S --> P[持久父 pending]
  P --> M[Meta]
  P --> G[Manager]
  P --> T[Transfer]
  P --> O[其他 Owner]
  M --> R[标准完成回执]
  G --> R
  T --> R
  O --> R
  R --> S
```

## 五、请求语义

按目标身份、权限和操作类型核对请求，区分删除、清理与恢复。

<a id="持久队列与完成回执"></a><a id="父关闭与子领取协议"></a><a id="准入事实与时刻"></a><a id="锁顺序与提交规则"></a><a id="未领取子项的终结规则"></a><a id="commonsystemgraph职责核对"></a><a id="cleanup执行授权"></a><a id="executor-参与范围"></a><a id="engine-删除影响模型"></a>[Cleanup请求与授权](Cleanup请求与授权.md)

## 六、scan 与 execute

| 触发 | 范围 |
| --- | --- |
| `manual` | 当前 Tenant User 发起，scan／execute 需 `system.cleanup.execute`，读任务及历史另需 `system.cleanup.read`。Tenant 取 AuthContext，确认或管理员称谓不授权。Platform 不能发起租户回收；全局回收另定 Scope、Permission 和审计。[授权上下文](addp授权上下文规范.md#五权限计算) |
| `event` | 默认只读评估或低风险状态标记；记录 cause_event，执行须满足[效果授权][doc1]。 |
| `scheduled` | 用于残留及漂移审计，持久协议不创建定时消费者。自动物理回收仅限确定性缓存、超保留期或明确授权低风险资源；其他删除须用户确认。 |

`scan` 报候选、风险及预计空间，无删除、状态标记和缓存失效。Owner 管诊断缓存过期。`POST /api/v1/system/admin/cleanup/execute` 只引用同 Tenant 成功的普通手工 scan，按 `based_on_scan` 冻结范围及参与者并另建执行。幂等见[任务 API](#system-页面与任务-api)。

execute 要 `confirmed=true`；`physical_cleanup` 或 `risk_level=high` 另提交 `CONFIRM`。手动物理须选 `external_artifact_policy=delete|abandon`，逻辑模式拒绝该字段。delete 处理已登记产物；abandon 仅用于不可访问的外部产物，记 `abandoned_external`，对象可能仍在。System 将策略随新请求、父子输入及审计保存，保留原 scan，审计不保存确认原文。

### Owner 原 scan 基线与严格影响比对

<a id="Owner原scan基线与严格影响比对"></a><a id="owner-原-scan-基线与严格影响比对"></a>

原 scan 保存 Owner 摘要、候选 ID、版本、Tenant、Engine、User、source／target 和清理模式。execute 前、外部操作后和最终提交前都逐项严格比较。范围减少、版本变化、候选新增、配置变化或 Owner 结果缺失均拒绝旧确认。未知不重发、不用最近状态替代。

## 七、清理模式

- `logical_cleanup`：禁用、归档、标记 `missing_source/outdated/deleted`，保留审计、历史执行和可重绑事实。
- `physical_cleanup`：只删当前 Owner 物理资源，先子后父、先效果后状态，按 `storage_ref` 和绑定版本定位。业务源、公共执行历史、System 审计和其他 Owner 资源排除。
- 任何模式都不得因 TTL、终态、进程退出或容器删除宣称外部效果已停止。

## 八、结果模型

Cleanup 父／子 execution 保留标准状态、attempt、lease、deadline、模块、scope、错误分类和类型化 `cleanup_receipt`。Owner 专业结果与公共安全 DTO 分离，不能把原始 SQL、路径、凭据、响应体、私表字段或业务数据塞入通用结果。

### 状态与通过判定

只有 Owner 回执、公共状态、物理回读和清理记录共同闭合才能通过。`pending`、`running`、`unknown`、取消、超时、部分结果和清理失败不得转为成功。`completed` 只说明本 Owner 的定义范围，不证明外部引擎、进程或业务数据已停止。

### System 页面与任务 API

System 只展示当前 User、Tenant 和 Permission 可见的父状态、参与范围和已授权摘要。GET 不写状态、不修复、不重试；权限或版本变化清空旧详情。

### Owner 专业结果读取

<a id="Owner专业结果读取"></a><a id="owner-专业结果读取"></a>

Owner 通过精确窄权限读取自己的专业结果。第一方 Tenant User 需 owner read permission，服务身份不能扩大范围。缺少结果、Owner 不可达或响应不闭合时返回固定错误，不返回部分计数或旧缓存。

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

### 1. Monitor

<a id="1-Monitor"></a><a id="1-monitor"></a>

Monitor 只读授权后的标准 execution 事实，不能把任意 `cleanup_result` metadata 当回执。通用列表不增加 Cleanup 私有筛选，安全 DTO 不包含原始配置、专业结果或业务数据。[执行监控规范](tasks/执行监控.md#租户执行诊断)

### 2. 审计

<a id="2-审计"></a>

审计保存操作者、Tenant、scope、cause、based_on_scan、确认、父／子 execution、终态和失败模块。至少保留 `cleanup.scan.created`、`cleanup.execute.created`、`cleanup.execute.confirmed`、`cleanup.completed`、`cleanup.failed`。审计归因不替代执行授权。

### 3. 协调状态与历史保留

<a id="3-协调状态与历史保留"></a>

请求、回执、专业结果和待核清事实首期不自动物理删除。概览、事件和审计遵循各自留存规范。历史清理须先核活动运行、Redis、外部未决效果和精确引用，不导入旧记录、不触发重试。

## 十、生命周期事件

事件只带中性身份和上下文。事件可触发幂等 scan 或失效记录，高风险删除必须进入持久 Cleanup 并显式确认。

| 事件 | 处理 |
| --- | --- |
| `engine.deleting/disabled` | 冻结新绑定和执行，Owner 评估、禁用或回收本域产物。 |
| `tenant.deleted` | 按历史 Tenant 归属清理，closed Tenant 或无可信 User 阻断。 |
| `item.deleted` | 产物标记 `missing_source` 并从活跃查询隐藏，缓存按 Owner 策略清理。 |
| `source facts changed` | 比 source version，标记 `outdated`，不直接物理删除。 |
| `config version changed` | 比 config version，标记或复扫，不伪装为来源删除。 |

### Engine 删除工作流

<a id="Engine删除工作流"></a><a id="engine-删除工作流"></a>

唯一顺序：

```text
active/disabled → 只读影响 scan → 用户确认 → deleting
→ 权威复扫并比对 digest → cleanup execute → 全部成功 → deleted 墓碑
```

scan 只读、有期限、绑定 Tenant／Engine／User 和必选 Owner。进入 deleting 后冻结新绑定、改绑、更新和执行，但保留连接与凭据供回收。摘要变化、必选 Owner 不可用、外部未决或清理失败均保留 deleting，不自动重试。deleted 保留永久 ID、Tenant、类型和审计，不占地址；新实例使用新 ID，显式恢复原 ID 必须核权限、版本、连接、确认和地址冲突。[引擎身份契约](../concepts/addp引擎体系图.md#engine-instance-身份与生命周期)

### Standard 被引用资源删除工作流

Standard Domain／Element／Metric 由 Standard 协调 Model 引用屏障。冻结 `(tenant_id, resource_type, resource_id)` 后，存在引用返回 409 并恢复，只有无引用才硬删除。不能以一次 HTTP 查询、跨 schema 外键或读取私表替代权威屏障。

## 十一、与任务体系的关系

<a id="十一与任务体系的关系"></a>

scan 和 execute 写入 `common.task_executions`，execute 以 `based_on_scan` 关联冻结输入，供监控、审计和排障。Cleanup 不声明 TaskProvider capability，不进入 Orchestrator 选择或业务编排。

## 十二、禁止规则

- 不跨 Owner 操作私表、对象、bucket、prefix 或物理产物。
- 不把失败、unknown、超时、取消、清理失败或页面显示写成完成。
- 不用列表遗漏、旧缓存、TTL、容器退出、lease 失效或 deployment down 证明外部效果已停止。
- 不自动扩大 scope、不重发未知外部操作、不借用其他 Owner 的证据。

## 十三、运行态验收

<a id="十三运行态验收"></a>

按 [Owner 补充门禁](testing/Owner补充门禁.md#graphcleanup-执行管理最小验证矩阵)、[T4 Online 验收](testing/T4-Online验收规范.md)和各 Owner 专项核对固定源码、真实 Run／Job、身份、预算、错误、回执和清理。T1／PG／浏览器／Hosted 分层，未执行、取消、跳过、失败和证据不完整均单列。

最小矩阵包含：Platform 与跨 Tenant 403、Meta-only scan 与 execute 配对拒绝、父／子 execution 绑定、Owner 专业 GET 权限、审计事件、Monitor 树安全投影、真实零残留和 Engine 删除墓碑。HTTP 200、页面显示、夹具登记或部署销毁只证明各自事实。

## 十四、迁移状态

<a id="十四迁移状态"></a>

| 范围 | 结论与缺口 |
| --- | --- |
| 持久执行、授权和 System 协调 | 十 Owner 接线及 Common／System T1／PG 已有证据，整套切换仍待验。 |
| Graph | 三阶段准入、取消和待核清已接，完整 Hosted 仍待验，Provider 缺证继续阻断。 |
| Meta | 公共 runner 覆盖精确 Engine、原用户撤权和回滚，专业 Hosted 另列。 |
| Manager、Transfer | T1／PG 覆盖事务、unknown 不重发和迟到阻断，部分原生 Hosted 已有结果；迟到 writer 仍待验。 |
| 其他 Owner | 公共 runner 与窄结果读取已接，全部物理效果未完成统一 Hosted 矩阵。 |
| 旧记录 | 获准的一次性清理只做部分盘点，活动运行体、Redis 和外部未决效果仍待核。 |

## 十五、已确认决策

Engine 删除保留、禁用、物理清理、墓碑恢复与重新登记相互独立。地址冲突和权限不足返回固定错误。Owner 管资源和专业回执，System 持久化请求、协调父子任务并审计，Common 不重复保存结果。队列、回执、审计、留存与 Hosted 分别取证。新执行、重开历史和高风险删除均不自动触发。

[doc1]: Cleanup请求与授权.md#cleanup执行授权
