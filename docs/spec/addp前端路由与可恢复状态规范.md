# ADDP 前端路由与可恢复状态规范

## 一、目标与适用范围

Console iframe 和 standalone 复用模块内 path、query。刷新、复制链接、新标签页和前进／后退须恢复同一业务上下文。临时、敏感及大体量内容留在 URL 之外。

## 二、公开路由事实源

| 模式 | 唯一公开地址与职责 |
| --- | --- |
| Console | 开发、生产均由 Console 独占 `/{module}{moduleFullPath}`，不代理给模块。子 Router 只负责 iframe 渲染。 |
| iframe 加载与 standalone | 同源 `/module-ui/{frontend}{moduleFullPath}`，资源基路径 `/module-ui/{frontend}/`。`frontend` 用实际名称（`modeling` 对应 `model`）。独立打开时以模块 URL 为准，不加载外壳。 |
| 独立运行 | `/data-apps/` 转同一 Workbench 前端，资源在 `/module-ui/workbench/`。`/portal/` 不占管理路由。 |
| 文档代理 | `/ontology/swagger/doc.json`、`/catalog/swagger/doc.json` 等精确地址只供 Swagger。 |

模块内、跨模块导航和地址同步统一走 `common-frontend`，禁硬编码端口、改 `window.parent.history` 或自建 `postMessage` 协议。

- 开发由 Console Vite 同源代理 HTML、资源和 HMR WebSocket。直接打开模块开发端口须在执行脚本前跳正式入口，保留 path、query、fragment，不兼容旧基路径。
- 生产镜像与部署包共用 `nginx/nginx.conf`。开发沿同一资源基路径。确定性夹具可在隔离端口用 Vite CLI `--base`，同源回归须按正式路径验重定向、加载和多页刷新协调。

## 三、必须进入 URL 的状态

URL 必须标识对象、页面职责（创建、编辑、详情、结果或审批）、可恢复子视图及 TaskProvider `create_url`／`edit_url`、Monitor 回跳和跨模块入口依赖的参数。

| 状态 | URL 位置 | 示例 |
| --- | --- | --- |
| 独立资源或详情页身份 | path parameter 优先 | `/transfer/tasks/42/edit` |
| 一个编辑器页面承载多种任务类型 | canonical query | `/develop/workflow?action=edit&id=544` |
| 稳定视图、Tab、筛选条件 | query | `?tab=profile` |
| 跨模块资源身份 | 规范定义的稳定身份 | `?locator={ResourceLocator}` |

同一概念只能有一个参数名。不得同时接受 `id`、`taskId`、`task_id` 等多个身份参数；具体名称由 owner 模块规范确定。

## 四、不得进入 URL 的状态

以下状态保留在组件、Store 或服务端草稿中：

1. 未保存表单内容、工作流 DAG JSON、SQL 正文和 Notebook 内容。
2. 弹窗开关、悬停、焦点、滚动位置、分隔栏宽度、画布缩放和平移。
3. 短时加载、进度、错误提示、确认框和乐观更新状态。
4. Access Token、Refresh Token、浏览器资源访问票据、引擎凭据、连接信息和任何密钥。

页面刷新后必须恢复的未保存内容，应使用 owner 模块明确设计的草稿能力，不能依赖无限扩张 query 或浏览器存储旁路。

## 五、Canonical URL

1. 每个可恢复页面只允许一个 canonical URL；旧 path、旧 query 名称和兼容读取分支必须删除。
2. 默认值应从 URL 省略，但省略后必须有唯一确定的含义。
3. URL 解析完成后发现非规范大小写、缺失默认动作或服务端返回更准确身份时，应使用 `replace` 规范化为 canonical URL。
4. ID 无效、对象不存在或用户无权访问时，页面必须显示对应错误状态；不得静默打开另一个对象，也不得保留看似有效的错误 URL。
5. 独立创建页面完成创建并获得稳定 ID 后，有目标页面读取权限时，必须从创建 URL `replace` 为编辑或详情 URL。功能权限独立决定页面准入与 API 调用，不得为满足落点规则扩大权限。允许创建但无读取权限时，owner 必须明确成功反馈与后续落点；不得进入无权读取的页面或调用其读取 API。列表页内创建弹层不具有独立创建 URL，保存后可以关闭弹层并刷新当前列表。

