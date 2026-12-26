# ADDP 工作流 Develop 资源适配与执行规范

[返回工作流计算引擎接口规范](../addp工作流计算引擎接口规范.md) · [返回授权上下文](../addp授权上下文规范.md)

## 1. 三层契约

| 层 | 责任 |
| --- | --- |
| Public Operator Spec | 面向用户、前端、AI 和任务定义；资源读取用 `locator`，创建用 `target_parent_locator + target_name`。 |
| Develop Adapter Spec | 按 workflow_engine 实例、算子 ID、Engine capability 和 AuthContext 派生连接与 access plan。 |
| Runtime Operator Spec | 只接收执行参数、端口和行为；Runtime 不解析 `addp://`，不接触用户凭据。 |

`engine_id`、`connection_info`、schema/table/path 只由适配器派生。缺少适配声明、混入 UI 字段、同时提交 source/target 直连或伪造 locator 类型均拒绝。双端转换必须使用 `addp.workflow.access-plan/v1`，源与目标访问计划分开绑定。

## 2. 发现、身份与执行

前端先按实例调用 `GET /api/v1/develop/workflow-engines/{id}/operators`。Develop 读取 System 实例和 `compute.workflow`，Common Provider 调 Runtime Descriptor 的 `ListOperators`，只展示 execution_modes 声明的算子。执行配置冻结 `workflow_engine_id`、display_language、参数和授权摘要，Orchestrator 子执行继承已核验父快照。

Copilot 普通用户可用第一方或 OAuth User Token，并需当前 Tenant 和 `copilot.workflow.execute`。Agent 只能使用 System Delegated Token，audience、Scope、AgentRun、ToolCall 和同一 Permission 必须精确匹配。服务身份不能作为该生成端点入站身份。`resources[]` 是受限生成上下文，不是授权；Agent 不得重新发现空资源，也不得转发原始 User/Delegated Token。

当前路由守卫仍有缺口：部分路径未显式区分 User Principal、OAuth scope 收窄和精确 owner scope。静态 Handler 单测不能代替真实挂载路由回归。正式回归须覆盖 User、OAuth、合法/越界委托、服务主体拒绝、缺 Tenant/Permission、资源确认和内部调用身份。

## 3. 参数与资源

预检和任务保存只按 Public Operator Spec 校验类型、数组和对象，不自动转换或纠正非法值。`GET /task-definitions/{id}` 读取定义成功但无法生成执行契约时仍可 200 返回原定义并附安全 `execution_contract_error`，执行入口必须阻断创建；TaskProvider 详情不能返回空契约冒充可执行。

资源读取统一 `locator`，创建统一 `target_parent_locator + target_name`。`source_type/target_type` 只表达 table、file、geojson 等访问形态，不表达 nfs/minio/s3 引擎类型。前端资源选择器只消费 `ui_config.resource_binding`，不能猜 `geom`、`geometry` 等字段名。引擎类型、Provider 能力和节点模型由 System/Adapter 交集派生。

## 4. 业务窗口

Develop 业务窗口消费父执行冻结的 `BusinessBatch`，不读墙上时钟、Transfer 私有 watermark 或任意 SQL。首期 PostgreSQL、openGauss、KingbaseES 使用 PostgreSQL AST 关系参数，必须显式声明 `business_window`、关系参数、timestamp 参数和 `[start,end)`。拒绝 BETWEEN、函数包裹、OR 绕过和未约束额外来源。窗口继续经过 QueryReadSet、System 读取核验、受保护会话、租约和交付前复核。

## 5. 持久化转换与访问计划

`vector_to_pmtiles`、文件转换和目录转换统一消费 `addp.workflow.access-plan/v1`。Public 参数只含 locator、目标父定位、名称、write_mode、格式和业务选项，不能提交 GDAL URI、凭据、内部 tile 或 access plan。`write_mode=create|replace` 必须显式，create 目标已存在返回稳定 `TARGET_ALREADY_EXISTS`，不能隐式覆盖。文件/对象/目录只允许声明的 `mounted_path` 或 `object_store`。

访问计划不保存模块归属、扫描策略、Token 或连接原文。Develop 汇总 DAG effects、源/目标定位和当前 User AuthContext 创建 Execution Authorization；Runtime 按算子声明再次核验。输出必须经标准发布器创建/替换、写后 Meta 扫描和统一血缘；Runtime 成功不等于业务成果已提交。

## 6. 私有文件执行

System 只向 `addp-develop` Service Principal 签发 `system.workflow_private_files.execute`。Owner 必须先持久化 `runtime_execution_id`，它与 Owner execution UUID、attempt、scope_digest、deadline、输入/输出清单绑定。私有接口只允许完整输入上传、状态查询、完整输出下载和清理，不允许覆盖、重放、用户或 Delegated Token。

`PUT /api/private-files/{runtime_execution_id}` 创建不可变 manifest；`.../inputs/{index}` 接收完整二进制并核长度/EOF/SHA；`GET` 返回安全状态；`.../outputs/{index}` 只返回完整成功的 GeoPackage/COG；`DELETE` 返回 `cleanup=passed` 或 `cleanup=pending`。错主体/未知序号 404，结构/摘要/完整性 400，重复/未完成/过期 409，非二进制 415，AuthContext 不可用 503。

Runtime 只在私有目录运行受控 DAG，不能访问业务挂载、存储密钥或回调地址。`load/raster_load` 只读，`save/raster_save` 只产生冻结清单中的文件，成果必须由 Develop/System 逐件放行。600 秒截止后不能新读或新发布，已在途结果如实标记 unknown/cleanup_pending，不能重发、复活旧 lease 或把 404 当清理成功。子进程环境移除 `_SERVICE_CLIENT_SECRET`，参数不写命令行或环境。

## 7. 执行状态、日志与诊断

Runtime 状态只有 pending/running/success/failed/cancelled 等稳定值，查询未知 execution 返回 404。持久化节点在发布/事务提交确认后才返回成功。结构化日志只含 UTC 时间、INFO/ERROR、稳定 event 和必要 task_id/progress，不含参数、连接、凭据、原始异常或堆栈。失败诊断沿 `addp.execution-failure/v3`，只接受已类型化的 operator、parameter、field 和 reason，不能按错误文案猜测。

## 8. 验证边界

最低验证覆盖实例发现、三层参数契约、User/OAuth/Delegated 身份、业务窗口、create/replace 冲突、私有文件完整性、取消、迟到响应、物理发布、血缘和清理。组件或 Platform 通过不替代真实资源授权、NFS/MinIO、页面和 Hosted T4。

<a id="算子契约分层"></a><a id="执行语言接线"></a><a id="集成架构"></a><a id="调用流程"></a><a id="copilot-工作流入口身份"></a><a id="当前守卫缺口与验收边界"></a><a id="工作流参数准入与可编辑读取"></a><a id="sql-业务窗口读取"></a><a id="工作流算子资源参数"></a><a id="持久化转换访问计划"></a><a id="工作流任务执行输入与输出"></a><a id="spark-对象存储-parquet-成果"></a><a id="工作流专业表格受控导出"></a><a id="智能识别工作流"></a>


<!-- 兼容旧链接：主题已归并到现行正文，保留旧锚点。 -->
<a id="受控文件输入与执行私有意图"></a>
<a id="工作流加工过程视图"></a>
