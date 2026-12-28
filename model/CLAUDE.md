# Model 模块 CLAUDE.md

Model 是 Tenant 级建模事实 Owner，管理实体、关系、逻辑表、维度层级、物理目标和指标实现。Standard 拥有业务域、数据元、码值和指标定义语义；Catalog 只读同步摘要；Develop 写入计算结果；Quality 校验数据；Orchestrator 编排依赖和任务。详细契约以[Model 概念与数据约束规范](docs/model概念与数据约束规范.md)为准。

## 模块概述

Model 只保存经过 API 验证、并在审批/发布时冻结的引用和版本。跨模块读取按当前 User、Tenant、精确 Permission 和资源归属核验，不复制 Standard 名称或修订内容。

## 目录结构

```text
model/
├── backend/       API、领域服务、Repository、迁移
├── frontend/      建模、关系、指标和物理目标页面
├── authorization/permissions.yaml
└── tests/         Go、PostgreSQL、MySQL、前端和隔离门禁
```

## 当前数据库表结构

### `model.entities` — 业务实体

保存实体身份、租户、状态、版本和领域引用。只有 draft 可编辑，approved 只能退回草稿后修改。

### `model.entity_attributes` — 实体属性

属于 Entity 聚合，保存字段、nullable、主键、数据元长期引用和审批冻结的 `element_revision_id`。不允许子项绕过父版本写入。

### `model.entity_relations` — 实体关系

独立关系事实，端点、类型和租户需闭合。创建/更新/删除锁定变更前后实体，版本冲突无副作用。

### `model.logical_tables` — 逻辑表

保存逻辑表、类型、DWLayer、生命周期、物理目标和版本。`fact|dimension|entity` 由当前规范校验，DWLayer 是租户事实，不使用前端固定枚举。

### `model.logical_fields` — 逻辑表字段

属于 LogicalTable，保存列名、类型、nullable、主键、数据元引用和冻结修订。PUT 为完整替换，缺失可空字段即清空。

### `model.dimension_hierarchies` / `model.dimension_hierarchy_levels` — 维度层级聚合

层级和成员只引用同一逻辑表字段，`level_num` 从 1 开始。Standard 不再拥有并行层级表或 API。

### `model.table_relations` — 逻辑表间关系

关系归事实侧逻辑表，目标维度和字段须同租户、类型兼容。级联删除必须锁定受影响事实表并各推进一次版本。

### 概念实现映射

LogicalTable/Field/Relation 到 Entity/Attribute/Relation 的唯一跨层语义事实使用 `represents|derives_from`、`direct|derived`、`same|inverse`。完整替换、只允许 draft、端点不闭合或版本漂移拒绝。

### `model.metric_implementations` / `model.metric_implementation_revisions`

稳定身份和不可变修订分离。修订冻结来源、计划、投影、过滤、编译器身份和依赖摘要，已发布不可修改，撤回后拒绝新执行，消费方必须显式选择修订。

### `model.dw_layers` — 数仓分层

Tenant 可配置事实，逻辑表只引用已存在层。删除前核逻辑表引用。

### `model.entity_model_revisions` — Mermaid 导入预览基线

保存导入预览和集合 revision。导入先预览再确认，确认时锁 revision，冲突整体回滚，缺失文档不删除现有对象。

## API 端点（`/api/v1/model`）

### 业务实体

`/entities` 及 `/:id` 支持列表、创建、详情、完整更新、删除、审批和退回草稿。已有资源写入必须在 JSON body 带 `version`。

### 实体关系

`/entity-relations` 及实体详情下的关系入口负责完整关系写入和端点校验，不保留子项绕过版本的兼容路由。

### 逻辑表

`/logical-tables` 及 `/:id/fields`、`/:id/relations`、`/:id/dimension-hierarchies`、`/:id/concept-mappings` 由父版本统一保护。物理目标创建/删除走独立 TaskProvider execution，不能把 API 受理当作建表完成。

### 指标实现与修订

唯一管理入口为 `/metric-implementations`：创建、列表、详情、草稿、修订发布/撤回、确定修订计划读取。指标计划不携带 SQL 或数据库方言，Service 读取冻结包，不自动选最新版。

## 前端路由

建模页面、实体关系图、逻辑表、物理目标、维度建模和指标实现均经 Console 统一入口。路由登记不代表权限或跨模块验收，详情页以 query `tab=physical-target|relations|concept-mappings` 定位。

## 模块依赖关系

Catalog 只读变化流和摘要；Standard 通过 API 提供已发布引用；Service 只读指标计划；Develop 写正式输出表；Quality 读取正式表；Orchestrator 提交物化任务。依赖方向不可反转，用户身份与服务身份不能混用。

## 跨 Schema 关联设计

Standard 引用先在事务外通过 API 验证，事务内锁本地删除屏障、资源和集合版本。禁止网络调用持有 Model 行锁。屏障状态不是 `open` 时拒绝写入。

## IAM Permission 所有权

Model 唯一拥有 `model.entity.*`、`model.logical_model.*`、`model.entity_relation.*`、`model.materialization.*`、`model.metric_implementation.*` 等 Manifest 登记权限。`tenant.data_architect` 是用户管理角色，Graph/ Catalog/Standard 运行身份只取各自最小读写能力。

## 特殊设计

### Mermaid 解析器

只接受带单个 `mermaid` fenced block 的 `addp.model.er/v2` 文档。按稳定 code 增量导入，冲突拒绝，确认时以集合 revision CAS 回滚。

### Entity 与逻辑表状态机

`draft → approved` 只能在完整性和冻结修订通过后发生，`approved → draft` 唯一入口是退回草稿。删除、建表、物化和历史 execution 不随页面状态猜测。

### `dimension-relations` 查询返回 JOIN 结果

该查询只返回当前租户、当前权限下的一跳关系事实，不能把展示结果当作可编辑 DTO 或授权证明。

### Mermaid 渲染

渲染只读使用稳定 code 和当前租户数据，不能通过图形显示名推断 ID、版本或权限。

## 开发注意事项

遵循标准生命周期、版本 CAS、错误码、Swagger 和前端 AuthContext。禁止服务端补版本、query/header 传版本、删除后重建模拟编辑、自动选择最新版或在持锁事务内调用远程服务。

## 开发与验证

### 标准入口与数据库前提

```bash
make test-module MODULE=model GO_ONLY=1
make test-model-postgres
make test-model-mysql
make test-model-frontend
```

# 仅 Go T1，不计为完整模块门禁

# 配置测试 DSN 后运行 PostgreSQL T2

测试环境必须由标准入口准备并使用允许的隔离数据库。缺少 DSN 时标为未执行，不使用默认端口或个人凭据。

### 指标计划与数据库金样

计划编译检查结构和能力，不执行业务查询。真实结果验收需固定来源、权限、修订和物理回读，不能把计划通过当作业务通过。

### 维度关联回归

覆盖父版本、字段归属、关系闭合、删除屏障和级联版本推进。

### 浏览器失败产物

浏览器门禁保留实际页面、请求、失败首因、旧结果清理和未覆盖项。受控页面不替代 Hosted。

### 引用服务弹窗与授权交互

撤回前查询当前引用数，查询失败不得显示为零。切换实现或修订时关闭弹窗，撤回后旧服务不自动重绑。

## 前端公开路由

最终路由以 `model/frontend/src/router` 为准，本文只保留职责导航，权限以 Manifest 和当前页面守卫为事实。
