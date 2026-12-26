# Iceberg REST Catalog 接入验收清单

适用范围为外部 Iceberg REST Catalog、Iceberg v2 表和 S3 兼容存储。Business 参考环境使用 Apache Polaris 和 MinIO。稳定身份规则见[列式文件与数据容器](../spec/builtin-formats/列式文件与数据容器.md#iceberg-rest-catalog-的接入与验收)。

| 现场情况 | 处理方式 | 验收证据 |
| --- | --- | --- |
| 现场还没有 Catalog | 可以部署仓库内的 Business 参考实例，再到 System 登记 REST 地址和 warehouse。已有兼容实例可直接登记 | 隔离环境已验建表与重启复读。[本机 Business MinIO 实测](#本机-business-minio-部署与撤权)覆盖登记至撤权。 |
| 现场只有 NFS | NFS 继续使用现有文件扫描。当前 Iceberg warehouse 绑定支持 MinIO、S3 和 RustFS，Polaris 参考实例使用 MinIO | MinIO 和 RustFS 均通过逻辑表读取与撤权的完整部署联验。RustFS 另有[单表临时凭据隔离验证](Iceberg来源与字段保护.md#rustfs-单表临时凭据)。AWS S3 尚待[隔离环境准入](Iceberg来源与字段保护.md#aws-s3-准入核查)，NFS 直接作为 Iceberg warehouse 未接入 |
| 多个普通 Parquet 在一起 | 按经过确认的分区根识别，各独立表保留独立身份 | Common、Meta 回归覆盖兄弟分区根和局部扫描。Hosted 实测两个独立文件和一个分区表共登记三个 DataItem |
| warehouse 混放普通 CSV、Parquet | 管理员选用专用前缀。绑定覆盖整个前缀，内部文件由 Catalog 管理。混放数据由现场管理员另行整理 | Meta 回归覆盖指定 warehouse 前缀、单分片和含内部成员的显式引用组被拒绝。Hosted 整桶扫描已验证跳过 Iceberg 数据分片并保留相邻前缀的独立文件。现场应先核对已有混放文件 |
| 相同桶名出现在不同实例 | 管理员按名称选择底层存储引擎，再指定 bucket 和 prefix | System 浏览器用例已验证按名称选择并提交正确 ID。[编辑已注册 Catalog 的冲突联验](Iceberg分片隔离与空间出口.md#编辑已注册-catalog-时的-grant-冲突)进一步验证改绑时按所选存储实例和范围核对，冲突拒绝保存且原绑定保持可读 |
| 两个 Catalog 争用一个范围 | 在同租户、同存储引擎和同桶上拒绝相同或祖先、后代前缀。兄弟前缀可分别绑定 | Common 已覆盖边界；System PostgreSQL 已验证重叠并发注册仅一方成功，兄弟前缀独立注册 |
| 底层已有授权 | 报告相交的有效 Grant，保留原授权，管理员处理后重试接入 | System PostgreSQL 和 MinIO、RustFS 的 Hosted 均已验证冲突保留原 Grant，显式撤销后可重新绑定。相邻 Parquet 的独立 Grant 继续有效 |
| 编辑已注册 Catalog，目标前缀已有授权 | 拒绝保存，保留原 warehouse 绑定和目标前缀已有的 Grant | [改绑实测](Iceberg分片隔离与空间出口.md#编辑已注册-catalog-时的-grant-冲突)覆盖冲突路径提示和两端原授权读回。 |
| namespace 含点号或多层嵌套 | 按引擎 Catalog Model 保留原生分段，Security 向 Meta 核实已选的数据项 | Common 身份回归、Meta PostgreSQL、Security 门禁和 System 浏览器选表和授权表单已覆盖点号、斜线和多层 namespace |
| namespace 和整引擎持续读取 | 直属授权覆盖本层已有及新增表，递归授权延伸至子命名空间。整引擎覆盖其他命名空间及新增表，不赋予底层对象权限 | [#304](https://github.com/pampa0629/addp/pull/304) 已验证 System、Meta 的节点与表身份。Polaris 和 MinIO 的两轮 Hosted 均已通过，见[授权范围、目录和撤权实测](Iceberg逻辑表读取与撤权.md#minio-命名空间与整引擎授权) |
| 空表、字段改名和删除 | 空表允许无快照。读取固定 UUID 和快照，按字段 ID 和原生删除文件读取 | 独占门禁通过。Spark 独立 Executor 仅用 System 交付的单表凭据，读取空表、按页复读字段改名前的两行，并在两类删除后读出一行。DuckDB 也读出相同的历史和当前结果 |
| 受保护列改名、删除后同名重建或交换列名 | 先拒绝交付。管理员深扫、重新发现并复核当前字段，原值访问须重新申请 | [MinIO Hosted 字段联验](Iceberg来源与字段保护.md#minio-hosted-字段演进与保护复核)已验重扫前拒绝、复核后脱敏和原值例外提前失效。 |
| Develop 读取已纳管表及纳管前的执行结果 | DuckDB、Spark 对纳管表按整表拒绝。既有执行的内容交付须单独核对 | [双引擎联验](Iceberg来源与字段保护.md#develop-纳管与旧执行回读) [直接字段投影][doc1]覆盖新执行拒绝、旧执行仅保留审计状态及整表保护。 |
| 同名表重建或旧快照过期 | 拒绝继续使用旧读取绑定，原生 UUID 与快照状态均要复核 | PG、MySQL 与模块回归已验绑定。原游标、DuckDB 固定快照、旧 Grant 拒绝见[MinIO 实测](Iceberg逻辑表读取与撤权.md#同名表重建与旧快照过期联验) [RustFS 实测](Iceberg逻辑表读取与撤权.md#rustfs-同名表重建与旧快照过期)。 |
| Catalog 能扫描但无法签发表级凭据 | 允许注册、采集元数据。产品内容读取要求仅限该表的短时只读凭据 | 隔离 Polaris、MinIO 已验证本表读取、跨表 403、本表写入 403；Spark 和 DuckDB 已使用表级凭据读取。Manager 预览和 Develop 单表查询已接入 System 委托，完整部署已验证普通用户在两个页面的实际读取，见下方回执 |
| System 平台数据库使用 MySQL | 通过标准部署入口升级授权触发器，保留原有授权记录 | 独占 MySQL 已覆盖第 4、5、6 版触发器升级、重放、含中文和斜线的路径写入及同名重建后的读判定 |
| 选择其他计算引擎 | 按运行时、原生连接器和凭据能力逐一验收 | 当前原生读取覆盖 Spark 3.5.0、DuckDB 1.4.5 和 Iceberg v2，其他计算引擎尚无本轮读取证据 |
| Iceberg 正常追加 | 已开始的预览读取原快照，新预览和新查询读取最新快照。表 UUID、DataItem 和原 Grant 保持不变 | [追加与仅元数据授权](Iceberg逻辑表读取与撤权.md#iceberg-追加与仅元数据授权)已验旧游标 41 行、新预览和两引擎 61 行。 |
| 仅保留 Iceberg 元数据授权 | 目录与结构可见，Manager 和 Develop 拒绝内容读取 | 同轮实测原游标和新预览均为 403，两种新查询均因权限不足失败，未请求临时存储凭据 |
| 撤销用户 Grant | 后续分页和新执行重新核验用户授权。存储临时凭据只在授权的服务端执行中使用 | System PG 真会话核三条路径的授权前后、重建和撤销。Manager 每页复查，Develop 交付前撤权丢弃结果。见[正式联验](Iceberg逻辑表读取与撤权.md#完整部署浏览器联验)。 |
| 读取期间字段结构变化 | 冻结字段与 Meta 或当前 Catalog 不一致时停止委托。补齐深扫，纳管字段按需复核 | [System 读取范围核验](Iceberg来源与字段保护.md#system-读取范围核验)覆盖表、列、保护事实和引用兑换。[双引擎直接字段投影](Iceberg来源与字段保护.md#develop-双引擎直接字段投影)及 Hosted 回执已验证合法字段按原生 ID 读取，身份不一致时不签发或拒绝交付 |
| Develop 分组统计 | [单键和复合键](Iceberg分组聚合安全设计.md)沿用整表保护规则，隐藏过滤列同样核验，组数超限拒绝整批 | [双引擎实库、Hosted 首败及复验](Iceberg来源与字段保护.md#develop-原生分组聚合)覆盖逐键核验、撤权与纳管后回读。[本机 Console 五组对照和十次历史回读](Iceberg来源与字段保护.md#本机-console-分组复验) |
| Develop 对 Iceberg 表统计 | 允许无分组 COUNT、整数 MIN 和 MAX，可组合 WHERE。每项必须有带引号的 AS 别名，不能附加 LIMIT。已纳管表即使仅计行也拒绝 | [实库与 Hosted](Iceberg来源与字段保护.md#develop-双引擎原生聚合)和[本机 Console 五组聚合与撤权](Iceberg来源与字段保护.md#本机-console-双引擎聚合复验) |
| Decimal 源列与聚合原型 | p、s 绑定字段身份，Decimal 聚合入口关闭 | [双引擎固定快照实库原型](Iceberg来源与字段保护.md#decimal-源列身份与聚合原型)已完成隔离 Polaris、Meta、System、DuckDB 和 Spark 实测。字段身份、precision/scale、固定快照、空集、精确 SUM/AVG 和溢出拒绝均通过。Develop 与 Hosted 仍关闭，未计入产品联验 |
| Develop 整数 SUM、AVG | 支持 int、bigint 全局和分组聚合，十进制文本交付，Decimal 输入关闭 | [固定快照、Hosted 双端精度与撤权](Iceberg来源与字段保护.md#整数求和与平均值正式执行)通过，12 次原结果撤权后均为 403 |
| Develop 希望做筛选、投影或跨表 JOIN | 允许单表全列或带引号的顶层字段，可用 AS 指定带引号的别名，可附带 LIMIT。DuckDB 使用双引号，Spark 使用反引号。支持 [WHERE](Iceberg来源与字段保护.md#develop-双引擎条件过滤) 比较、同字段整数区间和空值判断，多字段条件只用[平铺 AND](Iceberg来源与字段保护.md#develop-多字段-and-联验) 连接。计算表达式、JOIN、OFFSET 和多表查询继续拒绝 | [直接字段投影][doc1]核对运行时输出和原生身份。语法拒绝返回 `422 iceberg_query_unsupported`，不申请存储租约 |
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

**快捷扫描入口的原始失败。** 初次联验时，命名空间 `science` 行上的「扫描」只提交名称。执行 `a9874993-923f-4553-bc53-fbbbfa98fc86` 因 `a native table catalog requires typed locator targets` 失败。上表的成功证据来自「选择资源扫描」中选取原生表的入口。修复后，已从行快捷入口复验单层命名空间和包含多层命名空间的父分支。见 [Meta 命名空间快捷扫描复验](Iceberg来源与字段保护.md#meta-命名空间快捷扫描复验)。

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

先核实存储准入、字段 ID 和投影，再核对两端执行与撤权。

<a id="iceberg-字段演进与-security-保护审查"></a><a id="aws-s3-准入核查"></a><a id="iceberg-字段身份与保护复核"></a><a id="minio-hosted-字段演进与保护复核"></a><a id="develop-纳管与旧执行回读"></a><a id="develop-直接字段冻结与全列读取隔离"></a><a id="system-读取范围核验"></a><a id="develop-双引擎直接字段投影"></a><a id="本机-console-双引擎直接投影复验"></a><a id="meta-命名空间快捷扫描复验"></a><a id="rustfs-单表临时凭据"></a>[Iceberg来源与字段保护](Iceberg来源与字段保护.md) · <a id="develop-双引擎条件过滤"></a>[Develop 双引擎条件过滤](Iceberg来源与字段保护.md#develop-双引擎条件过滤) · [本机 Console 条件过滤复验](Iceberg来源与字段保护.md#本机-console-条件过滤复验) · [本机 Console 多字段 AND 复验](Iceberg来源与字段保护.md#本机-console-多字段-and-复验)

## Hosted 身份与交付

按存储后端核对正式用户、表 UUID、快照过期与同名换表。

<a id="完整部署浏览器联验"></a><a id="iceberg-追加与仅元数据授权"></a><a id="minio-精确表授权与快照复验"></a><a id="minio-命名空间与整引擎授权"></a><a id="rustfs-完整部署读取与撤权"></a><a id="同名表重建与旧快照过期联验"></a><a id="rustfs-同名表重建与旧快照过期"></a>[Iceberg逻辑表读取与撤权](Iceberg逻辑表读取与撤权.md)

## 物理分片与逻辑表授权

分别验证物理路径隐藏、既有授权冲突和原票据撤权。

<a id="rustfs-已有-grant-的接入与改绑冲突"></a><a id="编辑已注册-catalog-时的-grant-冲突"></a><a id="minio-单分片撤权复验"></a><a id="已有底层-grant-的-warehouse-接入"></a><a id="整表-parquet-新增分片联验"></a><a id="多分片-parquet-数据集授权联验"></a><a id="parquet-扫描联验"></a><a id="delta-lake-与-hudi-表根隔离复验本机"></a><a id="delta-lake-与-hudi-误识别调查本机修复前"></a>[Iceberg分片隔离与空间出口](Iceberg分片隔离与空间出口.md) · <a id="geoparquet-快显及下载的资源票据撤权联验"></a><a id="geoparquet-对象流及-range-撤权联验"></a><a id="geojson-快显撤权联验"></a><a id="geoparquet-仅元数据授权联验"></a><a id="前序实测记录"></a><a id="空间内容出口与撤权"></a>[空间内容出口与撤权](Iceberg分片隔离与空间出口.md#空间内容出口与撤权)

[doc1]: Iceberg来源与字段保护.md#develop-双引擎直接字段投影
