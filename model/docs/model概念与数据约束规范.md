# ADDP Model 概念与数据约束规范

## 一、模块边界

Model 是 Tenant 级数据架构事实 Owner，管理实体、关系、逻辑表、数仓分层、维度层级和指标实现。Standard 拥有业务域、数据元、码值集和指标定义语义，Model 只保存经过 API 验证并在审批时冻结的引用。Develop 负责计算写入，Quality 负责数据校验，Orchestrator 负责依赖与调度。

逻辑 `string` 统一映射为 PostgreSQL `VARCHAR(n)` 或 `TEXT`，`decimal` 统一为 `DECIMAL(38,18)`／`NUMERIC(38,18)`。历史执行和指标依赖快照不改写，版本或依赖漂移必须重新审批或发布。

DimensionHierarchy 已归 Model，Standard 不再保留旧层级表、API、权限或 `LogicalField.hierarchy_id` 并行路线。MetricDefinitionRevision 只描述业务语义，MetricImplementation 保存来源、粒度、维度、过滤、可执行表达式及冻结的指标定义修订。旧 `derivation_config` 路径删除。

### 企业目录接入边界

Catalog 通过变化流读取 Entity、LogicalTable 和关系的稳定身份、名称与状态摘要。Model 自有属性、字段、物理目标、生命周期、维度层级、指标实现和专业关系，Catalog 不回写 Model。专业关系只查询本地权威表，按当前 User 与精确 Permission 返回一跳事实。

PG 触发器只追加 `model.catalog_resource_changes`，Catalog 用 opaque cursor 增量拉取，不轮询全表。不可达只造成滞后，不阻断 Ready。目标表 DDL 预览只读，真实建表走独立结构操作。

### 目标物理表建表

`logical_table_materialization` 直接以已审批 LogicalTable 为定义，任务 ID 即表 ID，不引入物化组、prepare/seal/publish 或并行批次。

- 目标由 `target_parent_locator + target_name` 唯一确定，跨租户数据库唯一约束拒绝冲突。清空或显式改配才释放，不抢占。
- 受理、领取、执行和结果均使用 `common.task_executions`，携带父版本、精确 read+ddl 授权和 lease。过期失败不重放，人工重试新建 execution。
- 目标库事务内只允许缺表创建，已有表必须属于当前逻辑表且结构完全一致。禁止自动 ALTER、替换或删除他人表。
- 物理标记包含随机所有权令牌、结构指纹和创建 execution。标记缺失、目标漂移或令牌不符均拒绝校验和删除，不自动接管。

Develop 只消费已存在的正式输出表，Quality 只读正式表，Orchestrator 负责可选建表步骤。逻辑表删除要求草稿、版本匹配和显式移除物理目标，历史 execution 只作审计。

## 二、授权边界

`model.*` 仅 Tenant Scope。User 需 `tenant.data_architect` 及动作权限，`tenant.graph_runtime` 只读 Graph 所需实体关系，`addp-catalog` 只读变化流，`addp-model` 只读 Standard 引用并写 Model，`addp-standard` 只做引用删除协调。Permission Guard 只判断候选能力，Repository 和 Service 仍核每个资源、子资源和 Tenant 归属。

## 三、聚合与引用

Entity 聚合包含 EntityAttribute，EntityRelation 是连接两个 Entity 的独立事实。LogicalTable 聚合包含 LogicalField、TableRelation、DimensionHierarchy 和概念实现映射。MetricImplementation 是独立聚合，显式绑定来源事实表、指标定义和维度关系。

概念实现映射是唯一跨层语义事实，使用 `represents|derives_from`、`direct|derived` 和 `same|inverse`。写入完整替换、锁父版本、只允许草稿修改。引用必须来自当前 Tenant 的已审批 Entity、Attribute 和 Relation，版本漂移或端点不闭合拒绝。映射不复制字段、不执行加工、不因上游变化自动改写下游。

DWLayer 是 Tenant 事实，LogicalTable 只引用已存在层。跨 Standard Schema 引用先经 Standard API 验证，再在本地写事务内锁删除屏障，禁止网络调用持有 Model 行锁。

### 维度历史策略与字段角色

`scd_type` 只声明历史策略，不自动生成字段、DDL 或加工。`field_role` 只表达字段用途，不代替 TableRelation。调整任一声明不自动创建、删除或改写关系。

### 与数据质量的边界

Model 管结构约束，Standard 管可复用值约束，Quality 管检查方案、阈值和问题治理。`nullable=false`、主键、foreign key 等只从同一数据库快照派生为只读 `structural_constraints`，不建第二规则表。`grain_description` 是说明，主键组合由 `is_pk` 事实决定。

### 数据元修订冻结

草稿只保存 `element_id`，审批时在同一时点解析并冻结 `element_revision_id`。缺修订时整次审批失败且无副作用。审批后的 DDL、目标、质量和历史展示使用冻结修订，不动态跟随 Standard。退回草稿清空冻结修订，再次审批重新解析。前端不能写修订，也不能以当前修订替代历史修订。

### Standard 引用删除屏障

Model 为 `(tenant_id, resource_type, resource_id)` 维护 `open|frozen|deleted` 屏障。写引用和删除协调以固定顺序锁屏障、资源和集合版本，状态不是 `open` 就拒绝。Standard 删除先进入 `deleting`，完成 Model 冻结与权威扫描后才硬删除，失败保留协调记录供补偿。`deleted` 不可逆，不能在恢复失败时绕过屏障。

## 四、生命周期

Entity 与 LogicalTable 只有 `draft`、`approved`。只有草稿可编辑，审批须有完整属性／字段和主键。已审批修改必须显式退回草稿，详情、引用、DDL 预览均只读。

