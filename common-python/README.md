# ADDP Common Python Module

Python 共享模块，为 ADDP 平台的 Python 后端提供统一客户端、工具函数和 Workflow Runtime 协议执行核心。

`addp_common.workflow_runtime` 负责 `addp.workflow/v1` 的 workflow definition 校验、拓扑排序、`$ref` 解析、异步 execution 状态和标准错误。它不是独立工作流引擎，不包含 GeoPandas、Spark、PDAL 或三维转换器领域逻辑。

## 服务端 HTTP 观测

Agent/Copilot 的单进程 Backend 共用 `addp_common.httpmetrics.server.HTTPObservationMiddleware`，统一记录完整 HTTP 请求并结束可选 Trace；流式响应、认证／Ready 拒绝与异常均沿同一次生命周期处理。全量指标与 Trace 采样独立，原仅 Trace 的服务端入口已删除。启用私有指标端点后，Registry 发布正式 ModuleRegistration 的身份、启动时间，以及本进程累计 CPU 秒数与当前 RSS 字节数。

受保护来源由 `addp_common.httpmetrics.start_optional(registration)` 在服务生命周期内启用，仅成功监听后发布私有 `process_metrics` 声明；退出关闭来源。开发使用现有逐启动单元计划，产品部署使用同一 SDK 输入与仓库外只读证书。权限、512 组合／4 MiB 边界及本地验证标准见[平台运行观测规范 6.4](../docs/spec/addp平台运行观测规范.md#64-http-接口质量分阶段接入)，不能将本批记作其他 Runtime 或正式身份已验收。

## CLI 安装

正式 CLI 交付物是 GitHub Release 中的 `addp-common` wheel，当前版本为 `0.1.14`。下载 wheel 和同名 SHA-256 文件，校验后安装到隔离环境：

```bash
RELEASE=v0.1.14
VERSION=${RELEASE#v}
WHEEL="addp_common-${VERSION}-py3-none-any.whl"
curl -fLO "https://github.com/pampa0629/addp/releases/download/${RELEASE}/${WHEEL}"
curl -fLO "https://github.com/pampa0629/addp/releases/download/${RELEASE}/${WHEEL}.sha256"
shasum -a 256 -c "${WHEEL}.sha256"
gh attestation verify "${WHEEL}" --repo pampa0629/addp
PIPX_DEFAULT_BACKEND=pip pipx install "./${WHEEL}"
addp --version
```

GitHub Release 是当前唯一正式分发路径。也可以用 `python3 -m venv` 和该 wheel 安装到隔离环境；正式安装不使用本地源码构建、editable 源码目录或仓库内 `.venv`。PyPI 或私有包仓库待账号、权限和发布策略明确后另行设计，不与当前路径并存。

维护者准备新版本时使用根目录唯一入口 `make prepare-cli-release RELEASE_VERSION=X.Y.Z`，不要分别手改上述版本位置。该命令只更新版本事实，不提交、不打 Tag、不推送；版本提交的 Platform CI 成功后，再运行 `make check-cli-release RELEASE_TAG=vX.Y.Z` 完成 Tag 前校验。

### CLI 升级与卸载

升级时先把上面的 `RELEASE` 改为目标版本，重新下载并验证该 GitHub Release 的 wheel 和 SHA-256，再覆盖现有 pipx 环境：

```bash
PIPX_DEFAULT_BACKEND=pip pipx install --force "./${WHEEL}"
addp --version
addp auth status
```

当前没有 PyPI 索引版本，不能假设 `pipx upgrade` 会发现新的 GitHub Release。`PIPX_DEFAULT_BACKEND=pip` 固定使用 pip 安装已验证的 wheel，避免 PATH 中其他包管理器版本影响结果，并兼容尚无 `--backend` 参数的 pipx 版本；`pipx install --force` 会更新现有 `addp-common` 隔离环境。OS Keychain 中按 ADDP Base URL 保存的登录会话不属于 Python 虚拟环境；升级后通过 `addp auth status` 实际刷新并验证会话。

卸载前必须先撤销 OAuth 会话并删除 Keychain 中的 Refresh Token，再移除 pipx 环境：

```bash
addp auth logout
pipx uninstall addp-common
```

`pipx uninstall` 只删除 Python 环境和 `addp` 命令，不代替 OAuth 撤销。如果 `addp auth logout` 因 System 暂时不可用而失败，应在服务恢复后先完成退出，不要直接把遗留凭据改存到文件、环境变量或其他旁路。

### macOS Keychain 首次授权

macOS 首次保存或读取 CLI Refresh Token 时，可能显示“Python 想要访问你的钥匙串中的密码 `addp-cli`”。此处应在系统弹窗中输入当前用户的“登录”钥匙串密码，通常就是 macOS 登录密码；它不是 ADDP 账号密码，也不应输入终端、浏览器授权页或发送给其他人。

正常首次使用选择“允许”即可，本项目不默认建议对通用 `Python` 进程选择“始终允许”。如果选择“拒绝”，CLI 会返回“无法访问操作系统凭据存储”，不会降级到明文文件。重新执行原命令并允许访问；如果 `addp auth status` 随后返回 `authenticated:false`，说明先前登录没有保存 Refresh Token，需要重新执行 `addp auth login`。Python、pipx 环境或可执行文件身份变化后，macOS 可能再次询问。完整排查步骤见 [ADDP 常见故障排查指南](../docs/guide/troubleshooting/认证与引擎注册.md#macos-询问-python-访问-addp-cli-钥匙串密码)。

其他 ADDP Python 模块在仓库内开发时继续通过各自依赖声明引用 `../../common-python`，不把 CLI wheel 当作服务运行时部署机制。

## 使用示例

```python
from addp_common.client import DevelopClient, ManagerClient

# 用户请求（使用 opaque Access Token）
develop = DevelopClient(
    base_url="http://localhost:8000",
    user_token="user-access-token"
)
workflow_engines = await develop.list_workflow_engines()
operators = await develop.list_operators(workflow_engines[0]["id"])

# 当前用户数据搜索
manager = ManagerClient(
    base_url="http://localhost:8000",
    user_token="user-access-token"
)
results = await manager.search("城市", page_size=10)
```

## 客户端列表

公开客户端以 [`addp_common.client` 导出入口](addp_common/client/__init__.py)为准；下表链接到对应实现。令牌来源、Runtime 注册助手等配套入口见[模块目录导航](CLAUDE.md#重要目录)。

| 客户端 | 职责与访问边界 |
| --- | --- |
| [`BaseClient`](addp_common/client/base.py) | 基础 HTTP 客户端。 |
| [`SystemClient`](addp_common/client/system.py) | System 模块（引擎管理）。 |
| [`MetaClient`](addp_common/client/meta.py) | Meta 模块（元数据搜索）。 |
| [`DevelopClient`](addp_common/client/develop.py) | Develop 模块（SQL、工作流、算子）。 |
| [`ManagerClient`](addp_common/client/manager.py) | Manager 模块（数据管理、预览）。 |
| [`ServiceConsumerClient`](addp_common/client/service.py) | Service Consumer Catalog、Descriptor 和发布查询服务执行，见下文 [Consumer SDK](#service-consumer-sdk)。 |
| [`GraphClient`](addp_common/client/graph.py) | 图谱目录、结构描述、实体搜索、邻居与子图；访问权限、显式公开策略和保护边界见 [Graph 契约](../graph/CLAUDE.md#iam-permission-所有权)。 |
| [`OntologyClient`](addp_common/client/ontology.py) | 已激活原生定义的类目录与上下文、平台能力定义读取；不读取业务实例。身份与版本规则见[原生定义消费](../docs/spec/addp本体定义与发布规范.md#五原生定义消费与假设性试算)和[平台能力消费](../docs/spec/addp本体定义与发布规范.md#八平台能力与图依赖消费)。 |
| [`InferenceClient`](addp_common/client/inference.py) | 经 System 发现 Runtime，调用 Profile 解析、Chat、Embedding 和 Rerank 数据面；使用受信模块的 Service Token 与显式 Tenant Context，见[数据面身份](<../docs/spec/addp AI推理接口规范.md#管理权限与数据面身份>)。 |
| [`CopilotClient`](addp_common/client/copilot.py) | Copilot 模块（结构化生成）。 |
| [`TransferClient`](addp_common/client/transfer.py) | Transfer 停止态定义、只读配置预检、Owner 审批启动与受限执行观察，边界见下文。 |
| [`ModuleRegistryClient`](addp_common/client/module_registry.py) | 模块实例注册、心跳、注销与本地登记状态；使用 Platform Service 注册自身模块，见[登记身份](../docs/spec/api/健康与平台控制面.md#平台节点台账与模块实例关联)。 |

`OntologyClient` 定义消费要求 Tenant User 或精确对应 Tool 的 Delegated Token 及 `ontology.semantic.read`；类上下文必须沿目录返回的 `revision/generation/activation_version` 读取。它与 Graph 知识服务的职责、权限分别核对。Inference 的 Provider 凭据由 [Inference owner](<../docs/spec/addp AI推理接口规范.md#四凭据>)管理，不由调用 SDK 的模块保存或直接使用。

通用访问身份见[认证方式](#认证方式)，CLI／Agent Tool 委托约束见[开发规则](CLAUDE.md#开发规则)。客户端导出或静态契约核对不证明当前调用获权、真实服务可达或模型可用；回归、产品 E2E 与真实跨模块验收的分工及未覆盖项统一见[开发与验证](#开发与验证)。

Transfer 预检的正文归属与边界：

- **请求与报告**：`check_task_config()` 与 `create_task()` 共用完整请求，固定无计划、未启用、无自动扫描；预检不创建、重试或执行任务。完整三态报告、诊断与事实摘要见[报告与三态结果](../transfer/docs/transfer-基本概念及配置说明.md#报告与三态结果)，未检查项见[快照覆盖](../transfer/docs/transfer-基本概念及配置说明.md#快照覆盖与未检查项)，`config_hash/binding_hash` 内容绑定见[摘要与输出保护](../transfer/docs/transfer-基本概念及配置说明.md#摘要绑定与输出保护)；摘要不是授权票据，实时事实与逐值检查仍归运行期。
- **权限与委托**：三项权限交集为 `transfer.task.create`、`meta.catalog.read`、`system.engine.read`；委托 audience 唯一为 `transfer`，Scope 唯一为 `transfer.task.config.check`。CLI 经同一 ToolExecutor 调用；共用输入 Schema、签发与 Owner 校验统一见 [Tool 契约](../docs/spec/addp智能体Tool开放规范.md#34-当前-tool-集合)；HTTP 入口身份与读取范围见[预检权限契约](../transfer/docs/transfer-基本概念及配置说明.md#预检请求权限与读取范围)。
- **结果与复核**：HTTP 200 不等于 `supported`，`supported` 不是执行保证；`unsupported` 阻止 Agent 创建，`unknown` 须说明未检查项并取得知情确认，才可仅保存未运行定义。权限、依赖失败或损坏报告不能降级为 `unknown`。复核与创建前重检、原参数和稳定报告的绑定及变化后的重新确认见[HTTP 预检接入](../transfer/docs/transfer-基本概念及配置说明.md#agent-tool-与创建复核)和[创建条件与复核](../docs/spec/addp本体定义与发布规范.md#九transfer-创建条件与复核)；SDK／离线结果与真实链路的验收分工见[开发与验证](#开发与验证)。

`TransferClient.start_task()` 首次仅申请 Owner 运行审批，恢复仅消费已批准引用；SDK 没有批准方法，也不重试启动。`get_execution()` 只投影执行状态、计数、时间及类型化诊断，删除任意 metadata、原始错误及业务值；`get_run_approval()` 仅用于原 User 的同步审批状态读取，不是委托决定入口。手动确认、身份／配置绑定及不确定结果处理以[运行 Tool 契约](../docs/spec/addp智能体Tool开放规范.md#48-transfer-运行审批与执行读取)为准。

## Service Consumer SDK

Python 程序可以复用 `addp auth login` 建立的 OS Keychain 会话，不需要复制 Access Token：

```python
from addp_common.client import (
    QueryPageRequest,
    ServiceConsumerClient,
    StructuredQueryRequest,
)

client = ServiceConsumerClient.from_cli_session("http://localhost:8000", "http://localhost:8046")

catalog = await client.list_services(service_type="query")
summary = catalog.data[0]
descriptor = await client.get_descriptor(
    summary.ref,
    expected_contract_fingerprint=summary.contract_fingerprint,
)

request = StructuredQueryRequest(
    select=descriptor.input_contract.default_selection,
    page=QueryPageRequest(limit=descriptor.input_contract.page.default_limit),
)
async for result in client.iter_query_pages(descriptor, request):
    consume(result.data)

await client.close()
```

SDK 只返回 Consumer Contract 类型和原始 Python records。pandas、GeoPandas、图表或其他应用层转换由调用方决定，不进入共享客户端依赖。`get_descriptor()` 必须传入 Catalog 或持久配置中冻结的 `contract_fingerprint`；公开契约改变后显式失败，不按名称或新指纹自动改绑。

## Notebook 会话能力

使用前先由 Develop 创建隔离 Notebook Session；原生门面的职责、类型和实时目录规则见[引擎体系](../docs/concepts/addp引擎体系图.md#notebook-原生引擎门面)。普通用户没有来源 Grant 时仍可计算和保存，未获引擎管理读取资格时 `engines.list()` 返回空列表。PostgreSQL 的 `metadata_read` 或 `read` 可用于发现；每次打开 `head()`、`scan()` 或 `sql()` 时，全部实际来源都须有 `read`。任一来源无权时返回 `403 notebook_data_forbidden`。功能权限与撤权时点见[授权上下文规范 5.3](../docs/spec/addp授权上下文规范.md#53-notebook-会话授权)。以下示例需要已核实的输入：

| 输入 | 来源与前提 |
| --- | --- |
| `selected_engine_id` | 当前 Session 发现列表中用户明确选定的 PostgreSQL 实例 ID；同类型存在多个实例时不任取第一项。 |
| `schema_name`、`table_name` | 该实例当前原生目录中已确认的 Schema／表名；不假定存在 `public`、`roads` 或固定业务列。 |
| `geometry_column`、`source_crs` | 同一目标表已核实的 Engine Catalog facts，供空间转换片段使用；不能把列名、非空几何或示例 EPSG 值当作 CRS 证明。 |
| `read_query`、`query_params` | 针对选定实例另行确认的只读 SQL 与有序参数列表；选择了 `table` 对象不会自动绑定后续 SQL 的表或字段。 |

### 发现与资源选择

```python
from addp_common.notebook import engines

available_engines = engines.list()
available_engines

# 根据用户明确选择的 ID 复核，不能按列表顺序或同名实例代选
pg_descriptor = next(
    (engine for engine in available_engines if engine["id"] == selected_engine_id),
    None,
)
if pg_descriptor is None or pg_descriptor["engine_type"] != "postgresql":
    raise RuntimeError("请选择当前会话中已确认的 PostgreSQL 实例")

pg = engines.client(pg_descriptor["id"])
pg.schemas()
pg.tables(schema=schema_name)
table = pg.table(schema=schema_name, name=table_name)
```

`engines.client()` 按精确 `engine_type` 返回已注册的原生只读门面，类型以[客户端注册表](addp_common/notebook/engines.py)为准，并校验当前描述符的目录模型与能力；未知类型明确拒绝，不提供通用 fallback。引擎分组与尚未接通的映射见[SDK 注册状态](../docs/concepts/addp引擎体系图.md#原生表达与-sdk-注册状态)，目录可见不等于已有原生门面。

也可以从 `pg.schemas()` 返回的 Schema 对象继续调用 `tables()` 或 `table(name)`；路径来源及其与 Provider 精确解析的分工见[单对象导航](../docs/concepts/addp引擎体系图.md#单对象导航与路径来源)。

目录的路径缓存、当次授权复核和调用期限统一见[目录新鲜度与调用期限](../docs/concepts/addp引擎体系图.md#目录新鲜度与调用期限)；`engines.client(..., timeout=...)` 的目录方法预算，与下文 `pg.sql(..., timeout=...)` 的单次查询时限分别设置。目录失败按[错误映射与显式处理](../docs/concepts/addp引擎体系图.md#失败语义)判断，不将分页或可重试建议理解为 SDK 自动重试。

### 读取与空间转换

以下按用途选用；逐批处理、完整 DataFrame 与 GeoDataFrame 是不同用法，不要求连续运行全部示例。

```python
# 小样本读取返回 pandas.DataFrame
preview = table.head(100)

# 全量读取逐批消费 Arrow RecordBatch；此处仅显示批行数
for batch in table.scan(batch_size=65536):
    print(batch.num_rows)

# 确实需要单机完整 DataFrame 时显式声明预算；8GiB 仅为示例
frame = table.to_pandas(memory_limit="8GiB")

# 仅在已确认同一表的空间列和源 CRS 后运行
spatial_frame = table.to_geopandas(
    memory_limit="8GiB",
    geometry_column=geometry_column,
    crs=source_crs,
)
```

`scan()` 是算法读取全部数据的主路径；`to_pandas()` 消费同一条 `scan()`，检查目录摘要中的大小估算（如有）和实际 Arrow 解码字节，超限时抛出 `NotebookMemoryLimitError`，不返回部分 DataFrame。`memory_limit` 不是 Kernel 进程 RSS 的硬上限，后续 Pandas／GeoPandas 构造仍会使用内存。

PostgreSQL `to_geopandas()` 在上述边界内将受控扫描返回的 EWKB 列构造为 GeoDataFrame；当前检查列名存在并按传入的 `crs` 构造，不包含来源 CRS 查询、源 CRS 与传入值的一致性复核或坐标重投影步骤。调用方必须先核实几何列与源 CRS，不能因构造成功就认定坐标含义正确；列表摘要不替代字段／空间详情，分工统一见[列表摘要与详情事实](../docs/concepts/addp引擎体系图.md#列表摘要与详情事实)。生成流程的实时事实复核见[Notebook Copilot](../develop/CLAUDE.md#copilot-生成与插入)。

### 有界 SQL 与访问边界

```python
filtered = pg.sql(
    read_query,
    params=query_params,
    max_rows=1000,
    timeout=30,
)
```

原生 PostgreSQL 参数化只读 SQL 必须显式限制返回行数和整数秒超时；`query_params` 对应 SQL 的值参数，不通过字符串替换拼接查询。任意 SQL 的流式 `scan_sql()` 属于后续阶段，当前 `sql()` 固定返回有 `max_rows` 边界的 DataFrame。

该 SDK 只读取 Runtime 注入当前 Kernel process 的短期 Notebook Kernel Capability，不接受手工 Token，不读取 `ADDP_TOKEN`，也不返回 `connection_info`。在普通 Python process、已关闭或已过期的 Notebook 会话中调用时会 fail-closed。SDK 标准回归见[开发与验证](#开发与验证)，Owner、Runtime 与真实链路的覆盖分工见[Notebook 验证](../develop/CLAUDE.md#notebook-验证分工)；客户端已注册不等于真实读取已获权或验收通过。

## Tool 与 CLI

`addp_common/tools/manifest.json` 定义稳定 Tool 契约，完整开放规则见 [Tool 开放规范](../docs/spec/addp智能体Tool开放规范.md)。`ToolExecutor` 在每次 Tool 调用前使用当前 User Access Token 向 System 申请绑定 owner audience、稳定 Tool Scope、AgentRun 和 ToolCall 的短期 Delegated Access Token，随后只通过持有该委托令牌的 SDK Client 调用 owner API。安装后可供 Codex 等本地 Agent 使用：

```bash
export ADDP_BASE_URL=http://localhost:8000

addp auth login
# 无浏览器或跨设备环境
addp auth login --device
addp auth status
addp auth logout

addp tools list
addp tools get workflow.validate
addp tool call data.search --arguments '{"query":"城市","limit":10}'
# 外部 Agent 可显式传入稳定审计绑定
addp tool call workflow.validate --agent-run-id <run-id> --tool-call-id <call-id> --arguments '{...}'
```

成功响应的 stdout 是 Tool 结果紧凑 JSON；失败响应也是标准错误 JSON，并返回非零 exit code。

`workflow.run` 使用 Develop owner approval 的两阶段单一路线：首次输入 `workflow_engine_id + workflow_definition`，返回 `approval_required`；批准后再次调用时只输入 `approval_id + request_fingerprint`。SDK 不保存审批事实或完整 workflow payload，恢复调用由 Develop 从自己的审批记录读取原请求并一次性消费。

### 资源发现与结构事实

| 阅读内容 | 权威正文 |
| --- | --- |
| `resource.children.list` 的根／父目录范围、直接子资源，以及 discovery scope 与输入资源、执行目标的区别 | [目录发现](../docs/spec/addp智能体Tool开放规范.md#44-resourcechildrenlist) |
| `resource.facts.get` 的 Owner 返回数据项身份、Meta 结构事实与不读取原始行的边界 | [资源身份与结构事实](../docs/spec/addp智能体Tool开放规范.md#45-resourcefactsget) |
| `data.preview` 的明确样本读取用途，以及不得替代生成前 Schema 校验或在扫描事实缺失时兜底的要求 | [结构事实与样本读取分工](../docs/spec/addp智能体Tool开放规范.md#45-resourcefactsget) |
| 目录与数据项的 Owner、Permission 和委托 Tool Scope | [Tool 权限映射](../docs/spec/addp智能体Tool开放规范.md#34-当前-tool-集合) |

目录可见、结构确认、样本读取与后续执行的授权分别核对；导航和静态 SDK 映射不代表 Owner 实际允许样本读取或真实链路验收已通过。门禁覆盖、未覆盖项与结果认定见[开发与验证](#开发与验证)。

## 认证方式

认证只保留 OAuth/Bearer 主路径：

1. **服务间请求**：各模块使用独立 Confidential OAuth Client，通过 Client Credentials Grant 即时获取短期 Service Access Token；业务请求不得发送 `X-Internal-API-Key` 或 `X-Tenant-ID`。
2. **用户请求**：Web 使用 HttpOnly Refresh Token Cookie，CLI 使用 OS Keychain 保存轮换 Refresh Token。

CLI 登录只有 `addp auth login` 和 `addp auth login --device` 两种交互，两者都使用无 Client Secret 的公共客户端 `addp-cli`。不支持用户名密码直传、Client Secret、API Key 或手工粘贴 Token 登录。

CLI 最终目标支持主流桌面操作系统。当前受发布测试环境约束，正式支持和真实 OS Keychain 发布证据仅覆盖 macOS；Windows Credential Manager 与 Linux Secret Service 待各自建立同等级 E2E 后加入支持矩阵。Python 共享 SDK 的运行平台不受这一 CLI 发布证据边界限制。

CLI Browser Login 按 RFC 8252 在 `127.0.0.1` 绑定随机空闲端口，先向 System 创建五分钟有效的 Authorization Request，再以浏览器 URL 中唯一的 `request_id` 完成用户授权；完整 redirect URI 和 PKCE 只在 CLI 与 System 之间传输。CLI 提前退出或超时时使用内存中的 Request Secret 取消请求，并在授权与 Code 兑换阶段使用同一个完整 redirect URI。CLI 每次执行 Tool 前按 ADDP Base URL 获取跨进程锁，再使用 Keychain 中的 Refresh Token 换取短期 User Access Token，并原子保存轮换后的 Refresh Token；User Access Token 不持久化。ToolExecutor 再按调用即时换取不可刷新、默认 2 分钟的 Delegated Access Token，原始 User Access Token 不进入 owner Client。

授权页会在批准前显示当前 Platform 或 Tenant Context，并允许使用 Browser Context Switch 选择目标。OAuth Family 在批准后永久绑定该 Context；CLI 不提供事后切换命令，需要进入其他 Context 时先执行 `addp auth logout`，再重新登录并授权。`addp auth status` 会实际轮换 Refresh Token 并解析 System AuthContext，输出当前 Principal 与 Context 摘要，不以 Keychain 中是否存在值代替服务端会话检查。

## 开发与验证

源码开发在 `common-python/` 下执行 `uv sync --extra dev --extra inference-langchain` 准备本模块声明的依赖；测试从仓库根目录使用标准共享库入口：

```bash
make test-common-python
```

该入口运行共享库全量 pytest，覆盖当前 Manifest、SDK、ToolExecutor、CLI 等用例；不证明真实服务、macOS Keychain 产品认证或模型调用可用。Tool 与 Adapter 变更至少覆盖共享 Python 回归和 Agent 离线评测，授权、owner 与共享依赖扩散的门禁分工统一见[Tool 最低验证](../docs/spec/addp智能体Tool开放规范.md#八变更与验证)和[测试标准入口](../docs/spec/addp测试与验收规范.md#三标准入口)。

`make test-agent-eval` 已包含共享 Python 全量回归，重复执行不构成额外验收层级；有效结果须覆盖当前输入与环境。Agent 前端、离线受控响应及在线证据的区别见[评测门禁规范](../docs/spec/addp智能体评测规范.md#五统一门禁)，不能用离线通过代替真实路由、跨模块或真实厂商验收。

CLI 正式发布按 [T5 发布认证规范](../docs/spec/testing/T5-发布认证规范.md)准备真实 macOS Keychain 等前置条件，从仓库根目录运行唯一产品门禁：

```bash
make test-release RELEASE_SUITE=common-python-cli
```

门禁构建 wheel，在全新 venv 中安装依赖和 wheel，校验 `addp` entry point 与版本，然后使用真实 macOS Keychain 完成 Browser loopback + PKCE、Device Flow、AuthContext、跨进程刷新轮换、撤销和终端敏感信息 E2E。非 macOS 环境或缺少可用 macOS Keychain 后端时门禁失败，不降级到明文文件凭据库。

产品门禁的已安装工件、pipx 生命周期、Keychain E2E 及测试 OAuth 服务的详细断言与边界见[实施报告](common-python实施报告.md#发布门禁)。

GitHub Actions 的 `CLI product gate (macOS Keychain)` Job 使用同一入口，并归档通过 `twine check`、全新环境安装和产品 E2E 的同一个 wheel 及其 SHA-256；不得在门禁后重新构建另一个待发布 wheel。

版本发布预检由全量测试中的 `tests/test_version.py` 统一执行，校验运行时单一版本源、包元数据、命令版本和长期文档版本，不增加第二套版本脚本。发布工作流中的所有第三方 `uses:` 固定到不可变提交 SHA，并由固定版本的 zizmor 在现有 required Job 中扫描，禁止重新引入浮动 Action Tag。推送与包版本一致的 `v<version>` Tag 会重新运行 macOS CLI 产品门禁和 PostgreSQL 15 System IAM 门禁。两项均通过后，发布 Job 只下载同一次运行归档的 wheel，校验 SHA-256、包名和 `METADATA` 版本，使用 GitHub OIDC 为 wheel 生成 build provenance attestation，再创建 GitHub Release；发布阶段不检出源码、不重新构建。用户可使用 `gh attestation verify` 验证 wheel 来源。维护者本地复现也必须使用统一 `test-release` 入口；分发器调用的 owner 目标不作为第二个公共命令。

CLI 产品门禁不替代 System Fosite 和 PostgreSQL 事务验证；后者仍属 T2，不因参与发布流程成为 T5。正式发布还需独立运行 System IAM 标准门禁；运行前按[PostgreSQL 测试数据库与隔离要求](../scripts/infra/docs/PostgreSQL与测试库.md#postgresql-database-清单)核对允许的测试库、实际端口和连接条件：

```bash
ADDP_SYSTEM_POSTGRES_TEST_DSN='postgres://.../addp_iam_test?sslmode=disable' \
  make test-system-iam-postgres
```

以上是验证要求与入口，不代表已有通过证据。共享库回归、CLI 产品门禁、System IAM T2 和真实跨模块验收分别记录结果；未运行、失败或未覆盖项不计为通过。

### 可选同步 HTTP 追踪

`addp_common.httptrace` 是 Agent/Copilot 同步 HTTP 的唯一 ASGI、HTTPX 和有界 OTLP 导出内核；由同一 ModuleRegistration 身份启动，复用显式 ADDP Trace 部署、mTLS 和既有尾采样。应用日志仍由 `runtime_logging` 唯一 JSON 出口附当前关联 ID。默认关闭，不自动采集第三方模型、异步 execution、SQL 或全量 HTTP 指标。边界、预算及验收见[平台运行观测规范 6.5](../docs/spec/addp平台运行观测规范.md#65-分布式追踪与日志关联二期第一批)。验证沿 `make test-common-python`，Agent/Copilot 的直接消费者沿 `make test-agent-eval`、`make test-copilot`；真实 Go → Python → Go 与日志关联沿原 `make test-monitor-traces`，容量专项仍保留原三 Go 进程模型，不在本批执行。

## 平台对象存储区域

服务端需要平台文件时，在启动处安装并使用 `infra-minio` 可选依赖（仓库根执行 `pip install -e './common-python[infra-minio]'`），通过 `addp_common.infra.objectstore.bootstrap.open_object_area("develop")` 获得部署绑定的区域。默认逻辑区域映射到同名桶，`ADDP_INFRA_OBJECTSTORE_BINDINGS` 只填写 `standard`、`develop`、`inference` 的例外。MinIO 与 RustFS 复用 S3 接口，模型包使用独占私有桶。

轻量 `Area` 提供 put／stat／open／delete；绑定另外提供就绪探测。返回的流由调用者关闭，SDK 响应和连接释放留在适配器。`Ref.parse` 仅检查内部对象 URI 的语法；Tenant／Task／Session、允许区域和动作仍由 owner 校验，引用不授予访问权。服务端绑定不进入 Notebook Kernel；`addp_common.notebook` 的业务数据 Facade 继续通过 Develop 的会话授权与独立只读执行授权访问数据。

使用 `make test-common-python` 检查跨语言样例与轻量依赖，使用 `make test-develop-postgres` 检查真实 PG 和自有 MinIO 的双桶隔离、Go／Python 字节往返及保存失败；这些结果不代替真实 JupyterLab 的 HTTP 验收。
