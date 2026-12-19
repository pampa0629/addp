# ADDP Online 场景：Manager 与空间成果

[返回测试与验收总入口](../../addp测试与验收规范.md) · [T4 通用准入、取证与清理](../T4-Online验收规范.md)

本文是 Manager 空间成果的场景索引。正文只保留长期有效的运行准入、独有数学判据、代表性证据、关键失败和未覆盖项；逐轮轮询、重复构建、重复清理和历史跟进改为引用原始 Job 或对应专题。

## 导航与分工

- 文件、科学容器、表格和媒体读取见 [Manager 文件与预览](Manager文件与预览.md) 与 [科学容器只读验收](科学容器只读验收.md)。
- 栅格算子契约见 [栅格算子契约](../../workflow/栅格算子契约.md)，矢量契约见 [矢量算子契约](../../workflow/矢量算子契约.md)。分区、邻域、密度、邻近距离、D8 和 DEM 独立矩阵不在此重复。
- 本文保留 Manager 侧部署、持久化、扫描血缘、成果回读和 Hosted 证据边界。实现状态以固定版本和对应证据为准，未执行或取消不算通过。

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
<a id="max-模型-hosted-验收"></a>
<a id="kmlgmltopojson-的-s3-兼容消费"></a>
<a id="设备静态轨迹范围读取"></a>
<a id="表格json-与八模型固定断言"></a>
<a id="manager-文件与预览"></a>
<a id="grib2-单文件只读"></a>
<a id="grib2-授权与来源"></a>
<a id="grib2-逐消息数值"></a>
<a id="grib2-页面切片与原件"></a>
<a id="grib2-清理与未覆盖项"></a>
<a id="grib2-验证与历史证据"></a>
<a id="netcdf-单文件只读"></a>
<a id="netcdf-来源与权限"></a>
<a id="netcdf-变量与切片"></a>
<a id="netcdf-页面与原件"></a>
<a id="netcdf-清理与未覆盖项"></a>
<a id="netcdf-验证与历史证据"></a>
<a id="拓扑构面面叠面缝悬点与线叠持久化vector-topology-persistence"></a>
<a id="拓扑持久化公共要求"></a>
<a id="主场景的固定输入输出与扫描血缘"></a>
<a id="主场景的独有几何断言"></a>
<a id="主场景报告失败证据与历史范围"></a>
<a id="多距缓冲独立场景"></a>
<a id="重合规整独立场景"></a>
<a id="重合规整与链路合并独立组合"></a>
<a id="面界提取独立普通用户场景"></a>
<a id="面界提取参数诊断独立实页"></a>
<a id="线端修剪独立普通user验收"></a>
<a id="算子参数错误独立普通-user-实页"></a>
<a id="近接检查独立双源-point-成果"></a>
<a id="线端延伸独立双源双成果"></a>
<a id="端点吸附独立线与point双成果"></a>
<a id="差集融合叠加与节点提取的专项授权边界"></a>
<a id="几何差集独立普通用户验收"></a>
<a id="融合几何独立普通用户验收"></a>
<a id="相交叠加独立普通用户验收"></a>
<a id="节点提取独立普通用户验收"></a>
<a id="nfs-geopackage-血缘权限专项验收"></a>
<a id="顶点提取独立场景"></a>
<a id="面邻检查独立普通用户场景polygon-adjacency"></a>
<a id="面邻准备批准与持久事实"></a>
<a id="面邻只读负例与失败原件"></a>
<a id="矢量拓扑持久化"></a>
<a id="raster-workflow"></a>
<a id="镶嵌-whole-的-basic-重扫收敛"></a>
<a id="whole-重扫身份与断言"></a>
<a id="whole-元数据授权与受限快照"></a>
<a id="whole-专业-dto-与血缘投影"></a>
<a id="部署与主场景"></a>
<a id="栅格主场景运行准入"></a>
<a id="栅格主场景计算矩阵"></a>
<a id="栅格主场景元数据授权与事实取证"></a>
<a id="栅格主场景失败补偿与退出"></a>
<a id="栅格主场景固定结果与验收边界"></a>
<a id="普通-pngjpeg-页面导出"></a>
<a id="多来源计算与页面构图"></a>
<a id="多源加权与rgb合成"></a>
<a id="普通用户页面多选构图"></a>
<a id="分支血缘与源撤权"></a>
<a id="重分类与整数分组聚合"></a>
<a id="重分类规则与缺值"></a>
<a id="整数分组与精度"></a>
<a id="扩展阶段计数与验收边界"></a>
<a id="外部裁剪轮廓与局部更新"></a>
<a id="区域外裁剪持久化cog"></a>
<a id="有效像元轮廓只读geojson"></a>
<a id="局部更新持久化cog"></a>
<a id="阶段清单与固定结果"></a>
<a id="栅格工作流"></a>
<a id="分类栅格小斑块筛除独立-hosted-验收"></a>
<a id="分类小斑块筛除平方米面积阈值独立-hosted-验收"></a>
<a id="分类小斑块筛除指定类别保护独立-hosted-验收"></a>
<a id="raster-thin-persistence"></a>
<a id="raster-boundary-clean-persistence"></a>
<a id="raster-boundary-clean-two-rounds-persistence"></a>
<a id="分类栅格连通斑块编号独立验收"></a>
<a id="分类栅格与形态处理"></a>
<a id="raster-zonal-statistics-persistence"></a>
<a id="整数分区统计四条成功dag"></a>
<a id="非法波段与不同网格失败"></a>
<a id="独立csv核验与扫描血缘"></a>
<a id="固定hosted结果与范围"></a>
<a id="栅格分区加权统计独立-hosted-验收"></a>
<a id="栅格分区加权总体标准差独立-hosted-验收"></a>
<a id="栅格分区百分位独立-hosted-验收"></a>
<a id="栅格分区多百分位独立保存验收"></a>
<a id="栅格分区分类频数独立保存验收"></a>
<a id="vector-zonal-statistics-persistence"></a>
<a id="三条-geopackage-dag"></a>
<a id="独立物理核验"></a>
<a id="精确扫描与执行血缘"></a>
<a id="矢量面分区加权统计独立-hosted-验收"></a>
<a id="矢量面分区加权总体标准差独立-hosted-验收"></a>
<a id="矢量面分区面积加权统计独立-hosted-验收"></a>
<a id="矢量面分区面积加权总体标准差独立验收"></a>
<a id="矢量面分区百分位独立-hosted-验收"></a>
<a id="矢量面分区多百分位独立保存验收"></a>
<a id="矢量面分区分类频数持久化"></a>
<a id="vector-zonal-class-frequency-persistence"></a>
<a id="分区统计"></a>
<a id="失败清理与验收边界"></a>
<a id="邻域与-idw-专项共同要求"></a>
<a id="邻域参数与专项范围"></a>
<a id="三种邻域加权方法的共同复核"></a>
<a id="三种加权方法的矩阵与拒绝条件"></a>
<a id="邻域加权求和独立-hosted-验收"></a>
<a id="邻域加权总体标准差独立-hosted-验收"></a>
<a id="邻域加权均值独立-hosted-验收"></a>
<a id="raster-focal-statistics-persistence"></a>
<a id="邻域输入与六条成功链"></a>
<a id="非法波段与窗口失败"></a>
<a id="独立numpy核验"></a>
<a id="邻域固定证据与未覆盖范围"></a>
<a id="raster-focal-percentile-persistence"></a>
<a id="百分位16条成功链"></a>
<a id="18类输入与36次准确失败"></a>
<a id="fraction独立期望与精度"></a>
<a id="712次全检与原件保真"></a>
<a id="raster-focal-variety-persistence"></a>
<a id="种类数成功矩阵与有效性"></a>
<a id="28次准确失败与诊断归属"></a>
<a id="独立预期与584次全检"></a>
<a id="冻结归档与验收边界"></a>
<a id="77-像元方窗独立-hosted-验收"></a>
<a id="米制圆形邻域统计独立验收"></a>
<a id="正交旋转网格米制圆形邻域统计独立验收"></a>
<a id="米制加权圆窗独立-hosted-验收"></a>
<a id="点数据idw插值独立-hosted-验收"></a>
<a id="idw最少支撑点数独立-hosted-验收"></a>
<a id="idw距离幂次独立-hosted-验收"></a>
<a id="idw最近n个支撑点独立-hosted-验收"></a>
<a id="邻域多百分位独立保存验收"></a>
<a id="邻域统计与-idw"></a>
<a id="raster-proximity-persistence"></a>
<a id="单位与网格"></a>
<a id="独立距离核验与扫描血缘"></a>
<a id="失败清理与验收边界-1"></a>
<a id="非方形像元邻近距离独立验收"></a>
<a id="正交旋转网格邻近距离独立保存"></a>
<a id="邻近距离"></a>
<a id="整幅栅格百分位统计独立-hosted-验收"></a>
<a id="整幅栅格多百分位独立-hosted-验收"></a>
<a id="整幅栅格百分位统计"></a>
<a id="点位栅格采样独立验收"></a>
<a id="双线性点位栅格采样独立验收"></a>
<a id="沿线栅格采样持久化"></a>
<a id="raster-sample-lines-persistence"></a>
<a id="栅格采样"></a>
<a id="点线密度专项共同要求"></a>
<a id="密度专项数量矩阵"></a>
<a id="点密度显式非负权重独立-hosted-验收"></a>
<a id="米制点核密度独立-hosted-验收"></a>
<a id="米制四次线核密度独立-hosted-验收"></a>
<a id="线密度显式非负权重独立-hosted-验收"></a>
<a id="米制圆形线密度栅格独立-hosted-验收"></a>
<a id="米制圆形点密度栅格独立-hosted-验收"></a>
<a id="点线密度"></a>
<a id="dem-两点通视独立-hosted-验收"></a>
<a id="dem-单观察点可视域独立-hosted-验收"></a>
<a id="正交旋转网格通视与可视域独立-hosted-验收"></a>
<a id="dem-通视与可视域"></a>
<a id="平均剖面与切向曲率共同验收边界"></a>
<a id="dem-平均曲率独立-hosted-验收"></a>
<a id="dem-剖面曲率独立-hosted-验收"></a>
<a id="dem-切向曲率独立-hosted-验收"></a>
<a id="dem-平面曲率独立-hosted-验收"></a>
<a id="dem-地形位置指数tpi独立-hosted-验收"></a>
<a id="填挖方与tpi受控血缘取证修复"></a>
<a id="tpi验收计时与本轮独立期望值缓存"></a>
<a id="dem-地形崎岖度tri独立-hosted-验收"></a>
<a id="dem-地形粗糙度独立-hosted-验收"></a>
<a id="dem-曲率与地形指标"></a>
<a id="水文专项的固定结果与待验边界"></a>
<a id="raster-fill-depressions-persistence"></a>
<a id="dem-d8-流向持久化"></a>
<a id="d8-汇流累积持久化"></a>
<a id="d8-下游流长持久化"></a>
<a id="d8-汇水分区持久化"></a>
<a id="d8-上游最长流长持久化"></a>
<a id="raster-stream-order-d8-persistence"></a>
<a id="raster-flow-accumulation-weighted-d8-persistence"></a>
<a id="raster-watershed-d8-persistence"></a>
<a id="d8-河段编号独立持久化"></a>
<a id="shreve-独立持久化验收"></a>
<a id="d8-河网转矢量线独立-hosted-验收"></a>
<a id="raster-snap-pour-points-persistence"></a>
<a id="raster-subcatchments-d8-persistence"></a>
<a id="raster-flow-accumulation-area-d8-persistence"></a>
<a id="raster-distance-to-stream-d8-persistence"></a>
<a id="raster-hand-d8-persistence"></a>
<a id="d8流长统一入口的既有验收适配"></a>
<a id="d8-水文分析"></a>
<a id="独立持久化专项公共前提"></a>
<a id="成果与退出的共用核验"></a>
<a id="独立持久化专项验证入口"></a>
<a id="实际成果与血缘核对"></a>
<a id="水文与分区统计专项共同要求"></a>
<a id="DEM专项共同验收边界"></a>
<a id="本组独立专项的核验与证据边界"></a>

