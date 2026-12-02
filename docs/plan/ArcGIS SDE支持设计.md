# ArcGIS SDE 支持设计

原设计日期为 2026-08-16，方案已冻结。当前仅支持 Oracle 实例内 ArcGIS Enterprise Geodatabase（SDE）工作区的只读探测。Catalog 与数据读写按[许可环境矩阵](#122-正式许可环境矩阵)及[实施阶段](#十三实施阶段)逐项开放。

| 查阅范围 | 正式正文 |
| --- | --- |
| 引擎与工作区 | [术语表](../concepts/addp术语表.md) · [引擎体系图](../concepts/addp引擎体系图.md) · [引擎插件接口规范](../spec/addp引擎插件接口规范.md) · [引擎能力声明规范](../spec/addp引擎能力声明规范.md) |
| 格式与同步 | [内置格式规范](../spec/addp内置数据类型与文件格式规范.md) · [Transfer 任务语义与同步模式](../../transfer/docs/transfer-任务语义与同步模式.md) · [Transfer 后续能力清单](transfer后续能力清单.md) |

## 一、目标与非目标

### 1.1 目标

在 Oracle 实例内识别真实 SDE workspace，按阶段开放已注册简单要素类和普通表的 Catalog、bounded 读取与非版本化写入，再把 Traditional Versioning 逻辑变化接入 Transfer continuous 主链路。Branch Versioning 另走独立设计。

### 1.2 第一阶段非目标

实例创建及升级、`SDE.ST_GEOMETRY` 安装、要素类创建及注册均由具备许可的 ArcGIS 工具负责。SDE repository 只读。高级数据集范围暂关闭，包括 topology、network dataset、utility network、parcel fabric、annotation、dimension、relationship class、attachments、raster dataset、archive 和 replica。Feature Service 编辑与 reconcile/post 属于 Branch 独立评估范围。

## 二、核心概念与架构决策

### 2.1 Oracle Engine 与 SDE workspace

实例仍以 `engine_type=oracle` 登记，workspace 由 `extensions.spatial_workspaces[]` 下的 `arcgis/sde` 事实表达。Oracle 的身份、连接、Catalog 与路径契约继续有效，SDE Provider 仅作用于经 registry 验证的对象，普通 Oracle 表沿原 Provider。[存储引擎路径规范](../spec/addp存储引擎路径体系规范.md)

### 2.2 四类能力严格分开

| 能力 | 执行归属与当前边界 |
| --- | --- |
| Oracle Spatial | Oracle Provider 处理普通表的 `MDSYS.SDO_GEOMETRY`。 |
| SDE 非版本化表 | workspace-scoped Provider 处理已注册简单表或要素类，读写分阶段验收。 |
| Traditional Versioning | `SDELogicalChangeSourceProvider` 解释 registry、state lineage 和 adds/deletes，真实数据面待验。 |
| Branch Versioning | 服务化分支事务单独设计，目前关闭。 |

同名 schema／表以及 `MDSYS.ST_GEOMETRY`／`MDSYS.SDO_GEOMETRY` 类型均不能单独确认 SDE workspace。[正式探测规则](../spec/addp引擎能力声明规范.md)

### 2.3 文件地理数据库不是 SDE

FileGDB 沿 GDAL OpenFileGDB 普通图层读写，PGeo 沿 GDAL PGeo＋unixODBC／MDB Tools 只读。未来写入 SDE 统一经「格式 Provider → `BatchData`（EWKB）→ Transfer table pipeline → SDE 目标 Provider」。普通 Oracle Spatial 亦复用统一管线。三种来源的原有读写证据只覆盖各自格式和引擎。

## 三、总体架构

```mermaid
flowchart LR
    SYS["System：登记 Oracle 实例"] --> FACT["Oracle resolver：只读 workspace fact"]
    FACT -->|通过能力门控| SDE["Workspace Provider：注册、行数据、逻辑变化"]
    META["Meta：已注册业务对象与事实"] --> SDE
    MANAGER["Manager：标准预览与快显"] --> META
    TRANSFER["Transfer：bounded 计划与执行"] --> SDE
    SDE --> ADAPTER["Transfer capture adapter"]
    ADAPTER --> KAFKA["generation-owned Infra Kafka"]
    KAFKA --> WORKER["Continuous Worker → 目标 Apply Provider"]
```

System 持有实例级能力，`common/engine` 持有探测、注册语义和行转换。Meta 投影业务对象，Manager 消费标准空间结果。Transfer 拥有任务、generation、Kafka 位点、目标应用和恢复。Business 提供真实许可环境，合成系统表仅用于前置测试。

## 四、Workspace 探测与能力门控

### 4.1 当前基线

现行 Oracle resolver 只读核验同一 `SDE` owner 下的正式核心注册表组合。探测结果 `can_enable=false`。实例 readiness 只用于识别工作区。当前没有启用入口，SDE 专用 Catalog、数据读写与逻辑变化均未开放。[能力声明](../spec/addp引擎能力声明规范.md) · [Provider 解析](../spec/addp引擎插件接口规范.md)

### 4.2 后续能力结构

后续在 `SpatialWorkspaceFact` 保留 `ecosystem=arcgis`、`kind=sde`、`backend_engine_type=oracle`、状态和风险等级，以强类型 `support` 分别声明 `catalog`、`nonversioned_read`、`nonversioned_write`、`traditional_change_read` 和 `branch_change_read`，并声明适用 `geometry_storage_types` 与 `versioning_models`。类型、System 展示、planner 与门禁同批更新，能力字段须显式声明，不从自由 `evidence` 推断。

### 4.3 开放条件

每项 `support` 独立核验五项事实。实例正式探测通过，当前连接可访问必要 registry 与业务对象，已注册 Provider 支持精确的 Oracle／ArcGIS／geometry storage／versioning 组合，同一组合通过真实许可环境 E2E，且 System 保存该实例本次只读探测结果。实例启用沿 System 高危操作入口，通用测试和用户声明均不计入此门控。

## 五、Catalog 与元数据模型

### 5.1 ResourceLocator 保持不变

业务 leaf 保持 Oracle `schema → table`，例如 `addp://engine/{engine_id}/path/{owner}/{table}?type=table&item_id={item_id}`。版本名、registration ID、state ID 与 A/D 表名保留在 Provider 事实中，不进入定位符。资源入口继续使用现有 Catalog 树。

### 5.2 SDE 业务事实

| 分组 | 从 registry 发现的事实 |
| --- | --- |
| 数据集 | repository owner、registration ID、分类、是否为简单要素类、`none\|traditional\|branch`、不支持的高级特性及原因。 |
| 身份与字段 | 系统管理的 ObjectID、可选 GlobalID、实际 geometry 字段、稳定非空业务键候选。 |
| 空间 | `sdo_geometry\|st_geometry`、geometry type、SRID／CRS、XY tolerance／resolution、Z／M。 |

实现前修订 [Meta attributes 规范](../spec/addp元数据attributes规范.md)，以类型化 EngineCatalogFacts／attributes 承载，拒绝把 registry row 整体塞入 `native` 或任意 map。字段名由 registry 提供。

### 5.3 系统对象过滤

registry 与 Catalog 交叉确认后展示业务 leaf。repository owner、A/D delta、state／lineage 和内部索引由 Provider 私有访问，Meta 与 Manager 不公开内部对象，过滤不依赖名称前缀。

## 六、Bounded 读取设计

### 6.1 输出契约

返回统一 `BatchData`、标准字段类型、带 SRID 的 EWKB 与 ObjectID 系统字段事实。保留空 geometry，曲线、复杂几何或不支持的类型在 planning／prepare 拒绝。

### 6.2 geometry storage

| 存储类型 | 唯一读取路线与验证 |
| --- | --- |
| `MDSYS.SDO_GEOMETRY` | 复用 Oracle 空间转换 helper，由 SDE Provider 引入注册语义并核验 SRID、维度、有效性。 |
| `SDE.ST_GEOMETRY` | 通过 geodatabase 支持的 SQL 函数转 WKB／EWKB，按版本矩阵验收。私有 Blob 解析不在路线中。 |

### 6.3 一致性

非版本化快照遵守 Oracle 一致性读边界。Traditional Versioning 读取必须固定显式版本，首版仅 `SDE.DEFAULT`。Provider 按 registry／state lineage 核验 versioned view 的可见行，含 delta 效果。

## 七、非版本化写入设计

### 7.1 第一版目标边界

首版只向 ArcGIS 已创建并注册的简单非版本化表或要素类 `append`。版本化、归档、复制及高级数据集拒绝，禁止 `replace` 删除重建。后续 `upsert` 仅在 bounded incremental 与目标 Provider 单独通过后开放，`upsert_delete` 仅用于后续 continuous target。将来如需自动建表注册，须以独立 licensed ArcGIS Adapter 提供控制面。

### 7.2 ObjectID 与 GlobalID

ObjectID 由目标 geodatabase 的受支持方式分配，源 ID 仅可显式映射到普通字段，禁止 `MAX(id)+1`。未来 upsert／delete 优先采用 GlobalID 或经确认的非空唯一业务键。保留源 GlobalID 需 Provider 探测与任务显式选择。

### 7.3 空间与字段约束

首版仅二维 XY。prepare 核验 geometry type、SRID、tolerance／resolution、字段名、长度及 precision／scale。拒绝 Z／M、曲线与三维。domain、subtype、default、relationship 等组合须有明确解释及校验，否则整体拒绝。

### 7.4 目标幂等

后续 continuous target 复用 `PartitionedTableChangeApplyProvider`。业务 DML 与 ADDP-owned apply ledger 必须同一 Oracle transaction，ledger 位于 ADDP 普通 schema，由 fencing 拒绝失效 Worker。无法证明原子提交的组合保持关闭。[目标提交契约](../spec/tasks/Transfer同步执行.md#共享目标提交与-infra-cas)

## 八、Traditional Versioning 逻辑变化源

### 8.1 唯一路线

workspace-scoped `SDELogicalChangeSourceProvider` 解释 registry／state lineage／adds、deletes。Transfer capture adapter 将规范事件和原生位置写入本 generation 的 Infra Kafka，再由现有 Continuous Worker 应用。按[引擎插件契约](../spec/addp引擎插件接口规范.md)选择 Provider，该路径归 SDE workspace，不进入 Oracle redo／Debezium，也不挂入普通 Oracle `EnginePlugin` 或 `storage.store.change_stream_read`。

### 8.2 Source descriptor

每个 generation 冻结 repository owner、registration ID、versioning model 和明确版本、字段、稳定键、SpatialInfo、geometry 字段及存储类型、原生位置类型版本。A/D 表名及字段来自 registry。

### 8.3 初始快照无空洞要求

首次固定 `bootstrap_mode=initial`。同 generation 先冻结可重复解释的状态边界，以 `upsert` 和 `snapshot=true` 发送全部可见行，再从紧邻的原生位置接续已提交逻辑变化，产生唯一 bootstrap complete 事实。无法证明无空洞则拒绝创建 generation。

### 8.4 变化归一化

新增或更新为最终可见行 `upsert`，删除为仅含稳定键的 `delete`，业务结果未变时无事件。同一编辑的多条内部 A/D 记录折叠为所选版本的最终业务变化，行几何与冻结 EWKB／SRID／类型／维度一致。

### 8.5 位置与恢复

原生位置为 `arcgis_sde_logical_position/v1`。partition 至少绑定版本和 registration ID，`values` 由 Provider 解释并以 `PositionRange()` 核验。capture adapter 用原生 checkpoint 恢复，`transfer.sync_states` 只提交 Kafka offset。compress 等导致原生位置过期时返回 `ErrSDELogicalPositionExpired` 并终止当前 generation，任务明确阻塞，禁止跳到当前 state 或隐式新建 generation。

### 8.6 生命周期与观测

记录 probe、来源连接、Provider session、版本与 registration ID 安全摘要、bootstrap、原生最早／最晚位置与恢复、Kafka lag 和 retention headroom。监控使用 SDE 会话事实，Oracle redo／archive SCN、FRA 与 Kafka Connect 健康不适用。

## 九、Branch Versioning 边界

`branch_change_read=false`，planner 明确拒绝。独立规范须先确认六项：唯一正式事实源（Feature Service、replica/change tracking 或其他正式接口）、branch/session/moment/edit 位置、无空洞 bootstrap、GlobalID／附件／关系及服务端规则表达、权限许可与服务矩阵、reconcile/post 与冲突回滚职责。具体组合通过独立真实 E2E 后再开放。

## 十、Transfer 任务语义

### 10.1 Bounded

保留 `boundary=bounded + load.mode=snapshot` 和标准 table locator。planner 按强类型 workspace facts 选择 Provider，写入按[非版本化首版准入](#71-第一版目标边界)。

### 10.2 Continuous

拟使用 `runtime.boundary=continuous`、`load.mode=incremental`、`load.change_detection.type=sde_logical`、`bootstrap=initial_snapshot`、`version_name=SDE.DEFAULT`。数据库 `cdc` 仍归 Debezium／Kafka Connect。启用此配置前更新术语和 Transfer 规范，移除实验性 CDC 旁路。[Transfer 变化源边界](../../transfer/docs/transfer-任务语义与同步模式.md#63-数据库-cdc)

### 10.3 目标支持矩阵

首个 SDE 逻辑源仅选已实现原子 `PartitionedTableChangeApplyProvider` 的目标。SDE 自身作为 continuous target 须完成非版本化写入及同事务 ledger E2E，versioned target 继续关闭。

## 十一、安全、权限与许可

### 11.1 连接身份

Provider 使用当前 Oracle Engine Instance 的连接身份。读写隔离使用不同数据库 principal 和独立实例记录，`connection_info` 不增加隐藏 `sde_user/sde_password`，运行中不切换高权限账号。

### 11.2 最小权限

探测只读所需字典及 registry 结构。读取仅访问指定业务表、必要 registry／state／delta 与空间转换函数。写入仅获目标表 DML、受支持 ObjectID 分配和 ADDP ledger 权限。禁止使用 `SYS`、`SYSTEM`、全库 DBA 或直接更新 repository。

### 11.3 许可边界

真实 geodatabase 创建、注册、升级和 ArcGIS 客户端验收须使用正式 Esri 许可。ArcPy 仅用于测试准备及验收。未来 licensed Adapter 须显式部署、声明和审计，行读写继续由唯一 Provider 路径承担。

## 十二、验证环境与测试矩阵

### 12.1 无许可环境可完成

`make test-arcgis-open-formats` 覆盖开源格式和 Oracle Spatial，实际矩阵见[内置格式规范](../spec/addp内置数据类型与文件格式规范.md)。无许可环境可验证：完整／弱签名／权限不足探测和门控，descriptor／change／position 契约，以及 FileGDB／PGeo 与 Oracle Spatial 通用往返中的二维几何（含 GeometryCollection）、ObjectID／FID、空 geometry、SRID、字段精度和 Unicode。真实 SDE 数据面仍待验。

### 12.2 正式许可环境矩阵

| 维度 | 实际验收要求 |
| --- | --- |
| 产品组合 | 项目真实 ArcGIS 版本及官方兼容 Oracle，分别验证 `SDO_GEOMETRY`／`SDE.ST_GEOMETRY` 与非版本化／traditional；branch 延后。 |
| 数据 | 二维 Point、LineString、Polygon 及对应 Multi，空 geometry、Unicode、decimal、date／timestamp、null。 |
| 客户端与故障 | ArcGIS 编辑后 ADDP 可见，ADDP 写后 ArcGIS 可开、查、编辑。逐项验证 Oracle／网络／Provider／Transfer／Kafka 中断、位置过期与撤权。 |

### 12.3 每阶段验收原则

比较真实 ArcGIS 客户端的可见结果。几何、ObjectID、GlobalID 和 registry 完整，故障恢复无需跳位点且保全已提交变化。只开放 E2E 通过的精确组合，其他组合保留不可选。

## 十三、实施阶段

当前限只读探测。各阶段须按[开放条件](#43-开放条件)核验精确的许可环境组合。

| 阶段 | 开放前必须验证 |
| --- | --- |
| <a id="phase-1真实-workspace-发现与只读-catalog"></a>1 · 发现与 Catalog | 在真实许可环境核对数据集、版本、存储及系统 ID，仅开放 `support.catalog=true`。 |
| <a id="phase-2非版本化-bounded-read"></a>2 · 非版本化读 | 两种 geometry storage 均核 EWKB、字段、SRID、二维几何及一致性，走 Manager 预览与 Transfer source 后开放 `nonversioned_read`。 |
| <a id="phase-3非版本化-bounded-write"></a>3 · 非版本化写 | 预注册目标、系统 ID、事务与空间约束须通过。FileGDB／PGeo／Oracle Spatial 经统一管线 append，ArcGIS 客户端复核。upsert 和 upsert_delete 分别取证。 |
| <a id="phase-4traditional-versioning-logical-source"></a>4 · Traditional 逻辑源 | 核 registry／state／delta 解释、无空洞快照、opaque 位置、恢复窗口、schema drift。经 Kafka 与 Worker 完成故障注入及 E2E 后开放 `traditional_change_read`。 |
| <a id="phase-5sde-continuous-target"></a>5 · Continuous 目标 | 限非版本化目标，同事务 DML／ledger、fencing、重复批次、恢复及 ArcGIS 可见性各自取证。版本化目标继续关闭。 |
| <a id="phase-6branch-versioning-独立专题"></a>6 · Branch | [Branch 正式接口与事务前提](#九branch-versioning-边界)须单独决定、设计和验收。 |

## 十四、必须阻塞的条件

planner 或 Provider 在创建外部资源前拒绝以下组合。

- workspace 未检测、缺必要权限、门控关闭、组合未认证，或 registry 与业务表事实不符。
- 高级数据集、Branch、非预注册或版本化写入目标、缺稳定非空键或系统 ID 策略不明确。
- geometry type、SRID、Z／M、曲线、tolerance／resolution 超出支持范围。
- 初始快照无法证明无空洞、resume 过期或无法解释，以及 DML 和 ledger 原子性不可证明。

拒绝保留原位点及明确诊断。忽略未知字段、跳过 geometry、重建 position、切换 Runtime 或回退 Oracle CDC 均不能作为执行路径。

## 十五、正式化与本文收口条件

阶段通过后回写对应正式规范，同时更新 System／Meta／Manager／Transfer 门禁，移除实验入口及重复正文，保留真实 E2E 和故障证据。阶段 1–5 的选定范围均已回写、Branch 已独立立项时收口。
