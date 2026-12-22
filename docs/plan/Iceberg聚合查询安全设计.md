# Iceberg 全表聚合与条件过滤安全设计

**第一阶段已实现内部解析、身份冻结和委托核验，查询入口仍关闭。** 目标是只允许 Develop 对一张已扫描、已获 read 且经 Security 确认为未纳管的 Iceberg 表做无分组聚合。用户可以一次取多个统计值。现行入口仍按[直接投影](Iceberg直接字段投影设计.md)和[多字段过滤](Iceberg条件过滤安全设计.md#多字段-and-安全设计)执行，聚合仍应拒绝。[委托契约](../spec/Security投影同步与出口执行.md#102-develop-当次原值结果与脱敏历史)已扩展，未增加用户权限。

## 先确定统计对象

下面是拟支持的 DuckDB 语句。Spark 将标识符换成反引号。查询只返回一行，四个结果共享同一批符合条件的记录。

```sql
SELECT COUNT(*) AS "n",
       COUNT("reading") AS "observed",
       MIN("reading") AS "low",
       MAX("reading") AS "high"
FROM "Iceberg_Local_Polaris"."science"."projection_sample"
WHERE "quality" <> 'fair' AND "station" IS NOT NULL
```

按[三列样表](Iceberg来源与字段保护.md#本机-console-双引擎直接投影复验)，A 的读数为 10，C 的读数为 NULL。两行入选后，结果应为 `(2, 1, 10, 10)`。只看结果就能推断某条读数缺失。若只有一条非空读数，最小值和最大值都会直接给出该原值。即使只允许 `COUNT(*)`，改变 WHERE 阈值也能探测隐藏字段。因此沿用[现行 Security 整表限制](../spec/Security投影同步与出口执行.md#102-develop-当次原值结果与脱敏历史)，不为计数、小样本或个人原值例外增加放行条件。

分组查询的键值、组数及隐藏条件另见 [GROUP BY 安全设计](Iceberg分组聚合安全设计.md)。该方案尚未开放。

| 统计项 | 输入依赖 | 结果约束 |
| --- | --- | --- |
| COUNT(*) | 固定表的可见行集和所有过滤组，不借用任意一列 | 统计所有命中行，含读数为 NULL 的行 |
| COUNT(列) | 另须证明该列的原生身份，首期支持 int、bigint、bool、string | 只计非 NULL，0、false 和空字符串均计入。两类计数均为非负、不可空 bigint |
| MIN(列)、MAX(列) | 另须证明同一张表上的 int 或 bigint 源列 | 跳过 NULL，输出保留源数值类型，允许 NULL。暂不定义字符串排序、浮点特殊值、时间和小数语义 |

- 只接受完整单语句。每个统计项都要有带引号的 `AS` 别名，按 SELECT 顺序输出，禁止重名、大小写碰撞和遮蔽源列。列参数必须为带引号的顶层源字段。允许同一列分别取计数、最小值、最大值，也可同时用于过滤。空括号、常量参数、任意表达式、`COUNT(DISTINCT ...)`、`MIN(*)` 和自定义函数均拒绝。
- WHERE 沿用平铺 AND、同字段整数上下界及类型化常量，不允许引用输出别名。拒绝明细列混排、GROUP BY、HAVING、窗口、JOIN、子查询、排序和 OFFSET。首期建议拒绝显式 LIMIT，避免把输入截断与输出限制混淆。工作台默认结果上限只作用于最终一行，不能裁剪输入。非法语法沿用 422 `iceberg_query_unsupported`。
- 无命中时仍产出一行，两类计数为 0，极值为 SQL NULL。全 NULL 的非空输入只有 COUNT(*) 大于 0。没有快照的初始空表也须先证明表身份、完整结构和可读空状态。未能证明、快照过期或读取失败时拒绝，禁止填零。

## 冻结输入，单独证明输出

现有 [IcebergQueryTable](../../develop/backend/internal/models/dev_task.go) 和 [结果校验](../../develop/backend/internal/service/iceberg_query.go) 把每个明细输出绑定到一个原生 ID。若把 COUNT(*) 表示成空选列，会与[旧全列执行](../../develop/backend/internal/service/execution_read_access.go)混淆。若把 MIN 的结果标为原生列，既丢失函数语义，又与非空源列在空集上的可空性冲突。

建议在既有执行绑定和一次性委托中区分明细与聚合，两种形态互斥。聚合形态必须含非空、有序的统计项。聚合标志与统计项不一致、直接选列与统计项并存或操作未知时直接拒绝，不能按明细、全列或无过滤解释。

1. **表和行集。** 冻结租户内的引擎 ID 与版本、Catalog Model 完整路径、同一 DataItem 指纹和边界、表 UUID。沿用表级 ReadSet。即使仅 COUNT(*) 且无 WHERE，也须核实 Meta 深扫后的完整有序字段摘要及当前 read。字段摘要缺失沿用 `iceberg_metadata_incomplete`，不得自动深扫或改用 Catalog 行数。
2. **字段。** 将所有统计参数和过滤组按表 UUID 与原生 ID 核验，记录源名、类型和可空性。同一 ID 可复用同一份身份事实，不合并不同统计项、运算符或过滤条件。示例中 reading 为 ID 2，quality 为 ID 3，station 为 ID 1。去掉 WHERE 后仍须验证 reading，只留下 COUNT(*) 时也不创建虚构 ID。
3. **有序统计项。** 只保存封闭的操作、可选源身份引用和结果名。复用 [Common 聚合语义](../../common/query/plan/validate.go) 的 `count_rows` 和 `count_value` 区分无参行计数和有参列计数。通用计划当前没有 MIN、MAX，本设计仅建议在 Iceberg 受控读取内添加整数极值，不隐式扩大其他引擎能力。输出类型和可空性由操作推导，结果为派生字段，不填写原生 `iceberg.field_id`。原生依赖留在内部执行绑定和回执。
4. **过滤条件。** 一并冻结按首次出现排序的组、组内操作符、字面量类型和精确值。恢复、重放和回读时从原 SQL 重建并逐项比较，交换 MIN 与 MAX、替换 COUNT 参数、改变条件或删掉末组均拒绝。原生 ID 不变的无歧义改名仅在重新准备时按既有规则解析，输出别名不变。旧名复用、交换列名、同名新 ID、类型或可空性漂移、同名表重建均拒绝。委托签发后不再换列。

## 从授权到回读

| 环节 | 建议的核验与拒绝行为 |
| --- | --- |
| Meta 与 Develop 准备 | 先定位 Meta 登记的一张表。沿用 [Security 读取屏障](../../develop/backend/internal/protection/gate.go)，在同一来源表上检查完整依赖。仅 metadata_read、授权范围不覆盖、纳管中、已纳管、待复核、保护事实缺失或服务不可用，均拒绝整句。已知拒绝不得申请存储租约，也不得透露命中数。 |
| System 签发 | 沿用 [Develop 身份与授权核验](../../system/backend/internal/engineaccess/iceberg_read.go)。核对租户、执行主体、功能权限、当前 Grant、引擎版本、表 UUID、指纹与 Meta 摘要。扩展 [SourceSchema](../../common/client/system_iceberg_read.go) 对统计参数和隐藏列的成员核验。完整源结构仅用于证明，不能转成运行时的全列输出。System 核实受信 Develop 的未纳管声明，不另设 Security 规则副本。Manager、Notebook 和浏览器不能提交聚合委托。 |
| System 兑换 | 在[原一次性引用](../../system/backend/internal/service/iceberg_read.go)中绑定统计项、过滤、执行、指定运行时和读取版本。升级时隔离新旧引用用途，旧端点缺少聚合能力、组容量不足、重放或受众不符均拒绝。兑换重验授权，按同次 Polaris 响应对照完整结构和表代际，验证后才向指定运行时交付单表只读短时凭据。Meta 未重扫时可能已向 Polaris 请求租约，不能把凭据交给运行时。 |
| 执行 | 固定 metadata 文件、UUID 和 snapshot，先验证全部输入，再按 Iceberg 快照删除语义过滤并一次聚合。新执行可看到后续追加，已固定的执行不能切到新快照。拒绝过期快照，禁止回落到目录扫描、Meta 行数、历史预览或已截取的行。 |
| 交付 | 在原读取屏障内按当前 Grant、保护事实和字段身份复核。操作中撤权、字段改变或进入纳管时丢弃整批结果，包括仅含 0 或 NULL 的一行。超时、取消、资源上限或只完成部分文件均拒绝交付。不得在日志、诊断或监控摘要保留返回值、过滤字面量、原始行或租约。 |
| 旧结果 | [列表与详情](../../develop/backend/internal/service/execution_read_access.go)沿用当前身份核查，另核执行绑定、结果结构与统计回执的一致性。列表不交付预览，拒绝时历史只保留审计，省略 `metadata.result`，本人当次成功执行的 `/result` 返回 403 `data_protection_required`。不重算、不申请租约，不因普通追加改写旧结果。回读依靠当前 Meta 和 Security，不能承诺在 Meta 尚未同步时实时感知外部变更。 |

### 双引擎与结果证明

- [DuckDB](../../engines/duckdb/internal/duckdb/iceberg.go) 仅从封闭操作生成内置函数和已核对的限定列名，复用参数化 WHERE。不能沿用明细路径的输入分页。[Spark](../../engines/spark-workflow/iceberg_driver.py) 使用列对象过滤后执行一次全局聚合，行计数使用非空常量，列计数使用已解析列。两端不得拉取明细到 Develop 计算。单行输出仍可能扫描全表，沿用执行超时、取消和资源限制。
- 只接受第一个响应，行数恰为 1，`has_more=false`。沿用 `applied_groups` 校验过滤，另由实际编译的统计项按序回报操作、参数 ID 和输出名，行计数明确无参数。逐项比对固定版本、别名、列序、行键、类型和可空性，拒绝额外列、重复键、原生列冒充派生列和缺失证明。不能由请求原样抄出回执。无 WHERE 也必须校验统计回执，明细请求不得接受统计回执。
- 计数校验非负有符号 64 位范围，极值校验源类型范围。按 [Common JSON 边界](../../common/datatype/json_value.go)保留 bigint 的精确十进制文本，禁止浮点往返。COUNT(列) 不得大于同一行 COUNT(*)，同列非空计数为零时极值必须为 NULL，同时返回的非空最小值不得大于最大值。回执不能证明实际扫描完整性，仍要以独立结果对照验证。

## 第一阶段验证边界

- Develop 的两种引号语法、统计顺序、同列复用、隐藏过滤列、缺失深扫和非法形态均有回归。使用真实 Security 投影存储，验证只保护末个过滤字段、统计参数和无条件行计数时，个人原值例外均不能放行。新提交在申请租约前拒绝，旧执行恢复、准备和历史交付均拒绝。
- System 的 PostgreSQL `iceberg-read` 专项用 DuckDB、Spark 两种执行证明验证当前 Grant、同名换表和撤权。隔离 Polaris 专项验证声明聚合能力的测试调用方能兑换密封统计项和条件，未声明能力、组容量不足、跨租户、错受众、撤权和重放均拒绝。该专项中两端实际读取的仍是明细。
- 双引擎聚合编译、统计回执、执行前原 SQL 再比对、运行中复核和 Console 联验尚未完成。下表不能作为聚合实测。

## 建议验收与实施顺序

以 A(10, good)、B(20, fair)、C(NULL, unknown) 为测试输入。下面是设计预期，尚未执行聚合。计数和极值列依次对应示例中的四个统计项。

| WHERE 条件（省略标识符引号） | 行数 | 非空读数 | 最小值 | 最大值 |
| --- | ---: | ---: | ---: | ---: |
| 无 | 3 | 2 | 10 | 20 |
| quality <> 'fair' AND station IS NOT NULL | 2 | 1 | 10 | 10 |
| reading >= 10 AND quality <> 'good' AND reading < 30 | 1 | 1 | 20 | 20 |
| quality = 'unknown' AND reading IS NULL | 1 | 0 | NULL | NULL |
| reading >= 20 AND quality = 'good' | 0 | 0 | NULL | NULL |

1. **先做契约与拒绝测试。** Develop 冻结、恢复、历史回读和 System 签发兑换先覆盖 COUNT(*) 单独请求、参数列与过滤列重合、末个隐藏列漂移或被保护、受保护表无 WHERE 计数、持有效原值例外、旧运行时及跨租户请求。用无过滤计数、只保护筛选列和有效 Grant 下的过期保护事实分别验证，保持外部入口关闭。
2. **再做双引擎实库。** 除上表外，用大于明细页长及默认预览上限的输入、超过安全整数精度的 bigint、跨文件删除、追加、空快照和同名表重建验证。注入遗漏 WHERE、换统计项、错参数、额外明细行及错版本回执。两端都通过后才考虑开放。
3. **最后做 Console 与 Gateway 联验。** 普通用户用同一 DataItem 验证成功、仅元数据、执行中撤权、纳管、原值例外及当次和历史回读。将授权拒绝与合法零值分别断言。涉及公共委托契约和 Hosted 的实施另行确认。
