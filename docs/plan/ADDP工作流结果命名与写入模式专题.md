# ADDP 工作流结果命名与写入模式专题

本文整理工作流产生正式结果时的命名、创建、覆盖、重复执行和失败恢复边界。方案已确认，当前按兼容路径分阶段落地，不改变数据库表结构或运行服务默认行为。

## 一、问题与目标

工作流编辑器可以提供结果名称建议，但正式结果的名称属于用户这次执行的业务输入。系统不能在用户未明确选择时把建议名称静默升级为正式名称。

工作流还需要区分三种不同动作。

| 层次 | 语义 | 负责方 |
| --- | --- | --- |
| 用户写入模式 `create` | 目标不存在时新建。目标已存在必须稳定失败 | 用户执行请求、实际写入 Owner、IAM |
| 用户写入模式 `overwrite` | 用户明确允许更新已有目标。写入前再次核验覆盖权限 | 用户执行请求、实际写入 Owner、IAM |
| 技术提交动作 `replace` | Provider 在同一目标上的原子替换实现 | 实际写入 Owner、Provider |

`replace` 不能直接作为用户授权，也不能因为 Provider 支持原子替换就推出用户拥有 `overwrite` 权限。

本专题的目标是让同一套规则同时适用于 Develop 手动执行、Orchestrator 编排执行、Model3D 工作流和 AI Workflow。不同 Owner 只负责各自的运行时校验与提交证明。

## 二、当前事实与缺口

### 已有能力

- Develop 工作流绑定已经把 `target_name` 作为执行参数，并能合并任务默认参数和单次执行覆盖参数。
- 目标资源已经使用 `target_parent_locator` 与 `target_name` 组成稳定目标身份。
- 通用工作流适配器已将公开枚举统一为 `create` 和 `overwrite`。旧定义中的 `replace` 在 Develop 边界归一化为 `overwrite`，Provider 仍使用物理 `replace`。
- 部分跨模块任务契约已经使用 `overwrite` 表达业务写入意图，并在运行时映射为 Provider 的 `replace`。
- System 的引擎访问授权已经区分 `create`、`overwrite` 等动作，且明确创建权限不自动推出读取或覆盖权限。
- 任务执行规范已经要求执行输入冻结、结果未知时先核清原操作、禁止未经证据重发外部效果。

### 需要统一的缺口

- `replace` 在部分工作流中仍被当作公开写入模式，容易让用户把技术动作理解为覆盖授权。
- Model3D 和 AI Workflow 的保存算子仍只开放 `create`，会显式拒绝已冻结的 `overwrite`，等待实际覆盖授权入口接入。
- Orchestrator 可以冻结执行契约和上游输出引用，但尚未有专门的目标名称与写入模式覆盖对象。
- 任务定义、单次执行请求、执行记录和结果记录对名称与写入模式的职责还没有在一处固定。
- 现有测试缺少目标名称覆盖后的冻结、已存在目标冲突、覆盖权限拒绝与撤权、重试对账等场景。

## 三、统一对象模型

### 3.1 任务定义

任务定义保存可复用的默认配置，不保存某次执行的最终目标身份。

建议字段如下。

| 字段 | 要求 |
| --- | --- |
| `target_parent_locator` | 可选默认父定位。必须是标准 `ResourceLocator`，保存前校验租户与资源类型 |
| `target_name_suggestion` | 可选建议名称，只用于编辑器初始值或执行表单提示。不能作为本次执行的正式目标 |
| `write_mode_default` | 可选默认用户模式，仅允许 `create` 或 `overwrite`。保存为默认值不等于授予权限 |
| `output_schema` | 结果格式和结构约束，不包含用户本次的正式名称 |

已有 `target_name` 任务参数继续兼容为执行表单的初始值时，应在文档中明确它是建议值。新路径应使用 `target_name_suggestion` 以减少语义歧义。是否保留旧字段需要在公共契约评审时决定。

### 3.2 执行请求

每次正式执行必须提交完整的目标覆盖对象。未提交名称时，若任务没有明确的临时试跑模式，直接返回参数错误，不自动生成正式名称。

建议结构如下。

```json
{
  "execution_contract": {
    "outputs": [
      {
        "output_id": "scene",
        "target_parent_locator": "addp://engine/7/path/results?type=prefix",
        "target_name": "九龙塘三维场景.glb",
        "write_mode": "create"
      }
    ]
  }
}
```

