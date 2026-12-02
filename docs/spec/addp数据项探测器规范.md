# ADDP 数据项探测器规范

本文定义 ADDP 数据项探测器的设计边界、统一入口和格式规则声明方式。术语以 [ADDP 术语表](../concepts/addp术语表.md) 和 [ADDP 数据项体系图](../concepts/addp数据项体系图.md) 为准。

本文是 data item 内容布局识别、claims / exclusive 合并、`refs` 决策和 `FormatRule` 声明的唯一规范来源。扫描深度、覆盖策略、刷新机制和跨模块触发规则见 [ADDP 元数据扫描机制规范](addp元数据扫描机制规范.md)。其他文档如需引用 detector 规则，只保留链接和一句话摘要，不重复展开。

文件系统递归扫描中，祖先与子目录可能返回同一规范数据项。执行计划必须以规范 fingerprint 去重，并将非 whole 数据项交给主文件的实际父目录处理；保留组件认领以阻止后续独立 single 重建。目录识别结果不是独立的计数主体，不能因 resolver 被多次调用而重复增强、持久化、索引或增加计划数量。

## 本文边界

本文只定义 data item 识别和资源认领规则：

| 本文负责 | 不在本文定义 |
|---|---|
| 扫描范围如何解析为 `0..N` 个 data item | `attributes` 的完整 JSON schema |
| `layout`、primary content / ref、related refs 和 whole scope 如何确定 | FormatPlugin、info provider、content reader 的接口形态 |
| `claims`、`exclusive` 如何合并 | contentio.Reader / Writer 与 `[]format.RelatedRef` 的具体接口 |
| `meta_item.name/full_name/item_type` 的来源规则 | Manager 面向前端的 DTO 或 Transfer plan |
| `FormatRule` 如何声明 item 组织规则 | 具体格式的 parser、provider、reader 字段细节 |
| detector 如何裁决 item 边界 | `scan_depth`、`force`、`scanned_depth` 和任务触发策略 |

attributes 写入规则见 [ADDP 元数据 attributes 规范](addp元数据attributes规范.md)，扫描机制见 [ADDP 元数据扫描机制规范](addp元数据扫描机制规范.md)，格式与数据类型能力边界见 [ADDP 数据类型与格式能力规范](addp数据类型与格式能力规范.md)，读取抽象见 [ADDP 内容 I/O 抽象规范](addp内容IO抽象规范.md)。

## 核心结论

detector 不能等同于目录 detector，也不能按单一格式局部修补。detector 是从资源候选集合中识别 `0..N` 个 data item 的统一入口。

detector 只负责回答“哪些资源组成哪些 data item”。它可以给出 `layout`、`data_type`、`format`、primary content / ref 和 related refs，但不得把 node、目录、prefix 或容器内部对象直接等同于独立 meta item，除非规范明确声明。primary content 或 whole scope 根范围应成为 `meta_item.full_name`。

候选集合组织规则可以进入 `common/dataitem` 复用。Meta 仍拥有扫描调度、detector 编排、claims / exclusive 最终合并、`refs` 决策、attributes normalizer 和落库裁决。跨模块需要已入库 item 结果时应通过 Meta Client 消费 meta item，不得绕过 Meta 对外部目录、prefix 或 schema 重新落库。

## 扫描范围不是 item 边界

扫描范围是引擎提供的一批候选资源，例如：

- 文件系统目录下的文件和子目录。
- 对象存储 bucket / prefix 下的对象和子 prefix。
- 数据库 schema 下的表。
- 容器文件内部的表、图层或 sheet。
- API 或模块调用方显式提交的一组 content refs，例如 Transfer 本次写出的 Shapefile refs group。

扫描范围只回答“本轮能看见哪些资源”，不回答“这些资源整体是不是一个 item”。

`catalog_paths` 和 `ref_groups` 都只是组织候选集合的输入形态。前者表示按引擎 catalog path 枚举或定位范围，后者表示一组 content refs 的可见边界；二者都必须进入 Meta detector，由 Meta 统一裁决 data item 边界、claims、exclusive 和落库结果。Transfer、Manager、Asset、Search 等模块不得因为掌握一组 refs 就绕过 Meta 自行生成或合并 `meta_item`。

