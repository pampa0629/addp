# TIFF 与 COG 快显

[返回快显实现规范](../快显实现规范.md)

本页定义 TIFF / GeoTIFF 基础预览、COG 快显、内容读取、来源驱动生成与执行生命周期。共用状态与 API 见[共用契约](共用契约.md)。

IMG 与 JPEG2000 复用同一 COG 任务与地图显示链路：仅接受 Meta 已完整检查的自包含 HFA 或 JP2/J2K (`format_info.<format>.scan_complete=true`)；永不把这些源发送给 geotiff.js。生成任务的 `config.raster.source_format` 必须保存 Meta 的 canonical 格式 (`tiff`、`img` 或 `jpeg2000`)，执行器按此构造源计划。该字段缺失或未知的任务配置拒绝执行，旧任务须从源重新创建，不提供兼容默认。IMG/JPEG2000 无定位事实时保持未知；Runtime 读取并确认定位后，COG 沿既有事实传递与校验处理。JPEG2000 仅使用内部定位，外部世界文件/PAM 不被自动读取。

地图全幅定位按 `quick_view.extent_srid` 的明确声明转换范围到 EPSG:3857，复用 OpenLayers 已有投影与转换（包括 UTM）；不再仅接受经纬度范围。缺失或未注册的范围坐标系不作经纬度推断，也不改写源文件及其 CRS。

数据源异步初始化完成前，不将临时默认中心或缩放发布为 `view_state`。每次源加载只初始化一次视角；用户在等待期间显式选择“全幅显示”后，晚到的 source-ready／getView 回调不得再恢复旧视角。重载失效后的旧回调不操作新地图。该规则由同一栅格快显组件执行，适用于 COG 及 Raster-mosaic，不新增偏好字段或存储路径。

