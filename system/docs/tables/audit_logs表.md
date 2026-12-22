# audit_logs 表结构说明

更新日期：2026-08-01

状态：当前正式表契约。运行时查询 API 与中间件使用统一 IAM 审计模型，不保留旧 `user_id / username / request_body / query_params` 兼容字段。

## 一、定位

`system.audit_logs` 是 ADDP 的统一追加式审计事实表，也是 IAM 与 OAuth 安全事件的唯一持久化落点。它同时容纳：

- 身份、Membership、Role、授权版本、Token 撤销和 Bootstrap 等领域安全事件；
- OAuth 协议状态转换与安全失败；
- 各模块经过脱敏的通用 HTTP 操作事件。

不建立 IAM 专用表或 OAuth 专用表。访问日志、应用调试日志和错误堆栈不属于该表。

## 二、当前字段

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| `id` | bigint identity | PK | 事件 ID |
| `principal_id` | bigint | nullable, FK -> `principals.id` | 行为 Principal；匿名或未建立身份时为空 |
| `principal_type` | text | nullable, `user \| service_principal` | Principal 类型快照，非空时必须与 Principal 一致 |
| `context_type` | text | nullable, `platform \| tenant` | 已建立的 AuthContext；空不是 Platform Context |
| `tenant_id` | bigint | nullable, FK -> `tenants.id` | Tenant Context 必填，其他情况为空 |
| `event_name` | text | not null | 稳定事件名 |
| `result` | text | not null | `succeeded \| failed \| denied \| ignored` |
| `risk_level` | text | not null | `low \| medium \| high \| critical` |
| `module_name` | text | not null | 事件 owner 模块 |
| `http_method` | text | nullable | HTTP 方法，非 HTTP 事件为空 |
| `resource_path` | text | nullable | 不含 query 的路由路径 |
| `http_status` | integer | nullable | `100..599` |
| `request_id` | text | nullable | 请求追踪 ID |
| `ip_address` | inet | nullable | 客户端 IP |
| `user_agent` | text | nullable | 客户端 User-Agent |
| `entity_type` | text | nullable | 业务实体类型 |
| `entity_id` | text | nullable | 业务实体稳定 ID |
| `details` | jsonb | not null, default `{}` | 结构化、脱敏且可供审计管理员读取的对象 |
| `created_at` | timestamptz | not null | 数据库生成的事件时间 |

约束关系：

```text
platform -> tenant_id is null
tenant   -> tenant_id is not null
null     -> tenant_id is null

principal_id is null -> principal_type is null
principal_id is set  -> principal_type is set and matches principals.principal_type
```

`context_type=NULL` 用于登录失败、OAuth 前置失败或纯内部安全事件，表示事件发生时不存在已建立的授权上下文。事件来源由 `module_name` 和 `event_name` 表达，不新增 `anonymous` 或 `internal` 会话模式。

## 三、写入与事务

身份、Membership、Role、授权版本、Token Family 撤销、Bootstrap 和 OAuth 状态转换必须在修改权威事实的同一个 PostgreSQL 事务内 INSERT 审计事件。审计写入失败时整个业务事务回滚。

通用 HTTP 操作事件可以在请求完成后写入，但不得替代领域安全事件。同一安全事实只产生一条领域事件，避免中间件和 Service 双写。

表只允许追加：目标 DDL 无条件拒绝 UPDATE / DELETE / TRUNCATE。归档可以先只读导出；需要物理保留清理时，必须先完成独立的分区、归档校验和数据库职责设计，不能给普通运行时路径预留开关。生产环境最终拆分 migration owner、runtime writer、audit reader 和 maintenance 角色。

## 四、脱敏白名单

`details` 采用白名单构造，不接受整段请求体、query 或错误对象。任何位置都禁止保存：

- 密码、密码 Hash、MFA Secret、Client Secret；
- Access Token、Refresh Token、Delegated Token、Resource Ticket；
- Authorization Code、Device Code、User Code；
- PKCE verifier/challenge、OAuth state；
- Cookie、Authorization Header；
- 原始 OAuth 请求体、原始 query、可能包含安全材料的错误堆栈。

