# Workbench 组件与应用模型

本文定义 Explore Session、Component、Data Application、受控下钻、Wallboard 和外部消费。Renderer 细则见[Workbench渲染与交互](Workbench渲染与交互.md)，数据服务发布见[数据服务消费规范](addp数据服务消费与数据应用规范.md)。

## Explore Session 与 Component

Explore Session 是用户当前探索上下文，保存资源、查询、筛选、结果 revision、视口和可恢复的安全状态，不保存 Token、凭据或永久授权。Component 是可序列化的领域配置，引用结果字段、布局和展示规则，不能嵌入 SQL、脚本或执行凭据。共享组件只负责展示与交互，Workbench 负责领域组合和路由。

查询配置必须绑定当前资源、身份、权限和 revision。刷新、翻页、图层或资源改变时清除不再适用的 cursor、视口和结果。服务端拒绝或版本冲突保留用户编辑内容，不静默覆盖。

## Data Application

Data Application 由组件、布局、数据服务/查询配置和发布修订组成。草稿保存不等于发布，发布创建不可变 revision，历史 revision 可读但不被改写。修改和删除使用服务端并发 `version`，陈旧更新返回冲突。组件、引用和参数只能使用已存在且当前用户有权读取的资源，不能按名称猜测或绕过领域 API。

应用创建/修改核对租户、owner、组件 schema、资源版本、查询参数和路由身份。运行时重新核验当前 User/Service 身份、权限、数据服务快照和资源有效性。发布不授予新数据权限，删除不撤销已经写入的数据或历史运行。跨模块资产衔接保存源 revision、发布号和 lineage，不能用当前最新结果补写历史事实。

## 受控下钻

下钻必须由当前结果中的显式字段和领域配置触发，携带父应用、结果 revision、目标资源、字段值摘要和权限上下文。目标查询重新执行权限裁决，不能把父页面可见性当目标读取权。首期只支持已登记的 target route 和有限参数类型，不开放任意 URL、SQL、脚本或跨租户跳转。失败、无权限、过期 revision 和不存在目标分别返回可诊断错误，页面不得显示旧结果冒充新结果。

Renderer 与 Workbench Runtime 分工清晰：Renderer 只消费安全 DTO 和冻结配置，Runtime 处理请求隔离、状态、取消和路由恢复。保存/校验只检查结构、权限和版本，不执行业务写入或重算结果。

## Wallboard

Wallboard 是只读的单页展示模式，组件按发布 revision 组合。布局、刷新周期、筛选和视口是展示配置，不能改变底层数据服务授权。自动刷新携带当前 revision/request id，新响应才能覆盖旧状态。部分组件失败保留失败提示和其他组件结果，不把旧数据标为最新。公开入口只使用受控 HTTPS 和已发布应用身份。

## 资产运营指标与外部消费

应用可引用 Manager/Service 的资产和运行指标，但指标计算、查询权限和版本归属由各 Owner 负责。Workbench 只保存指标配置、来源 revision 和展示投影，不重算或复制指标计划。外部 BI 通过只读消费契约读取已发布数据服务，必须核对 consumer identity、公开入口、快照版本和结果完整性，不直接访问数据库或内部 DTO。

## 参数 Preset

Preset 只保存参数定义、默认值、校验和与应用/版本绑定，不保存用户 Token、实际执行结果或临时授权。使用前按当前用户、应用 revision、目标资源和参数 schema 重新验证，过期或冲突必须要求重新选择。

## 验收边界

至少验证草稿/发布隔离、并发冲突、资源和权限复核、下钻目标拒绝、刷新/请求取消、Wallboard 部分失败、外部消费快照和敏感信息保护。组件单测、受控浏览器、API、Hosted 和产品验收分层记录，页面成功不能替代权限和真实数据服务验收。


## 兼容旧链接
以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。
<a id="51-explore-session"></a>
<a id="510-application-parameter-preset"></a>
<a id="52-component-参数与查询配置"></a>
<a id="53-data-application"></a>
<a id="531-聚合component-与创作范围"></a>
<a id="532-草稿修订与并发"></a>
<a id="533-用户-api-与创建校验"></a>
<a id="534-运行授权与资产衔接"></a>
<a id="54-组件联动与受控下钻设计"></a>
<a id="541-受控下钻的首期边界"></a>
<a id="542-renderer-与-workbench-runtime-的职责"></a>
<a id="543-保存与校验"></a>
<a id="55-单页-wallboard-展示模式"></a>
<a id="56-wallboard-应用刷新策略"></a>
<a id="57-wallboard-应用呈现区块"></a>
<a id="58-data-application-资产运营指标评估"></a>
<a id="59-外部-bi-消费服务契约"></a>
<a id="592-python-service-consumer-sdk"></a>
<a id="五领域模型"></a>