执行请求的约束如下。

- `target_name` 是用户对这次结果的正式命名。系统可以提供建议值，但必须由用户确认后写入请求。
- `target_parent_locator` 与 `target_name` 共同形成目标身份。不能只按名称跨父目录查找目标。
- `write_mode` 只允许 `create` 或 `overwrite`。缺省值只能来自任务定义的默认值，并且要在执行请求回显和冻结时固化。
- Orchestrator 只能绑定任务声明过的输出端口，不能通过任意参数把只读步骤变成写入步骤。
- 上游输出引用只能提供内容或已声明的资源定位，不能覆盖用户在本次执行中提交的目标名称和写入模式。
- 同一执行的多个输出必须有唯一 `output_id`，每个输出独立冻结名称、模式、权限和提交状态。

临时试跑可以使用隔离的临时名称，但临时成果不能自动登记为正式结果，也不能在执行结束时隐式改名或覆盖正式目标。

### 3.3 执行记录

执行记录保存本次请求的不可变事实和每个输出的冻结身份。

建议保存以下字段。

| 字段 | 语义 |
| --- | --- |
| `execution_id` | 本次执行身份 |
| `attempt` | 同一执行的领取尝试代数 |
| `requested_target_name` | 用户提交的原始名称 |
| `requested_write_mode` | 用户提交的 `create` 或 `overwrite` |
| `target_parent_locator` | 规范化后的父定位摘要 |
| `target_identity_hash` | 父定位、名称、租户和输出端口的稳定摘要 |
| `permission_snapshot` | 执行前核验的权限版本或引用，不替代写入前再次核验 |
| `provider_operation_id` | 实际 Provider 操作身份，可为空 |
| `physical_commit_mode` | Provider 最终使用的 `create` 或 `replace`，仅作技术事实 |
| `commit_state` | `not_started`、`prepared`、`committed`、`conflict`、`failed`、`unknown` |

执行领取重试只增加 `attempt`，不能修改以上目标身份和用户模式。需要换名称或换模式时必须创建新的 execution。

### 3.4 结果记录

结果记录只在实际提交证据明确后登记正式结果身份。它至少包含执行身份、输出端口、目标身份摘要、内容摘要、Provider 提交回执、产生时间和血缘引用。

结果记录不能由“Provider 返回成功”单独推断。Owner 需要提交目标存在性、版本或原子提交回执。回执未知时主执行状态仍保持 `unknown`，写入回执单独标记 `reconciliation_stage=required`，不发布为成功，也不通过再次写入来猜测结果。

## 四、命名规则

### 4.1 系统建议名

系统可以根据任务名、输入摘要、日期或输出格式生成建议名，例如 `台北故宫_三维场景_20261215.glb`。建议名应在编辑器中可修改，并明确标记为建议值。

系统不得在以下情况下自动把建议名当作正式名。

- 用户只打开编辑器但未提交执行。
- 用户提交执行时没有填写名称，且任务没有经过明确确认的临时试跑模式。
- `create` 因目标已存在失败。
- 重试时原提交结果未知。

### 4.2 用户名称校验

名称校验只负责安全和格式，不负责替用户选择业务名称。校验至少包括父定位允许的字符集、长度、路径分隔符、保留名称、扩展名和目标格式匹配。

名称校验通过不代表目标可写，也不代表覆盖权限已通过。目标存在性、租户边界、当前权限和并发版本必须在实际写入处再次核验。

### 4.3 名称冲突

`create` 遇到相同租户、相同父定位和相同名称的现有目标时，返回稳定的 `target_exists` 业务错误，并保留原执行请求和审计事实。系统不得自动改名、自动切换 `overwrite` 或删除旧目标后重建。

`overwrite` 只有在用户明确提交且实际写入处核验通过时才能进入 Provider。名称冲突本身不授予覆盖权限。

## 五、写入模式与权限边界

### 5.1 用户模式

`create` 表示只允许创建不存在的目标。

`overwrite` 表示用户明确要求更新已有目标。IAM 需要在实际写入处核对目标、租户、输出类型、当前授权、授权版本、并发条件和撤权状态。创建权限不能自动推出覆盖权限。

### 5.2 Provider 动作

