# ADDP 账号与权限体系

更新日期：2026-09-12

状态：正式概念文档。本文定义 ADDP IAM 的稳定概念、事实归属和授权边界，不预设 Fosite、Keycloak、Casdoor、OIDC Provider、SAML 或具体策略引擎。

## 一、目标

本文为 ADDP IAM（Identity and Access Management，身份与访问管理）体系建立概念共识，覆盖：

1. 没有外部 IdP 时，ADDP 自有账号、认证和授权闭环；
2. 存在外部 IdP 时，ADDP 与企业身份体系联合；
3. 浏览器 SSO、CLI、Device Flow 和后续非浏览器登录方式；
4. 租户内细粒度角色和功能权限；
5. 多级部门、跨部门项目组和数据资源权限。

本文只回答“有哪些稳定概念、事实归谁、边界如何划分”，不回答数据库表、API、协议库或产品选型。

## 二、当前事实与后续边界

当前 ADDP 已完成 IAM 核心主路径切换：

- System 以 Principal、User、Service Principal、Tenant Membership、Role、Permission 和 Role Assignment 作为唯一 IAM 事实；
- 平台系统管理员、安全管理员和审计管理员三个 Role 替代旧全权账号，角色互斥且不存在 `super_admin` 兼容判断；
- Web、CLI、Service Principal 和外部 Agent 使用统一 opaque Token Family 与 `addp.auth_context/v1`；
- 业务模块通过共享中间件消费 System AuthContext，并继续执行 Tenant、Scope 和资源级校验；
- OAuth Scope 只能缩小能力，不能提升 Role Permission；
- Permission 由业务 owner 声明并在发布期聚合，内置 Role 使用单一 Manifest；
- Tenant 与 Department、Project Group 已分离，Platform Context 与 Tenant Context 互斥。

尚未完成的后续能力不改变上述概念：

- owner Resource Grant / Policy、Explicit Deny 和 Asset 跨服务履约已以 Workbench Data Application 形成第一条统一运行时；其他 owner 必须复用同一 ResourceAccessRule 与可恢复履约语义，不得新增软授权或中央 ACL；
- 外部 IdP 登录、账号供应、属性同步和单点退出尚未启用；
- OIDC ID Token、Discovery 和 JWKS 尚未启用。

## 三、核心决策

本体系确定以下稳定决策：

1. **ADDP 始终保留自己的内部用户身份。** 外部 IdP 负责证明“你是谁”，不能成为 ADDP 租户、权限和数据授权的直接事实源。
2. **System 是 ADDP 的唯一 IAM 权威。** 是否未来拆成独立部署不改变逻辑事实源，也不建立第二套用户、角色或会话。
3. **采用全局 User + Tenant Membership。** 同一个内部 User 可以加入多个 Tenant，但一次业务会话只能选择一个当前 Tenant；平台管理会话属于 Platform Realm，不与 Tenant 权限混用。
4. **身份、登录账号和认证方式分离。** 一个 ADDP User 可以绑定本地账号、一个或多个外部身份以及多种认证方式。
5. **认证与授权分离。** 登录成功只产生已认证主体；能否执行操作还要经过角色、权限、资源策略、上下文条件和审批判断。
6. **功能权限以 RBAC 为主，数据权限使用 RBAC + 关系/属性策略。** 不把部门名、项目名或数据路径编码进角色名称。
7. **部门和项目组是授权主体集合，不是角色。** 部门表达稳定组织归属，项目组表达跨部门协作。
8. **平台管理权不自动等于租户数据访问权。** 平台管理员默认只管理平台和 Tenant 生命周期；跨租户统计必须通过独立的聚合数据权限访问，租户业务明细只能通过显式 Tenant 授权或受审计的紧急访问获得。
9. **资源 owner 持有资源和细粒度授权事实。** System 提供身份、组织、角色和通用授权事实，不建立复制所有业务资源的中央 ACL 大表。
10. **默认拒绝，显式授权，拒绝优先。** Scope、角色和组织关系都只能在 Tenant 边界内增加候选允许，不能绕过 owner 的资源校验。

## 四、统一概念模型

### 4.1 身份域

