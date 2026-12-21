# ADDP 登录认证的统一要求

更新日期：2026-08-27

## 一、认证事实与唯一主路径

- System IAM 管 User、账号、外部身份、Tenant Membership、Role 和会话。仅签发随机 opaque 用户访问令牌，不签发或解析用户 JWT。唯一解析入口为 `GET /api/v1/system/auth/context`。

- 浏览器登录、MFA、上下文选择／切换、会话签发及刷新使用数据库权威时间。需要取锁的操作必须在取得相关事实锁后读取当前语句时间并复核过期；不使用应用时间或等待锁前的事务开始时间。数据库取时失败不签发、不消费、不回退其他时间源。凭据快照校验使用同一数据库时间源，继续严格拒绝未来创建、过期或非法凭据；Family 最终期限及 TOTP 防重放规则保持不变。
- 业务模块只消费 AuthContext，不解析令牌或从 `/users/me` 推断身份。Web、CLI 和外部 Agent 见 [OAuth 授权规范](addp%20OAuth授权规范.md)。

浏览器请求的唯一认证主线为：

```text
HttpOnly Refresh Token Cookie
  -> Browser AuthSession 静默恢复或轮换
  -> 内存 User Access Token
  -> Authorization: Bearer <access_token>
  -> System AuthContext
  -> owner 模块权限校验
```

禁止保留 JWT、本地持久化 Access Token或 URL query Token 等平行路径。

内部服务请求的唯一认证主线为：

```text
独立 Confidential OAuth Client
  -> POST /api/v1/system/oauth/token
     (client_credentials + tenant_id | context_type=platform)
  -> System 校验 OAuth Client、Service Principal 与目标 Context
  -> 短期 Service Access Token
  -> Authorization: Bearer <service_access_token>
  -> System AuthContext
  -> owner 模块精确 Permission Guard
```

Service Access Token 有效期最多 5 分钟且不可刷新。每个模块独立持有 Client Secret，
System 只保存 BCrypt Hash；Secret 轮换使旧 Client Credential 立即失效，Service Principal
的 Membership、Role、Tenant 或 `authorization_version` 变化使已签发 Token 立即失效。
owner 路由不得接受共享 Internal API Key、`X-Tenant-ID` 或 User Token 代传来构造服务身份。

Meta 采集检查、Develop 文件授权、Manager 画像与文件和影像处理、Transfer 对象导入与 FileGDB 导出，以及 Develop 和 Transfer 的执行主体角色解析，在提交前通过 `GET /api/v1/system/auth/context` 核验当前租户、机器主体、服务客户端与对应执行权限。其他租户的角色分配也可能使同一主体的缓存令牌失效。只有身份查询返回 401 时，才允许按租户和被拒令牌精确清除缓存、重新取票并用不同令牌复查一次。拒绝、限流、核验失败或身份不匹配时不得提交。业务请求使用核验通过的同一令牌，仍由 System 在执行时裁决。业务 POST 遇到 401 只清除对应的缓存令牌并返回失败，禁止自动重发。

服务代发导出时，机器认证主体与原始发起用户分别记录。Manager／Develop 的导出会话从已验证 User AuthContext 保存用户，派发前冻结 execution UUID 与完整请求摘要；Transfer 仅用自身 tenant Service Access Token 调用导出 owner 的来源核验接口，不能接受请求自报用户或回调地址。owner 必须同时校验固定 `addp-transfer` Service Client、不可委托且不可租户定制的 `<owner>.export_provenance.read` Permission，以及会话租户、UUID、摘要和有效待执行状态。该 Permission 只授予 `tenant.transfer_runtime`，不授予 User Role；`platform.transfer_runtime` 的 `system.runtime_registry.read` 只用于通过 System 获取受信 owner Backend 地址。响应只提供匹配会话的发起用户事实，不返回源数据、文件或凭据；Transfer 只用于 `triggered_by` 与 Monitor 本人读取隔离，不能作为 Execution Authorization 使用。普通机器执行保持无人类归属。

Tenant 管理员创建“服务账号”时，System 必须在同一事务内创建 Tenant-owned Service Principal、
该 Tenant 内唯一 Membership，以及与其一对一绑定的 Confidential OAuth Client。管理端只把它们
作为一个服务账号聚合对象暴露：Client ID 不可修改，Client Secret 只在创建或轮换成功响应中
返回一次，列表、详情、审计和日志不得返回 Secret 或 Hash。暂停服务账号必须同时暂停 Principal、
Membership 和内部 OAuth Client，并撤销已签发的活动 Token Family；恢复也必须原子恢复三者。

