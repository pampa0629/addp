# transfer.transfer_tasks 表说明

更新时间：2026-11-02

`transfer.transfer_tasks` 存储 Transfer 任务定义。任务的执行历史不在本表中保存，统一写入 `common.task_executions`。

阅读导航：[首次扫描](#首次扫描的提交与结果核对)、[配置结构](#二config-字段结构)、[endpoint 规则](#三endpoint-规则)、[任务状态](#四任务状态)、[领取时序](#任务状态与执行领取时序)、[用户入口](#用户任务定义与控制)、[TaskProvider 入口](#taskprovider-机器发现与执行)、[执行、恢复与验收](#执行恢复与验收边界)。

## 一、核心字段

| 字段 | 说明 |
|---|---|
| `id` | 任务 ID。 |
| `apply_identity` | 服务端生成且不可修改的全局 UUID；不进入任务 config 或公开请求。continuous PostgreSQL 使用它标识业务目标库 apply ledger 主线。 |
| `tenant_id` | 租户 ID。 |
| `name` | 任务名称。 |
| `description` | 任务描述。 |
| `task_type` | 当前固定为 `sync`；执行主链路以 `config` 为准。 |
| `config` | source / target endpoint JSON。 |
| `schedule` | Cron 表达式；为空表示手动任务。 |
| `batch_size` | 默认批大小。 |
| `enabled` | 定时任务是否启用。 |
| `auto_scan_metadata` | 是否自动触发 Meta deep scan；bounded、业务 Kafka 与数据库 CDC 的触发时机和精确范围统一见[写后扫描契约](../transfer-基本概念及配置说明.md#十一写后-meta-扫描)。 |
| `initial_metadata_scan_status` | continuous 首次目标扫描的私有提交状态：空值、`running`、`success` 或 `failed`；`success` 表示提交成功，结果核对见[首次扫描导航](#首次扫描的提交与结果核对)。 |
| `initial_metadata_scan_claim_token` / `initial_metadata_scan_lease_until` | continuous 首次扫描的 fencing claim；仅 `running` 时有效，领取、接管与 TTL 见[首次扫描 claim 契约](../../../docs/spec/tasks/Transfer同步执行.md#首次扫描-claim-与失败接管)。 |
| `initial_metadata_scan_attempt` | continuous 首次扫描领取次数。 |
| `initial_metadata_scan_execution_id` / `initial_metadata_scan_error` | 已提交的 Meta execution UUID 或最近一次提交错误；提交反馈与失败边界见[持久化说明](../数据库架构.md#九写后-meta-扫描)。 |
| `status` | `idle`、`running` 或 `blocked`；数据库 CDC 可因结构变化或 Kafka 恢复位点丢失阻断。仅符合条件的加列审批可解除结构阻断。 |
| `cdc_buffer_loss` | Kafka 恢复位点丢失时记录当前代次、分区及所需与最早保留位点。位点以十进制字符串返回。永久停止时清除当前阻断，执行记录保留原因。 |
| `desired_state` | continuous runtime 用户期望状态：`running` / `paused` / `stopped`，默认 `stopped`；bounded task 不消费。该字段不能单独判定数据库 CDC 是否永久停止，终态以 `capture_resources.status=stopped` 为准。 |
| `progress` | 当前任务进度百分比。 |
| `created_by` | 创建人 ID。 |
| `last_execution_id` | 最近一次执行 ID。 |
| `last_execution_status` | 最近一次执行状态。 |
| `last_run_at` | 最近运行时间。 |
| `next_run_at` | 下次计划运行时间。 |
| `created_at` / `updated_at` / `deleted_at` | 审计字段。 |

### 首次扫描的提交与结果核对

触发条件、普通 DML／batch 不触发、原生表完整 `targets` 和 encoded 目标 `ref_groups` 的精确范围统一见[写后扫描契约](../transfer-基本概念及配置说明.md#十一写后-meta-扫描)。claim 防重复、失败或过期后的接管及 TTL 要求沿[首次扫描 claim 契约](../../../docs/spec/tasks/Transfer同步执行.md#首次扫描-claim-与失败接管)；Meta API 提交失败与仓储／fencing 错误的不同处理见[数据库架构](../数据库架构.md#九写后-meta-扫描)。

上述 `initial_metadata_scan_*` 是私有持久字段，不直接序列化为公开 DTO，也不授予 Meta 读取或执行权限。`success` 或保存的 Meta execution UUID 仅记录提交结果；是否完成、目标 attributes 是否正确，须通过已授权的 Meta 入口核对对应 execution 与目标事实，不能以任务数据面继续运行代替。

bounded 与 continuous 扫描的固定版本、失败和清理结果分别见[SQL ETL 与 bounded 写后扫描](../../CLAUDE.md#sql-etl-与-bounded-写后扫描)、[continuous 精确扫描与审批](../../CLAUDE.md#continuous-精确扫描与审批归属)；标准入口和通用判定见[本表验收导航](#执行恢复与验收边界)，字段、状态或静态接线不作为扫描通过证据。

## 二、config 字段结构

`config` 必须使用新 endpoint 结构：

```json
{
  "runtime": {"boundary": "bounded"},
  "load": {"mode": "snapshot"},
  "source": {
    "locator": "addp://engine/1/path/public/source_roads?type=table",
    "data_type": "table",
    "representation": "native"
  },
  "target": {
    "parent_locator": "addp://engine/2/path/exports?type=directory",
    "name": "roads.parquet",
    "data_type": "table",
    "representation": "encoded",
    "format": "parquet",
    "policy": {"apply_mode": "replace"}
  },
  "transforms": [
    {
      "type": "field_mapping",
      "version": "v1",
      "mode": "project",
      "fields": [
        {"source": "name", "target": "road_name", "target_type": "string"}
      ]
    }
  ],
  "batch_size": 10000
}
```

旧字段不再兼容：

| 旧字段 | 当前替代 |
|---|---|
| `connector_type` | 通过 endpoint `locator` 解析 System engine。 |
| `source_config` / `target_config` | `source` / `target` endpoint。 |
| `output_format` / `file_type` | encoded endpoint 的 `format`。 |
| 旧 endpoint `engine_id` | endpoint `locator` 中的 engine id。 |
| 任务外层 `mappings` | `config.transforms[type=field_mapping]`。 |
| 顶层 `mode=batch` | `runtime.boundary=bounded` + `load.mode=snapshot`。 |
| `target.policy.write_mode` | `target.policy.apply_mode`；`overwrite` 收敛为 `replace`。 |

## 三、endpoint 规则

本节定位 `config` 中的 endpoint 与运行维度；字段必填性、能力组合及未支持项由下列正文维护，不按某一种同步模式概括全部任务。

| 配置主题 | 字段归属与权威正文 |
| --- | --- |
| 资源定位 | `source.locator` 指向已存在资源；`target.parent_locator` 指向已存在父 node，`target.name` 是其下待创建或待覆盖的资源名，见[Endpoint 字段](../transfer-基本概念及配置说明.md#22-endpoint-字段)。 |
| 数据类型与表示 | `source` / `target` 的 `data_type`、`representation` 按[table 组合](../transfer-基本概念及配置说明.md#31-endpoint-组合)、[动态记录原始导出](../transfer-基本概念及配置说明.md#32-动态记录原始导出)和[raw copy](../transfer-基本概念及配置说明.md#四raw-copy-支持范围)分别校验；动态 collection 没有可复制的单一内容流，不复用 raw copy。 |
| 格式与读写选项 | 格式声明与源事实见[format 声明与来源](../transfer-基本概念及配置说明.md#format-声明与来源)，raw copy target 的省略与一致性见[目标继承](../transfer-基本概念及配置说明.md#raw-copy-目标继承与一致性)；读写选项与完整路径范围分别沿[Endpoint 字段](../transfer-基本概念及配置说明.md#22-endpoint-字段)、[raw copy 支持范围](../transfer-基本概念及配置说明.md#四raw-copy-支持范围)。 |
| 执行边界与装载方式 | `runtime.boundary`、`load.mode` 是顶层运行维度，不是 endpoint 字段；定义见[同步执行契约](../../../docs/spec/tasks/Transfer同步执行.md#transfer-同步执行契约)，可执行组合见[当前支持矩阵](../transfer-任务语义与同步模式.md#三当前支持矩阵)。 |
| 变化识别 | 顶层 `load.change_detection` 分别沿[watermark 单／复合游标](../transfer-基本概念及配置说明.md#七watermark-bounded-incremental)、[业务 Kafka](../transfer-基本概念及配置说明.md#八continuouskafka-v1-契约与当前实现边界)及[数据库 CDC](../transfer-基本概念及配置说明.md#九数据库-cdc-v1-已冻结边界)；各自的源、目标、稳定键与非空间限制不互相推广。 |
| 目标应用策略 | `target.policy.apply_mode`、`target.policy.keys` 的适用模式、稳定键与目标幂等／原子应用要求统一见[写入策略](../transfer-基本概念及配置说明.md#六写入策略)及上述各同步契约，必须按任务组合和目标 Provider/capability 校验。 |

支持矩阵之外的组合由 planner 明确拒绝；CDC 的 Oracle 目标支持不扩展业务 Kafka 或 watermark 的目标范围。未支持项沿 [Kafka 当前边界](../transfer-基本概念及配置说明.md#当前能力与界面)与 [CDC 未支持项](../transfer-基本概念及配置说明.md#cdc-未支持项与运行事实)查阅，不以字段省略或运行时猜测放行。上述配置与能力导航不代表真实执行或授权已通过，验证入口与未覆盖项见[本表验收边界](#执行恢复与验收边界)。

## 四、任务状态

| 状态 | 说明 |
|---|---|
| `idle` | 任务级未运行或执行已结束，不代表不存在 pending execution。 |
| `running` | 任务级运行占用，可能仍有待领取的 bounded execution，具体时点见下方领取时序。 |
| `blocked` | 数据库 CDC 结构变化或 Kafka 恢复位点丢失已阻断同步；禁止直接 start/resume/retry。 |

任务是否成功、失败或重试，应查询 `common.task_executions` 对应记录；用户期望 `desired_state`、实际任务 `status` 和最近 execution status 的分工统一见[期望与实际运行状态](../../../docs/spec/tasks/Transfer同步执行.md#用户期望与实际运行状态)。

### 任务状态与执行领取时序

- bounded 普通有定义执行（非 replay）在创建 pending execution 的事务中就将任务置为 `status=running`，并保存 `last_execution_status=pending`，以阻止同一任务重复启动。此时 Worker 尚未领取。Worker 领取后，execution 才进入 `running`，并更新最近执行状态和运行时间。
- continuous 用户启动或显式恢复时保存 `desired_state=running`、`status=idle` 和 pending execution。supervisor 领取并建立 runtime session／lease 后，才将任务与 execution 置为 `running`。因此 `status=idle` 也可能对应等待领取的 continuous execution。

execution 的取值与开始时间统一见[公共执行状态](../../../docs/spec/tasks/执行记录与租约.md#执行状态枚举)和[执行记录字段](../../../docs/spec/tasks/执行记录与租约.md#执行记录规范)，bounded 领取与租约见[公共领取契约](../../../docs/spec/tasks/执行记录与租约.md#bounded-execution-领取租约和恢复契约)，continuous session 见[运行控制与执行身份](../../../docs/spec/tasks/Transfer同步执行.md#运行控制与执行身份)。任务状态与领取成功不代替实际读写、目标提交或[执行验收](#执行恢复与验收边界)。

## 五、API

路由前缀：`/api/v1/transfer`。用户任务定义与 TaskProvider 使用独立入口；标准后缀、响应与执行参数统一见 [TaskProvider 契约](../../../docs/spec/tasks/TaskProvider接口.md#标准-endpoint)，任务与执行入口总览见[模块核心 API](../../CLAUDE.md#核心-api)。

### 用户任务定义与控制

Console 与 Transfer 页面使用 `/task-definitions`。每次请求独立校验身份、当前 Tenant 和精确功能 Permission；读取、创建、修改、执行与删除不互相隐含，创建成功不代表获准启动。租户共享与页面动作边界统一见[任务授权](../transfer-基本概念及配置说明.md#13-租户阶段的任务授权)，Permission 声明以 [Manifest](../../authorization/permissions.yaml) 为准。

下表 Permission 均省略 `transfer.task.` 前缀。

| 方法 | 路径 | Permission | 说明 |
|---|---|---|---|
| `GET` | `/task-definitions` | `read` | 当前 Tenant 的用户任务列表，与机器发现入口分离；可用 `change_detection=cdc` 在服务端筛选数据库 CDC，并在筛选后计算分页和总数。该筛选不与 `runtime_boundary=bounded` 组合，不用于 TaskProvider 机器发现。 |
| `POST` | `/task-definitions` | `create` | 创建任务定义，不等于启动执行。 |
| `GET` | `/task-definitions/statistics` | `read` | 查询任务统计。 |
| `GET` | `/task-definitions/:id` | `read` | 查询任务定义详情。 |
| `PUT` | `/task-definitions/:id` | `update` | 更新任务定义。 |
| `DELETE` | `/task-definitions/:id` | `delete` | 删除任务定义；运行态与私有状态清理前提见[任务删除](../transfer-任务语义与同步模式.md#51-私有状态与任务删除)。 |
| `POST` | `/task-definitions/:id/start` | `execute` | bounded 创建 execution 并入队。continuous 原子设置 `desired_state=running` 并创建 `status=pending` 的 execution。 |
| `POST` | `/task-definitions/:id/replay` | `execute` | 业务 Kafka 的独立 bounded replay；范围与主状态隔离见[Checkpoint 与 Replay](../transfer-任务语义与同步模式.md#五状态checkpoint-与-replay)。 |
| `POST` | `/task-definitions/:id/pause` | `update` | bounded 关闭 owner schedule。continuous 设置 `desired_state=paused` 并通知 runtime 取消 execution。 |
| `POST` | `/task-definitions/:id/resume` | `update` | bounded 恢复 owner schedule。符合恢复资格的 continuous 设置 `desired_state=running` 并创建 `status=pending` 的新 execution。CDC 任务 `status=blocked` 时返回 `409 Conflict`。 [CDC 恢复资格与拒绝条件](../../../docs/spec/tasks/Transfer数据库CDC.md#恢复资格与终态判定) |
| `POST` | `/task-definitions/:id/stop` | `update` | 仅用于 continuous，设置 `desired_state=stopped` 并通知 runtime 取消 execution。 |
| `GET` | `/task-definitions/:id/schema-change` | `read` | 查询当前数据库 CDC schema change request 与可审批建议。 |
| `POST` | `/task-definitions/:id/schema-change/approve` | `update` | 审批当前可处理的 PostgreSQL／MySQL additive request。审批落库后任务为 `status=idle, desired_state=paused`，由用户另行 Resume。 [审批提交与实时源复核](../../../docs/spec/tasks/Transfer数据库CDC.md#审批提交与实时源复核) |
| `GET` | `/task-definitions/:id/dead-letters` | `read` | 查询当前任务的 DLQ 安全控制索引。 |
| `GET` | `/task-definitions/:id/dead-letters/:identity` | `read` | 查询单条控制索引，不返回原始消息或 payload reference。 |
| `GET` | `/task-definitions/:id/executions` | `read` | 查询任务执行记录；专业读取范围见[执行记录表](task_executions表.md)。 |

Agent 委托只沿上述创建入口，必须满足精确 scope/audience 与当前 Tenant 创建权限，并限制为禁用、无调度、无自动扫描的 bounded snapshot native table 任务；它不取得运行授权，也不创建 execution。委托与模块一次性执行的服务身份边界见[模块核心 API](../../CLAUDE.md#核心-api)。

### TaskProvider 机器发现与执行

以下端点只接受固定 `addp-orchestrator` Service Client 与当前 Tenant 上下文，分别要求不可委派的 `transfer.task_provider.read` 或 `transfer.task_provider.execute`；用户的 `transfer.task.*` 不能替代它们。路径占位符采用 TaskProvider 声明格式，`task_type` 当前仅支持 `sync`。

下表 Permission 均省略 `transfer.task_provider.` 前缀。

| 方法 | 路径 | Permission | 说明 |
|---|---|---|---|
| `GET` | `/task-provider/tasks` | `read` | 标准任务发现；无论是否带 `task_type=sync`，均强制只返回 bounded 任务。 |
| `GET` | `/task-provider/tasks/{task_type}/{id}` | `read` | 标准任务详情与 execution contract。 |
| `POST` | `/task-provider/tasks/{task_type}/{id}/execute` | `execute` | 标准执行入口；要求 `source=orchestrator` 和有效 `parent_execution_id`，拒绝 continuous 任务。 |
| `GET` | `/task-provider/executions/{execution_id}` | `read` | 标准 execution 安全状态投影，不公开持久执行实体或私有运行态。 |

### 执行、恢复与验收边界

bounded 的 `/task-definitions/:id/resume` 是调度控制 API。PostgreSQL/MySQL/OceanBase/openGauss/TiDB watermark execution 的 resume 由新 execution 自动读取 `transfer.sync_states` 完成，OceanBase/openGauss/TiDB 限非空间表。符合恢复资格的 continuous Resume 创建新 execution。

CDC 在 `status=blocked` 时拒绝普通 Start／Resume，返回 `409 Conflict`。只有可审批的 PostgreSQL／MySQL additive 变更能在原 capture generation 内恢复。审批落库后，用户须显式 Resume，由新 execution 从未推进的 committed offset 继续。其他 schema drift 沿 Stop 后新建任务和目标表的流程处理。 [恢复资格与终态判定](../../../docs/spec/tasks/Transfer数据库CDC.md#恢复资格与终态判定) · [审批落库与显式恢复](../../../docs/spec/tasks/Transfer数据库CDC.md#审批落库与显式恢复)

恢复分级与 snapshot 重跑条件统一见[恢复契约](../transfer-基本概念及配置说明.md#恢复分级)，continuous 的真实停止与恢复闭环见[停止契约](../../../docs/spec/tasks/Transfer同步执行.md#continuous-的真实停止)。bounded pause/resume 不中断 active execution；continuous stop 不等于整个 `sync` task type 已支持标准取消。当前 TaskProvider `supports_cancel=false`，不提供标准 execution cancel 入口，`transfer.task.cancel` 仍为 disabled。

此清单仅对应当前路由与权限声明；静态核对不等于用户页面或 Orchestrator 经实际入口、认证与 Tenant 授权到 Worker 的完整执行通过。任务创建、执行入队、运行成功、断点恢复和真实停止应分别核对。

测试分层遵循[测试与验收规范](../../../docs/spec/addp测试与验收规范.md#三标准入口)，具体命令与环境前提见[README 标准门禁](../../README.md#常规模块与专项门禁)；Oracle CDC 专项缺口、测试隔离和通用持久化要求统一见[数据库验收导航](../数据库架构.md#持久化与恢复验收)，不在本表重复命令清单。

固定版本、有效证据、失败与修复、清理及未覆盖项统一见[分版本证据索引](../../CLAUDE.md#专项约束与分版本证据)；真实 Cron 与子扫描隔离另见[bounded 定时授权证据](../../CLAUDE.md#bounded-定时授权验收)。各轮结果仅适用于所列源码与运行尝试，不代表当前 HEAD 已重跑；未运行、失败、跳过或未覆盖项不计为通过。