Transfer 创建与保存落点：

- 正式向导的创建 URL 为 `/tasks/create`。创建成功且当前具备 `transfer.task.read` 时，使用返回的新任务 ID `replace` 到 `/tasks/:id/detail`；不要求 `transfer.task.update`。刷新、深链与前进重新按该 ID 读取，不重新创建或启动任务。
- 具备 `transfer.task.create` 与 `meta.catalog.read`、但无 `transfer.task.read` 的账号，创建成功后显示成功反馈、清空向导并留在创建 URL，不调用任务详情或列表读取 API。此时刷新恢复空创建表单，不恢复已创建对象；取消创建也只清空向导。该分支不新增历史项。
- 编辑保存成功与可读账号确认取消时，`replace` 回 `/tasks`，结束当前表单；保存失败或撤销确认时保留 URL 和表单。创建后的启动失败不撤销已经成功的创建，仍按创建成功的权限分支处理，并单独显示启动失败反馈。
- 列表页内创建助手保存成功后关闭弹层并刷新列表，沿用列表 URL；不把未保存助手状态写入 URL。

Develop TaskProvider 的 canonical 前端路由为：

```text
/develop/sql?action=create
/develop/sql?action=edit&id={dev_task_id}
/develop/workflow?action=create
/develop/workflow?action=edit&id={dev_task_id}
/develop/notebook?action=create
/develop/notebook?action=edit&id={dev_task_id}
```

`/develop/tasks` 只表示任务定义列表，不得在编辑器已加载具体任务后继续作为地址栏 URL。Develop 任务身份参数固定为 `id`，不得保留 `taskId` 双轨。

当前已落地的稳定状态参数如下；新增同类状态必须优先复用 owner 模块已有命名，不得增加别名：

