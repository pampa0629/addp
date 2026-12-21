# ADDP 数据服务消费与数据应用规范

本文维护已实现的 Service 消费契约和 Workbench 数据应用边界。阶段记录、真实 BI Connector 与未闭合验收见[后续专题][doc3]。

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

第二个验收场景固定为 Business MySQL 电商订单分析 Query Service，验收服务名为 `commerce-order-analysis`。仓库已有 `business` MySQL 的 `customers`、`orders` 和相关确定性样例数据；验收服务使用固定只读 SQL JOIN 直接查询既有表，不新增结果表、不在查询时写表，也不复制 Outdoor 的物化刷新链路。

服务输出固定排除姓名、电话、邮箱和地址等个人信息，该验收服务的字段为：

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

当前只实现支持结构化筛选和 cursor 的 Query Service 适配器。其他类型的预期契约如下；扩展时先由 Service 发布真实 Descriptor 和执行协议，再由 Workbench 按 `service_type + contract` 适配。

| 服务类型 | 输入 | 输出 | Workbench 后续适配 |
| --- | --- | --- | --- |
| Query Service | `structured_query` | `tabular` / `spatial_tabular` | table / chart / map |
| Graph Query Service | 图查询强类型输入 | `graph` / `tabular` | graph / table |
| Tile / OGC Service | 图层、范围、级别 | `tile_layer` / feature collection | map |
| Registered Service | 协议特定 | 协议特定 | 专用 adapter |

“通用”表示共用发现、引用、授权和 Descriptor 信封，不表示所有服务必须共用一种请求和响应。

### 6.4 Service Consumer Catalog 与唯一 API

Workbench 经消费控制面枚举当前可执行服务并读取 Descriptor。

```text
GET /api/v1/service/consumer/services
GET /api/v1/service/consumer/services/:service_type/:service_id
```

列表只返回轻量摘要，详情返回完整 Descriptor。列表过滤参数固定为 `search`、`service_type`、`output_kind`、`page`、`page_size`，使用平台管理列表的标准分页响应。`service_type` 路径参数只接受上述四个稳定枚举，`service_id` 只接受正整数。

列表在 `total` 与分页前过滤，详情复用相同 owner 判定。当前只接受本 Tenant 的 `service.data_read.execute` Role Assignment 和启用了 REST Query operation 的 `active` 服务。功能角色不绑定 Department 或 Project Group，组织成员及功能 Permission 均不能替代资源授权。资源范围与公开策略由 Service owner 判断。接入细粒度 Grant、Policy 或 Explicit Deny 时，列表和详情须走同一 Repository 判定。禁止管理列表分页后再过滤、N+1 或另建 ACL。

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

固定选项由 Descriptor `options` 提供类型化 `value` 与 `zh-cn/en` 名称。组件编辑、默认值、预设、预览和运行共用参数控件，快照不复制选项。显式多目标绑定须同类型，允许值取交集。空交集或共同值的名称冲突须定位组件并阻止保存或发布。默认值、预设与选择联动均受最终值域约束。Descriptor 未加载或指纹失配时禁用相关输入和查询。

候选也可来自 Service 声明的有界选项查询、另一已发布服务或手工输入。禁止直查来源表或无界 `SELECT DISTINCT`，样例不证明完整值域。Outdoor 同源人员列表直接读取 `person_id`、`person_nickname` 和指标，分别将稳定 ID 写入 `person_id_a` 与 `person_id_b`，对应重叠度命名参数。

### 7.4 保存与运行