| 概念 | 定义 | 不等同于 |
| --- | --- | --- |
| Platform Realm | ADDP 平台管理身份域，负责平台运维、安全审计和 Tenant 生命周期。 | 任意 Tenant 的业务空间。 |
| Tenant | 企业、学校、研究机构或独立业务主体的数据与权限隔离边界。 | 部门、学院、实验室或项目组。 |
| Tenant Membership | User 进入某个 Tenant 的有效成员关系。 | 登录账号本身。 |

一个 User 可以同时拥有多个有效 Tenant Membership。业务会话必须选择且只能选择一个当前 Tenant，切换 Tenant 时重新建立对应的授权上下文，不能把多个 Tenant 的 Role、Department、Project Group 或资源权限合并到同一个 AuthContext。

平台管理会话进入 Platform Realm，不设置当前 Tenant，也不通过 `tenant_id=null` 自动获得所有 Tenant 的业务权限。一个 User 可以同时具有平台角色和 Tenant Membership，但平台管理上下文与 Tenant 业务上下文必须互斥，权限来源和审计记录必须明确区分。

### 4.2 主体与账号

| 概念 | 定义 | 关键约束 |
| --- | --- | --- |
| User | ADDP 内部的自然人身份，是审计、授权和资源归属的稳定主体。 | 外部 IdP 用户必须先映射为 ADDP User。 |
| Local Account | ADDP 自己管理的登录标识和本地凭据。 | 凭据不是 User 本身。 |
| External Identity | 外部 IdP 的稳定身份，主键语义为 `issuer + subject`。 | 不以邮箱作为永久唯一身份。 |
| Service Principal | 应用、自动化任务或工作负载的非人主体。 | 不伪装成 User，不使用用户密码。 |
| OAuth Client | 请求用户授权的客户端软件；由 Platform 内置管理或由单个 Tenant 注册管理。 | 不是 User、Service Principal、Tenant 或角色；Tenant Client 只能承接其 owner Tenant 内的用户委托授权。 |
| Principal | 一次请求中正在被授权判断的主体，可以是 User 或 Service Principal。 | 不等同于客户端软件。 |

```mermaid
flowchart LR
    Person["自然人"] --> User["ADDP User"]
    Local["Local Account"] --> User
    ExternalA["External Identity A"] --> User
    ExternalB["External Identity B"] --> User
    User --> Membership["Tenant Membership"]
    Workload["Service Principal"] --> Membership
    Client["OAuth Client"] -->|"请求代表用户访问"| User
```

### 4.3 认证方式

Authentication Method 表达主体如何证明身份，可以包括：

- 本地用户名/密码；
- Passkey、OTP 或其他 MFA 因子；
- 外部 IdP 联合登录；
- 恢复码或受控账号恢复；
- CLI Authorization Code + PKCE；
- 无浏览器环境的 Device Authorization Flow；
- Service Principal 的工作负载认证。

CLI 和 Device Flow 是登录交互通道，不是新的用户体系。无论入口如何，最终都必须建立 ADDP 内部会话和 AuthContext。

OAuth Client 的管理归属不产生 Principal 或 Permission。Platform 内置 Client 由 migration 建立；Tenant 外部 Client 由当前 Tenant 管理，固定为无 Secret 的公共 Client，并使用 Authorization Code + PKCE。Tenant 外部 Client 的授权决定必须同时满足当前 User、当前 Tenant Membership、Client owner Tenant 三者一致；API Consumer Credential 和 Client Credentials 不得替代这条用户委托关系。

### 4.4 外部 IdP 与身份联合

外部 IdP 接入时，ADDP 同时承担两个逻辑角色：

1. 对外部 IdP，ADDP 是依赖方，消费外部认证结果；
2. 对 ADDP Web、CLI 和业务模块，System 仍是内部会话与授权上下文权威。

```mermaid
sequenceDiagram
    participant U as User
    participant C as ADDP Client
    participant S as System IAM
    participant I as External IdP
    participant O as Owner Module

    U->>C: 发起登录
    C->>S: ADDP 登录或 OAuth 请求
    S->>I: 外部认证
    I-->>S: issuer + subject + 受信任属性
    S->>S: 映射 ADDP User / Tenant Membership
    S-->>C: ADDP 内部会话或 OAuth Token
    C->>O: User Access Token
    O->>S: 解析 AuthContext
    S-->>O: ADDP 用户、租户和授权事实
```

