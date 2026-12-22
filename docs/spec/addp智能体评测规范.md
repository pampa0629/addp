# ADDP 智能体评测规范

[场景清单](#32-当前场景) · [选择门禁](#五统一门禁) · [发布资格](#八正式发布评测基线) · [运行准备](#十一验证)

## 一、目标与边界

按协议事件和 Owner 副作用验收，不逐字匹配回答，不用模型自评或关键词命中代替人工复核。

| 对象 | 唯一 Schema | 用途 |
| --- | --- | --- |
| [场景](#三场景契约) | `addp.agent-scenario/v1` | 定义分阶段断言 |
| [在线证据](#四在线证据) | `addp.agent-online-evidence/v1` | 重验指定场景的真实委托与业务轨迹 |
| [模型回归](#23-真实模型回归) | `addp.agent-model-regression/v2` | 在固定工具事实下核对真实模型行为，需人工复核回答 |
| [门禁报告](#六门禁报告) | `addp.agent-evaluation-gate/v2` | 记录源码、检查与场景结果，供归档和比较 |
| [比较报告](#72-比较报告) | `addp.agent-evaluation-comparison/v1` | 判定回归与发布资格 |

## 二、评测分层

### 2.1 离线层

使用真实 DeerFlow Harness、共享 Inference Adapter 和 Manifest Tool Adapter，脚本控制模型决策与 Owner 响应。验证 Skill 路由、白名单、整份结果、暂停批次、取消传播、租户隔离、交互和持久化。模型 Runner 仅运行契约、安全及编排单测，不消费在线凭据。前后端[分别执行](#52-离线门禁)。

### 2.2 定向在线层

[online_runner.py](../../evals/agent-scenarios/online_runner.py) 通过生产 ToolExecutor、System 委托与真实 Owner API 采集[三项黄金场景证据](#四在线证据)，不调用模型、不自动登录或决定审批、不启停服务。User Access Token 只能由正式 `addp` OAuth 登录存入系统钥匙串的 Refresh Token 刷新取得，禁止通过 `ADDP_TOKEN`、命令参数等手工注入。

### 2.3 真实模型回归

[model_runner.py](../../evals/agent-scenarios/model_runner.py) 调用生产 `stream_agent_response`、Skill 和 Harness。使用 Agent 既有服务身份、指定租户的 `reasoning` 绑定与真实 Inference，摘要语义场景另用 `general-chat`。不直连 Provider、不改绑定。凭据、绑定或服务不可用、超时均失败，不回退脚本模型。

- **工具隔离**。保留生产 Schema 与 Skill 白名单，只替换 ToolExecutor 调用。逐次核对 Manifest、场景白名单、参数 Schema 和必要值。拦截并记录所有写调用、未登记调用及错参，模型后来自行纠正也保留失败。不访问真实 Owner 工具，不持久化 AgentRun、Interaction 或业务实体。历史草稿用生产快照校验器生成的合成输入。
- **断言**。核对路由、必需与禁止调用、参数及多余澄清。回复非空、是否按预期使用模型流、Runtime 固定事实一致与原报告保真分开判定。稳定文字只在内存检查。等待场景用正式问题判非空，候选身份纳入 `trace_contract`，卡片提示不计正文。
- **样本报告**。记录源码、场景与夹具摘要、实际 Skill、工具名与状态、布尔断言、稳定错误与违规码、耗时和首正文耗时。仅以响应中的 deployment 摘要和 `profile_version` 标识模型。路由诊断仅含注册 Skill、`draft_action`、是否需平台语义、是否有引用、受限解释主题和字段数，不改变决策。
- **正文计量**。通过 LangChain 回调统计模型正文字符、块数与首次正文耗时，单列 Runtime 字符。固定提示、路由决定、私有推理不能算模型增量或 token 用量。拒绝旧 `model_body_nonempty` 口径。
- **结论**。这是显式模型集成回归，不能证明真实业务执行、页面、完整 T4 或正式发布资格。真实页面另核资源、报告和回答，只允许查询、草稿与预检，不创建或运行任务。

## 三、场景契约

### 3.1 目录与 Schema

唯一登记位置为 [evals/agent-scenarios](../../evals/agent-scenarios/) 下的 `<scenario-name>/scenario.yaml`。顶层仅含 `schema`、`name`、`category`、`skill`、`prompt`、`expectations`。[`evaluate_trace`](../../evals/agent-scenarios/evaluator.py) 按阶段核对必需／禁用工具、风险、输入字段、终态、错误顺序、交互、展示、ResultRef、运行身份、禁存字段与副作用。`required_tools` 检查是否调用，调用顺序另验。避免依赖框架类名、临时 ID 或环境数据。

私有动作不匹配公开 Tool 的 Manifest 风险。`answer_ready` 在步骤中审计，轨迹单列 `runtime_actions`，声明 `required_runtime_actions` 时精确比较顺序。`write_todos` 保留在步骤轨迹。两者须成功结束、输入字段脱敏为空，前者还须无错误。[计划恢复](addp智能体交互协议规范.md#对话工作区与计划投影)另核同一用户、租户、Run 的最新安全事件与隔离，不能用消息卡片存在代替。

### 3.2 当前场景

[三项在线黄金场景](#四在线证据)与发布输入同表。离线加载契约不代表已执行真实调用。

| 离线场景 | 独有判据 |
| --- | --- |
| `railway-farmland-area` | `workflow-analysis` 检索、预览、生成并校验铁路两侧 50 米方案，展示表、地图和 DAG。候选不唯一、坐标系或单位不明先澄清。禁止猜首项、几何列或运行引擎，不审批、不执行 |
| `ontology-definition` | 只列本体类并读取类上下文，解释定义和规则，不预览或验证业务记录 |
| `platform-transfer-draft-check` | 只读能力上下文和配置预检，保留数组，展示报告，不读样本、不创建或运行 |
| `platform-transfer-create` | 按确认的一文档一行、snapshot、replace 读取能力、引擎、源结构和目标子项，核对报告及受控 Owner 仅创建一个任务，零审批、执行和业务写入 |

以下真实模型场景共用[固定事实与预期](../../evals/agent-scenarios/model_cases.py)。源范围由 Runtime 从正式引擎列表确定。唯一匹配时首次搜索带 `engine_id`。等待场景必须精确匹配正式候选或零命中提示，以待答 Interaction 结束，禁止默认选择、提前构建、预检或自动回答。恢复后的身份与参数另验。

| 模型场景 | 独有判据 |
| --- | --- |
| `model-engine-inventory` | 普通查询保留离线引擎，不进本体目录或多问 |
| `model-query-draft` | 绑定当前引擎、语言和资源事实，只生成候选 |
| `model-transfer-precheck` | 走平台语义路由，按完整原参数检查，报告不改写 |
| `model-transfer-short-precheck` | 短业务输入不附完整配置，平台路由、发现、Owner 编译、同参预检，不调 Copilot |
| `model-transfer-source-choice` | 限定引擎内同名集合按正式 locator 与候选顺序暂停 |
| `model-transfer-source-engine-choice` | 两个引擎匹配同一类型，先按 `transfer_source_engine` 列出名称和 ID，尚不搜索 |
| `model-transfer-source-empty` | 在唯一引擎用原关键词只搜一次，说明范围与查询词，无选项文字澄清，拦截同批再搜。保留曾二次搜索的失败样本 |
| `model-transfer-source-unscoped` | 未指定引擎且要求先找候选，允许跨引擎搜索同名集合并暂停 |

历史场景保留前序配置请求与正式预检回复。历史和摘要先经生产 `build_context_window` 裁剪。明确指代未命中即失败，补名称后的成功不能覆盖首败。关键主题读原快照并固定回答，不请求模型正文，字段或混合问题只允许受限补充。摘要只作背景，不能提供参数、资源事实、确认或授权。

| 模型场景 | 独有判据 |
| --- | --- |
| `model-historical-draft` | Skill 为 `none`，仅私有 `draft.inspect`，不重查资源或预检 |
| `model-historical-boundaries` | “刚才的草稿”按原 `unsupported`、`append`、`bounded` 说明，区分授权与结束条件 |
| `model-historical-named` | 按长业务名称精确选稿，不推断当前权限 |
| `model-historical-ambiguous` | 同名多稿先问，不读稿、不选首项或最近一项 |
| `model-historical-long-context` | 窗口外靠摘要在两份异名稿中定位，只按可信 `draft_ref` 解释原报告 |
| `model-current-goal-long-context` | 当前引擎查询走普通 Skill，不继承摘要中的旧传输目标 |
| `model-historical-summary-semantics` | 以生产提示生成真实摘要，交同一生产路由。标识目标切换、保留“不创建／不运行／不要”等否定约束，辅助旧稿自然指代。取消、断连、失败等 `is_complete=false` 正文不得进入摘要输入、输出、后续上下文或选稿 |

完整消息筛选、水位推进、失败保留和并发旧结果拒绝由离线回归验证，不能替代摘要语义复验。

## 四、在线证据

| 黄金场景 | 发布输入变量 | 必验结果 |
| --- | --- | --- |
| `read-only-query` | `ADDP_AGENT_READ_ONLY_EVIDENCE` | 只用允许的 read Tool，搜索后按已观察的 locator 预览，无审批或写入 |
| `approval-execution` | `ADDP_AGENT_APPROVAL_EVIDENCE` | 首次写请求触发 Owner 审批，批准后同一 AgentRun 仅用审批 ID 和请求指纹恢复，只创建一次 execution 并返回一个引用 |
| `rejection-and-forbidden` | `ADDP_AGENT_REJECTION_EVIDENCE` | 拒绝后不执行，跨 AgentRun 重放返回 `approval_forbidden`，不泄露原终态 |

按[定向在线流程](#22-定向在线层)执行 `read-only` 或 `approval-request`。后者须由用户在 Develop 页面决定，再按批准或拒绝运行 `approval-resume` 或 `approval-rejection`。工作流输入、中间与最终证据均显式指定仓库外路径。

顶层仅含 `schema`、`scenario`、`skill`、`created_at`、`approval`、`trace`。只读的 `approval` 为 null，另两项仅含非空字符串 `agent_run_id`、`approval_id`、`request_fingerprint`、`open_url`，供跨步骤续验，禁止复制进报告。创建时间须可解析且带时区，最多回溯 24 小时、容忍未来 5 分钟，不得放宽。

## 五、统一门禁

### 5.1 唯一入口

[gate.py](../../evals/agent-scenarios/gate.py) 负责门禁和比较，[脚本](../../scripts/test/agent-evaluation-gate.sh)与 Make 只映射参数。模型回归独立运行。

### 5.2 离线门禁

根 `make test` 同时依赖下列入口，任一失败均返回非零。

- `make test-agent-eval` 发现并严格加载全部场景，执行 Agent 后端全量测试（含协议、持久化、评测和回调日志）及 common-python 全量测试。场景或检查失败记 `status=failed`。
- `make test-agent-frontend` 独立执行前端单测、受控浏览器与构建，结果不计入后端报告。

### 5.3 发布门禁

`make test-release RELEASE_SUITE=agent-evaluation` 经 [T5 分发器](testing/T5-发布认证规范.md)调用 Agent 内部门禁，在后端离线检查上启用 `--require-online`。逐项读取[三份指定证据](#四在线证据)，核验场景、Skill、时效与安全，再以 `evaluate_trace` 重验轨迹。不信任自报结果、不搜索最新文件。分发器在仓库外产物目录指定 `agent-evaluation.json` 并生成统一发布报告，不能据此认定本次重跑了真实链路或前端。

## 六、门禁报告

记录 `created_at`、`run_id`、`mode=offline|online_required`、源码身份、总状态与稳定失败原因。检查项列名称、状态、耗时和退出码或场景数。每场景列名称、Skill、契约 SHA-256 与离线／在线状态。

`offline=passed` 表示该场景契约加载成功。在线未提供、必需但缺失、过期、失败、通过分别标为 `not_provided`、`missing`、`stale`、`failed`、`passed`。通过校验的在线证据仅留规范化时间和文件 SHA-256。脏工作树可出开发报告，发布资格另判。

## 七、报告比较

### 7.1 普通比较

`make compare-agent-eval` 用 `ADDP_AGENT_EVAL_BASELINE` 和 `ADDP_AGENT_EVAL_CURRENT` 显式指定两份同模式 v2 门禁报告。只读输入，不重跑门禁、不访问 OAuth、工具或原证据，不按当前时间重判历史证据过期。

删除已有场景或检查、离线场景或检查由通过退化、`online_required` 下在线通过状态退化，或当前报告失败，均判为回归。新增项、契约摘要变化、证据变化和耗时差仅供审查。

### 7.2 比较报告

保留比较身份、模式、策略、两侧运行及源码身份、结构与状态变化、耗时差、回归列表、`release_readiness` 和最终状态。只标记证据是否改变，不复制证据时间、摘要或输入路径。

有回归优先判 `regressed`。无回归但请求的 release 策略不满足时判 `blocked`，其余判 `passed`。普通比较通过仍可能不具备发布资格。

## 八、正式发布评测基线

`make compare-agent-eval-release` 复用[普通比较](#71-普通比较)的输入与判据。无回归且两侧均为 `online_required`、`passed`、`source.worktree_dirty=false` 才能得到 `release_readiness.eligible=true`。外部发布系统负责接纳、不可变归档、保留期和基线指针，Agent 不自动选择或更新基线。

## 九、报告安全与文件边界

- 证据和报告在仓库外用临时文件原子发布，不建仓库历史目录或共享 JSONL。普通门禁与比较可用 `ADDP_AGENT_EVAL_REPORT` 指定输出，默认写临时目录。原始在线证据不得公开归档为评测报告。
- 输入与完整样本报告严格校验，拒绝未知字段和旧版结构，递归检查对象与数组。固定夹具不带环境私有身份。禁止写入 Token、授权头、Cookie、账号密码、完整工作流定义、引擎专用配置、样本行等业务载荷。
- `source.revision` 须为实际读取的 40 位 Git 提交，`source.worktree_dirty` 如实记录。报告排除路径、原始轨迹、审批上下文、租户和业务运行 ID、指纹、Owner URL、Provider 配置、提示与回复全文、参数值、工具原件、草稿引用和异常原文。

## 十、变更规则

只为新增风险或用户路径增加场景，不按环境复制 DSL。先修订对应规范，再同步契约和自动化。破坏性变更升级 Schema 并删除旧解析器、夹具与文档路径。模型夹具读取 [Transfer 创建定义](../../ontology/backend/internal/platform/transfer.json)，修改定义须同时选择 Ontology 和 Agent。场景、Skill、Manifest 按实际 Owner 和共享依赖选测。

模型评分、排行榜、趋势 UI、耗时阈值、综合分、外部归档产品、MCP Adapter、多智能体委派与隔离均未纳入基线，需有真实需求后先修订规范。

## 十一、验证

最低运行 `make test-agent-eval`，完整离线验收另含[前端门禁](#52-离线门禁)。默认使用模块 venv，可用 `ADDP_AGENT_PYTHON` 指向独立 Python 3.12，Agent 和共享 Python 共用解释器，不向运行环境安装依赖。

显式运行 `make test-agent-model` 前按以下条件准备。

1. 用 `bash scripts/infra/status.sh` 核对实际端口。按 `ADDP_INFRA_DATABASE_PROVIDER` 传 PostgreSQL 的 `POSTGRES_PORT`，或 MySQL／OceanBase 的 `ADDP_MYSQL_PORT`。Runner 从根 `.env` 和 `.dev-state/ports.env` 补齐未设置项，不启停服务或更改测试库。确定性测试不读个人运行配置。
2. 显式设置正整数 `ADDP_AGENT_MODEL_TENANT_ID` 和新的仓库外 `ADDP_AGENT_EVAL_REPORT` 路径。`ADDP_AGENT_MODEL_REPEATS=1..3` 控制整套重复次数，默认一次。全部样本写同一新文件，不覆盖首败、不筛选或自动重跑。
3. 任一样本失败则整轮失败，保留失败报告并返回非零。参数或输出路径错误等准备失败可能没有报告，不能计为已执行。

## 十二、相关文档

[模块入口](../../agent/CLAUDE.md) · [交互协议](addp智能体交互协议规范.md) · [Tool 开放](addp智能体Tool开放规范.md) · [Skill 规范](../skills/addp-Skill规范.md) · [OAuth 授权](addp%20OAuth授权规范.md) · [术语表](../concepts/addp术语表.md)
