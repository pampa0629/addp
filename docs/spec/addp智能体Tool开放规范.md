# ADDP 智能体 Tool 开放规范

[授权投影](#32-发布期授权投影) · [Tool 清单](#34-当前-tool-集合) · [资源事实](#45-resourcefactsget) · [查询草稿](#46-querydraftgenerate) · [Transfer 创建](#47-平台-transfer-语义与创建) · [启动与读执行](#48-transfer-运行审批与执行读取) · [错误与调度](#七错误与安全) · [验证](#八变更与验证)

## 一、适用范围

本文规定内置与外部智能体的 Tool 契约、唯一调用链和交付要求。Skill、OAuth、授权上下文及 API 规范见[相关文档](#九相关文档)。

## 二、核心原则

Tool 是面向智能体的稳定操作。Manifest 定义 Tool 契约，Owner 持有业务 API、状态和最终授权。未登记的 API 禁止自行包装。新增、修改或删除 Tool 时同步检查所有消费者。替换契约时删除旧名称、字段、解析和路由。

`Agent Runtime → Tool Adapter → ToolExecutor → Python SDK → Gateway → Owner 正式 API → 业务逻辑`

CLI 和 Agent Provider 只做[薄适配](#五adapter-边界)。不建中心 Tool 服务，不复制 Owner 状态，不直连数据库或模块私有接口。

## 三、Tool Manifest

### 3.1 唯一位置与版本

[manifest.json](../../common-python/addp_common/tools/manifest.json) 是唯一清单，根 Schema 为 `addp.tool-manifest/v1`。[加载器](../../common-python/addp_common/tools/manifest.py) 拒绝未知字段、重名、非法枚举和授权边界不一致。

### 3.2 发布期授权投影

发布期聚合器按[字段约束](#33-tool-字段)校验 Tool 与各 Owner Permission Manifest，生成 System Runtime 的确定性只读 Go 投影 [tools_generated.go](../../system/backend/internal/authorization/tools_generated.go)。禁止手写 Scope、运行时扫描仓库或加载 Python 包。CI 用同一聚合器只读比对字节，漂移须改源并重新生成。

跨 Owner 权限只取交集。System 签发、目标 Owner 路由均核对完整 all-of，不按前缀过滤或按 any-of 放行。不扩大 audience、Scope 或权限，不允许委托链，不替代资源授权。

### 3.3 Tool 字段

每个 Tool 必须声明以下字段：

| 字段 | 约束 |
| --- | --- |
| `name` | 全局唯一稳定名称，也是 OAuth Scope 名称。 |
| `version` | Tool 契约版本；输入、输出或语义破坏性变化时升级。 |
| `description` | 用途、适用边界和关键前置条件。 |
| `owner` | 业务事实和权限校验归属模块。 |
| `risk` | 只允许 `read`、`propose`、`write`。 |
| `approval.mode` | 当前只使用 `none` 或 `owner_policy`。 |
| `auth` | `delegated_access_token`，`audience == owner`、`required_scopes == [tool.name]`。`required_permissions` 非空且无重复，全部已登记、active 且 `delegable=true`，可跨 Owner [取交集](#32-发布期授权投影) |
| `permission_enforced_by` | 固定为 `owner`。 |
| `audit` | `owner` 表示 owner 记录调用；`required` 表示必须具备完整审计绑定。 |
| `result_ref` | 只允许 `none`、`locator` 或当前已实现的 `execution + addp.result-ref/v1`。 |
| `limits.max_bytes` | UTF-8 紧凑 JSON 输出的硬上限。 |
| `errors` | 允许向 Adapter 暴露的稳定错误码集合。 |
| `input_schema` | JSON Schema Draft 2020-12；必须明确 `additionalProperties`。 |
| `output_schema` | JSON Schema Draft 2020-12；只声明智能体可消费的受限投影。 |

HTTP 路径归 SDK client 和 Owner Swagger，Manifest 不复制。共用完整输入放根 `$defs`，`input_schema` 可仅含 `{"$ref":"#/$defs/<name>"}`。加载器只展开本地完整引用，为各消费者提供独立 Schema，拒绝未知定义、兄弟字段和外部引用。

### 3.4 当前 Tool 集合

| Tool | Owner | Role Permission | 风险 | 审批 | ResultRef | 最大输出 |
| --- | --- | --- | --- | --- | --- | ---: |
| `engine.list` | System | `system.engine.read` | read | none | none | 128 KiB |
| `data.search` | Manager | `manager.search.execute` | read | none | locator | 128 KiB |
| `resource.children.list` | Meta | `meta.catalog.read` | read | none | locator | 512 KiB |
| `resource.ancestors.get` | Meta | `meta.catalog.read` | read | none | locator | 128 KiB |
| `resource.facts.get` | Manager | `manager.data_item.read` | read | none | locator | 128 KiB |
| `data.preview` | Manager | `manager.data_item.read` | read | none | locator | 256 KiB |
| `workflow.operators.list` | Develop | `develop.task.read` | read | none | none | 512 KiB |
| `workflow.draft.generate` | Copilot | `copilot.workflow.execute` | propose | none | none | 256 KiB |
| `query.draft.generate` | Copilot | `copilot.sql.execute` | propose | none | none | 256 KiB |
| `notebook.draft.generate` | Copilot | `copilot.notebook.execute` | propose | none | none | 512 KiB |
| `transfer.draft.generate` | Copilot | `copilot.transfer.execute` | propose | none | none | 256 KiB |
| `workflow.validate` | Develop | `develop.task.execute` | read | none | none | 128 KiB |
| `workflow.run` | Develop | `develop.task.execute` | write | owner_policy | execution | 64 KiB |
| `execution.get` | Develop | `develop.task.read` | read | none | execution | 128 KiB |
| `ontology.classes.list` | Ontology | `ontology.semantic.read` | read | none | none | 128 KiB |
| `ontology.class.context` | Ontology | `ontology.semantic.read` | read | none | none | 128 KiB |
| `ontology.rule.evaluate` | Ontology | `ontology.semantic.read`，签发及事实读取另核验 `service.data_read.execute` | read | none | none | 128 KiB |
| `platform.capability.context` | Ontology | `ontology.semantic.read` | read | none | none | 32 KiB |
| `platform.capabilities.list` | Ontology | `ontology.semantic.read` | read | none | none | 128 KiB |
| `transfer.task.create` | Transfer | `transfer.task.create` | write | none | none | 256 KiB |
| `transfer.task.draft.build` | Transfer | `transfer.task.create` ∩ `meta.catalog.read` ∩ `system.engine.read` ∩ `manager.data_item.read` | read | none | none | 128 KiB |
| `transfer.task.config.check` | Transfer | `transfer.task.create` ∩ `meta.catalog.read` ∩ `system.engine.read` | read | none | none | 128 KiB |
| `transfer.task.start` | Transfer | `transfer.task.execute` ∩ `transfer.task.read` | write | owner_policy | none | 64 KiB |
| `transfer.execution.get` | Transfer | `transfer.task.read` | read | none | none | 64 KiB |

`workflow.draft.generate` 走 Agent 委托，同一 Copilot HTTP 端点也允许普通用户直调。入站服务令牌拒绝要求与内部服务调用见[工作流入口身份](workflow/Develop资源与执行.md#copilot-工作流入口身份)，实际缺口见[守卫缺口与验收边界](workflow/Develop资源与执行.md#当前守卫缺口与验收边界)。

#### 引擎发现

`engine.list` 2.0.0 的 `all` 与 `workflow` 均用 `list_engine_summaries()`，只返 `id/name/engine_type/lifecycle_state/connection_status`。连接状态仅为最近观测。System 管理 API 与 SDK `list_engines()` 仍返回完整脱敏管理数组。

- `all` 不隐式过滤或截断，超过表中上限即失败。`workflow` 仅选 active 且 `engine.capabilities/v1` 明示 `compute.workflow.supported=true` 的引擎，不读 `is_active` 或猜测缺失状态。
- 检查点只取校验后数组的直接成员，不递归，不接受 `engines` 包装或 `type` 别名。

#### 本体与平台目录

- `ontology.classes.list` 仅按用户指定 ontology_id 列激活原生类。`ontology.class.context` 必须绑定前者的 revision、generation、activation_version，仅返指定类、完整祖先、继承属性、直接端点关系及直接绑定规则。两者均为 `knowledge_kind=native_definition`，不认证实例、不执行规则或读业务数据。激活变化报 `ontology_activation_changed`，须重读确认。管理修订不可委托，租户显式授予独立语义读权。
- `ontology.rule.evaluate` 要求用户明确对象 ID。Runtime 核对当次原文、正式类上下文的激活绑定和已观察规则标识，拒收服务名、查询、原始事实或来源凭证。按 [OAuth 规范](addp%20OAuth授权规范.md#九受委托访问令牌)绑定并一次性消费。直接展示 Owner 对指定观察日单记录的判定和修订，`unknown` 仅指业务证据不足，授权失败报 Tool 错误。
- `platform.capabilities.list` 无参数，在同一只读 PG 快照完整核验激活目录，最多 32 项。空数组不能推断模块不存在或无权限。损坏或超限即失败，不截断、跳项、换源或回退静态 Skill。须有 AgentRun/ToolCall 委托和步骤审计。选定能力后按[平台定义](#47-平台-transfer-语义与创建)及当前 Manifest 核验装配。

## 四、执行语义

### 4.1 ToolExecutor

[ToolExecutor](../../common-python/addp_common/tools/executor.py) 负责 Manifest 到 SDK 的唯一执行映射，按序执行。

1. 按稳定名称取定义（`tool_not_found`），再校验输入 Schema（`invalid_arguments`）。
2. 绑定非空 `agent_run_id`、`tool_call_id` 用于委托及审计。用入站 User Access Token 向 System 申请精确 `audience + scope` 的短期 Delegated Access Token，复核 audience、scopes、AgentRun 和 ToolCall。
3. 只用委托令牌经 SDK 调 Owner，按[公开错误规则](#七错误与安全)转换失败。禁止缓存委托令牌、转发源用户令牌或重试 write Tool。
4. 先验输出 Schema，再查紧凑 JSON 字节上限。禁止旁路返回原响应。

### 4.2 长任务与大结果

长任务由 Owner 创建 execution，Tool 返回 `execution_id`，不等待完成。Develop 用 `execution.get`，Transfer 按 [4.8](#48-transfer-运行审批与执行读取) 读取。最终消息只按声明给 ResultRef、locator 或 Owner 结果引用。

禁止无界表格、地图、文件、A2UI Surface 或 Owner 大对象进入上下文。超限报 `result_too_large`。已通过 Schema 与 `max_bytes` 的受限结果在 Adapter、工具事件和当前 ToolMessage 保持完整，不按字符截 JSON 或另设冲突限额。持久化限[安全事件投影](addp智能体交互协议规范.md#42-安全持久化与回放)。

### 4.3 `workflow.run`

首次只传 workflow 执行输入，禁带审批字段。Owner 返 `approval_required`，不创建 execution。恢复同一 Tool 只传 `approval_id + request_fingerprint`，不得重传 workflow payload。

[审批状态机](addp%20OAuth授权规范.md#91-委托写操作审批)规定身份隔离、过期、拒绝、一次性消费与跨 Run 重放。Manifest 必须声明 `approval_forbidden`、`approval_not_found`、`approval_not_approved`、`approval_rejected`、`approval_expired`、`approval_request_mismatch` 和 `approval_already_consumed`。

### 4.4 `resource.children.list`

已有 Catalog 范围、未定具体数据项时传 `engine_id` 和可选 `parent_locator`。Meta 按当前 Tenant 和目录核验父节点，省略时取引擎真实根，禁止客户端拼根。返回标准树中的父节点及直接子资源，不递归。容器只限定发现范围，不能充当输入数据或执行目标。

### 4.5 `resource.facts.get`

`resource.facts.get` 3.0.0 是查询、Workflow、Notebook、Transfer 生成前确认具体输入的唯一入口。

1. 只收 Owner 返回的业务 ResourceLocator，含正整数 Engine ID、`type` 和唯一正整数 `item_id`，禁带 `node_id`。委托前由 Manifest 拒绝目录节点和无身份路径，报 `invalid_arguments`。`type` 只是原生 Catalog 术语，不靠类型白名单或路径猜身份，不自动改写 locator 或换 Tool。目录和父节点用 `resource.children.list`、`resource.ancestors.get`。
2. Manager 复核真实身份、当前 Tenant 的引擎权限和 Meta 扫描事实。只返回规范 locator、Source Engine、`source_engine_type`、`full_name`、`query_references`、`schema_coverage`（`complete|sampled|unknown`）、字段路径及必要空间事实。结构投影不授读权、不读或返回原始行。动态结构依赖 Meta 深扫，缺事实须明确失败并请用户刷新，禁止用样本兜底。`data.preview` 仅用于明确请求查看样本。
3. Owner 沿租户绑定的 Meta item 与有序祖先链核对 item/engine/tenant 和父子关系，经 EngineCatalogPath 构造 `ResourceFact.query_references`。各语言用 `{parts: string[]}` 保留中文、空格、点号和引号。locator 仅寻址，`full_name` 仅展示和标识，不拆洗为查询名，不兼容平面 `query_names`。分段规则见[查询校验](#查询资源事实与校验边界)。

### 4.6 `query.draft.generate`

`resources[]` 只放[核实的数据项](#45-resourcefactsget)。可选 `resource_scope_locator` 仅限发现范围，与实际资源和编辑器候选 `current_query` 互斥。容器不是资源事实，执行范围归 Develop 任务或 execution。

**MongoDB 资源确认**

- 仅选 database 且编辑器空时，Develop 传 `resources=[] + resource_scope_locator=<database locator>`。Copilot 按 `resource.children.list → resource.facts.get` 有界枚举和校验直接 collection，原样供用户确认后才填资源。不依赖全局搜索，不让模型先猜角色、搜索词或候选。
- 已有 MQL 时，Develop 从单个 JSON command object 解析 `find/aggregate/count/distinct` 主集合和 `$lookup.from`、`$graphLookup.from`、`$unionWith` 引用。按选中 database 的 Owner Catalog 逐一解析 locator 并提交，无需逐个点选。不存在、越库或不唯一先澄清，不回退枚举或模糊搜索。
- 除用户明确变更外保留原主集合。已有文本不能替代字段事实或跳过资源校验。database locator 禁入 `resources[]`、`current_query` 和生成的 MQL。

**计划与候选**

1. Copilot 先校验结构化 Query Plan。通用计划中 `collections[]` 各用已验证的 `{parts:[...]}`，另四类字段为字符串数组，operation 取平台枚举。MongoDB 专用计划的 `collection` 保留单个原名，精确匹配 Owner 单段引用。
2. MQL 集合比较用强类型语义计划与确定性编译器，仅引用已验证的实体字段、数组元素身份字段与两个实体值。按身份字段去重求交并集，仅支持共同元素数、Jaccard 或以较少一方为分母的重叠系数。只说“重叠度”须澄清，禁止模型默认算法或自由生成 MQL。
3. 计划通过才生成候选，按[查询校验](#查询资源事实与校验边界)核对只读、集合、字段、参数和计划覆盖。MQL 仅用已验证字面字段路径，禁用 `$objectToArray` 等枚举记录键。计划解析或校验失败至多受限修复一次，候选失败至多受限重生成一次，均无旁路。
4. 返回完整 `query` 与 `query_parameters[]`，定义须与 SQL `:name`、Cypher `$name`、MQL `{"$param":"name"}` 或 PostgreSQL 裸关系参数逐一吻合。`type` 须符合 Engine capability，`default` 均可选，无引用返回空数组。Develop 原子回填编辑器与参数面板，负责最终任务、预检及执行。

### 4.7 平台 Transfer 语义与创建

#### 能力选择与草稿

Ontology 的 `platform.capability.context` 随代码发布只读概念、关系和操作前提，返回 `knowledge_kind=platform_definition`、revision、digest。首个能力为 `transfer.task.create`。不混入 Tenant 原生定义、连接、HTTP 地址、权限或可用性。实际资格及资源事实由 System 和 Owner 核验。

Runtime 只主动读取[正式目录](#本体与平台目录)选中的定义，按 operation 和 requirements 在 Skill 白名单内收窄 Tool，无须同一 Skill 全部能力已发布。查询执行不装配创建或启动。进入声明的可选后续操作前必须读其定义。

**可选生成**　`transfer.draft.generate` 4.0.0 由 Copilot 提取意图和辅助生成，不替代正式构建。Agent 经 Owner Tool、Transfer 向导经 Owner API 发现并核验源和目标父节点，再提交确认的上下文。Copilot 不调资源 Owner、不二次委托、不借 Service Principal 读资源。

- 无资源只返回 `status=intents_ready` 与 `intents[role,search_queries]`，无候选或虚构 locator。引擎范围归调用方，拒收 `source_engine_id`。有资源缺完整配置则澄清。完整配置生成只用 `transfer_generation`，不依赖 `resource_resolution`，配置已确认可跳过生成。
- `resources[]` 至多一个 ResourceFact，必填 `role + locator`，其余只取核实事实，禁混搜索候选 `name/item_type`、行粒度或投影选择。运行边界、装载、两端和转换归 `task.config`（含 source/target endpoint 和 transforms），查询只存 `task.config.source.query`，映射只存 `task.config.transforms`。委托和 HTTP 前按 Schema 拒绝缺角色、未知字段和层级错误。
- Copilot 核结构、定位符、引擎及类型一致性，沿用用户的查询、运行边界、装载和目标策略。只辅助名称、描述及直接映射。有查询时只能改已有且匹配输入字段的映射，禁从集合 Schema 追加未确认列或猜别名。不执行查询、创建或启动，输入输出不证明资源真实或获权。Query/Workflow 的编排须单独验收。

#### 构建、预检和创建

`transfer.task.draft.build` 经 Transfer `POST /task-config-drafts` 编译已确认选择，拒收源 schema 和原始查询。SDK 按唯一创建契约校验返回的 `arguments` 并原样使用。见[草稿构建](../../transfer/docs/transfer-基本概念及配置说明.md#只读草稿构建)和[参数来源与恢复](addp智能体交互协议规范.md#参数来源与恢复)。

`transfer.task.config.check` 和 `transfer.task.create` 共用 Manifest 输入 Schema 与 SDK 请求构造。Runtime 在复核和创建前、SDK 在委托和调用前均按此校验，Owner 复核委托限制及当前授权。

- **创建 3.0.0** 仅允许 `bounded + snapshot + native table`。SDK 固定空 schedule、`enabled=false`、`auto_scan_metadata=false`。显式指定映射和 `target.policy`，`apply_mode` 只收 replace 或 append，拒绝 upsert 和 keys。不在 Agent 另建枚举。
- **字段类型**　`field_mapping.fields[].target_type` 取 Manifest 与 Common 核对的 ADDP 标准标识，拒绝 `text`、`boolean`、`jsonb` 等 DDL 名及大小写、空白变体。Ontology 不复制映射。目标支持、值转换与编码仍由 Transfer 和 Provider 核验。
- **预检**　只读控制面快照，不建任务、不读业务行、不做 DDL。完整返回 `addp.transfer_task_config_check/v1`。HTTP 200 不代表支持。`unsupported` 阻止创建，`unknown` 须说明未检查项与运行时检查要求，经知情确认仅可存未运行定义，`supported` 也不保证执行。委托、依赖、报告校验失败不能转 unknown。观察时间单独变化不算配置变化，摘要不授予权限。
- **提交**　按[最终确认](addp智能体交互协议规范.md#原参数创建与最终确认)重核配置与事实，经唯一 `POST /task-definitions` 保存。无需执行审批，返回实际 task ID、status、desired_state，无 execution ResultRef。不授 `transfer.task.execute`，不启动、调度、扫描或写业务库。结果不明须人工到 Transfer 核对，禁止自动重发。

### 4.8 Transfer 运行审批与执行读取

**启动范围**　`transfer.task.start` 仅接受已保存、未启用、无调度、无自动扫描的 bounded/snapshot/native table 任务，目标 replace/append，不消费特殊角色保护方式。创建确认、预检、本体定义均不授予运行批准。

| 操作 | 身份和效果 |
| --- | --- |
| 首次 `POST /task-definitions/:id/start` | 只传 task_id。Transfer 仅存 pending 审批，返回 `approval_required`、interaction_id、完整受限配置摘要、指纹及期限，不建 execution |
| `POST /run-approvals/:id/decision` | 共享卡片展示配置及 replace 影响。用户手动选择批准或拒绝，浏览器以本人身份直交决定与展示指纹，无须跳转。Agent 后端与委托 Tool 不代批，决定不启动 |
| `GET /run-approvals/:id` | 限原用户、原 Tenant Membership 与授权版本。Agent 同步恢复时核实 Owner 状态和审批引用，不采信客户端或猜测旧 Run |
| 恢复同一 start | 仅传同一 task_id、approval_id、request_fingerprint。Owner 绑定 Tenant、Principal、Membership、授权版本、AgentRun 与全部执行输入，拒绝配置变化、过期、拒批或跨 Run 重放。审批消费、执行关联和任务 claim 在同一 Owner 事务提交 |

**恢复**　Runtime 重读启动本体。需启动或读取执行时核对语义身份，变化报 `run_review_changed` 并要求重新复核。批准后先消费并持久化本地确认，再经原 Adapter 调一次。已消费且有确定 execution_id 时只读原执行。模型不得改配置或决定重发。失败或结果不明不自动重试，启动失败保留原任务 ID，不重建。执行授权、数据资格及 Security 保护仍由 Owner／System／Worker 核验。审批不保证业务读写成功。

拒绝或过期不启动，无执行收尾不因本体变化要求重审。身份或指纹不符、状态未知或读取失败拒绝恢复。决定报错、正式 expired、卡片移除与回放遵循[交互生命周期](addp智能体交互协议规范.md#32-生命周期)。

**执行读取**　`transfer.execution.get` 仅经 `GET /executions/:execution_id` 和精确同名 Scope，沿当前 Tenant 任务历史／本人一次性执行范围，仅返身份、状态、读写计数、时间和类型化诊断。排除原始配置、任意 metadata、checkpoint、业务值和原始错误。独立于 Develop 的 `execution.get`，不新增 ResultRef。HTTP 200、pending/running 或 AgentRun `completed` 都不证明同步成功。终态、写入计数和目标内容分验，内容另走有权读取，不自动扫描或取样。

## 五、Adapter 边界

### 5.1 Python SDK

Python SDK 负责 HTTP、认证头、请求和响应解析；不负责 Agent 规划、Skill 加载、审批决定或 owner 业务状态。业务模块的 client 方法是 ToolExecutor 的唯一远程调用实现。

### 5.2 CLI

CLI 只负责参数解析、调用 ToolExecutor 和进程协议：

```text
addp tools list
addp tools get <tool-name>
addp tool call <tool-name> --arguments '<json>'
```

成功时 stdout 只输出 Tool 结果 JSON；失败时 stdout 输出 `ToolExecutionError.as_dict()` 的标准错误 JSON，stderr 只输出诊断，进程使用稳定非零退出码。CLI 不实现第二套 HTTP client 或审批逻辑。

### 5.3 Agent Tool Provider

内置 Agent Provider 只把稳定 Tool 名和 JSON Schema 映射为 Runtime Tool，并把结构化调用交给 ToolExecutor。它可以生成 Runtime 事件和受限审计投影，但不能改变 Tool 输入输出语义。

当前不开放 MCP Adapter。只有存在真实外部消费者、宿主协议和隔离评测后，才可在同一 Manifest、ToolExecutor 与 SDK 主线上增加薄 Adapter；不得新建 Tool Core。

## 六、ResultRef 声明

ToolExecutor 返回 Owner 结果。仅 Agent Runtime 可按 Manifest 构造[消息引用](addp智能体交互协议规范.md#61-resultref)，不猜测 ID 或另建全局 Artifact。`none` 禁止转换，`locator` 仅引用可信 ResourceLocator，`execution` 以 `addp.result-ref/v1` 引用 Owner execution。

## 七、错误与安全

### 批次调度

同批 Tool 按模型返回顺序进入唯一 Runtime 调用路径。每项等前项完成后复查停止状态，不能按并发到达或锁顺序执行。失败、暂停、终态、取消或异常退出即停止，余项不得进入 Adapter 或自动重试。

按正式调用而非自然语言关键词选择本批输入。[Runtime](../../agent/backend/graph/factory.py) 在调度前按下列顺序取首个适用分支，未选调用不执行。

1. 新 Transfer 草稿的 `data.search` 与构建同批时只取首个搜索，先完成来源确认。
2. 有 `transfer.task.draft.build` 时只取首个构建。同批预检不能消费尚未返回的参数。
3. 有已装配的显式 `transfer.task.config.check` 时只取首个检查，优先于澄清及其他工具。输入 Schema 错误可在下一轮修正，不恢复被移除的调用。
4. 有 `request_clarification` 时只取首个澄清，否则保留原顺序。选中多个计划更新报 `invalid_plan_batch`。

显式与自动检查的收尾见[预检报告](addp智能体交互协议规范.md#预检报告与草稿卡片)。

### 搜索续查与失败

`data.search` 2.0.0 在同一委托 ToolCall 内顺序消费 Manager 批次，固定查询、Engine、批次大小及令牌、Client、AgentRun、ToolCall 绑定。严格核对 results、page_size、exhausted 和前进游标，空批有游标也续查，直至满足 limit 或全部来源耗尽。后续调用不可见 cursor，不返回旧 total 或页码，不扩权。

- 依据变化、到期或容量错误保留公开码并终止。`manager_search_isolated` 明示索引出口保护隔离，不能推断零召回、权限不足或外部清理完成。
- 普通发现时 Owner、委托、响应或 Adapter 错误终止 AgentRun，保留稳定归因，发 AG-UI `RUN_ERROR` 并保存公开失败消息。仅输入 Schema 错误允许修参。不能仅记失败步骤后报成功，也不让模型另选路线。
- 仅成功零召回可按 Skill 有界补查同义词。[限定引擎的 Transfer 新草稿](addp智能体交互协议规范.md#新草稿的源选择)按专门澄清规则处理。失败不自动重试、不解除隔离、不改用目录、样本或扫描。原已限定容器的[目录发现](#44-resourcechildrenlist)独立适用。故障处理后由用户显式发起或重试。

### 错误投影

本体读取及 Manager 搜索沿用 Owner 的 `{error, error_code}`，不要求 HTTP 返回 Runtime 私有嵌套结构。ToolExecutor 转为 ToolExecutionError，仅透传 Manifest 声明的业务码和对应公开消息，其他 HTTP 错误归 `owner_api_error`。公共错误如下。

- `tool_not_found`、`tool_not_implemented`；
- `invalid_arguments`；
- `delegation_rejected`、`delegation_unavailable`、`invalid_delegation_response`；
- `owner_api_error`、`owner_api_unavailable`、`invalid_owner_response`；
- `result_too_large`。

错误消息与 details 禁含 Token、完整请求 payload、审批指纹、Owner 私有响应或模型隐藏推理。

## 八、变更与验证

先确认 Owner、正式 API、权限与状态归属，概念冲突先订正规范。沿调用链同步 Owner API、Swagger 与双语错误、SDK、Manifest、ToolExecutor、Adapter、CLI、Skill 和评测。移除旧名称与输入旁路，确保 Manifest 严格加载且各层只有一条实现路径。测试输入、输出、授权、错误、字节上限及业务副作用。

从根目录按[标准入口](addp测试与验收规范.md#三标准入口)验证。Tool 与 Adapter 变更至少覆盖 Agent 离线评测及其内含的共享 Python 全量回归，按影响补充其余门禁。

| 验证范围 | 标准入口与覆盖 | 未覆盖项与结果边界 |
| --- | --- | --- |
| 共享 Python 回归 | `make test-common-python`：按标准解释器运行共享库全量 pytest，覆盖现有 Manifest、SDK、ToolExecutor、CLI 等用例。 | 不证明真实 owner 服务、跨模块拓扑或模型调用可用。 |
| Agent 离线评测 | `make test-agent-eval`：场景契约、Agent 后端测试及共享 Python 全量测试；采用脚本化决策和受控响应。 | 不调用真实 LLM 或在线 owner API，不包含 Agent 前端门禁。 |
| 授权与发布期投影变化 | `make test-authorization`：授权清单、生成投影、覆盖报告及 Swagger 路由覆盖。 | 声明一致不代表真实路由守卫已按契约拒绝越权。 |
| owner API、Handler 或消费端变化 | `make test-module MODULE=<owner>`：运行该 owner 自动发现的 T0–T3 门禁。 | 只证明实际登记并执行的用例；未编写的身份矩阵和 T4/T5 不计入。 |
| 共享依赖或多个 owner 受影响 | `make test-changed`：按当前改动与真实依赖选择受影响 owner。 | 不等于全仓执行，也不包含真实跨模块 Online 或发布认证。 |

[离线门禁](addp智能体评测规范.md#52-离线门禁)另列 Agent 前端入口。按[测试分层](addp测试与验收规范.md#二测试分层)记录输入版本、环境和实际执行范围。[发布门禁](addp智能体评测规范.md#53-发布门禁)校验已有证据不代表当次在线调用。工作流生成按[当前守卫缺口与验收边界](workflow/Develop资源与执行.md#当前守卫缺口与验收边界)分列普通用户、委托和服务身份的接收与拒绝。失败、未运行或未覆盖均不算通过。

## 九、相关文档

### 查询资源事实与校验边界

Query Runtime 与 Source Engine 的 `engine_id` 分别核对。Native 要求一致，联邦只接受 capability 声明的 `federation.source_engine_types`。Copilot 与工作台按目标引号规则渲染 [Owner 分段](#45-resourcefactsget)，不从 locator、引擎名或 full_name 推导。`sampled/unknown` 不足以断言字段不存在。

| 已注册语言 | 查询引用及校验 |
| --- | --- |
| `sql` | 原生 `query_references.sql.parts` 保留真实 namespace/table。联邦 `query_references.federated_sql.parts` 在真实分段前加既定虚拟源别名，对象表用 Owner 确认的虚拟表别名。原生解析器按段比较，AST 限单条只读、已核表和字段 |
| `mql` | `query_references.mql.parts` 只允许一个原始 collection 名，按[草稿计划](#46-querydraftgenerate)精确校验 |
| `cypher` | `query_references.cypher.parts`，拒绝写操作，校验已验证属性 |

其他语言报 `query_language_unsupported`，不得退回通用 prompt。

[术语表](../concepts/addp术语表.md) · [Skill](../skills/addp-Skill规范.md) · [交互协议](addp智能体交互协议规范.md) · [评测](addp智能体评测规范.md) · [OAuth](addp%20OAuth授权规范.md) · [授权上下文](addp授权上下文规范.md) · [API](addp-API设计规范.md) · [Swagger](addp-Swagger集成指南.md) · [共享 Python](../../common-python/README.md)
