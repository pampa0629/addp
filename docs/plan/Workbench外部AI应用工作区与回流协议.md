# Workbench 外部 AI 应用工作区与回流协议

**状态：已确认总体方向，本文作为首期实施设计。**

本文定义 Workbench 如何创建空的应用工作区，向外部 AI coding 工具提供受控开发上下文，并将完成的应用工件回流为 Workbench 草稿。本文只覆盖基于 Workbench 原生 Data Application 模型的应用。任意自定义代码运行时、独立部署和应用套件另行设计。

## 一、目标与范围

首期目标是形成下面的唯一应用创作路径：

```text
Workbench 创建空架子
        ↓
生成应用工作区和开发清单
        ↓
外部 AI 工具读取能力并修改应用工件
        ↓
工件提交回 Workbench
        ↓
Workbench 校验、预览并生成草稿
        ↓
用户确认后发布
        ↓
Catalog → Asset → Portal
```

范围包括：

- Workbench 内部 AI 创建应用
- Workbench 创建外部 AI 应用工作区
- Codex、Workbuddy 等外部工具读取 ADDP 能力描述
- 应用工件的校验、回流、差异和错误诊断
- 回流工件编译为 Data Application 草稿
- 现有发布、Catalog、Asset 和 Portal 链路

首期不包括：

- 任意 Vue、React、Python 或 JavaScript 代码的服务端执行
- 用户自定义后端和独立运行时
- 应用安装、卸载、依赖解析和多应用套件
- 应用市场独立的第二套应用版本模型
- 外部 AI 自动发布或自动办理应用授权

## 二、职责边界

| Owner | 职责 | 不承担的事实 |
| --- | --- | --- |
| Copilot | 站内自然语言理解、应用方案生成和候选修改 | 不保存 Workbench 草稿，不发布应用，不替代 Workbench 校验 |
| 外部 AI 工具 | 读取工作区上下文，生成或修改应用工件，提交校验和回流 | 不读取 Workbench 私有表，不携带 Service 凭据，不绕过正式 API |
| Workbench | 工作区、应用清单、工件解析、领域校验、预览、草稿、发布和运行 | 不拥有模型 Provider、Asset 申请或 Portal 展示事实 |
| Catalog | 已发布应用的企业目录身份和治理关系 | 不保存应用运行配置，不授予运行访问权 |
| Asset | 应用资产的分类、上下架、申请、授权、评价和运营 | 不复制 Workbench 组件、参数或查询配置 |
| Portal | 面向用户的应用搜索、详情、申请、授权状态和打开入口 | 不直接修改应用草稿，不保存应用运行配置 |

Workbench 是应用语义和运行快照的唯一 owner。外部 AI 只产生候选工件，不能产生可以绕过 Workbench 领域校验的第二条保存路径。

## 三、核心概念

### 3.1 Application Authoring Workspace

Application Authoring Workspace 是 Workbench 为一次外部 AI 协作创建的受控应用开发工作区。它绑定一个 Workbench Data Application 草稿或待创建的应用身份，包含协议版本、能力范围、同步状态和过期时间。

工作区不是已发布应用，也不授予数据读取权。工作区失效后，外部工具不能继续提交工件，已经生成的草稿和已发布修订仍沿 Workbench 生命周期处理。

### 3.2 Application Blueprint

Application Blueprint 是描述应用意图和应用结构的中间对象。它可以来自 Copilot，也可以来自外部 AI 工具。Blueprint 只表达：

- 页面和布局
- 组件类型
- ServiceReference
- 组件查询配置
- 参数定义和参数绑定
- 组件联动
- 字段呈现规则
- 需要用户确认的语义缺口

Blueprint 不包含查询结果、用户 Token、Service 凭据、任意执行代码或未经验证的执行地址。

### 3.3 Application Artifact

Application Artifact 是外部工具提交给 Workbench 的版本化应用工件。它包含应用清单和可编译的应用文件。Workbench 只接受声明式的首期工件，并把它编译为 DataApplicationSnapshot。

工件必须声明：

- `artifact_schema_version`
- `application_id` 或待创建标识
- `workspace_id`
- `source_revision`
- `service_refs`
- `pages`
- `components`
- `parameters`
- `bindings`
- `declared_permissions`
- `content_hash`

`declared_permissions` 只用于说明工具期望的能力，不是授权凭据。最终权限仍由 Workbench 和 Service 在实际操作处重新裁决。

### 3.4 Application Authoring Session

Application Authoring Session 是工作区的一次短期同步会话，用于限制外部工具提交范围和检测并发冲突。它至少记录：

