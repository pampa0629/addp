# ADDP Online 场景：Spark与HDFS消费验收

[返回同步与引擎消费](同步与引擎消费.md) · [返回测试与验收总入口](../../addp测试与验收规范.md)

清理前按本次 ID 核 Master 应用与 Worker 归属。各层按固定版本认定。[T4 准入、日志与退出](../T4-Online验收规范.md)

## Spark 查询取消与超时：原生 T2

`make test-common-spark-federation` 的 `query-cleanup` 用独占双集群、生产 HTTP、`PreparedDriver` 和 T2 身份／授权传输夹具。验运行中 DELETE、原请求绝对时限及 prepare 未 execute 到期。运行中用准入纯 SQL 读两行，凭 Worker 任务日志及 Executor 进程证已计算，禁 sleep／UDF 或放宽校验。

- **停止前。** 冻结 query ID、Master application ID、本地 Python／JVM 进程组及 Executor PID／启动时刻。远端取隔离 Worker 只读 `/proc` 及独占卷新鲜回执。
- **销毁前。** 核本地活动进程组、私有目录、远端活动 Executor 和活跃应用消失，核／内存分配归基线。同集群新查询读原精确值，另一集群原应用持续活跃并正常完成。分记 Worker 日志、应用工作目录及 Compose 零残留。
- **边界。** 停止后最多观测 30 秒。System IAM、页面取消、网络分区、写入中断及提交回滚另验，工作流停止协议待确认实施。[固定原生 T2 证据](../evidence/引擎与空间计算历史证据.md#查询取消超时及准备到期linux-arm64-原生-t2--2026-11-17)

## hdfs-spark-consumer-flow

**部署。** 手工 GitHub Hosted Linux x86_64，`scripts/test/online-hosted-hdfs-gate.sh` 管生命周期。Business 管 Hadoop、双 Spark Master／Worker、PG、MinIO 和 MySQL／Doris 扩展。System 登记并测通 HDFS storage、Spark general Engine 各自连接。

`scripts/utils/hosted-online.sh` 调根 `make build-images`，核镜像 ID、提交、容器及默认入口。真实 Worker 经宿主网络与回环，Develop／Runtime 对同一 execution。禁 `local[*]`、覆盖 command、原生 Workflow 或直调 Runtime 代正式执行。

### 目录与整引擎专项

手工选择 `native_case=hdfs-node-grants`。沿用同一套件、独占集群和 900 秒业务预算，只登记 HDFS 和 Spark。原场景不填该参数，仍走下方完整流程。两场独立核验，专项不跑页面、成果保存和双集群。

准备者与普通用户分离。准备进程逐轮检查引擎仅有一笔当前授权、接收人和回执，消费子进程先移除登记及授权凭据。普通用户只用正式 Meta、Manager、Develop 接口，System 按同一用户另核可见和可读。初扫后保存原定位，每轮结束用原定位复核。

| 唯一有效规则 | 正向与反向证据 |
| --- | --- |
| 整引擎 `metadata_read` | 四项可见，Manager 仅返回元数据，Spark 读取被拒 |
| `samples` 递归读取 | 签发后 Business 向自有 NameNode 新增 `samples/nested/later.csv`，再扫一次。三项直属和新增项可读，混入根文件被拒 |
| `samples` 直属读取 | 仅三项直属可读，嵌套及根文件不可见，混入嵌套文件被拒 |
| 整引擎限时读取 | 签发后在新目录创建 `after-root/later.csv` 并独立扫描。Manager 六项可读，Spark 分别以原根文件和新增文件执行。等待自然到期，先核拒读及 System 观察时间，再验证已过期响应和零撤销记录 |

前三笔分别精确撤销。每次失效后 Meta 列表为空，Manager 原定位返回 404，同一工作流重提须返回授权阶段的 `permission_denied`，无结果、输出或新 Spark Application。网络异常、通用失败和超时不计拒读。四次成功执行各核八节点、三格式每份 20 行合计 2100、Runtime 和 Worker。留存 `hdfs-node-grants.json` 的十二次独立执行、三次扫描和授权回执。失败时按本轮私有记录清理，退出核当前授权为零、Driver 退出及夹具销毁。

### 默认完整场景

**身份与授权（2026-11-03／04）。** System helper 分离登记、准备和消费。准备者经 `authorization-facts` 核 Meta 持久身份及完整边界，缺失、替换或不全即失败。消费前清登记／办理凭据。API／Console 同一普通 User，签前拒读，签后核过滤目录名称、类型、指纹，禁探无权目录或代读。

| 范围 | 要求 |
| --- | --- |
| 六项文件授权 | HDFS `samples/orders.csv`、`samples/orders.json`、`samples/orders.parquet`、`订单 100%.csv` 逐项以 Meta 的 `single_file_read` 签发精确 `read`。两次 MinIO 发布各自按[整表读取边界](../../authorization/数据项与组成授权.md)核对 `whole_table_read` 的指纹、Parquet 根与规则版本，用整表读摘要给该次成果签发精确 `read`。六项在签发前、签发后及撤权后均核对当前读取与元数据可见性。禁止用元数据摘要代替读取摘要，不授目录、桶或独立分片。 |
| PG／MySQL／Doris | 准备 User 十一项仅加 `meta.scan_task.execute/read`，helper 核十三项，消费权限保持。PG 初扫一次，MySQL／Doris 各首写、自动扫描后签两表精确 read。 |
| 消费 | 原十三项加 `develop.task.create`、`develop.task.update`，共十五项。每次以页面当前真实请求核 User／Tenant／权限，禁旧 Bearer、准备身份或放宽 401。授权回执绑定 Run／Tenant／User／Engine／Runtime，缺失或错配即失败，禁补扫、重发。 |

独立准备进程各做一次 HDFS 初扫、两次 MinIO 发布，消费预算扣已用等待。第二次发布前以无两类办理凭据的普通账号子进程取首次 Manager 基线，发布后核首成果保持，禁增发工作流。

逐批核原 Master Application、Worker 完成日志及 Driver 退出后原应用不活跃，禁取最新同名应用。

| 范围 | 断言 |
| --- | --- |
| HDFS 读取 | Meta deep、Manager 预览 CSV／JSON／Parquet 和中文百分号根文件。ResourceLocator 建八节点工作流，每格式 20 行、合计 2100，region 聚合一致。 |
| 双集群页面 | 单 Runtime 服务 A（7077／18080／18081）、B（7078／18082／18084），避开 Kafka Connect 18083 及个人集群。两端 `SPARK_LOCAL_IP=127.0.0.1`，`/proc/net/tcp{,6}` 核六监听。真实工作台与编辑器覆盖 A→B→A、并发、A 失败 B 成功、A 恢复。查询读已授权 PG 成果，单 SQL 工作流分区 `range` 聚合得四行。每批仅目标端新增 Application。[Spark 3.5 WebUI 实现](https://github.com/apache/spark/blob/v3.5.0/core/src/main/scala/org/apache/spark/ui/WebUI.scala#L130-L145) |
| 失败与回查 | 16 执行、12 批、2 预期失败，沿原预算。临时视图缺失／联邦缺列各核 `table_not_found`／`column_not_found`、共享面板及仅版本／阶段／原因的回执。保护兼缺列时核 Develop／Spark Driver 保护优先。留并发及双 Master 同时活跃证据，同批终态后逐一回查。 |
| MinIO Parquet | 两独立目录，核自动扫、`table/parquet/whole`、血缘、Manager 预览、下游 Spark、首成果保持及四种发布／复用。T2 另核 Magic Committer、footer 行数、空成果、同名桶 endpoint／凭据隔离与失败目录。只按 pending 取消已知 upload ID 并保兄弟上传。缺损记录判清理未核，空 multipart 列表不作证明。 |
| MySQL／Doris | 独占固定镜像、Doris 唯一初始化。Doris／Worker／Runtime 将 BE 公布名解析至当轮回环。普通 User 经 Develop 首建 Run ID 表，精确授权后覆盖／复用。五行核正负超安全 bigint、Decimal(38,18)、null／空串、emoji 尾随两空格及百字符。独立核原生值、表身份／DDL、零暂存表及 Meta 字段、Manager JSON／表格、Develop 首写／覆盖／复用，禁直调或手扫补证。 |

**页面。** 真实 label 选 samples、basic、force，核 checkbox、`catalog_paths: ['samples'] / force: true`、原执行、四项身份及预览。祖先可无 scan_status，禁从文案猜历史或增权、强制点击或改 DOM。中英／两初态、唯一载荷及 canonical `/develop/workflow?action=create` 登录路由沿 Console T1／T3 核 query 与登录等待。

**退出。** 释放 API 上下文，停应用留 Runtime 日志。独立进程重读私有凭据，按持久回执撤文件／表 Grant 并核隐藏／拒读，未知签发也清。先核 MySQL／Doris 目标已删，再凭 Runtime／registry 独立标签与 Business 归属清本轮容器、匿名卷、Runtime 镜像、Infra 及仓外凭据。缺页面或物理证据、清理失败均失败。

**入口与证据。** `make test-hdfs-online-runner`、`make test-online-runner`、平台 T0。MinIO 原生用 `make test-common-hdfs`，共享元数据 helper 按消费者回归。Hosted 前先跑同 Owner 门禁，再用 `make test-online ONLINE_SUITE=hdfs-spark-consumer-flow`。`make test-hdfs-online-runner HDFS_ONLINE_TEST_ARGS="-k <用例名>"` 仅定位，默认完整。保唯一 suite、标准服务及调度。

固定 [Hosted 41988116435／Job 127113623029](../evidence/引擎与空间计算历史证据.md#双集群与-sql-诊断-hosted) 覆盖 Linux x86_64 无 RPC 认证的 Standalone 双集群。ARM64 双集群、RPC 认证／HA、容量、跨重启恢复、JVM 超时后 Executor 即时清理另验。各扩展按固定 SHA 与当轮结果认定。
