# ADDP 数据项体系图

本文说明 `engine → node → data item` 的概念边界。字段、接口和实现以 `docs/spec/` 正式规范为准。

## 核心结论

- **engine** 负责连接、枚举、读取和存储侧事实。
- **node** 负责引擎内资源树组织。
- **data item** 是平台进行扫描、检索、预览、授权、传输和治理的核心对象，对应 `meta_item`。
- **layout** 说明资源如何组成 item，**data type** 说明如何理解 item，**format** 说明编码，空间/时间/统计/提取等是横切能力。

只有被识别为 data item 的表、object、file、collection 或 graph 才进入统一语义。Redis 以连接指定数据库的键值数据集作为 item，不逐键登记元数据。

## engine / node / data item

| 概念 | 负责 | 不负责 |
| --- | --- | --- |
| engine | 连接、catalog、内容读取、批次读写和存储事实 | 决定最终 data type 或 multi/whole 边界 |
| node | schema、bucket、prefix、目录等资源树组织、浏览和定位 | 默认成为 data item |
| data item | 元数据、授权、预览、检索、传输、血缘和资产治理 | 复制引擎凭据或完整权限表 |

`meta_item` 的 `id`、`tenant_id`、`engine_id`、`node_id`、`item_type`、`name`、`full_name`、`fingerprint` 构成身份。`item_type` 是引擎 catalog 的叶子术语，例如 object、file、collection、graph，不等同 `attributes.item.data_type`。CSV 在对象存储中是 `item_type=object`，在文件系统中是 `item_type=file`，表格语义另由 data type 表达。

图数据库以一个 graph 为 item，label、relationship type 和连接模式属于结构视角。SQLite table、Excel sheet、GeoPackage layer、压缩包成员等默认是 attributes 子对象，只有需要独立授权、检索、血缘、传输或生命周期时才讨论升格。

资源树只是 `engine → node → data item` 的展示视图。浏览搜索不能承担正文、字段或向量语义检索，消费方通过标准 ResourceLocator 定位，禁止按 engine type、bucket、path、name 自行拼接身份。

## 内容布局

| 布局 | 规则 | 示例 |
| --- | --- | --- |
| `single` | 一个引擎资源对应一个 item | table、object、file、Iceberg 原生表 |
| `multi` | 明确相关 ref 共同组成一个 item | Shapefile 主文件及 sidecar |
| `whole` | 目录、prefix、schema 或声明范围整体构成 item | 分区目录、OSGB 场景、镶嵌数据集 |

`single` 不等于单文件。`multi` 只认领规范声明的 related ref，不独占整个目录。`whole` 只适用于明确的格式或引擎边界，不能因用户一次选择把普通目录变成 whole item。

### 数据项与授权边界

统一授权目标是 DataItem，见[授权上下文规范 5.5.7](../spec/addp授权上下文规范.md#557-dataitem-授权的统一目标契约)。`scope` 表示 whole 的合法组成范围，不是新 data type 或第四种布局。

- `single` 以一个表/object/file 授权，内容增加不产生新授权对象。
- `multi` 以整个明确组成授权，不逐个给 `.shp/.shx/.dbf` 发 Grant。
- `whole` 以稳定 item 和合法组成范围授权。Meta 负责识别范围，读取端按该范围读取，禁止用路径前缀放行任意外部文件或越界链接。

普通 node 新增的独立 item 不继承兄弟 Grant。whole 根范围、Engine 或组成规则发生实质变化时不得借名称扩大已有授权。该目标契约已确认，但并非所有引擎已贯通。

## 数据类型、文件格式和横切能力

`data_type` 高于 `format`。同一 table 可以来自 CSV、Parquet、Shapefile 或数据库表，JSON 也可能落到 table、document 或 container。空间、时间、统计、提取、索引和语义能力保持独立，不塞入基础类型或具体格式。完整定义见 [ADDP 数据类型和格式体系图](addp数据类型和格式体系图.md)。

## 模块职责边界

```text
engine capability → Meta detector/normalizer → content I/O → format/type capability → Manager/Transfer/Asset/Search
```

| 层 | 负责 | 不负责 |
| --- | --- | --- |
| engine | 连接、catalog、读取和存储事实 | item 边界、layout、最终 attributes |
| Meta | 扫描、detector、claims/exclusive、attributes、落库 | 前端 DTO、执行计划和格式内部解析 |
| System | 以 DataItem 为目标维护源授权和撤销事实 | 复制目录、逐叶子管理 whole Grant |
| Catalog | 编目、责任和业务批准依据 | 再造身份或第二份 ACL |
| content I/O | ref、reader、writer、range/stat 边界 | 凭据、格式语义和 DTO |
| format/type | 格式探测、类型信息、读写能力 | 构造 Engine reader、裁决 item 边界、写 Meta 表 |
| Manager | 消费已入库 item 和 attributes，组装 DTO | 重猜 layout、format 或 sibling |
| Transfer | 基于 item、Engine capability、格式事实生成计划 | 重复识别 related refs 或硬编码格式 |
| Asset/Search | 消费标准 attributes | 自行识别 item 或解析格式 |
| frontend | 展示后端 DTO | 直接访问 Engine 或复制解析规则 |

血缘另有边界：Meta 保存 owner 提交的 locator/fingerprint 和关系事实；Transfer、Develop、Manager、Graph 为真实读写结果写入 lineage facts；Service 保存发布版本的 source dependency 快照；前端只提供标准 LineageViewer，不决定权限和业务路由。

## 事实源归属

| 事实 | 权威来源 |
| --- | --- |
| 术语 | [ADDP 术语表](addp术语表.md) |
| item 边界、refs、whole scope | [数据项探测器规范](../spec/addp数据项探测器规范.md) |
| attributes 分区 | [元数据 attributes 规范](../spec/addp元数据attributes规范.md) |
| 类型、格式和能力接口 | [数据类型与格式能力规范](../spec/addp数据类型与格式能力规范.md) |
| 内容定位与 I/O | [内容 I/O 抽象规范](../spec/addp内容IO抽象规范.md) |
| 内置类型与格式 | [内置数据类型与文件格式规范](../spec/addp内置数据类型与文件格式规范.md) |

## 调用边界

Meta 由 Engine catalog/facts/content 读取驱动 detector、格式能力和 normalizer，最终裁决 item 和 attributes。Manager 只读取既有 item，multi 使用 `attributes.item.refs`，whole 使用已入库 scope。Transfer 依据 item、Engine capability 和格式事实生成 table、raw-copy 或动态记录计划，分别沿[table 主路径](../../transfer/docs/design.md#四table-transfer-主路径)、[字节流主路径](../../transfer/docs/design.md#六raw-copy-主路径)和[动态记录导出契约](../../transfer/docs/transfer-基本概念及配置说明.md#32-动态记录原始导出)。支持矩阵和验收见[Transfer 支持矩阵](../../transfer/docs/transfer-任务语义与同步模式.md#三当前支持矩阵)与[模块验证](../../transfer/README.md#启动与验证)。

## 设计约束

1. 同一事实只由一个模块裁决并写入一个规范位置。
2. Manager、Transfer、Asset、Search 只消费 Meta item，不复刻 detector。
3. `common/format` 可声明 layout 能力，不能直接决定最终 layout 或 claims。
4. `common/contentio` 不承载格式语义、凭据和前端 DTO。
5. 格式能力不反向访问 Engine，也不构造 Engine reader。
6. 私有格式字段进入命名空间，不能覆盖平台标准字段。
