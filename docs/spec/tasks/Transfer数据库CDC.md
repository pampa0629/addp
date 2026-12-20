# ADDP Transfer数据库CDC规范

[返回任务体系规范](../addp任务体系规范.md)

定义 PostgreSQL / MySQL / Oracle CDC 的配置、身份、捕获、位点、结构审批与恢复边界。通用连续同步规则见[Transfer 同步执行](Transfer同步执行.md)。

阅读导航：[契约与配置](#transfer-数据库-cdc-v1-契约postgresqlmysqloracle)、[数据面与捕获约束](#数据面与捕获约束)、[事件编码与快照通知](#事件编码与初始快照通知)、[源类型与空间捕获](#源类型与空间捕获)、[Oracle 目标应用](#oracle-目标应用约束)、[Schema 漂移与审批](#schema-漂移审批与补扫)、[补扫 claim](#审批补扫-claim-接管与失败)、[显式恢复](#审批落库与显式恢复)、[捕获生命周期](#捕获资源与生命周期)、[审批验收边界](#审批补扫验证与验收边界)。

## Transfer 数据库 CDC v1 契约（PostgreSQL/MySQL/Oracle）

数据库 CDC 第一版只允许以下三种 source provider 进入同一数据面：

```text
PostgreSQL 单表 -> Debezium PostgreSQL Connector -> Infra Kafka
  -> Transfer Continuous Worker -> PostgreSQL/MySQL/Oracle 新目标表
MySQL 8.0 单表 -> Debezium MySQL Connector -> Infra Kafka
  -> Transfer Continuous Worker -> PostgreSQL/MySQL/Oracle 新目标表
Oracle 单表 -> Debezium Oracle Connector -> Infra Kafka
  -> Transfer Continuous Worker -> PostgreSQL/MySQL/Oracle 新目标表
```

公开任务配置不暴露 provider 类型、connector、replication slot、publication、schema-history topic、Infra Kafka data topic 或 consumer group；source provider 只由 source locator 对应的 System Engine 解析结果决定：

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

Hosted 场景 `transfer-continuous-events` 的 `native_case=mysql-target` 使用临时 PostgreSQL 源和 MySQL 业务目标。它通过 Gateway 完成逐表审批、首次写入、源端加列后的阻断和批准恢复，并从目标库核对登记版本、物理表身份和业务行。System 和 Transfer API 容器分别只读挂载本身份的凭据，continuous Worker 验证两个挂载点均不可见。运行中的撤权和自然到期分别验收。以已追平目标行、目标库位点和 Transfer 位点为基线，批准失效后在源端提交更新、按主键删除和插入。须在本任务 Kafka 分区读回这三条事件，并核对原执行因目标写入权限被拒而失败，目标行与两个位点保持基线。两处同时到期后仅重新批准，不显式恢复，核验新执行沿原代次、原物理表和原位点回放三条事件，并比对两处新批准的版本与截止时间。是否通过以该次固定源码的 Hosted 报告和清理结果为准。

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

`make test-transfer-cdc-source-guard` 使用真实 JVM 与本地 TCP 对端验证签名、截止断开和重放拒绝。`make test-transfer-connect-management` 使用发布镜像、System 签发处理器、隔离授权夹具和真实 PostgreSQL 复制槽，核对原会话在授权截止之前断开。[真实 Grant 提前到期与 Connect 重启](https://github.com/pampa0629/addp/actions/runs/47477992706/job/145541923956)和 [System 持续不可用](https://github.com/pampa0629/addp/actions/runs/47492735268/job/145588937300)已经过独立 Hosted 验收。后者保持源表 Grant 有效，实测原会话在最后一次成功复核后 58.983 秒断开，等待 System 恢复期间保留原位点，随后通过显式操作从原槽恢复。运行中明确撤权造成的即时停采仍需独立 Hosted 验收。撤销精确源表 Grant 时保留尚未到期的签名，记录撤销回执、System 拒绝续期、Transfer 收到拒绝和 PostgreSQL 原会话结束的时刻。Transfer 的关闭确认日志记录任务、租户、捕获代次和收到拒绝的时刻。随后核对断连后写入源表的标记事务在显式恢复前未进入 Kafka，恢复时沿原代次和原槽回放。

PostgreSQL 源端验收通过复制槽的 `active_pid` 和 `backend_start` 绑定本代次的原会话。对照同一时间基准下的授权截止和该会话的源库断连日志。如果只有轮询样本，报告最后一次活跃至首次非活跃之间的区间。区间跨过截止时刻时，准时停采仍待验证。Connect 重启后还须核对源库的新复制连接记录，显式重新授权后核对原复制槽及已提交位点。

### 数据面与捕获约束

1. 当前 CDC source 和 target 均允许 PostgreSQL、MySQL 8.0 或 Oracle native table；target 必须声明完整原子应用能力，一个任务只捕获一张源表。公开 capability 固定声明 `sources=[postgresql,mysql,oracle]`、`targets=[postgresql,mysql,oracle]`、`bootstrap=[initial_snapshot]`、`apply_mode=upsert_delete`。Oracle 支持普通字段和 `MDSYS.SDO_GEOMETRY`，但仍不开放普通业务 LOB；Oracle readiness 必须从 `V$PARAMETER.cluster_database` 得到明确 `FALSE`，`TRUE` 或未知值都在 capture generation 创建前拒绝。多表 connector、无主键表、RAC、ArcGIS SDE 和 Kafka target 均未进入当前实现。
2. 源表必须有稳定、非空且捕获期间不可修改的主键；Debezium record key 必须完整包含该复合主键。源主键经 `field_mapping` 映射后必须与 `target.policy.keys` 一一对应。
3. `bootstrap` 第一版只允许 `initial_snapshot`，对应 Debezium `snapshot.mode=initial`。Debezium 负责一致性 snapshot、日志起点和 snapshot/stream 无空洞交接；Transfer 只按 Infra Kafka 顺序消费，不另起 bounded snapshot 路线。
4. 初次 bootstrap 的目标表必须不存在，由本任务按固定字段映射创建。第一版不接管、清空或合并已有目标表，避免 snapshot upsert 无法识别目标残留行。
5. envelope、字段编码与内部载体限制见[Envelope 与字段编码](#envelope-与字段编码)；单分区通知配置与顺序见[通知通道与时序](#初始快照通知通道与时序)。
6. 数据事件与快照通知的归一化、完成判定见[事件语义](#事件归一化与快照完成判定)；未知或畸形输入按[协议错误与位点拒绝](#协议错误与位点拒绝)处理，不静默推进 offset。
7. delete 只按映射后的稳定目标 key 执行物理行删除，不依赖 `before` 包含完整旧行。目标必须使用 `apply_mode=upsert_delete`，目标 `PartitionedTableChangeApplyProvider` 必须真实声明并实现 `operations=[upsert,delete,skip]` 后才可开放 CDC capability；`skip` 只推进目标 ledger，不写业务行。
8. snapshot/upsert/delete 必须与目标 Provider 的业务库 apply ledger 在同一事务按 partition monotonic apply；PostgreSQL 使用 `addp_transfer.apply_positions`，MySQL 使用目标业务数据库内的 `_addp_transfer_apply_positions` InnoDB 私有表，Oracle 使用目标 schema 内的 `_ADDP_TRANSFER_APPLY_POSITIONS` 私有表。`transfer.sync_states` 继续保存 `kafka_offset/v1.next_offset`，目标提交后才允许以 runtime fencing + state version 做 CAS 推进。
9. Kafka Connect offset 是捕获位点，回答源数据库日志已捕获到哪里；Transfer committed position 是消费位点，回答目标已应用到哪个 Infra Kafka offset。两者由各自 owner 管理，任何一方都不能代替另一方。
10. PostgreSQL LSN、MySQL binlog file/position/GTID、Oracle SCN、事务 ID 和事件时间可以进入 ChangeEvent 诊断信息，但不得替代 Kafka partition offset，也不承诺把一个源数据库事务跨多行原子提交到目标；交付保证仍是 at-least-once + target monotonic apply。

### 事件编码与初始快照通知

阅读导航：[Envelope 与字段编码](#envelope-与字段编码)、[通知通道与时序](#初始快照通知通道与时序)、[事件归一化与完成判定](#事件归一化与快照完成判定)、[协议错误与位点拒绝](#协议错误与位点拒绝)、[首次扫描与验收边界](#初始快照通知与扫描验收边界)。

#### Envelope 与字段编码

- Debezium payload 固定使用无 schema wrapper 的 JSON envelope；key/value converter 的 `schemas.enable=false`，`tombstones.on.delete=false`。
- 为消除 schemaless JSON 的类型歧义，connector 同时固定 `decimal.handling.mode=string` 和 `time.precision.mode=connect`，MySQL 额外固定 `binary.handling.mode=base64`。
- Oracle 普通源表字段中的 `CLOB`、`NCLOB`、`BLOB`、`BFILE`、`LONG`、`LONG RAW`、`XMLTYPE` 和原生 `JSON` 必须在 capture plan 冻结、创建 generation 之前明确拒绝；Oracle Spatial generation-owned 镜像表按冻结维度使用 XY 的 WKB `BLOB` 或 XYZ 的 GeoJSON `CLOB` 作为内部载体，不代表开放普通业务 LOB。

#### 初始快照通知通道与时序

- 内部 CDC data topic 第一版固定为单 partition。
- connector 同时固定 `notification.enabled.channels=sink`、`notification.sink.topic.name=<当前 generation data topic>`；数据事件和 `Initial Snapshot` 通知必须进入同一分区，以 Kafka offset 顺序作为快照数据先于 `COMPLETED` 的唯一时序事实。

#### 事件归一化与快照完成判定

- Debezium `op=r` 归一化为 `snapshot` 并按 upsert 应用，`op=c|u` 归一化为 `upsert`，`op=d` 使用 Kafka record key 归一化为 `delete`。
- `Initial Snapshot` 的 `STARTED|IN_PROGRESS|TABLE_SCAN_COMPLETED|COMPLETED|SKIPPED` 通知归一化为 `skip`，必须严格校验通知字段、类型和当前 generation connector name；只有 `COMPLETED` 同时产生初始快照完成语义，`SKIPPED` 只表示 connector 重启时无需再次执行初始快照。

#### 协议错误与位点拒绝

- 未知或畸形通知、`op=t|m`、空 value tombstone、来源表身份不匹配和未知 op 均视为协议错误，不得静默推进 offset。

#### 初始快照通知与扫描验收边界

协议层的 `COMPLETED` 不代表 Meta 扫描已经完成。目标 ledger／Transfer position 提交与空源表规则见[首次扫描提交条件](Transfer同步执行.md#cdc-快照完成与提交条件)，task 级 claim 与失败接管见[首次扫描 claim](Transfer同步执行.md#首次扫描-claim-与失败接管)，普通 DML 不重扫等规则见[非触发事件](Transfer同步执行.md#结构变更与非触发事件)。

扫描的精确目标与父执行来源沿[生产来源契约](生产来源与产物扫描.md#生产执行与后台扫描的来源)，提交结果、权限与实际 Meta execution／目标事实的核对见[首次扫描结果说明](../../../transfer/docs/tables/tasks表.md#首次扫描的提交与结果核对)。通知接收、位点提交、扫描提交与扫描完成分别认定，实际固定版本、失败、清理及未覆盖范围见[验证范围](../../../transfer/docs/transfer-任务语义与同步模式.md#十一验证范围)。

### 源类型与空间捕获

- PostgreSQL：[源字段与编码](#postgresql-源字段与编码)、[空间事实与解码](#postgresql-空间事实与解码)、[跨引擎编码边界](#跨引擎空间编码边界)。
- MySQL：[源字段与编码](#mysql-源字段与编码)。
- Oracle：[源字段与捕获前提](#oracle-源字段与捕获前提)、[Spatial 镜像与 DDL 保护](#oracle-spatial-镜像与-ddl-保护)、[Spatial 冻结事实与解码](#oracle-spatial-冻结事实与解码)。

#### PostgreSQL 源字段与编码

- PostgreSQL CDC v1 接受可无歧义映射到 ADDP `string|bool|int|bigint|float|double|decimal|date|time|timestamp|json|uuid|geometry` 的源字段；完整源表字段必须逐一映射且声明类型必须与真实 PostgreSQL 类型一致。
- `bytea`、数组、interval、枚举和其他用户定义类型在创建 capture 前明确拒绝，不得先启动 connector 再让运行时失败。
- Decimal 以原始十进制字符串传递；date 使用 epoch days；time 和无时区 timestamp 只允许声明精度 `0..3` 并使用毫秒编码，默认微秒精度或显式精度大于 3 的列必须拒绝，不能静默截断；带时区 timestamp 接受 RFC 3339 并按 UTC instant 写入目标 `timestamp`；JSON/JSONB 使用合法 JSON 字符串。

#### PostgreSQL 空间事实与解码

- PostGIS 只开放带 typmod 的 `geometry(<OGC type>[Z], <positive SRID>)`，不开放 `geography`、未约束的 generic geometry、M/ZM、geometry 主键或运行时重投影。
- capture generation 创建前必须从源库冻结每个 geometry 字段的 OGC type、SRID、维度和 nullable，并持久化为 generation source spatial facts；Debezium schemaless JSON geometry 固定按 `{wkb: <base64>, srid: <number>}` 解码。
- 进入 ADDP 数据面的标准中间表示仍是行内 `[]byte` EWKB 加表级 `datatype.SpatialInfo`，`geom.T` 只允许作为 native encoding 与 EWKB 转换、校验时的短生命周期对象，不进入 ChangeEvent、Provider、任务配置或持久状态。
- 消息 SRID、几何类型或维度与冻结事实不一致时按 schema drift 阻塞且不得推进 offset。
- 目标 Engine Provider 使用映射后的字段名和同一组空间事实转换为目标 native geometry；PostgreSQL 目标按此创建 geometry typmod 列。
- Debezium 的 geometry 属性名固定为 `wkb`，但真实 PostgreSQL/PostGIS connector 已验证该 base64 字节可以是带内嵌 SRID 的 EWKB。
- adapter 必须使用 ADDP 通用 WKB/EWKB 解析器，并要求内嵌 SRID、旁路 `srid` 和 generation 冻结事实一致；不得仅按 JSON 属性名强制使用标准 WKB 解码器。

#### 跨引擎空间编码边界

- 跨引擎或跨执行边界的空间链路默认复用 native geometry ↔ EWKB + `SpatialInfo` 边界，不能引入数据库私有的跨层几何对象；只有 source 与 target 通过能力声明协商出完全相同的 native geometry encoding，且链路不经过编码转换、CRS 转换或中间几何算子时，planner 才可选择 native encoding 直通。
- PostGIS `geometry` 是数据库内部类型而不是跨 Provider encoding；当前 PostgreSQL CDC 经过 Debezium 和 Infra Kafka，不满足 native 直通条件。

#### MySQL 源字段与编码

- MySQL CDC v1 只接受有符号 `TINYINT/SMALLINT/MEDIUMINT/INT/BIGINT`、`CHAR/VARCHAR/TEXT`、`DECIMAL/NUMERIC`、`FLOAT/DOUBLE`、`DATE/TIME/DATETIME/TIMESTAMP`（精度 `0..3`）、`JSON` 和 `BINARY/VARBINARY/BLOB`。
- 拒绝 unsigned、`TINYINT(1)`/`BOOL`、`BIT`、`ENUM/SET`、`YEAR`、空间类型、超过毫秒精度和 zero-date 默认值；完整字段、nullable 与复合主键顺序必须和 field mapping 一致。
- MySQL source adapter 必须按自己的 Debezium source schema 严格校验，不能复用 PostgreSQL exact source schema。

#### Oracle 源字段与捕获前提

- Oracle CDC v1 接受可无歧义映射到 ADDP `string|bool|int|bigint|float|double|decimal|timestamp|geometry` 的字段；完整源表字段、nullable 与复合主键顺序必须和 field mapping 一致。
- `NUMBER` 在 Debezium JSON 中按十进制字符串严格转换，`DATE` 与精度 `0..3` 的 `TIMESTAMP` 使用 Connect 毫秒时间编码。
- 普通业务 LOB/binary、JSON/XML、超过毫秒精度的 timestamp 及其他无法稳定映射的类型必须在创建 capture 前拒绝。
- Oracle Engine 必须另行配置 `cdc_database_name`、`cdc_user`、`cdc_password`；CDC 账号、ARCHIVELOG、FORCE LOGGING、minimal supplemental logging 和源表 `SUPPLEMENTAL LOG DATA (ALL) COLUMNS` 必须在 connector 创建前验证通过。
- Oracle source adapter 使用自己的 Debezium source schema 和 SCN 语义，不复用 PostgreSQL/MySQL adapter。

#### Oracle Spatial 镜像与 DDL 保护

- Debezium 3.6 LogMiner 不能直接稳定捕获 `MDSYS.SDO_GEOMETRY`：snapshot 只产生 JVM `STRUCT` 标识，stream 产生空值，且纯空间 update 会消失。
- 因此 Oracle Spatial CDC 不允许把原表直接交给 connector，也不允许 consumer 猜测 `STRUCT`/redo SQL。
- Transfer capture Provider 必须使用源 Engine 的 schema-owner 账号，在源表所属 schema 内按 generation 创建 ADDP-owned 镜像表、行级同步触发器和 schema DDL guard；镜像表保留原字段名和主键，按冻结空间维度转换 `SDO_GEOMETRY`：XY 通过 `SDO_UTIL.TO_WKBGEOMETRY` 转为内部 BLOB；XYZ 通过 `SDO_UTIL.TO_GEOJSON` 转为保留 Z 值的内部 CLOB，避免 Oracle Free 的 WKB 转换丢失 Z。
- 其余字段保持 Oracle native 类型。
- 行级触发器先建立，Provider 随后锁定源表并幂等回填镜像，最后 connector 只捕获镜像表，以保证 initial snapshot 与后续变化无空洞。
- DDL guard 在 generation 运行期间明确拒绝源表 `ALTER|DROP|RENAME`，避免镜像静默漏掉 schema drift；必须先 Stop 并完成资源清理后才能修改源表结构。

#### Oracle Spatial 冻结事实与解码

- Oracle Spatial generation 创建前必须通过 Oracle Engine Catalog Facts 冻结每个 geometry 字段的 OGC type、正 SRID、XY/XYZ 维度和 nullable，并持久化为 generation source spatial facts。
- connector 对镜像表固定 `lob.enabled=true`、`binary.handling.mode=base64`；adapter 只把 insert/update `after` 中的 XY base64 WKB 或 XYZ GeoJSON 转为标准 EWKB，并按冻结事实校验 SRID、几何类型和维度。
- Debezium 对 BLOB 的 update/delete `before` 可能给出 unavailable placeholder；Oracle Spatial adapter 只校验完整字段集合和稳定主键，不读取该旧空间值，delete 仍只按 record key 应用。
- 这里的 BLOB/CLOB 是 Provider-owned 内部载体，不代表开放用户 LOB CDC。

### Oracle 目标应用约束

阅读导航：[schema 与 ledger 身份](#oracle-目标-schema-与-ledger-身份)、[CDC 与 bounded 写入能力](#oracle-cdc-与-bounded-写入能力)、[字段与空间转换](#oracle-目标字段与空间转换)、[锁等待与事务回滚](#oracle-目标锁等待与事务回滚)。

#### Oracle 目标 schema 与 ledger 身份

- Oracle target schema 必须等于连接用户；ledger 必须带固定 ownership comment 并从 Engine Catalog 隐藏。

#### Oracle CDC 与 bounded 写入能力

- Oracle CDC 目标继续使用 `PartitionedTableChangeApplyProvider`；普通 bounded table write 使用同一 Oracle Engine 的 `TableWriteSessionProvider`，只创建或写入普通表和 `MDSYS.SDO_GEOMETRY`，不得注册 SDE feature class 或修改 geodatabase system tables。
- 两条能力复用同一 Oracle 字段/空间类型校验与 EWKB → SDO 转换规则，不建立 Transfer 私有 Oracle writer。

#### Oracle 目标字段与空间转换

- 当前支持 `string|int|bigint|float|double|decimal|bool|date|timestamp|json|uuid|bytes|geometry`，明确拒绝独立 `time`、decimal precision > 38 和非 XY geometry。
- geometry 边界仍是 EWKB + 冻结 `SpatialInfo`，Provider 必须校验 SRID/type/dimension 后转换为标准 WKB，并使用 `SDO_UTIL.FROM_WKBGEOMETRY` 写入 `MDSYS.SDO_GEOMETRY`。

#### Oracle 目标锁等待与事务回滚

- CDC ledger 行锁必须使用 `FOR UPDATE NOWAIT` 有界重试并检查 runtime context；锁等待取消与任何业务写失败都必须回滚业务行和 ledger。

各目标的业务行／ledger 原子提交与 Infra 位点 CAS 顺序仍沿[数据面与捕获约束](#数据面与捕获约束)。本节不扩大业务 Kafka 或 watermark 的目标范围，适用组合见[支持矩阵](../../../transfer/docs/transfer-任务语义与同步模式.md#三当前支持矩阵)；Oracle 源空间捕获维度不代表目标写入维度。既有数据面摘要、不同源／目标覆盖范围及当前标准入口缺口见[Oracle 验收边界](../../../transfer/docs/transfer-基本概念及配置说明.md#oracle-既有验证与验收边界)，不据能力或类型声明认定真实运行通过。

### Schema 漂移、审批与补扫

- 审批准入：[阻塞与可恢复条件](#schema-漂移阻塞与可恢复条件)、[审批提交与实时源复核](#审批提交与实时源复核)。
- 事务与运行：[DDL 与 Infra 事务边界](#ddl-与-infra-事务边界)、[审批落库与显式恢复](#审批落库与显式恢复)、[补扫 claim 接管与失败](#审批补扫-claim-接管与失败)。
- 历史与验证：[request 幂等与历史](#审批-request-幂等与历史)、[不可恢复变化与未支持项](#不可恢复变化与未支持项)、[实际验收边界](#审批补扫验证与验收边界)。

#### Schema 漂移阻塞与可恢复条件

- schema drift 默认严格阻塞。
- 字段缺失、主键变化、类型不兼容、geometry 空间事实变化或 envelope/source 结构变化必须在 execution metadata 保存 missing/unexpected/incompatible schema diff，并以 `schema_change_blocked` 结束 execution；任务原子进入 `status=blocked`，当前消息和 committed offset 均不得推进。
- PostgreSQL/MySQL 中唯一可在原 capture generation 内恢复的 schema change 是人工确认的 additive migration：当前阻塞消息只能包含新增字段，`missing_fields` 与 `incompatible_fields` 必须为空；新增字段必须仍存在于源表、允许 NULL、不是主键且不是 geometry。
- 服务端为该 task/generation/阻塞 execution 创建唯一 pending schema change request，并记录当前 Kafka partition/offset、schema diff 和 mapping revision。
- `GET /task-definitions/:id/schema-change` 是查询当前 request 与服务端复查建议的唯一入口；任务 JSON 不增加 `manual|additive` 策略开关。
- Oracle 第一期不开放 additive inspection/approval，任何 schema drift 均只能 Stop 后创建新任务和新目标表。

#### 审批提交与实时源复核

- PostgreSQL/MySQL additive 审批必须通过唯一 `POST /task-definitions/:id/schema-change/approve`，显式覆盖 pending request 的全部新增源字段，并逐一提交新的 target 名、`target_type` 和 `nullable=true`。
- 服务端必须重新验证现有字段、主键和待新增字段的实时源事实，拒绝重名、覆盖既有 source/target、类型不匹配、非 nullable、geometry、缺失字段或不完整审批；普通 `PUT /task-definitions/:id` 继续禁止修改已有 capture generation 的 CDC config。

#### DDL 与 Infra 事务边界

- PostgreSQL 加列审批复用目标 provider 的 schema evolution。MySQL 加列审批使用 Transfer API 专属数据库身份，在逐表写批准有效期内锁定具体业务表、复核登记物理身份并一次性执行 INSTANT 加列，复用 provider 的列定义与兼容性检查。数据库不能原地完成时审批失败，Worker 只能核验现有结构。
- Oracle target 虽实现同一 Provider 的 prepare/evolution 能力，但 Oracle source schema drift 第一期仍不开放 additive inspection/approval，不得因此新增审批分支。
- 外部 DDL 与 Infra 状态无法组成分布式事务，因此审批使用 Infra request/task 行锁串行执行；若目标 DDL 已提交但 Infra 事务回滚，重试必须先验证已存在目标列完全兼容，再完成同一 request，不能创建补偿列或第二条恢复路径。

#### 审批落库与显式恢复

- 审批完成时在同一 Infra PostgreSQL 事务追加唯一 field mapping、递增 capture `schema_revision`、把 request 标记为 `applied`，并把 task 收敛为 `status=idle, desired_state=paused`。
- 服务端随后触发目标表 Meta deep scan；Meta scan 失败不得回滚已完成 DDL/mapping revision，但必须记录并返回可观测错误。
- 用户继续使用既有 Resume API 创建新 execution，从未推进的 committed offset 恢复；审批 API 不隐式启动 runtime。

#### 审批补扫 claim 接管与失败

- Meta scan 触发固定使用 request 内的持久化 claim 状态机：`pending -> running(claim_token, lease_until, attempt+1) -> success|failed`。
- 只有 `pending` 或 claim 已过期的 `running` 可通过 CAS 取得新 UUID token；完成更新必须同时匹配 request、`running` 和 token，过期 claimant 的迟到结果不得覆盖新 claimant。
- 并发审批只能有一个 claimant 调用 Meta；进程在 claim 后崩溃时，由相同重复审批 POST 在 `TRANSFER_META_SCAN_CLAIM_TTL` 到期后接管，schema change GET 始终只读。
- 真实 Meta API 返回失败后状态固定为 `failed`，不得由重复审批自动循环重试；用户可在 Meta 使用既有手动扫描能力。
- claim TTL 是部署配置，不进入任务 JSON，并且必须大于 Meta client 的 HTTP 超时。

#### 审批 request 幂等与历史

- request 只允许 `pending -> applied`，历史 request 是 generation 内 mapping revision 审计事实。
- 重复审批已 applied request 必须幂等返回同一结果；同一 generation 同时只能有一个 pending request。
- 下一次新增字段再次阻塞时创建下一 revision request。
- task physical cleanup 随 capture generation 级联删除这些私有 request；统一 execution 和 System audit 继续保存长期审计。

#### 不可恢复变化与未支持项

- PostgreSQL/MySQL 的删除字段、类型变化、主键变化、非 nullable 新增、geometry 新增以及其他协议漂移，以及 Oracle 的任何 schema drift，均是当前 generation 的不可恢复终态，只能不可逆 Stop 后创建新任务和新目标表。
- 数据库 CDC 仍不支持 replay、DLQ、Schema Registry、Avro、Protobuf、truncate、历史补洞或全自动 DDL。

#### 审批补扫验证与验收边界

- **接口与服务回归**。`make test-transfer-backend` 中的接口用例核对 CDC 阻塞时 Resume 和失败 execution 的 Retry 返回 `409 Conflict`。服务层用例覆盖同一阻塞状态下 Start、Resume 和 Retry 的拒绝。 [恢复资格与终态判定](#恢复资格与终态判定)
- **补扫契约与回归**。审批主体、精确目标、Common 来源快照与父执行互斥按来源契约核对。请求权限、显式 Resume、公共投影、Meta 读取隔离、过期 claim 与越界拒绝沿各自入口验证。 [结构审批补扫来源](生产来源与产物扫描.md#transfer-结构审批补扫来源) · [审批与恢复](../../../transfer/docs/数据库架构.md#审批与显式恢复) · [公共观测与验收](../../../transfer/docs/数据库架构.md#schema-change-公共观测与验收) · [Meta 专项验证入口](../../../meta/CLAUDE.md#专项验证入口)
- **真实链路与历史证据**。分别核对真实身份与源目标、审批 `applied`、Meta 提交 `success`、实际扫描完成、接管故障、显式 Resume 后新 execution 的目标提交及清理。单用户和双用户审批的结论按各轮实际回执认定，固定版本、失败、清理与未覆盖项分别保留。 [精确扫描与审批证据](../../../transfer/CLAUDE.md#continuous-精确扫描与审批归属)

### 捕获资源与生命周期

- 资源归属：[所有权与登记](#捕获资源所有权与登记)、[准备顺序](#捕获资源准备顺序)、[暂停与保留窗口](#暂停与保留窗口)。
- 观测职责：[线程与源连接健康](#捕获线程与源连接健康)、[源日志恢复窗口](#源日志恢复窗口)、[未提交事务压力](#源未提交事务压力)。
- 使用边界：[安全读取与验收](#捕获观测读取与验收边界)、[恢复与不可逆停止](#恢复与不可逆停止)、[停止确认与清理顺序](#停止确认与清理顺序)、[保留对象与清理验收](#保留对象与清理验收)。

#### 捕获资源所有权与登记

- Kafka Connect 使用独立 distributed 集群。Transfer capture supervisor 是 connector 生命周期 owner；continuous worker 只消费 Infra Kafka，不在 Go 进程内嵌入 Debezium。
- connector、provider 专属资源、CDC data/schema-history topic 和 consumer group 由服务端按任务不可变的全局 `apply_identity` 与 generation 生成稳定内部名称，不接受用户自定义，也不进入 System Engine、Meta 资源树或公开任务 config。
   `transfer.capture_resources` 只保存 engine-neutral generation、connector/data topic/group、source identity 与 lifecycle 状态，并以 `source_type` 明确 provider。PostgreSQL slot/publication 只存在于一对一 `transfer.postgresql_capture_resources`；MySQL connector server id、schema-history topic name 和 ownership 只存在于一对一 `transfer.mysql_capture_resources`；Oracle schema-history topic name、Spatial 镜像表、行级触发器、DDL guard 名称及 ownership 只存在于一对一 `transfer.oracle_capture_resources`。provider 子事实必须与 generation 同事务创建并通过外键级联清理，不得在 generic 主表保留 provider 字段、兼容读取或伪资源占位。
- PostgreSQL publication 只包含任务源表；slot 和 publication 均由 ADDP 创建并拥有，不得复用或删除用户已有 replication slot/publication。
- PostgreSQL provider 初始 `slot_owned/publication_owned=false`，名称登记不等于已取得所有权。创建 Connector 前先只读检查同名槽及 publication；未取得本 generation 预留事实时，只要对象已存在就拒绝，包括同库／同表的陌生对象。两项检查均通过后，原子按 resource version 保存本 generation 的名称预留／所有权声明，再允许 Connector 创建；失败不取得声明，Stop 不删除未声明对象。已声明对象重入仍须核对槽的 database/plugin 及 publication 的精确单表范围；名称相同不能替代身份核验。未知外部结果沿已保存的声明处理，不为重试另造名称或采用陌生资源。
- 内部名字不依赖可复用的数据库数字 ID。PG/Kafka 名字使用完整 UUID 去除连字符及 base36 generation；Oracle Spatial 标识符在 30 字符限制内使用同一全局身份与 generation 的固定摘要。同一角色名字保持稳定，不同任务／generation 隔离。已有登记仍读取其唯一持久资源名，不增加旧命名的推导、查找或采用路径。
- MySQL 不创建或登记伪 slot/publication；每个 generation 使用唯一非零 connector server id。
- MySQL 和 Oracle generation 均拥有独立单分区 schema-history topic。
- Debezium 3.6 history record key 为空，因此该 topic 固定 `cleanup.policy=delete`、`retention.ms=-1`，由 Stop 显式删除，不能改成 compact 或依赖自动建 topic。
- Oracle 表级 `ALL COLUMN LOGGING` 是可被多个任务共享的 source readiness，不是 generation-owned 资源，Stop 不删除该配置。

Provider 子表字段、主键与级联关系见[Capture 资源登记](../../../transfer/docs/数据库架构.md#六cdc-capture-generation-与资源登记)；Oracle generation-owned 对象的同名拒绝、身份核验和删除顺序见[停止确认与清理顺序](#停止确认与清理顺序)。

#### 捕获资源准备顺序

首次 Start 通过租户引擎描述检查目标可用状态和能力，并用源连接实时核对源表。源端复核通过后，才取得与目标描述同版本的连接，检查目标表是否同名。同名、目标版本变化或目录检查失败时均在登记捕获代次前停止。

capture supervisor 先在同一事务登记 generation 与对应 provider 子事实，再显式创建数据 topic；MySQL/Oracle 还要创建并授权 schema-history topic，随后创建或更新 connector 并等待 connector/task 进入 `RUNNING`。

#### 暂停与保留窗口

- `pause` 只停止目标应用 runtime，Debezium connector 继续捕获并把变化写入 Infra Kafka；正常 pause 的主要代价是 Kafka backlog、磁盘和 retention 窗口。connector、Kafka 或网络故障时，还必须按 provider 独立观测 PostgreSQL slot/WAL、MySQL binlog 保留或 Oracle redo/archive log 容量风险。
- pause 的无损恢复只在 connector 健康且 committed position 未被 Kafka retention 清除时成立，不是无限期保证。暂停期间必须继续观测 connector 状态、slot/WAL lag、topic 容量和 committed position 的 retention horizon。
- 暂停／恢复请求只执行控制动作和必要的只读 Connector／源端健康检查，不调用周期观测发布，也不通过控制请求写入健康／失败快照。后台 Capture 采样统一发布当前代次的周期观测，首次创建代次的准备与初始事实仍由 Start 完成。控制检查结束后重新读取当前 generation 及 cleaning／cleanup_failed／stopped 状态；期间仅观测版本推进不阻断控制，代次变化或已进入不可逆停止则拒绝。后台观测继续使用原 generation CAS，禁止跨终态写回，不新增自动重试、锁或版本字段。

#### PostgreSQL 任务源端指标

Capture 后台按当前 generation 保存的 source identity、连接 fingerprint、PostgreSQL provider 槽／publication 及 ownership 关联读取，暂停期间继续采样。只读取任务实际源库的系统目录，不从 Infra／Business 部署选择推断来源，不扫描其他槽或业务行。公开 `capture.source_type` 与 `capture.postgresql_observation`，后者包含 status、sampled_at、expires_at、slot_active、wal_status、retained_wal_bytes、unacknowledged_wal_bytes、safe_wal_size_bytes、wal_keep_unlimited、risk_state。字节数使用精确十进制字符串，不公开槽名、LSN、数据库连接或原始错误。

查询同时核对槽的 logical／pgoutput／database 身份与本 generation 已声明的 publication 精确单表范围；槽缺失为 missing，归属／表范围不符为 identity_mismatch，读取失败为 unavailable，各自隐藏数值而不补零。retained WAL 为当前 WAL 到该槽 restart LSN 的距离；待确认 WAL 为当前 WAL 到 confirmed flush LSN 的距离，均为实例 WAL 地址距离，不是业务表变更字节、磁盘实际占用或事件延迟。safe_wal_size 为空不补零；max_slot_wal_keep_size=-1 时明确标记未设槽保留上限。

风险只按 PostgreSQL 15 原生 wal_status 表达 reserved／extended／unreserved／lost；缺失为 unknown。不新增统一容量阈值，不将 inactive 推断为日志丢失；unreserved 表示所需 WAL 不再保证保留，lost 表示槽已不可用。这与 Kafka 消息恢复窗口分开，不推断整条链路可恢复。事实口径见 [PostgreSQL replication slots](https://www.postgresql.org/docs/15/view-pg-replication-slots.html)。

`capture.delay_observation` 独立发布 PostgreSQL Debezium 当前 Connector 的 status、connected、delay_seconds、sampled_at、expires_at。Transfer 通过显式私有 Jolokia URL，精确读取当前持久 Connector（同其 topic.prefix）的 streaming MBean 四个白名单属性 Connected／MilliSecondsBehindSource／TotalNumberOfEventsSeen／MilliSecondsSinceLastEvent，不使用组件最大值，不读消息正文。-1 为尚无延迟样本，其他负值原样保留表示时钟偏差；此值为最近事件在源端发生到 Connector 处理的时间差，不是持续增长的空闲时长、复制确认时间或目标端到端延迟。event_count 使用精确十进制字符串，last_event_age_seconds 表示距最近处理事件时间；两者仅用于判别新事件、空闲和计数器重置，不读取 LastEvent 或消息正文。重复读取同一事件的高延迟不构成持续延迟。未发现 MBean 为 no_sample，失败为 unavailable；不回用旧数值，不自动重试。来源见 [Debezium PostgreSQL monitoring](https://debezium.io/documentation/reference/stable/connectors/postgresql.html#postgresql-monitoring)。

两份快照沿既有 generation CAS 持久化并通过原任务读取权限发布；在两次 Capture 采样间隔后过期。源 SQL 和 JMX 独立失败，单项缺样不隐藏另一项有效结果；终止／清理状态不再发布当前指标。MySQL／Oracle 返回空的 PostgreSQL 专属指标，不伪造同类能力。前后端、Swagger、Transfer Go／PostgreSQL T2、JMX 白名单及生命周期、Monitor CDC 浏览器门禁同次覆盖；真实部署与事件采样需应用配置后另核。

源端 SQL 观测的既有 SourceProbeTimeout 必须覆盖连接建立、PostgreSQL／TLS 握手和查询全过程。源端接受 TCP 但不响应时，也须在该预算内结束并发布当前 unavailable 快照，随后继续独立的 JMX 和缓冲采样；不能等待源端恢复后才写出已经过期的缺样，也不通过扩大有效期或验收等待来补偿连接阻塞。

#### 任务消息缓冲持续观测

Transfer Capture 后台按现有 MonitorInterval 对当前可观测 generation 持续只读采样其单分区 data topic 的最早保留位置及末端位置，并读取本任务／source identity／partition 0 的同步主状态；不读取消息正文、不加入消费组、不提交 offset、不启动 execution。此观测独立于 Connector／源连接健康，即使捕获故障也继续核对已经缓冲的消息。暂停停止目标应用而不停止该观测。

最新快照保存在当前 capture resource 的 `buffer_observation`，沿正式任务详情／列表的 `capture.buffer_observation` 安全投影发布，权限沿用 `transfer.task.read`。只含 status、sampled_at、expires_at、earliest_offset、latest_offset、committed_offset、lag_offsets、recovery_state 和 initial_snapshot_completed，不输出 Topic、Group、Connector、连接或原始错误。数值使用十进制字符串，避免 JavaScript 精度丢失；lag_offsets 为 offset 距离，不等同业务行数或精确消息数。先读取 committed position，再读取消息末端，允许并发消费下保守高估本次积压，不宣称跨系统原子快照。initial_snapshot_completed 从同一次可信已提交位置的 initial_snapshot_completed 标记取得；该位置读取失败为 null。消息代理端点不可用时仍保留该次已核对的初始快照阶段，捕获活动和延迟不依赖消息缓冲查询成功。

`recovery_state=available` 表示提交位置位于保留范围；`lost` 表示恢复起点早于最早保留位置；没有已提交位置时，generation 自建空 topic 的初始起点为 0，最早位置为 0 时为 `not_started`，大于 0 时为 `lost`。采样失败或位置异常为 `unknown/status=unavailable`，以本次缺样替换旧值；不把未知解释为零或健康。当前终止／清理状态不发布运行观测；CAS 拒绝跨生命周期发布。快照在两次采样间隔后过期，Monitor 显示过期并隐藏数值。只判断恢复起点是否被保留，不估算剩余秒数，不推断目标已经完成或源日志仍可恢复。

任务持续观测只由 Transfer 拥有，Monitor 不读取私表或自行重算。已结束 execution 的诊断保持历史语义，页面独立展示“当前消息缓冲”与“最近执行进度”。新增字段由模块 schema 版本及现有 AutoMigrate 管理；旧 execution 诊断不迁移为任务快照，不保留双轨当前指标。验证沿 Transfer Go T1、标准 PostgreSQL T2、Monitor 前端 T1／CDC T3 和 Swagger 生成／覆盖门禁；真实暂停与恢复的事件联验单独认定。

#### CDC 任务指标历史（2026-11-15 已确认）

Transfer 沿现有 Capture 后台采样，每个 UTC 分钟保存首次完成的一份安全历史，保留 7 天；不增加源端探针，不从控制请求采样，不回写已结束 execution，也不改变告警的当前观测及持续窗口。持久身份为 Tenant＋任务不可变 apply_identity＋generation＋分钟，任务数字 ID 仅用于当前定义的关联读取。只保存积压／位点、PostgreSQL WAL 字节及槽风险、捕获延迟与事件活动的白名单投影和各自 sampled_at／expires_at，以及当时的 desired_state；不保存内部 Connector、Topic、Group、槽名、连接或错误原文。各项采样独立，历史不宣称同一物理时刻的原子采样。

后台完成一轮后只读当前 generation 并写历史；终态／清理中的 generation 不新增历史，缺样或过期在趋势中明确呈现为空值，暂停任务继续记录捕获与积压。写历史失败只报告观测失败，不影响业务控制、当前事实或告警。后台每轮有界删除最多 1000 条已超过 7 天的历史，查询同时硬性过滤保留边界；无活跃任务时也清理。Stop／删除不复用旧样本，历史仅保留至到期；公开入口沿当前任务定义的原读取权限，定义不存在或不属当前 Tenant 返回 404，不因历史存在恢复已删除定义的读取资格。

唯一入口 `GET /task-definitions/{id}/cdc-metric-history?generation=<代次>&start=<RFC3339>&end=<RFC3339>`，沿 Tenant Context 和 `transfer.task.read`，不增加权限或机器读取。仅真实 continuous CDC 定义可读；generation 必须明确为正整数，窗口最长 7 天且不可查询未来，响应窗口归一到完整 UTC 分钟（当前未结束分钟不纳入）。返回 task_id、generation、start、end、step_seconds、queried_at 和 points。服务端自动选取整数分钟步长，最多 1000 点；每个区间选择最后一份真实历史，是区间末次采样而非均值／峰值。各指标独立按原样本有效期判定，以精确十进制字符串返回字节／offset 距离，延迟用秒；缺样或采样间隙输出 null，不前值填充或补零。长窗口的区间取样可能遗漏区间内尖峰，不能用于重新评估告警；告警仍消费原实时事实。不同 generation 不拼接。

Monitor 在任务链路复用共享 ChartRenderer 显示积压、捕获延迟及 WAL 保留趋势，窗口为近 1 小时／6 小时／24 小时／7 天；图形仅使用可安全表达的数值，精确整数超出 JavaScript 安全范围时显示断点并说明，不静默舍入。任务／Context／权限切换、隐藏和请求失败沿既有失效及取消机制清值。页面首次上线前没有历史，不追补旧 execution 或旧样本。

门禁沿 Transfer Go T1、标准 PostgreSQL T2、Swagger 生成及覆盖、Monitor 前端 T1／受控浏览器与构建；新增真实链路验收继续扩展原 transfer-continuous-events，不把受控页面、数据库测试或现有告警 Hosted 通过当作历史趋势的真实验收。

#### 捕获线程与源连接健康

- capture generation 的 `running` 必须同时满足 Kafka Connect connector/task 为 `RUNNING`，以及使用该 connector 实际源数据库凭据执行的最小只读探针成功。
- `connector_status` 只表达 Kafka Connect 线程状态，`source_status` 只表达 CDC 数据源连通性，二者不得互相替代；任一失败或无法完成观测时 generation 必须为 `failed`。
- Oracle 必须探测独立 `cdc_user` 连接，不得用 schema-owner 业务连接或 System Engine 的普通连接状态代替 LogMiner 捕获连接。
- 探针使用当前 System Engine 连接配置前必须重新核对 generation 冻结的 source engine、provider、database 和 connection fingerprint；连接身份变化时明确失败，不得改用新端点继续旧 generation。

#### 源日志恢复窗口

- `source_recovery` 是与上述连通状态、Infra Kafka retention 分离的 provider-neutral 恢复窗口观测，固定使用 `health=healthy|critical|unknown`。
- Oracle 由 Kafka Connect connector offset 中当前 `scn` 作为 capture position，并与 CDC 账号可见的当前 database incarnation 下 redo/archive 最早 `FIRST_CHANGE#` 比较：capture SCN 小于最早可用 SCN 时为 `critical`，仍在窗口内时为 `healthy`；offset、动态视图或时间事实不足时为 `unknown`，不得把 unknown 当作 source offline。
- Oracle 同时记录最早可用日志时间形成的事实窗口秒数和可选 FRA 使用率；未启用 FRA 时容量字段必须为空，不得伪造为 0%，也不得按 SCN 差值估算剩余时间。

#### 源未提交事务压力

- `source_transactions` 是与 `source_recovery` 分离的 provider-neutral 未提交事务压力观测。
- Oracle 通过同一 CDC 账号查询 `V$TRANSACTION`，公开活跃事务数、最老事务起始 SCN、最老事务持续秒数和合计 Undo blocks/records；无活跃事务时计数与 Undo 用量为 0，最老事务字段为空。
- 平台不硬编码“长事务”时长或 Undo 阈值，也不据此改变 capture 状态；查询失败只使该观测不可用，不能覆盖已成功的 `source_recovery` 或把 source 判为 offline。

#### 捕获观测读取与验收边界

`source_recovery` 与 `source_transactions` 两类观测均由 Transfer capture owner 持久化并通过任务摘要公开，Monitor 只能消费 owner 事实，不得直连 Oracle 或 Kafka Connect。

公共 execution 的安全字段与实时信号规则统一见[continuous 契约](Transfer同步执行.md#transfer-continuous-sync-v1-契约)；持久事实、字段显示与 Kafka 位置观测见[Transfer 诊断专题](../../../transfer/docs/transfer-任务语义与同步模式.md#65-诊断与恢复窗口)和[数据库架构](../../../transfer/docs/数据库架构.md#六cdc-capture-generation-与资源登记)。连接健康、日志窗口与事务压力不能互相代替，也不能仅凭页面数值认定实际恢复、停止或完整运行链路通过；固定版本、失败与未覆盖项从[验证范围](../../../transfer/docs/transfer-任务语义与同步模式.md#十一验证范围)定位，Oracle 的标准入口缺口另见[专项入口说明](../../../transfer/README.md#oracle-cdc-专项入口缺口)。

#### 恢复与不可逆停止

##### 恢复资格与终态判定

- `resume` 只允许从 paused 或可恢复失败状态创建新 execution，继续使用同一 capture generation、connector offset、topic 和 Transfer committed position。
- 持续 Worker 首次打开、显式恢复和自动接管时，在目标建表和快照补扫前核验本代次数据分区的实时保留范围。无提交记录时要求从 0 读取，有提交记录时要求从 Transfer 的 `next_offset` 读取。范围不可读、起点早于最早保留位置或超出末尾时，本次执行失败。分区分配与运行中拉取沿用同一规则，越界立即停止本次消费，禁止自动按时间、最早或最新位置跳转。保留原代次、目标账本及平台位点。监控快照只用于提示风险。
- 已领取的 Worker 遇到捕获失败或目标连接核验失败，未能打开读流时，仍核对本代次的恢复位置。仅对已创建 Topic 和 Connector、状态为运行中或失败的当前代次，在校验领取、任务与源身份后，使用消费侧连接只读查询分区 0 的实时范围，不加入消费组、不读取消息正文、不写目标。无法确认缺口时保留原启动错误。源端 WAL 状态和监控快照均不能代替这次核验。
- Worker 打开时读取实时保留范围，运行中收到越界错误时重新读取。只有当前分区所需位置严格早于最早保留位置时，才确认恢复位点丢失。短暂不可用、范围异常、位点超前或单独的越界错误均停止本次消费，沿用退避复核。普通业务 Kafka 不使用此阻断规则。
- 有效领取者在执行收尾事务中核对任务、当前代次和平台位点，将执行记为失败，释放租约，任务置为 `blocked`，持久保存 `cdc_buffer_loss`（代次、分区、所需位点、最早保留位点）。执行原因 `buffer_position_lost`，不排队自动恢复。Start、Resume、Pause 和失败执行 Retry 返回 409，错误码 `transfer_cdc_buffer_position_lost`。重新授权和结构审批均不能解除。永久停止请求保留阻断至捕获清理成功，清理失败时仍可重试停止。源端沿用既有捕获策略，不自动清理。管理员核对现场后显式永久 Stop，再以新任务、新目标表和逐表批准重建初始快照。
- PostgreSQL CDC 已有目标提交进度或已应用初始快照的代次，由 Transfer 捕获控制端读取本代次的提交事实，并通过现有 Connect `GET /connectors/{name}/offsets` 核验原 source partition 和可续读的 PostgreSQL LSN。已有进度的代次缺少可核验偏移、偏移属于其他 partition 或仍处于未完成快照时，恢复返回 `409 Conflict`，保留原代次、复制槽、topic 及位点。Connect 或提交事实暂时读不出时返回 `503 Service Unavailable`，可重新发起同一恢复请求。两类失败都须发生在 Connect 激活、配置变更、恢复或创建目标应用 execution 前。目标提交位点证明目标已应用的范围，不能替代 Connect 的源偏移。
- 尚无捕获代次的合法首次 Start 可以从空源偏移启动初始快照。已有捕获代次且尚无目标提交进度的中断初始化另按现有启动和恢复契约处理。目标已提交的代次不得因偏移缺失而按首次启动重新做快照。
- CDC 任务处于 `status=blocked` 时，Start 和 Resume 必须返回 `409 Conflict`。对该任务的失败 execution 调用 `POST /executions/:execution_id/retry` 同样返回 `409 Conflict`。结构变更阻断时，只有可审批的 pending additive schema change request 经专用 API 标记为 `applied` 后，任务才收敛为 `status=idle, desired_state=paused`，由用户显式 Resume。 [审批落库与显式恢复](#审批落库与显式恢复)
- `stop` 是数据库 CDC task 的不可逆终态：停止目标 runtime，停止并删除 connector，删除 ADDP-owned provider 专属资源、data/schema-history topic、consumer group 和 ACL，使原 capture generation 失效。已停止任务不得再次 start/resume；重新同步必须创建新任务和新目标表并重新 initial snapshot。
   `desired_state=stopped` 同时也是 continuous task definition 的初始值，因此不能单独作为数据库 CDC 已进入不可逆终态的判据。永久停止必须以 `transfer.capture_resources` 中当前 generation 的 `status=stopped` 为事实；尚无 capture generation 的新任务允许首次 start。`status=cleanup_failed` 表示不可逆 Stop 已开始但资源清理未完成，此时只允许重试 Stop 清理，不允许 start/resume。

##### 停止确认与清理顺序

- Stop API 必须由服务端要求显式不可逆确认，不能只依赖前端弹窗；沿用唯一 `POST /task-definitions/:id/stop` 路由，CDC task 请求体必须提交 `confirmed=true` 且 `confirmation_text` 与当前任务名称完全一致。Console 同时使用 danger 样式二次确认并要求输入任务名称，明确说明不能恢复、内部捕获资源会被删除且重新同步必须新建任务。普通业务 Kafka continuous stop 不要求该请求体，仍按其既有可恢复 committed-position 语义处理，不能混用 CDC 的终态提示。
- Stop 先等待 continuous runtime owner 释放或 lease 过期，再删除 connector，按 provider 清理 generation-owned 源端资源，最后删除 consumer group、数据 topic、MySQL/Oracle schema-history topic 及其 ACL。
- Oracle Spatial 镜像表、行级触发器和 DDL guard 则属于 generation-owned Provider 资源：创建时必须拒绝同名非 ADDP 对象，Stop 必须先删除 connector，再核对源连接、schema、源表和对象身份，随后删除 DDL guard、行级触发器和镜像表；任一步失败进入 `cleanup_failed`，不得遗留第二条清理路径。

Provider 资源只按登记的 ownership 与稳定源身份清理，source identity 必须完全匹配；连接事实变化后拒绝按旧登记清理，不按名称前缀或同名规则推断所有权。持久身份字段见[Capture 资源登记](../../../transfer/docs/数据库架构.md#六cdc-capture-generation-与资源登记)。

##### 保留对象与清理验收

- stop 不删除目标业务表、目标行、目标 apply ledger、任务定义、execution 或清理审计。任务删除和 System cleanup 必须再次幂等清理残留 capture 资源，并保留统一 execution/审计事实。

pause/stop 的真实 poll、批次、session、partition ownership 与 lease 释放沿[continuous 生命周期](Transfer同步执行.md#transfer-continuous-sync-v1-契约)。任务删除／System Cleanup 的原用户授权、精确操作登记、未知外部结果不重发及实际停止证明沿[Transfer 清理职责](../addp-cleanup体系规范.md#transfer)和[正式 Owner 约束](../addp-cleanup体系规范.md#十五已确认决策)；lease 释放或过期不能替代原 invocation 的实际停止证明。

状态保存、Stop 请求成功或资源登记存在不作为清理通过证据。标准入口、固定版本、失败与修复、清理结果和未覆盖项见[验证范围](../../../transfer/docs/transfer-任务语义与同步模式.md#十一验证范围)；Oracle 故障专项仍受[标准入口缺口与授权窗口](../../../transfer/README.md#oracle-cdc-专项入口缺口)约束，未运行、失败、跳过或未覆盖项不计为通过。
