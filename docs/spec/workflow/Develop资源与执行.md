# ADDP 工作流 Develop 资源适配与执行规范

[返回工作流计算引擎接口规范](../addp工作流计算引擎接口规范.md)

## 算子契约分层

三层参数分别声明，禁止混放在同一个 `parameters[]`。

| 契约 | 职责 |
| --- | --- |
| Public Operator Spec | 面向用户、前端、AI 和任务定义。读已有资源用 `locator`，创建用 `target_parent_locator + target_name`。声明选择及校验规则。 |
| Develop Adapter Spec | Backend 按工作流引擎类型与算子 ID 选适配器、核权、查询 System Engine Instance 并派生连接。缺适配声明却携带资源参数时拒绝，不按参数名猜测。 |
| Runtime Operator Spec | 只定义执行参数、端口和行为。Runtime 不解析 `addp://`。持久化转换以 `addp.workflow.access-plan/v1` 分别接收源和目标，禁止共用一组 `engine_id/connection_info`。 |

`connection_info`、`engine_id` 及派生的 `schema/table/path` 只从适配器交给 Runtime。外部仅能提交 Public 明确定义的同名业务字段。

资源选择器按存储实例能力、计算引擎接入能力和算子操作要求取交集。直接连接路径的读写范围唯一来自当前 Runtime Engine 的 `compute.workflow.storage_access`；Develop Adapter 只声明资源输入输出及节点形态，不维护引擎类型名单。Develop 按输入读取范围或输出写入范围生成 `ui_config.engine_types`，该字段只是引擎声明的 UI 投影，不是算子定义中的事实源。执行前必须重新读取当前 Runtime 实例声明并校验源、目标；已有任务和直接提交的资源不能绕过。目标还必须通过真实存储引擎原生目录模型校验，不得通过伪造 locator 类型切换访问方式。单个直接连接适配只能绑定一处资源；同时提交源和目标必须拒绝，不能让后一个资源覆盖共享连接。分别读写两端资源的操作必须使用已声明的 access-plan 契约。

Spark `save` 当前只支持 PostgreSQL、MySQL、Doris、MinIO。NFS 尚未消费真实服务器与导出路径，不作为候选；MinIO 继续遵守普通 Parquet `create` 成果契约。受控 access-plan 算子按对应 Provider 能力校验，不消费直接连接器范围；选择器类型范围由 Common 访问计划解析器的实际访问方法映射派生。算子可约束所需访问方法，例如 SuperMap OSGB Scene 输入必须是 `mounted_path`，不能在适配器中重复写 NFS 类型名单。

Develop 的算子发现 API 必须为前端提供独立的 `public_parameters`。前端工作流编辑器、参数面板、输入连线和任务保存只允许消费 `public_parameters`，不得读取 Workflow Runtime 返回的 `parameters`。`parameters` 保留为 Runtime Operator Spec；在 Runtime 元数据完成净化前，即使其中仍存在历史 UI 或公开资源字段，也不得再作为前端契约使用。

Public Operator Spec 由 Develop Adapter Spec registry 统一维护。Workflow Runtime 的 `parameters[]` 禁止出现 `ui_type=resource_tree_picker`，禁止出现 `locator`、`target_parent_locator`、`target_name` 等 ADDP 公开资源身份参数；runtime 必须直接声明自身真实消费的 `connection_info/schema/table/path` 等执行参数。

Develop 聚合算子时必须校验 Runtime Operator Spec：发现 UI 参数或公开资源身份参数时拒绝该运行时算子目录；存在 Develop Adapter Spec 时，runtime `parameters[]` 必须完整声明 adapter spec 所需的运行时参数。不得在参数缺失时继续展示算子并等待执行阶段失败。

## 执行语言接线

