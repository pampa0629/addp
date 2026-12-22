# Common 共享后端模块说明

阅读导航：[重要包](#重要包)、[共享运行能力](#共享运行能力)、[开发规则](#开发规则)、[验证](#验证)、[相关文档](#相关文档)。

## 模块定位

`common/` 是 ADDP Go 后端共享库，承载跨模块复用的 API 响应、客户端、配置、模型、统一执行记录、内容 I/O、目录视图、调度、空间处理、SQL 构建、存储和通用工具。跨模块重复逻辑应优先抽取到这里。

明确 table leaf 的目录解析与事实读取必须使用必需的 `TabularCatalogCallbacks.GetTable` 精确查询；`ListTables` 仅用于显式 branch 枚举，不得作为单表查找的兜底。`ResolvePath` 只返回摘要，字段和主键等详情由 `DescribeEngineCatalogFacts` 获取；关系型插件保留原生权限过滤及系统目录隐藏。

## 重要包

`client.TransferClient` 的当前用户保护核验仅按 HTTP 状态及已声明的稳定错误码保留原因：409/transfer_protection_roles_unavailable 为 ErrRoleOptionIneligible，409/transfer_protection_choice_invalid 为 ErrRoleOptionUnavailable；401/403仍为认证/功能权限拒绝。409必须是有界、无重复键、仅含非空 error/error_code 的严格JSON；未知码或异常协议仅表示核验暂不可用，不猜测角色或方式失效、不转发上游错误正文。Develop的保存与导出消费同一客户端，不缓存资格或借用Service身份。

`common/logger.WithoutSQLValues` 是 ORM 查询日志的统一值过滤器。它保留委托日志器的级别、SQL 结构、耗时和影响行数，在 GORM 格式化前移除绑定参数，且只向日志器提供固定错误类别、错误类型或合法 SQLSTATE；不修改实际数据库错误或绑定值。Meta Backend、Meta Worker 和 Develop 通过 common/logger.RuntimeSQLLogger 统一使用这个过滤器，默认保留错误和慢查询。

平台 MySQL 与 OceanBase 共用 `infra/database/mysql` 方言。开启 GORM `TranslateError` 后，仓储用 `errors.Is` 判断重复键或外键冲突，需要判断具体约束或存储过程信号时使用 `platformmysql.Diagnostic` 及同包的冲突判断函数。只有单一错误链可以指认具体 SQL 错误；同时包含连接异常等多个原因时，向调用方返回原错误。对外沿用通用错误文本，具体业务冲突由模块判定。不要仅凭 SQLSTATE、错误文本或连接中断推断提交结果。实库对照在 MySQL 的 `platform-execution` 和三节点的 `TestOceanBaseCommonRuntime` 运行。

同一次查询需要总数与当前页一致时，使用 `database.ReadSnapshot`。已有事务沿用调用方的隔离级别并保留未提交写入。没有事务时使用短只读可重复读事务。范围、租户、业务排序和授权条件由模块指定。不同 HTTP 请求之间不共享数据库快照。

`common/exportartifact` 独占导出会话、请求摘要和发起用户来源核验实现。派发前保存绑定 execution UUID 与完整请求摘要；仅固定 Transfer 服务经过 owner 专用 Permission 核验后取得发起用户事实。`common/client` 通过 System 活动 Backend 注册信息调用来源接口，禁止客户端自报用户、回调 URL 或传递 User Token。来源只用于 `triggered_by` 与本人观测隔离，不派生执行或数据授权。

```text
common/
├── opaquetoken/    # 用途隔离的 JSON 不透明令牌编解码，领域绑定由调用方校验
├── api/            # 统一响应、错误和 handler 辅助
├── buildinfo/      # Go 服务统一构建身份和健康响应
├── authorization/  # Permission/内置 Role Manifest Schema、共享授权契约及 authtest
├── client/         # System、Meta、Asset、Service 等模块客户端
├── middleware/auth/ # System AuthContext 消费、Gin 上下文注入和租户隔离 helper
├── config/         # .env、部署配置、服务地址、端口检查和时区
├── resourcetree/    # Meta Engine Catalog / item 事实到资源树视图的投影和路径定位纯转换
├── contentio/      # 基于 Go io 的内容 Ref、Reader、Writer、Lister、RangeReader
├── engine/contentadapter/ # engine provider 到 contentio 的适配
├── engine/certification/ # 新引擎正式插件开发前的官方介质与协议认证测试
├── engine/selection/ # Engine capabilities 解析和跨模块选择 helper
├── jsonmap/        # decoded JSON map 通用读取工具
├── execution/      # common.task_executions 统一执行记录模型、仓储和迁移入口
├── format/         # 文件格式、parser / analyzer 及 PMTiles、Raster Mosaic 子域实现
├── models/         # 通用模型、能力声明和跨模块 DTO / 值对象
├── taskprovider/   # TaskProvider capabilities v1 解析和契约校验
├── repository/     # 通用数据库初始化和基础仓储错误映射
├── scheduler/      # 统一 Cron 调度
├── spatial/        # CRS、MVT、WKB、空间转换、PostGIS 空间 SQL 表达式
├── query/          # 查询参数绑定、SQL 副作用分析和跨引擎 SQL 方言
└── secretcipher/   # 跨模块 AES-256-GCM 敏感配置值加解密
```

`common/opaquetoken` 是 Service 查询游标/Feature ID 与 System 日志游标的唯一通用编解码所有者；采用用途派生 AES-GCM，不持有权限、存储边界或领域过期策略。由 `make test` 的 Common `./...` 自动发现。

## 共享运行能力

`execution.ReadCleanupScanReceipt` 沿[Owner原scan基线契约](../docs/spec/addp-cleanup体系规范.md#owner-原-scan-基线与严格影响比对)只读解析当前execute所引用的同Tenant／Owner成功scan回执及父子绑定，不取来源行锁、不读System私表、不裁决当前权限或完整模块集合。Graph消费其模块摘要，System继续独占总摘要与确认；T1与既有生命周期PG主测试覆盖来源拒绝及持来源P锁仍可读取。

### Schema 初始化

`common/schema` 提供 schema 版本发布、模块级迁移互斥与只读校验，不登记业务模块清单。业务模块自行声明版本并由 Backend 执行迁移；Worker 初始化不执行平台 schema DDL。

### 进程指标

`common/processmetrics` 只采 macOS/Linux Go 自身 CPU 累计、当前 RSS 和启动时间。Linux 显式 `cgroup_v2=true` 才读自身组 CPU／内存和内核身份，失败不影响进程采集。启动身份随私有声明登记，组统计不证明容器独占或配额，System／Monitor 分别核层级证明与读取。

`common/config` 解析 `ADDP_PROCESS_METRICS_DEPLOYMENTS`。普通注册与 System Bootstrap 共用 `StartOptional`，仅成功的独立 mTLS 来源发布不可变声明，失败不阻断业务登记。`common/client` 分别授权当前 User 精确读取与后台私有投影，禁机器身份补读。见[固定指标目录](../docs/spec/运行指标与资源查询.md#61-固定指标目录)、[资源查询与预算](../docs/spec/运行指标与资源查询.md#62-资源查询与预算)。

### HTTP 指标

`common/httpmetrics` 按 Go/Gin 实例采请求、失败、秒级耗时直方图及独立并发数。限定路由模板、有限方法、状态与固定传输错误，不读响应正文、身份或完整 URL。5xx、超时、取消、写失败或未恢复异常中断每请求至多计一次失败，4xx 单列状态。

仅经 `modulelifecycle.NewRouter` 接入，复用进程 mTLS 来源。不注册全局指标、不另监听、不参与 Ready。`make test-module MODULE=common GO_ONLY=1` 自动发现 T1，查询、页面与告警按[HTTP 接口质量](../docs/spec/运行指标与资源查询.md#64-http-接口质量分阶段接入)另验。

### 运行日志

`runtimelog` 接收器将不可变模块／角色／节点／实例身份、首次采集时间和最后观测时间写入受控 status 元数据（UTC 微秒精度）；`DiscoverSources` 独立发现历史来源，扫描上限和错误明确标为不完整，`addp.log-sources/v2` 仅发送封闭原因码和实际发现次数，不发送文件路径或错误原文。`runtime-log observe` 向 System 上报目录，向 Monitor 上报健康，独立发送且不上传正文；不能从 EOF 推断业务退出结果。

### 查询保护

查询保护消费当前 Projection v5。Common 负责投影值对象、严格校验、checksum、本地投影存储和查询保护门禁，Security 负责发布事实与 Owner 回执。引擎范围排除、完整重放后初始化和单调回执统一见[查询保护引擎范围与初始化规则](../docs/spec/Security投影同步与出口执行.md#查询保护的引擎范围排除)。Neo4j 的模板与正式查询复用同一不可变只读计划，同引擎纳管而精确 ReadSet 未覆盖时仍拒绝；原 v4 阶段实现与门禁记录见[Security 历史记录](../security/CLAUDE.md#前端验证与失败取证)。

### FalkorDB 业务插件

业务 `falkordb` 插件与 Ontology Infra 分离，使用单端点、连接固定 Redis database 和 `server -> graph` 目录，完整 graph key 是 leaf 名称。共享 openCypher 9 AST 唯一位于 `common/query/cypherread`；Neo4j 保留原生物理数据库／内置函数证明，FalkorDB 在已认证 4.20.6 的原生函数与 GRAPH.RO_QUERY 边界内证明精确目标图。正式查询消费 PreparedGraphQuery 与当前 Projection v5，不由 Develop 按引擎类型跳过保护。`make test-common-falkordb-unit` 和 `make test-common-falkordb` 分别承接 T1 和独占真实 Common／Meta／Develop T2；两者均不操作已有业务图或 Ontology 投影。Graph 领域适配仍须完成全文索引管理权确认，不将基础插件验收冒充 Graph 完整支持。

## 开发规则

- PostgreSQL Catalog 的主键事实必须在仅有表 `SELECT` 权限时仍可完整识别。字段可见性沿用 `information_schema.columns`，主键成员按当前关系 OID 和字段编号从 `pg_catalog.pg_constraint` 读取；不得依赖会隐藏只读账号约束的 `information_schema.table_constraints`，也不得要求补授写权限。只读主键识别和未授权表不可见性由既有 `make test-common-postgres` 门禁验证。

- 新增共享能力必须保持模块边界清晰，避免把某个业务模块的私有逻辑沉淀到 `common/`。
- `common/authorization` 只提供 Permission/内置 Role Manifest Schema、解析/校验、确定性 Catalog Report、发布期聚合 CLI 和共享授权类型；业务 Permission 内容必须留在各 owner 的 `authorization/permissions.yaml`，产品内置 Role 内容必须留在 `system/authorization/builtin_roles.yaml`，不得建立 common 中央业务清单。
- 普通只读共享的有效期模式、UTC 微秒规范化及同参比较由 `common/authorization` 唯一提供纯值契约；它不持有决定、回执或 Grant，不处理当前责任，也不能用于放宽临时接入、管理委派或 Token 期限。
- 普通只读办理的完整历史绑定、受理核清响应及最小签发历史 DTO 由 `common/authorization` 唯一定义。`common/client.SystemFulfillmentClient` 按不可变 Tenant Context 使用 Service Bearer，消费当前调用主体查询、受理、原结果查询／关闭及原参签发／签发历史查询 API；不接受用户 Token、不处理可信业务批准、不决定权限、不保存 Grant，也不自动编排这些请求。签发历史须匹配原编号且时间非零；只有明确 `found=false` 且省略 `grant` 才表示未找到签发记录，HTTP 错误和缺失字段不能转换成未找到。
- `common/jsonmap` 只提供通用 JSON map 读写 helper，不承载 `meta_item.attributes` 规范语义。
- `common/format` 只提供通用格式、type info / format info、parser / analyzer 能力；Meta item 识别、claims / exclusive、`meta_item.full_name` 决策和 attributes 落库构造属于 Meta 模块。
- `common/contentio` 只表达内容定位和 I/O，不依赖 engine，不解析 format，不返回上层 DTO。
- `common/engine/contentadapter` 负责把 engine content provider 适配为 `contentio.Reader` / `Writer`。
- `common/engine/selection` 只按规范化 Engine capabilities 解析和筛选 Engine Instance，不定义 capabilities Schema，也不保存 Engine 事实。
- `common/engine/certification` 承载新引擎官方介质与独立协议认证测试，不登记 `engine_type`，也不作为上层模块可消费能力；认证通过后生产实现仍必须进入独立插件包和正式能力门禁。形成正式插件后，原认证入口继续维护介质及协议证明，不能替代插件 T2／T4。GaussDB 的认证源保存在该 owner 的 `gaussdb/testdata/`，仅复制到仓库外独立临时 Go module 构建；普通 build tag 不能隔离 `go mod tidy` 的依赖扫描，公开驱动固定版本及校验和，协议认证仍在独立 module 验证；Linux amd64／arm64 实库与 Linux／Darwin 四组合构建分别认定。GaussDB 已通过双架构原生准入，正式只读插件阶段允许将固定 gaussdb-go v1.0.0-rc1 纳入 Common，版本和校验和须与认证事实一致；未经正式准入的其他认证驱动仍不得引入 Common go.mod、包图或全仓 workspace。
- `common/resourcetree` 负责把 Meta 已落库的 Engine Catalog / item 事实投影为跨模块资源树视图，并提供 `ResourceLocator` / provider `EngineCatalogPath` 的纯转换能力。
- `common/resourcetree` 不持有 System / Meta client，不主动读取远程服务，不处理租户权限、token、降级策略、扫描或内容读取。
- `common/resourcetree` 中 attributes helper 只服务 `TreeNode.Metadata` 展示摘要，不作为通用 attributes 规范 API，也不写入持久 attributes。
- `common/taskprovider` 只承载 TaskProvider capabilities 的纯解析和规范校验，不访问 System 注册表，不调用 owner 模块，不处理执行调度。
- `common/client` 只放跨服务 HTTP/API 客户端，不作为 infra PostgreSQL `common` schema 的读写入口。
- `common/execution.ManagerProfileReadScope` 独占 Manager 剖析执行的 wire 范围及纯值校验／深拷贝，只表达全配置摘要和完整、规范、同引擎的 1–200 个只读叶子；`NewManagerProfileReadScope` 从不超过 512 KiB 的持久原始 JSON 对象规范化并计算完整摘要，保留 JSON 数字精度，不能从浮点数往返后的 `JSONMap` 补造。共享工厂不解释私有配置、不签发授权、不查询 Grant、不缓存 Allow。System 签发与 Manager 不可变 Provider 计划各自拥有领域事实。`SystemExecutionAuthorizationClient.IssueManagerProfile` 使用本次普通 User 凭据签发，`SystemServiceClient.CheckManagerProfileAccess` 使用当前 Tenant Service 凭据复核真实执行租约；固定路径不跟随重定向、不自动重试，只接受最小响应，不泄漏上游正文或凭据。Manager 生产采样接线仍须单独验证。
- 同一进程、同一机器身份的业务客户端复用一个 `OAuthServiceTokenSource`。平台和各租户分开缓存，独立机器身份不共用。缓存锁不覆盖 HTTP 签发，单个来源仍按原预算串行申请。等待者可取消，唤醒后重新检查有效期、已配置的授权版本及限流预算。同一上下文、同一版本的并发申请共享本次签发错误，取消的请求不替其他请求决定结果。不重放业务写入。
- `common/client.MetaClient` 只接受 `ServiceTokenProvider`，按 Tenant 使用 Fosite Client Credentials Grant 获取短期 Service Access Token，并且只发送 `Authorization: Bearer`。不得恢复 User Token 代传、`X-Internal-API-Key`、`X-Tenant-ID` 或可变 Tenant setter。
- `common/dataitem/authorizationfacts` 独占 Meta 授权资源事实 wire、严格校验和确定性边界摘要；独立为轻量纯值包，不依赖父包的识别器、format 或引擎实现，不持有 Meta 落库模型、Grant 或权限裁决。`MetaClient.ReadAuthorizationFacts` 使用唯一的有界批量 POST（1—64 个精确指纹），单项消费也提交一个指纹；按序核对每项事实／显式缺失，不保留原单项 GET。它使用不可变 Tenant Service Context，限制响应大小、拒绝重定向、POST 重放和畸形响应，不缓存许可或泄漏依赖正文。
- `common/client.SystemServiceClient` 只接受同时支持 Tenant 与 Platform 的 `ServiceTokenSource`。Tenant 调用必须先通过不可变 `WithTenantID` 选择 Context；模块注册（含可选 TaskProvider 声明）和心跳使用显式 Platform Token；所有业务请求只发送 Bearer。
- 唯一显式人类适配方法 `GetEngineAccessHandlingScope` 使用请求作用域的当前 User Bearer 读取 System 办理范围，不保留或替换为该客户端的 Service 凭据，不在 401 时改用机器重试。调用方先核验 User AuthContext，再核对返回的 Tenant、Engine 和操作人完整来源。Bearer 语法复用 `middleware/auth.CanonicalBearerToken`；提取 Token 不等于认证或授权。
- 每个调用 Meta 的模块必须使用独立 Confidential OAuth Client 和 Service Principal；调用前通过不可变 `WithTenantID` 选择该 Principal 的有效 Tenant Membership。
- `common` schema 中的共享表应按领域归入 `common/<domain>`，由领域包提供模型、仓储和 `EnsureStore`，仅 System Backend 在就绪前调用公共 schema 的迁移，其他进程只读验证版本；执行记录必须复用 `common/execution.TaskExecution`、`common/execution.TaskExecutionRepository` 和 `common/execution.EnsureStore`。
- API 响应优先复用 `common/api`。
- 用户 Bearer Token 统一调用 System `/api/v1/system/auth/context`；业务模块不通过 `/users/me` 验证 Token，不自行解析 JWT。
- `common/query` 负责参数绑定、SQL 副作用分析与共享查询。分析能力见[引擎插件规范](../docs/spec/addp引擎插件接口规范.md#数据库无关分析计算契约)及[分析计划与编译](../docs/spec/providers/分析计划与编译.md)，空间能力归 `common/spatial`。
- MySQL 读取集合与输出血缘共用 Dolthub Vitess AST，非递归 CTE 在分析树内按作用域展开；执行保持原 SQL。只接受已证明无副作用的函数，展开受节点和深度预算限制；计算输出按表达式所依赖的全部字段产生 derived bindings，跨非递归 CTE／派生表／UNION ALL 保留来源和派生标记，不得清为空映射或伪造直通绑定；只有已证明无字段值依赖的常量、参数和 count(*) 可为空。受保护派生输出由既有共享保护门禁拒绝。 标量子查询、DEFAULT 等尚无完整字段证明的表达式保留全部读取 source 并标记 opaque，不保留部分映射或伪称无字段依赖。
- `common/engine/plugin.PreparedQuery` 是普通查询唯一的执行计划边界；Provider 必须从同一计划提供 `Analysis()`、`EngineReadScope()`、`ReadSet()` 与一次性 `Execute()`；未证明完整引擎范围时显式返回 `ErrQueryEngineReadScopeUnresolved`，不能用空范围代替。共享计划缓存并深拷贝范围，精确 ReadSet 不得越过已证明的上界；当前 Projection v5 与共享门禁先验证完整同步，再按可信引擎范围排除无关保护；未知范围保留精确判断，Owner 不得直接调用 `ExecuteSQL()`，也不得另行解析查询语义或依赖。生产搬运的 `QueryReadSessionProvider` 和现有表写入 `TableResultProvider` 也必须消费这一个不可变计划；SQL Provider 通过共享的 SQL PreparedQuery 消费边界取回已绑定请求，不得二次绑定或另建执行路线。字段诊断只有在 `schema_coverage=complete` 时才能断言不存在；暂未实现完整读取集合的方言必须返回 `ErrQueryReadSetUnresolved`。
- `common/config` 承载部署配置读取和进程启动辅助；模块端口事实必须来自各模块已加载的配置，不维护第二张模块默认端口表。
- `common/secretcipher` 只承载跨模块敏感配置值的 AES-256-GCM 加解密，不承载 IAM、Permission 或业务字段识别。
- `common/dataprotection` 只承载 Security 与参与 Owner 共享的保护投影契约、校验、确定性算法和存量 payload 一次性协议转换，不读写 Security 业务事实；通用本地投影存储的 DDL、有序迁移、结构校验和迁移锁只允许在 `common/dataprotection/projectionstore` 定义，Owner 不得复制或扩展私有列。Owner 可注入事务变化屏障，使派生结果收敛与投影 cursor 原子提交，但屏障实现和派生业务语义仍归 Owner。
- `projectionstore.PrepareTableProtection` 与查询保护复用字段角色选项解析和精确消费校验，显式接收请求作用域选择；空选择使用默认保护，非空选择逐批复核当前投影与资格期限，来源未命中或角色／修订失效拒绝输出。真实角色事实与 execution/attempt/lease 的核验属于消费 Owner，共享层不按任务创建人推断资格。原生选择的 SQLite 与真实 PostgreSQL 回归由 Common Go 和既有 `--test projection-store` 入口发现；Transfer 的业务接入和验收范围见其 CLAUDE。
- `exportartifact` 的角色专用会话只保存源 locator／字段选项引用，并将本次用户 Transfer 执行授权事实纳入请求摘要；Get/Open 必须由 Owner 提供当前用户核验回调，没有回调拒绝交付。默认会话不增加角色依赖。Common 不长期保存角色快照或用户令牌，也不把会话发起人 User ID 当作执行权限。
- 数据保护拦截的具体原因必须保留为 `common/dataprotection` 或 Provider 的类型化错误链，不能解析错误正文猜测到期、敏感计算或数据权限。`common/execution` 统一映射受控诊断 reason，Owner 只补充实际阶段和稳定错误码；闭合原因与共享中英文展示见[执行监控规范](../docs/spec/tasks/执行监控.md)。未证明具体原因保留通用保护提示，不改变任何保护决定或补造历史事实。
- 空间能力不要默认几何字段名为 `geom`，应通过元数据或调用方参数传入。
- `common/dataprotection/projectionstore.InflightReads` 是 Owner 本进程按 Tenant 追踪在途保护读取的唯一计数实现；Begin 必须先于保护门禁，幂等 end 必须覆盖最终输出。Owner 仍负责持久 cursor 刷新、跨进程有效 execution lease 核对和回执；计数不产生资源授权。
- `projectionstore.CaptureVersion/CommitVersion` 是数据库内派生提交的唯一保护版本边界；复用持久 checkpoint 锁，在同一锁下读取版本和事实、核验版本并执行 Owner 事务回调。采样和外部 I/O 不进入事务；Owner 仍负责提交时的有效期校验、结果保护和 lease 核验，版本不产生资源授权。真实 PostgreSQL 锁竞争及首次并发初始化由既有 `make test-common-postgres` 自动发现。
- 运行验证需换载共享实现时，按[开发服务生命周期规范](../docs/spec/addp开发服务生命周期与构建身份规范.md)由获授权会话执行 `./scripts/dev/restart.sh -all`。仅改文档无需重启。

`NewFilePublicationProvider` 独占完整单文件的新建发布，普通 `CreateContent` 不提供原子命名发布承诺。NFS 通过目标同目录的操作专属短期文件 准备完整字节，执行 owner 保存私有回执及原派发状态后才能消费无覆盖 LINK。准备未知、发布未知和独立清理分别表达；句柄不作授权身份。确定性门禁沿 `make test-common-nfs-unit`；原生协议沿独占 Hosted Linux 的 `make test-common-nfs-publication`，不启动个人服务、不以夹具整体销毁替代业务清理事实。System 放行、发起人权限、Runtime 限时及成果初始 Grant 的接线按授权规范另行验证，不能以 Provider 通过代替全链路验收。

NFS `OpenContent` 的实际读取器通过可选 `ReadSessionEvidence` 返回同一会话的规范 file leaf 来源集合：首次 I/O 前冻结 typed target，成功打开原句柄后才附带，返回深拷贝且关闭后保留。内部字符串读取与 range 不产生此证明；来源闭包不等于字节消费完成、内容快照或许可，不改变 Meta/System 授权边界。沿上述 NFS T1 与原生 T2 门禁验证。

### 分析计划与 SQL 编译

Model 从 Meta 取结构，生成中立 Plan 与冻结 AnalyticalPlanPackage。Service 派生参数和输出，使用注册编译器，禁拼接指标 SQL。`common/query/plan` 管类型化 DAG、严格 JSON、语义和指纹。`common/engine/plugin` 的 `engine/plugin/analytical*.go` 定义开放编译、物理绑定、冻结包与内部结果检查。

| 维护入口 | 职责 |
| --- | --- |
| `query/plan/result.go` | 原结果根后加过滤、keyset、稳定排序、limit+1 与投影。运行值独立绑定，隐藏保留稳定键。共用原参数、节点与表达式预算，不裁原节点或断言。 |
| `query/sqlcompile/relations.go`、`query/sqlcompile/expression.go` | 依赖序编译，ScanDialect 核完整 SourceBinding 和字段类型。递归复用 plan.AnalyzeExpression，按作用域映射列，引擎编码与精确比较。 |
| `query/sqlcompile/integer.go`、`query/sqlcompile/arithmetic.go` | 共享生成无损整数转换与违例，原生只供转换／截断语法。ArithmeticDialect 精确十进制工作区处理整数加减乘与 decimal 四则，拆乘积、按精确余数舍入商，不靠会话设置或引擎名单。 |
| `query/sqlcompile/conditional.go`、`query/sqlcompile/result.go` | CASE/COALESCE 只报已求值分支错误，补值不吞错。EvaluationCheck 独立于业务 Assertion。ResultDialect 在同一查询组合检查、独立断言和结果根，禁止外加分页。 |
| `calendar.go`、`date_buckets.go`、`text.go` | 严格校验日期、月初及偏移。CalendarDialect 保日号，越界裁至月末。只生成有界相交月，空、反向或超限单独检查。文本沿 Literal，原生只裁十进制尾零、固定 ISO 日期。 |

`query/sqlcompile/instance_probe.go` 复用共享编译器，原生 `analytical_instance.go` 同连接／事务核版本和编码。InstanceCapabilitiesResolver 据认证报告投影能力，静态模板不声明。engine/selection 按能力与生命周期选择。PG、MySQL、TiDB 各注册编译器，由 RelationalCompiler 组合原生组件。

执行桥将 CompiledQuery 来源私传只读事务。AnalyticalSQLExecutionValidator 锁结构、复核实例与字段。PreparedQuery 核不可变请求，一次 Execute 消费检查并规范类型。三库门禁共用 `query/sqlcompile/conformance` 及 AnalyticalRelations 的 ResultRequest 矩阵，夹具不另写编译器。`make test-common-postgres` 验结果协议。`make test-go` 与现有 Go CI 自动发现 Common `./...`。

## 验证

**查询输出保护**　Manager、Develop、Service、Transfer 经 `projectionstore.PrepareQueryProtection` 绑定同一 PreparedQuery。按[读取集合与输出血缘](../docs/spec/providers/查询运行与联邦执行.md#读取集合与输出血缘)保留逻辑 ReadSet／OutputLineage。

- PostgreSQL `query_output_rewrite.go` 只绑定一次物理输出。绑定失败禁止执行原查询，未接校验的原子写表桥拒绝转换计划。Execute 与事务游标交付前同验，保留 SQLResultField、偏移与事务证据。
- 普通单表可混合直接列、别名、`*` 和 `别名.*`，结果名唯一，逐副本保护。一层分页包装按基表和内层投影顺序展开内外星号，只改最外层内容，保留原值筛选、排序和分页。别名／序号排序保留原表达式。拒绝多层、JOIN、CTE 或计算混合通配符，拒绝 DISTINCT、分组、集合操作和受保护派生表达式。只读非递归 SELECT CTE 内部及未受保护的具名展示表达式不改写。
- 同计划展开并锁结构，含零行也核名称、顺序、原生类型、NULL 属性和精度。变化即拒。字符串前后掩码、固定替换和移除按参数绑定。SM3 与非字符串固定值留在共享 Go 阶段，不装数据库函数或扩展。消费私有异常标志后同步从 Rows、Columns、`QueryResult.Fields` 删除标志及移除列。保留真实输出类型和 precision/scale，禁止从源字段或 Go 值推断。

Common Go T1 自动发现。`make test-common-postgres COMMON_POSTGRES_TEST_ARGS="--test query-read-set"` 及默认完整门禁对照数据库和 Go 算法，覆盖缺字段、Unicode、NULL、JOIN、排序分页、超 JS 安全整数 NUMERIC 与字段声明、源不变及精确清理。比较同请求普通与游标输出、一次消费、拒绝无部分批次，缺 PASS 或跳过即失败。`dataprotection/conformance` 以正式保护存储和原生计划对照四 Owner 混合算法、Manager／Develop 原值授权、历史预览与撤销。T2 不替代 Hosted T4。

冻结验证由原工作区传 `--source-root <源码 checkout>`，只接收本仓 main 祖先且 Common 身份匹配的版本。Infra 归属、实际端口与库名限制仍由原工作区核验。

MySQL 共用上述绑定与校验。可证明来源的直接列和别名保留原生数值、源字段排序与参数绑定。拒绝文本字面量、复杂表达式和未证明算法。`make test-common-mysql-data-protection` 验 MySQL 8 与 Go 等价及四 Owner 算法和授权。`COMMON_MYSQL_TEST_ARGS=--local-disposable` 使用固定镜像、原生健康检查和随机回环端口，不接触 Business MySQL，退出清理精确数据库、容器与卷。

```bash
make test-module MODULE=common GO_ONLY=1
ADDP_TEST_MYSQL_PASSWORD=<disposable-mysql-password> make test-common-mysql-data-protection
```

## 相关文档

- [Common README](README.md)
- [调度器](scheduler/README.md)
- [文件格式](format/README.md)
- [空间处理](spatial/README.md)
- [共享模块介绍](../docs/concepts/addp共享模块介绍.md)
