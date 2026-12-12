# ADDP 授权上下文规范

本文规定身份、业务批准、Grant 签发及消费时的授权裁决。接口字段以 Schema／Swagger 为准，数据库与事务实现由各 Owner 维护。

- **调用与执行**　[身份解析](#二唯一调用链) · [凭据与上下文](#三authcontext-语义契约) · [计算执行](#52-计算执行授权) · [Notebook 会话](#53-notebook-会话授权)
- **源数据办理**　[谁能批准与办理](#551-事实与职责分开) · [受理、撤权与到期](#553-责任变化与访问规则生命周期) · [直接签发与业务交接](#555-直接授权业务批准与明确交接) · [当前授权与节点范围](#556-直接批准与授权管理)
- **实际消费**　[元数据与内容](#5511-元数据查看与数据读取) · [读取时裁决](#554-逻辑资源目标与执行约束) · [数据项边界](#557-dataitem-授权的统一目标契约) · [上传](#上传新数据初始使用权)与[任务产出](#558-任务产出数据与初始使用权) · [检索续查](#81-集合检索的候选鉴权与续查) · [已验范围](#九实施范围与验证)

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

- 默认拒绝。支持显式 Deny 的 Owner 策略以 Deny 优先；源数据 Grant 按[来源并集](#5511-元数据查看与数据读取)裁决。平台角色、连接凭据、管理员名称不产生数据读取权。跨租户聚合统计仍须独立 Statistics Permission。
- Grant 不批量写入 Token 或 AuthContext。部门父子默认不继承；项目组权限不传播到成员所在部门。
- 临时授权须有来源、期限和撤销事实；长期只读的显式期限模式见[办理规则](#551-事实与职责分开)。
- Delegated Token 只进入 Tool Manifest 声明的 owner 路由，唯一 audience、Scope 精确集合和 Permission all-of 均匹配；额外 Scope 也拒绝。普通 User 的原有门禁与写操作审批不能被委托守卫放宽。
- Resource Ticket 只进入显式挂载 Guard 的 GET／HEAD 原生资源路由，从 `addp_resource_access_ticket` Cookie 读取；出现 Authorization Header 即拒绝。Guard 核验票据类型、owner、唯一 `resource:read` 和 Permission all-of，Handler 继续核验资源及 Assignment Scope。System 仅 AuthContext 解析入口接受该票据，其余管理 API 拒绝。

### 5.1 同步 BFF 授权

BFF 仅在当前同步调用栈转发已核验的 User Bearer。下游 Owner 重新认证并裁决；Token 不进入缓存、日志、持久化或后台任务。BFF 的机器身份仅可读取明示的最小投影。

上传链以 ad-hoc execution 持久化原上传者和实际写入，无需任务定义。本人的状态查询为只读，无需全局 Meta 浏览权；跨服务限定识别与签发见[上传新数据初始使用权](#上传新数据初始使用权)。

Monitor 任务诊断使用 Owner 的当前读取权限。平台日志正文另需 Platform Context 与 `platform.module_log.read`，与租户任务及操作审计分开。[System 模块说明](../../system/CLAUDE.md) · [Monitor 模块说明](../../monitor/CLAUDE.md)。

### 5.2 计算执行授权

同步调用、后台执行及交互会话各有独立入口。后台消费按下列共用绑定及对应专用目的核验。[内部任务](#521-内部任务执行授权) · [Manager 剖析](#522-manager-剖析执行授权) · [模型快显](#523-精确组成模型快显执行授权) · [Develop 受控文件](#524-develop-geopackage-工作流的精确读写) · [Transfer 单对象导入](#525-transfer-单对象导入执行授权)。

| 环节 | 裁决 |
| --- | --- |
| 签发 | 入口检查功能权限及逐引擎非空效果（`read / write / ddl / external_effect`）。System 将 EA 绑定唯一 execution、Tenant、audience、范围和期限。EA 不另设 Token。用户来源 `user` 固定 Principal、Membership、授权版本，Notebook 派生执行另绑 Session 授权。互斥的 `service_definition` 固定 owner、签发服务和含数据源绑定的不可变 definition version/hash，仅准 `addp-service` 为本 Tenant 已发布查询服务签发只读范围。禁止按名重绑或跨引擎组合效果。 |
| 发起与领取 | 交互、异步执行固定真实发起人。定时任务由同 Tenant 当前 User 在创建、更新或显式重授权时绑定定义，执行前复核资格与版本，不保存或代传 User Token。子执行核验父子 execution、Tenant、主体、Membership、授权版本及来源链。静态范围仅在 pending 签发，每个 audience＋execution 唯一；动态范围绑定真实 running attempt／lease，每个 attempt 唯一。 |
| 消费 | 仅匹配 audience 的当前 Runtime Service Principal 可消费。逐次复核 Tenant、来源、期限、引擎效果及适用的当前租约，新 attempt 重新签发。Runtime 不继承用户 Role 或通用引擎明文读取权。DuckDB 只凭当次消费取得精确 Engine Access；Orchestrator 只编排。 |
| 结果 | Develop 对轮询、日志、下载、导出按原 execution 独立验权，限当前 User 本人匹配原 Tenant、Principal、Membership 和授权版本。缺来源拒读，不自动分享；旧 EA 期限不作为历史结果 TTL。除 `develop.task.read` 外，query／workflow 要求 `develop.data_read.execute`，script 要求 `develop.notebook.read`。TaskProvider 只向固定 Orchestrator 返回可信父子链的安全状态与稳定 outputs，排除配置、原始结果和授权引用。 |

写入业务引擎后形成的独立 DataItem 按[任务产出数据与初始使用权](#558-任务产出数据与初始使用权)办理。执行协议见[登录认证统一要求](addp登录认证的统一要求.md)和[任务体系规范](addp任务体系规范.md)。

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

**源与组成。** FTP／NFS／MinIO 按[精确组成契约](#557-dataitem-授权的统一目标契约)逐文件读取；NFS 仅打开已核验普通文件，MinIO 只批准主对象。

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

同一受控执行支持 NFS GeoPackage 与自包含 NFS TIFF 混合读取。手工根 DAG 也可以一份或两份不同的自包含 NFS TIFF 为全部外部来源，逐目标核准后精确新建一个 NFS GeoPackage 或一至多个全为 COG 的 NFS 文件（目标格式 `tiff`）。System 对每个完整 DataItem 独立核验原 read Grant，按节点与规范路径封存全部源。TIFF 要求可信的 `media/tiff/single` 及唯一主 `image` 引用。纯 TIFF 不允许无输出、多个 GeoPackage 或 GeoPackage 与 COG 混合输出。双源时，每份 TIFF 绑定独立读取节点及真实 DataItem，整组通过当前核验后才能开始读取；成果初始读取期限按所有实际源中的最早有效截止计算。其他普通栅格流程沿原准入。根手动执行可按逐目标授权新建精确 GeoPackage 或 COG 目标。两类成果共享原 Prepare、Release、Provider 无覆盖提交、结果扫描和初始使用权。子执行保持只读。

#### 用户与编排身份

| 发起入口 | System 核验 |
| --- | --- |
| 普通 User 手工提交 | `POST /auth/execution-authorizations/develop-file-workflows` 使用当前用户及功能权限 Guard。Develop 根执行限手工；临时 DAG 与已保存工作流使用同一入口。 |
| Orchestrator 手动／定时子执行 | `POST /runtime/execution-authorizations/develop-file-workflows` 限同租户 `addp-develop`。System 查 common 中真实 running 的 orchestration 父执行，父子 trigger 同为 manual 或同为 scheduled，Actor、Membership、授权版本一致；仍核人员当前功能权限与源 read。Scheduler 入队前解析 Task Authorization Subject，due claim 事务核授权及定义摘要。签发、准入、读取均绑定父 UUID／attempt／lease 摘要；父租约续期不延长子执行预算，换代、终止、失效或撤权即阻断。子执行只读。 |

两入口共用 Intent／Scope；不得用 any-of 合并人员与机器 Guard、保存 User Token、按 `created_by` 补造来源或设立 Develop 调度旁路。旧 `develop-geojson/access` 与 `load.geojson` 内容注入路径已移除。

**授权单位。** System 按[精确项契约](#557-dataitem-授权的统一目标契约)核对完整 DataItem 与当前 `read`；内部结构及成员不单独签发。

| 来源 | 封存范围与操作 |
| --- | --- |
| NFS GeoPackage | `format=geopackage/layout=single/data_type=container`，同一 NFS 引擎的精确 file 叶子，唯一必需主 `container` ref 与 Grant 目标完全一致。仅原 NFS 来源的手工根执行可申请精确新建。 |
| 自包含 NFS TIFF | `format=tiff/layout=single/data_type=media`，唯一必需主 `image` ref 指向精确 file 叶子。可与已识别 GeoPackage 同读，也可单独作为上述精确新建 GeoPackage 或全 COG 的外部来源，每次最多两份。 |
| MinIO GeoJSON | `format=geojson/layout=single/data_type=table`，唯一必需主 `data` ref 与 object DataItem 完全一致。可与已识别 GeoPackage 组合为只读 DAG。 |

basic 已确认的 GeoPackage 单项身份独立于 deep 完整性观察。实际读取核源稳定性、事务文件与格式安全，失败只影响本次消费；发布前须提交、关闭写入器，再无覆盖交付，不修复事务文件。[GeoPackage 单文件完整性观察](addp元数据扫描机制规范.md#geopackage-单文件完整性观察) · [Develop 受控输入与执行](workflow/Develop资源与执行.md#受控文件输入与执行私有意图)。

#### Intent、封存与领取

1. **Develop 冻结声明。** 在同一事务登记不可领取的 pending 与 `DevelopFileIntent`，含完整持久配置摘要、DAG 读取节点、规范目标、预期 attempt、实际 `timeout_seconds` 及可选保存目标。按 Tenant、Engine、规范路径读取 Meta 快照；来源清单必填，缺失、身份不符、格式未知均拒绝。GeoPackage 候选不得转入通用连接，重新派发和父执行派生同样检查，Runtime 限定实际驱动。Intent 不自报指纹或边界。
2. **System 独立封存。** 签发请求只传 execution UUID 与预期 Intent 摘要。System 在 IAM 事务外读取可信 Owner 投影与 Meta 事实，在事务内核 common 原始配置、主体、pending／running、attempt 及 lease，审计后再核凭据、权限、源规则和期限。唯一 EA 的 `develop_file_scope` 封存 `DevelopBoundFileScope`（Intent 摘要、实际源指纹／边界摘要／Engine 版本及可选目标版本）。不与 Manager、内部任务、Cleanup 或通用 engine-accesses 互换。Develop 保存 System 返回的引用；不另算授权事实。
3. **机器事实入口。** `GET /api/v1/develop/runtime/file-executions/{execution_id}` 仅接受同租户 `addp-system` 与 `develop.file_execution.read`，只投影原执行、Tenant、Actor、原始 `config_json`、Intent、可缺的 EA／Scope 与私有准入状态，不传 lease 秘密。前向迁移仅给内置 `tenant.system_runtime` 绑定该 Permission；沿既有触发器推进机器授权版本并撤销旧 Token Family。机器重新取证，不增加人员 Role Assignment 或 Grant。
4. **领取前的失败。** 当前用户同步栈签发，绑定后才由原监督器观察。明确拒绝只关闭原未签发执行、不覆盖任务最近实际运行摘要；超时、依赖失败或响应未知则保持不可领取，不补签、保存 Bearer 或走通用授权。公开请求／响应形状不变。

原冻结 DAG 固定每个保存节点及目标路径、模式和顺序。

- **领取。** 逐文件批准绑定冻结目标；全部同时有效才可领取，缺批准不得读源、派发、暂存或发布。只读 DAG 无写目标、批准、Prepare 或初始 Grant。保存限原手工根执行，每节点一个 `mode=fail` 的新建叶子；`develop.data_write.execute` 在签发、领取和实际读写中持续有效。禁止覆盖、追加、额外写入、DDL、外部效果、委托和父执行保存。
- **发布。** 按冻结 DAG 顺序逐文件办理。前件确认提交才办下一件；冲突、失败或未知即停止，未知仅核清原 operation，事后确认提交也不续发余件。保留已提交成果，逐件记录提交、识别、签发及清理，另记执行结局。节点提取、顶点提取和融合几何共用此规则。[初始授权](#558-任务产出数据与初始使用权)。
- **升级。** 暂停新提交，旧监督器先核清原 operation、暂存清理与授权待办，再停旧写入者。从部署连接按 execution 核记录，已过期或撤销的 EA 也须确认原文件；未知或待办则报告执行号、保全成果并暂缓。授权已签发或明确拒绝方可结案。无旧记录的隔离部署可直接准备，无需增权。

几何差集的限定场景为同一非默认 Tenant 普通 User、原十一项功能权限、五份 basic 已识别的 NFS 源及 `outputs/difference.gpkg` 一次新建。四条负例各保留两次 load 和一次 difference，核验算子自身拒绝。实际读取依赖 SQLite 事务文件、引用越界／链接或无法取得一致字节时拒绝本次 I/O，原 Grant 保留。

#### 逐目标新建授权与单次保存批准

**目录新建。** 按 §5.5.5 的 System 直接授权资格办理。沿用节点 Grant，`action=create` 仅限同租户有效普通个人账号、Meta 已登记的 NFS 普通非根目录、`recursive=false` 和 `expiry_mode=at_time`，须明确未来截止。排除部门、项目组、整引擎、后代、whole 和内部节点。仅能在原目录下新建直属文件，不授予列举、元数据查看、读取、覆盖、修改、删除或建目录权限。PG 和 MySQL 同时约束授权形态，签发和撤销沿用原管理资格、幂等、审计和历史。

**本人候选。** `GET /api/v1/system/engine-access/my-create-directories` 使用当前租户普通 User 与 `develop.data_write.execute`，不接受代查参数。返回 JSON 数组，每项仅含 `engine_id`、`engine_name`、完整类型化 `catalog_path` 和 UTC `expires_at`。仅投影本人仍有效且经 Meta 确认的获权目录，无候选返回 `[]`。不要求读取 Grant，不列同级路径、目录内容或连接。响应禁止缓存，候选不作授权凭据。

**逐目标凭据。** 对已封存的手工根执行，System 按冻结顺序核对每个目标的引擎版本和完整类型化父路径。有效 `create` 命中时按该 Grant 为该次执行及目标登记唯一凭据，未命中且允许人工批准时等候原独立单次批准。两种来源可在一次多目标执行中混用。禁止、事实未知或安全条件不满足时不得放行或改走人工批准。沿用 `approval_id` 表示逐目标 UUID，绑定原 EA、execution、attempt、Scope 摘要和从零起算的 `target_index`。System 记录来源 `create_grant` 及原 Grant 的 `request_id`，或 `manual` 及原批准人事实。Grant 编号不得充当凭据，原凭据不可替换、续期或跨目标复用。

**待批观察。** 仅 `ready` 按冻结顺序返回完整的 `approval_ids`。机器准入观察在 `awaiting_approval` 时返回 `approved_count`、升序且无重复的 `pending_target_indices` 和 UTC 绝对截止 `approval_deadline`，已准数加待批数等于目标数。截止取 EA 和已绑定各凭据期限的最早值，观察有效期 `expires_at` 不作批准截止。Develop 仅向原发起人展示本人执行的进度、待批目标和截止，不公开内部凭据或其他主体事实。

**当前核验。** 领取前须全部源和目标同时获准。实际读取及 Prepare、Release 仍按原阶段核验源、主体、权限、版本和所用目标凭据。目录来源重核原 Grant、目录事实及直属关系，人工来源重核原批准资格。撤销或到期不切换来源。两者都受相同的安全策略、逐文件无覆盖提交、正式扫描、初始授权、血缘及审计约束。仅新建权不产生读取权。成果初始 Grant 独立按全部源计算期限，已有及后来依法授予的目录、祖先或整引擎 `metadata_read`／`read` 仍按原规则覆盖新增成果，包括发起人本人的独立来源。初始 Grant 到期不撤销其他来源。

**谁能单次批准。** 批准人是同 Tenant 的当前 User，与原发起人不同，具有当前同版目标引擎的管理范围和不可委托的 `system.develop_file_create_approval.create`。System 从已绑定的未领取 EA／Scope 取得 Tenant、原发起人、Engine 版本、唯一目标叶子、create、execution 与预期 attempt；批准不得超过 EA 的绝对期限。同名冲突、改名、相邻路径或迟到 attempt 均不得借用；目录 `outputs` 仅参与定位。

| System 操作 | 检查与结果 |
| --- | --- |
| `GET /api/v1/system/execution-authorizations/develop-file-workflows/{execution_id}/create-approval-context?target_index=N` | 指定从零起算的冻结目标序号，不附正文；响应回显序号。以批准人资格读取原 EA 编号、执行／租户／发起人、attempt、Scope 摘要、精确目标／版本／模式、EA 期限、观察时刻及可缺的原批准。未知及跨租户均不披露。无配置、源清单、连接、lease 或 Provider 状态；不创建业务审计、批准、Grant 或运行体。approved 仅表示该原批准尚未到期。 |
| `POST /api/v1/system/execution-authorizations/{id}/develop-geopackage-create-approvals` | 请求只含冻结目标序号 `target_index`、预期 Scope 摘要和明确到期时间。重查批准人、可信目标及未领取绑定，同一事务登记该 EA 及目标序号的唯一批准和审计。重复请求不替换、续期或重开批准；此 Permission 不自动分配角色，批准不发连接、不激活领取。 |
| 监督器领取观察 | 保存执行返回 `awaiting_approval`、带原批准编号的 `ready` 或 `rejected`。观察可幂等登记目录来源凭据，不消费批准、不读源、不做目标 I/O。实际源读取仍核原发起人权限与源规则、对应目标凭据（人工时含批准人原 Membership／授权版本、批准资格与管理范围）；撤销 EA 或取消执行阻断。纯只读执行不读批准记录。 |

**暂存与放行。** `POST /api/v1/system/execution-authorizations/{id}/develop-geopackage-publications` 仅限同 Tenant 的 `addp-develop` 及 `system.execution_authorization.execute`。两个阶段均提交原 execution／attempt、当前 lease、Scope 摘要、目标序号、该文件的批准与 operation；System 反查可信登记，复核 running、业务截止、源规则和当前目标凭据。

- `prepare` 前，Develop 在现有私有执行行按当前 lease 首次记录 operation、批准、精确目标与 Runtime 产物大小／摘要。System 原子登记这些绑定、请求摘要及 lease 摘要，仅向 Develop 返回本次私有暂存所需的同版 NFS 连接和窗口。此时批准尚未消费，不可写正式叶子。Owner 投影只给出原操作绑定与已确认准备回执的摘要；暂存位置、连接和原生句柄留在私有记录。
- `release` 须匹配同一登记、成果请求摘要和可信 Provider 准备回执。System 在事务内一次性将批准消费到该 operation，只返回实时放行回执。批准、领取观察、放行分别留痕；两个阶段各限一次，竞争或响应未知只核清原操作。无确认的 Prepare 不当作已准备。
- 历史核清用 `GET /api/v1/system/execution-authorizations/{id}/develop-geopackage-publications/{operation_id}`，无 query／正文，沿同租户服务与机器权限按原 EA、批准和 operation 查已提交登记。返回执行、attempt、Scope／成果请求摘要、批准和操作编号、暂存准入及可缺的放行时间／准备回执摘要。历史可在人员资格、批准、EA 或 lease 过期后读取；不返回连接、不重新放行，也不能证明物理暂存、发布或清理。

#### 执行期限与源读取

**领取。** 原监督器先收尾既有 I/O，再用原 Tenant Service 锁外观察未过期、已绑定的 pending，每轮至多 100 条、30 秒。所有批准满足后仅在完整 ready、pending 和绑定未变时 CAS 激活；已过期 ready 重新观察，畸形或未知保持不可领取。取消、已领取或换绑定使迟到观察失效；claim 只能匹配原预期 attempt，重新领取不沿用批准。

**两种期限。** pending 没有 StartedAt；观察预算不启动业务时钟。首次 running 源读取通过时，System 在原 EA 封存 `business_deadline`，取数据库原始 `StartedAt + timeout_seconds`、EA、全部必要源 Grant 和人员资格期限中的最早值。后续不可清空、重新起算或随续租／资格延长。源读取回执另带 `expires_at`，受固定业务截止、当前资格、lease 及机器凭据限制。资格缩短或撤销会缩短观察窗口或拒绝。审批等待不占 execution 预算，也不延长 EA／批准；场景总预算 600 秒独立计算。

每份文件 Open 前获取新的源观察。长流须在当前 `expires_at` 内用同一 EA／Scope／execution／attempt 和当前 lease 完成复核；只更新短窗口，撤权最迟在下次复核发现。到期、取消、撤权、绑定变化或核验失败使原读取会话永久失效；不重开／重放、不交付在途迟到字节。送 Runtime 前须同时有有效会话、完整 EOF、大小及 SHA-256。阻塞 NFS Open／Read／Close 尚未返回时保留未停止／待清理，取消请求不能证明 RPC 已停止。

Owner 输入准备仅消费原始持久 `config_json`、Intent 与已封存 Scope；以读取节点 ID 和规范 locator 逐项证明完整 DAG 覆盖，保留原始 JSON 数值，不经过浮点 JSONMap 往返。

- **读取与暂存。** 每个读节点对应 Owner 私有目录的序号文件（0700／0600），不用业务路径或节点 ID 命名。沿 Meta 的单文件观察，在 Open 前及完整 EOF、关闭源句柄后比对主件大小、可用版本及修改时间，并确认三个相邻日志目标均明确不存在。只用本次授权同版连接，不枚举或打开日志；阻塞观察仍算未停止。用 Common 对同一暂存做只读 immutable 核验。

- **数据保护。** 打开前按 Data Protection 原生门禁核全部源，限当前未受保护项，持有原保护读会话至拒绝、取消或结束。全部 EOF、大小、SHA-256、前后观察、原生校验、授权与固定截止一致才生成 Runtime 清单。配置仅移除已绑定 load／save 的业务定位，算法参数保留；清单无源连接、凭据或宿主机路径。

- **分阶段登记。** 首次读源前在 Owner 私有执行行登记目录和监督器 InstanceID；全部 EOF 后登记原 Runtime UUID、完整清单及 execution／attempt／EA／Scope，确认提交才可创建 Runtime。两次登记均在当前 lease 事务末端校验，后一阶段匹配原目录，首次写入后只读。记录不进入公共结果或 System 投影。结果未知不换 UUID、不重放创建或上传。

- **派发与清理。** 上传及派发持续受全部源观察与固定截止约束；全部输入 ready 才能沿原 `/api/workflow` 派发一次。仅原 Owner 实例持有原批次／源会话时，可比对执行、attempt、EA、Scope、Runtime UUID 和目录归属后回收。归属、会话或底层停止未核清时保留 pending，不凭持久路径重建删除对象，不重读、重传或重算；本地目录移除不证明全链路清理。输入传输不授目标写入权。

- **执行与停止证明。** 监督器只交付已登记且未开始 I/O 的原执行给精确文件执行器，保存复用精确发布器。绝对截止使用上文两种期限。私有清理保留原实例句柄，复用监督器恢复原登记与 Runtime，不建公共执行或队列。业务终态后仍在途的 RPC／Runtime 占原 Workflow 额度；确认运行体已停、仅目录清理未完成即释放。Runtime 明确仅目录删除失败可证明已停，取消、超时或未知 HTTP 不可作为停止证明。恢复不续期或重跑，不影响 Query／Notebook 额度。

按原冻结计划核权后只在当前 lease 内放行；已放行的在途操作可完成，撤权或取消阻止后续放行。Provider 的 `ContentWriteEvidence` 证明精确目标无覆盖提交，业务成功响应或事后扫描不足以证明实际新建。[GeoPackage 保存契约](workflow/矢量算子契约.md#save-geopackage-业务字段与发布契约)。

#### 发布、恢复与成果回执

**派发与提交。** Runtime 成功后，Develop 按原私有会话取唯一回执，单次下载到原批次的固定文件（独占创建、0600）。核实大小、EOF、SHA-256、同步落盘及目标对应的私有编码后才 Prepare；GeoPackage 核原生单文件结构，COG 核原编码结果、大小及 TIFF 文件标志；未知或失败不重新下载，随原批次清理。

原 lease 事务仅凭实时 release 回执登记一次派发，核对 EA、Scope、execution、attempt、批准、operation、已确认准备摘要、当前窗口与固定业务截止。登记提交即记物理状态 `unknown`；只有明确完成本次登记的调用可用 prepare 返回的同版连接发布一次。登记响应未知或重启后只核清历史。派发及 Provider 私有状态不进入授权投影或公共结果。

无覆盖发布结果未知，且底层调用已返回、prepare／release 窗口仍有效时，可在同一调用以原连接对原准备回执 Resolve 一次。明确新建或未发布的物理证据先按原 lease 保存，再清理原暂存；仅有 Provider 确认才记清理完成。业务成功事务锁住原 execution 与私有发布记录，须有当前 lease 和原租约内的 `published/created`，随终态原子保存资源输出与冻结 DAG 血缘。

**终态后恢复。** 同 Tenant 的 `addp-develop` 以 `system.execution_authorization.execute` 调用 `POST /api/v1/system/execution-authorizations/{id}/develop-geopackage-publications/{operation_id}/recovery-accesses`（无正文或 query）。System 比对原 prepare 登记、批准、operation、成果摘要与同版目标引擎，在事务内复核当前服务资格；即使 EA、源 Grant 或业务租约已过期，也可返回至多 15 秒且不超过服务凭据期限的恢复窗口。不存在原登记、绑定矛盾或引擎换版即拒绝。

监督器按 execution ID 游标每轮至多 100 条原终态记录、30 秒，轮尽重置，跳过已确认清理项。每次重取恢复窗口，未知派发只 Resolve，明确结果按原证据清理；归属或回执未知保留 pending。禁止重发 Prepare／Publish、持久化连接或改写公共终态。窗口内发起的清理可补记实际结果；未停 RPC 维持 unknown／cleanup_pending，迟到事实只追加到原 operation，不补造有效 lease 下的成功、扫描或 Grant。

**成果授权。** 有效租约内取得的真实读取及新建提交回执由 Develop 保存，Meta 限定识别该成果，System 按[任务产出数据与初始使用权](#558-任务产出数据与初始使用权)向原发起人办理唯一精确 read。任务成功、授权待处理及拒绝分别表达；签发故障只续办原命令。扫描通知与初始 Grant 须独立验收，具备接线前保存入口保持关闭；其他算子、引擎和目录持续写入不在本场景。

### 5.2.5 Transfer 单对象导入执行授权

仅限第一方／OAuth API User 手动启动的 bounded／snapshot 导入：RustFS 单个 Parquet DataItem → PostgreSQL 原生表。任务定义不授予读取权，每次启动独立核验；禁用定时、自动执行、父执行派生及服务来源，不接受桶、目录或其他格式。

- **冻结与签发。** `POST /auth/execution-authorizations/transfer-objects` 只收 execution UUID／有效期。System 读真实 pending 配置，核对当前 Meta single 边界与源 Grant，在唯一 `source_read_scope` 保存 `config_digest`、`object_source={engine_version,binding}` 和 `target_engine_id`。分绑源 read、目标 write；要求当前 `transfer.task.execute`、`manager.data_item.read`、`develop.data_write.execute`，不新增授权。未签发不可领取，绑定后仅一次 attempt。
- **消费与读取。** `POST /execution-authorizations/{id}/transfer-object-accesses` 限固定 addp-transfer Tenant Service 匹配 execution／attempt／lease 和冻结范围，通用 engine-accesses 不接收此 EA。复核发起人、当前权限、源 Grant／引擎版本、目标 PostgreSQL 状态及配置，只返回精确源连接。Worker 以 locator 的 item_id 核对 Meta 引擎、路径、指纹、single 和 Parquet 事实，在 Open／Describe 及每批前重核。收权后终止并按目标事务退出。对象历史版本与跨对象一致性不在保证范围；前端、数据库拒绝用例及真实导入分别验收。

单对象实际打开后，读取会话才提供完整 ReadSet；冻结实际连接返回的源 Engine 版本与目标首次新建提交事实。仅上述 RustFS → PG 新建表可按[成果初始授权](#558-任务产出数据与初始使用权)办理。System 在签发时独立复核当前身份、功能权限、源 Grant、版本、Meta 边界和目标历史，沿原规则计算期限。旧执行不回填证据，原拒绝不重开；已有成果走显式精确授权，自动签发另以新建成果验收。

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

[管理资格](#552-接入阶段与-catalog-独立性) · [受理、撤销与到期](#553-责任变化与访问规则生命周期) · [读取时裁决](#554-逻辑资源目标与执行约束) · [跨模块交接](#555-直接授权业务批准与明确交接) · [节点范围](#556-直接批准与授权管理) · [数据项边界](#557-dataitem-授权的统一目标契约) · [上传初始授权](#上传新数据初始使用权) · [任务成果初始授权](#558-任务产出数据与初始使用权) · [实施范围](#九实施范围与验证)

#### 5.5.1 事实与职责分开

- Catalog 拥有责任关系与业务决定；业务负责人确认共享合理性，数据管理员和技术维护者承担各自责任。责任、编目维护、业务批准、授权办理和内容读取互不自动赋权。
- 首次保存有效 business_owner 的建立依据须持久保留，不因移交、弃用或恢复清除；它不是当前资格，也不自动启用业务批准。
- 决定绑定精确目标、接收主体、动作、期限、真实确认人及责任依据。首次受理重核确认人的原 Membership、原责任连续性和当前确认 Permission；其历史授权版本只作审计，无关版本变化不作废决定。办理人则须严格匹配原请求授权版本。原责任中断后同人重新接任不复活旧决定。
- 普通只读允许同人确认并办理，或显式批准本人／本人当前项目组受益；各项资格分别核验并留痕。不能推广到敏感原值、写入、DDL、Break-glass 或三员分立约束下的自批。
- 只读 Grant 显式选择 `at_time` 或 `until_revoked`：前者要求未来绝对时间，后者不带日期。遗漏、未知模式或矛盾参数拒绝；不使用远期日期／infinity 伪装长期有效，不默认续期，也不扩张委托或临时接入期限。
- 功能通过 Role Assignment 显式分配；业务确认与办理使用独立 Permission，机器 execute 不代替人类 create。角色模板、权限发布、守卫、审计与测试须同步，不自动补权。
- “数据授权办理员”内置角色统一组合直接批准与业务批准后的办理能力，保持两种命令的独立 Permission；直接签发核验当前办理资格，业务办理核验有效业务确认。角色本身不授予业务确认、引擎管理范围或内容读取。角色目录与迁移规则见《权限与角色发布规范》。

条目可见且持 `catalog.entry.read` 与 `catalog.sharing_decision.create` 时，原确认人查本人结果，当前负责人复核条目历史。办理人另须办理 Permission 与当前引擎范围。候选只投影必要身份，不借 Runtime 枚举或签发。[共享历史与签发结果](addp企业资源目录实现规范.md#共享历史与签发结果)。

#### 5.5.1.1 元数据查看与数据读取

System 对账号、部门和项目组签发 `metadata_read` 或 `read`；`read` 在自身有效期内包含必要的元数据查看。Meta 提供身份和边界，Catalog 记录业务决定。各引擎与消费入口的接入程度见[实施范围与验证](#九实施范围与验证)。

内容裁决、EA、任务产出初始授权及 `read` 签发要求完整内容边界。可靠的类型化目标、布局、类型、格式及持久组成摘要可用 `metadata_target` 办理元数据查看；缺项、边界变化或未支持逐项隐藏，依赖故障使当次失败。上传专用例外见[上传初始授权](#上传新数据初始使用权)，节点引擎准入见[直接批准与授权管理](#556-直接批准与授权管理)。

| 信息 | 默认读取依据 |
| --- | --- |
| 名称、类型、格式、所属引擎及逻辑目录路径 | 元数据查看或有效数据读取授权 |
| 允许展示的字段名／类型／主键、坐标系及容器结构 | 元数据查看或有效数据读取授权，并限制到允许展示的字段范围 |
| 样本、正文、业务值、内容摘要、行数、规模变化、取值分布、空值率等统计 | 当前数据读取权限及适用 Security 约束 |

- 普通账号不因属于租户而看到全部元数据。没有目标授权时，树、搜索、计数、详情及血缘不得泄漏不可见目标；可见后代的祖先只返回必要导航事实，不由此暴露兄弟资源。管理／办理职责的最小目标核对投影不转化为通用元数据查看权。
- 逻辑路径不包含源连接、宿主机绝对路径、挂载配置或凭据。字段注释、默认值和表达式可能带业务值，不能随原始 attributes 无差别返回；白名单展示无内容的技术事实。basic／deep 是采集深度，不决定结果可见级别，低成本采得的行数也不自动公开。
- 缓存仍按当前权限读取。未来行／列限制必须同时约束结构、样本和统计，无法约束的部分拒绝。
- **Manager 对象预览。** MinIO 单文件 Parquet、NFS TIFF／KML／KMZ／NetCDF 与 RustFS 对象使用只读 `POST /engine-access/metadata-checks/manager-object-preview`，绑定 `manager.data_item.read` 及既有 manager audience／data.preview 委托。输入为单个类型化存储叶子。System 在同一最终快照分别判定可见与可读；无授权返回不泄露目标及指纹的 404。仅元数据时不调用内容 Provider，预览的 `preview_type`、`data.mode` 和快显 capability 的 `status` 均为 `metadata_only`。
- MinIO 单文件 Parquet 以 Meta 登记的 `single` DataItem 为预览单位。Manager 先核对选中存储引擎、租户、逻辑路径与物理对象，再依 System 返回的同一指纹及当前 Grant 读取该文件。每次请求重新裁决，预览交付前复核。
- **MinIO 单文件 Parquet 原生内容。** `GET /quick-view/flatgeobuf`、`GET /quick-view/geojson`、`GET /downloads/file` 和存储内容流从同租户 Meta DataItem 绑定完整对象路径，以当前连接的 Engine 版本读取。所有出口在读取前及发送内容前通过 `POST /engine-access/read-checks/manager-parquet-content` 复核当前源权限。独立机器 Permission `system.manager_parquet_content.execute` 只给 `tenant.manager_runtime`，System 固定核验 `addp-manager` 租户服务、同租户原用户及 `manager.content.read`。用户凭据限当前普通 User Bearer 或真实的 Manager 浏览器资源票据，票据仅证明本次原生请求的会话。普通用户、委托凭据和其他服务不能调用复核接口，票据继续不能调用通用源授权、其他接口或换取凭据。
- System 从 Meta 取得同一完整类型化对象路径的现行 `single` 原生 Parquet 边界，并在当前只读规则快照中校验 MinIO 引擎版本、状态和原用户的 `read`。复核仅返回当次观察时点，缺少有效授权或正式边界即拒绝，失败时禁止交付。所有原生内容入口还须通过 Security 的内容保护检查。对象流的整文件与 `Range` 请求共用这一规则，每次请求交付前复核，不缓存内容响应。GeoParquet 与普通 Parquet 使用同一格式和单项授权单位。
- Console 在该状态下保留属性与血缘，隐藏内容动作。响应只返回白名单身份与结构，排除源版本摘要、大小／统计、原始属性、网格、视图状态及内容／产物地址。完整预览或 capability 交付前重新裁决，失权时降为安全投影或 404；响应均为 no-store。像素、原文件、COG、生成和下载各自检查当前读取权及 Security。
- **办理与撤销。** System 新增表单沿用同一授权工作区和共享树，显式选动作，默认不预选。Catalog 创建业务批准须显式提交 `action`，缺失或非法时拒绝。同一决定须绑定动作，同参重试、去重、候选和签发均核对它；办理人只能引用决定。升级需新业务批准或合法直接授权。Catalog 本节办理限已接入的 PG 目标。业务目录可发布整理后的名称、简介与申请入口，原始技术详情和样本按目标授权读取。
- 精确项、节点、个人及当前部门／项目组 Grant 各自有效，按来源并集裁决。撤销、到期及成员退出重算剩余能力，仍有元数据来源即维持可见，不补发 Grant。源数据域无显式 Deny 或节点内排除，缩范围须收窄或撤销来源；功能资格、Engine 状态及 Security 独立检查。[撤销与重放](#553-责任变化与访问规则生命周期)。

签发、查询、树／搜索过滤、样本／统计隔离、撤销与到期分别验收。

#### 5.5.2 接入阶段与 Catalog 独立性

- 管理资格为当前 Tenant 的授权管理员、目标 Engine 的有效初始管理人或有效受托办理人；均须具备当次操作 Permission。管理员无需委托自己，受托人不能转委托，管理资格不产生读取 Grant。
- 委托绑定一个 Engine 和一个有效 User Membership，必须有原因及未来到期时间，且不晚于 Membership 到期；不允许重叠、永久委托、隐式续期或恢复。创建／撤销同事务保存审计并使受影响旧会话失效；撤销保留历史。
新引擎的初始管理范围绑定真实注册人的当前 Tenant Membership，无固定到期，仅在原成员关系和引擎存续期间有效。引擎授权管理员可显式撤销并审计；重新登录或重新加入不恢复。存量引擎不按 `CreatedBy` 补发，限时委托也不转永久。注册角色含扫描功能，范围不授予角色或数据读取；已有账号仍须显式分配。接入不允许修改源库、装触发器或创建源端角色。
- 临时接入只读必须限时；长期直接批准可显式选择直至撤销。新直接办理仍须当前办理资格，业务办理仍须有效业务依据。
Catalog 可选；System 启动、既有 Grant 读取及其他模块 Ready 均不依赖它。直接授权按[办理条件](#555-直接授权业务批准与明确交接)检查当前资格。

#### 5.5.3 责任变化与访问规则生命周期

| 时点 | 规则 |
| --- | --- |
| 确认与受理 | 业务确认、System 受理事务提交、Grant 签发分别留据。移交、来源重绑或弃用先于受理须重新确认；受理在先仅准原请求同参续办，仍核办理人、管理范围和接收主体。移交或弃用不撤销已有 Grant。责任修复须显式治理权限，不转授负责人或数据使用权；认证、弃用状态仍约束操作。 |
| 签发 | 从受理的数据库时间起 5 分钟，截止不晚于授权绝对到期；长期读取也适用。仅限制自动办理，提交前按数据库墙钟重核，重试不延长。已签发只返回原结果；未签发且过窗须重新取得依据，不恢复失效 Grant。 |
| 撤销 | 当前管理资格及独立撤销 Permission 均有效时，由一份有效记录定位，原子收回同目标、同接收方、同动作的全部有效 Grant，保存不可变历史、编号集合和审计。个人／组织、节点／数据项的独立来源继续有效，页面显示剩余能力。 |
| 到期与重试 | 自然到期后不得首次撤销；同操作者仍有资格时，原参数仅恢复原撤销结果，不影响后来授予。合法收权无需读取源内容或等待引擎、Meta、Catalog 可用。迁移退役源 Deny 的接口、权限、规则表和查询分支，保留通用审计。 |

#### 5.5.4 逻辑资源目标与执行约束

- **共同目标。** Tenant、Engine、逻辑路径及指纹绑定精确 DataItem；持续节点使用[完整类型化路径](#556-直接批准与授权管理)。两者均须以正式 Meta 事实证明实际读取对象、完整组成和布局。行号、指纹、CatalogEntry ID 或浏览器描述只能定位候选。缺项、越界、不符或依赖失败时拒绝，无原生 ACL 旁路；换引擎、改名、重绑不转移许可。同路径重建须重证边界，重现不续期或复活许可。
- **共同复核。** 跨 Owner 先取最小可信事实，再在 System 已提交快照按数据库时间核当前凭据、Tenant／Membership、授权版本、功能、Engine、直接组织关系及 Grant，结束前查到期。业务签发另在写事务核验目标、接收方、期限、管理资格和审计；参见[直接授权与业务交接](#555-直接授权业务批准与明确交接)。历史重放与收权依[生命周期规则](#553-责任变化与访问规则生命周期)。
- **Manager 入口。** 预览与剖析结果要求当前 Tenant Assignment 的 `manager.data_item.read`，缺归属证明不得扩大组织范围。均接受第一方／OAuth API User；仅预览另接受唯一 `data.preview` Scope、`audience=manager` 的 Delegated Token。Service Token／Resource Ticket 不能充当原用户。事实提供方机器认证见下文 PG 交接。
- **真实读取。** Provider 以同一 PreparedQuery 证明完整 QueryReadSet 并执行，文件按同一已确认组成读取。依赖及所有数据项必须获权；禁止推断 SQL／URL 归属或披露宽权限连接。Owner 约束真实计划并施加 Security。`observed_at` 只表示规则快照时点。规则底座私有，入口固定操作及 Permission，不采信自报主体。

**独立源授权观察。** System 在普通用户的同一 HTTP 请求内解析两次身份。入口将身份副本与原 Bearer 精确绑定，仅用于操作资格及 Tenant 定位；缺失或不匹配即拒绝。正文及跨模块 AuthContext 均不可作为依据，绑定不输出、不记录、不跨请求复用。此优化仅适用于该入口，诊断按两次真实解析记录，不设 `pre_meta` 阶段。

入口事务结束后才向 Meta 取机器事实，Meta 独立认证服务。期间只准备同租户事实；返回后以原 Bearer 在新的短只读快照走共同复核。依赖失败或复核失败即拒绝，最终规则事务决定观察时点。

**Manager 的 PG 可信交接。** 仅普通表预览与剖析结果检查使用固定机器入口。System 同时核验 `addp-manager` OAuth Client、有效 Tenant Service Context、最小机器 Permission 及同 Tenant 原用户凭据。预览可接受既有精确预览委托，剖析仅接受原 User。服务只证明事实提供方，无机器源读取、签发或引擎管理权。原凭据不入审计正文、日志、数据库或异步消息。

- Manager 交接正式 Meta 身份、边界和实际同一 PreparedQuery 的完整 ReadSet；剖析沿用真实采样冻结的 ReadSet。浏览器自报的身份、路径、指纹、AuthContext 或 Allow 均无效。本次已有完整事实时无需再查同一份 Meta。
- System 先按类型化路径匹配直属／递归节点，对未覆盖项核精确 Grant。允许混合独立来源，实际使用的完整组成均须覆盖；余下按共同复核及真实读取规则。
- 仅用于当前同步只读观察，不缓存许可、不派生执行授权或租约、不扩展至 SQL／Workflow。核验伪造交接、错误调用者、混合覆盖、相邻节点、撤权／到期、读前拒绝及失败清理。HTTP 审计和性能采样按 Manager Service Principal 与新路由关联。原样本、七档负载、90 秒预算沿用；本地标准门禁、Swagger／授权一致性与另行批准的 Hosted 分层记证。

普通 User 的独立观察入口为 `POST /engine-access/read-observations/current-source`，也接受上述精确预览委托；System 自行取得 Meta 事实，不接受客户端提供可信 DataItem Binding。源离线不撤销 Grant。SQL 连接池等可用此入口观察当前规则，消费方另行执行 Security 与同一 Provider 计划。PG 预览／剖析结果只走前述机器交接；旧 `/engine-access/read-checks/manager-preview` 与普通用户 `/engine-access/read-checks/manager-profile-result` 已删除。

**Service 地图发布与自测。** `POST /engine-access/read-checks/service-map-publish` 沿发布人的第一方会话检查 `service.definition.publish` 和本次选择的完整来源读权。 `POST /engine-access/read-checks/service-map-preview` 沿第一方 Tenant User 凭据检查 `service.data_read.execute` 和同一 NFS 引擎内已绑定的 SMWU、UDB 数据项的当前读取规则。System 按 Meta 正式事实核验完整文件组成，Service 负责发布人身份、发布绑定以及出图和数据保护。源读取检查无连接、令牌或持久许可返回。

##### Develop 原生查询的来源授权与执行绑定

**openGauss 原生只读查询。** openGauss 6.0.6 PG 兼容模式的普通行存表复用同一 PG 协议 PreparedQuery 和只读游标。锁定 schema／table 后按 openGauss 的原生目录确认表类型及依赖边界，再交原 User 的当前完整 Grant 裁决。分区、继承及未证明依赖的表形态按既有规则读前拒绝。

**HighGo 原生只读查询。** HighGo V4.5 的普通关系表复用 PG 协议的同一 PreparedQuery、只读事务、schema／table ReadSet 和锁表身份复核。完整来源交由 System 按原 User 的当前 Grant 裁决，再声明业务游标。续读及交付沿现有规则。

**Oracle 原生只读查询。** 复用 Oracle 只读事务和 schema／table ReadSet。首批支持本地普通关系表及已核实的 MDSYS 空间函数。Provider 先核 SQL 结构与显式来源，再用 Oracle 展开的 SQL 和同一事务中的目录事实核对实际来源；完整来源一致才交给原用户当前 Grant 裁决。视图、远程对象、外部表及无法证明依赖的函数或来源拒绝，MDSYS 空间包内部字典沿源库权限。对象替换依既有受信 DBA 变更窗口。验收使用隔离源账号和数据库原生审计，按本轮执行窗口区分业务 SELECT 与目录核对。

**ClickHouse 原生只读查询。** 首批接入本地普通 MergeTree 表。Provider 解析 ClickHouse 方言，保留数据库和表的原始标识，在受控只读连接核对默认库及实际表类型，按原用户当前 Grant 核对完整 database／table ReadSet。普通只读账号无需写入、锁表或查询日志权限。对象替换遵守受信 DBA 的变更窗口。无法证明完整来源的查询、含未核实列依赖的表、外部表、分布式表和视图在读前拒绝。字段保护沿现有门禁，所需投影证据缺失时按原规则拒绝。验收按源端账号、目标表和执行 ID 对齐业务 SELECT，目录及解析流量单计。

**达梦 DM8 原生只读查询。** 首批限固定官方介质及驱动、大小写敏感实例上的普通本地表 SELECT，表引用须显式限定 schema。Provider 从原语句提取完整 schema／table ReadSet，在执行用的同一只读事务内逐表核对原生对象身份，取得意向共享锁并复核身份，再交现有 Develop → System Grant 裁决。实际执行使用与锁定对象一致的 schema 和表双引号标识。源账号无需额外 DDL 或锁管理权限。跨 schema 目录仅取源账号原生可见的表和视图，写入边界仍按认证 schema。未证明来源的 SQL、视图、临时表、外部表、分布表及带虚拟列的表在读前拒绝。首批验收用隔离账号按执行 ID 核单表、无权 JOIN 及撤权重跑的源端业务 SELECT 为 1／0／0，目录和锁操作单计。

查询须分别满足入口功能、EA 的引擎 read 效果、实际来源的读取 Grant 及 Security。工作台可见性只用于导航。首批接入按引擎和实际消费入口分层验收。

源库由可信管理员维护，普通工作台用户不得改变影响他人查询的源对象。管理员维护的索引和规划属于信任范围，PG 可用普通只读源账号，无需冻结管理员 DDL。JOIN、子查询及 CTE 中显式引用的业务表均须核权；未知函数、依赖不可解的视图或外部表在读前拒绝。保持原生行级策略，不提权读取。

- Provider 从同一实际查询生成去重的完整 ReadSet，按[共同复核](#554-逻辑资源目标与执行约束)批量核原人员的精确或节点 read。前端选择、模板、配置与血缘不能补证。
- Worker 仅证明固定调用方。首次读取前须绑定并核验同一实际执行，禁止自报身份、角色、Allow 或 Permission。
- 仅 Provider 在上述信任范围内证明无业务来源时，可免查 DataItem Grant；功能与执行资格照查。
- 每条新语句、下一批读取及交付前均复核当前来源与执行资格。撤权、到期或执行失效阻止新增读取和交付；已放行语句可在途，已交付内容无法追回。拒绝、取消、超时及失败均释放事务、游标、连接和临时结果，不自动重跑。
- 只查实际来源，可复用同次已取得的事实，不跨请求缓存 Allow。预算不足以证明完整 ReadSet 时拒绝，不截断放行。

拒绝用例须在打开业务游标或执行用户 SQL 前阻断，源端业务查询数和交付行数均为零。按隔离账号、目标表及执行窗口区分固定探测与业务查询：PG 的 `DECLARE … CURSOR` 承载用户 SQL，计入业务查询；MySQL、TiDB、OceanBase 的固定身份探测单计。允许准备阶段解析目录、锁定表；零行、`LIMIT 0`、只读事务或节点 Grant 签发均不能证明读前拒绝。

**DuckDB 混合来源。** 对参与查询的每张 PG 普通表按 Engine ID、schema、表名核对原用户当前 read，任一缺权即在读业务行前拒绝整条 SQL。其他来源沿既有准入；字段保护仍检查整条查询，不用 PG 子集代替完整 ReadSet。重跑时复核撤权与到期。

**机器调用。** `POST /engine-access/read-observations/develop-query` 限当前 Tenant 的 `addp-develop` Service 及 `tenant.develop_runtime` 的 `system.develop_query_read_check.execute`，不可委托或定制。绑定原 EA、执行、版本和完整 ReadSet；异步用当前 attempt／lease，样例用同步原 User，凭据不落库、日志或后台。只返回观察时刻及最晚期限，无机器连接或 Grant。

PG、GaussDB、MySQL、TiDB、OceanBase、StarRocks、Doris 的原生只读查询及实际试读样例各验 Provider 绑定。PG 协议核 schema；MySQL／TiDB／OceanBase／StarRocks／Doris 核 database。MySQL 在实际只读事务校验默认库、SQL 词法及全部 InnoDB 表，TiDB 沿受控只读语句边界，两者用原生元数据锁绑定实际事务。OceanBase 在受信 DBA 的变更窗口约束下复用同事务逐表核验，改名、同名重建及表视图互换与查询错峰。StarRocks 与 Doris 分别在同一只读连接核对 default_catalog 和 internal 的内部普通表，源端对象替换遵守 DBA 变更窗口。Develop 不借 Manager 机器入口。交互 PostgreSQL Notebook 依 5.3；批量 Notebook、非 SQL、其他联邦 Runtime、查询导出和 DML 来源待接入，已保存结果重读／下载独立。

Spark 联邦查询的 PG／MySQL 沿同一固定操作。准备响应绑定该 Driver 实际集群、来源版本与 ReadSet；System 核原 EA 的 `spark` 受众、各引擎 read 及版本，再裁决实际来源。仅当次已准备 Driver 可在授权后读，交付前复核；Spark 算子独立。

各 SQL 引擎分批实测普通字段、全列、额外无权来源及撤权重跑。DuckDB 作为共享 Runtime，EA 只列实际来源，不填外部目标 ID／版本；首批验证 PG 普通表。MySQL、对象来源分别验证读边界与查询语义后切换。已发布服务使用定义授权。

DuckDB 目录型 Parquet 以 Meta 识别的整表为一个 DataItem。对完整 ReadSet 中每张表，以原用户当前精确或节点 Grant 裁决，按逻辑表／字段施加保护。JOIN 任一表缺权或重跑时已失权，须在打开首个文件前拒绝。Runtime 每次准备时冻结全部实际分片（含合法嵌套分区），本次只读该清单；下一次可读同表新增分片，无需另行授权或重扫。首批验证 MinIO 整表，通用 S3 限精确单文件。

Meta 保留原元数据边界摘要，单独证明整表读取边界。已发布服务按发布时范围读取，重新发布才可纳入嵌套分区。

GaussDB 隔离验收用同一普通用户、同一成功查询，撤销夹具读取权后从工作台重跑。须有新执行号、读源前的授权拒绝及无结果交付；仅测 System、超时或一般执行失败不足以验收。

PG 的 `query-read-set` 门禁验证管理员维护的索引存在时普通来源可读、多表查询任一来源无权时整体拒绝。保留独立的 `query-untrusted-ddl` 诊断及其原有失败记录，它检验不信任源库 DDL 的更强假设。

本地门禁须覆盖无权／仅元数据拒绝、混合精确与节点覆盖、JOIN 部分来源无权、根授权未来项、撤销／到期、账号及组织变化、失效执行、篡改计划、源读取前拒绝、交付前拒绝和失败清理。原生 Provider 门禁另证同名替换、临时表遮蔽、视图／函数等间接读取的处理边界；未准入的语法明确拒绝，不能用 mock 通过推定真实绑定。沿现有 Common／System／Develop 标准入口及 CI，跨服务 Hosted 需另行确认，不改变原断言或预算。

#### 5.5.5 直接授权、业务批准与明确交接

| 入口 | 谁能办理 | 签发前核验 |
| --- | --- | --- |
| System 直接授权 | 当前 Tenant User，具有 `system.engine_access_grant.create` 及当前租户引擎授权管理员资格或有效的目标引擎管理委派 | 核对有效接收方、Meta 完整边界、引擎版本、显式期限、幂等、重复关系与审计。无需 Catalog 在线或逐项直接许可。 |
| Catalog 业务批准 | 业务负责人作决定，具有独立办理 Permission 与引擎管理资格的人员提交 | System 按下述协议反查原决定并受理。两入口共用 Grant 写入和消费裁决，接收方实际读取仍按[读取时裁决](#554-逻辑资源目标与执行约束)。 |

直接许可配置、专用 Permission 及持久配置已退役；该次变更的真实运行复验待补。该次开发升级清理旧 Grant、Deny、撤销和业务办理记录，保留账号角色、引擎委托、采集资格、源数据、通用审计及任务产出的最小拒绝重放键。旧版验收仅适用其固定版本。

**数据项选择与批量办理。**

- Meta 资源树以 DataItem 为叶子，whole 容器只占一项；节点按正式祖先链与类型化路径定位。共享 `ResourceTreePicker` 负责多选、半选及递归，System 核验目标并签发。展开只浏览，搜索只改变展示；每个已选节点标明是否递归及未来项覆盖。重叠目标分别保留并提示，取消叶子不能排除节点覆盖。
- PG／NFS／MinIO 混选树按层读取直接子节点及直属项。Meta 在同租户／引擎快照按父路径过滤后计数、分页，按名称／路径搜索；使用既有身份清单机器权限与当前办理资格，跨服务前后重核。浏览不读取源引擎或触发扫描。精确项批选须取全当前层分页；未接入持续节点的引擎须取完整 DataItem 快照。超限或核验失败拒绝提交。持续节点只核验精确节点，不枚举未来叶子。
- 完整快照加载失败或上下文改变时停止提交。首次写前重核全部目标、接收方与期限，逐目标独立原子提交并展示结果。取消确认零写，已成功项不重发；失败／未知保留原编号和参数供核清。引擎状态轮询不改变展开、选择及草稿。身份变化清草稿；同身份重新认证或引擎可用性变化时重新核验。

| 环节 | 事务与恢复约束 |
| --- | --- |
| 建立依据 | Catalog 先本地持久化精确请求及待核清依据（租户、可信服务、原办理人／Membership／授权版本、目标、决定、完整参数），提交后发送。System 用独立服务身份反查后才进入本地事务，不持锁跨模块调用，不采信浏览器自报。 |
| 资格与顺序 | System 按 Principal 去重升序 → Membership／Tenant／接收组织 → Engine／委托 → 请求／精确目标取锁，等待及提交前按数据库墙钟重核。Catalog 证明确认人责任连续性；受理待核清期间，前后台均须阻止或暂缓影响该依据的责任、弃用或来源变更。其他条目、普通说明、Ready 和已有读取不受影响。跨服务时钟或短暂本地锁不足以证明顺序。接收组织允许无成员，不复制个人 Grant 或冻结受益账号授权版本。 |
| 核清受理 | System 串行决定同编号受理／关闭，结果不可改写。只读 resolve 不签发、关闭或延期；仅明确 `found=false` 可关闭，404、拒绝、超时、畸形响应均属未核清。超时、重启、过窗不能解除保护。核清与关闭校验当前调用资格，不要求原人员仍有效；未知只查原编号、原参数。 |
| 续办签发 | accepted 后前后台先查签发历史，明确未找到才同参签发；closed、已有签发或明确过窗才结束对应调度。受理核清即可解除责任保护，不等待签发。Catalog 不复制 System 状态、Grant、窗口，GET 不续办。 |

只读核清在同一已提交快照内按原请求先查签发历史。未签发时可返回 `unissued_reason=relation_exists|window_expired|closed`，无阻碍则省略；按数据库墙钟判断，过窗优先于重复关系。原因是当次只读观察，不写入失败历史；受理记录及签发记录均不证明当前可读，响应不披露其他 Grant。Catalog 展示实际原因；已有有效关系只在原窗口内继续观察，过窗终止，不覆盖、续期或新开请求。

规则写入、撤销与高风险审计同事务。绑定冲突、未找到、资格失败和依赖故障分别处理。[Catalog 受理分界与办理窗口](addp企业资源目录实现规范.md#受理分界与办理窗口) · [System IAM 数据模型](../../system/docs/IAM数据模型与迁移规范.md)

#### 5.5.6 直接批准与授权管理

- 接收方限当前 Tenant 的有效账号、部门或项目组。租户、目标、接收方类型／编号及动作唯一确定关系；有效关系拒绝重复签发，同参恢复原历史，异参冲突。期限变更须先撤再办。[办理条件与批量结果](#555-直接授权业务批准与明确交接)。
- “当前授权”合并账号的个人与当前组织来源；“全部记录”含有效、已撤销和已到期记录，撤销优先分类。历史账号条件仅匹配直接接收方。表／路径、接收方类型及身份先取交集，再计数分页；文字与精确资源筛选互斥，条件变化隔离旧响应，仅展示有权查看的名称。
- 节点记录投影路径、递归、动作及期限，数据项可说明覆盖来源。无有效来源不生成拒绝记录；查询只读、不可缓存，`rule_covered` 仅表示规则覆盖。收权见[撤销规则](#553-责任变化与访问规则生命周期)。

**持续节点范围。** 目录新建仅适用[逐目标新建授权](#逐目标新建授权与单次保存批准)。以下读取范围仅适用 `metadata_read` 和 `read`。 整引擎须显式授予递归根，旧非递归根不得升级。直属及递归节点均覆盖各自范围内后续识别的合法项；whole 容器按精确项。节点记录绑定同 Tenant、Engine、完整类型化路径及 `recursive`，逐段比对 kind、term、name；node ID 只作定位，相邻同名前缀及跨 bucket、引擎、租户不命中。

分引擎、按真实消费验收精确项、获权空节点、未来项、撤根保留独立项与到期。预览、查询和下载在读前核规则，任一实际依赖无权须拒绝，清理独立留证。

节点签发按插件路径定位：PostgreSQL／GaussDB／HighGo／openGauss／Oracle／达梦用根及 schema，NFS／FTP 用根及普通目录，MinIO／RustFS 用服务根、bucket、普通 prefix。Business MySQL／TiDB／OceanBase（MySQL 模式）／StarRocks／Doris／ClickHouse 用 `server → database → table`；MongoDB 用 database 节点、递归根及 collection。StarRocks 与 Doris 的节点及整引擎读取分别限于 `default_catalog` 和 `internal` 的内部普通表。ClickHouse 的 database 和递归根读取沿用本地普通 MergeTree 的逐表核验。System 查 Meta 子节点时传插件声明的 namespace 类型，不跨 database 匹配同名项，也不按 Infra 元数据库种类推断。

System Runtime 经统一 Meta Client 核当前 Engine、插件模型与同租户节点事实，候选树沿 `meta.node_identity.read` 按层只取普通直属节点。PG schema 接口不返回项，whole 及内部节点不列入。网页查询跨服务前后核功能权限与管理范围，写入前再核目标。缺失、不符或依赖故障即拒绝。

Infra PG／MySQL 均须约束 Grant 形态、归属、动作、期限、撤销及审计。切换先核有效 Grant 与写通道。Business GaussDB schema、FTP 目录、RustFS bucket／prefix 另验节点事实、办理、跨引擎同名及真实读取。

- MinIO 使用 `service → bucket → prefix → object`；bucket／prefix 各可分别授 `metadata_read` 或 `read`。已覆盖的新项无需逐项再签；内容仍按[完整边界](#557-dataitem-授权的统一目标契约)核实际目标及依赖。
- **Manager 可见范围。** 从个人、部门、项目组当前有效的元数据查看或读取 Grant 归集候选，核对当前目标，不枚举全部引擎。各引擎的精确 DataItem 均可显示该项及必要祖先；节点自身即使为空也可见，递归只展示范围内子节点。撤权、到期、退出组织后按剩余来源投影，最后一个范围消失即隐藏引擎，Meta 不返回无权空根。节点签发仍限已接入类型。导航不赋予同级读取或扫描权。
- **Develop 工作台。** 存储／联邦来源按相同的 metadata_read／read 可见范围过滤。固定 develop-navigation 使用原 User、既有 develop.task.read，核对来源、Meta 事实及最终规则；不授连接、内容、执行或管理权，不增角色或机器权限。纯计算 Runtime 的来源独立鉴权。失权／核验失败清除树、补全及在途旧响应，保留文本与已保存任务绑定，无权绑定显示不可用，不回退租户全量。
- **变更。** 节点只办直接授权；Catalog 本节仅办理精确 DataItem。节点范围、递归、动作或接收方变更须撤旧再办；重放及重叠来源见[访问规则生命周期](#553-责任变化与访问规则生命周期)。导航、注册和集中采集只按各自功能及范围核验。

公开入口及字段见 [System Swagger](../../system/backend/docs/swagger.yaml)。尚未识别的数据须先完成 5.5.7 的基础识别，不能把实时树选择本身当作 DataItem 授权依据。

#### 5.5.7 DataItem 授权的统一目标契约

**原生复合数据集整项授权。** 引擎以主项的 `server/schema/table` 目录路径登记一个 DataItem。Meta 确认整项事实后，使用 `layout=whole` 和 `scope={format: "native_dataset", rule_version: 1, root: 主项目录路径}`。独立办理的 `metadata_read` 或 `read` 绑定同一主项。主项指纹保持稳定，整项摘要与同路径的 `single` 摘要不同。旧单表授权不得自动扩为整项授权，整项许可也不提供逐表 SQL、直接访问子项或枚举内部对象的能力。

Meta 的元数据列表、资源树和祖先链以持久化的 schema 父链和主项表叶子定位原生复合数据集，并对同一路径核验当前可见性。文件目录型整项以相应目录节点定位。

Manager 固定 PG 预览检查允许原用户携带一项由 Meta 证明的原生整项绑定，沿用当前授权、引擎状态和字段保护。整项不与其他来源混合，不用于剖析、委托或普通 SQL。

每次读取由引擎插件证明当前专属组成并在业务读取前检查可读性。合法更换的专属成员随主项生效，脱离的成员立即退出。无法确认当前归属、存在歧义或缺少必需成员时拒绝。引擎内部维护目录仅随操作使用，外部独立业务表仍须单独核权。通用授权链路只核对主项、当前 Grant 与请求操作，插件负责解释系统表、类型及 SDK 关系。原有撤销、到期及交付前重核规则不变。

**NFS FileGDB 整项授权。** basic scan 确认后，`.gdb` 根目录对应一个 `item_type=file` 的 whole DataItem。其唯一范围为 `scope: {format: "filegdb", rule_version: 1, root: EngineCatalogPath}`。Tenant、Engine、DataItem、规范根及格式规则决定摘要，合法新增子表／要素类沿用该范围；改根、改格式或范围外资源不能继承，不枚举内部文件、另签子表 Grant 或接受外部 refs。内容边界的 scope、native_target、file_composition 与元数据专用 metadata_target 四者互斥。

授权候选树及搜索消费 Meta 身份清单，未知格式显示识别状态。Manager 父项只展示 Meta 索引；实际读取子表（含内部工作流）仍按当前用户核验整项 Grant、功能权限与 Security。拒绝、撤销和到期沿用统一规则，签发和真实读取分别验收。

Meta 提供当前身份、布局、规范入口、组成及识别状态；System 只保存最小获批绑定、Grant 及审计，不跨 schema 查 Meta、探测格式或复制 whole 清单。签发和消费统一沿[共同核验](#554-逻辑资源目标与执行约束)。

[授权资源描述契约](addp元数据扫描机制规范.md#授权资源描述契约)定义最小 Meta 投影，可表达 PG／MySQL 普通表、MongoDB 集合和已准入的文件组成。不得跨类型或 namespace 复用批准；未接入的布局或消费者不从详情、Catalog 变化或浏览器描述推断支持。[实测范围](#九实施范围与验证)。

**精确与节点范围。** 精确项签发绑定获批摘要；布局、规范入口或组成约束变化须重新批准。节点 Grant 按[持续节点范围](#556-直接批准与授权管理)核当前完整组成，允许范围内合法新项。

**NFS KML／KMZ 预览。** 经 Meta 确认的 `container + single` 文件使用唯一必需主 `container` 成员签发精确 DataItem `read` Grant。只接 NFS，目录 Grant 可提供元数据导航，不能作为这两种格式的内容读取依据。父容器与图层共用原件 Grant，Manager 每次打开或翻页都在请求 GeoPython 前和内容交付前复核当前原用户。仅元数据时交付最小投影，撤销唯一 Grant 后目录导航和预览按剩余有效关系裁决。GeoPython 继续校验实际文件，只读取符合单文件规则的原件；该授权不新增下载、工作流或异步读入口。

**NFS NetCDF 预览。** Meta 根据已提交的完整扫描事实确认经典 CDF 或受支持的自包含 NetCDF-4，生成以唯一必需主 `container` 成员为边界的精确 DataItem。文件内容 Grant 仅适用于该 NFS 叶子，目录 Grant 可提供元数据导航。Manager 在初始容器、普通切片、三维剖切及交点读数的内容 Provider 前和交付前复核原用户；仅元数据时交付最小投影。切片仍核对源版本及现行原值保护。NFS 原件下载和其他存储引擎沿用各自既有准入。

**MinIO 多分片 Parquet 预览。** Meta 对独占根内的数据集登记一个 `table/parquet/whole` DataItem，并出具独立的整表读边界。System 的直接授权使用该项的指纹与整表读摘要签发精确 `read` Grant，由既有管理员办理。该范围按 Parquet 规则读取根内的合法分片，新分片沿用同一项 Grant。其成员、相邻路径和一般目录读取不由此获得各自的授权。当前精确读 Grant 支持同项元数据可见，`metadata_read` 继续按独立元数据边界签发。

Manager 预览绑定已选 Meta DataItem 和该项根路径。每页在枚举分片、打开源数据前以及向浏览器交付前，经既有当前用户来源观察核对精确整表 Grant，并沿用 Security 的表格保护。拒绝整页且无部分数据。此准入覆盖 Manager 的表格预览，其他消费者仍按各自来源契约。

原生 single 候选须由统一 Meta Client 证明识别完整、类型化目标与实际读取一致，同名碰撞即拒绝。[读取时裁决](#554-逻辑资源目标与执行约束)。

**精确原生对象。** basic 证明 `object + single`、完整 service／bucket／prefix／object 父链及一致的 `storage.physical_path`。CSV、JSON、Parquet、文本、PNG 使用 `native_target`；refs 可省略，显式 refs 只能是与全名一致的必需主 `main`。TIFF、GeoJSON、模型和带依赖的项沿对应组成规则，未知格式不准入。摘要绑定精确物理身份，不冻结内容版本；沿用 catalog_path／fingerprint／boundary_hash，不覆盖兄弟或未来对象。

RustFS 首版只按上述精确原生对象和 GeoJSON／TIFF 的既有完整组成进行同步内容预览；存储流限定 single DataItem 的主对象，以当前普通 User 调用既有 current-source 读取观察，并在存储事实读取及内容打开前分别重核，不以资源票据读取源内容。有效的精确 Grant 或覆盖该对象的节点 Grant 均可满足读取判定；组成附件不单独开放。模型转换、COG 生成和其他后台执行用途另行核验。

精确原生对象的无组成 `native_target` 只允许 `independent` 签发；完整文件组成继续接受既有 `independent`、`upload_creation`、`task_production` 来源，各来源仍受自身办理及原子结果约束，不因原生对象接入而缩减或扩大。

**模型文件组成。** 主文件决定身份；`model_3d/gltf` 为 multi，manifest 主项，buffer／image 编号各自唯一。其他已准入单体模型为 single。使用 Meta 确认的格式和布局，不按文件数猜测。成立的规范字节和摘要继续用于比对。

`FileCompositionBoundary` 仅含 format 和完整 refs。每条 `FileCompositionRef` 含 `target: EngineCatalogPath`、role、required、primary，恰有一个必需主项。同一 Engine、同一文件／对象路径模型，只在主项父范围内按原名及大小写逐一核对；不得穿越、引用外部 URI、混入目录或矛盾重复。工厂深拷贝、按路径排序并合并完全相同的引用；可信 wire 须预先规范、唯一且完整，1–200 个文件。

摘要绑定格式、layout、路径、角色、主入口和必需性，排除大小、内容哈希及时间。已确认成员共用整项授权，父目录不纳入。事实、Grant、EA 和真实 I/O 分别验收。[授权资源描述契约](addp元数据扫描机制规范.md#授权资源描述契约)。

**ENVI。** NFS／MinIO 的 `media/envi/multi` 限同目录 raster＋必需 header；Manager 原件与 COG 共用两项绑定。模型、旧单文件和 SKP 各走独立准入。

COG 的独立 `ManagerFileReadScope` 用途为 `raster_cog_generation`。`raster-cog-file-config/v1` 冻结任务及 Engine 版本、完整组成和 target／raster／cog／result。普通 User 手工根签发，Manager Runtime 消费同一 EA，要求 `manager.derived_artifact.create`、`manager.data_item.read`。不可借模型目的或旧 EA。System 前向扩展组成 SQL 约束及 pending 触发器，不回填旧 Grant；原件及 ready COG 仍用当前 User 核同版完整组成，不接受票据。

Manager 按清单从 Business 逐文件读取，由同一精确暂存器送入 GeoPython；Runtime 不持 Business 凭据。PUT 前在 COG metadata 的有限 `source_inputs` 记录两份 Infra 对象，位于 `temp/raster-input/tenant_<id>/<execution>/attempt_<n>/<preparation>/`。成败均按文件清理、留日志，未知 PUT 保留 watch，execution 失败不证明写入已停。物理清理复用受管成果冻结、目标 hold 和一次性效果，拒绝未收敛 writer，不整目录删除；临时桶未版本化，temp 七日过期。缓存按 header、raster 各自 SHA256 定版，与授权组成摘要独立。

| 布局 | 授权范围 | 正常内容变化 | 不得自动继承的变化 |
| --- | --- | --- | --- |
| `single` | 一个原生表、文件或对象对应一个 DataItem | 增加行、同一入口内容更新 | 借单项许可读取其他对象，或改认更大组合 |
| `multi` | 主 ref 与明确相关 refs 组成一个 DataItem，例如 Shapefile | 原批准组成约束内的成员更新 | 用部分文件许可拼出整体，向范围外追加 refs |
| `whole` | 格式／引擎认定的整体 scope，例如 OSGB Scene、栅格镶嵌 | 既定合法范围内新增 OSGB、TIFF、瓦片 | 换 Engine／根范围、扩大组成规则、引入范围外资源 |

**批准与复核。** 确认时核主 DataItem 与预期摘要；System 独立向 Meta 取完整 `file_composition`。成员 ref、旧单文件 Grant 或浏览器清单均不能批准完整组合。受管模型另比对 `expected_source` 的冻结组成与 Engine 版本；对新边界的 Grant 不能放行旧请求。历史查询及撤销无需重取旧 Meta 组成。

**选择与格式。** System 共享选择器展示当前主项、完整 Meta 清单、接收方及期限。精确模型直接批准限 FTP／NFS／MinIO 上 IFC、3DS、DAE、OBJ、STL、自包含 GLB、静态 glTF 和 Binary 7400 静态无贴图 FBX。独立纹理不可作模型，FBX 不可追加贴图，SKP 待严格组成准入。Catalog 文件办理、任务成果初始授权及真实页面分别验收。

**glTF multi。** basic 以已观察范围的 manifest 与依赖证明 `composition_complete`。批准、EA 和三个原件出口共用该边界；Manager 重核获权 manifest，按原名原目录暂存并用 `gltf_to_glb` 生成自包含结果。ZIP 仅交付原 manifest 与全部已确认外部依赖，内嵌资源仅校验。拒绝缺员、变化、越界、可观察链接、远程 URI 与未知扩展。NFS 逐级无链接；FTP 限账号根及严格 MLST，服务端解引用链接未能证明识别。各 profile 与实测分别核验。

**组成与预算。** 规范 JSON ≤64 KiB，完整事实／Binding 信封 ≤128 KiB，工厂、wire 及 Client 超限即拒绝。whole 的动态成员与关联引用由实际读取端约束，禁止穿越、越界链接或外部引用。依赖独立 DataItem 须另行核权，缺权不得裁剪后交付。

**基础识别。** 注册仅提交立即 basic。可信身份／组成缺失或可疑时，显式限定补扫再签发；树展开、GET 和读取不暗扫。扫描独立核资格，Worker 依冻结范围复核。basic 允许必要的有界 manifest／header；内容增强归 deep，统计与内容版本不作边界依据。[元数据扫描机制规范](addp元数据扫描机制规范.md) · [探测器规范](addp数据项探测器规范.md)。

**执行与失败。** 按[共同核验与真实读取](#554-逻辑资源目标与执行约束)分辨未识别、待刷新、源不可用、无许可和依赖失败。原生 SQL、文件 URL、分页和动态瓦片须用并发测试证明裁决对象与执行对象一致。Meta 故障阻断无法核验的签发／读取，登录、IAM、引擎登记 Ready、历史查询及合法收权独立。

**待接入。** 列／行授权沿同一 DataItem 约束真实查询与内容出口，含属性及空间条件。条件组合、边界版本及引擎支持待确定，不预建 DSL。

##### 文件组成的消费与交付

所有出口沿已提交的 DataItem 身份、layout 和主项／完整 refs 核权；格式处理不全即拒绝，不自行枚举或重组。

Manager 交互分割要求当前普通 User 的读取裁决。JPEG 沿单文件边界。TIFF 唯一必需主项为 image，无辅助时 single，有任意辅助时 multi。完整保留 world_file、crs、header、auxiliary_metadata、overview、mask 的精确路径及 required 标志，遵守同引擎、同类型父目录／prefix、唯一路径顺序及传输上限。layout 不符要求 Meta 刷新；plain_tiff／geotiff／cog profile 不决定身份。

外置 .msk 仅扫描发现时登记，登记后即纳入完整读取与版本；缺员须刷新并[重核边界](#557-dataitem-授权的统一目标契约)。未知定位保持未知，single 无 refs 沿单体表示，显式 refs 须完整。System 核 read 与 expected_source，metadata_read 禁传像素。TIFF 与 ENVI 用同一 COG 目的，组件分别绑定 storage.content_versions、raster.content_versions，组成摘要不代替内容版本。定位、解码、真实页面及缓存分别验收。

Manager 用统一 Meta Client 按精确指纹批量读取已提交组成，`meta.authorization_facts.read` 增配至 `tenant.manager_runtime`。不枚举、读内容、补扫或访问 System 专属 revision／节点清单；机器投影不视为用户许可。[授权事实接口与预算](addp元数据扫描机制规范.md#元数据身份与授权事实接口)。

##### Meta 集中采集权限与范围（已确认）

**人员与服务身份。** 首期 PG 集中计划以 `scope.type=engine` 的 ScanTask 为单位。创建、修改、手动执行、启停定时及取消，均核对当前 Tenant User 的对应功能 Permission 与目标引擎管理范围；换引擎或扩大配置须核对新范围。basic／deep 条件相同，不消费个人 DataItem Grant。采集成功不授予结果查看或内容读取权。引擎注册后 Console 即时 basic 也须核验注册人，默认不开定时。

- **调度。** 配置归租户，按稳定范围只保留一个启用的 basic 定时计划；创建人失权不自动停用。审计保留创建、修改与触发主体。只接受 Meta 手动或自身定时触发，拒绝 Orchestrator TaskProvider 借用此资格。Meta Runtime 使用本租户任务与冻结计划，不保存人员令牌。
- **取消。** 停定时只截断后续排队。PG basic 单次取消另需显式 `meta.scan_task.cancel` 和管理范围；TaskProvider 仍为 `supports_cancel=false`。未领取经并发排除后用 `CancelUnstarted`；在途持久登记取消，下一次 `EngineCatalogProvider.ListChildren` 前重核，实际停止才终态。已放行枚举可完成；取消、配置变化、删除、失租或故障阻止新读。[集中采集范围与读取控制](addp元数据扫描机制规范.md#集中采集权限与两种范围语义)。
- **Manager 局部刷新。** PG／NFS 取扫描执行功能、点击范围与当前有效元数据或读取 Grant 的交集。空范围拒绝，Worker 只在冻结范围内复核当前来源。引擎根与列表刷新不触发扫描。不得清理范围外兄弟、标记整个父节点成功或泄露隐藏项。按钮、进度及详情沿同一范围；样本、正文及统计另查读取权与 Security。[交互刷新](addp元数据扫描机制规范.md#manager-授权范围刷新)
- **升级与验证。** 旧逐任务批准表、API、权限与页面退役；保留审计、任务与执行史，不据旧记录增权。停旧定时并由 Meta 停实际执行，记录原因；任务 1 保留停用，恢复须显式操作。PG deep 先闭合结果出口。越权、租约、任务变更、取消及清理走[集中采集专项](testing/scenarios/授权与共享.md#pg-basic-集中扫描)；[旧资格验收](testing/evidence/数据保护与执行血缘历史证据.md#meta-采集资格验收导读)限原版本。

#### 上传新数据初始使用权

NFS 上传回执、限定识别、签发及续办已落地。2026-11-09 Hosted 覆盖新建、覆盖、撤销后重放、子扫描唯一性及失败清理。正式上传无追加操作；其他引擎不沿用该证据。[上传新项初始授权场景](testing/scenarios/授权与共享.md#nfs-上传新项初始授权)。

上传与[任务产出](#558-任务产出数据与初始使用权)都要求 Owner 证明原人、Tenant、Engine 版本和实际新建提交，Meta 确认逻辑新项，System 按[共同核验](#554-逻辑资源目标与执行约束)裁决并查同一目标历史。覆盖、追加、同名重建、部分上传、重扫及新增 Meta 行均不能另授已有项。成功或明确拒绝只恢复原结果，撤销、到期不复活。初始 Grant 无需接收人持有管理权限，也不授分享、再授权、写入、DDL 或永久作者权。

- **回执。** Manager 写前保存可信原上传者和精确目标，仅将 Provider 确认成功的对象列入不可变回执。必需成员须全部来自同一次成功新建；预查无对象或浏览器自报不足。
- **限定识别与签发。** Manager 凭 `system.engine_access_initial_grant.execute` 办理。仅 Meta／System 运行身份用 `manager.upload_receipt.read` 反查本租户回执；固定 Manager POST 只扫本次完整组成，可限定重试，不要求上传者先持新项 Grant。System 凭 `meta.task_provider.read` 读识别事实，不借 Transfer 身份。
- **结果。** 可靠身份与组成才准办理。已接入读取的格式仅签一条 `read`（含元数据）；CSV、普通文档等内容未接入时仅签 `metadata_read`，后续接入不自动升级。绑定 `upload_creation`、上传 UUID、原上传者、机器签发者及精确项，终态、Grant 和审计原子提交。期限 `until_revoked`；成员关系及 Security 继续约束读取。
- **失败与清理。** 上传、识别、签发分别反馈，保留业务文件，不用会导致上传自动重放的认证错误。清理只限当次临时文件、租约及夹具；服务故障不撤业务 Grant。

#### 5.5.8 任务产出数据与初始使用权

##### 生产者与办理单元

每个生产 Owner 一次登记固定 Service Client、最小回执路由、执行权限及证据适配，算子复用同一签发链。机器身份、Runtime Role、人员分配及数据 Grant 分开；不接受自报 Owner 或回执 URL。

每份已提交独立成果均可办理，父失败、取消或超时不改已确认提交。未知、未提交或组成不全不作为成果；失租后只按原 operation 核清，旧 attempt 不补写公开成功或重发写入。临时导出、缓存与内部结果按 Owner 读取规则处理。

产出另绑定 execution／attempt／operation、原 result 及实际读取来源。识别、签发及失败按[续办与限定补扫](#续办终态与限定补扫)分别记录。

替换固定 Transfer／PG 分支和调用方须前向迁移保留历史，权限、Swagger、Make／CI 同批交付。验证跨 Owner／Tenant、部分成功及父失败续办、多成果防重、撤权重放和丢响应；旧 PG／NFS 证据仅归原切片。

PG 普通表首次新建的 Transfer 切片已验证 basic 补扫和初始 Grant 各一次、Manager 实际读取、旁观者拒绝、撤销源授权后成果独立可读、撤销成果授权后拒绝。System 终态核清与 Transfer 后台续办另有 T1／PostgreSQL T2。该次 T4 范围限 PG 普通表；Develop、其他引擎、multi／whole 及未知来源成果分别验收。[验收证据索引](testing/验收证据索引.md)

| 结果形态 | 授权处理原则 |
| --- | --- |
| 执行内部结果、临时导出 | 按实际 owner 的结果读取规则控制，不伪造 Meta DataItem，不把执行归属或临时下载许可转成业务源 Grant |
| 新建独立业务 DataItem | Meta 确认身份及完整内容边界后，按实际来源向可信发起账号办理初始只读；签发前不视为可读 |
| 覆盖／追加已有 DataItem | 继续适用该数据项原有规则，不因本次写入新增发起人特权；授权边界改变仍按 5.5.7 处理 |
| whole 合法范围内增加成员 | 不当作多个独立新项反复授权；既有 Grant 只覆盖原先批准的合法组成范围 |

任务来源记为 `task_production`，原人类发起者与机器签发者分别留痕。沿普通 Grant 读取、查询、撤销；其他接收人另办直接或业务批准。

##### 接收人与初始期限

首次签发按完整实际 ReadSet 定期限：每一源取有效个人／直接组织、精确项／节点来源中可连续读取的最晚截止，受成员资格约束；再取所有必要来源的最早截止。仅全部长期才用 `until_revoked`，其余用 `at_time`。缺权、未知或已过期拒签，重试不顺延。

**已证明无业务读取来源。** 真实执行证明无已有业务读取（如新建空表）时，可向可信发起人签 `until_revoked` read。仍核创建／写权限、首次提交、目标历史及 Security。空集、null、配置推断及缺证不足；上传、私有导入及外部输入各核专用来源。

**无可信人员来源。** 平台或服务任务保留成果和限定识别，后续显式办理，不自动给个人或全租户读权。接收人只取 Owner 持久化的可信执行来源，不取请求自报、维护人或 Runtime 身份。用户配置的定时任务每次固定已验证的任务授权主体。

生产 Owner 用共享 client 提交可信事实，不预登记未来成果，后台不保留 User Token。

来源只取同一实际 Provider 读取会话的 `ReadSessionEvidence`。PG Transfer 在同 attempt、同目标提交时冻结 ReadSet，缺证留 null。配置、血缘与事后目录不可补证，不为授权重读或更改原写入。

**Manager 私有 Shapefile 导入。** 仅限同 Tenant 上传者本人发起 bounded Transfer，首次执行真实新建、提交一张 PG 表。私有暂存不作为 Meta 项或 PG Grant 的 ReadSet。Manager 完整写入后记录上传编号、租户、上传者、一次绑定的任务及各成员 SHA-256；Transfer 实读逐成员核验，在同租约提交时冻结上传身份和清单摘要。主文件、路径、配置或旧回执不能补证。

System 按原回执比对上传者与发起人、完整私有来源、首次 PG 新建及 Meta 边界，事务核成员、执行资格和目标历史后只签该人该表的 `until_revoked` read。暂存清理不影响成果 Grant；既有项、历史批准、错配、缺证或成员失效拒签。

##### 首次新建与真实提交

新建取真实操作证据；已有目标的 replace 删表重建仍是覆盖，授权接入不改变写入策略。

| 事实 | 权威及要求 |
| --- | --- |
| 执行来源 | 任务 owner 已验证、持久化的 Tenant、执行编号、有效 attempt／lease 及完整人类发起主体；不接受前端自报或仅用 `triggered_by` 推导 |
| 写入前目标与实际操作 | 引擎 Provider 的真实执行证据，须区分首次新建、覆盖／复用已有目标和无法证明；删除前的已有目标事实不能被后续建表、扫描或重试覆盖 |
| 成果提交 | 同一次实际写入的成功提交事实；行数、进度、目标 locator、会话打开成功或生成提交标记的接口存在，本身均不足以证明首次新建 |
| 数据项身份与边界 | Meta 基础识别结果与本次实际提交目标一致，且完整性和授权边界可核验；不是以扫描结果代替写入事实 |
| 存量与签发状态 | System 核查同一逻辑目标的已有 Grant／撤销历史及原办理结果；不以物理表重建、新 Meta 行或新请求编号恢复旧许可 |

**首次创建与并发。** PG 缺表走无 `IF NOT EXISTS` 的原子 CREATE，不先删。抢先同名创建即冲突，不复用。预查或协作锁不能证明新建；写事务开始及提交前核精确路径及创建归属，schema 改名／迁移即失去证明。不加父 schema 锁，不保证任意外部 DDL 或跨目录原子性。

**原写入证据。** 每目标记录 `pending`（Tenant、执行、attempt、重试来源、目标）、`prepared`（实际准备）、`committed`（完整写入成功）。断连或结果未知须核清原操作，保留 `retry_of_execution_id`，不初始化、重放写入或据现状补证。

私有事实按当前有效 lease 串行写入，锁等待后重核；旧 attempt、普通 metadata 和终态更新不能覆盖。阶段顺序由持锁更新保证。各阶段保留平台库首次登记该事实时的时钟采样，校时回拨可使后续采样早于前一阶段。相同事实重复登记保留原时间。不进入用户详情或 TaskProvider。

**PG 回执。** `GET /api/v1/transfer/runtime/executions/{execution_id}/production-receipt` 仅同 Tenant 的 `addp-system`／`addp-meta` Service 可用。`transfer.production_receipt.read` 仅属 `tenant.system_runtime`／`tenant.meta_runtime`，不可委托或定制。共享 TransferClient 按原 UUID 收同 attempt 的目标、准备、提交时刻、重试关联及可信人员（若有）。已提交事实独立于父终态；未提交／矛盾无回执，未知人不取 triggered_by。无连接、凭据、内容、期限；用户 DTO、TaskProvider 和 Transfer 的 Meta 权限保持原契约。

**System 准备边界。** 事务外按 Tenant 和原 UUID 反查回执，核实际提交目标与 Meta 完整 single 路径相等，前后查真实 Engine 生命周期和聚合版本；不拆原生名称或用 full_name／指纹代替。缺证、待刷新或依赖故障拒绝准备。

**PG 业务来源准备。** 非重试的首次执行须证明 created、原可信人及非空完整 ReadSet；逐项核已准入源 Engine 版本与 Meta 边界。RustFS 限[单对象 Parquet 导入](#525-transfer-单对象导入执行授权)。短只读快照核来源规则、执行资格和目标全部批准／办理／Grant 历史（含撤销、到期、旧边界）；未知源不进入查询。准备不签发、不冻结期限，正式事务仍按统一锁序复核。

**物理新建与逻辑身份。** Provider 须证明从实际创建至写入提交归属同一操作；准备与写入会话分离时还须排除期间替换。创建、写入或提交未知，不得用事后目录补证。原生对象标识只供执行内部证明，不进 Grant，不改业务列或注释。

提交即释放表锁，识别和签发不跨库持锁；不新增两阶段提交、补偿撤权、业务台账或 DDL 触发器。仅已证明同一逻辑项及原边界的同路径重建可继续核原事实，首次新建仍按真实写入认定。[逻辑目标](#554-逻辑资源目标与执行约束)。

首次签发按[共同核验](#554-逻辑资源目标与执行约束)复核当前源、目标与全部历史；有效来源期限依上文计算。创建／提交断连、不可变回执及唯一写事务分别验收。

PG 私有 `transfer.target-production/v5` 和共享 `transfer.production-receipt/v5` 冻结 `created_and_committed`、`target_engine_version`。版本来自同次实际 Engine 解析并随准备冻结。仅 Provider 证明同一写会话 `committed + created` 才可为 true，在有效租约下与首次提交时间、实际 ReadSet 一并保存。System 准备初始来源要求 true；重放须匹配全部冻结事实，false 或旧版证明不得据行数、准备状态、普通提交或当前版本补全、升级。

DataItem 来源的 ReadSet 与实际读取的 Engine 版本一起冻结。按 Engine ID 升序去重、覆盖集合完全相同，同一引擎不得混用版本。Transfer 从源连接解析响应取版本并随提交冻结；Develop 从实际受限读取会话取版本，与原节点 ReadSet 和 Runtime manifest 同事务保存。System 在准备、签发锁内、提交前逐项比对源与目标版本。缺证、重绑或版本变化不转移资格，不用配置、当前版本、旧 scope 或血缘回填。

签发仅接已支持的原生 PG 与 NFS 文件路径；文件绑定完整 FileComposition，whole／metadata-only 不签 read。Develop Supervisor 用原 operation 原子保存发布结果和待办，未知先核清原终态，再续办原引用，不重算、重发、换号或改父结果。

##### 续办、终态与限定补扫

**待办与终态。** 已提交产物保留。识别未就绪、依赖故障、断连、缺字段或未知响应仅按原键核清、续办；不算业务拒绝。权限不足、已有批准／授权历史、非首次新建、证据矛盾或来源到期明确拒绝。终态只同参恢复，不重开、续期或复活；管理员仍可新办直接批准。

Transfer 在原租约下首次记录 bounded 执行的 v5 新建提交证明时，同事务初始化 `initial_authorization`，不回填存量。仅存投递状态、有限退避进度、封闭原因码和原 Grant 引用。注册有效的 Worker 领取后释放数据库锁，先核清、再办理；正常自动扫描共用成果识别入口，仅收到正式 pending 才请求 Meta 精确补扫。无可信人员的成果也可续办识别，但不生成人员 Grant；部分人员事实不能记成无人。暂时失败保留原物理成功，退避 30 秒至 5 分钟；终态停止，旧领取不可覆盖。不得改写任务、业务成果或私有产出证明。

**办理键与机器入口。** `Tenant + producer_owner + 原 execution UUID + 原 result UUID` 唯一。终态仅 `issued / denied`：前者与唯一 Grant、审计同事务提交，后者仅存封闭原因及裁决时间，暂时失败不设终态。`task_production` 分别绑定原执行、机器签发者及历史人类发起者，无须人工直接许可。

`GET/POST /runtime/initial_production_grants/{producer_owner}/{execution_id}/{result_id}` 无 body／query。登记 Owner 的 Tenant Service 凭 `system.engine_access_initial_grant.execute` 仅办自身成果；不按请求自报接入，权限不向人、租户自定义角色或通用 Grant 开放。Transfer 单成果用原 execution UUID，多成果用原持久操作身份。前向迁移只映射历史单成果键，保留终态及 Grant 编号。

**限定补扫。** Transfer 首次扫描提交失败时，Meta 经统一 client 反查原回执，只 basic 识别其中精确首次新建 PG 目标。保留可信人员与直接父 UUID，不复制 Token 或 EA，不扩大至父目录、兄弟或其他执行。普通自动扫描仍需原父 running。[首次 PG 成功产出补扫](tasks/生产来源与产物扫描.md#首次-pg-成功产出补扫)。

登记 Owner 的同 Tenant Service 凭 `meta.scan_task.execute` POST `/api/v1/meta/runtime/productions/{producer_owner}/{execution_id}/{result_id}/basic-scan`；System 凭 `meta.task_provider.read` 从同路径 GET 实际身份与逻辑新项证明。并发或丢响应恢复原扫描，失败沿 Meta 显式恢复且不记授权终态。依赖不阻塞启动／Ready。[冻结新项证明](addp元数据扫描机制规范.md#已提交成果的冻结与新项证明)。

**签发后独立读取。** 来源 Grant 或组织成员关系的后续变化不级联撤销、续期或缩短物化成果 Grant。读取仍核成果当前 Grant、功能权限和 Security，来源要求的保护继续生效。视图与实时查询仍须核实际完整 ReadSet。

T1／T2 核真实新建证据、同源取最长／多源取最短、有限与长期混合、成员期限、签发唯一性、拒绝及恢复。T4 核实际产出→识别→签发→读取→撤销，含来源撤权后成果独立、失败清理和拒签不重跑。范围按[固定证据](#九实施范围与验证)认定。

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

### 8.1 集合检索的候选鉴权与续查

检索者须有 `manager.search.execute`。接受当前 Tenant 的第一方／OAuth User，或绑定原 User、Client、AgentRun、ToolCall、唯一 manager audience 和唯一 data.search Scope 的委托。仅有 metadata_read 时，关键词只匹配 `name/full_name/fields.name`，返回安全身份、定位及搜索服务实际命中的字段名与高亮，不返回完整结构或按类型、注释、表达式、样本、值匹配。正文、摘要、内容向量及其他内容衍生字段要求当前 read 和 Security 保护。授权筛选先于融合排名、计数及分页，无法核验则整次失败。

**适用范围。** Manager 页面及 Agent 使用同一候选裁决链。该接入有本地 T1–T3 和隔离原生引擎门禁记录，当轮未重启服务或运行真实身份 T4。单项预览、下载、扫描及其他模块的集合查询沿用各自入口。

候选的可见、可读由 System 一次裁决，按[共同复核](#554-逻辑资源目标与执行约束)核 Meta 身份和当前来源；Manager 负责召回、分页、安全投影及 Security。索引不复制 ACL、组织或许可。

**召回先行，裁决随后。**

1. 在当前 Tenant、可选 Engine 内取有界批次；不枚举全租户文档或 ACL。工作量随相关候选变化，宽泛查询或低授权命中率无固定时延保证。
2. 保留元数据关键词、内容关键词、向量的真实命中依据，按 DataItem 去重，沿 System → Meta 批量核验。内部只携带身份、投影版本、来源和排序依据；授权前不泄露资源、内容、高亮、分数、候选数或剔除数。祖先及引擎事实仅在当次复用。资源缺失按逐项语义处理，依赖失败、响应缺项或协议错误使整次请求失败。
3. 元数据可见项必须实际命中白名单字段；内容命中不可降级展示。投影须匹配已核验身份，陈旧索引不授予读取权。首批无权或不足时继续取数；预算、引擎窗口或超时均不证明耗尽。

**续查状态与不遗漏约束。**

- 页面按游标续查，仅计已交付数。空批可续；全部来源及待交付缓冲用尽才结束。
- 不透明游标绑定主体、Tenant、查询、Engine、检索／模型版本和排序。失败不推进，不接受自报底层位置，不传凭据、许可或隐藏项。
- 每次按当前凭据复核待交付项，观察依据与交付规则见下文；新授权或新数据用新查询发现。

**排名与窗口。** Manager 在过滤后的关键词流与向量流上做单遍增量 RRF。只有能证明后续候选无法改变的前缀才可交付。底层位置、当前凑满一页、关键词 maxTotalHits 或向量 Top-K 都不能证明排名稳定或已经耗尽。不得扩大 Top-K 反复重查、静默关闭向量或退回分批排序。算法及同分规则见下文，页面与 Agent 接入见 [Manager 检索消费](../../manager/docs/向量化能力说明.md#检索消费)。

**检索限制。** Meilisearch v1.54.3 的 260 项夹具在窗口 100 后 offset 返回空；删除已读首项再按旧 offset 跳过原第 32 项。排除已读 ID 的成本随结果增长。零预算时成功响应也可能含 `_rankingScoreDetails.skipped`，因此须逐段证明排名完整。

向量用精确 cosine distance 和稳定身份续查，阈值固定，Top-K 只限批量。pgvector 0.8.0 的 3 万行 T2 中 9,870 项与完整排序一致，第 1、11 批均扫描全 3 万行。精确可续读，成本下降、ANN 耗尽和跨请求快照未验；当时开发库为 0.7.0。

文档依据：[Meilisearch Search API](https://www.meilisearch.com/docs/reference/api/search/search-with-post)、[Pagination设置](https://www.meilisearch.com/docs/reference/api/settings/update-pagination)、[固定v1.54.3预算耗尽排序逻辑](https://github.com/meilisearch/meilisearch/blob/v1.54.3/crates/milli/src/search/new/bucket_sort.rs#L183-L219)、[固定版本响应中的内部degraded字段](https://github.com/meilisearch/meilisearch/blob/v1.54.3/crates/meilisearch/src/search/mod.rs#L1422-L1426)、[pgvector索引与召回说明](https://github.com/pgvector/pgvector#indexing)。能力探针、完整输出与EXPLAIN保存在操作系统临时目录；本节记录可复核结论，不把临时探针当作已接入CI的产品回归。实施时须将最终路线对应反例纳入现有标准T1／T2及其CI自动发现。

**关键词候选流。** Manager 分配索引内唯一、不可变的正整数 `search_ordinal`。更新复用序号，删除不在本世代复用，同名索引重建保留登记。序号仅用于遍历。关键词按以下顺序生成完整流。

1. 对当前 Tenant／可选 Engine 的根范围先作有界探测。精确计数等于实际返回数、不超过 S 且所有命中排名完整时，直接使用。否则按序号划分互斥区间 `j*S < search_ordinal ≤ (j+1)*S`。初始 S=512，须满足 `S+1 ≤ maxTotalHits`；内部请求 `page=1,hitsPerPage=S+1`。每段验证世代、序号、精确计数与排名，空段须确认精确计数及返回数均为零。禁止静默截断或用影响集合的 distinct、额外阈值。
2. 元数据只搜 `name/full_name/fields.name`，内容沿全属性搜索。各段以真实 `_rankingScore` 降序、序号升序排序，不舍入；跨段归并后，关键词分数相同时内容来源优先。所有段取得有序段首或证明确实为空后，才交付全局首项。跨段同分顺序以稳定序号为准。每批按 DataItem 去重并交由 System 核验动作，仅有元数据权的项从元数据命中流接纳，具备 read 的项从内容流接纳；同一身份只排名一次，正文命中不能充当元数据命中。使用授权后的有效名次计算 RRF。[相关性评分说明](https://www.meilisearch.com/docs/capabilities/full_text_search/relevancy/ranking_score)
3. 只保留活跃非空段首 Q、固定 L 个完整段及缓冲 B，空间为 `O(Q+L*S+B)`；缓存淘汰不推进位置，可按同版重读。宽查询的首批可能需要访问全部段，固定首屏延迟未经证明。可用非融合 multi-search 批送，仍须逐段验证。Manager 工作预算耗尽可返回空批和游标；引擎排名含 `skipped` 时只可细分原段、完成排序再归并。细至单序号仍不完整则报告依赖失败，检查点不推进。
4. 投递、删除、清理与设置均推进可观察索引版本，启动 epoch 不足。序号登记与投递同事务，先隔离新读，实际回执及序号覆盖确认后开放。仅在原查询、材料、授权依据一致时续查，版本 CAS 与重放按后文。

**单遍增量 RRF。** 关键词与精确向量流共用以下交付规则。Meilisearch 1.54.3 的分段探针以 W=100、S=64 验证 7 类查询的完整顺序，覆盖第一个窗口之外的候选。35 项探针通过仅验证引擎假设。

- 查询建立时固定参与来源，任一依赖故障均失败。只用已授权的唯一关键词流、向量流；沿用常数 60、归一化及 float64 运算顺序，不额外舍入或用 epsilon 合并。分数降序，同分先有关键词者，再按 DocumentID 字节序。
- 按会话与 DataItem 唯一保存两路有效名次、完成标志及必要排名状态；区分未知与确定缺席。已确定两路贡献的 ready 项用完整排序键，其余两类各按已知有效名次排序。每项只占一个可删除的活动条目；内存仅保留工作集、输入缓冲和当前／上一交付批次，不保存 Token、Allow、名称、正文或高亮。搜索历史的既有 PG 写入独立于该工作集。
- 已取得两路有效名次 p、q 时，未见项上界为两路下一名贡献之和；单路项上界为已知贡献加另一路下一名贡献。按同一归一化函数比较各类队首：ready 头须严格超过所有未知上界才交付，相等继续取数；已完整的 ready 项之间用完整同分键。另一来源贡献未定时不输出最终分数或来源。
- 来源耗尽后按有界工作量将未知转为确定缺席；转换期间保留续查位置和保守上界。预算用尽保存源位置、p/q、待定记录和未交付缓冲，允许空批续查。两路耗尽并排尽剩余项才结束；反向或错位流可能需保留整个匹配集，不保证提前交付首批。

**容量与选型。** 单遍状态可能随候选数量增长；按实际候选、段首和缓冲核单查询与部署预算。无法保存进度即失败，不预留全租户命中集、不落 PG、不切算法。

2026-11-08 隔离 T2 用 Meilisearch 1.54.3、pgvector 0.8.0、每组 8,192 项，对照单遍与来源重放。六组的全部前缀与最终顺序均符合独立完整 RRF。首 20 项同序样例分别提交 400 与 4,000 个候选；1,900 个无权候选在前时，两者均找全窗口外 100 项。长短流悬殊时重放减少存活堆，但增加引擎读取、裁决与分配，故选单遍。原游标幂等重取仍须支持。

首轮研究探针占用原用例的时限，原断言超时；调整探针位置后两套定向门禁通过，未放宽超时或权限。System 使用真实 IAM 和 Grant SQL，Meta 为 HTTP 事实夹具；独占 Meili 回收，PG 夹具回滚后核对零残留。测量未包含后来引入的观察标记，也不能推算生产 RSS、百万项容量、并发 P95 或跨实例恢复。

双副本部署的混合搜索使用 Manager 专用的短时 Redis。Manager 保存继续排名所需的技术身份、来源位置、排名和上一批交付身份，固定到首次请求后五分钟到期。新进度和重放位置按同一版本原子提交，结束页可在原期限内重取；每次读取和重放都用当前请求重新授权。访问凭据、裁决结果、查询原文、查询向量和文档正文均留在当前请求。续页使用本次提交的相同查询重新计算向量，核对模型版本及向量逐位摘要，变化则要求重新检索。部署仅向 Manager 提供专用连接凭据，关闭 RDB 和 AOF，数据目录使用内存，不纳入备份。缓存丢失时重新检索；连接故障按依赖不可用处理。普通业务表的排序键游标不使用这个实例。

共享状态限单查询 8 MiB、部署 64 会话和 64 MiB；副本另限请求在途内存。单步限候选读 32 次、复核 2,000 项、RRF 2,000 单元。计入数组、段首、固定缓存与输入／交付缓冲，定长指纹复用槽位。预算仅约束保留状态，部署定标与并发容量待验。

Manager 只在投递／准备索引时写 `search_document_ordinals` 与高水位。缺序号先隔离检索，原回执循环只补 id＋search_ordinal，保留两类快照。投递与向量变更在 Owner 事务推进材料版本，收敛后才观察；显式维护核外部任务、序号及清理，不扫源。

关键词先按分数、内容同分优先及序号归并两条原始流，再应用各来源的当前动作筛选；这样与先筛选再归并等价，且无需先穷尽一条无有效候选的流来建立另一条流的首项。Agent在原`data.search`工具调用内部消费空批续查，保持原Client／AgentRun／ToolCall委托绑定；不将游标携带到另一次工具调用，不通过放宽ToolCall绑定支持跨调用复用。

**排名失效的观察依据。** 下列任一依据变化都可能影响此前的有效名次、来源及上界，整次排名和旧游标随之失效。

| 依据 | 事实归属与版本 | 处理 |
| --- | --- | --- |
| 主体与资格 | System 解析当前凭据、原 Client／委托、authorization_version 及有效资格；Membership、组织、角色变更沿既有触发器 | 资格失败按原 401／403，查询绑定变化则游标失效。源 Grant 版本独立，不因搜索失效撤销登录 Token |
| 源规则 | Grant 签发／撤销及影响裁决的引擎变更递增 System 租户 source-rule 版本 | 无关 Grant 也可能使同租户游标失效，不披露对象或数量，不复制 ACL |
| 时间 | System 数据库墙钟核对资格与来源的下一生效／到期边界 | 跨界即失效，无需定时写入，不续旧游标 |
| 元数据 | Meta 的租户 authorization-basis 版本跟踪身份、组成与持久 Node 父链 | 数据项缺失／重现、移动或边界变化使依据失效，Manager 不跨 Owner 读表 |
| 检索与保护 | Manager 绑定索引世代／可观察版本、向量检索版本、查询向量、模型／检索语义，以及 Security 就绪状态／持久投影 checkpoint | 任一变化或保护门禁失败即停止旧会话 |

**提交顺序。** Owner 在改事实的同事务递增租户版本行，回滚不推进，初始化、批量清理与迁移不倒退。Meta 跟踪 ID、Tenant、Engine、Node／父链、类型、名称／全名、fingerprint、attributes 及软删除；单独行数、大小、scanned_at 不触发，attributes 可保守失效。启动 epoch、时间戳和 `MAX(data_item_changes.id)` 不证明提交顺序。版本行不跨 HTTP 持锁，争用成本须实测。[序列语义](https://www.postgresql.org/docs/15/functions-sequence.html) · [事务隔离说明](https://www.postgresql.org/docs/15/transaction-iso.html)。

**时间边界。** 每次仅聚合已核实主体及直接组织相关且未撤销 Grant 的未来 granted_at／expires_at、Membership 期限和相关 Role Assignment 的生效／到期。独立来源重叠时可提前失效，无需枚举可见全集。本批 SourceReadRules 期限不覆盖已过滤或未读取目标，不能作为整次查询稳定期。每次重验当前凭据；主体、Client／委托和资格依据相同可用合法刷新的 Token 继续，过期 Token 不可调用。

**固定观察接口。**

- Manager 以当前原 User／委托调用 `POST /engine-access/metadata-checks/manager-search`。仅此请求允许 `targets` 为 0–200 项，固定查询 nonce；`expected_observation_tag` 建立时显式为 null，续查必须传原标记。零目标仍核完整资格、版本与时间，只确认能否续查。其余元数据检查仍须非空目标。
- 返回逐项目 metadata/read 裁决、SQL 观察时刻和不透明 `observation_tag`。仅 Visible 且身份可证的目标返回 Meta 核验的规范 item_fingerprint 供匹配、去重；同径异身份不得复用旧展示，隐藏与不存在不可区分。System 将主体、Client／委托、资格依据、source-rule 版本、Meta 世代／版本、规则语义版本、下一时间边界及 nonce 纳入 HMAC，不纳入 `observed_at`，不保存搜索会话。Manager 只存标记，不向人员披露内部版本、边界、Grant 或隐藏资源。
- 以既有 32 字节 EncryptionKey 按 HKDF-SHA256、固定域 `manager-search-observation/v1` 派生 HMAC-SHA256 子密钥，不复用 AES 操作或新增配置、账号、权限。密钥或语义版本轮换使旧标记失效。标记匹配仍须执行本批与最终输出裁决。[HKDF的info定义](https://www.rfc-editor.org/rfc/rfc5869.html#section-3.2)。
- Meta 的 `GET /api/v1/meta/runtime/data-items/authorization-facts/revision` 仅准现有 `addp-system` Tenant Service 持 `meta.authorization_facts.read` 读取本租户事实世代、提交版本与语义版本。沿既有服务凭据，不开放给 Manager／Catalog，不返回数据身份或数量，不改变逐项事实 DTO。
- 每批先读 Meta 版本 M0、准备本批事实，再于 System 短只读快照核凭据、S0 与规则；退出事务读 M1，再用**新快照**复核资格、S1 和时间。须 M0=M1、S0=S1，前后标记一致，续查时还须匹配原期望。变化即失效，不重试采纳新版本。Meta 调用按批为常数，不逐候选读取或回读历史候选。

**Manager请求提交与交付观察点。**

1. 先核游标归属、原查询、页大小、TTL 和材料版本，再用当前凭据作 System 空目标观察。匹配原标记才恢复段位置及待定状态。
2. 预算内补取、去重、批量裁决，仅原依据一致的批次分配有效名次。初见候选缺失或身份不可靠按项隐藏；已排名项身份／动作变化则整次失效。交付身份须再裁决、从正确来源重读并施加 Security，不能删项继续或把正文降级为元数据。
3. 最终 System 观察、Manager 材料版本与保护状态均通过后，在会话单写锁内发布身份批次及后继游标。并发同游标只发布一次。未验批次保留 pending；依赖故障不交付、不推进，重试先验原依据再续用工作态。容量不足明确终止并释放，不伪报耗尽或返回无法推进的空页。
4. 仅保留最新工作态、重放检查点和上一批身份。原游标重放须重新裁决同一批，返回原后继游标，不再推进排名。收到后继游标才清理已确认批次。末批响应丢失可在 TTL 内重放，到期即失效。
5. 保证截止最后一组 Owner 观察共同证明的已提交依据及 System 墙钟时点。检查后、发字节前仍可能发生撤销或 Meta 变化，下一请求必须拒绝失效会话。已发内容不可追回，不冻结 Grant、延迟撤销或引入跨服务事务。

**失败语义与前端。** 依据变更为 `409/search_context_changed`，状态仍在但 TTL 过期为 `410/search_continuation_expired`。坏格式 400；非原主体和不存在同为 404；当前认证／资格沿 401／403。依赖按实际 502／503／504，容量不足 503，均不计耗尽。失效或权限失败时 Manager／Agent 清已积累页、高亮及游标，提示重查且不泄漏触发规则或自动重放。临时失败隐藏旧结果、保留未推进检查点，原依据有效才可显式重试。唯一 API 无 page／total；空续页可继续，后续可见结果尚未知。

**验证边界。** 固定有序流的独立模型已逐前缀核对 2,000 组 float64 RRF。反向 1,000 项的待定峰值为 1,000，同序时仅为 1。模型覆盖低号晚提交、响应丢失及跨 Owner 版本变化；产品门禁须另验真实事务、故障回滚、身份变化和输出前重核。工作集丢失要求重新检索，已发送数据无法收回。

定向持久化走 `make test-manager-postgres`、`make test-meta-postgres`、`make test-system-iam-postgres` 对应分组（System engineaccess／migration）；模块、授权与 Swagger 沿[标准门禁](#九实施范围与验证)。

**2026-11-08 本地证据。** 窗口 100、1130 个候选中前 1100 个无权；6 次续查（含 1 次空批）交付后 30 个，重放顺序一致且无检索状态／投递写入。Common／Manager／System／Meta Go T1、Manager PG＋Meili、Meta 全 T2（含 5→6 升级、并发提交与回滚）、System engineaccess、Agent 离线／共享 Python、授权／Swagger 与 T2 登记通过；隔离 main 快照复验四 Owner Go、Manager／Meta 全 T2 与 System 检索 T2。Manager 前端 408 项单测、348 项受控浏览器及构建通过，共享 Python 另有 1 项跳过。保留首次迁移触发器、断言／夹具失败及 Swagger 工具夹具超时。生产容量、跨实例恢复、真实身份 T4 待验。

**验证与发布要求。**

- **T1。** 覆盖硬窗口后的有权项、末批不足／全耗尽、空页可续、缓冲项保留与撤权／到期、跨来源去重、正文命中不可降级。篡改、跨用户／租户、重放及错误不得越权或误推进；保留拒绝与清理断言。
- **T2／T3。** System 实测组织与 Grant，Meta 实测身份边界，Manager 用真实 PostgreSQL／Meilisearch 验排序与遍历；页面验证无总页数续查、空批继续、权限变化和游标失效。
- **T4。** 按批准范围用普通账号及既有 Agent 检索入口核对同一裁决、局部／递归授权、撤销／到期和失败清理，不变更真实授权或设置定时。
- **性能。** 固定查询、授权和相关候选，增加无关索引项，记录授权候选数、Meta 请求数、各阶段耗时及 P50／P95；另测宽泛命中、稀疏授权。必须同时验证无遗漏和隐私，耗时不外推至任意规模。
- **发布。** 单一路由、DTO、共享 client、Manager 页面、Agent 和 Swagger 同步切换，删除旧 page／total。核 Make／CI 自动发现，代码同步与运行切换分别取证。

## 九、实施范围与验证

| 范围 | 规范与实施边界 |
| --- | --- |
| AuthContext | 唯一 v1 Schema；破坏性变化同步 Schema、Go／Python 类型、System 投影及所有消费者，不按客户端保留旧版本 |
| 源数据授权 | 实测限 PG schema 普通表的直接／业务批准、三类来源、退出组织、Manager 读与收权；FTP IFC／3DS 固定 profile 有生成、读取、组成变化、历史 Deny、撤权与失败清理。其他引擎、格式、消费者各自闭环。 |
| Meta 基础识别 | 清单组合识别不代表所有格式已支持必要结构读取；身份、完整性与边界契约须逐格式验证 |
| Meta 集中采集 | [现行采集规则](#meta-集中采集权限与范围已确认)。新规则 T1、定向 PG T2 和固定 `152392de2` 的 PG basic 功能 T4 覆盖手动重复、配置更新、自身定时、在途取消和失败清理。basic／deep 权限统一及注册初始管理范围仍须独立核实；精确项、节点刷新按各版本认定。[功能闭环与负载缺口](testing/evidence/数据保护与执行血缘历史证据.md#pg-后续功能闭环与完整负载缺口2026-11-12-归档复核) |
| 节点范围与源 Deny 退役 | 节点主路径、最小子节点分页、退役迁移及本地 PG T2 已落地。PG／NFS／MinIO 混选保持精确项与持续节点两种目标。NFS 范围刷新有通过记录，PG 切片不证明完整套件通过；旧 Deny 用例仅适用历史版本。[分版本证据](testing/evidence/数据保护与执行血缘历史证据.md#manager-授权范围刷新--nfs-通过与-pg-前置失败2026-11-04) |
| PG 元数据查看授权 | System PG T2 核动作包含、来源与按动作撤销；Meta／System T1、PG T2、共享授权门禁核委托、投影及 `meta.lineage.read` 的先过滤再遍历／计数／截断。隐藏项 404，样本、统计值、注释与表达式不进结构，用户服务血缘仍拒绝。固定 `152392de2` 的 T4 覆盖直接及 Catalog 动作、撤销／到期、禁止升级和 PG item／field 血缘。其他出口及版本独立认定。[元数据查看与数据读取](#5511-元数据查看与数据读取) |
| 跨引擎精确项元数据与血缘 | 已接入持久身份、System 元数据许可和 Meta 过滤，隐藏关系仅提示过滤，节点及 Catalog 范围未扩。证据含 Go T1、Meta／System PG T2、授权事实与 Swagger、共享前端 333 项、System 单元 158 项、授权页固定快照 94 项与构建。该批未重启；迁移部署、跨服务 T4 和逐引擎内容读取待验。 |
| 产出数据初始使用权 | [PG Transfer 初始 Grant 的实测范围](#558-任务产出数据与初始使用权)覆盖首次新建、独立可读、撤权及清理。其他生产者和成果布局分别验收。 |
| multi／whole 授权 | 合法组成、范围内增长和越界拒绝的契约已确定；基础组合识别与 single 精确文件组成的通过结果不能代替 multi／whole 授权及实际 I/O 的端到端验收 |
| 列／行授权 | 保留同一 DataItem 上的扩展方向，具体规则和执行接入尚未确定 |

上述通过范围对应的固定源码、运行与限制统一见[验收证据索引](testing/验收证据索引.md)。历史通过不表示当前共享工作区或未验证入口已通过，性能采样也不扩大功能验收范围。

各切片共验可信身份、Tenant 隔离、默认拒绝、来源并集、撤销／到期、幂等并发、未知恢复与实际读取一致。DataItem 另验 basic／deep 身份、缺组成和越界拒绝、whole 合法增长、精确项不扩新项、节点直属／递归与未来覆盖、Meta 无旁路、无 Catalog 时直接批准。

验证遵循[测试与验收规范](addp测试与验收规范.md)：工作区使用 `make test-changed`，明确 owner 使用 `make test-module MODULE=<模块>`；共享契约专项使用 `make test-authorization`。文档修改按标准影响选择运行对应门禁；确定性测试不代替真实跨模块验收，跳过、失败及未运行分别说明。

实现入口：[System IAM 数据模型](../../system/docs/IAM数据模型与迁移规范.md) · [System Swagger](../../system/backend/docs/swagger.yaml) · [企业资源目录实现规范](addp企业资源目录实现规范.md) · [Manager 模块说明](../../manager/CLAUDE.md)。
