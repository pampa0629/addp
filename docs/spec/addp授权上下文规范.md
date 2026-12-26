# ADDP 授权上下文规范

[返回开发原则](addp开发原则.md) · [返回数据安全规范](Security投影同步与出口执行.md) · [返回测试总入口](addp测试与验收规范.md)

本文定义用户、服务身份和执行委托在 ADDP 内的唯一授权入口。模块不能自行解析 JWT、直查 IAM、拼接 Permission 或把元数据可见当作内容可读。

## 1. 唯一调用链

浏览器／客户端携带 AuthSession → Gateway 验证并建立 AuthContext → System 解析租户、主体、角色、Permission、版本和撤权状态 → 业务服务按动作声明资源范围 → System 或对应 Owner 复核当前 Grant → 运行时获得短时、一次性、最小范围的执行引用。每一跳只传递必要的身份事实，禁止把凭据、原始 Token 或内部错误下发给用户。

## 2. AuthContext 语义

AuthContext 至少包含 `principal_id`、`principal_type`（User/Service/Agent）、tenant、client、session、role/Permission 版本、请求／执行 ID 和认证状态。主体、租户、客户端、Session 和权限版本必须相互匹配。已撤权、过期、跨租户、旧会话和缺少当前上下文均拒绝，不能用历史签发结果恢复。

内部委托必须同时携带原用户事实、受托服务身份和当次执行标识。Agent 或 Worker 不能把自己的权限升级成用户权限，服务身份也不能伪造普通用户。异步任务保存的是受限委托和来源快照，不能保存可复用长期凭据。

## 3. 权限计算

权限判断顺序为租户与资源归属、当前主体与 Session、显式 Permission、资源状态与动作条件、来源授权和版本／并发条件。缺少任一环节即拒绝。公开路由只返回安全 DTO，管理面、代理消费和原始下载各自使用独立 Permission。

### 同步 BFF

Gateway 只转发经过 AuthContext 的用户请求。服务不得从 query、header 或 URL 自行推断租户和主体。前端预览成功只表示当前代理链路成功，不能代表 DTO 中展示的原始地址可公开直连。

### 计算执行

执行授权绑定用户、资源集合、服务身份、execution/attempt 和有效期。Runtime 只能兑换一次性引用，读取时再次核验 Grant、资源版本和撤权。查询、导出、原始下载、写入和删除不能共享一个宽泛 Permission。

### 内部任务与 Worker

任务创建保留发起人和委托服务身份。Worker claim、lease、恢复和取消均核 execution、attempt、租约和当前权限。恢复不继承已撤销的旧凭据，旧游标和旧版本必须按契约拒绝。

### Manager 剖析与模型快显

剖析、快显和模型成果分别绑定精确 DataItem、配置／计划版本、源 Grant 和结果 Owner。Meta 结构事实不等于内容授权。只有当前授权、完整组成和独立物理结果均成立才可读取成果。

### Develop GeoPackage 与 Transfer

GeoPackage 写入、Transfer 单对象导入和 CDC 运行必须绑定源、目标、任务、执行者和本次 execution。上传者、任务 Owner、读取者和服务身份分开验证。目标写入成功不自动授予源读取权，删除任务不等于物理成果已清理。

### Notebook 会话

交互 Session 使用发起用户的当前 AuthContext 和短时服务引用。Notebook 不得接触存储密钥、Catalog OAuth、数据库密码或可复用 Runtime Token。会话断开、撤权和过期立即阻断后续读取。

### Owner Grant 与资产履约

Owner Grant 由正式授权入口签发，绑定租户、资源身份、完整组成、用途、版本和有效期。组成变化、源路径变化、重建或指纹变化需要显式重扫或重绑。历史签发记录只用于审计，不作为当前访问授权。

### 目录责任与源数据授权

Catalog 责任、业务授权和源数据授权互相独立。目录可见、Meta 已扫描或页面出现名称，都不能代替内容 Grant。个人与组织来源按并集判定，但成员退出、责任变更和自然到期会影响下一次读取。

## 4. 共享中间件与 OAuth

