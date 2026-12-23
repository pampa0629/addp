# ADDP Owner 补充门禁

[返回测试与验收总入口](../addp测试与验收规范.md)

按 Owner 选门禁，`make test-changed` 选路见 CI 规范。隔离身份、来源和资源，成败均按归属清理，记录首败。各层只认实际取证项。`make test-online-runner` 只验编排，Hosted 另验。

[T0–T3 测试规范](T0-T3测试规范.md) · [T4 Online 验收规范](T4-Online验收规范.md) · [CI 与交付规范](CI与交付规范.md)

| 门禁类别 | 文内入口 |
| --- | --- |
| Runtime 与原生转换 | [Model3D](#model3d-runtime-确定性门禁)、[Manager Raster Mosaic](#manager-raster-mosaic-原生-runtime-门禁)、[SuperMap](#supermap-runtime-确定性门禁)、[GeoPython](#geopython-runtime-确定性门禁)、[Document 原生转换门禁](#document-原生转换门禁) |
| 基础设施与数据引擎 | [FTP／显式 FTPS](#ftp显式-ftps-准入门禁)、[Business Redis](#business-redis-门禁)、[Elasticsearch](#elasticsearch-门禁)、[Redis 键值数据集门禁](#redis-键值数据集门禁)、[平台指标设施独占门禁](#平台指标设施独占门禁)、[Spark 联邦查询技术准入](#spark-联邦查询技术准入)、[Spark 数据发布门禁](#spark-数据发布门禁)、[关系型写入与安全诊断门禁](#关系型写入与安全诊断门禁)、[Oracle 原生类型与空间门禁](#oracle-原生类型与空间门禁) |
| Owner 数据、安全与界面 | [Meta 扫描与结果归属门禁](#meta-扫描与结果归属门禁)、[Security 治理与识别门禁](#security-治理与识别门禁)、[业务图双引擎领域验收](#业务图双引擎领域验收)、[Graph/Cleanup 执行管理最小验证矩阵](Graph与Cleanup门禁.md#graphcleanup-执行管理最小验证矩阵)、[Manager 预览浏览器门禁](#manager-预览浏览器门禁)、[Manager 快显回归与基准验证](#manager-快显回归与基准验证)、[租户执行过程事件门禁](#租户执行过程事件门禁)、[保护投影与执行诊断门禁](#保护投影与执行诊断门禁) |

## Graph/Cleanup 执行管理最小验证矩阵

[执行矩阵](Graph与Cleanup门禁.md) · <a id="c2父关闭子领取与未领取拒绝子矩阵"></a>[父关闭与子领取](Graph与Cleanup门禁.md#c2父关闭子领取与未领取拒绝子矩阵) · <a id="c5协调关闭安全展示子矩阵"></a>[协调关闭的安全展示](Graph与Cleanup门禁.md#c5协调关闭安全展示子矩阵)

## FTP／显式 FTPS 准入门禁

| 入口 | 必验 |
| --- | --- |
| `make test-common-ftp-unit` | 连接事实、账号根、规范路径、TLS、取消、种子／忽略目录、临时归属及 T2 登记。 |
| `make test-common-ftp` | 固定 Business SFTPGo，私有 CA、随机密码、内外一致的回环被动端口。Linux ARM64／amd64 同入口。验 FTP 与显式 FTPS、只读权限、NLST＋MLST 完整目录、中文／空格／百分号原名、REST Range、PASV 及会话隔离。Parquet 核实际 Range 次数和完整行数。 |
| `make test-ftp-online-runner` | [普通 User 消费 T4](scenarios/文件来源与模型消费验收.md#ftp-普通-user-消费ftp-consumer-flow) 的编排。 |

初建和同卷重建都须按时收到 `220`。仅欢迎前可等连接拒绝、重置、超时或 EOF，协议拒绝、进程退出及后续 TLS／认证／目录错误立即失败。欢迎 EOF 与内容 EOF 分判。同卷重建 EOF 已复现修复，`48a28fbd4` 的 `39373761312` 两架构通过，仅证镜像和协议准入。

连接失败只公开阶段、协议码和脱敏类别。`readiness-initial.json`／`readiness-recreated.json` 仅留阶段、类别和固定日志计数。清理前按 owner 标签私存末 200 行为 `server-final-<index>.log`，`server-final.json` 只报 sender／level 计数或不可用。原文、stderr、路径、身份与凭据私存，取证失败仍清理。

## Business Redis 门禁

- `make test-business-config` 验脚本、固定镜像、回环端口避让与重启复用。
- `make test-business-redis` 验 ACL、string／hash／list／set／zset／stream、TTL、二进制键值、大整数文本、幂等、类型冲突和 AOF 重启持久化。[共用夹具](#redis-键值数据集门禁)
- `ADDP_T2_OWNED_SERVICES` 供 `make test-integration` 和 `release-and-t2-gates.yml` 自动发现，业务引擎插件与 Meta／Manager／Develop 消费另验。

## Elasticsearch 门禁

| 入口 | 必验 |
| --- | --- |
| `make test-common-elasticsearch-unit` | 受限 DSL、精确 ReadSet、HTTPS CA／认证、PIT 部分失败／取消清理、通用预览。 |
| `make test-common-elasticsearch` | 固定镜像的只读用户和幂等样例，核 Common／Manager／Meta；沿根集成及 Release 登记。 |
| `make test-online ONLINE_SUITE=elasticsearch-consumer-flow` | 仅手工 Hosted Ubuntu x86_64，非默认 Tenant。独立登记后移除凭据，普通 User 无设施管理权。按请求核目录、Meta、Manager、Develop 权限。详见[部署与业务链](../../../business/README.md#elasticsearch)。 |

每阶段仅一笔 service 根递归 read，禁精确项补权。核 Meta 重扫身份、25 条文档、空索引、DSL、long／nested／来源投影／排序及同身份 Console。签发后新建普通索引，对照源端实物核隐藏索引、系统索引和别名排除。撤权、自然到期各按同一定位符前后核 Manager、Develop、System 与历史，当前授权归零。失败仍清理，身份、页面、截图或清理缺证即失败。

## Model3D Runtime 确定性门禁

- `make test-model3d-workflow` 用受控 converter 核 DAE／3DS 引用与动画边界、GLB 自包含、PNG／JPEG 解码、失败不发布或替换、下载完整性、私有隔离和损坏缓存拒绝。支持已准备的 `MODEL3D_WORKFLOW_PYTHON`。Linux／macOS 共用 IfcConvert 清单和 Cargo.lock，生命周期沿 `make test-dev-lifecycle`，Python 依赖和共享输入沿现有聚合登记。
- 最终 Runtime 镜像须经正式 operator 将 Business 压缩 OSGB 转成 GLB 并验产物。builder 测试、最终镜像 `--help` 与受控 runner 各按自身范围认定。
- Manager 模型 T4 核正式镜像与默认入口，禁用开发 wrapper，按当次标签清理。DAE／3DS／IFC／单体 OSGB／SKP 分别认定。SKP 自有英寸三角形、两个实例及内嵌彩色 PNG 须核米制尺寸、位移、贴图、缓存和血缘，Meta 只登记格式。[模型 T4](scenarios/Manager文件与预览.md#manager-internal-artifact-lineage)

## Redis 键值数据集门禁

`make test-common-redis` 与 `make test-business-redis` 共用 `redis-owned-fixture.sh`，固定镜像、独占卷、随机密码和回环端口，成败清容器／卷／网络。`ADDP_T2_LIFECYCLE_SCRIPT` 须命中实际 Compose 启停及输入，沿已有 Release／T2 发现。

| 层级／入口 | 必验 |
| --- | --- |
| T1 `make test-common-redis-unit` | 配置、认证、取消、TLS、规范键名、RESP 解码前预算、原生读取及 Manager 保护。 |
| T2 `make test-common-redis` | Common ACL／样本预算／精度／stream 重复字段，System 加密脱敏，Meta 单 keyspace 身份、退役逐 key 目录、重扫稳定／失败留目录，Manager 原生预览。 |
| Manager T3 | `data_type=key_value` 浏览／详情、二进制、大整数、score 文本、stream 字段序。 |
| T4 `make test-online ONLINE_SUITE=redis-consumer-flow` | System server→keyspace、Meta 重扫稳定 DataItem、九种原生预览、page=2 拒绝及同 User／Tenant 的真实 Console、截图与报告。 |

`redis-hosted-t4` 只手工触发。用 tmpfs、独立登记者和授权办理人，普通 User 不增权限。扫描后先核不可见、拒读。持久记录请求 ID，凭 Meta 独立读取摘要签发唯一 keyspace read，消费前移除登记、签发凭据。单项验收结束按原请求撤权，核不可见、拒读。已取原定位符时还须复核 Manager 列表、续页、详情均为 403，写 `redis-cleanup.json`。原单项撤权通过后，分别只授一笔递归 server read，验证主动撤权和自然到期。独占夹具在首次签发后新增一键，Manager 仍用原 keyspace，逐键核十个原生样本。两次失权都要核元数据隐藏、列表、实际续页及新旧键详情拒读。到期用历史记录核对时间和未撤销状态。证据写 `redis-node-read.json`。[业务 Redis](../../../business/README.md#business-redis)

双域纳管、主机关联、HTTP SD、采样、Console 和清理另走[平台指标设施独占门禁](#平台指标设施独占门禁)。

## Meta 扫描与结果归属门禁

`make test-module MODULE=meta` 发现 API T1／前端 T3，`make test-meta-postgres` 验真实持久化。[专业执行读取契约](../tasks/执行监控.md#meta-专业执行读取与响应)

| 专项 | 独有断言 |
| --- | --- |
| `TestMetaScanExecutionReadAgainstPostgres` | 直接 HTTP 核 Owner Permission、OAuth User、本人一次性执行、缺发起人、同 Tenant 他人、跨 Tenant／模块／类型、已删定义、分页总数及 404。TaskProvider 核专用 Client／机器 Permission／他人执行，历史 T4 不覆盖完整矩阵。 |
| `TestMosaicScanWholeResultAgainstPostgres` | 父运行保持 running，在原 lease／预算内等精确扫描、唯一 whole 输出，不公开 manifest。扫描失败／超时／取消、读取拒绝、错目标／manifest、缺 item／fingerprint、截止和旧 lease 均取证。Manager 用 `make test-manager-backend`／`make test-manager-postgres` 的 `TestIntegrationPostgresManagerMosaicWholeResultLifecycle`。 |
| Mosaic 来源与存储 | 核专用 Client／Permission、跨租户、父子／attempt／目标／父 lease、闭合响应、S3／NFS 树身份和旧事实拒绝。回执与终态原子保存。PG 事务清 Common 三表并用 `execution.EnsureStore` 迁移，回滚核原 OID；半套主体须由真实约束拒绝。 |
| Develop 产物自动扫描 | 同 HTTP／PG 夹具核权限、父执行／产物、同租户原发起人可读、他人列表不增，拒错来源／类型／状态／主体／目标和自报授权，失败不落子记录，DTO 无配置／授权。Develop T1 验先持久产物再提交父 UUID，保存或父状态失败不发请求。 |
| `TestPreciseCatalogScanAgainstPostgres` | 冻结完整 locator，非法或跨引擎返回本地化 400 且不落记录。核 JSON／去重锁、表／集合／图／叶子／file-object；局部成败不改祖先或兄弟项，完整范围可清缺失项，点号不截断，空目标不退回全引擎。 |
| `TestPreciseNativePostgresScanAgainstPostgres` | 源只读角色扫 A，禁父级 ListChildren，B／父事实不变；不可读 B、缺目标或撤销 schema USAGE 均拒绝。Common `TestIntegrationPostgresCatalogPreciseReadOnly` 核单次目标查询、轻量摘要／主键详情和 NotFound。 |

表格 Provider 用 `GetTable`，不做父级 `findTableInfo` 枚举。PostgreSQL／MySQL／Oracle／ClickHouse／Doris／TiDB／OceanBase 按目标名谓词；T1 核四类原生 SQL 的绑定、谓词、源过滤及错误，解析不读字段、目标缺失不进详情。PostgreSQL T2 只认证该实源。

共享 Client 与用例沿 `make test-go` 和 `make test-execution-fixtures`，接口变化核两模块 Swagger 与 `make test-authorization`。真实身份／Gateway／Worker 沿 `orchestrator-execution`、`raster-workflow`，容量用 `raster-workflow-capacity`。既有 Develop Raster 仅验扫描与专业读取；当前资源授权、撤权后 Worker 重核、metadata 可见性和完整权限闭环另验。[Meta 专业读取证据](evidence/资源读取与预览历史证据.md#meta-专业扫描读取--t4) · [证据索引][doc2]

### 用户血缘可见性

Meta T1／`make test-meta-postgres` 的 `TestUserLineageVisibilityAgainstPostgres` 核方向、深度、字段和结构快照的 `permission_filtered`。隐藏桥不穿越或转旁系，隐藏节点、边及证据不输出、不计邻居或 truncated；当前及历史撤权生效，他租户／已删／时态范围外关系不触发，机器事实不变。`make test-common-frontend` 核标记，`make test-manager-frontend` 核过滤与截断、失败清空、局部展开。PG Online runner 仅验编排，新 T4 单独确认。

### 血缘采集器回归

Develop／Meta Go 与 PG 核部分提交后失败、批量裁剪已提交子集／未知／未执行／无关输入、失败终态、延迟扫描、重复通知与 replace 时态。`raster-workflow` 核实际部分失败产物的扫描与血缘。

`make test-meta-postgres` 核超过 500 条的同创建时间 keyset、幂等、单条隔离、轮内新增、游标后迟到成功下一轮处理、取消及已关闭关系不复活。Transfer PG 另验三种查询输入（含仅筛选来源）、改名／类型转换及完整物理行。[血缘采集器证据](验收证据索引.md#血缘采集器历史证据)

## 平台指标设施独占门禁

| 入口 | 必验与范围 |
| --- | --- |
| `make test-monitor-redis-source-unit`／`make test-monitor-redis-source` | 配置 T1／真实协议 T2。用 `redis-owned-fixture.sh`、`common-redis-contract.sh --monitor-only`、Redis 7.2.13 与 Business 样例。 |
| `make test-monitor-metrics-config` | 无设施的配置与部署意图 T1。docker／launchctl／lsof／ps 取替身，ps 只读声明快照。验先发布后停服、发布失败零停止、精确范围和 8／10 秒期限。真实 PID／后代／工作区、可选观测故障不阻核心 Infra 由 `make test-dev-lifecycle` 验证。 |
| `make test-monitor-metrics` | 本地默认串行全量。[CI 选组](CI作业选择与专项预算.md#monitor-与缓存夹具)按 [Release／T2 矩阵](../../../.github/workflows/release-and-t2-gates.yml)独占 Linux Runner，各 20 分钟，`fail-fast: false`。`Monitor metrics infrastructure` 汇总时已选项失败、取消或跳过均不通过。 |
| 正式身份 T4 | `platform-node-metrics` 选 `node_metrics_case=redis-engine-admission`，见[Redis 平台采集场景][doc1]。 |

定向例 `make test-monitor-metrics MONITOR_METRICS_TEST_ARGS=--case=directory-publication`。按 case 独占固定镜像、项目及卷，使用随机回环端口、临时 CA；涉及采集时自建 Prometheus、来源及私有 TLS 转发。窗口、新鲜度和时限见[运行观测规范](../addp平台运行观测规范.md)。共享传输可重测，领域用例按现行分组。

| case／领域 | 独有断言与限制 |
| --- | --- |
| Redis 专业来源 | 当次创建和删除两类账号，验认证和固定 INFO，拒业务读写／扫描／管理，停用或清权后旧连接拒绝，原 reader 与键保留。一字节逻辑 maxmemory＋小 SET 验 OOM 后还原。另核 mTLS、缺证／错用途、只读 Docker 发现、账号重启持久化及恢复／清权。[历史范围](evidence/Monitor采集来源与引擎指标历史证据.md#redis-账号持久化与来源生命周期2026-11-01) |
| `--case=directory-publication` | T1 只选 `MetricsDeploymentConfigTest`，其余 case 用完整配置测试。固定 PG 镜像改 Bash 入口，仅用随机临时普通文件及无额外能力的只读容器，限制 CPU／内存／进程，屏蔽 VOLUME，无匿名卷、DB、认证配置或端口。正反枚举沿 `scripts/test/directory-publication-probe.py`，首读失败即失败；可仓外独立复现，仓库仍走根入口。 |
| `--case=postgres-source` | 独占 `postgres_data` 核同容器重启后账号／函数／认证保留、源恢复、新 StartedAt 与健康服务不被操作。目录认证先删除本轮容器／卷再建隔离库，退出 `down --volumes`。探针私有构建限 180 秒，失败不用遗留文件；Go `-test.timeout=30s` 与外层 45 秒分开，采样和 Job 预算不变。 |
| `--case=http-quality` | SDK／HTTP SD／mTLS／Prometheus、查询及告警必须实跑，Trace 独立认定。[T0–T3 HTTP 质量](T0-T3测试规范.md#http-质量来源与页面) |
| `--case=process-alerts` | 三进程匹配身份与端点。65 秒内 CPU 一分钟窗至少四样本并覆盖分钟前边界。RSS 首样本不代 CPU，两样本间隔不足 15 秒等第三点。Go 270 秒、单阶段 100 秒、二进制 300 秒、来源寿命 8 分钟。无舍入、额外重试或换阈值。 |
| 压力与通知 | 非 root、自有来源总计 0.25 CPU／128 MiB。单 Worker 先测空闲，施加有界 CPU 并实际触达 24 MiB 匿名内存，180 秒内释放。规则后等完整 CPU 窗，先实证 RSS 释放，再由自然采样恢复同一事件；两对等源不误触发。回环 TLS 核原文 HMAC、首 503 后同一投递重试、opened／resolved 与持久事件一致，旧日志订阅无新增类别。清控制文件、进程、DB 与设施。System 受控身份只计 T2，个人环境与通知群排除。 |
| `--case=host-resources` | 验 SD、主机／受限来源、中心恢复、总览和告警。一个 Backend 和两个 Worker 各有独立身份／启动／端点，依次停止 Backend 与一 Worker 后即时值清空，另一 Worker 数据保持。正式登记绑定、多 Worker 业务与原生 macOS 拓扑另验。 |
| `--case=cgroup-source` | 显式选择自身 cgroup v2，三个 SDK 与独立内核对照 CPU／内存原始量。共享组只证明该层级。 |
| 共享传输／受限层 | 转发模板核 OAuth、固定 SD 路径／方法／参数、匿名拒绝、mTLS、周期／超时／样本超限、断开恢复及 SIGKILL 后 WAL 重放。受限层核八采集器及逐 CPU 调度计数、Engine CPU／内存／内核、异 PID／挂载／网络空间磁盘快照、关闭文件系统／网络采集、五项磁盘值与设备趋势、唯一 SD 及新鲜恢复。macOS 仅 Desktop VM、Linux CI 仅受限层；完整 Linux 节点、容量、全授权／埋点及七天物理留存另验。 |

**目录认证取证**。同一只读挂载先核普通文件原子替换及 HBA 内容原样；前置失败即停止。两组文件同进程、两目录、正反枚举，握手后替换，枚举前后各观察一秒，校验同 PID、单调时间与阶段。诊断窗口不能代验认证。物理发布成功后才记录新 HBA 版本并读回／重载；读回失败不以旧版恢复。诊断仅公开匹配性、元数据、只读挂载和错误类别，首败、清理错误分列，HBA、SQL、凭据与 stderr 留私有。

## Manager Raster Mosaic 原生 Runtime 门禁

`make test-raster-mosaic-runtime` 核瓦片渲染、真实 GDAL／COG、NumPy、坐标系及瓦片输出，由 `make test-module MODULE=manager` 发现。Platform Job 用 Python 3.12 和匹配 GDAL。共享绑定失效／重建、环境隔离和停止归属沿 `make test-dev-lifecycle`，涉及共享入口同时验 `make test-geopython-workflow`。

## Security 治理与识别门禁

`make test-module MODULE=security` 发现 Go、前端及 PostgreSQL。`TestEnrollmentLifecycleAgainstPostgres` 与 SQLite 共用子串转义断言，并核引擎／状态交集、分页、租户隔离、有效期起止及退出。银行卡号 T1 验元数据正例、模糊名称／非字符串反例及发现后四 Owner 规则。受控 T3 核同步投影的到期提示、日期、重新发现及服务端筛选／重置。API 字段与参数核 Swagger 和路由覆盖。

## 业务图双引擎领域验收

- **实际领域 T2**。`make test-common-neo4j`／`make test-common-falkordb` 用各自独占容器核显式目标、实体／关系、原生唯一约束、构建审核、展开、无向最短路、全文字段隔离、外部索引保留、managed 按本体重建及知识服务。FalkorDB 同 label 索引可合并定义，搜索须按定义字段判定，不能只比数量。Develop PreparedGraphQuery 独立验收。
- **保护**。Graph T1 用正式 Router／非默认 Tenant 普通 User，核未同步／纳管、匿名知识服务拒绝及跨租户不取连接；HTTP 屏障保持到响应序列化，旧 Context 随后失效。双引擎 T2 覆盖浏览／搜索／展开／路径／约束／推导／分析／空间同步／知识服务与返回标识写入拒绝。Security 独立 `graph_read` 无原值豁免，`TestEnrollmentLifecycleAgainstPostgres` 验 Owner 补齐、到期不续期、releasing／released 不复活、幂等，Common 存储含 graph。
- **迁移**。`make test-system-iam-postgres SYSTEM_IAM_POSTGRES_TEST_ARGS="--package migration --test graph-protection-runtime"` 核 000218。JSONB 目标保真、唯一性、退役字段、回滚、构建并发沿 Common PG；`COMMON_POSTGRES_TEST_ARGS="--test graph"` 仅为分组，三个 Common T2 登记 Graph 输入。
- **真实链路**。沿 `make test-security-online-runner` 与既有 Hosted。三项 Security profile 核 Graph Ready 及第五个期限／同步回执，原四字段出口单列，Graph 不记为属性脱敏；`security-transfer-protection` 保持 `-all`。普通 User／Console／Gateway／Copilot 须实跑，System 源授权及个人重启另计。[graph-protection](scenarios/数据保护.md#graph-protection)

## Manager 预览浏览器门禁

`make test-manager-frontend` 通过 `scripts/test/frontend-browser-gate.mjs`、模块 `test:e2e` 与 `addpBrowserTest` 调度。两 Worker 文件间并行、文件内串行，Context、模拟 API 和下载目录独立。只读样例，下载用 `testInfo.outputPath()`。

共享组件 T1，Console 验 iframe／认证。Manager T3 核表格、空间容器、分页、弹窗、视角／locator、路由及响应式布局。看可见性、bounding box、顺序、状态及响应。当次保留截图／trace／video，禁 sleep 或重试掩盖失败。

**静态轨迹**。页面核三格式、乱序／时区、Unix 秒精确毫秒及负数、时间／坐标非法、同设备同刻冲突、完整性、范围及 GeoJSON 默认 CRS。403／超预算清旧路线，丢弃迟到结果。630px、1.6 像素密度、南半球两路线验证像素及视野，仅为夹具。Common 唯一读取器核 query／字段、混合设备 ID／bigint、左闭右开、跨首段连续 CSV／JSON／GeoJSON、预算／点数、保护失效、源增长、流失败及阻塞取消，确保 JSON 闭合、稳定 EOF。[真实下载、授权与来源](scenarios/Manager文件与预览.md#设备静态轨迹范围读取)

## Manager 快显回归与基准验证

### 预览页快显回归

动作仅向 `/quick-view/actions` 交 `locator + action`，按钮取 `available_actions`，前端不拼任务配置或白名单。metadata 用 `preview_artifact_*`，旧 `quick_view_*` 禁用。切换只改本模式 `preview_state`，失败／超时／取消不得显示 ready。Manager／共享前端的模拟页面与真实身份、Runtime、原件和清理分列。[快显实现规范](../../../manager/docs/快显实现规范.md)

| 样例 | 独有断言 |
| --- | --- |
| IFC | 基础不可渲染时提供 `generate_model_3d_glb`，ready 后可往返切换。 |
| STL／OBJ／FBX | 基础预览切回读源，不误用 GLB 地址。 |
| OSGB whole | `model3d_tiles.formats[]` 分核 3D Tiles／S3M 能力、原因、状态；每次生成一种，失败隔离，ready 读取不依赖转换引擎在线。 |
| TIFF | 小图基础／动态、大图／受管 COG 与 `generate_raster_cog` 能力一致，ready 支持 Range 并保留视角／样式。 |
| 3DGS PLY／SPLAT | 分核基础与 `generate_gaussian_splat_ksplat`，源 KSplat 不再生成。 |

### 动态 MVT 基准验证

`cmd/quickview-mvt-benchmark`／`internal/mvtbenchmark` 只读显式 PostGIS，必填 schema、table、geometry column、SRID、tile，不默认 `geom`，不走 Manager API 或物化结果。[实际端口规范](../addp端口分配.md)

| 必验 | 最小判据 |
| --- | --- |
| 样本 | 小／中／大×点／线／面，覆盖源 4326、其他非 3857、源 3857 有 GiST、Manager ready 或外部可验证 3857。分测 `ST_Transform` 与 `geom_3857` 索引。 |
| 层级与计量 | 推荐起始、低层全局、中层浏览、高层局部。记 SQL／整次 p50／p95／p99、错误／超时／空瓦片率、体积、扫描行数、DB CPU／连接及排队。 |
| 建议与复测 | 无索引源与可索引目标分别给预算、提示、缓存策略，保留单瓦片超时／体积／并发约束。JSON 的 `recommendations.render_paths` 记录 `quick_view_realtime_tile_timeout_ms`、`quick_view_realtime_tile_retry_after_sec`、`retry_policy`、`recommended_action`、`confidence` 及依据。超时报 `needs_higher_timeout_rerun`，显式提高 `timeout_ms` 复测后才定配置。可用 `explain_analyze` 附 `EXPLAIN (ANALYZE, BUFFERS)`。 |

capability 须区分 `source_transform_path`、`ready_3857_target`、`source_3857_indexed`、`tile_cost_exceeds_realtime_budget`、`optimization_recommended`、`vector_tile_cache_generation_recommended`。`recommendations.multi_scale_candidates` 只记可索引目标低层仍超时或过大的候选，当前业务仍由瓦片缓存处置，动态预算不拦缓存生成。历史无固定 SHA，保留低层超时及旧样本限制。[历史基准](验收证据索引.md#manager-动态-mvt-历史基准)

## SuperMap Runtime 确定性门禁

`make test-supermap-workflow` 用临时构建目录运行无厂商 SDK 的 CTest，核协议、算子目录与资源主机，依赖 CMake、C++20、nlohmann-json。CMake owner 须登记根 `make test` 与 Platform CI。真实 SGM 读取、OSGB 导出及发布由受控 SDK 镜像的 `sgm-conversion-test` 验，T4 另计。

## GeoPython Runtime 确定性门禁

`make test-geopython-workflow` 使用独立 Python 3.12、匹配的原生 GDAL／PROJ 及 Runtime 专属 ODBC 配置；CI 准备 GDAL、MDBTools ODBC、unixODBC、pkg-config 和匹配绑定。

生命周期核健康绑定复用、缺失／同版本动态库失效／版本错配时无缓存重建、重建仍不可用时拒绝启动，以及依赖／导入失败、端口、原生 PID 和先预检后停止。Runtime 用真实 Gunicorn 核就绪后注册与跨请求状态。`make test-arcgis-open-formats ARCGIS_OPEN_FORMATS_ARGS=--runtime-only` 仅认 MDB／PGeo 原生读取，Transfer／Oracle Spatial 往返另验。

## Document 原生转换门禁

`make test-document-workflow` 验 HTTP／算子。`make test-document-native` 用私有 LibreOffice 和固定中文字体执行 `document_to_pdf`，核三页 PPTX 的页数、中文、临时目录清理与源保持。Platform Document Workflow Job 供依赖，输入、输出和 profile 临时隔离，无需启动 ADDP。依赖缺失或损坏即失败，禁跳过或隐式安装。start／restart 仅核依赖与就绪，跨模块产物与页面归 Manager T4。

## Spark 联邦查询技术准入

| 入口 | 独有断言 |
| --- | --- |
| `make test-system-frontend SYSTEM_FRONTEND_BROWSER_ARGS="engine-type-groups.e2e.js"` | T1、定向 T3、构建。Master 端口与独立 Web UI 必填，扫描按 Catalog 能力。无参数走全量。 |
| Common／Develop／System／Service／Engines `make test-module MODULE=<owner> GO_ONLY=1` | `ResolveExecutionBinding` 拒缺、重、离线和协议受众连接器错配，按角色路由。委托不冒充 HTTP 端点；请求分目标／Runtime／源且无凭据，DuckDB 拒外部计算。 |
| `make test-spark-workflow` | `query_process.py` 真实子进程验 stdin 取源、不继承机器密钥、精确结果、有界读、超时取消与忽略 SIGTERM 后代回收。JVM／远端 Worker、bigint 与私有目录沿原生门禁。 |
| `make test-common-spark-federation` | 固定摘要 PG15／MySQL8.0／Spark3.5.0，Master／Worker 无宿主端口。按 ARM64／amd64 编译生产探针并在 Master 核 `/json/`、ALIVE Worker、RPC，无 Thrift。原生 JDBC 验 JOIN、位置参数、真实 Worker、bigint／Decimal／null／中文／尾空格，第二 Driver 不继承 catalog／临时视图。 |

启动或 Driver 失败核容器、卷、网络清理。[原生 JVM 取消 T2](scenarios/Spark与HDFS消费验收.md#spark-查询取消与超时原生-t2)与[正式授权、HTTP 查询、快照绑定、双集群路由及页面 T4](scenarios/Spark与HDFS消费验收.md#hdfs-spark-consumer-flow)分别验收。

## Spark 数据发布门禁

| 入口 | 独有断言 |
| --- | --- |
| PostgreSQL `make test-common-hdfs` | 独占 PostGIS／真实 Spark Worker。既有／新目标覆盖提交成功但回包丢失、提交前失败回滚、回滚未确认保留证据、提交后 close／暂存清理失败保留已提交事实。只在正式 JDBC 控制连接注入，原生 PG 独立回读提交／暂存，T1 核首错。 |
| MySQL／Doris `make test-common-spark-table` | Linux x86_64 Hosted T2，固定 MySQL8.0／Doris2.1.0／Spark，无宿主端口。Doris 用 Business 入口验 Backend ID 重复登记不变、FE／BE 与官方连接器。旧 IP 迁移反例由 `make test-business-config` 验，本机既有 Backend 迁移未验，macOS MySQL 仅子集。 |

MySQL／Doris 核覆盖／追加／空成果、定义保留、字段／约束拒绝、计算失败、bigint／Decimal、中文／emoji／空串／null／尾空格／长文本。Doris SQL 生成 Decimal 核 JSON 精度，MySQL 回包丢失保留提交和暂存证据。Common Runtime／夹具沿既有 Release/T2 发现。Provider T1、写入 T2 与 Develop／Console 端到端各依自身证据判定。

## 关系型写入与安全诊断门禁

各 Provider 用独占固定镜像与合成表，禁止执行已存 Transfer 任务或触发扫描。会话／绑定／投影 T1 与独立连接的物理回读分列。

| 入口 | 必验物理结果 |
| --- | --- |
| Doris／ClickHouse `make test-common-doris-decimal`／`make test-common-clickhouse-decimal` | 七场景，含非法 JSON、后 chunk 失败、写入／close 取消、Abort、正常及空会话。验首错、失败后拒续写（含空批）、重复 close／提交标记。先 1 行再 1,000 行已提交，晚批失败后保留实际 1,001 行、JSON／bytes／文本原值，无成功标记。先核合成表未占用，成败逐表清理；ClickHouse 等初始化后的正式服务。 |
| ClickHouse bytes 同入口 | 声明／加列／目录／原字节／表页／cursor，Manager HTTP 验 Base64、文本／空字节／NULL、真实保护及非法文本。System／Meta／身份为受控夹具。 |
| Oracle／达梦 `make test-common-oracle-decimal`／`make test-common-dameng` | Oracle Hosted Slim／Spatial，达梦本机官方驱动。NULL 不占绑定参数，诊断仍按实际列，达梦 MERGE 依字段序／冻结类型／驱动链，编码与 SQL 失败分别验回滚、close、提交。范围拒绝及活跃容器保护走 `dameng-official-media-release-gate_test.py`、`make test-business-config`，原生 T2 独立认定。 |
| PostgreSQL COPY，Common PG `--test typed-write` | append／事务内 replace 的 COPY 收尾非空拒绝、延迟唯一约束提交失败、编码失败／取消 close，重复 close 保留错误链且无成功标记。物理回读及 schema 清理，正常／空会话原提交保持；默认 PG 与 Hosted 沿同组。 |
| MySQL／TiDB／OceanBase | 复用原生 JSON 夹具，MySQL `--test typed-write` 及各自门禁核安全列定位、驱动链、回滚、提交；MySQL 另核几何与 bytes。 |
| openGauss `make test-common-opengauss` | T1／Hosted 核 MERGE JSON／数组错误，列序取实际批次，类型取冻结声明，原生错误不猜列。 |

**安全诊断**。Common T1 核 v3 错误链、实际列及闭合投影，拒未知键、类型／序号错误、伪造类型、旧版本和非法风险。原生 T2 同时保留类型化错误、行数、bytes、空间断言。Transfer T1 核纯定义／源打开拒绝无风险，并区分删除／准备／替换／写入／写后源读、进度或 close 失败；前端 T1／Transfer T3 核双语与正文隐藏。Hosted 四失败场景须实证稳定码、非法 JSON 第 2 写入列与目标可能已变的 API／页面。

**UTF-8**。SQL 前拒三类预编码输入 `string`／`[]byte`／`json.RawMessage` 的过长、截断、孤立续字节或代理区编码，保留 `json_invalid` 及实际列。合法中文／emoji／替换字符／JSON 转义不重编码，普通 bytes 保留非 UTF-8。原生矩阵核失败后行数，按批发送，保留跨 chunk 语义。

**MySQL 收尾**。建测试库后登记精确名称，成败逐项清理，失败仅留名称清单且判失败。`--inspect-owned-databases` 只读，`--cleanup-owned-databases <确切名称> ...` 仅接 `addp_common_mysql_it_`＋19 位时间戳，拒业务库、通配符、SQL 片段和前缀批删。[历史证据][doc2]

## Oracle 原生类型与空间门禁

`make test-common-oracle-decimal` 用 Slim 验非空间写入／删除，`make test-common-oracle-decimal ORACLE_SPATIAL=1` 用固定摘要完整镜像验 SDO_GEOMETRY、空间索引、DROP 后登记、存在／缺失表的精确清理、重复删除及其他登记保留。沿现有 Hosted Oracle Job、随机回环端口和独占容器／卷。原生空间须查实际目录。

## 租户执行过程事件门禁

| 入口／用例 | 必验 |
| --- | --- |
| `make test-common-postgres`／`TestExecutionEventsAgainstPostgres` | 事务、并发限额、日预算、lease 到期、Owner 分页、清理锁竞争、continuous attempt 迁移／裁决预算，未开始取消无事件。默认全量包含该组。 |
| `make test-transfer-postgres`／`TestIntegrationPostgresExecutionEventsRemoveRetiredText` 与既有分组 | 删除历史自由文本；continuous 事件、fencing、取消、自动恢复、退避熔断及结构阻塞。锁后过期拒进度／终态／续租，错 Tenant／execution／module 拒绝，事件状态回滚，清事件保概览。 |
| `make test-common-frontend`／`make test-monitor-frontend` | 唯一组件、分页、截断、撤权清空的受控页面。 |

真实 User／Gateway／Owner／Worker 与个人环境迁移／留存循环分别验收。

## 保护投影与执行诊断门禁

Common `TestPreparedOutputRejectsExpiredProjection`／`TestProjectionStoreResultExpiryAgainstPostgres` 共用四 Owner 的 native／query 矩阵。正式变化流安装 365 天历史投影，核截止前／时／后，过期的空与非空输出均拒绝，纳管标记及 cursor 保留。输出前重核全部绑定；同 ID 高 revision 后旧保护器仍拒绝，新存储刷新 cursor 及重开后应用新修订，保留空值／null，无自动续期或取消纳管。

Manager 核无数据或结构泄露，Develop／Service 核执行前拒绝与无在途残留，Transfer PG 导出核 native／query 拒绝、零新增写入和旧目标不变。沿原 Go／Common／Transfer PG 登记，不改有效期、时钟和业务投影，未实等 365 天。

Transfer bounded T1 核类型化／包装／无关错误、lease 下完成及专业响应藏正文；PG 核持久诊断与读取权限。正式契约和 Hosted 稳定码、执行身份、零写入见 [bounded 失败诊断](../../../transfer/CLAUDE.md#bounded-失败诊断)。

[doc1]: scenarios/平台观测与语义生命周期.md#redis-自管接入专业观测与页面
[doc2]: 验收证据索引.md#addp-验收证据索引
