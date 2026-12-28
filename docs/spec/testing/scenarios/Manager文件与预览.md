# ADDP Online 场景：Manager 文件与预览

<a id="manager-文件与预览"></a>

[返回测试与验收总入口](../../addp测试与验收规范.md) · [T4 通用准入、取证与清理](../T4-Online验收规范.md)

## manager-internal-artifact-lineage

### 明确的验收 case

每个文件、容器、媒体、模型和点云 case 必须绑定真实 Runtime、Tenant、User、Engine、DataItem、source plan 和权限。Basic/Deep 扫描、Manager 读取、页面预览、原件下载和清理分层认定，注册或本地 Native 结果不能代替 Hosted 页面验收。

### NFS TIFF 元数据授权

先证明精确 Basic 组成，再分开 `metadata_read` 与 content `read`。Meta 只返回已证明结构，Manager 不按路径、同名文件或父目录补授权。

### 文件读取 case 的公共准备与收尾

隔离用户、受管 Runtime 和本轮临时目录只用于当前 case。成功、失败、取消、到期和撤权均核原件字节、缓存、NFS/MinIO、扫描、血缘和零残留。Host Gate、Runtime 与业务清理分开取证。

## 表格与科学容器

### GRIB2 单文件只读

每条消息视为独立二维 array，核网格、时间、层次、bitmap、单位、消息完整性和唯一数值出口。复杂模板、地图、导出和其他编码另验。[科学容器只读验收](科学容器只读验收.md#grib2-单文件只读)

### NetCDF 单文件只读

经典 CDF 和根组 NetCDF-4 只接受自包含、有界并已证明的变量/维度/filter。窗口最多 4096 格，原值、掩膜、属性和坐标轴保持原类型，未知 CRS 不定位。metadata_read 不授内容。[NetCDF 证据](科学容器只读验收.md#netcdf-单文件只读)

### Surfer GRD 读取

DSRB/DSBB/DSAA 由完整 framing 选择驱动，主文件限 64 MiB。拒绝未知或重复段、截断、尾随、无效尺寸、非有限值和未知 CRS 推断。四份样例分别核原值、节点位置、半像元边界和 mask。无 CRS 不开放地图，原件与页面分别验收，写出、旁文件和定位导出未覆盖。[历史证据](../evidence/资源读取与预览历史证据.md#surfer-6-ascii-扩展及四份-grd-读取--普通-user-hosted-t4)

### KML 实际页面导出

KML/GML/TopoJSON 的坐标、样式、外部引用、S3 Range、页面和下载分别验收，解析失败不生成半成品或旧结果。

### Avro 单文件表格读取

真实原件绑定 User/Tenant/Engine，metadata_read 不授行读取。首期只接受 `null`、`deflate`、`snappy` codec，不支持时拒绝。分页按稳定 schema/行序，批量 Transfer 走 TableReader/Writer，不能用样本 API 冒充全量。schema drift、源变化、截断和中断保留首败。[Avro 证据](../evidence/资源读取与预览历史证据.md#avro-单文件标量读取--hosted-验收)

### ORC 单文件表格 Hosted

平坦字段批量传输与嵌套对象/数组只读页面分开验收。平坦项核分页、物理回读、schema、空值和批量传输，嵌套项只核字段投影和页面。源内容、schema、codec 或字段顺序变化要求刷新或拒绝。报告保留固定版本、Job、失败、清理和未覆盖。[ORC 历史证据](../evidence/资源读取与预览历史证据.md#orc-对象与数组只读预览--nfsminio-普通-user-hosted-t4)

### Feather V2 基础标量独立 Hosted

只接受自包含 Arrow IPC，核类型、null、行数和页面。时间单位/时区/日期/毫秒精度保持声明，日期和 decimal 不用 JavaScript Number 改写。nested 和写出另验。[Feather 证据](../evidence/资源读取与预览历史证据.md#feather-v2-日期和定点小数)

### CSV/TSV GB18030 独立读取设置 case

编码由读取设置显式选择，不能从文件名猜测。分页、列名、空值和多字节边界保持原文，错误编码拒绝而不静默替换。页面与原件分开核验，客户端解析异常不能改写服务端结论；转换缓存和授权按本轮清理，写出与自动编码检测未覆盖。[GB18030 证据](../evidence/资源读取与预览历史证据.md#gb18030-独立正式-hosted-通过与产物复核)

## FileGDB、TIFF 与 ENVI

### FileGDB 实际页面导出

FileGDB whole item 由完整组成事实和精确成员权限控制，成员、分页、ZIP、页面和下载分别验收。

### MySQL FileGDB 实际页面导出

MySQL 是独立来源与权限 case，不能混用 NFS whole 组成或凭据。数据库和文件导出清理分开核。

### TIFF 无定位小图的 COG 布局回归

无 CRS 小图只允许原件和像元预览，不自动定位或补 EPSG。NFS 到期后页面和下载拒绝，MSK 只能作为已证明的同一 DataItem ref。浏览器核真实 canvas、像素、mask 和清理，不用受控画布替代真实页面。[TIFF 证据](../evidence/资源读取与预览历史证据.md#tiff-cog-布局误判--有界格式与未知状态修复)

### ENVI 双文件 COG（限定 Hosted 已验收）

ENVI 必须是同目录一份数据文件和一份 `.hdr`，两者完整、有界、无歧义。Grant 绑定两份 refs、大小、版本和 User，单成员、外部引用或组成变化拒绝。COG 是派生产物，源身份不改变；MinIO bucket/key、NFS 目录、到期、撤权、恢复和缓存逐项核验。HTML 只按目录读取仍拒绝，递归授权可读子目录。固定四个定位须核 ZIP 成员、字节数和摘要。[ENVI 证据](../evidence/资源读取与预览历史证据.md#envi-双文件读取与-cog-hosted-t4)

### IMG 原生扫描与 COG 快显

IMG/JPEG2000 由原生驱动识别，外部 sidecar、目录和远程引用不自动纳入。COG 是受管派生产物，无 CRS 只提供原件/元数据，不开放地图。页面与原件、缓存、授权和临时对象分别清理。[IMG/HFA 证据](../evidence/资源读取与预览历史证据.md#imgjpeg2000-独立媒体栅格-case--hosted-t4)

## 部署、模型转换与通用清理

沿 [T4 专用环境](../T4-Online验收规范.md#专用环境)部署 Runtime、私有工具包、NFS/MinIO 和容器。转换失败不得发布半成品。

### 点云与 PPTX

PointCloud 使用原生依赖、Conda 隔离和 COPC 工作目录。Document/PPTX 使用可信文件、独立 PDF 转换和产品容器隔离。开发可原生运行，产品部署仍按容器验收。

### 彩色 FBX 只读预览

核节点、材质、纹理、颜色和页面渲染。缺原始 GLB 或离线复核证据时保持未覆盖。

### MAX 模型 Hosted 验收

只认固定 Hosted 版本、正式镜像、私有工具包、模型加载和清理证据。[模型入口历史证据](../evidence/模型与三维历史证据.md)

### KML／GML／TopoJSON 的 S3 兼容消费

通过现行 S3 兼容入口和内容权限读取，Range、原件、页面和清理分别核验，不写死 bucket 名。

### 设备静态轨迹范围读取

核设备、时间、坐标、时区、精度、范围、CSV/JSON/GeoJSON 连续读取、预算、保护失效和源增长。迟到响应清旧，完整性失败不返回部分 JSON。[轨迹证据](../evidence/资源读取与预览历史证据.md#manager-静态轨迹历史证据)

### 表格、JSON 与八模型固定断言

按[格式证据](../evidence/资源读取与预览历史证据.md)区分 ORC 嵌套预览与平面搬运。八模型、JSON/GeoJSON、普通图片和路径空白各限当轮格式、权限、页面、物理产物和清理。

## 后续待办

补验真实页面、容量、原件下载、Hosted T4 和产品容器。新增格式复用公共条件，另列身份、组成授权、Range、缓存和最小证据。

\n## 兼容旧链接\n\n<a id="grib2-授权与来源"></a>\n<a id="grib2-逐消息数值"></a>\n<a id="grib2-页面切片与原件"></a>\n<a id="grib2-清理与未覆盖项"></a>\n<a id="grib2-验证与历史证据"></a>\n<a id="grib1-扩展验收待正式执行"></a>\n<a id="grib1-扩展验收限定正式-hosted通过"></a>\n<a id="netcdf-来源与权限"></a>\n<a id="netcdf-变量与切片"></a>\n<a id="netcdf-页面与原件"></a>\n<a id="netcdf-清理与未覆盖项"></a>\n<a id="netcdf-验证与历史证据"></a>\n<a id="部署模型转换与通用清理-1"></a>\n<a id="旧锚点与后续待办"></a>