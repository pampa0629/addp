# Iceberg GROUP BY 安全设计

**已实现单键和复合键分组。** 本文以 [#833](https://github.com/pampa0629/addp/pull/833) 的[无分组聚合](Iceberg聚合查询安全设计.md)为基础设计分组读取。实现以[读取委托规范](../spec/Security投影同步与出口执行.md#102-develop-当次原值结果与脱敏历史)为准。不改变 [Develop 的整表保护规则](../spec/Security投影同步与出口执行.md#102-develop-当次原值结果与脱敏历史)，不向 Manager、Notebook 或导出增加能力。

## 一个分组查询会暴露什么

以下为 DuckDB 设计用例，Spark 将标识符换成反引号。

```sql
SELECT "quality", COUNT(*) AS "n", COUNT("reading") AS "observed",
       MIN("reading") AS "low", MAX("reading") AS "high"
FROM "Iceberg_Local_Polaris"."science"."projection_sample"
WHERE "station" IS NOT NULL AND "quality" <> 'fair'
GROUP BY "quality"
```

[三列样表](Iceberg来源与字段保护.md#本机-console-双引擎直接投影复验)应返回两行，依次是 `(good, 1, 1, 10, 10)` 和 `(unknown, 1, 0, NULL, NULL)`。分组值本身是原值。单行组的极值能还原读数，只看某个组是否消失也能推断未输出的 station。把键替换成脱敏值会合并原本不同的组，在返回前删除小组仍可通过改变 WHERE 做差。因此首期只允许当前已获 read、经 Security 证实整表未纳管的查询，不引入小组豁免、阈值或新的聚合权限。

| 输入角色 | 本例原生 ID | 冻结与校验 | 允许交付 |
| --- | --- | --- | --- |
| 分组键 quality | 3 | 按 GROUP BY 的顺序绑定，和 SELECT 前缀逐项对应 | 原列名、类型、可空性、原生身份和键值 |
| 有参统计 reading | 2 | 每项分别绑定操作、参数身份和别名 | 仅派生值及输出结构，派生列不带原生 ID |
| 行计数 | 无 | 绑定表和完整的分组、过滤范围，仍核全部源结构 | 仅每组行数 |
| WHERE 中的 station 和 quality | 1、3 | 每组保留有序运算符、类型化值和身份，相同字段跨角色复用身份事实 | station 不输出。quality 只因是显式分组键才输出 |

## 首期语法建议

- 单表、非空有序键列表和至少一个统计项。SELECT 先列出所有键，再列出统计项。键为带引号的顶层 int、bigint、bool 或 string 原列，按同一顺序在 GROUP BY 各出现一次。暂不支持键别名、隐藏键、按序号分组、表达式或额外明细列。同一原列可以同时作键、统计参数和过滤列。
- 统计操作、统计别名和 [WHERE 平铺 AND](Iceberg条件过滤安全设计.md#多字段-and-安全设计)沿用现有约束。禁止引用结果别名做筛选或分组。拒绝 DISTINCT、HAVING、窗口、ROLLUP、CUBE、GROUPING SETS、JOIN、ORDER BY、显式 LIMIT 和 OFFSET。需要识别带引号标识符及字符串内的关键字，解析失败沿用 `iceberg_query_unsupported`，不能转交通用 SQL 执行。
- 无 GROUP BY 保留原单行语义。带 GROUP BY 时，过滤后空集返回零行和完整结构。NULL 键参与分组，相同位置的 NULL 视为同一键。组内全部读数为 NULL 时，行数大于零、非空计数为零、两个极值均为 NULL。

## 从 Meta 到交付

1. **Meta 定位，Develop 冻结。** 沿用同租户引擎、Catalog Model 完整路径、DataItem 指纹及边界、表 UUID 和有序源字段摘要。未深扫沿用 `iceberg_metadata_incomplete`。对键、每个统计参数、每个 WHERE 组按[表 UUID 和原生字段 ID](../spec/addp元数据attributes规范.md)定位，同步比对名称、类型、可空性。按身份去重核验时保留三种角色及各自顺序。拒绝重复键、同名换 ID、列名交换、类型或可空性变化、同名换表。仅在重新准备时按既有改名规则重新解析，冻结后不能按新名字悄悄替换输出。
2. **先核准读取。** 在 [Develop 读取屏障](../../develop/backend/internal/protection/gate.go)内核实完整依赖和整表状态。只保护末个键、统计参数、未输出的条件列或无关列都拒绝整句。待复核、事实缺失、过期、服务不可用均拒绝。个人原值例外不放行。已知拒绝不申请存储租约，不返回键、组数或空集提示。
3. **System 绑定完整范围。** 建议在 [Common 委托](../../common/client/system_iceberg_read.go)的 `aggregate` 内增加有序 `keys`，保持 `measures` 和 `filter.groups` 独立。省略键仅表示无分组，显式空列表、null、角色缺失、并存明细选列均拒绝。用原 SQL 重建计划和冻结绑定逐项比较，禁止删键退化为全表计数。沿用[授权核验](../../system/backend/internal/engineaccess/iceberg_read.go)检查租户、用户、执行、引擎版本、有效 read、目标表、受信 Develop 的未纳管证明。三类输入都必须是同份完整 `source_fields` 的成员，不能仅校验可见列。
4. **兑换时防止旧运行时漏分组。** [一次性引用](../../system/backend/internal/service/iceberg_read.go)绑定上述范围、输出上限、指定受众和固定版本。建议为新契约更新引用用途版本，拒绝旧短引用。要求运行时明确声明支持分组以及可执行的键数，不能只凭 `supports_aggregation` 或 `max_filter_groups` 放行。授权、结构、能力和容量在签发与兑换各自可见的环节复核。兑换用同次 Polaris 响应核对 UUID 和完整字段摘要，Meta 未重扫时遇身份漂移不得向运行时交付凭据。旧端点、错受众、降级、重放或越权一律拒绝。
5. **交付前再核。** 取数前、交付前核验当前 Grant、Security 及完整字段身份。撤权、转纳管或身份变化时丢弃整批，包含零行。恢复执行和历史回读也从原 SQL 重建三类依赖，校验冻结绑定、内部回执、结构与结果。拒绝时当次结果返回 403，历史只留审计，省略结果、预览及组数，不重算或申请新租约。普通追加不改旧结果。历史回读依赖当前 Meta 和 Security 事实，不能保证同步感知尚未扫描的外部变化。

## 双引擎如何证明完整分组

[DuckDB](../../engines/duckdb/internal/duckdb/iceberg.go)用核验后的限定列、内置统计操作和参数化条件构造查询。[Spark](../../engines/spark-workflow/iceberg_driver.py)用已绑定的列对象执行过滤、groupBy 和 agg。两者都在同一 metadata 文件和快照上处理 Iceberg 删除，先筛选再对全部匹配行分组。禁止先取明细预览、按文件独立返回局部组，或在 Develop 合并明细。快照过期不得回落到最新版本。

- **确定性。** 按键声明顺序逐项升序，NULL 最后，整数按数值比较，false 在 true 前，字符串按原始 UTF-8 字节比较，不折叠大小写或归一化。bigint 在传输和存储中用精确十进制文本，比较前恢复整数。只开放两端能证明分组相等性和排序一致的类型。
- **完整或拒绝。** 首期建议单个响应，偏移为零，组数上限取任务结果上限和两端页容量的较小值。运行时仅在完成分组后探测多一组，超限直接失败，不回传部分组或总组数。[执行器](../../develop/backend/internal/service/dev_executor.go)已为明细预取一行，分组须使用原任务上限，避免二次加一或事后裁剪。响应仍受现有字节、时间和资源限制，超限、缺文件、取消、`has_more` 或 `truncated` 为真都不得交付。组数上限不能替代对扫描及聚合资源的限制。
- **回执。** 建议增加 `applied_keys`，仅按实际编译顺序记录键的原生 ID。原 `applied_groups` 仅证明 WHERE，`applied_measures` 仅证明统计项。绑定表 UUID、快照、列序和三份回执，空集也须齐全。回执不含键值、过滤常量、样本或凭据。缺项、错序、重复、额外键以及无分组响应携带键回执均拒绝。
- **内容。** [Develop 的聚合结果校验](https://github.com/pampa0629/addp/blob/b071d51003cedc4dd8ca686564ece013921e8093/develop/backend/internal/service/iceberg_aggregate_result.go)区分单行和分组结果。核对每行精确列集、类型、NULL、严格递增的唯一键元组、行数与预览一致。逐组校验计数及极值，若请求了 COUNT(*) 则必须大于零，非空列计数不得超过它。只凭回执无法发现被漏掉的整个组，必须用独立实库预期验证扫描完整性。

## 验收顺序

| 阶段 | 必须覆盖的正反例 |
| --- | --- |
| Develop、Common、System | 先保持入口关闭。双引号与反引号、复合键、同列多角色、字面量含 GROUP BY、重复键、错序、删键、混选、旧端点、跨租户和重放。分别只改变末个键、统计列、隐藏过滤列的 ID 或保护状态；仅 metadata_read、保护未知和有效原值例外均拒绝。 |
| 双引擎实库 | 同键跨文件且跨明细页，含重复 NULL、空串、大小写、非 ASCII、布尔和超出安全浮点精度的整数。验证全 NULL 组和空集、边界组数与多一组、追加、删除、快照过期。注入漏键、漏末个过滤组、额外行、重复元组、非法极值及错误版本。 |
| Console 与 Gateway | 两端实库通过后才开放。普通用户使用同一 DataItem 对照本例与独立预期。复验读取中撤权、交付前纳管、旧结果回读、重提零租约，分别记录结果与清理。 |

以上用例为验收预期。实测范围参见[接入验收清单](Iceberg接入验收清单.md)。
