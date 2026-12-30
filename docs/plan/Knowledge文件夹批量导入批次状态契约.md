# Knowledge 文件夹批量导入批次状态契约

## 文档定位

本文是文件夹批量导入的待确认设计。它只冻结批次编排、状态投影、幂等和恢复边界，不开放 HTTP 接口，不修改数据库表，也不替代现有单文档 `pdf_generation` 生命周期。

文件夹导入的唯一业务原件仍由 Business 存储保存。Knowledge 只保存知识库目录关系、批次编排事实和现有 generation 的派生索引。来源身份、格式事实和原件权限分别由 Meta、Common、System 及可选 Security 提供。

## 当前实现和复用边界

当前主线已经有以下能力。

- `knowledge/backend/batch_ingest.py` 负责路径规范化、批次排序、幂等去重、路径冲突拒绝、失败项筛选和工作项状态聚合。
- `knowledge/backend/batch_worker.py` 只提供纯状态转换，负责领取 pending 工作项、记录单项终态、保留未知远端写屏障和生成失败重试计划；它不启动 worker、不读取原件、不写数据库。
- `library_directory` 提供租户和知识库范围内的目录树基础 CRUD。
- `pdf_generation` 仍是单份文档的 building、active、failed、retired 生命周期。
- `Knowledge.link`、`collect` 和来源读取适配器负责单份文档的权限复核、索引发布和清理。
- Meta 提供 DataItem、来源定位、格式事实和版本核验，Business 提供原件，System 负责当前用户身份和来源授权。

批次服务只做编排和状态汇总。它不能复制格式识别、来源权限、解析器、索引发布、撤权清理或对象存储访问。

## 目标和非目标

### 目标

1. 把一个已授权的目录清单转换为稳定、可重放的单文档工作项。
2. 让用户能区分待处理、处理中、成功、部分失败、全部失败和取消后的状态。
3. 允许只重试本批次已记录且失败的工作项，避免误创建新的 generation。
4. 在目录、来源摘要、租户和知识库范围内保持幂等，避免重复索引和跨库引用。
5. 让进程重启、来源撤权和远端索引写入未知时可以继续收口，不以旧状态推断成功。

### 非目标

- 本阶段不支持从浏览器直接把本地文件夹写入 Business。
- 本阶段不定义 Business 上传任务、Meta 批量发现接口或任务通知接口。
- 本阶段不把目录路径当作对象存储路径，也不让 Knowledge 持有存储密钥。
- 本阶段不新建 `batch_generation` 或第二套文档状态机。
- 本阶段不开放 TXT、Markdown、Office、视频和音频的公共导入路由。

## 批次身份和快照

批次建立时必须固定以下输入。批次记录保存身份和摘要，不保存原件正文、分块、向量或模型提示词。

| 字段 | 约束 |
| --- | --- |
| tenant | 当前用户所在租户，必须是正整数 |
| library | 当前用户有管理权限的知识库，必须属于 tenant |
| plan_revision | 批次计划的单调版本，重试使用新 revision，不改写旧计划 |
| source_snapshot | Meta 返回的来源快照或可验证版本事实 |
| entries | 已经通过 Meta 事实校验的 DataItem 和规范化相对路径 |
| created_by | 当前普通用户的租户成员身份 |
| created_at | 服务端时间 |

每个工作项的幂等身份由 `item + source_digest` 组成。路径同时参与冲突校验。同一个 DataItem 在一个批次中出现多个路径或多个摘要时拒绝整批计划。同一路径映射到不同 DataItem 或摘要时也拒绝整批计划。

批次创建前只读取 Meta 元数据和权限事实，不读取原件正文。原件读取只能在单项实际开始时进行，并且在读取、解析、写索引、发布和交付前分别复核当前用户来源权限、库成员、来源快照和可选 Security 保护状态。

## 状态投影

批次状态是对工作项和单文档 generation 的聚合视图。`pdf_generation` 的状态仍是内容发布的唯一事实，批次状态不能授权检索，也不能替代 generation 的最终复核。

### 批次状态