Tenant-owned Service Principal 不得加入其他 Tenant。它可以通过 Role Assignment 获得其 owner
Tenant 内明确允许 Service Principal 持有的 Tenant Role，但不能持有只允许 User 的管理角色。
平台内置 `addp-*` Runtime Service Principal 仍由启动配置和 System Bootstrap 管理，不进入租户
服务账号的可编辑列表。

### 1.1 执行 audience 与机器身份命名

Execution Audience、OAuth Client ID 和 Service Principal 是三个独立概念，不得因为当前存在一对一映射就混用名称：

- Execution Audience 是执行授权协议中的逻辑消费方标识，固定使用模块或 Runtime 稳定标识，不加 `addp-` 前缀，例如 `model`、`quality`、`develop`、`transfer`、`service`、`duckdb`。
- 机器身份使用的 Confidential OAuth Client ID 和 Service Principal 名称固定使用 `addp-<module_or_runtime>`，例如 `addp-model`、`addp-quality`、`addp-develop`、`addp-service`、`addp-duckdb`。
- System 是 audience 到唯一 OAuth Client ID 的映射事实 owner。消费 Execution Authorization 时必须同时校验 audience 和当前 Service Principal 所属 OAuth Client，不能仅比较字符串是否相等。
- audience 不接受 OAuth Client ID、服务进程名、前端包名或容器名作为别名。积极开发阶段修正命名时直接切换唯一标识，不保留旧 audience 兼容值。

当前标准映射为：

| Execution Audience | OAuth Client ID / Service Principal |
| --- | --- |
| `model` | `addp-model` |
| `quality` | `addp-quality` |
| `develop` | `addp-develop` |
| `transfer` | `addp-transfer` |
| `service` | `addp-service` |
| `duckdb` | `addp-duckdb` |
| `spark` | `addp-spark`（内置 Spark Runtime 的只读联邦查询，复用现有机器身份） |
| `ontology` | `addp-ontology`（仅内部语义投影，无业务 Engine 访问范围） |
| `manager` | `addp-manager`（仅固定剖析完整来源契约，不消费通用 Engine Access） |

Spark 查询的 `spark` audience 首版只接受 Develop 功能资格与 `read` 效果，不继承 Service 的样例执行资格，不签发 write/ddl/external_effect。派生子执行授权仍由持真实执行租约的 Develop 发起，消费方为既有 `addp-spark`；源 Engine 连接每次绑定 authorization ID、execution ID、Engine ID、Tenant、期限和精确效果校验。此映射不表示查询 HTTP 入口已上线，也不替代集群计算目标与源数据授权分别校验。

`system.execution_authorization.create` 是用户从当前权限派生短期 Execution Authorization 的机制权限，固定为低风险、Tenant 可定制且不可委托。该权限单独不授予任何数据读写或 Engine 控制面能力；System 签发时必须继续校验 audience 对应的功能 Permission、全部 effect Permission 与目标 Engine 边界。Tenant 自定义角色需要执行 Develop 查询时，必须显式同时授予 `system.execution_authorization.create`、`develop.task.execute` 和对应的 `develop.data_*.execute`，不得以 Tenant 管理员角色作为执行授权的隐式前置。

Manager 手工剖析使用 owner 固定签发入口，不开放通用 audience／效果选择；其 all-of 功能门槛为 `manager.data_profile.execute` 与 `manager.data_item.read`，不额外要求通用 `.create`，也不因此获得通用创建能力。System 仍从真实 pending v6 execution 反查完整来源、当前 User 资格和全部源规则。固定消费只允许 `addp-manager` Tenant Service、已有 `.execute` 和同一真实执行租约，不授予通用 Engine Access。具体契约见授权上下文规范 5.2.2。

Tenant Runtime 必须提交正整数 `tenant_id`，并绑定该 Service Principal 的有效 Membership。
平台控制面必须显式提交 `context_type=platform`，只允许平台所有 Service Principal 的专用
Platform Service Role；平台三员 Role 仍只允许实名 User。两种 Context 参数互斥，不能用
空 Tenant、默认 Tenant 或任意 Tenant Membership 模拟平台控制面权限。

每枚 User Access Token 必须绑定且只能绑定一种会话模式：

