# System OAuth 与 Fosite 实现说明

更新日期：2026-08-28

状态：System 模块正式实现文档。本文记录已接受的协议引擎决策和当前 OAuth 2.0 唯一实现路径。

## 一、架构决策

ADDP 采用 System 内嵌的受控 Fosite 派生版本作为唯一 OAuth 2.0 协议引擎。

- System 继续是唯一 IAM 逻辑权威和唯一 ADDP Auth Server；
- Fosite 只负责标准协议状态机、校验、错误语义和 Handler；
- Principal、账号、MFA、Tenant Context、Role、Permission、owner 资源授权、审计和页面由 ADDP 负责；
- OAuth Access Token 始终为随机 opaque Token，业务模块不接受 ID Token 或外部 IdP Token；
- 不保留自研 OAuth 状态机，不按 grant、Client 或配置分流到第二套实现。

当前受控版本为 `v0.50.0-addp.4`，补丁来源、上游基线与许可证见受控仓库的 [ADDP_FORK.md](https://github.com/pampa0629/fosite/blob/v0.50.0-addp.4/ADDP_FORK.md)。该版将客户端不存在与 Storage 查询故障分开：前者保持认证拒绝，后者返回 503 / `temporarily_unavailable`；撤销与内省响应器保留服务器故障的 5xx，不再将其吞成 HTTP 200；未知或失效 Token 的正常协议语义保持不变。Provider、Strategy、Storage 接口及数据库结构均未改变，无需新增 migration。

受控依赖固定在 `system/backend/go.mod`，通过 `replace` 指向 ADDP 维护、带来源和补丁清单的不可变版本。升级必须重新执行上游测试、ADDP Storage 测试、PostgreSQL 协议测试和 CLI 产品门禁。

## 二、当前协议能力

唯一 Provider 当前组合：

- Authorization Code；
- PKCE，且只允许 `S256`；
- Client Credentials；
- Refresh Token；
- Token Revocation；
- RFC 8628 Device Authorization；
- RFC 8628 Device Token。

当前不组合 OpenID Connect Handler，不允许 `openid` Scope，不发布 Discovery 或 JWKS，也不对外声明 OIDC 能力。OIDC 启用条件见 [IAM OIDC 后续设计](../../docs/plan/ADDP%20IAM协议与身份联合后续设计.md#addp-iam-oidc-启用设计)。

## 三、组件边界

```mermaid
flowchart LR
    Client["Browser / CLI / Service Client"] --> Router["System OAuth Routes"]
    Router --> Bridge["Authentication / Consent Bridge"]
    Router --> Provider["Single Fosite Provider"]
    Provider --> Strategy["ADDP Opaque / Device Strategy"]
    Provider --> Storage["平台数据库 Storage Adapter"]
    Bridge --> IAM["System IAM Services"]
    Storage --> DB[("system schema")]
    IAM --> DB
```

Router 只负责 HTTP 绑定、限流、安全 Header、错误输出和审计适配。Client、redirect URI、Scope、PKCE、grant、Code、Device 和 Refresh 状态由 Fosite Provider 校验。

Authentication/Consent Bridge 把已认证 User、唯一当前 Context、认证强度和授权决定写入 Fosite Session。它不能绕过 Fosite 创建协议状态。

## 四、Session

`IAMSession` 保存重建协议请求所需的稳定事实：Principal、Context、Client、audience、Scope、认证方法、AAL、认证时间和授权版本。

Session 不成为第二 IAM 事实源。Token 签发和 AuthContext 解析仍需回查 Principal、Membership、Role Assignment 和授权版本。

OIDC Claims 和 Headers 的结构能力可以存在于 Fosite Session 实现中，但在未注册 OpenID Handler 时不得产生 ID Token 或对外协议能力。

## 五、Storage Adapter

System 的 Storage Adapter 消费部署选定的平台数据库。租户外部应用的授权码与 PKCE 会话、CLI 设备授权在 PostgreSQL 和 MySQL 上沿用同一套 Fosite 流程。主要映射如下。

| 协议事实 | 平台数据库表 |
| --- | --- |
| OAuth Client | `system.oauth_clients` |
| 浏览器授权交互 | `system.oauth_authorization_requests` |
| PKCE Session | `system.oauth_pkce_sessions` |
| Authorization Code | `system.oauth_authorization_codes` |
| Device Code / User Code / 轮询状态 | `system.oauth_device_authorizations` |
| Token Family | `system.refresh_token_families` |
| Access Token | `system.access_tokens` |
| Refresh Token | `system.refresh_tokens` |

所有 Code 和 Token 入库前立即 Hash。Requester、Client、Scope、audience 和 Context 必须可以从关系数据无损重建，不把整份请求序列化为不可查询的第二事实。

## 六、事务与锁

授权码兑换、Device Code 兑换和 Refresh Rotation 必须通过 Adapter 事务扩展把 Fosite Handler 的多步操作收敛为一个平台数据库事务。

统一锁顺序从 Principal、Token Family、协议请求进入具体 Code/Token 行。事务内禁止 Redis、HTTP、外部 IdP、审计导出或密钥服务调用。

关键约束：

- Authorization Code 和 PKCE 只能成功消费一次；
- 失效 Code 重放必须使 Fosite 能定位并撤销关联 Token Family；
- Device `slow_down` 状态持久化，不能只保存在进程内；
- Device 授权决定和 Token 兑换按数据库状态串行化；
- Refresh 轮换创建新 Token 并消费旧 Token；旧 Token 重放撤销整个 Family；
- 审计写入失败时，协议状态转换和 Token 签发必须回滚。

Authorization Request 的 `requested_at`、`created_at` 和过期点统一以创建事务的
`transaction_timestamp()` 为基准；对应 PKCE Session 使用同一个创建时间与过期点。
批准、拒绝或取消时的 `completed_at` 继续使用决定事务的数据库时间，不能混入应用
时钟，避免宿主机与 PostgreSQL 时钟偏差破坏时间顺序约束。数据库时间读取失败时
回滚创建事务，不使用应用时间兜底。

## 七、公开路由

OAuth 路由统一位于 `/api/v1/system/oauth`，包括 Authorization Request、Device Code、Token、Revocation 和用户同意/Device 决定入口。

System 协议测试与正式 `addp` CLI 使用同一个 `addp-cli` 公共 Client 和同一组生产路由，不维护测试专用授权端点。

公共原生 Client 不配置 Client Secret。loopback redirect URI 只允许 RFC 8252 的 IP 字面量动态端口例外；scheme、IP、path、query 和 fragment必须匹配注册值。禁止 `localhost`、前缀匹配、通配符和回退 URI。

Tenant 外部 Client 由当前 Tenant 的 System IAM 管理接口注册，仍由同一个 `oauth_clients` 表和 Fosite Storage Adapter 消费。它固定为公共 Authorization Code + PKCE Client，只允许 `addp.api` Scope/Audience 和 Refresh Token；管理端不能提交 grant、Scope、Audience、认证方式、Secret 或 Service Principal。授权交互读取和决定都必须校验当前 AuthContext Tenant 等于 Client owner Tenant。

Tenant Client 停用由 IAM 管理服务在单个事务内完成 Client 状态变更、pending Authorization Request 取消、有效 Token Family 撤销和安全审计。Fosite `GetClient` 只返回 active Client，因此停用后新的授权、Code 兑换与刷新同时失败；恢复只恢复注册状态，不恢复已撤销协议事实。

Service Principal 使用独立 Confidential Client 和 Client Credentials；Service Access Token 不可刷新，且必须绑定明确 Tenant Context 或 Platform Service Context。

Client Credentials 的过期点和 `expires_in` 统一使用数据库时间。Fosite 继续负责唯一签发流程，
System Storage 在现有 Client Credentials 事务提交前，用 `clock_timestamp()` 计算剩余
有效期并写入同一个 Fosite Response，避免 Fosite 默认应用时钟与数据库时钟混算。
不足 1 秒、超过 5 分钟或读取时钟失败时返回 OAuth `temporarily_unavailable` 并回滚
Token、Family 和成功审计。客户端仍严格接受 1–300 秒，无额外 Token 接口或宽限分支。

## 八、错误与审计

协议端点使用 Fosite 标准 OAuth error，不包装为普通业务成功响应。授权页面和 Device 页面使用短期、不可猜测且只保存 Hash 的交互 Secret。

日志和审计禁止记录：

- Authorization Header、Cookie、Access/Refresh Token；
- Authorization Code、Device Code、User Code；
- PKCE verifier、Client Secret、Authorization Request Secret；
- 原始 OAuth 表单或包含上述值的 URL。

安全审计记录 Client、Principal、Context、grant、结果、稳定错误类别和风险等级，不记录凭据材料。

### Token 签发分段诊断

按请求 ID 查看 `POST /api/v1/system/oauth/token` 的 `http.request.completed` 日志。总耗时为 `duration_ms`，`diagnostics.oauth_issuance` 下的分段以 `_ns` 结尾，表示该请求在对应操作累计花费的纳秒数。未执行的阶段不填值。成功请求中可按 `service_eligibility_ns` 识别已核验服务资格的机器签发。提前失败的请求若未进入该阶段，仅凭字段缺失无法判断授权类型。

- `rate_limit` 记录进入公开限流到进入处理器或提前拒绝的耗时。`access_request` 包括 Fosite 请求校验，其中 `client_lookup`、`client_compare` 分别记录客户端查询和原配置下的密钥比对。
- 机器身份签发分别记录事务开启、主体加锁（`principal_lock`）和服务资格查询（`service_eligibility`）。`access_response` 覆盖 Fosite 构造响应的过程，包括 Token Family 查询、加锁、写入、签发时钟读取、审计身份补齐和 Token 写入（`access_insert`）。随后记录有效期时钟读取、事务审计与提交，失败时记录实际执行的回滚或失败审计。
- 外层阶段已包含内部操作，不能将所有分段相加。锁操作包含数据库往返和连接等待。用 `failed_stage` 定位最先观察到失败的阶段，`request_canceled` 表示观测结束时请求已取消或超时，两者不足以单独证明慢因。
- 成功审计与签发保持同一事务。请求取消后，只有尚未记录的失败事件使用独立的两秒写入期限，同步尝试一次，保留请求 ID。`audit_persisted` 表示已确认写入。存储不可用、超时或提交结果未知时记录错误，不重复写入，不继续签发。

## 九、受控版本治理

受控 Fosite 派生版本必须：

1. 固定不可变版本和上游基线提交；
2. 维护补丁来源、许可证和差异清单；
3. 合入适用的安全与一致性修复；
4. 通过所选 Handler 的上游测试与 ADDP 回归测试；
5. 不直接依赖移动分支或未审查伪版本。

任何 Provider Factory、Strategy、Storage 接口或协议端点变化都必须同步更新 `docs/spec/addp OAuth授权规范.md`、System Swagger 和 PostgreSQL migration。

## 十、验证

```bash
make test-module MODULE=system
```

完整协议事务需要专用 PostgreSQL 门禁：

```bash
ADDP_SYSTEM_POSTGRES_TEST_DSN='postgres://.../addp_iam_test?...' make test-system-iam-postgres
```

服务令牌时间回归包含数据库与应用时钟偏差、签发耗时、时钟回退及失败事务回滚，
并对 Tenant / Platform 两种 Context 运行。它属于现有 API PostgreSQL 套件，已由
`test-system-iam-postgres` 与 `release-and-t2-gates.yml` 的 System IAM Job 自动覆盖，
无需新增测试入口或 CI 路径登记。

System 的 `go.mod` / `go.sum` 变更同时触发既有 macOS CLI 发布 Job；平台发布登记检查防止该依赖升级选择规则被移除。

正式 CLI 发布还必须运行 `make test-release RELEASE_SUITE=common-python-cli`，验证 wheel 安装、RFC 8252 loopback、Device Flow、刷新、撤销和真实 OS Keychain。
