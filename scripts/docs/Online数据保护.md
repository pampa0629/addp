# ADDP 脚本：Online数据保护

[固定范围验收](#分组实测范围)通过。v44／v10（`421da33a`）不覆盖分组扩展，v45 断言失败、v46 软件源 DNS 阻断及两次权限 403 分别保留。

[返回脚本导航](../README.md) · [返回测试与发布入口](测试与发布入口.md#test---测试与发布门禁)

本页导航：[现行契约与证据边界](#现行契约与证据边界) · [Transfer 固定夹具](#transfer-固定夹具) · [原值访问身份与清理](#原值访问身份与清理) · [MySQL 与空间字段保护](#mysql-与空间字段保护) · [Service 角色方式撤销后的旧游标](#service-角色方式撤销后的旧游标) · [用户角色资格撤销](#用户角色资格撤销) · [角色资格自然到期](#角色资格自然到期) · [Develop 角色资格自然到期](#develop-角色资格自然到期) · [Transfer 资格自然到期与旧文件](#transfer-资格自然到期与旧文件)（[v30](#v30资格到期与旧错误投影)／[v31](#v31角色原因与执行来源)／[v32](#v32响应缓存证据)） · [四出口逐原因矩阵](#四出口逐原因矩阵) · [默认导出规则变化失效](#默认导出文件随保护规则变化失效)

测试分层、身份和清理规则以[测试与验收规范](../../docs/spec/addp测试与验收规范.md)为准；历史结果仅适用于所列源码和运行尝试，不代表当前 HEAD 已重跑。

公共准备统一引用[部署 profile](Online编排与观测.md#部署-profile-与触发)、[身份与拓扑预检](../../docs/spec/testing/T4-Online验收规范.md#开关身份与拓扑预检)、[报告与凭据脱敏](../../docs/spec/testing/T4-Online验收规范.md#报告)及[数据、超时与清理](../../docs/spec/testing/T4-Online验收规范.md#数据超时与清理)。`security-transfer-protection` 使用 macOS 专用永久夹具；`security-plaintext-access` 与 `security-mysql-owner-protection` 使用各自 Hosted 一次性环境，身份与清理范围分别按下文执行。

## 现行契约与证据边界

当前只用领域 `addp.security-mysql-owner-protection-online/v46` 和浏览器 `addp.security-manager-export-browser/v10`。下文版本号标识断言来源或历史证据，继承关系以[现行校验器](../test/security-mysql-owner-protection-online.py)为准。

保护方式、角色资格及导出有效性的能力契约见[数据安全规范](../../docs/spec/addp数据安全与隐私保护实现规范.md#711-默认方式与角色可选方式)。本文维护 suite 断言与版本差异；已归档的固定源码、运行尝试、失败和清理结果见[数据保护与执行血缘历史证据](../../docs/spec/testing/evidence/数据保护与执行血缘历史证据.md)，不由版本号推导某次验收已通过。其中[四出口实际停机 v9](../../docs/spec/testing/evidence/数据保护与执行血缘历史证据.md#四出口实际停机--t4-v9)、[四出口重新发现 v10](../../docs/spec/testing/evidence/数据保护与执行血缘历史证据.md#四出口重新发现--t4-v10)分别维护对应旧证据，不作为 v23～v33 新增范围的通过记录。

### Hosted 精确许可准备与清理

2026-11-07 确认的六项许可仅限当次隔离 Hosted。普通消费 User 对 MongoDB `Outdoor.Persons` 和 MySQL `security_fixture.customers`、`security_fixture.bank_card_accounts` 各持独立 `metadata_read` 与 `read`。原七张 PG 表、角色、功能 Permission 和原值审批不变。`read` 不绕过脱敏，带 `read` 的成功不能证明仅元数据许可可搜字段名。

- **签发**　独立准备账号按原权限 basic 识别两个引擎，从 System 取可信指纹和边界。先验三项元数据许可及精确 DataItem 可见，再逐项授读，同一用户的 Manager 固定检索裁决 `content_readable` 须由 false 转 true。禁止扩大目标、改授父节点或换主体。保留 v44 字段高亮、算法／重启和浏览器 v9 断言，名称命中不足。
- **追踪**　每次写前将 `request_id`、动作、目标、身份与 Run 记入私有 `0600 security-record-grants.json`，含结果未知的请求。checkpoint 限同 Run、同主体、三目标各两动作，拒绝重复、错配、越界和丢失已签关系。消费端与浏览器不接收准备凭据。
- **清理**　所有退出路径（含初始化失败和中断）在停应用前由独立子进程重载凭据。先撤读验不可读，再撤元数据验不可见。单项失败仍尝试其余目标和动作，总结果记失败。
- **回执**　`security-record-grant-preparation.json` 与 `security-record-grant-cleanup.json` 用 `addp.security-record-grant-fixture/v2`，核两类各三项、pending 为空、`content_unreadable` 和 `metadata_hidden`。不兼容旧三项回执。该变更沿用领域 v44／浏览器 v9，保留两次 Hosted 失败，确定性门禁与 T4 分判。

### 统一门禁与结果认定

`make test-security-online-runner` 验确定性反例与清理，纳入 `make test-online-runner` 和 Platform CI。PostgreSQL／MySQL 存储和 Provider 分验 T2。真实 HTTP 与浏览器只走隔离 Hosted `make test-online ONLINE_SUITE=security-mysql-owner-protection`。

按源码分别认定确定性、协议、真实 HTTP 与浏览器。v24 不含 v25 新 runtime，v27 不证自然到期或其他出口，v30 不证 v31 新错误。v37–v39 原轮无独立 Hosted 结果，后续覆盖见[v44 实测](#v44-实测范围)和[v46 实测](#分组实测范围)。未执行、跳过、失败或清理失败均不算通过。

## Transfer 保护与原值访问

### Transfer 固定夹具

`security-transfer-protection` 的环境字段沿[macOS 场景准备](Online编排与观测.md#按场景补充)，完整必需项以[Host Gate](../test/online-host-gate.sh)为准；夹具、读取身份与断言见[正式场景](../../docs/spec/testing/scenarios/数据保护.md#security-transfer-protection)。该入口全量启动 System、Gateway、Meta、Security、Transfer 和 Manager，由 `business/scripts/online-security-transfer-fixture.sh` 管理固定 MongoDB 源与 PostgreSQL 目标。

专用环境长期预置分别指向只读 MongoDB 账号和 PostgreSQL Fixture 的 Engine Instance，专用 Tenant 预置平台推荐的手机号敏感类型、识别方式和默认保护规则。

suite 经 Gateway 扫描两端资源；首次运行允许为固定 MongoDB DataItem 建立一个永久 Security 纳管，后续必须复用同一纳管并确认 Transfer 已安装 `export → mask` 投影。每轮创建两条带 Run ID 的 bounded Transfer 任务：不输出手机号的可证明 MQL 必须正常写入，输出手机号的可证明 MQL 必须写入遮盖值且明文计数为零。

固定 Engine、纳管和目标表属于专用 Runner 的永久 Fixture，不按本轮临时资源删除；临时 Transfer 任务在 `finally` 按捕获 ID 删除并逐条确认 404，不能撤销投影、管理员绕过或为 MongoDB 增加白名单。

### 原值访问身份与清理

`security-plaintext-access` 使用唯一 Hosted Linux x86_64 一次性部署，由[共享 Security Host Gate](../test/online-hosted-security-gate.sh)准备；当前身份、精确表读取 Grant、初始化与退出范围统一见[原值访问正式场景](../../docs/spec/testing/scenarios/数据保护.md#security-plaintext-access)。System owner helper 创建两名不同的普通 User：申请人持有原值申请权限，审批人持有审批与撤销权限，两者都不取得准备身份权限。`ADDP_ONLINE_TEST_APPROVER_ACCESS_TOKEN` 由当轮身份夹具生成，不能使用个人环境审批 Token 或 macOS 永久夹具替代。独立准备身份建立手机号识别和默认遮盖规则，完成当次 `addp_online_security.exemption_source` 的精确读取授权后移除准备 Token。

申请人在 Manager 预览确认手机号已遮盖并从该出口提交申请，另一人在 Security 批准；仅申请人在有效期内看到原值，审批人仍脱敏，到期后 Manager 根据本地投影恢复遮盖，不调用 Security 判定或刷新投影。双用户页面与提前撤销的独有要求见[页面验收](../../docs/spec/testing/scenarios/数据保护.md#双用户页面与提前撤销)，真实停机期间的本地到期判定见[Security 不可达专项](../../docs/spec/testing/scenarios/数据保护.md#security-不可达期间的到期收敛)，各自运行与未覆盖范围分别认定。

Enrollment、Assessment、申请、授权及不可变修订在业务验收期间完整保留，退出随该次 disposable Infra 整体销毁；不篡改或直接删除审计，也不将业务期间保留与最终零残留混为一谈。身份、浏览器报告、恢复或清理缺失／失败均不能计为通过，具体证据要求沿上述正式专题。

## MySQL 与空间字段保护

**运行与取证**　[正式准备规则](../../docs/spec/testing/scenarios/数据保护.md#部署与四出口主链路)、[Security Host Gate](../test/online-hosted-security-gate.sh)与[T4 专用环境](../../docs/spec/testing/T4-Online验收规范.md#专用环境)约束临时部署。Business 只管 PostGIS／MySQL 物理数据和 owner-only Engine 描述。System 建独占租户、最小权限普通用户、独立登记者和治理初始化者，分用 System、Security API 登记引擎和初始化分类、等级、email／phone 及默认保护。业务前移除初始化令牌。

- 套件 2400 秒，单请求最多 30 秒，产品保护同步 30 秒，三组资格各自然到期 90 秒。只对该套件一次性身份设 `AccessTokenTTL`、`RefreshTokenFamilyTTL` 各 4 小时。原 30 分钟准备令牌曾在六 Grant 清理时 `token_expired`，重读不续期，不引入刷新重试。
- `security-phase-timings.json`（`addp.security-phase-timings/v1`）在固定阶段首尾原子记录状态、UTC 时间与单调耗时。强停保留 running，不记错误正文、SQL、数据、参数、凭据或原值。只定位停止点，不能证明阶段完成。
- 重启保持 `build_id/git_commit/source_fingerprint`，含 Monitor 同版预检。Swagger 按 swag 模块构建版本选工具，不用 `swag --version` 常量推定。生成稳定性仅 T1。
- 先验默认保护同事务创建、非法参数整体回滚和探针清理，再经 Meta 扫描和 Security API 建 Enrollment／Assessment。成功、失败和中断均按[T4 清理规则](../../docs/spec/testing/T4-Online验收规范.md#数据超时与清理)精确清本轮服务与任务、停应用、毁业务容器、Infra 和 `runner.temp` 私有凭据，核零残留。

**MySQL 与 Console**　`customers.email` 在 Manager、Develop、Service、Transfer 均移除，保留五行非敏感数据。页面使用同一普通用户，核 `manager.data_item.read`，另需 `manager.content.read`、`manager.derived_artifact.create/read` 和 `monitor.execution.read`。

1. 在 Manager 点选能力声明支持的 CSV，用 Python 标准解析器核五行及字段。禁止 API 代点。Monitor 查并打开对应 Transfer 一次性执行，须成功、来自 Manager、无任务定义，`triggered_by` 等于已认证用户。
2. 新匿名上下文只允许首次 `/system/refresh` 401 和对应 Chromium 告警，各自计数。该导出流程登录后任何 401、业务失败或 warning/error 均失败，全程查 JS 异常。Playwright 失败、报告缺失或不符均阻断。[现行校验器](../test/security-mysql-owner-protection-online.py)核匿名计数、执行 UUID、业务计数和断言，归档截图后删除原始下载。

**空间属性**　PG `addp_online_security.spatial_algorithm_source` 与 `spatial_algorithm_transfer` 按 Meta 当前组件对三列字符串做 Assessment，绑定 phone 及初始等级。专用用户另需 `security.assessment.create`、`security.policy.read/create/update/delete`、`security.protection_baseline.update`。

- 依次设默认前后掩码、固定替换、普通 SM3。每次等四 Owner 确认最新投影，核五行、Unicode、null、空串异常效果和 `location_point`。掩码阶段仅 Manager preview 三字段分别全遮盖、固定替换、SM3，其他出口保持默认。
- Develop 按[查询几何值契约](../../docs/spec/addp引擎插件接口规范.md)直接核受保护原生 EWKB，JSON 恰为 `{wkt, srid}`，有限二维 Point、整数 4326、坐标逐行一致。禁止 SQL 改写、GeoJSON、裸 WKT 或十六进制替代。其余出口沿各自表协议。
- 有遗留活动策略即停，不接管。退出撤本轮字段策略并恢复完整 phone 默认规则，审计和 Enrollment／Assessment 随隔离 Infra 销毁。

### v23：通配符、计算拒绝与原因归类

单表通配符的 Provider T2 由既有 Common PostgreSQL `query-read-set` 与 MySQL 数据保护门禁覆盖，验证掩码／替换／移除、SM3 协同、四个 Owner 的共享消费、原值授权及默认历史、零行结构变化拒绝和事务结构锁。MySQL 隐藏列不按完整字段表强行展开。

Hosted `security-mysql-owner-protection` 报告 v23 的 `bank_card_metadata.develop_wildcard` 额外要求真实 Develop 执行 `SELECT *` 和 `SELECT b.*`，与同一固定夹具的直接字段脱敏逐项对照；

`bank_card_metadata.develop_mixed_wildcard` 要求额外执行直接别名位于通配符前后的两种混合投影，逐值核对敏感字段及副本的相同保护、NULL／缺失语义和非敏感副本保持；

`bank_card_metadata.develop_page_wildcard` 另外核对单层包装的外层星号／直接字段两种查询；

`service_sql_page` 使用实际 Meta 字段发布包含混合通配符的正式 SQL 服务，通过真实 cursor 连读 2／2／1 三页，严格校验全部敏感副本、行序和无重复遗漏，并删除本轮服务定义。

`computed_outputs` 另外要求真实 Develop 的 SUBSTRING／COALESCE／CASE／CAST／派生别名／UNION 六种敏感计算均在准备阶段拒绝，复读同一历史无结果；count(*) 和未受保护字段计算继续成功。额外发布的私有 SQL Service 必须按正式 403 合同拒绝敏感派生输出且没有结果，定义纳入本轮精确清理。只有实际运行通过才记为 T4，不把 Runner 单元测试计作运行验收。

保护原因细分沿用 execution-failure/v3 的闭合 reason：v23 必须精确核对 MySQL 六种计算及其历史为 `protection_computed_output_unsupported`，MongoDB 无法证明的派生输出为 `protection_lineage_unverified`，自然到期的 Develop／Transfer 为 `protection_expired`。浏览器同时核对具体原因与对应处理建议，不接受通用保护原因代替这些已证明原因；非法值导致的结果阶段拒绝尚无进一步类型化事实时仍为 `data_protection_required`。不得解析错误正文猜测子原因、放宽为任意保护错误或将原值授权扩大为计算许可。

### Service 已有拒绝场景的具体说明

未就绪、结构不匹配、操作不支持、计算输出不支持、自然到期的五个既有Service HTTP场景，除原403、`data_protection_required`及严格两成员响应外，还须校验各自完整的原因与处理建议。场景已确定预期原因，不从错误正文反推原因。领域客户端未设置Accept-Language，沿正式中间件默认中文校验独立固定文案；不导入产品翻译文件来生成期望值，也不接受通用保护、读取权限不足、其他原因或附带私有细节的文案替代。

`5a00785ae` 只验当时断言。此处不扩展请求或页面，尚未生效与血缘不可证仍限协议，实际中英文覆盖另见[自然到期页面](#浏览器-v10同一自然到期周期的中英文-service-页面)。

### v24／浏览器 v9：未就绪与结构拒绝

#### 未就绪探针

未就绪探针不能依赖“尚未人工复核”的自动发现窗口：命中检测器置信度的 Finding 会直接采用默认保护并进入 active。

纳管前，普通消费账号通过既有精确刷新入口，对原七张已获 read 的 PostgreSQL 表之一 `spatial_algorithm_source` 完成 deep 扫描，再读取同一 DataItem 并创建全新 Enrollment。准备账号的 basic 扫描只证明目录身份，不证明字段结构已就绪；无字段事实的零命中发现可以合法完成，但没有字段快照 Hash，不能代替本探针要求的有结构、零命中发现。不扩大扫描范围、权限或原总 deadline，也不放宽发现 UUID／字段快照 Hash 和前后修订不变的断言。

在既有、字段名不会命中检测器的 PostgreSQL 合成表人工指定敏感字段之前，先等待自动发现真实完成且 Finding 数为零，再等待五个 Owner 的 enrolling 空规则投影回执齐备，确认仍处于尚无人工 Assessment 的真实 enrolling 阶段后验证四出口 `protection_not_ready`；全部请求后再次核对同一发现、投影修订和 enrolling 状态不变，随后才沿原流程人工指定敏感字段并验正常脱敏。探针期间不暂停 Worker、不加锁、不改检测器阈值或产品状态。报告记录该组实际源与发现完成事实，后续人工指定、三算法、SQL拒绝和银行卡流程沿原路径继续。

#### 操作与结构拒绝

规则激活后，直接字段带字符串字面量过滤超出当前保守 SQL 输出重写子集时，验证 `protection_operation_unsupported`。

仅在当轮带 Security 归属标签的 MySQL 容器内给固定银行卡表增加临时可空探针列，不重扫 Meta 或更新保护规则，验证 `protection_schema_mismatch`，finally 精确删除探针列，并验证原规则修订未变及正常脱敏输出恢复。

三条拒绝必须各有实际 UUID、同一历史且无结果，普通用户真实 Owner／Monitor 页面按各自具体原因和建议展示，六张新增截图为必需证据；不接受其他保护原因代替，不改变源授权或产品规则。

#### 尚未生效的协议范围

`protection_not_yet_valid` 仅 T2。`make test-common-postgres` 以显式协议时间安装未来投影，重开后以当前时间拒绝准备，核诊断持久化、安全观察与无结果，再用正常新修订恢复掩码。不增产品开始时间配置或改时钟。

## Service 角色方式撤销后的旧游标

**Service 共用条件**　[统一门禁与结果认定](#统一门禁与结果认定)核实际派发、报告字段、资源数及删除派发／报告后的拒绝。v34–v41 沿同一套件和权限。创建即记服务 ID，所有退出路径逐一删除验 404，单项失败仍清其余服务，逐项撤销本轮 Policy 并核 revoked，保留默认规则。

- SQL 只保存声明、发布默认值和选择，不回写调用值。分别断言无单一 Meta Source、SQL 与发布请求一致、`named_parameters` 与声明数组完全相等。无参数也须 DTO 原样给 `[]`，不接受缺失、null 或夹具补值。
- 报告只存服务与字段身份、定义和策略修订、回执、HTTP 矩阵、独立结果摘要、游标 SHA256／长度及拒绝和恢复事实。不留参数值、源值、CSV 正文、完整游标或凭据。

**方式撤销（v26）**　`service_role_cursor_revocation` 用已评估 MySQL 银行卡合成表和普通用户，仅本套件补 `service.definition.update`。本人角色自查及可选方式接口取资格与引用。临时策略限 `service/service_execute`，默认保留 1/1，角色全遮盖 0/0。不动角色成员、源或原值授权。

1. 发布私有原生表服务，JSON／CSV 共用 JSON 游标读 4+1 行，独立核五个唯一 ID、相邻字段、全星号、Unicode、null 和 CSV 空单元格。
2. 撤策略后等同投影更高 revision、新发布 cursor 与 acknowledged。保留定义和失效选择，两格式旧游标与无游标均须 `409/query_protection_choice_invalid`，仅安全错误、无结果。
3. 验失效选择可直接停用，显式清空保存、启用后恢复默认。仅 HTTP，浏览器覆盖按[统一结果认定](#统一门禁与结果认定)单列。

### v34：SQL 双别名、撤销与默认恢复

`service_sql_role_cursor_revocation` 增一个私有单表 SQL 服务。沿 v26 合成表及 Assessment，敏感字段直接输出 `card_alias`、`card_copy`。候选用 POST JSON 交 SQL 和引擎，只返一个真实源字段。保存单条源选择，ID 由 Security 提供，不以别名代替。

**原生表与 SQL 服务共用断言**

- 空选择默认 → 全遮盖 → 主动清空恢复默认。每次等同一 Owner 新 revision／cursor acknowledged。默认五行按 4+1 读 JSON／CSV，SQL 核双别名，均验Unicode、NULL、空串移除和普通字段。恢复两页 CSV 哈希与初始一致。
- 撤方式后按 v26 核 409。保留选择保存或停用后重新启用均拒绝，版本不进。所有响应唯一 `Cache-Control: no-store`，本人角色、Membership、授权版本、Baseline 不变。记录行数、结构、角色观察和修订摘要，策略审计随 Infra 销毁。
- 参数场景在上述三阶段均验边界。续页改值、缺必填、多参及错型须 `400/invalid_structured_query`，只返 JSON 错误、无数据。方式撤销须用合法同参验证，不能用 400 替代。[Service 本地 SQL 验收](../../service/docs/testing/查询与要素协议.md#sql-单表角色方式本地验收2026-11-03)的 Persons 十二项／六份 CSV 不覆盖隔离合成源。

### v35：SQL 输入命名参数与游标绑定

`service_sql_parameter_role_cursor_revocation` 另建一个私有服务。`:minimum_id` 为必填无默认 int，只替过滤常量，不作标识符或片段。候选、查询、续页均在请求体显式同参，不进 URL。值 1 验五行，值 2 独立验 ID 2～5，换值不改版本，旧游标换值两格式均拒绝。核服务计数，未涵盖其他类型、可选默认、原值授权或资格变化。

### v36：SQL 角色资格撤销与自然到期

[主动撤销](#用户角色资格撤销)与[自然到期](#角色资格自然到期)各增一个双别名 SQL 服务。各组与原生表共享一次资格变化，SQL 摘要独立。候选到恢复始终显式 `minimum_id=1`。两服务先各验 4+1 页，失效后 JSON／CSV 旧游标和新请求均须 403 资格拒绝、仅 JSON 错误、唯一 no-store。显式移除选择后分别恢复五行默认。

### v37：可选默认参数的保护与游标

`service_sql_default_parameter_role_cursor_revocation` 增一个私有服务，`minimum_id` 为可选 int，默认 1。候选尚无服务定义，须显式绑定默认。三个阶段均验下列情形。

- 省略 `parameters`、空映射和显式默认等价。省略与显式两页 JSON／CSV 行列及 CSV 字节一致，游标双向续读，版本不变。
- 合法改值改变结果 ID。旧游标改值、显式 null、布尔、对象、空串和未声明参数均按上述 400 拒绝。
- 撤方式后省略与显式默认的新查询及旧游标两格式均报 409 方式失效，主动移除才恢复初始 CSV。

### v38：发布默认值修订与旧游标拒绝

恢复初始 CSV 后用[正式默认值修改入口](../../service/docs/architecture/查询发布与执行.md#已发布-sql-参数默认值修改)的版本 PUT 改 `minimum_id` 默认 1→2。后续默认修订共用规则为只持久化新默认并推进管理版本，SQL、来源、其他声明和空选择不变，查询不回写。旧版本游标省略或显式旧值，两格式共四次均报 400 参数错误，证明即使同值也受版本约束。

新查询省略与显式默认 2 均返 2–5 行，CSV 字节一致。显式旧值 1 仍可分页 1–5。核双别名默认保护、NULL、空单元格、依赖版本变化、角色事实与 Baseline。报告加 `published_default_revision`，资源数不变。反例含默认未持久化、版本不变、SQL 被改、旧游标放行。Runner 退出 0（41／80／198／185／376 项及登记 CLI），所属 171 项通过。

### v39：新默认值游标的连续第二页

同服务加可选 string `minimum_code`（默认 CUST-10001，筛原 `customer_code`），仅修订 int。候选显式绑两项。保留旧版本四次拒绝和显式旧值新查询。

1. 修订前显式新值、修订后省略→显式和显式→省略共三组，2+2 页按 ID 稳定不重，合并等于单次四行。三组第二页 CSV 字节一致。逐值核邻列、双别名掩码、NULL／移除和 CSV 空单元格。修订后依赖版本稳定。
2. 每页 CSV 的 has-more、Service-version 各唯一且匹配 JSON。只额外采这两类头全部值。新游标改 int=1 或 string=CUST-10003，双格式四次均按 400 拒绝，独立于旧版本校验。
3. `published_default_revision.continuation_checks` 只记计数、ID／CSV 摘要、版本和布尔事实。双向续页、参考、分页头、拒绝状态／原因／缓存及失败中断清理均须反例。本机 Persons 5+5 对照十行的 9 项／9 组不替代 Hosted。

### v40：允许值列表内的默认修订与失败不变性

按[参数允许值契约](../../service/docs/architecture/查询发布与执行.md#命名参数展示与固定选项)发布 int 1/2、string CUST-10001/CUST-10003 及双语标签。续页改值须用列表内合法值，排除值域错误。

默认 1→2 前分别以版本 PUT 交 3、CUST-10002、合法 int 混非法 string。各报 `400/invalid_named_parameter_defaults`，仅本地化 error/error_code。每次 GET 核完整定义、版本、默认、选项和标签不变。旧游标仍能取末行 JSON／CSV，版本、分页头及唯一 no-store 不变。成功修订续验 v39。

`published_default_revision` 记 `invalid_default_updates`、`unchanged_default_cursor`、`option_domains_preserved`。资源仍 `14+task_ids`。Service PG 核持久化和原游标，Console 核双语固定选项及自由标量。

### v41：字符串默认值修订后的保护与续页

按[已发布默认值修改契约](../../service/docs/architecture/查询发布与执行.md#已发布-sql-参数默认值修改)保持 `minimum_id=2`，只改 `minimum_code` 默认 CUST-10001→CUST-10003。先以显式新值验 2+1 页对照单次三行。null、数字、布尔、空串、列表外及混合非法更新沿 v40 失败不变判据，原 int 修订游标仍可用。

成功后按 v38 核旧版本四次拒绝，按 v39 核新默认双向续页、掩码、空值、分页头和合法改值四次拒绝。新查询显式旧 string 仍返 ID 2～5。过期管理版本更新须 `409/resource_version_conflict` 且定义不变。`published_default_revision.string_default_revision` 分 Service Go、PG 和 Runner 核验。

## 用户角色资格撤销

**资格场景共用条件**　System 在隔离租户分别建普通用户，功能留主角色，资格角色只重复已有的服务定义读取权。仅隔离 Tenant 管理员经正式 IAM API 操作本轮精确 Assignment，不消费数据、不直写 SQL。凭据限本轮 owner-only Secret，不传浏览器或写报告。按[统一结果认定](#统一门禁与结果认定)保留身份、分配、期限、权限、数据库观察、令牌状态、游标摘要与拒绝／恢复事实。

**主动撤销（v27）**　`service_role_membership_revocation` 先验选中方式及同游标 JSON／CSV 两页。仅撤资格分配，保留主角色、Policy、Assessment、定义、选择和投影。旧令牌 401 只证失效。同一人密码重登，租户、成员和功能权限不变，授权版本前进，本人角色仅少该项。

撤销和下节到期均须两格式旧游标及无游标精确 `403/query_protection_roles_unavailable`、无结果，不能以 401、409 或通用拒绝替代。显式移除选择恢复默认五行两页，不补角色。撤销组所有退出路径核已撤销，按上文清理服务与策略。

## 角色资格自然到期

**三组到期共用条件**　Service、Develop、Transfer 各先发对应 Policy 并等同步，再按 System 数据库时间新建独立 90 秒资格并登录一次。不得改旧审计、个人账号、产品期限或时钟。到期前完成正向对照，真实跨过 `valid_until` 后复核同一 Access Token、主体、租户、成员、授权版本和功能权仍有效，仅资格角色消失。Assignment 仍 active，`effective_state=expired`，期限不变、无撤销。Policy、Assessment、投影与选择保持。

成功不撤销、不续期、不重登。失败或中断仅撤本轮仍有效的 Assignment，已到期则核 expired 并留审计。清理跨期冲突只重读，不重放写命令。策略及临时资源按归属清，审计随 Infra 销毁。

`service_role_membership_expiry`（v28）复用 v27 用户与角色，先验五行两页及旧游标，到期后按上节核 403 与同会话恢复。按[统一结果认定](#统一门禁与结果认定)独立计证。

## Develop 角色资格自然到期

`develop_role_membership_expiry`（v29）沿上节到期规则。独立普通用户主角色保留查询执行、数据读取、执行授权创建、本人历史及 Meta 读取。专用 Policy 限 Develop/query。

- 到期前同一 UUID 的实时结果全遮盖，历史默认脱敏，快照留选择。
- 到期后旧实时结果报 `409/query_protection_roles_unavailable`，旧成功历史仍默认。保留选择重查须有新 UUID，preparation 以 `protection_role_choice_unavailable` 拒绝，历史无结果。须排除执行授权过期。
- 显式空选择重查恢复五行默认结果。新增执行与审计随隔离 Infra 销毁，未增浏览器专项。见[统一结果认定](#统一门禁与结果认定)。

## Transfer 资格自然到期与旧文件

### v42：扫描准备身份与业务精确刷新

仅限 `security-mysql-owner-protection` 隔离夹具，生产权限和 API 不变。

1. **准备者**　扫描或授权前验证 source initializer 是同一临时 Tenant 内区别于 consumer 的当前 User。功能限原 11 项加 `meta.scan_task.execute`、`meta.scan_task.read`，多缺均停止，不补权。沿既有引擎管理范围先 PG 整引擎 basic，失败不写授权。成功才签发 `addp_online_security` 七表精确 `read`，随后由 consumer 等待检索。
2. **消费者**　角色与权限不变，业务 Runner／浏览器不得持准备 Token。只从本人目录解析七表的名称、table 类型及正整数 ID，以 `engine_id` 和精确 `item_id` 做 deep 刷新。禁止父 schema 或整引擎。越表、身份不明、扫描失败均停止。MongoDB 查询的三个 PG 目标分别刷新，v42 以逐表真实扫描 UUID 映射替换单值，单目标仍记精确 UUID。此版不扩大 MySQL／MongoDB 来源范围，后续许可见[六项许可](#hosted-精确许可准备与清理)。
3. **门禁**　System 夹具 Go 和 `make test-security-online-runner` 核上述顺序、请求、拒绝与失败／中断清理。同步 CI 登记和派发／报告断言。保留浏览器 v9、`14+task_ids` 资源计数、四出口、六计算、Mongo、资格生命周期、int／string 默认修订及完整清理。[v41 首败与 v42 回归](../../service/docs/testing/查询与要素协议.md#sql-角色资格生命周期隔离断言2026-11-04)与 Hosted 分判。

### v30：资格到期与旧错误投影

`transfer_role_membership_expiry` 由独立普通 Transfer／Develop 导出用户按[三组到期规则](#角色资格自然到期)验证。主角色含手动任务 CRUD／执行、Develop 查询／读写效果、执行授权创建、Meta 与资格所需只读权。Policy 限 transfer/export，不动源或原值授权。

| 时点 | 任务与物理目标 | Develop 导出 |
|---|---|---|
| 有效 | 独立 bounded/snapshot/native-table 任务把 MySQL 银行卡五行写 PG，逐值验全遮盖及邻列 | 默认脱敏查询快照另冻 export 选择，正式全量导出核五行 CSV 字节、Unicode 和 null／空单元格 |
| 到期 | 保留选择启动、仅改名和本人 selection check 均 `409/transfer_protection_roles_unavailable`。仍仅一条执行，目标不变 | 旧状态、下载和原查询再导出均无结果。v30 的 BFF 曾统一报 `409/query_protection_choice_invalid`，资格归因只认 System 观察和 Transfer 直接拒绝，不解析正文 |
| 移除选择 | 显式清空再启动，恢复五行默认 | 新查询显式空 export 选择，新 CSV 逐值验默认保护，旧文件仍拒绝 |

撤策略，删任务验 404。执行、会话与文件随隔离 Infra 销毁，见[统一结果认定](#统一门禁与结果认定)。

### v31：角色原因与执行来源

自 v31 起，旧状态、旧文件、原查询再导出和默认恢复后旧文件复读均须 `409/query_protection_roles_unavailable`。方式失效仍为 `409/query_protection_choice_invalid`。客户端、导出服务与三处 HTTP 写回另验角色／方式、401／403 和异常协议。v30 不证明新原因，见[统一结果认定](#统一门禁与结果认定)。

#### CSV 执行来源与拒绝条件

角色和恢复默认两份 CSV 下载前，同一普通用户用 `GET /api/v1/transfer/executions/{execution_id}` 核会话的 `transfer_execution_id`。须 UUID 匹配、成功、`task_id=0`、手动、`trigger_by` 为本人、实际读写各五行。任一缺失或不符即停止下载并清理。不得从公开 DTO 推导私有 User Actor／Execution Authorization。逐项注入反例只计 T0／T1。

### v32：响应缓存证据

两份 CSV 的创建、每次状态读取及下载均须唯一 `Cache-Control: no-store`。上节四次角色拒绝无结果，各将实际头值记入 `export_refusal_cache_control`。JSON、文件与错误共用传输路径，保留全部缓存头值，不采 Cookie 或凭据头。缺失、空值、重复矛盾、`no-cache`、公开或可存储均失败。六个真实 UUID、投影与目标不变及精确清理按[统一门禁](#统一门禁与结果认定)核验。

## 四出口逐原因矩阵

领域报告 v25 起在既有 suite 内给出 `protection_reason_matrix`，固定七种原因 × Manager preview、Develop query、Service execute、Transfer export。每个单元格必须明确 `runtime` 或 `protocol_only`，不能把共享协议测试当作对应 HTTP 出口已运行；矩阵的 runtime 单元格只有该次请求及对应强断言通过后才能生成。Manager／Service 保留原有仅含本地化 error 与 error_code 的保护 403，原因由受控的纳管状态、固定 SQL、原规则和结构变化事实证明，不增加公开子原因或解析错误正文。Develop／Transfer 校验同一执行 UUID 的历史、精确诊断、拒绝无结果；Transfer 另校验零写入及目标逐值不变。

| 原因 | Manager | Develop | Service | Transfer |
| --- | --- | --- | --- | --- |
| 计算输出不支持 | 协议层 | 实际 MySQL 查询 | 实际 MySQL SQL 服务 | 实际 PostgreSQL 查询源传输 |
| 血缘无法证明 | 协议层 | 实际 MongoDB 查询 | 协议层 | 实际 MongoDB 查询源传输 |
| 保护未就绪 | 实际 PostgreSQL 预览 | 实际 PostgreSQL 查询 | 实际 PostgreSQL 服务 | 实际 PostgreSQL 原生表传输 |
| 保护到期 | 实际预览 | 实际查询 | 实际服务 | 实际传输 |
| 尚未生效 | 协议层 | 协议层 | 协议层 | 协议层 |
| 结构不匹配 | 实际预览 | 实际查询 | 实际服务 | 实际传输 |
| 操作不支持 | 协议层 | 实际 MySQL 查询 | 实际 MySQL SQL 服务 | 实际 PostgreSQL 查询源传输 |

Transfer 的这两个 SQL 查询源拒绝复用套件已纳管的 PostgreSQL `spatial_algorithm_source.value_a` 合成字段，报告记录实际源 Locator 和引擎；它们不证明 MySQL 查询源已获支持。该矩阵最初使用的版本尚未声明MySQL `compute.query.read_session`，其配置校验400未计为保护拒绝；后续已实现的MySQL查询连续读取不改变这两项既有PostgreSQL拒绝探针的证据归属。MySQL 原生表的未就绪、结构不匹配、自然到期和正常脱敏搬运仍使用原有探针；不为验收扩大 Provider 能力、权限或源授权。

`make test-common-postgres` 的 `TestProjectionStoreReasonMatrixAgainstPostgres` 核四 Owner 七原因的持久化、重开、拒绝与修订恢复，仅 T2。PreparedQuery 证明及编译拒绝只用受控夹具。矩阵限普通表／MongoDB 集合，协议格仍缺实际出口 T4。临时服务和任务逐 ID 删验，结构探针由原夹具 finally 恢复。

未就绪探针的发现、空规则回执和清理前提统一见[v24 未就绪探针](#未就绪探针)，不另设自动发现窗口或修改产品状态。

查询源拒绝语句必须符合实际原生方言：PostgreSQL 的字符串字面量过滤可以安全重写，不能因 MySQL 的保守限制而预期 PostgreSQL 拒绝。Transfer 的操作不支持探针使用直接字段的 `SELECT DISTINCT`（血缘直接、输出重写不支持）；计算输出探针使用 `CAST(value_a AS text)`（血缘派生），不依赖尚不能证明所有函数依赖的 SUBSTRING 重载。两者须经真实 PostgreSQL Provider／Transfer pipeline 的精确准备拒绝和目标不变回归，且保留字符串过滤合法对照必须只写脱敏值；不扩展 Provider 或函数可信范围。

## 默认导出文件随保护规则变化失效

### v33：现行范围与来源绑定

v33 使用已纳管 MySQL 银行卡五行表、普通治理账号和独立 Transfer/export 覆盖策略，不扩权或改源。Manager 原生表用 Meta 树 `item_id` 取计划字段快照，Develop 固定同一成功直接字段查询快照，查询与导出均显式空选择。

### 三阶段导出与文件核对

同一用户完成默认、临时全遮盖、显式恢复默认三个阶段。每阶段分别经Manager原生表和Develop查询创建独立导出，核对会话与真实Transfer执行UUID、本人trigger_by、无任务定义、手动执行及实际五行读写，下载并逐值独立校验6份CSV的结构、唯一行标识、Unicode、null/空单元格、非保护字段及掩码。CSV仅在保护断言通过后写入现有artifact目录；恢复阶段按记录值与初始文件比较，不能要求未声明排序的原生表字节顺序固定。

### 旧会话失效与响应证据

临时覆盖发布并由Transfer确认更高修订后，两个初始会话的状态和文件在中英文下均应409/export_protection_changed；撤销该覆盖并确认再次推进投影后，初始及全遮盖的四个旧会话仍全部拒绝，合计24次真实拒绝。随后新建两个默认导出成功，旧文件不能因恢复原规则而复活。所有创建、状态轮询、成功文件和拒绝响应须单一no-store，拒绝JSON无结果／附件且给出本地化重新导出建议。传输层仅记录Cache-Control、Content-Type、Content-Disposition和X-Request-ID，不收集Cookie、Token或其他凭据头；每个最终边界以owner、阶段、会话、动作、语言及唯一request ID标识，不能复用展示名称当作唯一键。最终矩阵严格42项，状态轮询另留缓存检查证据。

### 策略恢复、审计与未覆盖范围

本轮策略变更必须绑定自己的Assessment、Transfer/export和唯一验收原因，采用当前版本的乐观并发控制；已有活动覆盖或并发他人变更时拒绝接管。失败、中断以及写请求结果不确定时均按真实读回的本次归属／修订恢复为revoked，不重放写请求、不覆盖他人修改。身份和功能资格、保护基线及原查询快照保持不变。成功保留6个导出会话、执行与策略修订审计及文件证据，随既有隔离Infra最终销毁，不新增清理接口或声称领域零残留包含这些保留审计；不得把物理清理报告与本轮实际保留范围混淆。此矩阵现已由文末v44／v9实际Hosted运行补证；确定性Runner门禁及此前本地Persons验收本身仍不能替代Hosted证据。

## Transfer PostgreSQL 两表查询脱敏落盘

领域报告 v43 在空间算法阶段之后读取原有的两个精确授权表 `spatial_algorithm_source` 和 `spatial_algorithm_transfer`。左表使用已恢复的手机号默认掩码，右表对上一阶段写出的合成 SM3 数据创建正式 Assessment 和本轮 Transfer/export 固定替换策略。沿原有 System 身份、Gateway、Transfer 任务 API 与独立 bounded Worker 执行，等待右表的 Transfer 投影确认后再提交查询。

查询按右表原值排序，使用 `LIMIT 2 OFFSET 1`，目标表应只有 ID 1 和 3。ID 1 左列为掩码，ID 3 左列因源值过短写入 NULL，右列均为固定替换值。两个别名分别保留左、右字段来源。敏感表达式 `pg_catalog.lower` 分别写向已存在目标和未创建目标，两次均在准备阶段以 `protection_computed_output_unsupported` 拒绝，读写计数为零。每条用例核对原执行 UUID、发起人和首个 Worker attempt 的开始及终态事件。

当次 PostgreSQL 夹具提前创建一个空目标，随后由 Worker 写入。物理核对检查两个精确目标的表标识、行和不存在状态，并以两个源表的摘要核对源数据。领域报告只保存判定及数量。任务按 API 删除并确认 404，固定替换策略按版本撤销并等待同步。物理清理只处理本轮预检时已证明不存在的目标名，校验两表均无残留。右表的治理记录与执行审计随隔离环境销毁。确定性校验仍使用 `make test-security-online-runner`，真实 T4 由专门 CI 会话执行。

## Service PostgreSQL 两表 JOIN 角色资格撤销（v44）

复用空间算法及 Transfer JOIN 已准备的两个 PostgreSQL 普通表 `spatial_algorithm_source` 与 `spatial_algorithm_transfer`、原有精确表范围和 Service 普通用户。两个来源的 `value_a` 各自安装 Service 角色选项。候选必须按 DataItem 返回两条同名字段及各自输出列，保存只选择左表。撤销前逐页核对 JSON 与 CSV，左表两个别名全遮盖，右表保持默认掩码，NULL 与 CSV 空单元格对应。查询按 id 分页，每页状态及 CSV 响应头独立核验。

沿现有真实 IAM 撤销，仅撤销同一个资格分配。旧会话核对 401，同一普通用户重新登录后，两种格式的旧游标及无游标查询均须精确 403 / `query_protection_roles_unavailable`、无结果且 `no-store`。两侧 Policy、投影和已保存选择保持。主动移除选择后恢复双表默认脱敏及两页结果。临时服务与两条角色策略在成功、失败或中断后精确清理。领域报告在 `service_role_membership_revocation.postgres_join_eligibility` 留存候选列、分页、拒绝和恢复证据。浏览器合同仍为 v9。

## v44／v9 实际 Hosted 证据（2026-11-08）

<a id="v44-实测范围"></a>

[Run42454542147／Job128650659824](https://github.com/pampa0629/addp/actions/runs/42454542147/job/128650659824)，attempt 1，`bd68a07014353d5c4a693fd863b3a3428bfdf460`。v44／v9 的 27 阶段、21 图目视、六项临时许可撤销与清理通过。涵盖 42 条导出边界、六份 CSV、Transfer 两表 JOIN、Service SQL 资格与默认修订。七原因四出口为 20 runtime／8 protocol_only，尚未生效仅 T2。[Security本次验收记录](../../security/CLAUDE.md#v44-完整-hosted-验收与清理闭环2026-11-08)保留原件、重启、UUID 及审计，未留 HTTP 原文不能据报告复原。未重跑早期 v33／v43，原失败保留。

后续[本轮实现与验证](../../service/docs/testing/查询与要素协议.md#service-保护拒绝细分与持续提示2026-11-08)改验到期原因、续期或长期有效建议及持续提示，恢复即消失，不再查短暂通用 toast。403、两成员错误体、五行恢复及 21 图不变。此改动不计入上述版本。

### 浏览器 v10：同一自然到期周期的中英文 Service 页面

沿用 v44 的私有 Service／Transfer 同一 90 秒自然到期周期、20 runtime／8 protocol_only、身份、权限、资源、40 分钟预算及原件清理。只通过 Console 语言菜单切换，等待 iframe 同步，不改 localStorage 或模拟响应。

1. Service 中英文均先取五行。到期后先验英文拒绝，再切中文核 `Accept-Language: zh-cn`、完整原因与续期建议。两种语言均须 403、持续显示错误并清空旧结果，禁止显示“暂无数据”。
2. 同一资源恢复长期有效并同步，中文先验五行安全结果与错误消失，再回英文验恢复。新增三次中文请求（初始、拒绝、恢复），不增加写入。
3. v10 报告必填严格布尔值 `service_chinese_expiry_verified`、`service_chinese_recovery_verified`，两次 Service 403，原 21 图加中文拒绝／恢复共 23 图。只验到期原因，未推及其他 UI。

### 技术字段检索消费现行续查契约

准备、重新发现、重启和浏览器同源探针共用 Manager `GET /search`。固定 q、引擎及 `page_size=50`，核 `data.results`、页大小、布尔 `exhausted` 与不透明 `next_cursor`。不用页码或 total。短批、空批仍按原游标续查至耗尽，全链共用原短截止，不记录完整游标。拒绝重复游标、畸形分页、跨引擎和重复目标。

页面须点击“继续查找／加载更多”，核精确 locator、资源身份和真实字段名高亮。仅保护未就绪和搜索隔离按稳定码等待。400、权限 403、无效或过期游标立即失败，不重开。沿用上节断言。原 6ef 失败或清理成功均不能证明中文页面通过。

### 精确源许可准备与清理的观察协议

[六项许可](#hosted-精确许可准备与清理)复用 `online-engine-registration.py` 的 `ExactRecordGrants`。`metadata_read` 走 meta-query，`read` 在准备、签发后、撤销后与最终核对时遵循[System搜索观察协议](../../docs/spec/addp授权上下文规范.md)。

每次独立观察用新的 16 字节小写十六进制 `query_nonce` 和显式 `expected_observation_tag=null`。核时间、目标、布尔裁决、可见目标指纹与合法不透明标记。同次复核带原 nonce 和标记，依据变化或协议不符立即失败，不重试。写后另起观察。标记不跨写入、不落盘或记日志、不作授权。

语言、分页和标签时序反例走既有 Security Runner 和 CI 登记，Transfer 另走原入口。确定性回归不替代真实许可或页面验收。Hosted 重派仍需明确授权。

### v45：PostgreSQL 分组三出口与方式撤销

手工派发该 suite 时，可用 `security_source_commit` 锁定已审阅的完整小写 40 位源码 SHA；只接受派发提交的祖先，且必须与实际 checkout 的 HEAD 一致。该输入只用于 `security-mysql-owner-protection`，不改变其他 suite 的源码选择。派发提交与实际源码提交分别留证，领域、浏览器和清理报告按实际源码核验；省略时沿本次派发提交执行。

`postgres_grouped_outputs` 沿用七表精确读取及原到期与运行预算。复用已纳管的 `spatial_algorithm_source.value_a` 原值样本和正式 Assessment，不新增源表或读取许可。限定单表直接列 `GROUP BY id,value_a`、`id AS bucket`、`value_a AS contact` 及 `count(*) AS n`，按原 id 排序，保留五个分组与计数；不扩展 HAVING、其他聚合或产品语法。

Develop 查询及重复历史、私有 SQL Service 两页 JSON／CSV、Transfer bounded/snapshot 独立任务和物理目标均与独立固定样本核对。初始默认规则保留前3／后4，三个出口分别沿现有 Policy 创建前1／后1默认及全遮盖角色选项，使用同一普通登录用户的现有角色保存选择；不借用发布人身份、不改角色资格。全遮盖后仅撤销这三项方式，等待各 Owner 确认；保留旧选择的 Develop 执行须准备阶段精确拒绝、同一历史无结果，Service 新读和旧游标的 JSON／CSV 须409/`query_protection_choice_invalid`且 no-store，Transfer 原任务启动须409/`transfer_protection_choice_invalid`且不新增执行或改写物理目标。该阶段验证方式撤销，不将它计为角色资格撤销或自然到期。

主动移除后复核三出口恢复默认，本人角色、授权版本与 Baseline 不变。仅归档保护摘要、UUID、计数和拒绝事实，不存 SQL、原值或凭据。两目标须本 Run 独占，先验不存在，再由夹具按原 Writer 建表，正式任务 replace。各退出路径均删两任务和一服务、撤销活动 Policy 并等待同步、删目标且证明不存在、核源摘要未变。保留 Policy 审计至 Infra 销毁。清理失败须保留业务首错并判整轮失败。

### v46：分组当次结果与默认历史分开核对

v45 首败把默认历史当作当次全遮盖结果，未调用结果接口。v46 只修验收消费者与模拟。沿用原 SQL、身份、资源和预算，28 阶段、23 图。

同一 UUID 依次核专业详情／列表的默认历史、`GET /executions/{execution_id}/result` 的所选结果及唯一 no-store、复读历史不变。全遮盖与默认前 1 后 1 各用独立样本。恢复后两者均为初始默认。准备拒绝仅验失败历史无结果。反例含当次返回默认或原值、错 UUID、缺 no-store、历史误用所选值。字段、计数、排序、Service／Transfer 和旧游标拒绝不变。

### v46 分组 Transfer 执行签发前提修正（2026-11-12，用户已确认）

`7faff9ab8` Run43140011471／Job130924454141 第七阶段，任务 #9 启动 403。请求 `78ebe164-1ea5-4071-ac58-df13aaf01ef4` 本人角色自查 200，System 签发 403，未建 Worker 执行。原 PG read/write 范围除已有 `system.execution_authorization.create`、`transfer.task.execute` 和 `develop.data_read.execute`，还需 `develop.data_write.execute`。不得换用独立资格账号。六 Grant 清理成功。

此处及下项补权仅限 `security-mysql-owner-protection` 的当轮 disposable 消费账号。全局 consumerPermissions、准备者、资格用户、其他套件、源 Grant、原值授权与产品规则不变。两次失败均缺领域／浏览器报告，0/23 图。System 夹具 Go 与 `make test-security-online-runner` 核必需权限及不扩散。

### v46 分组 Transfer 主动恢复的任务更新前提（2026-11-12）

`2664dd82881a553f6634afbbb4a2c3389803d9f0` Run43180455765／Job131054875358 在第七阶段清除失效选择时失败。请求 `19d3a3e9-76f7-491a-acf0-bf1b1d7f8e55` 的 System auth/context 为 200，`PUT /api/v1/transfer/task-definitions/9` 返回 403 `permission_denied`。更新另需 `transfer.task.update`，沿上节隔离范围。六 Grant、wrapper 和 Infra 清理单独认定。

### v46/v10 固定范围实际验收（2026-11-13复核）

<a id="分组实测范围"></a>

`45fe76a6f830d0968d73476e66812436659a4fd2`（control `6d30e0f4fdc54a5035d7b3f88e397e6c3244eb68`）Run43217668163／Job131180952821 通过。v46／v10 共 28 阶段、23 图。独立核分组默认／所选／撤销拒绝／主动恢复、六份 CSV 字节、42 项导出边界及三组资格自然到期。六 Grant、wrapper 和 Infra 清理通过。

仅认本业务提交，20 格 runtime、8 格 protocol_only，未来生效仅 T2。v45、DNS、两次 403 与 Graph 聚合超时仍计失败。见[原件、审计命令与未验范围](../../docs/spec/testing/evidence/数据保护与执行血缘历史证据.md#v46v10-分组角色脱敏-hosted-验收2026-11-13-独立复核)。
