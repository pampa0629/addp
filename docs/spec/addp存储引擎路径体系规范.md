# 存储引擎路径体系规范

本文定义 ADDP 中所有已支持存储引擎的路径体系，
作为元数据扫描、资源定位、数据预览等模块的设计规范。

当前已支持的存储引擎（按插件类型分类）：

| 引擎类型标识 | 显示名称 | 主要 Provider |
|------------|---------|---------|
| `postgresql` | PostgreSQL | EngineCatalogProvider + EngineCatalogFactsProvider + SQLQueryRuntimeProvider |
| `oracle` | Oracle Database | EngineCatalogProvider + EngineCatalogFactsProvider + SQLQueryRuntimeProvider + TableReadSessionProvider |
| `mysql` | MySQL | EngineCatalogProvider + EngineCatalogFactsProvider + SQLQueryRuntimeProvider + AnalyticalCompilerProvider + AnalyticalSQLExecutionValidator |
| `oceanbase` | OceanBase（MySQL 模式） | EngineCatalogProvider + EngineCatalogFactsProvider + SQLQueryRuntimeProvider + BoundedWatermarkReadProvider + TableUpsertProvider |
| `opengauss` | openGauss（PG 兼容模式） | EngineCatalogProvider + EngineCatalogFactsProvider + SQLQueryRuntimeProvider + TableReadSessionProvider + BoundedWatermarkReadProvider + TableUpsertProvider |
| `tidb` | TiDB | EngineCatalogProvider + EngineCatalogFactsProvider + SQLQueryRuntimeProvider + AnalyticalCompilerProvider + AnalyticalSQLExecutionValidator + BoundedWatermarkReadProvider + TableUpsertProvider |
| `doris` | Apache Doris | EngineCatalogProvider + EngineCatalogFactsProvider + SQLQueryRuntimeProvider |
| `clickhouse` | ClickHouse | EngineCatalogProvider + EngineCatalogFactsProvider + SQLQueryRuntimeProvider |
| `mongodb` | MongoDB | EngineCatalogProvider + EngineCatalogFactsProvider + QueryRuntimeProvider |
| `neo4j` | Neo4j | EngineCatalogProvider + QueryRuntimeProvider + GraphQueryProvider |
| `minio` | MinIO | EngineCatalogProvider + ContentReadableProvider |
| `s3` | Amazon S3 | EngineCatalogProvider + ContentReadableProvider |
| `rustfs` | RustFS | EngineCatalogProvider + EngineCatalogFactsProvider + ContentReadableProvider + RangeReadableProvider + ContentWritableProvider + ResourceDeleteProvider |
| `nfs` | NFS 文件系统 | EngineCatalogProvider + ContentReadableProvider |

---

Kafka common Engine 插件已实现 `service -> topic` 路径、Engine Catalog、topic facts、ResourceLocator 契约和 ChangeStreamReaderProvider。System 后端可注册业务 Kafka Engine；Console 配置表单和 Transfer continuous runtime 尚未开放，不得据此宣称 continuous 任务已经可执行。

## 一、核心概念

### 引擎配置 vs 数据路径

**关键原则**：存储引擎的连接参数（如 NFS 的 `export_path`、MinIO 的 `endpoint`）是**配置**，
不是数据路径的一部分，不得出现在 full_name、ResourceLocator 或任何对用户可见的路径中。

| 引擎 | 连接参数（配置层，不进入路径） | 引擎目录根 | 第一层业务 branch |
|------|--------------------------|-------------|-------------|
| MinIO/S3 | endpoint、access_key | `service`，标题使用引擎实例名称，`full_name=""` | bucket |
| NFS | server、export_path | `root`，标题使用引擎实例名称，`full_name=""` | directory；根目录下 file 可直接挂到 root |
| PostgreSQL/openGauss | host、port、user | `server`，标题使用引擎实例名称，`full_name=""` | schema |
| Oracle | host、port、service_name、user | `server`，标题使用引擎实例名称，`full_name=""` | schema |
| MySQL/OceanBase/TiDB/Doris/ClickHouse | host、port、user | `server`，标题使用引擎实例名称，`full_name=""` | database |
| MongoDB/Neo4j | host、port | `server`，标题使用引擎实例名称，`full_name=""` | database |
| Kafka | bootstrap servers、TLS/SASL | `service`，标题使用引擎实例名称，`full_name=""` | 无 branch；topic 直接作为 leaf |

### 引擎目录根与业务路径

所有存储引擎都有显性引擎目录根。引擎目录根是资源树和 Meta 树的结构入口，不是业务路径段：

- root `meta_node.parent_node_id` 为 `NULL`。
- root `meta_node.name` 使用引擎实例名称，展示层直接显示为存储引擎。
- root `meta_node.full_name` 固定为空字符串 `""`。
- root 的 ResourceLocator path 为空，但必须和普通 node 一样携带 `type` 与 `node_id`，例如 `addp://engine/8/path/?type=server&node_id=99`。
- root 不进入 `EngineCatalogPath.StringPath()`、`full_name`、`storage_ref`、ResourceLocator 业务 path 或指纹输入。
- `EngineCatalogPath` 的结构 root segment 名称固定为空字符串。文件系统 Provider 的路径规范化、`ListChildren` 和 `ResolvePath` 必须保留这个规范表示，不能把空名称改为原生挂载根 `/`；定位转换与精确扫描校验使用同一条路径，不按字符串路径相同放宽结构校验。
- root 原生名称如有实际价值，写入 `meta_node.attributes.catalog.native_name`；例如 NFS 挂载根为 `/`。
- Provider 枚举第一层业务 branch 时必须使用 `ListChildren(rootPath)`，不得用 empty path 表达业务第一层。

bucket、schema、database、directory 是 root 下第一层业务 branch。它们可以对用户可见，也可以作为扫描目标，但不再被称为引擎根。

### 声明层级与公共路径转换

`server` 目录的公共 `ResourceLocator → EngineCatalogPath` 转换按 `EngineCatalogModelSpec.Levels` 的顺序匹配，不固定为两个业务段。各中间段必须匹配 branch，终点类型匹配对应 level 的 term 或 kind；显式声明的 optional level 可以省略。原始路径名称必须逐段保留，不修剪大小写、空格或特殊字符，也不从连接配置补充缺失 namespace。

