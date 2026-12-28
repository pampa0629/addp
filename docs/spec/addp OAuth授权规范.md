# ADDP OAuth 授权规范

本文定义登录、浏览器会话、OAuth Client、CLI、Device Flow、令牌轮换和受委托访问。System 是唯一协议存储与 AuthContext 入口，业务模块不得解析令牌或实现旁路授权。

## 1. 统一令牌模型

所有令牌均为随机 opaque 值，只保存 SHA-256 hash：Access Token（默认 15 分钟）、Refresh Token（30 天）、Authorization Code（5 分钟）、Device Code（10 分钟）、Delegated Access Token（默认 2 分钟且不超过源令牌剩余期限）、Context Selection Ticket（5 分钟、一次消费）。User Code 只保存规范化 hash。禁止签发或解析用户 JWT，禁止凭过期 Access Token 刷新。

每枚 User Access Token 绑定 Platform 或一个有效 Tenant Membership。客户端不能提交任意 tenant_id、平台角色或 Permission，目标上下文只来自用户批准时的权威 AuthContext。业务服务只调用 System AuthContext，不接触原始 Token。

协议引擎统一使用受控 Fosite 派生版本，负责 Authorization Code、PKCE、Device、Refresh、Revocation 和后续 OIDC。当前 OIDC 未启用，不注册 discovery/JWKS，不接受 `openid` 或外部 ID Token 作为 API Bearer。Client 查询故障返回 503 `temporarily_unavailable`，未知或停用 Client 才返回 401 `invalid_client`。

## 2. Client 与授权

Client 存于 `system.oauth_clients`。内置 `addp-cli` 是 public client，固定 loopback `127.0.0.1`、PKCE S256 和 Device Flow。非 loopback redirect URI 必须完全匹配注册值；禁止 `localhost`、通配符、fragment、路径前缀和任意域名。

租户外部 Client 只允许 `authorization_code`、`refresh_token`、`addp.api`、public/no-secret，归属由 `owner_scope=tenant` 和 `owner_tenant_id` 固定。client_id、归属、创建人和创建时间不可修改，使用正整数 version。停用同时撤销 pending 请求和有效 Token Family，恢复只允许新授权。管理 API 只接受当前 Tenant Context，不接受 tenant_id，不允许 Client 自助管理；权限固定为 `iam.oauth_client.create/read/update/suspend/restore`。

服务账号是 Tenant-owned Service Principal 的一对一 confidential client，固定 `client_credentials`、`client_secret_basic`、`addp.api`，不进外部 Client 管理路径。Service Access Token 最长 5 分钟，过期时间以数据库当前时间计算，时钟异常、剩余不足或无法读库返回 503。Secret 只在创建／轮换响应出现一次，其他响应、日志和审计不得返回。

## 3. Refresh Token Family 与 Web Cookie

每次登录或授权建立 Family。刷新在同一事务锁定旧 Refresh Token、复核主体、上下文、客户端、有效期和撤销状态，标记旧令牌并创建新令牌。重用旧令牌立即撤销整个 Family、Access Token、Delegated Token 和浏览器资源票据。

Refresh Token 只写 HttpOnly `addp_refresh_token` Cookie，生产使用 Secure、SameSite=Lax。浏览器 Access Token 只在内存，禁止 localStorage、sessionStorage、IndexedDB、URL 和下载地址。多标签通过 Web Locks/BroadcastChannel 串行刷新，Console iframe 由父 Console 消费 Cookie。Context 切换原子撤销当前 Browser Family 并建立新 Family，不影响 CLI/其他 OAuth Family。

Browser Resource Access Ticket 另用独立前缀和 HttpOnly Cookie，只能由 Owner 声明的 GET/HEAD 路由消费，不进入 JSON 或 URL，CLI/OAuth token endpoint 不签发。

## 4. Authorization Code + PKCE

CLI 生成随机 verifier/challenge，提交 client、完整动态 redirect、scope 和 S256 challenge，获得一次性 request_id/request_secret。浏览器仅通过 request_id 展示，System 读取当前 User AuthContext。批准／拒绝在事务中锁定请求、复核 Client 和上下文并一次转换状态；批准才签发 Code。兑换必须带原 redirect_uri 和 verifier。退出、拒绝、超时和 state 不匹配均关闭 loopback listener，回调页不回显 Code、Token 或 OAuth 细节。

Authorization Request Secret 只在 CLI 内存，取消使用 `Authorization: Bearer <request_secret>`，幂等取消不改变已决定状态。请求最多保留 5 分钟。

## 5. Device Authorization Flow

CLI 使用 `addp-cli`、Scope 和 `audience=addp.api` 请求 Device Code。Console 登录并确认 User Code 后，CLI 按 interval 轮询。正常等待返回 `authorization_pending`，过快返回 `slow_down` 并增加 interval，拒绝为 `access_denied`，过期为 `expired_token`，成功只能兑换一次。Device rate limit strategy 必须持久化到部署选定的 PostgreSQL，不能使用空实现。再次兑换撤销原 Device Request 关联 Family。

## 6. Token API 与 CLI

