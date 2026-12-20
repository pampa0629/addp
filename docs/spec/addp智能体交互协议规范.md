# ADDP 智能体交互协议规范

更新日期：2026-10-30

状态：正式规范。内置 Agent 的 AgentRun、AG-UI、消息 parts、Interaction、ResultRef、Presentation 和 ADDP A2UI Catalog 以本文为准。

## 一、适用范围

本文规定 Agent Runtime 与 Web 客户端之间的唯一交互协议，以及协议投影的持久化和安全边界。Tool 能力开放见 `docs/spec/addp智能体Tool开放规范.md`；owner 写审批的业务状态机见 `docs/spec/addp OAuth授权规范.md`；Agent 数据表和具体实现见 `agent/docs/agent模块设计共识.md`。

## 二、分层模型

ADDP 智能体交互分为四层：

1. AgentRun：Agent 模块持有的可恢复运行事实。
2. AG-UI：一次客户端协议调用的事件流和生命周期。
3. 消息语义：有序 text、ResultRef、InteractionRef 和 PresentationRef。
4. A2UI：Presentation 的声明式 UI 投影。

各层不能互相替代：Presentation 不是结果事实，浏览器动作不是审批事实，AG-UI `runId` 也不是 AgentRun 主键。

## 三、AgentRun 与协议调用

### 对话工作区与计划投影

会话组织字段为 `version`（非空 BIGINT，初值 1）、`pinned`、`archived`。列表 `GET /sessions` 唯一采用标准管理分页对象，接受 `page/page_size/search/archived`，默认未归档；检索仅对标题作字面量子串匹配，在计数与分页前应用 User/Tenant 条件。排序为 pinned、updated_at、id 倒序。`PATCH /sessions/{id}` 携带必填版本及至少一个 title/pinned/archived 字段；`DELETE` 的 JSON body 同样必填版本。版本冲突返回 409 与 `resource_version_conflict`，不改写本地编辑或自动重试。组织写入使用 `agent.session.update`，删除沿用 `agent.session.delete`。

归档不删除内容或取消已接纳的运行。当前身份仍可读取归档详情和历史；新消息、恢复和重试在接纳前锁定会话行检查 archived，归档时返回 409 `session_archived`，恢复后才可继续。Owner 审批状态在会话锁前按当前归属只读预取，锁内仍重读 Interaction 并核验 owner 身份、请求指纹和状态，不接受客户端自报批准。会话锁只覆盖接纳事务，不覆盖流式运行。自动历史摘要和首条消息标题初始化不得覆盖用户的组织修改或递增组织版本。

`GET /skills` 使用 `agent.session.read`，从正式 Skill 注册表返回已登记方法，供首页发现能力；不声明当前业务权限或运行可用性。示例只填入输入框，不绕过路由或立即执行。`GET /sessions/{id}/runs` 使用 `agent.run.read`，按当前 User/Tenant 和会话归属分页查询；详情继续使用既有 run API，步骤正文保持原受限投影。

Runtime 私有 `write_todos` 复用 Harness TodoListMiddleware，输入 todos 最多 12 条，content 非空且最多 300 字符，status 仅 pending/in_progress/completed。一次模型响应最多一次更新；与其他工具共批时仍沿原顺序屏障，正式预检/澄清优先规则不变。计划只表达模型报告的处理进度，不能当作业务成功、资源事实或审批；展示标题与正式执行记录、预检结论分开。

计划使用 Activity type `addp-plan`，内容 `{agent_run_id, todos}`，沿既有安全事件与 `presentation_ref` parts 保存。每次更新替换同一 Run 的当前计划投影，历史消息保留当时快照；同一 Run 恢复只从已提交历史消息读取最近一份，重新校验上限，不保存 LangGraph 私有消息、隐藏推理或完整 state。流式回放、刷新均使用同一投影。终态、暂停和恢复不自动完成条目。成果侧栏只索引现有 A2UI 成果与 ResultRef，不把计划或 Interaction 当作业务成果，不创建新的 Artifact 事实。

### 3.1 身份

AgentRun 使用 Agent 生成的 UUID，跨等待、断线恢复和失败重试保持不变。AG-UI `RunAgentInput.runId` 表示一次协议调用身份：

- 第一次调用的 `runId` 保存为 `initial_protocol_run_id`；
- 同一会话内不能重复创建相同初始协议调用；
- 恢复或重试可以使用新的协议 `runId`，但必须指向原 AgentRun；
- owner execution、Interaction、ToolCall 和 AgentRun 各自使用独立 ID。

服务端通过 `STATE_SNAPSHOT.agentRunId` 告知客户端稳定 AgentRun ID。所有查询、回放、取消和重试 API 均按当前用户与租户隔离。

### 3.2 生命周期

AgentRun 状态固定为：

```text
running -> waiting -> running -> completed
running -> failed -> running
running|waiting -> cancelled
```

`completed` 和 `cancelled` 是终态；`failed` 只能通过显式 retry 恢复；waiting 只能由对应 Interaction 的合法 resume 恢复。owner execution 生命周期不随 AgentRun 取消而自动取消。

