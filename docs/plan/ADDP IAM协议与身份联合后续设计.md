# ADDP IAM 协议与身份联合后续设计

两个设计源于 2026-08-01。OIDC 启用由 ADDP 向受控 Client 签发身份断言。外部 IdP 接入由 System 核验外部身份并建立 ADDP 自有会话。两条链路分别确认准入、Claims、会话与退出，业务 API 统一使用 ADDP 自有令牌及 AuthContext。

- [OIDC 启用](#addp-iam-oidc-启用设计)
- [外部 IdP 与账号供应](#addp-iam-外部-idp-与账号供应设计)

完成并验收后把稳定规则写回对应正式规范，移除已完成条目。

## ADDP IAM OIDC 启用设计

当前 OpenID Handler、`openid` Scope、ID Token、Discovery 和 JWKS 均未启用。[当前协议能力](../../system/docs/OAuth与Fosite实现说明.md#二当前协议能力)

### 一、目标

面向受控 OIDC Client 提供签名身份断言。ADDP API 继续沿用 `addp_at_` opaque Access Token 和唯一 AuthContext，业务模块拒绝 ID Token 和外部 IdP Token 作为 Bearer。[OAuth 令牌契约](../spec/addp%20OAuth授权规范.md#11-协议引擎实现约束)

### 二、实施前决策门

| 主题 | 启用前确认 |
| --- | --- |
| 发行与身份 | 稳定 issuer、反向代理与开发／生产边界。Subject 生成及跨 Client 关联。 |
| Claims | 最小字段、来源、版本与隐私。明确 `acr`、`amr`、`auth_time`、`nonce`、`azp` 和 audience。 |
| 签名与发现 | 算法、Key Provider、私钥存储、轮换窗口、Discovery／JWKS 缓存和旧公钥验证期限。 |
| 客户端与会话 | 注册、redirect URI、JWKS／JWKS URI 及权限。分别定义 Code、Refresh、Device Flow 的 ID Token 行为，以及 RP-Initiated Logout、Browser Session 和外部 IdP 会话边界。 |
| 交付 | Swagger、配置、审计与安全事件。 |

### 三、唯一技术路径

拟在现有 Fosite Provider 注册 OpenID Connect Factory，复用 PostgreSQL Storage Adapter 和 Token Family。`system.oauth_oidc_sessions` 只保存协议重建所需状态。Claims 取自 System IAM，签名私钥由 System Key Provider 提供。[Provider 与 Storage 说明](../../system/docs/OAuth与Fosite实现说明.md)

### 四、禁止事项

- 生产签名密钥须经过 issuer 和生命周期设计，禁止临时密钥或每次启动随机生成。私钥不得写入 Session、数据库普通字段或环境日志。
- 禁止 Client 自报 Claims 或按邮箱推导 Subject。身份、授权和协议状态沿现有统一模型，禁止另建 Principal、Tenant、Role、AuthContext 或 Client／grant 专用状态机。
- 注册 Handler 前保持 `openid`、Discovery 与 JWKS 关闭。

### 五、验收

核验签名、密钥轮换、旧公钥窗口与 Discovery／JWKS，逐流验证 ID Token 和 Claims，核退出、错误、审计脱敏及 AuthContext 隔离。完成后回写[OAuth 授权规范](../spec/addp%20OAuth授权规范.md)及 Provider／Storage 实现说明。

## ADDP IAM 外部 IdP 与账号供应设计

IAM 已有联合身份表，外部 IdP 登录、账号供应、属性同步和单点退出尚未启用。

### 一、稳定边界

System 负责将外部认证结果映射为 ADDP User 及当前 Tenant Membership，再签发 ADDP 自有会话的 opaque Token Family。外部身份按 `issuer + subject` 绑定，授权及 Platform／Tenant 上下文沿现有 IAM 规则。[外部 IdP 与身份联合](../concepts/addp账号与权限体系图.md#44-外部-idp-与身份联合) · [认证唯一主路径](../spec/addp登录认证的统一要求.md#一认证事实与唯一主路径)

### 二、待确认范围

| 主题 | 待确认内容 |
| --- | --- |
| IdP 与租户连接 | Provider 配置、密钥和元数据更新，以及连接启停、域限制与认证策略。 |
| 供应与绑定 | 何时采用管理员预配或受控即时供应。即时供应默认关闭，同一连接按显式策略选择。明确绑定、冲突、换绑与恢复，以及首次登录的默认 Role。 |
| 属性与撤权 | 姓名、邮箱、部门的权威来源、映射版本及变化处理。明确离职、禁用、Membership 回收和会话撤销。 |
| 认证与退出 | 定义外部认证强度与 MFA、AAL、step-up 的映射。分别明确单点登录、当前 ADDP Client 退出、ADDP 全局退出和外部 IdP 单点退出。第一方浏览器继续沿[现行主动退出](../spec/addp登录认证的统一要求.md#68-主动退出)。 |
| 运维 | 确认安全审计、防重放、错误语义和管理控制台。 |

### 三、数据模型基础

迁移已建 `system.identity_providers`、`system.tenant_idp_connections` 和 `system.external_identities`。实施前对照最终协议和属性映射逐字段复核，变更采用向前迁移，禁止回改既有 migration 或保留兼容读取。[IAM 数据模型与迁移规范](../../system/docs/IAM数据模型与迁移规范.md)

### 四、事务要求

先在事务外完成协议验证。随后锁定外部身份稳定键，在短事务内核验当前 Tenant Connection 和供应策略，解析或创建唯一 User，创建或更新 Membership，处理授权版本、既有 Token Family 和安全审计。并发首次登录只建立一个绑定。

### 五、禁止事项

邮箱只作属性，不得据此自动合并 User。外部 `sub` 或 Token 不直接用作 ADDP Principal 或业务凭据。外部组仅可按批准映射参与角色分配。即时供应须受租户策略约束，现行身份与会话保持单一路径。

### 六、验收

覆盖身份唯一与并发绑定、两种供应策略、属性更新、停用撤权、Membership 回收、MFA／AAL 和上下文选择、各类退出、审计脱敏及 IdP 不可用。通过后将已确认规则回写[账号与权限体系图](../concepts/addp账号与权限体系图.md)、[统一认证要求](../spec/addp登录认证的统一要求.md)和 IAM 迁移规范。
