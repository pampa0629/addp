# Transfer 模块说明

平台数据库准备由根发布入口调用 Transfer。Backend、有界和持续 Worker 使用同一平台运行身份，核验模块与 Common 版本。采集源和写入目标仍由任务配置选择。同步位点、死信与租约的所属范围保持一致。

阅读导航：[当前支持矩阵与任务语义](docs/transfer-任务语义与同步模式.md#三当前支持矩阵)、[后续能力清单](../docs/plan/transfer后续能力清单.md)、[执行规则](#执行规则)、[正式契约导航](README.md#正式契约)、[数据库与 Worker 启动](#数据库启动所有权)、[开发与验证](#开发与验证)。

## 模块定位

Transfer 是 ADDP 的数据传输中枢，统一负责 `sync` 任务的配置、planner、policy、字段映射／转换编排、worker、checkpoint、日志、指标和写后 Meta 扫描触发。bounded execution 由独立 `transfer-bounded-worker` 通过 PostgreSQL execution claim 承担；continuous execution 由独立 `transfer-continuous-worker`/supervisor 承担。

导入 / 导出是 Manager、Develop 等调用方的用户动作语义，不是 Transfer 的 `task_type`。可复用任务定义与一次性执行的区分统一见[任务与执行记录](docs/transfer-基本概念及配置说明.md#12-执行记录)；调用身份与来源隔离见[一次性执行与来源隔离](#一次性执行与来源隔离)。

具体读写复用 `common/engine`、`common/format`、`common/contentio` 和 `common/engine/contentadapter`；职责分工统一见[任务语义](docs/transfer-任务语义与同步模式.md#一模块定位)与[内容 I/O 归属](../docs/spec/addp内容IO抽象规范.md#命名和位置)。native table、encoded single/multi/whole 的入口组合见[table 主链路](README.md#已稳定的-table-transfer-主链路)，planner 与扩展约束见[配置、Provider 与 API 维护](#配置provider-与-api-维护)。

查询执行、构建器及保护约束见[查询源与构建器](#查询源与构建器)和[字段血缘与导出保护](#字段血缘与导出保护)。能力概览不代表当前版本运行通过；标准门禁、固定版本证据与未覆盖项见[开发与验证](#开发与验证)。

## 技术栈与端口

- 后端：Go + Gin + GORM，开发首选端口变量为 `TRANSFER_BACKEND_PORT`。
- 前端：Vue 3 + Element Plus，开发首选端口变量为 `TRANSFER_FE_PORT`。
- 数据库：PostgreSQL `transfer` schema。
- 依赖：System、Meta、PostgreSQL、MinIO/S3。

开发首选值及分配规则统一见[端口规范](../docs/spec/addp端口分配.md#端口分配)；实际监听端口以标准启动输出和 `.dev-state/ports.env` 为准，不从首选值推断。标准启动与就绪检查见[README](README.md#开发启动与就绪检查)。

容器内部端口、根 Compose 的统一 Nginx 入口与模块单独部署的宿主机映射见[部署端口规则](../docs/spec/addp端口分配.md#前端-docker-端口规则)；公开 origin 与 HTTPS／上级反向代理配置见[公开地址配置](../docs/spec/configuration/环境变量参考.md#根目录-env)，不能从开发端口或监听范围推断公开地址。端口监听及就绪响应不证明公开 HTTPS、认证、Worker 源读／目标写链路通过；实际验收范围见[开发与验证](#开发与验证)。

## 重要目录

```text
transfer/
├── authorization/
│   └── permissions.yaml       # Transfer Permission Manifest，发布期聚合事实源
├── backend/
│   ├── cmd/server/main.go     # Backend API、owner scheduler 与 CDC 捕获控制面
│   ├── cmd/worker/main.go     # 独立 bounded worker；PostgreSQL execution claim
│   ├── cmd/continuous-worker/main.go # 独立 continuous worker/supervisor
│   ├── internal/api/          # 任务定义、执行、TaskProvider、capabilities 与只读预检
│   ├── internal/planner/      # source/target endpoint -> table transfer plan
│   ├── internal/executor/     # 基于 common engine/format/contentio 的 table transfer executor
│   ├── internal/service/      # task、execution、system engine resolver、Meta scan 触发
│   ├── internal/worker/       # bounded runner 与 owner scheduler 实现；由各自进程装配
│   ├── internal/continuous/   # continuous supervisor、数据应用与 bounded replay
│   ├── internal/capture/      # CDC capture supervisor、Connect 与源端资源控制
│   ├── internal/repository/   # 私有状态、租约、Capture/DLQ 与启动 schema 持久化辅助
│   └── pkg/vfs/               # 底层虚拟文件辅助能力，非新 transfer reader/writer 主入口
├── docs/
│   ├── design.md             # 架构说明
│   ├── 快速开始.md           # 操作入口
│   ├── 数据库架构.md
│   ├── transfer-基本概念及配置说明.md
│   ├── transfer-任务语义与同步模式.md
│   └── tables/
└── frontend/src/
    ├── router/index.js       # 公开路由、权限落点与页面守卫
    ├── views/                # TaskList、TaskWizard/、TaskDetail、ExecutionDetail
    ├── components/
    ├── api/
    └── utils/moduleNavigation.js # 模块公开导航
```

## 核心 API

Agent `transfer.task.create` 使用精确 `audience=transfer`／同名 Scope 与当前 Tenant 创建权限，只保存禁用、无调度和无自动扫描的 bounded snapshot native table 任务，初始持久字段为 `status=idle, desired_state=stopped`，其中 bounded 任务不消费 `desired_state`。Owner 再次校验，不继承运行授权、不创建 execution 或读写业务数据；该创建委托不得用于其他路由，也不增加角色权限。创建限制、不确定结果处理、Ontology 平台定义及资源 Owner 分工统一见[Transfer Tool 契约](../docs/spec/addp智能体Tool开放规范.md#47-平台-transfer-语义与创建)，不在 Transfer 保存第二份平台定义。

`transfer.task.start` 的独立委托只进入原 start 路由，要求当前 Tenant 的 execute/read 权限交集；首次只保存 `transfer.run_approvals` 中的一次性审批，不创建 execution。用户在 Agent 卡片手动确认，浏览器直接以本人身份调用 Transfer 决定接口；Delegated／Service 不能代批。审批绑定用户、Membership、授权版本、AgentRun 和全部任务执行输入，配置变化拒绝；同一 task lock／事务消费批准并关联唯一执行，拒绝／过期／失败均不自动重试。首期只运行无调度、未启用、无自动扫描的 bounded/snapshot/native table，replace/append，不借用特殊角色保护方式；既有 System／Worker 的实际授权与 Security 校验保持。读取使用精确 `transfer.execution.get` 及原专业执行接口的受限投影，不能从受理推导完成，详见[运行契约](../docs/spec/addp智能体Tool开放规范.md#48-transfer-运行审批与执行读取)。

运行审批的验证复用 `make test-module MODULE=transfer GO_ONLY=1` 与 `make test-transfer-postgres`；后者同次登记真实 PG 并发消费、唯一 pending 执行和发起人关联，不启动 Worker 或访问个人 Business 数据。若本门禁中断留下本轮夹具，可在同一标准入口显式传入 `ADDP_TRANSFER_TEST_RECOVER_EXECUTION=<确切 UUID>`；只恢复 `run_approval_<UUID>` 命名空间、无存活任务、无 attempt／租约／EA／过程事件且零读写的 orphan pending 执行，其他资源一律拒绝，不按时间或模糊前缀批量删除。

Transfer Permission 的精确目录与状态只由本模块 [Manifest](authorization/permissions.yaml) 声明；owner 归属、构建／发布期聚合及向前迁移统一见[权限与角色发布规范](../docs/spec/addp权限与角色发布规范.md#二唯一事实源)和[发布期聚合](../docs/spec/addp权限与角色发布规范.md#九发布期聚合)，不在服务启动时动态注册。

用户任务管理、模块 Runtime 一次性执行与 Orchestrator TaskProvider 使用独立权限，不能互相替代；后两类专用权限均不可委派，TaskProvider 仍由固定 `addp-orchestrator` Service Client Guard 收窄，具体入口与权限见下方分类导航。`transfer.task.cancel` 当前在 Manifest 中为 `disabled`，不代表真实取消能力；execution 取消与任务 pause/stop 的区别见用户专业执行说明。

路由前缀：`/api/v1/transfer`。

- 公共连通：`GET /ping`。
- 资源选择与资源树：引擎列表、对象存储目录及其他资源树统一使用 Meta engine / resource-tree / item API；Transfer 不保留私有引擎列表、数据源树、节点 children、表 metadata 或 object-storage 浏览代理接口。
- 能力发现：`GET /capabilities`，仅返回格式与同步能力矩阵；目录读取与动作权限另行核验，见[资源选择与页面入口](docs/transfer-基本概念及配置说明.md#资源选择与页面入口)。
- TaskProvider 标准任务：独立 `/task-provider/` 端点与专用机器权限见[任务表 API](docs/tables/tasks表.md#taskprovider-机器发现与执行)；`task_type` 固定为 `sync`，不接受用户任务权限。
- 用户任务定义：统一使用 `/task-definitions`，各动作与精确权限见[任务表 API](docs/tables/tasks表.md#用户任务定义与控制)。bounded pause/resume 只控制 owner schedule，不中断 active execution；continuous 的暂停、恢复和停止见[执行与恢复边界](docs/tables/tasks表.md#执行恢复与验收边界)。
- 只读配置预检与角色保护选择：`POST /task-config-checks` 见[只读配置预检](#只读配置预检)；候选与选择检查见[角色专用导出选择](#角色专用导出选择)，两类入口的权限与读取范围分别核验。
- 字段定义推荐：`POST /field-definition-recommendations` 要求当前 Tenant 的 `transfer.task.create`；Transfer 用当前租户的服务身份读取目标引擎的单项运行时描述，依据可用状态和 `limits.table_write.decimal` 判定目标能力。Transfer 按当前租户核对 Meta 已扫描的源表条目 ID、名称和完整目录路径，保留 Security 源保护检查。源引擎也只取脱敏描述。打开读取会话前，Transfer 向 System 专用连接接口提交原用户凭据、正式表路径和源引擎修订号；System 核验机器身份、同租户用户、源表读权及版本后才下发连接。交付推荐前，Transfer 再以原用户凭据核验同表的有效 `read` Grant。仅元数据可见不足以读取原值；期间撤权或过期时丢弃统计。两次核验均通过才交付按所选源 decimal 字段实际值计算的推荐，不属于仅使用 Meta 快照的配置预检。定义与确认规则见[field_mapping 配置](docs/transfer-基本概念及配置说明.md#五field_mapping-transform)。
- 数据库 CDC 结构变更：`GET /task-definitions/:id/schema-change` 查询当前请求，`POST /task-definitions/:id/schema-change/approve` 人工审批 additive migration；审批、显式恢复与失败边界见[审批与恢复](docs/数据库架构.md#审批与显式恢复)和[补扫 claim](docs/数据库架构.md#审批补扫-claim-与失败边界)。
- 业务 Kafka DLQ 只读管理：`GET /task-definitions/:id/dead-letters`、`GET /task-definitions/:id/dead-letters/:identity`。`transfer.task.read` 下的来源隔离与 payload 安全见[公开查询专题](docs/数据库架构.md#dlq-公开查询与来源隔离)，后台可用性治理、失败语义及验收边界见[availability 专题](docs/数据库架构.md#availability-失败与验收边界)。
- 字段映射随任务定义写入 `config.transforms[type=field_mapping]`，配置见[field_mapping 专题](docs/transfer-基本概念及配置说明.md#五field_mapping-transform)；当前路由不挂载独立 mappings 或 `/transforms` API。
- 用户专业执行：列表、统计、详情、进度、事件与重试统一见[用户专业读取与重试](docs/tables/task_executions表.md#用户专业读取与重试)，读取与重试使用各自权限。当前不提供 execution 级 cancel/stop API，不将任务 pause/stop 当作 bounded execution 的真实取消，TaskProvider 保持 `supports_cancel=false`。
- 模块一次性执行：`POST /executions` 与 `GET /executions/:execution_id/result` 的 Service 身份、独立创建／读取权限、来源隔离及安全 DTO 见[模块一次性执行与来源隔离](docs/tables/task_executions表.md#模块一次性执行与来源隔离)，不套用用户专业读取或 TaskProvider 权限。
- 执行读取范围：`GET /execution-read-scope` 仅供第一方 Tenant User 同步取得 Owner 范围，规则见[通用执行读取与过程事件](../docs/spec/tasks/执行监控.md#通用执行读取与过程事件)，不授予数据访问或子执行的额外读取权。
- Cleanup 专业结果：`GET /cleanup-executions/:execution_id/result` 要求第一方 unrestricted Tenant User、`transfer.cleanup_result.read` 与 `system.cleanup.read`，并核验本人子执行归属；安全投影与失败边界沿[Cleanup 规范](../docs/spec/addp-cleanup体系规范.md)。
- 产出回执：`GET /runtime/executions/:execution_id/production-receipt` 仅供当前 Tenant 的 `addp-system`、`addp-meta` Service 使用 `transfer.production_receipt.read`；证据范围、失败与保护边界见[初始使用权契约](../docs/spec/addp授权上下文规范.md#558-任务产出数据与初始使用权)。回执不是 Grant，也不扩大用户详情或 TaskProvider 输出。
- 平台运行策略：`GET`／`PUT /settings/continuous-policy` 在 Platform Context 下分别要求 `transfer.configuration.read`／`transfer.configuration.update`；字段归属与生效范围见[连续任务策略](../docs/spec/configuration/执行与模块策略.md#transfer-continuous-运行观测配置)，不作为 Tenant task config。

页面创建助手与统一 Monitor 入口见[前端公开路由](#前端公开路由)。路由登记、能力发现和读取范围不代表真实授权或执行通过；标准入口、固定版本证据及未覆盖项统一见[开发与验证](#开发与验证)。

### 只读草稿构建

`POST /api/v1/transfer/task-config-drafts` 将已确认的资源引用、行粒度、目标和字段选择编译为完整候选参数。范围、四项权限与纯元数据读取边界见 [正式契约](docs/transfer-基本概念及配置说明.md#只读草稿构建)。同一入口由 `transfer.task.draft.build` 开放给内置 Agent 与外部智能体，返回参数仍须走正式预检和后续确认。

### 只读配置预检

`POST /api/v1/transfer/task-config-checks` 接收完整创建请求，要求当前租户用户的 `transfer.task.create`、`meta.catalog.read`、`system.engine.read` 三项权限交集；委托使用唯一 `transfer` audience 和精确 `transfer.task.config.check` Scope。共用输入 Schema 与委托校验见 [Tool 契约](../docs/spec/addp智能体Tool开放规范.md#34-当前-tool-集合)。

配置契约直达：[请求、权限与读取范围](docs/transfer-基本概念及配置说明.md#预检请求权限与读取范围) · [报告与三态结果](docs/transfer-基本概念及配置说明.md#报告与三态结果) · [快照覆盖与未检查项](docs/transfer-基本概念及配置说明.md#快照覆盖与未检查项) · [目标能力与写入策略](docs/transfer-基本概念及配置说明.md#目标能力与写入策略) · [摘要绑定与输出保护](docs/transfer-基本概念及配置说明.md#摘要绑定与输出保护) · [Agent Tool 与创建复核](docs/transfer-基本概念及配置说明.md#agent-tool-与创建复核)。

Transfer 先授权，再用 Tenant Service 读取 System 引擎事实及 Meta 已落库快照；不得调用业务行、查询执行／描述、实时 Catalog Facts、Prepare、任务保存或执行。

T1 覆盖授权隔离、零任务副作用、完整配置／结构摘要及缺失／采样／依赖错误；已有 `make test-transfer-postgres` 覆盖非法数组在 replace 删除前拒绝。

标准入口与实际验收边界见[开发与验证](#开发与验证)。

### 角色专用导出选择

正式契约：[默认方式与角色可选方式](../docs/spec/addp数据安全与隐私保护实现规范.md#711-默认方式与角色可选方式)、[执行发起人的当前角色核验](../docs/spec/addp授权上下文规范.md#执行发起人的当前角色核验)、[Transfer export 动作](../docs/spec/addp数据安全与隐私保护实现规范.md#104-transfer-export-动作)。

当前第一方登录用户可在任务配置中一次选择并保存 `config.source.protection_choices`，空选择采用导出默认保护。复用共享 FieldMaskingChoices 与 Common 选项解析，候选与检查分别为 `GET /source-protection-options?source_locator=...` 和 `POST /source-protection-checks`，均按当前账号核验、沿用 transfer.task.execute，不接受用户／角色选择器。来源保护只读取 System Runtime Descriptor，不为判断字段保护获取连接凭据。

首期只开放手动 bounded/snapshot/native table 及其 PreparedQuery 来源；保存及名称更新重新校验，切换来源／模式不丢弃旧选择，定时、委托、编排、continuous、增量与 encoded/record 来源不消费特殊方式。启动和手动重试在同步用户请求内签发 audience=transfer 的本次执行授权，要求现有 system.execution_authorization.create、transfer.task.execute 和实际源读／目标写效果资格；不增加角色或权限。缺执行权限返回权限拒绝，角色／选项失效返回保护选择冲突，两者不混淆。

Worker 按实际 EA／execution／attempt／lease 逐批读取 System 当前角色，以该用户 EA 获取源和目标引擎访问，在字段映射与 Writer 前应用 export 保护。选项、资格或来源失效明确拒绝，不回落默认。Develop 全量导出使用独立 export 选择与共享会话精确摘要核验来源，再绑定签发的真实用户执行授权；默认导出仅保留已有观察来源，不自动提升为执行权限。原值授权、应用凭据和角色变更不在本轮范围。T1、真实 PostgreSQL 和前端门禁见[Security 2026-10-23 接入验证](../security/CLAUDE.md#transfer-角色选择与-develop-全量导出接入2026-10-23)；真实账号全链路 T4 需单独验收，不能由上述门禁推定。

分版本验证记录见[角色资格到期与导出拒绝证据](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#角色资格到期与导出拒绝证据)。

2026-11-13候选归属核查：现有Step4请求序号已隔离来源切换、手动刷新、折叠以及不支持的来源／模式；旧成功、错误和finally不覆盖当前字段、提示或loading。新增[9项实际Vue调度单元](frontend/tests/maskingCandidateOwnership.test.mjs)及[中英文6项受控页面回归](frontend/e2e/masking-candidates.spec.js)，确认切换后旧选择保留为不可用项，只有主动移除才清除，不静默恢复默认。未改产品代码、角色、权限或后台执行。`make test-transfer-frontend`实际139项单元、75项浏览器及构建通过；`make test-frontend-ci-registration`27项／21个前端登记通过。四组仅在临时目录移除成功／错误／finally／折叠失效保护的变异均被单元拒绝，原产品9项全过，不能称为修复红绿。证据索引`/tmp/p145-transfer-candidates-independent/verification.json`，仅T0/T1/T3，不新增真实HTTP或Hosted结论。

## 执行规则

执行导航：[一次性执行与来源隔离](#一次性执行与来源隔离)、[通用执行约束](#通用执行约束)、[查询源与构建器](#查询源与构建器)、[字段血缘与导出保护](#字段血缘与导出保护)、[bounded 失败诊断](#bounded-失败诊断)、[生产来源与写后扫描](#生产来源与写后扫描)、[Cleanup 执行边界](#cleanup-执行边界)。

公共验收导读：[开发与验证](#开发与验证)维护标准门禁、固定源码版本、失败与修复结论及未覆盖项；以下各节保留对应能力、权限与失败场景的独有验收边界，不以契约、入队或局部检查推定真实链路通过。

### 一次性执行与来源隔离

- 一次性执行入口只允许已认证且具备不可委派 `transfer.execution.create` Permission 的模块 Service Client 调用，execution 的 `source` 必须由 `addp-<module>` Client ID 推导，调用方请求不得自报 `source_module`。同一模块使用不可委派 `transfer.execution.read` 回查自己创建的 execution，Transfer 必须再次按 Client ID 校验 `source`，不能借此读取其他模块或用户任务 execution。入口接受强类型 source / target / fields 契约，并在 Transfer 内转换为唯一 planner 配置；查询调用方必须把已解析的全部关系输入按稳定顺序写入 `source.query.inputs[]`。Transfer 不自行解析 SQL/MQL 反推资源，但必须使用同一 `PreparedQuery` 的 Provider `ReadSet` 验证调用方声明；未声明 `inputs` 的 Console 单源查询必须精确只读取所选 source leaf。通过验证的输入才能写入血缘。调用方不得创建临时 Transfer task，也不得保存 Transfer task ID。bounded worker 必须同时执行有任务定义和无任务定义的 `sync` execution，并只在 `source_task_id` 存在时更新任务摘要。

- 服务代发导出必须按已认证 Client ID 推导 Manager／Develop owner，再从 System 活动模块注册信息解析 Backend 地址，使用 Transfer tenant Service Token 核验导出会话、预绑定 execution UUID、完整请求摘要和待执行状态。核验得到的用户只写入 `triggered_by`，不能写入执行授权 actor 字段。请求不接受自报用户或回调地址；无来源的机器执行不声明人类发起用户，不能为旧记录猜测归属。

Develop 完整当次工作流表格也走同一导出会话和 bounded `sync`：私有 `workflow_result` 只允许已认证 Develop 的精确一次性会话，普通任务定义拒绝该字段。JSON 交接输入按摘要和原截止读取，复用原 TableReader / CSV Writer；记录全部来源的 export 保护，任一受管来源拒绝整表。Worker 结束删除交接输入，下载由 Develop 逐次核验原用户与原明细期限；细则见[专业表格受控导出](../docs/spec/workflow/Develop资源与执行.md#工作流专业表格受控导出)。

### 通用执行约束

主题导航：[配置、Provider 与 API 维护](#配置provider-与-api-维护)、[bounded 读写与恢复](#bounded-读写与恢复)、[成果事实与初始授权](#成果事实与初始授权)、[单次目标覆盖与稳定输出](#单次目标覆盖与稳定输出)、[continuous 运行、提交与观测](#continuous-运行提交与观测)、[业务 Kafka DLQ 与 replay](#业务-kafka-dlq-与-replay)、[CDC 捕获与审批](#cdc-捕获与审批)、[任务删除与物理清理](#任务删除与物理清理)、[写后扫描触发与范围](#写后扫描触发与范围)。

#### 配置、Provider 与 API 维护

- 配置字段与 endpoint 结构沿[任务 Config JSON](docs/transfer-基本概念及配置说明.md#二任务-config-json)；格式来源、目标声明与省略规则分别沿[format 声明与来源](docs/transfer-基本概念及配置说明.md#format-声明与来源)、[raw copy 目标继承与一致性](docs/transfer-基本概念及配置说明.md#raw-copy-目标继承与一致性)，不在模块规则中重复维护。旧字段出现即拒绝，不做兼容转换。任务类型固定为 `sync`，不得新增或兼容 `import`、`export`、`transfer` 等旧任务类型，定义见[传输任务](docs/transfer-基本概念及配置说明.md#11-传输任务)。
- table transfer 统一走 `internal/planner` + `internal/executor`，按 data type / representation / layout 分叉，不按具体引擎组合分叉。encoded 读写的 engine／format 接入与 multi refs 组合统一见[Provider 消费规则](../docs/spec/addp引擎插件接口规范.md#五上层消费规则)和[内容 I/O 调用链](../docs/spec/addp内容IO抽象规范.md#调用链)，不在 Transfer 中新增私有 reader / writer。新增 table 能力应优先补 `common/engine` 或 `common/format`；旧 `pkg/pipeline`、`pkg/plugin_loader` 不作为新功能入口。
- FileGDB/PGeo 等 container table 源只接受通用 `source.options.child_name`；planner 必须从 Meta `type_info.container.children` 校验 child 并解析 `native.table`，任务配置不得直接保存 `layer` 或 `child_table` 等 provider 私有入口。布局与运行时入口见[读取布局与入口](docs/transfer-基本概念及配置说明.md#读取布局与入口)。
- API 契约同步沿[API 实施要求](../docs/spec/api/文档与实施.md#新接口开发)与[Swagger 强制同步要求](../docs/spec/addp-Swagger集成指南.md#强制同步要求)；Transfer 从仓库根目录执行 `bash scripts/swagger/gen-swagger.sh transfer` 和 `bash scripts/swagger/check-route-coverage.sh transfer`。生成或覆盖检查失败均须阻断；生成成功不等于覆盖完整，覆盖通过不代替权限与真实读写验收。

#### bounded 读写与恢复

- `replace` / `append` 是 Transfer policy，删除由 `common/engine` 的 `ResourceDeleteProvider` 提供；策略及能力要求见[写入策略](docs/transfer-基本概念及配置说明.md#六写入策略)与[目标能力](docs/transfer-基本概念及配置说明.md#目标能力与写入策略)。
- native target 在删除／准备前消费可选 `TableWriteDefinitionChecker`，拒绝已知不支持的声明；Provider 覆盖、空间与原生 array 限制统一见[StoreProvider 契约](../docs/spec/addp引擎插件接口规范.md#storeprovider)。无接口或实际值未知不能当作通过，逐值编码、授权／Security 和实时结构检查仍须执行，见[运行期定义检查](docs/transfer-基本概念及配置说明.md#运行期定义检查)。PostgreSQL 数组源在 replace 删除前拒绝及原目标 OID／哨兵保留由 `make test-transfer-postgres` 覆盖，不证明 replace 全流程原子回滚。
- snapshot checkpoint 仅作观测，失败 `replace` retry 创建新 execution 从头执行，`append` 拒绝 retry；watermark 从 committed position 续读，不能称作 snapshot checkpoint resumable。恢复分级与独立验收沿[恢复契约](docs/transfer-基本概念及配置说明.md#恢复分级)，租约过期是否可安全恢复沿[公共领取与恢复契约](../docs/spec/tasks/执行记录与租约.md#bounded-execution-领取租约和恢复契约)。
- 大数据传输要优先考虑批大小、连续读取 / 写入 session、进度日志和 restartable retry。
- bounded Worker 不使用消息载荷；以 `common.task_executions` 中冻结的执行配置为唯一输入，并通过 `lease_token` 条件写入。
- watermark 只消费 `bounded_watermark_read`，在源一致性快照内冻结上界、按完整游标稳定排序；目标按幂等 `TableUpsertProvider` 能力选择，成功提交后才 CAS/fencing 推进主状态。单／复合游标、键与引擎／非空间限制及未覆盖项统一见[watermark 配置](docs/transfer-基本概念及配置说明.md#七watermark-bounded-incremental)和[执行语义](docs/transfer-任务语义与同步模式.md#42-watermark-incremental)，Transfer 不按源或目标引擎类型分叉。

#### 成果事实与初始授权

- `transfer-relational-sql-etl` Hosted 套件的 RustFS 订单场景使用独占 RustFS 与 PostgreSQL 夹具。独立预检 User 和执行 User 使用同一配置，核对预检期间目标表缺席、精确对象读取 Grant、一次 bounded/snapshot 执行及该执行的唯一 `task_production` Grant。核对 Manager 实读和独立 PostgreSQL 物理结果的 9 列、20 行与 33,880.00 元，撤销测试 Grant 后复查拒绝。确定性入口为 `make test-transfer-online-runner`，真实跨模块证据来自现有 Hosted 套件。

- PG bounded 在同 attempt／实际目标的成功提交中冻结同次读取会话的完整 ReadSet 与 Provider `created_and_committed`；来源未知为 null，新建未证明为 false，不从配置、行数或血缘补造。新建与提交证明、schema 运维前提及外部 DDL 原子性限制沿[Provider 契约](../docs/spec/addp引擎插件接口规范.md#storeprovider)。私有 `target_production` v3 使用封闭 JSON 字符串和唯一 owner codec，避免 JSONMap 浮点往返改变 Engine ID；不兼容或补填旧事实，不持久化原生 CreationWitness。
- Manager 私有 Shapefile 导入在同次读取中核对上传组成的 SHA-256，随实际成功提交冻结私有来源证明，供 System 按同一初始授权入口裁决。源文件仍由 Manager 私有持有。
- 成果资格、System／Meta 窄机器回执权限、签发事务与期限裁决、续办及限定 basic 补扫统一见[初始使用权契约](../docs/spec/addp授权上下文规范.md#558-任务产出数据与初始使用权)。Transfer 只在本次成功完成事务为具备 v3 首次新建提交证明及完整人类来源的首次 bounded 执行初始化 `initial_authorization`；不回填历史。Worker 注册有效时独立领取、锁外核清／续办，仅正式 pending 才补扫；有界退避、旧领取围栏和终态规则沿该契约，不重跑写入、不删除成果或延长 System 冻结期限。
- 通用 metadata／完成路径禁止自报保留的授权状态，HTTP 只投影 `status/code`，不泄露领取进度、Grant 引用或私有证据；普通详情／TaskProvider 不暴露产出证明。页面区分物理成功与授权状态，待办只读刷新；实际读取仍按 System Grant 与 Security 链裁决。完整链路与固定版本证据见[新成果初始授权验收](../docs/spec/testing/scenarios/授权与共享.md#新成果初始授权)，T1/T2 与前端门禁不代替真实产出→识别→签发→读取→撤销验收。

#### 单次目标覆盖与稳定输出

- bounded snapshot 的目标覆盖与 source 是直接表、SQL 或 MQL 正交；已存在默认目标、append 限制及仅覆盖本 execution 的配置沿[单次执行目标覆盖](docs/transfer-基本概念及配置说明.md#24-单次执行目标覆盖)。Worker 按通用 Engine capability 严格核验实际目标的字段名称、顺序与类型，只用 `TableWriteSessionProvider` append，不调用 delete、truncate、prepare 或 DDL；覆盖执行的 lease 过期不自动重试。Transfer 不保存 LogicalTable ID、不调用 Model API、不持有 Model Permission。
- bounded `sync` 的稳定输出 `execution_id + target_locator + row_count`、闭合输入与默认值沿[模块任务契约](../docs/spec/tasks/模块任务契约.md#跨模块任务边界)。`target_locator` 必须是本 execution 的实际目标；业务与 Infra 父 Locator 保持各自体系及解析器，下游不从私有配置、任务 ID 或物理字段拼接目标。
- 稳定输出唯一持久事实及顶层 `outputs` 投影沿[TaskProvider 标准响应](../docs/spec/tasks/TaskProvider接口.md#标准响应体)，统一复用 `common/taskprovider`；用户执行详情仍使用 Transfer DTO，不包装机器契约。身份、精确 Permission 与入口验收边界见[任务表 API](docs/tables/tasks表.md#五api)，契约声明或入队不等于真实目标写入与编排链路通过。

#### continuous 运行、提交与观测

- 业务 Kafka 与数据库 CDC 复用唯一 continuous worker 主循环，不新增 CDC consumer；来源／目标能力及捕获拓扑沿[支持矩阵](docs/transfer-任务语义与同步模式.md#三当前支持矩阵)、[业务 Kafka](docs/transfer-任务语义与同步模式.md#62-业务-kafka)和[数据库 CDC](docs/transfer-任务语义与同步模式.md#63-数据库-cdc)。source 消费 `ChangeStreamReaderProvider`，ChangeRecord 到 ChangeEvent 的解码及 ChangeApplyWriter 归 Transfer runtime。
- 业务 Kafka 注册为 System Engine，topic 使用 `type=topic` ResourceLocator；partition 只属于 runtime assignment/position/diagnostics。Infra Kafka 来自 ADDP 部署配置，不进入 System engines、资源树或用户任务 JSON。
- 目标必须消费声明原子、单调及所需 operations 的 `PartitionedTableChangeApplyProvider`，先在目标库原子提交业务行与 partition ledger，再以 runtime fencing token + state version 做 Infra CAS；普通 `TableUpsertProvider` 不足以阻止失效 worker 写回。各目标 ledger 归属与类型限制沿[CDC 契约](../docs/spec/tasks/Transfer数据库CDC.md#transfer-数据库-cdc-v1-契约postgresqlmysqloracle)，Oracle CDC partitioned apply 不与 bounded table write session 共享 ledger 语义。崩溃重放由目标 ledger 吸收，不宣称跨系统 exactly-once，见[交付保证](docs/transfer-任务语义与同步模式.md#61-交付保证)。
- continuous session 不进入 bounded claim 或 Asynq；单 task 的 owner lease／heartbeat／fencing 与 partition position 分离，见[运行时契约](docs/transfer-任务语义与同步模式.md#六continuous-运行时)。用户控制、新 execution、自动恢复及退避／circuit 审计沿[生命周期](docs/transfer-任务语义与同步模式.md#64-生命周期)。PostgreSQL/MySQL/Oracle 锁等待须响应 context 取消并回滚未完成业务写入及 ledger；Oracle `FOR UPDATE NOWAIT` 有界重试见[位置恢复与取消](docs/transfer-基本概念及配置说明.md#位置恢复与取消)。
- Transfer 沿同一 `ChangeStreamReader` 采集并判定分区诊断，计算与健康口径见[诊断与恢复窗口](docs/transfer-任务语义与同步模式.md#65-诊断与恢复窗口)。Monitor 只消费公共 execution 安全投影，不直连业务 Kafka 或 Transfer 私表；权限、来源隔离与字段裁剪沿[专业执行规范](../docs/spec/tasks/执行监控.md#transfer-专业执行读取与响应)。能力、状态或诊断展示不证明实际提交、恢复、停止或权限链路通过。

#### 业务 Kafka DLQ 与 replay

- DLQ 的确定性记录错误分类和 payload → 控制索引 → 目标 `skip` ledger → Infra CAS 顺序沿[错误准入](../docs/spec/tasks/Transfer-Kafka与DLQ.md#dlq-错误准入)与[提交顺序](../docs/spec/tasks/Transfer-Kafka与DLQ.md#dlq-提交顺序与崩溃恢复)，任一步失败不得推进后续 position。查询的 Tenant/task 权限与 payload 安全沿[公开查询与来源隔离](docs/数据库架构.md#dlq-公开查询与来源隔离)；索引读取权不授予原始 payload 访问权。
- availability 由 continuous worker 唯一低频 reconciler 管理，精确引用 CAS、瞬时故障保留状态及 payload 不留副本沿[availability 专题](docs/数据库架构.md#availability-失败与验收边界)；不进入 HTTP 链路或提交 Kafka offset。`payload_available=true` 不等于 replay 已验收，具体证据范围见该专题。
- replay 的唯一 API、显式 offset ranges、retention 复核与新 PostgreSQL 隔离目标沿[配置专题](docs/transfer-基本概念及配置说明.md#dlq-与-bounded-replay)。它从原业务 topic 读取，使用独立 bounded execution／apply identity，不动主状态、lease、水位或目标；失败不改变主任务或触发 continuous 恢复 circuit，见[独立执行契约](docs/transfer-任务语义与同步模式.md#五状态checkpoint-与-replay)及[Replay 契约](../docs/spec/tasks/Transfer-Kafka与DLQ.md#bounded-replay-执行与目标隔离)。查询、availability 与 replay 的验收分别认定。

#### CDC 捕获与审批

- `transfer.capture_resources` 保持 engine-neutral generation 主事实，provider 私有资源归对应一对一子表，不在 generic 主表恢复 provider 字段或使用伪资源占位；字段、ownership 与级联关系见[Capture 资源登记](docs/数据库架构.md#六cdc-capture-generation-与资源登记)，生成与清理身份沿[捕获资源所有权与登记](../docs/spec/tasks/Transfer数据库CDC.md#捕获资源所有权与登记)。任务只使用唯一 `DatabaseCDCTaskSpec`，provider 必须由 System Engine 解析，不能用配置形态推断；PostgreSQL/MySQL/Oracle 共用唯一 capture supervisor、continuous worker、API、capability 和 Console 路线。
- 任务级源端槽／WAL 与 Debezium 事件捕获延迟沿[PostgreSQL 任务源端指标](../docs/spec/tasks/Transfer数据库CDC.md#postgresql-任务源端指标)，消息缓冲沿[任务消息缓冲持续观测](../docs/spec/tasks/Transfer数据库CDC.md#任务消息缓冲持续观测)；三者由 Capture 后台维护当前 generation 的独立有效期，不从运行资源汇总推断。源 SQL、定向 Jolokia、安全 DTO 与 CAS 持久化复用 `make test-transfer-backend`、`make test-transfer-postgres`，部署端口／白名单沿 `make test-dev-lifecycle` 和 `make test-monitor-metrics-config`，Monitor／Console 页面沿各自 CDC 浏览器门禁；这些检查不替代应用部署后的真实任务采样。
- 数据库 CDC Pause 不停止 connector，风险观测沿[暂停与保留窗口](../docs/spec/tasks/Transfer数据库CDC.md#暂停与保留窗口)；Stop 不可逆，服务端确认、源身份核验与清理顺序沿[停止确认与清理顺序](../docs/spec/tasks/Transfer数据库CDC.md#停止确认与清理顺序)，永久终态和失败重试见[恢复资格与终态判定](../docs/spec/tasks/Transfer数据库CDC.md#恢复资格与终态判定)。业务数据与执行／审计保留、真实停止及清理证据统一见[保留对象与清理验收](../docs/spec/tasks/Transfer数据库CDC.md#保留对象与清理验收)，不以状态或请求成功替代验收。
- 数据库 CDC 固定使用 Debezium Connect 3.6.0.Final schemaless JSON，操作归一化、源类型与编码统一见[CDC 正式契约](../docs/spec/tasks/Transfer数据库CDC.md#transfer-数据库-cdc-v1-契约postgresqlmysqloracle)。Oracle Spatial 按冻结 XY/XYZ 维度使用 generation-owned WKB BLOB／GeoJSON CLOB，再由同一 adapter 输出 EWKB，内部载体不开放普通业务 LOB；详情见[Oracle CDC 配置](docs/transfer-基本概念及配置说明.md#oracle-cdc)。协议错误不推进 offset，schema drift 以 `schema_change_blocked` 阻塞，审批条件与显式恢复见[Schema drift 与审批恢复](docs/transfer-基本概念及配置说明.md#schema-drift-与审批恢复)。未支持项及增强规划见[当前限制](docs/transfer-基本概念及配置说明.md#cdc-未支持项与运行事实)与[后续能力清单](../docs/plan/transfer后续能力清单.md#三数据库-cdc)；源捕获维度不代表目标写入维度或真实验收通过，已有范围与缺口见[Oracle 验收边界](docs/transfer-基本概念及配置说明.md#oracle-既有验证与验收边界)和[专项入口说明](README.md#oracle-cdc-专项入口缺口)。
- 审批补扫使用 request 级持久化 claim，接管、迟到结果拒绝及 `TRANSFER_META_SCAN_CLAIM_TTL` 与 HTTP 超时约束统一见[CDC 契约](../docs/spec/tasks/Transfer数据库CDC.md#审批补扫-claim-接管与失败)和[数据库 claim 边界](docs/数据库架构.md#审批补扫-claim-与失败边界)。GET 始终只读；真实 Meta API 提交失败为终态 `failed`，不自动重试，也不回滚已应用变更。审批权限与显式 Resume 沿[审批与恢复](docs/数据库架构.md#审批与显式恢复)，提交／完成的区别及安全 DTO 沿[公共观测与验收](docs/数据库架构.md#schema-change-公共观测与验收)。

#### 任务删除与物理清理

- 用户显式删除按当前 Tenant 与 `transfer.task.delete` 独立授权，见[任务定义入口](docs/tables/tasks表.md#用户任务定义与控制)；Engine 生命周期 Cleanup 保留命中的任务定义，供后续重绑定或显式删除，不能按 physical mode 一概删除。Transfer-owned 捕获／DLQ 资源与 Infra 共享资源的所有权、用户目标及审计保留统一见[Cleanup 的 Transfer 职责](../docs/spec/addp-cleanup体系规范.md#transfer)。
- 删除运行控制状态前须收敛 continuous task 为 desired stopped，并取得所有原 invocation 的实际停止证明；lease 过期、cancel 或进程消失均不构成证明。pending／running bounded 执行阻断清理。外部效果先登记精确目标并复核原用户授权，未知不重发；Runner、持久围栏及验收边界见[Cleanup 执行边界](#cleanup-执行边界)和[正式 Owner 约束](../docs/spec/addp-cleanup体系规范.md#十五已确认决策)。
- 显式任务删除的 capture → DLQ → 私有状态／定义收口、失败保留及最终事务沿[任务资源契约](../docs/spec/tasks/Transfer-Kafka与DLQ.md#任务资源清理范围与失败保留)、[停止与最终事务](../docs/spec/tasks/Transfer-Kafka与DLQ.md#清理前停止与最终事务)和[私有状态与任务删除](docs/transfer-任务语义与同步模式.md#51-私有状态与任务删除)。外部删除失败不得先删索引或任务，公共 execution、目标业务数据及目标 ledger 保留。门禁、真实停止、外部资源与零残留须分别验收，不以 lease 或 API 返回证明清理通过。

#### 写后扫描触发与范围

- `auto_scan_metadata=true` 的触发时机及原生表 `targets`／encoded 内容 `ref_groups` 的精确范围统一见[写后扫描配置](docs/transfer-基本概念及配置说明.md#十一写后-meta-扫描)。CDC 必须在匹配当前 generation／connector 的 `COMPLETED` offset 完成目标 ledger 和 Transfer position 提交后才触发首次扫描，空表同样遵守该顺序；缺少精确目标不得扩大到父范围或全引擎。
- continuous 首次扫描的 task 级防重 claim、后续 session 接管和 TTL 约束沿[同步执行契约](../docs/spec/tasks/Transfer同步执行.md#transfer-continuous-sync-v1-契约)。Meta API 提交失败不阻断数据面；仓储或 fencing 错误仍返回运行时处理，具体反馈见[扫描持久化与失败边界](docs/数据库架构.md#九写后-meta-扫描)，不能套用提交失败的非阻断语义。
- 私有提交状态／Meta execution UUID 不代表扫描完成，也不授予 Meta 读取或执行权限，结果核对沿[首次扫描的提交与结果核对](docs/tables/tasks表.md#首次扫描的提交与结果核对)。Meta HTTP 精确范围的 T1 回归继续沿既有 Transfer 后端与 CI；真实扫描、目标事实和清理的分版本范围见[扫描验收证据](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#continuous-精确扫描与审批归属)，不以提交成功或数据面继续运行代替验收。

### 查询源与构建器

只读原生查询结果到 table 的 bounded 搬运属于同一主链路：source 必须消费 `common/engine.QueryReadSessionProvider`，target 继续消费 table write session。MongoDB 嵌套 BSON 的路径投影、数组展开、去重和关系合并由只读 MQL 在源端完成；Transfer 只搬运最终扁平行、执行显式字段映射和严格类型转换，不提供递归 JSON 自动摊平器。

Console 基础构建器只编写同一 `source.query`，不保存第二份 DSL 或建立另一条执行路线；目标字段名和类型归后续 `field_mapping`，复杂数据开发归 Develop。

- MongoDB：基于 Meta 已识别字段，按文档或单数组行粒度编译 `可选单次 $unwind -> $project`；文档标识自动携带。查询输出名由全部源路径按稳定顺序统一编译，不得因选择顺序改变；基础界面不开放查询参数。
- 关系型 SQL：只为所选单表生成字段投影与一层 `all|any` 行过滤，过滤值全部编译为 `source.query.parameters` 中的类型化参数。语言、标识符引号和参数类型来自实例 `compute.query`；`bigint/decimal` 使用十进制字符串通过 `string` 无损传递，Planner 在调用 Provider 前再次校验参数开关、语言和值类型。

行粒度、字段候选、能力驱动入口及不支持的编辑／计算范围统一见[query source 与轻量 ETL 配置](docs/transfer-基本概念及配置说明.md#23-bounded-query-source-与轻量-etl-构造)。两者仅对严格可逆且符合当前 Meta 事实的子集开放结构化编辑，其余已有合法只读查询只读展示，不提供高级编辑或保存入口。

只读会话与来源证明沿[Provider 契约](../docs/spec/addp引擎插件接口规范.md#queryruntimeprovider)，资源选择、创建与执行的独立权限沿[任务授权](docs/transfer-基本概念及配置说明.md#13-租户阶段的任务授权)。能力声明或表单回显不证明真实读写、保护或完整链路已通过。

### 字段血缘与导出保护

bounded 字段血缘复用同次 Provider 证据与实际 field mapping；多来源查询的完整 `query.inputs` 必须匹配同一 `PreparedQuery` 的 `ReadSet`，Transfer 不解析 SQL/MQL。仅新成功执行产生字段事实，不按当前配置补造历史。多来源路径绑定、原始结构快照、字段值来源与行筛选的区别及 `derived/unavailable` 规则统一见[字段级契约](../docs/spec/addp数据血缘能力规范.md#61-字段级首期契约)。

`export` 是受保护数据离开源 DataItem 的保护动作，任务类型仍为 `sync`。命中纳管来源的 `bounded + snapshot` Native TablePipeline 按精确 Locator 与当前源结构，在字段映射、类型转换、空间处理和 Writer 前执行保护，不按 `engine_type` 分叉；查询保护消费同一 `PreparedQuery` 的完整 ReadSet/OutputLineage。开放形态、查询证明子集与未接入形态的资源级失效关闭边界统一见[Transfer export 契约](../docs/spec/addp数据安全与隐私保护实现规范.md#104-transfer-export-动作)。MongoDB 原始记录须在保留 BSON 标量的对象上先保护、再编码 Canonical Extended JSON，不解析已编码的 EJSON；端点与类型保真格式见[动态记录原始导出](docs/transfer-基本概念及配置说明.md#32-动态记录原始导出)。

专业读取权限与安全 DTO 沿[专业执行契约](../docs/spec/tasks/执行监控.md#transfer-专业执行读取与响应)；Provider 证明不等同真实写入、血缘采集或完整权限链路验收通过。

### bounded 失败诊断

Transfer bounded 执行失败的诊断沿既有 `error_details.code` 输出：不可证明查询输出血缘的类型化 `plugin.ErrQueryOutputLineageUnresolved`（含逐层 `%w` 包装）在唯一完成事务中保存 `query_output_lineage_unresolved`。执行完成内部接口传递 error，不先转字符串再猜测原因；私有 message 仍仅用于内部诊断，专业响应继续通过 Common Observation 隐藏原始文本。Hosted 派生查询拒绝验收只匹配该稳定 code、failed 终态、本次执行身份、零写入与空目标前后事实，不消费已删除的 error_msg，也不把连接错误或同文案字符串当作保护拒绝。T1 覆盖类型化／包装／无关错误、当前租约下完成与专业响应隐藏文本；现有 Transfer PostgreSQL 读取隔离门禁复验诊断字段及权限，已有门禁登记承接，不新增数据库或测试入口。

Transfer bounded 保护失败在实际边界保留类型化准备／结果标记，唯一完成事务据此写入 `addp.execution-failure/v3` 的 `data_protection_required` 原因；血缘不可证明仍保留原稳定 `query_output_lineage_unresolved` 码，其他保护拒绝使用 `data_protection_required`。专业详情复用共享 ExecutionFailure，与 Monitor 消费同一安全诊断，不显示原始错误正文；Provider 类型化查询错误与 SQLSTATE 优先保留原查询失败性质，连接／普通读取错误不能仅凭相同文案误判为保护拒绝。现有 T1、Transfer 前端与 PostgreSQL 门禁、Security Hosted suite 自动发现承接，不新增入口或依赖。

### 生产来源与写后扫描

人工、编排与自动恢复的主体来源统一沿[生产来源契约](../docs/spec/tasks/生产来源与产物扫描.md#生产执行与后台扫描的来源)，自动恢复不复制授权或 lease。bounded 先按当前 lease 保存实际 outputs 与 writer refs，再提交 `source=transfer` 和父 execution UUID；continuous 初次扫描先在私有 lease fencing 事务内保存 prepared target。Meta 拒绝无来源 Service 扫描，Transfer 保存安全扫描反馈；来源事实不授予数据访问、执行或子扫描读取权限。

自有 bounded Cron 的主体、定义摘要与触发重核沿[Transfer 定时任务授权](../docs/spec/tasks/任务定义与授权.md#transfer-定时任务授权)。暂停清除调度授权，恢复由当前 User 重授权；资格缺失或失效时不创建 execution、不推进计划。

审批补扫的来源字段、审批主体及父 execution 互斥统一见[结构审批补扫来源](../docs/spec/tasks/生产来源与产物扫描.md#transfer-结构审批补扫来源)。Transfer 在审批应用与 claim 状态变化事务中同步私有 `schema_change_scan_origin`，不进入专业诊断；原阻塞 execution 的主体不变，新扫描按本次审批 User 隔离读取。request 级 claim 接管与失败语义沿[CDC 捕获与审批](#cdc-捕获与审批)，提交／完成及安全 DTO 沿[公共观测与验收](docs/数据库架构.md#schema-change-公共观测与验收)，不在来源导读重复维护恢复规则。

Manager 导入的创建/启动只在同步请求内转发 User 凭据。Manager 导入的 Infra source 由当前 bounded execution 的完整 User 来源和绑定任务经 Manager Owner 核验后读取，使用 `manager.import_provenance.read`；未知、未绑定、跨租户、非上传者或 Owner 不可用时拒绝。通用 content／format reader 保持唯一实现，业务来源仍走既有 Security Gate，不以 Infra 路径作为许可。

精确范围、双用户审批归属与清理的实际证据见[扫描与审批验收](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#continuous-精确扫描与审批归属)；T1/T2、单用户与双用户 Hosted 的覆盖范围分别认定。

首次新建 PG 成果启用自动扫描时沿[自动 deep 串接契约](../docs/spec/tasks/生产来源与产物扫描.md#首次-pg-成功产出补扫)提交原成果引用。`metadata_scan.execution_id` 保存 deep UUID，`basic_execution_id` 保存其 basic UUID；`submitted` 只表示持久受理，不表示扫描成功或初始授权签发。依赖提交失败保留 `pending/production_scan_pending`，不保存原始响应，不改写物理执行结果。关闭自动扫描不取消原有独立 basic／授权续办。现有 Common／Meta／Transfer Go T1、Meta production PostgreSQL 专项与 continuous runner 覆盖契约及队列断言；真实 deep／CDC Hosted 结果独立认定。

### Cleanup 执行边界

Cleanup 使用 Common 持久 Runner，System 预建子执行，Transfer 不消费旧 Redis Cleanup 请求。外部效果先持久登记准确目标并复核原用户授权，未知效果不重发；原运行体迟到停止证明只更新私有控制事实。专业结果、公共回执及最终任务变更同事务提交。`runtime_sessions`／`cleanup_operations` 不随普通任务私有状态删除而抹除，不自动开放曾发生外部清理的任务。首期 closed Tenant 与无可信 User 来源的清理继续阻断。标准验证为 `make test-module MODULE=transfer GO_ONLY=1`、`make test-transfer-postgres`，后者按包串行执行并包含 Cleanup Owner 原子性与 runtime fencing 场景；不据此声称真实 Kafka/CDC 或 Hosted 清理通过。

## 前端公开路由

- 创建助手的发现与确认：“传输任务”列表页通过 Copilot `/api/v1/copilot/transfer/generate` 提取源资源意图，再由向导调用 Manager 搜索／资源事实与 Meta 祖先链取得真实候选；确认时重读 Owner 事实，唯一候选也须用户确认。目标沿用共享资源树，之后依次确认目标引擎、目标父位置、目标表、字段映射和任务配置。
- 生成与保存：配置确认后向同一 Copilot 接口提交资源上下文与完整草稿作受限生成；Copilot 不调用资源 Owner、不创建或启动任务，分工与生成约束统一见[Transfer 草稿契约](../docs/spec/addp智能体Tool开放规范.md#47-平台-transfer-语义与创建)。最终由 Transfer 按当前创建权限与唯一 `task-definitions` API 独立校验保存，不以生成成功证明资源、授权或执行成功。
- 字段推荐：声明 `limits.table_write.decimal` 的新目标表复用 Transfer 字段定义推荐，按目标 capability 校验并展示供确认，不按 `engine_type` 建立名单。字段与精度规则见[field_mapping 配置](docs/transfer-基本概念及配置说明.md#五field_mapping-transform)；真实源值读取与 `transfer.task.create` 权限边界见[核心 API](#核心-api)，能力展示不代替[实际验收](#开发与验证)。

- 全局监控：模块全部执行列表、通用统计和通用详情统一归[Monitor 前端规范](../docs/spec/tasks/执行监控.md#执行监控前端所有权)。任务列表与任务详情复用 `MonitorExecutionsButton` 按任务范围筛选；Transfer 执行详情使用同一按钮的 `execution` 范围，按 UUID 返回本次 Monitor 详情并恢复原筛选和分页。Monitor 的“查看执行结果”入口沿 `transfer.task.read`，返回入口沿 `monitor.execution.read`，实际读取由[各自的 Owner 裁决](../docs/spec/tasks/执行监控.md#租户执行诊断)。
- Transfer 专业页：`TaskDetail` 保留单任务执行历史、领域诊断、结果及重试，`ExecutionDetail` 展示单次领域详情。读取与重试的独立权限、恢复条件见[执行记录 API](docs/tables/task_executions表.md#用户专业读取与重试)，安全 DTO 沿[专业响应契约](../docs/spec/tasks/执行监控.md#transfer-专业执行读取与响应)；页面可读或跳转成功不代替[真实链路验收](#开发与验证)。

- 模块内公开导航统一通过 [moduleNavigation.js](frontend/src/utils/moduleNavigation.js) 复用共享能力；Console URL 与模块渲染的分工沿[公开路由事实源](../docs/spec/addp前端路由与可恢复状态规范.md#二公开路由事实源)，历史栈规则沿[浏览器历史语义](../docs/spec/addp前端路由与可恢复状态规范.md#六浏览器历史语义)，不在模块重复维护导航实现。
- 权限落点：独立模式有 `transfer.task.read` 时以任务列表为唯一侧栏入口，创建由列表按钮进入；无读取但同时具备 `transfer.task.create` 与 `meta.catalog.read` 时显示创建向导入口，不跳转无权读取的列表。Console iframe 模式由 Console 统一显示侧栏；准入与动作权限见[任务授权](docs/transfer-基本概念及配置说明.md#13-租户阶段的任务授权)。
- 对象身份使用 `/tasks/:id/edit`、`/tasks/:id/detail` 与 `/executions/:execution_id`，不得退化为列表 URL 或 iframe 私有状态；通用要求沿[URL 状态规范](../docs/spec/addp前端路由与可恢复状态规范.md#三必须进入-url-的状态)。深链、刷新、前进后退及 Console／standalone 的验证沿[路由验收规范](../docs/spec/addp前端路由与可恢复状态规范.md#八实现与验收要求)，静态登记不代表实际运行通过。
- 未配置调度时，调度选项、确认摘要与提示按本次操作显示：具备 `transfer.task.execute` 的新建操作显示“立即执行一次”；无执行权限或编辑保存显示“仅保存任务”，不自动执行。沿用[创建与启动的独立权限](docs/transfer-基本概念及配置说明.md#资源选择与页面入口)，不通过补授权限满足提示。
- 编辑回填与提交保留已有 `auto_scan_metadata`，新建及重置才采用默认 true。批处理输入显示实际生效值：已有显式 `config.batch_size` 时只修改该 override 并保留任务顶层默认值；未声明 override 时只修改顶层 `batch_size`，不额外补写 config 字段。两层批大小的优先级沿[任务字段](docs/transfer-基本概念及配置说明.md#11-传输任务)与[Config 配置字段](docs/transfer-基本概念及配置说明.md#21-顶层字段)。仅修改批大小不得顺带改变源查询、映射、调度或扫描开关；编辑保存只更新定义，不触发启动或扫描。
- 成功落点沿[Canonical URL 规范](../docs/spec/addp前端路由与可恢复状态规范.md#五canonical-url)：正式向导创建成功且有 `transfer.task.read` 时，用响应的新 ID `replace` 到详情，不要求 update；无读取权时反馈成功、重置并留在创建页，不读取列表／详情。编辑保存和可读账号确认取消仍 `replace` 回列表；创建助手弹层关闭后刷新当前列表。
- 列表进入创建、编辑、详情和执行页使用 `push`，Console／standalone 的唯一公开历史沿[历史栈规范](../docs/spec/addp前端路由与可恢复状态规范.md#六浏览器历史语义)。保存失败或撤销确认保留 URL 与草稿；创建后的启动失败不撤销已创建对象，仍按创建成功的权限分支落点并单独提示启动失败。本轮受控浏览器覆盖及未验收范围见[创建落点与历史栈证据](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#创建落点与历史栈验证)。

## 数据库启动所有权

Transfer schema 仅由 Backend 迁移；模块级数据库锁、成功提交的版本事实及 Backend 就绪后启动 Worker 的顺序统一见[模块迁移与 Worker 启动顺序](../docs/spec/addp开发服务生命周期与构建身份规范.md#模块迁移与-worker-启动顺序)。Worker 只读校验模块与公共 schema，不自动修复；结构或初始化迁移变化须递增 Transfer `SchemaVersion`，缺失或不匹配时拒绝启动领取。

原生开发的 bounded／continuous Worker 分别由 `ADDP_DEV_TRANSFER_BOUNDED_WORKER_REPLICAS`、`ADDP_DEV_TRANSFER_CONTINUOUS_WORKER_REPLICAS` 选择副本，默认 1，仅接受 1／2。编号单元、PID／工作区归属、独立进程身份及共享 `ADDP_HOST_NODE_ID`、启动补缺、缩容和停止规则统一见[Worker 启动单元](../docs/spec/addp开发服务生命周期与构建身份规范.md#metatransfer-与-quality-worker-启动单元)。持续同步双副本须省略固定 `TRANSFER_CONTINUOUS_WORKER_INSTANCE_ID`，保留每进程独立租约 Owner；多进程部署或生命周期夹具通过不代表真实任务竞争、主机绑定或 HA 已验收，实际范围见[开发与验证](#开发与验证)。

## 开发与验证

CDC 捕获资源名沿全局 `apply_identity`／generation 生成，源端同名资源须先核验所有权，具体见[捕获资源登记](../docs/spec/tasks/Transfer数据库CDC.md#捕获资源所有权与登记)。命名隔离／长度及预留 CAS 沿 `make test-module MODULE=transfer GO_ONLY=1`，真实 PostgreSQL publication 碰撞、同表陌生对象拒绝及拒绝后零修改沿 `make test-transfer-postgres` 的 Capture 专项；不以此代替真实 CDC 事件联验。

### 当前启动与测试入口

开发启动、由用户执行的后端重启、实际端口与就绪检查统一见[README 启动说明](README.md#开发启动与就绪检查)。测试和构建不要求重启开发服务；就绪响应不证明 Worker、源读、目标写或公开入口已经验收。

标准命令、环境前提与覆盖范围按用途阅读：

- 模块、Go 定位、PostgreSQL 专项与 Hosted runner：统一见[README 门禁说明](README.md#常规模块与专项门禁)，含实际测试连接、凭据注入、PostGIS 与非空间隔离要求。
- ArcGIS 格式集成：原生依赖、Runtime、Business Oracle、样本、临时对象权限与部分运行边界见[ArcGIS 专项](README.md#arcgis-开放格式专项)。
- Oracle CDC：两类显式开关用例的标准入口缺口、环境与故障窗口见[专项入口缺口](README.md#oracle-cdc-专项入口缺口)；普通门禁成功或未激活用例的跳过不计为这两类实测通过，不以直接语言命令替代标准入口。

真实 T4 的专用身份、最小权限与独占部署遵循[Online 规范](../docs/spec/testing/T4-Online验收规范.md)，不复用个人开发服务或扩大生产权限。以下分版本证据只适用于所列源码和运行尝试，不代表当前 HEAD 已重跑；标准门禁、runner 回归、实际运行与历史结论分别认定，未运行、失败、跳过和未覆盖项不计为通过。各后续增强的独有验收边界见[清单验收范围与证据](../docs/plan/transfer后续能力清单.md#六验收范围与证据)。

常用日志：

- `logs/transfer-backend.log`
- `logs/transfer-bounded-worker.log`
- `logs/transfer-continuous-worker.log`

### 专项约束与分版本证据

现行规则由下表“正文入口”维护；本节保存各版本的实际结果、失败与修复、清理及未覆盖项，不作为当前 HEAD 已重跑的证明。标准命令与通用验收边界见[当前启动与测试入口](#当前启动与测试入口)，各专题的独有边界继续随原记录保留。

| 历史证据专题 | 现行正文入口 | 需要分别认定的范围 |
| --- | --- | --- |
| <a id="cdc-任务源端指标个人环境联验2026-11-12"></a>[CDC 任务源端指标实测](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#cdc-任务源端指标个人环境联验2026-11-12) | [任务源端指标](../docs/spec/tasks/Transfer数据库CDC.md#postgresql-任务源端指标)、[消息缓冲](../docs/spec/tasks/Transfer数据库CDC.md#任务消息缓冲持续观测) | 正式租户 API、源槽／WAL／Jolokia 独立对照、暂停恢复与自有资源清理；不代表隔离 T4 或真实浏览器。 |
| <a id="continuous-过程事件与浏览器验收"></a>[continuous 过程事件与浏览器](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#continuous-过程事件与浏览器验收) | [运行、提交与观测](#continuous-运行提交与观测)、[过程事件契约](../docs/spec/tasks/执行监控.md#通用执行读取与过程事件) | 事件数据面、真实浏览器、留存清理。 |
| <a id="专业执行读取与响应收敛"></a>[专业执行读取与响应](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#专业执行读取与响应收敛) | [专业响应规范](../docs/spec/tasks/执行监控.md#transfer-专业执行读取与响应) | HTTP／PostgreSQL 隔离、Hosted 专业字段及双用户浏览器范围。 |
| <a id="sql-etl-与-bounded-写后扫描"></a>[SQL ETL 与 bounded 写后扫描](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#sql-etl-与-bounded-写后扫描) | [查询源](#查询源与构建器)、[写后扫描](#写后扫描触发与范围) | 三轮执行／结构演进、bounded 精确扫描。 |
| <a id="bounded-失败诊断与配置预检"></a>[bounded 失败诊断与配置预检](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#bounded-失败诊断与配置预检) | [失败诊断](#bounded-失败诊断)、[只读预检](#只读配置预检) | 保护拒绝、只读预检、本机复验与隔离 T4。 |
| <a id="角色资格到期与导出拒绝证据"></a>[角色资格到期与导出拒绝](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#角色资格到期与导出拒绝证据) | [角色专用导出选择](#角色专用导出选择) | v30／v31 错误映射、确定性回归与未运行的新版 Hosted。 |
| <a id="continuous-精确扫描与审批归属"></a>[continuous 精确扫描与审批归属](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#continuous-精确扫描与审批归属) | [生产来源](#生产来源与写后扫描)、[写后扫描](#写后扫描触发与范围) | 首次扫描、单用户审批、双用户归属及各自清理证据。 |
| <a id="bounded-定时授权验收"></a>[bounded 定时授权](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#bounded-定时授权验收) | [定时任务授权规范](../docs/spec/tasks/任务定义与授权.md#transfer-定时任务授权) | 真实 Cron、子扫描隔离与模块聚合失败。 |
| <a id="创建落点与历史栈验证"></a>[创建落点与历史栈](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#创建落点与历史栈验证) | [Canonical URL](../docs/spec/addp前端路由与可恢复状态规范.md#五canonical-url)、[历史栈规范](../docs/spec/addp前端路由与可恢复状态规范.md#六浏览器历史语义) | 本地 T1／T2／受控 T3、模块聚合失败、两类账号日常 Console 路由复验、[提示文案修正与证据](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#创建提示文案修正与证据2026-11-02)及隔离 T4／T5 未验。 |

- <a id="日常-console-路由复验2026-11-02"></a>[日常 Console 路由复验（2026-11-02）](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#日常-console-路由复验2026-11-02)
- <a id="创建提示文案修正与证据2026-11-02"></a>[创建提示文案修正与证据（2026-11-02）](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#创建提示文案修正与证据2026-11-02)
- <a id="编辑保真修复与定向-ci2026-11-04-补录"></a>[编辑保真修复与定向 CI（2026-11-04 补录）](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#编辑保真修复与定向-ci2026-11-04-补录)
- <a id="task55-后续本机现场验收2026-11-04"></a>[Task55 后续本机现场验收（2026-11-04）](../docs/spec/testing/evidence/Transfer执行与扫描验收.md#task55-后续本机现场验收2026-11-04)

## 相关文档

- [快速开始](docs/快速开始.md)
- [前端开发与集成](frontend/README.md)
- [前端操作起点](frontend/QUICK_START.md)
- [模块启动与标准验证入口](README.md#启动与验证)
- [数据库架构](docs/数据库架构.md)
- [DLQ 公开查询与来源隔离](docs/数据库架构.md#dlq-公开查询与来源隔离)
- [DLQ availability 失败与验收边界](docs/数据库架构.md#availability-失败与验收边界)
- [基本概念及配置说明](docs/transfer-基本概念及配置说明.md)
- [table Transfer 配置](docs/transfer-基本概念及配置说明.md#三table-transfer-支持范围)
- [format 声明与来源](docs/transfer-基本概念及配置说明.md#format-声明与来源)
- [raw copy 配置](docs/transfer-基本概念及配置说明.md#四raw-copy-支持范围)
- [raw copy 目标继承与一致性](docs/transfer-基本概念及配置说明.md#raw-copy-目标继承与一致性)
- [Continuous/Kafka 配置](docs/transfer-基本概念及配置说明.md#八continuouskafka-v1-契约与当前实现边界)
- [数据库 CDC 配置](docs/transfer-基本概念及配置说明.md#九数据库-cdc-v1-已冻结边界)
- [Checkpoint 恢复分级](docs/transfer-基本概念及配置说明.md#恢复分级)
- [当前架构设计](docs/design.md)
- [当前支持矩阵与任务语义](docs/transfer-任务语义与同步模式.md#三当前支持矩阵)
- [Transfer 后续能力清单](../docs/plan/transfer后续能力清单.md)
- [转换器架构分析（历史归档）](docs/transfer转换器架构分析.md)
- [高性能分析（历史归档）](docs/transfer高性能分析.md)
- [transfer.transfer_tasks 表](docs/tables/tasks表.md)
- [common.task_executions 中的 Transfer 执行记录](docs/tables/task_executions表.md)
