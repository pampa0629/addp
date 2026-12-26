# ADDP 账号与权限体系

状态：正式概念文档。本文定义身份、组织、功能权限、资源授权和平台治理的稳定概念，不绑定 Fosite、Keycloak、Casdoor、OIDC 或 SAML 选型。

[返回文档总入口](../README.md) · [返回授权上下文规范](../spec/addp授权上下文规范.md) · [返回 IAM 迁移规范](../../system/docs/IAM数据模型与迁移规范.md)

## 1. 核心决策

System 是唯一 IAM 权威，维护 User、Service Principal、Tenant Membership、Role、Permission 和 Role Assignment。业务模块经共享 AuthContext 取得身份，再由 Owner 核验租户、Scope、资源和审批事实。登录只证明主体，不自动授予业务数据读取。

一个 User 可以有多个 Tenant Membership，但一次业务会话只能选择一个 Tenant。Platform Realm 与 Tenant 业务上下文互斥，不能以空 tenant 表示全平台业务权限。外部 IdP 只证明 `issuer + subject`，必须映射为 ADDP User，外部组、部门和角色不能未经映射直接成为权限。

ADDP 默认拒绝、显式授权、Deny 优先。功能 Permission 与资源 Grant/Policy 分开，部门和项目组是授权接收方，不是角色。Owner 维护自己的资源规则，禁止各模块复制同一套 ACL 或按路径猜权限。

当前已覆盖统一 ResourceAccessRule、Owner Grant/Policy 和安全投影。外部 IdP 供应、属性同步、OIDC Discovery/JWKS 和跨租户映射仍是独立能力，未启用时不得在实现或验收中声称已支持。

## 2. 身份与认证

| 概念 | 稳定含义 |
| --- | --- |
| User | 自然人、审计、授权和资源归属主体 |
| Local Account | User 的本地登录标识与凭据 |
| External Identity | `issuer + subject` 的外部身份绑定 |
| Service Principal | 应用、Worker 或自动化工作负载的非人主体 |
| OAuth Client | 请求用户授权的软件，不是 User、Role 或 Tenant |
| Principal | 当前请求实际被授权判断的 User 或 Service Principal |

Passkey、密码、MFA、外部 IdP、Authorization Code + PKCE 和 Device Flow 都是认证方式，不是新的用户体系。业务模块只接受 ADDP 内部会话或 Token，不能直接消费外部 Access Token、ID Token 或 SAML Assertion。Service Principal 不伪装成 User，不使用用户密码。

SSO 复用认证状态，不共享所有 Token。每个 Client 仍有自己的 audience、Scope 和 Token Family。退出分为当前客户端、当前 User 全局和外部 IdP 三类，必须分别撤销相应会话。

## 3. Department、Project Group 与 Role

Department 是 Tenant 内稳定的层级组织单元，可有父子树，不能循环。Project Group 是跨 Department 的协作集合，不能跨 Tenant，首期不支持嵌套。Department 回答“属于哪里”，Project Group 回答“与谁协作”，两者的生命周期和继承规则不同。

Permission 是 Owner 以版本化 Manifest 发布的最小动作，Role 是 Permission 集合。Platform Role、Tenant Administration Role 和 Business Role 分离。Tenant 自定义 Role 不能复制平台三员的受限 Permission。Department/Project Group 成员关系不自动授予功能权限，资源范围仍由 Owner 核验。

## 4. 平台三员与凭据治理

标准模式使用互斥的 Platform System Administrator、Platform Security Administrator 和 Platform Audit Administrator。系统管理员负责运行配置、Tenant 生命周期与可用性，安全管理员负责 User、认证、MFA、IdP 和会话撤销，审计管理员负责只读审计、特权复核和报表。任何平台角色都不自动读取 Tenant 业务数据。

三员必须是实名 User、强 MFA、单一职责会话，不能用多个账号、委托令牌、Service Principal 或 OAuth Client 绕过互斥。角色任免、暂停/恢复和凭据恢复使用双人申请/复核矩阵，申请人、复核人和目标必须是不同自然人。审计记录追加式保存，业务数据库管理员不能删除或覆盖。

