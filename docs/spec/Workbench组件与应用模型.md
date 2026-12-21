# Workbench 组件与应用模型

[返回数据服务消费与数据应用规范](addp数据服务消费与数据应用规范.md#五领域模型)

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

配置仅保留交互与绑定事实。`parameter_definitions` 不重定义字段类型。`fixed_filter` 使用含已校验字面值的 `QueryFilter` AST，每项绑定关联已声明字段和操作符或服务命名参数，使用结构化字段而非字符串占位符。同一 Component 参数只能采用一种绑定。请求编译和默认值见[动态参数与查询](addp数据服务消费与数据应用规范.md#七动态参数与查询)。

`page_limit` 受 Descriptor 上限约束。快照排除 SQL、MQL、Cypher、引擎与来源定位、连接与凭据、服务 URL、owner 内部 DTO、结果及 cursor。列表与详情无需 Service 可达，编辑与运行按需读取 Descriptor。

### 5.3 Data Application

Data Application（数据应用）是 Workbench 唯一持久化的用户创作聚合根。

本节导航：[聚合与范围](#531-聚合component-与创作范围) · [草稿、修订与并发](#532-草稿修订与并发) · [API 与创建校验](#533-用户-api-与创建校验) · [运行授权与资产](#534-运行授权与资产衔接)。

#### 5.3.1 聚合、Component 与创作范围

聚合根包含一个页面、十二列栅格、一个或多个 Component、显式参数与选择绑定、`desktop | wallboard` 展示配置。单组件与多组件应用共用创建和发布流程。移动端、多页面和轮播尚未纳入快照。

Component 的身份和布局局限于应用内，随草稿及 Revision 保存 `service_ref`、`contract_fingerprint`、[参数与查询配置](#52-component-参数与查询配置)及类型化 renderer 配置。CRUD、权限、共享与发布归应用聚合。创建、更新和发布时，Backend 逐一读取 Descriptor 并校验权威指纹。

#### 5.3.2 草稿、修订与并发

创建者维护草稿，发布形成不可变 Application Revision，后续编辑和发布不原地改写修订。稳定目录身份见[Asset 与 Portal 衔接][doc2]。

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

运行端读取当前不可变 Revision。逐层授权见[用户交互](addp数据服务消费与数据应用规范.md#91-用户交互)，目录身份与履约见[Asset 与 Portal 衔接][doc2]和[Asset 授权](addp数据服务消费与数据应用规范.md#93-asset-授权)。

### 5.4 组件联动与受控下钻设计

本节导航：[下钻范围](#541-受控下钻的首期边界) · [Renderer 与 Runtime](#542-renderer-与-workbench-runtime-的职责) · [保存校验](#543-保存与校验) · [参数控件][doc3]。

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

参数控件、源组件定位与输入提交见[参数控件与查询提交][doc3]；选择事件与原子赋值仅由本节定义。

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

- **首次查询**　按[运行恢复][doc1]完成首查后开始计时。
- **等待与恢复**　手工查询、联动或组件查询未完成时跳过该轮，重等完整间隔。隐藏停表，恢复可见立即刷新，离开销毁定时器。
- **局部失败**　按当前参数有界读取，保留参数、其他成功结果及后续刷新。请求失效和旧结果处理见[运行状态][doc1]。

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

按[消费目录与执行入口](addp数据服务消费与数据应用规范.md#64-service-consumer-catalog-与唯一-api)用同一 Bearer 发现服务并调用声明的 operation。按输入契约编译结构化查询，按输出契约建类型。刷新用 query intent，导出见[单次响应与完整性规则](Workbench渲染与交互.md#88-有限导出)。401 触发标准刷新或重新授权，403 表示当前请求被拒绝，须区分调用资格、来源授权和数据保护，指纹变化停止自动刷新。

System 已提供面向租户管理员的外部 OAuth Client 注册治理：客户端固定为无 Client Secret 的 Public Client，只接受 Authorization Code + PKCE、`addp.api` scope / audience 和受约束的 redirect URI；支持查询、创建、更新、停用、恢复、并发版本与审计。停用会在同一事务中取消待处理授权请求并撤销该客户端的有效 Refresh Token Family，恢复只允许建立新的用户授权，不恢复历史会话。租户 Client 的授权请求和授权决定还必须由该 Client 所属 Tenant 的 User AuthContext 完成，不能跨 Tenant 借用。

正式“可直接照做”的产品接入指南仍须等待真实 BI Connector 完成 OAuth、Descriptor、cursor、刷新、权限撤销和契约变化验收，再把经过验证的请求样例整理成文。具体 BI 品牌只是验收载体，不进入 Service Descriptor 或 ADDP 核心领域模型。

#### 5.9.2 Python Service Consumer SDK

通用 SDK 的唯一位置为 `common-python/addp_common/client/service.py`，公开类型由 `client/__init__.py` 导出，测试位于 `common-python/tests/test_service_client.py`。SDK 分页读取 Consumer Catalog、校验 Descriptor 与冻结指纹、在配置的服务调用入口执行 Descriptor 声明的相对 POST query 路径。平台入口提供目录和 Descriptor，Descriptor 顶层的 `published_origin` 来自 Service 部署配置，独立于契约指纹。SDK 在发送用户凭据前核对该值和客户端指定的服务调用 origin，并按不透明 cursor 返回契约类型及原始 records；不依赖 pandas、GeoPandas 或具体业务字段。

`ServiceConsumerClient.from_cli_session()` 按需加载 CLI Browser Login、OS Keychain 与轮换会话能力，不顶层加载桌面认证依赖。SDK 已取得真实普通表、空间表和多服务只读消费证据；它不替代 Power Query 宿主、callback state、外部 Client 生命周期及真实 BI 产品验收。

### 5.10 Application Parameter Preset

**Application Parameter Preset / 应用参数预设** 随草稿和不可变 Revision 保存，只有稳定 `key`、显示 `name` 和完整 `parameter_values`，无独立 CRUD、授权或发布。限制数量、key、名称和值类型；参数集合必须精确匹配，每个值须通过全部绑定目标的 Descriptor 类型和操作符校验。预设不含服务引用、查询、结果、cursor、凭据或 URL。

选择预设时原子替换参数，依[运行恢复][doc1]作废受影响请求，再执行现有“查询全部组件”。手工或联动改值清空预设选择，恢复默认读取参数的 `default_value`。

运行链接只接受一个 `preset=<key>`，按当前发布 Revision 解析。未知、空白或重复 key 回到应用默认值；不接收 JSON、原始参数值或草稿预设。无参数或无已发布预设时隐藏控件。个人预设、最近使用、跨应用模板、继承、部分覆盖和运行态持久化均未纳入。链接授权见[交付链接与受限访问](addp数据服务消费与数据应用规范.md#911-数据应用交付链接与受限访问)。

[doc1]: Workbench渲染与交互.md#813-运行恢复与异步生命周期
[doc2]: addp数据服务消费与数据应用规范.md#十一asset-与-portal-衔接
[doc3]: addp数据服务消费与数据应用规范.md#77-参数控件与查询提交