原始 ResourceLocator 的 path 只有名称，不能表达中间段的 term；当多个可选层级都能解释同一路径时，转换必须拒绝歧义，不能猜测所属 catalog/schema。路径层级、模型和输入均有预算限制；错误不回显物理名称。这个转换只解释声明层级，不认证数据库计算能力，也不替代引擎对原生来源类型的校验。对象存储和文件系统的可重复 prefix/directory 继续遵守各自现有路径语义。

### item_type 与 data_type 分工

`meta_item.item_type` 表达 data item 在所属引擎 catalog / 路径模型中的原生叶子术语，用于路由、树展示和路径解析；`attributes.item.data_type` 表达平台对内容语义的理解，用于预览、读取、检索和传输能力选择。二者不得混用。

| 引擎类型 | 路径模型叶子 | `meta_item.item_type` | 内容语义示例 |
|---|---|---|---|
| MinIO / S3 | object | `object` | `data_type=table/document/media/container`，`format=csv/wps/png/excel` |
| NFS / 本地文件系统 | file | `file` | `data_type=table/document/media/container`，`format=csv/wps/png/excel` |
| PostgreSQL / openGauss / MySQL / OceanBase / TiDB / Doris / ClickHouse | table / view | `table` / `view` | 通常 `data_type=table` |
| MongoDB | collection | `collection` | 原生 JSON/BSON document 组成的动态 schema 记录集合，固定为 `data_type=table` |
| Neo4j | graph | `graph` | `data_type=graph` |
| Kafka | topic | `topic` | 第一版固定 `data_type=unknown`；消息结构由 Transfer 任务的 JSON mapping 定义，不通过 Meta 采样猜测。 |

因此，同一个 `sales.csv` 在 MinIO 中是 `item_type=object`，在 NFS 中是 `item_type=file`；它们都可以同时拥有 `attributes.item.data_type=table`、`attributes.item.format=csv`。不得因为对象内容可按表格读取，就把对象存储中的 `item_type` 写成 `table`。

MongoDB collection 由 JSON/BSON document 记录组成，不是关系型数据库表，也不是 DOCX / PDF 这类阅读型 `document`。在当前 ADDP 能力中，collection 作为动态 schema 记录集合消费：`meta_item.item_type=collection` 保留 MongoDB 原生 catalog 术语，`attributes.item.data_type=table` 用于预览、查询、数据剖析和传输等平台能力选择。不得为 MongoDB collection 写入 `type_info.document` 或新增 `type_info.collection`。

### storage_ref

`storage_ref` 是后端可打开的存储叶子内容引用，用于 Manager 预览流、原始下载和其他需要直接读取存储内容的链路。它必须遵守所属引擎的 catalog 路径模型：

| 引擎路径模型 | `storage_ref` 示例 | 说明 |
|---|---|---|
| 对象存储（MinIO / S3） | `addp/image/photo.jpg` | 以 bucket 开头，后接 object key |
| 文件系统（NFS） | `gis-data/sample.csv` | 挂载根内相对路径，不包含 NFS `export_path` |

`storage_ref` 指向的是存储叶子，不是任意可预览对象。ZIP entry、Excel sheet、SQLite table 等容器内部 child 不是独立存储叶子，不能伪造 `storage_ref`。数据库 table、SQL 查询结果和计算结果也不是存储叶子，它们的完整下载属于导出语义。

对于 `layout=multi` 的 data item，primary content 可以作为入口 `storage_ref`，完整读取或下载必须再消费 Meta 已确认的 `attributes.item.refs`。`storage_ref` 本身不替代 multi refs 集合。

---

## 二、full_name 规则

物理名称中的首尾空格（包括仅由空格组成的合法非空名称）属于名称本身。文件与对象的路径构造、`full_name`、ResourceLocator、扫描 selector / refs、内容引用和数据项指纹投影必须逐段保留，不得用 `TrimSpace` / `trim()` 合并名称或将其当作空路径。空名称只指长度为零的字符串，纯空白名称不能作为结构根判定；现有文件路径的 `/`、`.` 结构处理不改变此规则。格式名、角色、协议和其他枚举的规范化不适用于物理名称。

查询读取集合与共享授权目标编码同样按原始非空名称校验，不得将仅含空格的名称误判为空，从而阻断其他数据项的元数据或血缘查询。名称合法性不代表获得读取权，实际目标仍须通过当前授权及引擎目录模型核验。

例如 `models/TEST.PNG` 与 `models/ TEST.PNG ` 是两个不同文件，模型声明后者时不能匹配前者。历史扫描若已裁剪名称，必须重新按引擎事实扫描；不得从旧名称猜测原名、合并数据项或自动迁移授权。

`full_name` 是数据项在引擎内的**唯一逻辑标识**，贯穿元数据存储、资源定位和数据访问全流程。

### 对象存储（MinIO / S3）

full_name 以 bucket 开头，包含完整的层级路径：

| 节点/数据项类型 | full_name 示例 |
|--------------|--------------|
| bucket 节点 | `addp` |
| prefix 节点 | `addp/image` |
| object 数据项 | `addp/image/photo.jpg` |

对象存储的 item 叶子类型固定为 `object`。CSV、Shapefile、Parquet、WPS、PDF、图片等格式只改变 `attributes.item.data_type`、`attributes.item.format` 和 `attributes.item.layout`，不改变 `meta_item.item_type=object`。

### 文件系统（NFS）

full_name 是相对于挂载点的路径，不包含挂载点本身：

| 节点/数据项类型 | full_name 示例 | 说明 |
|--------------|--------------|------|
| root 节点 | `""` | 挂载根，空字符串 |
| dir 节点 | `gis-data` | 挂载点内的一级目录 |
| dir 节点（嵌套） | `gis-data/shp` | 多级目录 |
| file 数据项 | `gis-data/sample.csv` | 目录内的文件 |
| file 数据项（根目录） | `README.md` | 挂载根下的文件 |