| 模块 | 页面或状态 | Canonical 表达 |
| --- | --- | --- |
| System | 平台主机管理及详情 | 列表 `/system/host-nodes`、详情 `/system/host-nodes/:node_id`；query 为 `search/node_kind/enabled/page/page_size`，类型只允许 `physical/virtual`，纳管状态只允许 `true/false`，不限制时省略；默认第 1 页及每页 20 条省略，改变筛选回到第一页，重置保留每页条数；创建弹窗与未保存草稿不进入 URL |
| System | 部署清单接入 | `/system/host-admission`；主机确认后唯一 query `node_id` 保存稳定身份，刷新重新读取；唯一 Console 编排入口，不将导入文件、未保存来源或部署参数写入 URL；主机保存/选择后传递当前稳定 ID 到 Monitor，来源仅经下述内存草稿交接 |
| System | 引擎纳管 | `/system/engine-deployments` 与 `/system/engine-deployments/:deployment_id`；`scope/search/page/page_size` 恢复列表上下文，默认 Infra、第 1 页、每页 20 条省略。Business 显式使用 `scope=business`。切换来源范围重置页码，保留已提交搜索和每页条数；详情返回保留列表条件。列表 API 始终按所选来源范围筛选，不使用租户或名称推断来源 |
| Manager | 数据资源与预览子视图 | `locator`、`tab` |
| Manager | 数据管理的模型配置 | `/manager/settings/embedding` 打开向量化，`tab=segmentation` 打开影像分割。Console 在数据管理配置内展示这两个同级页签，Manager 根据路由渲染对应场景表单。 |
| Manager | 数据任务工作区 | 分类使用 `/manager/tasks/quick-view`、`/manager/tasks/spatial`、`/manager/tasks/embedding` 三个 canonical path；query 只保存 `task_type`、向量化页内 `tab`、`task_id`、`create=1` 及页面定义的创建来源参数，默认页内任务视图省略 `tab` |
| Develop | SQL、工作流、Notebook 创建或编辑 | `action`、`id` |
| Monitor | 平台监测目标管理 | 列表 `/monitor/monitoring-targets`、新建 `/monitor/monitoring-targets/new`、详情 `/monitor/monitoring-targets/:id`；query 为 `page/page_size`，新建另可带稳定主机 `node_id`；默认第 1 页及每页 20 条省略；新建成功 replace 为详情，关闭详情 replace 回列表并保留分页；未保存来源端点不进入 URL |
| Monitor | 平台资源总览 | `/monitor/resource-overview`；唯一 query `refresh=10/30/60/off`，默认 15 秒省略；不接受主机筛选或分页，刷新选择 replace，从完整授权集合的榜单到主机详情或服务监控使用 push，返回恢复原总览间隔 |
| Monitor | 平台节点资源 | 列表 `/monitor/node-resources`、详情 `/monitor/node-resources/:node_id`；query 为 `search/node_kind/enabled/page/page_size/list_view/refresh` 与详情 `range/metric`；文件系统趋势使用完整 `device/mountpoint/fstype` 精确挂载维度，只与 `node.filesystem.*` 指标同时出现，不完整或非法挂载参数显示错误，不回落到另一个资源；默认第 1 页、每页 20 条、近 1 小时、内存使用率、15 秒刷新省略；`refresh` 非默认值只允许 `10/30/60/off`，列表同样保留；`list_view=load-connections` 表示负载与连接视图，默认核心资源省略；切换视图 replace，保留已提交筛选与分页，不提交草稿，重置筛选保留视图；详情返回保留列表上下文，趋势及刷新选择 replace，后台刷新不改变历史，节点切换 push |
| Monitor | 统一执行列表筛选与分页 | `module`、`task_type`、`source_task_id`、`execution_id`、`status`、`trigger_type`、`start_date`、`end_date`、`page`、`page_size`；业务模块不得复制同构列表状态 |
| Monitor | 平台告警与通知管理 | `/monitor/platform-alerts`；`category/status/subject_id/page/delivery_page/tab`，默认活动事件、第 1 页与事件页签省略；`status=all` 表示页面不过滤状态，API 请求省略该参数；非默认通知页签为 `tab=notifications`，更新筛选/分页/页签使用 replace；System 仅以日志类别和观察器身份跳转 |
| Monitor | 服务监控列表 | `/monitor/service-resources`；`module_name/registered_host/node_name/node_ip/role/status/stop_reason/process_metrics_declared/time_basis/time_period/time_from/time_to/page`；默认在线 `status=up`、已启用采集 `process_metrics_declared=true`、第 1 页省略；`all` 表示页面不限制对应状态或采集声明，调用 System API 时省略该条件；其他值为 `status=down`、`process_metrics_declared=false`；切换范围重置分页，其他已提交筛选保留；时间依据和范围沿 System 实例查询同一口径，默认登记及全部时间省略，列表时间不传给进程趋势 |
| Monitor | 引擎监控范围与趋势 | `/monitor/engine-resources`；`search/page/refresh` 恢复列表上下文，`deployment_id` 选择观测的部署，`metric/range` 选择其固定指标与时间窗；默认第 1 页、每秒提交、近 5 分钟、15 秒刷新省略；列表切换观测部署使用 push，筛选、趋势及刷新使用 replace，返回列表保留筛选／分页／刷新；不在 URL 存储采集端点或凭据 |
| Orchestrator | 编排列表任务引用筛选 | `module`、`task_type`、`task_id` 同时提供，三者精确匹配步骤；编辑与执行历史返回保留筛选 |
| Orchestrator | 编排创建与编辑 | path `/orchestrations/new`、`/orchestrations/:id/edit` |
| Graph | 本体/审核稳定 Tab、知识服务当前图谱 | `tab`、`graph_id` |
| Service | 服务目录类型 Tab | `tab`，默认 `all` 省略 |
| Modeling | 实体列表筛选与分页 | `keyword`、`domain_id`、`status`、`page`、`page_size` |
| Modeling | 逻辑表列表筛选与分页 | `keyword`、`domain_id`、`layer`、`status`、`page`、`page_size` |
| Modeling | 物化组列表、创建与编辑 | `page`、`page_size`、`create=1`、`group_id`；创建和编辑保留分页上下文，默认列表省略 |
| Modeling | ER 图业务域筛选与跨域展开 | `domain_id`（正整数或 `all`）、`related=1` |
| Modeling | 实体详情 Tab | `tab` |
| Modeling | 逻辑表详情维度关联 | `tab=relations`、`relation_id`；默认模型定义页签省略，关系 ID 只用于关联页签 |
| Modeling | 维度建模业务域与当前事实表 | `domain_id`（正整数；省略表示全部）、`table_id`；域筛选不裁剪跨域维度关系 |
| Modeling | 指标实现全局列表的来源业务域 | `source_domain_id`（正整数；省略表示全部且包含未归属事实表）、可选 `fact_table_id`；只筛选当前来源事实表，不改变 Standard 指标定义归属或跨域引用 |
| Quality | 执行详情 | path parameter `execution_id` |
| Quality | 规则应用列表筛选与分页 | `engine_id`、`schema_name`、`table_name`、`page`、`page_size` |
| Quality | 问题工单详情 | path `/issues/:id` |
| Quality | 问题工单列表筛选与分页 | `status`、`engine_id`、`page`、`page_size` |
| Quality | 检查任务列表、创建与编辑 | `page`、`page_size`、`create=1`、`task_id`；创建和编辑保留分页上下文，默认列表省略 |
| Quality | 数据校验任务列表、创建与编辑 | `page`、`page_size`、`create=1`、`task_id`；创建和编辑保留分页上下文，默认列表省略 |
| Security | 分类分级体系 | path `/classification-grading`，以 `tab=grades` 恢复“保护等级”页签；默认“分类目录”页签省略 `tab` |
| Security | 敏感数据定义 | path `/sensitive-data-definitions`；识别方式和默认保护都作为对应敏感类型的从属配置，不使用路由 Tab，不保留 `/protection-baselines` 公开页面路由 |
| Security | 受保护资源与待复核候选 | path `/protection-enrollments`；资源详情内统一承载 Assessment 调整和只能收紧的 ProtectionPolicy 编辑；以 `tab=review-queue` 恢复“待复核候选”子视图，默认“受保护资源”省略 `tab`；候选子视图使用 `sensitive_data_type_id`、`detector_version`、`page`、`page_size` 恢复筛选与分页，默认值省略 |
| Asset | 资产分类、申请与反馈 Tab | `category_id`、`tab` |
| Catalog | 已治理资源 / 资源盘点筛选、分页与条目详情 | `view`、`search`、`entry_type`、`source_status`、`governance_status`、`visibility`、`primary_domain_id`、`accountable_department_id`、`source_engine_id`、`page`、`page_size`；默认 `view=governance` 省略，资源盘点显式使用 `view=inventory`；详情 path `/entries/:id`，以 `tab=curation\|professional\|relations` 恢复非默认子视图，并以同名列表 query 保留返回上下文 |
| Catalog | 数据项共享确认与原办理请求 | 详情使用 `tab=sharing`；`sharing_decision_id`／`sharing_request_id` 分别为原确认／原请求 UUID，显式提交前 replace 保存。刷新仅 GET 找回原记录；不把版本、命令正文、审批凭据或待提交参数写入 URL，也不从 URL 恢复 POST |
| Meta | 扫描引擎与扫描任务入口 | `engine_id`、`task_id`；二者并存时任务所属引擎为事实源 |
| System | IAM 分类页面、页内对象与审计筛选 | path `/iam/organization\|accounts\|roles\|application-access\|security`、`tab`、`event_name`、`result`、`risk_level`、`module_name`、`principal_id`、`principal_type`、`entity_type`、`entity_id`、`page` |
| System | 引擎详情与独立授权窗口 | 对象唯一 path `/engines/:id`；详情使用 `tab=connection\|capabilities\|structure`，默认基础信息省略；`structure` 仅对有实时表格字段能力且当前具备 `system.engine_catalog.read` 的账号开放，只读查看所选表结构；授权操作与详情并列，使用 `tab=data-authorization\|delegations` 区分数据授权和办理人员，详情不再包含授权页签；无权使用的子视图规范化为基础信息 |
| System | 模块管理服务实例筛选与分页 | path `/modules`，实例视图使用 `tab=instances`；`module_name`、`registered_host`、`node_name`、`role`、`status`、`stop_reason`、`time_basis`、`time_period`、`time_from`、`time_to`、`page`、`page_size` |
| Standard | 标准文档详情 | path `/documents/:id`；列表筛选 query 原样保留 |
| Standard | 数据元确定修订 | path `/elements/:id`、`revision_id`；显式指定后必须精确读取，失败不切换其他修订 |
| Standard | 术语确定修订 | path `/glossaries/:id`、`revision_id`；历史切换使用 replace 并受未保存保护，显式读取失败不切换其他修订，返回列表移除修订参数并保留筛选 |
| Portal | 搜索、资产分类分页与资产详情 | `keyword`、`type_id`、`page`、path `/portal/categories/:id`、`/portal/assets/:id` |
| Agent | 当前会话 | path `/sessions/:session_id`，Console 公开 URL 为 `/agent/sessions/:session_id` |

