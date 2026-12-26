# ADDP 共享模块介绍

本页只定义共享能力的唯一归属和边界。模块使用方式、API 版本与验收证据回到各正式规范，避免在本页复制业务实现。

## 平台共享知识资产

平台 Skill 的唯一目录是仓库根目录 `skills/`。它独立于 Go `common/`、`common-frontend` 和 `common-python`。通用 SDK、ToolExecutor 和资源模型由共享库提供，只有出现多个相同契约的 Python 消费者时才提取公共实现。Copilot 当前只生成固定场景候选，不执行完整 Skill。详见 [ADDP Skill 规范](../skills/addp-Skill规范.md)。

## Common 模块

`common` 负责后端跨模块共享代码。它不拥有业务状态、IAM 事实或模块私有 API。

| 能力 | 唯一职责与限制 |
| --- | --- |
| `client`、`models`、`config` | System/Owner Client、Engine 与 `connection_info` 模型、部署配置读取和服务地址构造。模块不得恢复环境变量或默认端口双轨。 |
| `secretcipher`、`dataprotection` | 敏感配置 AES-256-GCM 与 `addp.protection_projection/v2` 类型化投影、默认保护和确定性遮盖。不得审批申请、授予资源权或建立中央业务 ACL。 |
| `modulelifecycle`、`buildinfo`、`runtimehealth` | 构建身份、进程存活、System 注册/就绪、后台实例心跳和容量观测。仅发布当前状态，不承载 execution 领取权、租约或 fencing。 |
| `taskprovider`、`query`、`engine/selection` | `task.capabilities/v2`、execution 契约校验、查询参数绑定/副作用分析和 Engine capability 解析。TaskProvider 不解释 Owner 私有结果。 |
| `contentio`、`format`、`format/pmtiles`、`format/rastermosaic` | 内容定位与读写、格式描述、Provider、PMTiles v3 和 Raster Mosaic 实现。 |
| `dataitem`、`resourcetree` | 候选内容组织和已落库 Meta 事实的资源树/locator 投影。只做纯转换，不查询远程服务、不处理权限、扫描或内容读取。 |
| `authorization`、`client/meta.go`、`client/security.go`、`client/system_service.go` | 共享授权 DTO、Meta/Security/System Service Bearer Client、生命周期注销和稳定错误分类。不得复制私有 Client、Internal API Key 或 Tenant Header。 |
| `engine/workflowaccess` | 将已解析资源转换为 `addp.workflow.access-plan/v1` 执行计划和脱敏审计计划，不保存任务定义或触发扫描。 |

Go Client 的共同规则是使用短期 Bearer。Tenant 请求绑定不可变 Tenant Context，Platform 操作使用 Platform Context，用户扫描使用独立的已验证 User Bearer。401 仅可精确失效被拒绝 Token 并重放一次，其他错误不得降级。`TenantAPIError`、`TenantTransportError` 和 `SystemAPIError` 的稳定状态、错误码和路径保留给调用方分类，调用方不得解析本地化正文。

`common-python/addp_common/workflow_runtime` 提供 Workflow 定义校验、DAG 排序、引用解析、execution 状态和标准错误。`common-python/addp_common/tools` 提供 Manifest、ToolExecutor 和短期 Delegated Access Token。Python Client 不维护各模块私有 HTTP 路径、认证或业务判断。`common-python/addp_common/resources` 只承载 Owner 已确认的 `ResourceFact`，不负责搜索、权限或领域生成。

### 资源树与 locator 共享边界

1. `common/resourcetree` 只提供 `ResourceLocator`、`TreeNode`、`TreeBuilder` 和纯转换。
2. Meta Backend 维护 `/api/v1/meta/resource-tree/{engine_id}`、`/node`、`/ancestors`、`/search`、`/refresh` 等事实 API，数据来自已落库 `meta_node`/`meta_item`。
3. Manager、Transfer、Develop、Service、Agent 等只消费 locator 和 Meta API，可以保存执行快照或 capability 结果，但不得复制 TreeNode、解析器或资源树事实入口。

跨模块资源选择时，已有资源的主身份只能是 `selection.identity.locator`。创建目标用 `parent_locator + name`，不得生成尚不存在资源的虚拟 locator。默认先过滤后禁选，权限和业务筛选由宿主负责。

```
require github.com/addp/common v0.0.0
replace github.com/addp/common => ../../common
```

`connection_info` 是引擎连接事实源，底层 DSN 由对应 Engine Provider 构造。Platform 机器调用不得复用 Tenant Client。Ontology 平台发布核验使用未绑定 Tenant 的 Platform Service Token，只做当次权限观察，不写定义、不构图、不签发凭据，详见[本体定义与发布规范](../spec/addp本体定义与发布规范.md)。

共享执行记录和后台心跳的 schema 初始化由 System Backend 独占，其他 Backend/Worker 只读校验版本。业务 schema 迁移归各 Owner，连接建立不得隐式触发 Worker 迁移。

普通查询统一走 `QueryRuntimeProvider.PrepareQuery()`。Owner 从同一计划读取 `QueryAnalysis`，只有存在本地纳管目标时才读取 `QueryReadSet` 并执行该计划。二者不读取 Meta、Catalog 或 Security，也不等于查询结果。共享能力的破坏性变更必须按受影响模块整体验证。

**另请参阅**：[common/README.md](../../common/README.md)、[共享前端架构说明](../../common-frontend/docs/ARCHITECTURE.md)。

## Common Frontend

`common-frontend` 提供 Vue 3 组件、工具和类型。共享源码按 `basic`、`map`、`chart`、`dag`、`graph`、`agent-ui` 和独立预览入口分工。模块负责数据加载、权限上下文、路由和协议适配，不复制基础渲染或交互实现。

### 血缘查看器边界

`common-frontend/graph` 是 `LineageViewer`、血缘 DTO 标准化和宿主注入 client/composable 的唯一实现位置。查看器只消费 Meta 血缘 API，不保存血缘事实，也不拼接 ResourceLocator。Manager、Service、Asset、Portal 等宿主可直接嵌入，宿主负责权限、路由和点击后的业务跳转。`basic/` 不承载图谱逻辑。

共享组件约束如下。

- `TabularResultRenderer` 是表格预览和有界查询的唯一基础表格实现，`DataPagination` 是受控分页实现。组件不决定服务端/客户端加载策略。
- `ResourceTree` 负责展示，`ResourceTreePicker` 负责表单选择，`StorageEngineForm` 负责引擎表单。地图和文件预览使用各自入口。
- 共享前端只保留一个 Vue 实例，通过 `overrides` 接入模块；目录、导出和依赖配置以[共享前端 README](../../common-frontend/README.md)和架构说明为准。

Common 的部署连接由 `OpenPlatformInstallation`/`OpenPlatformRuntime` 区分部署与运行身份，Python Agent/Copilot 由 `addp_common.infra.database` 装配。模块各自负责迁移、事务和错误处理。

### 不透明查询令牌

`common/opaquetoken` 是用途隔离的 JSON AES-GCM 编解码唯一实现。Service 查询游标/Feature ID 和 System 运行日志游标可复用该包，但版本、身份、查询绑定、过期和授权校验仍由领域 Owner 负责。敏感配置值仍由 `common/secretcipher` 处理，解密成功不等于授权成功。
