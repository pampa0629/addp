# ADDP 智能体交互协议规范

[运行与草稿](#三agentrun-与协议调用) · [事件与回放](#四ag-ui-事件流) · [消息与澄清](#五消息-parts) · [结果与交互](#六resultrefinteraction-与-presentation) · [组件](#七a2ui-catalog) · [上下文](#八上下文预算) · [验证](#九变更与验证)

## 一、适用范围

本文规定内置 Agent Runtime 与 Web 客户端的交互、持久化和安全边界。调用与授权见 [Tool 开放规范](addp智能体Tool开放规范.md)，业务审批见 [OAuth 委托写操作](addp%20OAuth授权规范.md#91-委托写操作审批)，存储实现见 [Agent 模块设计](../../agent/docs/agent模块设计共识.md)。

## 二、分层模型

AgentRun 保存可恢复的运行事实。AG-UI 描述单次协议调用。消息按顺序组织 text、ResultRef、InteractionRef 和 PresentationRef。A2UI 只投影 Presentation，不持有业务结果或审批决定。

## 三、AgentRun 与协议调用

### 对话工作区与计划投影

| 接口 | 权限和约束 |
| --- | --- |
| `GET /sessions` | 只返回标准管理分页对象。接受 `page/page_size/search/archived`，默认未归档。先按 User/Tenant 和标题字面子串过滤，再计数分页，按 pinned、updated_at、id 降序 |
| `PATCH /sessions/{id}` | `agent.session.update`，必传 version 和 title/pinned/archived 至少一项 |
| `DELETE /sessions/{id}` | `agent.session.delete`，JSON body 必传 version |
| `GET /skills` | `agent.session.read`，只列正式注册的方法。示例只填输入框，仍须路由、授权及可用性检查 |
| `GET /sessions/{id}/runs` | `agent.run.read`，按当前 User/Tenant 和会话归属分页。详情沿用 run API，步骤仅含受限投影 |

会话 `version` 为非空 BIGINT，初值 1。冲突报 409 `resource_version_conflict`，保留本地编辑，不自动重试。自动摘要及首条消息标题初始化不得覆盖组织修改或递增组织版本。

归档保留内容、原身份读取及已接纳运行。新消息、恢复和重试仅在接纳事务锁会话行，归档时拒绝（409 `session_archived`），取消归档后才可继续。锁前按当前归属只读预取 Owner 审批状态，锁内重读 Interaction，核验 Owner 身份、指纹和状态，不采信客户端批准。流式运行不持锁。

**计划投影**　Runtime 私有 `write_todos` 复用 Harness TodoListMiddleware。每次模型响应至多更新一次，最多 12 条。content 非空且不超过 300 字符，status 限 pending/in_progress/completed。遵守[同批顺序与预检优先级](addp智能体Tool开放规范.md#七错误与安全)。

Activity `addp-plan` 携带 `{agent_run_id, todos}`。同一回复原位更新 `presentation_ref`，历史消息保留各自快照。安全事件按顺序记录更新，刷新与回放不改写历史。

[运行详情、交互恢复和失败重试](../../agent/backend/services/plans.py)按当前用户、租户和 AgentRun 从 `run_events` 读取 `activityType=addp-plan` 的 `ACTIVITY_SNAPSHOT`，取已提交事件中 `sequence` 最大的一条。无记录返回空计划，载荷归属不符或条目校验失败则拒绝，不从消息正文、旧快照或框架状态补取。

不保存 LangGraph 私有消息、隐藏推理或完整 state。暂停、恢复和终态不自动勾选。标题区分模型自报进度与正式执行、预检。计划不能证明业务成功、资源事实或审批。成果侧栏只索引 A2UI 成果和 ResultRef，排除计划及 Interaction，不另建 Artifact。

### 3.1 身份

Agent 以 `STATE_SNAPSHOT.agentRunId` 返回稳定 AgentRun UUID，跨等待、断线、重试不变。AG-UI `RunAgentInput.runId` 只标识一次调用，首次存为 `initial_protocol_run_id`，会话内不得重复创建。恢复可换调用 ID，重试须换，均关联原 Run。Owner execution、Interaction、ToolCall 各有独立 ID。查询、回放、取消及重试按当前 User/Tenant 隔离。

### 3.2 生命周期

AgentRun 状态固定为：

```text
running -> waiting -> running -> completed
running -> failed -> running
running|waiting -> cancelled
```

`completed` 和 `cancelled` 为终态。`waiting` 只由对应 Interaction 合法 resume，重启后仍等待。`failed` 只允许[显式重试](#43-取消与重试)。

一个部署入口仅一个当前 Agent 实例处理 `running`，即正在处理的运行。接纳时记实例标识。启动时其他实例遗留的 `running` 转 `failed`（`runtime_process_lost`），保留安全事件和未完成正文，不取消 Owner 执行或自动重试 Tool。无实例标识的历史记录不自动判失效，由用户重新发起或专门流程恢复。

**Transfer 审批**　[决定和状态核验](addp智能体Tool开放规范.md#48-transfer-运行审批与执行读取)是两个操作。

- 决定失败仅按 HTTP 与稳定码配对展示本地化提示。409 `approval_request_mismatch` 表示审批请求／任务配置不匹配，410 `approval_expired` 表示本次审批已过期。其余组合、网络错误或非法响应提示通用失败，不展示 Owner 正文或解析文案。保留共享客户端 401 刷新。错误不改变 Owner 或 Interaction 状态、不隐藏卡片、不触发检查、resume、重试、申请或启动。后续 pending 或 expired 不能倒推拒因，受控反例不能填补现场缺码。
- 只有原 resume 核实身份、指纹和 Owner 正式 `expired` 才完成 Interaction（`answer.status=expired`），移除卡片，固定提示“审批已过期，未启动”，以 `completed` 结束同一 AgentRun，不表示已批准或执行成功。消息、刷新与回放一致。不得凭客户端时钟或自报状态完成。不可达、身份／指纹不符或状态未知拒绝恢复。此处完成只表示等待结束，不调用模型、不启动、不自动续期或重新申请。新审批须由用户另行请求运行。

**运行失败**　以 `error_source + error_code` 归因。公开 `RUN_ERROR`、AgentRun 和 AgentRunStep 的 `error_message` 只写 Agent 维护的双语安全提示，禁存或展示原始响应和堆栈。`client_disconnected`、`inference_upstream_unavailable` 及确认无业务副作用的错误可提示“重试”。业务条件不足、Owner 调用失败、结果不明或进程丢失只提示“查看过程”或“重新发起”。均须用户显式触发。

### 3.3 检查点与步骤

`addp.agent-checkpoint/v1` 最多 256 KiB，只存观察及用户确认的紧凑事实。恢复同一 Run 时复用，不存模型私有状态、Token、完整 Tool 结果或审批 payload。

资源投影限 Owner 的 `data.search`、`resource.ancestors.get`、`resource.children.list`、`resource.facts.get` 和 `data.preview`。目录仅取父与直接子节点身份，不递归后代或 metadata。结构仅取身份、字段名及路径、类型、空值、主键、Schema 覆盖和查询名称等，排除样本、连接、默认值及生成表达式。[资源澄清](#51-用文字回答当前澄清)从已观察事实重建，选项值或候选含 locator 就须核验，不因模型 reason 变化跳过。

AgentRunStep 记稳定 Tool 或 Runtime 动作、协议调用与 ToolCall ID、受限输入、输出摘要（最多 2000 字符）、事实投影（step facts 最多 128 KiB）、错误归因和时间。

### 3.4 草稿的稳定引用、只读解释与原参数创建

#### 参数来源与恢复

Transfer 参数来源只接受三种受信任输入。Runtime 独占来源选择和摘要绑定，校验 `name`、`description`、字段数组顺序、完整查询及可选参数的原始有无。预检、复核、创建和审计使用同一实际参数，拒绝模型替换。

| 来源 | 信任依据 | 恢复范围 |
| --- | --- | --- |
| 新草稿 | 当前 Run 已完成的 `transfer.task.draft.build` 原始结果，完整结果仅存原步骤事实 | checkpoint 以 `parameter_source` 引用该步骤 |
| 用户配置 | 当前 User 消息明确附带的唯一完整 JSON 创建配置，原样直检，不调用构建器改写 | `parameter_source` 引用原消息。多个配置、外层损坏或不完整须澄清，禁选内层对象 |
| 历史原稿 | `draft_ref` 引用已完成的 `transfer.task.config.check` 请求参数及 `facts.config_checks` 同参报告 | 每次 Harness 调用含确认恢复，按同 User/Tenant/Session 重读并验证 |

检查点不复制参数。澄清、断线或失败恢复还须在原 Run 查新来源步骤或消息，核对摘要。缺失、重复、未完成、篡改、错版、越界或超限均终止，不取最近结果、不靠聊天、模型回复或当前结构重建。修改须明确退出原参数创建，经原 Skill 重新构建、预检、复核，生成新引用，不继承旧确认、审批或权限。

#### 新草稿的源选择

普通自然语言选择必须走正式构建器，禁止模型手拼配置。完整用户配置与历史原稿继续绑定各自原参数。

1. 路由只提取原文明确指定的源引擎名称或类型。Runtime 对照原文保存限定，按当次 `engine.list(capability="all")` 忽略大小写精确匹配。无匹配说明缺口并结束，用户补充后重发。未限定也须存空限定，读取正式清单后可搜索。恢复需搜索却缺限定记录时请用户重发。
2. 单一匹配按数字 ID 绑定集合搜索。多项先以 `transfer_source_engine` 仅列正式匹配项。用户选择后同 Run 恢复须重读清单复核 ID 和原限定。失效则清除旧集合候选和确认，按当前清单再澄清。构建前拒绝其他引擎的 locator。
3. 限定搜索成功但零命中时，用绑定的正式引擎名和实际搜索词生成 `transfer_source_not_found`，无选项，等[文字补充](#51-用文字回答当前澄清)后同 Run 重核引擎。搜索失败走[错误处理](addp智能体Tool开放规范.md#七错误与安全)，未限定发现沿原规则。
4. 多个可见 locator 须保存本次候选集并立即发起资源选择。构建源必须与集合中唯一用户确认一致，否则重新澄清。只观察过或模糊提及均不算确认。澄清均暂停本轮，阻断同批余下调用、搜索、构建和预检。
5. 记录构建调用前，仅对字段选择和数组展开路径中的单段点号名称，采用同源 `resource.facts.get` 唯一同名且拼接一致的分段路径。已分段者不改，未知、歧义或不完整交 Owner 校验。记录与请求路径一致。构建失败阻断同批后续调用及预检，拒绝也要记录正式 Tool 开始、结果与持久步骤，不能孤立发结果。

#### 历史引用与动作路由

AgentDraftRef 格式为 `draft:<已完成步骤 UUID>:<参数 SHA-256>`，仅作历史输入引用，不是 Owner ResultRef、可编辑实体或平台 Tool。新 Run 仅见同 User/Tenant/Session 已完成 Run 中最近八个已完成预检步骤的目录。模型只能选择目录内确切引用，服务端按需校验当前 Manifest、参数摘要和报告契约。无引用或指代不清须询问，不按首项或数量代选。读历史记 `draft.inspect`，快照总量上限 128 KiB，超限拒绝。读取本身不依赖 Owner 在线，不调用业务 API、预检、查询或创建，不复活旧 Run。

草稿动作先于通用领域分类。提示词与结构化 Schema 一致，混用即拒绝，不改标志或重试。诊断只记封闭动作和字段有无，排除正文、引用及参数。

| 用户意图 | `draft_action` / `draft_ref` | `skill` | `needs_platform_semantics` |
| --- | --- | --- | --- |
| 解释历史草稿 | `inspect` / 确切引用 | null | false |
| 明确肯定按原参数创建历史草稿 | `create` / 确切引用 | null | true |
| 预检当前附带配置 | 均 null，不询问历史引用 | null | true，读取平台目录并正式预检 |

“不创建”“只预检”“只给草稿”即使提及原参数也不得创建。其余按普通 Skill 或平台领域分类，两个草稿字段均为 null。

#### 只读解释

仅 `inspect` 在同次路由返回有界 `draft_explanation`，含非空去重主题 `status|policy|boundary|authorization|diagnostics|fields|query` 和精确 `fields` 名称列表。泛问取前四项。解释字段须选 fields 并指定原映射 source 或 target 名。非 inspect 必须为空。范围缺失、字段越界或混用即拒绝，不补齐或另调分类。

- Runtime 按历史参数和去身份化报告生成固定说明，标明历史与授权限制。三态见[预检报告](#63-presentation)。写策略仅为意图，不能推断已写或可写。`bounded/continuous` 仅指执行结束条件，不授予权限或批准。缺失和未知如实展示，诊断只引原码与原报告，不查当前事实补齐或断言当前权限。
- 纯关键主题到此结束，路由后不调正文模型。混合问题先给同一固定说明，再以无工具正文流解释所选历史字段、映射或已有查询表达式。仅传这些片段，不传原请求全文、完整快照、整份报告、权限或批准上下文。查询缺失由 Runtime 说明，不用文本替换或关键词拦截。固定段与卡片可强断言，模型补充须另做真实语义复验。
- 沿用草稿、报告卡片与 AG-UI 消息。固定文字不伪装成模型增量。失败或取消按[部分正文](#42-安全持久化与回放)处理整条消息，不单独保存完成段或授权。

#### 原参数创建与最终确认

1. 只取选定原稿参数作候选，不导入旧报告、检查点、资源确认或权限。已绑定时私有 `operation_review` 仅提交 `{tool:"transfer.task.create"}`，普通创建仍提交 `{tool,arguments}`。读取当前平台能力和必要资源事实，自动预检，取得新的完整参数复核与知情确认。
2. 用户选择正式确认后由 Runtime 确定性恢复，取消或文字回答不触发。原稿沿用原引用。普通创建须在该 Interaction 的同 Run、同协议调用中定位复核产生的唯一已完成预检步骤，校验完整参数、同参报告和原确认指纹后建立 `draft_ref`，缺失或多项即拒绝。
3. 重读原参数，在原 Skill 白名单内刷新本体、源 ResourceFacts 和 Meta 目标父节点事实，再预检。稳定报告或事实变化时清除确认，展示同参新复核。条件不足、依赖或授权失败、未确认或取消均不写。
4. 指纹完全匹配才经[正式创建 Tool](addp智能体Tool开放规范.md#47-平台-transfer-语义与创建)校验、消费确认、等待持久提交屏障并经原 Adapter 调用一次 Owner。失败、结果不明或客户端取消不自动重试。成功只按正式响应展示任务标识和未运行状态，不再调用模型，不启动任务或操作业务数据。

## 四、AG-UI 事件流

### 4.1 唯一入口

内置 Agent 只用 `POST /api/v1/agent/chat`，响应 `text/event-stream`。不解析 `0:`、`dag:` 或 `result_type + result_data`。

AG-UI RunAgentInput 的 `forwardedProps` 只接受可选 `replyDetail=standard|concise|detailed`，缺省 standard，其余拒绝。新 Run 接纳时存入 checkpoint 的 `reply_detail`，resume/retry 沿用且不可覆盖。仅指导普通回复和 Skill 表达，用户明确要求优先。不作权限、路由或业务输入，不改原消息、摘要、固定澄清、正式预检、复核及 Owner 提示。

按发生顺序发送以下事件。Tool 仅展示进度和受限结果，排除原始授权与隐藏推理。

- `RUN_STARTED`、`RUN_FINISHED`、`RUN_ERROR`；
- `TEXT_MESSAGE_START`、`TEXT_MESSAGE_CONTENT`、`TEXT_MESSAGE_END`；
- `TOOL_CALL_START`、`TOOL_CALL_ARGS`、`TOOL_CALL_END`、`TOOL_CALL_RESULT`；
- `STATE_SNAPSHOT`；
- `ACTIVITY_SNAPSHOT`（A2UI 用 `a2ui-surface`，计划用 `addp-plan`）。

### 4.2 安全持久化与回放

**正文来源**　普通问答在路由后回答，路由不生成 direct_reply。Skill 在同一 DeerFlow Harness 内以私有 `answer_ready` 单独调用进入回答，动作不授权、不属于平台 Tool，进入后禁止再调工具。仅回答阶段产生真实模型增量，排除路由 JSON、工具决策文字、隐藏推理和 Tool 原始输入输出。历史解释沿此流，Runtime 固定提示和卡片按序独立产生。回答计入[轮数预算](#八上下文预算)。

**先提交再发送**　首段立即发送，相邻正文最多合并 50 ms 或 4 KiB，非文字事件前先刷新，取消释放生产者。每批同事务提交安全事件和 messages 同一 `protocol_message_id` 的投影。按 message ID、sequence 和 parts 重建实时、刷新与回放内容，完整正文逐字一致，不重不漏。

**完成状态**　历史完成消息和用户输入 `is_complete=true`。生成中为 false，仅正常结束或正式等待交互收尾置 true。失败、取消、断连保留已提交部分并标未完成，排除在后续上下文和摘要之外。终态丢弃迟到分片。归档沿[会话接纳规则](#对话工作区与计划投影)，刷新断连不转后台任务。

AgentRunEvent 以 AgentRun 内单调 `sequence` 保存安全事件投影，单事件最大 512 KiB。允许持久化文本、状态、Tool 名称和进度、Interaction 引用、Presentation 及 ResultRef；禁止持久化：

- Tool 原始参数和原始结果；
- User Access Token、Delegated Access Token 或认证头；
- 完整 workflow 审批 payload 和请求指纹；
- 模型隐藏推理、框架私有状态或未过滤异常对象。

`GET /api/v1/agent/runs/{agent_run_id}/events?after={sequence}` 只回放最后已处理序号之后的安全事件。SSE `id` 使用同一 sequence，不重执行 Tool 或 Owner 操作。

### 4.3 取消与重试

- 取消只接受 `running|waiting`。Agent Runtime 与 Agent 内 pending Interaction 投影置 cancelled，发最终状态，不改变 Owner 审批或取消 Owner execution。
- 仅 `failed` 可重试。接纳时绑定唯一用户消息协议身份。重试若无法在原会话唯一匹配完整原消息，接纳事务拒绝，须重新发起。只读该消息及此前上下文，排除较晚消息及包含它们的摘要。
- 重试恢复同一检查点，使用新协议调用及独立助手消息，不复制 Run、不拼接旧半段或重放已成功写入。重试和 Interaction 恢复均重核当前身份、状态及 Owner 条件。

## 五、消息 parts

消息的 `parts` 是有序对象数组，最大 2 MiB。当前稳定类型为：

| type | 语义 |
| --- | --- |
| `text` | 用户或助手可见文本。 |
| `result_ref` | 对 owner 结果的稳定引用。 |
| `interaction_ref` | 对待处理或已处理 Interaction 的引用。 |
| `presentation_ref` | 对可重建 Presentation / A2UI Surface 的引用。 |

实时、持久和回放均按可见事件顺序构建、渲染 parts。连续 delta 合并为 text，Presentation 后的文字另起 text，不前移。未知类型只可安全降级为文本或跳过。`content` 保存完整未裁剪文本，仅供检索和上下文。

候选事实与复核身份只留在 Interaction、检查点和受限上下文。选项确认气泡只显示服务端确认的名称，历史按同 User/Tenant 的 Interaction 重建，不解析正文或改动审计。创建复核须能查看完整参数。`ClarificationChoice` 围栏代码默认折叠，展开原文，不改变确认值、指纹或提交内容。

### 5.1 用文字回答当前澄清

**资源选项**　只用正式 Tool 返回的 locator，同次澄清规范化后值唯一。`transfer_target_parent` 只接受已观察的 schema 或 database locator，按目录事实显示。选择仅确认父节点，表名与写策略另答。

**文字恢复**　全会话仅一个 pending 的 Agent-owned clarification 时，输入框必须经 `/chat` 的 `resume` 携带该 Interaction ID 和 `payload={"text":"用户回答"}`，继续原 Run。原文最多 2000 字符，去首尾空白后非空，禁止混入选项值、候选事实或批准字段。多项待答时不猜对象，可按卡片选择。刷新从 InteractionRef 状态识别。

- 仅当文字区分大小写、唯一精确匹配当前选项名称、值或已观察候选 `name/full_name` 时采用持久选项事实。拒收客户端提供的候选身份。
- 其余文字仅作补充要求，不写 `checkpoint.confirmed`。模型沿原问题、事实和 Skill 继续澄清，不把文中 locator 或 ID 当 Owner 事实。仅展示用户回答。
- 最终复核的任何文字（含“确认创建”）都使原复核失效。须按确切参数、平台定义和 Owner 事实重新复核，显式选择持久确认项。`owner_approval` 只允许检查 Owner 状态，拒绝文字。终态、重复及跨用户、租户或会话提交均拒绝。

### 5.2 长会话消息读取与索引

以下 GET 均以 `/sessions/{session_id}` 为前缀，沿用归档、读取权限和 User/Tenant 隔离。消息与索引的[签名游标](api/分页与查询.md#agent-消息时间线)绑定身份、会话、种类、消息上界、位置及方向，用既有机器凭据派生用途独立的签名密钥，不新增配置或授权。

| 路径 | 读取与显示 |
| --- | --- |
| `/messages` | limit 默认 20、最大 100。cursor 与 anchor_message_id 互斥。初次取最新窗口，按 created_at,id 正序。锚点取附近窗口，非本会话返回 404。刷新按路由 message_id 定位 |
| `/workspace` | 由原消息和 Interaction 投影首条用户请求、全会话待答数及唯一待答澄清身份。分页不影响判定。失败保留输入并提示待答状态不明 |
| `/message-index?kind=results\|resources\|pending` | 按来源消息分页，只含结果种类、引用、显示名、正式 locator 或待答 Interaction 身份和定位信息。禁带参数、报告、候选及批准载荷，不另存索引或长期记忆 |

成果和资源在已加载索引页内按原身份去重，优先较新来源，仅计已加载数。待答按当前 Interaction，数量取 workspace。加载更早消息保持阅读位置，已提交新消息按消息／协议身份去重合入末尾。跳到历史片段或返回最新替换窗口，标明历史和导出范围。查找及 Markdown 导出仅限已加载正文。流式显示和安全回放独立，保留部分正文，不重复追加、不强制滚底、不重跑工具。

除[公共门禁](#九变更与验证)外，核对 PostgreSQL 与 OpenAPI，覆盖同时间戳排序、追加中续读、游标篡改及跨身份、缺锚、跨屏成果及待答、轻量投影、旧草稿定位刷新、历史阅读中增量、切换会话迟到响应、查找导出范围及部分加载失败仍保留正文。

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

由 Runtime 按 [Manifest 声明](addp智能体Tool开放规范.md#六resultref-声明)构造。受信任客户端按引用向 Owner API 读取当前状态，不复制 workflow、execution、数据项、地图或表格事实。

### 6.2 Interaction

Interaction 含稳定 ID、owner、状态、输入 Schema、AgentRun、创建时间及可选过期时间。仅原用户、租户及关联 Run 可查询或恢复，拒绝终态或重复提交。

- `clarification` 由 Agent 持有。资源选择复用澄清和 ResourcePicker。
- `owner_approval` 由业务 Owner 持有，Agent 只存投影。浏览器只发送声明式 action，不能向 Agent 提交 `approved=true` 代替 Owner 决策。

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

#### 预检报告与草稿卡片

每次显式或自动预检通过 Manifest 响应校验后，Runtime 从 `transfer.task.config.check` 生成一张只读、无 action 的固定报告卡。保留完整正式 Tool 报告，卡片展示状态、检查时间、三个范围数组和诊断，字段路径沿正式诊断上限 4096 字符。排除业务行、主体、结构绑定摘要及授权信息。不得由模型填充、前端过滤、改写历史或升级为 Owner 实体、ResultRef 或批准。历史与回放还原同一投影，不重检。

[三态及创建条件](addp智能体Tool开放规范.md#47-平台-transfer-语义与创建)仅描述当次检查，不证明当前权限、结构或执行成功。服务、权限或响应校验失败不出报告，不转 `unknown`。失败或取消不出完成提示。

- **显式检查**按[批次规则](addp智能体Tool开放规范.md#七错误与安全)选中正式调用，不靠关键词判断。`supported`、`unknown`、`unsupported` 都展示报告、精确草稿和当前语言固定完成提示，结束本轮。不再调模型收尾、不自动修正草稿、不创建任务或目标表、不运行或写业务。输入 Schema 错误仅允许下一轮修正参数。
- **自动检查**继续[诊断、绑定与确认](#34-草稿的稳定引用只读解释与原参数创建)。模型可解释或建议修改，不代填报告。
- **草稿概要**仅从同一参数展示源定位、目标父节点与名称、运行边界、装载、写策略及映射数量。用共享 ResourceLocator 格式化，不猜引擎名、行粒度、源或物理类型。引用、精确映射及完整参数可展开。不另建事实副本、props 或权限，不标记已创建或运行。模型只补解释。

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

固定报告沿用既有 props、parts、事件和唯一 Renderer。受控 Harness、消息恢复与浏览器回归须核对 Owner 来源、三态、零创建副作用和未知字段拒绝。实际会话 26 不计正式 Hosted T4。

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

`context_metrics` 记录截断和省略的消息数。历史不放 Tool 大结果、A2UI Surface 或完整 Owner 对象。当前 ToolMessage 按 [Manifest 字节限制](addp智能体Tool开放规范.md#42-长任务与大结果)完整传入，禁套用历史切片。Skill 的 `max_iterations` 是本轮硬上限，耗尽报 Runtime 异常，保留已记步骤与检查点，不另调无工具模型收尾、不伪报完成、不自动重发 Owner 操作。

## 九、变更与验证

协议变更必须同步 Agent Backend、common-frontend Renderer、Agent Frontend、模块文档与评测契约。破坏性变更直接升级 Schema 或 Catalog 并删除旧解析路径。

从仓库根目录运行[离线门禁](addp智能体评测规范.md#52-离线门禁)的 `make test-agent-eval` 和 `make test-agent-frontend`。后端核对 AG-UI、运行事件、消息、检查点及上下文，前端核对共享 Renderer、交互、浏览器回归与构建。真实模型与在线链路按[发布门禁](addp智能体评测规范.md#53-发布门禁)另验。

## 十、相关文档

[术语表](../concepts/addp术语表.md) · [Tool 开放](addp智能体Tool开放规范.md) · [评测](addp智能体评测规范.md) · [OAuth](addp%20OAuth授权规范.md) · [Agent 模块设计](../../agent/docs/agent模块设计共识.md) · [共享前端](../../common-frontend/README.md)
