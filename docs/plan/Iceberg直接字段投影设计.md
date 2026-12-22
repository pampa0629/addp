# Iceberg 直接字段投影设计

## 目标和边界

首期支持同一 Iceberg 表的直接字段读取和安全别名。查询可以选择一个或多个顶层字段，也可以使用 `*`，并可附带 `LIMIT`。字段别名只改变结果列名，不改变字段身份、授权目标或保护规则。

单字段和多字段 AND 已由[条件过滤阶段](Iceberg条件过滤安全设计.md)接入。以下语法继续拒绝

- 计算表达式和函数
- `ORDER BY`、`OFFSET`
- `JOIN`、子查询、CTE 和多表查询
- [聚合](Iceberg聚合查询安全设计.md)（设计待评审）、窗口、集合操作和动态列名

这些语法需要额外的 ReadSet、输出血缘和保护等价性证明，不能沿用单表全列读取路径。

## 统一身份

字段选择在执行冻结时保存以下事实

| 字段 | 来源 | 作用 |
| --- | --- | --- |
| `table_uuid` | Iceberg Catalog 和 Meta | 绑定表代际，拒绝同名重建 |
| `field_id` | Iceberg 原生 schema | 绑定原生字段，允许安全改名 |
| `name` | 执行时 schema | 生成本次读取 SQL 和结果列 |
| `type` | Meta `datatype.FieldInfo` | 校验输出类型和保护算法 |
| `nullable` | Meta `datatype.FieldInfo` | 校验结构一致性 |
| `alias` | 用户查询 | 只作为结果列名，不能参与授权匹配 |

字段选择列表属于 `FederatedQueryBinding.Iceberg` 的执行快照。任务定义不保存运行时凭据或当前字段事实。

## 读取和授权流程

1. Develop 或 Manager 解析查询，只接受直接字段引用、`*` 和别名。
2. Develop 冻结表 UUID、字段 ID、字段名、类型和可空性。Manager 为每个分页请求使用相同的冻结选择。
3. System 在签发 `IcebergReadIntent` 时校验表 UUID、engine version、完整 Catalog path 和字段选择。
4. Meta 返回当前字段事实。表 UUID 或字段 ID 不匹配时拒绝。字段名称变化但字段 ID 一致时，使用当前名称继续读取。
5. Security 按 `table_uuid + field_id` 匹配保护规则。别名不能绕过字段保护，也不能继承其他字段的原值例外。
6. System 向指定 DuckDB 或 Spark Runtime 签发单表、只读、短时引用，并把字段选择绑定在一次性引用内。
7. Runtime 仅返回选择字段。每页复核表 UUID、snapshot、字段 ID、类型、顺序和可空性。

撤权、表重建、字段删除、字段 ID 变化、类型变化或 schema 不一致均拒绝当前页和新执行。已交付内容无法追回，执行记录保留审计状态。

## 公共接口调整

`IcebergQueryTable` 增加冻结字段列表，元素包含 `field_id`、`name`、`alias`、`type` 和 `nullable`。`IcebergReadIntent` 和一次性 `IcebergReadReference` 绑定同一列表。客户端不提交连接信息、对象路径、凭据或任意 SQL。

`IcebergPage.Query.Fields` 必须保留 `datatype.IcebergFieldIdentity`。结果列的显示名称可以是 alias，字段身份仍使用原生 field ID。

字段选择使用统一的 `field_selection` 术语，与 GIS 的 projection 区分。通用格式读取和 Iceberg 读取都应复用同一字段选择模型，不能在 Iceberg 插件中复制一套私有字段选择协议。

## Security 保护规则

- 保护快照按表 UUID 和原生 field ID 计算。
- 直接字段和安全别名属于同一 `direct` 输出来源。
- 别名改变结果列名，不改变保护规则的 component key。
- 字段缺失、同名重建或 field ID 变化返回结构失配，不能回退到按名称匹配。
- 计算表达式仍属于 `derived` 输出，首期拒绝执行。
- 保护结果必须同时更新 `Rows`、`Columns` 和 `Fields`，不能使用源字段补造输出类型。

## 验证矩阵

### 解析和冻结

- 直接选择一个字段
- 直接选择多个字段
- `*`
- 直接字段安全别名
- 重复字段、未知字段、未闭合标识符
- 表路径、表 UUID、engine version 不匹配

### Schema 变化

- 字段改名后使用相同 field ID，允许继续读取当前名称
- 删除字段，拒绝
- 删除后同名重建，field ID 变化，拒绝
- 字段类型、可空性或顺序变化，拒绝
- 表 UUID 变化，拒绝

### 权限和保护

- 精确 read Grant 允许字段选择
- 撤销 Grant 后下一页拒绝
- Security 纳管后拒绝原值交付
- 别名不能绕过字段保护
- 字段原值例外只对相同 table UUID、field ID、用户和修订有效
- Manager 和 Develop 使用同一字段身份事实

### 运行时和输出

- DuckDB 和 Spark 只收到单表短时只读凭据
- Runtime 不能读取未选择列
- 分页固定同一 snapshot 和字段身份
- 空结果仍返回完整字段事实
- 内容拒绝不产生租约或部分结果
- 清理回收一次性引用和临时凭据

## 分阶段实现

1. Develop 解析直接字段并冻结身份，保持现有全列执行边界。见 [#633](https://github.com/pampa0629/addp/pull/633) 和 [#636](https://github.com/pampa0629/addp/pull/636)。
2. System 在签发和兑换时复核冻结字段、Meta 事实与 Security 保护结构。该阶段仅允许有序全列，缺字段、列序变化、改名及别名均不可沿用原引用。当前契约见[读取委托](../spec/addp数据安全与隐私保护实现规范.md#102-develop-当次原值结果与脱敏历史)。
3. 接入 DuckDB 与 Spark 按原生 ID 选择字段、解析安全改名和返回字段身份。两端均在收集结果前选列，Develop 对每一页核对输出列及行键，空结果也须携带身份。Manager 仍使用全列预览。
4. [双引擎投影验收](Iceberg接入验收清单.md#develop-双引擎直接字段投影)已覆盖直接字段、空结果、撤权和字段保护。下一阶段见[条件过滤安全设计](Iceberg条件过滤安全设计.md)，计算表达式另行评估。
