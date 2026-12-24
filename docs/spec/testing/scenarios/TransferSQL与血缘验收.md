# ADDP Online 场景：Transfer SQL 与血缘验收

[返回同步与引擎消费](同步与引擎消费.md) · [T4 环境与清理](../T4-Online验收规范.md)

业务、页面、原生门禁和清理按固定版本及实际执行分记。整套 T4 依据作业汇总。

## Transfer 仅新增 MySQL 同步

永久 PostgreSQL／MySQL Engine Instance，专属 Fixture 管物理表。真实 Console User 选源表及目标库。正式精度分析将无声明精度的 PG `numeric` 映为保当前值的 MySQL `DECIMAL(6,2)`。水位及 upsert 键均用 `id`，`tie_breaker=[]`。

首轮页面自动读写 6 行。Fixture 改 `id=1`、加 `id=7` 后，从详情重跑仅读写 1 行。目标 7 行无重复键，首轮 `id=1` 不变，新增 `id=7`。按捕获 ID 删任务并核 404，退出删固定表及停两容器。首过前仅手工 `workflow_dispatch`。

## transfer-relational-sql-etl

手工 Hosted `ubuntu-24.04` x86_64，沿 `scripts/utils/hosted-online.sh`，独占 Infra、非默认 Tenant。System helper 建身份，独立 Provisioner 登记 PG／MongoDB／Doris／ClickHouse／MinIO／RustFS 后清 Token。消费 User 无 `system.engine.read/execute`，仅同 Tenant Meta 投影。Business 管自有容器、源目标及 tmpfs MinIO，禁调 System。库账号只读源，仅在指定 schema 创建／管理自有目标。

