# dev_tasks 表结构和 API 说明

[返回数据库架构](../数据库架构.md) · [返回模块入口](../../../CLAUDE.md#数据库文档)

阅读导航：[字段与索引](#二表结构定义)、[Content](#23-推荐的-content-结构)、[Engine 配置](#24-推荐的-executionconfig-结构)、[草稿、版本与执行快照](#25-草稿版本与执行快照)、[环境配置](#26-任务环境配置)、[生产发布](#27-生产发布与手工运行)、[类型映射](#三devtype-与-taskprovider-task_type-边界)、[用户 API](#四api-端点说明)。

## 一、表结构概览

`develop.dev_tasks` 表是 Develop 模块的开发任务定义表，统一存储 SQL 查询、工作流、脚本等开发任务。Notebook 是 `script` 任务的当前实现形态，通过 `content.notebook_locator` 标识。

---

## 二、表结构定义

### 2.1 核心字段

以下按当前 [DevTask 模型](../../../backend/internal/models/dev_task.go)列出类型及 GORM 声明；数值类型保留 Go 类型，实际 PostgreSQL 列类型、默认值和索引需核对目标数据库。

| 字段名 | 模型类型 | 声明 | 说明 |
| --- | --- | --- | --- |
| `id` | `uint` | 主键 | 开发任务 ID |
| `version` | `int64` | NOT NULL，默认 1 | 当前任务并发控制，以服务端响应为准 |
| `tenant_id` | `uint` | NOT NULL，联合索引 | 租户 ID |
| `name` | `string` | 长度 255，NOT NULL | 租户内名称；服务端先检查重名，模型未声明唯一索引 |
| `display_name` | `string` | 长度 255 | 显示名称（前端优先显示） |
| `dev_type` | `string` | 长度 50，NOT NULL，联合索引 | Develop 内部类型，见[类型映射](#三devtype-与-taskprovider-task_type-边界) |
| `content` | `DevTaskContent` | JSONB，NOT NULL | 各开发类型的定义，见 2.3 |
| `execution_config` | `DevTaskContent` | JSONB | 运行 Engine 等配置，见 2.4 |
| `editor_layout` | `JSONMap` | JSONB，NOT NULL，默认 `{}` | DAG 共享节点坐标，不参与执行 |
| `timeout` | `int` | 默认 300 | 定义中的秒数；查询有效预算以[执行策略快照](../../../../docs/spec/configuration/执行与模块策略.md#develop-执行快照与部署边界)为准 |
| `description` | `string` | TEXT | 描述信息 |
| `tags` | `pq.StringArray` | TEXT[] | 标签数组 |
| `created_by` | `*uint` | 可空 | 创建者 ID |
| `updated_by` | `*uint` | 可空 | 更新者 ID |
| `created_at` | `time.Time` | GORM 创建时间 | 创建时间 |
| `updated_at` | `time.Time` | GORM 更新时间 | 更新时间，不是客户端并发版本 |
| `deleted_at` | `gorm.DeletedAt` | 普通索引 | NULL 表示未删除 |
| `status` | `string` | 长度 50，默认 `active`，索引 | `active` / `inactive` / `archived` |
| `last_execution_id` | `*string` | 长度 36，可空 | 软引用统一 execution UUID |
| `last_execution_status` | `string` | 长度 50 | 最近执行摘要，不是完整执行历史 |
| `last_run_at` | `*time.Time` | 可空 | 最近运行时间 |

详情响应中的 `execution_contract` 由当前任务与能力生成，模型以 `gorm:"-"` 标记，不是持久列；执行预览与运行事实归 `common.task_executions`，读取规则见[专业结果边界](../../../CLAUDE.md#专业执行结果读取)。任务详情和列表中的 `last_execution_id` 只投影当前主体可读取的最新执行。发布测试证据必须由当前发布操作者本人产生，其他主体的执行不会被自动填入发布面板。

### 2.2 数据库索引

| 当前模型声明 | 字段 | 用途 |
| --- | --- | --- |
| `idx_dev_tasks_tenant_type` | `tenant_id, dev_type` | 租户与类型过滤 |
| `idx_dev_tasks_status` | `status` | 状态过滤 |
| `DeletedAt` 的未命名 `index` 标签 | `deleted_at` | 软删除查询，名称由 GORM 命名策略生成 |

由 [Develop 部署入口](../../../backend/internal/repository/prepare.go) 准备平台库。表中只列当前模型声明；实库索引、历史残留及唯一性须专项核验，不能从服务端重名预查推定数据库唯一约束。

### 2.3 推荐的 Content 结构

#### Query 类型（dev_type='query'）

```json
{
  "query_type": "sql",
  "query": "SELECT * FROM cities WHERE population > 1000000"
}
```

查询定义、`query_parameters[]`、关系参数和角色选择字段以[Develop 任务契约](../../../../docs/spec/tasks/模块任务契约.md#develop-开发任务)与[TaskProvider 参数契约](../../../../docs/spec/tasks/TaskProvider接口.md#标准响应体)为准。结果预览上限由[执行策略](../../../../docs/spec/configuration/执行与模块策略.md#develop-执行快照与部署边界)冻结，不在 `content` 保存 `limit`。

#### Workflow 类型（dev_type='workflow'）

```json
{
  "workflow_definition": {
    "tasks": [
      {
        "id": "load_1",
        "operator": "load",
        "params": {
          "locator": "addp://engine/1/path/public/cities?type=table"
        },
        "depends_on": []
      },
      {
        "id": "save_1",
        "operator": "save",
        "params": {
          "target_parent_locator": "addp://engine/1/path/public?type=schema",
          "target_name": "cities_result"
        },
        "depends_on": ["load_1"]
      }
    ]
  },
  "inputs": {
    "source_locator": "addp://engine/1/path/public/cities?type=table"
  }
}
```

`workflow_definition.tasks[]` 必须遵循工作流计算引擎接口规范：每个任务显式包含 `id`、`operator`、`params`、`depends_on`，无依赖时 `depends_on` 写空数组 `[]`。

`locator`、`target_parent_locator` 等标准 ResourceLocator 是存储 Engine 绑定，`execution_config.engine_id` 是工作流 Runtime；删除后的显式重绑、字段清理和原子替换见[重绑定 API](#45-put-apiv1developtask-definitionsidstorage-engine-bindingssource_engine_id---重绑定存储-engine)。实际算子与公开参数通过[算子发现服务](../../../CLAUDE.md#算子发现服务)确定。

工作流编辑器布局单独保存在顶层 `editor_layout`：

```json
{
  "nodes": {
    "load_1": { "x": 120, "y": 240 }
  }
}
```

`editor_layout` 只保存共享节点坐标。个人视口由浏览器按租户、账号和任务保存。旧共享视口一次性移除，保留原节点坐标。TaskProvider 执行器只读取 `content.workflow_definition` 和 `execution_config`，不得读取 `editor_layout`。

### 2.4 推荐的 ExecutionConfig 结构

普通 SQL 查询任务：

```json
{
  "engine_id": 1
}
```

DuckDB 联邦查询任务：

```json
{
  "engine_id": 2
}
```

DuckDB 是 System 中 `tenant_id=NULL`、`is_builtin=true` 的真实联邦查询计算引擎。查询目标发现统一通过 `/api/v1/develop/engines` 返回真实 Engine，不存在虚拟 `engine_id=0`、空 Engine 或独立查询模式。

`execution_config` 保存 Runtime Engine ID，不保存 Source Engine ID 列表、连接信息或 Token。来源解析与每次执行的授权见[查询工作台](../../../CLAUDE.md#查询工作台与预检)和[执行授权与效果](../../../CLAUDE.md#执行授权与效果)。

### 2.5 草稿、版本与执行快照

任务管理的“更多 → 版本历史”支持查询和工作流。保存只更新当前定义，提交从服务端读取已保存草稿。可查看草稿、按节点对比工作流、对比任意两版或与当前草稿比较。恢复前请先提交需要保留的修改。恢复沿用保存校验，替换内容、执行配置、共享布局及超时，保留名称、标签、管理状态和运行记录。生产手工执行固定发布记录，详见[生产发布与手工运行](#27-生产发布与手工运行)。编排的版本引用遵循[任务规范](../../../../docs/spec/tasks/任务定义与授权.md#草稿版本与发布)。

Develop 平台库版本 3 为存量任务初始化并发字段 `version=1`，不自动产生 V1。`develop.dev_task_revisions` 以租户、任务和 `revision_number` 为联合主键，保存定义 JSON、SHA-256 摘要、提交人、时间和说明。版次按任务从 1 递增。读取详情和恢复时校验摘要。任务软删除后不能继续访问历史。

相对路径以 `/api/v1/develop/task-definitions/{id}` 为基准。历史读取要求 `develop.task.read`，提交和恢复还要求 `develop.task.update`。

| 方法和路径 | 请求与行为 |
| --- | --- |
| PUT 当前任务 | 更新体必传正整数 `version`。查询和工作流编辑器使用加载时取得的值。 |
| POST `/revisions` | 提交 `version` 和 `message`，说明去首尾空白后为 1–500 个字符。与最近一版相同返回 409 和 `task_revision_unchanged`。 |
| GET `/revisions` | 按版次倒序，分页参数为 `page` 和 `page_size`，响应含 `data,total,page,page_size,total_pages`。 |
| GET `/revisions/{number}` | 查看历史定义及提交信息。 |
| POST `/revisions/{number}/restore` | 提交当前草稿的 `version`，恢复到草稿，不生成新版，不执行任务。 |

保存、重绑、提交和恢复按[资源版本与并发更新规范](../../../../docs/spec/api/资源版本与并发更新.md#资源版本与并发更新)校验并递增 `version`，过期返回 409 和 `resource_version_conflict`。保留本地修改或显式重新加载，禁止自动覆盖。执行摘要更新不递增草稿版本。删除及 Notebook 文件内容管理沿用各自接口。

每次执行的冻结输入保存在 `common.task_executions.execution_config`。监督器从本次执行还原输入，仍须按当前授权核验。详见[执行监督契约](../../../../docs/spec/tasks/模块任务契约.md#develop-执行监督与授权)及[验证入口](../../../../docs/spec/configuration/执行与模块策略.md#develop-验证入口与证据边界)。

### 2.6 任务环境配置

任务管理中，查询和算子工作流可通过“更多 → 环境配置”查看两套资源。开发侧沿用编辑器保存的定义。生产侧默认共用，允许逐项改绑。共用写目标可能直接影响同一份数据，界面须明确提示。纯计算引擎共用。环境配置随草稿提交、比较和恢复，正式发布时另行核验和固定，见[任务定义与授权](../../../../docs/spec/tasks/任务定义与授权.md#环境上线与下线)。开发执行始终使用开发配置，生产手动执行见下节。

- 只接受服务端根据已保存定义和执行契约识别的资源。查询允许切换支持同一查询语言的同类型存储引擎。关系表参数只由本次执行或 Orchestrator 父执行覆盖，不写入 Develop 生产绑定；编排结果表的 `target_locator` 也只由父执行提供，不能在环境面板改绑。编排结果表与开发预览的上下文各自独立。SQL 原文、联邦目录和未声明的路径不做文本替换。仅靠改绑不能更改 SQL 内硬编码的表名。不能确定的来源必须在发布前另行核清。
- 工作流按节点、算子及参数区分已有资源和新建目标。目标包含父位置与名称。只切换声明的资源，保留其他参数、计算运行时和写模式。更换目录不隐含读、写或覆盖权限。
- 平台库版本 5 在 `dev_tasks.production_bindings` 保存差异。空值表示全部共用。原开发资源或节点身份发生变化时，失配项单独展示，须明确清除或重新绑定。草稿更新和恢复不自动执行、调度或发权。
- 相对 `/api/v1/develop/task-definitions/{id}`，`GET /environment-bindings` 查看配置，`POST /environment-binding-checks` 检查候选，`PUT /environment-bindings` 全量替换。查看和检查要求 `develop.task.read`，保存另需 `develop.task.update`。检查和保存提交当前 `version` 与 `bindings` 数组，传空数组明确恢复全部共用。无匹配项、重复项、不兼容或不可用的引擎、非法路径均拒绝写入。保存按任务版本原子递增。检查仅验证结构、引擎状态和绑定兼容性，不能替代资源实存、执行权限和发布准入检查。

---

### 2.7 生产发布与手工运行

平台库版本 5 增加 `develop.dev_task_releases`。按租户、任务、发布序号追加上线、回滚和下线记录，含操作人、时间、说明、关联版次与摘要、测试执行 ID、生产计划摘要和回滚来源。最近一条决定当前手工生产入口。下线保留原历史和已受理执行，不恢复前一版。上线中的任务先下线才能删除。发布与下线按已观察到的最新序号校验，和生产入队在同一任务行上串行，外部检查始终在锁外。草稿保存、版本提交与发布各自独立。

- 任务管理从已提交版本发起检查并确认发布。核实可见的同任务按已保存默认参数成功完成的开发执行及其服务端记录的定义摘要，明确生产差异与共用写入影响。回滚重新检查原版本并追加记录。读取沿用任务读取权限，发布与回滚同时要求编辑、执行及对应效果资格。下线只需读取和编辑，资源离线或用户已经失去运行资格时仍可下线。
- 生产手工运行只接受当前发布序号，复用不可变版次及其资源映射，按正式参数契约解析默认值。生产计划包含实际执行内容、输入、契约和效果，重新解析不一致时拒绝运行。禁止调用方覆盖生产参数或把生产执行重试为草稿。未完整绑定、需高风险确认、联邦隐式来源和仅供编排写表的查询不开放手工生产发布。
- 检查核验功能资格、结构化来源项与目标父节点在 Meta 的登记身份、当前算子及计划，不取数据或签发执行授权。数据项精确读取、文件批准、物理写入与无覆盖检查仍由实际执行的 System 和引擎契约裁决。执行沿用手工根执行路径，保留真实触发人、环境、版次、发布序号、参数来源和摘要。已上线编排的固定引用受[生产调度切换](../../../../docs/spec/tasks/编排与调度.md#生产调度切换)保护，仍被引用时不能下线。

相对 `/api/v1/develop/task-definitions/{id}`，`GET /releases` 按序号倒序返回最近 20 条，可用 `before` 继续读取。首屏无记录时 `expected_head` 取 0。用 `POST /release-checks` 预检，提交 `action`、`message` 和 `expected_head`。上线传 `publish`、`revision_number` 和 `test_execution_id`，回滚传 `rollback` 和历史发布序号 `rollback_from`。确认后带回 `plan_hash` 到 `POST /releases`，服务端重新生成并核对计划。下线调用 `POST /release-withdrawals`，仅提交 `offline`、说明与当前序号。`POST /releases/{number}/executions` 接收空对象，返回 202 与执行 ID。发布状态冲突时刷新核对，不自动重试。

## 三、DevType 与 TaskProvider task_type 边界

`dev_type` 是 Develop 私有表字段，只用于 Develop 内部任务定义管理、查询过滤和执行分派。TaskProvider 标准接口、Orchestrator 编排引用、Monitor 回查和 `common.task_executions` 使用统一字段 `task_type`。Develop 对外暴露的 `task_type` 与内部 `dev_type` 一一映射，但外部模块不得直接依赖 `develop.dev_tasks.dev_type`。

| 内部 `dev_type` / 对外 `task_type` | 定义内容归属 |
| --- | --- |
| `query` | `content.query_type`、`content.query`，见[Query 结构](#query-类型dev_typequery) |
| `workflow` | `content.workflow_definition` 和可选 `content.inputs`，见[Workflow 结构](#workflow-类型dev_typeworkflow) |
| `script` | 当前 Notebook 形态使用 `content.notebook_locator`，运行时绑定见[文件与运行时重绑](../../../CLAUDE.md#文件与运行时重绑) |

类型声明不表示一次性 Notebook 已可派发；当前领取拒绝、内容摘要及交互／排队授权的区别见[排队执行与内容摘要](../../../CLAUDE.md#排队执行与内容摘要)，正式要求沿[执行监督契约](../../../../docs/spec/tasks/模块任务契约.md#develop-执行监督与授权)。

---

## 四、API 端点说明

本节为用户任务定义入口，认证与执行授权沿[模块授权规则](../../../CLAUDE.md#执行授权与效果)；服务间 TaskProvider 路由及其专用身份、Permission 另见[数据库架构](../数据库架构.md#taskprovider)。任务最近执行摘要不授予本人专业结果读取权限。

### 4.1 POST /api/v1/develop/task-definitions - 创建开发任务

要求 `develop.task.create`；保存角色导出方式时还需按现行规则复核相关资格与条件权限。

**请求体**：

```json
{
  "name": "查询大城市",
  "display_name": "查询人口大于100万的城市",
  "dev_type": "query",
  "content": {
    "query_type": "sql",
    "query": "SELECT * FROM cities WHERE population > 1000000"
  },
  "execution_config": {
    "engine_id": 1
  },
  "description": "查询所有大城市",
  "tags": ["城市", "人口"]
}
```

**响应**（200 OK）：返回完整 DevTask 对象

---

### 4.2 GET /api/v1/develop/task-definitions - 查询开发任务列表

要求 `develop.task.read`。**查询参数**：

- `page`：从 1 开始的页码
- `page_size`：每页数量（1–100）
- `dev_type`：按类型过滤
- `status`：按状态过滤
- `tag`：按标签过滤
- `keyword`：搜索名称或描述
- `production` 可选。传 `all` 时在查询和工作流的列表项中附加生产状态，传 `online`、`offline` 或 `unpublished` 时在统计和分页前筛选。传 `changed` 只返回存在当前线上发布且已保存草稿快照摘要不同的在线查询或工作流，仍在统计后分页，不包含下线或未发布任务。省略时不读取生产状态。在线项提供发布号、版本号以及已保存草稿与线上内容是否不同，见[生产发布视图与追溯](../../../../docs/spec/tasks/任务定义与授权.md#生产发布视图与追溯)。

返回 `{items,total,page,page_size}`；当前请求 DTO 没有 `engine_id` 筛选字段，不能据 Swagger 参数列表推定已经生效。

---

### 4.3 POST /api/v1/develop/task-definitions/{id}/execute - 执行开发任务

要求 `develop.task.execute`，执行效果、数据权限和 Notebook 专项权限仍由服务端独立核验。可选请求体 `parameters` 只覆盖本次执行；默认值和必填校验见[参数契约](../../../../docs/spec/tasks/TaskProvider接口.md#标准响应体)，不改写任务定义。

**响应**（202 Accepted，中文提示示例）：

```json
{
  "message": "执行已启动",
  "execution_id": "uuid-xxxx"
}
```

HTTP 受理提示不代表已经领取或执行成功；durable pending、lease 和终态沿[执行监督契约](../../../../docs/spec/tasks/模块任务契约.md#develop-执行监督与授权)。实际状态从 `GET /api/v1/develop/executions/{execution_id}` 回查，结果读取还须满足[本人专业读取边界](../../../CLAUDE.md#专业执行结果读取)。

### 4.4 GET /api/v1/develop/task-definitions/{id}/storage-engine-bindings - 查询存储 Engine 绑定

要求 `develop.task.read`。返回任务当前 ResourceLocator 引用的 Engine、引用数量、资源类型、可用状态及候选，只读观察，不改变任务绑定。

### 4.5 PUT /api/v1/develop/task-definitions/{id}/storage-engine-bindings/{source_engine_id} - 重绑定存储 Engine

要求 `develop.task.update`。Engine 删除后保留任务与旧 Locator，继续执行前须显式选择替代 Engine。请求体：

```json
{
  "version": 1,
  "target_engine_id": 15
}
```

Develop 校验任务归属、目标 Engine 生命周期和存储能力，并以目标 Engine 的 `storage.catalog_model` 校验全部 Locator type 的路径语义兼容性后，一次原子替换任务中指向 `source_engine_id` 的全部标准 ResourceLocator：只替换 Engine ID、保留 path/type，并清除旧 Meta 的 `node_id/item_id`；不改写 Runtime `execution_config.engine_id`。响应返回更新后的任务和替换数量。重绑同时检查客户端 `version` 与服务端本次读取的 `updated_at`，冲突处理见[草稿、版本与执行快照](#25-草稿版本与执行快照)。

---

## 五、相关文档

- [数据库架构](../数据库架构.md) - 表归属、软引用与 TaskProvider 入口
- [模块架构](../../../CLAUDE.md#关键架构) - 查询保护、固定目标写入、全量导出与执行监督
- [标准验证与历史证据](../../../CLAUDE.md#开发与验证) - 门禁职责、固定版本、失败与修复、清理及未覆盖项
