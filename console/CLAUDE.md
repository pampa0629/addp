# Console 模块说明

## 模块定位

Console 是 ADDP 的统一前端入口，负责登录、全局导航、主题/语言切换、模块健康和 Swagger 文档入口，并通过 iframe 集成各业务模块前端。

导航项的 `permissions` 默认表达任一权限；需要组合授权的入口显式声明 `permissionMode: 'all'`。菜单和搜索均通过 `matchesNavigationAccess` 解释，不在页面重复过滤。Quality 概览需要方案、工单及执行读取权限全部具备。

## 技术栈与端口

- 前端：Vue 3 + Vue Router + Pinia + Element Plus。
- 开发首选端口：`5170`，启动脚本解析后的实际端口由 `CONSOLE_FE_PORT` 传入。
- 开发代理：`/api` 的 HTTP 请求与 WebSocket 升级统一转发到启动时解析出的 Gateway 端口，保留浏览器的 Host（含端口）与 Origin。Develop Notebook 通过这一路径连接交互内核，并沿用会话鉴权。Console 当前没有 `/ogc` 代理，不能从 Service Vite 的局部配置或 REST 预览成功推导 Features 统一入口可用；地址来源、身份和验收边界统一见 [Service 开发代理专题](../service/docs/testing/查询与要素协议.md#开发代理与-console-统一入口)。
- 模块 iframe 与独立界面统一使用当前 origin 的 `/module-ui/{frontend}/`；开发代理由 `common-frontend` 的 `createModuleFrontendProxies()` 统一生成，模块配置使用 `withModuleFrontend()`，直接打开模块开发端口先跳转到同源入口。

## 重要目录

```text
console/frontend/
├── src/
│   ├── views/             # Login、Portal、ApiDocs
│   ├── components/portal/ # PortalHeader、PortalSidebar、PortalIframe、PortalHome
│   ├── config/            # portalConfig、searchIndex
│   ├── store/             # auth、lang、theme
│   └── api/               # auth、client、copilot、meta
├── vite.config.js
└── README.md
```

## 开发规则

- 新增前端模块入口时，优先更新 `console/frontend/src/config/portalConfig.js`，并同步健康检查或 Swagger 代理配置。
- “数据准备”分组及首页卡片按 Transfer、Meta、Security、Manager 排列；“数据治理”分组包含 Standard、Model、Quality、Ontology。分组只表达产品导航，Security 继续独立拥有数据保护控制面，纳管仍由用户显式发起。
- 平台侧系统管理的“部署与纳管”依次包含主机管理、模块管理、引擎纳管和格式插件，沿各子项的路由与权限过滤。没有可见子项时隐藏分组。租户侧“格式插件”直接列在系统管理下，供租户启用或停用已核准发布。
- Transfer 有任务读取权限时，Console 侧栏只显示“传输任务”，创建操作由任务列表的主按钮进入；仅有创建权限且具备 `meta.catalog.read` 时，侧栏以“创建传输任务”作为模块入口。创建页对前者保持任务列表菜单选中，对后者保持创建菜单选中；直接地址仍按各页面 Permission 校验。
- Ontology 入口按互斥上下文分离：Tenant 的“领域本体建模”（`/ontology/ontologies`）要求 `ontology.revision.read`；Platform User 的“平台本体核实”（`/ontology/platform/definitions`）要求 `ontology.platform_definition.read`，只读已发布能力及依据，不提供建模/发布。权限过滤后没有可见子项的模块不渲染空父菜单。
- Console 只做入口聚合，不承载业务模块的核心业务逻辑。
- Agent 公开入口保留能力首页与独立会话深链；会话身份、分页正文和全会话待答事实按同一可取消请求范围读取，路由同时恢复`session_id`与历史锚点`message_id`。Console只核对入口接线，Agent以真实内存路由和共享请求范围验证切换、取消及迟到响应隔离，不以旧的全量消息API调用文本定义契约。沿既有`test-console-frontend`和`test-agent-frontend`自动发现测试，无新增CI入口；完整模块门禁和实际CI执行步骤分别记证据。
- 右上角账号菜单只提供一个“个人中心”入口 `/system/account`，由 System 页面分类展示基本信息、组织归属和账号安全。无需 IAM 管理 Permission；分类以 `tab=organization|security` 恢复，默认基本信息省略 query。Console 不复制组织成员事实或个人页面逻辑。
- AuthContext 刷新期间清空旧候选权限，隐藏并保留当前路由 iframe；加载失败提供重试。同一 Principal、Context 和 Tenant Membership 重新获得当前页权限后恢复原实例，权限撤销、身份或上下文改变、退出及跨页导航卸载旧实例。`make test-console-frontend` 覆盖未保存草稿、故障重试和身份隔离；真实 Nginx T4 必须确认 iframe 实例及内存状态未因刷新丢失。
- 已认证会话的故障重试调用共享 `refreshAuthorization()`，通过 Token 更新同步恢复 Console 与保留的真实模块，不仅重读宿主权限。引擎授权刷新回归加载真实 System 页面，覆盖重复轮换、故障重试、页面撤权与授权标签撤权后的地址收敛；不写开发授权数据。
- 模块管理查询恢复浏览器回归加载真实 System 前端，验证 Console 地址栏同步不重载 iframe、刷新和新标签恢复组合筛选与分页、单历史及前进/后退。Console 门禁和 CI 同时准备 System 锁定依赖；System 前端改动自动触发该宿主门禁。
- Security 认证刷新回归加载真实纳管和字段策略表单，以 `Outdoor.Persons`、`userInfo.phone` 为资源与字段样例，验证资源选择、算法参数和调整依据在权限重新确认后保留；HTTP 响应使用确定性夹具，不写开发数据库。Console 门禁和 CI 同时准备 Security 锁定依赖，Security 前端改动自动触发宿主门禁。
- 前端样式遵守 `common-frontend/docs/addp前端风格设计规范.md`，不要硬编码 ADDP 主题色。
- Element Plus 组件按页面模板实际依赖导入，不全量注册组件库；`App.vue` 统一提供随语言切换的 locale，入口仅显式注册 loading 指令并加载完整主题样式。开发启动时预构建依赖，避免首次导航替换优化产物；`make test-console-frontend` 的生产构建拒绝完整组件库安装器进入产物，现有浏览器门禁覆盖按需导入后的导航、认证和四主题交互。
- 各模块仍应支持独立运行，Console iframe 集成不能破坏 standalone 模式。
- Console 外层 URL 是 iframe 集成模式下的公开路由事实源。子模块通过共享 Console navigation bridge 同步自身路由；同模块已完成的导航只同步地址栏，不得重载 iframe，浏览器前进/后退或跨页面导航再由 Console 驱动 iframe 到目标路由。公开状态分类、canonical URL 和单历史约束统一遵守 `docs/spec/addp前端路由与可恢复状态规范.md`。
- 页面描述只更新当前已提交路由的最近访问，不参与导航；提前到达或迟到的其他路由描述不得覆盖会话切换的历史。`make test-console-frontend` 加载真实 Agent 页面，验证会话切换的单历史、iframe 保留、刷新与前进/后退，以及描述消息的路由隔离。HTTP 全部使用只读夹具；CI 准备 Agent 锁定依赖，Agent 前端变化同步选中 Console 门禁。
- Graph 本体导航回归在同一 Console 门禁加载真实列表和详情，覆盖查看、稳定页签、单历史项、iframe 保留与前进/后退、刷新。图谱浏览回归另覆盖 Console 四主题切换，核对真实 G6 节点/边标签、选中与取消选中描边、详情、位置及视口保留。夹具仅模拟 HTTP 响应，拒绝 Graph 写请求，不写开发数据库；CI 同步准备 Graph 锁定依赖，Graph 前端改动会选中该宿主门禁。
- Portal 是独立顶层产品界面，但正式入口固定为当前 Console origin 的 `/portal/`；开发环境由 Console Vite 代理到 Portal 前端，不能直接打开 `5185` 形成第二个顶层认证 origin。

Catalog 的编号复制回归读取真实浏览器剪贴板，必须等待回读精确等于本次编号；按钮点击完成不代表异步 `writeText()` 已完成。既有办理详情用例在真实写入前设置受控门闩，首次读取旧值后放行写入，同时验证成功提示不会早于写入完成；不使用固定等待、放宽编号或重跑代替同步。

Catalog 接收方远程搜索回归须等待本次输入后出现精确的接收方类型、搜索词和分页请求，再核对候选名称及当前账号标记；缓存候选可见或加载时旧选项消失不代表防抖请求已发出。使用原断言预算，不新增固定等待、不调整产品防抖，保留原账号凭据和零写命令检查。

Meta 手动扫描组件回归复用本模块的隔离浏览器入口，在 Meta 自身 Vite 夹具中挂载真实 `ManualScanDialog.vue` 与 Element Plus 样式。中文／英文、初始选中／未选中的强制识别选项共用 Hosted 的 `checkLabeledCheckbox`：点击可见 label，保留已选中状态，核对精确 scope/basic/force 载荷只提交一次。HTTP 后端不被调用，不使用个人会话或扫描服务。Meta 前端变化通过共享影响矩阵选中 Console，CI 同步安装 Meta 锁定依赖；端口、缓存及进程退出仍归既有共享浏览器隔离入口。

Spark 双集群 Hosted 登录必须直接请求 Develop 的 canonical 新建工作流地址（`action=create`）。Console 的既有登录目标回归从实际 Hosted 调用读取静态参数，并与 Develop 的正式 `buildDevelopTaskEditorLocation` 及真实 Vue Router 结果比较；保留共享登录 helper 对完整 query 的严格校验。该纯路由工具变化通过共享影响矩阵选中 Console，无需启动 Develop 后端或增设前端夹具。

Spark 双集群页面的回查复用 `browserAPIFromNavigation`／`browserAPIFromResponse`，从真实页面当前请求绑定临时API，并核对同一User、Tenant与精确十五项权限；禁止缓存登录Bearer建立贯穿多次导航的独立客户端。并发工作流先完成同批终态与Master差集，再依次打开详情并重新绑定会话，避免一页导航刷新干扰另一页在途验证；执行、并发观察、结果与截图断言保持。所有临时API在场景结束统一释放，不改产品认证或权限。

## 开发与验证

```bash
bash scripts/dev/start.sh -console
cd console/frontend && npm run build
```

访问：`http://localhost:5170`

## 相关文档

- `console/frontend/README.md`
- `common-frontend/CLAUDE.md`
- `common-frontend/docs/addp前端风格设计规范.md`
- `docs/guide/addp部署和开发步骤.md`

Console 通过共享 `useConsoleUnsavedChangesGuard` 拦截活动 iframe 有未保存修改时的菜单、跨模块及历史导航。模块内部已完成确认的同步导航不重复确认；桥接返回取消结果。`make test-console-frontend` 包含确定性测试、离页与认证浏览器回归及构建，Platform CI 同步安装 Chromium。定位 CDC 等单个浏览器场景可传入 `CONSOLE_FRONTEND_BROWSER_ARGS='--grep CDC'`，仍由标准隔离入口启动；筛选运行仅证明所选场景，默认及 CI 不传此参数以运行完整浏览器门禁。

Console 的一次性 Ubuntu CI Runner 在安装 Chromium 前核对既有 `mirror+file` APT 契约，将镜像列表固定为 Runner 原已提供的 Canonical 官方 HTTPS 归档。Ubuntu suites、components、签名 keyring 和其他软件源保持原值，随后仍完整执行锁定 Playwright 的 `install --with-deps chromium`。此准备设置只作用于已选中的 Console Job，不修改其他模块、浏览器版本或测试范围，不缓存或跳过系统依赖。完整门禁保留20分钟预算；浏览器使用两个Worker按文件并行，`fullyParallel: false` 保持同文件顺序。page/context级HTTP夹具与独立浏览器上下文隔离身份、存储和写入模拟；多标签页只在所属测试内部共享上下文。Vite仅服务源码，端口、缓存、输出及退出清理由共享标准入口拥有。单测、全部浏览器回归、构建与失败证据保持完整，历史超时和Linux验证边界见[CI 与交付规范](../docs/spec/testing/CI与交付规范.md)。准备日志保留包下载量、速率和分段时间，不能把安装阶段变快替代完整门禁通过。

局部权限导航夹具按当前同源 `/module-ui/transfer/` 和 `/portal/` 路径在所属BrowserContext拦截文档，包括弹窗首次导航；允许进入的用例必须回读夹具文档标题，不能仅凭iframe src或弹窗URL通过。此类导航权限测试不启动或代理个人Transfer/Portal服务，也不计这两个模块真实页面验收。

查询服务离页回归在现有 Console 宿主夹具中加载真实 `QueryServiceForm.vue` 和 Service API 客户端，HTTP 响应由 Playwright 拦截，不依赖或写入开发数据库。该入口需要 Console 与 Service 两个前端的锁定依赖；测试自动启动使用当轮独立回环端口的 Console/Service 两个 Vite 服务，通过仅 E2E 启用的代理加载 iframe，覆盖 SQL/参数保留、内部及宿主导航、历史、刷新和保存失败/成功，以及已有服务编辑的版本冲突、确认重载、同组件身份切换和旧响应隔离。Service 前端变更经共享改动矩阵触发 Console 门禁，CI 同步安装 Service 依赖。

数据服务导航浏览器回归复用正式 `PortalSidebar`、`PortalIframe`、菜单配置及 Service 的 `App`、`Layout` 和路由表。`service-navigation.spec.js` 在同一门禁中覆盖五个入口的唯一导航、刷新、前进/后退、目录两个管理按钮的 iframe 保留与单历史项、注册卡片详情返回，以及独立访问菜单一致性；夹具仅用 hash history 隔离 URL，认证由现有认证浏览器门禁单独验证。

`registered-service-unsaved.spec.js` 复用同一正式导航夹具，覆盖注册表单的内部返回、Console 菜单、历史与刷新保护，普通字段、关键词及三类认证输入的保留，以及创建/更新失败后继续编辑、提交期间禁用输入、成功后的保护清除，以及确认离开后迟到的创建/更新成功和失败响应不干扰新草稿；所有写请求均由 Playwright 模拟，不写业务数据库。

Elasticsearch 正式 T4 浏览器用例 `e2e/online/elasticsearch-consumer-flow.spec.js` 通过真实 Console 登录同一普通用户，覆盖 Meta 重扫及稳定索引身份、Manager 文档分页与空索引、Develop Monaco 编辑器的 ES DSL 执行。多行 JSON 使用浏览器剪贴板和粘贴键输入，核对实际预检请求的完整查询及允许结果，避免逐字输入触发括号自动补全；执行结果读取页面自身的轮询响应并核对同一 execution_id，不使用整页导航前捕获的旧令牌。对应编辑器输入与执行响应回归由 `make test-develop-frontend` 验证；真实部署用例只由 Hosted Online 专用部署执行，产出四张截图和同一身份的报告，不计入确定性前端夹具 T3。

MySQL/Doris 结果页面扩展既有 `hdfs-spark-consumer-flow.spec.js`，同一普通 User 核对首次创建、覆盖、下游读取的 Develop 执行页及 Manager 五行精确预览。真实 DOM 单元格逐值比较 bigint、Decimal、null、空串、emoji 尾随空格和百字符文本，不使用会压缩空白的文本断言。API、原生物理结果、浏览器身份和执行 UUID 必须一致，八张新增截图与原十二张截图共同进入报告；缺少任一引擎或证据均失败。标准入口和手工 Hosted Job 保持不变，真实运行前不计为 T4 通过。

Manager 的 `manager-internal-artifact-lineage` Hosted suite 使用同一普通消费身份分两阶段验证 DAE／3DS：生成前检查真实 Console 中的 `generate_model_3d_glb` 入口；API 生成完成后再检查 ready GLB 的缓存消费、内容与渲染，此时生成按钮必须消失且浏览器不得重复生成。两个阶段共用现有 Playwright 用例和报告校验，点云、PPTX、COG 及领域清理断言保持完整。`make test-manager-online-runner` 验证阶段顺序、报告完整性和失败清理；真实链路仍由原 Hosted suite 验收。

PPTX PDF 与 COG 的物理观察结果在同一次检查完成后分别写入 `manager-artifact-physical-<action>.json`，即使后续浏览器验收失败也保留原始观察证据；领域清理仍由原删除接口执行，不得以 Hosted Infra 的最终销毁替代对象不存在与源文件保留检查。

浏览器验收复用现有认证测试 helper 区分匿名初始化与已认证消费：首次登录前，无 Refresh Cookie 的 `POST /api/v1/system/refresh` 401 单独计入报告，最多一次；首个带 Token 的认证上下文请求起，任何 API 失败仍使验收失败。其他匿名 API 错误、刷新 403／500、登录后的刷新 401 及非原生匿名刷新诊断的 warning／error 均不得排除。

执行导航回归在既有 Console 隔离门禁中加载真实 Develop／Monitor 页面，核对最近 pending／running UUID、单历史、结果页瘦身、受限 return_to、刷新及前进后退。Develop 前端变更会选中 Console，CI 同步准备 Develop 锁定依赖；HTTP 全部为只读夹具，不执行任务或访问个人服务。

Console 前端 Linux CI 的整 Job 上限为 30 分钟，包含只读模块夹具依赖准备、完整浏览器回归、构建和清理。原 20 分钟窗口曾在 361 项回归与构建成功后于汇总阶段超时；不以调整此 Job 上限改变单例断言、并发数或真实验收预算。