| 状态 | 进入条件 | 对外含义 | 是否可重试 |
| --- | --- | --- | --- |
| `planned` | 计划通过路径、身份和冲突校验，尚未派发工作项 | 批次已登记，尚未读取原件 | 可以启动或取消 |
| `running` | 至少一个工作项已派发，仍有 pending 或 building 项 | 批次正在处理 | 可以继续或取消 |
| `succeeded` | 所有工作项均为 active 或幂等跳过，且没有未完成清理 | 全部工作项已达到可检索状态 | 不需要重试 |
| `partial_failed` | 至少一个工作项成功，至少一个工作项最终失败 | 批次部分完成，失败项可单独重试 | 可以仅重试失败项 |
| `failed` | 所有工作项均已终态，至少一个失败，且没有 active 成功项 | 批次没有成功的工作项 | 可以仅重试失败项 |
| `canceled` | 用户取消后所有在途工作项均已收口，未再派发新项。已完成或已失败的工作项保留原事实 | 批次不再继续处理 | 不在原批次内重启 |

状态聚合遵循以下规则。

1. `building` generation 或存在未确认的远端写入时，批次不能进入 `succeeded`、`partial_failed`、`failed` 或 `canceled`。
2. `active` generation 只有经过当前来源和保护状态复核后才能计入成功。历史 active 不自动为当前批次提供成功证明。
3. `retired` generation、撤权项和未知远端清理结果不能计入成功，相关项必须保持失败或隔离状态。
4. 空批次不创建可检索内容，直接拒绝计划。所有条目在计划阶段被拒绝时不创建批次状态记录。

### 工作项状态

工作项是批次对单文档 generation 的引用，不是第二套发布状态机。

| 工作项状态 | 对应事实 |
| --- | --- |
| `pending` | 已计划，尚未创建 generation |
| `building` | 已创建 building generation 或存在未完成的写入回执 |
| `succeeded` | 对应 generation 已 active，并完成索引写入和当前权限复核 |
| `skipped` | 发现同一 item、摘要和路径的现有 active generation，已完成当前权限复核 |
| `failed` | 单项失败，失败原因已分类，旧 generation 未被复活 |
| `canceled` | 尚未派发或取消后完成收口 |

工作项不能直接从 `failed` 回到 `succeeded`。重试应创建新的 `plan_revision`，重新调用现有 `Knowledge.link` 或统一 generation 服务，并把旧工作项保留为审计事实。

## 目录映射

目录路径统一为 POSIX 相对路径，由 `batch_ingest.normalize_relative_path` 校验。

- 拒绝绝对路径、空段、`.`、`..`、反斜杠、结尾斜杠和 NUL 字符。
- 文件名最后一段只用于展示和批次定位，不代表格式事实。
- 父目录按路径前缀排序后逐层查找或创建，创建操作必须再次核验当前知识库管理权限。
- 目录创建失败只阻断依赖该目录的工作项。已经成功发布的其他工作项不得回滚或移动。
- 目录删除仍遵循现有空目录约束。批次取消不会隐式删除用户已有目录。

## 纯状态转换实现

`batch_worker.py` 为未来执行器提供以下无副作用转换。执行器必须在数据库行锁和现有单文档流程边界内调用，不能把这些函数当作授权或发布证明。

- `claim_next` 只把一个 `pending` 项变为 `building`，按计划路径稳定排序，取消或终态批次拒绝继续派发。
- `complete_item` 只允许已领取项进入 `succeeded`、`skipped`、`failed` 或已确认远端写入收口的 `canceled`。重复提交同一终态幂等，冲突终态拒绝。
- `remote_write_state="unknown"` 会保持批次为 `running`，必须由调用方在核实全部外部写入和清理后调用 `settle_remote_writes`。
- `retry_failed` 只返回当前批次已记录的失败项计划，不改写旧批次、不复活旧 generation，也不创建新的数据库记录。

这组函数没有替代 `pdf_generation` 生命周期。实际执行仍需逐项调用现有 `Knowledge.link`、权限复核、索引发布和 `collect` 清理流程。

