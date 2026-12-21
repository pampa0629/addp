# Meta 模块说明

阅读导航：[模块定位](#模块定位)、[用户资源树可见性](#用户资源树可见性)、[扫描分层](#meta-扫描分层约定)、[核心 API](#核心-api)、[服务身份与来源](#服务身份与-system-调用)、[前端监控边界](#前端执行监控边界)、[开发与验证](#开发与验证)、[数据库启动所有权](#数据库启动所有权)。

## 模块定位

Meta 模块负责从 Engine Catalog 扫描并持久化 DataItem 技术事实，以及元数据查询、对象元数据提取、扫描任务调度和扫描运行记录。Meta 不拥有企业 `CatalogEntry`、业务语义关联、责任或治理状态，也不再向 Asset 提供自动发现接口。企业 Catalog 接入时，Meta 只提供 DataItem fingerprint 为身份的可恢复游标变化源和精确批量读取契约，不同步调用 Catalog，也不保存 `catalog_entry_id` 反向投影。Security 对显式纳管 DataItem 使用 `GET /api/v1/meta/runtime/data-items/{fingerprint}/security-facts` 精确读取无原值字段事实；无字段的文档则继续使用 `GET /api/v1/meta/runtime/data-items/{fingerprint}/security-sample` 临时读取有界正文样本。两个端点都固定 `addp-security` Client Guard 和 `meta.security_facts.read`，不提供列表或变化订阅；样本不写入 Meta attributes。PostgreSQL table 的 Catalog 变化摘要由 Meta 直接带出结构化 `schema_name + table_name`，供 Catalog 向 Quality 动态解析当前摘要；消费方不得拆分 `full_name` 猜测定位。

## 用户资源树可见性

资源树、节点、祖先链和树搜索统一通过当前 User 或现有 Meta Tool 的原始委托凭据向 System 核验 `metadata_read`／`read` 可见性；不由 Meta Runtime 身份替代用户。先取得完整候选的可见集合，再截取树深度、搜索数量并投影祖先。树仅输出身份和导航白名单，不复制原始 attributes、样本或源内容统计；不可见子树不进入数量。机器事实查询沿各自既有权限契约，不产生用户查看权。数据项／字段血缘复用当前 User 的固定 `meta.lineage.read` 核验入口，两端可见才遍历、计数，隐藏起点返回 404；用户图不返回服务节点，服务起点返回 403。跨引擎精确 DataItem 必须由完整持久父链与 System 引擎目录模型核验身份；元数据专用边界不能用于内容读取，完整 FileGDB 内容边界仍沿原 scope。Meta Tool 委托不扩大到血缘；其他消费端仍在统一改造中，不能将本地验证视为全部元数据结果隔离完成。

PG 用户的通用数据项列表、按 ID／路径查询、字段详情及节点查询采用同一可见性裁决，不能保留绕过资源树的 Tenant 全量读取。结构查询投影只包含身份、字段结构、主键和声明坐标系，删除原始 attributes 中的内容、统计、备注及默认／生成表达式；数据内容及统计仍由对应读取出口核验当前读取权和 Security，不由结构查询返回。不可见目标与不存在目标使用相同 404；列表先过滤，祖先和节点只保留可见后代所需导航，并重新计算可见数量。Meta 内部及原有受保护机器事实消费保持各自契约。上述结构查询和统计已有本地 Meta Go T1 证据；跨服务 T4 未验证。

PG 用户元数据总数只计入当前可见的有效数据项；引擎选项保留注册身份，扫描节点统计和最近扫描时间仅来自可见分支，不返回原始检测错误文本。内部机器扫描统计不改变，不能用用户过滤后的数量推导引擎整体治理覆盖率。


元数据可见性批次通过同一 Meta 授权事实批量契约回查，每次最多64个精确指纹；每批在同一只读 Repeatable Read 快照中读取数据项和最多64层持久父链，消除逐项事务与重复父链 SQL，技术事实共享不代替逐项身份校验或人员许可；先完整取得并逐项核对事实，再消费 System 当前授权裁决。不能因目录含有大量数据项退回逐项 HTTP、缓存许可、扩大超时或删除隐藏过滤。请求取消会中止后续目录数据库查询及事实批次，依赖故障不返回部分统计。

普通用户定位文件并展开直接子项时，Meta 保持原有 System 核验批数和最多两批并发。候选指纹有效且唯一时，优先按 192 个目标分批，与每次 64 个指纹的读取上限对齐。需要时单批可补至 200 个。遇到重复或无法计算的指纹，保留原批次边界。事实查询的完成日志只增加指纹数量，不记录指纹值。

血缘候选汇总及元数据列表／树中，已缺失或持久身份不完整的数据项仅使自身不可见，不能阻断其他可靠项；数据库故障、System 核验故障或不完整授权回执仍中止整次查询，不能返回部分放行结果。

血缘图先核验起点，再按实际方向和层次批量核验相邻 DataItem，按查询复用当前裁决。未展开邻居计数仅核验已到达节点的直接邻居。`permission_filtered` 仅告知本次方向、深度及可见路径边界上存在因权限隐藏的数据项关系；不返回隐藏身份、数量或证据，不穿过隐藏节点，服务关系不触发此标记。item／field 复用各自精确查询条件和时态约束。Go T1 与已有 `TestUserLineageVisibilityAgainstPostgres` 子用例覆盖该行为，沿原 `make test-meta-postgres` 和 CI 自动执行；真实跨服务验收仍单独留证。

数据项关系的最新证据按每层实际关系批量读取，沿完整端点身份匹配并保持 `observed_at DESC, id DESC` 的原有排序，保留缺失证据和完整 evidence 对象的既有语义；不再逐边查询或读取无关结构快照。节点补全只读取图展示所需身份列。`make test-meta-postgres META_POSTGRES_TEST_ARGS='--test lineage-graph'` 使用同一安全 DSN、锁与回滚夹具，验证固定100／500条关系两层图的完整结果、响应摘要与最多两次证据SQL，记录21次服务查询和JSON编码的P50／P95及响应大小；首轮不代表数据库冷缓存，不把该T2计时当作真实HTTP或浏览器首绘。默认完整Meta PostgreSQL门禁及现有CI同时包含本用例，不增加部署或数据库。

已验证的执行字段结构快照可先于 deep 扫描提供血缘。当前 Meta 未声明字段不表示结构变化；已声明结构不一致仍标 stale，已有 stale／closed 不因信息缺失或旧执行重放恢复。显式结构 hash 查询仍校验冻结证据和当前用户可见性，不补采集、不补权限、不改写 Meta 当前结构。规则见[字段级契约](../docs/spec/addp数据血缘能力规范.md#61-字段级首期契约)，basic 对照、撤权过滤与过时保留由原 Meta Go T1 和 `TestUserLineageVisibilityAgainstPostgres` 覆盖；完整 PG T4 需单独取得真实结果。

## 技术栈与端口

- 后端：Go + Gin + GORM，默认端口 `8082`，环境变量 `META_BACKEND_PORT`。
- 前端：Vue 3 + Element Plus，开发端口 `5175`，启动脚本环境变量 `META_FE_PORT`。
- 数据库：PostgreSQL `meta` schema。
- 依赖：System、Redis、MinIO；Manager 内容投影是运行时软依赖，不参与启动或 Ready。Security 是该精确事实端点的消费者，不构成 Meta 的反向运行依赖。

## 重要目录

```text
meta/
├── backend/
│   ├── cmd/server/main.go
│   ├── internal/api/          # 统一 Handler 与路由
│   ├── internal/models/       # node、item、scan_task、cleanup
│   ├── internal/service/      # 应用服务门面、装配、查询代理、刷新入口
│   ├── internal/scanadapter/  # catalog strategy dispatch 与 object/file path/ref group adapter
│   ├── internal/scanruntime/  # tabular/direct-leaf/branch-leaf/object/file 扫描运行时
│   ├── internal/scanprocessor/# item 持久化、deep enrich、content hash、Manager 内容投影调度
│   ├── internal/metatest/     # Meta 后端测试基础设施
│   ├── internal/worker/       # PostgreSQL claim + lease 扫描 Worker
│   └── docs/                  # Swagger 产物
├── docs/
│   ├── 数据库架构.md
│   └── tables/
└── frontend/src/
    ├── views/                 # MetadataScan 扫描任务工作区
    └── api/
```

## 前端执行监控边界

人工扫描主体与计划事实见[人工来源与冻结计划](#人工来源与冻结计划)，私有服务入口见[服务身份与来源](#服务身份与-system-调用)。

Meta 前端只保留扫描任务定义、调度配置和当前扫描反馈。跨扫描任务的执行列表、通用状态筛选与统计统一由 Monitor 展示；MetadataScan 页头使用 `common-frontend` 的 `MonitorExecutionsButton(module=meta, task_type=scan)` 进入统一监控，不保留 `/meta/tasks` 菜单、路由或独立执行列表。

专业扫描读取统一沿[Meta 专业执行读取与响应](../docs/spec/tasks/执行监控.md#meta-专业执行读取与响应)，用户任务历史、本人一次性执行、TaskProvider 独立机器身份及安全 DTO 由该正文维护；前端按显式投影消费，不序列化内部执行记录。验证入口与分版本证据见[开发与验证](#开发与验证)。

## Meta 扫描分层约定

集中采集权限、basic／deep 目标及当前完成边界统一见[集中扫描规范](../docs/spec/addp元数据扫描机制规范.md#集中采集权限与两种范围语义)，本入口不重复维护阶段进度。Meta 通过 `SystemServiceClient.CheckMetaCollection` 核对冻结摘要与当前 lease；不支持的 selector 拒绝，不降级。定义在排队／运行中删除时仍须结束原 execution，不重建任务摘要，也不让缺失定义阻塞队列。

PG basic 的执行条件重核以一次 `EngineCatalogProvider.ListChildren` 枚举为读取单元，已放行调用可结束其内部 SQL，下一次调用须重核。中途明确拒绝立即结束后续 namespace 遍历，保留拒绝类型、失败目标诊断及已完成枚举计数，不把全范围标为完成。逐语句诊断不改变这一运行边界，也不表示已支持逐 SQL 取消；现行门禁与历史记录从[集中扫描验证范围](#集中扫描验证范围)分别进入。

Meta 扫描链路按“通用规则、Meta 编排、Engine Catalog 规划、内容增强、Attributes 落库”分层。后续改造应优先保持以下边界，避免把同一类逻辑散落到多个扫描入口。

### 当前主线状态

- 扫描入口统一到 manual execution、scheduled ScanTask、item refresh、startup/unscanned execution 几类入口；不同入口进入 Meta 后必须先解析为统一 `ScanScope`，再进入 scanner / detector / processor 主线。
- `trigger_type` 只表达 `manual` / `scheduled`。手动 API 只接受空值或 `manual`；`scheduled` 只能由 Meta scheduler 创建。
- `source` 只记录触发模块，例如 `meta`、`manager`、`console`、`transfer`；不得把来源、调度器、前后端通道或业务场景塞进 `trigger_type`。
- `ScanTask` 是扫描调度定义权威，保存 scope、schedule、enabled、owner 和最近执行摘要；执行历史统一进入 `common.task_executions`。
- `scan_tasks.schedule` 是 Cron 表达式；Console-facing 策略模式字段为 `schedule_mode`，只存在于策略载荷，不进入 `scan_tasks` 表。
- System 不保存 Meta 扫描策略。System engine 注册或编辑时的默认扫描体验由 Console 编排：Console 调用 System 保存 engine，再调用 Meta 维护 engine 绑定的 `ScanTask` 或创建一次 manual execution。授权资源事实由 Meta Runtime API 最小投影给 System，不复制目录或形成 Ready 前置依赖。
- Manager preview 和 Meta 查询 API 只读取已落库 attributes，不暗中触发扫描、不写 attributes、不构建 `access_index`。
- 扫描后派生能力、cleanup、查询快捷入口是独立专题，不应混入扫描主线中半截实现。

### 与 common/dataitem 的边界

`common/dataitem` 是跨模块的 data item 规则层，只处理纯事实输入，不打开引擎资源、不读取对象内容、不依赖 Meta 落库模型。

- `common/dataitem` 复用 `common/datatype` 的 `DataType` 和 `common/format` 的 format / layout 规则，不定义新的 data type、type info 或 attributes 分区。
- `common/dataitem/types.go` 定义 `Candidate`、`ResolveInput`、`FormatRule`、`ResolvedItem`、`ItemDescriptor`。
- `common/dataitem/resolve.go` 负责 `ResolveItems`、multi/whole/single 布局识别、`DescriptorFromAttributes`。
- `common/dataitem/format.go` 负责基于显式 format、MIME、名称、路径做基础格式和数据类型推断。

如果需要基于内容前缀、schema、内部文件或外部引擎读取来修正格式和类型，不应直接塞进 `common/dataitem`；应在 Meta 的 enrich 层读取内容后，把识别结果作为事实写回 `DetectedItem` / attributes。

### Meta 内部目录职责

- `internal/metaitem/`：Meta item 识别编排层。负责 resolver 注册、排序、claims 去重，并把 `dataitem.ResolvedItem` 转换成 Meta 可继续增强和落库的 `DetectedItem`。典型文件：`resolver.go`、`single_resource.go`、`multi_table_enrichment.go`。
- `internal/scanresource/`：Engine Catalog 条目到 Meta 扫描资源的规范化与规划层。负责把对象存储或文件系统 Engine Catalog entry 转换为 `StorageResource`，规划 single/composite item 的路径、父节点、fingerprint 和基础 attributes。该包不是 Catalog 事实 owner。典型文件：`storage_resource.go`、`object_items.go`。
- `internal/metaenrich/`：内容增强层。凡是需要打开内容、读取 schema、读取容器内部、读取文件前缀来确认格式的逻辑，都应在这里或通过这里统一提供。典型文件：`table_file.go`、`container_children.go`、`single_format.go`。
- `internal/metaattr/`：Attributes 规范写入层。负责把 `DetectedItem` 和增强结果合并成标准落库结构：`item`、`storage`、`type_info`、`format_info`、`access_index`、`capabilities`。典型文件：`item_attributes.go`、`attributes.go`。
- `internal/metapath/`：路径语义工具层。负责 bucket、object、prefix、filesystem path 的切分、规范化和拼接，扫描逻辑不要重复手写路径规则。

Meta 只负责把正式规范中的 data type、type info 和横切事实写入落库 attributes。新增 `data_type`、`type_info.*` 字段或 `capabilities.*` 命名空间前，必须先更新平台概念和规范文档，不得只在 Meta helper 中新增自由字段。

`common/datatype` 只处理自身结构和 JSON payload 的相互转换，不承载 attributes 路径语义。Meta 或其他 MetaClient 消费方需要先取出 `type_info.*`、`capabilities.*` 等标准分区，再调用 `datatype.*FromPayload`；写入 attributes 时也由 `metaattr` 决定分区路径。

已知 item 刷新深度必须从统一扫描范围传到运行时和唯一 processor。普通单项刷新 API 显式申请 deep；item selector 的 basic 对原生项只精确 ResolvePath 读取 catalog 低成本摘要，不 Describe、不采样、不列兄弟。已知文件的 basic 保留已登记组成与深度事实，不进行内容格式重探测、容器解析、正文或 hash；需要改变组成时仍须显式扫描必要目录或完整 refs。graph 的 branch-leaf 与 direct-leaf basic 同样只消费 catalog 身份与低成本摘要，不 Describe、不伪造 GraphInfo 或零计数，并保留已有 deep 结构；当前 Describe 均为 deep。上述深度规则不签发读取资格，item／graph 等入口也不在本期 PG 整引擎 basic 集中采集资格范围内，不能由该 T4 外推其源 I/O 授权已闭环。现有 Meta Go 自动发现覆盖深度与零内容读取反例，无新增门禁或 CI 路线。

### metaattr 输入边界

`internal/metaattr/` 是 Meta 模块内部的 attributes 写入和规范化层，不是扫描编排层、engine 适配层或展示 DTO 层。新增 helper 时只接收三类输入：

- `models.JSONMap` / `map[string]interface{}` 这类 attributes map。
- `common/datatype` 中的通用事实结构，例如 `TableInfo`、`FieldInfo`、`SpatialInfo`。
- 为 attributes 写入定义的轻量输入结构，例如 data item attributes input、dynamic schema attributes input。

`metaattr` 不应接收 `metaitem.DetectedItem`、`plugin.EngineCatalogFacts`、`plugin.IndexFacts`、`models.SpatialMetadata`、Manager DTO 等上层复杂类型。上层模块如果拿到 engine / format / query / 展示模型，应先在本层转换为轻量输入或 `datatype` 事实结构，再调用 `metaattr`，避免 attributes helper 反向依赖扫描、engine 或展示边界。

动态 schema 记录集合的 attributes 写入使用 `BuildDynamicSchemaAttributes` / `ApplyDynamicSchemaStatistics` 这条路径；字段画像写入 `type_info.table.fields`，采样和索引事实分别写入 `capabilities.statistics` / `capabilities.indexing`，不得写入 `type_info.document` 或新增 `type_info.collection`。

所有 DataItem 的 basic / deep 扫描（含未变化跳过）与现有单项刷新共用 Indexer 的技术元数据投影构造器，经 Manager 正式客户端提交，不发送 attributes 或任何样本值；深度扫描分别提交技术快照与正文快照，正文请求不夹带技术字段或完整 attributes。不得保留 table / collection 的独立投影路线。集合 basic 扫描保留已有深度结构；历史缺投递集合经确认后使用精确 collection locator 的 `basic + force` manual execution 补录，不改用 deep 单项刷新采样。投递告警与 Meta 扫描完成分开核查，详见元数据扫描机制规范。

MinIO IFC/3DS/DAE 的模型组成在 basic 扫描建立，3DS/DAE 使用各自受限结构读取识别声明依赖，保持原生对象 typed path；不得要求先快显或先 deep 扫描才能生成授权事实。授权事实只投影已持久化且完整的主项与依赖，普通图片、目录、bucket/prefix 不因此获得模型授权资格。FTP/NFS 既有模型格式及路径规则保持不变。

清单可确定的组合边界由既有 Manager Hosted T4 复验：NFS、MinIO 各覆盖目录与显式 refs 的 basic→deep→basic，断言 ID、fingerprint、父节点、组成、deep 事实保留及范围外 item 不变。Business owner 使用同一小型 Shapefile 生成器准备两种存储，临时 NFS export 仅允许 GitHub Hosted Linux，退出删除 export、数据目录及凭据；不得在个人环境启动该 fixture。确定性门禁为 `make test-manager-online-runner`，真实入口仍为 `make test-online ONLINE_SUITE=manager-internal-artifact-lineage`，报告为 `content-boundaries.json`。2026-10-15 已在提交 `935dabe02` 的 [Hosted T4 38660099411](https://github.com/pampa0629/addp/actions/runs/38660099411) 通过：四个场景共 12 次扫描均为 success，目录场景各保留两组 Shapefile 和两个独立文件，refs 场景各只登记指定组合；普通 User、构建身份与报告一致，退出清理通过且 Infra 零残留。

同一 Hosted suite 另覆盖既有独立组件的收敛：在 NFS、MinIO 的新范围先用精确 leaf `targets` 登记十条 single，再以目录或完整 refs 运行不带 force 的 basic→deep→basic。目录场景删除六条被认领组件、保留两个 primary 和两个独立文件；refs 场景只删除指定组合的三条组件，另一个组合的四条独立记录及两个普通文件保持不变。退役组件详情须返回 404，primary 的 ID、fingerprint 与父节点保持原值，报告升级为 `addp.content-boundaries/v2`。2026-10-15，提交 `468df57af` 的 [Hosted 38676830266](https://github.com/pampa0629/addp/actions/runs/38676830266) 已通过本领域八个场景：独立报告为 passed，24 次边界扫描与四次收敛准备执行均有 Worker success 终态，共 18 条被认领组件通过清理及详情 404 断言；主项身份和未认领记录保留断言通过，五个服务构建提交一致。该次完整 suite 因后续 3DS 转换失败而为 failed，主报告未生成完整 suite_report，不能计为完整 T4 通过；退出清理 passed、Infra zero_residuals。旧四项完整 Hosted 通过证据仍以上一段运行记录为准。

### 主要扫描链路

GeoPackage 的 basic 单主文件身份和逻辑组成即可用于 DataItem 授权与初始 Grant；deep 的 `integrity_verified`、内部图层及数据库结构检查独立于授权，不改变文件身份。回归沿 Meta Go T1、`make test-meta-postgres META_POSTGRES_TEST_ARGS="--test authorization-facts"` 和 `--test production`，覆盖 basic 零内容读取、deep 失败或事务文件存在时授权边界不变。真实跨模块验收另行确认。

对象存储 catalog scan：

目录归属只取决于 bucket 内规范路径和已识别布局，不取决于扫描起点。single／multi 归父 bucket／prefix，whole 归自身范围根 prefix，名称与范围根一致。single、composite 和 `ref_groups` 必须共用 repository 的完整 prefix 链构造；扫描范围只控制枚举与扫描状态，不能参与父节点路径拼接。目录归属统一见[对象目录归属不变量](../docs/spec/addp元数据扫描机制规范.md#对象目录归属不变量)，节点统计、Node／DataItem 身份与展开规则见[资源查询与树投影](../docs/spec/addp元数据扫描机制规范.md#资源查询与树投影)。

精确 file/object 目标由 `ResolvePath` 返回的 `EngineCatalogEntry` 直接进入内容运行时 `ScanLeaf`，复用完整扫描的资源转换和 single processor，保留大小、源修改时间、MIME 与对象 ETag。不得转为只含路径的 `ref_groups`；不枚举同级内容、不清理兄弟 item、不完成父范围状态。`TestPreciseContentStorageFacts` 与标准 `make test-meta-postgres` 中的 `TestPreciseContentStorageFactsAgainstPostgres` 覆盖基本、深度和重复精确扫描的事实与范围不变量；真实 COG 自动扫描仍由既有 Raster Hosted T4 复验。

single 文件的内容增强统一从 `metaenrich.EnrichResourceAttributes` 进入：先确认格式与父级数据类型，再调用相应 provider。格式插件具有表能力不代表父文件是 table；SQLite、GeoPackage、UDBX、Excel 等容器的表能力只供显式选定的 child 使用。仅 document 可通过记录集合内容识别精化为 table，不允许对所有非 table 类型试探转换。known-item refresh 同样按格式声明纠正历史误判的容器身份，清除失效的内容派生 attributes 后重建；容器打开和解析错误必须返回，不能落库为成功空容器。回归须覆盖统一增强入口及 known-item 持久化链路，不能只测 container helper。

node 的 `scan_status` 仅代表最近范围扫描过程；`scanned_depth` 和 `scanned_at` 只代表成功完成的深度及时间。对象扫描使用本次覆盖节点和完整失败路径统一收尾 bucket / prefix，不能只在 bucket 汇总失败后将 prefix 一律标成功，也不能用有限失败样本推断目录状态。文件刷新不改变父范围状态。`025_clear_unsuccessful_node_scan_times.sql` 一次性清除旧 running / failed 节点被开始时间污染的 `scanned_at`，由已有 Meta PostgreSQL 门禁验证迁移重启不重放。

```text
service.ScanService
  -> scanadapter.EngineCatalogContentScanner
  -> scanruntime.ObjectStorageCatalogRuntime
  -> scanruntime.ScanPaths / ScanRefGroups / ScanLeaf
  -> scanruntime.DetectObjectCatalogResourceFormats     # 基于内容前缀修正未知格式
  -> scanflow.DetectObjectCatalogCompositeItems
  -> metaitem.ResolveItems
  -> scanresource.PlanObjectSingleItem / PlanObjectCompositeItem
  -> scanprocessor.ObjectSingleInput / ObjectCompositeInput
  -> metaenrich / metaattr
  -> repository.UpsertItemWithDepth
```

文件系统 catalog scan：

```text
service.ScanService
  -> scanadapter.EngineCatalogContentScanner
  -> scanruntime.FilesystemCatalogRuntime
  -> scanruntime.ScanPaths / ScanRefGroups / ScanLeaf
  -> metaitem.StorageFileRef
  -> metaitem.ResolveItems                   # multi / whole / table resolver
  -> metaitem.ResolveSingleResourceItem      # 单文件模型按目录规则核对主项，其余走基础推断
  -> scanprocessor.FileDetectedInput / FileSingleInput
  -> metaenrich / metaattr
  -> repository.UpsertItemWithDepth
```

数据库 / direct-leaf / branch-leaf catalog scan：

```text
service.ScanService
  -> scanadapter.EngineCatalogScanDispatcher
  -> scanruntime.DatabaseRuntime / DirectLeafRuntime / BranchLeafRuntime
  -> metaattr
  -> repository.UpsertNode / UpsertItemWithDepth
```

已知 item refresh：

```text
service.ScanService
  -> scanruntime.ItemRefreshRuntime
  -> dataitem.DescriptorFromAttributes       # 从已落库 attributes 还原 item descriptor
  -> scanflow.KnownItemDetectedItem
  -> scanprocessor.KnownItemInput
  -> metaenrich / metaattr
  -> repository.UpsertItemWithDepth
```

Manager 预览不会重新识别格式，只消费已落库 Meta attributes 中的 `layout`、`data_type`、`format` 选择 preview provider。因此格式识别和类型修正应在 Meta scan / refresh 阶段完成。

### 直连图叶子扫描

根节点直连 graph leaf 的引擎由既有 DirectLeafRuntime 扫描；basic／deep 的 Facts 读取、已有深层事实保留及失败边界统一见[Facts 读取选项与扫描深度](../docs/spec/addp元数据扫描机制规范.md#facts-读取选项与扫描深度)。deep 通过 `ApplyGraphItemAttributes` 写入 `data_type=graph` 与 `type_info.graph`，不将图伪装成表或 Unknown。直接叶子扫描复用 `DataItemIdentityFromCatalogPath`，与保护目标生成保持一致；不使用 `StringPath()` 生成数据项身份。FalkorDB 完整 graph key 保留为单段目录名称和 full_name，包含首尾斜杠的名字不得裁剪，稳定重扫不改变 DataItem ID／fingerprint。真实扫描回归纳入 `make test-common-falkordb`，与 Common／Develop 共享同次 disposable 实例并自动销毁；不借用 Ontology Infra。

FalkorDB 图属性结构来自每个节点形态或关系类型的最多 100 条记录观察，500 项预算统计去重后的属性名／原生类型组合；相同属性在多条记录出现不能耗尽结构预算，同名不同类型仍合并为 mixed，真正超出预算必须明确失败，不能截断后声明结构完整。节点和关系两侧的重复观察、混合类型及 500/501 边界由同一 Common FalkorDB T2 覆盖。


## 核心 API

路由前缀：`/api/v1/meta`。

- 引擎：`GET /engines`。
- 扫描：`POST /scan/run/unscanned`、`POST /scan/run/manual`。
- 扫描运行列表：`GET /scan/runs`。
- 执行详情：`GET /executions/:execution_id`。
- 扫描任务：`GET /scan/tasks`、`POST /scan/tasks`、`PUT /scan/tasks/:task_id`、`DELETE /scan/tasks/:task_id`、`POST /scan/tasks/:task_id/trigger`。
- TaskProvider：`GET /task-provider/tasks`、`GET /task-provider/tasks/:task_type/:id`、`POST /task-provider/tasks/:task_type/:id/execute`、`GET /task-provider/executions/:execution_id`；整组路由只允许 `addp-orchestrator` Service Client，并使用 `meta.task_provider.read|execute`，不得复用用户扫描任务权限。
- 引擎数据项：`GET /engines/:engine_id/items`。`branch` 过滤按显式结构根下的直接业务分支定位，根、分支及数据项均限定同 Tenant、同 Engine 和未删除状态；不保留把业务分支当作顶层节点的旧查询。
- 授权资源事实：`POST /runtime/data-items/authorization-facts/query`（1—64 个精确指纹；缺失项显式 facts:null；故障整批失败，删除旧单项 GET），仅允许固定 `addp-system`、`addp-catalog` Tenant Service 及 `meta.authorization_facts.read`；调用方复用 `common/client.MetaClient.ReadAuthorizationFacts`，不另建 HTTP 或祖先链拼装路线。在只读快照中精确查询，不回源、扫描或写回。原生、文件组成与 whole 内容边界以及可靠身份的 `metadata_target` 复用同一 wire；后者不证明内容可读。DTO／摘要归轻量纯值包 `common/dataitem/authorizationfacts`，状态派生归 Meta，权限裁决仍归 System。契约与未完成范围见平台《元数据扫描机制规范》。
- 树查询：`GET /engines/:engine_id/tree`、`GET /nodes/:node_id`、`GET /nodes/:node_id/children`、`GET /nodes/:node_id/items`、`GET /nodes/by-catalog-path`、`GET /items/by-catalog-path`。
- `resource.children.list` Tool 复用 `GET /resource-tree/:engine_id/node` 返回父资源及直接子资源，并使用独立 Delegated Tool scope；不新增第二条 Catalog HTTP 路由。
- 字段与空间信息：`GET /items/:item_id/fields`、`GET /items/:item_id/spatial`、`GET /items/:item_id`。
- 统计：`GET /stats`。引擎缓存是 Meta 内部实现细节，不提供公开清理或预热 API。

### 已落库结构快照读取

`GET /items/:item_id` 与 `GET /items/by-catalog-path` 是已落库结构快照读取：只有 `gorm.ErrRecordNotFound` 返回 404，数据库查询故障返回 500，不能让 Transfer 等消费方把故障当作“缺少快照”。按路径查询遇到非 NotFound 错误立即停止，不继续路径候选掩盖错误；响应不透出原始数据库错误。T1 的 `TestItemSnapshotReadSeparatesMissingAndDatabaseFailure` 验证身份绑定、完整字段与错误分类；不触发扫描或业务数据读取。

用户按 ID 读取可见数据项时，Meta 随 `engine_id` 返回同租户登记的 `engine_name`，名称不可用时省略。引擎名称用于详情展示，来源身份仍由 `engine_id` 表达。该读取不计算引擎目录统计，受控机器的结构快照与按路径接口沿既有契约。

## 服务身份与 System 调用

- Meta Backend 与 Worker 统一使用 `addp-meta` Confidential OAuth Client，不读取 `INTERNAL_API_KEY`，Worker 不接收或代传 User Access Token。Backend 仅在同步人员管理请求中，以该请求的当前 User Token 调用 System 管理范围核验；不保存到任务或交给 Worker。
- Meta Backend 只提供 API、创建 execution 和运行 owner scheduler；独立 `meta-worker` 是 `meta/scan` 的唯一执行路线。Redis 只用于事件和扫描范围锁，不承担 execution 队列职责。
- `meta-worker` 必须通过 `common.task_executions` 的 PostgreSQL claim 取得 `lease_token`，续租并以 attempt + token 条件写进度和终态；不得恢复 Asynq 或 Backend 本地 channel fallback。
- 扫描、refresh 和 cleanup 按 execution/request 的 `tenant_id` 即时取得 Tenant Service Access Token，通过公开 `GET /api/v1/system/engines` 与 `GET /api/v1/system/engines/:id` 读取同 Tenant 引擎事实；业务请求只发送 Bearer。CAD 格式识别直接读取源文件头，不调用外部 runtime。
- Module 注册、心跳以及随模块注册发布 TaskProvider 声明使用 `context_type=platform` 的 Platform Service Access Token；Tenant 审计使用 Tenant Service Access Token。两种 Context 不得混用。
- `common.task_executions.execution_config` 只保存可重放的扫描参数，不保存 Token、Client Secret 或其他凭据。Worker 执行时根据记录中的 `tenant_id` 重新换取短期 Service Access Token。
- 引擎明文连接缓存必须以 `tenant_id + engine_id` 为键。引擎变更事件不包含授权 Tenant，因此事件处理只清除该 engine 的全部 Tenant 缓存，不主动回源；System 失败不得回退到过期缓存或其他 Tenant 缓存。

### 查询 API 边界

- 已定位资源优先使用 `node_id` / `item_id` 主资源查询。
- 跨模块定位时使用 `engine_id + catalog_path` 的正式条件查询：`/nodes/by-catalog-path`、`/items/by-catalog-path`。
- `/metadata/object` 历史对象快捷查询已删除；对象 item 定位统一使用 `items/by-catalog-path`，不新增按存储技术形态分叉的新快捷入口。

### 人工来源与冻结计划

人工扫描、任务手动触发、item 刷新和资源树刷新按[生产来源规范](../docs/spec/tasks/生产来源与产物扫描.md#生产执行与后台扫描的来源)从当前可信 AuthContext 固化完整人类来源，不能仅凭 userID、任务创建者或历史记录补齐身份。资源树刷新继续返回安全 `ScanExecutionResponse`，字段与读取范围沿[Meta 专业读取契约](../docs/spec/tasks/执行监控.md#meta-专业执行读取与响应)。来源不授予扫描或源内容访问资格，交互入口与集中治理的范围、当前实现及目标替换、Worker 重核按[集中扫描规范](../docs/spec/addp元数据扫描机制规范.md#集中采集权限与两种范围语义)独立裁决。

冻结计划事实只供固定 `addp-system` Tenant Service 以 `meta.task_provider.read` 读取，唯一 DTO／客户端为 `execution.MetaScanPlanFacts`／`MetaClient.ReadScanPlanFacts`，入口和严格读取契约见下表。Meta 仅读同一已提交快照，不调用源 Provider 或当前 System Engine API；未证明的范围保持非完整，200／complete 都不等于 Allow。

| 阅读目的 | 权威正文 |
| --- | --- |
| 访问身份、Permission、端点与只读调用约束 | [计划事实的访问身份与读取](../docs/spec/addp元数据扫描机制规范.md#计划事实的访问身份与读取) |
| wire、范围投影与严格响应校验 | [计划事实响应与范围](../docs/spec/addp元数据扫描机制规范.md#计划事实响应与范围) |
| 冻结版本、任务／执行摘要及失败语义 | [计划冻结版本与摘要](../docs/spec/addp元数据扫描机制规范.md#计划冻结版本与摘要) |
| 实际执行与任务定义逐项核验 | [计划执行与任务一致性](../docs/spec/addp元数据扫描机制规范.md#计划执行与任务一致性) |
| 首次 PG 产出回执、原目标与私有冻结 | [首次 PG 产出补扫的冻结与投影](../docs/spec/addp元数据扫描机制规范.md#已提交成果的冻结与新项证明) |
| 事实投影、System 裁决与 Worker 消费的区别 | [计划事实与授权裁决](../docs/spec/addp元数据扫描机制规范.md#计划事实与授权裁决) |
| 专项门禁、历史证据和实际覆盖范围 | [计划事实验证与验收边界](../docs/spec/addp元数据扫描机制规范.md#计划事实验证与验收边界) |

任务变化后的 `needs_refresh/null scope` 与旧快照的 `409` 按上述版本与摘要正文区分，不以当前版本补齐旧计划；首次产出目标缺失或冲突保持非完整，不从 locator 反推或扩大根范围。事实投影不签发许可，也不替代执行授权或 Worker 实际读取；本模块标准命令与覆盖范围仍由[专项验证入口](#专项验证入口)维护，不将已有 PG 产出链路结果外推为本接口全部范围已验收。

### 私有识别入口

Infra 即时识别 `POST /inspect` 的前置来源核验与权限归属统一见[生产来源契约](../docs/spec/tasks/生产来源与产物扫描.md#生产执行与后台扫描的来源)。Meta 继续只接受持有 `meta.inspect.execute` 的 `addp-transfer` Tenant Service；普通 User、其他 Service 与平台 Context 拒绝，不另建识别入口。Transfer 的 bounded lease 与私有上传归属核验由该契约维护，不能以可连接 Infra 替代。

### 后台产物扫描与回执

来源与父子执行契约统一见[生产来源与产物扫描](../docs/spec/tasks/生产来源与产物扫描.md#生产执行与后台扫描的来源)、[Develop 产物归属](../docs/spec/tasks/生产来源与产物扫描.md#develop-产物自动扫描的执行归属)和 [Manager mosaic 归属](../docs/spec/tasks/生产来源与产物扫描.md#manager-栅格-mosaic-产物自动扫描的执行归属)；以下保留 Meta 的入口、持久化与验证约束。

#### 普通后台产物

后台产物的来源、Transfer bounded／continuous 保存目标的时点及 PMTiles 与 mosaic 的区别，统一沿[生产执行与后台扫描的来源](../docs/spec/tasks/生产来源与产物扫描.md#生产执行与后台扫描的来源)。Meta 拒绝没有可验证来源的 Service 扫描；来源继承不授予数据访问或本人读取权限。

Develop 路径沿[产物自动扫描的执行归属](../docs/spec/tasks/生产来源与产物扫描.md#develop-产物自动扫描的执行归属)核验服务、父执行、主体与已保存的精确产物，不扩大扫描范围或因来源继承放宽读取。完整资源访问授权与 Worker 重核仍依该契约的后续边界衔接，不以本期来源绑定宣称授权闭环已完成。

#### Transfer 首次产出与结构审批

PG 成功产出限定基础识别的固定服务身份、回执权限、首次新建准入与精确目标统一见[初始使用权契约](../docs/spec/addp授权上下文规范.md#558-任务产出数据与初始使用权)，与普通运行中产物扫描的区别见[生产来源专题](../docs/spec/tasks/生产来源与产物扫描.md#首次-pg-成功产出补扫)。原目标及主体的私有冻结沿[冻结与投影契约](../docs/spec/addp元数据扫描机制规范.md#已提交成果的冻结与新项证明)，不把来源或投影当作授权。Meta 统一使用 `/runtime/productions/:producer_owner/:execution_id/:result_id/basic-scan`：POST 仅已注册 owner 对应机器，GET 仅 System 和既有 `meta.task_provider.read`。创建时冻结完整最小回执、新逻辑候选与可选人员来源，扫描成功后核对真实 Meta 新项时间和全部组成；System 签发同时要求该新逻辑项事实及当前边界。当前组合登记 Transfer 与 Develop；Develop NFS 文件成果复用同一原 operation 回执及完整组成边界，不为算子另开扫描路径。真实跨模块验收独立留证。Meta 并发请求通过同租户原执行与成果锁恢复唯一子扫描；已排队或已结束扫描只恢复原状态，不复活失败执行。`TRANSFER_URL`、`DEVELOP_URL` 是既有部署地址，仅作运行时软依赖，不增加 Ready 前置；无正文、私有回执或凭据投影到响应。

Go T1 和 `make test-meta-postgres` 覆盖精确范围、归属、并发去重与恢复；`META_POSTGRES_TEST_ARGS="--test production"` 沿同一门禁验证多 owner／无人员来源、逻辑新项／已有项、组成完整性及原 Worker lease 的精确读取约束。PG 普通表的新建成果基础补扫、初始授权及实际读取／撤权的 Hosted T4 结果按[固定版本证据](../docs/spec/testing/evidence/数据保护与执行血缘历史证据.md#pg-dataitem-源授权与-transfer-新成果初始授权--hosted-t4)认定。事实投影专项与完整链路分别验收，不外推其他产出入口、引擎或全部事实接口，标准分工见[专项验证入口](#专项验证入口)。

Transfer 已应用结构审批补扫的入口、审批人、claim、精确目标及与父 execution 互斥的规则统一见[结构审批补扫来源](../docs/spec/tasks/生产来源与产物扫描.md#transfer-结构审批补扫来源)。Meta 只核验 Common 中已保存的审批来源，不跨读 Transfer 私表；审批关联在进度与收尾写入时保留，私有来源不进入专业诊断。

Backend 与独立 Worker 必须复用同一产出 owner 注册函数，绑定各自已认证的 Transfer／Develop 回执 client；Worker 在创建 bounded runner 前完成绑定。API 受理入队不代表 Worker 已具备原成果核验能力，也不代表识别成功。该装配不增加新的启动就绪依赖。

生产者请求自动 deep 时复用[串接契约](../docs/spec/tasks/生产来源与产物扫描.md#首次-pg-成功产出补扫)，在原 basic 行锁下登记唯一 deep 及其私有依赖；沿 Common `ClaimPending` 取得实际 lease。basic 仍在排队／运行时，deep 不领取；basic 终态失败时 deep 以明确失败收尾且不读源。Worker 复核原回执、basic 成功、当前 DataItem 边界、引擎版本与本次 lease 后才读取精确成果。两次执行保持直接关联原生产执行和原人类来源，不因生产执行已结束而丢失。System 只消费 basic 的识别事实，deep 失败不改写它。production PostgreSQL 组在既有 `TestProductionBasicScanAgainstPostgres` 内覆盖并发请求、领取顺序、失败不复活、陈旧 lease 与越界拒绝，无新增数据库或队列。

#### Manager mosaic 来源与完成回执

Manager mosaic 的实际产物来源、精确目标、发起主体与子扫描读取统一沿[产物归属规范](../docs/spec/tasks/生产来源与产物扫描.md#manager-栅格-mosaic-产物自动扫描的执行归属)。Meta 在创建事务中锁定父执行，并使用锁定后的数据库时钟验证当前有效 lease；产物 attempt 与唯一 dataset 范围须匹配。来源继承不复制执行授权或租约，也不改变 Meta Permission 与本人一次性执行读取边界。

回执入口 `GET /runtime/mosaic-scans/{execution_id}/result?parent_execution_id=...` 仍是 Manager 私有接口，其 Client、Permission、父子绑定及闭合响应沿上述产物归属规范，不借用 TaskProvider。Meta 必须从本次 deep 扫描的 `raster_mosaic + whole` item 经资源树转换器取得正式身份，与扫描终态一并持久化 `mosaic_output`；进度更新保留创建时的 `produced_target`。回执不能带出任意 metadata、配置、原始错误或授权，不能用 Runtime 物理路径替代正式身份。

## 前端公开路由

- 元数据扫描模块内路由为 `/scan`，当前引擎使用 `engine_id`，TaskProvider 调度入口使用 `task_id`。
- `engine_id` 与 `task_id` 并存时，扫描任务记录中的 `engine_id` 是事实源，前端使用 `replace` 规范化 URL。
- 普通引擎切换使用 `replace` 并清除任务入口；Router 不接受重复的 `/meta` 模块前缀。

## 开发规则

- 扫描必须执行租户隔离校验，不能绕过 System 引擎归属与 execution/request 的 Tenant Context。
- 数据库、对象存储、文件系统和 NoSQL 扫描逻辑按 `scanadapter` / `scanruntime` / `scanprocessor` 分层扩展，`service` 只做应用门面和依赖装配，避免在 Handler 或 service 中堆叠扫描细节。
- Redis 的 `server -> keyspace` 复用 `DirectLeafRuntime`，连接指定数据库只登记一个键值数据集身份与 `layout=single + data_type=key_value`，空数据库也保留该身份。Catalog 不遍历内容键；完整重扫成功后清理旧逐 key item，Catalog 或 Facts 失败不得清理既有未见 item。原生类型、长度和 TTL 通过内容 Provider 实时读取，不写入 attributes。
- `ScanTaskService` 的类型和构造保留在 `scan_task_service.go`；生命周期、execution、任务 CRUD、调度同步分别放在 `scan_task_lifecycle.go`、`scan_task_execution.go`、`scan_task_crud.go`、`scan_task_schedule.go`。
- `EngineCatalogScanDispatcher` 的类型和总分发保留在 `engine_catalog_scan_dispatcher.go`；tabular、branch-leaf、通用锁和 root 收尾分别放在 `engine_catalog_scan_dispatcher_tabular.go`、`engine_catalog_scan_dispatcher_branch.go`、`engine_catalog_scan_dispatcher_helpers.go`。只保留这一条分发路径。
- `scanprocessor.Processor` 主流程保留在 `processor.go`；输入构造、文档抽取、内容 hash 分别放在 `processor_inputs.go`、`processor_document.go`、`content_hash.go`。
- `scanruntime.DatabaseRuntime` 类型、构造和 `ScanNamespace` 主入口保留在 `database_runtime.go`；表扫描循环、表详情 attributes、facts 合并、空间元数据分别放在 `database_tables.go`、`database_table_details.go`、`database_table_facts.go`、`database_spatial.go`。
- `scanruntime.ObjectStorageCatalogRuntime` 和 `FilesystemCatalogRuntime` 主文件只保留类型、构造和 `ScanPaths` 入口；对象 resource 持久化放在 `object_resources.go`，文件目录递归扫描放在 `file_directory_scan.go`。
- `scanruntime.BranchLeafRuntime` 类型、构造和 `ScanBranch` 主入口保留在 `branch_leaf_runtime.go`；leaf 扫描循环、动态 schema 转换、清理 helper 分别放在 `branch_leaf_leaves.go`、`branch_leaf_dynamic_schema.go`、`branch_leaf_helpers.go`。
- 空间元数据必须动态检测几何列、SRID、范围和几何类型，不要默认字段名。
- 扫描去重的 scope 粒度、owner 核验与释放沿[扫描去重锁规范](../docs/spec/addp元数据扫描机制规范.md#扫描去重锁)；提交冲突先核对已有 execution，不按旧 key 前缀或引擎 ID 推断锁归属。
- 修改 API 后同步 Swagger：`bash scripts/swagger/gen-swagger.sh meta` 和 `bash scripts/swagger/check-route-coverage.sh meta`。

## 开发与验证

[专业读取与 mosaic 来源回归历史](../docs/spec/testing/evidence/资源读取与预览历史证据.md#meta-专业读取与-mosaic-来源回归--t1-t2)保留 2026-10-15／16 的失败复现、修复结果和本地 T1/T2 范围；这些记录未注明固定 SHA，不与 Hosted 版本混为一轮验收。

专业扫描读取的标准入口、直接 HTTP 权限矩阵及 T1/T2 与真实链路的分工见[Meta 扫描与结果归属门禁](../docs/spec/testing/Owner补充门禁.md#meta-扫描与结果归属门禁)。固定源码 `60faf18da` 的 Hosted 结果与完整限制见[Meta 专业扫描读取历史证据](../docs/spec/testing/evidence/资源读取与预览历史证据.md#meta-专业扫描读取--t4)；其中 OAuth User／TaskProvider 完整矩阵只由直接 HTTP T1/T2 覆盖，不外推为本次或全部真实身份链路已验收。

开发启停与失败边界沿[启动脚本指南](../scripts/docs/启动脚本使用指南.md#启动与重启边界)；需要重启时由用户在自己的终端执行 `./scripts/dev/restart.sh -meta`。标准测试与个人开发服务生命周期分离。

从仓库根目录使用标准入口：

```bash
# 完整 Meta 模块门禁
make test-module MODULE=meta

# 单独定位前端测试与构建
make test-meta-frontend

# 单独运行真实 PostgreSQL 门禁
make test-meta-postgres
```

测试分层与必要前提见[测试与验收规范](../docs/spec/addp测试与验收规范.md)，本地 PostgreSQL 实际端口和允许的测试库见 [Infra 指南](../scripts/infra/README.md)。前端或数据库独立门禁不代表完整模块通过，服务 Ready 也不替代真实认证、Worker 与业务链路验收；历史结果仍按上方固定版本和实际覆盖判定。

Backend／Worker 服务正文使用[模块实例运行日志](../scripts/infra/docs/运行日志.md#模块实例运行日志)，扫描过程事件与专业结果仍通过 Monitor／Meta 的授权入口读取，不能用进程日志或空事件推断扫描已成功。

### 集中扫描验证范围

现行权限、租户定时、枚举取消与存量迁移统一见[集中采集规范](../docs/spec/addp元数据扫描机制规范.md#集中采集权限与两种范围语义)，不在模块入口重复维护规则清单。Meta schema revision 4 关闭存量 PG 调度并经 Owner 取消旧执行，不自动运行任务；这不替代实际部署迁移与跨服务验收。

确定性入口与 authorization-facts PostgreSQL 专项见[专项验证入口](#专项验证入口)，新规则真实运行要求见[PG basic 集中扫描场景](../docs/spec/testing/scenarios/授权与共享.md#pg-basic-集中扫描)。固定 `152392de2` 的 PG basic 功能 Hosted T4 已验证手动／定时、在途取消及失败清理，完整负载及后续源码范围分别见[归档复核](../docs/spec/testing/evidence/数据保护与执行血缘历史证据.md#pg-后续功能闭环与完整负载缺口2026-11-12-归档复核)。旧 API／Worker、审批页、自然到期、定时及在途门禁的固定源码、失败、清理和未覆盖项统一见[历史采集资格验收导读](../docs/spec/testing/evidence/数据保护与执行血缘历史证据.md#meta-采集资格验收导读)；旧版通过不计为新规则通过，后续成功也不改记早轮失败。

### 专项验证入口

人工来源与冻结计划的确定性检查沿现有 Common／Meta Go、Meta PostgreSQL 的 authorization-facts 组及 Swagger 标准入口，不另建测试路线。首次产出目标的事实投影不签发许可或执行 EA／claim 屏障；投影专项记录仅覆盖上述确定性入口，不包含独立 Hosted 结论；既有 PG 产出链路的结果也不能外推为本接口全部范围已验收。实际准入、授权与 Worker 消费仍按各自契约和固定版本证据判定。

后台来源与结构审批读取复用现有 HTTP 读取隔离用例及 Meta SQLite T1／PostgreSQL T2，保留本人读取矩阵，并覆盖其他 User／服务、错 Tenant、错 request、过期 claim、变更范围扩大和来源缺失的拒绝；不新增路由、权限、数据库或 CI 入口。完整回归分工见[Meta 扫描与结果归属门禁](../docs/spec/testing/Owner补充门禁.md#meta-扫描与结果归属门禁)，确定性覆盖不替代真实链路验收。

Infra 即时识别的验证沿 Meta Go HTTP 权限矩阵、授权目录／Swagger、System IAM PostgreSQL 迁移及既有 Transfer Hosted 导入场景。

mosaic 归属复用 HTTP T1 与 `TestMetaScanExecutionReadAgainstPostgres`，保留 Manager 专用身份、父归属、过期 lease、产物未确认或错 attempt、父目录／兄弟目录／附加目录、其他 User 及跨 Tenant 的拒绝范围；标准 Meta 模块 T1 与 `make test-meta-postgres` 覆盖直接权限矩阵和真实 PostgreSQL 收尾，既有 CI 自动登记，无新增测试库。真实栅格容量复验仍归原 suite Owner，确定性通过不代表该 T4 已复验。

授权事实 PostgreSQL 回归可通过 `make test-meta-postgres META_POSTGRES_TEST_ARGS="--test authorization-facts"` 定向运行，使用同一 `addp_test` 安全校验与回滚夹具，覆盖三类 single 目标及冻结扫描计划事实。原入口以跨 checkout 的持久文件描述符锁拒绝同一 Meta 门禁并发，锁覆盖测试子进程，结束自动释放且不删除锁文件。默认 `make test-meta-postgres` 仍运行完整 Meta PostgreSQL 门禁，定向通过不代表完整门禁通过。

[结构快照读取](#已落库结构快照读取)保留缺失与数据库故障的 T1 边界；[直连图叶子扫描](#直连图叶子扫描)保留 graph 身份、属性预算和共用 disposable T2 范围。专项入口说明只表示覆盖与运行方法，实际通过须按报告的源码和环境认定。

## 数据库启动所有权

新装或升级时，部署程序使用安装身份运行同一发布版本的 `meta-server prepare-database`。PG 与 MySQL 均在准备完成后发布 Meta 整库版本。Backend 与 Worker 分别使用运行身份，启动时核验 Meta 与 Common 版本。开发脚本和 Compose 在 Backend 就绪后启动 Worker。数据库结构或迁移变化须递增 `SchemaVersion`。安装凭据、触发器所有者及审批步骤见[环境与密钥规范](../docs/spec/configuration/部署环境与密钥.md)，进程顺序见[生命周期规范](../docs/spec/addp开发服务生命周期与构建身份规范.md#模块迁移与-worker-启动顺序)。

PG 迁移 027 确定 whole 归属，028 建立租户授权依据版本。对应的历史版本分别为 revision 5 和 6。历史结构迁移及版本判定由 `make test-meta-postgres` 覆盖。revision 8 的部署验收使用独占库，`make test-meta-postgres-fact-authority` 验证新装，追加 `META_POSTGRES_INSTALL_ARGS=--upgrade` 可从实际发布的 revision 7 升级，核对条目标识、Catalog 游标和授权依据版本。MySQL 的入口为 `make test-common-mysql-data-protection COMMON_MYSQL_TEST_ARGS='--local-disposable --test platform-meta-scan'`。

## 相关文档
- [数据库架构](docs/数据库架构.md)
- [meta_node 表](docs/tables/meta_node表.md)
- [meta_item 表](docs/tables/meta_item表.md)
- [scan_tasks 表](docs/tables/scan_tasks表.md)
- [术语表](../docs/concepts/addp术语表.md)
- [元数据扫描机制](../docs/spec/addp元数据扫描机制规范.md)
- [数据项探测器](../docs/spec/addp数据项探测器规范.md)
- [元数据 attributes](../docs/spec/addp元数据attributes规范.md)
- [存储引擎路径体系](../docs/spec/addp存储引擎路径体系规范.md)
- [引擎插件接口](../docs/spec/addp引擎插件接口规范.md)
- [引擎能力声明](../docs/spec/addp引擎能力声明规范.md)
- [资源回收](../docs/spec/addp-cleanup体系规范.md)
- [Manager 模块说明](../manager/CLAUDE.md)