模块内 Router path 不得重复携带 Console 模块前缀。例如 Modeling 模块内使用 `/entities/:id`，Console 公开 URL 才是 `/modeling/entities/:id`。

System 模块管理默认进入模块概览；实例筛选参数仅用于 `tab=instances`。实例视图默认 UP、以登记时间为依据、全部时间、第 1 页、每页 10 条，默认值省略；全部状态显式使用 `status=all`，API 请求不传状态筛选。`time_basis` 唯一支持 `registered|offline`，默认 `registered` 省略；`offline` 按当前离线观测的判定时间筛选，没有离线观测的实例不进入结果。状态始终表示当前有效状态，同一实例恢复后退出离线时间查询，不重建历史在线状态或已经恢复的离线事件。租约超时只表示失联，不证明进程已经退出。

System 实例视图的模块、角色、状态及预设时段选择后立即查询，登记主机或节点名输入停顿 300 毫秒后查询，按 Enter 或清空输入立即查询；自定义起止时间完整且有效后查询。筛选变化回到第一页，不保留手动查询按钮。

`stop_reason` 支持 `graceful|lease_expired`，未筛选原因时省略。它按当前有效离线观测过滤，与其他条件取交集，不自动修改状态或时间依据；UP 与原因组合返回空结果。租约已过期但未被扫描落库的实例按 `lease_expired` 查询，恢复后退出原因筛选结果。选择原因立即查询并回到第 1 页，保留其他条件；重置清除原因。