文件系统的 item 叶子类型固定为 `file`。文件内容可以是表格、文档、媒体或容器；这些语义进入 `attributes.item.data_type` 和 `type_info.<data_type>`，不把文件系统中的 `item_type` 改写为 `table`。

**NFS 导出根内路径表示**：`"/" + full_name` 表示导出根内坐标。Provider 的读取按原始路径分段相对导出根句柄执行 LOOKUP，核验后以同一文件句柄执行 Facts、READ 或 READDIRPLUS，不拼接宿主机挂载路径。

| full_name | 物理路径 |
|-----------|---------|
| `""` | `/` |
| `gis-data` | `/gis-data` |
| `gis-data/sample.csv` | `/gis-data/sample.csv` |
| `README.md` | `/README.md` |

文件系统的 `EngineCatalogPath` 必须继续遵守 `root -> directory* -> file` 模型；内容读取不能因为底层 NFS 需要 `/a/b.csv` 这样的物理路径，就额外发明单段 `path` 语义。对象存储同理，内容读取仍使用 `bucket -> prefix* -> object` 的 item path。物理路径只作为 storage attribute 或插件内部解析结果存在，不成为第二套上层路径模型。

### 扫描请求路径字段

当 Meta、Manager 或其他模块按路径触发扫描时，请求字段统一使用 `catalog_paths`。该字段承载的是本章定义的引擎 catalog path：

| 引擎 | `catalog_paths` 示例 | 含义 |
|---|---|---|
| MinIO / S3 | `addp/image/photo.jpg` | bucket `addp` 下的 object |
| NFS | `/gis-data/sample.csv` 或 `gis-data/sample.csv` | 挂载点内的文件 catalog path |

路径型扫描目标统一使用 `catalog_paths`，不得在新增接口、前端状态名或跨模块客户端中引入存储族专属字段名。

`catalog_paths` 只承载路径型 selector，不承载 multi content 的 sibling refs 边界。Shapefile 等由多个 file/object 共同组成的 data item，如果调用方已经掌握本次实际生成或变更的 refs，应通过 Meta 扫描请求的 `ref_groups` 提交；不得把父目录或父 prefix 放入 `catalog_paths` 来间接要求 Meta 猜测本次 refs。

`ref_groups` 中的 path 仍必须遵守所属引擎的内容路径语义：对象存储以 bucket 开头，文件系统使用挂载根内相对路径或可被规范化为相对路径的输入。它不是 ResourceLocator，也不携带 `node_id` / `item_id`；进入 Meta 后由 ScanScope resolver 转换为引擎对应的 content ref 或 catalog path。

### Meta scan 内部路径语义

Meta scan 内部必须把“跨模块输入路径”和“扫描期规范化资源路径”分开处理。外部请求字段可以使用所属引擎的完整 content path；进入对象存储 catalog/resource 规划层后，bucket 必须成为独立 root 事实，不得继续混入 bucket 内 object key。

| 路径语义 | 对象存储示例 | 文件系统 / NFS 示例 | 说明 |
|---|---|---|---|
| 外部 `catalog_paths` | `addp/image/photo.jpg` | `gis-data/sample.csv` | 跨模块请求输入，按所属引擎 catalog path 表达。 |
| 外部 `ref_groups.path` | `addp/shp/roads.shp` | `shp/roads.shp` | 跨模块提交的一组 content refs；对象存储必须含 bucket，NFS 不含 `export_path`。 |
| scan root / root name | `addp` | `""` | 对象存储为 bucket；NFS 为挂载根结构 root。 |
| 扫描期资源相对路径 | `shp/roads.shp` | `shp/roads.shp` | 对象存储为 bucket 内 object key；NFS 为挂载根内相对路径。 |
| 完整 content path / `full_name` | `addp/shp/roads.shp` | `shp/roads.shp` | data item 身份、primary content 和 ref 对外表达使用的完整路径。 |
| `attributes.storage.path` | `shp/` | `shp/` | 目录路径，不含 bucket / root，不含文件名。 |
| `attributes.storage.physical_path` | `addp/shp/roads.shp` | `shp/roads.shp` | 可还原 primary content 的完整 content path；不得作为第二套 catalog path 模型。 |

实现约束：

1. 对象存储 `ref_groups.path` 进入 Meta 后应先拆为 `bucket` 与 `object_key`；scan resource 的 `Path` 类字段只允许保存 `object_key`，完整路径另行保存为 `bucket/object_key`。
2. 对象存储 `EngineCatalogPathForBucket(bucket)` 这类 mapper 只允许消费 bucket 内 `object_key`；需要消费 `bucket/object_key` 时必须使用命名明确的 mapper，不得混用。
3. 对象存储普通 `catalog_paths` scan 与 `ref_groups` scan 对同一个 object 必须生成一致的 scan resource 语义、`meta_item.full_name`、`attributes.storage.*` 和指纹输入。
4. 文件系统 / NFS 没有 bucket 层，扫描期资源相对路径、完整 content path 与 `full_name` 在字符串上通常相同；实现不得为了对齐对象存储而给 NFS 额外引入 root 前缀或 bucket-like 段。
5. `physical_path` 只表达已裁决 item 的 primary content 或 whole scope 根范围；扫描实现不得把它当作可自由拼接的 catalog selector，也不得把对象存储的 `bucket/object_key` 再交给只接受 `object_key` 的 mapper。

### 关系型数据库（PostgreSQL / Oracle / MySQL / OceanBase / openGauss / TiDB / Doris / ClickHouse）

full_name 使用引擎原生术语：

- PostgreSQL/openGauss：`<schema>.<table>`
- MySQL / OceanBase / TiDB / Doris / ClickHouse：`<database>.<table>`

前端资源摘要和选择结果必须沿用所属引擎的原生路径风格：关系型数据库、MongoDB 和 Neo4j 的层级名称使用 `.`，对象存储和文件系统使用 `/`；Kafka topic 保留原名。`ResourceLocator` 的 `/path/` 仅是平台内部 URI 编码，不是用户可见路径格式。资源摘要同时展示引擎实例名称，不能以 Engine ID 或 locator 代替。

