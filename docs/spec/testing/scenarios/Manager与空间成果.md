# ADDP Online 场景：Manager与空间成果

[返回测试与验收总入口](../../addp测试与验收规范.md)

[T4 通用准入、取证与清理](../T4-Online验收规范.md)

[文件读取与收尾](Manager文件与预览.md#文件读取-case-的公共准备与收尾) · [持久化前提](#独立持久化专项公共前提) · [Runner／Native](#独立持久化专项验证入口) · [水文与分区](#水文与分区统计专项共同要求) · [水文固定结果](D8水文分析.md#水文专项的固定结果与待验边界) · [邻域与 IDW](邻域统计与IDW.md#邻域与-idw-专项共同要求)

旧锚点随场景导航保留。各专题列明权限、证据及未覆盖项。

| 内容 | 场景入口 |
| --- | --- |
| <a id="manager-internal-artifact-lineage"></a><a id="明确的验收-case"></a><a id="文件读取-case-的公共准备与收尾"></a><a id="surfer-grd-读取"></a><a id="grd-格式准入"></a><a id="grd-四份样例"></a><a id="grd-页面与原件"></a><a id="grd-清理与能力边界"></a><a id="grd-分版本证据"></a><a id="kml-实际页面导出"></a><a id="avro-单文件表格读取"></a><a id="avro-来源与权限"></a><a id="avro-三种-codec"></a><a id="avro-分页与批量传输"></a><a id="avro-清理与未覆盖项"></a><a id="avro-验证与历史证据"></a><a id="orc-单文件表格-hosted"></a><a id="orc-入口与权限"></a><a id="orc-平坦字段与批量传输"></a><a id="orc-嵌套对象与数组只读"></a><a id="orc-源变化与读取限制"></a><a id="orc-清理与报告"></a><a id="orc-分层验证与历史证据"></a><a id="feather-v2-基础标量独立-hosted"></a><a id="feather-身份与基础标量"></a><a id="feather-时间字段"></a><a id="feather-日期与定点小数"></a><a id="feather-清理与未覆盖项"></a><a id="feather-分版本证据"></a><a id="csvtsv-gb18030-独立读取设置-case"></a><a id="gb18030-身份与来源准备"></a><a id="gb18030-结构与内容投影"></a><a id="gb18030-页面读取与原件"></a><a id="gb18030-清理与能力边界"></a><a id="gb18030-分层验证与历史证据"></a><a id="filegdb-实际页面导出"></a><a id="mysql-filegdb-实际页面导出"></a><a id="tiff-无定位小图的-cog-布局回归"></a><a id="tiff-minio-无定位小图"></a><a id="tiff-nfs-渲染与自然到期"></a><a id="tiff-msk-组成扩展"></a><a id="tiff-组成的浏览器画布断言"></a><a id="tiff-清理与共同边界"></a><a id="tiff-分版本证据"></a><a id="envi-双文件-cog限定-hosted-已验收"></a><a id="envi-身份与来源"></a><a id="envi-精确组成授权"></a><a id="envi-minio-持续节点授权"></a><a id="envi-cog-与缓存"></a><a id="envi-撤权恢复与组成变化"></a><a id="envi-清理与失败"></a><a id="envi-验证与历史证据"></a><a id="img-原生扫描与-cog-快显"></a><a id="imgjpeg2000-正文分工与来源"></a><a id="imgjpeg2000-cog-与缓存"></a><a id="imgjpeg2000-页面与原件"></a><a id="imgjpeg2000-清理与验证"></a><a id="imgjpeg2000-历史证据与未覆盖项"></a><a id="部署模型转换与通用清理"></a><a id="点云与-pptx"></a><a id="彩色-fbx-只读预览"></a><a id="max-模型-hosted-验收"></a><a id="kmlgmltopojson-的-s3-兼容消费"></a><a id="设备静态轨迹范围读取"></a><a id="表格json-与八模型固定断言"></a><a id="manager-文件与预览"></a>Manager 与文件 | [内部产物与 case](Manager文件与预览.md#manager-internal-artifact-lineage) · [混合检索](#manager-hybrid-search) · [KML／GML／TopoJSON S3](Manager文件与预览.md#kmlgmltopojson-的-s3-兼容消费) · [设备静态轨迹](Manager文件与预览.md#设备静态轨迹范围读取) |
| 表格读取 | [ORC 单文件](Manager文件与预览.md#orc-单文件表格-hosted) · [Avro 单文件](Manager文件与预览.md#avro-单文件表格读取) · [Feather V2](Manager文件与预览.md#feather-v2-基础标量独立-hosted) · [CSV／TSV GB18030 读取设置](Manager文件与预览.md#csvtsv-gb18030-独立读取设置-case) |
| 表格历史证据 | [ORC 平坦传输／嵌套只读](Manager文件与预览.md#orc-分层验证与历史证据) · [Avro 首轮／复验](Manager文件与预览.md#avro-验证与历史证据) · [Feather 分版本](Manager文件与预览.md#feather-分版本证据) · [GB18030 本地／Hosted](Manager文件与预览.md#gb18030-分层验证与历史证据) |
| <a id="grib2-单文件只读"></a><a id="grib2-授权与来源"></a><a id="grib2-逐消息数值"></a><a id="grib2-页面切片与原件"></a><a id="grib2-清理与未覆盖项"></a><a id="grib2-验证与历史证据"></a><a id="netcdf-单文件只读"></a><a id="netcdf-来源与权限"></a><a id="netcdf-变量与切片"></a><a id="netcdf-页面与原件"></a><a id="netcdf-清理与未覆盖项"></a><a id="netcdf-验证与历史证据"></a>媒体与容器读取 | [NetCDF](科学容器只读验收.md#netcdf-单文件只读) · [GRIB2](科学容器只读验收.md#grib2-单文件只读) · [ENVI 双文件 COG](Manager文件与预览.md#envi-双文件-cog限定-hosted-已验收) · [Surfer GRD](Manager文件与预览.md#surfer-grd-读取) |
| 媒体读取历史证据 | [NetCDF 授权契约适配](../evidence/资源读取与预览历史证据.md#netcdf-当前元数据授权契约适配--限定正式-hosted-通过) · [GRIB2 数值与页面](../evidence/资源读取与预览历史证据.md#grib2-单文件读取与切片--数值通过及页面收口) · [ENVI 精确组成](../evidence/资源读取与预览历史证据.md#envi-精确双文件现行权限正式复验通过2026-11-04) · [ENVI MinIO 节点](../evidence/资源读取与预览历史证据.md#envi-minio-持续节点新建文件及到期独立-hosted-通过2026-11-04) · [Surfer 四份 GRD](../evidence/资源读取与预览历史证据.md#surfer-6-ascii-扩展及四份-grd-读取--普通-user-hosted-t4) |
| <a id="拓扑构面面叠面缝悬点与线叠持久化vector-topology-persistence"></a><a id="拓扑持久化公共要求"></a><a id="主场景的固定输入输出与扫描血缘"></a><a id="主场景的独有几何断言"></a><a id="主场景报告失败证据与历史范围"></a><a id="多距缓冲独立场景"></a><a id="重合规整独立场景"></a><a id="重合规整与链路合并独立组合"></a><a id="面界提取独立普通用户场景"></a><a id="面界提取参数诊断独立实页"></a><a id="线端修剪独立普通user验收"></a><a id="算子参数错误独立普通-user-实页"></a><a id="近接检查独立双源-point-成果"></a><a id="线端延伸独立双源双成果"></a><a id="端点吸附独立线与point双成果"></a><a id="差集融合叠加与节点提取的专项授权边界"></a><a id="几何差集独立普通用户验收"></a><a id="融合几何独立普通用户验收"></a><a id="相交叠加独立普通用户验收"></a><a id="节点提取独立普通用户验收"></a><a id="nfs-geopackage-血缘权限专项验收"></a><a id="顶点提取独立场景"></a><a id="面邻检查独立普通用户场景polygon-adjacency"></a><a id="面邻准备批准与持久事实"></a><a id="面邻只读负例与失败原件"></a><a id="矢量拓扑持久化"></a>矢量与地图 | [拓扑持久化](矢量拓扑持久化.md#拓扑构面面叠面缝悬点与线叠持久化vector-topology-persistence) · [重合规整](矢量拓扑持久化.md#重合规整独立场景) · [PMTiles 工作流](#vector-pmtiles-workflow) |
| <a id="raster-workflow"></a><a id="镶嵌-whole-的-basic-重扫收敛"></a><a id="whole-重扫身份与断言"></a><a id="whole-元数据授权与受限快照"></a><a id="whole-专业-dto-与血缘投影"></a><a id="部署与主场景"></a><a id="栅格主场景运行准入"></a><a id="栅格主场景计算矩阵"></a><a id="栅格主场景元数据授权与事实取证"></a><a id="栅格主场景失败补偿与退出"></a><a id="栅格主场景固定结果与验收边界"></a><a id="普通-pngjpeg-页面导出"></a><a id="多来源计算与页面构图"></a><a id="多源加权与rgb合成"></a><a id="普通用户页面多选构图"></a><a id="分支血缘与源撤权"></a><a id="重分类与整数分组聚合"></a><a id="重分类规则与缺值"></a><a id="整数分组与精度"></a><a id="扩展阶段计数与验收边界"></a><a id="外部裁剪轮廓与局部更新"></a><a id="区域外裁剪持久化cog"></a><a id="有效像元轮廓只读geojson"></a><a id="局部更新持久化cog"></a><a id="阶段清单与固定结果"></a><a id="栅格工作流"></a><a id="分类栅格小斑块筛除独立-hosted-验收"></a><a id="分类小斑块筛除平方米面积阈值独立-hosted-验收"></a><a id="分类小斑块筛除指定类别保护独立-hosted-验收"></a><a id="raster-thin-persistence"></a><a id="raster-boundary-clean-persistence"></a><a id="raster-boundary-clean-two-rounds-persistence"></a><a id="分类栅格连通斑块编号独立验收"></a><a id="分类栅格与形态处理"></a>栅格流程与持久化 | [分类栅格与形态处理](分类栅格与形态处理.md) · [Raster 工作流](栅格工作流.md#raster-workflow) · [等值线](#raster-contour-persistence) · [分类转面](#raster-polygonize-persistence) · [矢量栅格化](#vector-rasterize-persistence) · [整数分区统计](分区统计.md#raster-zonal-statistics-persistence) · [邻域统计](邻域统计与IDW.md#raster-focal-statistics-persistence) · [邻域百分位](邻域统计与IDW.md#raster-focal-percentile-persistence) · [邻域分类种类数](邻域统计与IDW.md#raster-focal-variety-persistence) · [筛除分类保护](分类栅格与形态处理.md#分类小斑块筛除指定类别保护独立-hosted-验收) · [筛除面积阈值](分类栅格与形态处理.md#分类小斑块筛除平方米面积阈值独立-hosted-验收) · [矢量分区统计](分区统计.md#vector-zonal-statistics-persistence) · [邻近距离](邻近距离.md#raster-proximity-persistence) · [细化](分类栅格与形态处理.md#raster-thin-persistence) · [边界清理](分类栅格与形态处理.md#raster-boundary-clean-persistence) |
| <a id="raster-zonal-statistics-persistence"></a><a id="整数分区统计四条成功dag"></a><a id="非法波段与不同网格失败"></a><a id="独立csv核验与扫描血缘"></a><a id="固定hosted结果与范围"></a><a id="栅格分区加权统计独立-hosted-验收"></a><a id="栅格分区加权总体标准差独立-hosted-验收"></a><a id="栅格分区百分位独立-hosted-验收"></a><a id="栅格分区多百分位独立保存验收"></a><a id="栅格分区分类频数独立保存验收"></a><a id="vector-zonal-statistics-persistence"></a><a id="三条-geopackage-dag"></a><a id="独立物理核验"></a><a id="精确扫描与执行血缘"></a><a id="矢量面分区加权统计独立-hosted-验收"></a><a id="矢量面分区加权总体标准差独立-hosted-验收"></a><a id="矢量面分区面积加权统计独立-hosted-验收"></a><a id="矢量面分区面积加权总体标准差独立验收"></a><a id="矢量面分区百分位独立-hosted-验收"></a><a id="矢量面分区多百分位独立保存验收"></a><a id="矢量面分区分类频数持久化"></a><a id="vector-zonal-class-frequency-persistence"></a><a id="分区统计"></a><a id="失败清理与验收边界"></a>分区统计 | [栅格／矢量面、加权、百分位与分类频数](分区统计.md) · [失败、清理与验收边界](分区统计.md#失败清理与验收边界) |
| <a id="邻域与-idw-专项共同要求"></a><a id="邻域参数与专项范围"></a><a id="三种邻域加权方法的共同复核"></a><a id="三种加权方法的矩阵与拒绝条件"></a><a id="邻域加权求和独立-hosted-验收"></a><a id="邻域加权总体标准差独立-hosted-验收"></a><a id="邻域加权均值独立-hosted-验收"></a><a id="raster-focal-statistics-persistence"></a><a id="邻域输入与六条成功链"></a><a id="非法波段与窗口失败"></a><a id="独立numpy核验"></a><a id="邻域固定证据与未覆盖范围"></a><a id="raster-focal-percentile-persistence"></a><a id="百分位16条成功链"></a><a id="18类输入与36次准确失败"></a><a id="fraction独立期望与精度"></a><a id="712次全检与原件保真"></a><a id="raster-focal-variety-persistence"></a><a id="种类数成功矩阵与有效性"></a><a id="28次准确失败与诊断归属"></a><a id="独立预期与584次全检"></a><a id="冻结归档与验收边界"></a><a id="77-像元方窗独立-hosted-验收"></a><a id="米制圆形邻域统计独立验收"></a><a id="正交旋转网格米制圆形邻域统计独立验收"></a><a id="米制加权圆窗独立-hosted-验收"></a><a id="点数据idw插值独立-hosted-验收"></a><a id="idw最少支撑点数独立-hosted-验收"></a><a id="idw距离幂次独立-hosted-验收"></a><a id="idw最近n个支撑点独立-hosted-验收"></a><a id="邻域多百分位独立保存验收"></a><a id="邻域统计与-idw"></a>邻域与插值专项 | [三种加权方法共同复核](邻域统计与IDW.md#三种邻域加权方法的共同复核) · [7×7方窗](邻域统计与IDW.md#77-像元方窗独立-hosted-验收) · [米制圆窗](邻域统计与IDW.md#米制圆形邻域统计独立验收) · [多百分位](邻域统计与IDW.md#邻域多百分位独立保存验收) · [IDW基础](邻域统计与IDW.md#点数据idw插值独立-hosted-验收) · [最少支撑](邻域统计与IDW.md#idw最少支撑点数独立-hosted-验收) · [最近N点](邻域统计与IDW.md#idw最近n个支撑点独立-hosted-验收) · [距离幂次](邻域统计与IDW.md#idw距离幂次独立-hosted-验收) |
| <a id="raster-proximity-persistence"></a><a id="单位与网格"></a><a id="独立距离核验与扫描血缘"></a><a id="失败清理与验收边界-1"></a><a id="非方形像元邻近距离独立验收"></a><a id="正交旋转网格邻近距离独立保存"></a><a id="邻近距离"></a>邻近距离专项 | [基础方形](邻近距离.md#raster-proximity-persistence) · [北向非方形](邻近距离.md#非方形像元邻近距离独立验收) · [正交旋转](邻近距离.md#正交旋转网格邻近距离独立保存) |
| <a id="整幅栅格百分位统计独立-hosted-验收"></a><a id="整幅栅格多百分位独立-hosted-验收"></a><a id="整幅栅格百分位统计"></a>整幅只读统计 | [单元素百分位](整幅栅格百分位统计.md#整幅栅格百分位统计独立-hosted-验收) · [多百分位](整幅栅格百分位统计.md#整幅栅格多百分位独立-hosted-验收) |
| <a id="点位栅格采样独立验收"></a><a id="双线性点位栅格采样独立验收"></a><a id="沿线栅格采样持久化"></a><a id="raster-sample-lines-persistence"></a><a id="栅格采样"></a>栅格采样 | [点位原值](栅格采样.md#点位栅格采样独立验收) · [双线性点位](栅格采样.md#双线性点位栅格采样独立验收) · [沿线采样](栅格采样.md#沿线栅格采样持久化) |
| <a id="点线密度专项共同要求"></a><a id="密度专项数量矩阵"></a><a id="点密度显式非负权重独立-hosted-验收"></a><a id="米制点核密度独立-hosted-验收"></a><a id="米制四次线核密度独立-hosted-验收"></a><a id="线密度显式非负权重独立-hosted-验收"></a><a id="米制圆形线密度栅格独立-hosted-验收"></a><a id="米制圆形点密度栅格独立-hosted-验收"></a><a id="点线密度"></a>点／线密度专项 | [共同要求与数量矩阵](点线密度.md#点线密度专项共同要求) · [点权重](点线密度.md#点密度显式非负权重独立-hosted-验收) · [点核密度](点线密度.md#米制点核密度独立-hosted-验收) · [线核密度](点线密度.md#米制四次线核密度独立-hosted-验收) · [线权重](点线密度.md#线密度显式非负权重独立-hosted-验收) · [uniform线](点线密度.md#米制圆形线密度栅格独立-hosted-验收) · [uniform点](点线密度.md#米制圆形点密度栅格独立-hosted-验收) |
| 容量与磁盘 | [分类蚕食容量](#分类蚕食容量raster-nibble-capacity) · [容量验证入口](#分类蚕食容量的验证入口) · [临时磁盘保护](#raster-disk-pressure) |
| <a id="dem-两点通视独立-hosted-验收"></a><a id="dem-单观察点可视域独立-hosted-验收"></a><a id="正交旋转网格通视与可视域独立-hosted-验收"></a><a id="dem-通视与可视域"></a>DEM 通视与可视域 | [两点通视](DEM通视与可视域.md#dem-两点通视独立-hosted-验收) · [单观察点可视域](DEM通视与可视域.md#dem-单观察点可视域独立-hosted-验收) · [正交旋转](DEM通视与可视域.md#正交旋转网格通视与可视域独立-hosted-验收) |
| <a id="平均剖面与切向曲率共同验收边界"></a><a id="dem-平均曲率独立-hosted-验收"></a><a id="dem-剖面曲率独立-hosted-验收"></a><a id="dem-切向曲率独立-hosted-验收"></a><a id="dem-平面曲率独立-hosted-验收"></a><a id="dem-地形位置指数tpi独立-hosted-验收"></a><a id="填挖方与tpi受控血缘取证修复"></a><a id="tpi验收计时与本轮独立期望值缓存"></a><a id="dem-地形崎岖度tri独立-hosted-验收"></a><a id="dem-地形粗糙度独立-hosted-验收"></a><a id="dem-曲率与地形指标"></a>DEM 地形与统计 | [填洼](D8水文分析.md#raster-fill-depressions-persistence) · [平均曲率](DEM曲率与地形指标.md#dem-平均曲率独立-hosted-验收) · [剖面曲率](DEM曲率与地形指标.md#dem-剖面曲率独立-hosted-验收) · [切向曲率](DEM曲率与地形指标.md#dem-切向曲率独立-hosted-验收) · [平面曲率](DEM曲率与地形指标.md#dem-平面曲率独立-hosted-验收) · [双 DEM 填挖方](#双dem填挖方统计独立-hosted-验收) · [TPI](DEM曲率与地形指标.md#dem-地形位置指数tpi独立-hosted-验收) · [TRI](DEM曲率与地形指标.md#dem-地形崎岖度tri独立-hosted-验收) · [粗糙度](DEM曲率与地形指标.md#dem-地形粗糙度独立-hosted-验收) · [TWI／SPI](#twispi-地形水文指数) |
| <a id="水文专项的固定结果与待验边界"></a><a id="raster-fill-depressions-persistence"></a><a id="dem-d8-流向持久化"></a><a id="d8-汇流累积持久化"></a><a id="d8-下游流长持久化"></a><a id="d8-汇水分区持久化"></a><a id="d8-上游最长流长持久化"></a><a id="raster-stream-order-d8-persistence"></a><a id="raster-flow-accumulation-weighted-d8-persistence"></a><a id="raster-watershed-d8-persistence"></a><a id="d8-河段编号独立持久化"></a><a id="shreve-独立持久化验收"></a><a id="d8-河网转矢量线独立-hosted-验收"></a><a id="raster-snap-pour-points-persistence"></a><a id="raster-subcatchments-d8-persistence"></a><a id="raster-flow-accumulation-area-d8-persistence"></a><a id="raster-distance-to-stream-d8-persistence"></a><a id="raster-hand-d8-persistence"></a><a id="d8流长统一入口的既有验收适配"></a><a id="d8-水文分析"></a>D8 流向与累积 | [流向](D8水文分析.md#dem-d8-流向持久化) · [汇流累积](D8水文分析.md#d8-汇流累积持久化) · [加权累积](D8水文分析.md#raster-flow-accumulation-weighted-d8-persistence) · [下游流长](D8水文分析.md#d8-下游流长持久化) · [上游最长流长](D8水文分析.md#d8-上游最长流长持久化) · [汇水分区](D8水文分析.md#d8-汇水分区持久化) |
| D8 河网与汇水 | [Strahler](D8水文分析.md#raster-stream-order-d8-persistence) · [Shreve](D8水文分析.md#shreve-独立持久化验收) · [河段编号](D8水文分析.md#d8-河段编号独立持久化) · [河网转线](D8水文分析.md#d8-河网转矢量线独立-hosted-验收) · [指定汇水点](D8水文分析.md#raster-watershed-d8-persistence) · [汇水点吸附](D8水文分析.md#raster-snap-pour-points-persistence) · [增量子汇水区](D8水文分析.md#raster-subcatchments-d8-persistence) |
| D8 面积、距离与高程 | [汇流面积](D8水文分析.md#raster-flow-accumulation-area-d8-persistence) · [到河网沿流距离](D8水文分析.md#raster-distance-to-stream-d8-persistence) · [HAND](D8水文分析.md#raster-hand-d8-persistence) |

## 端点吸附手工容量

`make test-vector-topology-capacity`／`vector-topology-capacity.yml` 的 `profile=endpoint-snapping` 仅手工，五类十五档各串行一次。3857、容差 1、同源产品镜像，4 CPU／2 GiB／`memory.swap.max=0`，各档 180 秒，Runtime 准备／清理另计。构建前按根 `.node-version` 准备 Node，缺失、跳过或晚准备即失败。[拓扑业务 600 秒](矢量拓扑持久化.md#拓扑持久化公共要求)

| 类型 | 三档与完整明细 |
| --- | --- |
| 稀疏 | 源／参考各 1000／10000／100000；每四源一移动／严格边界／原位接触／无候选，N/4 明细。 |
| 密集 | 源／参考各 128／512／2048，每待移端点 K 参考且唯一最近，K 明细。 |
| 同点 | 各 128／512／2048，保全部 S×R＝16384／262144／4194304 明细。 |
| 单参考重复部件 | 1000／10000／100000 部件，源 1 条且仅 1 明细。 |
| 单源原始部件 | 1000／10000／100000 部件、参考 1 条，K 明细，保编号／方向。 |

180 秒内生成并加载双源，运行生产 `snap_line_endpoints`、分别保存线与 Point，再用 OGR 全量回读并核两源 Frame 保真。独立期望取精确几何和唯一可落线目标，流式核坐标、来源、属性类型、顺序、部件／方向、CRS、原点、目标和距离。归档全检、物理 hash 与摘要。

observer=A 在产品外每 0.25 秒采样。cgroup 核 memory.peak、CPU、OOM、退出码，缺阶段留 null，RSS 高水位与采样峰值各记。case／measurement ID 绑定源码、加载函数、双 Frame hash、资源、成果及清理。记录成功、超时、OOM、原生崩溃或其他失败，禁重试／加时。核所属容器、镜像、registry、合成数据清零。扫描、血缘、实页、普通 User 授权及跨文件事务归业务场景。

## manager-hybrid-search

专用 Tenant 使用 Business MinIO Fixture、永久 Engine、仓内确定性 JPG，Fixture owner 幂等写入。经正式 Inference／Manager API 预置文图 2560 维 Model Profile 及 `semantic_search_embedding` 绑定。Inference 加密存凭据，Online 仅声明预期 Profile ID。suite 只读 Provider、Deployment、Profile、Credential 和场景绑定。

Gateway 触发真实 Meta 扫描及临时 embedding，核 Inference／pgvector／Meilisearch／Manager 对称 RRF。按 `document_id` 去重，纯向量参加统一分页，无旧 `vector_hits`。各轮正式删除 embedding 并核零残留。仅手工触发，首过后才可登记调度。

## vector-pmtiles-workflow

- **准入。** `vector-pmtiles-workflow` 仅手工 Hosted `ubuntu-24.04` x86_64，共用生命周期与 GeoPython 产品镜像，source／target 独立 tmpfs MinIO。Security 先起，核 Security／Develop／Meta／Manager／Monitor／Service 同提交。导出凭据前用 `--wait-protection-owners develop,manager,service` 只读核目标 Tenant 首次同步，限 60 秒。读错／超时清理退出，禁补 checkpoint 或重试。
- **写入与冲突。** 非默认 Tenant 普通 User 经 Develop 用两点 GeoJSON 创建纯几何 PMTiles，再用 50 面 Shapefile 和显式 name／rank 替换。独立 GDAL 核 v3、gzip MVT、图层、字段、数量及量化误差。重建返回 `target_exists`，大小／hash／ETag／mtime、源、扫描、DataItem 及血缘不变。replace 保 ID／指纹，更新内容、自动扫及唯一当前 derive。每次成功核大小、DataItem、`header_hash` 与 Meta 格式事实，原 User 实页核 zoom 0–5、no-store、瓦片 hash 和绘制。
- **证据。** `3eed180b927916d76f1385e63cf8b213d32149a2` 通过 create／冲突保护／replace，实页见 2 点及 50 面。归档七服务源码、Runtime 构建／镜像／入口与所属应用、业务容器、Runtime／镜像、registry、Infra 卷、凭据退出。HTTP 200／no-store／hash 已核，独立 S3 Range 日志缺失，Manager T1 另验 Range。业务 DELETE、历史血缘、NFS／外部云 S3、容量、十类算子全量另验。[Hosted T4 39037436667](https://github.com/pampa0629/addp/actions/runs/39037436667/job/117410000383)
- **入口。** `make test-vector-pmtiles-online-runner` 纳入 `test-online-runner`，GDAL 沿 `make test-geopython-workflow` 进入 Platform，登记核 suite／CI／身份／清理，保持手工触发。

同一普通用户将替换后的业务 PMTiles 发布到 Service。在 Console 编辑页停用再恢复，经 Gateway 固定 XYZ 坐标核对 200 → 503 → 200，并与业务归档独立提取的瓦片摘要对照。[瓦片验收](../../../../service/docs/testing/瓦片协议.md)记录证据字段。

## raster-contour-persistence

`raster_load → raster_contour → save` 保存 NFS 单文件 GeoPackage。

### 等值线持久化部署与NFS

沿[部署基线](#独立持久化专项公共前提)，业务 600 秒、部署另计，原 Raster suite 1740 秒。`make test-online ONLINE_SUITE=raster-contour-persistence`，部署 `bash scripts/test/online-hosted-raster-contour-gate.sh`。NFSv3 export 限回环及 `root_squash`。

### 等值线数学与保存

独立 EPSG:3857、64×48、2×3 米像元 Float64 倾斜平面，指定 200／350／500 米及每 100 米间隔各存一份 GPKG。`mode=replace` 两次均写本轮不存在的目标；创建冲突和覆盖替换需另验。

独立平面公式逐点核二维 LineString、高程集合、Float64 elevation、源投影、单图层、唯一文件且无 sidecar。矢量 save 返回 GeoDataFrame。两次大小及第二次保存后的前件／源回读沿[共用核验](#成果与退出的共用核验)。

### 等值线自动扫描与血缘

仅手扫源，两目标用 Develop 自动扫，禁目标手扫与手工 collect。公开 `tenant_id`／`triggered_by` 须为准确整数，隐藏内部主体字段。GeoPackage 为 `single/container/geopackage`，图层仅见 `type_info.container.children`。Monitor 状态／owner 对照当次 Meta derive。

### 等值线固定结果与验收边界

`54acffb1c` 通过两高程模式、物理大小、两次自动扫、血缘和清理，预检＋业务 103001 毫秒。Runtime／registry／镜像沿[共用核验](#成果与退出的共用核验)。业务 DELETE、Manager 实页及 Range 另验。[Hosted 39097413643／Job117586617847](https://github.com/pampa0629/addp/actions/runs/39097413643/job/117586617847) · [栅格当前验收基线](../../../plan/栅格算子体系后续专题.md#二当前验收基线)

## raster-polygonize-persistence

沿[部署基线](#独立持久化专项公共前提)，预检＋业务 600 秒，原 Raster T4 1740 秒及等值线各计期限。`make test-online ONLINE_SUITE=raster-polygonize-persistence`，部署 `bash scripts/test/online-hosted-raster-polygonize-gate.sh`。

### 分类转面三条DAG

三链各以 `save(mode=replace)` 保存本轮尚不存在的唯一 GeoPackage，覆盖冲突另验。

- 四邻接转面：`raster_load → raster_polygonize(connectivity=4) → save`。
- 八邻接转面：`raster_load → raster_polygonize(connectivity=8) → save`。
- 重分类后四邻接：`raster_load → raster_reclassify → raster_polygonize(connectivity=4) → save`。

### 分类夹具与mask／alpha

EPSG:3857、8×6 旋转仿射整数 TIFF，含负数、合法零、孔洞、对角连接、NoData 和共享 mask。三链均排除 NoData、无效 mask 和全透明，保留有效的部分透明像元，禁重分类恢复无效像元。

### 分类转面独立oracle

标量 flood-fill＋逐像元并集核连通区、分类、精确覆盖、二维合法 MultiPolygon、Int64 `class_value`、孔洞、CRS。禁产品转面／重分类或 GDAL Polygonize。篡改反例核错分类、几何／维度、区域缺失和额外 sidecar。

### 分类转面扫描、清理与未验范围

仅手扫源，Develop 自动扫三个单文件 GPKG，核内部图层、公开归属、Monitor 及当前 active derive。物理大小、逐次回读先前成果 SHA／大小和源字节／Meta，Runtime／registry／镜像退出沿[共用核验](#成果与退出的共用核验)。

固定 `6cd2bb7b0` 的 [Hosted 39145104800／Job117727243351](https://github.com/pampa0629/addp/actions/runs/39145104800/job/117727243351)通过三链，NFS 客户端写、Manager 绘制／业务 DELETE、HTTP Range、覆盖冲突、容量及后续源码另验。[栅格当前验收基线](../../../plan/栅格算子体系后续专题.md#二当前验收基线)

## 独立持久化专项公共前提

**部署基线。** 手工 Hosted Linux x86_64、独占生命周期、同源 GeoPython 产品 Runtime 默认入口、当轮 NFS。分别证 Runtime 同路径 bind 写入与 Meta 原生 NFS 读。普通栅格 User 原 12 权限，准备者与拓扑按各节。禁接管个人服务、改产品／套件／权限／投影、重试、扩预算及新增夜间调度。

**五项准入。** [矢量栅格化](#vector-rasterize-persistence)、[整数栅格分区统计](分区统计.md#raster-zonal-statistics-persistence)、[邻域统计](邻域统计与IDW.md#raster-focal-statistics-persistence)、[矢量分区统计](分区统计.md#vector-zonal-statistics-persistence)及[邻近距离](邻近距离.md#raster-proximity-persistence)另核同源七个 Backend，预检＋业务各计 600 秒。引用部署基线的其他专项按各节准入和计时。

**首次源扫描。** NFS 固定源尚无 DataItem 时，按 Meta／System 引擎管理范围走集中扫描。派发前核隔离准备者，分记首扫、普通 User 执行与限时授权逐笔撤销。旧夹具仍由执行者首扫时记当前版准备待核，历史仅按固定源码认定。

### 成果与退出的共用核验

适用上述五项及明确引用的专项，权限、预算、算法、归档与额外清理按各节。

- **成果。** 独立期望与回读分存，核精确输出、扫描清单、源和先前成果。缓存限本轮，绑定输入及源 hash。[格式、大小与血缘](#实际成果与血缘核对)
- **失败。** 命中指定节点／原因／冻结语言，反向语言查询保诊断。权限、加载、保护投影等前置失败另记。核零发布／新增扫描，水文／分区与本组十四项另核零派生血缘。
- **清理。** 成败与部分启动均核工作目录／缓存、NFS export／目录、部署及 Infra，Runtime／镜像／registry、Grant 按各节。首败和清理错误分存，清理失败判整套失败。设施退出与业务 DELETE 各自取证。
- **层级。** Runner、Native、登记、Linux 全量、Hosted API 与实页分别认定。部分执行、跳过或共享计数不足以通过，缺原件不能记离线回读。UI、容量、其他影像、生产及后续 HEAD 另验。

### 独立持久化专项验证入口

五项 Runner 核夹具、场景、生命周期与登记，由 `make test-raster-online-runner` 聚合。Native 物理核验及篡改反例用 `make test-geopython-workflow`。

| 专项 | 脚本 Runner | Native 物理验证范围 |
| --- | --- | --- |
| [矢量栅格化](#vector-rasterize-persistence) | `make test-vector-rasterize-online-runner` | 几何覆盖、完整 COG、篡改拒绝 |
| [整数栅格分区统计](分区统计.md#raster-zonal-statistics-persistence) | `make test-raster-zonal-statistics-online-runner` | 真实 GDAL／CSV、篡改拒绝 |
| [邻域统计](邻域统计与IDW.md#raster-focal-statistics-persistence) | `make test-raster-focal-statistics-online-runner` | 真实 GDAL／COG、篡改拒绝 |
| [矢量分区统计](分区统计.md#vector-zonal-statistics-persistence) | `make test-vector-zonal-statistics-online-runner` | 真实 GDAL／GeoPackage、篡改拒绝 |
| [邻近距离](邻近距离.md#raster-proximity-persistence) | `make test-raster-proximity-online-runner` | 真实 GDAL／COG，像元／mask／单位／网格篡改拒绝 |

Hosted workflow 调各节 `make test-online ONLINE_SUITE=...`。[固定结果与缺口](../../../plan/栅格算子体系后续专题.md#二当前验收基线)

## vector-rasterize-persistence

`make test-online ONLINE_SUITE=vector-rasterize-persistence`。[公共前提](#独立持久化专项公共前提) · [Runner 与 Native](#独立持久化专项验证入口)

### 矢量栅格化三条成功DAG

已登记二维 GeoJSON 与同 CRS 参考 TIFF 供矢量及网格输入，三链各存 COG。

- 属性值栅格化，按像元中心判定覆盖。
- 常量栅格化，覆盖所有触及像元（all-touched）。
- 参考分类栅格转面，再栅格化回写。

`raster_save` 用 `write_mode=create`／`profile=cog`。仅手扫两源，父执行自动扫目标。按同 User／Tenant、Monitor 与当前 active derive 核前两链双源，回写链仅参考栅格。

### 非法字段失败

按[共用失败判据](#成果与退出的共用核验)核非法字段失败，精确输出／扫描清单、Runtime 工作目录和既有成果保持。

### 独立像元核验

独立几何 oracle 逐像元核值、mask、NaN NoData、Float64、旋转网格及 COG 布局，三方正整数大小按[共用核验](#实际成果与血缘核对)。

### 固定Hosted结果与边界

`764bf53a9` 的[独立Hosted 39207785953／Job117914293518](https://github.com/pampa0629/addp/actions/runs/39207785953/job/117914293518)已通过并复核归档：三份COG严格大小824／819／847字节，预检＋业务176408毫秒，清理及Infra零残留通过。

未覆盖 Manager 绘制、NFS 客户端写、HTTP Range、业务 DELETE、覆盖冲突、容量及当前源码复跑。

## 分类蚕食容量（raster-nibble-capacity）

`make test-online ONLINE_SUITE=raster-nibble-capacity`，生命周期用 `scripts/test/online-hosted-raster-nibble-capacity-gate.sh`。沿[隔离部署基线](#独立持久化专项公共前提)，业务、扫描、血缘用普通 User 原 12 权限，管理员只改当轮策略。夹具 Access Token／Family 保原四小时以覆盖业务及清理，其余认证期限保持。

- **矩阵。** Int64 供体网格 4096²／10980²，间距 128／2 像元，含零、负分类、安全整数边界、NoData 及 mask。每个样本按并行上限 1／2 各交两条蚕食→COG DAG，共 8 组 16 链，单次观测。业务 10800 秒，4 CPU／2 GiB／无额外 swap，缓存 64 MiB。
- **计量。** 每组重建同镜像 Runtime，核实际排队、并行及配额排空，分别记录 cgroup v2 内存／OOM／CPU 与进程 VmHWM 之和。TMPDIR 限本轮 NFS 私有目录，宿主只读采样逻辑／分配大小，采样开销和漏峰边界随证据保留。距离／供体中间文件每像元 32 字节上界；源、工作 TIFF、COG 与金字塔另计，按实际并行及网格预留。
- **成果与退出。** 独立最近供体解析 oracle 分块全检，沿[成果与血缘](#实际成果与血缘核对)取证。保逐组结果及失败进度，按[共用清理](#成果与退出的共用核验)核策略复原及当轮资源退出。

### 分类蚕食容量的验证入口

`make test-raster-nibble-capacity-online-runner` 纳入 `make test-raster-online-runner`，并验隔离身份 Go T1 和 CI 登记。真实 GDAL 与容量 oracle 用 `make test-geopython-workflow`，无夜间调度。

### 分类蚕食容量的固定版本证据

`d12960c06e4e41a21c821780ec99f8fd7677c98a` 的[Hosted 39408596156](https://github.com/pampa0629/addp/actions/runs/39408596156/job/118580519411)通过 8 组／16 链、1098700928 像元及 mask、COG／三方大小、16 次精确扫描、同 User 当前血缘、源及旧成果不变、策略恢复和零残留。预检＋业务 3120412 毫秒，限 10800 秒。报告 SHA-256 `5a628bc5f9b30275aa26ca36c3a813ec49b22a7889b85096e9762f0584698959`。同源[Linux Native](https://github.com/pampa0629/addp/actions/runs/39408524778/job/118580271250)经 `make test-geopython-workflow` 全量 1666 通过、21 warnings、757.20 秒，无失败／跳过。Platform 因范围外 Infra 生命周期失败。资源分组见[栅格专题](../../../plan/栅格算子体系后续专题.md#分类蚕食容量验收)，未验 UI、任意影像或稳定吞吐。

## raster-disk-pressure

**固定 Hosted 通过。** `abe40005e` 唯一复验过 8 执行，194.269／600 秒。蚕食中文、邻近距离英文各过基线、两阶段低盘拒绝及同 DAG／同目标恢复。核 8 冻结快照、4 原拒绝、四项字节数、公开分类及反向语言，拒绝零成果／扫描／派生。八个压力阶段的镜像逻辑／分配均为 4,294,967,296／4,294,971,392 字节。[固定 Job](https://github.com/pampa0629/addp/actions/runs/46024395857/job/140591943744) · [官方 ZIP](https://github.com/pampa0629/addp/actions/runs/46024395857/artifacts/15212073539)，SHA-256 `2f23280b9b19c03ba080f26457d07e5caeb9a6c3317ff1037595134f0aa541e0`。

现场全检 4 COG 的 4,194,304 像元及 mask、三方大小、4 精确扫描及当次血缘。蚕食基线／恢复各 140,664 字节，邻近距离各 2,086,668 字节，同算子两份 SHA-256 一致。归档为现场检查及物理大小／摘要回执，缺 COG 二进制。源与旧成果保真，5 笔到期前撤权并核不可见，专项及外层清理通过。

**身份与取证。** 沿[独立首扫](#独立持久化专项公共前提)。准备者集中扫描固定 NFS 源一次，仅签该源及四份当次成果的限时 `metadata_read`；普通 User 执行八链并自动扫成果。公开结构与隔离库只读回执分取。八链核持久 Tenant／提交人／DAG／Runtime／语言，以及成果大小／完整 Meta、扫描与父执行。预检、业务、撤权共 600 秒，末段留 45 秒逐笔撤权、核到期前不可见。

- **部署与样本。** `make test-online ONLINE_SUITE=raster-disk-pressure`，生命周期用 `scripts/test/online-hosted-raster-disk-pressure-gate.sh`。沿[部署基线](#独立持久化专项公共前提)核同源七 Backend，4 CPU／2 GiB／无额外 swap。独占 Runner 以实际预分配 4 GiB 文件建可归属 loop／ext4，挂 `/raster-pressure-tmp`，源／成果／证据另存。1024² 双波段整数分类源用第二带（零／NoData／mask），分块 4096，COG 单块无 overview。
- **八条执行。** 蚕食／邻近距离各跑基线、计算前拒绝、编码前拒绝、释放后原 DAG／目标成功。占位固定约 2 GiB＋40 MiB／2 GiB＋128 MiB 空间窗，禁 hook 或中途抢占。拒绝核阶段与 required／available／pending／safety 字节数，零半成品、成果、扫描及派生。源和旧成果保真，Runtime 容器／master／worker 不重启。四成果沿[物理回读及血缘](#实际成果与血缘核对)，另核 Float64 NaN、单位、原 CRS／网格。
- **语言。** 按提交冻结蚕食中文、邻近距离英文，公开详情核执行、语言、分类及反向查询不变。早期 Common 缺转发，`HTTPExecuteWorkflow` 现用 `DisplayLanguage` 设置 `Accept-Language`，英文头已做确定性验证。按执行 ID 从隔离 Develop 日志核原文和四项字节数，区分计算与编码节点。
- **退出与验证。** 先停 Runtime，核挂载源／backing file，再卸载、分离 loop、清镜像／占位文件及所属目录。NFS、部署与 Infra 沿[共用清理](#成果与退出的共用核验)。`make test-raster-disk-pressure-online-runner` 纳入 `make test-raster-online-runner`，核八链、挂载归属、失败清理与登记。独立 GDAL oracle 及拒绝恢复用 `make test-geopython-workflow`，并发抢盘与不可读容量限 Native。

**低盘分层证据。** `bee7f1578` 的[Linux 全量](https://github.com/pampa0629/addp/actions/runs/45930939022/job/140283147245)过 22,116 项，4 项失败于夹具调用旧诊断函数。下表四轮 Ubuntu 24.04／GDAL 3.8.4 全量均过 22,120 项、141 警告，零失败／跳过／筛除，NetCDF 另过 109 项。Runner 均过 160 项登记及 42 项共享准备，平台预检／一致性通过。

| 固定版 | Runner 与已执行门禁 |
| --- | --- |
| `609807e28` | [Execution Runner](https://github.com/pampa0629/addp/actions/runs/45931754887/job/140285731810) · [Linux Native 1561.86 秒](https://github.com/pampa0629/addp/actions/runs/45931754887/job/140285732200) · [平台一致性](https://github.com/pampa0629/addp/actions/runs/45931754887/job/140285732081) |
| `61424fe1f` | [Execution Runner](https://github.com/pampa0629/addp/actions/runs/45946620713/job/140332672402)过低盘 21 项及隔离身份 Go。[Linux Native 1611.78 秒](https://github.com/pampa0629/addp/actions/runs/45946620713/job/140332672316) · [平台一致性](https://github.com/pampa0629/addp/actions/runs/45946620713/job/140332672379)实际运行 `make test-platform-checks`。 |
| `c2933c2a7` | [Execution Runner](https://github.com/pampa0629/addp/actions/runs/45993045169/job/140485449300)过低盘 21 项及隔离身份 Go。[Linux Native 1565.09 秒](https://github.com/pampa0629/addp/actions/runs/45993045169/job/140485450393) · [平台一致性](https://github.com/pampa0629/addp/actions/runs/45993045169/job/140485450283) |
| `abe40005e` | [Execution Runner](https://github.com/pampa0629/addp/actions/runs/46013040969/job/140553099145)过低盘 22 项及隔离身份 Go。[Linux Native 1564.85 秒](https://github.com/pampa0629/addp/actions/runs/46013040969/job/140553099610) · [平台一致性](https://github.com/pampa0629/addp/actions/runs/46013040969/job/140553099409) |

**Hosted 首败。** `3ab9e7802` 首扫、身份分离与 ext4 启动过。首提交前逻辑长度＝4 GiB、分配≥4 GiB 的联合断言失败，缺原始两值，失配项未知。2.214 秒，0 执行／保存链／低盘拒绝。源授权到期前已撤且隐藏，待撤／失败为 0，场景及外层清理通过。[原始 Job](https://github.com/pampa0629/addp/actions/runs/45939590670/job/140310595714) · [官方 ZIP](https://github.com/pampa0629/addp/actions/runs/45939590670/artifacts/15173245506)，SHA-256 `7ed61f1d8df64e8f55420d670ddbb2aa790b8c5c044102645a0517e0786b5ebf`。

**取证修正。** 预分配、挂载后及各压力阶段均记长度／实际分配，失配留阶段、预期、实值。隔离 Linux 分验长度失配与分配不足。

**固定 Hosted 复验失败。** `61424fe1f` 首提交前停止（2.144 秒，0 执行）。预分配及挂载后逻辑／分配为 4,294,967,296／4,294,971,392 字节，Runtime 身份复查时逻辑不变、分配降至 4,227,870,720。源授权已撤且隐藏。场景内释放辅助步骤失败，外层挂载／loop／镜像、NFS／部署／Infra 清理通过。[复验 Job](https://github.com/pampa0629/addp/actions/runs/45987728080/job/140467529025) · [官方 ZIP](https://github.com/pampa0629/addp/actions/runs/45987728080/artifacts/15194300157)，SHA-256 `d78a7328ae28d13699b8bb3756484935b5bfc924a422fbf2b5c07f24c05d6d64`。

**镜像初始化修正。** 隔离 Linux 重现分配下降。默认格式化留下 32 组延迟 inode 表，挂载后初始化的写零请求经 loop 转为打孔。`nodiscard,lazy_itable_init=0` 同步初始化后，隔离对照保持实际分配。保 4 GiB、8 执行和 600 秒门禁。[mke2fs 参数](https://man7.org/linux/man-pages/man8/mke2fs.8.html) · [Linux loop 写零行为](https://github.com/torvalds/linux/blob/v6.14/drivers/block/loop.c#L472-L485)

**同步初始化后 Hosted 复验失败。** `c2933c2a7` 唯一复验通过镜像检查，逻辑／分配保持 4,294,967,296／4,294,971,392 字节。36.658 秒内提交 2／8，蚕食基线成功、次条计算前真实拒绝。冻结快照通过，Develop 原日志证中文 `compute`／`distance transform`，required／available／pending／safety 为 33,554,432／2,189,402,112／27,265,024／2,147,483,648 字节。公开详情断言失败，余 6 条未提交，缺公开响应体及完整业务／血缘报告。Go 对照据原错误和等义诊断核两阶段中文 `resource_exhausted`、英文 `execution_failed`。夹具依冻结语言核分类及反向查询，原文／字节数仍独立查当次 Develop 日志。两笔到期前撤权并核不可见，挂载／loop／镜像、NFS／部署／Infra 清理通过。[复验 Job](https://github.com/pampa0629/addp/actions/runs/46006141932/job/140529684843) · [官方 ZIP](https://github.com/pampa0629/addp/actions/runs/46006141932/artifacts/15203975088)，SHA-256 `78e36b29f2f964d1ce47ae8aab491340cd6a38e030b10e9049b27cc55f0faedc`。

## 水文与分区统计专项共同要求

仅适用明确引用的水文／分区专项，沿[部署基线](#独立持久化专项公共前提)各 600 秒。五项原同源七 Backend 及计时依原节。

分区各节把初扫、首算期望、执行／查询、物理复核、归档及业务工作区／缓存清理计入业务，部署／外层退出另计。离线复算须原件，现场回执单列。

[共用失败与清理](#成果与退出的共用核验)。Runner 用 `make test-raster-online-runner`，Native 用 `make test-geopython-workflow`，登记用 `make test-python-ci-registration`。新增输入同次核 Native、Online、影响选择与 CI，专项、筛除、隔离身份 Go T1 分记。[水文固定结果与待验](D8水文分析.md#水文专项的固定结果与待验边界)

### 实际成果与血缘核对

供本节与[十四项](#本组独立专项的核验与证据边界)及明确引用的章节复用，各自遵循身份、预算及矩阵。

- **物理。** 独立 oracle 全检像元或表格／几何、网格／CRS 或声明的缺定位、类型、mask、单位，禁产品算法。COG 核布局、实际概览和 artifact＝物理＝Meta 正整数大小。CSV／GeoPackage 仅核物理＝Meta，禁补造 RasterArtifact、COG、第三方大小或叠加 child。
- **扫描与血缘。** 精确自动扫绑父 execution、User／Tenant／Engine，derive 只取当次实际注册输入。内部事实、公开投影、Meta 关系、Monitor 分核。源数、端口、Meta 快照及只读 observer／SQL 依各节，保公开安全边界。
- **归档。** 按各节留原件、清单、数学期望，拒缺失、篡改、额外文件或符号链接，禁止覆盖或重建原证。

## DEM 专项共同验收边界

平面曲率、填挖方、TPI、TRI 为独立手工 suite，沿[部署基线](#独立持久化专项公共前提)，非默认 Tenant，各 600 秒，原 suite 与 nightly 保持。[算法契约](../../workflow/栅格算子契约.md)

- **样本与精度。** 519×515 矩形、多波段、显式第二高程带跨 512 块，按各节核 NoData／mask／alpha、合法零及大基值。TPI／TRI／填挖方严格核存储值，拒一 ULP 篡改。曲率按专节容差，极限限 Native。
- **回读与血缘。** COG 核实际 nearest 概览，普通收集器逐条等待保存后血缘，失败零派生。[成果与血缘](#实际成果与血缘核对) · [失败及清理](#成果与退出的共用核验)
- **归档。** 核原件 SHA-256，分记业务、清理和 Infra `zero_residuals`。进度禁存响应、SQL、凭据及错误全文。旧超时和 double-free 仅按对应证据关闭。

## 双DEM填挖方统计独立 Hosted 验收

`raster-cut-fill-persistence` 沿[共同边界](#dem-专项共同验收边界)。30 源覆盖独立 NoData／mask／透明与部分透明、零负高程、米／美制测量英尺。12 CSV 链含混合挖填、对调、全不变、纯填／挖、三单位组合、填洼／重分类，以及 Int64／UInt64 相邻大高程。

18 类双语 36 次须拒于 cut_fill，覆盖双角色波段、单位冲突、alpha／复数、scale／offset、CRS／尺寸／网格、旋转／南向／地理／缺 CRS／缺定位、全无效及无交集。35×35 周期计数与修正由完整标量遍历交叉核，200 位 Decimal 用解码网格和 CRS 线性换算，保 WKT 末位。核单行 13 列（6 Int64／7 Float64）、计数守恒、平方米／立方米、非负及互换。

先验成功链的双源血缘及 Monitor，再跑负例。留 `cut-fill-csv/`、`cut-fill-csv-manifest.json` 大小／SHA-256，收尾逐字节比对。[受控血缘与公开投影](DEM曲率与地形指标.md#填挖方与tpi受控血缘取证修复)

`a26d758daab9149e6fdda628aa202957d9245906` 过 12／36，266531ms＜600000ms。七服务同源、Tenant2／User33／12 权限、默认 `sh container_entrypoint.sh`。12 精确扫、24 关系、内部 port／唯一 output.save／create／save／derive、公开隐藏 operations，保源／旧成果及零残留。artifact12794083457 的 12 CSV／清单／hash 对上现场 base64，离线复算 13 列通过，源 TIFF 无归档。`2edf97e60` Run40485888750、`16452b150` Run40537589903 均首条血缘失败，后者只证公开 operations=null。[Hosted40635872131／122642597594](https://github.com/pampa0629/addp/actions/runs/40635872131/job/122642597594)

## DEM 三维表面积统计独立 Hosted 验收

`raster-surface-area-persistence` 用 `make test-raster-surface-area-online-runner`，沿[本组边界](#本组独立专项的核验与证据边界)。12 CSV 链含平地／斜面／非共面双对角／跨块、三水平垂直单位、填洼／重分类、Int64／UInt64 微差及最小 2×2，18 类双语 36 拒绝。三列面片计数按 int64 精确核对，四列面积及一列比值按 Float64 核对；预览另核 double_precision=15。独立高精度叉积双对角平均，禁补外缘或跨孔，核计数、平方米及无量纲比，极限限 Native。

78＋432＝510 次 CSV 全检／48 调用，留 12 原 CSV。每条保存链先归档经全表核验的 CSV，再比较预览行的数值。按当次执行 ID 和 CSV 摘要关联八列实值与期望值；出现数值差异时保留两份证据，该链判失败。标准库周期计数及异常面片修正保独立叉积，宿主不增 NumPy／pandas／GDAL。准备、执行与业务收尾纳 600 秒。本地专项、Runner 与 Hosted 各自取证。

准备者限首扫固定源，签本轮指定源及 12 份成果的限时元数据读授权。普通 User 12 权限，扫描、血缘和原字节沿本组，末段留 45 秒逐笔撤权并核到期前不可见。

**首跑失败。** `a866cbce57fca4cdc784f66a1753bcf32a325f9b` 在第 10 条 Int64 链的序列化预览行比对停止，缺该行实值和第 10 份 CSV。用固定夹具重建参考，独立复算前 9 份原 CSV 全 8 列、原字节／大小／SHA，核前 10 条内外血缘及 34 笔到期前撤权／不可见，清理零残留。参考值复现科学计数与整数形式解码同一 Float64、Python 直接比较失败。修正按声明类型比 Float64，仍拒一 ULP 和非有限值，计数保精确整数、原件与 600 秒规则保持。[首跑 Job](https://github.com/pampa0629/addp/actions/runs/46250548191/job/141307569091) · [官方 ZIP](https://github.com/pampa0629/addp/actions/runs/46250548191/artifacts/15305769721)，SHA-256 `9fe22be8e687536b8d483bc9b98de17b71f4179ab38b8614735e993a3035c4c6`。

按固定脚本的执行顺序，第 10 条 `int64.csv`（执行 `d489c515-b62b-4c92-9aad-b845da618345`）在预览失败前已完成精确 Meta 扫描、同执行 Monitor 核验和当次实物全检。原件归档、目标 Meta 快照及物理与 Meta 大小比对位于预览断言之后，该条缺这些证据。同归档另见 25 个源和 10 件成果的 Manager 内容投影返回 HTTP 503，归档未证明该批内容投影成功。

`1aecd3e3d051c6c13611cd31a658c90dbff01eaf` 执行 `make test-execution-online-ci-runner`，表面积准备、Online 登记及隔离身份通过。[自然 Execution Runner](https://github.com/pampa0629/addp/actions/runs/46254645087/job/141320398252)

同一固定版本在本地实际生成 12 份 CSV，独立复核八列及 25 源 TIFF 摘要。预览经 Node 24.11.1 解析重编码后 12 条全部通过，Int64 和 UInt64 样例均覆盖三列 Float64 面积以无指数数字表示的情形。12 条均拒绝相邻一个 ULP 的变更。本地取证 SHA-256 `aec5245f38974efe7cfcee7eec39392a827d4f1023482ab7b30b6538757330de`。

同提交 Ubuntu 24.04 x86_64／GDAL 3.8.4 全量过 22,141 项、141 警告、1,530.34 秒，NetCDF 另过 109 项。日志 SHA-256 `9f351968660da877769fe6844b8b8fa6ef2d4040cb01ccea4343d1459fcb4c1b`。[GeoPython GDAL](https://github.com/pampa0629/addp/actions/runs/46254645087/job/141320398613)

同一固定提交的[平台一致性](https://github.com/pampa0629/addp/actions/runs/46254645087/job/141320398616)实际运行 `make test-platform-preflight` 和 `make test-platform-checks` 并通过。原始 Job 日志 SHA-256 为 `50f2ac4103e0d6ea3a4550194bf4d405f7f9f16fee04e8bae4174ed1183ada67`。

固定 `4b73cb7f1` 的[自然 Execution Runner](https://github.com/pampa0629/addp/actions/runs/46919316169/job/143596027893) 通过 160 项登记、表面积专项 31 项及隔离身份 Go（原日志第 1038–1041 行），共享作业达到 10 分钟上限后取消。原日志 SHA-256 为 `55534ecfcdf99b114ab6c9a841638a8a584425955ad4e18f21aaaf71b048d143`。

**固定 Hosted 复验通过。** 业务与编排均为 `4b73cb7f19a5cfe7993843c03622ec22574715f8`，attempt 1。原 12 权限普通用户在 330.003／600 秒内完成 12 条保存链、36 次双语准确节点拒绝、510 次成果全检及 48 次物理调用。逐份重读 12 份原 CSV，按独立双对角参考复核八列，并核 Int64／UInt64 预览实值、原字节摘要、物理与 Meta 大小、12 次精确扫描和当次血缘。25 份源的物理摘要和 Meta 快照、37 笔逐笔撤权及到期前不可见已核，基础设施零残留。[固定 Job](https://github.com/pampa0629/addp/actions/runs/47313314994/job/144973938478) · [官方 ZIP](https://github.com/pampa0629/addp/actions/runs/47313314994/artifacts/15834125512)，SHA-256 `d5837e87c74bcfe7fb4a5930606914e53a2bfb549afce9c3989950c5d18a14e7`。

## TWI／SPI 地形水文指数

两套沿[本组边界](#本组独立专项的核验与证据边界)。519×515 方格、第二波段跨 512，双源独立 mask／NoData／alpha。一源无效不屏蔽另一源非法值，极限／异构复数 alpha 限 Native。

每套 14 COG 链、26 类双语 52 拒绝、105＋52×14＝833 全检／66 调用，存 14 原 COG。实际覆盖及预算按各节。

### 地形湿度指数 TWI 独立 Hosted 验收

`raster-twi-persistence` 用 `make test-raster-twi-online-runner`。核 degree/percent 等价、两英尺、极小坡度、重分类、DEM 两坡度单位、填洼后平地全 NoData、Int64／UInt64 面积、全无效／不交／零坡度 NoData。负指数、零、NaN 分核。

拒两角色波段／面积单位／坡度冲突、零或负面积、负坡度及 90°、九类网格、alpha／复数／scale／offset。独立 200 位 Decimal Lambert 连分式＋ln 核 ln((A/d)/tanβ)，d 为米制边长，单位 1。期望／准备／收尾纳 600 秒。

`128a5330782ec1c0033be2ce14b076392e90f012` 的 [Hosted40818720334／123265876421](https://github.com/pampa0629/addp/actions/runs/40818720334/job/123265876421)完成 14／52／833、三级 nearest、大小、内外血缘、扫描及清零，421186ms。原件血缘清单与现场一致。未列 Linux 全量，隔离身份 Go T1 仅覆盖该夹具，HEAD 及通用 GDAL 中止缺陷另验。

### 水流功率指数 SPI 独立 Hosted 验收

`raster-spi-persistence` 用 `make test-raster-spi-online-runner`，保 TWI 单位和源组合。用原始 (A/d)×tanβ，单位 metre、不取 ln。零坡度及填平洼地内部为有效零，无效源／坡度边缘为 NoData，仍核部分透明。

SPI 沿隔离首扫。准备者限指定源及当次成果的 `metadata_read`，普通 User 12 权限。按本组核自动扫及实际输入血缘，末段 45 秒逐笔撤权、核到期前不可见并清期望缓存。

SPI拒绝矩阵：双角色波段／面积单位／坡度声明、零负面积／负坡度90度、尺寸原点CRS／非方形／旋转／南向／地理／无CRS网格、alpha／复数／scale/offset。独立200位Decimal Lambert连分式＋原乘积；误乘边长／面积计数／取ln／负值／零坡度作NoData／小坡度阈值／percent漏除100均须拒。

首次期望及业务清理纳 600 秒，构建／部署／源播种／拆除另计。本地专项、SPI-TWI Runner 及登记通过。旧聚合因绑定旧快照中断，排序修正仅验专项。

**固定 SPI Hosted 通过。** 业务与编排 `b9ab02ab87a4ab0a068c075a4c74155c4d5ec8d0`，486.973／600 秒，完成共用 14／52／833 矩阵与 66 次读取。复核 14 原 COG 的 3,741,990 像元及 mask、合法零、极小坡度、六仿射、CRS、米制单位及三级 nearest。三方大小、精确扫描、内外血缘及冻结输入匹配。52 笔到期前逐笔撤权并核不可见，缓存及 Infra 零残留。[固定 Job](https://github.com/pampa0629/addp/actions/runs/46239942257/job/141274238156) · [官方 ZIP](https://github.com/pampa0629/addp/actions/runs/46239942257/artifacts/15305445348)，SHA-256 `afc9a1875c46d7c41028011ce1e8880d8b7f5e68515d590b07bb83719c08d2cf`。

## 正交旋转矩形DEM坡度独立 Hosted 验收

`raster-slope-orthogonal-persistence` 沿[部署基线](#独立持久化专项公共前提)及[本组边界](#本组独立专项的核验与证据边界)。准备者 13 权限，初扫并签精确限时 metadata_read，执行者 12 权限并自动扫成果。分核身份、源与成果快照及完整扫描库存。600 秒含首扫、首算期望、执行、逐次全检与业务收尾。

坡度／坡向各在 16 条保存链后集中核公开 Meta 血缘，逐链唯一绑定当次执行。末段留 45 秒逐笔撤权、核到期前不可见，归档两类正式回执。

八组 degree／percent 双 COG 得 16 链。北向矩形、一般正交旋转（与同轴长／同输入北向逐位对照）、90°／180°、两英尺、跨 512 块第二带混合 NoData／mask／alpha／非有限／零及全无效。独立 Horn 九点按有效性、实际轴长、米制换算及 GDAL Float32 读取／舍入，与解析斜面和真实北向成果交叉核。禁产品算法或临时放容差。全 COG 回读核像元／mask、六仿射、CRS、单位、布局及实际 nearest。

坡度、坡向共用 17 类双语节点拒绝。八格网（剪切、一 ULP 近似正交、两单轴镜像、地理、缺 CRS、缺定位、退化）、三波段（0、越界、alpha）、四高程单位（不支持、空串、冲突、未知）及 scale／offset。坡度加非法坡度单位得 18 类／36 次。前置选源／准备／读取失败另记。复数、混合 alpha、最小尺寸、极限及注入限 Native。布尔单位归提交类型拒绝，双语限 Native，节点用空串。

136＋36×16＝712 全检，53 物理调用含首份参考，缓存清理另计。沿本组核物理、扫描／血缘、源与旧成果。留 16 原 COG、大小／SHA、冻结期望、终态及退出证据。准备后固定完整业务 SHA，留编排 SHA 和祖先关系。

前两轮 Hosted 均缺原 HTTP，首轮还缺原堆栈。两轮 Platform 的原完整日志仅证标准 make test-platform 依赖链中的 45 坡度组合及后续 Go T1 通过。

| 固定版本／实际运行 | 首败、修复与验收边界 |
| --- | --- |
| `90d63b065`／Hosted42479552549 | 来源结构读取AttributeError，矩阵／原件无完成证据；14精确Grant已撤、待办空。Meta日志证缺CRS持久事实，固定源码与本地真实读取器红绿支持根因；修正接受合法`spatial:null`，仍拒畸形节点／媒体内容／extent泄漏。 |
| `dd201c02f`／[Hosted42549948422／128943056914](https://github.com/pampa0629/addp/actions/runs/42549948422/job/128943056914) | 根扫描身份KeyError；检出／祖先／七服务同源通过，业务16.399秒、阶段空，参考／矩阵未执行、0 COG。19精确Grant全撤／隐藏、无待办。栈／源码／复现指向根扫描省略父执行字段时直接索引；共享校验器将已验证无父执行值写null，自动成果仍严核父执行／User／Tenant／Engine。 |
| `dd201c02f`／Platform42489265940／Job128757843713 | 含原3本机超时例，6.092秒／OK。本机3个60秒超时仍失败，Linux不解释宿主根因，无加时／重跑。 |
| `55fb679016e1397045735ff8f3f4078accc42cf4`／[Platform42924607122／130207746240](https://github.com/pampa0629/addp/actions/runs/42924607122/job/130207746240) | 6.236秒／OK，后续为隔离身份Go T1；父字段修复及两回归文件与`80637f0a9`逐字节一致。 |

**固定 Hosted 通过。** 业务 `a592b1b15274b616e1c5c42865781d672500d253`、编排 `b94d4aebf4b1ddd3d79a9a70cc1000229f5d41a3`。业务 225.328 秒，门禁 225.792／600 秒，16 链、36 双语拒绝、712 全检。16 原 COG 离线核 539,092 像元及 mask、Horn 度数／百分比、六仿射／CRS／布局／概览。三方大小、精确扫描、内部操作、当前公开血缘及 Monitor 已核，35 笔到期前撤权并核不可见，Infra 零残留。[固定 Job](https://github.com/pampa0629/addp/actions/runs/46217187902/job/141203857839) · [官方 ZIP](https://github.com/pampa0629/addp/actions/runs/46217187902/artifacts/15293776367)，SHA-256 `0aa0e4df4f3ad15a59aba1d4c62bcde2650f40c95b0837097acc7f5c71f27a06`。

**坡度与坡向单位夹具。** `b9681afea` 的[Execution Runner](https://github.com/pampa0629/addp/actions/runs/45870104442/job/140083000003)运行 `make test-execution-online-ci-runner`，过 160 项登记、42 项共享准备及隔离身份 Go T1。[平台一致性](https://github.com/pampa0629/addp/actions/runs/45870104442/job/140083000201)实际运行 `make test-platform-preflight`、`make test-platform-checks` 并通过。[Linux Native](https://github.com/pampa0629/addp/actions/runs/45870104442/job/140083000499)在 Ubuntu 24.04／GDAL 3.8.4 运行 `make test-geopython-workflow`，22,120 通过、141 警告、1890.39 秒，失败／跳过／筛除为 0；NetCDF 另过 109 项。独立业务仍按各自原件。

## 正交旋转矩形 DEM 坡向独立 Hosted 验收

`raster-aspect-orthogonal-persistence` 复用[正交坡度身份、NFS 与计时](#正交旋转矩形dem坡度独立-hosted-验收)，固定业务和编排源码。16 COG 链覆盖北向和正交斜旋的四基本方向、直角／半转、反斜旋跨北、两英尺、第二带跨 512 块混合覆盖、全无效。独立 Horn 向量交叉核解析斜面，验有效北向零、平地 NoData、跨北回绕。最大环形角差 5×10⁻⁵ 度，Float64／degree／NaN。

沿上节共用 17 类，中英各一次，严格核节点、原因及冻结语言。数值极限与故障注入限 Native，布尔单位沿同一提交校验。

136＋544＝680 全检，存 16 原 COG、大小／SHA、冻结期望及终态。[物理、血缘与退出](#本组独立专项的核验与证据边界)

**固定 Hosted 通过。** 业务 `a592b1b15274b616e1c5c42865781d672500d253`、编排 `b10af9965d5c683a991571f7356e610eaaf48f2a`。348.303／600 秒，16 链、34 双语拒绝、680 全检／51 物理读取。16 原 COG 离线核 272,130 像元及 mask、六仿射／CRS／COG／nearest，三方大小、精确扫描、当次血缘及 Monitor 已核。43 笔到期前撤权并核不可见，Infra 零残留。[固定 Job](https://github.com/pampa0629/addp/actions/runs/46221055163/job/141215620741) · [官方 ZIP](https://github.com/pampa0629/addp/actions/runs/46221055163/artifacts/15298811281)，SHA-256 `45ac227b4e937af06c6422f4cf98c820a10c56c355641dd0be4f3d8e6cc05b44`。[同业务源码 Linux 全量](https://github.com/pampa0629/addp/actions/runs/46215899362/job/141199839831)过 22,120 项，NetCDF 另过 109。

## 正交旋转矩形 DEM 晕渲独立 Hosted 验收

`raster-hillshade-orthogonal-persistence` 沿[本组边界](#本组独立专项的核验与证据边界)及[正交坡度准备与执行分工](#正交旋转矩形dem坡度独立-hosted-验收)，固定业务和编排源码。

16 链含北向、90°、180°、正／反斜旋迎光／背光十链，垂直光两链，英尺交叉及默认光照两链，跨 512 块和全无效各一链。独立 Horn 及投影光源全检灰度，核背光有效值 1、平地受光、九点有效、同组灰度／mask 一致，保六仿射／CRS、Float64／NaN、逐级 nearest。

17 类双语节点拒绝含格网、波段、高程单位（含空串）、scale／offset。布尔单位提交及双语 Native 沿坡度，非法光照按英文契约归 Native，极限与注入同限 Native。136＋544＝680 全检，留 16 原 COG、大小／SHA、冻结期望、终态及本组退出。业务 `98a688a6f`／编排 `abcc1e4bd`，通过 16／34／680 及 36 笔撤权。[Hosted 44340064500／Job134927289489](https://github.com/pampa0629/addp/actions/runs/44340064500/job/134927289489) · [固定 Hosted、Linux 和三轮首败](../../../plan/栅格算子体系后续专题.md#二当前验收基线)

## 本组独立专项的核验与证据边界

本组仅 14 个明确引用的专项，共用[部署基线](#独立持久化专项公共前提)，各 600 秒。栅格 12 权限与拓扑 11 权限分列，准备者和 metadata_read Grant 按专节。

[成果与退出](#成果与退出的共用核验) · [实际成果、扫描和血缘](#实际成果与血缘核对)。各专项保留矩阵、独立参考与归档范围。[栅格算子契约](../../workflow/栅格算子契约.md#栅格计算契约) · [矢量算子契约](../../workflow/矢量算子契约.md)

沿各 Runner、`make test-raster-online-runner` 或原拓扑入口、`make test-geopython-workflow` 及选择／登记验证。固定源码只认实际范围。[后续事项](../../../plan/栅格算子体系后续专题.md#三后续工作)
