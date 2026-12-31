# ADDP 登录认证的统一要求

[返回账号权限体系](../concepts/addp账号与权限体系图.md) · [返回登录会话与前端接入](登录会话与前端接入.md) · [返回 API 设计](addp-API设计规范.md)

本文规定 ADDP 的唯一认证主路径、Token/Session 边界、Browser AuthSession、多标签页和 iframe 约束。

## 1. 认证事实与身份

System/IAM 是认证与 AuthContext 权威。用户、服务身份、Client、Tenant、audience、Permission、认证等级、Token Family、授权版本和撤销状态分别记录。外部 IdP Token 不直接进入业务模块，服务身份不能伪装用户。

每个请求核当前 audience、Tenant、Scope、Permission、版本和撤销状态。登录成功不等于资源读取授权，Owner 仍核 DataItem/Execution/Grant。机器身份命名必须稳定、可审计和与用户身份区分。

## 2. 浏览器令牌与日志

Refresh Token 只存受保护的 HttpOnly/同源 Cookie 或等价安全存储，Access Token 不写 localStorage、URL、日志或 DOM。Browser Resource Access Ticket 只绑定当前 User/Tenant、资源、动作、短时限和一次性用途，不能当通用 Token。

Token、Cookie、Authorization、MFA Secret、连接和原始 payload 不进入日志、错误、截图、URL、localStorage 或前端状态持久化。退出、撤权、版本推进和刷新失败都必须使旧凭据失效。

## 3. Browser AuthSession

AuthSession 统一负责登录、刷新、选择 Tenant、step-up、退出、CSRF/Origin 和错误出口。启动恢复先读会话，再读当前 User/Tenant/Role/Permission；任何过期、撤销、上下文变化或读取失败都清空旧业务状态。

多标签页通过同源广播/协调避免并发刷新和重复退出。一个标签的撤权、Tenant 切换或全局退出必须让其他标签重新核验，不得继续使用旧页面结果。失败时只保留安全提示，不重放旧请求。

## 4. Console 与 iframe

Console 是统一公开入口，模块 iframe 不复制认证。请求通过共享 AuthSession/父级上下文，回跳只传稳定路由和状态。Origin/CORS、Cookie、Refresh、iframe 加载、浏览器重启和公开 HTTPS 分开验收。

浏览器访问必须使用同一个完整 Console origin。开发环境由启动脚本把 `CONSOLE_URL` 注入为 `VITE_ADDP_CONSOLE_ORIGIN`，模块直接从 `127.0.0.1`、`localhost` 或其他别名打开时先回到规范入口，避免不同 origin 各自持有刷新 Cookie 而无法协调轮换。

模块不能读取父窗口 Token、私有 storage、其他 Tenant 数据或服务内部认证 API。未认证 401、无权 403、上下文/版本冲突 409、参数/CSRF 400 使用稳定码。

## 5. 登录、恢复和退出

普通登录、外部 IdP、MFA/step-up、TOTP 登记/重置、用户级安全锁、邀请接受和 Tenant 切换都产生审计和授权版本。恢复使用原请求同参读回，不自动续期、换主体、扩大权限或重放未知请求。客户端退出、User 全局退出和外部 IdP 退出分开处理。

## 6. 验收边界

最低证据覆盖新浏览器登录、刷新、重启恢复、Tenant 切换清理、旧 Token 拒绝、多标签页同步、MFA/step-up、CORS/HTTPS、失败提示和日志脱敏。受控浏览器或本机结果不能补推真实 Hosted/生产登录。


## 兼容旧链接

以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。

<a id="11-执行-audience-与机器身份命名"></a>
<a id="21-refresh-token"></a>
<a id="22-access-token"></a>
<a id="23-browser-resource-access-ticket"></a>
<a id="24-认证凭据日志边界"></a>
<a id="61-登录"></a>
<a id="610-当前用户自服务"></a>
<a id="611-租户邀请接受"></a>
<a id="62-启动恢复"></a>
<a id="63-静默刷新"></a>
<a id="64-user-认证保证等级"></a>
<a id="65-上下文切换"></a>
<a id="66-普通-user-的-totp-登记与会话内-step-up"></a>
<a id="67-普通-user-的受控-totp-重置"></a>
<a id="68-主动退出"></a>
<a id="69-http-契约"></a>
<a id="一认证事实与唯一主路径"></a>
<a id="七前端共享能力要求"></a>
<a id="三browser-authsession"></a>
<a id="九完成检查"></a>
<a id="二浏览器令牌存储"></a>
<a id="五console-与-iframe"></a>
<a id="八部署与-cookie-边界"></a>
<a id="六登录恢复和退出体验"></a>
<a id="四多标签页协调"></a>
<a id="用户级安全锁"></a>
