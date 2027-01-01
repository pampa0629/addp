# ADDP 元数据 attributes 规范

本规范定义 `meta_item.attributes` 和 `meta_node.attributes` 的稳定分区、事实来源、写入边界与消费规则。DataItem 身份和组成见[数据项探测器规范](addp数据项探测器规范.md)，扫描时序见[元数据扫描机制规范](扫描深度与授权事实.md)，类型结构见[元数据类型事实](元数据类型事实.md)。

## 目标结构与唯一事实源

`meta_item.attributes` 只保存标准化后的资源事实，核心分区为：

| 分区 | 事实 |
| --- | --- |
| `storage` | physical path、bucket、path、MIME、ETag、mtime、size |
| `item` | data item 身份、布局、格式、组成、scope 和 claim policy |
| `type_info` | table、document、media、container、graph、CAD、3D、point cloud 等通用结构 |
| `format_info` | 具体格式私有事实，如 CSV 编码、Shapefile refs、TIFF 定位 |
| `access_index` | 面向内容窗口的读取索引，不承载类型事实 |
| `capabilities` | spatial、temporal、statistics、extraction、semantic、constraints、partitioning、indexing 等横切能力 |

`meta_item.item_type` 保持 catalog leaf（file/object/table/view/collection/graph/topic），内容语义只更新 `item.data_type` 和相关分区。不得双写旧字段、用 `entry_path`/`locator` 复制 `full_name`，也不得由消费者改写 attributes。空分区不落库。

`meta_node.attributes` 只表达目录/容器聚合事实，例如名称、数量、范围、子项摘要和来源状态，不复制每个 leaf 的完整 attributes。节点统计不能被当作任意 leaf 的结构或授权事实。

## Git 文件身份

Git 以 `storage.catalog_path` 中服务、各级命名空间、仓库、引用类型与原名、目录和文件的有序段确定身份。`storage.physical_path` 保留仓库内路径。定位符的显示路径可以重名，须同时携带结构化路径。分支和标签随各自当前提交更新，固定提交只接受完整的 40 或 64 位小写十六进制对象 ID，须显式扫描。普通仓库扫描只枚举分支和标签，保留显式扫描的固定提交。

Meta 的 `full_name` 将引用保存为单段，使用 `branch:`、`tag:` 或 `commit:` 前缀，名称先将 `%` 替换成 `%25`，再将 `/` 替换成 `%2F`。例如分支 `feature/api` 下的文件保存为 `team/repo/branch:feature%2Fapi/doc/seed.md`。文件指纹沿用引擎 ID 与完整存储名的生成规则。编码后超出节点名列 255 字符限制时，仅节点键改用引用类型、双冒号和原名的 SHA-256 摘要。完整存储名、授权目标和资源树展示仍保留完整引用信息。

Meta 版本 12 在启动迁移事务内核对租户、引擎、结构化路径、旧名称及文件旧指纹，保留节点和文件 ID。缺失或不一致的文件事实不能用于恢复读取，需重新扫描。授权核验见 [IAM 数据模型与迁移规范](../../system/docs/IAM数据模型与迁移规范.md)。

### Git 增量扫描

Manager 对 Git 节点发起深度扫描时默认请求增量模式。Meta 的强制重新识别保留全量处理能力，资源树基础刷新仍强制枚举。以上操作都只针对选中的范围。

Meta 在一次目录扫描内把每个分支或标签固定到一个提交，用这个提交枚举子目录、读取内容并提取属性。入库和授权仍用原始类型化路径。只在目录成功完成时记录以下事实。

- 节点的 `storage.git_commit` 保存该目录上次实际扫描的提交。节点的 `storage.etag` 对引用根和直接选中的目录保存提交 ID，对从父目录枚举的子目录保存树对象 ID。
- 节点的 `storage.git_listing` 保存直接子项类型、名称与对象 ID 的有序摘要。文件的 `storage.git_blob` 保存目录枚举时观察到的 blob ID。文件内容的 SHA-256 仍由深扫计算。
- 复用目录前核对当前来源版本、租户、引擎、类型化路径、目录完成状态、本地成员和所需扫描深度。提交变化时，仅递归枚举变化的子树。相同路径且 blob 未变的文件可以复用，文件大小相同不能证明内容相同。单文件刷新发现内容变化时撤销旧的 blob 标记。
- 版本未知或变化的文件经基础扫描后须重新深扫才能得到当前内容事实。完整枚举并成功处理的 Git 引用内目录按现有规则清理消失项，重命名体现为旧路径消失和新路径出现。失败或取消的目录不发布新检查点。检查点不能作为权限证明。

## 分区写入规则

Meta normalizer 拥有平台核心字段最终裁决权。引擎层只提供位置、catalog 和基础存储属性，format/provider 只返回候选事实，第三方插件不能直接写保留字段。`common/datatype` 是通用类型、字段、空间和访问索引的代码事实源，`common/format` 是格式识别与 reader/writer 能力源，二者不解释或绕过 attributes 分区。

`layout=single`、`multi`、`whole` 必须与 `item.refs`、`item.scope_exclusive`、`item.claim_policy` 一致。multi 的主内容使用 `full_name`，已登记 refs 必须保留 `required` 布尔值；whole 的根范围也使用 `full_name`，不得把同一资源拆成互相独立的权限对象。容器内 table/sheet/layer/file 默认写入 `type_info.container.children`，未形成独立契约前不得自动展开 leaf。

