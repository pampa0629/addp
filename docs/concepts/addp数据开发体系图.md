# ADDP 数据开发体系图

ADDP Develop 提供查询开发、算子工作流和 Notebook 三种入口。引擎是否出现在入口中只由 `capabilities.compute` 声明决定，Develop 不维护按 `engine_type` 的私有映射。

[返回模块架构](addp模块架构图.md) · [任务编排体系](addp任务编排体系图.md) · [Develop 模块说明](../../develop/CLAUDE.md)

## 三种开发方式

| 方式 | 能力 | 主要对象 | 执行与结果 |
| --- | --- | --- | --- |
| Query | `compute.query.supported=true` | Monaco、查询任务、统一 execution | ad-hoc 或已保存 query，返回受限表格/图视图 |
| Workflow | `compute.workflow.supported=true` | 算子列表、DAG JSON、工作流 execution | GeoPython/Spark 等 Runtime 按拓扑执行 |
| Notebook | `compute.script.supported=true` 且 `interactive=true` | `.ipynb`、Kernel、交互 Session | Jupyter Cell 逐步执行，同一对象保存回 MinIO |

通用链路为“选择入口 → 读取 System Engine capability → 选择已登记实例 → 绑定 execution_config → 由对应 Provider 执行”。页面显示成功不代表 Hosted 或产品验收通过，权限、租户、来源和运行状态仍由服务端校验。

## 查询开发

查询语言、默认语言和结果类型来自引擎 capability 的 `languages`、`default_language`、`result_kinds`。工作台直接消费 Meta resource-tree，不新增 Develop 私有 Engine Catalog API。native query engine 既是 Runtime 又可作为 Source Engine，联邦查询 Runtime 只负责执行，资源树仍显示租户可用 Source Engine。

查询执行统一创建 `common.task_executions`，即时查询使用 `task_type=query`、`source_task_id=null`。选区优先于全文，未保存内容离开前须确认。结果由服务端限制规模，并记录 `result_limit`、`truncated`、`result_kind` 和 execution ID。查询任务统一在 `/develop/tasks` 管理。

### DuckDB 联邦查询

DuckDB 是 System 注册的共享 Query Runtime，不进入租户存储引擎列表或 Meta resource-tree。`execution_config.engine_id` 绑定 DuckDB，SQL 中引用的 Source Engine 仍保留真实 Engine ID 和规范名称。每个 Source Engine 都进入本次只读 Execution Authorization，不能用 DuckDB ID 替换。不存在真实返回数据的候选不能用于样例，也不能退回 `SELECT 1`。现行路径不保留 `/develop/query-modes`、`query_mode=duckdb` 或专用执行路由。

## 算子工作流

Workflow 由算子列表、DAG 定义和 Runtime 组成。算子列表来自 Runtime 的 `/api/operators` 或正式 Provider 契约，DAG 保存节点、连线、参数和稳定引用。提交前校验拓扑、字段、资源身份和权限，运行时按拓扑执行，结果沿统一 execution/Monitor 记录。

- GeoPython 适合受控单机/内存场景，Spark 适合分布式场景。大小阈值只是产品建议，不能代替能力声明和真实资源判断。
- Spark Workflow 需额外绑定已启用的 `engine_type=spark` 通用引擎资源。`spark_cluster_id` 映射为请求顶层 `engine_id`，运行时从该资源读取 Driver/Worker 地址并创建 SparkSession。数据源/目标资源不能复用顶层运行引擎字段，使用 `locator` 或 `target_parent_locator + target_name`。
- GeoPython 和手动注册的 Math Workflow 自身就是 Runtime，不需额外 Spark 绑定。
- 工作流的权限、资源授权、失败清理和 Hosted 证据以[矢量/栅格算子契约](../spec/workflow/栅格算子契约.md)及各专题为准。

## Notebook 开发

Notebook 使用 `dev_type=script`，`execution_config.engine_id` 绑定 System 注册的 Notebook Runtime。Develop 只显示 `active`、支持 `notebook` 且 `interactive=true` 的实例。新建、上传、编辑、执行沿同一任务和 MinIO 对象，禁止临时改绑。

显式重绑定原任务的 Engine 和 Kernel，目标校验通过后在同一数据库更新中生效。既有 execution 快照不变。绑定失效时任务仍可查看、下载、删除和重绑定，但不能执行。Develop 通过 `ScriptRuntimeProvider` 创建交互 Session，浏览器只取得同源、单 Session 限定的代理 URL/Cookie，Runtime Token 不下发。关闭或过期时保存回原对象并清理进程。Notebook 排队派发、交互 Session 和 Provider 会话是三类边界，不能混写为同一能力。

## 能力声明与界面映射

```mermaid
flowchart LR
  User[用户] --> Develop[Develop]
  Develop -->|读取 capability| System[System Engine Registry]
  System --> Query[Query Runtime]
  System --> Workflow[Workflow Runtime]
  System --> Notebook[Notebook Runtime]
  Develop --> Exec[统一 execution/Monitor]
```

| 界面 | 筛选条件 | 示例 |
| --- | --- | --- |
| 查询工作台 | `compute.query.supported=true` | PostgreSQL、MySQL、MongoDB、Neo4j、ClickHouse、Doris、Spark SQL |
| 工作流编辑器 | `compute.workflow.supported=true` | GeoPython、Spark、Model3D、PointCloud、SuperMap、Math |
| Notebook 编辑器 | `compute.script.supported=true`、`modes` 含 `notebook`、`interactive=true` | Jupyter |

能力声明至少包含 `schema_version`、能力类型、语言/Runtime API、模式和交互属性。组合能力引擎可同时出现在多个入口。System 只登记能力与权限，Develop 只按声明筛选，Provider 负责最终校验和执行。

## 验收边界

本图是职责和调用关系入口，不重复各模块的 API、权限矩阵、生命周期、算子数学定义和历史验收。正式结论应回到对应规范、实现和证据专题。Native、CI、受控浏览器、Hosted 和产品验收分别记账，未覆盖项保持为待办。
