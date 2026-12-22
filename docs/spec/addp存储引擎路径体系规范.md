# 存储引擎路径体系规范

元数据扫描、定位与预览共用下列路径语义。各插件均提供 `EngineCatalogProvider`，主要附加接口如下，完整准入见[引擎插件接口规范](addp引擎插件接口规范.md)。

| 引擎 | 主要附加接口 |
| --- | --- |
| `postgresql`、`doris`、`clickhouse` | 表格基线为 EngineCatalogFactsProvider、SQLQueryRuntimeProvider |
| `oracle` | 表格基线加 TableReadSessionProvider |
| `mysql` | 表格基线加 AnalyticalCompilerProvider、AnalyticalSQLExecutionValidator |
| `oceanbase`（MySQL 模式） | 表格基线加 BoundedWatermarkReadProvider、TableUpsertProvider |
| `opengauss`（PG 兼容模式） | 表格基线加 TableReadSessionProvider、BoundedWatermarkReadProvider、TableUpsertProvider |
| `tidb` | MySQL 所列接口加 BoundedWatermarkReadProvider、TableUpsertProvider |
| `mongodb` | EngineCatalogFactsProvider、QueryRuntimeProvider |
| `neo4j` | QueryRuntimeProvider、GraphQueryProvider |
| `minio`、`s3`、`nfs` | ContentReadableProvider |
| `rustfs` | EngineCatalogFactsProvider、ContentReadableProvider、RangeReadableProvider、ContentWritableProvider、ResourceDeleteProvider |

