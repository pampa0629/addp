# ADDP Online 场景：邻域统计与 IDW

[返回测试与验收总入口](../../addp测试与验收规范.md) · [返回空间成果场景](Manager与空间成果.md) · [T4 Online 通用准入](../T4-Online验收规范.md)

本页只保留各专项的验收结论、独有判据、固定证据和未覆盖项。公共部署、授权、扫描、回读、清理和 CI 规则归[Manager 与空间成果](Manager与空间成果.md)及[栅格算子契约](../../workflow/栅格算子契约.md)。

| 阅读主题 | 入口 |
|---|---|
| 共同规则 | [邻域与 IDW 专项共同要求](#邻域与-idw-专项共同要求) · [邻域参数与专项范围](#邻域参数与专项范围) · [三种邻域加权方法的共同复核](#三种邻域加权方法的共同复核) |
| 方窗/百分位 | [raster-focal-statistics-persistence](#raster-focal-statistics-persistence) · [raster-focal-percentile-persistence](#raster-focal-percentile-persistence) · [邻域多百分位独立保存验收](#邻域多百分位独立保存验收) · [raster-focal-variety-persistence](#raster-focal-variety-persistence) · [7×7 像元方窗独立 Hosted 验收](#77-像元方窗独立-hosted-验收) |
| 米制圆窗 | [米制圆形邻域统计独立验收](#米制圆形邻域统计独立验收) · [正交旋转网格米制圆形邻域统计独立验收](#正交旋转网格米制圆形邻域统计独立验收) · [米制加权圆窗独立 Hosted 验收](#米制加权圆窗独立-hosted-验收) |
| IDW | [点数据IDW插值独立 Hosted 验收](#点数据idw插值独立-hosted-验收) · [IDW最少支撑点数独立 Hosted 验收](#idw最少支撑点数独立-hosted-验收) · [IDW距离幂次独立 Hosted 验收](#idw距离幂次独立-hosted-验收) · [IDW最近N个支撑点独立 Hosted 验收](#idw最近n个支撑点独立-hosted-验收) |

## 邻域与 IDW 专项共同要求

所有引用本页的专项使用隔离 Hosted/NFS、普通 User 原 12 项权限、同源 Runtime、600 秒业务预算、4 CPU/2 GiB/无额外 swap（若该节声明）。独立 oracle 必须使用源像元/坐标、mask、NoData、Float64/NaN、仿射和 CRS，不能复用产品算法、抽样结果或额外容差。物理 COG、Meta facts、扫描血缘和业务结果须逐项回读，源和旧成果保持不变。

每轮固定 root/run、源码、源 hash 和执行输入。保存、扫描、授权、撤权和清理分别取证，清理失败即整套失败。失败、取消、跳过和未执行不得记为通过。确定性 Runner、Native/GDAL、Linux、页面、Hosted 和容量门禁分层记录。

## 邻域参数与专项范围

只接受非空严格递增 `percentiles`，单项使用 `[p]`，旧 `percentile` 不兼容。方窗支持 3/5/7，圆窗按米制半径和像元几何计算，权重矩阵按契约方向使用，不翻转、不补零。非法参数、波段、窗口、权重、复数和 CRS 分别在入口/节点返回准确双语 400，且零新增执行。

边界纳入采用精确几何判断，半径等号和相邻浮点必须独立验证。有效性先判原生 NoData/mask/alpha 再转 Float64，合法零和负值保留，无有效正权重时输出 NoData/NaN。缺定位保持未知，不从格式名称猜 CRS。

**3×3 中位数实页**已在本机单例核对 393,471 基础像元、98,050 概览像元、mask、六仿射、CRS、COG 布局和三方 SHA。该结果不替代 Hosted。

## 三种邻域加权方法的共同复核

均值、总体标准差、求和各覆盖 16 COG、56 次双语拒绝、1,032 次全检和 73 次物理调用。3/5 窗、非对称/同比例权重、中心零权重、全无效、分类重分类、旋转、缺定位、Int64/UInt64、第二波段 scale-offset/mask/alpha 均有独立断言。均值用 Decimal 加权除法，标准差用中心偏差后开方，求和逐项 Decimal 累加，禁产品算法和额外容差。

固定 Hosted 复验使用 `4aa64e2e62ee8096ccbdd59772551e4c2a2037c5`，三套均 attempt 1，通过 16 条保存链、56 次拒绝、1,032 次全检、73 次物理调用和逐笔撤权。[加权均值 Job](https://github.com/pampa0629/addp/actions/runs/47308287068/job/144956815655) · [总体标准差 Job](https://github.com/pampa0629/addp/actions/runs/47309895834/job/144962281572) · [求和 Job](https://github.com/pampa0629/addp/actions/runs/47310541739/job/144964474583)。原始 ZIP、失败记录和未覆盖项保留在[历史证据](../evidence/资源读取与预览历史证据.md)。其他权重、极端溢出、TRI 和页面覆盖不在本轮。

#### 三种加权方法的矩阵与拒绝条件

权重维度、元素类型、窗口、波段、alpha、复数和未知方法均拒绝。非标准 JSON、极限数值和混合类型只在 Native/GDAL 门禁验证，不把 Hosted 结果外推到未声明范围。

### 邻域加权求和独立 Hosted 验收

`raster-focal-weighted-sum-persistence`。全 1 与同比例放大权重应逐像元/mask 对照，常量按正权重质量处理，合法零负值保留，溢出和 NaN 仅在 Native 诊断。

### 邻域加权总体标准差独立 Hosted 验收

`raster-focal-weighted-stddev-persistence`。使用总体方差定义，常量/单样本为零，同比例权重不改变结果。高精度整数差值和极端类型属于 Native 未覆盖范围。

### 邻域加权均值独立 Hosted 验收

`raster-focal-weighted-mean-persistence`。同比例放大权重结果逐像元/mask 相等，原方法对照、缓存、撤权和清理沿共同矩阵核对。

## raster-focal-statistics-persistence

`make test-online ONLINE_SUITE=raster-focal-statistics-persistence`，Runner 为 `make test-raster-focal-statistics-online-runner`。固定 `fe0d7cc8e` 的 Hosted 证据通过六条 COG、三方大小、精确扫描/血缘、源/旧成果保真和清理。[Run 39228689716 / Job 117981136802](https://github.com/pampa0629/addp/actions/runs/39228689716/job/117981136802)。

### 邻域输入与六条成功链

519×515 旋转多波段 TIFF，覆盖 3×3/5×5、sum/min/mean/max/stddev、NoData、mask、NaN/Inf、alpha、跨块孔洞和重分类。

### 非法波段与窗口失败

非法波段和窗口必须在目标写入前拒绝，保留准确入口/节点诊断，不能生成成果或扫描血缘。

### 独立NumPy核验

独立核只读取源像元/掩膜和 scale-offset，边缘不补零，无效中心保持 NoData。只验证已声明样本。

### 邻域固定证据与未覆盖范围

未覆盖 Manager 页面、NFS 客户端写、HTTP Range、业务 DELETE、覆盖冲突、跨模块全窗口组合和容量长测。

## raster-focal-percentile-persistence

### 百分位16条成功链

16 条链覆盖 P0/P100、P25/P50/P75/P90、奇偶窗口、重复值、NoData/mask/alpha、raw scale-offset、旋转和缺定位。独立 Fraction 线性插值 oracle，端点和 P50 精确相等，其余按固定 Float64 容差 `rtol=4e-15`。

### 18类输入与36次准确失败

缺失/null/布尔/字符串/嵌套数组、越界百分位、未知方法、非法窗口/波段/alpha/复数均有入口或节点拒绝。非标准 JSON、极限权重和混合复数只归 Native。

### Fraction独立期望与精度

冻结期望绑定源码、参数、源 hash 和 run，禁止产品排序、插值或 NumPy quantile 代替。

### 712次全检与原件保真

固定 Hosted 复验使用 `4aa64e2e62ee8096ccbdd59772551e4c2a2037c5`，通过 16 保存链、36 拒绝、712 全检、52 物理调用和 22 笔撤权。[固定 Job](https://github.com/pampa0629/addp/actions/runs/47306199589/job/144949735481)。历史首跑在无定位成果的 Meta 校验处停止，第 16 链和拒绝矩阵未执行，修复后才形成正式通过。完整首败与 ZIP 保留在历史证据。

## 邻域多百分位独立保存验收

该专题额外要求首扫指定 NFS 源、限时 `metadata_read`、冻结期望和 45 秒撤权窗口。历史 Hosted 运行曾在血缘观察器准备或元数据刷新范围处停止，未生成完整业务证据；本节不得以本地 Runner 或其他百分位通过替代。待办是复跑固定 Hosted，补齐业务保存、拒绝、全检、血缘和撤权回执。

## raster-focal-variety-persistence

种类数只接受离散分类输入，零值为有效类别，NoData/mask 不计入。固定 Hosted 记录覆盖成功矩阵、准确拒绝、独立全检、物理回读和清理；首轮因无定位成果的 `capabilities` 结构断言失败，修复后证据按历史链接回读。连续数值、未知分类语义和页面展示未覆盖。

## 7×7 像元方窗独立 Hosted 验收

支持 7×7 的像元方窗必须以完整 7×7 矩阵核验，不能把 5×5 断言改名。边界、mask、旋转、NoData 和全 1 对照沿共同规则。固定 Hosted 通过 27 条链、拒绝矩阵、2,322 次全检、100 次物理调用和 42 笔撤权。[Hosted Job](https://github.com/pampa0629/addp/actions/runs/45768615395/job/139735575180)。历史失败、公开回执字段和清理结果仍保留在[证据专题](../evidence/资源读取与预览历史证据.md)。

## 米制圆形邻域统计独立验收

圆窗半径以源 CRS/像元几何转换为米，边界等号和旋转/非方形网格独立取证。未声明 CRS 或无法确认米制转换时拒绝定位和执行，不从 EPSG 名称猜测。全 1、加权和、均值、标准差分别使用各自 oracle，物理 COG、血缘、撤权和缓存清理沿共同规则。

## 正交旋转网格米制圆形邻域统计独立验收

正交旋转矩形 DEM 必须用完整仿射核算距离和窗口，不按轴对齐 bbox 替代。固定 Hosted 通过范围只覆盖已登记旋转样例；非方形、任意旋转角、超出样例的 CRS 和页面未覆盖。

## 米制加权圆窗独立 Hosted 验收

权重矩阵与米制边界同时生效，显式权重不翻转，零/负权重保留，空正权重输出 NoData。固定 Hosted 通过 27 条链、拒绝矩阵、2,322 次全检、100 次物理调用和撤权清理；历史首跑的回执字段和 403 仍作为失败证据，不覆盖修复后结论。

## 点数据IDW插值独立 Hosted 验收

四套 IDW 共享 NFS GeoPackage 点源和自包含 NFS TIFF 模板，目标 COG 走独立批准和正式扫描。独立 oracle 以源坐标、仿射、CRS 和精确米制距离计算，禁产品插值/索引。固定 Hosted 复验通过基础、最少支撑点、距离幂次和最近 N 四个子集的成功链、准确拒绝、物理回读、双源血缘、逐笔撤权和零残留。[固定基础 Job](https://github.com/pampa0629/addp/actions/runs/47293528642/job/144907437425)。页面、容量和非声明网格仍另验。

## IDW最少支撑点数独立 Hosted 验收

`min_points` 只接受整数，零/负/浮点/布尔/字符串/列表/对象拒绝。精确重合可豁免门槛，其他位置必须满足有效支撑点数，不截取前 N。固定 Hosted 通过 16 保存链、54 拒绝、1,000 全检、71 物理调用和撤权。[固定 Job](https://github.com/pampa0629/addp/actions/runs/47287874541/job/144888866025)。历史首跑在观察器本地化比较处失败，业务矩阵未执行，修复后证据需与首败分开。

## IDW距离幂次独立 Hosted 验收

幂次只接受声明的 1、2、3 等值，使用 Fraction/高精度 Decimal oracle，禁产品根式或区间舍入。固定 Hosted 通过 24 保存链、80 拒绝、2,220 全检、105 物理调用和 41 笔撤权。[固定 Job](https://github.com/pampa0629/addp/actions/runs/47209685500/job/144623462050)。省略幂次与显式整数 2 的结果已核验一致，其他幂次和极端数值未外推。

## IDW最近N个支撑点独立 Hosted 验收

`max_points` 只接受正整数，按距离、X、Y 稳定排序，等距不能多取，精确半径先筛再截 N。固定 Hosted 通过 16 保存链、78 拒绝、1,384 全检、95 物理调用和 49 笔撤权。[固定 Job](https://github.com/pampa0629/addp/actions/runs/47202258736/job/144596828613)。超出声明的点数、重复索引、非标准整数和大规模点集未覆盖。

## 后续待办

- 补齐多百分位、variety、旋转圆窗和历史观察器失败轮次的正式 Hosted 回执。
- 继续保持独立物理核验、精确扫描血缘、撤权不可见和零残留证据，不以本地/CI 结果替代产品页面验收。
- 任何新窗口、权重、坐标系、数据类型或页面能力都必须新增固定源码、实际 Job、首败和清理记录。