阅读导航：[TIFF / COG 栅格快显](#tiff--cog-栅格快显)、[能力判断与响应](#能力判断与响应)、[渲染统计与范围](#渲染统计与范围)、[内容与任务接口](#内容与任务接口)、[来源驱动生成](#来源驱动生成)、[执行与租约](#执行与租约)、[端到端流程](#端到端流程)、[当前支持边界](#当前支持边界)、[产品入口与只读任务定义](#产品入口与只读任务定义)。

## TIFF / COG 栅格快显

### GRIB 气象场地图预览

`GET /quick-view/capability` 查询与 `POST /quick-view/actions` 请求体通过 `raster_message` 选择当前消息。GRIB COG 的内容 URL 另绑定 `source_version`，旧链接在源变更后拒绝。地图入口附在科学容器当前选中的消息上。NFS／MinIO 的自包含 GRIB2 由 GeoPython 确认产品和网格。当前接入 ECMWF IFS 0.1° 2 米瞬时气温和地表累计总降水、NOAA GFS 0.25° 地表累计总降水，以及 NOAA Stage IV 美国本土和阿拉斯加累计降水。源身份是 Meta 的完整单文件 DataItem，消息编号是预览选项。未知网格、其他要素、其他存储及缺失源版本不开放地图入口。有界数值切片保留原坐标、原单位和原分辨率。

生成复用 `raster_cog_generation`、单文件精确执行授权、现有 GeoPython direct `raster_to_cog` 与 Infra MinIO。 Manager 按 COG 用途暂存唯一的 `container` 主文件，经精确对象地址交给 GeoPython，执行结束后清理暂存对象。冻结整份源文件 SHA256、消息编号和显示配置；转换前重新验证源字节及所选消息。每个消息独立使用同类型任务和当前 COG，复用还须匹配源版本与显示配置。每次读取派生内容均重新核准当前用户对完整 DataItem 的精确访问权限；无有效授权、源版本变化或消息不匹配均不得返回旧内容。

全球产品的地图 COG 保留源球体定义及各场原单位，覆盖 `[-180,-90,180,90]`，展示格网为 `4096×2048`，使用 256 像元瓦片及最近邻金字塔。周期经度使 180° 两侧连续，并保留两极源行。全球地图采用源球体的经纬度视图。OpenLayers 对各产品 COG 分段读取，切换消息立即清除旧图层。需要精确读数时使用原始切片。

ECMWF 降水使用 `ecmwf_ifs_01_precipitation/v1`，准入地方表 1 的 0／1／193，由起报开始累计，COG 和切片保留原始米水当量，0h 显示起报基线。NOAA 降水使用 `noaa_gfs_025_precipitation/v1`，准入 NCEP GFS 地表 0／1／8、产品模板 4.8 的单一小时累计区间和数据模板 5.3，全球 0.25° 格网及完整有效像元，COG 与切片保留原始 kg/m²。两者都显示原报文的累计起止 UTC 和时长。相同结束时刻的消息按各自累计起点显示，按原件内消息编号独立生成和复用 COG。

NOAA Stage IV 美国本土 1／6／24 小时累计降水估计使用 `noaa_stage_iv_conus_apcp/v1`，阿拉斯加 6／24 小时使用 `noaa_stage_iv_ak_apcp/v1`。两者分别使用 1121 × 881 和 460 × 530 原网格。COG 保留源极射赤面投影，区域视图采用各自的米坐标及实际范围。COG 和切片保留 kg/m²。页面显示原报文累计起止 UTC 和时长，所有缓存继续按消息、产品和源版本匹配。

既有 Hosted `native-grib` 在 NFS 和 MinIO 各验一份双消息 Stage IV 文件。夹具原样拼接[2026-09-11 00 UTC 的 6 小时原件](https://www.mesonet.agron.iastate.edu/archive/data/2026/09/11/stage4/ST4.2026091100.06h.grib)与[NOAA 2024-02-02 归档中的 CONUS 24 小时原件](https://api.water.noaa.gov/resources/downloads/precip/stageIV/2024/02/02/ncep_stage_iv_source_files_20240202.tar)。验收核对起止 UTC、两场独立生成和回切复用、原网格及全像元哈希、缺测掩膜、原件策略、撤权后 Range 拒绝、任务和对象清理。

2026-12-01 的[正式 Hosted 复验](https://github.com/pampa0629/addp/actions/runs/46672654026/job/142731851205)固定源码 `6961c259c6e8a8a6afa3bf7bfe684ba31d66c7a8`。NFS 和 MinIO 各生成两份独立 COG，每份 987601 格，双存储逐场像元哈希一致，各有 397045 个缺测格。两源的页面按 6h、24h、6h、24h 切换并分别复用成果。原件下载按既有策略验证了 MinIO 完整 200 和 NFS 403；四份成果授权撤销后 Range 从 206 变为 403。任务、成果、源、临时对象和部署清理通过，Infra 零残留。[验收产物](https://github.com/pampa0629/addp/actions/runs/46672654026/artifacts/15503944990)

[首轮 Hosted](https://github.com/pampa0629/addp/actions/runs/46659638804/job/142685404198)保留失败证据。两种存储均在 Manager 写入 COG 记录时因 `source_profile` 超过 PostgreSQL 的 32 字符列长度而失败，清理通过。修复统一采用上述短标识，Manager PostgreSQL 回归直接写入并回读。

1 小时扩展在上述 6／24 小时场景之外，新增[跨午夜的 1 小时原件](https://mesonet.agron.iastate.edu/archive/data/2026/09/11/stage4/ST4.2026091100.01h.grib)与同一结束时刻的 6 小时原件。双存储各核对 23:00 和 18:00 两种起点、相同的 00:00 UTC 终点、原投影切片、逐格 COG 缺测与数值、各自的缓存、撤权和清理。

2026-12-02 的[正式 Hosted 验收](https://github.com/pampa0629/addp/actions/runs/46802137089/job/143190990084)固定源码 `3bf5829d62e9e982c5fde754a830e7123f8c8273`。NFS 和 MinIO 分别按 1h、6h、1h、6h 切换，两种累计区间各生成一次并在回切时复用。每场 987601 格，两源对应场全像元哈希一致，缺测均为 397045 格，1h 和 6h 有效零分别为 559325 格和 493122 格。MinIO 原件下载大小和 SHA-256 匹配，NFS 按原件策略返回 403。四份 COG 授权撤销后 Range 均从 206 变为 403，任务、源、对象、临时文件和部署清理通过，Infra 零残留。原 6／24 小时场景同轮通过。[验收产物](https://github.com/pampa0629/addp/actions/runs/46802137089/artifacts/15569060276)

同日的[美国本土逐点 Hosted 验收](https://github.com/pampa0629/addp/actions/runs/46843167857/job/143328687854)固定源码 `7655efcad456baf1f9c0505d34345136ed663a5c`。NFS 和 MinIO 的 8 次页面访问共核对 24 次地图图层像元。按原网格从西北起算的零基列、行，(323, 373) 在两场均为有效零且不透明，(841, 250) 在两场均由原件位图标为缺测且完全透明。(857, 360) 的降水从 1 小时的 0.75 增至 6 小时的 1.9 kg/m²，页面分别命中 >0–1 mm 和 >1–5 mm 色阶。首次生成和回切复用均逐点匹配，撤权、清理与 Infra 零残留已核对。[验收产物](https://github.com/pampa0629/addp/actions/runs/46843167857/artifacts/15591012234)

阿拉斯加场景沿用 `native-grib`，在 NFS 和 MinIO 各使用一份由 [06 小时](https://nomads.ncep.noaa.gov/pub/data/nccf/com/pcpanl/prod/pcpanl.20261130/st4_ak.2026113012.06h.grb2)和 [24 小时](https://nomads.ncep.noaa.gov/pub/data/nccf/com/pcpanl/prod/pcpanl.20261130/st4_ak.2026113012.24h.grb2)原始报文拼接的文件。两场同止于 2026-11-30 12:00 UTC，分别起于当日 06:00 和前一日 12:00。夹具中的显式位图全有效，数值、网格、有效零、独立缓存和撤权按原验收路径检查。抽查的 51 份 6 小时和 36 份 24 小时原件均未标记缺测格。[NOAA 转换程序](https://github.com/NOAA-EMC/pcpanl/blob/c3f340658b3bcaeb8c254f494f9325c2219d6e46/sorc/st4_oconus_convert.fd/st4_oconus_convert.f#L94-L97)说明不能从阿拉斯加降水零值推断观测覆盖。GeoPython 以合成位图验证缺测处理；Manager 浏览器回归另用阿拉斯加原网格上的合成 COG，在三个固定投影坐标核对有效零的图例颜色、NaN 完全透明、8 kg/m² 对应 >5–10 mm 色阶。带实际缺测格的阿拉斯加原件页面验收仍待补样。

2026-12-02 的[正式 Hosted 验收](https://github.com/pampa0629/addp/actions/runs/46812739980/job/143226784049)固定源码 `e14ed3c97e8568ea82c3a2930438c7ccd1edc5d9`。NFS 和 MinIO 均按 6h、24h、6h、24h 切换并分别复用两份 COG。逐场核对 243800 格，双存储对应场的完整像元哈希一致，6h 和 24h 有效零分别为 233071 格和 219526 格。MinIO 完整原件下载 146054 字节，SHA-256 一致，NFS 按原件策略返回 403。四份 COG 在源版本不符时拒绝 Range，撤权后 Range 从 206 变为 403。任务、成果、源文件、临时对象和部署均已清理，Infra 零残留。CONUS 的 6／24 小时和 1／6 小时场景同轮通过。[验收产物](https://github.com/pampa0629/addp/actions/runs/46812739980/artifacts/15575542345)

所有降水时刻共用毫米图例。ECMWF 的颜色阈值按米值映射，NOAA 每 1 kg/m² 水当量对应 1 mm。有效 0 使用独立颜色，缺测透明。全球降水场按全有效场处理。Stage IV 先按原件位图剔除缺测格并填入 NaN，所有有效格均须为有限非负值。COG 声明 NaN 缺测。

### 能力判断与响应

TIFF / COG 的能力判断通过：

```http
GET /api/v1/manager/quick-view/capability?locator={resource_locator}
```

返回快显能力。TIFF / COG 判断事实来自 Meta attributes：`layout=multi` 的 GeoTIFF item 由 Meta 使用 primary `.tif/.tiff` 读取 `type_info.media`、`format_info.tiff` 和 `capabilities.spatial`，sidecar refs 只作为 `item.refs` 保留。Manager 不重新扫描 TIFF，也不直接读取 sidecar 反推空间事实。生成 COG 时，从 Meta 正式授权事实查询取得完整组成，保留 Meta 已登记的全部辅助成员角色、精确路径及必需性标记；主 TIFF 必需且唯一，无辅助为 single，有辅助为 multi，不限制为两项或四项，不自行重判授权对象。TIFF 与 ENVI 复用现有 Raster COG 执行授权，绑定任务、引擎及完整组成；Manager 将逐组件 `storage.content_versions` 冻结到 `config.raster.content_versions`，纳入配置摘要。生成前按当前执行授权逐一读取并核对大小、SHA-256，暂存到执行归属的 Infra MinIO 私有目录，维持主文件和全部登记辅助成员的原文件名及同父目录关系后交给 GDAL；成功、失败均沿既有所有权记录清理。任一已登记成员缺失或字节改变时明确失败并要求 Meta 刷新，不丢弃成员继续。未登记的旁文件不得被枚举或加入读取计划。

`layout=multi` TIFF 即使很小，也需要通过完整组成生成受管 COG；前端 geotiff.js 不负责解释完整 sidecar 组成。单文件 TIFF 继续按大小与像素预算选择基础预览。读取已有 COG 时核对当前 Meta 完整组件版本，并以原用户当前完整 DataItem 读取权重新裁决；任一组件变化、组成变化或撤权不能复用旧 COG。这里的缓存版本判断以最新已提交的深扫为准，不在每个 Range 请求重新全量计算源哈希；生成时会核对实际原字节。缺少完整版本的旧 TIFF 须先深度刷新再生成，不能回退主文件旧哈希。

TIFF 生成动作要求 Meta 已提供空间范围、明确的坐标系和完整组件版本。任一缺失时不推荐或提供 `generate_raster_cog`。需要生成才能快显时，按缺失项返回 `missing_spatial_extent`、`missing_crs` 或 `missing_tiff_content_versions`。小图仍可按原规则直接渲染，显示时推断的坐标系不能用于生成。深度刷新后，探查页重新获取快显能力。提交时若 TIFF 元数据已不完整，返回 HTTP 409 和 `error_code=tiff_metadata_incomplete`。读取授权未通过仍返回 HTTP 403。

TIFF 外置 `.msk` 是 Meta 登记的可选 `mask` 辅助成员：扫描未发现时不登记，发现时与主文件及其他辅助成员组成完整 DataItem。读取保留有效像元掩膜，生成 COG 后逐像元核对；已登记掩膜缺失不得降为单文件继续。

小 TIFF 可直接由前端渲染时：

```json
{
  "can_use_quick_view": true,
  "status": "available",
  "render_source": "direct_tiff_client",
  "quick_view": {
    "render_source": "direct_tiff_client",
    "preview_url": "/api/v1/manager/storage-stream?locator=addp%3A%2F%2Fengine%2F26%2Fpath%2Frasters%2Fsmall.tif%3Ftype%3Dfile%26item_id%3D99&storage_ref=rasters%2Fsmall.tif",
    "extent": [110.0, 20.0, 120.0, 30.0],
    "extent_srid": 4326,
    "source_srid": 4326
  },
  "raster": {
    "format": "tiff",
    "profile": "geotiff",
    "width": 2048,
    "height": 2048,
    "size_bytes": 8388608,
    "nodata": -32768,
    "sample_min": -49,
    "sample_max": 406,
    "display_min": -49,
    "display_max": 406,
    "display_range_method": "metadata_statistics",
    "client_render_library": "geotiff.js",
    "client_read_mode": "full_file"
  }
}
```

大 TIFF 未生成 COG 时：

```json
{
  "can_use_quick_view": false,
  "status": "unavailable",
  "unavailable_reason": "requires_cog_generation",
  "raster": {
    "format": "tiff",
    "profile": "geotiff",
    "recommended_action": "create_cog"
  }
}
```

源 TIFF 已经是 COG 但尚未进入 Manager 受管 infra MinIO COG 结果时：

```json
{
  "can_use_quick_view": false,
  "status": "unavailable",
  "unavailable_reason": "requires_managed_cog",
  "raster": {
    "format": "tiff",
    "profile": "cog",
    "recommended_action": "create_managed_cog",
    "cog_check_level": "heuristic"
  }
}
```

ready raster COG 可直接由前端 Range 渲染时：

```json
{
  "can_use_quick_view": true,
  "status": "available",
  "render_source": "client_cog_render",
  "quick_view": {
    "render_source": "client_cog_render",
    "preview_url": "/api/v1/manager/raster_cog/12/content",
    "extent": [110.0, 20.0, 120.0, 30.0],
    "extent_srid": 4326,
    "source_srid": 4326
  },
  "raster": {
    "format": "tiff",
    "profile": "cog",
    "nodata": -32768,
    "display_min": -49,
    "display_max": 406,
    "display_range_method": "metadata_statistics",
    "client_render_library": "geotiff.js",
    "client_read_mode": "range"
  }
}
```

### 渲染统计与范围

`raster` 中的渲染统计字段含义：

| 字段 | 说明 |
| --- | --- |
| `nodata` | 栅格 NoData 值，来自 `format_info.tiff.nodata` 或 COG/TIFF 内部 GDAL metadata。 |
| `sample_min` / `sample_max` | 元数据中的样本统计范围，来自 GDAL statistics 或 TIFF sample value tags。 |
| `display_min` / `display_max` | 前端默认拉伸范围，优先来自 Meta scan。 |
| `display_range_method` | 范围来源，例如 `metadata_statistics`、`sample_value_tags` 或运行时兜底。 |

前端渲染范围取值顺序：

```text
Quick View capability raster.display_min/display_max
  -> geotiff.js 打开 TIFF/COG 后读取内部 GDAL metadata stats
  -> 对最低分辨率图像做受控采样
```

运行时兜底只影响本次预览，不反写源 item attributes。

### 内容与任务接口

raster COG 内容读取接口：

```http
GET /api/v1/manager/raster_cog/{id}/content
```

该接口只读取 `manager.raster_cog.status=ready` 的 Manager infra MinIO COG 生成结果，支持 HTTP Range。前端不得感知 NFS 路径、业务 MinIO bucket/object，也不得从 `storage_ref` 自行拼接 URL。

raster COG 任务与结果管理接口：

```http
GET    /api/v1/manager/tasks?task_type=raster_cog_generation
GET    /api/v1/manager/tasks/raster_cog_generation/{id}
DELETE /api/v1/manager/tasks/raster_cog_generation/{id}

GET  /api/v1/manager/raster_cog
GET  /api/v1/manager/raster_cog/{id}
DELETE /api/v1/manager/raster_cog/{id}
```

### 来源驱动生成

预览页触发 raster COG 生成时，只提交 Resource Locator 和 `quick-view/capability.available_actions` 返回的动作值：

```http
POST /api/v1/manager/quick-view/actions
```

请求体只包含：

```json
{
  "locator": "addp://engine/26/path/rasters/dem.tif?type=file&item_id=42",
  "action": "generate_raster_cog"
}
```

`manager.task_definitions.config.target`、`config.raster` 和 `config.cog` 必须由 Manager 后端根据 capability 和 Preview source 事实生成。前端不得自行拼接 raster COG 任务私有配置。统一“数据任务”页允许用户选择一个源 item 并调用同一个 `quick-view/actions` 领域动作，但不提供目标选择，也不提供直接提交或更新任务私有配置的入口。

失效任务的来源重绑遵循[共用重绑契约](共用契约.md#失效任务重绑)。

### 执行与租约

标准 TaskProvider 使用 `task_type=raster_cog_generation` 触发执行。执行器主路径为：Manager 解析 ResourceLocator、源 engine connection 和目标 `storage_ref`，构造标准 `addp.workflow.access-plan/v1` 源/目标访问计划，通过 `WorkflowRuntimeProvider.InvokeOperator("raster_to_cog")` direct 调用 GeoPython Workflow，在受控执行目录生成并通过 COG 结构校验后发布到 infra MinIO，最后登记 `manager.raster_cog`。如果 GeoPython Workflow 不可用、源 engine 不受支持、NFS 挂载不可达、对象存储源下载失败或 GDAL 写入失败，执行必须写入 failed execution 和 failed COG 结果，不能返回 ready。

`raster_cog_generation` execution 必须先在 Infra PostgreSQL 的任务定义行锁内原子创建为 `pending`，此时 `started_at` 为空；Manager 运行体接管时将 execution 和任务摘要同事务推进为 `running`。同一任务存在 `pending` / `running` execution 时，重复执行返回 `409 Conflict`。完成时使用 `manager.raster_cog.last_execution_id` fencing，并在 Infra PostgreSQL 同一事务提交 COG 结果状态、execution 终态和任务摘要。infra MinIO 对象写入无法与 Infra PostgreSQL 组成事务；对象已经写入但平台终态提交失败时不得分别补写 execution 或任务摘要来伪造终态，应保留 `running` / `building` 平台状态并通过同一任务重跑恢复。

### 端到端流程

TIFF / COG 栅格快显端到端流程：

```mermaid
sequenceDiagram
    participant U as User
    participant FE as Manager Frontend
    participant M as Manager API
    participant Meta as Meta
    participant Py as GeoPython Workflow
    participant IM as infra MinIO

    U->>FE: 打开 TIFF / GeoTIFF item
    FE->>M: GET quick-view/capability(locator)
    M->>Meta: 读取 item facts / attributes
    M->>M: 查询 ready raster_cog

    alt 小 TIFF 可直接渲染
        M-->>FE: render_source=direct_tiff_client
        FE->>M: GET storage-stream / content
        FE->>FE: geotiff.js 全量读取并渲染
    else 已有 ready Manager COG
        M-->>FE: render_source=client_cog_render
        FE->>M: GET raster_cog/{id}/content with Range
        M->>IM: Range 读取 COG
        FE->>FE: geotiff.js Range 渲染
    else 需要生成 Manager COG
        M-->>FE: unavailable + recommended_action=create_cog
        U->>FE: 确认生成 COG
        FE->>M: 创建并执行 raster_cog_generation
        M->>M: 构造标准源/目标访问计划
        M->>Py: InvokeOperator(raster_to_cog)
        Py->>IM: 写入 COG
        Py-->>M: 返回执行摘要
        M->>M: 登记 raster_cog
        FE->>M: 重新查询 capability
    end
```

### 当前支持边界

当前支持边界：

1. `direct_tiff_client` 只用于浏览器预算内的小 TIFF；前端优先采用 GeoTIFF metadata 生成的 source view 定位，`quick_view.extent` 仅作为 EPSG:4326 回退范围。
2. 大 TIFF 不降级为服务端 raster tile，也不生成 PNG/JPEG/WebP 瓦片缓存。
3. NFS 或业务 MinIO 上已经是 COG，只说明源布局可能已满足云优化；前端可消费前仍应通过 `raster_cog_generation` 生成 Manager 受管的 infra MinIO raster COG。当前执行器会通过 `raster_to_cog` 重写为规范 COG，不支持只登记外部路径。
4. `vector_tile_cache_generation` 和 `vector_materialized_view_generation` 不承载 TIFF / COG 快显。
5. 地图快显模式下隐藏 multi-layout related ref 切换入口；related ref 切换只属于基础预览。
6. 栅格地图底图优先使用平台配置中的天地图矢量 / 影像底图，高德只作为最后兜底。
7. COG 生成必须保留可被 GeoTIFF / OpenLayers 识别的 CRS GeoKey。Manager 应根据 Meta 源事实向 `raster_to_cog` 传入 `options.source_crs`：正数 SRID 统一使用对应 EPSG 定义，缺失时才使用可信 `source_crs`。运行时仅补充缺失 CRS；已有 CRS 按栅格 x/y 坐标语义验证等价后原样保留，冲突时拒绝执行。不得把 WKT 中单位、椭球或其他子节点 authority 误当作数据集 CRS。
8. COG 内容接口必须支持 HTTP Range，并只通过 Manager 受控 URL 暴露给前端。前端不得直接读取 NFS 路径、业务 MinIO 对象或 `storage_ref`。

### 产品入口与只读任务定义

Raster COG 任务在产品中是来源驱动的只读定义。用户可以从 Data Explorer 当前 TIFF / GeoTIFF item 的 Quick View action 发起，也可以在统一“数据任务”页选择一个源 item 后发起；两处统一提交 ResourceLocator 与后端 capability 声明的 action，Manager 根据 Meta 源事实和生成 profile 派生或复用任务定义。统一“数据任务”页不编辑来源驱动任务的私有配置。TaskProvider 的统一 CRUD 仍使用强类型配置校验，不得恢复类型私有路由。

Raster COG 管理页的 canonical URL 为：

```text
/manager/tasks/quick-view?task_type=raster_cog_generation&task_id={task_id}
```

该地址在统一任务工作区展示只读任务定义，也是 TaskProvider `edit_url`。TaskProvider `create_url` 指向 `/manager/tasks/quick-view?task_type=raster_cog_generation&create=1`，由统一页面选择源 item；该入口不是空白任务配置表单，不允许调用方提交目标位置或 Manager 私有生成参数。

#### GRIB 双时刻地图的 Hosted 验收

`native-grib` 保留两种存储共 22 个只读样例。地图在 NFS 和 MinIO 各放置一份相同的单文件，包含同一起报时间的 00h、06h 两条 ECMWF 2 米气温原始消息。NFS 由来源初始化用户执行有界扫描。普通消费用户只获得两份地图原件各自的精确读取授权，加上原有衍生成果权限。

每个来源的页面按 00h、06h、00h、06h 切换。前两次分别生成，后两次复用对应成果。同一时刻也不能在两个来源间共享缓存。验收核对受保护的 Range、COG 的源版本、时刻、全球网格、南北极像元及日期变更线两侧。MinIO 原件下载核对完整哈希，NFS 原件接口按现行准入规则返回 403，快显生成仍读取已授权的完整源文件。保留两份 ready 成果和原文件，先撤销对应来源的精确读取授权，再由同一用户以原地址、正确源版本请求相同的字节范围，确认两份成果均返回 403 且不携带栅格内容。两个来源的结果单独取证，随后删除任务、成果和样例，核对业务与部署清理。

同时用真实 ECMWF 0.1° 0h／6h 降水原件，在两个存储分别验收原单位 COG、累计区间、零值显示、跨时刻和跨来源缓存隔离、撤权以及清理。真实报文全部有效，本地前端回归另用带缺测的 COG 核对缺测透明和零值着色。

NOAA 扩展沿用相同 Hosted case、两种存储和身份。用同一起报且同在 09:00 UTC 结束的 00:00–09:00、06:00–09:00 两条原始报文，按 9h／3h／9h／3h 切换。四次均核对完整累计区间、实际毫米颜色档及原单位切片，验证只生成两个独立任务和成果，回切各自复用，继续核对受保护 Range、撤权和全量清理。

同一 NOAA 文件更新验收在原 NFS 路径和 MinIO 对象键分别换入同日 06 UTC 起报的两条原始报文。对隔离 NFS 样例目录或精确 MinIO 对象执行 Meta 深扫后，DataItem 标识和路径保持一致，旧 COG 链接的 Range 请求必须在生成新成果前拒绝。通过原页面覆盖各消息的当前成果后，核对源版本、像元、区间和反复切回复用。旧链接仍须拒绝，旧物理成果须随覆盖清理。
