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
| 空表、字段改名和删除 | 空表允许无快照。读取固定 UUID 和快照，按字段 ID 和原生删除文件读取 | 独占门禁通过。Spark 独立 Executor 仅用 System 交付的单表凭据，读取空表、按页复读字段改名前的两行，并在两类删除后读出一行。DuckDB 也读出相同的历史和当前结果 |
| 同名表重建或旧快照过期 | 拒绝继续使用旧读取绑定，原生 UUID 与快照状态均要复核 | PostgreSQL、MySQL 与模块回归已覆盖绑定。MinIO 和 RustFS 的完整 Hosted 均验证了经 Console 和 Gateway 的 Manager 原游标拒绝、Develop DuckDB 固定快照拒绝，以及旧 Grant 拒读同名新表。见 [MinIO 实测](#同名表重建与旧快照过期联验)和 [RustFS 实测](#rustfs-同名表重建与旧快照过期) |
| Catalog 能扫描但无法签发表级凭据 | 允许注册、采集元数据。产品内容读取要求仅限该表的短时只读凭据 | 隔离 Polaris、MinIO 已验证本表读取、跨表 403、本表写入 403；Spark 和 DuckDB 已使用表级凭据读取。Manager 预览和 Develop 单表查询已接入 System 委托，完整部署已验证普通用户在两个页面的实际读取，见下方回执 |
| System 平台数据库使用 MySQL | 通过标准部署入口升级授权触发器，保留原有授权记录 | 独占 MySQL 已覆盖第 4、5、6 版触发器升级、重放、含中文和斜线的路径写入及同名重建后的读判定 |
| 选择其他计算引擎 | 按运行时、原生连接器和凭据能力逐一验收 | 当前原生读取覆盖 Spark 3.5.0、DuckDB 1.4.5 和 Iceberg v2，其他计算引擎尚无本轮读取证据 |
| Iceberg 正常追加 | 已开始的预览读取原快照，新预览和新查询读取最新快照。表 UUID、DataItem 和原 Grant 保持不变 | MinIO 实测原游标 41 行，重新预览和两套引擎各 61 行，见[追加与仅元数据授权](#iceberg-追加与仅元数据授权) |
| 仅保留 Iceberg 元数据授权 | 目录与结构可见，Manager 和 Develop 拒绝内容读取 | 同轮实测原游标和新预览均为 403，两种新查询均因权限不足失败，未请求临时存储凭据 |
| 撤销用户 Grant | 后续分页和新执行重新核验用户授权。存储临时凭据只在授权的服务端执行中使用 | System PostgreSQL 已用真实用户会话覆盖 Manager、Develop→DuckDB 和 Develop→Spark，各自验证授权前拒绝、授权后允许、同名重建拒绝和撤销后拒绝。Manager 回归覆盖每页重新核验，Develop 回归覆盖交付前撤权时丢弃结果；完整部署已验证撤权后原游标和两次新查询均被拒绝 |
| Develop 希望做筛选、投影或跨表 JOIN | 当前执行已选单表的全列查询，可以指定 LIMIT。超出范围的语句在准备阶段拒绝。每个引擎使用自身的标识符引用方式 | 分段名、SQL 完整匹配及跨页快照固定由 Develop 回归覆盖 |
| DuckDB 只配置一个执行线程 | DuckDB 1.4.5 在同时存在位置删除和等值删除的实测快照中遗漏有效行。该配置下关闭 Iceberg 内容读取，管理员可配置至少两个线程 | 同表对照中，一个线程返回零行，两个和四个线程均正确返回一行 |
| Notebook 或其他模块请求底层凭据 | System 仅接受 Manager 和 Develop 的授权操作证明，一次性引用绑定租户、执行和指定运行时。每次兑换重新检查用户权限 | System 回归已拒绝过期、重复、跨租户以及调用方或执行不符的兑换。独占 Polaris 门禁已为两个运行时分别兑换凭据 |

隔离协议和计算引擎门禁使用 `make test-common-iceberg-rest`。System 表级授权可用 `bash scripts/test/system-iam-postgres-gate.sh --package engineaccess --test iceberg-read` 单独复核。该入口使用标准的 `ADDP_SYSTEM_POSTGRES_TEST_DSN`，本地连接已登记的 `addp_iam_test`。远端按提交分别核对 Platform CI 和 Release and T2 gates。

现场还应核对两项与凭据有关的条件。

- 为 Catalog 配置只读服务身份和相应的 OAuth scope，验证存储签发策略只覆盖单表，并将凭据有效期限制在一小时以内。使用 Polaris 1.9.1 的单表只读身份扫描时，夹具在专用 Catalog 启用按实体过滤列表，向该身份授予目标 namespace 的属性读取权及目标表的属性和数据读取权。已实测可列出目标表，且同 namespace 中未授权的对照表不可见。登记时按名称绑定的 MinIO 实例只用于定位物理范围。
- 核对底层存储是否已经向 Notebook、工作流或平台外用户发过整库凭据，以及这些凭据能否直接读取该前缀。DataItem Grant 冲突检查只覆盖 ADDP 已登记的授权。已经交付的长期存储凭据需要由存储管理员处理。

已确认产品内容读取的服务间委托。由 System 在每次 Manager 分页或 Develop 执行时核实当前 Grant、表 UUID 和版本，将 Polaris 的临时凭据仅交给此次受信任的计算运行时。验收覆盖撤权后的下一页、同名新表、快照过期，以及浏览器和用户代码无法取得凭据。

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

2026-12-12 10:11（北京时间），本机 Polaris 与其 PostgreSQL 已随 Business 容器停机。在共享 `main` 的 `8da0c3ebbd91358c98db0b388f9cec94e7df34db` 上执行 `bash business/scripts/restart.sh -polaris` 恢复该组服务，入口成功退出，PostgreSQL 与 Polaris 均为 `healthy`。Business MinIO 沿用 09:38 启动的实例。

- `docker image inspect` 报告 `linux/arm64`，PostgreSQL 容器内的 `uname -m` 返回 `aarch64`，`postgres --version` 返回 `15.20`。
- `docker inspect` 确认数据目录 `/var/lib/postgresql/data` 挂载迁移后的 `business_polaris_arm64_20261211`。启动日志显示使用已有数据库目录并跳过初始化。Compose 提示旧卷标签仍存在，原回退卷 `business_polaris_data` 保留。
- 通过本机 Polaris REST Catalog 加载原 warehouse，用夹具存储身份从 Business MinIO 读回原 `science.observations` 的 `station-001` 至 `station-041`。表 UUID 仍为 `c49115b7-9523-410a-b92a-405b4910d4c9`，快照仍为 `8540610258537798545`。该表与两个 `survey` 表的 UUID、快照及元数据位置与迁移后首次读取的回执一致。本次复验覆盖服务恢复和原表持久性，普通用户授权及 Manager 撤权沿用上方实测。

#### Business 容器重启策略

2026-12-12（北京时间），Business 取消 Polaris 专属启动开关。首次启用或显式停止后使用 `bash business/scripts/start.sh -polaris`。全部 profile 的 Compose 配置共 35 个服务，29 个使用 `unless-stopped`，6 个保留 `no`，依据见 [Business 容器重启策略](../../business/README.md#容器重启策略)。

- 本机对已运行的 Polaris 和专用 PostgreSQL 原地更新重启策略。`docker inspect` 确认二者均为 `unless-stopped`、健康，容器 ID 和启动时间（10:42:24、10:42:18）保持不变。引导容器仍为 `no`，退出码 0。PostgreSQL 15.20 仍为 `aarch64`，挂载 `business_polaris_arm64_20261211`。
- 通过本机 Polaris 和 Business MinIO 用夹具身份读回 `science.observations` 的 41 个预期站点。三张表的 UUID、快照、元数据位置及样表行数回执与迁移后记录逐字节一致。
- `make test-common-iceberg-rest` 在隔离 MinIO 环境通过。显式停止并重新启动 Polaris 及其专用数据库后，原表 UUID 和元数据位置保持一致。Meta 扫描、表级只读凭据、System 委托、DuckDB 和 Spark 固定快照读取均通过，独占容器、卷和网络已清理。

#### Docker Desktop 重启后的自动恢复复验

2026-12-13（北京时间），本机共享主线 `2a605f254`。Docker Desktop 重启后直接取证，未执行 Business 启动、重启或容器重建命令。

- **自动恢复。** Business MinIO、Polaris 和专用 PostgreSQL 均在 10:39:19 启动，重启策略为 `unless-stopped`，复查均为 `healthy`。PostgreSQL 15.20 镜像为 `arm64`，容器内为 `aarch64`，数据目录仍挂载 `business_polaris_arm64_20261211`。日志确认跳过初始化，并于 10:39:22 就绪。
- **保持停止。** Polaris Bootstrap 仍是 12 月 12 日 10:42:24 退出的同一次执行，退出码 0。采用 `unless-stopped` 的 FalkorDB 和 Elasticsearch 仍保持重启前的停止状态。Trino 按[既有策略](../../business/README.md#容器重启策略)不自动启动。本次未启动其他按需引擎。
- **数据复读。** 通过 Polaris REST Catalog 加载三张原表，使用原夹具存储身份从 Business MinIO 读回 `science.observations` 的 `station-001` 至 `station-041`，无缺漏或重复。表 UUID 仍为 `c49115b7-9523-410a-b92a-405b4910d4c9`，快照为 `8540610258537798545`。含两张 `survey` 表的身份、快照、元数据位置及样表行数回执，与 ARM64 迁移后及上次手工重启后回执逐字节一致，SHA-256 为 `f10229024fbea06861ded213fe13f549c852334a1975590cbb798e757ad3a7e6`。

本次只验证既有服务恢复和表持久性。未变更 Grant，未重跑普通用户预览、撤权或 Hosted。

#### 历史实测：Business 默认启动恢复 Polaris（已停用）

2026-12-12（北京时间），[PR #191](https://github.com/pampa0629/addp/pull/191) 曾通过 Business 专属开关恢复 Polaris。共享工作区提供既有配置、容器和数据卷。在其 `business/scripts` 目录用 Bash 无参数执行当时的候选 `start.sh` 全文（SHA-256 `e7259e8941d714bbd5117a97349340d5598aa279d3a77a028c983f26c8a94291`）。首次通过标准输入试跑在停用 PostgreSQL 采集来源后提前结束。改用 `bash -c` 完整执行，既有 Polaris 和数据库保持运行，PostgreSQL 与 MinIO 采集来源均重新应用成功。

10:42:08 执行 `bash business/scripts/stop.sh -polaris` 后确认 Catalog 和专用数据库均已停止。再次执行无参数启动，日志先确认 MinIO 就绪，随后专用 PostgreSQL 于 10:42:18 启动，引导容器退出码为 0，Polaris 于 10:42:24 启动。两项健康检查均通过，启动命令返回 0。Business PostgreSQL 和 MinIO 的启动时间均保持在 09:38。

专用 PostgreSQL 15.20 运行在 `aarch64`，挂载 `business_polaris_arm64_20261211`。通过 Polaris 和 Business MinIO 读回 `science.observations` 的 41 个预期站点。包含两张 `survey` 表在内的三表 UUID、快照、元数据位置及样表行数回执与迁移后回执逐字节一致。

当时的 `make test-business-config` 覆盖开关、凭据、MinIO 就绪与 Catalog 启动失败。现行部署已取消该开关，按 [Business 容器重启策略](../../business/README.md#容器重启策略)管理。

### Iceberg 字段演进与 Security 保护审查

**2026-12-12，主线 `9e4b00515`，本地 T1。** 字段身份变化后的保护连续性尚未通过验收。DuckDB 和 Spark 按字段 ID 读取数据的既有实测，不能替代对字段保护和临时原值授权的核验。

[Iceberg 插件](../../common/engine/plugins/icebergrest/facts.go)在 `native.schema` 中保留原生字段 ID。[Meta 提供给 Security 的事实](../../meta/backend/internal/service/metadata_query_items.go)使用标准字段。[公共校验](../../common/dataprotection/table_schema.go)按路径、标准类型、元素类型和可空性计算整表快照与组件指纹，排除顺序和原生 ID。[Manager](../../manager/backend/internal/api/explorer_handler.go)先核 Meta 字段，再由[预览入口](../../manager/backend/internal/preview/preview_provider_database.go)核当前页字段，交付前应用[输出保护](../../manager/backend/internal/api/preview_protection.go)。

对同一表 UUID 和 DataItem，固定有效的预览保护投影，分别核对普通主体和拥有未过期临时原值授权的主体。每个结构都验证了更新后的 Meta 字段校验，以及 Meta 仍保留旧结构时的页面字段复核与输出。

| 场景 | 本地组件结果 |
| --- | --- |
| 原始结构、仅重排 | 整表快照与组件指纹保持一致。普通主体看到掩码，原值获准主体看到预期原值。 |
| 单列改名、删除受保护列 | 更新后的 Meta 结构未通过旧投影校验。保留旧 Meta 时，两个主体均在页面字段复核时被拒绝。 |
| 删除后同名重建、原生字段与路径的对应关系变化 | 发现原生身份发生变化但标准结构仍匹配的情况。旧掩码或临时原值授权可能作用于不同字段，须复核。 |

**证据范围。** 临时 Go 测试通过 `-overlay` 挂入 `make test-module MODULE=manager GO_ONLY=1`，共 6 组结构、每组 2 个主体。测试使用实际插件、表结构序列化、Manager 投影校验、预览和输出保护代码。REST Catalog、页面数据、源读取许可和已安装投影为隔离夹具。未连接现场数据，未走完整授权审批、Polaris 实库或 Hosted 浏览器。Develop 的 Iceberg 查询走[联邦执行准备](../../develop/backend/internal/service/federated_query_service.go)，[本地保护门禁](../../develop/backend/internal/protection/gate.go)对命中已纳管来源的查询直接拒绝，不能把 Manager 结果外推到 Develop。

**待确认。** 建议在保护判定中核对 Iceberg 表 UUID、原生字段 ID 与路径的对应关系。无法证明一致时拒绝交付并要求复核，禁止将原值授权自动沿用到新字段。该建议涉及 Meta、Security 与消费端的共享契约。本轮未修改保护判定、既有投影或授权。

### AWS S3 准入核查

2026-12-11 核对仓库主线 `2ade36ea4` 和当前可用环境。本机未发现 AWS 凭据配置，可见的 GitHub 仓库及 Environment 配置未发现这次 AWS S3 联验的角色或 warehouse 登记。现有 Iceberg Hosted 入口只提供 MinIO 和 RustFS 两套夹具。AWS S3 的凭据签发、Meta 扫描、System 授权和 Manager 预览撤权均待实测。

**Polaris 签发条件。** Polaris 1.9.1 支持使用服务身份调用 AWS STS，承担 Catalog 对应的 IAM 角色，再按表路径和 Catalog 权限签发短时会话。现场需准备隔离的 AWS S3 通用桶及专用前缀，配置所在区域及角色信任。使用 External ID 时，IAM 信任条件须与 Catalog 配置一致。ADDP 使用只具备目标表读取权的 Catalog 身份，核验签发回执声明的前缀等于目标表位置，有效期最长一小时。准入时用同一份签发凭据读取已知存在的目标对象和相邻表对象，并探测目标表内的写入。预期本表可读，相邻表读取和本表写入均返回 HTTP 403。证据只记范围、有效期和响应状态。[Polaris AWS S3 配置](https://polaris.apache.org/releases/1.9.1/configuration/configuring-polaris-for-production/configuring-aws-s3-cloud-storage-specific/) · [凭据签发参考](https://polaris.apache.org/releases/1.9.1/vended-credentials/)

**S3 Engine 连接边界。** ADDP 按指定桶执行 `HeadBucket`，S3 目录根也按该桶发现。AWS 最小权限联验须同时填写 `bucket` 和该桶的实际 `region`，连接测试使用目标桶的 `s3:ListBucket` 权限。省略 `region` 时，锁定版 SDK 可能先向同一桶发送 `GetBucketLocation`。System 通过现有引擎登记表单接收区域和 STS 会话令牌，令牌随凭据加密保存并在管理响应中脱敏。受控 HTTP 测试显式配置了 `region`，验证探测使用 `HeadBucket`，区域与会话令牌随探测、桶内列举和对象读取发送，目标桶返回 403 或 404 时探测失败。System 测试验证了凭据轮换与登记表单。真实 AWS 的登记、签发和读取仍待实测。[AWS S3 操作权限](https://docs.aws.amazon.com/AmazonS3/latest/userguide/using-with-s3-policy-actions.html)

**业务取证。** 准入后，先由 Meta 扫描登记表，记录同一 DataItem ID、指纹和 Iceberg 表 UUID。System 对该项为普通用户签发精确 `read` Grant。该用户经 Console 和 Gateway 在 Manager 取得首屏及下一页游标。管理员撤销同一 Grant 后，普通用户在原会话中沿用原游标请求下一页，确认 HTTP 403 且无数据。保留扫描、Grant、预览、撤销及清理回执。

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

[首轮 Hosted 47534615928](https://github.com/pampa0629/addp/actions/runs/47534615928/job/145719180361) 固定在 `c9ba7dd2e`。已有 Iceberg 41 行读取与撤权、GeoParquet 和 Parquet 多分片浏览器断言完成。新增场景在准备多页快照时缺少隔离的 Compose 项目名，未触发快照过期和同名重建。退出回执为 `result=failed`、`cleanup=passed`、`infra_cleanup=zero_residuals`。[原始回执](https://github.com/pampa0629/addp/actions/runs/47534615928/artifacts/15939948618)

[第二轮 Hosted 47539069168](https://github.com/pampa0629/addp/actions/runs/47539069168/job/145733001306) 固定在 `37b73d47f`。Spark 已写入 41 行，准备夹具记录时发现本分支的启动脚本只有局部 Compose 项目名。作业在 Console 启动前结束，修正为启动脚本把项目名显式传入私有夹具记录。[原始回执](https://github.com/pampa0629/addp/actions/runs/47539069168/artifacts/15940923974)

[第三轮 Hosted 47540784130](https://github.com/pampa0629/addp/actions/runs/47540784130/job/145738362659) 固定在 `93338fb1f`。新增时序进入 Develop 执行结果，HTTP 200 响应中的执行状态为 `failed`。测试读取了公开接口隐去的原始错误正文，于该断言结束，首次表级读取、过期提交和随后两条业务结果仍需正式回执确认。Manager 旧游标与同名替换断言本轮未执行。[原始回执](https://github.com/pampa0629/addp/actions/runs/47540784130/artifacts/15943598393)

[第四轮 Hosted 47546684435](https://github.com/pampa0629/addp/actions/runs/47546684435/job/145756780672) 固定在 `0f13cbfa6`。Spark Runtime 镜像构建时，Runner 无法连接现有 Python 包镜像，`filelock` 依赖安装失败。浏览器未启动。已有设施清理通过，Infra 零残留。[原始回执](https://github.com/pampa0629/addp/actions/runs/47546684435/artifacts/15945983831)

[同提交复跑 Hosted 47552460062](https://github.com/pampa0629/addp/actions/runs/47552460062/job/145775045776) 仍固定在 `0f13cbfa6`，另一个 Runner 在 Spark Runtime 镜像的同一个构建步骤无法连接清华 PyPI 镜像，重复重试后安装 `filelock` 失败。浏览器未启动，三个新增断言均无实测结论。退出回执为 `result=failed`、`cleanup=passed`、`infra_cleanup=zero_residuals`。[原始回执](https://github.com/pampa0629/addp/actions/runs/47552460062/artifacts/15947995723)

[官方 PyPI 复验 47594016235](https://github.com/pampa0629/addp/actions/runs/47594016235/job/145906708389) 固定在 `e18ced39`，标准 Spark 镜像成功构建。Develop 首次表级读取固定快照 `140536260201539281`，第二次取证前 Catalog 提交过期。Manager 原游标返回 HTTP 409、`preview_source_refresh_required`，无数据。Develop 同一次执行 `63473ee5-c3c8-4813-9ded-189c842a2e6d` 返回 `failed`、`execution/query_failed`，零结果行。同名表重扫后，原 Grant 的 System、Manager 与 Develop 拒读断言均走完，作业停在签发新 Grant 的正向对照，System 返回 HTTP 409、`engine_access_grant_relation_exists`。后续在保留旧 Grant 完成拒读断言后，由管理员显式撤销旧 Grant 再签发。清理通过，Infra 零残留。[阶段回执](https://github.com/pampa0629/addp/actions/runs/47594016235/artifacts/15964663527)

**完整联验通过。** [Hosted 47596700856](https://github.com/pampa0629/addp/actions/runs/47596700856/job/145915269319) 固定在 `f77c6fbf502832884bdea9d72d001645ee248ce3`。标准构建成功从官方 PyPI 安装 Spark Runtime 所需的 Python 包。普通用户经 Console 和 Gateway 读取本次独占的 Polaris、MinIO warehouse 内的表。

- **旧快照过期。** Meta 扫描 `9ec3ee92-e2b3-418d-91dd-1750f7bd8d03` 后，Develop 以普通用户运行 DuckDB 查询。首次表级读取返回 HTTP 200，固定快照 `9051349529421191477`。第二次表级请求到达时，Catalog 切换到快照 `1476985919869318238` 并确认旧快照已过期。Manager 用原游标请求下一页返回 HTTP 409、`preview_source_refresh_required`，无数据，同一用户重新读当前快照首屏返回 HTTP 200。Develop 同一次执行 `4cd6164b-b72a-416e-b81d-ce7c066faf81` 返回 `failed`、`execution/query_failed`，零结果行。
- **同名表更换 UUID。** Meta 重扫 `ce43b593-b425-407d-9df3-6ccadeea625e` 在原表名下识别 UUID `61512350-16d9-4608-97ad-a9884aec5afc`，旧 UUID 为 `cece401b-c1f8-4a76-9c15-b413c3036625`。旧 Grant `cfe1d142-4751-4e28-a59d-6bc891676a74` 保留时，System 当前读权和 Manager 预览均返回 HTTP 403，Develop 新执行因 `permission_denied` 失败。管理员显式撤销旧 Grant 后仍拒读。签发新 Grant `f6c25c4b-fa25-46c0-9883-72b3271bbd8a` 后，Manager 与 Develop 各读到新表唯一的 `new-table-only` 对照行。

同轮 GeoParquet、MinIO Parquet 追加分片与原 Iceberg 双引擎撤权回归通过。退出回执为 `result=passed`、`cleanup=passed`、`infra_cleanup=zero_residuals`。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47596700856/artifacts/15966663106)

#### RustFS 同名表重建与旧快照过期

**完整联验通过。** [Hosted 48702865084](https://github.com/pampa0629/addp/actions/runs/48702865084/job/149706566817) 固定在 `57a798c0e1f03975b3e1e6f9122e12609748ffab`，使用独占 Polaris 和 RustFS warehouse。Meta 扫描登记 `science.observations`，System 按该 DataItem 签发精确 `read` Grant。普通用户经 Console 和 Gateway 操作 Manager 与 Develop。

- **旧快照过期。** Meta 扫描 `6dcc2ffb-7722-4a65-a55e-f6f54de5e8ec` 后，Develop 的 DuckDB 执行首次取得表级凭据并固定快照 `2875927713401569446`。第二次请求到达时，Catalog 提交旧快照过期，当前快照为 `7422923477236737124`。Manager 使用原游标请求下一页返回 HTTP 409、`preview_source_refresh_required`，无数据。同一用户刷新当前快照首屏返回 HTTP 200。Develop 同一次执行 `08e9c974-c905-4317-99d1-620348a1cb53` 返回 `failed`、`execution/query_failed`，零结果行。
- **同名表更换 UUID。** Meta 重扫 `3ba672f3-4440-4254-9153-ac7bc105598d`，将原表名下的 UUID 从 `80470c91-8a40-4c9a-a75a-6f22dede7196` 更新为 `c5138a5a-46c1-4acc-b665-aeab795c2b82`。旧 Grant `2a3e9f0f-8b7f-4c39-885f-71ce204d8a54` 仍有效时，System 当前读权和 Manager 预览均返回 HTTP 403，Develop 的新执行 `fc2dccfe-2945-4146-aff9-f341617501ed` 因 `permission_denied` 失败，无结果行。管理员显式撤销旧 Grant 后，System 继续返回 HTTP 403。新 Grant `def02c2e-7dd5-48c9-b477-68b928756a15` 签发后，Manager 和 Develop 各读到新表唯一的 `new-table-only` 对照行。

同轮 RustFS 注册与改绑冲突断言通过。DuckDB 和 Spark 在撤权前各读回 41 行，撤权后两者的新查询以及 Manager 原游标请求均被拒绝。快照过期与同名表重建使用 DuckDB。浏览器用例 1 项通过，退出回执为 `result=passed`、`cleanup=passed`、`infra_cleanup=zero_residuals`。官方 ZIP 的 SHA-256 和 CRC 已核对。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/48702865084/artifacts/16485392255)

#### Delta Lake 与 Hudi 误识别调查（本机，待处理）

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

**原因及建议**　Meta 按分区和文件名组合候选。Common 初次识别会检查 `IncompleteSubtree`，Meta 的 `resolveTableFileDataItem` 再次识别时未传递该约束。普通 Parquet 读取器不解释 Delta 事务日志或 Hudi 时间线。仅过滤日志文件无法区分有效分片。建议在判定普通 Parquet 前核实表根归属，整桶、局部扫描和刷新采用一致规则。对已登记、已授权的冲突项先报告管理员处理。识别规则与存量授权的处置方式待确认，本轮未更改运行行为。

#### Parquet 扫描联验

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

[首轮 Hosted 47118254079](https://github.com/pampa0629/addp/actions/runs/47118254079/job/144295047418) 已完成精确物理分片扫描、原 Grant 签发和普通用户的 41 行读回。管理员浏览器步骤整体超时，未取得接入冲突或重试成功回执。

[第二轮 Hosted 47129035861](https://github.com/pampa0629/addp/actions/runs/47129035861/job/144333373293) 确认管理员已经登录并通过身份核验。作业只启动了 System 后端，未启动 System 前端，浏览器在引擎管理入口等待注册按钮超时。后续 Hosted 启动范围已补入 System 前端。

[第三轮 Hosted 47143885500](https://github.com/pampa0629/addp/actions/runs/47143885500/job/144386513292) 已打开 System 注册表单并填写连接字段。浏览器定位存储引擎下拉框超时，注册请求尚未发出。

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

#### GeoParquet 快显及下载的资源票据撤权联验

在同一独占环境扫描单个 MinIO GeoParquet DataItem。普通用户取得该项的精确读取 Grant 后，用浏览器登录得到的 Manager HttpOnly 票据请求 FlatGeobuf 快显和原件下载，分别核对两个实际坐标点及原件 SHA-256。管理员撤销该项 Grant 后，先核对 System 当前裁决，再用同一张仍可读取相邻已授权文件的票据分别重试。验收要求两条内容出口均拒绝已撤权目标。

[首轮 Hosted 47257333278](https://github.com/pampa0629/addp/actions/runs/47257333278/job/144787847230) 在提交 `ab795714a` 上完成 Meta 登记和 GeoParquet 精确 Grant 签发，Manager 能力响应未返回 FlatGeobuf 地址，场景在发出两条内容请求前退出。样本省略 CRS 定义，按 GeoParquet 规范表示默认 `OGC:CRS84`，而当前 Manager 的直接快显要求数值 SRID 或可用的 CRS 定义。后续用显式 `EPSG:4326` 的样本验证同一授权流程。首轮清理通过，Infra 零残留。[原始回执](https://github.com/pampa0629/addp/actions/runs/47257333278/artifacts/15807143421)

[第二轮 Hosted 47265086491](https://github.com/pampa0629/addp/actions/runs/47265086491/job/144813661621) 在提交 `24807ca06` 上用显式 `EPSG:4326` 取得直接快显地址。同一浏览器票据在有 Grant 时读回两个预期点，原件下载通过字节数和 SHA-256 校验。相邻文件对照的下载请求缺少 Meta `item_id`，返回 HTTP 400，撤权步骤尚未执行。清理通过，Infra 零残留。[原始回执](https://github.com/pampa0629/addp/actions/runs/47265086491/artifacts/15809244159)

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

首轮 [Hosted 47002632957](https://github.com/pampa0629/addp/actions/runs/47002632957/job/143899147732) 已通过身份夹具和 Runner 准入检查。Infra 的集中日志组件未就绪，作业在创建 warehouse 前退出，浏览器断言均未执行。退出回执记录 `cleanup=passed`、`infra_cleanup=zero_residuals`。

第二轮 [Hosted 47005849061](https://github.com/pampa0629/addp/actions/runs/47005849061/job/143910675744) 完成 Polaris 空表、表 UUID 和只读身份准备。Spark 连接器下载收到 HTTP 429，作业止于样本写入之前。专用 warehouse 和 Infra 已清理，页面读取及撤权仍待验证。

第三轮 [Hosted 47015012221](https://github.com/pampa0629/addp/actions/runs/47015012221/job/143942205820) 已取得并校验两个固定版本连接器。Spark 写入样本时收到 Polaris 的 `ForbiddenException`，普通用户尚未开始读取。退出回执确认专用资源已清理，Infra 零残留。

[Hosted 47020169811](https://github.com/pampa0629/addp/actions/runs/47020169811/job/143959608673) 首次完整跑通普通用户的页面操作。表 UUID 为 `79cc483d-0442-432e-9c96-a26d5e449ff3`。Manager 首屏显示 20 行，DuckDB、Spark 各返回全部 41 个预期站点值，独占 Spark 集群记录 `app-20261203031149-0000` 已完成。管理员撤权后，同一会话用原游标请求第二页返回 HTTP 403。两次新查询的结果接口均返回 HTTP 200，执行状态为 `failed`，诊断为 `authorization/permission_denied`，均无结果行。浏览器用例通过，资源清理通过且 Infra 零残留。该轮作业因场景未向调度器标准输出写入末行 JSON 回执而失败。