- `platform`：进入 Platform Realm，不携带当前 Tenant，也不激活 Tenant 权限；
- `tenant`：绑定一个有效 Tenant Membership 和唯一当前 Tenant，不携带平台角色权限。

切换 Tenant 或切换平台/租户模式时必须原子撤销当前 Browser Token Family 并创建绑定目标 Context 的新 Family，不能原地修改 Family，也不能在一个 AuthContext 中合并多个 Tenant 或混合平台与 Tenant 权限。浏览器切换不改变既有 CLI / OAuth Family。

授权事实变化必须递增 Principal `authorization_version`，旧 Access Token、Delegated Access Token 和 Browser Resource Access Ticket 因版本不匹配立即失效；仍有效且未撤销的 Refresh Token Family 可以在下一次 Refresh Token 轮换事务中推进到 Principal 当前授权版本，并按新事实重新签发派生凭据。Principal、凭据、Tenant Membership 或 Tenant 失效，以及 Refresh Token 重用等身份或会话安全事件仍撤销受影响 Family，必须重新登录。不得为自我授权或某个前端建立专用换票接口。

## 二、浏览器令牌存储

### 2.1 Refresh Token

Web Refresh Token 只能存放在 System 设置的 HttpOnly Cookie 中：

- JavaScript 不可读取；
- `SameSite=Lax`；
- Path 为 `/api/v1/system`；
- 生产环境 `Secure=true`；
- 每次刷新都轮换；
- 重用旧 Refresh Token 时撤销整个 Refresh Token Family。

### 2.2 Access Token

Access Token 只能保存在当前 JavaScript 运行时内存中：

- 不写入 `localStorage`、`sessionStorage`、IndexedDB 或持久化 Pinia 插件；
- 不进入 iframe URL、下载 URL、浏览器历史、Referrer 或日志；
- 页面刷新或新开标签页后，通过 Browser AuthSession 静默恢复；
- 用户资料可以按现有规则缓存，但缓存资料不代表已认证状态。

### 2.3 Browser Resource Access Ticket

无法设置 Authorization Header 的原生图片、媒体、下载和三维资源请求统一使用 Browser Resource Access Ticket：

- System 在第一方 Web 登录和 Refresh Token 轮换事务中签发；
- 使用 `addp_rat_` 前缀的随机 opaque 值，数据库只保存 SHA-256 Hash；
- 与当前 Refresh Token Family 关联，退出、Family 撤销或旧 Refresh Token 重用时同步撤销；
- 有效期不超过当前 User Access Token，默认 15 分钟；
- 通过 `addp_resource_access_ticket` HttpOnly Cookie 传输，不返回给 JavaScript；
- 每个 Owner 使用独立 Path，例如 Develop 为 `/api/v1/develop`、Manager 为 `/api/v1/manager`、Standard 为 `/api/v1/standard`；Develop 仅将该票据用于导出会话文件等浏览器原生 GET/HEAD 资源，不得用于普通 JSON API；
- Owner 只允许明确声明的 GET/HEAD 资源路由消费，普通业务 API 不接受该票据；
- 不进入 URL、浏览器历史、Referrer、日志或前端持久化存储。

### 2.4 认证凭据日志边界

任何访问日志、应用日志、错误日志和审计详情都不得记录认证请求体、认证 Header、Cookie 或凭据明文。禁止记录的值至少包括密码、TOTP/恢复码、MFA Challenge、Context Selection Ticket、OAuth Authorization Code、PKCE Verifier、Client Secret、API Key、User Access Token、Refresh Token、Resource Access Ticket 和 Delegated Access Token。

Gateway AccessLog 只服务于外部 API Key 请求的性能、缓存和限流统计，不记录 Browser Bearer、Cookie 或公开认证请求。Gateway 不采集任何请求体；Query 参数进入 AccessLog 前必须按敏感字段策略脱敏。System AuditLog 记录认证和授权领域事件，但只允许保存稳定事件事实、实体标识、结果和非敏感原因码，不得保存上述凭据。

System 的统一 AuthContext 校验拒绝凭据时，以 INFO 记录 `iam.auth_context.rejected` 运行日志，复用本次请求的 `request_id` 和固定 `reason` 原因码。查到凭据记录后，附带 `credential_kind`、`credential_id` 和 `family_id`；三种记录类别分别为 `access_token`、`resource_access_ticket`、`delegated_access_token`，对应 System 的 Access Token、Browser Resource Access Ticket、Delegated Access Token 表。内部 ID 使用十进制字符串，只从本次失败实际消费的快照复制，不重新查询、不由令牌内容推导。格式错误或查无记录时不附带记录 ID。