业务 Kafka 可在 System 登记。插件提供 `service → topic`、目录和 topic 事实、ResourceLocator 与 ChangeStreamReaderProvider。任务准入另见[业务 Kafka 来源与消息协议](tasks/Kafka连续消费与位点.md#业务-kafka-来源与消息协议)。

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

显性根是资源树与 Meta 树的结构入口。`meta_node.parent_node_id=NULL`，`name` 显示引擎实例名，`full_name=""`。原生名如有意义存 `meta_node.attributes.catalog.native_name`。

- `ResourceLocator` 的根 path 为空，仍须带 `type` 与 `node_id`，如 `addp://engine/8/path/?type=server&node_id=99`。根不进入 `EngineCatalogPath.StringPath()`、`full_name`、`storage_ref`、业务 path 或指纹。
- `EngineCatalogPath` 根段名固定为空字符串。文件系统规范化、`ListChildren`、`ResolvePath` 不得换成 `/`。定位转换和精确扫描共用结构校验，不以拼接字符串相等放行。
- `ListChildren(rootPath)` 枚举首层业务分支，不传 empty path。bucket、schema、database、directory 可见、可扫，均在根下。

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

`sales.csv` 在 MinIO 是 object、NFS 是 file，均可声明 table／csv。格式只影响 `attributes.item` 的 `data_type`、`format`、`layout` 及 `type_info.<data_type>`。

MongoDB collection 按表格语义选预览、查询、剖析与传输能力。JSON/BSON 记录不等同于关系表或阅读型文档，禁写 `type_info.document` 或另设 `type_info.collection`。

### storage_ref

`storage_ref` 是后端可打开的存储叶子内容引用，用于 Manager 预览流、原始下载和其他需要直接读取存储内容的链路。它必须遵守所属引擎的 catalog 路径模型：

| 引擎路径模型 | `storage_ref` 示例 | 说明 |
|---|---|---|
| 对象存储（MinIO / S3） | `addp/image/photo.jpg` | 以 bucket 开头，后接 object key |
| 文件系统（NFS） | `gis-data/sample.csv` | 挂载根内相对路径，不包含 NFS `export_path` |

ZIP entry、Excel sheet、SQLite table 等容器 child 不生成独立 `storage_ref`。数据库表、SQL 与计算结果的完整下载走导出。

`layout=multi` 仅主内容可作该引用，完整读取或下载还须使用 Meta 确认的 `attributes.item.refs`。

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

CSV、Shapefile、Parquet 等格式均沿[原生叶子规则](#item_type-与-data_type-分工)。

### 文件系统（NFS）

`full_name` 相对于挂载点，`export_path` 只属连接配置。导出根内坐标为 `"/" + full_name`，不拼宿主挂载路径。

| 节点或数据项 | full_name | 根内坐标 |
| --- | --- | --- |
| root | `""` | `/` |
| dir | `gis-data` | `/gis-data` |
| 嵌套 dir | `gis-data/shp` | `/gis-data/shp` |
| file | `gis-data/sample.csv` | `/gis-data/sample.csv` |
| 根目录 file | `README.md` | `/README.md` |

Provider 从导出根句柄按原名逐段 LOOKUP，逐级核 NFSv3 目录或普通文件类型。拒绝全部符号链接（含根内）、特殊文件和未知类型。用同一核验句柄执行 Facts、READ、READDIRPLUS，不按路径重开。句柄仅供本次 I/O，不改 DataItem 身份或授权摘要，不保证多文件原子快照。

读取沿[原目录模型](#七对象存储与文件系统模型边界)，物理路径限存储属性或插件内部，禁另造单段 `path`。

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

PostgreSQL／openGauss 用 `<schema>.<table>`，MySQL／OceanBase／TiDB／Doris／ClickHouse 用 `<database>.<table>`。Oracle 和独立引擎身份见[关系型树](#关系型数据库postgresql--mysql--oceanbase--tidb--doris--clickhouse)。

前端资源摘要和选择结果必须沿用所属引擎的原生路径风格：关系型数据库、MongoDB 和 Neo4j 的层级名称使用 `.`，对象存储和文件系统使用 `/`；Kafka topic 保留原名。`ResourceLocator` 的 `/path/` 仅是平台内部 URI 编码，不是用户可见路径格式。资源摘要同时展示引擎实例名称，不能以 Engine ID 或 locator 代替。

例如 `public` 下的 `public.users`、`public.v_active_users`（须支持视图），或 `analytics` 下的 `analytics.users`。

**full_name 自动计算**：schema 或 database 节点传入 `nil`，由 `UpsertNode` 自动计算为 `parent.full_name + "." + name`。

### Branch/Leaf 型引擎（MongoDB / Neo4j）

`database.item` 保留数据库名，MongoDB 的 collection 如 `mydb.orders`，Neo4j 的 graph 如 `neo4j.graph`。

### 消息系统（Kafka）

topic 直接位于 service root 下，`full_name` 保留原名，`orders.events` 中的点不分层。partition 不进入路径、ResourceLocator 或 Meta 树。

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

#### NFS root、name 与 full_name 的语义定位

| 层次 | 字段 / 概念 | NFS root 取值 | 用途 |
|---|---|---|---|
| 展示名 | `meta_node.name` | 引擎实例名称 | 资源树结构 root 的标题 |
| 语义路径 | `meta_node.full_name` | `""` | 资源定位、指纹、扫描、预览、Transfer meta 扫描 |
| Meta 树结构 | `meta_node.path` | node id 链 | 表达父子节点关系，不是存储路径 |
| 底层物理路径 | NFS plugin 内部路径 | `/` | 传给 NFS client 的真实文件系统路径 |

NFS 必建显式 `node_type=root`，数据库与 Manager 树都保留。`meta_node.attributes.catalog.native_name="/"` 供选择器表达挂载根。MinIO 的 `addp` bucket 与 PG 的 `public` schema 属业务节点，名称即路径起点。NFS 根标题如 `Business NFS` 不进路径。

`README.md` 的 `node_id` 指向根，`shp/a3.shp` 指向 `shp` 目录。`.` 仅可用于底层 API，禁止写入 EngineCatalogPath、`full_name`、ResourceLocator 或 Transfer 任务 JSON。

### 关系型数据库（PostgreSQL / MySQL / OceanBase / TiDB / Doris / ClickHouse）

`server(root)` 下按原生术语展示 schema 或 database，再挂表与视图，如 `public.users` 和 `analytics.orders`。相同层级与协议不改变引擎身份。

- OceanBase MySQL 模式登记 `engine_type=oceanbase`，保留 `user@tenant`。
- TiDB 登记 `engine_type=tidb`，不得由 MySQL 兼容推断 replication、CDC、分区变化应用或空间能力。

Oracle 使用与 PostgreSQL 相同的结构层级 `server(root) -> schema -> table/view/materialized_view`。`service_name` 是 Engine 连接身份字段，不进入 catalog path；schema 名和对象名保留 Oracle catalog 返回的原始大小写，`full_name` 固定为 `schema.object`。`MDSYS.SDO_GEOMETRY` 是表字段类型事实，随表的 SpatialInfo 与标准 EWKB 行值读取能力暴露，不改变 catalog leaf 层级；synonym、ArcGIS SDE 内部对象和 CDC capture resource 仍不投影为普通 catalog leaf。

系统 schema/database（如 `pg_catalog`、`information_schema`、`mysql`）由插件过滤，不进入元数据树。

### Branch/Leaf 型引擎（MongoDB / Neo4j）

`server(root) → database → collection／graph`。database 独立展示，可按库触发扫描。

### 消息系统（Kafka）

`service(root) → topic`。topic 可选。partition 数、leader、副本、ISR 与 offset 范围仅属实时事实和诊断，不建分区节点或数据项。
topic 是可选择 leaf。partition 数量、leader、副本、ISR 和 offset 范围属于实时 topic facts / diagnostics，不创建 partition `meta_node` 或 `meta_item`。

---

## 四、ResourceLocator 路径规则

按 ResourceLocator、扫描行为和 full_name 核对资源身份。

<a id="addp-infra-locator-与业务-resourcelocator-的边界"></a>[资源定位与扫描路径](资源定位与扫描路径.md) · <a id="kafka-扫描流程"></a><a id="mongodb--neo4j-扫描流程"></a><a id="关系型数据库扫描流程"></a><a id="对象存储扫描流程"></a><a id="nfs-扫描流程"></a><a id="扫描触发粒度"></a><a id="五扫描行为规范"></a>[五、扫描行为规范](资源定位与扫描路径.md#五扫描行为规范) · <a id="whole-范围根的持久归属与名称"></a><a id="六full_name-自动计算规则"></a>[六、full_name 自动计算规则](资源定位与扫描路径.md#六full_name-自动计算规则)

## 七、对象存储与文件系统模型边界

两者共用[显性结构根](#引擎目录根与业务路径)，可复用内容流、MIME 推断、格式解析与 preview composer，不能共用 Engine Catalog Model 或路径拼装。

| 模型 | 业务路径 | 层级含义 |
| --- | --- | --- |
| MinIO／S3 | `bucket → prefix* → object` | bucket 可多个且进入 `full_name`。prefix 可仅是 key 前缀。 |
| NFS／本地 FS | `root → directory* → file` | 目录为实体。NFS 自挂载根内起算，省略结构根。Linux／macOS 本地文件系统同样须建根节点容纳根下文件，展示名另定。 |

## FTP 账号根路径契约

FTP／显式 FTPS 使用文件系统 `root -> directory* -> file` 模型。根固定为服务端账号看到的 `/`，对应 NFS 挂载导出目录后取得的根；`full_name=""`。业务文件 `examples/客户 中文%.csv` 的路径不包含服务端账号物理主目录，不提供客户端 `root_path`，不以 CWD 或字符串前缀模拟服务端根隔离。服务端必须为账号设置所需只读权限和主目录／chroot，需要隔离子目录时由服务端配置独立账号。

原生 FTP 服务可能在返回 MLST 前解引用软链接。客户端必须拒绝协议明确公布的链接、未知／缺失类型与非法路径，不能承诺识别服务端没有公布的原生软链接。Catalog、Facts、下载与范围读取共用相同账号和相对路径；普通 FTP 和显式 FTPS 不改变目录身份或内容格式。

## HDFS 路径目标契约

限 Simple 只读插件、Business 样例及同一普通 User 的 Meta 扫描、Manager 预览与 Develop Spark 工作流。[T2 与 Hosted T4 记录](testing/验收证据索引.md#addp-验收证据索引)与[产品容器入口、PG 结果发布][doc1]分验，旧失败不代表当前阻断。

`engine_type=hdfs`、`engine_family=file`，复用 `FileCatalogModel` 和 Catalog／Content Provider。CSV、JSON、Parquet 等用原探测解析，不增数据类型。

- 每个 Engine Instance 绑定一个管理根目录。WebHDFS 端点、原生 HDFS RPC 地址或 nameservice、管理根目录和认证配置属于连接事实，不进入 `full_name`、ResourceLocator 或指纹输入。
- 根下可直接挂文件。管理根 `/addp` 内的 `/addp/samples/orders.parquet` 使用原名，`full_name` 和 locator 业务路径均为 `samples/orders.parquet`，`item_type=file`。
- 列举、解析、事实与读取共用边界。仅纳入已核目录与普通文件，拒穿越，不把符号链接当文件或递归目录。
- 管理根目录是平台资源命名空间边界，不能替代引擎原生认证、权限或集群网络隔离。

WebHDFS `LISTSTATUS_BATCH` 分页使用固定 Hadoop 3.5.0 实际协议字段 `startafter`，不同时发送 `startAfter` 别名。跨页校验归入独占 HDFS T2；不能因默认小样本恰好一页而省略分页契约。具体协议实现与测试入口见[引擎插件规范](addp引擎插件接口规范.md)及[HDFS/Spark 标准验证][doc1]。

Meta／Manager 走 WebHDFS 目录事实与有界读取，Spark 用原生客户端，共用同一 HDFS 实例，计算集群另选。Develop 按已授权并实时核验的 locator 与连接派生 URI、Hadoop 配置和身份，任务不存物理路径、连接或凭据。

Simple 仅供开发实验，`user.name` 不提供安全认证。部署用 `HADOOP_USER_NAME` 固定应用用户，Driver、Executor 和 HDFS 连接须一致，错配拒绝，共享会话禁按资源切换全局用户。读取不证明写回、Kerberos、HA、YARN 或 MapReduce。

Spark 原生通道消费精确文件资源，不把 locator 文件名解释为 Hadoop glob 表达式。首版对包含 `*?[]{}\` 的物理路径拒绝 Spark 消费，不能扩大已授权源文件的读取集合；WebHDFS Catalog/Content 的原始名称读取不因此改用通配符。URI 由 Develop 编码一次，Spark 适配器在校验管理根和 RPC authority 后解码一次，再传给 Hadoop `Path(String)`，防止空格、Unicode、百分号被重复编码。

验收必须分别证明 WebHDFS 的目录、状态、有界读取，以及 Spark Driver/Executor 到 NameNode 和 DataNode 的真实连接。Spark 必须在真实 Worker 上读取 CSV、JSON、Parquet 并执行聚合校验；只构造 DataFrame、使用 `local[*]` 或只打开 Web 页面都不能计为分布式读取通过。参考 [WebHDFS 官方协议](https://hadoop.apache.org/docs/r3.5.0/hadoop-project-dist/hadoop-hdfs/WebHDFS.html) 与 [Spark Hadoop 配置说明](https://downloads.apache.org/spark/docs/3.5.0/configuration.html#inheriting-hadoop-cluster-configuration)。

## Redis 键值数据集路径

Redis 的逻辑数据库由 Engine Instance 连接配置固定。唯一目录模型为 `server -> keyspace`，业务 path、name 和 full_name 固定为 `keyspace`；数据库编号不进入路径。资源树将其显示为键值数据集，数据库编号由实时事实展示。ResourceLocator 使用 `type=keyspace` 与数据集 item_id，指纹使用 engine ID 与 `keyspace`。空数据库也有同一数据集身份。

`meta_item.item_type=keyspace`、`attributes.item.layout=single`、`attributes.item.data_type=key_value`。单个 key 是数据集内容，不再作为目录叶子或 Meta item；完整重扫成功后移除旧 key item，不保留旧 locator 路线。原始键通过 `k:<无填充 Base64URL>` 内容令牌寻址，空 key 为 `k:`；该令牌不进入 ResourceLocator、full_name 或指纹。内容键预算为 64 KiB，超过预算明确失败，冒号和任意二进制字节不产生目录层级。

重扫和跨 Console／Manager 跳转须保持数据集 item_id 与指纹。

## Elasticsearch 索引路径

Elasticsearch 使用 `service(root) -> index(leaf)`，root 的 `full_name` 为空；index 的 `full_name` 等于完整索引名。索引名中的 `.` 不分层，ResourceLocator 只有一个业务路径段，例如 `addp://engine/31/path/orders.v1?type=index`。连接端点和认证主体属于 ConnectionSpec，不进入数据路径。首版只列出当前身份可见的普通、打开、非隐藏索引；别名、data stream、隐藏/系统索引不投影为普通索引。解析明确的 index 路径必须验证它是具体索引，不允许别名或通配符扩大读取范围。

## FalkorDB 业务图引擎

`falkordb` 使用 `server(root) -> graph` 目录。一个 Engine Instance 的 `database` 固定一个 Redis 逻辑数据库，属于连接身份，不进入业务路径；原生 graph key 是图 leaf 的名称，`full_name` 为完整 graph key，不附加虚构的 database 或 graph 后缀。GRAPH.LIST 来自原生全局图注册表，目录必须对名称去重，并在连接指定的逻辑数据库中用 TYPE 确认 key 为 graphdata 后返回；其他数据库的图或当前数据库的同名非图 key 不进入目录。TYPE 的权限或连接错误明确失败，不作为不存在忽略。ResolvePath 同样精确验证目标 key 的 graph 原生类型；不存在或无权限明确失败，不创建图。不同 graph key 分别生成 DataItem 指纹，label、relationship type 和 endpoint pattern 只作为 graph facts。

graph key 作为一个完整业务路径段处理，其中的点号和斜杠（包括首尾斜杠）不分层、不裁剪；`/graph/`、`graph` 和 `/` 是不同图名。Meta 直接叶子扫描与保护目标统一复用 `DataItemIdentityFromCatalogPath` 生成 `full_name` 和指纹，不用 `StringPath()` 的路径展示结果生成身份。

业务实例与 Ontology 私有 Infra 分离：System 注册使用用户提供的业务连接；不读取 `INFRA_FALKORDB_*`，不枚举或改写 Ontology 投影。正式图查询必须指定 graph leaf 的 EngineCatalogPath，不能静默选择某个图。

[doc1]: ../../engines/spark-workflow/README.md#运行测试
