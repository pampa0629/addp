# Develop工作流读写授权

[返回授权上下文规范](../addp授权上下文规范.md) · [身份校验](../addp授权上下文规范.md#四身份和上下文校验) · [验证范围](../addp授权上下文规范.md#九实施范围与验证)

[5.2.4 Develop GeoPackage 工作流的精确读写](#524-develop-geopackage-工作流的精确读写) · [用户与编排身份](#用户与编排身份) · [Intent、封存与领取](#intent封存与领取) · [逐目标新建授权与单次保存批准](#逐目标新建授权与单次保存批准) · [执行期限与源读取](#执行期限与源读取) · [发布、恢复与成果回执](#发布恢复与成果回执)

## 5.2.4 Develop GeoPackage 工作流的精确读写

### 数据动作与工作流写入模式

通用工作流的功能准入继续使用 `develop.data_write.execute`。该权限表示当前主体可以执行已声明的工作流写入，不把目标动作混成一个新的“替换权限”。实际目标仍按适配器、Provider 和所属授权入口单独裁决。

| 工作流模式 | 目标契约 | 失败与权限边界 |
| --- | --- | --- |
| `create` | 只新建不存在的目标 | 目标已存在即返回 `TARGET_ALREADY_EXISTS`，不因主体另有写入资格而隐式覆盖 |
| `replace` | 仅适用于显式声明支持替换的适配器 | 必须在任务中显式填写，沿现有写入功能权限和目标 Provider 规则执行 |
| create-only 目标 | 挂载文件、`scene_compose` 等仅允许新建的目标 | 适配器在准入阶段拒绝 `replace`，目录 `create` 不授覆盖、追加、修改或删除 |

关系表的 `insert`、`update`、`delete`、`overwrite` 及表对象 `replace` 继续使用《关系表写入授权》的专门裁决。Develop 不调用 Transfer 专用接口，也不把文件目标的目录 `create` 规则扩展到关系表。

同一受控执行支持 NFS GeoPackage 与自包含 NFS TIFF 混合读取。手工根 DAG 也可以一份或两份不同的自包含 NFS TIFF 为全部外部来源，逐目标核准后精确新建一个 NFS GeoPackage 或一至多个全为 COG 的 NFS 文件（目标格式 `tiff`）。System 对每个完整 DataItem 独立核验原 read Grant，按节点与规范路径封存全部源。TIFF 要求可信的 `media/tiff/single` 及唯一主 `image` 引用。纯 TIFF 不允许无输出、多个 GeoPackage 或 GeoPackage 与 COG 混合输出。双源时，每份 TIFF 绑定独立读取节点及真实 DataItem，整组通过当前核验后才能开始读取；成果初始读取期限按所有实际源中的最早有效截止计算。其他普通栅格流程沿原准入。根手动执行可按逐目标授权新建精确 GeoPackage 或 COG 目标。两类成果共享原 Prepare、Release、Provider 无覆盖提交、结果扫描和初始使用权。子执行保持只读。

### 用户与编排身份

| 发起入口 | System 核验 |
| --- | --- |
| 普通 User 手工提交 | `POST /auth/execution-authorizations/develop-file-workflows` 使用当前用户及功能权限 Guard。Develop 根执行限手工；临时 DAG 与已保存工作流使用同一入口。 |
| Orchestrator 手动／定时子执行 | `POST /runtime/execution-authorizations/develop-file-workflows` 限同租户 `addp-develop`。System 查 common 中真实 running 的 orchestration 父执行，父子 trigger 同为 manual 或同为 scheduled，Actor、Membership、授权版本一致；仍核人员当前功能权限与源 read。Scheduler 入队前解析 Task Authorization Subject，due claim 事务核授权及定义摘要。签发、准入、读取均绑定父 UUID／attempt／lease 摘要；父租约续期不延长子执行预算，换代、终止、失效或撤权即阻断。子执行只读。 |

两入口共用 Intent／Scope；不得用 any-of 合并人员与机器 Guard、保存 User Token、按 `created_by` 补造来源或设立 Develop 调度旁路。旧 `develop-geojson/access` 与 `load.geojson` 内容注入路径已移除。

**授权单位。** System 按[精确项契约](数据项与组成授权.md#557-dataitem-授权的统一目标契约)核对完整 DataItem 与当前 `read`；内部结构及成员不单独签发。

| 来源 | 封存范围与操作 |
| --- | --- |
| NFS GeoPackage | `format=geopackage/layout=single/data_type=container`，同一 NFS 引擎的精确 file 叶子，唯一必需主 `container` ref 与 Grant 目标完全一致。仅原 NFS 来源的手工根执行可申请精确新建。 |
| 自包含 NFS TIFF | `format=tiff/layout=single/data_type=media`，唯一必需主 `image` ref 指向精确 file 叶子。可与已识别 GeoPackage 同读，也可单独作为上述精确新建 GeoPackage 或全 COG 的外部来源，每次最多两份。 |
| MinIO GeoJSON | `format=geojson/layout=single/data_type=table`，唯一必需主 `data` ref 与 object DataItem 完全一致。可与已识别 GeoPackage 组合为只读 DAG。 |

basic 已确认的 GeoPackage 单项身份独立于 deep 完整性观察。实际读取核源稳定性、事务文件与格式安全，失败只影响本次消费；发布前须提交、关闭写入器，再无覆盖交付，不修复事务文件。[GeoPackage 单文件完整性观察](../扫描深度与授权事实.md#geopackage-单文件完整性观察) · [Develop 受控输入与执行](../workflow/工作流执行输入与受控文件.md#受控文件输入与执行私有意图)。

### Intent、封存与领取

1. **Develop 冻结声明。** 在同一事务登记不可领取的 pending 与 `DevelopFileIntent`，含完整持久配置摘要、DAG 读取节点、规范目标、预期 attempt、实际 `timeout_seconds` 及可选保存目标。按 Tenant、Engine、规范路径读取 Meta 快照；来源清单必填，缺失、身份不符、格式未知均拒绝。GeoPackage 候选不得转入通用连接，重新派发和父执行派生同样检查，Runtime 限定实际驱动。Intent 不自报指纹或边界。
2. **System 独立封存。** 签发请求只传 execution UUID 与预期 Intent 摘要。System 在 IAM 事务外读取可信 Owner 投影与 Meta 事实，在事务内核 common 原始配置、主体、pending／running、attempt 及 lease，审计后再核凭据、权限、源规则和期限。唯一 EA 的 `develop_file_scope` 封存 `DevelopBoundFileScope`（Intent 摘要、实际源指纹／边界摘要／Engine 版本及可选目标版本）。不与 Manager、内部任务、Cleanup 或通用 engine-accesses 互换。Develop 保存 System 返回的引用；不另算授权事实。
3. **机器事实入口。** `GET /api/v1/develop/runtime/file-executions/{execution_id}` 仅接受同租户 `addp-system` 与 `develop.file_execution.read`，只投影原执行、Tenant、Actor、原始 `config_json`、Intent、可缺的 EA／Scope 与私有准入状态，不传 lease 秘密。前向迁移仅给内置 `tenant.system_runtime` 绑定该 Permission；沿既有触发器推进机器授权版本并撤销旧 Token Family。机器重新取证，不增加人员 Role Assignment 或 Grant。
4. **领取前的失败。** 当前用户同步栈签发，绑定后才由原监督器观察。明确拒绝只关闭原未签发执行、不覆盖任务最近实际运行摘要；超时、依赖失败或响应未知则保持不可领取，不补签、保存 Bearer 或走通用授权。公开请求／响应形状不变。

原冻结 DAG 固定每个保存节点及目标路径、模式和顺序。

- **领取。** 逐文件批准绑定冻结目标；全部同时有效才可领取，缺批准不得读源、派发、暂存或发布。只读 DAG 无写目标、批准、Prepare 或初始 Grant。保存限原手工根执行，每节点一个 `mode=fail` 的新建叶子；`develop.data_write.execute` 在签发、领取和实际读写中持续有效。禁止覆盖、追加、额外写入、DDL、外部效果、委托和父执行保存。
- **发布。** 按冻结 DAG 顺序逐文件办理。前件确认提交才办下一件；冲突、失败或未知即停止，未知仅核清原 operation，事后确认提交也不续发余件。保留已提交成果，逐件记录提交、识别、签发及清理，另记执行结局。节点提取、顶点提取和融合几何共用此规则。[初始授权](上传与任务产出初始授权.md#558-任务产出数据与初始使用权)。
- **升级。** 暂停新提交，旧监督器先核清原 operation、暂存清理与授权待办，再停旧写入者。从部署连接按 execution 核记录，已过期或撤销的 EA 也须确认原文件；未知或待办则报告执行号、保全成果并暂缓。授权已签发或明确拒绝方可结案。无旧记录的隔离部署可直接准备，无需增权。

几何差集的限定场景为同一非默认 Tenant 普通 User、原十一项功能权限、五份 basic 已识别的 NFS 源及 `outputs/difference.gpkg` 一次新建。四条负例各保留两次 load 和一次 difference，核验算子自身拒绝。实际读取依赖 SQLite 事务文件、引用越界／链接或无法取得一致字节时拒绝本次 I/O，原 Grant 保留。

### 逐目标新建授权与单次保存批准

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

- `prepare` 前，Develop 在现有私有执行行按当前 lease 首次记录 operation、批准、精确目标与 Runtime 产物大小／摘要。System 原子登记这些绑定、请求摘要及 lease 摘要，仅向 Develop 返回本次同目录短期文件准备所需的同版 NFS 连接和窗口。此时批准尚未消费，不可写正式叶子。Owner 投影只给出原操作绑定与已确认准备回执的摘要；暂存位置、连接和原生句柄留在私有记录。
- `release` 须匹配同一登记、成果请求摘要和可信 Provider 准备回执。System 在事务内一次性将批准消费到该 operation，只返回实时放行回执。批准、领取观察、放行分别留痕；两个阶段各限一次，竞争或响应未知只核清原操作。无确认的 Prepare 不当作已准备。
- 历史核清用 `GET /api/v1/system/execution-authorizations/{id}/develop-geopackage-publications/{operation_id}`，无 query／正文，沿同租户服务与机器权限按原 EA、批准和 operation 查已提交登记。返回执行、attempt、Scope／成果请求摘要、批准和操作编号、暂存准入及可缺的放行时间／准备回执摘要。历史可在人员资格、批准、EA 或 lease 过期后读取；不返回连接、不重新放行，也不能证明物理暂存、发布或清理。

### 执行期限与源读取

**领取。** 原监督器先收尾既有 I/O，再用原 Tenant Service 锁外观察未过期、已绑定的 pending，每轮至多 100 条、30 秒。所有批准满足后仅在完整 ready、pending 和绑定未变时 CAS 激活；已过期 ready 重新观察，畸形或未知保持不可领取。取消、已领取或换绑定使迟到观察失效；claim 只能匹配原预期 attempt，重新领取不沿用批准。

**两种期限。** pending 没有 StartedAt；观察预算不启动业务时钟。首次 running 源读取通过时，System 在原 EA 封存 `business_deadline`，取数据库原始 `StartedAt + timeout_seconds`、EA、全部必要源 Grant 和人员资格期限中的最早值。后续不可清空、重新起算或随续租／资格延长。源读取回执另带 `expires_at`，受固定业务截止、当前资格、lease 及机器凭据限制。资格缩短或撤销会缩短观察窗口或拒绝。审批等待不占 execution 预算，也不延长 EA／批准；场景总预算 600 秒独立计算。

每份文件 Open 前获取新的源观察。长流须在当前 `expires_at` 内用同一 EA／Scope／execution／attempt 和当前 lease 完成复核；只更新短窗口，撤权最迟在下次复核发现。到期、取消、撤权、绑定变化或核验失败使原读取会话永久失效；不重开／重放、不交付在途迟到字节。送 Runtime 前须同时有有效会话、完整 EOF、大小及 SHA-256。阻塞 NFS Open／Read／Close 尚未返回时保留未停止／待清理，取消请求不能证明 RPC 已停止。

Owner 输入准备仅消费原始持久 `config_json`、Intent 与已封存 Scope；以读取节点 ID 和规范 locator 逐项证明完整 DAG 覆盖，保留原始 JSON 数值，不经过浮点 JSONMap 往返。

- **读取与暂存。** 每个读节点对应 Owner 私有目录的序号文件（0700／0600），不用业务路径或节点 ID 命名。沿 Meta 的单文件观察，在 Open 前及完整 EOF、关闭源句柄后比对主件大小、可用版本及修改时间，并确认三个相邻日志目标均明确不存在。只用本次授权同版连接，不枚举或打开日志；阻塞观察仍算未停止。用 Common 对同一暂存做只读 immutable 核验。

- **数据保护。** 打开前按 Data Protection 原生门禁核全部源，限当前未受保护项，持有原保护读会话至拒绝、取消或结束。全部 EOF、大小、SHA-256、前后观察、原生校验、授权与固定截止一致才生成 Runtime 清单。配置仅移除已绑定 load／save 的业务定位，算法参数保留；清单无源连接、凭据或宿主机路径。

- **分阶段登记。** 首次读源前在 Owner 私有执行行登记目录和监督器 InstanceID；全部 EOF 后登记原 Runtime UUID、完整清单及 execution／attempt／EA／Scope，确认提交才可创建 Runtime。两次登记均在当前 lease 事务末端校验，后一阶段匹配原目录，首次写入后只读。记录不进入公共结果或 System 投影。结果未知不换 UUID、不重放创建或上传。

- **派发与清理。** 上传及派发持续受全部源观察与固定截止约束；全部输入 ready 才能沿原 `/api/workflow` 派发一次。仅原 Owner 实例持有原批次／源会话时，可比对执行、attempt、EA、Scope、Runtime UUID 和目录归属后回收。归属、会话或底层停止未核清时保留 pending，不凭持久路径重建删除对象，不重读、重传或重算；本地目录移除不证明全链路清理。输入传输不授目标写入权。

- **执行与停止证明。** 监督器只交付已登记且未开始 I/O 的原执行给精确文件执行器，保存复用精确发布器。绝对截止使用上文两种期限。私有清理保留原实例句柄，复用监督器恢复原登记与 Runtime，不建公共执行或队列。业务终态后仍在途的 RPC／Runtime 占原 Workflow 额度；确认运行体已停、仅目录清理未完成即释放。Runtime 明确仅目录删除失败可证明已停，取消、超时或未知 HTTP 不可作为停止证明。恢复不续期或重跑，不影响 Query／Notebook 额度。

按原冻结计划核权后只在当前 lease 内放行；已放行的在途操作可完成，撤权或取消阻止后续放行。Provider 的 `ContentWriteEvidence` 证明精确目标无覆盖提交，业务成功响应或事后扫描不足以证明实际新建。[GeoPackage 保存契约](../workflow/矢量算子契约.md#save-geopackage-业务字段与发布契约)。

### 发布、恢复与成果回执

**派发与提交。** Runtime 成功后，Develop 按原私有会话取唯一回执，单次下载到原批次的固定文件（独占创建、0600）。核实大小、EOF、SHA-256、同步落盘及目标对应的私有编码后才 Prepare；GeoPackage 核原生单文件结构，COG 核原编码结果、大小及 TIFF 文件标志；未知或失败不重新下载，随原批次清理。

原 lease 事务仅凭实时 release 回执登记一次派发，核对 EA、Scope、execution、attempt、批准、operation、已确认准备摘要、当前窗口与固定业务截止。登记提交即记物理状态 `unknown`；只有明确完成本次登记的调用可用 prepare 返回的同版连接发布一次。登记响应未知或重启后只核清历史。派发及 Provider 私有状态不进入授权投影或公共结果。

无覆盖发布结果未知，且底层调用已返回、prepare／release 窗口仍有效时，可在同一调用以原连接对原准备回执 Resolve 一次。明确新建或未发布的物理证据先按原 lease 保存，再清理原暂存；仅有 Provider 确认才记清理完成。业务成功事务锁住原 execution 与私有发布记录，须有当前 lease 和原租约内的 `published/created`，随终态原子保存资源输出与冻结 DAG 血缘。

**终态后恢复。** 同 Tenant 的 `addp-develop` 以 `system.execution_authorization.execute` 调用 `POST /api/v1/system/execution-authorizations/{id}/develop-geopackage-publications/{operation_id}/recovery-accesses`（无正文或 query）。System 比对原 prepare 登记、批准、operation、成果摘要与同版目标引擎，在事务内复核当前服务资格；即使 EA、源 Grant 或业务租约已过期，也可返回至多 15 秒且不超过服务凭据期限的恢复窗口。不存在原登记、绑定矛盾或引擎换版即拒绝。

监督器按 execution ID 游标每轮至多 100 条原终态记录、30 秒，轮尽重置，跳过已确认清理项。每次重取恢复窗口。原准备回执已确认且终态记录证明从未登记派发时，只记未发布并清理原临时文件，不请求放行。已登记而结果未知的派发只 Resolve，明确结果按原证据清理；归属或回执未知保留 pending。禁止重发 Prepare／Publish、持久化连接或改写公共终态。窗口内发起的清理可补记实际结果；未停 RPC 维持 unknown／cleanup_pending，迟到事实只追加到原 operation，不补造有效 lease 下的成功、扫描或 Grant。

**成果授权。** 有效租约内取得的真实读取及新建提交回执由 Develop 保存，Meta 限定识别该成果，System 按[任务产出数据与初始使用权](上传与任务产出初始授权.md#558-任务产出数据与初始使用权)向原发起人办理唯一精确 read。任务成功、授权待处理及拒绝分别表达；签发故障只续办原命令。扫描通知与初始 Grant 须独立验收，具备接线前保存入口保持关闭；其他算子、引擎和目录持续写入不在本场景。
