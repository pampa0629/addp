# ADDP Online 场景：Manager与空间成果

[返回测试与验收总入口](../../addp测试与验收规范.md)

[T4 通用准入、取证与清理](../T4-Online验收规范.md)

[文件读取与收尾](Manager文件与预览.md#文件读取-case-的公共准备与收尾) · [持久化前提](#独立持久化专项公共前提) · [Runner／Native](#独立持久化专项验证入口) · [水文与分区](水文与地形成果验收.md#水文与分区统计专项共同要求) · [水文固定结果](D8水文分析.md#水文专项的固定结果与待验边界) · [邻域与 IDW](邻域统计与IDW.md#邻域与-idw-专项共同要求)

[混合检索](#manager-hybrid-search) · [PMTiles](#vector-pmtiles-workflow) · [等值线][doc6] · [分类转面][doc7] · [矢量栅格化][doc1] · [容量][doc8] · [低盘][doc9] · [DEM](水文与地形成果验收.md#dem-专项共同验收边界)

| 内容 | 场景入口 |
| --- | --- |
| <a id="manager-internal-artifact-lineage"></a><a id="明确的验收-case"></a><a id="文件读取-case-的公共准备与收尾"></a><a id="surfer-grd-读取"></a><a id="grd-格式准入"></a><a id="grd-四份样例"></a><a id="grd-页面与原件"></a><a id="grd-清理与能力边界"></a><a id="grd-分版本证据"></a><a id="kml-实际页面导出"></a><a id="avro-单文件表格读取"></a><a id="avro-来源与权限"></a><a id="avro-三种-codec"></a><a id="avro-分页与批量传输"></a><a id="avro-清理与未覆盖项"></a><a id="avro-验证与历史证据"></a><a id="orc-单文件表格-hosted"></a><a id="orc-入口与权限"></a><a id="orc-平坦字段与批量传输"></a><a id="orc-嵌套对象与数组只读"></a><a id="orc-源变化与读取限制"></a><a id="orc-清理与报告"></a><a id="orc-分层验证与历史证据"></a><a id="feather-v2-基础标量独立-hosted"></a><a id="feather-身份与基础标量"></a><a id="feather-时间字段"></a><a id="feather-日期与定点小数"></a><a id="feather-清理与未覆盖项"></a><a id="feather-分版本证据"></a><a id="csvtsv-gb18030-独立读取设置-case"></a><a id="gb18030-身份与来源准备"></a><a id="gb18030-结构与内容投影"></a><a id="gb18030-页面读取与原件"></a><a id="gb18030-清理与能力边界"></a><a id="gb18030-分层验证与历史证据"></a><a id="filegdb-实际页面导出"></a><a id="mysql-filegdb-实际页面导出"></a><a id="tiff-无定位小图的-cog-布局回归"></a><a id="tiff-minio-无定位小图"></a><a id="tiff-nfs-渲染与自然到期"></a><a id="tiff-msk-组成扩展"></a><a id="tiff-组成的浏览器画布断言"></a><a id="tiff-清理与共同边界"></a><a id="tiff-分版本证据"></a><a id="envi-双文件-cog限定-hosted-已验收"></a><a id="envi-身份与来源"></a><a id="envi-精确组成授权"></a><a id="envi-minio-持续节点授权"></a><a id="envi-cog-与缓存"></a><a id="envi-撤权恢复与组成变化"></a><a id="envi-清理与失败"></a><a id="envi-验证与历史证据"></a><a id="img-原生扫描与-cog-快显"></a><a id="imgjpeg2000-正文分工与来源"></a><a id="imgjpeg2000-cog-与缓存"></a><a id="imgjpeg2000-页面与原件"></a><a id="imgjpeg2000-清理与验证"></a><a id="imgjpeg2000-历史证据与未覆盖项"></a><a id="部署模型转换与通用清理"></a><a id="点云与-pptx"></a><a id="彩色-fbx-只读预览"></a><a id="max-模型-hosted-验收"></a><a id="kmlgmltopojson-的-s3-兼容消费"></a><a id="设备静态轨迹范围读取"></a><a id="表格json-与八模型固定断言"></a><a id="manager-文件与预览"></a>Manager 与文件 | [内部产物与 case](Manager文件与预览.md#manager-internal-artifact-lineage) · [混合检索](#manager-hybrid-search) · [KML／GML／TopoJSON S3](Manager文件与预览.md#kmlgmltopojson-的-s3-兼容消费) · [设备静态轨迹](Manager文件与预览.md#设备静态轨迹范围读取) |
| 表格读取 | [ORC 单文件](Manager文件与预览.md#orc-单文件表格-hosted) · [Avro 单文件](Manager文件与预览.md#avro-单文件表格读取) · [Feather V2](Manager文件与预览.md#feather-v2-基础标量独立-hosted) · [CSV／TSV GB18030 读取设置](Manager文件与预览.md#csvtsv-gb18030-独立读取设置-case) |
| 表格历史证据 | [ORC 平坦传输／嵌套只读](Manager文件与预览.md#orc-分层验证与历史证据) · [Avro 首轮／复验](Manager文件与预览.md#avro-验证与历史证据) · [Feather 分版本](Manager文件与预览.md#feather-分版本证据) · [GB18030 本地／Hosted](Manager文件与预览.md#gb18030-分层验证与历史证据) |
| <a id="grib2-单文件只读"></a><a id="grib2-授权与来源"></a><a id="grib2-逐消息数值"></a><a id="grib2-页面切片与原件"></a><a id="grib2-清理与未覆盖项"></a><a id="grib2-验证与历史证据"></a><a id="netcdf-单文件只读"></a><a id="netcdf-来源与权限"></a><a id="netcdf-变量与切片"></a><a id="netcdf-页面与原件"></a><a id="netcdf-清理与未覆盖项"></a><a id="netcdf-验证与历史证据"></a>媒体与容器读取 | [NetCDF](科学容器只读验收.md#netcdf-单文件只读) · [GRIB2](科学容器只读验收.md#grib2-单文件只读) · [ENVI 双文件 COG](Manager文件与预览.md#envi-双文件-cog限定-hosted-已验收) · [Surfer GRD](Manager文件与预览.md#surfer-grd-读取) |
| 媒体读取历史证据 | [NetCDF 授权契约适配](../evidence/资源读取与预览历史证据.md#netcdf-当前元数据授权契约适配--限定正式-hosted-通过) · [GRIB2 数值与页面](../evidence/资源读取与预览历史证据.md#grib2-单文件读取与切片--数值通过及页面收口) · [ENVI 精确组成](../evidence/资源读取与预览历史证据.md#envi-精确双文件现行权限正式复验通过2026-11-04) · [ENVI MinIO 节点](../evidence/资源读取与预览历史证据.md#envi-minio-持续节点新建文件及到期独立-hosted-通过2026-11-04) · [Surfer 四份 GRD](../evidence/资源读取与预览历史证据.md#surfer-6-ascii-扩展及四份-grd-读取--普通-user-hosted-t4) |
| <a id="拓扑构面面叠面缝悬点与线叠持久化vector-topology-persistence"></a><a id="拓扑持久化公共要求"></a><a id="主场景的固定输入输出与扫描血缘"></a><a id="主场景的独有几何断言"></a><a id="主场景报告失败证据与历史范围"></a><a id="多距缓冲独立场景"></a><a id="重合规整独立场景"></a><a id="重合规整与链路合并独立组合"></a><a id="面界提取独立普通用户场景"></a><a id="面界提取参数诊断独立实页"></a><a id="线端修剪独立普通user验收"></a><a id="算子参数错误独立普通-user-实页"></a><a id="近接检查独立双源-point-成果"></a><a id="线端延伸独立双源双成果"></a><a id="端点吸附独立线与point双成果"></a><a id="差集融合叠加与节点提取的专项授权边界"></a><a id="几何差集独立普通用户验收"></a><a id="融合几何独立普通用户验收"></a><a id="相交叠加独立普通用户验收"></a><a id="节点提取独立普通用户验收"></a><a id="nfs-geopackage-血缘权限专项验收"></a><a id="顶点提取独立场景"></a><a id="面邻检查独立普通用户场景polygon-adjacency"></a><a id="面邻准备批准与持久事实"></a><a id="面邻只读负例与失败原件"></a><a id="矢量拓扑持久化"></a>矢量与地图 | [拓扑持久化](矢量拓扑持久化.md#拓扑构面面叠面缝悬点与线叠持久化vector-topology-persistence) · [重合规整](矢量拓扑持久化.md#重合规整独立场景) · [PMTiles 工作流](#vector-pmtiles-workflow) |
| <a id="raster-workflow"></a><a id="镶嵌-whole-的-basic-重扫收敛"></a><a id="whole-重扫身份与断言"></a><a id="whole-元数据授权与受限快照"></a><a id="whole-专业-dto-与血缘投影"></a><a id="部署与主场景"></a><a id="栅格主场景运行准入"></a><a id="栅格主场景计算矩阵"></a><a id="栅格主场景元数据授权与事实取证"></a><a id="栅格主场景失败补偿与退出"></a><a id="栅格主场景固定结果与验收边界"></a><a id="普通-pngjpeg-页面导出"></a><a id="多来源计算与页面构图"></a><a id="多源加权与rgb合成"></a><a id="普通用户页面多选构图"></a><a id="分支血缘与源撤权"></a><a id="重分类与整数分组聚合"></a><a id="重分类规则与缺值"></a><a id="整数分组与精度"></a><a id="扩展阶段计数与验收边界"></a><a id="外部裁剪轮廓与局部更新"></a><a id="区域外裁剪持久化cog"></a><a id="有效像元轮廓只读geojson"></a><a id="局部更新持久化cog"></a><a id="阶段清单与固定结果"></a><a id="栅格工作流"></a><a id="分类栅格小斑块筛除独立-hosted-验收"></a><a id="分类小斑块筛除平方米面积阈值独立-hosted-验收"></a><a id="分类小斑块筛除指定类别保护独立-hosted-验收"></a><a id="raster-thin-persistence"></a><a id="raster-boundary-clean-persistence"></a><a id="raster-boundary-clean-two-rounds-persistence"></a><a id="分类栅格连通斑块编号独立验收"></a><a id="分类栅格与形态处理"></a>栅格流程与持久化 | [分类栅格与形态处理](分类栅格与形态处理.md) · [Raster 工作流](栅格工作流.md#raster-workflow) · [等值线][doc6] · [分类转面][doc7] · [矢量栅格化][doc1] · [整数分区统计][doc3] · [邻域统计][doc4] · [邻域百分位](邻域统计与IDW.md#raster-focal-percentile-persistence) · [邻域分类种类数](邻域统计与IDW.md#raster-focal-variety-persistence) · [筛除分类保护](分类栅格与形态处理.md#分类小斑块筛除指定类别保护独立-hosted-验收) · [筛除面积阈值](分类栅格与形态处理.md#分类小斑块筛除平方米面积阈值独立-hosted-验收) · [矢量分区统计][doc5] · [邻近距离][doc2] · [细化](分类栅格与形态处理.md#raster-thin-persistence) · [边界清理](分类栅格与形态处理.md#raster-boundary-clean-persistence) |
| <a id="raster-zonal-statistics-persistence"></a><a id="整数分区统计四条成功dag"></a><a id="非法波段与不同网格失败"></a><a id="独立csv核验与扫描血缘"></a><a id="固定hosted结果与范围"></a><a id="栅格分区加权统计独立-hosted-验收"></a><a id="栅格分区加权总体标准差独立-hosted-验收"></a><a id="栅格分区百分位独立-hosted-验收"></a><a id="栅格分区多百分位独立保存验收"></a><a id="栅格分区分类频数独立保存验收"></a><a id="vector-zonal-statistics-persistence"></a><a id="三条-geopackage-dag"></a><a id="独立物理核验"></a><a id="精确扫描与执行血缘"></a><a id="矢量面分区加权统计独立-hosted-验收"></a><a id="矢量面分区加权总体标准差独立-hosted-验收"></a><a id="矢量面分区面积加权统计独立-hosted-验收"></a><a id="矢量面分区面积加权总体标准差独立验收"></a><a id="矢量面分区百分位独立-hosted-验收"></a><a id="矢量面分区多百分位独立保存验收"></a><a id="矢量面分区分类频数持久化"></a><a id="vector-zonal-class-frequency-persistence"></a><a id="分区统计"></a><a id="失败清理与验收边界"></a>分区统计 | [栅格／矢量面、加权、百分位与分类频数](分区统计.md) · [失败、清理与验收边界](分区统计.md#失败清理与验收边界) |
| <a id="邻域与-idw-专项共同要求"></a><a id="邻域参数与专项范围"></a><a id="三种邻域加权方法的共同复核"></a><a id="三种加权方法的矩阵与拒绝条件"></a><a id="邻域加权求和独立-hosted-验收"></a><a id="邻域加权总体标准差独立-hosted-验收"></a><a id="邻域加权均值独立-hosted-验收"></a><a id="raster-focal-statistics-persistence"></a><a id="邻域输入与六条成功链"></a><a id="非法波段与窗口失败"></a><a id="独立numpy核验"></a><a id="邻域固定证据与未覆盖范围"></a><a id="raster-focal-percentile-persistence"></a><a id="百分位16条成功链"></a><a id="18类输入与36次准确失败"></a><a id="fraction独立期望与精度"></a><a id="712次全检与原件保真"></a><a id="raster-focal-variety-persistence"></a><a id="种类数成功矩阵与有效性"></a><a id="28次准确失败与诊断归属"></a><a id="独立预期与584次全检"></a><a id="冻结归档与验收边界"></a><a id="77-像元方窗独立-hosted-验收"></a><a id="米制圆形邻域统计独立验收"></a><a id="正交旋转网格米制圆形邻域统计独立验收"></a><a id="米制加权圆窗独立-hosted-验收"></a><a id="点数据idw插值独立-hosted-验收"></a><a id="idw最少支撑点数独立-hosted-验收"></a><a id="idw距离幂次独立-hosted-验收"></a><a id="idw最近n个支撑点独立-hosted-验收"></a><a id="邻域多百分位独立保存验收"></a><a id="邻域统计与-idw"></a>邻域与插值专项 | [三种加权方法共同复核](邻域统计与IDW.md#三种邻域加权方法的共同复核) · [7×7方窗](邻域统计与IDW.md#77-像元方窗独立-hosted-验收) · [米制圆窗](邻域统计与IDW.md#米制圆形邻域统计独立验收) · [多百分位](邻域统计与IDW.md#邻域多百分位独立保存验收) · [IDW基础](邻域统计与IDW.md#点数据idw插值独立-hosted-验收) · [最少支撑](邻域统计与IDW.md#idw最少支撑点数独立-hosted-验收) · [最近N点](邻域统计与IDW.md#idw最近n个支撑点独立-hosted-验收) · [距离幂次](邻域统计与IDW.md#idw距离幂次独立-hosted-验收) |
| <a id="raster-proximity-persistence"></a><a id="单位与网格"></a><a id="独立距离核验与扫描血缘"></a><a id="失败清理与验收边界-1"></a><a id="非方形像元邻近距离独立验收"></a><a id="正交旋转网格邻近距离独立保存"></a><a id="邻近距离"></a>邻近距离专项 | [基础方形][doc2] · [北向非方形](邻近距离.md#非方形像元邻近距离独立验收) · [正交旋转](邻近距离.md#正交旋转网格邻近距离独立保存) |
| <a id="整幅栅格百分位统计独立-hosted-验收"></a><a id="整幅栅格多百分位独立-hosted-验收"></a><a id="整幅栅格百分位统计"></a>整幅只读统计 | [单元素百分位](整幅栅格百分位统计.md#整幅栅格百分位统计独立-hosted-验收) · [多百分位](整幅栅格百分位统计.md#整幅栅格多百分位独立-hosted-验收) |
| <a id="点位栅格采样独立验收"></a><a id="双线性点位栅格采样独立验收"></a><a id="沿线栅格采样持久化"></a><a id="raster-sample-lines-persistence"></a><a id="栅格采样"></a>栅格采样 | [点位原值](栅格采样.md#点位栅格采样独立验收) · [双线性点位](栅格采样.md#双线性点位栅格采样独立验收) · [沿线采样](栅格采样.md#沿线栅格采样持久化) |
| <a id="点线密度专项共同要求"></a><a id="密度专项数量矩阵"></a><a id="点密度显式非负权重独立-hosted-验收"></a><a id="米制点核密度独立-hosted-验收"></a><a id="米制四次线核密度独立-hosted-验收"></a><a id="线密度显式非负权重独立-hosted-验收"></a><a id="米制圆形线密度栅格独立-hosted-验收"></a><a id="米制圆形点密度栅格独立-hosted-验收"></a><a id="点线密度"></a>点／线密度专项 | [共同要求与数量矩阵](点线密度.md#点线密度专项共同要求) · [点权重](点线密度.md#点密度显式非负权重独立-hosted-验收) · [点核密度](点线密度.md#米制点核密度独立-hosted-验收) · [线核密度](点线密度.md#米制四次线核密度独立-hosted-验收) · [线权重](点线密度.md#线密度显式非负权重独立-hosted-验收) · [uniform线](点线密度.md#米制圆形线密度栅格独立-hosted-验收) · [uniform点](点线密度.md#米制圆形点密度栅格独立-hosted-验收) |
| 容量与磁盘 | [分类蚕食容量][doc8] · [容量验证入口](栅格持久化与容量验收.md#分类蚕食容量的验证入口) · [临时磁盘保护][doc9] |
| <a id="dem-两点通视独立-hosted-验收"></a><a id="dem-单观察点可视域独立-hosted-验收"></a><a id="正交旋转网格通视与可视域独立-hosted-验收"></a><a id="dem-通视与可视域"></a>DEM 通视与可视域 | [两点通视](DEM通视与可视域.md#dem-两点通视独立-hosted-验收) · [单观察点可视域](DEM通视与可视域.md#dem-单观察点可视域独立-hosted-验收) · [正交旋转](DEM通视与可视域.md#正交旋转网格通视与可视域独立-hosted-验收) |
| <a id="平均剖面与切向曲率共同验收边界"></a><a id="dem-平均曲率独立-hosted-验收"></a><a id="dem-剖面曲率独立-hosted-验收"></a><a id="dem-切向曲率独立-hosted-验收"></a><a id="dem-平面曲率独立-hosted-验收"></a><a id="dem-地形位置指数tpi独立-hosted-验收"></a><a id="填挖方与tpi受控血缘取证修复"></a><a id="tpi验收计时与本轮独立期望值缓存"></a><a id="dem-地形崎岖度tri独立-hosted-验收"></a><a id="dem-地形粗糙度独立-hosted-验收"></a><a id="dem-曲率与地形指标"></a>DEM 地形与统计 | [填洼](D8水文分析.md#raster-fill-depressions-persistence) · [平均曲率](DEM曲率与地形指标.md#dem-平均曲率独立-hosted-验收) · [剖面曲率](DEM曲率与地形指标.md#dem-剖面曲率独立-hosted-验收) · [切向曲率](DEM曲率与地形指标.md#dem-切向曲率独立-hosted-验收) · [平面曲率](DEM曲率与地形指标.md#dem-平面曲率独立-hosted-验收) · [双 DEM 填挖方](水文与地形成果验收.md#双dem填挖方统计独立-hosted-验收) · [TPI](DEM曲率与地形指标.md#dem-地形位置指数tpi独立-hosted-验收) · [TRI](DEM曲率与地形指标.md#dem-地形崎岖度tri独立-hosted-验收) · [粗糙度](DEM曲率与地形指标.md#dem-地形粗糙度独立-hosted-验收) · [TWI／SPI](水文与地形成果验收.md#twispi-地形水文指数) |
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

## 独立持久化专项公共前提

**部署基线。** 手工 Hosted Linux x86_64、独占生命周期、同源 GeoPython 产品 Runtime 默认入口、当轮 NFS。分别证 Runtime 同路径 bind 写入与 Meta 原生 NFS 读。普通栅格 User 原 12 权限，准备者与拓扑按各节。禁接管个人服务、改产品／套件／权限／投影、重试、扩预算及新增夜间调度。

**五项准入。** [矢量栅格化][doc1]、[整数栅格分区统计][doc3]、[邻域统计][doc4]、[矢量分区统计][doc5]及[邻近距离][doc2]另核同源七个 Backend，预检＋业务各计 600 秒。引用部署基线的其他专项按各节准入和计时。

**首次源扫描。** NFS 固定源尚无 DataItem 时，按 Meta／System 引擎管理范围走集中扫描。派发前核隔离准备者，分记首扫、普通 User 执行与限时授权逐笔撤销。旧夹具仍由执行者首扫时记当前版准备待核，历史仅按固定源码认定。

### 成果与退出的共用核验

适用上述五项及明确引用的专项，权限、预算、算法、归档与额外清理按各节。

- **成果。** 独立期望与回读分存，核精确输出、扫描清单、源和先前成果。缓存限本轮，绑定输入及源 hash。[格式、大小与血缘][doc10]
- **失败。** 命中指定节点／原因／冻结语言，反向语言查询保诊断。权限、加载、保护投影等前置失败另记。核零发布／新增扫描，水文／分区与本组十四项另核零派生血缘。
- **清理。** 成败与部分启动均核工作目录／缓存、NFS export／目录、部署及 Infra，Runtime／镜像／registry、Grant 按各节。首败和清理错误分存，清理失败判整套失败。设施退出与业务 DELETE 各自取证。
- **层级。** Runner、Native、登记、Linux 全量、Hosted API 与实页分别认定。部分执行、跳过或共享计数不足以通过，缺原件不能记离线回读。UI、容量、其他影像、生产及后续 HEAD 另验。

### 独立持久化专项验证入口

五项 Runner 核夹具、场景、生命周期与登记，由 `make test-raster-online-runner` 聚合。Native 物理核验及篡改反例用 `make test-geopython-workflow`。

| 专项 | 脚本 Runner | Native 物理验证范围 |
| --- | --- | --- |
| [矢量栅格化][doc1] | `make test-vector-rasterize-online-runner` | 几何覆盖、完整 COG、篡改拒绝 |
| [整数栅格分区统计][doc3] | `make test-raster-zonal-statistics-online-runner` | 真实 GDAL／CSV、篡改拒绝 |
| [邻域统计][doc4] | `make test-raster-focal-statistics-online-runner` | 真实 GDAL／COG、篡改拒绝 |
| [矢量分区统计][doc5] | `make test-vector-zonal-statistics-online-runner` | 真实 GDAL／GeoPackage、篡改拒绝 |
| [邻近距离][doc2] | `make test-raster-proximity-online-runner` | 真实 GDAL／COG，像元／mask／单位／网格篡改拒绝 |

Hosted workflow 调各节 `make test-online ONLINE_SUITE=...`。[固定结果与缺口](../../../plan/栅格算子体系后续专题.md#二当前验收基线)

## raster-contour-persistence

等值线、分类转面、栅格化、蚕食及低盘分别核验。

<a id="等值线固定结果与验收边界"></a><a id="等值线自动扫描与血缘"></a><a id="等值线数学与保存"></a><a id="等值线持久化部署与nfs"></a><a id="分类转面扫描清理与未验范围"></a><a id="分类转面独立oracle"></a><a id="分类夹具与maskalpha"></a><a id="分类转面三条dag"></a><a id="raster-polygonize-persistence"></a><a id="固定hosted结果与边界"></a><a id="独立像元核验"></a><a id="非法字段失败"></a><a id="矢量栅格化三条成功dag"></a><a id="vector-rasterize-persistence"></a><a id="分类蚕食容量的固定版本证据"></a><a id="分类蚕食容量的验证入口"></a><a id="分类蚕食容量raster-nibble-capacity"></a><a id="raster-disk-pressure"></a>[栅格持久化与容量验收](栅格持久化与容量验收.md)

## 水文与分区统计专项共同要求

沿用上文独立持久化前提，按专项核算物理输出与失败。

<a id="实际成果与血缘核对"></a><a id="dem-专项共同验收边界"></a><a id="双dem填挖方统计独立-hosted-验收"></a><a id="dem-三维表面积统计独立-hosted-验收"></a><a id="水流功率指数-spi-独立-hosted-验收"></a><a id="地形湿度指数-twi-独立-hosted-验收"></a><a id="twispi-地形水文指数"></a><a id="正交旋转矩形dem坡度独立-hosted-验收"></a><a id="正交旋转矩形-dem-坡向独立-hosted-验收"></a><a id="正交旋转矩形-dem-晕渲独立-hosted-验收"></a>[水文与地形成果验收](水文与地形成果验收.md)

## 本组独立专项的核验与证据边界

本组仅 14 个明确引用的专项，共用[部署基线](#独立持久化专项公共前提)，各 600 秒。栅格 12 权限与拓扑 11 权限分列，准备者和 metadata_read Grant 按专节。

[成果与退出](#成果与退出的共用核验) · [实际成果、扫描和血缘][doc10]。各专项保留矩阵、独立参考与归档范围。[栅格算子契约](../../workflow/栅格算子契约.md#栅格计算契约) · [矢量算子契约](../../workflow/矢量算子契约.md)

沿各 Runner、`make test-raster-online-runner` 或原拓扑入口、`make test-geopython-workflow` 及选择／登记验证。固定源码只认实际范围。[后续事项](../../../plan/栅格算子体系后续专题.md#三后续工作)

[doc1]: 栅格持久化与容量验收.md#vector-rasterize-persistence
[doc2]: 邻近距离.md#raster-proximity-persistence
[doc3]: 分区统计.md#raster-zonal-statistics-persistence
[doc4]: 邻域统计与IDW.md#raster-focal-statistics-persistence
[doc5]: 分区统计.md#vector-zonal-statistics-persistence
[doc6]: 栅格持久化与容量验收.md#raster-contour-persistence
[doc7]: 栅格持久化与容量验收.md#raster-polygonize-persistence
[doc8]: 栅格持久化与容量验收.md#分类蚕食容量raster-nibble-capacity
[doc9]: 栅格持久化与容量验收.md#raster-disk-pressure
[doc10]: 水文与地形成果验收.md#实际成果与血缘核对
