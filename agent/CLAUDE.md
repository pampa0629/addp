# Agent 模块

## 模块概述

Agent 是 ADDP 的自然语言入口，负责会话、路由、澄清、运行审计和结果展示。后端用 Python 3.12、FastAPI 和进程内 DeerFlow Harness，前端用 Vue 3 与 Element Plus。业务模块（Owner）持有业务结果、授权与审批，Copilot 负责结构化生成。

- 修改运行逻辑先看[模块设计共识](docs/agent模块设计共识.md)和[请求时序](docs/当前实现的时序图分析.md)。
- 修改接口或组件先看[交互协议](../docs/spec/addp智能体交互协议规范.md)和 [Tool 开放规范](../docs/spec/addp智能体Tool开放规范.md)。
- 验证与排查见[门禁选择](#验证入口)、[已验范围](#当前状态2026-11-08)和[待补验项](#本会话后续范围)。

## 目录结构

| 入口 | 修改范围 |
| --- | --- |
| [main.py](backend/main.py)、[config.py](backend/config.py)、[database.py](backend/database.py) | 启动、配置与数据库校验，依赖见 [requirements.txt](backend/requirements.txt) |
| [api](backend/api/)、[middleware](backend/middleware/)、[protocol](backend/protocol/) | FastAPI、认证、AG-UI 与 A2UI 适配 |
| [agents](backend/agents/)、[graph/factory.py](backend/graph/factory.py)、[tools](backend/tools/) | 路由、条件与参数绑定、Harness 装配、Tool Adapter |
| [services](backend/services/)、[models](backend/models/) | 会话、消息、AgentRun、Interaction、历史与持久化 |
| [frontend/src](frontend/src/) | `views` 页面，`agent` 协议消费，`store` 身份，`api` 请求，`router` 公开路由 |

## 快速启动

仓库根目录用 `bash scripts/dev/start.sh -agent` 启动，获准重启时用 `bash scripts/dev/restart.sh -agent`。范围与依赖准备见[开发脚本](../scripts/dev/README.md)。若开发环境仍有 LangChain 0.3，先按标准入口停受影响服务，将 Agent、Copilot 的旧 venv 移到仓库外备份，再按完整依赖重建，禁止原地只升级 Core。文档变更无需启停。

## 配置项

根环境配置提供独立的 `AGENT_SERVICE_CLIENT_SECRET`，通过 System Runtime Descriptor 发现 Inference。`AGENT_BACKEND_PORT` 和 `AGENT_FE_PORT` 的开发首选值为 8190、5186，实际端口查启动输出与 `.dev-state/ports.env`，公开入口按[端口规范](../docs/spec/addp端口分配.md)及部署配置确定。

## API 接口

`GET /health/live` 检查进程，`GET /health/ready` 检查模块就绪。下表省略 `/api/v1/agent`，参数和响应以 [OpenAPI](backend/openapi.json) 为准。

| 方法与相对路径 | 用途 | 所需权限 |
| --- | --- | --- |
| GET `/skills`、`/sessions`、`/sessions/:id` | Skill 目录、会话分页和详情 | `agent.session.read` |
| GET `/sessions/:id/messages`、`/sessions/:id/workspace`、`/sessions/:id/message-index` | 按游标或 `anchor_message_id` 读正文，读全会话目标与待答身份，续读轻量索引 | `agent.session.read` |
| POST `/sessions` | 创建会话 | `agent.session.create` |
| PATCH、DELETE `/sessions/:id` | 重命名、置顶、归档、恢复或删除，JSON 请求体带 `version` | 分别为 `agent.session.update`、`agent.session.delete` |
| POST `/chat` | 新目标或 Interaction resume，使用同一 AG-UI 流 | 同时要求 `agent.run.create` 和 `agent.run.execute` |
| GET `/sessions/:id/runs`、`/runs/:id`、`/runs/:id/events?after=:sequence` | 运行分页、详情与步骤、安全事件回放 | `agent.run.read` |
| POST `/runs/:id/cancel`、`/runs/:id/retry` | 取消或显式重试已有运行 | 分别为 `agent.run.cancel`、`agent.run.execute` |
| GET、PUT `/settings/inference-bindings/:scenario_code` | 按平台或租户上下文读取、更新场景绑定 | 分别为 `agent.configuration.read`、`agent.configuration.update` |

## IAM Permission 所有权

Agent 独占 [authorization/permissions.yaml](authorization/permissions.yaml) 中的 `agent.session.*`、`agent.run.*` 和 `agent.configuration.*`。`common/authorization` 在构建发布期聚合，Module Registry 注册与心跳只报告可用性。各项均为 `delegable=false`。会话和运行还须匹配当前 `user_id + tenant_id`，角色 Allow 不替代归属检查。调用业务 Tool 另按[访问身份](docs/agent模块设计共识.md#六认证)校验。

## 数据库 Schema

平台部署调用 Agent 的 [`python -m prepare_database`](backend/prepare_database.py)，分别使用 [PostgreSQL](backend/migrations/) 和 [MySQL](backend/migrations_mysql/) 连续版本 SQL。Agent 自管 `schema_migrations` 与 `startup_schema_revision`，System 不代建。部署逐项校验已应用的版本、文件名和 SHA-256，再执行增量。普通启动只读核对版本及完整历史，缺号、漂移、版本不符均阻断启动。

[迁移实现](backend/services/schema.py)经[平台准备入口](../common-python/addp_common/infra/schema.py)串行执行。PostgreSQL 使用事务级 advisory lock，事务失败时 DDL 与登记一起回滚。MySQL 使用连接级锁，DDL 可隐式提交，基线每份 SQL 仅含一条可重放建表语句，全部成功后才一起登记历史和完成版本。业务表见[持久状态](docs/agent模块设计共识.md#三持久状态)。

## 前端公开路由

模块内 `/`、`/sessions/:session_id` 对应 Console `/agent`、`/agent/sessions/:session_id`。首页固定展示能力目录，模块内不接收旧 `/agent` 前缀。选择或新建会话用 `push`，删除当前会话用 `replace` 返回首页。按 path 独立取详情，不依赖列表分页、搜索或排序。无效或无权 ID 保留错误，不自动选首条。

## 工作区交互

[会话组织与计划](docs/agent模块设计共识.md#对话工作区三批实施契约)规定归档与接纳顺序，[操作与草稿移交](docs/agent模块设计共识.md#工作区体验增强三批实施)规定偏好和跨页面传递。长会话按[消息窗口与索引](../docs/spec/addp智能体交互协议规范.md#52-长会话消息读取与索引)读取，查找和导出只覆盖已加载文字，全会话待答与成果定位独立于该窗口。

## 协议约束

- `POST /api/v1/agent/chat` 接收 `RunAgentInput`，以 `text/event-stream` 返回 AG-UI，Activity 承载 A2UI `addp.catalog/v1`。组件准入见[Catalog](../docs/spec/addp智能体交互协议规范.md#72-当前组件)，不保留私有流前缀。
- 恢复和回放沿用同一 AgentRun。分别遵循[文字回答澄清](../docs/spec/addp智能体交互协议规范.md#51-用文字回答当前澄清)、[安全持久化与回放](../docs/spec/addp智能体交互协议规范.md#42-安全持久化与回放)和[取消与重试](../docs/spec/addp智能体交互协议规范.md#43-取消与重试)。取消 Agent 不撤销 Owner 执行。
- Transfer [参数来源与确认](docs/agent模块设计共识.md#transfer-参数来源职责)区分草稿、预检、创建和运行。检查或创建成功均不授予执行权限。

## 共享能力

平台 [Skill](../docs/skills/addp-Skill规范.md) 只从仓库根 `skills/` 加载。业务调用经 [ToolExecutor](../docs/spec/addp智能体Tool开放规范.md#41-toolexecutor) 与共享 Python 客户端，前端复用[共享认证、Renderer 和领域组件](docs/agent模块设计共识.md#四前端边界)。不引入私有 SDK、Token 解析器或第二套执行循环。

## 日志

开发日志见 `logs/agent-backend.log`、`logs/agent-backend-stderr.log`、`logs/agent-frontend.log`。模型和工具只记类型、数量、字节数、工具名、参数键、错误类别及实际返回的 token 用量。提示词、模型正文、参数值和结果正文禁止入日志，不提供全文开关。

## 验证入口

场景统一放在 [evals/agent-scenarios](../evals/agent-scenarios/)。协议版本、报告字段和回归判定见[评测规范](../docs/spec/addp智能体评测规范.md)。涉及 Transfer 冻结来源时须逐项审查、向前修订并执行 `make test-platform-review`，不得改写已发布记录。

| 要验证的行为 | 标准入口与边界 |
| --- | --- |
| 模块、后端与前端 | `make test-module MODULE=agent` 检查模块。[离线门禁](../docs/spec/addp智能体评测规范.md#52-离线门禁)分开运行 `make test-agent-eval`（脚本决策、真实 Harness、受控 Owner 及共享 Python 测试）和 `make test-agent-frontend`（单测、独立端口 Chromium、构建）。受控 HTTP/SSE 不复用个人登录态，CI 留失败证据 |
| 存储 | `make test-agent-postgres` 覆盖升级、版本冲突、租户隔离、连接失效及摘要水位，退出回滚测试事务。`make test-agent-platform-database` 用独占 PG/MySQL 验证部署、启动与读写 |
| 模型与真实委托 | [`make test-agent-model`](../docs/spec/addp智能体评测规范.md#23-真实模型回归)须显式运行，使用生产 Inference、受控工具事实并阻断写操作，默认 CI 只测 Runner。[定向在线](../docs/spec/addp智能体评测规范.md#22-定向在线层)用 `online_runner.py` 验证真实委托与 Owner，不调 LLM。经正式 OAuth 登录和系统钥匙串刷新，禁止注入 Token，审批由用户在 Develop 决定 |
| 发布与比较 | [`make test-release RELEASE_SUITE=agent-evaluation`](../docs/spec/addp智能体评测规范.md#53-发布门禁)要求仓库外只读、批准和拒绝三份在线证据。`make compare-agent-eval` 只读比较，`make compare-agent-eval-release` 另验[正式基线资格](../docs/spec/addp智能体评测规范.md#八正式发布评测基线)。工作流输入、证据、报告和归档留在仓库外 |

<a id="当前状态2026-11-08"></a>

## 当前实现边界

[路由测试](backend/tests/test_platform_routing.py)使用脚本模型，[启动恢复测试](backend/tests/test_runs.py)使用受控运行记录，[Transfer 审批测试](backend/tests/test_transfer_run_runtime.py)配合浏览器夹具验证决定、停留原页和刷新恢复，尚不能证明真实身份、Worker 或业务数据链路。前端回归还应覆盖归档禁用、输入法与快捷键、偏好隔离、失败保留输入、文字导出和草稿移交不重放。

下表只认定所列版本、身份与步骤。真实页面、模型、受控回归和 CI 分开计，均不能据此认定 Hosted T4 或实际写入成功。

<a id="2026-11-04-历史验收"></a>
<a id="2026-11-06-单引擎验收与连接池-ci"></a>

### 会话与可见性证据

| 范围 | 核实结果与限制 |
| --- | --- |
| 会话 55 | 本机实测自然指代、`bounded` 与授权的区分、混合字段解释、取消后部分正文及刷新保留。不能外推到所有模型措辞 |
| 修订 60，MongoDB → PostgreSQL | 搜索夹具从 `items` 修正为 `results` 后真实模型受控事实 8/8。独立 Owner 核验 Outdoor.Persons 共 16 项映射，5 个原 `TEXT[]` 反例默认映射 JSON，`unsupported` 为零仍是 `unknown`。Agent eval 和 Transfer T1 通过，公共 T0 OpenSSL 失败未解决 |
| 会话 62 | 真实模型、API 与 Owner 先由用户从 4 个候选中确认源，再构建并同参预检 16 项。新 Run 仅保留 `_id`、`groups`，源、目标、粒度与策略不变。自然指代旧稿只调 `draft.inspect`。服务端消息、回放和原稿一致，截图及独立浏览器刷新分别核准旧 16／新 2 卡片和 `unknown`。未创建、运行、读样本或扫描 |
| 修订 61 | Tenant 返回 create 61、start 7、get 5。首轮 503，重启后第二场景同 Run 确认、取证、构建及同参预检，两次 Context 与 checkpoint 修订、摘要相同。30 项核对通过，页面刷新见新两字段卡片、`unknown` 和 12 个已结束步骤，业务与 Grant 原件未变。503 根因及长期稳定性未证实 |
| 修订 64，会话 66 | 仅指定 MongoDB 类型，限定到引擎 11，用户从 4 个集合中确认，原 Run 同参预检 `unknown`。仅验单引擎 |
| PostgreSQL | `34f05edc4` 的 PG 15 集成、离线评测与平台一致性通过。仅证明事务前可换掉失效空闲连接 |

<a id="2026-11-06-普通账号集合可见性补验"></a>

**普通账号**　`0bf30113a` 下 Manager 查原反例返回零条，授权 GeoTIFF 仍命中。44 批串行裁决主要耗时在 Meta 事实读取，客户端与服务端差值不能直接归因于网络。专项通过，整轮 CI 取消。普通账号缺 `ontology.semantic.read`、`system.engine.read`，未进入 Agent Run。

<a id="2026-11-07-长会话历史读取本地门禁"></a>

**长会话**　`3a3ced423` 的 Console Job `128433137639` 暴露全量消息和导航问题。来源与预算修正后，模块仍停在公共 T0 的三个 MySQL 夹具断言。独立离线评测、146 项单测、45 项受控浏览器、构建、PG 和 Ontology 专项通过。详见[原始会话、首败与门禁](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/agent/CLAUDE.md#L38-L118)。

<a id="历史实施记录原参数创建修订-21"></a>

### 原参数创建与同批调度

| 问题 | 结论与证据 |
| --- | --- |
| 原稿保真 | 修订 18／19 的会话 29／30 仅预检与解释，16 项映射、`unknown`、35 条诊断，卡片与回放一致。模型仍重复说明并误称 `career.topn` 为顶层数组。修订 20 会话 31 已用单次预检固定收尾，Vite `read EIO` 后刷新 500，重启仅补验原页恢复。另发创建请求改写名称、描述并补 `batch_size=500`，又混淆任务名与目标表名。未确认，零定义 |
| 重复确认 | 修订 21 `1c07a4282`，会话 32 四次创建预检均与原稿相同，前两次因缺源和目标父节点事实拒绝复核，补齐后获确认。模型重复提交同身份复核，`prepare_review` 清空确认，未调用创建，目标零定义。无依据归因于 Provider。Console 的 Pinia 空白仍未定位 |
| 确认后推进 | 修订 36 `68c687a49`、冻结 `b9e326955`。受控链路验证确认后零模型调用、变更重审、失败与取消。离线、前端 69 项单测及 9 项浏览器、构建、Ontology 与 PG/FalkorDB 专项通过，测试 Schema 和专属图容器、网络、卷清理通过。修订断言修正后整套仍停在两项 Common PG 夹具，未实测创建 |
| 同批乱序 | `68ab3c56d` 的 Linux Job `123280566027` 遇 `invalid_owner_response` 后仍枚举资源。倒序到达复现五类错误，修订 37 `01435b155` 改为等待前序完成。离线及来源审查通过，未据此认定自然 CI 复验 |
| 独立门禁 | 修订 21 混入未提交源码的间接依赖导致 `38379543401` 的 `tidy -diff` 失败，`65de8a829` 后 Platform `38393346356`、Release/T2 `38393346397` 通过。前端 69 项单测、7 项浏览器及构建、离线、来源、依赖、PG/FalkorDB 专项通过。另有 Meta 权限常量缺失后 Swagger 过期、Spark 夹具 15 秒超时、T2 配置缺失阻断，不能合计为整套通过 |

[原始创建与调度记录](https://github.com/pampa0629/addp/blob/095cbe64fe8eeccb4980c45b7e4d7eafb327e5ab/agent/CLAUDE.md#L87-L121)保留逐轮证据位置。

<a id="本会话后续范围"></a>

### 待补验与延期项

1. 按[已验范围](#当前状态2026-11-08)补真实只读长会话的续读、刷新、旧引用定位、全局待答、流式去重、取消与迟到响应隔离。隔离硬退出另验[遗留运行处置](docs/agent模块设计共识.md#进程内执行内核)，包括部分正文、等待状态和禁止自动重试。
2. 历史 11 场景各三轮 33/33 仅覆盖固定事实。按[现行场景](../docs/spec/addp智能体评测规范.md#32-当前场景)复核报告，补真实 `general-chat` 摘要交给 `reasoning` 后的目标切换、否定约束、取消正文排除与旧稿自然指代。
3. 用已有读取权的普通身份验证真实委托、候选确认与同 Run 恢复，多引擎另验。不扩大权限。Task 55 的原始拒绝码仍缺现场证据，不重放旧审批。
4. `GraphView`、趋势展示与阈值、自动归档、MCP Adapter 和多智能体委派按[延期条件](../docs/plan/ADDP智能体能力开放体系专题.md#二延期事项与启动条件)决定是否启用。

## 相关文档

[设计共识与依赖](docs/agent模块设计共识.md#七相关文档) · [OAuth 授权](../docs/spec/addp%20OAuth授权规范.md) · [智能体能力开放后续事项](../docs/plan/ADDP智能体能力开放体系专题.md)
