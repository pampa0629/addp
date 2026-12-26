# ADDP Skill 规范

本文定义可被 ADDP Agent、Codex、Hermes Agent 等 Runtime 消费的平台级 Skill。Tool、交互协议和评测规范分别见 [Tool 开放规范](../spec/addp智能体Tool开放规范.md)、[交互协议规范](../spec/addp智能体交互协议规范.md) 和 [智能体评测规范](../spec/addp智能体评测规范.md)。本页只维护 Skill 的职责、目录、装配和验证规则。

## 一、定位与唯一职责

Skill 是一类可复用任务的知识与工作方法包，说明使用条件、Tool 顺序、澄清与审批时机、验证方式和反模式。Skill 不执行业务逻辑，真实操作必须经 Tool Adapter、共享 Python SDK 或 owner 模块正式 API。

Copilot 是固定场景的领域生成服务。它接收已验证上下文并返回候选结果，不加载完整任务 Skill，也不通过动态 Skill 路由递归调用自己。任务步骤、发现方法和审批顺序归根目录 skills；Tool 输入输出与资源事实归 Tool Manifest 和对应 owner；固定生成格式归 Copilot；字段、只读性、参数和资源范围由服务端确定性校验。能由代码校验的约束不复制到提示词，只有可复用的独立任务方法才形成 Skill。

## 二、唯一目录与装配

平台级 Skill 只位于仓库根目录 skills。每个 Skill 是独立目录，目录名与 SKILL.md front matter 的 name 一致，使用小写连字符命名。原 agent/backend/skills 不再作为事实源。

目录包含 workflow-analysis、data-discovery、query-generation、notebook-generation、transfer-generation 和 ontology-exploration。

SKILL.md 是唯一正文入口，包含元数据、触发边界、步骤、验证和反模式。references 只放执行某一步才需要的资料，不能复制正式规范。scripts 只做确定性规范化、校验或报告生成。assets 只放模板和静态资源，评测 fixture 归 evals/agent-scenarios。

agents/addp.yaml 只保存 Runtime 装配信息，可声明 required_skills、required_tools、max_iterations 和 platform_routed。组合只注入方法，不继承依赖 Skill 的 Tool 权限。每个 Skill 必须独立声明最小 Tool 白名单，禁止循环依赖。openai.yaml 只服务宿主展示与触发。

## 三、脚本与访问边界

Skill 脚本不得自行实现 HTTP 认证、直接访问数据库、复制 owner 规则、拼接 ResourceLocator、绕过 SDK/CLI 调用高风险接口或复制 API Client。访问 ADDP 使用共享 SDK，其他脚本使用 addp CLI。

脚本可以执行输入规范化、输出字段校验、workflow 静态检查和报告生成。任何写入或高风险操作仍由正式 Tool 和服务端审批决定。

## 四、最小元数据

SKILL.md front matter 只使用公共字段 name 和 description。name 必须全局唯一并与目录一致，description 同时说明能力和触发时机。Runtime 专用依赖写入 agents/addp.yaml，不把宿主私有工具名写进通用 front matter，风险等级属于具体 Tool 和本次操作。

示例装配字段为 name=workflow-analysis、description=设计和执行可复用的数据分析工作流、required_skills=data-discovery、required_tools=data.search/resource.ancestors.get/resource.facts.get/workflow.operators.list/workflow.validate/workflow.run/execution.get、max_iterations=8。

## 五、正文结构与执行规则

推荐正文依次说明使用条件、不使用的情况、前置检查、执行步骤、验证和反模式。

前置检查必须确认输入使用 locator、目标 Runtime 和公开算子能力。候选不唯一或坐标系、距离、单位、输出位置未确定时创建 clarification，不能猜测字段、单位或资源身份。

典型执行顺序如下。

1. 使用 data.search 发现候选。
2. 使用 resource.ancestors.get 和 resource.facts.get 确认身份、字段事实和结构。
3. 使用 workflow.operators.list 获取公开算子契约。
4. 生成定义并调用 workflow.validate。
5. 展示 DAG 和关键参数。
6. 经服务端审批后调用 workflow.run。
7. 使用 execution.get 跟踪结果。

结果优先返回短摘要、ResultRef、execution id、locator、PresentationRef 或 open_url。不得把无界表格、完整地图、大型文件或完整 A2UI 树放入模型上下文。Skill 不以角色扮演段落替代操作规则。

## 六、渐进式加载

发现阶段只读取 name、description 和位置。命中后读取 SKILL.md。执行步骤明确需要时再读取指定 reference、script 或 asset。脚本源码不必预先放入上下文，Tool 结果只返回下一步所需摘要和稳定引用。不得在 Runtime 启动时装载全部 Skill、reference 和 Tool Schema。

## 七、粒度、命名与反模式

Skill 应覆盖稳定、可复用的能力域，并且方法不依赖特定数据集或宿主 Runtime。workflow-analysis、data-discovery、data-preview、sql-analysis、knowledge-graph-exploration 和 transfer-generation 属于合理粒度。铁路占耕地分析、单项目月报、单表分析和一次 Tool 调用的薄包装应归评测场景或用户任务。

常见反模式包括硬编码空间字段名、绕过 Tool 调用 owner 私有接口、凭默认值补齐关键输入、把一次模型调用包装成 Skill、复制正式规范全文和把完整结果塞入上下文。

## 八、澄清、审批和评测

缺少会改变结果的输入时必须创建 clarification。Skill 可以说明审批时机，但不能自行把操作标为已审批，审批状态由 owner 模块服务端 Interaction 决定。

评测统一使用 evals/agent-scenarios 和 addp.agent-scenario/v1。至少检查 Skill 选择、允许的 Tool、必要澄清、稳定 locator/字段/单位、workflow 校验、服务端审批和受控输出。离线门禁使用不调用真实 LLM 的确定性轨迹；真实环境复验消费同一契约，不保存账号、Token 或私有环境 ID。

## 九、验证清单

新增或修改 Skill 至少验证：

1. front matter 可解析，name 与目录一致且全局唯一。
2. required_tools 全部存在于 Tool Manifest，required_skills 存在且无环。
3. 正文不含 Agent Framework 私有路径或工具名。
4. reference 和 script 只在需要时加载。
5. 至少有一个正向评测和一个关键反模式评测。
6. 共享 skills 变更能被 make test-agent-eval 和平台选择器发现。

个人环境 Skills 不属于仓库 CI 范围，需要单独验证。只改说明文档时不触发 Agent Runtime 门禁。

## 十、相关文档

- docs/concepts/addp术语表.md
- docs/spec/addp智能体Tool开放规范.md
- docs/spec/addp智能体交互协议规范.md
- docs/spec/addp智能体评测规范.md
- docs/spec/addp-API设计规范.md
- docs/spec/addp登录认证的统一要求.md
- common-python/CLAUDE.md
- docs/plan/ADDP智能体能力开放体系专题.md