AgentRun 的 `running` 状态表示当前 Agent 进程正在处理。每个新接纳的运行记录当前 Agent 进程的运行实例标识。进程启动时，带有其他实例标识的遗留 `running` 运行收敛为 `failed`，错误码为 `runtime_process_lost`，并保留已保存的部分正文和安全事件。缺少实例标识的历史运行不自动判定为失效，需由用户重新发起或由后续专门恢复流程处理。`waiting` 运行是持久交互，进程重启后保持等待并允许原 Interaction 恢复。异常退出收敛不取消 owner execution，不自动重试业务 Tool，也不把未完成正文标记为完成。单个 Agent 部署入口只允许一个当前运行实例负责本模块的 AgentRun。

Transfer 运行审批的合法状态检查收到 Owner 正式 `expired` 时，沿原 resume 完成 Interaction（answer.status 为 `expired`），由 Runtime 固定提示“审批已过期，未启动”并完成本次 AgentRun，不调用模型、启动或重新申请审批。该完成态不是批准或业务执行成功；原审批卡片随 Interaction 完成移除，持久消息、刷新及回放保持一致。客户端不能自报 expired 或仅按显示期限完成交互；Owner 不可达、身份／指纹不符和未知状态继续拒绝恢复。新审批只来自用户新的运行请求。

Transfer 决定请求失败时，Agent 只按公开契约中的 HTTP 状态与稳定错误码展示安全的本地化原因：`409 + approval_request_mismatch` 表示审批请求／任务配置不匹配，`410 + approval_expired` 表示本次审批已过期。两者均不得被通用失败提示遮蔽；未知码、状态与码不符、网络错误或非法响应仍使用通用失败，不直接显示任意 Owner 正文，也不解析本地化文案。错误展示不改变 Owner 或 Agent Interaction 状态，不隐藏卡片、不额外发起检查、resume、业务重试、重新申请或启动；共享客户端既有 401 认证刷新流程保持。用户单独检查审批状态是另一操作；随后读到 pending 或 expired，不能倒推前一次决定的拒绝原因。原始拒绝码缺失的现场必须保留证据缺口，受控浏览器反例不能替代该现场验收。

运行错误统一使用 `error_source + error_code` 归因。Agent 只把自身维护的双语安全提示写入公开 `RUN_ERROR`、AgentRun 和 AgentRunStep 的 `error_message`，不保存或展示 owner 原始正文、异常堆栈或网络响应正文。`client_disconnected`、`inference_upstream_unavailable` 和可确认未产生业务副作用的运行错误可提供显式“重试”入口；业务条件不满足、owner 调用失败、结果不明和运行进程丢失只提供“查看过程”或“重新发起”提示。所有恢复动作均由用户显式触发，不自动调用 Tool、resume、业务重试或启动。

### 3.3 检查点与步骤

语义检查点 Schema 固定为 `addp.agent-checkpoint/v1`，只保存已经观察和用户确认的紧凑事实，不保存模型私有状态、Token、完整 Tool 结果或审批 payload。检查点最大 256 KiB。

资源事实只由 owner Tool 返回值投影：`data.search`、`resource.ancestors.get`、`resource.children.list`、`resource.facts.get` 和 `data.preview`。其中 `resource.children.list` 只采集返回的父节点和直接子节点身份，不递归采集后代或 metadata 中的 locator；`resource.facts.get` 保存正式资源身份、字段名称及路径、类型、空值和主键等结构信息、Schema 覆盖状态及查询名称，不保存样本行、连接信息、字段默认值或生成表达式。资源澄清选项必须从检查点中已观察的 owner 事实重建；选项值或候选事实包含 locator 时，不得因模型填写的 reason 名称不同而跳过校验。恢复同一 AgentRun 时复用这些事实和用户已确认选择，不依赖上一轮模型私有消息栈。

AgentRunStep 记录稳定 Tool 或 Runtime 动作、协议调用 ID、ToolCall ID、受限输入投影、输出摘要、事实投影、错误归因和时间。step facts 最大 128 KiB；输出摘要最大 2000 字符。

### 3.4 草稿的稳定引用、只读解释与原参数创建

AgentDraftRef 使用 `draft:<已完成步骤 UUID>:<参数 SHA-256>`，来源只允许正式 `transfer.task.config.check` 成功完成步骤的请求参数及 `facts.config_checks` 中的同参报告。恢复时重新核对当前 Manifest、完整参数摘要和报告契约；损坏、错版或未知引用拒绝，不从聊天文字、旧模型回复或当前资源结构重建原配置。它是 Agent Runtime 对历史输入的引用，不是 owner ResultRef、可编辑业务实体或新的平台 Tool。

新 Run 只获得同一 User、Tenant、Session 已完成 Run 中最近八个已完成预检步骤的引用目录（不是全量目录）；路由模型只能选择目录中的确切引用。存在多个候选且指代不清时须询问，不自动选首项。具体快照按需经同一身份范围读取，既不复活终态 Run，也不复制其 checkpoint、确认或权限。查询引用不依赖业务模块当前可用，不调用 Owner API、重新预检、查询业务数据或创建任务；参数变化进入原 Skill 和正式预检路径，产生新引用。