OAuth 事件的 `details` 仅允许 `client_id`、`grant_type`、`decision`、`scope` 和稳定 `error_code`。事件名、结果和风险等级使用独立列。

## 五、索引

| 索引 | 字段与谓词 | 用途 |
| --- | --- | --- |
| `idx_audit_logs_created_at` | `(created_at DESC, id DESC)` | 全局时间线与稳定分页 |
| `idx_audit_logs_tenant_created_at` | `(tenant_id, created_at DESC, id DESC) WHERE tenant_id IS NOT NULL` | Tenant 审计时间线 |
| `idx_audit_logs_principal_created_at` | `(principal_id, created_at DESC, id DESC) WHERE principal_id IS NOT NULL` | Principal 行为追溯和 FK |
| `idx_audit_logs_event_created_at` | `(event_name, created_at DESC, id DESC)` | 安全事件检索 |
| `idx_audit_logs_request_id` | `(request_id) WHERE request_id IS NOT NULL` | 请求链路定位 |
| `idx_audit_logs_entity` | `(entity_type, entity_id, created_at DESC) WHERE entity_type IS NOT NULL AND entity_id IS NOT NULL` | 实体历史追溯 |
| `idx_audit_logs_high_risk_created_at` | `(risk_level, created_at DESC, id DESC) WHERE risk_level IN ('high', 'critical')` | 高风险事件时间线与告警扫描 |

## 六、查询授权

- 平台审计管理员：按独立 Permission 查询、导出平台和跨 Tenant 审计事实；只读，不能修改原始记录。
- Tenant 审计角色：只读取当前 Tenant 范围，必须使用 Tenant AuthContext。
- 平台系统管理员和平台安全管理员：不因管理职责自动获得原始审计内容读取权。
- 普通 User、Service Principal 和 owner 模块：仅能通过受控写入接口追加其职责内事件，不能直接枚举审计事实。

查询范围由 `principal_id + context_type + tenant_id` 和 Permission 决定，不再使用旧 `user_type` 或 `tenant_id=NULL` 推断全局权限。

导出是筛选结果的完整快照：必须按 `(created_at DESC, id DESC)` 稳定顺序分批读取全部匹配事件，不得因管理列表的 `page_size` 上限静默截断。响应头 `X-ADDP-Export-Count` 返回该快照实际写入文件的事件数，CSV 与 JSON 的数量语义保持一致。

## 七、相关规范

- [System IAM 数据模型与迁移规范](../IAM数据模型与迁移规范.md)
- [ADDP OAuth 授权规范](../../../docs/spec/addp%20OAuth授权规范.md)
- [ADDP 授权上下文规范](../../../docs/spec/addp授权上下文规范.md)

## 八、平台审计归档部署契约

**部署状态（2026-11-06）：暂缓。** 暂停真实 Infra 的独立归档、受保护存储及存储访问日志接入；现有业务事务审计、在线审计查询与导出不变。不创建审计桶、接入凭据或日志链路，也不设置定时任务。