`catalog_paths`、`ref_groups.path` 以及进入 Meta scan 后的扫描期资源路径必须遵守 [ADDP 存储引擎路径体系规范](addp存储引擎路径体系规范.md) 的路径语义。尤其是对象存储场景：外部 `ref_groups.path` 使用 `bucket/object_key`，但 detector 候选资源进入对象存储资源规划层后应以 bucket 为 root、以 bucket 内 `object_key` 作为资源相对路径；不得把 `bucket/object_key` 再传给只接受 `object_key` 的 catalog mapper。

## 统一入口

新扫描流程必须使用：

```go
ResolveItems(scope) (*DetectionResult, error)
```

`ResolveDirectory` 不再作为新规范接口保留。实现阶段应删除旧调用或改为直接调用 `ResolveItems`，不得继续提供旧扫描语义兜底。

`ResolveItems` 的候选集合组织能力由 `common/dataitem` 承载。Meta 扫描流程必须通过该能力或等价封装识别外部范围内的 data item，并在 Meta 内完成最终裁决和落库。Manager、Transfer、Asset、Search 等模块不得对已入库外部 item 重新做目录级识别，也不得在提交 `ref_groups` 前预先判断 refs 是否构成某个格式的 data item。

Manager 可以在容器预览过程中调用 `common/dataitem` 组织容器内部 child。该结果只服务本次动态预览，用完即弃；不得自动升格为外部 `meta_item`，不得写回父容器 attributes，也不得替代 Meta 对外部资源范围的扫描裁决。

`common/dataitem` 的识别能力不得内置“一层容器”的限制。调用方可以把任意一层可见 content 转成候选集合后反复调用 `ResolveItems`，从而支持 ZIP 中 ZIP、ZIP 中 Shapefile 等多层结构。是否继续深入、深入到几层、是否把结果持久化，属于调用层策略，不属于 `common/dataitem`。

detector 不得通过 common 包级 `init()` 自动注册到全局 registry。Meta 应显式组装 detector 列表并校验其 `FormatRule`，以保证 item 识别流程的所有权清晰可追踪。

## common/dataitem 当前落点

`common/dataitem` 是候选集合组织规则的共享实现层，不是 Meta 落库流程的搬迁。

当前实现已经提供：

1. `Candidate`、`ResolveInput`、`ResolvedItem`、`ResolveResult` 等组织解析模型。
2. `ResolveItems()` 统一执行 multi ref 归并、whole scope 识别和 single fallback。
3. `BuiltinSingleResourceRules()`、`BuiltinMultiRules()`、`BuiltinWholeScopeRules()` 从 `common/format` capability 派生基础规则。
4. `DefaultIgnorePolicy` 过滤空名称、目录项、`.DS_Store` 和 `__MACOSX` 等系统噪声。
5. `ResolvedItem.RelatedRefs()` 将 multi refs 转换为格式层可消费的 `format.RelatedRef`。

`common/dataitem` 不负责扫描调度、递归遍历、任务状态、`meta_item` 落库、fingerprint、node 绑定、attributes normalizer、engine reader 构造、内容读取或 Manager 前端 DTO。Meta 扫描入口负责把 `ResolvedItem` 转成可落库 item；Manager 仅可在容器动态预览中临时消费解析结果。

调用层控制递归与成本。Meta 对外部资源范围调用 `common/dataitem` 后可以落库外层 data item；Manager 在容器预览中调用 `common/dataitem` 后只能返回预览 DTO。其它模块未来如需动态识别 container 内部结构，也应先明确使用场景、成本边界和结果生命周期，再复用该能力。

`common/dataitem` 也可以提供不涉及落库的纯 helper，用于从标准 item attributes 还原 item descriptor、content paths 或 related refs。这类 helper 只能解释已经由 Meta 写入的标准事实，不得访问 engine，不得重新探测格式，也不得扩展 item 边界。对已知 item 的 refresh，应把还原出的 refs / scope 作为 provider 的内容输入；不得把 `refs` 展开成 catalog scan target 后重新发现 item。

```go
type DetectionResult struct {
    Items     []*DetectedItem
    Claims    ResourceClaimSet
    Exclusive bool
}
```