边界如下：

- 外部 Access Token、ID Token 或 SAML Assertion 不直接进入业务模块；
- 外部组、部门和角色不能未经映射直接成为 ADDP 权限；
- 每个外部属性必须明确权威来源、同步方向和失效规则；
- IdP 账号停用、解绑或离职必须能够终止 ADDP 会话并撤销有效授权；
- Tenant 可以配置自己的 IdP 和映射规则，平台可以提供默认 IdP，但不能跨 Tenant 混用映射结果；
- 本地账号是否允许、是否作为应急账号，由 Tenant 安全策略决定，不能形成绕过外部 IdP 的默认后门。

### 4.5 SSO

SSO 表示用户在可信身份域完成一次认证后，可以在策略允许的 ADDP 客户端之间复用登录状态。它不表示所有客户端共享同一个 Token。

- 浏览器通过 System Browser AuthSession 获得第一方会话；
- CLI 通过浏览器中的同一 SSO 会话完成 Authorization Code + PKCE；
- 无浏览器设备通过 Device Flow 由另一个已登录终端确认；
- 每个客户端获得自己的 Token Family、client identity、audience 和 Scope；
- 退出分为当前客户端退出、当前 ADDP User 全局退出、外部 IdP 单点退出，三者必须在后续规范中分别定义；
- SSO 复用认证，不跳过 ADDP 的 Tenant、角色和资源授权。

## 五、组织模型

### 5.1 Department

Department 是 Tenant 内的稳定层级组织单元，例如学院、事业部、中心、实验室或科室。

- Department 形成单棵或多棵有向树，不允许循环；
- 一个 Department 只能属于一个 Tenant；
- User 可以有一个主部门和零到多个附加部门成员关系；
- Department Membership 可以表达负责人、成员等组织关系，但这些关系本身不是全局功能角色；
- 父部门授权是否覆盖子部门必须由策略显式声明，不做隐式继承。

### 5.2 Project Group

Project Group 是 Tenant 内面向跨部门协作的成员集合，例如科研课题组、联合项目组或专项工作组。

- 可以包含不同 Department 的 User；
- 不能包含其他 Tenant 的 User；
- 不改变 User 的主部门和组织归属；
- 可以有项目负责人、管理员、成员等组内角色；
- 第一阶段不支持项目组嵌套，避免循环和难以解释的继承；
- 创建即启用，可以关闭；关闭后相关临时授权应失效，不以计划日期控制组织授权。

### 5.3 为什么 Department 和 Project Group 必须分开

Department 回答“用户稳定属于哪里”，Project Group 回答“用户当前与谁协作”。二者生命周期、层级结构和权限继承不同，不能用一个通用 `group` 字段混在一起。

```mermaid
flowchart TB
    Tenant["Tenant"] --> DeptA["Department A"]
    Tenant --> DeptB["Department B"]
    DeptA --> DeptA1["Department A.1"]
    DeptA --> User1["User 1"]
    DeptA1 --> User2["User 2"]
    DeptB --> User3["User 3"]
    Tenant --> Project["Project Group X"]
    User1 --> Project
    User3 --> Project
```

## 六、角色与功能权限

### 6.1 Permission

Permission 是稳定、最小的功能动作，例如“查看用户”“创建工作流”“发布数据服务”。Permission 由对应 owner 模块以版本化 Manifest 定义，经唯一发布期聚合进入 System 运行时目录；不由 Tenant 任意创造新的动作语义。System 只理解 Permission 的稳定 Key、owner、Scope 和组合属性，不理解业务实现或资源 Policy。

### 6.2 Role

Role 是 Permission 的命名集合。当前体系允许：

- ADDP 内置平台角色；
- ADDP 内置 Tenant 角色；
- Tenant 基于稳定 Permission 创建自定义角色；
- owner 模块提供领域 Permission，但不各自建立用户和角色体系。

