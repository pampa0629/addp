# ADDP Online 场景：SQL连接池验收

[返回同步与引擎消费](同步与引擎消费.md) · [T4 准入、报告与退出](../T4-Online验收规范.md)

## PostgreSQL 与 MySQL 的连接池配置生效

`sql-pool-consumer-flow` 仅手工 Hosted Linux x86_64。核同轮构建与保护投影，自有 PG／MySQL 使用随机回环、合成表和 SELECT 账号。登记者以 `tenant.infrastructure_administrator` 在 System 页只改本轮两 Engine。独立准备者扫描并签两项精确 read，消费前清除两类 Token。普通 User 保留八项权限：引擎／Meta 目录、Manager 项／内容、Develop 任务读／执行、数据读、执行授权签发。

**连接版本。** Develop 按版本选池。System 依据配置、生命周期与能力，仅连续纯调池时保留旧读取版本。地址、账号、凭据或其他来源配置变更即使随后改回，旧版仍失效。读取与交付均复核当前 User、租约和 DataItem Grant。PG 在源端分别核验直接 SELECT 和只读游标。[共享 SQL 连接池生命周期](../../addp引擎插件接口规范.md#共享-sql-连接池生命周期)

**固定四步。** Manager／Develop 建闲连接，System 依次把 `127.0.0.1` 改为同实例 `localhost`（正式确认并核原生身份／容器 ID）、换同表同 SELECT 的 DB 账号、改该账号密码、空闲上限 1→0。最大连接 2，前三步留 1 闲连接，第四步无闲连接。库、端口、Engine、两 Grant 和八权限保持，分别核对 DB 账号和 ADDP User。

PG TCP（含回环）用 `scram-sha-256`，socket 仅初始化。MySQL 用原生密码。启动前以全新连接证错密拒绝／正确成功。改密先在源端更新一次并复核旧拒新成，再保存。每步正式连接测试 online 且不额外增 version，核两页精确值、连续版本、新旧连接接替与账号，消费进程保持运行。日志仅会话标识和分类，排除 SQL 与密码。

| 切片 | 必要断言 |
| --- | --- |
| 凭据离线／恢复 | 空闲 0 时仅在源端临时改密，新连接证旧拒临时成功，System 配置／版本／授权保持，正式测试 offline。Manager 刷新清旧并提示不可用、无新预览。Develop 离线禁选且无执行，原读取裁决仍 200。恢复原密后反向核密码，正式 online、版本保持，两页各读一行，新 execution／连接，读后关闭。留两引擎离线、禁选和恢复截图。预览 503、失败 execution 和原 DB 错误面板未验。 |
| 在途改池 v4 | 自有表锁使旧查询实际借连接并等待，仅改空闲 0→1、version5→6、最大 2，同 User 新页发查询。确认两个连接同时等原表才解锁，新旧 execution 各一行、旧闭／新闲，Manager 一行。pending／sleep 不能证明重叠。`addp.sql-pool-console/v4` 保四步、16 次 execution 和改密换连接。 |
| 排队与执行 v5 | 两库最大连接各 1。长预算 API 先占 Manager／Develop 各进程唯一连接，源端确认两者在等锁才发同源页面请求。排队者未进入源读，引擎在线，解锁后恢复。另在空闲池验证 Develop 页的真实 SQL 锁等待。`addp.sql-pool-console/v5` 保原矩阵。 |
| v6 历史与 v7 | Provider 55 秒先于浏览器 60 秒。获取连接／执行 SQL 返回两类 HTTP 504 安全码，阶段未知用通用 deadline。Manager 保持失败提示，Develop 核终态。v6 曾在 504 后仍见原等待。v7 在排队终态核原 Manager 等待结束、两库仅留原 Develop 长预算占池者，Develop 排队无新增源等待。SQL 超时独立核验，Manager 获取超时沿实库 Provider、HTTP 映射和页面分层验证。 |
| Manager 页面 v8 | `addp.sql-pool-console/v8` 在两库分别用回环夹具暂缓先发预览的一次成功 Meta 响应，等另一预览占用唯一连接才放行。先发页返回 HTTP 504／`preview_connection_acquisition_timeout`，同时核源库仍在等待的两个会话身份。占连接页返回 `preview_sql_execution_timeout`，解锁后先发页读回原样例行。 |
| 空闲时间 v9 | 两库在 System 仅把最长空闲时间从不限设为 20 秒，最大连接数和最大空闲连接数均为 1。Manager／Develop 分别取证：首次读取后保留一个物理连接，短间隔复读须在同一源端会话新增样例表读取。停止业务请求，通过独立源库会话观察旧连接退出，再从页面读回同一行并核验新连接。记录等待时长、源端 ID 和计数、引擎版本以及 Develop 三次执行 ID。 |
| 连接寿命 v10 | 两库在 System 仅把最长连接寿命从 3600 秒改为 30 秒，保留 20 秒最长空闲时间以及两项连接数上限各 1。Manager 与 Develop 分别从新会话开始，持续从同一页面入口读回同一行。每次相邻读的观测上界短于 20 秒，源端逐次确认同一旧会话读取，随后在 30 秒寿命附近确认旧会话退出、新会话完成读取。保存每次读取的时间区间、源端会话与计数、Develop 执行 ID、换连接截图和最终引擎版本。此项验证连续读时的物理换连，长查询跨寿命阈值另验。 |
| 在途读取跨寿命 v11 | 沿用 30 秒寿命、20 秒空闲上限及两项连接数上限各 1。对每种引擎的 Develop 查询分别持有独占样例表锁。先从源库确认查询已借到物理连接并在等待，至少 31 秒后再次确认同一会话仍在等待。释放夹具表锁后，原请求须在原会话读回样例并在页面显示一行。连接归还后须观察到该会话退出，下一次读取由新物理会话完成。记录锁持有者和等待会话、跨阈值等待时长、两次页面结果和最终引擎版本。 |
| Manager 内容读取跨寿命 v12 | Develop 取证后，在 System 仅把最长连接寿命从 30 秒调至 12 秒，以在预览查询的 30 秒预算内完成验证。Manager 查询完源端表结构后，隔离代理暂缓样例项对应的成功 Meta 空间元数据响应。夹具取得样例表锁后放行该响应，确认实际读取借到源端连接，至少 13 秒后再次观测同一会话仍在等待。解锁后，原会话读回样例，归还连接后退出。下一次预览由新会话读回同一行。记录精确的 Meta 响应、表锁、源端会话计数、页面结果及最终引擎版本。 |
| Manager 首次预览前预热 v13 | 两库各用独立的同表 SELECT 账号。初始连接数为 0 时观察源端无持续会话；在 System 保存为 2 后，任何适用该配置的预览请求发出前，分别从 PG `pg_stat_activity` 和 MySQL `PROCESSLIST` 核对恰好两个空闲会话且样例表实际读取计数为零。通过页面读回原样例行，从原生日志证明实际读数复用预先记录的会话。保留连接配置版本、源会话及页面证据。 |
| Manager 冷启动及逐连接验证 v15 | 仅在独占 Hosted 停止 Manager，保存两引擎初始连接数 2 和固定 SELECT 1 验证方式，确认源端均无该账号连接或内容读取，再启动 Manager。发出任一预览前，两库各有两个已空闲的物理会话，源端日志须逐一对应到已经执行 SELECT 1 的会话。普通账号从页面读回原行，源库记录须将每次内容读取对应到预先观察的会话。核对保存版本、Manager 新进程和 System／Develop 原进程，再验在线改池。 |
| Manager 有界并发预览 v16 | 在最大连接数为 2 的预热配置下，同一消费账号打开四个页面，每页连续预览四次。锁住隔离样例表，四页发出首个请求后分时核对源端只有原先两个物理会话且均在等锁。解锁后每页四次读回同一行，原页面再读一次。逐会话统计 17 次内容读取并核对空闲连接归还。这一负载用于验证限额与恢复，生产吞吐量另行测量。 |

**退出与证据。** Hosted 与下述本机轮均由原身份在停服前撤本轮 read、核拒绝，再销毁独占资源。迟到版本拒绝归 T2。沿 `make test-sql-pool-online-runner` 和已登记的 `sql-pool-hosted-t4`，套件、服务及端口保持。固定 SHA、Run／Job、失败、清理及未覆盖项按版本和验收环境记录。[固定运行与未覆盖项](../evidence/引擎与空间计算历史证据.md#连接池与超时恢复)

### Manager 持续预览负载

手工分发同一 Hosted 套件，指定完整 `sql_pool_source_commit`。`native_case=manager-preview-load` 使用连接上限 2，`manager-preview-load-max4` 仅把上限调到 4。两组初始数与最大空闲数均为 2，按 System 保存回读的上限取证。允许上限 4 的连接池在并发时新建连接，计数覆盖同一专用读账号的所有内容读取。沿用冷启动的两个源库、两项单表授权及普通账号。PG 与 MySQL 依次测量，各自使用两条预热连接。先通过网关预览一行，再对同一预览接口依次运行 1、2、4、8 个并发客户端。每档持续提交 60 秒，每个客户端收到完整响应后立即发下一次，无重试和人工锁等待。只有响应包含指定样例行才算成功。

同机交叉对照使用 `manager-preview-load-crossover`。同一 Hosted Job 在同一提交上按 2、4、4、2 依次运行上述基准。每轮重新准备等价数据和账号并清理，原始请求与源库计数按轮保存。按同一引擎、同一并发档对比吞吐、P95 与超时，同时检查前后两对结果的方向。

每分钟成功数用成功次数除以实测分钟数，计时包含最后一批请求返回的时间。P95 按所有请求耗时排序取最近秩，包含超时。HTTP 408、504 和客户端超时分别计数，其他错误保留并使验收失败。逐档工件保留每个客户端的请求起止微秒、结果分类及源库按连接统计的内容读取数。该结果适用于同机 Hosted、小表单行和 HTTP 预览路径，生产容量需结合业务数据量与响应时间目标再测。

### MySQL 本机隔离页面验收

`make test-sql-pool-local` 从指定的已提交版本（默认 HEAD）构建并启动独占 Compose。平台库为独立 PostgreSQL 容器内的 `addp_test`，合成 MySQL 源仅本轮网络可达，Console 使用唯一 `*.localhost`。普通 User 正常登录，准备身份限本实例和精确样例。

MySQL 初始最大连接 1，沿用池饱和与源端等待断言。Manager 两页分别返回获取连接与执行 SQL 超时的 HTTP 504，Develop 显示相应执行诊断。解锁读回原行，按上述退出规则撤权并核清理。固定提交、页面和退出结果归本机技术验收。

### MySQL 数据库节点授权

先登记清理再为普通 User 签一份 MySQL database 节点 read。Develop 依次读已有表、授予后新增表、另一 database 同名表，撤权后用新 execution 重读。两库原生账号均有 SELECT。记录成功行和业务 SELECT、拒绝原因和零业务 SELECT，输出 `mysql-node-read.json`。以独立表名在原连接池验收前完成。

### 关系型原生预览来源授权入口回归

复用 SQL 池与 HighGo business 身份。准备者签发前记私有 journal，仅为 MySQL `pool_fixture.pool_source`、HighGo `addp_business.customers` 临签 metadata_read。普通 User 可见同 Meta 身份，但 read-check 与真实 Manager 均 403 且失败面板清旧表。撤临时授权并核隐藏，再办原 read，继续换池／查询／replace。按退出规则处理失败，浏览器无办理 Token，权限保持。GaussDB／StarRocks 沿五表及 metadata-only 反例。

沿上文 SQL 池入口及 `make test-module MODULE=manager GO_ONLY=1`、`make test-highgo-online-runner`、`make test-starrocks-online-runner`。`test-online-registration-unit` 核共享登记／夹具，厂商实测按固定 Hosted 分记。并发 DDL 与间接来源闭包另验。[原生预览证据](../evidence/引擎与空间计算历史证据.md#原生预览与实际读取集合)
