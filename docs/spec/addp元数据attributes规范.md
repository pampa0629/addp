# ADDP 元数据 attributes 规范

本文定义 `meta_item.attributes` 和 `meta_node.attributes` 的标准分区、唯一事实源和扩展命名空间规则。概念边界以 [ADDP 数据项体系图](../concepts/addp数据项体系图.md) 和 [ADDP 数据类型和格式体系图](../concepts/addp数据类型和格式体系图.md) 为准。扫描深度和刷新机制见 [ADDP 元数据扫描机制规范](addp元数据扫描机制规范.md)。

## meta_item.attributes 目标结构

`meta_item.attributes` 采用“受控核心 + 开放能力”：

```json
{
  "schema_version": 1,
  "storage": {},
  "item": {},
  "type_info": {},
  "format_info": {},
  "access_index": {},
  "capabilities": {}
}
```

顶层只允许长期保留：

- `schema_version`
- `storage`
- `item`
- `type_info`
- `format_info`
- `access_index`
- `capabilities`

Manager infra 中的 GLB、3D Tiles、S3M、COPC、KSplat、COG 等快显结果不是 data item，不写入源 item 或虚构目标 item 的 attributes。源 item、源指纹、目标格式、任务、execution 与快显结果的关系由 Manager 对应结果表显式保存；不得通过输出目录名推断。Develop 工作流写入业务存储并经 Meta 扫描形成的目标才是派生 data item，其 attributes 仍只描述该目标 item 自身的标准事实。

Manager infra 中的 PMTiles 快显缓存同样不是 data item。只有通过 `vector_tile_set_generation` 原子写入 Business 存储、校验完成并经 Meta 扫描后，才形成 `data_type=media + format=pmtiles + layout=single` 的业务 data item。

旧 attributes 字段、旧分区和平铺字段不保留兼容读取或兼容写入。旧数据应删除后重新 meta 扫描生成新结构；仍依赖旧结构的代码应尽早暴露并修正。

空分区不落库：`storage`、`type_info`、`format_info`、`access_index`、`capabilities` 等标准分区只有在包含实际事实时才写入。空对象、空字符串和只包含空对象的命名空间应在 normalizer 中删除。空数组可以作为显式事实保留，例如 `type_info.container.children: []` 表示容器已解析但没有子项。

## meta_node.attributes 目标结构

`meta_node.attributes` 只表达 catalog branch 的结构和低成本范围事实，不复用 `meta_item.attributes` 的 item / type_info / format_info / access_index / capabilities 分区：

```json
{
  "schema_version": 1,
  "catalog": {},
  "storage": {}
}
```

顶层只允许长期保留：

- `schema_version`
- `catalog`
- `storage`

分区职责：

| 分区 | 回答的问题 | 示例 |
|---|---|---|
| `catalog` | 这个 node 在 catalog 树中的结构事实是什么 | root_term、native_name、display_name_source |
| `storage` | 这个 branch 对应的低成本存储范围是什么 | bucket、path |

`meta_node.attributes` 不表达 data item 语义，不写入 `item`、`type_info`、`format_info`、`access_index` 或 `capabilities`。node 的 `scan_status`、`scanned_depth`、`scanned_at` 是 `meta_node` 表字段；API 的 `item_count`、`total_size_bytes` 由 Meta 查询层按当前有效子树和 item 记录聚合，不持久化，也不写入 attributes。统计口径见《addp元数据扫描机制规范》的“节点统计的唯一事实来源”。历史裸 `bucket` / `path` 字段不保留兼容读取或兼容写入；旧数据应重新扫描生成新结构。

## 术语统一

