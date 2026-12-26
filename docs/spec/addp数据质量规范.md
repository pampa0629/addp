# ADDP 数据质量规范

## 目标与边界

Quality 管理规则、方案、执行结果和问题闭环。规则与方案属于领域层，首期执行适配只支持 PostgreSQL；不得把 PG SQL、表路径、驱动池或字段方言暴露为通用规则语义。通用执行、权限和租约见[任务契约](tasks/模块任务契约.md)和[执行记录与租约](tasks/执行记录与租约.md)。

## 规则、方案与冻结执行

规则参数使用 `addp.quality.rules/v1`，支持 field/value、null、range、format、length、enum、unique、foreign key、row_count 和受控 `relational_assertion`。表达式是结构化 JSON，禁止 SQL、任意函数、类型转换和自由字段引用。组合键用有序 `columns`，跨表绑定必须与表达式完全匹配，所有参照资源进入目标快照、授权和问题作用域。

Standard 导入必须冻结已发布数据元修订、原始 rule_key 和参数。Model 导入须明确逻辑字段到实际目标的绑定，不能按名称或 grain description 猜表/主键。来源变化报冲突，不悄悄采用最新版本。质量方案保存 `owner_domain_id` 可为空，域是治理归属，不是权限范围；历史执行使用冻结快照。

触发时锁方案，在 `execution_config` 保存 version、完整目标、target_key、规则、超时和来源摘要。Worker 拒绝缺失、非法或旧版快照，不回读当前规则、Standard、Model 或 Catalog。服务端按规范 ResourceLocator 计算目标身份，客户端不能指定 item/node ID。相同方案与目标集合只允许一条活动 execution。

## 引擎、授权与执行

保存方案时以当前租户服务身份读取引擎描述、生命周期、表和字段，执行时由 Execution Authorization 取得本次目标连接。手动运行要求当前 User 对精确目标有 read，System 拒绝返回 403/`permission_denied`；编排运行沿父 execution 血缘，在 claim 后按当前 attempt/lease 派生子授权。不得复制凭据或以 Service Token 替代用户授权。

Worker 使用公共 claim、lease、heartbeat、恢复和终态原语。事件与 execution 终态同事务写入，事件只包含安全阶段和百分比，不含 SQL、行值、定位、授权或原始失败。授权未绑定的手动 pending 超过两分钟可按 `quality.authorization.issue_failed` 收尾，编排和恢复排队不走该规则。一次方案的全部规则在只读、可重复读事务中检查同一快照，失败不修改被检查表。

## 结果与问题

结果契约 `addp.quality.plan-result/v1` 保存每条规则计数、观测值、通过状态和方案结论。`quality_score` 是通过规则数/已检查规则数，不是坏数据比例；warning/info 影响通过率但不改变 error 门禁。连接、授权、编译、查询异常使用独立错误码，不能伪造评分。

问题唯一键为 tenant + plan + target_key + rule_key。`open/resolved/accepted` 是治理状态，接受不改变失败事实、计数、评分或 error 阻断；规则停用或删除不等于修复。问题作用域来自执行时完整目标快照，历史缺失显示未记录，不能用当前方案补齐。逐行接受须有明确稳定键，最多 10000 个 SHA-256 键，不存原值；版本过期返回 409，处理审计追加保存。

质量概览按方案、目标集合和执行归属展示最近完整结论，窗口趋势按 UTC 日聚合规则数，不平均方案百分比、不把异常计零分、不制造全平台覆盖率。概览同时要求 plan.read、issue.read 和 monitor.execution.read。

## API、页面与安全 DTO

规则、方案、执行和问题使用现行 `/api/v1/quality/...` 路由，执行入口为 `POST /plans/{id}/run`，详情为 `/quality/executions/{execution_id}`，问题为 `/quality/issues`。前端规则页只编辑规则及来源，方案页绑定目标、策略和执行，版本冲突保留编辑内容。数据元候选分页浏览不得静默切换来源，精确修订读不到时不猜测原因。

专业列表和详情同时要求 `monitor.execution.read` 与 `quality.plan.read`，仅第一方租户 User 读取，拒委托、票据和机器身份。DTO 只返回冻结版本、目标绑定、历史域快照和强类型结果，不透传任意 execution config、metadata、授权引用、SQL 或原始键。不可读、不存在、跨租户和跨模块统一 404。

## 迁移与验收

迁移前排空 pending/running，不静默丢弃。旧任务历史只在 Monitor 展示，不能用新 Quality 详情解释。内嵌规则逐条迁为独立规则并保留 rule_key、目标、级别、来源和原快照，不按名称去重，不双写旧任务表或 API。

最小入口为 `make test-module MODULE=quality`，按共享、权限、编排和前端消费者选择追加门禁。应验证结构化表达式、目标绑定、精确权限、版本并发、跨表/NULL/空表/组合键、Standard 冻结、问题接受与重开、旧任务迁移、Swagger 和 TaskProvider 唯一入口。T1、真实 PostgreSQL、前端、CI、浏览器和 Hosted 结果分层记录，未执行层级不计通过。


## 兼容旧链接
以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。
<a id="1-目标与边界"></a>
<a id="2-方案和规则"></a>
<a id="3-引擎边界"></a>
<a id="4-执行与授权"></a>
<a id="5-结果与问题"></a>
<a id="6-api-与页面"></a>
<a id="7-替换与验证"></a>
<a id="专业执行读取与安全-dto"></a>
<a id="业务域治理归属"></a>
<a id="执行过程事件"></a>
<a id="接受当前历史异常"></a>
<a id="质量概览"></a>