保留已验证范围：[Hosted 隔离任务](https://github.com/pampa0629/addp/actions/runs/40101834743/job/120897313743)在固定源码 `721609eb89a6c85d55dce08a48974d08ae3d8ed2` 下通过平台桶隔离、保留期限与越权拒绝，以及原生队列的限定重放。接收端曾返回 503 且无确认回执；恢复后三个已知请求分别收到 204，并各有一条受保护记录，不证明三个请求各自经历过 503，也不证明崩溃或满队列无损。[首次失败](https://github.com/pampa0629/addp/actions/runs/40080971449/job/120837072484)保留为失败，旧日志不足以确定唯一根因。隔离任务不计真实部署通过。

恢复部署讨论时，先重新核对同一 Infra 新建 `system-audit`（保留旧 `system` 桶）的计划与本节原示例，确认内网 HTTPS、审计专用身份与共享 root 收敛、访问日志落点及卷和容量证据，再决定部署范围。保留正文至少 365 天、控制证据至少 20 个 UTC 日历年 COMPLIANCE、允许延长、首期不清理的约定。指标控制面私钥权限是独立问题，只读核查完成，本轮未修复，不作为恢复归档工作的前置操作。

System 唯一拥有事件语义和采集／核验实现。业务修改仍只写本表，不直接双写对象存储；模块运行日志、Loki 和 Trace 不替代审计。首期复用 Infra 的对象存储平台管理桶，按现有模块组织推荐使用 `system` 桶；不新建独立 A/B 虚拟机，不以前述独立接收端为部署前提。归档对象只使用 `audit/sources/<source UUID>/`，实名查询留痕只使用 `audit/queries/<actor UUID>/`，租户身份不得列举、读取或写入这些区域。归档可包含不同 Tenant 的审计事件，Tenant 查询仍由当前 Tenant 授权裁决，不向租户发放整份归档的存储凭据。

唯一采集路径继续使用 PostgreSQL 15 `pgoutput` 单表提交流与 S3 Object Lock COMPLIANCE，不引入 Kafka 或第二个可变审计数据库。部署显式给出端点、平台桶、来源 UUID、复制槽／publication、保留天数和专用私有凭据文件；不得复用共享 MinIO root 或业务模块凭据，凭据不进入根 `.env`。Infra root、主机、虚拟化、磁盘及备份最高管理员仍属于可信主体，不宣称防止其物理篡改。程序不自动创建或改造桶、角色、publication，不切换端点、不降低保留。旧 `sources/`、`queries/` 和 `tenant_0/audit-logs/` 不作为兼容读写路径；历史受保护对象保持原位，不自动复制、删除或重建基线，存在历史交接时须显式核清。

`check-store` 只读检查平台桶的版本状态和 Object Lock 必须均为 Enabled；正式 init/collect/verify/query/plan 沿同一检查拒绝不具备能力或检查权限不足的目标。检查不上传探针、不启用锁、不修改桶默认保留，也不证明身份隔离已经验收。 `policy` 只在本地从已校验的 collector/auditor 私有配置生成对应最小 IAM 策略，不访问网络、创建身份、安装策略或输出密钥。策略和私有配置分别由 Infra 受控安装，不能叠加额外广泛授权。租户身份只允许自身业务前缀和受约束的列举，不能列举桶根或 `audit/`；目录命名不构成授权。正文和控制证据分别在审计对象上指定保护期，不为整个平台桶设置统一20年默认保留或生命周期删除规则。

### 8.1 权限与保留

- 系统管理员只观察脱敏的连接、积压及容量，不读取正文或持有归档／密钥管理权限；安全管理员负责受控身份策略与轮换，不能单独自授审计读取；审计管理员只读核验与导出，不能写原始事件或降低保留。
- 业务 runtime、migration owner、复制采集身份、审计查询身份分别授权。采集需要的 REPLICATION 是敏感基础设施权限，publication 的表清单不是隔离整个数据库的安全边界；限定受控主机、TLS、网络和凭据，禁止复用业务账号。
- 原始归档只能由采集身份追加；查询身份只读原始归档，并仅能在自己的查询留痕前缀列举版本、指定版本读回和追加日志，以核清上传结果；不能列举或写入其他实名前缀。归档域独立配置将实名审计管理员与凭据、留痕前缀绑定，不信任命令参数或业务库角色行自行生成存储权限。首期受控离线核验入口仅给平台审计管理员；Tenant 现有查询仍限定 Tenant，不授予其原始归档凭据，不把在线源库列表宣称为独立存证。
- 存储策略限定来源／实名前缀、COMPLIANCE 写入模式及必要读回，拒绝 DeleteObject／DeleteObjectVersion、绕过保留、Legal Hold 写入和桶配置变更。新对象365天／20年期限由归档器写入并按精确版本读回核验，失败不发布检查点或确认消费位置；不把固定日期 IAM 条件当成永久有效的动态期限保证。专用审计写入密钥持有人同 Infra 最高管理员一样属于可信运维边界；不承诺对恶意持钥者强制新对象完整期限。条件创建避免正常重试覆盖，异常新版本必须被核验拒绝。对象 Key、Version ID、摘要和期限共同标识证据；出现新版本、删除标记、链分叉、缺批次或来源身份变化均拒绝核验。
- 密钥和根管理凭据不由业务运维单独持有。采集停用、策略、密钥及存储迁移走系统／安全两人受控变更，审计管理员监督；不得解除既有保护。正文最低保护期已确认为365天；根记录、封段检查点和未来清理回执自各自存储创建时间起至少20个UTC日历年COMPLIANCE保护（向上取整到秒并留操作裕量）、只允许延长、首期不清理。运行身份不授予PutObjectLegalHold，也不靠请求条件表达“只准ON”；保留对外部保全状态的只读核验。首期仅实现只读到期计划，禁止删除和生命周期过期配置；真正批准、执行、回执和中断核清另验。

### 8.2 基线、提交与故障

首次显式初始化在逻辑复制槽导出的同一快照读取基线，并归档绑定源身份和一致位置的起点；只能建立一次，不接受无声明的新基线掩盖历史缺口。其后按事务 Commit End LSN 归档，禁止以递增 ID 或事件时间充当提交水位。普通回滚不产生成功归档。批次保存来源、序号、前批次 SHA256、提交位置、时间和完整脱敏字段；只有上传、指定版本读回、摘要及 COMPLIANCE／保留期限均确认后才反馈消费位置。重复投递恢复既有批次，不重复计数；上传确认丢失先读回核清，禁止覆盖旧证据。

超出对象、事务、查询或核验预算必须明确拒绝且不推进检查点，不能丢弃事件。复制槽失效、WAL 缺失、来源／时间线变化、模式变化、归档冲突或链断裂保持完整性未知，不重建槽或自动重置进度。复制槽 WAL 预算由部署管理员预设，监测磁盘、槽状态及积压，不能无限保留。

源端事务审计失败仍整体回滚；归档不可达只阻断采集和核验，不改变既有业务提交语义。正常归档延迟目标 60 秒、超过 5 分钟告警；无可靠观测时为未知，空闲源不能只按最后一条事件时间误报延迟。首期健康输出供外部监控消费，不创建任何定时任务。异步归档不承诺未归档窗口零丢失，也不证明完全被接管源端的真实性或完整性。

查询先验证完整证据链和指定版本，按结构化事件名／Tenant 有界筛选；返回基线、检查点、归档时间、数量和验证状态。受控 CLI 查询及导出的实名身份、条件、结果数量先持久化到独立查询留痕前缀，失败不输出正文；不保存凭据、原始自由查询或请求体。查询留痕是访问记录，不允许作为原始业务事件插入。

### 8.3 验收与实际边界

T1 验证链连续性、摘要、边界预算、查询隔离、持久化前不确认及错误不输出部分结果。T2 在标准入口创建的独占 PostgreSQL logical Service 与独占对象存储中验证乱序提交／回滚、重传／确认丢失、并发采集、断网续传、实际保留拒绝及查询留痕。新 CLI 的编译、包自动发现和 T2 编排须同次登记。不得连接或修改本地共享 PG、MinIO 或现有服务。

标准验证：`make test-module MODULE=system GO_ONLY=1`；`make test-system-audit-archive` 为已登记的 Hosted-only T2，使用本次独占 PostgreSQL 15 logical 与从既有固定源码构建的 MinIO，测试和退出清理不接触共享 Infra。该门禁使用实际 `policy` 输出配置共享平台桶内的采集／审计身份，并验证租户拒绝、能力只读检查及普通对象 CRUD 不受审计保留影响；结果不证明真实 Infra 已部署、最高管理员物理防篡改或全部访问日志。其临时 MinIO 使用 tmpfs、随 Job 销毁，因此不得当作生产 WORM 保留部署。

对象存储模拟测试不计真实 WORM 通过；自建 MinIO 即使 S3 协议保留测试通过，也不能证明持宿主 root／磁盘管理权的主体无法物理篡改。真实 Infra 的租户前缀隔离、专用凭据、最高管理员信任边界及保留期限仍须在选定目标上做部署验收。真实保留测试仅用专用合成对象和事先确定的短保留期；未到期对象如实列为保留残留，不伪报清零，不为清理降低保留。

存储侧访问日志复用 Infra 已有能力，用于核对绕过 CLI 的直接对象读取、拒绝和策略变更；按实际覆盖范围报告缺口，首期不另建 B 或递归归档链路。CLI 的追加查询记录不是所有对象访问的完整证明；持有对象读取凭据的主体可以直接调用存储 API，不能据 CLI 测试通过宣称无旁路访问或完整查询审计。若项目要求任何正文读取都必须先由服务端审计，则需将凭据仅交给独立审计域的受控查询服务，不向人分发原始存储凭据；该额外入口及身份验证在实施前另行确认，首期不新增 HTTP 服务或复制业务权限模型。

### 8.4 分段、流式核验与只读到期计划（已确认）

唯一协议升级为 addp.audit-archive/v2，不保留v1采集或读取兼容分支；旧对象保持不动，不自动迁移、重建基线或换来源。旧根不接受为新协议根。已有v1存证交接须显式核清，不能把新初始化当历史连续证明。

首次初始化在同一个导出快照的只读事务内按id读取，逐分片上传；基线可跨多个段，不积存全部行。所有基线检查点完成后才条件创建唯一root.json，绑定最后基线检查点、来源和快照LSN。init输出根对象Key/Version/SHA256，由受控审计运维固定到两类私有配置的root字段；collect/verify/query/plan均要求该可信根，不能只依赖可覆盖的latest。初始化不完整保留受保护孤立对象/槽并停止，不自动覆盖或重建。

分片软目标4MiB，提交缓冲最多5秒；仅完整事务合批，单事务文本内存估算8MiB、对象硬上限16MiB。段按UTC日界、累计128MiB或256分片先到者封存，均在事务边界；超大事务拒绝而不截断。每个分片绑定段号、序号、前摘要、前提交位置及完整事务范围。只有分片指定版本/摘要/实际COMPLIANCE期限读回后，才确认其末尾LSN。封段检查点条件创建、至少20年COMPLIANCE保护，清单包含所有分片的Key/Version/摘要/数量和前驱检查点的同类引用；下一段只接已确认前驱。控制对象创建后读回实际COMPLIANCE截止，须覆盖存储创建时间起20年；缺少创建时间、期限过短或当前已过期均为未知。运行身份完全禁止修改Legal Hold（含ON/OFF及伪造条件请求），实际策略单独验收。

封段前只延长本段全部分片到统一保护截止，不缩短已有期限；截止须覆盖封段确认后365×24小时并留操作/时钟裕量，读回全部期限成功才发布检查点。活动分片从归档起至少365天保护。源和采集节点时间必须受控；时钟或期限无法确认时停止，不猜测已到期。控制证据与正文期限分别计算，不把20年应用到正文。允许受控延长原版本保护，不能缩短或换模式；首期无续期定时任务。部署管理者须在依赖中的根/检查点到期前受控延长并核验；未确认延长不能继续宣称该链受保护。20年不是永久保全，不能用创建后经过若干年的较短剩余期限否定有效历史，但到期后不再接受为当前受保护锚点。

跨段序号连续、来源/模式不变、前驱Key/Version/SHA完全匹配，首尾事务提交位置有序；LSN不要求数值+1。按对象存储分页流式走检查点和分片，不保存全链正文/对象列表；全链64MiB和10000批限制删除，单对象/段及结果预算仍有效。查询结果最多1000条且累计16MiB，相关范围全部核验并追加查询留痕后才输出。时间预算耗尽是未完成/未知，不能输出部分正文或PASS；结果仅覆盖固定根至明确观察检查点，不承诺截至现在绝对最新。检查点列出的已过期正文可读回验证摘要，但单列为保护过期，不影响仍受保护段的核验；未到期缺失、未经合法清理的过期缺失、影子版本或其他矛盾均未知。本轮没有删除/有效清理回执写入路径，任何正文缺失都不能当合法清理。

plan仅在auditor身份执行，严格只读存储，输出元数据不输出正文，不创建计划/批准/访问回执对象，存储侧访问日志另验。先核验全链，再逐段检查实际RetainUntil/LegalHold；只输出最旧连续已封段、全部对象过期且再过24小时宽限、无保全/异常的段；遇到未到期、保全、活动段即停止，不能跳着删除。输出绑定可信根和观察检查点、逐对象版本/SHA/期限、计划摘要及生成时刻；计划不是执行授权，日后执行前必须双人批准精确计划并重新核验。最多256个候选段/4096个对象/4MiB输出，超限明确未完成而非截断。接口和CLI均无Delete/ReleaseHold，首期不生成清理回执。

验收沿现有System Go T1、build-audit-archive和Hosted-only test-system-audit-archive；覆盖大于8MiB基线、超过64MiB/10000批流式链、跨段反序提交/回滚、确认丢失、断网恢复、20年控制保护、禁止任何Legal Hold写入、期限延长及提前删除/缩短拒绝、过期内容与当前保护区间区分、只读计划零写入及清理身份越权拒绝。真实365天期限用实际读回/拒绝证明；时间边界另用可控时钟合成测试，不冒充已运行365天。真实 Infra 租户隔离/访问日志实际覆盖/容量及未来清理另行验收，不设定时任务。


### 8.5 独立日志接收端 B 的限定协议（非首期部署要求）

本节保留已经独立验证的日志投递协议及其边界，不作为当前 Infra 平台桶审计归档的必需链路。首期存储侧访问日志复用 Infra 已有能力，按实际覆盖范围记录缺口；不另建 B，不以旧 B 协议测试通过替代当前桶的隔离、保留与访问日志验收。

B 复用本模块的 S3 COMPLIANCE 读写适配，使用独立 `access/<source UUID>/` 命名空间及 `addp.audit-access/v1` 协议，不套用 PostgreSQL LSN 或重建事务基线。A/B 为不同虚拟机及数据盘，B 存储凭据不交给 A；业务三员无主机、虚拟化、磁盘、备份和根密钥权限。底层最高管理员仍在信任边界内。真实部署由 Infra 另行确认，首期只实现和隔离验证，不注册开发服务、不设置定时任务。

单一入口为独立进程 HTTPS `POST /api/v1/internal/audit-receipts`，只给固定来源的 MinIO 原生 audit webhook 调用，不进入 Gateway、Console、System 用户 API 或 Swagger。私有配置绑定来源 UUID、预期 MinIO deploymentid 和独立至少32字符 Bearer token；禁止根据正文、MinioDeploymentID 头或 URL 自选来源。TLS 必须校验证书，接收器不提供明文监听或代理头认证。按当前固定 MinIO 版本接收 JSON/NDJSON 对象流，单次最多4MiB/1000条；完整解析、字段验证和计数校验后才写入，非法、超限或不完整批次均不确认。不接受压缩请求；不静默截断。

只保存显式字段投影：版本、来源 deploymentid、时间、API 名称/桶/对象及多对象版本、requestQuery.versionId与responseHeader的X-Amz-Version-Id两个明确白名单版本字段、状态码/状态、请求ID、远端地址、非秘密 accessKey/parentUser 身份。除上述两个版本字段外的请求/响应头、query、claims、tags、任意错误正文和 User-Agent 不存储；完整原始字节只在有界内存计算摘要，既不落盘也不输出。投影是审计元数据，不含对象内容；资源名和身份仍属受控审计数据。不能把脱敏投影称为原始 HTTP 报文存证。

首次 `receiver-init` 条件创建20年保护根并输出 Key/Version/SHA，部署管理员固定到配置。`receive` 必须携带这个根启动。每次投递以认证来源及完整原始字节 SHA256 定位正文；同内容重送核清原版本，不按 requestID 去重，异内容不得覆盖。正文条件写入并读回确切版本/摘要/实际至少365天保护，孤立正文重试先将原版本延长并读回至可覆盖本次回执创建后至少365天，再创建带连续接收序号、前驱引用、正文引用、原投递摘要、数量和首次正文存储时间的20年回执，读回成功才返回204。无可变数据库或 B 第二份本地缓冲；写入确认丢失先核清，失败返回503，整个批次不确认。单正文对象先于回执的孤立写入由同内容重试接续，不删除。A 忽略响应体，因此回执保存在 B，不能声称 A 已核验回执。

B 同来源首期单进程串行接收；请求不排无界队列，繁忙返回503。条件写入和前驱检查使误开的并发进程冲突拒绝，不形成双路线。重启从固定根按键序流式核验回执和正文；每次接收核验既有链后再追加，内存不随总正文增长，15秒存储预算耗尽返回503不报成功。首期没有吞吐容量承诺，较长链的索引优化需保持同一证据协议。`receiver-verify` 为只读核验，输出观察末回执；可在配置固定最近外部保存的 checkpoint，缺失、倒退、分叉、影子版本或摘要错误均未知。正文保护到期前须受控延长；缺少有效延期时停止确认，不能把仍可读取当作仍受保护。仅固定根不能发现整个末尾被最高权限回滚；只有独立保管的较新检查点才能证明其前面的尾部未丢失。空链不是 A 无操作证明。首期不清理、不提供删除或 Legal Hold 写入，不自动建立替代根。

A 只获得 B 接收凭据；B writer 只列举/读回自己来源、条件追加正文/根/回执及允许延长期限，拒绝删除、缩短、Legal Hold 与桶管理；核验身份仅列举/读指定版本。正文至少365天，根和回执自存储创建起至少20个UTC日历年，允许受控延长。Loki/Alloy 仅可从已确认对象重建检索，故障不影响 B 接收；本轮不新增投影服务或给予 Loki 证据写权限。B 自身存储访问的旁路、主机及管理日志需由 Infra 独立收集，不能将 B 输出回送 B 造成递归。

A 原生队列不改造：内存尚未落盘、无 fsync 的落盘窗口、队列满、损坏条目或有限重试耗尽可能丢失；B 只能证明已确认范围。断网容量、队列告警及重启后的请求集合对账必须独立验收，无法证明的缺口标未知。禁止以 B 204、连续接收序号或 Loki 无报错宣称端到端零丢失。

T1 使用内存 Store/HTTP recorder 覆盖认证来源、字段投影、批次预算、读回失败、响应丢失重试、重启、并发冲突、影子/缺失/锚点倒退；既有 `make test-module MODULE=system GO_ONLY=1` 自动发现。T2 扩展既有 `make test-system-audit-archive`，只在 Hosted 独占 MinIO 验证真实版本/保护/权限、HTTP确认丢失与重启、存储不可达不确认。测试接收器先监听本机动态端口，再将地址交给 A，使用同一监听套接字验证实际 503、拒绝期间零回执及恢复后三条已知事件的对账。A 原生队列的崩溃/满盘已知边界不冒充修复；实际内网断网时长、全量访问覆盖及容量留给 Infra 部署验收。构建仍使用 `make build-audit-archive`，无新依赖、数据库或工作流。


B 保留拒绝的验收区分存储 WORM 约束和 IAM 条件：当前固定 MinIO `9e49d5e7a648f00e26f2246f4dc28e6b07f8c84a` 对尚在 COMPLIANCE 保护中的既有精确版本，先禁止缩短，再检查允许延期的策略，返回 HTTP 400 / `InvalidRequest` 及明确的 WORM 消息；不能把它误报为操作成功，也不能把任意非空错误当作保护成立。每个受验正文／根／回执版本须先读回成功延长后的实际模式和期限，再执行未来但明显过短的期限请求，记录安全的 S3 错误类型／码／状态／消息、Key／Version及前后期限；独立只读身份须确认同一精确版本、内容摘要、COMPLIANCE模式和延期后截止均未改变。网络错误、签名错误、其他400或500均不计通过。另对新正文／控制对象的过短保护请求明确验证403 / `AccessDenied`且未产生对象，保留两层保护的独立证据；不放宽策略或缩短期限。

原生队列重放验收的只读观测不获取接收器投递锁，只从已核验回执引用的精确版本统计三个已知请求，孤立正文不计确认。阶段日志仅输出固定请求集合的响应／回执计数和错误类型；失败清理前另保留本 Job 来源队列文件数及占用量，不输出投递正文、密钥或任意对象名。历史间歇失败与后继通过分别保存，后继一次通过不能证明历史唯一根因已修复。

### 8.6 构建与受控操作入口

正式构建：`make build-audit-archive`。先运行只读 `addp-audit-archive check-store --config /受控私有路径/collector.json`，核对平台桶版本和 Object Lock 均 Enabled；不连接 PostgreSQL、不上传探针、不修改桶，也不证明 IAM 隔离已验。正式归档命令先执行同一能力检查，失败即停止，不自动启用锁或修改全桶默认保留。随后运行 `addp-audit-archive init --config /受控私有路径/collector.json` 显式建立唯一快照基线，随后以前台进程 `collect --config ...` 消费同一复制槽；不注册到 ADDP 开发启动或设置定时任务。持有专用审计身份的操作者使用 `verify --config /受控私有路径/auditor.json`，或 `query --config ... --event-name iam.example --tenant-id 123` 做有界核验；筛选不授予权限，首期不向 Tenant 角色发放原始归档凭据。stdout 为机器可读结果，失败只返回安全本地化提示。

只读到期计划使用 `addp-audit-archive plan --config /受控私有路径/auditor.json`，限制与未完成项统一见[8.4](#84-分段流式核验与只读到期计划已确认)。

配置文件必须是非符号链接的私有普通文件（权限 0600 或更严），启动时不读取根 `.env`。两类配置分别部署，不混放原始数据库凭据与人类查询凭据。以下仅为占位示例；init 配置不带 root，成功后将输出的完整根对象引用绑定到 collect 与 auditor 配置，不能只按来源编号信任新根：

```json
{"mode":"collector","source_id":"由部署生成并固定的 UUID","endpoint":"https://Infra对象存储端点","region":"目标区域","bucket":"system","access_key":"独立注入","secret_key":"独立注入","retention_days":365,"postgres_dsn":"仅独立采集身份，postgres://独立用户:独立密码@权威主库/数据库?sslmode=verify-full&sslrootcert=/受控证书路径/ca.pem","slot":"addp_audit_archive","publication":"addp_audit_archive"}
```

`auditor` 配置使用同一来源／端点／区域／桶及已批准期限，必须加入init输出的完整`root`对象（`key/version/sha256`），仅替换为该实名审计身份的独立存储凭据、设置 `actor` 为部署绑定的 UUID，删除 `postgres_dsn/slot/publication`。存储策略将凭据绑定到 `audit/queries/<actor>/`，其他 actor 前缀不可写；`actor` 不接受命令行覆盖。采集和审计身份均须能读取桶的版本及 Object Lock 配置，但不能更改它们。所有连接要求 HTTPS／PG 完整服务端证书校验，不回退明文、多主机或 Infra root 凭据。

来源部署管理员通过既有受控迁移／运维流程启用 `wal_level=logical`、有限 `max_replication_slots/max_slot_wal_keep_size`，并建立只含 `system.audit_logs`、`publish='insert'` 的 publication。独立采集登录只授予所需 `REPLICATION`、`USAGE ON SCHEMA system`、`SELECT ON system.audit_logs`，不得为 SUPERUSER、表 owner 或 migration owner。程序不创建这些角色／publication、不启停数据库、不自动重建失效槽。

独立接收端 B 的部署前提和证据协议见[8.5](#85-独立日志接收端-b-的限定协议非首期部署要求)，其配置与平台桶 collector/auditor 配置分开：

私有配置 `mode=receiver`、`source_id`、`deployment_id`、独立 S3 `endpoint/region/bucket/access_key/secret_key`、`retention_days=365`、`listen`（显式IP:端口）、`tls_cert/tls_key`（绝对路径）及 `receiver_token`（独立至少32字符随机值）；初始化输出的 `root` 必须固定后才可 receive。`checkpoint` 可固定外部保管的较新末回执。只读核验配置使用 `mode=receiver-auditor`，去掉监听、TLS和token，使用独立只读存储凭据并固定root/checkpoint。A 配置 Authorization 为 `Bearer <receiver_token>`，原生队列投递至 HTTPS `/api/v1/internal/audit-receipts`，不得把密钥放命令参数或根 .env。204仅表示完整投递已受保护落存并读回，错误无正文、不回显凭据。
