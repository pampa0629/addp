# ADDP OAuth 授权规范

本文规定登录、浏览器会话、资源票据及受委托访问。System 负责 Provider、协议存储与事务验收。租户外部应用授权码、S256 PKCE 会话和 CLI 设备授权持久化到所选平台数据库，部署入口准备表和约束，两种数据库执行同一流程。System 验收与[正式 CLI](#71-正式-addp-cli-产品契约)共用 `addp-cli` 和同组端点，禁止测试专用授权实现。

## 一、统一令牌模型

System 统一管理身份、会话、OAuth Client 和 AuthContext。Web、CLI 和 OAuth 客户端使用随机 opaque 用户令牌。企业 IdP 的 External Identity 由 System 映射到 ADDP User 和 Tenant Membership，在选定 Platform Realm 或唯一当前 Tenant 建立会话。业务模块只调 System AuthContext，不解析令牌。

- Access Token：`addp_at_` 前缀，32 字节随机值，只保存 SHA-256 Hash，默认有效期 15 分钟。
- Refresh Token：`addp_rt_` 前缀，32 字节随机值，只保存 SHA-256 Hash，默认有效期 30 天。
- Authorization Code：`addp_ac_` 前缀，单次使用，默认有效期 5 分钟。
- Authorization Request Secret：`addp_ars_` 前缀，只在 CLI 内存中保存，System 只保存 SHA-256 Hash，随 5 分钟 Authorization Request 一起失效。
- Device Code：`addp_dc_` 前缀，只保存 Hash，默认有效期 10 分钟。
- User Code：8 位易输入字符，服务端只保存规范化值的 Hash。
- Delegated Access Token：`addp_dat_` 前缀，32 字节随机值，只保存 SHA-256 Hash，默认有效期 2 分钟且不得超过源 Access Token 剩余有效期。
- Context Selection Ticket：`addp_cst_` 前缀，随机部分不少于 32 字节，只保存 SHA-256 Hash，默认有效期 5 分钟且只能成功消费一次；它是第一方登录临时凭据，不是 OAuth Token。

禁止签发或解析用户 JWT，禁止凭过期 Access Token 刷新。

每枚 User Access Token 必须绑定 `platform` 会话模式或一个有效 Tenant Membership 对应的 `tenant` 会话模式。OAuth Client 不得通过 authorize、token 或 delegation 请求提交任意 `tenant_id` 或平台角色；授权结果继承用户在批准时选择的唯一当前上下文。

### 1.1 协议引擎实现约束

System 内嵌 ADDP 受控 Fosite 派生版本，作为 Authorization Code、PKCE、Device Flow、OAuth Refresh、Revocation，以及后续 OIDC 的唯一协议引擎。已接受的架构决策、当前 Provider 组合、Storage 映射和版本治理见 [System OAuth 与 Fosite 实现说明](../../system/docs/OAuth与Fosite实现说明.md)；OIDC 启用门见 [ADDP IAM OIDC 启用设计](../plan/ADDP%20IAM协议与身份联合后续设计.md#addp-iam-oidc-启用设计)。

客户端认证查询必须区分凭据拒绝与事实存储不可用：仅 `ErrNotFound`（包括包装错误，对应未知或停用 Client）返回 `invalid_client` / HTTP 401；数据库超时、连接中断及其他查询故障返回 `temporarily_unavailable` / HTTP 503，不签发 Token，不暴露底层诊断或凭据。错误 Client Secret 与不允许的认证方式仍按认证失败拒绝。服务调用方按既有 503 可重试规则处理，不将依赖故障解释为永久凭据失效。

System 计算账号、MFA、Tenant Context、Role Permission、Owner Resource Grant 和外部身份映射，经 Authentication / Consent Bridge 写入 Fosite Session。Fosite 不管理这些事实或页面。

浏览器只用 `request_id` 托管授权。Client、redirect URI、Scope、PKCE、grant、Code／Device／Refresh 状态与 OAuth error 统一交 Fosite Provider，不保留 `TokenService` 协议状态机或自研分流 Handler。

OIDC 未启用，不注册 OpenID Handler，不允许 `openid`，不宣告 Discovery／JWKS。ID Token 只供 OIDC Client 验证身份，业务 API 拒绝 ID Token 和外部 IdP Token 作为 Bearer。

## 二、客户端与授权

OAuth Client 存于 `system.oauth_clients`，不复用 `applications` 或 `api_keys`。内置公共客户端 `addp-cli` 供 ADDP CLI、Codex、Hermes 等本地 Agent 使用，注册 `http://127.0.0.1/callback`（运行时随机端口），允许 Device Flow。

公共客户端不配置 Client Secret。Authorization Code Flow 只接受 PKCE `S256`。非 loopback redirect URI 必须与客户端注册值完全一致；原生应用 loopback redirect URI 按 RFC 8252 允许请求在已注册 URI 的 IP 字面量 host 上使用运行时随机端口，但 `scheme`、IP 字面量、path、query 和 fragment 必须与注册值一致。ADDP CLI 固定绑定 `127.0.0.1`，不得使用 `localhost`、非 loopback IP、任意域名、路径前缀或通配符。授权时使用的完整动态 redirect URI 必须原样用于 Authorization Code 兑换。

### 2.1 租户管理的外部 OAuth Client

外部 BI、桌面工具等代表 User 消费私有数据服务时，使用当前 Tenant 独立注册的公共 Client，不新增 Application、API Key、Service Principal、Secret 或授权协议。

OAuth Client 的管理归属由 `owner_scope` 与 `owner_tenant_id` 表达：

- 内置 Client 使用 `owner_scope=platform` 且 `owner_tenant_id` 为空，只能由 migration 建立；
- 外部 Client 使用 `owner_scope=tenant` 且 `owner_tenant_id` 等于创建时的当前 Tenant；
- `client_id`、管理归属、创建人和创建时间创建后不可修改；`version` 是非空正整数乐观并发版本；
- 外部 Client 只允许 `active|disabled`，不提供删除 API。停用必须同时取消该 Client 的 pending Authorization Request，并撤销其全部有效 Token Family；恢复不会恢复旧授权会话；
- 创建、完整更新、停用和恢复必须与 IAM 安全审计处于同一事务。

租户外部 Client 的协议配置由 System 固定，不允许管理端提交或修改：

| 字段 | 固定值 |
| --- | --- |
| `client_type` | `public` |
| `grant_types` | `authorization_code`, `refresh_token` |
| `response_types` | `code` |
| `allowed_scopes` | `addp.api` |
| `allowed_audiences` | `addp.api` |
| `token_endpoint_auth_method` | `none` |
| `service_principal_id` | 空 |

System 生成不可猜测且稳定的 `client_id`。无 Secret 可展示、下载或轮换。租户管理员只维护显示名称和绝对 redirect URI，禁 userinfo、fragment、通配符和 `localhost`。远程限 HTTPS，HTTP 仅限 loopback IP 字面量。匹配见[客户端与授权](#二客户端与授权)。

管理 API 只存在于当前 Tenant Context，不接受 `tenant_id`，也不允许 OAuth Client Access Token 自助管理 Client：

| Method | Path | 语义 |
| --- | --- | --- |
| GET / POST | `/api/v1/system/tenant/oauth_clients` | 分页查询或创建当前 Tenant 的外部 Client |
| GET / PUT | `/api/v1/system/tenant/oauth_clients/:client_id` | 读取或完整更新显示名称和 redirect URI |
| POST | `/api/v1/system/tenant/oauth_clients/:client_id/suspend` | 停用 Client 并撤销既有授权 |
| POST | `/api/v1/system/tenant/oauth_clients/:client_id/restore` | 恢复 Client，仅允许建立新授权 |

公开创建与读取响应可以返回 `client_id`、显示名称、redirect URI、固定协议配置、状态、版本和时间，但不得返回 Secret Hash 或任何令牌材料。对应 Permission 固定为 `iam.oauth_client.create/read/update/suspend/restore`，只授予内置 `tenant.administrator`，不进入 Tenant 自定义 Role 的可分配 Permission 集合。

Authorization Request 的读取和批准都必须复核当前 User AuthContext：`owner_scope=tenant` 时只允许 `context_type=tenant` 且当前 Tenant 与 `owner_tenant_id` 完全一致。客户端不得借助用户在其他 Tenant 或 Platform Realm 的会话取得授权；该约束必须在锁定授权请求并签发 Code 的事务中再次校验。

### 2.2 租户服务账号的内部 OAuth Client

服务账号使用的 Confidential OAuth Client 是 Tenant-owned Service Principal 的一对一机器凭据，
不是“外部 OAuth Client”。它固定使用 `client_credentials`、`client_secret_basic`、`addp.api`
Scope/Audience，不配置 redirect URI，也不进入 `/tenant/oauth_clients` 查询或管理路径。

Tenant 与 Platform Client Credentials 的 Service Access Token 最长有效期均为 5 分钟。
System 以数据库时间确定过期点，并在签发事务提交前以数据库当前时间计算响应的
`expires_in`（向下取整的剩余秒数，范围 1–300）。不得把数据库过期点与应用服务器
时钟相减，也不得通过放宽客户端上限或把越界结果截成 300 秒来掩盖时钟问题。
若签发期间已不足 1 秒、数据库时钟回退导致剩余时间超过 5 分钟，或无法读取当前
数据库时间，必须回滚本次签发并返回 HTTP 503 / `temporarily_unavailable`。

服务账号管理 API 固定为：

| Method | Path | 语义 |
| --- | --- | --- |
| GET / POST | `/api/v1/system/tenant/service_accounts` | 分页查询或原子创建当前 Tenant 的服务账号 |
| GET / PUT | `/api/v1/system/tenant/service_accounts/:id` | 读取或完整更新名称与说明 |
| POST | `/api/v1/system/tenant/service_accounts/:id/suspend` | 原子暂停 Principal、Membership 和凭据 |
| POST | `/api/v1/system/tenant/service_accounts/:id/restore` | 原子恢复 Principal、Membership 和凭据 |
| POST | `/api/v1/system/tenant/service_accounts/:id/rotate-secret` | 轮换 Client Secret 并使旧凭据与已签发令牌失效 |

创建和轮换响应可以返回一次 `client_secret`；其他响应、列表、日志和审计均不得返回 Secret
或 BCrypt Hash。管理权限为 `iam.service_account.create/read/update/suspend/restore` 和
`iam.service_credential.update`，只授予内置 `tenant.administrator`，不进入 Tenant 自定义 Role
的可分配 Permission 集合。

## 三、Refresh Token Family

每次登录或用户授权新建一个 Family。刷新在同一事务中锁定当前 Refresh Token 和 Family，校验 Principal、平台或 Tenant 上下文、客户端、有效期及撤销状态后，标记旧令牌已用，创建新 Refresh Token 和 Access Token，记录 `replaced_by`。

已使用 Refresh Token 再次出现时视为重用攻击，立即撤销整个 family 及其全部 Access Token、Delegated Access Token 和 Browser Resource Access Ticket。正常 Web Refresh 轮换也立即撤销上一组 Access Token、由其派生的 Delegated Access Token 和资源票据；不缓存 AuthContext。

## 四、Web 登录与 Cookie

- `POST /api/v1/system/login` 成功建会话时返回短期 Access Token。Refresh Token 写 `addp_refresh_token` Cookie，`HttpOnly=true`、`SameSite=Lax`、Path 为 `/api/v1/system`，生产环境 `Secure=true`。
- `POST /api/v1/system/refresh` 只读该 Cookie，按[轮换规则](#三refresh-token-family)返回新 Access Token 并更新 Cookie。
- `POST /api/v1/system/logout` 撤销当前 Family 并清 Cookie。

登录认证完成后若存在多个可进入 Context，System 不签发业务 Token，而是返回 Context Selection Ticket 和经 System 计算的 Platform / Tenant 选项。浏览器使用该 Ticket 调用唯一端点 `POST /api/v1/system/auth/context-selections`；客户端只提交 Platform 判别值或 Tenant Membership ID，不能提交 Principal、Tenant、Role 或 Permission。只有一个可用 Context 时可以直接创建 Family，没有可用 Context 时拒绝登录。

浏览器切换 Context 使用 `GET /api/v1/system/auth/context-options` 和 `POST /api/v1/system/auth/context-switches`。切换必须原子撤销当前 Browser Family 并创建绑定目标 Context 的新 Family，不得原地修改 Family；切换只影响当前 Browser Family，不改变既有 CLI / OAuth Family。进入 Platform Context 时必须满足 AAL2 或先完成 step-up。

浏览器 Access Token 只保存在 Browser AuthSession 内存中，不进入 `localStorage`、`sessionStorage`、IndexedDB、iframe URL 或下载 URL。页面启动、刷新和新标签页通过 HttpOnly Refresh Cookie 静默恢复。

第一方 Web 登录和 Web Refresh Token 轮换同时签发短期 Browser Resource Access Ticket。票据使用独立 `addp_rat_` 前缀，只保存 Hash，并以 `addp_resource_access_ticket` HttpOnly Cookie 按 Owner API Path 下发；它不出现在响应 JSON 或资源 URL，只允许 Owner 明确声明的 GET/HEAD 资源路由消费。CLI 和 OAuth Token Endpoint 不签发浏览器资源票据。

Refresh Token 严格轮换要求同 origin 多标签页通过 Web Locks 和 BroadcastChannel 协调，只允许一个页面调用 `/refresh`。Console iframe 模式下只有父 Console 消费 Refresh Cookie，iframe 通过受信任 `postMessage` 获得内存 Access Token。

## 五、Authorization Code + PKCE

1. **创建**　CLI 先绑定 `127.0.0.1` 随机空闲端口，生成 `code_verifier` 和 S256 `code_challenge`。表单 `POST /api/v1/system/oauth/authorization_requests` 提交 `client_id`、完整动态 `redirect_uri`、`scope`、`code_challenge`、`code_challenge_method=S256`。System 校验后返回随机 `request_id`、一次性展示的 `request_secret` 和 `expires_in=300`。状态限 `pending|approved|rejected|cancelled`，过期只看 `expires_at`。
2. **展示**　浏览器仅打开 Console `/oauth/authorize?request_id=...`。恢复登录后用当前 Access Token 调 `GET /api/v1/system/oauth/authorization_requests/{request_id}`，只向认证用户返回已核验的客户端名称、`client_id`、Scope 和过期时间。非 pending、过期或不存在均失效。
3. **决定**　Console 向 `POST /api/v1/system/oauth/authorizations` 只交 `request_id` 和 `decision=approved|rejected`。System 在同一事务锁定请求、复核客户端状态及授权边界、一次转换状态，仅批准时发 Code。回跳 `state` 必须精确等于 `request_id`。
4. **兑换**　CLI 调 `/oauth/token`，传 `grant_type=authorization_code`、`client_id`、`code`、原完整 `redirect_uri` 和 `code_verifier`。
5. **取消**　回调前退出、取消或超时须以 `Authorization: Bearer <request_secret>` 调 `DELETE /api/v1/system/oauth/authorization_requests/{request_id}`。幂等取消不改变已决定状态。进程无法取消时请求最多存活 5 分钟。

CLI loopback listener 必须保持运行，直到收到有效 `/callback`、收到授权错误或达到 Authorization Code 的 5 分钟超时；探测请求、favicon 和其他 path 不得提前消费监听器。回调必须严格校验单一 `state`，且只接受单一 `code` 或单一 `error`。收到回调后，浏览器返回不包含 Code、state、OAuth error 详情和 Token 的静态本地结果页；成功页只表示 CLI 已收到授权响应，最终登录结果以 CLI 终端输出为准。结果页必须禁用缓存和 Referrer，并设置限制性 CSP；成功、拒绝、state 不匹配和超时后都必须关闭监听端口。

## 六、Device Authorization Flow

1. CLI 使用 `client_id=addp-cli`、请求 Scope 和固定 `audience=addp.api` 调用 `POST /oauth/device/code`，获取 `device_code`、`user_code`、verification URI、过期时间和轮询间隔；Device Authorization Request 缺少 audience 时必须在进入 Storage 前返回 `invalid_request`，不得把空 audience 写入协议事实表。
2. 用户在 Console `/oauth/device` 登录并确认 User Code。
3. Console 调用受 Bearer 保护的 `POST /oauth/device/authorizations`。
4. CLI 按 interval 调用 `/oauth/token`，使用 Device Code grant。
5. 等待用户决定时，正常轮询返回 `authorization_pending`，过快轮询返回 `slow_down`。用户拒绝后返回 `access_denied`。等待批准或已获批准的设备码到期后返回 `expired_token`。只有仍有效且已批准的设备码可以成功兑换一次。

Fosite RFC 8628 Handler 必须注入 部署所选平台数据库上的 ADDP `DeviceRateLimitStrategy`，不能使用默认的空限速实现。等待决定和已批准状态下，有效设备码的轮询原子更新下一次允许时间；过快轮询返回 `slow_down`，并把当前及后续轮询 interval 增加 5 秒。该协议限速与 Redis 端点滥用防护同时生效，但使用不同状态和错误语义。

已兑换 Device Code 再次提交时，必须使用原 Device Request ID 撤销其关联 Token Family；不得使用本次 Token 请求新生成的 Request ID 导致撤销落空。

## 七、Token API

`POST /oauth/token` 支持 `authorization_code`、`urn:ietf:params:oauth:grant-type:device_code` 和 `refresh_token` 三种 grant。

OAuth 成功响应包含 `access_token`、`token_type=Bearer`、`expires_in`、`refresh_token` 和 `scope`。CLI 只把 Refresh Token 保存到 OS Keychain；每次命令执行前必须按 ADDP Base URL 获取跨进程互斥锁，再完成读取旧 Refresh Token、调用刷新接口和原子更新新 Refresh Token，避免并行命令把正常竞争误判为重用攻击。

### 7.1 正式 ADDP CLI 产品契约

`common-python` 发布 `addp` 入口。`addp auth login` 默认走[动态回调与 PKCE](#五authorization-code--pkce)，无浏览器或跨设备用 `addp auth login --device` 走[设备授权](#六device-authorization-flow)。共用 `client_id=addp-cli`、`scope=addp.api` 和 Family 规则。禁止直传口令、Secret、API Key、手工粘贴或注入令牌（含 `--token`、`ADDP_TOKEN`）。Python SDK 进程内可接收上游 User Access Token，此能力不开放给 CLI。

同一 Base URL 的登录、刷新、状态和退出共用跨进程锁，串行读写 OS Keychain 的 Refresh Token。每次 Tool 调用先在锁内刷新轮换。

OAuth 授权页和设备授权页必须在批准前展示当前 Browser Context，并允许用户通过第一方 Browser Context Switch 选择目标 Platform 或 Tenant Context。批准事务只读取当时 Bearer Token 的权威 AuthContext；签发后的 OAuth Family 永久绑定该 Context。CLI 不提供 Context Switch 命令，需要另一个 Context 时必须 `addp auth logout` 后重新授权。

`addp auth status` 在锁内轮换后查唯一 AuthContext，返回 Principal、Context、Client 和 Scope。不能凭本地字符串认定登录。网络或服务故障报“状态不可用”，仅 `invalid_grant` 删除失效凭据。

撤销端点只对已成功提交的撤销或已知无效 Token 返回幂等 HTTP 200。客户端查询的暂时故障必须保留 `temporarily_unavailable` / HTTP 503；事务开始、审计写入或提交的其他服务器错误必须返回安全的 HTTP 5xx，不得由协议响应器吞成成功。此规则由同一个受控 Fosite 响应器执行，System 不另加错误协议分支。客户端收到非成功状态时保留凭据；503 的重试语义见 [RFC 7009 §2.2.1](https://www.rfc-editor.org/rfc/rfc7009.html#section-2.2.1)。

`addp auth logout` 在锁内调用 Revocation，服务端成功才删除 Keychain 凭据。不可用或非成功时保留凭据并报失败，不允许本地绕过。

CLI 还必须满足：

- Access Token、Authorization Request Secret、PKCE verifier、Authorization Code 和 Device Code 只存在于当前进程内存；
- Base URL 和 Console URL 只接受无用户信息、query 与 fragment 的 `http|https` URL，并在用于 Keychain account、锁和请求前统一归一化；
- stdout 每次只输出一个紧凑 JSON 文档，稳定错误码和退出码供 Agent 消费；浏览器地址、User Code 等人工操作提示只写 stderr；
正式发布必须同时通过以下两道门禁。CLI 在全新环境安装 wheel，验证命令入口、Browser loopback + PKCE、Device Flow、权威状态、并发刷新轮换、撤销、Context 绑定与终端脱敏。只接受真实 macOS Keychain，禁止明文、内存或空后端替代。Windows Credential Manager 和 Linux Secret Service 待同等级实证。临时 OAuth 服务器不入生产包，不能替代 System Fosite、PostgreSQL 事务和安全审计验证。

```bash
make test-release RELEASE_SUITE=common-python-cli
ADDP_SYSTEM_POSTGRES_TEST_DSN='postgres://.../addp_iam_test?sslmode=disable' \
  make test-system-iam-postgres
```

System 门禁只接受数据库名含独立 `test` 或 `disposable` 段的一次性 PostgreSQL 数据库，并串行覆盖 Migration、IAM Domain、Fosite Storage 和 IAM API；不得把缺少 DSN 导致的测试 Skip 作为发布通过。

只通过 GitHub Release 分发 wheel 与 checksum。版本一致性、Action 固定 SHA、供应链扫描、Tag 同轮双门禁与原件核验（SHA-256、包名、`METADATA` 版本）按 [CLI 发布流程](../../common-python/README.md#开发与验证)执行，中高风险须阻断。禁止重建制品。GitHub Attestations API 保存来源证明，使用 `gh attestation verify` 验证。PyPI 与私有仓库待另行决策。

### 7.2 OAuth 安全审计

System 的 `system.audit_logs` 是 OAuth 安全事件的唯一持久化落点，不另建 OAuth 日志表，也不经跨模块审计 API 回写自身。每个 OAuth 非 GET 请求只生成一条结构化审计记录，`event_name` 与 `entity_id` 使用同一个稳定事件名，`entity_type=oauth_security_event`：

- `oauth.authorization_request.created|cancelled|cancel_ignored|failed`；
- `oauth.authorization.approved|rejected|failed`；
- `oauth.device.code.issued|failed`；
- `oauth.device.authorization.approved|rejected|failed`；
- `oauth.token.issued|failed|refresh_reuse_detected`；
- `oauth.token.revoked|revoke_ignored`；
- `oauth.rate_limit.exceeded|unavailable`。

审计详情只允许保存 `client_id`、`grant_type`、`decision`、`scope` 和稳定 `error_code`；事件名、结果与风险等级进入统一列，不在 JSON 中复制。不得保存或部分保留 Access Token、Refresh Token、Authorization Code、Device Code、User Code、PKCE verifier/challenge、state、Cookie、Authorization Header、原始请求体或原始 query。IP、User-Agent、Request ID、HTTP 状态、Principal 和当前平台或 Tenant 上下文继续使用统一审计字段。尚未建立 AuthContext 的 OAuth 失败使用 `context_type=NULL`，不得伪装成 Platform Context。Refresh Token 重用必须记录 `risk_level=high` 事件并保持 HTTP 响应为 `invalid_grant`，不能向客户端泄露 family、用户或攻击判定细节。

OAuth Request、Code、Device Authorization、Token Family 和撤销状态的成功转换，必须与对应安全审计事件在同一个平台数据库事务提交；状态转换成功但审计丢失，或审计成功但协议状态回滚，均视为事务失败。纯前置校验失败没有待修改的协议事实时，仍写入一条统一审计事件。

首次切换目标 IAM 时必须按统一破坏性迁移规则重建开发环境 `system` Schema；runner 拒绝旧 IAM Schema，不在 System 启动路径读取或清理旧审计列。需要保留历史审计的环境必须先走独立审批的离线脱敏、归档和导入设计，运行时不保留旧日志格式兼容分支。

### 7.3 OAuth 端点限流

OAuth 限流状态统一存放在 Infra Redis，保证多个 System 实例共享同一计数；Redis 不可用时 OAuth 端点失败关闭，不得回退到进程内计数。固定一分钟窗口的默认上限如下：

| 端点 | 默认上限 | 限流键 |
| --- | ---: | --- |
| `/login` | 60 次/分钟 | 登录路径 + 客户端 IP |
| `/oauth/authorization_requests` 创建与取消、`/oauth/token`、`/oauth/device/code`、`/oauth/revoke` | 60 次/分钟 | endpoint + client IP；请求包含 `client_id` 时同时纳入 |
| `/oauth/authorizations`、`/oauth/device/authorizations` | 30 次/分钟 | endpoint + 当前 `user_id`；请求包含 `client_id` 时同时纳入 |

在 `/oauth/token` 和 `/oauth/revoke` 上，使用 HTTP Basic 时按 Fosite 的规则对用户名做表单解码，将得到的 `client_id` 用于限流和限流审计。未提供 Basic 凭据时沿用请求体中的 `client_id`。同一来源 IP 下的不同模块独立计数，客户端认证仍由 Fosite 完成。

后台逐租户同步保护投影、预热 Manager SQL 连接池和同步 Catalog 来源时，服务令牌源依据最近一次响应的 `X-RateLimit-Remaining` 和 `X-RateLimit-Reset` 分散缓存未命中的申请，为交互请求和平台注册留出余量。首次读取可以唤醒正在等待的保护投影巡检。等待结束后重新核对缓存和可用的授权版本。前台请求和平台令牌不等待巡检间隔，所有申请仍由 System 按同一规则限流。

服务凭据签发事务在读取平台或租户授权快照前锁定绑定的服务主体，创建令牌族时仍复核主体状态与授权版本。租户创建和签发按同一主体串行，授权版本变更仍立即生效。

登录和 OAuth 端点超限统一返回 HTTP 429、`error=temporarily_unavailable`、`Retry-After` 和标准限流响应头。OAuth 端点写入 `oauth.rate_limit.exceeded`，登录写入 `iam.login.rate_limit.exceeded`。Redis 计数失败返回 HTTP 503、同一错误结构。OAuth 端点写入 `oauth.rate_limit.unavailable`，登录写入 `iam.login.rate_limit.unavailable`。Device Flow 自身的轮询 `slow_down` 规则继续生效，它与端点级滥用防护是同一路径上的两层约束，不是替代关系。

限流 IP 必须来自 Gin 受信代理配置。System 默认只信任 loopback 代理；容器或生产反向代理网段必须通过 `TRUSTED_PROXIES` 显式声明，禁止信任任意来源提交的转发头。

## 八、AuthContext 映射

第一方 Web Token 在 `addp.auth_context/v1` 中返回 `token.type=first_party_access_token`、`client.client_id=addp-web`、`client.audiences=["addp.api"]`、`client.scope_mode=unrestricted` 和空 scopes。OAuth Token 返回 `token.type=oauth_access_token`、真实 `client_id`、`client.audiences=["addp.api"]`、`client.scope_mode=restricted` 和批准的 scopes。

Scope 仍只能缩小权限。Delegated Access Token 的 `client_id` 和 `delegation.delegated_by_client_id` 都投影源 Family 的 Client；唯一 audience 和 Scope 投影委托记录。owner 的挂载式 Delegated Route Guard 对 Delegated Token 强制 owner audience、Tool Scope 精确集合及 Role Permission all-of，普通 User Token 继续原 Permission 与资源授权路径；写入审批由 owner Handler 完成。

## 九、受委托访问令牌

Agent 不得把进入 Runtime 的原始 User Access Token 继续转发给 owner 模块。每次 ADDP Tool 调用必须先使用当前 User Access Token 调用：

```text
POST /api/v1/system/auth/delegations
Authorization: Bearer <current_user_access_token>
```

请求只包含目标 Tool 的授权边界和审计绑定：

```json
{
  "audience": "develop",
  "scopes": ["workflow.run"],
  "agent_run_id": "7a9f43a7-81f0-4cb4-b545-6bfef53ed922",
  "tool_call_id": "call_abc123"
}
```

- **目标**　System 只读发布生成的 Tool Catalog，运行时不扫描仓库、读取 Python Manifest 路径或硬编码清单。`audience` 精确匹配 Manifest 的 `owner`，`scopes` 仅含一个稳定 Tool 名，须与 `required_scopes` 精确相等。
- **来源**　Principal、会话模式、Tenant Membership、Role／Permission、`client_id`、`delegated_by` 均来自源 Access Token，禁止自报。OAuth 的 `delegated_by` 为真实 `client_id`，Scope 须含 `addp.api` 或覆盖所请求 Tool。第一方 Web 固定为 `addp-web`，空 Scope 表示无 OAuth 额外收窄。
- **签发**　同一事务锁定复核 Principal、源 Access Token 与 Family，按当前 Role Assignment 满足全部 `required_permissions`（含显式跨 Owner 权限，不按 audience 前缀过滤、不扩权或增 Scope／audience），创建委托并追加 `iam.delegation.issued` 审计。事实失效或写失败整体回滚。`(agent_run_id, tool_call_id)` 冲突不返回或复用旧明文。
- **使用**　仅供一次短期调用，不建 Family、不能刷新或兑换。Resource Access Ticket 和委托令牌均不能再委托。System 解析时复核令牌、源 Access Token 与 Family、Principal、会话模式、当前 Tenant Membership 和授权事实。
- **接收**　Owner 默认拒绝。仅 Manifest 精确路由挂 Delegated Route Guard，复核唯一 audience、精确 Scope 集及全部权限后进 Handler。Handler 另查审批，闭环未启用的写 Tool 返回 403。跨模块控制面读取用目标 Owner 自身 Service 身份，禁止转发委托令牌。普通 Web／OAuth 请求仍校验原 Principal 的角色权限和 Owner 资源授权。

`ontology.rule.evaluate` 的签发必须带完整单记录求值绑定。System 在现有事务内附加验证租户级 `service.data_read.execute`，保存绑定摘要。此权限的不可委托属性仍适用于通用查询。Ontology 用机器身份调用 Service 的固定事实入口，传原调用标识及绑定。Service 用固定机器身份在 System 原子消费记录，核验摘要、Tenant、源凭据、当前 User 和功能权限。每条记录至多消费一次。调用标识不具备独立访问权，消费也不签发第二枚令牌。对象标识不写入授权记录或授权审计正文。

委托签发错误语义固定为：非法 JSON、未知 Tool 或 audience/Scope 不匹配返回 400 + `invalid_delegation_request`；源 Token 无效返回 401 + `authentication_required`；Role Permission 不足或 OAuth Scope 扩张返回 403 + `permission_denied`；AgentRun/ToolCall 冲突返回 409 + `delegation_conflict`；内部故障返回 500 + `delegation_internal_error`。稳定机器语义放在可选 `error_code`，对外 `error` 使用国际化消息，不得暴露 Token 失效、授权事实或数据库约束的内部原因。

成功响应仅含 `access_token`（`addp_dat_`）、`token_type=Bearer`、`expires_in`（默认 120 秒，受[源令牌剩余期限](#一统一令牌模型)限制）和请求中的 `audience`、`scopes`、`agent_run_id`、`tool_call_id`。

### 9.1 委托写操作审批

Transfer 的运行审批沿同一 Owner 持有原则，用户确认入口嵌入 Agent 页面：浏览器以当前 User 身份直接调用 Transfer 决定接口，Agent 后端只在同步请求中读取 Owner 状态，LLM、Delegated Token 和 Service 身份均不能代批。首次请求只申请批准，批准后原 AgentRun 以原任务和指纹消费一次，不直接授予通用执行权；具体边界见 [Transfer Tool 运行契约](addp智能体Tool开放规范.md#48-transfer-运行审批与执行读取)。原 `transfer.task.create` 只保存停止态元数据，不要求运行审批，也不继承该批准。

委托写操作必须由业务 owner 持有审批事实。当前 `workflow.run` 的 owner 为 Develop，使用同一个 `POST /api/v1/develop/executions` 完成两阶段调用：

1. 首次请求携带 workflow 执行内容，不携带 `approval_id`。Develop 校验委托令牌后创建 pending approval，返回 HTTP 202、`status=approval_required`、`interaction_id`、`open_url` 和 `request_fingerprint`，不得创建 execution。
2. 用户使用第一方或 OAuth User Access Token 在 Develop 审批页作出 `approved|rejected` 决定。Delegated Access Token 和内部身份不得调用 decision API。
3. Agent 使用进入 Runtime 的原始 User Access Token 查询审批状态；客户端提交的 `check` 只触发查询，不能构造批准事实。
4. 审批为 approved 后，Agent 为同一 AgentRun 再次调用 `workflow.run`，请求只携带 `approval_id + request_fingerprint`。
5. Develop 校验原 Principal、当前 Tenant Membership、AgentRun、审批状态、过期时间和 SHA-256 请求指纹，从 owner 表读取原 workflow 请求，并在一次性消费审批后创建 execution。

Agent 不保存完整 workflow 审批 payload。approval 默认 15 分钟过期，只能消费一次；拒绝、过期、已消费、指纹不匹配或身份不匹配均返回稳定错误且不得创建 execution。同一 AgentRun 重复消费已完成审批返回 `approval_already_consumed`；其他 AgentRun 重放该 approval 时必须优先返回 `approval_forbidden`，不得通过错误码泄露审批终态。

## 十、禁止事项

- 不存 Token、Authorization Code、Device Code 或 Authorization Request Secret 明文。Secret 禁入 URL、日志和审计。通用审计不记原始表单或 JSON，敏感字段见[安全审计](#72-oauth-安全审计)。
- 禁止 Redis 不可用时退回单机计数或直接信任任意 `X-Forwarded-For`，见[端点限流](#73-oauth-端点限流)。
- 按[客户端约束](#二客户端与授权)拒绝公共客户端 Secret、PKCE `plain`、前缀／通配／回退 URI。Console 不跳未核验地址，不从浏览器 query 取 Client、redirect URI、Scope、state 或 PKCE 构造决定。
- 不保留 JWT 刷新旁路，不以 API Key、`INTERNAL_API_KEY` 或 Scope 模拟用户提权。禁止 Agent Tool Client 转发原始用户令牌给 Owner 或省略[委托路由校验](#九受委托访问令牌)。
