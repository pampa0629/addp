# Iceberg SUM 与 AVG 安全设计

**待确认，未开放。** 建议先支持 int、bigint，待完整绑定精度和小数位后再支持部分 Decimal。两端以同一快照上的精确和与非空计数计算结果。保留[现有聚合和分组规则](../spec/Security投影同步与出口执行.md#102-develop-当次原值结果与脱敏历史)，本设计不改变已运行的代码、权限或历史数据。

## 为什么要单独定义结果

2026-12-22，在本机用仓库锁定的 DuckDB Go 驱动（内核 v1.4.5，单线程内存库）和 PySpark 3.5.0（local[1]、JDK 17）执行相同的常量查询，分别切换测试会话的 ANSI 模式。以下为引擎探针，未连接 Polaris，未经过 ADDP 授权或结果交付。

| 输入与操作 | DuckDB | Spark，ANSI 关闭 | Spark，ANSI 开启 |
| --- | --- | --- | --- |
| bigint 9007199254740993 与一个 NULL，AVG | DOUBLE，9007199254740992 | double，同样少 1 | 同左 |
| bigint 最大值和 1，SUM | HUGEINT，9223372036854775808 | bigint，回绕为 -9223372036854775808 | 执行报错 |
| 上组先逐行精确转 DECIMAL(38,0) 再 SUM | 9223372036854775808 | 同左 | 同左 |
| DECIMAL(10,2) 的 1.01 和 1.02 | SUM 为 DECIMAL(38,2)，AVG 为 DOUBLE | SUM 为 decimal(20,2)，AVG 为 decimal(14,6) | 同左 |
| DECIMAL(38,18) 最大值加最小正单位，SUM | 返回 10²⁰，已超出声明值域 | NULL，非空计数为 2 | 执行报错 |
| 仅一个 DECIMAL(38,18) NULL | SUM 和 AVG 均 NULL，非空计数 0 | 同左 | 同左 |

复现第二、三行的引擎探针见下方。该 SQL 只用于隔离测试，Develop 不接受用户输入的 CAST 或 VALUES。

```sql
SELECT SUM(v), SUM(CAST(v AS DECIMAL(38,0))), COUNT(v)
FROM (VALUES (CAST(9223372036854775807 AS BIGINT)), (CAST(1 AS BIGINT))) t(v)
```

Spark 3.5.0 的 [Sum](https://github.com/apache/spark/blob/v3.5.0/sql/catalyst/src/main/scala/org/apache/spark/sql/catalyst/expressions/aggregate/Sum.scala) 与 [Average](https://github.com/apache/spark/blob/v3.5.0/sql/catalyst/src/main/scala/org/apache/spark/sql/catalyst/expressions/aggregate/Average.scala) 分别推导累加和输出类型。[DuckDB 定点数除法](https://duckdb.org/docs/1.4/sql/data_types/numeric)会引入浮点近似。因此不能直接透传原生 AVG，也不能先让 bigint 求和溢出再转换。

## 推荐对外语义

只增加 `SUM("列") AS "别名"` 和 `AVG("列") AS "别名"`。Spark 用反引号。允许与现有计数、极值、平铺 AND 及[单键和复合键](Iceberg分组聚合安全设计.md)组合。保留当前键和 WHERE 的类型集合，拒绝浮点、字符串转数值、DISTINCT、表达式、窗口、HAVING、显式 LIMIT 和列名遮蔽。Decimal 阶段仅扩大 SUM、AVG 参数及同列 COUNT 的范围，其他操作分别按原契约判断。

| 输入 | SUM 输出 | AVG 输出 | 开放条件 |
| --- | --- | --- | --- |
| int、bigint | decimal(38,0) | decimal(38,18) | 两端同时通过精确整数累加和交付验证 |
| decimal(p,s) | decimal(38,s) | decimal(38,18) | 第二阶段，1 ≤ p ≤ 19 且 0 ≤ s ≤ min(p,18)，所有参与方均能核验 p、s |
| 其余 | 拒绝整句 | 拒绝整句 | 不降精度，不转为 double |

两个结果都可空，均为派生列，不带原生字段 ID。按[平台分析计划](../spec/providers/分析计划与编译.md)的舍入规则，AVG 保留 18 位小数，最近值，中点远离零。现有 [sum_decimal](../../common/query/plan/validate.go) 固定使用 decimal(38,18)，只能容纳 20 位整数。Iceberg SUM 建议保留源小数位以容纳大整数，不修改通用计划的语义。

- 忽略 NULL，AVG 的分母是 COUNT(参数列)。全 NULL 的已有组返回两个 NULL，行计数仍为正。无分组空集返回一行，两个 NULL。分组空集返回零行和完整列描述。非空相消为零时返回数值零。
- 本设计的 decimal 结果通过 [Common 精确数值边界](../../common/datatype/json_value.go)传输为十进制文本。小数位为 0 时不带小数点，否则补齐约定小数位。零无负号。聚合专用校验拒绝指数、浮点 JSON、空串、非规范前导零、越界和位数不符。页面、历史和导出前不得经 JS Number 往返，本期不新增导出能力。

## 如何避免算错后仍成功

1. **先证明上界。** 设每个源值为整数系数除以 10ˢ。整数输入取 s=0。上述集合的系数绝对值均小于 10¹⁹。若全表有效行数不超过 2⁶³−1，则任何分区、合并顺序及任一组的系数绝对值之和小于 10³⁸。执行前须能用固定快照的可信上界证明这一条件，例如对同快照全部存活数据文件的 record_count 作检查加法，忽略删除只会高估。快照行数摘要仅在能证明是完整上界时使用。元数据缺失、无法证明、超限或读到不同版本均拒绝，不能把预览行数或 2000 组上限当成输入上界。不得为此向 Develop 传清单或另发更宽凭据。
2. **引擎原生聚合。** [DuckDB](../../engines/duckdb/internal/duckdb/iceberg.go) 和 [Spark](../../engines/spark-workflow/iceberg_driver.py) 在指定快照应用删除及过滤后，先无损扩大参数至 decimal(38,s)，再按组计算精确和及非空数。同一列多个统计可共享累加器，输出顺序和别名仍独立。Spark 专用执行会话启用 ANSI 并核实，禁止影响其他作业。两端检查实际返回类型、范围和计数，非空数大于零而和为 NULL、计数越界、丢失组或溢出时整批拒绝。即使引擎报告执行成功，仍检查 n=0 与和为 NULL 等价，且非空时绝对系数不超过 n 乘以该源类型的最大绝对系数。禁止用 TRY、补零、裁剪或跳过错误组恢复。
3. **在受信运行时完成 AVG。** 设精确和的有符号系数为 S，非空数为 n。n=0 直接返回 NULL。用任意精度整数将 `abs(S) × 10^(18−s)` 除以 n 得商 q 和余数 r。若 `2r ≥ n` 则 q 加一，最后恢复符号并检查 `q < 10^38`。整个过程只舍入一次。Go 用 big.Int，Python 用 int，从定点系数取值，不使用默认 Decimal 上下文做中间乘除。只返回用户选择的结果。未选的和、计数、余数或明细不离开运行时，不写入回执和日志。
4. **独立核验。** [Develop](../../develop/backend/internal/service/iceberg_aggregate_result.go) 对当次和历史走同一套值域、NULL、列序、行数、键序、上限及回执检查。若同列同时选择 SUM、COUNT(列)、AVG，则按上式精确复算。只有 AVG 时不能单凭回执证明算术正确，须用独立预期对照实库结果。任意组失败都不返回部分结果。

## 身份、委托与保护

- **Meta 先提供事实。** [Iceberg REST 解析](../../common/engine/plugins/icebergrest/facts.go)保留 NativeType，但[冻结结构](../../common/datatype/iceberg_read.go)尚未绑定 p、s。[Iceberg 规范](https://iceberg.apache.org/spec/)允许最高 38 位。19 位是上述累加上界下的建议准入范围。Decimal 阶段须从同一 schema 解析精准的 p、s，纳入 Meta 有序摘要、Security 结构核验、System 签发和兑换、运行时物理 schema 及历史绑定。识别缺失与合法 s=0 必须可区分。涉及 Decimal 的旧绑定缺精度时不得猜测、自动补证或用新结构解释旧结果。精度扩大也要重新扫描和核实，原保护身份变化仍须管理员复核。
- **角色不合并。** Develop 从原 SQL 冻结每个统计项、所有分组键和隐藏过滤字段，逐项匹配同一表 UUID、原生 ID、名称、类型、可空性与完整 source_fields。表重建、删后同名、交换、错列、摘要过期或事实不明均拒绝。复用同列不省略任何角色。首期新操作只准入不含 Decimal 的完整源结构，既有查询不受此项新增限制。
- **System 只委托已授权操作。** 沿用当前 DataItem 的 read、租户、执行、引擎版本、指定受众、一次性短引用及固定 metadata 和快照。扩展 [Common 有序统计契约](../../common/client/iceberg_aggregate.go)，绑定操作、参数身份、别名和数值规则版本，输出类型从参数推导。新增精确计算能力核验，禁止仅凭 supports_aggregation 兑换。旧运行时、旧用途引用或缺失能力不得承接新操作。运行时按真实编译顺序回报 applied_keys、applied_groups、applied_measures 与规则版本，不回显值。保留已有 COUNT、MIN、MAX 的交付边界。
- **Security 仍按整表判定。** 差分查询和单成员组可还原原值。Develop 只在已证实整表未纳管时读取，任一列受保护即拒绝整句，含隐藏过滤列和未引用列。个人原值例外不能放行。执行前已拒绝时新增租约为零。交付前、恢复和历史回读重新核验当前 Grant、表身份和保护事实。失权或纳管后只保留成功审计，历史详情省略结果，当次结果接口返回 403。不得把数值错误作为探测受保护数据的通道。

## 开放前验收

| 层级 | 必须证明 |
| --- | --- |
| 解析和授权 | 两方言、重复参数不同操作、组键与隐藏列复用。逐个替换原生 ID、p、s、规则版本、键和条件回执，模拟旧端点、撤权及个人例外，均拒绝错配 |
| 精度 | 以[独立有理数对照](../../common/query/sqlcompile/conformance/arithmetic.go)覆盖正负半单位、循环小数、2⁵³±1、int64 两端、相消、超上界、全 NULL、空集、非空却返回 NULL、负零、超长文本。禁止误差容忍比较 |
| 双引擎实库 | 验证固定快照、追加和删除、跨文件同组、不同分区合并顺序及超限拒绝。无分组、单键、复合键与 WHERE 组合均逐列比对精确文本和原生键身份。两端均通过后再开放对应类型 |
| Console 与 Gateway | 同一 DataItem 获权后当次与历史一致。撤权、纳管、未重扫和快照过期后拒绝交付。原值、隐藏统计和内部回执均不外露 |

建议先做整数实库原型，验证两端能在现有单表凭据下取得同一固定快照的行数上界。任一端做不到就保持入口关闭。

本轮另用整数商余算法与 100 位十进制参考值对照，令 s 取 0、1、2、9、17、18，n 取 1、2、3、6、10、2¹⁹、2⁶³−1。令 M=10¹⁹−1，S 取 0、±1、±3、±M、±nM，含重复边界的 378 例均一致。这只验证舍入公式。以上授权、真实 Iceberg 文件、跨分区和 Hosted 仍待实现验证。