Owner 可以把用户的 `create` 映射为 Provider 的独占新建，把用户的 `overwrite` 映射为 Provider 的原子 `replace`。映射结果必须记录到执行事实中。

Provider 的 `replace` 只能在 Owner 已经确认用户 `overwrite` 权限后使用。任何直接在运行时传入 `replace` 的调用都必须被拒绝，除非调用上下文同时包含已冻结的用户模式和有效的写入授权证明。

### 5.3 覆盖的并发条件

覆盖写入应支持可选的目标版本或内容摘要条件。用户未提交条件时，Owner 至少需要在同一写入事务内重新读取目标当前版本。目标在核验和提交之间发生变化时返回冲突，不静默覆盖新版本。

删除旧目标后重新创建不能绕过覆盖权限，也不能被当作原子替换的等价实现。

## 六、重复执行、重试与未知状态

### 6.1 重复执行

重复执行是用户发起的新 execution。它可以复用任务定义，但必须重新提交或确认目标名称和写入模式，并重新冻结输入、权限和执行期限。

系统不因为发现历史结果就自动把新 execution 改成覆盖。用户选择 `create` 时目标已存在仍返回 `target_exists`。

### 6.2 失败重试

失败重试用于同一 execution 的可恢复运行故障。重试保留原目标名称、父定位和用户写入模式，重新领取时只增加 `attempt` 并重新核对当前权限和租约。

重试不得把原来的 `create` 改成 `overwrite`，也不得把原来的 `overwrite` 降级成 `create`。权限已撤回时重试必须拒绝，不能沿用旧快照放行。

### 6.3 提交结果未知

如果 Provider 调用已发出但回执丢失，执行进入 `unknown`，写入回执标记 `reconciliation_stage=required`。Owner 必须按原 `provider_operation_id`、目标身份和版本条件查询原操作结果。

在对账完成前禁止再次提交、自动换名、自动覆盖或创建新的物理操作。对账明确为未提交后，是否允许同一 execution 继续尝试要由 Owner 的恢复契约决定。对账明确已提交后，只补写结果记录和审计，不重复写入。

## 七、模块职责

| 模块 | 责任 | 不负责的事项 |
| --- | --- | --- |
| Develop | 收集用户名称和模式，生成可编辑建议名，构造执行请求，展示冲突与权限错误 | 不自行决定覆盖，不用浏览器状态代替冻结事实 |
| Orchestrator | 保存编排级输出声明，绑定上游输出，冻结每个输出的目标覆盖对象，传递执行级重试和对账状态 | 不绕过 Owner 直接访问存储，不替用户生成正式名称 |
| Task Tracking | 保存 execution、attempt、目标冻结、重试关系、未知状态和对账进度 | 不裁定业务覆盖权限，不执行 Provider 写入 |
| IAM/System | 核对当前用户、租户、目标、动作、授权版本、撤权和并发条件，签发或拒绝写入证明 | 不生成名称，不替用户选择 `create` 或 `overwrite` |
| Model3D / AI Workflow | 只消费已冻结的输入和目标，按用户模式映射 Provider 动作，提交真实创建或替换证明 | 不改目标身份，不以模型或算子能力推导写入权限 |
| Provider | 在 Owner 提供有效写入证明后执行独占创建或原子替换，并提供可对账的操作身份 | 不解释用户权限，不自动重试未知外部效果 |
| Meta/Asset | 接收成功结果的元数据、血缘和可见性投影 | 不参与执行前名称选择，不把临时结果自动发布为正式资产 |

## 八、Orchestrator 的编排约束

编排定义只声明输出端口和默认建议，不冻结某次执行的最终名称。执行时由用户或调用方为每个输出提交覆盖对象。编排运行器在派发前完成以下检查。

1. 输出端口存在且声明为可写。
2. 目标父定位和名称属于当前租户的规范资源范围。
3. `write_mode` 属于 `create` 或 `overwrite`。
4. 上游引用类型与输出格式匹配。
5. 每个输出均有独立的权限核验状态。
6. 所有输出冻结成功后才允许派发写入步骤。

任一输出进入 `target_exists`、`permission_denied`、`conflict` 或 `unknown`，编排应停止后续依赖该输出的步骤。已经明确提交成功的其他输出保留事实，不通过回滚或再次执行伪造整体成功。

