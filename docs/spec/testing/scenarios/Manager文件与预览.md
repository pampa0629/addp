# ADDP Online 场景：Manager 文件与预览

[返回测试与验收总入口](../../addp测试与验收规范.md) · [T4 通用准入、取证与清理](../T4-Online验收规范.md)

本文是 Manager 文件读取与预览的场景索引，只保留公共准入、格式独有断言、固定证据、首败和未覆盖项。逐样例准备、重复下载、重复清理和版本轮询记录以历史证据专题为准。

<a id="grib2-授权与来源"></a>
<a id="grib2-逐消息数值"></a>
<a id="grib2-页面切片与原件"></a>
<a id="grib2-清理与未覆盖项"></a>
<a id="grib2-验证与历史证据"></a>
<a id="grib1-扩展验收待正式执行"></a>
<a id="grib1-扩展验收限定正式-hosted通过"></a>
<a id="netcdf-来源与权限"></a>
<a id="netcdf-变量与切片"></a>
<a id="netcdf-页面与原件"></a>
<a id="netcdf-清理与未覆盖项"></a>
<a id="netcdf-验证与历史证据"></a>
<a id="max-模型-hosted-验收"></a>
<a id="manager-internal-artifact-lineage"></a>
<a id="明确的验收-case"></a>
<a id="文件读取-case-的公共准备与收尾"></a>
<a id="surfer-grd-读取"></a>
<a id="grd-格式准入"></a>
<a id="grd-四份样例"></a>
<a id="grd-页面与原件"></a>
<a id="grd-清理与能力边界"></a>
<a id="grd-分版本证据"></a>
<a id="kml-实际页面导出"></a>
<a id="avro-单文件表格读取"></a>
<a id="avro-来源与权限"></a>
<a id="avro-三种-codec"></a>
<a id="avro-分页与批量传输"></a>
<a id="avro-清理与未覆盖项"></a>
<a id="avro-验证与历史证据"></a>
<a id="orc-单文件表格-hosted"></a>
<a id="orc-入口与权限"></a>
<a id="orc-平坦字段与批量传输"></a>
<a id="orc-嵌套对象与数组只读"></a>
<a id="orc-源变化与读取限制"></a>
<a id="orc-清理与报告"></a>
<a id="orc-分层验证与历史证据"></a>
<a id="feather-v2-基础标量独立-hosted"></a>
<a id="feather-身份与基础标量"></a>
<a id="feather-时间字段"></a>
<a id="feather-日期与定点小数"></a>
<a id="feather-清理与未覆盖项"></a>
<a id="feather-分版本证据"></a>
<a id="csvtsv-gb18030-独立读取设置-case"></a>
<a id="gb18030-身份与来源准备"></a>
<a id="gb18030-结构与内容投影"></a>
<a id="gb18030-页面读取与原件"></a>
<a id="gb18030-清理与能力边界"></a>
<a id="gb18030-分层验证与历史证据"></a>
<a id="filegdb-实际页面导出"></a>
<a id="mysql-filegdb-实际页面导出"></a>
<a id="tiff-无定位小图的-cog-布局回归"></a>
<a id="tiff-minio-无定位小图"></a>
<a id="tiff-nfs-渲染与自然到期"></a>
<a id="tiff-msk-组成扩展"></a>
<a id="tiff-组成的浏览器画布断言"></a>
<a id="tiff-清理与共同边界"></a>
<a id="tiff-分版本证据"></a>
<a id="envi-双文件-cog限定-hosted-已验收"></a>
<a id="envi-身份与来源"></a>
<a id="envi-精确组成授权"></a>
<a id="envi-minio-持续节点授权"></a>
<a id="envi-cog-与缓存"></a>
<a id="envi-撤权恢复与组成变化"></a>
<a id="envi-清理与失败"></a>
<a id="envi-验证与历史证据"></a>
<a id="img-原生扫描与-cog-快显"></a>
<a id="imgjpeg2000-正文分工与来源"></a>
<a id="imgjpeg2000-cog-与缓存"></a>
<a id="imgjpeg2000-页面与原件"></a>
<a id="imgjpeg2000-清理与验证"></a>
<a id="imgjpeg2000-历史证据与未覆盖项"></a>
<a id="部署模型转换与通用清理"></a>
<a id="点云与-pptx"></a>
<a id="彩色-fbx-只读预览"></a>
<a id="kmlgmltopojson-的-s3-兼容消费"></a>
<a id="设备静态轨迹范围读取"></a>
<a id="表格json-与八模型固定断言"></a>
<a id="manager-文件与预览"></a>