## 执行和重试

建议的执行顺序如下。

1. 使用当前普通用户调用 Meta，获取候选 DataItem、来源快照、canonical format 和存储定位。
2. 调用 `build_batch_plan`，完成路径和幂等冲突校验。
3. 在 Knowledge 内登记计划快照，不读取原件正文。
4. 按规范化路径和 DataItem 编号稳定排序，逐项调用现有目录和单文档 generation 流程。
5. 每个单项在读源、解析、保护、索引写入和发布前重核授权。任何一项拒绝都只影响该项，除非批次快照本身失效。
6. 逐项记录 generation、source_digest、parser/normalization 身份和失败分类，最后聚合批次状态。

重试只接受当前批次已经记录且状态为 `failed` 的项。以下情况必须重新建立计划，不能在原批次内重试。

- DataItem、路径、来源摘要或 Meta 快照发生变化。
- 当前用户库管理权限、来源读权限或 Security 投影发生变化。
- 原批次存在未知远端写入或未完成清理。
- 解析器、保护规则或索引部署版本变化。

重试不得读取旧批次保存的正文或分块，也不得把旧 citation、旧 generation 或旧 Meilisearch 文档重新设为 active。

## 取消、崩溃和未知状态

取消只阻止尚未派发的工作项。已经开始的工作项必须等待当前操作返回或进入隔离状态。HTTP 取消、进程退出和 `writer_open=false` 都不能单独证明远端写入已停止。

服务重启后按以下顺序恢复。

1. 读取批次和工作项的身份、generation 和外部写入回执。
2. 对 `building`、未知回执和未确认清理项执行现有 generation 收口流程。
3. 未能证明远端写入停止时保持隔离，不重发同一 generation。
4. 只有所有项达到终态后，才重新计算批次聚合状态。

来源撤权、保护投影收紧或 Meta 快照漂移时，停止后续派发并撤下不可见 generation。当前用户再次获得权限不能自动复活旧批次，必须重新建立计划。

## 审计和可观测性

审计只保存租户、知识库、批次标识、计划版本、DataItem 身份、路径摘要、source_digest、generation、状态变更、失败分类和清理状态。不能记录正文、分块、向量、原始响应、访问令牌或可逆诊断数据。

至少应区分以下失败分类。

- `authorization_denied`。当前用户或库成员权限失效。
- `source_snapshot_changed`。Meta 来源版本或摘要发生变化。
- `format_unavailable`。Meta 格式没有可用的现有解析契约。
- `publication_failed`。解析、索引写入或发布失败。
- `cleanup_unknown`。远端清理状态无法确认。
- `canceled`。工作项在派发前被取消。

日志和指标不得把批次成功等同于产品验收。真实来源读取、浏览器、Hosted 和部署版本仍需按各自验收规范单独记录。

## 后续公共契约待确认

真正开放文件夹上传前，需要用户和相关模块共同确认以下事项。

1. Business 上传任务的输入、唯一原件归属、大小限制和生命周期。
2. Meta 批量 DataItem 发现、目录事实、source snapshot 和分页语义。
3. Knowledge 批次查询、取消、重试和失败项下载的公开 API 版本。
4. 批次记录和工作项记录是否进入现有 Knowledge PostgreSQL schema，或复用平台任务模块。
5. Security owner、index/delivery action 和离线有效期语义。
6. 是否允许一次批次混合 PDF、TXT 和 Markdown，以及各格式的引用响应字段。

上述决定未确认前，继续维护 `batch_ingest.py` 的纯规划器、合成测试和本地文档是安全的。不要新增批次 HTTP 路由、数据库表、对象存储复制或第二套格式解析器。

## 相关实现和文档

- `knowledge/backend/batch_ingest.py`
- `knowledge/backend/tests/test_batch_ingest.py`
- `knowledge/docs/文件夹批量导入内部规划.md`
- `docs/plan/Knowledge document_generation统一生命周期实施计划.md`
- `knowledge/docs/知识库组织关系可见性待确认设计.md`