## 独立持久化专项公共前提

<a id="独立持久化专项公共前提"></a>

- 手工 Hosted Linux x86_64，独占生命周期、同源 GeoPython Runtime 和当轮 NFS。Runtime 写入路径与 Meta 原生 NFS 读取分别核对。普通栅格执行者沿用 12 项权限，拓扑按专节声明。
- 源无 DataItem 时只经 Meta／System 集中扫描。准备者、普通 User、限时 `metadata_read` 和撤权必须分开取证。不得接管个人服务、改权限、扩预算、重试或用夜间调度制造结果。
- 每个专项必须有独立期望和物理回读。CSV／COG／GeoPackage 的大小与 SHA-256 以实际原件为准，禁止补造 RasterArtifact、COG 或第三方摘要。
- 扫描绑定父 execution、User／Tenant／Engine，`derive` 只记录当次真实输入。Monitor、Meta 关系和公开投影分开核对。
- 失败用例核结构化错误、首个失败阶段、零新增执行／成果／扫描和清理结果。成功、失败、取消、跳过和未执行分开记录。

### 成果与退出的共用核验

<a id="成果与退出的共用核验"></a>

成果必须同时满足独立 oracle、原件回读、正式扫描、同次血缘、授权到期／撤权复核和零残留。工作目录、缓存、NFS、Runtime、镜像、registry、业务 DELETE 和 Infra 退出分别取证。清理失败判该专项未完成。UI、容量、公开入口、其他影像格式和当前 HEAD 另验。

