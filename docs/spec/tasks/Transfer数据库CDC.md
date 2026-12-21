# ADDP Transfer数据库CDC规范

[返回任务体系规范](../addp任务体系规范.md)

定义 PostgreSQL / MySQL / Oracle CDC 的配置、身份、捕获、位点、结构审批与恢复边界。通用连续同步规则见[Transfer 同步执行](Transfer同步执行.md)。

阅读导航：[契约与配置](#transfer-数据库-cdc-v1-契约postgresqlmysqloracle)、[数据面与捕获约束](#数据面与捕获约束)、[事件编码与快照通知](CDC事件与源类型.md#事件编码与初始快照通知)、[源类型与空间捕获][doc1]、[Oracle 目标应用][doc2]、[Schema 漂移与审批](CDC审批与捕获生命周期.md#schema-漂移审批与补扫)、[补扫 claim](CDC审批与捕获生命周期.md#审批补扫-claim-接管与失败)、[显式恢复](CDC审批与捕获生命周期.md#审批落库与显式恢复)、[捕获生命周期][doc3]、[审批验收边界](CDC审批与捕获生命周期.md#审批补扫验证与验收边界)。

## Transfer 数据库 CDC v1 契约（PostgreSQL/MySQL/Oracle）

仅支持 PostgreSQL、MySQL 8.0 或 Oracle 单表。经对应 Debezium Connector → Infra Kafka → Transfer Continuous Worker 写入 PostgreSQL／MySQL／Oracle 新目标表。

System 按源 locator 解析 Engine 并唯一确定 provider。公开配置不含 provider 类型、connector、replication slot、publication、schema-history topic、Infra Kafka data topic 或 consumer group。

```json
{
  "runtime": {"boundary": "continuous", "record_failure": {"mode": "block"}},
  "load": {
    "mode": "incremental",
    "change_detection": {
      "type": "cdc",
      "bootstrap": "initial_snapshot"
    }
  },
  "source": {
    "locator": "addp://engine/12/path/public/orders?type=table",
    "data_type": "table",
    "representation": "native"
  },
  "target": {
    "parent_locator": "addp://engine/20/path/public?type=schema",
    "name": "orders_cdc",
    "data_type": "table",
    "representation": "native",
    "policy": {"apply_mode": "upsert_delete", "keys": ["id"]}
  },
  "transforms": [
    {
      "type": "field_mapping",
      "version": "v1",
      "mode": "project",
      "fields": [
        {"source": "id", "target": "id", "target_type": "int", "nullable": false}
      ]
    }
  ]
}
```

### 首次启动与机器身份

保存尚未启动的 CDC 任务不要求创建人具备目标表写权限。保存任务定义不签发建表或写入批准。

首次启动前按目标业务表逐表批准。审批人须同时具备当前租户独立的 CDC 建表审批权限和目标引擎的管理资格。具备这两项资格的创建人可以审批自己的任务。首次启动须由另一名具备任务执行权限的租户用户发起，按实际用户的 Principal ID 比对；仅保存任务或一次失败的启动尝试均不算完成首次启动。每份批准绑定同租户的任务、不可变的 `apply_identity`、任务定义摘要、目标引擎及版本、目标父路径（schema，MySQL 为 database）、表名和有效期。

在批准有效期内，该任务可以创建指定业务表，并持续向该表插入、更新和按映射后的主键删除记录。批准缺失、已撤销、已到期或绑定的目标发生变化时，首次启动须在源端配置捕获、创建 topic 和目标写入前拒绝。首次建表遇到同名对象须拒绝；恢复已有捕获代次须能证明目标表由本任务创建。运行中批准失效时，须停止后续业务写入，不推进未提交批次的位点。目标库管理员在明确启用该库作为 CDC 目标时一次性预建共用位点表。PostgreSQL 以 database 为单位预建 addp_transfer schema 和 apply_positions 表；MySQL 以 database、Oracle 以 schema 为单位预建位点表。首次启动先核验设施，业务表批准不包含共用设施的 DDL。Worker 准备目标及恢复时只核验并使用现有位点表，缺失、结构不符或无法核验时返回错误。以上为已确认的业务表授权要求，实际门禁以对应实现与验证记录为准。

目标表归属须在实际使用目标的 Provider 路径核验。捕获代次可以早于首次建表，位点也可以晚于首次建表，两者都不能单独证明业务表归属。下列条件用于验收数据 Worker 与结构变更审批。

| 目标库现场 | 期望结果 |
| --- | --- |
| 任务尚未建表，批准有效且目标名称空闲 | 严格创建获批的精确表，并记录该任务与实际创建对象的绑定；失败时不得把其他同名对象登记给本任务。 |
| 已记录建表，原表仍在，Worker 重启或首次建表后尚无数据位点 | 复核有效批准及原对象身份后允许继续。 |
| 已记录建表，原对象缺失、被兼容的同名表替换，或现有表的归属无法确认 | 在业务行写入和位点推进前拒绝；缺失的原表不得按首次建表处理。 |
| 准备后、下一批写入前发生替换，或结构变更审批要修改现有目标表 | 业务 DML 和审批触发的目标 DDL 都必须作用于核验过的对象；替换表的字段和记录保持原样。 |

启动前由 System 按租户和任务 ID 向 Transfer 回查当前有效的逐表批准，再按批准中的引擎版本和精确目标核验位点设施，首次捕获另检查同名对象。回查绑定任务定义、批准版本及有效期；批准变更或查询不确定均停止。Transfer 捕获端只接收准备结果。该操作使用同租户 addp-transfer 的专用 system.transfer_cdc_target.execute 权限。

持续 Worker 领取 CDC execution 后，使用独立的 `addp-transfer-continuous-worker` Tenant Service 身份和 `system.transfer_cdc_target_connection.read` 权限，向 System 申请这次领取的目标连接。申请只传 execution ID 和租约凭据。System 通过 Transfer 的执行回查确定原任务、有效租约和逐表批准，从批准绑定的引擎版本选出连接。批准、领取、引擎版本或可用性变化时拒绝发放，回查故障时报告服务不可用。发放结果禁止缓存，连接值和租约凭据不得进入日志。Worker 在目标写入事务之外取连接，且只用于获批表。准备目标和后续每批写入仍使用原有当前批准、引擎版本和目标表归属检查。

**运行中的目标写入资格**。仅数据库 CDC 数据执行适用。Transfer 领取执行后、打开目标前，以及每次心跳续租前，都用专用 Worker 的 Tenant Service Token 读取 System 当前 AuthContext，核对客户端、租户和 `system.transfer_cdc_target_connection.read`。心跳间隔最长 10 秒。复核不重复获取数据库凭据。只有本执行的肯定结果允许开始或续租，按请求发起时的单调时钟计时，有效期不超过 30 秒，也不超过本次执行租约和已知令牌、授权的更早截止。每批目标操作受当前资格及原逐表批准共同限制。普通 Kafka 同步和独立的源捕获授权不受该身份控制。

同一机器主体在其他租户的角色分配变化也会使本租户的旧 Token 失效。仅在读取 AuthContext 收到 401 时，按租户和被拒 Token 精确清除缓存，在原核验时限内用不同的 Token 最多重读一次。只有新响应通过上述全部核验，才允许原执行继续并按原规则续租。不得重放目标连接申请或写入，不重新计算核验起点。403、429 和服务故障均不触发本次重读。

System 明确拒绝（含签发拒绝、重读仍未授权、身份或权限不符）立即取消本执行，不再发起新批次或续租。签发或核验受限流、依赖暂不可用时不续租，不延长已有资格；截止时即使心跳或目标操作仍在等待也须取消。已进入数据库提交阶段的事务按实际结果和目标位点认定，不假定取消一定回滚。Worker 关闭读写后确认停止并释放原租约。禁用的边界是平台内置客户端禁用事务提交，适用于共用此身份的全部副本，不替代业务库凭据吊销。

任务仍要求运行时，按原恢复退避机制尝试新 execution。未重新取得有效专用身份时不得打开目标、续租或推进位点。恢复凭据后仍须以新领取证明复核原任务、源身份、当前逐表批准和目标归属，重新领取连接，沿原代次与已提交位点续传。暂停或停止的任务不因身份恢复自行启动。

MySQL 的逐表批准仅覆盖已准备好的目标 database 中指定的业务表。CDC 建表不得执行数据库级 DDL；发现名称空闲后的建表须使用严格 CREATE，以数据库返回的对象冲突为准。目标表归属的权限设计要求 System 以独立的目标库登记身份写入逐表批准绑定，凭据仅供 System 使用。Worker 通过限定至该绑定的例程核验物理表归属；登记权限和读取全实例 InnoDB 元数据的权限均由独立身份持有。

目标库 DBA 先准备共用位点表、私有数据库 `addp_transfer_cdc_stage` 和锁定登录的账号 `'addp_cdc_owner'@'localhost'`。在每个获批业务 database 中依次执行[登记表 SQL](../../../common/engine/plugins/mysql/cdc_target_registration.sql) 和[受限例程 SQL](../../../common/engine/plugins/mysql/cdc_target_routines.sql)。同一 MySQL 实例共用私有库。各身份由 DBA 分别配置。

| 身份 | MySQL 授权范围 |
| --- | --- |
| System 登记账号 | 登记表 SELECT；仅对 apply_identity、tenant_id、task_id、engine_id、target_name、server_uuid、engine_version、definition_hash、revision、expires_at 授 INSERT；仅对 engine_version、definition_hash、revision、expires_at 授 UPDATE。 |
| 锁定的例程定义者 | 全实例 PROCESS 用于读取 InnoDB 字典；私有库 CREATE、DROP、ALTER、INSERT、SELECT；每个获批业务表 CREATE、INSERT 用于改名；登记表 SELECT 及 innodb_table_id、innodb_name 两列 UPDATE；三个受限例程的 EXECUTE。 |
| 数据 Worker | 每个获批业务表 SELECT、INSERT、UPDATE、DELETE；预建位点表 SELECT、INSERT、UPDATE；仅对目标库的 `_addp_transfer_cdc_prepare` 和 `_addp_transfer_cdc_check` 授 EXECUTE。 |
| 加列审批连接 | 目标 database 的 LOCK TABLES、指定表的 SELECT 和 ALTER，以及目标库的 `_addp_transfer_cdc_check` EXECUTE。 |

首次创建时例程在私有库按任务身份建表并记录 InnoDB TABLE_ID，随后原子改名到获批业务表。重入必须匹配服务器和物理对象；同名替换或登记不完整会中止操作。升级前已经存在且没有物理身份登记的业务表同样中止；应保留原表和位点，使用新任务获批的新表重新初始化。数据事务在目标表元数据锁内复核归属，然后写业务行和位点。Worker 和审批账号均不应拥有 CREATE TEMPORARY TABLES、登记表写入或私有库权限。业务表尚未建立时，MySQL 可要求将逐表 DML 与 CREATE 一并授予，DBA 应在交付账号前撤回多余 CREATE。

自动重试不执行显式 Resume。MySQL 目标两处批准均到期后，管理员对原任务原目标重新批准，System 在新 execution 领取连接时使用独立登记身份锁定已有登记。仅当租户、任务、引擎、目标表、服务器和 apply_identity 一致时，允许按更新的批准版本同步登记，保留原物理身份。同版本须精确一致，缺行不得补建。登记失败、批准或领取复核失败时不发连接。Worker 仍须核验物理表及原位点。重新批准不会主动恢复暂停的任务。

System 从仅挂载给本进程的 `SYSTEM_MYSQL_CDC_REGISTRAR_DIR` 读取 `<租户ID>-<引擎ID>-<引擎版本>.json`，例如 `3-17-2.json`。内容形如 `{"user":"cdc_registrar","password":"<登记账号口令>","tls":true}`，启用 TLS 时校验服务器证书。只从已登记引擎取主机和端口，数据库名来自已批准的目标。引擎版本变化后需重新核对端点并配置对应文件。凭据不通过引擎连接接口下发。凭据缺失、账号与 Worker 相同或目标库拒绝登记均阻断准备。加列审批账号按相同格式放入仅 Transfer API 可读的 `TRANSFER_MYSQL_CDC_SCHEMA_APPROVER_DIR`。

Hosted `transfer-continuous-events/native_case=mysql-target` 已按 Gateway 逐表审批、首次写入、加列阻断、撤权、自然到期和重新批准路径验收。验收同时核目标登记版本、物理表身份、业务行、Kafka 三条事件、目标／Transfer 位点、双凭据挂载隔离和清理结果；重新批准沿原代次、原表和原位点续传，不显式恢复。结论只认该固定源码的 Hosted 报告。

管理员在确认的目标 database/schema 内使用原生 SQL 客户端执行对应的初始化脚本：[PostgreSQL](../../../common/engine/plugins/postgresql/cdc_target_init.sql)、[MySQL](../../../common/engine/plugins/mysql/cdc_target_init.sql)、[Oracle](../../../common/engine/plugins/oracle/cdc_target_init.sql)。Oracle 使用 SQL*Plus 或 SQLcl 脚本模式。已确定用途的目标可在部署时执行；以后接入的目标在启用时执行。运行账号需要位点表 SELECT、INSERT、UPDATE（PostgreSQL 还需要 schema USAGE）。存量表在运行时核验，初始化脚本保留历史位点。

CDC 数据 Worker 从已登记的捕获代次取得源引擎、数据库、源表和连接身份指纹。在取得写目标连接前，以同租户 `addp-transfer` 和 `system.engine_descriptor.read` 请求 System 将该代次的源身份与当前引擎登记比对。System 只返回是否匹配。端口、主机、数据库或 Oracle 服务发生变化时停止，口令轮换不改变身份。MySQL 以源 locator 指定的数据库为准。Worker 从 Infra Kafka 消费事件，源表结构、主键和实际捕获连接仍由捕获端负责。

### 持续捕获的源表授权

System 复用已批准 CDC 任务的 Transfer 投影读取原源表和最新捕获代次。首次启动及恢复使用 `POST /runtime/cdc-tasks/{id}/source-connection`。连接来自 System 完成实时授权时读取的引擎记录，同一请求中的原用户凭据仅在首次启动或显式重新授权时使用。

- 保存任务时可先登记定义。首次启动时由实际发起的 User 明确授权持续捕获，System 核验其当前租户成员关系、任务执行资格和对精确源表的有效 `read`。有效规则可来自直接 User Grant 或当前部门、项目组关系，也可来自覆盖该表的节点 Grant。`metadata_read` 只允许查看元数据。
- 授权绑定租户、任务不可变 `apply_identity`、任务定义摘要和原业务源表，捕获登记后还须匹配当前 generation。PostgreSQL 和 Oracle 使用 schema 与表，MySQL 使用 database 与表。Oracle Spatial 的授权仍绑定原业务表，捕获端另行核验该代次的镜像归属。后台保存可复核的主体引用，User 凭据只用于本次同步授权。
- 显式恢复分别复核当前操作人的恢复资格、原授权人的当前任务执行及源表读取资格、已批准目标的写入资格。另一位管理员执行恢复时仍沿用原授权主体。更换主体须由满足资格的 User 显式重新授权。没有源授权来源的历史任务同样须显式办理，`created_by` 仅保留历史来源。任务暂停后，可使用 `PUT /task-definitions/{id}/cdc-source-authorization` 以当前用户重新授权。应用加列审批后任务定义摘要发生变化，显式重新授权后可恢复原代次和位点。该操作只更新授权主体，不领取连接或启动捕获。
- System 从 Transfer 回查任务与代次绑定，按当前可用引擎、冻结指纹、精确源表事实和当前规则裁决。授权失效、身份或定义变化、依赖故障时，本次恢复在返回源库凭据、打开探针连接及发送 Connector `resume` 前结束。区分授权拒绝与暂时无法核验。部分 Grant 失效时，按仍覆盖该表的有效规则裁决。
- Transfer 和 System 的机器身份只用于认证调用。数据 Worker 继续消费任务代次的 Infra Kafka 数据。采集 Connector 已持有的连接配置有独立生命周期。源授权失效后的运行中捕获与断线重连须用源端或该代次 Kafka 的新增事件验证，目标业务行和目标位点只证明目标写入结果。

**运行中源授权的时限（已确认，运行时执行待验收）**。同一任务、原授权主体、精确源表和捕获代次，最多沿用 System 上一次复核通过的结果 60 秒。已知授权更早到期时，以较早时间为截止。复核超时、依赖故障或进程重启均不得推迟这个截止时间。System 明确拒绝后立即发起停采；只有新的肯定裁决才能延长有效期。

截止时捕获端须停止读取源库，阻止该代次重新连接，保留已提交位点供显式恢复时复核使用。验收须分别覆盖明确拒绝、System 持续不可用、已知提前到期，以及捕获进程重启。分别记录最后一次复核成功时间、授权截止、源端复制会话结束和重新授权后的恢复结果。System 在成功签发请求的现有审计中记录签名使用的复核时间和截止时间，审计内容限于时间字段，不包含签名断言或凭据。[PostgreSQL 源端观测](https://github.com/pampa0629/addp/actions/runs/47123172137/job/144312336274)记录了显式恢复被拒，以及撤权后 138 毫秒原复制会话仍活跃。

运行中续期由 System 单独回查 Transfer 的当前捕获代次及源表绑定，并按原授权主体复核。目标表写入批准到期只影响目标应用。既有引擎身份指纹从登记信息计算，核验过程无需解密密码。System 使用 CDC 专用 Ed25519 私钥签发短期授权。签名覆盖租户、任务、定义摘要、原主体与成员、精确源表、引擎指纹、捕获记录与代次、本次接收端挑战值、数据库复核时间和绝对截止。接收端取两个期限中的较早者：绝对截止，以及从发起本次挑战起按单调时钟计算的剩余授权时长。传输耗时和两台机器的时钟差都不能增加有效时长。已验签的新裁决缩短有效期时，按新截止停止现有连接。Connect 使用部署时独立提供的公钥验签；数据 Worker 和中转通道均无签发资格。源库连接和平台访问令牌不进入签名。每次重新启动采集进程必须取得绑定新挑战值的授权；已停采代次恢复前仍须办理显式恢复。标准 Compose 发布中的 PostgreSQL 采集使用部署内的 Connect HTTPS 管理入口交换挑战与签名断言。只有 Transfer 显式启动或恢复能建立接收状态，后台只对尚未截止的接收状态发起续期。Connect 重启后需要再次显式恢复并取得新断言。

`make test-transfer-cdc-source-guard` 和 `make test-transfer-connect-management` 已覆盖签名、截止断开、重放拒绝、隔离凭据和真实 PostgreSQL 复制槽。Grant 提前到期、Connect 重启和 System 暂不可用已有独立 Hosted 证据，后者实测最后一次复核后 58.983 秒断开并保留原位点。运行中明确撤权的即时停采仍待独立 Hosted 验收，须记录撤销、拒绝续期、源会话结束和恢复后的原代次回放。

PostgreSQL 源端验收通过复制槽的 `active_pid` 和 `backend_start` 绑定本代次的原会话。对照同一时间基准下的授权截止和该会话的源库断连日志。如果只有轮询样本，报告最后一次活跃至首次非活跃之间的区间。区间跨过截止时刻时，准时停采仍待验证。Connect 重启后还须核对源库的新复制连接记录，显式重新授权后核对原复制槽及已提交位点。

### 数据面与捕获约束

1. 当前 CDC source 和 target 均允许 PostgreSQL、MySQL 8.0 或 Oracle native table；target 必须声明完整原子应用能力，一个任务只捕获一张源表。公开 capability 固定声明 `sources=[postgresql,mysql,oracle]`、`targets=[postgresql,mysql,oracle]`、`bootstrap=[initial_snapshot]`、`apply_mode=upsert_delete`。Oracle 支持普通字段和 `MDSYS.SDO_GEOMETRY`，但仍不开放普通业务 LOB；Oracle readiness 必须从 `V$PARAMETER.cluster_database` 得到明确 `FALSE`，`TRUE` 或未知值都在 capture generation 创建前拒绝。多表 connector、无主键表、RAC、ArcGIS SDE 和 Kafka target 均未进入当前实现。
2. 源表必须有稳定、非空且捕获期间不可修改的主键；Debezium record key 必须完整包含该复合主键。源主键经 `field_mapping` 映射后必须与 `target.policy.keys` 一一对应。
3. `bootstrap` 第一版只允许 `initial_snapshot`，对应 Debezium `snapshot.mode=initial`。Debezium 负责一致性 snapshot、日志起点和 snapshot/stream 无空洞交接；Transfer 只按 Infra Kafka 顺序消费，不另起 bounded snapshot 路线。
4. 初次 bootstrap 的目标表必须不存在，由本任务按固定字段映射创建。第一版不接管、清空或合并已有目标表，避免 snapshot upsert 无法识别目标残留行。
5. envelope、字段编码与内部载体限制见[Envelope 与字段编码](CDC事件与源类型.md#envelope-与字段编码)；单分区通知配置与顺序见[通知通道与时序](CDC事件与源类型.md#初始快照通知通道与时序)。
6. 数据事件与快照通知的归一化、完成判定见[事件语义](CDC事件与源类型.md#事件归一化与快照完成判定)；未知或畸形输入按[协议错误与位点拒绝](CDC事件与源类型.md#协议错误与位点拒绝)处理，不静默推进 offset。
7. delete 只按映射后的稳定目标 key 执行物理行删除，不依赖 `before` 包含完整旧行。目标必须使用 `apply_mode=upsert_delete`，目标 `PartitionedTableChangeApplyProvider` 必须真实声明并实现 `operations=[upsert,delete,skip]` 后才可开放 CDC capability；`skip` 只推进目标 ledger，不写业务行。
8. snapshot/upsert/delete 必须与目标 Provider 的业务库 apply ledger 在同一事务按 partition monotonic apply；PostgreSQL 使用 `addp_transfer.apply_positions`，MySQL 使用目标业务数据库内的 `_addp_transfer_apply_positions` InnoDB 私有表，Oracle 使用目标 schema 内的 `_ADDP_TRANSFER_APPLY_POSITIONS` 私有表。`transfer.sync_states` 继续保存 `kafka_offset/v1.next_offset`，目标提交后才允许以 runtime fencing + state version 做 CAS 推进。
9. Kafka Connect offset 是捕获位点，回答源数据库日志已捕获到哪里；Transfer committed position 是消费位点，回答目标已应用到哪个 Infra Kafka offset。两者由各自 owner 管理，任何一方都不能代替另一方。
10. PostgreSQL LSN、MySQL binlog file/position/GTID、Oracle SCN、事务 ID 和事件时间可以进入 ChangeEvent 诊断信息，但不得替代 Kafka partition offset，也不承诺把一个源数据库事务跨多行原子提交到目标；交付保证仍是 at-least-once + target monotonic apply。

### 事件编码与初始快照通知

按快照通知、来源编码、空间捕获及 Oracle 目标核对数据面。

<a id="初始快照通知与扫描验收边界"></a><a id="协议错误与位点拒绝"></a><a id="事件归一化与快照完成判定"></a><a id="初始快照通知通道与时序"></a><a id="envelope-与字段编码"></a>[CDC事件与源类型](CDC事件与源类型.md) · <a id="oracle-spatial-冻结事实与解码"></a><a id="oracle-spatial-镜像与-ddl-保护"></a><a id="oracle-源字段与捕获前提"></a><a id="mysql-源字段与编码"></a><a id="跨引擎空间编码边界"></a><a id="postgresql-空间事实与解码"></a><a id="postgresql-源字段与编码"></a><a id="源类型与空间捕获"></a>[源类型与空间捕获][doc1] · <a id="oracle-目标-schema-与-ledger-身份"></a><a id="oracle-cdc-与-bounded-写入能力"></a><a id="oracle-目标字段与空间转换"></a><a id="oracle-目标锁等待与事务回滚"></a><a id="oracle-目标应用约束"></a>[Oracle 目标应用约束][doc2]

### Schema 漂移、审批与补扫

结构审批、补扫与显式恢复分开取证，停止后再核来源清理。

<a id="审批补扫验证与验收边界"></a><a id="不可恢复变化与未支持项"></a><a id="审批-request-幂等与历史"></a><a id="审批补扫-claim-接管与失败"></a><a id="审批落库与显式恢复"></a><a id="ddl-与-infra-事务边界"></a><a id="审批提交与实时源复核"></a><a id="schema-漂移阻塞与可恢复条件"></a>[CDC审批与捕获生命周期](CDC审批与捕获生命周期.md) · <a id="捕获资源所有权与登记"></a><a id="捕获资源准备顺序"></a><a id="暂停与保留窗口"></a><a id="postgresql-任务源端指标"></a><a id="任务消息缓冲持续观测"></a><a id="cdc-任务指标历史2026-11-15-已确认"></a><a id="捕获线程与源连接健康"></a><a id="源日志恢复窗口"></a><a id="源未提交事务压力"></a><a id="捕获观测读取与验收边界"></a><a id="恢复与不可逆停止"></a><a id="恢复资格与终态判定"></a><a id="停止确认与清理顺序"></a><a id="保留对象与清理验收"></a><a id="捕获资源与生命周期"></a>[捕获资源与生命周期][doc3]

[doc1]: CDC事件与源类型.md#源类型与空间捕获
[doc2]: CDC事件与源类型.md#oracle-目标应用约束
[doc3]: CDC审批与捕获生命周期.md#捕获资源与生命周期
