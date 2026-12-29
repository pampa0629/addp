# ADDP 数据服务消费与数据应用规范

本文维护 Service 消费契约和 Workbench 数据应用边界。[统一授权模型](#94-服务统一授权模型)与[服务来源读取授权](#95-服务来源读取授权)是已确认、待分阶段实施的目标规范。核查现有行为请看[实现差异与迁移验收](../plan/Service统一授权迁移与验收.md)。真实 BI Connector 与其他未闭合验收见[后续专题][doc3]。

常用入口：[创作与运行](#21-创作端与运行端) · [领域模型](Workbench组件与应用模型.md#五领域模型) · [消费描述与目录](#六service-consumer-descriptor-与-consumer-catalog) · [动态参数](#七动态参数与查询) · [渲染体系](Workbench渲染与交互.md#八渲染体系) · [权限与身份](#九权限与身份) · [契约变化](#十契约变化) · [验证与维护](#十二验证入口与维护)。

## 一、消费范围

- Service 发布类型化输入、输出与执行契约。发布者预览用于验证服务定义。
- Workbench 创作、发布和运行可复用的数据应用。
- Catalog 建立企业目录身份，Asset 组合、发布资产并履约，Portal 提供发现与打开入口。
- System 管理用户身份、OAuth Client 和 API Consumer Credential。浏览器、外部 BI 与获准的数据面客户端的身份规则见[权限与身份](#九权限与身份)及[外部 BI 消费服务契约][doc4]。

## 二、核心定位

工作台（Workbench）的模块和数据库 schema 均为 `workbench`。Console 创作端走 `/workbench`，后端前缀为 `/api/v1/workbench`，OAuth Client 与 Service Principal 用 `addp-workbench`。

Manager 负责原始数据浏览、连接与下载，Develop 负责 SQL、Notebook 和算子开发，Model 负责逻辑模型、物化结构与计算结果发布，Standard 定义指标口径。Service、Workbench、Catalog、Asset、Portal 与 System 的消费职责见[消费范围](#一消费范围)。

查看、筛选和刷新属于在线消费。昂贵或周期性计算交由上游任务和 Orchestrator，Workbench 只读取发布后的服务，不充当 TaskProvider。

### 2.1 创作端与运行端

| 界面 | 正式入口 | 集成方式 |
| --- | --- | --- |
| Workbench 创作端 | `/workbench/...` | Console iframe 模块 |
| Data Application 运行端 | `/data-apps/:application_id` | Console 当前 origin 下的独立顶层页面 |

本节导航：[入口与身份](#211-入口身份与模块归属) · [画布与预览回写](#212-画布联动与预览回写) · [组件创建与复用](#213-组件创建复用与复制)。

#### 2.1.1 入口、身份与模块归属

创作端以 Console 外层 URL 为公开路由事实源，iframe 经 common-frontend navigation bridge 同步同一 canonical path。standalone 用于开发验证。运行端按应用 ID 读取当前有效 Revision，支持全屏和 wallboard，无 Console 管理导航。

两端共用 Workbench Backend、领域模型和 Browser AuthSession。System 只登记模块运行实例，应用发布不创建模块、OAuth Client、API Consumer 或凭据。浏览器身份见[用户交互](#91-用户交互)。

#### 2.1.2 画布、联动与预览回写

画布点击只改变选择状态，标题、说明和布局写入同一草稿。参数联动须显式绑定源组件、结果字段和目标参数，提交前展示刷新范围，取消不改草稿。字段别名与字段名并列，传递原始值。

“设为应用初始值”只在完整性、必填项、Descriptor 与值域校验通过后写入草稿 `default_value`，显式保存才持久化。预设、结果、游标、视角和已发布 Revision 不受影响。预览隔离、退出清理和共享画布职责见[保存前整页预览](Workbench渲染与交互.md#89-保存前整页预览)与[运行恢复][doc1]。

#### 2.1.3 组件创建、复用与复制

首个组件由用户选择数据源、字段、必填输入和展示类型，字段与输入能力来自 Descriptor，不按名称推断共享参数或联动。空间入口复用[空间探索向导](Workbench渲染与交互.md#86-通用空间数据应用组合)，服务、字段或操作符变化时清除对应选择和旧结果，展示布局调整不重查。

复用 Application Parameter 时，试查使用其初始值，确认后只写既有 Parameter Binding。候选、联动和复制均按完整绑定关系校验类型、选项和选择绑定，复制生成新组件 ID 并预填查询、展示和绑定，不生成新的 Selection Binding。服务推荐图表、表格和地图仅来自 Descriptor 输出能力，确认后写入普通组件表单，仍走现有契约校验。

## 三、通用业务边界

领域样例与实现隔离。组件以 [ServiceReference](#62-稳定引用与-catalogentry-边界) 绑定服务，由 Descriptor 决定输入和展示能力。业务表名、URL、键以及时间或空间字段由具体服务声明，Workbench 不直读 Model、PostgreSQL 或 Develop execution。

Outdoor 矩阵验证稳定绑定、动态参数、cursor 及表格、图表和地图。刷新与变更分别按[契约变化](#十契约变化)处理。

### 3.1 异构验收服务的范围

Business MySQL 场景 `commerce-order-analysis` 用固定只读 SQL JOIN 既有 `business` 的 `customers`、`orders` 及确定性样例。禁止建结果表、查询时写表或复制 Outdoor 物化链。

排除姓名、电话、邮箱、地址等个人信息，仅输出下列字段。

| 字段 | 类型重点 | 用途 |
| --- | --- | --- |
| `order_no` | string、非空 | 稳定排序键和 cursor |
| `customer_code` | string | 非敏感客户业务标识 |
| `city` | string | 等值筛选 |
| `membership_level` | string | 等值或集合筛选 |
| `status` | string | 等值或集合筛选 |
| `total_amount` | decimal | 金额格式化和 Chart measure |
| `payment_method` | string | 分类展示 |
| `ordered_at` | timestamp | 时间范围筛选和 Chart dimension |
| `shipped_at` | nullable timestamp | 空值和时间格式化 |
| `active_customer` | boolean | 布尔筛选和展示 |

验收按上表验证动态筛选、MySQL cursor 分页与 Table 标量格式，Chart 直接显示订单维度和金额，不在浏览器聚合。无 SpatialInfo 时 Map 不可选。CSV、权限和执行审计复用 Outdoor 路径；修改消费契约须阻断旧组件自动查询。

最小矩阵覆盖 Outdoor 的 MongoDB 治理、上游物化、指标与空间结果，以及本例 MySQL 固定 SQL 的关系型明细。Spark、ClickHouse 和 Oracle 在范围外。

## 四、与 BI 和大屏的关系

### 4.1 与 BI 的关系

Workbench 消费已发布服务。连接管理、多表 JOIN、清洗、自由 SQL、计算字段、指标语义、OLAP Cube 与物化留在上游。第三方 BI 见[外部 BI 消费服务契约][doc4]。

### 4.2 与大屏的关系

大屏沿用同一应用，按[展示模式](Workbench组件与应用模型.md#55-单页-wallboard-展示模式)与[刷新策略](Workbench组件与应用模型.md#56-wallboard-应用刷新策略)运行。轮播、深色主题和专用大屏 renderer 尚待实现。

## 五、领域模型

创作时确定组件、数据源、联动和应用版本，发布后按冻结定义运行。

<a id="51-explore-session"></a><a id="52-component-参数与查询配置"></a><a id="53-data-application"></a><a id="531-聚合component-与创作范围"></a><a id="532-草稿修订与并发"></a><a id="533-用户-api-与创建校验"></a><a id="534-运行授权与资产衔接"></a><a id="54-组件联动与受控下钻设计"></a><a id="541-受控下钻的首期边界"></a><a id="542-renderer-与-workbench-runtime-的职责"></a><a id="543-保存与校验"></a><a id="55-单页-wallboard-展示模式"></a><a id="56-wallboard-应用刷新策略"></a><a id="57-wallboard-应用呈现区块"></a><a id="58-data-application-资产运营指标评估"></a><a id="59-外部-bi-消费服务契约"></a><a id="592-python-service-consumer-sdk"></a><a id="510-application-parameter-preset"></a>[Workbench组件与应用模型](Workbench组件与应用模型.md)

## 六、Service Consumer Descriptor 与 Consumer Catalog

### 6.1 消费描述职责

Service 以白名单 DTO `addp.service_consumer/v1` 公开消费事实，结构以 DTO 与 Swagger 为准。

| 字段 | 消费含义 |
| --- | --- |
| `schema_version` | Descriptor 协议版本 |
| `ref` | Service owner 的稳定引用。类型为 `query \| graph \| tile \| registered`，`service_id` 为聚合根正整数 ID |
| `operations` | 执行操作及协议 |
| `input_contract` | 参数、字段筛选、排序、分页与空间查询 |
| `output_contract` | 类型、字段及空间、图等结构事实 |
| `contract_fingerprint` | 消费者可见的输入、输出及操作契约摘要，普通数据刷新不改变它 |
| `service_version` | Service 发布修订与 cursor 绑定 |

投影排除执行计划、查询语言、Engine、物理路径、连接、管理配置、凭据和未列入白名单的 `data_config`。Workbench 按结构事实选择 renderer，Descriptor 不含 `presentation_capabilities`。

### 6.2 稳定引用与 CatalogEntry 边界

Workbench 的 `service_ref` 采用以下 ServiceReference，旧通用 Owner ResourceRef 不再用于该字段。

| 引用 | owner | 用途 |
| --- | --- | --- |
| `ServiceReference {service_type, service_id}` | Service | 精确解析 Consumer Descriptor 并执行在线服务 |
| `catalog_entry_id` | Catalog | 表示服务或数据应用的企业目录身份、语义和治理关系 |
| `asset_component.catalog_entry_id` | Asset | 将一个或多个已目录化对象组合为可发布资产 |

Workbench 运行不以 Catalog 可达为前提。Service 或 Workbench 资源后续进入企业目录时，由 Catalog 建立来源绑定，但 Catalog 不接管 Service 的执行定位。

`service_name` 仅是人可读名称和部分协议路径标识，不是 Data Application Component 的身份引用。服务删除后重新创建同名服务必须产生新 `service_id`，已有 Component 继续显示原服务不可用，不得自动改绑。

### 6.3 服务类型扩展

Query Service 和 Tile Service 已提供第一版真实 Descriptor。Graph、Registered 以及 Tile 的逐用户申请投影仍按下表的后续范围扩展；扩展时先由 Service 发布真实 Descriptor 和执行协议，再由 Workbench/一张图按 `service_type + contract` 适配。

| 服务类型 | 输入 | 输出 | Workbench 后续适配 |
| --- | --- | --- | --- |
| Query Service | `structured_query` | `tabular` / `spatial_tabular` | table / chart / map |
| Graph Query Service | 图查询强类型输入 | `graph` / `tabular` | graph / table |
| Tile / OGC Service | 图层、范围、级别 | `tile` | map |
| Registered Service | 协议特定 | 协议特定 | 专用 adapter |

“通用”表示共用发现、引用、授权和 Descriptor 信封，不表示所有服务必须共用一种请求和响应。

### 6.4 Service Consumer Catalog 与唯一 API

Workbench 经消费控制面枚举当前可执行服务并读取 Descriptor。

```text
GET /api/v1/service/consumer/services
GET /api/v1/service/consumer/services/:service_type/:service_id
```

列表只返回轻量摘要，详情返回完整 Descriptor。列表过滤参数固定为 `search`、`service_type`、`output_kind`、`page`、`page_size`，使用平台管理列表的标准分页响应。`service_type` 路径参数只接受上述四个稳定枚举，`service_id` 只接受正整数。

列表在 `total` 与分页前过滤，详情复用相同 owner 判定。当前目录限本 Tenant 持有 `service.data_read.execute` 的用户和启用了 REST Query operation 的 `active` 服务。私有查询服务还须按[调用资格](#94-服务统一授权模型)逐项限定。列表、按 ID 读取 Descriptor 和实际执行共用服务范围，禁止管理列表分页后再过滤、N+1 或另建 ACL。目录命中不能代替执行时复核。

Tile 目录使用相同的 User Bearer 和 `service.data_read.execute` 功能权限。当前 Tile 表没有逐资源调用 Grant，Consumer Catalog 只返回当前租户中服务创建者或已登记 `ServiceManager` 可管理的 `active` Tile 服务，并要求至少一个启用图层和 `xyz`/`ogc_tiles` 协议。租户内其他成员、停用服务、撤销管理关系、过期或跨租户资源均按不可见处理，不能通过列表总数或详情接口推断存在。协议端点仍在执行处复核身份和服务状态，目录结果不能替代执行授权。

Tile Descriptor 在 `tile` 字段中只公开以下消费事实：

- `authorization` 使用 `authorized`、`request_required`、`request_pending`、`expired`、`revoked`、`unavailable` 枚举。当前目录仅产生 `authorized`，其余状态为 Portal/Asset 申请投影预留，不代表目录可以绕过 Service 判权。
- `render_modes` 当前固定为 `2d`。`protocols` 只包含协议名、格式、二维渲染模式、OGC Tiles 的 `WebMercatorQuad` 及相对 `path_template`。模板不含绝对主机、Token、API Key 或凭据。
- `layers` 只包含启用图层的 `identifier`、标题和说明。`crs` 包含 `srid` 与 `crs_ref`，`extent` 最多四个数值。
- 顶层 `schema_version`、`contract_fingerprint` 继续作为版本和契约指纹。`service_name` 仅用于相对协议模板，不是稳定引用。

Tile 消费摘要的 `output_kind` 为 `tile`。它不返回 `serving_engine_id`、`layer_config`、源定位、物理路径、错误内部信息或任何凭据。

本切片只补齐 Consumer Catalog 的 Tile Descriptor，不改变 XYZ、WMTS 和 OGC Tiles 数据面当前的发布者第一方会话限制，也不把目录权限推导为瓦片字节访问权。普通 Portal 用户的逐服务调用授权和撤权履约仍需后续接入现有 `service.data_read.execute` 资源授权模型后，才能启用真实图层加载。

`active + rest_api.enabled=true` 要求 Descriptor 具备非空输出字段、有效稳定键及至少一种 REST 格式。创建、更新和恢复 `active` 复用同一校验。不符合的历史记录一次性迁为 `error`，发布者补齐契约后重新发布。

数据面调用当前 Descriptor 所声明的 Service operation。Workbench Backend 不提供通用 `/execute` 或复制查询内核。

## 七、动态参数与查询

本章维护参数输入、值域与请求编译；持久字段见[Component 参数与查询配置][doc5]，选择赋值见[Selection Binding](Workbench组件与应用模型.md#54-组件联动与受控下钻设计)。

本章导航：[字段筛选](#71-字段筛选参数) · [服务命名参数](#72-服务级命名参数) · [参数选项](#73-参数选项) · [保存与运行](#74-保存与运行) · [输入契约](#75-query-service-输入契约) · [名称回显][doc2] · [控件与提交](#77-参数控件与查询提交)。

### 7.1 字段筛选参数

Query Service 结构化请求支持 `select`、`filter`、`order_by`、cursor `page` 及 `json | csv | geojson`。可声明的筛选为 `eq | ne | lt | lte | gt | gte | in | contains | is_null | is_not_null | bbox_intersects`。控件由 Descriptor 字段类型、操作符及空间能力决定。

`contains` 仅在 string 字段且引擎具备文本筛选 Provider 时声明，按区分大小写的字面子串处理，通配符无特殊含义。人员选择的可选昵称筛选留空不生效，查询覆盖整个结果集。参数变化及游标处理见[运行恢复][doc1]。

### 7.2 服务级命名参数

命名参数在固定 SQL 内部计算前绑定。Outdoor 重叠度因此先绑定两个人员 ID，再计算集合、交集和分母。字段筛选约束查询输出，两者可共用一次执行请求。

- SQL 模式发布时声明 `named_parameters` 的稳定名称、FieldType、必填性、说明和可选默认值。表模式不声明。
- `:name` 只引用标量，定义与引用须完全一致。Service 拒绝缺失、额外或类型错误的值，通过共享运行层绑定，禁止字符串替换、标识符、排序表达式或 SQL 片段参数。
- Workbench 仅读取指纹覆盖的 `input_contract.named_parameters`，用现有绑定生成 `QueryExecutionRequest.parameters`。

### 7.3 参数选项

Descriptor `options` 提供类型化 `value` 及 `zh-cn/en` 名称，快照不复制。编辑、默认值、预设、预览与运行共用控件。多目标显式绑定须同类型，默认值、预设和联动都取值域交集。交集为空或同值异名时定位组件，阻止保存和发布。描述未加载或指纹失配禁输入与查询。

候选也可来自 Service 声明的有界选项查询、另一已发布服务或手工输入。禁止直查来源表或无界 `SELECT DISTINCT`，样例不证明完整值域。Outdoor 同源人员列表直接读取 `person_id`、`person_nickname` 和指标，分别将稳定 ID 写入 `person_id_a` 与 `person_id_b`，对应重叠度命名参数。

### 7.4 保存与运行

Workbench 将运行值编译为同一结构化 `QueryExecutionRequest`，不拼接 SQL。字段谓词以 `AND` 合入 `fixed_filter`。未提交的可选项不生成谓词，缺少必填项由前端和编译层拒绝。当前值优先于默认值，仅驻留页面会话。保存及发布遵循[参数与查询配置][doc5]与[草稿、修订与并发](Workbench组件与应用模型.md#532-草稿修订与并发)。

### 7.5 Query Service 输入契约

Service 用实际执行校验同源投影字段选择、操作符、排序、命名参数、稳定键、分页上限及格式，类型复用 ADDP FieldType。未声明的命名参数返回空数组，Workbench 以 [Descriptor](#61-消费描述职责) 和 Swagger 为准。

表和 SQL 查询服务用 `data_config.allowed_fields` 限定允许交付的字段。字段名必须来自发布快照，列表不能为空或重复。创建时省略该项会冻结当前快照的全部字段。存量服务未配置时以原快照为准，刷新来源不自动纳入新增列。指标服务沿用冻结计划的输出。

- `default_fields` 和 `filterable_fields` 都只能取允许输出字段的子集。未指定默认字段时，默认返回允许输出的全部字段。请求不能选择或排序隐藏字段，也不能用隐藏字段构造筛选条件。
- 账号自测、成员调用和 API Key 调用遵循相同的字段限制。REST、CSV 导出、OGC 要素列表和单要素均受此限制，数据保护策略仍可进一步收窄交付结果。主几何列未获允许时不提供空间输出和 OGC 要素访问。
- Workbench 的消费描述只列允许输出的字段。稳定键含隐藏列时不向应用提供该键，Service 内部仍可用于分页和要素定位。收窄字段范围后旧游标失效，引用隐藏字段的组件须调整配置。

### 7.6 应用参数名称回显

`display_source: {source_component_id, label_field}` 只配置名称。取值字段由 Selection Binding 唯一指定，须支持 eq。名称须是源组件已查、可选的 string 输出。保存和发布核来源、绑定、字段与契约，删源同步清引用。搜索向导满足条件时用已选名称字段，存量应用在筛选设置显式配置。

浏览器调用源 Descriptor 的 query operation，按当前原始值精确查名。保留固定过滤、排序与命名参数，移除目录动态搜索及游标，至多取两行。仅完整唯一匹配且名称非空才回显，其余及失败明确提示。值或上下文变更即清旧名、拒迟到响应。名称不持久化，重开、恢复默认、切预设须重查。仅供控件使用，不替代图表名称。试查与取消仍隔离。

### 7.7 参数控件与查询提交

本节维护输入、定位与提交交互；选择事件、原子赋值、受影响组件和游标处理统一见[Renderer 与 Workbench Runtime](Workbench组件与应用模型.md#542-renderer-与-workbench-runtime-的职责)，名称查询独立遵循[名称回显][doc2]。

#### 7.7.1 手工输入与结果选择

未绑定选择的参数共用输入控件，手动提交，不逐键查询。已绑定的仅显示选择状态、来源入口及可选条件的清除操作，禁手填。两者共用原始参数值，不另存 interaction state。

#### 7.7.2 源组件定位与选择弹窗

“从…选择”在同页滚动并聚焦源组件，无额外查询或 URL 变化。源组件展示选择动作及目标参数，赋值成功提示与下游查询结果分别呈现。组件说明在运行和预览一致显示，参数名称走[名称回显][doc2]。组件试查、初始值和预设的选择弹窗共用画布，只查询对应来源并回填当前编辑条件，取消不回写。

#### 7.7.3 控件位置与键盘提交

参数的全部绑定仅指向一个选择源组件，且该参数不是选择赋值目标时，控件放在该组件结果上方，其余放顶部。位置由显式绑定派生。两处共享参数值、输入组件和契约校验，由 `parameters` 区块开关统一控制。恢复默认和预设覆盖完整参数集合，预览与正式运行一致。

手工输入由组件“查询”或顶部“查询全部组件”提交，重查重置游标。自由文本回车复用对应按钮及可执行条件。输入法确认、按键重复、组合键与下拉确认均不提交。

## 八、渲染体系

按实际组件选择字段映射、展示及交互。渲染配置不扩大服务授权。

<a id="81-common-frontend-与-workbench-边界"></a><a id="82-table-renderer-config"></a><a id="83-chart-renderer-config"></a><a id="84-map-renderer-config"></a><a id="85-value-renderer-config"></a><a id="86-通用空间数据应用组合"></a><a id="87-结果完整性原则"></a><a id="88-有限导出"></a><a id="89-保存前整页预览"></a><a id="810-字段呈现规则"></a><a id="8101-字段配置与校验"></a><a id="8102-有限值名称与动态维度"></a><a id="8103-原始值与共享格式化"></a><a id="811-状态呈现规则"></a><a id="812-运行布局与选择反馈"></a><a id="813-运行恢复与异步生命周期"></a>[Workbench渲染与交互](Workbench渲染与交互.md)

## 九、权限与身份

[用户交互](#91-用户交互) · [BFF 和服务身份](#92-bff-和服务身份) · [Asset 授权](#93-asset-授权) · [服务统一授权模型](#94-服务统一授权模型) · [服务来源读取授权](#95-服务来源读取授权)

### 9.1 用户交互

浏览器使用当前 User Bearer。Tenant 内创作须匹配 owner，运行和组件执行分别依下表独立判断。冷启、刷新、查询及导出均遵循同一身份边界。
| 操作 | 功能权限 | owner 条件 | Service 校验 |
| --- | --- | --- | --- |
| 创建数据应用 | `workbench.data_application.create` | `owner_user_id` 由当前 User 生成 | 逐个 Component 读取 Descriptor 并校验 |
| 列表/读取数据应用 | `workbench.data_application.read` | 必须匹配当前 User | 不依赖 Service 可达 |
| 更新数据应用 | `workbench.data_application.update` | 必须匹配当前 User | 逐个 Component 重新读取 Descriptor 并校验 |
| 发布/下线数据应用 | `workbench.data_application.publish` | 必须匹配当前 User | 发布冻结已归一化草稿 |
| 删除未发布数据应用 | `workbench.data_application.delete` | 必须匹配当前 User | 不访问 Service |
| 运行数据应用 | `workbench.data_application.execute` | owner 或有效资源授权 | 每个 Service operation 再做最终判断 |
| 枚举可用服务 | `service.data_read.execute` | Service 资源策略 | Service Consumer Catalog 最终判断 |
| 执行查询 | `service.data_read.execute` | Service 资源策略 | Service operation 最终判断 |
| 有限导出 | `service.data_read.execute` | Service 资源策略 | 同一 Service operation、单次有界响应与执行面审计 |

只有 Workbench 之外的 Service 公开协议可允许匿名访问。服务撤权保留应用配置，禁用受影响组件并提示重新申请或联系所有者。

#### 9.1.1 数据应用交付链接与受限访问

`/data-apps/:application_id` 和可选 `preset` 仅定位应用及发布场景，复制不签发 Grant。`preset` 禁带 Token、API Key 或任意查询参数。

管理页按需、编辑器在当前发布 mutation 提交成功后立即打开 `DataApplicationDeliveryDialog`。仅读当前不可变已发布 Revision 的默认参数和预设，可运行或复制 Console 同源链接。排除草稿，下线隐藏入口。关闭、换目标或卸载即废弃在途结果。禁扩列表 DTO、逐行预取、增设 API 或运行路由。

1. 匿名访问转同源 `/module-ui/workbench/login`，可刷新。共享 `AuthLoginFlow` 完成密码、必要 MFA 和上下文选择，System 返回 `session_issued` 后才以顶层文档导航回原 `fullPath`（含已发布 preset 和 fragment），由 `/data-apps/` 重新加载。只收当前 origin 站内路径，禁协议相对和外部 URL。
2. 缺 `workbench.data_application.execute` 或当前应用有效 Grant 时稳定显示受限状态，提供 Portal 资产搜索、“我的申请与授权”和当页重试。不得按应用 ID 推测 Asset 或在线查 Asset ACL。
3. 组件按[用户交互](#91-用户交互)逐项核当前 User Bearer，拒绝仅影响该组件，禁止换用 Workbench 或创建者身份。
4. 交付界面必须明示链接的访问范围：接收者需登录当前 Tenant，并具备应用运行权限、有效应用授权和各 Component 依赖的服务调用权。

不支持匿名应用、秘密链接或 URL 凭据。未来开放须单独设计发布策略，限明确公开的服务，审查限流、防滥用、缓存与数据暴露。

### 9.2 BFF 和服务身份

- 同步代表用户访问 owner 时，转发当前已验证的 User Bearer；
- 不代表用户的控制面读取才使用 `addp-workbench` Service Access Token；
- Workbench 不保存 User Token，不把 User/Tenant/Role 放入 Header、Query 或 Body 让 owner 信任；
- 浏览器不保存 API Consumer Credential；
- 外部应用以自身身份调用时，按 [API 消费方认证](api/认证授权.md#认证方式)使用 Key 和具体服务的应用授权。代表用户的外部 BI 走[委托 OAuth][doc4]。Workbench 交互调用沿用当前用户身份。

### 9.3 Asset 授权

Asset 办理申请、审批与履约，Service 或 Workbench 最终判权。仅沿 CatalogEntry 和 `AssetComponent.catalog_entry_id`，禁通用 Owner ResourceRef、软授权、专属 Token 或在线查 Asset ACL。

审批事务创建 `pending` Authorization。可恢复 reconciler 按 Catalog 当前来源解析应用 UUID，用 `addp-asset` Tenant Service Access Token 幂等写 Workbench `ResourceAccessRule`。确认后才转 `effective` 并在 Portal 展示入口。撤销或过期转 `revocation_pending`，确认撤销后转 `revoked`。

`source_identity` 为 Asset Authorization ID，仅 allow 申请 User 对 `data_application` 的 `workbench.data_application.execute`。重试收敛到同一规则，载荷不符报冲突，不覆盖。`offline` 即使 Grant 有效也不得运行。

### 9.4 服务统一授权模型

**实施范围。** 查询和地图已按本节区分服务管理与调用资格，实际入口见[认证授权](api/认证授权.md)。来源授权的实施范围见[下一节](#95-服务来源读取授权)。查询、地图、瓦片、图查询、注册服务都按租户、服务类型和稳定服务 ID 确定授权范围。同一服务的多个协议共享调用资格，仍逐项检查操作是否开放、协议是否启用、调用身份是否受支持。名称、地址、同名图层、引擎实例及相同数据项都不能代替服务身份。删除后重建同名服务不继承授权。

| 概念 | 谁负责 | 允许做什么 |
| --- | --- | --- |
| 功能权限 | 各模块声明，System IAM 通过角色分配 | 允许执行某类操作。仅有功能权限不能管理或调用任意私有服务 |
| 服务管理权 | Service 根据负责人和指定管理者判定 | 在具体服务上执行具备相应功能权限的管理操作 |
| 服务调用权 | Service 对成员或 API 消费方逐服务裁决 | 经正式协议取得该服务允许交付的结果，不授予管理权、原始数据访问或其他服务的调用权 |
| 个人源数据读取权 | System 引擎访问控制 | 允许用户直接读取授权数据，用于创建、定义预览和发布核验 |
| 服务来源读取授权 | System 按 Service 核实的发布版本及来源裁决 | 仅允许该发布版本在约定用途内读取所需来源，生命周期见[下一节](#95-服务来源读取授权) |

#### 管理范围

创建时核验租户与创建功能权限，有来源的定义同时核验来源读权。创建成功后，创建人自动成为唯一的**服务负责人**。负责人可以指定多名同租户有效成员为**服务管理者**。创建人、各次发布人保留为历史事实。负责人移交只改变当前归属，前任不因历史身份保留权限。移交须明确接收方，不能产生两个负责人或无人负责的中间状态。

| 操作 | 负责人 | 管理者 | 仅获调用权的成员 |
| --- | --- | --- | --- |
| 查看使用说明、输出契约、在线测试、调用 | 可 | 可 | 可 |
| 查看管理配置、修改、发布、停用、恢复 | 可 | 可 | 不可 |
| 授予或撤销成员及应用调用权 | 可 | 可 | 不可 |
| 指定或移除管理者、移交负责人、删除 | 可 | 不可 | 不可 |

表中“可”还需当前操作对应的 IAM 功能权限，管理成员或应用调用权须持对应授权权限。管理者不能转授管理权。负责人与管理者可直接自测和调用，无需给自己补发成员授权，仍须满足调用功能权限。对已发布服务的自测走正式端点。草稿试读使用操作人自己的来源权限。管理配置不得回显凭据。管理人员缺少源表读权时仍可停用服务，不能借配置预览执行任意 SQL。

管理详情在“权限管理”下分列负责人、管理者、成员调用权、应用调用权。消费目录只投影使用说明、已开放端点、参数、输出、示例和可用状态，不提供内部 SQL、来源路径或连接配置。撤销某一授权时应说明仍然生效的其他资格，例如管理者身份。

#### 调用资格

私有服务默认拒绝。Service 在实际操作处按[权限计算](addp授权上下文规范.md#五权限计算)复核身份、租户、操作、服务范围与保护条件。对相同请求，各协议不得各自放宽判定。

| 请求身份 | 私有服务所需资格 |
| --- | --- |
| ADDP 用户、Workbench 当前访问者 | 具备调用功能权限，且是该服务负责人、管理者或获授权的有效租户成员之一。查询服务的 `service.data_read.execute` 只满足功能条件 |
| 代表用户的客户端 | 用户满足上述条件，还须符合原有受众、委托范围与操作限制 |
| API 消费方 | IAM 认证通过，应用及凭据有效，且该应用获准调用此租户的此项服务。只能用于明确支持该身份的已发布数据面端点 |
| 匿名访问 | 不允许。显式公开的服务仅按已开放的匿名协议提供结果，仍须核验状态、来源和数据保护 |

成员授权绑定有效租户成员身份，应用授权绑定 API 消费方身份。Key 轮换不改变授权，Key 本身不能换取管理权。不得在凭据无效、混用或缺少应用授权时退回匿名或另一身份。查询的 REST 和 OGC Features 使用同一服务授权，但 REST 支持 Key 不代表 OGC 已支持。受限导出、敏感原值、写操作及后台委托继续执行各自的额外限制。

#### Workbench 的应用与组件

创作时以作者身份读取依赖的 Descriptor。运行时先检查[应用运行权](#91-用户交互)，再按当前访问者逐个检查服务。发布修订、复制链接、分享应用及 Asset 履约均不转授服务调用权。应用作者、Workbench 机器身份和外部应用 Key 都不能替代当前访问者。

分享时可按稳定服务引用去重，提示接收人缺少哪些服务权限，支持批量申请。逐服务核对授权人的管理范围和授权功能权限，有权的可分别办理，其余交对应负责人处理，不向无权者暴露成员清单或管理配置。撤权后保留应用及组件定义，停止相关组件刷新、清除其展示结果并忽略迟到响应，其他有权组件继续运行。重新获权后仍须检查发布状态和契约指纹。

### 9.5 服务来源读取授权

**实施范围。** 新建 PostgreSQL 或 ClickHouse 原生单表查询和首次发布的 MapServer、GeoServer 空间表使用独立来源授权。数据库表必须由 System 通过引擎原生目录核实物理身份，ClickHouse 以 `database/table/uuid/engine` 绑定身份。仅接受可核实的普通表，排除视图、物化视图、分区、继承和启用行级安全的表。SuperMap iServer 首次发布的 NFS 工作空间地图按所选地图绑定工作空间和所有实际引用的只读 UDB 数据项，包含各数据项的必需文件。SQL、联邦查询、其他引擎和存量已发布版本尚未切换。接口见[认证授权](api/认证授权.md)，迁移及现场验收见[查询与 MapServer](../plan/Service统一授权迁移与验收.md#来源授权第一阶段)和 [GeoServer 与 iServer](../plan/Service统一授权迁移与验收.md#来源授权第二阶段)。

以数据项 53 为例，服务仅发布 `id` 和 `geom`。调用者可以得到这两个字段的约定结果，不能凭服务授权读取原表的 `name`。同表的查询服务和地图服务分别获得来源授权，撤销其中一个不会撤销另一个。

#### 授权对象和职责

服务来源读取授权是服务持续使用来源的依据。它绑定当前租户中的具体服务、不可变发布版本、已核实的完整来源集合、只读用途和有效期。稳定服务 ID 用于管理和调用，版本用于限制实际读取。编辑并发版本、消费契约指纹和引擎账号都不能单独证明来源授权。

- **Service** 解析实际定义并保存发布依赖、输出边界及其版本，按服务裁决管理和调用。后台以受信身份向 System 办理和复核来源授权，不接受客户端自报的已授权路径或主体。
- **Meta 与引擎插件** 提供数据项、引擎、原生路径、文件组成和实际读取集合等事实。按[数据项与组成授权](authorization/数据项与组成授权.md)核对精确目标。SQL、视图、联邦查询须覆盖全部实际依赖，空间工作空间须覆盖工作空间文件及各图层依赖。无法确定完整范围时不激活该版本。
- **System 引擎访问控制** 是来源授权的唯一裁决方。首期对普通受管读取，以发布人具备该服务发布资格和全部来源当前读权为前提，按发布用途自动办理。限时、临时接入、用途限制、必要审批及保护策略继续有效，按[期限规则](authorization/目录责任与来源权限.md#551-事实与职责分开)明确到期或直到撤销，不能把临时读权自动变成永久授权。数据侧按既有办理资格与撤销权限收回指定服务的来源授权。
- **服务引擎与运行时** 只执行获准定义。专用账号、只读挂载、PostGIS 表权限和单次[执行授权](addp授权上下文规范.md#52-计算执行授权)各有用途，均不能代替服务来源授权。不得保存发布人的登录令牌、把服务读权赋予调用者或要求发布用户另行操作 GIS 引擎。

#### 从发布到撤销

| 时点 | 必须满足的条件和处理 |
| --- | --- |
| 试读、修改读取定义 | 核验操作人的相应功能、服务管理范围和所用来源读权。仅改标题等展示信息不改变读取范围 |
| 首次发布或改变读取范围 | 以实际发布人重新核对完整范围，包括输出字段、行范围、过滤条件及实际依赖。扩大输出前须核对已有调用者及公开范围，不得借旧定义的授权扩大暴露。自动准备来源授权、引擎侧最小权限和服务绑定。没有独立发布按钮的创建即生效流程须在生效前完成同样检查 |
| 切换版本 | 仅激活已核准、来源一致且引擎就绪的版本。部分失败不能暴露新数据，清理仅归属本次的准备项。旧版本退出后停止使用其授权。新增表、改 SQL、替换图层或重绑来源不能沿用旧许可 |
| 运行与自测 | 先核调用资格、发布状态和协议，再复核当前版本的全部来源授权及数据保护。分页、刷新、导出、缓存命中、瓦片和地图出图都须受控。已知撤销或到期后不得继续交付受影响结果，无法核实则拒绝交付 |
| 个人撤权、离职或移交 | 不随个人权限变化撤销已生效的独立服务授权。离任者立即失去相应个人资格。负责人移交不改变来源范围、期限或调用地址 |
| 停用、恢复 | 停用只需管理资格及停用权限，立即停止交付，保留绑定。恢复原版本复核服务自身授权、保护和引擎就绪，无须恢复操作人个人源读权。来源失效时禁止借恢复补发授权 |
| 数据侧撤销、到期或来源身份失配 | 阻断依赖该来源的服务版本，包括已授权的成员、应用、管理者及匿名路径。原发布人仍有个人读权也不能回退。重新办理需按发布条件核验。连接暂时离线与授权撤销分别记录 |
| 删除 | 停止服务并使管理、调用、来源绑定失效，保留审计。回收专属资源前检查其他服务的依赖，共享账号、物理表权限、数据卷及原项目图层不得误删 |

服务管理者在单表查询和地图服务详情的「来源与配置」中核对当前授权版本。有相应数据授权查看权限且能定位来源时，按引擎、数据项、服务类型、服务 ID 和授权版本核对[来源授权记录](api/认证授权.md)。未绑定、无权查看、暂时无法核对、已签发、已到期和已撤销分别展示。签发状态仅描述授权记录，实际调用和恢复仍需核验当前来源、依赖和保护策略。

数据管理者在引擎的「数据授权 → 服务来源授权」中按表或 SMWU 工作空间反查服务版本、签发人、期限和撤销结果。查看当前负责人另受该服务的管理范围约束。撤销前须确认具体服务和版本、说明对读取与恢复的影响、填写原因。收回个人读权和撤销服务来源授权分别办理和留痕。

范围固定到受管来源及定义，正常行更新无需重新发布。同名表重建、路径指向另一对象或文件组成变化须重新核实身份。Service 记录发起人、服务、版本、用途、来源与办理结果，System 留存授权依据、期限与撤销事实。运行审计区分调用成员或应用、具体服务和来源判定，日志不得包含凭据或原始结果。

### 9.6 服务版本管理

**目标与实施进度。** 查询服务和地图服务以租户、服务类型和服务 ID 确定同一服务。名称及调用地址保持稳定。当前支持在详情中单独保存基本信息。查询服务的配置编辑、表结构快照刷新和指标重绑先保存为[草稿](../../service/docs/architecture/查询发布与执行.md#查询服务草稿与重新发布)，复核后在原地址发布。地图草稿仍只支持首次发布。历史版本复制尚未交付。

| 操作 | 对当前发布版本的影响 |
| --- | --- |
| 修改基本信息 | 查询允许修改标题、描述、关键词，地图允许修改标题。只提交基本信息和[并发版本](api/资源版本与并发更新.md)，沿用管理范围与现有保护检查。更新展示与能力文档，不改变执行定义、地址或任何授权 |
| 停用、恢复 | 保留发布版本。恢复前按[来源授权](#95-服务来源读取授权)复核，失败保持停用。新建默认私有，公开需显式选择 |
| 编辑来源、读取条件、字段、协议、引擎或图层 | 先保存草稿，草稿验证使用当前操作人资格。正式地址、目录、Workbench、应用和导出只使用生效版本 |
| 发布草稿 | 重验管理范围、发布权限、来源、保护与调用权影响。准备并验证候选后按编辑基线原子切换。失败、并发冲突不替换当前版本，不放宽对原版本的实时检查 |
| 使用历史定义 | 复制为草稿，重新核验后发布。不得恢复旧凭据、已撤销的授权、过期来源或历史调用名单 |

发布前比较当前生效版本和候选的实际来源、可读行、允许输出和过滤字段、保护、访问方式及用量限制。只有同一来源且能证明范围未扩大时，才保留当前有效调用权。更换来源、扩大范围或无法证明时，分别由具备本服务成员授权、应用授权资格的人员确认对应范围。确认绑定候选和当前授权集合，变化后重新核对。未完成确认时保持原版本，不让旧调用者自动获得扩大后的访问。公开范围须单独明确，不能靠成员或应用确认推导。

管理并发号 `version` 用于拒绝过期写入。查询的 `service_version` 标识计算契约，`contract_fingerprint` 用于消费绑定，`source_revision` 用于核验服务来源。它们都不充当面向用户的发布序号。

## 十、契约变化

创作与运行均比较冻结的 `contract_fingerprint` 与当前 Descriptor。失配时阻断执行并展示字段、类型、参数、操作符或空间能力差异，由所有者显式修订和发布。禁止自动删字段或按名称映射。指纹覆盖范围见[消费描述职责](#61-消费描述职责)。

数据刷新或同契约结果表替换无需重新发布。下线或删除时保留组件和原引用并标记不可用，见[稳定引用](#62-稳定引用与-catalogentry-边界)。

## 十一、Asset 与 Portal 衔接

个人草稿不进入资产链路。首次发布后 CatalogEntry 标识应用聚合根；后续草稿与修订复用同一目录身份。Asset 的 `application` 资产只允许一个 primary Component，通过 `catalog_entry_id` 动态解析为 `workbench/data_application`。禁止平行资产类型、专业模块直接写资产草稿、supporting Component、手工链接、iframe URL、API Key 和自定义 Token。多应用组合需先定义独立的聚合与运行语义。

Portal 负责展示、申请和打开。画布、参数及运行配置归 Workbench，按[运行契约][doc1]读取。Portal 与 Asset 均不保存运行配置或服务凭据。履约见[Asset 授权](#93-asset-授权)。Service 可独立编目，组件仍由 ServiceReference 定位。

## 十二、验证入口与维护

验证以[测试与验收规范](addp测试与验收规范.md)为准，已留存证据和未验场景见[后续专题][doc3]。按变更选用 `make test-module MODULE=workbench`，共享 renderer、Service 或 Console 的改动按真实依赖扩散。

[doc1]: Workbench渲染与交互.md#813-运行恢复与异步生命周期
[doc2]: #76-应用参数名称回显
[doc3]: ../plan/ADDP%20Workbench数据服务消费与数据应用专题.md
[doc4]: Workbench组件与应用模型.md#59-外部-bi-消费服务契约
[doc5]: Workbench组件与应用模型.md#52-component-参数与查询配置