[RustFS 首败](https://github.com/pampa0629/addp/actions/runs/51212454595/job/158182253113)的前缀和整引擎实读已通过，后续 PostgreSQL 目标写入核验返回 403，未取得 20 行成果和初始读权证明。该隔离夹具的独立准备账号另需 `system.engine_access_grant.approve`，按[关系表写入授权](../../authorization/关系表写入授权.md)仅向本次普通用户签发隔离 PostgreSQL 的 `public` 建表、插入和快照替换所需的删表动作。单独确认删表授权，按原命令逐笔清理。初始读取与同源建表人维护权分列，后者不能代替读权。MongoDB 原生任务失权后必须在领取前返回 `transfer_execution_authorization_denied`，读写均为零，未触发扫描。

隔离准备者为执行用户逐表签发 PostgreSQL 的 SQL 源表、500 列宽表及两个写入失败样本源表的精确 `read`，核对普通用户目录中的唯一 DataItem 和签发指纹。禁止用 `public` 级读权覆盖 DIM、DWD 或新成果。独立配置检查账号仅在浏览器验收期间持有 SQL 源表的精确 `metadata_read`。退出时逐笔撤销并复核拒读或隐藏，准备中断也要清理。

Console 选源，固定 SQL 用基础构造器投影及两参数过滤，写 PG snapshot。无 MQL、语言下拉和高级编辑。仅存 `source.query` 的 statement／类型化 parameters，decimal 为字符串，映射只含投影字段。Worker 读写各 2 行，物理独立核行集、金额及列序。浏览器按 SQL 执行回执等待所属目标引擎的自动深扫成功，再查目标和血缘，禁止以手动整引擎扫描代替。

**共用准入与退出。** 先核 Transfer Security 投影、Manager 就绪、Worker 登记及同提交 preflight，失败则零建任务、零保护变更。ClickHouse 共享 240 秒，NETWORK_ERROR(210) 只在余量内等待，初始化部分写入禁重试。按已记录 ID 经正式入口删任务／核 404，各场景保留独立撤权及物理核验。业务容器、Infra／卷及凭据分核，身份／Engine 随平台库销毁，私有诊断随生命周期清。

确定性入口 `make test-transfer-online-runner`、`make test-online-runner`、`make test-platform`。业务 `make test-online ONLINE_SUITE=transfer-relational-sql-etl`，阶段和回执 schema 按 Runner 登记。

### CSV／TSV 非法表头

复用本套件的 Business MinIO、PostgreSQL 和普通 User。只对两份单文件样例 basic 扫描并签精确元数据 Grant。普通 User 分别提交覆盖导入，核 CSV 第 2 列为空、TSV 第 2 列与第 1 列重名。专业 API 必须返回结构化列号及稳定码，真实执行详情核本地化提示并保留截图。每次拒绝后单独查询 PostgreSQL 目标表 OID 和两行完整标记数据，须与初始快照一致。执行结束撤销两项 Grant、删除指定任务，物理夹具随本轮独占容器清理。

独立 Hosted 入口为 `online-t4-gates.yml` 的 `suite=transfer-delimited-headers`，业务入口为 `make test-online ONLINE_SUITE=transfer-delimited-headers`。沿用原部署、身份、精确范围和 CSV／TSV 断言，执行浏览器以同一普通 User 登录的两个详情页验证，断言成功后删除两条任务并逐个核实 404。验收证据为 `online-report.json`、`transfer-delimited-headers-browser.json`、两张详情截图及 `summary.txt`，分别核对业务断言、页面身份和执行号、设施清理。该入口的结论仅覆盖表头场景。原整套 SQL／血缘验收继续按原入口执行和出具报告。

### RustFS 单对象导入

准备者深扫 `addp-demo/tables/订单.parquet`。先只签 `tables` 直属前缀读取，新增 CSV、Parquet 及 `tables-other` 同名文件，验证原件和直属新增可读、兄弟前缀拒读。撤销后复验原定位拒读。随后只签 45 秒整引擎读取，签发后在新桶 `addp-later` 写入同键不同内容的 CSV 并单独扫描。普通用户经 Manager 读取两桶五项，逐项核原件字节及新增 GetObject。等自然到期，核过期历史无撤销，原定位全部 403，拒读期间 GetObject 不增加。记录在 `rustfs-node-read.json`。

准备者再对原订单签精确读 Grant，独立检查者走正式只读预检。普通 User 手动一次 bounded snapshot，核 PG 新表及 Manager 预览 9 列／20 行／金额 33,880.00，物理日期为 `DATE`。核同 execution 初始读 Grant、旁观拒绝和源／目标撤权后拒绝。

断言与撤权核齐即写 `rustfs-orders.json`（`addp.transfer-rustfs-orders/v1`），绑源码／Run／身份、扫描／任务／执行／Grant 及数据摘要／结果。后续失败仍上传，设施清理看作业汇总。

### Manager 私有导入

| 链路 | 关键断言与独立核验 |
| --- | --- |
| Shapefile 私有导入 | 实页上传固定两点 ZIP，核 namespace／CPG、当前 User 持久 sync、Transfer execution、自动 deep 和树刷新。`metadata_scan` 的 `basic_execution_id` 与 deep `execution_id` 均向 Meta 核深度、终态、共同父／Tenant／User／目标引擎。Business `manager-import` 独立核 PostGIS 全值／坐标／SRID。 |
| 读取隔离 | 用真实父子 UUID，绑定源码／Run／Tenant／User。非上传者先无目标写权启动原任务，须在目标写检查返回 403。仅在隔离 PG 的 public 范围临时按前述三项动作授予该用户快照替换所需写权，重新启动并核对本次写授权审计命令，须由私有源保护返回 `data_protection_required`，随后逐笔撤销。两次拒绝执行 UUID 不同，均须零行、零字节读写且未触发扫描，脱敏结论见 `manager-import-denials.json`。普通 User 直调 Inspect 拒绝，专业详情只给安全诊断。受理即记任务／execution，后续失败仍按 ID 清理。 |
| 初始使用权 | 授权终态后重开 namespace，上传者实读两点，旁观者隐藏／拒读。准备者仅查当次唯一 `task_production` until_revoked read 历史，核接收方／边界。撤后历史保持、目录隐藏／预览拒绝，页面失败也沿原执行撤已签 Grant。 |
| 对象上传 | 同 User 经 `/uploads` 写 CSV＋五成员 Shapefile 至自有 MinIO，真实 Meta UUID 核 source=manager、原 User／Tenant／Engine、deep 及直接上传。自动扫后目录空，仅给 `transfer-upload/upload-check.csv`、`transfer-upload/points.shp` 签 15 分钟 metadata_read，结构同身份且消费权限不变。撤后目录空、详情 404，部分失败仍清。 |
| 物理原件 | 独立读六对象全字节／SHA／大小／ETag／时间。CSV 大小为相等正整数，时间同一时刻、ETag 原样。Shapefile 单一 multi，大小为五成员之和且 refs 精确，源随 tmpfs 销毁。 |

`manager-private-import.json`（`addp.manager-private-import/v4`／`addp.manager-private-import-browser/v1`）及 `manager-object-upload.json`（`addp.manager-object-upload/v2`）绑身份、授权及物理。刷新／Monitor 导航竞态另沿嵌入式 T3，Hosted 独立验收。[私有导入证据](../验收证据索引.md#manager-预览与私有导入历史证据)

### 写入失败与证据边界

Doris／ClickHouse 各两合成失败，用同普通 User／Tenant、隔离固定镜像和随机回环目标。Doris 唯一 FE／BE、严格写入及分区限制，ClickHouse CHECK。四份 Python 配置经真实 Go planner 纯解析，写 `parent_locator + name`，拒 `target.locator`。

| 1001 行显式顺序同批 | 实际副作用 |
| --- | --- |
| 原生约束拒末行 | 前 1000 行已提交，含原哨兵共 1001 行。 |
| 末行非法 JSON | 本批无新增，仅原哨兵 1 行。 |

四任务 failed、各自 UUID，关自动扫，目标 Meta 前后未扫。`records_written=0` 为报告字段，副作用按物理回读。实页核安全原因码、可确定列序／类型、target_change_possible、终态、执行号和截图，禁原 error_msg／Runtime 正文／checkpoint。提交标记归 Native T2。

[写入与安全诊断门禁](../Owner补充门禁.md#关系型写入与安全诊断门禁) · [历史证据](../验收证据索引.md#addp-验收证据索引)。v3 原生通过、Hosted 前置失败和实际进入四 Provider 场景分别认定，清理不关闭业务首败。

### ClickHouse 二进制传输

`Nullable(String)` 经 `addp:type=bytes` 声明 bytes。四样本 `4100FF42`、`4142`、空字节串、SQL NULL，另配文本。准备者正式扫 PG／ClickHouse 精确源，只签两表 read。普通 User 经目录／Gateway 手动 bounded snapshot，批大小 2、映射新 PG 表。同 UUID 核发起人、首次 attempt、起止和两批各 2 行。

Business 按 ID 核 hex、字节长、空值、文本及 PG 可空 BYTEA。按共用要求删任务核 404，撤 ClickHouse 源 Grant 后同 User 读 403，自有设施另清。`clickhouse-binary-roundtrip.json` 绑源码／Run／User／Tenant、扫描／Grant／execution、批次／物理／清理。取证先于私有导入、血缘及写入失败，失败目标保持未扫。

### 字段级血缘验收

结构冻结、Tenant 过滤及 unavailable 沿[字段级契约](../../addp数据血缘能力规范.md#61-字段级首期契约)。普通 User 有 `meta.lineage.read`／`manager.data_item.read`／`manager.content.read`，无 `catalog.entry.read`。编排仅补 Develop／Orchestrator 任务 CRUD／执行、Develop 数据读写、Monitor 读及 System 执行授权。

**MongoDB 来源。** 准备者精确扫 `transfer_fixture.activities`，System 核身份。`ExactRecordGrants` 签前同路径 Meta 404／Manager 403，签后 200、指纹与 Grant 一致并记时。用本次独占扫描登记的 ID 固定 Manager 集合预览地址，获权后逐一核对三个文档的 ID 与状态，撤权后复访原址。System 当前读取裁决单独留验。Mongo→PG 两轮各 3 行，撤后恢复 404／403，重启原传输须零读写／扫描。部分签发或后续失败均清，`mongodb-source-access.json` 自完整 suite v17 留证。SQL ETL／Continuous 同级项、祖先、扫描时间／深度／状态／统计限当轮 `addp_online` 正式只读事务，原值仅内存，拒绝用原普通 User API 取证。

**MongoDB 节点。** 原精确 Grant 撤销且原任务拒读后，独占夹具在两个数据库用同名集合、不同文档核范围。仅授 `transfer_fixture` 直属读取，验证已有和签后新增集合，兄弟库同名集合保持 Meta 404、Manager 403。撤销后逐项拒读。再仅授限时递归整引擎读取，核两库已有集合及签后在兄弟库新增的集合。自然到期须有匹配的到期历史、无撤销、无当前关系。逐项复访原址并重启原任务，核新执行 ID、拒读、零读写且无扫描。各阶段在 `mongodb-source-access.json` 的 `node_grants` 记录扫描、实际预览与拒读结果。

**目标许可。** 三表各核扫描／DataItem，普通 User 签前精确目录 404。准备者签单表 read 后核原 ID／指纹，依赖链结束再撤，逐表核许可 403、目录 404、Manager 预览 403。

| 目标 | 扫描、读取与回执 |
| --- | --- |
| `public.addp_online_transfer_mongodb_ods` | 首轮自动 deep 后，以父子执行／Tenant／引擎和窗口只读核 DataItem。两轮核六映射，`mongodb-source-access.json` v3 分记源与目标。 |
| `public.addp_online_transfer_dim_activity` | 初始扫描。单步编排使 Develop 受控只读，核父子、空表 `activity_id` 及零行。`dim-table-access.json` 留授权、编排和撤权。 |
| `public.addp_online_transfer_dwd_activity` | 同次初始深扫，编排核三子执行、DIM 3／DWD 2 行及字段／资源血缘。`dwd-table-access.json` 保失败前已取事实。 |

| 链路 | 必须独立核对的事实 |
| --- | --- |
| 原生表／SQL | 字段改名、decimal 转换、同目标 replace 更新映射、两跳搬运。成功 execution 自动采集，精确字段／结构、direct／derived、旧边闭合且不串字段。可完整证明的单来源 SQL 记映射，opaque／unresolved／证据不全保持 unavailable，禁造同名来源。 |
| Mongo→ODS | 原生只读集合经透明 MQL `$project` 六映射，冻结 `title.date`、`title.level`、`leader.personid`、`leader.userInfo.nickName`，别名只供后续映射。原任务两轮保目标 ID，仅最新执行边活跃，禁手扫／collect。独立核六列全行，实页跨引擎来源、日期／昵称切换。 |
| 编排 ODS→DIM→DWD | 预建／扫空 DIM、DWD，同编排两轮 Transfer／DIM relation／DWD JOIN。每轮三子与父、Owner／任务绑定，日期三跳、昵称 direct、强度 derived。Develop 安全 DTO 只取资源／顶层 outputs／行数，operations／schema_snapshot 不从此取，字段 hash 取 Meta，URI 无选择器 item_id。独立核 DIM 3／DWD 2 行及全类型和值，父不造边、二轮不串首轮。 |
| 真实结构演进 | DWD `person_nickname`→`person_display_name`、`activity_date` date→timestamp without time zone。原普通用户凭现有单表读取授权，仅按已核对的 DWD `item_id` 深度刷新。刷新后、重写前四个当前图均 unavailable、只有根，旧字段 404。旧 hash＋第二轮父完成时刻的历史图保原字段、direct 日期及原证据，DWD 边第三轮前 stale、后 closed。第三次仅用当次子证据，新日期 derived，源／ODS／DIM hash 与 ID 保持。独立核新列、timestamp、全行，v5 保两代结构。 |
| 多来源 SQL | 原生源与已 replace 映射表提供两个 `query.inputs`，真实 CTE／JOIN／UNION ALL 出 4 行。各源独立冻结，多值来源精确 derived，纯 JOIN／筛选不出字段值边。三层结构、目标全值和列序一致。 |
| 500 列宽表 | 2 行两跳，只初扫源，目标自动扫及采集 1500 节点／1000 活跃边，三表 hash、两次 execution。两目标各 500 非空 bigint，独立全行多重集合。整图不传 limit。四表内 fit 可读，宽概览无需同时读 500 行，字段聚焦至少 11px。 |

**证据投影。** User 图限端点／hash／状态／执行摘要，无转换或任意 evidence。自有平台库只读核 direct／derived，绑 User／Tenant、两端字段／hash／execution 与同一不可变 observation，历史加 as_of。User API 另行取证，禁公开配置／样本。

**页面。** 正式登录核 User／Tenant 后监听业务错误，登录前 refresh401 单列，之后 401／403／503 即失败。Manager iframe 仅一次 `subject_kind=data_item&granularity=field` 整表请求，本地聚焦、零 Catalog 摘要。禁 collect／手扫，namespace 锁致扫描成功但目标不入库仍失败。820×667 三跳 fit 核字段齐全，卡片左／下各移 30px，真实绘制帧端点误差 ≤2px。核搜索、折展、布局及全屏往返。

**物理与退出。** MongoDB7／PG 用独占 tmpfs、源只读账号，等正式 PID1 mongod 再认证 ping，有界等待、初始化一次。[官方入口](https://github.com/docker-library/mongo/blob/master/7.0/docker-entrypoint.sh)的临时实例仅证准备。浏览器及多源链后核 ODS／DIM／DWD／多源／宽表全行和类型，页面不提前调 oracle。按归属删 Run 命名的 Transfer／Develop／编排定义并核 404，清源／六目标和共用设施。

首个图差异仅留脱敏项／字段、首末节点边／转换枚举／UUID／过滤标志及预期集，数组各 ≤100。禁原响应、表达式或样本，收敛／超时更新终态。

#### 扫描调用链与读取隔离

两 User 同 Tenant、同业务权限。上传者读对象上传同 Meta UUID，Monitor 树仅扫描根；私有导入可读 Transfer 父及直接 basic／deep 两子。另一 User 可读持久父及过滤树，各一次性子的 Meta 详情、Monitor 详情／树／事件均 404，仅错误字段。详情／树一致，禁截断、重复、漏项或串 UUID。

两链均过才写 `scan-trace-visibility.json`（`addp.scan-trace-visibility/v2`），绑源码／Run／双方身份及权限、父子、可见节点、拒绝状态／字段，限安全 DTO 最小投影。

#### 性能采样口径

几何与轻量性能分页面，同登录及 1500 节点／1000 边，每页只加载一次，轻量页禁详细 Canvas 观察器。首／中／末字段计真实点击至 ≥11px 居中后首个稳定帧，留 CPU 剖面。初绘从切字段级开始，Resource Timing `responseEnd` 分网络／后处理。布局计点击至重新可用后稳定帧，以实际可见绘制结束，fit 与 11px 聚焦口径独立。

聚焦归档 `transfer-wide-native-focus.json` 和三份 `.cpuprofile`，初绘／布局归档 `transfer-wide-native-render.json`、`transfer-wide-initial.cpuprofile`、`transfer-wide-layout.cpuprofile`。排搜索、Playwright 定位及导航等待，含轻探针／CPU 开销。端到端、轻量、几何和本地夹具分计，CPU 嵌套不相加，采样总长及点击耗时独立。无固定 SLA。[血缘证据](../验收证据索引.md#历史证据索引)
