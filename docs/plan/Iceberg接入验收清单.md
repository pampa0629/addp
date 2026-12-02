# Iceberg REST Catalog 接入验收清单

适用范围为外部 Iceberg REST Catalog、Iceberg v2 表和 S3 兼容存储。Business 参考环境使用 Apache Polaris 和 MinIO。稳定身份规则见[列式文件与数据容器](../spec/builtin-formats/列式文件与数据容器.md#iceberg-rest-catalog-的接入与验收)。

| 现场情况 | 处理方式 | 验收证据 |
| --- | --- | --- |
| 现场还没有 Catalog | 可以部署仓库内的 Business 参考实例，再到 System 登记 REST 地址和 warehouse。已有兼容实例可直接登记 | 隔离 Apache Polaris、PostgreSQL 和 MinIO 已验证创建表、重启后再次读取 |
| 现场只有 NFS | NFS 继续使用现有文件扫描。当前 Iceberg warehouse 绑定支持 MinIO、S3 和 RustFS，Polaris 参考实例使用 MinIO | 已验证的底层服务是 MinIO。NFS 直接作为 Iceberg warehouse 未接入，S3 和 RustFS 尚待实机联验 |
| 多个普通 Parquet 在一起 | 按经过确认的分区根识别，各独立表保留独立身份 | Common、Meta 回归覆盖兄弟分区根和局部扫描 |
| warehouse 混放普通 CSV、Parquet | 管理员选用专用前缀。绑定覆盖整个前缀，内部文件由 Catalog 管理。混放数据由现场管理员另行整理 | Meta 已验证整桶扫描保留兄弟目录、拒绝指定前缀、单分片和含内部成员的显式引用组。现场应先核对已有混放文件 |
| 相同桶名出现在不同实例 | 管理员按名称选择底层存储引擎，再指定 bucket 和 prefix | System 浏览器用例已验证按名称选择并提交正确 ID。现场编辑待联验 |
| 两个 Catalog 争用一个范围 | 在同租户、同存储引擎和同桶上拒绝相同或祖先、后代前缀。兄弟前缀可分别绑定 | Common 已覆盖边界；System PostgreSQL 已验证重叠并发注册仅一方成功，兄弟前缀独立注册 |
| 底层已有授权 | 报告相交的有效 Grant，保留原授权，管理员处理后重试接入 | System PostgreSQL 已验证现有 Grant 触发路径冲突，原用户仍可读取，显式撤销后解除冲突 |
| namespace 含点号或多层嵌套 | 按引擎 Catalog Model 保留原生分段，Security 向 Meta 核实已选的数据项 | Common 身份回归、Meta PostgreSQL、Security 门禁和 System 浏览器选表和授权表单已覆盖点号、斜线和多层 namespace |
| 空表、字段改名和删除 | 空表允许无快照。读取固定 UUID 和快照，按字段 ID 和原生删除文件读取 | 隔离 Polaris、Meta、Spark、DuckDB 门禁 |
| 同名表重建或旧快照过期 | 拒绝继续使用旧读取绑定，原生 UUID 与快照状态均要复核 | Meta PostgreSQL 已验证新快照保留授权边界、同名重建改变边界。System PostgreSQL、MySQL 均已验证旧 Grant 无法读取新表；Common 拒绝过期快照和缺失元数据。产品分页待接入 |
| Catalog 能扫描但无法签发表级凭据 | 允许注册、采集元数据。产品内容读取要求仅限该表的短时只读凭据 | 隔离 Polaris、MinIO 已验证本表读取、跨表 403、本表写入 403；Spark 和 DuckDB 已使用表级凭据读取。Manager 预览、Develop 用户查询仍待接入和验收 |
| System 平台数据库使用 MySQL | 通过标准部署入口升级授权触发器，保留原有授权记录 | 独占 MySQL 已覆盖第 4、5、6 版触发器升级、重放、含中文和斜线的路径写入及同名重建后的读判定 |
| 选择其他计算引擎 | 按运行时、原生连接器和凭据能力逐一验收 | 当前原生读取覆盖 Spark 3.5.0、DuckDB 1.4.5 和 Iceberg v2，其他计算引擎尚无本轮读取证据 |
| 撤销用户 Grant | 后续分页和新执行重新核验用户授权。存储临时凭据只在授权的服务端执行中使用 | System PostgreSQL 已验证撤销后拒绝读取。Manager 分页及 Develop 新执行待接入和验收 |

远端 CI 按本次提交的 Platform CI 和 Release and T2 gates 分别核对。隔离门禁入口为 `make test-common-iceberg-rest`。

现场还应核对两项与凭据有关的条件。

- 为 Catalog 配置只读服务身份和相应的 OAuth scope，验证存储签发策略只覆盖单表，并将凭据有效期限制在一小时以内。登记时按名称绑定的 MinIO 实例只用于定位物理范围。
- 核对底层存储是否已经向 Notebook、工作流或平台外用户发过整库凭据，以及这些凭据能否直接读取该前缀。DataItem Grant 冲突检查只覆盖 ADDP 已登记的授权。已经交付的长期存储凭据需要由存储管理员处理。

产品内容读取仍需确定服务间委托。建议由 System 在每次 Manager 分页或 Develop 执行时核实当前 Grant、表 UUID 和版本，将 Polaris 的临时凭据仅交给此次受信任的计算运行时。验收覆盖撤权后的下一页、同名新表、快照过期，以及浏览器和用户代码无法取得凭据。
