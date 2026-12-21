# Iceberg 分片隔离与空间出口

[返回 Iceberg接入验收清单](Iceberg接入验收清单.md#物理分片与逻辑表授权)

## 物理分片与逻辑表授权

### Delta Lake 与 Hudi 误识别调查（本机，修复前）

**适用限制**　ADDP 当前支持普通 Parquet 数据集和通过 REST Catalog 接入的 Iceberg v2 表。Delta Lake 和 Hudi 目录的 Parquet 文件可能包含已被替换的旧版本。请将此类表与普通文件扫描范围分开，勿将其物理目录或分片作为当前表授权和消费。

2026-12-12 在 `9e4b00515` 分别用 `deltalake 1.7.0` 和 Spark 3.5.0 + Hudi 1.0.2（Copy-on-Write）写入 ID 1、2、3，其中 1 和 2 在同一天、3 在另一天。按 `dt` 做 Hive 风格分区，另建平铺 Delta 表。各表提交删除 ID 2，保留历史文件。用各自原生读取器复读，三张表当前记录均为 `[1, 3]`。参见 [Delta Lake 删除语义](https://delta.io/blog/2022-12-07-delete-rows-from-delta-lake-table/) 和 [Hudi 表类型](https://hudi.apache.org/docs/1.0.2/table_types/)。

初测使用模拟对象清单。下表记录隔离 MinIO 复测结果。上传完整表目录（排除本地 Hadoop 的 `.crc` 文件），用临时 Go 测试调用 Meta 的 `ObjectStorageCatalogRuntime.ScanPaths` 整桶基础扫描，元数据写入内存 SQLite。将实际登记属性交给 Manager 的整表和单文件预览 Provider，核对 Common 读取结果，按 ID 排序。未经过 System 授权、Gateway 或浏览器，不能据此认定用户越权。

| 样本 | Meta 登记的 Parquet 数据项 | 预览读取结果 |
| --- | --- | --- |
| Delta 分区表 | 1 个 `whole` | `[1, 1, 2, 3]` |
| Delta 平铺表 | 1 个 `whole` | `[1, 1, 2, 3, 3]` |
| Hudi 分区表 | 3 个 `single` | 各文件分别读出 `[1, 2]`、`[1]`、`[3]` |
| 普通分区 Parquet 对照，只含当前数据 | 1 个 `whole` | `[1, 3]` |

逐个表根深扫时，平铺 Delta 表仍被当作普通整表。分区 Delta 表描述失败（`content not found`），Hudi 有两个空的提交请求文件读取范围出错。这两次扫描均返回失败，但库中各留有 3 个单文件 Parquet 数据项。单扫包含旧文件的 Delta 分区时，基础和深度扫描都登记了两个单文件。普通 Parquet 对照在两种扫描深度下都只登记一项。

**原因及建议**　Meta 按分区和文件名组合候选。Common 初次识别会检查 `IncompleteSubtree`，Meta 的 `resolveTableFileDataItem` 再次识别时未传递该约束。普通 Parquet 读取器不解释 Delta 事务日志或 Hudi 时间线。仅过滤日志文件无法区分有效分片。建议在判定普通 Parquet 前核实表根归属，整桶、局部扫描和刷新采用一致规则。对已登记、已授权的冲突项先报告管理员处理。本轮调查未更改运行行为。后续已按下方规则隔离表根并保留存量项，实际 Grant 仍由管理员核查。

#### Delta Lake 与 Hudi 表根隔离复验（本机）

2026-12-13，复用本机删除 ID 2 后保留历史文件的 Delta 分区表、Delta 平铺表、Hudi Copy-on-Write 分区表。向独占 MinIO 分别上传 5、4、12 个对象。临时 Go 测试调用 Meta 扫描和刷新运行时，以 SQLite 保存扫描结果，将实际登记属性交给 Manager 的预览 Provider。原样本和已有服务未改动，测试容器已清理。

| 范围 | 实测结果 |
| --- | --- |
| 整桶及三个表根逐个扫描 | basic、deep 均未登记三张表的文件或整表。整桶只登记两个普通 Parquet 对照数据集，各一个 `whole`。 |
| 单独扫描 Delta 的 `dt=2026-12-01` | 两种深度均因上级表根归属被拒绝，新增数据项为 0。 |
| 普通 Parquet 与移除事务标记的物理文件对照 | Manager 分别读出 `[1, 3]` 与 `[1, 1, 2, 3]`。缺少标记的副本无法还原删除语义，不能当作当前湖表使用。 |
| 先登记并深刷普通单文件，再在父目录加入 `_delta_log/` | 精确叶子、引用组、已知项刷新和整桶扫描在 basic、deep 均报告冲突。原项 ID 为 1，指纹前缀 `2a003a3d3c74` 保持不变，未生成索引删除操作，相邻目录仍登记。无扩展名的同内容文件在深扫识别为 Parquet 后也未登记。 |

确定性测试另覆盖文件系统、空分区、原整表内新增事务目录、受限目标、标记核实失败、相近名称与跨租户／引擎隔离。标准入口为 `make test-module MODULE=common GO_ONLY=1` 和 `make test-module MODULE=meta GO_ONLY=1`。局部扫描只核实同一来源各级祖先下两个保留目录，FTP 的 MLST 550 无法区分缺失与拒绝访问，此时须改用完整清单扫描。

**管理员处置**　Meta 报告既有 DataItem 冲突。管理员须在 System 核对相应 Grant，显式处理授权后再处置旧项。扫描不会代为撤权，也未证明旧项不能继续读取。本次没有创建实际 System Grant，未经过 Gateway、Console 或 Hosted，没有验证原生 Delta Lake 或 Hudi 表读取。

### Parquet 扫描联验

沿用手工 Hosted 场景 `iceberg-table-read`。同一专用 MinIO 桶内的样本包括两个同结构的独立文件、跨两个 Hive 分区的两个数据集分片，以及写入原生 Iceberg 表生成的真实数据分片。先确认物理对象存在，再通过 Gateway 发起 MinIO 整桶 deep 扫描。由同租户授权管理员读取两个引擎的完整 DataItem 清单，核对独立文件、整个分区根和 Iceberg 逻辑表的身份。合计应为 MinIO 三个 DataItem、Iceberg Catalog 一个 DataItem。

[Hosted 47057625743](https://github.com/pampa0629/addp/actions/runs/47057625743/job/144084888198) 在提交 `8bde024a8` 上通过。MinIO 对象清单确认桶 `lake-fixture` 中有 5 个实际 Parquet 对象。Meta 经 Gateway 完成 MinIO 整桶 deep 扫描 `7753c542-3b48-4b40-bd33-2cee752c8de0` 和 Iceberg Catalog 扫描 `0328ee44-7e03-48f3-9e05-dfaa1b612a4b`。管理员通过 System 的引擎 DataItem 完整清单和逐项授权事实核对了以下结果。

| 物理对象 | 实测登记 |
| --- | --- |
| `warehouse-neighbor/customers.parquet`、`warehouse-neighbor/sales.parquet` | 同目录、同结构的两个文件各自登记为 `single` Parquet DataItem，指纹不同 |
| `parquet-dataset/day=2026-12-01/part-000.parquet`、`parquet-dataset/day=2026-12-02/part-001.parquet` | 只登记一个 `whole` Parquet DataItem，表根为 `lake-fixture/parquet-dataset`，两个分片无独立登记 |
| `warehouse/science/observations/data/` 内 Iceberg 写入的 1 个 Parquet 文件 | MinIO 引擎无 warehouse 下的 DataItem。Iceberg Catalog 只登记原生表 `science/observations`，表 UUID 为 `bd7c8205-99fa-42fb-93bd-28e8d922261f` |

MinIO 引擎的完整清单共 3 项，Iceberg Catalog 共 1 项。完整 Hosted 场景和清理均通过，Infra 零残留。[原始回执](https://github.com/pampa0629/addp/actions/runs/47057625743/artifacts/15698247347)

#### 多分片 Parquet 数据集授权联验

MinIO 两个 Hive 分区各 12 行，须合成一个 `whole`。普通用户经 Console、Gateway 在 Manager 分页。以下三轮均清理通过、Infra 零残留。

- [首轮 Hosted 47477152340](https://github.com/pampa0629/addp/actions/runs/47477152340/job/145539239744) · [清理回执](https://github.com/pampa0629/addp/actions/runs/47477152340/artifacts/15915710894) `76a61040e` 写入后 Spark Workflow 构建遇 429，未执行浏览器扫描、签发或分页。
- [复跑 Hosted 47479839737](https://github.com/pampa0629/addp/actions/runs/47479839737/job/145547931367) · [浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47479839737/artifacts/15915719613) `76a61040e` 深扫只登记 `lake-fixture/parquet-dataset`。按独立整表读边界签发精确 `read` 得 400，预览、分页和撤权未执行。GeoParquet 仅元数据和 Iceberg 撤权通过。

首个业务回执对应的旧版 System 会在独立 `read` 授权入口拒绝整表根的 `prefix` 类型。修复后由 System 核对 Meta 整表读摘要并按该项签发，Manager 在读取及交付每页前重核原用户的当前授权。[整表授权契约](../spec/addp授权上下文规范.md#557-dataitem-授权的统一目标契约)

[Hosted 47488517967](https://github.com/pampa0629/addp/actions/runs/47488517967/job/145575655985) `915d78b4c` 整表签发 201。首屏两分片各 12、8 行，次页余 4 行，两页均 200，24 条样本和分区值一致。回首屏后撤权，System 和原页面同一次页请求均 403，无行。GeoParquet 仅元数据和 Iceberg 撤权通过。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47488517967/artifacts/15920851333)

#### 整表 Parquet 新增分片联验

[Hosted 47497758647](https://github.com/pampa0629/addp/actions/runs/47497758647/job/145604635483) `8bf6d088c` 在两分片基线上追加同结构的 `day=2026-12-03/part-002.parquet`，未重扫、重签。DataItem ID、指纹、扫描时间、唯一精确 Grant 不变，System 200。原会话三页共 44 条不同样本，新分片贡献第二页 16 行、第三页 4 行。相邻 `lake-fixture/parquet-dataset-neighbor.parquet` 单独登记，独立授权前 404、授权后 200。撤数据集 Grant 后第二页 403 无行。GeoParquet 和 Iceberg 撤权通过，清理通过、Infra 零残留。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47497758647/artifacts/15925086418)

#### 已有底层 Grant 的 Warehouse 接入

[Hosted 47154775135](https://github.com/pampa0629/addp/actions/runs/47154775135/job/144425706962) `ccb1c880e` 管理员在 Console 选择 `IcebergMinIO`，核对实例 ID。已有分片 Grant 时登记 409，页面提示冲突分片路径，Catalog 未创建。普通用户冲突前后均读 41 行。

**首次撤权缺口。** 显式撤 Grant 后 System 403，绑定前 Manager 仍经通用文件路径返回 200 和 41 行。仅见于当次 MinIO 单分片 Parquet 预览。

同表单重提 201。整桶及 Catalog 重扫后旧分片退出，旧地址 404 无行。两项相邻指纹不变，Catalog 仅登记 `science.observations`。另授权逻辑表后 Manager 首屏 20 行，DuckDB、Spark 各 41 行，撤权后下一页和新查询均拒绝。清理通过、Infra 零残留。[原始回执](https://github.com/pampa0629/addp/actions/runs/47154775135/artifacts/15757536487)

#### MinIO 单分片撤权复验

[Hosted 47236348371](https://github.com/pampa0629/addp/actions/runs/47236348371/job/144716411511) `03919b9cb` 复验 Manager 单文件 Parquet。未授权 404，授权后及登记冲突后各 41 行。绑定前撤权，System 403，Manager 立即 404 无行。重提 201，重扫后旧地址仍无内容。独立授权的 `warehouse-neighbor/sales.parquet` 撤权及重扫后均 1 行。新逻辑表复现首屏 20 行、双引擎各 41 行及撤权拒绝。清理通过、Infra 零残留。[原始回执](https://github.com/pampa0629/addp/actions/runs/47236348371/artifacts/15791740673)

[前置失败](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/docs/plan/Iceberg%E6%8E%A5%E5%85%A5%E9%AA%8C%E6%94%B6%E6%B8%85%E5%8D%95.md#L221-L226)分别止于管理员浏览器超时、System 前端未启动、存储引擎下拉框定位超时。已读回 41 行不证明注册冲突或重试成功。

#### 编辑已注册 Catalog 时的 Grant 冲突

[Hosted 48504461908](https://github.com/pampa0629/addp/actions/runs/48504461908/job/149006692043) `69a38b8938d42f97abf72b5f9cd39e5d045be258` 管理员将 MinIO `IcebergLake` 从 `warehouse` 改绑到同桶 `warehouse-neighbor`。Gateway 409，编辑框保留，提示 `lake-fixture/warehouse-neighbor/sales.parquet`。回读 Catalog ID、版本、引擎、桶及前缀均未变。原表首屏 200、20 行，DuckDB 和 Spark 各 41 行。目标精确 Grant 仍有效，System 200，Manager 读到 1 行 `sample-sales`。清理通过、Infra 零残留。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/48504461908/artifacts/16383419398)

#### RustFS 已有 Grant 的接入与改绑冲突

[首轮 Hosted 48560004193](https://github.com/pampa0629/addp/actions/runs/48560004193/job/149199484630) · [首轮回执](https://github.com/pampa0629/addp/actions/runs/48560004193/artifacts/16412953468) `5e93e8564` 已登记 Polaris、准备只读身份。Spark 样本准备报 `ForbiddenException`，未提交登记或改绑。清理通过、Infra 零残留。

[Hosted 48562320963](https://github.com/pampa0629/addp/actions/runs/48562320963/job/149207752034) `51a30a37cc48bfbddd119c782d7f156060584aad` 复验通过。按 RustFS 真实对象清单定位分片和相邻文件。同租户、同引擎的 `IcebergRustFS` 核实以下结果。

- 登记 409，界面提示准确路径，未建 Catalog。System 原授权 200，普通用户仍读 41 行。
- 撤分片 Grant 后 System 403、Manager 404。重提 201，重扫后分片退出，相邻 Parquet 指纹不变，仍读 1 行。
- 改绑相邻前缀 409，准确提示 `lake-fixture/warehouse-neighbor/sales.parquet`，原登记五项不变。目标 Grant 核验 200，读 1 行。原表首屏 20 行，双引擎各 41 行。撤逻辑表 Grant 后原游标 403，新查询均 `permission_denied`。清理通过、Infra 零残留。[复验原件](https://github.com/pampa0629/addp/actions/runs/48562320963/artifacts/16416032730)

## 空间内容出口与撤权

### GeoParquet 快显及下载的资源票据撤权联验

四组使用同一项的原 Manager 浏览器票据，对照独立授权的相邻文件。System 拒绝后仍须逐出口确认没有返回内容。以下业务失败与修复复验均完成专用资源清理、Infra 零残留，前置中止另列。

[前两轮](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/docs/plan/Iceberg%E6%8E%A5%E5%85%A5%E9%AA%8C%E6%94%B6%E6%B8%85%E5%8D%95.md#L252-L255)均清理通过、Infra 零残留。首轮缺可用 CRS。改用显式 EPSG:4326 后下载摘要通过，相邻对照缺 Meta `item_id` 返回 400，未到撤权。

[第三轮 Hosted 47269431293](https://github.com/pampa0629/addp/actions/runs/47269431293/job/144828135326) `eea8ee9ac` 撤销精确 read 后 System 已返回 403，FlatGeobuf 和原件仍返回 200，分别泄露两个点及摘要相同的 2514 字节。Iceberg 翻页与两引擎新查询已拒绝。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47269431293/artifacts/15812489375)

[Hosted 47280894236](https://github.com/pampa0629/addp/actions/runs/47280894236/job/144865960495) `73de8cc42` 复验通过。授权时点位与原件摘要正确，撤销后两出口均 403，相邻 sales.parquet 仍 200、摘要相同。四个逻辑登记项及唯一 Iceberg 表无分片重复，表撤权回归通过。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47280894236/artifacts/15816547512)

#### GeoParquet 对象流及 Range 撤权联验

[Hosted 47288861593](https://github.com/pampa0629/addp/actions/runs/47288861593/job/144892109241) `f33bfcabf` 撤权后快显、下载和 System 已拒绝，整文件仍返回 200（2514 字节），Range 仍返回 206（64 字节），摘要与授权时相同。相邻文件仍可读 4 字节，Iceberg 拒绝断言通过。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47288861593/artifacts/15820239807)

[Hosted 47299210468](https://github.com/pampa0629/addp/actions/runs/47299210468/job/144926244817) `1415bbd14` 授权时核对原件及片段独立摘要，撤权后两者均 403 且无字节。相邻文件仍 206，Content-Range 与字节匹配。快显、下载及逻辑表回归通过。共用对象流的路径入口另有后端定向测试。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47299210468/artifacts/15825479850)

#### GeoJSON 快显撤权联验

普通用户使用同一张 Manager 浏览器资源票据读取同一 GeoParquet DataItem 的 GeoJSON 快显，核对 `FeatureCollection` 的指纹、两个要素 ID 和坐标。精确 Grant 撤销后先核对 System 当前裁决，再用原票据请求相同目标。验收要求拒绝响应且不交付 `features`，相邻独立授权对象继续可读，同轮回归已经接入复核的内容出口。

[首轮 Hosted 47309555264](https://github.com/pampa0629/addp/actions/runs/47309555264/job/144961119984) 验证 `bae5e5650`，终止于 DuckDB 后端构建的 Go 依赖解析，尚未执行浏览器断言。以相同源码、Go 1.24.7 和 Linux x86-64 目标复现只读依赖解析失败。该版本的共享执行库直接引入 MySQL 建连包。后续 `518f7c98f` 改用通用数据库能力接口，包含该提交的主线通过相同依赖检查。首轮专用资源清理通过，Infra 零残留。[清理回执](https://github.com/pampa0629/addp/actions/runs/47309555264/artifacts/15831502896)

[Hosted 47317433761](https://github.com/pampa0629/addp/actions/runs/47317433761/job/144987968600) `995bfe2c1` 撤权后 System 及其余四个出口均 403，GeoJSON 仍返回 200，指纹、两个要素 ID 与坐标均匹配。相邻对象仍可读，Iceberg 拒绝有效。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47317433761/artifacts/15837790927)

[Hosted 47345288084](https://github.com/pampa0629/addp/actions/runs/47345288084/job/145083259043) `1b02aa9b5` 授权时核对上述内容，撤权后 GeoJSON 403、无 features，其他四个出口仍拒绝。相邻文件 206、4 字节。三独立文件和一个数据集分别登记，warehouse 分片未重复登记。Iceberg 首屏 20 行，撤权后下一页 403，DuckDB、Spark 新查询均 permission_denied。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47345288084/artifacts/15848702748)

#### GeoParquet 仅元数据授权联验

[Hosted 47361702483](https://github.com/pampa0629/addp/actions/runs/47361702483/job/145140707727) `98de71630` 仅撤 read，保留 metadata_read。Meta 祖先链和详情仍 200，保留同项的 feature_id (bigint)、shape (geometry)。Manager 目录与属性可见，预览和 capability 返回 200、metadata_only，无行或快显动作。System 内容读取及原票据的 GeoJSON、FlatGeobuf、下载、整文件流与 Range 均 403、无内容；相邻文件仍 206、4 字节。Iceberg 翻页和两引擎撤权回归通过。[浏览器及清理回执](https://github.com/pampa0629/addp/actions/runs/47361702483/artifacts/15858919027)

#### 前序实测记录

[前三轮](https://github.com/pampa0629/addp/blob/9e4b005158a83cae8251650719bddb7ba9d59ed2/docs/plan/Iceberg%E6%8E%A5%E5%85%A5%E9%AA%8C%E6%94%B6%E6%B8%85%E5%8D%95.md#L313-L318)分别止于日志设施未就绪、Spark 连接器下载 429、Polaris 写入 ForbiddenException。各轮清理完成，均未到普通用户读取与撤权。

[Hosted 47020169811](https://github.com/pampa0629/addp/actions/runs/47020169811/job/143959608673) 首次完整跑通普通用户的页面操作。表 UUID 为 `79cc483d-0442-432e-9c96-a26d5e449ff3`。Manager 首屏显示 20 行，DuckDB、Spark 各返回全部 41 个预期站点值，独占 Spark 集群记录 `app-20261203031149-0000` 已完成。管理员撤权后，同一会话用原游标请求第二页返回 HTTP 403。两次新查询的结果接口均返回 HTTP 200，执行状态为 `failed`，诊断为 `authorization/permission_denied`，均无结果行。浏览器用例通过，资源清理通过且 Infra 零残留。该轮作业因场景未向调度器标准输出写入末行 JSON 回执而失败。
