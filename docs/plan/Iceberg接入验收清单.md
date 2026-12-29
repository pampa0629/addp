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

当前已验 Spark 3.5、DuckDB 1.4.5 的单表读取、撤权后分页/新执行拒绝、字段投影、整数 SUM/AVG、固定快照和部分过滤。Decimal 聚合已完成隔离 Hosted 子阶段取证，整套场景仍受既有 `before-filter` 夹具失败影响，暂不记为整套 Hosted 通过。JOIN、OFFSET、多表、整表未纳管读取、DuckDB 单线程快照等仍按明确边界拒绝或未开放。`make test-common-iceberg-rest` 和 `system-iam-postgres-gate.sh --package engineaccess --test iceberg-read` 是标准入口。

## Business 部署与本机观察

### 本机 Business MinIO 部署与撤权

本机参考环境为 Polaris 1.9.1、Business MinIO 专用 warehouse 和 Iceberg v2 表。已完成登记、Meta 基础扫描、System 精确表级 `read` 授权、Manager 20 行首屏和撤权后旧游标 403。快捷扫描初轮因未提供 typed locator 拒绝，修复后命名空间入口复验通过。该证据仅属于本机 Business MinIO，Hosted/AWS S3 不替代。

#### 共享主线重启后的 ARM64 复验

Polaris、专用 PostgreSQL 和 MinIO 使用 ARM64 镜像及持久卷，重启后原表、UUID、快照和样本一致。

#### Business 容器重启策略

Polaris/专用 PostgreSQL 使用 `unless-stopped`。显式停止后不假定自动恢复，按启动入口恢复并读取原 warehouse；旧默认恢复路径已停用。

#### Docker Desktop 重启后的自动恢复复验

已观察 MinIO、Polaris 和专用 PostgreSQL 按策略恢复并从原 warehouse 读回表。此次只验证服务恢复和持久性，未重跑普通用户撤权、预览或 Hosted。

## 公有云准入与来源验证

AWS S3 需单独核准服务端身份、scope、warehouse 前缀和撤权。不能把底层已有整库凭据视为 ADDP Grant 已覆盖。长期存储凭据由存储管理员处理，ADD P只兑换绑定租户、执行、表和运行时的短时凭据。

## Hosted 身份与交付

正式用户、表 UUID、快照过期、同名新表、撤权后下一页、浏览器和用户代码均需分别取证。访问规则是：当前 User/委托经 System 核 Grant 和版本，Manager 或 Develop 在执行前兑换单表凭据，撤权或版本变化即丢弃待交付结果。

### Decimal SUM/AVG 隔离 Hosted 复验

| 项目 | 结果 | 证据 |
|---|---|---|
| 固定版本与清理 | 子阶段回执已生成，整套作业 `result=failed`，`cleanup=passed`、`infra_cleanup=zero_residuals` | Run [52530198609](https://github.com/pampa0629/addp/actions/runs/52530198609)，主线 `4cc720dac74cbe3ede8fa8c5d24736283726e9f0`，工件 18149434349，ZIP SHA-256 `e14cd167181d8dbd41fc078b809d85c388672f61a353cb575c2c275dd1b50d2f` |
| DuckDB | `all`、`positive`、`nulls`、`empty` 四组均成功。SUM/AVG 字段顺序为 `total, mean, whole_sum, whole_mean, tiny_sum, tiny_mean`，结果精度和小数位保持 `decimal(38,2)/(38,18)/(38,0)/(38,18)` 等冻结事实 | 工件 `iceberg-browser.json`，执行 ID `ef89be19-182c-4486-8aa8-018d2c637b42`、`04b11b08-d025-472a-a04d-dc4faa520838`、`37e112f8-fe66-4041-954a-f8c2a0d811a2`、`70f88bc5-988c-4a10-ab13-f31dfb1dfafe` |
| Spark | 与 DuckDB 同样四组成功，列序、精确十进制文本、NULL 和空集语义一致 | 工件 `iceberg-browser.json`，执行 ID `c972c202-e9c6-4a40-a2e2-38469fd28d4d`、`7b7da47e-c8b9-48a3-ac62-0db38ce6eea6`、`cde105ae-5c8f-46d4-b6eb-19c088e28187`、`ab68cba8-24c0-417f-993f-15f200369903` |
| 撤权 | System 撤权后的 Decimal 读取请求为 HTTP 403 | `decimal.revocation.system_after_revoke_http=403`，Grant `4e16e387-48c3-4e64-a3d8-7d315260a4dc` |
| 溢出与精度变化 | 本轮三列样表覆盖 `DECIMAL(19,2)`、`DECIMAL(19,0)`、`DECIMAL(19,18)` 的精度/scale 身份核验。单独溢出拒绝和结构变化后的重新扫描边界沿当前安全契约保留，未因本轮结果扩大开放范围 | 运行时字段身份断言已通过。整套场景在 Decimal 完成后进入 `before-filter`，该夹具失败，不能把后续整套结果推断为通过 |
| 失败边界 | 失败发生在既有过滤场景的 `python3 -I scripts/test/online_browser.py request before-filter`，不是 Decimal 聚合断言或撤权断言 | 官方日志 `iceberg-table-read.spec.js:1089`，首败保留：Run 52508733280、52516635273、52523187138 |

本轮结论是 Decimal 子阶段的双引擎聚合、NULL、空集和撤权已取得官方隔离证据，整套 Iceberg Hosted 仍待修复 `before-filter` 夹具后重跑。此前失败不覆盖本轮子阶段证据，也不能被标为整套通过。

## 物理分片与逻辑表授权

物理路径不暴露给普通用户。Parquet 分片、GeoParquet 快显/下载和 GeoJSON 快显分别核资源票据、Range、撤权和清理。详细证据保留在[Iceberg 分片隔离与空间出口](Iceberg分片隔离与空间出口.md)和[Iceberg 逻辑表读取与撤权](Iceberg逻辑表读取与撤权.md)。

## 兼容旧链接

<a id="business-部署与本机观察"></a><a id="本机-business-minio-部署与撤权"></a><a id="共享主线重启后的-arm64-复验"></a><a id="business-容器重启策略"></a><a id="docker-desktop-重启后的自动恢复复验"></a><a id="公有云准入与来源验证"></a><a id="hosted-身份与交付"></a><a id="物理分片与逻辑表授权"></a>

<!-- 目录迁移后保留的历史片段名，正文以现行章节为准。 -->
<a id="develop-双引擎直接字段投影"></a>