- `Items`：本轮识别出的 data item。
- `Claims`：detector 已认领的源资源路径。已认领资源不再作为普通资源重复落 item。
- `Exclusive`：当前扫描范围整体已被一个 item 认领。仅 `layout=whole` 等明确场景允许使用；该范围内其他资源不得再生成独立 item。

## item 身份规则

detector 必须先确定 data item 边界，再提取类型信息、格式信息和横切能力。`meta_item` 表字段是 item 身份事实源，不得由 parser、provider、reader 或格式私有逻辑任意覆盖。

完整可见文件清单与既有格式规则足以确定的边界，必须在基础识别阶段确定；目录、对象 prefix 和显式 refs 共用此规则，basic / deep 不得仅因读取深度不同产生不同组成的 item。例如 Shapefile 的同级必需与可选 refs 在 basic 即归并，deep 只补充内容事实。2026-10-13 已确认：确需读取 manifest／header 才能确定的身份与组成，也属于有上限的基础结构识别，不再以“必须 deep”作为永久前提；未实现格式不得宣称已支持。读取限制、失败语义及实施状态见[元数据扫描机制规范](addp元数据扫描机制规范.md)。基础识别不能扩大枚举范围；同级 multi 只认领当前目录或显式引用组内的匹配资源，递归观察文件不能使其越过同级边界。

组合 item 成功登记时，须在同一事务按该 item 的精确 claims 删除同 Tenant、Engine、叶子类型的既有独立组件记录，保留 primary 身份及未认领记录；失败不得清理组件。此收敛不依赖 force，不使用父目录或 prefix 的范围删除替代，成功后按被删除组件的 fingerprint 清理搜索投影。已知 item refresh 不重新发现或清理兄弟 item。

| 场景 | `meta_item.name` 来源 | `meta_item.full_name` 来源 | 说明 |
|---|---|---|---|
| `layout=single` 对象 / 文件资源 | 入口资源名，保留扩展名 | 入口资源完整路径 | MinIO / S3 中 `item_type=object`；NFS / 本地文件系统中 `item_type=file` |
| `layout=single` 引擎原生资源 | 引擎原生名称 | 引擎内唯一逻辑全名 | PostgreSQL table、MongoDB collection 等 |
| `layout=multi` | primary content 名，保留扩展名 | primary content 完整路径 | Shapefile 使用 `.shp` 作为 primary content；item_type 仍跟随承载引擎的叶子术语 |
| `layout=whole` | 根目录、prefix、schema 名，或格式规范定义的数据集名 | whole scope 根范围完整路径 | 普通 Parquet 表目录、OSGB Scene 场景目录等 |

规则：

1. primary content 或 whole scope 根范围最终写入 `meta_item.full_name`。
2. attributes 不再定义通用 `entry_path`。
3. `refs` 只表达 multi 的 related refs，或 whole item 的 manifest / 关键入口 ref，不替代 `full_name`，也不保存 whole scope 的全部叶子资源。
4. 容器内部对象默认不生成独立 `meta_item`；只有对应规范明确声明后才可展开。
5. `meta_item.item_type` 跟随引擎 catalog / 路径模型的原生叶子术语，不因 `data_type`、`format` 或 Manager 预览方式改变。
6. 除非经过规范修订，不得改变 `meta_item.name/full_name/item_type` 的来源语义。

### 授权消费的边界事实

DataItem 授权以 detector 确定的身份与组成为资源事实，System 不另行识别 multi／whole，也不复制 detector 的文件判断规则。whole 的 `refs` 仍只记录 manifest／关键入口，不能为了授权改成百万叶子清单；其合法 scope 和格式组成规则约束后续动态成员。普通 node 不是 whole，选中目录做批量授权也不改变该事实。

