# Iceberg 分片隔离与空间出口

本文只保留物理分片、逻辑表授权、空间内容出口和撤权结论。通用准入、凭据兑换和引擎规则见[Iceberg 接入验收清单](Iceberg接入验收清单.md)。

## 物理分片与逻辑表授权

### Delta Lake 与 Hudi 误识别调查（本机，修复前）

初轮曾把 Delta/Hudi 目录候选误判为 Iceberg。修复后按 manifest、表根和格式声明确认，未将普通 Parquet、Delta 或 Hudi 误登记为 Iceberg；旧失败保留用于回归。

### Parquet 扫描联验

- 多分片表以同一确认根建立一个逻辑 DataItem，兄弟根保持独立。
- 新增分片必须沿既有表 UUID、快照和 Grant 复核，不能扩大到祖先或相邻前缀。
- 已有底层 Grant 只报告冲突，显式撤权后再绑定；MinIO 单分片撤权不影响其他分片。
- 编辑已注册 Catalog 时若目标前缀有 Grant，拒绝保存并保留原绑定和原授权。
- RustFS 既有 Grant、改绑冲突和同名路径均按同一规则，真实来源证据分别取证。

## 空间内容出口与撤权

### GeoParquet 快显及下载的资源票据撤权联验

快显、原始下载和 Range 共享当前 DataItem、表 UUID、来源版本和短时资源票据。撤权后新请求和未交付页均拒绝，不能靠前端缓存、旧游标或静态路径继续读取。已生成的物理快显按 Owner 清理策略处理，不把产物存在视为当前授权。

#### GeoParquet 对象流及 Range 撤权联验

对象流必须在服务端重新核授权和 Range 范围，客户端不能自报物理 key。响应中断或权限变化不返回截断成功，临时票据不外泄。

#### GeoJSON 快显撤权联验

GeoJSON 快显只在空间能力和当前读取权均成立时生成。撤权后页面、API 和缓存读取都应拒绝，旧结果清理和零残留按标准场景验收。

#### GeoParquet 仅元数据授权联验

只具备元数据权限时可见结构和摘要，不可读取几何、字段值、快显或原件。缺少内容授权不能降级为成功空结果。

#### 前序实测记录

本机和 Hosted 的固定版本、失败、取消、清理及未覆盖项保留在[验收证据索引](../spec/testing/验收证据索引.md)与 Iceberg 专题证据中。旧链接仍指向本页锚点，历史过程不再重复正文。

## 兼容旧链接

<a id="物理分片与逻辑表授权"></a><a id="delta-lake-与-hudi-误识别调查本机修复前"></a><a id="delta-lake-与-hudi-表根隔离复验本机"></a><a id="parquet-扫描联验"></a><a id="多分片-parquet-数据集授权联验"></a><a id="整表-parquet-新增分片联验"></a><a id="已有底层-grant-的-warehouse-接入"></a><a id="minio-单分片撤权复验"></a><a id="编辑已注册-catalog-时的-grant-冲突"></a><a id="rustfs-已有-grant-的接入与改绑冲突"></a><a id="空间内容出口与撤权"></a><a id="geoparquet-快显及下载的资源票据撤权联验"></a><a id="geoparquet-对象流及-range-撤权联验"></a><a id="geojson-快显撤权联验"></a><a id="geoparquet-仅元数据授权联验"></a><a id="前序实测记录"></a>
