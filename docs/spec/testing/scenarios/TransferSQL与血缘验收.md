# ADDP Online 场景：Transfer SQL 与血缘验收

[返回同步与引擎消费](同步与引擎消费.md) · [T4 环境与清理](../T4-Online验收规范.md) · [验收证据索引](../验收证据索引.md)

本页只保留 SQL/CDC、私有导入、写入失败和字段血缘的长期验收边界。每轮固定源码、Run/Job、首败和清理结果保存在证据索引及对应 JSON，正文不重复轮询流水。

## Transfer 仅新增 MySQL 同步

固定 PG/MySQL Engine 与专属 Fixture 验证首次 6 行、修改 `id=1` 并新增 `id=7` 后增量 1 行。目标保持 7 行且无重复键，水位和 upsert 键均为 `id`，`tie_breaker=[]`。任务按捕获 ID 删除并核 404，固定表和容器退出清理。该场景只覆盖 MySQL 增量同步。

## transfer-relational-sql-etl

Hosted 场景使用独占 Infra 和非默认 Tenant。System helper 只建立测试身份，Provisioner 登记 PG、MongoDB、Doris、ClickHouse、MinIO、RustFS 后清理 Token。消费 User 不持有 `system.engine.read/execute`，业务容器不调用 System，源账号只读，目标账号限指定 schema。

共用准入是 Security 投影、Manager、Worker 登记和同提交 preflight 均成功，否则零建任务、零保护变更。退出按正式入口删除任务并核 404，独立撤权、物理回读、业务容器、Infra/卷和凭据分别清理。确定性入口为 `make test-transfer-online-runner`、`make test-online-runner`、`make test-platform`，业务套件为 `make test-online ONLINE_SUITE=transfer-relational-sql-etl`。

已归档结论如下。

- RustFS 前缀与整引擎实读已通过，但 PostgreSQL 目标写入曾返回 403，未形成 20 行成果或初始读权证明。该首败仍保留，不能按后续准备记录改判。
- MongoDB 原生任务失权时必须在领取前返回 `transfer_execution_authorization_denied`，读写和扫描均为零。
- SQL 源、500 列宽表和写入失败样本只签精确 `read`，检查账号最多持有浏览器期间的 `metadata_read`。禁止用 `public` 级读权覆盖新成果。
- Console 仅使用基础构造器和类型化参数，保存 `source.query` statement/parameters，不保存语言编辑器或前端拼接 SQL。Worker 每批两行，目标以物理回读核行集、金额、列序和类型。

### CSV／TSV 非法表头

两份单文件只做 basic 扫描和精确元数据授权。CSV 第二列为空、TSV 第二列与第一列重名时，专业 API 必须返回结构化列号和稳定错误码，详情页显示本地化提示。每次拒绝后核 PostgreSQL 目标表 OID 和完整哨兵数据与初始快照一致，任务删除并逐条核 404。正式入口为 `suite=transfer-delimited-headers` 或 `make test-online ONLINE_SUITE=transfer-delimited-headers`。证据由 `online-report.json`、浏览器报告、截图和 `summary.txt` 组成，本场景结论不外推到整套 SQL/血缘。

### RustFS 单对象导入

首期验证直属前缀读取、兄弟前缀拒读、撤权后原定位拒读，以及限时整引擎读取不越界。bounded snapshot 生成 PG 新表，Manager 预览核 9 列、20 行、金额 `33,880.00` 和 `DATE` 类型，同时核同 execution 初始 Grant、旁观者拒绝、源/目标撤权后的拒绝。自然到期只保留匹配历史，不补撤销。`rustfs-node-read.json` 和 `rustfs-orders.json` 绑定源码、Run、身份、扫描、任务、Grant、物理结果和清理状态。

### Manager 私有导入

| 主题 | 必须保留的结论 |
| --- | --- |
| Shapefile 私有导入 | 固定两点 ZIP，核 namespace/CPG、上传者持久 sync、Transfer execution、basic/deep 父子、PostGIS 全值/坐标/SRID 和资源树刷新。 |
| 读取隔离 | 非上传者目标写检查返回 403；临时授予隔离 PG `public` 的必要动作后，私有源保护仍返回 `data_protection_required`。两次拒绝均零行、零字节、无扫描，授权逐笔撤销。 |
| 初始使用权 | 授权终态后上传者可读，旁观者隐藏/拒读。撤权保留历史但详情/预览拒绝，失败仍按原 execution 清理。 |
| 对象上传 | CSV 与五成员 Shapefile 写入自有 MinIO，Meta 仅为指定对象签 15 分钟 `metadata_read`。撤权后目录为空、详情 404。 |
| 物理回读 | 独立核六对象的字节、SHA、大小、ETag、时间和 multi refs 精确组成。 |