Simple 模式可以在全新站点建立一名 `platform.simple_administrator`。Standard 模式不保留常驻 root 或 `super_admin`。Break-glass 只能是限定 Tenant、User、Token Family、时长和动作的双人批准授权，不授予业务读取、平台启停或三员治理权限。

密码重置和 MFA 重置是独立高风险动作，均撤销既有会话、推进授权版本、写入审计，不能用于有效平台角色持有人。Tenant 管理员只能管理本租户成员，不能锁定或解锁平台身份。

## 5. 资源授权与 AuthContext

功能 Permission 回答“能否调用能力”，Resource Grant/Policy 回答“能否对目标资源执行动作”，两者都必须满足。可授权主体包括 User、Department 成员、Project Group、角色集合和 Service Principal。资源 Owner 对来源、成果、服务、应用和模型分别负责。

AuthContext 至少包含主体、身份类型、Tenant、Scope、Permission、授权版本、会话/Token Family、请求 ID 和审计关联。它是一次请求的事实快照，不是全局缓存；跨请求、跨 Tenant 或服务身份复用必须重新核验。撤权、成员退出、租户切换、版本变化和 Owner 事实变化都使旧裁决失效。

Owner 不能用服务身份持权代替用户裁决，不能把 Manager 的源权限扩展给 Develop、Service、Transfer 或 Graph。资源访问失败、未知、撤权和未纳管必须返回稳定安全状态，不以空列表或页面隐藏伪装成功。

## 6. 生命周期与治理

账号供应、属性权威、停用、离职、会话撤销、Role Assignment、Grant、审批和审计分别记录。删除 User、Tenant、Project Group 或资源时，先处理成员、会话、租约、Grant、成果和历史事实的归属，不能用物理删除代替撤权。历史审计和执行事实默认保留，按各自保留规范清理。

旧的“统一 group”“全能 tenant_admin”“四个必要 Owner”“平台管理员自动读取业务数据”等概念已废止。新概念必须先回写术语表、正式规范和对应消费者。

## 7. 规范与验收边界

具体数据库字段和迁移沿 IAM 规范，令牌和上下文沿授权规范，Owner 专业授权沿各模块规范。最低验收覆盖 Tenant 互斥、角色/资源分离、Deny 优先、撤权、三员互斥、凭据重置、审计脱敏和跨服务身份边界。未启用的外部 IdP、完整 SSO、公开证书链和生产治理不计为已验收。


## 兼容旧链接

以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。

<a id="41-身份域"></a>
<a id="42-主体与账号"></a>
<a id="43-认证方式"></a>
<a id="44-外部-idp-与身份联合"></a>
<a id="45-sso"></a>
<a id="51-department"></a>
<a id="52-project-group"></a>
<a id="53-为什么-department-和-project-group-必须分开"></a>
<a id="61-permission"></a>
<a id="62-role"></a>
<a id="63-管理角色与业务角色"></a>
<a id="64-平台三员分立"></a>
<a id="65-首期紧急会话撤销"></a>
<a id="71-资源授权不是功能-rbac-的附属字段"></a>
<a id="72-可授权主体"></a>
<a id="73-owner-边界"></a>
<a id="74-统一判定原则"></a>
<a id="75-跨租户全局统计"></a>
<a id="91-账号供应"></a>
<a id="92-属性权威"></a>
<a id="93-停用与离职"></a>
<a id="一目标"></a>
<a id="七数据与资源权限"></a>
<a id="三核心决策"></a>
<a id="九身份和权限生命周期"></a>
<a id="二当前事实与后续边界"></a>
<a id="五组织模型"></a>
<a id="八authcontext-定位"></a>
<a id="六角色与功能权限"></a>
<a id="十一模块边界"></a>
<a id="十三已确认的概念决策"></a>
<a id="十二已删除的旧概念"></a>
<a id="十四规范与后续专题"></a>
<a id="十安全与治理原则"></a>
<a id="四统一概念模型"></a>
