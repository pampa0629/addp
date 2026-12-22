# Agent 模块设计共识

[模块入口与验收范围](../CLAUDE.md) · [请求时序](当前实现的时序图分析.md) · [工作区](#对话工作区三批实施契约) · [执行内核](#进程内执行内核) · [Transfer](#transfer-参数来源职责) · [认证](#六认证)

## 一、模块定位

Agent 负责自然语言请求从接纳到展示的全过程，包括会话历史、Skill 路由、AgentRun、澄清、受限步骤审计和结果引用。平台维护 Skill 与 Tool 声明，Ontology 发布能力语义，Inference 解析模型，Copilot 承担结构化生成。各 Owner 独立裁决权限、保存审批并执行任务。Agent 的计划、报告和卡片只表达各自来源能够证明的事实。

<a id="对话工作区三批实施契约"></a>

### 对话工作区

[工作区与计划投影](../../docs/spec/addp智能体交互协议规范.md#对话工作区与计划投影)规定列表、版本冲突和计划上限。[路由与权限表](../CLAUDE.md#api-接口)列出各入口的独立授权。

- **能力首页**从正式注册表读取 Skill 身份和方法，Agent 维护双语名称、示例并校验登记完整性。示例只填输入框，提交仍走正式路由。目录不能证明授权、服务在线或可执行，也不能代替本体目录。
- **会话组织**在当前用户与租户内按标题字面检索，默认未归档，置顶优先，再按更新时间、ID 倒序。界面只对当前页分组。组织写入在事务内核对版本，更新递增，冲突保留编辑供用户显式重载。`agent.session.update` 属于既有 `tenant.ai_user`，不附带业务权限。
- **归档与接纳**锁定同一会话行。先归档则拒绝新消息、恢复和重试，已接纳运行继续。归档详情、待答内容和 Owner 页面仍可读，Renderer 只禁用提交，恢复后原位可答。服务端独立检查。审批在锁前按身份只读预取，锁内重读 Interaction 并核对 Owner、指纹与状态，锁不跨模型或业务 HTTP。
- **侧栏与计划**仅有 `agent.run.read` 时加载本人运行审计，普通聊天不依赖它。成果定位回来源消息，不建 Artifact 表或状态缓存。Harness 的 `write_todos` 是可选私有动作。每次最多 12 条、每条 300 字符。同一回复用稳定 Activity 原位更新计划，后续回复不改历史快照。[恢复实现](../backend/services/plans.py)按当前用户与租户从已提交的 `ACTIVITY_SNAPSHOT` 安全事件读取最新计划并校验归属，协议中“已提交历史消息”的表述待统一，不持久化框架状态。暂停或终态不自动完成条目，计划进度与真实步骤、正式报告分列。

<a id="工作区体验增强三批实施"></a>

### 工作区操作与草稿移交

会话栏首行放首页和新对话，次行搜索，筛选菜单显示归档范围与刷新。个人菜单分组放组织操作和删除。底部设置复用 Console `/configuration/agent`，只对 `agent.configuration.read` 可见，不增设凭据入口。侧栏展开后顶部可收起，正文计划和步骤技术摘要默认折叠，侧栏保留完整计划。

| 操作 | Agent 保证 |
| --- | --- |
| 查找、复制、导出 | 只查已加载的可见文字，复用消息定位，支持跳到最新。复制已显示的回复或代码。Markdown 仅含已加载用户／助手文字和来源标记，排除协议数据、交互、批准、检查点与隐藏结果，不用作任务配置 |
| 偏好 | 按浏览器内的 User/Tenant 隔离，明确保存范围，不跨设备同步。语言和主题由平台管理，快捷键与展开只影响 UI。新 Run 的 `forwardedProps.replyDetail` 仅接受 `standard/concise/detailed`，冻结到 `checkpoint.reply_detail`，恢复不可覆盖。本轮明确要求优先，不改原文、权限或正式报告 |
| 历史定位 | 按[长会话读取协议](../../docs/spec/addp智能体交互协议规范.md#52-长会话消息读取与索引)默认读 20 条并签名续读。目标取首个用户请求，成果、资源和待答来自全会话索引。引用仅展示正式结果或预检草稿的历史来源与目标，不推断当前可用性或权限，不从自由文字建立可信资源或长期记忆 |
| 另开会话 | 仅复制所选文字到可编辑草稿，替换未发送输入前确认，显式发送才建会话和 Run。不继承 Interaction、审批、预检、检查点、草稿引用或资源事实。独立模块只在组件内填入 |
| Console 移交 | `NavigationDraft` 只含 `kind=agent.message-draft/v1` 和 `text`，绑定当前身份与精确 `/agent`，内存单次领取，最多 60 秒、共 4 KiB。超限要求缩短，禁止截断、自动发送或写入 URL、history state、存储与日志。领取前暂停输入、发送和切换，成功、空结果或明确失败后解除 |

过程面板仅在所选 Run 等待且最后完成的 `request_clarification` 明确为 `transfer_source_selection` 时提示选择数据源，其他情况通用提示。待处理入口只打开本会话交互列表。失败按安全码双语说明，保留可展开详情，仅在没有工具调用时提示无工具步骤。

### 进程内执行内核

[Harness 工厂](../backend/graph/factory.py)每次请求独立调用 `create_deerflow_agent`，依赖固定在 [requirements.txt](../backend/requirements.txt)。不部署 DeerFlow Server，不启用框架持久化、内置业务工具、Shell、文件、浏览器、子代理、记忆或自主审批。产品镜像保留 `/app/agent/backend` 与 `/app/skills`，增量构建计入根 `skills/`，检查应用导入、Skill 装配和依赖一致性。开发与容器共用加载器。

1. **重建**使用 ADDP 语义检查点、预算内历史、摘要和 Skill。AgentRun UUID 只进业务上下文，不写框架 `configurable.run_id`。同一 Run 固定首次解析的 `reasoning` Profile，路由与工具推理不随恢复换模型。
2. **调度**由 ADDP 中间件控制轮数、顺序、事件和暂停。显式正式预检优先，其次有效澄清优先于同批业务调用。其余按模型顺序等待前序完成，拒绝重复身份，失败、暂停或取消阻断排队副作用。通过 Manifest 结构及字节校验的受限结果完整进入当前 ToolMessage，不截 JSON。
3. **回答**由 Inference 纯文本流经共享 LangChain Adapter 进入 AG-UI。路由只作结构化决定，Skill 用私有 `answer_ready` 切到无工具回答，仍消耗原轮数。非文本块拒绝，耗尽直接失败，不追加模型收尾。分阶段调用可能增加开销。
4. **重启**只允许一个当前 Agent 实例。[启动](../backend/main.py)在数据库核验后[检查遗留运行](../backend/services/runs.py)，仅将属于其他实例的 `running` 置为 `failed/runtime_process_lost`，保留本实例、无实例标识的旧记录和 `waiting`。部分正文仍未完成，不取消 Owner 执行、不自动重试。

## 二、唯一交互协议

[交互协议](../../docs/spec/addp智能体交互协议规范.md)定义 [AgentRun 身份](../../docs/spec/addp智能体交互协议规范.md#31-身份)和[唯一流入口](../../docs/spec/addp智能体交互协议规范.md#41-唯一入口)。新目标创建逻辑 Run。协议 `runId` 可随调用变化，回答澄清按 `Interaction.agent_run_id` 恢复原 Run，沿用已登记 Skill 和 Tool 白名单，不重跑主路由。

**目标选择**以本轮为准，历史只用于解析指代。先判草稿动作，`inspect` 必须配 `skill=null`、`needs_platform_semantics=false`，`create` 必须配 `skill=null`、`needs_platform_semantics=true`。矛盾输出拒绝，诊断只记录封闭动作与字段有无，不自动改写或重试。只有明确要求按原稿创建才用 `create`。“按原参数只预检、不创建”清空 `draft_action/draft_ref`，按当前配置预检处理。

**平台语义**遵循[平台能力消费](../../docs/spec/addp本体定义与发布规范.md#八平台能力与图依赖消费)。普通对话及普通 Skill 的引擎、公开算子读取无需目录。对 `platform_routed=true` 的 Transfer，模型先判是否需要目录，Runtime 经 `platform.capabilities.list` 取激活定义，再由模型按概念、条件和效果选择能力。Runtime 核对 Owner、Skill 和工具白名单。禁止直接选 Skill、默认取首项或目录失败后回退。创建、运行审批和执行观察独立，多步目标先选必要操作，不为运行重建任务。

**澄清**使用私有 `request_clarification`，持久化 Interaction 后以 interrupt 和 `ClarificationChoice` 暂停。引擎候选取本 Run 的 `engine.list`，资源取搜索、祖先、直接子项、正式结构事实或预览中已观察的 locator。候选由 Runtime 重建，未观察则报 `clarification_option_not_observed`，不建交互。[文字恢复](../../docs/spec/addp智能体交互协议规范.md#51-用文字回答当前澄清)只适用于唯一待答澄清，最多 2000 字符，精确匹配才采纳服务端候选。其他文字只补上下文，令旧创建复核失效，不能批准。气泡从同身份 Interaction 恢复选项名，不展示候选事实或指纹。

## 三、持久状态

部署与启动校验见[数据库 Schema](../CLAUDE.md#数据库-schema)。Agent 自管以下事实。

| 表 | 保留内容与限制 |
| --- | --- |
| `sessions`、`messages` | 会话版本、置顶与归档状态、摘要和水位，消息文本、完成标志、AG-UI 消息身份和有序 parts |
| `runs` | 生命周期、原用户消息绑定、语义检查点、错误与指标。`metrics` 只从步骤和事件计算调用、步骤、失败、事件、文本字符数与时长。`context_metrics` 只计入选、遗漏、截断和预算，不复制正文或估算 token |
| `run_steps`、`run_events` | Tool 与 Runtime 动作审计，按 Run 内 sequence 回放安全事件。`output_summary` 只含状态、数量、类型和字节数等，异常响应也不存原文前缀 |
| `interactions`、`skill_usage` | 持久澄清、Owner 审批的受限投影，以及独立的 Skill 用量统计 |
| [inference_scenario_bindings](inference_scenario_bindings表.md) | 场景到 Profile 的平台默认和租户覆盖，不保存供应商或凭据 |

[检查点与步骤](../../docs/spec/addp智能体交互协议规范.md#33-检查点与步骤)区分 `observed` 与 `confirmed`。单条 step facts、checkpoint、回放事件、消息 parts 分别最多 128 KiB、256 KiB、512 KiB、2 MiB，超限拒绝。不保存隐藏推理、框架内部状态、完整样本行或大结果。

**回放与重试**遵循[安全事件](../../docs/spec/addp智能体交互协议规范.md#42-安全持久化与回放)和[重试条件](../../docs/spec/addp智能体交互协议规范.md#43-取消与重试)。消息批次和安全事件事务提交后再发送，SSE `id` 承载 sequence，客户端按 `after` 续读，不重发消息或工具。取消、失败的部分正文可见但不进入未来上下文。允许重试时在同一 Run 另起助手消息，仅取原用户消息及之前的历史，排除含后续消息的摘要。缺原绑定时须重新发起。

**摘要水位**独立于页面窗口。[后台摘要](../backend/utils/summary.py)按[上下文预算](../../docs/spec/addp智能体交互协议规范.md#八上下文预算)保留最近 20 条完整消息。`summary_message_id` 定位本会话的 `(created_at, id)`，从水位后最早的合格消息起连续取至多 20 条。单条 6000 字符，截断有标记，原文不变。固定提示、已有摘要、角色和换行均计入 24000 字符，下一条放不下则留待下次。每次触发最多调一次 `general-chat`，非空摘要最多 2000 字符，锁内确认原水位未变才与实际送入的末条 ID 一起提交。失败、空结果或并发落后均保留现值。摘要只辅助指代，不作为参数、确认或授权。

### Transfer 参数来源职责

[草稿与原参数创建](../../docs/spec/addp智能体交互协议规范.md#34-草稿的稳定引用只读解释与原参数创建)规定引用与同参校验，[Transfer 创建契约](../../docs/spec/addp智能体Tool开放规范.md#47-平台-transfer-语义与创建)规定工具范围和权限。以下说明 Runtime 在何处阻断错误调用。

1. **限定来源**。只从本轮请求的引擎名称或类型原文取限定，搜索前核验正式引擎清单，恢复时重读。选择失效则撤销旧候选确认并重问。限定搜索零命中时固定展示引擎与查询词，暂停等待文字补充。搜索与构建同批先搜索，多 locator 持久化候选并暂停，构建须匹配唯一已确认候选，改选重新澄清。
2. **编译与绑定**。MongoDB → PostgreSQL bounded snapshot 由 `transfer.task.draft.build` 编译查询和映射。模型提交用户选择，默认字段映射只给 `path/target`，类型与可空性由 Transfer 推导。按正式 `name/path` 规范点号嵌套路径，不猜未知字段。`row_grain` 与字段保留独立，不展开数组不等于删除。显式转换仍须预检，Copilot 可选草稿不能替代编译或预检。
3. **恢复原件**。[参数绑定](../backend/agents/transfer_parameters.py)只接收正式构建步骤原始 `arguments`、已绑定历史 `draft_ref` 或本轮用户唯一完整 JSON。检查点只记来源身份、摘要和歧义标志，按所属用户、租户、会话及运行核回原步骤、消息或澄清回答。名称、描述、可选批大小是否存在、字段顺序、查询全文均须一致。多个或残缺配置先问，构建失败不能改走同批检查，拒绝也记录开始和结果。
4. **解释与修改**。`AgentDraftRef` 指向已完成预检的 `run_steps.input` 和同参 `facts.config_checks`，不复制可编辑参数。模型选择、服务端验证，多候选指代不明先问，损坏、错版或越界拒绝。`draft.inspect` 只读审计，不装配业务工具。预检状态、策略、结束条件及授权由 Runtime 据原报告说明，`bounded` 只描述执行边界。补充解释只给无工具模型选定的字段、映射或查询片段，非法范围拒绝。明确修改另走正式构建，原稿创建不继承旧授权、确认或资源事实。

#### 预检与创建

- [条件适配器](../backend/agents/platform_conditions.py)按[本体定义](../../docs/spec/addp本体定义与发布规范.md#九transfer-创建条件与复核)工作。每次装配创建工具的 Harness（含恢复）先通过白名单读取并审计 `platform.capability.context`。刷新前清旧上下文，失败终止。ResourceFacts 整体替换，不保留已消失字段。
- 显式检查只执行同批首个已装配检查。有效三态由 Runtime 按报告、精确草稿、固定完成提示结束，不再调模型或发起创建复核。普通草稿未经检查不得称已预检。输入错误可修参，服务、权限或响应错误清旧报告并终止，不能推为 `unknown`。
- 创建复核前和提交前均用 `transfer.task.config.check`。`unsupported` 拒绝复核与创建，可将范围、未检查项、运行要求和完整字段诊断交给当前模型，不含主体或绑定哈希。语义变化先问，新参数重检。`unknown` 需展示未检查项和运行要求并获知情确认，`supported` 也不保证目标适配、逐值转换或写入。报告限本 Run，不进静态本体图。
- 仅明确创建才触发 `transfer_create_review`。Runtime 按 `Accept-Language` 生成提示与按钮，文案不入指纹。普通创建只从同 Run、同协议调用的唯一已完成自动预检建立引用，原稿沿用原引用。确认后重读原件、本体、Manager 源结构和 Meta 目标父节点，复核确切参数、修订与摘要、事实和报告。只排除自然变化的 `observed_at` 及派生 `binding_hash`，其余稳定事实变化需同参重新确认。
- 匹配后先消费确认，等 AG-UI 消费者事务提交检查点并内部回执，再经同一 Adapter 调 Owner 一次，成功由正式响应固定收尾。文字答复、提交失败或回执前取消均不得创建，已发出的调用不承诺撤回。仅建 `idle/stopped` 任务，条件或依赖失败、结果不明均终止，不自动重试。

#### 运行审批与结果

按[运行审批与执行读取](../../docs/spec/addp智能体Tool开放规范.md#48-transfer-运行审批与执行读取)，浏览器在 Agent 页以当前用户向 Transfer 直接提交决定。Agent 后端只在恢复时核实 Owner 审批身份、任务和指纹。`approved` 重读启动能力、核对语义并持久消费本地确认后启动一次，无需模型决策或收尾。语义变化不启动，`consumed` 只查原执行，失败或结果不明不重试。

Owner 返回 `rejected/expired` 且身份和指纹匹配时结束等待并固定说明未启动。即使本体修订变化也不再复核，刷新不保留决策按钮，不依赖客户端时钟或自动续期。决定失败仅对 `409 + approval_request_mismatch`、`410 + approval_expired` 给专用本地化说明，其余通用提示。不直接展示 Owner 正文、不改原卡、不追加查询、恢复、审批或启动，共享客户端的 401 刷新机制保持不变。

## 四、前端边界

- 登录复用 `AuthLoginFlow`，MFA 与租户选择完成且 `session_issued` 后才导航。`@ag-ui/client` 通过 `createAuthenticatedFetch()` 与 Axios 共享刷新核心，不缓存静态 Token。会话与运行分页用 `DataPagination`，请求归 Agent。
- `MessagePartsRenderer` 按事件顺序展示文字、结果、交互与 Presentation 引用。卡片后文字另起 part，`content` 保留完整文字。Markdown 用 `MarkdownContent`，A2UI 处理器、Catalog、Vue Renderer 与 DAG、地图、表格复用 [common-frontend](../../common-frontend/README.md)。未知组件拒绝渲染，完整 Surface 不进模型。
- [草稿与报告组件](../../docs/spec/addp智能体交互协议规范.md#72-当前组件)从同一参数生成源、目标、边界、装载、策略和映射数，复用共享定位符及 Transfer 报告视图。参数、映射和复核代码块可展开，折叠不改确认值。报告只投影状态、时间、范围与诊断，不含主体、绑定摘要或动作。历史快照不声明当前可用性。
- [ResultRef](../../docs/spec/addp智能体Tool开放规范.md#六resultref-声明)只能来自 Manifest。execution 仅存 schema、Owner、kind 和 `execution:<id>`，用当前用户按需读取 Develop 详情，由共享 Console 地址解析器生成新窗口入口。无单一结果身份的搜索、预览与 locator 不升级为结果引用。

## 五、Tool 与客户端边界

从根 `skills/` 下各 `agents/addp.yaml` 装配白名单，LangChain 只适配 [ToolExecutor](../../docs/spec/addp智能体Tool开放规范.md#41-toolexecutor)，由 [common-python](../../common-python/CLAUDE.md) 统一访问 API。目录只取[父节点与直接子项](../../docs/spec/addp智能体Tool开放规范.md#44-resourcechildrenlist)，[正式结构事实](../../docs/spec/addp智能体Tool开放规范.md#45-resourcefactsget)只保留受限 Schema 和查询信息。

**搜索失败**　`data.search` 零召回与输入 Schema 错误按 Skill 处理。其余错误立即阻断同批后续调用，禁止模型重试或换路。`run_failed` 映射 `RUN_ERROR`，落库 `failed` 并写安全消息。`manager_search_isolated` 保持 Owner 归因，不改 Manager 保护状态。按[错误与安全](../../docs/spec/addp智能体Tool开放规范.md#七错误与安全)记录 `error_source=client|runtime|tool|owner|protocol`、稳定 `error_code` 和最多 1000 字符的双语安全 `error_message`，不输出原始响应或堆栈。

**工作流**　只有 `workflow.validate` 返回 `valid=true` 才可展示 DAG。[`workflow.run`](../../docs/spec/addp智能体Tool开放规范.md#43-workflowrun) 遇 `approval_required` 时用 `ApprovalRequest` 暂停。Interaction 只存 Develop 审批 ID、打开地址、指纹、摘要与状态投影，首步只存引擎 ID、任务数和是否有引擎专有配置，恢复步只存审批 ID 与指纹。完整载荷禁止进入交互、步骤和检查点。用户在 Develop 决定，Agent 仅打开页面或提交 `{action:"check"}`，正式返回 `approved` 或 `consumed` 才恢复。

## 六、认证

Agent 通过 `resolve_authorization_context()` 调用 System `/api/v1/system/auth/context`，不保存 `JWT_SECRET` 或自行解析令牌。资源归属与角色权限按[模块权限说明](../CLAUDE.md#iam-permission-所有权)检查。

| 调用 | 身份与限制 |
| --- | --- |
| 平台 Tool | 每次以原用户身份绑定 AgentRun UUID 和 `tool_call_id` 向 System 换取短期 `addp_dat_`。按 Manifest 的 Owner audience 和稳定 Tool 名 Scope 限定。Owner 默认拒绝，只有开放路由核实用户、租户、资源及审批后放行。ToolExecutor 不透传原始用户令牌 |
| 审批状态读取 | [Interaction 服务](../backend/services/interactions.py)用当前原始 User Access Token 只读查询 Develop 或 Transfer。客户端自报状态无效，恢复 Interaction 不产生批准或执行结果 |
| 模型推理 | [Inference 服务身份](../../docs/spec/addp%20AI推理接口规范.md#agent-场景与工具编排)只解析 `reasoning` 和 `general-chat`。租户显式绑定优先于平台默认，均缺失报 `inference_scenario_not_configured`。不回退环境变量、任意 Profile 或其他场景，Agent 不持有 Provider、Deployment、上游模型名、endpoint 或 API Key |

## 七、相关文档

[Skill 规范](../../docs/skills/addp-Skill规范.md) · [术语表](../../docs/concepts/addp术语表.md) · [API 设计](../../docs/spec/addp-API设计规范.md) · [统一登录](../../docs/spec/addp登录认证的统一要求.md) · [OAuth 授权](../../docs/spec/addp%20OAuth授权规范.md)（外部 CLI 的 PKCE／Device Flow 不由 Agent 实现）

[评测规范](../../docs/spec/addp智能体评测规范.md) · [门禁与历史证据](../CLAUDE.md#验证入口) · [智能体能力开放后续事项](../../docs/plan/ADDP智能体能力开放体系专题.md)