Monitor `/service-resources` 同样使用 `stop_reason=graceful|lease_expired`，默认省略，非法或重复值删除。仅按 System 当前离线观测过滤，与状态、采集声明、时间取交集，不自动修改其他条件；恢复实例退出结果。原因选择沿 Monitor 表单草稿，搜索／范围切换提交后回到第 1 页并关闭趋势；分页、刷新、导航及重载保留已提交值，重置清除。未提交草稿不影响自动刷新，原因参数不进入资源趋势。System 与 Monitor 统一复用 Common Frontend 原因选择器、枚举规范化及译名，模块仅决定提交时机。

Monitor `/service-resources` 的承载主机 IP 使用 System 既有 `node_ip`：前端与 System 实例页一样只接受单值字符串并去除首尾空白，空值或重复参数删除；非空地址由 System 校验、规范化 IPv4／IPv6（含 IPv4 映射地址还原）并精确匹配实例的 `host_node_ips`。无效地址保留查询条件并显示请求错误，不退回无筛选结果。此条件独立于登记端点 `registered_host` 和当前绑定 `node_id`，不解析 DNS、不推断绑定，也不要求 Worker 有监听端点。搜索／范围切换提交草稿后回第 1 页并关闭趋势；分页、刷新、重载、趋势及主机跳转返回保留已提交 IP，自动刷新不提交草稿，重置清除；`node_ip` 只传 System 实例列表。