- 目标 Tenant 和 User
- 目标应用
- 工作区 ID
- 初始应用版本或初始内容哈希
- 当前工件哈希
- 接入方式
- 过期时间
- 最近一次校验状态

会话不保存访问令牌、刷新令牌、Service 凭据或原始数据结果。

## 四、工作区生命周期

```mermaid
stateDiagram-v2
    [*] --> scaffolded: 创建空架子
    scaffolded --> connected: 外部工具接入
    connected --> editing: 读取清单并修改工件
    editing --> validating: 提交校验
    validating --> editing: 返回诊断
    validating --> ready_for_review: 校验通过
    ready_for_review --> editing: 用户继续修改
    ready_for_review --> draft_imported: 用户确认导入
    draft_imported --> previewing: Workbench 预览
    previewing --> draft_imported: 修正草稿
    previewing --> published: 用户显式发布
    connected --> expired: 会话过期或撤销
    editing --> expired: 会话过期或撤销
    validating --> expired: 会话过期或撤销
```

创建工作区时，Workbench 先创建一个空的 Data Application 草稿或一个与草稿等价的待创建上下文。工作区不会因为外部工具提交成功而自动发布。

## 五、空架子内容

首期工作区可以以压缩包、Git 工作区或工具连接信息的形式交付。三种形式必须使用同一套清单和工件协议。

建议的声明式目录如下：

```text
addp-app/
├── app.manifest.json
├── pages/
├── components/
├── parameters/
├── bindings/
├── tests/
├── README.md
└── addp/
    ├── capability-manifest.json
    ├── service-descriptors/
    └── validation-rules.json
```

### 5.1 app.manifest.json

应用清单描述应用身份、协议版本、入口页面、允许的组件和工作区来源。清单中的 Service 引用使用稳定的 `service_type + service_id`，同时记录创建时读取的 `contract_fingerprint`。

清单不得保存：

- Service URL
- API Key
- Bearer Token
- 数据库连接信息
- 任意脚本执行入口
- 未经 Workbench 登记的外部回调地址

### 5.2 capability-manifest.json

能力清单由 Workbench 按当前用户和当前租户生成，内容包括：

- 可见的 Service Consumer Descriptor 摘要
- 可用的组件类型
- 可用的参数类型和操作符
- 可用的布局能力
- 当前协议版本
- 禁止的配置和字段
- 预览、校验和提交操作说明

能力清单是开发上下文，不等同于运行授权。工件回流和应用运行都必须重新核验当前权限和契约指纹。

## 六、外部工具接入方式

### 6.1 MCP 和 CLI

MCP 或 CLI 是首选接入方式。它们对外暴露统一的工作区操作，适配器只转换协议，不新增业务语义。

逻辑操作包括：

- `workspace.inspect`
- `workspace.capabilities.get`
- `artifact.read`
- `artifact.validate`
- `artifact.preview`
- `artifact.submit`
- `workspace.status`

外部工具可以多轮调用 `artifact.validate` 和 `artifact.submit`。每次提交都带有工作区版本和工件哈希。首期使用归一化工件的 `content_hash` 作为相同声明式工件的幂等指纹，后续可以在协议中增加显式幂等键。

### 6.2 Git 适配器

Git 适配器可以把工作区映射到一个分支。提交或合并请求触发 Workbench 拉取工件并执行相同的解析和校验。

Git 提交本身不等同于 Workbench 草稿保存。只有 Workbench 成功校验并由用户确认后，才写入 Data Application 草稿。

### 6.3 文件导入

文件导入用于低门槛试用和离线工具。导入包必须包含完整清单和内容哈希，缺少工作区绑定或协议版本时拒绝导入。

## 七、工件回流与校验

回流过程分为五步：

1. 校验工作区、Tenant、User、会话状态和过期时间。
2. 校验工件签名或内容哈希、协议版本和幂等标识。
3. 解析应用清单和组件文件，拒绝未知的执行代码和未登记字段。
4. 读取当前 Service Descriptor，核对引用、字段、参数和契约指纹。
5. 生成结构化校验结果，并在通过后生成待确认的 Data Application 草稿变更。

结构化校验结果至少区分：

- `invalid_artifact`
- `workspace_expired`
- `version_conflict`
- `service_unavailable`
- `contract_mismatch`
- `field_invalid`
- `parameter_invalid`
- `permission_missing`
- `unsupported_capability`
- `confirmation_required`
- `ready_for_review`

校验失败时保留外部工具的编辑内容，返回稳定的路径、字段、错误代码和修复建议。Workbench 不静默改写工件，也不把旧结果显示为当前结果。

## 八、草稿、预览与发布

工件校验通过后，Workbench 生成草稿差异。用户可以查看：