Workbench 将运行值编译为同一结构化 `QueryExecutionRequest`，不拼接 SQL。字段谓词以 `AND` 合入 `fixed_filter`。未提交的可选项不生成谓词，缺少必填项由前端和编译层拒绝。当前值优先于默认值，仅驻留页面会话。保存及发布遵循[参数与查询配置][doc5]与[草稿、修订与并发](Workbench组件与应用模型.md#532-草稿修订与并发)。

### 7.5 Query Service 输入契约

Service 用实际执行校验同源投影字段选择、操作符、排序、命名参数、稳定键、分页上限及格式，类型复用 ADDP FieldType。未声明的命名参数返回空数组，Workbench 以 [Descriptor](#61-消费描述职责) 和 Swagger 为准。

### 7.6 应用参数名称回显

应用参数允许配置 `display_source: {source_component_id, label_field}`；显示来源不是另一份参数值或查询模板，取值字段仍由现有 Selection Binding 唯一确定。名称字段须为源组件已查询、可选择的 string 输出，取值字段必须允许 eq。保存和发布均验证来源、绑定、字段及契约，删除来源同步清理引用。搜索向导在能力满足时直接使用用户已选的名称字段；已有应用由筛选设置显式配置。

浏览器经源组件的 Service Consumer Descriptor query operation 按当前原始值精确查名：保留固定过滤、排序及命名参数，移除目录动态搜索和分页游标，最多取两行。完整唯一匹配行的非空名称才能回显；不存在、歧义、空名称及失败明确提示。参数或上下文变化立刻清除旧名称，较旧响应不得覆盖新选择。昵称不持久化，重新打开、恢复默认及切换预设均重新解析；试查和取消保留原有隔离语义。此名称只用于参数控件，不替代图表自己的服务返回名称。

### 7.7 参数控件与查询提交

本节维护输入、定位与提交交互；选择事件、原子赋值、受影响组件和游标处理统一见[Renderer 与 Workbench Runtime](Workbench组件与应用模型.md#542-renderer-与-workbench-runtime-的职责)，名称查询独立遵循[名称回显][doc2]。

#### 7.7.1 手工输入与结果选择

未配置 Selection Binding 的 Application Parameter 继续复用共享输入控件，并按既有查询操作提交，不改成逐键自动查询。已配置 Selection Binding 的条件只显示选择状态、源组件入口和非必填条件的清除操作，不再提供手填原始值输入框；底层仍只维护同一份原始参数值，不建立第二份不可见的 interaction state。

#### 7.7.2 源组件定位与选择弹窗

“从…选择”在同页滚动并聚焦源组件，无额外查询或 URL 变化。源组件展示选择动作及目标参数，赋值成功提示与下游查询结果分别呈现。组件说明在运行和预览一致显示，参数名称走[名称回显][doc2]。组件试查、初始值和预设的选择弹窗共用画布，只查询对应来源并回填当前编辑条件，取消不回写。

#### 7.7.3 控件位置与键盘提交

参数的全部绑定仅指向一个选择源组件，且该参数不是选择赋值目标时，控件放在该组件结果上方，其余放顶部。位置由显式绑定派生。两处共享参数值、输入组件和契约校验，由 `parameters` 区块开关统一控制。恢复默认和预设覆盖完整参数集合，预览与正式运行一致。

手工输入由组件“查询”或顶部“查询全部组件”提交，重查重置游标。自由文本回车复用对应按钮及可执行条件。输入法确认、按键重复、组合键与下拉确认均不提交。

## 八、渲染体系

按实际组件选择字段映射、展示及交互。渲染配置不扩大服务授权。

<a id="81-common-frontend-与-workbench-边界"></a><a id="82-table-renderer-config"></a><a id="83-chart-renderer-config"></a><a id="84-map-renderer-config"></a><a id="85-value-renderer-config"></a><a id="86-通用空间数据应用组合"></a><a id="87-结果完整性原则"></a><a id="88-有限导出"></a><a id="89-保存前整页预览"></a><a id="810-字段呈现规则"></a><a id="8101-字段配置与校验"></a><a id="8102-有限值名称与动态维度"></a><a id="8103-原始值与共享格式化"></a><a id="811-状态呈现规则"></a><a id="812-运行布局与选择反馈"></a><a id="813-运行恢复与异步生命周期"></a>[Workbench渲染与交互](Workbench渲染与交互.md)

## 九、权限与身份

### 9.1 用户交互

浏览器使用当前 User Bearer。Tenant 内创作须匹配 owner，运行和组件执行分别依下表独立判断。冷启、刷新、查询及导出均遵循同一身份边界。
| 操作 | Workbench Permission | owner 条件 | Service 校验 |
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

Workbench 只接受已认证用户。Service 可在 Workbench 之外按公开协议允许匿名访问。某项服务撤权后保留应用配置，仅阻断相关组件，并提示重新申请或联系所有者。

#### 9.1.1 数据应用交付链接与受限访问

Workbench 第一阶段的 Data Application 是 Tenant 内的已认证数据应用，不是匿名网页。稳定运行地址 `/data-apps/:application_id` 及可选 `preset` 只表达应用与发布场景定位，不表达授权；复制链接不得创建 Grant，`preset` 也不得承载 Token、API Key 或任意查询参数。

发布后统一由 `DataApplicationDeliveryDialog` 提供交付：管理页按需打开，编辑器在当前发布 mutation 成功提交后立即打开。组件只读取当前不可变已发布 Revision，列出默认参数和该 Revision 的预设，提供运行与复制 Console 同源链接；草稿预设不混入，下线应用不显示入口。对话框关闭、切换目标和卸载使迟到请求失效。列表页和编辑器只调用该组件，不扩展列表 DTO、不逐行预取、不新增 Backend API 或第二条运行路由。

顶层运行端的交付体验固定为以下单一路线：

1. 匿名用户打开运行链接时进入同源 `/module-ui/workbench/login`，复用共享 `AuthLoginFlow` 完成密码、必要 MFA 与上下文选择；只有 System 返回 `session_issued` 后才离开登录页。登录地址可刷新，登录成功后以顶层文档导航返回原始 `fullPath`（包括已发布的 `preset` key 和 fragment），由 `/data-apps/` 的 Workbench 运行入口重新加载；登录回跳只接受当前 origin 的站内路径，不接受协议相对 URL 或外部 URL。
2. 已登录用户缺少 `workbench.data_application.execute` 或当前 Data Application 的有效 Grant 时，运行端显示稳定的受限访问状态，提供 Portal 资产搜索、“我的申请与授权”和当页重试入口；Workbench 不因此在线查询 Asset ACL，也不根据 Application ID 推断 Asset。
3. 应用运行授权生效后，各组件仍按[用户交互](#91-用户交互)用当前 User Bearer 判权。拒绝只阻断该组件，禁止换用 Workbench 或创建者身份。
4. 交付界面必须明示链接的访问范围：接收者需登录当前 Tenant，并具备应用运行权限、有效应用授权和各 Component 依赖的 Service 数据权限。

如果未来存在面向匿名公众的真实产品需求，应单独设计“公开数据应用”的显式发布策略，且只能组合已显式允许公开访问的 Service，同时完成限流、防滥用、缓存和数据暴露审查。当前不增加匿名兼容分支、秘密链接、URL 凭据或创建者身份代理。

### 9.2 BFF 和服务身份

- 同步代表用户访问 owner 时，转发当前已验证的 User Bearer；
- 不代表用户的控制面读取才使用 `addp-workbench` Service Access Token；
- Workbench 不保存 User Token，不把 User/Tenant/Role 放入 Header、Query 或 Body 让 owner 信任；
- 浏览器不保存 API Consumer Credential；
- API Key 只表达外部应用身份以及 Gateway 公开接口的可选配额和审计语义，不替代私有 Service 所需的用户委托 OAuth、Role Permission 或 Resource Grant，也不作为 Workbench 内部主路径。

### 9.3 Asset 授权

Asset 负责申请、审批和履约，Service 或 Workbench 作为资源 owner 负责最终授权判断。接入 Portal 前必须与企业 CatalogEntry 与 `AssetComponent.catalog_entry_id` 的唯一来源链路一致，不能恢复通用 Owner ResourceRef、软授权、专属 Token 或 owner 实时查询 Asset ACL 的旧路线。

应用资产的正式履约协议固定为：Asset 审批事务创建 `pending` Authorization；可恢复 reconciler 通过 Catalog 当前来源解析得到 Workbench Data Application UUID，再使用 `addp-asset` Tenant Service Access Token 幂等写入 Workbench `ResourceAccessRule`。Workbench 确认规则后 Authorization 进入 `effective`；撤销或过期先进入 `revocation_pending`，Workbench 确认撤销后进入 `revoked`。Portal 只有在 `effective` 时展示打开入口。

Workbench 规则使用 Asset Authorization ID 作为 `source_identity`，主体固定为申请 User，资源固定为 `data_application`，Permission 固定为 `workbench.data_application.execute`，effect 固定为 `allow`。重复履约或重试必须收敛到同一规则；请求载荷与既有规则不一致时必须冲突失败，不能覆盖为另一项授权。Application 发布状态为 `offline` 时，即使 Grant 仍在有效期内也不能运行。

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
