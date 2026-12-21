# ADDP 术语表

用 `⌘F` 或 `Ctrl+F` 搜索中文名、英文名或接口标识，点击词组查看定义和对应规范。实际验收范围见[分层验收与证据](../spec/addp测试与验收规范.md)。

[引擎与资源](#引擎与资源) · [格式与内容](#格式与内容) · [元数据与检索](#元数据与检索) · [目录与质量](#目录与质量)

[标准与模型](#标准与模型) · [查询与消费](#查询与消费) · [剖析与预览](#剖析与预览) · [身份与凭据](#身份与凭据)

[数据授权与保护](#数据授权与保护) · [任务与执行](#任务与执行) · [同步与变更捕获](#同步与变更捕获) · [工作流与空间计算](#工作流与空间计算)

[栅格与水文](#栅格与水文) · [智能体与语义](#智能体与语义) · [配置与运行](#配置与运行) · [观测与告警](#观测与告警)

[命名约定](#命名约定) · [核心概念关系](addp核心概念关系图.md) · [文档总览](../README.md)

<a id="资源与数据项"></a>

## 引擎与资源

| 词组 | 中文名与原名 |
| --- | --- |
| [登记与连接](glossary/引擎与资源.md#登记与连接) | 引擎 `engine`、RustFS 对象存储 `RustFS`、引擎实例概况 `Engine Instance Overview`、引擎注册展示分组 `engine registration group`、引擎连接版本 `Engine Connection Version`、引擎实例 `Engine Instance`、引擎实例原生产品版本 `Engine Server Version` |
| [引擎状态与绑定](glossary/引擎与资源.md#引擎状态与绑定) | 引擎生命周期状态 `engine lifecycle state`、引擎连通性观测 `engine connectivity observation`、引擎选择项 `engine selection option`、可用引擎候选 `available engine candidate`、存储引擎绑定 `storage engine binding`、任务绑定状态 `task binding status`、外部产物放弃 `external artifact abandonment` |
| [工作流与存储接入](glossary/引擎与资源.md#工作流与存储接入) | 工作流直接存储接入能力 `Workflow storage access`、工作流执行私有文件 `Workflow private files`、引擎运行时描述 `Engine Runtime Descriptor`、工作流运行时整体就绪 `Workflow Runtime readiness` |
| [文件系统与键空间](glossary/引擎与资源.md#文件系统与键空间) | FTP 文件引擎 `FTP Engine`、显式 FTPS `Explicit FTPS`、SSH 文件传输协议 `SFTP`、HDFS 引擎 `HDFS Engine`、WebHDFS 接口 `WebHDFS`、键值存储引擎族 `key_value engine family`、键空间目录叶子 `keyspace catalog leaf`、键值数据类型 `key_value data type` |
| <a id="关系型引擎实例"></a>[关系型引擎实例](glossary/引擎与资源.md#关系型引擎实例) | Oracle 引擎 `Oracle Engine`、OceanBase 引擎 `OceanBase Engine`、openGauss 引擎 `openGauss Engine`、瀚高引擎 `HighGo Engine`、KingbaseES 引擎 `KingbaseES Engine`、达梦 DM8 引擎 `DM8 Engine`、TiDB 引擎 `TiDB Engine` |
| <a id="存储格式资源身份与引擎目录"></a>[存储格式、资源身份与引擎目录](glossary/引擎与资源.md#存储格式资源身份与引擎目录) | SuperMap 工作空间 `SuperMap workspace`、SuperMap UDB 数据源 `SuperMap UDB datasource`、文件地理数据库 `File Geodatabase`、Microsoft Access 数据库 `Microsoft Access Database`、个人地理数据库 `Personal Geodatabase` |
| [资源树与版本](glossary/引擎与资源.md#资源树与版本) | 资源节点 `node`、资源树 `resource tree`、资源树搜索 `resource tree search`、资源 `resource`、资源并发版本 `resource concurrency version`、集合修订版本 `collection revision` |
| [原生目录与消息分区](glossary/引擎与资源.md#原生目录与消息分区) | 引擎目录 `Engine Catalog`、引擎目录路径 `EngineCatalogPath`、Catalog 枚举读取单元 `Catalog enumeration read unit`、引擎目录条目 `EngineCatalogEntry`、引擎目录根 `EngineCatalogRoot`、引擎目录分支 `EngineCatalogBranch`、引擎目录叶子 `EngineCatalogLeaf`、消息主题 `topic`、消息分区 `partition`、引擎目录事实 `EngineCatalogFacts`、叶子数量摘要 `LeafCount` |
| [数据项与定位](glossary/引擎与资源.md#数据项与定位) | 内容 `content`、CAD 数据项 `CAD data item`、数据项 `data item`、元数据项 `meta item`、项类型 / 叶子术语 `item_type`、逻辑全名 / 语义路径 `full_name`、资源定位符 `ResourceLocator`、定位符 `locator` |
| <a id="elasticsearch-索引与记录集合"></a>[Elasticsearch 索引与记录集合](glossary/引擎与资源.md#elasticsearch-索引与记录集合) | Elasticsearch 索引 `Elasticsearch index`、字段映射 `Mapping` |

<a id="数据类型与格式"></a>

## 格式与内容

| 词组 | 中文名与原名 |
| --- | --- |
| [类型、格式与布局](glossary/格式与内容.md#类型格式与布局) | 数据类型 `data type`、文件格式 `format`、内容布局 `layout`、Iceberg 表目录 `Iceberg REST Catalog`、整体范围归属 `whole scope ownership`、声明式嵌套字段 `declared nested field` |
| <a id="声明式嵌套字段"></a>[探测与扩展](glossary/格式与内容.md#探测与扩展) | 探测器 / 探测 `detector`、定长二进制声明 `fixed binary declaration`、格式身份 `format identity`、格式探测 `format detection`、格式描述符 `FormatDescriptor`、格式插件 `FormatPlugin`、外部格式插件（可独立交付的格式实现）、格式能力诊断快照 `FormatCapabilitySnapshot` |
| [网格与地图](glossary/格式与内容.md#网格与地图) | 网格切片预览 `grid slice preview`、GRIB 气象场消息 `GRIB field message`、矢量瓦片集 `vector tile set`、PMTiles |
| [照片定位与静态轨迹](glossary/格式与内容.md#照片定位与静态轨迹) | 拍摄位置 `capture location`、GPS 接收机时间 `GPS receiver time`、设备静态轨迹预览 `static device trajectory preview`、GPS 移动方向 `GPS direction of movement`、GPS 图像方向 `GPS image direction`、GPS 目的地点 `GPS destination point`、GPS 测量方式 `GPS measurement mode`、GPS 精度衰减因子 `GPS DOP`、GPS 水平定位误差 `GPS horizontal positioning error` |
| [三维模型与点云](glossary/格式与内容.md#三维模型与点云) | 三维模型数据 `model_3d`、Collada 三维交换格式 `Collada / DAE`、3DS 三维模型格式 `3DS`、3ds Max 原生场景格式 `MAX`、SketchUp 原生模型格式 `SKP`、SuperMap Global Model `SGM`、点云数据 `point_cloud`、高斯泼溅数据 `gaussian_splat` |
| [内容读写与引用](glossary/格式与内容.md#内容读写与引用) | 单文件无覆盖发布 `new file publication`、信息提供者 `info provider`、内容读取器 `content reader`、存储引用 `storage ref`、内容引用 `contentio.Ref`、内容读取器 `contentio.Reader`、内容列举器 `contentio.Lister`、内容状态 `contentio.Stat`、相关引用 `format.RelatedRef`、相关引用集合 `[]format.RelatedRef`、原生游标 `NativeCursor` |
| <a id="能力与读取"></a>[能力与坐标系](glossary/格式与内容.md#能力与坐标系) | 能力 `capability`、官方介质技术夹具 `official-media technical fixture`、官方驱动执行边界 `official-driver execution boundary`、空间能力 `spatial`、WGS84 经纬坐标系 `OGC:CRS84`、CRS 定义转换 `CRS definition conversion` |

<a id="元数据与扫描"></a>

## 元数据与检索

| 词组 | 中文名与原名 |
| --- | --- |
| [属性、版本与指纹](glossary/元数据与检索.md#属性版本与指纹) | 元数据属性 `attributes`、数据项指纹 `item fingerprint`、源版本 `source version`、依赖快照 `dependency snapshot`、访问定位索引 `access index`、内容哈希 `content hash` |
| [血缘关系与事实](glossary/元数据与检索.md#血缘关系与事实) | 数据血缘 `lineage`、血缘关系证据 `lineage observation`、血缘当前投影 `lineage projection`、血缘执行事实 `lineage facts`、血缘采集器 `lineage collector` |
| <a id="扫描深度采集范围与授权"></a>[扫描深度、采集范围与授权](glossary/元数据与检索.md#扫描深度采集范围与授权) | 基础扫描 `basic scan`、深度扫描 `deep scan`、租户集中元数据采集 `centralized metadata collection`、元数据查看授权 `metadata viewing authorization`、目录新建授权 `directory create grant`、节点范围授权 `node scope grant`、精确目标采集 `exact-target collection`、完整范围采集 `full-scope collection`、初始引擎管理范围 `initial engine management scope` |
| [扫描状态与计数](glossary/元数据与检索.md#扫描状态与计数) | 扫描深度 `scan depth`、已扫深度 `scanned depth`、扫描状态 `scan status`、最近成功扫描时间 `scanned at`、强制扫描 `force scan`、精确行数 `exact row count`、估算行数 `estimated row count` |
| [目标、来源与调度](glossary/元数据与检索.md#目标来源与调度) | 扫描目标 `scan target`、触发方式 `trigger type`、扫描来源 `scan source`、扫描选择器 `ScanSelector`、扫描范围 `ScanScope`、扫描任务定义 `ScanTask`、扫描调度继承 `scan schedule inheritance`、独立扫描调度 `independent scan schedule`、内容引用组 `ref group` |
| [检索索引与投递](glossary/元数据与检索.md#检索索引与投递) | 数据检索 `data retrieval`、全文索引 `full-text index`、技术元数据搜索投影 `technical metadata search projection`、数据内容搜索投影 `content search projection`、持久索引投递记录 `persistent index delivery record`、索引投递关联标记 `index delivery correlation` |
| <a id="检索与向量化"></a>[检索与向量化](glossary/元数据与检索.md#检索与向量化) | 检索候选 `retrieval candidate`、检索续查游标 `search continuation cursor`、检索内部序号 `search ordinal`、RRF 待定状态 `RRF pending state`、检索观察标记 `search observation tag`、向量化 `vectorization`、向量化结果 `embedding result`、向量化任务 `embedding task` |

<a id="企业目录与资产"></a>

## 目录与质量

| 词组 | 中文名与原名 |
| --- | --- |
| [目录身份与专业来源](glossary/目录与质量.md#目录身份与专业来源) | 企业资源目录 `Enterprise Catalog`、Catalog 模块 `Catalog module`、企业资源目录条目 `CatalogEntry`、业务域总览 `domain overview`、企业目录推荐继任项 `recommended CatalogEntry successor`、企业目录组件 `CatalogComponent`、企业目录来源绑定 `Catalog Source Binding`、专业关系视图 `professional relation view` |
| [个人标记、集合与治理](glossary/目录与质量.md#个人标记集合与治理) | 企业目录条目标记 `Catalog Entry Mark`、企业目录集合 `Catalog Collection`、企业目录来源状态 `catalog source status`、企业目录治理状态 `catalog governance status`、已编目资源视图 `curated resource view`、目录治理缺口 `catalog governance gap`、责任治理任务 `responsibility governance task`、目录批量分配 `catalog batch assignment` |
| [条目生命周期与可见性](glossary/目录与质量.md#条目生命周期与可见性) | 撤销编目 `withdraw curation`、认证 `certification`、撤销认证 `withdraw certification`、弃用 `deprecation`、撤销弃用 `withdraw deprecation`、已弃用条目责任移交 `deprecated responsibility transfer`、重新认证 `recertification`、企业目录可见性 `catalog visibility` |
| [资产分类与归属](glossary/目录与质量.md#资产分类与归属) | 资产目录 `Asset Directory`、资产分类 `AssetCategory`、资产归类 `asset category assignment` |
| <a id="数据质量"></a>[数据质量](glossary/目录与质量.md#数据质量) | 数据校验任务 `Data Validation Task`、质量记录键 `quality record key`、已接受的质量异常 `accepted quality exceptions`、质量规则 `quality rule`、规则身份 `rule key`、逻辑表结构约束 `logical table structural constraints`、质量规则定义 `QualityRule`、质量规则修订 `quality rule revision`、跨表断言 `relational assertion` |
| [方案、执行与问题](glossary/目录与质量.md#方案执行与问题) | 质量规则编码 / 质量方案编码 `quality stable code`、方案检查项 `quality plan check item`、质量检查方案 `QualityPlan`、质量目标绑定 `quality target binding`、质量目标作用域 `quality target scope`、质量检查 `quality check`、规则通过率 `quality score`、质量问题 `quality issue` |

<a id="数据标准"></a>

## 标准与模型

| 词组 | 中文名与原名 |
| --- | --- |
| [适用范围与业务术语](glossary/标准与模型.md#适用范围与业务术语) | 业务域 `business domain`、标准适用范围 `standard scope`、标准稳定编码 `standard stable code`、标准分类 `standard category`、标准文本类型 `standard text type`、业务术语 `business glossary`、术语数据元关联 `glossary element association`、业务术语修订 `business glossary revision` |
| [数据元、码值与度量](glossary/标准与模型.md#数据元码值与度量) | 数据元 `data element`、数据元修订 `data element revision`、值域 `value domain`、连续值域 `range value domain`、源声明枚举 `declared enumeration`、源声明映射 `declared map`、码值集 `code set`、码值集修订 `code set revision`、码值项 `code item`、度量类别 `measurement category`、计量单位 `measurement unit` |
| <a id="标准文档候选与正式化"></a>[标准文档、候选与正式化](glossary/标准与模型.md#标准文档候选与正式化) | 标准文档修订 `standard document revision`、标准提炼批次 `standard extraction`、标准提炼候选 `standard extraction candidate`、标准候选编码命名空间 `standard candidate code namespace`、标准提炼候选聚合视图 `standard extraction candidate group view`、标准提炼候选族视图 `standard extraction candidate family view`、标准候选族裁决事件 `standard candidate family decision event`、标准候选正式化 `standard candidate formalization`、标准提炼候选比对 `standard extraction candidate comparison`、标准提炼证据 `standard extraction evidence` |
| [修订、映射与符合性](glossary/标准与模型.md#修订映射与符合性) | 标准修订状态 `standard revision status`、当前生效标准修订 `effective standard revision`、归属业务域 `owning domain`、标准映射 `standard mapping`、标准符合性评估 `standard conformance assessment`、数据字典 `data dictionary` |
| [概念与逻辑模型](glossary/标准与模型.md#概念与逻辑模型) | 业务实体模型 `business entity model`、概念实现映射 `concept realization mapping`、逻辑表 `logical table`、维度建模 `dimensional modeling`、维度历史策略 `slowly changing dimension (SCD)`、维度层级 `dimension hierarchy` |
| [模型目标与建表](glossary/标准与模型.md#模型目标与建表) | 退回草稿 `Return to draft`、逻辑表物理目标 `logical table physical target`、逻辑表建表任务 `logical table table-creation task`、逻辑表目标表删除 `logical table physical target deletion` |
| [指标定义与实现](glossary/标准与模型.md#指标定义与实现) | 指标定义 `metric definition`、指标定义依赖 `metric definition dependency`、指标实现 `metric implementation`、指标明细结果 `metric detail result`、定向重叠率 `directional overlap` |

<a id="数据项模型目标与查询"></a>

## 查询与消费

相关词组另见[数据项与定位](glossary/引擎与资源.md#数据项与定位)和[模型目标与建表](glossary/标准与模型.md#模型目标与建表)。

| 词组 | 中文名与原名 |
| --- | --- |
| [参数与查询准备](glossary/查询与消费.md#参数与查询准备) | 查询几何值 `query geometry value`、查询参数 `query parameter`、关系查询参数 `relation query parameter`、已准备查询 `PreparedQuery`、查询分析 `QueryAnalysis`、模式覆盖度 `schema coverage`、查询定义检查器 `QueryDefinitionChecker` |
| [读取集合与会话](glossary/查询与消费.md#读取集合与会话) | 查询读取集合 `QueryReadSet`、实际读取会话来源证据 `ReadSessionEvidence`、查询读取会话 `query read session`、行粒度 `row grain`、原始记录导出 `raw record export` |
| [分析计划与编译](glossary/查询与消费.md#分析计划与编译) | 分析计算逻辑计划 `analytical logical plan`、分析计算来源绑定 `analytical source binding`、分析计算编译器 `analytical compiler`、分析计算计划包 `analytical plan package` |
| [服务授权](../spec/addp数据服务消费与数据应用规范.md#94-服务统一授权模型) | 服务负责人 `service owner`、服务管理者 `service manager`、服务管理权 `service management permission`、服务调用权 `service invocation permission`、服务来源读取授权 `service source read grant` |
| [服务身份与版本](glossary/查询与消费.md#服务身份与版本) | 服务调用入口 `published service ingress`、服务引擎 `serving engine`、已发布服务版本 `published service`、查询服务定义并发版本 `query service definition version`、查询服务计算契约版本 `query service contract version`、服务依赖 `service dependency`、可复用开发成果 `reusable development artifact`、任务草稿 `task draft`、任务版本 `task revision`、任务运行环境 `task environment`、任务发布记录 `task release` |
| [输出与分页](glossary/查询与消费.md#输出与分页) | 字段引用 `field ref`、可查询字段路径 `queryable field path`、输出契约快照 `output contract snapshot`、查询服务 `query service`、查询服务发布版本 `query service revision`、结构化查询请求 `structured query request`、稳定排序键 `stable order key`、查询游标 `query cursor` |
| <a id="服务消费与数据应用"></a>[服务消费与数据应用](glossary/查询与消费.md#服务消费与数据应用) | Workbench 模块 `Workbench module`、服务消费描述 `Service Consumer Descriptor`、文本包含 `text contains`、查询服务命名参数 `query service named parameter`、服务引用 `ServiceReference`、数据应用组件 `Data Application Component`、字段呈现规则 `Field Presentation`、数据应用 `Data Application` |
| [发布、联动与展示](glossary/查询与消费.md#发布联动与展示) | 应用发布修订 `Application Revision`、应用参数预设 `Application Parameter Preset`、应用参数名称来源 `Application Parameter Display Source`、选择绑定 `Selection Binding`、应用展示模式 `Application Display Mode`、应用刷新策略 `Application Refresh Policy`、应用呈现区块 `Application Presentation Sections` |

<a id="数据探查与剖析"></a>

## 剖析与预览

| 词组 | 中文名与原名 |
| --- | --- |
| [剖析结果与范围](glossary/剖析与预览.md#剖析结果与范围) | 数据剖析 `data profiling`、数据剖析结果 `data profile`、剖析执行 `profiling execution`、剖析模式 `profile mode`、剖析数据范围 `profile data scope`、条件剖析 `conditional profiling`、剖析观察 `profile observation` |
| <a id="预览下载导出与保存结果"></a>[预览、下载、导出与保存结果](glossary/剖析与预览.md#预览下载导出与保存结果) | 预览 `preview`、下载 `download`、导出 `export`、保存结果 `save result`、导出会话 `export session` |
| [快显与瓦片缓存](glossary/剖析与预览.md#快显与瓦片缓存) | 快显 `quick view`、预览状态 `preview state`、矢量瓦片缓存 `vector tile cache`、矢量瓦片缓存结果 `vector tile cache result`、矢量瓦片缓存生成任务 `vector tile cache generation task`、矢量瓦片集生成任务 `vector tile set generation task` |
| [派生任务与产物](glossary/剖析与预览.md#派生任务与产物) | Manager 数据任务工作区 `Manager data task workspace`、Manager 生成任务定义 `Manager generation task definition`、派生变体 `artifact variant`、产物状态 `artifact state`、已有结果动作 `existing result action`、预览派生产物任务 `preview artifact task`、预览派生产物 `preview artifact`、PPTX 静态 PDF 预览 `PPTX static PDF preview`、Document Workflow 运行时 `Document Workflow`、派生数据 `derived data` |

<a id="身份与授权"></a>

## 身份与凭据

| 词组 | 中文名与原名 |
| --- | --- |
| [身份域与成员关系](glossary/身份与凭据.md#身份域与成员关系) | 身份与访问管理 `IAM`、平台管理身份域 `Platform Realm`、租户 `Tenant`、用户 `User`、用户级安全锁 `User Security Lock`、本地账号 `Local Account`、外部身份 `External Identity`、租户成员关系 `Tenant Membership`、授权主体 `Principal` |
| [服务身份与认证](glossary/身份与凭据.md#服务身份与认证) | 服务主体 `Service Principal`、服务账号 `Service Account`、API 消费方 `API Consumer`、API 消费凭据 `API Consumer Credential`、认证方式 `Authentication Method`、认证保证等级 `Authentication Assurance Level (AAL)` |
| [角色与组织](glossary/身份与凭据.md#角色与组织) | 权限 `Permission`、角色 `Role`、源数据授权办理员 `Source Data Authorizer`、数据架构师 `Data Architect`、引擎生命周期操作员 `Engine Lifecycle Operator`、角色分配 `Role Assignment`、部门 `Department`、项目组 `Project Group` |
| [平台管理与应急](glossary/身份与凭据.md#平台管理与应急) | 平台三员 `Platform Three Administrators`、平台管理员模式 `Platform Administrator Mode`、平台管理员变更 `Platform Administrator Change`、管理员凭据恢复 `Administrator Credential Recovery`、紧急访问授权 `Break-glass Grant`、平台统计查看者 `Platform Statistics Viewer` |
| <a id="离线管理员恢复"></a>[离线管理员恢复](glossary/身份与凭据.md#离线管理员恢复) | 恢复编号（Attempt ID）、提交编号（Submission ID）、恢复完成回执、结果核清 |
| <a id="oauth会话与令牌"></a>[OAuth、会话与令牌](glossary/身份与凭据.md#oauth会话与令牌) | 外部 OAuth 客户端 `External OAuth Client`、OAuth 授权请求 `OAuth Authorization Request`、OAuth 授权范围 `OAuth Scope`、用户访问令牌 `User Access Token`、刷新令牌族 `Refresh Token Family`、浏览器认证会话 `Browser AuthSession`、浏览器资源访问票据 `Browser Resource Access Ticket`、浏览器会话能力 Cookie `Browser Session Capability Cookie` |
| [委托与运行时身份](glossary/身份与凭据.md#委托与运行时身份) | Notebook Kernel 能力令牌 `Notebook Kernel Capability Token`、Notebook 会话授权 `Notebook Session Authorization`、Notebook 表扫描 `Notebook Table Scan`、受委托访问令牌 `Delegated Access Token`、运行时服务主体 `Runtime Service Principal` |

<a id="授权来源办理与核清"></a>

## 数据授权与保护

| 词组 | 中文名与原名 |
| --- | --- |
| [授权关系与精确边界](glossary/数据授权与保护.md#授权关系与精确边界) | 资源授权 `Resource Grant`、上传新数据初始使用权 `initial use grant for uploaded data`、产出数据初始使用权 `initial use grant for produced data`、源数据授权关系 `source data authorization relation`、源数据授权权威 `source data authorization authority`、源数据授权目标 `source data authorization target`、数据项授权边界 `data item authorization boundary`、授权边界摘要 `authorization boundary hash`、精确原生对象边界 `exact native object boundary` |
| [责任、批准与办理](glossary/数据授权与保护.md#责任批准与办理) | 业务授权决定 `business authorization decision`、授权办理接受 `authorization fulfillment acceptance`、授权办理受理回执 `authorization fulfillment receipt`、自动办理核清 `automatic fulfillment reconciliation`、业务责任建立依据 `business responsibility establishment evidence`、授权办理 `authorization fulfillment`、引擎授权管理委托 `engine access management delegation`、接入授权主体 `onboarding authorization authority` |
| [访问规则与上下文](glossary/数据授权与保护.md#访问规则与上下文) | 资源策略 `Resource Policy`、资源访问规则 `Resource Access Rule`、显式拒绝 `Explicit Deny`、授权上下文 `AuthContext` |
| <a id="任务执行授权"></a>[任务执行授权](glossary/数据授权与保护.md#任务执行授权) | 执行效果 `Execution Effect`、引擎访问范围 `Engine Access Scope`、内部任务范围 `Internal Task Scope`、执行受众 `Execution Audience`、执行授权 `Execution Authorization`、资源回收引擎连接裁决 `cleanup engine connection decision`、导入暂存来源 `Import Staging Source`、任务授权主体 `Task Authorization Subject` |
| <a id="数据安全与隐私保护"></a>[数据安全与隐私保护](glossary/数据授权与保护.md#数据安全与隐私保护) | 数据安全模块 `Security module`、专业资源引用 `professional resource reference`、敏感数据类型 `SensitiveDataType`、安全分类 `SecurityClassification`、安全等级 `SecurityGrade`、检测能力 `DetectorCapability`、检测器绑定 `Detector`、推荐定义方案 `definition profile` |
| [纳管、评估与策略](glossary/数据授权与保护.md#纳管评估与策略) | 保护纳管 `ProtectionEnrollment`、保护目标快照 `protection target snapshot`、敏感发现 `SensitiveFinding`、敏感发现质量摘要 `SensitiveDiscoveryQualitySummary`、资源安全评估 `ResourceSecurityAssessment`、保护基线 `ProtectionBaseline`、保护策略 `ProtectionPolicy` |
| [原值授权与角色选择](glossary/数据授权与保护.md#原值授权与角色选择) | 原值访问申请 `ProtectionAccessRequest`、临时原值授权 `ProtectionExemption`、保护投影 `ProtectionProjection`、角色可选脱敏方式 `role-selectable masking method`、脱敏方式选择 `masking method selection`、保护引擎范围 `protection engine scope`、查询访问引擎范围 `query engine read scope`、保护有效期 `protection validity` |
| <a id="结构化字段保护算法"></a>[结构化字段保护算法](glossary/数据授权与保护.md#结构化字段保护算法) | 保护效果 `protection effect`、动态遮盖 `dynamic masking`、抑制 `suppression`、保护算法 `protection algorithm` |

## 任务与执行

| 词组 | 中文名与原名 |
| --- | --- |
| [任务定义与调度](glossary/任务与执行.md#任务定义与调度) | 任务 `Task`、空间任务 `spatial task`、任务定义 `task definition`、任务语义身份 `task semantic identity`、任务自身调度 `owner task schedule`、编排调度 `orchestration schedule`、任务类型 `task type`、任务提供者 `TaskProvider` |
| [工作器、监督与租约](glossary/任务与执行.md#工作器监督与租约) | 执行工作器 `execution worker`、执行监督器 `execution supervisor`、Owner 调度器 `owner scheduler`、运行时队列 `runtime queue`、执行尝试 `execution attempt`、执行租约 `execution lease`、业务截止时间 `business deadline`、后台运行实例心跳 `background runtime heartbeat`、投递器 `dispatcher`、维护循环 `maintenance loop` |
| [执行、取消与核清](glossary/任务与执行.md#执行取消与核清) | 执行记录 `TaskExecution`、取消意图 `cancellation intent`、外部效果待核清 `effect reconciliation hold`、原生图目标身份 `native graph target identity`、资源回收完成回执 `cleanup completion receipt`、执行显示语言 `execution display language`、任务最近执行 `latest task execution` |
| [执行视图、绑定与来源](glossary/任务与执行.md#执行视图绑定与来源) | 模块级执行列表 `module-wide execution list`、领域执行详情 `domain execution detail`、任务绑定模块 `task owner module`、任务绑定引用 `owner ref`、计划触发时间 `planned run time`、来源任务 ID `source task id`、父执行 ID `parent execution id`、一次性执行 `ad-hoc execution` |
| <a id="租户任务执行诊断"></a>[租户任务执行诊断](glossary/任务与执行.md#租户任务执行诊断) | 执行观测 `execution observation`、执行读取范围 `execution read scope`、执行过程事件 `execution event`、执行失败诊断 `execution failure diagnostic` |
| <a id="cleanup-与生命周期"></a>[Cleanup 与生命周期](glossary/任务与执行.md#cleanup-与生命周期) | 系统级资源回收 `cleanup`、资源回收协调方 `cleanup coordinator`、资源回收执行方 `cleanup executor`、资源回收请求 `cleanup request`、资源回收结果 `cleanup result`、引擎删除影响评估 `engine deletion impact assessment`、影响摘要指纹 `impact digest`、标准引用删除屏障 `standard reference deletion guard`、归属模块 `owner module`、物理产物 `physical artifact`、生命周期事件 `lifecycle event` |

## 同步与变更捕获

| 词组 | 中文名与原名 |
| --- | --- |
| [同步边界与目标应用](glossary/同步与变更捕获.md#同步边界与目标应用) | 执行边界 `execution boundary`、装载方式 `load mode`、水位游标 `watermark`、CDC 初始化 `CDC bootstrap`、目标应用方式 `apply mode`、同步主状态 `sync state` |
| [变更来源与事件](glossary/同步与变更捕获.md#变更来源与事件) | 数据库变更捕获 `CDC`、Oracle 数据库变更捕获 `Oracle CDC`、ArcGIS SDE 逻辑变化源 `ArcGIS SDE logical change source`、变化原始记录 `ChangeRecord`、统一变化事件 `ChangeEvent`、业务 Kafka 引擎 `business Kafka Engine`、基础设施 Kafka `Infra Kafka` |
| [捕获健康与风险](glossary/同步与变更捕获.md#捕获健康与风险) | CDC 消息缓冲观测 `CDC buffer observation`、CDC 任务风险观测 `CDC task risk observation`、CDC 性能告警窗口 `CDC performance alert window`、CDC 捕获健康观测 `CDC capture health observation`、捕获位点 `capture position`、源恢复窗口 `source recovery window`、源事务压力 `source transaction pressure` |
| [提交、恢复与重放](glossary/同步与变更捕获.md#提交恢复与重放) | 已提交位置 `committed position`、运行时会话 `runtime session`、运行时租约 `runtime lease`、应用身份 `apply identity`、目标应用账本 `target apply ledger`、恢复执行 `resume`、死信记录 `dead-letter record`、历史重放 `replay` |

<a id="工作流与算子"></a>

## 工作流与空间计算

| 词组 | 中文名与原名 |
| --- | --- |
| [工作流与执行位置](glossary/工作流与空间计算.md#工作流与执行位置) | 工作流加工过程视图 `workflow processing view`、ADDP 算子 `ADDP Operator`、工作流运行时 `Workflow Runtime`、AI Workflow 运行时、GeoPython Workflow 运行时 `GeoPython Workflow`、Business Spark 集群 `Business Spark Cluster`、内置 Spark 运行时 `Built-in Spark Runtime`、联邦查询运行时 `Federated Query Runtime`、运行时引擎 `Runtime Engine`、数据源引擎 `Source Engine`、工作流定义 `workflow_def` |
| [算子契约与参数](glossary/工作流与空间计算.md#算子契约与参数) | 公开算子规范 `Public Operator Spec`、执行输入契约 `execution input contract`、执行输出契约 `execution output contract`、执行参数覆盖 `execution parameter override`、查询参数定义 `query parameter definition`、查询参数绑定 `query parameter binding`、Develop 适配规范 `Develop Adapter Spec`、运行时算子规范 `Runtime Operator Spec`、工作流访问计划 `Workflow Access Plan` |
| <a id="计算会话与运行时"></a>[计算会话与运行时](glossary/工作流与空间计算.md#计算会话与运行时) | 受控计算会话 `Managed Compute Session`、Notebook 交互会话 `Notebook Interactive Session`、Notebook 原生引擎门面 `Notebook Native Engine Facade`、SuperMap iObjects C++、SuperMap 工作流运行时 `supermap_workflow`、SuperMap SDX+ for PostGIS、SuperMap SDX+ for PostgreSQL |
| [几何、量测与边界](glossary/工作流与空间计算.md#几何量测与边界) | 面内点 `interior point`、几何质心 `geometric centroid`、凸包 `convex hull`、最近平面距离 `nearest planar distance`、平面几何量测 `planar geometry measurement`、顶点提取 `vertex extraction`、多部拆分 `multipart split`、轴对齐坐标边界 `axis-aligned coordinate bounds`、外包矩形 `envelope`、最小外接矩形 `minimum-area bounding rectangle` |
| [拓扑检查与连通性](glossary/工作流与空间计算.md#拓扑检查与连通性) | 线交检查 `line point intersection check`、线内自交 `isolated line self-intersection check`、节点提取 `exact endpoint node extraction`、链路合并 `exact attribute-constrained line merging`、连通分组 `line connected-component grouping`、面连通分组 `polygon connected-component grouping`、交点打断 `exact point intersection splitting`、重合规整 `exact line overlap normalization` |
| [吸附、延伸与异常检查](glossary/工作流与空间计算.md#吸附延伸与异常检查) | 参考吸附 `reference vertex snapping`、端点吸附 `dangling endpoint snapping`、线端延伸 `dangling line extension`、线内自叠 `line self-overlap checking`、面叠检查 `polygon overlap checking`、面缝检查 `polygon gap checking`、悬点检查 `dangling endpoint checking` |
| <a id="面分组融合"></a>[面分组融合](glossary/工作流与空间计算.md#面分组融合) | 融合几何 `polygon group dissolve` |
| <a id="面图层联合分区"></a>[面图层联合分区](glossary/工作流与空间计算.md#面图层联合分区) | 联合叠加 `polygon union overlay` |

## 栅格与水文

| 词组 | 中文名与原名 |
| --- | --- |
| [栅格数据与成果](glossary/栅格与水文.md#栅格数据与成果) | 栅格数据集对象 `RasterDataset`、栅格切片 `raster tiling`、栅格切片集合 `RasterTiles`、栅格成果 `RasterArtifact`、栅格引用 `RasterRef` |
| <a id="栅格运行资源治理"></a>[栅格运行资源治理](glossary/栅格与水文.md#栅格运行资源治理) | 栅格运行资源策略 `raster runtime resource policy`、租户栅格额度 `raster tenant quota` |
| [采样、密度与转换](glossary/栅格与水文.md#采样密度与转换) | 点位栅格采样 `raster point sampling`、沿线栅格采样 `raster line sampling`、米制圆形线密度 `metric circular line density`、米制四次线核密度 `metric quartic line kernel density`、分类栅格转面 `raster polygonization`、矢量栅格化 `vector rasterization` |
| [分区、邻域与距离](glossary/栅格与水文.md#分区邻域与距离) | 栅格分区统计 `raster zonal statistics`、栅格邻域统计 `raster focal statistics`、栅格中位数滤波 `raster median filtering`、栅格众数滤波 `raster modal filtering`、矢量分区统计 `vector zonal statistics`、矢量面分区面积加权统计 `vector zonal area-weighted statistics`、栅格邻近距离 `raster proximity`、OIF 三波段组合评分 `optimum index factor` |
| <a id="分类处理栅格成果与地形指标"></a>[分类处理、栅格成果与地形指标](glossary/栅格与水文.md#分类处理栅格成果与地形指标) | 分类栅格连通斑块编号 `raster connected-component labeling`、分类栅格蚕食 `raster nibbling`、分类栅格边界清理 `raster boundary cleaning`、分类栅格小斑块筛除 `raster sieve`、分类栅格细化 `raster thinning` |
| [地形与水文指数](glossary/栅格与水文.md#地形与水文指数) | DEM 单观察点可视域 `DEM viewshed`、DEM 填洼 `DEM depression filling`、地形湿度指数 `topographic wetness index (TWI)`、水流功率指数 `stream power index (SPI)`、DEM 三维表面积统计 `DEM triangulated surface area`、DEM 基础地形分析 `DEM terrain analysis` |
| [曲率与邻域地形指标](glossary/栅格与水文.md#曲率与邻域地形指标) | DEM 平均曲率 `DEM mean curvature`、DEM 剖面曲率 `DEM profile curvature`、DEM 切向曲率 `DEM tangential curvature`、DEM 平面曲率 `DEM plan curvature`、DEM 地形位置指数 `DEM topographic position index (TPI)`、DEM 地形崎岖度 `DEM terrain ruggedness index (TRI)`、DEM 地形粗糙度 `DEM terrain roughness` |
| <a id="d8-水文分析"></a>[D8 水文分析](glossary/栅格与水文.md#d8-水文分析) | D8 流向 `D8 flow direction`、D8 汇流累积 `D8 flow accumulation`、D8 汇流面积 `D8 contributing area`、D8 加权汇流累积 `D8 weighted flow accumulation`、D8流长 `D8 flow length`、D8 下游流长 `D8 downstream flow length`、D8 上游最长流长 `D8 longest upstream flow length`、D8 到河网沿流距离 `D8 distance to stream` |
| [汇水区与河网](glossary/栅格与水文.md#汇水区与河网) | D8 到河网相对高程 `height above nearest drainage (HAND)`、D8 汇水分区 `D8 drainage basins`、D8 指定汇水点汇水区 `D8 specified-outlet watershed`、D8 增量子汇水区 `D8 incremental subcatchments`、D8 Strahler 河流分级 `D8 Strahler stream order`、D8 Shreve 河流量级 `D8 Shreve stream magnitude`、D8 河段编号 `D8 stream link`、D8 河网转矢量线 `D8 stream vectorization` |

<a id="智能体能力与交互"></a>

## 智能体与语义

| 词组 | 中文名与原名 |
| --- | --- |
| [智能体运行与交互](glossary/智能体与语义.md#智能体运行与交互) | Agent Harness、智能体计划 `Agent Plan`、回答阶段 `Answer phase`、智能体运行时 `Agent Runtime`、智能体运行 `AgentRun`、智能体检查点 `AgentCheckpoint`、智能体运行步骤 `AgentRunStep`、智能体草稿引用 `AgentDraftRef`、智能体运行事件 `AgentRunEvent`、结果引用 `ResultRef`、交互请求 `Interaction` |
| [技能、工具与表现](glossary/智能体与语义.md#技能工具与表现) | ADDP 技能 `ADDP Skill`、ADDP 工具 `ADDP Tool`、工具清单 `Tool Manifest`、工具适配器 `Tool Adapter`、表现描述 `Presentation`、Agent 用户交互协议 `AG-UI`、Agent 到用户界面协议 `A2UI`、A2UI 界面单元 `A2UI Surface` |
| [评测与发布](glossary/智能体与语义.md#评测与发布) | 智能体评测场景 `Agent Evaluation Scenario`、智能体评测报告 `Agent Evaluation Report`、智能体发布评测基线 `Agent Release Evaluation Baseline` |
| <a id="ai-推理"></a>[AI 推理](glossary/智能体与语义.md#ai-推理) | AI 推理运行时 `AI Inference Runtime`、交互式影像分割 `interactive image segmentation`、AI 推理运行时引擎实例 `AI Inference Runtime Engine Instance`、模型服务模板 `Provider Template`、模型提供方连接 `Provider Connection`、离线模型包 `Offline Model Package`、模型部署 `Model Deployment`、模型档案 `Model Profile`、场景绑定 `Scenario Binding` |
| [输入与凭据](glossary/智能体与语义.md#输入与凭据) | 输入资源解析与确认 `Input Resource Resolution`、资源查询引用 `Resource Query Reference`、推理凭据 `inference credential` |
| <a id="知识图谱"></a>[知识图谱](glossary/智能体与语义.md#知识图谱) | 业务图引擎 `business graph engine`、图谱索引管理范围 `graph index management`、本体实体类型 `ontology entity type`、节点展示字段 `node display property` |
| <a id="领域本体"></a>[领域本体](glossary/智能体与语义.md#领域本体) | 领域本体 `domain ontology`、平台能力语义 `platform capability semantics`、平台本体 `platform ontology`、平台能力目录 `platform capability catalog`、语义来源引用 `semantic source reference`、条件取证路径 `condition evidence path`、租户领域语义 `tenant domain semantics`、运行时业务事实 `runtime business fact` |
| [本体修订、绑定与求值](glossary/智能体与语义.md#本体修订绑定与求值) | 本体类 `ontology class`、本体修订 `ontology revision`、本体数据绑定 `ontology data binding`、语义投影 `semantic projection`、分类规则 `classification rule`、语义上下文 `semantic context` |

<a id="配置管理"></a>

## 配置与运行

| 词组 | 中文名与原名 |
| --- | --- |
| [配置作用域与密钥](glossary/配置与运行.md#配置作用域与密钥) | 部署配置 `deployment configuration`、基础设施运行配置 `infrastructure runtime configuration`、密钥配置 `secret`、平台配置 `platform configuration`、租户配置 `tenant configuration`、配置所有者 `configuration owner` |
| [策略、管理与快照](glossary/配置与运行.md#策略管理与快照) | 查询策略 `query policy`、快显策略 `quick view policy`、配置定义 `configuration definition`、有效配置 `effective configuration`、配置管理入口 `configuration management entry`、配置快照 `configuration snapshot` |
| <a id="模块注册与运行"></a>[模块注册与运行](glossary/配置与运行.md#模块注册与运行) | 模块化单体 `modular monolith`、模块定义 `module definition`、模块运行租约 `module runtime lease`、服务组运行预期 `service group expectation`、后端启动失败 `backend startup failure`、进程存活状态 `process liveness`、模块就绪状态 `module readiness`、模块注册生命周期状态 `module registration lifecycle state`、模块可路由状态 `module routability`、模块声明 `module declaration`、模块运行实例 `module runtime instance` |
| [进程采集与主机身份](glossary/配置与运行.md#进程采集与主机身份) | 进程采集声明 `process metrics declaration`、开发进程采集计划 `development process metrics plan`、进程 CPU 核占用 `process CPU core equivalent`、进程驻留内存 `process resident memory`、自身控制组观测 `self cgroup observation`、实例离线判定时间 `instance offline determination time`、登记主机 `registered host`、运行环境主机名 `runtime hostname`、宿主节点名 `host node name`、宿主节点 IP `host node IPs` |
| [可路由实例与快照](glossary/配置与运行.md#可路由实例与快照) | 模块启用状态 `module enabled state`、可路由 Backend `routable backend`、模块注册表修订号 `module registry revision`、模块路由快照 `module routing snapshot` |
| <a id="平台审计归档"></a>[平台审计归档](glossary/配置与运行.md#平台审计归档) | 事务审计事件、平台审计归档、归档检查点、分段基线、封段检查点、存证完整性、保留保护、长期控制证据、只读到期计划、独立日志接收回执、接收序号 |

<a id="平台运行观测"></a>

## 观测与告警

| 词组 | 中文名与原名 |
| --- | --- |
| <a id="平台运行观测2026-10-04-已确认目标待实施"></a>[纳管、发现与部署](glossary/观测与告警.md#纳管发现与部署) | 纳管节点 `managed host node`、主机接入清单 `host admission manifest`、引擎部署 `engine deployment`、引擎监控启用 `engine monitoring enabled`、引擎部署来源清单 `engine deployment inventory`、部署发现快照 `deployment discovery snapshot`、CDC 基础设施组件 `CDC infrastructure component`、部署关联 `deployment association` |
| [来源与监测范围](glossary/观测与告警.md#来源与监测范围) | PostgreSQL 观测快照 `PostgreSQL observation snapshot`、Redis 观测快照 `Redis observation snapshot`、MinIO观测身份 `MinIO observation identity`、监测目标 `monitoring target`、自动采集范围 `automatic collection scope`、观测能力 `observability capability`、资源观测 `resource observation`、资源时段对比 `resource period comparison` |
| [主机与磁盘](glossary/观测与告警.md#主机与磁盘) | 节点 CPU 忙碌率 `node CPU busy percentage`、系统平均负载 `system load average`、磁盘吞吐观测 `disk throughput observation`、磁盘 IO 时间观测 `disk IO timing observation`、网络吞吐观测 `network throughput observation` |
| <a id="主机-tcp-当前连接数"></a>[主机 TCP 当前连接数](glossary/观测与告警.md#主机-tcp-当前连接数) | tcpCurrEstab |
| [文件系统容量](glossary/观测与告警.md#文件系统容量) | 块设备容量观测 `block device capacity observation`、文件系统挂载观测 `filesystem mount observation`、文件系统可用容量使用率 `filesystem available-capacity usage`、文件系统 inode 观测 `filesystem inode observation`、文件系统容量告警 `filesystem capacity alert` |
| [服务质量与追踪](glossary/观测与告警.md#服务质量与追踪) | 服务质量指标 `service quality metric`、HTTP 接口质量 `HTTP interface quality`、入口请求速率 `ingress request rate`、分布式追踪 `distributed trace`、执行追踪引用 `execution trace reference`、追踪因果关联 `trace link`、追踪保留决策 `trace retention decision`、观测调用关系 `observed call relationship` |
| <a id="模块服务运行日志"></a>[模块服务运行日志](glossary/观测与告警.md#模块服务运行日志) | 运行日志、平台运行告警、日志链路观测、投递探针、企业微信通知渠道、手动重投 |
| <a id="未登记实例的运行日志"></a>[未登记实例的运行日志](glossary/观测与告警.md#未登记实例的运行日志) | 未登记实例的运行日志 |
| [执行告警与通知](glossary/观测与告警.md#执行告警与通知) | 观测信号 `observation signal`、执行运行指标 `execution runtime metric`、告警事件 `alert incident`、告警生命周期事件 `alert event`、告警通知 `alert notification`、告警规则 `alert rule`、通用执行告警 `generic execution alert`、通知路由 `notification route` |
| [投递、测试与重投](glossary/观测与告警.md#投递测试与重投) | Webhook 目标 `webhook destination`、Webhook 投递 `webhook delivery`、Webhook 测试投递 `webhook test delivery`、Webhook 手动重投 `webhook manual retry`、邮件目标 `email destination`、邮件投递 `email delivery`、邮件测试投递 `email test delivery`、邮件手动重投 `email manual retry` |

## 命名约定

概念文档优先使用中文术语，首次出现时按需标注英文。

- **数据项与目录**　概念层使用“数据项”。`meta_item`、`item_id` 和 `node_id` 表达 Meta 持久身份，`node` 表达树结构。引擎实时探查使用 `EngineCatalog*`，既有 `catalog_paths` 由引擎上下文限定。`Catalog`、`CatalogEntry` 专指企业资源目录。
- **用户界面与 Notebook**　展示引擎原生名称，如 Schema、数据库、Bucket、目录、Collection。Notebook 公开方法、参数与返回值沿用原生术语，目录根、分支、Meta 实体及门面内部契约留在实现层。`resource` 仅作展示泛称，不用 `resource_*` 代替明确身份。
- **类型与格式**　`data type` 称数据类型，`format` 称文件格式或格式，`detector` 称探测器或探测。文件识别见[数据项探测器规范](../spec/addp数据项探测器规范.md)。空间、时间、统计、提取、语义、分区和索引均为横切能力。
- **信息与内容**　格式接口用 `info provider` 表达信息提供者，用 `content reader` 表达内容读取器。引擎插件的 Provider 按[插件接口规范](../spec/addp引擎插件接口规范.md)命名。
- **扫描深度**　请求深度用 `scan_depth`，已完成深度用 `scanned_depth`。不再使用 `scan_level`、`deep state`、`refresh_policy` 或 `if_stale`。