`SpatialInfo`、`AccessIndex` 和 `format_info` 不是 `TableInfo` 的子字段，provider 同时返回时由 normalizer 分别写入 `capabilities.spatial`、`access_index.<data_type>` 和 `format_info.<format>`。扩展名只能提供 MIME，不能代替实际编码、字段、几何、CRS 或范围事实。`type_info.file` 不存在，无法识别内容时使用 `item.data_type=unknown`。

扫描深度约束写入成本。basic 写身份、存储和有上限的 manifest/header 事实；catalog 可提供低成本估算行数和大小。deep 才写字段、主键、索引、children、增强格式事实和需要 COUNT、全量读取或统计刷新的能力。授权投影只读取已持久化事实和当前权限，不把观察时间、查询状态或边界摘要回写 attributes。

### TIFF 与复合成员

TIFF 主文件是唯一必需主项，PAM、世界文件、辅助元数据、overview、MSK 等只在实际扫描到时登记。存在任一辅助成员即 `layout=multi`，成员数量不固定。已登记成员缺失或变化须报告组成变化，刷新 Meta 后重新核验，不能在读取端降级为 single。

定位事实按格式规则取 TIFF 内嵌、PAM、世界文件和 CRS，不能补默认 CRS、从坐标范围猜测或下载 XML/网络引用。失败、非法 XML、非有限/退化仿射参数和超预算不得发布部分空间快照。`storage.content_versions` 保存当前 DataItem 全部正式组件的精确 path、size 和 SHA-256，路径集合须与 refs 相等。basic 不计算内容哈希，版本数组变化不改稳定 DataItem 指纹。

UDB/UDBD、SMWU 和其他复合格式沿同一原则记录完整组件版本、选择性地图引用和发布时的当前授权。单个成员替换也会使版本失效，不能只按消费者需要删减已登记成员。

## access_index

`access_index` 是读取优化信息，不能替代字段、行数或格式事实。标准 table 稀疏索引至少包含 `kind=sparse_row_index`、`unit=row`、`offset_unit=byte`、`step`、`anchors`、`header_bytes` 和 `source`。`source` 绑定 size、etag、mtime 或 fingerprint，源变化后必须重建；multi-ref 可记录 refs、ref_count 和 index_format 作为失效判断事实。UTF-16、GBK、GB18030 等逻辑偏移不是源字节偏移时不生成 byte index。

## type_info 与 format_info

类型字段、行数、主键、容器结构和通用空间列写入 `type_info`。CSV/TSV 编码、Shapefile 组成、TIFF 定位、GeoJSON 原声明、数据库 Mapping 等格式事实写入对应 `format_info`。私有 format 信息默认只供展示、诊断或插件使用，消费者不得按任意私有键选择执行路由。

Model3D 工作流的 `glb_to_html` 生成物可以在 `format_info.html.preview_policy` 写入固定值 `offline_model3d/v1`。该值只证明 HTML 由受控离线三维导出算子生成，不能授予内容读取权、跳过来源授权或覆盖 Security 保护。Manager 只有在当前来源读取授权有效且现行保护投影没有 `preview` 规则时，才可采用内嵌 GLB 的轻量预览路径。普通 HTML 不得通过文件名、路径或页面内容自行获得该事实。

Redis keyspace 只保存数据集身份、`layout=single` 和 `data_type=key_value`，数据库编号属于实时 KeyspaceFacts；动态 key、样本、TTL、计数不持久化为表字段。Elasticsearch Mapping 的 object/nested、子字段和 multi-field 保留在 `type_info.table.native.mapping`，精确文档数只在显式统计时读取。

## 冲突、空间与消费

冲突按以下顺序裁决：Meta normalizer 核心字段、item 识别结果、显式 parser 输出、扩展名/MIME 推断。私有扩展只能保留在合规命名空间，不能覆盖标准字段或影响核心路由。

空间事实必须与源 CRS 一致。`srid=0` 且无定义是 `unknown_crs`，不能默认 4326；GeoJSON `OGC:CRS84` 保持独立身份。普通预览返回源坐标和 CRS 元数据，不隐式调用 PROJ/PostGIS 转换。确实由 MVT 或物化视图完成转换的路径，响应必须明确 `target_srid`、`transform_status` 和 `transform_engine`，不能反写源 attributes。

Manager、Transfer、Asset 和搜索按分区职责消费。读取必须同时核对来源版本、当前权限和必要的 scope，不能由 attributes 中单项事实推断授权、连接能力或已完成的业务验收。

## 验收边界

最小证据应包含固定源码、normalizer 写入结果、真实资源回读、组件版本、权限投影和清理结果。类型事实、格式事实、空间能力、授权和产品页面分别验收；本机、CI、浏览器或 Hosted 的局部证据不得互相替代。


## 兼容旧链接
以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。
<a id="accessindex-结构约定"></a>
<a id="capabilities-命名空间"></a>
<a id="capabilitiesspatial-最小结构"></a>
<a id="elasticsearch-mapping-字段事实"></a>
<a id="format_infoimg"></a>
<a id="format_infojpeg"></a>
<a id="format_infojpeg2000"></a>
<a id="format_infopmtiles"></a>
<a id="format_inforaster_mosaic"></a>
<a id="format_infotiff"></a>
<a id="formatinfo-命名空间"></a>
<a id="metaitemattributes-目标结构"></a>
<a id="metanodeattributes-目标结构"></a>
<a id="redis-键值数据集身份"></a>
<a id="tiff-组件内容版本"></a>
<a id="typeinfo-结构约定"></a>
<a id="写入规则"></a>
<a id="冲突处理"></a>
<a id="分区职责"></a>
<a id="唯一事实源"></a>
<a id="术语统一"></a>
<a id="消费规则"></a>