- 新增、删除和修改的页面
- 组件和布局变化
- Service 引用变化
- 参数和联动变化
- 契约指纹变化
- 权限缺口
- 需要用户确认的假设

用户确认导入后，Workbench 按现有 Data Application 草稿并发版本写入。首次创建或更新草稿与工作区导入标记在同一个数据库事务中完成，重复提交相同 `content_hash` 时复用已有草稿。预览继续使用当前 User Bearer 直接调用 Service，不能使用外部工具的身份代替当前用户。

发布仍然是独立操作。发布成功后沿现有链路同步 Catalog，应用资产由 Asset 管理，Portal 负责发现、申请和打开。

## 九、安全与授权

- 工作区凭据必须是短期、限范围、可撤销的工作区能力，不得成为运行 Token。
- 外部 AI 只能读取工作区允许的描述和必要的契约事实。
- 原始数据结果只通过 Workbench 受控预览返回，不能写入工件或工作区文件。
- 外部工具不能调用 Workbench 私有数据库、管理 DTO 或内部 Service URL。
- 工作区创建、工件提交、草稿导入和发布分别审计。
- 工件内容、提示词和诊断日志不得包含 Token、凭据或未授权原始数据。
- 工作区撤销后立即拒绝新的提交，已经生成的草稿不被自动删除。
- 外部工具不能默认执行发布、上下架、授权申请或权限变更。

## 十、与 Copilot 的关系

Workbench 内部 AI 和外部 AI 使用同一个 Blueprint 和工件编译契约。

Copilot 可以直接生成 Blueprint，Workbench 页面可以把 Blueprint 应用到当前草稿。外部工具则通过工作区读取能力清单、生成工件，再提交给 Workbench。

两条入口最后都必须经过同一条路径：

```text
Blueprint / Artifact
        ↓
Workbench 编译和校验
        ↓
Data Application 草稿
        ↓
预览和用户确认
        ↓
发布修订
```

Copilot 仍然只负责候选生成。保存、发布、Asset 上架和 Portal 消费不归 Copilot owner。

## 十一、实施阶段

### P0 规范冻结

- 在术语表中登记工作区、Blueprint、工件和创作会话。
- 冻结声明式应用工件的最小清单。
- 冻结校验错误代码和诊断结构。
- 明确首期支持的组件类型和 Service 类型。
- 明确工作区令牌和外部接入的授权方式。

### P1 Workbench 内部闭环

- 创建空应用和工作区。
- 生成能力清单和开发说明。
- 导出和导入声明式工件。
- 工件校验、差异展示和草稿导入。
- 复用现有预览、保存、发布和并发校验。

### P2 外部工具接入

- 提供 MCP 或 CLI 适配器。
- 支持 Codex、Workbuddy 等工具读取能力和提交工件。
- 支持多轮校验、诊断回传和幂等提交。
- Git 和文件导入作为同协议适配器。

### P3 资产集市闭环

- 已发布应用自动进入 Catalog 身份链路。
- Asset application 资产复用现有申请、授权和上下架流程。
- Portal 增加应用市场视图、详情和打开入口。
- 补充应用来源、版本、更新时间和使用说明等资产展示信息。

## 十二、验收边界

首期至少验证：

- 空工作区创建和租户隔离
- 工作区过期、撤销和重复提交
- 能力清单不包含凭据和内部地址
- 外部工件协议版本和内容哈希校验
- Service、字段、参数和契约指纹校验
- 缺少权限时拒绝导入和预览
- 版本冲突不覆盖已有草稿
- 校验失败保留外部编辑内容
- 校验通过后生成可审阅差异
- 用户确认后写入 Data Application 草稿
- 预览使用当前用户身份
- 发布后沿 Catalog、Asset、Portal 现有链路运行
- 外部来源应用与 Workbench 内部创建应用使用相同运行和授权结果

首期不把“外部 AI 生成任意代码并成功运行”计入验收。该能力需要独立的 App Runtime、构建隔离和运行安全规范。

## 十三、后续需要单独决策的事项

以下事项不阻塞首期声明式应用闭环，但在进入实现前需要分别收口：

- 工作区是由下载包、Git、MCP 还是多种方式同时支持
- 工作区能力令牌使用现有委托访问机制还是新增 Workbench 专用 Scope
- 外部工具提交是否需要签名，签名由工具、Git 平台还是 Workbench 生成
- Portal 是否首期展示 AI 来源和生成版本信息
- 是否需要长期保留 Blueprint、工件和人工确认记录
- 多个 Data Application 是否允许组成一个应用套件

这些选择不能改变 Workbench 作为应用语义和发布快照唯一 owner 的边界。
