# DEM 与水文算子

[返回栅格算子契约](栅格算子契约.md#dem-地形分析)

## DEM 地形分析

### DEM 沿线高程剖面

`raster_elevation_profile(input_raster, input_gdf, band, id_field, spacing_metres, elevation_unit, method='cell')` 沿[沿线采样](栅格采样统计与分类.md#沿线采样)的二维投影 CRS、有效有限二维 LineString、显式唯一来源编号、正米制间距及起终点规则。里程按线几何顶点顺序累计。采样支持和原生 NoData、mask、alpha 判定复用原取样核心。默认 `cell`，可显式用 `bilinear`，仍要求所有正权重支持有效。

显式选择实数高程波段并声明 `metre/foot/us_survey_foot`。波段单位存在时必须可识别且与声明一致；单位为空时由提交者依据数据来源确认后声明。非默认 scale/offset 须先显式应用。仅对有效样本换算米，因子分别是 1、0.3048 和 1200/3937；水平里程独立使用投影轴单位，高程保持源垂直基准。合法零保留，非有限结果或非零下溢为零明确失败。

输出保留输入编号和业务属性、源 CRS、活动几何名及全部采样点，按源行和里程排列。新增 `distance_m`、可空 Float64 `elevation_m` 及字符串 `sample_status`，字段重名失败。按线分组，图表仅连接连续 `ok` 样本，单个有效点保留为点；`nodata` 和 `outside` 留行并置高程为 null，在该采样位置断开。断线反映实际样点状态。输出沿既有 GeoPackage 保存，通用沿线采样继续输出原存储值。

### 坡度、坡向、晕渲与等值线

**DEM 输入。** 沿[米制网格与有效像元][doc3]选实数数据波段，拒未应用的 scale/offset。`elevation_unit=metre/foot/us_survey_foot` 显式，已有高程单位须可识别且一致，水平与垂直分开换算。

`raster_slope`、`raster_aspect`、`raster_hillshade` 和 `raster_contour` 的 band 默认 1。前三项收米制正交矩形（含旋转），等值线仅北向无旋转，旋转先重投影。

前三项以 GDAL Horn 3×3 和实际米制两轴步长计算。坡度取梯度模，坡向将下坡方向投到 CRS 轴，晕渲以光源方位减去网格北的投影方位，高度角不变。私有北向计算网格保两轴长，成果保原定位、不重采样。最小 3×3，外缘与无完整有效邻域为 NaN，单波段 Float64。

- `raster_slope` 的 `slope_unit=degree/percent` 默认 degree。
- `raster_aspect` 以投影网格北为 0°、顺时针给出 [0,360) 下坡角，平坦为 NaN。
- `raster_hillshade` 的 `azimuth` 默认 315°、范围 [0,360)，`altitude` 默认 45°、范围 (0,90]。方位以投影网格北为 0° 顺时针。仅常规单光源晕渲，有效灰度 1–255，平地受光、背光 1 均有效。

`raster_contour` 最小 2×2，`interval`（有限正米数，以 0 米为基准）与 `levels`（有限且严格递增的米制高程）二选一。GDAL 仅用有效值插值，无补洞或分类面。输出源 CRS 的二维 LineString 和 Float64 `elevation`（米），可为空且保 Schema，走矢量保存。[GDAL DEMProcessing／ContourGenerateEx](https://gdal.org/en/stable/api/python/utilities.html)

### 曲率

`raster_curvature(input_raster, band, elevation_unit, method='mean')` 沿[DEM 高程准入][doc1]显式选波段，只收北向无旋转矩形。mean/profile/tangential/plan，禁重投影、重采样和平滑。

以中心为原点，x 向东、y 向北，间距用米。九点等权拟合 `z=a*x²+b*x*y+c*y²+d*x+e*y+f`（六系数自由）。减中心仅平移，整数先精确作差保 64 位微差。p=d、q=e、r=2a、s=b、t=2c，凸正凹负。默认平均曲率如下。

$$ H=-\frac{(1+q^2)r-2pqs+(1+p^2)t}{2(1+p^2+q^2)^{3/2}}. $$

水平／倾斜平面为 0，鞍面可因抵消为 0。曲率单位 `1/metre`，无倍率。闭式导数不逐格 SVD，mean 用归一梯度。米制步长须有限正，非有限高差、导数或曲率整次失败。

仅完整有效九点，外缘和孔洞一圈无效，无完整九点全 NoData。含一格 halo 读 ≤512×512，原网格单波段 Float64／NaN，清 scale/offset 和色表，COG 最近邻。Native 以独立最小二乘与解析面核符号、等权、单位、微差、边缘、跨块及故障。无多尺度、加权、平滑或地貌分类。

方向方法沿九点拟合，非零梯度时 `g=hypot(p,q)`、`u=p/g`、`v=q/g`。`profile` 为最大坡降竖剖面，反向结果相同。

$$ K_p=-\frac{r u^2+2suv+t v^2}{(1+p^2+q^2)^{3/2}}. $$

方向方法无阈值。九个原始值严格相等时为 0，否则零梯度处 NaN，含极值、鞍点及拟合水平有残差。倾斜平面为 0，极小非零梯度照算。按序缩放导数，方向未定义不改变 mean 的覆盖。

`tangential` 取切向 `(-v,u)` 的曲面法向曲率，横凸／发散为正、横凹／汇聚为负。符号不表示流量、侵蚀或地貌。

$$ K_t=-\frac{r v^2-2suv+t u^2}{\sqrt{1+p^2+q^2}}. $$

独立核 `K_p+K_t=2H`，实现直接算切向式以免相减损失精度。[Esri 曲面参数](https://pro.arcgis.com/en/pro-app/3.6/tool-reference/spatial-analyst/how-surface-parameters-works.htm)

非法方法双语列四种。

Native 用独立最小二乘、解析面和基本形式方向商核剖面／切向，涵盖零与极小梯度、64 位相邻值。[切向曲率场景](../testing/scenarios/DEM曲率与地形指标.md#dem-切向曲率独立-hosted-验收)

`plan` 取等高线水平投影的有向曲率，横凸／发散为正。

$$ K_{plan}=-\frac{r q^2-2spq+t p^2}{(p^2+q^2)^{3/2}}. $$

直接计算 plan。`K_t=K_plan*g/sqrt(1+g²)` 仅核非零梯度处一致性。高程乘正数或加常数不改变理论值。

二进制缩放避免形成 g³，极小非零梯度照算，非零不可表示或非有限均失败。

独立核等高线几何、解析面和数值极限。[四种曲率验收](../testing/scenarios/DEM曲率与地形指标.md#曲率)

### 三种九点地形指标的共用条件

TPI、TRI 及粗糙度沿[DEM 高程准入][doc1]，显式带及单位，限北向无旋转矩形。

输入任意正尺寸，仅完整有效 3×3 计算，否则 NoData。含一格 halo 读 ≤512×512，原网格单波段 Float64／NaN，metre，经 COG 保存。

按原生类型保高差至最终舍入。非有限或非零下溢为零失败，无效邻域的极值不触发结果错误。无半径、多尺度、平滑、标准化或分类。[地形指标验收](../testing/scenarios/DEM曲率与地形指标.md)

### DEM 地形位置指数（TPI）

`raster_tpi(input_raster, band, elevation_unit)` 为中心减其余八点等权均值，再换算米。正为较高、负为较低。平地、倾斜面和鞍点均可为零，不自动判山脊谷地。

保精确原生高差与抵消，最终一次舍入。无标准化 TPI。

### DEM 地形崎岖度（TRI）

`raster_tri(input_raster, band, elevation_unit)` 只实现 Riley TRI。中心与其余八点差的平方和开方，换算米，不除以 8 或去趋势。平地为 0，倾斜面通常为正。[GDAL Riley TRI](https://gdal.org/en/stable/programs/gdaldem.html#tri)

精确累计高差平方和二进制单位，最终根才舍入，保相邻 64 位微差。

### DEM 地形粗糙度（Roughness）

`raster_roughness(input_raster, band, elevation_unit)` 取九点极差换算米，无半差或去趋势。平地 0，倾斜面通常为正。[GDAL Roughness](https://github.com/OSGeo/gdal/blob/v3.8.4/apps/gdaldem_lib.cpp#L2467-L2488)

原生排序和精确差值只作最终舍入，保可表示的非零次正规数，COG 最近邻。

### 填挖方

`raster_cut_fill(input_raster, after_raster, band, after_band, elevation_unit, after_elevation_unit)` 各自显式选波段和单位，沿[DEM 准入][doc1]。两源同网格、北向无旋转，调用方保证垂直基准一致。

只计共同有效。后高为填、低为挖、严格相等不变，无近零阈值。高程转米，投影像元面积为宽×高×水平因子²，体积为高差×面积，无斜面或三角网。

一行普通 DataFrame。Int64 `total_count/valid_count/invalid_count/cut_count/fill_count/unchanged_count`，Float64 `valid_area_m2/cut_area_m2/fill_area_m2/unchanged_area_m2/cut_volume_m3/fill_volume_m3/net_increase_m3`。有效加排除等于总格，挖／填／不变合计有效数。挖填体积非负，净增加=填−挖。无共同有效格失败。

原生块 ≤512×512，精确有理高差与累计，各结果一次舍入。像元面积不可表示、面积／体积溢出或非零下溢失败。沿 CSV，无差值栅格、分区、设计面、松胀压实或工程认证。

### DEM 三维表面积统计

`raster_surface_area(input_raster, band, elevation_unit)` 沿[DEM 高程准入][doc1]显式选波段及单位。限北向无旋转矩形，米制步长须可表示。

四角完整有效的 2×2 像元中心面片按两条对角线各剖分一次，求两个三角形的叉积模长之半的和。逐片取 L=min、H=max 及 (L+H)/2，全图分别累加。L/H 表示离散剖分差异，无实地误差界。无跨孔洞、平滑和半格外扩，投影面积为有效面片数×米制格宽×高，结果随分辨率变化。

一行普通 DataFrame。Int64 `total_quad_count/valid_quad_count/invalid_quad_count`，Float64 `projected_area_m2/surface_area_low_m2/surface_area_high_m2/surface_area_mean_m2/surface_to_projected_ratio`。总面片 max(width−1,0)×max(height−1,0)，有效加排除等于总数。比值=平均表面积／有效投影面积，平地面积等且比值 1，倾斜平面取斜面积。禁止用舍入坡度替代剖分，无完整有效面片失败。

按左上角分块，右下各多读一格（≤512×512），每片只计一次。高差、长度、叉积和投影面积保留精确有理值。开方、比较和累计保留上下界。仅当两端舍入到不同的 Float64 时提高精度重新求界，恰在中点时取尾数为偶数的一侧。非有限或非零下溢失败，无效片极值不参与。沿 CSV，无分区、外缘补偿、曲率、TIN、多尺度或工程认证。Native 用独立高精度叉积核解析平面、剖分、单位、64 位微差、跨块及故障。[测试场景](../testing/scenarios/Manager与空间成果.md#dem-三维表面积统计独立-hosted-验收)

### DEM 两点通视

`raster_line_of_sight(input_raster, band, elevation_unit, observer_xy, target_xy, observer_height_m, target_height_m)` 显式带及高程单位，支持米制正交矩形（含旋转）。两组有限 `[x,y]` 为 DEM 投影坐标，离地高度为显式有限非负米数。端点取半开像元地面值，重合、越界或无效失败。

完整仿射逆变换定位、像元坐标检查路径。全仿射位移及单位求精确水平距离平方，输出才舍入。旋转与北向分证。[正交旋转 Hosted](../testing/scenarios/DEM通视与可视域.md#正交旋转网格通视与可视域独立-hosted-验收)

视线在线性插值的两端地面加离地高度间。每格地表常量，核正长度交区，略过仅触角，沿格边验两侧。中途触地或在地面下均遮挡，零离地端点接触豁免。已知遮挡优先，否则路径含未知为无法判定，其余可见。

一行普通表，`distance_m` 为正 Float64，`status=visible/blocked/indeterminate`。逐格交点和原生高程精确比较，无固定步长或 epsilon，距离非有限或下溢为零失败。沿 `save` 输出 CSV。限投影平面，无双线性地表、地球曲率或折射。Native 核格角边、遮挡、NoData、单位、64 位、CSV 和拒绝。[两点 Hosted](../testing/scenarios/DEM通视与可视域.md#dem-两点通视独立-hosted-验收)

### DEM 单观察点可视域

`raster_viewshed(input_raster, band, elevation_unit, observer_xy, observer_height_m, target_height_m, radius_metres)` 共用[两点通视](#dem-两点通视)的 DEM、单位、定位和逐格规则。观察点须在半开范围且高程有效。`radius_metres` 有限正实数，拒布尔、字符串、null。

用原仿射及单位精确比平方距，半径含边界，无吸附或 epsilon。原网格单波段 Byte，0 遮挡、1 可见、2 无法判定、NoData 255。半径外及目标高程无效写 255。目标中心恰与观察点重合为 1，同格其他中心按实际路径。无有效目标可全 NoData，观察点仍须有效。

目标用原生高程加 target_height_m，[两点通视](#dem-两点通视)的格边角和遮挡优先级保持。精确有理比较，不用已舍入中心作差。

读 256×256、最多缓存 4 片，写 ≤512×512。逐格走射线，无全图射线矩阵，成本随目标数及路径长增长。失败即时关删私有结果，COG 最近邻。Native 独立格交核全图／mask、半径 ULP 边界、重合／子像元、贴地／边角、NoData、单位、64 位、跨块、COG 与失败。仅单观察点，沿用两点通视的地表模型。[可视域 Hosted](../testing/scenarios/DEM通视与可视域.md#dem-单观察点可视域独立-hosted-验收)

## D8 水文分析

### 填洼与流向

`raster_fill_depressions(input_raster, band, elevation_unit)` 沿[DEM 准入][doc1]显式选波段与单位，限北向无旋转矩形，转米溢出失败。

八邻接 [Priority-Flood（Barnes 等，2014）](https://doi.org/10.1016/j.cageo.2013.04.024)。图边和八邻接无效域（含孔洞）的有效格为开放出口，保原高程。其余取通往任一出口路径最大高程的最小值，且不低于原值。只抬洼地，无 epsilon，允许平坦。单行／列全部为边缘，全无效得全 NaN。

原网格单波段 Float64／NaN，metre，清 scale/offset、alpha 大小及色表。读 ≤512×512，图、访问状态和队列随全幅增长。无指定湖泊、限深、挖沟、流向或平坦排水。

`raster_flow_direction_d8(input_raster, band, elevation_unit)` 沿填洼准入。东、东南、南、西南、西、西北、北、东北依次 1、2、4、8、16、32、64、128。按高差／中心距选最陡，等坡先行后列。无更低邻居的开放边界为 0，无效为 NaN，无图外方向。

米制有限 Float64 精确相等即等高。等高八邻域以严格下坡格、开放终点为距离 0 种子，其余沿最短中心距，等长下一跳先行后列。横纵及 `hypot` 须有限正，统一单位不改排序。精确比值及累加保证每步降高程或种子距离，最终到开放终点。封闭洼地整次失败，提示先填洼。

同网格单波段 Float64／NaN，无高程单位、scale/offset 或色表，近邻概览。全无效得全 NaN，单行／列沿同规则。图、方向、距离及队列随图幅，无自动填洼、多流向或强制外排。

### 方向图与多源输入

方向消费者限已知线性单位的二维投影、北向无旋转矩形。码域 0、1、2、4、8、16、32、64、128，0 仅图边或八邻接有效／无效边界，其余指图内有效格。全图先拒非法码、伪终点、错下游及环路，含选区外或河网命中后的错误。

显式选各角色实数数据波段。方向、权重、标记、河网及 HAND 高程须同网格、完全同覆盖，禁止取交集或补零，拒未应用的 scale/offset。按[原生有效性][doc3]保 64 位相邻值。河网限 0／1，非终点河网下游也须为河网，断流失败。[D8 专项验收](../testing/scenarios/D8水文分析.md)

同网格单波段 Float64／NaN，单位由算子声明，清色表与 scale/offset。方向、编号、河网用最近邻 COG，矢量走 GeoPackage。拓扑内存随图幅。[生命周期与分层验收](栅格算子契约.md#生命周期与分层验收)

### 汇流计数、面积与权重

`raster_flow_accumulation_d8(input_raster, band, measure='count')` 显式选择方向波段，无需高程单位。

`count` 不计自身，A→B→C 得 0、1、2，开放终点保上游量。无单位，>2^53−1 失败，全无效成功。各终点计数＋1 的和须等于有效格数。无高程、径流或派生河网输入。

`measure` 只收精确小写 `count`（默认）和 `area`，读源前校验。`area=(count+1)×S` 含自身，S=横纵步长绝对值之积×水平单位因子²。A→B→C 得 S、2S、3S，单格出口为 S。单位 `m2`，只计投影格面积。

S 用精确比例转有限正 Float64，全无效仍验 S 和网格，最终溢出失败，计数上限仍适用。独立逐源核全图／mask 和出口面积守恒（有浮点容差），保 count 与双语回归。吸附仅收未加权 count。

`raster_flow_accumulation_weighted_d8(input_raster, weights_raster, band, weights_band)` 沿[方向图与多源输入][doc2]，有限非负权重保合法零。

传播上游总量加当前权重，输出排除自身。2→3→5 得 0→2→5，无入流为 0，全无效成功，全 1 等于 count。各终点结果加自身权重后求和，在 Float64 误差内等于总重。

保权重单位（可空），累积非有限则失败，无任意精度保证。无负重、沿途损耗、时序、面积、重采样或径流模型。Native 独立逐源核全图／mask、全 1、出口守恒、COG 及双语失败。

### 流长

`raster_flow_length_d8(input_raster, band, method)` 必填下表的小写方法，非法值读源前按提交语言拒绝。旧 DAG 用统一 ID 和显式方法，按[方向图与多源输入][doc2]校验全图。

下游流长的输入拒绝使用统一 `addp.execution-failure/v3` 节点诊断。原因前缀为 `operator_raster_d8_length_`，`band` 指向波段参数，`grid`、`code`、`terminal`、`outside`、`invalid`、`cycle` 指向 `input_raster`。方向指向图外与指向无效覆盖分别编码。提交语言决定保存的原因文案，查询语言不改写原因。私有执行不回传底层异常或路径。

| 方法 | 中心间路径长度（米） |
| --- | --- |
| `downstream` | 沿给定方向到开放终点，终点为 0，非零边界方向继续前行。 |
| `upstream_longest` | 无入流处为 0；在汇合处取各上游距离加对应步长的最大值，开放终点可大于 0。 |

横纵中心距转米，对角用 `hypot`，均须有限正。拓扑累计只计中心间距离，无半格或图外来水，非有限即失败。

单位 `metre`，保零，全无效成功。独立逐路径核全图，`rtol=1e-12, atol=1e-9`。无截断、到河网距离、权重／成本、多流向、矢量路线、三维／测地、时间／径流及自动流向、填洼、重投影。

### 汇水分区、吸附与指定点

`raster_drainage_basins_d8(input_raster, band)` 只用方向。每个 0 开放终点独立成区（相邻也独立），按终点行列从 1 编号，反向传播到所有到达者。非零边界照常沿方向，编号限当次结果。

出口数 >2^53−1 失败，全无效成功，无量纲，可接分类转面。独立逐源核编号、顺序、唯一归属和守恒。无指定点、嵌套、分级或径流。

`raster_snap_pour_points(input_raster, points_raster, band, points_band, radius_metres)` 须同网格、同覆盖的显式未加权 count 和点带，不能从值推断来源。两波段为 0 至 2^53−1 精确整数，标记 0 为未选，正编号全图唯一且至少一个。

`radius_metres` 有限非负，拒布尔／字符串。按矩形的米制步长搜圆内含边界有效中心，半径 0 保原点，步长不可表示则拒。可跨无效、分水岭和路线。先取最大原累积，并列按距离、行、列升序。两点同落位整次失败，不改选或重编号。

输出原点编号，其他有效 0，原无效 NaN，无单位。可接 `raster_watershed_d8`，其仍拒嵌套。双源全读，成本随图幅、点数、搜索范围。无矢量、自动半径、派生输入或碰撞兜底。Native 核覆盖、单位、圆边、并列、碰撞与保存。

`raster_watershed_d8(input_raster, points_raster, band, points_band)` 沿点标记准入，全无效／全零失败，无补零或吸附。

先验[方向全图][doc2]，包括点下游及区外。指定点与其上游标原编号，某点可到另一点则拒嵌套。未遇点为有效 0，原无效 NaN，无单位。无矢量点、自动出口、重叠多层及面积。Native 逐格追踪核编号／mask、点自身、未选零、错路线和嵌套拒绝。

`raster_subcatchments_d8(input_raster, points_raster, band, points_band)` 共用指定点准入，允许嵌套。

全图校验后，反向拓扑传播**首次遇到的指定点**编号，点归自身，得互斥增量范围，未遇为有效 0。无父子表、重叠层、面积或矢量。Native 核嵌套、并列支流、唯一／守恒、非嵌套等同 watershed、错路线及保存。

### 河网分级、距离与相对高程

`raster_stream_order_d8(input_raster, stream_raster, band, stream_band, method="strahler")` 按方向图及显式 0／1 掩膜分级。

`method` 限小写 `strahler`（默认）、`shreve`，读源前校验。[方向图与多源输入][doc2]规定整图与连续性。只计真实 D8 河网入流，河源为 1，开放终点保结果，独立河网分算。

| 方法 | 汇合规则 | 入流为 1＋1、2＋1、2＋2 时 |
| --- | --- | --- |
| Strahler | 取上游最高级别；最高级别出现至少两次则加 1。 | 2、2、3 |
| Shreve | 相加上游量级，每个显式河源贡献 1。此数不代表实际流量或汇水像元数。 | 2、3、4 |

需要阈值河网时先对既有汇流累积结果显式重分类。见 [Strahler／Shreve 定义](https://pro.arcgis.com/en/pro-app/3.6/tool-reference/spatial-analyst/how-stream-order-works.htm)。

无单位，非河网有效 0，空河网和全无效可成功，级别／量级 ≤2^53−1。无编号、矢量、剪枝或自动阈值。Native 独立递归核 Strahler、逐源核 Shreve 与出口守恒，并验汇合、断流、双语拒绝及 COG。

`raster_distance_to_stream_d8(input_raster, stream_raster, band, stream_band)` 沿[方向图与多源输入][doc2]校验整图及连续性。

取下游首次河网命中的中心间距离，河网为 0，边界非零照常前行。未达路径及终点为 NoData，空河网／全无效验准入后全 NoData。

单位 metre，沿流长步长，反向拓扑传播可达距离与补偿和，累计不可表示失败。无高差、成本、三维／测地或自动输入。Native 逐源核首次命中、覆盖、三单位、矩形对角、空域、断流和 COG／异步失败。

`raster_hand_d8(input_raster, stream_raster, elevation_raster, band, stream_band, elevation_band, elevation_unit)` 另按[DEM 准入][doc1]提供同网格、同覆盖高程，可为负。

全图按原高程核每条边下游 ≤ 当前，逆坡失败，无容差或修正。填洼方向须配一致高程，混用逆坡即拒。原高程减首次命中的河网高程后转米。河网及等高为有效 0，未达和无效为 NaN。空河网／全无效校验后全 NoData。

原生整数精确比和作差，浮点取原值，最终 Float64。非有限或正差下溢为零失败。仅垂直高差，无沿程、水深、水位、淹没或水动力。Native 独立逐源核基准、平坦、未达、mask、三单位、64 位微差、逆坡、双语拒绝、COG 和失败清理。[HAND 原始研究](https://www.sciencedirect.com/science/article/pii/S0022169411002599)

### 河段编号与矢量化

`raster_stream_link_d8(input_raster, stream_raster, band, stream_band)` 沿全图与连续性规则。

河源及 ≥2 入流的汇合格开新段，恰 1 入流沿上游段。只计 D8 河网边。汇合格归新段，孤立或汇合终点可各成一格段。按起点行列从 1 编号，每个河网格仅一段，段数 >2^53−1 失败，ID 限当次。

无单位，非河网有效 0，原无效 NaN，空河网和全无效可成功。无矢量、表、统计、剪枝或阈值。Native 独立上溯核编号、起点／汇合、唯一覆盖、断流、双语拒绝及清理。

`raster_stream_to_vector_d8(input_raster, stream_raster, band, stream_band)` 使用与河段编号相同的方向和河网波段。

按原 `link_id` 与下游顺序连中心。跨段边及汇合端点归上游线，下游从汇合中心开始，开放终点止于中心。孤立无边格令整批失败，无出边汇合终点段只作端点（ID 可间隔），有出边单格段连两中心。几何相交不改拓扑。

源 CRS 二维 LineString 按 `link_id` 升序。Int64 `link_id/from_row/from_col/to_row/to_col` 取实际首末中心的零基行列，Float64 `length_m` 为横纵对角中心距之和。坐标／累计／步长非有限、步长非正或相邻中心塌缩失败。空河网／全无效返完整空表，GeoPackage 保存，无 RasterArtifact。

共用河段编号，内存随图幅与顶点，无简化、补线、平滑、阈值、级别或节点表。Native 独立核每条河网边恰一次、方向、ID／字段、米制长度、单格、交叉独立、双语拒绝与真实保存。

## 地形水文指数

### 地形湿度指数 TWI

`raster_twi(input_raster, slope_raster, band, slope_band, slope_unit)` 显式选汇流面积和坡度实数数据波段，必填 `slope_unit=degree/percent`。面积波段须声明 `m2` 且计自身，沿 `raster_flow_accumulation_d8(measure='area')`。坡度已有单位须一致，缺单位取显式值。无外部算法或水文来源推断。

TWI 与 SPI 均须同网格、米制北向无旋转方形，拒未应用的 scale/offset。水平因子不改面积的 m² 口径。

TWI 取 `a=A/d`（d 为米制边长）和 `ln(a/tanβ)`。百分比令 tanβ=坡度/100，角度须 0≤β<90°。逐源有效域中面积 ≤0、负坡度或非法角度均失败，即使另一源无效。只算共同有效且坡度 >0，零坡度为 NoData，极小非零无阈值，无可算格为全 NaN。

两者保原值及米制宽度精确比，以 80 位 Decimal 的有界三角级数计算，最终转 Float64，非有限或非零下溢失败。按 512×512 分块，仅块内去重，同网格单波段 Float64／NaN，清 scale/offset 与色表，沿 COG。TWI 对数也用 80 位 Decimal，保负值和合法零，单位 `1`。

无多流向、土壤透水率、降雨、湿地识别或重算输入。[SAGA TWI](https://saga-gis.sourceforge.io/saga_tool_doc/9.12.0/ta_hydrology_20.html) 的宽度与零坡度以本契约为准。Native 核独立对数、坡度两单位、水平单位、64 位面积、覆盖、跨块及双语拒绝。[测试场景](../testing/scenarios/Manager与空间成果.md#地形湿度指数-twi-独立-hosted-验收)

### 水流功率指数 SPI

`raster_spi(input_raster, slope_raster, band, slope_band, slope_unit)` 共用 [TWI](#地形湿度指数-twi) 的面积、坡度、网格、逐源检查和精度。取 `(A/d)×tanβ`，A 含自身、单位 m²，d 为米制边长。

仅共同有效处算，零坡度得有效 0，无阈值，无共同有效格为全 NaN。输出单位 metre。

SPI 表达地形潜在侵蚀倾向，无实际功率、侵蚀量或泥沙量。不引入降雨、土壤、流量、多流向、对齐或新权限。[SAGA SPI](https://saga-gis.sourceforge.io/saga_tool_doc/9.0.0/ta_hydrology_21.html) 的宽度与零坡度以本契约为准。[测试场景](../testing/scenarios/Manager与空间成果.md#水流功率指数-spi-独立-hosted-验收)

[doc1]: #坡度坡向晕渲与等值线
[doc2]: #方向图与多源输入
[doc3]: 栅格算子契约.md#网格与有效像元