历史参数读取统一记录 Runtime `draft.inspect` 审计。纯解释只提供完整且有界的参数和去身份化报告，不装配业务工具；原参数创建只将明确选定引用的参数作为候选，不导入其报告、checkpoint、资源确认或权限。快照总量最多 128 KiB，超限拒绝而非截断。固定草稿 Presentation 从同一参数生成精确字段映射和完整参数展示，明确预检／保存任务定义不代表目标建表或实际执行。模型只补充解释，不重新推测已有映射。历史展示不保证当前结构、权限或能力仍有效。

草稿动作优先于通用平台领域分类，路由字段必须互斥：纯解释为 `draft_action=inspect, skill=null, needs_platform_semantics=false`；原参数创建为 `draft_action=create, skill=null, needs_platform_semantics=true`。其余目标才按普通 Skill 或平台领域分类，`draft_action/draft_ref` 均为 null。提示词与结构化 Schema 必须表达相同约束；模型输出混用字段时明确拒绝，不修正标志、不重试或绕过校验。路由诊断仅记录封闭动作和字段有无等布尔标志，不记录用户正文、草稿引用或参数。

历史说明按 2026-11-03 确认边界拆分职责：同一次内部路由在 `inspect` 时必须返回有界的 `draft_explanation`，包含非空、无重复主题 `status|policy|boundary|authorization|diagnostics|fields|query` 和精确 `fields` 名称列表；非 `inspect` 时必须为空。泛问解释草稿选择前四项；字段解释必须显式选择 `fields` 主题并指定现有映射的 source 或 target 名称。缺少范围、字段不属于快照或声明混用时明确拒绝，不默认补齐、不新增一次分类调用、不保留旧范围解析。引用仍由模型从同用户/Tenant/Session 的受信任目录选择，服务端校验；无引用时询问，不按首项或仅凭目录数量自动代选。

Runtime 从已校验的历史快照和原报告生成关键说明：`supported` 仅表示该次已检查定义受支持，`unknown` 不是通过，`unsupported` 不得当作通过；写入策略只描述拟采用的方式，不表示已经写入或当前目标可写；`bounded/continuous` 只说明执行结束条件，不表示权限或批准。每次说明保留历史／授权提醒，不依据快照断言当前一定有或没有授权。缺失或未知值如实展示，不默认填写或读取当前事实补齐；原诊断仅引用原代码和原报告，不由模型改写结论。

纯关键主题完成固定说明后结束，不调用正文生成模型（路由模型仍可调用）。混合问题先输出同一固定说明，再用无工具的真实正文流解释明确选中的历史字段／映射或已有查询表达式。模型输入只包含这些受限片段，不再传完整原请求、完整快照、整份报告、权限或批准上下文；删除原自由解释输入路径，不作文本替换或关键词拦截。选中字段必须来自原映射，查询缺失时由 Runtime 如实说明。固定说明及卡片可作强断言；模型补充仍需真实语义复验，不能宣称整个自由文本绝无误述。

继续复用现有草稿与报告卡片、AG-UI 文本和消息存储，不新增 Tool、权限、API、A2UI Catalog、消息实体或长期记忆。Runtime 文字不伪装为模型增量；混合回复取消／失败时保留已显示内容，整体仍按原协议标记未完成并排除后续上下文／摘要，不把固定段另存为完成消息或授权。原参数创建、修改和重新预检路径不因此变化。

原参数创建要求本轮明确、肯定地请求创建已有历史草稿；“不创建”“只预检”“只给草稿”不能因为同时出现“按原参数”而进入该动作。用户在当前请求附带完整传输配置、要求按该配置预检时，`draft_action/draft_ref=null, skill=null, needs_platform_semantics=true`，沿原平台语义路线读取目录并做正式预检，不询问历史草稿引用。纯解释与当前配置预检也不得混用。

用户明确要求沿用原参数创建时，路由选择 `draft_action=create` 及受信任目录中的确切引用，仍必须走当前平台语义路线。指代不清时先询问，不自动选首项；明确要求改配置则走修改流程，不进入原参数创建。Runtime 在当前 Run 的 checkpoint 中仅保存 `draft_ref` 控制引用，不保存第二份参数；每次 Harness 调用（含确认恢复）重新按同一 User/Tenant/Session 读取、校验引用及完整参数摘要。缺失、篡改、错版、越界或超限均终止，不从聊天或当前结构重建原稿。引用绑定后，创建复核的私有 `operation_review` 仅提交 `{tool:"transfer.task.create"}`，Runtime 使用恢复的完整参数；未经绑定的普通创建仍提交 `{tool,arguments}`。向正式创建 Adapter 的参数也由 Runtime 绑定，保留 name、description、字段顺序、可选参数的原始有无，不接收模型重新拼装的值。实际执行参数而非模型建议值写入 Tool 审计。

