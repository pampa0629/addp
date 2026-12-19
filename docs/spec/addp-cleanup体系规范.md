# ADDP Cleanup（资源回收）体系规范

本文定义 Cleanup 的所有权、持久请求、执行授权、状态投影、删除工作流和验收边界。System 只协调请求与审计，Owner 才能决定并执行本域清理。Cleanup 不登记为 TaskProvider，不进入 Orchestrator 业务任务选择。

| 目的 | 入口 |
| --- | --- |
| Owner 归属 | [三、职责边界](#三职责边界) |
| 请求与领取 | [五、请求语义](#五请求语义)、[父关闭与子领取协议](#父关闭与子领取协议) |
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

<a id="三职责边界"></a>

| Owner | 清理范围 | 明确排除 |
| --- | --- | --- |
| System | 请求、父子执行、确认、审计和安全投影 | Owner 私表、业务数据和物理产物 |
| Meta | `meta_node`、`meta_item`、扫描任务、锁、执行残留和本域 PG 投影 | Manager 派生缓存、System 审计 |
| Manager | 预览、瓦片、向量化、COG／3D Tiles／GLB／COPC／PPTX／PDF 快显、TaskProvider 绑定和搜索投影 | 源数据、System 引擎配置和外部业务表 |
| Transfer | 任务定义、CDC connector／slot／publication／topic／group 等本域捕获资源 | 业务表、公共 Kafka 配置、执行历史和 System 审计 |
| Service | query／graph／tile service 及其图层状态 | 外部 registered service、端点、静态 PMTiles 和业务源 |
| Quality | 规则应用、检查任务、问题和领域工单状态 | 源表、Standard 定义和公共执行历史 |
| Develop | dev task 运行时绑定、任务归档和调度状态 | Notebook、源业务数据和输出对象的常规删除 |
| Graph | knowledge graph、build task/material/review、本体及本域 PG 状态 | 首期 Neo4j 数据、外部材料和其他 Owner 状态 |
| Asset | 资产、目录、组件、申请、授权、评价和内置类型 | Catalog、已发布端点及非 Asset-owned 索引 |
| Model | 实体、逻辑表、字段、关系、维度、指标实现和分层 | Standard、外部物化表和业务域资源 |
| Standard | 业务域、术语、数据元、码值、单位、指标、文档及修订 | Model 维度、Security 分类和引用方状态 |
| Security | 纳管、敏感发现、保护策略／投影、回执和 Security 审计 | Meta、Catalog、Standard、Owner 资源和源业务数据 |

所有 Owner 都须按精确 `storage_ref`、绑定版本、Tenant、User 和 Engine 事实定位，不按名称、prefix、路径或最近状态猜测。未知外部效果、失租、在途操作和权限不足均阻断执行。

### Transfer

Engine 删除只扫描直接绑定的 source／target endpoint locator，保留任务定义并停调度。CDC connector、slot、publication、topic、group 必须由 `task_id + capture_generation` 和原生身份精确匹配。共享 Connect 配置、broker 数据、ACL 和目标业务数据不归 Cleanup。

Kafka 缺失只认合法 `GROUP_ID_NOT_FOUND` 或完整 `DescribeGroups` 的 Dead 空组。停止必须有原 invocation 的实际终止证明，租约失效、超时、取消或进程退出不足以证明停止。未知外部结果不重发，未决操作和 `pending/running` bounded execution 阻断删除。

### Service

Engine 范围将命中的服务置为 `inactive`、记录 `missing_source` 并禁用动态图层。Tenant 物理清理只删除 Service-owned 定义和图层状态，不删除外部服务、PMTiles、缓存或业务源。

### Quality

Engine 或 Tenant 清理先锁定命中的规则应用、检查任务和问题，确认无活动 execution 后再禁用规则、忽略工单或删除本域状态。任何写入失败或状态变化整笔回滚。

### Develop

Engine 影响只报告可重绑引用，重绑保留 locator 并清除旧节点／条目。Tenant 逻辑清理将任务归档并停调度，物理删除需用户显式授权，保留公共 execution。

### Graph

Engine 影响归档命中图谱与构建材料，本体、审核和外部数据保留重绑或显式删除。活动构建、审核或未知外部效果阻断。Graph 取消、锁序和实际停机按 [Graph 构建契约](tasks/模块任务契约.md#graph-与-cleanup-准入)执行。

### Asset、Model、Standard、Security

Asset 先消费申请／授权和子状态再删除资产层级。Model 先删除指标实现、维度、关系和字段再删除逻辑表／实体。Standard 先处理文档修订与 `file_key`，物理对象按 `standard` 逻辑区域清理。Security 先终止纳管和投影并等待 Owner `release` 回执，不能把投影缺失解释为“未纳管”。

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

请求只包含中性字段：`task_id`、`action`、`tenant_id`、`expected_modules`、`based_on_scan`、`cleanup_mode`、`trigger_type`、`cause_event`、`requested_by`、`requested_at` 和中性 `context`。不得携带私表名、bucket／prefix、删除 SQL 或 Owner 私有开关。

### 持久队列与完成回执

<a id="持久队列与完成回执"></a>

唯一持久队列为 `common.task_executions`。System 在同一事务冻结请求、身份、范围、确认和参与 Owner，预建一个 System 父 `pending`，每个 Owner 一个 `source=system`、`parent_execution_id` 绑定的子 `pending`。同一父／模块至多一个子，scan 与 execute 不合并不同意图。

Owner 只能领取自身子执行并在同一事务提交类型化完成回执、终态和专业结果。父恢复只重新汇总，不重置已开始子项。缺少 lease、版本、来源或权限时失败并保留首败。execute 必须绑定有效 scan，不能从列表或旧快照推断影响。

### 父关闭与子领取协议

<a id="父关闭与子领取协议"></a>

候选发现不加锁。真正领取按 `P → C → Owner` 顺序取得精确行锁，所有必需锁取得后重新核验数据库时间、父 deadline、Tenant、User、cause、scope 和 `based_on_scan`。已领取子项不反向取父锁。

父未到 deadline 且 lease 有效时，临时失联只等待。父永久关闭时，未领取子项可由 Owner 原子提交安全拒绝，不能伪造未开始或关闭证明。已领取、已运行、有外部效果或证据不全的子项保留未知／失败，不自动重放。

#### 准入事实与时刻

领取依据是当前事务可见的持久事实，不采用缓存或轮询时间。`started_at`、attempt、lease、deadline 和提交时间分别保留，未开始不填 0 秒。

#### 锁顺序与提交规则

Owner 事务先锁精确父／子／领域行，再提交状态、回执和审计。外部调用在锁外进行，返回后重新取得原锁并检查版本。失败或清理不完整不得覆盖原始失败。

#### 未领取子项的终结规则

只有合法父终态或已到固定 deadline 且 Owner 原子提交的安全拒绝，才可把未领取子项终结为拒绝。`pending`、列表遗漏、旧父状态和超时轮询本身都不足。

#### Common／System／Graph职责核对

<a id="Common／System／Graph职责核对"></a>

Common 只提供队列、lease、状态枚举和安全回执原语。System 负责受理、父关闭和审计。Graph 负责领域构建锁、取消和核清。三者不互写 Owner 私表，也不把 Graph `kg_build` 的取消语义推广为 Cleanup 子项拒绝。

### Cleanup执行授权

<a id="cleanup执行授权"></a>

通用 Cleanup 需要当前 Tenant User、`system.cleanup.execute` 和原请求的精确 scope。Engine 删除需要 `system.engine.delete`、当前版本和显式确认。Owner 运行时必须按持久 `cause_event`、父／子 execution、attempt、lease、Tenant 和原用户资格复核，不接受旧 token、缓存、列表或服务身份冒充。

Manager、Transfer、Graph 等专业效果还需各自 Owner read／execute 权限和实际外部操作授权。closed Tenant、历史主体、缺失原用户、scope 漂移、确认摘要变化或不可核清外部效果均阻断。

### executor 参与范围

参与范围由 `cause_event`、当前租户、Engine／Item／Task 绑定和 Owner 清单冻结。Engine 删除使用必选 Owner 集合，Meta-only scan 不能直接 execute。未知 Owner、缺少执行消费者或 scope 变化必须失败，不自动扩大范围。

### Engine 删除影响模型

Manager、Meta 和直接绑定的 Owner 只报告当前可证明的影响。列表遗漏、403、409、网络故障或旧索引不证明不存在。每次 execute 比对原 scan 的 source／target、版本、出口和 digest，变化即阻断。

## 六、scan 与 execute

scan 是只读影响评估，不关闭准入、不取消运行、不写清理结果。execute 必须引用 scan、显式确认和固定影响摘要，先在数据库内关闭精确范围，再锁外调用 Owner／外部系统，最后重取锁核版本并执行本域物理清理。超时、取消、失租、unknown、未决审核和活动执行均保留围栏，核清后须显式新 execute。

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

<a id="协调关闭与模块未开始的安全展示"></a>

安全投影只允许 `closed_unclaimed`、`closed_rejected`、`rejected_unstarted` 三个说明码。它们不是 execution 状态，也不进入状态统计。

- `closed_unclaimed`：父已合法关闭，子仍为 attempt 0、pending，并有正式未领取证明。
- `closed_rejected`：Owner 已原子提交未领取 failed 拒绝，且无 started／运行耗时。
- `rejected_unstarted`：只有子可读且自身足以证明 Owner 已拒绝时使用。

仅看到 deadline、pending、列表遗漏或旧缓存不能生成任何安全说明。父或子失权、响应不完整、出现新 Owner、发现曾运行或有外部效果时清旧投影并展示真实状态。

#### 读取与裁决边界

先核身份、Tenant、Permission 和父归属，再按同一 User 逐 Owner 裁决。必须得到完整的父／子绑定、Owner 范围和版本；未经裁决的 Owner、部分列表和历史缓存均失败或省略。

#### 同一次读取的处理顺序

1. 校验身份、租户、权限和父绑定。
2. 事务外取得各 Owner 的窄范围授权。
3. 用同一短只读快照读取父、子、冻结绑定和观察时刻。
4. 先过滤不可读项，再验证未运行／拒绝证明，最后生成闭合投影。任何非法响应清除旧视图。

#### 唯一安全投影

`cleanup_admission` 固定为 `addp.cleanup-admission-view/v1`，仅含 `schema`、闭合 `state`、必要 `basis` 和 `observed_at`。不开放路径、URL、模块清单、回执、私有 context、运行体或授权引用。

#### 观察变化与Graph领域含义

<a id="观察变化与Graph领域含义"></a><a id="观察变化与graph领域含义"></a>

每次读取重新授权并整体替换旧快照。Graph 子项未开始只说明该子执行，不能推断构建、审核、远端停止或核清。父失权、身份切换、失败或迟到响应清旧标签。

#### 界面、失效与职责

切 Tenant、User、execution 或代际时清除旧结果。401／403／404、Owner 503 或非法 DTO 停止刷新，不自动补读。System、Monitor、Common、共享前端和 Swagger 使用同一安全投影。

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

<a id="十五已确认决策"></a>

- Engine 删除保留、禁用、物理清理、墓碑恢复和重新登记各自独立，地址冲突和权限不足返回固定错误。
- Owner 负责本域资源和专业回执，System 负责持久请求、父子协调和审计，Common 不保存第二套 Cleanup 结果。
- 队列、回执、审计、历史留存和 Hosted 验收必须分别取证。新执行、重开历史和高风险删除不自动进行。
