# ADDP Online 场景：DEM 曲率与地形指标

[返回测试与验收总入口](../../addp测试与验收规范.md) · [返回空间成果场景](Manager与空间成果.md) · [栅格算子契约](../../workflow/栅格算子契约.md)

| 主题 | 结论入口 | 当前边界 |
| --- | --- | --- |
| 曲率 | [共同边界](#平均剖面与切向曲率共同验收边界)、平均、剖面、切向、平面 | Hosted 结果按各专项固定版本认定，旧超时和 double-free 保留为历史缺口 |
| TPI/TRI | [TPI](#dem-地形位置指数tpi独立-hosted-验收)、[TRI](#dem-地形崎岖度tri独立-hosted-验收) | 13 COG、矩阵拒绝、独立 Decimal 期望和物理回读已覆盖 |
| 粗糙度 | [粗糙度](#dem-地形粗糙度独立-hosted-验收) | 独立 max-min 期望与清理已覆盖，额外稳定性另验 |

Native、CI、受控页面、Hosted 与产品验收分开记账。四种曲率的 Hosted 归档缺 COG 原字节，像元核验以当轮在线报告为证；TPI/TRI/粗糙度归档 COG，源 TIFF 未归档，离线参考按固定夹具重建。原生稳定性待办见[后续专题](../../../plan/栅格算子体系后续专题.md#原生稳定性)。

## 曲率

### 平均、剖面与切向曲率共同验收边界

三项使用同源 Hosted/NFS、普通 User 原 12 权限和独立 600 秒业务预算。输入矩阵覆盖 519×515 投影网格、三种水平单位、不同 CRS、凹凸/鞍面/倾斜、NoData/mask/透明及部分透明。独立九点最小二乘核全像元，Float64/NaN/`1/metre`，剖面/切向 `RTOL=1e-10`、`ATOL=1e-11`。保存需同时核原网格、CRS、物理 artifact、Meta 正整数大小、概览和精确扫描血缘。

统一拒绝非法波段、alpha、复数、非法/冲突单位、经纬度、旋转/南向、缺 CRS/定位、scale/offset 未应用等输入。失败必须命中冻结双语错误，且不产生发布、扫描或派生残留。剖面/切向另拒非法 method。完整链路需独立期望、物理回读、权限、Monitor、清理和污染反例。

### DEM 平均曲率独立 Hosted 验收

8 条合法链覆盖三组单位、填洼/重分类、全无效、无完整邻域、小图、中心脉冲和合法零。独立九点设计矩阵与解析曲面核凸正凹负、边界一圈无效及概览实际取整。

- Hosted `05e44e4a0a3cce04c9860765745d074d0ab70e7c` [Run 40339721289/Job 121630801003](https://github.com/pampa0629/addp/actions/runs/40339721289/job/121630801003) 在 600 秒内通过 8 链/24 次拒绝、物理/血缘/Monitor/清理。Artifact `12659759018`。
- Native `cabfbe79c3d09c8db9211abbda8c848a0beb011f` [Job 121497755392](https://github.com/pampa0629/addp/actions/runs/40300756435/job/121497755392) 全量通过。旧 Python 原生崩溃仍待根因闭环。

### DEM 剖面曲率独立 Hosted 验收

12 条链覆盖单位、填洼/重分类、平地、零梯度、无效邻域、小图和默认/显式 mean。独立基本形式方向商核，平地 0、其他零梯度 NaN，默认/显式结果逐字节一致，13 类/26 次双语拒绝。

首轮 `06f9caf5637580d72e5ef571a8a14fd91d31cd46` [Job 121387037149](https://github.com/pampa0629/addp/actions/runs/40265540763/job/121387037149) 600 秒超时，无最终报告，清理通过。修正后 `909be4e7b1e1269c916bcf431c458f0e1db1dd17` 完成 12 链，负例和源最终核验未全完。正式 Hosted `7157fb44f4b09bb08e097469ecf5360e03c5c0af` [Job 121515098139](https://github.com/pampa0629/addp/actions/runs/40305988194/job/121515098139) 通过 12/26 及共同核验，Artifact `12643687867`。并行 double-free 根因未定。

### DEM 切向曲率独立 Hosted 验收

沿剖面矩阵增加横向凹凸、陡坡和非零切向判据。独立九点和基本形式核平地 0、零梯度 NaN，默认/显式 mean 同字节，合法非零梯度核 `profile+tangential=2×mean`。首败 `2f704eb174ba00a9f8e54318f22c5264f37c487a` [Job 121392642425](https://github.com/pampa0629/addp/actions/runs/40267387076/job/121392642425) 超时且无报告，清理通过。复验 `909be4e7b1e1269c916bcf431c458f0e1db1dd17` [Job 121408579032](https://github.com/pampa0629/addp/actions/runs/40272637832/job/121408579032) 通过 13/26、物理/血缘、228530 个共同有效像元和清理；完整 Job 日志未补取。Native 全量 Job 121379953801 通过，Hosted 整树和稳定性另验。

### DEM 平面曲率独立 Hosted 验收

独立九点等权拟合和等高线单位切向核，覆盖三组单位、平地/驻点/全无效/小图、实存 `8z+64`、默认/显式 mean/profile/tangential、圆等高线和极小梯度。Float64/NaN、每米、`RTOL=1e-10`、`ATOL=1e-11`，拒非法字段和定位。`79ebc6ff93f2301db51a34e64f54e7ac0976014b` [Linux Job 121440770332](https://github.com/pampa0629/addp/actions/runs/40283174360/job/121440770332) 全量通过；同源 Hosted [Job 121442687622](https://github.com/pampa0629/addp/actions/runs/40283794715/job/121442687622) 600 秒内通过 15/26、228529 个共同像元和清理。旧剖面超时、Platform crypto 冲突和 double-free 分开认定。

## TPI／TRI

### DEM 地形位置指数（TPI）独立 Hosted 验收

TPI 使用混合凸凹、平地/倾斜/鞍面、三组单位、填洼/重分类、Int64/UInt64 大基值、全无效/无完整九点矩阵。独立 Decimal 八邻均值核正负与精确零，拒非法波段、alpha、复数、单位、scale/offset、经纬度、旋转/南向、缺 CRS/定位。每次核 13 原 COG、大小/SHA 清单、Meta/Monitor、13 精确扫描、唯一血缘和清理。

Hosted `a26d758daab9149e6fdda628aa202957d9245906` [Job 122642624444](https://github.com/pampa0629/addp/actions/runs/40635880285/job/122642624444) 通过 13/26 和 13 原件核验。旧 `63d6299ea` 首条 execution 血缘失败，归档未完，不计通过。受控血缘、期望缓存和回执绑定沿[栅格工作流](栅格工作流.md)统一规则。

### DEM 地形崎岖度（TRI）独立 Hosted 验收

TRI 共用 TPI 输入和回读，使用独立 2500 位 Decimal Riley 平方和开方，拒一 ULP。`db2638ac9d7dc2f11a1fc949d0be77b0a0f238de` [Job 122694375654](https://github.com/pampa0629/addp/actions/runs/40652107491/job/122694375654) 通过矩阵、13 扫描、4,208,788 字节 ZIP digest/CRC、Meta/Monitor 和清理。Native 全量通过，额外类型、UI、容量和稳定性另验。

## 粗糙度

### DEM 地形粗糙度独立 Hosted 验收

覆盖中心极值、正负值、平地/斜面/鞍面、三单位、填洼/重分类、Int64/UInt64 大基值和无效邻域。独立 Decimal 核为中心九点 `max-min`，禁止半差或去趋势。`60da3691404ee74d3b6789d2948f575be1edef9c` [Job 122858214770](https://github.com/pampa0629/addp/actions/runs/40700360070/job/122858214770) 通过矩阵、13 扫描、血缘、物理回读和清理。范围外矢量断言失败仍保留为待办。

## 后续待办

1. 补齐四种曲率的可离线原件和稳定性根因证据。
2. 分别补 Hosted 整树、UI、容量、生产和完整 IAM，不从 Native/CI 结果推断。
3. 任何新证据只在本页增加固定版本、Run/Job、结论、首败和缺口，不恢复逐轮流水。
