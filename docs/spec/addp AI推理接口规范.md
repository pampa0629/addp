# ADDP AI 推理接口规范

本文定义 ADDP 统一 AI 推理控制面、数据面、资源范围和调用方边界。当前协议版本固定为：

```text
addp.inference/v1
```

[返回 Inference 专题导航](../../inference/CLAUDE.md#专题导航) · [Runtime Provider 契约](addp引擎插件接口规范.md#runtime-provider)

## 一、目标与唯一技术路线

ADDP 的 Agent、Copilot、Manager 和后续业务模块只调用 Inference Runtime，不直接集成在线厂商 SDK、OpenAI-compatible endpoint 或内网模型私有协议。Inference Runtime 负责 Provider 协议适配、凭据解密、模型调用和统一错误；业务调用方负责场景语义、上下文组装和结果消费。

第一版 System 中只登记一个平台内置、`engine_type=inference_runtime` 的 Engine Instance。Inference 在自身 HTTP 监听就绪后通过统一 Runtime 注册接口异步自注册；System 不预置、不等待该实例，注册失败也不影响任何模块 readiness。Agent、Copilot、Manager 等调用方按 `compute.inference` 从 System Runtime Descriptor 精确发现该实例，零个或多个候选都明确失败，不读取 `INFERENCE_URL`、固定端口或列表第一项。后续如需按网络区域、安全域、GPU 集群、故障域或 SLA 拆分多个 Runtime，必须先引入显式 Runtime Engine Instance 绑定和身份规则；不得按厂商、账号、上游 endpoint 或模型数量拆分，也不得隐藏自动切换。

第一版禁止：

- 把 Provider、Deployment、Profile 或 API Key 保存为 System 普通配置。
- 让 Agent、Copilot、Manager 读取厂商 API Key 或直连厂商接口。
- 同一 Model Profile 绑定多个 Deployment，或在服务端隐藏 fallback。
- 通过 `ENABLE_*_INTEGRATION` 开关决定是否走统一推理路径。
- 未配置时回退到环境变量、代码默认厂商或另一个模型。

## 二、资源模型与 owner

```mermaid
erDiagram
    PROVIDER_CONNECTION ||--o{ MODEL_DEPLOYMENT : contains
    MODEL_DEPLOYMENT ||--o{ MODEL_PROFILE : selected_by
    PROVIDER_CONNECTION ||--o| INFERENCE_CREDENTIAL : authenticates_with
    MODEL_PROFILE ||--o{ SCENARIO_BINDING : referenced_by

    PROVIDER_CONNECTION {
        uuid id
        string scope_type
        uint tenant_id
        string adapter_type
        string endpoint
        string status
    }
    MODEL_DEPLOYMENT {
        uuid id
        uuid provider_connection_id
        string upstream_model
        string[] operations
        string[] modalities
        string chat_max_output_tokens_parameter
        string chat_temperature_mode
        string chat_thinking_mode
        string status
    }
    MODEL_PROFILE {
        uuid id
        string scope_type
        uint tenant_id
        string code
        uuid model_deployment_id
        string status
    }
    INFERENCE_CREDENTIAL {
        uuid provider_connection_id
        bytes ciphertext
        int version
    }
    SCENARIO_BINDING {
        string owner_module
        string scenario
        string scope_type
        uint tenant_id
        uuid model_profile_id
    }
```

| 资源 | owner | 规则 |
| --- | --- | --- |
| Inference Runtime Engine Instance | System | 只保存 Runtime 端点、生命周期和 `compute.inference` 能力。 |
| Provider Connection | Inference | 一个确定的在线厂商账号端点、内网推理端点或受管本机进程。`adapter_type` 选择协议适配器。 |
| Model Deployment | Inference | Provider 下一个确定模型或部署；继承 Provider scope。 |
| Model Profile | Inference | 稳定逻辑能力 code；第一版明确绑定一个 Deployment。 |
| Scenario Binding | 调用方 owner | Agent、Copilot、Manager 分别保存自己的业务场景绑定。 |
| Provider credential | Inference | 专用加密字段，不进入普通配置、响应、日志或审计详情。 |

### 模型适配与调用参数

[适配器](#适配器选择) · [输出上限](#chat-输出上限) · [温度](#chat-温度) · [思考模式](#chat-思考模式) · [快速接入](#21-provider-template-与快速接入) · [验证要求](#九验证要求)

#### 适配器选择

`adapter_type` 允许 `openai_compatible`、`dashscope_multimodal`、仅绑定回环 IP 的 `local_image_segmentation` 和平台专用的 `local_onnx_cpu`。DashScope compatible mode、OpenAI、vLLM、Ollama 的 OpenAI-compatible endpoint 通过 `openai_compatible` 接入。DashScope 多模态向量接口因使用 `input.contents` 而通过 `dashscope_multimodal` 接入。适配器由 Provider 创建时显式选择，不根据 endpoint 或模型名称猜测协议；只有协议语义确实不同且无法由标准字段表达时才新增适配器类型。

#### 平台离线 CPU 部署

- 平台管理上下文可在高级设置创建 `local_onnx_cpu` Provider。端点固定为 `local://cpu`，只选择本机受管进程，禁止配置凭据、网络地址或从其他适配器转换。租户按平台授权使用档案，无权创建平台推理进程。远端模板和模型发现规则保持不变。
- 每个 Deployment 的 `upstream_model` 固定为预置平台包的 64 位小写十六进制 SHA-256。模态固定为 `image`，操作从 `semantic_segment` 与 `oriented_detection` 中选一项，保存后不可更换。换版新建 Deployment，切换或回退通过编辑 Profile 完成，档案版本递增。配置启用只表示允许尝试调用，介质和运行条件通过实际探测确认。
- 管理员沿用 `POST /model-deployments/{id}/probe` 和 `inference.deployment.execute` 权限。活动部署的探测运行核准包中的合成样本，分割响应中的 `cpu` 或检测响应中的 `detection` 提供包摘要、来源版本、目标标签、窗口尺寸、预设阈值、步长和是否复用进程。本机探测没有上游 HTTP 状态，`status_code` 为 0。响应不包含权重或输入数据。推理进程使用预置依赖，不进行在线下载。
- 本机 CPU 探测成功后，Inference 在对应部署的只读字段 `verified_cpu` 中保存整包摘要 `digest`、是否包含实例标记 `instance_markers` 和前景标签是否为 `building` 的 `building_foreground`。旋转检测包另记 `oriented_detection: true`，两个分割标志均为假。只写入仍启用且摘要一致的部署。未探测时字段为空，失败不覆盖同包上次成功记录。新部署不继承记录，档案切换部署后按新绑定读取。核验结果描述包的能力，不保证当前可用。
- Inference 管理一个按需启动的独立 CPU 子进程。首次加载从私有存储读取摘要确定的包，并复用预置阶段的图校验和样本验证。按摘要复用，切换包时回收原进程。请求逐个处理，等候、加载和计算共用两分钟预算。任务取消、进程异常、服务退出时回收对应进程。缓存不提供额外权限。
- 内部计算逐窗口绑定租户、档案版本和部署 ID。等候结束、装载后和返回结果前重新检查当前授权和绑定。输入为模型尺寸的连续 RGB 字节，输出为对应像元的前景概率或[旋转目标框](#离线旋转框检测包)。已有 Manager 交互实例分割的调用方和语义保持不变。

#### Chat 输出上限

OpenAI-compatible Chat 的最大输出 token 参数由 Model Deployment 的 `chat_max_output_tokens_parameter` 显式声明，当前只允许 `max_tokens` 和 `max_completion_tokens`。Inference Runtime 把统一契约中的 `max_output_tokens` 单次映射到该字段指定的上游参数；不得按模型名称、Endpoint 或响应文案猜测，不得在失败后改用另一个参数重试。非 Chat Deployment 仍保存该字段，以便后续启用 Chat 时配置事实完整。

#### Chat 温度

Chat 的温度参数由 Model Deployment 的 `chat_temperature_mode` 显式声明，当前只允许 `configurable` 和 `default_only`。`configurable` 才向上游发送调用方提供的 `temperature`；`default_only` 使用上游默认值且不得发送该字段。Inference Runtime 不根据模型名称猜测，也不因上游拒绝后重试另一种请求。

#### Chat 思考模式

Chat 的思考模式控制由 Model Deployment 的 `chat_thinking_mode` 显式声明，当前只允许 `upstream_default` 和 `disabled`。创建或完整更新时省略该字段默认保存 `upstream_default`；启动时由 Inference 的既有模型迁移为存量部署补齐同一非空默认值。

`upstream_default` 不发送思考控制字段，并不代表上游关闭思考；`disabled` 在 OpenAI-compatible Chat 请求中单次发送 `thinking={"type":"disabled"}`。管理员只有确认上游支持该字段及语义时才能选择 `disabled`；非 OpenAI-compatible Provider 不接受该选择。

不得按厂商、模型名称或 Endpoint 自动选择，不接受任意扩展参数，也不根据失败响应切换模式。

当前统一消息契约不传递 `reasoning_content`，因此不开放显式开启思考或思考内容多轮回传能力。需要思考历史参与 Tool Calling 的部署不能被当作已支持该场景；管理员必须按上游契约显式关闭思考，或选择满足现有消息契约的部署。调用方的 `tool_choice=required` 保持不变，不能静默退化为 `auto`。`disabled` 映射依据支持该字段的 [Chat Completions 协议](https://api-docs.deepseek.com/api/create-chat-completion/)，不是所有 OpenAI-compatible 服务都支持的通用能力。

### 2.1 Provider Template 与快速接入

[模板职责](#模板目录职责) · [正式资源](#正式资源创建) · [复用冲突](#复用部署与配置冲突) · [模型发现](#服务端模型发现) · [网络可达](#runtime-网络可达性) · [参数规则](#模型适配与调用参数) · [验证要求](#九验证要求)

#### 模板目录职责

Provider Template 是 Inference owner 维护的只读接入目录，用于降低 Provider、Deployment 和 Profile 的首次配置成本。模板可以预置：

- 在线厂商或本地推理运行时的稳定模板 code 和分类。
- `adapter_type`、默认 Endpoint、Endpoint 是否允许修改。
- 凭据是必需还是可选，以及模型发现方式。
- 可验证的建议模型、操作能力、输入模态和向量维度。
- 对应厂商或运行时的正式文档地址。

#### 正式资源创建

Provider Template 不是新的持久化运行时资源，不保存 API Key，不参与 Tenant 可见性判断，也不能作为推理请求的引用目标。快速接入必须把用户确认后的结果写入唯一正式资源路径：

```text
Provider Template
  -> Provider Connection
  -> Model Deployment
  -> Model Profile
```

默认管理界面可以把上述创建过程组织为一个向导，并把三类正式资源放入高级设置，但不得在数据库中建立一套与 Provider、Deployment、Profile 并行的“简化配置”。模板目录由 Inference API 提供，Console 只负责呈现；System 仍只登记配置入口、权限和审计。

#### 复用部署与配置冲突

快速接入复用已有 Chat Deployment 时，必须核对用户确认的最大输出参数、温度和思考控制与已有事实一致。不一致时应在任何资源创建前拒绝，并提示通过高级设置显式编辑；不得忽略选择，也不得隐式修改可能被其他 Profile 引用的部署。

#### 服务端模型发现

OpenAI-compatible 模型发现统一由 Inference 服务端使用 Provider Connection 的 Endpoint 和加密凭据调用标准 `/models` 接口。浏览器不得直接访问厂商 Endpoint 或接触已保存凭据。

远程模型的快速接入和添加模型共用自动发现入口。本机 CPU 的添加模型操作直接打开高级部署表单。模板支持自动发现，且当前会话同时具有 `inference.provider.read` 和 `inference.deployment.execute` 时，页面才请求模型列表。有创建权限的用户仍可选择建议模型或手工输入上游模型标识。

发现结果只表示上游当前列出的模型标识，不能仅根据模型名称推断 Chat、Embedding、Rerank、Tool Calling、输入模态或向量维度；这些能力必须来自模板声明、管理员确认或实际能力探测。

快速接入只统计服务端实际发现的标识。支持发现的模板仅预选本次列表中匹配的建议模型。无发现权限或发现失败时可手动选择建议或输入标识，未启用发现的模板沿用原有预选规则。

#### Runtime 网络可达性

本地运行时模板中的主机地址必须从 Inference Runtime 所在网络环境可达。浏览器所在机器的 `localhost` 不自动等于 Inference Runtime 的 `localhost`，快速接入必须允许管理员修正 Endpoint 并由服务端执行检测。

## 三、范围和授权

[资源可见性](#资源范围与可见性) · [场景与快照](#场景绑定解析与历史快照) · [访问身份](#管理权限与数据面身份) · [模型标签](#窄模型标签投影) · [验证要求](#九验证要求)

### 资源范围与可见性

Provider Connection 的 `scope_type` 固定为 `platform` 或 `tenant`：

- Platform Provider 可以授权所有 Tenant，或通过 allowlist 只授权指定 Tenant。
- Tenant Provider 必须绑定 AuthContext 当前 `tenant_id`，只能由该 Tenant 管理和消费。
- Tenant credential 不得在 Platform Realm、其他 Tenant 或 System API 中读取。
- Tenant 控制面的 Provider、Deployment、Profile 列表与详情只投影本 Tenant 自有资源和已授权给本 Tenant 的 Platform 资源；未授权资源统一按不可见处理。
- Model Deployment 继承 Provider scope，不单独改变范围。
- Platform Model Profile 只能绑定 Platform Deployment；Tenant Model Profile 可以绑定本 Tenant Deployment，或当前 Tenant 已获授权的 Platform Deployment。

### 场景绑定解析与历史快照

Scenario Binding 的有效解析顺序固定为：

```text
当前 Tenant 的显式场景绑定 > 同一场景的平台默认绑定 > inference_scenario_not_configured
```

“Tenant 存在任意 Provider 或模型”不会触发自动优先。调用方必须按场景显式覆盖；解析结果必须固化到任务或 execution 快照，后续绑定变化不得改写历史执行事实。

### 管理权限与数据面身份

平台资源管理使用 `inference.provider.*`、`inference.deployment.*`、`inference.profile.*` Permission；Tenant 资源使用相同稳定 Permission，并由 AuthContext scope 限定。

数据面只接受受信调用模块的 Service Access Token，并要求显式 Tenant Context；终端用户 Token 不直接调用内部推理数据面。

### 窄模型标签投影

业务页面展示模型名称时使用租户可定制的 `inference.model_label.read`，由 Inference 提供 `GET /api/v1/inference/model-labels`。

响应只包含当前 Context 可见的 Profile ID、Profile 名称和其绑定 Deployment 的上游模型标识，不包含 Provider、Endpoint、凭据、状态、管理字段或跨租户资源。

已禁用但仍可见的 Profile 保留标签，供历史任务展示；该权限不授权管理列表、配置或推理执行。Manager 向量化任务页首次加载依赖此投影。

Develop 的 AI Workflow 选择器使用同一租户权限访问 `GET /api/v1/inference/semantic-profile-labels`，仅返回当前租户可见的平台或本租户档案。档案、部署及已授权的平台本地 CPU 服务都必须启用，部署必须符合图像语义分割契约。每项只含 `id`、`name`、`verified`、`instance_markers` 和 `building_foreground`。后三项为布尔值。未核验或摘要不匹配时三项均为假，否则 `verified` 为真，其余两项取自[部署探测记录](#平台离线-cpu-部署)。响应禁止缓存，不返回包摘要、路径或权重。列表不触发探测，不授予执行权。

## 四、凭据

[控制面 API](#五控制面-api) · [资源删除限制](#资源删除与引用限制) · [验证要求](#九验证要求)

Provider credential 使用部署级 `ENCRYPTION_KEY` 进行认证加密。数据库只保存 ciphertext、nonce、算法版本、credential version、更新时间和操作者 Principal ID。

控制面规则：

- `PUT /api/v1/inference/provider-connections/{id}/credential` 是唯一设置或轮换入口。
- Provider 普通创建、更新 API 不接受 `api_key`、`credential` 或等价字段。
- Provider 响应只包含 `credential: {"configured": true|false, "version": n}`。
- 不返回明文、掩码、前后缀、hash、ciphertext 或 Secret Manager 内部引用。
- 删除 credential 使用独立 `DELETE` 操作，并递增 version。
- 审计只记录 Provider ID、旧/新 version、操作者和结果，不记录凭据值。
- 解密只发生在发起一次上游请求前的 Inference 数据面内存中，不缓存到模块配置或调用方 execution。

`ENCRYPTION_KEY` 是 Inference 启动必需的部署 Secret。缺失或格式无效时服务启动失败，不生成临时 Key，也不回退到明文。

## 五、控制面 API

公共前缀固定为 `/api/v1/inference`。列表统一使用 ADDP 标准分页响应；创建返回 `201`，更新返回 `200`，删除成功返回 `204`。

| 方法与路径 | 作用 |
| --- | --- |
| `GET/POST /provider-connections` | 列表或创建当前 Realm 可管理的 Provider。 |
| `GET/PUT/DELETE /provider-connections/{id}` | 读取、更新或删除 Provider 普通字段。删除前提见[引用限制](#资源删除与引用限制)。 |
| `PUT/DELETE /provider-connections/{id}/credential` | 设置、轮换或删除加密凭据。版本、响应与审计边界见[凭据规则](#四凭据)。 |
| `GET /provider-templates` | 查询 Inference 内置的只读模型服务接入模板。职责与适用范围见[模板目录](#模板目录职责)。 |
| `POST /provider-connections/{id}/discover-models` | 使用该 Provider 的服务端 Endpoint 和加密凭据发现 OpenAI-compatible 模型。结果与能力判定范围见[模型发现](#服务端模型发现)。 |
| `GET/POST /model-deployments` | 列表或创建 Deployment；Chat 参数能力通过 `chat_max_output_tokens_parameter`、`chat_temperature_mode` 和 `chat_thinking_mode` 显式声明，映射与限制见[模型调用参数](#模型适配与调用参数)。 |
| `GET/PUT/DELETE /model-deployments/{id}` | 读取、更新或删除 Deployment，包括显式的 Chat 参数能力映射。删除前提见[引用限制](#资源删除与引用限制)。 |
| `POST /model-deployments/{id}/probe` | 显式探测可达性和能力。本机 CPU 部署记录核验成功的包能力。 |
| `GET/POST /model-profiles` | 列表或创建 Profile。 |
| `GET/PUT /model-profiles/{id}` | 读取或更新 Profile；已创建 Profile 只允许禁用，不物理删除。原因与回收前提见[删除限制](#资源删除与引用限制)。 |
| `GET /detection-profile-labels` | 查询当前租户可选的旋转目标检测档案，见[检测执行核验](#检测执行核验)。 |
| `GET /semantic-profile-labels` | 查询可选语义分割档案，见[标签投影](#窄模型标签投影)。 |
| `GET /model-labels` | 查询当前 Context 可见的窄模型标签投影。字段、权限与历史展示限制见[标签投影](#窄模型标签投影)。 |

### 资源删除与引用限制

Provider 或 Deployment 存在 Inference 本地的下游引用时，删除必须返回 `409 resource_in_use`。Inference 不读取各业务模块的 Scenario Binding，因此第一版 Model Profile 只允许禁用，不提供删除 API；引用已禁用 Profile 的调用明确返回 `model_profile_unavailable`。后续若需要物理回收，必须先定义跨 owner cleanup 协议，不能增加反向私有表查询。

[凭据操作](#四凭据) · [禁用 Profile 的历史标签](#窄模型标签投影) · [验证要求](#九验证要求)

## 六、数据面 API

[请求与端点](#请求身份与操作端点) · [输入与输出](#输入与输出协议) · [错误与重试](#错误与重试边界) · [超时分类](#超时与响应完整性) · [诊断日志](#诊断日志与提示) · [验证要求](#九验证要求)

### 请求身份与操作端点

内部前缀固定为 `/api/v1/inference/internal`。所有请求必须包含 `schema_version="addp.inference/v1"`、`tenant_id`、`model_profile_id`，并由 Inference 验证调用方 audience、Profile scope、Provider allowlist、Deployment 状态和 operation 能力。

调用方在执行前需要判断本地结果是否仍匹配当前 Profile 时，统一调用 `POST /profiles/resolve`。请求额外声明 `operation` 和 `modality`，响应只返回 `profile_version`、`deployment_id` 和 `dimension`；不得返回 Provider、endpoint、adapter、upstream model 或 credential。该解析接口与实际推理共用同一可见性和能力校验，不形成控制面旁路。

| 方法与路径 | 请求核心字段 | 响应核心字段 |
| --- | --- | --- |
| `POST /chat` | `messages`、可选 `tools/tool_choice`、`response_schema`、`temperature/max_output_tokens` | `message`（含标准化 `tool_calls`）、`usage`、`deployment_id`、`profile_version` |
| `POST /embeddings` | `inputs[]`，每项为 text 或受控 image content | `vectors[]`、`dimension`、`usage`、`deployment_id`、`profile_version` |
| `POST /rerank` | `query`、`documents[]`、`top_n` | `results[]`、`usage`、`deployment_id`、`profile_version` |
| `POST /segment` | 窗口、租户绑定的临时会话及提示 | 窗口像素坐标上的逐实例掩膜 |
| `POST /profiles/resolve` | `operation`、`modality` | `model_profile_id`、`profile_version`、`deployment_id`、`dimension` |

### 输入与输出协议

Chat 的结构化路由与工具决策返回 JSON；同一 `POST /chat` 以 `stream=true` 请求纯文本回答增量。流式请求不接受 tools、tool_choice 或 response_schema，首期仅由 openai_compatible Chat 适配器承担。Runtime 声明 `compute.inference.streaming=true` 表达协议实现能力，不保证任意上游部署都支持；上游拒绝或返回非流式正文时明确失败，不透传厂商 SSE、不拆分完整响应、不回退 JSON 或切换模型。

流式响应使用 `text/event-stream`，每项 `data` 为 `addp.inference-stream/v1` JSON：严格递增 `sequence` 从 1 开始；`type=start` 固定本次 `deployment_id/profile_version`，随后仅允许非空 `text_delta.delta`，最终恰好一个 `completed`（usage，且上游 finish_reason=stop）或 `error`（稳定 error_code）。终止后不再产生事件；缺少终止、无正文、非法事件、输出上限截断及提前 EOF 都失败。忽略上游隐藏思考字段，不将其变成正文或日志；流式工具调用明确拒绝。凭据、推理正文、工具参数与上游原始异常不进入诊断日志。请求接纳前失败返回标准 HTTP 错误；开始 SSE 后失败只以稳定 error 终止，不把 HTTP 200 当作推理完成。

同一次调用固定已解析的 Profile/Deployment，不在流中重新解析。沿用 120 秒调用上限及现有参数映射；取消关闭上游连接。一旦开始输出，不透明重试、自动续写或切换模型。结构化 JSON 与纯文本增量共用请求校验、解析及上游参数构建，不维护正文备用执行路线。

图片输入使用受控二进制或 owner 签发的短期内容访问材料，不接受可由 Inference 任意访问的内网 URL。

Chat Tool Calling 使用厂商无关的结构：`tools[]` 只包含稳定 `name/description/parameters` JSON Schema，`tool_choice` 只允许 `auto/none/required`；assistant 消息返回 `tool_calls[]`，每项只包含 `id/name/arguments`，Tool 结果消息使用 `role=tool + tool_call_id + content`。Inference 负责与上游协议互转，但不执行 Tool、不签发委托令牌、不理解 AgentRun，也不保存 Tool 参数或结果。

结构化输出通过 `response_schema={name,description,schema,strict}` 声明。调用方必须使用 Tool Calling 或 `response_schema` 中的一种，不得同时提交两条结构化路线；不支持所需语义的 Deployment 必须明确返回 `inference_operation_unsupported`，不能退化为纯文本后猜测 JSON。所有 Schema 必须是 JSON object，工具名和 Schema 名使用稳定 ASCII 标识符。

### 错误与重试边界

统一错误至少包含：

| HTTP | `error_code` | 含义 |
| --- | --- | --- |
| 400 | `inference_request_invalid` | 请求结构或参数无效。 |
| 403 | `inference_scope_forbidden` | Tenant、Provider allowlist 或 audience 不允许。 |
| 404 | `model_profile_not_found` | Profile 不存在或对当前 Tenant 不可见。 |
| 409 | `model_profile_unavailable` | Profile、Deployment 或 Provider 被禁用。 |
| 422 | `inference_operation_unsupported` | Deployment 不支持请求 operation 或 modality。 |
| 502 | `inference_upstream_failed` | 上游返回非分类失败。 |
| 503 | `inference_upstream_unavailable` | 上游暂时不可用。 |
| 504 | `inference_timeout` | 端到端 deadline 到期。 |

不得把 scope、credential、协议或模型未配置错误转换为空结果。只有明确可重试的 `503/504` 可以由调用方按执行策略重试；第一版不自动切换 Deployment。

### 超时与响应完整性

超时分类覆盖请求发送和响应正文读取，不以收到上游 `200` 响应头作为推理完成。两阶段的 deadline 到期或传输超时均使用既有 `504 inference_timeout`；正文提前结束、解码失败和主动取消不冒充超时。

共享 Python 客户端向已发现的 Inference Runtime 发起请求时，传输超时同样表达为 `inference_timeout`；System Runtime 发现阶段的传输失败仍表达为 `inference_runtime_unavailable`。该分类不延长现有 120 秒调用上限、不自动重试，也不切换模型。

### 诊断日志与提示

上游调用失败时，Inference 记录固定的失败阶段、Provider / Deployment 身份和 HTTP 状态。OpenAI-compatible 错误中的 `code/type/param` 只能以严格允许列表投影到诊断日志，未知值统一为 `unclassified`；不得记录原始错误文案、响应正文、Endpoint、凭据、请求消息或 Tool 参数和结果。诊断不改变公开错误契约，也不触发参数替换、模型切换或额外重试。

当上游没有给出可识别的结构化错误时，可以从错误文案的固定模板生成允许列表内的 `upstream_error_hint`。提示与上游的 `code/type/param` 分开记录，不冒充结构化事实，不自动驱动配置变更。

模板只识别稳定的参数名、消息角色、Schema 和接口拒绝类别，不输出文案中的模型名、工具名、参数值或任意子串；未匹配或过长的文案仍为 `unclassified`。

## 七、调用方边界

[Copilot](#copilot-场景与领域职责) · [Agent](#agent-场景与工具编排) · [Manager](#manager-场景与向量化约束) · [共同约束](#调用方与-inference-的共同边界) · [场景快照](#场景绑定解析与历史快照) · [凭据规则](#四凭据) · [验证要求](#九验证要求)

### Copilot 场景与领域职责

- Copilot 保存 `resource_resolution`、`query_generation`、`workflow_generation`、`notebook_generation`、`transfer_generation`、`navigation_guide`、`knowledge_graph_extraction` 和 `standard_document_extraction` Scenario Binding，负责领域 prompt、领域上下文、结构化输出校验和有限业务重试。
- `standard_document_extraction` 只消费 Standard 已从确定 Markdown 文档修订生成的章节、绝对行号和文本；Copilot 返回带证据定位的候选，Standard 负责原文摘录与摘要的权威重算、持久化和人工裁决。候选不能直接创建或发布正式标准。
- Copilot 的 `resource_resolution` 是跨 Query、Workflow、Notebook、Transfer 复用的输入资源解析与确认场景；它只生成意图和候选确认结果，不生成 SQL、DAG、Notebook 代码或 Transfer 草稿。各领域生成场景只消费已确认的 `ResourceFact`，通过策略声明引擎范围、资源类型、数量和 Session 候选约束。

### Agent 场景与工具编排

- Agent 保存 `general-chat`、`reasoning` 等 Scenario Binding，负责多轮上下文、规划、Skill 和 Tool 调用。Agent 可以把 Copilot 领域能力作为高级 Tool，但普通推理不依赖 Copilot。

### Manager 场景与向量化约束

- Manager 保存 `semantic_search_embedding` Scenario Binding、最大文件大小、并发、检索距离和向量维度迁移约束；向量请求统一调用 Inference。

### 调用方与 Inference 的共同边界

- 调用方数据库只保存 Profile/Deployment ID、解析版本和业务快照，不保存 endpoint、adapter type 或 credential。
- Inference 不理解领域资源、Agent Tool 或 Manager data item，不保存业务 prompt 模板或业务编排服务。

## 八、配置管理入口

Inference 通过 `addp.configuration-management/v1` 向 System 发布配置管理入口。Console 加载 Inference 自己的管理页面；System 不接收 Provider 字段定义或配置值。

Provider、Deployment 和 Profile 是强类型资源，使用独立 API、表、Permission 和生命周期约束，不作为通用键值配置。只有推理模块自身的限流、超时上限等普通运行策略才可以进入 Inference owner 的普通配置表。

「AI 模型服务 → 模型目录」按可见部署汇总服务与模型档案，支持按操作能力筛选和按名称、标识或编码查找。目录沿用三类资源各自的读取权限，查看时不发起探测。本机 CPU 部署展示与当前摘要一致的探测结果或提示待探测。服务、部署及档案的启用状态只代表配置。Manager 交互分割、AI Workflow 批量分割与旋转目标检测分别展示，实例标记、前景标签和执行资格仍按[语义分割执行核验](#语义分割执行核验)检查。后续接入见[工作清单](../plan/专业模型接入与工作流编排.md)。

## 九、验证要求

本节列出最低验证要求，不代表已有通过证据。实际执行按[测试与验收规范](addp测试与验收规范.md)分层记录；未运行、失败和未覆盖项分别说明，不计为通过。

`make test-inference-frontend` 及 Platform CI 运行添加模型的两项隔离浏览器回归。缺少 `inference.deployment.execute` 的租户会话手动创建关联的 Deployment 和 Profile，浏览器发出零条发现请求。补齐执行权限后，同一模板触发一次自动发现并展示返回的模型。浏览器使用受控 API 响应，创建结果保存在测试夹具中。

实现或修改本规范必须至少验证：

1. Provider scope 与 Tenant allowlist 的正反向授权。 相关正文：[资源可见性](#资源范围与可见性)、[访问身份](#管理权限与数据面身份)。
2. credential 创建、轮换、删除只暴露 `configured/version`，数据库不存在明文。 相关正文：[凭据规则](#四凭据)。
3. Profile 与 Deployment operation/modalities 双向校验。 相关正文：[资源模型](#二资源模型与-owner)、[请求与能力校验](#请求身份与操作端点)。
4. 三种场景绑定解析结果：Tenant 显式、平台默认、未配置错误。 相关正文：[场景解析与历史快照](#场景绑定解析与历史快照)。
5. 上游错误到 ADDP 稳定错误的映射，且不存在隐藏 fallback。 相关正文：[错误与重试](#错误与重试边界)、[超时分类](#超时与响应完整性)、[诊断日志](#诊断日志与提示)。
6. Agent、Copilot、Manager 代码和根 `.env.example` 中不存在厂商 API Key 或直连模型 endpoint 路径。 相关正文：[调用方边界](#七调用方边界)、[凭据规则](#四凭据)。
7. Chat 思考控制的默认省略、显式关闭、非法值拒绝、持久化更新及快速接入/高级编辑；关闭思考不改变 Tool Choice、不产生额外请求。真实厂商调用须在部署新代码后另行验证，不能以受控上游测试代替。 相关正文：[思考模式](#chat-思考模式)、[复用配置冲突](#复用部署与配置冲突)。

### 语义分割执行核验

`semantic_segment/image` 使用平台本机 CPU 部署。以下接口均限定租户 Service，通用 `inference.runtime.execute` 不能解析这类档案或执行窗口。未配置独立机器身份时保持禁用。

| 调用方 | 接口 | 最小权限 |
| --- | --- | --- |
| Develop | POST `/api/v1/inference/internal/semantic/profiles/resolve` | `inference.semantic_profile.read` |
| AI Workflow | GET `/api/v1/system/runtime/semantic-inference` | `inference.semantic_segment.execute` |
| AI Workflow | POST `/api/v1/inference/internal/semantic/check`、`/window` | `inference.semantic_segment.execute` |
| Inference | GET `/api/v1/develop/runtime/semantic-executions/{execution_id}` | `develop.semantic_execution.read` |

Develop 在当前租约下冻结租户、执行 UUID、授权、尝试次数、工作流引擎与连接版本、是否为实例分割任务、档案版本、部署 ID 和派发摘要 `dispatch_sha256`。部署对应的包摘要不可原地替换。

1. Develop 通过 System 的引擎描述发现推理实例，使用解析模型档案时的同一服务地址。派发摘要是该地址（协议、主机和端口，无末尾斜杠）、一个换行字节 0x0A、预处理后的 `workflow_def` 对象的 UTF-8 JSON 原始字节依次拼接后的 SHA-256，编码为 64 位小写十六进制。对象包含源和目标访问计划，传输中不得重排键、改写转义或数值表示。
2. 宿主先向 System 核验同租户 `addp-develop` 的服务令牌和档案解析权限，再用自己的租户令牌查询上述 System 接口。该接口只允许 `addp-ai-workflow`，只返回 `{"origin":"协议://主机:端口"}`。没有唯一在线、启用且能力匹配的平台内置推理实例时返回 503。宿主不需目录读取权限，不接受任务指定的地址，不转发 Develop 令牌。
3. 宿主用本次查询的地址和收到的原始工作流字节重算摘要。摘要不符时拒绝派发，符合时仍须由 Inference 回查冻结值。执行期间使用本次核对的地址，禁止代理及重定向。

运行时将 `runtime.semantic_execution` 原样传给 check。window 使用同一绑定作为 `execution`，另传 `width`、`height`、`rgb`（逐行交错 RGB8 的 Base64，边长必须等于模型窗口且不超过 1024）。check 返回模型信息，window 另返回 `scores`（逐行小端 float32 概率的 Base64）。接口不接受模型路径、上游端点或存储凭据。

`instance_segment` 是工作流算子。它与 `semantic_segment` 共用上述 CPU 像素推理接口、档案和服务权限。只有实例算子的执行绑定带有 `instance: true`。[建筑候选复核](workflow/智能计算工作流.md#建筑候选复核)使用语义前景平面，宿主检查前景标签，候选几何不传给 Inference。Develop 从已验证的工作流生成绑定并在回查时核对档案和推理模式，宿主同时检查派发摘要、算子和绑定。租户模型标签列表不加载模型包，选择时的能力记录不能代替执行时的模型预检。

- 默认响应只含一个前景概率平面，原有任务和包保持原输出。实例任务要求核准包清单在 `output` 下显式声明 `"instance":{"channel":3,"marker":"center","threshold":0.4,"min_pixels":30}`，数值仅为示例。通道从 0 起算，须在输出范围内且与 `used_channel` 不同。标记类型限 `center` 或 `distance`，阈值严格介于 0 和 1 之间，最小工作像元数为正 Int32。导入时校验字段、真实图签名及所有通道样本。修改清单须更新整包摘要并重新核准。
- 实例预检和窗口返回的 `model.instance` 仅含 `marker`、`threshold`、`min_pixels`。缺少声明时返回 409。窗口 `scores` 按前景、标记顺序连续编码两个经 sigmoid 转换的平面，每平面 `width × height` 个概率。各窗口的模型信息须与预检结果一致。工作流按[分块与实例编号规则](workflow/智能计算工作流.md#分块坐标和失败处理)生成栅格。

Inference 根据租户和 UUID 回查 Develop，逐项核验绑定。Develop 核验工作流快照及当前尝试，对[编排子执行](workflow/Develop资源与执行.md#智能识别工作流)还核验入队时固定的父执行身份与当前有效租约，向 System 核验登记的引擎、读写授权、用户授权版本和租约。Inference 另核验当前模型、部署状态、租户可用范围及包摘要。排队后、冷加载后与交付结果前再次核验，任一环节失效或回查失败均丢弃结果。回查不返回租约令牌、主体角色、连接或资源路径。窗口授权只约束本次模型计算，源与目标的访问仍由 Develop 和受信工作流宿主控制。

### 检测执行核验

`oriented_detection/image` 仅使用[离线旋转框检测包](#离线旋转框检测包)。Develop 以租户的 `inference.model_label.read` 查询 `GET /api/v1/inference/detection-profile-labels`，沿用[标签投影](#窄模型标签投影)的五个字段和可见性约束。只返回检测部署对应的档案。探测记录的操作及摘要同时匹配才可用。部署探测返回的 `targets` 不进入选择器。

| 服务调用方 | 接口 | 专用租户权限 |
| --- | --- | --- |
| Develop | POST `/api/v1/inference/internal/detection/profiles/resolve` | `inference.detection_profile.read` |
| AI Workflow | GET `/api/v1/system/runtime/detection-inference` | `inference.oriented_detection.execute` |
| AI Workflow | POST `/api/v1/inference/internal/detection/check`、`/window` | `inference.oriented_detection.execute` |
| Inference | GET `/api/v1/develop/runtime/detection-executions/{execution_id}` | `develop.detection_execution.read` |

System 的 PostgreSQL 352、MySQL v46 将三项权限分别加入现有租户服务角色，不新增角色或业务资源授权。分割和检测权限不可互代。沿用[执行冻结、地址核验、派发摘要和窗口输入](#语义分割执行核验)，检测绑定的 `runtime.semantic_execution.detection` 固定为真，与 `instance` 互斥。派发、查询状态、逐窗执行及回查均校验对应操作。模型预检返回 `model`，包含 `targets`。窗口响应另含 `boxes` 数组，无目标时为空数组。每项含 `x`、`y`、`width`、`height`、`angle`、`label` 和 `score`，单位同检测包。地理配准和跨窗去重由 [AI Workflow](workflow/智能计算工作流.md#旋转框处理) 完成。

### 本机交互式影像分割

Manager 的 image_segmentation 场景使用一个 Profile，Deployment 声明 segmentation/image。local_image_segmentation 适配器只连接 Inference 所在主机的 HTTP 回环 IP，禁止重定向及代理。模型凭据只由 Inference 保存。Manager 使用当前租户 User 的现行源读取及本地保护规则；准备、提示和释放均绑定当前主体、来源、窗口和部署，只产生临时结果。

统一操作分 prepare、prompt、release。prepare 只提交一次经授权的影像窗口，返回短期句柄及像素宽高；prompt 提交窗口内像素坐标（左上为原点）或一个类别短语。正负点用于修正同一对象，框角用于单对象提示，文字按实例返回局部掩膜及偏移。切换源、版本、窗口或 Profile 后重新准备。句柄不代替授权。模型服务将会话和编码保存在本机内存并按容量及空闲时间回收。


首期由固定 Manager 服务身份调用分割操作。

本机上游契约为带 Bearer 凭据的 `POST /segment`。Inference 将用户与源窗口摘要和 tenant、Profile 版本、Deployment 合成不透明 scope，传给上游；上游以 scope 校验随机会话句柄。prepare 携带 base64 PNG，prompt 的几何提示使用点序列和标签（0 背景、1 前景、2／3 一对框角），类别提示使用 text。返回的每个 mask 包含窗口像素 x、y、width、height、局部黑白 PNG 及模型分数。同一窗口短时间复用，同一模型服务只监听回环；本机上游不承担 System、Manager 或 Meta 职责。

Manager 将 image_segmentation 绑定到单独 Profile，场景管理使用 `/api/v1/manager/settings/inference-bindings/{scenario}`。当前实现的有界读取预算为压缩源 64 MiB、解码 32 Mi 像素、单边 32768 像素，单次模型输入最长边 1024；取窗从同一经授权的源像素解码，不包含底图，第一版不处理依赖附属文件、多页切换或无限尺寸的整幅 COG。JPEG／GeoTIFF 内容准入以授权上下文规范为准。真实浏览器验收以打开分割面板、切换窗口、点击到下一次画布绘制的耗时为依据。受控上游、模型进程与页面夹具分别验证契约，均不能代替在线用户链路。

Manager 的[影像实例分割任务](tasks/模块任务契约.md#影像实例分割)复用同一 Profile、操作协议和调用身份。任务的会话范围由本次 execution 隔离。持久矢量结果及授权均由 Manager 与 System 的任务契约负责。

## 离线模型包与工作流推理

本节定义 [AI Workflow](workflow/智能计算工作流.md) 的目标边界。当前本机交互式分割仍限 Manager 身份和回环上游。下述设计不自动授予新调用权限，不改变已发布 API 或已有模型档案。

### 包、部署与档案

Inference 负责模型包核准、版本、试算、加载、模型部署、模型档案、凭据和设备策略。Infra 提供私有对象存储和可选的本地推理运行环境。System 继续登记统一推理入口，后台加载进程和各模型不单独注册为面向应用的推理引擎。

| 来源 | 归属与部署路径 |
|---|---|
| 平台离线介质 | 平台管理员可经 Inference 导入核准的包，无需业务存储或 Meta 扫描。 |
| 租户自有或采购的模型 | 允许保留业务原件，由 Meta 和 Manager 按现有规则扫描和选择。经授权导入时固定来源版本和使用许可，保存租户私有部署副本。也可从离线介质导入。 |
| 已有模型服务 | 通过 Inference 管理连接、部署和档案，权重留在原服务。离线部署仅允许已核准的内网服务。 |

已安装的本地模型统一保存在 Infra 的 `inference` 私有逻辑区域，遵循[平台对象引用规则](addp存储引擎路径体系规范.md)。模型包版本由核准的完整包 SHA-256 固定。平台和各租户分别隔离，归属取自经授权的管理操作，不能由包或调用者自报。模型包不进入业务扫描，算子只接收档案引用。读取业务原件、导入与发布、使用档案、下载权重分别授权。不得从推理许可推导权重读取权；原件读取资格也不自动包含部署权。原件被替换不更新部署，授权失效或许可到期时按实际适用范围阻断使用。

本地推理环境由部署方按需安装，首期采用独立的 ONNX Runtime CPU 进程，由 Inference 管理并调用。未安装时其他 Inference 能力和平台启动不受影响。节点按范围和摘要缓存已核验版本，加载前校验缓存，损坏时只允许从受控副本重建。停用或撤权对热缓存同样生效。禁止将 Infra 管理凭据交给计算任务或模型进程。

模型清单、历史版本和启停记录随平台配置保护。不可再获取的权重须有独立恢复来源，可重新获取的包也须为断网现场保留离线介质。恢复时逐一核对部署绑定与摘要，缺失的版本保持不可用。本地节点缓存可重建。备份覆盖范围以[实际备份入口](../../scripts/infra/docs/备份恢复与搜索迁移.md)为准。

| 包中事实 | 校验点 |
|---|---|
| 来源与版本 | 模型名、上游版本或提交、来源、适用范围、权重许可、基础模型和数据集署名要求。无法确认部署或再分发权时不进入相应发布渠道。 |
| 文件组成 | 权重、标签与处理配置逐项记录相对路径、字节数和 SHA-256。用经核准的清单摘要固定版本，拒绝越界引用、缺失、替换和未登记依赖。自报校验和不能证明来源可信。 |
| 输入 | 操作与模态、波段顺序、像素类型与范围、张量布局、动态维度限制、窗口尺寸、归一化、有效地面分辨率范围及缺测约定。 |
| 输出 | 输出名、形状、类别字典、背景和无效值、分数含义、激活函数、阈值或解码参数、框坐标与角度约定。区分类别概率、实例分数和原始 logits。 |
| 执行条件 | 格式与 opset、引擎及设备要求、并发预算、可复验的输入样本和结果容差。 |

首条路线使用自包含 ONNX 和显式 CPU 后端。离线介质预置平台依赖、模型包和许可材料，导入时验证清单与真实图签名，并执行受限样本试算后再启用部署。首期不加载包内脚本、自定义动态库或外部权重引用。不得在首次请求时下载模型或在线补齐依赖。设备不满足或模型不可用时明确失败。换版先校验新部署，再切换档案，回退也必须显式切换并保留历史版本。

### 离线旋转框检测包

沿用[平台离线介质的预置与摘要校验](../../inference/CLAUDE.md#平台离线模型包预置)。检测档案和服务调用见[检测执行核验](#检测执行核验)。已有分割调用在发送业务像素前拒绝检测包，反向也拒绝。

- 在清单显式声明 `"operation":"oriented_detection"`。输入沿用正方形 RGB8 窗口，边长最大 1024。仅 `smoke.rgb` 的上限按最大像素数调整为 3 MiB，实际长度必须等于高 × 宽 × 3。其他文件、整包大小和运行预算保持原限制。
- `tiling` 只包含正整数 `step`、非负整数 `border`、`padding=reflect`、`resampling=average`。窗口边长等于步长加两倍边距。
- 单个 float32 输出的清单形状为 `[1,5+C,N]`。C 为 1 至 64 个类别，N 为 1 至 65536 个预测框。真实模型仅允许批次维动态，运行批次为 1。合成样本按三维索引核验每个通道。下例仅展示三类模型的 `output` 字段。

```json
{"name":"output","shape":[1,8,21504],"decoder":"cxcywh_scores_radians","labels":["other","large-vehicle","small-vehicle"],"targets":["large-vehicle","small-vehicle"],"threshold":0.25}
```

每列依次为中心横纵坐标、宽、高、C 个已激活的类别分数、顺时针弧度角。坐标从窗口左上角起算，横轴向右，纵轴向下，长度单位为像素。类别名按通道顺序排列，非空且唯一，每项最长 64 个 UTF-8 字节。`targets` 是无重复的非空子集。每列先在全部类别中取最高分，同分取首项，再保留目标类别且分数达到包阈值的框。阈值严格介于 0 和 1 之间。

常驻进程只回传选中框的几何、分数与对应目标类别。零框是有效结果。整帧非有限值、越界分数、选中框非正尺寸或单窗超过 4096 个选中框均拒绝。计算前后核验调用授权，撤权时丢弃结果。空间拼接与去重见[旋转框处理](workflow/智能计算工作流.md#旋转框处理)。

### 调用边界

- Inference 适配器负责原始 RGB 窗口与模型张量之间的转换、归一化与特定输出解码。工作流负责选择空间范围、网格与拼接策略。相同操作更换模型时，调用方无需解释私有张量。只暴露所需操作、输入约束、标签及版本等安全投影。
- 执行前，Develop 以本次执行主体、租户和已绑定的 Runtime 实例核验输入、模型使用和目标创建资格。Inference 按现有范围规则解析档案。执行冻结档案 ID、版本、部署 ID、包摘要及有效处理参数。重新执行产生新快照。
- 目标调用者为经过平台登记核验的 AI Workflow 服务身份。调用材料须由可信服务签发，绑定租户、执行、运行时、操作和档案，短期有效。Inference 每次核验调用方、执行授权、档案可见性、部署状态与冻结版本。执行取消、撤权或版本不符时停止后续窗口，拒绝混用结果。普通扩展实例不得仅凭自报引擎类型取得该能力。
- 不转交用户 Bearer、Manager 服务身份、Provider 凭据或存储连接信息。Inference 只接收授权窗口及必要参数。日志与任务回执不含影像正文、权重路径和凭据。新增调用身份、操作及其双语 API 契约须随实现完成正反向验证后启用。
- 本机 CPU、单机 GPU 与独立内网模型服务共用上述边界。独立内网服务须另行实现受控连接适配，不放宽现有回环限制。离线部署禁止向在线模型转发数据或自动切换档案。