原参数创建仍重新读取当前平台能力及必要资源事实、自动预检、取得新的完整参数复核与知情确认，创建前再次预检并消费确认、等待持久提交屏障后调用同一正式 Adapter。unsupported、事实变化、权限失败、取消或未确认均不得写入；旧引用从不代表创建或运行授权。绑定流程中不接受模型同时提交一套替代参数；需要修改时明确结束原参数创建，再沿原修改/预检/复核流程生成新候选。没有新平台 Tool、HTTP API、可编辑草稿表或第二条 Owner 创建路线。

Transfer 参数来源只接受三种受信任输入。新草稿引用当前 Run 中已完成的 `transfer.task.draft.build` 步骤原始结果，历史原稿沿既有 `draft_ref`，用户当前明确附带的唯一完整 JSON 创建配置引用原始 User 消息。Runtime 独占来源选择与参数摘要绑定，模型不能用另一套参数调用预检或复核。字段数组顺序、查询全文、名称、描述及可选参数原始有无均参与校验。记录构建调用前，Runtime 仅对字段选择及数组展开路径中的单段点号名称，使用同一源 `resource.facts.get` 的唯一同名、分段拼接一致的正式路径。已分段路径原样保留，未知、歧义或不完整的路径不猜测，交由正式 Owner Tool 校验。调用记录与构建请求使用同一组路径。多个配置、损坏外层 JSON 或不完整配置不自动选取内层对象，应先澄清。普通自然语言选择仍经正式构建入口，不由模型手拼配置绕过。新草稿的源搜索返回多个可见 locator 时，Runtime 保存该次候选集合并立即生成正式资源选择 Interaction，阻断同批后续 Tool；仅已观察不等于已确认。构建时源 locator 必须与该候选集合中唯一的用户确认一致，否则重新请求选择。确认沿既有持久选项与精确文字匹配规则，不从模糊正文猜选；完整用户配置和历史原稿仍保持原参数绑定路线。

新 Transfer 草稿的源引擎限定由当前请求明确提及的源引擎名称或类型给出。路由只提取原文线索，Runtime 保存经原文核对的限定并从本次调用的正式 `engine.list(capability="all")` 结果按名称、类型精确匹配，大小写不影响匹配。单个匹配将其数字 ID 绑定到源集合搜索。多个匹配时 Runtime 在集合搜索前生成 `transfer_source_engine` 澄清，选项只包含正式匹配的引擎。用户选择后，Runtime 在同一 Run 恢复时重新读取正式列表并核验所选 ID 仍符合原限定。所选 ID 失效时撤销原源集合候选及其确认，再按当前清单澄清。限定范围内的新草稿构建只接受属于本次已绑定引擎的源 locator，其他引擎的 locator 在调用构建器前拒绝。明确限定无匹配时说明缺口并结束本轮，请用户补充后再发起请求。用户未限定引擎时保存空限定，可在正式引擎清单之后搜索。恢复后需要搜索但缺少限定记录时，请用户发起新请求。源集合确认、原参数预检、审批和权限各自遵循正式契约。

限定搜索成功且正式结果为零命中时，Runtime 依据已绑定引擎的正式名称和实际搜索词固定生成 `transfer_source_not_found` 澄清，使用现有文字回复 Interaction，无选择项。本轮暂停，未执行的同批调用及后续搜索、草稿构建和预检均不继续。用户补充集合信息后恢复同一 Run，并重新核验已绑定的引擎。查询失败沿用失败处理，未限定引擎的发现流程保持原契约。

新来源引用存入检查点的 `parameter_source`，完整构建结果只作为原 Tool 步骤事实保存，不新增可编辑草稿表。澄清、断线或失败恢复须按同一 User、Tenant、Session 和 Run 读取来源步骤或用户消息并重新校验摘要；缺失、重复、未完成或篡改失败关闭，不选最近结果。用户原配置直检不调用构建器改写参数。一次用户请求的构建结果确定后，需要改变参数须明确修改并重新构建，原创建或运行批准从不随来源继承。构建错误和同批后续调用不得继续到预检；拒绝也沿正式 Tool 开始、结果及持久步骤记录路径审计，禁止产生孤立结果事件。

最终创建确认恢复由 Runtime 确定性推进，不再交给 LLM 决定是否再次复核。普通创建在接受正式确认时，以该 Interaction 的同一 Run、同一协议调用下复核所产生的唯一已完成预检步骤建立 `draft_ref`；必须核对复核步骤的完整参数、同参报告及原确认指纹，缺失或不唯一时拒绝，不选择最近草稿。已绑定原稿继续使用原引用。检查点仍只保存引用，不保存第二份参数。恢复后按同一 User/Tenant/Session 重读原参数，通过原 Skill 白名单刷新当前本体、源 ResourceFacts 和 Meta 目标父节点事实，再正式预检。当前指纹完全匹配确认时，沿同一创建 Tool 的校验、确认消费与持久提交屏障调用 owner 一次；稳定报告或事实改变则清除确认并展示同参数的新复核，条件不满足或依赖失败则终止。取消、文字回答不触发该推进；owner 失败、结果不明或客户端取消不自动重试。成功仅按正式创建响应展示任务标识和未运行状态，不调用模型收尾，不运行任务或操作业务数据。