同一合法 whole 内增加成员是内容更新，不要求 System 为成员逐一授予 Grant。布局重识别、根范围改变或外部引用增加可能改变授权边界，必须交由统一授权链核验，不能因 primary 指纹保留或一次扫描成功而自动继承更大的旧许可。detector 负责事实，不修改 Grant；具体裁决职责与实施状态见[授权上下文规范 5.5.7](addp授权上下文规范.md#557-dataitem-授权的统一目标契约)。

## 已入库 item 的再次消费

已入库 item 是 Meta detector 的裁决结果。Manager、Transfer 和 item refresh 都应消费该结果，而不是重新判断同级资源：

| layout | 消费方式 |
|---|---|
| `single` | 使用 primary content，即 `meta_item.full_name` 或 `attributes.storage.physical_path`。 |
| `multi` | 使用 `attributes.item.refs` 的完整 related refs 集合；`meta_item.full_name` 只表示 primary content。 |
| `whole` | 使用 whole scope 根范围，即 `meta_item.full_name` 或 `attributes.storage.physical_path`。 |

如果 `layout=multi` 的 item 缺失 refs、缺少唯一 primary、或 required refs 不完整，调用方不应尝试在 format provider 内部重新枚举 sibling content 来“修复”。正确做法是回到 node 层重新扫描，让 detector 重新裁决 item 边界和 refs。

item refresh 只允许刷新该 item 自身的 attributes、字段、format info、access index 和横切能力。若 item 本身识别错误，例如 Shapefile 的多个 ref 没有被归并为一个 item，应由 node 扫描重新识别，而不是 item refresh 扩大范围。

## 递归观察资源

`whole` 内容布局 detector 需要递归观察资源时，由扫描入口提供 `RecursiveFiles` / `RecursiveSubdirs`。格式 detector 只消费候选资源，不自行访问存储引擎递归拉取目录。

递归观察资源只表示 detector 可见的候选集合，不改变 item 身份生成规则。

对象扫描仍按直接父 prefix 组织主候选。OBJ 的同目录 MTL 及其声明的子目录 PNG/JPEG，通过本次扫描已观察的同一 bucket 文件集合精确匹配；依赖匹配集合不得作为额外主候选交给普通格式规则，不新增目录枚举或图片内容读取。缺失、跨 bucket 或未被本次范围观察的依赖保持组成不完整。

## detector 分类

| 类别 | 典型来源 | 内容布局 | 独占范围 |
|---|---|---|---|
| Native item detector | 数据库表、动态 schema 记录集合、图整体 | `single` 或引擎规范声明 | 由引擎稳定 catalog 边界决定 |
| Single-resource detector | CSV、PDF、图片、SQLite、Excel、ZIP | `single` | 不独占目录 |
| CAD single-resource detector | DWG | `single` | 不独占目录；Xref 不改变源 DWG item 边界 |
| Sibling multi-resource detector | Shapefile、主文件 + 索引文件 + 元数据文件 | `multi` | 只认领匹配 ref，不独占目录 |
| Whole-scope detector | 普通 Parquet 表目录、OSGB Scene 场景目录、完整数据集 prefix | `whole` | 强匹配时可独占扫描范围 |

容器文件是 `data_type=container`，不是单独内容布局。SQLite、GeoPackage、Excel、ZIP 等通常由 single-resource detector 识别为 `layout=single`、`data_type=container`，内部对象先写入 attributes。

共享扩展名的容器必须先按基础格式形成 single-resource 候选，再由 Meta 深度扫描执行确定性格式精化。`.mdb` 统一先识别为 `format=access`；GDAL PGeo 驱动确认其 ArcGIS 结构后，最终 item 才写为 `format=pgeo`。Runtime 不可用或探测执行失败属于扫描错误，不能静默猜测；确定性返回“不是 PGeo”时保留 `format=access`，不得尝试第二套后缀旁路。

Shapefile 必须归入 sibling multi-resource，不得作为 whole-scope detector。

`mixed_collection` 暂不作为基础 detector 类别。只认领部分资源时使用 `multi`；整体认领时使用 `whole`。未来确实出现无法表达的复杂内容布局，再单独修订规范。

## 识别优先级

统一入口按组织边界风险和资源吞吐影响设置优先级。推荐顺序：

1. Native item：由引擎直接给出边界。
2. Single container resource：先确定容器文件自身 item，内部子对象不自动升格为 meta item。
3. Sibling multi-resource：先归并同级 refs，避免 `.shp` 被当普通文件。
4. Whole-scope：判断当前目录、prefix、schema 或扫描范围是否整体构成 item。
5. Residual single-resource：未被认领的资源按 single item 处理。
6. Recursive children：未被独占的子目录或子 prefix 继续递归。

优先级不是格式优先级。任何 detector 都不得因为格式匹配成功就默认吞掉整个扫描范围。

## FormatRule

格式实现层通过规则声明一次性回答自己的内容布局、数据类型、primary content / ref、related refs 和优先级：

```go
type FormatRule struct {
    Format       string
    DataType     DataType
    Layout Layout
    Priority     int

    Entry           EntryRule
    Refs            *RefRule
    Container       *ContainerRule
    WholeScope      *WholeScopeRule
    RelatedRefSpecs []format.RelatedRefSpec
}
```

条件约束：

| `layout` | 必填规则 | 禁止或忽略规则 |
|---|---|---|
| `single` | `Entry` | `Refs`、`WholeScope` |
| `multi` | `Entry`、`Refs` 或 `RelatedRefSpecs` | `Container`、`WholeScope` |
| `whole` | `WholeScope` | `Entry`、`Refs`、`Container` |

`ContainerRule` 只描述容器型数据的内部枚举、默认入口和内部子 item 表达方式，不改变 `layout`。一个容器文件自身仍应按 `single` 内容布局生成外层 data item。

统一入口只负责提供候选资源、执行优先级、合并结果和处理 claimed resources。一套文件到底需要哪些后缀、primary ref 是哪一个、可选 refs 有哪些，必须由格式实现层声明。primary content 或 whole scope 根范围最终应写入 `meta_item.full_name`，不得再写入通用 `attributes.item.entry_path`。

## claims 与 exclusive 规则

`Claims` 表达 detector 已经认领的源资源，扫描入口必须用它避免重复落 item。

| 场景 | Claims | Exclusive |
|---|---|---|
| `single` | 入口资源 | 通常为 `false` |
| `multi` | primary content + 已匹配 related refs | 必须为 `false`，不得独占目录或 prefix |
| `whole` | whole scope 范围内被该 item 认领的 manifest、关键资源和叶子资源 | 强匹配时可为 `true` |
| 容器内部对象 | 默认不进入外部扫描 claims | 不影响外层扫描范围 |

`exclusive=true` 只允许用于明确的 whole scope 场景。弱匹配、仅扩展名匹配、范围内存在未认领异类资源等情况不得直接独占扫描范围；whole scope 的 explain / confidence、manifest 规则等尚未定稿内容进入对应计划文档或格式后续事项，不在本规范内展开。

whole scope 的 `refs` 与 `claims` 必须分工明确：

1. `refs` 只保留 manifest 或关键入口资源，例如 3D Tiles 的 `tileset.json`、OSGB Scene 的 `metadata.xml`、raster mosaic 的 `mosaic.addp.json`。
2. `.b3dm`、`.i3dm`、`.pnts`、`.osgb`、leaf COG 等叶子资源由 `claims` 表达认领范围，不进入 `refs`。
3. 没有 manifest 的 whole scope 规则可以使用数据资源作为入口 ref，但一旦存在 manifest 强命中，不得再把全部叶子资源写入 `refs`。
4. Manager 和 Transfer 消费 whole item 时使用 `meta_item.full_name` / `storage.physical_path` 作为范围入口，不得从 `refs` 反推完整数据集文件清单。

## Shapefile 校准用例

目录：

```text
/shp/
  farmland.shp
  farmland.shx
  farmland.dbf
  farmland.prj
  roads.shp
  roads.shx
  roads.dbf
  readme.pdf
  raw.csv
```

期望：

1. `/shp/` 是 node，不是 Shapefile item。
2. `farmland.*` 生成一个 `data_type=table`、`layout=multi`、`format=shapefile` item。
3. `roads.*` 生成另一个 `data_type=table`、`layout=multi`、`format=shapefile` item。
4. `readme.pdf` 生成 `data_type=document`、`layout=single` item。
5. `raw.csv` 生成 `data_type=table`、`layout=single` item。
6. 两个 Shapefile item 的 `full_name` 分别来自入口文件全路径。
7. Manager 中两个 Shapefile、PDF、CSV 都挂在 `/shp/` 目录下。
8. Shapefile 内容读取使用 `meta_item.full_name` 和 `item.refs`，不得重新枚举 sibling 后猜测。

## OSGB Scene 校准用例

目录：

```text
/models/osgb/
  metadata.xml
  Data/
    Tile_1/
      Tile_1_L14_0.osgb
      Tile_1_L15_00.osgb
    Tile_2/
      Tile_2_L14_0.osgb
```

期望：

1. `/models/osgb/` 生成一个 `data_type=model_3d`、`layout=whole`、`format=osgb_scene` item。
2. `meta_item.full_name` 来源于 OSGB Scene 数据集根目录 `/models/osgb/`。
3. `item.refs` 只包含 `metadata.xml` manifest，`role=manifest` 且 `primary=true`。
4. 所有 `.osgb` 叶子文件和 `metadata.xml` 都进入 claims，避免重复落为单文件 item。
5. 强命中时 `exclusive=true`，该目录下不再生成普通 `.osgb` file item。
6. Meta deep scan 解析 `metadata.xml`，把 `ModelMetadata/SRS`、`SRSOrigin`、`Texture/ColorSource` 写入标准 attributes。
7. Manager 不直接预览 OSGB Scene 原始目录；Manager `model3d_tiles_generation` 可生成 infra 3D Tiles 或 S3M 快显结果。Develop 路线通过 `osgb_scene_to_3dtiles` / `osgb_scene_to_s3m` 生成业务存储中的独立 item，再复用对应基础预览。

## S3M whole scope 校准用例

```text
/models/city-s3m/
  config/
    scene.scp
  Data/
    Tile_1/
      Tile_1.s3m
      Tile_1_L14_0.s3m
```

期望：`config/scene.scp` 通过 descriptor 的固定相对路径强命中，生成一个 `data_type=model_3d`、`layout=whole`、`format=s3m` item；`item.refs` 只保留 SCP manifest，整个 scope 被独占认领，`.s3m` 叶子不重复落 item。Deep scan 解析 SCP 后把 `manifest_encoding`、`tile_extension`、`root_tile_count`、位置和版本写入 `format_info.s3m`。

## 单 OSGB 校准用例

目录：

```text
/models/tiles/
  Tile_1_L14_0.osgb
  readme.txt
```

期望：

1. `/models/tiles/Tile_1_L14_0.osgb` 生成一个 `data_type=model_3d`、`layout=single`、`format=osgb` item。
2. `meta_item.full_name` 来源于单个 `.osgb` 文件完整路径。
3. 单 OSGB item 不独占父目录，`readme.txt` 可继续按普通 single resource 识别。
4. Manager 快显应通过 `model_3d_glb_generation` 生成 GLB artifact，不要求前端直接解析 OSGB。

## glTF multi 校准用例

目录：

```text
/models/building/
  scene.gltf
  buffers/geometry.bin
  textures/baseColor.png
  textures/normal.png
  readme.txt
```

`scene.gltf`：

```json
{
  "asset": {"version": "2.0", "generator": "ADDP test"},
  "scene": 0,
  "scenes": [{"nodes": [0]}],
  "nodes": [{"mesh": 0}],
  "meshes": [{
    "primitives": [{
      "attributes": {"POSITION": 0},
      "indices": 1
    }]
  }],
  "bufferViews": [{"buffer": 0, "byteLength": 96}, {"buffer": 0, "byteOffset": 96, "byteLength": 24}],
  "accessors": [
    {"bufferView": 0, "componentType": 5126, "count": 8, "type": "VEC3", "min": [0, 0, 0], "max": [1, 2, 3]},
    {"bufferView": 1, "componentType": 5123, "count": 12, "type": "SCALAR"}
  ],
  "buffers": [{"uri": "buffers/geometry.bin", "byteLength": 256}],
  "images": [
    {"uri": "textures/baseColor.png"},
    {"uri": "textures/normal.png"}
  ],
  "materials": [{}],
  "textures": [{"source": 0}, {"source": 1}],
  "extensionsUsed": []
}
```

期望：

1. `scene.gltf`、`buffers/geometry.bin`、两张纹理生成一个 `data_type=model_3d`、`layout=multi`、`format=gltf` item。
2. 该 item 的 `meta_item.full_name` 来源于 `/models/building/scene.gltf`。
3. `item.refs` 记录 `.gltf` manifest、buffer 和 image resources；manifest 的 `role=manifest` 且 `primary=true`。
4. 四个 glTF 相关资源进入 claims，`readme.txt` 仍按普通 single resource 识别。
5. `type_info.model_3d.model_kind=mesh_scene`，顶点、三角面和三维包围盒来自 glTF accessors。
6. `format_info.gltf` 记录 glTF 版本、generator、scene / buffer / image / accessor 数量和 extensions 摘要；资源路径不写入 `format_info.gltf`。
7. 如果 manifest 中任一本地相对 URI 缺失，或 `scene.gltf` 不是合法 glTF manifest，则不得生成完整组成；仅保留带 `composition_complete=false` 和主 manifest 的不可授权候选，不得沿用旧完整状态或用同 basename 文件猜测补全。
8. 组成读取复用 Common 唯一严格解析入口，URI 按原生规则只解码一次并保留物理名称；受校验的 `data:` URI 和 bufferView 图片不生成本地 ref，外部 URL、未知扩展、动画／蒙皮／morph 及不完整或越界声明不准入首期完整组成。深度摘要不提升基础 `composition_complete`。

## OBJ / STL / FBX 单体网格与 IFC BIM 校准用例

目录：

```text
/models/mesh/
  tower.obj
  tower.mtl
  tower.stl
  machine.fbx
  building.ifc
  readme.txt
```

期望：

1. `tower.obj` 生成一个 `data_type=model_3d`、`layout=single`、`format=obj` item，`meta_item.full_name` 来源于 `/models/mesh/tower.obj`。
2. `tower.stl` 生成一个 `data_type=model_3d`、`layout=single`、`format=stl` item，`meta_item.full_name` 来源于 `/models/mesh/tower.stl`。
3. `machine.fbx` 生成一个 `data_type=model_3d`、`layout=single`、`format=fbx` item，`meta_item.full_name` 来源于 `/models/mesh/machine.fbx`。
4. `building.ifc` 生成一个 `data_type=model_3d`、`layout=single`、`format=ifc` item，`meta_item.full_name` 来源于 `/models/mesh/building.ifc`。
5. OBJ / STL / FBX 的 `type_info.model_3d.model_kind` 均为 `mesh_scene`；只能写入扫描可稳定确认的 mesh、顶点、三角面、包围盒等跨格式摘要。IFC 的 `type_info.model_3d.model_kind=bim_model`，不得按普通 mesh 处理。
6. OBJ 文本中的 object / group / `mtllib` / `usemtl` 摘要进入 `format_info.obj`；P3BJet 等导出器写在注释头部的 `BoundingBox(...)`、`Vertices:`、`Faces:` 可以作为声明摘要进入 `type_info.model_3d` 和 `format_info.obj.declared_*`；超大 OBJ 超过扫描预算时不得失败，应写入 `format_info.obj.scan_complete=false`。
7. STL 的 ASCII / binary 编码、顶点数、三角面数进入 `format_info.stl`；超大 ASCII / binary STL 超过扫描预算时不得失败，应写入 `format_info.stl.scan_complete=false`；不得臆造材质、纹理或业务语义。
8. FBX 的 binary / ASCII 编码事实进入 `format_info.fbx`；不解析 proprietary scene graph 时不得臆造节点、材质、动画等细节。
9. IFC 的 STEP schema identifiers、entity count 和 entity type counts 进入 `format_info.ifc`；构件属性集、楼层、空间树和几何转换结果不进入 `type_info.model_3d`。
10. Manager 对 `format=obj`、`format=stl`、`format=fbx` 和 `format=ifc` 暴露 `model_3d_glb_generation` GLB 快显任务入口；IFC 必须走 `model3d_workflow.ifc_to_glb` 专用 operator，不得复用 glTF / FBX / OBJ / STL 的 mesh converter 路线。
11. `tower.mtl`、未被明确规范认领的纹理和 `readme.txt` 仍按普通 single resource 识别或进入对应格式规则；OBJ / STL / FBX / IFC 单体 item 不独占父目录。

## TIFF / GeoTIFF 校准用例

TIFF / GeoTIFF 的主资源是 `.tif` 或 `.tiff`。当同 basename 存在空间辅助文件时，应按 sibling multi-resource 归并为同一个 data item，而不是把 `.tfw`、`.hdr`、`.aux.xml`、`.ovr` 等分别落成独立空间 item。

支持的第一阶段 related refs 白名单：

| 扩展名 | 角色 | 必需 | 说明 |
|---|---|---|---|
| `.tif` / `.tiff` | primary | 是 | 主 TIFF / GeoTIFF 文件，`meta_item.full_name` 来源。 |
| `.tfw` / `.tifw` / `.wld` | world_file | 否 | 外部仿射变换参数。 |
| `.prj` | crs | 否 | 外部 CRS 定义。 |
| `.aux.xml` | auxiliary_metadata | 否 | GDAL / ESRI 辅助元数据。GDAL PAM 的文件名为主 TIFF 完整文件名追加 `.aux.xml`。 |
| `.ovr` | overview | 否 | 外部 overview。 |
| `.hdr` | header | 否 | 栅格头文件或补充说明。 |
| `.msk` | mask | 否 | 主 TIFF 完整文件名追加 `.msk` 的外置有效像元掩膜。仅实际存在时与主文件组成 multi；登记后完整参与授权、组件版本和读取，不独立计为另一个 DataItem。 |

目录：

```text
/rasters/
  dem.tif
  dem.tfw
  dem.prj
  dem.tif.aux.xml
  readme.txt
  thumbnail.png
```

期望：

1. `dem.tif`、`dem.tfw`、`dem.prj`、`dem.tif.aux.xml` 生成一个 `data_type=media`、`layout=multi`、`format=tiff` item。
2. 该 item 的 `full_name` 来自 `dem.tif`。
3. `item.refs` 记录 `.tfw`、`.prj`、`.aux.xml` 等 related refs。计算和 COG 生成按[栅格计算与成果契约](addp栅格计算与成果契约规范.md)消费已登记的 PAM。
4. `readme.txt`、`thumbnail.png` 仍按自身格式独立识别。
5. 如果只有 `dem.tif` 且没有 sidecar，则生成 `layout=single`、`data_type=media`、`format=tiff` item。
6. COG 不是新的基础 `format`；是否是 COG 由 `format_info.tiff.profile` 或 Manager 的 `raster_cog` 生成结果表达。

TIFF related refs 归并必须对 NFS、MinIO、S3 等存储引擎保持一致。对象存储场景中，basename 匹配基于 bucket 内 object key 的同 prefix sibling，不得把 bucket 再拼入 detector 内部的相对路径进行二次匹配。

## Raster mosaic 校准用例

Raster mosaic 是 whole-scope 栅格镶嵌数据集，使用 `format=raster_mosaic`，不是单个 TIFF / COG，也不是 `format=tiff` 的 related refs 扩展。

最小目录：

```text
/mosaics/srtm/
  mosaic.addp.json
  index/
    source-index.json
  overviews/
    overview.cog.tif
  derived/
    leaf-cog/
      000001.cog.tif
```

期望：

1. `/mosaics/srtm/` 生成一个 `data_type=media`、`layout=whole`、`format=raster_mosaic` item。
2. 该 item 的 `full_name` 来自 whole scope 根范围 `/mosaics/srtm/`，不是 `mosaic.addp.json` 或某个 leaf COG。
3. `mosaic.addp.json` 是 manifest 主资源，应进入 `format_info.raster_mosaic.manifest_ref`。whole item 不应把几千个 leaf COG 展开写入 `item.refs`。
4. `index/`、`overviews/`、`derived/`、`tiles/`、`styles/`、`stats/` 等都是 mosaic item 内部组成，不默认生成同级 meta item。
5. leaf COG 默认作为 mosaic 内部 leaf 查看对象，不自动升格为同级 Meta item；如用户需要治理某个 leaf COG，应单独扫描其所在范围。
6. `in_place` 生成时，源 node 内已通过内容级校验的 COG 可作为 mosaic leaf 被 index 引用；`detached` 生成时，leaf COG 必须位于目标 mosaic 数据集内，不应长期依赖源 node。detector 不得只因后缀或文件名判断 COG 合规。
7. `exclusive=true` 只在 manifest 规则强匹配且 whole scope 成立时使用；弱匹配不得吞掉整个目录或 prefix。

`raster_mosaic` 的 whole-scope 识别至少要求存在 `mosaic.addp.json`，且 Meta 落库前必须读取 manifest 内容，确认 schema、`format=raster_mosaic`、`data_type=media` 和 `layout=whole`。只有 leaf COG、只有 `overview.cog.tif`，或只有同名但内容不匹配的 JSON 文件，都不构成 raster mosaic item。