`PUT` 是完整替换，缺失可空字段即清空，必填字段缺失返回 400。页面脏状态按保存基线比较，不因打开／关闭未修改弹窗或异步引用加载变脏。审批、退回和物理目标操作成功后必须重新读取聚合。

### 完整更新语义

维度层级、成员、关系和映射只走各自聚合入口。写请求携带主体 `version`，服务端按 Tenant、状态、归属和父版本 CAS。不得用 query、Header 或服务端补版本，也不得用删除后重建模拟编辑。

### 并发版本与聚合写入

所有可变主资源具备服务端版本，旧版本返回 `409 resource_version_conflict` 且无子项、关系、映射或回收副作用。事务内先锁版本与归属，再写子项、关系和集合 revision。网络调用必须在事务外完成。

### 指标实现独立修订

指标实现版本独立于 MetricDefinitionRevision。来源、计划、投影、过滤、维度和编译器身份冻结为依赖摘要，消费方必须显式选择确定修订，不能自动选最新版。重绑、发布、撤回和删除均核实现版本与事务 CAS。

#### 数据库无关计划与修订

Plan 不携带数据库方言或物理连接。参数声明、允许值、标签和投影一并冻结，编译器按确定身份读取。依赖漂移、来源替换、字段投影变化或权限不足均拒绝执行，不重算、不补填、不动态改写汇总分母。

### 请求与过滤参数约束

跨资源 ID 必须为正整数，可选引用只允许 null 或正整数。`sort_order≥0`，层级从 1 开始，长度大于 0。过滤值、状态、类型、分层和参数定义由 HTTP、Service 与数据库共同校验，未知值返回 400，数据库唯一冲突映射为具体 409。

### API 异常矩阵

| HTTP | 语义 | 示例 |
|---|---|---|
| 400 | 请求、ID、过滤或审批前置无效 | `invalid_request`、`invalid_id` |
| 401 | 无认证上下文 | `authentication_required` |
| 403 | 缺少 Permission | `permission_denied` |
| 404 | 当前 Tenant 中目标不存在或被隐藏 | `entity_not_found` |
| 409 | 版本、唯一性、状态或删除屏障冲突 | `resource_version_conflict`、`standard_reference_deleting` |
| 503 | Standard 引用校验不可完成 | `standard_service_unavailable` |

前端只按 `error_code` 分支，不解析本地化文案。Standard 明确 404 才映射引用不存在，其他上游失败不能伪装为 404 或通用 500。

## 五、Mermaid 与 DDL

Mermaid 唯一格式是包含单个 `mermaid` fenced block 的 Markdown，元数据声明 `addp.model.er/v2`。裸 `.mmd`、v1 数字 ID 和全量替换路线删除。

导入先预览再确认，按稳定 `code` 增量创建草稿，现有实体、属性和关系不因文档缺失而删除。同编码定义冲突时拒绝提交。预览绑定 `model.entity_model_revisions.revision`，确认时在同一事务锁定并校验 revision，冲突返回 409，任何写入失败整体回滚。

导出按业务域边界返回 Entity、Attribute 和域内关系。跨域展开只用于查看上下文，不改变交换成员。非空 `domain_code`、`element_code` 由 Standard 唯一 API 精确解析，不能按显示名猜测。所有可编辑字段必须在交换文档中完整表达。

Cleanup 是内部生命周期写入，仍须锁资源、推进 version 和集合 revision。物理目标只接受 `target_parent_locator`、`target_name`，不接受 `partition_by` 或任意 SQL 扩展。当前 DDL 只支持 PostgreSQL/PostGIS，其他引擎可保存配置但必须明确拒绝建表操作。

## 六、完成条件

- 所有写操作有 Tenant、领域不变量和并发测试。
- 聚合删除、Mermaid 导入和 physical cleanup 在事务内完成。
- Schema 使用版本化 migration，不在启动时 AutoMigrate。
- API、Swagger、前端和跨模块客户端同步稳定错误码。

### 生命周期操作与编排入口

`approved → draft` 唯一入口是退回草稿；确认解除审批与修订冻结，但不改物理表。物化任务由 Orchestrator 编排，已删除任务只保留审计。

### 建模导航与物理目标操作入口

公开入口依次为业务实体、实体关系图、数仓分层、逻辑表、指标实现和维度建模。逻辑表详情以 `tab=physical-target` 管理目标，以 `tab=relations` 管理关系，以 `tab=concept-mappings` 管理概念映射。指标实现使用 `/modeling/metric-implementations/:id?revision_id=` 定位确定修订。路由静态登记不代表跨模块验收。

维度关系唯一编辑入口是事实表详情页签，关系写入共用父版本。ER 图的 `domain_id`、`related=1` 和全域选择只影响展示范围，不改变权限或导出边界。指标实现不另存业务域，来源域与 Standard 适用范围分别展示。

#### 指标明细结果（2026-09-18）

`result_kind=details` 只允许 `count_distinct` 明细计划。汇总和明细共享修订、依赖、权限与冻结包，不改变原指标分母，不动态补零。Service 固定消费一种结果种类，Workbench 以独立明细组件和现有 Selection Binding 读取。模型、Service 和 Workbench 的现有门禁分别验证计划冻结、权限、分页和选择绑定，不能外推跨请求一致性。

## 业务域总览与五类标准接入

五类标准资源按稳定身份进入 Catalog，定义与修订由 Standard 拥有。Model 保存引用和冻结版本，不复制名称、治理、责任、关系或修订内容。跨模块读取按当前 User、Tenant、精确 Permission 和本地事实去重。
