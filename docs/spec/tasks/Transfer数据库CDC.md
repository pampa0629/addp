# ADDP Transfer数据库CDC规范

[返回任务体系规范](../addp任务体系规范.md)

本规范定义 PostgreSQL、MySQL、Oracle CDC 的配置、身份、捕获、位点、结构审批和恢复边界。通用连续同步见[Transfer同步执行](Transfer同步执行.md)，审批与补扫见[CDC审批与捕获生命周期](CDC审批与捕获生命周期.md)。

## v1 契约

每个任务只捕获一张源表，经 Debezium Connector、Infra Kafka 和 Transfer Continuous Worker 写入一张目标表。源、目标限 PostgreSQL、MySQL 8.0 或 Oracle native table，目标必须具备原子应用能力。公开配置只描述 locator、表、目标父路径、名称、字段映射和 `apply_mode=upsert_delete`，不暴露 provider、connector、slot、publication、schema-history topic、Kafka topic 或 consumer group。

源和目标 locator 由 System 解析并绑定到唯一 Engine。捕获代次、源身份指纹、定义摘要、目标绑定和位点均是不可变或可审计事实。端口、主机、数据库、Oracle service 或引擎版本改变时停止，口令轮换不改变身份。

## 首次启动与目标授权

保存任务不签发建表或写入批准。首次启动前按目标业务表逐表批准。审批人须有租户内 CDC 建表审批权限和目标引擎管理资格，实际启动须由另一名有任务执行权限的 User 发起。批准绑定租户、任务、不可变 `apply_identity`、定义摘要、目标引擎版本、精确父路径、表名和有效期。

批准有效时只允许创建指定表并按映射写入。批准缺失、撤销、到期、目标变化或同名对象存在，必须在配置捕获、建表、业务写入和位点推进前拒绝。已记录原表缺失、被同名表替换或归属无法证明时，不能按首次建表处理。共用位点表由 DBA 预建，Worker 只核验和使用，不把业务表批准扩展成设施 DDL。

持续 Worker 以独立 Tenant Service 身份获取本次 execution 的目标连接，只传 execution ID 和租约凭据。System 回查任务、有效租约、逐表批准、引擎版本和目标归属后才发放，结果不缓存，凭据不入日志。目标打开前及每次心跳续租前复核 `system.transfer_cdc_target_connection.read`，资格有效期不超过 30 秒、execution 租约和授权截止的最早时间。401 只允许按租户精确清除被拒 Token 并用新 Token 重读一次，403、429、故障不重试；明确拒绝立即取消，未取得新资格不得续租、写入或推进位点。已进入提交阶段的事务按实际结果认定。

暂停或停止的任务不因凭据恢复自动启动。恢复须新 execution 重新核对源身份、当前批准、目标表和位点。MySQL 物理归属用锁定登记账号和受限例程核验，Worker 只有获批业务表 DML、位点表读写和指定例程执行权限，不得写登记表或私有库。PostgreSQL、MySQL、Oracle 的设施脚本分别见 `cdc_target_init.sql`，使用目标库原生客户端执行。

## 源表授权与捕获生命周期

首次启动或显式恢复时，System 使用当前 User AuthContext 核验租户成员、任务执行资格和精确源表 `read` 权限。来源可为直接 User Grant、部门/项目组关系或覆盖该表的节点 Grant，`metadata_read` 不足以启动捕获。批准绑定任务、定义摘要、原源表和捕获 generation，后台只保存主体引用，不保存 User 凭据。

恢复必须同时复核操作人的恢复资格、原授权人的任务执行与源表读取资格、目标写入批准和捕获代次。更换主体必须显式重新授权，`created_by` 只保留历史来源。授权失效、身份或定义变化、依赖故障时，在返回凭据、打开探针连接或发送 Connector `resume` 前结束。区分授权拒绝和暂时不可核验。

运行中同一任务、原主体、精确源表和捕获代次的复核结果最多沿用 60 秒，已知更早到期取更早时间。明确拒绝立即停采，截止时停止源读取、阻止重连、保留已提交位点。签名覆盖租户、任务、定义摘要、主体、引擎指纹、捕获代次、挑战值、复核时间和截止时间，接收端取绝对截止与单调时钟剩余时长的较早值。Connect 重启必须显式恢复并获取新挑战签名。

PostgreSQL 通过复制槽 `active_pid`、`backend_start` 和源库断连日志绑定本代次会话；只有轮询区间时必须报告区间，跨过截止不能宣称准时停采。`make test-transfer-cdc-source-guard` 和 `make test-transfer-connect-management` 覆盖签名、截止断开、重放拒绝、凭据隔离和复制槽。Grant 提前到期、Connect 重启、System 不可用和明确撤权仍需按对应 Hosted 证据分别认定，不能把已有局部门禁当产品验收。

