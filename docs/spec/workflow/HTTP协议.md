# ADDP 工作流运行时 HTTP 协议

[返回工作流计算引擎接口规范](../addp工作流计算引擎接口规范.md)


## 标准接口清单

所有工作流引擎**必须**实现以下 5 个标准 API 接口：

| 接口 | 方法 | 路径 | 说明 |
|------|------|------|------|
| **健康检查** | GET | `/health` | 检查引擎状态 |
| **算子列表** | GET | `/api/operators` | 获取算子元数据 |
| **工作流执行** | POST | `/api/workflow` | 执行完整工作流（DAG） |
| **单算子调用** | POST | `/api/operators/<name>/invoke` | 受控调用单个算子，不进入 ADDP 任务体系 |
| **执行状态查询** | GET | `/api/executions/<execution_id>` | 查询执行状态 |

## 接口详细规范

### 健康检查

**请求**：`GET /health`。

Math 的响应示例与字段定义统一见 [OpenAPI](../../../engines/docs/workflow-engine-api-v1.yaml) 的 `GET /health` / `HealthResponse`；示例返回 `status`、`service`、`version`、`uptime` 和 `operators_count`。`uptime` 单位为秒，运行时长与算子数量以实际实例为准。

`/health` 表达 **Runtime 整体就绪**：当前算子目录所承诺能力的本地必需条件（工具、SDK、许可等）全部满足时，只返回 HTTP `200` 与 `status="healthy"`；任一必需条件不满足或健康检查失败时，只返回 HTTP `503` 与 `status="unhealthy"`。两种结果都必须返回 `service`、`version`，不得用 HTTP 200 表达 unhealthy，也不保留 `degraded`、`conversion_ready` 等并行判定。

`dependencies` 可省略；提供时为按依赖名称索引的对象，每项必填布尔值 `available` 和 `required`，可附 `version` 与 `details` 字符串。只返回本地绑定事实，不返回凭据、连接参数、堆栈或下游响应正文。依赖缺失的诊断应指出所需工具或许可，避免暴露宿主机路径。可选依赖不可用不影响 healthy；支持已声明算子或已声明接入方式所必需的依赖不能标为可选。Model3D 任一已声明转换工具缺失时，整个 Runtime 返回 unhealthy，不按部分可执行算子接单。

健康检查不连接某次任务的源端或目标端，不校验任务数据和权限，不依赖 System 注册成功；Spark Workflow 不因尚未选择任务的 Spark 集群而不健康。Python Runtime 复用 Common Python 的健康响应构造，Common Go Provider 统一校验 HTTP 状态、必填字段、结构化依赖及状态一致性；空体、非法 JSON、未知状态、旧依赖字符串或 `healthy` 同时存在不可用必需依赖均为探测失败。HTTP `/health` 不替代业务 Backend 的 `/health/live`、`/health/ready`，也不扩展 Engine Instance 的生命周期或 `connection_status` 枚举。

### 获取算子列表

**请求**：`GET /api/operators`。可选 `category` 按该运行时元数据中的实际分类值过滤。

响应结构见 [Math 算子列表示例](../../../engines/docs/examples/operator-list-response.json)。示例仅保留 `add` 展示字段，`count` 与示例数组长度一致；实际算子目录与数量以运行时返回为准。同一响应中所有算子的 `engine_type` 必须与所注册的 Runtime 类型一致。

### 执行工作流

**请求**：`POST /api/workflow`，`Content-Type: application/json`。