按[分区职责](#分区职责)写入。资源树的 `item_count` 只表示 Node 查询聚合，MetaItem 与其展示适配不得携带此字段。记录数、容器内部结构数均不代表树子节点数。见[资源树投影](addp元数据扫描机制规范.md#资源树投影的身份与展开边界)。

`schema` 不作为通用分区名。表格型数据的字段、主键、行数应进入 `type_info.table`；索引摘要进入 `capabilities.indexing`。

Iceberg 深扫的 `type_info.table.fields[].iceberg` 记录保护所需的原生复合身份。
`table_uuid` 必须等于本表的 UUID，`field_id` 取自同次 Catalog 响应中当前 schema 的顶层字段 ID，须为正数且表内唯一。不得从显示顺序、名称或其他版本推算身份。

## 唯一事实源

| 信息 | 唯一事实源 / 规范存储点 | 说明 |
|---|---|---|
| item 主键 | `meta_item.id` | 不进入 attributes |
| 租户、引擎、节点归属 | `tenant_id`、`engine_id`、`node_id` | attributes 不重复表达关系归属 |
| item 类型表字段 | `meta_item.item_type` | 引擎 catalog / 路径模型的原生叶子类型，路由基础列，不写入 attributes；不等同于 `item.data_type` |
| 名称和逻辑全名 | `meta_item.name`、`full_name` | 不写入 attributes |
| 资源定位符 | `locator` / `ResourceLocator` | 不是 attributes 标准事实。定位符由 `engine_id`、`item_type`、`full_name` 等事实派生，写入搜索索引或 DTO 即可，不作为持久 attributes 存储。 |
| fingerprint | `meta_item.fingerprint` | 不写入 attributes |
| 大小 | `meta_item.size_bytes` + `attributes.storage.total_size` | 表列用于列表和排序，attributes 保存源存储视角 |
| 修改时间 | `meta_item.data_updated_at` + `attributes.storage.last_modified_at` | `scanned_at` 不进入 attributes |
| data item 核心语义 | `attributes.item` | layout、data_type、format、refs、file_count、scope_exclusive、claim_policy |
| 类型信息 | `attributes.type_info.<data_type>` | table、document、media、container、graph、cad、model_3d、point_cloud、gaussian_splat 等通用类型信息 |
| 格式信息 | `attributes.format_info.<format>` | 具体文件格式私有信息 |
| 访问定位索引 | `attributes.access_index.<data_type>` | 面向内容读取优化的索引，例如 table 稀疏行索引 |
| 横切能力 | `attributes.capabilities.<capability>` | spatial、temporal、statistics、extraction、semantic、partitioning、indexing |

同一事实只能有一个规范存储点，不允许双写旧字段和新字段。

`meta_item.item_type` 必须跟随所属引擎的稳定 catalog leaf 术语：对象存储为 `object`，文件系统为 `file`，关系型数据库为 `table` / `view`，MongoDB 为 `collection`，Neo4j 为 `graph`，业务 Kafka 为 `topic`。内容可读成表格、文档、媒体或容器时，只更新 `attributes.item.data_type`、`attributes.item.format`、`type_info`、`format_info` 和 `capabilities`，不得反向改写 `meta_item.item_type`。

Kafka topic 第一版 basic scan 只保存 item identity，`attributes.item.data_type=unknown`；Meta 不读取消息、不采样 JSON schema，也不创建 partition item。partition count、leader、replica、ISR 和 offset range 属于实时 topic facts / runtime diagnostics；在正式定义持久化结构前不得写入 attributes 顶层、`type_info` 或 `capabilities` 兜底字段。

## 分区职责

各分区只由 Meta normalizer 写入，来源职责如下。空分区不落库，历史平铺字段不保留兼容读写。

| 分区 | 主要来源 | 持久事实 |
|---|---|---|
| `storage` | 引擎抽象层、catalog、对象枚举 | `physical_path`、bucket、path、MIME、ETag、修改时间、大小。 |
| `item` | Meta 扫描与 item normalizer | layout、data_type、format、refs、file_count、scope_exclusive、claim_policy。 |
| `type_info` | 数据库 metadata、format provider、采样器 | table、document、media、container、graph、CAD、3D、点云和 Gaussian Splat 的通用结构事实。 |
| `format_info` | format plugin/provider | CSV、Shapefile、JSON、SQLite、TIFF 等格式私有事实。 |
| `access_index` | format plugin／reader | 面向内容窗口的读取索引，不承载字段或行数。 |
| `capabilities` | engine／format provider、扫描事实 | spatial、temporal、statistics、extraction、semantic、constraints、partitioning、indexing 等横切能力。 |

扩展名只能提供基础 MIME，不能代替实测编码。CSV／TSV 编码写入 `format_info.<format>.encoding`。`common/datatype` 是 type info、字段类型、空间事实和访问索引的代码事实源，attributes 是其落库模型；datatype 包不解释 attributes 路径语义，Meta normalizer 负责分区映射。

原生复合表由 Provider 在 `TableInfo.Native["scope_format"]` 声明，Meta 同时写入 `type_info.table.native.scope_format`、`item.layout=whole` 和 `item.data_type=table`，三者必须一致。单表与整项变化须更新布局和标记，恢复独立表时清除旧整项标记。对应的 payload 落点如下：

| 输入结构 | attributes 落点 |
|---|---|
| `datatype.TableInfo`、`DocumentInfo`、`MediaInfo`、`ContainerInfo`、`GraphInfo` | `type_info.table`、`document`、`media`、`container`、`graph` |
| `datatype.CADInfo`、`Model3DInfo`、`PointCloudInfo`、`GaussianSplatInfo` | 对应 `type_info.cad`、`model_3d`、`point_cloud`、`gaussian_splat` |
| `datatype.SpatialInfo` | `capabilities.spatial` |
| `datatype.AccessIndex` | `access_index.<data_type>` |

`SpatialInfo`、`AccessIndex` 和 `format_info` 不是 `TableInfo` 的组成部分，Provider 同时返回时仍交给 Meta normalizer 分别写入。`type_info.file` 不存在，无法识别内容语义时 `item.data_type=unknown`。

### TIFF 组件内容版本

TIFF 外置掩膜（主文件完整路径加 `.msk`）使用可选 `mask` 角色，与 PAM 一样仅在扫描实际存在时登记。缺少外置掩膜不改变主文件的 TIFF 格式身份；存在时与主文件共同构成 multi，并影响有效像元范围。登记后的掩膜必须完整参与授权、组件版本及读取，缺失或变化须刷新 Meta 后重新核验，不能忽略掩膜继续计算。

TIFF 主文件必须存在且是唯一必需主项。Meta 依据格式插件的关联规则，登记本次实际扫描到的世界文件、坐标参考、头文件、辅助元数据、overview 等辅助成员；未发现的可选成员不登记。只有主文件时为 `layout=single`，存在任意辅助成员时为 `layout=multi`，成员数量不固定为两项或四项。授权、版本校验及读取消费同一完整 DataItem，不按消费能力删减已登记成员。已登记成员读取时缺失须报告源组成变化，由 Meta 刷新后重新核验；不得临时降为 single。辅助文件可选不代表其不影响空间能力，缺少定位事实时保持未知。Meta 写入 `item.refs` 时，每个成员都必须保留布尔型 `required`，可选成员显式写 `false`，不能因值为假而省略成未知事实；授权投影不把缺失字段推断为可选，已有不完整快照通过正常扫描重建，不在读取端补造。

TIFF 的 deep 媒体描述沿同一格式插件读取主流及 Meta 已识别的明确 refs，不枚举兄弟文件、不按后缀探测未登记依赖。格式层通过 `MultiMediaInfoProvider.DescribeMultiMedia` 返回媒体、空间及格式事实，Meta 仍是 attributes 的唯一写入方；single 继续由同一插件的单流描述提供事实。主文件完整路径加 `.aux.xml` 的 PAM 中 `PAMDataset/SRS` 与 `GeoTransform`、TIFF 内嵌定位、世界文件按各自事实独立取最高优先级：PAM 优先于内嵌事实，世界文件只补足尚缺失的网格。已登记的 `.tfw`、`.tifw`、`.wld` 按此顺序选取世界文件，不依赖 refs 顺序；六参数中的原点是首像元中心，转换至像元外边界，并以四个角计算含旋转的包围盒。PAM GeoTransform 是六个逗号分隔的仿射参数，直接使用外边界原点。定义参见 [GDAL GeoTIFF 定位优先级](https://gdal.org/en/stable/drivers/raster/gtiff.html#georeferencing) 与 [世界文件参数](https://gdal.org/en/stable/drivers/raster/wld.html)。

该提取不补默认 CRS、不从经纬度样式猜测坐标系，也不把缺少辅助文件当作错误；未登记的可选成员不存在时仍可描述主 TIFF。已登记且参与定位描述的文件读取失败、非法 XML／受支持字段、非有限或退化仿射参数、超出读取预算时，描述返回错误，不发布部分空间快照。PAM 限 1 MiB、每份世界文件限 4 KiB，不读取像元、不跟随 XML 中的文件或网络引用。当前只提取上述 PAM 与世界文件定位；HDR、PRJ、MSK、overview 仍保留完整组成、授权和版本，但不据其内容另行猜测空间事实。CRS 文本复用共享解析器，不能取得可靠 SRID 时保留 WKT 定义，来源为 `sidecar_pam`。成功刷新整体替换媒体、空间及 TIFF 格式命名空间，移除辅助定位后须清除旧事实；COG 布局提示独立于定位，不为开放生成而修改源 profile。

TIFF 的深度扫描在 `storage.content_versions` 保存当前 DataItem 的完整组件内容版本。数组按精确 `path` 升序排列，每项为 `{path, size_bytes, sha256}`，`sha256` 是该组件原字节的 64 位小写十六进制 SHA-256。单文件 TIFF 记录主文件一项，多文件 TIFF 记录 Meta 已提交的主文件和全部 `item.refs`，路径集合必须精确相等。扫描只读取正式组件，不重新枚举目录寻找依赖。PAM 仍保留扫描所得的可选角色，但已登记的文件缺失时本次深扫失败，不提交部分版本。

`item.refs` 表达组成，`storage.content_versions` 表达这些组件在本次深扫中的内容版本。内容变化不改写 DataItem 稳定指纹，也不把内容版本当成授权回执。TIFF 使用这一版本数组，删除同一 TIFF 上旧的 `storage.content_hash/content_hash_algorithm`，消费者缺少完整版本时要求深度刷新，不读取旧字段兜底。basic 扫描不计算内容哈希；组成变化时不得保留与新路径集合不一致的版本数组。其他格式的既有哈希契约保持各自规则。

SuperMap 工作空间是单文件文档，深扫沿用 `storage.content_hash` 和 `storage.content_hash_algorithm=sha256`。多文件 UDB 的深扫按 `storage.content_versions` 记录同一数据项内 UDB、UDD 两个成员的精确路径、字节数和 SHA-256。任一成员读取失败，整组不提交。单独替换属性文件也会改变来源版本。服务发布还须核对所选地图与受管数据项的关系，并在发布时检查发布人的当前权限。

SMWU 的 NFS 深扫在 `format_info.smwu.maps` 保存地图名及其直接 UDB 图层引用。来源以同一引擎中的数据项指纹及引擎根目录相对路径 `catalog_path`、工作空间内的别名、数据集名和只读连接标志表示。运行时只向 Meta 返回被选图层引用的本地 UDB 定位事实。未知图层或超出受管范围的引用使该地图的依赖不可确定。基本扫描不推断地图引用，深扫解析失败不提交新版本。当前数据项的存在、版本和发布人的读取权在发布时另行核验。

用户查询可见的 SMWU 数据项时，结构投影以 `format_info.smwu.map_names` 返回深扫识别的地图名称，按名称排序。图层、来源别名、路径、指纹及解析状态仅留在受控机器事实中。Service 的定义编辑页使用地图名称，实际发布读取机器事实并核验所选地图的来源读权。

Manager 的 TIFF COG 执行配置冻结这组组件版本，并纳入既有配置摘要。实际读取逐组件核对原字节大小和哈希，COG 元数据记录同一版本组。读取既有 COG 时，必须核对当前 Meta 已提交的完整版本组，并取得当前源授权，版本变化后要求重新生成。源实际字节与扫描版本的核对由生成时的源读取完成。能力判断、源版本和当前授权分别核验，不能由其中一项推定其他项成立。

## 写入规则

1. `meta` 在落库前通过统一 normalizer 生成 attributes，并对平台核心字段拥有最终裁决权。
2. 引擎抽象层只提供资源位置、catalog 和基础存储属性，不直接决定 `data_type` 或 `layout`。
3. data item 的 content 内容布局、识别逻辑、claims、exclusive、`refs`、`meta_item.full_name` 决策见 [ADDP 数据项探测器规范](addp数据项探测器规范.md)；本规范只定义这些结果如何进入 `attributes.item` 和相关分区。
4. `common/format` 只提供文件格式枚举、格式识别、format plugin、info provider、content reader、reader / writer 和 analyzer 等格式能力，不直接决定 meta item 如何归并，也不绕过 Meta normalizer 写最终 attributes。通用 data type / type info / field type 结构归属 `common/datatype`。
5. `common/jsonmap` 只作为 decoded JSON map 的通用读写 helper，不承载 attributes 规范语义；不得再使用 `common/attributes` 作为 attributes 规范包占位。
6. 第三方插件不得直接写入平台保留字段，只能返回候选识别信息和命名空间扩展。
7. 容器内部 table、sheet、layer、文件默认写入 `type_info.container.children`；未形成规范前不得自动展开为独立 meta item。
8. 空间、时间、统计、提取、语义、分区、索引等不应进入 `data_type` 或 `format_info`，应作为横切能力写入 `capabilities`。
9. `meta_item.full_name` 是 data item 在引擎内的唯一逻辑标识和定位事实源。attributes 不再定义通用 `entry_path` 字段。
10. 对 `layout=multi` 的 item，primary content 应直接作为 `meta_item.full_name`，related refs 写入 `item.refs`。
11. 对 `layout=whole` 的 item，whole scope 根范围应直接作为 `meta_item.full_name`，并在 `item.scope_exclusive=true`、`item.claim_policy=whole_scope` 中表达独占语义。
12. `locator` 不作为 attributes 标准分区写入。定位事实由 `meta_item.full_name`、`meta_item.item_type` 和搜索/DTO 层派生，不在 attributes 中重复保存。
13. `access_index` 是读取优化信息，不是 data type info，也不是 format 私有信息。索引必须能通过源对象大小、etag、mtime 或 fingerprint 等事实判断是否仍适用于当前资源；资源变化后应重建，不得继续复用旧索引。对于 multi-ref 格式，`access_index.source` 允许记录 ref 级事实（如 `refs`、`ref_count`、`index_format`），用于重建、失效判断和调试，但不应把格式私有语义写成新的顶层分区。
14. `SpatialInfo`、`AccessIndex`、`format_info` 不是 `TableInfo` 的组成部分。provider 如果一次解析同时得到这些事实，应作为同级结果交给 Meta normalizer，分别写入 `capabilities.spatial`、`access_index.<data_type>` 和 `format_info.<format>`。
15. attributes 写入受 `scan_depth` 约束。`basic` 写入身份、存储和轻量 item 组成事实，包括为确定边界而进行的有上限 manifest／header 结构识别；规则与支持状态见[元数据扫描机制规范](addp元数据扫描机制规范.md#basic-扫描)。来自 `EngineCatalogEntry` 或只读 database catalog / system table 的低成本 `estimated_row_count`、`size_bytes` 可在 basic 写入。字段、主键、索引、容器 children、`access_index`、内容增强的 `format_info`、横切能力以及需要执行 `COUNT(*)`、全量扫描或统计刷新的高成本统计由 `deep` 写入。授权资源描述是读取这些标准事实形成的最小运行时投影，其查询状态、观察时间和边界摘要不另存 attributes；事实不足时不补造完整状态。

## access_index 结构约定

`access_index` 按数据类型分区。当前标准化 `table` 的稀疏行索引：

```json
{
  "access_index": {
    "table": {
      "kind": "sparse_row_index",
      "data_type": "table",
      "format": "csv",
      "unit": "row",
      "offset_unit": "byte",
      "step": 5000,
      "row_count": 73090,
      "header_bytes": 27,
      "source": {
        "size_bytes": 83886080,
        "etag": "..."
      },
      "anchors": [
        { "row": 0, "byte_offset": 27 },
        { "row": 5000, "byte_offset": 570122 }
      ]
    }
  }
}
```

字段规则：

| 字段 | 规则 |
|---|---|
| `kind` | 索引类型。表格稀疏行索引固定为 `sparse_row_index`。 |
| `unit` | 逻辑定位单位。表格采样固定为 `row`。 |
| `offset_unit` | 物理读取偏移单位。对象存储 range reader 使用 `byte`。 |
| `anchors` | 稀疏锚点。`row` 为数据行号，从 0 开始；`byte_offset` 为该行起始字节偏移。 |
| `header_bytes` | 表头结束后的字节偏移；对 CSV 等有表头格式，通常也是 row 0 的 byte offset。 |
| `source` | 索引绑定的源对象事实。能获取 size、etag、last_modified_at、fingerprint 时应写入。 |

`access_index` 只描述如何更快定位内容窗口，不描述字段、行数等类型事实。字段和总行数仍写入 `type_info.table.fields` 与 `type_info.table.row_count`。

## type_info 结构约定

按 DataItem 类型查字段、结构与写入限制。

[元数据类型事实](元数据类型事实.md)

## format_info 命名空间

格式专属描述归 format_info，跨格式的空间、时间和提取能力归 capabilities。

<a id="format_infopmtiles"></a><a id="format_inforaster_mosaic"></a><a id="format_infojpeg2000"></a><a id="format_infoimg"></a><a id="format_infotiff"></a><a id="format_infojpeg"></a>[格式私有事实与横切能力](格式私有事实与横切能力.md) · <a id="capabilitiesspatial-最小结构"></a><a id="capabilities-命名空间"></a>[capabilities 命名空间](格式私有事实与横切能力.md#capabilities-命名空间)

## 冲突处理

如果多个来源提供同名或同义信息，按以下优先级处理：

1. `meta` normalizer 对平台核心字段拥有最终裁决权。
2. item 识别结果优先于单个 parser 的局部猜测。
3. 显式 parser 输出优先于仅基于扩展名或 MIME 的推断。
4. 第三方私有扩展不能覆盖平台标准字段。
5. 冲突信息可以保留在合规私有命名空间中，但不能影响核心路由，除非经过标准化。

## 消费规则

Manager、Transfer、Asset 和搜索等消费者按[分区职责](#分区职责)读取。平台行为只依赖 `storage`、`item`、`type_info`、`format_info` 和平台标准 `capabilities`。

- 私有格式信息默认只供展示、诊断或插件自身使用。Manager 不能按任意自定义键选择内容路由。
- 搜索可索引私有格式信息和横切能力，应记录来源及字段命名空间。

**空间能力消费**

- `capabilities.spatial.srid`、`geometry_columns[].srid`、`crs_ref`、`crs_definitions`、`extent` 是空间事实，不表示 ADDP 核心后端具备通用 CRS transform 能力。
- `capabilities.spatial.extent` 必须与当前空间对象或 primary geometry column 的原生 CRS 一致；平台标准 attributes 不支持在 `capabilities.spatial` 内记录与源 CRS 不一致的派生 extent。
- Manager 普通空间预览只返回源坐标 geometry 表达和 CRS 元数据；不得为了普通预览隐式调用后端 PROJ 或 PostGIS `ST_Transform` 转成 WGS84。
- `srid=0` 且 `crs_ref` / `crs_definitions` 缺失时必须按 `unknown_crs` 处理，不得默认解释为 `EPSG:4326`。如果 `srid=0` 但存在有效 `crs_ref` 和 CRS 定义，表示“无数字 SRID 但 CRS 已知”。
- `OGC:CRS84` 表示 WGS84 基准、经度在前纬度在后的二维坐标；它是已知标准 CRS，数字 `srid` 留空，无需重复保存内置定义。GeoJSON 显式 `OGC:CRS84`、`urn:ogc:def:crs:OGC::CRS84`、`urn:ogc:def:crs:OGC:1.3:CRS84` 和 `http://www.opengis.net/def/crs/OGC/1.3/CRS84` 统一为该身份，原声明保留在 `format_info.geojson.crs`。不得仅因 WGS84 基准相同将其改名为 EPSG:4326，也不得由经纬范围推断一个未识别的显式 CRS；CRS84h 等其他身份不在本规则内。参考 [RFC 7946 §4](https://www.rfc-editor.org/rfc/rfc7946.html#section-4)。
- 如果某条路径已经由具体引擎能力完成转换，例如 MVT / 矢量物化视图，应在该路径响应中明确 `target_srid`、`transform_status=engine_transformed` 和 `transform_engine`；该事实不得反向改写源数据的 `capabilities.spatial`。

## Redis 键值数据集身份

Redis keyspace 保存 `item.layout=single` 和 `item.data_type=key_value` 以及数据集身份列。数据库编号由实时 KeyspaceFacts 表达，不重复持久化连接配置。string/hash/list/set/zset/stream 是内容值结构；键名、长度、样本和 TTL 通过有预算的 KeyValueReadableProvider 实时读取，不建立逐 key item，不持久化动态计数、值样本或递减 TTL，不伪造 table 字段或行数。

## Elasticsearch Mapping 字段事实

Elasticsearch index 的 `item_type=index`，记录集合消费语义写入 `item.data_type=table`，字段写入 `type_info.table.fields`。Mapping 的 object/nested 原生类型、子字段路径及 multi-field 的原生关联由`TableInfo.Native.mapping` 承载，multi-field 不是 `_source` 的新增属性。Mapping 的紧凑来源事实保留于 `type_info.table.native`，其中 `schema_type=mapping`、`is_sampled=false`；它们不是 Manager 剖析结果，也不表示原文档全部字段已声明。精确文档数只在显式请求统计时读取，未知保持缺失。

Mapping 保留原生数值类型，文档解码与大整数输出沿 [Elasticsearch 读取契约](addp引擎插件接口规范.md#文档记录集合的统一读取与-elasticsearch-首版)。
