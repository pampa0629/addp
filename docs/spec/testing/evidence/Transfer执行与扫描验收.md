# Transfer执行与扫描验收

本文只保留已验证结论、关键证据和未覆盖项。任务契约、配置和生命周期分别见 Transfer 正式规范，本页不重复实现细节。

## CDC 任务源端指标个人环境联验

固定版本的 API/数据库实跑证明槽、WAL 距离、延迟、暂停/恢复和停止清理。首次无流事件显示 null，恢复后新执行继续读取；不把 WAL 距离当作目标积压。停止/删除清理自有槽、publication、Connector、表和 ledger，任务软删保留审计。该轮仅覆盖 API、数据库和精确 Jolokia，未覆盖隔离 T4、Hosted 或浏览器。

## continuous 过程事件与浏览器验收

过程事件按[执行监控契约](../../tasks/执行监控.md)和[Continuous 生命周期](../scenarios/Continuous与CDC验收.md)验收。代表性 Hosted 基线覆盖 Meta 扫描、Kafka 事件、同租户权限、跨租户隔离、Worker 故障后租约恢复、暂停恢复、坏记录、Owner 不可用、撤权旧令牌、PG CDC 增删改和删除后历史。保留失败边界：首轮 Kafka 强退拒删，后续固定版本闭环通过；持续写入两轮未建 Kafka 任务，浏览器、180 天删除和坏记录策略变化未验。

## 专业执行读取与响应收敛

`ChangeStreamPosition.Values.values.next_offset` 使用十进制字符串。专业响应只返回授权事实和安全 DTO，不暴露 `tenant_id`、配置、outputs、Token 或原始 JWT。固定版本已验根字段、metadata、冻结结构、字段白名单、嵌套字段、CTE/JOIN/UNION、宽表、continuous 快照和位点；跨用户、跨租户、删后历史、撤权和机器隔离只有 HTTP/PG 回归，未完成真实 T4。

## SQL ETL 与 bounded 写后扫描

SQL ETL 通过 Orchestrator 子 UUID 和正式 Meta 只读接口读取专业事实，不向父执行索取配置或租户身份。Hosted 代表性证据通过三次 bounded 原生表写后精确扫描，Worker 提交完整 table locator，无父级 `catalog_paths`，浏览器和血缘通过，资源、应用和 Infra 清理完成。

## bounded 失败诊断与配置预检

MongoDB 保护正常，Security 不可达时查询搬运拒绝并返回 `query_output_lineage_unresolved`，无写入且目标保持空。配置预检曾因 GDAL 夹具超时失败，原失败保留；本机 Console 的 append/replace 能力差异只计非 T4，取消后未保存或执行。

## 角色资格到期与导出拒绝证据

v30/v31 Runner 覆盖自然到期、角色方式拒绝、CSV 导出拒绝和显式清除后默认方式恢复。稳定错误区分 `transfer_protection_roles_unavailable` 与 `query_protection_choice_invalid`，未知码不得冒充方式失效。真实 HTTP、Hosted 和浏览器仍未覆盖。

## continuous 精确扫描与审批归属

三轮固定版本 Hosted 证明 basic 后独立 deep 扫描、精确范围、暂停恢复和撤权隔离。就绪首败为 Unix socket 误判，修复为最终 TCP 检查并清理。审批补扫使用独立 UUID，不绑定父执行；同租户异人仅读自有扫描，互读 404。平台聚合曾有 Falkor 启动等待和快速 Worker 标记失败，不能由其他门禁通过抵消。

## bounded 定时授权验收

固定版本证明 Cron 父执行和直接子扫描同归 User，peer 只能读父、不能读子；写入两行并完成精确扫描、双人审批、暂停恢复、失败清理和零残留。恢复只改未来计划与授权，不改在途执行。部分聚合浏览器、MongoDB query 和后续 T2 未跑，不能计入全链路通过。

## 创建落点与历史栈验证

创建后落点、编辑保真、仅创建用户提示、旧审批 409 和一次本机成功均有记录。可读 User 的 201、刷新、后退/前进已在受控页面观察；仅创建账号和旧任务只证明权限边界，不证明所有真实账号和 Hosted。Task55 的旧审批在批大小变化后返回 `approval_request_mismatch`，新批准执行一次成功，页面事件截断和同版 Hosted 仍未覆盖。

## 证据与未覆盖项

固定源码、Job、失败和清理回执保留在对应[验收证据索引](../验收证据索引.md)及任务专题锚点。当前未覆盖：真实身份 T4 全矩阵、跨实例恢复、浏览器完整持续写入、Oracle CDC、长期留存、所有格式和产品发布链路。过程记录不替代结论，取消、跳过和未执行均按原状态保留。

## 兼容旧链接

<a id="cdc-任务源端指标个人环境联验2026-11-12"></a><a id="continuous-过程事件与浏览器验收"></a><a id="专业执行读取与响应收敛"></a><a id="sql-etl-与-bounded-写后扫描"></a><a id="bounded-失败诊断与配置预检"></a><a id="角色资格到期与导出拒绝证据"></a><a id="continuous-精确扫描与审批归属"></a><a id="bounded-定时授权验收"></a><a id="创建落点与历史栈验证"></a>

<!-- 目录迁移后保留的历史片段名，正文以现行章节为准。 -->
<a id="日常-console-路由复验2026-11-02"></a>
<a id="创建提示文案修正与证据2026-11-02"></a>
<a id="编辑保真修复与定向-ci2026-11-04-补录"></a>
<a id="task55-后续本机现场验收2026-11-04"></a>
