# Iceberg REST Catalog 接入验收清单

适用外部 Iceberg REST Catalog、Iceberg v2 表和 S3 兼容存储。正式格式、凭据和保护契约见[列式文件与数据容器](../spec/builtin-formats/列式文件与数据容器.md#iceberg-rest-catalog-的接入与验收)。本页只保留准入判定、已验范围和缺口。

## 准入与范围

| 场景 | 规则 | 证据/缺口 |
|---|---|---|
| Catalog/warehouse | 可登记现有 REST Catalog，参考环境为 Polaris+MinIO。NFS 不作为 Iceberg warehouse。 | MinIO、RustFS 已做隔离联验，AWS S3 尚待准入。 |
| 分片与前缀 | 按确认的分区根识别独立表，兄弟前缀可分别绑定，祖先/后代重叠拒绝。 | Common、Meta、System 并发注册和局部扫描已验。 |
| 既有 Grant | 只报告冲突并保留原授权，管理员显式撤权后重试。改绑冲突拒绝保存且原绑定可读。 | MinIO、RustFS 和 System PG 已验。 |
| namespace | 保留原生分段、点号和嵌套；Catalog 选择底层引擎后再绑定 bucket/prefix。 | System/Meta/Security 门禁和浏览器表单已验。 |
| 授权范围 | 直属授权覆盖当前层，递归授权延伸子命名空间，整引擎授权覆盖其他命名空间但不直接授底层对象权限。 | Polaris/MinIO Hosted 已验，跨租户和生产容量仍按专项取证。 |

## 内容读取与保护

Iceberg 表、DataItem、表 UUID 和快照是独立事实。空表、字段改名、删除后重建、同名换表、追加和旧快照过期都必须重新核对字段 ID、快照和当前 Grant。受保护列变化先拒绝，重新扫描和复核后才可交付。Manager、Develop、Spark、DuckDB 使用表级短时凭据，Notebook 或其他模块不得取得底层凭据。

当前已验 Spark 3.5、DuckDB 1.4.5 的单表读取、撤权后分页/新执行拒绝、字段投影、整数 SUM/AVG、Decimal SUM/AVG、固定快照和部分过滤。Decimal 三列表的 Hosted 整套场景已通过，precision/scale 变化和累加溢出仍由独立原生门禁拒绝，Decimal 表达式和值比较以及 Develop Decimal GROUP BY 继续关闭，原生 GROUP BY 原型仅在隔离门禁中验证。JOIN、OFFSET、多表、整表未纳管读取、DuckDB 单线程快照等仍按明确边界拒绝或未开放。`make test-common-iceberg-rest` 和 `system-iam-postgres-gate.sh --package engineaccess --test iceberg-read` 是标准入口。

## Business 部署与本机观察

### 本机 Business MinIO 部署与撤权

本机参考环境为 Polaris 1.9.1、Business MinIO 专用 warehouse 和 Iceberg v2 表。已完成登记、Meta 基础扫描、System 精确表级 `read` 授权、Manager 20 行首屏和撤权后旧游标 403。快捷扫描初轮因未提供 typed locator 拒绝，修复后命名空间入口复验通过。该证据仅属于本机 Business MinIO，Hosted/AWS S3 不替代。

#### 共享主线重启后的 ARM64 复验

Polaris、专用 PostgreSQL 和 MinIO 使用 ARM64 镜像及持久卷，重启后原表、UUID、快照和样本一致。

#### 五服务统一换载后的版本复核

本轮由 PR 合并会话按标准生命周期入口统一换载，五个 ADDP 服务均回读同一主线提交 `a570a4ecf71958d20429fca42528c1aa87eea6e4`，并保持 `ready`。Gateway 8000 的 `system_registry_snapshot` 为 `ready`，System 8180、Manager 8081、Meta 8082、Develop 8185 均为 `ready`，Manager、Meta、Develop 的 `registration_state` 为 `registered`。换载初期 Manager 和 Meta 短暂不可用，22:32:29 已恢复并与其他服务一致。此次只核对运行版本和注册状态，没有修改业务数据或授权。

#### Business 容器重启策略

Polaris/专用 PostgreSQL 使用 `unless-stopped`。显式停止后不假定自动恢复，按启动入口恢复并读取原 warehouse；旧默认恢复路径已停用。

### 本轮 IS NULL 本机联验（普通账号边界）

| 项目 | 结果 | 证据与缺口 |
|---|---|---|
| 服务版本 | 已核对 | 五个 ADDP 服务均为 `a570a4ecf71958d20429fca42528c1aa87eea6e4`，全部 `ready`，Gateway 注册快照为 `ready`，Manager、Meta、Develop 已注册。Polaris/MinIO 保持健康。 |
| Polaris/MinIO 样表 | 已核对 | `science/projection_sample` 为三列 `station`、`reading`、`quality`，3 条记录，表 UUID `4dba380d-9013-42c9-b3ff-3efa16589c96`；`science/observations` 为单列 41 行，UUID `c49115b7-9523-410a-b92a-405b4910d4c9`。 |
| Meta 扫描 | 已通过 | `science` 深扫成功，执行 UUID `9d867480-80f9-4fe2-915b-c323d8fc4fa3`，状态 success，100%，耗时 833ms。 |
| System 精确授权 | 已通过 | System 为 `ADDP 权限验收账号` 对 `science/observations` 签发精确 DataItem `read` Grant，长期有效直到撤销，原因为本机 IS NULL 预览联验。 |
| Manager、DuckDB、Spark 普通账号读取 | 待补 | 统一换载后仍只有管理员会话，普通验收账号没有可复用的浏览器会话或本机标准夹具令牌，不能提取或重置凭据。管理员页面隐藏 Iceberg 是无该账号 Grant 时的预期结果。未把管理员页面、历史 Hosted 或本机 Polaris API 读回冒充普通账号内容验收。 |
| IS NULL、空结果、撤权后 403 | 未执行 | 依赖普通账号登录和 Console 读取链路。下一步应在获得既有普通账号会话后，先复验 Manager，再分别通过 Develop Console 运行 DuckDB/Spark `IS NULL` 与空结果查询，撤销同一 DataItem Grant 后验证原游标和新交付返回 HTTP 403，最后按原授权恢复或清理临时 Grant。 |

#### Docker Desktop 重启后的自动恢复复验

已观察 MinIO、Polaris 和专用 PostgreSQL 按策略恢复并从原 warehouse 读回表。此次只验证服务恢复和持久性，未重跑普通用户撤权、预览或 Hosted。

## 公有云准入与来源验证

AWS S3 需单独核准服务端身份、scope、warehouse 前缀和撤权。不能把底层已有整库凭据视为 ADDP Grant 已覆盖。长期存储凭据由存储管理员处理，ADD P只兑换绑定租户、执行、表和运行时的短时凭据。

## Hosted 身份与交付

正式用户、表 UUID、快照过期、同名新表、撤权后下一页、浏览器和用户代码均需分别取证。访问规则是：当前 User/委托经 System 核 Grant 和版本，Manager 或 Develop 在执行前兑换单表凭据，撤权或版本变化即丢弃待交付结果。

### Decimal SUM/AVG 隔离 Hosted 复验

| 项目 | 结果 | 证据 |
|---|---|---|
| 固定版本与清理 | 正式隔离 Hosted `result=passed`，`cleanup=passed`，`infra_cleanup=zero_residuals` | Run [52576901070](https://github.com/pampa0629/addp/actions/runs/52576901070)，主线 `d77c316847a9b8d268880a6bb4c983def357eeb2`，官方工件 [18170379323](https://github.com/pampa0629/addp/actions/runs/52576901070/artifacts/18170379323)，ZIP SHA-256 `3bf4985ee218123c568c177c4a8a1e7d127b8a59001096b36f19e2f6e6886075` |
| 表身份与精度 | DuckDB、Spark 各自回执同一表 UUID `908559f3-479f-4765-9b23-f55d6041b459`，原生字段 ID `1/2/3`，字段精度/scale 为 `DECIMAL(19,2)`、`DECIMAL(19,0)`、`DECIMAL(19,18)`。聚合输出字段保持 `decimal(38,2)/(38,18)/(38,0)/(38,18)` | 工件 `iceberg-browser.json` 的 `decimal.duckdb_identity`、`decimal.spark_identity` |
| DuckDB | `all`、`positive`、`nulls`、`empty` 四组均成功。SUM/AVG 列序为 `total, mean, whole_sum, whole_mean, tiny_sum, tiny_mean`。正常结果为 `0.00/0/0.000000000000000000`，NULL 和空集六个聚合值均为 `NULL` | `decimal.duckdb_all`、`duckdb_positive`、`duckdb_nulls`、`duckdb_empty` |
| Spark | 与 DuckDB 四组结果、列序、十进制文本和 NULL/空集语义一致 | `decimal.spark_all`、`spark_positive`、`spark_nulls`、`spark_empty` |
| 撤权 | Decimal 表 Grant `9ed647b6-8d06-4a0f-9b58-af210e4206d4` 撤销后，System 换取返回 HTTP 403，DuckDB/Spark 后续读取均拒绝 | `decimal.revocation.system_after_revoke_http=403`，顶层 `next_page_http=403`、`duckdb_after_revoke.denied=true`、`spark_after_revoke.denied=true` |
| 溢出与精度变化 | 入口仍不开放 Decimal 表达式和值比较。独立 Spark/DuckDB 原生门禁已验证 Decimal precision 或 scale 变化被拒绝，ANSI Decimal 累加溢出被拒绝。Hosted 本轮验证冻结身份和可交付聚合结果，两类边界没有混入用户 SQL | `scripts/test/iceberg-spark-reader.py::verify_decimal_stats`、`engines/duckdb/internal/duckdb/iceberg_decimal_test.go` |
| 整套链路 | 同一工件还通过过滤、快照、节点授权、字段保护和 Parquet/Iceberg 扫描隔离 | 官方工件 `iceberg-browser.json`，顶层 `result=passed` |
| 历史首败 | 保留此前夹具首败，分别是 Spark NULL 谓词未实现、撤权探针使用空 SQL、后续 `before-filter` 基线未适配 Decimal 多应用。修复后的正式 Run 52564871931 和最终 Run 52576901070 均通过，未删除首败证据 | Run [52508733280](https://github.com/pampa0629/addp/actions/runs/52508733280)、[52516635273](https://github.com/pampa0629/addp/actions/runs/52516635273)、[52523187138](https://github.com/pampa0629/addp/actions/runs/52523187138) |

本轮结论是三列 Decimal 表的 DuckDB、Spark SUM/AVG、NULL、空集、冻结精度身份和撤权 403 已取得官方隔离证据。溢出与精度漂移保持为独立原生门禁，产品入口仍拒绝表达式和值比较，未扩大权限或查询语义。

### Decimal GROUP BY 原生原型（Develop 入口关闭）

本阶段只扩展隔离夹具，不开放 Develop 查询入口，也不派 Hosted。Decimal 表按原生字段 ID `kind=1`、`amount=2`、`whole=3`、`tiny=4` 冻结，System handoff 要求 `decimal-stats/v1`、单个分组键 `field_id=1` 和当前快照。DuckDB、Spark 原生原型覆盖单键分组、NULL 分组键、NULL 值分组、`NULLS LAST` 排序、SUM/AVG 精度保持、空集和字段精度/scale 漂移拒绝。System 先用 Security deny 模拟撤权，随后用一次性短租约验证成功兑换，租约复用和错误能力均拒绝。

验证入口为 `make test-common-iceberg-rest`。本轮独立 `TestIcebergReadHandoff` 在真实 Polaris/MinIO 夹具中通过，包含 Decimal 分组 handoff、字段身份和撤权拒绝。完整门禁两次未完成运行时部分，首败分别为 DuckDB spatial 扩展下载 `unexpected EOF` 和 Spark Iceberg JAR 下载 `SSLEOFError`，均发生在对应运行时断言之前，临时容器已清理。

## 物理分片与逻辑表授权

物理路径不暴露给普通用户。Parquet 分片、GeoParquet 快显/下载和 GeoJSON 快显分别核资源票据、Range、撤权和清理。详细证据保留在[Iceberg 分片隔离与空间出口](Iceberg分片隔离与空间出口.md)和[Iceberg 逻辑表读取与撤权](Iceberg逻辑表读取与撤权.md)。

## 兼容旧链接

<a id="business-部署与本机观察"></a><a id="本机-business-minio-部署与撤权"></a><a id="共享主线重启后的-arm64-复验"></a><a id="business-容器重启策略"></a><a id="docker-desktop-重启后的自动恢复复验"></a><a id="公有云准入与来源验证"></a><a id="hosted-身份与交付"></a><a id="物理分片与逻辑表授权"></a>

<!-- 目录迁移后保留的历史片段名，正文以现行章节为准。 -->
<a id="develop-双引擎直接字段投影"></a>
