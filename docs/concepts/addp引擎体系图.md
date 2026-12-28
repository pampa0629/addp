# ADDP 引擎体系图

本图说明引擎身份、目录、Provider 和模块消费边界。实现细则见[插件接口](../spec/addp引擎插件接口规范.md)、[能力声明](../spec/addp引擎能力声明规范.md)、[路径语义](../spec/addp存储引擎路径体系规范.md)和[引擎模块消费关系](引擎模块消费关系.md)。

## 核心概念

| 概念 | 语义 |
| --- | --- |
| Engine Instance | System 中代表一个实际引擎的永久实例，含租户、类型、连接配置、能力、生命周期和连通性观测 |
| Engine Plugin | `common/engine/plugins/<type>` 的连接、校验、目录和能力适配 |
| Capability | 版本化 `engine.capabilities/v1` 结构化能力声明 |
| Engine Catalog | 引擎实时目录层级和事实读取抽象，使用 `EngineCatalog*` 命名，区别于企业 Catalog |
| Item | 可描述、预览、读取或写入的叶子数据项 |
| AI Workflow / Inference Runtime | 专业工作流与统一 `addp.inference/v1` 数据面，分别由对应 owner 管理 |

`inference/` 负责 Provider Connection、Model Deployment、Model Profile、凭据和配置，不等于引擎插件目录。`common/engine/plugins/inference_runtime` 只消费 Runtime 契约，`system.engines` 仅登记确定端点，不能复制第二套 Inference 控制面。

### Engine Instance 身份与生命周期

- `engine_id` 是实际引擎的永久 ID。同一引擎搬迁只更新地址和观测，保留 ID、元数据和任务引用。改接另一实际引擎必须创建新实例并由 owner 显式迁移。
- `ConnectionSpec` 的 `identity=true` 字段形成地址去重键。相同租户、类型和规范化地址的 active/disabled 注册返回原 ID，deleting 拒绝，deleted 墓碑不占用地址；恢复墓碑须检查未被其他实例占用。名称不构成身份。
- 生命周期为 `active/disabled/deleting/deleted`。只有 `active + online + capability matched` 可执行；offline/unknown/checking 保留展示并明确禁选。删除先做只读影响评估，进入 deleting 后冻结新绑定和执行，cleanup 完成才成为保留 ID、类型、身份键和审计的墓碑。System 不物理删除墓碑。
- 连通性观测独立于生命周期和聚合根版本。连接状态、最后检查、版本事实失败时保留上次成功事实，不因后台巡检递增用户编辑版本。
- 已绑定任务遇到 offline、disabled、deleting 或 deleted 只能显示不可用原因，禁止自动改选、清空或按名称替代。恢复墓碑须用户确认完整连接配置并重新检测。用户登记的实例归租户，`created_by` 仅审计，不是后续授权。
- `tenant_id=NULL` 只用于平台共享计算或服务引擎，调用仍按当前租户授权。`inference_runtime` 绑定 Runtime 服务端点，不登记厂商账号或模型端点。

### Doris 副本与模块启动

Doris 原库、副本都是独立实例，一次事务只建立一项关系。副本记录原库 ID，不可把普通实例改副本、跨租户或级联绑定，副本不作为普通执行目标、不复制数据、不签发授权。

零 Engine Instance 是合法状态。System 和业务模块启动/readiness 不依赖任何可选引擎，连接巡检异步执行，单实例失败不得终止其他模块。模块必需 Infra 仍按部署契约检查。Runtime 通过注册接口异步自注册，失败只影响自身发现。请求阶段再次核验实例状态和能力，不能用 TCP 探活或第三方驱动伪装真实数据面；DM8 macOS 开发只保存描述，真实连接必须在注入官方驱动的 Linux ARM64 进程执行。

## 实时目录、快照与预览

| 概念 | 归属 | 作用 |
| --- | --- | --- |
| 实时 Engine Catalog | System | 发现当前 schema/table、bucket/object、collection、目录等 |
| 元数据快照 | Meta | 扫描结果、字段、空间事实和扫描状态 |
| 数据预览 | Manager | 按当前授权读取真实内容 |

System 的 `POST /api/v1/system/engines/:id/catalog/children` 受连接身份原生权限上限约束，ADDP 授权只能收窄不能扩大。Catalog 可达不等于目标表已授权或内容可读。Meta 负责扫描和持久快照，不再提供新的实时浏览公共接口；Manager 展示快照并通过自身预览能力读内容。连接观测是缓存，不是持久连接句柄。

## 全局架构与 Provider

```mermaid
graph TB
 System[System 引擎登记/加密/能力/状态]
 Common[common engine plugins]
 Meta[Meta 扫描与快照]
 Manager[Manager 预览]
 Develop[Develop 查询/工作流/Notebook]
 Service[Service 数据服务]
 System --> Common
 Meta --> System
 Manager --> System
 Develop --> System
 Service --> System
 Meta --> Common
 Manager --> Common
 Develop --> Common
 Service --> Common
```

Provider 关系保持单一方向：EnginePlugin 提供 `EngineCatalogProvider`、`EngineCatalogFactsProvider`、`StoreProvider`、读写/Range/Batch/ChangeStream、QueryRuntime、FederatedQuery、WorkflowRuntime 和 ScriptRuntime。上层不再使用旧的 `ListSchemas/ListTables/ListColumns/ListBuckets/ListCollections` 契约，模块只能通过正式 provider 和当前执行授权访问。

## 引擎分族与调用原则

当前分族包括关系/表格型、MongoDB、Neo4j/FalkorDB、对象存储、NFS、Kafka、GeoPython/Spark/Math/Model3D/PointCloud/SuperMap Workflow、Jupyter 和 ADDP Inference Runtime。能力声明只表达引擎 native/provider 能力，不把 Transfer、Manager 预览或模块适配状态塞入 `engine.capabilities/v1`。

- 启动和健康检查不探测可选引擎，具体请求再解析绑定。
- 目录发现统一 `EngineCatalogProvider.ListChildren`，叶子事实统一 `DescribeEngineCatalogFacts`。
- 查询和工作流使用对应 Runtime Provider，动态算子/参数不写 capabilities。
- Meta 使用 `catalog_paths` 表达引擎目录路径，Manager/Service/Develop 复用同一资源身份和授权边界。
- Notebook、交互 SQL、Workflow 的数据访问来自本次执行发起者，已发布服务来自冻结数据源绑定；不能把前端可见或 Engine online 当授权。

## 验收边界

引擎注册、能力、目录、连接、运行时注册、模块消费、权限和生命周期分别验证。控制面登记、健康接口、页面选择或单个 Provider 测试不能代替真实引擎连接、内容读取、写入、Hosted 或产品验收。


## 兼容旧链接
以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。
<a id="develop-notebook-引擎绑定边界"></a>
<a id="doris-只读副本登记"></a>
<a id="duckdb-联邦查询-runtime-边界"></a>
<a id="notebook-原生引擎门面"></a>
<a id="spark-集群与内置运行时边界"></a>
<a id="一核心概念"></a>
<a id="三provider-关系"></a>
<a id="二全局架构"></a>
<a id="五当前支持的引擎"></a>
<a id="六调用原则"></a>
<a id="列表摘要与详情事实"></a>
<a id="单对象导航与路径来源"></a>
<a id="原生表达与-sdk-注册状态"></a>
<a id="四模块消费关系"></a>
<a id="失败语义"></a>
<a id="实时-engine-catalog元数据快照和数据预览的边界"></a>
<a id="模块启动独立性"></a>
<a id="目录新鲜度与调用期限"></a>
<a id="读取契约与授权"></a>
