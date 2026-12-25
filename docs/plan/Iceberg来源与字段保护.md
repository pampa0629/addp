# Iceberg 来源与字段保护

[返回 Iceberg 接入验收清单](Iceberg接入验收清单.md#公有云准入与来源验证) · [四组 Hosted 证据](#develop-四组-minio-hosted-结果) · [本机样表与授权](#本机-console-双引擎直接投影复验) · [条件过滤](#本机-console-条件过滤复验) · [多字段 AND](#本机-console-多字段-and-复验) · [聚合](#本机-console-双引擎聚合复验)

## 公有云准入与来源验证

### Iceberg 字段演进与 Security 保护审查

**缺口基线**　`9e4b00515`（2026-12-12）固定表 UUID、DataItem 与预览投影，对比更新／保留旧 Meta 时的结构和输出。能按字段 ID 读数不足以证明保护连续。

[Iceberg 插件](../../common/engine/plugins/icebergrest/facts.go)在 `native.schema` 中保留原生字段 ID。[Meta 提供给 Security 的事实](../../meta/backend/internal/service/metadata_query_items.go)使用标准字段。[公共校验](../../common/dataprotection/table_schema.go)按路径、标准类型、元素类型和可空性计算整表快照与组件指纹，排除顺序和原生 ID。[Manager](../../manager/backend/internal/api/explorer_handler.go)先核 Meta 字段，再由[预览入口](../../manager/backend/internal/preview/preview_provider_database.go)核当前页字段，交付前应用[输出保护](../../manager/backend/internal/api/preview_protection.go)。

| 场景 | 本地组件结果 |
| --- | --- |
| 原始结构、仅重排 | 整表快照与组件指纹保持一致。普通主体看到掩码，原值获准主体看到预期原值。 |
| 单列改名、删除受保护列 | 更新后的 Meta 结构未通过旧投影校验。保留旧 Meta 时，两个主体均在页面字段复核时被拒绝。 |
| 删除后同名重建、原生字段与路径的对应关系变化 | 发现原生身份发生变化但标准结构仍匹配的情况。旧掩码或临时原值授权可能作用于不同字段，须复核。 |

Manager Go T1（`make test-module MODULE=manager GO_ONLY=1`，`-overlay`）覆盖 6 组结构 × 普通／临时原值主体。插件、序列化、投影校验和预览保护实跑，REST Catalog、页面数据、许可与投影用夹具。现场、审批、Polaris 实库和 Hosted 页面另验。修复见[字段身份与保护复核](#iceberg-字段身份与保护复核)。

Develop 经[联邦执行准备](../../develop/backend/internal/service/federated_query_service.go)和[本地保护门禁](../../develop/backend/internal/protection/gate.go)拒绝纳管表查询，不能套用 Manager 结论。

### AWS S3 准入核查

**待验**　2026-12-11，`2ade36ea4`。本机未见 AWS 凭据，所查仓库和 Environment 未见角色或 warehouse，Hosted 只有 MinIO／RustFS。AWS 登记、签发、扫描、授权、预览与撤权均未实测。

**Polaris 1.9.1**　隔离 AWS 通用桶与专用前缀，配区域、IAM 角色信任及匹配的 External ID（如用）。服务身份经 STS 承担 Catalog 角色，按表路径和 Catalog 权限签发。ADDP 仅授目标表读取，须核前缀等于表位置、有效期 ≤1 小时。同凭据读已知本表对象成功，读已知邻表对象和写本表均 403。只记范围、期限与状态。[Polaris AWS S3 配置](https://polaris.apache.org/releases/1.9.1/configuration/configuring-polaris-for-production/configuring-aws-s3-cloud-storage-specific/) · [凭据签发参考](https://polaris.apache.org/releases/1.9.1/vended-credentials/)

**S3 Engine**　显式填 `bucket` 与实际 `region`，以 `s3:ListBucket` 对该桶 `HeadBucket` 并从桶根发现。省略区域可能先触发 `GetBucketLocation`。System 表单接收区域与 STS 令牌，随凭据加密，响应脱敏。受控 HTTP 已核显式区域、令牌随探测、列举和读对象发送，桶 403／404 拒绝探测。System 已测轮换与表单。[AWS S3 操作权限](https://docs.aws.amazon.com/AmazonS3/latest/userguide/using-with-s3-policy-actions.html)

**业务取证**　Meta 扫描记录 DataItem、指纹及表 UUID。System 给普通用户精确 `read`，经 Console／Gateway 取 Manager 首屏与游标。管理员撤同一 Grant 后，原会话用旧游标须 403 且无数据。保存各步与清理回执。

### Iceberg 字段身份与保护复核

2026-12-13 本地隔离，限顶层。表级 DataItem、Grant 不变，字段保护另核表 UUID、原生字段 ID、路径、标准类型、可空性。缺身份须深扫，不按同名继承旧例外。

| 层次 | 实测结果 |
| --- | --- |
| Meta 和 Manager Go 测试 | Meta 对仅有基础扫描、缺少字段身份或表 UUID 不一致的记录拒绝提供字段保护事实。Manager 同时测试普通用户和持有效临时原值授权的用户。原结构和仅调整列序时，前者看到掩码，后者可见原值。改名、删除、同名换 ID、交换两列名称、同名换表、身份缺失六种情况都拒绝返回预览页。已分别覆盖 Meta 已更新与 Meta 仍旧、实际页已变化。 |
| Security 发现与复核 | SQLite 与 PostgreSQL 的 `iceberg_field_identity_requires_review` 均通过。首次测试复现了未复核的临时保护被重发现替换。修复后，无关列新增可以继续发现。受保护字段身份改变时，发现执行返回 `iceberg_previous_finding_review_required`，保留原待审 Finding 和投影。多字段只复核一项仍不能替换其余未审规则。已正式评估的字段重发现后仍按旧指纹拒绝。复核新字段后原值例外为 `superseded`，原获批主体只见掩码。 |
| DuckDB 1.4.5 真实文件 | PyIceberg 生成同一快照的四版元数据。仅指定快照 ID 会继续返回旧列。使用租约固定的元数据文件并核实其当前快照和表 UUID 后，实读依次为 `station#3 / note#4`、`name#3 / note#4`、`name#4 / note#3`、`name#4 / note#5`。四次结构摘要不同，最后一版新列在原数据行上为 null。 |
| Polaris、MinIO 和计算引擎 | 隔离实库 `TestPolarisMetaScan` 核实深扫落库的 `station#1` 及表 UUID。只读凭据读取本表成功，读相邻表、写本表均为 403。System 委托通过。DuckDB 以旧文件读取 `station#1`，以改名后文件读取 `name#1`，同一快照均分页得到 A、B。给当前文件配旧快照时拒绝返回页。追加、位置删除和等值删除后读到 A。首次下载 httpfs 时遇到 EOF，保留失败，后续使用本机 DuckDB 1.4.5 扩展缓存运行 `make test-common-iceberg-rest` 通过。Spark 只用 System 委托读取当前、历史和空表版本通过。独占容器、卷和网络已清理。 |
| Manager 浏览器 | 模拟 `403/security_protection_required`，中英文提示均指向管理员复核。首次测试 Web 服务启动超时，保持原 30 秒上限和断言复验，`preview-failure.spec.js` 46 项通过，构建通过。 |

管理员应先复核原临时保护，再重新发现、复核当前字段。如需查看原值，须为新修订重新申请。上述本地验证没有修改现场 Grant 或保护登记。

### MinIO Hosted 字段演进与保护复核

**MinIO 证据口径**　下列 12 月 18 日 Hosted 运行各自部署。`science/contacts` 的 DataItem 11 和申请人 60 仅在各自租户有效，表 UUID 与精确 read Grant 分轮记录。演进顺序为改名、删除同名重建、交换列名。新增断言走 Gateway 正式接口，Console 只计明确列出的页面。

2026-12-18 [完整部署作业](https://github.com/pampa0629/addp/actions/runs/50120104019/job/154539743169) `a16f6452b5e16392b6762c77cca57a4c77aacc8b` 通过。独占 Polaris／MinIO，Spark 改顶层字段，Manager 用 DuckDB 预览。未验 Develop 保护。

表 `08413714-5eaf-4799-ab47-bc42015f15e5`、Grant `824c773c-1f8c-452c-9ff3-20b66e958201` 与指纹不变。深扫纳管后两列均掩码。各轮申请自批 403，61 批准后仅该列见原值。

| Spark 操作 | Polaris 当前字段与原生 ID | Schema ID | 数据快照 | 复核后 Manager |
| --- | --- | --- | --- | --- |
| 初始表 | `phone#1`、`telephone#2` | 0 | `6287594734456991967` | 200，两列脱敏 |
| 改名 | `mobile#1`、`telephone#2` | 1 | 不变 | 200，先确认新名称的保护，再退役已消失的旧路径评估 |
| 删除后同名重建，写入非空新值 | `mobile#3`、`telephone#2` | 3 | `4331247187908987202` | 200，按新值核对掩码 |
| 交换列名 | `telephone#3`、`mobile#2` | 6 | 不变 | 200，按交换后的两列逐值核对掩码 |

每轮重扫前、重扫后、重新发现待审三个时点均拒绝，共 9 次 `403/security_protection_required`，无数据。首时点前后读到旧 Meta 且各请求一次临时凭据，其余零新增。复核后旧例外均在到期前 `superseded`，原申请人只见掩码。最后撤表 Grant，System 核原目标 403。

[官方工件](https://github.com/pampa0629/addp/actions/runs/50120104019/artifacts/17149937942) ZIP SHA-256 `56b8f372f1aafe0285a2de64f0f6ccdfb4d910a9a141a892444a9ffc5e1ab412` 及三项 CRC 通过。`iceberg-browser.json` 的 `field_security.result=passed`，`summary.txt` 确认清理成功、Infra 零残留。

[首轮](https://github.com/pampa0629/addp/actions/runs/50099685287/job/154467715479)私有身份文件缺申请人与复核人，未进字段步骤。[第二轮](https://github.com/pampa0629/addp/actions/runs/50108006142/job/154497190948)完成三轮复核，撤表 Grant 前误读已清空的管理员环境变量。两轮均清理成功、整轮失败。最终改用私有管理员客户端，撤权断言不变。

### Develop 纳管与旧执行回读

2026-12-18 [MinIO Hosted T4](https://github.com/pampa0629/addp/actions/runs/50196683425/job/154807415874) `07935f1a00fc4505c6aa017e9b751a623125692e` 仅通过当时断言，另有旧执行泄露与投影错误。

表 `af24c43c-c7b5-4504-9994-93c78c2189d2`，Grant `908892ec-92c3-4ef5-89a7-6f1adfce1bc0`。纳管前 DuckDB、Spark 的 `SELECT * … LIMIT 1` 各取一次表凭据，当次与历史各核一行。Spark `app-20261218012935-0003` 完成。

| 纳管后的核验 | 实测 |
| --- | --- |
| 新执行 | 首次纳管后各一次。改名、删除后同名重建、交换列名三轮，在例外有效、Meta 尚未重扫、复核完成三个时点各执行两引擎。共 20 个不同执行 ID，准备阶段均为 `protection_operation_unsupported`，当次结果与历史详情均无结果，新增凭据请求为 0。联邦读取尚不支持对纳管表按列脱敏或交付原值。 |
| 原值例外 | 三次申请均由独立复核人 `61` 批准 Manager preview 和 Develop query。两出口每轮旧例外在有效期内变为 `superseded`。后两轮同一字段路径复用例外 ID，按来源申请和评估修订核对。Manager 许可期间仅获批列可见原值，演进后各轮重扫前、重扫后及重发现待审共 9 次拒绝，复核后两列恢复脱敏。 |
| **P0 旧执行仍可读** | DuckDB `fefabdbb-718d-47c8-add6-a7cb3902dfed`、Spark `027ca206-cd13-4199-99dd-c9e013dbd51c`。纳管后首次申请前，以及撤销表 Grant 且 System 精确检查返回 403 后，原申请人分别请求 `GET /api/v1/develop/executions/{id}` 和同一路径的 `/result`。8 次均为 HTTP 200 且响应包含原值。只核对原执行人，未测试跨用户历史或导出。 |
| 别名和表达式 | 两引擎分别提交 `phone AS contact`、`length(phone) AS digits`。4 次均在提交时返回 HTTP 500 和 `query read set unresolved`，未创建执行、未申请表凭据。该错误不计入保护拒绝，尚需明确提示不支持的查询形式。 |

**原因**　纳管前可见行写入默认结果，旧版[历史详情](../../develop/backend/internal/service/execution_read_access.go)直接返回，[当次接口](../../develop/backend/internal/service/query_result.go)无暂存原值则回退详情，均未复核当前表授权和纳管状态。见[结果与历史契约][doc1]。

[官方工件](https://github.com/pampa0629/addp/actions/runs/50196683425/artifacts/17184128064) ZIP SHA-256 `1df348e079c671906a966449e9e5d8c772b8aaeeeb42316c43b4394f516579a5` 及三项 CRC 通过。`field_security.develop` 记录旧执行两次回读与投影，各阶段 `develop` 记录三轮执行。无样本原值，清理通过、Infra 零残留。

**修复判据**　原成功执行的历史详情 200、保留身份与状态但省略 `metadata.result`，当次 `/result` 返回 403 `data_protection_required`，均无原值。`make test-module MODULE=develop GO_ONLY=1` 的[HTTP 回归](../../develop/backend/internal/api/execution_read_access_test.go)通过。SQLite 保存双引擎执行，替身模拟纳管、撤权、授权不可用、同名换表与引擎换版，均符合判据。未纳管且获权或恢复原条件后两处可读，畸形 UUID 拒交付，列表无预览。

`make test-iceberg-online-runner` 通过。修复版 [MinIO Hosted T4](https://github.com/pampa0629/addp/actions/runs/50475158061/job/155744815145) `da71889cb74f7d9e5842b8d197f3f220d99d4d95` 通过。[online-t4-iceberg-table-read-50475158061](https://github.com/pampa0629/addp/actions/artifacts/17306681499) 包含 `iceberg-browser.json`、`summary.txt` 和 `readiness.txt`。三份文件 SHA-256 分别为 `850710ec0499b8489f47a1578931a38b36e24ee1c21661ee95f7318e19ba2b55`、`f549d5f889ef59140b086b1de01703732701def61d607b9d395b55cfb6968a7b` 和 `c9793fda727758111a44c25a2aefb7fe3df13be058021ec9cb085bd89b500b43`，`summary.txt` 的 `result=passed`、`cleanup=passed` 和 `infra_cleanup=zero_residuals` 均已核对。

**修复版实测**　DataItem 11 纳管前 DuckDB `bbcd0630-f331-40ce-9528-541af9f19fde` 和 Spark `d3a5340c-3d53-4623-b89b-8a0f0123477e` 各 41 行。纳管后和撤权后各回读两端历史与当次结果，共 8 次符合上述判据，`original_visible=false`。撤权后重提两端均在结果阶段拒绝，System 读检查 403。`field_security.result=passed`。未重跑旧版失败场景。

### Develop 直接字段冻结与全列读取隔离

[第一阶段合入版本](https://github.com/pampa0629/addp/pull/633) `1d639c0b0` 的 Develop 隔离夹具复现单列 `SELECT "id" AS "key"` 冻结后误走全列，授权观察 2 次、引用签发和分页各 1 次并返回结果。未访问真实仓库。

**第一阶段**　直接列与别名可解析冻结，执行仍限全列。`make test-module MODULE=develop GO_ONLY=1` 通过，复现用例 `iceberg_query_unsupported`，三类调用归零。覆盖双引擎引用、重复列、输出重名、错表 UUID、非法字段 ID、表达式与过滤。快照复制和序列化保字段身份，禁选列降级 `*`。正常全列核跨页快照及交付前撤权。现行见[直接字段读取委托][doc1]。

Develop API 隔离夹具使用旧版无投影标记的显式选列记录，历史详情返回 200 并省略结果，`/result` 返回 403。`make test-iceberg-online-runner` 的 25 项测试及夹具通过。本次没有执行 Hosted 或真实引擎按列读取。

### System 读取范围核验

[#636](https://github.com/pampa0629/addp/pull/636) `73780bfb6` 仅第一阶段。Develop 8185 已登记，Gateway 8000、System 8180 同版就绪。

| 第二阶段本地验证 | 结果 |
| --- | --- |
| Meta PostgreSQL `authorization-facts` | 基础记录保留表 UUID。深扫结构产生有序摘要，授权事实不含字段名。同名换 ID 改变摘要，缺 ID 不生成摘要，原 Grant 边界哈希不变。 |
| System IAM PostgreSQL `engineaccess / iceberg-read` | 用真实测试用户、授权记录和执行证明，Meta 由夹具提供。Manager 可用匹配的纳管摘要预览，期限受保护到期时间约束。Develop 的 DuckDB、Spark 两种执行身份均拒绝纳管来源及原生 ID 变化。原表级、节点级、撤权和到期断言通过。 |
| System 服务与授权单元测试 | 拒绝缺列、子集、重复、重排、交换列名、同名重建、别名、类型及可空性不符。安全摘要缺失、过期或与新结构不符时拒绝。隔离 Catalog 返回不同原生 ID 时，兑换失败且不能重放，匹配时可兑换。 |
| Manager 和 Develop 定向测试 | Manager 旧游标跨字段代际时不再申请引用。Develop 正常全列请求带冻结字段，显式选列仍在授权前被拒绝。 |
| 独占 Polaris、MinIO 和双引擎 | `make test-common-iceberg-rest` 验证重建后原表仍可见、Meta 扫描、只读租约、System 兑换、DuckDB 固定快照和 Spark 独立执行器。System 的授权裁决使用夹具，真实 Catalog 返回的同名字段为 ID 1，冻结 ID 2 时拒绝交付凭据，原引用不可重放，冻结 ID 1 时成功。 |

冻结字段与 Meta 不符时，System 在请求 Catalog 租约前拒绝。只有 Catalog 已变而 Meta 仍旧时，本轮实测在取得租约响应后拦截。首轮在只读租约验证后因本机 Python 缺少默认 CA 文件而无法下载 Spark 依赖。仅为测试进程指定系统 CA，两份 JAR 均通过仓库 SHA-256 校验，再经同一入口完整通过，两轮隔离资源均已清理。

Common、System、Meta、Manager、Develop 的 Go 模块门禁与 25 项 Online Runner 测试通过。该阶段尚未开放直接选列。保留之前各轮固定版本的原始证据。

### Develop 四组 MinIO Hosted 结果

各轮首次执行均通过，源码与编排同版。工件各核三项 CRC、`cleanup=passed` 和 `infra_cleanup=zero_residuals`。投影独立下载复核摘要和回执版本，AND 与聚合另核浏览器版本。各轮表 UUID 见分项，编号仅在当轮有效。

| 查询 | 2026 年作业 | 固定版本 | 工件与 ZIP SHA-256 |
| --- | --- | --- | --- |
| [双引擎直接字段投影](#develop-双引擎直接字段投影) | 12-20 [Run 50576613122 / Job 156060322089](https://github.com/pampa0629/addp/actions/runs/50576613122/job/156060322089) | `d17a2c5b59357663ab7f0e9f9f26e996931a6cfb` | [官方工件 17347402047](https://github.com/pampa0629/addp/actions/runs/50576613122/artifacts/17347402047) `b718bab0415e5fda71398ae3b594079a4a62f766df540fbff1be3c93dd755d1c` |
| [双引擎条件过滤](#develop-双引擎条件过滤) | 12-21 [#709](https://github.com/pampa0629/addp/pull/709) [MinIO Hosted 联验](https://github.com/pampa0629/addp/actions/runs/50703236041/job/156456739249) | `12f6f408318bb36383e2f280d90dd5141c4198d7` | [官方工件 17400011833](https://github.com/pampa0629/addp/actions/runs/50703236041/artifacts/17400011833) `aa39e9c94004f7c85b47bcac091c8947c6e0dea4c243012aaefd120dc0707450` |
| [多字段 AND 联验](#develop-多字段-and-联验) | 12-22 [#775](https://github.com/pampa0629/addp/pull/775) [MinIO Hosted 联验](https://github.com/pampa0629/addp/actions/runs/50837741829/job/156901454581) | `379a856209702953926cc9716246eb71fb194d07` | [官方工件 17460316361](https://github.com/pampa0629/addp/actions/runs/50837741829/artifacts/17460316361) 8802 字节，`3047f60dbef9e4304fa610d69e5d016c2020677bba720762a8dcadc444d98b1d` |
| [双引擎原生聚合](#develop-双引擎原生聚合) | 12-22 [#833](https://github.com/pampa0629/addp/pull/833) [Run 50976743039，Job 157374971442](https://github.com/pampa0629/addp/actions/runs/50976743039/job/157374971442) | `01ea9cbd6629d7bb6a9b77d79de520c2ce8470c3` | [官方工件 17514279774](https://github.com/pampa0629/addp/actions/runs/50976743039/artifacts/17514279774) 9698 字节，`419820b9cc34af63cc8ea56aaaa0dc72a658d72a356b263cbf66435855df44c6` |

**两条授权链分开判读**　核对 `iceberg-browser.json` 和 `summary.txt` 时，区分普通用户撤权与 Security 纳管。

- **Console 独立撤权**　条件过滤、AND、聚合撤 read 后，System 和 Manager 旧游标均 403。DuckDB、Spark 旧执行仅留审计，当次 `/result` 均 403。重提轮询 HTTP 200，执行均 `failed / permission_denied`。AND 与聚合均经 System 递归节点 read，在 Manager 读 `science/nested/observations`（DataItem 8）20＋1 行，撤销返回 200，撤权检查无新增租约。
- **Gateway 纳管**　各轮 DataItem 11 纳管后重提及持有效 Develop 原值例外时，双端均在准备阶段报 `protection_operation_unsupported`，无新增租约。按[旧执行回读](#develop-纳管与旧执行回读)分别核纳管前的单列、非空过滤、非空 AND 和行计数。每轮在纳管后和最终撤权后共核 8 次，历史 4 次 200 无结果，当次 4 次 403。最终撤权时仍纳管。

### Develop 双引擎直接字段投影

[System 字段核验](https://github.com/pampa0629/addp/pull/646)后，投影只收窄输出。Grant 仍绑定 Meta DataItem，不新增字段授权或原值例外。

| 入口 | 实测 |
| --- | --- |
| `make test-common-iceberg-rest` | 独占 Polaris／MinIO，System 服务夹具。三列表反序选 `quality AS metric`、`station AS site`（ID 2、1），双端分页只见这两列，空末页保序和身份。错 ID 或快照均拒。复读改名前、仅改名未追加、初始空表及删除后版本。卷和网络已清理。 |
| `make test-system-iam-postgres` 的 `engineaccess / iceberg-read` | 同表 Grant 下双端执行证明均可选合法单列，换原生 ID 拒绝。Meta 事实用夹具。 |
| Develop 服务和 HTTP | 恢复已标记的显式选列，拒绝替换为星号。空结果仍检查列身份、类型、可空性与行键。纳管、撤权和同名换 ID 时旧执行仅留审计，结果接口拒绝。缺少显式标志的历史选列仍不可交付。 |

**MinIO Hosted**　下表每次执行均请求一份租约。

Console 在 DataItem 4 验全列，追加后原游标读 20＋20＋1 行，新预览 20＋20＋20＋1，撤 read 后旧游标 403。下表为 Gateway → Develop 读取另行扫描并精确授权的 DataItem 11，表 UUID `721a4207-c4a5-4a65-b219-8b009daa74b6`。

| Gateway 查询 | DuckDB 执行 | Spark 执行 | 当次结果与历史详情 |
| --- | --- | --- | --- |
| 只选 phone 并命名为 contact | `549b54b6-7c8d-45eb-acb3-b8c2853de340` | `f45fe6cb-f460-4b67-86a7-8de54b06a33b`，`app-20261220042114-0004` | 均为一行一列，原生 ID 1。无 telephone 的值。 |
| 反序选择 telephone、phone 并指定别名，LIMIT 0 | `cdf2b217-0f0a-424b-bcde-aa968bd67514` | `5cebed14-3a01-48aa-8725-e21590fe9743`，`app-20261220042124-0005` | 均为零行，输出列依次为 other、contact，原生 ID 依次为 2、1。 |

- 纳管及例外拒绝均用带引号的单列别名。未加引号的别名、计算表达式与常量谓词各返 422 `iceberg_query_unsupported`，无租约。撤权后另核 System read 403。

- 三次演进重扫前 Manager 均拒 403，复核后恢复一行掩码，三份旧例外均提前 `superseded`。

### Develop 双引擎条件过滤

**Console**　普通用户读已扫描授权的 DataItem 4。追加后全表 61 行，站名等值 LIMIT 1 仅见末行。撤权后两条历史 200 无结果，当次拒绝码 `data_protection_required`，重提无预览。

**Gateway 独立纳管**　DataItem 11 表 UUID `5f2fce20-537f-401e-b68b-dec76844dcab`。两端以 `telephone`（原生 ID 2）过滤，LIMIT 1。当次与历史仅输出 `phone AS contact`（ID 1），无过滤列及值，空结果由条件产生。

| 入口与条件 | DuckDB 执行 | Spark 执行及应用 | 每端行数 |
| --- | --- | --- | --- |
| Console 站名等值 | `7ee9ba49-00dc-4f3d-b03e-5dab753720d2` | `a8ef4bae-944a-41bc-baa8-bbd2734514a5`，`app-20261221013507-0002` | 1 |
| Gateway 隐藏列 IS NOT NULL | `4cefcaae-d63a-4cc7-b068-49c14756fc93` | `89a247ac-4f94-4344-9b1b-59a0d1d1ce43`，`app-20261221013945-0007` | 1 |
| Gateway 隐藏列 IS NULL | `66a42aea-d60d-477d-9b37-f8464d1193f4` | `c982f055-d778-4ece-8084-7de7332d4f04`，`app-20261221013957-0008` | 0 |

- 双端在 Grant 有效时重提隐藏列过滤，交换列名前又仅用获准原值的 `mobile`（ID 3）过滤并输出 `telephone`。四次均按纳管规则拒绝。常量谓词仍返回 422，无租约。

- **本地独占实库。** 开放 Develop 前，`make test-common-iceberg-rest` 在固定快照上用未输出的 BIGINT 做超出双精度安全整数范围的精确区间比较。两端按输出列升序、NULLS LAST，每页一行依次返回 B、C、空页，均拒绝错误的过滤字段 ID。执行恢复时丢失或替换条件、历史回读时隐藏字段身份漂移由 Develop 单元测试覆盖。本机结果见[Console 条件过滤复验](#本机-console-条件过滤复验)。

### Develop 多字段 AND 联验

`node_grants.recursive.conjunction` 和 `field_security` 均通过。下表六次执行各一份租约。

**Console**　DataItem 8，表 UUID `ced9d1c5-549e-4b3c-9ed4-cf7c0a7b8b2d`。`reading` 的上下界 [10, 15) 间插入 `quality` 等于含 AND 的字符串条件。第 10 行质量不符，12、13 行各有一个过滤字段为 NULL。LIMIT 3 下双端仅输出 `station AS site`（原生 ID 1），依次为 `nested-11`、`nested-14`。

| 入口和条件 | DuckDB 执行 | Spark 执行及应用 | 每端行数 |
| --- | --- | --- | --- |
| Console 隐藏整数区间和字符串等值 | `69f5cdbb-9f6b-4fe9-b88a-c317174a2c2b` | `0c0c19bd-37b6-4001-aa4e-d07e7f09ea3e`，`app-20261221164502-0004` | 2 |
| Gateway 两列均非空 | `a2728725-82a6-49c3-a029-f9f9dfbd298b` | `e0c455c0-fa40-4692-9865-c17d41024410`，`app-20261221164907-0009` | 1 |
| Gateway 第二列为空 | `d629853a-fa20-4739-9ce0-d9001a971b2f` | `ef3fb28b-e066-4d4d-ab23-4d567f8c2b4f`，`app-20261221164925-0010` | 0 |

撤权后两端历史保留成功状态，当次拒绝码 `data_protection_required`。

**Gateway**　DataItem 11，表 UUID `1808ed23-d226-4e58-8064-b8f7cf4c6d83`。`phone` 非空，`telephone` 分测非空与空，LIMIT 1。当次和历史仅输出 `contact`，空结果保留原生 ID 1。

Grant 有效时重提及交换列名前仅以获准原值的 `mobile`（ID 3）作第二过滤字段，双端四次均按纳管规则拒绝，零结果行。

**逐组页回执。** 开放入口前，独占 `make test-common-iceberg-rest` 在固定快照用超出双精度安全整数范围的区间和隐藏字符串条件验证双引擎。正反两种组序均按每页一行返回 B、C、空页，末组 ID 错误均被拒绝。Develop 单元测试验证第二页漏组、错序、重复组、错 ID、缺上界或操作符变化时丢弃整次结果。Hosted 的多字段查询未跨页。

### Develop 双引擎原生聚合

2026-12-22，开放入口前在独占 `make test-common-iceberg-rest` 中实测。两端按同一张表的完整快照返回一行。下表依次为行数、reading 非空数、最小值、最大值，极值以十进制原值核对。

| 输入 | DuckDB 与 Spark 一致结果 |
| --- | --- |
| 全表 | 7、6、9007199254740991、9007199254740996 |
| 整数区间与隐藏列不等 | 2、2、9007199254740993、9007199254740994 |
| 只选空读数 | 1、0、NULL、NULL |
| 无命中 | 0、0、NULL、NULL |

追加验证在表被覆盖为上述 7 行后，按原 metadata 和 snapshot 委托两端读取原来的 10001 行。均得到 10001、10001、0、10000，超过明细单页的 2000 行上限。两个独占项目均清理容器、网络和卷。

另表按初始空状态、首次写入、追加且应用位置删除和等值删除后的快照依次计得 0、2、1。此组单独检验引擎快照语义。四统计项对照使用 System 兑换的专用聚合租约。Develop 定向测试覆盖读取前和交付前撤权、回执错误、结果错列、范围溢出和历史缺证。Security 单元测试覆盖个人例外不放行计数、极值及隐藏过滤列。以上均为隔离验证。

**MinIO Hosted**　`summary.txt` 记录 `result=passed`。

**Console 经 Gateway**　DataItem 8，表 UUID `b07e4b58-703f-4b09-8a43-ef3b3e95e2dc`。`node_grants.recursive.aggregate` 六次执行各一份租约，当次与历史一致。依次输出 `COUNT(*)`、`COUNT(reading)`、`MIN(reading)`、`MAX(reading)`，派生字段无原生 ID。

| 条件与结果 | DuckDB 执行 | Spark 执行及应用 |
| --- | --- | --- |
| 全表，21、20、1、21 | `d71bce5c-700d-45d6-bf98-3a7cf33fdf3c` | `19832dd0-6b8f-41e7-84a0-3aeb4cd37382`，`app-20261222053034-0005` |
| reading 在 [10, 15) 内且 quality 等于 `good AND checked`，2、2、11、14 | `992e7550-7bb2-4e3a-958b-297cada3cda0` | `3d846206-ec66-48d6-9426-e355d0e16e3a`，`app-20261222053049-0006` |
| 同一质量条件，区间改为 [10, 11)，0、0、NULL、NULL | `5ab60268-8267-4b83-beea-42c375deb4f5` | `da8ab0ed-c806-4990-b47a-8f4ae06e4443`，`app-20261222053106-0007` |

撤销 `ec1ec48a-4020-4dfa-8a8e-2d068908d94b` 后，六次旧执行和六次重提均符合上述独立撤权判据，含零计数与 NULL。

**Gateway 纳管和例外。** DataItem 11，表 UUID `fe535eca-fcbc-4a22-8f6f-b0502f50185a`。`field_security.develop.aggregate` 中无条件行计数均为 1，DuckDB 执行 `1fff23f4-5d60-4de3-8d9f-b1a082eb5835`，Spark 执行 `716b4a69-950d-4c15-8f88-4d1ad6b0e3d8`，应用 `app-20261222053455-0012`。纳管后重提行计数，以及持有效原值例外、仅在第二个条件引用受保护的 mobile 时，双端共四次均在准备阶段以 `protection_operation_unsupported` 拒绝，租约为零。对纳管前的计数在纳管后和最终撤权后各回读一次，双端合计四次历史 200 且省略结果，四次当次 403。此时仍纳管，单独撤权的证据见 DataItem 8。执行中撤权由 Develop 定向测试覆盖。

### Decimal 源列身份与聚合原型

2026-12-23，本机 `make test-common-iceberg-rest` 在隔离 Polaris 和 MinIO 上验证 `science.decimal_stats`。授权决定由 System 测试替身提供，实际签发、兑换单表临时凭据，双引擎只接收显式明细投影。首次用通配读取申请 DuckDB 测试委托，在签发时被拒绝。改为列出四个源字段，保留原权限检查。未修改本机 Business 数据和授权。

最终实库轮的表 UUID 为 `085589df-00ef-425b-911f-9bc5465029e9`，快照 ID 为 `5680137432094979906`。System 测试先模拟双方都把 amount 绑定为 `decimal(18,2)` 或 `decimal(19,1)`，兑换时与 Polaris 的 `decimal(19,2)` 不符，均返回冲突且运行时未获凭据。Meta 定向测试另证 p 或 s 改变只改变字段摘要，Grant 边界不变。Security 对原保护列的精度变化要求复核。

两批写入的正负组跨文件。固定五行的快照后再追加第六行。两端均核得行数上界 5，读到五行，过滤追加行得到空集。测试代码在同一固定版本上先将参数转为 decimal(38,s)，由引擎原生计算精确和与非空数。DuckDB 端以 Go 有理数计算平均值，Spark 端在独立 ANSI 会话取数后用 80 位 Decimal 对照。均舍入到 18 位，中点远离零。

| 输入列 | 正组 SUM | 正组 AVG | 负组 |
| --- | --- | --- | --- |
| amount，decimal(19,2) | `2.03` | `1.015000000000000000` | 逐项取负 |
| whole，decimal(19,0) | `19999999999999999998` | `9999999999999999999.000000000000000000` | 逐项取负 |
| tiny，decimal(19,18) | `0.000000000000000001` | `0.000000000000000001` | 负半单位舍入为 `-0.000000000000000001` |

每个正负组每列非空数为 2。全 NULL 组和无分组空集均得到空值（SUM 为 NULL、非空数为 0）。两端分别替换精度或小数位，固定快照拒绝不一致的读取。上述为[安全设计](Iceberg求和与平均值安全设计.md)的实库原型，未向 Develop 开放 Decimal 聚合，也未派发 Decimal Hosted。

本轮再次执行标准 `make test-common-iceberg-rest`。首次执行因本机 `HTTP_PROXY`、`HTTPS_PROXY` 指向不可达代理，固定 Iceberg JAR 下载在 TLS 握手阶段失败，未进入业务断言，该环境失败保留。随后复用仓库固定 SHA 的 JAR 临时缓存并清空代理变量重跑，未修改测试断言或产品配置。Polaris 持久化重启、Meta 深扫、System 表级租约、DuckDB 固定快照读取和 Spark 原生读取均通过。两端复核 Decimal 字段原生 ID、precision、scale、固定快照行数上界、精确 SUM/AVG、全 NULL 与空集语义。Spark 溢出输入按 `NUMERIC_VALUE_OUT_OF_RANGE` 拒绝，租约和隔离容器清理均通过。该轮属于本机隔离实库证据，Develop 入口仍关闭，未派发 Hosted。

### 整数求和与平均值原型

2026-12-22，本机 `make test-common-iceberg-rest` 使用隔离 Polaris、MinIO 和同一张 Iceberg v2 表。System 测试替身提供调用方授权决定，真实签发、兑换并取得表级临时凭据。当前版本只有 7 行。两个原型读取同一对历史版本，各自先验证表 UUID、固定元数据、快照 ID 和参数身份，再累加数据清单的新增行数与已有行数。DuckDB 读取 Avro 清单列表，Spark 使用 Iceberg 原生接口。两端核得 10,001 和 1,048,587 的上界。删除只会使实际行数更少。

| 独立预期 | DuckDB 与 Spark 的结果 |
| --- | --- |
| 旧版本跨文件，0 至 10,000 | 和 50005000，平均值 5000.000000000000000000 |
| bigint 最大值、1、NULL | 和 9223372036854775808，平均值 4611686018427387904.000000000000000000 |
| bigint 最小值、−1 | 和 −9223372036854775809，平均值 −4611686018427387904.500000000000000000 |
| 正负各一组，每组 524,288 行，只有一个 ±1，其余为零 | 平均值分别为 0.000001907348632813 与 −0.000001907348632813 |
| −1、0、0，另有大整数相消组与全 NULL 组 | 平均值 −0.333333333333333333，相消返回零，全 NULL 返回两个 NULL |

超限测试分两层。两端向清单计数函数注入 2⁶³−1 后再加 1，均拒绝累加。负计数、和与非空数矛盾、超出非空数所允许的 bigint 总和也拒绝。另用隔离常量让引擎计算 38 个 9 加 1。DuckDB 返回的结果未通过范围校验，Spark 独立 ANSI 会话在写回 decimal(38,0) 时拒绝。新增反例首次预期 `ARITHMETIC_OVERFLOW`，实际为 `SparkArithmeticException` 的 `NUMERIC_VALUE_OUT_OF_RANGE`，导致门禁失败并清理。修正用例核验实际异常、错误码与 10³⁸ 后，重跑完整门禁通过，隔离容器、卷和网络已清理。常量探针不开放 Decimal 输入。

Develop 两种方言的冻结和恢复测试、System 对 Meta 身份事实的核验、Security 本地投影拒绝测试独立执行。已纳管列作为统计参数、分组键、隐藏条件或未引用列时，个人例外均不能触发读取。没有经过 Console、Gateway 或 Hosted，尚未验证生产执行、数值回执和撤权后的历史回读。

### 整数求和与平均值正式执行

2026-12-23，本机 `make test-common-iceberg-rest` 在隔离 Polaris、MinIO 上通过。System 使用测试授权事实，按正式委托签发和兑换。DuckDB `ReadIcebergPage` 与 Spark `snapshot_page` 在两个固定快照上复核了[原型表格](#整数求和与平均值原型)的全部精确结果、行数上界和越界拒绝。另验同一参数复用、隐藏过滤、复合键、组数超限、空集和全 NULL。AND 过滤后两端均返回和 `18014398509481987`、平均值 `9007199254740993.500000000000000000`、非空数 2。全 NULL 和无分组空集均为 NULL、NULL、0，分组空集为零行。隔离卷和网络已清理。

双端实库通过后开放 Develop 整数入口。Common 和 Develop 后端测试覆盖冻结、恢复、缺失或错误的逐项数值回执、非法精度、同列平均值末位偏差、历史内容改写和个人例外拒绝。Decimal 输入保持关闭。

**Hosted MinIO。** [#974](https://github.com/pampa0629/addp/pull/974) 的 [Run 51241201840，Job 158277840139](https://github.com/pampa0629/addp/actions/runs/51241201840/job/158277840139) 首次执行成功。源码、编排与浏览器回执固定 `739e773159639278bb802210c14a5fe497675bb3`。[官方 ZIP 17627147196](https://github.com/pampa0629/addp/actions/runs/51241201840/artifacts/17627147196) 11,057 字节，SHA-256 `837574cf3e06836a1a0e00d197906771cc72c3afc0ea161dead1786a60113bf2` 与 GitHub 一致，3 个文件 CRC 通过。`summary.txt` 的 result 和 cleanup 均为 passed，infra_cleanup 为 zero_residuals。

**Console 和 Gateway。** Meta 登记的 `science/nested/observations` 为 DataItem 8，表 UUID `f2fb8d18-8839-4912-b5d0-06358ed33db0`。System 递归 Grant `f565f0b3-7293-4aa1-9051-caa1b309f882` 生效期间，浏览器在 Develop 各执行 6 条查询，每次仅有 1 次租约。`iceberg-browser.json` 的 `node_grants.recursive.aggregate` 和 `grouping` 可按下表查两端执行 ID、Spark 应用及回读。12 次当次与历史结果逐项一致，按样表独立重算和、非空数及 18 位平均值均吻合。

| 回执路径 | 双端 SUM 和 AVG 实测 | Spark 应用 |
| --- | --- | --- |
| `aggregate.all` | 21 行，20 个非空值，`219`、`10.950000000000000000` | `app-20261223042310-0005` |
| `aggregate.and` | 区间 [10, 15) 与隐藏质量条件命中 11、14，`25`、`12.500000000000000000` | `app-20261223042327-0006` |
| `aggregate.empty` | 同一质量条件与 [10, 11) 无匹配，单行两个 NULL，计数均为 0 | `app-20261223042343-0007` |
| `grouping.single` | 按 quality 分组，首组 18 个非空值，`196`、`10.888888888888888889`。skip 与 NULL 键组分别只有 10、13，平均值补足 18 位 | `app-20261223042401-0008` |
| `grouping.multi` | quality、station 的原生 ID 依次为 3、1。区间 [11, 15) 得 3 组，和依次为 11、14、13，平均值等于各组唯一值，NULL 键在后 | `app-20261223042418-0009` |
| `grouping.empty` | 零行，列名、精度和键身份仍完整 | `app-20261223042435-0010` |

Grant 在到期前撤销，System 复核 403，Manager 原游标下一页 403。12 次历史详情保留成功审计并省略结果，12 次原执行结果均 403。另 12 次重新提交的结果接口均为 HTTP 200，执行状态失败，授权阶段 `permission_denied`。撤权后的回读和重提均未增加租约。

**Gateway 独立纳管验证。** DataItem 11 的 `science/contacts`，表 UUID `ac6bb2d7-8596-4d92-9b0c-4c761c7bbaf3`，数值列 reading 原生 ID 为 3。`field_security.develop.aggregate` 的 DuckDB 执行 `2009a0d5-13f1-46bc-b2e7-e29e26f9a706` 和 Spark 执行 `dca4d68d-6c60-4dce-b944-c674fc63b55f` 在纳管前均返回 `9007199254740993` 和 `9007199254740993.000000000000000000`，历史保持精度。其他列纳管后重提及持个人例外使用隐藏条件时，双端共 4 次在准备阶段拒绝，`protection_operation_unsupported`，零租约。纳管后、最终撤权后对两端原执行共 8 次回读，4 次历史 200 无结果、4 次当次 403，均无原值。该表撤权时仍受保护，独立撤权结论取自 DataItem 8。

### 本机 Console 整数 SUM 与 AVG 复验

2026-12-23（北京时间），[#974](https://github.com/pampa0629/addp/pull/974) 随 [#984](https://github.com/pampa0629/addp/pull/984) 合入。15:43:15 和 15:58:43，Gateway、System、Meta、Develop、DuckDB 均就绪并回显 `444d62a946c07278ff969c9e5f29764c51f5e7bd`，Spark 健康接口不含提交号。沿用 Meta 已登记的[三列样表](#本机-console-双引擎直接投影复验) `science.projection_sample`（DataItem 49765），没有重扫或写表。System 初始无有效授权，仅给当前开发管理员签发该项精确 read，到期时间为 16:20。

在 Console 的 Develop 查询工作台选择 DuckDB 联邦查询 Runtime 和 Business Spark。15:55:20 至 15:57:15 各执行四次。按 `COUNT(*)`、`COUNT(reading)`、`SUM(reading)`、`AVG(reading)` 的顺序读取页面。两端均成功，所有非空均值都显示 18 位小数。

| 查询范围 | 双端页面结果 | DuckDB 执行 UUID | Spark 执行 UUID |
| --- | --- | --- | --- |
| 全表 | 3、2、30、`15.000000000000000000` | `ad2003fa-5814-4e8f-8bc0-d1767262d989` | `a914691d-993e-4845-b232-1a034acb5c86` |
| `station IS NOT NULL AND quality <> 'fair'` | 2、1、10、`10.000000000000000000` | `0b7f6105-3f92-4ce7-8c70-c3bafbc7c4f4` | `0ba74a47-7a07-4ef9-be79-a66a4f2cdd46` |
| `GROUP BY quality` | fair 得 1、1、20、20，good 得 1、1、10、10，unknown 得 1、0、NULL、NULL | `55b44992-b720-48da-90f8-70db042e70f7` | `10323446-f1fa-4f71-981c-c7a9e569de2f` |
| `reading >= 20 AND quality = 'good'` | 空集返回一行，0、0、NULL、NULL | `cdad4880-4def-4163-9317-85ba7c96a45f` | `a218ada3-b26f-4d4a-bf91-529baff09cac` |

到期前撤销唯一来源，同表同账号有效记录由 1 归零。重提第二行，Spark `daac5a0c-fbd6-4d78-9ced-c676461599af` 和 DuckDB `95440b06-d092-4be4-85f7-2b7d409f3149` 在核验执行授权时均报 `develop.query.source_read_denied`，加载 0 行。经 Console 逐一打开上述八条成功执行的历史详情，均保留“成功”并显示“暂无执行结果”。本轮只核页面，原结果接口 HTTP 状态及租约计数见[独立 Hosted](#整数求和与平均值正式执行)。

### Develop 原生分组聚合

`make test-common-iceberg-rest` 使用独占 Polaris 与 MinIO。DuckDB 与 Spark 对相同快照按 quality 得 3 组，按 quality、station 得 7 组，组合隐藏条件后为 2 组，空集保留列结构和回执但无行。覆盖 NULL 键和全 NULL 统计参数、超出 JavaScript 安全整数范围的 bigint、跨至少两个文件的单组 10,001 行和上限 2 时拒绝交付 3 组。Develop 模块测试另验漏键、乱序、重复元组、失配版本、错误计数、交付前撤权和历史回执。

| MinIO Hosted | 结论 | 工件（各 3 文件 CRC 通过） |
|---|---|---|
| [Run 51035888782，Job 157571483558](https://github.com/pampa0629/addp/actions/runs/51035888782/job/157571483558) · `d7b19e3a9266b0f442598de50ebe99755c5a0212` | 日志 9500 行报场景总超时。DataItem 8 六次分组、历史和撤权拒绝有浏览器记录，缺 Spark 应用号与 Security 回执。整轮失败，退出清理通过、Infra 零残留 | [工件 17540828664](https://github.com/pampa0629/addp/actions/runs/51035888782/artifacts/17540828664) · SHA-256 `5bca36c77c3d49c71baa1e257f5dd68dcd32afa2ad7da4b51de91ffa7036d386` |
| [#889](https://github.com/pampa0629/addp/pull/889) · [Run 51046333569，Job 157606977612](https://github.com/pampa0629/addp/actions/runs/51046333569/job/157606977612) · `8952302b8885e3d3be6f49df00a025c4a2b884f0` | 第一次执行通过，源码、工作流和浏览器同版。`summary.txt` 结果及清理 passed，Infra zero_residuals | [工件 17546476898](https://github.com/pampa0629/addp/actions/runs/51046333569/artifacts/17546476898) · 10,731 字节 · SHA-256 `40ab10a28f9758c060075e847de02eaa88abf3808d3051bbf62626f385c06fce` |

仅把 MinIO 浏览器与 Security 共用总时限从 900 秒调至 1500 秒，进入 Security 前记应用号和未完成标志。浏览器、单查询、Job 与 RustFS 时限不变。

复验经 Console／Gateway。Meta `science/nested/observations` 为 DataItem 8（`3d02fe27-953d-4ca2-aa67-ef9e88585ce7`），普通用户递归 read，Manager 预览 20＋1 行。`iceberg-browser.json` 的 `node_grants.recursive.grouping` 核两端各次一租约、当次与历史逐值同序。quality、station 原生 ID 为 3、1，派生列顺序为总数、reading 非空数、最小、最大。

| 分组及结果 | DuckDB 执行 | Spark 执行及应用 |
| --- | --- | --- |
| 单键。`good AND checked` 得 19、18、1、21，`skip` 得 1、1、10、10，NULL 得 1、1、13、13 | `6b34ca0f-c0f6-4544-8692-b63a7fa70cd4` | `4a500cc4-6d6a-40ac-843f-2344f4be03b3`，`app-20261222121638-0008` |
| 复合键，reading 在 [11, 15) 内。前两组为 `good AND checked` 下的 nested-11、nested-14，末组为 NULL 下的 nested-13。每组一行，最小值和最大值相等，按顺序为 11、14、13 | `fed84ed2-6bcf-4d20-8157-c3962b90b111` | `5107e8a2-eac1-4875-b558-3e93d6c01ca0`，`app-20261222121703-0009` |
| 复合键，reading 在 [10, 11) 内且 quality 等于 `good AND checked`。保留六列，零行 | `f61c4d52-8591-4218-a023-3ed8e4272215` | `939846b0-4041-4069-9fee-2584a39eb388`，`app-20261222121728-0010` |

撤销 `02e09081-a90a-45bc-bc6b-643d34c5000e` 返回 200，System 复核与 Manager 原游标下一页均为 403。六次历史仅保留成功审计，原执行 `/result` 均为 403。六次重提均在 HTTP 200 的执行轮询中得到 `permission_denied`，新增租约为零。跨文件合组和超限整批拒绝由上方独占实库覆盖。

**Security 经 Gateway。** DataItem 11，UUID 为 `0d37dc09-5948-48fb-8c04-68d645604db6`。纳管前按 phone 分组，两端各一组、计数 1，Spark 应用为 `app-20261222122218-0015`。纳管后重提，以及持有效个人原值例外、按 telephone 分组且仅在过滤条件使用 mobile 时，两端共四次均以 `protection_operation_unsupported` 拒绝，未申请租约。对纳管前的两次执行，在纳管后和最终撤权后共回读八次，四次历史 200 且无结果，四次当次 403，均无原值。此表撤权时仍在纳管，单独撤权见上表。

### 本机 Console 分组复验

2026-12-22（北京时间），[#885](https://github.com/pampa0629/addp/pull/885)、[#889](https://github.com/pampa0629/addp/pull/889) 随 [#898](https://github.com/pampa0629/addp/pull/898) 合入。System、Meta、Develop、Gateway 及 DuckDB 22:53:26、23:04:18 均就绪并回显 `e90cf6caa81af2949a4b4d1964ab24a9b4c1fe8e`。沿[原三列样表](#本机-console-双引擎直接投影复验)的路径、指纹和 UUID 对照，未重扫、改表或补写，仅授管理员本人精确 read，未授节点。分组键后依次为 `COUNT(*) AS n`、`COUNT(reading) AS observed`、`MIN(reading) AS low`、`MAX(reading) AS high`。

| 分组键和筛选 | 两端一致的结果 |
| --- | --- |
| quality | fair 得 1、1、20、20，good 得 1、1、10、10，unknown 得 1、0、NULL、NULL |
| quality、station | 依次为 (fair, B)、(good, A)、(unknown, C)，统计值与上行对应 |
| reading | 10、20、NULL 依次成组，NULL 组得 1、0、NULL、NULL |
| quality，`station IS NOT NULL AND quality <> 'fair'` | 仅 good、unknown 两组，未输出 station |
| quality、station，`reading >= 20 AND quality = 'good'` | 零行，页面显示执行成功但无数据，响应保留两个键的身份 |

[两端逐例执行 UUID](https://github.com/pampa0629/addp/blob/8175b2e8038e0a1021811a098863f166a120dd60/docs/plan/Iceberg来源与字段保护.md#L263-L269)

十次执行均成功且未截断。逐项对照页面和当次结果，键的表 UUID 一致，quality、station、reading 的原生 ID 分别为 3、1、2，复合键按 3、1 返回。两端的行序、值和 NULL 一致，未返回内部回执。原表三行的 quality 互异，跨文件合并同组的证据见[独占实库](#develop-原生分组聚合)。

撤后重提第四组，DuckDB `13ca3c5d-0728-4613-afde-1e3cd189e192`、Spark `c12c484c-96fc-4ce0-89dd-1d2af62dfdfe` 均 `permission_denied`，无结果。十条成功历史经 Console 返回 200，隐藏结果、预览与内部回执。仅验管理员重提和历史详情，普通用户原 `/result` 403 及零新增租约见[独立 Hosted](#develop-原生分组聚合)。

### 本机 Console 双引擎聚合复验

2026-12-22（北京时间），[#833](https://github.com/pampa0629/addp/pull/833)、[#844](https://github.com/pampa0629/addp/pull/844) 随 [#862](https://github.com/pampa0629/addp/pull/862) 合入。17:53:41、17:59:09 两次核 Gateway、System、Meta、Develop 和 DuckDB 为 `d2905fe0812dbcd83338799d4f8c55d21aaecc72`。Spark 工作目录为共享主线 `engines/spark-workflow`，源码一致，健康接口不报 SHA。

沿[三列样表与授权对照](#本机-console-双引擎直接投影复验)，未写数据。两引擎各执行五组，按 `COUNT(*) AS n`、`COUNT(reading) AS observed`、`MIN(reading) AS low`、`MAX(reading) AS high` 排列。

| WHERE 条件 | 两端结果 |
| --- | --- |
| 无 | 3，2，10，20 |
| `quality <> 'fair' AND station IS NOT NULL` | 2，1，10，10 |
| `reading >= 10 AND quality <> 'good' AND reading < 30` | 1，1，20，20 |
| `quality = 'unknown' AND reading IS NULL` | 1，0，NULL，NULL |
| `reading >= 20 AND quality = 'good'` | 0，0，NULL，NULL |

[两端逐例执行 UUID](https://github.com/pampa0629/addp/blob/8175b2e8038e0a1021811a098863f166a120dd60/docs/plan/Iceberg来源与字段保护.md#L281-L287)

十次执行均为 success，页面与响应一致，返回一行、四列、未截断。两个计数是不可空 bigint，传输为十进制文本。极值为可空 int。四个派生列不带原生 ID，响应不含内部回执或隐藏字段。全 NULL 与空集的行计数分别为 1 和 0。

撤权后重提第二组，DuckDB `a7d67896-05fc-4e4f-ba74-f8b055ee868a`、Spark `fcc3d2e8-8fdc-48be-a167-765fe665acea` 均在 `authorization` 报 `develop.query.source_read_denied`。十条历史无内部回执。原执行 `/result` 的 403 见[固定 Hosted](#develop-双引擎原生聚合)。

### 本机 Console 双引擎直接投影复验

**五项本机复验共用样表**　Console 当前租户开发管理员经 Gateway 使用 Develop。DuckDB 联邦 Runtime 18 用双引号，Business Spark 4 用反引号，逐段引用 `Iceberg_Local_Polaris.science.projection_sample`、字段与别名。Spark 健康仅报 healthy，无提交号。普通用户隔离看各项 Hosted 证据。

observations 仅 station 一列且已撤权。另建 Iceberg v2 表 `science.projection_sample`（UUID `4dba380d-9013-42c9-b3ff-3efa16589c96`、快照 `5367955351501751980`），保留三行合成样本。Polaris 原角色仅增该表 `TABLE_READ_PROPERTIES`、`TABLE_READ_DATA`。两份 Iceberg 1.10.2 JAR 校验复用。Spark REST 指标上报失败，快照和内容回读成功。

Meta 仅深扫引擎 45 的样表，执行 `ea2d3e8d-0dce-4e70-a5b7-be09c77d2e70` 得三字段 DataItem 49765。System 核 UUID、字段摘要、指纹与边界哈希，每轮只向本人签发精确表 read 并仅撤该笔。投影后四轮均未重扫或改表，基础识别 complete、字段摘要非空，其中分组以外三轮获权后树返回 `addp://engine/45/path/science/projection_sample?type=table&item_id=49765`。

| 本机项目 | 请求 ID | 北京时间签发／到期／撤销 |
| --- | --- | --- |
| 直接投影 | `ed54fb52-702a-4eb1-9c7e-62b344082f49` | 历史已撤销，当前归零 |
| 条件过滤 | `d3e2cb3c-f1cf-47a6-bccd-01df8736a72e` | 12-21 21:35:00／22:05／21:38:14 |
| 多字段 AND | `de8f705a-0d92-4f38-ab19-7512cdb59a16` | 12-22 08:28:12／09:00／08:32:53 |
| 聚合 | `937c7403-bd75-4b99-9bcd-7034981a4483` | 12-22 17:55:20／18:25／17:58:16 |
| 分组 | `edd8d4df-cbe2-4bae-a5c0-3f910ab78f1c` | 12-22 22:57:33／23:27／23:01:43 |

分组以外三轮重提轮询 HTTP 200。后四轮均核签发 201、撤销 200，当前授权 0 → 1 → 0，指纹和边界哈希不变。撤后重提均为执行 `failed`、`permission_denied`，无 `metadata.result`。各轮十条成功历史均返回 200，保留原编号和 `success`，不交付结果，页面显示“暂无执行结果”。仅证明重新请求，不能推断清除已显示内容或原执行 `/result` 的响应。

**直接投影**　2026-12-20 版本 `5d1f192254`。投影与单字段过滤两轮 Gateway、System、Meta、Manager、Develop 就绪及 DuckDB 健康均回显各自基线。投影前三组 LIMIT 3、末组 LIMIT 0。页面和 Gateway `/result` 按执行 ID 对齐，8 次成功，逐次核 UUID、列序、原生 ID、行数及行键，无未选列。

| 选择字段及结果 | 原生 ID |
| --- | --- |
| station，3 行 A、B、C | 1 |
| reading、station，3 行，按列序对应 (10, A)、(20, B)、(NULL, C) | 2、1 |
| quality AS rating，仅返回 rating，3 行 fair、good、unknown | 3 |
| quality AS rating、station AS site，零行 | 3、1 |

[两端逐例执行 UUID](https://github.com/pampa0629/addp/blob/8175b2e8038e0a1021811a098863f166a120dd60/docs/plan/Iceberg来源与字段保护.md#L312-L317)

**展示与排序。** 空结果的响应保留 rating、site 两列及原生身份，预览行为 `[]`。Console 显示“执行成功，但无数据”和 0 行，未展示空表表头。多列结果按行集合比对一致，Spark 将 NULL 行排在最前，DuckDB 排在最后。本轮无用户排序语句，不能据此承诺两引擎截取相同的前 N 行。

撤后重提首组，双引擎结果接口 HTTP 200，均为 `failed`、`authorization / permission_denied`，无 `metadata.result`。两表 UUID 与快照不变，原表及原授权未动。

**诊断限制。** 旧表无有效 Grant，基础识别 complete 但缺有序字段摘要。当时 DuckDB 引用 station 得语法范围提示，[字段冻结](../../develop/backend/internal/service/iceberg_query.go)与语法错误共用 `iceberg_query_unsupported`，不能据此认定授权拒绝。未重扫、补授权或重复提交扫描。

### 本机 Console 条件过滤复验

2026-12-21（北京时间）换载 `8e91e0c92f3c8d9e46e4aeb11ce8fea39a1be5da`，沿[本机样表与授权对照](#本机-console-双引擎直接投影复验)，未保存任务。10 次成功，按执行号比对工作台、原查询与 Gateway 字段身份、行数、顺序及键集。下表略路径与引号。

| 输出 | 条件与截取 | 两端实际结果 |
| --- | --- | --- |
| station AS site | reading IS NULL，LIMIT 3 | 仅 C |
| station AS site | reading >= 10 AND reading < 20，LIMIT 3 | 仅 A |
| reading、station | station IS NOT NULL，LIMIT 3 | (10, A)、(20, B)、(NULL, C) |
| reading、station | station IS NOT NULL，LIMIT 1 | 仅 (10, A) |
| station AS site | reading > 20，LIMIT 3 | 0 行，保留 site |

[两端逐例执行 UUID](https://github.com/pampa0629/addp/blob/8175b2e8038e0a1021811a098863f166a120dd60/docs/plan/Iceberg来源与字段保护.md#L329-L335)

过滤列 reading 为 ID 2，site 仅保留 station 的 ID 1。空结果显示“执行成功，但无数据”，响应保留列身份与空数组。双列顺序 2、1，NULL 均排末尾。LIMIT 1 只验截取，工作台未设运行时页长或跨页，逐页见[独占实库](#develop-双引擎条件过滤)。

撤后重提首组，DuckDB `c44868ea-a5df-4a76-97f1-1faa5cc58c40`、Spark `65d08b06-defc-43d6-8810-f57adf266128` 均提示权限不足。旧 `/result` 未独立读取，403 见[独立 Hosted 记录](#develop-双引擎条件过滤)。

本轮区间只引用一个源字段，未验证[多字段 AND](Iceberg条件过滤安全设计.md#多字段-and-安全设计)。

### 本机 Console 多字段 AND 复验

2026-12-22（北京时间）沿[本机样表与授权对照](#本机-console-双引擎直接投影复验)。Gateway、System、Meta、DuckDB 回显 `e6ef34d7c1`，Develop、Manager 回显 `401810f4d5`。两版均含 [#775](https://github.com/pampa0629/addp/pull/775)，Iceberg 专项文件无差异。普通用户见[MinIO Hosted](#develop-多字段-and-联验)。

首次 DuckDB 误用显示名 `Iceberg Local Polaris` 作 SQL 首段。预检 200，提交 500，提示“联邦查询必须引用至少一个当前可用的源引擎”，无结果，不计入表。按[过滤设计示例](Iceberg条件过滤安全设计.md#多字段-and-安全设计)改用 `Iceberg_Local_Polaris` 后两端各五次成功，均 LIMIT 3。下表略引号和表路径。

| 输出及条件 | 两端工作台和响应 |
| --- | --- |
| station、reading、quality，station IS NOT NULL AND quality IS NOT NULL | (A, 10, good)、(B, 20, fair)、(C, NULL, unknown) |
| station AS site，reading >= 10 AND quality <> 'good' AND reading < 30 | 仅 B |
| station AS site，quality = 'unknown' AND reading IS NULL | 仅 C |
| station AS site，reading >= 20 AND quality = 'good' | 0 行，显示“执行成功，但无数据” |
| reading、station，quality IS NOT NULL AND station IS NOT NULL | (10, A)、(20, B)、(NULL, C) |

[两端逐例执行 UUID](https://github.com/pampa0629/addp/blob/8175b2e8038e0a1021811a098863f166a120dd60/docs/plan/Iceberg来源与字段保护.md#L349-L355)

十次结果均核对执行号、表 UUID、输出列序、原生 ID 和行键。对照列 ID 依次为 1、2、3，末组为 2、1。仅输出 site 时，响应只含原生 ID 1，未交付两个隐藏列。空集仍有 site 结构，预览为 `[]`。空集用例的两个条件单独看各有命中，交集为空。

撤后重提第二组，DuckDB `c7a38650-b63e-4913-80e6-65b7e6987913`、Spark `8bf9fe97-d15b-49f1-8b4a-b14b8cbb436a` 均在 `authorization` 失败。历史详情无预览行，未调原 `/result`。403 与跨页范围见[双引擎联验](#develop-多字段-and-联验)。

**联邦来源别名复验。** 2026-12-22 北京时间，[#808](https://github.com/pampa0629/addp/pull/808) 随 [#824](https://github.com/pampa0629/addp/pull/824) 合入，Gateway、System、Develop 就绪版本均为 `cf5ed6381e903504b7a4319ae3aaa92c0af168ec`。本机 Console 用开发管理员账号复验上表第一组 SQL。DuckDB 用双引号，Spark 用反引号。表路径为 `science.projection_sample`，两次对照只改变路径前的来源名。

| 引擎 | 填显示名 `Iceberg Local Polaris` 后点击执行 | 改为 `Iceberg_Local_Polaris` 后自动预检 |
| --- | --- | --- |
| DuckDB（18） | 14:28:48，400，`68959b29-2ba0-4179-b71d-f9848e9ace8f` | 14:29:38，200，`36247cac-eb95-4465-b9e2-3aa08c9c6559` |
| Business Spark（4） | 14:29:10，400，`4c5b4835-c00e-4bde-ab8d-29b2a4db316d` | 14:29:21，200，`2b27d6c3-ea4f-42c4-bc49-e25051770ae1` |

表中记录 Gateway 的 `POST /api/v1/develop/query-preflight` 状态码和请求 ID。显示名均返回 `source_reference_unavailable`，编辑器与失败诊断均提示使用 SQL 别名，并指引双击左侧资源树中的目标表插入保留大小写的完整表名。正确别名均返回 `allowed=true`。从首次点击执行至最后一次预检，浏览器未发出 `POST /api/v1/develop/executions`。本轮未改授权，未读取表内容，未直接调用执行提交接口。上文首次提交的 500 保留为修复前记录。

### Meta 命名空间快捷扫描复验

2026-12-11 本机独立 Console／Meta 前端经 Gateway、Meta Worker 扫 Business MinIO（Iceberg Local Polaris 引擎 45）。原 `science` 行只交名称，`a9874993-923f-4553-bc53-fbbbfa98fc86` 缺类型定位失败。修复后行操作与「选择资源扫描」共用 Engine Catalog 适配器与手动入口，确认框显示实际范围。

| 入口 | 请求中的唯一 `targets` 定位 | 实测 |
| --- | --- | --- |
| `science` 行「扫描」 | `addp://engine/45/path/science?type=namespace` | HTTP 201，执行 `1a15c164-57cc-4ccf-88ba-23e81c8066c9` 成功，扫描 1 张表。 |
| 「选择资源扫描」选第三层 `survey/urban/daily` | `addp://engine/45/path/survey/urban/daily?type=namespace` | HTTP 201，执行 `33dbd29e-a2c1-4d6b-a5ec-3a9fd2289ba9` 成功，只扫描 1 张表，`survey/urban/daily/observations` 落库。 |
| `survey` 父命名空间行「扫描」 | `addp://engine/45/path/survey?type=namespace` | HTTP 201，执行 `98dec7a1-f3bc-46d8-aaea-cbb59df989e5` 成功，扫描 4 个目录节点、2 张表。此时才登记相邻的 `survey/rural/observations`。 |

三个请求均为基础扫描。两个子命名空间中的同名表具有不同的 Iceberg UUID，完整路径分别保留。多层精确扫描先于父分支扫描执行，用相邻分支的首次落库顺序核对范围。样表留在专用 warehouse，两个新增表的 Polaris 夹具只授元数据发现权限，本轮没有签发 ADDP 内容读取 Grant。

### RustFS 单表临时凭据

2026-12-10 使用仓库固定的 Apache Polaris 1.9.1 和 RustFS 1.0.5 在本机独占容器中通过 `make test-common-iceberg-rest COMMON_ICEBERG_REST_TEST_ARGS=--rustfs-read-lease`。Polaris 指向 RustFS 的内部 S3 端点，夹具客户端使用临时映射的回环端口。Catalog 重启后，`science.observations` 的 UUID 和元数据路径保持一致。

只读 Catalog 身份仅发现获准表。ADDP 获精确表位置、有效期 (0, 1 小时] 的临时凭据，读元数据核 UUID 成功，读邻表及写本表均 403。独占容器、卷、网零残留。空表只证存储权限，Meta、Grant、Manager 和 Develop 实际数据见[完整部署回执](Iceberg逻辑表读取与撤权.md#rustfs-完整部署读取与撤权)。

端点配置见 [Apache Polaris RustFS 示例](https://polaris.apache.org/guides/rustfs/)。

[doc1]: ../spec/Security投影同步与出口执行.md#102-develop-当次原值结果与脱敏历史
