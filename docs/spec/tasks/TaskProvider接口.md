# ADDP TaskProvider接口规范

[返回任务体系规范](../addp任务体系规范.md)

定义模块级 Provider 声明、标准端点、任务列表与详情、执行参数契约和 capabilities。编排调用规则见[编排与调度](编排与调度.md)，参数来源、画布操作与绑定示例见[执行参数专题](../../../orchestrator/docs/参数化模板说明.md)。

阅读导航：[TaskProvider 规范](#taskprovider-规范)、[Provider 基本字段](#provider-基本字段)、[标准 endpoint](#标准-endpoint)、[标准响应体](#标准响应体)、[执行请求体](#执行请求体)、[Orchestrator 默认值校验](#orchestrator-默认值校验)、[多任务类型 provider](#多任务类型-provider)、[capabilities.task_capabilities](#capabilitiestask_capabilities)。

## TaskProvider 规范

TaskProvider 是模块角色。System 将声明保存在模块定义中，供 Orchestrator 和 Monitor 发现。每模块一个 Provider，ID 即模块定义 ID，按 `task_capabilities[]` 分派多种持久任务。

- 部署用模块专属身份发布完整声明，省略 `task_provider` 即撤销。仅声明变化才递增版本，不覆盖管理员 `enabled`。进程只登记实例，下线保留声明，地址只取有效 Backend 租约。
- 只声明 Orchestrator 能经标准端点引用的任务类型。无持久定义的 ad-hoc execution 由 Owner 提供即时入口并写 `common.task_executions`，不得伪造列表或详情。

### Provider 基本字段

| 字段 | 说明 |
| --- | --- |
| `module_name` | 模块名，例如 `manager` |
| `module_version` | 当前模块定义乐观并发版本 |
| `enabled` | 模块定义的管理员启用意图；不随进程上下线改变 |
| `display_name` | 展示名称 |
| `description` | 描述 |
| `available` | 是否存在 `enabled + backend + up + lease valid` 的可调用实例 |
| `unavailable_reason` | 不可用原因；当前为 `module_disabled` 或 `no_valid_backend`，可用时为空 |
| `backends[]` | System 在读取时从当前有效 Backend 租约生成的临时端点池；声明和数据库均不保存，按 `instance_id` 稳定排序 |
| `backends[].instance_id` | Backend 运行实例 ID |
| `backends[].base_url` | Backend 实例临时调用地址 |
| `backends[].lease_expires_at` | Backend 实例当前租约到期时间 |
| `task_list_endpoint` | 任务列表 endpoint |
| `task_detail_endpoint` | 任务详情 endpoint |
| `task_execute_endpoint` | 任务执行 endpoint |
| `task_status_endpoint` | execution 状态 endpoint |
| `task_cancel_endpoint` | execution 取消 endpoint |
| `capabilities` | provider 能力声明 |

Provider 不另设 `is_enabled`，能力声明不得覆盖管理意图或实例租约。

### 标准 endpoint

统一在 Owner 模块的 `/task-provider/` 空间挂载以下后缀。

| 能力 | Endpoint |
| --- | --- |
| 列任务 | `GET /tasks?task_type=` |
| 查任务 | `GET /tasks/{task_type}/{id}` |
| 执行任务 | `POST /tasks/{task_type}/{id}/execute` |
| 查执行 | `GET /executions/{execution_id}` |
| 取消执行 | `POST /executions/{execution_id}/cancel`，仅当对应 `task_type.supports_cancel=true` |

用专用 Runtime Permission 和固定 Service Client Guard 隔离人机路由。Transfer 机器发现走 `/api/v1/transfer/task-provider/tasks`，用户定义走 `/api/v1/transfer/task-definitions`，禁止互用路由或权限。

System 发布时用公共校验器逐项核对上表后缀及占位符，拒人用、私有和旧路径，不长期并行。Orchestrator 只替换 `{task_type}`、`{id}`、`{execution_id}`。`:id`、`:task_id` 等限 UI 或模块 CRUD。取消能力按[声明规则](#capabilitiestask_capabilities)双向核验。

### 标准响应体

直接响应，禁 `{status,data}`、`{status,message}` 及私有包装。Orchestrator 发现只认 `GET /tasks?task_type=` 的 `items` 列表，不用通用业务分页。Monitor 另核[Provider 就绪](执行监控.md#provider-就绪)。

```json
{
  "items": [],
  "total": 0,
  "page": 1,
  "page_size": 20
}
```

`GET /tasks/{task_type}/{id}` 可按类型返回不同摘要，必含 `id`、`task_type`、`name`、`status` 和具体任务的 `execution_contract`。仅声明 `supports_schedule=true` 且已实现 Owner 调度闭环的类型可返回 `enabled`、`schedule`、`next_run_at`。Quality `quality_plan` 只接受手动或编排显式执行，不存也不返回这些字段。

`execution_contract` 唯一定义运行输入和稳定输出。允许手动或 Step 在执行时补足 `input_schema.required`。

```json
{
  "execution_contract": {
    "input_schema": {
      "type": "object",
      "properties": {},
      "additionalProperties": false
    },
    "input_defaults": {},
    "input_ui_schema": {},
    "output_schema": {
      "type": "object",
      "properties": {},
      "additionalProperties": false
    }
  }
}
```

**表单与默认值**

- 不可覆盖或无稳定输出时对应 Schema 仍返回闭合空对象。`input_defaults` 仅含已存可覆盖值，只校验已给项，不代填必须持久化的业务字段。运行前按[默认值校验](#orchestrator-默认值校验)核完整输入。
- `input_ui_schema` 仅为 `input_schema.properties` 指定控件，不改类型或约束。稳定顺序须在字段和组节点显式声明从 0 起的 `order`，消费者据此排序。工作流组按 DAG 拓扑，同层按 `tasks[]` 保存顺序，组内按公开参数声明顺序，不依赖 JSON 属性或坐标。
- `resource_tree_picker` 选择、摘要和绑定均按 Schema 保型。`type=string` 直接存 ResourceLocator，`type=object` 存声明对象。`format=resource-locator` 仅展示引擎实例名、原生风格路径和本地化类型，解析失败显示“已配置资源”。禁展示 `addp://`、Engine ID、`node_id` 或 `item_id`，展示信息不回写。

**Develop 查询参数**

`content.query_parameters[]` 是唯一定义。各项必含唯一 `name` 和 `type`，可带 `description`、`default`，无 `title`、显示名或第二标识。值和关系共用命名空间，定义与引用须双向匹配。

| 类型 | 引用及约束 |
| --- | --- |
| `string`、`integer`、`number`、`boolean` | SQL `:name`、Cypher `$name`、MQL `{"$param":"name"}` |
| `timestamp` | SQL `:name`。值为 RFC3339 时间，运行时按驱动参数传递。`business_window` 的起止参数必须使用该类型，不能设置默认值。 |
| `relation` | 仅 PostgreSQL 方言 SQL 未加引号且未限定 schema 的裸名，不与同作用域 CTE 重名。当前支持 PostgreSQL、openGauss 与 KingbaseES。默认值 `{ "locator": "<ResourceLocator>" }` 只能指向 `execution_config.engine_id` 的既有表 |

按保存顺序派生 `input_ui_schema.<name>.order` 和详情契约。无参数返回闭合空契约。已存默认值（含 `false`、`0` 和空串）进入 `input_defaults`，无默认值的参数列为必填。Copilot 可提议任意子集和默认值，须与候选文本同响应校验回填，用户保存才生效。

即时查询、手动及编排均优先本次覆盖，其次默认，缺值拒绝，不回写定义或查询文本。关系参数经同一 AST 编译器生成只读预览查询，Orchestrator 另交写入目标 `target_locator`。

### Develop SQL 业务窗口

SQL 任务可以声明 `content.business_window`，用于消费 Orchestrator 冻结的业务批次。PostgreSQL、openGauss 与 KingbaseES 的引擎能力声明必须同时支持 `relation`、`timestamp` 和 UTC 业务窗口。要求 `source_parameter` 指向 `type=relation` 的查询参数，`time_column` 使用未加引号的直接字段标识符，`start_parameter` 和 `end_parameter` 使用 `type=timestamp`。`boundary` 固定为 `[start,end)`。

```json
{
  "business_window": {
    "source_parameter": "source",
    "time_column": "updated_at",
    "start_parameter": "window_start",
    "end_parameter": "window_end",
    "boundary": "[start,end)"
  }
}
```

查询正文必须显式包含 `time_column >= :start_parameter AND time_column < :end_parameter` 的条件。函数包裹、类型转换、`BETWEEN`、`OR` 绕过和未受窗口约束的额外来源均拒绝保存或预检。生产定时子执行从父执行的 `BusinessBatch` 生成起止参数，调用方不能覆盖。缺少有效批次的定时生产执行拒绝读取。即时查询可以由调用方显式提供完整窗口，当前生产发布的手工运行入口不接受没有业务批次的窗口任务。业务窗口只约束读取范围，不提供 CDC、删除捕获或 Transfer watermark 语义。

`GET /executions/{execution_id}` 用 Common Observation 显式投影，不序列化 TaskExecution。`execution_id` 取 `common.task_executions.execution_id`。响应的 `metadata` 仅含 `outputs`，顶层 `outputs` 必须返回同一对象，无输出时返回 `{}`，不得省略或置 `null`。

```json
{
  "execution_id": "uuid",
  "status": "success",
  "metadata": {
    "outputs": {
      "target_locator": "addp://engine/2/path/public/result?type=table"
    }
  },
  "outputs": {
    "target_locator": "addp://engine/2/path/public/result?type=table"
  }
}
```

稳定输出只存 `common.task_executions.metadata.outputs`，顶层投影仅用于 HTTP 交接。Go Owner 复用 `common/taskprovider` 状态响应和严格提取，禁止回退到 `metadata.result.outputs`、私有结果或整个 metadata。成功执行可将同一平台 `execution_id` 声明为稳定输出供下游核对。

外部执行 ID 按来源命名。Develop 的 `runtime_status` 可记 `runtime_execution_id`、状态、进度、错误码和耗时，禁存完整 `result`、`all_results` 或原响应。编排与监控仍取 `common.task_executions.status/progress/error_details`。

错误响应统一使用 ADDP API 规范的 `{error}`：

```json
{
  "error": "任务不存在"
}
```

HTTP 状态码表达错误类型，响应体不得重复携带 `status=error`。

### 执行请求体

执行请求体统一为：

```json
{
  "trigger_type": "manual",
  "source": "orchestrator",
  "parent_execution_id": "uuid",
  "parameters": {}
}
```

`trigger_type` 限 `manual` 或 `scheduled`，`source` 标明来源。`parameters` 仅覆盖本次执行，不改任务定义。Owner 按最新 `execution_contract.input_schema` 拒绝未知字段、类型错误及不支持的覆盖。

- 上游绑定只能在 UI 选稳定输出，以完整字符串 `{{step_id.outputs.declared.path}}` 序列化，禁手写路径或局部插值。保存与执行均核 Step 存在、非自身、显式 `depends_on`、路径已在 `output_schema` 声明且类型兼容。
- 解析保原值，不隐式转换。缺结果、路径不存在或穿过非对象均使 Step 失败，不补 null。
- Query Runtime Provider 用驱动、原生参数 Map 或已解析结构绑定值。禁 `strings.Replace`、插值、预格式化字面量及动态替换集合、字段、排序方向、关键字或查询片段。仅上述 PostgreSQL `relation` 可由 AST 按 ResourceLocator 编译裸关系节点。

受理返回 HTTP `202 Accepted` 及统一 `execution_id`。`status` 表示执行状态。

```json
{
  "execution_id": "uuid",
  "status": "running"
}
```

### Orchestrator 默认值校验

保存及执行前按 `input_defaults` 补未覆盖的顶层项，再按 `input_schema` 严格校验。显式值含 `null`、`0`、`false` 优先，非法不回退，对象不深合并，缺必填即拒。补齐只用于校验，不写 Step，不扩充发给 Owner 的 `parameters`。

保存只允许完整声明的输出绑定延迟求值。执行前重取任务契约，解析后 Orchestrator 与 Owner 均校验完整参数，Owner 最终裁决领域约束。见[编排定义](编排与调度.md#orchestrator-规范)、[保存校验](../../../orchestrator/docs/参数化模板说明.md#保存校验)与[执行流程](../../../orchestrator/docs/参数化模板说明.md#执行流程)。

### 多任务类型 provider

`task_id` 只在 `provider + task_type` 内唯一。Step 存 `provider`、`task_type`、`task_id`，Monitor 按 `module + task_type + source_task_id` 回查。由同一 Owner 按类型分派，禁止拆成多个 Provider。

例如 `manager` 的 `vector_tile_cache_generation`、`vector_tile_set_generation`、`vector_materialized_view_generation` 共用 `manager.task_definitions`，`embedding` 用 `manager.embedding_tasks`，均由 Manager 执行。

### capabilities.task_capabilities

部署流程发布 TaskProvider 角色声明时必须使用 `task.capabilities/v2` schema，并声明稳定的 `task_capabilities[]` 任务类型能力数组：

```json
{
  "schema_version": "task.capabilities/v2",
  "task_capabilities": [
    {
      "type": "scan",
      "display_name": "扫描任务",
      "description": "执行元数据扫描",
      "definition_schema": { "type": "object" },
      "supports_schedule": true,
      "supports_cancel": false,
      "supports_inline_execution": false,
      "create_url": "/meta/scan",
      "edit_url": "/meta/scan?task_id=:id",
      "deprecated": false
    }
  ]
}
```

每个任务类型至少应包含：

| 字段 | 说明 |
| --- | --- |
| `type` | 稳定任务类型，例如 `vector_tile_cache_generation`；必须匹配 `^[a-z][a-z0-9_]*$` |
| `display_name` | 展示名称 |
| `description` | 任务类型说明 |
| `definition_schema` | 任务定义公开摘要 JSON Schema，不用于 Orchestrator 创建、编辑或渲染完整 owner 任务定义；当前必须是对象 schema |
| `supports_schedule` | 该任务类型是否支持定时 |
| `supports_cancel` | 该任务类型是否支持真实取消；不能中断执行体时必须为 `false` |
| `supports_inline_execution` | v2 保留字段；当前必须为 `false`，不支持无持久任务定义的一次性执行 |
| `create_url` / `edit_url` | owner 模块创建入口与任务定义入口；优先使用 Console 模块路由，例如 `/develop/sql?action=create` |
| `deprecated` | 是否废弃 |

**发布校验**

System 拒绝不合规声明。`schema_version` 固定 `task.capabilities/v2`。顶层私有字段须以 `x_` 开头（如 `x_owner_features`），`task_capabilities[]` 内只收标准字段，扩展须先修规范。`task_type` 不随 UI 文案变化，禁大写、短横线、空格或本地化文本。
`definition_schema` 必须声明为 JSON 对象 schema，最小值为 `{ "type": "object" }`。System 注册入口以及任务详情契约校验必须复用平台可理解的 JSON Schema 子集：允许 `type`、`title`、`description`、`properties`、`required`、`enum`、`default`、`additionalProperties`、`items`、`minimum`、`maximum`、`minLength`、`maxLength`、`minItems`、`maxItems`、`format`；不得使用 `$ref`、`oneOf`、`anyOf`、`allOf`、`not` 等复杂组合或远程引用。
任务类型不携带 `execution_schema`、`output_schema` 或 UI schema。Owner 在[具体任务详情](#标准响应体)生成精确契约并实现标准端点。System 发布、Monitor 声明校验和 Orchestrator 发现、保存与执行前校验共用 `common/taskprovider`，统一解析 v2、列表 `{items,total,page,page_size}`、任务契约和参数实例。公共包不访问控制面、不调 Owner、不调度。

**编排消费**

- Step 仅据 `execution_contract` 生成控件和端口。闭合对象的标量用结构化控件，资源用选择器，空对象不显示编辑。禁按模块或类型硬编码，禁任意 JSON 旁路。
- “工作流配置”不传覆盖，读取 Owner 当前保存值。“执行时指定”仅存 Step 覆盖。“上游输出”按[执行请求体](#执行请求体)绑定显式依赖。
- 按 `input_schema + input_ui_schema` 生成输入端口，按 `output_schema` 生成稳定输出。资源对象仅一个端口，不拆 locator 或派生 geometry。已识别几何列单列自动选，多列限选，禁自由输入。连线核类型和环路，原子写绑定与 `depends_on`，表单与画布双向同步。
- 仅按 `module_version` 缓存纯声明解析结果。发现、详情、执行、查状态前每次向 System 查 `available` 和 `backends[]` 并稳定轮询，不缓存可用性、池或地址。非幂等 POST 只发一次，失败禁换实例重放，只读回查可重选。
- `deprecated=true` 时保存与执行均拒引用，不保留兼容迁移。历史只按执行记录展示，无需可编辑定义。

**Console 入口与能力演进**

`create_url`、`edit_url` 必须按 `task_type` 声明，不放顶层。
`create_url` / `edit_url` 应使用 Console 路由形式，可包含模块内深层路径和 query，例如 `/transfer/tasks/:id/edit`、`/develop/workflow?action=edit&id=:id`、`/graph/graphs/:graph_id/build/tasks/:id`；前端负责替换 `:id` / `{id}` / `:task_id` / `{task_id}` / `:graph_id` / `{graph_id}`。地址栏同步、canonical 参数和浏览器历史必须同时遵守 `docs/spec/addp前端路由与可恢复状态规范.md`。
`edit_url` 必须定位具体定义。不可变来源任务按稳定 ID 展示只读定义，不能用结果页、模块首页或 Data Explorer 替代。`create_url` 可从 Owner 来源选择页派生定义，禁另设私有配置直写接口。API-only 也须登记稳定路由，可指向已定后续 Console 页面，专题注明 UI 未实现。Orchestrator 和 Monitor 不凭 URL 判断可用。

- 仅当至少一种任务支持取消才必须注册 `task_cancel_endpoint`，其他类型不开放或展示。`supports_cancel` 默认关闭，须先确认 Worker 中断、清理、状态一致落库、幂等和诊断，再更新声明。内部取消 API 不代表标准能力。
- `supports_inline_execution` 必为 `false`。内联需新端点、执行配置 Schema 和 Step 模型。`task.capabilities/v3` 如涉及内联、完整 Schema、标准取消演进、漂移详情或批量健康检查，先修规范，不在 v2 用扩展、兼容分支或开关预启。
- 增删类型同步 capabilities、文档和 Swagger。输入输出变化同步详情和执行入口测试。