所有模块复用 Gateway AuthContext、System Permission 和共享 AuthSession。OAuth access token 只在边界验证，refresh token 只由认证服务持有。禁止日志、URL、环境变量、查询结果和错误正文泄露 Token、Client Secret、数据库密码或原始凭据。

## 5. 禁止事项

禁止模块直查 IAM、SQL 写授权、直签用户 Token、按 URL 猜租户、把服务身份当用户、从元数据推导源授权、跨请求复用未绑定引用、为失败扩大权限或用重试掩盖撤权／版本冲突。

## 6. 验证与缺口

最低验证覆盖用户、服务和委托三类身份，跨租户拒绝、撤权、过期、版本冲突、一次性引用、失败清理和敏感信息脱敏。权限、迁移和公共契约变更需跑对应标准门禁。没有真实 Owner、源服务、浏览器或 Hosted 条件时，保留“未覆盖”，不把本地或 CI 结果升级为产品验收。

<a id="一、目标"></a><a id="二、唯一调用链"></a><a id="三、authcontext-语义契约"></a><a id="四、身份和上下文校验"></a><a id="五、权限计算"></a><a id="5.1-同步-bff-授权"></a><a id="5.2-计算执行授权"></a><a id="本人当前角色自查"></a><a id="执行发起人的当前角色核验"></a><a id="5.2.1-内部任务执行授权"></a><a id="5.2.2-manager-剖析执行授权"></a><a id="5.2.3-精确组成模型快显执行授权"></a><a id="5.2.4-develop-geopackage-工作流的精确读写"></a><a id="5.2.5-transfer-单对象导入执行授权"></a><a id="5.3-notebook-会话授权"></a><a id="5.4-owner-resource-grant-与-asset-履约"></a><a id="5.5-目录责任、业务授权决定与源数据授权"></a><a id="5.6-关系表写入授权"></a><a id="六、共享中间件"></a><a id="七、oauth-与-refresh-token-要求"></a><a id="八、禁止事项"></a><a id="九、实施范围与验证"></a>


<!-- 兼容旧链接：主题已归并到现行规则，保留旧锚点。 -->
<a id="51-同步-bff-授权"></a>
<a id="52-计算执行授权"></a>
<a id="521-内部任务执行授权"></a>
<a id="522-manager-剖析执行授权"></a>
<a id="523-精确组成模型快显执行授权"></a>
<a id="524-develop-geopackage-工作流的精确读写"></a>
<a id="525-transfer-单对象导入执行授权"></a>
<a id="53-notebook-会话授权"></a>
<a id="54-owner-resource-grant-与-asset-履约"></a>
<a id="55-目录责任业务授权决定与源数据授权"></a>
<a id="551-事实与职责分开"></a>
<a id="5511-元数据查看与数据读取"></a>
<a id="552-接入阶段与-catalog-独立性"></a>
<a id="553-责任变化与访问规则生命周期"></a>
<a id="554-逻辑资源目标与执行约束"></a>
<a id="555-直接授权业务批准与明确交接"></a>
<a id="556-直接批准与授权管理"></a>
<a id="557-dataitem-授权的统一目标契约"></a>
<a id="558-任务产出数据与初始使用权"></a>
<a id="56-关系表写入授权"></a>
<a id="81-集合检索的候选鉴权与续查"></a>
<a id="develop-原生查询的来源授权与执行绑定"></a>
<a id="intent封存与领取"></a>
<a id="meta-集中采集权限与范围已确认"></a>
<a id="一目标"></a>
<a id="七oauth-与-refresh-token-要求"></a>
<a id="三authcontext-语义契约"></a>
<a id="上传新数据初始使用权"></a>
<a id="九实施范围与验证"></a>
<a id="二唯一调用链"></a>
<a id="五权限计算"></a>
<a id="八禁止事项"></a>
<a id="六共享中间件"></a>
<a id="发布恢复与成果回执"></a>
<a id="四身份和上下文校验"></a>
<a id="执行期限与源读取"></a>
<a id="接收人与初始期限"></a>
<a id="文件组成的消费与交付"></a>
<a id="生产者与办理单元"></a>
<a id="用户与编排身份"></a>
<a id="续办终态与限定补扫"></a>
<a id="逐目标新建授权与单次保存批准"></a>
<a id="首次新建与真实提交"></a>
