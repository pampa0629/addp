# ADDP TaskProvider接口规范

[返回任务体系规范](../addp任务体系规范.md)

本规范定义模块级 TaskProvider 声明、标准端点、任务详情和执行输入输出契约。编排调用见[编排与调度](编排与调度.md)，参数绑定见[执行参数专题](../../../orchestrator/docs/参数化模板说明.md)。

导航：[TaskProvider 规范](#taskprovider-规范)、[Provider 基本字段](#provider-基本字段)、[标准 endpoint](#标准-endpoint)、[标准响应体](#标准响应体)、[执行请求体](#执行请求体)、[Orchestrator 默认值校验](#orchestrator-默认值校验)、[多任务类型 provider](#多任务类型-provider)、[capabilities.task_capabilities](#capabilitiestask_capabilities)。

## TaskProvider 规范

每模块一个 Provider，System 持久化模块声明，Orchestrator/Monitor 发现。部署身份发布完整 `task.capabilities/v2`，省略声明即撤销；只有声明变化递增版本，不覆盖管理员 `enabled`。进程只登记实例，声明不随上下线删除，地址来自有效 Backend 租约。

只声明能经标准端点引用的持久任务。无持久定义的 ad-hoc execution 由 Owner 即时入口写入 `common.task_executions`，不能伪造任务列表或详情。

### Provider 基本字段

| 字段 | 规则 |
| --- | --- |
| `module_name`/`module_version` | 模块定义身份和乐观版本 |
| `enabled` | 管理员启用意图，不随进程上下线改变 |
| `available`/`unavailable_reason` | `enabled + backend + up + lease valid` 的可用结果，原因仅 `module_disabled`/`no_valid_backend` |
| `backends[]` | 当前有效 Backend 租约生成的临时池，按 `instance_id` 排序，不持久化声明或地址 |
| endpoint 字段 | 任务列表、详情、执行、状态和可选取消端点 |
| `capabilities` | `task.capabilities/v2` 能力数组 |

Provider 不另设 `is_enabled`，能力声明不能覆盖管理意图或租约。

### 标准 endpoint

Owner 在 `/task-provider/` 下统一提供：

| 能力 | Endpoint |
| --- | --- |
| 列任务 | `GET /tasks?task_type=` |
| 查任务 | `GET /tasks/{task_type}/{id}` |
| 执行任务 | `POST /tasks/{task_type}/{id}/execute` |
| 查执行 | `GET /executions/{execution_id}` |
| 取消执行 | `POST /executions/{execution_id}/cancel`，仅声明支持真实取消的类型 |

Transfer 机器发现的 `/api/v1/transfer/task-provider/tasks` 与用户定义 `/api/v1/transfer/task-definitions` 是不同入口和权限，禁止互用。System 发布时校验后缀、占位符和权限，不与旧路径并行。Orchestrator 只替换 `{task_type}`、`{id}`、`{execution_id}`。

### 标准响应体

直接返回，不使用 `{status,data}` 包装。任务列表固定为：

```json
{"items": [], "total": 0, "page": 1, "page_size": 20}
```

详情必须包含 `id`、`task_type`、`name`、`status` 和具体 `execution_contract`。只有声明且实现调度闭环的类型才返回 schedule 字段，Quality `quality_plan` 只允许手动或编排显式执行。

`execution_contract` 是输入和稳定输出唯一事实源，至少是闭合对象 Schema：

```json
{"input_schema":{"type":"object","properties":{},"additionalProperties":false},"input_defaults":{},"input_ui_schema":{},"output_schema":{"type":"object","properties":{},"additionalProperties":false}}
```

表单只按 `input_schema` 生成，`input_ui_schema` 只声明控件和显式 `order`，不改约束。资源选择必须保持 Schema 类型，展示可隐藏 Engine ID、node/item ID 和 `addp://`。默认值只用于校验已给项，显式 `0/false/空串/null` 不回退，缺必填拒绝。

#### Develop SQL 业务窗口

`content.query_parameters[]` 是唯一参数定义。每项有唯一 `name`/`type`，定义与引用双向匹配。支持标量、RFC3339 `timestamp`、以及仅 PostgreSQL/openGauss/KingbaseES 的 `relation`。关系默认值必须指向 `execution_config.engine_id` 的既有表，由 AST 编译，禁止字符串替换或动态 SQL 片段。

`business_window` 必须绑定 relation、`timestamp` 起止参数和直接字段标识符，边界固定 `[start,end)`。查询正文必须显式包含 `>= start` 与 `< end`，禁止 `BETWEEN`、函数包裹、OR 绕过或额外未约束来源。定时生产子执行只能使用父执行 `BusinessBatch`，即时运行需显式提供完整窗口。业务窗口只约束读取范围，不承载 CDC/watermark。

执行状态只投影 `common.task_executions`，`metadata.outputs` 与顶层 `outputs` 必须是同一对象，无输出返回 `{}`。不得回退到私有 result、`metadata.result.outputs` 或整个 metadata。错误统一 `{error}`，HTTP 状态表达错误类型。

### 执行请求体

```json
{"trigger_type":"manual","source":"orchestrator","parent_execution_id":"uuid","parameters":{}}
```

`trigger_type` 仅 `manual/scheduled`，parameters 只覆盖本次执行，不写任务定义。Owner 按最新契约拒绝未知字段、类型错误和不支持覆盖。受理返回 `202` 与统一 `execution_id`。

仅 Transfer 普通 `sync` 步骤另须传顶层 `dispatch_id`（非零、小写标准 UUID），例如

```json
{"trigger_type":"manual","source":"orchestrator","parent_execution_id":"4c075219-d396-469e-b368-c44cba7a1610","dispatch_id":"95703275-ae12-42bd-a9a6-c8c25cd06c80","parameters":{}}
```

该字段由 Orchestrator 登记，不能放入 `parameters` 或用作授权凭据。受理须匹配[当前派发](编排与调度.md#transfer-普通步骤派发)。缺失或格式错误返回 400，派发不匹配或已受理返回 403。其他 Provider 不增加该字段。

上游输出只能用完整 `{{step_id.outputs.declared.path}}` 绑定。保存和执行均核 Step 存在、非自身、显式 `depends_on`、路径在 `output_schema` 声明且类型兼容。解析保原值，缺结果或路径不存在即失败，不补 null。Query Runtime Provider 使用驱动参数或解析结构绑定，禁止插值、`strings.Replace`、预格式化字面量、动态字段、排序或查询片段。

### Orchestrator 默认值校验

保存和执行前先用 `input_defaults` 补顶层项，再按 `input_schema` 严格校验。对象不深合并，显式值优先，非法不回退，补齐不写 Step 也不扩充 Owner parameters。执行前重新读取详情契约，Orchestrator 与 Owner 都校验，Owner 最终裁决领域约束。见[编排定义](编排与调度.md#orchestrator-规范)、[保存校验](../../../orchestrator/docs/参数化模板说明.md#保存校验)和[执行流程](../../../orchestrator/docs/参数化模板说明.md#执行流程)。

### 多任务类型 provider

`task_id` 只在 `provider + task_type` 内唯一。Step 保存 `provider/task_type/task_id`，Monitor 用 `module + task_type + source_task_id` 回查。一个 Owner 按类型分派，不拆成多个 Provider。Manager 的空间任务共用 `manager.task_definitions`，其他专用任务使用各自 Owner 表。

### capabilities.task_capabilities

发布使用固定 `task.capabilities/v2`：

```json
{"schema_version":"task.capabilities/v2","task_capabilities":[{"type":"scan","display_name":"扫描任务","description":"执行元数据扫描","definition_schema":{"type":"object"},"supports_schedule":true,"supports_cancel":false,"supports_inline_execution":false,"create_url":"/meta/scan","edit_url":"/meta/scan?task_id=:id","deprecated":false}]}
```

每项至少含 `type`、`display_name`、`description`、`definition_schema`、`supports_schedule`、`supports_cancel`、`supports_inline_execution`、`create_url`、`edit_url`、`deprecated`。`type` 使用稳定小写下划线标识，`definition_schema` 为受限对象 JSON Schema，禁止 `$ref/oneOf/anyOf/allOf/not` 和远程引用。任务类型不得携带 `execution_schema`、`output_schema` 或 UI schema，精确契约只在任务详情返回。

`supports_cancel` 默认关闭，只有 Worker 中断、清理、状态落库、幂等和诊断均已验证才开启。`supports_inline_execution` 当前必须为 `false`。System 注册、Monitor 校验和 Orchestrator 发现/保存/执行前校验共用 `common/taskprovider`，公共包不访问控制面、不调用 Owner、不调度。

编排只按 `execution_contract` 生成控件和端口，不按模块或类型硬编码。输出绑定必须显式依赖、类型兼容和无环，参数绑定与 `depends_on` 原子保存。只按 `module_version` 缓存纯声明，发现、详情、执行和状态查询每次核 `available/backends`，不缓存租约或地址。非幂等 POST 只发一次，失败不换实例重放。`deprecated=true` 时保存和执行均拒绝，历史只用于查看。

`create_url`/`edit_url` 按 task type 登记稳定 Console 路由，`edit_url` 必须定位具体定义，不能指向结果页或模块首页。新增任务类型、输入输出、取消或 v3 能力必须同步规范、Swagger、文档和测试，不能用 v2 扩展或兼容分支预启。