| 节点/数据项类型 | full_name 示例 | 说明 |
|--------------|--------------|------|
| PostgreSQL schema 节点 | `public` | PostgreSQL schema 名 |
| MySQL/OceanBase/TiDB/Doris/ClickHouse database 节点 | `analytics` | database 名 |
| table 数据项 | `public.users` / `analytics.users` | `<schema|database> + 表名` |
| view 数据项 | `public.v_active_users` | `<schema|database> + 视图名（若引擎支持）` |

**full_name 自动计算**：schema 或 database 节点传入 `nil`，由 `UpsertNode` 自动计算为 `parent.full_name + "." + name`。

### Branch/Leaf 型引擎（MongoDB / Neo4j）

full_name 由 `database.item` 两段组成，使用 `.` 分隔：

| 引擎 | 节点/数据项类型 | full_name 示例 | 说明 |
|------|--------------|--------------|------|
| MongoDB | database 节点 | `mydb` | MongoDB database 名 |
| MongoDB | collection 数据项 | `mydb.orders` | database + collection 名 |
| Neo4j | database 节点 | `neo4j` | Neo4j database 名 |
| Neo4j | graph 数据项 | `neo4j.graph` | database + graph item 名 |

### 消息系统（Kafka）

Kafka topic 直接位于 service root 下，`full_name` 等于 topic 原名。partition 不进入 full_name、EngineCatalogPath、ResourceLocator 或 Meta 树。

| 节点/数据项类型 | full_name 示例 | 说明 |
|---|---|---|
| service root | `""` | 结构入口，展示 Kafka Engine 实例名称。 |
| topic 数据项 | `orders.events` | Kafka topic 原名；`.` 是 topic 名的一部分，不按数据库路径拆分。 |

---

## 三、元数据树结构

### 对象存储（MinIO / S3）

```
Engine (MinIO)
  └── service: Business MinIO ← full_name=""
        └── bucket: addp      ← full_name="addp"
              ├── prefix: image   ← full_name="addp/image"
              │     └── item: photo.jpg
              └── item: data.csv
```

service root 作为结构入口展示，引擎实例名称作为标题。bucket 作为独立业务节点展示，用户可以按 bucket 触发扫描。

### 文件系统（NFS）

```
Engine (Business NFS)
  └── root: Business NFS      ← full_name=""
        ├── dir: gis-data
        │     └── ...
        └── file: README.md
```

root 节点在数据库和 Manager 资源树中都显式存在，标题使用引擎实例名称。目录选择器等需要表达挂载根原生语义时，可以读取 `meta_node.attributes.catalog.native_name="/"`。

#### NFS root、name 与 full_name 的语义定位

NFS 的 root 容易混淆，是因为它不像 MinIO bucket 或 PostgreSQL schema 那样是用户明确创建、可见且有业务名称的根对象。

MinIO/S3 的 bucket 同时是可见节点和业务路径起点：

```text
bucket.name = "addp"
bucket.full_name = "addp"
```

PostgreSQL 的 schema 也同时是可见节点和业务路径起点：

```text
schema.name = "public"
schema.full_name = "public"
```

NFS 不同。NFS root 是“挂载点内的结构性根”，不是业务路径本身：

```text
root.name = "Business NFS"
root.full_name = ""
root 的 `meta_node.attributes.catalog.native_name = "/"`
```

因此，NFS 在 ADDP 中要按四层语义分别处理：

| 层次 | 字段 / 概念 | NFS root 取值 | 用途 |
|---|---|---|---|
| 展示名 | `meta_node.name` | 引擎实例名称 | 资源树结构 root 的标题 |
| 语义路径 | `meta_node.full_name` | `""` | 资源定位、指纹、扫描、预览、Transfer meta 扫描 |
| Meta 树结构 | `meta_node.path` | node id 链 | 表达父子节点关系，不是存储路径 |
| 底层物理路径 | NFS plugin 内部路径 | `/` | 传给 NFS client 的真实文件系统路径 |

这一点是 NFS 与对象存储、数据库 catalog 最大的差异：

```text
Engine 实例
  └── root: Business NFS   ← 结构性 root，不进入 full_name
        ├── file: README.md
        ├── dir: shp
        │     └── file: shp/a3.shp
        └── dir: exports
              └── file: exports/a.csv
```

root 不透明化。根目录文件的 `node_id` 指向 root node；`shp/a3.shp` 的 `node_id` 必须指向 `shp` dir node，不能因为 `full_name` 已包含 `shp/` 就挂到 root node 下。

一句话原则：

```text
NFS root 是结构上必须存在、语义路径上为空、展示标题使用引擎实例名称的节点。
```

NFS 必须创建 root meta_node，且 root 的 `name` 必须使用引擎实例名称。这是统一显性 catalog root 的结构性要求：

- NFS 的 `export_path` 属于连接配置，不得暴露为数据路径，也不得进入 `full_name`。
- 挂载根目录下直接存在的文件必须有父 node 容纳；该父 node 就是 root meta_node。
- root meta_node 是元数据树结构根，不是用户真实数据路径的一部分。
- `.` 只是底层文件系统 API 可接受的当前目录写法，不得进入 EngineCatalogPath、`full_name`、ResourceLocator 或 Transfer 任务 JSON。

root 节点字段规范：

| 字段 | 值 |
|------|-----|
| `name` | 引擎实例名称 |
| `full_name` | `""` |
| `node_type` | `root` |
| `meta_node.attributes.catalog.native_name` | `/` |

这里三个字段含义不同，不能互相替代：

- `name` 是节点名 / 展示名；统一使用引擎实例名称。
- `full_name` 是引擎内资源语义路径；NFS 根路径为空字符串。
- `path` 是 Meta 内部节点层级路径，由 node id 组成，不表达存储路径。

### 关系型数据库（PostgreSQL / MySQL / OceanBase / TiDB / Doris / ClickHouse）

```
Engine (PostgreSQL)
  └── server: Business PG    ← full_name=""
        ├── schema: public         ← full_name="public"
        │     ├── item: users      ← full_name="public.users"
        │     └── item: orders     ← full_name="public.orders"
        └── schema: gis            ← full_name="gis"
              └── item: regions    ← full_name="gis.regions"
```

