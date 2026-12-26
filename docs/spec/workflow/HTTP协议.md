# ADDP 工作流运行时 HTTP 协议

[返回工作流接口总入口](../addp工作流计算引擎接口规范.md) · [返回 Develop 资源与执行](Develop资源与执行.md)

## 1. 标准接口

| 方法 | 路径 | 语义 |
| --- | --- | --- |
| GET | `/health` | 进程存活与版本，不等于业务就绪 |
| GET | `/operators` | 当前实例公开算子与 execution modes |
| POST | `/workflow` | 创建或执行工作流，返回本地 execution_id |
| POST | `/operators/{id}` | 仅 execution_modes 含 direct 的单算子调用 |
| GET | `/executions/{id}` | 查询已知本地 execution 状态、结果和安全日志 |

请求和响应均为 `application/json`，由 Runtime Descriptor 发现版本和端点。Develop 必须使用 `WorkflowRuntimeProvider`，不能按模块或引擎类型猜路由。

## 2. 健康与算子发现

`/health` 只报告进程、构建 ID、版本和依赖摘要。`ready` 或 HTTP 200 不能代替 System 注册、能力声明、业务资源授权和页面验收。`/operators` 只返回 Public Operator Spec、`execution_modes`、参数类型、effects 和安全描述，不返回连接、路径、凭据或内部实现。

## 3. 工作流执行

工作流请求包含冻结的 DAG、公开业务参数和执行身份。资源定位符、access plan、连接信息和目标发布计划由 Develop Adapter 在服务端派生，Runtime 不解析 `addp://`、不接受用户提供的 secret 或回调地址。请求只允许已登记 operator，参数类型、数组、对象和资源绑定失败返回 400 `INVALID_PARAMS` 或 `WORKFLOW_INVALID`。

受理可返回 `pending/running` 和本地 execution_id，ID 必须立即可查询。终态为 `success`、`failed` 或 `cancelled`。持久化节点只有在发布或事务提交确认后才表示成功。`all_results` 只包含已完成节点事实，回滚写入不能留在成功结果中。

Spark SQL 的 `TABLE_OR_VIEW_NOT_FOUND` 返回 500、`status=failed`、`SQL_TABLE_OR_VIEW_NOT_FOUND` 和 execution_id，不回显连接或 SQL 原文。失败响应统一包含 `status`、稳定 `error_code` 和当前语言的安全文案。

## 4. 单算子 direct

只有实例声明 `execution_modes=["direct"]` 的算子可调用。Math/Spark 当前 workflow-only，调用返回 403 `DIRECT_NOT_SUPPORTED`，不得启动 Driver。Geopython 等二进制 direct 可携带与 params 并列的 base64 `binary_payload`，必须按声明的 MIME、编码、列结构和载荷格式校验，不能将几何批展开成任意 JSON。

## 5. 状态与日志

只查询已知本地 execution_id，未知返回 404 `EXECUTION_NOT_FOUND`。日志是 Runtime 真实生成的领域进度，与 Monitor 事件、服务日志和 stdout/stderr 分开。每条只含 UTC timestamp、INFO/ERROR、稳定 event；`task_progress` 才允许 task_id/progress。不得补造 pending 开始事件、原始异常、参数、路径、凭据或堆栈。硬终止或崩溃没有最终回执时，父进程不能伪造成功或失败日志。

## 6. 私有文件

Develop 私有文件接口沿[访问上下文](../addp授权上下文规范.md#524-develop-geopackage-工作流的精确读写)和 `addp.workflow.private-files/v2`。Runtime 只接收已冻结 manifest、完整输入和输出清单，不能接触业务挂载或存储凭据。输入长度/EOF/SHA、execution/attempt、deadline 和 scope_digest 必须匹配。输出必须完整回读后才可发布；未知结果、清理未完成、迟到 execution 或错主体不能重放。

## 7. 诊断与错误码

受控参数诊断只在 `status=failed`、`error_code=INVALID_PARAMS` 时出现，沿 `addp.execution-failure/v3`，拒绝自由文本和未知字段。标准错误码为：`OPERATOR_NOT_FOUND` 404、`DIRECT_NOT_SUPPORTED` 403、`EXECUTION_NOT_FOUND` 404、`INVALID_PARAMS` 400、`WORKFLOW_INVALID` 400、`EXECUTION_FAILED` 500、`INTERNAL_ERROR` 500。即使 HTTP 2xx，只要响应 `status=failed|error`，调用方仍必须判失败。

## 8. 验收边界

最低验证覆盖健康/发现、工作流受理与终态、direct 拒绝、参数诊断、失败稳定码、状态查询、日志脱敏、私有文件完整回执和清理。组件或 Runtime 通过不代表资源授权、业务发布、页面或 Hosted T4 通过。

<a id="标准接口清单"></a><a id="接口详细规范"></a><a id="健康检查"></a><a id="获取算子列表"></a><a id="执行工作流"></a><a id="调用单个算子"></a><a id="查询执行状态"></a><a id="工作流执行私有文件"></a><a id="首期私有传输接口"></a><a id="受控算子参数诊断"></a><a id="标准错误码"></a><a id="结构化执行日志"></a>
