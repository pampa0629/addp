# ADDP 数据项体系图

本文从概念层说明数据项在 ADDP 中的位置，以及 engine、node、data item、data type、format 和各模块之间的职责边界。具体接口、字段结构和实现约束由 `docs/spec/` 下的规范定义。

## 核心结论

ADDP 的资源到平台语义的主链条是：

```text
engine -> node -> data item
```

- `engine` 负责连接和访问外部数据系统。
- `node` 负责表达引擎内的资源树组织。
- `data item` 是平台真正管理、预览、检索、授权、传输和治理的数据对象。
- Redis 以连接指定数据库的键值数据集作为 data item；其中的 key/value 是内容成员，不逐键登记元数据。

`data item` 是资源世界和语义世界的衔接点。对象存储里的对象、文件系统里的文件、数据库里的表、文档数据库里的集合、图数据库里的 graph，只有在被识别成 data item 后，才进入 ADDP 的统一数据管理语义。

一句话概括：

**engine 管连接，node 管资源树，data item 管平台语义；内容布局管资源如何成为 item，数据类型管用户如何理解 item，文件格式管编码，横切能力管跨类型附加能力。**

## 总览

```mermaid
graph LR
    Engine[Engine 引擎] --> Node[Node 资源节点]
    Node --> Item[Data Item 数据项 / Meta Item]

    Item --> Identity[身份字段]
    Item --> Layout[内容布局]
    Item --> DataType[数据类型]
    Item --> Format[文件格式]
    Item --> Attributes[Attributes]

    Layout --> Single[single]
    Layout --> Multi[multi]
    Layout --> Whole[whole]

    Attributes --> Storage[storage]
    Attributes --> ItemAttrs[item]
    Attributes --> TypeInfo[type_info]
    Attributes --> FormatInfo[format_info]
    Attributes --> AccessIndex[access_index]
    Attributes --> Capabilities[capabilities]

    Capabilities --> Spatial[spatial]
    Capabilities --> Temporal[temporal]
    Capabilities --> Statistics[statistics]
    Capabilities --> Extraction[extraction]
```

## engine / node / data item

### engine

`engine` 表示数据接入和访问能力，例如 PostgreSQL、MySQL、MongoDB、Neo4j、MinIO、S3、NFS、本地文件系统。

engine 只回答：

- 如何连接。
- 如何枚举资源。
- 如何读取内容。
- 能提供哪些存储侧元信息。

engine 不直接决定 data item 的最终数据类型，也不直接决定一个目录、prefix 或文件组是否构成 item。

### node

`node` 表示 engine 内的资源树节点，例如：

- 数据库 schema。
- bucket。
- prefix。
- 目录。
- catalog 分组节点。

node 的职责是组织资源树，服务浏览、扫描和定位。node 不是 data item，除非某个探测器或引擎原生边界明确说明“这个范围整体构成一个 data item”。

### data item

`data item` 是 ADDP 的核心数据对象，对应落库实体 `meta_item`。平台围绕 data item 做：

- 元数据扫描。
- 目录展示。
- 内容读取和预览。
- 检索。
- 授权。
- 传输。
- 血缘和资产治理。

血缘以 `data item` 为主要主体，关系事实由 Meta 维护。已发布的数据服务不是 data item，而是独立的 `published service` 主体；服务依赖以 `data item --serve--> published service` 表达。字段默认只是 data item 的 schema 内容，不单独登记为数据项，字段级血缘通过带 schema snapshot 的 `field ref` 逐步扩展。

data item 的身份由 `meta_item` 表字段承载，例如 `id`、`tenant_id`、`engine_id`、`node_id`、`item_type`、`name`、`full_name`、`fingerprint`。这些身份字段不应重复写入 attributes。

`item_type` 是 data item 在所属引擎 catalog / 路径模型中的稳定叶子术语，不是内容语义类型。例如 MinIO / S3 的叶子是 `object`，NFS / 本地文件系统的叶子是 `file`，MongoDB 的叶子是 `collection`，Neo4j 的叶子是 `graph`。同一个 CSV 在对象存储中应是 `item_type=object`，在文件系统中应是 `item_type=file`；它们的表格语义由 `attributes.item.data_type=table` 表达。

对于图数据库，`item_type=graph` 表示一个图整体。Neo4j label、relationship type 和连接模式是这个 graph item 的结构视角，不参与 data item 身份划分。

一个 data item 内部可以包含子对象，例如 SQLite 的内部 table、Excel 的 sheet、GeoPackage 的 layer、压缩包中的文件。当前概念上这些子对象默认写入 attributes；只有当需要独立授权、检索、血缘、传输或生命周期管理时，才讨论是否升格为独立 data item。

### 资源树、定位与检索消费边界

资源树是 `engine -> node -> data item` 的展示和操作视图，不是新的身份层。目录、bucket、prefix、schema 等组织结构主要对应 `node`；表、collection、object、file、graph 等可管理对象对应 `data item`。

浏览、展开、刷新和按名称定位资源时，资源树以 `node` 和 `data item` 的既有身份为基础。资源树内搜索只是浏览辅助能力，用于帮助用户在树中找到节点或数据项；它不承担文档正文、字段内容或向量语义检索。

