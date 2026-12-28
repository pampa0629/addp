# ADDP Online 场景：SQL连接池验收

[返回同步与引擎消费](同步与引擎消费.md) · [T4 准入、报告与退出](../T4-Online验收规范.md)

本页只保留 PostgreSQL/MySQL 连接池的现行断言、物理来源证据、权限边界和未覆盖项。公共 Hosted 准备、撤权和清理见同步与引擎消费，生命周期见[共享 SQL 连接池生命周期](../../addp引擎插件接口规范.md#共享-sql-连接池生命周期)。

<a id="postgresql-与-mysql-的连接池配置生效"></a>
## PostgreSQL 与 MySQL 的连接池配置生效

sql-pool-consumer-flow 仅使用隔离 Hosted Linux、随机回环、合成表、SELECT 账号和独立签发人。登记者以 tenant.infrastructure_administrator 只改本轮两 Engine，准备者扫描并签精确 read，消费前清除 Token。普通 User 仅持引擎/Meta 目录、Manager item/content、Develop 任务读/执行、数据读和执行授权等本场景权限。

配置版本按地址、账号、凭据、连接上限和空闲上限选池。地址或凭据变更即使改回，旧连接版本仍失效。读取和交付都复核当前 User、租约和 DataItem Grant。PG 源端分别核直接 SELECT 与只读游标，MySQL 核原生密码和业务 SELECT。日志只记录会话标识和错误类别，不写 SQL 或密码。

### 统一配置变更矩阵

| 变更类型 | 必验事实 |
| --- | --- |
| 地址/身份/密码 | 同表同 SELECT 的旧连接失效，新连接按新身份建立。PG 证旧密拒、新密成功，MySQL 证原生密码。改回旧配置不能复活旧版本。 |
| 空闲上限 | 连接上限 2，前三级变更保留 1 个闲置连接，空闲上限 1→0 后无闲置连接。页面在线测试不额外增加版本。 |
| 最大连接数 | v4/v5 通过源端锁屏障证明旧、新连接并存或唯一连接排队，pending/sleep 不能代替源端重叠证据。 |
| 空闲时间/连接寿命 | 空闲 20 秒、寿命 30 秒的轮次核同一物理会话退出和新会话接替。寿命阈值内的在途查询须在原会话完成，跨阈值长查询另验。 |
| Manager 内容读取 | Meta 成功响应可被受控延迟，必须证源端表锁、会话、页面结果和新旧连接。 |
| 预热与冷启动 | 保存上限为 2 后，预览前 PG/MySQL 分别出现两个已执行 SELECT 1 的空闲会话。重启 Manager 后重新核会话，不把配置保存当作预热完成。 |
| 有界并发 | 上限 2 时四页面各连续四次预览，源端只能看到两个物理会话并在锁上等待，解锁后逐页读回完整样例。该负载只证明限额与恢复，不是生产吞吐承诺。 |

Provider 获取连接与执行 SQL 分别使用 55 秒和 60 秒边界，超时返回稳定 504 与阶段错误。旧轮次曾在 504 后残留等待，后续轮次已核终态、源端等待结束和未产生新增源读取。所有超时需同时核 HTTP、Provider、源库会话和页面清理，不能以客户端等待或 sleep 代替。

### Manager 持续预览负载

manager-preview-load 使用连接上限 2，manager-preview-load-max4 只把上限调到 4。PG、MySQL 各自预热两条连接，先经网关读一行，再以 1、2、4、8 个客户端运行 60 秒，不重试、不人工锁等待。成功率只计含指定样例行的完整响应，P95 包含超时，408、504 和其他错误分开统计。交叉基准按 2、4、4、2 顺序在同一提交重跑，每轮重建等价数据、账号和清理。结果只适用于同机 Hosted、小表和 HTTP 预览，不能外推生产容量。

### MySQL 本机隔离页面验收

make test-sql-pool-local 使用独占 Compose、平台库 addp_test、合成 MySQL 源和唯一 localhost Console。最大连接 1 时，Manager 分别验证获取连接和执行 SQL 的 504，Develop 展示相应执行诊断。解锁后读回样例，再撤权并核清理。该项只计本机技术验收。

### MySQL 数据库节点授权

普通 User 获得 MySQL database 节点 read 后依次读取既有表、新增表和另一 database 同名表，撤权后用新 execution 重读。记录成功行、业务 SELECT、拒绝原因和零业务 SELECT，输出 mysql-node-read.json。节点授权不能扩大到同名异库或已撤权对象。

<a id="关系型原生预览来源授权入口回归"></a>
## 关系型原生预览来源授权入口回归

复用 SQL 池与 HighGo business 身份。准备者只为 MySQL pool_fixture.pool_source、HighGo addp_business.customers 签临时 metadata_read。普通 User 可见 Meta 身份，但 read-check 与真实 Manager 仍返回 403，失败面板清旧结果。撤销临时授权后确认隐藏，再签正式 read 继续换池和查询。浏览器不持办理 Token。GaussDB、StarRocks 沿 metadata-only 反例另验。

### 退出与证据边界

Hosted 和本机轮均须在停服前撤本轮 read，核拒绝后再销毁独占资源。固定 SHA、Run/Job、首败、清理和未覆盖项按环境分记。迟到版本拒绝只计 T2。公共入口为 make test-sql-pool-online-runner、已登记的 sql-pool-hosted-t4 和本机 make test-sql-pool-local。

历史连接池记录不外推为长期容量。批量 Notebook、查询导出、复杂 JOIN、间接来源闭包、并发 DDL、其他厂商实际池语义、生产吞吐和长查询跨寿命仍需独立验收。
