# ADDP 调度与任务编排统一改造专题

统一 Trigger 尚待决策。[现行调度](#三当前事实入口) · [触发冲突](#七任务自身触发与编排触发的冲突规则) · [六项待决问题](#十五需要优先讨论确认的问题)

本专题讨论 execution 创建前的自动触发与编排控制面。创建后的领取、租约、恢复和终态另见[任务执行管理统一收口专题](ADDP任务执行管理统一收口专题.md)，其实施可独立推进。

## 一、专题目的

一个任务自身在 01:00 执行，又被 03:00 的定时编排调用，两次可以先后处理同一业务窗口和目标。现行规范将两者视为合法的独立入口，活动执行互斥只拦同时运行。本专题提出统一管理自动入口，以及识别同一业务批次的方案。

## 二、与正式规范的关系

现行任务和自身调度归 Owner，Orchestrator 持有编排，Monitor 聚合观察。

| 查阅范围 | 正式正文 |
| --- | --- |
| 概念与职责 | [ADDP 术语表](../concepts/addp术语表.md) · [ADDP 任务体系规范](../spec/addp任务体系规范.md) · [ADDP 模块架构图](../concepts/addp模块架构图.md) |
| 编排与调度 | [ADDP 任务编排体系图](../concepts/addp任务编排体系图.md) · [Common Scheduler README](../../common/scheduler/README.md) · [Orchestrator 模块说明](../../orchestrator/CLAUDE.md) |
| 执行与观测 | [ADDP 监控与执行体系图](../concepts/addp监控与执行体系图.md) · [执行记录与租约](../spec/tasks/执行记录与租约.md) |

## 三、当前事实入口

Owner 的 due claim、调度闭环与 Step 调用见[调度规范](../spec/tasks/编排与调度.md#调度规范)及[编排调度与子任务自身调度](../spec/tasks/编排与调度.md#编排调度与子任务自身调度)。具体模块的可调度性以[TaskProvider 能力声明](../spec/tasks/TaskProvider接口.md#capabilitiestask_capabilities)为准。

## 四、当前概念混淆

| 容易混淆的行为 | 边界 |
| --- | --- |
| <a id="41-把定时配置等同于完整调度"></a>Cron 与调度 | Cron 表达时间规则。数据窗口、漏跑、事件去重、并发和审计须另行定义。 |
| <a id="42-把-owner-scheduler-等同于任务执行器"></a>Scheduler 与执行器 | Scheduler 建立持久 execution，Worker／Runtime 负责业务执行。[执行可靠性](../spec/tasks/编排与调度.md#orchestrator-执行可靠性) |
| <a id="43-把编排步骤依赖等同于等待既有上游运行"></a>步骤与跨运行依赖 | Step 创建同轮子 execution。消费既有运行的结果须走[跨运行依赖](#82-跨运行或数据就绪依赖)。 |
| <a id="44-把禁止并发等同于业务去重"></a>活动互斥与批次去重 | 活动互斥只处理 pending／running 的同时存在。同批次的前后两次执行须由[业务运行身份](#92-business-run-identity)识别。 |
| <a id="45-supports_schedule-同时承载两种容易误解的含义"></a>`supports_schedule` | 当前只表达 Owner 自身定时闭环。Develop 可被定时编排调用，同时声明 `supports_schedule=false`。 |

## 五、建议统一的目标概念模型

待确认变更集中在 TriggerDefinition 的所有权、根目标和触发事实。现行任务、编排及执行对象仍沿正式规范。

```mermaid
flowchart LR
    Trigger["TriggerDefinition · 单一根目标"] --> Task["根任务 execution"]
    Trigger --> Orchestration["父编排 execution"]
    Orchestration --> Child["同轮子 execution"]
    Task --> Worker["Owner Worker / Runtime"]
    Child --> Worker
```

### 5.1 TaskDefinition只定义“做什么”

业务配置、参数与资源绑定留在 Owner 的[任务定义](../spec/tasks/任务定义与授权.md#任务定义规范)。自动计划迁入 Trigger；模块页面的定时入口改为调用统一 Trigger API。

### 5.2 TriggerDefinition定义“为什么、何时创建根运行”

拟独立持久化 Trigger。每个 Trigger 只指向一个 TaskDefinition 或 OrchestrationDefinition，多任务由编排表达。字段仍为设计语义。

| 内容 | 拟保存事实 |
| --- | --- |
| 身份与目标 | `id`、`tenant_id`、名称／说明、`target_ref`。 |
| 触发规则 | `trigger_type`（`schedule`、`event`、`data_ready`）、类型化 `trigger_spec`、`enabled`、`next_fire_at`。 |
| 治理与审计 | `misfire_policy`、`concurrency_policy`、Task Authorization Subject 和创建／变更时间。 |

### 5.3 OrchestrationDefinition只定义“同一轮怎样协作”

保留现行 [Step、依赖和输出绑定](../spec/tasks/编排与调度.md#orchestrator-规范)。编排执行时不读取或改变子任务 Trigger。

### 5.4 Execution只记录“这一次发生了什么”

沿[公共执行记录](../spec/tasks/执行记录与租约.md#执行记录规范)和现行手动入口。建议根 execution 冻结 `trigger_id`、类型与来源、`scheduled_for` 或事件身份、数据窗口、参数及定义版本，并关联业务运行身份和父子执行。后续 Trigger 修改只影响未来执行。

## 六、推荐的单一目标路线

### 6.1 统一自动触发控制面

推荐由 Orchestrator 持有用户可配置自动 Trigger，统一时间、事件、授权与审计，并提供跨模块查询和冲突分析。业务任务定义、执行入口、幂等及产物生命周期归原 Owner，Monitor 只读观察。

### 6.2 删除owner task schedule主路径

切换后删除旧 `schedule`、`next_run_at`、仅用于自动触发的 `enabled`、Owner due scheduler 和 `supports_schedule` 的旧语义，以及相应 API 与兼容读写。手动、Step 和 Trigger 目标分别按标准执行契约与授权准入。

### 6.3 固定系统维护任务不进入TriggerDefinition

非用户配置的固定维护沿[现行调度规范](../spec/tasks/编排与调度.md#调度规范)。维护能力若演进为用户可配置的持久任务，目标路线采用任务定义加统一 Trigger，并退出旧配置 Cron。

### 6.4 Continuous runtime不等于周期调度

此方案处理一次根运行的创建。Transfer continuous 的启停、恢复、lease、position 和 fencing 仍按[运行控制与执行身份](../spec/tasks/Transfer同步执行.md#运行控制与执行身份)及[租约与业务位点](../spec/tasks/Transfer同步执行.md#runtime-lease-与业务位点)。

## 七、任务自身触发与编排触发的冲突规则

- <a id="71-一个生产链路默认只有一个主要自动触发入口"></a>一条正式生产链路默认以一个 Trigger 启动编排。
- <a id="72-不自动关闭子任务trigger"></a>新增自动编排前展示被引用任务的全部 Trigger，检查窗口、参数和目标是否重叠。明显重复时阻止启用或要求明确选择，由用户决定停用、删除或保留独立 Trigger，并记审计。保存编排不静默改任务或 Trigger。
- <a id="73-多trigger可以存在但必须表达不同运行目的"></a>同一目标的多个 Trigger 应能说明实际差异，例如小时增量与月度全量、不同窗口、参数或输出，以及隔离验证与正式生产。名称差异本身不足以区分。

### 7.4 配置冲突、触发去重、并发控制和业务幂等分层处理

| 层次 | 负责方与判断对象 |
| --- | --- |
| 配置冲突 | Trigger 控制面判断不同入口是否可能处理同批次。 |
| Fire 去重 | Trigger 控制面防止同一计划时点或同一事件重复创建根执行。 |
| 活动并发 | Owner 执行入口决定是否允许多个活跃 execution。 |
| 业务批次去重 | Owner 按业务运行身份裁定同批次重跑。 |
| 副作用幂等 | Owner／Provider 控制重试或重放的写入与通知。 |

## 八、需要新增的两类依赖语义

### 8.1 同轮执行依赖

这是现行语义。父编排在同一轮执行 A，待 A 成功后创建子 execution B。沿[正式 Step 契约](../spec/tasks/编排与调度.md#orchestrator-规范)检查显式依赖与绑定。

### 8.2 跨运行或数据就绪依赖

这是待新增语义。A 由自己的 Trigger 运行，下游按指定批次或产物就绪启动 B，无需再调用 A。优先消费 ResourceLocator 对应的数据版本、业务分区、一组来源全部就绪、质量门禁通过或发布产物新版本。仅在无可识别产物时考虑等待外部 execution，并同时固定任务身份、业务窗口和成功条件。仅凭「最近一次成功」无法满足准入。

## 九、运行身份与防重复模型

### 9.1 Trigger fire identity

用于防止多实例竞争、重复事件或网络重试重复创建根运行。候选键为 `trigger_id + scheduled_for` 或 `trigger_id + external_event_id`，在数据库用唯一约束裁决，先查后插不足以去重。

### 9.2 Business run identity

Owner 按业务语义定义批次。候选组成是 `task_ref + task_version + normalized_data_interval + target_identity + execution_mode`。控制面传递窗口、Trigger 参数和父编排上下文。Owner 决定字段和作用域、哪些变化形成新运行、重复时 `reject`／`reuse`／`overwrite` 或创建新版本，以及补数、重跑和恢复如何关联原 execution。「复用」的对象和语义须在修订时明确，现行任务语义与执行记录继续沿[正式重复执行规则](../spec/tasks/任务定义与授权.md#任务语义身份与重复执行)。

## 十、统一Trigger需要覆盖的运行策略

| 策略 | 待确定的契约 |
| --- | --- |
| <a id="101-时间与日历"></a>时间与日历 | IANA 时区、Cron／日历、有效起止、业务日历和夏令时重叠或缺失。 |
| <a id="102-数据窗口"></a>数据窗口 | `scheduled_for` 与 `started_at` 分开。明确起止、日／小时／月／滚动窗口、手动选窗及批量补数。 |
| <a id="103-漏跑策略"></a>漏跑 | 停机或暂时停用后，选 `catch_up`、`latest_only`、`skip` 或 `coalesce`，并保留漏跑审计。 |
| <a id="104-并发策略"></a>并发 | 候选为 `reject`、`enqueue`、`coalesce` 和有界 `max_concurrency`，首版只开放已能可靠执行的少量策略。 |
| <a id="105-事件策略"></a>事件 | 来源、类别和稳定 ID，去重窗口、`all/any`、批量等待以及迟到、乱序、无效事件处理。 |

## 十一、授权与审计边界

沿现行[任务授权主体规范](../spec/tasks/任务定义与授权.md#任务授权主体)。目标 Trigger 保存授权主体、时间、目标引用与定义摘要，不存长期 Token。创建或改变目标、参数、触发规则时由当前用户原子刷新，创建根执行前复核当前 Principal、Membership、Tenant、执行权限、授权版本、目标摘要和参数契约。父编排固化主体，子执行只沿可验证的 `parent_execution_id` 继承。Owner 保留领域与资源授权，迁移盘点单独核对 Meta 集中采集例外。

## 十二、Monitor与可观测性要求

目标新增只读 Trigger 观测，包括启停、下次计划、最近 fire、计划／创建时间与延迟、冲突／漏跑／跳过／合并、窗口与补数、根子执行及全部入口来源、评估器健康与积压。分开记录 Trigger 评估失败、目标授权失效和业务执行失败。

## 十三、业界模型参考

| 参考入口 | 原参考主题 |
| --- | --- |
| <a id="131-apache-airflow"></a>Apache Airflow | [Airflow DAGs](https://airflow.apache.org/docs/apache-airflow/stable/core-concepts/dags.html) · [Airflow Scheduler](https://airflow.apache.org/docs/apache-airflow/stable/administration-and-deployment/scheduler.html) · [Airflow Asset-Aware Scheduling](https://airflow.apache.org/docs/apache-airflow/stable/authoring-and-scheduling/asset-scheduling.html) |
| <a id="132-azure-data-factory"></a>Azure Data Factory | [Azure Data Factory Pipelines and Activities](https://learn.microsoft.com/en-us/azure/data-factory/concepts-pipelines-activities) · [Create Schedule Triggers](https://learn.microsoft.com/en-us/azure/data-factory/how-to-create-schedule-trigger) |
| <a id="133-databricks-jobs"></a>Databricks Jobs | [Automate Jobs with Schedules and Triggers](https://docs.databricks.com/aws/en/jobs/triggers) · [Configure Task Dependencies](https://docs.databricks.com/aws/en/jobs/run-if) · [Trigger Jobs When Source Tables Are Updated](https://docs.databricks.com/aws/en/jobs/trigger-table-update) |
| <a id="134-prefect"></a>Prefect | [Prefect Schedules](https://docs.prefect.io/v3/concepts/schedules) · [Prefect Deployments](https://docs.prefect.io/v3/concepts/deployments) |
| <a id="135-aws-glue"></a>AWS Glue | [AWS Glue Triggers](https://docs.aws.amazon.com/glue/latest/dg/about-triggers.html) · [AWS Glue Workflows](https://docs.aws.amazon.com/glue/latest/dg/workflows_overview.html) |

<a id="136-可归纳的共同原则"></a>

这些参考用于对照触发条件、编排内依赖、运行记录与 Worker 的职责。ADDP 的对象与所有权按本专题待决事项确认。

## 十四、推荐实施顺序

| 顺序 | 方案确认后的交付与退出条件 |
| --- | --- |
| <a id="阶段一正式概念和规范修订"></a>1 · 修订规范 | 确定 Orchestrator 名称、边界与 TaskProvider capabilities 版本。修订 Trigger、两种运行身份、两类依赖，以及编排与执行观测图。 |
| <a id="阶段二统一trigger数据模型和api"></a>2 · 统一入口 | 唯一存储与数据库 due claim，按计划时点唯一去重 fire。解析任务／编排目标，核授权刷新及触发前复核。提供列表、详情、启停、预览、冲突分析及共享前端。 |
| <a id="阶段三一次性迁移并删除owner-schedule"></a>3 · 迁移并退出旧计划 | 一次转换 Meta、Transfer、Manager embedding、Orchestrator 的计划及授权，切换全部调用方和页面。删除旧 scheduler、活字段、API、capability 语义及兼容开关，核自动根执行唯一来源。 |
| <a id="阶段四数据窗口漏跑和补数"></a>4 · 漏跑与补数 | 冻结 `scheduled_for`、`data_interval_start`／`data_interval_end`，核漏跑审计、预览、批量补数、Trigger 并发策略及 Owner 的业务批次去重。 |
| <a id="阶段五事件和数据就绪触发"></a>5 · 事件和数据就绪 | 稳定事件身份、版本／分区／产物与 all/any 等待策略就绪后，再接入上游成功事实触发。跨运行等待与同轮 Step 分别验收。 |

## 十五、需要优先讨论确认的问题

| 待决事项 | 当前推荐 |
| --- | --- |
| <a id="151-orchestrator是否承担统一trigger控制面"></a>归属与命名 | 由 Orchestrator 承担。用户界面是否改称「调度与任务编排」、模块名及边界仍需决定。 |
| <a id="152-trigger是否只允许一个根目标"></a>根目标数量 | 每个 Trigger 一个根目标，多个任务经显式编排。 |
| <a id="153-是否允许同一目标存在多个trigger"></a>同目标多 Trigger | 允许有不同业务目的且通过冲突分析的 Trigger，默认阻止明显重复生产入口。 |
| <a id="154-supports_schedule如何处理"></a>`supports_schedule` | 在新 capabilities 版本删除旧语义，由持久定义、标准执行入口与延迟授权确定目标资格。 |
| <a id="155-跨运行依赖优先依赖任务还是数据"></a>跨运行依赖对象 | 优先数据版本、分区或产物就绪。外部 execution 作为带任务、窗口、成功条件的备选。 |
| <a id="156-第一阶段是否立即支持事件trigger"></a>首版事件能力 | 暂不开放。先统一 Cron 和根执行身份，后续以稳定事件与数据就绪事实接入。现行 [`event` 触发类型](../spec/tasks/执行记录与租约.md#触发类型和来源)仍按规范使用。 |

## 十六、改造完成标准

- 用户自动触发只有一个可持久化事实源。现有四类计划完成一次性迁移，旧活字段、API、Scheduler 和兼容路线全部退出。
- 时间 Trigger 通过事务领取和唯一约束创建根执行。Step 独立派发，同一目标的全部 Trigger 与编排引用可查询。配置冲突、fire 去重、活动并发、业务去重及副作用幂等分别核验。
- 根 execution 可回查 Trigger、计划时点、数据窗口、参数和版本。Monitor 能区分评估、授权与业务执行错误。固定维护和 continuous 仍沿各自契约。
- 正式概念、规范、Swagger、用户入口和测试同步，按实际运行证据认定迁移完成。

## 十七、当前建议结论

首版建议先统一 Cron 和根执行身份；跨运行依赖等待可验证的上游就绪事实。[决策清单](#十五需要优先讨论确认的问题) · [迁移顺序](#十四推荐实施顺序)