ADDP 后端通过 Common Provider 必须发送 `Accept-Language: zh-cn` 或 `Accept-Language: en`，值来自本次 execution 已冻结的 `execution_config.display_language`，不放入 JSON 业务参数或 `runtime.execution_authorization`。Runtime 在受理时绑定该语言，异步运行按该语言生成并保存失败文本；`GET /api/executions/{execution_id}` 不得依据查询请求的语言重写已有文本。冻结和父子继承规则见[执行显示语言](../tasks/执行记录与租约.md#执行显示语言)。

完整请求见 [Math Workflow 示例](../../../engines/docs/examples/workflow-execute-request.json)：先计算 `10 + 20`，再通过 `$ref` 将结果传入乘法节点，最终结果为 `60`。示例的 `runtime` 表达后端注入的执行上下文，字段来源与授权要求见下文。

`engine_id` 仅用于 `spark_workflow` 的执行期绑定，必须位于请求顶层，指向已注册且启用的 `engine_type=spark` 通用引擎资源。Develop 从 `execution_config.engine_specific.spark_cluster_id` 派生该值；其他 Workflow Runtime 的请求不得携带此字段。

AI Workflow 只接受同租户的 Develop 服务派发。请求体上限 1 MiB，顶层为 `workflow_def`、空对象 `input_data` 与 `runtime`。除租户和执行授权摘要外，`runtime` 必须携带[语义执行绑定](<../addp AI推理接口规范.md#语义分割执行核验>)。状态查询按运行时执行 ID 查找，重新核验 Develop 身份和该次绑定，越权或已撤销时返回 404，依赖不可用时返回 503。

Spark 工作流派发由 Develop 对选定的 Business Spark 集群负责。Develop 用平台执行 ID、执行授权 ID 和所需效果从 System 取得该集群的连接，核对租户、引擎类型及可用状态；Master 主机和端口仅从该结果提取。派发同时携带平台执行 ID 和授权到期时间，沿用顶层集群 ID、租户和执行授权摘要。任务参数、DAG 和外部输入均没有覆盖 Master 的权限。

Develop 仅向经平台确认的内置 Spark Runtime 端点发送本租户的服务令牌，携带令牌的请求禁止跟随重定向。Spark 父 Runtime 通过 System AuthContext 校验有效的租户服务身份、固定客户端 `addp-develop` 及租户一致性；在启动 Driver 前核对派发信息完整、授权在有效期内，并沿用 DAG 效果校验。父 Runtime 使用本次派发的集群地址，Driver 不继承服务令牌。平台执行 ID 与 Spark 本地运行回执 ID 各自保留。联邦查询沿用其面向 Spark 的执行授权。

`input_data` 是可选的外部输入对象；提供时必须为 JSON object，不能为 `null`。共享 Go 客户端在没有外部输入时发送 `{}`，不改变 Runtime 的对象校验契约。

`runtime.tenant_id` 是 Workflow Runtime 的必填租户上下文。它必须由拥有工作流执行入口的 ADDP 后端模块从已验证的 AuthContext 派生并注入；浏览器、前端模块和外部客户端不得直接提交或覆盖该值。Runtime 使用该租户上下文获取 Tenant Service Access Token、访问租户资源，并隔离租户级运行时状态。

`runtime.execution_authorization` 是 Workflow Runtime 的必填执行期授权摘要。`id` 必须为正整数；`effects` 必须是非空、无重复的 `read | write | ddl | external_effect` 集合，并覆盖本次 DAG 全部算子声明的 `effects`。Runtime 必须在执行前重新聚合 DAG effects 并拒绝缺失授权、未知效果或授权不足的请求。唯一特例是下述已绑定的执行私有文件模式：其输入解码与成果编码不产生业务写入，只消费来源 `read`；不能把此规则用于普通 save 或其他 write 算子。该摘要不是 Access Token；Runtime 不接收 User Token、Service Token 或明文 Engine 连接作为授权事实。

**响应**：
```json
{
  "status": "success",
  "execution_id": "uuid-1234-5678",
  "final_result": 60,
  "all_results": {
    "task1": 30,
    "task2": 60
  },
  "execution_time_ms": 12.34
}
```

`final_result` 和 `all_results` 必须可 JSON 序列化。对于 Spark DataFrame 等大规模运行时对象，工作流引擎不得把完整数据集塞入响应；应返回轻量结果摘要，例如类型、schema、少量预览行和预览上限。需要持久化或跨模块消费完整数据时，必须通过 `save` 等算子写入目标资源，并在结果中返回目标资源引用或保存摘要。

GeoPython 的栅格分区预览按[栅格算子契约](栅格算子契约.md#栅格分区统计)在节点和最终结果中保留每个整数的精确值。相同规则适用于异步执行状态的 `all_results` 和 `result`。

Spark 摘要中的 Decimal 使用精确的定点十进制字符串，保留原小数位，不经浮点数或科学计数法转换；例如 Decimal(38,18) 的最小正数和零分别输出 `"0.000000000000000001"` 与 `"0.000000000000000000"`。此规则递归应用于最终结果和各节点摘要，并由执行状态查询复用同一摘要；null、空串和字符串尾随空格保持原样。

Spark `save` 保存 PostgreSQL 结果时，普通列与 Sedona Geometry 列统一走同 schema 唯一暂存表。Worker 完成 JDBC 写入后，Driver 在一个 PostgreSQL 事务中转换空间列、核对暂存行数并发布结果。目标不存在时将暂存表改名；目标已存在时锁表，校验字段和类型，`overwrite` 使用 DELETE + INSERT，`append` 只 INSERT。不得删除或重建已有目标表，表结构、约束、索引、权限、注释及依赖保持不变；约束失败或提交前异常须确认回滚后才能清理本次暂存表；回滚未确认时保留暂存证据和原始错误。已有目标的暂存表在提交确认后另行清理，不在发布事务内删除；新目标继续在事务内由暂存表改名。COMMIT 发出但未获得成功确认时，明确报告发布结果不确定，保留暂存或已改名目标的现有证据，不宣称回滚成功，不自动清理或重试发布。提交成功后的资源关闭或暂存清理失败不得改写已提交事实；清理未核验须留有诊断。Spark JDBC 的 Worker 重试不承诺暂存记录去重；发布事务之外的外部触发器副作用和提交响应丢失也不提供恰好一次保证。

已有目标必须与结果拥有相同字段集合和 PostgreSQL 基础类型；目标类型修饰符须相同或不设限。PostGIS geometry 的子类型与 SRID 由目标约束验证；自动生成列、identity 列和非普通表目标拒绝写入。DELETE 影响行数须等于覆盖前的目标行数，INSERT 影响行数须与暂存行数相同，发布后总行数还须符合覆盖或追加预期，否则回滚，避免触发器忽略记录后仍报告完整成功。`rows` 返回已提交的实际发布行数，不能在提交后重新计算源 DataFrame。

Spark 写入 MySQL、Doris 同样先完成独占暂存，再发布正式目标。`overwrite` 只替换数据，不能删除重建已有目标；字段集合或类型不匹配时拒绝，不通过隐式改表迁就结果。暂存失败不修改已有目标；暂存表不进入正式 outputs 或扫描范围。Worker 重试不提供行级去重，发布响应丢失不自动重试或宣称回滚成功。

MySQL 首期限定普通 InnoDB 表。已有目标在一个 SERIALIZABLE 事务内校验结构、核对行数并执行 DELETE + INSERT SELECT（覆盖）或 INSERT SELECT（追加），保留索引、约束、权限和注释。发布阶段按目标串行化 ADDP 写入；外部写入仍由数据库锁和事务裁决。生成列和自增列暂不支持，必须在修改目标前拒绝；外键、检查约束和触发器遵守数据库原生语义，约束拒绝时回滚目标事务，不承诺目标外触发器或非事务资源副作用的回滚。字符串可写入 CHAR/VARCHAR/TEXT，同族容量约束通过严格模式验证；数值类型、符号及 Decimal 精度和小数位必须匹配；时间列保留微秒精度，TIMESTAMP 使用统一 UTC JDBC 会话，DATETIME 对应无时区时间。新目标使用暂存表原子改名；DDL 与数据事务分开，不能用 TRUNCATE 或把 MySQL DDL 当作可回滚 DML。

Doris 表读取与暂存写入统一使用固定版本官方 Spark Doris Connector；表读取不得经 MySQL JDBC 推断字符串类型，保留原始字符串、合法尾随空格与 null，不用 trim 修补协议造成的定长填充。JDBC 仅承载发布控制 SQL。Doris 使用官方连接器写暂存表，连接的 FE HTTP 端口是 System Engine 部署事实，Driver 与 Executor 必须同时能访问 FE 和实际承载导入的 BE，不由 JDBC 端口猜测 HTTP 映射。连接器采用两阶段提交并核验可见性；JSON 暂存导入固定启用 `num_as_string=true`，按原始数字文本转换为目标列类型，禁止先经浮点数解析损失 bigint/Decimal 精度；正式发布使用 INSERT OVERWRITE SELECT（覆盖）或单条 INSERT INTO SELECT（追加），启用严格模式并核验提交状态。仅已确认可见的发布可报告成功并形成正式产物；已提交但尚不可见、状态未知和失败必须区分，不能盲目重放。首期限定与结果结构一致的普通 Duplicate Key OLAP 表；Unique/Aggregate 模型不得冒充普通追加语义。首次创建目标与覆盖已有目标分别验证，保留已有目标的模型、分区、分桶、索引与属性，不提供跨表事务或端到端恰好一次保证。

Spark `save` 声明 `write` 和 `ddl` 效果，因为暂存表和新目标涉及 DDL。Develop 按资源分别签发授权：输入引擎与 Spark 集群只读；表目标引擎要求 write + ddl；文件或对象目标引擎只要求 write。执行 Runtime 获得算子声明的效果全集。正式输出继续使用节点命名的 `metadata.outputs` 与 `produced_targets`，由 Develop 触发 Meta 异步扫描和血缘采集，扫描失败不得改写已提交的保存事实。

**错误响应**：
```json
{
  "status": "failed",
  "error": "工作流执行失败: 除数不能为零",
  "error_code": "EXECUTION_FAILED",
  "details": "任务 task3 执行失败"
}
```

Spark 工作流 SQL 算子的原生 `TABLE_OR_VIEW_NOT_FOUND` 以 HTTP 500 返回 `status=failed`、`execution_id` 和 `error_code=SQL_TABLE_OR_VIEW_NOT_FOUND`，并保存同 ID、同失败码的终态供状态查询。该响应只携带固定消息和执行标识，诊断映射见[租户执行诊断](../tasks/执行监控.md#租户执行诊断)。

### 调用单个算子

单算子调用用于业务模块受控消费扩展引擎能力，例如 Manager 触发 `raster_to_cog` 生成 COG 结果。它不是任务执行入口，不创建 Develop 工作流任务，不进入 Orchestrator 编排，也不进入 Monitor 通用任务监控；调用方模块必须负责自己的领域状态、审计和失败处理。

只有同一运行时返回的算子元数据 `execution_modes` 显式包含 `direct` 时，才允许调用。Math 的 `add` 只声明 `workflow`，通过该接口调用应返回 HTTP `403` 和 `DIRECT_NOT_SUPPORTED`。

**请求封装示意**：

```http
POST /api/operators/<name>/invoke
Content-Type: application/json

{
  "params": {}
}
```

`<name>` 和 `params` 必须按该运行时的算子元数据填写；空对象仅展示请求封装，不代表实际算子无必填参数。资源参数的派生遵循 [Develop 资源与执行契约](Develop资源与执行.md#算子契约分层)。

当前 Spark 内置算子均只声明 `workflow`。对已知 Spark 算子发起 direct 调用返回 HTTP 403 和 `DIRECT_NOT_SUPPORTED`，不启动 Driver。

GeoPython 栅格 direct 调用还需由 owner 提供顶层 `tenant_id`，用于额度计数；租户身份与授权边界见[栅格资源准入](栅格算子契约.md#geopython-栅格资源准入)。

成功响应中的 `result` 按实际算子定义返回，`execution_time_ms` 表达执行耗时。`execution_id` 是可选字段：同步执行且调用方模块自行管理领域状态时可以不返回；如果引擎内部为 direct 调用生成了运行时执行记录，可以返回该 ID 供诊断使用。完整请求与响应字段见 [OpenAPI](../../../engines/docs/workflow-engine-api-v1.yaml) 的 `OperatorInvokeRequest` / `OperatorInvokeResponse`。

声明支持二进制 direct 的算子还可以接收与 `params` 并列的 `binary_payload`：

| 字段 | 含义 |
| --- | --- |
| `content_type` | 载荷 MIME 类型，按算子声明填写 |
| `encoding` | 载荷编码，按算子声明填写 |
| `name` | 载荷名称或输入端口名 |
| `data` | 真实二进制数据的标准 base64 编码，解码后必须符合声明的载荷格式 |
| `metadata` | 批元数据，按算子的二进制契约填写 |

二进制载荷可用于几何批、Arrow 记录批等场景。运行时必须按二进制语义处理，不得再把几何数组展开成 JSON records。对于几何坐标转换等批处理算子，载荷必须只包含 geometry 列及其批元数据，不得混入其他属性字段。

`vector_reproject` direct 二进制入口使用现有失败响应。封装、base64、Arrow 列结构、EWKB、已证实无效的请求 CRS 及源 CRS 冲突返回 HTTP 400 / `INVALID_PARAMS`。物理列必须是唯一的 Arrow binary 列，列名须与请求中已声明的列名一致。PROJ 环境异常、转换和输出编码故障返回 HTTP 500 / `EXECUTION_FAILED`。两类响应均使用固定消息，不附载荷、坐标、CRS 原文、路径或原始异常详情；调用方保持失败处理和原有成功数据格式。

### 查询执行状态

**请求**：
```http
GET /api/executions/uuid-1234-5678
```

**响应**：
```json
{
  "status": "success",
  "execution_id": "uuid-1234-5678",
  "result": 60,
  "all_results": {
    "task1": 30,
    "task2": 60
  },
  "progress": 100,
  "execution_time_ms": 12.34,
  "message": "执行完成"
}
```

状态查询响应只使用一个 `status` 表达运行时本地执行状态，不得再同时返回 `task_status`。同步执行的引擎也必须只对已知的本地 `execution_id` 返回状态；未知执行 ID 必须返回 404 和 `EXECUTION_NOT_FOUND`。

`POST /api/workflow` 可以同步完成并返回 `status="success"` / `status="failed"`，也可以仅完成受理并返回 `status="running"` / `status="pending"`。只要返回了 `running` 或 `pending`，运行时必须已经创建可查询的本地 `execution_id`，并保证 `GET /api/executions/{execution_id}` 能持续返回该执行的最新状态，直到进入 `success`、`failed` 或 `cancelled` 等终态。进入 ADDP 任务体系的调用方不得把 `running` / `pending` 当作成功；Develop 后端必须通过 `WorkflowRuntimeProvider.GetExecutionStatus()` 轮询到终态后，才更新 `common.task_executions` 的最终状态。

持久化节点正常返回的结果表示其发布/事务提交已经确认，不能提前返回计划目标。`all_results` 保留已完成节点的结果；失败节点的部分结果必须由该算子的逐项提交契约解释，不能等同于节点整体完成。`task_order` 是实际尝试的顺序，`failed/error` 快照末项为失败节点，之前的节点必须已完成；未提供可核验节点结果或顺序时，调用方不得猜测失败执行的标量产出。确认原子事务整体回滚后不得在已提交结果中保留回滚写入。

## 工作流执行私有文件

Develop 负责业务 I/O。按[精确读写契约](../addp授权上下文规范.md#524-develop-geopackage-工作流的精确读写)，System 在领取前逐目标核验目录 `create` 或独立单次批准。全部目标准入后，Develop 核权读取每份来源，保存实际读取会话、长度和 SHA-256，将本次私有输入传给 Runtime。Runtime 只在执行私有目录内计算和编码，不持有业务挂载、存储凭据或调用方指定的回调地址。私有文件传输不授予数据权限。

冻结节点 `load` 绑定矢量文件，`raster_load` 绑定自包含 TIFF。NFS GeoPackage 可与 NFS TIFF 一起读取，MinIO GeoJSON 仅用于只读执行。手动根工作流仅以一份或两份不同的自包含 NFS TIFF 为外部来源时，私有文件协议允许一个 `save` 生成 GeoPackage，或一个及以上 `raster_save` 各生成一份 COG。此时不接受空输出、多份 GeoPackage 或混合格式输出。已有栅矢混合输入的输出组合不变。

每个保存节点按清单中的序号和格式交付完整私有文件。Develop 核对对应节点、字节数和摘要，经 System 逐件放行后由 Provider 无覆盖发布。运行时编码成功不代表业务文件已提交，后续扫描、初始读取授权与本次执行血缘按实际提交分别办理。

Owner 声明、System 封存和私有事实投影分别使用 `develop.file-intent/v2`、`develop.file-bound-scope/v2` 与 `develop.file-execution/v2`，仅保留当前协议主路径；旧记录不转译、不重放。私有文件绑定同一 Tenant、原 owner execution、attempt、Execution Authorization、绝对截止、冻结 DAG 摘要以及明确的输入/输出节点。每个输入声明完整长度与 SHA-256；节点标识只用于绑定，不作为文件系统路径。输入结构在 HTTP 边界校验并转换为不可变内部类型；每次实际操作仍须核验当前机器身份、所属执行、状态和截止时间。机器调用沿 System 当前 Tenant Service AuthContext，限定原 Develop Service Principal；不得用用户 Token、服务凭据写进 JSON、租户请求头或自报授权摘要替代。文件、摘要、恢复私有状态不进入公共 `result/all_results`。

Python Runtime 启动外部转换器、版本探测或 GeoPython 计算子进程前，从最终环境中移除所有以 `_SERVICE_CLIENT_SECRET` 结尾的机器客户端密钥（名称不区分大小写）。显式环境也遵守此规则。父进程保留自己的注册和认证能力，任务原有的访问计划与授权边界不变。GeoPython 私有文件工作进程通过标准输入接收已绑定的 DAG、私有目录及执行限制，不将这些参数写入命令行或环境变量。

Runtime 只在全部输入完整核验后启动本次执行专用的可终止工作进程，内部复用原 DAG Runner 与算子，不复制计算实现。运行中输入与成果仅位于本次私有目录。退出、取消、超时及取回后的资源清理返回实际结果；失败不假报已清理。长度/摘要不符、未完成输入、错 execution/attempt 或迟到结果均不能进入正式发布。对上述受控文件输入与 GeoPackage／COG 输出，原业务挂载读写路径不作为兼容路线。

600 秒业务预算不增加。截止后不得发起新的业务读取或取得新的发布放行；Runtime 工作进程可被终止，不代表 Develop 已在途的阻塞 NFS RPC 同时终止。按既定准入规则，已经放行的在途发布可完成，未知结果只核清原 operation；未确认结果或清理如实保留 `unknown/cleanup_pending`，不计成功、零残留或 T4 通过。晚到事实不能复活失效 lease、旧 attempt 或重新触发业务写入。NFS 阻塞传输硬中断不属于本首期扩展。

实现与验证分别记录。标准入口沿 Develop Go / PostgreSQL、Common Go / Python 以及 GeoPython 门禁；传输、进程取消、完整回执和清理的组件测试不代替正式授权、实际 NFS 发布或普通用户业务 T4。具体接口及 OpenAPI 与实现同次维护，未具备正式资源授权前不得以私有文件机制派发几何差集 T4。

### 首期私有传输接口

以下端点仅接受 System 当前 AuthContext 确认的 Tenant Service Principal、固定 client `addp-develop` 及 `system.workflow_private_files.execute`。该既有机器 Permission 由 System 正式发布，前向迁移仅绑定 `tenant.develop_runtime`，规范身份字段为 `principal.type=service_principal`、`token.type=service_access_token`，不接受历史别名或普通第一方 User Token。不向 User、其他服务或 Platform Scope 发布；它不替代源 read Grant、原 EA/Scope 或逐目标新建凭据。逐次验证同一创建主体与 Tenant；用户 Token、委托 Token、其他服务及调用方自报身份不具备此用途。System 无法确认身份时拒绝，不缓存旧 Allow。`runtime_execution_id` 是 Owner 在发起传输前持久化的本次 Runtime UUID；它与原 Owner execution UUID 分别绑定，不从节点名或业务路径派生。

| 方法与路径 | 请求与结果 |
| --- | --- |
| `PUT /api/private-files/{runtime_execution_id}` | 创建不可变 manifest，成功 `201`；同 ID 再创建 `409`，不能覆盖、恢复成新执行或重跑 |
| `PUT /api/private-files/{runtime_execution_id}/inputs/{index}` | `application/octet-stream` 完整输入；index 为从 0 开始的声明序号，长度、EOF、SHA-256 均相符才接收成功；同一输入不重复上传 |
| `GET /api/private-files/{runtime_execution_id}` | 同主体私有状态、输入接收情况及完整输出长度/摘要；不等于业务发布事实 |
| `GET /api/private-files/{runtime_execution_id}/outputs/{index}` | 仅完整成功且未过期的声明成果，按冻结保存节点返回完整 GeoPackage 或 COG 字节（分别为 `application/geopackage+sqlite3` 和 `image/tiff`） |
| `DELETE /api/private-files/{runtime_execution_id}` | 停止工作进程并清理私有资源；实际完成 `200 cleanup=passed`，仍有进程/传输或删除失败为 `202 cleanup=pending` |

Manifest 固定 `schema_version=addp.workflow.private-files/v2`，包含十进制字符串 `tenant_id`、`authorization_id`，原 Owner `execution_id` UUID、正整数 `attempt`、System 封存的 `scope_digest`、带时区的绝对 `deadline`，以及 `workflow_json`、`inputs` 和 `outputs`。`workflow_json` 为已冻结的私有 DAG 原始 JSON 文本；Develop 只移除并替换其实际业务 I/O 技术参数，不以此重新计算 System 的原配置/授权摘要。每个输入固定 `{node_id,format,size_bytes,sha256}`，`format` 为 System 封存的 `geopackage | geojson | tiff`，不从原文件名猜测；Runtime 只按序号和格式生成 `.gpkg`／`.geojson`／`.tif` 私有路径，长度用十进制字符串、摘要用小写 SHA-256。输出是冻结顺序的保存节点 ID 清单，每个节点只出现一次，与输入节点互异，Runtime 按相同序号交付私有文件和完整回执清单；零输出场景不声明虚拟目标、批准或成果。节点名不参与文件路径。DAG 的 load/save 不得含业务连接、路径、access plan，GeoPackage 保存固定 `mode=fail`，栅格保存固定 COG、无覆盖；其余节点只接受不具有外部存储参数的已登记只读内存算子，未声明的 I/O 拒绝。

完成输入后仍通过唯一的 `POST /api/workflow` 派发，私有模式请求只包含 `runtime`：既有的 Tenant / EA 身份，加 `private_files: {execution_id: <runtime_execution_id>}`。此模式消费的源 EA 效果严格为 `read`。只有 manifest 已逐一绑定的 `load`／`raster_load` 和 `save`／`raster_save` 节点可解码输入或编码私有成果，二者不因此取得业务 `write`；其余节点必须为已登记只读内存计算，不允许把任意写入算子改称私有编码。原公开 save 元数据及业务效果不变，只有 Develop 经 System 对每个目标核验凭据并放行后，才可实际新建业务文件。该私有分界是前述通用 DAG 效果覆盖规则的明确前置条件，不可用于其他执行模式。

不同时提交另一份 `workflow_def` 或 `input_data`，实际计算只消费 manifest 冻结的 DAG。同一个 UUID 只派发一次；`GET /api/executions/{runtime_execution_id}` 返回既有公开执行投影，但仍须上述同主体资格，不混入文件长度/摘要、私有路径或恢复状态。其他不属于上述私有文件范围的 DAG 沿用原调用协议。

私有模式的 `result/all_results` 只投影计算结果类型、DataFrame 行数及 COG 的有界 RasterArtifact，不再次编码全量行、坐标或业务属性。实际端口值仍由同一个 Runner 在内存中传给下游，完整编码文件是唯一成果字节来源；不得为状态预览把业务值改成 null、丢行或重新生成文件。由此，不能转成合法 JSON 的业务属性也不应在 load 的预览阶段提前阻断原本合法的文件计算。普通调用的既有预览投影保持不变；受控错误仍保留标准 code、v3 diagnostic 和实际任务顺序。

无保存目标的私有工作流另通过 `GET /api/private-files/{runtime_execution_id}/result` 向原 Develop Service 交付最终表格，身份、执行绑定、截止及清理规则与其他私有交换相同，不把明细加入公开执行状态。响应绑定 `runtime_execution_id/execution_id/attempt/scope_digest`，含 `available` 与 `result`；不可交付时 `available=false,result=null`，不改变已经完成的计算终态。最终结果必须是无几何列的 DataFrame、列名非空且唯一，最多 1000 行及 64 KiB UTF-8 JSON；`result` 固定为 `schema_version=addp.workflow.table-result/v1`、`columns`、`rows`、`row_count`，只交付完整表格，不截断、不把非法 JSON 数值转为 null。几何、非 JSON 值及超限结果不交付；有保存目标仍只走完整文件成果。表格只存在本次 Runtime 私有目录，随原清理一并删除。

所有私有接口失败沿工作流协议返回固定 `error_code` 和中英文安全文案，不回显 Token、字段值、存储路径或原生异常。错主体/未知序号为 `404`，请求结构、摘要或完整性错误为 `400`，重复操作、未完成输入、关闭或过期为 `409`，非二进制上传为 `415`；无法取得当前 AuthContext 为 `503`。仅支持 direct 模式的算子不得进入工作流。涉及栅格资源组时仍须通过既有栅格准入。当前 Runtime 私有状态属于进程生命周期，不是持久任务队列；服务进程丢失记录时 Owner 保留原操作未知及待清理事实，不能重发创建/执行或将 `404` 当作清理成功。进程自身也持有绝对计算截止，不能仅依赖 HTTP 父进程监控线程。接口的专用 [OpenAPI](../../../engines/geopython-workflow/private_files_openapi.json) 与 GeoPython 测试同次维护。

## 受控算子参数诊断

异步 `GET /api/executions/{execution_id}` 的失败快照可附 `diagnostic`，仅用于已类型化的参数错误且要求 `status=failed`、`error_code=INVALID_PARAMS`。结构沿唯一 `addp.execution-failure/v3`：`stage=execution`、受控 `reason` 及 `operator={node_index,operator_id,parameter?,field?}`；严格拒绝未知字段、自由文本、值及非法组合。节点序号对应原 workflow_def.tasks 的1起始位置而非拓扑调度顺序，算子必须来自该节点。字段限制、首批组合和展示边界见[执行监控规范](../tasks/执行监控.md#租户执行诊断)。后端Owner须再次与冻结定义绑定，不因错误字符串包含“参数”或“distance”推断诊断。成功、未知异常、目标冲突与定义错误不携带本参数诊断；查询已失败记录HTTP200不表示业务成功。

点位栅格采样（`raster_sample_points`）与沿线栅格采样（`raster_sample_lines`）的节点诊断组合见 [OpenAPI 的 `WorkflowInputDiagnostic`](../../../engines/docs/workflow-engine-api-v1.yaml)。波段及 alpha 定位到 `band`，采样方法定位到 `method`，几何及输出列冲突定位到 `input_gdf`，栅格网格及采样值精度定位到 `input_raster`。沿线间距和编号分别定位到 `spacing_metres` 和 `id_field`。CRS 冲突及无法定位单一参数的沿线里程或坐标数值错误省略 `parameter`。这些组合均省略 `field`。DEM 沿线高程剖面（`raster_elevation_profile`）沿用沿线取样诊断。缺失、非法或冲突的高程单位绑定 `elevation_unit`，未应用的编码、复数波段及剖面数值范围绑定 `input_raster`。

矢量面分区统计（`raster_vector_zonal_statistics`）按同一契约报告分类频数、百分位、外部权重和面积权重的已知输入拒绝。波段与数据源按实际角色绑定，统计列冲突绑定 `input_gdf`，跨输入 CRS 或互斥关系省略 `parameter`。输出字段仍由固定原因及登记参数描述。Develop 按冻结提交语言解析原节点消息，完整组合以 OpenAPI 的 `WorkflowInputDiagnostic` 为准。

IDW、点密度和线密度的参数与源数据拒绝使用同一节点诊断。半径、方法、支撑点数及距离幂次绑定各自参数，样本值、重复点和几何问题绑定 `input_gdf`，模板网格问题绑定 `reference_raster`。跨输入 CRS 或支撑点上下限冲突省略 `parameter`。原生块写入和结果数值极限沿原执行错误。完整绑定以 OpenAPI 的 `WorkflowInputDiagnostic` 为准。

## 标准错误码

扩展工作流引擎返回失败时应使用对应的 HTTP 4xx/5xx 状态码，并在响应体中提供 `status="failed"`、`error_code` 和 `error`。调用方仍必须把标准响应体中的 `status="failed"` 或 `status="error"` 视为失败，即使运行时错误地返回了 HTTP 2xx；不得仅凭 HTTP 2xx 将工作流或 direct 调用标记为成功。

| 错误码 | 说明 | HTTP 状态码 |
|--------|------|------------|
| `OPERATOR_NOT_FOUND` | 算子不存在 | 404 |
| `DIRECT_NOT_SUPPORTED` | 算子未声明 `execution_modes: ["direct"]`，不允许单算子调用 | 403 |
| `EXECUTION_NOT_FOUND` | 执行记录不存在 | 404 |
| `INVALID_PARAMS` | 参数错误 | 400 |
| `EXECUTION_FAILED` | 执行失败 | 500 |
| `WORKFLOW_INVALID` | 工作流定义无效 | 400 |
| `INTERNAL_ERROR` | 内部错误 | 500 |

---

Feather V2内置direct读取算子`feather.inspect`／`feather.read_batch`使用`feather.table-batch/v1`，沿既有source-only access plan绑定；错误`FEATHER_SOURCE_CHANGED`为409、`FEATHER_READ_REJECTED`为400、`FEATHER_READ_FAILED`为500，返回当前请求语言的脱敏提示，不回显原生异常或资源路径。具体标量、预算及只读边界见[列式文件规范](../builtin-formats/列式文件与数据容器.md#feather-v2-单文件只读)。

### 结构化执行日志

执行日志是 Runtime 在本次实际运行中生成的领域进度记录，与 Monitor 通用过程事件、服务进程日志及原始 stdout/stderr 分开。沿既有 `GET /api/executions/{execution_id}` 的 `logs` 数组交付；未提供或空数组表示未记录日志，不依据 success、task_order、结果或当前定义补造历史。

每条记录仅含 `timestamp`（UTC RFC3339，真实记录时间）、`level`（INFO 或 ERROR）、`event`（workflow_started、task_progress、workflow_succeeded、workflow_failed）；仅 `task_progress` 同时携带必需的 `task_id` 和 `progress`（0～100），其他事件不得携带这两个字段。节点进度来自现有执行回调，不因相同百分比去重，不宣称其为未观察到的节点开始／完成；数组保留生成顺序。event 是稳定事实码，页面按查看语言翻译固定文案；task_id 为原 DAG 节点身份。不得包含参数、数据、连接、凭据、任意消息、异常正文或堆栈。日志不扩展业务效果和授权。

Common Python ExecutionRegistry 在持锁更新实际运行状态时一并追加这些记录，快照复制隔离数组；pending 不补开始记录。Common Go Provider 在 HTTP 边界解析闭合字段，Develop 从同次 Runtime 终态回执取日志，在原有效 lease 的终态结果事务中保存 `metadata.result.logs`；不新增表、重试、流式接口或独立写入事务。其他未产生该记录的 Runtime 和旧执行保持无日志。

GeoPython 私有文件子进程复用同一记录函数，从实际 Runner 回调生成日志，沿既有唯一最终 `result.json` 和私有状态投影返回；Develop 将同次有效回执的日志保存于原终态事务。不新增进程、请求、等待、文件写入步骤或凭据用途；硬终止／崩溃未留下最终回执时保持缺失，不在父进程补造开始或终态日志。