检索、预览、授权、传输和资产治理等平台能力以 `data item` 为核心对象。检索结果如果需要回到资源树展示，应通过标准 ResourceLocator 定位到对应的 `node` 或 `data item`；消费方不应根据 engine type、bucket、path、name 等字段自行拼接定位身份。

## 内容布局

内容布局回答：**引擎中的文件、目录、表、prefix 等资源如何组织成一个 data item。**

| 内容布局 | 含义 | 示例 |
|---|---|---|
| `single` | 一个引擎资源对应一个 data item | 数据库 table、Iceberg REST Catalog 原生表、对象存储 object、文件系统 file |
| `multi` | 多个明确相关 ref 共同组成一个 data item | Shapefile 多对象 / 多文件、主 ref 加同级索引 ref |
| `whole` | 整个目录、prefix、schema 或扫描范围构成一个 data item | 普通 Parquet 分区表目录、OSGB Scene 场景目录、完整数据集 prefix |

`single` 不等于单文件。数据库表也是 `single`。SQLite、ZIP、RAR 等虽然内部包含子对象，但外层 data item 通常仍是 `single`。

`multi` 只认领明确匹配的相关 ref，不独占整个目录或 prefix。Shapefile 是典型 `multi`。

`whole` 表示整段范围构成一个 data item，不将组成文件和子目录逐个登记为独立数据项。只有规范明确声明的格式或引擎原生边界才应使用 `whole`；普通目录或 schema 不能因用户一次选中就变成 whole item。

### 数据项与授权边界