Develop 在一次性执行和已保存任务的执行快照中冻结 `display_language`；由 Orchestrator 触发的子执行从已核验父记录继承，不从子请求重新取语言。审批式 workflow.run 使用最初提交语言。Worker 从快照恢复后经 Common Workflow Provider 发送规范 `Accept-Language`；任务定义、算子参数和授权摘要不承载该值。完整契约见[执行显示语言](../tasks/执行记录与租约.md#执行显示语言)。

## 集成架构

Develop 模块通过 Common Engine 的 `WorkflowRuntimeProvider` 统一调用各工作流引擎：

```
Develop Backend (Go)
├── internal/api/workflow_handler.go         # API 层：接收前端请求
├── internal/service/workflow_engine_service.go  # 服务层：通过 common/engine provider 调用运行时
└── internal/models/execution_config.go      # 配置模型：执行参数
```

## 调用流程

```go
// 1. 前端先向 Develop Backend 获取可用工作流引擎实例
GET /api/v1/develop/workflow-engines

// 2. 用户选择具体工作流引擎实例后，前端按实例 ID 获取该实例的算子目录
GET /api/v1/develop/workflow-engines/{workflow_engine_id}/operators

// 3. Develop Backend 查询该引擎实例，确认它已启用且具备 compute.workflow 能力
engine := systemClient.GetEngineByID(workflowEngineID)
assert engine.IsActive && SupportsComputeEntrypoint(engine, "workflow")

// 4. Common Engine 校验实例 capabilities 后创建通用 HTTP WorkflowRuntimeProvider
provider := commonEngine.GetWorkflowRuntimeProvider(engine)

// 5. Provider 使用该实例 Runtime Descriptor 中的 endpoint，按 addp.workflow/v1 调用 GET /api/operators
operators := provider.ListOperators(ctx, engine.ConnectionInfo)

// 6. 执行工作流时，Develop 仍使用工作流引擎实例 ID 作为 execution_config.engine_id
resp := provider.ExecuteWorkflow(ctx, engine.ConnectionInfo, workflowRequest)
```

Develop 对前端暴露的算子发现主路径必须是 `GET /api/v1/develop/workflow-engines/{workflow_engine_id}/operators`。`workflow_engine_id` 是 System 中已注册的具体工作流运行时实例 ID；API 路径不得包含 `geopython_workflow`、`spark_workflow`、`math_workflow` 等具体 `engine_type`，也不得使用 `module` 表达算子来源或分组。这样用户动态注册的新扩展工作流引擎只要具备 `compute.workflow` 能力，就能通过同一条路径被 Develop 发现和消费。

Develop 不提供按 `engine_type`、`module` 或全局汇总查询算子的公开 API；所有上层调用方必须先选择具体工作流引擎实例，再通过实例 ID 路径获取算子。这样可以避免同一 `engine_type` 多实例、用户扩展引擎或同名算子场景下发生混淆。

Develop 的算子发现 API 是工作流编排视角，只返回 `execution_modes` 显式包含 `workflow` 的算子。只支持 `direct` 的算子不得出现在工作流画布或 Copilot 工作流生成链路中；业务模块若需要调用 direct 算子，必须通过受控的单算子调用路径，并在调用前校验目标算子显式支持 `direct`。

Copilot 等上层智能生成链路也必须沿用同一实例 ID 契约：生成工作流时只接收 `workflow_engine_id`，不得要求前端额外提交 `engine_type` 作为生成上下文或算子发现条件。工作流引擎类型只能由 Develop/System 后端按实例 ID 查询得到，不能成为 API 输入侧的第二事实源。

### Copilot 工作流入口身份

`POST /api/v1/copilot/workflow/generate` 使用同一条生成路径，按调用凭据区分校验。身份事实来自 System AuthContext，普通用户与委托的通用规则见 [OAuth AuthContext 映射](<../addp OAuth授权规范.md#八authcontext-映射>)及[受委托访问令牌](<../addp OAuth授权规范.md#九受委托访问令牌>)。

| 调用身份 | 接收与授权要求 | 资源确认与生成边界 |
| --- | --- | --- |
| 普通用户直调 | 接受第一方 Web User Access Token 或 OAuth User Access Token；要求 User Principal、当前 Tenant Context 和 `copilot.workflow.execute`。OAuth User Token 仍须按已批准的 Scope 收窄访问。 | Develop 页面使用当前用户令牌。缺少 `resources[]` 时先发现候选并等待用户确认，确认后生成候选 DAG。 |
| Agent Tool 委托 | Agent 调用必须使用 System 签发的 Delegated Access Token；要求 User Principal、当前 Tenant Context、唯一 audience `copilot`、精确 Scope 集合 `["workflow.draft.generate"]`，以及同一 `copilot.workflow.execute` Permission。委托来源、AgentRun、ToolCall 和有效性遵循 OAuth 规范。 | Agent 先通过 Owner Tool 确认资源，再提交 `resources[]`。空资源不在 Copilot 重新发现；现有 WorkflowService 返回 `status=need_clarification`、`clarification_reason=resource_facts_required`，不视为生成成功。 |
| 服务身份 | Service Access Token 不得作为本生成端点的入站身份，不能代替普通用户或 Agent 委托。 | Copilot 自身向 Develop、Inference 发起内部调用的服务身份按下文保留；Standard、Graph 等其他 Copilot 端点继续遵循各自的服务身份契约。 |

普通用户直调不要求页面先兑换 Agent 委托令牌。Agent Tool 不得把原始 User Access Token 直接转发给 Copilot；入站委托令牌也不得转发给 Develop。`resources[]` 是受限生成上下文，不是资源授权或真实性凭据；候选生成不授予保存、发布或执行权限，后续操作继续由 Develop 独立校验。

Copilot 在同一 Tenant Context 中读取工作流引擎列表和 Public Operator Spec 时，必须使用 `addp-copilot` Confidential OAuth Client 获取的 Tenant Service Access Token，并且只发送 Bearer。`tenant.copilot_runtime` 只授予该链路所需的 `develop.task.read` 和推理执行权限，不授予工作流保存、修改或执行权限；调用不得发送 `X-Internal-API-Key` 或 `X-Tenant-ID`。

### 当前守卫缺口与验收边界

上述为统一契约；以下差异尚未修复，不能把规范要求写成当前已具备的保护：

- 实际路由使用 [require_tool_user](../../../copilot/backend/dependencies/auth.py)，只显式检查 Tenant ID、委托条件和 Permission，未显式限定 User Principal，也未落实普通 OAuth Token 的 Scope 收窄校验。不能宣称当前路由已保证拒绝服务身份。
- [allows_delegated_tool](../../../common-python/addp_common/auth.py) 对非委托令牌直接返回允许，对委托 audience 和 Scope 使用包含判断；owner 的 Scope 精确集合检查仍有缺口。这里描述 owner 校验不足，不表示 System 已签发超范围委托令牌。Swagger 的 `delegated_tool` 标记只声明契约，不会自动安装运行时守卫。
- [工作流认证测试](../../../copilot/backend/tests/test_workflow_auth.py)中的服务主体拒绝用例调用 `require_user`，未覆盖实际路由的 `require_tool_user`。已有直接调用 Handler 的资源发现用例和 OpenAPI 声明检查，也不能代替已挂载路由的认证、授权回归。

后续回归须覆盖同一真实路由上的第一方与 OAuth 用户、合法与越界委托、缺少 Permission／Tenant、服务主体拒绝，以及普通用户资源确认和 Agent 不重新发现的差异；另核对 Copilot 内部调用没有转发入站用户或委托令牌。若调整共享守卫，须复核 Query、Notebook、Transfer 等消费者，并按[测试与验收规范](../addp测试与验收规范.md)选择 `make test-module MODULE=copilot`、共享依赖对应门禁及 `make test-changed` 的扩散范围。

本节不提供上述缺口已修复或已通过验收的证据。静态源码核对、Handler 单测、真实路由回归与 System → Gateway → Copilot／Develop 的运行验收分别记录；真实模型调用按[推理验证要求](<../addp AI推理接口规范.md#九验证要求>)独立验证。未运行、失败和未覆盖项不计为通过。

## 工作流参数准入与可编辑读取

预检和任务创建／更新复用当前运行时的 Public Operator Spec，按其已声明类型校验已提供的普通参数值（含声明的数组元素和对象属性类型）；内部 `$ref` 与资源参数仍遵循各自既有绑定规则。校验不转换标量、数组或字符串，不删除非法保存值，也不代替 Runtime 的长度、几何、算法等领域校验。例如，声明为 `array` 的重投影分辨率不能保存为数值 `90`，两个方向须由用户显式提供 `[90, 90]`。预检以稳定 `parameter_type_invalid` 和节点参数路径报告，保存以 HTTP 400 拒绝且不写入任务。

人员使用的 `GET /task-definitions/{id}` 是可编辑定义读取。定义与最近执行事实读取成功、但动态执行契约不可生成时，仍以 HTTP 200 返回原始定义，省略 `execution_contract`，同时返回非持久化的 `execution_contract_error={error_code,error}`。诊断使用 `execution_contract_unavailable` 和请求语言的安全文案，不暴露底层连接或异常；它表示当前不可执行，并非空的可执行契约。编辑器恢复原节点、参数与引擎绑定并显示该诊断；所有人员执行入口在缺少契约时阻断提交。不得通过任务列表回退、隐式纠正或重建任务恢复编辑。

TaskProvider 详情仍必须返回有效任务级 `execution_contract`；无法生成时保持失败。执行入口继续从原定义及当前运行时构建、核验有效契约，没有契约不得创建 Runtime。此调整不增加权限，不改变任务定义或执行状态，也不将读取成功解释为执行可用。数据库或最近执行事实读取失败仍返回原错误，不能包装成可编辑成功。

## 工作流算子资源参数

用户、AI 和前端工作流画布配置数据源/目标时，资源身份必须使用标准 `ResourceLocator`：

- 读取已有资源：使用 `locator`，例如表/集合 `addp://engine/12/path/public/roads?type=table&item_id=99`，NFS 文件 `addp://engine/3/path/data/roads.csv?type=file&item_id=45`，对象存储对象 `addp://engine/4/path/addp/lake/roads.parquet?type=object&item_id=46`。
- 创建新目标：使用 `target_parent_locator + target_name`。父 locator 必须指向真实父节点，例如 schema/database、NFS root/directory、对象存储 bucket/prefix；不得提前构造尚不存在的虚拟目标 locator。

Develop Backend 在调用 `WorkflowRuntimeProvider.ExecuteWorkflow()` 前负责把上述公开参数派生为运行时参数：

- table/collection：派生 `connection_info + schema + table`。
- NFS/file：派生 `connection_info + path`，其中 `path` 为挂载根内相对路径。
- MinIO/S3 object：派生 `connection_info + path`，其中 Spark Workflow 的运行时 `path` 使用 `s3a://bucket/key`。

算子 `source_type` / `target_type` 表达访问形态，统一使用 `table`、`file`、`geojson` 等值；不得使用 `nfs`、`minio`、`s3` 等存储引擎类型作为算子数据源类型。具体存储引擎类型只来自 locator 对应的 System engine 及派生后的 `connection_info.engine_type`。

Develop Adapter Spec registry 为 Public Operator Spec 提供资源选择器 `ui_config`。适配器只按操作所需的资源形态声明 `engine_families`、节点类型、格式与其他操作约束，不得内嵌具体 `engine_types` 白名单。直接连接路径的 `ui_config.engine_types` 必须由当前计算引擎实例的 `compute.workflow.storage_access` 生成，并与存储实例能力、`engine_families` 取交集；未声明接入范围时生成空列表，不允许选中任何直接连接资源。不同实例可以声明不同范围，Develop 不按 `spark_workflow` 等固定类型生成名单。Workflow Runtime 的 `parameters[]` 不得包含 `ui_config` 或任何资源树 UI 参数。

### 持久化转换访问计划

`vector_to_pmtiles` 统一消费下述 `addp.workflow.access-plan/v1`，删除 `source.root_uri/source.gdal_env/target.archive_uri/target.gdal_env` 参数路径。Manager 的快显、业务瓦片集及数据库临时 FlatGeobuf 均使用同一契约；数据库源的准备和临时材料生命周期仍归 Manager。进度回调是执行期计划的附加字段，不进入用户定义。

Develop 将该算子显示为“矢量切片”，位于“矢量处理 / 成果生成”。首版输入为已扫描的 Shapefile 或 GeoJSON 文件／对象，公开参数为 `locator`、`target_parent_locator`、`target_name`、`write_mode`、`min_zoom`、`max_zoom`、`layer_name` 和 `attributes`。`attributes` 是显式属性字段名数组，缺省为空；输出始终保留几何，Manager 的可选主键仍按原配置保留，不隐式输出全部属性。字段、源格式、范围和 CRS 从 Meta 事实校验／派生，缺失或失配时要求扫描，不允许用户提交内部 `tile`、访问计划、GDAL URI 或凭据。Develop 不接入数据库空间表或多图层容器。

运行时参数仍为 `access_plan + tile + options`，`tile` 只由调用方派生；运行时复核字段和 CRS。按元数据 attributes 规范，Meta 中的范围属于源数据的原生 CRS，因此 Develop 使用同一源 SRID 派生 `tile.source_srs` 和 `tile.extent_srid`，不要求额外的范围 CRS 元数据字段。输出必须是 `format=pmtiles + layout=single` 的 PMTiles v3 单文件，复用标准 `create/replace` 发布。Develop 生成命名稳定输出、`produced_targets`、真实来源血缘和 Meta 扫描；Manager 私有缓存与业务瓦片集各自保留现有归属。两端访问参数不进入长期结果。

文件、对象和目录型持久化转换统一使用以下内部契约：

矢量切片的源 GDAL 检查、CRS 复核和范围转换在独立子进程内执行，避免原生库上下文跨 HTTP worker 的 fork／线程边界；源凭据只传给源读取子进程，发布继续由标准目标发布器负责。原生回归须从正式 Gunicorn 入口验证 CRS 调用后 worker 与共享执行状态仍保持有效。

```json
{
  "schema_version": "addp.workflow.access-plan/v1",
  "source": {
    "kind": "file",
    "format": "las",
    "entrypoint": "sample.las",
    "access": {
      "method": "mounted_path",
      "path": "/mnt/business/sample.las"
    }
  },
  "target": {
    "kind": "file",
    "format": "copc",
    "name": "sample.copc.laz",
    "write_mode": "create",
    "access": {
      "method": "object_store",
      "endpoint": "minio:9000",
      "bucket": "research",
      "object": "pointcloud/sample.copc.laz",
      "use_ssl": false
    }
  }
}
```

稳定规则：

1. `schema_version` 固定为 `addp.workflow.access-plan/v1`。
2. `source.kind` / `target.kind` 只表达 `file` 或 `directory`；`format` 使用平台规范格式标识。
3. `access.method` 第一版只允许 `mounted_path` / `object_store`。对象存储的下载、staging、presigned URL 或本地工作目录属于运行时实现，不扩展为 Public Operator 参数。
4. `target.write_mode` 只允许 `create` / `replace`，默认 `create`；不得在 `create` 失败后隐式回退为覆盖。共享发布器确认目标已存在时抛出类型化冲突，Python DAG 包装与异步 execution 快照保留稳定 `error_code=TARGET_ALREADY_EXISTS`；Develop 将该终态映射为 `stage=result`、`reason=target_exists` 的受控诊断。不得解析错误文案判断冲突，通用提示不得携带目标路径或连接信息；该诊断只表示本次发布拒绝覆盖，不保证整个 DAG 尚无其他产出。
5. 访问计划只在执行期存在，可以携带临时连接信息；用户任务定义只保存 `locator`、`target_parent_locator + target_name` 和公开业务参数。
6. 调用方必须同时生成不含密钥的 audit plan，用于领域结果或统一执行记录；不得把运行时访问计划原文长期保存。
7. Manager infra 目标和 Develop 业务目标分别在调用方领域边界内解析，再进入同一个访问计划构造器。Develop 的源和目标存储必须是当前租户的业务 Engine Instance，不得选择 `tenant_id=nil` 的平台 infra 存储；Manager 可按私有 artifact 生命周期显式构造 infra 目标。访问计划不表达 owner module、artifact/data item 归属或 Meta 扫描策略。
8. Runtime 完成写入后只返回转换结果事实。Manager 负责登记私有 artifact；Develop 负责记录 `produced_targets`，在统一 execution 终态结果中为已确认提交的产物写入 `lineage_facts`，随后立即通知 Meta 采集并提交 Meta scan。工作流血缘根据本次冻结的实际参数和 `$ref` 数据流按产出节点生成，输入、输出端口分别绑定读取节点、产出节点；独立分支不能共享来源，单纯 `depends_on` 不生成来源边。Meta scan 是异步的，目标 Item 尚未落库时由周期 collector 负责重试；用户 Item refresh 不承担血缘触发职责。
9. 每个 Runtime Operator Spec 必须显式声明 `effects`；允许值与效果含义统一见[算子元数据规范](算子元数据与实现.md#算子描述结构)。
10. Develop 在执行前按整个 DAG 汇总效果，并结合源/目标 locator 和当前 User AuthContext 创建 Execution Authorization。客户端提交的效果、Runtime 返回值或 Engine 创建人均不能替代服务端汇总结果。
11. Workflow Access Plan 只承载本次运行所需的临时访问参数；其允许效果不得超过 Execution Authorization。Runtime 收到计划后必须按算子声明再次拒绝越权效果，不得把连接信息、访问计划或 Token写入运行时状态、统一 execution 或用户任务定义。

Python 实现的 Workflow Runtime 应共享 `common-python` 中的协议执行核心，包括 workflow definition 校验、DAG 拓扑排序、引用解析、异步 execution 状态和标准错误；GeoDataFrame、Spark DataFrame、PDAL、三维转换器等领域执行仍保留在各自运行时。该公共核心是库，不是新的 System Engine Instance 或独立服务。

资源选择器必须通过 `ui_config.resource_binding` 显式声明参数绑定，前端不得按算子 ID 或固定参数名猜测。读取已有资源使用 `mode=existing + locator_param`；创建目标使用 `mode=target + parent_locator_param + name_param`。需要同步公开访问形态时声明 `type_param + type_values`，需要选择后填充默认公开参数时声明 `default_params`。

资源选择后需要绑定标准元数据事实时，也必须由 `resource_binding` 显式声明目标参数。例如 `geometry_column_param` 表示从所选 item 的 `capabilities.spatial.geometry_columns[]` 读取可用几何列：单列自动选择；多列默认第一列并允许用户改选；无几何列时不得显示手工文本输入框。前端不得猜测 `geom`、`geometry` 等固定字段名。

## 工作流任务执行输入与输出

按任务输入、执行私有文件和授权边界核对消费路径。

<a id="工作流加工过程视图"></a><a id="受控文件输入与执行私有意图"></a>[工作流执行输入与受控文件](工作流执行输入与受控文件.md)

## Spark 对象存储 Parquet 成果

Spark 保存到 MinIO 时，公开定义保存 `target_parent_locator + target_name`，两者共同定位成果分组目录。Develop 在该分组下生成独占子目录，名称为 `<目标名称末段>__<22 位执行编码>__n<节点序号>`。执行编码将 UUID 的 16 字节按大端序解释为无符号整数，使用区分大小写的 Base62 字符表 `0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ`，左侧用字符 `0` 补齐至 22 位。该编码可还原完整 UUID，执行记录仍使用原 UUID。

节点序号按冻结工作流的 `tasks` 数组从 1 开始计数，至少两位十进制数字。目标名称末段使用原名称，保留中文、空格和扩展名。相同执行和冻结工作流始终派生相同路径，不同执行或不同保存节点各有独立目录。例如，目标名称为 `日报/订单汇总`、执行 UUID 为 `aac163d5-d39f-42b4-a894-078cb451ab89`、保存节点为第 3 个节点时，实际成果根名称为 `订单汇总__5cd4Ew0VZU4tPm3L7oXf17__n03`。

该真实目录名用于 whole 数据项和资源树。Develop 在派发前要求成果根为字面对象前缀，且根下的 `_SUCCESS` 对象键不超过 1024 个 UTF-8 字节。每次新执行创建一份普通 Parquet 成果，公开保存模式为 `create`，拒绝 `overwrite`、`append` 和其他输出格式。命名规则用于新派生的目标，已提交的产物和执行输出保留原路径。

成果复用已有 `table + format=parquet + layout=whole`。ResourceLocator 定位完整 scope 的 data item；Meta 精确扫描另按同一范围的 prefix 定位，prefix 是扫描范围，不是第二份成果身份。Develop 在请求自动扫描前，必须同时持久化现有 `metadata.outputs` 和 `metadata.result.produced_targets`；Meta 只有在同一输出节点的产物摘要声明 `layout=whole`，且 Engine、对象 Locator 和完整路径均与稳定输出一致时，才允许将该对象身份转换为同一路径的 prefix 扫描范围。普通单对象不得借此扫描其同名前缀，父目录、兄弟目录及多目标范围均不接受。Spark 下游文件加载从 Meta 的正式 item facts 派生 format/layout，不从目录名称后缀猜测格式。

MinIO 连接唯一来自本次已授权的存储 Engine；Spark 集群连接不得携带业务存储凭据。Spark Driver 与 Executor 必须访问同一存储端点。JDBC、ES 与 S3A 的回环主机统一按 `SPARK_WORKFLOW_SHARED_HOST` 派生执行地址；S3A 保留原协议与显式端口，远程主机地址不改写，System 的连接事实不变。缺少或非法的共享主机配置须在存储访问前拒绝。读写配置限制在本次操作的 Hadoop Configuration，并禁用按 bucket 缓存的 S3A FileSystem，防止同名 bucket 的不同端点或凭据互相污染。保存及成果核验要求目标引擎 read + write，不自动新增 Resource Grant。

使用与 Spark/Hadoop 版本匹配的 S3A Magic Committer。成功须核验提交标记、全部 Parquet 分片的 schema 和真实行数，再返回稳定 outputs 并触发异步 Meta 扫描。失败清理只读取本次独占目录中的 Magic Committer `.pending` / `.pendingset` 记录，先用 Hadoop 校验全部记录并核对 bucket、目标 key 的目录边界及 upload ID，再精确取消这些上传并删除本次目录。不使用 MinIO 的目录前缀 multipart 列表作为清理证据。没有 pending 记录时，只有有效的 Magic 提交成功标记允许删除已提交成果；记录缺失且没有成功标记、记录损坏或取消失败时，报告“清理未核验”并保留目录和记录。清理只保证已记录上传，不承诺发现崩溃前未落盘的上传；不删除父目录、兄弟成果或 bucket 范围的上传。进程被强制终止时可能残留目录，不承诺自动恢复。普通 Parquet 多对象写入不具备数据集级原子可见性；独立扫描或外部读取仍可能看到提交中的对象，不能宣称 PostgreSQL 式事务发布。自动 Meta 扫描失败不改写已完成的存储提交事实。

受控 GeoPackage 的标准 T4 runner 在首个业务提交前归档合成源原件、大小/SHA256、完整独立物理 oracle、当前真实 User AuthContext、Tenant/Engine/Runtime 与完整请求 DAG/精确来源范围；提交返回后先落盘原 execution 编号，再读取批准或等待状态。未返回的 execution/EA/Scope 标记尚未观察，不推造编号；早期失败同样保留阶段记录和错误，按原撤权清理路径退出，不重发业务提交。

### 工作流专业表格受控导出

用户显式创建导出时，Develop 按原 execution 的当前本人专业读取契约核验完整来源 ReadSet 和本地保护，冻结当次完整表格、attempt、原截止时间及精确来源身份。Common 将 JSON 交接输入放在该唯一导出会话的 infra 前缀内，摘要和专业结果引用进入完整 Transfer 请求摘要；行值不进入 execution、会话记录、日志或 TaskProvider。Transfer 只接受 Develop 服务经精确会话来源核验的此类一次性执行，任务定义与普通用户配置不得声明该私有来源。输入是有界完整计算结果，不是查询的截断预览，不重跑 DAG 或重新读取航片。

交接输入属于导出会话的 Infra 暂存对象，由 Transfer 使用已配置的 Infra 对象客户端读取精确对象；业务存储的 ContentReadableProvider 及 QueryReadSet 仍只用于已登记业务 Engine，不能为暂存对象伪造 Engine 身份。

Transfer 复用 JSON TableReader、既有表格 pipeline 与 CSV Writer，读取前核验交接输入摘要、执行绑定和原截止时间；按 Develop 已证明的全部来源 DataItem 记录自己的 export 保护事实。首期没有可证明的输出字段血缘，因此任一来源被保护时拒绝整个导出，不按结果列名推断或借用 query/preview 规则。输入在本次 Worker 结束时删除；失败或进程退出的残留继续由同前缀导出暂存清理负责。

创建、状态与文件交付沿当前用户的既有读取/执行 Permission、原 Tenant/User/Membership/授权版本及来源 read Grant。状态和下载均要求原专业明细仍在有效期，且 Transfer 文件保护记录当前有效；不延长原最多 5 分钟期限，重启丢失专业缓存也拒绝下载，不保存 User Token、不新增权限或业务 DataItem。文件暂存的物理清理沿既有导出清理策略，访问截止与物理删除分别认定。前端复用唯一导出对话框、轮询和认证 Blob 下载，页面失效时取消观测，服务端不自动重算。

## 智能识别工作流

Develop 手动执行和手动触发的 Orchestrator 子任务支持单源工作流 `raster_load → 识别 → raster_save`。识别节点只可选 `semantic_segment` 或 `instance_segment` 之一。检测采用 `raster_load → oriented_object_detect → candidate_save`，按[旋转框处理](智能计算工作流.md#旋转框处理)保存候选面。另可选[建筑候选复核](智能计算工作流.md#建筑候选复核)，增加独立的 `candidate_load`，由 `building_review` 同时读取影像和候选面，最后接 `candidate_save`。运行时必须是 `addp-ai-workflow` 登记、在线、内置且无租户归属的 `ai_workflow`。只向核准端点发送当前租户 Develop 服务凭据，派发及状态查询禁止重定向。状态回执必须属于同一个运行时执行。

设计器按运行时实际发现的读取、识别和保存算子组合提供空画布模板。实例模板要求模型包声明实例标记，预检时核实。仅当运行时为实例分割或旋转检测声明布尔参数 `multi_view` 时显示[多尺度、多方向开关](智能计算工作流.md#实例分割的多尺度多方向推理)，默认关闭。开关随任务保存，纳入派发摘要，Orchestrator 绑定上游影像时不得覆盖。选择模型使用 Inference 的[窄模型标签投影](<../addp AI推理接口规范.md#窄模型标签投影>)，需要租户权限 `inference.model_label.read`。

设计器只列出探测通过的档案。检测和分割分别查询独立目录。语义分割可选全部已核验的分割档案，实例分割还要求实例标记，建筑候选复核还要求建筑前景。同一档案可以适用多个算子。升级前已有的本机部署须先由管理员探测，再刷新模型列表。任务只保存档案 ID，刷新后若原档案未核验、不再兼容或不可用，保留引用并提示原因，阻止设计器执行，不自动替换。执行端仍独立核验授权与实际模型能力。

新建或另存检测工作流时可在保存对话框设置任务超时，默认 300 秒。多方向检测应根据实际设备和窗口数预留足够时间。宿主的检测时限上限与 Develop 的授权上限均为 3600 秒，任务超时、租约或授权失效会提前停止处理。分割与建筑复核仍沿用宿主 120 秒时限。派发不接受额外的顶层超时字段。

保存与校验复用执行时的节点和端口约束，手动执行的输入契约为空，修改默认影像、候选面、模型、推理参数或输出位置须先编辑并保存工作流。

Orchestrator 通过 TaskProvider 只可绑定 `<读取节点 ID>.source_resource.locator`。影像与候选面分别绑定，省略的输入沿用各自保存的默认资源。覆盖仅对本次子执行生效，Develop 按解析后的快照重新申请源引擎读权限、目标引擎写权限及工作流引擎读写权限。入队时固定父执行 ID、尝试次数和租约摘要。领取后、冻结派发和每次推理回查时核对同租户、同主体、成员关系、授权版本、手动触发和父租约。父执行终止、租约过期或换代时拒绝继续。定时触发不适用于此工作流。

编排中的识别任务在自身超时内等待对应 Meta 扫描成功，以便下游读取成果。扫描未提交、失败或超时均阻止下游执行，保留已写入的文件、产物定位和血缘。再次运行须使用未占用的输出名。人工执行仍异步提交扫描。[编排示例](../../../orchestrator/docs/参数化模板说明.md#影像识别与建筑物转面)说明两个绑定端口。

源使用现有资源定位、保护门禁和 Meta 的 TIFF 组成信息，拒绝附属文件。目标必须在挂载目录中新建分割 TIFF、检测或复核 GeoJSON，禁止覆盖。模型参数为 `model_profile_id`、可选倍率 `scale`（1、2、4）与可选阈值 `threshold`（严格介于 0 和 1，检测分数不能低于模型阈值）。仅允许相邻节点间与参数对应的引用，禁止绕过上述端口替换输入、注入访问计划或指定模型服务地址。每次执行尝试只能绑定一次，回执写入保留绑定。核验接口见[语义分割执行核验](<../addp AI推理接口规范.md#语义分割执行核验>)。[AI Workflow 宿主](../../../engines/README.md#ai-workflow-独立部署)按本次派发摘要校验访问计划，读取、分块和新建目标前复核执行。