`manager-private-import.json`、`manager-private-import-browser.json` 和 `manager-object-upload.json` 是最小物理与权限证据。[私有导入证据](../验收证据索引.md#manager-预览与私有导入历史证据)保留历史首败和未覆盖项。Monitor 导航竞态是独立 T3，不计入 Hosted 私有导入通过。

### 写入失败与证据边界

Doris/ClickHouse 各保留两类合成失败。真实 planner 只解析 `parent_locator + name`，拒绝 `target.locator`。原生约束拒绝末行时，前 1000 行可能已提交，连同哨兵共 1001 行；末行非法 JSON 时不新增，仅保留原哨兵。报告字段 `records_written=0` 不能代替物理回读。

每个 failed execution 独立 UUID，关闭自动扫描，核目标 Meta 前后未扫描。页面只显示稳定错误码、确定性列序/类型、`target_change_possible`、终态和执行号，不暴露原始错误、Runtime 正文或 checkpoint。v3 原生通过、Hosted 前置失败和实际进入 Provider 场景分开认定，清理不能抹掉业务首败。[写入与安全诊断门禁](../Owner补充门禁.md#关系型写入与安全诊断门禁)。

### ClickHouse 二进制传输

`Nullable(String)` 通过 `addp:type=bytes` 声明 bytes，样本包含 `4100FF42`、`4142`、空字节串、SQL NULL 和文本。源表精确授权后以批大小 2 写入 PG 新表，物理核 hex、字节长、空值和文本，撤 ClickHouse 源 Grant 后同 User 返回 403。`clickhouse-binary-roundtrip.json` 绑定批次、execution、物理值和清理结果。

### 字段级血缘验收

结构冻结、Tenant 过滤和 unavailable 规则以[字段级契约](../../addp数据血缘能力规范.md#61-字段级首期契约)为准。普通 User 仅持有必要的 Meta、Manager 和执行权限，不持有 Catalog 摘要权限。正式页面只发一次 `subject_kind=data_item&granularity=field` 请求，登录后出现 401/403/503 即失败，不能用手工整引擎扫描或目录摘要代替。

| 链路 | 长期判定 |
| --- | --- |
| MongoDB 来源 | 精确 Grant 前 Meta 404/Manager 403，签发后 200 且指纹一致，撤权后原址恢复 404/403。Mongo→PG 两轮保目标 ID，重启旧任务零读写、零扫描。 |
| MongoDB 节点 | 直属 Grant 只覆盖直属集合；兄弟库同名集合保持拒读。限时整引擎读取覆盖已批准范围，过期有匹配历史且不伪造撤销。 |
| ODS/DIM/DWD | 独立核父子执行、Tenant、Owner、三跳字段、行数、全类型和值。父不造边，第二轮不串第一轮。 |
| 结构演进 | 字段改名和 date→timestamp 后，当前图只保留根/unavailable；历史图保留旧 hash/证据，第三轮新边使用当次子证据。 |
| 多来源 SQL | 两个 `query.inputs` 的 CTE/JOIN/UNION ALL 输出 4 行，各源独立冻结，只有可证明字段边，不能用同名推断。 |
| 500 列宽表 | 两行两跳，目标采集约 1500 节点/1000 活跃边，目标三表 hash 和两次 execution 可对账。全图不传 limit，宽概览不要求同时读取 500 行。 |

### 扫描调用链与读取隔离

两 User 同 Tenant、同业务权限。上传者只读自己的对象上传 UUID；另一 User 只能读持久父和过滤树。私有导入允许 Transfer 父及直接 basic/deep 子，另一 User 的子详情、Monitor 详情、树和事件均 404，仅返回安全错误字段。详情与树必须一致，不得截断、重复、漏项或串 UUID。

`scan-trace-visibility.json`（`addp.scan-trace-visibility/v2`）是最小证据，绑定源码、Run、双方身份、父子 execution、可见节点和拒绝字段。该证据只证明读取隔离，不证明所有产品场景已 Hosted 验收。

### 性能采样口径

性能按几何和轻量页面分开采样。相同登录和 1500 节点/1000 边下，首、中、末字段记录真实点击至稳定帧，网络 `responseEnd` 与后处理分开，fit、聚焦和布局独立计时。排除搜索、定位和导航等待，不把 CPU 嵌套时间相加，也不设固定 SLA。

最小归档包括 `transfer-wide-native-focus.json`、`transfer-wide-native-render.json`、三份 `.cpuprofile` 及对应 Run。性能证据不能替代功能、权限、Hosted 或产品验收。[血缘证据](../验收证据索引.md#历史证据索引)。
