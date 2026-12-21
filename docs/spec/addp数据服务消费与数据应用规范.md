# ADDP 数据服务消费与数据应用规范

本文维护 Service 消费契约和 Workbench 数据应用边界。[统一授权模型](#94-服务统一授权模型)与[服务来源读取授权](#95-服务来源读取授权)是已确认、待分阶段实施的目标规范。核查现有行为请看[实现差异与迁移验收](../plan/Service统一授权迁移与验收.md)。真实 BI Connector 与其他未闭合验收见[后续专题](../plan/ADDP%20Workbench数据服务消费与数据应用专题.md)。

常用入口：[创作与运行](#21-创作端与运行端) · [领域模型](#五领域模型) · [消费描述与目录](#六service-consumer-descriptor-与-consumer-catalog) · [动态参数](#七动态参数与查询) · [渲染体系](#八渲染体系) · [权限与身份](#九权限与身份) · [契约变化](#十契约变化) · [验证与维护](#十二验证入口与维护)。

## 一、消费范围

- Service 发布类型化输入、输出与执行契约。发布者预览用于验证服务定义。
- Workbench 创作、发布和运行可复用的数据应用。
- Catalog 建立企业目录身份，Asset 组合、发布资产并履约，Portal 提供发现与打开入口。
- System 管理用户身份、OAuth Client 和 API Consumer Credential。浏览器、外部 BI 与获准的数据面客户端的身份规则见[权限与身份](#九权限与身份)及[外部 BI 消费服务契约](#59-外部-bi-消费服务契约)。

## 二、核心定位

模块稳定名称使用 `workbench`：

| 项目 | 约定 |
| --- | --- |
| 模块名 | `workbench` |
| 中文名 | Workbench / 工作台 |
| 前端入口 | `/workbench`（Console 创作端） |
| 后端 API 前缀 | `/api/v1/workbench` |
| 数据库 schema | `workbench` |
| OAuth Client / Service Principal | `addp-workbench` |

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

“设为应用初始值”只在完整性、必填项、Descriptor 与值域校验通过后写入草稿 `default_value`，显式保存才持久化。预设、结果、游标、视角和已发布 Revision 不受影响。预览隔离、退出清理和共享画布职责见[保存前整页预览](#89-保存前整页预览)与[运行恢复](#813-运行恢复与异步生命周期)。

#### 2.1.3 组件创建、复用与复制

首个组件由用户选择数据源、字段、必填输入和展示类型，字段与输入能力来自 Descriptor，不按名称推断共享参数或联动。空间入口复用[空间探索向导](#86-通用空间数据应用组合)，服务、字段或操作符变化时清除对应选择和旧结果，展示布局调整不重查。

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

Workbench 消费已发布服务。连接管理、多表 JOIN、清洗、自由 SQL、计算字段、指标语义、OLAP Cube 与物化留在上游。第三方 BI 见[外部 BI 消费服务契约](#59-外部-bi-消费服务契约)。

### 4.2 与大屏的关系

大屏沿用同一应用，按[展示模式](#55-单页-wallboard-展示模式)与[刷新策略](#56-wallboard-应用刷新策略)运行。轮播、深色主题和专用大屏 renderer 尚待实现。

## 五、领域模型

### 5.1 Explore Session

用户临时选择服务、输入参数和切换展示方式的前端状态，不持久化，不成为领域实体，也不写入查询结果。

### 5.2 Component 参数与查询配置

Component 保存的参数与结构化查询配置如下：

```json
{
  "parameter_definitions": [
    {
      "key": "start_date",
      "label": "开始日期",
      "control_type": "date",
      "required": false
    }
  ],
  "query_template": {
    "select": ["person_id", "activity_count"],
    "fixed_filter": null,
    "parameter_filters": [
      {
        "parameter_key": "start_date",
        "field": "activity_date",
        "operator": "gte"
      }
    ],
    "named_parameter_bindings": [],
    "order_by": [
      {"field": "activity_count", "direction": "desc"}
    ],
    "page_limit": 100,
    "format": "json"
  },
  "default_parameter_values": {}
}
```

配置仅保留交互与绑定事实。`parameter_definitions` 不重定义字段类型。`fixed_filter` 使用含已校验字面值的 `QueryFilter` AST，每项绑定关联已声明字段和操作符或服务命名参数，使用结构化字段而非字符串占位符。同一 Component 参数只能采用一种绑定。请求编译和默认值见[动态参数与查询](#七动态参数与查询)。

`page_limit` 受 Descriptor 上限约束。快照排除 SQL、MQL、Cypher、引擎与来源定位、连接与凭据、服务 URL、owner 内部 DTO、结果及 cursor。列表与详情无需 Service 可达，编辑与运行按需读取 Descriptor。

### 5.3 Data Application

Data Application（数据应用）是 Workbench 唯一持久化的用户创作聚合根。

本节导航：[聚合与范围](#531-聚合component-与创作范围) · [草稿、修订与并发](#532-草稿修订与并发) · [API 与创建校验](#533-用户-api-与创建校验) · [运行授权与资产](#534-运行授权与资产衔接)。

#### 5.3.1 聚合、Component 与创作范围

聚合根包含一个页面、十二列栅格、一个或多个 Component、显式参数与选择绑定、`desktop | wallboard` 展示配置。单组件与多组件应用共用创建和发布流程。移动端、多页面和轮播尚未纳入快照。

Component 的身份和布局局限于应用内，随草稿及 Revision 保存 `service_ref`、`contract_fingerprint`、[参数与查询配置](#52-component-参数与查询配置)及类型化 renderer 配置。CRUD、权限、共享与发布归应用聚合。创建、更新和发布时，Backend 逐一读取 Descriptor 并校验权威指纹。

#### 5.3.2 草稿、修订与并发

创建者维护草稿，发布形成不可变 Application Revision，后续编辑和发布不原地改写修订。稳定目录身份见[Asset 与 Portal 衔接](#十一asset-与-portal-衔接)。

聚合根维护草稿、正整数并发 `version`、`unpublished | published | offline` 状态及当前 `revision_number`。`PUT` 原子替换完整草稿。发布事务校验版本、写入修订、切换当前修订并递增版本。下线只改状态及版本，保留修订。从未发布的应用才可删除。

更新、删除、发布和下线的请求体必须携带当前 `version`。冲突返回 `409 + workbench_data_application_version_conflict`，禁止自动重试或兜底版本。

#### 5.3.3 用户 API 与创建校验

Data Application 使用 Workbench 唯一的用户创作 API：

```text
GET    /api/v1/workbench/data_applications
POST   /api/v1/workbench/data_applications
GET    /api/v1/workbench/data_applications/:id
PUT    /api/v1/workbench/data_applications/:id
DELETE /api/v1/workbench/data_applications/:id
POST   /api/v1/workbench/data_applications/:id/publish
POST   /api/v1/workbench/data_applications/:id/offline
GET    /api/v1/workbench/data_applications/:id/runtime
```

创建时提交名称、说明和完整 `snapshot`，至少包含一个当前用户可消费的已发布服务。Backend 将读取的权威指纹写入草稿，不信任客户端指纹。

#### 5.3.4 运行授权与资产衔接

运行端读取当前不可变 Revision。逐层授权见[用户交互](#91-用户交互)，目录身份与履约见[Asset 与 Portal 衔接](#十一asset-与-portal-衔接)和[Asset 授权](#93-asset-授权)。

### 5.4 组件联动与受控下钻设计

本节导航：[下钻范围](#541-受控下钻的首期边界) · [Renderer 与 Runtime](#542-renderer-与-workbench-runtime-的职责) · [保存校验](#543-保存与校验) · [参数控件](#77-参数控件与查询提交)。

“参数联动”是一个 Application Parameter 通过多条 `parameter_bindings` 同时驱动多个 Component；“选择联动”则把源 Component 的选择结果写入 Application Parameter。两类 Binding 分开建模，renderer 不能直接修改目标 Component 的查询：

```text
用户输入 ──────────────────────────────┐
                                      v
Renderer 结果选择 -> Selection Binding -> Application Parameter
                                      -> Parameter Binding
                                      -> Component Query -> Service
```

稳定概念为 **Selection Binding / 选择绑定**：Data Application Revision 中声明“从哪个源 Component 的当前结果选择哪些字段，并原子写入哪些 Application Parameter”。目标 Component 不在选择绑定中重复保存，而是由既有 `parameter_bindings` 唯一推导；同一 Component 的真实请求继续只由 `buildComponentQuery` 一类参数编译主路径生成。

最小快照结构为：

```json
{
  "selection_bindings": [
    {
      "source_component_id": "8e4f...",
      "assignments": [
        {
          "source_field": "city_code",
          "application_parameter_key": "selected_city"
        }
      ]
    }
  ]
}
```

首期不增加 `event`、`action`、`target_component_ids`、`query_mode`、表达式或脚本字段：每个源 Component 最多一条选择绑定，事件固定为用户选择一个当前结果，赋值后自动查询由这些 Application Parameter 影响的去重 Component 集合。以后只有出现第二种已经确认的真实交互时，才讨论扩展契约，不能预先建设通用事件 DSL。

#### 5.4.1 受控下钻的首期边界

首期“下钻”只表示同一页面内的汇总到明细：源 Component 返回的某个标量字段被显式映射到 Application Parameter，下游明细 Component 本来就通过公开 Service Input Contract 接受该参数。Workbench 不推断层级、不生成维度路径，也不在浏览器聚合或拼接查询。

指标次数下钻由 Model 在同一不可变实现修订冻结汇总和去重明细计划，Service 通过 Model Client SDK 以 `result_kind=details` 单独发布明细。汇总卡片把 `subject_id`、`bucket` 写入应用参数。明细保持原日期区间和粒度，对 `bucket` 等值筛选，保留非整月边界及全期区间。可展示主体、期间、去重对象标识与已有主体名称。明细按稳定键分页且不补零，同口径跨页总条数应与汇总一致，来源变化时无跨请求快照保证。点击、分页和对账仍须在重启后的正式应用中验收。

analytical Consumer Descriptor 的结果可筛选字段只从冻结计划输出派生，不在 `data_config` 另存 `filterable_fields`；明细的 `bucket` 等值筛选使用同一执行路径。历史分项验收与未覆盖项见[已留存的验收结论](../plan/ADDP%20Workbench数据服务消费与数据应用专题.md#22-已留存的验收结论)。

首期不包含：

- 跳转到任意 URL、外部应用或未声明页面；
- 动态替换 ServiceReference、operation、字段名或查询模板；
- 多页面导航、面包屑、返回栈和跨页面状态恢复；
- bbox、范围刷选、多选集合、框选、级联树或任意值转换；
- Renderer 之间直接发请求、直接持有对方实例或共享私有状态。

多页面下钻必须等多页面模型单独确认后，再复用 Application Parameter 状态；不能为首期同页联动预埋隐藏页面或通用导航动作。

#### 5.4.2 Renderer 与 Workbench Runtime 的职责

三类共享 renderer 只发出统一的 `result-select` 意图，payload 固定为当前结果中的 `row_index`，不携带 ServiceReference、目标 Component、参数名或任意查询片段：

| Renderer | 选择来源 | `row_index` 来源 |
| --- | --- | --- |
| Table | 用户点击当前页的一行 | 当前页原始 rows 下标 |
| Chart | 用户点击 bar、line point 或 pie item | ECharts `dataIndex`；Chart 不在客户端排序或聚合，因此仍对应原始 rows |
| Map | 用户点击一个 Feature | 构造 Feature 时保留的原始 rows 下标，不依赖 tooltip 字段 |

`WorkbenchRendererHost` 负责把三个 primitive 的事件归一化，Data Application Runtime 再用源 Component 当前的原始 rows 和 `selection_bindings` 读取字段值。共享 renderer 不读取选择绑定，不持久化选择，也不认识 Workbench 领域模型。

一次选择的运行语义固定为：

1. 先读取并校验该选择绑定的全部 assignment；任一字段缺失、类型不兼容或必填目标收到 `null` 时，整次选择不修改任何参数；
2. 原子更新 Application Parameter 状态，参数区同步显示新值；
3. 根据 `parameter_bindings` 推导并去重受影响 Component，把它们的 cursor 全部重置到第一页；
4. 并行查询受影响 Component，每个 Component 独立显示 Service 错误，已更新参数不因局部请求失败而回滚；
5. 同一目标的快速连续选择采用 last-selection-wins，请求序号较旧的响应不得覆盖较新的结果；由 props 更新或查询完成引起的 renderer 重绘不得再次发出选择事件。

参数控件、源组件定位与输入提交见[参数控件与查询提交](#77-参数控件与查询提交)；选择事件与原子赋值仅由本节定义。

#### 5.4.3 保存与校验

`selection_bindings` 属于 Data Application 草稿和不可变 Application Revision 快照，不单独建表，不增加运行 API，也不保存用户实际选择值或查询结果。该字段是 `addp.workbench_data_application/v1` 当前契约的附加集合：缺失时由同一规范化主路径收敛为空数组，既有不可变 Revision 保持原文和原行为；Backend 不增加 v1/v2 双运行分支。

Workbench Backend 在草稿保存和发布时必须使用已读取的 Consumer Descriptor 严格校验：

- 源 Component 存在，同一源 Component 只有一条选择绑定；
- assignment 的源字段同时存在于源输出契约和 `query_template.select`；
- 源字段是 `string | bool | int | bigint | float | double | decimal | date | time | timestamp | uuid` 标量，不接受 geometry、array、json、bytes 或 unknown；
- Application Parameter 存在，同一条选择绑定不能重复写入同一参数；
- 源输出 `FieldType` 与该 Application Parameter 所有目标 Component Filter 的输入 `FieldType` 完全一致，首期不做字符串、数值、日期或单值/数组的隐式转换；
- 必填 Application Parameter 的源输出字段必须声明为非 nullable；目标 Filter 必须是现有标量操作符，`in | not_in | is_null | is_not_null` 不进入首期选择绑定；
- Descriptor fingerprint、Component 配置、Parameter Binding 和 Service 最终执行权限继续走已有校验，不因联动新增旁路。

编辑器按上述校验过滤源字段和目标参数，以只读形式预告由 Parameter Binding 推导的受影响组件。Backend 在保存时作最终校验。

### 5.5 单页 Wallboard 展示模式

**Application Display Mode / 应用展示模式** 随页面发布，由 `page.display_mode` 指定。两种模式共用组件、绑定、运行入口和访问者授权。

| 模式 | 十二列布局行为 |
| --- | --- |
| `desktop` | 按组件高度自然滚动。 |
| `wallboard` | 将所有 placement 布局行排入扣除页头、参数区后的当前视口，由组件处理内部滚动和 resize。 |

历史 Revision 缺少模式时按 `desktop` 读取，新建、更新与发布必须显式选择合法枚举。两种模式都可调用 Fullscreen API，监听 `fullscreenchange`；屏幕尺寸、缩放与全屏状态只在浏览器使用。画布拖拽缩放、主题切换和电视遥控未纳入。浏览器自动刷新见[应用刷新策略](#56-wallboard-应用刷新策略)。

### 5.6 Wallboard 应用刷新策略

**Application Refresh Policy / 应用刷新策略** 随 `addp.workbench_data_application/v1` 发布。`page.refresh_interval_seconds` 只允许 0（关闭）、30、60 或 300；desktop 必须为 0。既有快照缺失按 0 读取，新建、更新和发布校验显式整数。

- **首次查询**　按[运行恢复](#813-运行恢复与异步生命周期)完成首查后开始计时。
- **等待与恢复**　手工查询、联动或组件查询未完成时跳过该轮，重等完整间隔。隐藏停表，恢复可见立即刷新，离开销毁定时器。
- **局部失败**　按当前参数有界读取，保留参数、其他成功结果及后续刷新。请求失效和旧结果处理见[运行状态](#813-运行恢复与异步生命周期)。

刷新只在前台浏览器运行，无服务端轮询、任务、缓存或新增运行 API。物化、昂贵统计及告警归上游；页面轮播、自定义 cron、秒级刷新、失败通知和跨终端同步未纳入。

### 5.7 Wallboard 应用呈现区块

稳定概念为 **Application Presentation Sections / 应用呈现区块**。它只控制正式运行入口的页面说明和查询交互是否显示，不改变 Data Application、Component、Parameter、Binding、查询模板或授权。页面快照增加唯一正向列表：

```json
{
  "page": {
    "display_mode": "wallboard",
    "refresh_interval_seconds": 30,
    "visible_sections": ["title", "parameters"]
  }
}
```

当前区块固定为：

| 值 | 显示内容 | 隐藏时仍保留 |
| --- | --- | --- |
| `title` | `page.title` 与 Data Application 说明 | 修订状态、刷新状态和全屏入口组成的紧凑工具栏 |
| `parameters` | Application Parameter 控件区 | 当前参数状态和 Parameter Binding 仍在内存中参与查询 |
| `query_actions` | “查询全部”、Component“查询”和 Table 分页操作 | 自动刷新、Selection Binding 和错误提示 |

约束固定为：

1. `visible_sections` 是必填、无重复的枚举列表；新建默认包含全部三个区块，既有不可变 Revision 缺失时由同一快照规范化主路径收敛为全部显示；
2. `desktop` 必须包含全部区块，只允许 `wallboard` 隐藏；切换回桌面时编辑器立即恢复全部区块，不增加桌面简洁模式；
3. 隐藏 `query_actions` 时 `refresh_interval_seconds` 必须为非零合法档位，以保证 Descriptor 加载后仍有唯一首次查询主路径；
4. 隐藏 `parameters` 时，每个必填 Application Parameter 必须有默认值，且该默认值对它绑定的每一个 Component Filter 都是运行时有效输入；不能发布一个只能报“缺少必填参数”且又没有输入入口的页面；
5. 修订状态、自动刷新状态、全屏入口、Component 标题、加载与查询错误始终可见，不进入可隐藏列表；隐藏区块不能抑制授权、契约变化或失败提示；
6. 运行页标题使用发布快照中的 `page.title`；Data Application `name` 继续作为聚合身份、列表和目录名称，不再错误替代页面呈现标题。

本段不增加自定义 CSS、任意 DOM selector、按 Component 隐藏、悬浮工具栏、编辑/运行双快照、匿名 kiosk URL 或第二套 renderer。全部配置继续随 Application Revision 不可变发布。

### 5.8 Data Application 资产运营指标评估

“资产运营”不能被收敛成一张跨模块总表。Data Application、承载它的 application Asset、底层 Query Service 和 Task Execution 是不同聚合，必须先区分各自事实，再讨论展示：

| 运营问题 | 唯一事实 owner | 当前可用事实 | 明确不能推断 |
| --- | --- | --- | --- |
| 有多少 application Asset、处于什么状态 | Asset | `asset.assets` 的类型、状态、上架时间 | Data Application 发布不等于 Asset 已上架 |
| 有多少申请、授权和评价 | Asset | Application、Authorization、Rating 及其时间与状态 | `effective` Authorization 只能称“有效授权”，不能称“活跃用户”或“已使用” |
| 某个 Data Application 被多少人成功打开 | Workbench | 当前没有持久化的运行准入事实 | Runtime API 日志、页面曝光、Catalog 点击和 Portal 打开按钮都不能替代成功运行准入 |
| 某个 Query Service 被调用多少次、结果如何 | Service owner 写入的 System Audit Event | `service.query.executed | exported` 的服务身份、结果、返回行数、错误码和查询形状指纹 | 不能反推调用来自哪个 Data Application；同一 Service 可以被多个消费者复用 |
| 任务执行量、成功率、耗时和积压 | execution owner 写入 `common.task_executions`，Monitor 只聚合 | 统一 Execution 事实 | Data Application 在线打开、参数查询和 wallboard 刷新不是 Task 或 Execution |

Asset 按资产身份统计，同一应用可对应发布说明、期限与评价各异的多个资产。Service 可以统计调用量、成功／拒绝／失败、用途、返回行数与错误码。Workbench 当前只展示发布状态与 Revision。

应用级使用量须先由 Workbench 持久化成功运行准入，才能统计次数、独立用户与 Revision 分布；拒绝属于安全审计。组件调用归因另需受信消费上下文。不得据此引入综合热度分、跨模块私表读取、Workbench 租户全量审计权或浏览器自报的应用身份。

第一阶段实现继续复用 Asset 唯一的 `GET /assets/stats/dashboard`，通过可选 `type_code` 与 `asset_id` 收敛统计范围：无参数表示全部资产，`type_code=application` 表示全部数据应用资产，同时传入 `asset_id` 表示该类型下的具体 Asset。接口返回资产状态、申请待审 / 通过 / 驳回、近 30 天上架与申请趋势、评价数与均分；授权指标固定为当前未过期且已完成履约的 `effective` Authorization 按 `user_id` 去重数，字段命名为 `effective_authorized_users`，删除含义模糊的 `authorization_active`。指定 Asset 不存在、跨 Tenant 或与类型不匹配时返回不存在，不返回伪造的全零结果。

该统计接口同时读取 Asset Entry、Application、Authorization 和 Rating 四类私有事实，因此管理端调用必须同时具备四类只读 Permission；不能因结果是聚合值就只校验 Asset Entry 读取权限。前端运营看板默认选择全部数据应用资产，可切换到全部资产或具体数据应用 Asset；范围提示必须明确“仅统计 Asset 自有事实，不代表应用访问活跃度”。

### 5.9 外部 BI 消费服务契约

外部 BI 独立消费 Service，不读取 Workbench 应用、Revision、renderer 或 Asset 私表。

第一版只采用用户委托 OAuth。外部 BI 使用独立注册的 OAuth Client，通过 Authorization Code + PKCE 获得绑定当前 User、当前 Tenant Membership 和当前 Role Assignment 的短期 User Access Token，并按 Refresh Token Family 规范轮换。Consumer Catalog、Descriptor 与私有 Query Service 执行均携带同一 Bearer，由 Service 实时校验 `service.data_read.execute` 和后续 Resource Grant / Policy。

外部客户端不得复用 `addp-cli`、`addp-workbench`、`addp-service` 等内置客户端，或通过 Client Credentials 获得通用租户数据权限。禁止查询代理、BI 专属端点、手工复制 Token、静态 Token、数据库直连和 JDBC／ODBC 旁路。客户端只读消费投影，无需解析管理 DTO、SQL 或引擎配置。

API Consumer Credential 仅用于获准的数据面操作，不能生成用户 AuthContext、访问消费控制面或替代用户委托。凭据范围见[API 设计规范](addp-API设计规范.md)及[授权上下文规范](addp授权上下文规范.md)。

按[消费目录与执行入口](#64-service-consumer-catalog-与唯一-api)用同一 Bearer 发现服务并调用声明的 operation。按输入契约编译结构化查询，按输出契约建类型。刷新用 query intent，导出见[单次响应与完整性规则](#88-有限导出)。401 触发标准刷新或重新授权，403 表示当前请求被拒绝，须区分调用资格、来源授权和数据保护，指纹变化停止自动刷新。

System 已提供面向租户管理员的外部 OAuth Client 注册治理：客户端固定为无 Client Secret 的 Public Client，只接受 Authorization Code + PKCE、`addp.api` scope / audience 和受约束的 redirect URI；支持查询、创建、更新、停用、恢复、并发版本与审计。停用会在同一事务中取消待处理授权请求并撤销该客户端的有效 Refresh Token Family，恢复只允许建立新的用户授权，不恢复历史会话。租户 Client 的授权请求和授权决定还必须由该 Client 所属 Tenant 的 User AuthContext 完成，不能跨 Tenant 借用。

正式“可直接照做”的产品接入指南仍须等待真实 BI Connector 完成 OAuth、Descriptor、cursor、刷新、权限撤销和契约变化验收，再把经过验证的请求样例整理成文。具体 BI 品牌只是验收载体，不进入 Service Descriptor 或 ADDP 核心领域模型。

#### 5.9.2 Python Service Consumer SDK

通用 SDK 的唯一位置为 `common-python/addp_common/client/service.py`，公开类型由 `client/__init__.py` 导出，测试位于 `common-python/tests/test_service_client.py`。SDK 分页读取 Consumer Catalog、校验 Descriptor 与冻结指纹、在配置的服务调用入口执行 Descriptor 声明的相对 POST query 路径。平台入口提供目录和 Descriptor，Descriptor 顶层的 `published_origin` 来自 Service 部署配置，独立于契约指纹。SDK 在发送用户凭据前核对该值和客户端指定的服务调用 origin，并按不透明 cursor 返回契约类型及原始 records；不依赖 pandas、GeoPandas 或具体业务字段。

`ServiceConsumerClient.from_cli_session()` 按需加载 CLI Browser Login、OS Keychain 与轮换会话能力，不顶层加载桌面认证依赖。SDK 已取得真实普通表、空间表和多服务只读消费证据；它不替代 Power Query 宿主、callback state、外部 Client 生命周期及真实 BI 产品验收。

### 5.10 Application Parameter Preset

**Application Parameter Preset / 应用参数预设** 随草稿和不可变 Revision 保存，只有稳定 `key`、显示 `name` 和完整 `parameter_values`，无独立 CRUD、授权或发布。限制数量、key、名称和值类型；参数集合必须精确匹配，每个值须通过全部绑定目标的 Descriptor 类型和操作符校验。预设不含服务引用、查询、结果、cursor、凭据或 URL。

选择预设时原子替换参数，依[运行恢复](#813-运行恢复与异步生命周期)作废受影响请求，再执行现有“查询全部组件”。手工或联动改值清空预设选择，恢复默认读取参数的 `default_value`。

运行链接只接受一个 `preset=<key>`，按当前发布 Revision 解析。未知、空白或重复 key 回到应用默认值；不接收 JSON、原始参数值或草稿预设。无参数或无已发布预设时隐藏控件。个人预设、最近使用、跨应用模板、继承、部分覆盖和运行态持久化均未纳入。链接授权见[交付链接与受限访问](#911-数据应用交付链接与受限访问)。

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

列表在 `total` 与分页前过滤，详情复用相同 owner 判定。当前目录限本 Tenant 持有 `service.data_read.execute` 的用户和启用了 REST Query operation 的 `active` 服务。私有查询服务还须按[调用资格](#94-服务统一授权模型)逐项限定。列表、按 ID 读取 Descriptor 和实际执行共用服务范围，禁止管理列表分页后再过滤、N+1 或另建 ACL。目录命中不能代替执行时复核。

`active + rest_api.enabled=true` 要求 Descriptor 具备非空输出字段、有效稳定键及至少一种 REST 格式。创建、更新和恢复 `active` 复用同一校验。不符合的历史记录一次性迁为 `error`，发布者补齐契约后重新发布。

数据面调用当前 Descriptor 所声明的 Service operation。Workbench Backend 不提供通用 `/execute` 或复制查询内核。

## 七、动态参数与查询

本章维护参数输入、值域与请求编译；持久字段见[Component 参数与查询配置](#52-component-参数与查询配置)，选择赋值见[Selection Binding](#54-组件联动与受控下钻设计)。

本章导航：[字段筛选](#71-字段筛选参数) · [服务命名参数](#72-服务级命名参数) · [参数选项](#73-参数选项) · [保存与运行](#74-保存与运行) · [输入契约](#75-query-service-输入契约) · [名称回显](#76-应用参数名称回显) · [控件与提交](#77-参数控件与查询提交)。

### 7.1 字段筛选参数

Query Service 结构化请求支持 `select`、`filter`、`order_by`、cursor `page` 及 `json | csv | geojson`。可声明的筛选为 `eq | ne | lt | lte | gt | gte | in | contains | is_null | is_not_null | bbox_intersects`。控件由 Descriptor 字段类型、操作符及空间能力决定。

`contains` 仅在 string 字段且引擎具备文本筛选 Provider 时声明，按区分大小写的字面子串处理，通配符无特殊含义。人员选择的可选昵称筛选留空不生效，查询覆盖整个结果集。参数变化及游标处理见[运行恢复](#813-运行恢复与异步生命周期)。

### 7.2 服务级命名参数

命名参数在固定 SQL 内部计算前绑定。Outdoor 重叠度因此先绑定两个人员 ID，再计算集合、交集和分母。字段筛选约束查询输出，两者可共用一次执行请求。

- SQL 模式发布时声明 `named_parameters` 的稳定名称、FieldType、必填性、说明和可选默认值。表模式不声明。
- `:name` 只引用标量，定义与引用须完全一致。Service 拒绝缺失、额外或类型错误的值，通过共享运行层绑定，禁止字符串替换、标识符、排序表达式或 SQL 片段参数。
- Workbench 仅读取指纹覆盖的 `input_contract.named_parameters`，用现有绑定生成 `QueryExecutionRequest.parameters`。

### 7.3 参数选项

固定选项由 Descriptor `options` 提供类型化 `value` 与 `zh-cn/en` 名称。组件编辑、默认值、预设、预览和运行共用参数控件，快照不复制选项。显式多目标绑定须同类型，允许值取交集。空交集或共同值的名称冲突须定位组件并阻止保存或发布。默认值、预设与选择联动均受最终值域约束。Descriptor 未加载或指纹失配时禁用相关输入和查询。

候选也可来自 Service 声明的有界选项查询、另一已发布服务或手工输入。禁止直查来源表或无界 `SELECT DISTINCT`，样例不证明完整值域。Outdoor 同源人员列表直接读取 `person_id`、`person_nickname` 和指标，分别将稳定 ID 写入 `person_id_a` 与 `person_id_b`，对应重叠度命名参数。

### 7.4 保存与运行

Workbench 将运行值编译为同一结构化 `QueryExecutionRequest`，不拼接 SQL。字段谓词以 `AND` 合入 `fixed_filter`。未提交的可选项不生成谓词，缺少必填项由前端和编译层拒绝。当前值优先于默认值，仅驻留页面会话。保存及发布遵循[参数与查询配置](#52-component-参数与查询配置)与[草稿、修订与并发](#532-草稿修订与并发)。

### 7.5 Query Service 输入契约

Service 用实际执行校验同源投影字段选择、操作符、排序、命名参数、稳定键、分页上限及格式，类型复用 ADDP FieldType。未声明的命名参数返回空数组，Workbench 以 [Descriptor](#61-消费描述职责) 和 Swagger 为准。

### 7.6 应用参数名称回显

应用参数允许配置 `display_source: {source_component_id, label_field}`；显示来源不是另一份参数值或查询模板，取值字段仍由现有 Selection Binding 唯一确定。名称字段须为源组件已查询、可选择的 string 输出，取值字段必须允许 eq。保存和发布均验证来源、绑定、字段及契约，删除来源同步清理引用。搜索向导在能力满足时直接使用用户已选的名称字段；已有应用由筛选设置显式配置。

浏览器经源组件的 Service Consumer Descriptor query operation 按当前原始值精确查名：保留固定过滤、排序及命名参数，移除目录动态搜索和分页游标，最多取两行。完整唯一匹配行的非空名称才能回显；不存在、歧义、空名称及失败明确提示。参数或上下文变化立刻清除旧名称，较旧响应不得覆盖新选择。昵称不持久化，重新打开、恢复默认及切换预设均重新解析；试查和取消保留原有隔离语义。此名称只用于参数控件，不替代图表自己的服务返回名称。

### 7.7 参数控件与查询提交

本节维护输入、定位与提交交互；选择事件、原子赋值、受影响组件和游标处理统一见[Renderer 与 Workbench Runtime](#542-renderer-与-workbench-runtime-的职责)，名称查询独立遵循[名称回显](#76-应用参数名称回显)。

#### 7.7.1 手工输入与结果选择

未配置 Selection Binding 的 Application Parameter 继续复用共享输入控件，并按既有查询操作提交，不改成逐键自动查询。已配置 Selection Binding 的条件只显示选择状态、源组件入口和非必填条件的清除操作，不再提供手填原始值输入框；底层仍只维护同一份原始参数值，不建立第二份不可见的 interaction state。

#### 7.7.2 源组件定位与选择弹窗

“从…选择”在同页滚动并聚焦源组件，无额外查询或 URL 变化。源组件展示选择动作及目标参数，赋值成功提示与下游查询结果分别呈现。组件说明在运行和预览一致显示，参数名称走[名称回显](#76-应用参数名称回显)。组件试查、初始值和预设的选择弹窗共用画布，只查询对应来源并回填当前编辑条件，取消不回写。

#### 7.7.3 控件位置与键盘提交

参数的全部绑定仅指向一个选择源组件，且该参数不是选择赋值目标时，控件放在该组件结果上方，其余放顶部。位置由显式绑定派生。两处共享参数值、输入组件和契约校验，由 `parameters` 区块开关统一控制。恢复默认和预设覆盖完整参数集合，预览与正式运行一致。

手工输入由组件“查询”或顶部“查询全部组件”提交，重查重置游标。自由文本回车复用对应按钮及可执行条件。输入法确认、按键重复、组合键与下拉确认均不提交。

## 八、渲染体系

配置示例：[Table](#82-table-renderer-config) · [Chart](#83-chart-renderer-config) · [Map](#84-map-renderer-config) · [Value](#85-value-renderer-config)。共同约束见[字段呈现](#810-字段呈现规则)、[结果完整性](#87-结果完整性原则)和[运行布局](#812-运行布局与选择反馈)。

当前 renderer 固定为：

| Renderer | 开放条件 |
| --- | --- |
| `table` | 输出契约为表或等价字段集合 |
| `chart` | 输出包含可作为维度和指标的标量字段 |
| `map` | 输出契约声明空间能力和明确空间字段 |
| `value` | 输出为唯一完整行，且显式选择 1–4 个数值字段 |

### 8.1 `common-frontend` 与 Workbench 边界

仓库已经按重依赖把 `common-frontend` 拆分为 `basic / map / graph / dag` 等子包。Workbench renderer 必须沿用该边界，不新建同时捆绑 Element Plus、ECharts 和 OpenLayers 的大型 `analytics` 包。

| 能力 | 放置位置 | 组件 | 边界 |
| --- | --- | --- | --- |
| 表格结果 | `common-frontend/basic` | `TabularResultRenderer` | 渲染当前页字段和行并发出当前结果选择事件；cursor 仍由宿主维护 |
| 单值结果 | `common-frontend/basic` | `ScalarValueRenderer` | 显示服务返回的唯一行标量结果，不做求和、计数或口径推断 |
| 图表结果 | `common-frontend/chart` | `ChartRenderer` | 使用 ECharts 渲染已完整的有界表格结果 |
| 空间结果 | `common-frontend/map` | `GeoJSONResultRenderer` | 复用 `MapContainer`、OpenLayers、CRS registry 和底图 profile |
| 渲染编排 | `workbench/frontend` | `WorkbenchRendererHost` | 选择 renderer、适配 Service 结果、判断完整性并处理 cursor |

ECharts 与 OpenLayers 的目标版本统一见[技术栈规约](addp技术栈规约.md#地图与可视化)，Workbench 不另立版本基线。`common-frontend/chart` 的 ECharts peer dependency 及地图入口依赖分别以 [Chart 包声明](../../common-frontend/chart/package.json)和 [Map 包声明](../../common-frontend/map/package.json)为准，由消费模块自行声明并维护锁文件；按需引入与运行时去重见[共享前端架构](../../common-frontend/docs/ARCHITECTURE.md#使用方法)。

共享 primitive 接收归一化数据、字段与展示配置，发出排序、分页、选择、bbox 或地图视角意图。它使用共享主题与双语 i18n，不发请求、读取 Token 或持久化业务状态。

十进制精度与原始值保持规则统一见[原始值与共享格式化](#8103-原始值与共享格式化)。

现有 `TablePreview` 和 `GeoJsonPreview` 继续表示 Manager 式数据预览：它们消费预览响应结构并包含原始内容展示，不改名或扩张为 Workbench 结果 renderer。新增组件不保留另一个 Workbench 私有同功能实现。

Data Application Component 中的 `renderer_type` 是 `renderer_config` 的可辨识标签。Backend 必须使用 `table | chart | map | value` 四个具体 DTO 严格解码并拒绝未知字段，不使用无约束 `map[string]interface{}`。不为 renderer config 另增一个与 Data Application `version` 并行的版本字段。

### 8.2 Table Renderer Config

```json
{
  "columns": [
    "person_id",
    "activity_count"
  ],
  "field_presentations": [
    {
      "field": "person_id",
      "label": "人员"
    },
    {
      "field": "activity_count",
      "label": "活动数",
      "precision": 0
    }
  ]
}
```

`columns` 是按显示顺序排列的字段名数组，须为 `query_template.select` 的非空子集。查询字段还可包含仅供联动使用的列，隐藏只影响表格显示，保留请求、原始结果、联动、导出及快照。两处须显式配置，不能按字段名自动隐藏。配置标签、单位、精度及日期时间格式见[字段呈现规则](#810-字段呈现规则)。

排序属于 `query_template.order_by`，翻页由 Workbench 维护 cursor 栈。Table 无跨页重排、聚合、行编辑、分组、透视、合计或计算列。

### 8.3 Chart Renderer Config

```json
{
  "chart_type": "bar",
  "dimension": "person_id",
  "measures": [
    "activity_count"
  ],
  "field_presentations": [
    {
      "field": "activity_count",
      "label": "活动数",
      "precision": 0
    }
  ]
}
```

`dimension` 是维度字段名，`measures` 是度量字段名数组；字段标签和格式统一通过 `field_presentations` 声明，见[字段呈现规则](#810-字段呈现规则)。

- `chart_type` 第一阶段固定为 `bar | line | pie`；
- `bar` 使用一个标量维度和 1–5 个数值度量；
- `line` 使用一个可排序标量维度和 1–5 个数值度量，`query_template.order_by` 必须明确包含该维度；
- `pie` 使用一个标量维度和恰好一个数值度量；
- Pie 的度量值必须是有限且非负的数值，不对负数、`null` 或非数值做隐式绝对值、归零或过滤；
- Chart 不执行求和、分组、透视、补点、客户端排序或“其他”合并，服务结果必须已具有目标粒度；
- Chart 上限 500 行，Pie 上限 20 项，超限或部分结果按[结果完整性](#87-结果完整性原则)处理。

Chart 可显式启用 `total_as_value: true`：维度必须已配置 `temporal_format=period` 与有效的参数绑定，度量限制为 1–4 个且每个度量显式声明显示精度。Renderer Host 根据成功查询参数中的全期／按月粒度，在现有共享 ScalarValueRenderer 与 ChartRenderer 之间选择呈现；未启用时保持图表。全期必须是完整唯一行，空结果、多行、部分结果或无效数值不得取首行、求和或补零。数字卡片沿用度量名称、单位、精度和状态规则，并发出原始行的选择事件；CSV 和查询主路径不变。日期范围说明仍使用成功查询参数快照。该选项不增加 Service 能力、数据源、独立组件或渲染器类型。

Chart 可显式选择 `result_name_field` 展示当前查询对象名称，字段必须是当前 Consumer Descriptor 输出且已 select 的 string 字段，名称标签复用该字段的 `field_presentations.label`。Renderer Host 只读取本组件成功查询的完整结果：所有行名称一致时显示该名称（全期与按月规则相同），全为空时显示未提供名称，部分结果、混合空值、非字符串或不同名称时提示无法确定单一名称，不猜取第一行。参数改变后名称与结果同时清除，迟到请求不能覆盖新名称。查询和选择仍使用原始标识，配置随应用修订冻结；不从目录当前页、其他组件结果或输入字段名推断名称，不额外查询。指标服务的名称由 Model 既有主体显示名称契约提供，Workbench 不依赖 Model 内部结构。

全期数字卡片的桌面排版与快照隔离见[运行布局与选择反馈](#812-运行布局与选择反馈)。

### 8.4 Map Renderer Config

```json
{
  "geometry_field": "geometry",
  "label_field": "person_name",
  "tooltip_fields": [
    "person_id",
    "activity_count"
  ],
  "style": {
    "mode": "continuous",
    "field": "activity_count",
    "palette": "primary",
    "legend_title": "活动数"
  }
}
```

- `geometry_field` 必须是 Descriptor 空间契约明确声明的 geometry 字段，不默认为 `geom` 或 `geometry`；
- `label_field` 可选，`tooltip_fields` 只能引用输出契约字段；
- 当前 Map 配置不接收 `base_map_profile_id`；按组件选择底图 profile、保存引用及失效检查尚未实现，规划约束见[后续能力清单](../plan/ADDP%20Workbench数据服务消费与数据应用专题.md#一延期能力)；
- `style.mode` 只允许 `uniform | categorical | continuous`；`categorical` 使用已选标量字段，`continuous` 使用已选数值字段；
- `style.palette` 只保存受控的 ADDP 主题色板标识，共享 renderer 在运行时解析主题变量；快照不保存原始颜色、函数或任意样式 DSL；
- 专题样式只对当前服务已返回的值进行分类或连续映射，不产生聚合、业务分级或指标口径；
- 地图根据 Descriptor 的 SpatialInfo 和 CRS definition 进行展示转换，不把 GeoJSON 坐标无条件当作 WGS84；
- 第一阶段只消费 Query Service 的 GeoJSON FeatureCollection，最多 1000 个 Feature；`page.has_more=true` 时不把局部 Feature 当作完整地图；
- Tile Service、自定义分级阈值、热力图、聚合点、三维和任意样式 DSL 暂不进入当前阶段。

### 8.5 Value Renderer Config

```json
{
  "items": [
    {
      "field": "activity_count",
      "label": "活动数",
      "unit": "次",
      "precision": 0
    }
  ]
}
```

- `items` 只允许 1–4 项，字段必须是已选择的数值输出字段，同一字段不得重复；
- `label` 和 `unit` 是 Data Application owner 的显式展示配置，不改变服务字段语义；`precision` 只允许 0–8；
- Value 必须收到 `page.has_more=false` 且恰好一行结果；空结果、多行结果或非有限数值均显式拒绝渲染；
- Value 不在浏览器中求和、计数、取第一行或计算面积；服务必须返回已具有正确口径的唯一汇总行。

### 8.6 通用空间数据应用组合

空间探索向导只用于空草稿，确认后生成普通 Snapshot，使用十二列布局和以下组合：

| 角色 | 输入与绑定 |
| --- | --- |
| Value | 汇总服务，经必填参数限定到唯一完整行 |
| Chart | 同一汇总服务的完整分布，显式选维度和度量 |
| Map | 空间明细服务，显式选名称、提示、专题字段、样式与色板 |
| Table | 同一明细服务，显式选明细列 |

共享参数等值绑定 Value、Map 和 Table，Chart 维度经 Selection Binding 回写。向导读取两个 Descriptor，核验两侧 `eq` 能力及字段类型一致、Chart 维度与参数类型一致、度量为数值、geometry 来自 `primary_geometry_field`、专题字段符合样式。应用名、参数标签、默认值及 Value 精度由用户填写。服务、字段、单位、精度、图例和色板在确认前可见，标题可用 i18n 通用名称。

生成后交由普通编辑、预览、保存和发布链路验证。向导无独立 Template、`spatial_exploration` 标记或 API，本身不预览、执行或发布服务。已有组件时需新建应用或先显式清空组件。

小规模空间结果继续使用 Query Service 的完整有界 GeoJSON。当业务要求超过 1000 个 Feature、多级别加载或地图视窗驱动加载时，必须先定义 Tile / OGC Features 的稳定 Consumer Descriptor 和受控 operation，不得让 Workbench 直连引擎或复用 Manager 预览接口。

### 8.7 结果完整性原则

Table 可浏览当前页。Chart 与 Map 只在指纹匹配、`page.has_more=false` 且数量在各自上限内渲染，超出时提示缩小筛选或使用上游合适的服务。Graph、媒体、三维及专用大屏 renderer 须等真实输出契约和内容读取能力就绪再扩展。

### 8.8 有限导出

Table、Chart 导出 CSV，Map 导出 GeoJSON。当前结构化查询只向同一 Service operation 发送一次请求，`limit` 同时受 Descriptor 的 `page.max_limit` 和 renderer 上限约束，不另存 `max_features`。只有 `page.has_more=false` 才保存文件；否则丢弃内容，提示缩小筛选范围。禁止追逐 cursor 拼页。导出不修改应用或指纹、不保存结果副本，也不新增导出 API 或后台任务。

权限沿用[用户交互](#91-用户交互)中的 Service 查询授权。限制输出格式无法阻止已获准读取相同 JSON 的用户自行转换。更高上限、自动翻页、异步文件和对象存储交付属于后续 Transfer／任务体系，须另定导出权限。XLSX、PDF、图片和 Shapefile 不在当前范围。

导出审计由 Service owner 负责。Service 查询执行面必须区分普通查询和显式导出，成功与拒绝都记录结构化审计事件，至少包含：

- Principal、Tenant 和 Request ID；
- `service_type`、`service_id` 和服务版本；
- 输出格式、返回数量、`has_more` 和执行结果；
- 排除字面值的 `query_shape_fingerprint`；
- 稳定错误码或拒绝原因。

审计不得记录筛选字面值、参数值、返回行、空间要素、SQL、cursor、Token 或原始请求 Body。Service 执行面审计必须覆盖公开查询执行路由，不能仅依赖管理面中间件，也不能由 Workbench 伪造 owner 审计事件。

普通查询与显式导出继续使用同一个 Query Service operation。客户端通过 Descriptor 声明的可选请求头 `X-ADDP-Query-Intent: query | export` 表达用途，缺省为 `query`；该头不授予额外能力，只用于 owner 审计事件分类。Gateway 共享 CORS 必须允许该请求头，并暴露 `X-ADDP-Has-More`、`X-ADDP-Next-Cursor`、`X-ADDP-Service-Version` 和 Request ID 等有界响应事实。CSV 与 GeoJSON 必须返回相同的分页和服务版本响应头。

### 8.9 保存前整页预览

编辑器以全页对话层打开归一化 Snapshot 内存副本，要求应用名称、页面标题、至少一个组件和合法呈现区块。`workbench/frontend` 的同一画布也读取已发布 Revision，统一提供联动、renderer、查询、翻页、导出、全屏和前台刷新。展示模式控制布局，预览容器可限制高度。

预览遵循[运行读取与请求隔离](#813-运行恢复与异步生命周期)，无独立路由、Backend API、临时记录或认证。关闭时销毁参数、结果、cursor、错误和定时器。试用值仅通过显式[设为应用初始值](#212-画布联动与预览回写)回写。

### 8.10 字段呈现规则

Workbench 的正式运行入口必须比 Manager 数据预览和 Service 服务预览更贴近业务用户。Service Consumer Descriptor 只提供可信的字段名、类型和原始注释；它不应为每个数据应用决定“显示为什么业务标签、使用什么单位和精度”。这些是 Data Application Component 在具体应用中的发布事实，统一称为 **Field Presentation / 字段呈现规则**。

本节导航：[字段配置与校验](#8101-字段配置与校验) · [有限值与动态维度](#8102-有限值名称与动态维度) · [原始值与共享格式化](#8103-原始值与共享格式化)。

#### 8.10.1 字段配置与校验

字段呈现规则位于 Table、Chart 和 Map 的 `renderer_config.field_presentations`，每项固定引用一个 renderer 已使用的输出字段，并只允许以下受控语义：

- `label`：所有标量字段均可声明，作为表头、图例、地图弹窗键名和主显示字段标签；
- `unit` 与 `precision`：只允许数值字段使用，精度为 `0..8`；
- `temporal_format`：日期与时间格式必须与输出类型匹配；统计期间可使用 8.3 节既有的 `period` 格式与显式参数绑定；
- `width`：只允许 Table 使用，范围为 `80..600` CSS px。

Backend 对重复字段、renderer 未使用字段、不匹配类型的格式、越界精度或列宽严格失败关闭。Frontend 不接受任意 formatter 名、函数或格式化代码；Table、Chart 和 Map 必须共享 `common-frontend` 内唯一的标签解析和标量格式化实现，Workbench 只负责根据 Descriptor 创作、保存并传入配置。未显式配置的字段使用 Descriptor `comment || name` 和原始值作为唯一默认行为，不引入域、服务 ID、业务字段名或 Outdoor 特例。

Component 编辑器从当前 renderer 实际使用字段生成一组字段呈现配置，预览与保存复用同一个 `buildRendererConfig()` 编译器，不维护另一套 renderer 组装逻辑。空间探索向导也通过同一同步函数生成普通 Component 配置，没有新增模板运行时、Outdoor 分支或样例字段。Backend 使用强类型结构和严格 JSON 解码校验上述约束，有效配置随草稿及不可变 Revision 直接保存。

#### 8.10.2 有限值名称与动态维度

`value_labels` 为有限值配置显示名称，每项只包含类型化 `value` 与 `label`，最多 32 项。本阶段支持 `string | bool` 字段；字符串精确区分大小写和空白，最长 1000 字符，允许空字符串；标签去除首尾空白后必填，最长 100 字符。禁止重复值、null、跨类型匹配、表达式和动态请求。未命中时按原值展示，null 仍显示缺失标记。映射只替换显示文本，状态规则仍对原始值求值；共享格式化器统一用于表格、图表维度/提示和地图标签/弹窗，不改变查询、导出或选择事件。创作界面和 Backend 同时按 Descriptor 校验，配置随不可变 Application Revision 保存。

人员昵称等可变化的维度属性不属于静态 `value_labels`。关联由服务侧基于显式键关系完成，输出同时保留稳定标识和显示名称；Workbench 仅通过 Consumer SDK 读取 Descriptor 与结果并选择展示字段。不得从当前目录组件的分页结果拼接名称，也不得直连 Model 或数据库。关联键唯一性、未匹配行保留和属性时点应由服务关联契约明确，不能让名称关联改变指标粒度或放大计算值。

#### 8.10.3 原始值与共享格式化

Table 的 `columns`、Chart 的 `dimension / measures`、Map 的 `label_field / tooltip_fields / style.field` 仍是字段身份与查询事实源。字段呈现规则只格式化 renderer 展示，不修改 rows，不改变选择联动、参数绑定或导出数据，不把标签当作字段名回传 Service。Value renderer 的 `items` 已以字段、标签、单位和精度表达同一职责，继续作为它的唯一配置，不再叠加第二份 `field_presentations`。

Service 返回的 decimal 字符串在表格、数值卡片及图表的数据标签和提示中，必须直接按原始十进制值与显式精度格式化，不得先转换为 JavaScript `Number` 而改变展示值。图表坐标计算可以使用有限浮点近似，但这一近似不能覆盖原始值的文本展示，也不能回写 Service 结果或应用快照。

字段查找、Descriptor 标签回退、数值格式化和时间格式化由 `common-frontend/basic` 的唯一纯函数承担。共享 Table 消费标签、列宽和单元格值；Chart 保留原始数值 series，在 tooltip 显示格式化后的值与单位，在度量轴标题集中显示单位而不向每个刻度重复追加，维度轴标题固定居中避免窄组件右侧截断；Map 只格式化弹窗主字段、属性键值和主题图图例。三者均不改写 Service rows，选择事件仍使用原始 `row_index`。

### 8.11 状态呈现规则

字段显示名、单位和精度解决“读得懂”，但最终应用还需要在不改变数据事实的前提下突出需要关注的状态。该能力统一称为 **State Presentation / 状态呈现规则**，是 Field Presentation 和 Value item 的受控子配置，不是 Service 过滤器、计算字段、告警任务、任意表达式或第二套 renderer。

每个可展示标量字段最多声明 8 条有序 `state_rules`。每条规则只包含 `operator`、`operand`、`label` 和 `tone`：

- `operator` 只允许 `eq | lt | lte | gt | gte`；所有受支持标量类型可使用 `eq`，大小比较只允许数值类型；
- `operand` 必须与 Consumer Descriptor 的字段类型一致，整数类型不能接受小数；
- `label` 是必填的业务状态标签，最长 50 个字符；
- `tone` 只允许 `info | success | warning | danger`，由 ADDP / Element Plus 主题语义色解析，不接受十六进制、RGB、CSS 变量名或任意颜色；
- 规则按快照顺序执行，第一条命中即停止；未命中时不显示状态。编辑器必须允许调整顺序，不能通过隐式阈值排序改变用户声明。

状态呈现必须保留格式化后的原值，并在支持文本展示的位置追加状态标签：Table 单元格和 Value 卡片直接显示语义状态，Chart 只在 tooltip 中显示，Map 只在 popup 中显示。Chart series 和 Map feature 的视觉编码继续分别由 Chart 配置和 Map `uniform | categorical | continuous` 主题样式负责，不能让状态规则形成第二套图形配色来源。原始 rows、导出内容、`result-select.row_index`、Parameter Binding、Selection Binding 和 Service 请求均不改变。

Backend 必须按当前冻结 Descriptor 对规则数量、操作符、operand 类型、标签和 tone 严格校验；Frontend 只提供与字段类型匹配的受控表单。共享匹配、格式化和语义状态解析归 `common-frontend/basic` 唯一所有，Table、Value、Chart 和 Map 只能组合该能力。任何示例阈值、状态标签、字段名或 Outdoor 事实只能保存进具体 Data Application Snapshot，不能进入生产代码或默认配置。

### 8.12 运行布局与选择反馈

最终应用的 Component placement 既是位置约束也是可用展示区域。Chart、Map、Table 等可伸展 renderer 必须填满卡片标题和固定操作区之外的剩余高度，不能继续使用固定 `420px` 形成大块无意义留白；移动端退化为纵向流式布局时仍保留受控最小高度。该行为只改变运行画布布局，不修改 Snapshot placement、查询契约或 renderer 数据语义。表格渲染宿主必须把剩余高度传递到共享表格的内部滚动区，分页区不参与压缩；大量结果行不得溢出覆盖分页按钮或截获其点击。

桌面运行与整页预览中，若一个独立横排内的组件均已切换为全期数字卡片，该排按内容高度呈现并带动下方组件上移；标题、说明、日期范围和多度量换行共同决定高度，不使用固定的缩小高度。与图表、表格混排或存在跨排组件时保留原网格行高，避免挤压其他内容。按月及参数失效后恢复保存的图表布局。编辑画布与大屏保持显式 placement；此适配不写回快照，不增加布局字段或查询。窄屏数字卡片同样按内容展开。

Map popup 必须在当前地图 viewport 内完整可见。点击靠近任一边界的要素时，由共享 Map renderer 使用受控边距自动平移地图，使 popup 完整进入视口；popup 自身保留最大高度和内部滚动，不能溢出后由 Workbench 页面裁切。自动平移只服务信息可见性，不改变数据查询、要素选择或持久视图状态。

Selection Binding 的源选择是浏览器会话内的瞬时交互状态，不进入 Data Application Snapshot。Chart 必须用主题语义色明确标识当前选中的数据项；源 Component 重新查询或 renderer 重建时选择态自然清空。选择触发目标 Map 重查时保留用户当前地图视野，不重新执行结果范围 `fit`，因此不出现无意义缩放动画；Map 的首次有效结果和用户主动查询仍可按结果范围定位。上述选择反馈不能复用 State Presentation，也不能把字段名、颜色值或 Outdoor 事实写入 Workbench 代码。

### 8.13 运行恢复与异步生命周期

草稿预览与发布运行共用 `DataApplicationCanvas`。按组件的 `service_ref` 读取当前 Descriptor，经[契约校验](#十契约变化)后，使用[当前用户身份](#91-用户交互)调用声明的 operation。参数、结果及 cursor 只在当前页面会话内保存。

已发布应用在所有 Descriptor 有效且必填默认值可执行时，以既有“查询全部组件”首查一次，随后按 [Wallboard 刷新策略](#56-wallboard-应用刷新策略)计时。数字 `0` 和布尔 `false` 是有效值，`is_null | is_not_null` 仅 `true` 启用。默认值缺失、Descriptor 不可用或契约漂移均阻断首查。桌面草稿显式查询，Wallboard 草稿沿用刷新策略。

| 状态或操作 | 唯一处理语义 |
| --- | --- |
| 契约指纹不一致 | `contract_error` 阻断执行，由所有者显式重绑并发布新 Revision |
| Descriptor 临时失败 | `descriptor_error` 保留提示，手工查询与前台刷新可重新读取 |
| 单次查询失败 | `query_error` 保留上次成功结果，允许同页重试；参数已改变时先清空旧结果 |
| Runtime Revision 读取失败 | 原页重试；应用 ID 变化先销毁旧画布并清空旧应用 |
| 参数变化 | 只按 Parameter Binding 推导受影响组件，立即失效其查询与导出，原子清空结果、分页和运行错误；未绑定组件保持不变 |
| 游标翻页 | 候选 cursor、页码、rows 和 Page Metadata 只在当前请求成功后一起提交，失败保留上一成功页 |
| 导出迟到 | 在 Blob URL、DOM link 和 click 副作用前复核 Component 与 request generation；过期响应不下载、不提示 |

所有异步成功、错误、loading 收尾、导航和下载副作用必须校验发起时的上下文，复用 `common-frontend/basic` latest-request coordinator 与 Workbench 唯一提交守卫。Component 的 Descriptor 与查询/导出、编辑页的 load 与 mutation、列表的 load 与 deletion、向导的 Catalog 与两类 Descriptor 分别持有独立 generation，不互相取消或提前结束 loading。服务、组件、路由、参数或查询配置变化，以及弹窗关闭、重新打开和页面卸载，均立即使对应旧请求失效。

发布、下线、组件删除和应用删除在确认框返回后再次校验上下文；应用删除同时复核当前行 `version`。取消确认无副作用，服务器 mutation 期间使用现有 loading mask 避免覆盖新编辑；删除非首页最后一行后先回退一页再刷新。竞态通过调用生产提交函数的可控 Promise 行为测试证明，不只依赖源码正则或真实网络时序。

首屏依赖采用 Element Plus 按需引入和 Map 延迟加载，入口 chunk 设 500 KiB 硬预算；共享包不保留自己的 `node_modules`，peer runtime 解析到消费模块依赖树。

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

Workbench 只接受已认证用户。Service 可在 Workbench 之外按公开协议允许匿名访问。某项服务撤权后保留应用配置，仅阻断相关组件，并提示重新申请或联系所有者。

#### 9.1.1 数据应用交付链接与受限访问

Workbench 第一阶段的 Data Application 是 Tenant 内的已认证数据应用，不是匿名网页。稳定运行地址 `/data-apps/:application_id` 及可选 `preset` 只表达应用与发布场景定位，不表达授权；复制链接不得创建 Grant，`preset` 也不得承载 Token、API Key 或任意查询参数。

发布后统一由 `DataApplicationDeliveryDialog` 提供交付：管理页按需打开，编辑器在当前发布 mutation 成功提交后立即打开。组件只读取当前不可变已发布 Revision，列出默认参数和该 Revision 的预设，提供运行与复制 Console 同源链接；草稿预设不混入，下线应用不显示入口。对话框关闭、切换目标和卸载使迟到请求失效。列表页和编辑器只调用该组件，不扩展列表 DTO、不逐行预取、不新增 Backend API 或第二条运行路由。

顶层运行端的交付体验固定为以下单一路线：

1. 匿名用户打开运行链接时进入同源 `/module-ui/workbench/login`，复用共享 `AuthLoginFlow` 完成密码、必要 MFA 与上下文选择；只有 System 返回 `session_issued` 后才离开登录页。登录地址可刷新，登录成功后以顶层文档导航返回原始 `fullPath`（包括已发布的 `preset` key 和 fragment），由 `/data-apps/` 的 Workbench 运行入口重新加载；登录回跳只接受当前 origin 的站内路径，不接受协议相对 URL 或外部 URL。
2. 已登录用户缺少 `workbench.data_application.execute` 或当前 Data Application 的有效 Grant 时，运行端显示稳定的受限访问状态，提供 Portal 资产搜索、“我的申请与授权”和当页重试入口；Workbench 不因此在线查询 Asset ACL，也不根据 Application ID 推断 Asset。
3. 应用运行授权生效后，各组件仍按[用户交互](#91-用户交互)用当前 User Bearer 判权。拒绝只阻断该组件，禁止换用 Workbench 或创建者身份。
4. 交付界面必须明示链接的访问范围：接收者需登录当前 Tenant，并具备应用运行权限、有效应用授权和各 Component 依赖的服务调用权。

如果未来存在面向匿名公众的真实产品需求，应单独设计“公开数据应用”的显式发布策略，且只能组合已显式允许公开访问的 Service，同时完成限流、防滥用、缓存和数据暴露审查。当前不增加匿名兼容分支、秘密链接、URL 凭据或创建者身份代理。

### 9.2 BFF 和服务身份

- 同步代表用户访问 owner 时，转发当前已验证的 User Bearer；
- 不代表用户的控制面读取才使用 `addp-workbench` Service Access Token；
- Workbench 不保存 User Token，不把 User/Tenant/Role 放入 Header、Query 或 Body 让 owner 信任；
- 浏览器不保存 API Consumer Credential；
- 外部应用以自身身份调用时，按 [API 消费方认证](api/认证授权.md#认证方式)使用 Key 和具体服务的应用授权。代表用户的外部 BI 走[委托 OAuth](#59-外部-bi-消费服务契约)。Workbench 交互调用沿用当前用户身份。

### 9.3 Asset 授权

Asset 负责申请、审批和履约，Service 或 Workbench 作为资源 owner 负责最终授权判断。接入 Portal 前必须与企业 CatalogEntry 与 `AssetComponent.catalog_entry_id` 的唯一来源链路一致，不能恢复通用 Owner ResourceRef、软授权、专属 Token 或 owner 实时查询 Asset ACL 的旧路线。

应用资产的正式履约协议固定为：Asset 审批事务创建 `pending` Authorization；可恢复 reconciler 通过 Catalog 当前来源解析得到 Workbench Data Application UUID，再使用 `addp-asset` Tenant Service Access Token 幂等写入 Workbench `ResourceAccessRule`。Workbench 确认规则后 Authorization 进入 `effective`；撤销或过期先进入 `revocation_pending`，Workbench 确认撤销后进入 `revoked`。Portal 只有在 `effective` 时展示打开入口。

Workbench 规则使用 Asset Authorization ID 作为 `source_identity`，主体固定为申请 User，资源固定为 `data_application`，Permission 固定为 `workbench.data_application.execute`，effect 固定为 `allow`。重复履约或重试必须收敛到同一规则；请求载荷与既有规则不一致时必须冲突失败，不能覆盖为另一项授权。Application 发布状态为 `offline` 时，即使 Grant 仍在有效期内也不能运行。

### 9.4 服务统一授权模型

**实施范围。** 查询和地图已按本节区分服务管理与调用资格，实际入口见[认证授权](api/认证授权.md)。其他服务类型和独立的服务来源读取授权仍按目标规则推进。 查询、地图、瓦片、图查询、注册服务都按租户、服务类型和稳定服务 ID 确定授权范围。同一服务的多个协议共享调用资格，仍逐项检查操作是否开放、协议是否启用、调用身份是否受支持。名称、地址、同名图层、引擎实例及相同数据项都不能代替服务身份。删除后重建同名服务不继承授权。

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

**实施范围。** 查询和地图已按本节区分服务管理与调用资格，实际入口见[认证授权](api/认证授权.md)。其他服务类型和独立的服务来源读取授权仍按目标规则推进。 以数据项 53 为例，服务仅发布 `id` 和 `geom`。调用者可以得到这两个字段的约定结果，不能凭服务授权读取原表的 `name`。同表的查询服务和地图服务分别获得来源授权，撤销其中一个不会撤销另一个。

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

服务详情应显示来源是否有效、受影响的依赖和处理入口。数据授权管理端应能从数据项反查依赖服务、负责人、授权期限及撤销影响。收回个人读权和撤销服务来源授权是两项独立操作，各自明确目标并记录结果。

范围固定到受管来源及定义，正常行更新无需重新发布。同名表重建、路径指向另一对象或文件组成变化须重新核实身份。Service 记录发起人、服务、版本、用途、来源与办理结果，System 留存授权依据、期限与撤销事实。运行审计区分调用成员或应用、具体服务和来源判定，日志不得包含凭据或原始结果。

## 十、契约变化

创作与运行均比较冻结的 `contract_fingerprint` 与当前 Descriptor。失配时阻断执行并展示字段、类型、参数、操作符或空间能力差异，由所有者显式修订和发布。禁止自动删字段或按名称映射。指纹覆盖范围见[消费描述职责](#61-消费描述职责)。

数据刷新或同契约结果表替换无需重新发布。下线或删除时保留组件和原引用并标记不可用，见[稳定引用](#62-稳定引用与-catalogentry-边界)。

## 十一、Asset 与 Portal 衔接

个人草稿不进入资产链路。首次发布后 CatalogEntry 标识应用聚合根；后续草稿与修订复用同一目录身份。Asset 的 `application` 资产只允许一个 primary Component，通过 `catalog_entry_id` 动态解析为 `workbench/data_application`。禁止平行资产类型、专业模块直接写资产草稿、supporting Component、手工链接、iframe URL、API Key 和自定义 Token。多应用组合需先定义独立的聚合与运行语义。

Portal 负责展示、申请和打开。画布、参数及运行配置归 Workbench，按[运行契约](#813-运行恢复与异步生命周期)读取。Portal 与 Asset 均不保存运行配置或服务凭据。履约见[Asset 授权](#93-asset-授权)。Service 可独立编目，组件仍由 ServiceReference 定位。

## 十二、验证入口与维护

验证以[测试与验收规范](addp测试与验收规范.md)为准，已留存证据和未验场景见[后续专题](../plan/ADDP%20Workbench数据服务消费与数据应用专题.md)。按变更选用 `make test-module MODULE=workbench`，共享 renderer、Service 或 Console 的改动按真实依赖扩散。
