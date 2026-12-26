# ADDP Online 场景：Manager 与空间成果

[返回 T4 Online 验收规范](../T4-Online验收规范.md) · [返回栅格成果验收范围](../../栅格成果验收范围.md) · [返回 Manager 文件与预览](Manager文件与预览.md)

本文只保留 Manager 空间成果场景的独有输入、数学判据、权限和证据边界。部署、扫描、清理和公共身份沿正式规范维护。

## 1. 公共准入与退出

每个场景必须绑定固定源码、Tenant/User、DataItem 组成、来源授权、execution/attempt 和 Hosted/本机层级。持久化成果还需证明提交、Meta 扫描、血缘、独立物理回读和按 Owner 清理。只读预览不创建任务或持久缓存，不能由页面显示补证物理结果。

成功、失败、取消、超时和未执行分开记录。API 200、缓存命中、replace 接受、平台门禁通过或外层零残留不能替代业务成果验收。

## 2. 文件与混合检索入口

`manager-hybrid-search` 只证明对象、任务和结果边界以及当前权限投影，不证明向量索引完整或跨租户可见。`vector-pmtiles-workflow` 只证明业务 PMTiles 来源、发布快照和地图读取，平台动态缓存另行取证。原件下载、Range、血缘和浏览器覆盖按文件预览专题。

## 3. 独立持久化成果

- **等值线/轮廓**：核等值线数学、alpha/mask、拓扑和 GeoPackage 回读。600 秒预算、replace 不等于已验证覆盖，也不等于创建冲突已解决。
- **分类转面**：三条 DAG、类别 mask/alpha、独立几何 oracle、扫描和清理分别取证。真实 T4 未运行的场景保持未验。
- **矢量栅格化**：三条成功 DAG、非法字段失败、像元独立核验和固定 Hosted 结果分开。公共部署条件不在各 case 重复。
- **分区统计**：栅格/矢量面、加权、百分位和分类频数使用不同分母与期望，必须物理读取结果并核血缘。
- **邻域百分位**：整幅/窗口、单元素/多百分位分别核容差、列表、Fraction、精度和缓存。原件保真与期望缓存是独立断言。
- **邻近距离**：基础方形、非方形和正交旋转网格分别核米制换算、几何准入和距离 oracle。未覆盖的旋转/非方形场景不能由方形网格补推。

## 4. 水文与 DEM

D8 河网、汇水点吸附、子汇水区、汇流面积、沿流距离、HAND、曲率、TPI/TRI、粗糙度、通视/可视域和端点吸附各自保留输入、窗口、边界、单位、精度和几何判据。页面或渲染图不能代替数值 oracle、原件和血缘。

## 5. 证据导航与待办

各 case 的代表性固定版本、实际 Job、首败、清理和未覆盖项统一放在[验收证据索引](../验收证据索引.md)及对应历史专题。尚未证明的真实 Hosted 业务、复杂输入、崩溃恢复、撤权后读取、独立物理回读和证书/公开入口保持待办。旧章节链接通过兼容锚点保留。


## 兼容旧链接

以下锚点对应已归并到现行章节的旧主题，保留用于历史链接定位。