```
Engine (MySQL)
  └── server: Business MySQL ← full_name=""
        └── database: analytics    ← full_name="analytics"
              ├── item: users      ← full_name="analytics.users"
              └── item: orders     ← full_name="analytics.orders"
```

OceanBase MySQL 模式使用与 MySQL 相同的 `server(root) -> database -> table/view` 路径模型，但 Engine Instance 必须保持独立 `engine_type=oceanbase`，账号使用 `user@tenant` 完整身份；协议兼容、SQL 方言和路径同构都不得把它降格登记为 MySQL。

TiDB 使用与 MySQL 相同的 `server(root) -> database -> table/view` 路径模型，但 Engine Instance 必须保持独立 `engine_type=tidb`；MySQL 协议、SQL 方言和路径同构只属于插件内部复用事实，不得把 TiDB 登记为 MySQL，也不得据此声明 MySQL replication、CDC、分区变化应用或空间能力。

Oracle 使用与 PostgreSQL 相同的结构层级 `server(root) -> schema -> table/view/materialized_view`。`service_name` 是 Engine 连接身份字段，不进入 catalog path；schema 名和对象名保留 Oracle catalog 返回的原始大小写，`full_name` 固定为 `schema.object`。`MDSYS.SDO_GEOMETRY` 是表字段类型事实，随表的 SpatialInfo 与标准 EWKB 行值读取能力暴露，不改变 catalog leaf 层级；synonym、ArcGIS SDE 内部对象和 CDC capture resource 仍不投影为普通 catalog leaf。

server root 是结构入口，标题使用引擎实例名称。schema/database 节点对用户可见；术语按引擎原生语义展示。
系统 schema/database（如 `pg_catalog`、`information_schema`、`mysql`）由插件过滤，不进入元数据树。

### Branch/Leaf 型引擎（MongoDB / Neo4j）

```
Engine (MongoDB)
  └── server: Business Mongo ← full_name=""
        └── database: mydb         ← full_name="mydb"
              ├── item: orders     ← full_name="mydb.orders"      (collection)
              └── item: users      ← full_name="mydb.users"       (collection)
```

```
Engine (Neo4j)
  └── server: Business Neo4j ← full_name=""
        └── database: neo4j        ← full_name="neo4j"
              └── item: graph      ← full_name="neo4j.graph"      (graph)
```

server root 是结构入口，标题使用引擎实例名称。database 作为独立节点展示，用户可以按 database 触发扫描。

### 消息系统（Kafka）

```text
Engine (Kafka)
  └── service: Business Kafka   ← full_name=""
        ├── item: orders.events ← full_name="orders.events" (topic)
        └── item: audit.events  ← full_name="audit.events"  (topic)
```

topic 是可选择 leaf。partition 数量、leader、副本、ISR 和 offset 范围属于实时 topic facts / diagnostics，不创建 partition `meta_node` 或 `meta_item`。

---

## 四、ResourceLocator 路径规则

Locator URI 格式：
```
addp://engine/{engine_id}/path/{segments}?type={type}&node_id={node_id}&item_id={item_id}
```

`node_id` 与 `item_id` 互斥，分别表示 MetaNode 与 MetaItem 的真实 ID。不得使用 `meta_id` 混合表达两类 ID，也不得把前端虚拟 ID 编码进 locator。

`type` 表达 catalog / 路径模型中的稳定术语，用于路径语义、路由提示和展示，不表示内容数据类型，也不负责区分 node / item。ID 对应的 Meta 事实优先于 `type`。

`path segments` 由 `full_name` 按 `/` 分割得到。
注意：数据库与 branch/leaf 型引擎的 `full_name` 使用 `.` 分隔（如 `public.users`、`mydb.orders`），
在 Locator 中应先按业务语义转换为路径段（如 `public/users`、`mydb/orders`）。

| 引擎类型 | full_name | path segments | 示例 URI |
|---------|-----------|---------------|---------|
| 引擎目录根 | `""` | `[]` | `.../path/?type=server&node_id=12` / `.../path/?type=service&node_id=12` / `.../path/?type=root&node_id=12` |
| 对象存储 | `addp/image/data.jpg` | `["addp","image","data.jpg"]` | `.../path/addp/image/data.jpg?type=object&item_id=456` |
| NFS | `gis-data/sample.csv` | `["gis-data","sample.csv"]` | `.../path/gis-data/sample.csv?type=file&item_id=789` |
| 关系型数据库 | `public.users` | `["public","users"]` | `.../path/public/users?type=table&item_id=123` |
| MongoDB collection | `mydb.orders` | `["mydb","orders"]` | `.../path/mydb/orders?type=collection&item_id=234` |
| Neo4j graph | `neo4j.graph` | `["neo4j","graph"]` | `.../path/neo4j/graph?type=graph&item_id=578` |
| Kafka topic | `orders.events` | `["orders.events"]` | `.../path/orders.events?type=topic&item_id=680` |

数据库与 branch/leaf 型引擎的解析语义：`branch = path[0]`，`leaf = join(path[1:])`，具体数据项类型由 locator 的 `type` 决定。关系型数据库的 schema/database、MongoDB/Neo4j 的 database 都是 server root 下的第一层 branch。
Neo4j 的 catalog leaf 必须使用 `type=graph`；节点 label、relationship type 和连接模式属于 `type_info.graph`，不得作为独立 catalog leaf。
NFS 物理路径重建公式为 `"/" + join(path, "/")`。
Kafka topic locator 的 path 必须且只能有一个业务 segment；topic 名中的 `.`、`_`、`-` 保持原样。partition 不得进入 path 或 query 参数。

### ADDP infra locator 与业务 ResourceLocator 的边界

平台对象使用内部 `addp-infra://object/{area}/{key...}?type=object|prefix`。`area` 为逻辑区域，部署在进程启动时将其绑定到对象存储实现和物理桶。Manager 导入及 Manager／Develop 导出共用 `manager` 区域，默认映射同名桶。Inference 核准的离线模型包使用私有 `inference` 区域，平台和租户前缀隔离，模型版本按整个包的 SHA-256 定位。引用只供服务内部使用，不能作为业务数据源、Notebook 或工作流输入。部署例外允许 `standard`、`develop`、`inference`，`manager` 暂按同名映射启动。Develop Notebook 使用 `develop` 区域，持久任务和内部 Runtime 请求统一使用 `notebook_locator`；引用只定位文件，不授予会话或业务数据读取权限。