原因码只使用既有凭据校验枚举，区分令牌过期／撤销、来源令牌过期／撤销、Family 过期／撤销、主体或成员关系失效、授权版本不匹配及上下文无效等条件；无法识别的未授权错误统一为 `authentication_required`。日志不包含 Token、Hash、Header、Cookie、原始错误、完整快照或身份详情，不增加审计写入和数据库查询。公开 HTTP 错误继续使用既有认证失败响应，不返回内部原因或记录 ID。该事件覆盖进入 System AuthContext 校验的凭据拒绝，不代表登录、MFA、Refresh 或业务权限拒绝的通用事件；未进入凭据校验的缺失 Bearer 请求没有内部令牌记录可归因。依赖故障继续使用 `iam.auth_context.resolve_failed`，不能混作凭据无效。

## 三、Browser AuthSession

`common-frontend` 提供唯一 Browser AuthSession 实现。Console 和所有模块前端必须通过共享能力完成：

1. 应用启动时恢复现有 Cookie 会话；
2. 将 Access Token 仅保存在内存；
3. 根据 `expires_in` 在到期前主动刷新；
4. 401 时只执行一次兜底刷新和请求重试；
5. 多个并发请求共享同一个刷新 Promise；
6. 同 origin 多标签页只允许一个刷新请求；
7. 广播 Token 更新、会话失效和退出事件；
8. Refresh 失败时区分无会话、网络故障和服务不可用，不因瞬时网络错误直接清除会话。

Role Assignment 自然到期不等同于 Access Token 或 Browser Session 到期。共享 AuthStore 必须按当前 AuthContext 中最近的 `valid_until` 更新候选权限并重新读取 `/auth/context`，不等待 Access Token 主动刷新，也不要求用户重新登录。到期的缓存 Assignment 不再提供候选权限；其他有效 Assignment 保留。读取失败时不得恢复已到期的候选权限，瞬时网络故障不清除登录状态。标签页从后台或休眠恢复时必须重新检查到期边界；Context 切换、退出和 Store 销毁时清理旧上下文的计时与监听。计时与恢复检查只在共享认证层实现，模块不得另建权限刷新流程。浏览器时间只用于界面收敛，最终授权和 Assignment 有效性仍由 System 的数据库时间决定。

顶层页面通过 HttpOnly Cookie 调用：

```text
POST /api/v1/system/refresh
credentials: include
```

生产环境必须经当前 origin 的 Gateway 路径访问，不直接拼接 System `8180` 端口。

## 四、多标签页协调

Refresh Token Family 采用严格轮换。跨标签页刷新互斥仍是安全要求，不是可选优化；但服务端必须区分正常并发竞争和已经完成轮换后的历史 Token 重用：

- 请求开始时读取到当前、未使用的 Refresh Token，但进入事务并等待锁后发现它已被另一事务轮换，属于正常并发竞争；本次请求返回可重试冲突，不撤销 Family，也不记录高风险重用事件；
- 请求开始时已经读取到 `used_at` 和已建立的 replacement 链，属于历史 Refresh Token 重用；本次请求返回未授权，并在同一事务设置 `reuse_detected_at`、撤销整个 Family 及全部派生票据、写入高风险审计；
- 无效、过期、已撤销 Token 一律返回未授权，不得通过错误内容泄露 Token 是否存在或 Family 状态。

同 origin 页面统一使用：

- Web Locks API：锁名固定为 `addp-auth-refresh`，保证单一刷新者；
- Context Switch 使用独立 Web Lock `addp-auth-context-switch`，并与 refresh 遵守统一锁顺序；
- BroadcastChannel：频道固定为 `addp-auth-session`，广播 Access Token、过期时间、退出和失效事件；
- 不支持 Web Locks 时，在 BroadcastChannel 上使用带租约和超时的刷新主节点协议。

收到其他标签页的新 Access Token 后，本标签页只更新内存状态，不再次调用 Refresh API。

跨标签页的 `token-request` 回复必须回带同一 `requestId`，仅由该请求的等待者接收；不得把回复当作新的令牌轮换通知，覆盖其他活动标签页的令牌。401 强制刷新不能被这类回复满足，即使回复中的令牌不同或本地到期时间更晚。并发刷新只有收到实际轮换的新令牌通知后才能复用结果，否则仍须在全局刷新锁内调用 Refresh API。到期时间只用于有效期判断，不作为轮换先后顺序；实际新令牌的有效期可能更短。