固定草稿卡片同时承担事实概要：Renderer 仅从已有参数展示源定位、目标父节点与名称、运行边界、装载、写入策略和映射数量；定位显示复用共享 ResourceLocator 格式化，不猜测引擎名称、行粒度、源类型或物理类型。概要不建立独立事实副本、不新增 props 或权限，也不标记任务已创建或已运行。完整引用、映射和参数仍可展开查看。模型仅补充关键解释，不再生成第二份事实概要。

## 四、AG-UI 事件流

### 4.1 唯一入口

内置 Agent 使用 `POST /api/v1/agent/chat` 返回 `text/event-stream`。旧 `0:`、`dag:` 私有前缀和 `result_type + result_data` 已删除，不提供兼容解析。

请求仍为标准 AG-UI RunAgentInput，`forwardedProps` 只接受可选 `replyDetail=standard|concise|detailed`，缺省 standard；其他字段或枚举拒绝。该字段只用于新用户消息的表达偏好，不是权限、路由条件或业务参数。新 Run 在接纳事务内保存到已有 checkpoint 的 `reply_detail`；resume 和 retry 沿用 Run 快照，不能覆盖。偏好仅补充普通回复与 Skill 的表达指导，用户明确要求优先，固定澄清、正式预检、复核和 owner 成功／错误提示不按该偏好改写。浏览器偏好不写入会话摘要，不改变原始消息正文。

当前使用的标准事件包括：

- `RUN_STARTED`、`RUN_FINISHED`、`RUN_ERROR`；
- `TEXT_MESSAGE_START`、`TEXT_MESSAGE_CONTENT`、`TEXT_MESSAGE_END`；
- `TOOL_CALL_START`、`TOOL_CALL_ARGS`、`TOOL_CALL_END`、`TOOL_CALL_RESULT`；
- `STATE_SNAPSHOT`；
- `ACTIVITY_SNAPSHOT`，其中 ADDP A2UI Activity type 为 `a2ui-surface`。

事件必须按运行时发生顺序发出。Tool 事件只表达进度和受限结果投影，不能输出原始授权信息或模型隐藏推理。

### 4.2 安全持久化与回放

模型正文只从明确的回答阶段产生真实增量；路由 JSON、工具决策轮文字、隐藏思考及工具原始输入输出不进入正文。普通问答在路由后进入回答阶段，Skill 在同一 DeerFlow Harness 内使用私有 `answer_ready` 控制动作进入；该动作不属于平台 Tool、不授予权限，进入后本次回答禁止再次调用工具。路由不再同时生成 direct_reply。回答调用计入原有轮数预算，预算不足明确失败，不额外收尾。历史草稿解释沿相同纯文本流；固定提示与正式卡片仍由 Runtime 按原顺序产生，不经模型重写。

相邻正文按最多 50 ms 或 4 KiB 合并，首段立即发送，遇到非文字事件先刷新缓存；缓冲有界且取消释放生产者。每批可见正文在同一事务内提交安全事件和已有 messages 的同一 `protocol_message_id` 投影后才发送，避免每 token 写库或先展示后丢失。Message 增加 `is_complete` 完成标记，历史完成消息及用户输入为 true；输出中的消息为 false，只有正常完成或正式等待交互收尾才设 true。失败、取消及断连保留已提交部分正文并标注未完成；未完成内容不得进入后续模型上下文或历史摘要，不新增 AgentRun 状态机。显式重试使用新协议调用和独立助手消息，不拼接旧半段文字，不重放已成功 owner 写入。

归档继续已接纳的输出并拒绝新请求；刷新导致断连仍沿现有失败与显式重试语义，不升级为后台任务。刷新、回放和实时展示按相同 message ID、sequence 和 parts 重建，不重不漏，完成正文逐字一致。流式异常不能把部分回复标成成功，也不能将终态后迟到分片追加到已取消消息。

AgentRunEvent 以 AgentRun 内单调 `sequence` 保存安全事件投影，单事件最大 512 KiB。允许持久化文本、状态、Tool 名称和进度、Interaction 引用、Presentation 及 ResultRef；禁止持久化：

- Tool 原始参数和原始结果；
- User Access Token、Delegated Access Token 或认证头；
- 完整 workflow 审批 payload 和请求指纹；
- 模型隐藏推理、框架私有状态或未过滤异常对象。

回放入口为：

```text
GET /api/v1/agent/runs/{agent_run_id}/events?after={sequence}
```

客户端传入最后已处理 sequence，只接收更大的事件；SSE `id` 使用稳定 sequence。回放是安全投影重放，不重新执行 Tool 或 owner 操作。

### 4.3 取消与重试

取消入口只允许 `running|waiting`，将 Agent Runtime 和 Agent 模块内的 pending Interaction 投影置为 cancelled，并发出最终状态；不改变 owner approval，不取消已经创建的 owner execution。

