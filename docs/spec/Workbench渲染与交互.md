# Workbench 渲染与交互

[返回数据服务消费与数据应用规范](addp数据服务消费与数据应用规范.md#八渲染体系)

## 八、渲染体系

配置示例：[Table](#82-table-renderer-config) · [Chart](#83-chart-renderer-config) · [Map](#84-map-renderer-config) · [Value](#85-value-renderer-config)。共同约束见[字段呈现][doc1]、[结果完整性](#87-结果完整性原则)和[运行布局](#812-运行布局与选择反馈)。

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

`columns` 是按显示顺序排列的字段名数组，须为 `query_template.select` 的非空子集。查询字段还可包含仅供联动使用的列，隐藏只影响表格显示，保留请求、原始结果、联动、导出及快照。两处须显式配置，不能按字段名自动隐藏。配置标签、单位、精度及日期时间格式见[字段呈现规则][doc1]。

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

`dimension` 是维度字段名，`measures` 是度量字段名数组；字段标签和格式统一通过 `field_presentations` 声明，见[字段呈现规则][doc1]。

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

权限沿用[用户交互][doc2]中的 Service 查询授权。限制输出格式无法阻止已获准读取相同 JSON 的用户自行转换。更高上限、自动翻页、异步文件和对象存储交付属于后续 Transfer／任务体系，须另定导出权限。XLSX、PDF、图片和 Shapefile 不在当前范围。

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

预览遵循[运行读取与请求隔离](#813-运行恢复与异步生命周期)，无独立路由、Backend API、临时记录或认证。关闭时销毁参数、结果、cursor、错误和定时器。试用值仅通过显式[设为应用初始值](addp数据服务消费与数据应用规范.md#212-画布联动与预览回写)回写。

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

草稿预览与发布运行共用 `DataApplicationCanvas`。按组件的 `service_ref` 读取当前 Descriptor，经[契约校验](addp数据服务消费与数据应用规范.md#十契约变化)后，使用[当前用户身份][doc2]调用声明的 operation。参数、结果及 cursor 只在当前页面会话内保存。

已发布应用在所有 Descriptor 有效且必填默认值可执行时，以既有“查询全部组件”首查一次，随后按 [Wallboard 刷新策略](Workbench组件与应用模型.md#56-wallboard-应用刷新策略)计时。数字 `0` 和布尔 `false` 是有效值，`is_null | is_not_null` 仅 `true` 启用。默认值缺失、Descriptor 不可用或契约漂移均阻断首查。桌面草稿显式查询，Wallboard 草稿沿用刷新策略。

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

[doc1]: #810-字段呈现规则
[doc2]: addp数据服务消费与数据应用规范.md#91-用户交互
