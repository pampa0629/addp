# Transfer 模块说明

平台数据库准备由根发布入口调用 Transfer。Backend、bounded Worker 和 continuous Worker 共享平台运行身份，任务配置决定来源和目标。同步位点、死信、租约和写后扫描按正式任务契约维护。

阅读导航：[支持矩阵与任务语义](docs/transfer-任务语义与同步模式.md#三当前支持矩阵) · [执行规则](#执行规则) · [数据库启动所有权](#数据库启动所有权) · [开发与验证](#开发与验证) · [后续能力](../docs/plan/transfer后续能力清单.md)

## 模块定位

Transfer 是 `sync` 任务的配置、planner、policy、字段映射、worker、checkpoint、日志、指标和写后 Meta 扫描 Owner。bounded 通过 PostgreSQL execution claim 运行，continuous 由独立 supervisor 管理。导入／导出是调用方动作语义，不是 Transfer task type。

读写复用 `common/engine`、`common/format`、`common/contentio` 与 `contentadapter`，不复制 reader／writer。任务、执行、CDC、DLQ、恢复和血缘的详细契约分别见[基本概念](docs/transfer-基本概念及配置说明.md)、[任务语义](docs/transfer-任务语义与同步模式.md)、[数据库架构](docs/数据库架构.md)和正式任务规范。

## 技术栈与端口

后端 Go/Gin/GORM，前端 Vue 3；数据库为 PostgreSQL `transfer` schema，依赖 System、Meta、PostgreSQL 和 MinIO/S3。首选端口变量是 `TRANSFER_BACKEND_PORT`、`TRANSFER_FE_PORT`，实际监听以 `.dev-state/ports.env` 和标准启动输出为准。公开 HTTPS、根 Nginx、容器端口和模块单独部署映射见[端口规范](../docs/spec/addp端口分配.md)与[环境变量参考](../docs/spec/configuration/环境变量参考.md)，不能由首选端口推断。

## 重要目录

```text
transfer/
├── authorization/permissions.yaml       # Permission Manifest 唯一事实源
├── backend/cmd/                         # server、bounded worker、continuous worker
├── backend/internal/{api,planner,executor,service,worker,continuous,capture,repository}
├── docs/                                # 正式配置、任务语义、数据库和表说明
└── frontend/src/{router,views,components,api,utils}
```

`common/engine`、`common/format` 和 `common/contentio` 是共享实现入口。旧 `pkg/pipeline`、`pkg/plugin_loader` 不作为新能力入口。

## 核心 API

路由前缀为 `/api/v1/transfer`。

- `GET /ping`、`GET /capabilities` 只反映连通和能力矩阵，不证明授权或真实读写。
- 用户任务定义统一使用 `/task-definitions`，TaskProvider 使用独立 `/task-provider/` 与机器权限。`task_type` 固定为 `sync`，不兼容旧任务类型。
- `POST /task-config-drafts` 只编译候选配置；`POST /task-config-checks` 是纯只读预检，必须先授权，再读取 System 引擎事实和 Meta 快照，不能访问业务行、保存任务或执行。
- `POST /executions` 与结果读取是模块一次性执行入口，使用独立 Service 身份和安全 DTO，不套用用户专业读取或 TaskProvider 权限。
- 用户专业列表、统计、详情、事件和重试见[执行记录 API](docs/tables/task_executions表.md#用户专业读取与重试)。当前不提供 execution 级真实 cancel/stop，`TaskProvider` 保持 `supports_cancel=false`。
- CDC schema change、DLQ、cleanup、production receipt、execution-read-scope 和 continuous policy 分别沿[数据库架构](docs/数据库架构.md)、[执行监控](../docs/spec/tasks/执行监控.md)、[Cleanup 规范](../docs/spec/addp-cleanup体系规范.md)、[初始使用权契约](../docs/spec/addp授权上下文规范.md)和[执行与模块策略](../docs/spec/configuration/执行与模块策略.md)。

所有 API 都按当前 Tenant、User／Service 身份和精确 Permission 核验。路由登记、能力发现和预检不等于目标写入、Meta 完成或产品验收。

### 只读草稿构建

`POST /api/v1/transfer/task-config-drafts` 以已确认的资源引用、行粒度、目标和字段选择编译候选参数，结果必须继续经过正式预检和用户确认。

### 只读配置预检

`POST /api/v1/transfer/task-config-checks` 要求当前用户的 `transfer.task.create`、`meta.catalog.read`、`system.engine.read` 交集，委托使用唯一 Transfer audience。预检只返回三态报告、结构摘要、能力和未检查项，不保存任务、启动执行或调用业务查询。标准入口见[开发与验证](#开发与验证)。

### 角色专用导出选择

仅手动 bounded/snapshot/native table 及 PreparedQuery 消费 `config.source.protection_choices`。候选、检查、保存和执行分别核当前 User、来源、EA、角色资格和保护版本；选项失效返回保护选择冲突，不回落默认。定时、委托、continuous、增量和 encoded/record 来源不消费角色专用方式。T1/T3 不外推真实 Hosted，证据见[角色资格到期与导出拒绝](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#角色资格到期与导出拒绝证据)。

## 执行规则

### 一次性执行与来源隔离

任务定义、execution、attempt 和实际目标分开保存。每次执行冻结配置、来源、目标、用户和租约，未知来源、跨租户或授权失效立即拒绝。用户任务、模块 Runtime 和 TaskProvider 使用独立权限，不互相替代。

### 通用执行约束

Worker 只能消费冻结执行配置和 `lease_token`。外部输入先转为明确类型，权限、状态和并发条件在实际操作点复核。所有结果、诊断和来源投影都使用安全 DTO，不回显凭据、原始 payload 或私有路径。

#### 配置、Provider 与 API 维护

配置、format、raw copy、Provider、Swagger 和内容 I/O 只在[基本概念及配置说明](docs/transfer-基本概念及配置说明.md)、[插件接口规范](../docs/spec/addp引擎插件接口规范.md)和[Swagger 指南](../docs/spec/addp-Swagger集成指南.md)维护。Transfer 不按具体引擎复制 reader／writer，不保留旧字段兼容分支。

#### bounded 读写与恢复

`replace`／`append` 是 policy，删除和写入由 Common Provider 提供。snapshot checkpoint 只作观测，replace retry 从头执行，append 不自动 retry。watermark 在一致快照中冻结上界，成功提交后才推进状态；租约过期、fencing 失败和未知恢复条件均拒绝，恢复分级见[恢复契约](docs/transfer-基本概念及配置说明.md#恢复分级)。

#### 成果事实与初始授权

成功提交后才记录成果事实和首次授权来源。Transfer 不自报 Grant、角色或保留状态，只生成受保护的 production receipt。首次扫描、System 签发和后续读取分别验收，见[初始使用权契约](../docs/spec/addp授权上下文规范.md#558-任务产出数据与初始使用权)。

#### 单次目标覆盖与稳定输出

目标覆盖只作用于当前 execution，稳定输出为 `execution_id + target_locator + row_count`。Worker 不持有 Model Permission，不从任务 ID、空字段或物理字段拼 locator。结果沿 TaskProvider 标准响应，用户详情沿 Transfer DTO。

#### continuous 运行、提交与观测

业务 Kafka 与数据库 CDC 共用 continuous worker。任务租约、heartbeat、fencing、partition position 与 bounded claim 分离。业务行与 ledger 同事务，旧 Worker 不得回写；exactly-once 只在各自契约范围内讨论。Monitor 只读安全投影，不直连 Kafka 或私表。

#### 业务 Kafka DLQ 与 replay

DLQ 按错误分类、payload 控制索引、skip ledger 和 Infra CAS 的固定顺序提交，失败不得推进 position。查询权限与 payload 安全分离。replay 使用独立 bounded execution 和目标，不改变主任务、lease、watermark 或 continuous circuit。

#### CDC 捕获与审批

Capture generation 与私有资源一对一登记。Pause 保留 connector 和窗口，Stop 不可逆且需确认源身份。schema change 审批、claim 接管、迟到结果、父执行互斥、显式 Resume 和清理沿[CDC 捕获与审批](../docs/spec/tasks/CDC审批与捕获生命周期.md)与[数据库架构](docs/数据库架构.md)执行。

#### 任务删除与物理清理

删除前必须取得所有 invocation 的实际停止证明。外部目标先登记并复核原授权，未知不重发。capture、DLQ、私有状态、任务定义和审计按各 Owner 的 Cleanup 规则收口，失败保留现场，不能以 lease 过期或 API 返回代替清理证明。

#### 写后扫描触发与范围

`auto_scan_metadata` 的触发时机、原生 targets、encoded ref_groups 和 CDC generation 范围只见[写后 Meta 扫描](docs/transfer-基本概念及配置说明.md#十一写后-meta-扫描)。首次扫描的 `submitted` 只表示持久受理，Meta 完成与授权签发另行核对，缺精确目标不得扩大到父范围或全引擎。

### 查询源与构建器

只读查询到 table 的 bounded 搬运使用 `QueryReadSessionProvider`，目标继续使用 table write session。MongoDB 路径展开、数组处理和关系合并在源端 MQL 完成；关系型过滤使用类型化命名参数。Console 只生成同一 `source.query`，不保存第二份 DSL 或私有执行路线。

### 字段血缘与导出保护

查询以 capability、完整 ReadSet 和 OutputLineage 为准。缺来源、保护、编译器身份或依赖摘要时拒绝，不按 SQL 文本猜执行模式。导出和查询共享授权，但数量上限、分页响应头、审计脱敏和结果投影分别沿正式规范执行。

### bounded 失败诊断

Provider 错误、查询结果未解析、保护拒绝和基础设施失败使用不同稳定码。不得用连接错误、空字段或错误文案猜保护失败，不能读取 `error_msg` 回显。失败清理、旧结果丢弃和日志范围沿测试专题。

### 生产来源与写后扫描

生产执行来源由当前 User／Service、父 execution、lease 和实际 outputs 共同证明，自动恢复不复制授权。首次 PG 产出扫描区分 `basic_execution_id`、`metadata_scan.execution_id` 和 `submitted` 状态。审批补扫保存 request claim 与审批主体，不把来源事实当数据访问权。

### Cleanup 执行边界

Cleanup 由 Common 持久 Runner 驱动，先登记精确外部目标，再核原用户和停止证明。closed Tenant、无可信来源、未知外部效果或运行中的 bounded execution 阻断清理。`make test-module MODULE=transfer GO_ONLY=1` 与 `make test-transfer-postgres` 只证明本地 Owner 原子性和 fencing，不替代真实 Kafka／CDC 或 Hosted 清理。

## 前端公开路由

创建、编辑、详情和执行页使用对象身份 URL。Copilot 只生成草稿，不创建或启动任务；最终保存由 Transfer 正式 API 独立校验。创建成功后的落点按当前用户是否拥有 `transfer.task.read` 分支处理，启动失败不撤销已创建对象。任务 pause/stop 与 execution cancel 分开。路由、push／replace、Console／standalone 和失败边界统一见[前端路由与可恢复状态规范](../docs/spec/addp前端路由与可恢复状态规范.md)及[创建落点证据](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#创建落点与历史栈验证)。

## 数据库启动所有权

Transfer schema 只由 Backend 迁移。Worker 只读校验公共和模块 schema，版本缺失或不匹配时拒绝领取。bounded／continuous 副本、PID、工作区归属、启动补缺和停止顺序沿[开发服务生命周期规范](../docs/spec/addp开发服务生命周期与构建身份规范.md#metatransfer-与-quality-worker-启动单元)。副本门禁通过不代表真实竞争或 HA 已验收。

## 开发与验证

### 当前启动与测试入口

开发启动、端口、就绪和日志见 [README](README.md#启动与验证)。测试不要求重启开发服务。按影响选择以下入口，不能把本地或 CI 结果外推为 T4：

- `make test-module MODULE=transfer GO_ONLY=1`
- `make test-transfer-postgres`
- `make test-transfer-frontend`
- 已登记的 `make test-transfer-online-runner`
- Oracle CDC 仍需专门入口，普通门禁跳过不计通过。

真实 T4 使用独占身份、环境和清理回执，遵循[T4 Online 规范](../docs/spec/testing/T4-Online验收规范.md)。固定版本证据仅适用于记录的源码和运行尝试。

### 专项约束与分版本证据

现行规则由正式规范维护，历史证据只保留实际结果、首败、清理和未覆盖项。以下入口保持旧锚点，详细记录见[Transfer 执行与扫描验收](../docs/spec/testing/evidence/Transfer执行与扫描验收.md)：

- <a id="cdc-任务源端指标个人环境联验2026-11-12"></a>[CDC 任务源端指标](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#cdc-任务源端指标个人环境联验2026-11-12)
- <a id="continuous-过程事件与浏览器验收"></a>[continuous 过程事件与浏览器](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#continuous-过程事件与浏览器验收)
- <a id="专业执行读取与响应收敛"></a>[专业执行读取与响应](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#专业执行读取与响应收敛)
- <a id="sql-etl-与-bounded-写后扫描"></a>[SQL ETL 与 bounded 写后扫描](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#sql-etl-与-bounded-写后扫描)
- <a id="bounded-失败诊断与配置预检"></a>[bounded 失败诊断与配置预检](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#bounded-失败诊断与配置预检)
- <a id="角色资格到期与导出拒绝证据"></a>[角色资格到期与导出拒绝](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#角色资格到期与导出拒绝证据)
- <a id="continuous-精确扫描与审批归属"></a>[continuous 精确扫描与审批归属](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#continuous-精确扫描与审批归属)
- <a id="bounded-定时授权验收"></a>[bounded 定时授权](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#bounded-定时授权验收)
- <a id="创建落点与历史栈验证"></a>[创建落点与历史栈](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#创建落点与历史栈验证)
- <a id="日常-console-路由复验2026-11-02"></a>[日常 Console 路由复验](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#日常-console-路由复验2026-11-02)
- <a id="创建提示文案修正与证据2026-11-02"></a>[创建提示文案修正与证据](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#创建提示文案修正与证据2026-11-02)
- <a id="编辑保真修复与定向-ci2026-11-04-补录"></a>[编辑保真修复与定向 CI](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#编辑保真修复与定向-ci2026-11-04-补录)
- <a id="task55-后续本机现场验收2026-11-04"></a>[Task55 后续本机现场验收](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#task55-后续本机现场验收2026-11-04)

## 相关文档

- [快速开始](docs/快速开始.md) · [前端开发与集成](frontend/README.md) · [模块启动与标准验证](README.md#启动与验证)
- [数据库架构](docs/数据库架构.md) · [基本概念及配置](docs/transfer-基本概念及配置说明.md) · [任务语义](docs/transfer-任务语义与同步模式.md)
- [table Transfer](docs/transfer-基本概念及配置说明.md#三table-transfer-支持范围) · [format 声明](docs/transfer-基本概念及配置说明.md#format-声明与来源) · [raw copy](docs/transfer-基本概念及配置说明.md#四raw-copy-支持范围) · [Continuous/Kafka](docs/transfer-基本概念及配置说明.md#八continuouskafka-v1-契约与当前实现边界) · [数据库 CDC](docs/transfer-基本概念及配置说明.md#九数据库-cdc-v1-已冻结边界) · [Checkpoint](docs/transfer-基本概念及配置说明.md#恢复分级)
- [TaskProvider](docs/tables/tasks表.md#taskprovider-机器发现与执行) · [执行记录](docs/tables/task_executions表.md#用户专业读取与重试) · [后续能力清单](../docs/plan/transfer后续能力清单.md)