`/oauth/token` 仅支持 authorization_code、device_code 和 refresh_token。CLI 只把 Refresh Token 保存到 OS Keychain，并按 Base URL 获取跨进程锁，串行 status、refresh、logout。禁止 `--token`、`ADDP_TOKEN`、明文 Secret 或人工粘贴令牌。stdout 输出一个稳定 JSON，人工提示写 stderr；网络或服务故障保留凭据，只有明确 `invalid_grant` 才删除。

正式 CLI 必须通过全新 wheel、真实 macOS Keychain、Browser PKCE、Device Flow、并发刷新、撤销、Context 绑定和脱敏门禁。临时 OAuth 服务器、明文或空 Keychain 后端不计发布通过；Windows/Linux 凭据后端需另行同等级验证。

## 7. 安全审计与限流

OAuth 非 GET 请求写入 `system.audit_logs`，协议事实变更与审计在同一事务。审计只保存 client_id、grant_type、decision、scope、稳定 error_code、Principal、Context、Request ID、HTTP 状态和风险等级，不保存任何 Token、Code、User Code、PKCE、state、Cookie、Authorization Header、原始 body/query。Refresh 重用必须记录 high-risk 事件但对外仍为 `invalid_grant`。

限流状态统一存于 Infra Redis，Redis 不可用时端点失败关闭，不退回进程内计数。默认一分钟窗口：登录和 token/device/revoke/authorization request 60 次，authorization decision 30 次，按 IP、client 或用户组合计数。超限 429 + `Retry-After`，计数失败 503。客户端 IP 只能来自显式 `TRUSTED_PROXIES`，不能信任任意转发头。

## 8. AuthContext 与 Delegated Token

第一方 Web Token、OAuth Token 和 Delegated Token 都投影 `addp.auth_context/v1`，但保留 client、audience、scope_mode 和源 Family 差异。Scope 只能缩小权限。委托令牌默认 120 秒、一次调用、不能刷新或再委托。

Agent 不能把原始 User Token 转发给 Owner。Tool 调用先向 System `POST /api/v1/system/auth/delegations`，请求只包含精确 audience、单一稳定 Tool scope、agent_run_id 和 tool_call_id。System 从源令牌读取 Principal、Tenant、Role、Permission 和 client，复核 Manifest 的 owner/required_scopes、全部权限和当前 Family，在同一事务写审计并签发 `addp_dat_`。冲突返回 409 `delegation_conflict`，权限不足 403，源令牌无效 401，非法请求 400，内部故障 500。

Owner 默认拒绝 Delegated Token，只允许精确路由的 Delegated Route Guard。跨模块控制面读取使用目标 Owner 自身 Service 身份。Resource Ticket 和 Delegated Token 不能再次委托。

### 委托写操作审批

写 Tool 先返回 202 `approval_required`、interaction_id、open_url 和 request_fingerprint，不创建 execution。用户以第一方或 OAuth User Token 批准／拒绝，Agent 只能查询状态。approved 后，Agent 以同一 AgentRun、approval_id 和 fingerprint 再次调用；Owner 在一次性消费审批前复核主体、Tenant、过期、指纹和原请求。拒绝、过期、重放或身份不匹配均不得创建 execution，并返回稳定错误，不泄露审批终态。

## 9. 禁止事项与验证

禁止模块直查 IAM、JWT 旁路、API Key 模拟用户、在 URL/日志/环境中放 Secret、Redis 失效时单机限流、任意 `X-Forwarded-For`、Owner 接受原始用户令牌或用历史 AuthContext 恢复当前权限。

最低验证覆盖登录、PKCE、Device、Refresh 重用、Context 切换、跨租户拒绝、委托一次消费、审批和敏感信息脱敏。没有真实数据库、Browser 或产品环境时保留未覆盖项。

<a id="一、统一令牌模型"></a><a id="1.1-协议引擎实现约束"></a><a id="二、客户端与授权"></a><a id="2.1-租户管理的外部-oauth-client"></a><a id="2.2-租户服务账号的内部-oauth-client"></a><a id="三、refresh-token-family"></a><a id="四、web-登录与-cookie"></a><a id="五、authorization-code--pkce"></a><a id="六、device-authorization-flow"></a><a id="七、token-api"></a><a id="7.1-正式-addp-cli-产品契约"></a><a id="7.2-oauth-安全审计"></a><a id="7.3-oauth-端点限流"></a><a id="八、authcontext-映射"></a><a id="九、受委托访问令牌"></a><a id="9.1-委托写操作审批"></a><a id="十、禁止事项"></a>


<!-- 兼容旧链接：主题已归并到现行规范，保留旧锚点。 -->
<a id="11-协议引擎实现约束"></a>
<a id="21-租户管理的外部-oauth-client"></a>
<a id="22-租户服务账号的内部-oauth-client"></a>
<a id="71-正式-addp-cli-产品契约"></a>
<a id="72-oauth-安全审计"></a>
<a id="73-oauth-端点限流"></a>
<a id="91-委托写操作审批"></a>
<a id="一统一令牌模型"></a>
<a id="七token-api"></a>
<a id="三refresh-token-family"></a>
<a id="九受委托访问令牌"></a>
<a id="二客户端与授权"></a>
<a id="五authorization-code-pkce"></a>
<a id="八authcontext-映射"></a>
<a id="六device-authorization-flow"></a>
<a id="十禁止事项"></a>
<a id="四web-登录与-cookie"></a>