Role Assignment 只包含 Platform 或 Tenant Scope：平台角色服务平台治理，租户角色控制当前租户的功能入口与 API。Department、Project Group 及其账号成员关系继续由组织管理维护，用于组织归属与资源授权接收方，不参与角色分配。具体业务资源范围由 owner 的 Resource Grant / Policy、责任或管理委派表达，不进入 System Role Assignment。`tenant_admin` 不应继续作为同时表达身份类别和全部权限的永久字段。

### 6.3 管理角色与业务角色

管理角色和业务角色应分离：

| 层级 | 示例职责 | 默认边界 |
| --- | --- | --- |
| Platform Role | 平台配置、Tenant 生命周期、安全审计 | 不自动读取 Tenant 业务数据 |
| Tenant Administration Role（用户界面：租户组织与权限管理员） | 用户、角色、IdP、组织管理 | 当前 Tenant；不自动包含基础设施或业务权限 |
| Business Role | 数据开发、资产管理、服务发布、质量管理 | 当前 Tenant；具体对象由 owner 复核 |
| Project Group 成员关系 | 项目负责人、协调人、成员 | 当前 Project Group 的组织关系；不自动授予功能权限 |

Tenant 没有独立登录账号或租户密码。User 先通过全局账号完成认证，再选择一个由有效 Tenant Membership 提供的 Tenant Context。平台安全管理员负责创建普通 User 和凭据，平台系统管理员负责创建或初始化 Tenant 并指定首位 Tenant Administrator；两项职责不能合并到平台系统管理员。

普通 User 遗失本地密码时，平台安全管理员可以通过受控的 Local Account 密码重置能力替换其凭据。普通 User 遗失认证器或 TOTP Secret 时，平台安全管理员可以通过独立的 MFA Credential 重置能力废止旧 TOTP；该操作不返回或恢复旧 Secret，目标 User 随后必须使用现有自助登记主路径建立新 TOTP。两类重置都必须撤销该 User 的既有会话、推进授权版本并写入高风险审计，且不能用于任何有效平台角色持有人；平台三员本人维护凭据，或由另外两类管理员按特权治理矩阵批准一次性凭据恢复；不能形成合格申请／复核组合时才进入离线凭据恢复。凭据恢复不得解除暂停、改变角色或重新开放 Bootstrap。