```text
addp-infra://object/manager/tenant_7/import/20260622/upload-uuid/roads.shp?type=object
addp-infra://object/manager/tenant_7/export/develop/20260622/export-uuid?type=prefix
```

路径段各编码、解码一次；空段、`.`、`..`、编码后的路径分隔符及未知 type 必须拒绝。对象要求非空键。前缀与对象保持不同类型，派生子项通过公共引用契约完成。

1. 对象引用只定位内部内容；上传者、租户、任务、执行、会话及当前保护资格分别由 Owner 在操作处核验。
2. 引用不携带业务 engine ID 或对象存储凭据；内部暂存对象不进入业务资源树和 Meta 持久扫描。
3. Transfer、Meta 复用公共区域内容／目录适配和原有格式 Reader／Writer。物理桶只在具体对象存储适配内定位。
4. 导出继续使用 `auto_scan_metadata=false`；导入后业务目标扫描使用实际业务 locator。
5. 导入由 Manager 保存上传者、文件组成摘要和绑定任务；Transfer 在实际读取时核对当前执行与该来源。导出按已认证 Service Client 推导 Manager／Develop owner，核对预绑定 execution 和完整请求摘要，下载与清理限制在会话范围。
6. 升级先停止相关新提交、排空活动执行，等待短期导出会话到期并清理。各 owner 协同转换可变上传来源及持久任务定义，全部核对完成后启用新表示。冻结执行、授权摘要、审计和存证保留原字节。旧产品名 URI 只由一次升级工具处理。


---

## 五、扫描行为规范

### 扫描触发粒度

| 引擎类型 | 扫描单元 | 说明 |
|---------|---------|------|
| 对象存储（MinIO/S3） | bucket / path | 可按 bucket 或指定路径触发扫描 |
| NFS | 挂载根 `/` 或任意目录路径 | 可扫描整个挂载点，也可按目录路径扫描；扫描非根路径时必须先确保 root -> directory 节点链存在 |
| 关系型数据库（PostgreSQL/openGauss/MySQL/OceanBase/TiDB/Doris/ClickHouse） | schema 或 database | 用户按引擎术语选择（PostgreSQL/openGauss 选 schema；MySQL/OceanBase/TiDB/Doris/ClickHouse 选 database） |
| Branch/Leaf 型引擎（MongoDB/Neo4j） | database branch | 用户选择一个或多个 database 触发扫描 |
| Kafka | service root | basic scan 只发现 topic leaf；第一版不读取消息、不采样 schema、不创建 partition 子节点。 |

### NFS 扫描流程

1. 通过 `EngineCatalogRootEntry(model, engineID, engineName)` 获取结构 root，EngineCatalogPath 包含 root segment，但其 `StringPath()` 为空。
2. 创建 root `meta_node`，`name = engine.name`，`full_name = ""`，`meta_node.attributes.catalog.native_name="/"`。
3. 扫描根目录时，递归扫描 `/` 下的所有目录和文件。
4. 扫描非根目录时，先按 `catalog_paths` 确保从 root 到目标目录的 `dir meta_node` 链存在，再把扫描上下文切换到该目录 node。
5. 子目录创建 dir `meta_node`，`full_name = 目录相对路径`。
6. 文件创建 `meta_item`（`item_type = file`），`node_id` 指向所在目录 node，`full_name = 文件相对路径`。
7. 文件格式和内容语义写入 `attributes.item.data_type`、`attributes.item.format`、`attributes.item.layout` 等 attributes 分区。

### 对象存储扫描流程

1. upsert service root `meta_node`，再通过 `EngineCatalogProvider.ListChildren(root)` 获取 bucket 列表，创建 bucket `meta_node`
2. 通过 `EngineCatalogProvider.ListChildren(bucket/prefix)` 获取 prefix 和 object
3. prefix 创建 `meta_node`（`node_type = prefix`），`full_name = bucket + "/" + prefix`
4. object 创建 `meta_item`（`item_type = object`），`full_name = bucket + "/" + object_key`
5. object 的格式和内容语义写入 `attributes.item.data_type`、`attributes.item.format`、`attributes.item.layout` 等 attributes 分区

### 关系型数据库扫描流程

1. 通过 `EngineCatalogProvider.ListChildren(root)` 获取 namespace 列表（PostgreSQL/openGauss 为 schema；MySQL/OceanBase/TiDB/Doris/ClickHouse 为 database）
2. 插件负责过滤系统 schema/database，或通过 `EngineCatalogCapability.system_filtering` 声明过滤能力
3. upsert server root `meta_node`，为每个 schema 或 database 创建子 `meta_node`
4. 通过 `EngineCatalogProvider.ListChildren(namespace)` 获取表/视图，创建 `meta_item`（`item_type = table/view`）
5. `meta_item.full_name` 使用 `<schema|database>.<table>`

### MongoDB / Neo4j 扫描流程

1. 通过 `EngineCatalogProvider.ListChildren(root)` 获取第一层业务 branch（MongoDB / Neo4j 为 database）
2. upsert server root `meta_node`，为每个 database branch 创建子 `meta_node`（`node_type = database`，`full_name = database`）
3. 通过 `EngineCatalogProvider.ListChildren(database branch)` 获取 collection/graph leaf，创建 `meta_item`
4. `meta_item.full_name` 使用 `database.collection`（Neo4j 为 `database.graph`）
5. Neo4j label、relationship type 和 endpoint pattern 写入 `attributes.type_info.graph`，不作为独立 `meta_item`

### Kafka 扫描流程

1. upsert service root `meta_node`，通过 `EngineCatalogProvider.ListChildren(root)` 获取当前凭据可见的 topic。
2. topic 创建 `meta_item`，`item_type=topic`、`full_name=topic name`、`attributes.item.data_type=unknown`。
3. 第一版 scan 不读取 topic 消息、不推断 JSON schema，也不把 partition 创建为 node/item。
4. partition count、leader、副本、ISR、earliest/latest offset 等事实由实时 `EngineCatalogFactsProvider` 或 Transfer runtime diagnostics 返回；在正式定义持久化结构前不得塞入 Meta attributes 兜底字段。

