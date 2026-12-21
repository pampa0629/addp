# ADDP 授权上下文规范

本文规定身份、业务批准、Grant 签发及消费时的授权裁决。接口字段以 Schema／Swagger 为准，数据库与事务实现由各 Owner 维护。

- **调用与执行**　[身份解析](#二唯一调用链) · [凭据与上下文](#三authcontext-语义契约) · [计算执行](#52-计算执行授权) · [Notebook 会话](#53-notebook-会话授权)
- **源数据办理**　[谁能批准与办理](authorization/目录责任与来源权限.md#551-事实与职责分开) · [受理、撤权与到期](authorization/目录责任与来源权限.md#553-责任变化与访问规则生命周期) · [直接签发与业务交接](authorization/直接授权与业务交接.md#555-直接授权业务批准与明确交接) · [当前授权与节点范围](authorization/直接授权与业务交接.md#556-直接批准与授权管理)
- **实际消费**　[元数据与内容](authorization/目录责任与来源权限.md#5511-元数据查看与数据读取) · [读取时裁决](authorization/读取裁决与查询绑定.md#554-逻辑资源目标与执行约束) · [数据项边界](authorization/数据项与组成授权.md#557-dataitem-授权的统一目标契约) · [上传](authorization/上传与任务产出初始授权.md#上传新数据初始使用权)与[任务产出](authorization/上传与任务产出初始授权.md#558-任务产出数据与初始使用权) · [检索续查](authorization/集合检索鉴权与续查.md#81-集合检索的候选鉴权与续查) · [已验范围](#九实施范围与验证)

## 一、目标

- System IAM 唯一维护 Principal、账号与外部身份、Tenant、Membership、组织、Permission、Role、Role Assignment、会话及令牌。OAuth Client 只代表客户端软件，不创建另一套用户或租户。
- 业务资源的 Grant、Policy 和最终访问判断归对应 owner；源数据规则唯一归 System 引擎访问控制领域，不等于 System IAM 接管所有业务 ACL。
- 业务模块通过[唯一调用链](#二唯一调用链)消费 AuthContext。

概念依据：[账号与权限体系](../concepts/addp账号与权限体系图.md)、[术语表](../concepts/addp术语表.md)。

## 二、唯一调用链

请求携带 Bearer → System 校验令牌及当前 IAM 事实 → 返回 AuthContext → 共享认证中间件注入上下文 → owner 校验功能、Scope、资源、条件与必要审批。

唯一解析接口为 `GET /api/v1/system/auth/context`；`GET /users/me` 只返回资料。客户端自报的 Principal、Tenant、Membership、Role 或 `user_type` 不作身份依据，空或零值 Tenant 不表示全租户。

授权工作区在令牌轮换期间暂停交互、隐藏结果并拦截旧提交。仅在 Principal、Context／Membership、授权版本、功能权限和引擎状态均未变时恢复组件内存草稿；登出或复核失败即清除。

## 三、AuthContext 语义契约

唯一版本为 `addp.auth_context/v1`。机器契约见 [JSON Schema](../../common/authorization/schemas/auth-context-v1.schema.json)，共享实现位于 `common/authorization` 与 `common-python/addp_common/auth.py`；本文不复制完整结构。

| 字段 | 含义与约束 |
| --- | --- |
| `schema_version` | 固定为 `addp.auth_context/v1`，不按客户端协商双 Schema |
| `principal` | `user` 或 `service_principal` 及稳定 ID，不返回账号资料 |
| `context` | `platform`／`tenant` 判别联合；Tenant 模式绑定唯一 Tenant Membership |
| `authentication` | 认证方法、AAL、认证时间与 step-up 有效期；正规部署的 Platform User 至少 AAL2。简化部署的第一方浏览器管理员以 AAL1 和实际 Role Assignment 投影 |
| `client` | Client、audience、Scope 模式与范围，不提高 Principal 权限 |
| `organization` | 当前 Tenant 的直接部门／项目组成员关系；Platform 为空 |
| `authorization` | 当前授权版本与有效 Role Assignment，包含 Permission、Scope、来源及有效期 |
| `token` | 类型、签发与到期时间；时间使用带时区 ISO 8601 |
| `delegation` | 仅委托令牌携带委托 Client、AgentRun、ToolCall，其余为 null |

IAM bigint ID 使用非零十进制字符串；对象拒绝未知字段，数组遵循 Schema 的稳定排序。Platform Context 只激活平台角色，不携带或隐式激活 Tenant 业务权限。

| 凭据 | 固定约束 |
| --- | --- |
| 第一方 Web | `addp-web`、`addp.api`、`unrestricted`、空 Scope |
| OAuth User | 真实 Client、`addp.api`、`restricted`、已批准 Scope |
| Browser Resource Access Ticket | 所属第一方 Browser Family 的当前身份；`addp-web`、唯一 owner audience、唯一 `resource:read`、无 delegation |
| Delegated Access Token | 回溯源 Access Token／Family；真实 Client、唯一 owner audience、当前 Tool 的精确 Scope；委托 Client 必须等于源 Client，不接受自报 |
| Service Access Token | 独立 Service Principal、显式 Platform 或单 Tenant Context、受限 Runtime 能力 |

## 四、身份和上下文校验

System 返回 AuthContext 前必须同时验证：Token Hash、期限及撤销状态、Token Family、Principal 类型与有效性、Context、Tenant／Membership、当前授权版本，以及 Client、audience、Scope、认证强度与委托绑定。任一失败均不返回部分上下文。

Role／Permission／组织授权关系变化在同一事务推进 Principal 授权版本，旧派生凭据失效。仍有效的 Refresh Token Family 只能在唯一轮换事务中复核当前身份后推进版本；User、凭据、Membership、Tenant 或 Family 失效时须同时撤销相关 Family，不得用版本推进恢复。

## 五、权限计算

有效访问是当前身份、Context、Tenant、audience、Scope、Role Permission、owner Grant／Policy、上下文条件、必要审批的交集，且不存在 Explicit Deny。

- 默认拒绝。支持显式 Deny 的 Owner 策略以 Deny 优先；源数据 Grant 按[来源并集](authorization/目录责任与来源权限.md#5511-元数据查看与数据读取)裁决。平台角色、连接凭据、管理员名称不产生数据读取权。跨租户聚合统计仍须独立 Statistics Permission。
- Grant 不批量写入 Token 或 AuthContext。部门父子默认不继承；项目组权限不传播到成员所在部门。
- 临时授权须有来源、期限和撤销事实；长期只读的显式期限模式见[办理规则](authorization/目录责任与来源权限.md#551-事实与职责分开)。
- Delegated Token 只进入 Tool Manifest 声明的 owner 路由，唯一 audience、Scope 精确集合和 Permission all-of 均匹配；额外 Scope 也拒绝。普通 User 的原有门禁与写操作审批不能被委托守卫放宽。
- Resource Ticket 只进入显式挂载 Guard 的 GET／HEAD 原生资源路由，从 `addp_resource_access_ticket` Cookie 读取；出现 Authorization Header 即拒绝。Guard 核验票据类型、owner、唯一 `resource:read` 和 Permission all-of，Handler 继续核验资源及 Assignment Scope。System 仅 AuthContext 解析入口接受该票据，其余管理 API 拒绝。

### 5.1 同步 BFF 授权

BFF 仅在当前同步调用栈转发已核验的 User Bearer。下游 Owner 重新认证并裁决；Token 不进入缓存、日志、持久化或后台任务。BFF 的机器身份仅可读取明示的最小投影。

上传链以 ad-hoc execution 持久化原上传者和实际写入，无需任务定义。本人的状态查询为只读，无需全局 Meta 浏览权；跨服务限定识别与签发见[上传新数据初始使用权](authorization/上传与任务产出初始授权.md#上传新数据初始使用权)。

Monitor 任务诊断使用 Owner 的当前读取权限。平台日志正文另需 Platform Context 与 `platform.module_log.read`，与租户任务及操作审计分开。[System 模块说明](../../system/CLAUDE.md) · [Monitor 模块说明](../../monitor/CLAUDE.md)。

### 5.2 计算执行授权

同步调用、后台执行及交互会话各有独立入口。后台消费按下列共用绑定及对应专用目的核验。[内部任务](#521-内部任务执行授权) · [Manager 剖析](#522-manager-剖析执行授权) · [模型快显](#523-精确组成模型快显执行授权) · [Develop 受控文件](authorization/Develop工作流读写授权.md#524-develop-geopackage-工作流的精确读写) · [Transfer 单对象导入](#525-transfer-单对象导入执行授权)。

| 环节 | 裁决 |
| --- | --- |
| 签发 | 入口检查功能权限及逐引擎非空效果（`read / write / ddl / external_effect`）。System 将 EA 绑定唯一 execution、Tenant、audience、范围和期限。EA 不另设 Token。用户来源 `user` 固定 Principal、Membership、授权版本，Notebook 派生执行另绑 Session 授权。互斥的 `service_definition` 固定 owner、签发服务和含数据源绑定的不可变 definition version/hash，仅准 `addp-service` 为本 Tenant 已发布查询服务签发只读范围。禁止按名重绑或跨引擎组合效果。 |
| 发起与领取 | 交互、异步执行固定真实发起人。定时任务由同 Tenant 当前 User 在创建、更新或显式重授权时绑定定义，执行前复核资格与版本，不保存或代传 User Token。子执行核验父子 execution、Tenant、主体、Membership、授权版本及来源链。静态范围仅在 pending 签发，每个 audience＋execution 唯一；动态范围绑定真实 running attempt／lease，每个 attempt 唯一。 |
| 消费 | 仅匹配 audience 的当前 Runtime Service Principal 可消费。逐次复核 Tenant、来源、期限、引擎效果及适用的当前租约，新 attempt 重新签发。Runtime 不继承用户 Role 或通用引擎明文读取权。DuckDB 只凭当次消费取得精确 Engine Access；Orchestrator 只编排。 |
| 结果 | Develop 对轮询、日志、下载、导出按原 execution 独立验权，限当前 User 本人匹配原 Tenant、Principal、Membership 和授权版本。缺来源拒读，不自动分享；旧 EA 期限不作为历史结果 TTL。除 `develop.task.read` 外，query／workflow 要求 `develop.data_read.execute`，script 要求 `develop.notebook.read`。TaskProvider 只向固定 Orchestrator 返回可信父子链的安全状态与稳定 outputs，排除配置、原始结果和授权引用。 |

写入业务引擎后形成的独立 DataItem 按[任务产出数据与初始使用权](authorization/上传与任务产出初始授权.md#558-任务产出数据与初始使用权)办理。执行协议见[登录认证统一要求](addp登录认证的统一要求.md)和[任务体系规范](addp任务体系规范.md)。

#### 本人当前角色自查

`GET /api/v1/system/auth/subject-roles` 只供当前 Tenant 的第一方登录 User 自查。无请求正文、主体、Tenant、角色或筛选参数。返回有效 Role Key 的并集，含无功能 Permission 的业务角色。AuthContext v1 仍只投影功能权限；Platform、服务、委托、资源票据和应用凭据均不可调用。

响应为 `{tenant_id, actor_principal_id, tenant_membership_id, authorization_version, role_keys, observed_at, expires_at}`，ID 为十进制字符串，角色键去重排序，可为空。System 在身份锁内按数据库时间核对当前身份与授权版本；截止取 Token、Family、Membership 和所含角色期限的最早值。响应 `Cache-Control: no-store`，Owner 当次用当前 User Bearer 核验，不持久化或改用服务身份。

#### 执行发起人的当前角色核验

`POST /api/v1/system/execution-authorizations/{id}/subject-roles` 仅供当前 Tenant 的 `addp-develop`、`addp-transfer` 以 `system.execution_authorization.execute` 核对本模块 running 执行的发起人。只接收 execution UUID、正整数 attempt 和 lease token。DuckDB audience 由 Develop 核验，Runtime 不取得角色。

System 锁定当前身份和执行，核对已封存、有效的 user 来源授权及统一执行表中的 Owner、授权 ID、Tenant、发起人、Membership、授权版本、attempt 和 lease。排除 Notebook、内部任务及旧 attempt。有 Orchestrator 父执行时，还须验证同租户、同主体来源的 running 父链。角色按当前 Tenant 有效分配取并集，含无功能 Permission 的角色，不按优先级取舍。

返回授权、执行、attempt、Owner、主体引用及去重排序的 `role_keys`（可为空）、`observed_at`、`expires_at`。截止取 EA、租约及所含角色期限的最早值，写审计后重核墙钟。客户端拒绝畸形、重定向和隐式重试。观察只供当次脱敏选择，四个出口分验；源读、原值及执行效果独立核权。

### 5.2.1 内部任务执行授权

`internal_task` 与 Engine Access Scope 互斥，空 accesses 不是许可。当前仅允许 Tenant User 为 Ontology `semantic_projection` 签发，绑定 resource、revision、digest、generation，并核验发布 Permission 和真实 pending execution。仅 `addp-ontology` 可按同一 running attempt／lease 消费；不接受 Notebook、服务定义或 Orchestrator 派生，不返回 Infra 凭据，也不代表投影 ready。Ontology 仍负责业务资源与激活校验。

### 5.2.2 Manager 剖析执行授权

普通第一方／OAuth API User 的单引擎手工剖析要求 `manager.data_profile.execute`、`manager.data_item.read` 和全部源规则。System 从真实 pending 执行取得完整持久配置与 Provider ReadSet，冻结为 `source_read_scope`。`common/execution.NewManagerProfileReadScope` 对至多 512 KiB 的原始 JSON 仅规范键序与空白，保留精确数值。

签发 `auth/execution-authorizations/manager-profiles` 只接收 execution 与有限 TTL。仅 `addp-manager` 可通过 `execution-authorizations/{id}/manager-profile-accesses` 按同一 execution、attempt、lease、配置和 ReadSet 消费；重核 IAM、Grant 和期限后仅返回当次观察时刻。通用引擎入口、Notebook、服务定义和父执行均不能替代。客户端不重放或跟随重定向。

Manager 按同一计划执行并施加 Security；读取历史结果须复核生成时冻结的真实来源，缺失即拒绝。见[剖析授权切换边界](../../manager/docs/数据剖析规范.md#当前授权切换边界)、[System Swagger](../../system/backend/docs/swagger.yaml)和[IAM 数据模型规范](../../system/docs/IAM数据模型与迁移规范.md)。

### 5.2.3 精确组成模型快显执行授权

普通 User 生成受管快显须同时具有 `manager.derived_artifact.create`、`manager.data_item.read` 及整项组成的当前源授权。Manager 先保存真实人类 ActorOrigin；绑定执行授权（EA）时不改写身份，也不从任务创建者、Orchestrator 父执行或服务定义补造来源。

**源与组成。** FTP／NFS／MinIO 按[精确组成契约](authorization/数据项与组成授权.md#557-dataitem-授权的统一目标契约)逐文件读取；NFS 仅打开已核验普通文件，MinIO 只批准主对象。

| 来源 | 实际授权与读取边界 |
| --- | --- |
| IFC、3DS、DAE | IFC 只含主项；3DS／DAE 从主项声明识别依赖，不枚举前缀或以贴图内容发现组成。DAE basic 完整 XML 上限 64 MiB，仅认领明确 PNG／JPEG。桶根、完整 refs 或前缀扫描均须证明同一精确清单。 |
| OBJ、STL | OBJ 闭包限主项、同目录 MTL 与声明贴图；basic 的 `format_info.obj.composition_complete/material_libraries` 与 deep `scan_complete` 独立。Manager 缓冲、重核、暂存同一获权 OBJ／MTL，缺件、空图、嵌套 MTL、链接、超限或闭包变化均拒读新依赖、上传及转换。STL 只认经 basic 有界证明的唯一必需主文件。[OBJ 组成规则](builtin-formats/三维模型与场景.md#obj-精确组成授权) · [attributes 规范](addp元数据attributes规范.md) |
| 自包含 GLB | 直接预览和原件下载共用严格 GLB 2.0 验证过的同一份字节，不创建转换任务或 EA。basic 只登记唯一必需的主 model ref 及 `format_info.glb.composition_complete=true`。总量 ≤64 MiB、JSON ≤16 MiB；外部／data URI、扩展和不完整内容均拒绝。交付前复核源权限，Range 只切分已验证字节；组成完整不证明可渲染。[GLB 组成证明](builtin-formats/三维模型与场景.md#自包含-glb-的精确组成证明) |

**冻结。** pending 可领取前，Manager 用同一 SQL 快照冻结 `model3d-glb-file-config/v1` 的 source／result／options、转换字段、config_version、owner_task、source_engine_version 与 source_composition。`common/execution.ManagerModel3DReadScope` 绑定 `config_digest`、`owner_task_id`、`owner_task_version`、`engine_version`、`file_composition`；ID／版本使用规范十进制字符串。原始 JSON ≤512 KiB，仅规范键序和空白，拒绝重复键、浮点往返及摘要自引用。实际文件大小不写回冻结边界。

- 当前 User 向 `POST auth/execution-authorizations/manager-model3d-glb` 提交原 execution UUID 与最长 3600 秒 TTL。System 独立核对真实 pending、任务与版本、配置、Meta 组成和当前源规则。未知结果只允许同一同步栈、同一 Bearer 在总计一分钟内显式核清原 UUID 一次；保留原 EA 与期限。明确拒绝不重试，仍未知只关闭自己未绑定的 pending。
- 当前 Tenant 的 `addp-manager` 使用 `POST execution-authorizations/{id}/manager-model3d-glb-accesses`，提交原 execution、attempt、lease token 与完整 scope。System 重核来源、权限、Grant、期限、配置、组成及 Engine 聚合版本，只返回 `observed_at` 和当次同 ID 同版本的引擎。连接限当次 Facts／Open；不得缓存许可、另取连接、跟随重定向或自动重放 POST。依赖不可用、响应畸形或核验失败时不开源。
- Manager 在每次源 I/O、转换返回及发布前复核同一冻结计划。Infra 输入和结果由本 execution 独占，Model3D 不取得 Business 凭据；成功、失败、取消及租约失效均清理临时输入。配置、签发绑定、可领取发布与最终切换各由 Owner 事务保证，不跨模块持锁；发布失败保留原有效结果。组成授权不保证对象历史版本或多对象一致快照。

**已完成成果与原件。** 受管快显用当前普通 User 与 `expected_source` 同次核对生成时组成和 Engine 版本。原任务可已删除；无冻结边界须重生成，旧 EA、Resource Ticket 或对新边界的许可均不能放行旧成果。原件在 `storage-stream`、`storage-assets`、`downloads/file` 另核入口读取／下载权，每次 Facts／Open 前复核并使用同版请求级连接。URL／capability 仅投影事实。

**实测范围。** FTP／NFS／MinIO 的 IFC／3DS／DAE 单体 GLB 生成已有固定样例；MinIO DAE 的本机与独立三来源 Hosted 分别留证。OBJ 双 MTL、子目录同名贴图及 STL 扩展按各自实际运行记录认定。格式探针、模块门禁、后续授权页面 T3 与固定 Hosted 源码分别计入对应范围。[验收证据索引](testing/验收证据索引.md)

### 5.2.4 Develop GeoPackage 工作流的精确读写

<a id="intent封存与领取"></a>
<a id="发布恢复与成果回执"></a>
<a id="执行期限与源读取"></a>
<a id="用户与编排身份"></a>
<a id="逐目标新建授权与单次保存批准"></a>

[读写范围与授权规则](authorization/Develop工作流读写授权.md#524-develop-geopackage-工作流的精确读写) · [用户与编排身份](authorization/Develop工作流读写授权.md#用户与编排身份) · [Intent、封存与领取](authorization/Develop工作流读写授权.md#intent封存与领取) · [逐目标新建授权与单次保存批准](authorization/Develop工作流读写授权.md#逐目标新建授权与单次保存批准) · [执行期限与源读取](authorization/Develop工作流读写授权.md#执行期限与源读取) · [发布、恢复与成果回执](authorization/Develop工作流读写授权.md#发布恢复与成果回执)

### 5.2.5 Transfer 单对象导入执行授权

仅限第一方／OAuth API User 手动启动的 bounded／snapshot 导入：RustFS 单个 Parquet DataItem → PostgreSQL 原生表。任务定义不授予读取权，每次启动独立核验；禁用定时、自动执行、父执行派生及服务来源，不接受桶、目录或其他格式。

- **冻结与签发。** `POST /auth/execution-authorizations/transfer-objects` 只收 execution UUID／有效期。System 读真实 pending 配置，核对当前 Meta single 边界与源 Grant，在唯一 `source_read_scope` 保存 `config_digest`、`object_source={engine_version,binding}` 和 `target_engine_id`。分绑源 read、目标 write；要求当前 `transfer.task.execute`、`manager.data_item.read`、`develop.data_write.execute`，不新增授权。未签发不可领取，绑定后仅一次 attempt。
- **消费与读取。** `POST /execution-authorizations/{id}/transfer-object-accesses` 限固定 addp-transfer Tenant Service 匹配 execution／attempt／lease 和冻结范围，通用 engine-accesses 不接收此 EA。复核发起人、当前权限、源 Grant／引擎版本、目标 PostgreSQL 状态及配置，只返回精确源连接。Worker 以 locator 的 item_id 核对 Meta 引擎、路径、指纹、single 和 Parquet 事实，在 Open／Describe 及每批前重核。收权后终止并按目标事务退出。对象历史版本与跨对象一致性不在保证范围；前端、数据库拒绝用例及真实导入分别验收。

单对象实际打开后，读取会话才提供完整 ReadSet；冻结实际连接返回的源 Engine 版本与目标首次新建提交事实。仅上述 RustFS → PG 新建表可按[成果初始授权](authorization/上传与任务产出初始授权.md#558-任务产出数据与初始使用权)办理。System 在签发时独立复核当前身份、功能权限、源 Grant、版本、Meta 边界和目标历史，沿原规则计算期限。旧执行不回填证据，原拒绝不重开；已有成果走显式精确授权，自动签发另以新建成果验收。

### 5.3 Notebook 会话授权

Notebook Session Authorization 是独立的短期用户派生事实，不是 Delegated Token。Develop 在 Session 创建的同步栈用当前 User Bearer 请求签发，随后丢弃 Bearer；授权绑定 Session、Task、Tenant、Principal、Membership、Token Family、授权版本、固定 `develop` audience、操作和期限，不保存连接或 Engine 白名单。

会话要求 `develop.task.read`、`develop.notebook.update`。纯 Python 计算与保存无需源 Grant。PG 导航按原用户当前 `metadata_read` 或 `read` 和 Meta 正式身份筛选后分页，只返回可见项及必要父节点。其他引擎沿用引擎管理读取资格与原内容执行校验；两类发现资格均无时返回空列表。PG 管理权不授予业务数据发现或读取权。

每次实际打开 `head()`、`scan()`、`sql()` 时，Provider 绑定真实表及完整 ReadSet；System 据会话派生授权核验原主体、引擎版本、Meta 身份、`develop.task.execute`、`develop.data_read.execute` 和所有来源的当前 `read`。直接指定表或 JOIN 均不可绕过。已获准的读取可在既定期限内交付各批次；撤销表 Grant 后，下次打开即重新裁决，即使复用 Kernel／表对象。关闭、取消、超时及 Security 仍生效。Notebook Copilot 仅使用 PG 字段声明生成代码；批量 script 另走排队执行契约。

仅 `addp-develop` Runtime 可凭自身 Service Token 消费：目录操作当次核验；数据查询／扫描须为新 execution 派生单引擎 read 授权，保留 Session 来源。Session 到期不刷新；同 Family 正常 Token 轮换不影响 Session，但撤销、重用、身份／授权版本变化或显式关闭必须阻断消费并联动撤销有效派生授权。长扫描在短租约边界重核，失效关闭 Cursor；Develop 重启丢失本地 Session 后拒绝访问。authorization ID 只是引用，不是 Bearer。

### 5.4 Owner Resource Grant 与 Asset 履约

业务 owner 使用结构化 ResourceAccessRule 保存资源、主体、Permission、Allow／Deny、期限、来源与撤销；最终判断归 owner，不在 IAM、Catalog 或 Asset 建立全平台 ACL。源数据的特殊 owner 分工见 5.5。

Asset 只负责申请、审批、期限及跨 owner 履约：`pending → effective → revocation_pending → revoked`。只有 owner 幂等写入 Grant 后才能标记 effective；撤销／过期经 owner 确认后才标记 revoked。未知结果保持待核清，用原来源编号恢复，不回退软授权或专属凭据。

Data Application 的 Grant 只允许打开应用配置，内部组件查询仍由 Service 独立校验；未接入履约的资产类型不能标记 effective。Portal 仅是消费 BFF，不复制 Grant、Token 或运行配置。

### 5.5 目录责任、业务授权决定与源数据授权

System 统一签发直接批准和 Catalog 业务批准的源数据 Grant，并在读取时裁决。精确数据项与持续节点共用以下身份、复核和撤权规则。

<a id="81-集合检索的候选鉴权与续查"></a>

**检索消费**　[集合检索的候选鉴权与续查](authorization/集合检索鉴权与续查.md#81-集合检索的候选鉴权与续查)

<a id="551-事实与职责分开"></a>
<a id="5511-元数据查看与数据读取"></a>
<a id="552-接入阶段与-catalog-独立性"></a>
<a id="553-责任变化与访问规则生命周期"></a>

**目录责任与来源权限**　[5.5.1 事实与职责分开](authorization/目录责任与来源权限.md#551-事实与职责分开) · [5.5.1.1 元数据查看与数据读取](authorization/目录责任与来源权限.md#5511-元数据查看与数据读取) · [5.5.2 接入阶段与 Catalog 独立性](authorization/目录责任与来源权限.md#552-接入阶段与-catalog-独立性) · [5.5.3 责任变化与访问规则生命周期](authorization/目录责任与来源权限.md#553-责任变化与访问规则生命周期)

<a id="554-逻辑资源目标与执行约束"></a>
<a id="develop-原生查询的来源授权与执行绑定"></a>

**读取裁决与查询绑定**　[5.5.4 逻辑资源目标与执行约束](authorization/读取裁决与查询绑定.md#554-逻辑资源目标与执行约束) · [Develop 原生查询的来源授权与执行绑定](authorization/读取裁决与查询绑定.md#develop-原生查询的来源授权与执行绑定)

<a id="555-直接授权业务批准与明确交接"></a>
<a id="556-直接批准与授权管理"></a>

**直接授权与业务交接**　[5.5.5 直接授权、业务批准与明确交接](authorization/直接授权与业务交接.md#555-直接授权业务批准与明确交接) · [5.5.6 直接批准与授权管理](authorization/直接授权与业务交接.md#556-直接批准与授权管理)

<a id="557-dataitem-授权的统一目标契约"></a>
<a id="meta-集中采集权限与范围已确认"></a>
<a id="文件组成的消费与交付"></a>

**数据项与组成授权**　[5.5.7 DataItem 授权的统一目标契约](authorization/数据项与组成授权.md#557-dataitem-授权的统一目标契约) · [文件组成的消费与交付](authorization/数据项与组成授权.md#文件组成的消费与交付) · [Meta 集中采集权限与范围（已确认）](authorization/数据项与组成授权.md#meta-集中采集权限与范围已确认)

<a id="558-任务产出数据与初始使用权"></a>
<a id="上传新数据初始使用权"></a>
<a id="接收人与初始期限"></a>
<a id="生产者与办理单元"></a>
<a id="续办终态与限定补扫"></a>
<a id="首次新建与真实提交"></a>

**上传与任务产出初始授权**　[上传新数据初始使用权](authorization/上传与任务产出初始授权.md#上传新数据初始使用权) · [5.5.8 任务产出数据与初始使用权](authorization/上传与任务产出初始授权.md#558-任务产出数据与初始使用权) · [生产者与办理单元](authorization/上传与任务产出初始授权.md#生产者与办理单元) · [接收人与初始期限](authorization/上传与任务产出初始授权.md#接收人与初始期限) · [首次新建与真实提交](authorization/上传与任务产出初始授权.md#首次新建与真实提交) · [续办、终态与限定补扫](authorization/上传与任务产出初始授权.md#续办终态与限定补扫)

### 5.6 关系表写入授权

System 负责裁决同租户的表写入授权。资源范围、建表人维护权、自批条件和各执行入口的复核要求见[关系表写入授权](authorization/关系表写入授权.md)。该节为已确认的目标契约，实际支持以各入口接线和验收为准。

## 六、共享中间件

Go `common/middleware/auth` 与 Python `common-python/addp_common/auth.py` 实现[唯一调用链](#二唯一调用链)，注入不可变上下文及权限 helper。当前不跨请求缓存 Token／Ticket AuthContext；缓存须先证明版本和失效契约。

## 七、OAuth 与 Refresh Token 要求

CLI 有浏览器时使用 Authorization Code＋PKCE，否则使用 Device Authorization Flow；公共客户端无内置 Secret。Refresh Token 只保存 Hash、每次轮换，重用撤销 Family；CLI 将其保存在 OS Keychain，Access Token 短期。协议细节归 [OAuth 授权规范](<addp OAuth授权规范.md>)。

内部模块通过 Fosite Client Credentials 获取 Service Token：独立 Confidential Client 一对一绑定 Service Principal，Secret 保存 BCrypt Hash。Tenant 请求只能从有效 Membership 选择 Context；Platform 请求显式声明 `context_type=platform`，使用专用 Platform Service Role，不能借用平台三员。二者互斥，Token 最长 5 分钟、无 Refresh Token，认证方法为 `service_secret`、AAL 为 `not_applicable`。

Service Token 仅进入显式机器契约，不因持有同名 Permission 就可访问平台 User 管理 API；需要平台事实时使用最小投影并校验服务、Context 与精确 Permission。API Consumer Credential 属于数据面，不生成 AuthContext，不能访问控制面或复用为 OAuth Client。请求只携带规定的凭据，不混用 Bearer、`X-Internal-API-Key`、`X-Tenant-ID` 等平行认证。

## 八、禁止事项

- 模块自行解析 JWT、使用 `/users/me` 验证 Token，或恢复 `user_type` 与 Role Assignment 双轨。
- 信任客户端自报主体／Tenant，利用空 Tenant、平台角色、Scope、API Key 或连接凭据绕过资源授权。
- CLI／Agent／owner 保存 `JWT_SECRET`，外部 Agent 持模块 Client Secret，Worker 持久化或代传 User Token。
- Gateway 代替 owner 最终裁决；以一次入口检查、缓存 Allow、前端隐藏或宽权限源连接替代真实执行控制。
- 用 Service Token、Resource Ticket、Delegated Token、Execution Authorization 或 Notebook Session Authorization 互相冒用。
- 把业务确认、受理、签发历史、规则覆盖或管理委托显示成最终数据可读；不允许原生与 DataItem 授权双轨。

Meta 既有 `resource.children.list`／`resource.ancestors.get` 工具的委托凭据，仅可转交 System 固定元数据可见性核验入口。委托必须绑定原用户、唯一 `meta` audience、恰好一个原工具 Scope 及原 Client／AgentRun／ToolCall，当前功能与 DataItem 规则仍须成立；该入口不授予内容、扫描或其他 System 操作权限。

## 九、实施范围与验证

| 范围 | 规范与实施边界 |
| --- | --- |
| AuthContext | 唯一 v1 Schema；破坏性变化同步 Schema、Go／Python 类型、System 投影及所有消费者，不按客户端保留旧版本 |
| 源数据授权 | 实测限 PG schema 普通表的直接／业务批准、三类来源、退出组织、Manager 读与收权；FTP IFC／3DS 固定 profile 有生成、读取、组成变化、历史 Deny、撤权与失败清理。其他引擎、格式、消费者各自闭环。 |
| Meta 基础识别 | 清单组合识别不代表所有格式已支持必要结构读取；身份、完整性与边界契约须逐格式验证 |
| Meta 集中采集 | [现行采集规则](authorization/数据项与组成授权.md#meta-集中采集权限与范围已确认)。新规则 T1、定向 PG T2 和固定 `152392de2` 的 PG basic 功能 T4 覆盖手动重复、配置更新、自身定时、在途取消和失败清理。basic／deep 权限统一及注册初始管理范围仍须独立核实；精确项、节点刷新按各版本认定。[功能闭环与负载缺口](testing/evidence/数据保护与执行血缘历史证据.md#pg-后续功能闭环与完整负载缺口2026-11-12-归档复核) |
| 节点范围与源 Deny 退役 | 节点主路径、最小子节点分页、退役迁移及本地 PG T2 已落地。PG／NFS／MinIO 混选保持精确项与持续节点两种目标。NFS 范围刷新有通过记录，PG 切片不证明完整套件通过；旧 Deny 用例仅适用历史版本。[分版本证据](testing/evidence/数据保护与执行血缘历史证据.md#manager-授权范围刷新--nfs-通过与-pg-前置失败2026-11-04) |
| PG 元数据查看授权 | System PG T2 核动作包含、来源与按动作撤销；Meta／System T1、PG T2、共享授权门禁核委托、投影及 `meta.lineage.read` 的先过滤再遍历／计数／截断。隐藏项 404，样本、统计值、注释与表达式不进结构，用户服务血缘仍拒绝。固定 `152392de2` 的 T4 覆盖直接及 Catalog 动作、撤销／到期、禁止升级和 PG item／field 血缘。其他出口及版本独立认定。[元数据查看与数据读取](authorization/目录责任与来源权限.md#5511-元数据查看与数据读取) |
| 跨引擎精确项元数据与血缘 | 已接入持久身份、System 元数据许可和 Meta 过滤，隐藏关系仅提示过滤，节点及 Catalog 范围未扩。证据含 Go T1、Meta／System PG T2、授权事实与 Swagger、共享前端 333 项、System 单元 158 项、授权页固定快照 94 项与构建。该批未重启；迁移部署、跨服务 T4 和逐引擎内容读取待验。 |
| 产出数据初始使用权 | [PG Transfer 初始 Grant 的实测范围](authorization/上传与任务产出初始授权.md#558-任务产出数据与初始使用权)覆盖首次新建、独立可读、撤权及清理。其他生产者和成果布局分别验收。 |
| multi／whole 授权 | 合法组成、范围内增长和越界拒绝的契约已确定；基础组合识别与 single 精确文件组成的通过结果不能代替 multi／whole 授权及实际 I/O 的端到端验收 |
| 列／行授权 | 保留同一 DataItem 上的扩展方向，具体规则和执行接入尚未确定 |

上述通过范围对应的固定源码、运行与限制统一见[验收证据索引](testing/验收证据索引.md)。历史通过不表示当前共享工作区或未验证入口已通过，性能采样也不扩大功能验收范围。

各切片共验可信身份、Tenant 隔离、默认拒绝、来源并集、撤销／到期、幂等并发、未知恢复与实际读取一致。DataItem 另验 basic／deep 身份、缺组成和越界拒绝、whole 合法增长、精确项不扩新项、节点直属／递归与未来覆盖、Meta 无旁路、无 Catalog 时直接批准。

验证遵循[测试与验收规范](addp测试与验收规范.md)：工作区使用 `make test-changed`，明确 owner 使用 `make test-module MODULE=<模块>`；共享契约专项使用 `make test-authorization`。文档修改按标准影响选择运行对应门禁；确定性测试不代替真实跨模块验收，跳过、失败及未运行分别说明。

实现入口：[System IAM 数据模型](../../system/docs/IAM数据模型与迁移规范.md) · [System Swagger](../../system/backend/docs/swagger.yaml) · [企业资源目录实现规范](addp企业资源目录实现规范.md) · [Manager 模块说明](../../manager/CLAUDE.md)。
