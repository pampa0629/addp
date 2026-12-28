# ADDP 调度与任务编排统一改造专题

统一 Trigger 尚待决策。本专题只讨论 execution 创建前的自动触发和编排控制面，领取、租约、恢复和终态沿[任务执行统一收口](ADDP任务执行管理统一收口专题.md)。

[现行调度规范](../spec/tasks/编排与调度.md#调度规范) · [TaskProvider 能力](../spec/tasks/TaskProvider接口.md#capabilitiestask_capabilities) · [执行记录与租约](../spec/tasks/执行记录与租约.md)

## 一、问题与正式边界

Owner 任务自身的 due claim、调度闭环和 Step 调用由 Owner/Orchestrator 按正式规范负责。当前允许任务自身定时和编排定时先后创建两个 execution，活动互斥只阻止同时运行，不能识别同一业务批次。Continuous 的启停、position、lease、fencing 不等于周期调度。

| 易混淆项 | 正确边界 |
| --- | --- |
| Cron 与调度 | Cron 只表达时间，窗口、漏跑、去重、并发和审计另行定义。 |
| Scheduler 与执行器 | Scheduler 建立持久 execution，Worker/Runtime 负责业务。 |
| 同轮 Step 与跨运行依赖 | Step 创建同轮子 execution，跨运行必须绑定数据/产物或显式运行身份。 |
| 活动互斥与业务去重 | 活动互斥只看 pending/running，业务去重按批次身份。 |
| `supports_schedule` | 只表达 Owner 自身定时能力，不能阻止 Develop 被编排调用。 |

## 二、目标概念模型

```mermaid
flowchart LR
  Trigger[TriggerDefinition] --> Root[根 execution]
  Trigger --> Parent[父编排 execution]
  Parent --> Child[同轮子 execution]
  Root --> Worker[Owner Worker/Runtime]
  Child --> Worker
```

- **TaskDefinition** 只定义做什么，业务参数、资源绑定和权限留在 Owner 任务定义。
- **TriggerDefinition** 定义为什么、何时创建根运行，拟保存 `target_ref`、`trigger_type/spec`、`enabled`、`next_fire_at`、misfire/concurrency policy、授权主体和审计时间。
- **OrchestrationDefinition** 只定义同一轮如何协作，不能静默读取或改变子任务 Trigger。
- **Execution** 只记录本次发生的事实，并冻结 `trigger_id`、来源、计划时点、数据窗口、参数、定义版本、父子关系和业务运行身份。

目标路线建议由 Orchestrator 持有用户可配置 Trigger，统一时间、事件、授权和审计。Owner 保留任务执行、幂等、副作用和产物生命周期，Monitor 只读观察。迁移完成后删除 owner `schedule`、`next_run_at`、自动触发旧 API、due scheduler 和旧 `supports_schedule` 语义，固定维护任务仍按现行规范，不进入用户 Trigger。Continuous 继续使用 Transfer 自身运行契约。

## 三、触发冲突与依赖

一条生产链路默认只有一个主要自动入口。新增编排前展示被引用任务的全部 Trigger，检查窗口、参数和目标是否重叠。明显重复时阻止启用或要求用户显式选择，保存编排不静默停用/删除任务 Trigger。

多个 Trigger 可以并存，但必须有不同业务目的，例如小时增量与月度全量、不同窗口、参数、目标或隔离环境。名称差异不能作为区分依据。

| 层次 | 责任 |
| --- | --- |
| 配置冲突 | Trigger 控制面判断入口是否可能处理同批次。 |
| Fire 去重 | 以 `trigger_id + scheduled_for` 或 `external_event_id` 唯一约束防重复。 |
| 活动并发 | Owner 决定是否允许多个活跃 execution。 |
| 业务批次去重 | Owner 以 `task_ref + task_version + data_interval + target + mode` 等身份裁决。 |
| 副作用幂等 | Owner/Provider 处理写入与通知重试。 |

同轮依赖沿 Step 契约。跨运行依赖优先绑定资源版本、分区、产物或质量门禁，外部 execution 仅作为带任务身份、窗口和成功条件的备选。不能只等待“最近一次成功”。

## 四、授权、身份与观测

Trigger 保存授权主体、目标引用、参数和定义摘要，不保存长期 Token。创建或修改目标、参数、规则时由当前用户原子刷新。创建根 execution 前重新核对 Principal、Membership、Tenant、执行 Permission、授权版本、目标摘要和参数契约。父编排固化主体，子 execution 只通过可验证的 `parent_execution_id` 继承。Owner 仍负责领域和资源授权。

Monitor 只读展示启停、下次计划、最近 fire、创建延迟、冲突/漏跑/跳过/合并、窗口/补数、根子执行、入口来源、评估器健康和积压，并区分 Trigger 评估失败、授权失效和业务执行失败。

## 五、迁移顺序与完成标准

1. **概念修订**：确定 Orchestrator 归属、Trigger、两类运行身份、同轮与跨运行依赖、能力版本。
2. **统一入口**：建立唯一 Trigger 存储、事务 due claim、fire 唯一约束、列表/详情/启停/预览/冲突分析和共享前端。
3. **一次性迁移**：迁移 Meta、Transfer、Manager、Orchestrator 的计划与授权，切换调用方并删除旧 scheduler、活字段、API 和兼容开关。
4. **窗口和漏跑**：冻结 `scheduled_for`、`data_interval_start/end`，实现漏跑审计、预览、补数和并发策略。
5. **事件和数据就绪**：稳定事件 ID、版本/分区/产物事实及 all/any 等待后再开放事件 Trigger。

收口条件是：用户自动触发只有一个持久事实源，Trigger fire 事务去重，全部引用可查询，根 execution 可回查计划/窗口/参数/版本，Monitor 区分评估/授权/业务错误，固定维护和 Continuous 沿各自契约，规范、Swagger、页面和测试同步。

## 六、待决事项

| 事项 | 建议 |
| --- | --- |
| 控制面归属 | Orchestrator 承担统一 Trigger，名称和 UI 边界需最终确认。 |
| 根目标 | 一个 Trigger 一个 Task/Orchestration 根目标。 |
| 同目标多 Trigger | 允许有不同业务目的且通过冲突分析，默认阻止明显重复。 |
| `supports_schedule` | 新 capabilities 版本删除旧语义。 |
| 跨运行依赖 | 优先数据版本/分区/产物，execution 仅作有条件备选。 |
| 首版事件 Trigger | 暂不开放，先统一 Cron 和根运行身份。 |



<!-- 历史链接兼容锚点，详细过程归档到对应专题。 -->
<a id="41-把定时配置等同于完整调度"></a><a id="42-把-owner-scheduler-等同于任务执行器"></a><a id="43-把编排步骤依赖等同于等待既有上游运行"></a><a id="44-把禁止并发等同于业务去重"></a><a id="45-supports_schedule-同时承载两种容易误解的含义"></a><a id="71-一个生产链路默认只有一个主要自动触发入口"></a><a id="72-不自动关闭子任务trigger"></a><a id="73-多trigger可以存在但必须表达不同运行目的"></a><a id="101-时间与日历"></a><a id="102-数据窗口"></a><a id="103-漏跑策略"></a><a id="104-并发策略"></a><a id="105-事件策略"></a><a id="131-apache-airflow"></a><a id="132-azure-data-factory"></a><a id="133-databricks-jobs"></a><a id="134-prefect"></a><a id="135-aws-glue"></a><a id="136-可归纳的共同原则"></a><a id="阶段一正式概念和规范修订"></a><a id="阶段二统一trigger数据模型和api"></a><a id="阶段三一次性迁移并删除owner-schedule"></a><a id="阶段四数据窗口漏跑和补数"></a><a id="阶段五事件和数据就绪触发"></a><a id="151-orchestrator是否承担统一trigger控制面"></a><a id="152-trigger是否只允许一个根目标"></a><a id="153-是否允许同一目标存在多个trigger"></a><a id="154-supports_schedule如何处理"></a><a id="155-跨运行依赖优先依赖任务还是数据"></a><a id="156-第一阶段是否立即支持事件trigger"></a>
