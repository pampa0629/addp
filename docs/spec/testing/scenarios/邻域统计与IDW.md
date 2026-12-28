# ADDP Online 场景：邻域统计与 IDW

[返回测试与验收总入口](../../addp测试与验收规范.md) · [返回空间成果场景](Manager与空间成果.md) · [T4 Online 通用准入](../T4-Online验收规范.md)

公共部署、授权、扫描、回读、清理和 CI 规则归[Manager 与空间成果](Manager与空间成果.md)及[栅格算子契约](../../workflow/栅格算子契约.md)。本页只保留邻域和 IDW 的独有数学、输入、证据及未覆盖边界。

## 共同要求

所有专项使用隔离 Hosted/NFS、普通 User 既定权限、同源 Runtime 和 600 秒业务预算。独立 oracle 只读源像元/坐标、mask、NoData、Float64/NaN、仿射和 CRS，不复用产品算法或额外容差。物理 COG、Meta facts、扫描血缘、业务结果、撤权和清理分别回读，失败、取消、跳过和未执行不能计为通过。

只接受非空严格递增 percentiles。方窗支持 3/5/7，圆窗按源 CRS 和像元几何换算米制半径，权重矩阵保持契约方向。入口或节点拒绝非法波段、窗口、权重、复数、CRS 和旧 percentile 字段，且零新增执行。边界等号、NoData/mask/alpha、合法零负值、无有效正权重和未知定位分别核验。

## 三种邻域加权方法

求和逐项高精度累加，均值使用高精度加权除法，标准差使用中心偏差后开方。同比例权重不改变均值、标准差和逐像元 mask。中心零权重、全无效、非对称权重、分类重分类、旋转网格、scale-offset 和第二波段各有断言。固定源码 4aa64e2e62ee8096ccbdd59772551e4c2a2037c5 的三套 Hosted 复验通过 16 条保存链、56 次双语拒绝、1,032 次全检、73 次物理调用和逐笔撤权。[加权均值 Job](https://github.com/pampa0629/addp/actions/runs/47308287068/job/144956815655) · [标准差 Job](https://github.com/pampa0629/addp/actions/runs/47309895834/job/144962281572) · [求和 Job](https://github.com/pampa0629/addp/actions/runs/47310541739/job/144964474583)。极端溢出、TRI、其他权重和页面未覆盖。

- raster-focal-weighted-sum-persistence 额外核全 1/同比例权重、常量、零负值和溢出拒绝。
- raster-focal-weighted-stddev-persistence 采用总体方差，常量和单样本为零。
- raster-focal-weighted-mean-persistence 核原方法对照、同比例不变和缓存隔离。

## raster-focal-statistics-persistence

入口为 make test-online ONLINE_SUITE=raster-focal-statistics-persistence。固定 fe0d7cc8e 的 Hosted 证据覆盖 519×515 旋转多波段 TIFF、3/5 窗、sum/min/mean/max/stddev、NoData、mask、NaN/Inf、alpha、孔洞和重分类，精确扫描、血缘、源/旧成果保真和清理均通过。非法波段或窗口在写入前拒绝。未覆盖 Manager 页面、NFS 客户端写、Range、业务 DELETE、覆盖冲突、跨模块长窗和容量长测。

## raster-focal-percentile-persistence

16 条成功链覆盖 P0/P100、P25/P50/P75/P90、奇偶窗口、重复值、NoData/mask/alpha、scale-offset、旋转和缺定位。独立 Fraction oracle 线性插值，P50 和端点精确，其他值使用固定 rtol=4e-15。缺失/null/布尔/字符串/嵌套数组、越界 percentile、未知方法、非法窗口/波段/alpha/复数准确拒绝。固定源码 4aa64e2e62ee8096ccbdd59772551e4c2a2037c5 的 Job 144949735481 通过 16 保存链、36 拒绝、712 全检、52 物理调用和 22 笔撤权。首轮在无定位成果的 Meta 校验处停止，修复后才形成正式通过。

### 邻域多百分位独立保存验收

额外要求首扫指定 NFS 源、限时 metadata_read、冻结期望和 45 秒撤权窗口。历史 Hosted 运行在观察器准备或元数据刷新范围处停止，未形成完整业务证据，不能以本地 Runner 或其他百分位通过替代。待补业务保存、拒绝、全检、血缘和撤权回执。

## raster-focal-variety-persistence

只接受离散分类输入，零值是有效类别，NoData/mask 不计入。固定 Hosted 已覆盖成功矩阵、准确拒绝、独立全检、物理回读和清理。首轮 capabilities 结构断言失败，修复后的证据与首败分开。连续数值、未知分类语义和页面展示未覆盖。

## 方窗与圆窗

7×7 方窗必须使用完整 7×7 矩阵，不能把 5×5 断言改名。固定 Hosted Job 139735575180 通过 27 条链、拒绝矩阵、2,322 次全检、100 次物理调用和 42 笔撤权。边界、mask、旋转、NoData 和全 1 对照沿共同规则。

米制圆窗根据源 CRS 和像元仿射计算半径。未声明 CRS 或无法确定米制转换时拒绝定位，不从 EPSG 名称猜测。正交旋转矩形 DEM 使用完整仿射，不按轴对齐 bbox 替代。非方形像元、任意旋转角、超出样例的 CRS 和页面仍未覆盖。

米制加权圆窗同时核权重方向、零负值、空正权重和米制边界。固定通过范围限已登记矩阵，历史首跑的回执字段和 403 仍保留为首败。

## 点数据 IDW

四个 IDW 专项共享 NFS GeoPackage 点源和自包含 NFS TIFF 模板，目标 COG 使用独立批准和正式扫描。oracle 以源坐标、仿射、CRS 和精确米制距离计算，禁用产品插值和索引。页面、容量和非声明网格另验。

- 基础 IDW 复验通过基础、最少支撑点、距离幂次和最近 N 子集的成功链、准确拒绝、物理回读、双源血缘、逐笔撤权和零残留。固定基础 Job 144907437425。
- min_points 只接受整数，精确重合可豁免门槛，其他位置必须满足有效支撑点数，不能先截 N。固定 Job 144888866025 通过 16 保存链、54 拒绝、1,000 全检、71 物理调用和撤权。历史首跑在观察器本地化比较处失败，业务矩阵未执行。
- 距离幂次只接受声明值，使用 Fraction 或高精度 Decimal oracle。固定 Job 144623462050 通过 24 保存链、80 拒绝、2,220 全检、105 物理调用和 41 笔撤权。省略幂次与显式整数 2 一致，其他幂次和极端数值未外推。
- max_points 只接受正整数，按距离、X、Y 稳定排序，等距不能多取，先筛精确半径再截 N。固定 Job 144596828613 通过 16 保存链、78 拒绝、1,384 全检、95 物理调用和 49 笔撤权。大规模点集和重复索引未覆盖。

## 后续待办

1. 补多百分位、variety、旋转圆窗和观察器失败轮次的正式 Hosted 回执。
2. 保持独立物理核验、精确扫描血缘、撤权不可见和零残留，不用本地/CI 替代产品页面验收。
3. 新窗口、权重、坐标系、数据类型或页面能力须新增固定源码、实际 Job、首败和清理记录。
