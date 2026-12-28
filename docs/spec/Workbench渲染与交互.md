# Workbench 渲染与交互

本文定义 Workbench 的渲染选择、结果完整性、预览状态和异步运行边界。共享组件职责见[共享前端说明](../../common-frontend/README.md)，数据事实与权限见对应模块规范。

## 渲染体系

Workbench 只负责按已冻结的查询结果和配置选择 renderer，不重新计算业务结果、不绕过权限和不复制领域 schema。`common-frontend` 提供基础组件，Workbench 负责领域组合、状态和路由。Renderer 配置必须可序列化、可校验、无执行代码，未知字段拒绝或按契约忽略。

### Table

`TableRendererConfig.columns` 是字段名数组，顺序即展示顺序。字段必须存在于结果投影，隐藏列不能改变查询结果；排序、分页、空值、超长文本和下载入口沿查询/导出契约。标签、精度、单位和显示格式写 `field_presentations`，不把展示副本写回业务字段。表格只读展示，编辑必须走领域 API 和并发校验。

### Chart

Chart 使用 `dimension` 和 `measures`，不使用 Table 的 columns 结构。dimension 必须来自结果字段，measures 明确聚合/数值类型，空值和类别顺序沿结果事实。图表不在前端重算、不猜测单位或坐标系，超限时保留安全摘要并提示数据未完整展示。

### Map

Map 配置只引用结果中的 geometry、空间事实、视口和图层样式。当前按组件选择底图，`base_map_profile_id` 不属于可执行契约，不能由页面静默保存或宣称已实现。CRS、bbox 和 tile 来源必须来自正式 Service/空间规范，未知 CRS 保持暂停定位，临时选择仅作用当前响应。

### Value

Value 只显示显式字段或汇总结果，保留 null、精度和安全格式化规则。敏感值按 DTO 脱敏，不能通过 tooltip、排序或下载旁路泄露。

## 组合与结果完整性

普通结果、空间结果、图查询和血缘结果分别沿各自协议。Renderer 只接受服务端安全 DTO，不能根据原始 attributes 或隐藏字段恢复数据。分页继续由后端 cursor/keyset 控制，前端不得把当前页拼成全量结论。导出沿统一授权和数量上限，不能因页面可见而自动开放原件。

保存前预览使用当前草稿和当前权限的只读计算，不能创建持久任务或修改源。成功/失败、部分结果、截断和权限拒绝必须明确区分。网络中断或取消时丢弃未确认响应，不能把旧响应覆盖新请求。

## 字段呈现与状态

字段配置必须校验字段存在、类型兼容和版本。有限值名称、动态维度和原始值格式化由共享 formatter 处理，前端不硬编码业务枚举。显示精度不得改变原始值；下载和复制操作使用原值或明确格式化值并标注差异。

运行状态区分 idle、loading、success、empty、error、cancelled、stale。请求带 scope、request id 和当前配置 revision，新的请求取消或隔离旧请求，旧响应不能回写当前状态。路由恢复只恢复可验证的资源、配置和 revision，不恢复凭据、任务授权或已失效的 cursor。刷新保持用户已确认的筛选、分页和视口，资源、图层、查询或 revision 变化时清除不再适用状态。

## 异步生命周期

页面只提交标准 API。创建任务返回 `execution_id` 后，以事件/轮询读取状态和安全 DTO，不能根据按钮返回 202 宣称业务完成。取消区分“已请求”和“已停止”，只有后端证明运行体已停止并核清在途效果才显示 cancelled。结果页保留 execution、版本、来源和权限摘要，敏感字段不进入 URL、localStorage、日志或错误提示。

## 验收边界

至少验证 Table columns、Chart dimension/measures、Map 未实现底图字段、field_presentations、权限过滤、分页/导出完整性、刷新与请求隔离、取消和路由恢复。组件单测、受控浏览器和产品/Hosted 页面分别记录，局部页面成功不代替真实 API、权限和产品验收。


## 兼容旧链接
以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。
<a id="81-common-frontend-与-workbench-边界"></a>
<a id="810-字段呈现规则"></a>
<a id="8101-字段配置与校验"></a>
<a id="8102-有限值名称与动态维度"></a>
<a id="8103-原始值与共享格式化"></a>
<a id="811-状态呈现规则"></a>
<a id="812-运行布局与选择反馈"></a>
<a id="813-运行恢复与异步生命周期"></a>
<a id="82-table-renderer-config"></a>
<a id="83-chart-renderer-config"></a>
<a id="84-map-renderer-config"></a>
<a id="85-value-renderer-config"></a>
<a id="86-通用空间数据应用组合"></a>
<a id="87-结果完整性原则"></a>
<a id="88-有限导出"></a>
<a id="89-保存前整页预览"></a>
<a id="八渲染体系"></a>
