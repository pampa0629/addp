# ADDP 数据血缘能力规范

[返回数据服务体系图](../concepts/addp数据服务体系图.md) · [返回查询运行与联邦执行](providers/查询运行与联邦执行.md) · [返回执行监控](tasks/执行监控.md)

本文定义来源、字段、执行、服务发布和前端读取之间的血缘事实。实现细节、历史 Run 和性能样本归对应证据专题。

## 1. 定位与概念

血缘回答“哪个来源在何时以哪个执行/版本产生了哪个结果”。主体包括 Resource/DataItem、字段、Execution/Attempt、Task、Service、发布修订和输出成果。关系分为 direct、derived、generated、replaced、stale、closed，不能以当前页面状态推断历史关系。

资源身份由稳定 ID、Tenant、来源路径/表、版本和组成指纹组成。指纹只用于证明同一来源和变更，不是权限本身。用户、服务和 Worker 身份分别记录，不能把服务读权投影给用户，也不能把字段名称当来源身份。

## 2. 存储与写入语义

血缘事实使用可分页、可审计的关系表/事实表保存，至少包含 source、target、execution、attempt、owner、revision、状态、创建/关闭时间、原因和来源快照。`lineage_item_relations` 保存资源关系，`lineage_service_dependencies` 保存发布依赖，`lineage_observations` 保存采集观测，`lineage_facts` 保存统一执行事实。具体字段和索引以数据库架构规范为准。

提交前失败不产生正式提交、扫描或观察。提交后扫描失败保留已提交产物并标记失败，替换时关闭旧关系并写 replace。写入必须按 execution/attempt 幂等，旧 attempt 不覆盖新 attempt。部分刷新允许非原子结果，但必须保留失败项、旧快照和重试边界。

## 3. 统一执行事实

一次事实至少绑定 Task/Execution/Attempt、Owner/Tenant、输入快照、输出/成果、计划/依赖摘要、发布修订和结果状态。恢复、取消、迟到事件和重试独立记录。历史读取按当前 Owner 权限投影，撤权不删除审计事实，定义删除也不自动抹除已授权历史。

服务发布冻结来源依赖、计划包、消费契约版本和摘要。消费契约显式更新时才切换 revision，不能从“最新”或 hash 猜测。依赖漂移、来源不可达、修订不一致或血缘不完整必须拒绝发布或标记 unresolved。

## 4. 采集边界

Meta/Worker 负责来源身份、组成、结构事实和扫描回执，Manager/Transfer/Service/Quality 等 Owner 负责各自专业结果。数据服务查询使用 Provider 的 ReadSet/OutputLineage 证明来源和字段，不能由页面列名或 SQL 文本补血缘。未纳管 Tenant、缺失 Owner 权限、不可证明字段或未完成扫描只能返回空/unknown 的安全状态，不能伪造完整血缘。

固定正式表查询、宽表、重跑、替换和多级编排分别保留自己的 relation 语义。字段级首期只证明已解析、已授权和实际返回字段，复杂聚合、递归、动态字段、外部表、崩溃恢复和跨系统事务需独立契约。

## 5. 查询与前端

统一 API 支持按资源、执行、服务、版本、Owner、关系类型和稳定游标读取。分页和过滤都在当前权限下执行，旧游标失效时返回稳定错误。前端图、表、详情和 Trace 只读取安全 DTO，切换资源、撤权、失败或刷新时清空旧结果；页面成功不能证明完整链路或物理结果。

## 6. 验收与未完成项

最小证据包括固定源码、实际 Job/Run、来源快照、执行/attempt、代表性 relation、撤权/恢复、失败清理和未覆盖项。通用 CI/GDAL 只证明夹具或 CRS 规则，不补证业务血缘 T4。当前未覆盖包括完整 DAG 原子回滚、真实崩溃恢复、FileGDB 在线修改一致性、跨系统事务、复杂聚合与所有生产外部源。

实现入口与历史证据见[验收证据索引](testing/验收证据索引.md)和[数据保护与执行血缘历史证据](testing/evidence/数据保护与执行血缘历史证据.md)。


## 兼容旧链接

以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。

<a id="21-血缘主体"></a>
<a id="22-关系类型"></a>
<a id="23-指纹与资源身份"></a>
<a id="31-存储选择"></a>
<a id="32-逻辑数据模型"></a>
<a id="33-当前投影的写入语义"></a>
<a id="41-lineagefacts"></a>
<a id="42-服务发布事实"></a>
<a id="51-固定正式表查询写入"></a>
<a id="61-字段级首期契约"></a>
<a id="62-图数据库评估边界"></a>
<a id="71-执行事实采集-api"></a>
<a id="lineageitemrelations"></a>
<a id="lineageobservations"></a>
<a id="lineageservicedependencies"></a>
<a id="一定位与边界"></a>
<a id="七统一查询-api"></a>
<a id="三存储架构"></a>
<a id="九当前状态与后续边界"></a>
<a id="二核心概念"></a>
<a id="五采集边界"></a>
<a id="八共享前端边界"></a>
<a id="六粒度"></a>
<a id="十相关文档"></a>
<a id="四统一执行事实"></a>
<a id="验收与证据"></a>