页面启动时可以优先复用其他标签页广播的内存 Access Token，但本地过期时间不能证明该 Token
仍被服务端接受。初始化阶段读取 `/users/me` 或 `/auth/context` 返回 401 时，Browser AuthSession
必须在全局刷新锁内强制刷新并重试初始化请求一次；只有 Refresh 本身返回认证失败，或重试后的
初始化请求仍返回 401，才能把会话判定为失效并进入登录页。

用户主动退出时，当前页面调用 System `/logout`，随后广播退出事件。其他标签页必须立即清空内存状态并进入登录页。

## 五、Console 与 iframe

Console 是 iframe 模式下唯一的浏览器会话协调者。

```text
Console Browser AuthSession
  -> iframe 加载，不携带 Token
  -> iframe 发送 addp-auth-ready
  -> Console 校验 event.origin 和 event.source
  -> Console 发送 addp-auth-token
  -> iframe 只在内存中保存 Token
```

约束：

- 开发环境和生产环境使用同一套 `postMessage` 协议；
- Console 根据模块配置生成允许的 origin，不使用 `*`；
- iframe 必须验证父窗口 origin 和消息来源；
- Console 刷新 Access Token 后向当前受信任 iframe 推送更新；
- Token 更新后重新读取 AuthContext 时，候选权限保持清空。Console 必须区分授权事实尚未加载与已确认拒绝访问：保留当前路由的 iframe 实例，但隐藏其内容并阻止交互；读取失败时提供重试，不把故障显示为权限拒绝。同一 Principal、Context 和 Tenant Membership 的新授权仍允许当前页面时，恢复原 iframe，保留内存中的未保存修改。权限撤销、身份或上下文改变、退出以及导航到其他页面时，必须卸载旧 iframe；新页面只能在权威授权确认后加载，不得沿用旧权限或跨上下文恢复草稿。
- 模块共享路由守卫必须等待当前 AuthContext 读取完成再判断页面权限或按权限选择模块落地页；`handlesForbidden` 只表示页面自行处理权限拒绝，不得跳过授权事实初始化。等待期间 Token 或请求被替换时，以最新请求为准。读取故障或授权事实缺失时取消本次导航，不跳转到权限拒绝页，也不沿用旧权限；明确认证失效走登录流程，权威结果确认撤权才拒绝页面访问。页面按权限收敛标签或 query 时同样必须等待权威结果，不得在候选权限暂时清空时改写当前地址。
- 已认证会话的 AuthContext 故障重试由 Console 通过共享授权刷新动作轮换 Token，使用现有可信推送让保留的 iframe 同步重读 AuthContext；不得只重读 Console 的权限而恢复仍缺少授权事实的模块。尚未完成的会话初始化仍由共享初始化流程重试。
- iframe 不把父级 Token 写入任何持久存储；
- iframe 中的模块刷新页面后重新发起握手；
- iframe 在认证超时窗口内使用同一个 `requestId` 重发握手消息，收到 Token、Logout 或 Error 后立即停止；Console 必须按幂等请求处理重复消息；
- iframe 等待认证期间保持初始化状态，不跳转到模块登录页；
- 模块作为顶层页面独立运行时，由自身 Browser AuthSession 通过 Cookie 恢复会话。

所有模块的独立顶层界面与 Console iframe 都使用 Console 同 origin 的 `/module-ui/{frontend}/...`，
Portal 使用 `/portal/...`，Workbench Data Application 使用 `/data-apps/:application_id`。
独立界面仍由对应模块渲染，不要求套用 Console 外壳。生产环境由 Nginx 提供，开发环境由
Console Vite 将正式路径反向代理到对应 owner 前端。直接在浏览器打开模块开发端口时，开发服务器
必须在页面脚本执行前跳转到 Console 同 origin 的正式入口，并保留模块内 path、query 和 fragment；
开发端口只承担内部前端服务，不形成第二个顶层认证 origin。这样所有顶层入口继续使用同一个 Web Lock、
BroadcastChannel 和 Refresh Token Family 协调域，不需要在新窗口 URL、`window.opener` 或持久化
存储中传递 Access Token。

此协调范围仅限同一浏览器配置下的同 origin 页面；不同浏览器、设备和隐私窗口拥有独立会话。
模块独立部署于其他站点时，在该站点独立登录，不跨 origin 传递或共享 Token。
开发入口必须复用 `common-frontend` 的统一 Vite 配置能力；不得通过放宽 Refresh Token 重用检测、
增加旧 Token 宽限期或业务模块自行刷新来补偿跨 origin 的入口设计。