重试入口只允许 `failed` AgentRun。每个 AgentRun 在接纳用户消息时记录其唯一的用户消息协议身份。重试创建新的协议调用身份，并且只读取该用户消息及其之前的会话上下文，不能使用同一会话中较晚提交的消息或包含较晚消息的摘要改变原始目标。重试恢复同一语义检查点，不复制 AgentRun，不重放已成功 owner 写操作。原始用户消息绑定缺失或在本会话内无法唯一匹配完整用户消息时，接纳事务拒绝重试，用户须重新发起请求。失败重试和 Interaction 恢复都必须重新经过当前身份、状态和 owner 校验。

## 五、消息 parts

消息的 `parts` 是有序对象数组，最大 2 MiB。当前稳定类型为：

| type | 语义 |
| --- | --- |
| `text` | 用户或助手可见文本。 |
| `result_ref` | 对 owner 结果的稳定引用。 |
| `interaction_ref` | 对待处理或已处理 Interaction 的引用。 |
| `presentation_ref` | 对可重建 Presentation / A2UI Surface 的引用。 |

`content` 仅保留纯文本搜索和上下文用途，不能重新承担结构化结果。客户端必须按 parts 顺序渲染；未知类型不得执行，可降级为安全文本或跳过。

parts 按可见事件到达顺序构建，实时展示、持久消息和安全回放共用该顺序。连续文字 delta 合并为一个 text part；Presentation 后再次出现文字时追加新的 text part，不能把后到文字并入此前文字或统一前置。`content` 仍保存完整文本，不裁剪、筛选或隐藏模型回复。

澄清恢复的模型上下文与用户可见消息分别投影：候选事实和复核身份保留在 Interaction、检查点及受限上下文中，聊天气泡只显示服务端已确认的选项名称。消息历史以同一用户、同一租户内的 Interaction 重建该展示，不解析消息正文来提取候选事实，也不改变原始确认或审计。创建复核的完整参数必须可查看；`ClarificationChoice` 中的围栏代码块默认折叠，展开后按原文显示，折叠不改变确认值、指纹或提交内容。

### 5.1 用文字回答当前澄清

资源澄清选项使用正式 Tool 返回的资源 locator。同一澄清内，规范化后的资源选项值必须唯一。Transfer 目标父节点待选时，`transfer_target_parent` 的选项值只接受已观察的 schema 或 database locator，选项显示以目录事实为准。表名与写入策略通过独立的配置回答补齐，资源选择只确认父节点。

会话只有一个 pending 的 Agent-owned clarification 时，聊天输入框发送文字必须走同一 `/chat` 的 `resume`，显式携带该 Interaction ID 与 `payload={"text":"用户回答"}`，不创建新的 AgentRun。原始文字最多 2000 字符，去除首尾空白后不能为空，不得混入选项值、候选事实或批准字段。存在多个 pending 澄清时，客户端不能猜测回答对象；用户可在对应卡片选择选项。刷新后仍从消息的 InteractionRef 状态识别当前澄清。

服务端只在文字与当前 Interaction 的某个选项名称、值或已观察候选的 `name/full_name` 唯一、区分大小写地精确匹配时，采用持久选项的规范事实，不接受客户端提供候选身份。其余文字作为用户补充要求恢复同一 Run，不写入 `checkpoint.confirmed`；模型必须结合当前问题、已观察事实与原 Skill 继续澄清，不把文字中的 locator 或 ID 当作 owner 事实。消息展示此时只保留用户回答，不输出内部提示或候选事实。

最终创建复核的文字回答无论是否为“确认创建”，都不是批准；只作为补充要求，并使旧操作复核失效。创建仍须重新生成绑定确切参数、平台定义与 owner 事实的复核，由用户显式选择持久化的确认选项。`owner_approval` 不接受文字回答，仍只允许检查 owner 状态。终态、重复提交及用户／租户／会话越界保持拒绝。

### 5.2 长会话消息读取与索引

