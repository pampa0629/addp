# ADDP Online 场景：邻域统计与 IDW

[返回测试与验收总入口](../../addp测试与验收规范.md) · [返回空间成果场景](Manager与空间成果.md)

各专项按各自窗口、权重、精度、权限与预算验收。[T4 Online 通用准入](../T4-Online验收规范.md)

| 阅读主题 | 正文入口 |
| --- | --- |
| 共同规则与加权 | [邻域与 IDW 专项共同要求](#邻域与-idw-专项共同要求) · [邻域参数与专项范围](#邻域参数与专项范围) · [三种邻域加权方法的共同复核](#三种邻域加权方法的共同复核) · [邻域加权求和独立 Hosted 验收](#邻域加权求和独立-hosted-验收) · [邻域加权总体标准差独立 Hosted 验收](#邻域加权总体标准差独立-hosted-验收) · [邻域加权均值独立 Hosted 验收](#邻域加权均值独立-hosted-验收) |
| 方窗与百分位 | [raster-focal-statistics-persistence](#raster-focal-statistics-persistence) · [raster-focal-percentile-persistence](#raster-focal-percentile-persistence) · [邻域多百分位独立保存验收](#邻域多百分位独立保存验收) · [raster-focal-variety-persistence](#raster-focal-variety-persistence) · [7×7 像元方窗独立 Hosted 验收](#77-像元方窗独立-hosted-验收) |
| 米制圆窗 | [米制圆形邻域统计独立验收](#米制圆形邻域统计独立验收) · [正交旋转网格米制圆形邻域统计独立验收](#正交旋转网格米制圆形邻域统计独立验收) · [米制加权圆窗独立 Hosted 验收](#米制加权圆窗独立-hosted-验收) |
| IDW插值 | [点数据IDW插值独立 Hosted 验收](#点数据idw插值独立-hosted-验收) · [IDW最少支撑点数独立 Hosted 验收](#idw最少支撑点数独立-hosted-验收) · [IDW距离幂次独立 Hosted 验收](#idw距离幂次独立-hosted-验收) · [IDW最近N个支撑点独立 Hosted 验收](#idw最近n个支撑点独立-hosted-验收) |

## 邻域与 IDW 专项共同要求

仅适用于明确引用的专项。[五项公共前提](Manager与空间成果.md#独立持久化专项公共前提)与[水文／分区要求](Manager与空间成果.md#水文与分区统计专项共同要求)各守原范围。[邻域契约](../../workflow/栅格算子契约.md#栅格计算契约) · [IDW 契约](../../workflow/栅格算子契约.md#点数据idw插值)

| 共同步骤 | 验收要求 |
| --- | --- |
| 准入与预算 | 沿[部署基线](Manager与空间成果.md#独立持久化专项公共前提)手工隔离 Hosted／NFS、同源默认 Runtime、普通 User 原 12 权限。按各节在 600 秒内计源准备、首次期望、执行／查询、物理全检、归档和业务缓存清理，部署／外层退出另计。4 CPU／2 GiB／无额外 swap 仅限声明专项。[T4 规范](../T4-Online验收规范.md) |
| 回读与血缘 | 沿[成果与血缘共用核验](Manager与空间成果.md#实际成果与血缘核对)。逐轮核源及全部已有成果的像元／波段／mask、Float64／NaN、六仿射／CRS 或缺定位、COG 布局及实际 nearest 概览，小图按实际。产品声明、物理和 Meta 大小均为同一正整数。 |
| 拒绝与保真 | 核当次 focal／interpolate 节点、准确原因和冻结语言，反向语言查询保诊断；前置失败单列。核零发布／新增扫描／派生血缘，以及源、旧成果与 Meta 不变。仅缓存获准的独立冻结期望，绑本轮 root／run、源 hash、夹具源码，首算计时；原件、清单按各节保存，禁覆盖或修复。 |
| 退出与分层 | 沿[共用退出](Manager与空间成果.md#成果与退出的共用核验)核工作区／缓存、NFS、Runtime／镜像／registry、部署和 Infra，含部分启动与中断。首败与清理分存，清理失败判整套失败。Runner 归 `make test-raster-online-runner`，GDAL／篡改反例归 `make test-geopython-workflow`，登记用 `make test-python-ci-registration`。[CI 规范](../CI与交付规范.md) 本地、Linux 全量、Hosted、页面和容量分别取证。 |

**隔离首扫与撤权。** 多百分位及米制圆窗中声明该身份的轮次，准备者仅首扫指定 NFS 源，并对指定源及确认属当次执行、扫描的成果签限时 `metadata_read`。执行者保持 12 权限。授权准备和逐笔撤销、核不可见按各节计时；报告按轮留实际数量与结果。原始类型、非标准 JSON、极限／混合类型和故障注入按各节归 Native。

邻域单百分位、分类种类数及三种加权方窗由隔离准备者只扫描指定 NFS 源，对普通 User 签发指定源及本次 COG 成果的限时元数据读授权。保留每套完整像元／掩膜、原始 COG、对照、双语拒绝及当前执行血缘；各在原 600 秒内预留 45 秒逐笔撤权、核不可见并清理参考缓存。

固定 `50aaac142` 的 [Execution Runner](https://github.com/pampa0629/addp/actions/runs/46220758003/job/141214671496) 实际运行了种类数、加权均值、加权总体标准差及加权求和的隔离准备门禁，各有 21、21、21、22 项 Python 检查及对应的 Go 身份回归通过。同版[平台一致性](https://github.com/pampa0629/addp/actions/runs/46220758003/job/141214671067)通过；[Linux GDAL 全量](https://github.com/pampa0629/addp/actions/runs/46220758003/job/141214671423) 22,120 项通过，NetCDF 专项 109 项通过。

同版四套普通用户 Hosted 首跑均失败于 `unlocated-row.cog.tif` 的 Meta 检查。无定位成果允许省略空的 `capabilities` 分区，夹具已在 `4aa64e2e6` 修正，仍拒绝非法类型及伪造空间定位。按失败归档逐件复核如下。

| 固定首跑 | 完整保存链 | 已核原 COG 与当次血缘 | 已撤权且复核不可见 |
| --- | ---: | ---: | ---: |
| [种类数](https://github.com/pampa0629/addp/actions/runs/46910208415/job/143563298277) | 6／16 | 7 | 17 |
| [加权均值](https://github.com/pampa0629/addp/actions/runs/46910266248/job/143563485735) | 12／16 | 13 | 23 |
| [加权总体标准差](https://github.com/pampa0629/addp/actions/runs/46910304778/job/143563635492) | 12／16 | 13 | 23 |
| [加权求和](https://github.com/pampa0629/addp/actions/runs/46910345267/job/143563770671) | 12／16 | 13 | 23 |

46 份原 COG 的全部 5,979,786 个基础像元、掩膜、概览、仿射、CRS 及大小和 SHA-256 已核。三种加权方法的 3×3、5×5 全 1 权重与同次普通方法的实际 COG 逐像元相同。每套最后一件成果已归档，保存链尚未核完；四套双语拒绝均未开始，清理零残留。

### 邻域参数与专项范围

DAG 仅用非空严格递增的 `percentiles`，单项传 `[p]`，旧 `percentile` 已删除。单项、圆窗和 variety 对照同步列表及诊断，矩阵、回读、原件与 600 秒保持；旧结果限固定版。[邻域多百分位](#邻域多百分位独立保存验收)

方窗 3／5／7，米制圆窗候选最多 7×7，权重维度按契约。十二方法、跨双轴块、全 1 与 P50／中位数按各节取证。[7×7 专项](#77-像元方窗独立-hosted-验收)

拒绝按入口、节点分别计数。Develop 入口归档双语 HTTP 400 原响应，核精确路径、零新增执行；节点核当次执行与冻结诊断。两阶段均按[共同判据](#邻域与-idw-专项共同要求)核零副作用和已有成果回读。

**3×3 中位数实页。** 2026-11-27，`outdoor-develop` 任务 42 以 NFS 项 49532 第 1 波段、`median`／3×3／`cog` 新建 49568。执行 `5dd4a703-e5a1-46d4-8a20-8d9dad3d9840`、子扫描 `acd889d6-b9a1-4e53-aff7-9a4ee1977773` 成功。独立 GDAL 核 393,471 基础像元、98,050 最近邻概览像元及掩膜、六仿射、CRS、Float64／NaN、512×512 块、COG 布局及源摘要。三方 930,225 字节，物理／Meta SHA-256 同为 `6967f52a8d4c9a3dd0e378d3ab0147da7949618530b5164c30005f13212f67f3`，Manager 唯一派生关联当次执行。默认 `geotiff` 的 256×256 块成果 49567 及执行 `cd2477f8-c41e-4313-9f64-8c72fed9d7ac` 保留，显式 COG 另命名。限本机普通 User 单例，Runtime 源码未固定，Hosted 另验。

### 三种邻域加权方法的共同复核

三种方法各 16 COG（14 加权＋2 原方法对照）、28 类双语 56 拒绝、136＋896＝1032 全检／73 物理轮（含空基线）。全 1 须逐像元及 mask 等于对应原方法；独立 Decimal oracle，末次 Float64 舍入后精确比较，禁产品算法、抽样和额外容差。核缺定位、清源编码，留 10 源、16 COG、16 冻结期望及大小／SHA-256。[共用核验与退出](#邻域与-idw-专项共同要求)

**三套固定 Hosted 复验通过。** 业务与编排均为 `4aa64e2e62ee8096ccbdd59772551e4c2a2037c5`，各 attempt 1，600 秒预算。每套以普通用户原 12 权限完成 16 条 COG 保存链、56 次双语准确拒绝（入口 16、节点 40）、1,032 次成果全检及 73 次物理调用。逐套独立重开 10 份源 TIFF、16 份原 COG，核 1,510,788 个基础像元及掩膜、网格、概览、三方大小以及 3×3／5×5 两组全 1 权重实际结果。每套的 16 次精确扫描、当次执行血缘、26 笔逐笔撤权及到期前不可见已核，缓存和基础设施零残留。

| 方法 | 业务用时 | 固定作业与原件 | 原始 ZIP SHA-256 |
| --- | ---: | --- | --- |
| 加权均值 | 305.026 秒 | [Job](https://github.com/pampa0629/addp/actions/runs/47308287068/job/144956815655) · [ZIP](https://github.com/pampa0629/addp/actions/runs/47308287068/artifacts/15829651922) | `569a56a2a994e56ab63fa3502b534c3f3af35bfd101c2bedf2b8f0a4a09752d2` |
| 加权总体标准差 | 318.094 秒 | [Job](https://github.com/pampa0629/addp/actions/runs/47309895834/job/144962281572) · [ZIP](https://github.com/pampa0629/addp/actions/runs/47309895834/artifacts/15830341474) | `c154f7ffdf3f8fe85c9250c10c098f9cfb7fafa4fb7f4f67b19d7019e2e9e4fa` |
| 加权求和 | 320.261 秒 | [Job](https://github.com/pampa0629/addp/actions/runs/47310541739/job/144964474583) · [ZIP](https://github.com/pampa0629/addp/actions/runs/47310541739/artifacts/15830136979) | `7d802da8f80edd7f845f99e79b00757e410cce93e868416e470f2b1055fa0132` |

固定 `50132db0b` 的本地 Native 保存矩阵覆盖三种加权方法和种类数，核 8,542,158 个像元及 126 层概览。权重放大 8 倍时，均值和总体标准差相同，求和放大 8 倍。种类数最大值为 9 和 25，全零分类有效窗口计为 1。旧标准差对照最大绝对差为 `4.55e-13`，符合原误差规则。本地原件 ZIP SHA-256 为 `130545d7195364cd0e7492423837da3e952367509a86ef448cb09781fed8d2a9`。

#### 三种加权方法的矩阵与拒绝条件

每套覆盖 3／5 窗非对称（2）、全 1／原方法（4）、同比例非均匀（2），另核中心零权重／无正支撑、全无效、重分类、旋转、缺定位单行、Int64／UInt64 NoData 邻接及第二波段 raw scale-offset／mask／alpha，均值另核部分透明。非对称、同比例、重分类用 519×515 跨块，其余核实际概览。权重矩阵不翻转，无效中心不填，有效正权重支撑为空则 NaN。先判原生 NoData 再转 Float64，64 位精度另验。

| 28 类拒绝 | 覆盖 |
| --- | --- |
| 权重 18 类 | 缺失／null／数值标量／布尔／字符串／对象／空列表／一维／行或列数错／不规则行／全零／负元素／布尔／字符串／null／对象／列表元素。 |
| 不适用 3 类 | 对应 sum／stddev／mean 带 weights、variety 带 null weights、加权方法带 percentiles。 |
| 其他 7 类 | 未知方法、非法／布尔窗口、波段 0／越界／alpha、复数数据。 |

每套双语入口 16、节点 40。非标准 JSON、混合复数 alpha 与数值极限限 Native。

### 邻域加权求和独立 Hosted 验收

`raster-focal-weighted-sum-persistence`，`make test-raster-focal-weighted-sum-online-runner`。[共用矩阵与全检](#三种邻域加权方法的共同复核) 解析 0／4、−4／4、2／2 得 4／0／4；权重放大 8 倍总量同比。逐位置 2000 位 Decimal 乘积累加，禁产品整数编码／归约及除权重和。常量按正权重质量，单样本保加权值，合法零／负值保留。溢出 NaN 限 Native，旧 Runner 清理超时见均值专项。

### 邻域加权总体标准差独立 Hosted 验收

`raster-focal-weighted-stddev-persistence`，`make test-raster-focal-weighted-stddev-online-runner`。[完整复核](#三种邻域加权方法的共同复核)

解析 0／4、−4／4、2／2 得 2／4／0。逐位置 3000 位 Decimal 用中心偏差算总体方差后开方，禁产品一二阶矩及平方根。同比例权重不变，σ 非负，常量／单样本为零。任意 64 位整数差值另验，TRI 未重跑。

### 邻域加权均值独立 Hosted 验收

`raster-focal-weighted-mean-persistence`，`make test-raster-focal-weighted-mean-online-runner`。[共用矩阵与全检](#三种邻域加权方法的共同复核) 逐位置 2000 位 Decimal；同比例放大权重应逐像元／mask 相等，保合法零负。原九方法及极限归 Native。本地 Runner 19 项过（含清理失败反例），旧 60 秒清理超时未复现，Hosted 首跑见上表。

## raster-focal-statistics-persistence

业务入口 `make test-online ONLINE_SUITE=raster-focal-statistics-persistence`，Runner 为 `make test-raster-focal-statistics-online-runner`。[邻域共同要求](#邻域与-idw-专项共同要求) · [原五项公共前提](Manager与空间成果.md#独立持久化专项公共前提) · [验证入口](Manager与空间成果.md#独立持久化专项验证入口)

### 邻域输入与六条成功链

EPSG:4326 的 519×515 旋转多波段 TIFF，显式选 raw 数值波段。覆盖零负、NoData／mask、NaN／±Inf、透明／部分透明 alpha、跨块无效值及超窗口孔洞。六 COG 为 3×3 sum／min、5×5 mean／max／stddev、重分类后 3×3 stddev。

### 非法波段与窗口失败

非法波段、非法窗口各一条，目标／扫描和旧成果按共用失败判据。

### 独立NumPy核验

独立 NumPy 全窗口核 raw 像元／mask，scale／offset 单核。无效中心及孔洞保 NoData，边缘不补零。

手扫仅精确源，六份成果各核旋转网格、自动扫描和当前输入 active derive。

### 邻域固定证据与未覆盖范围

`fe0d7cc8e` 的[Hosted Run39228689716／Job117981136802](https://github.com/pampa0629/addp/actions/runs/39228689716/job/117981136802)通过六 COG、三方大小、精确扫描／血缘、源及旧成果保真和清理。同源 Linux 全量 1251 项和 Platform 通过，当前 HEAD 另验。

Manager 绘制、NFS 客户端写、HTTP Range、业务 DELETE、覆盖冲突、全窗口跨模块组合和容量未覆盖。

## raster-focal-percentile-persistence

`make test-raster-focal-percentile-online-runner` 核准备、suite、手工 workflow、只读 observer 与路径登记，`make test-geopython-workflow` 核 GDAL 及篡改拒绝。[邻域共同要求](#邻域与-idw-专项共同要求)

### 百分位16条成功链

16 条链含 3×3 P0／min、5×5 P100／max（4 条），3／5 窗 P50／median（4 条），P25／75／33.3 及重分类后 P90（4 条），Int64／UInt64 NoData 邻接、缺定位及全无效（4 条）。

519×515 主源取第二波段，核双轴跨块、小数／零／负值／重复、奇偶及单有效邻居、NoData／mask／alpha／非有限值、raw scale-offset 和旋转。缺定位保持无 CRS／仿射。

### 18类输入与36次准确失败

18 类中英 36 次（入口 16、节点 20）。百分位缺失及元素 null／布尔／字符串／嵌套数组／下／上越界（7）；他法带列表或未知方法（2）；非法窗口值／布尔／字符串（3）；波段越界／0／布尔／字符串／alpha（5）；复数（1）。

混合复数 alpha 仅 Native GDAL 验，拒以全复数 TIFF 的前置数据波段失败代替。非标准 JSON 中的 NaN／Infinity 和极大、次正规、极小百分位权重亦归 Native。

### Fraction独立期望与精度

独立标量枚举、Fraction 线性插值全检。禁产品排序、插值及 NumPy quantile。端点／P50 与控制链精确相等；其余 Float64 `rtol=4e-15`、`atol=0`，mask 与合法零严格相等。

冻结期望依共同要求，另绑已核参数。

### 712次全检与原件保真

136＋576＝712 全检／52 物理调用，核实际三层 nearest 概览。留 16 原 COG、大小／SHA、首败与退出；Hosted 限固定证据。

**固定 Hosted 复验通过。** 业务与编排 `4aa64e2e62ee8096ccbdd59772551e4c2a2037c5`，attempt 1，业务 233.017 秒，门禁 233.052／600 秒。普通用户原 12 项权限完成 16 条 COG 保存链、36 次双语准确拒绝（入口 16、节点 20）、712 次成果全检和 52 次物理调用。独立复读 16 原 COG，核全部 4,276,560 个基础像元、1,394,736 个概览像元及掩膜、完整仿射、CRS、三方大小与四组实存对照。16 次精确扫描、当次执行输入血缘及 22 笔逐笔撤权已核，缓存及基础设施零残留。[固定 Job](https://github.com/pampa0629/addp/actions/runs/47306199589/job/144949735481) · [原始 ZIP](https://github.com/pampa0629/addp/actions/runs/47306199589/artifacts/15828781068)，SHA-256 `0a499540f4cfdb1d7a105b7bc8df8264b86ac9ba785cea54b2eca7ef8f6c8c3c`。

固定 `2ea1cb340` 的本地 Native 已生成并归档 16 份 COG。按实际源第二波段、mask 和 alpha 独立重算 4,276,560 个基础像元，四组实物对照 P0／min、P100／max、3×3 和 5×5 的 P50／median 均精确一致。原件 ZIP SHA-256 为 `a78007b0269e23d7c4fc0d9acf2deb7a27e0c296b497df4032990beea8a422e3`。

固定 `14b74ede0` 的普通用户 Hosted 首跑失败，业务耗时 95.989 秒。前 14 条保存链完成。第 15 件无定位成果 `unlocated.cog.tif` 已写入并自动扫描，Meta 校验报 `capabilities must be an object`。第 16 条全无效链及 36 次双语拒绝均未执行，712 次成果全检尚未完成。[原作业](https://github.com/pampa0629/addp/actions/runs/46925720109/job/143619850019)

归档中 15 份 COG 的原字节大小与 SHA-256 均符合清单。独立复核 4,009,275 个基础像元、1,307,565 个概览像元及对应掩膜、六项仿射与 CRS，四组实物对照均精确相等。15 件的内部血缘与公开投影均对应当次执行、实际输入和保存目标。普通账号保有 12 项权限，6 个源和 15 个成果的 21 笔临时授权均已撤销并复核不可见，清理零残留。[原始 ZIP](https://github.com/pampa0629/addp/actions/runs/46925720109/artifacts/15634968984) 的 SHA-256 为 `4ab85abeb8c2b79927f4c55aae2384515319aff7523c0c75496274784336f519`。

修复提交 `4aa64e2e6` 允许无定位成果省略空的 `capabilities`，仍拒绝显式非法类型或虚构空间定位。自然 CI 的登记 160 项及十套受影响的准备测试均通过，包括邻域单百分位 33 项、像元数阈值筛除 31 项及对应的 Go 身份检查。共享作业触及 10 分钟上限，终态为取消。[固定 CI 原日志](https://github.com/pampa0629/addp/actions/runs/46927806143/job/143627536943) 同提交的 [Linux GeoPython 作业](https://github.com/pampa0629/addp/actions/runs/46927806143/job/143627537079)完成无筛选全量测试，22,162 项通过、141 条警告，耗时 1,594.87 秒。独立 NetCDF 专项 109 项通过、8 条警告，耗时 28.40 秒。

## 邻域多百分位独立保存验收

沿[共同准入](Manager与空间成果.md#独立持久化专项公共前提)和隔离首扫规则。600 秒从生成样例前起，含身份／引擎准备，末尾留 45 秒逐笔撤权并核不可见。

| 固定 Hosted | 首败、实际覆盖与退出 |
| --- | --- |
| `49b96485e` | 身份与 NFS 登记通过，止于血缘观察器准备，`raster-` 前缀期望不一致。0 链／0 拒绝／0 全检，无 COG、业务血缘或 Grant 回执；外层零残留。`8cf59ff20` 本地以首跑完整 Run ID 生成 `0600` 所有者回执，仍拒截短 ID 和错误尝试序号。[固定 Job](https://github.com/pampa0629/addp/actions/runs/46087185770/job/140799404676) · [原始 ZIP](https://github.com/pampa0629/addp/actions/runs/46087185770/artifacts/15240835815)，SHA-256 `94efec0c7693f5a5a8dcfc8276b28b38a794499d06d5ca1325566dffc5e12c87`。 |
| `8cf59ff20` | 第 13 条无定位 Int64 成果止于 `capabilities must be an object`，夹具误要求 Meta 可省分区。12 链完成、拒绝未执行，181.500／600 秒。离线核 13 份原 COG、108,063 个波段像元及 mask、13 份当次血缘，12 项三方大小齐备。22 笔撤权核不可见，外层零残留。[复验 Job](https://github.com/pampa0629/addp/actions/runs/46139186979/job/140961133803) · [原始 ZIP](https://github.com/pampa0629/addp/actions/runs/46139186979/artifacts/15260908893)，SHA-256 `895249f47d78e40ebccd44d69c26e7c26f47762790afb72407b0533bcf581bd6`。 |

**固定 Hosted 通过。** `e90e97426` 的唯一修复后复验用时 360.731 秒（预算 600 秒）。完成 16 条保存链、56 次双语准确拒绝（Develop 入口 24、focal 节点 32）、1,032 次成果全检与 73 次物理调用。按 Meta 契约验缺定位成果的可省分区，显式非对象和伪造空间事实均拒。离线回读 16 份原 COG 及 9 份源，核 1,713,177 个波段像元及对应掩膜、批量与逐项堆叠、P50 与 median、原字节大小和 SHA-256、三方大小、16 次自动扫描与当前执行血缘。24 份入口响应与 32 条 Develop 原始节点诊断逐次对应。25 笔授权到期前均逐笔撤销并复核不可见，缓存与基础设施清理通过。 [固定 Job](https://github.com/pampa0629/addp/actions/runs/46209926671/job/141181125555) · [官方 ZIP](https://github.com/pampa0629/addp/actions/runs/46209926671/artifacts/15290380012)，SHA-256 `f7acf229d3034149fa30cf0857523534a65f49e39ae9395f0cac48c566ad5ec2`。

下表各列按作业认定。所列 Linux 标准全量均 22,120 项通过、141 警告、NetCDF 另过 109。列出多百分位计数的三轮 Runner 均通过 160 项登记、42 项共享准备及隔离身份 Go 验证。

| 源码 | Runner 与平台 | Linux 全量 |
| --- | --- | --- |
| `93ebd9ad1` | [Execution Runner](https://github.com/pampa0629/addp/actions/runs/46037538744/job/140636644248) 多百分位 18 项 | — |
| `e712ad3c6` | [平台预检及一致性通过](https://github.com/pampa0629/addp/actions/runs/46035947142/job/140631267165) · [低运行时长 Runner 失败](https://github.com/pampa0629/addp/actions/runs/46035947142/job/140631267210) | [通过](https://github.com/pampa0629/addp/actions/runs/46035947142/job/140631267133) |
| `49b96485e` | [Platform](https://github.com/pampa0629/addp/actions/runs/46087074985/job/140799036594)、[Execution Runner](https://github.com/pampa0629/addp/actions/runs/46087074985/job/140799036873)、[System Go](https://github.com/pampa0629/addp/actions/runs/46087074985/job/140799036913) 均执行并通过 | [通过](https://github.com/pampa0629/addp/actions/runs/46087074985/job/140799037009) |
| `8cf59ff20` | [Execution Runner](https://github.com/pampa0629/addp/actions/runs/46089692500/job/140807440435) 多百分位准备与封装 21 项；[平台预检及一致性通过](https://github.com/pampa0629/addp/actions/runs/46089692500/job/140807440437) | [通过](https://github.com/pampa0629/addp/actions/runs/46089692500/job/140807440774) |
| `e90e97426` | [Execution Runner](https://github.com/pampa0629/addp/actions/runs/46141442086/job/140968046168) 多百分位准备与封装 22 项；[平台](https://github.com/pampa0629/addp/actions/runs/46141442086/job/140968046399)预检过、一致性因 GaussDB 测试替身拒 `namespace_term` 失败，该项输入未受本修复影响 | [Ubuntu 24.04／GDAL 3.8.4](https://github.com/pampa0629/addp/actions/runs/46141442086/job/140968046340) 通过，失败／跳过／筛除均为零 |

手工 `raster-focal-percentiles-persistence`，`make test-raster-focal-percentiles-online-runner`，4 CPU／2 GiB／无额外 swap。[共同要求](#邻域与-idw-专项共同要求)

16 条链含 3／5 方窗批量、逐项堆叠及各自 median、米制圆窗批量／堆叠／median、国际与美制测量英尺、重分类、缺定位 Int64／UInt64 NoData 邻接、跨双轴与全无效。列表固定 `[0,25,33.3,50,75,100]`，逐项堆叠保空描述，批量核波段 percentile 描述与顺序。

28 类参数／顺序／不适用列表／波段／窗口／圆窗，中英 56 次（入口 24、节点 32）。1032 全检／73 物理调用。独立逐像元枚举、Fraction 插值，核批量／单项堆叠与 P50／median。保缺定位，留 16 原 COG、全源、冻结期望、大小／hash、96 份 Develop／Monitor 原终态及 24 份入口原件。

单读单排、旧关键字移除、非有限 JSON／元组／混合复数 alpha 及极限归 Native。运行由 CI 会话协调，UI／容量／吞吐另验。

## raster-focal-variety-persistence

手工 `raster-focal-variety-persistence`，Runner `make test-raster-focal-variety-online-runner`。44 次提交／36 实际执行的查询及首次源／期望准备计入预算。[共同要求](#邻域与-idw-专项共同要求)

### 种类数成功矩阵与有效性

16 链含 3／5 variety、重分类、零分类、Int64／UInt64 安全分类、缺定位 519×1、全无效，以及同源 sum／mean／min／max／stddev／mode／median／P50 对照。

519×515 旋转源取第二波段，核跨块、截边、负类／合法零、孤立中心、NoData／mask／透明及部分 alpha、非有限值。禁用第一波段小数或隐式 scale=0／offset=0.5。零算一类，无效中心留空，P50／median 实存相等。先排 Int64／UInt64 原生 NoData 再转 Float64，安全整数极限、复数 alpha 限 Native。

### 28次准确失败与诊断归属

14 类双语共 28 次（入口 8、节点 20）。分类小数、正／负超安全整数，波段 0／越界／布尔／字符串，alpha、复数分类，窗口非法值／布尔／字符串，非法 method 及不适用 percentiles。

加载、保存或扫描失败另记。

### 独立预期与584次全检

独立标量 set／Counter／math／statistics／Fraction 生成 16 份冻结期望，禁产品统计／排序、NumPy 百分位或以结果倒推。variety 及除 mean／stddev 外的对照精确相等；mean／stddev 用 rtol=1e-12、atol=1e-12。

**固定 Hosted 复验通过。** 业务与编排 `4aa64e2e62ee8096ccbdd59772551e4c2a2037c5`，attempt 1，200.614／600 秒。普通用户原 12 权限完成 16 条 COG 保存链、28 次双语准确拒绝（入口 8、节点 20）、584 次成果全检和 45 次物理调用。独立复读 10 源 TIFF 和 16 原 COG，核 4,009,794 个基础像元及掩膜、概览、三方大小、16 次精确扫描及当次输入血缘。26 笔授权逐笔撤销并复核不可见，缓存和基础设施零残留。[固定 Job](https://github.com/pampa0629/addp/actions/runs/47307999286/job/144955838923) · [原始 ZIP](https://github.com/pampa0629/addp/actions/runs/47307999286/artifacts/15829785877)，SHA-256 `f55cd37936612a29b858e7cdc1aa9eb19d980a59fb91d16df2c0298af387f334`。

136＋448＝584 全检／45 物理轮，含源基线；另核编码、合法零、源全波段及 mask。

仅手扫精确源。内部 raster_save／derive、公开 operations:null、Meta 和 Monitor 各自取证。

### 冻结归档与验收边界

归档 10 源 TIFF、16 原 COG、16 冻结 NPY、大小／SHA-256 和同次只读血缘回执。`make test-geopython-workflow` 核真实 GDAL、失败、像元／概览与缓存、原件、期望篡改。Online、changed gate、手工 workflow、observer 和 CI 沿准备入口。

## 7×7 像元方窗独立 Hosted 验收

**固定 Hosted 通过。** `390b035a` 的复验完成下列方窗矩阵（397.316 秒）。离线重算并回读 18 原 COG 的 1,503,084 基础波段样本和共同物理断言，核三种非对称矩阵可区分翻转、三对全 1 与原方法、P0／P50／P100 与 min／median／max 实存逐格相等。核大小／SHA-256、精确扫描、Develop／Monitor 和内外血缘；23 笔撤权核不可见，清理零残留。[固定 Job](https://github.com/pampa0629/addp/actions/runs/46029980400/job/140611035356) · [原始 ZIP](https://github.com/pampa0629/addp/actions/runs/46029980400/artifacts/15214588721)，SHA-256 `5791e274cb097e539ea85efb2c204d3e869311dd1399116c22ba080b71e64efd`。

`raster-focal-square-seven-persistence`，`make test-raster-focal-square-seven-online-runner`。[邻域共同要求](#邻域与-idw-专项共同要求)

18 COG 覆盖十二种 7×7 方法、三对全 1 对照、同源 3×3／5×5 mean 与 7×7 全无效。369×367 跨双轴 360 块界，核 min／median／max／多百分位跨轴、全波段 mask、权重方向和边缘。

30 类双语 60 次（入口 10、节点 50），1251 全检，按共用规则归档原 COG、源与期望。极限、读块大小、注入限 Native。[普通 User 加权均值单例](../../../plan/栅格算子体系后续专题.md#三后续工作)与 Hosted 分列。

| 固定 Hosted | 首败、覆盖与清理 |
| --- | --- |
| `c5117bb0a` | 合法同路径 NFS 根误判为临时残留，首例前停止，0 保存链／0 拒绝。[首跑 Job](https://github.com/pampa0629/addp/actions/runs/45838196659/job/139972579555) · [原始归档](https://github.com/pampa0629/addp/actions/runs/45838196659/artifacts/15131262706) |
| `27c65e1d8` | 执行 `b58b297c-e9f7-4e56-8135-ccf58110ed3e` 生成 `sum.cog.tif`，离线核像元／mask、仿射／CRS、1,000 字节及内外血缘。Meta 校验因未声明 `TARGETS` 失败，缺 Meta 回执及隐藏名期望原件，0 完整链／0 拒绝。[复验 Job](https://github.com/pampa0629/addp/actions/runs/45854410066/job/140028927972) · [原始归档](https://github.com/pampa0629/addp/actions/runs/45854410066/artifacts/15140197354) |

两轮失败各撤 5 笔授权并核不可见，Infra 零残留。

**夹具修正。** `9ea83d4e7` 只排除已核 NFS 根，仍拒其他残留并保 worker 原异常。本地 Native 76 项、标准 Runner、[Linux 全量 22,112 项](https://github.com/pampa0629/addp/actions/runs/45848850507/job/140009569817)通过。[修复提交](https://github.com/pampa0629/addp/commit/9ea83d4e7c7387cb12949f56e346ca9c05d24337) `27c65e1d8` 定时修复过[自然 Execution Runner](https://github.com/pampa0629/addp/actions/runs/45851111994/job/140017398948)。目标取唯一 `CASES`，方窗／多百分位归档期望并核原字节，保原 600 秒及校验。

**共享门禁。** 方窗测试桩重复删已隐藏 `tenant_id`；两轮 Runner 各报 4 个 `KeyError`。`74616a50` 删重复动作、保身份断言，本地共享准备 42 项与隔离身份 Go T1 通过。三轮 Linux 均以 Ubuntu 24.04／GDAL 3.8.4 跑 `make test-geopython-workflow`，22,112 通过、141 警告、零失败／跳过／筛除，NetCDF 另过 109。

| 固定源码 | Runner 与平台 | Linux 全量 |
| --- | --- | --- |
| `e9719887f` | [邻域 Runner](https://github.com/pampa0629/addp/actions/runs/45865714108/job/140067882991)和[平台一致性](https://github.com/pampa0629/addp/actions/runs/45865714108/job/140067884764)失败 | [2763.57 秒](https://github.com/pampa0629/addp/actions/runs/45865714108/job/140067883950) |
| `3540ac7a` | [IDW／密度 Runner](https://github.com/pampa0629/addp/actions/runs/45866912268/job/140071976880)和[平台一致性](https://github.com/pampa0629/addp/actions/runs/45866912268/job/140071977071)失败 | [1590.32 秒](https://github.com/pampa0629/addp/actions/runs/45866912268/job/140071977521) |
| `390b035a` | [修复后 Runner](https://github.com/pampa0629/addp/actions/runs/45867435547/job/140073777627)过 42 项共享准备、160 项登记及隔离身份 Go T1，[平台预检与一致性](https://github.com/pampa0629/addp/actions/runs/45867435547/job/140073777844)通过 | [1569.77 秒](https://github.com/pampa0629/addp/actions/runs/45867435547/job/140073778039) |

## 米制圆形邻域统计独立验收

`raster-focal-circle-persistence`，`make test-raster-focal-circle-online-runner`。[邻域共同要求](#邻域与-idw-专项共同要求)

**圆窗共用距离判据。** 候选至 7×7，基础与旋转成功样例至 5×5。独立 Decimal 核全仿射米制距离，等于半径纳入，无 epsilon；统计保原容差，成员／零／mask 严格核。加权引入后，两套非加权圆窗以 mean 尺寸错、weighted stddev 全零、weighted sum 圆外非零替换原三方法拒绝。旧版与十二方窗分证。

18 COG 核九非加权方法、3／4 米步长、半径 5 及邻接浮点、P50＝median、两英尺、仅中心、重分类、全无效及方窗对照。519×515 跨轴、薄行列、常量／单样本、零负、NoData／mask／alpha 和 raw scale-offset。50 类双语拒绝，独立标量统计，119 物理调用（含期望）。按共用规则归档与取证，复数、非有限 JSON、极限限 Native，页面与容量另验。

**两套固定 Hosted。** `c5117bb0a` 北向矩形与正交旋转均通过。沿隔离首扫和[拒绝判据](#邻域参数与专项范围)，离线全读 37 份原 COG，核共同物理断言及精确扫描／同次血缘，源与旧成果保真。各在 600 秒内逐笔撤权、核不可见及清理。

- 北向矩形 18 链、32 入口／68 节点双语拒绝、1,971 全检、40 笔撤权，477.763 秒。[Job](https://github.com/pampa0629/addp/actions/runs/45838178776/job/139972517941) · [归档](https://github.com/pampa0629/addp/actions/runs/45838178776/artifacts/15130414159)
- 正交旋转 19 链、32 入口／74 节点双语拒绝、2,204 全检、45 笔撤权，521.097 秒。[Job](https://github.com/pampa0629/addp/actions/runs/45838186904/job/139972545072) · [归档](https://github.com/pampa0629/addp/actions/runs/45838186904/artifacts/15130683129)

同源 Ubuntu 24.04 x86_64／GDAL 3.8.4 的 `make test-geopython-workflow` 通过 22,111 项、141 警告、1,567.03 秒，NetCDF 另过 109。[固定 Linux 全量](https://github.com/pampa0629/addp/actions/runs/45837177733/job/139969015113)

## 正交旋转网格米制圆形邻域统计独立验收

`raster-focal-circle-orthogonal-persistence`，`make test-raster-focal-circle-orthogonal-online-runner`。[邻域共同要求](#邻域与-idw-专项共同要求)

19 COG 含九非加权方法、90°／180°／270°及斜向正交、非方形、跨轴、薄行列、三单位、半径等号及邻接浮点。核同轴长北向、P50／median、方窗、中心、重分类、全无效实际对照。

53 类双语拒绝含极小剪切、浮点点积为零但精确非零、旋转单轴镜像及轴／像元超限。按共用 Decimal 距离与原容差核验，126 物理调用含期望，留 19 原 COG、源、冻结期望及 SHA。极限／注入限 Native。[固定 Hosted](#米制圆形邻域统计独立验收)

## 米制加权圆窗独立 Hosted 验收

`raster-focal-circle-weighted-persistence`，`make test-raster-focal-circle-weighted-online-runner`。[邻域共同要求](#邻域与-idw-专项共同要求)

27 COG 核北向非方形 3×3、正交旋转非方形 5×5 下三种非对称权重、三对全 1、两英尺、非单位权重 1×1、重分类／全无效。7×7 含北向 weighted_mean、旋转 weighted_stddev、跨块 weighted_sum、三对全 1。沿圆窗距离判据，逐位置核权重，σ 用中心偏差，sum 用绝对权重，全 1 实存精确对照。核半径等号／前一浮点、跨轴、NoData／mask／部分 alpha 和 raw 波段。

36 类双语 72 次。空／标量／一维权重、空窗口、空或布尔半径、小数波段共 14 入口拒绝，另 58 次核 focal 节点。[拒绝判据](#邻域参数与专项范围) 极限／注入限 Native。

沿[专用首次扫描入口](Manager与空间成果.md#独立持久化专项公共前提)用晕渲隔离准备身份。另核两账号扫描库存、公开结构与隔离库只读快照绑定。600 秒含准备、授权、业务与业务清理，预留撤权及缓存清理。

**固定 Hosted。** `6da5e10aa` 通过 27 链（9 条 7×7）及完整拒绝矩阵，85 实际执行、2,322 全检／100 物理轮（含基线），483.120／600 秒。入口核 HTTP 400、`invalid_workflow_parameters`／`parameter_type_invalid`、路径、语言及零新增执行；节点据执行与原日志。源、旧成果保真，42 笔撤权核不可见，缓存／部署／Infra 零残留。ZIP SHA-256 `ffdd3da4fe4a6382cfaddc4ddcc7f3e9b52151e3d3cfe6e31054df1ef4887688`。[Hosted Job](https://github.com/pampa0629/addp/actions/runs/45768615395/job/139735575180) · [原始 ZIP](https://github.com/pampa0629/addp/actions/runs/45768615395/artifacts/15094522161)

成功轮与 `85a14d5ea` 均归档 27 原 COG、27 期望、15 源及大小／SHA。离线各核 957,045 基础像元、31 层概览的 278,342 像元及 mask、仿射／CRS、六组全 1 对照及 27 份内外血缘。

**Hosted 历史失败。**

- `85a14d5ea` 完成 27 链及 `weight_missing` 双语节点拒绝，首个 `weights: null` 在 Develop 公开类型校验返回 500，未进 focal；72 拒绝及 2,322 全检未完成。144.305／600 秒，42 笔撤权核不可见、待撤／失败 0，部署／Infra 零残留。[复验 Job](https://github.com/pampa0629/addp/actions/runs/45750401121/job/139676538609) · [原始 ZIP](https://github.com/pampa0629/addp/actions/runs/45750401121/artifacts/15085364175)，SHA-256 `dac861512b35108d11893075c15d56fb91bc5c6017daeffb1144cd7fa77d63be`。

- `969363c42` 首扫及 15 笔授权完成，首个工作流成功；夹具误要求公开回执含 `tenant_id`，成果核验未执行。授权逐笔撤销并核不可见。修订后公开回执核执行标识、触发者、状态并省内部租户，隔离库只读核当次 Tenant、Actor、Runtime、语言和 DAG。[复验 Job](https://github.com/pampa0629/addp/actions/runs/45745745065/job/139661253363) · [归档](https://github.com/pampa0629/addp/actions/runs/45745745065/artifacts/15083693782)

- `a552b2136` 首扫止于 System 元数据刷新范围校验 403（224 毫秒），业务链／节点拒绝／全检／COG 均为 0，清理通过、Infra 零残留。[首跑 Job](https://github.com/pampa0629/addp/actions/runs/45631920757/job/139267131715) · [归档](https://github.com/pampa0629/addp/actions/runs/45631920757/artifacts/15035787643)

**Linux 证据。** 前 3 轮用 Ubuntu 24.04.5，末轮用 Ubuntu 24.04，均为 x86_64／GDAL 3.8.4，无筛选的 `make test-geopython-workflow`，141 警告、失败／跳过／筛除为 0，NetCDF 独立通过 109。

| 源码 | 通过项／耗时 | 独立证据 |
| --- | --- | --- |
| `6da5e10aa` | 22,110／1933.23 秒 | [Linux 全量](https://github.com/pampa0629/addp/actions/runs/45768411547/job/139734881639)，完整日志 SHA-256 `87fc06972198cd38b016ff0a178e295deca0150d26261f6f7247385ea70a590b` |
| `85a14d5ea` | 22,110／1576.08 秒 | [Linux 全量](https://github.com/pampa0629/addp/actions/runs/45748586268/job/139670567863) |
| `b15fd1cbf` | 22,110／1576.55 秒 | [Linux 全量](https://github.com/pampa0629/addp/actions/runs/45753331656/job/139686025616)，补标量／一维权重和小数波段拒绝 |
| `d6d689292` | 22,109／1574.45 秒 | [修后 Linux](https://github.com/pampa0629/addp/actions/runs/45648191072/job/139324816601) |

更早的[实现版 Linux](https://github.com/pampa0629/addp/actions/runs/45630922450/job/139263576757)及[验收版 Linux](https://github.com/pampa0629/addp/actions/runs/45631571311/job/139265868233)均为 22,108 通过、1 失败，元数据仍断言 5×5。改验 7×7 后本地专项 9 项通过。

## 点数据IDW插值独立 Hosted 验收

四套 IDW 使用 NFS GeoPackage 点源和自包含 NFS TIFF 模板，同一受控执行按完整 DataItem 逐源封存，`raster_save` 的新建 COG 目标走独立批准、无覆盖提交和正式扫描。混合执行实现固定于 `617135d3`，Linux 与数据库门禁已通过。隔离准备账号仅为本轮自有文件首扫和签发限时授权，普通用户沿用原 12 项权限。四套各按原矩阵及 600 秒预算验证目标批准、成果初始读授权、双源血缘及逐笔撤权。[受控文件授权](../../addp授权上下文规范.md#524-develop-geopackage-工作流的精确读写) · [固定 Linux 全量](https://github.com/pampa0629/addp/actions/runs/46227028155/job/141234288084)及 [IAM／Develop 数据库门禁](https://github.com/pampa0629/addp/actions/runs/46227028104)

固定 `196045b2f` 的本地私有 Runtime 进程实际保存 72 份 COG（基础 16、最少支撑点 16、最近 N 点 16、距离幂次 24）。独立期望核对全部 15,563 个输出像元及掩膜、网格、CRS 和概览，保存声明的大小逐件等于原件字节数。其中基础 IDW 的 16 份原件另经候选夹具离线复读 712 次，逐次核对全部像元、掩膜、概览、大小和 SHA-256。

同一提交的 [Linux GeoPython 全量](https://github.com/pampa0629/addp/actions/runs/46824193694/job/143265083102)实际通过 22,156 项，141 条警告，耗时 2,567.87 秒。独立 NetCDF 专项通过 109 项，8 条警告，耗时 44.33 秒。双语诊断涉及的 Common Python 通过 644 项和 68 个子测试、跳过 1 项，Common 前端通过 383 项，Go 工作区与 Develop Go 均通过。[同版 CI](https://github.com/pampa0629/addp/actions/runs/46824193694) 的平台一致性作业仍记失败。

**四套 IDW 共用。** 沿[入口与节点拒绝判据](#邻域参数与专项范围)，节点为 `interpolate`。节点输入拒绝须核 `INVALID_PARAMS`、v3 实际节点／原因／参数和冻结语言。切换查询语言后，须返回相同执行 ID 和失败状态，错误原文、诊断、执行配置及其 JSON 类型均须一致。四套共 180 次节点拒绝已用真实 Native 输入逐次核原文、源摘要和零产物。归档原 COG、全源、冻结只读期望、大小／SHA-256、入口原响应和当轮 Develop／Monitor 原终态。达到预期终态时，先归档同一次读取的原始响应，再校验执行身份、诊断与血缘。期望文件名须可归档，绑定本轮，核原字节，拒可写／已变缓存。基础专项另拒重复列。

`raster-interpolate-idw-persistence`，`make test-raster-interpolate-idw-online-runner`。四套沿[共同要求](#邻域与-idw-专项共同要求)，限 4 CPU／2 GiB／无额外 swap。点源、模板分别核内外血缘；模板只供网格及 CRS，隔离数据、NoData、mask、alpha 和 scale-offset。独立 oracle 以原坐标、仿射及 CRS 单位核精确米制距离，禁产品插值、索引或 GDAL 插值。平方反比用 Fraction 穷举，其他幂次见专节。难固定的非法网格、非标准 JSON、混合类型、极限／注入限 Native。

- **16 成功。** 基础／逆序、精确重合、半径等于／相邻上下浮点、模板外支持、局部无支持、空批、全无效模板、忽略 mask／alpha、矩形跨 512 块、旋转、剪切及两英尺，核合法零负。
- **18 类／36 拒绝。** 半径零／负／布尔／字符串，缺字段／选活动几何，空值／字符串／不精确 Int64 样本，同值／异值／范围外重复 XY，空几何、LineString、MultiPoint、三维 Point、CRS 异和地理 CRS。入口 4、节点 32。
- **回读及归档。** 穷举核边界、重合、加权及合法零。先成功链后拒绝，共 712 全检。留 16 原 COG、29 源、48 次执行的 96 份原终态及 4 份入口原件。

**固定 Hosted 复验通过。** 业务和编排均为 `27b3e5fd4cd18c0450712f9e243a835569233a56`，attempt 1，293.383／600 秒。实测 4 CPU、2 GiB、无额外 swap，普通用户原 12 项权限完成 16 条 COG 保存链、36 次双语准确拒绝（Develop 入口 4、算子节点 32）、712 次成果全检及 53 次物理调用。独立重开 29 份源原件和 16 份原 COG，复算全像元和掩膜，核半径等号和相邻浮点、精确重合、模板隔离、各网格与 CRS、概览及三方大小。48 笔独立批准、96 份 Develop／Monitor 原始终态、16 次正式 Basic 扫描和当次双源血缘已核，45 笔授权逐笔撤销并复核拒读，待办及基础设施零残留。[固定 Job](https://github.com/pampa0629/addp/actions/runs/47293528642/job/144907437425) · [原始 ZIP](https://github.com/pampa0629/addp/actions/runs/47293528642/artifacts/15821573317)，SHA-256 `a9eac37ecb1e435c72b48532be2a498e8d95444394c0e793229892f03a4b2750`。

基础套件的目标批准、回执、血缘及撤权夹具固定于 `1da3a0718baeecea3df2de64116f7791b88e14aa`。本地 324 项 GeoPython Native 子集通过，基础 IDW Runner 29 项及共用 Online 登记 160 项通过。用 29 份源和 16 份原 COG 回放原件审计，拒绝 10 份被篡改的回执或归档。

同版 Linux Native 执行标准 `make test-geopython-workflow`，全量 22,163 项通过、141 条警告、1,568.26 秒，无失败、跳过或筛除。独立 NetCDF 门禁另有 109 项通过。原始 Job 日志 SHA-256 `7fb9a019e3c607ba6d90a0b5ec7f3e84b0850f026c748578de94768d20bc8c49`。[GeoPython GDAL 日志](https://github.com/pampa0629/addp/actions/runs/47099333169/job/144228627944)

**固定首跑失败。** 同版 `1da3a0718` 的 attempt 1 通过就绪、源夹具生成、隔离身份和 NFS 登记，在血缘观察器准备阶段退出。夹具使用完整 `raster-interpolate-idw` 前缀，观察器按省略 `raster-` 的标识比对。未提交任何业务执行，未生成 COG、正式扫描或双语拒绝证据，基础设施清理零残留。[Job 第 7310 行](https://github.com/pampa0629/addp/actions/runs/47100669497/job/144233280945) · [原始 ZIP](https://github.com/pampa0629/addp/actions/runs/47100669497/artifacts/15717832908)，SHA-256 `37bdf63ea94133dce2aa2cc0d0c893e4632eed3e9fb1f9968e3b4b16adc3af28`。

观察器按四套 IDW 和六套点线密度已登记的完整前缀绑定唯一运行与 attempt。回归复现十套原错误，修复后接受完整标识、拒绝缺前缀标识。原 12 项权限、只读观察范围、600 秒及完整矩阵照旧。

**资源条件取证。** 四套 IDW 沿[点线密度的资源取证规则](点线密度.md#点线密度专项共同要求)核对 Docker 和实际容器 cgroup v2。最近 N 点和距离幂次的旧首跑仅保留业务证据。两套均在业务及编排固定 `27b3e5fd4cd18c0450712f9e243a835569233a56` 的各自 attempt 1 补齐 4 CPU／2 GiB／无额外 swap 实证，仍用原 12 权限及 600 秒。逐套复核原 COG 全像元、mask、三方大小、正式扫描和当次双源血缘，撤权后不可读且零残留。距离幂次另核默认与显式 `2` 的实际 COG 对照。

| 专项 | 实际业务用时与矩阵 | 固定原件 |
| --- | --- | --- |
| 最近 N 点 | 410.833 秒，16 成功／78 双语准确拒绝（入口 32、节点 46）／1,384 全检／95 物理调用，49 笔撤权。 | [Job](https://github.com/pampa0629/addp/actions/runs/47317229389/job/144987283546) · [ZIP](https://github.com/pampa0629/addp/actions/runs/47317229389/artifacts/15836257308)，SHA-256 `6067a010456f4ad39ff60a6d22bc62f7351b7390ad2d5a0f76139115390d9013`。 |
| 距离幂次 | 476.608 秒，24 成功／80 双语准确拒绝（入口 14、节点 66）／2,220 全检／105 物理调用，41 笔撤权。 | [Job](https://github.com/pampa0629/addp/actions/runs/47318017172/job/144989971926) · [ZIP](https://github.com/pampa0629/addp/actions/runs/47318017172/artifacts/15835268184)，SHA-256 `06f9a617ef4b0d1181414b17ccdbff7611e92c51ac06aeaf7357c69bf7ea5dbf`。 |

四套 IDW 的后续受控夹具以 `5dac2a3f0` 完成 Linux 全量，22,164 项通过。四套专用 Runner 有本地证据，四套固定 Hosted 均已核实际资源条件。[同版 CI 与覆盖范围](点线密度.md#点线密度专项共同要求)

修复版本地已通过观察器 56 项和基础 IDW Runner 29 项。`6dcd4b350` 将观察器回归接到 Execution Runner 的语法预检之后，Linux 实际通过该回归 56 项、Online 登记 160 项及完整标准 Make 步骤。汇总阶段达到原 10 分钟作业上限，GitHub 整体终态为取消。原始 Job 日志 SHA-256 `f7d4e4669ba1d8d3b0acc9f973bd473b478a71e0400f012f2c49469d24a36758`。[执行步骤与汇总终态](https://github.com/pampa0629/addp/actions/runs/47112675561/job/144275280070) · [此前共享 Runner 取消原件](https://github.com/pampa0629/addp/actions/runs/47107735129/job/144257911375)

`7466b578a` 的 Linux Native 全量 22,163 项通过、141 条警告、1,605.56 秒，无失败、跳过或筛除。独立 NetCDF 门禁另有 109 项通过。原始 Job 日志 SHA-256 `5a27c2b826a60f00fcb14567356632d3f18469da1ab41c2123adaab04e8156d9`。[GeoPython GDAL 日志](https://github.com/pampa0629/addp/actions/runs/47107735129/job/144257911613)

## IDW最少支撑点数独立 Hosted 验收

`raster-interpolate-idw-min-points-persistence`，`make test-raster-interpolate-idw-min-points-online-runner`。[共同要求](#邻域与-idw-专项共同要求) · [IDW 原件核验](#点数据idw插值独立-hosted-验收)

- **16 成功。** 省略／显式 1、恰好 3／不足 4；门槛超总数时，精确重合仍保零负，无重合则全 NoData。另核半径邻接上下浮点及等号（两个样本在模板外）、门槛 3 的逆序、空批、全无效模板、矩形横跨／旋转剪切纵跨 512 块及两英尺。固定平方反比，精确半径内全部点计数，精确重合豁免门槛，不截前 N。
- **27 类／54 拒绝。** 原 18 类加 min_points 的 null／true／false／零／负／1.5／字符串／列表／对象。双语入口 18、节点 36。
- **回读及范围。** 实存比默认 1 与逆序；136＋864＝1000 全检／71 物理调用。留 16 原 COG、52 次执行的 104 份原终态及 18 份入口原件。1.0 与 1、NumPy 整数限 Native。

**固定 Hosted 复验通过。** 业务和编排均为 `27b3e5fd4cd18c0450712f9e243a835569233a56`，attempt 1，333.784／600 秒。实测 4 CPU、2 GiB、无额外 swap，普通用户原 12 项权限完成 16 条 COG 保存链、54 次双语准确拒绝（Develop 入口 18、算子节点 36）、1,000 次成果全检和 71 次物理调用。独立重开 31 份源和 16 份原 COG，复算全部像元和掩膜，核验默认值对照、支撑刚好达标和不足、精确重合豁免、半径相邻浮点、网格、CRS、概览及三方大小。52 笔独立批准、104 份 Develop／Monitor 原终态、16 次正式 Basic 扫描与当次双源血缘已核。47 笔授权全部逐笔撤销并复核拒读，待办及基础设施零残留。[固定 Job](https://github.com/pampa0629/addp/actions/runs/47287874541/job/144888866025) · [原始 ZIP](https://github.com/pampa0629/addp/actions/runs/47287874541/artifacts/15819712586)，SHA-256 `c1a9f70b08b84e2773a37a03f950e50fe749e0edf5261f7845e787cec69c0ffa`。

**固定 Hosted 首跑失败。** 业务和编排均为 `5dac2a3f025df141dfd20da4b4905e50f53c527e`，attempt 1，113.588／600 秒。16 份原 COG、16 次正式 Basic 扫描、当次执行血缘和 47 笔逐笔撤权已核。首条中文 `radius_zero` 得到正确节点诊断，随后只读观察器拒绝未登记的本地化比较。该轮的失败矩阵及最终 Meta 稳定性缺完整回执。[原始 Job](https://github.com/pampa0629/addp/actions/runs/47196100752/job/144574547489) · [原始 ZIP](https://github.com/pampa0629/addp/actions/runs/47196100752/artifacts/15771667764)，SHA-256 `d83cbbbb2936b334845f510c0f9dcbd5467c0070118500c09855cec54273b5da`。

`40edd665b` 为三个 IDW 扩展和六个点线密度套件补齐同租户观察器的本地化比较登记。仍按原执行、用户、租户和工作流查询，数据库只返回消息相等的布尔回执。九套本地 Runner 通过，[固定自然 Execution Runner](https://github.com/pampa0629/addp/actions/runs/47201460948/job/144593956026)实际通过标准入口及 56 项观察器检查。原始 Job 日志 SHA-256 `87396393f51c7cecea818fbc661df99f12101d4bcc0360d25319f8781815bd95`。普通账号权限、双语断言及 600 秒预算保持原范围。

## IDW距离幂次独立 Hosted 验收

`raster-interpolate-idw-power-persistence`，`make test-raster-interpolate-idw-power-online-runner`。[共同要求](#邻域与-idw-专项共同要求) · [IDW 原件核验](#点数据idw插值独立-hosted-验收)

- **24 成功，每幂次 8 条。** 1／3 比原序／逆序，2 比同配置省略／显式 2，并对照原 Fraction。各幂次核模板隔离、最近 N 的距离／X／Y 决胜、重合零负、无重合支撑不足、空批、全无效 mask／alpha 模板、两英尺及矩形横跨／旋转剪切纵跨 512 块。保 3／1.8／1 解析见证、合法抵消零与负值；半径等号及相邻浮点先筛后排。
- **80 次双语拒绝。** power 的 null／true／false／0／负／4／1.5／字符串／列表／对象共 20 次。各合法幂次另有 min=0、max=0、三种 min>max（普通／空批／重合）、范围外重复 XY／缺值、未选点缺值、非法几何及 CRS 异共 60 次。入口 14、节点 66；浮点 2.0、宽整数／复数限 Native。
- **回读及范围。** 幂次 2 归 Fraction，1／3 用 2000 位 Decimal 欧氏距离幂。独立核解析／有理见证，禁产品根式分组或区间舍入。300＋1920＝2220 全检／105 物理调用（含基线）；留 24 原 COG、90 次执行的 180 份原终态及 14 份入口原件。Linux、Hosted、UI、容量另验。

**固定 Hosted 首跑的业务矩阵通过。** 业务和编排均为 `40edd665b7912fda5023492e82f31b55a109a1ef`，attempt 1，业务用时 505.969／600 秒。普通用户原 12 项权限完成 24 条 COG 保存链、80 次双语准确拒绝（入口 14、节点 66）、2,220 次成果全检和 105 次物理调用。独立重开 17 份源原件、24 份原 COG，核验三方大小、24 次正式 Basic 扫描、90 笔批准、180 份原终态及当次双源血缘。省略幂次与显式整数 `2` 的实际工作流在该参数上不同，两份 COG 的 81 个像元、掩膜、仿射、CRS 和原字节 SHA-256 一致；幂次 1／2／3 的指定像元分别为 3／1.8／1。源及已有成果保持稳定，41 笔授权逐笔撤销并复核拒读，基础设施零残留。[固定 Job](https://github.com/pampa0629/addp/actions/runs/47209685500/job/144623462050) · [原始 ZIP](https://github.com/pampa0629/addp/actions/runs/47209685500/artifacts/15778946492)，SHA-256 `f0beca42f09698520731d869e81ff52e41b9d0117d440a1c67e7eae2fb6527c6`。

## IDW最近N个支撑点独立 Hosted 验收

`raster-interpolate-idw-max-points-persistence`，`make test-raster-interpolate-idw-max-points-online-runner`。[共同要求](#邻域与-idw-专项共同要求) · [IDW 原件核验](#点数据idw插值独立-hosted-验收)

- **16 成功。** 省略／N 超总数、N=1／2 等距截断（X 优先、同 X 比 Y）、N=2 逆序、半径邻接上下浮点及等号、模板外支持。大门槛下重合保零负，无重合不足为 NoData；核空批、全无效模板、矩形横跨／旋转剪切纵跨 512 块及两英尺。校验全部样本，精确半径先筛，再按距离／X／Y 截 N 并核下限；等距不多取、无 epsilon。保非等距选 N／全点独立见证。
- **39 类双语／78 拒绝。** 原 18 类和 min_points 9 类，加 max_points 的 null／true／false／零／负／1.5／字符串／列表／对象及 max<min 的普通／空批／重合。以小 N 验未选中或范围外坏样本及重复 XY 仍拒。入口 32、节点 46。
- **回读及范围。** Fraction 穷举全排序，禁产品索引或选择堆。实存比默认不限／大 N、正／逆序。136＋1248＝1384 全检／95 物理调用；留 16 原 COG、62 次执行的 124 份原终态和 32 份入口原件。1.0／1、numpy 整数和重复索引限 Native。

**固定 Hosted 首跑的业务矩阵通过。** 业务和编排均为 `40edd665b7912fda5023492e82f31b55a109a1ef`，attempt 1，业务用时 500.296／600 秒。普通用户原 12 项权限完成 16 条 COG 保存链、78 次双语准确拒绝（入口 32、节点 46）、1,384 次成果全检和 95 次物理调用。独立重开 33 份源原件、16 份原 COG，复核完整像元与掩膜、网格与 CRS、三方大小、62 笔批准、124 份 Develop／Monitor 原终态、16 次正式 Basic 扫描和当次双源血缘。源与已有成果的内容和 Meta 均通过稳定性核验，49 笔授权全部撤销并复核拒读，基础设施零残留。[固定 Job](https://github.com/pampa0629/addp/actions/runs/47202258736/job/144596828613) · [原始 ZIP](https://github.com/pampa0629/addp/actions/runs/47202258736/artifacts/15776391995)，SHA-256 `646126922518b0c731d51ccd3066c5831a53dcb6644082bed95b190ec8515657`。