获取 Web Lock 与接收 BroadcastChannel 消息属于不同的异步步骤。强制刷新获取锁后，应短暂等待
本次尝试开始之后产生的更新 Token；只有其值不同于本次开始时观察到的 Token 且
仍可用，才可以合并此次刷新。旧的未过期 Token 或仅重报
其过期时间的消息不能结束该等待或绕过 System Refresh API。

旧的 `?token=` iframe 参数和路由守卫 query Token 解析必须删除。

## 六、登录、恢复和退出体验

按登录、恢复、上下文切换和退出核对会话变化。共享前端接入与 HTTP 契约在同一专题。

<a id="用户级安全锁"></a><a id="611-租户邀请接受"></a><a id="610-当前用户自服务"></a><a id="69-http-契约"></a><a id="68-主动退出"></a><a id="67-普通-user-的受控-totp-重置"></a><a id="66-普通-user-的-totp-登记与会话内-step-up"></a><a id="65-上下文切换"></a><a id="64-user-认证保证等级"></a><a id="63-静默刷新"></a><a id="62-启动恢复"></a><a id="61-登录"></a>[登录会话与前端接入](登录会话与前端接入.md) · <a id="七前端共享能力要求"></a>[七、前端共享能力要求](登录会话与前端接入.md#七前端共享能力要求)

## 八、部署与 Cookie 边界

- 生产环境推荐统一 origin，通过 Nginx/Gateway 访问 Console、模块前端和 `/api`。
- 开发环境 iframe 与独立模块均由 Console origin 代理 `/module-ui/{frontend}/...`；Portal `/portal/...` 与 Workbench Data Application `/data-apps/...` 同样保持同源。直接打开模块开发端口先跳转，避免一个 Browser Family 被多个顶层 origin 同时轮换。
- System CORS 必须允许已分配的开发 origin，并允许 credentials，供模块独立调试使用。
- Cookie 不按端口隔离，但按 hostname 隔离；`localhost` 与 `127.0.0.1` 不共享会话。
- 不同域名、浏览器 Profile、设备和无痕会话默认独立登录。
- 不通过扩大 Cookie Domain 来模拟跨部署 SSO；需要跨域 SSO 时另行设计正式身份协议。

## 九、完成检查

- [ ] Access Token 未写入任何浏览器持久化存储。
- [ ] Console iframe URL 和新窗口 URL 不包含用户 Access Token。
- [ ] 图片、媒体、下载和三维资源 URL 不包含 User Access Token 或 Resource Access Ticket。
- [ ] Resource Access Ticket 只在 Owner 明确允许的 GET/HEAD 资源路由生效。
- [ ] iframe 使用受信任 origin 的认证握手。
- [ ] 页面刷新、新标签页和浏览器重启可在有效 Family 内静默恢复。
- [ ] 多标签页同时到期时最多一个刷新成功，其余请求返回可重试冲突，且不会触发 Refresh Token 重用撤销。
- [ ] 401 只重试一次，不形成刷新循环。
- [ ] Role Assignment 或 Role Permission 变化后旧 Access Token 立即失效，有效 Family 可通过唯一 Refresh 路径推进授权版本并静默恢复。
- [ ] Principal、密码/MFA、Tenant Membership、Tenant 或 Refresh Token 重用等安全事件仍撤销 Family，不能通过授权版本推进恢复。
- [ ] 用户退出会同步到其他标签页和 iframe。
- [ ] 会话撤销后顶层 Console 进入带原路径 `redirect` 的登录页，iframe 不停留空白页。
- [ ] iframe Refresh 的非认证故障不清理会话，不发送 `addp-auth-logout`。
- [ ] Access Token 只绑定 `platform` 或一个当前 Tenant，上下文切换后旧权限不会继续生效。
- [ ] 多 Context 登录在选择前不签发业务 Token，Selection Ticket 过期、重放和并发消费均失败。
- [ ] Browser Context Switch 撤销旧 Web Family，但不改变既有 CLI / OAuth Family。
- [ ] 登录、MFA、Context Selection、OAuth、Token 和 Secret 请求体未进入 Gateway AccessLog、System AuditLog 或应用日志。
- [ ] Console、一个 iframe 模块和一个独立模块完成自动化或在线验收。