## 九、建议的最小错误码

| 错误码 | 语义 |
| --- | --- |
| `workflow.target_name_required` | 正式执行未提交目标名称 |
| `workflow.target_name_invalid` | 名称不符合目标格式或路径规则 |
| `workflow.target_exists` | `create` 目标已存在 |
| `workflow.overwrite_not_requested` | 目标已存在但请求没有明确提交 `overwrite` |
| `workflow.overwrite_forbidden` | 当前用户或服务没有覆盖权限 |
| `workflow.target_version_conflict` | 覆盖条件与目标当前版本不一致 |
| `workflow.write_receipt_unknown` | 写入回执未知，必须先对账 |
| `workflow.retry_target_frozen` | 重试请求尝试修改已冻结目标 |

错误码属于业务契约，具体 HTTP 状态和双语说明应在实现对应模块时同步更新 Swagger。

## 十、最小充分验证

实现阶段至少补充以下确定性测试。

1. 任务提供建议名时，单次执行仍必须提交并冻结用户正式名称。
2. 单次执行覆盖名称后，运行时和结果记录都保持该名称，不能回读任务默认值。
3. `create` 目标已存在时返回 `target_exists`，不自动改名或转覆盖。
4. `overwrite` 有权限时映射到 Provider `replace`，结果记录同时保留用户模式和技术动作。
5. `overwrite` 无权限、权限撤回或租户不一致时在实际写入处拒绝。
6. 失败重试保留目标身份和写入模式，仅递增 attempt。
7. 回执未知时只执行原操作对账，不产生第二次物理写入。
8. Orchestrator 多输出中任一目标失败时停止依赖步骤，并保留其他输出的真实提交事实。

验证应分别覆盖 Develop、Orchestrator、Model3D、AI Workflow、System/IAM 的实际消费者。确定性测试通过不替代真实权限、编排和 Provider 提交验收。

## 十一、已确认的取舍与推进顺序

本轮已确认以下取舍，后续实现按此执行。

- 是否把现有任务定义中的 `target_name` 正式改名为 `target_name_suggestion`，还是保留字段名并在文档中明确其仅为默认建议。
- `overwrite` 作为统一公开模式，但只有实际接入覆盖核验的 Owner 才能开放执行。
- 首版不要求用户提交版本号，由实际写入处在同一事务或 CAS 中核对目标当前版本，后续再增加可选 `expected_target_version`。
- 任务追踪复用 `unknown` 主状态，写入回执增加对账阶段字段，不新增 `pending_reconciliation` 主状态。
- IAM 由通用覆盖核验入口提供写入证明，Model3D、AI Workflow 和 Orchestrator 分别在自身 Owner 边界接入，不把 Provider 能力当成授权。

建议的实施顺序如下。

1. 先确认本方案中的字段和状态语义。
2. 由 Task Tracking 固化执行冻结、重试和未知回执对账契约。
3. 由 IAM 固化 `create` 与 `overwrite` 的实际核验入口和错误语义。
4. Develop 与 Orchestrator 接入统一执行请求。
5. Model3D 与 AI Workflow 接入 Owner 侧保存校验和真实回执。
6. 补齐 Swagger、双语文档、确定性测试和编排验收。

## 十二、当前已落地的兼容实现

- `common/engine/workflowaccess` 同时保存用户请求模式 `requested_write_mode` 和 Provider 物理模式 `write_mode`，并校验两者只能按 `create -> create`、`overwrite -> replace` 映射。
- Develop 接受旧工作流中的 `write_mode=replace`，在进入通用解析器前转换为用户模式 `overwrite`，新公开参数只展示 `create`、`overwrite`。
- `common/execution` 提供写入契约冻结、目标身份摘要、重试目标不变校验和未知回执对账记录 helper，复用现有 `execution_config`、`metadata` JSON 字段。
- Model3D 与 AI Workflow 在保存前检查 `requested_write_mode`，当前覆盖请求稳定拒绝，避免把 Provider 的原子替换能力误当成用户覆盖授权。

上述实现已补充 Develop、Common、Model3D 和 AI Workflow 的确定性测试。AI Workflow 的完整 Python 测试仍依赖本机未安装的 `opentelemetry`，以静态编译和可运行的 Model3D 针对性测试作为当前本地证据，完整依赖环境留给 CI。

