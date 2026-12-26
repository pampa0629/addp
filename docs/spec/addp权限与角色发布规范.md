# ADDP 权限与角色发布规范

本规范定义 Permission Manifest、命名、Role、发布期聚合、Owner 机器权限和生命周期。权限事实以 Manifest、代码声明和 IAM 迁移为准，不以页面按钮、测试夹具或历史摘要推断。

## 目标与唯一事实源

权限分为用户权限、Service/机器权限和运行时授权引用。每项声明必须有唯一 owner、稳定 name、作用域、动作、资源边界、是否可委托和生命周期。模块不得复制同一权限或在前端私自判断授权。Manifest 是聚合输入，运行时仍按 AuthContext、Tenant、Membership、版本、lease 和精确资源复核。

## Permission Manifest 与命名

Manifest 以模块、领域、动作和资源命名，保持稳定、可审计和最小范围。读、写、执行、管理、审批、观察、恢复、清理必须分开；`read` 不推出 `write/execute`，服务身份不推出用户数据权限。权限弃用先迁移声明和角色，再清理旧入口，保留历史审计。

资源范围由 Owner 解释，不能用通配符、名称相似或前端路由代替。DataItem、whole scope、任务、execution、Engine、目录、发布和 Cleanup 分别核对身份。委托权限必须显式声明 receiver、来源和有效期，未声明不得沿 parent 或 Service 身份继承。

## Role 与租户阶段账号

Role 只聚合已登记 Permission，不改变 Permission 语义。平台三员、Tenant User、Service Principal、Worker 和 Runtime 各自保持身份边界；平台管理员不自动拥有业务数据 read，Tenant User 不自动拥有系统管理或机器权限。租户阶段账号仅用于已声明的初始化/迁移窗口，生命周期结束即撤回并推进授权版本，禁止写入长期角色。

## HTTP、Tool 与机器权限

HTTP 路由和 Tool 必须映射到 Manifest 权限，错误统一 401/403/409 等稳定语义。Tool 调用区分普通用户直调、Agent 委托和 Service 身份，委托 token 只能在正式协议声明的接收范围内使用。机器权限只授给固定 owner Service，使用最小 audience、租户/资源作用域和短期令牌，不把 User Bearer 写入任务、日志或后台。

生产 owner 登记机器权限时核对代码 owner、Manifest、部署 identity、服务路由和实际消费者。新增或修改机器权限必须有对应契约、拒绝用例和迁移；不能以本地成功或健康接口证明权限在 Hosted/产品环境正确。

## 发布聚合与生命周期

发布期聚合校验：Manifest 无重复、引用的 Permission 已登记、Role 无未知项、owner 与服务身份一致、废弃权限无新消费者、迁移顺序完整。聚合失败阻断发布，不自动删除未知权限。模块激活时只加载已发布权限，删除/停用时先冻结新增请求、迁移引用、撤销运行时授权，再清理持久事实。

动态条件（租户、成员、授权版本、对象版本、execution lease、审批和当前状态）在实际动作处核验。权限声明不等于当前授权成功，授权成功也不等于业务操作完成。Cleanup、Transfer CDC、Meta 扫描、Develop/Manager 写入和 Service 代理各自保留 Owner 专用权限，不能合并成一个通用超级权限。

## 验证

最小验证包括 Manifest/代码登记、Role 聚合、用户/Service/Worker 身份隔离、越权拒绝、撤权和版本失效、迁移前后权限、固定机器路由及日志脱敏。保留以下专题证据导航：

- 数据项身份清单机器权限：`docs/spec/testing/evidence` 中对应主题；
- Develop 冻结执行事实机器权限：`docs/spec/authorization/Develop工作流读写授权.md`；
- Workflow 私有文件机器入口：`docs/spec/tasks/生产来源与产物扫描.md`；
- Cleanup、Transfer、Meta 和 Tool 的专项验证分别回到各 Owner 正式规范。

T1/CI/浏览器/Hosted/产品验收分层记录，未执行项不得计为通过。


## 兼容旧链接
以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。
<a id="develop-冻结执行事实机器权限2026-11-13"></a>
<a id="workflow-私有文件机器入口2026-11-13"></a>
<a id="一目标与边界"></a>
<a id="七租户阶段的部分授权账号"></a>
<a id="三permission-manifest"></a>
<a id="九发布期聚合"></a>
<a id="二唯一事实源"></a>
<a id="五role"></a>
<a id="元数据查看与-pg-basic-集中采集的权限边界2026-11-01目标已确认"></a>
<a id="八http-与-tool-授权声明"></a>
<a id="六role-assignment-与-scope"></a>
<a id="十一验证"></a>
<a id="十模块生命周期"></a>
<a id="四permission-命名"></a>
<a id="数据项身份清单机器权限2026-10-28"></a>
<a id="生产-owner-登记与机器权限一致性"></a>
