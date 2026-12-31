# Security 投影同步与出口执行

[返回数据安全与隐私保护实现规范](addp数据安全与隐私保护实现规范.md#八protection-projection-v5)

## 八、Protection Projection v5

稳定 Schema 名称为 `addp.protection_projection/v5`。最小结构如下，完整规则按表和下文解释。

```json
{
  "schema_version": "addp.protection_projection/v5",
  "projection_id": "<uuid>",
  "revision": "00000000000000000017",
  "consumer_owner": "manager",
  "state": "active",
  "target": {"owner_module": "meta", "resource_type": "data_item", "resource_identity": "<fingerprint>"},
  "target_engine_id": 13,
  "source_snapshot_hash": "sha256:<hex>",
  "rules": [{"action": "preview", "component": {"key": "<component>", "path": [{"name": "<field>", "container": "scalar"}], "value_type": "string", "schema_fingerprint": "sha256:<hex>"}, "decision": {"effect": "mask", "algorithm": "<registered-algorithm>", "parameters": {}, "invalid_value_effect": "suppress"}, "authorizations": []}],
  "valid_from": "2026-08-31T12:00:00Z",
  "expires_at": "2026-09-01T12:00:00Z",
  "checksum": "sha256:<canonical-json-hash>"
}
```

| 字段 | 契约 |
| --- | --- |
| `projection_id`、`revision`、`consumer_owner` | consumer + target 对应稳定 ID，修订用 20 位零填充十进制字符串比较。固定 Owner 与 feed 身份见[纳管][doc2]。 |
| `state=enrolling` | 资源级 deny。source_snapshot_hash 与 rules 为空，过期仍保留纳管。 |
| `state=active` | 具备 `sha256:` 来源快照和至少一条可执行规则；严格校验 Schema、修订、checksum、期限、目标和结构。仅 feed 的 `operation=release` 解除。 |
| `rules[].action` | 按 Owner 及动作编译。profile、search_index 是不同派生动作；service_publish、ai_context 等缺执行器即拒绝。 |
| `component.path` | 由 object、array、scalar 组成，按层遍历，含嵌套数组。 |
| `decision.effect` | 默认仅 mask、suppress、deny；算法取 Common 注册表，异常值不得放宽。首期手机号用 suppress。无 filter 或假名化。 |
| `authorizations` | 仅 `effect=allow`、`subject.type=user`、正整数十进制 ID，同规则主体唯一，授权区间在投影期限内，仅可信当前主体可命中。[角色方式][doc3]独立。 |

历史日期与安装见[有效期](addp数据安全与隐私保护实现规范.md#资源保护有效期)，实际交付见[本地执行](#十owner-本地执行契约)。

结构化表的快照与组件指纹统一由 `common/dataprotection` 以规范 JSON 的 SHA-256 生成，形式为 `sha256:<lowercase-hex>`。

- `source_snapshot_hash` 使用 `addp.table_schema_snapshot/v1`，含按路径排序的全部字段。通用字段包含 `path`、标准 `type`、`element_type`、`nullable`，排除注释、原生类型、样本、统计和显示顺序。
- `component.schema_fingerprint` 使用 `addp.table_component_schema/v1`，包含记录根至目标 scalar 的每级字段结构。普通字段缺 FieldInfo.path 用单段 FieldInfo.name，动态字段用 Meta 完整路径。
- Iceberg 表在两项摘要中都纳入字段的 `iceberg.table_uuid` 和 `iceberg.field_id`。名称、结构及身份必须同时匹配。列重排或仅追加数据不改变摘要。其他格式的摘要输入不变。
- Meta 深扫从 Catalog 当前 schema 提取身份。Manager 对纳管表先核 Meta 事实，交付每页前再核 DuckDB 按该页固定元数据文件解析的字段。缺少身份、同名换列、换表或字段与投影不符时拒绝交付。存量缺证项须重新深扫、发现和复核，禁止按同名继承原值例外。字段已有临时保护且尚未复核时，身份变化不得通过重发现自动替换原规则。发现执行记录 `iceberg_previous_finding_review_required`，保留原投影和待审 Finding。管理员先复核原 Finding，再重新发现并复核新字段。新正式修订不继承原修订的临时原值授权。
- 路径重复／缺失、容器或目标类型不匹配均为结构冲突。读取前核当前 Meta 结构，序列化前按同一路径执行，不按名猜测或退回明文。

值对象、checksum、遍历与算法见[共享包](addp数据安全与隐私保护实现规范.md#十三共享包边界)。

## 九、投影变化流与 Owner 确认

Security 在发布修订的同一事务追加各 Owner 的不可变变化。固定 Tenant Service 拉取本域：

```http
GET /api/v1/security/runtime/protection-projections/changes?after_cursor={opaque}&limit=200
Authorization: Bearer <owner-service-access-token>
```

响应：

```json
{
  "schema_version": "security.protection_projection_changes/v1",
  "changes": [
    {
      "change_id": "opaque-change-id",
      "operation": "upsert",
      "projection": {}
    }
  ],
  "next_cursor": "opaque-cursor",
  "has_more": false
}
```

空 after_cursor 从本 Tenant／Owner 历史起点读取，暂无保留窗口。limit 默认 200、最大 500。cursor 与 change_id 原样回传。只有 upsert／release，release 带 target、projection_id 与 release revision。相同修订仅完整 JSON 等价时幂等（忽略空白／键序）。

### 批次安装与后置回执

### Knowledge 独立正文出口

Knowledge 是可选的 `knowledge` consumer owner，只有部署显式启用该 owner 时才生成并同步其投影。Knowledge 使用 `index` 和 `read` 两个动作，分别覆盖完整 canonical text 的分块、模型输入、索引写入，以及检索、引用回看和正文交付。它保存独立投影副本和游标，不读取 Manager 投影，也不把 Manager 的回执当作完成证明。

Knowledge 的 `text_snapshot_hash` 使用 `addp.document_text_snapshot/v2`，输入包括完整规范化正文、`truncated`、parser version 和 normalization profile。保护变换必须先作用于完整正文，再生成 parts、模型输入和搜索文档。投影缺失、过期、释放、快照不一致、旧 generation 或迟到写均拒绝；只有本地正文发布事务成功后才确认 Security 游标。启用 Security 后，引用回看不得返回原始 PDF，只能返回重新核验后的受保护文本和独立定位信息。

| 时点 | 必须完成 | 失败处理 |
| --- | --- | --- |
| 本地事务，`ProjectionChangeBarrier` | 校验整批，更新投影及纳管索引，处理库内派生结果、登记外部待清理、保存 next_cursor。 | 失败整体回滚，无游标推进或回执。 |
| 提交后，`AcknowledgementBarrier` | 等旧读取结束并核实外部派生结果（如 Service 瓦片）收敛。Manager 索引可按[隔离回执](#外部索引任务恢复与清理回执)。外部调用均在数据库事务外。 | 保留已安装投影及 cursor，新请求即用。按同 cursor 续办，成功前不确认。 |

每 Owner 单同步进程推进并确认。Backend 与 Worker 共用本域持久投影和 checkpoint。执行前内存 cursor 失配即原子重载。重启开放前重放派生清理，覆盖旧版已确认但未执行的新规则。

### 存储、升级与首次同步

`common/dataprotection/projectionstore` 独占 `protection_projection_entries`、`protection_projection_checkpoints` 及迁移。Owner 仅传 schema、consumer 和屏障，新增 Owner 核真实 PG 同构。无包外重复 DDL 或私有列。

事务先持 schema 迁移锁，再精确查 pg_catalog.pg_namespace，缺失才建。不能用锁前观察或单靠 CREATE SCHEMA IF NOT EXISTS；取证多连接竞争，失败不吞、不重试。按序登记迁移，加载前核列、类型、可空、默认、主键、索引，未知或失配时不 Ready。

存储版本独立于业务协议。中央和本地共用转换器升级结构及算法，重算 checksum，运行只接 v5。中央以 Enrollment 冻结引擎归属升级 v1–v4 当前投影及历史，缺可信前像或指纹不符即失败。保留日期、ID、revision、sequence、cursor 和纳管身份，旧租户级 allow 只迁成保护性 fallback。

`004_projection_engine_scope_v4` 事务清旧投影及 checkpoint，新增默认 false 的 initialized。`005_projection_role_options_v5` 清投影及完整 checkpoint 后重建初始化事实，Transfer 外层 schema 版本递增。正常重启接续持久 checkpoint。

首次逐页提交，末批 `has_more=false` 同事务写 initialized、投影与 cursor，空 feed 也可完成。空表或空 cursor 不证明初始化。非空 cursor 经[后置屏障](#批次安装与后置回执)才确认，中央既有回执为下界。内存、持久投影、checkpoint 和引擎索引同版切换。enrolling、过期、校验失败仍计入，release 只移本目标。

**Manager 在途读取**　HTTP（含流与索引）和 bounded execution 在查投影前登记并刷新持久 cursor，覆盖采样至保护、序列化、复制及落库。仅本租户未初始化时先释放登记，最多等后台同步 3 秒，再登记并核持久检查点。超时或核验失败拒读。回执须等所有副本的在途读取及有效 lease 的 running 结束，不代替源权限、EA 或租约。失联、过期不清登记。释放失败原进程重试，遗留须现场确认实例终止后按原身份解除。[Manager 事务](../../manager/docs/数据库架构.md#schema-收敛方式)

**数据库派生结果。** 持 checkpoint 锁绑定 cursor 与保护事实，采样时释放，提交重取并核版本及期限，与结果同事务。换版拒绝旧结果，不自动重跑。Common 管锁与版本，Owner 管结果；版本只证明投影。

<a id="外部索引任务恢复与清理回执"></a>

[两种检索适配器](../../manager/docs/数据库架构.md)均在写前固定投递 UUID，回包丢失或部分成功先隔离。Elasticsearch 在指定索引仅创建一次投递记录，同次文档修改写操作标记。只读核原索引、租户、部署代次、范围和全部成员，搜齐预期标记才确认。

- **Meilisearch**　发送前持久化 `task_correlation=投递 UUID`，由 SDK 传 customMetadata，不支持即隔离。仅存收敛元数据和回执。完整回执按原 UID 核终态。未知时限本 Owner／Tenant 自动只读查历史，限时且至多 10,000 条。仅标记、端点、索引和操作唯一匹配才 CAS 保存原 UID 与完整入队时刻。缺页、历史删除、零／多匹配、冲突或无编号留未决，不重发或补标。
- **超量历史**　[Manager 维护命令](../../manager/docs/数据库架构.md)限已隔离的 Meilisearch，按租户与投递 UUID 核单笔 `unknown`。5 分钟、100 万条、单页 1,000 条为上限。从最新连续查到 UID 0，首尾总量与最新 UID 一致。仅唯一匹配且单独复读成功，才锁内重核代次、端点、隔离及清理占用，按原条件更新 `submitted`。后台仍核终态和开放。超限、缺号、身份变化或证据不足保持隔离。
- **批量与清理。** checkpoint 事务登记批、成员指纹、共享标记和清理，核在途重叠。任一成员失效整批不发。提交后等待旧批终态再清，先核已提交／未决再领未发送。入队、超时、取消、租约结束或 HTTP 释放不证明终止。分页留阻塞项，超时保留证据及隔离。
- **隔离回执。** 旧内容未收敛不可见。显式停索引停止查询和投递，保留待办，其他功能继续，临时失联按故障。证明出口隔离及旧读结束可确认保护，物理清理另记。重开前核清旧操作；部署确认目标与代次，副本只读加入，同目标沿原代次，每次搜索／投递均核，旧代次不复活。HA 与故障范围见[索引专题](../plan/ADDP企业资源目录能力专题.md#33-搜索覆盖与故障恢复)。

**Develop 在途读取。** Gate 计本进程活动读，Notebook 看会话活动执行。Supervisor 用 running 且有效 lease，无租约本地执行用 running 且有效 EA。pending 按新 cursor 启动，已过期 running 不阻断。不改历史解锁。

```http
POST /api/v1/security/runtime/protection-projection-acknowledgements
Authorization: Bearer <owner-service-access-token>
Content-Type: application/json

{
  "applied_cursor": "opaque-cursor"
}
```

Tenant 与固定 OAuth Client 取 AuthContext，无自报 tenant_id、consumer_owner 或清单。同 Owner 回执单调幂等，倒退或非签发 cursor 为 `409 protection_projection_cursor_conflict`。

Security 只按[纳管状态机][doc2]推进生命周期，消费方从唯一 feed 拉取变化。

## 十、Owner 本地执行契约

### 请求准入与实际输出

1. **准入。** 核本 Tenant 首轮同步及当前本地索引，以服务端验证的 ResourceLocator、DataItem fingerprint 或冻结发布快照定位。已证明未纳管才走原出口，无逐字段遍历、远查策略或额外保护审计。
2. **查询证明。** 同一不可变 `QueryRuntimeProvider.PrepareQuery()` 计划按[范围规则](#查询保护的引擎范围排除)决定是否读取完整 QueryReadSet，命中才查 OutputLineage。按目录模型由 engine_id + full_name 算 fingerprint，TargetPath、默认库、顶层对象或 Owner 重析 SQL 不作证明。只读、来源及血缘归[Provider](addp引擎插件接口规范.md#读取集合与输出血缘)，验收与受保护输出分计。
3. **动作与交付。** enrolling、缺投影、无效、过期或结构失配拒绝，纳管标记保留。Security 离线仍用本地投影。active 核动作、可信主体和结构，准入及每次交付重核全部绑定期限，含空结果结构、Transfer 批次和编码前记录。先保护，再写 metadata、变换字段、交付 HTTP／Kernel 或编码。

以每个 source 的实时 Fields 校验 source_snapshot_hash 和 schema_fingerprint。Develop、Service、Transfer 分别用 query、service_execute、export。identity 沿源路径，direct 沿已证明的输出路径；敏感 derived／opaque、缺动作、结构漂移或血缘不全即拒绝。MySQL 系保留全部值依赖。只有已证明无字段值输出依赖才可空 bindings，例如仅用于筛选、JOIN、排序或分页的来源，以及经证明的常量、count(*)。

`projectionstore.PrepareQueryProtection` 用 Owner 核实的同一 SubjectReference 生成字段说明及输出。无可信人员用空主体走默认。主体不符、过期、撤销或评估换版均回落默认。临时授权只解除对应变换，功能、源权限和其他出口独立。[原值授权](Security发现与策略治理.md#72-protectionaccessrequest-与-protectionexemption)。

Develop 用同一有界 PreparedQuery 验证模板真实可读，仅返 Provider 原模板，不另发查询，不借 BeginCatalogPath 绕过。Service 表模式按冻结契约投影直接字段，由结构化计划收窄。

| Provider | 保护输出边界 |
| --- | --- |
| MongoDB | 读集含主集合及 `$lookup`、`$graphLookup`、嵌套 `$unionWith`。字段保护只支持 find、count、distinct 或透明的 `$match/$unwind/$project/$sort` 管道，允许直接别名、保留／排除与 `$ifNull: ["$field", null]`。 |
| PostgreSQL | 直接列、显式别名及单源通配符。原生读集纳入普通视图底层关系与已证函数依赖，敏感派生值或视图底层敏感值拒绝。 |
| MySQL | 已证 InnoDB 基表的直接列／别名，含 JOIN 与具名派生查询。通配符限普通单基表，表达式、聚合或多来源输出未证即拒绝。样例枚举实时字段。 |

SQL 下推只变换最终输出，筛选、JOIN、分组、排序、分页按源值。共享层根据本次血缘、动作、主体与时间生成中立值操作，已认证编译器在原 PreparedQuery 绑定，失败即拒绝。SM3、未下推类型和非 SQL 走 Go 并重核期限。下推按方言、实库等价与真实出口分别取证，遮盖结果本身不证明下推。

**PostgreSQL 分组。** 单普通表按直接列（源字段名或序号）分组，支持直接列／别名及有别名的 `count(*)`。改写前把序号绑定原列，按源值分组和排序，脱敏同值的组仍分别保留。异名输出别名、HAVING、分组集合、DISTINCT、窗口、JOIN 或其他聚合表达式暂未纳入。沿同一 PreparedQuery 证明 ReadSet、内置函数与输出血缘；敏感派生值按 derived 拒绝。

**通配符。** PG／MySQL 仅认证普通单基表的 `*`、`别名.*` 及与直接列／别名混合。输出唯一且每个敏感副本都保护。事务内锁和血缘核完整结构。一层别名分页须内外同表直接列，只改最外输出。不扩展到多层派生、JOIN、CTE 或计算。

通用执行规则：

- `mask` 只改变当前输出，不回写数据源、Meta 或 Catalog；
- `suppress` 不返回原值，结构化输出的缺失语义必须由对应 Owner 协议固定，不得用原值兜底；
- 处理完成的结果、日志、错误、搜索文档、前端状态和 AI 上下文都不得包含该决策下的原值；
- 审计只记录 Principal、Tenant、动作、目标、策略/投影版本、效果、结果和稳定原因码。

Manager 的 `downloads/file`、`storage-stream` 和 `storage-assets` 为原始字节出口，命中 enrolling／active 即拒绝。preview 不适用。`storage-stream` 同时要求含 item_id 的 DataItem locator 与叶子 storage_ref，按 ID 回查 Tenant、Engine、类型和路径。single 只读主内容、multi 只读 item.refs 成员、whole 只读 scope 内子内容。自报 fingerprint 或仅 engine_id + storage_ref 不足。

`/storage-assets/{engine_id}/items/{item_id}/{storage_ref}` 使 manifest 相对路径沿用同一 item，逐次按 ID 核叶子归属，不依赖 query。

### 查询保护的引擎范围排除

**Graph。** 浏览、搜索、展开、路径、Schema、分析、知识服务（含公开入口）及返回原生身份或空间映射的写操作，均由 `graph_read` 守卫。Neo4j／FalkorDB Provider 证明完整业务 graph leaf，`RequireCatalogPathUnmanaged` 要求该叶子已同步且未纳管，System 独立判源权限。此证明不能用于任意 Cypher 或 Develop 查询。Graph 无字段 Policy、属性脱敏及原值豁免。迁移为未退出目标补投影，releasing 补 release，不复活历史。首次同步、旧读终止与续拉见[五方屏障][doc2]及[批次回执](#批次安装与后置回执)。

**范围证明。** v5 `target_engine_id` 取 System 永久 Engine ID，按[冻结目标](addp数据安全与隐私保护实现规范.md#三类型化专业资源引用)验证归属，参与修订、存储及 checksum，非引擎资源无需绑定。Provider／Runtime 证明同次读取的全部 Engine（含联邦），外部表、导入、过程、用户函数、复合库或动态来源未证则 unknown。当前连接、路由、locator、词法及自报 ID 都不足。Common 统一执行：

1. 进入[共用准入][doc1]的读取屏障。首次同步与保护索引见[同步与回执](#九投影变化流与-owner-确认)。
2. 只有两侧范围可信且不相交时跳过 Security 的 ReadSet／OutputLineage，功能、来源、只读、资源限制照查。
3. 相交或未知时核同计划完整 ReadSet，命中再查输出血缘与字段规则，证明不足拒绝。实际 I/O 用原查询、参数、连接、身份及 Runtime 配置。图结果走独立 GraphQueryProvider。

**Spark。** 原 Driver 用 Catalyst 证明范围及表读集，Develop 在屏障内核源 Catalog Model 和权限，同 Driver、同计划执行，首期限未纳管。Runtime（8098）的 `POST /api/v1/queries`、`POST /api/v1/queries/{query_id}/execute`、`DELETE /api/v1/queries/{query_id}` 绑定 Tenant Develop 服务、execution／EA、SQL、参数与连接快照。准备及等待共限 120 秒／2 并发；拒绝、逾期及结束回收 Driver，取数前后复核。只接受普通 PG heap（无继承／分区／RLS、内置类型）和 MySQL InnoDB，持原生元数据锁至结束。PG 用 FROM ONLY、固定 `currentSchema=pg_catalog` 与限定名称，其他源保持未知。[联邦准备契约](addp引擎插件接口规范.md#联邦查询准备与保护读取计划)。

**Neo4j 本地只读。** 同一 PreparedQuery／PreparedGraphQuery 绑定语句、参数和连接。Common 用 github.com/cloudprivacylabs/opencypher v1.0.0 的 openCypher 9 ANTLR 树，SHOW DATABASES 验 standard 物理库，SHOW FUNCTIONS 验 isBuiltIn。别名、复合库、过程、LOAD CSV、多语句、自定义函数或未知扩展返回双语 local_read_unsupported。可用 $row_limit 避开保留字。只证实例范围，同引擎存在保护而图来源未证即拒绝。

2026-10-17 固定 neo4j:5-community 的 EXPLAIN 将 MATCH 和远程 LOAD CSV 均标 READ_ONLY。只观察分类，两条均未执行。AccessMode 与读副本只管路由。[驱动事务文档](https://neo4j.com/docs/go-manual/current/transactions/)。

**验收。** 见[同步、在途与生命周期][doc4]，覆盖不相交、同引擎未纳管、命中、未知／外部／联邦、换绑和跨 Tenant。除[通用入口][doc4]外，执行 `make test-module MODULE=common GO_ONLY=1`、`make test-common-postgres`、`make test-security-postgres`、`make test-develop-postgres`，核 CI 自动发现与 Hosted 登记。

`make test-common-neo4j` 沿 test-integration 和 Release/T2 common-neo4j 登记。独占 Compose、固定镜像摘要、随机凭据、回环端口，核范围排除、同引擎拒绝、图／表、有界不可变计划、外部源拒绝及零容器／卷／网络残留。模板、正式图查询分验。个人 Console 由用户按标准生命周期重启 Common 消费模块。Hosted 实际部署 Security 并核网络，发消费身份前以 System `--wait-protection-owners` 只读查各 Owner 持久 initialized，不能以全局 Ready 代替或改投影、checkpoint、增权、重试业务拒绝。Hosted 核纳管拒绝和另一实例未纳管，同引擎其他图放行、属性脱敏未覆盖。[Graph 场景](testing/scenarios/数据保护.md#graph-protection)。

### 10.1 Manager `profile` 动作

profile 从同组件 preview 派生：deny→deny，mask／suppress→suppress。无独立 allow、mask 或算法，配置页只编辑 preview 并展示剖析推导结果。

写读共用幂等移除器。落库前 suppress 移除敏感组件、全部祖先容器及 Top N、min/max、分布、基数、空值、类型等相关全局观察，field_count 只计可见字段。读取核源权限、投影、完整 Meta 路径、类型与指纹。已移除字段缺席正常，未知规则或路径失配拒绝。拒绝时停轮询、清旧结果、标不可读，保留执行状态。

纳管只准 kind=all，kind=condition 待条件值保护。upsert、换版、release 均在[安装事务](#批次安装与后置回执)清历史统计及配置中的条件原值，退出后须重新剖析。

### 10.2 Develop 当次原值结果与脱敏历史

历史只保存默认保护，迁移单向移除 protected_query_history，留默认结果、状态与审计。当次主体取 EA，原值不落数据库、metadata、事件、日志或导出配置。

`GET /executions/{execution_id}/result` 只从同 Backend 内存向原真实 User 交付。核成员、授权版本和功能，拒绝 Service／Agent TaskProvider。逐次以当前投影、主体、冻结血缘与默认语义重判。授权到期或撤销删原值及捕获标记、回落默认；结构或默认语义变化拒绝旧结果。缓存按序列化计限 128 份、64 MiB、单份 8 MiB，最多五分钟且受投影和授权较早截止约束。响应 no-store。超限不暂存，重启、跨实例未命中或淘汰仅返默认，重新授权或再查原值须重查。列表、历史、Monitor、TaskProvider、导出各走默认。

Iceberg 联邦查询在纳管前保存的默认预览可能包含原值。执行列表省略该预览。本人读取历史详情或当次结果时，Develop 按执行时冻结的来源引擎版本、完整目录路径和表 UUID 核对 System 与 Meta 的当前事实，复用 System 的 Develop 结果来源读取检查，按当前普通用户核验 read Grant，并要求 Security 当前投影允许读取未纳管表。表已纳管、权限不足、身份不符或无法核验时，历史详情保留执行状态并省略 `metadata.result`，当次成功执行的 `/result` 返回 403 `data_protection_required`。不改写执行记录，不重新查询或申请存储凭据。

Iceberg 联邦明细查询允许单表 `SELECT *` 或直接选择带引号的顶层字段，可用 `AS` 指定带引号的别名，可附带 `LIMIT`。DuckDB 用双引号，Spark 用反引号。字段必须唯一，输出名不能冲突。在 `LIMIT` 前可用 `WHERE` 对带引号的顶层源字段做比较，多字段条件仅用平铺的 `AND` 连接，拒绝 `OR` 和括号。int、bigint、bool、string 可用 `=`、`<>`，已冻结的任意原生顶层字段可用 `IS NULL`、`IS NOT NULL`。空值判断只核对字段身份、类型和可空性，不做值转换。整数另支持大小比较，以及用 `AND` 连接同一列的上下界。字面量必须匹配源类型，字符串用单引号并双写内部单引号，不允许反斜杠。禁止用输出别名解析过滤列。表达式、其他条件、排序、连接、偏移、多表及未按要求引用的字段或别名在准备阶段返回 422 `iceberg_query_unsupported`，不申请存储租约。纳管表仍整表拒绝 Develop 查询，包括使用别名或已有个人原值例外的查询。

显式选择和过滤字段按原生 ID、表 UUID、类型和可空性分别冻结。过滤只决定行是否入选，不能增加输出列。执行恢复和结果回读均须从原 SQL 重建条件并核对操作符、类型和精确值，再按当前 Meta 核实源字段。存量单字段执行只在恢复或回读时将原 `field` 和 `terms` 在内存中包装为一组，保留原执行和审计记录。缺少原 SQL、冻结身份或条件证据时拒绝恢复和内容交付，禁止用当前同名列补全。执行和结果回读必须匹配原语句的字段顺序、别名和显式选择标志。旧记录若缺少标志却使用选列语句，拒绝交付。字段同 ID 改名且旧名未被复用时，重新按 Meta 当前名称定位，保持原查询输出名。删除、同名重建、交换名称或结构不匹配均拒绝。

**Iceberg 读取委托。** Meta 在授权事实中附带 `iceberg_field_digest`，按列序对表 UUID、原生字段 ID、名称、标准类型、可空性及 Decimal 列的精度和小数位计算摘要，独立于 Grant 的边界哈希。仅基础扫描、缺少字段身份或无法证明完整结构时，仍能核对表级授权边界，内容读取须先补齐深扫事实。合法查询在准备阶段缺少完整字段元数据时返回 422 `iceberg_metadata_incomplete`，提示管理员对该表深扫并核对结构，不自动扫描或签发租约。该错误不表示已确定从未扫描。

Manager 和 Develop 在各自的 Security 读取屏障内提交冻结的 `field_selection`、DataItem 指纹和保护状态。Develop 联邦读取仅允许已核实未纳管的来源。Manager 纳管预览在本地核验全部预览规则后提交共同的保护结构摘要和最早到期时间。System 信任经过服务身份认证的 Owner 对当前纳管状态的判断，在签发和一次性兑换时按同一租户、完整路径、当前 Grant 和 Meta 有序摘要核对源结构。Develop 显式选列时附带完整的 `source_fields` 供 System 验证选择是源结构的子集，运行时只收到获准的有序输出和可选的行选择依赖。未声明支持选列的运行时无法兑换显式选列引用。纳管时还用原生字段身份重算 Security 结构摘要，并限制委托期限。保护规则、个人原值例外和脱敏执行均留在 Owner。System 不订阅 Security 规则流，读取请求不回调 Security。

仅未纳管表的 Develop 查询可提交 `filter.groups`。组间按 AND 合取，按源字段首次出现顺序排列，组内保留原条件顺序。每组只允许一条比较或判空，或同一整数列的一对上下界。每个字段必须不带别名，按表 UUID、原生字段 ID、名称、类型和可空性匹配同一份源结构。即使过滤列不输出或只用于判空，也须核对身份和整表保护事实。无过滤时省略 `filter`，空组、重复身份及别名遮蔽均拒绝。

**Iceberg 无分组聚合。** Develop 允许在单表使用 `COUNT(*)`、`COUNT(列)`、`MIN(列)`、`MAX(列)`、`SUM(列)` 和 `AVG(列)`，每项都须以 `AS` 指定带引号的别名。沿用明细的列引用和 WHERE 语法。拒绝混选明细、DISTINCT、GROUP BY、HAVING、窗口、显式 LIMIT 和操作符之外的表达式。内部 `aggregate.measures` 按输出顺序保存非空统计项，每项含操作和显式别名。别名不允许重名或遮蔽任何源列。`count_rows` 无字段，`count_value` 绑定 int、bigint、bool 或 string，`min` 和 `max` 只绑定 int 或 bigint。聚合与明细选列互斥，必须提供完整 `source_fields`，即使只计行数。统计参数和 WHERE 各组须逐一匹配同一份原生字段身份，整表须已核实未纳管。个人原值例外不放宽限制。兑换方还须显式声明 `supports_aggregation`。完整源结构不会作为明细列下发。

DuckDB 与 Spark 在固定快照上先执行删除与筛选，再对全部命中行一次聚合。只接受偏移 0、上限 1 的单行响应，不允许下一页。`applied_measures` 按编译顺序回报操作、别名和有参项的原生字段 ID。计数是非负、不可空的 bigint，极值保留源整数类型且可空。空集返回零计数和 NULL 极值。派生列不标原生 ID。Develop 核对完整回执、输出结构、整数范围与计数和极值间的关系，交付前复核来源与授权。恢复和回读从原 SQL 重建统计项及过滤组，拒绝不一致的绑定。回读另核内部 `iceberg_receipt` 与单行预览，回执不包含元数据路径、字面量或原值，不向浏览器交付。

**Iceberg 分组聚合。** Develop 支持单键或复合键分组。SELECT 先按 GROUP BY 顺序列出所有带引号的顶层原列，再列出至少一项上述统计。键只允许 int、bigint、bool 或 string，禁止键别名、重复键、隐藏键、表达式、序号、HAVING、排序及显式 LIMIT。键、统计参数和未输出的 WHERE 字段可以复用同一列，各角色仍按原顺序与同一份 `source_fields` 核对表 UUID、原生字段 ID、名称、类型和可空性。恢复时按原 SQL 重建绑定。任一列纳管、保护事实不明或身份不符均拒绝整句，个人原值例外不放行。

System 仅接受 Develop 的分组委托。`aggregate.keys` 为非空有序键列表，禁止 null 和空数组，省略仅表示无分组。分组必须同时绑定 `group_limit`，按原任务结果上限与单页容量取小值，允许 1 至 2000，不能使用明细预取多一行的上限。其他请求不携带组数上限。一次性引用同时绑定统计项、过滤组、分组键、组数上限及原操作范围。兑换需声明 `supports_aggregation`，且 `max_group_keys` 不小于键数，缺省为零，独立于过滤组容量。DuckDB 和 Spark 在同一固定快照上先执行删除与筛选，随后原生分组。按声明键序逐列升序，NULL 最后，字符串按 UTF-8 字节序，布尔值 false 在前，整数按数值排序。只在完整分组后探测多一组，超限拒绝整批，不裁剪或返回部分统计。

分组结果单页交付，偏移为零，上限与委托一致。空集返回零行和完整结构。键保留原生身份，统计列无原生 ID。`applied_keys` 按实际编译顺序列出键的原生 ID，非分组查询不携带。Develop 逐项核验分组、统计、过滤三份回执，复核键元组严格递增、列结构、行数和统计值。各组的行计数必须为正。执行恢复和历史回读均核对冻结范围，回读不重算，撤权或纳管后仅保留审计信息。

**Iceberg Decimal 源列。** 顶层 Decimal 字段在表 UUID、字段 ID、名称、类型、可空性之外，还绑定精度 p 和小数位 s。Meta 从同一份 Iceberg schema 的 `decimal(p,s)` 解析，要求 1 ≤ p ≤ 38 且 0 ≤ s ≤ p。通用字段事实中的原生声明与数值属性必须一致。冻结字段和 System 读取委托使用 `decimal: {"precision":19,"scale":0}` 这样的成对值，零小数位也须显式传递。其他原生类型省略该对象。派生聚合结果不带此源列身份。

Meta 有序摘要、Security 表结构快照和组件指纹使用相同的 p、s。System 在签发时核对当前事实，兑换时再比对 Catalog 返回的完整源结构。运行时还要核对固定快照和实际返回列，空页也不例外。Manager 校验返回结构和游标。Develop 在恢复和回读时重新核对已冻结的字段。涉及 Decimal 的旧绑定若缺失精度或小数位，禁止用当前值补证。旧 Meta 记录缺失精度需重新深扫，结构变化后原保护须经管理员复核。不得自动继承原值例外，也不据此新授或撤销 DataItem Grant。

**Iceberg 整数 SUM 和 AVG。** Develop 允许单表全局或分组统计，可组合 WHERE。仅接收顶层 int、bigint 原列，按上述规则冻结每个参数、别名、分组键和隐藏过滤列。`integer-stats/v1` 拒绝完整源结构含 Decimal 的查询，包括未输出的 Decimal 列。Decimal 聚合尚未开放。任一列受保护或保护事实不明都拒绝，个人原值例外不放行。

有 `sum` 或 `avg` 时，`aggregate.integer_stats` 必须为 `integer-stats/v1`，其他计划省略。System 在签发和兑换时核对完整计划，兑换方除满足原有能力外还必须以 `integer_stats` 声明相同版本。规则要求固定快照行数上界不超过 2⁶³−1，先将每个整数扩大为 decimal(38,0) 再累加，按非空数求平均并只舍入一次。SUM 和 AVG 分别派生可空 decimal(38,0) 和 decimal(38,18)，中点远离零。非空数为零时两者均为 NULL。不能证明上界、累加越界或非空计数为正却返回 NULL 时拒绝交付。

DuckDB 与 Spark 只累计固定快照数据清单中的新增行数和已有行数，删除前的数量作为上界。Spark 在单次查询独立会话中核实 ANSI 模式。每个统计项跨组累计非空数不能超过上界。每个 `sum` 和 `avg` 的 `applied_measures` 回执须单独附上 `integer_stats` 版本，其他统计不携带。运行时只返回所选列，不回传内部累加器。SUM 使用规范十进制整数文本，AVG 固定 18 位小数。拒绝 JSON 数字、指数、前导零、负零及超出精度的文本。Develop 对当次结果和历史回读使用相同校验，按输入类型、已选计数及极值核验范围和 NULL 一致性。同列同时选择 SUM、COUNT(列) 和 AVG 时精确复算平均值。任一组或回执不符，整批拒绝。重新核实授权与保护事实后才能交付，失权或纳管后仅保留审计信息。

System 在签发和兑换时逐组核验，将全部字段和类型化条件绑定到同一个一次性引用。引用使用 `system.iceberg-read/v5`，升级前签发的短时引用失效。兑换方以 `max_filter_groups` 声明能执行的组数，缺省为零。组数超限时拒绝兑换，禁止截断。DuckDB、Spark 在同一固定快照上解析全部字段并执行合取，明细再投影、排序和分页。每个过滤页（含空页）的 `applied_groups` 由实际编译的条件生成，仅回传每组原生 `field_id` 和有序操作符 `ops`，禁止携带常量。Develop 按冻结顺序逐组核对，缺项、多项、错序或使用旧 `filtered` 回执时丢弃整次结果。无过滤时省略回执。

Manager 的翻页游标固定有序字段摘要和首次快照。System 交付存储凭据前核对同一次 Polaris 响应中的当前结构。若 Meta 仍是旧结构，此时可能已向 Catalog 请求租约，运行时不会收到失配的凭据。读取中的改名、列重排、同名换 ID、类型或可空性变化均需重新冻结。保护结构摘要仍不区分列序，受保护字段身份或路径变化仍须按既有流程复核。

工作台按截止清原值并周期复核撤权，迟到响应不能恢复。历史不自动重查，重查不保证原快照，已发数据不可追回。清空、切换或退出时作废旧预检、确认、创建、结果、授权及导出观察，清对话框和等待。接收及保存 Blob 前检查取消，迟到响应不得更新页面、通知或轮询。后台沿历史读取及执行中的换引擎限制。

Develop 数据库连接继续使用 Common ORM 值过滤器：保留参数化 SQL 结构、耗时、行数与级别，不展开绑定值或驱动回显；错误链、事务和实际绑定值保持不变。旧运行日志与备份副本清理不属于本次产品开发范围。

### 10.3 Service `service_execute` 动作

REST Query／OGC Features 共用结构化内核的 `service_execute`。沿[共用准入][doc1]先保护，再格式化及审计，suppress 同步移除值和字段事实。

**排序与令牌。** 按完整有效排序字段核血缘及规则，仅将排序字段推迟到 Go 变换。用原排序值生成随机 nonce 的 AEAD 不透明 cursor／feature ID，再保护、去除隐藏排序字段并格式化。其他字段可下推，拒绝旧明文签名令牌。CSV 和 GeoJSON 同样在保护后生成。

缺完整 PreparedQuery 读集或血缘的联邦、图查询，以及缺独立执行器的查询辅助、样例、瓦片或 `service_publish` 仍按资源级拒绝，不套用其他出口策略。

用户选择范围见[可选方式][doc3]，候选、配置及准备见[Service 查询发布规范](../../service/docs/architecture/查询发布与执行.md#登录用户的角色脱敏选择)。发布快照只存输出契约，别名、候选和选项不构成源授权或新血缘。Go、PG、前端、Swagger 与正式登录 T4 分验。

预览绑定当前定义与最新请求，启动新请求清表及续页，失败显示原因。定义变化或停用作废请求，迟到响应不得改结果、错误、游标、通知或 loading。

### 10.4 Transfer `export` 动作

`export` 表达受保护数据离开源 DataItem，Transfer 任务类型仍为 `sync`。字段级保护只开放 bounded＋snapshot，须在映射、转换、空间处理和写出前按[共用准入][doc1]执行。诊断及血缘不留原值。

| 路径 | 独立保护位置 |
| --- | --- |
| Native TablePipeline | 以服务端精确 ResourceLocator 和实时表结构核投影，在统一 `BatchData` 上保护，不按 engine_type 分支。 |
| 查询导出 | 消费同计划 ReadSet／OutputLineage。已验证可证明的 PG 查询及透明 MongoDB `$match/$unwind/$project/$sort` 管道；表达式沿 Provider 契约。 |
| MongoDB collection → `mongodb_extended_jsonl` | 核精确集合及当前 Meta 结构，保留 BSON 标量类型完成保护后再编码 Canonical Extended JSON，不反解析成品或借预览值。 |

未认证查询、raw copy、水位增量、Kafka 有界回放、连续／CDC 与其他编码源维持资源级拒绝，待字段、结构及屏障验证。

### 10.5 保护配置的展示与资源定位

字段详情分别展示当前投影方式及同步、检测／治理依据。默认基线与各出口 Policy 分行。展开参数与异常处理。Finding explanation 提供实际投影，只有配置则只展示配置。缺算法标不可用，不推断已应用或可读原值。

Manager“查看/配置”携标准 locator 进入既有 Security 页面。当前 User 先读 Meta item，再用纳管分页按精确身份查找。存在就打开原详情，明确不存在且有创建权限才打开纳管窗。不发送 action=enroll，不把错误或迟到响应当作无记录，不自动创建。读取按 security.enrollment.read 和 Meta 目录权限。

### Manager 内容检索与派生清理

显式区分两类索引，禁按 data_item_type 或空字段推断、回退原文。

- `technical_metadata` 只收 Meta 的 DataItem 身份、名称、路径、类型、字段结构与规模，不含业务行、值、正文、预览和派生内容，不消费 search_index。表／集合仅走此类。
- `extracted_content` 按[共用准入][doc1]核独立 search_index 规则和执行器，范围见[全文索引](#manager-文档全文索引)。

安装、换版、release 与启动重放按[批次屏障](#批次安装与后置回执)登记 purge，沿[外部索引规则](#外部索引任务恢复与清理回执)收敛旧全文和迟到写。核 Tenant／文档身份，用白名单强类型技术事实完整替换，删除正文、派生值和旧字段。缺技术快照只留合法身份，无文档不占位，身份缺损继续隔离。禁回读或复制业务值。

purge 前只读失败可重排，已提交只按原回执。资源删除独立 delete，不改旧操作类型。`make test-manager-postgres` 的真实 PG／Meili 核技术与正文共存、未知字段、重启、缺失、原子认领和回执。T1 另核迟到写、丢回执、重排，真实 Online／HA 独立取证。

### Manager 文档全文索引

Manager 对 `extracted_content` 重算[正文快照哈希][doc5]，与本地投影一致后才执行 `search_index`。虚拟标量 `$document.text` 独立于引擎字段路径，保护整份全文索引载荷。执行器必须覆盖正文、预览、标题、作者、关键词、标签、描述及 Metadata 中的所有字符串，包括高亮所用内容与派生属性。

[doc1]: #请求准入与实际输出
[doc2]: addp数据安全与隐私保护实现规范.md#五纳管状态机与激活屏障
[doc3]: Security发现与策略治理.md#711-默认方式与角色可选方式
[doc4]: addp数据安全与隐私保护实现规范.md#十六测试与验收
[doc5]: Security发现与策略治理.md#文档正文受控样本
