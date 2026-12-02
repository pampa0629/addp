# ADDP Online 场景：DEM 通视与可视域

[返回测试与验收总入口](../../addp测试与验收规范.md) · [返回空间成果场景](Manager与空间成果.md)

身份、成果、扫描血缘和退出沿[本组专项边界](Manager与空间成果.md#本组独立专项的核验与证据边界)。遮挡／NoData 与网格准入沿[通视契约](../../workflow/栅格算子契约.md#dem-两点通视)及[可视域契约](../../workflow/栅格算子契约.md#dem-单观察点可视域)。本地、Linux 全量、原 Hosted 与旋转扩展各自取证。

两基础套件各 16 成功／18 类 36 次双语准确失败，成功递增 136＋失败 576＝712 次全检。期望冻结并独立逐格相交或裁剪，归档原件及清单；各自精度、观察权限和物理格式见下。数值极限与注入归 Native。

| 场景 | 正文入口 |
| --- | --- |
| 两点通视 | [单行 CSV、距离与三态](#dem-两点通视独立-hosted-验收) |
| 单观察点可视域 | [Byte 三态、NoData 与半径](#dem-单观察点可视域独立-hosted-验收) |
| 正交旋转 | [北向对照、固定复验与原件](#正交旋转网格通视与可视域独立-hosted-验收) |

## DEM 两点通视独立 Hosted 验收

`raster-line-of-sight-persistence`。CSV 链含平地／山脊、严格贴地／邻高程／端点触地／持续贴地、格角仅触与真穿入／横纵边、NoData／mask／alpha 与遮挡优先、两英尺及矩形第二带跨块。

核单行／列序、精确 Float64 米制距离及三态，预览按原序列化另验。16 CSV 核目标／类型／写法、物理＝Meta，唯一真 DEM→CSV 的内部 save／公开投影／Meta／Monitor 分验，observer 限本 suite 白名单。

两点通视的 36 次双语拒绝须全部命中 sight 节点。公开执行和 Monitor 核本次状态、触发者和冻结语言，隔离只读回执核同次租户与 DAG。完整清单须仅含 16 条成功及 36 条拒绝。普通执行账号保留 12 项权限，隔离准备账号只首扫 20 个固定 NFS 源、为这些源和当次成果签发限时 `metadata_read`，退出逐笔撤销并复核不可见。600 秒覆盖预检、首扫、业务及撤权，预留 45 秒撤权。

**固定证据。** `9cbe556d6` 的 [Linux 全量](https://github.com/pampa0629/addp/actions/runs/46165591527/job/141042292714) 22,120 通过、141 警告、1,466.99 秒，Ubuntu 24.04／GDAL 3.8.4。[执行 Runner](https://github.com/pampa0629/addp/actions/runs/46165591527/job/141042292538) 通过。旧 `a3ed731dd` 未派发，独立 Hosted 首跑为 `9cbe556d6` 的 [Run 46165826733 / attempt 1](https://github.com/pampa0629/addp/actions/runs/46165826733/job/141043011918)，原始 [ZIP 15272259582](https://github.com/pampa0629/addp/actions/runs/46165826733/artifacts/15272259582) SHA-256 为 `906ae3d2387a290e9875afb44c4cbdac268200cd48cab0dc9d243cb767ff8175`。

**首跑未完成。** 9 条链通过。第 10 条 `vertical-edge.csv` 已保存并自动扫描，等候 Meta 的公开派生血缘时耗尽业务时段，失败进度记为 556.616 秒（含撤权）；其余 6 条成功用例和 36 次双语拒绝未执行。原件复核了 10 份 CSV 的原字节、逐格参考值、物理与 Meta 大小及相应扫描、Develop／Monitor 和内部执行血缘。30 笔实际授权均逐笔撤销并复核不可见，基础设施零残留。夹具改为在全部成功执行后集中等待 Meta 的分钟级汇集，仍逐条校验唯一派生关系，齐备后才建立拒绝基线。

**血缘等待修复的固定 Runner。** `252fc3036` 的 [Execution online CI runner](https://github.com/pampa0629/addp/actions/runs/46169257553/job/141053685349) 实际执行标准门禁，登记 160 项、两点通视专项 13 项和隔离身份 Go 测试通过。

**平台一致性。** `b7f717a51` 拆开通视专用断言与其他场景测试的继承，固定[门禁](https://github.com/pampa0629/addp/actions/runs/46168648376/job/141051804032)通过，保留 `9cbe556d6` 的[原失败](https://github.com/pampa0629/addp/actions/runs/46165591527/job/141042292484)。血缘等待修复 `252fc3036` 的[门禁](https://github.com/pampa0629/addp/actions/runs/46169257553/job/141053685319)亦实际执行 `make test-platform-checks` 并通过。

**固定 Hosted 复验通过。** `252fc3036` 的唯一复验用时 229.483 秒（预算 600 秒），完成 16 条 CSV 保存链、36 次双语准确节点拒绝和 712 次成果全检。归档 16 份原始 CSV，已独立核对原字节大小、SHA-256、米制距离、三态及 Meta 大小，逐条绑定 Develop／Monitor、自动扫描与本次执行血缘。36 次拒绝均从 Develop 原始日志核对执行 ID、节点、提交语言与诊断。36 笔限时授权逐笔撤销并在到期前复核不可见，基础设施零残留。 [固定 Hosted Job](https://github.com/pampa0629/addp/actions/runs/46208292931/job/141175955432) · [官方 ZIP](https://github.com/pampa0629/addp/actions/runs/46208292931/artifacts/15289565498)，SHA-256 `aabe4b1d7809cc0ece02ffcbd89be7d3abbb9deb8d70f12ebb822dbb28261787`。

## DEM 单观察点可视域独立 Hosted 验收

`raster-viewshed-persistence`。COG 链含平地／贴地、山脊／沿途 NoData、遮挡优先、mask／透明及部分 alpha、半径等号及邻浮点、重合／子像元观察点／半径内无目标、两英尺、填洼及 519×515 矩形跨块。

核 Byte 0／1／2、NoData 255、mask、六仿射／CRS 和 nearest。预检＋52 次现场＝53 物理调用，16 COG 以大小／SHA 归档；准备、期望、收尾纳 600 秒。准备仅办本轮精确 NFS 限时 metadata_read，全退出撤。填洼链留原 DEM 的 raster_save 输入；大小及内容仅用隔离 Hosted 中绑定 User／scan／execution／target 的有界只读 SQL，公开权限及投影保持。异构复数归 Native。

**首次源扫描与撤权。** 单独准备账号仅集中首扫 19 个固定 NFS 源，为这些源及本次成果签发逐文件限时 `metadata_read`。普通 User 保留原 12 项权限；源扫描及快照归准备者，业务和自动扫描归执行者，两套清单分别核对。16 条保存链后集中核唯一且匹配本次执行的公开血缘；原 600 秒门禁的最后 45 秒预留逐笔撤销及到期前不可见复核，两类回执均归档。

**固定 Hosted 通过。** 业务及编排均为 `91a3da0414c46b217a7f4fbf7de318a68b658f14`。场景 291.978 秒，门禁 292.549／600 秒。16 条成功链、36 次中英准确节点拒绝、712 次成果全检。独立核 16 份原始 COG 的 4,276,560 个像元及掩膜、Byte 三态、NoData 255、六项仿射、CRS、布局及概览，并逐条核等大、扫描、内部操作、公开血缘和 Monitor。35 笔限时授权逐笔撤销并在到期前验证不可见，基础设施零残留。[固定 Job](https://github.com/pampa0629/addp/actions/runs/46217155833/job/141203751747) · [官方 ZIP](https://github.com/pampa0629/addp/actions/runs/46217155833/artifacts/15294081016)，SHA-256 `fc11daeccccfab72128ff2f107f17ce8d30cab75be3cb47402afc68187a044b1`。

## 正交旋转网格通视与可视域独立 Hosted 验收

`raster-sight-orthogonal-persistence`。准备者 13 权限（原 11＋扫描执行／读取）扫固定源、签精确限时 metadata_read，执行 User 仍原 12 权限、无引擎管理。源扫描／物理 Meta 快照与业务／自动扫／血缘分属两身份，分别核清单，全退出撤权。

8 组各存 CSV＋COG，含北向矩形、一般正交、90°／180°、子像元／格角格边、NoData／mask／alpha 及遮挡优先、两英尺跨块。第二带、半径等号及邻浮点／重合中心，以完整六仿射和独立逐格矩形相交核北向与旋转对照。两算子各验剪切／近似正交／双单轴镜像／地理／无 CRS／无定位／退化，共 32 次双语拒绝；通视重合／半开界外、可视域零半径／越界另 8 次。16 成功、136＋40×16＝776 全检；准备／56 现场／清理纳 600 秒。8 CSV 单行／列序／米制距离三态及声明，8 COG 核 mask／网格／布局／nearest。

公开 Meta 血缘在完成 16 条成功链后集中复核，逐条仍须唯一绑定本次执行。原 600 秒包含预检和业务，末段预留 45 秒逐笔撤销及复核不可见，连同回执归档。

派发必填 `sight_orthogonal_source_commit` 40 位小写 SHA。main 仅编排，检出等于所选业务 SHA 且为编排祖先；双 SHA 分存，缺参拒绝，范围仅本 suite。

| 固定运行 | 首败与未完成范围 |
| --- | --- |
| 业务d240f16bc／编排f21728b33；[42448726028／128633145625](https://github.com/pampa0629/addp/actions/runs/42448726028/job/128633145625) | 检出／祖先／七服务预检过，真实main缺os导入NameError；无报告／8CSV8COG清单，16/40/776未验。wrapper／Infra清零不补Grant撤销报告。 |
| aeabceb3d；[42469659281／128697238003](https://github.com/pampa0629/addp/actions/runs/42469659281/job/128697238003) | 原执行User集中扫源缺引擎管理范围403，矩阵／原件未执行。双身份修正的本地与隔离身份 T1 证据单列。 |

**固定 Hosted 复验通过。** 业务 `15f62e6c2`，编排 `b06c1a229`。场景 313.211 秒，门禁共 313.767／600 秒。16 条成功链、40 次双语准确节点拒绝、776 次成果全检，独立复核 8 份 CSV 三态／米制距离和 8 份 COG 的 269,546 个像元及掩膜、六项仿射、CRS、布局与概览。逐条核原字节及声明大小契约、同次执行／扫描、内部操作／公开血缘，32 笔授权逐笔撤销及到期前不可见，基础设施零残留。 [固定 Job](https://github.com/pampa0629/addp/actions/runs/46214887596/job/141196620125) · [官方 ZIP](https://github.com/pampa0629/addp/actions/runs/46214887596/artifacts/15292460670)，SHA-256 `0912e80d10e642eb7f7a0324e73e572308db63ed33b0e8ba9aa2469435c98cb0`。