`GET /sessions/{session_id}/messages` 唯一返回有界消息窗口，接受 `limit`（默认20，最大100）、签名 `cursor` 或互斥的 `anchor_message_id`。初次打开读取最新一批，窗口内按 `created_at,id` 正序展示。游标沿[时间线分页规范](api/分页与查询.md#agent-消息时间线)绑定身份、会话、种类、消息上界、位置及方向；复用 Agent 既有机器凭据派生用途独立的签名密钥，不新增配置或把游标当授权。目标消息不属于该会话时返回404。加载更早消息保持原阅读位置，已提交新消息在末尾合并，使用消息／协议身份去重。定位旧消息读取目标附近窗口，界面明确当前为历史片段，并可返回最新；刷新按会话路由的 `message_id` 定位。加载历史不重放工具调用。

`GET /sessions/{session_id}/workspace` 从现有消息及 Interaction 投影首条用户请求、全会话待答数量及唯一待答澄清身份。消息分页不改变全会话唯一／多待答的回复判断；查询失败时保留用户输入并明确不可确定待答状态。

`GET /sessions/{session_id}/message-index?kind=results|resources|pending` 分页读取全会话的既有消息投影，沿同一签名游标规则。每条索引按来源消息组织轻量条目，仅含既有结果种类、引用、显示名称、正式 locator 或待答 Interaction 身份和消息定位信息。条目不包含参数、报告正文、候选或批准载荷。成果及资源在已读取索引页内沿既有身份去重，较新的来源优先，计数明确为已加载条目数；索引可继续覆盖全会话。待答入口使用当前 Interaction 状态，数量由 workspace 的全会话事实决定。首条请求、成果、资源及交互均复用原存储，不建立索引副本、长期记忆或权限。

文字查找与 Markdown 导出继续只针对当前已加载正文。跳转历史片段和返回最新替换当前正文窗口，界面显示导出范围。流式回复保留独立显示和安全事件回放，读取历史不丢弃部分正文、不把末尾增量重复加入持久消息，也不强制将正在阅读历史的用户滚动到末尾。归档、消息读取权限及用户／租户隔离沿原入口核验。

验证覆盖稳定顺序及同时间戳、新消息追加期间续读、游标篡改与跨身份复用、锚点缺失、超过首屏的成果及待答、索引轻量投影、旧草稿定位及刷新、历史阅读期间增量、切换会话迟到响应、查找／导出范围和部分加载失败保留已有正文。沿用 Agent 评测、前端、PostgreSQL、OpenAPI 及来源审查门禁。

## 六、ResultRef、Interaction 与 Presentation

### 6.1 ResultRef

ResultRef Schema 固定为 `addp.result-ref/v1`，至少包含：

```json
{
  "schema": "addp.result-ref/v1",
  "owner_module": "develop",
  "kind": "execution",
  "ref": "execution:123"
}
```

ResultRef 不复制 workflow、execution、数据项、地图或表格业务事实。受信任客户端按引用调用 owner API 获取当前状态；构造规则必须服从 Tool Manifest 的 `result_ref` 声明。

### 6.2 Interaction

Interaction 表示当前需要用户完成的动作，包含稳定 ID、owner、状态、输入 Schema、AgentRun、创建时间和可选过期时间。当前稳定 `kind` 只有 `clarification` 和 `owner_approval`；资源选择使用 clarification 事实和 `ResourcePicker` Presentation，不建立第三种业务状态。

- Agent 持有对话澄清事实。
- owner 持有业务写审批事实，Agent 只保存投影。
- 浏览器按钮只发送声明式 action；不能提交 `approved=true` 或代替 owner 决策。
- Interaction 只能由原用户、原租户和关联 AgentRun 查询或恢复，重复或终态提交必须拒绝。

### 6.3 Presentation

Presentation 描述 ResultRef 或 Interaction 如何显示，是可重建投影，不是事实源。它至少声明协议、Catalog、Surface 和可选 `open_url`：

```json
{
  "protocol": "a2ui",
  "catalog_id": "addp.catalog/v1",
  "surface_id": "surface:789",
  "open_url": "https://addp.example.com/develop/executions/123"
}
```

Presentation 字符串字段最大 2000 字符。A2UI Surface 不写回 LLM 上下文，不能承载业务结果或审批决定。

正式配置预检可以生成只读报告 Presentation。Runtime 只从 `transfer.task.config.check` 已经通过 Manifest 校验的有效响应投影状态、检查时间、三个范围数组和诊断，不接收模型生成的报告。投影不是新的 owner 结果实体或 ResultRef，不复制业务行、主体身份、结构绑定摘要或授权信息；报告中字段路径的长度沿用正式诊断的 4096 字符上限。它只表示该次检查的历史快照，不证明当前配置、权限或执行仍有效。

显式草稿检查和创建流程中的自动检查使用同一展示路径，每次有效检查产生一个无 action 的固定卡片；unsupported 仍阻止创建，unknown 仍不是通过。服务、权限或无效响应失败不生成报告卡片，也不改成 unknown。LLM 可以解释或提出修改，但不得替代固定报告或自行填充其状态、范围和诊断。消息历史与安全事件回放恢复同一受限投影，不重新调用预检。最终创建复核仍使用原 Interaction 与参数绑定；报告卡片不是批准。

显式调用 `transfer.task.config.check` 返回有效 supported、unknown 或 unsupported 报告后，Runtime 展示固定报告、精确草稿卡片和用户当前语言的固定完成提示，结束本轮，不再调用模型生成收尾。unknown 不是通过，unsupported 不自动修正草稿，supported 不保证执行成功；本次检查不创建任务或目标表、不运行或写入业务数据。同批模型调用只保留首个已装配的显式检查，优先于澄清及其他工具，避免同批创建或其他副作用；输入 Schema 错误仍允许下一轮模型修正参数，但不得执行已移除的同批调用。服务、权限或无效响应失败及取消不生成完成提示，也不降级为 unknown。该控制以正式 Tool 调用为边界，不解析用户自然语言关键词。

创建复核和创建前的自动检查不属于显式检查终态，继续原来的诊断修正、参数绑定及确认流程。完整正式报告保留在 Tool 结果与固定卡片中，不裁剪诊断、隐藏历史文本或增加前端过滤。后续解释读取同身份会话内的既有草稿引用，不重新发现资源、检查配置或继承旧确认；修改、创建仍走原事实、澄清、预检及复核流程。

## 七、A2UI Catalog

### 7.1 协议与安全

ADDP 使用官方 `@a2ui/web_core/v0_9` 处理 Surface 更新、数据绑定和 action dispatch，Catalog 固定为 `addp.catalog/v1`，单个 Surface 最大 500 KiB。

Catalog props 只允许声明式 JSON、稳定引用和受限展示参数。禁止函数、脚本、任意 HTML、任意 API URL、认证信息以及未注册组件。业务组件不直接解析 A2UI JSON；wrapper 只映射 props / emits，并按 ResultRef 访问 owner API。

### 7.2 当前组件

| 组件 | 用途 | 硬上限或边界 |
| --- | --- | --- |
| `WorkflowDag` | 展示候选 workflow DAG。 | 只展示声明式节点和边，不执行 workflow。 |
| `ClarificationChoice` | 回答 Agent-owned 澄清。 | 卡片只提交已声明选项；聊天文字按 5.1 节恢复同一 Interaction，不产生审批事实。 |
| `ApprovalRequest` | 展示 owner 审批配置和操作入口。 | Develop 只提供 `open_url`／`check`；Transfer 的批准／拒绝由用户点击后以本人身份直接提交 Owner，再触发 `check`。Runtime 不代批；Owner 正式 expired 完成本轮等待并移除卡片。 |
| `TablePreview` | 展示受限表格投影。 | 最多 50 列、100 行，单元格只允许 JSON 标量。 |
| `MapView` | 展示受限 WGS84 GeoJSON。 | 最多 200 Feature、5000 个坐标值，不接受 URL。 |
| `ResourcePicker` | 从持久化候选中选择 locator。 | 最多 50 个候选，只能提交当前 Interaction 中已有值。 |
| `TransferConfigCheckReport` | 展示 Runtime 投影的正式只读配置预检快照。 | 每个范围数组最多 128 项、诊断最多 512 项、报告投影最多 128 KiB；不接受主体、绑定摘要、URL 或 action。Agent wrapper 与 Transfer 向导复用唯一共享报告组件。 |
| `TransferDraftSnapshot` | 展示已预检草稿引用、精确字段映射与完整参数。 | 只读、无 action；最多 512 条映射、128 KiB 参数文本及 256 KiB 组件投影，复用共享表格与 JSON 展示；引用不表示确认或授权。 |

`GraphView` 不在当前 Catalog 中。新增组件必须由评测场景证明需求，并同步升级 Catalog 契约和安全测试。

`TransferConfigCheckReport` 是当前 Catalog 的非破坏性扩充：既有组件 props、消息 parts 和事件类型不变，只有一个当前 Catalog/Renderer，无旧解析分支。需求依据是平台 Transfer 场景的只读草稿检查及实际会话 26；受控 Harness、消息恢复和浏览器回归验证固定报告来自 owner、三态准确、无创建副作用及未知字段拒绝，实际对话不计为正式 Hosted T4。

### 7.3 能力协商与降级

- 支持 `addp.catalog/v1`：渲染注册的 ADDP 组件。
- 只支持 A2UI Basic Catalog：仅渲染安全基础组件。
- 不支持 A2UI：保留文本摘要、ResultRef 和受信任 `open_url`。
- CLI：输出结构化 JSON，由用户显式打开 ADDP 页面。

降级只能改变 Presentation，不得改变 Tool、ResultRef、Interaction 或 owner 业务路径。

## 八、上下文预算

进入 LLM 的历史按最新消息优先选择，固定预算为：

| 项目 | 上限 |
| --- | ---: |
| 历史消息数 | 20 |
| 单条消息 | 6000 字符 |
| 历史消息合计 | 24000 字符 |
| 会话摘要 | 2000 字符 |

Tool 大结果、A2UI Surface 和完整 owner 对象不进入上下文。被截断和省略的消息数量必须进入 `context_metrics`，不能静默丢失可观测性。

会话历史预算不用于切片当前 ToolMessage。当前 Tool 结果由 Manifest 的结构化投影和字节限制约束，校验成功的 JSON 必须完整进入本轮推理。Skill 的 `max_iterations` 是本轮工具推理硬上限；耗尽后以 Runtime 异常失败关闭并保留已记录的 Tool 步骤和检查点，不额外调用未绑定工具的模型生成最终回复，不伪装为任务完成，也不自动重发已发生的 owner 操作。

## 九、变更与验证

协议变更必须同步 Agent Backend、common-frontend Renderer、Agent Frontend、模块文档与评测契约。破坏性变更直接升级 Schema 或 Catalog 并删除旧解析路径。

最低验证：

```bash
cd agent/backend && venv/bin/python -m unittest \
  tests.test_ag_ui_protocol \
  tests.test_run_events \
  tests.test_messages \
  tests.test_checkpoints \
  tests.test_context
cd common-frontend/agent-ui && npm test
cd agent/frontend && npm test
make test-agent-eval
```

## 十、相关文档

- `docs/concepts/addp术语表.md`
- `docs/spec/addp智能体Tool开放规范.md`
- `docs/spec/addp智能体评测规范.md`
- `docs/spec/addp OAuth授权规范.md`
- `agent/docs/agent模块设计共识.md`
- `common-frontend/README.md`