---

## 六、full_name 自动计算规则

`UpsertNode` 写入节点时，`fullName` 参数：

- 传入 `nil`：由系统自动计算，规则为 `parent.full_name + "." + name`（用于关系型数据库 schema/database 节点、MongoDB/Neo4j database 节点）
- 传入具体值（含空字符串）：直接使用，不覆盖（用于对象存储和文件系统，full_name 由扫描服务显式计算）

关系型数据库表和 branch/leaf 型 collection/graph 的 `full_name` 由扫描服务显式拼接：

- 关系型数据库：`schema + "." + table`（PostgreSQL/openGauss）或 `database + "." + table`（MySQL/OceanBase/TiDB/Doris/ClickHouse）
- MongoDB：`database + "." + collection`
- Neo4j：`database + ".graph"`

文件系统各节点 full_name 的计算由 `filesystem_scan_service` 负责，遵循本文第二节的规则。

---

### whole 范围根的持久归属与名称

所有 whole 数据项的 `node_id` 指向自身范围根：文件系统为 dir，对象存储为 prefix。item 与根节点使用相同的真实 `name` 和规范 `full_name`；资源树显示该名称，仅输出 DataItem 身份，隐藏同路径节点及内部碎片。single／multi 仍归主资源的父节点。目录名与产出目录命名由源端／产出 owner 决定，Meta 不新增别名或改名。此规则不把普通目录识别为 whole，不开放管理根／bucket whole 识别，也不扩大内容或普通节点范围授权。

## 七、对象存储与文件系统模型边界

对象存储和文件系统在树形浏览和内容流读取上有相似性，但路径模型和 catalog 模型不能共享：

| 维度 | 对象存储（MinIO/S3） | 文件系统（NFS、本地 FS） |
| --- | --- | --- |
| 根节点 | bucket，有业务含义，可见，可有多个 | root，结构性根，通常一个 |
| 中间层 | prefix，通常是 key 前缀，不一定真实存在 | directory，真实目录实体 |
| 叶子 | object | file |
| 路径起点 | bucket | 挂载点内 `/` 或本地 `/` |
| root 是否进入 full_name | bucket 进入 full_name | root 不进入 NFS full_name |

规范要求：

- 对象存储使用 `bucket -> prefix -> object`。
- 文件系统使用 `root -> directory -> file`。
- 对象存储中的 `meta_item.item_type` 必须使用 `object`，文件系统中的 `meta_item.item_type` 必须使用 `file`；表格、文档、媒体、容器等内容语义进入 `attributes.item.data_type`。
- 对象存储和文件系统不得共享 Engine Catalog Model 或 Engine Catalog 拼装实现。
- 二者可以共享内容流读写接口、MIME 推断、格式解析、preview composer 等底层能力。
- Linux / macOS 本地文件系统后续也必须有结构性 root meta_node，用于容纳根目录下文件；展示名可另行确认，但不得省略 root。

## FTP 账号根路径契约

FTP／显式 FTPS 使用文件系统 `root -> directory* -> file` 模型。根固定为服务端账号看到的 `/`，对应 NFS 挂载导出目录后取得的根；`full_name=""`。业务文件 `examples/客户 中文%.csv` 的路径不包含服务端账号物理主目录，不提供客户端 `root_path`，不以 CWD 或字符串前缀模拟服务端根隔离。服务端必须为账号设置所需只读权限和主目录／chroot，需要隔离子目录时由服务端配置独立账号。

原生 FTP 服务可能在返回 MLST 前解引用软链接。客户端必须拒绝协议明确公布的链接、未知／缺失类型与非法路径，不能承诺识别服务端没有公布的原生软链接。Catalog、Facts、下载与范围读取共用相同账号和相对路径；普通 FTP 和显式 FTPS 不改变目录身份或内容格式。

## HDFS 路径目标契约