普通用户的[用户级安全锁](../spec/addp登录认证的统一要求.md#用户级安全锁)仅由正规模式的平台安全管理员管理。租户管理员在本租户内管理成员资格，不能锁定或解锁平台身份。

### 6.4 平台三员分立

`ADDP_PLATFORM_ADMIN_MODE` 在首次准备时锁定。全新站点可选 `simple`，只建立一名 `platform.simple_administrator`，使用密码登录，不生成 TOTP。启动校验与离线恢复见[首批平台管理员 Bootstrap](../../system/docs/IAM数据模型与迁移规范.md#71-首批平台管理员-bootstrap)。

以下三员规则适用于默认 `standard` 模式。Platform Realm 采用三员分立，使用三个内置且不可修改权限集合的平台角色，不存在永久 `super_admin`。这里的三员是职责分离，不是把一个超级管理员改成三个名称不同但都可执行全部操作的账号。

| 平台角色 | 主要职责 | 明确禁止 |
| --- | --- | --- |
| Platform System Administrator（平台系统管理员） | 平台运行配置、模块与基础设施运维、Tenant 生命周期、备份恢复和可用性管理 | 直接管理普通账号和角色、修改认证安全策略、读取或删除审计记录、默认读取 Tenant 业务数据 |
| Platform Security Administrator（平台安全管理员） | User 和 External Identity 生命周期、平台角色任命流程、认证与 MFA 策略、外部 IdP、安全策略、会话撤销和权限治理 | 平台运行运维、读取 Tenant 业务数据、修改或删除审计记录、独立完成自己的提权 |
| Platform Audit Administrator（平台审计管理员） | 查询和导出不可篡改审计记录、检查三员履职和权限变更、有限复核系统管理员和安全管理员的特权变更、维护审计报表与告警 | 平台运维、直接修改账号或权限、业务操作、修改或删除原始审计记录、降低最低审计保留要求 |

强制约束如下：

- 三个角色在同一自然人维度互斥；不得通过多个 User、External Identity、临时授权或委托令牌规避互斥；
- 三员只能使用实名 User 和强 MFA，Service Principal、共享账号和 OAuth Client 不得持有三员角色；
- 一次特权会话只激活一个平台角色，不能同时混入 Tenant Role；切换职责必须重新建立短时特权会话并记录认证强度；
- 三员角色任免、身份暂停／恢复和凭据恢复按目标角色采用同一矩阵：系统管理员由安全管理员申请、审计管理员复核；安全管理员由系统管理员申请、审计管理员复核；审计管理员由安全管理员申请、系统管理员复核。申请人、复核人与目标必须为不同自然人，交接接任人也不得参与申请或复核；
- 审计管理员只获得上述特权治理请求的有限复核权，不取得普通账号、权限、安全策略或运维的直接写权限。其复核行为本身必须审计；参与复核的事项不宣称完全独立审计；
- 三员表示三类互斥职责，首次 Bootstrap 建立三名持有人；产品治理不依赖额外替补或常驻全权身份。计划交接必须在同一事务中授予接任人角色并撤销原任人角色；接任人预先完成自己的密码与 MFA 登记；
- 三员角色定义和互斥规则属于平台内置安全策略，Tenant 自定义 Role 不能复制其受限 Permission，也不能组合出等价的全权角色；
- 不保留常驻 root 或超级管理员。紧急处置使用双人批准、限定动作、限定时长、自动失效且全程审计的 Break-glass Grant；它也不能删除审计记录或静默修改三员规则；
- 审计记录应写入追加式、独立保护的存储。拥有业务数据库管理能力的主体不能同时拥有审计记录删除或覆盖能力。

最终等保定级、适用控制项和测评口径仍需由项目的定级与测评结论确认；ADDP 提供可被严格执行的职责分离能力，而不把合规简化为角色命名。

### 6.5 首期紧急会话撤销

Break-glass 是平台级应急治理能力，首期作用范围固定为一个 Tenant、一个普通 User 的一个第一方 Web Token Family。指定执行人是当前 Tenant 中具有独立应急入口资格的实名普通 User，申请人即执行人；平台系统管理员和平台安全管理员以不同 User 分别批准，申请行为不计为批准。执行人、目标及两名批准人不得互相冒用，审计管理员只读监督、不参与批准。User 按本模型代表唯一自然人，不能用同一人的多个账号规避分离。

申请自数据库创建时间起10分钟内必须完成两次批准；执行窗口为第二次批准在数据库记录的时刻起15分钟（随同事务提交生效），最多执行一次，不激活延期、不续期、不替换目标、不转交。原 Token 尚未到期也不能越过应急窗口。执行人可放弃，任一仍具备批准资格的平台系统／安全管理员可撤销未消费授权；这些操作均审计。安全判定使用每次操作时的数据库墙钟，不依赖后台清理或定时任务。

首期只撤销明确绑定的 `addp-web`、`first_party`、Tenant Context 会话及其派生授权事实，不改变密码、MFA、User／Membership 状态、角色或其他会话，不操作有效平台角色持有人、Service Principal 或 OAuth Client 会话。它不授予业务数据读取、导出、DDL、平台启停或三员治理权限，也不保证立即终止外部引擎中已经运行的任务。

批准和执行都须当前第一方身份及有效 MFA 增强认证。等待锁后和提交前重核人员资格、授权版本、Tenant／Membership、目标绑定及期限；事实变化拒绝，不自动解释或刷新旧批准。授权消费、会话撤销、派生事实失效和执行审计同事务提交。原目标已被其他操作撤销时记录明确的未执行结果，不能冒认为本次撤销；原编号原参只恢复终态回执，提交确认未知时先读回核清，禁止自动重放。

独立审计职责与独立存储保护分别验收：本功能不让审计管理员参与批准，只允许其读取全过程；追加式事务审计必须成功，否则整体回滚。独立保存、防数据库运维篡改及其部署故障策略不因本功能的数据库触发器或单元测试通过而视为完成。

## 七、数据与资源权限

### 7.1 资源授权不是功能 RBAC 的附属字段

功能 Permission 回答“能否调用某类能力”，资源授权回答“能否对这个资源执行该动作”。两者必须同时满足。

例如，拥有数据读取功能权限不意味着可以读取 Tenant 内所有 Data Item；还必须核验目标资源的权威访问规则。物理源数据规则由 System 引擎访问控制领域唯一维护，Manager、Develop 等访问模块执行同一规则；专业模型、服务或应用对象仍由各自 owner 判断，不各自创建同一张源表的 ACL。

### 7.2 可授权主体

资源授权的主体可以是：

- 单个 User；
- Department 的直接成员；
- Department 及其显式包含的子部门成员；
- Project Group；
- 具有特定 Role 的主体集合；
- Service Principal。

Project Group 获得资源权限不会把权限传播到成员所属 Department，Department 获得权限也不会自动传播到成员参与的 Project Group。

### 7.3 Owner 边界

| 事实 | Owner |
| --- | --- |
| User、Service Principal、Tenant Membership | System IAM |
| Department、Project Group、成员关系 | System IAM |
| Permission 定义 Manifest | 对应业务 owner；System 能力由 System 自身拥有 |
| Permission 运行时目录、Role、Role Assignment | System IAM |
| Token、Session、OAuth Client、AuthContext | System IAM |
| 资源身份、资源层级和资源属性 | 对应业务 owner |
| 资源 Grant、资源 Policy 和最终访问判断 | 对应业务 owner |
| 物理源数据访问规则 | System 引擎访问控制领域唯一维护；访问模块执行该权威规则，不是 System IAM 中央业务 ACL（已确认，表级贯通待实现） |
| 企业目录责任、语义关联及条目信息可见范围 | Catalog；不自动授予内容访问或授权办理资格 |
| 数据资产申请、审批和有效期 | Asset |
| 写操作业务审批 | 对应业务 owner |
| 路由、粗粒度认证和流量治理 | Gateway |

Asset 的授权记录是一种业务授权来源，不等于全平台 IAM Role。Owner 可以消费 Asset 授权事实，但最终资源访问判断仍在 Owner 边界执行。

源数据的业务责任、业务授权决定、授权办理和有效访问规则是独立事实。普通只读共享允许具备两方面资格的同一账号确认并办理，但不是责任自动赋权，也不隐含允许申请人自批。责任移交使旧责任人失去新确认资格，不一律撤销既有有效 Grant；身份、成员、期限、撤销和 Deny 仍独立生效。接入阶段、Catalog 不可用及决定核验的唯一目标规则见 [授权上下文规范 5.5](../spec/addp授权上下文规范.md#55-目录责任业务授权决定与源数据授权)；该职责扩展尚不表示所有模块已经具备细粒度源数据权限。

### 7.4 统一判定原则

```text
Allow = Principal 有效
  ∩ Tenant Membership 有效
  ∩ Tenant 有效
  ∩ Token audience / scope 允许
  ∩ Role Permission 允许
  ∩ Owner Resource Grant / Policy 允许
  ∩ 上下文条件允许
  ∩ 必要审批已完成
  ∩ 不存在显式 Deny
```

规则：

- 默认拒绝；
- Tenant 边界优先于所有 Allow；
- 显式 Deny 优先于 Allow；
- 多个 Allow 可以合并，但不能突破 Token Scope；
- 时间、项目状态、数据密级、网络位置等可以成为条件；
- 临时授权必须有明确有效期和撤销事实；
- SuperAdmin、TenantAdmin、Department Owner 等称谓都不能绕过 owner 资源权限。

### 7.5 跨租户全局统计

平台治理确实需要全局统计，例如 Tenant 数量、活跃用户趋势、任务成功率、容量使用和安全风险概况。该需求合理，但“查看全局统计”必须建模为独立的数据产品和只读 Permission，不能解释为平台管理员可以读取全部 Tenant 明细后自行汇总。

全局统计区分三类访问：

| 统计层级 | 示例 | 授权方式 |
| --- | --- | --- |
| 平台汇总 | Tenant 总数、总任务量、整体容量和可用性 | `platform.statistics.summary.read` |
| Tenant 维度聚合 | 各 Tenant 容量、活跃度、任务成功率 | `platform.statistics.tenant_breakdown.read`，按指标目录显式开放 |
| Tenant 业务明细 | 用户记录、数据内容、任务参数、SQL、文件名和逐条审计详情 | 不属于全局统计；必须进入对应 Tenant 上下文取得业务授权，或使用 Break-glass Grant |

实现边界在概念上确定为：

- 每个 owner 模块定义自己可以对外发布的指标及聚合口径，统计服务只消费受控指标，不获得任意查询 owner 业务表的全权凭据；
- 指标目录必须声明 owner、统计口径、允许维度、敏感级别、刷新周期、保留期和最小聚合粒度；涉及小样本、个人或敏感资源时应隐藏、合并或拒绝返回；
- 平台统计使用专门的只读投影或汇总表。缓存、导出和 API 都执行同一权限与脱敏规则，不保留绕过策略的查询入口；
- `Platform Statistics Viewer` 是独立的平台只读角色，可以按部署策略授予平台系统管理员或独立运营人员，但不自动包含在任一三员角色中；
- 系统运行统计、安全统计和审计统计分别遵循系统管理员、安全管理员、审计管理员的职责边界；跨租户业务统计必须额外获得相应 Statistics Permission；
- Tenant 维度查询、筛选和导出必须记录访问审计；任何从聚合统计下钻到业务明细的操作都重新执行 Tenant Membership、Role 和 owner 资源授权判断；
- Statistics Permission 只允许读取已发布统计结果，不授予 `tenant.data.read`，也不能作为 API 批量枚举 Tenant 业务资源的依据。

## 八、AuthContext 定位

AuthContext 是一次请求的权威主体投影，不应膨胀为“当前用户能访问的全部资源列表”。它表达：

- Principal 类型和稳定 ID；
- User、Tenant 和 Tenant Membership 状态；
- 当前登录方式、客户端、audience 和 Scope；
- 平台及 Tenant 级 Role Assignment 的必要投影；
- Department / Project Group 成员关系的版本或引用；
- MFA、认证时间等必要上下文；
- 委托身份和审计绑定。

资源级 Grant 不批量塞入 Token 或 AuthContext。Owner 使用 AuthContext 中的主体事实，结合自身资源和策略完成判断。高频身份事实可以缓存，但版本变化、成员撤销和角色调整必须能使缓存失效。

## 九、身份和权限生命周期

### 9.1 账号供应

ADDP 应支持两类来源，但最终生成同一种内部 User：

- 本地管理员创建或邀请；
- 外部 IdP 首次登录即时供应，或通过目录同步预先供应。

是否允许即时供应、默认进入哪个 Tenant/Department、是否自动分配 Role，必须由 Tenant 策略决定。

### 9.2 属性权威

每个身份属性必须明确权威来源：

- 本地管理；
- 外部 IdP；
- 外部目录同步；
- 用户自助维护。

同一属性不能同时由多个来源无规则覆盖。外部组和属性只能通过显式映射形成 ADDP Department、Project Group 或 Role Assignment。

### 9.3 停用与离职

User、Tenant Membership、External Identity 或 Project Group Membership 被停用时，应触发：

- 新请求立即拒绝；
- 现有会话和 Token Family 撤销；
- AuthContext 缓存失效；
- 临时资源授权和委托令牌失效；
- 资源所有权按 owner 规则转移或冻结；
- 完整审计记录。

## 十、安全与治理原则

- 高权限角色必须强制 MFA，并按职责使用双人审批或职责分离；
- 平台管理员查看已发布的跨租户聚合指标需要独立 Statistics Permission；访问 Tenant 业务明细必须进入显式授权的 Tenant 上下文，或者使用限时、可审计的 Break-glass Grant；
- Role、Permission、组织成员、IdP 映射和资源 Grant 的变更必须审计；
- 授权拒绝保留稳定原因和 Request ID，但不泄露其他 Tenant 或敏感资源存在性；
- 外部 IdP 不可用时的降级策略必须显式，不能静默回退到弱认证；
- 删除 User 不应破坏历史审计，业务资源归属需走 owner 生命周期规则；
- 所有权限计算必须可解释：能够回答主体、动作、资源、允许来源、拒绝原因和策略版本。

## 十一、模块边界

```mermaid
flowchart LR
    IdP["External IdP"] --> System["System IAM"]
    Local["Local Authentication"] --> System
    System --> Context["AuthContext / Authorization Facts"]
    Context --> Gateway["Gateway"]
    Context --> Owner["Owner Modules"]
    Asset["Asset Applications / Grants"] --> Owner
    Owner --> Decision["Resource Decision"]

    System -. "不复制资源事实" .-> Owner
    Gateway -. "不成为权限事实源" .-> Decision
    IdP -. "外部 Token 不直达" .-> Owner
```

System IAM 负责统一身份和通用授权事实，但不承载所有业务资源 ACL。Gateway 负责流量入口和粗粒度策略，但不根据 URL 自行推断数据权限。Owner 模块是资源访问的最终执行点。

## 十二、已删除的旧概念

以下概念已从当前 IAM 主路径删除，不构成兼容契约：

| 旧概念 | 当前唯一解释 |
| --- | --- |
| `users.user_type=super_admin` | 互斥 Platform Role Assignment，不存在全权角色。 |
| `users.user_type=tenant_admin` | Tenant 管理 Role Assignment。 |
| `users.user_type=user` | User 只是自然人身份，能力来自 Role Permission。 |
| `users.tenant_id` | 独立 Tenant Membership；会话只选择一个当前 Tenant。 |
| JWT 用户令牌 | System 签发并解析随机 opaque Token。 |
| `/users/me` 验证令牌 | 唯一验证接口为 `/api/v1/system/auth/context`。 |

任何新实现不得恢复旧字段、旧 helper、旧路由或双轨判断。

## 十三、已确认的概念决策

1. **User 与 Tenant 的关系**：采用全局 User + Tenant Membership；一次业务会话只选择一个当前 Tenant，平台管理会话与 Tenant 业务会话互斥。
2. **正规模式平台最高管理权限**：以平台系统管理员、平台安全管理员和平台审计管理员三员分立替代永久 `super_admin`，角色互斥且不存在全权合并角色。
3. **平台管理员的数据权限**：默认无 Tenant 业务数据权限；聚合统计通过独立 Statistics Permission 访问，业务明细只能通过显式 Tenant 授权或 Break-glass Grant 访问。
4. **Department 成员关系**：一个主部门、多个附加部门，父子部门授权默认不继承，策略可显式包含子部门。
5. **Project Group 边界**：严格限制在单 Tenant，第一阶段不支持嵌套。
6. **Tenant 自定义角色**：允许基于 ADDP 稳定 Permission 组合自定义 Role，但不允许创造任意 Permission 字符串。
7. **Permission 所有权**：业务 Permission 由对应 owner 模块定义，通过唯一发布期聚合生成 System 运行时目录；System 不拥有业务实现语义，模块也不在启动时动态注册 Permission。
8. **资源显式 Deny**：支持并优先于 Allow，用于密级数据和例外隔离。
9. **外部身份供应**：同时保留管理员预配和策略控制的即时供应，不默认开启即时供应。
10. **Service Principal**：纳入同一 IAM 主体模型，但与 User、OAuth Client、API Consumer 严格分离；API Consumer 不属于 Principal 体系，只表达对已发布数据面 API 的外部机器调用方。

## 十四、规范与后续专题

已实现能力以以下正式文档为准：

- `docs/spec/addp授权上下文规范.md`；
- `docs/spec/addp权限与角色发布规范.md`；
- `docs/spec/addp OAuth授权规范.md`；
- `system/docs/IAM数据模型与迁移规范.md`；
- `system/docs/OAuth与Fosite实现说明.md`。

Owner Resource Grant / Policy 与 Asset 衔接的稳定边界已并入 `docs/spec/addp企业资源目录实现规范.md` 以及各 owner 规范。待实施的协议和身份联合见 [IAM 后续设计](../plan/ADDP%20IAM协议与身份联合后续设计.md)。实现后将稳定结论回写正式文档。