### 独立持久化专项验证入口

<a id="独立持久化专项验证入口"></a>

| 专项 | 标准入口 | 独立核验 |
| --- | --- | --- |
| 矢量栅格化 | `make test-vector-rasterize-online-runner` | COG 像元、mask、布局和篡改拒绝 |
| 栅格／矢量分区 | 对应 `make test-*-zonal-*-online-runner` | CSV／GeoPackage、数学核、拒绝矩阵 |
| 邻域／邻近距离 | 对应 `make test-raster-focal-*`、`make test-raster-proximity-online-runner` | GDAL 原件、mask、单位和网格 |
| DEM／水文 | 对应专题 Runner 和 `make test-geopython-workflow` | 独立几何／高程／水文 oracle |
| 容量与磁盘压力 | `make test-raster-nibble-capacity-online-runner`、`make test-raster-disk-pressure-online-runner` | cgroup、loop／ext4、失败清理 |

## 栅格与持久化场景

### 等值线持久化 `raster-contour-persistence`

`raster_load → raster_contour → save` 保存 NFS 单文件 GeoPackage。独立 EPSG:3857 倾斜平面核 LineString、高程集合、Float64、CRS、唯一文件和无 sidecar；`replace` 只在目标不存在时作为成功条件，覆盖冲突另验。源手扫、目标 Develop 自动扫、当次血缘和自动清理必须齐全。

