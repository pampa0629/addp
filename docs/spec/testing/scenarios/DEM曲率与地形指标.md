# ADDP Online 场景：DEM 曲率与地形指标

[返回测试与验收总入口](../../addp测试与验收规范.md) · [返回空间成果场景](Manager与空间成果.md)

| 主题 | 正文入口 |
| --- | --- |
| 曲率 | [平均](#dem-平均曲率独立-hosted-验收) · [剖面](#dem-剖面曲率独立-hosted-验收) · [切向](#dem-切向曲率独立-hosted-验收) · [平面](#dem-平面曲率独立-hosted-验收) |
| TPI／TRI | [TPI](#dem-地形位置指数tpi独立-hosted-验收) · [TRI](#dem-地形崎岖度tri独立-hosted-验收) · [受控血缘](#填挖方与tpi受控血缘取证修复) · [期望缓存](#tpi验收计时与本轮独立期望值缓存) |
| 粗糙度 | [矩阵、独立参考与固定结果](#dem-地形粗糙度独立-hosted-验收) |

平均／剖面／切向沿[曲率共同边界](#平均剖面与切向曲率共同验收边界)。平面／TPI／TRI 与填挖方沿[DEM 四专项边界](Manager与空间成果.md#dem-专项共同验收边界)，粗糙度沿[独立专项边界](Manager与空间成果.md#本组独立专项的核验与证据边界)。Native、Hosted 与离线复核分记。

四种曲率的 Hosted 归档缺 COG 原字节，像元核验以当轮在线报告为证。TPI／TRI／粗糙度归档成果 COG，源 TIFF 未归档，离线参考按固定夹具重建。旧超时和原生崩溃按原证据认定。[原生稳定性待办](../../../plan/栅格算子体系后续专题.md#原生稳定性)

## 曲率

### 平均、剖面与切向曲率共同验收边界

三项各用手工 Hosted／NFS、同源默认 Runtime、普通 User 原 12 权限和独立 600 秒业务预算。剖面／切向禁加入 nightly 或取消排队任务。原套件、权限与产品行为保持。[栅格算子契约](../../workflow/栅格算子契约.md)

- **全幅。** 519×515 矩形投影，第二波段跨 512 块。核米／国际英尺／美制测量英尺及不同水平 CRS、凹凸／鞍面／倾斜、NoData／mask／全透明及部分透明。独立九点最小二乘核全像元。剖面／切向用 `RTOL=1e-10`、`ATOL=1e-11`，另核极小非零坡度、3×3 残差及无概览的 2×7 小图。跨方法关系仅作交叉核验。
- **保存与血缘。** 核原网格／CRS、Float64／NaN／`1/metre` 及 artifact＝物理＝Meta 严格正整数大小。最近邻概览逐层全读像元／mask，519×515 新建 COG 的整数减半顺序为 259×257、129×128、64×64，小图按实际。精确扫描绑定当次 execution／User／Tenant／Engine，核实际源血缘、Monitor、源和旧成果保持。剖面／切向在负例前逐条等 active derive，禁手工 collect 或重试。只复用当次只读独立期望，实际全读、精确求和、污染反例和容差保持。阶段仅记枚举、序号、状态、相对耗时及未完成项。
- **失败与退出。** 12 类含非法波段、alpha 作高程、复数、旋转／南向、经纬度／缺 CRS、缺定位、单位非法／冲突及未应用 scale／offset。剖面／切向另加非法 method。各用中英命中同次 curvature 与准确原因，反查保冻结语言。零发布／扫描／派生，工作区／NFS／部署／Infra 核零残留。
- **分层。** 各专项 Runner、GDAL／污染反例 `make test-geopython-workflow` 和登记 `make test-python-ci-registration` 分验。原生 64 位相邻高程、极限及不可表示步长另验。固定 API Hosted 限当轮，UI、容量、其他影像或源码、生产、业务 DELETE 及全量 IAM 另验。

### DEM 平均曲率独立 Hosted 验收

`raster-curvature-persistence`，`make test-raster-curvature-online-runner`。[三方法共同边界](#平均剖面与切向曲率共同验收边界)

8 链含三组高程／水平单位、填洼／重分类、全无效、无完整邻域、小于 3 行／列、中心脉冲及合法零。独立九点设计矩阵与解析曲面核等权、自由常数、凸正凹负和一圈无效邻域。首轮概览期望向上取整，按 GDAL `frmts/gtiff/cogdriver.cpp` 与原文件改整数减半，布局及误差判据保持。

- **Hosted。** `05e44e4a0a3cce04c9860765745d074d0ab70e7c` 的[Run 40339721289／Job 121630801003](https://github.com/pampa0629/addp/actions/runs/40339721289/job/121630801003) 在 600 秒内通过 8 链／24 次双语拒绝，含共用物理、扫描／血缘、Monitor、保持及清理。Artifact `12659759018`。当次输入无漂移、无新增 Python 原生崩溃，旧崩溃仍开放。
- **Native。** `cabfbe79c3d09c8db9211abbda8c848a0beb011f` 的[Job 121497755392](https://github.com/pampa0629/addp/actions/runs/40300756435/job/121497755392) 全量通过 7298 项。

### DEM 剖面曲率独立 Hosted 验收

`raster-profile-curvature-persistence` 的 `make test-raster-profile-curvature-online-runner` 由 `make test-raster-online-runner` 聚合。[共同边界](#平均剖面与切向曲率共同验收边界)

12 链含三组高程单位、填洼／重分类、平地、非平地零梯度、全无效、无完整邻域、小图和默认／显式 mean。用独立九点拟合及第一／第二基本形式方向商核 profile，平地精确 0、其他零梯度 NaN。mean 用基本形式迹，默认／显式逐字节一致。13 类／26 次双语拒绝。

| 结论 | 最小证据与边界 |
| --- | --- |
| 首轮失败 | `06f9caf5637580d72e5ef571a8a14fd91d31cd46`，[Run40265540763／Job121387037149](https://github.com/pampa0629/addp/actions/runs/40265540763/job/121387037149) 在 600 秒超时，无最终报告。请求数不足以认定链数，清理已通过。 |
| 等待修正后仍失败 | `909be4e7b1e1269c916bcf431c458f0e1db1dd17`，[Run40272625047／Job121408540481](https://github.com/pampa0629/addp/actions/runs/40272625047/job/121408540481) 完成 12 条链，负例第 23 次开始后超时；剩余 4 次负例及源最终核验未完成。 |
| 修复与 Native | 移除同次 oracle 重复计算，保独立期望、12／26 和 600 秒。`d8ddc96dc03d862c66de5ee3ca32b1d79f6b07e4` 的[Linux Job121492608736](https://github.com/pampa0629/addp/actions/runs/40299191579/job/121492608736)全量 7266 项通过，后续整树／Platform 另验。 |
| 正式 Hosted | `7157fb44f4b09bb08e097469ecf5360e03c5c0af`，[Run 40305988194／Job 121515098139](https://github.com/pampa0629/addp/actions/runs/40305988194/job/121515098139) 在 600 秒内通过 12／26 及共同核验，含冻结语言、保持及清理。Artifact `12643687867`。 |

并行镶嵌 double-free 根因未定，旧本地 Parquet 失败与两轮超时均独立保留。

### DEM 切向曲率独立 Hosted 验收

`raster-tangential-curvature-persistence`，`make test-raster-tangential-curvature-online-runner`。夹具、Native recipe、变更选择和 CI 已登记。[三方法共同边界](#平均剖面与切向曲率共同验收边界)

13 链沿[剖面场景矩阵](#dem-剖面曲率独立-hosted-验收)，单位核三组高程／水平组合，另纳显式 profile。单列横向凹凸、陡坡和非零切向曲率判据。13 类／26 次双语拒绝。

独立九点最小二乘和基本形式方向商核切向，解析样本须区分平面曲率。平地精确 0、其他零梯度 NaN，默认／显式 mean 同字节，profile 用独立 oracle。三份实存结果仅在共同有效非零梯度处核 `profile+tangential=2×mean`。物理及交叉核验均有污染反例，等候、阶段与回读沿共同边界。

- **首败。** `2f704eb174ba00a9f8e54318f22c5264f37c487a`，[Run 40267387076／Job 121392642425](https://github.com/pampa0629/addp/actions/runs/40267387076/job/121392642425) 在 600 秒超时且无最终报告，清理通过，提交／查询数不足以认定链数。
- **Hosted 复验。** `909be4e7b1e1269c916bcf431c458f0e1db1dd17`，[Run 40272637832／Job 121408579032](https://github.com/pampa0629/addp/actions/runs/40272637832/job/121408579032) 通过 13／26、物理／血缘、228530 个共同有效像元、默认 mean 和清零。Artifact `12630112467`。已核 Job 元数据及场景日志，完整 Job 日志未补取。
- **Native。** `6cdc38dff129492a83f3200b2b27ffc908e8e6ca`，[Job 121379953801](https://github.com/pampa0629/addp/actions/runs/40263251151/job/121379953801) 全量 6918 项通过，后续夹具、Hosted 整树、Platform 和平面曲率另验。旧 double-free 见[后续专题](../../../plan/栅格算子体系后续专题.md)。

### DEM 平面曲率独立 Hosted 验收

`raster-plan-curvature-persistence`，`make test-raster-plan-curvature-online-runner`、`make test-geopython-workflow` 及输入选择／手工 workflow。[DEM 四专项边界](Manager与空间成果.md#dem-专项共同验收边界)

15 链含三组单位、填洼／重分类、平地／非平地驻点／全无效／无完整邻域／小图、实存 `8z+64`、默认／显式 mean／profile／tangential。核凹凸、鞍面、倾斜、圆等高线、可表示极小梯度及部分透明。13 类／26 次拒绝沿剖面领域条件，双语命中 curvature。

独立九点等权自由常数拟合、等高线单位切向的水平法向加速度。核圆形 `-1/r`、正高程缩放／平移不变、平地 0、其余精确零梯度为 NoData，无阈值。Float64／NaN／每米，`RTOL=1e-10`、`ATOL=1e-11`。默认／显式 mean 同字节，共同有效非零梯度处核 `profile+tangential=2×mean` 与 `tangential=plan*g/sqrt(1+g²)`。独立预期禁用产品卷积或切向结果，物理／语义均有污染反例。

`79ebc6ff93f2301db51a34e64f54e7ac0976014b` 的[Linux Job 121440770332](https://github.com/pampa0629/addp/actions/runs/40283174360/job/121440770332)全量 7253 过。[同源 Hosted 40283794715／121442687622](https://github.com/pampa0629/addp/actions/runs/40283794715/job/121442687622) 在 600 秒内通过 15／26、228529 个共同有效像元及清理，Artifact `12635131765`。父 Platform 的 crypto 冲突、旧剖面超时和 double-free 分记。

## TPI／TRI

### DEM 地形位置指数（TPI）独立 Hosted 验收

`raster-tpi-persistence`。[DEM 四专项边界](Manager与空间成果.md#dem-专项共同验收边界)

**TPI／TRI／粗糙度共用回读。** 各 13 COG、13 类／26 次双语拒绝，TPI 缓存复验、TRI、粗糙度各 39 调用／429 全检。逐终态按各节重读 519×515 网格／CRS、Float64／NaN／metre、全像元／mask、三级 nearest 和布局。按各节核原件、清单及三方大小，拒额外项、软链、改动或静默修复。源／旧成果保持，准备与清理计入 600 秒。只读证据限当轮，精度／重点原件按各专项，极限归 Native。

**TPI 矩阵。** 混合凸凹、平地／倾斜／对称鞍面三合法零、三组单位、填洼／重分类、Int64／UInt64 普通大基值原生高差、全无效／无完整九点。核跨块多波段、NoData／mask／透明／部分透明及非有限值。负例核波段、alpha、复数、非法／冲突／未知波段单位、scale／offset、经纬度／旋转／南向／缺 CRS／定位，命中 tpi 与冻结语言。独立高精度 Decimal 八邻均值和解析平面／鞍面核精确零及正负。原件 `tpi-cogs/`、大小／SHA `tpi-cogs-manifest.json`，退出复核。[受控血缘](#填挖方与tpi受控血缘取证修复) · [期望缓存](#tpi验收计时与本轮独立期望值缓存)

- **Hosted。** `a26d758daab9149e6fdda628aa202957d9245906`，[Hosted 40635880285／122642624444](https://github.com/pampa0629/addp/actions/runs/40635880285/job/122642624444) 通过 13／26、535785ms＜600000ms。七服务同源干净，Tenant2／User33／12 权限，入口 `sh container_entrypoint.sh`。13 精确扫描／13 实际源关系、Monitor、`input.source`、唯一 `output.save`、create／raster_save／derive、公开隐藏 operations、源和旧成果保持、清理均核。
- **原件。** Artifact `12794317336` 的 13 原 COG 经独立 Decimal 重读全幅，含大基值、全无效／无邻域。原件、清单、三方大小与血缘一致。Homebrew PROJ_DATA／PROJ_LIB 限审计进程。
- **旧失败。** `63d6299ea` 的 Run 40538763760 首条 execution 血缘失败，13／26 和归档未完，缺完整 actual 差异，后续证据单列。

#### 填挖方与TPI受控血缘取证修复

仅填挖方／TPI 手工 Hosted。内部取证核 source-port／create／derive 的持久事实，公开 Develop／Monitor 隐藏 operations，普通 User 原 12 权限核 Meta 真实关系。

私有 `addp_online` 回执固定容器 ID／启动时间／suite／Run。读前核未重启、Tenant／真实 User／execution／完整同一 DAG。限有界只读事务，禁任意 SQL、写入、造事实或 collect。凭据不进 User 请求，归档限闭合字段、大小／hash，留拒绝前内外差异和错误类型／指纹。原预算、矩阵、NULL、权限与共用核验保持。

`make test-raster-cut-fill-online-runner`、`make test-raster-tpi-online-runner`、`make test-python-ci-registration`、`make test-geopython-workflow` 核泄露、缺内部证据／错端口、错身份／DAG、容器替换、取证或归档篡改的拒绝。

`1a0b3bb27d7ada93404fff7b76fd677d83800122` 的[Linux Job122636163645](https://github.com/pampa0629/addp/actions/runs/40633847309/job/122636163645) 全量 7858 过。后续 a26 两次 Hosted 的非 Markdown 输入相同，证据见[填挖方](Manager与空间成果.md#双dem填挖方统计独立-hosted-验收)／[TPI](#dem-地形位置指数tpi独立-hosted-验收)。整树 SHA、HEAD、其他 Job 及旧 double-free 根因各自认定。

#### TPI验收计时与本轮独立期望值缓存

仅缓存本轮独立 Decimal 期望，绑 Run／夹具／源 hash，逐次核私有锚点和数组 hash。缺失、篡改、跨轮复用、清理失败均失败。首次算与清理计入 600 秒，禁缓存成果、并发业务或改轮询、资源、权限与产品。矩阵和全检沿共用回读。

- **Hosted。** `189f5f8ce3219ba6257d055f975f9bd2154c0b1d` 的[Run 40645432302／Job 122673041241](https://github.com/pampa0629/addp/actions/runs/40645432302/job/122673041241)过 39／429，13 原 COG 离线核验且字节同 a26。259655ms 含准备 8432ms（期望 7703ms）及清理 325ms，嵌套耗时只计一次。比 535785ms 少 276.13 秒（约 51.5%），仅为两次固定运行。
- **Native。** `2b7df04aa5fdd097f4a2fe1c11062f69c0c6cae3`，[Linux 40644787773／122670954049](https://github.com/pampa0629/addp/actions/runs/40644787773/job/122670954049) 全量通过 7887 项／24 warnings／2119.73 秒。ZIP／digest／CRC、日志／步骤、原件、回执和清理只读核对，未重跑。

### DEM 地形崎岖度（TRI）独立 Hosted 验收

`raster-tri-persistence`。[DEM 四专项边界](Manager与空间成果.md#dem-专项共同验收边界)

与 TPI 共用凸凹／平地／倾斜／鞍面、三组单位、填洼／重分类及全无效／无完整九点。另核 Int64／UInt64 大基值微差、第二波段跨块、NoData／mask／alpha／非有限、零及非负。独立 2500 位 Decimal 核 Riley 平方和开方，拒一 ULP。按共用回读核内外血缘／Meta／Monitor，只读限本轮容器／User／Tenant／execution。期望绑 Run／夹具／源 hash，禁缓存成果。

- **Hosted。** `db2638ac9d7dc2f11a1fc949d0be77b0a0f238de` 的[Run 40652107491／Job 122694375654](https://github.com/pampa0629/addp/actions/runs/40652107491/job/122694375654) 368511ms 通过。只读核 4208788 字节 ZIP 的 digest／CRC、13 原 COG／清单、回执、13 精确扫描、Monitor、矩阵及清理。固定 Decimal 独立核全幅。
- **Native。** `872375a48da8150a86936f8c6ae67d293b007a62`，[Linux 40650267385／122688461218](https://github.com/pampa0629/addp/actions/runs/40650267385/job/122688461218) 全量 8134 过／39 warnings／1967.59 秒。本地 231 项、Runner 和登记限准备。额外类型／单位、极限、UI、容量、稳定性及后续源码另验。

## 粗糙度

### DEM 地形粗糙度独立 Hosted 验收

`raster-roughness-persistence`，`make test-raster-roughness-online-runner`。[独立专项边界](Manager与空间成果.md#本组独立专项的核验与证据边界)

覆盖中心极大／极小、正负值、平地／斜面／鞍面、三单位、填洼／重分类、Int64／UInt64 大基值微差、全无效／无完整九点。独立 2500 位 Decimal 核含中心的九点 max−min，禁半差或去趋势。沿 TPI／TRI／粗糙度共用回读。

`60da3691404ee74d3b6789d2948f575be1edef9c` 的[Hosted 40700360070／122858214770](https://github.com/pampa0629/addp/actions/runs/40700360070/job/122858214770) 215112ms 通过矩阵、13 扫描、内外血缘及清理。13 原 COG 用固定 Decimal 独立核全幅／mask／概览。ae5 准备全量的范围外矢量断言失败仍保留。