2026-10-13 已确认的源数据授权目标统一为 DataItem，实施契约见[授权上下文规范 5.5.7](../spec/addp授权上下文规范.md#557-dataitem-授权的统一目标契约)。`scope` 在这里指 whole item 的组成范围，不是新增的 `data_type` 或第四种布局。倾斜摄影场景与栅格镶嵌可以有不同数据类型和格式，却同样采用 `layout=whole`。

- `single`：数据库表作为一个数据项授权，增加行不产生新的授权对象。
- `multi`：Shapefile 的主文件和相关组成文件作为一个数据项授权，不要求用户分别给 `.shp`、`.shx`、`.dbf` 发放 Grant。
- `whole`：OSGB 场景或镶嵌数据集按稳定数据项及既定组成范围授权。合法新增 OSGB、TIFF 等成员是内容变化，不要求 System 同步文件清单或逐文件重新授权。Meta 负责识别范围与组成规则，读取端依照该边界约束本次真实读取；不以字符串路径前缀放行任意文件、外部引用或越界链接。

普通 node 下新增独立数据项不继承兄弟数据项的 Grant。whole 的根范围、所属 Engine 或合法组成范围发生实质改变，也不能借稳定名称扩大已有授权。上述规则是已确认、待贯通的授权目标，不表示目前所有引擎和访问模块已实现。

## 数据类型、文件格式和横切能力

数据类型和文件格式是 data item 的两个不同维度：

- `data type` 回答“用户和平台如何理解这个 item”。
- `format` 回答“这个资源或 item 使用什么格式编码”。

数据类型比文件格式更高层。一个数据类型可以对应多个文件格式，例如 `table` 可以来自 CSV、TSV、Parquet、Shapefile、数据库表、JSON FeatureCollection。一个文件格式也可能需要根据内容结构落到不同数据类型，例如 JSON 可以是 table、document 或 container。

空间、时间、统计、提取、语义、分区、索引等不应变成基础数据类型，也不应塞进某个具体格式信息里；它们是横切能力。

数据类型和文件格式的完整概念见 [ADDP 数据类型和格式体系图](addp数据类型和格式体系图.md)。

## 模块职责边界

数据项体系跨越 Meta、Manager、Transfer、格式能力、内容 I/O 抽象和引擎能力。为了避免重复推断和事实源分裂，模块职责按以下顺序分层：

```text
engine capability
  -> Meta detector 确定 data item
  -> Meta normalizer 写 attributes
  -> 内容 I/O 抽象提供读取边界
  -> 格式和数据类型能力提供解析边界
  -> Manager / Transfer / Asset / Search 消费
```

| 模块 / 层级 | 负责 | 不负责 |
|---|---|---|
| engine | 连接、catalog、元数据、内容读写、批次读写等 engine capability | 判断最终 `data_type`、归并 multi / whole item、写最终 attributes |
| `meta` | 资源树扫描、detector 调度、data item 识别、claims / exclusive 合并、attributes normalizer、落库 | Manager 面向前端的 DTO、Transfer 执行计划、format plugin 内部解析细节 |
| `system` 引擎访问控制 | 以 Meta 确定的 DataItem 为目标，维护唯一源数据授权、批准要求和撤销事实 | 复制 Meta 目录、重新探测布局、逐个管理 whole 的叶子文件 Grant |
| `catalog` | 关联 DataItem，维护企业编目、责任与业务批准依据 | 再造数据项身份、持有第二份源数据 ACL、成为直接批准的必备模块 |
| 内容 I/O 抽象 | 提供统一的 ref、reader、writer、range reader、stat 等内容访问边界 | 连接凭据管理、格式解析、multi item 组织规则、面向前端的 DTO |
| 格式能力 | 提供格式身份、格式探测、类型信息、内容读取和写出能力 | 构造 engine reader、决定最终 item 边界、直接写 `meta_item.attributes`、定义展示策略 |
| `manager` | 消费已入库 data item 和标准 attributes，组装管理端内容结果 | 重新判断 layout、重新猜 format、重新枚举 sibling related refs |
| `transfer` | 基于 data item、engine capability、内容 I/O 抽象和 format 能力规划读写 | 重复推断字段类型、重复识别 related refs、绕过统一能力硬编码格式 |
| `asset` / `search` | 消费标准 attributes 做资产治理、索引和检索 | 自行识别 data item 或重写格式解析规则 |
| frontend | 基于后端 DTO 展示内容和交互 | 决定 data item 边界、直接访问 engine、复刻后端格式解析规则 |

血缘职责单独遵循以下边界：

| 模块 / 层级 | 负责 | 不负责 |
|---|---|---|
| `meta` | 接收 owner 的执行 / 发布事实，解析 locator 和 fingerprint，保存关系证据、当前投影并提供查询 API | 反向猜测未被 ADDP 观察到的外部数据流转，或替 owner 生成执行事实 |
| `transfer` / `develop` / `manager` / `graph` | 对真实读写并形成持久结果的执行写入 `lineage_facts` | 直接维护 Meta 血缘表或复制关系查询逻辑 |
| `service` | 为每个发布版本提供 source dependency 快照和发布事实 | 把 `dependency_hash` 当作具体血缘边，或把服务伪装成 data item |
| `common-frontend/graph` | 提供可嵌入的 `LineageViewer` 和标准化 DTO | 决定权限、业务路由或节点点击后的宿主行为 |

## 事实源归属

| 事实 | 事实源 |
|---|---|
| 术语定义 | [ADDP 术语表](addp术语表.md) |
| data item 边界、primary content / ref、related refs、whole scope、claims / exclusive | [ADDP 数据项探测器规范](../spec/addp数据项探测器规范.md) |
| attributes 分区和字段归属 | [ADDP 元数据 attributes 规范](../spec/addp元数据attributes规范.md) |
| 数据类型、文件格式和格式能力接口 | [ADDP 数据类型与格式能力规范](../spec/addp数据类型与格式能力规范.md) |
| 内容定位和 I/O 抽象 | [ADDP 内容 I/O 抽象规范](../spec/addp内容IO抽象规范.md) |
| 内置数据类型与文件格式落地规则 | [ADDP 内置数据类型与文件格式规范](../spec/addp内置数据类型与文件格式规范.md) |
| 新增数据类型或文件格式步骤 | [ADDP 数据类型与文件格式扩展指南](../spec/addp数据类型与文件格式扩展指南.md) |

## 调用边界

### Meta 扫描

```text
engine catalog / facts / content read
  -> Meta detector
  -> 格式能力提供候选事实
  -> Meta normalizer
  -> meta_item + attributes
```

Meta 可以调用格式能力，但最终 item 边界和 attributes 核心字段由 Meta 裁决。

### Manager 内容读取

```text
meta item + attributes
  -> Manager 根据 engine capability 构造 contentio.Reader
  -> 格式能力 / 类型信息能力 / 内容读取能力
  -> Manager 组装管理端 DTO
```

Manager 不重新识别 item。multi 读取使用 `attributes.item.refs`；whole 读取使用已入库 whole scope。

### Transfer

Transfer 消费源 data item、Engine capability 和内容／格式能力事实，并结合目标 endpoint 生成执行计划，职责见[任务配置模型](../../transfer/docs/design.md#三任务配置模型)。table 读写、raw copy 与动态记录导出分别沿[table 主路径](../../transfer/docs/design.md#四table-transfer-主路径)、[字节流主路径](../../transfer/docs/design.md#六raw-copy-主路径)和[动态记录导出契约](../../transfer/docs/transfer-基本概念及配置说明.md#32-动态记录原始导出)，不由一条通用 pipeline 示意替代各形态的 Provider 边界。

Transfer 可以根据目标能力选择编码格式，但不能绕过标准字段、类型信息和横切能力事实源。实际支持组合与验收范围分别见[支持矩阵](../../transfer/docs/transfer-任务语义与同步模式.md#三当前支持矩阵)、[模块验证](../../transfer/README.md#启动与验证)。

## 设计约束

1. 同一事实只在一个模块裁决，并写入一个规范位置。
2. `manager`、`transfer`、`asset`、`search` 只消费已入库 data item，不复刻 Meta detector。
3. `common/format` 可以声明 layout 能力，但不直接决定最终 `layout` 和 claims。
4. `common/contentio` 不进入格式语义，也不承载面向前端的 DTO。
5. 格式能力不反向访问 engine，也不构造 engine reader。
6. 私有格式字段必须进入命名空间，不能覆盖平台标准字段。