固定 `54acffb1c` 的 [Hosted Job](https://github.com/pampa0629/addp/actions/runs/39097413643/job/117586617847)通过两种等值线模式、物理大小、扫描、血缘和清理。Manager 实页、业务 DELETE、Range、覆盖冲突和容量未覆盖。

### 分类转面 `raster-polygonize-persistence`

保留四邻接、八邻接和重分类后三条 DAG。独立 flood-fill／逐像元并集核连通区、孔洞、mask／alpha、NoData、Int64 class、CRS 和 MultiPolygon，禁止使用产品 Polygonize 作为唯一 oracle。目标 GeoPackage 只接受自动扫描、当次血缘和逐字节回读。

固定 `6cd2bb7b0` 的 [Hosted Job](https://github.com/pampa0629/addp/actions/runs/39145104800/job/117727243351)通过三链。NFS 客户端写、Manager 绘制、HTTP Range、业务 DELETE、覆盖冲突和容量另验。

### 矢量栅格化 `vector-rasterize-persistence`

三条成功链分别覆盖属性值中心、常量 `all_touched` 和分类转面回写。两源只手扫，目标自动扫，独立核像元值、mask、NaN、Float64、旋转网格和 COG 布局。非法字段拒绝不得改变既有成果或扫描。

固定 `764bf53a9` 的 [Hosted Job](https://github.com/pampa0629/addp/actions/runs/39207785953/job/117914293518)通过，三份 COG 的严格大小为 824／819／847 字节，清理和 Infra 零残留。Manager 绘制、客户端写、Range、业务 DELETE、覆盖冲突和容量未覆盖。

### 分类蚕食容量与临时磁盘 `raster-nibble-capacity` / `raster-disk-pressure`

蚕食容量场景固定 4 CPU、2 GiB、无额外 swap、4,096²／10,980² 供体网格和 10,800 秒业务预算，核并行上限、cgroup 内存、OOM、VmHWM、资源排空和策略恢复。临时磁盘场景固定 4 GiB loop／ext4，核逻辑长度、实际分配、required／available／pending／safety、计算前／编码前拒绝及释放后原 DAG 恢复。

蚕食固定 `d12960c06e4e41a21c821780ec99f8fd7677c98a` 的 [Hosted Job](https://github.com/pampa0629/addp/actions/runs/39408596156/job/118580519411)通过 8 组／16 链、1,098,700,928 像元和零残留。磁盘压力固定 `abe40005e` 的 [Hosted Job](https://github.com/pampa0629/addp/actions/runs/46024395857/job/140591943744)通过 8 执行、低盘拒绝、恢复和清理。

磁盘压力历史中曾出现 loop 分配下降、初始化后公开详情断言失败和六条未提交。保留首败及修复原因，不能将部分提交或只读资源证明记为完整业务通过。

## 水文、分区与 DEM 场景边界

<a id="水文与分区统计专项共同要求"></a>

水文／分区专项沿上述公共前提，各自 600 秒，使用独立数学 oracle、原件 SHA、正式扫描和同次血缘。具体矩阵分别见 [D8 水文分析](D8水文分析.md)、[分区统计](分区统计.md)、[邻域统计与 IDW](邻域统计与IDW.md)、[点线密度](点线密度.md)、[DEM 曲率与地形指标](DEM曲率与地形指标.md) 和 [邻近距离](邻近距离.md)。本文只登记 Manager 侧共同边界，不重复各专题的逐项拒绝矩阵。

<a id="实际成果与血缘核对"></a>

独立回读必须覆盖像元／表格／几何、网格／CRS／缺定位、类型、mask、单位、Meta／物理大小和源／成果 SHA。COG 需核实际 nearest 概览，CSV／GeoPackage 不得用第三方大小或重复 child 补齐证据。拒绝矩阵、扫描和血缘只能引用当次真实输入。

<a id="DEM专项共同验收边界"></a>

DEM 填挖方、表面积、TWI／SPI、曲率、TPI／TRI、坡度、坡向和晕渲均为独立 suite。常见边界是 519×515、多波段、第二高程带、NoData／mask／alpha、合法零、大基值、米／英尺和旋转仿射。TPI／TRI／填挖方保持存储值精度，曲率按专节容差，禁止用产品算法替代独立核。

| 场景 | 固定结论与证据 | 未覆盖／首败 |
| --- | --- | --- |
| 双 DEM 填挖方 | `a26d758daab9149e6fdda628aa202957d9245906` 通过 12 条 CSV、36 次拒绝、计数守恒和零残留。[Hosted Job](https://github.com/pampa0629/addp/actions/runs/40635872131/job/122642597594) | 早期两轮首条血缘失败仍保留；源 TIFF 未归档。 |
| DEM 三维表面积 | `4b73cb7f1` Hosted 复验通过 12 条 CSV、510 次全检、48 次物理调用和 37 笔撤权。[Hosted Job](https://github.com/pampa0629/addp/actions/runs/47313314994/job/144973938478) | 首跑因 Float64 预览比较失败，缺第 10 份完整回读，不能回填为通过。 |
| TWI／SPI | TWI `128a5330782` 与 SPI `b9ab02ab87a4ab0a068c075a4c74155c4d5ec8d0` 均按独立 Lambert／面积核和 600 秒边界验收，SPI [Hosted Job](https://github.com/pampa0629/addp/actions/runs/46239942257/job/141274238156)。 | TWI 仅隔离身份 Go T1 和限定 Hosted；通用 GDAL 中止缺陷另验。 |
| 旋转 DEM 坡度 | `a592b1b15274b616e1c5c42865781d672500d253` 通过 16 链、36 次拒绝、712 全检和 35 笔撤权。[Hosted Job](https://github.com/pampa0629/addp/actions/runs/46217187902/job/141203857839) | 前两轮缺原 HTTP／堆栈，首败和缺证范围保留。 |
| 旋转 DEM 坡向／晕渲 | 坡向 16 链、680 全检；晕渲 16 链、680 全检，分别按 Horn／光源独立核，保留六仿射、CRS、mask 和 nearest。 | UI、容量和部分公开入口仍需独立复验。 |

## 其他 Manager 入口

- PMTiles 发布必须冻结 Business 存储 item 指纹、PMTiles v3 header、范围和对象路径，运行时经 Service Range Read，不能引用 infra 快显缓存。
- 点云、三维模型、科学容器、表格和图片入口统一回到 Manager 文件与预览专题。本文只保留其与空间成果的部署、授权和清理边界。
- `manager-hybrid-search`、`vector-pmtiles-workflow`、端点吸附、分类蚕食和媒体历史证据保留为独立导航，不在本页复制过程记录。

## 本组独立专项的核验与证据边界

<a id="本组独立专项的核验与证据边界"></a>

本组只维护固定版本、代表性 Job、已验证范围、首败／未覆盖项和旧导航。新增专项必须登记独有数学判据、权限、清理和最小证据；公共准备、扫描、血缘和撤权规则引用本页。Hosted 页面、容量、业务 DELETE、公开 HTTPS、客户端下载和当前 HEAD 不得由本页的 Native／CI 结果替代。

## 旧锚点兼容

原始长文档中的场景锚点统一保留在本文顶部，继续指向本页结论和对应外部专题。没有独立结论的历史流水不再维护，原始 Job／ZIP 仍作为证据来源。

## 后续待办

1. 补齐仍标为未覆盖的 UI、容量、公开入口、客户端写和真实 Hosted 业务矩阵。
2. 对首败只追加最终结论、固定版本、Job、清理和未覆盖范围，不恢复逐轮过程。
3. 新增场景只维护独有约束和代表性证据，公共规则引用本页或正式算子契约。
