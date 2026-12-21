# Iceberg REST Catalog 接入验收清单

适用范围为外部 Iceberg REST Catalog、Iceberg v2 表和 S3 兼容存储。Business 参考环境使用 Apache Polaris 和 MinIO。稳定身份规则见[列式文件与数据容器](../spec/builtin-formats/列式文件与数据容器.md#iceberg-rest-catalog-的接入与验收)。

| 现场情况 | 处理方式 | 验收证据 |
| --- | --- | --- |
| 现场还没有 Catalog | 可以部署仓库内的 Business 参考实例，再到 System 登记 REST 地址和 warehouse。已有兼容实例可直接登记 | 隔离 Apache Polaris、PostgreSQL 和 MinIO 已验证创建表、重启后再次读取。[本机 Business MinIO 实测](#本机-business-minio-部署与撤权)补充了 System 登记、Meta 扫描、精确授权和 Manager 撤权 |
| 现场只有 NFS | NFS 继续使用现有文件扫描。当前 Iceberg warehouse 绑定支持 MinIO、S3 和 RustFS，Polaris 参考实例使用 MinIO | MinIO 和 RustFS 均通过逻辑表读取与撤权的完整部署联验。RustFS 另有[单表临时凭据隔离验证](#rustfs-单表临时凭据)。AWS S3 尚待[隔离环境准入](#aws-s3-准入核查)，NFS 直接作为 Iceberg warehouse 未接入 |
| 多个普通 Parquet 在一起 | 按经过确认的分区根识别，各独立表保留独立身份 | Common、Meta 回归覆盖兄弟分区根和局部扫描。Hosted 实测两个独立文件和一个分区表共登记三个 DataItem |
| warehouse 混放普通 CSV、Parquet | 管理员选用专用前缀。绑定覆盖整个前缀，内部文件由 Catalog 管理。混放数据由现场管理员另行整理 | Meta 回归覆盖指定 warehouse 前缀、单分片和含内部成员的显式引用组被拒绝。Hosted 整桶扫描已验证跳过 Iceberg 数据分片并保留相邻前缀的独立文件。现场应先核对已有混放文件 |
| 相同桶名出现在不同实例 | 管理员按名称选择底层存储引擎，再指定 bucket 和 prefix | System 浏览器用例已验证按名称选择并提交正确 ID。现场编辑待联验 |
| 两个 Catalog 争用一个范围 | 在同租户、同存储引擎和同桶上拒绝相同或祖先、后代前缀。兄弟前缀可分别绑定 | Common 已覆盖边界；System PostgreSQL 已验证重叠并发注册仅一方成功，兄弟前缀独立注册 |
| 底层已有授权 | 报告相交的有效 Grant，保留原授权，管理员处理后重试接入 | System PostgreSQL 和 MinIO、RustFS 的 Hosted 均已验证冲突保留原 Grant，显式撤销后可重新绑定。相邻 Parquet 的独立 Grant 继续有效 |
| 编辑已注册 Catalog，目标前缀已有授权 | 拒绝保存，保留原 warehouse 绑定和目标前缀已有的 Grant | Hosted 已验证 System 页面显示冲突对象路径，原 Iceberg 表和目标 Parquet 都可按各自的原授权读取，见[改绑实测](#编辑已注册-catalog-时的-grant-冲突) |
| namespace 含点号或多层嵌套 | 按引擎 Catalog Model 保留原生分段，Security 向 Meta 核实已选的数据项 | Common 身份回归、Meta PostgreSQL、Security 门禁和 System 浏览器选表和授权表单已覆盖点号、斜线和多层 namespace |
| namespace 和整引擎持续读取 | 直属授权覆盖本层已有及新增表，递归授权延伸至子命名空间。整引擎覆盖其他命名空间及新增表，不赋予底层对象权限 | [#304](https://github.com/pampa0629/addp/pull/304) 已验证 System、Meta 的节点与表身份。Polaris 和 MinIO 的两轮 Hosted 均已通过，见[授权范围、目录和撤权实测](#minio-命名空间与整引擎授权) |
| 空表、字段改名和删除 | 空表允许无快照。读取固定 UUID 和快照，按字段 ID 和原生删除文件读取 | 独占门禁通过。Spark 独立 Executor 仅用 System 交付的单表凭据，读取空表、按页复读字段改名前的两行，并在两类删除后读出一行。DuckDB 也读出相同的历史和当前结果 |
| 受保护列改名、删除后同名重建或交换列名 | 先拒绝交付。管理员深扫、重新发现并复核当前字段，原值访问须重新申请 | [MinIO Hosted 字段联验](#minio-hosted-字段演进与保护复核)三种变化均在 Meta 尚未重扫时拒绝交付。复核后恢复脱敏，原值例外均在到期前失效 |
| Develop 读取已纳管表及纳管前的执行结果 | DuckDB、Spark 对纳管表按整表拒绝。既有执行的内容交付须单独核对 | [双引擎联验](#develop-纳管与旧执行回读)新执行全部拒绝。修复后 Hosted 已确认旧执行在纳管和撤权后保留审计状态且不再交付原值。[直接字段投影](#develop-双引擎直接字段投影)沿用整表保护，未引用的别名和表达式返回 `422 iceberg_query_unsupported` |
| 同名表重建或旧快照过期 | 拒绝继续使用旧读取绑定，原生 UUID 与快照状态均要复核 | PostgreSQL、MySQL 与模块回归已覆盖绑定。MinIO 和 RustFS 的完整 Hosted 均验证了经 Console 和 Gateway 的 Manager 原游标拒绝、Develop DuckDB 固定快照拒绝，以及旧 Grant 拒读同名新表。见 [MinIO 实测](#同名表重建与旧快照过期联验)和 [RustFS 实测](#rustfs-同名表重建与旧快照过期) |
| Catalog 能扫描但无法签发表级凭据 | 允许注册、采集元数据。产品内容读取要求仅限该表的短时只读凭据 | 隔离 Polaris、MinIO 已验证本表读取、跨表 403、本表写入 403；Spark 和 DuckDB 已使用表级凭据读取。Manager 预览和 Develop 单表查询已接入 System 委托，完整部署已验证普通用户在两个页面的实际读取，见下方回执 |
| System 平台数据库使用 MySQL | 通过标准部署入口升级授权触发器，保留原有授权记录 | 独占 MySQL 已覆盖第 4、5、6 版触发器升级、重放、含中文和斜线的路径写入及同名重建后的读判定 |
| 选择其他计算引擎 | 按运行时、原生连接器和凭据能力逐一验收 | 当前原生读取覆盖 Spark 3.5.0、DuckDB 1.4.5 和 Iceberg v2，其他计算引擎尚无本轮读取证据 |
| Iceberg 正常追加 | 已开始的预览读取原快照，新预览和新查询读取最新快照。表 UUID、DataItem 和原 Grant 保持不变 | MinIO 实测原游标 41 行，重新预览和两套引擎各 61 行，见[追加与仅元数据授权](#iceberg-追加与仅元数据授权) |
| 仅保留 Iceberg 元数据授权 | 目录与结构可见，Manager 和 Develop 拒绝内容读取 | 同轮实测原游标和新预览均为 403，两种新查询均因权限不足失败，未请求临时存储凭据 |
| 撤销用户 Grant | 后续分页和新执行重新核验用户授权。存储临时凭据只在授权的服务端执行中使用 | System PostgreSQL 已用真实用户会话覆盖 Manager、Develop→DuckDB 和 Develop→Spark，各自验证授权前拒绝、授权后允许、同名重建拒绝和撤销后拒绝。Manager 回归覆盖每页重新核验，Develop 回归覆盖交付前撤权时丢弃结果；完整部署已验证撤权后原游标和两次新查询均被拒绝 |
| 读取期间字段结构变化 | 冻结字段与 Meta 或当前 Catalog 不一致时停止委托。补齐深扫，纳管字段按需复核 | [System 读取范围核验](#system-读取范围核验)覆盖表、列、保护事实和引用兑换，按列执行待联验 |
| Develop 希望做筛选、投影或跨表 JOIN | 允许单表全列或带引号的顶层字段，可用 AS 指定带引号的别名，可附带 LIMIT。DuckDB 使用双引号，Spark 使用反引号。支持[单字段 WHERE](#develop-双引擎条件过滤) 比较、同字段整数区间和空值判断。计算表达式、JOIN、OFFSET 和多表查询继续拒绝 | [直接字段投影](#develop-双引擎直接字段投影)核对运行时输出和原生身份。语法拒绝返回 `422 iceberg_query_unsupported`，不申请存储租约 |
| DuckDB 只配置一个执行线程 | DuckDB 1.4.5 在同时存在位置删除和等值删除的实测快照中遗漏有效行。该配置下关闭 Iceberg 内容读取，管理员可配置至少两个线程 | 同表对照中，一个线程返回零行，两个和四个线程均正确返回一行 |
| Notebook 或其他模块请求底层凭据 | System 仅接受 Manager 和 Develop 的授权操作证明，一次性引用绑定租户、执行和指定运行时。每次兑换重新检查用户权限 | System 回归已拒绝过期、重复、跨租户以及调用方或执行不符的兑换。独占 Polaris 门禁已为两个运行时分别兑换凭据 |

隔离协议和计算引擎门禁使用 `make test-common-iceberg-rest`。System 表级授权可用 `bash scripts/test/system-iam-postgres-gate.sh --package engineaccess --test iceberg-read` 单独复核。该入口使用标准的 `ADDP_SYSTEM_POSTGRES_TEST_DSN`，本地连接已登记的 `addp_iam_test`。远端按提交分别核对 Platform CI 和 Release and T2 gates。

现场还应核对两项与凭据有关的条件。

- 为 Catalog 配置只读服务身份和相应的 OAuth scope，验证存储签发策略只覆盖单表，并将凭据有效期限制在一小时以内。使用 Polaris 1.9.1 的单表只读身份扫描时，夹具在专用 Catalog 启用按实体过滤列表，向该身份授予目标 namespace 的属性读取权及目标表的属性和数据读取权。已实测可列出目标表，且同 namespace 中未授权的对照表不可见。登记时按名称绑定的 MinIO 实例只用于定位物理范围。
- 核对底层存储是否已经向 Notebook、工作流或平台外用户发过整库凭据，以及这些凭据能否直接读取该前缀。DataItem Grant 冲突检查只覆盖 ADDP 已登记的授权。已经交付的长期存储凭据需要由存储管理员处理。

已确认产品内容读取的服务间委托。由 System 在每次 Manager 分页或 Develop 执行时核实当前 Grant、表 UUID 和版本，将 Polaris 的临时凭据仅交给此次受信任的计算运行时。验收覆盖撤权后的下一页、同名新表、快照过期，以及浏览器和用户代码无法取得凭据。

## Business 部署与本机观察

### 本机 Business MinIO 部署与撤权

2026-12-11 在本机长期开发环境完成联验。使用 `bash business/scripts/start.sh -polaris` 启动 Apache Polaris 1.9.1，warehouse 指向现有 Business MinIO 的专用位置 `s3://addp-iceberg-local-bd01f5/warehouse`。System 登记 `Iceberg Local Polaris`（引擎 ID `45`），REST 地址为 `http://127.0.0.1:18181/api/catalog`，warehouse 为 `addp-iceberg-local-bd01f5`，底层选择 `Business MinIO`，连接状态正常。Iceberg v2 样表 `science.observations` 写入并读回 41 行，表 UUID 为 `c49115b7-9523-410a-b92a-405b4910d4c9`，快照为 `8540610258537798545`。只读 Catalog 身份取得限定到该表路径的临时凭据，有效期 3599 秒，实测同表元数据可读、相邻表元数据读取被拒绝。

| 顺序 | 本机实测 |
| --- | --- |
| Meta 扫描 | 在「选择资源扫描」展开 `science` 并选择 `observations`，基础扫描执行 `505f497c-0f93-452f-bb37-13280a4fd4dd` 成功。后续步骤沿用登记的 DataItem `49595`。 |
| System 授权 | 管理员从 Meta 已登记项中选择 `science / observations · 精确数据项`，向已有普通用户签发 `read`（读取数据，含元数据）。签发命令 `f04696c0-f435-4c35-b418-91c27d2c2f0c`。 |
| Manager 预览 | 普通用户经 Console 和 Gateway 预览同一 DataItem。首屏于 22:15:03 返回 HTTP 200，显示 `station-001` 至 `station-020` 共 20 行，响应包含 `next_page_cursor`。请求 `6000326e-cb00-4da0-98e7-b97124959705` 在 System 的单表读取授权签发和运行时兑换也均返回 HTTP 200。 |
| 撤权和原游标 | 管理员显式撤销上述授权，System 当前授权为零条，历史状态为「已撤销」。普通用户回到 Manager 时预览已清空，原「下一页」按钮已收起。使用同一浏览器会话中的 Manager API 客户端，将首屏原游标和原 DataItem 作为第二页请求经 Gateway 发送。22:18:27 返回 HTTP 403，正文仅为 `{"error":"无权访问该存储引擎"}`，没有数据行。请求 `446876e7-8dc3-4d11-b6cc-dc8a383a3e1a` 对应的 System 单表读取授权签发、Manager 和 Gateway 日志均记录 HTTP 403。 |

**快捷扫描入口的原始失败。** 初次联验时，命名空间 `science` 行上的「扫描」只提交名称。执行 `a9874993-923f-4553-bc53-fbbbfa98fc86` 因 `a native table catalog requires typed locator targets` 失败。上表的成功证据来自「选择资源扫描」中选取原生表的入口。修复后，已从行快捷入口复验单层命名空间和包含多层命名空间的父分支。见 [Meta 命名空间快捷扫描复验](#meta-命名空间快捷扫描复验)。

时间均为北京时间。此次使用本机在运行的开发服务，System、Meta、Manager 和 DuckDB 二进制记录的构建基线为 `e2763d6c2`，Gateway 为 `d75ab8400`，均标记 `vcs.modified=true`。证据范围为本机 Business MinIO，Hosted 与 AWS S3 沿用各自验收记录。保留 Polaris、专用 warehouse、样表和 System 登记供本机复查，普通用户的测试授权已撤销。

#### 共享主线重启后的 ARM64 复验

本机 Polaris 和专用 PG 按 ARM64 镜像与数据目录核验，重启后从原 warehouse 读回原表。[镜像、挂载与表身份](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/docs/plan/Iceberg%E6%8E%A5%E5%85%A5%E9%AA%8C%E6%94%B6%E6%B8%85%E5%8D%95.md#L52-L57)

#### Business 容器重启策略

<a id="历史实测business-默认启动恢复-polaris已停用"></a>

首次启用或显式停止后执行 `bash business/scripts/start.sh -polaris`。Polaris 与专用 PostgreSQL 使用 `unless-stopped`。本机原地应用后容器身份和启动时间未变，健康且可回读。旧默认启动恢复路径已停用。[本机状态与旧路径证据](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/docs/plan/Iceberg%E6%8E%A5%E5%85%A5%E9%AA%8C%E6%94%B6%E6%B8%85%E5%8D%95.md#L60-L76)

#### Docker Desktop 重启后的自动恢复复验

2026-12-13（北京时间），本机共享主线 `2a605f254`。Docker Desktop 重启后直接取证，未执行 Business 启动、重启或容器重建命令。

- **自动恢复。** Business MinIO、Polaris 和专用 PostgreSQL 均在 10:39:19 启动，重启策略为 `unless-stopped`，复查均为 `healthy`。PostgreSQL 15.20 镜像为 `arm64`，容器内为 `aarch64`，数据目录仍挂载 `business_polaris_arm64_20261211`。日志确认跳过初始化，并于 10:39:22 就绪。
- **保持停止。** Polaris Bootstrap 仍是 12 月 12 日 10:42:24 退出的同一次执行，退出码 0。采用 `unless-stopped` 的 FalkorDB 和 Elasticsearch 仍保持重启前的停止状态。Trino 按[既有策略](../../business/README.md#容器重启策略)不自动启动。本次未启动其他按需引擎。
- **数据复读。** 通过 Polaris REST Catalog 加载三张原表，使用原夹具存储身份从 Business MinIO 读回 `science.observations` 的 `station-001` 至 `station-041`，无缺漏或重复。表 UUID 仍为 `c49115b7-9523-410a-b92a-405b4910d4c9`，快照为 `8540610258537798545`。含两张 `survey` 表的身份、快照、元数据位置及样表行数回执，与 ARM64 迁移后及上次手工重启后回执逐字节一致，SHA-256 为 `f10229024fbea06861ded213fe13f549c852334a1975590cbb798e757ad3a7e6`。

本次只验证既有服务恢复和表持久性。未变更 Grant，未重跑普通用户预览、撤权或 Hosted。

## 公有云准入与来源验证

### Iceberg 字段演进与 Security 保护审查

**2026-12-12，主线 `9e4b00515`，本地 T1。** 当时字段身份变化后的保护连续性尚未通过验收。DuckDB 和 Spark 按字段 ID 读取数据的既有实测，不能替代对字段保护和临时原值授权的核验。

[Iceberg 插件](../../common/engine/plugins/icebergrest/facts.go)在 `native.schema` 中保留原生字段 ID。[Meta 提供给 Security 的事实](../../meta/backend/internal/service/metadata_query_items.go)使用标准字段。[公共校验](../../common/dataprotection/table_schema.go)按路径、标准类型、元素类型和可空性计算整表快照与组件指纹，排除顺序和原生 ID。[Manager](../../manager/backend/internal/api/explorer_handler.go)先核 Meta 字段，再由[预览入口](../../manager/backend/internal/preview/preview_provider_database.go)核当前页字段，交付前应用[输出保护](../../manager/backend/internal/api/preview_protection.go)。

对同一表 UUID 和 DataItem，固定有效的预览保护投影，分别核对普通主体和拥有未过期临时原值授权的主体。每个结构都验证了更新后的 Meta 字段校验，以及 Meta 仍保留旧结构时的页面字段复核与输出。

| 场景 | 本地组件结果 |
| --- | --- |
| 原始结构、仅重排 | 整表快照与组件指纹保持一致。普通主体看到掩码，原值获准主体看到预期原值。 |
| 单列改名、删除受保护列 | 更新后的 Meta 结构未通过旧投影校验。保留旧 Meta 时，两个主体均在页面字段复核时被拒绝。 |
| 删除后同名重建、原生字段与路径的对应关系变化 | 发现原生身份发生变化但标准结构仍匹配的情况。旧掩码或临时原值授权可能作用于不同字段，须复核。 |

**证据范围。** 临时 Go 测试通过 `-overlay` 挂入 `make test-module MODULE=manager GO_ONLY=1`，共 6 组结构、每组 2 个主体。测试使用实际插件、表结构序列化、Manager 投影校验、预览和输出保护代码。REST Catalog、页面数据、源读取许可和已安装投影为隔离夹具。未连接现场数据，未走完整授权审批、Polaris 实库或 Hosted 浏览器。Develop 的 Iceberg 查询走[联邦执行准备](../../develop/backend/internal/service/federated_query_service.go)，[本地保护门禁](../../develop/backend/internal/protection/gate.go)对命中已纳管来源的查询直接拒绝，不能把 Manager 结果外推到 Develop。

**后续复验。** 原调查未修改保护判定、投影或授权。后续已将表 UUID 和原生字段 ID 纳入保护判定，详见[字段身份与保护复核](#iceberg-字段身份与保护复核)。

### AWS S3 准入核查

2026-12-11 核对仓库主线 `2ade36ea4` 和当前可用环境。本机未发现 AWS 凭据配置，可见的 GitHub 仓库及 Environment 配置未发现这次 AWS S3 联验的角色或 warehouse 登记。现有 Iceberg Hosted 入口只提供 MinIO 和 RustFS 两套夹具。AWS S3 的凭据签发、Meta 扫描、System 授权和 Manager 预览撤权均待实测。

**Polaris 签发条件。** Polaris 1.9.1 支持使用服务身份调用 AWS STS，承担 Catalog 对应的 IAM 角色，再按表路径和 Catalog 权限签发短时会话。现场需准备隔离的 AWS S3 通用桶及专用前缀，配置所在区域及角色信任。使用 External ID 时，IAM 信任条件须与 Catalog 配置一致。ADDP 使用只具备目标表读取权的 Catalog 身份，核验签发回执声明的前缀等于目标表位置，有效期最长一小时。准入时用同一份签发凭据读取已知存在的目标对象和相邻表对象，并探测目标表内的写入。预期本表可读，相邻表读取和本表写入均返回 HTTP 403。证据只记范围、有效期和响应状态。[Polaris AWS S3 配置](https://polaris.apache.org/releases/1.9.1/configuration/configuring-polaris-for-production/configuring-aws-s3-cloud-storage-specific/) · [凭据签发参考](https://polaris.apache.org/releases/1.9.1/vended-credentials/)

**S3 Engine 连接边界。** ADDP 按指定桶执行 `HeadBucket`，S3 目录根也按该桶发现。AWS 最小权限联验须同时填写 `bucket` 和该桶的实际 `region`，连接测试使用目标桶的 `s3:ListBucket` 权限。省略 `region` 时，锁定版 SDK 可能先向同一桶发送 `GetBucketLocation`。System 通过现有引擎登记表单接收区域和 STS 会话令牌，令牌随凭据加密保存并在管理响应中脱敏。受控 HTTP 测试显式配置了 `region`，验证探测使用 `HeadBucket`，区域与会话令牌随探测、桶内列举和对象读取发送，目标桶返回 403 或 404 时探测失败。System 测试验证了凭据轮换与登记表单。真实 AWS 的登记、签发和读取仍待实测。[AWS S3 操作权限](https://docs.aws.amazon.com/AmazonS3/latest/userguide/using-with-s3-policy-actions.html)

**业务取证。** 准入后，先由 Meta 扫描登记表，记录同一 DataItem ID、指纹和 Iceberg 表 UUID。System 对该项为普通用户签发精确 `read` Grant。该用户经 Console 和 Gateway 在 Manager 取得首屏及下一页游标。管理员撤销同一 Grant 后，普通用户在原会话中沿用原游标请求下一页，确认 HTTP 403 且无数据。保留扫描、Grant、预览、撤销及清理回执。

### Iceberg 字段身份与保护复核

2026-12-13 在本地隔离环境验证顶层字段。表级 DataItem 和 Grant 仍按既有流程管理。字段保护另核表 UUID、原生字段 ID、路径、标准类型和可空性。存量纳管表缺字段身份时需要深扫、重新发现并复核，不按同名继承旧例外。

| 层次 | 实测结果 |
| --- | --- |
| Meta 和 Manager Go 测试 | Meta 对仅有基础扫描、缺少字段身份或表 UUID 不一致的记录拒绝提供字段保护事实。Manager 同时测试普通用户和持有效临时原值授权的用户。原结构和仅调整列序时，前者看到掩码，后者可见原值。改名、删除、同名换 ID、交换两列名称、同名换表、身份缺失六种情况都拒绝返回预览页。已分别覆盖 Meta 已更新与 Meta 仍旧、实际页已变化。 |
| Security 发现与复核 | SQLite 与 PostgreSQL 的 `iceberg_field_identity_requires_review` 均通过。首次测试复现了未复核的临时保护被重发现替换。修复后，无关列新增可以继续发现。受保护字段身份改变时，发现执行返回 `iceberg_previous_finding_review_required`，保留原待审 Finding 和投影。多字段只复核一项仍不能替换其余未审规则。已正式评估的字段重发现后仍按旧指纹拒绝。复核新字段后原值例外为 `superseded`，原获批主体只见掩码。 |
| DuckDB 1.4.5 真实文件 | PyIceberg 生成同一快照的四版元数据。仅指定快照 ID 会继续返回旧列。使用租约固定的元数据文件并核实其当前快照和表 UUID 后，实读依次为 `station#3 / note#4`、`name#3 / note#4`、`name#4 / note#3`、`name#4 / note#5`。四次结构摘要不同，最后一版新列在原数据行上为 null。 |
| Polaris、MinIO 和计算引擎 | 隔离实库 `TestPolarisMetaScan` 核实深扫落库的 `station#1` 及表 UUID。只读凭据读取本表成功，读相邻表、写本表均为 403。System 委托通过。DuckDB 以旧文件读取 `station#1`，以改名后文件读取 `name#1`，同一快照均分页得到 A、B。给当前文件配旧快照时拒绝返回页。追加、位置删除和等值删除后读到 A。首次下载 httpfs 时遇到 EOF，保留失败，后续使用本机 DuckDB 1.4.5 扩展缓存运行 `make test-common-iceberg-rest` 通过。Spark 只用 System 委托读取当前、历史和空表版本通过。独占容器、卷和网络已清理。 |
| Manager 浏览器 | 模拟 `403/security_protection_required`，中英文提示均指向管理员复核。首次测试 Web 服务启动超时，保持原 30 秒上限和断言复验，`preview-failure.spec.js` 46 项通过，构建通过。 |

管理员应先复核原临时保护，再重新发现、复核当前字段。如需查看原值，须为新修订重新申请。上述本地验证没有修改现场 Grant 或保护登记。

### MinIO Hosted 字段演进与保护复核

2026-12-18，[完整部署作业](https://github.com/pampa0629/addp/actions/runs/50120104019/job/154539743169)固定 `a16f6452b5e16392b6762c77cca57a4c77aacc8b`，首次执行通过。沿用 Console 原场景，新增字段步骤经 Gateway 调用 Meta、System、Security 和 Manager 正式接口。Spark 在独占 Polaris 和 MinIO 环境变更顶层字段，Manager 通过 DuckDB 预览。字段步骤未验证页面点击或 Develop 查询保护。

Meta 深扫 `science/contacts` 登记 DataItem `11`，表 UUID 为 `08413714-5eaf-4799-ab47-bc42015f15e5`。System 对申请人 `60` 签发精确 `read` Grant `824c773c-1f8c-452c-9ff3-20b66e958201`。Security 纳管后首次预览两列均脱敏。三次演进期间表 UUID、DataItem、指纹和表授权保持不变。每轮先申请单列原值，自己审批返回 403，复核人 `61` 批准后实读该列原值，另一列仍脱敏。

| Spark 操作 | Polaris 当前字段与原生 ID | Schema ID | 数据快照 | 复核后 Manager |
| --- | --- | --- | --- | --- |
| 初始表 | `phone#1`、`telephone#2` | 0 | `6287594734456991967` | 200，两列脱敏 |
| 改名 | `mobile#1`、`telephone#2` | 1 | 不变 | 200，先确认新名称的保护，再退役已消失的旧路径评估 |
| 删除后同名重建，写入非空新值 | `mobile#3`、`telephone#2` | 3 | `4331247187908987202` | 200，按新值核对掩码 |
| 交换列名 | `telephone#3`、`mobile#2` | 6 | 不变 | 200，按交换后的两列逐值核对掩码 |

每次演进都在三个时点请求预览，共 **9 次**返回 `403/security_protection_required`，响应不含数据。Meta 尚未重扫时，请求前后均读回旧结构，每次观察到一次 Catalog 临时凭据请求。深扫读回新结构后、Security 重新发现但尚未复核时，两个时点均没有新增凭据请求。三轮复核后，原申请人的旧例外仍在原有效期内，状态均为 `superseded`，同一申请人只见掩码。最后撤销表 Grant，System 对申请人核验原目标返回 403。

[官方工件](https://github.com/pampa0629/addp/actions/runs/50120104019/artifacts/17149937942)的 ZIP SHA-256 为 `56b8f372f1aafe0285a2de64f0f6ccdfb4d910a9a141a892444a9ffc5e1ab412`。摘要和三项 CRC 均通过，`iceberg-browser.json` 的 `field_security.result=passed`，`summary.txt` 确认清理通过且基础设施零残留。

保留两次夹具失败。[首轮](https://github.com/pampa0629/addp/actions/runs/50099685287/job/154467715479)未把申请人与复核人写入私有身份文件，字段步骤未执行。[第二轮](https://github.com/pampa0629/addp/actions/runs/50108006142/job/154497190948)完成三轮字段复核，撤销表 Grant 前误读已清空的管理员环境变量。两轮均清理成功，整轮均未通过。最终版本复用私有管理员客户端，保留原撤权断言。

### Develop 纳管与旧执行回读

2026-12-18，[MinIO Hosted T4](https://github.com/pampa0629/addp/actions/runs/50196683425/job/154807415874) 首次执行成功，源码与编排固定 `07935f1a00fc4505c6aa017e9b751a623125692e`。字段步骤经 Gateway 调用正式接口。沿用 Console 原场景，未验证新增步骤的页面交互。新执行拒绝和授权换版断言通过，旧执行原值回读和投影语法错误单列如下。

Meta 扫描 `science/contacts` 登记 DataItem `11`，表 UUID `af24c43c-c7b5-4504-9994-93c78c2189d2`。System 对申请人 `60` 签发精确 read Grant `908892ec-92c3-4ef5-89a7-6f1adfce1bc0`。纳管前，DuckDB、Spark 的 `SELECT * … LIMIT 1` 各请求一次表凭据，当次和历史均核对一行样本。Spark 应用 `app-20261218012935-0003` 完成。

| 纳管后的核验 | 实测 |
| --- | --- |
| 新执行 | 首次纳管后各一次。改名、删除后同名重建、交换列名三轮，在例外有效、Meta 尚未重扫、复核完成三个时点各执行两引擎。共 20 个不同执行 ID，准备阶段均为 `protection_operation_unsupported`，当次结果与历史详情均无结果，新增凭据请求为 0。联邦读取尚不支持对纳管表按列脱敏或交付原值。 |
| 原值例外 | 三次申请均由独立复核人 `61` 批准 Manager preview 和 Develop query。两出口每轮旧例外在有效期内变为 `superseded`。后两轮同一字段路径复用例外 ID，按来源申请和评估修订核对。Manager 许可期间仅获批列可见原值，演进后各轮重扫前、重扫后及重发现待审共 9 次拒绝，复核后两列恢复脱敏。 |
| **P0 旧执行仍可读** | DuckDB `fefabdbb-718d-47c8-add6-a7cb3902dfed`、Spark `027ca206-cd13-4199-99dd-c9e013dbd51c`。纳管后首次申请前，以及撤销表 Grant 且 System 精确检查返回 403 后，原申请人分别请求 `GET /api/v1/develop/executions/{id}` 和同一路径的 `/result`。8 次均为 HTTP 200 且响应包含原值。只核对原执行人，未测试跨用户历史或导出。 |
| 别名和表达式 | 两引擎分别提交 `phone AS contact`、`length(phone) AS digits`。4 次均在提交时返回 HTTP 500 和 `query read set unresolved`，未创建执行、未申请表凭据。该错误不计入保护拒绝，尚需明确提示不支持的查询形式。 |

[结果与历史契约](../spec/addp数据安全与隐私保护实现规范.md#102-develop-当次原值结果与脱敏历史)区分当次原值暂存与历史默认结果。纳管前的联邦查询把当时可见行写入默认结果。上述版本的[历史详情](../../develop/backend/internal/service/execution_read_access.go)直接带回该结果，[当次接口](../../develop/backend/internal/service/query_result.go)在没有暂存原值时沿用详情，两处均未复核当前表授权和纳管状态。

[官方工件](https://github.com/pampa0629/addp/actions/runs/50196683425/artifacts/17184128064) ZIP SHA-256 `1df348e079c671906a966449e9e5d8c772b8aaeeeb42316c43b4394f516579a5` 和三项 CRC 通过。`iceberg-browser.json` 的 `field_security.develop` 分列旧执行两次回读与投影结果，三轮执行见各阶段的 `develop`。回执不含样本原值。`cleanup=passed`，`infra_cleanup=zero_residuals`。

**修复后隔离回归已通过。** 2026-12-18，`make test-module MODULE=develop GO_ONLY=1` 通过。[HTTP 回归](../../develop/backend/internal/api/execution_read_access_test.go)用 SQLite 保存 DuckDB、Spark 两类执行记录，用测试替身提供 System、Meta 和保护状态。授权有效且表未纳管时，两处均可读取。分别模拟纳管、撤权、授权服务不可用、同名换表及引擎版本变化后，详情仍返回 200 和原成功状态，省略 `metadata.result`，当次结果返回 403 `data_protection_required`。执行列表不带预览。恢复原条件后原执行仍可回读。畸形表 UUID 也拒绝交付。

`make test-iceberg-online-runner` 通过。修复版 [MinIO Hosted T4](https://github.com/pampa0629/addp/actions/runs/50475158061/job/155744815145) 固定提交 `da71889cb74f7d9e5842b8d197f3f220d99d4d95`，Run、Job 和证据上传均成功。官方工件 [online-t4-iceberg-table-read-50475158061](https://github.com/pampa0629/addp/actions/artifacts/17306681499) 包含 `iceberg-browser.json`、`summary.txt` 和 `readiness.txt`。三份文件 SHA-256 分别为 `850710ec0499b8489f47a1578931a38b36e24ee1c21661ee95f7318e19ba2b55`、`f549d5f889ef59140b086b1de01703732701def61d607b9d395b55cfb6968a7b` 和 `c9793fda727758111a44c25a2aefb7fe3df13be058021ec9cb085bd89b500b43`，`summary.txt` 的 `result=passed`、`cleanup=passed` 和 `infra_cleanup=zero_residuals` 均已核对。

同一 DataItem `11` 的纳管前执行由 DuckDB `bbcd0630-f331-40ce-9528-541af9f19fde` 和 Spark `d3a5340c-3d53-4623-b89b-8a0f0123477e` 产生，各返回 41 行。纳管后再次请求旧执行，DuckDB 和 Spark 的历史详情各返回 HTTP 200，执行身份和成功状态保留，`original_visible=false` 且不含结果数据。当次 `/result` 各返回 HTTP 403，`original_visible=false`。撤销用户 Grant 后再次请求同两条旧执行，历史详情仍各为 HTTP 200 且不含原值，当次 `/result` 仍各为 HTTP 403。四个历史详情请求与四个当次结果请求共 8 次，均符合修复后的交付契约。撤权后的新 DuckDB、Spark 执行也均在结果阶段拒绝，System 读取检查返回 HTTP 403。字段保护 `field_security.result=passed`，本轮未重跑修复前失败场景，原工件继续保留为对照证据。

### Develop 直接字段冻结与全列读取隔离

[第一阶段合入版本](https://github.com/pampa0629/addp/pull/633) `1d639c0b0` 的 Develop 隔离测试复现了读取范围错误。对单列表执行 `SELECT "id" AS "key"` 时，冻结后仍调用全列读取路径，夹具记录到 2 次授权观察、1 次引用签发、1 次分页请求并返回结果。该复现没有访问真实仓库，不能据此判断现场交付情况。

第一阶段修复后，直接字段和别名可以在内部解析并冻结。当时实际执行仍限于全列，现行规则见[直接字段读取委托](../spec/addp数据安全与隐私保护实现规范.md#102-develop-当次原值结果与脱敏历史)。`make test-module MODULE=develop GO_ONLY=1` 通过，复现用例返回 `iceberg_query_unsupported`，上述三类调用均为 0。DuckDB、Spark 引用语法、重复列、输出重名、错误表 UUID、无效原生字段 ID、表达式和过滤均有回归覆盖。执行快照复制与序列化保留原字段身份，显式选列不能改用 `*` 执行。正常全列读取仍覆盖跨页快照固定和交付前撤权。

Develop API 隔离夹具使用旧版无投影标记的显式选列记录，历史详情返回 200 并省略结果，`/result` 返回 403。`make test-iceberg-online-runner` 的 25 项测试及夹具通过。本次没有执行 Hosted 或真实引擎按列读取。

### System 读取范围核验

本次从 [#636](https://github.com/pampa0629/addp/pull/636) 合入版本 `73780bfb6` 开始。此前联调会话确认该版 Develop 8185 已就绪并注册，Gateway 8000、System 8180 同版就绪。这项运行记录只对应第一阶段。

| 第二阶段本地验证 | 结果 |
| --- | --- |
| Meta PostgreSQL `authorization-facts` | 基础记录保留表 UUID。深扫结构产生有序摘要，授权事实不含字段名。同名换 ID 改变摘要，缺 ID 不生成摘要，原 Grant 边界哈希不变。 |
| System IAM PostgreSQL `engineaccess / iceberg-read` | 用真实测试用户、授权记录和执行证明，Meta 由夹具提供。Manager 可用匹配的纳管摘要预览，期限受保护到期时间约束。Develop 的 DuckDB、Spark 两种执行身份均拒绝纳管来源及原生 ID 变化。原表级、节点级、撤权和到期断言通过。 |
| System 服务与授权单元测试 | 拒绝缺列、子集、重复、重排、交换列名、同名重建、别名、类型及可空性不符。安全摘要缺失、过期或与新结构不符时拒绝。隔离 Catalog 返回不同原生 ID 时，兑换失败且不能重放，匹配时可兑换。 |
| Manager 和 Develop 定向测试 | Manager 旧游标跨字段代际时不再申请引用。Develop 正常全列请求带冻结字段，显式选列仍在授权前被拒绝。 |
| 独占 Polaris、MinIO 和双引擎 | `make test-common-iceberg-rest` 验证重建后原表仍可见、Meta 扫描、只读租约、System 兑换、DuckDB 固定快照和 Spark 独立执行器。System 的授权裁决使用夹具，真实 Catalog 返回的同名字段为 ID 1，冻结 ID 2 时拒绝交付凭据，原引用不可重放，冻结 ID 1 时成功。 |

冻结字段与 Meta 不符时，System 在请求 Catalog 租约前拒绝。只有 Catalog 已变而 Meta 仍旧时，本轮实测在取得租约响应后拦截。首轮在只读租约验证后因本机 Python 缺少默认 CA 文件而无法下载 Spark 依赖。仅为测试进程指定系统 CA，两份 JAR 均通过仓库 SHA-256 校验，再经同一入口完整通过，两轮隔离资源均已清理。

Common、System、Meta、Manager、Develop 的 Go 模块门禁与 25 项 Online Runner 测试通过。该阶段尚未开放直接选列。保留之前各轮固定版本的原始证据。

### Develop 双引擎直接字段投影

2026-12-20 在 [System 字段核验](https://github.com/pampa0629/addp/pull/646) 基础上验证。Grant 仍指向 Meta 登记的 DataItem。显式投影收窄单次执行的输出范围，不增加字段授权或原值例外。

| 入口 | 实测 |
| --- | --- |
| `make test-common-iceberg-rest` | 独占 Polaris、MinIO 及 System 服务夹具。三列表按原生 ID 2、1 反序选取 `quality AS metric`、`station AS site`，DuckDB 和 Spark 分页只返回这两列，末页无行且保留列序与身份。错误字段 ID 和快照均拒绝。复读改名前快照、只改名未追加的元数据、初始空表和删除后的版本。夹具卷及网络已清理。 |
| `make test-system-iam-postgres` 的 `engineaccess / iceberg-read` | 复用同一源表 Grant，DuckDB、Spark 两种执行证明都能选择一个合法字段，替换原生 ID 后拒绝。Meta 事实由夹具提供。 |
| Develop 服务和 HTTP | 恢复已标记的显式选列，拒绝替换为星号。空结果仍检查列身份、类型、可空性与行键。纳管、撤权和同名换 ID 时旧执行仅留审计，结果接口拒绝。缺少显式标志的历史选列仍不可交付。 |

**MinIO Hosted 已通过。** [Run 50576613122 / Job 156060322089](https://github.com/pampa0629/addp/actions/runs/50576613122/job/156060322089) 第一次执行，源码与编排固定 `d17a2c5b59357663ab7f0e9f9f26e996931a6cfb`。[官方工件 17347402047](https://github.com/pampa0629/addp/actions/runs/50576613122/artifacts/17347402047) 的 ZIP SHA-256 为 `b718bab0415e5fda71398ae3b594079a4a62f766df540fbff1be3c93dd755d1c`。独立下载复核摘要、3 个文件 CRC 和回执版本。场景通过，`cleanup=passed`、`infra_cleanup=zero_residuals`。

Console 浏览器在 DataItem 4 验证原有全列链路，追加后原游标仍读 20＋20＋1 行，新预览读 20＋20＋20＋1 行，撤销 read 后原游标返回 403。下列新增选列通过 Gateway 调用 Develop，在另一张已扫描并获精确 read Grant 的 DataItem 11 上执行，表 UUID 为 `721a4207-c4a5-4a65-b219-8b009daa74b6`。

| Gateway 查询 | DuckDB 执行 | Spark 执行 | 当次结果与历史详情 |
| --- | --- | --- | --- |
| 只选 phone 并命名为 contact | `549b54b6-7c8d-45eb-acb3-b8c2853de340` | `f45fe6cb-f460-4b67-86a7-8de54b06a33b`，`app-20261220042114-0004` | 均为一行一列，原生 ID 1。无 telephone 的值。每次执行请求一次租约。 |
| 反序选择 telephone、phone 并指定别名，LIMIT 0 | `cdf2b217-0f0a-424b-bcde-aa968bd67514` | `5cebed14-3a01-48aa-8725-e21590fe9743`，`app-20261220042124-0005` | 均为零行，输出列依次为 other、contact，原生 ID 依次为 2、1。每次执行请求一次租约。 |

- Security 纳管后、已有有效 Develop 原值例外时，两端重新提交带引号的单列别名查询均在准备阶段拒绝，原因是 `protection_operation_unsupported`，租约请求为 0。当时未加引号的别名、计算表达式、常量谓词各返回 422 `iceberg_query_unsupported`，租约请求为 0。
- 对纳管前的单列执行，在纳管后及最终撤权后分别回读。两端共 8 次，历史详情 4 次返回 200 且省略结果，当次结果 4 次返回 403，无原值。撤权时表仍受保护，System 单独核验 read 返回 403。
- 改名、删除后同名重建、交换列名三阶段，Meta 未重扫时 Manager 均返回 403，复核后均恢复一行脱敏预览。三份旧原值例外均在未到期时变为 `superseded`。

### Develop 双引擎条件过滤

2026-12-21，[#709](https://github.com/pampa0629/addp/pull/709) 的 [MinIO Hosted 联验](https://github.com/pampa0629/addp/actions/runs/50703236041/job/156456739249) 第一次执行通过。源码和编排均固定为 `12f6f408318bb36383e2f280d90dd5141c4198d7`。[官方工件 17400011833](https://github.com/pampa0629/addp/actions/runs/50703236041/artifacts/17400011833) 的 SHA-256 为 `aa39e9c94004f7c85b47bcac091c8947c6e0dea4c243012aaefd120dc0707450`，三项 CRC 通过。浏览器和 Gateway 结果在 `iceberg-browser.json`，`summary.txt` 记录 `cleanup=passed`、`infra_cleanup=zero_residuals`。

**Console 独立撤权。** 普通用户使用 Meta 扫描、System 授权的 DataItem 4。追加后的全表查询两端均返回 61 行。以站名做等值筛选，配合 LIMIT 1，两端均在工作台显示唯一符合条件的末行。撤销 read 后，System 核验和 Manager 原游标翻页均返回 403。两次过滤执行的历史详情均返回 200 且省略结果，当次结果均返回 403 `data_protection_required`。重新提交的两次查询在轮询时返回 HTTP 200，执行状态为 `failed`，原因为 `permission_denied`，无预览行。

**Gateway 独立纳管。** DataItem 11 的表 UUID 为 `5f2fce20-537f-401e-b68b-dec76844dcab`。仅输出 `phone AS contact`，用原生 ID 2 的 `telephone` 过滤。两端当次和历史结果都仅有 `contact`，保留原生 ID 1，未返回过滤列或其值。两组均使用 LIMIT 1，空结果由条件产生。

| 入口与条件 | DuckDB 执行 | Spark 执行及应用 | 每端行数 |
| --- | --- | --- | --- |
| Console 站名等值 | `7ee9ba49-00dc-4f3d-b03e-5dab753720d2` | `a8ef4bae-944a-41bc-baa8-bbd2734514a5`，`app-20261221013507-0002` | 1 |
| Gateway 隐藏列 IS NOT NULL | `4cefcaae-d63a-4cc7-b068-49c14756fc93` | `89a247ac-4f94-4344-9b1b-59a0d1d1ce43`，`app-20261221013945-0007` | 1 |
| Gateway 隐藏列 IS NULL | `66a42aea-d60d-477d-9b37-f8464d1193f4` | `c982f055-d778-4ece-8084-7de7332d4f04`，`app-20261221013957-0008` | 0 |

- Grant 仍有效时，Security 纳管后两端均拒绝相同的隐藏列过滤。列名交换前，申请人对 `mobile`（ID 3）有有效 Develop 原值例外，仅用该列过滤并输出 `telephone` 也被两端拒绝。四次拒绝均发生在准备阶段，原因 `protection_operation_unsupported`，各自新增租约 0。两端常量谓词仍返回 422，租约 0。
- 对纳管前的非空过滤执行，在纳管后和最终撤权后分别回读。共 8 次，历史 4 次均为 200 且省略结果，当次 4 次均为 403，无原值。最终撤权时表仍受保护，独立撤权证据见 DataItem 4。
- **本地独占实库。** 开放 Develop 前，`make test-common-iceberg-rest` 在固定快照上用未输出的 BIGINT 做超出双精度安全整数范围的精确区间比较。两端按输出列升序、NULLS LAST，每页一行依次返回 B、C、空页，均拒绝错误的过滤字段 ID。执行恢复时丢失或替换条件、历史回读时隐藏字段身份漂移由 Develop 单元测试覆盖。本机结果见[Console 条件过滤复验](#本机-console-条件过滤复验)。

### 本机 Console 双引擎直接投影复验

2026-12-20，运行基线 `5d1f192254`。Console 查询工作台可选 DuckDB 联邦查询 Runtime 和 Business Spark。Gateway、System、Meta、Manager、Develop 的就绪响应与 DuckDB 健康响应均回显该提交。Spark 健康接口返回 healthy，不回显 Git 提交。

本轮准备时，System 对 `Iceberg Local Polaris` 显示当前授权 0 条，唯一历史记录为之前撤销的 `science / observations` 精确 read。当前用户的 DuckDB 联邦来源树中没有该引擎。核对 Polaris 当前结构，原表 UUID 仍为 `c49115b7-9523-410a-b92a-405b4910d4c9`，快照 `8540610258537798545`，只有 `station`（原生 ID 1、string）。同列重复选择不满足多列验收。上述事实仅证明现场起点，不能用 Hosted 的 DataItem 11 代替本机结果。

**样表与权限。** 在同一专用 warehouse 新建 Iceberg v2 表 `science.projection_sample`，表 UUID `4dba380d-9013-42c9-b3ff-3efa16589c96`，快照 `5367955351501751980`。写入 3 行合成数据。Polaris 原读取角色只新增该表的 `TABLE_READ_PROPERTIES` 和 `TABLE_READ_DATA`，保留样表供后续复验。复用仓库锁定并经 SHA-256 校验的两份 Iceberg 1.10.2 JAR，填充本机 Spark 运行时依赖缓存。样表写入期间 Spark 报告 REST 指标上报失败，随后 Catalog 快照及两端内容均读回成功。

1. **Meta** 在 Console 选择唯一目标 `addp://engine/45/path/science/projection_sample?type=table`，深扫提交 HTTP 201，执行 `ea2d3e8d-0dce-4e70-a5b7-be09c77d2e70` 成功，回执为 1 个数据项、3 个字段。Develop 资源定位符返回 DataItem `49765`。System 候选的 UUID 与 Polaris 新表一致，含有序结构摘要。
2. **System** 以当前租户开发管理员的个人账号为接收方，21:47:20 签发唯一精确 read，HTTP 201，授权请求 `ed54fb52-702a-4eb1-9c7e-62b344082f49`。返回指纹和边界哈希与上述候选一致。没有目录或引擎级授权。本轮覆盖该账号的实际执行，普通用户隔离沿用独立 Hosted 证据。
3. **Develop** 在同一 Console 查询工作台，分别使用 Business Spark 和 DuckDB 联邦查询 Runtime 对 `Iceberg_Local_Polaris` 下的同一张表提交查询。下表用字段原名简写，实测 Spark 用反引号，DuckDB 用双引号，各路径段、字段和别名均独立引用。前三组 `LIMIT 3`，末组 `LIMIT 0`。按执行 ID 核对页面和 Gateway 实际返回的 `/result`，8 次均为 success。逐次校验表 UUID、列名及顺序、原生 ID、行数和每行键集合，未返回未选列。

| 选择字段及结果 | 原生 ID | DuckDB 执行 | Spark 执行 |
| --- | --- | --- | --- |
| station，3 行 A、B、C | 1 | `bf58db49-dbff-40f6-8b57-eda1a0d4dea6` | `9497acaa-a98d-4361-873e-6bb7685f0264` |
| reading、station，3 行，按列序对应 (10, A)、(20, B)、(NULL, C) | 2、1 | `607894b0-06d6-49de-b372-1b1d532543ca` | `d8141b7f-dd39-429b-990b-8b7685e5591c` |
| quality AS rating，仅返回 rating，3 行 fair、good、unknown | 3 | `50a353d9-4a7b-4489-8232-19cd91bd516d` | `1f10375d-7d04-40fe-9c3c-ae3b31ffd759` |
| quality AS rating、station AS site，零行 | 3、1 | `94ddc469-0f92-431e-8069-667cb38b91cd` | `75d61689-ae2a-4381-ada9-22d7d73bc87a` |

**展示与排序。** 空结果的响应保留 rating、site 两列及原生身份，预览行为 `[]`。Console 显示“执行成功，但无数据”和 0 行，未展示空表表头。多列结果按行集合比对一致，Spark 将 NULL 行排在最前，DuckDB 排在最后。本轮无用户排序语句，不能据此承诺两引擎截取相同的前 N 行。

**撤权。** 21:51:19 在 System 提前收回该关系，HTTP 200，撤销清单仅含本轮请求号。当前该用户的授权为 0，历史状态已撤销。重新提交首组查询，DuckDB 执行 `3bf497c2-17ce-4ea1-bd2f-a4defafece96` 和 Spark 执行 `e0a279cc-7b33-491e-9a05-232dc8f6edc5` 的结果接口均为 HTTP 200，执行状态均为 failed，诊断为 `authorization / permission_denied`，未包含 `metadata.result`。未修改原 observations 表或原有授权，结束时两张表 UUID 和快照均与各自读前一致。

**首次观察。** 新表准备前，在无有效 Grant 的状态下对旧表 observations 提交带双引号的 station 单列查询，DuckDB 工作台显示 Iceberg 语法范围提示。System 授权事实复查显示原表基础识别 complete、UUID 正确，但缺少有序字段摘要。当时 [freezeIcebergFields](../../develop/backend/internal/service/iceberg_query.go) 在无法冻结完整字段身份时与语法错误共用 `iceberg_query_unsupported`。这一提示不足以区分两种情况。未重扫原表，也未单独签发原表 Grant。此项不计入新表的授权拒绝证据。Meta 扫描列表初次显示为空，重载页面并等待引擎列表接口返回 200 后可见引擎，未提交重复扫描。

### 本机 Console 条件过滤复验

2026-12-21，北京时间。共享环境完成换载后，Gateway、System、Meta、Manager、Develop 的就绪响应和 DuckDB 的健康响应均为 `8e91e0c92f3c8d9e46e4aeb11ce8fea39a1be5da`。Spark 返回 healthy，未回显 Git 提交。使用 Console 当前租户开发管理员账号和[已有三列合成样表](#本机-console-双引擎直接投影复验)，未重扫、改表或保存查询任务。

1. **Meta** 已登记 `science/projection_sample`。System 精确候选显示基础识别完整，表 UUID `4dba380d-9013-42c9-b3ff-3efa16589c96`，具备有序字段摘要。授权后 Develop 资源树的 Meta 回执为 `addp://engine/45/path/science/projection_sample?type=table&item_id=49765`。
2. **System** 初始当前授权 0 条。21:35:00 仅向当前账号签发该精确数据项的 read，HTTP 201，请求号 `d3e2cb3c-f1cf-47a6-bccd-01df8736a72e`，到期时间 22:05。指纹及边界哈希与授权前候选相同。
3. **Develop** 在 Console 查询工作台分别选择 DuckDB 联邦查询 Runtime（18）和 Business Spark（4）。按引擎引用规则输入同一组 SQL。下表省略相同的表路径和标识符引号。核对工作台、执行编号、原查询及 Gateway 返回的字段身份、行数、顺序和每行键集合，10 次均成功。

| 输出 | 条件与截取 | 两端实际结果 | DuckDB 执行 | Spark 执行 |
| --- | --- | --- | --- | --- |
| station AS site | reading IS NULL，LIMIT 3 | 仅 C | `ab63f05b-83bc-4ac5-9ee5-f7151518d61e` | `18c72f81-247d-4748-8bc2-61a9480651a0` |
| station AS site | reading >= 10 AND reading < 20，LIMIT 3 | 仅 A | `6c9b6513-9c31-4e32-a985-f4c7122d7d55` | `99c9ca46-0fd9-430d-8b2e-f1209b71ce25` |
| reading、station | station IS NOT NULL，LIMIT 3 | (10, A)、(20, B)、(NULL, C) | `1a23f52d-e3a5-4b4d-9d05-ed8f5d767263` | `9fdf8ef8-f8a9-49b0-af1b-f3a6cb8eba25` |
| reading、station | station IS NOT NULL，LIMIT 1 | 仅 (10, A) | `5ab9906e-0c8b-4f5b-95bb-a23c36a6a3c3` | `422bd50e-d539-4d43-965a-7ca3dd90e8b1` |
| station AS site | reading > 20，LIMIT 3 | 0 行，保留 site | `e4b3ac86-1cbf-4245-a6c0-7b80bd70a2cf` | `799a1ab8-d5f9-4489-b3f0-fd252f78c3b4` |

隐藏过滤列 reading 的原生 ID 为 2，输出 site 只保留 station 的 ID 1。空结果页显示“执行成功，但无数据”，响应包含列身份和空数组。双列输出的 ID 顺序为 2、1，NULL 均排末尾，前次 Spark 将 NULL 排首位的差异已消除。LIMIT 1 只验证首行截取。工作台没有逐页设置运行时页长，本轮未在三行表上跨页，逐页证据见[独占实库](#develop-双引擎条件过滤)。

**撤权后交付。** 21:38:14，System 撤销返回 200，撤销清单只有本轮请求号，当前授权恢复为 0 条。原样重提首组查询，DuckDB `c44868ea-a5df-4a76-97f1-1faa5cc58c40` 和 Spark `65d08b06-defc-43d6-8810-f57adf266128` 的结果轮询均返回 HTTP 200，执行状态 `failed`，原因 `permission_denied`，没有 `metadata.result`。工作台提示权限不足。逐一打开上述 10 条旧执行的 Console 详情，Gateway 均返回 200，保留执行号及 `success`，省略 `metadata.result`，页面均显示“暂无执行结果”。详情页读取历史接口，本机未独立取得旧执行 `/result` 的响应。该接口的撤权后 403 见[独立 Hosted 记录](#develop-双引擎条件过滤)。

本轮区间只引用一个源字段。[多字段 AND](Iceberg条件过滤安全设计.md#多字段-and-安全设计) 仍处于设计阶段。

### Meta 命名空间快捷扫描复验

2026-12-11 使用独立工作树运行 Console 与 Meta 前端，经本机 Gateway、Meta Worker 和既有 `Iceberg Local Polaris`（引擎 `45`）扫描 Business MinIO warehouse。此前命名空间行只提交名称，`science` 的扫描执行 `a9874993-923f-4553-bc53-fbbbfa98fc86` 因缺少带类型定位失败。修复后，行操作与「选择资源扫描」使用同一个 Engine Catalog 适配器和手动扫描提交入口，确认对话框仍显示实际范围。

| 入口 | 请求中的唯一 `targets` 定位 | 实测 |
| --- | --- | --- |
| `science` 行「扫描」 | `addp://engine/45/path/science?type=namespace` | HTTP 201，执行 `1a15c164-57cc-4ccf-88ba-23e81c8066c9` 成功，扫描 1 张表。 |
| 「选择资源扫描」选第三层 `survey/urban/daily` | `addp://engine/45/path/survey/urban/daily?type=namespace` | HTTP 201，执行 `33dbd29e-a2c1-4d6b-a5ec-3a9fd2289ba9` 成功，只扫描 1 张表，`survey/urban/daily/observations` 落库。 |
| `survey` 父命名空间行「扫描」 | `addp://engine/45/path/survey?type=namespace` | HTTP 201，执行 `98dec7a1-f3bc-46d8-aaea-cbb59df989e5` 成功，扫描 4 个目录节点、2 张表。此时才登记相邻的 `survey/rural/observations`。 |

三个请求均为基础扫描。两个子命名空间中的同名表具有不同的 Iceberg UUID，完整路径分别保留。多层精确扫描先于父分支扫描执行，用相邻分支的首次落库顺序核对范围。样表留在专用 warehouse，两个新增表的 Polaris 夹具只授元数据发现权限，本轮没有签发 ADDP 内容读取 Grant。

### RustFS 单表临时凭据

2026-12-10 使用仓库固定的 Apache Polaris 1.9.1 和 RustFS 1.0.5 在本机独占容器中通过 `make test-common-iceberg-rest COMMON_ICEBERG_REST_TEST_ARGS=--rustfs-read-lease`。Polaris 指向 RustFS 的内部 S3 端点，夹具客户端使用临时映射的回环端口。Catalog 重启后，`science.observations` 的 UUID 和元数据路径保持一致。

只读 Catalog 身份只能发现获准的表。ADDP 客户端取得与该表位置一致的会话凭据，有效期大于零且最长一小时，用它从 RustFS 读回该表的 Iceberg 元数据并核对 UUID。用同一凭据读取相邻表的元数据返回 HTTP 403，向本表路径写入也返回 HTTP 403。独占容器、卷和网络清理后均无残留。该用例使用空表，验证范围为 Catalog 与对象存储之间的权限边界。实际数据的 Meta 扫描、System 精确 Grant、Manager 预览和 Develop 双引擎查询见[完整部署回执](#rustfs-完整部署读取与撤权)。

端点配置见 [Apache Polaris RustFS 示例](https://polaris.apache.org/guides/rustfs/)。

## Hosted 身份与交付

### 完整部署浏览器联验

手工 Hosted 场景 `iceberg-table-read` 使用本轮独占的 Polaris、MinIO warehouse 和租户。授权管理员准备一张 41 行的 Iceberg v2 表，Meta 扫描后按表 UUID 对普通用户授权。该用户通过 Console 和 Gateway 在 Manager 取得第一页和下一页游标，在 Develop 分别选择 DuckDB 和 Spark 查询同一张表。管理员撤销这条 Grant 后，保留原浏览器会话，点击下一页并分别重新执行两条查询。验收记录须区分权限拒绝、游标失效、会话过期和运行时错误，并核实本轮资源清理。浏览器实测及门禁结果如下。

**验收通过。** [Hosted 47026169348](https://github.com/pampa0629/addp/actions/runs/47026169348/job/143979540392) 在提交 `a5e58a4cf` 上完成了全部页面断言、Online 回执校验和资源清理。独立租户在专用 MinIO warehouse 中使用 `science.observations`，表 UUID 为 `9972ca25-98fb-49c0-b0f0-38c92beb8945`，Meta 扫描执行为 `0e7430b4-1c9b-4c30-bf66-1121f588a17b`。授权管理员撤销的单表 Grant 请求 ID 为 `d2620d4e-fea6-436a-b98f-19eb302ad901`。以下操作均由同一已登录普通用户经 Console 和 Gateway 完成。

| 页面与操作 | 有 Grant 时 | 撤销同一 Grant 后 |
| --- | --- | --- |
| Manager 预览 | 首屏显示 20 行，返回下一页游标 | 用原游标翻到第二页返回 HTTP 403，无数据行 |
| Develop 选择 DuckDB | 返回全部 41 个预期站点值，执行 `c8e9ce75-1a50-4cad-a0d6-1f8c624ac0c2` | 新执行 `447d6879-e2de-407a-9c41-1cd4d4a327d1` 因 `permission_denied` 失败，无结果行 |
| Develop 选择 Spark | 返回相同的 41 个站点值，执行 `b984036c-7b1d-45ba-9e9f-17208a454898`，独占集群应用 `app-20261203041424-0000` 已完成 | 新执行 `42aa8741-3314-4594-8d0c-9036a228ca69` 因 `permission_denied` 失败，无结果行 |

Develop 两次撤权后的结果接口均返回 HTTP 200，响应中的执行状态为 `failed`，诊断阶段为 `authorization`。浏览器末次核对仍为原用户和原租户。Hosted 汇总为 `result=passed`、`cleanup=passed`、`infra_cleanup=zero_residuals`。同一夹具版本的[独占协议与双引擎门禁](https://github.com/pampa0629/addp/actions/runs/47020141089/job/143967198787)也已通过。

#### Iceberg 追加与仅元数据授权

2026-12-13（北京时间），[MinIO Hosted](https://github.com/pampa0629/addp/actions/runs/48991814643/job/150687906568) 在 `7bd95e81a` 上通过。Meta 深扫 `a1fb468e-3d04-428b-998f-24c2eb1cf66f` 将 `science.observations` 登记为 DataItem `4`，表 UUID 为 `0c35cb5a-41c3-426d-b70a-ad7ae7e23e4f`。System 在同一数据项上向同一普通用户分别签发 `metadata_read` 和 `read`。普通用户通过 Console 和 Gateway 读表，写入由隔离的 Spark 夹具完成。

首屏取得游标后，夹具从 41 行追加至 61 行。Polaris 确认新快照的父快照仍存在。没有重新扫描或发放新的读权，DataItem ID、指纹、扫描时间和表 UUID 均保持不变。各次读取核对全部站点值。

| 读取入口 | 原快照 `3153749585866652595` | 追加后的快照 `4161323951782999224` |
| --- | --- | --- |
| Manager | 追加前首屏 20 行，追加后沿原游标读到 20、1 行，共 41 行 | 新预览依次读到 20、20、20、1 行，共 61 行 |
| Develop DuckDB | 初次查询 41 行 | 新执行 `b7c7b87c-8b71-41dc-80ea-7598e7c78e9f` 返回 61 行 |
| Develop Spark | `app-20261212163644-0000` 返回 41 行 | `app-20261212163716-0001` 返回 61 行 |

仅撤销 `read` 请求 `4a483056-8e02-4c2c-aa93-fa1c436051e7`，核实 `metadata_read` 请求 `fc75bc4e-bcd2-4e63-ac49-08040d88f54c` 仍有效。原用户会话通过资源树和 Meta 详情接口继续看到该表及 `station` 字段。System 读权核验、Manager 原游标翻页及重新预览均返回 403。Develop DuckDB 和 Spark 的结果接口均返回 HTTP 200，执行状态为 `failed`，授权阶段报 `permission_denied`，无结果行。该阶段 Catalog 代理观察到的本表临时凭据请求为 0。

[官方回执](https://github.com/pampa0629/addp/actions/runs/48991814643/artifacts/16626263808) 的 SHA-256 和 ZIP 完整性已核对，`result=passed`、`cleanup=passed`、`infra_cleanup=zero_residuals`。本轮验证 Manager 追加期间的旧游标和 Develop 追加前后的独立执行。未在运行中的 Develop 查询中途追加，也未用该提交验收后续新增的结构展示组件。

#### MinIO 精确表授权与快照复验

2026-12-14（北京时间），[GitHub Hosted 作业](https://github.com/pampa0629/addp/actions/runs/49207836701/job/151380308946) 在 `bba7642dbe14f2a1054b6311d4d37db8f2cc7e2f` 上通过。作业独占 Polaris 和 MinIO 的 `lake-fixture/warehouse`。Meta 扫描 `37764314-9ae0-4bce-be84-a920e4a736d0` 登记 `science.observations` 为 DataItem `4`，System 按表签发精确 Grant，普通用户经 Console 和 Gateway 读取。

| 操作 | 同轮浏览器与服务回执 |
| --- | --- |
| 注册和改绑到已有 Grant 的前缀 | 两次冲突均返回 HTTP 409。改绑未改变原绑定，原表首屏仍返回 20 行。目标 Grant 仍有效，System 核验返回 200，目标文件仍可预览 1 行。 |
| 追加 20 行 | 表 UUID、DataItem ID、指纹、扫描时间和原 Grant 均不变。Manager 原游标分页为 20、20、1 行，新预览为 20、20、20、1 行。Develop 的 DuckDB 和 Spark 各从 41 行增至 61 行，追加后的 Spark 应用为 `app-20261214042716-0001`。 |
| 仅撤销 `read` | 保留 `metadata_read`，目录与 `station` 字段仍可见。System 核验、Manager 原游标翻页和新预览均返回 403。本表临时凭据请求为 0。DuckDB、Spark 新查询的结果接口均返回 HTTP 200，执行失败，诊断为 `authorization/permission_denied`，无结果行。 |
| 固定快照过期 | DuckDB 首次取得快照 `328992472921201208` 的租约。第二次请求时 Catalog 提交过期，后继快照为 `2441033612338801422`。Manager 原游标返回 409、`preview_source_refresh_required`。DuckDB 同一次执行失败，诊断为 `execution/query_failed`，结果为 0 行。 |
| 同名换表并重新扫描 | 表 UUID 从 `2cbe1181-b2cd-4e99-a381-167cce55881a` 变为 `db4ac245-84b3-49ee-99ce-3f607d4fa2a1`。旧表 Grant 尚未撤销时，System 和 Manager 已返回 403，Develop DuckDB 拒绝交付。撤销旧 Grant 并为新表授权后，DuckDB 读到 1 行。 |

[官方工件](https://github.com/pampa0629/addp/actions/runs/49207836701/artifacts/16717600773) ZIP 的 SHA-256 为 `eed6d9744c66d08f240769e6060633e281ba7a50579b0e993f14fe028b186466`，与 GitHub 摘要一致，三份文件 CRC 均通过。`result=passed`、`cleanup=passed`、`infra_cleanup=zero_residuals`。本轮未覆盖命名空间或整引擎授权，也未在同一表 UUID 下改变受保护字段的原生 ID。[字段身份与保护复核](#iceberg-字段身份与保护复核)仍按独立证据记录。

#### MinIO 命名空间与整引擎授权

2026-12-15（北京时间），[Hosted 首轮](https://github.com/pampa0629/addp/actions/runs/49456014305/job/152241108900) 在 `97d33732cc29ad2d16517043c7b6ad3b10cb5665` 上通过。撤销精确表 Grant 后，同一普通用户依次验证下列范围。每次新增表后均由 Meta 扫描，再核对 Polaris 表 UUID 和 System 中的完整分段身份。

| System 授权 | 授权期间 | 撤销或到期后 |
| --- | --- | --- |
| `science` 直属 | 原表和新增的 `science/later` 可读。下级 `science/nested/observations` 和旁支 `outside/observations` 均拒绝 | 撤销后新增表拒读 |
| `science` 递归 | 下级表在 Manager、DuckDB 和 Spark 均读到 1 行，Spark 应用为 `app-20261215040241-0002`。旁支仍拒绝 | 撤销后下级表三个入口均拒绝 |
| 整引擎递归 | `outside/observations` 和新增的 `outside/later` 均可读。底层分片预览返回 404，另有独立授权的相邻文件仍可读 1 行 | 到期后先核实 System 拒绝，再尝试撤销，返回 409、`engine_access_grant_expired`。已有和新增表均拒读 |

共核实 Manager 与 DuckDB 各 12 组、Spark 4 组。各拒绝场景 Manager 返回 403，执行入口报 `permission_denied`，Catalog 临时凭据请求增量均为 0。三次范围失效后 System 均返回 403，元数据核验不可见。[官方工件](https://github.com/pampa0629/addp/actions/runs/49456014305/artifacts/16841328110) SHA-256 为 `e41a1a0359b9ac14cc1710df6f9af2916145f557275dda250405c29fd8131248`，CRC 正确，清理通过且基础设施零残留。首轮嵌套表只有 1 行，原游标撤权仅由精确表授权场景覆盖。

**目录和节点撤权复验**　2026-12-17（北京时间），[Hosted 作业](https://github.com/pampa0629/addp/actions/runs/50084659731/job/154414362583) 在 `e5fd675c54e625dc1ede8b4a5cc7250178fee2fd` 上通过。同一普通用户从 Meta 可见树取得带 DataItem ID 的定位符，经 Console 和 Gateway 打开 Manager。逐级比对页面请求的 `include_children=true`、默认祖先链与逐节点直接子项。可见表、计数和路径一致，旁支未展开后代。

| Grant 范围 | Meta 可见表数 | Manager 定位目标 | 对照的祖先层数 | 失效后原定位请求 |
| --- | --- | --- | --- | --- |
| `science` 直属 | 2 | 新表 `science/later`，DataItem `9` | 2 | 撤销后 404 |
| `science` 递归 | 3 | `science/nested/observations`，DataItem `8` | 3 | 撤销后 404 |
| 整引擎递归 | 5 | 新表 `outside/later`，DataItem `10` | 2 | 自然到期后 404 |

Meta 扫描 `8d79e88d-7722-4d28-a360-4295df279858` 确认嵌套表 UUID 为 `5ddffbb2-9d1c-4661-834d-983c7e46311b`。直属授权下该表拒读。递归 Grant `53546ba0-3954-4217-8b23-c1a6741e9aa1` 生效后，页面保留首屏游标，Manager 接口另行读完 20、1 行。DuckDB 和 Spark 各核对 21 个站点，Spark 应用为 `app-20261217154431-0002`。撤销后在原页面点下一页，确认使用原游标，返回 403、无数据。重新预览返回 403，两引擎新查询均报 `permission_denied`，这些拒绝均未请求临时凭据。

整引擎授权期间，Meta 扫描 `e958b270-e9cd-42a1-acbf-f99942ab50f3` 后新增表可读，底层分片仍返回 404，独立授权的相邻文件仍返回 1 行。到期后已有表和新增表均拒读。[官方工件](https://github.com/pampa0629/addp/actions/runs/50084659731/artifacts/17132234823) SHA-256 为 `7a85ca56266d95d5abce085463941ce055abe3ba2ce8f2a34653abaaded28132`，三份文件 CRC 正确，`result=passed`、`cleanup=passed`、`infra_cleanup=zero_residuals`。临时凭据计数来自 Catalog 代理，未统计底层对象 GET。

#### RustFS 完整部署读取与撤权

**验收通过。** 手工场景 `iceberg-rustfs-table-read` 复用现有 Iceberg 浏览器用例的预览、双引擎查询和撤权断言。[Hosted 48514210938](https://github.com/pampa0629/addp/actions/runs/48514210938/job/149039948547) 固定在 `c4b78a56a7cb1178a12b1ada7bc420c255074df7`，使用独占 Polaris 1.9.1 和 RustFS 1.0.5。管理员在 Console 的 System 页面选择 `IcebergRustFS`，登记 Catalog 并绑定 `lake-fixture/warehouse`，Gateway 返回 HTTP 201。

Meta 扫描 `99a9e8b7-9e05-424c-aae8-5cdd453dda1c` 登记 `science.observations`，DataItem ID 为 `1`，表 UUID 为 `f7a1500c-0639-4ebc-8b0a-9a868ebe4b12`。System 对该 DataItem 签发精确 `read` Grant `d0bbfa24-294d-4217-ab00-33cd8bcfcd4a`。同一普通用户通过 Console 和 Gateway 完成以下操作。

| 页面与操作 | 有 Grant 时 | 撤销同一 Grant 后 |
| --- | --- | --- |
| Manager 预览 | HTTP 200，首屏 20 行，取得下一页游标 | 原游标下一页返回 HTTP 403，无数据 |
| Develop 选择 DuckDB | 读回全部 41 个预期站点值 | 新执行 `7e6e28bc-0874-428d-80a3-91b0a79525ce` 因 `permission_denied` 失败，无结果行 |
| Develop 选择 Spark | 读回相同的 41 行，实际应用 `app-20261210095656-0000` 完成 | 新执行 `92017381-4c11-40f3-b4b5-ce738a83209c` 因 `permission_denied` 失败，无结果行 |

System 撤权后的当前源授权裁决返回 HTTP 403。Develop 的两个 HTTP 200 响应回报执行失败，拒绝发生在授权阶段。作业清理通过，Infra 零残留。已有物理 Grant 的接入和修改已登记绑定见 [RustFS 冲突联验](#rustfs-已有-grant-的接入与改绑冲突)。[原始回执](https://github.com/pampa0629/addp/actions/runs/48514210938/artifacts/16392480260)

#### 同名表重建与旧快照过期联验

Meta 先登记 Iceberg 表，System 对该 UUID 对应的 DataItem 签发精确 `read` Grant。普通用户通过 Console 和 Gateway 打开 Manager 首屏，再在 Develop 用 DuckDB 执行需读取多页的查询。夹具在 Develop 第一次表级凭据读取成功、第二次请求到达时，通过 Catalog 提交真实快照过期。核对 Manager 原游标及 Develop 同一次固定快照执行均拒绝交付数据，同时以当前快照读取做对照。随后以新 UUID 替换同名表并重新扫描，在保留旧 Grant 的情况下验证两处内容入口均被拒绝，再为新表签发独立 Grant 验证恢复读取。

[前六次尝试](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/docs/plan/Iceberg%E6%8E%A5%E5%85%A5%E9%AA%8C%E6%94%B6%E6%B8%85%E5%8D%95.md#L139-L150)均未完成全链路。前两轮缺隔离 Compose 项目名。第三轮 HTTP 200 但执行 failed，公开接口不返回原始错误。随后两次因镜像源不可达未装上 filelock，浏览器未起。切换官方 PyPI 后，旧游标 409，重签时触发 `access_grant_relation_exists`。验证旧 Grant 拒读后须由管理员显式撤销，再签发新 Grant。

**完整联验通过。** [Hosted 47596700856](https://github.com/pampa0629/addp/actions/runs/47596700856/job/145915269319) 固定在 `f77c6fbf502832884bdea9d72d001645ee248ce3`。标准构建成功从官方 PyPI 安装 Spark Runtime 所需的 Python 包。普通用户经 Console 和 Gateway 读取本次独占的 Polaris、MinIO warehouse 内的表。

- **旧快照过期。** Meta 扫描 `9ec3ee92-e2b3-418d-91dd-1750f7bd8d03` 后，Develop 以普通用户运行 DuckDB 查询。首次表级读取返回 HTTP 200，固定快照 `9051349529421191477`。第二次表级请求到达时，Catalog 切换到快照 `1476985919869318238` 并确认旧快照已过期。Manager 用原游标请求下一页返回 HTTP 409、`preview_source_refresh_required`，无数据，同一用户重新读当前快照首屏返回 HTTP 200。Develop 同一次执行 `4cd6164b-b72a-416e-b81d-ce7c066faf81` 返回 `failed`、`execution/query_failed`，零结果行。
- **同名表更换 UUID。** Meta 重扫 `ce43b593-b425-407d-9df3-6ccadeea625e` 在原表名下识别 UUID `61512350-16d9-4608-97ad-a9884aec5afc`，旧 UUID 为 `cece401b-c1f8-4a76-9c15-b413c3036625`。旧 Grant `cfe1d142-4751-4e28-a59d-6bc891676a74` 保留时，System 当前读权和 Manager 预览均返回 HTTP 403，Develop 新执行因 `permission_denied` 失败。管理员显式撤销旧 Grant 后仍拒读。签发新 Grant `f6c25c4b-fa25-46c0-9883-72b3271bbd8a` 后，Manager 与 Develop 各读到新表唯一的 `new-table-only` 对照行。

同轮 GeoParquet、MinIO Parquet 追加分片与原 Iceberg 双引擎撤权回归通过。退出回执为 `result=passed`、`cleanup=passed`、`infra_cleanup=zero_residuals`。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47596700856/artifacts/15966663106)

#### RustFS 同名表重建与旧快照过期

**完整联验通过。** [Hosted 48702865084](https://github.com/pampa0629/addp/actions/runs/48702865084/job/149706566817) 固定在 `57a798c0e1f03975b3e1e6f9122e12609748ffab`，使用独占 Polaris 和 RustFS warehouse。Meta 扫描登记 `science.observations`，System 按该 DataItem 签发精确 `read` Grant。普通用户经 Console 和 Gateway 操作 Manager 与 Develop。

- **旧快照过期。** Meta 扫描 `6dcc2ffb-7722-4a65-a55e-f6f54de5e8ec` 后，Develop 的 DuckDB 执行首次取得表级凭据并固定快照 `2875927713401569446`。第二次请求到达时，Catalog 提交旧快照过期，当前快照为 `7422923477236737124`。Manager 使用原游标请求下一页返回 HTTP 409、`preview_source_refresh_required`，无数据。同一用户刷新当前快照首屏返回 HTTP 200。Develop 同一次执行 `08e9c974-c905-4317-99d1-620348a1cb53` 返回 `failed`、`execution/query_failed`，零结果行。
- **同名表更换 UUID。** Meta 重扫 `3ba672f3-4440-4254-9153-ac7bc105598d`，将原表名下的 UUID 从 `80470c91-8a40-4c9a-a75a-6f22dede7196` 更新为 `c5138a5a-46c1-4acc-b665-aeab795c2b82`。旧 Grant `2a3e9f0f-8b7f-4c39-885f-71ce204d8a54` 仍有效时，System 当前读权和 Manager 预览均返回 HTTP 403，Develop 的新执行 `fc2dccfe-2945-4146-aff9-f341617501ed` 因 `permission_denied` 失败，无结果行。管理员显式撤销旧 Grant 后，System 继续返回 HTTP 403。新 Grant `def02c2e-7dd5-48c9-b477-68b928756a15` 签发后，Manager 和 Develop 各读到新表唯一的 `new-table-only` 对照行。

同轮 RustFS 注册与改绑冲突断言通过。DuckDB 和 Spark 在撤权前各读回 41 行，撤权后两者的新查询以及 Manager 原游标请求均被拒绝。快照过期与同名表重建使用 DuckDB。浏览器用例 1 项通过，退出回执为 `result=passed`、`cleanup=passed`、`infra_cleanup=zero_residuals`。官方 ZIP 的 SHA-256 和 CRC 已核对。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/48702865084/artifacts/16485392255)

## 物理分片与逻辑表授权

### Delta Lake 与 Hudi 误识别调查（本机，修复前）

**适用限制**　ADDP 当前支持普通 Parquet 数据集和通过 REST Catalog 接入的 Iceberg v2 表。Delta Lake 和 Hudi 目录的 Parquet 文件可能包含已被替换的旧版本。请将此类表与普通文件扫描范围分开，勿将其物理目录或分片作为当前表授权和消费。

2026-12-12 在 `9e4b00515` 分别用 `deltalake 1.7.0` 和 Spark 3.5.0 + Hudi 1.0.2（Copy-on-Write）写入 ID 1、2、3，其中 1 和 2 在同一天、3 在另一天。按 `dt` 做 Hive 风格分区，另建平铺 Delta 表。各表提交删除 ID 2，保留历史文件。用各自原生读取器复读，三张表当前记录均为 `[1, 3]`。参见 [Delta Lake 删除语义](https://delta.io/blog/2022-12-07-delete-rows-from-delta-lake-table/) 和 [Hudi 表类型](https://hudi.apache.org/docs/1.0.2/table_types/)。

初测使用模拟对象清单。下表记录隔离 MinIO 复测结果。上传完整表目录（排除本地 Hadoop 的 `.crc` 文件），用临时 Go 测试调用 Meta 的 `ObjectStorageCatalogRuntime.ScanPaths` 整桶基础扫描，元数据写入内存 SQLite。将实际登记属性交给 Manager 的整表和单文件预览 Provider，核对 Common 读取结果，按 ID 排序。未经过 System 授权、Gateway 或浏览器，不能据此认定用户越权。

| 样本 | Meta 登记的 Parquet 数据项 | 预览读取结果 |
| --- | --- | --- |
| Delta 分区表 | 1 个 `whole` | `[1, 1, 2, 3]` |
| Delta 平铺表 | 1 个 `whole` | `[1, 1, 2, 3, 3]` |
| Hudi 分区表 | 3 个 `single` | 各文件分别读出 `[1, 2]`、`[1]`、`[3]` |
| 普通分区 Parquet 对照，只含当前数据 | 1 个 `whole` | `[1, 3]` |

逐个表根深扫时，平铺 Delta 表仍被当作普通整表。分区 Delta 表描述失败（`content not found`），Hudi 有两个空的提交请求文件读取范围出错。这两次扫描均返回失败，但库中各留有 3 个单文件 Parquet 数据项。单扫包含旧文件的 Delta 分区时，基础和深度扫描都登记了两个单文件。普通 Parquet 对照在两种扫描深度下都只登记一项。

**原因及建议**　Meta 按分区和文件名组合候选。Common 初次识别会检查 `IncompleteSubtree`，Meta 的 `resolveTableFileDataItem` 再次识别时未传递该约束。普通 Parquet 读取器不解释 Delta 事务日志或 Hudi 时间线。仅过滤日志文件无法区分有效分片。建议在判定普通 Parquet 前核实表根归属，整桶、局部扫描和刷新采用一致规则。对已登记、已授权的冲突项先报告管理员处理。本轮调查未更改运行行为。后续已按下方规则隔离表根并保留存量项，实际 Grant 仍由管理员核查。

#### Delta Lake 与 Hudi 表根隔离复验（本机）

2026-12-13，复用本机删除 ID 2 后保留历史文件的 Delta 分区表、Delta 平铺表、Hudi Copy-on-Write 分区表。向独占 MinIO 分别上传 5、4、12 个对象。临时 Go 测试调用 Meta 扫描和刷新运行时，以 SQLite 保存扫描结果，将实际登记属性交给 Manager 的预览 Provider。原样本和已有服务未改动，测试容器已清理。

| 范围 | 实测结果 |
| --- | --- |
| 整桶及三个表根逐个扫描 | basic、deep 均未登记三张表的文件或整表。整桶只登记两个普通 Parquet 对照数据集，各一个 `whole`。 |
| 单独扫描 Delta 的 `dt=2026-12-01` | 两种深度均因上级表根归属被拒绝，新增数据项为 0。 |
| 普通 Parquet 与移除事务标记的物理文件对照 | Manager 分别读出 `[1, 3]` 与 `[1, 1, 2, 3]`。缺少标记的副本无法还原删除语义，不能当作当前湖表使用。 |
| 先登记并深刷普通单文件，再在父目录加入 `_delta_log/` | 精确叶子、引用组、已知项刷新和整桶扫描在 basic、deep 均报告冲突。原项 ID 为 1，指纹前缀 `2a003a3d3c74` 保持不变，未生成索引删除操作，相邻目录仍登记。无扩展名的同内容文件在深扫识别为 Parquet 后也未登记。 |

确定性测试另覆盖文件系统、空分区、原整表内新增事务目录、受限目标、标记核实失败、相近名称与跨租户／引擎隔离。标准入口为 `make test-module MODULE=common GO_ONLY=1` 和 `make test-module MODULE=meta GO_ONLY=1`。局部扫描只核实同一来源各级祖先下两个保留目录，FTP 的 MLST 550 无法区分缺失与拒绝访问，此时须改用完整清单扫描。

**管理员处置**　Meta 报告既有 DataItem 冲突。管理员须在 System 核对相应 Grant，显式处理授权后再处置旧项。扫描不会代为撤权，也未证明旧项不能继续读取。本次没有创建实际 System Grant，未经过 Gateway、Console 或 Hosted，没有验证原生 Delta Lake 或 Hudi 表读取。

### Parquet 扫描联验

沿用手工 Hosted 场景 `iceberg-table-read`。同一专用 MinIO 桶内的样本包括两个同结构的独立文件、跨两个 Hive 分区的两个数据集分片，以及写入原生 Iceberg 表生成的真实数据分片。先确认物理对象存在，再通过 Gateway 发起 MinIO 整桶 deep 扫描。由同租户授权管理员读取两个引擎的完整 DataItem 清单，核对独立文件、整个分区根和 Iceberg 逻辑表的身份。合计应为 MinIO 三个 DataItem、Iceberg Catalog 一个 DataItem。

[Hosted 47057625743](https://github.com/pampa0629/addp/actions/runs/47057625743/job/144084888198) 在提交 `8bde024a8` 上通过。MinIO 对象清单确认桶 `lake-fixture` 中有 5 个实际 Parquet 对象。Meta 经 Gateway 完成 MinIO 整桶 deep 扫描 `7753c542-3b48-4b40-bd33-2cee752c8de0` 和 Iceberg Catalog 扫描 `0328ee44-7e03-48f3-9e05-dfaa1b612a4b`。管理员通过 System 的引擎 DataItem 完整清单和逐项授权事实核对了以下结果。

| 物理对象 | 实测登记 |
| --- | --- |
| `warehouse-neighbor/customers.parquet`、`warehouse-neighbor/sales.parquet` | 同目录、同结构的两个文件各自登记为 `single` Parquet DataItem，指纹不同 |
| `parquet-dataset/day=2026-12-01/part-000.parquet`、`parquet-dataset/day=2026-12-02/part-001.parquet` | 只登记一个 `whole` Parquet DataItem，表根为 `lake-fixture/parquet-dataset`，两个分片无独立登记 |
| `warehouse/science/observations/data/` 内 Iceberg 写入的 1 个 Parquet 文件 | MinIO 引擎无 warehouse 下的 DataItem。Iceberg Catalog 只登记原生表 `science/observations`，表 UUID 为 `bd7c8205-99fa-42fb-93bd-28e8d922261f` |

MinIO 引擎的完整清单共 3 项，Iceberg Catalog 共 1 项。完整 Hosted 场景和清理均通过，Infra 零残留。[原始回执](https://github.com/pampa0629/addp/actions/runs/47057625743/artifacts/15698247347)

#### 多分片 Parquet 数据集授权联验

沿用同一 MinIO 扫描夹具。两个 Hive 分区分片各写入 12 行且样本值可区分，整表登记为一个 `whole` DataItem。System 使用当前 Meta 整表读边界签发该项的精确 `read` Grant。普通用户经 Console 和 Gateway 打开 Manager 的同一 DataItem，首屏应读到两个分片的样本，下一页读到剩余行。返回首屏后，授权管理员撤销该 Grant。普通用户从原页面再次发出同一下一页请求，必须被拒绝且响应不含数据行。

[首轮 Hosted 47477152340](https://github.com/pampa0629/addp/actions/runs/47477152340/job/145539239744) 验证提交 `76a61040e`。已完成样本写入，随后 Spark Workflow 镜像构建下载依赖时收到 HTTP 429。此轮未执行浏览器内的扫描、签发及分页断言。退出回执为 `result=failed`、`cleanup=passed`、`infra_cleanup=zero_residuals`。[清理回执](https://github.com/pampa0629/addp/actions/runs/47477152340/artifacts/15915710894)

[复跑 Hosted 47479839737](https://github.com/pampa0629/addp/actions/runs/47479839737/job/145547931367) 验证同一提交 `76a61040e`。MinIO 深扫 `acc3aab6-3508-4408-9cef-b43ec40e8981` 确认两个分片仅登记为 `lake-fixture/parquet-dataset` 这一个 `whole` DataItem。System 返回该项独立的整表读边界，摘要为 `6ca249f95d7f28ef6e26aec5769114cee7daa5a826450c09e1162aed20e1f2a5`；管理员按该边界提交精确 `read` Grant，收到 HTTP 400，停在签发步骤。跨分片预览、下一页和撤权后的拒绝均未执行。同轮 GeoParquet 仅元数据和 Iceberg 撤权回归通过。退出回执为 `result=failed`、`cleanup=passed`、`infra_cleanup=zero_residuals`。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47479839737/artifacts/15915719613)

首个业务回执对应的旧版 System 会在独立 `read` 授权入口拒绝整表根的 `prefix` 类型。修复后由 System 核对 Meta 整表读摘要并按该项签发，Manager 在读取及交付每页前重核原用户的当前授权。[整表授权契约](../spec/addp授权上下文规范.md#557-dataitem-授权的统一目标契约)

**修复后完整联验通过。** [Hosted 47488517967](https://github.com/pampa0629/addp/actions/runs/47488517967/job/145575655985) 验证提交 `915d78b4c`。MinIO 深扫 `bb5da0cb-a601-429e-bcae-31a8f356a997` 将两个 Hive 分区分片登记成一个 DataItem `5`。System 按该项的整表读摘要返回 HTTP 201，签发精确 `read` Grant `4fd20cc8-1bb9-4e04-aa02-249316746291`。

普通用户经 Console 和 Gateway 在 Manager 打开同一项，首屏 HTTP 200，两个分片分别贡献 12 行和 8 行。第二页 HTTP 200，返回第二分片剩余 4 行。浏览器核对两页合计 24 条不同样本及分区值。返回首屏后，管理员撤销该精确 Grant，System 当前读取裁决返回 HTTP 403。原页面重发相同第二页请求也返回 HTTP 403，响应没有数据行。同轮 GeoParquet 仅元数据和 Iceberg 撤权回归通过。退出回执为 `result=passed`、`cleanup=passed`、`infra_cleanup=zero_residuals`。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47488517967/artifacts/15920851333)

#### 整表 Parquet 新增分片联验

同一数据集先以两个分片建立可读和分页基线。原 Grant 有效时，在根内第三个 Hive 分区上传同结构的 Parquet 分片。不重新扫描或签发数据集 Grant，从既有 Console 会话翻到新增页，核对 Meta DataItem ID、指纹及原 Grant，首二页加新页合计为 44 条独立样本。相邻文件使用与数据集根相似的名称并单独登记，在仅有数据集 Grant 时内容不可读，显式签发该文件的独立 Grant 后才可读取。

**实测通过。** [Hosted 47497758647](https://github.com/pampa0629/addp/actions/runs/47497758647/job/145604635483) 验证提交 `8bf6d088c`。MinIO 深扫 `ac16a354-26d1-44af-b9a8-f725c818953d` 登记 DataItem `5`。上传第三个分片 `day=2026-12-03/part-002.parquet` 后，DataItem ID、指纹、扫描时间和唯一的精确 Grant `6f52f81d-ccd1-414a-b1f6-1c83a5957f24` 均保持一致，System 当前读权仍返回 HTTP 200。

普通用户在同一 Console 会话里读到三页共 44 条独立样本，新分片在第二页贡献 16 行、第三页贡献 4 行。相邻独立文件 `lake-fixture/parquet-dataset-neighbor.parquet` 在签发自身 Grant 前返回 HTTP 404，获得独立 Grant `01dc3655-e742-4782-b791-f7ea119d7b5f` 后返回 HTTP 200。数据集 Grant 撤销后再请求第二页返回 HTTP 403，无数据行。GeoParquet 与 Iceberg 既有撤权回归通过。退出回执为 `result=passed`、`cleanup=passed`、`infra_cleanup=zero_residuals`。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47497758647/artifacts/15925086418)

#### 已有底层 Grant 的 Warehouse 接入

沿用手工 Hosted 场景。绑定前先扫描实际 Iceberg 分片及相邻的普通 Parquet，将分片作为物理 DataItem 授权给普通用户并实读。管理员从 Console 的 System 页面按名称选中 MinIO 后发起注册。验收要求界面给出冲突对象路径，失败请求没有创建 Catalog，原用户仍可按原 Grant 读取。管理员显式撤销物理 Grant 后，核对 System 拒绝原授权，并单独观测绑定前 Manager 的实际预览结果。随后用同一配置完成注册和扫描，核对旧分片地址、完整登记清单、相邻 Parquet 指纹及新表授权下的实际读取。

[Hosted 47154775135](https://github.com/pampa0629/addp/actions/runs/47154775135/job/144425706962) 在提交 `ccb1c880e` 上通过完整接入场景。原分片扫描执行为 `ce73daa2-e589-45e0-b0d5-65819e1c6216`，原 Grant 为 `9bf1b9c9-cfa0-4d22-8040-8011b54e4fac`。普通用户在尝试接入前、System 返回冲突后各读回同样的 41 行。管理员在 System 页面按名称选择 `IcebergMinIO`，表单提交的 ID 与该实例一致。首次提交返回 HTTP 409，页面给出冲突分片路径，System 没有登记 Catalog。

**原始失败证据。** 管理员显式撤销原 Grant 后，System 对该分片的精确读取授权检查返回 HTTP 403，但此时 warehouse 尚未绑定，Manager 普通 MinIO 单分片预览仍返回 HTTP 200 和 41 行。只读代码核对显示该类预览目前走通用文件读取路径。当前证据限于这个普通 MinIO Parquet 单分片和 Manager 预览。

撤销后使用同一表单重提，System 返回 HTTP 201。Meta 完成 MinIO 整桶重扫 `06ecb835-ced9-4f87-889e-338485166920` 和 Catalog 扫描 `ec75d1ea-533e-44a0-a347-7ebc547f3eaa`。旧分片退出有效 DataItem 清单，原预览地址返回 HTTP 404，无数据行。邻接前缀的两个 Parquet DataItem 指纹保持一致。Catalog 只登记了 `science.observations`，表 UUID 为 `62b27f1a-2ec0-4ff2-9a35-b641b5e07149`。

独立签发逻辑表 Grant 后，普通用户在 Manager 预览 20 行，DuckDB 和 Spark 分别读回全部 41 行。撤销逻辑表 Grant 后，下一页和两次新查询均被拒绝。专用资源清理通过，Infra 零残留。[原始回执](https://github.com/pampa0629/addp/actions/runs/47154775135/artifacts/15757536487)

#### MinIO 单分片撤权复验

[Hosted 47236348371](https://github.com/pampa0629/addp/actions/runs/47236348371/job/144716411511) 在提交 `03919b9cb` 上通过。Meta 扫描执行 `5f346b57-a034-4823-966c-a353c9048a90` 登记原分片。普通用户在签发 Grant 前请求 Manager 预览返回 HTTP 404，有 Grant 时读取 41 行，首次注册冲突后仍读取 41 行。管理员撤销原 Grant `04b115b0-3b83-47ea-884a-9b7478571034` 后，System 当前源授权检查返回 HTTP 403。此时 Warehouse 尚未绑定，Manager 原分片预览立即返回 HTTP 404，无数据行。相邻的 `warehouse-neighbor/sales.parquet` 持有独立 Grant `661ae555-5df8-4593-afaa-36dcdc611b51`，在原分片撤权后和接入重扫后均读回预期的 1 行。

再次注册返回 HTTP 201，重扫后原分片地址仍无内容。新签发逻辑表 Grant 后，Manager 预览首屏 20 行，DuckDB 和 Spark 均读回 41 行，逻辑表撤权后的下一页和两次新查询被拒绝。Hosted 清理通过，Infra 零残留。覆盖入口为 Manager 的单文件 Parquet 预览。[原始回执](https://github.com/pampa0629/addp/actions/runs/47236348371/artifacts/15791740673)

[前置失败](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/docs/plan/Iceberg%E6%8E%A5%E5%85%A5%E9%AA%8C%E6%94%B6%E6%B8%85%E5%8D%95.md#L221-L226)分别止于管理员浏览器超时、System 前端未启动、存储引擎下拉框定位超时。已读回 41 行不证明注册冲突或重试成功。

#### 编辑已注册 Catalog 时的 Grant 冲突

**验收通过。** [Hosted 48504461908](https://github.com/pampa0629/addp/actions/runs/48504461908/job/149006692043) 固定在 `69a38b8938d42f97abf72b5f9cd39e5d045be258`。管理员从 Console 的 System 页面编辑已注册的 `IcebergLake`，保持同一 MinIO 引擎和 `lake-fixture` 桶，将前缀由 `warehouse` 改为 `warehouse-neighbor`。Gateway 上的保存请求返回 HTTP 409，页面提示冲突对象 `lake-fixture/warehouse-neighbor/sales.parquet`，编辑对话框保持打开。随后读取登记详情，确认 Catalog ID、版本、存储引擎、桶和原前缀均未变。

- **原 Iceberg 表。** 普通用户继续按此前签发的逻辑表 Grant 读取 `science.observations`。Manager 首屏返回 HTTP 200 和 20 行，Develop 的 DuckDB 和 Spark 各读回 41 行。
- **目标前缀。** 原 Parquet 精确 `read` Grant `eb570eab-1106-436f-ba50-62b9a6f54e8f` 保持有效，System 当前源授权检查返回 HTTP 200。普通用户在 Manager 读回相同的 1 行 `sample-sales`。

作业回执为 `result=passed`、`cleanup=passed`、`infra_cleanup=zero_residuals`。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/48504461908/artifacts/16383419398)

#### RustFS 已有 Grant 的接入与改绑冲突

[首轮 Hosted 48560004193](https://github.com/pampa0629/addp/actions/runs/48560004193/job/149199484630) 固定在 `5e93e8564`，Polaris 登记和只读身份准备完成。Spark 样本准备报 `ForbiddenException`，浏览器未提交注册或改绑请求。清理通过，Infra 零残留。[首轮回执](https://github.com/pampa0629/addp/actions/runs/48560004193/artifacts/16412953468)

**复验通过。** [Hosted 48562320963](https://github.com/pampa0629/addp/actions/runs/48562320963/job/149207752034) 固定在 `51a30a37cc48bfbddd119c782d7f156060584aad`，从真实 RustFS 对象清单定位 Iceberg 数据分片和独立的 `warehouse-neighbor/sales.parquet`。管理员在 Console 的 System 页面选择 `IcebergRustFS`，使用同一租户和存储引擎验证以下流程。

- **接入冲突。** Meta 扫描 `aacf83e7-5621-4736-8ba6-c0f544637dfe` 登记底层分片。该项的原 `read` Grant 为 `b57b5b5d-3de1-4103-9b0c-f54dd1ec58f8`。首次注册返回 HTTP 409，页面提示准确分片路径，Catalog 未登记。System 对同一原 Grant 裁决返回 HTTP 200，普通用户的 Manager 预览仍读回 41 行。
- **管理员处理后接入。** 管理员显式撤销分片 Grant，System 当前读权返回 HTTP 403，Manager 原地址返回 HTTP 404。重提原注册返回 HTTP 201。RustFS 重扫 `852f0faa-e988-44e9-8602-b87b20583aa7` 后旧分片退出普通 DataItem 清单，相邻独立 Parquet 的指纹保持不变，仍可读 1 行。
- **改绑冲突。** 已登记的 Catalog 从 `warehouse` 尝试改绑到 `warehouse-neighbor`，System 返回 HTTP 409，页面提示 `lake-fixture/warehouse-neighbor/sales.parquet`。Catalog ID、版本、存储引擎、桶和原前缀读回一致。目标文件的原 Grant `ad3118f0-4e87-4a63-89f8-c722006e58e2` 未撤销，System 当前读权返回 HTTP 200，Manager 仍读回 1 行。原绑定的 Iceberg 表在 Manager 首屏读回 20 行，Develop 的 DuckDB 和 Spark 各读回 41 行。

同轮撤销逻辑表 Grant 后，Manager 原游标返回 HTTP 403，Develop 两条新查询均以 `permission_denied` 失败。作业汇总为 `result=passed`、`cleanup=passed`、`infra_cleanup=zero_residuals`。[复验原件](https://github.com/pampa0629/addp/actions/runs/48562320963/artifacts/16416032730)

## 空间内容出口与撤权

### GeoParquet 快显及下载的资源票据撤权联验

在同一独占环境扫描单个 MinIO GeoParquet DataItem。普通用户取得该项的精确读取 Grant 后，用浏览器登录得到的 Manager HttpOnly 票据请求 FlatGeobuf 快显和原件下载，分别核对两个实际坐标点及原件 SHA-256。管理员撤销该项 Grant 后，先核对 System 当前裁决，再用同一张仍可读取相邻已授权文件的票据分别重试。验收要求两条内容出口均拒绝已撤权目标。

[前两轮](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/docs/plan/Iceberg%E6%8E%A5%E5%85%A5%E9%AA%8C%E6%94%B6%E6%B8%85%E5%8D%95.md#L252-L255)均清理通过、Infra 零残留。首轮缺可用 CRS。改用显式 EPSG:4326 后下载摘要通过，相邻对照缺 Meta `item_id` 返回 400，未到撤权。

**撤权验收失败。** [第三轮 Hosted 47269431293](https://github.com/pampa0629/addp/actions/runs/47269431293/job/144828135326) 在提交 `eea8ee9ac` 上完成全流程。Meta 深扫 `217ede81-ff03-4693-8295-056b9c08b968` 登记 `lake-fixture/geo/points.parquet`，DataItem ID 为 `6`。管理员撤销精确 Grant `3b00d59a-6b70-4d22-bc8a-ed88a8ef51bb` 后，System 当前源授权检查为 HTTP 403。普通用户继续用同一张未替换的 Manager 资源票据，得到以下结果。

| Manager 内容出口 | Grant 有效时 | Grant 撤销后 |
| --- | --- | --- |
| FlatGeobuf 直接快显 | HTTP 200，两个预期坐标点 | HTTP 200，仍为相同两个点 |
| GeoParquet 原件下载 | HTTP 200，2514 字节，SHA-256 与样本一致 | HTTP 200，2514 字节，SHA-256 相同 |
| 独立授权的相邻 `sales.parquet` 下载 | HTTP 200 | HTTP 200，字节摘要相同 |

本轮证实两条原生内容出口均未反映该 DataItem 的撤权。Iceberg 逻辑表的 Manager 下一页仍返回 HTTP 403，DuckDB 和 Spark 撤权后的新查询仍被拒绝。专用资源清理通过，Infra 零残留。后续需明确 Manager 原生内容请求到 System 的精确项复核方式，再以同一用例复验。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47269431293/artifacts/15812489375)

**修复后复验通过。** [Hosted 47280894236](https://github.com/pampa0629/addp/actions/runs/47280894236/job/144865960495) 验证提交 `73de8cc42`。Meta 深扫 `d25b1ea4-a433-4e5b-abab-06c245a73f67` 登记同一个测试路径上的 DataItem `6`。有 Grant 时，普通用户的原票据在 Manager 快显读回两个预期坐标点，下载原件读回 2514 字节且 SHA-256 一致。管理员撤销 Grant `9216268e-144e-4b4a-90a2-9eec0dcc9b1c` 后，System 当前源授权、同票据的 FlatGeobuf 快显及原件下载均为 HTTP 403，两条出口都未返回目标内容。仍有独立 Grant 的相邻 `sales.parquet` 用同一票据继续返回 HTTP 200，摘要保持一致。

同轮复核了两个独立 Parquet、一个分片数据集、一个 GeoParquet 的四个逻辑登记项，以及 Iceberg Catalog 的唯一逻辑表。Iceberg 分片未重复登记，逻辑表的下一页及 DuckDB、Spark 新查询在撤权后仍然被拒绝。Hosted 返回 `result=passed`、`cleanup=passed`、`infra_cleanup=zero_residuals`。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47280894236/artifacts/15816547512)

#### GeoParquet 对象流及 Range 撤权联验

沿用同一 GeoParquet DataItem 和浏览器票据。先核对 Manager 对象流返回的完整原件摘要，再以一个有界 `Range` 核对 HTTP 206、`Content-Range` 及对应字节摘要。撤销同一 DataItem 的精确 Grant 后，System 当前源授权应拒绝，原票据的整段及 Range 请求也应拒绝。相邻仍有独立 Grant 的普通 Parquet 应继续返回正确的部分字节，同轮回归既有快显与原件下载。

**对象流撤权验收失败。** [Hosted 47288861593](https://github.com/pampa0629/addp/actions/runs/47288861593/job/144892109241) 验证提交 `f33bfcabf`。Meta 深扫 `bef0a9ea-f04d-42ef-afdc-b9c2e0c31237` 登记 `lake-fixture/geo/points.parquet`，DataItem ID 为 `6`。管理员撤销精确 Grant `d253bcd5-1d2c-49b3-ae1a-51fab335fb1c` 后，System 对同项的当前源授权返回 HTTP 403。普通用户用同一张 Manager 浏览器票据得到下列结果。

| 内容出口 | Grant 有效时 | Grant 撤销后 |
| --- | --- | --- |
| GeoParquet 对象流整文件 | HTTP 200，2514 字节，SHA-256 与独立样本一致 | HTTP 200，仍返回 2514 字节，摘要相同 |
| GeoParquet 对象流 Range | HTTP 206，64 字节，实际响应范围与摘要均匹配 | HTTP 206，仍返回同样的 64 字节 |
| 相邻 Parquet 的 Range，持有独立 Grant | HTTP 206，读回 4 个预期字节 | HTTP 206，仍读回相同字节 |
| 同一 GeoParquet 的 FlatGeobuf 快显及原件下载 | 两条出口均为 HTTP 200，内容校验通过 | 两条出口均为 HTTP 403 |

Iceberg 表撤权后的下一页及 DuckDB、Spark 新查询也通过拒绝断言。对象流撤权断言使本轮 Hosted 失败，专用资源清理通过，Infra 零残留。待对象流接入同一 DataItem 的现行源授权复核后，复用此用例重验。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47288861593/artifacts/15820239807)

**对象流修复后复验通过。** [Hosted 47299210468](https://github.com/pampa0629/addp/actions/runs/47299210468/job/144926244817) 验证提交 `1415bbd14`。Meta 深扫 `be6be1f0-ce43-49a3-b216-620921c400dd` 登记 DataItem `6`。撤权前，同一张浏览器资源票据读回完整对象 2514 字节和 Range 片段 64 字节，SHA-256 分别与独立样本一致。

撤销精确 Grant `57cb19c5-c5ce-4600-ac0e-2ad5c4e1e763` 后，System 对该项返回 HTTP 403。同一张票据的目标整文件与 Range 请求均返回 HTTP 403，无目标字节。相邻独立授权对象继续返回 HTTP 206，`Content-Range` 和预期字节保持一致。快显、原件下载、Iceberg 表下一页及 DuckDB、Spark 新查询的撤权断言均通过。路径型资源入口共用对象流读取实现，另有 Manager 后端定向测试。本次 Hosted 返回 `result=passed`、`cleanup=passed`、`infra_cleanup=zero_residuals`。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47299210468/artifacts/15825479850)

#### GeoJSON 快显撤权联验

普通用户使用同一张 Manager 浏览器资源票据读取同一 GeoParquet DataItem 的 GeoJSON 快显，核对 `FeatureCollection` 的指纹、两个要素 ID 和坐标。精确 Grant 撤销后先核对 System 当前裁决，再用原票据请求相同目标。验收要求拒绝响应且不交付 `features`，相邻独立授权对象继续可读，同轮回归已经接入复核的内容出口。

[首轮 Hosted 47309555264](https://github.com/pampa0629/addp/actions/runs/47309555264/job/144961119984) 验证 `bae5e5650`，终止于 DuckDB 后端构建的 Go 依赖解析，尚未执行浏览器断言。以相同源码、Go 1.24.7 和 Linux x86-64 目标复现只读依赖解析失败。该版本的共享执行库直接引入 MySQL 建连包。后续 `518f7c98f` 改用通用数据库能力接口，包含该提交的主线通过相同依赖检查。首轮专用资源清理通过，Infra 零残留。[清理回执](https://github.com/pampa0629/addp/actions/runs/47309555264/artifacts/15831502896)

**GeoJSON 快显撤权验收失败。** [Hosted 47317433761](https://github.com/pampa0629/addp/actions/runs/47317433761/job/144987968600) 验证提交 `995bfe2c1`。Meta 深扫 `110fb92b-f632-4eb3-b9c4-adcdc44427ac` 登记 DataItem `6`。有 Grant 时返回 HTTP 200 及两个预期点，响应指纹与同一 Meta DataItem 一致。管理员撤销精确 Grant `d1e3f403-b456-4a1e-aa7c-256ef5c8ad52` 后，System 当前源授权返回 HTTP 403。同一张票据请求同一项的 GeoJSON 仍返回 HTTP 200，相同指纹、两个要素 ID 和坐标均通过样本比对。

同轮 FlatGeobuf 快显、原件下载、整文件流及 Range 请求在撤权后均返回 HTTP 403。相邻文件持有独立 Grant，同票据请求其 Range 仍返回 HTTP 206 和预期的 4 个字节。Iceberg 下一页及 DuckDB、Spark 新查询的撤权断言通过。GeoJSON 断言使本轮 Hosted 失败，专用资源清理通过，Infra 零残留。后续让 GeoJSON 复用同一精确项内容复核后，再用原票据重验。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47317433761/artifacts/15837790927)

**GeoJSON 快显修复后复验通过。** [Hosted 47345288084](https://github.com/pampa0629/addp/actions/runs/47345288084/job/145083259043) 验证提交 `1b02aa9b5`。Meta 深扫 `fa2adea3-6718-409b-b467-948b1d0f3254` 登记单文件 GeoParquet DataItem `6`。有 Grant 时，普通用户经 Console 和 Gateway 使用 Manager 资源票据取得 HTTP 200，回执核对该项指纹、两个要素 ID 及坐标。管理员撤销该项的精确 Grant `f5a4b6df-09d3-4891-ba1b-f71507aaa4e8` 后，System 对该项的当前读取裁决返回 HTTP 403，同票据的 GeoJSON 请求也返回 HTTP 403，响应不含 `features`。

同轮实测中，FlatGeobuf、原件下载、整文件流及 Range 请求撤权后均返回 HTTP 403。相邻的独立授权文件仍返回 HTTP 206 和预期的 4 个字节。Iceberg 首屏 20 行，撤权后下一页返回 HTTP 403，Develop 新提交的 DuckDB 和 Spark 查询均以 `permission_denied` 结束。MinIO 扫描确认三个独立 Parquet 文件各自登记，同一数据集的分片合为一个 DataItem，warehouse 底层 Parquet 未重复登记。Iceberg 扫描 `5470ba97-948a-4c21-9675-80dfb4a20206` 登记一个表 DataItem。Hosted 记录 `result=passed`、`cleanup=passed`、`infra_cleanup=zero_residuals`。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47345288084/artifacts/15848702748)

#### GeoParquet 仅元数据授权联验

对 Meta 深扫登记的同一个单文件 GeoParquet DataItem 分别签发 `metadata_read` 和 `read`。普通用户先读取样本，然后管理员仅撤销 `read`。浏览器用原票据重发 GeoJSON、FlatGeobuf、原件下载、整文件流和 Range 请求，全部应拒绝且不交付要素或文件内容。经 Console 重新打开同一项，Meta 目录祖先链和字段结构仍应可见，Manager 应展示仅元数据状态和安全属性，快显 capability 不提供内容动作。相邻独立授权文件继续可读。

**实测通过。** [Hosted 47361702483](https://github.com/pampa0629/addp/actions/runs/47361702483/job/145140707727) 验证分支提交 `98de71630`。Meta 深扫 `0da4fd77-e767-49ef-bce8-b0d1328ab4f1` 登记 DataItem `6`。System 授权历史确认该项保留 `metadata_read` Grant `2f041b42-920d-4b43-b833-7a0c6e94d98f`，仅撤销 `read` Grant `4d4da19a-5e1a-4a8f-b564-a38e49909f0f`。原用户当前读取裁决返回 HTTP 403。

撤权后，Meta 目录祖先链和详情均返回 HTTP 200，目录仍识别同一 DataItem，详情保留 `feature_id (bigint)` 和 `shape (geometry)` 字段结构。普通用户经 Console 和 Gateway 在 Manager 看到该目录项、仅元数据状态和属性，预览及 capability 返回 HTTP 200 和 `metadata_only`，没有数据行和可执行快显动作。原票据的 GeoJSON、FlatGeobuf、原件下载、整文件流和 Range 均返回 HTTP 403，没有要素或文件内容。相邻独立授权文件的 Range 仍返回 HTTP 206 和预期的 4 个字节。Iceberg 下一页及 DuckDB、Spark 新查询的撤权断言同轮通过。回执记录 `result=passed`、`cleanup=passed`、`infra_cleanup=zero_residuals`。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47361702483/artifacts/15858919027)

#### 前序实测记录

[前三轮](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/docs/plan/Iceberg%E6%8E%A5%E5%85%A5%E9%AA%8C%E6%94%B6%E6%B8%85%E5%8D%95.md#L313-L318)分别止于日志设施未就绪、Spark 连接器下载 429、Polaris 写入 ForbiddenException。各轮清理完成，均未到普通用户读取与撤权。

[Hosted 47020169811](https://github.com/pampa0629/addp/actions/runs/47020169811/job/143959608673) 首次完整跑通普通用户的页面操作。表 UUID 为 `79cc483d-0442-432e-9c96-a26d5e449ff3`。Manager 首屏显示 20 行，DuckDB、Spark 各返回全部 41 个预期站点值，独占 Spark 集群记录 `app-20261203031149-0000` 已完成。管理员撤权后，同一会话用原游标请求第二页返回 HTTP 403。两次新查询的结果接口均返回 HTTP 200，执行状态为 `failed`，诊断为 `authorization/permission_denied`，均无结果行。浏览器用例通过，资源清理通过且 Infra 零残留。该轮作业因场景未向调度器标准输出写入末行 JSON 回执而失败。
