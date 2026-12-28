# Security 发现与策略治理

本规范定义 Security 的发现、评估、保护策略和 Owner 投影边界。纳管状态机、四个字段级策略出口及 Graph 激活/退出屏障以[数据安全与隐私保护实现规范](addp数据安全与隐私保护实现规范.md)为准；模块说明见 `security/CLAUDE.md`。

## 六、敏感发现执行

发现执行只处理已纳管且有明确 owner 的资源。Security 保存 Finding 候选和 Assessment 正式事实，不能把扫描样本、原文或凭据写入通用日志。发现 Worker 使用当前授权、租户和资源引用，撤权、过期、取消或依赖失败立即停止，不将部分结果冒充完整成功。

### 文档正文受控样本

文档正文仅在受控样本、明确权限和预算内读取。读取目的、来源、版本和清理结果必须可回溯，输出只保留分类判定所需的最小事实。没有正文读取权时只能返回元数据或拒绝，不能降级为公开样本。

## 七、Finding、Assessment 与唯一策略编译器

- **Finding**：扫描器发现的候选命中，允许重复和待复核，不是可执行保护。
- **Assessment**：安全人员确认的稳定结论，绑定 owner 资源、版本、来源和审计事实。
- **ProtectionPolicy**：唯一策略编译器根据 Assessment、租户规则和 Owner 契约生成字段级投影。
- **ProtectionProjection**：Manager、Transfer、Develop、Service 等 Owner 消费的最小投影，Owner 在自身出口执行遮盖、抑制或拒绝；Security 不代理原始数据流量。

### 7.1 ProtectionPolicy 首期语义

策略按资源、字段、来源和版本冻结，变更必须递增版本并让旧投影失效。策略只表达已确认的敏感范围和动作，不能由页面状态、CatalogEntry ID 或客户端描述推断。

### 7.1.1 默认方式与角色可选方式

默认方式必须安全拒绝。角色可选方式只有在当前主体、租户、资源和资格均满足时才可使用，选择失效返回专用 409，不能降级为默认成功。纯停用例外、资格复核、显式移除后恢复默认和未支持范围见[数据安全实现规范](addp数据安全与隐私保护实现规范.md)。

### 7.2 ProtectionAccessRequest 与 ProtectionExemption

临时放行必须绑定主体、资源、目的、范围、起止时间和审批事实。Exemption 不是永久 Grant，不能扩大读取范围或绕过 Owner 端口保护。到期、撤销、主体变化或策略版本变化立即失效，清理会话、缓存和待交付结果。

### 7.3 保护定义变化的影响传播

Assessment、Policy、Owner 投影或来源版本变化时，影响的查询、导出、预览、Transfer 和 Service 结果必须重新裁决。已发送内容不可追回，后续请求返回稳定错误并清理未交付结果。仅元数据变化不应伪造正文成功。

## 验收边界

必须分别验证候选发现、Assessment 确认、投影编译、Owner 消费和撤权清理。固定版本、失败记录、未覆盖项和 Hosted 证据见[数据安全历史证据](testing/evidence/Security保护策略与交付验收.md)及各 Owner 专题；本规范不把本地、CI、受控页面或元数据投影当作产品 T4。

## 兼容旧链接

<a id="六敏感发现执行"></a><a id="文档正文受控样本"></a><a id="七findingassessment-与唯一策略编译器"></a><a id="71-protectionpolicy-首期语义"></a><a id="711-默认方式与角色可选方式"></a><a id="72-protectionaccessrequest-与-protectionexemption"></a><a id="73-保护定义变化的影响传播"></a>