本节定义 HDFS Simple 只读接入契约，范围包括只读插件、Business 样例及 Spark 原生读取。跨模块消费链沿用同一普通 User 的 Meta 扫描、Manager 预览及 Develop 正式 Spark 工作流；支持范围限于本节规定的 Simple 只读接入。T2 与 Hosted T4 的接入历史见[测试与验收规范的证据索引](testing/验收证据索引.md#addp-验收证据索引)。产品容器默认入口与后续 PostgreSQL 结果发布的最终证据仍由 [Spark Runtime 验证说明](../../engines/spark-workflow/README.md#运行测试)维护，不从早期失败记录推断当前阻塞。

HDFS 以独立 `engine_type=hdfs`、`engine_family=file` 接入，复用 `FileCatalogModel` 的 `root -> directory -> file` 层级和 Catalog/Content Provider；不复用对象存储目录模型，不新增 data type。CSV、JSON、Parquet 等内容的类型与格式由现有文件探测和解析能力裁决。

- 每个 Engine Instance 绑定一个管理根目录。WebHDFS 端点、原生 HDFS RPC 地址或 nameservice、管理根目录和认证配置属于连接事实，不进入 `full_name`、ResourceLocator 或指纹输入。
- 显性 root 使用引擎实例名称，`full_name=""`；根目录下普通文件可以直接成为 leaf。业务路径保留根目录内的原始名称，例如管理根为 `/addp` 时，`/addp/samples/orders.parquet` 的 `full_name` 为 `samples/orders.parquet`，locator 业务 path 为 `samples/orders.parquet`，`item_type=file`。
- 只有经过根目录边界检查的目录和普通文件进入 Catalog；拒绝穿越根目录的路径，不把符号链接作为普通文件或可递归目录。列举、路径解析、事实查询与内容读取必须使用同一边界。 NFS 首期拒绝所有符号链接（含导出根内链接）、特殊文件及类型不明的目标；逐级以 NFSv3 原生类型核验目录与普通文件，Facts、列举和读取使用核验后的文件句柄，不在检查后重新按路径打开。文件句柄仅为本次 I/O 事实，不改变 DataItem 身份或授权摘要；不承诺多个文件的原子快照。
- 管理根目录是平台资源命名空间边界，不能替代引擎原生认证、权限或集群网络隔离。

WebHDFS `LISTSTATUS_BATCH` 分页使用固定 Hadoop 3.5.0 实际协议字段 `startafter`，不同时发送 `startAfter` 别名。跨页校验归入独占 HDFS T2；不能因默认小样本恰好一页而省略分页契约。具体协议实现与测试入口见[引擎插件规范](addp引擎插件接口规范.md)及[HDFS/Spark 标准验证](../../engines/spark-workflow/README.md#运行测试)。

Meta/Manager 通过 WebHDFS 消费目录事实和有界内容读取；Spark 通过原生 Hadoop 客户端读取同一个资源。两者共享同一存储 Engine Instance，不为 Spark 重复登记一份 HDFS。Develop 从经过授权和实时校验的资源 locator 与连接事实派生执行期 HDFS URI、Hadoop 配置和认证上下文；用户任务不保存物理路径、连接参数或凭据。Spark 计算集群仍独立选择，不得用 HDFS Engine ID 替代 Spark 集群 ID。

首版交付范围为统一登记、Meta 扫描、Manager 预览和 Spark 分布式读取。认证已确认采用 Simple 开发实验模式，`user.name` 只是访问主体声明，不是安全认证。每个 Spark 应用使用固定 Hadoop 用户，Driver 与 Executor 必须一致，且与 HDFS 引擎连接配置的用户一致；共享 Spark 会话不得按资源切换全局用户，身份不符须拒绝执行。部署通过 `HADOOP_USER_NAME` 设置该主体。HDFS 写回、Kerberos、HA、YARN 和 MapReduce 不因完成读取自动获得支持声明。

Spark 原生通道消费精确文件资源，不把 locator 文件名解释为 Hadoop glob 表达式。首版对包含 `*?[]{}\` 的物理路径拒绝 Spark 消费，不能扩大已授权源文件的读取集合；WebHDFS Catalog/Content 的原始名称读取不因此改用通配符。URI 由 Develop 编码一次，Spark 适配器在校验管理根和 RPC authority 后解码一次，再传给 Hadoop `Path(String)`，防止空格、Unicode、百分号被重复编码。

验收必须分别证明 WebHDFS 的目录、状态、有界读取，以及 Spark Driver/Executor 到 NameNode 和 DataNode 的真实连接。Spark 必须在真实 Worker 上读取 CSV、JSON、Parquet 并执行聚合校验；只构造 DataFrame、使用 `local[*]` 或只打开 Web 页面都不能计为分布式读取通过。参考 [WebHDFS 官方协议](https://hadoop.apache.org/docs/r3.5.0/hadoop-project-dist/hadoop-hdfs/WebHDFS.html) 与 [Spark Hadoop 配置说明](https://downloads.apache.org/spark/docs/3.5.0/configuration.html#inheriting-hadoop-cluster-configuration)。

## Redis 键值数据集路径

Redis 的逻辑数据库由 Engine Instance 连接配置固定。唯一目录模型为 `server -> keyspace`，业务 path、name 和 full_name 固定为 `keyspace`；数据库编号不进入路径。资源树将其显示为键值数据集，数据库编号由实时事实展示。ResourceLocator 使用 `type=keyspace` 与数据集 item_id，指纹使用 engine ID 与 `keyspace`。空数据库也有同一数据集身份。

`meta_item.item_type=keyspace`、`attributes.item.layout=single`、`attributes.item.data_type=key_value`。单个 key 是数据集内容，不再作为目录叶子或 Meta item；完整重扫成功后移除旧 key item，不保留旧 locator 路线。原始键通过 `k:<无填充 Base64URL>` 内容令牌寻址，空 key 为 `k:`；该令牌不进入 ResourceLocator、full_name 或指纹。内容键预算为 64 KiB，超过预算明确失败，冒号和任意二进制字节不产生目录层级。

Redis 数据集的 `keyspace` 目录术语与 `key_value` 数据类型保持分离；重扫及跨 Console/Manager 跳转保持数据集 item_id 和指纹稳定。

## Elasticsearch 索引路径

Elasticsearch 使用 `service(root) -> index(leaf)`，root 的 `full_name` 为空；index 的 `full_name` 等于完整索引名。索引名中的 `.` 不分层，ResourceLocator 只有一个业务路径段，例如 `addp://engine/31/path/orders.v1?type=index`。连接端点和认证主体属于 ConnectionSpec，不进入数据路径。首版只列出当前身份可见的普通、打开、非隐藏索引；别名、data stream、隐藏/系统索引不投影为普通索引。解析明确的 index 路径必须验证它是具体索引，不允许别名或通配符扩大读取范围。


## FalkorDB 业务图引擎

`falkordb` 使用 `server(root) -> graph` 目录。一个 Engine Instance 的 `database` 固定一个 Redis 逻辑数据库，属于连接身份，不进入业务路径；原生 graph key 是图 leaf 的名称，`full_name` 为完整 graph key，不附加虚构的 database 或 graph 后缀。GRAPH.LIST 来自原生全局图注册表，目录必须对名称去重，并在连接指定的逻辑数据库中用 TYPE 确认 key 为 graphdata 后返回；其他数据库的图或当前数据库的同名非图 key 不进入目录。TYPE 的权限或连接错误明确失败，不作为不存在忽略。ResolvePath 同样精确验证目标 key 的 graph 原生类型；不存在或无权限明确失败，不创建图。不同 graph key 分别生成 DataItem 指纹，label、relationship type 和 endpoint pattern 只作为 graph facts。

graph key 作为一个完整业务路径段处理，其中的点号和斜杠（包括首尾斜杠）不分层、不裁剪；`/graph/`、`graph` 和 `/` 是不同图名。Meta 直接叶子扫描与保护目标统一复用 `DataItemIdentityFromCatalogPath` 生成 `full_name` 和指纹，不用 `StringPath()` 的路径展示结果生成身份。

业务实例与 Ontology 私有 Infra 分离：System 注册使用用户提供的业务连接；不读取 `INFRA_FALKORDB_*`，不枚举或改写 Ontology 投影。正式图查询必须指定 graph leaf 的 EngineCatalogPath，不能静默选择某个图。