## 数据面与捕获约束

- `sources`、`targets` 只声明 PostgreSQL、MySQL、Oracle，bootstrap 只支持 `initial_snapshot`，apply 只支持 `upsert_delete`。
- bounded/raw-copy 与 continuous/CDC 是不同边界。CDC 任务必须有稳定主键，首期不支持多表捕获、无主键表、Truncate 语义、按行 predicate、跨实例 continuous partition 和未经契约声明的 Doris/ClickHouse 写入。
- 业务事件包含源表、主键、操作类型、提交位点、schema revision 和定义摘要，消费者按位点幂等应用。初始快照完成后发送一次快照完成通知，不能把通知当业务行。
- 位点、connector 代次、源 identity、目标 identity 和定义摘要分别保存，不用内容 hash 或时间戳替代。DLQ 原始 payload 只限受控 Owner 读取，公开查询只投影安全索引；bounded replay 是独立 execution，不能伪装成业务 Kafka 重放。
- 目标应用顺序固定为锁定目标归属、核对 schema revision、在同一事务中应用业务行和位点，再提交。失败不推进位点，已提交批次按实际位点恢复。

## Schema 漂移、审批与补扫

新增或修改字段先形成 Schema Change Request，绑定任务、捕获代次、目标表、请求人、摘要和当前 revision。审批人须有结构变更权限和目标管理资格，审批前不得改目标 schema。审批通过后由受限 claim Worker 领取，按父 execution、租约和目标物理身份接管，claim 冲突或对象漂移直接失败。审批不等于已写入，扫描完成、DDL 成功、回执版本和业务恢复必须分别记录。

补扫只针对精确表、字段和 revision，禁止全库扫描或按最新版本猜测。失败可在显式恢复时重新 claim，不能自动恢复、重复执行或改写原审批。源、目标、权限、事务、DLQ 与补扫的专项证据和未覆盖项集中见[CDC 生命周期专题](CDC审批与捕获生命周期.md#审批补扫验证与验收边界)。

## 验收边界

最小证据包括固定源码、实际 execution/Job、源与目标物理回读、位点、捕获连接结束、批准撤销/到期、清理结果和未覆盖项。CI、T2 或本机门禁只能证明相应层级，不能代替真实源库、Hosted 或产品消费验收。


## 兼容旧链接
以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。
<a id="cdc-任务指标历史2026-11-15-已确认"></a>
<a id="ddl-与-infra-事务边界"></a>
<a id="envelope-与字段编码"></a>
<a id="mysql-源字段与编码"></a>
<a id="oracle-cdc-与-bounded-写入能力"></a>
<a id="oracle-spatial-冻结事实与解码"></a>
<a id="oracle-spatial-镜像与-ddl-保护"></a>
<a id="oracle-源字段与捕获前提"></a>
<a id="oracle-目标-schema-与-ledger-身份"></a>
<a id="oracle-目标字段与空间转换"></a>
<a id="oracle-目标应用约束"></a>
<a id="oracle-目标锁等待与事务回滚"></a>
<a id="postgresql-任务源端指标"></a>
<a id="postgresql-源字段与编码"></a>
<a id="postgresql-空间事实与解码"></a>
<a id="schema-漂移阻塞与可恢复条件"></a>
<a id="transfer-数据库-cdc-v1-契约postgresqlmysqloracle"></a>
<a id="不可恢复变化与未支持项"></a>
<a id="事件归一化与快照完成判定"></a>
<a id="事件编码与初始快照通知"></a>
<a id="任务消息缓冲持续观测"></a>
<a id="保留对象与清理验收"></a>
<a id="停止确认与清理顺序"></a>
<a id="初始快照通知与扫描验收边界"></a>
<a id="初始快照通知通道与时序"></a>
<a id="协议错误与位点拒绝"></a>
<a id="审批-request-幂等与历史"></a>
<a id="审批提交与实时源复核"></a>
<a id="审批落库与显式恢复"></a>
<a id="审批补扫-claim-接管与失败"></a>
<a id="审批补扫验证与验收边界"></a>
<a id="恢复与不可逆停止"></a>
<a id="恢复资格与终态判定"></a>
<a id="持续捕获的源表授权"></a>
<a id="捕获线程与源连接健康"></a>
<a id="捕获观测读取与验收边界"></a>
<a id="捕获资源与生命周期"></a>
<a id="捕获资源准备顺序"></a>
<a id="捕获资源所有权与登记"></a>
<a id="暂停与保留窗口"></a>
<a id="源日志恢复窗口"></a>
<a id="源未提交事务压力"></a>
<a id="源类型与空间捕获"></a>
<a id="跨引擎空间编码边界"></a>
<a id="首次启动与机器身份"></a>