Monitor `/service-resources` 的 `node_name` 与 System 实例页一样只接受单值字符串并去除首尾空白，空值或重复参数删除，大小写不敏感的精确匹配由 System 负责。它匹配登记的宿主名 `host_node_name` 或运行环境名 `runtime_hostname`，不匹配当前纳管主机显示名称或登记端点，不据此推断主机关联。与 `node_ip` 及其他条件取交集；搜索／范围切换提交后回第 1 页并关闭趋势，分页、刷新、重载、趋势及主机跳转返回恢复已提交名称，自动刷新不使用草稿，重置清除；不传入趋势 API。

System 与 Monitor 的实例时间控件、RFC3339 规范化、预设目录和 API 时间边界换算统一由 Common Frontend 的 `RuntimeInstanceTimeFilter`／`runtimeInstanceTime` 拥有，模块只组合自身列表和草稿提交，不保留平行的日期校验或时段换算。

`time_period` 支持 `15m|30m|1h|6h|12h|24h|7d|custom`；相对时段在每次查询时重新计算，分享链接仍表示“最近”时段。自定义范围使用唯一的 `time_from` / `time_to`，必须同时提供有时区的 RFC3339 起止时间且起点早于终点，URL 统一为 UTC ISO 时间。API 使用同一 `time_basis` / `time_from` / `time_to` 契约，范围下界包含、上界不包含，按选定的时间依据倒序稳定分页；不保留旧的登记时间专属 query。未完成的自定义范围和尚未应用的输入不写入 URL；未知参数、重复参数、无效枚举和分页值通过 replace 规范化。页签、筛选、分页和重置统一 replace 当前历史项；刷新和后台轮询不修改 URL。外部历史导航恢复 URL 中的状态，不沿用组件内的旧条件。

Portal 是 Console 当前 origin 下的独立用户门户，不使用 iframe 模块导航桥；其公开路由固定保留 `/portal` 前缀。详情返回只允许使用已验证的 Portal 内部历史或 owner 数据推导的固定回退目标，不接受任意 `return_url`。

Model ER 图的 `domain_id` 省略表示等待选择，`all` 表示显式全域总览，正整数表示业务域；`related=1` 只在指定域时展示一跳跨域关联。Model 默认入口为 `/modeling/entities`。Model 页内关联流程查询与执行直接消费 Orchestrator 公开 API，执行使用共享确认组件，完整步骤范围必须在执行前可见。

Monitor容量规则挂载定位仍使用`/monitor/platform-alerts?tab=rules`，唯一附加筛选为`node_id/metric_key/device/mountpoint/fstype`。挂载入口显式带入主机UUID、固定容量指标及完整三元组；保存稳定身份而非未保存表单。字段一旦出现须完整合法，重复／缺失／非法输入保留为拒绝条件并显示错误，禁止删掉筛选后查询全部规则；刷新及规则分页保留，切离rules页移除。导航沿唯一模块桥push，浏览器返回原主机上下文；无当前采样仍可按原规则read权限查看，写入权限及停用／缺样语义不变。

Develop 执行结果页 `/develop/executions/:execution_id` 的 `return_to` 只承载同一 UUID 的 Monitor `/monitor/executions` 规范地址及已登记列表筛选／分页。它不是任意返回 URL；外站、其他路径、重复参数、未知字段或不同 UUID 均拒绝。无参数的直接深链回到该次 Monitor 详情，不回到任务历史。

## 六、浏览器历史语义

| 用户动作 | 历史模式 | 说明 |
| --- | --- | --- |
| 列表进入详情或编辑器 | `push` | 后退返回来源列表 |
| 从一个业务对象切换到另一个对象 | `push` | 前进/后退恢复对象身份 |
| 跨模块进入任务、执行或资源页面 | `push` | 保留来源上下文 |
| 创建成功后写入新对象 ID | `replace` | 后退不返回已经失效的创建状态 |
| 同一对象切换高频 Tab、视图或规范化参数 | `replace` | 避免历史膨胀 |
| 清除已删除对象的 ID | `replace` | 当前历史项不再指向不存在对象 |

