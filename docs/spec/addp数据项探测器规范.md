# ADDP 数据项探测器规范

[返回 Meta 模块入口](../../meta/README.md) · [返回授权上下文规范](addp授权上下文规范.md) · [返回格式能力规范](addp数据类型与格式能力规范.md)

本文规定 DataItem 的身份、组成、布局、detector 选择、claims 和深度扫描边界。Manager、Transfer 和 item refresh 必须消费 detector 事实，不得重新判断同级资源。

## 1. 核心结论

扫描范围不是 item 边界。DataItem 由稳定的 `meta_item.name/full_name/item_type`、`layout`、`format`、组成 refs、存储范围和扫描事实共同定义。`single` 表示单一主资源，`multi` 表示 primary 加同组 related refs，`whole` 表示目录/prefix/schema 等完整范围。容器内部对象默认仍属于外层 single item。

`full_name` 必须来自 primary content 或 whole scope 根范围。`refs` 只记录 manifest/关键入口或 multi 的 related refs，不保存 whole scope 的全部叶子清单。授权以 detector 确定的身份和组成事实为准，detector 不修改 Grant。

## 2. 统一入口与 detector 选择

统一入口负责提供候选资源、递归观察、优先级、合并结果和 claimed resources。格式规则负责声明布局、数据类型、primary、related refs、容器和 whole scope。优先级为 Native → single container → sibling multi → whole scope → residual single → recursive children。格式匹配成功不能自动吞掉整个目录或 prefix。

| detector | 布局 | 典型范围 |
| --- | --- | --- |
| Native item | single/引擎定义 | 数据库表、动态集合、图整体 |
| Single-resource | single | CSV、PDF、图片、SQLite、Excel、ZIP、DWG |
| Sibling multi-resource | multi | Shapefile、TIFF sidecar、主文件与索引/元数据 |
| Whole-scope | whole | Parquet 表目录、OSGB/S3M Scene、raster mosaic |

`exclusive=true` 只允许强匹配 whole scope。弱匹配、仅扩展名匹配或范围内存在未认领异类资源时不得独占。

## 3. claims、refs 与消费

`single` claim 主资源，`multi` claim primary+matched refs 但不独占目录，`whole` claim 认领范围内的 manifest/关键资源/叶子。whole 的 refs 仅保留 manifest 或关键入口，叶子由 claims 表达。缺失 refs、多个 primary 或组成不完整时回到 node 扫描，不在 Provider 内重新枚举 sibling。

Manager、Transfer 和 item refresh 使用 detector 结果：single 用 primary，multi 用完整 refs，whole 用根 scope。item refresh 只更新本 item 的 attributes、字段、format info、访问索引和横切能力，不能扩大边界或修复错误识别。布局重识别、根范围变化和新增外部引用必须重新走授权链。

## 4. 格式校准边界

- **Shapefile**：`.shp/.shx/.dbf/.prj` 归一项 multi，`readme.pdf`、`raw.csv` 独立 single，不得把 `.shp` 当 whole。
- **TIFF/GeoTIFF**：`.tif/.tiff` 为 primary，`.tfw/.prj/.aux.xml/.ovr/.hdr/.msk` 为白名单 related refs。COG 是 profile/生成结果，不是新的基础 format。
- **OSGB Scene、3D Tiles、S3M** 在完整文件目录内由基础扫描和深度扫描使用同一格式插件限量校验已观察到的入口清单。强命中后生成一个 whole item，清单为主 ref，叶子进入 claims，不重复落单文件 item。基础扫描只确定身份和组成。普通同名 XML、JSON 不能独占目录，读取失败或枚举不完整时禁止据此拆分或清理既有组成。
- **raster mosaic**：必须有内容匹配的 `mosaic.addp.json`，根目录是 full_name，leaf COG 属于内部组成，不自动成为同级 item。
- **glTF multi**：manifest、buffer 和 image 组成 multi，缺 URI、非法 manifest、外部 URL、未知扩展或不完整声明时不得生成完整组成。
- **OBJ/STL/FBX/IFC**：首期按 single 处理，写入可稳定证明的格式摘要，不猜材质、动画、楼层或专有场景图。
- **容器格式**：SQLite、GeoPackage、Excel、ZIP 先形成外层 single，内部对象通过深度扫描写 attributes，不改变外层 layout。

## 5. 递归与深度扫描

递归候选由扫描入口提供，detector 不自行枚举存储。OBJ/MTL 依赖、mosaic leaf、whole scope 叶子和容器对象只有在本次观察范围内才可匹配。缺失、跨 bucket、未观察或内容校验失败均保持组成不完整，不以同 basename、后缀或历史状态补全。

深度扫描可以补充字段、CRS、格式元数据和组成摘要，但不能把未知的基础身份升级为已授权完整 item。运行时不可用、探测失败或确定性“不属于该格式”必须记录稳定原因，不能静默切换旁路规则。

## 6. 验收与后续

最低证据包括固定源码、实际扫描范围、组成 refs/claims、授权投影、失败原因、清理和未覆盖项。真实存储、权限、页面、Hosted 和物理读取分别验收。历史校准用例只保留代表性链接，逐样例流水归历史证据专题。

变更 detector、layout、full_name、claims、exclusive 或授权边界时，必须同步术语表、授权上下文、格式能力和真实消费者，删除旧兼容判断。


## 兼容旧链接

以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。

<a id="claims-与-exclusive-规则"></a>
<a id="commondataitem-当前落点"></a>
<a id="detector-分类"></a>
<a id="formatrule"></a>
<a id="gltf-multi-校准用例"></a>
<a id="item-身份规则"></a>
<a id="obj-stl-fbx-单体网格与-ifc-bim-校准用例"></a>
<a id="osgb-scene-校准用例"></a>
<a id="raster-mosaic-校准用例"></a>
<a id="s3m-whole-scope-校准用例"></a>
<a id="shapefile-校准用例"></a>
<a id="tiff-geotiff-校准用例"></a>
<a id="单-osgb-校准用例"></a>
<a id="已入库-item-的再次消费"></a>
<a id="扫描范围不是-item-边界"></a>
<a id="授权消费的边界事实"></a>
<a id="本文边界"></a>
<a id="核心结论"></a>
<a id="统一入口"></a>
<a id="识别优先级"></a>
<a id="递归观察资源"></a>