<a id="18类输入与36次准确失败"></a>
<a id="28次准确失败与诊断归属"></a>
<a id="712次全检与原件保真"></a>
<a id="77-像元方窗独立-hosted-验收"></a>
<a id="addp-online-场景manager与空间成果"></a>
<a id="avro-三种-codec"></a>
<a id="avro-分页与批量传输"></a>
<a id="avro-单文件表格读取"></a>
<a id="avro-来源与权限"></a>
<a id="avro-清理与未覆盖项"></a>
<a id="avro-验证与历史证据"></a>
<a id="csvtsv-gb18030-独立读取设置-case"></a>
<a id="d8-上游最长流长持久化"></a>
<a id="d8-下游流长持久化"></a>
<a id="d8-水文分析"></a>
<a id="d8-汇水分区持久化"></a>
<a id="d8-汇流累积持久化"></a>
<a id="d8-河段编号独立持久化"></a>
<a id="d8-河网转矢量线独立-hosted-验收"></a>
<a id="d8流长统一入口的既有验收适配"></a>
<a id="dem-d8-流向持久化"></a>
<a id="dem-三维表面积统计独立-hosted-验收"></a>
<a id="dem-专项共同验收边界"></a>
<a id="dem-两点通视独立-hosted-验收"></a>
<a id="dem-切向曲率独立-hosted-验收"></a>
<a id="dem-剖面曲率独立-hosted-验收"></a>
<a id="dem-单观察点可视域独立-hosted-验收"></a>
<a id="dem-地形位置指数tpi独立-hosted-验收"></a>
<a id="dem-地形崎岖度tri独立-hosted-验收"></a>
<a id="dem-地形粗糙度独立-hosted-验收"></a>
<a id="dem-平均曲率独立-hosted-验收"></a>
<a id="dem-平面曲率独立-hosted-验收"></a>
<a id="dem-曲率与地形指标"></a>
<a id="dem-通视与可视域"></a>
<a id="envi-cog-与缓存"></a>
<a id="envi-minio-持续节点授权"></a>
<a id="envi-双文件-cog限定-hosted-已验收"></a>
<a id="envi-撤权恢复与组成变化"></a>
<a id="envi-清理与失败"></a>
<a id="envi-精确组成授权"></a>
<a id="envi-身份与来源"></a>
<a id="envi-验证与历史证据"></a>
<a id="feather-v2-基础标量独立-hosted"></a>
<a id="feather-分版本证据"></a>
<a id="feather-日期与定点小数"></a>
<a id="feather-时间字段"></a>
<a id="feather-清理与未覆盖项"></a>
<a id="feather-身份与基础标量"></a>
<a id="filegdb-实际页面导出"></a>
<a id="fraction独立期望与精度"></a>
<a id="gb18030-分层验证与历史证据"></a>
<a id="gb18030-清理与能力边界"></a>
<a id="gb18030-结构与内容投影"></a>
<a id="gb18030-身份与来源准备"></a>
<a id="gb18030-页面读取与原件"></a>
<a id="grd-分版本证据"></a>
<a id="grd-四份样例"></a>
<a id="grd-格式准入"></a>
<a id="grd-清理与能力边界"></a>
<a id="grd-页面与原件"></a>
<a id="grib2-单文件只读"></a>
<a id="grib2-授权与来源"></a>
<a id="grib2-清理与未覆盖项"></a>
<a id="grib2-逐消息数值"></a>
<a id="grib2-页面切片与原件"></a>
<a id="grib2-验证与历史证据"></a>
<a id="idw最少支撑点数独立-hosted-验收"></a>
<a id="idw最近n个支撑点独立-hosted-验收"></a>
<a id="idw距离幂次独立-hosted-验收"></a>
<a id="img-原生扫描与-cog-快显"></a>
<a id="imgjpeg2000-cog-与缓存"></a>
<a id="imgjpeg2000-历史证据与未覆盖项"></a>
<a id="imgjpeg2000-正文分工与来源"></a>
<a id="imgjpeg2000-清理与验证"></a>
<a id="imgjpeg2000-页面与原件"></a>
<a id="kml-实际页面导出"></a>
<a id="kmlgmltopojson-的-s3-兼容消费"></a>
<a id="manager-hybrid-search"></a>
<a id="manager-internal-artifact-lineage"></a>
<a id="manager-文件与预览"></a>
<a id="max-模型-hosted-验收"></a>
<a id="mysql-filegdb-实际页面导出"></a>
<a id="netcdf-单文件只读"></a>
<a id="netcdf-变量与切片"></a>
<a id="netcdf-来源与权限"></a>
<a id="netcdf-清理与未覆盖项"></a>
<a id="netcdf-页面与原件"></a>
<a id="netcdf-验证与历史证据"></a>
<a id="nfs-geopackage-血缘权限专项验收"></a>
<a id="orc-入口与权限"></a>
<a id="orc-分层验证与历史证据"></a>
<a id="orc-单文件表格-hosted"></a>
<a id="orc-嵌套对象与数组只读"></a>
<a id="orc-平坦字段与批量传输"></a>
<a id="orc-清理与报告"></a>
<a id="orc-源变化与读取限制"></a>
<a id="raster-boundary-clean-persistence"></a>
<a id="raster-boundary-clean-two-rounds-persistence"></a>
<a id="raster-contour-persistence"></a>
<a id="raster-disk-pressure"></a>
<a id="raster-distance-to-stream-d8-persistence"></a>
<a id="raster-fill-depressions-persistence"></a>
<a id="raster-flow-accumulation-area-d8-persistence"></a>
<a id="raster-flow-accumulation-weighted-d8-persistence"></a>
<a id="raster-focal-percentile-persistence"></a>
<a id="raster-focal-statistics-persistence"></a>
<a id="raster-focal-variety-persistence"></a>
<a id="raster-hand-d8-persistence"></a>
<a id="raster-polygonize-persistence"></a>
<a id="raster-proximity-persistence"></a>
<a id="raster-sample-lines-persistence"></a>
<a id="raster-snap-pour-points-persistence"></a>
<a id="raster-stream-order-d8-persistence"></a>
<a id="raster-subcatchments-d8-persistence"></a>
<a id="raster-thin-persistence"></a>
<a id="raster-watershed-d8-persistence"></a>
<a id="raster-workflow"></a>
<a id="raster-zonal-statistics-persistence"></a>
<a id="shreve-独立持久化验收"></a>
<a id="surfer-grd-读取"></a>
<a id="tiff-minio-无定位小图"></a>
<a id="tiff-msk-组成扩展"></a>
<a id="tiff-nfs-渲染与自然到期"></a>
<a id="tiff-分版本证据"></a>
<a id="tiff-无定位小图的-cog-布局回归"></a>
<a id="tiff-清理与共同边界"></a>
<a id="tiff-组成的浏览器画布断言"></a>
<a id="tpi验收计时与本轮独立期望值缓存"></a>
<a id="twispi-地形水文指数"></a>
<a id="vector-pmtiles-workflow"></a>
<a id="vector-rasterize-persistence"></a>
<a id="vector-zonal-class-frequency-persistence"></a>
<a id="vector-zonal-statistics-persistence"></a>
<a id="whole-专业-dto-与血缘投影"></a>
<a id="whole-元数据授权与受限快照"></a>
<a id="whole-重扫身份与断言"></a>
<a id="三条-geopackage-dag"></a>
<a id="三种加权方法的矩阵与拒绝条件"></a>
<a id="三种邻域加权方法的共同复核"></a>
<a id="主场景报告失败证据与历史范围"></a>
<a id="主场景的固定输入输出与扫描血缘"></a>
<a id="主场景的独有几何断言"></a>
<a id="冻结归档与验收边界"></a>
<a id="几何差集独立普通用户验收"></a>
<a id="分区统计"></a>
<a id="分支血缘与源撤权"></a>
<a id="分类夹具与maskalpha"></a>
<a id="分类小斑块筛除平方米面积阈值独立-hosted-验收"></a>
<a id="分类小斑块筛除指定类别保护独立-hosted-验收"></a>
<a id="分类栅格与形态处理"></a>
<a id="分类栅格小斑块筛除独立-hosted-验收"></a>
<a id="分类栅格连通斑块编号独立验收"></a>
<a id="分类蚕食容量raster-nibble-capacity"></a>
<a id="分类蚕食容量的固定版本证据"></a>
<a id="分类蚕食容量的验证入口"></a>
<a id="分类转面三条dag"></a>
<a id="分类转面扫描清理与未验范围"></a>
<a id="分类转面独立oracle"></a>
<a id="区域外裁剪持久化cog"></a>
<a id="单位与网格"></a>
<a id="双dem填挖方统计独立-hosted-验收"></a>
<a id="双线性点位栅格采样独立验收"></a>
<a id="固定hosted结果与范围"></a>
<a id="固定hosted结果与边界"></a>
<a id="地形湿度指数-twi-独立-hosted-验收"></a>
<a id="填挖方与tpi受控血缘取证修复"></a>
<a id="外部裁剪轮廓与局部更新"></a>
<a id="多来源计算与页面构图"></a>
<a id="多源加权与rgb合成"></a>
<a id="多距缓冲独立场景"></a>
<a id="失败清理与验收边界"></a>
<a id="失败清理与验收边界-1"></a>
<a id="实际成果与血缘核对"></a>
<a id="密度专项数量矩阵"></a>
<a id="局部更新持久化cog"></a>
<a id="差集融合叠加与节点提取的专项授权边界"></a>
<a id="平均剖面与切向曲率共同验收边界"></a>
<a id="彩色-fbx-只读预览"></a>
<a id="成果与退出的共用核验"></a>
<a id="扩展阶段计数与验收边界"></a>
<a id="拓扑持久化公共要求"></a>
<a id="拓扑构面面叠面缝悬点与线叠持久化vector-topology-persistence"></a>
<a id="整幅栅格多百分位独立-hosted-验收"></a>
<a id="整幅栅格百分位统计"></a>
<a id="整幅栅格百分位统计独立-hosted-验收"></a>
<a id="整数分区统计四条成功dag"></a>
<a id="整数分组与精度"></a>
<a id="文件读取-case-的公共准备与收尾"></a>
<a id="明确的验收-case"></a>
<a id="普通-pngjpeg-页面导出"></a>
<a id="普通用户页面多选构图"></a>
<a id="有效像元轮廓只读geojson"></a>
<a id="本组独立专项的核验与证据边界"></a>
<a id="栅格主场景元数据授权与事实取证"></a>
<a id="栅格主场景固定结果与验收边界"></a>
<a id="栅格主场景失败补偿与退出"></a>
<a id="栅格主场景计算矩阵"></a>
<a id="栅格主场景运行准入"></a>
<a id="栅格分区分类频数独立保存验收"></a>
<a id="栅格分区加权总体标准差独立-hosted-验收"></a>
<a id="栅格分区加权统计独立-hosted-验收"></a>
<a id="栅格分区多百分位独立保存验收"></a>
<a id="栅格分区百分位独立-hosted-验收"></a>
<a id="栅格工作流"></a>
<a id="栅格采样"></a>
<a id="正交旋转矩形-dem-坡向独立-hosted-验收"></a>
<a id="正交旋转矩形-dem-晕渲独立-hosted-验收"></a>
<a id="正交旋转矩形dem坡度独立-hosted-验收"></a>
<a id="正交旋转网格米制圆形邻域统计独立验收"></a>
<a id="正交旋转网格通视与可视域独立-hosted-验收"></a>
<a id="正交旋转网格邻近距离独立保存"></a>
<a id="水文与分区统计专项共同要求"></a>
<a id="水文专项的固定结果与待验边界"></a>
<a id="水流功率指数-spi-独立-hosted-验收"></a>
<a id="沿线栅格采样持久化"></a>
<a id="点云与-pptx"></a>
<a id="点位栅格采样独立验收"></a>
<a id="点密度显式非负权重独立-hosted-验收"></a>
<a id="点数据idw插值独立-hosted-验收"></a>
<a id="点线密度"></a>
<a id="点线密度专项共同要求"></a>
<a id="独立csv核验与扫描血缘"></a>
<a id="独立numpy核验"></a>
<a id="独立像元核验"></a>
<a id="独立持久化专项公共前提"></a>
<a id="独立持久化专项验证入口"></a>
<a id="独立物理核验"></a>
<a id="独立距离核验与扫描血缘"></a>
<a id="独立预期与584次全检"></a>
<a id="百分位16条成功链"></a>
<a id="相交叠加独立普通用户验收"></a>
<a id="矢量拓扑持久化"></a>
<a id="矢量栅格化三条成功dag"></a>
<a id="矢量面分区分类频数持久化"></a>
<a id="矢量面分区加权总体标准差独立-hosted-验收"></a>
<a id="矢量面分区加权统计独立-hosted-验收"></a>
<a id="矢量面分区多百分位独立保存验收"></a>
<a id="矢量面分区百分位独立-hosted-验收"></a>
<a id="矢量面分区面积加权总体标准差独立验收"></a>
<a id="矢量面分区面积加权统计独立-hosted-验收"></a>
<a id="种类数成功矩阵与有效性"></a>
<a id="端点吸附手工容量"></a>
<a id="端点吸附独立线与point双成果"></a>
<a id="等值线固定结果与验收边界"></a>
<a id="等值线持久化部署与nfs"></a>
<a id="等值线数学与保存"></a>
<a id="等值线自动扫描与血缘"></a>
<a id="算子参数错误独立普通-user-实页"></a>
<a id="米制加权圆窗独立-hosted-验收"></a>
<a id="米制四次线核密度独立-hosted-验收"></a>
<a id="米制圆形点密度栅格独立-hosted-验收"></a>
<a id="米制圆形线密度栅格独立-hosted-验收"></a>
<a id="米制圆形邻域统计独立验收"></a>
<a id="米制点核密度独立-hosted-验收"></a>
<a id="精确扫描与执行血缘"></a>
<a id="线密度显式非负权重独立-hosted-验收"></a>
<a id="线端修剪独立普通user验收"></a>
<a id="线端延伸独立双源双成果"></a>
<a id="节点提取独立普通用户验收"></a>
<a id="融合几何独立普通用户验收"></a>
<a id="表格json-与八模型固定断言"></a>
<a id="设备静态轨迹范围读取"></a>
<a id="近接检查独立双源-point-成果"></a>
<a id="邻域与-idw-专项共同要求"></a>
<a id="邻域加权均值独立-hosted-验收"></a>
<a id="邻域加权总体标准差独立-hosted-验收"></a>
<a id="邻域加权求和独立-hosted-验收"></a>
<a id="邻域参数与专项范围"></a>
<a id="邻域固定证据与未覆盖范围"></a>
<a id="邻域多百分位独立保存验收"></a>
<a id="邻域统计与-idw"></a>
<a id="邻域输入与六条成功链"></a>
<a id="邻近距离"></a>
<a id="部署与主场景"></a>
<a id="部署模型转换与通用清理"></a>
<a id="重分类与整数分组聚合"></a>
<a id="重分类规则与缺值"></a>
<a id="重合规整与链路合并独立组合"></a>
<a id="重合规整独立场景"></a>
<a id="镶嵌-whole-的-basic-重扫收敛"></a>
<a id="阶段清单与固定结果"></a>
<a id="非方形像元邻近距离独立验收"></a>
<a id="非法字段失败"></a>
<a id="非法波段与不同网格失败"></a>
<a id="非法波段与窗口失败"></a>
<a id="面界提取参数诊断独立实页"></a>
<a id="面界提取独立普通用户场景"></a>
<a id="面邻准备批准与持久事实"></a>
<a id="面邻只读负例与失败原件"></a>
<a id="面邻检查独立普通用户场景polygon-adjacency"></a>
<a id="顶点提取独立场景"></a>
