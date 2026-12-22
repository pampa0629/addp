# System IAM 数据模型与迁移规范

System 负责 IAM 持久模型、事务和迁移。按[事实边界](#一事实边界)、[源授权办理](#源授权办理协调底座)、[迁移演进](#十二迁移演进)和[验证](#十三验证)查阅。

租户功能权限收敛：Role Assignment 只支持 Platform / Tenant，租户角色与分配请求不接收组织范围字段。旧部门／项目组分配先保留完整审计再退役，不升格为租户授权；范围目录、AuthContext 与数据库约束同步收敛。部门、项目组、部门层级、账号与全部组织成员关系保持原事实，源数据 Grant 与 Catalog 业务授权不在此次 IAM 收敛中改写。

## PostgreSQL 与 MySQL 关系表写入

PostgreSQL 358、MySQL IAM 49 与授权目录 19 沿用 `engine_access_grants` 和撤销记录。已有读取授权、NFS 目录新建和 CDC 专项批准不变。升级只登记租户可配置的 `system.engine_access_grant.approve`，不向内置角色、历史任务或已有授权对象补权。

PostgreSQL 359 和 MySQL 授权目录 20 为 `engine_access_grants` 增加可空的 `creator_origin_id`。既有行保持空值，无历史补权。自动来源 `table_creator` 绑定同租户、引擎、目录路径、数据项、人员和成员关系的原任务产出授权。按原授权号和动作唯一，不能通过普通授权接口指定来源。

- MySQL 平台库沿用 IAM 49。授权目录由 19 升至 20，先安装新触发器，核验后再退役旧触发器。受限存储过程 `persist_source_grant` 从版本 2 升至 3，新增原授权号参数，普通授权传空值。运行账号仍无授权表直接写权限。升级按标准准备入口执行，存储过程及 System 需配套更新。
- Transfer 普通任务支持在 PostgreSQL 或 MySQL 业务库[首次新建并提交原表](../../docs/spec/authorization/上传与任务产出初始授权.md#首次新建与真实提交)。System 在事务外核对同次提交摘要和实时物理身份，在原授权事务内复核业务主体、执行资格、来源、Meta 识别结果及引擎版本。仅首次、非重试且符合初始签发规则的产出可获六项长期维护权。初始读取的截止不变。签发、结果和审计一并提交或回滚，历史重放只读原结果。
- 维护授权不含读取、同级新建或其他表。无提交摘要或已知对象被替换时不签维护权，临时无法核验按原待办续办。当前有效写权限按原表物理身份重新计算。未接入原表证明的引擎或生产者一律不凭名称补权。
- 签发沿用 `POST /api/v1/system/engines/{id}/access_grants`，每个动作独立提交。除现有办理权限和引擎管理范围外，关系表写入还须具备上述批准权限。整引擎、指定 schema 或 MySQL database 使用递归节点。精确表提交 Meta 指纹和预期边界摘要，System 将核实后的边界与登记连接版本及当前原生表身份一起计算摘要。
- 个人、部门及项目组均可获得「创建」（父范围新建、修改结构、删除整表）及「写入」（插入、更新、删除记录及覆盖）。创建涵盖范围内他人创建的表。仅 `drop` 动作要求显式提交 `confirm_drop_grant=true`，与授权动作一起审计，不能用来确认实际删表。历史授权按原动作生效。
- 管理人员可在同路径 GET 传 `effective_write=true`、`recipient_type=user`、`recipient_id` 和 JSON `catalog_path`。按动作归并当前来源，`inspection.sources` 保留原接收方、路径、期限及撤销所需的 `request_id`。新建只在父范围查询。普通列表中的 `write_unverified` 仅显示规则，未核验目标。历史查询不接受 `effective_write`。
- 精确表核验仅支持可识别的 PostgreSQL 普通持久表及 MySQL InnoDB 表。分别核对集群、库、命名空间和表 OID，或实例 UUID 和 InnoDB 表 ID。现有连接不能读取 `pg_control_system()` 或 `information_schema.innodb_tables`、名称无法精确对应或表已不存在时，返回无法核验，不替管理员扩大数据库权限。原生身份变化后需重新确认，父范围授权仍可独立匹配。
- 用 `POST /api/v1/system/engines/{id}/access_grants/{request_id}/revoke` 撤销所选来源，再查当前剩余来源。无需连接已失联的目标库即可撤销。管理查询不发放凭据，也不替代执行前和提交前的授权核验。

## Develop 定时受控文件子执行（2026-11-17）

新增前向迁移 `000302_develop_scheduled_file_inputs.up.sql`，替换同一 `guard_develop_file_authorization`，允许已有 Orchestrator 定时父执行派生只读文件子执行；根 Develop 仍仅手动。父子触发方式必须一致，仍绑定同租户真实 User／Membership／授权版本、原 running orchestration 的有效租约及原 pending／running 子执行。原 Scope、完整来源、固定预算和无覆盖保存约束不变；不发布 Permission、不绑定角色、不改 Grant、不补造历史来源，也不修改已应用迁移。签发及实际读取继续由 System 复核当前权限、源规则与冻结版本。标准验证复用 `develop-file-inputs` 前向升级及 `develop-file-authorization` 的真实 PostgreSQL 分组；Develop 原 Owner PostgreSQL 门禁验证入队及原父 claim 冻结。

## 持续节点 Grant 与源 Deny 退役（2026-11-02）

`000270` 扩展既有路径约束与引擎 profile guard，允许 MinIO bucket／普通 prefix。`000295` 再开放递归服务根。均沿最小身份机器权限核验，不改历史 Grant、期限、撤销或审计。整体容器仍走精确 DataItem，节点授权不把元数据边界升级为内容读取。

FileGDB 精确源表授权（实施中）：沿用 `execution_authorizations.source_read_scope`，新增只用于 Manager 发起、Transfer 执行的 `filegdb_source`。范围冻结完整执行配置摘要、PostGIS／MySQL 原生单表的身份及边界摘要、引擎版本。签发要求同一用户的精确待执行任务、现有两项 Manager 功能权限和当前源 Grant。消费只允许固定 Transfer Runtime 的当前租约，重新读取 Meta 和源规则后返回同版本的受控源引擎连接。既有通用引擎访问接口拒绝消费此授权。数据库迁移不改写已有授权、角色或 Grant。实际 Manager 派发、下载和 Hosted 验收分别登记。

**持久模型**　`engine_access_grants` 同表保存精确项和持续节点，不建目录 ACL。`000266` 首期仅 PG 根／schema，后续按上文逐引擎扩展。Deny 退役、并发去重与升级校验见[源读取规则与退役迁移](#源读取规则与退役迁移)。

| 目标 | 直接 Grant 请求与覆盖 |
|---|---|
| 精确 DataItem | 指纹、边界及预期摘要，不传 `node_recursive`。批量选节点仅冻结当时的叶子。 |
| 持续节点 | 真实 `catalog_path` 和显式布尔 `node_recursive`，禁指纹、摘要、文件组成或 whole。非递归限直属项，递归含后代，有效期内新识别项也可命中。 |

两种请求严格互斥。System Runtime 经统一 Meta Client 与专用只读机器 Permission 核 Tenant、Engine、完整类型化路径和存在状态。按当前 DataItem 边界、路径段及距离匹配，禁文本前缀、网页自报或导航缓存。`/engines/{id}/authorization-nodes/query` 另核人员读取权限及引擎管理范围。分页只取直接 server／schema 节点事实，不返叶子、统计、内容或技术属性。人员不得直调机器端点。

当前列表解释覆盖来源，历史只记原签发目标，不展开为叶子授权。改范围、递归、动作或接收方须撤销后新签。组织退出、到期和撤销均在下次正式校验按剩余来源裁决。

**验收**　主路径、最小节点事实及前向迁移通过本地 PG T2。`516822366` 的[限定正式证据](../../docs/spec/testing/evidence/资源读取与预览历史证据.md#envi-双文件读取与-cog-hosted-t4)仅覆盖 MinIO bucket／prefix、ENVI → Manager 实读、未来新项、撤权、到期及清理。共享 Client、协议守卫、System 前端、Console、PG T4 各自核验，不能外推至其他格式、引擎或完整授权表单。

## 直接授权简化（2026-10-31）

直接签发核 Grant 创建 Permission 与引擎管理资格，不依赖平台模块启用或 Catalog。业务批准保留，双方共用[同一授权规则](../../docs/spec/authorization/直接授权与业务交接.md#556-直接批准与授权管理)。精确项只收指纹、边界、接收方、动作、期限、原因与命令编号。候选树仍分人员源授权读取与 System Runtime 的 Meta 身份清单机器权限。批量选择按[节点与精确项](#持续节点-grant-与源-deny-退役2026-11-02)区分，准备失败或取消零写，逐项签发、返回及原编号恢复。

迁移删除 `engine_access_direct_permissions`、触发器及 Grant 的 `direct_permission_source/version` 列和约束，旧接口、Tab 和请求字段退出。停用专用权限，清角色关联并使旧权限失效，保留 IAM 发布历史、角色分配和通用审计。清旧 Grant、Deny、撤销及业务办理记录，任务产出只留拒绝重放键，不重签。

System Go T1、PG 迁移／engineaccess／API T2、前端交互与构建通过。跨服务 T4 和开发库升级待核，须验无资格拒绝、双入口、旧接口退出、多选递归去重及 whole 叶子。

## ENVI 精确文件扩展（实施中）

前向迁移扩展同一 `valid_source_file_composition`：ENVI 仅同目录、两个必需文件，主角色 `raster`、另一角色 `header` 且扩展名 `.hdr`。SQL 的唯一 `valid_manager_file_scope` 替换模型专用函数，保留原模型闭合范围，SKP 不开放。pending 触发器按真实 task type 区分 Model3D 和 COG 配置版本与组成；不重建 Grant、EA 或新增权限。验证沿 `make test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS="--package engineaccess --test file-composition"`，覆盖 NFS／MinIO 完整批准、旧清单失效、当前 Grant 撤销、当前用户与目的隔离；没有实际 Hosted 前不记完成。

### GRIB 气温地图的 COG 源授权

System 的既有 Manager 文件组成校验和执行授权数据库触发器接受 NFS 文件或 MinIO 对象中的单份 GRIB 原件。组成只包含一个必需的 `container` 主成员，使用原件路径和 GRIB 扩展名。签发仍限当前人员发起、尚未领取的 `raster_cog_generation`；冻结的组成与执行保持一致，且只能绑定对应存储引擎。前向迁移只更新现有校验函数，不改 Grant、角色、既有执行授权或其他格式的准入。默认 System IAM PostgreSQL 门禁验证迁移前拒绝、迁移后两类存储通过及拒绝反例。定向入口为 `make test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS="--package migration --test manager-grib-cog"`。

## Develop 精确文件执行授权（实施中）

同一 Execution Authorization 增加不可变 `develop_file_scope`，仅当前普通 User 的 Develop/manual/root/workflow/bounded、MaxAttempts=1 用途；不复用 Manager 私域来源 sum，不新增 Grant 或角色关系。System 在 IAM 锁外读取 Develop 唯一私有 Intent 投影和 Meta 完整内容事实，再在事务内重核原始公共执行配置、Actor、current User/Service 凭据、全部当前源规则、真实 attempt/lease 与 DB StartedAt 固定截止。通用 engine-accesses 不得消费该范围；保存批准未接线和 GeoPackage 内容组成尚未正式准入时保持关闭，metadata_target 不产生内容读取权。

结构迁移及生命周期验证沿 `make test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS="--package iam --test develop-file-authorization"`；默认 IAM AgainstPostgres 门禁自动发现同一测试。该组 Owner/Meta 事实与源规则准备为显式测试双，不代表真实 GeoPackage Grant、OAuth 签发流程、实际数据读取或 Hosted/T4；精确事实/源规则守卫另在 engineaccess 验证，权限发布及真实业务证据分别补齐。

前向迁移 000275 在同一 EA 增加可空 `develop_file_business_deadline`，不是新的授权实体。仅同一真实 running 执行的首次精确读取可将其从空值封存为原 StartedAt＋预算及更早授权／资格上限；数据库禁止清空、修改或跨用途赋值，既有 Scope 和 EA 到期不改写。pending 不写截止。短租约与机器 Token 只约束本次 `expires_at`，续租不能修改已封存的 `business_deadline`。当前源／人员资格每次仍需复核，不能消费旧观察作为 Allow。验证复用既有 `--package iam --test develop-file-authorization` 和 migration 完整 Runner 门禁，不新增实际角色或 Grant。

**私有文件机器权限**　两项均为 Tenant 低风险 Permission，禁止定制、委托。发布到既有机器角色时复用成员关系和分配，不新增 Assignment、人员权限、其他服务权限或数据 Grant。Role Permission 触发器推进受影响机器授权版本并撤旧 Token Family，新租户走角色初始化。

| 迁移 | 生效范围 | `--test` |
|---|---|---|
| 000274 | 只登记 Owner 事实读取 `develop.file_execution.read`，不写 Role Permission、不赋 System 读取权、不升版撤令牌。保留原定义校验。 | `develop-file-definition`（仅 migration） |
| 000291 | 将该读取权限发布给 `tenant.system_runtime`，真实 OAuth 与共享路由守卫验机器资格。Develop 本地事实读写另走 Owner 门禁，跨模块 T4 待验。 | `develop-file-runtime` |
| 000293 | `system.workflow_private_files.execute` 绑定 `tenant.develop_runtime`，验升级、真实 OAuth/AuthContext 和 Python Runtime 守卫。只处理测试请求，不部署 Runtime 或计算业务。 | `workflow-private-files` |

定向用 `make test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS="--package migration --test develop-file-definition"`，按表替换测试名。两项发布还须以 `--package api` 验证，均纳入默认 migration／API 门禁。Python 默认 `engines/geopython-workflow/venv/bin/python`，可用 `ADDP_WORKFLOW_PRIVATE_FILES_PYTHON` 指定。与 CI 一样只需 `common-python` 和 `scripts/test/workflow-private-files-auth-requirements.txt`，无需 GDAL／GeoPandas。已选测试缺解释器、依赖或真实 PASS 均失败。

## 一、事实边界

System 是 ADDP 唯一 IAM 逻辑权威，负责 Principal、账号、认证方式、Tenant Membership、组织关系、Role/Permission、会话、OAuth 协议事实和 IAM 安全审计。

业务资源和资源级授权事实仍归对应 owner。System 不复制全平台业务资源，也不建立中央资源 ACL 大表。

**事实与签发**　System 不跨 schema 读 Meta。`000205/000206` 将不可委托、不可定制的 `meta.authorization_facts.read` 分别授予 `tenant.system_runtime`、`tenant.catalog_runtime`。各用自身租户服务凭据调用 `common/client.MetaClient.ReadAuthorizationFacts`。角色触发器升版，迁移撤旧 Token Family，不增人员分配或 Grant。

`engine_access_grants` 唯一保存不可变规则。`request_id` 唯一标识命令，`approval_mode` 仅记来源。Catalog 须有同编号 `catalog_request_id` 的 accepted 回执并核原窗口。直接授予走[直接授权](#直接授权简化2026-10-31)，任务产出走独立规则。回执不授权。同号同参只恢复历史，不续期或恢复已撤销关系。

`POST /api/v1/system/engines/:id/access_grants` 直接授予，`GET /access_grants` 和 `/access_grants/history` 查当前关系与历史。创建、读取、撤销各核独立权限及当前引擎管理资格。管理核查、新批准及读取在 IAM 锁外取 Meta 边界／源结构，事务内复核资格，写操作与审计原子提交。分页、撤销及元数据观察见[PG 元数据核验](#pg-元数据查看动作与查询核验实施中)。

**同步观察**　`engineaccess` 拒绝嵌入写事务。独立 Repeatable Read 事务复用 `ResolveUserAccessToken`，Tenant、Principal、Membership 与授权版本只取自当前真实凭据。规则查询与凭据投影共用快照，外层提交或回滚，无嵌套保存点，OceanBase 也不执行 `SAVEPOINT`。一条 SQL 在同一数据库时刻按主体、直属组织、引擎和[现行来源并集](#源读取规则与退役迁移)逐项判断，查询后按墙钟再核 Token 期限。

观察不存取源库业务数据、不持仲裁或 IAM 写锁、不记凭据和授权审计。规则覆盖只说明当次来源资格。功能权限、Client Scope、执行范围与 Security 由实际入口另核。

执行阶段的服务身份资格检查复用 IAM 主体锁与租户上下文读锁。在 OceanBase 上，持有主体读锁槽后读取该主体的租户成员记录。成员状态变更由受控过程取得对应主体的写锁，运行身份仍只有受保护成员表的读取权限。

**Manager 与 Meta 只读入口**　均收 1–200 个完整目标，用同一快照核凭据、功能、Client 和来源。委托须匹配唯一 audience 和单个 Scope，IAM 核来源 Token Family、原用户、成员、授权版本、Client、AgentRun 与 ToolCall。不得降格为普通 User、扩至相邻 API 或以机器替人，结果不可缓存为许可。

[独立观察](../../docs/spec/authorization/读取裁决与查询绑定.md#554-逻辑资源目标与执行约束)用 `POST /api/v1/system/engine-access/read-observations/current-source`。限当前租户第一方／OAuth User 或 `manager` 的 `data.preview` 委托，核 `manager.data_item.read`。System 自取 Meta 事实，不接收自报身份、绑定或执行，不访问源端和 Catalog。源离线也能查 Grant。任一目标无覆盖则整批拒绝。成功只返 `observed_at`，不存请求副本，HTTP 审计只记元信息。

受管 FTP／NFS 模型结果须普通用户提交同次 `expected_source`。MinIO 整表 Parquet 限普通用户、一个 Meta 表根和当前精确 read Grant。PG 实际预览及剖析结果分别走 `read-checks/manager-pg-preview`、`read-checks/manager-pg-profile-result`，另核 `addp-manager` 的 `system.manager_pg_read_check.execute`。完整 ReadSet、同一 PreparedQuery 及 Security 见 [Manager 读取路径](../../manager/docs/数据预览与资源树实现规范.md#关系表与集合的来源核验)。

### PG 元数据查看动作与查询核验（实施中）

关系、历史和账号观察按所选平台库在单条语句内取总数、当前页及对应撤销事实，空页仍返总数。按动作分组，保留各来源撤销锚点，不跨动作撤销。MySQL 实库核重签、节点筛选、到期及历史。`000260` 只扩动作约束，首批 PG，不回填或补权。现行 [metadata_read 与 read](../../docs/spec/authorization/目录责任与来源权限.md#5511-元数据查看与数据读取)共用 Grant、期限、组织及撤销事实。

Meta 经 System Client 调 `POST /engine-access/metadata-checks/meta-query`，遵循上节身份限制。须 `meta.catalog.read`，允许第一方／OAuth User 或 `meta` 的 `resource.children.list`、`resource.ancestors.get` 之一。只传目标，不收主体、权限、自报边界或 Allow。System 锁外取 Meta 事实再复核，只返各原目标、可见布尔值与统一时刻，不泄漏来源或原因。

分页、计数和祖先投影前须核全量候选，失败不得回退租户全集。只展示结构白名单，样本和统计另核读取权与 Security。后台采集不能替代浏览者，System 接口通过不证明所有 Meta 出口已隔离。

**撤销**　`000183` 的 `engine_access_grant_revocations` 以办理 UUID 唯一引用 Grant，只追加同租户 User 的 Principal、Membership、数据库墙钟和必填原因，禁 UPDATE／DELETE／TRUNCATE。`system.engine_access_grant.revoke` 不默认分配或推进存量授权版本。核当前账号、Token、独立权限及有效管理委派。引擎停用或失去目录能力仍可撤销，不放宽新授条件。

`000184` 触发器拒绝 `at_time` 到期后首次撤销。写前及高风险审计后提交前均核期限，失败同事务回滚，不改历史。已撤销同参重试先核操作者再读历史，不受后续到期或五分钟办理窗口限制。`until_revoked` 可主动撤销。

IAM 权威表位于 PostgreSQL `system` schema，只允许 `system/backend/internal/migration/sql/*.up.sql` 单向迁移。IAM 表不得进入 GORM `AutoMigrate`，运行时不得根据表存在性补列、建表或写兼容种子。

## 二、统一字段规则

- 主键使用 PostgreSQL bigint，API 中以十进制字符串表达 IAM ID；
- 时间使用 `timestamptz` 和数据库时间；
- 浏览器认证、MFA、Context Selection／Switch、Token Family 签发及刷新统一通过 IAM Repository 读取数据库 `statement_timestamp()`，不默认读取应用时钟；读取失败必须回滚，不回退应用时间。取锁后再读取当前语句时间，不能使用等待锁之前的时间或固定事务开始时间判断过期。AuthContext 快照在同一查询中读取该时间；一次判定复用同一个时间值。登录认证时间来自成功认证事务，跨事务传递时保留原事实；MFA 与上下文转换不延长已有 Family 最终期限。TOTP 计数与过期判断使用同一数据库时间，保留既有防重放规则。服务的时间依赖显式包含 Context 与 Repository，仅测试可注入受控时间读取器，正式装配使用唯一数据库读取实现。
- 生命周期使用显式状态，不使用可产生歧义的通用 `is_active` 替代完整状态机；
- Principal 授权事实变化必须推进 `authorization_version`；
- IAM 安全事实和对应审计事件必须在同一数据库事务提交；
- Token、Code、一次性 Secret 只保存不可逆 Hash；密码保存自适应 Hash；MFA Secret 使用独立密钥加密。

凭据校验的内部失败诊断必须从实际消费的快照取证，不以失败后重新查询的时间代替原始校验时间。诊断只保留固定条件码、数据库时间、凭据创建／认证时间及相关过期边界，以及已查到凭据的记录类别、内部记录 ID 和 Family ID，不保留 Token、Hash、完整快照或身份详情。记录类别区分 `access_token`、`resource_access_ticket` 和 `delegated_access_token`，避免不同表的相同 ID 被混用；格式错误或查无记录时不得伪造 ID。诊断随内部错误传递，System 的 AuthContext 拒绝运行日志只输出固定原因和内部记录引用，契约见[登录认证统一要求](../../docs/spec/addp登录认证的统一要求.md#24-认证凭据日志边界)。内部原因和引用不加入 HTTP 错误正文；未授权错误语义和现有有效性判断保持一致。该证据只证明一次校验的触发条件，不能单凭创建时间较晚就断言宿主机或数据库的时钟同步故障。

数据库约束中与上述事实相关的取时必须同步：稳定 Tenant Administrator 和 OAuth 身份上下文的有效期判断，以及 Authorization Request 完成、OIDC 认证和 Device 决定的未来时间拒绝，使用 `statement_timestamp()`。同事务写入已经发生的语句时间事实，不得被早于该事实的事务开始时间误判为未来或尚未生效；真正晚于当前语句时间的事件、未生效／已过期授权、非法身份和不可变事实修改仍须拒绝。修订通过前向迁移替换原函数，不改写已应用迁移，不重建触发器、不改写历史数据，不保留旧取时分支。

## 三、身份与凭据

### 3.1 Principal

`system.principals` 是 User 和 Service Principal 的统一授权主体，保存主体类型、状态和授权版本。业务模块跨服务只引用 Principal ID，不复制用户名、邮箱、密码或 Role。

`system.principals.security_locked` 默认为 false，独立于 status，仅普通 User 可切换。按 ID 顺序锁住操作者和目标，重核权限及目标版本。每次切换只推进一次授权版本，锁定时撤销所有 Token Family，消费未完成的 MFA 挑战、登记和上下文选择票据。高风险审计 `iam.user.security_locked` / `iam.user.security_unlocked` 与状态原子提交，记录操作者、目标、原因、版本及撤销数量，不记录凭据。登录证明在签发时复核认证时的授权版本。见[认证要求](../../docs/spec/addp登录认证的统一要求.md#用户级安全锁)。

### 3.2 User 与 Local Account

`system.users` 保存自然人资料，不保存 Tenant 归属、Role 或密码。`system.local_accounts` 保存本地登录标识和 Password Hash。

旧 `users.user_type`、`users.tenant_id` 和默认 SuperAdmin 已删除，不是兼容字段或迁移输入。

### 3.3 Service Principal

`system.service_principals` 保存工作负载身份。Service Principal 通过独立 Confidential OAuth Client 和 Client Credentials 获取短期 Access Token，不能使用用户密码、平台三员 Role 或共享 Internal API Key 模拟 User。

### 3.4 MFA

`mfa_credentials`、`mfa_challenges` 和 `mfa_enrollments` 保存 TOTP 凭据、一次性验证和登记状态。

TOTP 登记完成和 Browser step-up 都创建新的 AAL2 Token Family，再撤销原 Family；不得原地修改既有 Family 的认证事实。登记、验证、Family 转换、Token 签发、旧 Family 撤销和安全审计必须处于同一事务。

## 四、Tenant 与组织

`tenants` 是业务隔离边界；`tenant_memberships` 表达 Principal 进入 Tenant 的有效关系。一个 User 可拥有多个 Membership，但一个 AuthContext 只能选择一个 Tenant。

新 Tenant 必须原子创建：

1. 创建 Tenant；
2. 为指定普通 User 创建首个 Membership；
3. 创建首个 `tenant.administrator` Assignment；
4. 写入初始化事实和安全审计。

初始化后的非关闭 Tenant 必须始终保留至少一名稳定有效的 Tenant Administrator。约束延迟到事务提交前检查，禁止通过分步 API 或直接 SQL 留下无管理员 Tenant。

`departments` 和 `project_groups` 都严格属于单个 Tenant。Department 是稳定组织结构，Project Group 是跨部门协作集合，二者不得互相替代。成员关系变化必须推进受影响 Principal 的授权版本。

### 4.1 组织管理聚合与公开 API

Department、Project Group、Department Membership 和 Project Group Membership 都是可独立读取、具有独立生命周期的主资源，统一使用非空正整数 `version` 作为乐观并发版本。所有更新、停用、关闭和成员关系结束操作必须在同一事务中按 `tenant_id + id + version` 原子校验、写入并递增版本；版本冲突不得产生组织事实、授权版本或审计副作用。

Department 使用 `active` / `disabled` 生命周期。Department 是可被 Catalog 等 owner 软引用的稳定组织身份，不提供物理删除 API；停用后不允许建立新的成员关系或责任引用，既有历史仍可解析，允许管理员显式恢复。创建时管理员必须自行填写 code，界面明确提示必填且创建后不可修改；System 校验当前 Tenant 内 Department code 唯一。层级更新必须继续满足同 Tenant、无循环约束。部门结构变更必须持有当前 Tenant 的结构级事务锁，生命周期变更与成员关系写入必须锁定同一 Department 聚合根，避免并发创建循环或在停用过程中新增成员。

Project Group 创建即为 `active`，可以关闭为不可逆的 `closed`。关闭后不允许新增或恢复成员关系，既有临时授权按授权上下文规则失效；实际关闭时间和原因保存在审计事实中。创建时管理员必须自行填写 code，界面明确提示必填且创建后不可修改；System 校验当前 Tenant 内 Project Group code 唯一。描述在创建后按需编辑；项目组不保存计划起止时间，不以日期控制组织授权。第一阶段不支持嵌套。生命周期变更与成员关系写入必须锁定同一 Project Group 聚合根。

Department Membership 的 `membership_type` 使用 `primary` / `additional`，`relation_role` 使用 `member` / `leader`；同一 Tenant Membership 最多一个有效主部门。Project Group Membership 的 `relation_role` 使用 `member` / `leader` / `coordinator`。两类组织成员关系都只接受 `principal_type=user` 的 Tenant Membership；Service Principal 是机器身份，不得加入 Department 或 Project Group。两类成员关系都使用 `active` / `ended`，`ended` 是历史终态；成员身份、所属组织和 Tenant Membership 创建后不可变，需要调整时必须结束旧关系并创建新关系。

公开管理 API 只存在于当前 Tenant Context，固定使用以下单一路由，不接受 `tenant_id`：

| Method | Path | 语义 |
| --- | --- | --- |
| GET / POST | `/api/v1/system/tenant/departments` | 分页查询或创建 Department |
| GET / PUT | `/api/v1/system/tenant/departments/:id` | 读取或完整更新 Department |
| POST | `/api/v1/system/tenant/departments/:id/disable` | 停用 Department |
| POST | `/api/v1/system/tenant/departments/:id/restore` | 恢复 Department |
| GET / POST | `/api/v1/system/tenant/departments/:id/memberships` | 查询或创建 Department Membership |
| PUT | `/api/v1/system/tenant/departments/:id/memberships/:membership_id` | 更新成员关系类型和组织角色 |
| POST | `/api/v1/system/tenant/departments/:id/memberships/:membership_id/close` | 结束 Department Membership |
| GET / POST | `/api/v1/system/tenant/project_groups` | 分页查询或创建 Project Group |
| GET / PUT | `/api/v1/system/tenant/project_groups/:id` | 读取或完整更新 Project Group |
| POST | `/api/v1/system/tenant/project_groups/:id/close` | 关闭 Project Group |
| GET / POST | `/api/v1/system/tenant/project_groups/:id/memberships` | 查询或创建 Project Group Membership |
| PUT | `/api/v1/system/tenant/project_groups/:id/memberships/:membership_id` | 更新项目组内角色 |
| POST | `/api/v1/system/tenant/project_groups/:id/memberships/:membership_id/close` | 结束 Project Group Membership |

列表和详情只返回当前 Tenant 内对象，跨 Tenant ID 与不存在统一返回 `404`。成员创建只接受当前 Tenant 的 `tenant_membership_id`，不能由前端提交 User ID 猜测 Membership。所有写接口使用具体请求 DTO，并返回更新后的完整资源；生命周期动作必须携带 `version` 和非空 `reason`。

`GET /api/v1/system/tenant/memberships` 支持 `search`、`status` 和 `principal_type=user|service_principal` 组合过滤。管理界面将 `principal_type` 呈现为“账号类型”，值显示为“用户账号”或“服务账号”，不得改名或新增平行协议字段。“角色管理 > 角色分配”固定查询 User Membership；“账号管理 > 租户服务账号”和“账号管理 > 平台运行账号”分别通过每行的 Membership 管理或查看 Service Principal 角色；Tenant 审计复用同一 Tenant Membership 选择控件并按“当前账号、用户账号、服务账号”分组。角色分配只允许从有效 Membership 创建授权，历史审计允许选择全部生命周期 Membership。

## 五、Permission、Role 与高权限治理

`permissions`、`roles`、`role_permissions`、`role_assignments` 和 `role_conflicts` 保存运行时 RBAC 事实。Permission 和内置 Role 的发布规则见 `docs/spec/addp权限与角色发布规范.md`。

当管理员在同一 Membership、Scope、有效期和授权原因下分配多个 Role 时，`POST /api/v1/system/tenant/role_assignments` 只接受 `role_ids` 显式列表，并在单一事务内创建全部 Assignment 与审计事实。任一 Role 不存在、不兼容、不允许指定 Scope、重复分配或需要增强认证时，整批不得产生部分授权事实。

角色分配只允许 Platform / Tenant。租户分配始终绑定当前 Tenant，不接收组织范围或组织编号；组织归属单独由部门／项目组成员关系维护。000223 前向退役旧组织范围分配，先写完整不可变审计，再移除旧分配与组织范围字段，停用原仅支持组织范围的角色并失效旧会话；不转换为租户授权，不改写组织、成员或数据访问规则。

租户 Role 管理列表必须保持单行可浏览：主列表只展示 Role 名称、标识、类型、适用对象、Permission 数量及模块摘要；Role 描述和完整 Permission 必须统一放在详情视图，Permission 按命名空间、资源与动作分组，不得用长描述或逗号拼接文本撑高整张表。角色定义首先按 `allowed_principal_types` 分为“用户账号角色”和“机器身份角色”，默认展示用户账号角色，并允许查看全部角色；分类不得依赖 Role Key 后缀或展示名称。列表支持名称或标识搜索和 Role 类型过滤；租户角色的范围固定为当前 Tenant，不提供 Scope 选择或过滤。

Role Assignment 列表支持按 Membership 与 `principal_type=user|service_principal` 组合过滤，成员列必须显式展示成员类型；“当前账号”只通过 AuthContext 的 `tenant_membership_id` 识别，不按用户名、邮箱或展示名称猜测。持久 `status` 只表达 `active` / `revoked` 生命周期，读取接口使用数据库时间派生 `effective_state=scheduled|effective|expired|revoked`，默认只返回 `effective`。只有 `scheduled` 和 `effective` Assignment 可撤销；`expired` 只读，后端与数据库必须拒绝将其改写为 `revoked`。Role 选择器把兼容 Role 分为“可分配角色”和“已分配角色”，只以同一 Membership、同一 Scope 下的 `effective` Assignment 禁止重复选择，历史撤销或到期记录不得阻止重新分配。数据库对同一 Principal、Role 和 Scope 使用不重叠的半开授权区间 `[valid_from, valid_until)` 约束重复，不再以所有持久 `active` 记录共用一个唯一位置。

`role_assignments.grant_reason` 保存授予原因；手工创建必须非空。撤销时必须原子写入 `revoked_by_principal_id`、`revoked_at` 和非空 `revoked_reason`，撤销后的 Assignment 不可恢复或修改。授权详情由 `GET /api/v1/system/tenant/role_assignments/:id` 读取，返回授予与撤销操作者的可读 Principal 引用、完整时间和原因；已撤销记录还派生同一 Principal、Role、Scope 下的 `same_scope_active_assignment_id`，但不把重新授权持久化为旧 Assignment 的替代关系。授权生命周期详情沿用 `iam.tenant_role_assignment.read`，不扩大 Tenant 审计权限。

Tenant 审计的成员筛选以所选 Tenant Membership 的 `principal_id` 查询既有审计协议，并支持按 `principal_type=user|service_principal` 过滤操作者类型；成员列必须显式展示操作者类型。模块筛选使用 `module_name` 的稳定协议值。界面必须以本地化模块名称作为主标签、稳定 `module_name` 作为辅助标识，不得把中文名称写入审计事实或新增兼容字段。审计导出必须覆盖当前筛选条件下的全部事件，不得复用普通列表的单页上限静默截断；后端使用稳定排序的分批读取和有界内存文件生成，响应通过 `X-ADDP-Export-Count` 明确返回实际导出条数。

正规模式下，平台系统管理员、安全管理员和审计管理员是三个互斥 User Role。简化模式将日常职责编入专用平台内置角色，权限以 `system/authorization/builtin_roles.yaml` 为准，涵盖普通用户、租户及平台运维管理。原本需要独立双人审批的应急与三员治理操作只适用于正规模式；平台和租户授权分别判定，审计继续记录真实操作者。平台高权限身份变化使用 `privileged_change_requests` 和 `privileged_change_approvals`，申请人与审批人必须满足权限发布规范的目标角色矩阵；批准与状态／角色变更在同一事务内提交，不再通过普通账号接口二次执行。请求保存不可变的目标与申请人授权版本、目标角色、原分配、接任人、到期时间及独立 version，复核对版本和当前事实进行比较。

Role、Assignment、Membership、组织关系或 Principal 状态变化时，数据库和 Service 必须在同一事务中：

- 锁定受影响 Principal；
- 修改权威事实；
- 推进授权版本；
- 撤销或转换受影响 Token Family；
- 写入唯一安全审计事实。

### 5.1 授权事实的事务取锁顺序

角色分配／撤销、角色定义变更、租户成员维护、组织成员维护及租户／组织生命周期操作，必须先取得本次受影响 Principal 的写锁，再取得 Membership、Tenant、组织、Role 或 Assignment 等下层事实锁。涉及多个 Principal（包括事务需要锁定的操作者）时，去重后按 ID 升序取锁。数据库触发器推进授权版本所涉及的 Principal 同样属于受影响集合，不能持有下层锁后才由触发器反向取得账号锁。

需要从 Membership 或 Assignment 找到 Principal 时，只读预查仅用于定位不可变身份；取得账号锁后，必须重新读取并核对当前对象的租户与身份关联，原有状态、版本和有效期校验仍在锁内执行。角色定义、部门停用、项目组关闭和租户生命周期等批量操作先读取受影响账号集合并有序加锁，再锁聚合根并重新查询集合；集合变化返回事务冲突，整笔回滚，不在下层锁内补锁账号或绕过核验。集合核对不替代原有权限检查。

内部源授权受理的身份核验继续使用 Principal → Membership → Tenant 共享锁，再进入精确请求／目标边界。此顺序与上述 IAM 写事务相协调；不新增全局互斥锁、权限副本或死锁后无限重试。真实 PostgreSQL 并发回归纳入既有 System IAM 门禁，验证角色、成员和生命周期写事务与核验竞争时均可完成，且批量集合变化安全拒绝。

## 六、会话与令牌

当前关系按租户、引擎、DataItem、接收方类型／编号与动作聚合，不按边界版本拆分。Catalog 和直接签发共用持久去重。当前列表及来源展开保留所有未撤销、未到期来源。关系撤销在同项事务锁内收回该关系的全部有效记录，各记同批编号集合。账号核查只看已批边界，最终读取须重取可信事实并匹配摘要。

| 前向迁移 | 不可破坏的边界 |
|---|---|
| `000202_source_grant_relations`、`000207_source_dataitem_boundary_bindings` | schema 普通表 single 绑定 `item_fingerprint + boundary_hash`，路径只定位与审计。000207 仅清获准丢弃的测试授权及依赖，保留 IAM、角色、委派与通用审计。 |
| `000208_source_dataitem_boundary_identity` | 修正 `kind=namespace` 与根空名，重验四处边界约束，存量不合格即失败。 |
| `000210_source_single_record_targets` | `valid_source_single_identity` 扩 MySQL 单表与 MongoDB 单集合，保留既有批准和历史，不复制授权。 |

以上不改既有 checksum。`bash scripts/test/system-iam-postgres-gate.sh --package migration --test source-grant-relations` 验前向升级、重复执行、三类目标和历史。DSN 只用经标准脚本核实的 `addp_iam_test`。

### 引擎访问控制领域的管理委派

`system.engine_access_delegations` 由 System 引擎访问控制领域独立维护，不是 Role Assignment 或全平台中央 ACL。它绑定同 Tenant 的 Engine 和 User Membership，保存显式到期时间、授予原因／操作者／时间、版本，以及撤销原因／操作者／时间；无源端写入、无默认角色授权、无 Catalog 副本。只允许创建、读取和版本化撤销；授权范围及接口以 `docs/spec/addp授权上下文规范.md` 5.5.2 为准。

同一 Engine、同一 Membership 的有效区间不得重叠；数据库拒绝身份、范围、期限、授予事实的修改，以及撤销历史的恢复／删除。写入与安全审计在同一事务完成，并通过既有 IAM Repository 推进接收主体授权版本、撤销旧会话。读取派生 `effective/expired/unavailable/revoked`，不得把持久 `active` 等同于当前有效管理资格；尚未实施的源读取规则不能消费此表绕过最终资源授权。

### 源授权办理协调底座

[直接授权与业务交接](../../docs/spec/authorization/直接授权与业务交接.md#555-直接授权业务批准与明确交接)定义业务选择。System 的 `/runtime/engine-access-fulfillments/:request_id` 系列端点只收当前 `addp-catalog` Tenant Service，租户取 AuthContext，原调用主体匹配认证主体。机器执行、业务确认和人员办理三项权限互不替代。

| 迁移 | 权限与发布范围 |
|---|---|
| `000170_catalog_sharing_decision_permission` | `catalog.sharing_decision.create`，另核当前业务负责人资格 |
| `000178_engine_access_fulfillment_handling` | `system.engine_access_fulfillment.create`，人员观察、正式准备及首次受理另核有效管理委派。编目权不替代，候选观察不受理 |
| `000176` | `system.engine_access_fulfillment.execute` 仅 `tenant.catalog_runtime`。升级使受影响的活跃分配主体升版并撤 Refresh Family |
| `000180_catalog_fulfillment_basis_runtime` | `catalog.sharing_fulfillment.read` 仅 `tenant.system_runtime`，覆盖已初始化和新租户 |

均为 Tenant、不可委托，不增 Assignment 或 Grant。前两项高风险、可定制，不默认授角色或改主体版本，后两项不可定制。前向与重复升级走 IAM PostgreSQL 门禁，办理另验 `engine-access-coordination`。

**准备与受理**　Catalog 从可信 AuthContext 取办理人，只收请求／决定编号。完整待核清绑定本地提交后才 `POST /accept`。System 在事务锁外以独立 `addp-system` OAuth 反查原操作人和精确业务依据，不透传 User Token。

- `binding` 绑定租户、机器主体、结构化路径、决定引用、参数与原操作人的 User Principal、Tenant Membership、授权版本。bigint 用十进制字符串，不存令牌、角色、权限或责任副本。
- 首次受理对机器、办理人、确认人及接收账号去重，按 ID 升序锁。`LockUserAuthorizationSource` 依 Principal → Membership → Tenant 取共享行锁，再入请求与目标边界。锁持至事务结束，兼容审计外键，不改变管理委派写锁。
- 同事务核当前 IAM、功能、管理委派和业务依据。办理人版本须一致，确认人历史版本只审计。接收 User 须有本租户成员关系，不绑定版本快照。接收部门／项目组须属本租户，可为空。锁等待及业务核验后按数据库墙钟复核期限。反查期间已提交的同参结果优先，不凭历史新办。

**持久结果**　`system.engine_access_fulfillment_outcomes` 每请求只追加唯一 `accepted` 或 `closed`，与最小审计原子提交，不写 Grant。普通只读共享在结果和绑定中显式记 `at_time`（未来到期）或 `until_revoked`（`grant_expires_at=NULL`）。窗口为受理墙钟后五分钟且不超原授权期限，不续窗。临时接入和管理委派仍强制到期。

`000172_engine_access_fulfillment_expiry_mode` 持排他表锁，在同一事务暂撤 UPDATE／DELETE 保护，补存量 `at_time` 和 binding 后恢复保护及日期／截止约束。原身份、时间和审计不变，不改 167 或授权版本。

**核清与签发**　事务内核当前 OAuth Client、Service Principal、Membership、授权版本、Permission 和 Token 期限。历史核清不受原办理人或接收人后来失效影响。只读查询使用独立已提交快照，禁嵌套受理写事务，不取仲裁锁、不写审计或失败副本。

| 操作 | 结果 |
|---|---|
| `POST /resolve`、`/close` | 完整绑定不符即冲突，数据库错误保留。未找到不等于关闭。关闭等待请求／目标锁后复核期限，与受理竞争取先提交结果。 |
| `POST /grant` | 复用 000182 唯一签发路径，另核原人类办理权、管理委派和接收主体。重试不续期、不恢复撤销。 |
| `POST /grant/resolve` | 只返原编号及 `granted_at` 等最小历史。`found=false` 不代表关闭。未签发可报 `unissued_reason` 为 `relation_exists`、`window_expired` 或 `closed`，无阻碍省略。历史优先，窗口结束优先于有效重复关系。重复只比同租户、引擎、项、接收方与动作，不查 Meta、不暴露其他 Grant，不能证明可读。 |

**不可用时**　反查 Client 初始禁用、Secret 空，SQL 不存明文或借用其他服务 Secret。缺 `SYSTEM_SERVICE_CLIENT_SECRET` 不阻断 Ready，新受理报 503 `fulfillment_capability_unavailable`，历史核清、关闭和同参恢复仍可用。移除配置由 Provisioner 停 Client、撤活动 Token Family，不回退独立批准或推断 Catalog 退出。Catalog 后台独立凭据调用，不跨服务持锁。通信故障保留待核清，重复关系暂缓重发，窗口结束本地核清。受控 Transport 不证明双服务 OAuth Online T4。

### 源读取规则与退役迁移

账号、直接部门、项目组的有效精确／节点 Grant 取并集。`read` 含必要元数据，`metadata_read` 不授内容。撤销仅终止指定来源，最后一项失效即默认拒绝。功能权限、引擎状态、Security 保护独立核验。

`000266_node_source_grants_retire_denies` 用 nullable `node_recursive` 区分目标。该版只准 PG 类型化节点，拒绝混合字段及 Catalog 节点变体。去重区分原路径、递归、动作、父子及目标类型。不改存量精确 Grant、撤销和通用审计，不自动补权。删除源 Deny 及解除表、触发函数、路由和裁决分支，不伪造撤销。禁用旧 Permission 并保留发布历史，清角色关联、使相关会话失效。后续扩展及请求见[持续节点](#持续节点-grant-与源-deny-退役2026-11-02)。

本地前向迁移门禁核对旧精确 Grant 原样保留、退役对象确实消失、typed path 距离／相邻 schema 不越界，以及重复运行不改变历史。新的 PG T4 须分别证明节点未来项、来源并集、撤销、自然到期和失败清理；旧 Deny 验收不能替代。

### AuthContext 解析诊断

身份解析成功但耗时达到 100ms 时，System 沿既有 IAM 内部诊断路径记录 `iam.auth_context.resolve_slow`，包含 request_id、固定阶段墙钟耗时、连接池当前值及本次解析时间窗内的池等待累计增量。阶段耗时包含排队与执行；池增量属于同进程共享连接池，不能直接当作该请求的独占等待时间，等待时长累计只包含已结束的等待，嵌套解析也不得重复相加。快请求不输出慢诊断，失败和拒绝保留原诊断路径；不记录凭据、SQL、完整 AuthContext 或组织内容，不改变 HTTP、审计及任何权限裁决。

租户身份解析在同一只读可重复读事务内依次查询凭据、组织成员关系和角色权限。部门及祖先路径和项目组使用同一条查询，按成员和租户分别过滤，互不相乘。诊断用 `organization` 记录两类成员关系的合计耗时，与旧样本对照时按单次请求的 `departments` 加 `project_groups` 换算。平台上下文跳过组织查询。不同请求以及 Meta 前后的独立复核不复用授权快照。

Hosted 只读观察器的采集、资源预算与证据归因边界见[审计尾延迟诊断场景](../../docs/spec/testing/scenarios/授权与共享.md#审计尾延迟诊断)；串行与并发性能样本的统计口径及验收层级见[读取裁决性能采样约束](../../docs/spec/testing/scenarios/授权与共享.md#读取裁决性能采样约束)。实现诊断、确定性回归和真实 T4 分别认定，不因日志存在而认定历史峰值已修复。

### 6.1 Context Selection

`context_selection_tickets` 保存登录后的短期上下文候选快照。Ticket 只使用一次，消费时必须重新校验 Principal、Membership、Platform Assignment、认证强度和授权版本。

消费 Ticket 和创建新 Token Family 必须在同一事务；并发消费只能成功一次。

### 6.2 Token Family

`refresh_token_families` 固定保存 Principal、Context、Client、认证方法、AAL、认证时间、授权版本和有效期。Family 创建后这些身份事实不可变。

`access_tokens`、`refresh_tokens`、`resource_access_tickets` 和 `delegated_access_tokens` 都只保存 Hash，并绑定 Family 或源 Token。AuthContext 解析必须回查当前 Principal 和授权版本，不依赖 Token 内自包含 claims。

Refresh 采用轮换和重用检测。并发 Refresh、logout、context switch、MFA 转换按统一 Principal 和 Family 锁顺序竞争；发现已消费旧 Refresh Token 时撤销整个 Family，但正常并发失败不能误报为重用攻击。

### 6.2a Internal Task Execution Authorization

`execution_authorizations.internal_task` 为与逐引擎子表互斥的 JSONB 范围。151 号迁移要求 ontology/user 来源、精确内部字段与规范类型、当前 pending common execution 的租户/发布主体/任务配置；签发后边界不可修改。内部授权不能插入 engine access，必须沿原 seal/撤销/有效期机制消费。152 号迁移登记 `ontology.revision.publish`、最小 `tenant.ontology_runtime` 和 `addp-ontology` Client；凭据仍由既有 provisioner 配置，不在 SQL 存 Secret，不给用户角色隐式加权。

消费时使用 Principal → Membership/Tenant → Authorization → execution 的锁顺序，检查当前 running lease、完整授权引用、当前功能权限和唯一服务身份。返回期限不超过授权、租约及相关 Membership 到期时间；租约等待后使用数据库墙钟再次检查，不能把事务开始时间当作当前有效时间。System 不读取 Ontology owner 表，也不返回 Infra 连接信息。

### 6.2b Manager 剖析源读取执行范围

000192 在既有 `execution_authorizations` 增加 `source_read_scope` JSONB，而非另建授权实体。该范围仅用于 `audience=manager` 的普通 User 手工剖析，保存全配置 SHA-256 摘要和规范完整 ReadSet；它补充逐引擎只读范围，不与 `internal_task`、Notebook 来源或动态子执行来源共存。其他 audience 的历史记录保持空值，不补造来源，也不修改原授权。插入必须匹配已提交的精确 pending `common.task_executions` 身份、任务类型及 v6 配置，数据库保护范围不可变并拒绝其他引擎或效果。

签发与消费在 IAM 事务中组合引擎访问控制领域的现行全来源规则，不保存 Grant 副本或缓存 Allow。消费还绑定当前 Manager Service Principal、Tenant Membership、机器消费 Permission、真实 running attempt／lease、授权引用及配置摘要；审计失败或等待跨过资格、授权或租约期限均回滚。000192 只向内置 `tenant.manager_runtime` 加入已有 `system.execution_authorization.execute`，与内置角色 Manifest 115 同步；由已有 Role Permission 触发器推进受影响机器主体的授权版本，迁移不再次手工推进，并撤销旧 Token Family。不增加用户角色授权、Assignment 或源 Grant。固定 HTTP 签发／消费接口已接入 System 路由，契约见授权上下文规范 5.2.2；签发不接收调用方声明的来源范围，消费只返回当次观察时刻。共享 wire 范围唯一归 `common/execution`，不是另一授权权威。Manager 实际采样接入仍须独立完成和验证。

### 6.3 Notebook Session Authorization

`notebook_session_authorizations` 保存由当前 Tenant User Access Token 派生、绑定唯一 Notebook Session 和 Task 的短期授权事实。它不是 Token，不保存 Token Hash、Engine 列表或连接信息，也不新增 AuthContext 类型；身份边界通过 User Principal、Tenant Membership、Token Family 和签发时 `authorization_version` 固定。它只允许实时 Catalog 发现，以及为每次 Notebook 只读查询/扫描派生独立 Execution Authorization。派生记录必须通过 `execution_authorizations.source_notebook_session_authorization_id` 保存唯一来源，并继承 Session 的身份、有效期和撤销边界。

签发、消费、撤销必须使用版本化 SQL 表和事务审计。每次消费实时回查 Principal、Tenant、Membership、Token Family、授权版本和当前 Permission；Family 或 Session 撤销必须在同一事务联动撤销 Session Authorization 及其派生且仍有效的 Execution Authorization。标准 Engine Access 租约复核必须沿来源外键重复校验这条生命周期链。详细契约以 `docs/spec/addp授权上下文规范.md` 和 `docs/spec/addp登录认证的统一要求.md` 为准。

## 七、Bootstrap、密码重置与灾难恢复

### 7.0 紧急会话撤销

System 唯一拥有首期 Break-glass 申请、两个独立批准及单次执行回执。平台侧负责审批和监督，Tenant 侧只允许当前申请人读取、放弃或消费本人申请；Tenant ID 和申请人来自可信 AuthContext，不接受调用方自报。平台读回投影提供明确租户、执行人与目标的可读引用，不给系统管理员附带普通账号管理或会话批量枚举权限。

申请绑定客户端随机 UUID、执行人／Membership／授权版本、目标普通 User／Membership／授权版本、一个第一方 Web Token Family、原因、事件编号和数据库审批截止时刻。两条批准分别绑定 `platform.system_administrator` 与 `platform.security_administrator`、批准人、授权版本、理由与时间；同人、同岗重复及审计管理员批准均拒绝。第一次批准不产生可消费授权，第二次批准在同事务生成15分钟执行截止时刻。不可变目标不得因版本冲突、过期或重试重新解释。

申请及每次可变操作使用正整数 BIGINT `version`；创建不传版本，批准／拒绝／撤销／放弃／执行均提交原版本。申请 UUID 同参重试恢复原记录，不重置10分钟审批期限。消费使用独立执行 UUID；原成功或明确未执行的同编号同参重试只返回不可变回执，不再撤销或追加执行审计；其他执行编号不能冒认原结果。读取已完成回执不把后来的人员变更解释为历史改写，也不恢复当前操作资格。

锁顺序为所有相关 Principal 按 ID 升序、Membership 按 ID 升序／Tenant、当前凭据 Family／Token、应急请求、目标 Family；审批集合变化须返回冲突，不在下层锁后补取 Principal。操作在锁内复用唯一 AuthContext 凭据核验及精确 Permission，批准／消费额外要求当前有效 step-up。审批人资格和版本、执行人及目标事实、数据库墙钟在等待后及审计后提交前重核。消费、单个 Family 撤销和已有派生授权失效触发器、回执及审计在同一 System 事务；审计失败整体回滚。有效期只决定是否能消费，不使已撤销会话复活。

执行入口不签发新 Token、不授予三员 Role Assignment、不复用三员一申请一复核流程假装双批准；`role_assignments.source_type=break_glass` 的历史枚举不作为本能力的授权依据。独立入口 Permission 不默认加入租户角色，只能通过现有受控角色配置赋予资格，且不能代替两个平台批准。

最小验证由现有 System Go T1、IAM／API／Migration `AgainstPostgres$` 自动发现及 System 前端门禁覆盖；真实双人批准、单次消费和会话拒绝使用既有平台三员 Hosted T4 的独占部署补验。不得连接本地数据库或接管开发服务，独立审计职责与独立存储保护分别记录结果。

### 7.1 首批平台管理员 Bootstrap

通过部署参数 `ADDP_PLATFORM_ADMIN_MODE` 选择 `standard`（默认）或 `simple`。首次准备 Bootstrap 时在平台库锁定模式。后续 CLI 和 System 每次启动以同一设置校验；已初始化的库不能通过修改环境变量切换模式。既有三员安装归入 `standard`。

两种模式复用同一个离线 Bootstrap 入口、一次性 Secret、终端密码输入、身份创建事务及永久完成状态。简化模式只生成一个 User 和该模式的内置 Role Assignment，不生成 TOTP。失去简化管理员密码时，经离线流程重置密码、撤销旧会话并追加审计。以下三员准备与治理规则适用于正规模式。

系统不创建默认管理员。空 User 系统只允许使用与 System 同版本发布的离线 `iam-bootstrap prepare/apply`：

- `prepare` 生成一次性随机 Secret，只保存 Hash；
- `apply` 通过 TTY 收集三名管理员各自密码和 TOTP 验证；
- 三个 User、凭据、互斥 Role Assignment、审计和永久完成状态在单一事务提交；
- 任一 User 已存在时拒绝 Bootstrap，不提供 HTTP、弱密码或默认账号旁路。

OceanBase 的 `iam-bootstrap` 使用只注入离线命令的 `ADDP_DATABASE_BOOTSTRAP_USER` 和 `ADDP_DATABASE_BOOTSTRAP_PASSWORD`。部署方为此命令单独开设短期数据库身份，权限限于引导需要的 System 事实、事务锁和审计追加，完成后撤销该身份。System 在线身份对 Bootstrap 状态及 IAM 保护表只有读取权限，普通 User 必须在引导完成后才能建立，在线数据库过程不得分配 Platform Role。首批三员仍使用既有一次性 Secret、连续 TOTP、角色互斥、审计和单事务提交的规则。

在线创建租户保留现有平台授权、首任管理员资格和审计事务。OceanBase 仓储通过限定的定义者权限过程建立租户、成员关系和初始角色，并在同一事务确认初始化。过程沿用数据库保护规则和最后管理员校验。在线身份不得直接写入保护表。受保护的授权读取使用与写入互斥的按主体、按租户行锁，独立读取可并行。提交后按最新授权版本校验既有令牌。

### 7.2 普通 User 密码重置

平台安全管理员只能为不持有有效 Platform Role 的普通 User 执行受控重置。事务必须替换 Password Hash、清除临时锁定、推进授权版本、撤销全部 Token Family、终止未消费 Ticket/Challenge，并写入高风险审计。

### 7.3 普通 User MFA 重置

平台安全管理员只能为不持有有效 Platform Role、具有可用 Local Account 和唯一 active TOTP Credential 的普通 User 执行受控 MFA 重置。事务必须废止旧 Credential、推进授权版本、撤销全部 Token Family、终止未消费 Ticket/Challenge/Enrollment，并写入高风险审计；不得恢复或返回旧 TOTP Secret，也不得修改密码、Membership 或 Role Assignment。目标 User 随后通过唯一的当前用户 TOTP 自助登记路径建立新 Credential。

### 7.4 三员凭据恢复

线上凭据恢复复用三员特权治理请求：另外两类管理员分别申请、复核，目标和任何接任人均不得参与。批准只签发一次性短期登记凭据，明文仅返回一次，不进入查询响应、日志和审计。登记凭据以 Hash 保存，绑定请求、目标和授权版本；目标自行设置新密码、验证新 TOTP，在同一事务替换凭据、撤销旧会话和待消费认证事实、消费恢复凭据并写审计。拒绝过期、复用和事实变化；登记前不开放任何平台权限。

### 7.5 三员离线凭据恢复

简化模式复用此离线恢复入口、事务和审计。MySQL 方言的 DBA 临时恢复账号在引导状态及角色、用户表只需 SELECT。恢复尝试需 SELECT／INSERT／UPDATE。主体、Local Account、MFA Credential 和未消费挑战、上下文选择票据及 Token Family 需 SELECT／UPDATE，审计表需 SELECT／INSERT。按实际数据库版本授予行锁所需权限。各表的允许更新列由现有 IAM 状态转换约束限制。临时身份只供离线恢复使用，不注入 System Backend，也不授予 DDL、DELETE 或其他 Schema 的权限。

无法形成符合目标角色矩阵的线上申请／复核组合时，使用离线 `iam-recovery prepare/apply`。恢复不删除或重建 Bootstrap 状态，不通过 SQL 直接替换 Hash，不开放 HTTP API。

恢复按明确的 Principal 身份重建当前三员持有人的密码和 TOTP，撤销旧会话并保留完整审计；不解除 Principal 暂停，不修改角色分配。Secret、密码、TOTP Secret 和验证码不得进入参数、环境变量、日志或审计详情。

离线恢复的提交确认与核清遵循以下唯一协议（本轮针对已取得恢复编号的 Apply；不以查询“最新一条”猜测 prepare 确认丢失的归属）：

- `prepare` 返回非敏感的 Attempt ID；`apply <attempt-id>` 必须绑定原编号和原 Secret。验证后、收集凭据前显示编号；每次正式提交生成新的随机 Submission ID，并在调用前显示，不能复用编号替换参数或自动重发写请求。
- 完成回执复用不可变恢复 Attempt 及同事务审计：`iam.recovery.completed` 保存成功的 `submission_id` 和人数，逐人替换审计保存 Principal、岗位及提交时授权版本。完成状态、Secret 清空、全部凭据与撤销事实、回执在同一事务提交。不保存密码、验证码、TOTP Secret 或其额外指纹。
- `status <attempt-id> <submission-id>` 只通过既有受控离线运维身份核清；编号不是权限，不开放 HTTP。核清不消费 Secret、不修改业务数据、不追加恢复审计。连接必须是可信权威写库；复制延迟、主库历史不明或分叉不作成功／失败推断。
- 核清在有界短事务内使用 READ COMMITTED，先取得与 Apply 相同的恢复表排他锁，再读取 Attempt 与关联审计。等待原事务结束后才分类，不能把普通 MVCC 查询所见的 prepared 当作回滚证明。未能获取锁、连接错误、查无记录或完成审计不完整时保持 unknown。
- completed 且提交编号匹配，表示该次提交的历史成功；编号不同表示其他提交成功。两者均禁止再次写入。该历史不证明凭据现在仍可使用，也不因后续正常改密、任免或版本变化而失效。
- prepared 且未过期只表示观察时尚无已提交的恢复结果，允许操作者显式重试；不保证原调用已回滚或不会稍后竞争。重试仍绑定原 Attempt 和 Secret，重新核验人员、岗位分配、状态、授权版本及新鲜的连续两个 TOTP 证明，正式写入在同一恢复锁内再裁决。变化必须重新确认，不自动替换目标。过期只允许另行准备，不续期或恢复旧 Secret。
- COMMIT 发出后连接错误统一按“结果可能未知、请按编号核清”处理，不将 ErrUnauthorized、超时、退出码或登录失败当作提交结果。不为重试缓存凭据文件；进程退出后重新交互收集。

验收必须区分提交前断连与提交确认丢失：后者须观察 PostgreSQL 已产生 COMMIT 成功响应，再截断客户端确认，并用独立连接核对原回执、完整四人事实及再次提交拒绝；仅让驱动在成功 Commit 后返回伪造错误不计为网络确认丢失 T2。还须覆盖锁等待／超时、其他提交获胜、过期、目标变化及已完成历史不受后来身份变化影响。真实数据库验收仅使用 Hosted 独占 PostgreSQL，不触碰当前本地环境。

## 八、OAuth 协议表

OAuth Client、Authorization Request、PKCE、Authorization Code、Device Authorization 和 Token Family 等协议事实由同一个 Fosite Storage Adapter 访问。具体表映射、锁顺序和 Provider 组合见 `system/docs/OAuth与Fosite实现说明.md`。

`oauth_clients` 同时保存 Platform 内置 Client 和 Tenant 外部 Client。`owner_scope` 固定为 `platform|tenant`，`owner_tenant_id` 只在 Tenant Client 上存在；`client_id`、管理归属、创建人和创建时间不可修改，`version` 用于所有管理写操作的乐观并发控制。Tenant Client 的协议字段固定为公共 Authorization Code + PKCE 与 Refresh Token，不配置 Secret 或 Service Principal；管理端只允许维护显示名称、redirect URI 和 `active|disabled` 生命周期。

Tenant Client 管理 API 只使用当前 Tenant AuthContext 下的 `/api/v1/system/tenant/oauth_clients` 单一路由，不接受 `tenant_id`。停用 Client 必须在同一事务中递增版本、取消 pending Authorization Request、撤销全部有效 Token Family 并写入安全审计；恢复只允许后续重新授权，不恢复历史会话。读取或批准 Tenant Client 的 Authorization Request 时必须复核 AuthContext Tenant 与 Client owner Tenant 一致。

OIDC 表字段是未来协议启用所需的受控预留，不表示 OIDC 已对外启用。

## 九、IAM 安全策略

`iam_security_policy` 是 System IAM 的平台级单例安全策略，保存 Token、OAuth Device Flow、Tenant Invitation 和 OAuth 限流的普通数值策略。该表不保存 Pepper、MFA 加密密钥、Service Client Secret 或其他 Secret。

策略使用 `version` 做乐观并发控制，使用 `applied_version` 表达当前 IAM Runtime 已装配的版本。System 启动时读取并校验唯一记录，然后将该版本标记为已应用；运行期间更新只产生新的待重启版本，不修改已装配 Runtime，也不读取环境变量 fallback。

策略更新和 `iam.security_policy.updated` 安全审计必须在同一事务提交。只有 Platform Context 中持有 `iam.security_policy.read/update` 的 User 可以访问，由 `platform.security_administrator` 承担该职责。

## 十、System 统一迁移 Runner

`system/backend/internal/migration/sql` 是 System schema 的唯一版本化结构事实源，不再只管理 IAM 表。IAM 约束可以引用 System-owned 的 Engine 等资源事实，因此被引用的基础资源表必须在首次引用它的 migration 之前创建。`system.engines` 由首个 System migration 创建，后续不得再由 GORM `AutoMigrate` 建表或补列。

System 启动顺序固定为：

1. 使用启动期专用单连接池连接 PostgreSQL；
2. 读取嵌入 migration 目录并校验版本连续性；
3. 拒绝 dirty、数据库版本超前和 legacy IAM schema，并校验已执行 migration 的文件名和 SHA-256 摘要；
4. 获取 PostgreSQL session advisory lock，在锁内重新读取版本和 dirty 状态；
5. 按版本分别在事务中执行向前 migration；
6. 确认数据库版本等于嵌入最新版本，并记录新执行 migration 的文件名和摘要；
7. 释放启动期连接，打开 GORM 运行时连接并启动 HTTP 服务；GORM 只管理尚未迁入统一 runner 的非基础业务表，不得管理 `system.engines`。

等待锁的实例必须在获得锁后重新读取版本。migration 失败会保留 dirty 状态并阻止 System 启动；处理规则见[通用规则](#通用规则)。

已执行 migration 的摘要记录在 `system.schema_migration_checksums`，只由 Migration Runner 维护。当前版本由 `system/backend/internal/migration/sql` 和 `internal/migration/catalog_test.go` 共同约束；本文不固定抄写版本号。

`000231`、`000232` 的索引约束与回归边界见[具体迁移约束](#具体迁移约束)。

## 十一、管理端信息架构

### Meta PG basic 集中扫描

集中扫描管理与数据读取分离。创建、修改、删除、手动执行、取消分别核验对应 `meta.scan_task.*` 功能权限和当前目标引擎管理范围；取消权限必须显式分配。System 使用当前 User 凭据在 `GET /engines/{id}/scan_{create|update|delete|execute|cancel}_scope` 返回本次管理范围观察，禁止机器代替人员或缓存权限。修改任务须分别核验旧、新引擎；不接受浏览器自报的主体作为依据。

`POST /runtime/meta_collection_checks` 只接受 Meta Runtime 的独立机器 Permission `system.meta_collection.execute`，核验 PG basic 冻结计划、当前引擎版本和可用性、Common execution／lease 与取消意图。租户定时任务不依赖创建人当前角色；只支持 Meta 人员手动和自身定时触发，编排入口本期拒绝。所有路径相对 `/api/v1/system`。不签发数据 Grant，不取消 Security 或源读取执行边界。

Meta Worker 每次调用采集检查前都要核对 `addp-meta` 服务身份、租户和采集权限。令牌失效时的只读复核和单次提交规则见[登录认证统一要求](../../docs/spec/addp登录认证的统一要求.md)。

旧审批退出及 Meta 启动迁移的持久约束统一见[Meta 逐任务采集批准退役](#meta-逐任务采集批准退役)，不在管理端章节重复维护迁移规则。

标准定向验证为 `make test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS="--package engineaccess --test meta-collection"` 与 `--package migration --test meta-collection`；默认门禁同样发现。固定 `152392de2` 的 PG basic 功能 Hosted T4 已验证手动重复、配置更新、自身定时、连接探测、在途取消及失败清理，见[后续功能证据](../../docs/spec/testing/evidence/数据保护与执行血缘历史证据.md#pg-后续功能闭环与完整负载缺口2026-11-12-归档复核)。它仍拒绝 deep；不外推创建人失权后的调度生命周期、其他引擎或当前源码完整 T4，旧审批验收不可替代。

System IAM 管理端只按稳定业务大类提供五个左侧页面，不能把每个管理对象平铺为一个左侧入口，也不能继续把全部对象放入单个工作台：

| 页面 | Platform Context | Tenant Context |
| --- | --- | --- |
| 组织管理 `/iam/organization` | 租户管理 | 部门管理、项目组管理 |
| 账号管理 `/iam/accounts` | 用户账号、身份变更审批 | 用户账号、租户服务账号、平台运行账号、用户邀请 |
| 角色管理 `/iam/roles` | 无可用对象时隐藏 | 角色定义、角色分配 |
| 应用接入 `/iam/application-access` | 无可用对象时隐藏 | API 消费方、外部应用（用户委托） |
| 审计管理 `/iam/security` | IAM 安全策略、平台审计 | 租户审计 |

页面表达业务大类，页内 `tab` 表达该类中的具体管理对象或流程。Tab 必须继续按当前 AuthContext 类型和 Permission 过滤；某个页面在当前上下文中没有任何可用 Tab 时，Console 左侧入口和 System standalone 导航都必须隐藏，直接访问也不得绕过 Context 与 Permission Guard。

**个人中心**　Console 和 System standalone 右上角统一打开 `/account`，独立于管理 Tab。基本信息显示账号与当前租户，默认省略 query，摘要可进入组织归属。组织归属 `?tab=organization` 和账号安全 `?tab=security` 支持刷新和历史恢复。凭据／MFA 全局有效，组织关系限当前租户且不授管理或数据权。

`GET /api/v1/system/users/me/organization` 限第一方当前 User，不需组织管理权限，不收 User、Tenant、Membership 或组织 ID。只读可重复读事务内验证浏览器会话、解析当前 Tenant Membership 与名称，不复制组织事实或将名称写入 Token／AuthContext。禁止缓存，失效会话、机器或 OAuth 身份拒绝，依赖失败不得报空。

- `tenant` 含 ID、名称、编码。`departments` 与 `project_groups` 仅返回有效直接关系的 ID、名称、编码和本人角色。部门另含根到本部门的名称路径和主／附加关系。祖先不产生资格。平台上下文返回 null 租户与空数组。
- System 后端／PG 验成员隔离与生命周期。页面验无管理权限入口、显示与空态、错误重试、刷新历史、多语言及身份变化后的迟到响应。Console 与共享路由权限门禁核对单一路由，旧 `/account/security` 删除。

**管理页**　租户页头按 `context-options` 显示当前租户名称和编码，平台显示管理范围为平台。禁止展示内部 ID、据此猜名或另建查询。AAL 主显基础认证或多因素认证，协议值只作辅助。

| 账号管理按权限分列 | 成员及可操作范围 |
|---|---|
| 用户账号 | 只列 User Membership，角色管理页只分配 User |
| 租户服务账号 | Tenant-owned Service Principal、唯一 Tenant Membership 与一对一 Confidential OAuth Client 由同一 API 原子管理。仅此类机器账号可由租户管理员分配／撤销兼容 Runtime Role，内部 Client 不列入外部应用 |
| 平台运行账号 | 只读已加入当前租户的 Platform-owned Runtime Service Principal，显示已登记客户端的模块或运行时，不开放凭据轮换、修改或生命周期操作 |

两类机器角色入口各归账号页，复用 Role Assignment API 显示账号、范围与历史。有定义读取权限时按角色 ID 查当前权限，不推断历史快照。角色列表与选择器主显本地化名称，`role_key` 辅助识别。内置 Tenant Role 的中英文名称和描述随 Role Catalog 发布并校验清单。租户审计覆盖用户与机器，选择器或过滤器按账号类型分组标明。

应用接入区分 API 消费方和代表 User 的外部 Public OAuth Client。后者仅用 Authorization Code + PKCE，不是账号，禁 Client Credentials。

API 消费方只用于外部系统消费已发布的数据面 API，不是 Principal，不建立 Tenant Membership、Role Assignment 或 OAuth Client。System 保存 API Consumer、一次性展示的 API Consumer Credential Hash，以及精确的 `ConsumerServiceReference(service_type, service_id)`；首期只允许绑定 Service 已正式发布到服务消费目录的 Query Service。Gateway 只在显式数据面路由验证凭据、限流和记录调用，Service owner 必须再次验证 Credential，并按当前 Tenant、精确 Service Reference、服务状态和发布状态完成最终授权。`X-API-Key` 不得进入 `/api/v1/*` 控制面；控制面继续只接受其路由声明的 Bearer Credential。

Console 公开路由与 System standalone 路由使用同一模块内 path 和 query 契约。旧 `/iam?tab=...` 工作台、`/iam/identity`、`/iam/access` 和 `/settings/security-policy` 路径不保留重定向或兼容读取；审计唯一使用 `/iam/security?tab=audit`，具体 Platform 或 Tenant 范围只从当前 AuthContext 推导。

## 十二、迁移演进

### 通用规则

- 仅通过新的 `NNNNNN_name.up.sql` 向前迁移。已发布或已执行 migration 的版本号、文件名和内容摘要必须保持不变；概念收敛或方案重做也不得改写历史迁移。
- migration 失败不允许自动回退、跳过版本或运行时兜底。
- Permission/Role Catalog 变化由聚合器生成确定性输入，再进入新的向前 migration；
- 破坏性模型切换不保留旧字段、双写、双读或兼容 query；
- 需要保留的外部数据必须另行批准离线导入方案，不进入 System Runtime；
- migration 内不得访问 Redis、HTTP、外部 IdP、密钥服务或其他模块数据库。

### 具体迁移约束

- 标准成员清单能力退出后，迁移 `000140` 停用其六项 Permission、删除全部 Role 关联并撤销受影响会话，并撤销 `tenant.standard_runtime` 的人员目录读取授权。Catalog 的组织引用继续只允许 `addp-catalog` 调用，由 Catalog 专用解析方法处理。
- Quality 域引用权限的已执行 `000149` 保持原始摘要；后续域读取授权与服务身份刷新使用 `000150`。回归测试须从原始 149 已执行状态升级，校验历史摘要保持不变及重复启动幂等，不能只验证空库迁移。
- `000193_resource_observation_read.up.sql` 发布资源观测权限：`monitor.resource_observation.read` 仅允许 Platform、不可委托及租户定制，产品目录只授予 `platform.system_administrator`；内置角色 Manifest 116 同步。迁移推进受影响主体授权版本并撤销旧 Refresh Token Family，不扩大三员其他角色、Prometheus 采集身份或 Tenant Runtime 角色。预算配置沿用 Monitor 已有模块级平台配置 Permission。
- `000194` 发布专职 `tenant.engine_access_delegation_administrator` 模板，只允许 Tenant Scope 的 User，并组合委派读取／创建／撤销、引擎管理读取与租户账号候选读取。角色 Manifest 117 同步；不改写旧角色、不新增任何 Assignment、不生成管理委派或数据 Grant。账号赋权仍走正常 IAM API 并执行原有授权版本与会话撤销规则。
- 主机资源告警规则迁移 `000211_platform_resource_alert_rules` 新增 Monitor 的四项平台规则权限，仅绑定既有 `platform.system_administrator`；沿角色绑定触发器推进授权版本，并撤销该角色活动用户的旧刷新令牌族。保留 IAM 内核、其他角色、用户角色分配、租户权限和服务身份。专项命令与覆盖范围见[000211 专项验证](#000211-专项验证)。
- DataItem 边界绑定切换时，经确认可丢弃的旧原生目标测试授权不自动转换为新 Grant；通过前向迁移清理相关源规则及依赖记录，重新核验 Meta 边界后显式授权。清理不扩大到 IAM 账号、角色、功能权限或引擎管理委派，也不删除通用审计历史。切换完成后，旧原生目标记录不能作为读取依据，不保留兼容放行路径。
- `000229` 为现有不可变 `engine_access_grants` 增加 nullable `file_composition` 最小批准快照；原生表／集合行保持 NULL，文件行必须有严格完整组成，不回填或升级旧主文件许可。组成只取可信 Meta 事实，指纹仍是主项身份，源规则依同项／同边界摘要匹配 Grant、依同项身份匹配 Deny。原有 `(tenant_id,engine_id,item_fingerprint,boundary_hash)` 索引继续服务点查，不为组成快照建立独立 ACL 或无查询需求的 JSONB 索引。受管 FTP 模型结果使用同一次普通 User 裁决绑定 `expected_source` 完整组成和当前 Engine 版本，不依赖历史任务仍存在或终态 EA。正式接入及验证分片记录，迁移／共享类型存在不表示 FTP 真实内容链已验收。
- `000230` 在既有唯一 `source_read_scope` 列中封闭表达 Manager 剖析或 FTP 模型 GLB 两种用途，二者互斥，不新增通用引擎许可。Manager 共用签发／消费内核核验当前 User、功能权限、精确 pending 或 running claim、期限和审计；用途各自核验完整冻结 Scope。GLB 的任务标识／版本来自 Manager 创建事务已冻结的统一执行事实，System 不跨读 Manager 私有任务表；同 UUID 的有限核清只返回原授权及原期限。消费在同一当前源规则核验中锁定原版本 FTP Engine，只解密该快照，不再查询另一个连接。新增前向约束保留剖析原 wire，不改角色、Assignment 或源规则；运行接线、负例门禁和真实 FTP T4 分别验收。
- 应急会话撤销的 `000231` 已发布，保持文件与摘要不变。`000232` 只补充其申请和批准表的外键前导索引：已有按 Tenant／申请编号开头的复合索引继续服务列表和请求查询，单列外键的父记录关联检查另有有效的 B-tree 前导索引。升级不改申请、两人批准、执行回执、审计、角色、权限、授权版本或会话事实；沿同一 Runner 向前升级并验证重复运行，保留完整外键索引门禁。新增 `AgainstPostgres$` 回归由既有 `make test-system-iam-postgres` 自动发现，不增加入口或 Workflow，也不连接本地数据库。
- `000281` 为 `000279` 创建的 GeoPackage 单次新建批准表补齐 `approver_principal_id` 和 `approver_membership_id` 两个外键的单列 B-tree 前导索引，支持 PostgreSQL 检查被引用记录。既有迁移及其摘要、批准数据和权限规则保持原样。由既有 System PostgreSQL IAM 门禁的完整迁移 Runner 校验所有外键索引。
- `000236` 将现有精确模型组成扩展至 MinIO IFC/3DS 的原生 `service → bucket → prefix → object` 目标；对象主项和每条依赖必须同 bucket，依赖限定在主项所在目录范围，Grant 保存完整组成，目录／bucket／prefix 不成为授权目标。复用现有 `file_composition` 和 `source_read_scope`，不增加另一套对象许可，不回填旧成果的来源事实。FTP/NFS 既有格式范围保持不变，MinIO DAE 未纳入本次迁移。
- `000278` 让既有精确 Grant 约束接受 Meta 已确认的 GeoTIFF／COG 组成。批准快照保留 `source_layout`，仅接受唯一必需的 `image` 主项，目标必须是同一条 `.tif`／`.tiff` 文件或对象路径。迁移只更新组成校验函数，不改写或签发 Grant。T2 沿用 `make test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS='--package engineaccess --test file-composition'`，验证签发、匹配当前组成读取与撤销。

#### Meta 逐任务采集批准退役

`000259_retire_meta_collection_approval` 删除旧专用资格表与人员审批权限绑定，旧 Permission 留作禁用目录记录而不再参与 Guard；新增机器核验 Permission 只发布给既有 Meta Runtime。角色触发器推进受影响主体授权版本并撤销其 Refresh Token Family，不新增人员角色分配，不修改源 Grant／Deny。Meta schema revision 4 在启动事务内按 System 真实引擎事实关闭旧 PG 调度，经 Owner 取消链路停止旧 PG basic 执行，保留定义与执行历史，不创建新执行。迁移失败回滚并阻止 Owner 启动。

人员与 Runtime 核验入口、System IAM PostgreSQL 专项命令及验证边界见[Meta PG basic 集中扫描](#meta-pg-basic-集中扫描)；Meta 定义、执行历史和数据库启动归属见[Meta 数据库架构](../../meta/docs/数据库架构.md#53-扫描任务调度)。旧批准的固定版本、失败、清理及未覆盖项见[历史验收导读](../../docs/spec/testing/evidence/数据保护与执行血缘历史证据.md#meta-采集资格验收导读)，不作为新迁移已在目标部署执行或新规则 T4 已通过的证明。

### 定向恢复

当前仅登记以下四个精确案例；标准构建、调用与停服／重启步骤统一见[定向恢复的共同操作](../../docs/guide/troubleshooting/数据库迁移.md#定向恢复的共同操作)，各案例的故障现象见对应专题。

| 迁移 | 精确前置条件 | 允许的恢复范围 |
| --- | --- | --- |
| [75：历史不可变 audience 冲突](../../docs/guide/troubleshooting/数据库迁移.md#75-号迁移的定向恢复) | 精确 `(75, dirty)`；checksum 恰好到 74；旧约束与不可变触发器均存在，且至少一条历史 `addp-quality`。 | 串行化事务内暂停触发器、规范化历史 audience 后立即恢复触发器，将状态恢复为 `74/clean`；不修改 checksum、不跳过 75。 |
| [113：Security 首次失败迁移](../../docs/guide/troubleshooting/数据库迁移.md#113-号迁移的定向恢复) | 精确 `(113, dirty)`；checksum 恰好到 112；Security 目标事实零落地，Standard 原分类权限未变更。 | 仅将状态恢复为 `112/clean`；不删除 System 事实、不修改 checksum、不标记 113 已成功。 |
| [130：Security 原值访问申请权限迁移](../../docs/guide/troubleshooting/数据库迁移.md#130-号迁移的定向恢复) | 精确 `(130, dirty)`；checksum 恰好到 129；新申请权限零落地，旧豁免变更权限与内置角色绑定仍完整。 | 仅将状态恢复为 `129/clean`；不修改 Permission、RolePermission 或 checksum，不标记 130 已成功。 |
| [240：进程内核身份声明迁移](../../docs/guide/troubleshooting/数据库迁移.md#240-号进程内核身份声明迁移的定向恢复) | 精确 `(240, dirty)`；1—239 的文件名／SHA-256 逐条匹配且无 240 checksum 记录；旧声明 CHECK 已验证且定义未变，不可变触发器保持启用且函数未变。 | 串行化事务内锁定迁移状态、checksum 和实例表，仅将 `240/dirty` 恢复为 `239/clean`；不改声明行、约束、角色、权限或 checksum。 |

任一前置事实不匹配即拒绝；四者均不得扩展为通用 dirty force、跳过版本或 checksum 改写能力。实际开发库恢复须由用户自行执行或取得本次明确授权。恢复后由唯一 Migration Runner 重跑对应迁移及后续版本，240 号保留专题中的全量重启要求。构建、隔离测试与只读现场核对不等于实际恢复，恢复成功也不等于后续迁移和业务验收通过。

## 十三、验证

测试分层与入口以[测试与验收规范](../../docs/spec/addp测试与验收规范.md#三标准入口)为准，以下命令均在仓库根目录执行，按验证目的选择：

| 目的 | 标准入口 | 范围 |
| --- | --- | --- |
| Go 定位检查 | `make test-module MODULE=system GO_ONLY=1` | 仅 System Go T1，不替代完整 owner 门禁。 |
| System 变更验证 | `make test-module MODULE=system` | 已登记的 T0–T3 owner 门禁。 |
| IAM、Fosite Storage、API 与 migration PostgreSQL 回归 | `make test-system-iam-postgres` | 真实 PostgreSQL T2；分组选择沿用 `SYSTEM_IAM_POSTGRES_TEST_ARGS`。 |

数据库连接准备统一见[PostgreSQL 测试库与安全连接](../../scripts/infra/docs/PostgreSQL与测试库.md#postgresql-database-清单)及[T2 隔离规范](../../docs/spec/testing/T0-T3测试规范.md#t2)：显式提供已核实的 `ADDP_SYSTEM_POSTGRES_TEST_DSN`，本地仅使用 `addp_iam_test`，CI 使用 Job 独占且随 Job 销毁的数据库。门禁会重建测试库的 `system` 和 `common` Schema，禁止指向开发库或生产库，分包运行也须串行。

下文专项分组只证明所选用例覆盖，不替代完整 T2 或 owner 门禁。未运行、失败、跳过项须分别记录，不计为通过；Go T1／PostgreSQL T2 不证明开发库已恢复，也不替代跨模块 Online 或业务运行验收。

### 000211 专项验证

迁移事实与权限边界见[具体迁移约束](#具体迁移约束)中的 `000211`；连接准备、分组覆盖与未运行／失败／跳过项的判定沿用[本章验证边界](#十三验证)。

`000211` 专项验证使用 `make test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS="--package migration --test resource-alert-rules"`，覆盖新键作用域/绑定、其他目录与身份不变、授权版本、刷新撤销、重复执行及完整迁移 Runner。

引擎生命周期操作员发布：`000255_engine_lifecycle_operator` 仅发布 Tenant Scope／User 的四权限内置角色 `tenant.engine_lifecycle_operator` 及产品权限绑定，不创建 Role Assignment，不改变 Permission 可自定义标记或既有主体授权。原生 Cleanup 临时 User 通过正式分配组合该模板和原有两项专业结果读取，保持精确六项。验证沿 `make test-authorization` 与 `make test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS="--package online-fixture"`，新 PostgreSQL 测试由既有 `AgainstPostgres` 自动发现承接。

引擎管理只读发布：`000299_engine_management_reader` 仅追加 Tenant Scope／User 的单权限内置角色 `tenant.engine_management_reader`，唯一产品绑定为 `system.engine.read`。不创建 Assignment、Grant 或委托，不修改既有身份、会话、角色和 Permission 可定制性。`make test-authorization`、`make test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS="--package migration --test engine-management-reader"` 与 `make test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS="--package online-fixture --test engine-management-reader"` 验证前向发布、零默认分配、精确组合及正式分配边界；新增 `AgainstPostgres` 测试由现有入口自动发现。
