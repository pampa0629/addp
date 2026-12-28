# ADDP 任务编排体系图

任务编排、执行记录、TaskProvider 和 Orchestrator 的正式约束以[ADDP 任务体系规范](../spec/addp任务体系规范.md)为准。本页只保留职责、边界和最小示例。

## 目录

- [任务编排概述](#任务编排概述)
- [任务库机制](#任务库机制)
- [任务编排流 vs 算子工作流](#任务编排流-vs-算子工作流)
- [依赖管理与输出绑定](#依赖管理与输出绑定)
- [调度方式](#调度方式)
- [典型使用场景](#典型使用场景)

## 任务编排概述

任务编排流是跨模块的粗粒度业务 DAG。每个步骤引用 owner 已保存的任务定义，通过 TaskProvider API 执行，只能从直接依赖声明的稳定 `outputs` 中绑定参数。Meta 扫描、Transfer 同步、Develop 工作流、Manager 产物、Quality 检查和 Orchestrator 编排均可注册为 Provider，但是否可用以当前能力投影和租约为准。

## 任务库机制

模块在部署时向 System 注册 `task_provider`、任务类型、定义/执行 schema 及调度/取消能力。System 根据声明和有效 Backend 租约生成 `available`、`unavailable_reason` 和实例池；Orchestrator 在查询、详情、执行和轮询时重新发现，不缓存可用性。离线 Provider 可展示声明但不得调用，非幂等请求不得跨实例自动重放。

保存编排只保存步骤、参数、依赖和调度，不创建或改写 owner 任务。执行时使用当前 Tenant、User/Service 身份、任务定义和父 execution 授权。Transfer 的 bounded、continuous、恢复与机器入口见[Transfer TaskProvider 规范](../../transfer/docs/tables/tasks表.md#taskprovider-机器发现与执行)，不能从声明存在推断已完成运行验收。

| Provider | 典型 task_type | 约束 |
|---|---|---|
| Meta | `scan` | 受扫描范围、冻结计划和采集权限约束。 |
| Transfer | `sync` | 当前编排只接受支持的 bounded 任务，continuous 另按契约。 |
| Develop | `query`、`workflow`、`script` | script 接入父执行授权前拒绝编排。 |
| Manager | `vector_tile_cache_generation`、`embedding` | 只消费已登记资源和当前权限。 |
| Quality | `check` | 结果归 Quality owner。 |
| Orchestrator | `orchestration` | 只调用已保存编排。 |

## 任务编排流 vs 算子工作流

| 维度 | 算子工作流（Develop） | 任务编排流（Orchestrator） |
|---|---|---|
| 节点 | buffer、分析、转换等细粒度算子 | Meta、Transfer、Manager 等业务任务 |
| 执行 | 已登记 Workflow Runtime，运行时内部对象/参数 | TaskProvider API，持久稳定输出绑定 |
| 存储与记录 | `develop.dev_tasks`、`common.task_executions(module=develop)` | `orchestrator.orchestrations`、`common.task_executions(module=orchestrator)` |
| 边界 | Develop 内部 DAG | 不直接拖入算子节点，只引用已保存的 Develop workflow 任务 |

### 嵌套调用模式

Develop 先保存 `workflow` 任务，Orchestrator 再以 `provider=develop, task_type=workflow, task_id=...` 作为步骤。参数绑定只能是完整字符串 `{{step_id.outputs.declared.path}}`，不可引用整个步骤、任意结果字段、局部插值或数组索引。

## 编排 DAG 示例

```json
{"steps":[
 {"id":"scan","provider":"meta","task_type":"scan","task_id":11,"depends_on":[]},
 {"id":"sync","provider":"transfer","task_type":"sync","task_id":21,"depends_on":["scan"]},
 {"id":"workflow","provider":"develop","task_type":"workflow","task_id":22,"depends_on":["sync"],"parameters":{"load":{"locator":"{{sync.outputs.resource.locator}}"}}},
 {"id":"tiles","provider":"manager","task_type":"vector_tile_cache_generation","task_id":31,"depends_on":["workflow"]}
]}
```

示例只说明组合方式。实际任务 ID、输出 schema、授权、入队、执行和清理必须按当前 Tenant 的事实单独核验。

## 依赖管理与输出绑定

### 依赖管理 (DAG 拓扑排序)

`depends_on` 必须引用存在的步骤，循环和缺失依赖直接失败。所有直接依赖成功后才能执行当前步骤，v1 不承诺并行或 OR 条件。控制连线与参数连线共同参与环路检查。

### 上游输出绑定

来源路径必须由 `output_schema` 声明，目标路径必须由 `input_schema` 声明且类型兼容。绑定返回原始值，不隐式转换，缺失或类型不符时当前步骤失败。输入最多一个上游输出，输出可连接多个下游；参数连线与 `depends_on` 原子写入并保持双向同步。

## 调度方式

### 定时调度 (Cron)

Cron 只决定 orchestration run 何时启动，不继承、覆盖或关闭 owner 任务自身的 schedule。被编排引用的任务仍可能有独立入口，二者形成不同 execution。运行前重新核 Provider、任务定义、权限和租约。

### 手动触发

手动 API/页面触发把 `parameters` 作为本次覆盖传给 owner。Provider 不支持覆盖时必须明确拒绝，不能静默忽略。

## 典型使用场景

扫描→同步→空间工作流→瓦片生成、CSV→空间分析→S3、跨模块 ETL 均可作为编排组合。Transfer 的源/目标矩阵、恢复和未支持项沿[Transfer 支持矩阵](../../transfer/docs/transfer-任务语义与同步模式.md#三当前支持矩阵)。静态图、示例 JSON 或 API 声明不代表真实 System→Gateway→Owner/Worker 链路已通过，失败、跳过和未执行均不计为通过。

## 相关文档

- [核心概念关系图](addp核心概念关系图.md)
- [任务体系规范](../spec/addp任务体系规范.md)
- [Orchestrator 模块详情](../../orchestrator/CLAUDE.md)
- [Transfer 模块入口](../../transfer/README.md)
- [Transfer 标准门禁与证据](../../transfer/CLAUDE.md#专项约束与分版本证据)

## 兼容旧链接

<a id="任务库工作原理"></a><a id="任务示例"></a><a id="任务编排流-vs-算子工作流"></a><a id="对比表格"></a><a id="嵌套调用模式"></a><a id="三维建模链路"></a><a id="编排-dag-示例"></a><a id="数据处理流水线示例"></a><a id="编排定义-json"></a><a id="依赖管理与输出绑定"></a><a id="依赖管理-dag-拓扑排序"></a><a id="上游输出绑定"></a><a id="调度方式"></a><a id="定时调度-cron"></a><a id="手动触发"></a><a id="典型使用场景"></a>