一次导航只提交一条公开历史。iframe 用本地 `replace` 渲染，Console 再按指定模式更新地址栏，禁止双 push。

## 七、Console 与模块同步

- Console 只受理活动 iframe 对本模块的同步，模块内已完成的导航不重载 iframe。前进／后退、深链或跨模块时按公开 URL 加载目标。
- 复用组件须监听 canonical path／query，不能只在 `onMounted` 读身份。失败须可见，禁止回退到旧参数、硬编码端口或其他路径。
- `pageDescriptor` 只更新最近访问。仅接受当前同源活动 iframe 发出的本模块、已提交、与当前 `fullPath` 完全相同且仍有入口权限的描述。提前、迟到或切换身份后的旧描述丢弃，不改历史、不切 iframe、不触发离页保护。

**浏览器偏好**　按已认证 User、租户隔离，Platform 独立。身份未定暂停读写，无属主的旧记录清除，不推定归属。

| 项目 | 保存和恢复 |
| --- | --- |
| 最近访问 | 每组按访问倒序最多五条，同路径仅留最新完整路由。展示复核当前入口权限，资源访问由目标页裁决。 |
| Develop 查询参数面板 | 保存个人宽度，首次用默认值。 |
| Develop 工作流、Orchestrator 编排 | 节点坐标随任务共享，无坐标时自动布局适配。缩放和平移再按模块与任务隔离，未保存任务只存内存，无偏好用默认视口。一次性移除旧共享视口，保留坐标。视口变化不触发保存或离页提醒。

## 八、实现与验收要求

### 未保存修改的离页保护

`common-frontend` 统一确认、卸载提醒和修改状态同步。Orchestrator 编排、Develop 查询与工作流编辑器只提供修改状态和同组件换对象判定，不另建守卫、自动保存、草稿或存储旁路。

- 内部导航由模块、菜单／跨模块／前进后退由 Console 在各自 Router 提交前确认一次。发起侧展示提醒，无需等待 iframe 持续响应。取消须返回取消，页面和 URL 不变。
- Console 校验活动 iframe 来源窗口及 origin，只收修改标记与注册身份，切换即清。桥收到处理中回执后等用户决定，未收到则按原超时失败。
- 刷新／关闭走 `beforeunload`。保存成功解除，失败保留。布局坐标算编辑，个人视口除外。

**路由归属**　Owner 定义规范参数、选择历史模式、按地址加载对象，删除旧路由、参数及直接操作父窗口的实现。内部 builder 留在模块。稳定跨模块目标的 builder 由 `common-frontend` 唯一提供，双方禁止另拼。Manager 数据探查只用 `buildManagerDataExplorerRoute(locator)` 传主身份。

**迁移验收**　Console 深链直达对象，列表进入编辑器显示 canonical ID，后退回来源、前进恢复对象。同步不增额外历史或重载 iframe。standalone 同契约。URL 不得含 Token、票据、凭据或未保存内容。

刷新前须等模块与 Console 都提交同一 canonical 查询，刷新后核对象、子视图、控件、请求和单 iframe。API 可能先返回，竞态回归须受控延迟导航消息或响应，禁用固定 sleep 或放宽超时代替完成条件。

## Console 内存导航草稿

跨模块的未保存草稿复用共享 Console navigation bridge：4 KiB 内纯 JSON，60 秒有效且一次消费，绑定身份、权限快照和精确目的路由；Console 只传输，不裁决领域有效性。发送与读取均校验当前同源 iframe，取消导航及另行导航、权限/身份变化时清除，不进入 URL、history state、浏览器存储、最近访问或日志。此类编排在独立模块模式先转入 Console 再接收输入，不维护第二套存储路线。接收 Owner 取得后再验证其领域结构与主体，并按自己的接口权限保存；刷新不恢复未保存草稿。