## manager-internal-artifact-lineage

### 明确的验收 case

文件、容器、媒体、模型和点云 case 必须绑定实际 Runtime、Tenant、User、Engine、DataItem、source plan 和权限。Basic／Deep 扫描、Manager 内容读取、页面预览、原件下载和清理分层验收。注册、元数据成功或本地 Native 结果不代表 Hosted 页面通过。

### NFS TIFF 元数据授权

NFS 源先完成精确 Basic 事实和组成核验，再按 metadata_read／content read 分权。Meta 只返回已证明的结构，Manager 不从路径、同名文件或目录补齐授权。

### 文件读取 case 的公共准备与收尾

公共准备由隔离用户、受管 Runtime 和本轮临时目录完成。内容读取只使用当前授权和实际 engine endpoint。成功、失败、取消、到期和撤权均核原件字节、临时缓存、NFS／MinIO、扫描、血缘和零残留。Host Gate、Runtime 和业务清理分别取证，旧来源与新成果不混用。

## 表格与科学容器

### GRIB2 单文件只读

GRIB2 每条消息是独立二维 array，核消息完整性、网格、时间、层次、bitmap、单位和 GDAL 唯一数值出口。当前 Hosted 只覆盖声明的规则网格、模板和点数预算，复杂打包、地图、导出和其他编码另验。[科学容器只读验收](科学容器只读验收.md#grib2-单文件只读)

### NetCDF 单文件只读

经典 CDF 和根组 NetCDF-4 只接受自包含、有界、已证明的变量／维度／filter。窗口最多 4096 格，原值、掩膜、属性和坐标轴按原生类型读取，未知 CRS 不定位。metadata_read 只给结构，不授内容。Hosted 证据见[资源读取历史](../evidence/资源读取与预览历史证据.md#netcdf-当前元数据授权契约适配--限定正式-hosted-通过)。

### Surfer GRD 读取

#### GRD 格式准入

`DSRB`、`DSBB`、`DSAA` 由完整 framing 选择原生驱动，主文件限 64 MiB。拒绝未知／重复段、截断、尾随内容、无效尺寸、非有限值和未支持 CRS 推断。

#### GRD 四份样例

固定样例覆盖 Surfer 7 Binary、Surfer 6 Binary、Surfer 6 ASCII 和 NoData／Float64 边界。独立核原值、节点位置、半像元边界和 mask，不用 GDAL 误判替代规则。

#### GRD 页面与原件

无 CRS 不开放地图，原件下载和页面预览分别核验。页面只使用受管快显，不能把读取成功当作 COG 或定位能力。

#### GRD 清理与能力边界

临时快照、缓存和授权随调用清理。GRD 写出、旁文件、定位导出和未知编码不在首期。

#### GRD 分版本证据

固定版本、首败和复验只保留在[资源读取与预览历史证据](../evidence/资源读取与预览历史证据.md#surfer-6-ascii-扩展及四份-grd-读取--普通-user-hosted-t4)。

### KML 实际页面导出

KML／GML／TopoJSON 内容可下载和页面预览，但坐标、样式、外部引用和 S3 Range 入口分别验收。解析失败不生成半成品或旧结果。

### Avro 单文件表格读取

#### Avro 来源与权限

单文件 Avro 绑定当前 User、Tenant、Engine 和原件，metadata_read 不授行读取。

#### Avro 三种 codec

仅保留已声明的 `null`、`deflate`、`snappy` 三种 codec 断言，codec 不支持时拒绝，不静默回退。

#### Avro 分页与批量传输

分页按 schema 和行序稳定读取，批量 Transfer 走 TableReader／Writer 约束，不能用样本 API 冒充全量。

#### Avro 清理与未覆盖项

源变化、schema drift、分页截断和中断均保留首败；临时文件、授权和结果清理单列。

#### Avro 验证与历史证据

固定版本和 Hosted 结果见[历史证据](../evidence/资源读取与预览历史证据.md#avro-单文件标量读取--hosted-验收)。

### ORC 单文件表格 Hosted

#### ORC 入口与权限

ORC 只读使用真实原件和精确内容权限，平坦传输与嵌套预览分开验收。

#### ORC 平坦字段与批量传输

平坦字段覆盖分页、物理回读、Schema、空值和批量传输，结果不得混入嵌套对象能力。

#### ORC 嵌套对象与数组只读

嵌套对象／数组只做只读页面和字段投影，保留两轮页面断言失败与未覆盖项，不能据此证明平坦批量搬运。

#### ORC 源变化与读取限制

源内容、schema、codec 和字段顺序变化要求刷新或拒绝，不能复用旧快照。

#### ORC 清理与报告

清理源、结果、临时缓存和授权，报告只保固定版本、Job、失败和未覆盖项。

#### ORC 分层验证与历史证据

[ORC 分层历史证据](../evidence/资源读取与预览历史证据.md#orc-对象与数组只读预览--nfsminio-普通-user-hosted-t4)区分嵌套预览、平面读取和门禁范围。

### Feather V2 基础标量独立 Hosted

#### Feather 身份与基础标量

Feather V2 只接受真实 Arrow IPC 身份和自包含文件，字段类型、null、行数和页面读取独立核。

#### Feather 时间字段

时间单位、时区、日期和毫秒精度保持原声明，不用本地时区猜测。

#### Feather 日期与定点小数

日期和 decimal 以列声明与原文本精度验收，不能用 JavaScript Number 改写。

#### Feather 清理与未覆盖项

源变化、分页、原件下载和清理分别取证。复杂 nested 类型和写出能力另验。

#### Feather 分版本证据

固定版本和分层门禁见[Feather 历史证据](../evidence/资源读取与预览历史证据.md#feather-v2-日期和定点小数)。

### CSV/TSV GB18030 独立读取设置 case

#### GB18030 身份与来源准备

编码由读取设置显式选择，源身份和权限不能从文件名猜测。

#### GB18030 结构与内容投影

分页、列名、空值和多字节文本必须保持原始字符边界，错误编码拒绝而不替换为乱码。

#### GB18030 页面读取与原件

页面和原件下载分别核验，客户端解析失败不得改写服务端成功／失败结论。

#### GB18030 清理与能力边界

临时转换、缓存、授权和源快照按本轮清理，写出和自动编码检测不在首期。

#### GB18030 分层验证与历史证据

固定版本、失败记录和 Hosted 范围见[历史证据](../evidence/资源读取与预览历史证据.md#gb18030-独立正式-hosted-通过与产物复核)。

## FileGDB、TIFF 与 ENVI

### FileGDB 实际页面导出

FileGDB whole item 由完整组成事实和精确成员读取授权控制，成员、分页、ZIP 和页面下载分别验收。

### MySQL FileGDB 实际页面导出

MySQL 只作为独立来源和权限场景，不能混用 NFS whole 组成或凭据。业务数据库与文件导出清理分开核。

### TIFF 无定位小图的 COG 布局回归

#### TIFF MinIO 无定位小图

无 CRS 的小图可做原件与像元预览，不能自动定位或补 EPSG。

#### TIFF NFS 渲染与自然到期

NFS 授权到期后页面和下载拒绝，历史保留，不续签。

#### TIFF MSK 组成扩展

MSK 作为已证明的组成 ref，必须与主 TIFF 同一 DataItem 和授权计划绑定，不能从同名旁文件猜测。

#### TIFF 组成的浏览器画布断言

浏览器只核真实 canvas、像素、mask 和清理，受控画布不替代真实页面范围。

#### TIFF 清理与共同边界

缓存、COG、NFS／MinIO、临时文件和授权逐层清理，失败判该 case 未完成。

#### TIFF 分版本证据

固定版本与首败见[资源读取历史](../evidence/资源读取与预览历史证据.md#tiff-cog-布局误判--有界格式与未知状态修复)。

### ENVI 双文件 COG（限定 Hosted 已验收）

#### ENVI 身份与来源

ENVI 必须是同目录一份数据文件和一份 `.hdr`，两者完整、有界、无歧义。不能冒用 IMG 或把单文件当成 ENVI。

#### ENVI 精确组成授权

Grant 绑定两份 refs、大小、版本和当前 User。单成员、歧义候选、外部引用和组成变化拒绝。

#### ENVI MinIO 持续节点授权

MinIO 持续节点只接受实际 bucket／key、来源和期限，未来项必须重新扫描。

#### ENVI COG 与缓存

COG 是派生产物，源保持 ENVI 身份。缓存和页面读取分开授权和清理。

#### ENVI 撤权恢复与组成变化

撤权、到期、缺 header、替换数据文件或新增候选都要求重新识别，不自动沿用旧 Grant。

#### ENVI 清理与失败

数据文件、header、COG、缓存、扫描和部署清理分别记录，首败不能被后续页面成功覆盖。

#### ENVI 验证与历史证据

[ENVI Hosted 证据](../evidence/资源读取与预览历史证据.md#envi-双文件读取与-cog-hosted-t4)保留固定版本和未覆盖项。

### IMG 原生扫描与 COG 快显

#### IMG／JPEG2000 正文分工与来源

IMG／JPEG2000 由原生驱动识别，外部 sidecar、目录和远程引用不自动纳入。JPEG2000 不因 MIME 变成普通 JPEG。

#### IMG／JPEG2000 COG 与缓存

COG 是受管派生产物，源身份不改写。无定位只允许原件和元数据，不开放地图。

#### IMG／JPEG2000 页面与原件

浏览器仅渲染受管 COG，原件下载使用完整源文件，禁止全量 base64 作为首屏。

#### IMG／JPEG2000 清理与验证

源、COG、Range 缓存、授权和临时对象分别清理。

#### IMG／JPEG2000 历史证据与未覆盖项

[IMG／HFA Hosted 补证](../evidence/资源读取与预览历史证据.md#imgjpeg2000-独立媒体栅格-case--hosted-t4)只证明列明的固定版本和格式，不外推任意厂商变体。

## 部署、模型转换与通用清理

### 部署、模型转换与通用清理

部署、模型 Runtime、私有工具包、NFS／MinIO、容器和清理沿 T4 专用环境。模型转换必须绑定当前 User、Engine、source plan、版本和目标产物，转换失败不发布半成品。

### 点云与 PPTX

PointCloud 使用原生依赖、Conda 隔离和 COPC 工作目录。Document／PPTX 使用可信文件、独立 PDF 转换和产品容器隔离。开发模式可原生运行，产品部署仍按容器验收。真实页面、原件和清理分层取证。

### 彩色 FBX 只读预览

FBX 只读核节点、材质、纹理、颜色和页面渲染，缺原始 GLB 或离线转换证据时保持未覆盖。

### MAX 模型 Hosted 验收

MAX 只认固定 Hosted 版本、正式镜像、私有工具包、模型加载和清理证据。格式声明、离线读取或本机结果不替代 T4。[模型入口历史证据](../evidence/模型与三维历史证据.md)

### KML／GML／TopoJSON 的 S3 兼容消费

对象读取必须通过现行 S3 兼容入口和内容权限，Range、原件、页面和清理分别核验，不能写死实际 bucket 名。

### 设备静态轨迹范围读取

轨迹读取核设备、时间、坐标、时区、毫秒精度、范围、CSV／JSON／GeoJSON 连续读取、预算、保护失效和源增长。迟到响应清旧，完整性失败不得返回部分 JSON。[轨迹证据](../evidence/资源读取与预览历史证据.md#manager-静态轨迹历史证据)

### 表格、JSON 与八模型固定断言

代表性固定断言只证明当轮格式、权限、页面、物理产物和清理。ORC 嵌套、平面批量、八模型、JSON／GeoJSON、普通图片和路径空白均按各自历史证据入口区分，不合并为“所有格式已通过”。

## 旧锚点与后续待办

旧主题锚点仍指向本页的精简结论和外部证据。后续只补格式独有约束、固定版本、关键失败、清理和未覆盖项，不恢复逐样例流水。

1. 补齐尚未覆盖的真实页面、容量、原件下载、Hosted T4 和产品容器验收。
2. 保持格式身份、组成授权、Range、缓存和清理边界分离。
3. 新格式只引用公共准备和收尾规则，登记自己的准入、断言和最小证据。
